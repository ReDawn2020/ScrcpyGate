package api

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
)

func networkScopeFixture(t *testing.T, scope, plain string, want int) *Server {
	t.Helper()
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "false")
	s, _ := fixture(t)
	sid, csrf := adminSession(t, s)
	data := fmt.Sprintf(`{"revision":0,"scope":%q,"http_scope":%q,"allowlist":[],"confirm_http":true}`, scope, plain)
	r := httptest.NewRequest("PUT", "https://localhost/api/admin/network-access", strings.NewReader(data))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Origin", "https://localhost")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", csrf)
	r.AddCookie(&http.Cookie{Name: s.cookie, Value: sid})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("PUT scope=%s http_scope=%s: got %d, want %d: %s", scope, plain, w.Code, want, w.Body)
	}
	return s
}

func checkScopeLogin(t *testing.T, s *Server, scheme, peer, client, proto string, allow bool) {
	t.Helper()
	r := httptest.NewRequest("GET", scheme+"://localhost/login", nil)
	r.RemoteAddr = net.JoinHostPort(peer, "1234")
	if client != "" {
		r.Header.Set("X-Forwarded-For", client)
	}
	if proto != "" {
		r.Header.Set("X-Forwarded-Proto", proto)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	want := 403
	if allow {
		want = 200
	}
	if w.Code != want {
		t.Errorf("%s /login from %s (XFF=%q XFP=%q): got %d, want %d", scheme, peer, client, proto, w.Code, want)
	}
}

func TestNetworkScopeMatrix(t *testing.T) {
	// Each scope includes all preceding groups; HTTP cannot be broader than HTTPS.
	levels := []struct {
		name string
		ips  []string
	}{
		{"none", nil},
		{"local", []string{"127.0.0.1", "127.0.0.2", "::1", "::ffff:127.0.0.1"}},
		{"lan", []string{"10.0.0.7", "172.16.0.7", "172.31.255.7", "192.168.1.7", "::ffff:10.0.0.7", "fc00::7", "fd12::7"}},
		{"public", []string{"192.0.2.7", "::ffff:192.0.2.7", "172.32.0.7", "100.64.0.7", "169.254.1.7", "fe80::7", "2001:db8::7"}},
	}
	for secure, scope := range levels {
		if secure == 0 {
			continue
		}
		for plain, httpScope := range levels {
			t.Run(scope.name+"/"+httpScope.name, func(t *testing.T) {
				if plain > secure {
					networkScopeFixture(t, scope.name, httpScope.name, 400)
					return
				}
				s := networkScopeFixture(t, scope.name, httpScope.name, 200)
				for level, group := range levels {
					for _, ip := range group.ips {
						checkScopeLogin(t, s, "https", ip, "", "", level <= secure)
						checkScopeLogin(t, s, "http", ip, "", "", level <= plain)
					}
				}
			})
		}
	}
}

func TestNetworkScopeTrustedProxyAfterReload(t *testing.T) {
	s := networkScopeFixture(t, "lan", "none", 200)
	t.Setenv("TRUST_PROXY", "true")
	t.Setenv("TRUSTED_PROXY_IPS", "127.0.0.1")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(s.db, cfg, s.events, s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded.Close)
	check := func(client, proto string, allow bool) {
		t.Helper()
		checkScopeLogin(t, reloaded, "http", "127.0.0.1", client, proto, allow)
	}
	const client = "fd12:3456:789a::42"
	check("127.0.0.1", "https", true)
	check(client, "https", true)
	check(client, "http", false)
	check("192.0.2.7", "https", false)
	check("not-an-ip", "https", false)
	check("", "https", false)
	if err := s.db.Ban(client, "admin", "", "1h", 0, false); err != nil {
		t.Fatal(err)
	}
	check(client, "https", false)
}
