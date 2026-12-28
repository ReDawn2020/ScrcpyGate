package api

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDashboardNativePolling(t *testing.T) {
	s, _ := fixture(t)
	admin, key := adminSession(t, s)
	var calls atomic.Int32
	setupRedawn(t, s, func(method string, _ M) any {
		if method != "instances.list" {
			t.Error(method)
		}
		calls.Add(1)
		return []M{{"name": "甲", "status": "running", "serial": "private-serial"}}
	})
	for _, step := range []struct {
		mode string
		want int32
	}{{"0", 0}, {"1", 1}, {"auto", 1}, {"1", 2}} {
		w := call(s, "GET", "/api/admin/dashboard/snapshot?runtime="+step.mode, "", admin, key)
		var out struct{ Alas M }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || calls.Load() != step.want || strings.Contains(w.Body.String(), "private-serial") {
			t.Fatal(step, w.Code, calls.Load())
		}
		if step.want > 0 {
			row := out.Alas["config_statuses"].([]any)[0].(M)
			if row["status"] != "running" || row["checked_at"] != out.Alas["checked_at"] || row["checked_at"].(float64) <= 0 {
				t.Fatal(row)
			}
		}
	}
}

func TestAlasLocalSettings(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	viewer, csrf := addViewer(t, s)
	const path = "/api/admin/alas?settings=1&refresh=1"
	if w := call(s, "GET", path, "", viewer, csrf); w.Code != 403 {
		t.Fatal("ordinary user saw connection settings", w.Code)
	}
	url := setupRedawn(t, s, func(method string, _ M) any {
		t.Error("unexpected discovery", method)
		return []M{}
	})
	for _, raw := range []string{"", "v1:broken-credential"} {
		if err := db.Save(map[string]string{redawnSecretKey: raw}); err != nil {
			t.Fatal(err)
		}
		w := call(s, "GET", path, "", admin, key)
		var out M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out) != 1 || strings.Contains(w.Body.String(), "broken-credential") {
			t.Fatal("expected only redacted local settings", w.Code)
		}
		settings, _ := out["settings"].(M)
		if settings["mode"] != "redawn" || settings["base_url"] != url || settings["token_set"] != true || settings["token_key"] == nil || settings["token_error"] != (raw != "") {
			t.Fatal("missing local repair information")
		}
	}
	w := call(s, "PUT", "/api/admin/alas?overview=1", `{"mode":"redawn","clear_token":true}`, admin, key)
	var saved struct {
		Settings                    M
		Users, Devices, Assignments []M
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Settings["token_set"] != false || len(saved.Users) == 0 || saved.Devices == nil || saved.Assignments == nil {
		t.Fatal("repair did not return a complete editor snapshot", w.Code)
	}
}

func TestAlasEditorOverview(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	viewer, csrf := addViewer(t, s)
	const path = "/api/admin/alas?overview=1&refresh=1"
	if w := call(s, "GET", path, "", viewer, csrf); w.Code != 403 {
		t.Fatal("ordinary user saw the administrator overview", w.Code)
	}
	var calls atomic.Int32
	setupRedawn(t, s, func(method string, _ M) any {
		if method != "instances.list" {
			t.Error("unexpected overview RPC", method)
		}
		calls.Add(1)
		return []M{{"name": "甲", "status": "running", "currentTask": "Exercise", "serial": "private-serial"}, {"name": "乙", "status": "stopped"}}
	})
	for _, q := range []string{
		`INSERT INTO devices(id,name,address,enabled,created_at) VALUES ('private-a','A','10.0.0.1:5555',1,'today'),('private-b','B','10.0.0.2:5555',0,'today'),('private-c','C','10.0.0.3:5555',1,'today')`,
		`INSERT INTO user_devices(username,device_id,can_view,can_control) VALUES ('viewer','private-a',1,0),('viewer','private-b',1,0),('viewer','private-c',0,0)`,
		`INSERT INTO user_alas_configs(username,config_name,device_id,updated_at) VALUES ('viewer','甲','private-a',1)`,
		`UPDATE users SET expires_at=1 WHERE username='viewer'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	w := call(s, "GET", path, "", admin, key)
	var out struct {
		Users, Devices, Assignments []M
		Status                      M
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || calls.Load() != 1 || len(out.Users) != 2 || len(out.Devices) != 3 || len(out.Assignments) != 1 {
		t.Fatal("expected one catalog and a complete editor response", w.Code, calls.Load())
	}
	for _, field := range []string{"private-", ":5555", `"qq"`, `"last_login_ip"`, `"bindings"`, `"permissions"`, `"real_device_id"`} {
		if strings.Contains(w.Body.String(), field) {
			t.Fatal("unexpected overview field", field)
		}
	}
	a, b := db.PublicID("private-a"), db.PublicID("private-b")
	u := out.Users[1]
	ids, _ := u["device_ids"].([]any)
	if u["username"] != "viewer" || u["is_active"] != false || u["expiration_state"] != "expired" || len(ids) != 2 || ids[0] != a || ids[1] != b {
		t.Fatal("stored grants must remain editable even after expiry", u)
	}
	if out.Devices[1]["adb_state"] != "disabled" || out.Devices[1]["device_id"] != b || out.Assignments[0]["device_id"] != a || len(out.Status["config_statuses"].([]any)) != 2 {
		t.Fatal("wrong public device references, status or native catalog")
	}
	legacy := call(s, "GET", "/api/admin/alas", "", admin, key)
	if legacy.Code != 200 || !strings.Contains(legacy.Body.String(), `"bound_configs":["甲"]`) || !strings.Contains(legacy.Body.String(), `"bindings"`) {
		t.Fatal("legacy administrative response changed")
	}
}
