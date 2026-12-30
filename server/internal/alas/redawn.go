package alas

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
)

// NewRedawnClient preserves whitespace and Unicode in the auth.login credential.
func NewRedawnClient(raw, secret string) (Client, error) {
	base := NormalizeURL(raw)
	if base == "" || !utf8.ValidString(secret) || utf8.RuneCountInString(secret) > 256 {
		return Client{}, errTarget
	}
	return Client{Base: base, token: secret}, nil
}

// textField accepts only actual string identifiers.
func textField(m Payload, k string) string { v, _ := m[k].(string); return v }

var redawnName = regexp.MustCompile(`^[\p{L}\p{N}_ -]{1,64}$`)
var redawnReserved = regexp.MustCompile(`(?i)^(template|deploy|con|prn|aux|nul|(com|lpt)[1-9])$`)

// RedawnName applies both Gate's filename policy and the native instance rules.
func RedawnName(raw string) bool {
	return Name(raw) == raw && redawnName.MatchString(raw) && !redawnReserved.MatchString(raw)
}

// Never propagate upstream errors, close reasons, or validation details: they
// can echo request parameters, including the login credential and config data.
type redawnError int

// Only the initial session challenge and its matching login reply can produce
// this error. A later RPC refusal must not pause the panel as a bad login.
const ErrRedawnLogin = redawnError(http.StatusUnauthorized)

var errRedawnProtocol = errors.New("invalid ReDawnUI response")

func (e redawnError) Error() string { return http.StatusText(int(e)) }

func redawnStatus(err error) int {
	if err == nil {
		return 200
	}
	if code, ok := err.(redawnError); ok {
		return int(code)
	}
	return 502
}

// Use the same fixed categories for an explicit probe and the admin catalog.
func (c Client) connectionState(err error) string {
	switch err {
	case nil:
		return "connected"
	case ErrRedawnLogin:
		if c.token == "" {
			return "token_missing"
		}
		return "token_invalid"
	case errTarget:
		return "invalid_url"
	case redawnError(403):
		return "unprotected"
	case redawnError(502), redawnError(503):
		return "unreachable"
	default:
		return "invalid_response"
	}
}

