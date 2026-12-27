"""Gateway-owned shell and denial pages for the native ReDawnUI panel."""

from __future__ import annotations

import json
from html import escape

from . import i18n
from .static_assets import asset_url


def embed_shell_html(
    title: str, iframe_src: str, message: str = "", standalone_url: str = "/alas/embed/?standalone=1",
) -> str:
    """生成 ScrcpyGate ALAS iframe 外壳页面。"""
    safe_title = escape(title)
    safe_src = escape(iframe_src, quote=True)
    # Only the frame can consume iframe_src's one-time gateway ticket.
    safe_standalone = escape(standalone_url, quote=True)
    safe_message = escape(message)
    safe_toolbar_label = escape(i18n.translate("alas.shell.toolbar_label"), quote=True)
    safe_connecting = escape(i18n.translate("alas.shell.connecting"))
    safe_refresh = escape(i18n.translate("common.actions.refresh"))
    safe_open_new_window = escape(i18n.translate("common.actions.open_new_window"))
    safe_back = escape(i18n.translate("common.actions.back"))
    safe_loading_title = escape(i18n.translate("alas.shell.loading_title"))
    safe_loading_detail = escape(i18n.translate("alas.shell.loading_detail"))
    safe_retry = escape(i18n.translate("common.actions.retry"))
    safe_return_scrcpygate = escape(i18n.translate("common.actions.return_scrcpygate"))
    safe_locale_label = escape(i18n.translate("common.language.label"), quote=True)
    safe_zh_label = escape(i18n.translate("common.language.zh_cn"))
    safe_en_label = escape(i18n.translate("common.language.en_us"))
    safe_noscript_title = escape(i18n.translate("alas.shell.noscript_title"))
    safe_noscript_detail = escape(i18n.translate("alas.shell.noscript_detail"))
    shell_assets = {
        "theme": escape(asset_url("js/theme-init.js"), quote=True),
        "tokens": escape(asset_url("css/ui-tokens.css"), quote=True),
        "components": escape(asset_url("css/ui-components.css"), quote=True),
        "shell": escape(asset_url("css/alas-shell.css"), quote=True),
        "i18n": escape(asset_url("js/i18n.js"), quote=True),
        "core": escape(asset_url("js/ui-core.js"), quote=True),
        "alas": escape(asset_url("js/alas-shell.js"), quote=True),
        "icons": escape(asset_url("icons/lucide.svg"), quote=True),
    }
    locale_payload = i18n.browser_payload_json()
    selected_locale = i18n.current_locale()
    selected_zh = " selected" if selected_locale == "zh-CN" else ""
    selected_en = " selected" if selected_locale == "en-US" else ""
    return f"""<!doctype html>
<html lang="{i18n.current_locale()}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover, interactive-widget=resizes-content">
  <meta name="theme-color" content="#111315">
  <meta name="scrcpygate-icons" content="{shell_assets['icons']}">
  <title>{safe_title}</title>
  <script src="{shell_assets['theme']}"></script>
  <link rel="stylesheet" href="{shell_assets['tokens']}">
  <link rel="stylesheet" href="{shell_assets['components']}">
  <link rel="stylesheet" href="{shell_assets['shell']}">
  <script type="application/json" id="scrcpygate-i18n">{locale_payload}</script>
  <script src="{shell_assets['i18n']}" defer></script>
  <script src="{shell_assets['core']}" defer></script>
  <script src="{shell_assets['alas']}" defer></script>
</head>
<body>
  <header class="alas-shell-bar">
    <div class="alas-shell-identity">
      <span class="alas-shell-brand" aria-hidden="true">SG</span>
      <div class="alas-shell-title-wrap">
        <strong class="alas-shell-title">{safe_title}</strong>
        <span class="alas-shell-message">{safe_message}</span>
      </div>
    </div>
    <div class="alas-shell-toolbar" aria-label="{safe_toolbar_label}">
      <span id="loadStatus" class="alas-shell-status" data-state="loading" role="status" aria-live="polite">{safe_connecting}</span>
      <div class="ui-locale-picker compact-locale-picker" title="{safe_locale_label}">
        <svg class="ui-icon ui-locale-mark" aria-hidden="true"><use href="{shell_assets['icons']}#languages"></use></svg>
        <span class="ui-sr-only">{safe_locale_label}</span>
        <select id="localeSelect" data-ui-locale-select aria-label="{safe_locale_label}">
          <option value="zh-CN"{selected_zh}>{safe_zh_label}</option>
          <option value="en-US"{selected_en}>{safe_en_label}</option>
        </select>
      </div>
      <button id="refreshFrame" class="alas-shell-button" type="button">{safe_refresh}</button>
      <a class="alas-shell-button" href="{safe_standalone}" target="_blank" rel="noopener noreferrer">{safe_open_new_window}</a>
      <a class="alas-shell-button" href="/">{safe_back}</a>
    </div>
  </header>
  <main class="alas-shell-stage">
    <iframe
      id="alasFrame"
      class="alas-shell-frame"
      src="{safe_src}"
      title="{safe_title}"
      loading="eager"
      aria-busy="true"
    ></iframe>
    <section
      id="alasState"
      class="alas-shell-state is-visible"
      data-kind="loading"
      role="status"
      aria-live="polite"
      aria-atomic="true"
    >
      <div class="alas-shell-state-card">
        <div class="alas-shell-spinner" aria-hidden="true"></div>
        <h1 id="stateTitle">{safe_loading_title}</h1>
        <p id="stateDetail">{safe_loading_detail}</p>
        <div id="stateActions" class="alas-shell-state-actions" hidden>
          <button id="retryFrame" class="alas-shell-button primary" type="button">{safe_retry}</button>
          <a class="alas-shell-button" href="/">{safe_return_scrcpygate}</a>
        </div>
      </div>
    </section>
    <noscript>
      <section class="alas-shell-state is-visible" role="alert">
        <div class="alas-shell-state-card">
          <h1>{safe_noscript_title}</h1>
          <p>{safe_noscript_detail}</p>
          <div class="alas-shell-state-actions">
            <a class="alas-shell-button primary" href="{safe_standalone}" target="_blank" rel="noopener noreferrer">{safe_open_new_window}</a>
            <a class="alas-shell-button" href="/">{safe_return_scrcpygate}</a>
          </div>
        </div>
      </section>
    </noscript>
  </main>
</body>
</html>"""


