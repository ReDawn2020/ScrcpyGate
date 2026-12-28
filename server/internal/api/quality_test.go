package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestQualityAndWorkbench rejects custom tuning and repairs a disabled saved preset.
func TestQualityAndWorkbench(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	sid, csrf := addViewer(t, s)
	const prefs = "/api/video/preferences"
	for _, p := range []string{`{"profile":"emergency"}`, `{"profile":"sharp","max_size":900}`, `{"profile":"custom"}`} {
		if w := call(s, "PUT", prefs, p, sid, csrf); w.Code != 400 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if w := call(s, "PUT", prefs, `{"profile":"sharp"}`, sid, csrf); w.Code != 200 || !strings.Contains(w.Body.String(), `"max_size":1920`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(s, "PUT", "/api/admin/video", `{"enabled_presets":["smooth","balanced"],"default_preset_id":"smooth","max_size_limit":1280}`, admin, key); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := call(s, "GET", prefs, "", sid, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"effective_preset_id":"smooth"`) || !strings.Contains(w.Body.String(), "saved_preference_unavailable") {
		t.Fatal(w.Code, w.Body)
	}
	if err := db.Save(map[string]string{redawnSecretKey: "v1:sample-private", "push_onepush_config": "p1:sample-private"}); err != nil {
		t.Fatal(err)
	}
	w := call(s, "GET", "/api/admin/video", "", admin, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	for _, key := range []string{"device_public_salt", "sample-private", redawnSecretKey, `"alas_token"`, `"geo_mode"`, `"settings"`} {
		if strings.Contains(w.Body.String(), key) {
			t.Fatalf("unrelated setting %q in admin quality response", key)
		}
	}
	if e := db.Save(map[string]string{"workbench_alas_visible": "false"}); e != nil {
		t.Fatal(e)
	}
	w = call(s, "GET", "/api/workbench/snapshot", "", sid, "")
	var data M
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data["workbench_alas_visible"] != false || data["workbench_features"] == nil || data["quality"] == nil || data["devices"] == nil {
		t.Fatal(w.Code, w.Body)
	}
}

func TestQualityTimers(t *testing.T) {
	s, db := fixture(t)
	sid, key := adminSession(t, s)
	const video = "/api/admin/video"
	retired := []string{"auto_stop_minutes", "auto_stop_time", "disconnect_seconds", "unwatched_seconds"}
	for _, name := range retired {
		if w := call(s, "PUT", video, `{"`+name+`":30}`, sid, key); w.Code != 400 {
			t.Fatalf("retired timer %q accepted: %d", name, w.Code)
		}
	}
	request := func(method, path, body string) M {
		t.Helper()
		w := call(s, method, path, body, sid, key)
		var data M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(path, w.Code, w.Body)
		}
		return data
	}
	// An admin's personal workbench preset is independent of the system default.
	const prefs = "/api/video/preferences"
	request("PUT", prefs, `{"profile":"balanced"}`)
	admin := request("PUT", video, `{"default_preset_id":"smooth","max_session_minutes":90,"control_idle_minutes":7,"viewer_focus_enabled":false,"viewer_warning_seconds":0}`)
	personal := request("GET", prefs, "")
	if admin["selected_preset_id"] != "smooth" || personal["selected_preset_id"] != "balanced" || personal["default_preset_id"] != "smooth" || personal["stored_profiles"] != nil {
		t.Fatal("admin defaults and workbench preferences were mixed")
	}
	for _, data := range []M{admin, personal} {
		if data["settings"] != nil || data["preset_catalog"] == nil || data["max_session_minutes"] != float64(90) || data["control_idle_minutes"] != float64(7) || data["viewer_focus_enabled"] != false || data["viewer_warning_seconds"] != float64(0) {
			t.Fatal("missing or incorrect viewer policy in quality response")
		}
	}
	// Legacy imports must still work when every other field uses direct numeric validation.
	request("POST", "/api/admin/settings/import", `{"settings":{},"video":{"auto_stop_minutes":42,"auto_stop_time":42,"disconnect_seconds":42,"unwatched_seconds":42,"max_session_minutes":120}}`)
	exported := request("GET", "/api/admin/settings/export", "")["video"].(M)
	if fmt.Sprint(exported["max_session_minutes"]) != "120" || exported["control_idle_minutes"] != float64(7) {
		t.Fatal("active timers did not survive import/export")
	}
	for _, name := range retired {
		if admin[name] != nil || personal[name] != nil || exported[name] != nil || db.Setting(name, "") == "42" {
			t.Fatalf("retired timer %q restored or exposed", name)
		}
	}
}

// TestQualityPresetSave exercises the selected preset and its duplicated top-level UI fields.
func TestQualityPresetSave(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	viewer, csrf := addViewer(t, s)
	const path = "/api/admin/video"
	maxRate := int(catalog.Video["limits"].(M)["video_bit_rate"].([]any)[1].(float64))
	if maxRate != 100_000_000 {
		t.Fatal("expected a 100 Mbps preset ceiling, got", maxRate)
	}
	fields := fmt.Sprintf(`"video_bit_rate":%d,"max_size":1600,"max_fps":60`, maxRate)
	body := `{"profile":"balanced","default_preset":"balanced","scrcpy_stream_mode":"raw",` + fields + `,"presets":{"balanced":{` + fields + `}}}`
	if w := call(s, "PUT", path, body, viewer, csrf); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	read := func(method, body string) profile {
		t.Helper()
		w := call(s, method, path, body, admin, key)
		var data struct {
			Stored map[string]profile `json:"stored_profiles"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return data.Stored["balanced"]
	}
	original := read("GET", "")
	want := profile{Bitrate: maxRate, Size: 1600, FPS: 60}
	if read("PUT", body) != want || read("GET", "") != want || db.Setting("video_preset_balanced_video_bit_rate", "") != strconv.Itoa(maxRate) {
		t.Fatal("preset did not survive save and reload")
	}
	if w := call(s, "PUT", "/api/video/preferences", `{"profile":"balanced",`+fields+`}`, viewer, csrf); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	for _, invalid := range []string{
		`null`, `[]`, `{}`, `{"unknown":{"max_fps":30}}`, `{"balanced":{"label":"new"}}`,
		`{"balanced":{"max_fps":60.5}}`, `{"balanced":{"max_size":42}}`, `{"balanced":{"video_bit_rate":1234567.5}}`,
		fmt.Sprintf(`{"balanced":{"video_bit_rate":%d}}`, maxRate+1),
	} {
		if w := call(s, "PUT", path, `{"profile":"smooth","presets":`+invalid+`}`, admin, key); w.Code != 400 {
			t.Fatal(invalid, w.Code, w.Body)
		}
	}
	if read("GET", "") != want || db.Setting("video_default_preset", "") != "balanced" {
		t.Fatal("invalid preset caused a partial update")
	}
	want.FPS = 45
	if got := read("PUT", `{"max_size_limit":1280,"presets":{"balanced":{"max_size":1280,"max_fps":45}}}`); got != want {
		t.Fatal("size cap overwrote stored resolution", got)
	}
	if got := read("PUT", `{"profile":"balanced","default_preset":"smooth","max_size_limit":1920,"presets":{"balanced":{"max_size":1280}}}`); got != want || db.Setting("video_default_preset", "") != "smooth" {
		t.Fatal("failed to restore unclamped resolution or honor explicit default", got)
	}
	if w := call(s, "POST", path+"/presets/balanced/reset", "{}", admin, key); w.Code != 200 || read("GET", "") != original {
		t.Fatal(w.Code, w.Body)
	}
}

// TestQualityNumericBitrate covers direct bps in the custom editor and legacy imports.
func TestQualityNumericBitrate(t *testing.T) {
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	maxRate := int(catalog.Video["limits"].(M)["video_bit_rate"].([]any)[1].(float64))
	const path = "/api/admin/video"
	request := func(method, url, body string, status int) {
		t.Helper()
		if w := call(s, method, url, body, admin, key); w.Code != status {
			t.Fatal(url, w.Code, w.Body)
		}
	}
	const custom = `{"name":"desk","width":1600,"height":900,"fps":60,"video_bit_rate":%d}`
	request("POST", path+"/presets", fmt.Sprintf(custom, maxRate+1), 400)
	request("POST", path+"/presets", `{"name":"desk","width":1600,"height":900,"fps":60,"bitrate":100.1}`, 400)
	request("POST", path+"/presets", fmt.Sprintf(custom, maxRate), 200)
	request("PUT", path+"/presets/desk", fmt.Sprintf(custom, maxRate-1), 200)
	request("PUT", path, fmt.Sprintf(`{"profile":"desk","max_size_limit":1280,"presets":{"desk":{"max_size":1280,"max_fps":60,"video_bit_rate":%d}}}`, maxRate-1), 200)
	request("PUT", path, `{"profile":"desk","presets":{"desk":{"max_fps":45}}}`, 400)
	if q, err := s.loadQuality(""); err != nil || q.def != "desk" || q.profiles["desk"].Size != 1600 || q.defaults.Size != 1280 || q.defaults.Bitrate != maxRate-1 {
		t.Fatal("custom preset did not round-trip", err, q.defaults)
	}
	const importPath = "/api/admin/settings/import"
	request("POST", importPath, fmt.Sprintf(`{"settings":{},"video":{"video_bit_rate":%d}}`, maxRate), 200)
	request("POST", importPath, fmt.Sprintf(`{"settings":{},"video":{"video_bit_rate":%d}}`, maxRate+1), 400)
	request("POST", importPath, `{"settings":{},"video":{"video_bit_rate":1234567.5}}`, 400)
	if got := db.Setting("video_bit_rate", ""); got != strconv.Itoa(maxRate) {
		t.Fatal("imported bitrate", got)
	}
}

// TestWorkbenchSettings isolates per-role changes and rejects unrecognized menu items.
func TestWorkbenchSettings(t *testing.T) {
	s, _ := fixture(t)
	admin, key := adminSession(t, s)
	sid, _ := addViewer(t, s)
	const path = "/api/admin/workbench"
	if w := call(s, "PUT", path, `{"layout":{"user":{"level1":["unknown"],"level2":[]}}}`, admin, key); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := call(s, "PUT", path, `{"features":{"user":{"status":false}},"layout":{"user":{"level1":["watch"],"level2":["keyboard"]}}}`, admin, key); w.Code != 200 {
		t.Fatal(w.Code)
	}
	check := func(user string, enabled bool) {
		t.Helper()
		w := call(s, "GET", "/api/workbench/snapshot", "", user, "")
		var data M
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code, w.Body)
		}
		flags := data["workbench_features"].(M)
		layout := data["workbench_layout"].(M)
		primary := layout["level1"].([]any)
		if flags["status"] != enabled || flags["nav"] != enabled || slices.Contains(primary, "nav") != enabled ||
			!slices.Contains(primary, "@alas") || !slices.Contains(primary, "rotate") || slices.Contains(layout["level2"].([]any), "nav") {
			t.Fatal("unexpected navigation", flags["nav"], layout)
		}
	}
	check(sid, false)
	check(admin, true)
	// A saved secondary group migrates once without reverting the other role's layout.
	if w := call(s, "PUT", path, `{"layout":{"admin":{"level1":["watch"],"level2":["nav","nav"]}}}`, admin, key); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	check(admin, true)
	check(sid, false)
	if w := call(s, "POST", path+"/reset", "{}", admin, key); w.Code != 200 {
		t.Fatal(w.Code)
	}
	check(sid, true)
}
