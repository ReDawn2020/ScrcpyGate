package api

import (
	"net/http/httptest"
	"slices"
	"testing"
)

func TestNetworkProxyForwardedHeaders(t *testing.T) {
	t.Setenv("SCRCPYGATE_CONFIG_FILE", "")
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "true")
	t.Setenv("TRUSTED_PROXY_IPS", "10.0.0.0/24")
	s, _ := fixture(t)
	save := networkAdminClient(t, s, "https", "127.0.0.1")
	save(M{"revision": 0, "scope": "lan", "http_scope": "local", "allowlist": []string{}}, 200, "")

	// The client scheme must win over TLS on the proxy hop. Malformed
	// headers must not fall back to a permitted scheme or loopback address.
	for _, tc := range []struct {
		name, hop, client string
		proto             []string
		want              int
	}{
		{"tls-terminated", "http", "192.168.1.9, 10.0.0.2", []string{"https"}, 200},
		{"tls-upstream-only", "https", "192.168.1.9", []string{"http"}, 403},
		{"missing", "https", "127.0.0.1", nil, 403},
		{"unsupported", "http", "127.0.0.1", []string{"ftp"}, 403},
		{"combined", "http", "127.0.0.1", []string{"https, http"}, 403},
		{"duplicate", "http", "127.0.0.1", []string{"https", "http"}, 403},
		{"untrusted-middle-hop", "http", "127.0.0.1, 192.0.2.1, 10.0.0.2", []string{"https"}, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", tc.hop+"://localhost/login", nil)
			r.RemoteAddr = "10.0.0.1:1234"
			r.Header.Set("X-Forwarded-For", tc.client)
			for _, proto := range tc.proto {
				r.Header.Add("X-Forwarded-Proto", proto)
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("login: got %d, want %d", w.Code, tc.want)
			}
		})
	}
}

func TestNetworkProxyDeploymentAllowlists(t *testing.T) {
	t.Setenv("SCRCPYGATE_CONFIG_FILE", "")
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "true")
	t.Setenv("TRUSTED_PROXY_IPS", "10.0.0.0/24,invalid,10.0.0.0/24,fd00::1")
	t.Setenv("ALLOWED_HOSTS", "Ui.Example:8443,ui.example,omit@example.org,invalid.example/path")
	t.Setenv("ALLOWED_ORIGINS", "https://ui.example:8443/,https://omit@example.org,https://invalid.example/?probe=omit,https://invalid.example/path")
	t.Setenv("ALAS_EMBED_ORIGIN", "https://panel.example:8443")
	t.Setenv("NOTIFICATION_ALLOWED_HOSTS", "Notify.Example,notify.example,invalid.example:443,omit@example.org")
	t.Setenv("ALAS_ALLOWED_HOSTS", "*.Device.Example,invalid.example/path")
	t.Setenv("ALAS_ALLOWED_CIDRS", "192.0.2.7/24")
	s, db := fixture(t)
	if err := db.Save(map[string]string{"geo_allow_cidrs": "192.168.0.0/16,invalid"}); err != nil {
		t.Fatal(err)
	}
	read := networkAdminClient(t, s, "https", "127.0.0.1")
	lists := read(nil, 200, "")["allowlists"].(M)
	if _, ok := lists["geo_cidrs"]; ok {
		t.Fatal("retired geo exceptions exposed as an active allowlist")
	}
	for key, want := range map[string][]any{
		"hosts":              {"localhost", "127.0.0.1", "::1", "scrcpygate", "web-scrcpy", "ui.example", "panel.example"},
		"origins":            {"https://ui.example:8443", "https://panel.example:8443"},
		"proxy_ips":          {"10.0.0.0/24", "fd00::1"},
		"notification_hosts": {"notify.example"},
		"alas_hosts":         {"*.device.example"},
		"alas_cidrs":         {"192.0.2.0/24"},
	} {
		if got, ok := lists[key].([]any); !ok || !slices.Equal(got, want) {
			t.Errorf("allowlists.%s: got %v, want %v", key, lists[key], want)
		}
	}
	t.Setenv("TRUST_PROXY", "false")
	if got, ok := read(nil, 200, "")["allowlists"].(M)["proxy_ips"].([]any); !ok || len(got) != 0 {
		t.Errorf("disabled proxy still exposes trusted IPs: %v", got)
	}
}
