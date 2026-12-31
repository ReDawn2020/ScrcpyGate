package api

import (
	"strings"
	"sync/atomic"
	"testing"
)

func TestRedroidPower(t *testing.T) {
	testDevicePower(t, "ReDroid", "redroid")
}

func TestTinyDroidPower(t *testing.T) {
	testDevicePower(t, "TinyDroid", "tinydroid")
}

func TestTinyDroidBoundLoopback(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	const serial = "127.0.0.1:15555"
	if _, err := db.Exec(`INSERT INTO devices(id,name,address,created_at) VALUES ('local','local','127.0.0.1:15555','');
		INSERT INTO device_alas_configs(device_id,config_name,config_key,updated_at) VALUES('local','Demo','demo',0)`); err != nil {
		t.Fatal(err)
	}
	var tiny atomic.Bool
	var starts atomic.Int32
	id := strings.Repeat("de", 32)
	setupRedawn(t, s, func(method string, p M) any {
		target := M{"serial": serial, "id": id, "running": false, "path": "/local/demo", "name": "TinyDroid-1"}
		switch method {
		case "instances.list":
			return []M{{"name": "Demo", "status": "stopped", "serial": serial}}
		case "config.get":
			kind := "ReDroid"
			if tiny.Load() {
				kind = "TinyDroid"
			}
			return M{"instance": "Demo", "values": M{"Alas": M{"Emulator": M{"Serial": serial}, "EmulatorInfo": M{"Emulator": kind, "name": "TinyDroid-1", "path": "/local/demo"}}}}
		case "tinydroid.probe":
		case "tinydroid.control":
			if p["id"] != id || p["serial"] != serial || p["action"] != "start" {
				t.Error("wrong local target")
			}
			starts.Add(1)
			target["running"] = true
		default:
			t.Error("unexpected loopback method", method)
		}
		return M{"target": target, "changed": false}
	})
	post := func(want int) {
		t.Helper()
		body := `{"device_id":"` + db.PublicID("local") + `","config_name":"Demo","action":"start"}`
		w := call(s, "POST", "/api/alas/device-power", body, admin, key)
		if w.Code != want || strings.Contains(w.Body.String(), serial) || strings.Contains(w.Body.String(), id) {
			t.Fatal(w.Code, w.Body)
		}
	}
	t.Setenv("ADB_SERVER_SOCKET", "")
	post(403) // A loopback ReDroid binding is still ambiguous.
	tiny.Store(true)
	t.Setenv("ADB_SERVER_SOCKET", "tcp:remote.example:5037")
	post(403)
	t.Setenv("ADB_SERVER_SOCKET", "tcp:127.0.0.1:5037")
	post(200)
	if starts.Load() != 1 {
		t.Fatal("expected one local start")
	}
}

func testDevicePower(t *testing.T, emulator, methodPrefix string) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	user, csrf := addViewer(t, s)
	if _, err := db.Exec(`INSERT INTO devices(id,name,address,created_at) VALUES ('desk','desk','BOX:5555','');
 INSERT INTO device_alas_configs(device_id,config_name,config_key,updated_at) VALUES('desk','Demo','demo',0);
 INSERT INTO user_devices(username,device_id,can_view,can_control) VALUES('viewer','desk',1,0);
 INSERT INTO user_alas_configs(username,device_id,config_name,config_key,can_run,updated_at) VALUES('viewer','desk','Demo','demo',1,0)`); err != nil {
		t.Fatal(err)
	}
	var probes, commands atomic.Int32
	var mismatch, revoke, busy, incomplete, unknown atomic.Bool
	id := strings.Repeat("a", 64)
	var probeID atomic.Value
	probeID.Store(id)
	setupRedawn(t, s, func(method string, p M) any {
		target := M{"serial": "box:5555", "id": probeID.Load(), "running": false, "path": "private", "name": "box"}
		switch method {
		case "instances.list":
			serial := "box:5555"
			if mismatch.Load() {
				serial = "box:5556"
			}
			rows := []M{{"name": "Demo", "status": "stopped", "serial": serial}}
			if busy.Load() {
				rows = append(rows, M{"name": "Other", "status": "running", "serial": "BOX:5555"})
			}
			return rows
		case "config.get":
			path := "private"
			if incomplete.Load() {
				path = ""
			}
			kind := emulator
			if unknown.Load() {
				kind = "tinydroid"
			}
			return M{"instance": "Demo", "values": M{"Alas": M{"Emulator": M{"Serial": "box:5555"}, "EmulatorInfo": M{"Emulator": kind, "name": "box", "path": path}}}}
		case methodPrefix + ".probe":
			if len(p) != 1 || p["instance"] != "Demo" {
				t.Error("unexpected probe arguments")
			}
			probes.Add(1)
			if revoke.Load() {
				if _, err := db.Exec("UPDATE user_devices SET can_control=0"); err != nil {
					t.Error(err)
				}
			}
		case methodPrefix + ".control":
			commands.Add(1)
			if p["id"] != id || p["serial"] != "box:5555" || p["action"] != "start" || p["instance"] != "Demo" {
				t.Error("unexpected target")
			}
			target["running"] = true
		default:
			t.Error(method)
		}
		return M{"target": target, "changed": false}
	})
	payload := `{"device_id":"` + db.PublicID("desk") + `","config_name":"Demo","action":"start"}`
	post := func(sid, token, data string, want int) {
		t.Helper()
		w := call(s, "POST", "/api/alas/device-power", data, sid, token)
		if w.Code != want || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "5555") || strings.Contains(w.Body.String(), id) {
			t.Fatal(w.Code, w.Body)
		}
	}
	post(user, csrf, payload, 403)
	post(admin, key, strings.Replace(payload, "Demo", "Other", 1), 403)
	post(admin, key, strings.Replace(payload, "start", "restart", 1), 400)
	post(admin, key, strings.Replace(payload, "}", `,"id":"untrusted"}`, 1), 400)
	mismatch.Store(true)
	post(admin, key, payload, 409)
	mismatch.Store(false)
	incomplete.Store(true)
	post(admin, key, payload, 409)
	incomplete.Store(false)
	unknown.Store(true)
	post(admin, key, payload, 409)
	unknown.Store(false)
	busy.Store(true)
	post(admin, key, strings.Replace(payload, "start", "stop", 1), 409)
	busy.Store(false)
	if probes.Load() != 0 {
		t.Fatal("unsafe probe")
	}
	post(admin, key, strings.Replace(payload, "start", "check", 1), 200)
	if probes.Load() != 1 || commands.Load() != 0 {
		t.Fatal("check executed a command")
	}
	for _, bad := range []string{id[:63], id + "a", strings.ToUpper(id), id[:63] + "g"} {
		probeID.Store(bad)
		post(admin, key, payload, 409)
	}
	probeID.Store(id)
	change := func(sql string) {
		t.Helper()
		if _, err := db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	change("UPDATE user_devices SET can_control=1; UPDATE user_alas_configs SET can_run=0")
	post(user, csrf, payload, 403)
	change("UPDATE user_alas_configs SET can_run=1")
	post(user, csrf, payload, 200)
	revoke.Store(true)
	post(user, csrf, payload, 403)
	if commands.Load() != 1 {
		t.Fatal("revocation failed", commands.Load())
	}
}
