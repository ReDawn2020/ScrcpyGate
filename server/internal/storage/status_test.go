package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRotation keeps the existing deploy script's readiness fields aligned with protected settings.
func TestRotation(t *testing.T) {
	dir := t.TempDir()
	s, e := Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	t.Setenv(keyEnv, "")
	t.Setenv(keyEnv+"_PREVIOUS", "")
	t.Setenv(keyEnv+"_FILE", filepath.Join(dir, ".alas-token-encryption-key"))
	if s.Setting("alas_mode", "absent") != "absent" || s.Setting("alas_token", "absent") != "absent" {
		t.Fatal("fresh database unexpectedly initialized a runtime or retired credential")
	}
	// A retired, unreadable setting must not participate in provisioning or rotation.
	const retired = "v1:sample-retired"
	if err := s.Save(map[string]string{"alas_token": retired}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".env"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.Provision(); err != nil {
		t.Fatal("fresh Compose mount", err)
	}
	check := func(want string, rotate bool) {
		t.Helper()
		m, err := s.rotationStatus()
		if err != nil || m["ok"] != true || m["current_key_valid"] != true || m["current_key_configured"] != true || m["state"] != want || m["needs_rotation"] != rotate {
			t.Fatal(m, err)
		}
		b, _ := json.Marshal(m)
		if strings.Contains(string(b), "sample-") || strings.Contains(string(b), "legacy_env") {
			t.Fatal("private values or obsolete fields in status")
		}
	}
	check("empty", false)
	old := Token(32)
	t.Setenv(keyEnv, old)
	redawn, err := s.Seal("v1:", "sample-redawn")
	if err != nil {
		t.Fatal(err)
	}
	push, err := s.Seal("p1:", "sample-push")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(map[string]string{redawnPasswordSetting: redawn, "push_onepush_config": push}); err != nil {
		t.Fatal(err)
	}
	check("current", false)
	t.Setenv(keyEnv+"_PREVIOUS", old)
	t.Setenv(keyEnv, Token(32))
	check("previous", true)
	current, err := s.Seal("v1:", "sample-redawn")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(map[string]string{redawnPasswordSetting: current}); err != nil {
		t.Fatal(err)
	}
	check("current", true)
	if err := s.Save(map[string]string{redawnPasswordSetting: ""}); err != nil {
		t.Fatal(err)
	}
	check("previous", true) // A push-only site must also rotate before retiring the previous key.
	if err := s.Save(map[string]string{redawnPasswordSetting: redawn, "push_onepush_config": "p1:invalid"}); err != nil {
		t.Fatal(err)
	}
	if m, err := s.rotationStatus(); err == nil || m["state"] != "push_unreadable" || m["decryptable"] != false {
		t.Fatal("unreadable push configuration not detected")
	}
	if s.RotateCredentials() == nil || s.Setting(redawnPasswordSetting, "") != redawn {
		t.Fatal("partial rotation")
	}
	if err := s.Save(map[string]string{"push_onepush_config": push}); err != nil {
		t.Fatal(err)
	}
	if err := s.RotateCredentials(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv+"_PREVIOUS", "")
	check("current", false)
	if clear, e := s.Unseal("v1:", s.Setting(redawnPasswordSetting, "")); e != nil || clear != "sample-redawn" {
		t.Fatal("rotation lost the native credential")
	}
	if clear, e := s.Unseal("p1:", s.Setting("push_onepush_config", "")); e != nil || clear != "sample-push" {
		t.Fatal("rotation lost the push configuration")
	}
	if s.Setting("alas_token", "") != retired || s.Setting("alas_mode", "absent") != "absent" {
		t.Fatal("rotation changed an unrelated setting")
	}
}

func TestRedawnOnlyRotation(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := Token(32)
	t.Setenv(keyEnv, old)
	t.Setenv(keyEnv+"_PREVIOUS", "")
	t.Setenv(keyEnv+"_FILE", filepath.Join(s.Dir, ".alas-token-encryption-key"))
	sealed, err := s.Seal("v1:", "sample-redawn")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(map[string]string{redawnPasswordSetting: sealed}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv, "")
	if s.Provision() == nil || s.Setting(redawnPasswordSetting, "") != sealed {
		t.Fatal("missing key was replaced or existing credential changed")
	}
	if m, err := s.rotationStatus(); err == nil || m["state"] != "redawn_unreadable" || m["decryptable"] != false {
		t.Fatal("unreadable credential not detected")
	}
	t.Setenv(keyEnv+"_PREVIOUS", old)
	t.Setenv(keyEnv, Token(32))
	m, err := s.rotationStatus()
	b, _ := json.Marshal(m)
	if err != nil || m["needs_rotation"] != true || strings.Contains(string(b), "sample-redawn") || strings.Contains(string(b), sealed) {
		t.Fatal("incorrect or unredacted rotation status")
	}
	if err := s.RotateCredentials(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv+"_PREVIOUS", "")
	if v, err := s.Unseal("v1:", s.Setting(redawnPasswordSetting, "")); err != nil || v != "sample-redawn" {
		t.Fatal("ReDawn credential still depends on the previous key")
	}
}

// TestExternalKeyMissing keeps custom mounts and databases with existing data intact.
func TestExternalKeyMissing(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	t.Setenv(keyEnv, "")
	t.Setenv(keyEnv+"_FILE", filepath.Join(s.Dir, "custom"))
	if s.Provision() == nil {
		t.Fatal("created external key")
	}
	t.Setenv(keyEnv+"_FILE", filepath.Join(s.Dir, ".alas-token-encryption-key"))
	if err := s.Save(map[string]string{"push_onepush_config": "p1:sample"}); err != nil {
		t.Fatal(err)
	}
	if s.Provision() == nil {
		t.Fatal("replaced missing key")
	}
}

func TestRelayBackupRotation(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := Token(32)
	t.Setenv(keyEnv, old)
	t.Setenv(keyEnv+"_PREVIOUS", "")
	t.Setenv(keyEnv+"_FILE", filepath.Join(s.Dir, ".alas-token-encryption-key"))
	const name = "alas_relay_backup:demo"
	raw, err := s.Seal("r1:", "original")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Save(map[string]string{name: raw}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv, "")
	if s.Provision() == nil {
		t.Fatal("replaced missing key")
	}
	if m, e := s.rotationStatus(); e == nil || m["state"] != "relay_unreadable" {
		t.Fatal(m, e)
	}
	t.Setenv(keyEnv+"_PREVIOUS", old)
	t.Setenv(keyEnv, Token(32))
	if m, e := s.rotationStatus(); e != nil || m["needs_rotation"] != true {
		t.Fatal(m, e)
	}
	if err = s.RotateCredentials(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv+"_PREVIOUS", "")
	if got, e := s.Unseal("r1:", s.Setting(name, "")); e != nil || got != "original" {
		t.Fatal("failed to restore backup")
	}
}

func TestRDSOnlyRotation(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := Token(32)
	t.Setenv(keyEnv, old)
	t.Setenv(keyEnv+"_FILE", filepath.Join(s.Dir, ".alas-token-encryption-key"))
	raw, err := s.Seal("d1:", "sample-device-code")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(map[string]string{"rds_invite": raw}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv, "")
	t.Setenv(keyEnv+"_PREVIOUS", "")
	if s.Provision() == nil {
		t.Fatal("missing encryption key replaced")
	}
	if m, err := s.rotationStatus(); err == nil || m["state"] != "rds_unreadable" {
		t.Fatal(m, err)
	}
	t.Setenv(keyEnv+"_PREVIOUS", old)
	t.Setenv(keyEnv, Token(32))
	if m, err := s.rotationStatus(); err != nil || m["needs_rotation"] != true {
		t.Fatal(m, err)
	}
	if err := s.RotateCredentials(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyEnv+"_PREVIOUS", "")
	if v, err := s.Unseal("d1:", s.Setting("rds_invite", "")); err != nil || v != "sample-device-code" {
		t.Fatal("RDS credential was not rotated")
	}
}
