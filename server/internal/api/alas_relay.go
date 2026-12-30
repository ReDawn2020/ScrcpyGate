package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
	"go.yaml.in/yaml/v3"
)

const relayURL = "alas_relay_url"

// relayRecord contains only public state and fingerprints. The previous field and token are sealed separately.
type relayRecord struct {
	Name      string `json:"name"`
	Base      string `json:"base"`
	State     string `json:"state"`
	TokenHash string `json:"token_hash,omitempty"`
	Revision  string `json:"revision,omitempty"`
	CheckQQ   bool   `json:"check_qq,omitempty"`
	bound     bool
}

type relayBackup struct {
	Previous string
	Desired  string
}

// relayPlan merges shared bindings once and retains unbound instances until restoration finishes.
func (s *Server) relayPlan(base string) (map[string]relayRecord, error) {
	records := map[string]relayRecord{}
	if base != "" {
		names, err := s.boundConfigs()
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			records[strings.ToLower(name)] = relayRecord{Name: name, bound: true}
		}
	}
	rows, err := s.db.Query("SELECT value FROM settings WHERE key GLOB 'alas_relay:*'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var record relayRecord
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &record); err != nil {
			return nil, err
		}
		key := strings.ToLower(record.Name)
		record.bound = records[key].Name != ""
		records[key] = record
	}
	return records, rows.Err()
}

// relaySettings lists current bindings and outstanding restores without exposing credentials.
func (s *Server) relaySettings() (M, error) {
	base := s.db.Setting(relayURL, "")
	origin := base
	if origin == "" {
		origin = s.cfg.String("PUBLIC_BASE_URL", "")
	}
	records, err := s.relayPlan(base)
	if err != nil {
		return nil, err
	}
	items := map[string]M{}
	for key, record := range records {
		state := record.State
		if state == "" {
			state = "pending"
		} else if !record.bound {
			if record.TokenHash == "" && !record.CheckQQ {
				continue
			}
			if state != "missing" && state != "unavailable" {
				state = "restoring"
			}
		}
		items[key] = M{"name": record.Name, "state": state, "revision": record.Revision}
	}
	return M{"enabled": base != "", "origin": origin, "items": items}, nil
}

