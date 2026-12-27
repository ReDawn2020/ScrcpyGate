package alas

import (
	"strings"
	"testing"
)

func TestPanelShell(t *testing.T) {
	p := NewPanel("Demo One", "dev_a", "tab", false, false, false)
	if got := p.Query().Encode(); got != "config=Demo+One&device_id=dev_a&sg_ctx=tab" {
		t.Fatal("wrong tab selectors", got)
	}
	const source = "https://panel.example/alas/gateway?ticket=one"
	for _, lang := range []string{"zh-CN", "en-US"} {
		page := p.Shell(source, lang)
		for _, want := range []string{`<html lang="` + lang + `">`, `src="` + source + `"`, `<title>ALAS · Demo One</title>`, `href="/alas/embed/?config=Demo+One&amp;device_id=dev_a&amp;standalone=1"`} {
			if !strings.Contains(page, want) {
				t.Fatal(lang, "missing", want)
			}
		}
		if strings.Count(page, "ticket=one") != 1 || strings.Contains(page, "sg_ctx=") {
			t.Fatal("new window must reauthorize instead of reusing the frame's ticket or context")
		}
	}
	admin := NewPanel("", "", "", true, true, true)
	if len(admin.Query()) != 0 || !strings.Contains(admin.Shell(source, "en"), `href="/alas/embed/?standalone=1"`) {
		t.Fatal("administrator landing page must not invent an instance")
	}
}
