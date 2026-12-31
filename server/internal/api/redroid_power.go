package api

import (
	json "encoding/json/v2"
	"net/http"
	"strings"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/device"
)

// A viewing grant, an unbound admin fallback or an ALAS-only assignment is
// insufficient for container control. Keep the target fixed across RPCs.
func (s *Server) devicePower(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Device string `json:"device_id"`
		Name   string `json:"config_name"`
		Action string `json:"action"`
	}
	if !body(w, r, &p, json.RejectUnknownMembers(true)) {
		return
	}
	if p.Device == "" || !alas.RedawnName(p.Name) || (p.Action != "check" && p.Action != "start" && p.Action != "stop") {
		fail(w, 400, "invalid device operation")
		return
	}
	u := current(r)
	u.action = "redroid_" + p.Action
	id, err := s.db.ResolveDevice(p.Device)
	if err != nil || s.db.PublicID(id) != p.Device {
		fail(w, 403, "device denied")
		return
	}
	v, err := s.runtimeSettings()
	if err != nil || !v.configured() {
		fail(w, 503, "ALAS unavailable")
		return
	}
	address := func() string {
		var raw string
		if s.db.QueryRow("SELECT coalesce(nullif(address,''),id) FROM devices WHERE id=? AND enabled=1", id).Scan(&raw) != nil {
			return ""
		}
		addr, reason := adbEndpoint(raw)
		// Only a manually assigned device may use TinyDroid's exact local
		// serial. DevicePower also verifies the ALAS peer and emulator type.
		if reason == "loopback" && raw == addr && strings.HasPrefix(raw, "127.0.0.1:") &&
			!strings.HasPrefix(raw, "127.0.0.1:0") && device.LocalADBServer(s.cfg) {
			return addr
		}
		if reason != "" {
			return ""
		}
		return addr
	}
	expected := address()
	allowed := func() bool {
		latest, e := s.guard.Session(u.sid)
		if e != nil || !latest.Active() || latest.MustChange || !latest.Visible || latest.Role != u.Role || latest.Name != u.Name || !s.live.network.Load().allows(u.peer) {
			return false
		}
		dest, e := s.runtimeSettings()
		if e != nil || !dest.visible || dest.activeClient() != v.client || expected == "" || address() != expected || !s.canDevice(u.Name, id, true) {
			return false
		}
		rows, e := s.assignments(u, id)
		if e != nil {
			return false
		}
		for _, row := range rows {
			if row.Name == p.Name && row.Device == p.Device && row.Run {
				return true
			}
		}
		return false
	}
	if !allowed() {
		fail(w, 403, "device power denied")
		return
	}
	if _, loaded := s.powerPending.LoadOrStore(id, true); loaded {
		fail(w, 409, "device busy")
		return
	}
	defer s.powerPending.Delete(id)
	running, code := v.client.DevicePower(r.Context(), p.Name, expected, p.Action, allowed)
	switch code {
	case 200:
		reply(w, 200, M{"ok": true, "running": running})
	case 403:
		fail(w, 403, "device power denied")
	case 409:
		fail(w, 409, "device busy or binding changed")
	default:
		fail(w, 502, "device operation unavailable")
	}
}
