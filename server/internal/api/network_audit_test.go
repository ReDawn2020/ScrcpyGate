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
	sid, csrf := adminSession(t, s)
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

	for _, req := range []struct{ method, path, body, key string }{
		{"GET", "records?decision=deny_network", "", "items"},
		{"POST", "export", `{"decision":"deny_network","before_id":1}`, "records"},
	} {
		r := httptest.NewRequest(req.method, "https://localhost/api/admin/access/"+req.path, strings.NewReader(req.body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		r.AddCookie(&http.Cookie{Name: s.cookie, Value: sid})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("access/%s: got %d, want 200", req.path, w.Code)
		}
		if strings.Contains(w.Body.String(), "audit_probe") || strings.Contains(w.Body.String(), "not_for_logs") {
			t.Fatalf("access/%s leaked a query parameter", req.path)
		}
		var out M
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		records, _ := out[req.key].([]any)
		if len(records) != 1 {
			t.Fatalf("access/%s: unexpected filtered results: %v", req.path, out)
		}
		row := records[0].(M)
		if row["source_ip"] != peer || row["decision"] != "deny_network" || row["status"] != float64(403) {
			t.Fatalf("access/%s: unexpected network denial: %v", req.path, row)
		}
	}
}
