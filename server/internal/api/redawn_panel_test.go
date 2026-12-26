package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
)

// Exercise both sides of the text protocol without a device or a live ReDawnUI.
func TestRedawnPanelRPC(t *testing.T) {
	s := &Server{root: filepath.Join("..", "..", "..")}
	p := alas.NewPanel("alas", "tablet", "", false, true, false)
	b, err := s.redawnBridge(p, runtimeSettings{token: "not-for-browser"})
	if err != nil || !strings.Contains(string(b.session), `"authRequired":false`) {
		t.Fatal("missing safe session", err)
	}
	request := func(method, params string, forward bool) {
		t.Helper()
		raw := fmt.Sprintf(`{"v":1,"type":"request","id":"x","method":%q,"params":%s}`, method, params)
		local, ok := b.request([]byte(raw))
		if !ok || (local == nil) != forward || !forward && !strings.Contains(string(local), "FORBIDDEN") {
			t.Fatal(method, params, ok, string(local))
		}
	}
	response := func(result string) string {
		t.Helper()
		raw, ok := b.response([]byte(`{"v":1,"type":"response","id":"x","ok":true,"result":` + result + `}`))
		if !ok || !strings.Contains(string(raw), `"ok":true`) {
			t.Fatal(string(raw))
		}
		return string(raw)
	}
	request("scheduler.start", `{"instance":"alas"}`, false)
	request("config.get", `{"instance":"other"}`, false)
	request("schema.get", `{"language":"unknown"}`, false)
	request("search.content", `{"query":"Daily","instance":"alas"}`, false)
	request("preferences.patch", `{"values":false}`, false)
	request("events.subscribe", `{"instance":null,"topics":["logs"]}`, false)
	request("events.subscribe", `{"instance":"other","topics":["instances"]}`, false)
	request("events.subscribe", `{"instance":null,"topics":["instances"]}`, true)
	response(`{"instance":null,"topics":["instances"]}`)
	for _, change := range []string{
		`{"path":"Daily.Scheduler.Enable","value":true}`,
		`{"path":"Daily.Scheduler.NextRun","value":"now","expected":null}`,
		`{"path":"Daily.Scheduler.Enable","expected":null,"value":true},{"path":"Alas.Emulator.Serial","expected":null,"value":"auto"}`,
		`{"path":"Daily.Settings.AdbSerial","expected":null,"value":"auto"}`,
		`{"path":"Daily.Settings.DeviceAddress","expected":null,"value":"auto"}`,
		`{"path":"Daily.Settings.access_token","expected":null,"value":"x"}`,
		`{"path":"Daily..Run","expected":null,"value":false}`,
	} {
		request("config.patch", `{"instance":"alas","changes":[`+change+`]}`, false)
	}
	request("config.patch", `{"instance":"alas","revision":"r","changes":[{"path":"Daily.Scheduler.Enable","value":true}]}`, true)
	if got := response(`{"instance":"alas","values":{"Alas":{"Emulator":{"Serial":"private"}},"Daily":{}},"options":{"Alas.Emulator.Serial":["private"]}}`); strings.Contains(got, "private") || !strings.Contains(got, "Daily") {
		t.Fatal(got)
	}
	request("schema.get", `{"language":"zh-CN"}`, true)
	// Object order (not alphabetical order) determines the native section,
	// group and input order. Include row objects as well as plain task names.
	const schema = `{"menu":{"Alas":{"tasks":["Alas","General","Restart"]},"Main":{},"Daily":{}},"args":{"General":{"Z":{"z":1,"AccessToken":"private","a":null},"A":[{"name":"n","a":1},{"task":"Hook","note":"private"}]},"Alas":{"private":true},"Daily":{}},"translations":{"Menu":{"Alas":"group"},"Task":{"HookOp":"private"}}}`
	const projected = `{"menu":{"Alas":{"tasks":["General","Restart"]},"Main":{},"Daily":{}},"args":{"General":{"Z":{"z":1,"a":null},"A":[{"name":"n","a":1}]},"Daily":{}},"translations":{"Menu":{"Alas":"group"},"Task":{}}}`
	if got := response(schema); !strings.Contains(got, `"result":`+projected) {
		t.Fatal(got)
	}
	request("config.get", `{"instance":"alas"}`, true)
	if got := response(`{"instance":"alas","values":{"hint":"connect [::1]:5555","not-for-browser-key":true,"nested":{"task":"Benchmark"}}}`); !strings.Contains(got, `"connect [device]"`) || !strings.Contains(got, `"task":null`) || strings.Contains(got, "not-for-browser") {
		t.Fatal(got)
	}
	request("instances.list", `{}`, true)
	if got := response(`[{"name":"other"},{"name":"alas","serial":"private","currentTask":"Hook"}]`); !strings.Contains(got, `"name":"alas"`) || strings.Contains(got, "other") || strings.Contains(got, "private") || strings.Contains(got, "Hook") {
		t.Fatal(got)
	}
	p.Run = true
	request("scheduler.start", `{"instance":"alas","extra":true}`, false)
	request("tasks.run", `{"instance":"alas","task":"Benchmark"}`, false)
	request("tasks.run", `{"instance":"alas","task":"Daily"}`, true)
	raw, ok := b.response([]byte(`{"v":1,"type":"response","id":"x","ok":false,"error":{"message":"not-for-browser","details":{"config":"other"},"code":"CONFLICT"}}`))
	if !ok || !strings.Contains(string(raw), "CONFLICT") || strings.Contains(string(raw), "not-for-browser") || strings.Contains(string(raw), "other") {
		t.Fatal(string(raw))
	}
	for _, input := range []string{`"topic":"overview","data":{"instance":"other"}`, `"topic":"preferences","data":{}`, `"topic":"session","data":{"authRequired":true}`} {
		if out, ok := b.response([]byte(`{"v":1,"type":"event","seq":2,` + input + `}`)); !ok || out != nil {
			t.Fatal("unexpected event", string(out))
		}
	}
	raw, ok = b.response([]byte(`{"v":1,"type":"event","seq":3,"topic":"logs","data":{"instance":"alas","entries":[{"text":"connected 10.1.2.3:5555"},{"text":"not-for-browser"},{"text":"safe"},{"text":"HookOp private"},{"text":"Cookie: private"},{"text":"localhost:1234 private"},{"text":"https://site/path?private"}]}}`))
	if !ok || !strings.Contains(string(raw), "safe") || strings.Contains(string(raw), "5555") || strings.Contains(string(raw), "not-for-browser") || strings.Contains(string(raw), "private") {
		t.Fatal(string(raw))
	}
	raw, ok = b.response([]byte(`{"v":1,"type":"event","seq":4,"topic":"statistics","data":{"instance":"alas","revision":"shared-db-metadata"}}`))
	if !ok || !strings.Contains(string(raw), `"revision":"4"`) || strings.Contains(string(raw), "metadata") {
		t.Fatal(string(raw))
	}
	p.Admin = true
	request("schema.get", `{}`, true)
	if got := response(schema); !strings.Contains(got, `"result":`+schema) {
		t.Fatal(got)
	}
	request("scheduler.stop", `{"instance":"other"}`, false)
	for _, method := range []string{"auth.login", "startup.set", "instances.delete", "update.apply", "settings.remote"} {
		request(method, `{"instance":"alas"}`, false)
	}
	if _, ok := b.request([]byte(`{"v":1,"type":"request","id":"x","method":"scheduler.start","params":{"instance":"other","instance":"alas"}}`)); ok {
		t.Fatal("duplicate selector")
	}
}

