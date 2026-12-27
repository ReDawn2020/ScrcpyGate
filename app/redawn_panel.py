"""Role-scoped bridge to the native ReDawnUI HTML and v1 JSON RPC."""

from __future__ import annotations

import asyncio
import json
import re
import sqlite3
from functools import lru_cache
from html.parser import HTMLParser
from pathlib import Path
from urllib.request import Request as UpstreamRequest

from fastapi import HTTPException, Request, Response, WebSocket, WebSocketDisconnect
from fastapi.responses import RedirectResponse

from . import alas, alas_embed_transport as transport, i18n, redawn, redawn_visibility, storage
from . import redawn_panel_admin as admin_rpc, redawn_panel_projection as projection
from .alas_embed_policy import ProxyDecision
from .alas_network import build_outbound_opener
from .alas_policy_budget import PayloadBudgetExceeded, ensure_websocket_message_size, validate_policy_payload
from .alas_policy_permissions import config_query_values
from .redawn_panel_admin import restricted
from .redawn_visibility import TaskRules


_SHARED = Path(__file__).resolve().parents[1] / "static" / "shared"
_TOPICS = {"instances", "overview", "logs", "statistics"}
_IDENTIFIER = re.compile(r"[A-Za-z][A-Za-z0-9_]*")
_ASSET_PART = re.compile(r"[\w-][\w. ()-]*")
_ICON_ROOTS = ("api/v1/statistics/icons/assets/redawn_stats/", "api/v1/statistics/icons/assets/redawn_statistics_display/")
_IMAGES = {"png", "webp", "jpg", "jpeg"}
_ASSET_TYPES = _IMAGES | {"svg", "ico", "gif", "woff2", "woff", "ttf", "otf"}


@lru_cache(maxsize=1)
def _policy() -> dict[str, frozenset[str]]:
    source = json.loads((_SHARED / "redawn-policy.json").read_text(encoding="utf-8"))
    if not source["admin"] or not source["global"]:
        raise ValueError("empty native panel policy")
    return {key: frozenset(source[key]) for key in ("global", "read", "run", "edit", "admin")}


def panel_decision(user, binding, device_id, gateway_record, query, *, asset=False) -> ProxyDecision:
    """Validate the entry selector even when admins can switch instances in the SPA."""
    admin = user.get("role") == "admin"
    name = binding.get("config_name") if binding else None
    if not redawn.valid_name(name) and not (admin and name == ""):
        return ProxyDecision(False, 403, reason="missing binding")
    if not admin and ((not asset and not device_id) or (device_id and device_id != binding.get("device_id"))):
        return ProxyDecision(False, 403, name, reason="missing device context")
    if (any(value != name for value in config_query_values(query))
            or len(query.getlist("device_id")) > 1 or len(query.getlist("sg_ctx")) > 1
            or gateway_record and gateway_record.config_name != name):
        return ProxyDecision(False, 403, name, reason="config mismatch")
    return ProxyDecision(
        True, config_name=name, filtered=not admin, pin_config=not admin,
        can_run=admin or bool(binding.get("can_run")), can_edit=admin or bool(binding.get("can_edit")),
        device_context=storage.public_device_id(device_id) if device_id else "",
        gateway_context=gateway_record.context_id if gateway_record else "",
    )


def is_asset(path: str) -> bool:
    """Validate decoded path components before building any upstream URL."""
    parts = path.split("/")
    if not all(_ASSET_PART.fullmatch(part) for part in parts) or "." not in parts[-1]:
        return False
    ext = parts[-1].rsplit(".", 1)[1].lower()
    if path.startswith(_ICON_ROOTS):
        return ext in _IMAGES
    if len(parts) == 1:
        return ext in _ASSET_TYPES
    if parts[0] == "assets" and ext in {"js", "mjs", "css", "wasm"}:
        return True
    return parts[0] in {"assets", "ship-cards", "setup-illustrations"} and ext in _ASSET_TYPES | {"json"}


class _DocumentHead(HTMLParser):
    """Locate a real head tag without reserializing the upstream document."""

    insertion = None

    def handle_starttag(self, tag, attrs):
        if self.insertion is not None:
            return
        if tag in {"script", "body"}:
            raise ValueError("missing document head")
        if tag == "head":
            line, column = self.getpos()
            previous = self.rawdata.split("\n", line - 1)[:line - 1]
            self.insertion = sum(len(part) + 1 for part in previous) + column + len(self.get_starttag_text())


