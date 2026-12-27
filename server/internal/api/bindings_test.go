package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// addViewer creates a logged-in, ordinary account with no device grants.
func addViewer(t *testing.T, s *Server) (string, string) {
	t.Helper()
	if _, e := s.db.Exec(`INSERT INTO users(username,password_hash,role,created_at) SELECT 'viewer',password_hash,'user',created_at FROM users WHERE username='admin'`); e != nil {
		t.Fatal(e)
	}
	sid, _, e := s.guard.Login(s.cfg, "viewer", "demo-login-password", "ip", "", "", "", false)
	if e != nil {
		t.Fatal(e)
	}
	u, e := s.guard.Session(sid)
	if e != nil {
		t.Fatal(e)
	}
	return sid, u.CSRF
}

type nativeRPCError string

// setupRedawn configures an anonymous loopback WebUI using the real health and WebSocket protocols.
func setupRedawn(t *testing.T, s *Server, handle func(string, M) any) string {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			fmt.Fprint(w, `{"ok":true,"ui":"ReDawnUI"}`)
			return
		case "/api/v1/ws":
		default:
			t.Error("unexpected WebUI request", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		if err := wsjson.Write(ctx, conn, M{"v": 1, "type": "event", "topic": "session", "data": M{"authRequired": false}}); err != nil {
			t.Error(err)
			return
		}
		for {
			var msg M
			if wsjson.Read(ctx, conn, &msg) != nil {
				return
			}
			method, _ := msg["method"].(string)
			params, _ := msg["params"].(M)
			if msg["v"] != float64(1) || msg["type"] != "request" || method == "" || params == nil {
				t.Error("invalid WebUI request")
				return
			}
			result := handle(method, params)
			response := M{"v": 1, "type": "response", "id": msg["id"]}
			if code, failed := result.(nativeRPCError); failed {
				response["ok"], response["error"] = false, M{"code": code}
			} else {
				response["ok"], response["result"] = true, result
			}
			if err := wsjson.Write(ctx, conn, response); err != nil {
				t.Error(err)
				return
			}
		}
	}))
	t.Cleanup(up.Close)
	if err := s.db.Save(map[string]string{"alas_mode": "redawn", "alas_enabled": "true", "alas_redawn_ready": "true", "alas_redawn_url": up.URL}); err != nil {
		t.Fatal(err)
	}
	return up.URL
}

