package api

import (
	"encoding/json"
	"fmt"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TestRedawnRuntime distinguishes a verified loopback session from a cleared
// connection and checks that old credentials stay isolated.
func TestRedawnRuntime(t *testing.T) {
	s, db := fixture(t)
	if e := db.Provision(); e != nil {
		t.Fatal(e)
	}
	sid, key := adminSession(t, s)
	const secret = "  native value  "
	var anonymous, running atomic.Bool
	var starts, diagnostics atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" || strings.Contains(fmt.Sprint(r.Header), "legacy-value") {
			t.Error("unexpected HTTP credential")
		}
		if r.URL.Path == "/healthz" {
			fmt.Fprint(w, `{"ok":true,"ui":"ReDawnUI","runtimeEnabled":false}`)
			return
		}
		if r.URL.Path != "/api/v1/ws" {
			t.Error("unexpected upstream request")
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
			case "launcher.status":
				switch diagnostics.Add(1) {
				case 1:
					result = M{"connected": true, "launcherVersion": "native value"}
				case 2:
					result = M{"connected": false}
				case 3:
					result = M{"connected": "false"}
				default:
					return // Standalone WebUI without launcher support.
				}
			case "config.get":
				result = M{"instance": "Demo", "revision": "r1", "values": M{"Alas": M{"Scheduler": M{"Enable": false}}}}
			case "config.patch":
				params := msg["params"].(M)
				changes := params["changes"].([]any)
				if params["revision"] != "r1" || params["instance"] != "Demo" || len(changes) != 1 || changes[0].(M)["path"] != "Alas.Scheduler.Enable" || changes[0].(M)["value"] != true {
					t.Error("expected one field change with a matching revision")
				}
				result = M{"instance": "Demo", "revision": "r2", "values": M{"Alas": M{"Scheduler": M{"Enable": true}}}}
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
	if v, e := s.runtimeSettings(); e != nil || v.mode != "redawn" || v.tokenSet() || v.enabled || v.token != "" {
		t.Fatal("an old credential must not configure a connection")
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
	if e != nil || v.token != secret || !v.configured() || v.activeClient().Base != up.URL || db.Setting(redawnSecretKey, "") == secret || db.Setting("alas_mode", "") != "redawn" {
		t.Fatal("native credential not preserved")
	}
	if request("GET", "/setup", nil, 200)["initial"] != false || diagnostics.Load() != 0 {
		t.Fatal("saved setup unavailable")
	}
	for _, want := range []any{true, false, nil, nil} {
		out := request("POST", "/check", M{}, 200)
		if out["state"] != "connected" || out["runtime_enabled"] != false || out["launcher_connected"] != want {
			t.Fatal("optional launcher diagnostics corrupted the WebUI result", out)
		}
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
	for _, input := range []M{
		{"base_url": up.URL}, {"mode": "other"}, {"mode": "redawn", "base_url": alas.DefaultURL},
		{"mode": "redawn", "redawn_url": alas.DefaultURL}, {"mode": "redawn", "alas_redawn_ready": true},
		{"mode": "redawn", "webui_password": secret}, {"mode": "redawn", "clear_token": true},
	} {
		if _, ok := s.importSections(M{"alas": input}, map[string]string{}); ok {
			t.Fatal("settings import accepted an untrusted connection")
		}
	}
	if _, ok := s.importSections(M{"alas": v.public()}, map[string]string{}); !ok {
		t.Fatal("native settings did not round-trip")
	}
	if request("GET", "/config?config=Demo", nil, 200)["revision"] != "r1" {
		t.Fatal("missing native configuration revision")
	}
	save := M{"source": "Demo", "data": M{"Alas": M{"Scheduler": M{"Enable": true}}}}
	if request("PUT", "/config", save, 200)["status_code"] != float64(409) {
		t.Fatal("save without revision accepted")
	}
	save["revision"] = "r1"
	if request("PUT", "/config", save, 200)["revision"] != "r2" {
		t.Fatal("guarded config patch failed")
	}
	request("PUT", "", M{"mode": "gyre", "clear_token": true}, 400)
	request("PUT", "", M{"mode": "redawn", "webui_password": nil}, 400)
	request("PUT", "", M{"mode": "redawn", "enabled": false, "base_url": up.URL + "/"}, 200)
	if saved, err := s.runtimeSettings(); err != nil || saved.enabled || !saved.redawnReady || saved.token != secret {
		t.Fatal("disabling the same normalized origin discarded its verified credential")
	}
	request("PUT", "", M{"mode": "redawn", "enabled": true}, 200)
	if states := s.checkRuntimeHealth(t.Context(), v); states["Demo"] != "error" || starts.Load() != 0 || diagnostics.Load() != 4 {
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
	if request("PUT", "/config", save, 200)["status_code"] != float64(409) {
		t.Fatal("running instance accepted a config patch")
	}
	anonymous.Store(true)
	request("PUT", "", M{"mode": "redawn", "webui_password": ""}, 200)
	if v, e := s.runtimeSettings(); e != nil || !v.configured() || !v.tokenSet() || db.Setting(redawnSecretKey, "") != "" {
		t.Fatal("verified anonymous connection should be active")
	}
	request("PUT", "", M{"mode": "redawn", "clear_token": true}, 200)
	if v, e := s.runtimeSettings(); e != nil || v.enabled || v.configured() || v.tokenSet() || db.Setting("alas_token", "") != legacy {
		t.Fatal("clearing native setup affected the wrong credential")
	}
}

func TestUnavailableRedawnCatalog(t *testing.T) {
	s, _ := fixture(t)
	v := runtimeSettings{enabled: true, redawnReady: true, mode: "redawn", client: alas.Client{Base: alas.DefaultURL}}
	selected := v.overviewStatus(t.Context(), "Demo", runtimeCatalog{})
	states := s.configStatuses(t.Context(), v, runtimeCatalog{}, selected, []string{"Demo", "Other"})
	if selected["status"] != "unknown" || states == nil || len(states) != 0 {
		t.Fatal("failed catalog must not fabricate per-instance statuses", selected, states)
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
	if mode, initial, e := s.initialRuntime(); e != nil || mode != "redawn" || !initial {
		t.Fatal("missing first-run wizard")
	}
	skip()
	if v, e := s.runtimeSettings(); e != nil || v.mode != "redawn" || db.Setting("alas_mode", "") != "" || db.Setting("alas_setup_skipped", "") != "true" || v.tokenSet() || v.enabled {
		t.Fatal("skip must not mark a connection as verified")
	}
	if e := db.Save(map[string]string{"alas_mode": "gyre", "alas_setup_skipped": "false"}); e != nil {
		t.Fatal(e)
	}
	skip()
	if db.Setting("alas_mode", "") != "gyre" {
		t.Fatal("stale skip must preserve an existing mode")
	}
}

func TestSchedulerUsesNativeStatus(t *testing.T) {
	s, _ := fixture(t)
	sid, key := adminSession(t, s)
	var calls atomic.Int32
	setupRedawn(t, s, func(method string, params M) any {
		calls.Add(1)
		if method != "scheduler.start" || params["instance"] != "Demo" {
			t.Error(method)
		}
		return M{"instance": "Demo", "status": "running", "emulator": "private", "tasks": []string{"private"}}
	})
	w := call(s, "POST", "/api/alas/toggle", `{"config_name":"Demo","action":"start"}`, sid, key)
	if w.Code != 200 || calls.Load() != 1 || !strings.Contains(w.Body.String(), `"status":"running"`) || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, calls.Load(), w.Body)
	}
}