def inject_html(raw: bytes, decision: ProxyDecision, rules: TaskRules | None = None) -> bytes:
    document = raw.decode("utf-8")
    parser = _DocumentHead()
    parser.feed(document)
    script = (_SHARED / "redawn-embed.js").read_text(encoding="utf-8")
    if parser.insertion is None or not script.strip():
        raise ValueError("invalid native panel")
    scope = {
        "config": decision.config_name, "device_id": decision.device_context, "sg_ctx": decision.gateway_context,
        "admin": not decision.filtered, "run": decision.can_run, "edit": decision.can_edit,
    }
    if decision.filtered:
        scope["visible_tasks"] = sorted((rules or redawn_visibility.default_rules()).visible_keys)
    config = json.dumps(scope, ensure_ascii=True, separators=(",", ":"))
    config = config.replace("<", r"\u003c").replace(">", r"\u003e").replace("&", r"\u0026")
    inline = f"<script data-scrcpygate-native-config>window.__REDawnGate={config};\n{script}\n</script>"
    return (document[:parser.insertion] + inline + document[parser.insertion:]).encode("utf-8")


def _fetch(base_url: str, path: str, decision: ProxyDecision, username: str) -> Response:
    # No browser headers, cookies, Gate selectors, auth or raw query go upstream.
    # Do not relay response headers, redirect locations or error bodies either.
    asset = bool(path and path != "index.html")
    target = transport.build_upstream_url(redawn._base(base_url), path if asset else "", ())
    opener, _ = build_outbound_opener(target)
    request = UpstreamRequest(target, headers={"Accept-Encoding": "identity"})
    raw, status, headers = transport._read_upstream_response(opener, request, 15.0)
    if status != 200:
        raise HTTPException(404 if status == 404 else 502)
    media = headers.get("Content-Type", "").split(";", 1)[0].strip().lower()
    if not asset and media != "text/html":
        raise HTTPException(502)
    if asset and (not media or media in {"text/html", "application/xhtml+xml"}):
        # The upstream SPA serves its index even for missing files. Never let
        # a cookie-only module request double as access to a document.
        raise HTTPException(404)
    raw = transport._decode_content_encoding(raw, headers.get("Content-Encoding", ""))
    if not asset:
        # This worker runs off the event loop. Never read visibility for shared assets.
        rules = redawn_visibility.load_rules(username) if decision.filtered else None
        raw = inject_html(raw, decision, rules)
    return Response(raw, media_type=media, headers={
        "Cache-Control": "private, max-age=3600" if asset else "no-store",
        "X-Content-Type-Options": "nosniff",
    })


async def proxy_http(request: Request, base_url: str, path: str, decision: ProxyDecision, *, username="") -> Response:
    if (request.method not in {"GET", "HEAD"} or request.headers.get("upgrade")
            or path not in {"", "index.html"} and not is_asset(path)):
        raise HTTPException(403, detail=i18n.translate("server.security.forbidden"))
    if not path and not request.url.path.endswith("/"):
        # Relative modules and api/v1/ws must resolve below /proxy/.
        return RedirectResponse("/alas/embed/proxy/" + ("?" + request.url.query if request.url.query else ""))
    try:
        return await asyncio.to_thread(_fetch, base_url, path, decision, username)
    except HTTPException:
        raise
    except Exception:
        raise HTTPException(502, detail=i18n.translate("server.status.alas_runtime_unreachable")) from None


# Even preferences.get may store an `initial` payload. Keep preferences and media
# local for both roles; settings.get is local only for ordinary users.
_LOCAL = {
    "settings.get": {"groups": [], "notice": "", "demo": False},
    "preferences.get": {"revision": 0, "values": {}},
    "preferences.patch": {"revision": 0, "values": {}},
    "background.access": {"token": ""},
    "background.gallery.list": [],
    "system.ping": {"pong": True},
}


def _in_scope(name, decision: ProxyDecision) -> bool:
    return redawn.valid_name(name) and (not decision.filtered or name == decision.config_name)


def _valid_task(task, rules: TaskRules | None) -> bool:
    return (isinstance(task, str) and len(task) <= 100 and bool(_IDENTIFIER.fullmatch(task))
            and (rules is None or rules.visible(task)))


