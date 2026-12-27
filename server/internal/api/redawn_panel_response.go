package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Both roles require a matching request. Only ordinary tabs need projection.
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
		if msg.Seq < 1 || msg.Topic == "" || msg.Topic == "session" {
			return nil, true
		}
		if t.Admin {
			if msg.Topic == "instances" && t.invalidate != nil {
				t.invalidate()
			}
			frame, _ := t.adminFrame(data, "")
			return frame, true // Drop a sensitive event without closing other pending requests.
		}
		value, ok := t.event(msg.Topic, msg.Data, msg.Seq)
		if !ok {
			return nil, true
		}
		return redawnJSON(M{"v": 1, "type": "event", "seq": msg.Seq, "topic": msg.Topic, "data": t.project(value, 0)})
	case "response":
		call, pending := t.pending[msg.ID]
		if !pending {
			return nil, true
		}
		delete(t.pending, msg.ID)
		method := call.method
		if msg.OK && t.invalidate != nil && (slices.Contains(t.policy.Run, method) || slices.Contains(t.policy.Edit, method) ||
			method == "instances.create" || method == "instances.delete" || method == "instances.importConfig" || method == "startup.set") {
			t.invalidate()
		}
		if t.Admin {
			if !msg.OK {
				method = ""
			}
			if frame, safe := t.adminFrame(data, method); safe {
				return frame, true
			}
			return redawnJSON(redawnError(msg.ID, "FORBIDDEN"))
		}
		if !msg.OK {
			code, _ := msg.Error["code"].(string)
			return redawnJSON(redawnError(msg.ID, code))
		}
		var value any
		var opts []json.Options
		if method == "schema.get" {
			opts = append(opts, redawnSchemaOrder)
		}
		if json.Unmarshal(msg.Result, &value, opts...) != nil {
			return redawnJSON(redawnError(msg.ID, "INTERNAL_ERROR"))
		}
		result, ok := t.result(call, value)
		if !ok {
			return redawnJSON(redawnError(msg.ID, "INTERNAL_ERROR"))
		}
		return redawnJSON(redawnReply(msg.ID, t.project(result, 0)))
	}
	return nil, false
}

func (t *redawnTab) event(topic string, value any, seq int) (any, bool) {
	if topic == "instances" {
		if t.invalidate != nil {
			t.invalidate()
		}
		return t.instances(value)
	}
	obj, _ := value.(M)
	if !t.allowedInstance(obj["instance"]) || (topic == "statistics" || obj["topic"] == "statistics") && !t.visibleTask("StorageStatistics") {
		return nil, false
	}
	instance := obj["instance"].(string)
	switch topic {
	case "overview", "logs":
		return t.result(redawnCall{method: topic + ".get", instance: instance}, obj)
	case "statistics":
		// The native revision embeds metadata about the shared database.
		return M{"instance": instance, "revision": strconv.Itoa(seq)}, true
	case "subscription.error":
		switch obj["topic"] {
		case "instances", "overview", "logs", "statistics":
			return M{"instance": instance, "topic": obj["topic"], "code": "INTERNAL_ERROR", "message": "Snapshot unavailable"}, true
		}
	}
	return nil, false
}

func (t *redawnTab) instances(value any) (any, bool) {
	rows, ok := value.([]any)
	results := []any{}
	for _, row := range rows {
		instance, _ := row.(M)
		if !t.allowedInstance(instance["name"]) {
			continue
		}
		result := M{"name": instance["name"]}
		for _, key := range []string{"status", "region", "server"} {
			if text, ok := instance[key].(string); ok {
				result[key] = text
			}
		}
		if current, exists := instance["currentTask"]; exists {
			result["currentTask"] = nil
			if task, ok := current.(string); ok && t.visibleTask(task) {
				result["currentTask"] = task
			}
		}
		results = append(results, result)
		break
	}
	return results, ok
}

func (t *redawnTab) result(call redawnCall, value any) (any, bool) {
	if call.method == "instances.list" {
		return t.instances(value)
	}
	obj := redawnFields(value)
	if obj == nil {
		return nil, false
	}
	if call.method == "events.subscribe" {
		name, _ := obj["instance"].(string)
		return obj, name == call.instance && t.subscription(obj)
	}
	if instance, present := obj["instance"]; present && instance != call.instance {
		return nil, false
	}
	for _, key := range []string{"currentTask", "task"} {
		if task, ok := obj[key]; ok && !t.visibleTask(task) {
			obj[key] = nil
		}
	}
	switch call.method {
	case "startup.get":
		enabled, _ := obj["enabled"].(bool)
		remember, _ := obj["remember"].(bool)
		return M{"enabled": enabled, "remember": remember}, true
	case "schema.get":
		t.filterSchema(obj)
	case "search.content":
		t.filterSearch(obj)
	case "mind.catalog", "mind.import", "mind.recognize", "fleetTech.catalog":
		// These contracts do not include the requested instance in the reply.
	default:
		if obj["instance"] != call.instance {
			return nil, false
		}
	}
	switch call.method {
	case "logs.get":
		return t.logs(obj), true
	case "config.get", "config.patch", "fleetTraining.reset":
		t.filterConfig(obj)
	case "overview.get", "tasks.run", "statistics.scan", "scheduler.start", "scheduler.stop":
		t.filterTaskRows(obj, "tasks", "name")
		if !t.visibleTask("StorageStatistics") {
			if rows, ok := obj["resources"].([]any); ok {
				obj["resources"] = slices.DeleteFunc(rows, func(row any) bool {
					category := redawnFields(row)["category"]
					return category != nil && category != ""
				})
			}
		}
	case "statistics.report", "statistics.resourceFlows":
		t.filterStatistics(obj)
	}
	return value, true
}

