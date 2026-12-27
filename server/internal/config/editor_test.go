package config

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// The embedded schema is the source for both the YAML allowlist and the public editor.
func TestRuntimeSchema(t *testing.T) {
	decoder := json.NewDecoder(bytes.NewReader(editor))
	decoder.DisallowUnknownFields()
	var rows []Field
	if err := decoder.Decode(&rows); err != nil {
		t.Fatal(err)
	}
	areas := map[string]string{
		"sessions": "security", "login": "site", "logs": "logs",
		"encoder": "quality", "adb": "quality", "transport": "quality",
	}
	seen := map[string]bool{}
	for _, f := range rows {
		if f.Name == "" || strings.ContainsAny(f.Name, " \t\r\n") || seen[f.Name] {
			t.Fatalf("invalid or duplicate name %q", f.Name)
		}
		seen[f.Name] = true
		if f.Area == "" || areas[f.Group] != f.Area || strings.TrimSpace(f.ZH) == "" || strings.TrimSpace(f.EN) == "" {
			t.Fatalf("invalid page, group or label for %q", f.Name)
		}
		if f.Source != "" || f.Global != nil {
			t.Fatalf("%s defines deployment-dependent metadata", f.Name)
		}
		switch f.Kind {
		case "bool":
			if f.Rule != nil {
				t.Fatalf("%s: unexpected boolean rule", f.Name)
			}
		case "str":
			switch rule := f.Rule.(type) {
			case float64:
				if rule < 1 || rule != math.Trunc(rule) {
					t.Fatalf("%s: invalid length %v", f.Name, rule)
				}
			case []any:
				for _, value := range rule {
					if _, ok := value.(string); !ok {
						t.Fatalf("%s: invalid choice %v", f.Name, value)
					}
				}
			default:
				t.Fatalf("%s: missing string rule", f.Name)
			}
		case "int", "float":
			bounds, ok := f.Rule.([]any)
			if !ok || len(bounds) != 2 {
				t.Fatalf("%s: expected two bounds", f.Name)
			}
			for _, bound := range bounds {
				n, ok := bound.(float64)
				if !ok || f.Kind == "int" && n != math.Trunc(n) {
					t.Fatalf("%s: invalid bound %v", f.Name, bound)
				}
			}
		default:
			t.Fatalf("%s: unknown type %q", f.Name, f.Kind)
		}
		if !f.Accepts(f.Default) {
			t.Fatalf("%s rejects its default %v", f.Name, f.Default)
		}
	}
	for group := range areas {
		if len(fields[group]) == 0 {
			t.Errorf("missing editor group %q", group)
		}
	}
}