def _feature_allowed(method: str, rules: TaskRules | None) -> bool:
    if rules is None:
        return True
    if method.startswith("statistics."):
        return rules.visible("StorageStatistics")
    if method.startswith(("dock.", "mind.", "fleetTech.", "fleetTraining.")):
        # Even dock.report reads configuration from the DockScan task.
        return rules.visible("FleetInfo") and (not method.startswith("dock.") or rules.visible("DockScan"))
    return True


def _valid_changes(params: dict, decision: ProxyDecision, rules: TaskRules | None) -> bool:
    changes, revision = params.get("changes"), params.get("revision")
    if (params.keys() - {"instance", "changes", "revision"} or not isinstance(changes, list)
            or not 1 <= len(changes) <= 4096
            or revision is not None and (not isinstance(revision, str) or not 1 <= len(revision) <= 128)):
        return False
    seen = set()
    for change in changes:
        if (not isinstance(change, dict) or change.keys() - {"path", "value", "expected"}
                or decision.filtered and revision is None and "expected" not in change or "value" not in change):
            return False
        path = change.get("path")
        if not isinstance(path, str) or len(path) > 256 or path in seen:
            return False
        parts = path.split(".")
        if (len(parts) != 3 or not all(_IDENTIFIER.fullmatch(part) for part in parts)
                or not _valid_task(parts[0], rules) or restricted(path, decision.filtered)
                or not decision.can_run and parts[-1].casefold() == "nextrun"):
            return False
        if rules is not None:
            if parts[1:] == ["Scheduler", "Command"]:
                return False
            for key in ("value", "expected"):
                if key in change and (isinstance(change[key], (dict, list)) or not projection.allowed_reference(
                        parts[1], parts[2], change[key], rules)):
                    return False
        elif not admin_rpc.safe_payload(change):
            return False  # Native admins may submit structured state, but never credential fields.
        seen.add(path)
    return True


def allowed(method: str, params: dict, decision: ProxyDecision, rules: TaskRules | None = None) -> bool:
    policy = _policy()
    if not decision.allowed:
        return False
    rules = (rules or redawn_visibility.default_rules()) if decision.filtered else None
    if method == "events.subscribe":
        topics = params.get("topics")
        return (not params.keys() - {"instance", "topics"} and isinstance(topics, list)
                and len(topics) <= 4 and all(isinstance(t, str) and t in _TOPICS for t in topics)
                and len(set(topics)) == len(topics)
                and ("statistics" not in topics or _feature_allowed("statistics.report", rules))
                and (_in_scope(params.get("instance"), decision) or
                     params.get("instance") is None and set(topics) <= {"instances"}))
    if method in policy["admin"] and not decision.filtered:
        return admin_rpc.allowed(method, params)
    if method in _LOCAL or method in policy["global"]:
        if method == "schema.get":
            return not params.keys() - {"language"} and params.get("language", "zh-CN") in (
                "zh-CN", "en-US", "ja-JP", "zh-TW", "zh-CN-neko",
            )
        if method == "search.content":
            return params.keys() == {"query"} and isinstance(params["query"], str) and 1 <= len(params["query"]) <= 64
        if method in {"preferences.get", "preferences.patch"}:
            key = "initial" if method == "preferences.get" else "values"
            return not params.keys() - {key} and isinstance(params.get(key, {}), dict)
        return not params
    if not _in_scope(params.get("instance"), decision) or not _feature_allowed(method, rules):
        return False
    if params.get("task") is not None and not _valid_task(params["task"], rules):
        return False
    if method in policy["run"]:
        if not decision.can_run:
            return False
        if method == "tasks.run":
            return params.keys() == {"instance", "task"} and params["task"] is not None
        return params.keys() == {"instance"}
    if method in policy["edit"]:
        return decision.can_edit and (method != "config.patch" or _valid_changes(params, decision, rules))
    return method in policy["read"]


_NO_INSTANCE_FIELD = {"startup.get", "startup.set", "mind.catalog", "mind.import", "mind.recognize", "fleetTech.catalog"}
_INSTANCE_CHANGES = {"instances.create", "instances.delete", "instances.importConfig", "startup.set"}
_ERROR_CODES = {
    "CONFLICT", "INVALID_REQUEST", "INVALID_PARAMS", "INVALID_TASK", "NOT_FOUND", "READ_ONLY", "FORBIDDEN",
    "RUNTIME_DISABLED", "RUNTIME_NOT_READY", "START_FAILED", "STOP_FAILED", "INSTANCE_RUNNING", "STATISTICS_UNAVAILABLE",
    "UNSUPPORTED_SERVER", "UNAUTHORIZED", "INTERNAL_ERROR",
}


