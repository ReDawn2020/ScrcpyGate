package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
)

// Exercise both sides of the text protocol without a device or a live ReDawnUI.
func redawnRPCFixture(t *testing.T, p *alas.Panel, global, personal map[string]bool) (panelBridge, func(string, string, bool), func(string) string) {
	t.Helper()
	s := &Server{root: filepath.Join("..", "..", "..")}
	var rules redawnTaskRules
	if p.Admin {
		db, err := storage.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		s.db = db
	} else {
		var err error
		rules, err = s.loadRedawnRules("")
		if err != nil {
			t.Fatal(err)
		}
		rules.global.Rules, rules.personal.Rules = global, personal
	}
	b, err := s.redawnBridge(p, runtimeSettings{token: "not-for-browser"}, rules)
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
	return b, request, response
}

func TestRedawnPanelRPC(t *testing.T) {
	p := alas.NewPanel("alas", "tablet", "", false, true, false)
	b, request, response := redawnRPCFixture(t, p, nil, nil)
	request("scheduler.start", `{"instance":"alas"}`, false)
	request("config.get", `{"instance":"other"}`, false)
	request("config.export", `{"instance":"alas"}`, false)
	request("instances.delete", `{"instance":"alas","revision":"r"}`, false)
	request("instances.create", `{"name":"other"}`, false)
	request("settings.patch", `{"values":{"Theme":"light"}}`, false)
	for _, method := range []string{"auth.login", "stagger.get", "stagger.save", "settings.remote", "settings.ocrRestart", "update.status", "update.check", "update.apply", "app.restart", "background.gallery.remove"} {
		request(method, `{"instance":"alas"}`, false)
	}
	if local, ok := b.request([]byte(`{"v":1,"type":"request","id":"x","method":"background.access"}`)); !ok || !strings.Contains(string(local), `"token":""`) {
		t.Fatal("ordinary media access must stay local", string(local))
	}
	request("startup.set", `{"instance":"alas","enabled":true}`, false)
	if local, ok := b.request([]byte(`{"v":1,"type":"request","id":"x","method":"settings.get"}`)); !ok || !strings.Contains(string(local), `"groups":[]`) {
		t.Fatal("ordinary settings must stay local", string(local))
	}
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
	const schema = `{"menu":{"Alas":{"tasks":["Alas","General","Restart"]},"Cheat":{"tasks":["Hook"]},"Daily":{"tasks":["Daily","Future"]}},"args":{"General":{"Z":{"z":1,"AccessToken":"private","a":null},"A":[{"name":"n","a":1}]},"Alas":{"private":true},"Daily":{},"Future":{}},"translations":{"Menu":{"Alas":"group","Cheat":"private"},"Task":{"HookOp":"private","Future":"private"}}}`
	const projected = `{"menu":{"Alas":{"tasks":["General","Restart"]},"Daily":{"tasks":["Daily"]}},"args":{"General":{"Z":{"z":1,"a":null},"A":[{"name":"n","a":1}]},"Daily":{}},"translations":{"Menu":{"Alas":"group"},"Task":{}}}`
	if got := response(schema); !strings.Contains(got, `"result":`+projected) {
		t.Fatal(got)
	}
	request("config.get", `{"instance":"alas"}`, true)
	if got := response(`{"instance":"alas","values":{"General":{"Info":{"hint":"connect [::1]:5555","not-for-browser-key":true},"Scheduler":{"Command":"Benchmark"}}}}`); !strings.Contains(got, `"connect [device]"`) || !strings.Contains(got, `"Command":null`) || strings.Contains(got, "not-for-browser") {
		t.Fatal(got)
	}
	request("instances.list", `{}`, true)
	if got := response(`[{"name":"other"},{"name":"alas","serial":"private","currentTask":"Hook"}]`); !strings.Contains(got, `"name":"alas"`) || strings.Contains(got, "other") || strings.Contains(got, "private") || strings.Contains(got, "Hook") {
		t.Fatal(got)
	}
	p.Run = true
	request("scheduler.start", `{"instance":"alas","extra":true}`, false)
	request("tasks.run", `{"instance":"alas","task":"Benchmark"}`, false)
	request("tasks.run", `{"instance":"alas","task":"Future"}`, false)
	request("tasks.run", `{"instance":"alas","task":"daily"}`, false)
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
	if _, ok := b.request([]byte(`{"v":1,"type":"request","id":"x","method":"scheduler.start","params":{"instance":"other","instance":"alas"}}`)); ok {
		t.Fatal("duplicate selector")
	}
}

