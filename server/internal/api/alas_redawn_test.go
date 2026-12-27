package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TestRedawnRuntime exercises both credential slots and the distinction between
// a verified loopback session and a cleared or never configured connection.
func TestRedawnRuntime(t *testing.T) {
	s, db := fixture(t)
	if e := db.Provision(); e != nil {
		t.Fatal(e)
	}
	sid, key := adminSession(t, s)
	const secret = "  native value  "
	var anonymous, running atomic.Bool
	var starts atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Alas-Gyre-Token") != "" {
			t.Error("legacy credential sent to native server")
		}
		if r.URL.Path == "/healthz" {
			fmt.Fprint(w, `{"ok":true,"ui":"ReDawnUI"}`)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		wsjson.Write(ctx, conn, M{"v": 1, "type": "event", "topic": "session", "data": M{"authRequired": !anonymous.Load()}})
		for {
			var msg M
			if wsjson.Read(ctx, conn, &msg) != nil {
				return
			}
			var result any
			switch msg["method"] {
			case "auth.login":
				if msg["params"].(M)["password"] != secret || anonymous.Load() {
					t.Error("unexpected native credential")
				}
				result = M{"authenticated": true}
			case "instances.list":
				state := "error"
				if running.Load() {
					state = "running"
				}
				result = []M{{"name": "Demo", "serial": "demo.test:5555", "status": state}}
			case "scheduler.start":
				starts.Add(1)
				running.Store(true)
				result = M{"instance": "Demo"}
			default:
				t.Error("unexpected RPC", msg["method"])
				return
			}
			wsjson.Write(ctx, conn, M{"v": 1, "type": "response", "ok": true, "id": msg["id"], "result": result})
		}
	}))
	defer up.Close()
	legacy, e := db.Seal("v1:", "legacy-value")
	if e != nil || db.Save(map[string]string{"alas_token": legacy}) != nil {
		t.Fatal("seed legacy settings")
	}
	if v, e := s.runtimeSettings(); e != nil || v.mode != "gyre" || !v.tokenSet() {
		t.Fatal("legacy settings not preserved")
	}
	request := func(method, path string, fields M, code int) M {
		t.Helper()
		data, _ := json.Marshal(fields)
		w := call(s, method, "/api/admin/alas"+path, string(data), sid, key)
		var out M
		if w.Code != code || json.Unmarshal(w.Body.Bytes(), &out) != nil || strings.Contains(w.Body.String(), "native value") || strings.Contains(w.Body.String(), "legacy-value") {
			t.Fatalf("unexpected %s %s response, status %d", method, path, w.Code)
		}
		return out
	}
	if request("POST", "/setup", M{"action": "connect", "mode": "redawn", "url": up.URL, "webui_password": secret}, 200)["ok"] != true {
		t.Fatal("native setup")
	}
	v, e := s.runtimeSettings()
	if e != nil || v.token != secret || !v.activeClient().IsRedawn() || db.Setting(redawnSecretKey, "") == secret {
		t.Fatal("native credential not preserved")
	}
	if w := call(s, "GET", "/api/alas/status", "", sid, key); w.Code != 200 || !strings.Contains(w.Body.String(), `"config":"Demo"`) {
		t.Fatal("unbound administrator should see the first real instance")
	}
	if v.preferredInstance([]string{"Demo", "alas"}) != "alas" || v.preferredInstance(nil) != "" {
		t.Fatal("invalid native default instance")
	}
	if status := request("GET", "", nil, 200)["status"].(M); status["config"] != "Demo" || status["status"] != "error" || status["connection_state"] != "connected" {
		t.Fatal("overview should show the first real instance", status)
	}
	if status := request("GET", "?config=missing", nil, 200)["status"].(M); status["config"] != "missing" || status["status"] != "disconnected" || status["connection_state"] != "connected" {
		t.Fatal("overview changed an explicit target", status)
	}
	if _, ok := s.importSections(M{"alas": M{"base_url": v.gyreURL}}, map[string]string{}); ok {
		t.Fatal("settings import redirected a native credential")
	}
	request("PUT", "", M{"mode": "gyre", "clear_token": true}, 400)
	request("PUT", "", M{"mode": "redawn", "webui_password": nil}, 400)
	request("PUT", "", M{"mode": "gyre", "enabled": false}, 200)
	request("PUT", "", M{"mode": "redawn", "enabled": true}, 200)
	if states := s.checkRuntimeHealth(t.Context(), v, nil); states["Demo"] != "error" || starts.Load() != 0 {
		t.Fatal("native health check should report only")
	}
	if _, e := db.Exec(`INSERT INTO user_alas_configs(username,config_name,config_key,can_run,updated_at) VALUES('admin','Demo','demo',1,0);
 INSERT INTO user_alas_preferences(username,restart_on_exit,updated_at) VALUES('admin',1,0)`); e != nil {
		t.Fatal(e)
	}
	p := &page{user: "admin", revoked: make(chan struct{})}
	s.live.register(p)
	s.live.unregister(p)
	s.runExits(t.Context(), time.Now().Add(2*time.Minute))
	if starts.Load() != 1 || v.control(t.Context(), "restart", "Demo", func() bool { return true })["status_code"] != 409 {
		t.Fatal("native exit guard or running restart")
	}
	if e := db.Save(map[string]string{"stop_alas_on_expiry": "true"}); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("UPDATE users SET expires_at=1 WHERE username='admin'"); e != nil {
		t.Fatal(e)
	}
	s.enforceExpiry(t.Context()) // The fixture rejects every scheduler.stop RPC.
	if _, e := db.Exec("UPDATE users SET expires_at=NULL WHERE username='admin'"); e != nil {
		t.Fatal(e)
	}
	anonymous.Store(true)
	request("PUT", "", M{"mode": "redawn", "webui_password": ""}, 200)
	if v, e := s.runtimeSettings(); e != nil || !v.configured() || !v.tokenSet() || db.Setting(redawnSecretKey, "") != "" {
		t.Fatal("verified anonymous connection should be active")
	}
	request("PUT", "", M{"mode": "redawn", "clear_token": true}, 200)
	if v, e := s.runtimeSettings(); e != nil || v.configured() || v.tokenSet() || db.Setting("alas_token", "") != legacy {
		t.Fatal("clearing native setup affected the wrong credential")
	}
}

func TestOverviewTimeout(t *testing.T) {
	s, _ := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	selected := M{"config": "Demo", "status": "idle", "ok": true}
	states := s.configStatuses(ctx, runtimeSettings{enabled: true}, runtimeCatalog{}, selected, []string{"Demo", "Other"})
	if states[0]["status"] != "idle" || states[1]["status"] != "unknown" || states[1]["error"] != nil {
		t.Fatal(states)
	}
}

func TestRedawnInitialSkip(t *testing.T) {
	s, db := fixture(t)
	sid, key := adminSession(t, s)
	skip := func() {
		t.Helper()
		if w := call(s, "POST", "/api/admin/alas/setup", `{"action":"skip","mode":"redawn"}`, sid, key); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	skip()
	if v, e := s.runtimeSettings(); e != nil || v.mode != "redawn" || v.tokenSet() || v.enabled {
		t.Fatal("skip must select native mode without marking it as verified")
	}
	if e := db.Save(map[string]string{"alas_mode": "gyre", "alas_setup_skipped": "false"}); e != nil {
		t.Fatal(e)
	}
	skip()
	if db.Setting("alas_mode", "") != "gyre" {
		t.Fatal("stale skip must preserve an existing mode")
	}
}
