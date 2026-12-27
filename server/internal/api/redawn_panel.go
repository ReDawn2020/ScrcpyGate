package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"golang.org/x/net/html"
)

// redawnPath admits the Vite distribution, not arbitrary SPA routes or API endpoints.
// The second result is true only for resources shared by every instance.
func redawnPath(name string, socket bool) (bool, bool) {
	if socket {
		return name == "api/v1/ws", false
	}
	if name == "" || name == "index.html" {
		return true, false
	}
	if strings.ContainsAny(name, "\\%?#:\x00") || path.Clean("/"+name) != "/"+name {
		return false, false
	}
	ext := strings.ToLower(path.Ext(name))
	root, _, nested := strings.Cut(name, "/")
	if root == "api" {
		const icons = "api/v1/statistics/icons/assets/"
		if strings.HasPrefix(name, icons+"redawn_stats/") || strings.HasPrefix(name, icons+"redawn_statistics_display/") {
			switch ext {
			case ".png", ".webp", ".jpg", ".jpeg":
				return true, true
			}
		}
		return false, false
	}
	if nested && root != "assets" && root != "ship-cards" && root != "setup-illustrations" {
		return false, false
	}
	switch ext {
	case ".js", ".mjs", ".css", ".wasm":
		return root == "assets", root == "assets"
	case ".json":
		return nested, nested
	case ".svg", ".png", ".gif", ".ico", ".jpg", ".jpeg", ".webp", ".woff", ".woff2", ".ttf", ".otf":
		return true, true
	}
	return false, false
}

// Module imports do not inherit the document query. On the isolated origin only,
// a live per-tab cookie can authorize a shared asset, never a document or socket.
func (s *Server) redawnAssetLogin(r *http.Request, u *request) bool {
	if r.Method != "GET" && r.Method != "HEAD" || r.Header.Get("Upgrade") != "" {
		return false
	}
	name, proxy := strings.CutPrefix(r.URL.Path, "/alas/embed/proxy/")
	media := galleryItem.MatchString(name)
	if _, static := redawnPath(name, false); !proxy || (!static && !media) {
		return false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}
	for k := range q {
		switch strings.ToLower(k) {
		case "config", "config_name", "name", "device_id", "sg_ctx", "scrcpygate_context":
			return false
		}
	}
	if s.db.Setting("alas_mode", "") != "redawn" {
		return false
	}
	for _, cookie := range r.Cookies() {
		ctx, ok := strings.CutPrefix(cookie.Name, "scrcpygate_alas_sid_")
		if !ok || ctx == "" || len(ctx) > 64 {
			continue
		}
		v, ok := s.gateway.lookup(cookie.Value, false)
		if ok && v.context == ctx && (!media || v.role == "admin") && s.restoreGateway(u, v) {
			if a, ok := s.panelAccess(u, v.device, v.name); ok && a.Name == v.name {
				return true
			}
		}
	}
	return false
}

// redawnHTML preserves every original byte, including relative module URLs.
// encoding/json escapes HTML delimiters and JavaScript line separators in selectors.
func (s *Server) redawnHTML(p *alas.Panel, body []byte, rules redawnTaskRules) ([]byte, error) {
	script, err := os.ReadFile(filepath.Join(s.root, "static", "shared", "redawn-embed.js"))
	if err != nil || len(bytes.TrimSpace(script)) == 0 {
		return nil, errors.New("missing ReDawnUI panel script")
	}
	scope := M{"config": p.Name, "device_id": p.Device, "sg_ctx": p.Context, "admin": p.Admin, "run": p.Run, "edit": p.Edit}
	if !p.Admin {
		scope["visible_tasks"] = rules.VisibleKeys()
	}
	config, err := json.Marshal(scope)
	if err != nil {
		return nil, err
	}
	tokens := html.NewTokenizer(bytes.NewReader(body))
	at := 0
	for {
		typ := tokens.Next()
		at += len(tokens.Raw())
		if typ == html.ErrorToken {
			return nil, errors.New("missing ReDawnUI document head")
		}
		if typ != html.StartTagToken {
			continue
		}
		name, _ := tokens.TagName()
		switch string(name) {
		case "body", "script":
			return nil, errors.New("unexpected ReDawnUI document structure")
		case "head":
			var out bytes.Buffer
			out.Write(body[:at])
			out.WriteString(`<script data-scrcpygate-native-config>window.__REDawnGate=`)
			out.Write(config)
			out.WriteString(";\n")
			out.Write(script)
			out.WriteString("\n</script>")
			out.Write(body[at:])
			return out.Bytes(), nil
		}
	}
}