// TestAlasBindings exercises administrator and viewer grants against a native scheduler.
func TestAlasBindings(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	user, csrf := addViewer(t, s)
	initial := call(s, "GET", "/api/admin/alas/permissions", "", admin, key)
	var initialPage M
	if initial.Code != 200 || json.Unmarshal(initial.Body.Bytes(), &initialPage) != nil || len(initialPage["bindings"].([]any)) != 2 {
		t.Fatal("missing accounts")
	}
	for _, raw := range initialPage["bindings"].([]any) {
		a := raw.(M)
		if a["effective"] != false || a["user_active"] != true {
			t.Fatal("unbound account state", a)
		}
	}
	var starts, stops atomic.Int32
	setupRedawn(t, s, func(method string, params M) any {
		if method == "instances.list" {
			state := "stopped"
			if starts.Load() > 0 {
				state = "running"
			}
			return []M{{"name": "Demo", "status": state, "currentTask": "Main", "serial": "10.0.0.7:5555", "info": "private-field"}}
		}
		if params["instance"] != "Demo" {
			t.Error("unbound configuration", params["instance"])
		}
		switch method {
		case "scheduler.start":
			starts.Add(1)
			return M{"instance": "Demo"}
		case "scheduler.stop":
			stops.Add(1)
			return nativeRPCError("CONFLICT")
		default:
			t.Error("unexpected RPC", method)
			return nil
		}
	})
	if _, e := db.Exec(`INSERT INTO devices(id,name,address,created_at) VALUES ('internal','demo','10.0.0.7:5555','today'),('other','second','10.0.0.8:5555','today')`); e != nil {
		t.Fatal(e)
	}
	const permissions = "/api/admin/alas/permissions"
	const run = "/api/alas/toggle"
	const selectConfig = `{"config_name":"Demo","action":"toggle"}`
	const binding = `{"config_name":"Demo","device_id":"internal","username":"viewer"`
	check := func(method, path, payload, sid, secret string, code int, expected string) string {
		t.Helper()
		w := call(s, method, path, payload, sid, secret)
		data := w.Body.String()
		if w.Code != code || !strings.Contains(data, expected) || strings.Contains(data, "private-field") || strings.Contains(data, "5555") || strings.Contains(data, "internal") {
			t.Fatalf("%s %s %d %s", method, path, w.Code, data)
		}
		return data
	}
	check("PUT", permissions, binding+"}", admin, key, 409, "")
	check("POST", run, selectConfig, user, csrf, 403, "")
	check("PUT", permissions, binding+`,"grant_view":true}`, admin, key, 200, `"can_run":false`)
	data := check("GET", "/api/alas/configs", "", user, csrf, 200, `"default_config":"Demo"`)
	var catalog struct {
		Configs []struct {
			ID string `json:"device_id"`
		}
	}
	if json.Unmarshal([]byte(data), &catalog) != nil || len(catalog.Configs) != 1 || !strings.HasPrefix(catalog.Configs[0].ID, "dev_") {
		t.Fatal(data)
	}
	status := "/api/alas/status?config=Demo&device_id=" + catalog.Configs[0].ID
	check("GET", status, "", user, csrf, 200, `"task":"Main"`)
	if err := db.Save(map[string]string{redawnRulesPrefix + "viewer": `{"version":1,"revision":1,"rules":{"Main":false}}`}); err != nil {
		t.Fatal(err)
	}
	check("GET", status, "", user, csrf, 200, `"task":""`)
	check("GET", status, "", admin, key, 200, `"task":"Main"`)
	check("GET", "/api/alas/status?config=Unbound", "", user, csrf, 403, "")
	check("POST", run, selectConfig, user, csrf, 403, "")
	check("PUT", permissions, binding+`,"can_run":true}`, admin, key, 200, `"can_run":true`)
	check("PUT", permissions, strings.Replace(binding, "internal", "other", 1)+"}", admin, key, 409, "alas_binding_move_confirm")
	check("POST", run, selectConfig, user, csrf, 200, `"action":"start"`)
	if starts.Load() != 1 || stops.Load() != 0 {
		t.Fatal("unexpected start or stop", starts.Load(), stops.Load())
	}
	check("POST", run, selectConfig, user, csrf, 200, `"status_code":409`)
	if starts.Load() != 1 || stops.Load() != 1 {
		t.Fatal("started after stop failure")
	}
	if _, e := db.Exec("UPDATE users SET expires_at=1 WHERE username='viewer'"); e != nil {
		t.Fatal(e)
	}
	check("POST", run, selectConfig, user, csrf, 403, "")
	if _, e := db.Exec("UPDATE users SET expires_at=NULL WHERE username='viewer'"); e != nil {
		t.Fatal(e)
	}
	check("PUT", permissions, binding+`,"enabled":false}`, admin, key, 200, `"assignments":[]`)
	var n int
	if e := db.QueryRow("SELECT count(*) FROM user_devices").Scan(&n); e != nil || n != 0 {
		t.Fatal("permission leak", n, e)
	}
	check("POST", run, selectConfig, user, csrf, 403, "")
	if starts.Load() != 1 || stops.Load() != 1 {
		t.Fatal("unexpected task control")
	}
}

// Existing assignments must be removable before reconnecting, including names the WebUI would reject.
func TestRemoveUnverifiedBinding(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	addViewer(t, s)
	if _, err := db.Exec(`INSERT INTO user_alas_configs(username,config_name,config_key,updated_at) VALUES('viewer','old.name','old.name',0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Save(map[string]string{"alas_push_managed:old.name": "previous"}); err != nil {
		t.Fatal(err)
	}
	w := call(s, "PUT", "/api/admin/alas/permissions", `{"username":"viewer","config_name":"old.name","enabled":false}`, admin, key)
	var out struct {
		Cleanup struct{ Status, Reason string } `json:"push_cleanup"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Cleanup.Status != "error" || out.Cleanup.Reason != "partial_failure" {
		t.Fatal(w.Code, w.Body)
	}
	if names, err := s.userConfigNames("viewer"); err != nil || len(names) != 0 {
		t.Fatal("failed remote cleanup restored a revoked binding", names, err)
	}
}
