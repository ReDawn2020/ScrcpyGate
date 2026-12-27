package api

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestDeferredGuards checks opt-in, grace cancellation, cooldown and grants during a live status lookup.
func TestDeferredGuards(t *testing.T) {
	s, db := fixture(t)
	sid, key := addViewer(t, s)
	sql := func(q string) {
		t.Helper()
		if _, e := db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	sql(`INSERT INTO devices(id,name,address,created_at) VALUES ('d','Demo','device','today');
 INSERT INTO user_devices(username,device_id,can_view,can_control) VALUES('viewer','d',1,0);
 INSERT INTO user_alas_configs(username,config_name,config_key,device_id,can_run,updated_at) VALUES ('viewer','Demo','demo','d',1,0);`)
	var lists, starts atomic.Int32
	var running, expireDuringRead atomic.Bool
	setupRedawn(t, s, func(method string, params M) any {
		switch method {
		case "instances.list":
			lists.Add(1)
			if expireDuringRead.Swap(false) {
				if _, err := db.Exec("UPDATE users SET expires_at=1 WHERE username='viewer'"); err != nil {
					t.Error(err)
				}
			}
			state := "stopped"
			if running.Load() {
				state = "running"
			}
			return []M{{"name": "Demo", "status": state}}
		case "scheduler.start":
			if params["instance"] != "Demo" {
				t.Error("wrong instance", params)
			}
			starts.Add(1)
			return M{"instance": "Demo"}
		default:
			t.Error("unexpected exit operation", method)
			return nil
		}
	})
	const path = "/api/alas/exit-guard"
	if w := call(s, "GET", path, "", sid, key); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) || !strings.Contains(w.Body.String(), `"mode":"redawn"`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(s, "PUT", path, `{"enabled":true}`, sid, key); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Fatal(w.Code, w.Body)
	}
	p := &page{user: "viewer", revoked: make(chan struct{})}
	now := time.Now()
	s.live.register(p)
	s.live.unregister(p)
	s.runExits(t.Context(), now.Add(time.Second))
	s.live.register(p)
	s.runExits(t.Context(), now.Add(2*time.Minute))
	if lists.Load() != 0 {
		t.Fatal("reconnect ignored")
	}
	s.live.unregister(p)
	s.runExits(t.Context(), now.Add(3*time.Minute))
	disconnect := func(after time.Duration) {
		s.live.register(p)
		s.live.unregister(p)
		s.runExits(t.Context(), now.Add(after))
	}
	disconnect(4 * time.Minute)
	if lists.Load() != 1 || starts.Load() != 1 {
		t.Fatal("grace or cooldown", lists.Load(), starts.Load())
	}
	running.Store(true)
	disconnect(14 * time.Minute)
	if lists.Load() != 2 || starts.Load() != 1 {
		t.Fatal("running scheduler restarted")
	}
	running.Store(false)
	expireDuringRead.Store(true)
	disconnect(25 * time.Minute)
	disconnect(36 * time.Minute)
	if lists.Load() != 3 || starts.Load() != 1 {
		t.Fatal("expiry ignored during or after status check", lists.Load(), starts.Load())
	}
	sql("UPDATE users SET expires_at=NULL WHERE username='viewer'; UPDATE user_devices SET can_view=0 WHERE username='viewer'")
	disconnect(47 * time.Minute)
	if lists.Load() != 3 || starts.Load() != 1 {
		t.Fatal("revoked device permission ignored")
	}
}
