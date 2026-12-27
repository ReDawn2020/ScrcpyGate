"""Render the Go panel shells offline from the shipped locale and asset files."""

import argparse
import hashlib
from html import escape
import json
from pathlib import Path
from string import Template


ROOT = Path(__file__).resolve().parents[1]
STATIC = ROOT / "static"
LOCALES = ("zh-CN", "en-US")


def asset_url(name):
    version = hashlib.sha256((STATIC / name).read_bytes()).hexdigest()[:12]
    return f"/static/{name}?v={version}"


def assets():
    """Export only public UI strings, styles and scripts. Keep session values as placeholders."""
    template = Template(Path(__file__).with_name("panel-shell.html").read_text(encoding="utf-8"))
    paths = {name: asset_url(path) for name, path in {
        "theme": "js/theme-init.js", "tokens": "css/ui-tokens.css", "components": "css/ui-components.css",
        "shell": "css/alas-shell.css", "i18n": "js/i18n.js", "core": "js/ui-core.js",
        "alas": "js/alas-shell.js", "icons": "icons/lucide.svg",
    }.items()}
    for locale in LOCALES:
        catalog = json.loads((STATIC / "i18n" / f"{locale}.json").read_text(encoding="utf-8"))
        messages = {k: catalog[k] for k in ("meta", "common", "alas")}
        payload = dict(locale=locale, supported_locales=LOCALES, storage_key="scrcpygate:locale",
                       cookie_name="scrcpygate_locale", messages=messages)
        labels = {}
        for group in (messages["alas"]["shell"], messages["common"]["actions"], messages["common"]["language"]):
            labels.update({k: escape(v) for k, v in group.items() if isinstance(v, str)})
        yield f"shell-{locale}.html", template.substitute(
            **paths, **labels, locale=locale,
            payload=json.dumps(payload, ensure_ascii=False, separators=(",", ":")).replace("<", "\\u003c"),
            selected_zh=" selected" if locale == "zh-CN" else "",
            selected_en=" selected" if locale == "en-US" else "",
        )


def main():
    """Regenerate assets or fail if the checked-in copy drifted."""
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    check = parser.parse_args().check
    dest = ROOT / "server/internal/alas/panel"
    dest.mkdir(exist_ok=True)
    for name, value in assets():
        path = dest / name
        value = "\n".join(line.rstrip() for line in value.strip().splitlines()) + "\n"
        if check:
            if value != path.read_text(encoding="utf-8"):
                raise SystemExit(f"Refresh {name} with python -m tools.export_panel")
        else:
            path.write_text(value, encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
