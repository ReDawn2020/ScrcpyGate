package api

import (
	"github.com/go-chi/chi/v5"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRouteInventory compares exact method patterns, including mounts and WebSocket upgrades.
// A dynamic detail route must not hide a missing static endpoint in this report.
func TestRouteInventory(t *testing.T) {
	s, _ := fixture(t)
	actual := map[string]bool{}
	e := chi.Walk(s.Mux, func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.Contains(path, "/mirror/record/") {
			t.Errorf("retired mirror recording route still registered: %s %s", method, path)
		}
		actual[method+" "+path] = true
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{
		"/api/alas/config-fields", "/api/alas/config-fields/validate",
		"/api/admin/alas/features", "/api/admin/alas/visibility", "/api/admin/alas/runtime-package",
	} {
		for _, method := range []string{"GET", "PUT", "POST"} {
			if actual[method+" "+path] {
				t.Errorf("retired ALAS route still registered: %s %s", method, path)
			}
		}
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		if actual[method+" /alas/embed/proxy"] || actual[method+" /alas/embed/proxy/*"] {
			t.Errorf("generic panel route must not permit %s", method)
		}
	}
	read := func(name string) string {
		raw, e := os.ReadFile(filepath.Join("..", "..", "..", "tools", name))
		if e != nil {
			t.Fatal(e)
		}
		return strings.TrimSpace(strings.ReplaceAll(string(raw), "\r", ""))
	}
	var missing []string
	for _, line := range strings.Split(read("routes-v1.txt"), "\n") {
		methods, path, _ := strings.Cut(line, " ")
		path = strings.Replace(path, "{path:path}", "*", 1)
		if methods == "MOUNT" {
			methods = "GET"
			path += "/*"
		} else if methods == "WS" {
			methods = "GET"
		}
		for _, method := range strings.Split(methods, ",") {
			key := method + " " + path
			if !actual[key] {
				missing = append(missing, key)
			}
		}
	}
	t.Logf("Unported method patterns: %d\n%s", len(missing), strings.Join(missing, "\n"))
	if len(missing) != 0 {
		t.Fatal("Go route coverage changed")
	}
}

// TestDownloadGuard keeps the shared download size and CSRF limits covered on
// the remaining authenticated export endpoint.
func TestDownloadGuard(t *testing.T) {
	s, _ := fixture(t)
	sid, csrf := adminSession(t, s)
	const path = "/api/admin/logs/export-full"
	if got := call(s, "POST", path, "{}", sid, ""); got.Code != 400 {
		t.Fatal("missing CSRF accepted", got.Code)
	}
	if got := call(s, "POST", path, strings.Repeat(" ", 65537), sid, csrf); got.Code != 413 {
		t.Fatal("oversized download request accepted", got.Code)
	}
}