func TestRedawnPanelLogPrivacy(t *testing.T) {
	const data = `{"instance":"alas","entries":[{"text":"Daily ready"},{"text":"callback https://internal.example/private"},{"text":"WSS://private/path"},{"text":"csrf private"},{"text":"private/path?value"}]}`
	for _, admin := range []bool{false, true} {
		b, request, response := redawnRPCFixture(t, alas.NewPanel("alas", "tablet", "", false, false, admin), nil, nil)
		request("logs.get", `{"instance":"alas"}`, true)
		event, ok := b.response([]byte(`{"v":1,"type":"event","seq":2,"topic":"logs","data":` + data + `}`))
		if !ok {
			t.Fatal("log event rejected")
		}
		for _, got := range []string{response(data), string(event)} {
			if admin {
				if !strings.Contains(got, data) {
					t.Fatal("changed admin logs", got)
				}
			} else if !strings.Contains(got, "Daily ready") || strings.Contains(got, "private") || strings.Count(got, "[redacted]") != 4 {
				t.Fatal("ordinary log projection", got)
			}
		}
	}
}

func TestRedawnPanelTaskVisibility(t *testing.T) {
	p := alas.NewPanel("alas", "tablet", "", true, true, false)
	global := map[string]bool{"Alas": true, "Daily": false, "FleetEquipment": false, "Main": false}
	b, request, response := redawnRPCFixture(t, p, global, map[string]bool{"Main": true})
	request("tasks.run", `{"instance":"alas","task":"Daily"}`, false)
	request("tasks.run", `{"instance":"alas","task":"Main"}`, true)
	if got := response(`{"instance":"alas","currentTask":"Future","tasks":[{"name":"Daily"},{"name":"Future"},{"name":"Main"}],"resources":[{"name":"Daily"}],"emulator":{"Serial":"private"}}`); !strings.Contains(got, `"currentTask":null`) || !strings.Contains(got, `"tasks":[{"name":"Main"}]`) || !strings.Contains(got, `"resources":[{"name":"Daily"}]`) || strings.Contains(got, "private") {
		t.Fatal(got)
	}
	for _, change := range []string{
		`{"path":"Daily.Scheduler.Enable","value":true}`,
		`{"path":"Future.Scheduler.Enable","value":true}`,
		`{"path":"Alas.Error.OnePushConfig","value":"private"}`,
		`{"path":"Alas.Emulator.Serial","value":"private"}`,
		`{"path":"Alas.EmulatorInfo.Path","value":"private"}`,
		`{"path":"General.Scheduler.Command","value":"Main"}`,
		`{"path":"General.TaskBalancer.TaskCall","value":"Daily"}`,
		`{"path":"General.TaskBalancer.TaskCall","value":"Main","expected":"Future"}`,
		`{"path":"General.PublicEmotion.Tasks","value":"Main, Future"}`,
		`{"path":"FleetInfo.FleetRotation.State","value":{}}`,
	} {
		request("config.patch", `{"instance":"alas","revision":"r","changes":[`+change+`]}`, false)
	}
	request("config.patch", `{"instance":"alas","revision":"r","changes":[{"path":"FleetInfo.FleetEquipment.Codes","value":"ok"},{"path":"General.TaskBalancer.TaskCall","value":"Main"}]}`, true)
	got := response(`{"instance":"alas","values":{"Alas":{"Emulator":{"Serial":"private"},"Error":{"OnePushConfig":"private","Notify":true}},"Daily":{"private":{}},"Future":{"private":{}},"FleetInfo":{"FleetEquipment":{"Codes":"safe"}},"General":{"TaskBalancer":{"TaskCall":"Future"},"PublicEmotion":{"Tasks":"Main, Daily"}}},"options":{"FleetInfo.FleetEquipment.Codes":["safe"],"Future.Scheduler.Enable":["private"],"General.TaskBalancer.TaskCall":["Future","Main","Daily"]}}`)
	if strings.Contains(got, "private") || strings.Contains(got, "Future") || strings.Contains(got, "Daily") || !strings.Contains(got, `"Notify":true`) || !strings.Contains(got, `"Codes":"safe"`) || !strings.Contains(got, `"TaskCall":null`) || !strings.Contains(got, `"Tasks":null`) || !strings.Contains(got, `"General.TaskBalancer.TaskCall":["Main"]`) {
		t.Fatal(got)
	}
	request("schema.get", `{}`, true)
	got = response(`{"menu":{"Alas":{"tasks":["Alas","General"]}},"args":{"General":{"TaskBalancer":{"TaskCall":{"value":"Future","option":["Daily","Main"],"option_cn":["Future"]}},"PublicEmotion":{"Tasks":{"value":"Daily"}}},"FleetInfo":{"FleetEquipment":{"Codes":{}}},"Alas":{"Error":{"OnePushConfig":"private"}}},"translations":{"TaskBalancer":{"TaskCall":{"name":"choose","Daily":"private","Main":"ok"}},"PublicEmotion":{"Tasks":{"help":"private"}},"FleetEquipment":{"Codes":"keep"},"Future":{"label":"private"},"Gui":{"label":"ok"}}}`)
	if strings.Contains(got, "private") || strings.Contains(got, "Future") || strings.Contains(got, "Daily") || !strings.Contains(got, `"Codes":"keep"`) || !strings.Contains(got, `"option":["Main"]`) || !strings.Contains(got, `"Gui"`) {
		t.Fatal(got)
	}
	request("search.content", `{"query":"Main"}`, true)
	got = response(`{"tasks":[{"task":"Future","key":"Future"},{"task":"Main","key":"Daily"}],"groups":[{"task":"Main","key":"Daily"},{"task":"Alas","key":"Emulator"}],"options":[{"task":"General","key":"General.PublicEmotion.Tasks","values":"private","help":"private"},{"task":"Main","key":"Future.Scheduler.Enable"},{"task":"Alas","key":"Alas.Error.OnePushConfig"},{"task":"FleetInfo","key":"FleetInfo.FleetEquipment.Codes"}]}`)
	if !strings.Contains(got, `"tasks":[]`) || !strings.Contains(got, `"key":"Daily"`) || !strings.Contains(got, "FleetInfo.FleetEquipment.Codes") || strings.Contains(got, "Future") || strings.Contains(got, "private") || strings.Contains(got, "Emulator") || strings.Contains(got, "OnePushConfig") {
		t.Fatal(got)
	}
	request("statistics.report", `{"instance":"alas","task":"Daily"}`, false)
	request("statistics.resourceFlows", `{"instance":"alas","task":"Future"}`, false)
	request("statistics.report", `{"instance":"alas","task":"Main"}`, true)
	got = response(`{"instance":"alas","filters":{"tasks":["Main","Future"]},"tasks":["Daily","Main"],"records":[{"task":"Future"},{"task":"Main"}],"entries":[{"task":"Daily"}],"flows":[{"task":"Future"}],"series":[{"key":"FleetEquipment","points":[{"source":"Future"},{"source":"Main"}]}]}`)
	if strings.Contains(got, "Daily") || strings.Contains(got, "Future") || strings.Count(got, `"Main"`) != 4 || !strings.Contains(got, "FleetEquipment") {
		t.Fatal(got)
	}
	raw, ok := b.response([]byte(`{"v":1,"type":"event","seq":3,"topic":"logs","data":{"instance":"alas","entries":[{"text":"task: Main"},{"text":"DAILY private"},{"text":"任务调用: Future"},{"text":"Task to call: Future"},{"text":"Future.Scheduler.Enable"},{"text":"private","task":"Future"},{"text":"OnePushConfig private"}]}}`))
	if !ok || !strings.Contains(string(raw), "task: Main") || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "Future") {
		t.Fatal(string(raw))
	}
}

