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
VISIBILITY = ADMIN + "/redawn-visibility"
PROXY = "/alas/embed/proxy/"
TASKS = ("Main", "Daily", "Alas", "FutureTask", "Benchmark")


class WebUI:
    """Only the native HTTP pages and the authenticated v1 RPCs used by this flow."""

    def __init__(self):
        self.password = secrets.token_urlsafe(24)
        self.states = {"alpha": "stopped", "beta": "running"}
        self.tasks = {"alpha": "Exercise", "beta": "FutureTask"}
        self.actions = []
        self.health_checks = 0
        self.reject_catalog = False
        self.values = {name: {task: {"Scheduler": {"Enable": False}} for task in TASKS} for name in self.states}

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
            elif not authenticated or method == "instances.list" and self.reject_catalog:
                reply.update(ok=False, error={"code": "UNAUTHORIZED", "message": "Authentication is required"})
            elif method in ('app.restart', 'update.status', 'update.check', 'update.apply', 'settings.remote', 'settings.ocrRestart'):
                reply['result'] = {'fixture': method, 'params': params}
            elif method == 'background.access':
                reply['result'] = {'token': 'gallery-test-ticket'}
            elif method == "instances.list" and not params:
                reply["result"] = [
                    {"name": name, "status": state, "serial": "", "server": "", "region": "cn",
                     "currentTask": self.tasks[name] if state == "running" else None}
                    for name, state in self.states.items()
                ]
            elif method == "schema.get":
                # Benchmark occurs only in args. FutureTask is not in the shipped defaults.
                reply["result"] = {
                    "menu": {"Events": {"tasks": TASKS[:-1]}},
                    "args": {task: {"Scheduler": {"Enable": {"type": "checkbox"}}} for task in TASKS},
                    "translations": {
                        "Menu": {"Events": {"name": "活动"}},
                        "Task": {task: {"name": "新任务" if task == "FutureTask" else task} for task in TASKS},
                    },
                }
            elif method in ("config.get", "config.patch") and params.get("instance") in self.states:
                name = params["instance"]
                if method == "config.patch":
                    for change in params["changes"]:
                        task, section, key = change["path"].split(".")
                        self.values[name][task][section][key] = change["value"]
                reply["result"] = {"instance": name, "values": self.values[name], "options": {}, "revision": "1"}
            elif method in ("scheduler.start", "scheduler.stop") and params == {"instance": "alpha"}:
                self.actions.append(method)
                self.states["alpha"] = "running" if method == "scheduler.start" else "stopped"
                reply["result"] = {"instance": "alpha", "status": self.states["alpha"], "revision": "1",
                                   "tasks": [], "resources": [], "emulator": {}}
            else:
                reply.update(ok=False, error={"code": "INVALID_REQUEST", "message": "Unsupported test RPC"})
            await ws.send(json.dumps(reply))


@asynccontextmanager
async def sandbox(go_binary: Path | None = None, *, initial_setup: bool = False):
    """Yield a logged-in admin, or (anonymous client, data directory) for first-run checks."""
    with tempfile.TemporaryDirectory(prefix="scrcpygate-redawn-") as tmp:
        with socket.socket() as sock:
            sock.bind((HOST, 0))
            port = str(sock.getsockname()[1])
        base = f"http://{HOST}:{port}"
        # An absent ADB_PATH falls back to the bundled adb. Use an existing inert
        # file and a private socket so neither backend can contact a host daemon.
        adb = Path(tmp, "no-adb")
        adb.touch()
        data_dir = Path(tmp, "data")
        env = {key: os.environ[key] for key in ("PATH", "SYSTEMROOT") if key in os.environ}
        env.update(
            HOME=tmp, USERPROFILE=tmp, TMP=tmp, TEMP=tmp, PYTHONDONTWRITEBYTECODE="1",
            SCRCPYGATE_ROOT=str(ROOT), WEB_SCRCPY_DATA_DIR=str(data_dir),
            WEB_SCRCPY_INTERNAL_BIND=HOST, WEB_SCRCPY_INTERNAL_PORT=port, PUBLIC_BASE_URL=base,
            ADB_PATH=str(adb), ADB_SERVER_SOCKET=f"localfilesystem:{adb}", ADB_AUTOCONNECT="false",
            GEO_UPDATE_ENABLED="false", GEO_MODE="off", SESSION_COOKIE_SECURE="false",
            ALAS_TOKEN_ENCRYPTION_KEY=secrets.token_hex(32), ALAS_ALLOWED_CIDRS=f"{HOST}/32",
        )
        if initial_setup:
            # Allow only the local fixture proxy and keep negative cases below the PoW/lockout thresholds.
            env.update(TRUST_PROXY="true", TRUSTED_PROXY_IPS=HOST,
                       LOGIN_CAPTCHA_AFTER_FAILURES="5", LOGIN_RATE_LIMIT_MAX="6")
        else:
            env["INITIAL_ADMIN_PASSWORD"] = secrets.token_urlsafe(24)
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
                if initial_setup:
                    yield client, data_dir
                    return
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


