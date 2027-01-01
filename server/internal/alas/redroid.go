package alas

import (
	"context"
	"regexp"
	"strings"
	"time"
)

var devicePowerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// DevicePower resolves one configured ReDroid on a private, authenticated
// socket. Only the running flag leaves this package. Never retry a mutation.
func (c Client) DevicePower(ctx context.Context, name, address, action string, allowed func() bool) (bool, int) {
	if !RedawnName(name) || address == "" || (action != "check" && action != "start" && action != "stop") {
		return false, 400
	}
	if allowed == nil || !allowed() || strings.HasPrefix(address, "127.0.0.1:") {
		return false, 403
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	conn, err := c.OpenPanel(ctx)
	if err != nil {
		return false, redawnStatus(err)
	}
	defer conn.CloseNow()
	call := func(method string, p Payload) (any, error) { return redawnRequest(ctx, conn, method, p, allowed) }
	result, err := call("instances.list", nil)
	if err != nil {
		return false, redawnStatus(err)
	}
	rows, ok := redawnInstances(result)
	if !ok {
		return false, 502
	}
	matched := false
	for _, row := range rows {
		same := strings.EqualFold(textField(row, "serial"), address)
		if row["name"] == name {
			matched = same
		}
	}
	if !matched {
		return false, 409
	}
	// A probe can fill missing settings. Require a complete explicit binding
	// first, including the saved device identity, even for checks.
	params := Payload{"instance": name}
	result, err = call("config.get", params)
	if err != nil {
		return false, redawnStatus(err)
	}
	doc, _ := result.(Payload)
	values, _ := doc["values"].(Payload)
	settings, _ := values["Alas"].(Payload)
	emu, _ := settings["Emulator"].(Payload)
	info, _ := settings["EmulatorInfo"].(Payload)
	if doc["instance"] != name || !strings.EqualFold(textField(emu, "Serial"), address) ||
		info["Emulator"] != "ReDroid" || textField(info, "name") == "" || textField(info, "path") == "" {
		return false, 409
	}
	result, err = call("redroid.probe", params)
	if err != nil {
		return false, redawnStatus(err)
	}
	probe, _ := result.(Payload)
	target, _ := probe["target"].(Payload)
	id, serial := textField(target, "id"), textField(target, "serial")
	running, valid := target["running"].(bool)
	if !valid || probe["changed"] != false || !devicePowerID.MatchString(id) || !strings.EqualFold(serial, address) ||
		target["name"] != info["name"] || target["path"] != info["path"] {
		return false, 409
	}
	if !allowed() {
		return false, 403
	}
	if action == "check" || running == (action == "start") {
		return running, 200
	}
	defer c.InvalidateInstances()
	command := Payload{"instance": name, "action": action, "id": id, "serial": serial}
	// Older peers reject unknown fields. Never retry a power command.
	if probe["power_only"] == true {
		command["power_only"] = true
	}
	result, err = call("redroid.control", command)
	if err != nil {
		return false, redawnStatus(err)
	}
	response, _ := result.(Payload)
	after, _ := response["target"].(Payload)
	if after["id"] != id || after["serial"] != serial || after["running"] != (action == "start") {
		return false, 502
	}
	return action == "start", 200
}