def _mask_secret(value, secret: str):
    if isinstance(value, dict):
        return {key: _mask_secret(item, secret) for key, item in value.items() if secret not in key}
    if isinstance(value, list):
        return [_mask_secret(item, secret) for item in value]
    return value.replace(secret, "[redacted]") if isinstance(value, str) else value


def _instances(value, decision: ProxyDecision, rules: TaskRules | None) -> list:
    if not isinstance(value, list):
        raise ValueError("invalid instance list")
    fields = ("name", "status", "region", "server", "currentTask", "serial")
    result = []
    for row in value:
        if not isinstance(row, dict) or not _in_scope(row.get("name"), decision):
            continue
        selected = {key: row[key] for key in fields if key in row and (row[key] is None or isinstance(row[key], str))}
        result.append(projection.snapshot("instances.list", selected, rules))
        if decision.filtered:
            break
    return result


def project_result(method: str, value, decision: ProxyDecision, secret: str = "", rules: TaskRules | None = None):
    """Never forward an unscoped list, mismatched result or global UI state."""
    rules = (rules or redawn_visibility.default_rules()) if decision.filtered else None
    policy = _policy()
    if (not decision.allowed or not _feature_allowed(method, rules)
            or method != "events.subscribe" and not any(method in methods for methods in policy.values())
            or decision.filtered and method in policy["admin"]):
        raise ValueError("unauthorized result")
    if method == "config.export":
        # A download must be intact or rejected. Never silently mutate a backup.
        if not admin_rpc.safe_config(value, secret if len(secret) >= 8 else ""):
            raise ValueError("unsafe export")
        return value
    if len(secret) >= 8:
        value = _mask_secret(value, secret)
    if method == "instances.list":
        return _instances(value, decision, rules)
    if method == "instances.importable":
        if not isinstance(value, list):
            raise ValueError("invalid imports")
        return [{"name": item["name"], "modified": item["modified"]} for item in value if isinstance(item, dict)
                and redawn.valid_name(item.get("name")) and type(item.get("modified")) in (int, float)]
    if not isinstance(value, dict):
        raise ValueError("invalid response")
    if method in {"instances.delete", "instances.importConfig"}:
        field = "deleted" if method == "instances.delete" else "name"
        if not redawn.valid_name(value.get(field)):
            raise ValueError("invalid instance")
        return {field: value[field]}
    if method.startswith("settings."):
        return admin_rpc.settings_result(method, value)
    if method == "events.subscribe":
        if not allowed(method, value, decision, rules):
            raise ValueError("invalid subscription")
        return value
    requires_scope = method not in _NO_INSTANCE_FIELD and method not in policy["global"]
    name = value.get("instance")
    if (requires_scope or "instance" in value) and not _in_scope(name, decision):
        raise ValueError("wrong instance")
    if method in {"startup.get", "startup.set"}:
        return {key: value.get(key) is True for key in ("enabled", "remember")}
    if method == "logs.get":
        cursor = value.get("cursor")
        return {"instance": name, "cursor": cursor if type(cursor) is int else 0, "reset": value.get("reset") is True,
                "entries": projection.log_entries(value.get("entries", []), rules, secret)}
    return projection.snapshot(method, value, rules)


def _success(request_id: str, result) -> dict:
    return {"v": 1, "type": "response", "id": request_id, "ok": True, "result": result}


def _failure(request_id: str, code="FORBIDDEN") -> dict:
    # Upstream errors may contain paths, rejected input, credentials or a
    # complete config. Keep only the codes used by client conflict handling.
    if not isinstance(code, str) or code not in _ERROR_CODES:
        code = "INTERNAL_ERROR"
    return {"v": 1, "type": "response", "id": request_id, "ok": False,
            "error": {"code": code, "message": "Request denied" if code == "FORBIDDEN" else "Request failed"}}


