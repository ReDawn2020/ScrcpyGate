package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWatchPolicy checks cumulative blur, focus reset and the optional absolute limit.
func TestWatchPolicy(t *testing.T) {
	at := time.Now()
	p := M{"viewer_focus_enabled": true, "viewer_focus_grace_seconds": 2, "viewer_focus_timeout_seconds": 8, "viewer_focus_reset_seconds": 5, "max_session_minutes": 1}
	a := watchActivity{input: at, started: at}
	a.update(mediaMessage{Hidden: true, BlurMs: 6000}, at, p)
	a.update(mediaMessage{}, at.Add(time.Second), p)
	a.update(mediaMessage{Blur: true}, at.Add(2*time.Second), p)
	if a.expired(p, false, at.Add(5*time.Second)) != "viewer_blur" {
		t.Fatal("brief focus reset timer")
	}
	a.update(mediaMessage{}, at.Add(6*time.Second), p)
	a.update(mediaMessage{Hidden: true}, at.Add(12*time.Second), p)
	if a.expired(p, false, at.Add(19*time.Second)) != "" {
		t.Fatal("real focus did not reset")
	}
	p["viewer_focus_enabled"] = false
	if a.expired(p, false, at.Add(time.Minute)) != "session_limit" {
		t.Fatal("absolute limit")
	}
}

// TestMirrorDiagnosticsAreNotPersisted keeps retired history out of fresh stores and user listings.
func TestMirrorDiagnosticsAreNotPersisted(t *testing.T) {
	s, db := fixture(t)
	if _, err := os.Stat(filepath.Join(db.Dir, "mirror-history.sqlite3")); !os.IsNotExist(err) {
		t.Fatalf("mirror history database exists or could not be checked: %v", err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='viewer_watch_sessions'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("viewer watch history table count: %d, error: %v", count, err)
	}
	sid, k := adminSession(t, s)
	w := call(s, "GET", "/api/admin/users", "", sid, k)
	var result struct {
		Users []M `json:"users"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Users) != 1 {
		t.Fatal(w.Body)
	}
	for _, key := range []string{"watch_stats", "watch_history"} {
		if _, present := result.Users[0][key]; present {
			t.Errorf("retired user field still returned: %s", key)
		}
	}
}
