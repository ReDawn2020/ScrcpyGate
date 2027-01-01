package rdctun

import (
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGatePort(t *testing.T) {
	for raw, want := range map[string]uint16{
		"": 15788, "1": 1, "28941": 28941, "65535": 65535,
		"0": 0, "-1": 0, "65536": 0, "80,443": 0, "127.0.0.1:80": 0, " 22": 0,
	} {
		t.Setenv("SG_RDS_GATE_PORT", raw)
		got, err := GatePort()
		if got != want || (err != nil) != (want == 0) {
			t.Errorf("SG_RDS_GATE_PORT=%q: got %d, %v, want %d", raw, got, err, want)
		}
	}
}

func TestAnnouncementsFollowListenerOwnership(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sg-rdc")
	start := func(addr string) func() {
		t.Helper()
		stop, err := publishPort(dir, netip.MustParseAddrPort(addr))
		if err != nil {
			t.Fatal(err)
		}
		return stop
	}
	check := func(ip, want string) {
		t.Helper()
		name := filepath.Join(dir, ip+".port")
		b, err := os.ReadFile(name)
		if want == "" && os.IsNotExist(err) {
			return
		}
		if err != nil || string(b) != want+"\n" {
			t.Fatalf("%s = %q, %v, want %q", ip, b, err, want)
		}
		if runtime.GOOS != "windows" {
			if st, err := os.Lstat(name); err != nil || st.Mode() != 0644 {
				t.Fatalf("inaccessible or writable port file: %v, %v", st, err)
			}
		}
	}
	first := start("10.126.127.3:15788")
	other := start("10.126.128.4:65535")
	check("10.126.127.3", "15788")
	next := start("10.126.127.3:28941")
	first()
	check("10.126.127.3", "28941")
	check("10.126.128.4", "65535")
	other()
	check("10.126.128.4", "")
	next()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("stale announcements: %v, %v", entries, err)
	}
}

func TestRejectInaccessibleOrWritableAnnouncementDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	dir := t.TempDir()
	for _, mode := range []os.FileMode{0700, 0775} {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := publishPort(dir, netip.MustParseAddrPort("10.126.127.3:15788")); err == nil {
			t.Fatalf("published in a directory with mode %o", mode)
		}
	}
}
