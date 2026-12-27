package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
)

func TestNetworkStorageConcurrentWrites(t *testing.T) {
	s, db := fixture(t)
	sid, csrf := adminSession(t, s)
	// Both drafts permit httptest's 192.0.2.1, so the loser must reach the revision check.
	sources := []string{"192.0.2.1", "192.0.2.0/24"}
	var replies [2]*httptest.ResponseRecorder
	start := make(chan struct{})
	var writers sync.WaitGroup
	for i, source := range sources {
		writers.Go(func() {
			data := fmt.Sprintf(`{"revision":0,"scope":"public","http_scope":"public","allowlist":[%q],"confirm_http":true}`, source)
			<-start
			replies[i] = call(s, "PUT", networkAdminPath, data, sid, csrf)
		})
	}
	close(start)
	writers.Wait()
	winner := 0
	if replies[1].Code == 200 {
		winner = 1
	}
	ok, conflict := replies[winner], replies[1-winner]
	var out M
	if ok.Code != 200 || conflict.Code != 409 || json.Unmarshal(conflict.Body.Bytes(), &out) != nil || out["code"] != "revision_conflict" {
		t.Fatalf("concurrent PUTs: %d %s, %d %s", ok.Code, ok.Body, conflict.Code, conflict.Body)
	}
	var saved networkPolicy
	if err := json.Unmarshal([]byte(db.Setting(networkKey, "")), &saved); err != nil || saved.Revision != 1 || !slices.Equal(saved.Allowlist, []string{sources[winner]}) {
		t.Fatalf("winner %s, persisted %+v: %v", sources[winner], saved, err)
	}
	checkScopeLogin(t, s, "http", "192.0.2.2", "", "", winner == 1)
}

func TestNetworkStorageFailedSave(t *testing.T) {
	s := networkScopeFixture(t, "lan", "none", 200)
	before := s.db.Setting(networkKey, "")
	if _, err := s.db.Exec(`CREATE TRIGGER fail_policy BEFORE UPDATE ON settings WHEN NEW.key='` + networkKey + `'
		BEGIN SELECT RAISE(ABORT, 'test write failure'); END`); err != nil {
		t.Fatal(err)
	}
	request := networkAdminClient(t, s, "https", "127.0.0.1")
	request(M{"revision": 1, "scope": "public", "http_scope": "local", "allowlist": []string{}}, 503, "")
	if s.db.Setting(networkKey, "") != before || request(nil, 200, "")["revision"] != float64(1) {
		t.Fatal("failed save changed stored or active policy")
	}
	checkScopeLogin(t, s, "https", "192.0.2.2", "", "", false)
}

func TestNetworkStorageCorruptPolicy(t *testing.T) {
	s, db := fixture(t)
	for _, raw := range []string{`{`, `{"revision":1,"scope":"local","http_scope":"public","allowlist":[]}`} {
		if err := db.Save(map[string]string{networkKey: raw}); err != nil {
			t.Fatal(err)
		}
		if reloaded, err := New(db, s.cfg, s.events, s.root); err == nil {
			reloaded.Close()
			t.Fatalf("server accepted corrupt policy %q", raw)
		}
	}
}

func TestNetworkStorageSecureRestart(t *testing.T) {
	s := networkScopeFixture(t, "lan", "lan", 200)
	checkScopeLogin(t, s, "http", "10.0.0.7", "", "", true)
	t.Setenv("SESSION_COOKIE_SECURE", "true")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(s.db, cfg, s.events, s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded.Close)
	view := networkAdminClient(t, reloaded, "https", "127.0.0.1")(nil, 200, "")
	if view["configured"] != true || view["secure_cookie"] != true || view["http_scope"] != "none" || view["scope"] != "lan" {
		t.Fatal("unexpected effective policy", view)
	}
	checkScopeLogin(t, reloaded, "http", "127.0.0.1", "", "", false)
	checkScopeLogin(t, reloaded, "https", "10.0.0.7", "", "", true)
	checkScopeLogin(t, reloaded, "https", "192.0.2.2", "", "", false)
}
