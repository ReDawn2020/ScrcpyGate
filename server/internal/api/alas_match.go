package api

import (
	"context"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/audit"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
)

// adbEndpoint requires an explicit port and never matches loopback, wildcard or USB serials.
func adbEndpoint(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "auto") {
		return "", "no_address"
	}
	i := strings.LastIndexByte(raw, ':')
	if i <= 0 {
		return raw, "not_network_address"
	}
	port := raw[i+1:]
	n, e := strconv.ParseUint(port, 10, 16)
	host := strings.ToLower(strings.Trim(strings.TrimSpace(raw[:i]), "[]"))
	if e != nil || n == 0 || host == "" || strings.ContainsAny(host, "/ \t\r\n") {
		return raw, "not_network_address"
	}
	endpoint := host + ":" + port
	ip, _ := netip.ParseAddr(host)
	if host == "localhost" || host == "*" || strings.HasPrefix(host, "127.") || ip.IsUnspecified() || ip.IsLoopback() {
		return endpoint, "loopback"
	}
	return endpoint, ""
}

// alasMatches uses one matching rule for the suggestions and the current administrator's missing grants.
func (s *Server) alasMatches(w http.ResponseWriter, r *http.Request) {
	save := r.Method == "POST"
	u := current(r)
	out := M{"ok": false, "error": "ALAS_RUNTIME_NOT_CONFIGURED"}
	matches, created, skipped := []M{}, []M{}, []M{}
	if save {
		out["created"], out["skipped"] = created, skipped
		u.action = "alas_auto_bind"
	} else {
		out["matches"] = matches
	}
	v, e := s.runtimeSettings()
	if e != nil || !v.configured() {
		reply(w, 200, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	catalog := v.catalog(ctx, true)
	if !catalog.ok || len(catalog.names) == 0 {
		out["error"] = "ALAS_RUNTIME_CATALOG_EMPTY"
		reply(w, 200, out)
		return
	}
	rows, e := storage.Rows(s.db, "SELECT id,name,coalesce(nullif(address,''),id) address FROM devices")
	if e != nil {
		fail(w, 503, "devices unavailable")
		return
	}
	byEndpoint := map[string][]M{}
	count := 0
	for _, d := range rows {
		if addr, reason := adbEndpoint(d["address"].(string)); reason == "" {
			byEndpoint[addr] = append(byEndpoint[addr], d)
			count++
		}
	}
	bound, e := s.assignments(u, "")
	if e != nil {
		fail(w, 503, "bindings unavailable")
		return
	}
	linked := map[string]string{}
	for _, a := range bound {
		linked[strings.ToLower(a.Name)] = a.Device
	}
	for _, name := range catalog.names {
		// instances.list includes the serial; matching never reads the full configuration.
		serial, _ := catalog.instances[name]["serial"].(string)
		addr, state := adbEndpoint(serial)
		item := M{"config_name": name, "address": addr}
		candidates := byEndpoint[addr]
		switch {
		case state != "":
		case len(candidates) == 0:
			state = "no_device"
		case len(candidates) > 1:
			state = "ambiguous"
			item["devices"] = len(candidates)
		default:
			state = "matched"
			item["device_id"] = s.db.PublicID(candidates[0]["id"].(string))
			item["device_name"] = candidates[0]["name"]
		}
		if !save {
			item["state"] = state
			matches = append(matches, item)
		} else {
			if id, exists := linked[strings.ToLower(name)]; exists {
				state = "already_bound"
				item["device_id"] = id
			} else if state == "matched" {
				d := candidates[0]
				id := d["id"].(string)
				currentRuntime, err := s.runtimeSettings()
				if err != nil || currentRuntime.activeClient() != v.client || !s.sessionValid(u) {
					fail(w, 409, "ALAS connection or login changed")
					return
				}
				code, errMsg := s.saveGrant(grant{User: u.Name, Device: &id, Name: name, Run: true, Edit: true, automatic: d["address"].(string)})
				if code == 200 {
					created = append(created, item)
					continue
				}
				if code == 503 {
					fail(w, 503, "bindings unavailable")
					return
				}
				state = "device_conflict"
				if errMsg == "already_bound" {
					state = "already_bound"
				}
			}
			item["reason"] = state
			skipped = append(skipped, item)
		}
	}
	out = M{"ok": true, "configs": len(catalog.names), "devices": count}
	if save {
		out["admin"], out["created"], out["skipped"] = u.Name, created, skipped
	} else {
		out["matches"], out["truncated"] = matches, false
	}
	reply(w, 200, out)
}

// checkRuntimeHealth takes one fresh catalog snapshot and reports failures without controlling schedulers.
func (s *Server) checkRuntimeHealth(ctx context.Context, v runtimeSettings) map[string]string {
	catalog := v.catalog(ctx, true)
	if !catalog.ok {
		if ctx.Err() == nil && s.events != nil {
			s.events.Write(audit.Event{User: "system", Action: "alas_health_check", Reason: "runtime_unavailable", Status: 503, Method: "SYSTEM"})
		}
		return nil
	}
	states := make(map[string]string, len(catalog.names))
	for _, name := range catalog.names {
		if ctx.Err() != nil {
			return nil
		}
		state, _ := catalog.instances[name]["status"].(string)
		state = strings.ToLower(state)
		states[name] = state
		switch state {
		case "error", "crashed", "failed", "startup_failed", "disconnected", "unreachable":
			if s.events != nil {
				s.events.Write(audit.Event{User: "system", Action: "alas_health_check", Target: name, Reason: state, Status: 503, Method: "SYSTEM"})
			}
		}
	}
	return states
}

// monitorHealth runs independently so a slow remote cannot block exit handling.
func (s *Server) monitorHealth(ctx context.Context) {
	if !s.cfg.Bool("ALAS_HEALTH_CHECK_ENABLED", false) {
		return
	}
	delay := time.Duration(max(0, min(3600, s.cfg.Int("ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS", 60)))) * time.Second
	interval := time.Duration(max(300, min(604800, s.cfg.Int("ALAS_HEALTH_CHECK_INTERVAL_SECONDS", 86400)))) * time.Second
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if v, err := s.runtimeSettings(); err == nil && v.configured() {
				s.checkRuntimeHealth(ctx, v)
			}
			timer.Reset(interval)
		}
	}
}
