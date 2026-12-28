"""Check a fresh ScrcpyGate server privately on loopback, with or without Docker."""

import argparse
from contextlib import contextmanager
import http.cookiejar
import json
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import tempfile
import time
from urllib.error import URLError
from urllib.request import HTTPCookieProcessor, ProxyHandler, Request, build_opener


def check(port, password, *, setup=False):
    """Exercise the installed pages, authenticated dashboard and ALAS settings."""
    base = f"http://127.0.0.1:{port}"
    client = build_opener(ProxyHandler({}), HTTPCookieProcessor(http.cookiejar.CookieJar()))
    headers = {"Origin": base, "Content-Type": "application/json"}

    def request(path, data=None, method=None):
        """Use the private cookie jar and a bounded HTTP timeout for every step."""
        body = None if data is None else json.dumps(data).encode()
        with client.open(Request(base + path, body, headers, method=method), timeout=4) as response:
            assert response.status == 200 and response.url == base + path
            return response.read()

    for _ in range(50):
        try:
            assert json.loads(request("/healthz"))["ok"]
            break
        except (URLError, ConnectionError):
            time.sleep(0.2)
    else:
        raise RuntimeError("ScrcpyGate did not start")
    page = request("/login")
    assert b"window.ScrcpyGateConfig" in page and b'id="app"' in page
    assets = re.findall(rb'(?:href|src)="(/static/assets/[^"]+\.(?:js|css))"', page)
    for suffix in (b".js", b".css"):
        assert any(asset.endswith(suffix) for asset in assets), f"Missing {suffix!r} asset"
    for asset in assets:
        content = request(asset.decode("ascii"))
        assert content and not content.lstrip().startswith(b"<"), asset
    credentials = {"username": "admin", "password": password}
    if setup:
        status = json.loads(request("/api/auth/challenge?status=1"))
        assert status["setup_required"] and not status["setup_code_required"]
        credentials.update(setup=True, confirm_password=password)
    auth = json.loads(request("/api/auth/login", credentials))
    headers["X-CSRF-Token"] = auth["csrf_token"]
    if auth["user"]["must_change_password"]:
        new = secrets.token_urlsafe(24)
        request("/api/account/password", {"current_password": password, "new_password": new,
                                          "confirm_password": new}, "PUT")
        headers["X-CSRF-Token"] = json.loads(request("/api/me"))["csrf_token"]
    assert headers["X-CSRF-Token"].encode() in request("/admin")
    assert json.loads(request("/api/admin/dashboard/snapshot"))["user"]["is_admin"]
    assert json.loads(request("/api/admin/login-guard"))["pow_provider"] == "builtin"
    assert "settings" in json.loads(request("/api/admin/settings"))
    policy = json.loads(request("/api/admin/network-access"))
    assert "scope" in policy and "alas_hosts" in policy["allowlists"]
    records = json.loads(request("/api/admin/access/records"))
    assert records["enabled"] is False and records["items"] == []
    assert "stats" not in records and "hints" not in records
    assert "entries" in json.loads(request("/api/admin/runtime-logs"))
    assert "snapshot" in json.loads(request("/api/admin/logs/storage"))
    alas = json.loads(request("/api/admin/alas"))
    assert alas["ok"] and "settings" in alas and "status" in alas
    request("/api/auth/logout", {})
    print("ScrcpyGate OK: health, login, admin, PoW, settings, network policy, access logging off, logs, ALAS settings, logout")


@contextmanager
def preview(exe: Path):
    """Launch a disposable loopback gateway for HTTP and browser checks."""
    exe = exe.resolve()
    with tempfile.TemporaryDirectory() as tmp, socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
        sock.close()
        env = {k: os.environ[k] for k in ("PATH", "SYSTEMROOT", "TEMP", "TMP") if k in os.environ}
        env.update(WEB_SCRCPY_DATA_DIR=tmp, WEB_SCRCPY_INTERNAL_PORT=str(port), WEB_SCRCPY_INTERNAL_BIND="127.0.0.1",
                   SCRCPYGATE_ROOT=str(Path(__file__).resolve().parents[1]))
        proc = subprocess.Popen([str(exe), "serve"], env=env, cwd=exe.parent)
        try:
            yield port
            assert not Path(tmp, "admin_setup_code.txt").exists()
        finally:
            proc.terminate()
            proc.wait(timeout=20)


def main():
    """Always launch binaries against new disposable data and never use a production password."""
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--binary", "--go", type=Path, metavar="BINARY")
    source.add_argument("--container-port", type=int, help="port of a disposable server using PREVIEW_TEST_PASSWORD")
    args = parser.parse_args()
    if args.container_port is not None:
        if not 1 <= args.container_port <= 65535:
            parser.error("--container-port must be in 1..65535")
        check(args.container_port, os.environ["PREVIEW_TEST_PASSWORD"])
        return
    with preview(args.binary) as port:
        check(port, secrets.token_urlsafe(24), setup=True)


if __name__ == "__main__":
    main()
