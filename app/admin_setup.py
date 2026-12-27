"""One-time first-administrator state shared with the Go server."""

import logging
import os
import re
import secrets
import sqlite3
import stat

from . import storage_core


PENDING_KEY = "_admin_setup_pending"
CODE_FILE = "admin_setup_code.txt"


def pending(conn: sqlite3.Connection) -> bool:
    # Empty users alone is not evidence of a fresh installation. The marker
    # exists only from initial schema creation through the first account write.
    return conn.execute(
        "SELECT 1 FROM settings WHERE key=? AND value='1' AND NOT EXISTS (SELECT 1 FROM users)",
        (PENDING_KEY,),
    ).fetchone() is not None


def read_code() -> bytes:
    path = storage_core.DATA_DIR / CODE_FILE
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
        raise OSError("unsafe administrator setup file")
    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0)
    with os.fdopen(os.open(path, flags), "rb") as handle:
        opened = os.fstat(handle.fileno())
        if not os.path.samestat(info, opened) or not stat.S_ISREG(opened.st_mode):
            raise OSError("unsafe administrator setup file")
        if os.name == "posix" and stat.S_IMODE(opened.st_mode) != 0o600:
            raise OSError("administrator setup file must have mode 0600")
        raw = handle.read(35)
    if not re.fullmatch(rb"[A-Za-z0-9_-]{32}(?:\r?\n)?", raw):
        raise OSError("invalid administrator setup file")
    return raw[:32]


def ensure_code() -> None:
    """Only called under the startup and DB writer locks, never on a request."""
    path = storage_core.DATA_DIR / CODE_FILE
    try:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except FileExistsError:
        read_code()  # refuse links or malformed files, never rotate on restart
        return
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(secrets.token_urlsafe(24).encode("ascii") + b"\n")
            handle.flush()
            os.fsync(handle.fileno())
    except OSError:
        path.unlink(missing_ok=True)
        raise


def remove_code() -> None:
    # Call after the DB commit. A cleanup failure cannot re-open setup, and a
    # later startup with an existing user retries this operation.
    try:
        (storage_core.DATA_DIR / CODE_FILE).unlink(missing_ok=True)
    except OSError:
        logging.getLogger(__name__).warning("ADMIN_SETUP_CODE_CLEANUP_FAILED")
