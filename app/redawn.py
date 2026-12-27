"""Direct ReDawnUI v1 client. Never forward native authentication to a browser."""

from __future__ import annotations

import asyncio
import hashlib
import ipaddress
import json
import logging
import re
import threading
import time
import uuid
from concurrent.futures import Future, ThreadPoolExecutor
from contextlib import contextmanager, suppress
from http.client import HTTPException
from urllib.error import HTTPError
from urllib.parse import urlsplit

from websockets.exceptions import ConnectionClosed, WebSocketException
from websockets.legacy.client import Connect

from .alas_embed_transport import runtime_url_candidates, websocket_target_url
from .alas_network import OutboundTargetError, build_outbound_opener
from .alas_response import ResponseBodyTooLarge, read_bounded_response

_MAX_MESSAGE = 8 * 1024 * 1024
_READ_ONLY = {"instances.list", "schema.get", "config.get", "overview.get", "logs.get", "system.ping"}
_STATUSES = {"running", "stopped", "error", "updating"}
# websockets' normal DEBUG output includes frame contents (login and config values).
_QUIET = logging.Logger("redawn.transport")
_QUIET.disabled = True


class RedawnError(RuntimeError):
    """Only local, fixed error categories may leave this module."""

    def __init__(self, state="invalid_response", code=502):
        self.state, self.code = state, code
        super().__init__(f"ReDawnUI: {state}")


def connection_failure(state: object) -> str:
    """Use the same public failure categories for probes and catalog reads."""
    if isinstance(state, str) and state in (
        "invalid_url", "unreachable", "token_missing", "token_invalid", "unprotected", "token_error",
    ):
        return state
    return "invalid_response"


def valid_name(name: str) -> bool:
    return bool(isinstance(name, str) and re.fullmatch(r"(?! )(?!.* $)[\w -]{1,64}", name)
                and not name.startswith("template")  # Gate excludes template variants from all bindings.
                and name.lower() not in {"template", "deploy", "con", "prn", "aux", "nul"}
                and not re.fullmatch(r"(?:com|lpt)[1-9]", name, re.I))


def _base(raw: str) -> str:
    try:
        if not isinstance(raw, str) or "@" in raw or any(c.isspace() for c in raw.strip()):
            raise ValueError
        url = runtime_url_candidates(raw)[0]
        if not urlsplit(url).port:
            raise ValueError
        return url
    except (ValueError, TypeError):
        raise RedawnError("invalid_url", 400) from None


@contextmanager
def _transport_errors():
    try:
        yield
    except HTTPError as exc:
        with suppress(Exception):
            exc.close()
        raise RedawnError() from None
    except OutboundTargetError as exc:
        if isinstance(exc.__cause__, OSError):
            raise RedawnError("unreachable") from None
        raise RedawnError("invalid_url", 400) from None
    except (OSError, ConnectionClosed):
        raise RedawnError("unreachable") from None
    except (WebSocketException, HTTPException, ResponseBodyTooLarge, ValueError, RecursionError):
        raise RedawnError() from None


def _remaining(end, before_open=None):
    if before_open is not None and not before_open():
        raise RedawnError("cancelled", 409)
    remaining = end - time.monotonic()
    if remaining <= 0:
        raise TimeoutError
    return remaining


def _health(base_url, end, before_open=None):
    url = base_url + "/healthz"
    opener, target = build_outbound_opener(url)
    with opener.open(url, timeout=_remaining(end, before_open)) as response:
        data = json.loads(read_bounded_response(response, 16 * 1024))
        if (response.getcode() != 200 or not isinstance(data, dict)
                or data.get("ok") is not True or data.get("ui") != "ReDawnUI"):
            raise RedawnError()
    return target


class _PinnedConnect(Connect):
    # websockets 13.1's legacy client follows HTTP redirects by default. A
    # redirect must never replace our validated host, TLS identity or port.
    def handle_redirect(self, uri):
        raise RedawnError()


async def _frame(ws):
    raw = await ws.recv()
    data = json.loads(raw) if isinstance(raw, str) else None
    if not isinstance(data, dict) or type(data.get("v")) is not int or data["v"] != 1:
        raise RedawnError()
    return data