func TestRedawnPanelGatewayAssets(t *testing.T) {
	const origin = "https://panel.example"
	t.Setenv("ALAS_EMBED_ORIGIN", origin)
	s, sid, _ := nativeFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("selector or credential sent to upstream")
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><script type="module" src="./assets/main.js"></script></head></html>`)
		case "/assets/main.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `export default 1`)
		default:
			t.Error("unexpected route", r.URL.Path)
		}
	}))
	defer upstream.Close()
	if err := s.db.Save(map[string]string{"alas_mode": "redawn", "alas_redawn_url": upstream.URL, "alas_redawn_ready": "true"}); err != nil {
		t.Fatal(err)
	}
	u, _ := s.guard.Session(sid)
	secret := s.gateway.exchange(handoff{hash: u.Hash, user: u.Name, role: u.Role, context: "tab", device: "tablet", name: "Demo"}, false)
	get := func(route string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", origin+"/alas/embed/proxy/"+route, nil)
		r.AddCookie(&http.Cookie{Name: "scrcpygate_alas_sid_tab", Value: secret})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	w := get("?sg_ctx=tab")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `<head><script data-scrcpygate-native-config>`) || !strings.Contains(w.Body.String(), `src="./assets/main.js"`) {
		t.Fatal(w.Code, "invalid document")
	}
	if w = get("assets/main.js"); w.Code != 200 || w.Body.String() != `export default 1` {
		t.Fatal(w.Code, w.Body)
	}
	for _, route := range []string{"", "api/v1/ws", "assets/main.js?config=Other", "api/v1/background/file.svg", "pywebio"} {
		if w = get(route); w.Code != 401 {
			t.Fatal(route, w.Code)
		}
	}
	s.gateway.revoke(u.Name)
	if w = get("assets/main.js"); w.Code != 401 {
		t.Fatal("orphan gateway asset", w.Code)
	}
}
