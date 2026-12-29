package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestBandwidthRoundTrip preserves the effective mode, including an explicit empty preset.
func TestBandwidthRoundTrip(t *testing.T) {
	s, db := fixture(t)
	sid, csrf := adminSession(t, s)
	check := func(tier string) {
		t.Helper()
		q, err := s.loadQuality("")
		if err != nil || q.tier != tier || q.defaults.Auto != (tier == "auto") {
			t.Fatalf("tier %q auto %v, want %q: %v", q.tier, q.defaults.Auto, tier, err)
		}
	}
	check("auto")
	if err := db.Save(map[string]string{"video_bandwidth_preset": "", "video_bandwidth_profile": "h264:2mbps"}); err != nil {
		t.Fatal(err)
	}
	check("2mbps")
	w := call(s, "GET", "/api/admin/settings/export", "", sid, "")
	var result struct{ Video M }
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Video["video_bandwidth_preset"] != "2mbps" {
		t.Fatal("export lost effective preset")
	}
	for _, tc := range []struct{ payload, want string }{
		{`{}`, "2mbps"}, {`{"video_bandwidth_preset":"auto"}`, "auto"}, {`{"video_bandwidth_preset":""}`, ""},
	} {
		w = call(s, "POST", "/api/admin/settings/import", `{"settings":{},"video":`+tc.payload+`}`, sid, csrf)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		check(tc.want)
	}
}

// TestSiteSettings round-trips supported settings and rejects credential injection.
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
	request("PUT", "settings", M{"expiryReminderDays": 9, "themeMode": "dark", "systemName": "Preview", "language": "en-US", "geoMode": "enforce", "geoAllowedCountries": "CN"}, 200)
	if got := request("GET", "settings", nil, 200)["settings"].(M); got["geoMode"] != nil || got["themeMode"] != nil || got["systemName"] != nil || got["language"] != nil || got["expiryReminderDays"] != float64(9) {
		t.Fatal(got)
	}
	if db.Setting("geo_mode", "") != "" || db.Setting("ui_system_name", "") == "Preview" {
		t.Fatal("retired settings persisted")
	}
	out := request("GET", "settings/export", nil, 200)
	if out["settings"].(M)["geoAllowedCountries"] != nil || out["alas"].(M)["mode"] != "redawn" {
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
	if db.Setting("expiry_reminder_days", "") == "9" {
		t.Fatal("partial import")
	}
	request("POST", "settings/import", out, 200)
	if db.Setting("expiry_reminder_days", "") != "9" || db.Setting("alas_base_url", "") != "" || db.Setting("alas_redawn_url", "") != "" {
		t.Fatal("round trip")
	}
	request("POST", "settings/maintenance", M{"action": "clean-sessions"}, 200)
	request("POST", "settings/restart", M{}, 400)
}
