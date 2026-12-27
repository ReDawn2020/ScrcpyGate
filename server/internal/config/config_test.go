package config

import (
	"os"
	"path/filepath"
	"testing"
)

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
