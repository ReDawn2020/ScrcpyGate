"""Exercise a disposable Gate against an in-memory ReDawn WebUI on loopback.

    python tools/check_redawn_integration.py --python
    python tools/check_redawn_integration.py --go path/to/scrcpygate
"""

import argparse
import asyncio
from contextlib import asynccontextmanager
from http import HTTPStatus
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import tempfile

import httpx
from websockets.exceptions import ConnectionClosed
from websockets.legacy.client import connect
from websockets.legacy.server import serve


ROOT = Path(__file__).resolve().parents[1]
HOST = "127.0.0.1"
ADMIN = "/api/admin/alas"
PROXY = "/alas/embed/proxy/"


class WebUI:
    """Only the native HTTP pages and the authenticated v1 RPCs used by this flow."""

    def __init__(self):
        self.password = secrets.token_urlsafe(24)
        self.states = {"alpha": "stopped", "beta": "running"}
        self.actions = []
        self.health_checks = 0

    async def http(self, path, headers):
        if path == "/api/v1/ws" and headers.get("Origin") in (None, "http://" + headers["Host"]):
            return None
        if path == "/healthz":
            self.health_checks += 1
            health = {"ok": True, "ui": "ReDawnUI", "runtimeEnabled": True}
            return HTTPStatus.OK, [("Content-Type", "application/json")], json.dumps(health).encode()
        if path.split("?")[0] == "/":
            page = b'<!doctype html><html><head><title>redawn-fixture</title></head><body id="app"></body></html>'
            return HTTPStatus.OK, [("Content-Type", "text/html; charset=utf-8")], page
        return HTTPStatus.NOT_FOUND, [], b""

    async def websocket(self, ws):
        event = {"v": 1, "type": "event", "seq": 1, "topic": "session", "data": {"authRequired": True}}
        await ws.send(json.dumps(event))
        authenticated = False
        while True:
            try:
                request = json.loads(await ws.recv())
            except ConnectionClosed:  # Short-lived Go RPCs use CloseNow after the reply.
                return
            method, params = request["method"], request.get("params", {})
            assert request["v"] == 1 and request["type"] == "request" and isinstance(request["id"], str)
            reply = {"v": 1, "type": "response", "id": request["id"], "ok": True}
            if method == "auth.login" and params == {"password": self.password}:
                authenticated = True
                reply["result"] = {"authenticated": True}
            elif not authenticated:
                reply.update(ok=False, error={"code": "UNAUTHORIZED", "message": "Authentication is required"})
            elif method == "instances.list" and not params:
                reply["result"] = [
                    {"name": name, "status": state, "serial": "", "server": "", "region": "cn",
                     "currentTask": "Exercise" if state == "running" else None}
                    for name, state in self.states.items()
                ]
            elif method in ("scheduler.start", "scheduler.stop") and params == {"instance": "alpha"}:
                self.actions.append(method)
                self.states["alpha"] = "running" if method == "scheduler.start" else "stopped"
                reply["result"] = {"instance": "alpha", "status": self.states["alpha"], "revision": "1",
                                   "tasks": [], "resources": [], "emulator": {}}
            else:
                reply.update(ok=False, error={"code": "INVALID_REQUEST", "message": "Unsupported test RPC"})
            await ws.send(json.dumps(reply))


@asynccontextmanager
async def sandbox(go_binary: Path | None = None):
    """Launch the actual server with private storage and yield a logged-in admin client."""
    with tempfile.TemporaryDirectory(prefix="scrcpygate-redawn-") as tmp:
        with socket.socket() as sock:
            sock.bind((HOST, 0))
            port = str(sock.getsockname()[1])
        base = f"http://{HOST}:{port}"
        # An absent ADB_PATH falls back to the bundled adb. Use an existing inert
        # file and a private socket so neither backend can contact a host daemon.
        adb = Path(tmp, "no-adb")
        adb.touch()
        env = {key: os.environ[key] for key in ("PATH", "SYSTEMROOT") if key in os.environ}
        env.update(
            HOME=tmp, USERPROFILE=tmp, TMP=tmp, TEMP=tmp, PYTHONDONTWRITEBYTECODE="1",
            SCRCPYGATE_ROOT=str(ROOT), WEB_SCRCPY_DATA_DIR=str(Path(tmp, "data")),
            WEB_SCRCPY_INTERNAL_BIND=HOST, WEB_SCRCPY_INTERNAL_PORT=port, PUBLIC_BASE_URL=base,
            ADB_PATH=str(adb), ADB_SERVER_SOCKET=f"localfilesystem:{adb}", ADB_AUTOCONNECT="false",
            GEO_UPDATE_ENABLED="false", GEO_MODE="off", SESSION_COOKIE_SECURE="false",
            INITIAL_ADMIN_PASSWORD=secrets.token_urlsafe(24), ALAS_TOKEN_ENCRYPTION_KEY=secrets.token_hex(32),
            ALAS_ALLOWED_CIDRS=f"{HOST}/32",
        )
        python = sys.executable
        if not go_binary and os.name == "nt" and sys.prefix != sys.base_prefix:
            # A Windows venv's python.exe is a launcher. Own the real process so
            # terminate()/wait() also release the disposable SQLite files.
            python = sys._base_executable
            env["__PYVENV_LAUNCHER__"] = sys.executable
        command = ([str(go_binary.resolve()), "serve"] if go_binary else
                   [python, "-m", "uvicorn", "app.main:app", "--app-dir", str(ROOT),
                    "--host", HOST, "--port", port, "--log-level", "warning"])
        proc = subprocess.Popen(command, cwd=tmp, env=env, stdin=subprocess.DEVNULL)
        try:
            headers = {"Origin": base}
            async with httpx.AsyncClient(base_url=base, headers=headers, trust_env=False, timeout=10) as client:
                async with asyncio.timeout(20):
                    while proc.poll() is None:
                        try:
                            health = await client.get("/healthz", timeout=1)
                        except (httpx.ConnectError, httpx.ConnectTimeout):
                            await asyncio.sleep(0.1)
                            continue
                        assert health.raise_for_status().json()["ok"]
                        break
                    else:
                        raise RuntimeError(f"Gate exited before startup: {proc.returncode}")
                credentials = {"username": "admin", "password": env["INITIAL_ADMIN_PASSWORD"]}
                login = await client.post("/api/auth/login", json=credentials)
                client.headers["X-CSRF-Token"] = login.raise_for_status().json()["csrf_token"]
                yield client
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=5)
                    raise


