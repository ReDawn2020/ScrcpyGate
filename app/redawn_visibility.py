"""ReDawn task visibility: exact-ID, default-deny snapshots and admin editing."""

from __future__ import annotations

import json
import re
import sqlite3
from dataclasses import dataclass, field
from functools import lru_cache
from pathlib import Path

from fastapi import HTTPException

from . import alas, i18n, redawn, storage


_PREFIX = "redawn_task_rules:"
_POLICY = Path(__file__).resolve().parents[1] / "static" / "shared" / "redawn-policy.json"
_IDENTIFIER = re.compile(r"[A-Za-z][A-Za-z0-9_]{0,127}")
_MAX_TASKS = 4096
_MAX_REVISION = (1 << 63) - 1  # Same on-disk counter as the Go server.


def _valid_id(key: object) -> bool:
    return (isinstance(key, str) and key not in {"prototype", "constructor"}
            and _IDENTIFIER.fullmatch(key) is not None)


def _valid_rules(rules: object) -> bool:
    return isinstance(rules, dict) and all(_valid_id(k) and type(v) is bool for k, v in rules.items())


def _unique_object(pairs: list) -> dict:
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("duplicate visibility field")
    return result


@dataclass(frozen=True)
class TaskRules:
    visible_keys: frozenset[str]
    hidden_keys: frozenset[str]
    revision: str

    def visible(self, task: str) -> bool:
        return isinstance(task, str) and task in self.visible_keys


@lru_cache(maxsize=1)
def default_rules() -> TaskRules:
    """Only the packaged baseline is static. Never cache a schema or account rules."""
    policy = json.loads(_POLICY.read_text(encoding="utf-8"), object_pairs_hook=_unique_object)
    if not isinstance(policy, dict):
        raise ValueError("invalid ReDawn task baseline")
    visible, hidden = policy.get("defaultVisible"), policy.get("hidden")
    if (not isinstance(visible, list) or not visible or not isinstance(hidden, list) or not hidden
            or not all(map(_valid_id, visible + hidden)) or set(visible).intersection(hidden)):
        raise ValueError("invalid ReDawn task baseline")
    return TaskRules(frozenset(visible), frozenset(hidden), "0:0")


@dataclass
class _Layer:
    revision: int = 0
    rules: dict[str, bool] = field(default_factory=dict)


def _decode(raw: str) -> _Layer:
    # Corruption must not silently reinstate access or bypass a revision check.
    data = json.loads(raw, object_pairs_hook=_unique_object)
    if (not isinstance(data, dict) or set(data) != {"version", "revision", "rules"}
            or type(data["version"]) is not int or data["version"] != 1
            or type(data["revision"]) is not int or not 0 < data["revision"] <= _MAX_REVISION
            or not _valid_rules(data["rules"])):
        raise ValueError("invalid ReDawn task overrides")
    return _Layer(data["revision"], data["rules"])


def _read_layers(conn: sqlite3.Connection, username: str) -> tuple[_Layer, _Layer]:
    key = _PREFIX + username
    rows = dict(conn.execute("SELECT key,value FROM settings WHERE key IN (?,?)", (_PREFIX, key)))
    return (_decode(rows[_PREFIX]) if _PREFIX in rows else _Layer(),
            _decode(rows[key]) if username and key in rows else _Layer())


def _revision(shared: _Layer, personal: _Layer) -> str:
    return f"{shared.revision}:{personal.revision}"


def load_rules(username: str) -> TaskRules:
    """One consistent two-key read. No RPC or user-controlled case folding."""
    with storage.db_connect() as conn:
        shared, personal = _read_layers(conn, username)
    base = default_rules()
    effective = dict.fromkeys(base.visible_keys, True)
    effective.update(dict.fromkeys(base.hidden_keys, False))
    effective.update(shared.rules)
    effective.update(personal.rules)
    visible = frozenset(key for key, enabled in effective.items() if enabled)
    return TaskRules(visible, frozenset(effective) - visible, _revision(shared, personal))


def revision_is_current(username: str, revision: str) -> bool:
    """Read only two counters, without rebuilding task maps for each socket frame."""
    key = _PREFIX + username
    try:
        with storage.db_connect() as conn:
            versions = dict(conn.execute(
                """SELECT key, CASE WHEN json_type(value, '$.version')='integer'
                       AND json_extract(value, '$.version')=1 AND json_type(value, '$.rules')='object'
                       AND json_type(value, '$.revision')='integer' THEN json_extract(value, '$.revision') END
                   FROM settings WHERE key IN (?,?)""", (_PREFIX, key),
            ))
    except (sqlite3.Error, OSError):
        return False
    if any(type(n) is not int or n <= 0 for n in versions.values()):
        return False
    return revision == f"{versions.get(_PREFIX, 0)}:{versions.get(key, 0) if username else 0}"


def _label(translations: dict, kind: str, key: str) -> str:
    section = translations.get(kind)
    entry = section.get(key) if isinstance(section, dict) else None
    name = entry.get("name") if isinstance(entry, dict) else None
    text = name.strip() if isinstance(name, str) else ""
    return text if text and len(text) <= 128 and text.isprintable() else key