async def _exchange(ws, method, params, end, before_open):
    request_id = uuid.uuid4().hex
    message = json.dumps({"v": 1, "type": "request", "id": request_id, "method": method, "params": params},
                         allow_nan=False, ensure_ascii=False, separators=(",", ":"))
    if len(message.encode()) > _MAX_MESSAGE:
        raise RedawnError("request_too_large", 413)
    # A pending expiry or exit action can be revoked during DNS, login or a
    # status read. Recheck immediately before sending the actual operation.
    _remaining(end, before_open)
    await ws.send(message)
    while True:
        frame = await _frame(ws)
        if frame.get("type") == "event" and frame.get("topic") != "session":
            continue  # Preference events may interleave with any response.
        if frame.get("type") != "response" or frame.get("id") != request_id:
            raise RedawnError()
        if frame.get("ok") is True and "result" in frame:
            return frame["result"]
        if frame.get("ok") is not False or not isinstance(frame.get("error"), dict):
            raise RedawnError()
        code = frame["error"].get("code")
        if code == "UNAUTHORIZED":
            raise RedawnError("token_invalid" if method == "auth.login" else "invalid_response", 401)
        if code == "CONFLICT":
            raise RedawnError("revision_conflict" if method == "config.patch" else "conflict", 409)
        if code == "NOT_FOUND":
            raise RedawnError("not_found", 404)
        if code in ("INVALID_PARAMS", "INVALID_REQUEST", "READ_ONLY", "INVALID_CONFIG"):
            raise RedawnError("invalid_params", 400)
        if code in ("RUNTIME_DISABLED", "RUNTIME_NOT_READY"):
            raise RedawnError("runtime_unavailable", 503)
        raise RedawnError()


async def _close(ws):
    with suppress(Exception):
        await ws.close()


async def _connect(base_url, target, secret, end, before_open=None, info=None):
    # Reuse the health check's resolved address, not another DNS lookup. The
    # original hostname is still used for Host, SNI and certificate checks.
    url = websocket_target_url(base_url, "api/v1/ws", [])
    tls = {"server_hostname": target.hostname} if target.scheme == "https" else {}
    ws = await _PinnedConnect(url, host=target.address, port=target.port, **tls, logger=_QUIET,
                              open_timeout=_remaining(end, before_open), close_timeout=0.2,
                              compression=None, max_size=_MAX_MESSAGE, max_queue=4)
    try:
        address = ws.remote_address
        if not address or not isinstance(address, tuple) or not isinstance(address[0], str):
            raise RedawnError()
        peer = ipaddress.ip_address(address[0])
        if peer != ipaddress.ip_address(target.address):
            raise RedawnError("invalid_url", 400)
        session = await _frame(ws)
        data = session.get("data")
        if (session.get("type") != "event" or session.get("topic") != "session"
                or not isinstance(data, dict) or type(data.get("authRequired")) is not bool):
            raise RedawnError()
        if info is not None:
            info["auth_required"] = data["authRequired"]
        if data["authRequired"]:
            if not secret:
                raise RedawnError("token_missing", 401)
            if not isinstance(secret, str) or len(secret) > 256:
                raise RedawnError("token_invalid", 401)
            result = await _exchange(ws, "auth.login", {"password": secret}, end, before_open)
            if not isinstance(result, dict) or type(result.get("authenticated")) is not bool:
                raise RedawnError()
            if not result["authenticated"]:
                raise RedawnError("token_invalid", 401)
        elif not peer.is_loopback:
            raise RedawnError("unprotected", 403)
        return ws
    except BaseException:
        await _close(ws)
        raise


async def open_panel(base_url, secret):
    """Return a pinned, authenticated socket; the caller owns it from here."""
    url = _base(base_url)
    end = time.monotonic() + 4.0
    with _transport_errors():
        async with asyncio.timeout(_remaining(end)):
            target = await asyncio.to_thread(_health, url, end)
            return await _connect(url, target, secret, end)


def _execute(url, secret, action, end, before_open=None, info=None):
    """Use a single authenticated connection and time budget per operation."""
    async def run():
        ws = None
        try:
            async with asyncio.timeout(_remaining(end)):
                ws = await _connect(url, target, secret, end, before_open, info)
                return await action(lambda method, params: _exchange(ws, method, params, end, before_open))
        finally:
            if ws is not None:
                await _close(ws)

    with _transport_errors():
        target = _health(url, end, before_open)
        try:
            asyncio.get_running_loop()
        except RuntimeError:
            return asyncio.run(run())
        # A synchronous caller may already own an event loop.
        with ThreadPoolExecutor(max_workers=1) as pool:
            return pool.submit(asyncio.run, run()).result()


