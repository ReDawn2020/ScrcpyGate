package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSiteSettings round-trips the public export while rejecting credential injection and self lockout.
func TestSiteSettings(t *testing.T) {
	s, db := fixture(t)
	sid, k := adminSession(t, s)
	request := func(method, path string, v M, status int) M {
		t.Helper()
		raw, _ := json.Marshal(v)
		w := call(s, method, "/api/admin/"+path, string(raw), sid, k)
		var out M
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &out) != nil || strings.Contains(w.Body.String(), "private-value") {
			t.Fatal(path, w.Code, w.Body)
		}
		return out
	}
	if got := request("GET", "settings", nil, 200)["settings"].(M)["accessLogEnabled"]; got != false {
		t.Fatalf("access detail default = %v, want false", got)
	}
	request("PUT", "settings", M{"geoAllowCidrs": "0.0.0.0/0"}, 400)
	request("PUT", "settings", M{"geoMode": "enforce"}, 409)
	request("PUT", "settings", M{"themeMode": "dark", "systemName": "Preview", "geoMode": "observe", "geoAllowedCountries": "us,cn,US", "geoAllowCidrs": "10.0.1.1/8"}, 200)
	if v := request("GET", "geo/simulate?ip=auto", nil, 200); v["self"] != true || v["mode"] != "observe" || v["would"] != "allow" {
		t.Fatal(v)
	}
	if v := request("POST", "geo/preview", M{"geoMode": "enforce"}, 200)["simulation"].(M); v["database_available"] != false {
		t.Fatal(v)
	}
	request("GET", "geo/status", nil, 200)
	out := request("GET", "settings/export", nil, 200)
	if out["settings"].(M)["geoAllowedCountries"] != "US,CN" || out["alas"].(M)["mode"] != "redawn" {
		t.Fatal(out)
	}
	request("POST", "settings/reset", M{}, 200)
	connection := out["alas"].(M)
	if _, present := connection["gyre_url"]; present {
		t.Fatal("exported retired address")
	}
	connection["gyre_url"] = "http://retired:9999" // Included even in older native exports.
	connection["mode"] = "legacy"
	request("POST", "settings/import", out, 400)
	connection["mode"] = "redawn"
	for _, field := range []string{"token", "webui_password", redawnSecretKey} {
		connection[field] = "private-value"
		request("POST", "settings/import", out, 400)
		delete(connection, field)
	}
	if db.Setting("ui_system_name", "") == "Preview" {
		t.Fatal("partial import")
	}
	request("POST", "settings/import", out, 200)
	if db.Setting("ui_system_name", "") != "Preview" || db.Setting("alas_base_url", "") != "" || db.Setting("alas_redawn_url", "") != "" {
		t.Fatal("round trip")
	}
	request("POST", "settings/maintenance", M{"action": "clean-sessions"}, 200)
	request("POST", "settings/restart", M{}, 400)
}
