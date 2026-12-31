package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestTouchWheel rejects background activities, unknown foregrounds and package-name prefixes.
func TestTouchWheel(t *testing.T) {
	for dump, want := range map[string]bool{"mFocusedApp=ActivityRecord{abc u0 com.YoStarJP.AzurLane/.Launcher}": true, "mCurrentFocus=null\nmFocusedApp= com.bilibili.azurlane/.Game": false, "mCurrentFocus= com.bilibili.azurlane.other/.Game": false} {
		if touchWheel(dump) != want {
			t.Fatal(dump)
		}
	}
}

// TestMirrorSockets connects real browser sockets to a loopback scrcpy pair and changes permissions in flight.
func TestMirrorSockets(t *testing.T) {
	t.Run("disabled", func(t *testing.T) { testMirrorSockets(t, false, "disabled") })
	t.Run("device opt-in without a global target", func(t *testing.T) { testMirrorSockets(t, true, "upstream_prepare") })
}

func testMirrorSockets(t *testing.T, enabled bool, fallback string) {
	t.Setenv("SCRCPY_CODEC_PROBE", "false")
	// Leave enough budget after the auto tier's reserve to exercise the full preset.
	t.Setenv("SCRCPYGATE_COMPOSE_AUTO_UPLINK_MBPS", "set:150")
	t.Setenv("SG_RTC_ENABLED", fmt.Sprint(enabled))
	t.Setenv("SG_RTC_TARGET", "")
	t.Setenv("SCRCPYGATE_WS_ONLY", "false")
	s, db := fixture(t)
	admin, key := adminSession(t, s)
	if w := call(s, "PUT", "/api/admin/video", `{"bandwidth_profile":"h264:auto","presets":{"balanced":{"video_bit_rate":100000000}}}`, admin, key); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	sid, csrf := addViewer(t, s)
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	s.devices.ADB.Dial = func(ctx context.Context, target, socket string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", l.Addr().String())
	}
	launch := make(chan string, 1)
	s.devices.ADB.Run = func(ctx context.Context, args ...string) (string, error) {
		cmd := strings.Join(args, " ")
		switch {
		case strings.Contains(cmd, " forward "):
			t.Error("unexpected ADB forward")
		case strings.Contains(cmd, "app_process"):
			select {
			case launch <- cmd:
			case <-ctx.Done():
			}
			<-ctx.Done()
		}
		return "device", nil
	}
	out := make(chan []byte, 16)
	go func() {
		v, e := l.Accept()
		if e != nil {
			return
		}
		defer v.Close()
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		v.Write([]byte{128, 0, 0, 0, 0, 0, 5, 0, 0, 0, 2, 208})
		v.Write([]byte{64, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 10, 0, 0, 1, 0x67, 0x11, 0, 0, 1, 0x68, 0x22})
		v.Write([]byte{32, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 5, 0, 0, 1, 0x65, 0x80})
		for {
			b := make([]byte, 1)
			if _, e = io.ReadFull(c, b); e != nil {
				return
			}
			if b[0] == 2 {
				b = append(b, make([]byte, 31)...)
				if _, e = io.ReadFull(c, b[1:]); e != nil {
					return
				}
			}
			out <- b
		}
	}()
	w := call(s, "PUT", "/api/admin/devices", `{"address":"test-USB"}`, admin, key)
	var result M
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal(w.Code, w.Body)
	}
	id := result["device_id"].(string)
	// The fake ADB has no RTC helper. An opted-in capture must report its
	// prepare failure unless the deployment switch explicitly disables RTC.
	if e := db.Save(map[string]string{"runtime_options_v1:" + id: `{"webrtc":true}`}); e != nil {
		t.Fatal(e)
	}
	pub := db.PublicID(id)
	prefix := "/api/devices/" + pub
	grant := func(view, control bool) {
		t.Helper()
		body := fmt.Sprintf(`{"device_id":%q,"username":"viewer","can_view":%t,"can_control":%t}`, pub, view, control)
		if w := call(s, "PUT", "/api/admin/permissions", body, admin, key); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	start := prefix + "/mirror/start"
	if w = call(s, "POST", start, "{}", sid, csrf); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	grant(true, false)
	w = call(s, "POST", start+"?compact=1", `{"profile":"balanced"}`, sid, csrf)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["ok"] != true || strings.Contains(w.Body.String(), "test-USB") {
		t.Fatal(w.Code, w.Body)
	}
	select {
	case cmd := <-launch:
		if !strings.Contains(cmd, " video_bit_rate=100000000 ") {
			t.Fatal("unexpected capture bitrate", cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("missing capture command")
	}
	token := result["viewer_token"].(string)
	server := httptest.NewServer(s)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	receive := func(c *websocket.Conn, kind string) M {
		t.Helper()
		var m M
		if err := wsjson.Read(ctx, c, &m); err != nil || m["type"] != kind {
			t.Fatal(kind, err, m)
		}
		return m
	}
	connect := func(suffix, cookie string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws/devices/"+pub+suffix, &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {"wsid=" + cookie}, "Origin": {server.URL}}})
	}
	dial := func(suffix, cookie string) (*websocket.Conn, M) {
		t.Helper()
		c, _, e := connect(suffix, cookie)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.CloseNow() })
		hello := receive(c, "hello")
		if hello["device_id"] != pub {
			t.Fatal(hello)
		}
		return c, hello
	}
	events, _, e := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws/events", &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {"wsid=" + admin}, "Origin": {server.URL}}})
	if e != nil {
		t.Fatal(e)
	}
	defer events.CloseNow()
	receive(events, "hello")
	// Only actual video connections count. Control changes share the event socket.
	checkViewers := func(want int) {
		t.Helper()
		for {
			var m M
			if err := wsjson.Read(ctx, events, &m); err != nil {
				t.Fatal(err)
			}
			if m["type"] != "viewer_count" {
				continue
			}
			if len(m) != 3 || m["device_id"] != pub || m["viewer_count"] != float64(want) {
				t.Fatal("unexpected viewer count or private fields", m)
			}
			return
		}
	}
	video, hello := dial("/video?rtc=1&viewer_token="+token, sid)
	checkViewers(1)
	if hello["video_transport"] != "raw-v2" || hello["rtc"] == true || hello["video_upstream"] != "adb-direct" || hello["rtc_fallback_reason"] != fallback {
		t.Fatal(hello)
	}
	typ, wire, e := video.Read(ctx)
	if e != nil || typ != websocket.MessageBinary || !strings.HasPrefix(string(wire), "SGV2") {
		t.Fatal(typ, e, wire)
	}
	// A view-only user and an administrator's grid tile share the same capture.
	if c, resp, err := connect("/control", sid); err == nil {
		c.CloseNow()
		t.Fatal("view-only user opened a control socket")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected control rejection before upgrade: %v", err)
	}
	joinGrid := func() (*websocket.Conn, M) {
		t.Helper()
		var gridStart M
		w := call(s, "POST", start+"?compact=1", `{"profile":"balanced"}`, admin, key)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &gridStart) != nil || gridStart["ok"] != true {
			t.Fatal(w.Code, w.Body)
		}
		grid, tile := dial("/video?view=grid&viewer_token="+gridStart["viewer_token"].(string), admin)
		if kind, frame, err := grid.Read(ctx); err != nil || kind != websocket.MessageBinary || !bytes.Equal(frame, wire) {
			t.Fatalf("grid did not receive the shared keyframe: %v", err)
		}
		return grid, tile
	}
	grid, tile := joinGrid()
	checkViewers(2)
	if tile["session"].(M)["viewer_count"] != float64(2) || tile["client_id"] == hello["client_id"] {
		t.Fatal("viewers did not get separate subscriptions")
	}
	stop := prefix + "/mirror/stop"
	if w = call(s, "POST", stop, "{}", sid, csrf); w.Code != http.StatusForbidden {
		t.Fatal("view permission allowed a device-wide stop", w.Code)
	}
	if w = call(s, "POST", prefix+"/mirror/idle-stop", "{}", sid, csrf); w.Code != 200 || !strings.Contains(w.Body.String(), `"stopped":false`) {
		t.Fatal("idle cleanup interrupted a shared stream", w.Code, w.Body)
	}
	stopTile := `{"client_id":"` + tile["client_id"].(string) + `"}`
	stopSelf := prefix + "/mirror/stop-self"
	if w = call(s, "POST", stopSelf, "{}", sid, csrf); w.Code != 400 {
		t.Fatal("missing viewer identity accepted", w.Code)
	}
	if w = call(s, "POST", stopSelf, stopTile, sid, csrf); w.Code != 200 || !strings.Contains(w.Body.String(), `"stopped":false`) {
		t.Fatal("viewer could stop another user's tile", w.Code, w.Body)
	}
	if w = call(s, "POST", stopSelf, stopTile, admin, key); w.Code != 200 || !strings.Contains(w.Body.String(), `"stopped":true`) {
		t.Fatal(w.Code, w.Body)
	}
	if _, _, err := grid.Read(ctx); websocket.CloseStatus(err) != 4412 {
		t.Fatal("grid tile still attached", err)
	}
	checkViewers(1)
	for _, body := range []string{stopTile, `{"viewer_token":"retired"}`} {
		if w = call(s, "POST", stopSelf, body, admin, key); w.Code != 200 || !strings.Contains(w.Body.String(), `"stopped":false`) {
			t.Fatal("retired viewer cleanup", w.Code, w.Body)
		}
	}
	if err := wsjson.Write(ctx, video, M{"type": "video_cadence", "token": 3, "windowMs": 3000}); err != nil {
		t.Fatal(err)
	}
	if receive(video, "video_cadence")["sample"].(M)["gatewayFrames"] != float64(1) {
		t.Fatal("cadence")
	}
	probe := receive(video, "rate_probe")
	if token, ok := probe["token"].(string); !ok || token == "" {
		t.Fatal(probe)
	}
	wsjson.Write(ctx, video, M{"type": "rate_ack", "token": probe["token"]})
	grant(true, true)
	ctrl, _ := dial("/control", sid)
	wsjson.Write(ctx, ctrl, M{"type": "bind_viewer", "id": hello["client_id"]})
	wsjson.Write(ctx, ctrl, M{"type": "acquire_control"})
	if receive(ctrl, "control_lock")["ok"] != true {
		t.Fatal("lease")
	}
	if w = call(s, "POST", stop, "{}", sid, csrf); w.Code != http.StatusForbidden {
		t.Fatal("control permission allowed a device-wide stop", w.Code)
	}
	other, otherHello := dial("/control", admin)
	wsjson.Write(ctx, other, M{"type": "acquire_control"})
	if receive(other, "control_lock")["ok"] != false {
		t.Fatal("lease stolen")
	}
	other.Write(ctx, websocket.MessageBinary, []byte{6})
	if receive(other, "control_lock")["ok"] != false {
		t.Fatal("foreign input")
	}
	ctrl.Write(ctx, websocket.MessageBinary, []byte{125, 0, 1, 2, 3})
	receive(ctrl, "error")
	ctrl.Write(ctx, websocket.MessageBinary, []byte{5})
	// Read the exact messages sent to Android, including synthetic releases.
	next := func() []byte {
		t.Helper()
		select {
		case packet := <-out:
			return packet
		case <-time.After(time.Second):
			t.Fatal("missing control packet")
			return nil
		}
	}
	if packet := next(); !bytes.Equal(packet, []byte{5}) {
		t.Fatal(packet)
	}
	// The high half of the pointer ID must survive a change of controller.
	touch := func(action, finger, x byte) []byte {
		b := make([]byte, 32)
		b[0], b[1], b[3], b[13], b[17], b[18], b[20] = 2, action, finger, x, 42, 5, 3
		if action != 1 {
			b[22], b[23] = 255, 255
		}
		return b
	}
	// Confirm that each accepted event traverses the WebSocket and control socket.
	inject := func(c *websocket.Conn, b []byte) {
		t.Helper()
		if err := c.Write(ctx, websocket.MessageBinary, b); err != nil {
			t.Fatal(err)
		}
		if got := next(); !bytes.Equal(got, b) {
			t.Fatalf("got %x, want %x", got, b)
		}
	}
	if w = call(s, "GET", "/api/workbench/snapshot", "", sid, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"viewer_count":1`) || strings.Contains(w.Body.String(), token) || strings.Contains(w.Body.String(), "test-USB") {
		t.Fatal(w.Code, w.Body)
	}
	inject(ctrl, touch(0, 1, 50))
	// A rejected duplicate down must not revoke the lease or replay the tap.
	if err := ctrl.Write(ctx, websocket.MessageBinary, touch(0, 1, 50)); err != nil {
		t.Fatal(err)
	}
	receive(ctrl, "input_error")
	wsjson.Write(ctx, ctrl, M{"type": "control_keepalive"})
	if receive(ctrl, "control_lock")["ok"] != true {
		t.Fatal("input failure revoked control")
	}
	inject(ctrl, touch(0, 2, 80))
	inject(ctrl, touch(0, 3, 110))
	// Lifting the middle finger must leave both other drags active and allow its ID to be reused.
	inject(ctrl, touch(2, 2, 85))
	inject(ctrl, touch(1, 2, 85))
	inject(ctrl, touch(2, 3, 120))
	inject(ctrl, touch(2, 1, 60))
	inject(ctrl, touch(0, 2, 90))
	wsjson.Write(ctx, other, M{"type": "takeover_control"})
	if receive(other, "control_lock")["ok"] != true {
		t.Fatal("takeover failed")
	}
	if receive(ctrl, "control_released")["reason"] != "takeover" {
		t.Fatal("old controller was not notified")
	}
	releases := map[byte][]byte{1: touch(1, 1, 60), 2: touch(1, 2, 90), 3: touch(1, 3, 120)}
	for len(releases) > 0 {
		got := next()
		if len(got) != 32 || !bytes.Equal(got, releases[got[3]]) {
			t.Fatalf("unexpected takeover release %x", got)
		}
		delete(releases, got[3])
	}
	ctrl.Write(ctx, websocket.MessageBinary, []byte{6})
	if receive(ctrl, "control_lock")["ok"] != false {
		t.Fatal("stale lease")
	}
	inject(other, touch(0, 1, 73))
	other.CloseNow()
	if got := next(); !bytes.Equal(got, touch(1, 1, 73)) {
		t.Fatalf("disconnect release %x", got)
	}
	w = call(s, "POST", "/api/admin/devices/"+pub+"/control/transfer", `{"target_client_id":"`+hello["client_id"].(string)+`"}`, admin, key)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	wsjson.Write(ctx, ctrl, M{"type": "control_keepalive"})
	if receive(ctrl, "control_lock")["ok"] != true {
		t.Fatal("transfer did not target active websocket")
	}
	// A delayed release from a different administrator tab must not cancel the transfer.
	stale, _ := dial("/control", admin)
	wsjson.Write(ctx, stale, M{"type": "release_control"})
	if receive(stale, "control_released")["ok"] != false {
		t.Fatal("a different control connection removed the active lease")
	}
	stale.CloseNow()
	inject(ctrl, touch(0, 1, 21))
	s.release(id, "admin", otherHello["client_id"].(string), false)
	inject(ctrl, touch(2, 1, 22))
	inject(ctrl, touch(0, 2, 23))
	inject(ctrl, touch(1, 2, 23))
	wsjson.Write(ctx, ctrl, M{"type": "control_keepalive"})
	if receive(ctrl, "control_lock")["ok"] != true {
		t.Fatal("stale disconnect affected the current owner")
	}
	if _, e = db.Exec("UPDATE control_locks SET expires_at=0 WHERE device_id=?", id); e != nil {
		t.Fatal(e)
	}
	s.mirrors.Expire(time.Now())
	if got := next(); !bytes.Equal(got, touch(1, 1, 22)) {
		t.Fatalf("expired lease release %x", got)
	}
	wsjson.Write(ctx, ctrl, M{"type": "acquire_control"})
	if receive(ctrl, "control_lock")["ok"] != true {
		t.Fatal("reacquire failed")
	}
	// An old drag must not recreate a released pointer, even after reacquiring.
	ctrl.Write(ctx, websocket.MessageBinary, touch(2, 1, 22))
	ctrl.Write(ctx, websocket.MessageBinary, touch(1, 1, 22))
	for finger := byte(1); finger <= 10; finger++ {
		inject(ctrl, touch(0, finger, 60))
	}
	ctrl.Write(ctx, websocket.MessageBinary, touch(0, 11, 60))
	receive(ctrl, "input_error")
	for finger := byte(1); finger <= 10; finger++ {
		inject(ctrl, touch(1, finger, 60))
	}
	inject(ctrl, touch(0, 1, 24))
	grant(true, false)
	if got := next(); !bytes.Equal(got, touch(1, 1, 24)) {
		t.Fatalf("control downgrade release %x", got)
	}
	if _, _, err := ctrl.Read(ctx); websocket.CloseStatus(err) != 4403 {
		t.Fatal("control not revoked", err)
	}
	if err := wsjson.Write(ctx, video, M{"type": "video_ping", "token": 4}); err != nil || receive(video, "video_pong")["token"] != float64(4) {
		t.Fatal("control downgrade interrupted viewing", err)
	}
	grant(true, true)
	ctrl, _ = dial("/control", sid)
	wsjson.Write(ctx, ctrl, M{"type": "acquire_control"})
	if receive(ctrl, "control_lock")["ok"] != true {
		t.Fatal("restoring control permission did not allow a new lease")
	}
	grid, _ = joinGrid()
	checkViewers(2)
	inject(ctrl, touch(0, 1, 25))
	grant(false, false)
	if got := next(); !bytes.Equal(got, touch(1, 1, 25)) {
		t.Fatalf("revocation release %x", got)
	}
	for _, c := range []*websocket.Conn{video, ctrl} {
		if _, _, e = c.Read(ctx); websocket.CloseStatus(e) != 4403 {
			t.Fatal("access not revoked", e)
		}
	}
	checkViewers(1)
	var n int
	if e = db.QueryRow("SELECT count(*) FROM control_locks").Scan(&n); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if err := wsjson.Write(ctx, grid, M{"type": "video_ping", "token": 5}); err != nil || receive(grid, "video_pong")["token"] != float64(5) {
		t.Fatal("revoking a viewer interrupted the admin's grid", err)
	}
	if w = call(s, "POST", stop, "{}", admin, key); w.Code != 200 || s.mirrors.Session(id).Running() {
		t.Fatal("administrator did not stop the capture", w.Code, w.Body)
	}
	if _, _, err := grid.Read(ctx); websocket.CloseStatus(err) != 4412 {
		t.Fatal("administrator stop left a viewer connected", err)
	}
	checkViewers(0)
	if w = call(s, "POST", prefix+"/mirror/idle-stop", "{}", admin, key); w.Code != 200 || !strings.Contains(w.Body.String(), `"stopped":true`) {
		t.Fatal(w.Code, w.Body)
	}
}
