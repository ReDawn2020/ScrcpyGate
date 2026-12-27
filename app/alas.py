"""ReDawnUI connection settings and the gateway's ALAS operations."""

import threading
import time
from collections.abc import Callable

from . import alas_secrets, redawn, storage
from .alas_embed_transport import runtime_url_candidates
from .booleans import parse_bool_strict

DEFAULT_URL = "http://127.0.0.1:22267"
REDAWN_PASSWORD_KEY = alas_secrets.REDAWN_PASSWORD_SETTING
WEBUI_PASSWORD_FIELD = "webui_password"
REDAWN_STARTABLE = frozenset({"stopped", "error"})
URL_FIELDS = ("base_url", "redawn_url", "url", "runtime_url")
CONNECTION_FIELDS = frozenset({
    "mode", *URL_FIELDS, WEBUI_PASSWORD_FIELD, "clear_token", "action", "enabled",
    "workbench_alas_visible", "workbenchAlasVisible", "default_config", "current_config",
})
connection_write_lock = threading.Lock()
UNSET = object()


def current_mode() -> str:
    return "redawn"


def _verified(data: dict) -> bool:
    # Never promote a pre-mode database, even if an old WebUI credential and
    # ready flag survived a switch away from ReDawnUI.
    return data.get("alas_mode") == "redawn" and data.get("alas_redawn_ready") == "true"


def _enabled(data: dict) -> bool:
    return _verified(data) and data.get("alas_enabled", "false").lower() in ("1", "true", "yes", "on")


def runtime_enabled() -> bool:
    """Cheap live gate for background work; do not load credentials here."""
    return _enabled(storage.get_settings(["alas_mode", "alas_redawn_ready", "alas_enabled"]))


def _settings(include_token: bool = False, *, mode: str | None = None) -> dict:
    """Read one coherent endpoint/credential pair, never a previous provider's."""
    if mode not in (None, "redawn"):
        raise ValueError("invalid ALAS mode")
    keys = ["alas_mode", "alas_enabled", "alas_current_config", "workbench_alas_visible",
            "alas_redawn_url", "alas_redawn_ready"]
    if include_token:
        keys.append(REDAWN_PASSWORD_KEY)
    data = storage.get_settings(keys)
    url = data.get("alas_redawn_url") if data.get("alas_mode") == "redawn" else None
    result = {
        "mode": "redawn",
        "enabled": _enabled(data),
        "base_url": (url or DEFAULT_URL).rstrip("/"),
        "current_config": data.get("alas_current_config") or "alas",
        # A verified loopback WebUI may intentionally have no password.
        "token_set": _verified(data),
        "workbench_alas_visible": data.get("workbench_alas_visible", "true").strip().lower()
        in ("1", "true", "yes", "on"),
    }
    if include_token:
        result["token"] = ""
        if result["token_set"] and data.get(REDAWN_PASSWORD_KEY):
            try:
                result["token"], _source = alas_secrets.decrypt_token(data[REDAWN_PASSWORD_KEY])
            except alas_secrets.AlasTokenError:
                result["token_error"] = True
    else:
        result["redawn_url"] = result["base_url"]
    return result


def token_key_state() -> dict:
    """Expose only the WebUI credential key's availability and source."""
    try:
        configured = alas_secrets.key_is_configured()
    except alas_secrets.AlasTokenError:
        configured = True
    return {
        "configured": configured,
        "valid": alas_secrets.key_is_valid(),
        "source": "env" if alas_secrets.injected_key_present() else ("file" if configured else "none"),
    }


def public_settings() -> dict:
    result = _settings(False)
    result.pop("current_config", None)
    return result


def legacy_config_name() -> str:
    return _settings(False).get("current_config") or "alas"


class ConnectionCheckError(ValueError):
    """Only a probe's fixed machine state, never transport diagnostics or credentials."""

    def __init__(self, state: str):
        super().__init__(state)
        self.state = state


def connection_url(payload: dict) -> str | None:
    """Reject obsolete connection forms before handling any supplied credential."""
    if payload.get("mode", "redawn") != "redawn" or payload.keys() - CONNECTION_FIELDS:
        raise ValueError("invalid ALAS mode")
    urls = [payload[key] for key in URL_FIELDS if key in payload]
    if not urls:
        return None
    if not all(isinstance(url, str) and url.strip() == urls[0].strip() for url in urls):
        raise ConnectionCheckError("invalid_url")
    return urls[0].strip()