@asynccontextmanager
async def panel(client, ui, **selection):
    redirect = await client.get("/alas/embed/", params={**selection, "standalone": "1"})
    assert redirect.status_code == 303
    target = client.base_url.join(redirect.headers["location"])
    assert target.copy_with(query=None) == client.base_url.join(PROXY) and target.params == httpx.QueryParams(selection)
    page = (await client.get(target)).raise_for_status()
    assert "redawn-fixture" in page.text and "data-scrcpygate-native-config" in page.text
    assert ui.password not in page.text and "<iframe" not in page.text
    injected, _ = json.JSONDecoder().raw_decode(page.text.split("window.__REDawnGate=", 1)[1])
    assert all(injected[key] == value for key, value in selection.items())
    url = target.copy_with(scheme="ws", path=PROXY + "api/v1/ws")
    headers = {"Cookie": "; ".join(f"{key}={value}" for key, value in client.cookies.items())}
    async with connect(str(url), origin=client.headers["Origin"], extra_headers=headers, close_timeout=2) as ws:
        session = json.loads(await asyncio.wait_for(ws.recv(), 5))
        assert (session["v"], session["type"], session["topic"]) == (1, "event", "session")
        assert session["data"]["authRequired"] is False and ui.password not in json.dumps(session)

        async def rpc(method, *, denied=False, **params):
            await ws.send(json.dumps({"v": 1, "type": "request", "id": method, "method": method, "params": params}))
            reply = json.loads(await asyncio.wait_for(ws.recv(), 5))
            assert (reply["v"], reply["type"], reply["id"]) == (1, "response", method)
            assert ui.password not in json.dumps(reply)
            if denied:
                # Unsupported upstream calls return INVALID_REQUEST, not FORBIDDEN.
                assert not reply["ok"] and reply["error"]["code"] == "FORBIDDEN", method
                return
            assert reply["ok"], (method, reply.get("error"))
            return reply["result"]

        yield rpc


async def check_viewer(viewer, ui, device_id, visible, hidden):
    task = "FutureTask" if "FutureTask" in visible else ""
    selection = {"config": "beta", "device_id": device_id}
    status = await viewer.get("/api/alas/status", params=selection)
    assert status.raise_for_status().json()["task"] == task
    snapshot = await viewer.get("/api/workbench/snapshot", params=selection)
    assert snapshot.raise_for_status().json()["alas"]["task"] == task
    async with panel(viewer, ui, **selection) as rpc:
        rows = await rpc("instances.list")
        assert [(row["name"], row.get("currentTask") or "") for row in rows] == [("beta", task)]
        await rpc("config.get", instance="alpha", denied=True)
        for method in ('app.restart', 'update.status', 'update.check', 'update.apply', 'settings.remote', 'settings.ocrRestart'):
            await rpc(method, denied=True)
        assert not (await rpc('background.access')).get('token')
        schema = await rpc("schema.get")
        assert set(schema["menu"]["Events"]["tasks"]) == visible
        assert set(schema["args"]) == set(schema["translations"]["Task"]) == visible
        config = await rpc("config.get", instance="beta")
        assert set(config["values"]) == visible
        change = {"path": f"{hidden}.Scheduler.Enable", "value": True, "expected": False}
        await rpc("config.patch", instance="beta", changes=[change], denied=True)
        await rpc("tasks.run", instance="beta", task=hidden, denied=True)
        if "FutureTask" in visible:
            change["path"] = "FutureTask.Scheduler.Enable"
            result = await rpc("config.patch", instance="beta", changes=[change])
            assert set(result["values"]) == visible and result["values"]["FutureTask"]["Scheduler"]["Enable"] is True


