"""Check first-run admin creation on disposable loopback Go servers.

    python tools/check_initial_setup.py --go path/to/scrcpygate
"""

import argparse
import asyncio
from contextlib import asynccontextmanager, closing
import json
import os
from pathlib import Path
import secrets
import socket
import sqlite3
import subprocess
import tempfile

import httpx
from websockets.legacy.client import connect


ROOT = Path(__file__).resolve().parents[1]
HOST = "127.0.0.1"
STATUS = "/api/auth/challenge?status=1"
LOGIN = "/api/auth/login"


def parse_binary(description):
    parser = argparse.ArgumentParser(description=description)
    parser.add_argument("--go", "--binary", type=Path, required=True, metavar="BINARY",
                        help="serve a locally built ScrcpyGate executable")
    return parser.parse_args().go


@asynccontextmanager
async def sandbox(
    go_binary: Path, *, initial_setup: bool = False, root: Path = ROOT, capsule_dir: Path | None = None
):
    """Start a private Go server and yield its HTTP client and data directory."""
    with tempfile.TemporaryDirectory(prefix="scrcpygate-check-") as tmp:
        with socket.socket() as sock:
            sock.bind((HOST, 0))
            port = str(sock.getsockname()[1])
        base = f"http://{HOST}:{port}"
        # An absent ADB_PATH falls back to the bundled adb. Use an existing inert
        # file and a private socket to avoid contacting a host daemon.
        adb = Path(tmp, "no-adb")
        adb.touch()
        data_dir = Path(tmp, "data")
        env = {key: os.environ[key] for key in ("PATH", "SYSTEMROOT") if key in os.environ}
        env.update(
            HOME=tmp, USERPROFILE=tmp, TMP=tmp, TEMP=tmp,
            SCRCPYGATE_ROOT=str(root), WEB_SCRCPY_DATA_DIR=str(data_dir),
            WEB_SCRCPY_INTERNAL_BIND=HOST, WEB_SCRCPY_INTERNAL_PORT=port, PUBLIC_BASE_URL=base,
            ADB_PATH=str(adb), ADB_SERVER_SOCKET=f"localfilesystem:{adb}", ADB_AUTOCONNECT="false",
            SESSION_COOKIE_SECURE="false",
            ALAS_TOKEN_ENCRYPTION_KEY=secrets.token_hex(32), ALAS_ALLOWED_CIDRS=f"{HOST}/32",
        )
        if capsule_dir is not None:
            # Keep localfilesystem: so Go invokes only the fake CLI, never a host ADB daemon.
            env.update(ADB_PATH=str(ROOT / "tools/fixtures/capsule-adb"), SG_SMOKE_FIXTURES=str(capsule_dir),
                       SCRCPY_CODEC_PROBE="false", SG_RTC_ENABLED="false")
        if initial_setup:
            # Allow only the local fixture proxy and keep negative cases below the PoW/lockout thresholds.
            env.update(TRUST_PROXY="true", TRUSTED_PROXY_IPS=HOST,
                       LOGIN_CAPTCHA_AFTER_FAILURES="5", LOGIN_RATE_LIMIT_MAX="6")
        else:
            env["INITIAL_ADMIN_PASSWORD"] = secrets.token_urlsafe(24)
        proc = subprocess.Popen([str(go_binary.resolve()), "serve"], cwd=tmp, env=env, stdin=subprocess.DEVNULL)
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
                subprocess.run([str(go_binary.resolve()), "healthcheck"], cwd=tmp, env=env, timeout=8, check=True)
                if not initial_setup:
                    credentials = {"username": "admin", "password": env["INITIAL_ADMIN_PASSWORD"]}
                    login = await client.post(LOGIN, json=credentials)
                    client.headers["X-CSRF-Token"] = login.raise_for_status().json()["csrf_token"]
                yield client, data_dir
                assert proc.poll() is None, "Go server exited unexpectedly"
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=5)
                    raise
                if os.name == "posix":
                    assert proc.returncode == 0, f"Unclean Go shutdown: {proc.returncode}"


def users(data_dir):
    uri = (data_dir / "webscrcpy.db").resolve().as_uri() + "?mode=ro"
    with closing(sqlite3.connect(uri, uri=True)) as db:
        assert db.execute("PRAGMA user_version").fetchone() == (4,)
        for name in ("mirror-history.sqlite3", "codec-cache.db"):
            assert not (data_dir / name).exists(), f"fresh setup unexpectedly created {name}"
        return db.execute("SELECT username, role FROM users").fetchall()


