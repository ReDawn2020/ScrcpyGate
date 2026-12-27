package config

import "testing"

const bridgeRoutes = "Iface Destination Gateway Flags\neth0 000012AC 00000000 0001\neth0 00000000 010012AC 0003 0 0 0 00000000\n"

func TestBridgeGateway(t *testing.T) {
	if got := bridgeGateway(bridgeRoutes); got != "172.18.0.1" {
		t.Fatal(got)
	}
	for _, routes := range []string{"", "eth0 00000000 XXXXXXXX 0003", "eth0 00000000 00000000 0003", "eth0 000012AC 010012AC 0003", "eth0 00000000 010012AC 0001", "eth0 00000000 010012AC 0003 0 0 0 00FFFFFF", "eth0 00000000 08080808 0003"} {
		if got := bridgeGateway(routes); got != "" {
			t.Fatal(routes, got)
		}
	}
}

func TestComposeProxy(t *testing.T) {
	for _, key := range []string{"TRUST_PROXY", "TRUSTED_PROXY_IPS", "SCRCPYGATE_COMPOSE_TRUST_PROXY", "SCRCPYGATE_COMPOSE_TRUSTED_PROXY_IPS", "SCRCPYGATE_CONFIG_FILE"} {
		t.Setenv(key, "")
	}
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "true")
	t.Setenv("SCRCPYGATE_BRIDGE_BIND", "127.0.0.1")
	t.Setenv("PUBLIC_BASE_URL", "https://example.org")
	for _, tc := range []struct{ key, value, want string }{
		{"PUBLIC_BASE_URL", "https://example.org", "172.18.0.1"},
		{"PUBLIC_BASE_URL", "http://127.0.0.1:5000", ""},
		{"PUBLIC_BASE_URL", "", ""},
		{"SCRCPYGATE_BRIDGE_BIND", "", ""},
		{"SCRCPYGATE_BRIDGE_BIND", "0.0.0.0", ""},
		{"TRUST_PROXY", "false", ""},
		{"SCRCPYGATE_COMPOSE_TRUST_PROXY", "set:false", ""},
		{"TRUSTED_PROXY_IPS", "127.0.0.1,::1", "127.0.0.1,::1"},
		{"SCRCPYGATE_COMPOSE_TRUSTED_PROXY_IPS", "set:10.0.0.2", "10.0.0.2"},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			c := &Config{file: map[string]string{}}
			c.bridgeDefaults(func(string) ([]byte, error) { return []byte(bridgeRoutes), nil })
			if c.String("TRUSTED_PROXY_IPS", "") != tc.want || c.Bool("TRUST_PROXY", false) != (tc.want == "172.18.0.1") {
				t.Fatal(c.file)
			}
		})
	}
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	c, err := Load()
	if err != nil || c.Bool("TRUST_PROXY", false) || c.String("TRUSTED_PROXY_IPS", "") != "" {
		t.Fatal(c, err)
	}
}
