package alas

import (
	"strings"
	"sync/atomic"
	"testing"
)

func TestTinyDroidStop(t *testing.T) {
	id := strings.Repeat("ab", 32)
	var stops atomic.Int32
	c := nativeFixture(t, "local fixture", func(method string, p Payload) any {
		target := Payload{"name": "demo", "path": "local", "serial": "box:5555", "id": id, "running": true}
		switch method {
		case "instances.list":
			return []Payload{{"name": "Demo", "status": "running", "serial": "box:5555"},
				{"name": "Other", "status": "running", "serial": "box:5555"}}
		case "config.get":
			return Payload{"instance": "Demo", "values": Payload{"Alas": Payload{
				"Emulator":     Payload{"Serial": "box:5555"},
				"EmulatorInfo": Payload{"Emulator": "TinyDroid", "name": "demo", "path": "local"},
			}}}
		case "tinydroid.probe":
			return Payload{"changed": false, "target": target, "power_only": true}
		case "tinydroid.control":
			if len(p) != 5 || p["power_only"] != true || p["instance"] != "Demo" || p["id"] != id || p["serial"] != "box:5555" || p["action"] != "stop" {
				t.Error("wrong stop target")
			}
			target["running"] = false
			if stops.Add(1) == 1 {
				target["id"] = strings.Repeat("0", 64)
			}
			return Payload{"target": target}
		default:
			t.Error("unexpected RPC", method)
			return nil
		}
	})
	for i, tc := range []struct {
		action  string
		status  int
		running bool
		stops   int32
	}{{"start", 200, true, 0}, {"stop", 502, false, 1}, {"stop", 200, false, 2}} {
		running, code := c.DevicePower(t.Context(), "Demo", "box:5555", tc.action, func() bool { return true })
		if code != tc.status || running != tc.running || stops.Load() != tc.stops {
			t.Fatalf("step %d: status %d, running %v, stops %d", i, code, running, stops.Load())
		}
	}
}
