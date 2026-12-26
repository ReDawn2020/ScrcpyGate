package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Rebuild envelopes so neither an unrequested response, a new upstream event
// type, nor metadata from the server-side login can reach the browser.
func (t *redawnTab) response(data []byte) ([]byte, bool) {
	var msg struct {
		Version int            `json:"v"`
		Type    string         `json:"type"`
		ID      string         `json:"id"`
		OK      bool           `json:"ok"`
		Result  jsontext.Value `json:"result"`
		Error   M              `json:"error"`
		Seq     int            `json:"seq"`
		Topic   string         `json:"topic"`
		Data    any            `json:"data"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Version != 1 {
		return nil, false
	}
	switch msg.Type {
	case "event":
		if msg.Seq < 1 {
			return nil, true
		}
		value, ok := t.event(msg.Topic, msg.Data, msg.Seq)
		if !ok {
			return nil, true
		}
		return redawnJSON(M{"v": 1, "type": "event", "seq": msg.Seq, "topic": msg.Topic, "data": t.project(value, "", 0)})
	case "response":
		method, pending := t.pending[msg.ID]
		if !pending {
			return nil, true
		}
		delete(t.pending, msg.ID)
		if !msg.OK {
			code, _ := msg.Error["code"].(string)
			return redawnJSON(redawnError(msg.ID, code))
		}
		if t.invalidate != nil && (slices.Contains(t.policy.Run, method) || slices.Contains(t.policy.Edit, method)) {
			t.invalidate()
		}
		var value any
		var opts []json.Options
		if method == "schema.get" {
			opts = append(opts, redawnSchemaOrder)
		}
		if json.Unmarshal(msg.Result, &value, opts...) != nil {
			return redawnJSON(redawnError(msg.ID, "INTERNAL_ERROR"))
		}
		result, ok := t.result(method, value)
		if !ok {
			return redawnJSON(redawnError(msg.ID, "INTERNAL_ERROR"))
		}
		return redawnJSON(redawnReply(msg.ID, t.project(result, "", 0)))
	}
	return nil, false
}

func (t *redawnTab) event(topic string, value any, seq int) (any, bool) {
	if topic == "instances" {
		return t.instances(value)
	}
	obj, _ := value.(M)
	if obj["instance"] != t.Name {
		return nil, false
	}
	switch topic {
	case "overview", "logs":
		return t.result(topic+".get", obj)
	case "statistics":
		// The native revision embeds metadata about the shared database.
		return M{"instance": t.Name, "revision": strconv.Itoa(seq)}, true
	case "subscription.error":
		switch obj["topic"] {
		case "instances", "overview", "logs", "statistics":
			return M{"instance": t.Name, "topic": obj["topic"], "code": "INTERNAL_ERROR", "message": "Snapshot unavailable"}, true
		}
	}
	return nil, false
}

func (t *redawnTab) instances(value any) (any, bool) {
	rows, ok := value.([]any)
	for _, row := range rows {
		instance, _ := row.(M)
		if instance["name"] != t.Name {
			continue
		}
		result := M{"name": t.Name}
		for _, key := range []string{"status", "region", "server", "currentTask", "serial"} {
			text, ok := instance[key].(string)
			if !ok || key == "serial" && !t.Admin || key == "currentTask" && t.hidden(text) {
				continue
			}
			result[key] = text
		}
		return []any{result}, true
	}
	return []any{}, ok
}

func (t *redawnTab) result(method string, value any) (any, bool) {
	if method == "instances.list" {
		return t.instances(value)
	}
	obj := redawnFields(value)
	if obj == nil {
		return nil, false
	}
	if method == "events.subscribe" {
		return obj, t.subscription(obj)
	}
	if instance, present := obj["instance"]; present && instance != t.Name {
		return nil, false
	}
	switch method {
	case "startup.get":
		enabled, _ := obj["enabled"].(bool)
		remember, _ := obj["remember"].(bool)
		return M{"enabled": enabled, "remember": remember}, true
	case "schema.get", "search.content", "mind.catalog", "mind.import", "mind.recognize", "fleetTech.catalog":
		// These contracts contain no instance field. The latter four still
		// require an exact instance match on the corresponding request.
	default:
		if obj["instance"] != t.Name {
			return nil, false
		}
	}
	if method == "logs.get" {
		return t.logs(obj), true
	}
	return value, true
}

// Normal users cannot see hidden task definitions, even via a dotted option
// key, translations, search results, or a scheduler/statistics snapshot.
// Only interpret names as tasks in task lists: "alas" is a valid instance.
func (t *redawnTab) project(value any, parent string, depth int) any {
	if depth > 64 {
		return nil
	}
	switch v := value.(type) {
	case redawnSchemaObject:
		t.project(v.fields, parent, depth)
	case M:
		for key, inner := range v {
			// schema.menu.Alas and translations.Menu.Alas identify a group,
			// not the task. General and Restart still belong to this group.
			if t.mask && strings.Contains(key, t.secret) || parent != "menu" && parent != "Menu" && t.hiddenPath(key) {
				delete(v, key)
				continue
			}
			v[key] = t.project(inner, key, depth+1)
		}
	case []any:
		visible := v[:0]
		for _, item := range v {
			if !t.Admin {
				row := redawnFields(item)
				task, _ := row["task"].(string)
				key, _ := row["key"].(string)
				name, _ := row["name"].(string)
				if row == nil {
					name, _ = item.(string)
				}
				if t.hiddenPath(task) || t.hiddenPath(key) || parent == "tasks" && t.hiddenPath(name) {
					continue
				}
			}
			visible = append(visible, t.project(item, parent, depth+1))
		}
		return visible
	case string:
		if (parent == "currentTask" || parent == "task") && t.hiddenPath(v) {
			return nil
		}
		// Redact echoed credentials in user content, not protocol keys or RPC
		// IDs. Short secrets would match arbitrary UI strings and version IDs.
		if t.mask {
			v = strings.ReplaceAll(v, t.secret, "[redacted]")
		}
		if !t.Admin && strings.ContainsAny(v, ".:-") {
			v = redawnDevice.ReplaceAllString(v, "[device]")
		}
		return v
	}
	return value
}

func (t *redawnTab) hiddenPath(key string) bool {
	if !t.Admin {
		for segment := range strings.SplitSeq(key, ".") {
			if t.hidden(segment) {
				return true
			}
		}
	}
	return false
}

var (
	redawnDevice        = regexp.MustCompile(`(?i)(?:\b(?:\d{1,3}\.){3}\d{1,3}\b|\[[0-9a-f]*:[:0-9a-f]+\]|\blocalhost)(?::\d{1,5})?|\bemulator-\d+\b`)
	redawnLogDevice     = regexp.MustCompile(`(?i)\badb\b|serial|emulator|模拟器|序列号|\b[a-z][a-z0-9.-]{0,252}:\d{2,5}\b`)
	redawnLogCredential = regexp.MustCompile(`(?i)password|passwd|token|secret|authorization|cookie|\bbearer\b|api[_ -]?key|密码|口令|令牌`)
	redawnLogAssignment = regexp.MustCompile(`(?i)(?:pwd|csrf|session[_-]?id|sid|private[_-]?key|database[_-]?url|connection[_-]?string|address|endpoint|device(?:[_-]?(?:id|address))?)["']?\s*[:=]|\bbasic\s+[a-z0-9._~+/=-]+|\b(?:https?|wss?)://[^/\s?#'"]+@`)
	redawnLogANSI       = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\))`)
	redawnLogControls   = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\x{200b}-\x{200f}\x{202a}-\x{202e}\x{2060}-\x{2064}\x{2066}-\x{2069}\x{feff}]`)
	redawnLogQuery      = regexp.MustCompile(`\?[^\s'"]*`)
	redawnLogWord       = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_]*`)
)

func (t *redawnTab) logText(text string) string {
	const limit, suffix = 16384, "...[truncated]"
	if !t.Admin {
		// Bound the work (including the word list) on a single oversized entry.
		if len(text) > limit*2 {
			return "[redacted]"
		}
		text = redawnLogANSI.ReplaceAllString(text, "")
		text = redawnLogControls.ReplaceAllString(text, " ")
	}
	if redawnLogCredential.MatchString(text) || t.secret != "" && strings.Contains(text, t.secret) {
		return "[redacted]"
	}
	if t.Admin {
		return text
	}
	if redawnLogDevice.MatchString(text) || redawnDevice.MatchString(text) || redawnLogAssignment.MatchString(text) {
		return "[redacted]"
	}
	for _, word := range redawnLogWord.FindAllString(text, -1) {
		if t.hidden(word) {
			return "[redacted]"
		}
	}
	text = redawnLogQuery.ReplaceAllString(text, "?<redacted>")
	if len(text) > limit {
		if runes := []rune(text); len(runes) > limit {
			return string(runes[:limit-len(suffix)]) + suffix
		}
	}
	return text
}

func (t *redawnTab) logs(obj M) M {
	rows, _ := obj["entries"].([]any)
	entries := make([]any, 0, len(rows))
	for _, row := range rows {
		entry, _ := row.(M)
		text, ok := entry["text"].(string)
		if !ok {
			continue
		}
		id, _ := entry["id"].(float64)
		level, _ := entry["level"].(string)
		entries = append(entries, M{"id": id, "level": level, "text": t.logText(text)})
	}
	cursor, _ := obj["cursor"].(float64)
	reset, _ := obj["reset"].(bool)
	return M{"instance": t.Name, "cursor": cursor, "reset": reset, "entries": entries}
}