def _parse_request(text: str, *, admin=False) -> dict:
    # The native import RPC carries a whole configuration as a JSON string. Do
    # not raise the normal policy budget for other requests or ordinary users.
    if admin:
        if len(text.encode("utf-8")) > 8 * 1024 * 1024:
            raise PayloadBudgetExceeded("payload_too_large")
    else:
        ensure_websocket_message_size(text)
    frame = json.loads(text, object_pairs_hook=admin_rpc.strict_object)
    validate_policy_payload(frame)
    if (not isinstance(frame, dict) or frame.keys() - {"v", "type", "id", "method", "params"}
            or type(frame.get("v")) is not int or frame["v"] != 1 or frame.get("type") != "request"
            or not isinstance(frame.get("id"), str) or not 1 <= len(frame["id"]) <= 100
            or not isinstance(frame.get("method"), str) or not 1 <= len(frame["method"]) <= 80
            or not isinstance(frame.setdefault("params", {}), dict)):
        raise ValueError("invalid request")
    if admin and frame["method"] != "instances.importConfig":
        ensure_websocket_message_size(text)
    return frame


def _event(frame: dict, decision: ProxyDecision, secret: str, rules: TaskRules | None = None) -> dict | None:
    topic, data, seq = frame.get("topic"), frame.get("data"), frame.get("seq")
    if type(seq) is not int or seq < 1 or not decision.allowed:
        return None
    rules = (rules or redawn_visibility.default_rules()) if decision.filtered else None
    if topic == "instances":
        data = project_result("instances.list", data, decision, secret, rules)
        redawn.invalidate()
    elif not isinstance(data, dict) or not _in_scope(data.get("instance"), decision):
        return None
    elif len(secret) >= 8 and secret in data["instance"]:
        return None
    elif (topic == "statistics" or topic == "subscription.error" and data.get("topic") == "statistics") and not (
            _feature_allowed("statistics.report", rules)):
        return None
    elif topic in {"overview", "logs"}:
        data = project_result(topic + ".get", data, decision, secret, rules)
    elif topic == "statistics":
        # The native revision includes the shared database mtime and size.
        data = {"instance": data["instance"], "revision": str(seq)}
    elif topic == "subscription.error" and data.get("topic") in _TOPICS:
        data = {"instance": data["instance"], "topic": data["topic"],
                "code": "INTERNAL_ERROR", "message": "Snapshot unavailable"}
    else:
        return None
    return {"v": 1, "type": "event", "topic": topic, "seq": seq, "data": data}


_Pending = dict[str, str | tuple[str, str | None]]


def _reply(frame: dict, pending: _Pending, decision: ProxyDecision, secret: str = "",
           rules: TaskRules | None = None) -> dict | None:
    if type(frame.get("v")) is not int or frame["v"] != 1:
        return None
    if frame.get("type") == "event":
        return _event(frame, decision, secret, rules)
    request_id = frame.get("id")
    if frame.get("type") != "response" or not isinstance(request_id, str):
        return None
    call = pending.pop(request_id, None)
    if call is None:
        return None
    if frame.get("ok") is not True:
        error = frame.get("error")
        return _failure(request_id, error.get("code") if isinstance(error, dict) else None)
    method = call[0] if isinstance(call, tuple) else call
    if method in _policy()["run"] or method in _policy()["edit"] or method in _INSTANCE_CHANGES:
        redawn.invalidate()
    try:
        value = project_result(method, frame["result"], decision, secret, rules)
        if isinstance(call, tuple) and method != "config.export" and isinstance(value, dict):
            # The same admin tab may fetch several configurations concurrently.
            field = {"instances.delete": "deleted", "instances.importConfig": "name"}.get(method, "instance")
            if (field in value or method == "events.subscribe") and value.get(field) != call[1]:
                raise ValueError("mismatched instance")
        return _success(request_id, value)
    except (AttributeError, KeyError, TypeError, ValueError):
        return _failure(request_id, "FORBIDDEN" if method == "config.export" else "INTERNAL_ERROR")


def _current_scope(settings: dict, user: dict, device_id: str | None) -> bool:
    current = storage.get_user(user["username"])
    if not current or current["role"] != user["role"]:
        return False
    if device_id and not storage.user_can(user["username"], device_id, "view"):
        return False
    now = alas._settings(True)
    return all(now.get(key) == settings.get(key) for key in (
        "enabled", "mode", "base_url", "token_set", "token_error", "token",
    ))


