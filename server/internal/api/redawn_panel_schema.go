package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"strings"
)

// ReDawn renders menu groups and fields in JSON member order. Keep that
// order separately, but only encode values left in the map by project.
type redawnSchemaObject struct {
	keys   []string
	fields M
}

func redawnFields(value any) M {
	if ordered, ok := value.(redawnSchemaObject); ok {
		return ordered.fields
	}
	obj, _ := value.(M)
	return obj
}

// Only schema.get needs ordered objects. json/v2 still decodes scalars and
// arrays, applying this same decoder to every object nested inside an array.
var redawnSchemaOrder = json.WithUnmarshalers(json.UnmarshalFromFunc(func(dec *jsontext.Decoder, out *any) error {
	if dec.PeekKind() != '{' {
		return errors.ErrUnsupported
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	obj := redawnSchemaObject{fields: M{}}
	for dec.PeekKind() != '}' {
		name, err := dec.ReadToken()
		if err != nil {
			return err
		}
		key := name.String()
		var value any
		if err := json.UnmarshalDecode(dec, &value); err != nil {
			return err
		}
		obj.keys = append(obj.keys, key)
		obj.fields[key] = value
	}
	_, err := dec.ReadToken()
	*out = obj
	return err
}))

func (obj redawnSchemaObject) MarshalJSONTo(enc *jsontext.Encoder) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, key := range obj.keys {
		value, visible := obj.fields[key]
		if !visible {
			continue
		}
		if err := enc.WriteToken(jsontext.String(key)); err != nil {
			return err
		}
		if err := json.MarshalEncode(enc, value); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}

// Native lists contain either task IDs or objects with a method-specific
// selector. A name/key outside one of these lists is not a task identifier.
func (t *redawnTab) filterTaskRows(obj M, key, selector string) {
	rows, ok := obj[key].([]any)
	if !ok {
		delete(obj, key)
		return
	}
	obj[key] = slices.DeleteFunc(rows, func(row any) bool {
		if selector != "" {
			row = redawnFields(row)[selector]
		}
		return !t.visibleTask(row)
	})
}

var redawnReferences = []string{"Scheduler.Command", "TaskBalancer.TaskCall", "PublicEmotion.Tasks"}

// Both config.values and schema.args use Task -> Group -> Field. Only the
// first component is a task, even when e.g. a group is named FleetEquipment.
func (t *redawnTab) filterFields(tasks M, schema bool) map[string]bool {
	groups := map[string]bool{}
	for task, raw := range tasks {
		if !t.visibleTask(task) {
			delete(tasks, task)
			continue
		}
		params := redawnFields(raw)
		for group := range params {
			groups[group] = true
		}
		for _, ref := range redawnReferences {
			group, field, _ := strings.Cut(ref, ".")
			fields := redawnFields(params[group])
			item, present := fields[field]
			if !present {
				continue
			}
			if !schema {
				if !t.allowedReference(ref, item) {
					fields[field] = nil
				}
				continue
			}
			meta := redawnFields(item)
			for key, value := range meta {
				switch {
				case key == "value" && !t.allowedReference(ref, value):
					meta[key] = nil
				case key == "option" || strings.HasPrefix(key, "option_"):
					t.filterTaskRows(meta, key, "")
				}
			}
		}
	}
	return groups
}

func (t *redawnTab) filterSchema(obj M) {
	if t.Admin {
		return
	}
	maps.DeleteFunc(obj, func(key string, _ any) bool {
		return key != "menu" && key != "args" && key != "translations"
	})
	menu := redawnFields(obj["menu"])
	for key, raw := range menu {
		group := redawnFields(raw)
		t.filterTaskRows(group, "tasks", "")
		if tasks, _ := group["tasks"].([]any); len(tasks) == 0 {
			delete(menu, key)
		}
	}
	groups := t.filterFields(redawnFields(obj["args"]), true)
	labels := redawnFields(obj["translations"])
	for key, raw := range labels {
		switch key {
		case "Gui":
		case "Menu":
			maps.DeleteFunc(redawnFields(raw), func(group string, _ any) bool { return menu[group] == nil })
		case "Task":
			maps.DeleteFunc(redawnFields(raw), func(task string, _ any) bool { return !t.visibleTask(task) })
		default:
			if !groups[key] {
				delete(labels, key)
			}
		}
	}
	for _, ref := range redawnReferences {
		group, field, _ := strings.Cut(ref, ".")
		text := redawnFields(redawnFields(labels[group])[field])
		// PublicEmotion.Tasks help lists task names in free text.
		maps.DeleteFunc(text, func(key string, _ any) bool {
			return key != "name" && !(key == "help" && group != "PublicEmotion") && !t.visibleTask(key)
		})
	}
}

func (t *redawnTab) filterConfig(obj M) {
	if t.Admin {
		return
	}
	maps.DeleteFunc(obj, func(key string, _ any) bool {
		return key != "instance" && key != "revision" && key != "values" && key != "options"
	})
	t.filterFields(redawnFields(obj["values"]), false)
	options := redawnFields(obj["options"])
	for path := range options {
		if !t.allowedPath(path) {
			delete(options, path)
			continue
		}
		if _, field, _ := strings.Cut(path, "."); slices.Contains(redawnReferences, field) {
			t.filterTaskRows(options, path, "")
		}
	}
}

func (t *redawnTab) filterSearch(obj M) {
	for kind, raw := range obj {
		rows, ok := raw.([]any)
		if !ok || kind != "tasks" && kind != "groups" && kind != "options" {
			delete(obj, kind)
			continue
		}
		obj[kind] = slices.DeleteFunc(rows, func(item any) bool {
			row := redawnFields(item)
			key, ok := row["key"].(string)
			if !ok || t.privatePath(key) {
				return true
			}
			if t.Admin {
				return false
			}
			task, _ := row["task"].(string)
			if !t.visibleTask(task) || kind == "tasks" && key != task {
				return true
			}
			if kind == "options" {
				owner, field, _ := strings.Cut(key, ".")
				if owner != task || !t.allowedPath(key) {
					return true
				}
				if slices.Contains(redawnReferences, field) {
					// Translated labels and option IDs are flattened in a single string.
					row["values"] = ""
					if field == "PublicEmotion.Tasks" {
						row["help"] = ""
					}
				}
			}
			return false
		})
	}
}

func (t *redawnTab) filterStatistics(obj M) {
	t.filterTaskRows(obj, "tasks", "")
	t.filterTaskRows(redawnFields(obj["filters"]), "tasks", "")
	for _, key := range []string{"records", "entries", "flows"} {
		t.filterTaskRows(obj, key, "task")
	}
	series, _ := obj["series"].([]any)
	for _, item := range series {
		t.filterTaskRows(redawnFields(item), "points", "source")
	}
}
