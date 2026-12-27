package storage

import (
	"os"
	"strings"
	"testing"
)

// TestLegacyV3 verifies an existing installation before and after credential rotation.
func TestLegacyV3(t *testing.T) {
	const sid = "3K2NTqRpQkn0w4YbGW92SegmXestS7-hhfHp5lP_u6k"
	t.Setenv(keyEnv, strings.Repeat("1a", 32))
	t.Setenv(keyEnv+"_PREVIOUS", "")
	dir := t.TempDir()
	fixture, err := os.ReadFile("testdata/legacy_v3.sql")
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := openSQLite(dir, "webscrcpy.db")
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(string(fixture))
	closeErr := legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}

	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Setting("_admin_setup_pending", "") == "1" {
		t.Fatal("existing installation reopened initial setup")
	}
	check := func(pass string) {
		t.Helper()
		var hash string
		if err := db.QueryRow("SELECT password_hash FROM users JOIN sessions USING(username) WHERE username='admin' AND sid=?", Digest(sid)).Scan(&hash); err != nil {
			t.Fatal("legacy session:", err)
		}
		if !CheckPassword(pass, hash) {
			t.Fatal("admin password rejected")
		}
		for _, tc := range []struct{ key, prefix, want string }{
			{"push_onepush_config", "p1:", "test"},
			{redawnPasswordSetting, "v1:", " 原生 WebUI "},
		} {
			got, err := db.Unseal(tc.prefix, db.Setting(tc.key, ""))
			if err != nil || got != tc.want {
				t.Fatalf("%s: got %q, %v; want %q", tc.key, got, err, tc.want)
			}
		}
	}
	check("admin-reference-test")

	t.Setenv(keyEnv+"_PREVIOUS", os.Getenv(keyEnv))
	t.Setenv(keyEnv, strings.Repeat("2b", 32))
	if err := db.RotateCredentials(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv+"_PREVIOUS", "")
	if _, err := db.Exec("UPDATE users SET password_hash=? WHERE username='admin'", HashPassword("new-test-password")); err != nil {
		t.Fatal(err)
	}
	check("new-test-password")
}

// TestAuditHead ensures an empty store has a valid audit chain before the first write.
func TestAuditHead(t *testing.T) {
	db, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var n int
	if e = db.QueryRow("select event_count from audit_integrity_state where singleton=1").Scan(&n); e != nil || n != 0 {
		t.Fatal(e)
	}
}
