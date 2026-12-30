// Package config resolves the same runtime settings as the browser settings editor.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"go.yaml.in/yaml/v3"
	"io"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
)

type Config struct {
	file    map[string]string
	sources map[string]string
	saved   atomic.Pointer[map[string]any]
	wsMax   int64
}

// BrowserReadLimit applies an optional deployment ceiling without relaxing a route's own limit.
func (c *Config) BrowserReadLimit(routeLimit int64) int64 {
	if c.wsMax > 0 {
		return min(c.wsMax, routeLimit)
	}
	return routeLimit
}

// Load flattens the six supported groups without allowing credentials in runtime YAML.
func Load() (*Config, error) {
	// A temporary bypass or a Compose override must not hide a legacy ACL
	// during an upgrade. Check both sources before any command opens the DB.
	for _, key := range []string{"GEO_MODE", "SCRCPYGATE_COMPOSE_GEO_MODE"} {
		switch environment(key) {
		case "", "off", "observe":
		default:
			return nil, errors.New("legacy GeoIP policy may enforce access; migrate rules to an upstream ACL, then run geo-off with the previous version and clear GEO_MODE before upgrading")
		}
	}
	c := &Config{file: map[string]string{}, sources: map[string]string{}}
	if raw := environment("SCRCPYGATE_WS_MAX_SIZE"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || n < 1024 || n > 64<<20 {
			return nil, errors.New("SCRCPYGATE_WS_MAX_SIZE must be between 1024 and 67108864 bytes")
		}
		c.wsMax = int64(n)
	}
	if c.Bool("SCRCPYGATE_COMPOSE_DEFAULTS", false) {
		c.file["VIDEO_QUEUE_SOFT_LIMIT"] = "0"
		c.file["MAX_VIDEO_CONNECTIONS_PER_USER"] = "4"
		c.bridgeDefaults(os.ReadFile)
		for key := range c.file {
			c.sources[key] = "compose"
		}
	}
	path := os.Getenv("SCRCPYGATE_CONFIG_FILE")
	if path == "" {
		return c, nil
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil {
		return nil, e
	}
	if len(b) > 65536 {
		return nil, errors.New("runtime YAML exceeds 64 KiB")
	}
	var groups map[string]map[string]string
	if yaml.Unmarshal(b, &groups) != nil || groups == nil {
		return nil, errors.New("invalid runtime YAML")
	}
	for group, m := range groups {
		names, ok := fields[group]
		if !ok || m == nil {
			return nil, fmt.Errorf("invalid configuration group %q", group)
		}
		for k, v := range m {
			// Older installations may still list these retired fields in YAML.
			if group == "adb" && (k == "ADB_ROTATION_RESTART_FALLBACK" || k == "ADB_ROTATION_POLL_INTERVAL") ||
				group == "logs" && k == "VIEWER_WATCH_RETENTION_DAYS" {
				continue
			}
			if !names[k] {
				return nil, fmt.Errorf("invalid setting %q", k)
			}
			c.file[k] = v
			c.sources[k] = "yaml"
		}
	}
	return c, nil
}

// Only a loopback-published Compose bridge may infer the host as a proxy.
func (c *Config) bridgeDefaults(readFile func(string) ([]byte, error)) {
	if environment("SCRCPYGATE_BRIDGE_BIND") != "127.0.0.1" || environment("TRUSTED_PROXY_IPS") != "" ||
		!c.Bool("TRUST_PROXY", true) {
		return
	}
	u, err := url.Parse(environment("PUBLIC_BASE_URL"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	ip, _ := netip.ParseAddr(host)
	if host == "" || host == "localhost" || (ip.IsValid() && (!ip.IsGlobalUnicast() || ip.IsPrivate())) {
		return
	}
	if routes, err := readFile("/proc/net/route"); err == nil {
		if gateway := bridgeGateway(string(routes)); gateway != "" {
			c.file["TRUST_PROXY"] = "true"
			c.file["TRUSTED_PROXY_IPS"] = gateway
		}
	}
}

// Linux displays IPv4 routes in little-endian order on amd64 and arm64.
func bridgeGateway(routes string) string {
	for line := range strings.Lines(routes) {
		cols := strings.Fields(line)
		if len(cols) < 4 || cols[1] != "00000000" || len(cols[2]) != 8 || cols[3] != "0003" ||
			(len(cols) > 7 && cols[7] != "00000000") {
			continue
		}
		n, err := strconv.ParseUint(cols[2], 16, 32)
		ip := netip.AddrFrom4([4]byte{byte(n), byte(n >> 8), byte(n >> 16), byte(n >> 24)})
		if err == nil && ip.IsPrivate() {
			return ip.String()
		}
	}
	return ""
}

// Apply publishes an immutable runtime_options_v1 snapshot to concurrent readers.
func (c *Config) Apply(raw []byte) error {
	var m map[string]any
	if e := json.Unmarshal(raw, &m); e != nil {
		return e
	}
	c.saved.Store(&m)
	return nil
}

// environment preserves explicit Compose overrides including a reset to the inherited value.
func environment(key string) string {
	name := ""
	switch key {
	case "TRUST_PROXY", "TRUSTED_PROXY_IPS":
		switch strings.ToLower(strings.TrimSpace(os.Getenv("SCRCPYGATE_COMPOSE_DEFAULTS"))) {
		case "true", "1", "on", "yes":
			name = key
		}
	case "SG_AUTO_UPLINK_MBPS":
		name = "AUTO_UPLINK_MBPS"
	case "SG_RTC_ENABLED", "SG_RTC_TARGET", "SG_RTC_LAN_IP", "SG_RTC_PUBLIC_HOST", "SG_RTC_PUBLIC_PORT":
		name = key
	}
	if name != "" {
		if v, ok := strings.CutPrefix(os.Getenv("SCRCPYGATE_COMPOSE_"+name), "set:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return strings.TrimSpace(os.Getenv(key))
}

// String resolves runtime overrides, deployment environment, YAML, then defaults.
func (c *Config) String(key, fallback string) string {
	if saved := c.saved.Load(); saved != nil {
		if v, ok := (*saved)[key]; ok {
			return fmt.Sprint(v)
		}
	}
	if v := environment(key); v != "" {
		return v
	}
	if v, ok := c.file[key]; ok {
		return v
	}
	return fallback
}

// Encoder applies the device-specific encoder keys without lowering deployment-wide limits.
func (c *Config) Encoder(raw string) *Config {
	var local map[string]any
	if json.Unmarshal([]byte(raw), &local) != nil || len(local) == 0 {
		return c
	}
	values := map[string]any{}
	if saved := c.saved.Load(); saved != nil {
		for k, v := range *saved {
			values[k] = v
		}
	}
	for key, v := range local {
		if key == "framebus_video" {
			if enabled, ok := v.(bool); ok {
				values[key] = enabled
			}
		} else if key == "webrtc" || fields["encoder"][key] {
			values[key] = v
		}
	}
	copy := &Config{file: c.file, sources: c.sources, wsMax: c.wsMax}
	copy.saved.Store(&values)
	return copy
}

// Rate converts fractional megabit settings to bits per second before applying any budget.
func (c *Config) Rate(key string, fallback int) int {
	v, e := strconv.ParseFloat(c.String(key, ""), 64)
	if e == nil && v >= 0.1 && v <= 1000 {
		return int(v * 1e6)
	}
	return fallback
}

// Float preserves fractional timeout settings.
func (c *Config) Float(key string, fallback float64) float64 {
	value, e := strconv.ParseFloat(c.String(key, ""), 64)
	if e != nil {
		return fallback
	}
	return value
}

// Int returns a decimal setting, falling back on malformed input.
func (c *Config) Int(key string, fallback int) int {
	n, e := strconv.Atoi(c.String(key, ""))
	if e != nil {
		return fallback
	}
	return n
}

// Bool preserves the deployment flags accepted by earlier releases.
func (c *Config) Bool(key string, fallback bool) bool {
	switch strings.ToLower(c.String(key, "")) {
	case "":
		return fallback
	case "true", "1", "on", "yes":
		return true
	}
	return false
}

// Secret reads either an environment variable or the corresponding mounted secret.
func Secret(key string) (string, error) {
	v := strings.TrimSpace(os.Getenv(key))
	p := strings.TrimSpace(os.Getenv(key + "_FILE"))
	if p == "" {
		return v, nil
	}
	if v != "" {
		return "", fmt.Errorf("choose %s or %s_FILE", key, key)
	}
	f, e := os.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	v = strings.TrimSpace(string(b))
	if e != nil || len(b) > 8192 || v == "" || strings.ContainsRune(v, 0) {
		return "", fmt.Errorf("invalid %s_FILE", key)
	}
	return v, nil
}
