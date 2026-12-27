package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestNetworkScopeRevokesLiveEvents(t *testing.T) {
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	t.Setenv("TRUST_PROXY", "true")
	t.Setenv("TRUSTED_PROXY_IPS", "127.0.0.1,::1")
	t.Setenv("EVENT_SESSION_RECHECK_SECONDS", "60")
	s, _ := fixture(t)
	admin, csrf := adminSession(t, s)
	viewer, _ := addViewer(t, s)
	const local, lan = "127.0.0.2", "192.168.50.9"
	// Wait for the handler's deferred unregister, not just the close frame.
	finished := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.ServeHTTP(w, r)
		if r.Header.Get("X-Forwarded-For") == lan {
			finished <- struct{}{}
		}
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	headers := func(sid, ip string) http.Header {
		return http.Header{
			"Cookie":            {s.cookie + "=" + sid},
			"Origin":            {server.URL},
			"X-Forwarded-For":   {ip},
			"X-Forwarded-Proto": {"http"},
		}
	}
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws/events"
	connect := func(sid, ip, user string) *websocket.Conn {
		t.Helper()
		c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: headers(sid, ip)})
		if err != nil {
			t.Fatal(ip, err)
		}
		t.Cleanup(func() { c.CloseNow() })
		var hello M
		if err := wsjson.Read(ctx, c, &hello); err != nil || hello["type"] != "hello" || hello["username"] != user {
			t.Fatal(ip, err, hello)
		}
		return c
	}
	allowed := connect(admin, local, "admin")
	allowed.CloseRead(ctx)
	remote := connect(viewer, lan, "viewer")

	const policy = `{"revision":0,"scope":"local","http_scope":"local","allowlist":[],"confirm_http":false}`
	req, err := http.NewRequestWithContext(ctx, "PUT", server.URL+"/api/admin/network-access", strings.NewReader(policy))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = headers(admin, local)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatal("save network policy:", res.Status)
	}
	if _, _, err := remote.Read(ctx); websocket.CloseStatus(err) != 4403 {
		t.Fatalf("expected LAN close 4403, got %v", err)
	}
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal("LAN handler did not exit")
	}
	s.live.mu.Lock()
	_, queued := s.live.exits["viewer"]
	s.live.mu.Unlock()
	if queued {
		t.Error("network revocation queued an automatic exit")
	}
	if err := allowed.Ping(ctx); err != nil {
		t.Fatal("loopback connection lost:", err)
	}
	c, res, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: headers(viewer, lan)})
	if c != nil {
		c.CloseNow()
	}
	if err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on LAN reconnect, got %v, %v", res, err)
	}
}
