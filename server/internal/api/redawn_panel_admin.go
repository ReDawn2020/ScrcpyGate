package api

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"slices"
	"strings"
)

// The upstream validates native parameters. Gate owns authentication, so a
// browser must never log in again or reconfigure the deployment password.
func (t *redawnTab) adminMethod(method string, params M) bool {
	if t.relayManaged != nil && (method == "instances.create" || method == "instances.delete") {
		field := "source"
		if method == "instances.delete" {
			field = "instance"
		}
		if name, _ := params[field].(string); name != "" && t.relayManaged(name) {
			return false
		}
	}
	if strings.HasPrefix(method, "auth.") {
		return false
	}
	if strings.HasPrefix(method, "settings.") {
		values, _ := params["values"].(M)
		for key := range values {
			if redawnLoginField(key) {
				return false
			}
		}
	}
	p := t.policy
	return method == "events.subscribe" || slices.Contains(p.Admin, method) || slices.Contains(p.Global, method) || slices.Contains(p.Read, method) || slices.Contains(p.Run, method) || slices.Contains(p.Edit, method)
}

func redawnLoginField(key string) bool {
	return strings.EqualFold(key, "Password") || strings.EqualFold(key, "WebuiPassword")
}

// Preserve native JSON (including schema order, large integers and error
// details). Inspect decoded strings so JSON escapes cannot hide an echoed
// password. Never apply the ordinary device/token filter to a media grant.
func (t *redawnTab) adminFrame(data []byte, method string) ([]byte, bool) {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	var out bytes.Buffer
	var copied int64
	for {
		before := dec.InputOffset()
		tok, err := dec.ReadToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
		if tok.Kind() != '"' {
			continue
		}
		text := tok.String()
		kind, n := dec.StackIndex(dec.StackDepth())
		key := kind == '{' && n%2 == 1
		if redawnLoginField(text) && (key || strings.HasSuffix(string(dec.StackPointer()), "/key")) {
			// Remark.Boss.Password belongs to an instance, not the WebUI login.
			// An export is the raw config; other config replies wrap it in values.
			path := string(dec.StackPointer())
			if !(key && (method == "config.export" && path == "/result/Remark/Boss/Password" ||
				path == "/result/values/Remark/Boss/Password" && slices.Contains([]string{"config.get", "config.patch", "instances.create", "fleetTraining.reset"}, method))) {
				return nil, false
			}
		}
		if t.secret == "" || !strings.Contains(text, t.secret) {
			continue
		}
		path := string(dec.StackPointer())
		if dec.StackDepth() == 1 && (key || path == "/id" || path == "/type" || path == "/topic") {
			continue
		}
		if method == "background.access" && !key && path == "/result/token" && text != t.secret {
			continue
		}
		// Short passwords commonly occur in protocol names and UI labels.
		if !t.mask {
			diagnostic := strings.HasSuffix(path, "/text") || strings.HasSuffix(path, "/message") || redawnLogCredential.MatchString(text)
			if key || text != t.secret && !diagnostic {
				continue
			}
		}
		if key || method == "config.export" {
			return nil, false
		}
		end := dec.InputOffset()
		start := before + int64(bytes.IndexByte(data[before:end], '"'))
		out.Write(data[copied:start])
		out.WriteString(`"[redacted]"`)
		copied = end
	}
	if copied == 0 {
		return data, true
	}
	out.Write(data[copied:])
	return out.Bytes(), true
}
