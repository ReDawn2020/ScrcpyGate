package api

import (
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	redawnRulesPrefix = "redawn_task_rules:"
	redawnTaskLimit   = 4096
)

type redawnRuleLayer struct {
	Revision int64
	Rules    map[string]bool
}

// Defaults enumerate known tasks, not an allow-by-default policy. In particular
// a new native task is hidden until explicitly enabled, with its exact spelling.
type redawnTaskRules struct {
	defaults         map[string]bool
	global, personal redawnRuleLayer
	Revision         string
}

func (r redawnTaskRules) globalVisible(task string) bool {
	if v, ok := r.global.Rules[task]; ok {
		return v
	}
	return r.defaults[task]
}

func (r redawnTaskRules) Visible(task string) bool {
	if v, ok := r.personal.Rules[task]; ok {
		return v
	}
	return r.globalVisible(task)
}

func (r redawnTaskRules) keys(visible bool) []string {
	known := make(map[string]bool, len(r.defaults))
	maps.Copy(known, r.defaults)
	maps.Copy(known, r.global.Rules)
	maps.Copy(known, r.personal.Rules)
	ids := []string{}
	for id, enabled := range known {
		if enabled == visible {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (r redawnTaskRules) HiddenKeys() []string  { return r.keys(false) }
func (r redawnTaskRules) VisibleKeys() []string { return r.keys(true) }

func redawnTaskID(id string) bool {
	return len(id) <= 128 && redawnKey.MatchString(id) && id != "prototype" && id != "constructor"
}

// Decode through an object so that null is not silently accepted as false.
func redawnOverrides(values M) (map[string]bool, bool) {
	if values == nil {
		return nil, false
	}
	out := make(map[string]bool, len(values))
	for id, raw := range values {
		v, ok := raw.(bool)
		if !ok || !redawnTaskID(id) {
			return nil, false
		}
		out[id] = v
	}
	return out, true
}

func redawnRevision(global, personal int64) string {
	return strconv.FormatInt(global, 10) + ":" + strconv.FormatInt(personal, 10)
}

func (s *Server) redawnDefaults() (redawnTaskRules, error) {
	p, err := s.redawnPanelPolicy()
	if err != nil {
		return redawnTaskRules{}, err
	}
	r := redawnTaskRules{defaults: map[string]bool{}, Revision: "0:0"}
	for _, id := range p.Hidden {
		r.defaults[id] = false
	}
	for _, id := range p.DefaultVisible {
		r.defaults[id] = true
	}
	return r, nil
}

// Both layers must come from one SQLite snapshot, including when a global
// edit races the opening of an ordinary user's panel.
func (r *redawnTaskRules) read(db interface {
	Query(string, ...any) (*sql.Rows, error)
}, username string) error {
	rows, err := db.Query("SELECT key,value FROM settings WHERE key IN (?,?)", redawnRulesPrefix, redawnRulesPrefix+username)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err = rows.Scan(&key, &raw); err != nil {
			return err
		}
		var stored struct {
			Version  int   `json:"version"`
			Revision int64 `json:"revision"`
			Rules    M     `json:"rules"`
		}
		if json.Unmarshal(raw, &stored, json.RejectUnknownMembers(true)) != nil || stored.Version != 1 || stored.Revision <= 0 {
			return errors.New("invalid ReDawnUI task settings")
		}
		values, ok := redawnOverrides(stored.Rules)
		if !ok {
			return errors.New("invalid ReDawnUI task overrides")
		}
		layer := &r.global
		if key != redawnRulesPrefix {
			layer = &r.personal
		}
		*layer = redawnRuleLayer{Revision: stored.Revision, Rules: values}
	}
	r.Revision = redawnRevision(r.global.Revision, r.personal.Revision)
	return rows.Err()
}

func (s *Server) loadRedawnRules(username string) (redawnTaskRules, error) {
	r, err := s.redawnDefaults()
	if err == nil && s.db != nil {
		err = r.read(s.db, username)
	}
	return r, err
}

// Socket rechecks only need the two counters. Avoid reading policy files or
// allocating a fresh map of task permissions for every frame.
func (s *Server) redawnRulesCurrent(username, revision string) bool {
	if s.db == nil {
		return revision == "0:0"
	}
	rows, err := s.db.Query(`SELECT key, CASE WHEN json_type(value,'$.version')='integer' AND json_extract(value,'$.version')=1
 AND json_type(value,'$.revision')='integer' AND json_type(value,'$.rules')='object'
 THEN json_extract(value,'$.revision') END FROM settings WHERE key IN (?,?)`, redawnRulesPrefix, redawnRulesPrefix+username)
	if err != nil {
		return false
	}
	defer rows.Close()
	var global, personal int64
	for rows.Next() {
		var key string
		var n int64
		if rows.Scan(&key, &n) != nil || n <= 0 {
			return false
		}
		if key == redawnRulesPrefix {
			global = n
		} else {
			personal = n
		}
	}
	return rows.Err() == nil && revision == redawnRevision(global, personal)
}

func (r *redawnTaskRules) layer(username string) *redawnRuleLayer {
	if username == "" {
		return &r.global
	}
	return &r.personal
}

func (r *redawnTaskRules) save(tx *sql.Tx, username string, known, changes map[string]bool) error {
	layer := r.layer(username)
	if layer.Revision == math.MaxInt64 {
		return errors.New("ReDawnUI revision exhausted")
	}
	// Replace just this schema's keys. A temporarily removed native task may
	// reappear on a later upstream version and must keep its old override.
	for id, v := range layer.Rules {
		if !known[id] {
			changes[id] = v
		}
	}
	layer.Revision++
	layer.Rules = changes
	r.Revision = redawnRevision(r.global.Revision, r.personal.Revision)
	raw, err := json.Marshal(M{"version": 1, "revision": layer.Revision, "rules": changes}, json.Deterministic(true))
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, redawnRulesPrefix+username, string(raw))
	return err
}

type redawnTaskItem struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	DefaultVisible bool   `json:"default_visible"`
	GlobalVisible  bool   `json:"global_visible"`
	Enabled        bool   `json:"enabled"`
	Override       *bool  `json:"override"`
}