func TestRedawnPanelFeatureGates(t *testing.T) {
	p := alas.NewPanel("alas", "tablet", "", true, true, false)
	b, request, _ := redawnRPCFixture(t, p, nil, map[string]bool{"FleetInfo": false, "StorageStatistics": false})
	for _, method := range []string{"dock.report", "dock.patch", "mind.catalog", "mind.recognize", "fleetTech.report", "fleetTech.patch", "fleetTraining.reset", "statistics.scan", "statistics.report", "statistics.resourceFlows"} {
		request(method, `{"instance":"alas"}`, false)
	}
	request("events.subscribe", `{"instance":"alas","topics":["overview","statistics"]}`, false)
	for _, topic := range []string{"statistics", "subscription.error"} {
		raw, ok := b.response([]byte(`{"v":1,"type":"event","seq":5,"topic":"` + topic + `","data":{"instance":"alas","topic":"statistics"}}`))
		if !ok || raw != nil {
			t.Fatal("statistics push bypass", string(raw))
		}
	}
	raw, ok := b.response([]byte(`{"v":1,"type":"event","seq":6,"topic":"overview","data":{"instance":"alas","tasks":[{"name":"Daily"},{"name":"Future"}],"resources":[{"name":"oil"},{"name":"private","category":"inventory"}]}}`))
	if !ok || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "Future") || !strings.Contains(string(raw), "oil") || !strings.Contains(string(raw), "Daily") {
		t.Fatal(string(raw))
	}
	_, request, response := redawnRPCFixture(t, p, map[string]bool{"DockScan": false}, nil)
	request("dock.report", `{"instance":"alas"}`, false)
	request("mind.catalog", `{"instance":"alas"}`, true)
	response(`{"ships":[]}`)
}

