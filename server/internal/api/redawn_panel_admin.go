package api

import (
	"encoding/json/v2"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
)

// These additional methods are admin-only, not a general deployment API.
// Their selectors differ from those of the single-instance RPCs.
func (t *redawnTab) adminMethod(method string, params M) bool {
	switch method {
	case "instances.importable", "settings.get":
		return len(params) == 0
	case "instances.create":
		if !t.allowedInstance(params["name"]) || params["source"] != nil && params["import_file"] != nil {
			return false
		}
		for key, value := range params {
			switch key {
			case "name", "source", "import_file":
				if value != nil && !t.allowedInstance(value) {
					return false
				}
			case "emulator":
				if value == nil {
					continue
				}
				emulator, _ := value.(M)
				if len(emulator) != 3 {
					return false
				}
				for _, field := range []string{"serial", "package_name", "server_name"} {
					if text, ok := emulator[field].(string); !ok || utf8.RuneCountInString(text) > 256 {
						return false
					}
				}
			default:
				return false
			}
		}
		return true
	case "instances.importConfig":
		content, _ := params["content"].(string)
		var values M
		return len(params) == 2 && t.allowedInstance(params["name"]) && len(content) <= 8<<20 &&
			json.Unmarshal([]byte(content), &values) == nil && t.safeDocument(values, false, 0)
	case "instances.delete":
		revision, _ := params["revision"].(string)
		return len(params) == 2 && t.allowedInstance(params["instance"]) && revision != "" && utf8.RuneCountInString(revision) <= 128
	case "config.export":
		return len(params) == 1 && t.allowedInstance(params["instance"])
	case "startup.set":
		if !t.allowedInstance(params["instance"]) || params["enabled"] == nil && params["remember"] == nil {
			return false
		}
		for key, value := range params {
			if key == "instance" {
				continue
			}
			if _, ok := value.(bool); key != "enabled" && key != "remember" || value != nil && !ok {
				return false
			}
		}
		return true
	case "settings.patch", "settings.ocrPatch":
		values, _ := params["values"].(M)
		if len(params) != 1 || len(values) == 0 {
			return false
		}
		for field, value := range values {
			if !redawnSettingAllowed(method, field) || value == nil || !redawnScalar(value) {
				return false
			}
			if n, ok := value.(float64); ok && n != math.Trunc(n) {
				return false
			}
		}
		return true
	}
	return false
}

// Native imports and exports are task -> group -> fields, not Config envelopes.
// Refuse an unsafe export as a whole instead of silently altering the backup.
func (t *redawnTab) safeDocument(value any, exporting bool, depth int) bool {
	if depth > 64 {
		return false
	}
	if fields, ok := value.(M); ok {
		if fields == nil {
			return false
		}
		for key, inner := range fields {
			if t.privatePath(key) || exporting && t.mask && strings.Contains(key, t.secret) || !t.safeDocument(inner, exporting, depth+1) {
				return false
			}
		}
		return true
	}
	if depth < 3 {
		return false
	}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if !t.safeDocument(item, exporting, depth+1) {
				return false
			}
		}
	case string:
		return !exporting || !t.mask || !strings.Contains(v, t.secret)
	}
	return true
}

// Keep this list aligned with SettingsService._GROUPS, not a key prefix.
func redawnSettingGroup(field string) string {
	switch field {
	case "Language", "Theme", "DpiScaling":
		return "Webui"
	case "DiscordRichPresence":
		return "Misc"
	case "UseOcrServer", "StartOcrServer", "OcrServerPort", "OcrClientAddress", "OcrCpuAffinity",
		"OcrBackend", "OcrDevice", "OcrWindowsMlVendorEp", "OcrModelVersionEnglish", "OcrModelVersionChinese",
		"OcrModelVersionJapanese", "OcrModelVersionTraditionalChinese":
		return "Ocr"
	}
	return ""
}

func redawnSettingAllowed(method, field string) bool {
	group := redawnSettingGroup(field)
	return group != "" && (method != "settings.ocrPatch" || group == "Ocr")
}

// Rebuild both levels of metadata: the upstream also returns Remote controls,
// SSH destinations, tunnel state and fields that may expand in future versions.
func redawnSettings(obj M) M {
	groups := []any{}
	rows, _ := obj["groups"].([]any)
	for _, row := range rows {
		group, _ := row.(M)
		name, _ := group["key"].(string)
		fields := []any{}
		items, _ := group["fields"].([]any)
		for _, item := range items {
			field, _ := item.(M)
			key, _ := field["key"].(string)
			if name == "" || redawnSettingGroup(key) != name || !redawnScalar(field["value"]) {
				continue
			}
			options := []any{}
			choices, _ := field["options"].([]any)
			for _, choice := range choices {
				if _, ok := choice.(string); ok {
					options = append(options, choice)
				}
			}
			kind, _ := field["type"].(string)
			label, _ := field["label"].(string)
			help, _ := field["help"].(string)
			fields = append(fields, M{"key": key, "type": kind, "label": label, "help": help, "value": field["value"], "options": options})
		}
		if len(fields) > 0 {
			label, _ := group["label"].(string)
			groups = append(groups, M{"key": name, "label": label, "fields": fields})
		}
	}
	notice, _ := obj["notice"].(string)
	demo, _ := obj["demo"].(bool)
	result := M{"groups": groups, "notice": notice, "demo": demo, "ocr": nil}
	if status, ok := obj["ocr"].(M); ok && redawnScalar(status["port"]) {
		state, _ := status["state"].(string)
		result["ocr"] = M{"state": state, "port": status["port"]}
	}
	return result
}

func redawnImports(value any) (any, bool) {
	rows, ok := value.([]any)
	imports := make([]any, 0, len(rows))
	for _, row := range rows {
		item, _ := row.(M)
		name, _ := item["name"].(string)
		modified, valid := item["modified"].(float64)
		if valid && alas.RedawnName(name) {
			imports = append(imports, M{"name": name, "modified": modified})
		}
	}
	return imports, ok
}
