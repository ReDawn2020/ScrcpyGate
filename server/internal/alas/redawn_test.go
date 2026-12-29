package alas

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Exercise the real upgrade and the v1 wire format, not an alternate HTTP API.
func nativeFixture(t *testing.T, secret string, handle func(string, Payload) any) Client {
	t.Helper()
	t.Setenv("ALAS_ALLOWED_CIDRS", "127.0.0.0/8,::1/128")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			t.Error("credentials must not be sent in HTTP requests")
		}
		for _, values := range r.Header {
			if secret != "" && slices.Contains(values, secret) {
				t.Error("credential in HTTP headers")
			}
		}
		switch r.URL.Path {
		case "/healthz":
			w.Write([]byte(`{"ok":true,"ui":"ReDawnUI"}`))
			return
		case "/api/v1/ws":
		default:
			t.Error("unexpected endpoint")
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error("upgrade failed")
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		authed := secret == ""
		wsjson.Write(ctx, conn, Payload{"v": 1, "type": "event", "topic": "session", "data": Payload{"authRequired": !authed}})
		for {
			var req Payload
			if wsjson.Read(ctx, conn, &req) != nil {
				return
			}
			params, ok := req["params"].(Payload)
			if !ok || req["v"] != float64(1) || req["type"] != "request" || textField(req, "id") == "" {
				t.Error("invalid request envelope")
				return
			}
			resp := Payload{"v": 1, "type": "response", "id": req["id"], "ok": true}
			if !authed {
				if req["method"] != "auth.login" {
					t.Error("missing login")
					return
				}
				authed = params["password"] == secret
				if !authed {
					resp["ok"], resp["error"] = false, Payload{"code": "UNAUTHORIZED", "message": secret}
				} else {
					resp["result"] = Payload{"authenticated": true}
				}
			} else {
				wsjson.Write(ctx, conn, Payload{"v": 1, "type": "event", "topic": "language", "data": Payload{}})
				resp["result"] = handle(textField(req, "method"), params)
			}
			if wsjson.Write(ctx, conn, resp) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewRedawnClient(srv.URL, secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.InvalidateInstances)
	return c
}

func TestLauncherDiagnosticBoundary(t *testing.T) {
	for _, origin := range []string{"http://localhost:22267", "http://127.0.0.1:22267", "http://[::1]:22267"} {
		if !localLauncher(origin, true) || localLauncher(origin, false) {
			t.Fatal("launcher status needs both a loopback host and a loopback peer")
		}
	}
	if localLauncher("http://remote.example:22267", true) || localLauncher("http://192.168.0.1:22267", true) {
		t.Fatal("DNS and LAN addresses are not direct launcher endpoints")
	}
	c := nativeFixture(t, "", func(method string, _ Payload) any {
		if method != "instances.list" {
			t.Error("unexpected RPC on an older WebUI", method)
		}
		return []any{}
	})
	out := c.Diagnose(t.Context())
	if out["state"] != "connected" || out["runtime_enabled"] != nil || out["launcher_connected"] != nil {
		t.Fatal("old WebUI must remain usable without fabricated status", out)
	}
}

func TestRedawnAuthAndRedirect(t *testing.T) {
	const secret = " 测试 条件 "
	c := nativeFixture(t, secret, func(method string, _ Payload) any {
		if method != "instances.list" {
			t.Error("unexpected probe method")
		}
		return []any{}
	})
	for value, state := range map[string]string{secret: "connected", "wrong": "token_invalid", "": "token_missing"} {
		other, err := NewRedawnClient(c.Base, value)
		if err != nil || (other == c) != (value == secret) {
			t.Fatal("bad client identity")
		}
		probe := other.Probe(t.Context())
		out, _ := json.Marshal(probe)
		if probe["state"] != state || probe["auth_required"] != true || strings.Contains(string(out), secret) {
			t.Fatal("unexpected or unsafe probe response", state)
		}
	}
	var redirected atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			http.Redirect(w, r, "/else", 302)
		} else {
			redirected.Store(true)
		}
	}))
	defer srv.Close()
	c, _ = NewRedawnClient(srv.URL, secret)
	if c.Probe(t.Context())["ok"] == true || redirected.Load() {
		t.Fatal("followed a redirect")
	}
}

func TestDashboardSnapshotScope(t *testing.T) {
	c := nativeFixture(t, "", func(string, Payload) any {
		return []Payload{{"name": "甲", "status": "running", "serial": "private"}}
	})
	if _, ok := c.Catalog(t.Context()); !ok {
		t.Fatal("catalog unavailable")
	}
	ago := func(age time.Duration) {
		instanceCache.Lock()
		defer instanceCache.Unlock()
		instanceCache.batch.checked = time.Now().Add(-age)
	}
	ago(60 * time.Second)
	if rows, at := c.DashboardStatuses(); len(rows) != 1 || rows[0]["serial"] != nil || at > time.Now().Unix()-60 {
		t.Fatal("invalid dashboard snapshot")
	}
	other := c
	other.token = "changed"
	if _, at := other.DashboardStatuses(); at != 0 {
		t.Fatal("snapshot crossed credentials")
	}
	ago(90 * time.Second)
	if _, at := c.DashboardStatuses(); at != 0 {
		t.Fatal("expired snapshot returned")
	}
}