func TestRedawnPanelTinyDroidPermissions(t *testing.T) {
	const scan = `{"instance":"alas","task":"LoginScan"}`
	for _, admin := range []bool{false, true} {
		p := alas.NewPanel("alas", "tablet", "", true, true, admin)
		_, request, _ := redawnRPCFixture(t, p, nil, nil)
		for _, method := range []string{"tinydroid.probe", "tinydroid.control", "redroid.probe", "redroid.control"} {
			request(method, `{"instance":"alas"}`, false)
		}
		request("tasks.run", scan, admin)
	}
	p := alas.NewPanel("alas", "tablet", "", false, true, false)
	_, request, _ := redawnRPCFixture(t, p, nil, map[string]bool{"LoginScan": true})
	request("tasks.run", scan, false)
	p.Run = true
	request("tasks.run", scan, true)
}

func TestRedawnPanelAdminRPC(t *testing.T) {
	// Admin access is independent of the bootstrap selector and binding flags.
	b, request, response := redawnRPCFixture(t, alas.NewPanel("", "", "", false, false, true), nil, nil)
	for _, tc := range []struct{ method, params, result string }{
		{"instances.list", `{}`, `[{"name":"one","currentTask":"Future"},{"name":"two","serial":"127.0.0.1:5555"}]`},
		{"instances.create", `{"name":"two","source":"one"}`, `{"instance":"two","values":{}}`},
		{"config.get", `{"instance":"two"}`, `{"instance":"two","values":{"Remark":{"Boss":{"Password":"example"}}}}`},
		{"config.patch", `{"instance":"two","changes":[]}`, `{"values":{"Remark":{"Boss":{"Password":""}}}}`},
		{"config.export", `{"instance":"two"}`, `{"Remark":{"Boss":{"Password":"example"}}}`},
		{"instances.importable", `{}`, `[{"name":"copy","modified":123}]`},
		{"instances.importConfig", `{"name":"copy","content":"{}"}`, `{"name":"copy"}`},
		{"config.export", `{"instance":"copy"}`, `{"Alas":{"Emulator":{"Serial":"auto"},"Error":{"OnePushConfig":"configured"}},"Daily":{"State":{"Counter":9007199254740993}}}`},
		{"config.patch", `{"instance":"two","changes":[{"path":"FleetInfo.FleetRotation.State","value":{}}]}`, `{"instance":"two","values":{}}`},
		{"schema.get", `{}`, `{"args":{"Future":{},"Alas":{"Emulator":{"Serial":"auto"},"Error":{"OnePushConfig":"configured"}}}}`},
		{"scheduler.stop", `{"instance":"two"}`, `{"instance":"two"}`},
		{"tasks.run", `{"instance":"one","task":"Hook"}`, `{"instance":"one"}`},
		{"startup.set", `{"instance":"two","enabled":true,"remember":true}`, `{"enabled":true,"remember":true}`},
		{"instances.delete", `{"instance":"copy","revision":"r"}`, `{"deleted":"copy"}`},
		{"events.subscribe", `{"instance":"two","topics":["instances","overview","logs","statistics"]}`, `{"instance":"two","topics":["instances","overview","logs","statistics"]}`},
		{"settings.get", `{}`, `{"groups":[{"key":"Remote","fields":[{"key":"SSHServer","value":"host:22"}]}],"ocr":{"state":"ready"},"remote":{"state":"connected"},"sshServers":["host:22"]}`},
		{"settings.patch", `{"values":{"Theme":"light","SSHServer":"host:22"}}`, `{"updated":["Theme","SSHServer"]}`},
		{"settings.remote", `{"values":{"EnableRemoteAccess":true}}`, `{"updated":["EnableRemoteAccess"],"remote":{"enabled":true}}`},
		{"settings.ocrPatch", `{"values":{"UseOcrServer":true}}`, `{"updated":["UseOcrServer"]}`},
		{"settings.ocrRestart", `{}`, `{"state":"starting"}`},
		{"stagger.get", `{}`, `{"revision":1,"enabled":false,"limit":2,"alwaysOn":[],"exemptTasks":[],"groups":[]}`},
		{"stagger.save", `{"revision":1,"enabled":true,"limit":2,"alwaysOn":["one"],"exemptTasks":[],"groups":[]}`, `{"revision":2,"enabled":true}`},
		{"update.status", `{}`, `{"state":"ready"}`},
		{"update.check", `{}`, `{"confirmationId":"confirm"}`},
		{"update.apply", `{"confirmAlignment":true,"confirmationId":"confirm"}`, `{"state":"running"}`},
		{"app.restart", `{}`, `{"state":"restarting"}`},
		{"preferences.get", `{"initial":{"theme":"light"}}`, `{"revision":1,"values":{"theme":"light"}}`},
		{"preferences.patch", `{"values":{"theme":"dark"}}`, `{"revision":2,"values":{"theme":"dark"}}`},
		{"background.access", `{}`, `{"token":"upstream-media-grant"}`},
		{"background.gallery.list", `{}`, `[{"id":"a"}]`},
		{"background.gallery.remove", `{"id":"a"}`, `{"removed":true}`},
	} {
		request(tc.method, tc.params, true)
		if got := response(tc.result); !strings.Contains(got, `"result":`+tc.result) {
			t.Fatal(tc.method, got)
		}
	}
	for _, payload := range []string{
		`"topic":"instances","data":[{"name":"one"},{"name":"two"}]`,
		`"topic":"overview","data":{"instance":"two","tasks":[{"name":"Hook"}]}`,
		`"topic":"logs","data":{"instance":"two","entries":[{"text":"Emulator: localhost:5555"}]}`,
		`"topic":"statistics","data":{"instance":"two","revision":"native"}`,
		`"topic":"preferences","data":{"revision":3,"values":{}}`,
		`"topic":"language","data":{"language":"zh-CN"}`,
		`"topic":"subscription.error","data":{"topic":"instances","message":"native"}`,
	} {
		event := `{"v":1,"type":"event","seq":2,` + payload + `}`
		if raw, ok := b.response([]byte(event)); !ok || string(raw) != event {
			t.Fatal(payload, string(raw))
		}
	}
}