// Apply credential and device privacy to all contracts. Task filtering belongs
// to the individual methods, not this generic walk over arbitrary JSON keys.
func (t *redawnTab) project(value any, depth int) any {
	if depth > 64 {
		return nil
	}
	switch v := value.(type) {
	case redawnSchemaObject:
		t.project(v.fields, depth)
	case M:
		for key, inner := range v {
			if t.mask && strings.Contains(key, t.secret) || t.privatePath(key) {
				delete(v, key)
				continue
			}
			v[key] = t.project(inner, depth+1)
		}
	case []any:
		for i, item := range v {
			v[i] = t.project(item, depth+1)
		}
	case string:
		// Redact echoed credentials in user content, not protocol keys or RPC
		// IDs. Short secrets would match arbitrary UI strings and version IDs.
		if t.mask {
			v = strings.ReplaceAll(v, t.secret, "[redacted]")
		}
		if strings.ContainsAny(v, ".:-") {
			v = redawnDevice.ReplaceAllString(v, "[device]")
		}
		return v
	}
	return value
}

func (t *redawnTab) privatePath(key string) bool {
	for segment := range strings.SplitSeq(key, ".") {
		if t.privateField(segment) {
			return true
		}
	}
	return false
}

var (
	redawnDevice        = regexp.MustCompile(`(?i)(?:\b(?:\d{1,3}\.){3}\d{1,3}\b|\[[0-9a-f]*:[:0-9a-f]+\]|\blocalhost)(?::\d{1,5})?|\bemulator-\d+\b`)
	redawnLogDevice     = regexp.MustCompile(`(?i)\badb\b|serial|emulator|模拟器|序列号|\b[a-z][a-z0-9.-]{0,252}:\d{2,5}\b`)
	redawnLogCredential = regexp.MustCompile(`(?i)password|passwd|\bpwd\b|token|secret|authorization|cookie|\bbearer\b|api[_ -]?key|onepush|private[_ -]?key|session[_ -]?id|密码|口令|令牌`)
	redawnLogAssignment = regexp.MustCompile(`(?i)(?:pwd|csrf|session[_-]?id|sid|private[_-]?key|database[_-]?url|connection[_-]?string|address|endpoint|device(?:[_-]?(?:id|address))?)["']?\s*[:=]|\bbasic\s+[a-z0-9._~+/=-]+|\b(?:https?|wss?)://[^/\s?#'"]+@`)
	redawnLogANSI       = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\))`)
	redawnLogControls   = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\x{200b}-\x{200f}\x{202a}-\x{202e}\x{2060}-\x{2064}\x{2066}-\x{2069}\x{feff}]`)
	redawnLogQuery      = regexp.MustCompile(`\?[^\s'"]*`)
	redawnLogWord       = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_]*`)
	redawnLogTask       = regexp.MustCompile(`(?i)(?:\btask(?:\s+to\s+call)?\b|任务(?:调用)?)[\s:=：\x60'"(\[]*([a-z][a-z0-9_]*)|\b([a-z][a-z0-9_]*)\.[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*\b`)
)

func (t *redawnTab) logText(text string) string {
	const limit, suffix = 16384, "...[truncated]"
	// Bound the work (including the word list) on a single oversized entry.
	if len(text) > limit*2 {
		return "[redacted]"
	}
	text = redawnLogANSI.ReplaceAllString(text, "")
	text = redawnLogControls.ReplaceAllString(text, " ")
	if logSensitive.MatchString(text) || redawnLogCredential.MatchString(text) || t.secret != "" && strings.Contains(text, t.secret) {
		return "[redacted]"
	}
	if redawnLogDevice.MatchString(text) || redawnDevice.MatchString(text) || redawnLogAssignment.MatchString(text) {
		return "[redacted]"
	}
	for _, word := range redawnLogWord.FindAllString(text, -1) {
		if t.hiddenLogs[strings.ToLower(word)] || t.privateField(word) {
			return "[redacted]"
		}
	}
	for _, match := range redawnLogTask.FindAllStringSubmatch(text, -1) {
		if !t.visibleTask(match[1] + match[2]) {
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
		if task, present := entry["task"]; present && !t.visibleTask(task) {
			text = "[redacted]"
		}
		id, _ := entry["id"].(float64)
		level, _ := entry["level"].(string)
		entries = append(entries, M{"id": id, "level": level, "text": t.logText(text)})
	}
	cursor, _ := obj["cursor"].(float64)
	reset, _ := obj["reset"].(bool)
	return M{"instance": obj["instance"], "cursor": cursor, "reset": reset, "entries": entries}
}