type redawnTaskGroup struct {
	ID    string           `json:"id"`
	Label string           `json:"label"`
	Items []redawnTaskItem `json:"items"`
}

func redawnLabel(labels M, id string) string {
	name, _ := redawnFields(labels[id])["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 128 || strings.IndexFunc(name, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
		return id
	}
	return name
}

// Keep native menu order. Never return or cache args, help text, defaults or
// other schema content; for args we only need the keys and the value kinds.
func redawnCatalog(raw jsontext.Value) ([]redawnTaskGroup, map[string]bool) {
	var schema struct {
		Menu         any                       `json:"menu"`
		Args         map[string]jsontext.Value `json:"args"`
		Translations jsontext.Value            `json:"translations"`
	}
	if json.Unmarshal(raw, &schema, redawnSchemaOrder) != nil || schema.Args == nil || len(schema.Args) > redawnTaskLimit {
		return nil, nil
	}
	menu, ok := schema.Menu.(redawnSchemaObject)
	if !ok {
		return nil, nil
	}
	// Labels are optional. Skip non-menu/task translation sections entirely.
	var labels struct {
		Menu any `json:"Menu"`
		Task any `json:"Task"`
	}
	if schema.Translations.Kind() == '{' && json.Unmarshal(schema.Translations, &labels) != nil {
		return nil, nil
	}
	menuLabels, taskLabels := redawnFields(labels.Menu), redawnFields(labels.Task)
	var groups []redawnTaskGroup
	known := map[string]bool{}
	add := func(group *redawnTaskGroup, id string) bool {
		if !redawnTaskID(id) {
			return false
		}
		if !known[id] {
			known[id] = true
			group.Items = append(group.Items, redawnTaskItem{ID: id, Label: redawnLabel(taskLabels, id)})
		}
		return len(known) <= redawnTaskLimit
	}
	for _, groupID := range menu.keys {
		tasks, ok := redawnFields(menu.fields[groupID])["tasks"].([]any)
		if !redawnTaskID(groupID) || !ok {
			return nil, nil
		}
		group := redawnTaskGroup{ID: groupID, Label: redawnLabel(menuLabels, groupID)}
		for _, task := range tasks {
			id, _ := task.(string)
			if !add(&group, id) {
				return nil, nil
			}
		}
		if len(group.Items) > 0 {
			groups = append(groups, group)
		}
	}
	extra := redawnTaskGroup{ID: "_extra", Label: "其他任务"}
	for _, id := range slices.Sorted(maps.Keys(schema.Args)) {
		if schema.Args[id].Kind() != '{' || !add(&extra, id) {
			return nil, nil
		}
	}
	if len(extra.Items) > 0 {
		groups = append(groups, extra)
	}
	return groups, known
}

