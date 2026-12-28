package device

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
)

// TestCodecDiscovery exercises a passive heartbeat, first capture, reconnects and manual refresh.
func TestCodecDiscovery(t *testing.T) {
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO devices(id,name,address,created_at) VALUES('dev','Demo','test-usb','today')`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADB_AUTOCONNECT", "false")
	t.Setenv("SCRCPY_CODEC_PROBE", "true")
	t.Setenv("cache_seconds", "86400")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..", "..")
	fingerprint := "Android/board/build:13/release-keys"
	pushes, removed, queries := 0, 0, 0
	makeMonitor := func() *Manager {
		m := New(db, cfg, root)
		m.ADB.Run = func(ctx context.Context, args ...string) (string, error) {
			switch strings.Join(args[2:], " ") {
			case "get-state":
				return "device", nil
			case "shell getprop ro.build.fingerprint":
				queries++
				return fingerprint, nil
			}
			switch {
			case args[2] == "push":
				pushes++
			case args[3] == "rm":
				removed++
			case args[3] == "chmod":
			case args[4] == "app_process":
				return `{"name":"avc.demo","min":1,"max":2000000,"sizes":{}}`, nil
			default:
				t.Fatal(args)
			}
			return "", nil
		}
		return m
	}
	m := makeMonitor()
	if st := m.Check(t.Context(), "dev", false); !st.OK || st.Codec != nil || queries != 0 || pushes != 0 {
		t.Fatal("passive monitor probed encoder")
	}
	check := func(m *Manager, force bool, want int) {
		t.Helper()
		var st Status
		if force {
			st = m.Check(t.Context(), "dev", true)
		} else {
			st = m.CheckCapture(t.Context(), "dev")
		}
		if st.Codec == nil || st.Codec.Name != "avc.demo" || pushes != want || removed != want {
			t.Fatal("codec", st.Codec, pushes, removed, want)
		}
	}
	check(m, false, 1)
	check(m, false, 1)
	dir := db.Dir
	oldCache := filepath.Join(dir, "codec-cache.db")
	if _, err := os.Stat(oldCache); !os.IsNotExist(err) {
		t.Fatal("codec opened a second database", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	const legacyData = "unused legacy cache"
	if err := os.WriteFile(oldCache, []byte(legacyData), 0600); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check(makeMonitor(), false, 1)
	var count int
	if err := db.QueryRow("SELECT count(*) FROM codec_cache WHERE expires>unixepoch()").Scan(&count); err != nil || count != 1 {
		t.Fatal("missing persistent codec report", count, err)
	}
	if queries != 2 {
		t.Fatal("fingerprint checks", queries)
	}
	// The legacy cache key includes JSON whitespace, the exact probe bytes and the decimal TTL.
	jar, err := os.ReadFile(filepath.Join(root, "app", "codec", "codec-probe.jar"))
	if err != nil {
		t.Fatal(err)
	}
	input := append([]byte(`["dev", "test-usb", "Android/board/build:13/release-keys"]`), jar...)
	key := fmt.Sprintf("%x", sha256.Sum256(append(input, "86400"...)))
	var name string
	if err = db.QueryRow(`SELECT json_extract(report,'$.name') FROM codec_cache WHERE id=? AND expires>unixepoch()`, key).Scan(&name); err != nil || name != "avc.demo" {
		t.Fatal("legacy cache lookup", name, err)
	}
	const report = `{"name": "avc.demo", "min": 1, "max": 3000000}`
	if _, err = db.Exec(`INSERT OR REPLACE INTO codec_cache VALUES(?,unixepoch()+86400,?)`, key, report); err != nil {
		t.Fatal(err)
	}
	if st := makeMonitor().CheckCapture(t.Context(), "dev"); st.Codec == nil || st.Codec.Max != 3000000 || pushes != 1 {
		t.Fatal("legacy cache row ignored", st.Codec, pushes)
	}
	fingerprint = "new-version"
	check(makeMonitor(), false, 2)
	check(makeMonitor(), true, 3)
	if _, err := db.Exec("UPDATE codec_cache SET expires=0"); err != nil {
		t.Fatal(err)
	}
	check(makeMonitor(), false, 4)
	if err := db.QueryRow("SELECT count(*) FROM codec_cache").Scan(&count); err != nil || count != 1 {
		t.Fatal("stale cache", count, err)
	}
	fingerprint = ""
	check(makeMonitor(), false, 5)
	check(makeMonitor(), false, 6)
	if data, err := os.ReadFile(oldCache); err != nil || string(data) != legacyData {
		t.Fatal("modified legacy codec cache", err)
	}
}
