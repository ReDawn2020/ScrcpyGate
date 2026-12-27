package storage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestHistorySnapshot backfills older samples during export and checks the legacy storage contract.
func TestHistorySnapshot(t *testing.T) {
	dir := t.TempDir()
	h, e := OpenHistory(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	now := float64(time.Now().Unix())
	m := Seat{ID: "log", Device: "one", Owner: "admin", Username: "bob", Seat: "first", Started: now, Expires: now + 900}
	appendRow := func(seq int64) error {
		return h.Append(m, "::1", "browser", "recording", []Sample{{Seq: seq, T: 1000 - seq, Kind: "cadence", Level: "warn", Data: map[string]any{"sdp": "private", "route": "direct", "gatewayGapMs": 1.5, "sourcePtsGapMs": 12.0, "reason": "https://private"}}})
	}
	if appendRow(0) == nil || appendRow(1) != nil || appendRow(1) != nil {
		t.Fatal("validation or replay")
	}
	done := make(chan error, 1)
	go func() {
		for i := int64(2); i <= 305; i++ {
			if e := appendRow(i); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	for i := 0; i < 16; i++ {
		snap, e := h.History("one", "log", 0, true)
		if e != nil {
			t.Fatal(e)
		}
		seat := snap["session"].(map[string]any)["seats"].([]map[string]any)[0]
		if seat["entries"] != int64(len(snap["events"].([]map[string]any))) || seat["issues"] != seat["entries"] {
			t.Fatal(seat)
		}
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	part, e := h.History("one", "log", 0, false)
	if e != nil || part["more"] != true || len(part["events"].([]map[string]any)) != 300 {
		t.Fatal(e)
	}
	data, _ := json.Marshal(part)
	if strings.Contains(string(data), "private") || !strings.Contains(string(data), `"data":{"gatewayGapMs":1.5,"route":"direct","sourcePtsGapMs":12}`) {
		t.Fatal("unsafe event")
	}
	if other, e := h.History("two", "log", 0, true); e != nil || other != nil || h.Delete("one", "log") == nil {
		t.Fatal("scope or premature deletion", e)
	}
	// Use a separate connection and the historical SQL, not the current history writer.
	legacy, e := openSQLite(dir, "mirror-history.sqlite3")
	if e != nil {
		t.Fatal(e)
	}
	defer legacy.Close()
	var entries, earliest int
	if e = legacy.QueryRow(`SELECT count(*),min(stamp) FROM events WHERE sid='log' AND seat='first' AND stream='browser'`).Scan(&entries, &earliest); e != nil || entries != 305 || earliest != 695 {
		t.Fatal("legacy event lookup", entries, earliest, e)
	}
	if _, e = legacy.Exec(`UPDATE seats SET status='left',updated=? WHERE sid='log' AND seat='first'`, now+1.5); e != nil {
		t.Fatal(e)
	}
	doc, e := h.History("one", "log", 0, true)
	if e != nil {
		t.Fatal(e)
	}
	seat := doc["session"].(map[string]any)["seats"].([]map[string]any)[0]
	if seat["status"] != "left" || seat["updated"] != now+1.5 {
		t.Fatal("legacy departure", seat)
	}
	events := doc["events"].([]map[string]any)
	if len(events) != 305 || events[0]["t"] != int64(695) || events[304]["t"] != int64(999) {
		t.Fatalf("unexpected export order or count: %d events", len(events))
	}
	if h.Finish("log", "") != nil || h.Delete("two", "log") == nil || h.Delete("one", "log") != nil || appendRow(306) == nil {
		t.Fatal("late checkpoint resurrected history")
	}
}
