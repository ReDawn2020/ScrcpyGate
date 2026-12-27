package api

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/config"
)

const networkAdminPath = "/api/admin/network-access"

func TestNetworkAdminAuthorization(t *testing.T) {
	s, _ := fixture(t)
	viewer, key := addViewer(t, s)
	for _, method := range []string{"GET", "PUT"} {
		if w := call(s, method, networkAdminPath, "{}", "", ""); w.Code != 401 {
			t.Fatalf("anonymous %s: got %d", method, w.Code)
		}
		if w := call(s, method, networkAdminPath, "{}", viewer, key); w.Code != 403 {
			t.Fatalf("viewer %s: got %d", method, w.Code)
		}
	}
	admin, _ := adminSession(t, s)
	if w := call(s, "PUT", networkAdminPath, "{}", admin, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "csrf failed") {
		t.Fatalf("missing CSRF: %d %s", w.Code, w.Body)
	}
}

// A nil policy reads the current snapshot. All writes come from the same browser session.
func networkAdminClient(t *testing.T, s *Server, scheme, ip string) func(M, int, string) M {
	t.Helper()
	sid, csrf := adminSession(t, s)
	return func(policy M, status int, code string) M {
		t.Helper()
		method := "GET"
		var buf bytes.Buffer
		if policy != nil {
			method = "PUT"
			if err := json.NewEncoder(&buf).Encode(policy); err != nil {
				t.Fatal(err)
			}
		}
		origin := scheme + "://localhost"
		r := httptest.NewRequest(method, origin+networkAdminPath, &buf)
		r.RemoteAddr = net.JoinHostPort(ip, "1234")
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		r.AddCookie(&http.Cookie{Name: s.cookie, Value: sid})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var result M
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &result) != nil || (code != "" && result["code"] != code) {
			t.Fatalf("%s %v: want %d %q, got %d %s", method, policy, status, code, w.Code, w.Body)
		}
		return result
	}
}

func TestNetworkAdminUpdate(t *testing.T) {
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "false")
	s, _ := fixture(t)
	const ip = "192.168.4.10"
	request := networkAdminClient(t, s, "http", ip)
	initial := request(nil, 200, "")
	revision, ok := initial["revision"].(float64)
	if !ok || initial["configured"] != false || initial["source_ip"] != ip || initial["source_scope"] != "lan" || initial["scheme"] != "http" {
		t.Fatal("unexpected initial snapshot", initial)
	}
	policy := func(scope, plain string, confirm bool, sources ...string) M {
		return M{"revision": revision, "scope": scope, "http_scope": plain, "allowlist": append([]string{}, sources...), "confirm_http": confirm}
	}
	request(policy("local", "local", false), 409, "self_lockout")
	request(policy("lan", "local", false), 409, "self_lockout")
	request(policy("lan", "lan", true, "192.168.5.0/24"), 409, "self_lockout")
	request(policy("lan", "lan", true, ip, "192.168.4.0/33"), 400, "")
	request(policy("lan", "lan", false), 409, "http_confirmation_required")
	request(policy("public", "public", false), 409, "http_confirmation_required")

	saved := request(policy("lan", "lan", true, "192.168.4.0/24", "fd12::/64", "192.0.2.7"), 200, "")
	next, ok := saved["revision"].(float64)
	if !ok || next <= revision || saved["configured"] != true {
		t.Fatal("missing revision advance", saved)
	}
	request(policy("public", "public", true), 409, "revision_conflict")
	revision = next
	request(policy("lan", "lan", false), 409, "http_confirmation_required")
	if got := request(nil, 200, ""); got["revision"] != next || got["scope"] != "lan" || got["http_scope"] != "lan" {
		t.Fatal("rejected writes changed the policy", got)
	}
	// A CIDR admits its other members, but even an explicit IP cannot widen the scope.
	checkScopeLogin(t, s, "http", "192.168.4.11", "", "", true)
	checkScopeLogin(t, s, "https", "fd12::7", "", "", true)
	checkScopeLogin(t, s, "https", "192.168.5.11", "", "", false)
	checkScopeLogin(t, s, "https", "192.0.2.7", "", "", false)
}

func TestNetworkAdminSecureCookie(t *testing.T) {
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "false")
	for key, value := range map[string]string{"SESSION_COOKIE_SECURE": "true", "PUBLIC_BASE_URL": "https://localhost"} {
		t.Run(key, func(t *testing.T) {
			base, db := fixture(t)
			t.Setenv(key, value)
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			s, err := New(db, cfg, base.events, base.root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			request := networkAdminClient(t, s, "https", "127.0.0.1")
			initial := request(nil, 200, "")
			if initial["secure_cookie"] != true || initial["scheme"] != "https" {
				t.Fatal("unexpected HTTPS snapshot", initial)
			}
			policy := M{"revision": initial["revision"], "scope": "local", "http_scope": "local", "allowlist": []string{}, "confirm_http": true}
			request(policy, 409, "secure_cookie_required")
			policy["http_scope"] = "none"
			request(policy, 200, "")
			checkScopeLogin(t, s, "https", "127.0.0.1", "", "", true)
			checkScopeLogin(t, s, "http", "127.0.0.1", "", "", false)
		})
	}
}
