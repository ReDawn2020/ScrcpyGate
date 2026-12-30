package api

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type runtimeSettings struct {
	client                                   alas.Client
	mode, base, token, name                  string
	enabled, visible, keyFailed, redawnReady bool
}

const redawnSecretKey = "alas_redawn_password"

// Only a native connection saved by the wizard or editor can activate the
// upstream. An older database may contain both enabled and stale native settings.
func (s *Server) runtimeSettings() (runtimeSettings, error) {
	v := runtimeSettings{mode: "redawn", base: alas.DefaultURL, name: "alas"}
	rows, e := s.db.Query(`SELECT key,value FROM settings WHERE key IN ('alas_enabled','alas_mode',
        'alas_redawn_url',?,'alas_redawn_ready','alas_current_config','workbench_alas_visible')`, redawnSecretKey)
	if e != nil {
		return v, e
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, value string
		if e = rows.Scan(&k, &value); e != nil {
			return v, e
		}
		m[k] = value
	}
	if e = rows.Err(); e != nil {
		return v, e
	}
	yes := func(value string) bool {
		return slices.Contains([]string{"true", "1", "yes", "on"}, strings.ToLower(value))
	}
	v.visible = m["workbench_alas_visible"] == "" || yes(m["workbench_alas_visible"])
	if m["alas_mode"] == v.mode {
		v.redawnReady = m["alas_redawn_ready"] == "true"
		v.enabled = v.redawnReady && yes(m["alas_enabled"])
		if addr := m["alas_redawn_url"]; addr != "" {
			v.base = addr
		}
		if n := alas.Name(m["alas_current_config"]); alas.RedawnName(n) {
			v.name = n
		}
		if raw := m[redawnSecretKey]; v.redawnReady && raw != "" {
			v.token, e = s.db.Unseal("v1:", raw)
			v.keyFailed = e != nil
		}
	}
	v.client, e = alas.NewRedawnClient(v.base, v.token)
	return v, e
}

// A verified local ReDawnUI may legitimately require no credential.
func (v runtimeSettings) tokenSet() bool { return v.redawnReady }

func (v runtimeSettings) configured() bool {
	return v.enabled && !v.keyFailed && v.redawnReady && v.client.Base != ""
}

// activeClient prevents a disabled or unverified endpoint from receiving control traffic.
func (v runtimeSettings) activeClient() alas.Client {
	if !v.configured() {
		return alas.Client{}
	}
	return v.client
}

// public is for administrators only. Workbench users receive just mode and status.
func (v runtimeSettings) public() M {
	return M{"enabled": v.enabled, "mode": v.mode, "base_url": v.base, "redawn_url": v.base,
		"token_set": v.tokenSet(), "workbench_alas_visible": v.visible}
}

// redawnConnection probes without saving when changes is nil. A missing secret
// can reuse a verified credential only at the exact same normalized origin.
func (s *Server) redawnConnection(ctx context.Context, v runtimeSettings, dest string, secret *string, changes map[string]string) M {
	if dest == "" {
		return M{"ok": false, "state": "invalid_url"}
	}
	value := ""
	if secret != nil {
		value = *secret
	} else if dest == v.client.Base && v.redawnReady {
		if v.keyFailed {
			return M{"ok": false, "state": "key_missing"}
		}
		value = v.token
	}
	client, err := alas.NewRedawnClient(dest, value)
	if err != nil {
		return M{"ok": false, "state": "invalid"}
	}
	if changes == nil {
		return client.Diagnose(ctx)
	}
	result := client.Probe(ctx)
	if result["ok"] != true {
		return result
	}
	sealed := ""
	if value != "" && result["auth_required"] == true {
		sealed, err = s.db.Seal("v1:", value)
		if err != nil {
			return M{"ok": false, "state": "key_missing"}
		}
	}
	// Replacing a credential must not reactivate an old installation's flag.
	if _, explicit := changes["alas_enabled"]; !explicit {
		changes["alas_enabled"] = strconv.FormatBool(v.enabled)
	}
	changes["alas_mode"] = "redawn"
	changes["alas_redawn_url"] = client.Base
	changes[redawnSecretKey] = sealed
	changes["alas_redawn_ready"] = "true"
	changes["alas_setup_skipped"] = "true"
	if s.db.Save(changes) != nil {
		return M{"ok": false, "state": "unavailable"}
	}
	return result
}

