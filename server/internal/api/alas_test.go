package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Each address resolves to one WebUI origin. A saved login stays at that origin.
func TestRedawnOrigin(t *testing.T) {
	for raw, want := range map[string]string{
		"demo.test":             "http://demo.test:80",
		"https://DEMO.test/":    "https://demo.test:443",
		"http://demo.test:8100": "http://demo.test:8100",
		"alas":                  "http://alas:22267",
		"[::1]":                 "http://[::1]:22267",
		"192.168.1.1":           "http://192.168.1.1:22267",
	} {
		if got := alas.NormalizeURL(raw); got != want {
			t.Fatalf("%q: got %q, want %q", raw, got, want)
		}
	}
	s, _ := fixture(t)
	var contacted atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			contacted.Add(1)
			fmt.Fprint(w, `{"ok":true,"ui":"ReDawnUI"}`)
			return
		case "/api/v1/ws":
		default:
			t.Error("unexpected endpoint")
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		wsjson.Write(ctx, conn, M{"v": 1, "type": "event", "topic": "session", "data": M{"authRequired": true}})
		if _, _, err := conn.Read(ctx); err == nil {
			t.Error("login sent to an unrelated endpoint")
		}
	}))
	defer other.Close()
	first := httptest.NewServer(http.NotFoundHandler())
	defer first.Close()
	client, err := alas.NewRedawnClient(first.URL, "private-demo")
	if err != nil {
		t.Fatal(err)
	}
	v := runtimeSettings{client: client, token: "private-demo", redawnReady: true}
	if got := s.redawnConnection(t.Context(), v, first.URL, nil, nil); got["state"] != "invalid_response" || contacted.Load() != 0 {
		t.Fatal("unexpected response for non-native HTTP endpoint", got)
	}
	if got := s.redawnConnection(t.Context(), v, other.URL, nil, nil); got["state"] != "token_missing" || contacted.Load() != 1 {
		t.Fatal("saved credential changed target", got)
	}
}

// A retained address, credential or same-named binding must never activate an
// older installation. Test both an absent mode row and an explicit old mode.
func TestUnverifiedInstallation(t *testing.T) {
	s, db := fixture(t)
	if e := db.Provision(); e != nil {
		t.Fatal(e)
	}
	sid, csrf := adminSession(t, s)
	const base = "/api/admin/alas"
	var result M
	w := call(s, "GET", base, "", sid, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["settings"].(M)["token_key"] == nil || result["status"].(M)["settings"] == nil || len(result["bindings"].([]any)) != 1 {
		t.Fatal("missing unbound user or ALAS status")
	}
	key := result["settings"].(M)["token_key"].(M)
	if len(key) != 3 || key["source"] != "file" || key["valid"] != true || result["bindings"].([]any)[0].(M)["config_name"] != "" {
		t.Fatal("invalid redacted key state or binding")
	}
	if w := call(s, "GET", base+"/setup", "", sid, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"initial":true`) || !strings.Contains(w.Body.String(), `"mode":"redawn"`) {
		t.Fatal("first-run wizard unavailable")
	}
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer up.Close()
	if _, e := db.Exec(`INSERT INTO user_alas_configs(username,config_name,config_key,can_run,updated_at) VALUES('admin','Demo','demo',1,0)`); e != nil {
		t.Fatal(e)
	}
	stale, e := db.Seal("v1:", "stale-value")
	if e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"", "gyre", "invalid"} {
		seed := map[string]string{
			"alas_token": "private-demo", "alas_base_url": up.URL, "alas_enabled": "true",
			"alas_redawn_url": up.URL, "alas_redawn_ready": "true", redawnSecretKey: stale,
		}
		if mode != "" {
			seed["alas_mode"] = mode
		}
		if e := db.Save(seed); e != nil {
			t.Fatal(e)
		}
		for _, tc := range []struct {
			method, path, data string
			code               int
		}{
			{"GET", "", "", 200},
			{"GET", "/configs", "", 200},
			{"POST", "/setup", `{"mode":"redawn","action":"skip"}`, 200},
			{"PUT", "", `{"mode":"redawn","workbench_alas_visible":true}`, 200},
			{"PUT", "", `{"enabled":true}`, 400},
			{"PUT", "", `{"mode":"redawn","enabled":true}`, 400},
			{"PUT", "", `{"mode":"gyre","enabled":false}`, 400},
			{"PUT", "", `{"mode":"redawn","api_token":"private-demo"}`, 400},
			{"POST", "/check", `{"mode":"redawn","token":""}`, 400},
			{"POST", "/setup", fmt.Sprintf(`{"action":"connect","url":%q,"token":"private-demo"}`, up.URL), 400},
			{"POST", "/setup", fmt.Sprintf(`{"action":"connect","url":%q}`, up.URL), 400},
			{"POST", "/setup", `{"mode":"redawn","action":"install"}`, 400},
		} {
			w := call(s, tc.method, base+tc.path, tc.data, sid, csrf)
			if w.Code != tc.code || strings.Contains(w.Body.String(), "private-demo") || strings.Contains(w.Body.String(), "stale-value") || strings.Contains(w.Body.String(), up.URL) {
				t.Fatalf("unexpected or unsafe %s %s response: %d", tc.method, tc.path, w.Code)
			}
		}
		if _, ok := s.importSections(M{"alas": M{"mode": "redawn", "enabled": true}}, map[string]string{}); ok {
			t.Fatal("import enabled an unverified connection")
		}
		v, e := s.runtimeSettings()
		if e != nil || v.mode != "redawn" || v.enabled || v.configured() || v.tokenSet() || v.keyFailed || v.token != "" || v.base != alas.DefaultURL || v.activeClient().Base != "" {
			t.Fatal("unverified settings used")
		}
		if names, e := s.boundConfigs(); e != nil || len(names) != 1 || names[0] != "Demo" || hits.Load() != 0 || db.Setting("alas_mode", "") != mode || db.Setting(redawnSecretKey, "") != stale || db.Setting("alas_token", "") != "private-demo" {
			t.Fatal("historical data was modified or a stale origin was contacted")
		}
	}
	draft := fmt.Sprintf(`{"mode":"redawn","base_url":%q,"enabled":false}`, up.URL)
	if w := call(s, "PUT", base, draft, sid, csrf); w.Code != 200 {
		t.Fatal("failed to save disabled address", w.Code)
	}
	if v, e := s.runtimeSettings(); e != nil || v.base != up.URL || v.enabled || v.tokenSet() || db.Setting(redawnSecretKey, "") != "" || db.Setting("alas_token", "") != "private-demo" || hits.Load() != 0 {
		t.Fatal("draft address inherited the previous login")
	}
	if e := db.Save(map[string]string{"alas_enabled": "true"}); e != nil {
		t.Fatal(e)
	}
	if v, e := s.runtimeSettings(); e != nil || v.enabled || v.configured() {
		t.Fatal("unverified address enabled by a stale flag")
	}
}