def rpc(base_url, secret, method, params, timeout=4.0, *, before_open=None):
    """Management reads only. Writes must go through the explicit routes below."""
    if method not in _READ_ONLY:
        raise RedawnError("unsupported", 501)
    return _execute(_base(base_url), secret, lambda call: call(method, params), time.monotonic() + timeout, before_open)


async def _instances(call):
    rows = await call("instances.list", {})
    if not isinstance(rows, list):
        raise RedawnError()
    instances = {}
    seen = set()
    for row in rows:
        if not isinstance(row, dict) or not isinstance(row.get("name"), str):
            raise RedawnError()
        name = row["name"]
        if not valid_name(name) or name.casefold() in seen:
            continue
        seen.add(name.casefold())
        status = row.get("status")
        if not isinstance(status, str) or status not in _STATUSES:
            raise RedawnError()
        instances[name] = {"name": name, "status": status}
        for field in ("currentTask", "serial", "region", "server"):
            value = row.get(field)
            if value is not None and not isinstance(value, str):
                raise RedawnError()
            instances[name][field] = value
    return instances


def probe(base_url: str, secret: str) -> dict:
    """Check actual RPC access, not only an unauthenticated health endpoint."""
    info = {"ok": False, "base_url": "", "mode": "redawn", "token_configured": bool(secret)}
    try:
        info["base_url"] = _base(base_url)
        _execute(info["base_url"], secret, _instances, time.monotonic() + 4.0, info=info)
        info.update(ok=True, state="connected", status_code=200, runtime_version="ReDawnUI")
    except RedawnError as exc:
        info.update(state=connection_failure(exc.state), status_code=exc.code)
    return info


# A single configured runtime serves concurrent admin overview and status
# requests. Detach the entire flight on invalidate, even when still loading.
_lock = threading.Lock()
_snapshot = None


def invalidate():
    global _snapshot
    with _lock:
        _snapshot = None


def _catalog(url, secret, end, before_open, fresh):
    global _snapshot
    key = (url, hashlib.sha256(secret.encode()).digest())
    with _lock:
        load = fresh or not _snapshot or _snapshot[0] != key or _snapshot[1] <= time.monotonic()
        if load:
            _snapshot = (key, float("inf"), Future())
        flight = _snapshot[2]
    if not load:
        with _transport_errors():
            return flight.result(timeout=_remaining(end))
    try:
        rows = _execute(url, secret, _instances, end, before_open)
    except BaseException as exc:
        with _lock:
            if _snapshot and _snapshot[2] is flight:
                _snapshot = None
        flight.set_exception(exc)
        raise
    with _lock:
        if _snapshot and _snapshot[2] is flight:
            _snapshot = (key, time.monotonic() + 1.0, flight)
    flight.set_result(rows)
    return rows


def _instance(rows, name):
    if name not in rows:
        raise RedawnError("not_found", 404)
    return rows[name]


def _config(result, name):
    if (not isinstance(result, dict) or result.get("instance") != name
            or not isinstance(result.get("values"), dict) or not isinstance(result.get("revision"), str)
            or not 1 <= len(result["revision"]) <= 128):
        raise RedawnError()
    return {"config": name, "data": result["values"], "revision": result["revision"]}


def _diff(current, edited, prefix=()):
    """A full editor save may only change existing task.group.field scalars."""
    if not isinstance(current, dict) or not isinstance(edited, dict) or current.keys() != edited.keys():
        raise RedawnError("invalid_config", 400)
    for key, old in current.items():
        new = edited[key]
        path = (*prefix, key)
        if len(path) < 3 and isinstance(old, dict):
            yield from _diff(old, new, path)
        elif old != new or isinstance(old, bool) != isinstance(new, bool):
            if (len(path) != 3 or isinstance(old, (dict, list)) or isinstance(new, (dict, list))
                    or any(not part or "." in part for part in path) or len(".".join(path)) > 256):
                raise RedawnError("invalid_config", 400)
            yield {"path": ".".join(path), "value": new}