def _groups(schema: object) -> list[dict]:
    """Project the ordered menu and orphan args without returning argument data."""
    if (not isinstance(schema, dict) or not isinstance(schema.get("menu"), dict)
            or not isinstance(schema.get("args"), dict)):
        raise ValueError("missing task catalog")
    args = schema["args"]
    if len(args) > _MAX_TASKS or any(not _valid_id(k) or not isinstance(v, dict) for k, v in args.items()):
        raise ValueError("invalid task arguments")
    translations = schema.get("translations")
    if not isinstance(translations, dict):
        translations = {}
    seen = set()
    groups = []

    def append_group(group_id: str, label: str, tasks: list) -> None:
        items = []
        for task in tasks:
            if not _valid_id(task):
                raise ValueError("invalid task ID")
            if task in seen:
                continue
            seen.add(task)
            if len(seen) > _MAX_TASKS:
                raise ValueError("oversized task catalog")
            items.append({"id": task, "label": _label(translations, "Task", task)})
        if items:
            groups.append({"id": group_id, "label": label, "items": items})

    for key, group in schema["menu"].items():
        if not _valid_id(key) or not isinstance(group, dict) or not isinstance(group.get("tasks"), list):
            raise ValueError("invalid task menu")
        append_group(key, _label(translations, "Menu", key), group["tasks"])
    append_group("_extra", "其他任务", sorted(args.keys() - seen))
    if not groups:
        raise ValueError("empty task catalog")
    return groups


def _fetch_groups(settings: dict) -> list[dict]:
    if (settings["mode"] != "redawn" or not settings["enabled"] or not settings["token_set"]
            or settings.get("token_error")):
        raise HTTPException(503, "请先启用并验证 ReDawnUI 连接")
    try:
        return _groups(redawn.rpc(settings["base_url"], settings["token"], "schema.get", {"language": "zh-CN"}))
    except (redawn.RedawnError, ValueError, OSError, RecursionError):
        raise HTTPException(502, "无法读取 ReDawnUI 任务目录，请检查连接和版本") from None


def parse_update(body: bytes) -> dict:
    """Require an explicit scope even on reset; a missing username must not mean global."""
    try:
        payload = json.loads(body, object_pairs_hook=_unique_object)
    except (ValueError, RecursionError):
        raise HTTPException(400, i18n.translate("server.error.invalid_json")) from None
    if (not isinstance(payload, dict) or set(payload) != {"username", "revision", "rules"}
            or not isinstance(payload["username"], str)
            or not isinstance(payload["revision"], str) or not payload["revision"]
            or not _valid_rules(payload["rules"]) or len(payload["rules"]) > _MAX_TASKS):
        raise HTTPException(400, i18n.translate("server.error.invalid_request"))
    return payload


def _check_user(conn: sqlite3.Connection, username: str) -> None:
    if (len(username) > 64 or username in {".", ".."} or not username.isprintable()
            or any(ch.isspace() or ch in "/\\" for ch in username)
            or not conn.execute("SELECT 1 FROM users WHERE username=? AND role='user'", (username,)).fetchone()):
        raise HTTPException(400, i18n.translate("server.error.invalid_username"))


def _check_context(conn: sqlite3.Connection, settings: dict, session_hash: str) -> None:
    # The authorizing session and endpoint may change during a slow RPC. Check
    # again under the write transaction, without relying on request.state caches.
    active = conn.execute(
        """SELECT 1 FROM sessions s JOIN users u ON u.username=s.username
           WHERE s.sid=? AND u.role='admin' AND u.enabled=1 AND u.must_change_password=0
             AND MIN(s.expires_at,s.idle_expires_at,s.absolute_expires_at)>?""",
        (session_hash, storage.now_ts()),
    ).fetchone()
    current = alas._settings(True)
    fields = ("enabled", "mode", "base_url", "token_set", "token_error", "token")
    if not active or any(current.get(key) != settings.get(key) for key in fields):
        raise HTTPException(409, "管理员会话或 ReDawnUI 连接已变更，请刷新后重试")


def admin_visibility(session_hash: str, username: str, *, revision: str | None = None,
                     rules: dict[str, bool] | None = None) -> dict:
    """Read or replace just this scope's current catalog, retaining historical overrides."""
    if username:
        with storage.db_connect() as conn:
            _check_user(conn, username)
    settings = alas._settings(True)
    groups = _fetch_groups(settings)  # No SQL transaction spans a network operation.
    defaults = default_rules()
    ids = {item["id"] for group in groups for item in group["items"]}
    if rules is not None and not ids.issuperset(rules):
        raise HTTPException(400, "任务不在当前目录中，请刷新后重试")

    with storage.db_connect() as conn:
        conn.execute("BEGIN IMMEDIATE" if rules is not None else "BEGIN")
        _check_context(conn, settings, session_hash)
        if username:
            _check_user(conn, username)  # A concurrent deletion must not leave orphan rules.
        shared, personal = _read_layers(conn, username)
        current = personal if username else shared
        if rules is not None:
            if revision != _revision(shared, personal):
                raise HTTPException(409, "可见性已被其他人修改，请刷新后重试")
            if current.revision == _MAX_REVISION:
                raise HTTPException(503, "任务可见性版本已达到上限")
            current.rules = {k: v for k, v in current.rules.items() if k not in ids}
            current.rules.update(rules)
            current.revision += 1
            record = {"version": 1, "revision": current.revision, "rules": current.rules}
            conn.execute("INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)",
                         (_PREFIX + username, json.dumps(record, separators=(",", ":"))))
            conn.commit()

    for group in groups:
        for item in group["items"]:
            key = item["id"]
            default = defaults.visible(key)
            inherited = shared.rules.get(key, default)
            item.update(default_visible=default, global_visible=inherited,
                        enabled=personal.rules.get(key, inherited), override=current.rules.get(key))
    return {"mode": "redawn", "username": username, "revision": _revision(shared, personal), "groups": groups}