async def check_visibility(admin, viewer, ui, device_id):
    def items(data):
        return {item["id"]: item for group in data["groups"] for item in group["items"]}

    def update(data, rules):
        return {"username": data["username"], "revision": data["revision"], "rules": rules}

    initial = (await admin.get(VISIBILITY)).raise_for_status().json()
    assert initial["mode"] == "redawn" and initial["username"] == ""
    tasks = items(initial)
    assert set(tasks) == set(TASKS) and initial["groups"][0]["label"] == "活动"
    assert tasks["FutureTask"]["label"] == "新任务"
    assert {key for key, row in tasks.items() if row["default_visible"]} == {"Main", "Daily"}
    await check_viewer(viewer, ui, device_id, {"Main", "Daily"}, "FutureTask")

    rules = update(initial, {"Main": False, "FutureTask": True})
    assert (await viewer.get(VISIBILITY)).status_code == 403
    assert (await viewer.put(VISIBILITY, json=rules)).status_code == 403
    assert (await admin.put(VISIBILITY, json=rules, headers={"X-CSRF-Token": ""})).status_code == 400
    (await admin.put(VISIBILITY, json=rules)).raise_for_status()
    assert (await admin.put(VISIBILITY, json=update(initial, {}))).status_code == 409
    personal = (await admin.get(VISIBILITY, params={"username": "viewer"})).raise_for_status().json()
    inherited = items(personal)["FutureTask"]
    assert personal["username"] == "viewer" and inherited["override"] is None
    assert inherited["global_visible"] is True and inherited["enabled"] is True
    await check_viewer(viewer, ui, device_id, {"Daily", "FutureTask"}, "Main")

    # The admin can switch from an unbound initial selection and read even hidden tasks.
    async with panel(admin, ui, config="alpha") as rpc:
        assert {row["name"] for row in await rpc("instances.list")} == set(ui.states)
        other = await rpc("config.get", instance="beta")
        assert other["instance"] == "beta" and set(other["values"]) == set(TASKS)
        for method in ('app.restart', 'update.status', 'update.check', 'settings.ocrRestart'):
            assert (await rpc(method))['fixture'] == method
        assert (await rpc('update.apply', confirmationId='sample'))['params'] == {'confirmationId': 'sample'}
        assert (await rpc('settings.remote', values={'EnableRemoteAccess': False}))['params']['values']['EnableRemoteAccess'] is False
        assert (await rpc('background.access'))['token'] == 'gallery-test-ticket'

    overrides = update(personal, {"Main": True, "FutureTask": False})
    saved = (await admin.put(VISIBILITY, json=overrides)).raise_for_status().json()
    assert items(saved)["FutureTask"]["override"] is False and items(saved)["Main"]["override"] is True
    await check_viewer(viewer, ui, device_id, {"Main", "Daily"}, "FutureTask")
    reset = (await admin.put(VISIBILITY, json=update(saved, {}))).raise_for_status().json()
    assert all(row["override"] is None for row in items(reset).values())
    assert {key for key, row in items(reset).items() if row["enabled"]} == {"Daily", "FutureTask"}