func redawnTarget(db interface{ QueryRow(string, ...any) *sql.Row }, username string) int {
	if username == "" {
		return 200
	}
	if username == "." || username == ".." || !utf8.ValidString(username) || utf8.RuneCountInString(username) > 64 ||
		strings.ContainsAny(username, "/\\") || strings.IndexFunc(username, func(c rune) bool { return !unicode.IsPrint(c) || unicode.IsSpace(c) }) >= 0 {
		return 400
	}
	var valid bool
	if db.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE username=? AND role='user')", username).Scan(&valid) != nil {
		return 503
	}
	if !valid {
		return 400
	}
	return 200
}

func (s *Server) redawnVisibility(w http.ResponseWriter, r *http.Request) {
	var username, revision string
	var changes map[string]bool
	save := r.Method == "PUT"
	if save {
		var data M
		if !body(w, r, &data) {
			return
		}
		var nameOK, rulesOK bool
		username, nameOK = data["username"].(string)
		revision, _ = data["revision"].(string)
		values, _ := data["rules"].(M)
		changes, rulesOK = redawnOverrides(values)
		if len(data) != 3 || !nameOK || revision == "" || !rulesOK || len(changes) > redawnTaskLimit {
			fail(w, 400, "invalid task visibility")
			return
		}
	} else {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["username"]) > 1 {
			fail(w, 400, "invalid username")
			return
		}
		username = q.Get("username")
	}
	if code := redawnTarget(s.db, username); code != 200 {
		fail(w, code, "invalid task visibility account")
		return
	}
	v, err := s.runtimeSettings()
	if err != nil || !v.activeClient().IsRedawn() {
		fail(w, 503, "ReDawnUI unavailable")
		return
	}
	result, err := v.activeClient().RPC(r.Context(), "schema.get", M{"language": "zh-CN"})
	raw, _ := result.(jsontext.Value)
	groups, known := redawnCatalog(raw)
	if err != nil || len(groups) == 0 {
		fail(w, 502, "ReDawnUI task catalog unavailable")
		return
	}
	for id := range changes {
		if !known[id] {
			fail(w, 400, "unknown task")
			return
		}
	}
	// No database transaction or settings lock is held over a network call.
	// Recheck both the selected endpoint and the target before committing.
	if save {
		s.alasWrite.Lock()
		defer s.alasWrite.Unlock()
	}
	if !s.runtimeAdmin(current(r), v)() {
		fail(w, 409, "ReDawnUI connection changed")
		return
	}
	rules, err := s.redawnDefaults()
	if err != nil {
		fail(w, 503, "task policy unavailable")
		return
	}
	tx, err := s.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: !save})
	if err != nil {
		fail(w, 503, "task visibility unavailable")
		return
	}
	defer tx.Rollback()
	if code := redawnTarget(tx, username); code != 200 {
		fail(w, code, "invalid task visibility account")
		return
	}
	if rules.read(tx, username) != nil {
		fail(w, 503, "task visibility unavailable")
		return
	}
	if save && rules.Revision != revision {
		fail(w, 409, "task visibility changed")
		return
	}
	if save && rules.save(tx, username, known, changes) != nil || tx.Commit() != nil {
		fail(w, 503, "task visibility unavailable")
		return
	}
	if save {
		current(r).action = "alas_redawn_visibility_update"
	}
	overrides := rules.layer(username).Rules
	for _, group := range groups {
		for i := range group.Items {
			item := &group.Items[i]
			item.DefaultVisible = rules.defaults[item.ID]
			item.GlobalVisible = rules.globalVisible(item.ID)
			item.Enabled = rules.Visible(item.ID)
			if value, ok := overrides[item.ID]; ok {
				item.Override = &value
			}
		}
	}
	reply(w, 200, M{"mode": "redawn", "username": username, "revision": rules.Revision, "groups": groups})
}