def _redawn_probe(url: str, secret: object, settings: dict) -> tuple[dict, str]:
    # Resolve exactly one destination BEFORE looking up a saved password. A
    # change of scheme, host or port never forwards the old credential.
    if secret is UNSET:
        if url == settings["base_url"] and settings.get("token_error"):
            raise ConnectionCheckError("token_error")
        secret = settings.get("token", "") if url == settings["base_url"] else ""
    if not isinstance(secret, str) or len(secret) > 256:
        raise ConnectionCheckError("invalid")
    return redawn.probe(url, secret), secret


def verified_redawn_settings(url: str, secret: object, settings: dict) -> dict:
    """Stage a complete verified pair for either save or setup; no DB writes here."""
    result, secret = _redawn_probe(url, secret, settings)
    if not result.get("ok"):
        raise ConnectionCheckError(redawn.connection_failure(result.get("state")))
    if result.get("auth_required") is not True:
        secret = ""  # Do not store an unused credential for a local, open WebUI.
    return {
        "alas_mode": "redawn",
        "alas_redawn_url": url,
        REDAWN_PASSWORD_KEY: alas_secrets.encrypt_token(secret) if secret else "",
        "alas_redawn_ready": "true",
        "alas_setup_skipped": "true",
    }


def save_settings(payload: dict) -> None:
    """Serialize a probe and its commit with credential resets and settings imports."""
    with connection_write_lock:
        _save_settings(payload)


def _save_settings(payload: dict) -> None:
    raw = connection_url(payload)
    changes = {}
    if "enabled" in payload:
        changes["alas_enabled"] = "true" if parse_bool_strict(payload["enabled"]) else "false"
    raw_default_config = payload.get("default_config", payload.get("current_config"))
    if raw_default_config is not None:
        changes["alas_current_config"] = sanitize_config_name(raw_default_config)
        if not redawn.valid_name(changes["alas_current_config"]):
            raise ValueError("invalid config name")
    visible_value = payload.get("workbench_alas_visible", payload.get("workbenchAlasVisible"))
    if visible_value is not None:
        changes["workbench_alas_visible"] = "true" if parse_bool_strict(visible_value) else "false"
    clear_token = "clear_token" in payload and parse_bool_strict(payload["clear_token"])
    secret = payload.get(WEBUI_PASSWORD_FIELD, UNSET)
    if "mode" not in payload and (raw is not None or secret is not UNSET or clear_token):
        raise ValueError("invalid ALAS mode")
    settings = _settings(True)
    enabled = changes.get("alas_enabled") == "true" if "enabled" in payload else settings["enabled"]
    if not clear_token and not settings["token_set"] and (enabled or secret is not UNSET) and not raw:
        raise ConnectionCheckError("invalid_url")
    try:
        url = settings["base_url"] if raw is None else runtime_url_candidates(raw)[0]
    except ValueError:
        raise ConnectionCheckError("invalid_url") from None
    changed_url = url != settings["base_url"]
    if clear_token or (raw is not None and not enabled and secret is UNSET
                       and (changed_url or not settings["token_set"])):
        # An explicit, disabled address is a draft. Never retain verification
        # or credentials from another provider or destination.
        changes.update({REDAWN_PASSWORD_KEY: "", "alas_redawn_ready": "false",
                        "alas_enabled": "false"})
        if not clear_token:
            changes.update({"alas_mode": "redawn", "alas_redawn_url": url})
    elif secret is not UNSET or (enabled and (raw is not None or "enabled" in payload)):
        try:
            changes.update(verified_redawn_settings(url, secret, settings))
        except alas_secrets.AlasTokenError:
            raise ConnectionCheckError("key_missing") from None
        # Do not inherit an enabled bit left by an unverified connection.
        changes["alas_enabled"] = "true" if enabled else "false"
    if changes:
        storage.set_settings(changes)


def sanitize_config_name(value: object) -> str:
    name = str(value or "").strip()
    if name.endswith(".json"):
        name = name[:-5]
    invalid = set('/\\:*?"<>|')
    if not name or name in (".", "..") or any(ch in invalid for ch in name) or "/" in name or "\\" in name or name.startswith("template") or len(name) > 120:
        raise ValueError("invalid config name")
    return name


# 回环/通配地址不能用来对设备：同机上多台（adb connect 转发）会全部撞到同一个地址。
LOOPBACK_ADB_HOSTS = frozenset({"127.0.0.1", "localhost", "::1", "0.0.0.0"})