def denied_page_html(message: str, redirect_url: str = "/alas/embed/", seconds: int = 3) -> str:
    """Render a friendly ALAS embed denial page inside the iframe."""
    safe_message = escape(message or i18n.translate("alas.denied.default_message"))
    safe_url = escape(redirect_url or "/alas/embed/", quote=True)
    safe_seconds = max(1, min(30, int(seconds or 3)))
    safe_page_title = escape(i18n.translate("alas.denied.page_title"))
    safe_heading = escape(i18n.translate("alas.denied.heading"))
    safe_return_alas = escape(i18n.translate("alas.denied.return_alas"))
    safe_return_scrcpygate = escape(i18n.translate("common.actions.return_scrcpygate"))
    auto_return_template = i18n.translate("alas.denied.auto_return")
    safe_auto_return_template = escape(auto_return_template, quote=True)
    safe_auto_return = escape(i18n.translate("alas.denied.auto_return", seconds=safe_seconds))
    return f"""<!doctype html>
<html lang="{i18n.DEFAULT_LOCALE}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover, interactive-widget=resizes-content">
  <meta http-equiv="refresh" content="{safe_seconds};url={safe_url}">
  <title>{safe_page_title}</title>
  <style>
    :root {{ color-scheme: dark; }}
    html, body {{ margin:0; min-height:100%; background:#0f131a; color:#eef3fb; font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif; }}
    body {{ display:grid; place-items:center; padding:24px; box-sizing:border-box; }}
    .panel {{ width:min(520px, 100%); border:1px solid #283244; background:#151b25; border-radius:8px; padding:24px; box-shadow:0 18px 60px rgba(0,0,0,.35); }}
    .badge {{ display:inline-flex; align-items:center; height:28px; padding:0 10px; border-radius:999px; background:#263247; color:#9fc3ff; font-size:13px; }}
    h1 {{ margin:18px 0 10px; font-size:24px; line-height:1.25; letter-spacing:0; }}
    p {{ margin:0; color:#aeb9c9; line-height:1.7; font-size:14px; }}
    .actions {{ display:flex; flex-wrap:wrap; gap:10px; margin-top:22px; }}
    a {{ display:inline-flex; align-items:center; justify-content:center; min-height:38px; padding:0 14px; border-radius:6px; color:#dfe9ff; text-decoration:none; background:#2563eb; }}
    a.secondary {{ background:#202938; color:#b9c6d9; }}
    .count {{ margin-top:14px; font-size:13px; color:#7f8da3; }}
  </style>
</head>
<body>
  <main class="panel">
    <span class="badge">ScrcpyGate ALAS</span>
    <h1>{safe_heading}</h1>
    <p>{safe_message}</p>
    <div class="actions">
      <a href="{safe_url}">{safe_return_alas}</a>
      <a class="secondary" href="/" target="_top">{safe_return_scrcpygate}</a>
    </div>
    <div id="countdown" class="count" data-template="{safe_auto_return_template}">{safe_auto_return}</div>
  </main>
  <script>
    (function() {{
      var left = {safe_seconds};
      var target = {json.dumps(redirect_url or "/alas/embed/")};
      var node = document.getElementById("countdown");
      var template = node ? node.getAttribute("data-template") : "{{seconds}}";
      window.setInterval(function() {{
        left -= 1;
        if (node) node.textContent = template.replace("{{seconds}}", String(Math.max(left, 0)));
        if (left <= 0) window.location.replace(target);
      }}, 1000);
    }})();
  </script>
</body>
</html>"""


__all__ = ["embed_shell_html", "denied_page_html"]
