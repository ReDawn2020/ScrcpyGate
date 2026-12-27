package alas

import (
	"embed"
	"html"
	"net/url"
	"strings"
)

//go:embed panel/shell-zh-CN.html panel/shell-en-US.html
var panelUI embed.FS

// NewPanel records the authorized selection for one ReDawnUI tab.
func NewPanel(name, device, context string, run, edit, admin bool) *Panel {
	return &Panel{Name: name, Device: device, Context: context, Run: run, Edit: edit, Admin: admin}
}

// Panel holds public selectors and the permissions checked by the RPC bridge.
type Panel struct {
	Name, Device, Context string
	Run, Edit, Admin      bool
}

// Shell reuses the native shell's translations, loading states, buttons and mobile layout.
func (p *Panel) Shell(source, lang string) string {
	locale := "zh-CN"
	message := "仅显示当前绑定的配置"
	if strings.HasPrefix(strings.ToLower(lang), "en") {
		locale = "en-US"
		message = "Showing the selected configuration"
	}
	if p.Admin {
		message = "ScrcpyGate"
	}
	title := "ALAS"
	if p.Name != "" {
		title += " · " + p.Name
	}
	// A new window goes through Gate authorization again, not the frame's
	// one-time gateway ticket or its per-tab session context.
	q := p.Query()
	q.Del("sg_ctx")
	q.Set("standalone", "1")
	data, _ := panelUI.ReadFile("panel/shell-" + locale + ".html")
	return strings.NewReplacer(
		"SG_URL", html.EscapeString(source), "SG_STANDALONE", html.EscapeString("/alas/embed/?"+q.Encode()),
		"SG_TITLE", html.EscapeString(title), "SG_MESSAGE", message,
	).Replace(string(data))
}

// Query supplies only public selectors to the child page.
func (p *Panel) Query() url.Values {
	q := url.Values{}
	if p.Name != "" {
		q.Set("config", p.Name)
	}
	if p.Device != "" {
		q.Set("device_id", p.Device)
	}
	if p.Context != "" {
		q.Set("sg_ctx", p.Context)
	}
	return q
}