def adb_endpoint_parts(value: object) -> tuple[str, str]:
    """把 `host:port` 拆成（小写主机, 端口）；不是网络 ADB 地址时返回空字符串对。

    USB 序列号（`emulator-5554`）、`auto`、只写 IP 不带端口的一律按「不是网络地址」处理 ——
    自动绑定只认完全一致的 `host:port`。
    """
    text = str(value or "").strip()
    if not text or text.lower() == "auto":
        return "", ""
    host, separator, port = text.rpartition(":")
    if not separator or not port.isdigit():
        return "", ""
    host = host.strip().strip("[]").lower()
    return (host, port) if host else ("", "")


def is_loopback_endpoint(host: str) -> bool:
    normalized = str(host or "").strip().lower()
    return normalized in LOOPBACK_ADB_HOSTS or normalized.startswith("127.")


def request_api(
    path: str, method: str = "GET", params: dict | None = None, body: object | None = None,
    timeout: float = 3.0, *, deadline: float | None = None, before_open: Callable[[], bool] | None = None,
    expected_mode: str | None = None,
):
    if deadline is not None and time.monotonic() >= deadline:
        return None, 503, "ALAS operation deadline exceeded"
    if expected_mode not in (None, "redawn"):
        return None, 409, "ALAS mode changed"
    settings = _settings(True)
    if not settings.get("enabled"):
        return None, 400, "ALAS control is disabled"
    if settings.get("token_error"):
        payload = {"connection_state": "token_error"} if path == "configs" else None
        return payload, 503, "ALAS token encryption is unavailable"
    if not settings.get("token_set"):
        return None, 400, "ALAS WebUI is not verified"
    return redawn.request(
        settings, path, method, params, body, timeout, deadline=deadline, before_open=before_open,
    )


def check_connection(
    base_url: str | None = None, *, mode: str | None = None, webui_password: object = UNSET,
) -> dict:
    """Probe a single WebUI without saving or requiring an enabled connection."""
    if mode is None and webui_password is not UNSET:
        raise ValueError("invalid ALAS mode")
    settings = _settings(True, mode=mode)
    raw = str(base_url or "").strip()
    try:
        url = runtime_url_candidates(raw)[0] if raw else settings["base_url"]
    except ValueError:
        return {"ok": False, "mode": "redawn", "state": "invalid_url", "token_configured": False}
    try:
        result, _ = _redawn_probe(url, webui_password, settings)
    except ConnectionCheckError as exc:
        return {"ok": False, "mode": "redawn", "state": exc.state, "token_configured": False}
    return result


def list_configs(*, fresh: bool = False) -> dict:
    """Return the ReDawnUI instance catalog without a second status query."""
    options = {"params": {"fresh": True}} if fresh else {}
    payload, _, err = request_api("configs", timeout=2.0, **options)
    if err:
        result = {"ok": False, "configs": [], "error": err}
        if isinstance(payload, dict) and "connection_state" in payload:
            result["connection_state"] = payload["connection_state"]
        return result
    if not isinstance(payload, dict) or not isinstance(payload.get("configs"), list):
        return {"ok": False, "configs": [], "error": "ALAS API returned an invalid config catalog"}
    configs: list[str] = []
    seen: set[str] = set()
    for item in payload["configs"]:
        if not isinstance(item, str):
            continue
        name = item.strip()
        if name and name not in seen:
            configs.append(name)
            seen.add(name)
    result = {"ok": True, "configs": configs}
    if isinstance(payload.get("instances"), list):
        # Internal catalog only: serials must never be added to user payloads.
        result["instances"] = payload["instances"]
    return result


def status_for_config(
    config_name: str, include_configs: bool = False, *,
    deadline: float | None = None, before_open: Callable[[], bool] | None = None,
    fresh: bool = False,
) -> dict:
    settings = _settings()
    config_name = sanitize_config_name(config_name or settings.get("current_config") or "alas")
    result = {
        "ok": True,
        "mode": "redawn",
        "checked_at": int(time.time()),
        "settings": {key: value for key, value in settings.items() if key != "current_config"},
        "configured": bool(settings.get("enabled") and settings.get("token_set")),
        "status": "disabled" if not settings.get("enabled") else "disconnected",
        "task": "",
        "config": config_name,
        "configs": [config_name],
    }
    if not settings.get("enabled"):
        return result
    options = {"deadline": deadline, "before_open": before_open}
    if include_configs:
        payload, _, err = request_api("configs", timeout=2.0, **options)
        if err:
            result.update({"ok": False, "error": err})
        elif isinstance(payload, dict) and isinstance(payload.get("configs"), list):
            result["configs"] = [str(item) for item in payload["configs"] if str(item)]
    params = {"config": config_name}
    if fresh:
        params["fresh"] = True
    payload, _, err = request_api("status", params=params, timeout=2.0, **options)
    if err:
        result.update({"ok": False, "error": err})
        return result
    if isinstance(payload, dict):
        result["status"] = str(payload.get("status") or "disconnected")
        result["task"] = str(payload.get("task") or "")
        result["config"] = str(payload.get("config") or config_name)
    return result


