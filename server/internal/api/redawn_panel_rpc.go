package api

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
)

type redawnPolicy struct {
	Global         []string `json:"global"`
	Read           []string `json:"read"`
	Run            []string `json:"run"`
	Edit           []string `json:"edit"`
	Admin          []string `json:"admin"`
	Hidden         []string `json:"hidden"`
	DefaultVisible []string `json:"defaultVisible"`
}

func (s *Server) redawnPanelPolicy() (redawnPolicy, error) {
	var policy redawnPolicy
	raw, err := os.ReadFile(filepath.Join(s.root, "static", "shared", "redawn-policy.json"))
	if err != nil {
		return policy, err
	}
	if json.Unmarshal(raw, &policy, json.RejectUnknownMembers(true)) != nil || len(policy.DefaultVisible) == 0 || len(policy.Global) == 0 || len(policy.Admin) == 0 {
		return redawnPolicy{}, errors.New("invalid ReDawnUI panel policy")
	}
	known := make(map[string]bool, len(policy.DefaultVisible)+len(policy.Hidden))
	for _, list := range [][]string{policy.DefaultVisible, policy.Hidden} {
		for _, task := range list {
			if !redawnTaskID(task) || known[task] {
				return redawnPolicy{}, errors.New("invalid ReDawnUI task baseline")
			}
			known[task] = true
		}
	}
	return policy, nil
}

// A tab can have requests in flight for several instances. Never take the
// method, selector or permissions from a response supplied by the upstream.
type redawnCall struct {
	method   string
	instance string
}

type redawnTab struct {
	*alas.Panel
	policy     redawnPolicy
	rules      redawnTaskRules
	hiddenLogs map[string]bool
	pending    map[string]redawnCall
	secret     string
	mask       bool
	invalidate func()
}

func (s *Server) redawnBridge(p *alas.Panel, v runtimeSettings, rules redawnTaskRules) (panelBridge, error) {
	policy, err := s.redawnPanelPolicy()
	if err != nil {
		return panelBridge{}, err
	}
	c := v.activeClient()
	tab := &redawnTab{
		Panel: p, policy: policy, rules: rules, pending: make(map[string]redawnCall),
		secret: v.token, mask: utf8.RuneCountInString(v.token) >= 8, invalidate: c.InvalidateInstances,
	}
	if !p.Admin {
		tab.hiddenLogs = make(map[string]bool)
		for _, name := range rules.HiddenKeys() {
			tab.hiddenLogs[strings.ToLower(name)] = true
		}
	}
	return panelBridge{
		open: c.OpenPanel, request: tab.request, response: tab.response,
		// The server has already consumed the session and any auth.login exchange.
		session: []byte(`{"v":1,"type":"event","seq":1,"topic":"session","data":{"authRequired":false}}`),
	}, nil
}

func redawnReply(id string, result any) M {
	return M{"v": 1, "type": "response", "id": id, "ok": true, "result": result}
}

// Keep actionable error codes, not diagnostics (which may contain upstream secrets,
// submitted data, paths, or the names of other instances).
func redawnError(id, code string) M {
	message := "ALAS request failed"
	switch code {
	case "FORBIDDEN":
		message = "Panel operation denied"
	case "CONFLICT":
		message = "ALAS state changed; refresh and retry"
	case "INVALID_REQUEST", "INVALID_PARAMS", "INVALID_TASK", "NOT_FOUND", "READ_ONLY", "INSTANCE_RUNNING", "RUNTIME_DISABLED", "RUNTIME_NOT_READY", "START_FAILED", "STOP_FAILED", "STATISTICS_UNAVAILABLE", "UNSUPPORTED_SERVER", "UNAUTHORIZED":
	default:
		code = "INTERNAL_ERROR"
	}
	return M{"v": 1, "type": "response", "id": id, "ok": false, "error": M{"code": code, "message": message}}
}

func redawnJSON(data M) ([]byte, bool) {
	// Ordinary maps have stable output. Schema objects write their own key order.
	raw, err := json.Marshal(data, json.Deterministic(true))
	return raw, err == nil
}

