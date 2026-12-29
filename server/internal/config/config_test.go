package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyGeoEnvironment(t *testing.T) {
	t.Setenv("SCRCPYGATE_CONFIG_FILE", "")
	t.Setenv("GEO_ENFORCE_DISABLED", "true")
	for _, tc := range []struct {
		env, compose string
		blocked      bool
	}{
		{"", "", false}, {"off", "observe", false}, {"observe", "off", false},
		{"enforce", "off", true}, {"observe", "enforce", true},
		{"OFF", "", true}, {"", "unknown", true},
	} {
		t.Setenv("GEO_MODE", tc.env)
		t.Setenv("SCRCPYGATE_COMPOSE_GEO_MODE", tc.compose)
		_, err := Load()
		if (err != nil) != tc.blocked || err != nil && (!strings.Contains(err.Error(), "GEO_MODE") || !strings.Contains(err.Error(), "ACL")) {
			t.Errorf("GEO_MODE=%q, Compose=%q: %v", tc.env, tc.compose, err)
		}
	}
}

func TestBrowserReadLimit(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		limit int64
	}{{"", 8 << 20}, {"1024", 1024}, {"65536", 65536}, {"67108864", 8 << 20}} {
		t.Setenv("SCRCPYGATE_WS_MAX_SIZE", tc.raw)
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		for _, route := range []int64{4096, 16384, 192 << 10, 8 << 20} {
			if got := c.BrowserReadLimit(route); got != min(tc.limit, route) {
				t.Fatalf("deployment %q, route %d: got %d", tc.raw, route, got)
			}
		}
	}
	for _, raw := range []string{"0", "-1", "1023", "67108865", "bad"} {
		t.Setenv("SCRCPYGATE_WS_MAX_SIZE", raw)
		if _, err := Load(); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

// TestPrecedence ensures that saved settings win and empty env values inherit YAML.
func TestPrecedence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if e := os.WriteFile(path, []byte("sessions:\n  SESSION_IDLE_HOURS: 1\n"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("SCRCPYGATE_CONFIG_FILE", path)
	t.Setenv("SESSION_IDLE_HOURS", "")
	c, e := Load()
	if e != nil || c.Int("SESSION_IDLE_HOURS", 12) != 1 {
		t.Fatal(e)
	}
	t.Setenv("SESSION_IDLE_HOURS", "2")
	if c.Int("SESSION_IDLE_HOURS", 12) != 2 {
		t.Fatal("env")
	}
	if e = c.Apply([]byte(`{"SESSION_IDLE_HOURS":3}`)); e != nil || c.Int("SESSION_IDLE_HOURS", 12) != 3 {
		t.Fatal(e)
	}
}

// TestAutoBudgetDefaults keeps editor defaults and device overrides independent.
func TestAutoBudgetDefaults(t *testing.T) {
	t.Setenv("SG_AUTO_RATE_POLICY", "")
	t.Setenv("SG_AUTO_UPLINK_MBPS", "")
	c := &Config{}
	fields := map[string]any{}
	for _, f := range c.Fields("quality", true) {
		fields[f.Name] = f.Default
	}
	if fields["SG_AUTO_RATE_POLICY"] != "controller_first" || fields["SG_AUTO_UPLINK_MBPS"] != float64(10) {
		t.Fatal("unexpected automatic network defaults")
	}
	d := c.Encoder(`{"SG_AUTO_RATE_POLICY":"shared","SG_AUTO_UPLINK_MBPS":6.5}`)
	if d.String("SG_AUTO_RATE_POLICY", "") != "shared" || d.Rate("SG_AUTO_UPLINK_MBPS", 0) != 6500000 {
		t.Fatal("lost explicit device policy")
	}
}

func TestQueueSettingSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("transport:\n  VIDEO_QUEUE_SOFT_LIMIT: 5\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SCRCPYGATE_CONFIG_FILE", path)
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "true")
	t.Setenv("VIDEO_QUEUE_SOFT_LIMIT", "")
	t.Setenv("MAX_VIDEO_CONNECTIONS_PER_USER", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	check := func(key, source string, value float64) {
		t.Helper()
		for _, f := range c.Fields("quality", false) {
			if f.Name == key && f.Source == source && f.Default == value {
				return
			}
		}
		t.Fatal(key, source, value)
	}
	check("VIDEO_QUEUE_SOFT_LIMIT", "yaml", 5)
	check("MAX_VIDEO_CONNECTIONS_PER_USER", "compose", 4)
	t.Setenv("VIDEO_QUEUE_SOFT_LIMIT", "7")
	check("VIDEO_QUEUE_SOFT_LIMIT", "env", 7)
}

func TestRetiredRuntimeYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("SCRCPYGATE_CONFIG_FILE", path)
	load := func(raw string) (*Config, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return Load()
	}
	c, err := load(`adb:
  ADB_ROTATION_RESTART_FALLBACK: true
  ADB_ROTATION_POLL_INTERVAL: 2
  ADB_CONNECT_TIMEOUT: 9
transport:
  MIRROR_VIEWER_DISCONNECT_GRACE: 8
logs:
  VIEWER_WATCH_RETENTION_DAYS: 22
  LOG_LEVEL: INFO
`)
	if err != nil || c.file["ADB_CONNECT_TIMEOUT"] != "9" || c.file["MIRROR_VIEWER_DISCONNECT_GRACE"] != "8" || c.file["LOG_LEVEL"] != "INFO" {
		t.Fatal("existing YAML rejected or active settings lost", err)
	}
	for _, key := range []string{"ADB_ROTATION_RESTART_FALLBACK", "ADB_ROTATION_POLL_INTERVAL", "VIEWER_WATCH_RETENTION_DAYS"} {
		if _, applied := c.file[key]; applied {
			t.Fatalf("retired field %s is still active", key)
		}
	}
	for _, raw := range []string{"adb:\n  ADB_ROTATION_UNKNOWN: 2\n", "transport:\n  ADB_ROTATION_POLL_INTERVAL: 2\n", "adb:\n  VIEWER_WATCH_RETENTION_DAYS: 2\n"} {
		if _, err := load(raw); err == nil {
			t.Fatal("accepted unknown field or wrong group", raw)
		}
	}
}

func TestExactFieldNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("SCRCPYGATE_CONFIG_FILE", path)
	for _, key := range []string{"REMEMBER_ENABLED SESSION_IDLE_HOURS", "", " REMEMBER_ENABLED", "SESSION_IDLE_HOURS "} {
		if err := os.WriteFile(path, []byte("sessions:\n  '"+key+"': 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil {
			t.Fatalf("accepted non-schema key %q", key)
		}
	}
	t.Setenv("SESSION_IDLE_HOURS", "12")
	device := (&Config{}).Encoder(`{"webrtc":false,"max_mbps":3.5,"SESSION_IDLE_HOURS":1}`)
	if device.Bool("webrtc", true) || device.Rate("max_mbps", 0) != 3500000 || device.Int("SESSION_IDLE_HOURS", 0) != 12 {
		t.Fatal("device settings crossed the encoder boundary")
	}
}

// TestComposeOverrides checks explicit deployment values, resets and the browser's source label.
func TestComposeOverrides(t *testing.T) {
	t.Setenv("SG_RTC_TARGET", "stale")
	t.Setenv("SCRCPYGATE_COMPOSE_SG_RTC_TARGET", "set:")
	t.Setenv("SCRCPYGATE_COMPOSE_SG_RTC_ENABLED", "set:false")
	t.Setenv("SCRCPYGATE_COMPOSE_AUTO_UPLINK_MBPS", "set:3.5")
	t.Setenv("SCRCPYGATE_COMPOSE_SG_RTC_PUBLIC_PORT", "set:16500")
	t.Setenv("SCRCPYGATE_COMPOSE_SESSION_IDLE_HOURS", "set:10")
	t.Setenv("SESSION_IDLE_HOURS", "7")
	c, e := Load()
	if e != nil {
		t.Fatal(e)
	}
	if c.String("SG_RTC_TARGET", "") != "" || c.Bool("SG_RTC_ENABLED", true) || c.Rate("SG_AUTO_UPLINK_MBPS", 0) != 3500000 || c.Int("SESSION_IDLE_HOURS", 0) != 7 {
		t.Fatal("tagged overrides ignored or unapproved setting applied")
	}
	for _, f := range c.Fields("quality", false) {
		if f.Name == "SG_RTC_PUBLIC_PORT" && (f.Default != float64(16500) || f.Source != "env") {
			t.Fatal(f)
		}
	}
}
