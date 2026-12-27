package api

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestRedawnCatalogRejectsInvalidSchema(t *testing.T) {
	for _, raw := range []string{
		`{"menu":{},"args":{}}`, `{"args":{"Main":{}}}`, `{"menu":{"Group":{"tasks":["Main"]}}}`,
		`{"menu":{"Group":{"tasks":null}},"args":{"Main":{}}}`, `{"menu":{},"args":{"Main":null}}`,
		`{"menu":{"Group":{"tasks":["Main",2]}},"args":{}}`, `{"menu":{},"args":{"Main.Key":{}}}`,
		`{"menu":{"Group":{"tasks":["constructor"]}},"args":{}}`, `{"menu":{},"args":{"A":{},"A":{}}}`,
	} {
		if groups, _ := redawnCatalog(jsontext.Value(raw)); len(groups) != 0 {
			t.Errorf("accepted invalid catalog %s", raw)
		}
	}
}

// Exercise the actual router, native schema RPC and shared SQLite format. The
// test peer deliberately changes its catalog between GET and PUT operations.
func TestRedawnVisibility(t *testing.T) {
	s, db := fixture(t)
	admin, csrf := adminSession(t, s)
	viewer, key := addViewer(t, s)
	const path = "/api/admin/alas/redawn-visibility"
	if w := call(s, "GET", path, "", viewer, key); w.Code != 403 {
		t.Fatal("ordinary user opened task settings", w.Code)
	}
	if w := call(s, "PUT", path, `{}`, admin, ""); w.Code != 400 {
		t.Fatal("missing CSRF accepted", w.Code)
	}
	if w := call(s, "GET", path, "", admin, csrf); w.Code != 503 {
		t.Fatal("catalog requires verified ReDawnUI", w.Code)
	}
	const schema = `{"menu":{"Tools":{"tasks":["Main","Alas"]},"Events":{"tasks":["Main","FutureTask"]}},
		"args":{"Zed":{},"Another":{},"Main":{"private":"not-public"}},
		"translations":{"Menu":{"Events":{"name":"活动"}},"Task":{"FutureTask":{"name":"新任务","help":"not-public"}}}}`
	var catalog atomic.Value
	if groups, _ := redawnCatalog(jsontext.Value(schema)); len(groups) != 3 {
		t.Fatal("invalid schema projection", groups)
	}
	catalog.Store(schema)
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			fmt.Fprint(w, `{"ok":true,"ui":"ReDawnUI"}`)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		wsjson.Write(ctx, c, M{"v": 1, "type": "event", "topic": "session", "data": M{"authRequired": false}})
		var msg M
		if wsjson.Read(ctx, c, &msg) != nil || msg["method"] != "schema.get" || msg["params"].(M)["language"] != "zh-CN" {
			t.Error("expected Chinese task schema request")
			return
		}
		calls.Add(1)
		wsjson.Write(ctx, c, M{"v": 1, "type": "response", "id": msg["id"], "ok": true, "result": json.RawMessage(catalog.Load().(string))})
	}))
	defer up.Close()
	if err := db.Save(map[string]string{"alas_enabled": "true", "alas_mode": "redawn", "alas_redawn_ready": "true", "alas_redawn_url": up.URL}); err != nil {
		t.Fatal(err)
	}
	request := func(query, payload string, status int, revision string) []redawnTaskGroup {
		t.Helper()
		method := "GET"
		if payload != "" {
			method = "PUT"
		}
		before := calls.Load()
		w := call(s, method, path+query, payload, admin, csrf)
		if w.Code != status || strings.Contains(w.Body.String(), "not-public") {
			t.Fatalf("%s %s: unexpected status or schema leak: %d", method, query, w.Code)
		}
		if status != 200 {
			return nil
		}
		var out struct {
			Mode     string            `json:"mode"`
			Revision string            `json:"revision"`
			Groups   []redawnTaskGroup `json:"groups"`
		}
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Mode != "redawn" || out.Revision != revision || calls.Load() != before+1 {
			t.Fatal("incorrect snapshot", w.Body)
		}
		return out.Groups
	}
	for _, q := range []string{"?username=admin", "?username=unknown", "?username=&username=viewer"} {
		request(q, "", 400, "")
	}
	for _, raw := range []string{
		`{"revision":"0:0","rules":{}}`, `{"username":null,"revision":"0:0","rules":{}}`,
		`{"username":"","revision":"0:0","rules":{"Main":null}}`, `{"username":"","revision":"0:0","rules":null}`,
		`{"username":"","revision":"0:0","rules":{"Main":false,"Main":true}}`, `{"username":"","revision":"0:0","rules":{"Main.Key":true}}`,
	} {
		request("", raw, 400, "")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input reached the upstream")
	}
	groups := request("", "", 200, "0:0")
	if len(groups) != 3 || groups[0].ID != "Tools" || groups[1].Label != "活动" || len(groups[1].Items) != 1 || groups[1].Items[0].Label != "新任务" ||
		groups[2].ID != "_extra" || groups[2].Items[0].ID != "Another" || groups[2].Items[1].ID != "Zed" {
		t.Fatal("catalog order or labels", groups)
	}
	if !groups[0].Items[0].Enabled || groups[0].Items[0].Override != nil || groups[0].Items[1].Enabled || groups[1].Items[0].Enabled {
		t.Fatal("bad baseline", groups)
	}
	request("", `{"username":"","revision":"0:0","rules":{"Main":false,"Alas":true}}`, 200, "1:0")
	request("", `{"username":"viewer","revision":"0:0","rules":{}}`, 409, "")
	groups = request("", `{"username":"viewer","revision":"1:0","rules":{"Main":true,"Alas":false,"Zed":true}}`, 200, "1:1")
	main, alas := groups[0].Items[0], groups[0].Items[1]
	if !main.DefaultVisible || main.GlobalVisible || !main.Enabled || main.Override == nil || !*main.Override ||
		alas.DefaultVisible || !alas.GlobalVisible || alas.Enabled || alas.Override == nil || *alas.Override {
		t.Fatal("bad scope precedence", groups)
	}
	if s.redawnRulesCurrent("viewer", "1:0") || !s.redawnRulesCurrent("viewer", "1:1") || !s.redawnRulesCurrent("", "1:0") {
		t.Fatal("stale or unrelated socket revision")
	}
	catalog.Store(strings.Replace(schema, `"Zed":{},`, "", 1))
	request("", `{"username":"viewer","revision":"1:1","rules":{"Zed":false}}`, 400, "")
	groups = request("", `{"username":"viewer","revision":"1:1","rules":{}}`, 200, "1:2")
	if groups[0].Items[0].Enabled || groups[0].Items[0].Override != nil || !groups[0].Items[1].Enabled {
		t.Fatal("failed to restore inheritance", groups)
	}
	rules, err := s.loadRedawnRules("viewer")
	if err != nil || !rules.Visible("Zed") || rules.Visible("zed") || !slices.Contains(rules.VisibleKeys(), "Alas") || !slices.Contains(rules.HiddenKeys(), "Main") {
		t.Fatal("lost history, case sensitivity or log keys", err)
	}
	request("", `{"username":"","revision":"1:0","rules":{}}`, 200, "2:0")
	if s.redawnRulesCurrent("viewer", "1:2") {
		t.Fatal("global edit did not invalidate viewer socket")
	}
	catalog.Store(`{"menu":{},"args":{}}`)
	request("", `{"username":"viewer","revision":"2:2","rules":{}}`, 502, "")
	if !s.redawnRulesCurrent("viewer", "2:2") {
		t.Fatal("invalid catalog changed settings")
	}
	if err := db.Save(map[string]string{redawnRulesPrefix: `{"version":true,"revision":2,"rules":{}}`}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.loadRedawnRules("viewer"); err == nil || s.redawnRulesCurrent("viewer", "2:2") {
		t.Fatal("invalid settings accepted")
	}
}