async def proxy_websocket(websocket: WebSocket, settings: dict, decision: ProxyDecision, user: dict, device_id,
                          *, session_check, refresh_binding, audit) -> None:
    """Bridge independent request and event streams; neither owns the other."""
    upstream = None
    pending: _Pending = {}
    tasks = []
    send_lock = asyncio.Lock()
    close_code = 1011
    rules = None

    async def verify() -> None:
        if not await session_check() or not await asyncio.to_thread(_current_scope, settings, user, device_id):
            raise PermissionError
        if not decision.filtered:
            return
        binding = await refresh_binding()
        # Visibility and run/edit scope are also injected into the native document.
        # Reconnect through a fresh document on any change, including an upgrade.
        if (not binding or binding.get("config_name") != decision.config_name or binding.get("device_id") != device_id
                or bool(binding.get("can_run")) != decision.can_run or bool(binding.get("can_edit")) != decision.can_edit):
            raise PermissionError
        if rules is None or not await asyncio.to_thread(
                redawn_visibility.revision_is_current, user["username"], rules.revision):
            raise PermissionError

    async def monitor():
        while True:
            await asyncio.sleep(transport.ALAS_WS_AUTHORIZATION_RECHECK_SECONDS)
            await verify()

    async def send(frame: dict, *, recheck=False):
        async with send_lock:
            # A slow browser may have held the lock while permissions changed.
            if recheck:
                await verify()
            await websocket.send_json(frame)

    async def requests():
        denied = False
        while True:
            packet = await websocket.receive()
            if packet["type"] == "websocket.disconnect":
                return
            if not isinstance(packet.get("text"), str):
                raise ValueError("text required")
            frame = _parse_request(packet["text"], admin=not decision.filtered)
            request_id, method = frame["id"], frame["method"]
            if request_id in pending or len(pending) >= 128:
                raise ValueError("invalid pending request")
            await verify()
            if not allowed(method, frame["params"], decision, rules):
                if not denied:
                    denied = True
                    await audit("alas_embed_ws_denied", reason="restricted", outcome="denied", severity="warning")
                await send(_failure(request_id))
            elif method in _LOCAL and (method != "settings.get" or decision.filtered):
                await send(_success(request_id, _LOCAL[method]))
            else:
                params = frame["params"]
                selector = "name" if method in {"instances.create", "instances.importConfig"} else "instance"
                pending[request_id] = method if decision.filtered else (method, params.get(selector))
                await upstream.send(json.dumps(frame, ensure_ascii=False, allow_nan=False, separators=(",", ":")))

    async def replies():
        while True:
            text = await upstream.recv()
            if not isinstance(text, str):
                raise ValueError("text required")
            frame = json.loads(text, object_pairs_hook=admin_rpc.strict_object)
            # The upstream client bounds full snapshots (notably the schema,
            # which can exceed the stricter browser request size/node caps).
            output = _reply(frame, pending, decision, settings["token"], rules)
            if output is not None:
                await send(output, recheck=True)

    try:
        if decision.filtered:
            try:
                rules = await asyncio.to_thread(redawn_visibility.load_rules, user["username"])
            except (sqlite3.Error, OSError, ValueError, RecursionError):
                raise PermissionError from None
        upstream = await redawn.open_panel(settings["base_url"], settings["token"])
        await verify()
        await websocket.accept()
        await send({"v": 1, "type": "event", "seq": 1, "topic": "session", "data": {"authRequired": False}})
        tasks = [asyncio.create_task(worker()) for worker in (requests, replies, monitor)]
        done, _ = await asyncio.wait(tasks, return_when=asyncio.FIRST_COMPLETED)
        for task in done:
            task.result()
        close_code = 1000
    except WebSocketDisconnect:
        close_code = 1000
    except PermissionError:
        close_code = 4403
        await audit("alas_embed_ws_denied", reason="access_revoked", outcome="denied", severity="warning")
    except PayloadBudgetExceeded:
        close_code = 1009
    except (ValueError, RecursionError):
        close_code = 1008
    except Exception:
        # Never include the upstream URL, exception or login response in an
        # audit entry, close reason or browser response.
        await audit("alas_embed_proxy_failed", reason="upstream_unreachable", outcome="failure", severity="error")
    finally:
        for task in tasks:
            task.cancel()
        await asyncio.gather(*tasks, return_exceptions=True)
        await transport._close_websocket_safely(websocket, close_code)
        if upstream is not None:
            await transport._close_upstream_safely(upstream)