async def check_panel(admin, ui):
    credentials = {"username": "viewer", "password": secrets.token_urlsafe(24)}
    (await admin.put("/api/admin/users", json=credentials)).raise_for_status()
    # Reserve a non-listening loopback port: both device monitors stop before invoking ADB.
    with socket.socket() as offline:
        offline.bind((HOST, 0))
        device = await admin.put("/api/admin/devices", json={"address": f"{HOST}:{offline.getsockname()[1]}"})
        binding = {"device_id": device.raise_for_status().json()["device_id"], "config_name": "beta",
                   "grant_view": True, "can_edit": True, "can_run": True, "is_default": True}
        for user in ("admin", "viewer"):
            (await admin.put(ADMIN + "/permissions", json={**binding, "username": user})).raise_for_status()
        catalog = (await admin.get("/api/alas/configs")).raise_for_status().json()
        assert [row["config_name"] for row in catalog["configs"]] == ["beta", "alpha"]
        bound, extra = catalog["configs"]
        assert catalog["default_config"] == "beta" and not bound.get("admin_fallback")
        assert extra["admin_fallback"] and extra["can_run"] and extra["can_edit"]
        async with httpx.AsyncClient(base_url=admin.base_url, headers={"Origin": admin.headers["Origin"]},
                                     trust_env=False, timeout=10) as viewer:
            login = await viewer.post("/api/auth/login", json=credentials)
            viewer.headers["X-CSRF-Token"] = login.raise_for_status().json()["csrf_token"]
            rows = (await viewer.get("/api/alas/configs")).raise_for_status().json()["configs"]
            assert [row["config_name"] for row in rows] == ["beta"]
            wrong = {"config": "alpha", "device_id": rows[0]["device_id"], "standalone": "1"}
            assert (await viewer.get("/alas/embed/", params=wrong)).status_code == 403
            await check_visibility(admin, viewer, ui, rows[0]["device_id"])
            return rows[0]["device_id"]


async def check_credential_change(client, ui, form, device_id):
    # A refusal after a successful login is not a password error.
    ui.reject_catalog = True
    probe = (await client.post(ADMIN + "/check", json={"mode": "redawn"})).raise_for_status()
    assert probe.json()["state"] == "invalid_response"
    ui.reject_catalog = False
    ui.password = secrets.token_urlsafe(24)
    for url in (ADMIN + "?refresh=1", "/api/admin/overview/alas?runtime=1"):
        before = ui.health_checks
        result = (await client.get(url)).raise_for_status()
        assert ui.health_checks == before + 1, "repeated a rejected login for a saved binding"
        assert form["webui_password"] not in result.text and ui.password not in result.text
        data = result.json()
        if url.startswith(ADMIN):
            data = data["status"]
            assert data["connection_state"] == "token_invalid"
        assert not data["ok"] and data["status"] == "unknown" and not data["config_statuses"]
        assert "beta" in data["bound_configs"]
    selection = {"config": "beta", "device_id": device_id}
    url = client.base_url.copy_with(scheme="ws", path=PROXY + "api/v1/ws", params=selection)
    headers = {"Cookie": "; ".join(f"{k}={v}" for k, v in client.cookies.items())}
    async with connect(str(url), origin=client.headers["Origin"], extra_headers=headers, close_timeout=2) as ws:
        await asyncio.wait_for(ws.wait_closed(), 5)
        assert ws.close_code == 4502 and ui.password not in ws.close_reason
    saved = await client.put(ADMIN, json={**form, "webui_password": ui.password})
    assert saved.raise_for_status().json()["status"]["connection_state"] == "connected"
    async with panel(client, ui, **selection) as rpc:
        assert await rpc("instances.list")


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
        device_id = await check_panel(client, ui)
        await check_credential_change(client, ui, form, device_id)
    backend = "Go" if go_binary else "Python"
    print(f"{backend} ReDawn OK: login, save, health, catalog, start/stop, standalone panel, WS scopes and task rules")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    backend = parser.add_mutually_exclusive_group(required=True)
    backend.add_argument("--python", action="store_true", help="serve app.main:app with the current interpreter")
    backend.add_argument("--go", type=Path, metavar="BINARY", help="serve a locally built ScrcpyGate executable")
    asyncio.run(check(parser.parse_args().go))