async def _operation(call, path, name, body):
    params = {"instance": name}
    if path in ("start", "stop", "restart"):
        if path == "restart" and _instance(await _instances(call), name)["status"] not in ("stopped", "error"):
            raise RedawnError("instance_busy", 409)
        result = await call("scheduler.stop" if path == "stop" else "scheduler.start", params)
        if (not isinstance(result, dict) or result.get("instance") != name
                or not isinstance(result.get("status"), str) or result["status"] not in _STATUSES):
            raise RedawnError()
        # The native overview also contains emulator, resources and tasks.
        return {"ok": True, "config": name, "status": result["status"]}
    if path == "create":
        result = await call("instances.create", {"name": name, **body})
    elif path == "onepush":
        params["changes"] = [{"path": "Alas.Error.OnePushConfig", **body}]
        result = await call("config.patch", params)
    else:
        current = _config(await call("config.get", params), name)
        if body is None:
            return current
        if current["revision"] != body["revision"]:
            raise RedawnError("revision_conflict", 409)
        changes = list(_diff(current["data"], body["data"]))
        if not changes:
            return {"ok": True, "config": name, "revision": current["revision"]}
        if len(changes) > 4096:
            raise RedawnError("invalid_config", 400)
        result = await call("config.patch", {**params, "revision": current["revision"], "changes": changes})
    return {"ok": True, "config": name, "revision": _config(result, name)["revision"]}


_ROUTES = {"configs": ("GET",), "status": ("GET",), "config": ("GET", "PUT"), "create": ("POST",),
           "onepush": ("PUT",), "start": ("POST",), "stop": ("POST",), "restart": ("POST",)}


def request(settings, path, method="GET", params=None, body=None, timeout=3.0, *, deadline=None, before_open=None):
    """Compatibility boundary for app.alas.request_api; never proxy arbitrary RPCs."""
    now = time.monotonic()
    if deadline is not None and now >= deadline:
        return None, 503, "ALAS operation deadline exceeded"
    if not settings.get("enabled") or settings.get("mode") != "redawn":
        return None, 400, "ALAS control is disabled"
    if settings.get("token_error"):
        return None, 503, "ALAS token encryption is unavailable"
    method = method.upper()
    if method not in _ROUTES.get(path, ()):
        return None, 501, "Unsupported ReDawnUI operation"
    params = params or {}
    name = params.get("config")
    if path != "configs" and not valid_name(name):
        return None, 400, "Invalid ReDawnUI instance"
    if path == "create":
        if body is None:
            body = {}
        if not isinstance(body, dict) or (body and (body.keys() != {"source"} or not valid_name(body["source"]))):
            return None, 400, "Invalid ReDawnUI source"
    elif path == "onepush":
        if (not isinstance(body, dict) or body.keys() != {"expected", "value"}
                or not all(isinstance(v, str) for v in body.values())):
            return None, 400, "Invalid OnePush change"
    elif path == "config" and method == "PUT":
        if params.get("target", name) != name:
            return None, 409, "Use explicit ReDawnUI instance creation"
        if not isinstance(body, dict) or not isinstance(body.get("revision"), str) or not body["revision"]:
            return {"error": "revision_conflict"}, 409, "ReDawnUI: revision_conflict"
        if not isinstance(body.get("data"), dict):
            return None, 400, "Invalid ReDawnUI config"
    elif body is not None:
        return None, 400, "Unexpected ReDawnUI request body"

    end = min(deadline, now + timeout) if deadline is not None else now + timeout
    try:
        url = _base(settings["base_url"])
        secret = settings.get("token") or ""
        if path in ("configs", "status"):
            fresh = params.get("fresh") is True or deadline is not None or before_open is not None
            rows = _catalog(url, secret, end, before_open, fresh)
            if path == "configs":
                return {"configs": list(rows), "instances": [row.copy() for row in rows.values()]}, 200, None
            row = _instance(rows, name)
            return {"config": name, "status": row["status"], "task": row["currentTask"] or ""}, 200, None
        result = _execute(url, secret, lambda call: _operation(call, path, name, body), end, before_open)
        return result, 200, None
    except RedawnError as exc:
        if deadline is not None and time.monotonic() >= deadline:
            return None, 503, "ALAS operation deadline exceeded"
        if path == "configs":
            return {"connection_state": connection_failure(exc.state)}, exc.code, str(exc)
        payload = {"error": exc.state} if exc.state == "revision_conflict" else None
        return payload, exc.code, str(exc)
    finally:
        # A timeout after a write does not prove that the server ignored it.
        if method != "GET":
            invalidate()
