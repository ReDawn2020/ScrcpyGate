package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Revocation must interrupt the upstream handshake, not wait for its 8s timeout
// or misreport a withdrawn grant as an ALAS outage.
func TestNetworkPanelRevokeDuringDial(t *testing.T) {
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "false")
	for _, reason := range []string{"network", "grant"} {
		t.Run(reason, func(t *testing.T) {
			s, sid, device := nativeFixture(t)
			put := networkAdminClient(t, s, "https", "127.0.0.1")
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			started, stopped := make(chan struct{}), make(chan struct{})
			native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/healthz" {
					t.Error("unexpected upstream request", r.URL.Path)
					return
				}
				close(started)
				select {
				case <-r.Context().Done():
					close(stopped)
				case <-ctx.Done():
				}
			}))
			t.Cleanup(native.Close)
			configurePanel(t, s, native.URL)
			r := httptest.NewRequestWithContext(ctx, "GET", "http://localhost/alas/embed/proxy/api/v1/ws?device_id="+device+"&config=Demo", nil)
			r.RemoteAddr = "192.168.50.9:1234"
			r.Header.Set("Origin", "http://localhost")
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
			r.AddCookie(&http.Cookie{Name: s.cookie, Value: sid})
			done := make(chan int, 1)
			go func() {
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				done <- w.Code
			}()
			select {
			case <-started:
			case status := <-done:
				t.Fatal("panel rejected before dialing", status)
			case <-ctx.Done():
				t.Fatal("upstream dial did not start")
			}
			if reason == "network" {
				put(M{"revision": 0, "scope": "local", "http_scope": "local", "allowlist": []string{}}, 200, "")
			} else {
				off := false
				if status, detail := s.saveGrant(grant{User: "viewer", Name: "Demo", Enabled: &off}); status != 200 {
					t.Fatal(status, detail)
				}
			}
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal("revocation left the ALAS request running")
			}
			select {
			case status := <-done:
				if status != http.StatusForbidden {
					t.Fatal("expected 403 before upgrade, got", status)
				}
			case <-ctx.Done():
				t.Fatal("panel handler did not return")
			}
		})
	}
}