func TestRedawnPanelAdminSession(t *testing.T) {
	b, request, response := redawnRPCFixture(t, alas.NewPanel("one", "", "", true, true, true), nil, nil)
	for _, method := range []string{"auth.login", "auth.logout", "unknown.rpc"} {
		request(method, `{}`, false)
	}
	for _, key := range []string{"Password", "WebuiPassword"} {
		request("settings.patch", `{"values":{"`+key+`":"new"}}`, false)
	}
	for _, frame := range []string{
		`{"v":1,"type":"event","seq":2,"topic":"session","data":{"authRequired":true}}`,
		`{"v":1,"type":"response","id":"x","ok":true,"result":{"authenticated":true}}`,
	} {
		if raw, ok := b.response([]byte(frame)); !ok || raw != nil {
			t.Fatal(string(raw))
		}
	}
	request("config.get", `{"instance":"one"}`, true)
	if got := response(`{"values":{"Remark":{"Boss":{"Password":"not-for-browser"}}}}`); !strings.Contains(got, `"[redacted]"`) {
		t.Fatal("login secret leaked")
	}
	request("settings.get", `{}`, true)
	if got, ok := b.response([]byte(`{"v":1,"type":"response","id":"x","ok":true,"result":{"Password":"private"}}`)); !ok || !strings.Contains(string(got), "FORBIDDEN") || strings.Contains(string(got), "private") {
		t.Fatal("sensitive response must fail without disconnecting")
	}
	request("update.apply", `{}`, true)
	raw, ok := b.response([]byte(`{"v":1,"type":"response","id":"x","ok":false,"error":{"code":"ALIGNMENT_REQUIRED","message":"echo not-for-\u0062rowser","details":{"confirmationId":"confirm"}}}`))
	if !ok || !strings.Contains(string(raw), `"message":"[redacted]","details":{"confirmationId":"confirm"}`) {
		t.Fatal(string(raw))
	}
	request("settings.get", `{}`, true)
	if got := response(`{"notice":"not-for-browser","remote":{"enabled":true}}`); strings.Contains(got, "not-for-browser") || !strings.Contains(got, `"enabled":true`) {
		t.Fatal(got)
	}
	raw, ok = b.response([]byte(`{"v":1,"type":"event","seq":3,"topic":"logs","data":{"entries":[{"text":"login: not-for-browser"}]}}`))
	if !ok || !strings.Contains(string(raw), `"text":"[redacted]"`) {
		t.Fatal(string(raw))
	}
}