async def check_panel(client, ui):
    page = (await client.get(PROXY + "?config=alpha")).raise_for_status()
    assert "redawn-fixture" in page.text and "data-scrcpygate-native-config" in page.text
    assert ui.password not in page.text
    url = client.base_url.copy_with(scheme="ws", path=PROXY + "api/v1/ws", query=b"config=alpha")
    headers = {"Cookie": "; ".join(f"{key}={value}" for key, value in client.cookies.items())}
    async with connect(str(url), origin=client.headers["Origin"], extra_headers=headers, close_timeout=2) as ws:
        session = json.loads(await asyncio.wait_for(ws.recv(), 5))
        assert (session["v"], session["type"], session["topic"]) == (1, "event", "session")
        assert session["data"]["authRequired"] is False
        await ws.send(json.dumps({"v": 1, "type": "request", "id": "list", "method": "instances.list", "params": {}}))
        reply = json.loads(await asyncio.wait_for(ws.recv(), 5))
        assert reply["ok"] and (reply["v"], reply["type"], reply["id"]) == (1, "response", "list")
        assert [item["name"] for item in reply["result"]] == ["alpha"]
        assert ui.password not in json.dumps([session, reply])
        # Even an admin's native tab remains scoped. The upstream would use
        # INVALID_REQUEST for unknown calls; these must be rejected by Gate.
        for method, params in [("config.get", {"instance": "beta"}), ("app.restart", {})]:
            await ws.send(json.dumps({"v": 1, "type": "request", "id": method, "method": method, "params": params}))
            denied = json.loads(await asyncio.wait_for(ws.recv(), 5))
            assert not denied["ok"] and denied["error"]["code"] == "FORBIDDEN"


async def check(go_binary):
    ui = WebUI()
    server = serve(ui.websocket, HOST, 0, process_request=ui.http, close_timeout=2)
    async with server as webui, sandbox(go_binary) as client:
        endpoint = f"http://{HOST}:{webui.sockets[0].getsockname()[1]}"
        settings = {"mode": "redawn", "base_url": endpoint}
        form = {**settings, "enabled": True, "webui_password": ui.password, "default_config": "alpha"}
        saved = await client.put(ADMIN, json=form)
        assert saved.raise_for_status().json()["ok"] and ui.password not in saved.text
        # Re-check without resending the secret, as the settings form does.
        probe = await client.post(ADMIN + "/check", json=settings)
        assert probe.raise_for_status().json()["ok"] and ui.health_checks and ui.password not in probe.text
        overview = (await client.get(ADMIN + "?refresh=1")).raise_for_status()
        assert ui.password not in overview.text and overview.json()["settings"]["mode"] == "redawn"
        status = overview.json()["status"]
        assert set(status["runtime_configs"]) == set(ui.states)
        assert {row["config"]: row["status"] for row in status["config_statuses"]} == ui.states
        for action, expected, task in (("start", "running", "Exercise"), ("stop", "stopped", "")):
            result = await client.post("/api/alas/toggle", json={"config": "alpha", "action": action})
            assert result.raise_for_status().json()["ok"]
            current = (await client.get("/api/alas/status?config=alpha")).raise_for_status().json()
            assert current["ok"] and (current["mode"], current["status"], current["task"]) == ("redawn", expected, task)
        assert ui.actions == ["scheduler.start", "scheduler.stop"]
        await check_panel(client, ui)
    backend = "Go" if go_binary else "Python"
    print(f"{backend} ReDawn OK: login, save, health, catalog, start/stop, embedded HTML and WS")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    backend = parser.add_mutually_exclusive_group(required=True)
    backend.add_argument("--python", action="store_true", help="serve app.main:app with the current interpreter")
    backend.add_argument("--go", type=Path, metavar="BINARY", help="serve a locally built ScrcpyGate executable")
    asyncio.run(check(parser.parse_args().go))