async def rejected(client, payload, status, code):
    response = await client.post(LOGIN, json=payload)
    assert response.status_code == status, (code, response.status_code)
    assert response.json()["code"] == code, response.json().get("code")


async def check_setup(go_binary, proxied):
    async with sandbox(go_binary, initial_setup=True) as (client, data_dir):
        if proxied:
            # Keep the same loopback peer: the proxy header alone must require a code.
            client.headers["X-Forwarded-Proto"] = "http"
        path = data_dir / "admin_setup_code.txt"
        code = path.read_text(encoding="utf-8").strip()
        assert code and not users(data_dir)
        assert not (data_dir / "initial_admin_password.txt").exists()
        response = (await client.get(STATUS)).raise_for_status()
        state = response.json()
        assert state["setup_required"] is True and state["setup_code_required"] is proxied
        assert type(state["min_password_length"]) is int and state["min_password_length"] > 0
        assert code not in response.text

        credentials = {"username": "firstowner", "password": secrets.token_urlsafe(24)}
        form = {**credentials, "setup": True, "confirm_password": credentials["password"]}
        ordinary = await client.post(LOGIN, json=credentials)
        assert ordinary.status_code in (400, 401, 403, 409), ordinary.status_code
        assert not users(data_dir)
        if proxied:
            await rejected(client, form, 403, "SETUP_CODE_INVALID")
            wrong = ("2" if code[0] != "2" else "3") + code[1:]
            await rejected(client, {**form, "setup_code": wrong}, 403, "SETUP_CODE_INVALID")
            form["setup_code"] = code
        # Even a correct setup code does not replace the browser origin.
        origin = client.headers.pop("Origin")
        missing = await client.post(LOGIN, json=form)
        assert missing.status_code == 403 and missing.json().get("detail") == "origin required"
        for invalid in ("", "null", "https://elsewhere.invalid"):
            assert (await client.post(LOGIN, json=form, headers={"Origin": invalid})).status_code == 403
        client.headers["Origin"] = origin
        await rejected(client, {**form, "confirm_password": credentials["password"] + "x"}, 400, "SETUP_INVALID")
        assert not users(data_dir) and path.read_text(encoding="utf-8").strip() == code

        login = (await client.post(LOGIN, json=form)).raise_for_status().json()
        assert login["user"]["username"] == credentials["username"] and login["user"]["role"] == "admin"
        me = (await client.get("/api/me")).raise_for_status().json()
        assert login["csrf_token"] and me["csrf_token"] == login["csrf_token"]
        assert not path.exists()
        client.cookies.clear()
        state = (await client.get(STATUS)).raise_for_status().json()
        assert state.get("setup_required", False) is False
        await rejected(client, {**form, "username": "secondowner"}, 409, "SETUP_CLOSED")
        del client.headers["Origin"]  # Ordinary login remains usable by non-browser clients.
        again = (await client.post(LOGIN, json=credentials)).raise_for_status().json()
        assert again["user"]["username"] == credentials["username"] and again["csrf_token"]
        assert users(data_dir) == [(credentials["username"], "admin")] and not path.exists()


async def check(go_binary):
    for proxied in (False, True):
        await check_setup(go_binary, proxied)
    async with sandbox(go_binary) as (admin, _):
        assert (await admin.get("/api/devices")).raise_for_status().json()["devices"] == []
        origin = admin.headers["Origin"]
        cookie = "; ".join(f"{key}={value}" for key, value in admin.cookies.items())
        async with connect("ws" + origin[4:] + "/ws/events", origin=origin,
                           extra_headers={"Cookie": cookie}, open_timeout=5, close_timeout=2) as events:
            hello = json.loads(await asyncio.wait_for(events.recv(), timeout=5))
            assert (hello["type"], hello["username"]) == ("hello", "admin")
        assert (await admin.post("/api/auth/logout")).raise_for_status().json()["ok"]
        assert (await admin.get("/api/me")).status_code == 401
        state = (await admin.get(STATUS)).raise_for_status().json()
        assert state.get("setup_required", False) is False
    print("Go initial setup OK: direct, proxy, single admin, preset login, healthcheck, events, logout")


if __name__ == "__main__":
    asyncio.run(check(parse_binary(__doc__)))
