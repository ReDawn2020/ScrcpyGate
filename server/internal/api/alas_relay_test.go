package api

import (
	"encoding/json"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
	"strings"
	"sync"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/notification"
	"go.yaml.in/yaml/v3"
)

// TestALASRelay exercises the real router and the native ReDawnUI WebSocket.
func TestALASRelay(t *testing.T) {
	s, db := fixture(t)
	if err := db.Provision(); err != nil {
		t.Fatal(err)
	}
	admin, csrf := adminSession(t, s)
	viewer, viewerCSRF := addViewer(t, s)
	var mu sync.Mutex
	running := true
	const original = "provider: custom\nurl: https://example.org/private"
	fields := map[string]string{"Demo": "provider: null", "Shared": original}
	calls := 0
	setupRedawn(t, s, func(method string, params M) any {
		mu.Lock()
		defer mu.Unlock()
		calls++
		name, _ := params["instance"].(string)
		switch method {
		case "instances.list":
			status := "stopped"
			if running {
				status = "running"
			}
			return []M{{"name": "Demo", "status": status}, {"name": "Shared", "status": "error"}}
		case "config.get":
			return M{"instance": name, "revision": "current", "values": M{"Alas": M{"Error": M{"OnePushConfig": fields[name]}}}}
		case "config.patch":
			changes := params["changes"].([]any)
			change := changes[0].(M)
			if len(changes) != 1 || change["path"] != "Alas.Error.OnePushConfig" || change["expected"] != fields[name] || name == "Demo" && running {
				t.Error("unscoped patch or stale state")
				return nativeRPCError("CONFLICT")
			}
			fields[name] = change["value"].(string)
			return M{"instance": name}
		}
		t.Error("unexpected RPC", method)
		return nil
	})
	if _, err := db.Exec(`INSERT INTO devices(id,name,address,created_at) VALUES('id','Phone','10.0.0.1:5555','today');
	INSERT INTO user_devices(username,device_id,can_view) VALUES('viewer','id',1);
	INSERT INTO user_alas_configs(username,config_name,config_key,device_id,updated_at) VALUES
	('viewer','Demo','demo','id',1),('viewer','Shared','shared','id',1),('admin','Shared','shared','id',1)`); err != nil {
		t.Fatal(err)
	}
	q := notification.Queue{DB: db, Root: s.root}
	if err := q.Save(notification.Config{Provider: "custom", URL: "https://example.org/hook", Enabled: true, Events: []string{"alas_error"}}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/alas/relay"
	const enable = `{"enabled":true,"origin":"http://scrcpygate:5000"}`
	if w := call(s, "PUT", path, enable, viewer, viewerCSRF); w.Code != 403 {
		t.Fatal(w.Code)
	}
	request := func(body string) string {
		t.Helper()
		w := call(s, "PUT", path, body, admin, csrf)
		if w.Code != 200 || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body)
		}
		return w.Body.String()
	}
	syncNow := func() {
		t.Helper()
		v, err := s.runtimeSettings()
		if err != nil {
			t.Fatal(err)
		}
		s.syncRelays(t.Context(), v)
	}
	syncNow()
	if calls != 0 || db.Setting(relayURL, "") != "" {
		t.Fatal("relay should be opt-in")
	}
	if w := call(s, "PUT", path, enable, admin, ""); w.Code != 400 {
		t.Fatal("missing CSRF", w.Code)
	}
	request(enable)
	if w := call(s, "PUT", "/api/admin/alas", "{\"enabled\":false}", admin, csrf); w.Code != 409 {
		t.Fatal("disabled during relay", w.Code)
	}
	if w := call(s, "PUT", "/api/admin/push/alas-template", "{}", admin, csrf); w.Code != 409 {
		t.Fatal("overwrote template", w.Code)
	}
	syncNow()
	mu.Lock()
	if fields["Demo"] != "provider: null" || fields["Shared"] != original {
		t.Error("overwrote a running or manual configuration")
	}
	running = false
	mu.Unlock()
	syncNow()
	var cfg struct {
		Provider, URL string
		Data          map[string]string
	}
	mu.Lock()
	raw := fields["Demo"]
	mu.Unlock()
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil || cfg.Provider != "custom" || cfg.URL != "http://scrcpygate:5000"+relayPath || cfg.Data["token"] == "" {
		t.Fatal("invalid custom configuration", err)
	}
	mu.Lock()
	before := calls
	mu.Unlock()
	syncNow()
	mu.Lock()
	if calls != before {
		t.Error("polled a settled instance")
	}
	mu.Unlock()
	token := cfg.Data["token"]
	if !strings.HasPrefix(db.Setting("alas_relay_backup:demo", ""), "r1:") || strings.Contains(db.Setting("alas_relay:demo", ""), token) {
		t.Fatal("unsealed backup or token")
	}

	post := func(title, secret string, code int) {
		t.Helper()
		body, _ := json.Marshal(M{"token": secret, "title": title, "content": "ScriptError"})
		w := call(s, "POST", relayPath, string(body), "", "")
		if w.Code != code || strings.Contains(w.Body.String(), secret) {
			t.Fatal(w.Code, w.Body)
		}
	}
	post("Alas <Demo> crashed", strings.Repeat("a", 43), 403)
	post("Alas <Demo> campaign finished", token, 200)
	post("Alas <Demo> crashed", token, 200)
	post("Alas <Demo> crashed", token, 200)
	var notices, queued int
	if err := db.QueryRow("SELECT count(*) FROM user_notifications WHERE kind='alas_message' AND json_extract(data_json,'$.device')='Phone'").Scan(&notices); err != nil || notices != 4 {
		t.Fatal("inbox", notices, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM push_deliveries WHERE event='alas_error' AND username='admin' AND data_json LIKE '%Phone · Demo · ScriptError%'").Scan(&queued); err != nil || queued != 1 {
		t.Fatal("queue", queued, err)
	}
	if _, err := db.Exec("UPDATE user_devices SET can_view=0,can_control=0"); err != nil {
		t.Fatal(err)
	}
	post("Access revoked", token, 200)
	if err := db.QueryRow("SELECT count(*) FROM user_notifications WHERE username='viewer' AND kind='alas_message'").Scan(&notices); err != nil || notices != 2 {
		t.Fatal("delivery after revocation", notices, err)
	}
	if err := db.Save(map[string]string{"alas_redawn_ready": "false"}); err != nil {
		t.Fatal(err)
	}
	post("Unverified", token, 403)
	if err := db.Save(map[string]string{"alas_redawn_ready": "true"}); err != nil {
		t.Fatal(err)
	}
	post("Alas <Demo>: Scheduler Stuck", token, 200)
	post("ALAS++ <Demo> instance restarted too many times", token, 200)
	post("ALAS++ <Demo> instance auto restarted", token, 200)
	post("Alas <Shared> crashed", token, 200)
	if err := db.QueryRow("SELECT count(*) FROM push_deliveries WHERE event='alas_error'").Scan(&queued); err != nil || queued != 3 {
		t.Fatal("native alerts", queued, err)
	}
	policy, err := s.redawnPanelPolicy()
	if err != nil {
		t.Fatal(err)
	}
	tab := redawnTab{policy: policy, relayManaged: s.relayManaged}
	if tab.adminMethod("instances.create", M{"source": "Demo"}) || tab.adminMethod("instances.delete", M{"instance": "Demo"}) || !tab.adminMethod("instances.create", M{"source": "Shared"}) {
		t.Fatal("managed instance copied or deleted")
	}
	var state relayRecord
	if err := json.Unmarshal([]byte(db.Setting("alas_relay:shared", "")), &state); err != nil || state.State != "manual" {
		t.Fatal(state, err)
	}
	request(`{"enabled":true,"origin":"http://scrcpygate:5000","replace":"Shared","revision":"` + state.Revision + `"}`)
	syncNow()
	mu.Lock()
	if fields["Shared"] == original || fields["Shared"] == raw {
		t.Error("missing independent relay")
	}
	fields["Demo"] = "provider: manually-changed"
	mu.Unlock()
	if w := call(s, "POST", path, "{}", admin, csrf); w.Code != 200 || strings.Contains(w.Body.String(), token) {
		t.Fatal("review", w.Code)
	}
	post("Alas <Demo> crashed", token, 403)
	if strings.Contains(request(`{"enabled":false}`), token) {
		t.Fatal("token disclosed")
	}
	post("Alas <Demo> crashed", token, 403)
	syncNow()
	mu.Lock()
	defer mu.Unlock()
	if fields["Shared"] != original || fields["Demo"] != "provider: manually-changed" {
		t.Fatal("restore changed a manual edit or lost the original")
	}
}