// json/v2 rejects duplicate object names, including escaped duplicates. Forward
// only the exact checked request; do not turn unknown RPC methods into a tunnel.
func (t *redawnTab) request(data []byte) ([]byte, bool) {
	var req struct {
		Version int    `json:"v"`
		Type    string `json:"type"`
		ID      string `json:"id"`
		Method  string `json:"method"`
		Params  M      `json:"params"`
	}
	req.Params = M{} // Optional on v1 requests without arguments; null is invalid.
	if json.Unmarshal(data, &req, json.RejectUnknownMembers(true)) != nil || req.Version != 1 || req.Type != "request" ||
		req.ID == "" || utf8.RuneCountInString(req.ID) > 100 || req.Method == "" || len(req.Method) > 80 || req.Params == nil || t.pending[req.ID].method != "" {
		return nil, false
	}
	id, method, params := req.ID, req.Method, req.Params
	deny := func() ([]byte, bool) { return redawnJSON(redawnError(id, "FORBIDDEN")) }
	if method == "events.subscribe" {
		if !t.subscription(params) {
			return deny()
		}
	} else if t.Admin && slices.Contains(t.policy.Admin, method) {
		if !t.adminMethod(method, params) {
			return deny()
		}
	} else if result, local := redawnLocal(method); local {
		// Even a preferences.get with initial values can write the deployment's
		// shared preferences. Do not pass it (or a media access request) through.
		if !redawnGlobalParams(method, params) {
			return deny()
		}
		return redawnJSON(redawnReply(id, result))
	} else if slices.Contains(t.policy.Global, method) {
		if !redawnGlobalParams(method, params) {
			return deny()
		}
	} else if !t.allowedInstance(params["instance"]) || !t.instanceMethod(method, params) {
		return deny()
	}
	if len(t.pending) >= 128 {
		return nil, false
	}
	instance, _ := params["instance"].(string)
	if method == "instances.create" || method == "instances.importConfig" {
		instance, _ = params["name"].(string)
	}
	t.pending[id] = redawnCall{method: method, instance: instance}
	return nil, true
}

func redawnGlobalParams(method string, params M) bool {
	switch method {
	case "schema.get":
		if len(params) == 1 {
			switch params["language"] {
			case "zh-CN", "en-US", "ja-JP", "zh-TW", "zh-CN-neko":
				return true
			}
		}
	case "search.content":
		query, _ := params["query"].(string)
		return len(params) == 1 && query != "" && utf8.RuneCountInString(query) <= 64
	case "preferences.get", "preferences.patch":
		key := "initial"
		if method == "preferences.patch" {
			key = "values"
		}
		_, ok := params[key].(M)
		return len(params) == 0 || len(params) == 1 && ok
	}
	return len(params) == 0
}

func redawnLocal(method string) (any, bool) {
	switch method {
	case "system.ping":
		return M{"pong": true}, true
	case "settings.get":
		return M{"groups": []any{}, "notice": "", "demo": false}, true
	case "preferences.get", "preferences.patch":
		return M{"revision": 0, "values": M{}}, true
	case "background.access":
		return M{"token": ""}, true
	case "background.gallery.list":
		return []any{}, true
	}
	return nil, false
}

func (t *redawnTab) allowedInstance(value any) bool {
	name, _ := value.(string)
	return alas.RedawnName(name) && (t.Admin || name == t.Name)
}

