package api

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
)

func TestMonitorHealthOptIn(t *testing.T) {
	s := &Server{cfg: &config.Config{}}
	t.Setenv("ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS", "60")
	synctest.Test(t, func(t *testing.T) {
		for _, value := range []string{"", "false", "true"} {
			t.Setenv("ALAS_HEALTH_CHECK_ENABLED", value)
			// Only an enabled monitor waits for cancellation during the startup delay.
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			s.monitorHealth(ctx)
			waited := ctx.Err() != nil
			cancel()
			if waited != (value == "true") {
				t.Fatalf("ALAS_HEALTH_CHECK_ENABLED=%q: waited=%t", value, waited)
			}
		}
	})
}

// Matching and auto-binding use only serials in the fresh native catalog, never config.get.
func TestRuntimeMatches(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	user, csrf := addViewer(t, s)
	var lists atomic.Int32
	setupRedawn(t, s, func(method string, params M) any {
		if method != "instances.list" {
			t.Error("unexpected matching RPC", method)
			return nil
		}
		lists.Add(1)
		return []M{
			{"name": "Demo", "status": "running", "serial": "host.test:5555"},
			{"name": "Manual", "status": "stopped", "serial": "host.test:5555"},
			{"name": "Loop", "status": "stopped", "serial": "127.0.0.1:5555"},
			{"name": "WrongPort", "status": "stopped", "serial": "host.test:5556"},
			{"name": "Automatic", "status": "stopped", "serial": "auto"},
		}
	})
	if _, err := db.Exec(`INSERT INTO devices(id,name,address,created_at) VALUES('raw-id','desk','HOST.test:5555',''),('other','manual','other.test:5555','')`); err != nil {
		t.Fatal(err)
	}
	other := "other"
	if code, reason := s.saveGrant(grant{User: "admin", Name: "Manual", Device: &other}); code != 200 {
		t.Fatal(code, reason)
	}
	const bind = "/api/admin/alas/auto-bind"
	if w := call(s, "POST", bind, "{}", user, csrf); w.Code != 403 || lists.Load() != 0 {
		t.Fatal("ordinary user reached auto-bind", w.Code)
	}
	w := call(s, "GET", "/api/admin/alas/config-matches", "", admin, key)
	if w.Code != 200 || strings.Contains(w.Body.String(), "raw-id") || !strings.Contains(w.Body.String(), db.PublicID("raw-id")) {
		t.Fatal(w.Code, w.Body)
	}
	for i := 0; i < 2; i++ {
		w := call(s, "POST", bind, "{}", admin, key)
		var result M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["ok"] != true || len(result["created"].([]any)) != 1-i || strings.Contains(w.Body.String(), "raw-id") {
			t.Fatal(w.Code, w.Body)
		}
		for _, reason := range []string{"loopback", "already_bound", "no_device", "no_address"} {
			if !strings.Contains(w.Body.String(), reason) {
				t.Fatal("missing skip reason", reason, w.Body)
			}
		}
	}
	var device string
	if err := db.QueryRow("SELECT device_id FROM user_alas_configs WHERE username='admin' AND config_name='Manual'").Scan(&device); err != nil || device != other || lists.Load() != 3 {
		t.Fatal("manual grant lost or catalog not refreshed", device, err, lists.Load())
	}
}

func TestHealthCheckReportsOnly(t *testing.T) {
	s, db := fixture(t)
	var unavailable atomic.Bool
	setupRedawn(t, s, func(method string, params M) any {
		if method != "instances.list" {
			t.Error("unexpected health RPC", method)
			return nil
		}
		if unavailable.Load() {
			return nativeRPCError("RUNTIME_NOT_READY")
		}
		return []M{{"name": "Demo", "status": "error"}, {"name": "Idle", "status": "idle"}, {"name": "Stopped", "status": "stopped"}}
	})
	v, err := s.runtimeSettings()
	if err != nil {
		t.Fatal(err)
	}
	if states := s.checkRuntimeHealth(t.Context(), v); states["Demo"] != "error" || states["Idle"] != "idle" || states["Stopped"] != "stopped" {
		t.Fatal(states)
	}
	unavailable.Store(true)
	if states := s.checkRuntimeHealth(t.Context(), v); states != nil || !s.events.Barrier(t.Context()) {
		t.Fatal("failed catalog reused an old snapshot", states)
	}
	var total, failed, offline int
	if err := db.QueryRow(`SELECT count(*),sum(target_id='Demo' AND reason='error'),sum(reason='runtime_unavailable')
 FROM audit_log WHERE action='alas_health_check'`).Scan(&total, &failed, &offline); err != nil || total != 2 || failed != 1 || offline != 1 {
		t.Fatal("missing or spurious health events", total, failed, offline, err)
	}
}