func TestRelayRebindAndRecovery(t *testing.T) {
	s, db := fixture(t)
	if err := db.Provision(); err != nil {
		t.Fatal(err)
	}
	sid, csrf := adminSession(t, s)
	addViewer(t, s)
	const previous = "provider: gocqhttp\nuser_id: 123456"
	const path = "/api/admin/alas/relay"
	var lock sync.Mutex
	field := previous
	missing, offline, conflict := false, false, true
	setupRedawn(t, s, func(method string, p M) any {
		lock.Lock()
		defer lock.Unlock()
		switch method {
		case "instances.list":
			if offline {
				return nativeRPCError("UNAVAILABLE")
			}
			if missing {
				return []M{}
			}
			return []M{{"name": "alpha", "status": "stopped"}}
		case "config.get":
			return M{"instance": "alpha", "revision": "1", "values": M{"Alas": M{"Error": M{"OnePushConfig": field}}}}
		case "config.patch":
			change := p["changes"].([]any)[0].(M)
			if field != change["expected"] {
				t.Error("stale patch")
			}
			if conflict {
				conflict = false
				return nativeRPCError("CONFLICT")
			}
			field = change["value"].(string)
			return M{"instance": "alpha"}
		}
		t.Error(method)
		return nil
	})
	if _, e := db.Exec("UPDATE users SET qq='123456' WHERE username='viewer'; INSERT INTO user_alas_configs(username,config_name,config_key,updated_at) VALUES('viewer','alpha','alpha',1)"); e != nil {
		t.Fatal(e)
	}
	if err := db.Save(map[string]string{"alas_push_managed:alpha": storage.Digest(previous), "alas_push_recipient_user:alpha": "viewer", templateKey: "{\"config_name\":\"source\",\"recipient_field\":\"user_id\"}"}); err != nil {
		t.Fatal(err)
	}
	if s.staleRecipient("alpha", previous) {
		t.Fatal("valid recipient suppressed")
	}
	v, err := s.runtimeSettings()
	if err != nil {
		t.Fatal(err)
	}
	put := func(m M, want int) {
		t.Helper()
		raw, _ := json.Marshal(m)
		if w := call(s, "PUT", path, string(raw), sid, csrf); w.Code != want {
			t.Fatal(w.Code, w.Body)
		}
	}
	enable := M{"enabled": true, "origin": "http://localhost:5000"}
	put(enable, 200)
	s.syncRelays(t.Context(), v)
	var rec relayRecord
	if json.Unmarshal([]byte(db.Setting("alas_relay:alpha", "")), &rec) != nil || rec.State != "manual" {
		t.Fatal("template not preserved")
	}
	put(M{"enabled": true, "origin": enable["origin"], "replace": "alpha", "revision": "stale"}, 409)
	put(M{"enabled": true, "origin": enable["origin"], "replace": "alpha", "revision": rec.Revision}, 200)
	s.syncRelays(t.Context(), v)
	sealed := db.Setting("alas_relay_backup:alpha", "")
	if sealed == "" || strings.Contains(sealed, "123456") {
		t.Fatal("no encrypted journal after conflict")
	}
	s.syncRelays(t.Context(), v)
	if sealed != db.Setting("alas_relay_backup:alpha", "") {
		t.Fatal("lost previous value after retry")
	}
	if _, err = db.Exec("UPDATE user_alas_configs SET username='admin' WHERE config_key='alpha'"); err != nil {
		t.Fatal(err)
	}
	put(M{"enabled": false}, 200)
	s.syncRelays(t.Context(), v)
	lock.Lock()
	if field != "provider: null" {
		t.Error("restored the previous owner's QQ")
	}
	lock.Unlock()
	if s.relayBusy() {
		t.Fatal("restore incomplete")
	}
	put(enable, 200)
	s.syncRelays(t.Context(), v)
	lock.Lock()
	missing = true
	lock.Unlock()
	put(M{"enabled": false}, 200)
	s.syncRelays(t.Context(), v)
	lock.Lock()
	offline = true
	lock.Unlock()
	put(M{"enabled": false, "forget": "alpha"}, 409)
	if !s.relayManaged("alpha") {
		t.Fatal("offline response discarded backup")
	}
	lock.Lock()
	offline = false
	lock.Unlock()
	put(M{"enabled": false, "forget": "alpha"}, 200)
	if s.relayBusy() {
		t.Fatal("missing instance blocks recovery")
	}
}