func redawnJSON(raw []byte) Payload {
	if !jsontext.Value(raw).IsValid() {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var obj Payload
	if decoder.Decode(&obj) != nil {
		return nil
	}
	return obj
}

func readRedawn(ctx context.Context, conn *websocket.Conn, schema bool) (Payload, error) {
	kind, raw, err := conn.Read(ctx)
	if err != nil {
		return nil, redawnError(502)
	}
	if kind != websocket.MessageText {
		return nil, errRedawnProtocol
	}
	if schema {
		// A map would lose the upstream menu order and materialize every
		// configuration field even when the caller just needs task names.
		var frame struct {
			Version int            `json:"v"`
			Result  jsontext.Value `json:"result"`
			Type    string         `json:"type"`
			ID      string         `json:"id"`
			OK      *bool          `json:"ok"`
			Error   Payload        `json:"error"`
		}
		if jsonv2.Unmarshal(raw, &frame) != nil || frame.Version != 1 {
			return nil, errRedawnProtocol
		}
		msg := Payload{"type": frame.Type, "id": frame.ID, "error": frame.Error}
		if frame.OK != nil {
			msg["ok"] = *frame.OK
		}
		if frame.Result != nil {
			msg["result"] = frame.Result
		}
		return msg, nil
	}
	msg := redawnJSON(raw)
	if msg["v"] != json.Number("1") {
		return nil, errRedawnProtocol
	}
	return msg, nil
}

var redawnSequence atomic.Uint64

func redawnRequest(ctx context.Context, conn *websocket.Conn, method string, params Payload, allowed func() bool) (any, error) {
	if params == nil {
		params = Payload{}
	}
	id := strconv.FormatUint(redawnSequence.Add(1), 10)
	raw, err := json.Marshal(Payload{"v": 1, "type": "request", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, redawnError(400)
	}
	if len(raw) > 8<<20 {
		return nil, redawnError(413)
	}
	if allowed != nil && !allowed() {
		return nil, redawnError(403)
	}
	if ctx.Err() != nil || conn.Write(ctx, websocket.MessageText, raw) != nil {
		return nil, redawnError(502)
	}
	for ctx.Err() == nil {
		msg, err := readRedawn(ctx, conn, method == "schema.get")
		if err != nil {
			return nil, err
		}
		if msg["type"] == "event" && msg["topic"] != "session" { // e.g. a concurrent language/preference change
			continue
		}
		if msg["type"] != "response" || msg["id"] != id {
			return nil, errRedawnProtocol
		}
		result, present := msg["result"]
		if msg["ok"] == true && present {
			return result, nil
		}
		if msg["ok"] != false {
			return nil, errRedawnProtocol
		}
		failure, _ := msg["error"].(Payload)
		switch failure["code"] {
		case "UNAUTHORIZED":
			if method == "auth.login" {
				return nil, ErrRedawnLogin
			}
			return nil, errRedawnProtocol
		case "NOT_FOUND":
			return nil, redawnError(404)
		case "CONFLICT", "INSTANCE_RUNNING":
			return nil, redawnError(409)
		case "INVALID_REQUEST", "INVALID_PARAMS", "INVALID_CONFIG", "READ_ONLY":
			return nil, redawnError(400)
		case "RUNTIME_DISABLED", "RUNTIME_NOT_READY":
			return nil, redawnError(503)
		}
		return nil, errRedawnProtocol
	}
	return nil, redawnError(502)
}

// Keep unverified health metadata out of the public probe result. Only a manual
// admin check can opt into launcher diagnostics, never the catalog or panel.
type probeInfo struct {
	runtime *bool
	local   bool
}

func localLauncher(base string, peerLoopback bool) bool {
	u, err := url.Parse(base)
	return peerLoopback && err == nil && (strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())
}

// openRedawn pins the anonymous health check and WebSocket upgrade to the
// same validated peer. Only a native session challenge can trigger a login.
func (c Client) openRedawn(ctx context.Context, probe Payload, info *probeInfo) (*websocket.Conn, error) {
	if c.Base == "" {
		return nil, errTarget
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tr, err := c.Transport(ctx)
	if err != nil {
		if err == errTarget {
			return nil, errTarget
		}
		return nil, redawnError(502)
	}
	var loopback atomic.Bool
	dial := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err == nil {
			peer, ok := conn.RemoteAddr().(*net.TCPAddr)
			loopback.Store(ok && peer.IP.IsLoopback())
		}
		return conn, err
	}
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/healthz", nil)
	if err != nil {
		return nil, errTarget
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, redawnError(502)
	}
	probe["status_code"] = resp.StatusCode
	body, err := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
	resp.Body.Close()
	health := redawnJSON(body)
	if err != nil {
		return nil, redawnError(502)
	}
	if len(body) > 64<<10 || resp.StatusCode != 200 || health["ok"] != true || health["ui"] != "ReDawnUI" {
		return nil, errRedawnProtocol
	}
	endpoint := "ws" + strings.TrimPrefix(c.Base, "http") + "/api/v1/ws"
	conn, response, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		if response != nil {
			return nil, errRedawnProtocol
		}
		return nil, redawnError(502)
	}
	conn.SetReadLimit(upstreamLimit())
	session, err := readRedawn(ctx, conn, false)
	if err != nil {
		conn.CloseNow()
		return nil, err
	}
	data, _ := session["data"].(Payload)
	required, ok := data["authRequired"].(bool)
	if session["type"] != "event" || session["topic"] != "session" || !ok {
		conn.CloseNow()
		return nil, errRedawnProtocol
	}
	probe["auth_required"] = required
	if info != nil {
		if enabled, ok := health["runtimeEnabled"].(bool); ok {
			info.runtime = &enabled
		}
		info.local = localLauncher(c.Base, loopback.Load())
	}
	switch {
	case !required && !loopback.Load():
		conn.CloseNow()
		return nil, redawnError(403)
	case !required:
		return conn, nil
	case c.token == "":
		conn.CloseNow()
		return nil, ErrRedawnLogin
	}
	result, err := redawnRequest(ctx, conn, "auth.login", Payload{"password": c.token}, nil)
	login, _ := result.(Payload)
	if err != nil || login["authenticated"] != true {
		conn.CloseNow()
		if err != nil {
			return nil, err
		}
		if login["authenticated"] == false {
			return nil, ErrRedawnLogin
		}
		return nil, errRedawnProtocol
	}
	return conn, nil
}

// OpenPanel returns an authenticated upstream socket with the session and
// login frames already consumed. The caller owns the socket.
func (c Client) OpenPanel(ctx context.Context) (*websocket.Conn, error) {
	return c.openRedawn(ctx, Payload{}, nil)
}

// Probe verifies the native session and instance catalog without caching credentials.
func (c Client) Probe(ctx context.Context) Payload {
	return c.probe(ctx, nil)
}

// Diagnose reuses the verified v1 socket. It never opens a launcher control
// channel, returns its capabilities or treats missing optional data as offline.
func (c Client) Diagnose(ctx context.Context) Payload {
	return c.probe(ctx, &probeInfo{})
}

func (c Client) probe(ctx context.Context, info *probeInfo) Payload {
	out := Payload{"base_url": c.Base, "mode": "redawn", "runtime_version": "ReDawnUI", "token_configured": c.token != ""}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := c.openRedawn(ctx, out, info)
	if err == nil {
		defer conn.CloseNow()
		var result any
		result, err = redawnRequest(ctx, conn, "instances.list", nil, nil)
		if _, valid := redawnInstances(result); err == nil && !valid {
			err = errRedawnProtocol
		}
		if err == nil && info != nil && info.runtime != nil {
			out["runtime_enabled"] = *info.runtime
			if info.local {
				short, stop := context.WithTimeout(ctx, 750*time.Millisecond)
				reply, _ := redawnRequest(short, conn, "launcher.status", nil, nil)
				stop()
				status, _ := reply.(Payload)
				if connected, ok := status["connected"].(bool); ok {
					out["launcher_connected"] = connected
				}
			}
		}
	}
	out["ok"], out["state"] = err == nil, c.connectionState(err)
	if out["status_code"] == http.StatusOK {
		out["status_code"] = redawnStatus(err)
	}
	return out
}

// RPC runs one native request on a private connection. Never take the method
// from an untrusted request: panel authorization is handled by its own proxy.
// schema.get returns a jsontext.Value to preserve native menu order.
func (c Client) RPC(ctx context.Context, method string, params Payload) (any, error) {
	switch method {
	case "instances.list", "schema.get", "config.get", "overview.get", "system.ping":
	case "instances.create", "config.patch", "scheduler.start", "scheduler.stop":
		defer c.InvalidateInstances()
	default:
		return nil, redawnError(400)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	conn, err := c.OpenPanel(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.CloseNow()
	return redawnRequest(ctx, conn, method, params, nil)
}

// Gate has one configured upstream, but runtime settings are re-read on every
// request. Coalesce simultaneous catalog/status reads without putting mutable
// state into Client or retaining a previous credential in the cache.
type instanceBatch struct {
	key     [32]byte
	ready   chan struct{}
	checked time.Time
	rows    []Payload
	err     error
}

var instanceCache struct {
	sync.Mutex
	batch *instanceBatch
}

func (c Client) instanceKey() [32]byte { return sha256.Sum256([]byte(c.Base + "\x00" + c.token)) }

// InvalidateInstances is also called by the native panel after a mutation.
// Detaching a pending batch prevents an earlier read from refilling the cache.
func (c Client) InvalidateInstances() {
	instanceCache.Lock()
	defer instanceCache.Unlock()
	if b := instanceCache.batch; b != nil && b.key == c.instanceKey() {
		instanceCache.batch = nil
	}
}

func redawnInstances(result any) ([]Payload, bool) {
	list, ok := result.([]any)
	if !ok {
		return nil, false
	}
	seen := make(map[string]bool, len(list))
	rows := make([]Payload, 0, len(list))
	for _, item := range list {
		row, _ := item.(Payload)
		name := textField(row, "name")
		if name == "" || textField(row, "status") == "" {
			return nil, false
		}
		if RedawnName(name) && !seen[name] {
			seen[name] = true
			rows = append(rows, row)
		}
	}
	return rows, true
}

// DashboardStatuses returns display fields only. Never use this longer window for control or grants.
func (c Client) DashboardStatuses() ([]Payload, int64) {
	instanceCache.Lock()
	b := instanceCache.batch
	if b == nil || b.key != c.instanceKey() || b.checked.IsZero() || time.Since(b.checked) >= 90*time.Second {
		instanceCache.Unlock()
		return nil, 0
	}
	instanceCache.Unlock()
	rows := make([]Payload, 0, len(b.rows))
	for _, row := range b.rows {
		if row["status"] == "starting" || row["status"] == "stopping" {
			return nil, 0
		}
		rows = append(rows, Payload{"name": row["name"], "status": row["status"], "currentTask": textField(row, "currentTask")})
	}
	return rows, b.checked.Unix()
}

func (c Client) instances(ctx context.Context, fresh bool) ([]Payload, error) {
	key := c.instanceKey()
	instanceCache.Lock()
	b := instanceCache.batch
	if !fresh && b != nil && b.key == key && (b.checked.IsZero() || time.Since(b.checked) < time.Second) {
		instanceCache.Unlock()
		select {
		case <-b.ready:
			return b.rows, b.err
		case <-ctx.Done():
			return nil, redawnError(502)
		}
	}
	b = &instanceBatch{key: key, ready: make(chan struct{})}
	instanceCache.batch = b
	instanceCache.Unlock()

	result, err := c.RPC(ctx, "instances.list", nil)
	rows, valid := redawnInstances(result)
	if err == nil && !valid {
		err = errRedawnProtocol
	}
	instanceCache.Lock()
	b.rows, b.err = rows, err
	b.checked = time.Now()
	if err != nil && instanceCache.batch == b {
		instanceCache.batch = nil
	}
	close(b.ready)
	instanceCache.Unlock()
	return rows, err
}

func redawnInstanceStatus(rows []Payload, name string) (Payload, int) {
	for _, row := range rows {
		if row["name"] == name {
			return Payload{"config": name, "status": row["status"], "task": textField(row, "currentTask")}, 200
		}
	}
	return nil, 404
}

// Authorized rechecks the caller's grant before every RPC on this connection.
func (c Client) Authorized(ctx context.Context, op, name, target string, data any, allowed func() bool) (Payload, int) {
	if c.Base == "" || op != "configs" && !RedawnName(name) {
		return nil, 400
	}
	if allowed != nil && !allowed() {
		return nil, 403
	}
	input, _ := data.(Payload)
	switch op {
	case "configs", "status":
		rows, err := c.instances(ctx, input["fresh"] == true)
		if err != nil {
			if op == "configs" {
				return Payload{"connection_state": c.connectionState(err)}, redawnStatus(err)
			}
			return nil, redawnStatus(err)
		}
		if allowed != nil && !allowed() {
			return nil, 403
		}
		if op == "status" {
			return redawnInstanceStatus(rows, name)
		}
		names, list := make([]any, len(rows)), make([]any, len(rows))
		for i, row := range rows {
			names[i], list[i] = row["name"], maps.Clone(row)
		}
		return Payload{"configs": names, "instances": list}, 200
	case "start", "stop", "restart", "onepush", "create":
	case "config":
		// Save and copy are separate operations. A failed save must never
		// leave a partially updated new instance behind.
		if data != nil && (target != name || textField(input, "revision") == "") {
			return nil, 409
		}
	default:
		return nil, 400
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := c.OpenPanel(ctx)
	if err != nil {
		return nil, redawnStatus(err)
	}
	defer conn.CloseNow()
	call := func(method string, params Payload) (any, error) {
		return redawnRequest(ctx, conn, method, params, allowed)
	}
	if op != "config" || data != nil {
		defer c.InvalidateInstances()
	}
	params := Payload{"instance": name}
	var result any
	switch op {
	case "restart":
		// Do not act on a cached status or restart the whole application.
		list, err := call("instances.list", nil)
		if err != nil {
			return nil, redawnStatus(err)
		}
		rows, ok := redawnInstances(list)
		if !ok {
			return nil, 502
		}
		status, code := redawnInstanceStatus(rows, name)
		if code != 200 {
			return nil, code
		}
		if status["status"] != "stopped" && status["status"] != "error" {
			return nil, 409
		}
		op = "start"
		fallthrough
	case "start", "stop":
		result, err = call("scheduler."+op, params)
	case "create":
		params = Payload{"name": name}
		if source, exists := input["source"]; exists && source != "" && source != nil {
			s, ok := source.(string)
			if !ok || !RedawnName(s) {
				return nil, 400
			}
			params["source"] = s
		}
		result, err = call("instances.create", params)
	case "onepush":
		if input["require_stopped"] == true {
			list, err := call("instances.list", nil)
			if err != nil {
				return nil, redawnStatus(err)
			}
			rows, ok := redawnInstances(list)
			if !ok {
				return nil, 502
			}
			state, code := redawnInstanceStatus(rows, name)
			if code != 200 || state["status"] != "stopped" && state["status"] != "error" {
				return nil, 409
			}
		}
		old, exists := input["expected"]
		_, oldString := old.(string)
		value, ok := input["value"].(string)
		if !ok || !exists || (old != nil && !oldString) {
			return nil, 400
		}
		params["changes"] = []Payload{{"path": "Alas.Error.OnePushConfig", "expected": old, "value": value}}
		result, err = call("config.patch", params)
	case "config":
		return redawnConfig(call, name, input)
	}
	if err != nil {
		return nil, redawnStatus(err)
	}
	doc, _ := result.(Payload)
	if doc["instance"] != name {
		return nil, 502
	}
	out := Payload{"ok": true, "config": name}
	// Modern ReDawnUI returns overview data. Keep only the scheduler state,
	// never return the embedded emulator settings or unfiltered task list.
	if op == "start" || op == "stop" {
		if state := textField(doc, "status"); state != "" {
			out["status"] = state
		}
	}
	return out, 200
}

func redawnConfig(call func(string, Payload) (any, error), name string, input Payload) (Payload, int) {
	read := func(method string, params Payload) (Payload, int) {
		result, err := call(method, params)
		if err != nil {
			return nil, redawnStatus(err)
		}
		doc, _ := result.(Payload)
		values, _ := doc["values"].(Payload)
		revision := textField(doc, "revision")
		if doc["instance"] != name || values == nil || revision == "" || len(revision) > 128 {
			return nil, 502
		}
		return Payload{"config": name, "data": values, "revision": revision}, 200
	}
	current, code := read("config.get", Payload{"instance": name})
	if code != 200 || input == nil {
		return current, code
	}
	if input["revision"] != current["revision"] {
		return nil, 409
	}
	// Decode raw admin JSON and in-process maps alike without rounding
	// identifiers, timestamps or other integer fields through float64.
	raw, err := json.Marshal(input["data"])
	if err != nil {
		return nil, 400
	}
	changes, code := configChanges(current["data"].(Payload), redawnJSON(raw))
	if code != 200 {
		return nil, code
	}
	if len(changes) == 0 {
		return current, 200
	}
	return read("config.patch", Payload{"instance": name, "revision": current["revision"], "changes": changes})
}

// Equal JSON numbers may have different spellings after a browser round trip.
// Compare them exactly, without conflating booleans, strings and numbers.
func sameConfigValue(a, b any) bool {
	switch x := a.(type) {
	case Payload:
		y, ok := b.(Payload)
		return ok && maps.EqualFunc(x, y, sameConfigValue)
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, sameConfigValue)
	case json.Number:
		y, ok := b.(json.Number)
		if !ok || x == y {
			return ok
		}
		if len(x) > 128 || len(y) > 128 {
			return false
		}
		n, ok := new(big.Rat).SetString(x.String())
		m, valid := new(big.Rat).SetString(y.String())
		return ok && valid && n.Cmp(m) == 0
	default:
		return a == b
	}
}

// A full editor document must preserve all task/group/field keys. Only
// changed scalar leaves can be represented by the upstream patch protocol.
func configChanges(old, next Payload) ([]Payload, int) {
	changes := []Payload{}
	var visit func(Payload, Payload, string, int) int
	visit = func(before, after Payload, prefix string, depth int) int {
		if before == nil || after == nil || len(before) != len(after) {
			return 400
		}
		for key, prev := range before {
			value, exists := after[key]
			if !exists || key == "" || strings.Contains(key, ".") {
				return 400
			}
			path := prefix + key
			if depth < 2 {
				a, _ := prev.(Payload)
				b, _ := value.(Payload)
				if code := visit(a, b, path+".", depth+1); code != 200 {
					return code
				}
				continue
			}
			if sameConfigValue(prev, value) {
				continue
			}
			for _, v := range []any{prev, value} {
				switch v.(type) {
				case nil, bool, string, json.Number:
				default:
					return 400
				}
			}
			if len(changes) == 4096 {
				return 413
			}
			changes = append(changes, Payload{"path": path, "value": value})
		}
		return 200
	}
	code := visit(old, next, "", 0)
	return changes, code
}