func TestRedawnPanelGatewayAssets(t *testing.T) {
	const origin = "https://panel.example"
	t.Setenv("ALAS_EMBED_ORIGIN", origin)
	s, sid, _ := nativeFixture(t)
	serveNativePanel(t, s)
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
	for _, route := range []string{"", "api/v1/ws", "assets/main.js?config=Other", "api/v1/background/file.svg", "js/main.js"} {
		if w = get(route); w.Code != 401 {
			t.Fatal(route, w.Code)
		}
	}
	s.gateway.revoke(u.Name)
	if w = get("assets/main.js"); w.Code != 401 {
		t.Fatal("orphan gateway asset", w.Code)
	}
}

func TestRedawnGallery(t *testing.T) {
	s, viewer, _ := nativeFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer media-grant" || r.Header.Get("Cookie") != "" || r.Header.Get("X-CSRF-Token") != "" || r.URL.Query().Has("token") {
			t.Error("unexpected ticket or forwarded session")
		}
		if r.Method == "POST" {
			if r.URL.Query().Get("name") != "test photo.png" || r.Header.Get("Origin") != "http://"+r.Host || r.ContentLength != 3 {
				t.Error("wrong gallery upload")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{}`)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "video.mp4", time.Time{}, strings.NewReader("video"))
	}))
	defer upstream.Close()
	configurePanel(t, s, upstream.URL)
	const root = "/alas/embed/proxy/api/v1/backgrounds"
	const media = root + "/0123456789abcdef0123456789abcdef?token=media-grant"
	if w := call(s, "GET", media, "", viewer, ""); w.Code != 403 {
		t.Fatal("viewer gallery", w.Code)
	}
	login := call(s, "POST", "/api/auth/login", `{"username":"admin","password":"demo-login-password"}`, "", "")
	if login.Code != 200 {
		t.Fatal("login", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	u, _ := s.guard.Session(cookie.Value)
	if w := call(s, "POST", root, "abc", cookie.Value, ""); w.Code != 400 {
		t.Fatal("gallery upload without Gate CSRF", w.Code)
	}
	if w := call(s, "GET", strings.SplitN(media, "?", 2)[0], "", cookie.Value, ""); w.Code != 403 {
		t.Fatal("gallery read without media grant", w.Code)
	}
	for _, method := range []string{"GET", "POST"} {
		r := httptest.NewRequest(method, "http://localhost"+media, nil)
		r.Header.Set("Range", "bytes=1-2")
		if method == "POST" {
			r = httptest.NewRequest(method, "http://localhost"+root+"?name=test+photo.png&mime=image%2Fpng", strings.NewReader("abc"))
			r.Header.Set("Origin", "http://localhost")
			r.Header.Set("Authorization", "Bearer media-grant")
			r.Header.Set("X-CSRF-Token", u.CSRF)
		}
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if method == "GET" && (w.Code != 206 || w.Body.String() != "id") || method == "POST" && w.Code != 200 {
			t.Fatal(method, w.Code, w.Body)
		}
	}
}
