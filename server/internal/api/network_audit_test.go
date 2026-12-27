package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNetworkAccessAudit(t *testing.T) {
	s := networkScopeFixture(t, "local", "local", 200)
	sid, _ := adminSession(t, s)
	if err := s.db.Save(map[string]string{"access_log_enabled": "true"}); err != nil {
		t.Fatal(err)
	}

	// Include a successful visit so an ignored decision filter cannot pass.
	checkScopeLogin(t, s, "https", "127.0.0.1", "", "", true)
	const peer = "192.0.2.23"
	r := httptest.NewRequest("GET", "https://localhost/login?audit_probe=not_for_logs", nil)
	r.RemoteAddr = peer + ":1234"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("public login: got %d, want 403", w.Code)
	}

	get := func(path string) (M, []M) {
		t.Helper()
		r := httptest.NewRequest("GET", "https://localhost/api/admin/access/"+path, nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.AddCookie(&http.Cookie{Name: s.cookie, Value: sid})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("access/%s: got %d, want 200", path, w.Code)
		}
		if strings.Contains(w.Body.String(), "audit_probe") || strings.Contains(w.Body.String(), "not_for_logs") {
			t.Fatalf("access/%s leaked a query parameter", path)
		}
		var out struct {
			Stats M   `json:"stats"`
			Items []M `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Stats, out.Items
	}

	stats, items := get("summary")
	if stats["denied_network"] != float64(1) || stats["denied_ban"] != float64(0) || stats["denied_geo"] != float64(0) {
		t.Fatalf("unexpected denial totals: %v", stats)
	}
	byIP := make(map[string]any)
	for _, row := range items {
		byIP[row["source_ip"].(string)] = row["denied_network"]
	}
	if byIP[peer] != float64(1) || byIP["127.0.0.1"] != float64(0) {
		t.Fatalf("unexpected network denials per IP: %v", byIP)
	}
	_, records := get("records?decision=deny_network")
	if len(records) != 1 || records[0]["source_ip"] != peer || records[0]["decision"] != "deny_network" || records[0]["status"] != float64(403) {
		t.Fatalf("unexpected filtered network denials: %v", records)
	}
}