def control_for_config(
    action: str, config_name: str, *, deadline: float | None = None, before_open: Callable[[], bool] | None = None,
    refresh_status: bool = True, expected_mode: str | None = None,
) -> dict:
    current = sanitize_config_name(config_name)
    if expected_mode not in (None, "redawn"):
        return {"ok": False, "error": "ALAS mode changed", "status_code": 409}
    if action in ("toggle", "restart"):
        state = status_for_config(current, False, fresh=True, deadline=deadline, before_open=before_open)
        current_status = state.get("status")
        if (not state.get("ok") or state.get("config") != current or state.get("mode") != "redawn"
                or current_status not in {"running", "stopped", "idle", "error"}):
            return {"ok": False, "error": state.get("error") or "ALAS status is not ready", "status_code": 502}
        # Explicit stop may also shut down the emulator. A restart must never
        # be implemented as a stop/start sequence.
        if current_status == "running" and action == "toggle":
            action = "stop"
        elif current_status in REDAWN_STARTABLE:
            action = "start"
        else:
            return {"ok": False, "error": "ALAS instance is busy", "status_code": 409}
    payload, code, err = request_api(action, method="POST", params={"config": current}, timeout=8.0,
                                     deadline=deadline, before_open=before_open, expected_mode=expected_mode)
    if err:
        return {"ok": False, "error": err, "status_code": code}
    if isinstance(payload, dict) and payload.get("ok") is False:
        return {"ok": False, "error": "ALAS operation failed", "status_code": 502}
    result = {"ok": True, "action": action, "config": current, "result": payload}
    if refresh_status:
        result["alas"] = status_for_config(current, False, fresh=True)
    return result


def get_config(config_name: str | None = None, *, expected_mode: str | None = None) -> dict:
    current = sanitize_config_name(config_name or legacy_config_name())
    payload, code, err = request_api("config", params={"config": current}, timeout=4.0, expected_mode=expected_mode)
    if err:
        return {"ok": False, "error": err, "status_code": code}
    result = {"ok": True, "config": current, "data": payload.get("data", payload) if isinstance(payload, dict) else payload}
    if isinstance(payload, dict) and isinstance(payload.get("revision"), str):
        result["revision"] = payload["revision"]
    return result


def create_instance(name: str, source: str | None = None) -> dict:
    # Names must be valid in *both* systems. A native-only name (such as a
    # template-prefixed name) would vanish from Gate's binding selectors.
    for item in ([name] if source is None else [name, source]):
        if not redawn.valid_name(item) or sanitize_config_name(item) != item:
            raise ValueError("invalid config name")
    payload, code, err = request_api(
        "create", method="POST", params={"config": name}, body={"source": source} if source else {},
        timeout=6.0, expected_mode="redawn",
    )
    if err:
        return {"ok": False, "error": err, "status_code": code}
    if not isinstance(payload, dict) or payload.get("ok") is not True or payload.get("config") != name:
        return {"ok": False, "error": "ALAS operation failed", "status_code": 502}
    return {"ok": True, "config": name}


def redawn_writable(name: str) -> bool:
    state = status_for_config(name, False, fresh=True)
    return bool(state.get("ok") and state.get("mode") == "redawn" and state.get("config") == name
                and state.get("status") in REDAWN_STARTABLE)


def save_config(
    source: str, target: str, data: object, update_current: bool = True, *,
    revision: str | None = None, expected_mode: str | None = None,
) -> dict:
    source = sanitize_config_name(source)
    target = sanitize_config_name(target)
    if (expected_mode not in (None, "redawn") or source != target or not isinstance(revision, str)
            or not revision or not redawn_writable(target)):
        return {"ok": False, "error": "ALAS configuration conflict", "status_code": 409}
    payload, code, err = request_api("config", method="PUT", params={"config": source, "target": target},
                                     body={"data": data, "revision": revision}, timeout=6.0, expected_mode=expected_mode)
    if err:
        return {"ok": False, "error": err, "status_code": code}
    if update_current:
        storage.set_setting("alas_current_config", target)
    result = {"ok": True, "config": target, "result": payload, "alas": status_for_config(target, True)}
    if isinstance(payload, dict) and isinstance(payload.get("revision"), str):
        result["revision"] = payload["revision"]
    return result
