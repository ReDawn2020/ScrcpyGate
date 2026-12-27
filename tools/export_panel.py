"""Freeze the localized ReDawnUI panel shells for the Go binary."""

import argparse
import json
from pathlib import Path

from app import alas_embed_content, i18n


def assets():
    """Export only public UI strings, styles and scripts. Keep session values as placeholders."""
    for locale in ("zh-CN", "en-US"):
        token = i18n.set_current_locale(locale)
        try:
            full = i18n.browser_payload_json()
            ui = json.loads(full)
            ui["messages"] = {k: ui["messages"][k] for k in ("meta", "common", "alas")}
            small = json.dumps(ui, ensure_ascii=False, separators=(",", ":")).replace("<", "\\u003c")
            shell = alas_embed_content.embed_shell_html("SG_TITLE", "SG_URL", "SG_MESSAGE", "SG_STANDALONE")
            yield f"shell-{locale}.html", shell.replace(full, small)
        finally:
            i18n.reset_current_locale(token)


def main():
    """Regenerate assets or fail if the checked-in copy drifted."""
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    check = parser.parse_args().check
    dest = Path(__file__).resolve().parents[1] / "server/internal/alas/panel"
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
