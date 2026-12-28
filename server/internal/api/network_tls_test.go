package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNetworkTLSLoopback(t *testing.T) {
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "false")
	s, _ := fixture(t)
	plain := httptest.NewServer(s)
	secure := httptest.NewTLSServer(s)
	for _, endpoint := range []*httptest.Server{plain, secure} {
		t.Cleanup(endpoint.Close)
		endpoint.Client().Timeout = 5 * time.Second
		endpoint.Client().CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	check := func(endpoint *httptest.Server, path string, want int) {
		t.Helper()
		res, err := endpoint.Client().Get(endpoint.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if _, err := io.Copy(io.Discard, res.Body); err != nil || res.StatusCode != want {
			t.Fatalf("GET %s%s: got %d, want %d (read error: %v)", endpoint.URL, path, res.StatusCode, want, err)
		}
	}
	paths := []string{"/login", "/static/assets/alas-shell.js", "/api/access-status", "/alas/access-status"}
	for _, path := range paths {
		check(plain, path, 200)
	}

	// Change the shared policy over an actual TLS connection, without proxy headers.
	const policy = `{"revision":0,"scope":"local","http_scope":"none","allowlist":[]}`
	req, err := http.NewRequestWithContext(t.Context(), "PUT", secure.URL+networkAdminPath, strings.NewReader(policy))
	if err != nil {
		t.Fatal(err)
	}
	sid, csrf := adminSession(t, s)
	req.AddCookie(&http.Cookie{Name: s.cookie, Value: sid})
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", secure.URL)
	res, err := secure.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
		t.Fatal("expected successful policy update over verified TLS, got", res.Status)
	}
	for _, path := range paths {
		check(plain, path, 403)
		check(secure, path, 200)
	}
	check(plain, "/healthz", 200)
	check(secure, "/healthz", 200)
}
