package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// nativeFixture creates the viewer and device grant shared by the panel and gallery tests.
func nativeFixture(t *testing.T) (*Server, string, string) {
	t.Helper()
	s, db := fixture(t)
	sid, _ := addViewer(t, s)
	if _, e := db.Exec("INSERT INTO devices(id,name,address,created_at) VALUES ('tablet','test','emulator-5554','today')"); e != nil {
		t.Fatal(e)
	}
	id := "tablet"
	if status, detail := s.saveGrant(grant{User: "viewer", Name: "Demo", Device: &id, View: true}); status != 200 {
		t.Fatal(status, detail)
	}
	return s, sid, db.PublicID(id)
}

func configurePanel(t *testing.T, s *Server, base string) {
	t.Helper()
	if err := s.db.Save(map[string]string{"alas_enabled": "true", "alas_mode": "redawn", "alas_redawn_url": base, "alas_redawn_ready": "true"}); err != nil {
		t.Fatal(err)
	}
}

// Serve a local ReDawnUI distribution and a native loopback RPC session.
func serveNativePanel(t *testing.T, s *Server) {
	t.Helper()
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.Method != "GET" && r.Method != "HEAD" {
			t.Error("unexpected upstream request", r.Method, r.URL)
		}
		for _, h := range []string{"Cookie", "Authorization", "X-CSRF-Token"} {
			if r.Header.Get(h) != "" {
				t.Error("credential forwarded", h)
			}
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Set-Cookie", "foreign=value")
			fmt.Fprint(w, `<html><head><script type="module" src="./assets/main.js"></script></head></html>`)
		case "/assets/main.js":
			w.Header().Set("Content-Type", "text/javascript")
			fmt.Fprint(w, `export default 1`)
		case "/healthz":
			fmt.Fprint(w, `{"ok":true,"ui":"ReDawnUI"}`)
		case "/api/v1/ws":
			c, e := websocket.Accept(w, r, nil)
			if e != nil {
				t.Error(e)
				return
			}
			defer c.CloseNow()
			ctx := r.Context()
			wsjson.Write(ctx, c, M{"v": 1, "type": "event", "topic": "session", "data": M{"authRequired": false, "internal": "private"}})
			var msg M
			if wsjson.Read(ctx, c, &msg) != nil || msg["method"] != "instances.list" || msg["id"] != "list" {
				t.Error("expected authorized instance list request", msg)
				return
			}
			wsjson.Write(ctx, c, M{"v": 1, "type": "response", "id": msg["id"], "ok": true, "result": []M{{"name": "Demo", "serial": "private"}, {"name": "Other"}}})
			c.Read(ctx)
		default:
			t.Error("unexpected request", r.URL.Path)
		}
	}))
	t.Cleanup(native.Close)
	configurePanel(t, s, native.URL)
}

// Apart from gallery uploads, only the authorized socket can carry commands.
func TestNativeMethods(t *testing.T) {
	s, sid, pub := nativeFixture(t)
	serveNativePanel(t, s)
	admin, key := adminSession(t, s)
	const proxy = "/alas/embed/proxy/"
	target := proxy + "?device_id=" + pub + "&config=Demo"
	if w := call(s, "HEAD", target, "", sid, ""); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("head", w.Code)
	}
	if w := call(s, "GET", proxy, "", admin, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"admin":true,"config":""`) {
		t.Fatal("administrator landing page", w.Code)
	}
	for _, path := range []string{target, proxy + "assets/main.js", proxy + "api/v1/ws"} {
		for _, method := range []string{"OPTIONS", "PUT", "PATCH", "POST", "DELETE"} {
			if w := call(s, method, path, `{}`, admin, key); w.Code != 405 {
				t.Fatal("unexpected proxy method", method, path, w.Code)
			}
		}
	}
	if err := s.db.Save(map[string]string{"alas_redawn_ready": "false"}); err != nil {
		t.Fatal(err)
	}
	if w := call(s, "GET", target, "", sid, ""); w.Code != 503 {
		t.Fatal("unverified upstream", w.Code)
	}
}

// TestNativeProxy confirms HTTP containment and duplex WS forwarding with live permission checks.
func TestNativeProxy(t *testing.T) {
	s, sid, pub := nativeFixture(t)
	serveNativePanel(t, s)
	q := "?device_id=" + pub + "&config=Demo"
	const proxy = "/alas/embed/proxy/"
	if w := call(s, "GET", "/alas/embed/"+q, "", sid, ""); w.Code != 200 || !strings.Contains(w.Body.String(), proxy) {
		t.Fatal("panel shell", w.Code)
	}
	if w := call(s, "GET", proxy+q, "", sid, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"visible_tasks":`) || w.Header().Get("Set-Cookie") != "" {
		t.Fatal("projected native document", w.Code, w.Header())
	}
	for _, path := range []string{proxy + "api/v1/config" + q, proxy + "api/v1/ws" + q, proxy + "js/main.js" + q, proxy + "%2e%2e/api/" + q, proxy + q + "&name=Other", proxy + "?config=Demo", proxy + q + "&config=Other"} {
		if w := call(s, "GET", path, "", sid, ""); w.Code != 403 && w.Code != 400 {
			t.Fatal("allowed", path, w.Code)
		}
	}
	server := httptest.NewServer(s)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	c, _, e := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+proxy+"api/v1/ws"+q, &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {"wsid=" + sid}, "Origin": {server.URL}}})
	if e != nil {
		t.Fatal(e)
	}
	defer c.CloseNow()
	if _, b, e := c.Read(ctx); e != nil || !strings.Contains(string(b), `"authRequired":false`) || strings.Contains(string(b), "private") {
		t.Fatal(e, string(b))
	}
	wsjson.Write(ctx, c, M{"v": 1, "type": "request", "id": "run", "method": "scheduler.start", "params": M{"instance": "Demo"}})
	if _, b, e := c.Read(ctx); e != nil || !strings.Contains(string(b), "FORBIDDEN") {
		t.Fatal("view-only command not rejected locally", e, string(b))
	}
	wsjson.Write(ctx, c, M{"v": 1, "type": "request", "id": "list", "method": "instances.list"})
	if _, b, e := c.Read(ctx); e != nil || !strings.Contains(string(b), `"name":"Demo"`) || strings.Contains(string(b), "Other") || strings.Contains(string(b), "private") {
		t.Fatal(e, string(b))
	}
	off := false
	if status, detail := s.saveGrant(grant{User: "viewer", Name: "Demo", Enabled: &off}); status != 200 {
		t.Fatal(status, detail)
	}
	if _, _, e := c.Read(ctx); websocket.CloseStatus(e) != 4403 {
		t.Fatal("not revoked", e)
	}
}

