package api

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/alas"
	"github.com/coder/websocket"
)

func (s *Server) panelAccount(u *request, id string) bool {
	return u.Active() && !u.MustChange && (id == "" || s.canDevice(u.Name, id, false))
}

// panelAccess pins ordinary accounts to a valid device assignment and an active login.
func (s *Server) panelAccess(u *request, id, name string) (assignment, bool) {
	if !s.panelAccount(u, id) {
		return assignment{}, false
	}
	// Empty selection is the ReDawnUI administrator landing page, including
	// first-time setup. Do not invent an instance in the workbench or database.
	if u.Role == "admin" && name == "" {
		return assignment{Device: s.db.PublicID(id), Run: true, Edit: true}, true
	}
	a, ok := s.chooseBinding(u, id, name)
	return a, ok && a.Name != "" && (u.Role == "admin" || a.Device != "")
}

// panelSelection rejects duplicate selectors and prevents a gateway tab from moving to a different binding.
func (s *Server) panelSelection(w http.ResponseWriter, r *http.Request, shell, static bool) (*alas.Panel, string) {
	u := current(r)
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil {
		fail(w, 400, "invalid query")
		return nil, ""
	}
	name, ref := "", ""
	for k, vals := range q {
		switch strings.ToLower(k) {
		case "config", "config_name", "name":
			if len(vals) != 1 || name != "" || alas.Name(vals[0]) == "" {
				fail(w, 400, "invalid configuration")
				return nil, ""
			}
			name = alas.Name(vals[0])
		case "device_id":
			if len(vals) != 1 || k != "device_id" || vals[0] == "" {
				fail(w, 400, "invalid device")
				return nil, ""
			}
			ref = vals[0]
		case "sg_ctx", "scrcpygate_context":
			if u.panel == nil || len(vals) != 1 || k != "sg_ctx" || vals[0] != u.panel.context {
				fail(w, 403, "invalid panel context")
				return nil, ""
			}
		}
	}
	id, ctx := "", ""
	if ref != "" {
		id, e = s.db.ResolveDevice(ref)
		if e != nil {
			fail(w, 403, "device denied")
			return nil, ""
		}
	}
	if v := u.panel; v != nil {
		if id != "" && id != v.device || name != "" && name != v.name {
			fail(w, 403, "invalid panel selection")
			return nil, ""
		}
		id, name, ctx = v.device, v.name, v.context
	}
	if id == "" && !shell && !static && u.Role != "admin" {
		fail(w, 403, "missing device")
		return nil, ""
	}
	a, ok := s.panelAccess(u, id, name)
	if !ok {
		fail(w, 403, "configuration denied")
		return nil, ""
	}
	if id == "" && a.Device != "" {
		id, e = s.db.ResolveDevice(a.Device)
		if e != nil {
			fail(w, 403, "invalid device")
			return nil, ""
		}
	}
	return alas.NewPanel(a.Name, a.Device, ctx, a.Run, a.Edit, u.Role == "admin"), id
}