// A supplied empty WebUI secret explicitly requests a passwordless connection.
type runtimeRequest struct {
	Mode       string          `json:"mode"`
	URL        *string         `json:"base_url"`
	RedawnURL  *string         `json:"redawn_url"`
	WizardURL  *string         `json:"url"`
	RuntimeURL *string         `json:"runtime_url"`
	Secret     *string         `json:"-"`
	RawSecret  json.RawMessage `json:"webui_password"`
	Clear      bool            `json:"clear_token"`
	Action     string          `json:"action"`
	Enabled    *bool           `json:"enabled"`
	Visible    *bool           `json:"workbench_alas_visible"`
	VisibleAlt *bool           `json:"workbenchAlasVisible"`
	Name       *string         `json:"default_config"`
	Current    *string         `json:"current_config"`
}

func (p *runtimeRequest) read(w http.ResponseWriter, r *http.Request) bool {
	// Never silently interpret an old credential field as a passwordless login.
	if !body(w, r, p, jsonv2.RejectUnknownMembers(true)) {
		return false
	}
	for _, alias := range []*string{p.RedawnURL, p.WizardURL, p.RuntimeURL} {
		if alias == nil {
			continue
		}
		if p.URL != nil && *p.URL != *alias {
			fail(w, 400, "Conflicting ALAS addresses")
			return false
		}
		p.URL = alias
	}
	editsConnection := p.RawSecret != nil || p.Clear || p.Action == "connect" || r.Method == "PUT" && p.URL != nil
	if p.Mode != "redawn" && (p.Mode != "" || editsConnection) {
		fail(w, 400, "Specify ReDawnUI mode to edit this connection")
		return false
	}
	if p.RawSecret != nil && (json.Unmarshal(p.RawSecret, &p.Secret) != nil || p.Secret == nil) {
		if r.Method == "POST" {
			reply(w, 200, M{"ok": false, "state": "invalid"})
		} else {
			fail(w, 400, "Invalid WebUI credential")
		}
		return false
	}
	return true
}