// TestNativeGateway verifies the single-use exchange, per-tab cookie and source-login revocation.
func TestNativeGateway(t *testing.T) {
	const origin = "https://panel.example"
	t.Setenv("ALAS_EMBED_ORIGIN", origin)
	s, sid, pub := nativeFixture(t)
	serveNativePanel(t, s)
	path := "/alas/embed/?config=Demo&device_id=" + pub
	w := call(s, "GET", path, "", sid, "")
	ticket := regexp.MustCompile(`https://panel.example/alas/gateway/?\?ticket=[A-Za-z0-9_-]+`).FindString(w.Body.String())
	if w.Code != 200 || ticket == "" {
		t.Fatal(w.Code, "missing handoff")
	}
	get := func(url string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", url, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		s.ServeHTTP(out, r)
		return out
	}
	w = get(ticket, nil)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 {
		t.Fatal(w.Code, w.Body)
	}
	dest := origin + w.Header().Get("Location")
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || strings.Contains(dest, "ticket=") || get(ticket, nil).Code != 401 || get(dest, nil).Code != 401 || get(dest, cookie).Code != 200 {
		t.Fatal("isolation or replay failed")
	}
	if get(strings.Replace(dest, "config=Demo", "config=Other", 1), cookie).Code != 403 {
		t.Fatal("tab changed its selection")
	}
	id := "tablet"
	if status, detail := s.saveGrant(grant{User: "viewer", Name: "Demo", Device: &id, View: true, Edit: true}); status != 200 {
		t.Fatal(status, detail)
	}
	if code := get(dest, cookie).Code; code != 401 {
		t.Fatal("stale permission", code)
	}
	w = call(s, "GET", path, "", sid, "")
	ticket = regexp.MustCompile(`https://panel.example/alas/gateway/?\?ticket=[A-Za-z0-9_-]+`).FindString(w.Body.String())
	w = get(ticket, nil)
	if w.Code != 303 {
		t.Fatal("new ticket", w.Code)
	}
	dest, cookie = origin+w.Header().Get("Location"), w.Result().Cookies()[0]
	if w = get(dest, cookie); w.Code != 200 || !strings.Contains(w.Body.String(), `"edit":true`) {
		t.Fatal("fresh editor grant", w.Code)
	}
	// Editing an instance does not confer access to the installation-wide gallery.
	upload := origin + "/alas/embed/proxy/" + galleryRoot + "?sg_ctx=" + strings.TrimPrefix(cookie.Name, "scrcpygate_alas_sid_")
	for _, from := range []string{"", "https://localhost", origin} {
		req := httptest.NewRequest("POST", upload, strings.NewReader("abc"))
		req.Header.Set("Origin", from)
		req.Header.Set("Authorization", "Bearer media-grant")
		req.AddCookie(cookie)
		out := httptest.NewRecorder()
		s.ServeHTTP(out, req)
		if out.Code != 403 {
			t.Fatal("gateway gallery upload", from, out.Code)
		}
	}
	if get("https://panel.example:443/api/me", &http.Cookie{Name: "wsid", Value: sid}).Code != 404 {
		t.Fatal("gateway default port changed scope")
	}
	if get(origin+"/api/me", &http.Cookie{Name: "wsid", Value: sid}).Code != 404 || call(s, "GET", "/alas/embed/proxy/?config=Demo&device_id="+pub, "", sid, "").Code != 404 {
		t.Fatal("origin crossover")
	}
	if _, e := s.db.Exec("DELETE FROM sessions WHERE username='viewer'"); e != nil {
		t.Fatal(e)
	}
	if get(dest, cookie).Code != 401 {
		t.Fatal("orphan panel")
	}
}
