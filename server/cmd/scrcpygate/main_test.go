package main

import (
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCommands checks reset revocation, restricted password output and ban state.
func TestCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WEB_SCRCPY_DATA_DIR", dir)
	t.Setenv("INITIAL_ADMIN_PASSWORD", "sample-admin-only")
	t.Setenv("SCRCPYGATE_SHOW_GENERATED_PASSWORD", "false")
	if run([]string{"reset-admin"}) == nil {
		t.Fatal("printed password without opt-in")
	}
	if _, e := os.Stat(filepath.Join(dir, "webscrcpy.db")); !os.IsNotExist(e) {
		t.Fatal("unauthorized reset initialized store")
	}
	t.Setenv("SCRCPYGATE_SHOW_GENERATED_PASSWORD", "true")
	if e := run([]string{"bootstrap-admin"}); e != nil {
		t.Fatal(e)
	}
	s, e := storage.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.Exec("INSERT INTO sessions VALUES('x','admin','csrf',1,2,2,2,NULL,NULL,NULL,NULL); INSERT INTO oidc_links VALUES('admin','https://id.example','id')"); e != nil {
		t.Fatal(e)
	}
	for _, cmd := range [][]string{{"reset-admin"}, {"generate-alas-key"}, {"ban", "192.0.2.55", "--preset", "1h"}, {"unban", "192.0.2.55"}} {
		if e = run(cmd); e != nil {
			t.Fatal(cmd, e)
		}
	}
	var n, m int
	if e = s.QueryRow("SELECT count(*)+(SELECT count(*) FROM oidc_links),(SELECT count(*) FROM ip_ban_events) FROM sessions").Scan(&n, &m); e != nil || n != 0 || m != 2 {
		t.Fatal(n, m, e)
	}
}