// Check presence, not contents: a previous installation must not lose its
// assignments or expose credentials when the first-run wizard is opened.
func (s *Server) initialRuntime() (string, bool, error) {
	var initial bool
	err := s.db.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM user_alas_configs) AND NOT EXISTS(SELECT 1 FROM device_alas_configs) AND NOT EXISTS(
		SELECT 1 FROM settings WHERE value<>'' AND (
			key IN ('alas_mode','alas_token',?) OR
			(key IN ('alas_setup_skipped','alas_enabled') AND lower(value) IN ('1','true','yes','on')) OR
			(key IN ('alas_redawn_ready','_legacy_alas_token_pending_v1') AND value='true') OR
			(key IN ('alas_redawn_url','alas_base_url') AND value<>?) OR
			(key='alas_current_config' AND value<>'alas')
		))`, redawnSecretKey, alas.DefaultURL).Scan(&initial)
	return "redawn", initial, err
}

// alasSetup can skip first-run setup or verify and save a native connection.
func (s *Server) alasSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		mode, initial, e := s.initialRuntime()
		if e != nil {
			fail(w, 503, "ALAS unavailable")
			return
		}
		reply(w, 200, M{"initial": initial, "mode": mode})
		return
	}
	var p runtimeRequest
	if !p.read(w, r) {
		return
	}
	current(r).action = "alas_setup"
	s.alasWrite.Lock()
	defer s.alasWrite.Unlock()
	switch p.Action {
	case "skip":
		// A stale dialog must never turn a previous connection into a verified one.
		if s.db.Save(map[string]string{"alas_setup_skipped": "true"}) != nil {
			fail(w, 503, "ALAS unavailable")
			return
		}
		reply(w, 200, M{"state": "skipped"})
	case "connect":
		if p.URL == nil || p.Clear {
			reply(w, 200, M{"ok": false, "state": "invalid"})
			return
		}
		v, e := s.runtimeSettings()
		if e != nil {
			fail(w, 503, "ALAS unavailable")
			return
		}
		if alas.NormalizeURL(*p.URL) != v.client.Base && s.relayBusy() {
			fail(w, 409, relayBusyMessage)
			return
		}
		changes := map[string]string{"alas_enabled": "true"}
		reply(w, 200, s.redawnConnection(r.Context(), v, alas.NormalizeURL(*p.URL), p.Secret, changes))
	default:
		fail(w, 400, "Unknown setup action")
	}
}

// alasCheck never relays the saved credential to a different address.
func (s *Server) alasCheck(w http.ResponseWriter, r *http.Request) {
	var p runtimeRequest
	if !p.read(w, r) {
		return
	}
	current(r).action = "alas_connection_check"
	v, e := s.runtimeSettings()
	if e != nil {
		reply(w, 200, M{"ok": false, "state": "token_error"})
		return
	}
	raw := v.base
	if p.URL != nil && *p.URL != "" {
		raw = *p.URL
	}
	reply(w, 200, s.redawnConnection(r.Context(), v, alas.NormalizeURL(raw), p.Secret, nil))
}

// updateRuntime serializes credential replacement and partial settings changes.
func (s *Server) updateRuntime(w http.ResponseWriter, r *http.Request) bool {
	var p runtimeRequest
	if !p.read(w, r) {
		return false
	}
	s.alasWrite.Lock()
	defer s.alasWrite.Unlock()
	v, e := s.runtimeSettings()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return false
	}
	changes := map[string]string{}
	enabled := v.enabled
	if p.Enabled != nil {
		enabled = *p.Enabled
		changes["alas_enabled"] = strconv.FormatBool(*p.Enabled)
	}
	if p.Visible == nil {
		p.Visible = p.VisibleAlt
	}
	if p.Visible != nil {
		changes["workbench_alas_visible"] = strconv.FormatBool(*p.Visible)
	}
	if p.Name == nil {
		p.Name = p.Current
	}
	if p.Name != nil {
		n := alas.Name(*p.Name)
		if !alas.RedawnName(n) {
			fail(w, 400, "invalid configuration name")
			return false
		}
		changes["alas_current_config"] = n
	}
	// Never turn on an unverified connection by applying a shared preference.
	if !p.Clear && !v.redawnReady && (p.Secret != nil || p.Enabled != nil && *p.Enabled) &&
		(p.Mode != "redawn" || p.URL == nil || strings.TrimSpace(*p.URL) == "") {
		fail(w, 400, "Specify a ReDawnUI address to connect")
		return false
	}
	dest := v.client.Base
	if p.URL != nil {
		dest = alas.NormalizeURL(*p.URL)
		if dest == "" {
			fail(w, 400, "invalid_url")
			return false
		}
	}
	if (p.Clear || !enabled && v.enabled || dest != v.client.Base) && s.relayBusy() {
		fail(w, 409, relayBusyMessage)
		return false
	}
	current(r).action = "alas_settings"
	if !p.Clear && (p.Secret != nil || enabled && (p.Enabled != nil || p.URL != nil)) {
		result := s.redawnConnection(r.Context(), v, dest, p.Secret, changes)
		if result["ok"] != true {
			state, _ := result["state"].(string)
			fail(w, 400, state)
			return false
		}
		return true
	}
	// An explicitly entered, disabled address is a draft, not a verification.
	// Saving the same normalized origin must preserve an existing verified login.
	draft := !p.Clear && p.URL != nil && (!v.redawnReady || dest != v.client.Base)
	if draft {
		changes["alas_mode"] = "redawn"
		changes["alas_redawn_url"] = dest
	}
	if p.Clear || draft {
		changes[redawnSecretKey] = ""
		changes["alas_redawn_ready"] = "false"
		changes["alas_enabled"] = "false"
	}
	if s.db.Save(changes) != nil {
		fail(w, 503, "ALAS unavailable")
		return false
	}
	return true
}

// Status cards have one owner slot. Prefer a device-scoped grant, then a
// device-only mapping, and never attribute a mapping to an unrelated account.
func annotateConfigStatuses(statuses []M, bindings []assignment) []M {
	owners := map[string]assignment{}
	for _, a := range bindings {
		key := strings.ToLower(a.Name)
		if previous, ok := owners[key]; ok && previous.Device != "" && (a.DeviceOnly || a.Device == "") {
			continue
		}
		owners[key] = a
	}
	for _, st := range statuses {
		name, _ := st["config"].(string)
		owner := owners[strings.ToLower(name)]
		st["username"], st["device_id"] = owner.User, owner.Device
		if owner.DeviceOnly {
			st["device_only"] = true
		}
	}
	return statuses
}

// boundConfigs returns the persisted names even if a remote instance is offline.
func (s *Server) boundConfigs() ([]string, error) {
	rows, e := s.db.Query("SELECT config_name FROM user_alas_configs UNION SELECT config_name FROM device_alas_configs ORDER BY config_name")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var n string
		if e = rows.Scan(&n); e != nil {
			return nil, e
		}
		names = append(names, n)
	}
	return names, rows.Err()
}

// Keep the native status and serials local to this read. Never serialize raw
// instance records or repeat a rejected login for each saved assignment.
type runtimeCatalog struct {
	names      []string
	instances  map[string]M
	connection string
	ok         bool
}

func (v runtimeSettings) catalog(ctx context.Context, fresh bool) runtimeCatalog {
	catalog := runtimeCatalog{names: []string{}}
	if !v.configured() {
		return catalog
	}
	data, _ := v.client.Do(ctx, "configs", "", "", alas.Payload{"fresh": fresh})
	instances, ok := data["instances"].([]any)
	if !ok {
		catalog.connection, _ = data["connection_state"].(string)
		return catalog
	}
	catalog.ok, catalog.connection = true, "connected"
	catalog.instances = make(map[string]M, len(instances))
	for _, raw := range instances {
		item, _ := raw.(M)
		name, _ := item["name"].(string)
		if _, seen := catalog.instances[name]; seen || !alas.RedawnName(name) {
			continue
		}
		catalog.instances[name] = item
		catalog.names = append(catalog.names, name)
	}
	return catalog
}

// alasCatalog merges the observed catalog with the retained local assignments.
func (s *Server) alasCatalog(w http.ResponseWriter, r *http.Request) {
	v, e := s.runtimeSettings()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	bound, e := s.boundConfigs()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	catalog := v.catalog(r.Context(), r.URL.Query().Get("refresh") == "1")
	all := slices.Clone(bound)
	for _, n := range catalog.names {
		if !slices.Contains(all, n) {
			all = append(all, n)
		}
	}
	msg := ""
	if !catalog.ok && v.enabled && v.tokenSet() {
		msg = "ALAS unavailable"
	}
	reply(w, 200, M{"mode": v.mode, "configs": all, "runtime_configs": catalog.names, "bound_configs": bound, "error": msg})
}

// runtimeStatus whitelists the fields that can be returned to workbench users.
func (v runtimeSettings) runtimeStatus(ctx context.Context, n string) M {
	return v.readStatus(ctx, n, false)
}

func (v runtimeSettings) readStatus(ctx context.Context, n string, fresh bool) M {
	if !v.configured() || n == "" {
		return v.statusRow(n, nil)
	}
	data, _ := v.client.Do(ctx, "status", n, "", alas.Payload{"fresh": fresh})
	return v.statusRow(n, data)
}

func (v runtimeSettings) statusRow(n string, data M) M {
	out := M{"ok": true, "mode": v.mode, "configured": v.configured(), "checked_at": time.Now().Unix(), "config": n, "status": "disabled", "task": ""}
	if !v.enabled {
		return out
	}
	if n == "" && v.configured() {
		out["status"] = "unknown" // No instance has been created yet.
		return out
	}
	state, _ := data["status"].(string)
	if state == "" {
		out["ok"] = false
		out["status"] = "disconnected"
		out["error"] = "ALAS unavailable"
		return out
	}
	out["status"] = state
	if task, ok := data["task"].(string); ok {
		out["task"] = task
	}
	return out
}

func (v runtimeSettings) overviewStatus(ctx context.Context, n string, catalog runtimeCatalog) M {
	if !v.configured() {
		return v.statusRow(n, nil)
	}
	if !catalog.ok {
		return M{"ok": false, "mode": v.mode, "configured": true, "checked_at": time.Now().Unix(), "config": n, "status": "unknown", "task": "", "error": "ALAS unavailable"}
	}
	row := catalog.instances[n]
	return v.statusRow(n, M{"status": row["status"], "task": row["currentTask"]})
}

// Report an unreadable credential separately: a replacement key may itself be valid.
func (s *Server) connectionSettings(v runtimeSettings) M {
	settings := v.public()
	settings["token_key"] = s.db.CurrentKeyStatus()
	settings["token_error"] = v.keyFailed
	return settings
}

// alasSettings exposes the administrator's selected configuration and connection status.
func (s *Server) alasSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" && !s.updateRuntime(w, r) {
		return
	}
	v, e := s.runtimeSettings()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	// Repair must not wait for a remote login or instance discovery.
	if r.Method == "GET" && r.URL.Query().Get("settings") == "1" {
		reply(w, 200, M{"settings": s.connectionSettings(v)})
		return
	}
	n := v.name
	if raw := r.URL.Query().Get("config"); raw != "" {
		n = alas.Name(raw)
		if n == "" {
			fail(w, 400, "invalid configuration name")
			return
		}
	}
	catalog := v.catalog(r.Context(), r.URL.Query().Get("refresh") == "1")
	if catalog.ok && r.URL.Query().Get("config") == "" {
		n = v.preferredInstance(catalog.names)
	}
	status := v.overviewStatus(r.Context(), n, catalog)
	if catalog.connection != "" {
		status["connection_state"] = catalog.connection
	} else if v.enabled && v.keyFailed {
		status["connection_state"] = "token_error"
	}
	status["configs"] = catalog.names
	status["runtime_configs"] = catalog.names
	all, e := s.assignments(nil, "")
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	users, err := s.adminUsers()
	if err != nil {
		fail(w, 503, "accounts unavailable")
		return
	}
	bound := make([]string, 0, len(all))
	for _, a := range all {
		bound = append(bound, a.Name)
	}
	slices.Sort(bound)
	bound = slices.Compact(bound)
	status["config_statuses"] = annotateConfigStatuses(s.configStatuses(r.Context(), v, catalog, status, bound, catalog.names), all)
	if status["error"] == nil {
		status["error"] = ""
	}
	settings := s.connectionSettings(v)
	if r.URL.Query().Get("overview") == "1" {
		devices, err := s.alasEditorChoices(users)
		if err != nil {
			fail(w, 503, "permissions unavailable")
			return
		}
		reply(w, 200, M{"ok": true, "settings": settings, "status": status, "assignments": all, "users": users, "devices": devices})
		return
	}
	status["settings"], status["enabled"], status["token_set"], status["bound_configs"] = v.public(), v.enabled, v.tokenSet(), bound
	reply(w, 200, M{"ok": true, "settings": settings, "status": status, "bound_configs": bound, "assignments": all, "bindings": primaryBindings(users, all)})
}

// The runtime or administrator may change while a remote login is in flight.
func (s *Server) runtimeAdmin(u *request, v runtimeSettings) func() bool {
	return func() bool {
		active, err := s.runtimeSettings()
		return err == nil && v.configured() && active.activeClient() == v.client && u.Role == "admin" && s.sessionValid(u)
	}
}

// alasInstances only creates a new instance. No arbitrary imports or overwrites.
func (s *Server) alasInstances(w http.ResponseWriter, r *http.Request) {
	var p M
	if !body(w, r, &p) {
		return
	}
	name, _ := p["name"].(string)
	source, copied := p["source"].(string)
	valid := len(p) == 1 && alas.RedawnName(name)
	if copied {
		valid = len(p) == 2 && alas.RedawnName(name) && alas.RedawnName(source) && !strings.EqualFold(source, name)
	}
	if !valid {
		fail(w, 400, "invalid instance name or source")
		return
	}
	v, e := s.runtimeSettings()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	if !v.configured() {
		fail(w, 400, "Connect ReDawnUI before creating instances")
		return
	}
	u := current(r)
	if copied {
		s.relayMu.Lock()
		defer s.relayMu.Unlock()
		if s.relayManaged(source) {
			fail(w, 409, "请先恢复原通知配置，避免复制实例的专用转发凭据")
			return
		}
	}
	u.action = "alas_instance_create"
	result, code := v.client.Authorized(r.Context(), "create", name, "", alas.Payload{"source": source}, s.runtimeAdmin(u, v))
	if result == nil {
		u.reason = "runtime_operation_failed"
		reply(w, 200, M{"ok": false, "status_code": code, "error": "ALAS instance creation failed"})
		return
	}
	reply(w, 200, M{"ok": true, "config": name})
}

// alasConfig reads an administrator-selected file and rejects editing a running target.
func (s *Server) alasConfig(w http.ResponseWriter, r *http.Request) {
	v, e := s.runtimeSettings()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	n := alas.Name(r.URL.Query().Get("config"))
	target := n
	var data any
	if r.Method == "PUT" {
		var p struct {
			Source   string          `json:"source"`
			Target   string          `json:"target"`
			Revision string          `json:"revision"`
			Data     json.RawMessage `json:"data"`
		}
		if !body(w, r, &p) {
			return
		}
		if p.Target == "" {
			p.Target = p.Source
		}
		n = alas.Name(p.Source)
		target = alas.Name(p.Target)
		var raw string
		if json.Unmarshal(p.Data, &raw) == nil {
			p.Data = json.RawMessage(raw)
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(p.Data, &obj) != nil || obj == nil {
			fail(w, 400, "invalid config")
			return
		}
		current(r).action = "alas_config_save"
		if n != target || p.Revision == "" {
			reply(w, 200, M{"ok": false, "status_code": 409, "error": "Reload this instance before saving"})
			return
		}
		data = alas.Payload{"data": p.Data, "revision": p.Revision}
	}
	if !alas.RedawnName(n) || !alas.RedawnName(target) {
		fail(w, 400, "invalid configuration name")
		return
	}
	if data != nil {
		state := v.readStatus(r.Context(), target, true)["status"]
		if state != "stopped" && state != "error" {
			reply(w, 200, M{"ok": false, "status_code": 409, "error": "Stop ALAS before saving config"})
			return
		}
	}
	result, code := v.activeClient().Authorized(r.Context(), "config", n, target, data, s.runtimeAdmin(current(r), v))
	if result == nil {
		reply(w, 200, M{"ok": false, "status_code": code, "error": "ALAS operation failed"})
		return
	}
	out := M{"ok": true, "config": target}
	if revision, ok := result["revision"].(string); ok {
		out["revision"] = revision
	}
	if data == nil {
		out["data"] = result["data"]
	} else {
		out["alas"] = v.runtimeStatus(r.Context(), target)
	}
	reply(w, 200, out)
}
