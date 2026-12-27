"""Check first-run admin creation on disposable loopback servers.

    python tools/check_initial_setup.py --python
    python tools/check_initial_setup.py --go path/to/scrcpygate
"""

import argparse
import asyncio
from contextlib import closing
from pathlib import Path
import secrets
import sqlite3

if __package__:
    from .check_redawn_integration import sandbox
else:
    from check_redawn_integration import sandbox


STATUS = "/api/auth/challenge?status=1"
LOGIN = "/api/auth/login"


def users(data_dir):
    uri = (data_dir / "webscrcpy.db").resolve().as_uri() + "?mode=ro"
    with closing(sqlite3.connect(uri, uri=True)) as db:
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
    async with sandbox(go_binary) as admin:
        admin.cookies.clear()
        state = (await admin.get(STATUS)).raise_for_status().json()
        assert state.get("setup_required", False) is False
    print(f"{'Go' if go_binary else 'Python'} initial setup OK: direct, proxy, session, single admin, preset login")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    backend = parser.add_mutually_exclusive_group(required=True)
    backend.add_argument("--python", action="store_true", help="serve app.main:app with the current interpreter")
    backend.add_argument("--go", type=Path, metavar="BINARY", help="serve a locally built ScrcpyGate executable")
    asyncio.run(check(parser.parse_args().go))
