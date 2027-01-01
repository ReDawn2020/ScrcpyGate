package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/web"
	"github.com/coder/websocket"
)

const webSettingPath = "/api/admin/settings/web"

func TestWebDistributionAccess(t *testing.T) {
	s, _ := fixture(t)
	admin, csrf := adminSession(t, s)
	viewer, vcsrf := addViewer(t, s)
	check := func(enabled bool) {
		t.Helper()
		w := call(s, "GET", "/api/admin/settings", "", admin, "")
		var m M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &m) != nil || m["webEnabled"] != enabled {
			t.Fatalf("settings status %d webEnabled=%v, want %v", w.Code, m["webEnabled"], enabled)
		}
	}
	check(true)
	const off = `{"enabled":false}`
	for _, tc := range []struct {
		sid, key, body string
		want           int
	}{
		{"", "", "{}", 401}, {viewer, vcsrf, off, 403}, {admin, "", off, 400},
		{admin, csrf, "{}", 400}, {admin, csrf, `{"enabled":null}`, 400},
		{admin, csrf, `{"enabled":"false"}`, 400}, {admin, csrf, `{"enabled":false,"extra":1}`, 400},
	} {
		if w := call(s, "PUT", webSettingPath, tc.body, tc.sid, tc.key); w.Code != tc.want {
			t.Fatalf("invalid update: got %d want %d", w.Code, tc.want)
		}
		check(true)
	}
	if w := call(s, "PUT", webSettingPath, off, admin, csrf); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal(w.Code, w.Body)
	}
	check(false)
	if w := call(s, "PUT", webSettingPath, `{"enabled":true}`, viewer, vcsrf); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, op := range []struct{ method, path, body string }{
		{"PUT", "", "{\"accessLogEnabled\":true,\"webEnabled\":true}"},
		{"POST", "/import", `{"settings":{"webEnabled":true}}`},
		{"POST", "/reset", "{}"},
	} {
		if w := call(s, op.method, "/api/admin/settings"+op.path, op.body, admin, csrf); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		check(false)
	}
	// A fresh server connected to the same database has no process-local defaults to rely on.
	again, e := New(s.db, s.cfg, s.events, s.root)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	if w := call(again, "GET", "/login", "", "", ""); w.Code != 404 {
		t.Fatal("disabled state lost on restart", w.Code)
	}
	if w := call(again, "PUT", webSettingPath, `{"enabled":true}`, admin, csrf); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(again, "GET", "/login", "", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "ScrcpyGateConfig") {
		t.Fatal("login did not return", w.Code)
	}
}

func TestWebDistributionDataOnly(t *testing.T) {
	s, viewer, id := nativeFixture(t)
	admin, csrf := adminSession(t, s)
	serveNativePanel(t, s)
	const proxy = "/alas/embed/proxy/"
	query := "?config=Demo&device_id=" + id
	if w := call(s, "PUT", webSettingPath, `{"enabled":false}`, admin, csrf); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	pages := append([]string{"/favicon.ico", "/static/assets/alas-shell.css", "/auth/oidc/callback", "/alas/embed", "/alas/embed/" + query,
		"/alas/embed/?standalone=1", "/alas/embed/proxy", proxy + query, proxy + "index.html" + query, proxy + "assets/app.js" + query, proxy + "api/v1/ws" + query}, web.Routes...)
	for _, p := range pages {
		for _, method := range []string{"GET", "HEAD"} {
			w := call(s, method, p, "", admin, "")
			if w.Code != 404 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Header().Get("Content-Type"), "html") {
				t.Fatalf("%s %s: status %d type %s", method, p, w.Code, w.Header().Get("Content-Type"))
			}
		}
	}
	for path, status := range map[string]int{"/healthz": 200, "/alas/access-status": 200, "/api/access-status?client=1": 200, "/api/auth/challenge?status=1": 200,
		"/api/me": 200, "/api/workbench/snapshot": 200, "/api/admin/settings": 200, "/ws/events": 401, "/ws/devices/" + id + "/video": 401, "/ws/devices/" + id + "/control": 401} {
		sid := admin
		if status == 401 {
			sid = ""
		}
		if w := call(s, "GET", path, "", sid, ""); w.Code != status {
			t.Fatalf("%s %d, want %d", path, w.Code, status)
		}
	}
	grant := func(sid string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://localhost"+proxy+query, nil)
		r.Header.Set("Accept", "application/json")
		r.AddCookie(&http.Cookie{Name: "wsid", Value: sid})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := grant(""); w.Code != 401 {
		t.Fatal("anonymous grant", w.Code)
	}
	var m M
	if w := grant(viewer); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &m) != nil || m["admin"] != false || m["config"] != "Demo" {
		t.Fatal("grant", w.Code, w.Body)
	}
	ts := httptest.NewServer(s)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+proxy+"api/v1/ws"+query, &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {"wsid=" + viewer}, "Origin": {ts.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if _, b, err := c.Read(ctx); err != nil || !strings.Contains(string(b), `"authRequired":false`) {
		t.Fatal("panel data", err)
	}
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"request","id":"list","method":"instances.list"}`)); err != nil {
		t.Fatal(err)
	}
	if _, b, err := c.Read(ctx); err != nil || !strings.Contains(string(b), `"name":"Demo"`) || strings.Contains(string(b), "Other") {
		t.Fatal("ALAS scope", err)
	}
	if w := call(s, "PUT", webSettingPath, `{"enabled":true}`, admin, csrf); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/site", "/favicon.ico", "/static/assets/alas-shell.css", "/alas/embed/" + query, proxy + query} {
		if w := call(s, "GET", path, "", admin, ""); w.Code != 200 {
			t.Fatal("web restore", path, w.Code)
		}
	}
}