func (t *redawnTab) subscription(params M) bool {
	topics, ok := params["topics"].([]any)
	if !ok || len(topics) > 4 || params["instance"] != nil && !t.allowedInstance(params["instance"]) {
		return false
	}
	for k := range params {
		if k != "topics" && k != "instance" {
			return false
		}
	}
	seen := map[string]bool{}
	for _, item := range topics {
		topic, _ := item.(string)
		if seen[topic] {
			return false
		}
		seen[topic] = true
		switch topic {
		case "instances": // The client bootstraps with instance:null before the list arrives.
		case "overview", "statistics", "logs":
			if params["instance"] == nil || topic == "statistics" && !t.visibleTask("StorageStatistics") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (t *redawnTab) instanceMethod(method string, params M) bool {
	if !slices.Contains(t.policy.Read, method) && !((t.Admin || t.Run) && slices.Contains(t.policy.Run, method)) && !((t.Admin || t.Edit) && slices.Contains(t.policy.Edit, method)) {
		return false
	}
	// These native pages also expose dedicated RPCs outside config.patch.
	switch section, _, _ := strings.Cut(method, "."); section {
	case "statistics":
		if !t.visibleTask("StorageStatistics") {
			return false
		}
	case "dock", "mind", "fleetTech", "fleetTraining":
		if !t.visibleTask("FleetInfo") || section == "dock" && !t.visibleTask("DockScan") {
			return false
		}
	}
	if method == "config.patch" {
		return t.configPatch(params)
	}
	if slices.Contains(t.policy.Run, method) {
		if method != "tasks.run" {
			return len(params) == 1
		}
		if len(params) != 2 {
			return false
		}
	}
	if method == "tasks.run" || params["task"] != nil {
		task, _ := params["task"].(string)
		return len(task) <= 100 && t.visibleTask(task)
	}
	return true
}

var redawnKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

func (t *redawnTab) visibleTask(value any) bool {
	name, _ := value.(string)
	return redawnTaskID(name) && (t.Admin || t.rules.Visible(name))
}

// Task visibility and private fields are independent. In particular, allowing
// Alas must not grant access to a device, emulator path or push credentials.
func (t *redawnTab) privateField(key string) bool {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
	switch key {
	case "password", "passwd", "pwd", "webuipassword", "token", "secret", "apikey", "apitoken", "accesstoken", "refreshtoken", "authorization", "cookie", "sessionid", "privatekey", "bearer", "sshuser", "sshserver", "sshexecutable", "enableremoteaccess":
		return true
	case "serial", "emulator", "emulatorinfo", "adbserial", "deviceaddress", "deviceid", "onepushconfig":
		return !t.Admin
	}
	return false
}

func (t *redawnTab) allowedPath(path string) bool {
	parts := strings.Split(path, ".")
	if len(parts) != 3 || !t.visibleTask(parts[0]) {
		return false
	}
	for _, part := range parts {
		if !redawnKey.MatchString(part) || t.privateField(part) {
			return false
		}
	}
	return true
}

func redawnScalar(value any) bool {
	switch value.(type) {
	case nil, bool, string, float64:
		return true
	}
	return false
}

// A few fields refer to other tasks rather than arbitrary strings. The same
// check must apply to defaults, readbacks, new values and optimistic guards.
func (t *redawnTab) allowedReference(field string, value any) bool {
	switch field {
	case "Scheduler.Command", "TaskBalancer.TaskCall":
		return t.visibleTask(value)
	case "PublicEmotion.Tasks":
		if value == nil {
			return true
		}
		list, ok := value.(string)
		if !ok {
			return false
		}
		for part := range strings.SplitSeq(list, ",") {
			if task := strings.TrimSpace(part); task != "" && !t.visibleTask(task) {
				return false
			}
		}
	}
	return true
}

// A mixed patch is atomic: never drop a forbidden change and forward the rest.
// The native "run now" shortcut is a NextRun write, not a tasks.run RPC.
func (t *redawnTab) configPatch(params M) bool {
	changes, ok := params["changes"].([]any)
	if !ok || len(changes) == 0 || len(changes) > 4096 {
		return false
	}
	for k := range params {
		if k != "instance" && k != "revision" && k != "changes" {
			return false
		}
	}
	revision, _ := params["revision"].(string)
	if params["revision"] != nil && (revision == "" || utf8.RuneCountInString(revision) > 128) {
		return false
	}
	seen := make(map[string]bool, len(changes))
	for _, item := range changes {
		change, _ := item.(M)
		path, _ := change["path"].(string)
		value, present := change["value"]
		expected, checked := change["expected"]
		if !t.Admin && revision == "" && !checked || !present || len(path) > 256 || seen[path] {
			return false
		}
		for k := range change {
			if k != "path" && k != "value" && k != "expected" {
				return false
			}
		}
		seen[path] = true
		if !t.allowedPath(path) || !t.Admin && !t.Run && strings.HasSuffix(strings.ToLower(path), ".nextrun") {
			return false
		}
		if t.Admin {
			// State resets may carry objects or arrays. Still reject embedded
			// credentials, and leave field-specific validation to ReDawnUI.
			if !t.safeDocument(value, false, 3) || !t.safeDocument(expected, false, 3) {
				return false
			}
		} else {
			_, field, _ := strings.Cut(path, ".")
			if !redawnScalar(value) || !redawnScalar(expected) || field == "Scheduler.Command" ||
				!t.allowedReference(field, value) || checked && !t.allowedReference(field, expected) {
				return false
			}
		}
	}
	return true
}