func TestRedawnCatalogAndControl(t *testing.T) {
	var lists, starts atomic.Int32
	var running atomic.Bool
	c := nativeFixture(t, "", func(method string, p Payload) any {
		switch method {
		case "instances.list":
			lists.Add(1)
			state := "stopped"
			if running.Load() {
				state = "running"
			}
			return []Payload{{"name": "甲", "status": state, "currentTask": "Exercise", "serial": "auto"}}
		case "scheduler.start":
			starts.Add(1)
			running.Store(true)
		case "scheduler.stop":
			running.Store(false)
			return Payload{"instance": p["instance"], "status": "stopped", "emulator": "private"}
		default:
			t.Error("unexpected native method")
		}
		return Payload{"instance": p["instance"]}
	})
	ctx := t.Context()
	if names, ok := c.Catalog(ctx); !ok || !slices.Equal(names, []string{"甲"}) {
		t.Fatal("catalog unavailable")
	}
	status, code := c.Do(ctx, "status", "甲", "", nil)
	if code != 200 || lists.Load() != 1 || status["task"] != "Exercise" || status["serial"] != nil {
		t.Fatal("status did not share the filtered catalog snapshot")
	}
	if _, code := c.Authorized(ctx, "restart", "甲", "", nil, func() bool { return lists.Load() == 1 }); code != 403 || starts.Load() != 0 {
		t.Fatal("did not recheck authorization after reading the status")
	}
	if _, code := c.Do(ctx, "restart", "甲", "", nil); code != 200 {
		t.Fatal("failed to start stopped instance", code)
	}
	if data, _ := c.Do(ctx, "status", "甲", "", nil); data["status"] != "running" {
		t.Fatal("stale status after start")
	}
	if _, code := c.Do(ctx, "restart", "甲", "", nil); code != 409 || starts.Load() != 1 {
		t.Fatal("restarted a running instance")
	}
	if data, code := c.Do(ctx, "stop", "甲", "", nil); code != 200 || running.Load() || data["status"] != "stopped" || data["emulator"] != nil {
		t.Fatal("stop failed")
	}
}

func TestRedawnConfigWrites(t *testing.T) {
	var patches atomic.Int32
	c := nativeFixture(t, "", func(method string, p Payload) any {
		doc := Payload{"instance": "a", "revision": "r1", "values": Payload{"Alas": Payload{"Error": Payload{"OnePushConfig": " old ", "Count": 1}}}}
		switch method {
		case "config.get":
		case "config.patch":
			patches.Add(1)
			changes, _ := p["changes"].([]any)
			if len(changes) != 1 || p["instance"] != "a" {
				t.Error("not a single field patch")
				return nil
			}
			change := changes[0].(Payload)
			if change["path"] != "Alas.Error.OnePushConfig" || change["value"] != "new" || (p["revision"] != "r1" && change["expected"] != " old ") {
				t.Error("missing field or revision guard")
			}
			doc["revision"] = "r2"
		case "instances.create":
			if len(p) != 2 || p["name"] != "b" || p["source"] != "a" {
				t.Error("invalid copy")
			}
			doc["instance"] = "b"
		default:
			t.Error("unexpected native method")
		}
		return doc
	})
	ctx := t.Context()
	input := Payload{"data": json.RawMessage(`{"Alas":{"Error":{"OnePushConfig":"new","Count":1.0}}}`), "revision": "outdated"}
	if _, code := c.Do(ctx, "config", "a", "a", input); code != 409 {
		t.Fatal("ignored stale revision")
	}
	input["revision"] = "r1"
	if _, code := c.Do(ctx, "config", "a", "b", input); code != 409 {
		t.Fatal("allowed cross-instance save")
	}
	if d, code := c.Do(ctx, "config", "a", "a", input); code != 200 || d["revision"] != "r2" {
		t.Fatal("save failed", code)
	}
	if _, code := c.Do(ctx, "onepush", "a", "", Payload{"expected": " old ", "value": "new"}); code != 200 || patches.Load() != 2 {
		t.Fatal("push patch failed", code)
	}
	if _, code := c.Do(ctx, "create", "b", "", Payload{"source": "a"}); code != 200 {
		t.Fatal("copy failed", code)
	}
	if d, _ := c.Do(ctx, "config-fields", "a", "", nil); d != nil {
		t.Fatal("legacy field API exposed a native configuration")
	}
}
