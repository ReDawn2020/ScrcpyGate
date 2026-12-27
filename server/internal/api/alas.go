package api

import (
	"context"
	"encoding/json"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type runtimeSettings struct {
	client                               alas.Client
	mode, base, token, name              string
	gyreURL, redawnURL                   string
	gyreSet, redawnSet, redawnReady      bool
	enabled, visible, skipped, keyFailed bool
	switching, modeSet                   bool
}

const redawnSecretKey = "alas_redawn_password"

func (s *Server) runtimeSettings() (runtimeSettings, error) {
	return s.runtimeFor("")
}

// runtimeFor reads both addresses but decrypts only the requested mode's credential.
// With no override, all fields (including the active mode) come from one SQLite snapshot.
func (s *Server) runtimeFor(mode string) (runtimeSettings, error) {
	var v runtimeSettings
	rows, e := s.db.Query(`SELECT key,value FROM settings WHERE key IN ('alas_enabled','alas_mode','alas_base_url','alas_token',
        'alas_redawn_url',?,'alas_redawn_ready','alas_current_config','workbench_alas_visible','alas_setup_skipped')`, redawnSecretKey)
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
	v.enabled = yes(m["alas_enabled"])
	v.visible = m["workbench_alas_visible"] == "" || yes(m["workbench_alas_visible"])
	v.skipped = yes(m["alas_setup_skipped"])
	v.name = alas.Name(m["alas_current_config"])
	if v.name == "" {
		v.name = "alas"
	}
	v.mode = "gyre" // Databases from before native support have no mode row.
	v.modeSet = m["alas_mode"] != ""
	if m["alas_mode"] == "redawn" {
		v.mode = "redawn"
	}
	if mode != "" && mode != v.mode {
		v.switching = true
		v.mode = mode
	}
	v.gyreURL, v.redawnURL = m["alas_base_url"], m["alas_redawn_url"]
	if v.gyreURL == "" {
		v.gyreURL = alas.DefaultURL
	}
	if v.redawnURL == "" {
		v.redawnURL = alas.DefaultURL
	}
	v.gyreSet = m["alas_token"] != ""
	v.redawnSet = m[redawnSecretKey] != ""
	v.redawnReady = m["alas_redawn_ready"] == "true"
	v.base = v.gyreURL
	raw, newClient := m["alas_token"], alas.NewClient
	if v.mode == "redawn" {
		v.base = v.redawnURL
		raw, newClient = m[redawnSecretKey], alas.NewRedawnClient
	}
	if raw != "" {
		v.token, e = s.db.Unseal("v1:", raw)
		v.keyFailed = e != nil
	}
	v.client, e = newClient(v.base, v.token)
	return v, e
}

// A verified local ReDawnUI may legitimately require no credential.
func (v runtimeSettings) tokenSet() bool {
	if v.mode == "redawn" {
		return v.redawnReady
	}
	return v.gyreSet
}

func (v runtimeSettings) configured() bool {
	return v.enabled && !v.keyFailed && v.tokenSet() && (v.mode == "redawn" || v.token != "")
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
	return M{"enabled": v.enabled, "mode": v.mode, "base_url": v.base, "gyre_url": v.gyreURL, "redawn_url": v.redawnURL,
		"token_set": v.tokenSet(), "workbench_alas_visible": v.visible}
}

// probeRuntime keeps a saved token on its exact endpoint. A fresh token is tried only after a challenge.
func probeRuntime(ctx context.Context, candidates []string, savedBase, token string) M {
	result := M{"ok": false, "state": "invalid_url"}
	for _, dest := range candidates {
		secret := ""
		if savedBase == "" || dest == savedBase {
			secret = token
		}
		client, e := alas.NewClient(dest, secret)
		if e != nil {
			break
		}
		result = client.Probe(ctx, dest == savedBase)
		if ctx.Err() != nil || result["state"] != "unreachable" && result["state"] != "http_error" {
			break
		}
	}
	return result
}

// connectRuntime saves only the authenticated candidate, including the port reached by the wizard.
func (s *Server) connectRuntime(ctx context.Context, candidates []string, token string, changes map[string]string) M {
	if token == "" {
		return M{"state": "invalid"}
	}
	result := probeRuntime(ctx, candidates, "", token)
	if result["ok"] != true {
		switch result["state"] {
		case "token_invalid":
			result["state"] = "auth"
		case "invalid_url":
			result["state"] = "invalid"
		}
		return result
	}
	sealed, e := s.db.Seal("v1:", token)
	if e != nil {
		return M{"state": "key_missing"}
	}
	changes["alas_mode"] = "gyre"
	changes["alas_token"] = sealed
	changes["alas_base_url"] = result["base_url"].(string)
	changes["alas_setup_skipped"] = "true"
	if s.db.Save(changes) != nil {
		return M{"state": "unavailable"}
	}
	return result
}

// redawnConnection probes without saving when changes is nil. A missing secret
// can reuse a verified credential only at the exact same normalized origin.
func (s *Server) redawnConnection(ctx context.Context, v runtimeSettings, candidates []string, secret *string, changes map[string]string) M {
	result := M{"ok": false, "state": "invalid_url"}
	for _, dest := range candidates {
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
		result = client.Probe(ctx, false)
		// A WebSocket disconnect after /healthz must not send a login to another port.
		if ctx.Err() == nil && result["state"] == "unreachable" && result["status_code"] == nil {
			continue
		}
		if changes == nil || result["ok"] != true {
			return result
		}
		sealed := ""
		if value != "" && result["auth_required"] == true {
			sealed, err = s.db.Seal("v1:", value)
			if err != nil {
				return M{"ok": false, "state": "key_missing"}
			}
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
	return result
}

// The legacy wizard uses url/token; the editor uses base_url/api_token. A
// supplied empty WebUI secret explicitly requests a passwordless connection.
type runtimeRequest struct {
	Mode       string          `json:"mode"`
	URL        *string         `json:"base_url"`
	WizardURL  *string         `json:"url"`
	RuntimeURL *string         `json:"runtime_url"`
	Token      string          `json:"api_token"`
	WizardKey  string          `json:"token"`
	Secret     *string         `json:"-"`
	RawSecret  json.RawMessage `json:"webui_password"`
	Clear      bool            `json:"clear_token"`
	Action     string          `json:"action"`
	Ticket     string          `json:"ticket"`
	Enabled    *bool           `json:"enabled"`
	Visible    *bool           `json:"workbench_alas_visible"`
	VisibleAlt *bool           `json:"workbenchAlasVisible"`
	Name       *string         `json:"default_config"`
	Current    *string         `json:"current_config"`
}

func (p *runtimeRequest) read(w http.ResponseWriter, r *http.Request) bool {
	if !body(w, r, p) {
		return false
	}
	if p.URL == nil {
		p.URL = p.WizardURL
	}
	if p.URL == nil {
		p.URL = p.RuntimeURL
	}
	if p.Token == "" {
		p.Token = p.WizardKey
	}
	if p.RawSecret != nil && (json.Unmarshal(p.RawSecret, &p.Secret) != nil || p.Secret == nil) {
		if r.Method == "POST" {
			reply(w, 200, M{"ok": false, "state": "invalid"})
		} else {
			fail(w, 400, "Invalid WebUI credential")
		}
		return false
	}
	if p.Mode != "" && p.Mode != "gyre" && p.Mode != "redawn" ||
		p.Mode != "redawn" && p.Secret != nil || p.Mode == "redawn" && p.Token != "" {
		fail(w, 400, "Invalid ALAS mode or credential")
		return false
	}
	return true
}

// Check again under alasWrite on skip: another browser may have configured a
// connection or kept assignments since the first-run dialog was opened.
func (s *Server) initialRuntime() (string, bool, error) {
	v, err := s.runtimeSettings()
	if err != nil {
		return "", false, err
	}
	if v.enabled || v.modeSet || v.skipped || v.gyreSet || v.redawnSet || v.redawnReady ||
		v.gyreURL != alas.DefaultURL || v.redawnURL != alas.DefaultURL || v.name != "alas" {
		return v.mode, false, nil
	}
	var initial bool
	err = s.db.QueryRow("SELECT NOT EXISTS(SELECT 1 FROM user_alas_configs)").Scan(&initial)
	return v.mode, initial, err
}

// alasSetup implements the remote setup wizard. No user-supplied command is executed.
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
		changes := map[string]string{"alas_setup_skipped": "true"}
		if p.Mode == "redawn" {
			_, initial, err := s.initialRuntime()
			if err != nil {
				fail(w, 503, "ALAS unavailable")
				return
			}
			if initial {
				changes["alas_mode"] = p.Mode
			}
		}
		if s.db.Save(changes) != nil {
			fail(w, 503, "ALAS unavailable")
			return
		}
		reply(w, 200, M{"state": "skipped"})
	case "connect":
		if p.URL == nil || p.Clear {
			reply(w, 200, M{"ok": false, "state": "invalid"})
			return
		}
		changes := map[string]string{"alas_enabled": "true"}
		candidates := alas.Candidates(*p.URL)
		if p.Mode == "redawn" {
			v, e := s.runtimeFor(p.Mode)
			if e != nil {
				fail(w, 503, "ALAS unavailable")
				return
			}
			reply(w, 200, s.redawnConnection(r.Context(), v, candidates, p.Secret, changes))
			return
		}
		reply(w, 200, s.connectRuntime(r.Context(), candidates, p.Token, changes))
	case "detect", "install", "start", "link":
		if p.Mode == "redawn" {
			fail(w, 400, "Local setup is only available for Gyre")
			return
		}
		reply(w, 200, localSetup(r.Context(), p.Action, p.Ticket))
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
	v, e := s.runtimeFor(p.Mode)
	if e != nil {
		reply(w, 200, M{"ok": false, "state": "token_error"})
		return
	}
	raw := v.base
	if p.URL != nil && *p.URL != "" {
		raw = *p.URL
	}
	candidates := alas.Candidates(raw)
	if v.mode == "redawn" {
		if p.Token != "" {
			fail(w, 400, "Invalid ALAS credential")
			return
		}
		reply(w, 200, s.redawnConnection(r.Context(), v, candidates, p.Secret, nil))
		return
	}
	if p.Token != "" {
		reply(w, 200, probeRuntime(r.Context(), candidates, "", strings.TrimSpace(p.Token)))
		return
	}
	if v.keyFailed {
		reply(w, 200, M{"ok": false, "state": "token_error"})
		return
	}
	reply(w, 200, probeRuntime(r.Context(), candidates, v.client.Base, v.token))
}

// updateRuntime serializes credential replacement and partial settings changes.
func (s *Server) updateRuntime(w http.ResponseWriter, r *http.Request) bool {
	var p runtimeRequest
	if !p.read(w, r) {
		return false
	}
	s.alasWrite.Lock()
	defer s.alasWrite.Unlock()
	v, e := s.runtimeFor(p.Mode)
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return false
	}
	if p.Clear && v.switching {
		fail(w, 400, "Cannot clear credentials while switching ALAS modes")
		return false
	}
	changes := map[string]string{}
	if p.Mode != "" {
		changes["alas_mode"] = p.Mode
	}
	if p.Enabled != nil {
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
		if n == "" || v.client.IsRedawn() && !alas.RedawnName(n) {
			fail(w, 400, "invalid configuration name")
			return false
		}
		changes["alas_current_config"] = n
	}
	candidates := []string{v.client.Base}
	dest := v.client.Base
	if p.URL != nil {
		raw := strings.TrimSpace(*p.URL)
		if raw == "" {
			raw = alas.DefaultURL
		}
		candidates = alas.Candidates(raw)
		if len(candidates) == 0 {
			if v.mode == "redawn" {
				fail(w, 400, "invalid_url")
			} else {
				fail(w, 400, "Invalid ALAS URL")
			}
			return false
		}
		dest = candidates[0]
	}
	current(r).action = "alas_settings"
	if v.mode == "redawn" {
		// Old clients may still change shared preferences, but must not
		// redirect, clear or replace a native connection implicitly.
		if p.Token != "" || p.Mode == "" && (p.Clear || p.URL != nil) {
			fail(w, 400, "Specify ReDawnUI mode to edit this connection")
			return false
		}
		enabled := v.enabled
		if p.Enabled != nil {
			enabled = *p.Enabled
		}
		if !p.Clear && (p.Secret != nil || enabled && (v.switching || p.Enabled != nil || p.URL != nil)) {
			result := s.redawnConnection(r.Context(), v, candidates, p.Secret, changes)
			if result["ok"] != true {
				state, _ := result["state"].(string)
				fail(w, 400, state)
				return false
			}
			return true
		}
		if p.URL != nil {
			changes["alas_redawn_url"] = dest
		}
		if p.Clear || dest != v.client.Base {
			changes[redawnSecretKey] = ""
			changes["alas_redawn_ready"] = "false"
		}
	} else {
		if p.URL != nil {
			changes["alas_base_url"] = dest
		}
		switch {
		case p.Clear:
			changes["alas_token"] = ""
		case p.Token != "":
			result := s.connectRuntime(r.Context(), candidates, strings.TrimSpace(p.Token), changes)
			if result["ok"] != true {
				fail(w, 400, "ALAS authentication failed")
				return false
			}
			return true
		case dest != v.client.Base && v.gyreSet:
			fail(w, 400, "Enter a token for the new ALAS address")
			return false
		}
	}
	if s.db.Save(changes) != nil {
		fail(w, 503, "ALAS unavailable")
		return false
	}
	return true
}

// boundConfigs returns the persisted names even if a remote instance is offline.
func (s *Server) boundConfigs() ([]string, error) {
	rows, e := s.db.Query("SELECT DISTINCT config_name FROM user_alas_configs ORDER BY config_name")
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
	c := v.activeClient()
	var catalog runtimeCatalog
	if !c.IsRedawn() {
		catalog.names, catalog.ok = c.Catalog(ctx)
		return catalog
	}
	data, _ := c.Do(ctx, "configs", "", "", alas.Payload{"fresh": fresh})
	instances, ok := data["instances"].([]any)
	catalog.names = []string{}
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
	if !v.enabled || n == "" && v.client.IsRedawn() {
		return v.statusRow(n, nil)
	}
	var payload any
	if fresh && v.client.IsRedawn() {
		payload = alas.Payload{"fresh": true}
	}
	data, _ := v.activeClient().Do(ctx, "status", n, "", payload)
	return v.statusRow(n, data)
}

func (v runtimeSettings) statusRow(n string, data M) M {
	out := M{"ok": true, "mode": v.mode, "configured": v.configured(), "checked_at": time.Now().Unix(), "config": n, "status": "disabled", "task": ""}
	if !v.enabled {
		return out
	}
	if n == "" && v.client.IsRedawn() && v.configured() {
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
	if !v.client.IsRedawn() || !v.configured() {
		return v.runtimeStatus(ctx, n)
	}
	if !catalog.ok {
		return M{"ok": false, "mode": v.mode, "configured": true, "checked_at": time.Now().Unix(), "config": n, "status": "unknown", "task": "", "error": "ALAS unavailable"}
	}
	row := catalog.instances[n]
	return v.statusRow(n, M{"status": row["status"], "task": row["currentTask"]})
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
	n := v.name
	if raw := r.URL.Query().Get("config"); raw != "" {
		n = alas.Name(raw)
		if n == "" {
			fail(w, 400, "invalid configuration name")
			return
		}
	}
	bound, e := s.boundConfigs()
	if e != nil {
		fail(w, 503, "ALAS unavailable")
		return
	}
	catalog := v.catalog(r.Context(), r.URL.Query().Get("refresh") == "1")
	if v.client.IsRedawn() && catalog.ok && r.URL.Query().Get("config") == "" {
		n = v.preferredInstance(catalog.names)
	}
	status := v.overviewStatus(r.Context(), n, catalog)
	if catalog.connection != "" {
		status["connection_state"] = catalog.connection
	} else if v.client.IsRedawn() && v.enabled && v.keyFailed {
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
	status["config_statuses"] = s.configStatuses(r.Context(), v, catalog, status, bound, catalog.names)
	status["settings"], status["enabled"], status["token_set"], status["bound_configs"] = v.public(), v.enabled, v.tokenSet(), bound
	if status["error"] == nil {
		status["error"] = ""
	}
	settings := v.public()
	settings["token_key"] = s.db.CurrentKeyStatus()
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
	if !v.activeClient().IsRedawn() {
		fail(w, 400, "Connect ReDawnUI before creating instances")
		return
	}
	u := current(r)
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
		data = p.Data
		current(r).action = "alas_config_save"
		if v.client.IsRedawn() {
			if n != target || p.Revision == "" {
				reply(w, 200, M{"ok": false, "status_code": 409, "error": "Reload this instance before saving"})
				return
			}
			data = alas.Payload{"data": p.Data, "revision": p.Revision}
		}
	}
	if n == "" || target == "" {
		fail(w, 400, "invalid configuration name")
		return
	}
	if data != nil {
		state := v.readStatus(r.Context(), target, true)["status"]
		if state == "running" || v.client.IsRedawn() && state != "stopped" && state != "error" {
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
		value, exists := result["data"]
		if !exists {
			value = result
		}
		out["data"] = value
	} else {
		out["alas"] = v.runtimeStatus(r.Context(), target)
	}
	reply(w, 200, out)
}
