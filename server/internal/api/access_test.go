package api

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAccessAdministration checks self-ban confirmation, socket withdrawal and scoped export.
func TestAccessAdministration(t *testing.T) {
	s, db := fixture(t)
	if got := s.db.Setting("access_log_enabled", ""); got != "false" {
		t.Fatalf("access detail default = %q, want false", got)
	}
	sid, k := adminSession(t, s)
	op := func(method, path, data string, code int) M {
		t.Helper()
		w := call(s, method, "/api/admin/"+path, data, sid, k)
		var out M
		if w.Code != code || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(path, w.Code, w.Body)
		}
		return out
	}
	call(s, "GET", "/login", "", "", "")
	if records := op("GET", "access/records", "", 200); records["enabled"] != false || len(records["items"].([]any)) != 0 {
		t.Fatalf("access records collected by default: %v", records)
	}
	if err := db.Save(map[string]string{"access_log_enabled": "true"}); err != nil {
		t.Fatal(err)
	}
	op("POST", "ip-bans", `{"ip":"192.0.2.1","preset":"1h"}`, 409)
	op("POST", "ip-bans", `{"ip":"127.0.0.1","preset":"1h"}`, 400)
	p := &page{ip: "192.0.2.23", device: "d", revoked: make(chan struct{})}
	s.live.register(p)
	defer s.live.unregister(p)
	if op("POST", "ip-bans", `{"ip":"192.0.2.23","preset":"1h"}`, 200)["closed_connections"] != float64(1) {
		t.Fatal("open socket")
	}
	if len(op("GET", "ip-bans", "", 200)["items"].([]any)) != 1 {
		t.Fatal("list")
	}
	r := httptest.NewRequest("GET", "http://localhost/login?sensitive=123", nil)
	r.RemoteAddr = "192.0.2.23:3223"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"summary", "status", "hints"} {
		if w := call(s, "GET", "/api/admin/access/"+path, "", sid, k); w.Code != 404 {
			t.Fatalf("%s endpoint still available: %d", path, w.Code)
		}
	}
	if rows := op("GET", "access/records?ban_state=active", "", 200)["items"].([]any); len(rows) != 1 || rows[0].(M)["source_ip"] != "192.0.2.23" {
		t.Fatalf("unexpected ban filter: %v", rows)
	}
	op("DELETE", "ip-bans/192.0.2.23", "", 200)
	if len(op("GET", "ip-bans/192.0.2.23/events", "", 200)["items"].([]any)) != 2 {
		t.Fatal("events")
	}
	records := op("GET", "access/records?decision=deny_ban", "", 200)
	if records["items"].([]any)[0].(M)["status"] != float64(403) || records["stats"] != nil || records["hints"] != nil {
		t.Fatal("decision")
	}
	export := op("POST", "access/export", `{"source_ip":"192.0.2.23","status_class":"4xx"}`, 200)
	rows := export["records"].([]any)
	raw, _ := json.Marshal(export)
	if len(rows) != 1 || rows[0].(M)["status"] != float64(403) || export["exported_count"] != float64(1) || export["truncated"] != false || strings.Contains(string(raw), "sensitive") {
		t.Fatalf("unexpected export: %v", export)
	}
	if w := call(s, "POST", "/api/admin/access/export", "{}", sid, ""); w.Code != 400 {
		t.Fatalf("export without CSRF token: %d", w.Code)
	}
	viewer, token := addViewer(t, s)
	if w := call(s, "POST", "/api/admin/access/export", "{}", viewer, token); w.Code != 403 {
		t.Fatalf("viewer export: %d", w.Code)
	}
}

// TestAccessExportWindowAndCap ensures paging and stale records cannot silently affect an export.
func TestAccessExportWindowAndCap(t *testing.T) {
	s, db := fixture(t)
	sid, token := adminSession(t, s)
	if _, err := db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10001)
		INSERT INTO access_records(ts,request_id) SELECT 1700000000,CAST(i AS TEXT) FROM n;
		INSERT INTO access_records(ts) VALUES(1699999999),(1700000001)`); err != nil {
		t.Fatal(err)
	}
	w := call(s, "POST", "/api/admin/access/export", `{"from_ts":1700000000,"to_ts":1700000000,"limit":1,"before_id":1,"offset":3}`, sid, token)
	var out struct {
		Records []struct {
			RequestID string `json:"request_id"`
		} `json:"records"`
		Truncated bool `json:"truncated"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || !out.Truncated || len(out.Records) != 10000 || out.Records[0].RequestID != "10001" || out.Records[9999].RequestID != "2" {
		t.Fatalf("export: status=%d truncated=%t rows=%d", w.Code, out.Truncated, len(out.Records))
	}
}

// TestAccessRecordCursorPagesDistinctRows checks direct detail lookup continues from its last row.
func TestAccessRecordCursorPagesDistinctRows(t *testing.T) {
	s, db := fixture(t)
	if err := db.Save(map[string]string{"access_log_enabled": "true"}); err != nil {
		t.Fatal(err)
	}
	for i := int64(1); i <= 3; i++ {
		if _, err := db.Exec("INSERT INTO access_records(ts,source_ip,route_template,status) VALUES(?,?,?,?)", time.Now().Unix()-i, "192.0.2.1", "/", 200); err != nil {
			t.Fatal(err)
		}
	}
	sid, key := adminSession(t, s)
	read := func(cursor string) M {
		t.Helper()
		w := call(s, "GET", "/api/admin/access/records?from_ts=0&limit=1"+cursor, "", sid, key)
		var result M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result["items"].([]any)) != 1 {
			t.Fatal(w.Code, w.Body)
		}
		return result
	}
	first := read("")
	cursor := strconv.FormatFloat(first["page"].(M)["next_before_id"].(float64), 'f', 0, 64)
	second := read("&before_id=" + cursor)
	firstID := first["items"].([]any)[0].(M)["id"].(float64)
	secondID := second["items"].([]any)[0].(M)["id"].(float64)
	if firstID <= secondID {
		t.Fatalf("cursor repeated or reordered rows: first=%v second=%v", firstID, secondID)
	}
}
