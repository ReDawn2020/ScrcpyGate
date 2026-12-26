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
	Global []string `json:"global"`
	Read   []string `json:"read"`
	Run    []string `json:"run"`
	Edit   []string `json:"edit"`
	Hidden []string `json:"hidden"`
}

// The method associated with an outstanding ID determines the projection of its reply.
// Never take the method or permissions from a response supplied by the upstream.
type redawnTab struct {
	*alas.Panel
	policy     redawnPolicy
	pending    map[string]string
	secret     string
	mask       bool
	invalidate func()
}

func (s *Server) redawnBridge(p *alas.Panel, v runtimeSettings) (panelBridge, error) {
	raw, err := os.ReadFile(filepath.Join(s.root, "static", "shared", "redawn-policy.json"))
	if err != nil {
		return panelBridge{}, err
	}
	c := v.activeClient()
	tab := &redawnTab{Panel: p, pending: make(map[string]string), secret: v.token, mask: utf8.RuneCountInString(v.token) >= 8, invalidate: c.InvalidateInstances}
	if json.Unmarshal(raw, &tab.policy, json.RejectUnknownMembers(true)) != nil || len(tab.policy.Hidden) == 0 || len(tab.policy.Global) == 0 {
		return panelBridge{}, errors.New("invalid ReDawnUI panel policy")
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
		req.ID == "" || utf8.RuneCountInString(req.ID) > 100 || req.Method == "" || len(req.Method) > 80 || req.Params == nil || t.pending[req.ID] != "" {
		return nil, false
	}
	id, method, params := req.ID, req.Method, req.Params
	deny := func() ([]byte, bool) { return redawnJSON(redawnError(id, "FORBIDDEN")) }
	if method == "events.subscribe" {
		if !t.subscription(params) {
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
	} else if params["instance"] != t.Name || !t.instanceMethod(method, params) {
		return deny()
	}
	if len(t.pending) >= 128 {
		return nil, false
	}
	t.pending[id] = method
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

func (t *redawnTab) subscription(params M) bool {
	topics, ok := params["topics"].([]any)
	if !ok || len(topics) > 4 || params["instance"] != nil && params["instance"] != t.Name {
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
			if params["instance"] != t.Name {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (t *redawnTab) instanceMethod(method string, params M) bool {
	if !slices.Contains(t.policy.Read, method) && !(t.Run && slices.Contains(t.policy.Run, method)) && !(t.Edit && slices.Contains(t.policy.Edit, method)) {
		return false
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
		return len(task) <= 100 && redawnKey.MatchString(task) && !t.hidden(task)
	}
	return true
}

var redawnKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

func (t *redawnTab) hidden(key string) bool {
	if t.Admin {
		return false
	}
	for _, name := range t.policy.Hidden {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	switch strings.ToLower(key) {
	case "serial", "emulator", "adbserial", "deviceaddress", "password", "token", "secret", "apikey", "api_key", "accesstoken", "access_token", "authorization":
		return true
	}
	return false
}

func redawnScalar(value any) bool {
	switch value.(type) {
	case nil, bool, string, float64:
		return true
	}
	return false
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
		if revision == "" && !checked || !present || !redawnScalar(value) || !redawnScalar(expected) || len(path) > 256 || seen[path] {
			return false
		}
		for k := range change {
			if k != "path" && k != "value" && k != "expected" {
				return false
			}
		}
		seen[path] = true
		parts := strings.Split(path, ".")
		if len(parts) != 3 || !t.Run && strings.EqualFold(parts[2], "NextRun") {
			return false
		}
		for _, part := range parts {
			if !redawnKey.MatchString(part) || t.hidden(part) {
				return false
			}
		}
	}
	return true
}
