package audit

import (
	"testing"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
)

// TestFlush checks that shutdown commits the audit chain and matching access records.
func TestFlush(t *testing.T) {
	dir := t.TempDir()
	s, e := storage.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.Save(map[string]string{"access_log_enabled": "true"}); e != nil {
		t.Fatal(e)
	}
	// Start from a legacy event hashed with compact, sorted UTF-8 JSON (no HTML escapes).
	const legacyHash = "ae31de8ed5c0befb0642131eb7ed75c7cbf085946e0f10cffc9dcdfe62c95e9b"
	if _, e = s.Exec(`INSERT INTO audit_log(id,event_id,ts,username,actor_role,action,outcome,user_agent,schema_version,event_hash)
		VALUES(1,'legacy',1700000000,'demo','user','login_success','success','测试 & <ok>',2,?)`, legacyHash); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Exec(`UPDATE audit_integrity_state SET head_event_id=1,head_event_hash=?,event_count=1 WHERE singleton=1`, legacyHash); e != nil {
		t.Fatal(e)
	}
	log := Start(s)
	for range 3 {
		log.Write(Event{User: "demo", Role: "user", Action: "login_success", Route: "/api/auth/login", Method: "POST", Status: 200, Agent: "测试 & <ok>"})
	}
	log.Close()
	var a, b int
	if e = s.QueryRow("SELECT event_count,(SELECT count(*) FROM access_records) FROM audit_integrity_state").Scan(&a, &b); e != nil || a != 4 || b != 3 {
		t.Fatal(a, b, e)
	}
	if result := Verify(t.Context(), s); result["ok"] != true || result["checked"] != 4 {
		t.Fatal("legacy chain extension", result)
	}
	if e = Maintain(s, time.Now().Add(60*24*time.Hour)); e != nil {
		t.Fatal(e)
	}
	if e = s.QueryRow("SELECT event_count,pruned_count FROM audit_integrity_state").Scan(&a, &b); e != nil || a != 0 || b != 4 {
		t.Fatal(a, b, e)
	}
	if result := Verify(t.Context(), s); result["ok"] != true || result["anchor_event_id"] != int64(4) {
		t.Fatal("pruned chain", result)
	}
}