// alasRelay accepts only a gateway origin and a revision-specific confirmation for a manual field.
func (s *Server) alasRelay(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		if err := s.reviewRelays(r.Context()); err != nil {
			fail(w, 503, "无法核对 ALAS 通知配置，请检查连接后重试")
			return
		}
	}
	if r.Method == http.MethodPut {
		var p struct {
			Enabled  bool   `json:"enabled"`
			Origin   string `json:"origin"`
			Forget   string `json:"forget"`
			Replace  string `json:"replace"`
			Revision string `json:"revision"`
		}
		if !body(w, r, &p) {
			return
		}
		s.alasWrite.Lock()
		defer s.alasWrite.Unlock()
		s.relayMu.Lock()
		defer s.relayMu.Unlock()
		v, err := s.runtimeSettings()
		if p.Enabled && (err != nil || !v.configured() || s.db.CurrentKeyStatus()["valid"] != true) {
			fail(w, 409, "ALAS unavailable")
			return
		}
		origin := ""
		if p.Enabled {
			u, err := url.Parse(strings.TrimSpace(p.Origin))
			if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(p.Origin, "?#") || u.RawPath != "" || strings.HasSuffix(u.Host, ":") || u.Path != "" && u.Path != "/" || u.Scheme != "https" && u.Scheme != "http" {
				fail(w, 400, "invalid gateway origin")
				return
			}
			origin = u.Scheme + "://" + u.Host
		}
		previous := s.db.Setting(relayURL, "")
		if origin != "" && previous != origin {
			var managed bool
			if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM settings WHERE key GLOB 'alas_relay:*')").Scan(&managed); err != nil || managed {
				fail(w, 409, relayBusyMessage)
				return
			}
		}
		if p.Forget != "" {
			if p.Enabled || previous != "" || p.Replace != "" || !v.configured() || !alas.RedawnName(p.Forget) || !s.forgetMissingRelay(r.Context(), v, p.Forget) {
				fail(w, 409, "请先关闭转发，并确认实例已从 ALAS 删除")
				return
			}
		} else if p.Replace != "" {
			name := alas.Name(p.Replace)
			key := "alas_relay:" + strings.ToLower(name)
			var record relayRecord
			if !alas.RedawnName(name) || origin == "" || origin != previous || json.Unmarshal([]byte(s.db.Setting(key, "")), &record) != nil ||
				record.State != "manual" || record.Revision == "" || record.Revision != p.Revision {
				fail(w, 409, "refresh ALAS notification settings")
				return
			}
			record.State = "replace"
			raw, _ := json.Marshal(record)
			if s.db.Save(map[string]string{key: string(raw)}) != nil {
				fail(w, 503, "ALAS relay unavailable")
				return
			}
		} else if s.db.Save(map[string]string{relayURL: origin}) != nil {
			fail(w, 503, "ALAS relay unavailable")
			return
		}
		if origin == "" {
			if _, err := s.db.Exec("DELETE FROM settings WHERE key GLOB 'alas_relay:*' AND json_extract(value,'$.token_hash') IS NULL AND json_extract(value,'$.check_qq') IS NULL"); err != nil {
				fail(w, 503, "ALAS relay unavailable")
				return
			}
		}
		current(r).action = "alas_relay_update"
		s.wakeRelay()
	}
	data, err := s.relaySettings()
	if err != nil {
		fail(w, 503, "ALAS relay unavailable")
		return
	}
	reply(w, 200, data)
}

// wakeRelay coalesces changes while the existing ALAS monitor is busy.
func (s *Server) wakeRelay() {
	select {
	case s.relayWake <- struct{}{}:
	default:
	}
}

const relayBusyMessage = "请先关闭通知转发，待实例恢复原配置后再更改 ALAS 连接"

// Also check native admin RPCs before they copy a credential or remove a pending restore.
func (s *Server) relayManaged(name string) bool {
	var managed bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM settings WHERE key=?)", "alas_relay_backup:"+strings.ToLower(alas.Name(name))).Scan(&managed)
	return err != nil || managed
}

// Connection changes hold alasWrite while checking this state.
func (s *Server) relayBusy() bool {
	var managed bool
	err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM settings WHERE key GLOB 'alas_relay:*' OR key GLOB 'alas_relay_backup:*' OR key=? AND value<>'')", relayURL).Scan(&managed)
	return err != nil || managed
}

// Monitor the journal separately from scheduler and health checks. A settled
// installation needs only local reads, even if the native WebUI is offline.
func (s *Server) monitorRelays(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	s.wakeRelay()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.relayWake:
		case <-ticker.C:
		}
		if !s.relayBusy() {
			continue
		}
		v, err := s.runtimeSettings()
		if err == nil && v.configured() {
			s.syncRelays(ctx, v)
		}
	}
}

// Get one fresh catalog for pending instances. The native patch rechecks
// the scheduler on its own connection just before changing a field.
func (s *Server) syncRelays(ctx context.Context, v runtimeSettings) {
	if !v.configured() {
		return
	}
	origin := s.db.Setting(relayURL, "")
	records, err := s.relayPlan(origin)
	if err != nil {
		return
	}
	var catalog *runtimeCatalog
	for key, record := range records {
		if ctx.Err() != nil {
			return
		}
		if record.Base != "" && record.Base != v.base || record.bound && (record.State == "active" || record.State == "manual") {
			continue
		}
		if catalog == nil && (record.bound || record.TokenHash != "" || record.CheckQQ) {
			snapshot := v.catalog(ctx, true)
			catalog = &snapshot
		}
		s.relayMu.Lock()
		var fresh relayRecord
		raw := s.db.Setting("alas_relay:"+key, "")
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &fresh)
		}
		fresh.bound = record.bound
		if (raw == "" && record.State == "" || fresh == record) && origin == s.db.Setting(relayURL, "") {
			record.Base = v.base
			s.syncRelay(ctx, v, record, origin, catalog)
		}
		s.relayMu.Unlock()
	}
}