// panelPage issues a one-time handoff only when an isolated ALAS origin was configured.
func (s *Server) panelPage(w http.ResponseWriter, r *http.Request) {
	p, id := s.panelSelection(w, r, true, false)
	if p == nil {
		return
	}
	u := current(r)
	u.action = "alas_embed_open"
	source := "/alas/embed/proxy/"
	if s.gateway.origin != "" {
		ticket := s.gateway.exchange(handoff{hash: u.Hash, user: u.Name, role: u.Role, device: id, name: p.Name}, true)
		if ticket == "" {
			fail(w, 503, "gateway busy")
			return
		}
		source = s.gateway.origin + "/alas/gateway?ticket=" + ticket
	} else if query := p.Query().Encode(); query != "" {
		source += "?" + query
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Query().Get("standalone") == "1" {
		http.Redirect(w, r, source, http.StatusSeeOther)
		return
	}
	lang := r.Header.Get("Accept-Language")
	if c, e := r.Cookie("scrcpygate_locale"); e == nil {
		lang = c.Value
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, p.Shell(source, lang))
}

// panelProxy constructs a new request to a pinned destination, without forwarding credentials or redirects.
func (s *Server) panelProxy(w http.ResponseWriter, r *http.Request) {
	socket := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/alas/embed/proxy"), "/")
	v, configErr := s.runtimeSettings()
	if !socket && (name == galleryRoot || galleryItem.MatchString(name)) {
		s.redawnGallery(w, r, name, v, configErr)
		return
	}
	allowed, static := redawnPath(name, socket)
	if current(r).panel != nil && r.URL.Query().Get("sg_ctx") == "" && !static {
		allowed = false
	}
	if !allowed || r.Method != "GET" && r.Method != "HEAD" || socket && (r.Header.Get("Origin") == "" || r.Method != "GET") {
		fail(w, 403, "panel route denied")
		return
	}
	p, id := s.panelSelection(w, r, false, static)
	if p == nil {
		return
	}
	if !static && !(p.Admin && p.Name == "") && !alas.RedawnName(p.Name) {
		fail(w, 403, "invalid ReDawnUI instance")
		return
	}
	if configErr != nil || !v.configured() {
		fail(w, 503, "ALAS not configured")
		return
	}
	u := current(r)
	var rules redawnTaskRules
	filtered := !static && !p.Admin
	if filtered {
		var err error
		rules, err = s.loadRedawnRules(u.Name)
		if err != nil {
			fail(w, 503, "panel policy unavailable")
			return
		}
	}
	valid := func() bool {
		if !s.sessionValid(u) || u.panel != nil && time.Now().After(u.panel.expires) {
			return false
		}
		a, ok := s.panelAccess(u, id, p.Name)
		if !ok || a.Name != p.Name || a.Device != p.Device || a.Run != p.Run || a.Edit != p.Edit {
			return false
		}
		if filtered && !s.redawnRulesCurrent(u.Name, rules.Revision) {
			return false
		}
		now, e := s.runtimeSettings()
		return e == nil && now.configured() && now.base == v.base && now.token == v.token
	}
	if socket {
		bridge, e := s.redawnBridge(p, v, rules)
		if e != nil {
			fail(w, 503, "panel policy unavailable")
			return
		}
		s.panelSocket(w, r, id, bridge, valid)
		return
	}
	if r.URL.Path == "/alas/embed/proxy" {
		// The native app resolves module imports and api/v1/ws relative to this directory.
		http.Redirect(w, r, "/alas/embed/proxy/?"+p.Query().Encode(), http.StatusTemporaryRedirect)
		return
	}
	// Installed UIs already contain the native distribution. Only return the
	// selected grant, after the normal session, assignment and task checks.
	if name == "" && r.Method == "GET" && r.Header.Get("Accept") == "application/json" && s.gateway.origin == "" {
		if !valid() {
			fail(w, 403, "panel access revoked")
			return
		}
		u.action = "alas_embed_open"
		w.Header().Set("Referrer-Policy", "no-referrer")
		reply(w, 200, redawnScope(p, rules))
		return
	}
	transport, e := v.client.Transport(r.Context())
	if e != nil {
		fail(w, 502, "ALAS unreachable")
		return
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	endpoint := v.client.Base + (&url.URL{Path: "/" + name}).String()
	request, e := http.NewRequestWithContext(r.Context(), r.Method, endpoint, nil)
	if e != nil {
		fail(w, 400, "invalid upstream request")
		return
	}
	response, e := client.Do(request)
	if e != nil {
		fail(w, 502, "ALAS unreachable")
		return
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get("Content-Encoding") != "" {
		fail(w, 502, "ALAS response rejected")
		return
	}
	maxBytes := int64(min(64<<20, max(65536, s.cfg.Int("ALAS_UPSTREAM_RESPONSE_MAX_BYTES", 16<<20))))
	body, e := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if e != nil || int64(len(body)) > maxBytes {
		fail(w, 502, "invalid ALAS response")
		return
	}
	if !valid() {
		fail(w, 403, "panel access revoked")
		return
	}
	typ, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if !static {
		if typ != "text/html" && typ != "application/xhtml+xml" {
			fail(w, 502, "invalid ALAS document")
			return
		}
		if r.Method != "HEAD" {
			body, e = s.redawnHTML(p, body, rules)
			if e != nil {
				fail(w, 502, "invalid ALAS document")
				return
			}
		}
		typ = "text/html; charset=utf-8"
		w.Header().Set("Content-Security-Policy", "default-src 'self' data: blob:; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; connect-src 'self'; form-action 'self'; base-uri 'none'; object-src 'none'")
	} else {
		if typ == "text/html" || typ == "application/xhtml+xml" {
			fail(w, 502, "invalid ALAS resource")
			return
		}
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != "HEAD" {
		w.Write(body)
	}
}

// A request may produce a local response instead of sending anything to ALAS.
// A nil, allowed downstream result deliberately drops an unrelated event.
type panelBridge struct {
	open     func(context.Context) (*websocket.Conn, error)
	request  func([]byte) ([]byte, bool)
	response func([]byte) ([]byte, bool)
	session  []byte
}

// panelSocket serializes RPC correlation on one loop.
func (s *Server) panelSocket(w http.ResponseWriter, r *http.Request, id string, bridge panelBridge, valid func() bool) {
	u := current(r)
	reg := &page{ip: u.ip, peer: u.peer, panel: true, user: u.Name, hash: u.Hash, device: id, revoked: make(chan struct{})}
	if id == "" {
		reg.device = "@panel"
	}
	if !s.live.register(reg) {
		fail(w, 403, "access revoked")
		return
	}
	defer s.live.unregister(reg)
	dial, cancelDial := context.WithTimeout(r.Context(), 8*time.Second)
	// The relay loop cannot observe revocation until the upstream health check,
	// WebSocket handshake and login finish. Interrupt those operations too.
	go func() {
		select {
		case <-reg.revoked:
			cancelDial()
		case <-dial.Done():
		}
	}()
	remote, e := bridge.open(dial)
	cancelDial()
	if remote != nil {
		defer remote.CloseNow()
	}
	// The dial may have succeeded concurrently, or mapped cancellation to an
	// upstream error. Neither should authorize an upgrade after revocation.
	select {
	case <-reg.revoked:
		fail(w, 403, "access revoked")
		return
	default:
	}
	if e != nil {
		// An HTTP rejection looks like a retryable network failure to the browser.
		// Recheck the Gate grant before sending a terminal close, never a session.
		if e == alas.ErrRedawnLogin && valid() {
			if browser, err := acceptSocket(w, r); err == nil {
				browser.Close(4502, "ALAS unavailable")
			}
			return
		}
		fail(w, 502, "ALAS unreachable")
		return
	}
	if !valid() {
		fail(w, 403, "access revoked")
		return
	}
	browser, e := acceptSocket(w, r)
	if e != nil {
		return
	}
	defer browser.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	browser.SetReadLimit(s.cfg.BrowserReadLimit(8 << 20)) // OpenPanel bounds the upstream separately.
	upstream, downstream := make(chan incoming, 2), make(chan incoming, 2)
	go readMedia(ctx, browser, upstream)
	go readMedia(ctx, remote, downstream)
	write := func(c *websocket.Conn, data []byte) error {
		ctx, done := context.WithTimeout(ctx, 3*time.Second)
		defer done()
		return c.Write(ctx, websocket.MessageText, data)
	}
	if write(browser, bridge.session) != nil {
		return
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-reg.revoked:
			browser.Close(4403, "permission revoked")
			return
		case <-ctx.Done():
			return
		case <-tick.C:
			if !valid() {
				browser.Close(4403, "permission revoked")
				return
			}
		case in, ok := <-upstream:
			if !ok {
				return
			}
			if in.kind != websocket.MessageText || !valid() {
				browser.Close(4403, "event denied")
				return
			}
			local, allowed := bridge.request(in.body)
			if !allowed {
				browser.Close(4403, "event denied")
				return
			}
			if local != nil {
				if write(browser, local) != nil {
					return
				}
			} else if write(remote, in.body) != nil {
				return
			}
		case in, ok := <-downstream:
			if !ok || in.kind != websocket.MessageText {
				return
			}
			if !valid() {
				browser.Close(4403, "permission revoked")
				return
			}
			data, allowed := bridge.response(in.body)
			if !allowed || data != nil && write(browser, data) != nil {
				return
			}
		}
	}
}
