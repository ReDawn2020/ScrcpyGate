package api

import (
	"context"
	"database/sql"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// canDevice checks current grants independently of a cached page or a previously opened socket.
func (s *Server) canDevice(user, id string, control bool) bool {
	return deviceAllowed(s.db, user, id, control)
}

// deviceAllowed also runs inside the transaction that assigns the control lease.
func deviceAllowed(db interface{ QueryRow(string, ...any) *sql.Row }, user, id string, control bool) bool {
	var ok bool
	e := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM users u JOIN devices d ON d.id=? LEFT JOIN user_devices p ON p.username=u.username AND p.device_id=d.id
 WHERE u.username=? AND d.enabled=1 AND u.enabled=1 AND (u.expires_at IS NULL OR u.expires_at>unixepoch()) AND u.must_change_password=0
 AND (u.role='admin' OR (p.can_view=1 AND (?=0 OR p.can_control=1))))`, id, user, control).Scan(&ok)
	return e == nil && ok
}

// configStatuses keeps a bounded pool and overall deadline for the administrator overview.
func (s *Server) configStatuses(ctx context.Context, v runtimeSettings, catalog runtimeCatalog, selected M, groups ...[]string) []M {
	if v.activeClient().IsRedawn() && !catalog.ok {
		return []M{}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var names []string
	seen := map[string]bool{}
	for _, group := range groups {
		for _, name := range group {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	out := make([]M, len(names))
	jobs := make(chan int, len(names))
	for i := range names {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(len(names), 4) {
		wg.Go(func() {
			for i := range jobs {
				if names[i] == selected["config"] {
					out[i] = M{"config": names[i], "status": selected["status"], "task": selected["task"], "ok": selected["ok"]}
					continue
				}
				// Native rows were already checked by instances.list. Only an
				// unfinished per-instance request is affected by the shared deadline.
				if catalog.instances != nil || ctx.Err() == nil {
					out[i] = v.overviewStatus(ctx, names[i], catalog)
					if catalog.instances != nil || ctx.Err() == nil || out[i]["ok"] == true {
						continue
					}
				}
				out[i] = M{"config": names[i], "status": "unknown", "task": "", "ok": false}
			}
		})
	}
	wg.Wait()
	return out
}

// preferredInstance never manufactures an "alas" row for an empty native catalog.
func (v runtimeSettings) preferredInstance(names []string) string {
	if len(names) == 0 {
		return ""
	}
	if v.client.IsRedawn() && slices.Contains(names, v.name) {
		return v.name
	}
	return names[0]
}

// Re-checking an explicit selection or a panel asset must not trigger a remote lookup.
func (s *Server) chooseBinding(u *request, device, name string) (assignment, bool) {
	return s.chooseRuntimeBinding(context.Background(), u, runtimeSettings{}, device, name)
}

// Bindings take priority for implicit selection. An administrator may also
// select another native instance without creating a device assignment.
func (s *Server) chooseRuntimeBinding(ctx context.Context, u *request, v runtimeSettings, device, name string) (assignment, bool) {
	rows, e := s.assignments(u, device)
	if e != nil {
		return assignment{}, false
	}
	for _, a := range rows {
		if name == "" || strings.EqualFold(name, a.Name) {
			return a, true
		}
	}
	if u.Role == "admin" {
		if name == "" && v.client.IsRedawn() {
			names, _ := v.activeClient().Catalog(ctx)
			name = v.preferredInstance(names)
		} else if name == "" {
			name = alas.Name(s.db.Setting("alas_current_config", "alas"))
		}
		return assignment{Name: name, Device: s.db.PublicID(device), Run: true, Edit: true, Default: true}, name != ""
	}
	return assignment{}, false
}

// workbenchConfigs preserves the stored order and default before appending
// admin-only choices. A failed native catalog read never invents a name.
func (s *Server) workbenchConfigs(ctx context.Context, u *request, v runtimeSettings, device string) (M, error) {
	rows, err := s.assignments(u, device)
	if err != nil {
		return nil, err
	}
	def := ""
	for _, a := range rows {
		if a.Default || len(rows) == 1 {
			def = a.Name
			break
		}
	}
	native := v.client.IsRedawn()
	if u.Role == "admin" && (native || len(rows) == 0) {
		var names []string
		if device != "" || native {
			names, _ = v.activeClient().Catalog(ctx)
		}
		if len(names) == 0 && !native {
			names = []string{v.name}
		}
		preferred := ""
		if len(rows) == 0 {
			preferred = v.preferredInstance(names)
			def = preferred
		}
		seen := make(map[string]bool, len(rows))
		for _, a := range rows {
			seen[strings.ToLower(a.Name)] = true
		}
		publicID := s.db.PublicID(device)
		for _, n := range names {
			key := strings.ToLower(n)
			if native {
				if seen[key] || n != preferred && strings.EqualFold(n, preferred) {
					continue
				}
				seen[key] = true
			}
			rows = append(rows, assignment{
				Name: n, Device: publicID, Run: true, Edit: true,
				Default: n == preferred, Fallback: native,
			})
		}
	}
	return M{"mode": v.mode, "configs": rows, "default_config": def}, nil
}

// Only edit the per-request projection, not the shared native instance cache.
func (s *Server) workbenchStatus(ctx context.Context, u *request, v runtimeSettings, a assignment) M {
	status := v.runtimeStatus(ctx, a.Name)
	status["can_run"] = a.Run
	status["can_edit"] = a.Edit
	if task, _ := status["task"].(string); task != "" && v.client.IsRedawn() && u.Role != "admin" {
		rules, err := s.loadRedawnRules(u.Name)
		if err != nil || !rules.Visible(task) {
			status["task"] = ""
		}
	}
	return status
}

// workbenchAlas implements workbench status, configuration selection and explicit task actions.
func (s *Server) workbenchAlas(w http.ResponseWriter, r *http.Request) {
	u := current(r)
	if !u.Active() {
		fail(w, 403, "account expired")
		return
	}
	name := r.URL.Query().Get("config")
	ref := r.URL.Query().Get("device_id")
	action := ""
	if r.Method == "POST" {
		var p struct {
			Config string `json:"config"`
			Name   string `json:"config_name"`
			Action string `json:"action"`
			Device string `json:"device_id"`
		}
		if !body(w, r, &p) {
			return
		}
		name = p.Name
		if name == "" {
			name = p.Config
		}
		if strings.HasPrefix(r.URL.Path, "/api/admin/") && name == "" {
			fail(w, 400, "configuration name required")
			return
		}
		ref = p.Device
		action = strings.ToLower(strings.TrimSpace(p.Action))
		switch action {
		case "":
			action = "toggle"
		case "toggle", "start", "stop", "restart":
		default:
			fail(w, 400, "invalid ALAS action")
			return
		}
	}
	if name != "" {
		name = alas.Name(name)
		if name == "" {
			fail(w, 400, "invalid configuration name")
			return
		}
	}
	device := ""
	if ref != "" {
		var e error
		device, e = s.db.ResolveDevice(ref)
		if e != nil {
			fail(w, 404, "device not found")
			return
		}
		if !s.canDevice(u.Name, device, false) {
			fail(w, 403, "device denied")
			return
		}
	}
	v, e := s.runtimeSettings()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	if strings.HasSuffix(r.URL.Path, "/configs") {
		configs, e := s.workbenchConfigs(r.Context(), u, v, device)
		if e != nil {
			fail(w, 503, "permissions unavailable")
			return
		}
		reply(w, 200, configs)
		return
	}
	a, ok := s.chooseRuntimeBinding(r.Context(), u, v, device, name)
	if !ok {
		if action != "" || name != "" {
			fail(w, 403, "configuration not bound")
			return
		}
		reply(w, 200, M{"ok": false, "mode": v.mode, "status": "unbound", "config": "", "configured": false, "task": "", "can_run": false, "can_edit": false})
		return
	}
	if action == "" {
		reply(w, 200, s.workbenchStatus(r.Context(), u, v, a))
		return
	}
	if !a.Run {
		fail(w, 403, "run permission required")
		return
	}
	u.action = "alas_toggle"
	allowed := func() bool {
		latest, e := s.guard.Session(u.sid)
		if e != nil || !latest.Active() || latest.MustChange || latest.Role != u.Role {
			return false
		}
		dest, e := s.runtimeSettings()
		if e != nil || dest.activeClient() != v.client || device != "" && !s.canDevice(u.Name, device, false) {
			return false
		}
		fresh, ok := s.chooseBinding(u, device, a.Name)
		return ok && fresh.Run && fresh.Device == a.Device && fresh.Name == a.Name
	}
	result := v.control(r.Context(), action, a.Name, allowed)
	if result["ok"] == true {
		result["alas"] = s.workbenchStatus(r.Context(), u, v, a)
	} else {
		u.reason = "runtime_operation_failed"
	}
	reply(w, 200, result)
}

// control checks authorization again between remote requests, including a legacy restart.
func (v runtimeSettings) control(ctx context.Context, action, name string, allowed func() bool) M {
	failure := func(code int) M {
		return M{"ok": false, "status_code": code, "error": "ALAS operation failed", "config": name}
	}
	if action == "toggle" {
		state := v.readStatus(ctx, name, true)
		switch state["status"] {
		case "running":
			action = "stop"
		case "stopped", "error":
			action = "restart"
			if v.client.IsRedawn() {
				action = "start"
			}
		case "idle":
			if v.client.IsRedawn() {
				return failure(409)
			}
			action = "restart"
		case "updating":
			return failure(409)
		default:
			return failure(502)
		}
	}
	run := func(op string) (M, int) {
		if !allowed() {
			return nil, 403
		}
		return v.activeClient().Authorized(ctx, op, name, "", nil, allowed)
	}
	data, code := run(action)
	if action == "restart" && v.client.IsRedawn() {
		// Native restart checks live state and only calls scheduler.start on
		// the same authenticated connection. Never fall back to a user stop.
		action = "start"
	} else if action == "restart" && code == 404 {
		data, code = run("stop")
		if data != nil {
			data, code = run("start")
		}
	}
	if data == nil {
		return failure(code)
	}
	return M{"ok": true, "config": name, "action": action}
}
