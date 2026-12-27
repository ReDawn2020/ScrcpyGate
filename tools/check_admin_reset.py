"""Exercise Python administrator recovery against a disposable database."""

import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parents[1]


def check(directory):
    os.environ.update(WEB_SCRCPY_DATA_DIR=directory, MIN_PASSWORD_LENGTH="16",
                      INITIAL_ADMIN_PASSWORD=secrets.token_urlsafe(24), INITIAL_ADMIN_PASSWORD_FILE="",
                      SCRCPYGATE_SHOW_GENERATED_PASSWORD="false")
    sys.path.insert(0, str(ROOT))
    from app import storage

    def reset(line, *args, expected=0, show=False):
        result = subprocess.run(
            [sys.executable, "-m", "app.cli", "reset-admin", *args], cwd=ROOT,
            env={**os.environ, "SCRCPYGATE_SHOW_GENERATED_PASSWORD": str(show)},
            input=line, capture_output=True, timeout=20,
        )
        assert result.returncode == expected, result.returncode
        if line:
            assert line.rstrip(b"\r\n") not in result.stdout + result.stderr
        if args or expected:
            assert not result.stdout
        return result.stdout.strip().decode()

    owner = "custom-admin-account"
    new = "  新密码-" + secrets.token_urlsafe(24) + "  "
    raw = new.encode() + b"\r\n"
    reset(raw, expected=2)
    reset(raw, "--stdin", "extra", expected=2, show=True)
    for bad in (b"", b"only-12-chars", raw[:-2] + b"\xff", b"x" * 65536):
        reset(bad, "--stdin", expected=2)
    assert not storage.DB_PATH.exists()
    reset(raw, "--stdin", expected=1)
    assert storage.admin_setup_pending() and not storage.get_user("admin")
    storage.upsert_user("viewer", secrets.token_urlsafe(24), "user")
    reset(raw, "--stdin", expected=1)
    assert not storage.get_user("admin")
    old = secrets.token_urlsafe(24)
    storage.upsert_user(owner, old, "admin", must_change_password=True)
    storage.set_password_reminder(owner, True)
    sessions = [storage.create_session(owner)["sid"] for _ in range(2)]
    viewer = storage.create_session("viewer")["sid"]
    reset(owner.upper().encode(), "--stdin", expected=2)
    assert storage.authenticate(owner, old) and all(storage.get_session(sid) for sid in sessions)
    reset(raw, "--stdin")
    account = storage.authenticate(owner, new)
    assert account and not account["must_change_password"] and not account["password_reminder_pending"]
    assert not storage.authenticate(owner, old) and not storage.INITIAL_ADMIN_PASSWORD_FILE.exists()
    assert storage.get_session(viewer) and all(not storage.get_session(sid) for sid in sessions)
    storage.upsert_user("second", secrets.token_urlsafe(24), "admin")
    reset(raw, "--stdin", expected=1)
    storage.upsert_user("admin", secrets.token_urlsafe(24), "admin")
    reset(raw, "--stdin", show=True)
    assert storage.authenticate("admin", new)
    generated = reset(b"", show=True)
    assert generated and storage.authenticate("admin", generated)["must_change_password"]


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="scrcpygate-admin-reset-") as temp:
        check(temp)
    print("Python administrator reset OK")
