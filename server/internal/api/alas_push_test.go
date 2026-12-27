package api

import (
	"strings"
	"sync"
	"testing"
)

// TestAlasTemplate checks that only OnePushConfig is patched, secrets stay remote and manual edits survive cleanup.
func TestAlasTemplate(t *testing.T) {
	s, db := fixture(t)
	sid, csrf := adminSession(t, s)
	addViewer(t, s)
	var lock sync.Mutex
	saved := "  provider: null\n"
	writes := 0
	state := "stopped"
	clearTemplate, conflict := false, false
	setupRedawn(t, s, func(method string, params M) any {
		lock.Lock()
		defer lock.Unlock()
		switch method {
		case "instances.list":
			if clearTemplate {
				if err := db.Save(map[string]string{templateKey: "{}"}); err != nil {
					t.Error(err)
				}
			}
			return []M{{"name": "demo", "status": state}}
		case "config.get":
			raw := saved
			switch params["instance"] {
			case "source":
				raw = "provider: gocqhttp\nsecret: do-not-store\nparams:\n  user_id: 10"
			case "demo":
			default:
				t.Error("unexpected instance", params["instance"])
			}
			values := M{"Identifier": int64(9007199254740993), "Alas": M{"Error": M{"OnePushConfig": raw}}}
			return M{"instance": params["instance"], "revision": "current", "values": values}
		case "config.patch":
			changes, _ := params["changes"].([]any)
			if params["instance"] != "demo" || len(params) != 2 || len(changes) != 1 {
				t.Error("expected just one scoped patch")
				return nil
			}
			change, _ := changes[0].(M)
			value, ok := change["value"].(string)
			if !ok || len(change) != 3 || change["path"] != "Alas.Error.OnePushConfig" || change["expected"] != saved {
				t.Error("patch did not preserve the exact expected value or field scope")
				return nil
			}
			if conflict {
				return nativeRPCError("CONFLICT")
			}
			writes++
			saved = value
			return M{"instance": "demo"}
		default:
			t.Error("unexpected template RPC", method)
			return nil
		}
	})
	if _, e := db.Exec("UPDATE users SET qq='123456' WHERE username='viewer'"); e != nil {
		t.Fatal(e)
	}
	const path = "/api/admin/push/alas-template"
	const binding = "/api/admin/alas/permissions"
	put := func(path, data string, code int) string {
		t.Helper()
		w := call(s, "PUT", path, data, sid, csrf)
		if w.Code != code || strings.Contains(w.Body.String(), "do-not-store") {
			t.Fatal(w.Code, w.Body)
		}
		return w.Body.String()
	}
	put(path, `{"config_name":"source","recipient_field":"params.none"}`, 400)
	put(path, `{"config_name":"source","recipient_field":"params.user_id"}`, 200)
	if strings.Contains(db.Setting("alas_push_template", ""), "do-not-store") {
		t.Fatal("template secret persisted")
	}
	const bind = `{"username":"viewer","config_name":"demo","can_run":true}`
	const remove = `{"username":"viewer","config_name":"demo","enabled":false}`
	if !strings.Contains(put(binding, bind, 200), "applied") {
		t.Fatal("not applied")
	}
	lock.Lock()
	ok := strings.Contains(saved, "user_id: 123456") && writes == 1
	lock.Unlock()
	if !ok {
		t.Fatal("numeric recipient")
	}
	put(binding, remove, 200)
	lock.Lock()
	ok = saved == "provider: null" && writes == 2
	state = "running"
	lock.Unlock()
	if !ok {
		t.Fatal("managed cleanup")
	}
	if !strings.Contains(put(binding, bind, 200), "runtime_rejected") {
		t.Fatal("accepted write to running instance")
	}
	lock.Lock()
	state, conflict = "error", true
	lock.Unlock()
	if result := s.syncTemplate(t.Context(), "viewer", "demo", false); result["reason"] != "runtime_rejected" || db.Setting("alas_push_managed:demo", "") != "" {
		t.Fatal("conflicting patch was marked as applied", result)
	}
	lock.Lock()
	conflict = false
	lock.Unlock()
	if !strings.Contains(put(binding, bind, 200), "applied") {
		t.Fatal("did not apply after conflict resolved")
	}
	lock.Lock()
	clearTemplate = true
	lock.Unlock()
	if result := s.syncTemplate(t.Context(), "viewer", "demo", false); result["reason"] != "binding_changed" {
		t.Fatal("cleared template was still applied", result)
	}
	lock.Lock()
	saved = "provider: custom\nname: user"
	lock.Unlock()
	if !strings.Contains(put(binding, remove, 200), "manual_config_preserved") {
		t.Fatal("manual config lost")
	}
	lock.Lock()
	defer lock.Unlock()
	if writes != 3 {
		t.Fatal("unexpected write")
	}
}
