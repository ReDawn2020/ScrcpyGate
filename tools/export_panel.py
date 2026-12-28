"""Render the Go panel shells offline with only their own labels and assets."""

import argparse
import hashlib
from html import escape
from pathlib import Path
from string import Template


ROOT = Path(__file__).resolve().parents[1]
STATIC = ROOT / "frontend/public/assets"
LOCALES = ("zh-CN", "en-US")
# Static text only. The Go handler supplies the authorized title, message and URLs.
LABELS = {
    "toolbar_label": ("ALAS 页面操作", "ALAS page actions"),
    "label": ("界面语言", "Language"),
    "zh_cn": ("简体中文", "Simplified Chinese"),
    "en_us": ("English", "English"),
    "refresh": ("刷新", "Refresh"),
    "retry": ("重试", "Retry"),
    "back": ("返回", "Back"),
    "open_new_window": ("新窗口打开", "Open in new window"),
    "return_scrcpygate": ("返回 ScrcpyGate", "Return to ScrcpyGate"),
    "connecting": ("正在连接", "Connecting"),
    "connected": ("已连接", "Connected"),
    "connection_failed": ("连接失败", "Connection failed"),
    "load_timeout_status": ("加载超时", "Load timed out"),
    "loading_title": ("正在加载 ALAS", "Loading ALAS"),
    "loading_detail": ("正在连接 ReDawnUI，请稍候。", "Connecting to ReDawnUI. Please wait."),
    "timeout_title": ("ALAS 加载超时", "ALAS load timed out"),
    "timeout_detail": (
        "ReDawnUI 仍未响应。请重试，或检查 WebUI 服务和网络连接。",
        "ReDawnUI has not responded. Retry or check the WebUI service and network connection.",
    ),
    "unreachable_title": ("无法连接 ReDawnUI", "Cannot connect to ReDawnUI"),
    "unreachable_load_detail": (
        "无法加载面板。请确认 WebUI 已启动且地址正确，然后重试。",
        "Cannot load the panel. Check that the WebUI is running and its address is correct, then try again.",
    ),
    "unreachable_read_detail": (
        "无法读取面板内容。请确认 WebUI 已启动且地址正确，然后重试。",
        "Cannot read the panel content. Check that the WebUI is running and its address is correct, then try again.",
    ),
    "unreachable_browser_detail": (
        "浏览器无法加载面板。请检查 WebUI 服务后重试。",
        "The browser could not load the panel. Check the WebUI service and try again.",
    ),
    "noscript_title": ("无法显示加载状态", "Loading status unavailable"),
    "noscript_detail": ("请启用 JavaScript，或在新窗口中打开 ALAS 页面。", "Enable JavaScript or open the ALAS page in a new window."),
}


def asset_url(name):
    version = hashlib.sha256((STATIC / name).read_bytes()).hexdigest()[:12]
    return f"/static/assets/{name}?v={version}"


def assets():
    """Export only public UI strings, styles and scripts. Keep session values as placeholders."""
    template = Template(Path(__file__).with_name("panel-shell.html").read_text(encoding="utf-8"))
    paths = {name: asset_url(path) for name, path in {
        "shell": "alas-shell.css", "alas": "alas-shell.js", "icons": "lucide.svg",
    }.items()}
    for index, locale in enumerate(LOCALES):
        labels = {key: escape(pair[index]) for key, pair in LABELS.items()}
        yield f"shell-{locale}.html", template.substitute(
            **paths, **labels, locale=locale,
            current_language=labels["zh_cn" if locale == "zh-CN" else "en_us"],
            checked_zh=str(locale == "zh-CN").lower(), checked_en=str(locale == "en-US").lower(),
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