func TestInitialAdminPreset(t *testing.T) {
	s, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &config.Config{}
	path := filepath.Join(s.Dir, "preset")
	t.Setenv("INITIAL_ADMIN_PASSWORD_FILE", path)
	t.Setenv("INITIAL_ADMIN_PASSWORD", "")
	if _, err = initAdmin(s, c, true); err == nil {
		t.Fatal("accepted missing preset file on fresh install")
	}
	preset := storage.Token(8) // 11 characters: an explicit minimum may also be below 12.
	if err = os.WriteFile(path, []byte(preset+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIN_PASSWORD_LENGTH", "12")
	if _, err = initAdmin(s, c, true); err == nil || strings.Contains(err.Error(), preset) {
		t.Fatal("short preset accepted or disclosed")
	}
	t.Setenv("MIN_PASSWORD_LENGTH", "11")
	if out, err := initAdmin(s, c, true); err != nil || out != "" {
		t.Fatal("valid preset rejected or returned", err)
	}
	t.Setenv("INITIAL_ADMIN_PASSWORD_FILE", filepath.Join(s.Dir, "unmounted"))
	if _, err = initAdmin(s, c, true); err != nil {
		t.Fatal("restart required a discarded secret", err)
	}
	t.Setenv("INITIAL_ADMIN_PASSWORD_FILE", "")
	t.Setenv("INITIAL_ADMIN_PASSWORD", storage.Token(4))
	if _, err = initAdmin(s, c, true); err != nil {
		t.Fatal("restart validated a stale preset", err)
	}
	var hash string
	if err = s.QueryRow(`SELECT password_hash FROM users
		WHERE username='admin' AND must_change_password=0`).Scan(&hash); err != nil || !storage.CheckPassword(preset, hash) {
		t.Fatal("preset account missing or changed", err)
	}
}

func TestResetAdminStdin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WEB_SCRCPY_DATA_DIR", dir)
	t.Setenv("MIN_PASSWORD_LENGTH", "16")
	t.Setenv("INITIAL_ADMIN_PASSWORD", "unused-preset-for-test")
	t.Setenv("SCRCPYGATE_SHOW_GENERATED_PASSWORD", "false")
	reset := func(line string, args ...string) error {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		_, err = w.WriteString(line)
		w.Close()
		if err != nil {
			t.Fatal(err)
		}
		out, err := os.CreateTemp(t.TempDir(), "output")
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		in, stdout := os.Stdin, os.Stdout
		os.Stdin, os.Stdout = r, out
		defer func() { os.Stdin, os.Stdout = in, stdout }()
		err = run(args)
		if info, e := out.Stat(); e != nil || info.Size() != 0 {
			t.Fatal("unexpected stdout")
		}
		if err != nil && line != "" && strings.Contains(err.Error(), strings.TrimRight(line, "\r\n")) {
			t.Fatal("stdin leaked in error")
		}
		return err
	}
	args := []string{"reset-admin", "--stdin"}
	const owner = "custom-admin-account"
	const next = "  新密码-long-enough  "
	if reset("", args...) == nil || reset("only-12-chars", args...) == nil || reset(next, "reset-admin", "--stdin", "extra") == nil {
		t.Fatal("invalid password or arguments accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "webscrcpy.db")); !os.IsNotExist(err) {
		t.Fatal("bad input initialized store")
	}
	if reset(next, args...) == nil {
		t.Fatal("reset provisioned an administrator")
	}
	s, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Exec(`INSERT INTO users(username,password_hash,role,created_at,must_change_password,password_reminder_pending)
		VALUES (?,'unchanged','admin','today',1,1),('viewer','unchanged','user','today',0,0)`, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec(`INSERT INTO sessions(sid,username,csrf_token,created_at,expires_at,idle_expires_at,absolute_expires_at)
		VALUES ('a',?,'csrf',1,2,2,2),('b',?,'csrf',1,2,2,2),('c','viewer','csrf',1,2,2,2)`, owner, owner); err != nil {
		t.Fatal(err)
	}
	if reset(strings.ToUpper(owner), args...) == nil {
		t.Fatal("accepted password matching the actual administrator name")
	}
	var n int
	if err = s.QueryRow("SELECT count(*) FROM sessions").Scan(&n); err != nil || n != 3 {
		t.Fatal("invalid reset revoked sessions", err)
	}
	if err = reset(next+"\r\n", args...); err != nil {
		t.Fatal(err)
	}
	var hash string
	if err = s.QueryRow(`SELECT password_hash FROM users WHERE username=? AND must_change_password=0
		AND password_reminder_pending=0`, owner).Scan(&hash); err != nil || !storage.CheckPassword(next, hash) {
		t.Fatal("wrong password or change flags", err)
	}
	var user string
	if err = s.QueryRow("SELECT group_concat(username) FROM sessions").Scan(&user); err != nil || user != "viewer" {
		t.Fatal("wrong sessions revoked", err)
	}
	t.Setenv("SCRCPYGATE_SHOW_GENERATED_PASSWORD", "true")
	if err = reset(storage.Token(24), "python", "-m", "app.cli", "reset-admin", "--stdin"); err != nil {
		t.Fatal(err)
	}
}

func TestVersionWithoutState(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data")
	t.Setenv("SCRCPYGATE_ROOT", root)
	t.Setenv("WEB_SCRCPY_DATA_DIR", dir)
	if err := os.WriteFile(filepath.Join(root, "VERSION"), []byte("2.0.0-rc.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"version"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("version initialized application data")
	}
}

// TestHealthcheck uses the configured listener without creating application data or following a redirect.
func TestHealthcheck(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	t.Setenv("WEB_SCRCPY_DATA_DIR", root)
	t.Setenv("WEB_SCRCPY_INTERNAL_BIND", "0.0.0.0")
	t.Setenv("WEB_SCRCPY_PORT", "70000")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Error(r.URL.Path)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	t.Setenv("WEB_SCRCPY_INTERNAL_PORT", strings.Split(srv.URL, ":")[2])
	if err := run([]string{"healthcheck"}); err != nil {
		t.Fatal(err)
	}
	bad := httptest.NewServer(http.RedirectHandler(srv.URL+"/healthz", http.StatusFound))
	defer bad.Close()
	t.Setenv("WEB_SCRCPY_INTERNAL_PORT", strings.Split(bad.URL, ":")[2])
	if run([]string{"healthcheck"}) == nil {
		t.Fatal("followed redirect")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("healthcheck provisioned data")
	}
}

// TestLegacyCLI models compose run and ensures an existing account never reveals a password.
func TestLegacyCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WEB_SCRCPY_DATA_DIR", dir)
	t.Setenv("INITIAL_ADMIN_PASSWORD", "")
	t.Setenv("INITIAL_ADMIN_PASSWORD_FILE", "")
	t.Setenv("SCRCPYGATE_SHOW_GENERATED_PASSWORD", "true")
	t.Setenv("SCRCPYGATE_ADMIN_PASSWORD_FILE", "false")
	execCLI := func(args ...string) (string, error) {
		t.Helper()
		out, err := os.CreateTemp(t.TempDir(), "cli")
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		prev := os.Stdout
		os.Stdout = out
		defer func() { os.Stdout = prev }()
		err = run(args)
		out.Seek(0, 0)
		raw, _ := io.ReadAll(out)
		return strings.TrimSpace(string(raw)), err
	}
	legacy := []string{"python", "-m", "app.cli", "bootstrap-admin"}
	file := filepath.Join(dir, "initial_admin_password.txt")
	if out, err := execCLI(legacy...); err != nil || len(out) < 12 {
		t.Fatal("bootstrap failed", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("password file unexpectedly enabled")
	}
	if out, err := execCLI(legacy...); err != nil || out != "" {
		t.Fatal("repeated bootstrap", err)
	}
	t.Setenv("SCRCPYGATE_ADMIN_PASSWORD_FILE", "true")
	t.Setenv("WEB_SCRCPY_DATA_DIR", t.TempDir())
	file = filepath.Join(os.Getenv("WEB_SCRCPY_DATA_DIR"), "initial_admin_password.txt")
	if out, err := execCLI(legacy...); err != nil || len(out) < 12 {
		t.Fatal("bootstrap with file failed", err)
	}
	if out, err := execCLI("initial-password"); err == nil || out != "" {
		t.Fatal("replayed existing initial password")
	}
	past := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(file, past, past); err != nil {
		t.Fatal(err)
	}
	if out, err := execCLI(legacy...); err != nil || out != "" {
		t.Fatal("repeat after expiry", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("expired password file retained")
	}
	if out, err := execCLI("python", "-m", "app.cli", "unknown"); err == nil || out != "" {
		t.Fatal("unknown command accepted")
	}
}