// syncRelay journals the original field before the first callback, allowing recovery after an interrupted write.
func (s *Server) syncRelay(ctx context.Context, v runtimeSettings, record relayRecord, origin string, catalog *runtimeCatalog) {
	desired := record.bound
	name := record.Name
	key := strings.ToLower(name)
	stateKey, backupKey := "alas_relay:"+key, "alas_relay_backup:"+key
	save := func(state string) bool {
		if record.State == state && state != "manual" {
			return true
		}
		record.State = state
		raw, _ := json.Marshal(record)
		return s.db.Save(map[string]string{stateKey: string(raw)}) == nil
	}
	clear := func() {
		_, _ = s.db.Exec("DELETE FROM settings WHERE key IN (?,?)", stateKey, backupKey)
	}
	if !desired && record.TokenHash == "" && !record.CheckQQ {
		clear()
		return
	}
	client := v.activeClient()
	allowed := func() bool {
		fresh, err := s.runtimeSettings()
		if err != nil || fresh.activeClient() != client || s.db.Setting(relayURL, "") != origin {
			return false
		}
		var bound bool
		err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM user_alas_configs WHERE config_key=? UNION SELECT 1 FROM device_alas_configs WHERE config_key=?)", key, key).Scan(&bound)
		return err == nil && desired == (origin != "" && bound)
	}
	if !allowed() {
		return
	}
	if catalog != nil && catalog.ok && catalog.instances[name] == nil && !desired {
		save("missing")
		return
	}
	if catalog == nil || !catalog.ok || catalog.instances[name] == nil {
		if record.State != "replace" {
			save("unavailable")
		}
		return
	}
	status := catalog.instances[name]["status"]
	if status != "stopped" && status != "error" {
		if record.State != "replace" {
			save("waiting")
		}
		return
	}
	block, current := pushBlock(ctx, client, name)
	raw, ok := block["OnePushConfig"].(string)
	if !ok {
		if record.State != "replace" {
			save("unavailable")
		}
		return
	}
	patch := func(target string) bool {
		data := alas.Payload{"expected": raw, "value": target, "require_stopped": true}
		result, _ := client.Authorized(ctx, "onepush", name, "", data, allowed)
		return result != nil
	}
	if record.CheckQQ {
		if s.staleRecipient(name, raw) {
			if patch("provider: null") {
				clear()
				s.wakeRelay()
			}
			return
		}
		record.CheckQQ = false
		if !desired {
			clear()
			return
		}
	}
	var backup relayBackup
	if record.TokenHash != "" {
		sealed := s.db.Setting(backupKey, "")
		value, err := s.db.Unseal("r1:", sealed)
		if err != nil || json.Unmarshal([]byte(value), &backup) != nil {
			save("unavailable")
			return
		}
		if raw != backup.Desired && raw != backup.Previous {
			clear()
			return
		}
		if !desired && raw == backup.Previous && !s.staleRecipient(name, raw) {
			clear()
			return
		}
		if desired && raw == backup.Desired {
			save("active")
			return
		}
	} else {
		revision := storage.Digest(raw)
		if record.State == "replace" && revision != record.Revision || current != "" && current != "provider: null" && record.State != "replace" {
			record.Revision = revision
			save("manual")
			return
		}
	}
	if record.TokenHash == "" {
		token := storage.Token(32)
		config, err := yaml.Marshal(M{"provider": "custom", "url": origin + relayPath, "method": "post", "data": M{"token": token}})
		if err != nil {
			return
		}
		backup = relayBackup{Previous: raw, Desired: strings.TrimSpace(string(config))}
		encoded, _ := json.Marshal(backup)
		sealed, err := s.db.Seal("r1:", string(encoded))
		if err != nil {
			save("unavailable")
			return
		}
		record.TokenHash = storage.Digest(token)
		record.Revision = ""
		record.State = "pending"
		payload, _ := json.Marshal(record)
		if s.db.Save(map[string]string{backupKey: sealed, stateKey: string(payload)}) != nil {
			return
		}
	}
	target, state := backup.Desired, "pending"
	if !desired {
		target, state = backup.Previous, "restoring"
		if s.staleRecipient(name, backup.Previous) {
			target = "provider: null"
		}
	}
	if record.State != state && !save(state) {
		return
	}
	if !patch(target) {
		return
	}
	if desired {
		save("active")
	} else {
		clear()
	}
}

