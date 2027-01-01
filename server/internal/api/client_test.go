package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalClientStatus(t *testing.T) {
	t.Setenv("SG_RTC_LAN_IP", "192.168.25.73")
	s, viewer, _ := nativeFixture(t)
	admin, _ := adminSession(t, s)
	read := func(query, sid string) M {
		w := call(s, "GET", "/api/access-status"+query, "", sid, "")
		var m M
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &m) != nil || m["ok"] != true {
			t.Fatal(w.Code, w.Body.String())
		}
		return m
	}
	if len(read("", admin)) != 1 {
		t.Fatal("legacy response changed")
	}
	if m := read("?client=probe", ""); m["gate"] != float64(1) || len(m) != 2 {
		t.Fatal(m)
	}
	for _, sid := range []string{"", viewer, admin} {
		m := read("?client=1", sid)
		if m["site"] == nil || m["panel"] != true || m["csrf_token"] != nil || m["user"] != nil {
			t.Fatal(m)
		}
		if (m["lan_ip"] == "192.168.25.73") != (sid == admin) {
			t.Fatal(m)
		}
		if v := read("?client=route", sid); v["site"] != nil || v["lan_ip"] != m["lan_ip"] {
			t.Fatal(v)
		}
	}
	s.gateway.origin = "https://isolated.example"
	if v := read("?client=1", admin); v["panel"] != false {
		t.Fatal("isolation bypass", v)
	}
}

func TestLocalPanelGrant(t *testing.T) {
	s, sid, device := nativeFixture(t)
	// An unavailable UI upstream is intentional. The client owns all assets.
	configurePanel(t, s, "http://127.0.0.1:1")
	target := "/alas/embed/proxy/?config=Demo&device_id=" + device
	get := func(path, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.Header.Set("Accept", "application/json")
		r.AddCookie(&http.Cookie{Name: "wsid", Value: cookie})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := get(target, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := get(target+"&config=Other", sid); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := get(strings.Replace(target, "Demo", "Other", 1), sid); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := get(target, sid)
	var scope M
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &scope) != nil ||
		scope["config"] != "Demo" || scope["device_id"] != device || scope["admin"] != false || scope["run"] != false || scope["edit"] != false ||
		!strings.Contains(w.Body.String(), `"visible_tasks":`) || len(scope) != 7 {
		t.Fatal(w.Code, w.Body.String())
	}
	admin, _ := adminSession(t, s)
	if w := get("/alas/embed/proxy/", admin); w.Code != 200 || !strings.Contains(w.Body.String(), `"admin":true`) || strings.Contains(w.Body.String(), "visible_tasks") {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := s.db.Exec("UPDATE users SET enabled=0 WHERE username='viewer'"); err != nil {
		t.Fatal(err)
	}
	if w := get(target, sid); w.Code != 401 && w.Code != 403 {
		t.Fatal("disabled user retained access", w.Code)
	}
}
