package storage

import (
	"strings"
	"testing"
)

func TestLegacyGeoPolicyBlocksUpgrade(t *testing.T) {
	t.Setenv("GEO_ENFORCE_DISABLED", "true")
	for _, tc := range []struct{ name, mode, runtime string }{
		{"enforcing", "enforce", `{}`},
		{"unknown", "other", `{}`},
		{"not exact", "OFF", `{}`},
		{"empty", "", `{}`},
		{"runtime", "off", `{"GEO_MODE":"enforce"}`},
		{"invalid type", "observe", `{"GEO_MODE":false}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err = s.Exec(`PRAGMA user_version=3; CREATE TABLE IF NOT EXISTS viewer_watch_sessions(id)`); err != nil {
				t.Fatal(err)
			}
			if err = s.Save(map[string]string{"geo_mode": tc.mode, "runtime_options_v1": tc.runtime}); err != nil {
				t.Fatal(err)
			}
			if db, err := Open(dir); err == nil {
				db.Close()
				t.Fatal("silently discarded a possible access restriction")
			} else if !strings.Contains(err.Error(), "geo-off") || !strings.Contains(err.Error(), "ACL") {
				t.Fatal("missing recovery guidance:", err)
			}
			var version int
			if err = s.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 3 ||
				s.Setting("geo_mode", "missing") != tc.mode || s.Setting("runtime_options_v1", "") != tc.runtime {
				t.Fatal("failed upgrade changed legacy settings or version", version, err)
			}
			if _, err = s.Exec(`SELECT id FROM viewer_watch_sessions`); err != nil {
				t.Fatal("failed upgrade dropped legacy data", err)
			}
		})
	}
}