// On explicit refresh, check settled fields without rewriting a native edit.
func (s *Server) reviewRelays(ctx context.Context) error {
	origin := s.db.Setting(relayURL, "")
	if origin == "" {
		s.wakeRelay()
		return nil
	}
	v, err := s.runtimeSettings()
	if err != nil || !v.configured() {
		return errRelayDenied
	}
	records, err := s.relayPlan(origin)
	if err != nil {
		return err
	}
	for key, record := range records {
		if !record.bound || record.Base != v.base || record.State != "active" && record.State != "manual" {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k := "alas_relay:" + key
		before := s.db.Setting(k, "")
		var fresh relayRecord
		if json.Unmarshal([]byte(before), &fresh) != nil {
			continue
		}
		fresh.bound = true
		if fresh != record {
			continue
		}
		block, _ := pushBlock(ctx, v.client, record.Name)
		raw, ok := block["OnePushConfig"].(string)
		if !ok {
			return errRelayDenied
		}
		if record.State == "active" {
			clear, err := s.db.Unseal("r1:", s.db.Setting("alas_relay_backup:"+key, ""))
			var backup relayBackup
			if err != nil || json.Unmarshal([]byte(clear), &backup) != nil {
				return errRelayDenied
			}
			if raw == backup.Desired {
				continue
			}
		}
		revision := storage.Digest(raw)
		if revision == record.Revision {
			continue
		}
		s.relayMu.Lock()
		err = s.preserveNativeEdit(k, before, record, revision)
		s.relayMu.Unlock()
		if err != nil {
			return err
		}
	}
	s.wakeRelay()
	return nil
}

func (s *Server) preserveNativeEdit(key, before string, record relayRecord, revision string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	record.TokenHash, record.State, record.Revision = "", "manual", revision
	raw, _ := json.Marshal(record)
	res, err := tx.Exec("UPDATE settings SET value=? WHERE key=? AND value=?", string(raw), key, before)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil
	}
	if _, err = tx.Exec("DELETE FROM settings WHERE key=?", "alas_relay_backup:"+strings.ToLower(record.Name)); err != nil {
		return err
	}
	return tx.Commit()
}

// A successful fresh catalog and explicit confirmation are both required.
// Connection errors and transient timeouts must never discard a backup.
func (s *Server) forgetMissingRelay(ctx context.Context, v runtimeSettings, name string) bool {
	key := strings.ToLower(name)
	var rec relayRecord
	if json.Unmarshal([]byte(s.db.Setting("alas_relay:"+key, "")), &rec) != nil || rec.State != "missing" || rec.Name != name || rec.Base != v.base {
		return false
	}
	catalog := v.catalog(ctx, true)
	if !catalog.ok {
		return false
	}
	for _, n := range catalog.names {
		if strings.EqualFold(n, name) {
			return false
		}
	}
	_, err := s.db.Exec("DELETE FROM settings WHERE key IN (?,?)", "alas_relay:"+key, "alas_relay_backup:"+key)
	return err == nil
}
