package api

import (
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestNetworkHTTPVerification(t *testing.T) {
	t.Setenv("TRUST_PROXY", "false")
	t.Setenv("SCRCPYGATE_COMPOSE_DEFAULTS", "false")
	s, _ := fixture(t)
	check := func(scheme, ip string, want bool) {
		t.Helper()
		for _, query := range []string{"status=1", "user=admin"} {
			r := httptest.NewRequest("GET", scheme+"://localhost/api/auth/challenge?"+query, nil)
			r.RemoteAddr = ip + ":1234"
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			var out M
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out["http_verification"] != want {
				t.Fatalf("unexpected capability: %s %s %s (%d)", scheme, ip, query, w.Code)
			}
			if (out["challenge"] != nil) != (query == "user=admin") {
				t.Fatal("capability changed challenge issuance")
			}
		}
	}
	check("http", "192.168.2.10", false)
	put := networkAdminClient(t, s, "https", "127.0.0.1")
	put(M{"scope": "public", "http_scope": "lan", "revision": 0, "allowlist": []string{}, "confirm_http": true}, 200, "")
	check("http", "192.168.2.11", true)
	check("https", "192.0.2.8", false)
	checkScopeLogin(t, s, "http", "192.0.2.8", "", "", false)
}

func TestNetworkLateHandshake(t *testing.T) {
	var h hub
	h.init()
	peer := networkPeer{ip: netip.MustParseAddr("10.1.1.2")}
	pages := []*page{{device: "stream"}, {device: "control", controlClient: "test"}, {device: "@panel", panel: true}}
	for _, p := range pages {
		p.peer, p.revoked = peer, make(chan struct{})
		if !h.register(p) {
			t.Fatal("initial registration rejected")
		}
	}
	policy := &networkPolicy{Revision: 1, Scope: "lan", HTTP: "none", Allowlist: []string{}}
	if !policy.compile() {
		t.Fatal("policy rejected")
	}
	h.publishNetwork(policy)
	h.publishNetwork(policy) // never close a channel twice
	for _, p := range pages {
		select {
		case <-p.revoked:
		default:
			t.Fatal("old socket survived", p.device)
		}
		h.unregister(p)
	}
	if h.register(&page{peer: peer}) {
		t.Fatal("late handshake escaped policy")
	}
	peer.https = true
	if !h.register(&page{peer: peer}) {
		t.Fatal("allowed HTTPS handshake rejected")
	}
}
