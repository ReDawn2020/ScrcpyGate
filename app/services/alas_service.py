"""ALAS binding, status and administrator read-model services."""

from __future__ import annotations

import asyncio
import logging
import time

from fastapi import HTTPException

from .. import alas, i18n, redawn, redawn_visibility, storage
from ..http_helpers import (
    alas_embed_route_class,
    public_error_detail,
)
from ..runtime import RuntimeState
from ..workers import ALAS_OVERVIEW_MAX_WORKERS, alas_overview_executor
from .mirror_service import resolve_device_or_404

log = logging.getLogger("webscrcpy.main")
ADMIN_ALAS_OVERVIEW_CONCURRENCY = ALAS_OVERVIEW_MAX_WORKERS


def runtime_catalog(runtime: RuntimeState | None = None) -> dict:
    """Share ReDawnUI's one-second, invalidatable instances.list snapshot."""
    return alas.list_configs(fresh=runtime is None)


def _alas_internal_error(error: BaseException) -> str:
    """Reduce upstream exceptions to stable categories before exposing status."""
    if isinstance(error, (OSError, TimeoutError, ConnectionError)):
        return "ALAS Runtime unreachable"
    return "ALAS Runtime request failed"


__all__ = [
    "ADMIN_ALAS_OVERVIEW_CONCURRENCY",
    "admin_alas_overview",
    "admin_alas_overview_local",
    "admin_alas_payload",
    "admin_alas_permissions_payload",
    "runtime_catalog",
    "admin_alas_status_for_config",
    "admin_overview_storage_payload",
    "admin_runtime_alas_config_names",
    "alas_binding_for_user",
    "alas_device_for_user",
    "auto_bind_admin_configs",
    "bound_alas_config_names",
    "cached_public_alas_status",
    "clear_alas_status_cache",
    "log_alas_embed_denied",
    "log_alas_websocket_close",
    "match_runtime_configs_to_devices",
    "public_admin_alas_bindings",
    "public_alas_status",
    "public_config_matches",
    "public_user_alas_bindings",
    "require_alas_binding",
    "workbench_alas_configs",
]


def log_alas_embed_denied(user: dict, binding: dict | None, channel: str, path: str, reason: str) -> None:
    """Write a redacted ALAS embed denial record without request payloads."""
    log.warning(
        "ALAS_EMBED_DENIED channel=%s user=%s role=%s bound=%s route=%s reason=%s",
        channel,
        (user or {}).get("username", ""),
        (user or {}).get("role", ""),
        bool(binding and binding.get("config_name")),
        alas_embed_route_class(path),
        reason,
    )


def log_alas_websocket_close(
    connection_id: str,
    user: dict | None,
    reason: str,
    code: int,
    *,
    permission: str = "none",
    phase: str = "authorization",
) -> None:
    """Record WebSocket close metadata without paths, queries, or payloads."""
    # Username and role are routing context, not secrets; tokens, query strings
    # and message bodies must never be logged here.
    log.warning(
        "ALAS_WS_CLOSE connection=%s event=close phase=%s code=%s reason=%s permission=%s user=%s role=%s task=none",
        connection_id,
        phase,
        code,
        reason,
        permission,
        (user or {}).get("username", ""),
        (user or {}).get("role", ""),
    )


def _alas_binding_accessible(user: dict, binding: dict) -> bool:
    """Authorize the stored device even when the caller omits its selector."""
    if user.get("role") == "admin":
        return True
    device_id = str(binding.get("device_id") or "").strip()
    return bool(
        device_id and binding.get("username") == user["username"]
        and storage.user_can(user["username"], device_id, "view")
    )


def _admin_device_bindings(username: str, device_id: str) -> list[dict]:
    """Show each shared configuration once, preferring the administrator's own defaults."""
    rows = storage.list_user_alas_bindings(device_id=device_id)
    rows.sort(key=lambda row: row["username"] != username)
    configs = {}
    for row in rows:
        configs.setdefault(row["config_name"].lower(), row)
    return list(configs.values())


def alas_binding_for_user(
    user: dict,
    allow_admin_global: bool = False,
    config_name: str | None = None,
    device_id: str | None = None,
) -> dict | None:
    requested = str(config_name or "").strip()
    if requested:
        try:
            requested = alas.sanitize_config_name(requested)
        except ValueError:
            return None
        if user.get("role") == "admin" and device_id is not None:
            binding = storage.get_user_alas_binding(user["username"], requested, device_id) or storage.get_alas_binding_by_config(requested, device_id)
        else:
            binding = storage.get_user_alas_binding(user["username"], requested, device_id)
    else:
        if user.get("role") == "admin" and device_id is not None:
            bindings = _admin_device_bindings(user["username"], device_id)
            binding = bindings[0] if bindings else None
        else:
            binding = storage.get_user_alas_config(user["username"], device_id)
    if binding and binding.get("config_name"):
        if not _alas_binding_accessible(user, binding):
            return None
        if user.get("role") == "admin":
            binding = {**binding, "can_run": True, "can_edit": True}
        return binding
    if user.get("role") != "admin" or (device_id is None and not allow_admin_global):
        return None
    # Keep a device context even for the administrator's global fallback.
    # An implicit native selection must exist, never invent a legacy 'alas'.
    selected = requested
    if not selected:
        names = admin_runtime_alas_config_names()
        if not names:
            return None
        selected = names[0]
    return {
        "username": user["username"], "config_name": selected,
        "device_id": device_id, "device_name": "", "can_run": True, "can_edit": True,
        "is_default": not requested, "updated_at": 0, "admin_fallback": True,
    }


def require_alas_binding(
    user: dict,
    *,
    config_name: str | None = None,
    device_id: str | None = None,
    run: bool = False,
    edit: bool = False,
) -> dict:
    requested = str(config_name or "").strip()
    if requested:
        try:
            requested = alas.sanitize_config_name(requested)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=i18n.translate("server.error.invalid_alas_config")) from exc
    binding = alas_binding_for_user(
        user,
        allow_admin_global=user.get("role") == "admin",
        config_name=requested or None,
        device_id=device_id,
    )
    if not binding:
        raise HTTPException(status_code=403, detail=i18n.translate("server.error.alas_config_not_bound"))
    if run and not binding.get("can_run"):
        raise HTTPException(status_code=403, detail=i18n.translate("server.error.alas_run_denied"))
    if edit and not binding.get("can_edit"):
        raise HTTPException(status_code=403, detail=i18n.translate("server.error.alas_edit_denied"))
    try:
        binding["config_name"] = alas.sanitize_config_name(binding.get("config_name"))
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=i18n.translate("server.error.invalid_bound_alas_config")) from exc
    return binding


def public_user_alas_bindings(user: dict, device_id: str | None = None) -> list[dict]:
    if user.get("role") == "admin":
        bindings = (
            _admin_device_bindings(user["username"], device_id)
            if device_id is not None
            else storage.list_user_alas_bindings(user["username"])
        )
    else:
        bindings = storage.list_user_alas_bindings(user["username"], device_id, public_labels=True)
    return [
        {
            "config_name": binding["config_name"],
            "device_id": storage.public_device_id(binding.get("device_id")) if binding.get("device_id") else "",
            "device_name": str(binding.get("device_name") or ""),
            "can_run": bool(user.get("role") == "admin" or binding.get("can_run")),
            "can_edit": bool(user.get("role") == "admin" or binding.get("can_edit")),
            "is_default": bool(binding.get("is_default")),
        }
        for binding in bindings
        if binding and binding.get("config_name") and _alas_binding_accessible(user, binding)
    ]


def workbench_alas_configs(user: dict, device_id: str | None) -> dict:
    """Append native admin choices without creating grants or displacing a device default."""
    configs = public_user_alas_bindings(user, device_id)
    default_config = next((item["config_name"] for item in configs if item["is_default"]), "")
    if not default_config and len(configs) == 1:
        default_config = configs[0]["config_name"]
    if user.get("role") == "admin":
        names = admin_runtime_alas_config_names(prefer_default=not configs)
        seen = {item["config_name"].lower() for item in configs}
        public_id = storage.public_device_id(device_id) if device_id else ""
        for name in names:
            key = name.lower()
            if key in seen:
                continue
            seen.add(key)
            if not configs:
                default_config = name
            configs.append({
                "config_name": name, "device_id": public_id, "device_name": "",
                "can_run": True, "can_edit": True, "is_default": not configs, "admin_fallback": True,
            })
    return {"configs": configs, "default_config": default_config, "mode": "redawn"}


def public_admin_alas_bindings(bindings: list[dict]) -> list[dict]:
    """Expose ALAS assignments without leaking internal device identifiers."""
    result = []
    for binding in bindings:
        item = dict(binding)
        internal_device_id = str(item.pop("device_id", "") or "").strip()
        item["device_id"] = storage.public_device_id(internal_device_id) if internal_device_id else ""
        item["device_name"] = str(item.get("device_name") or "")
        result.append(item)
    return result


def _runtime_config_names(catalog: dict) -> list[str]:
    names: list[str] = []
    for raw in catalog.get("configs") or []:
        try:
            name = alas.sanitize_config_name(raw)
        except ValueError:
            continue
        if name not in names:
            names.append(name)
    return names


def _device_endpoint_index() -> dict[str, list[dict]]:
    """`host:port` → 设备列表（跳过回环地址）。"""
    index: dict[str, list[dict]] = {}
    for device in storage.list_all_devices():
        host, port = alas.adb_endpoint_parts(device.get("address") or device.get("id") or "")
        if not host or alas.is_loopback_endpoint(host):
            continue
        index.setdefault(f"{host}:{port}", []).append(device)
    return index


def match_runtime_configs_to_devices(runtime: RuntimeState | None = None) -> dict:
    """只读：Runtime 配置里的模拟器 ADB 地址 ↔ 本机设备的配对结果。

    与 `auto_bind_admin_configs` **共用同一份判定代码**，所以管理页里「选设备自动带出
    配置 / 选配置自动带出设备」给出的配对，和自动绑定真正落库的配对不会出现分歧。
    每条一个 state：`matched` / `no_address` / `not_network_address` / `loopback` /
    `no_device` / `ambiguous`。

    每条 match 里的 `internal_id` 只给本模块内部（自动绑定）用，对外接口必须剥掉。
    """
    settings = alas.public_settings()
    if not settings.get("enabled") or not settings.get("token_set"):
        return {"ok": False, "error": "ALAS_RUNTIME_NOT_CONFIGURED", "matches": []}
    catalog = runtime_catalog(runtime)
    names = _runtime_config_names(catalog)
    if not names:
        return {
            "ok": False,
            "error": public_error_detail(catalog.get("error")) or "ALAS_RUNTIME_CATALOG_EMPTY",
            "matches": [],
        }
    endpoints = _device_endpoint_index()
    matches: list[dict] = []
    instances = {item["name"]: item for item in catalog.get("instances", [])}
    for name in names:
        serial = str(instances.get(name, {}).get("serial") or "").strip()
        if not serial or serial.strip().lower() == "auto":
            # `auto` 是 ALAS 的「自动探测」，等于没有显式地址。
            matches.append({"config_name": name, "state": "no_address", "address": ""})
            continue
        host, port = alas.adb_endpoint_parts(serial)
        if not host:
            matches.append({"config_name": name, "state": "not_network_address", "address": str(serial)})
            continue
        endpoint = f"{host}:{port}"
        if alas.is_loopback_endpoint(host):
            matches.append({"config_name": name, "state": "loopback", "address": endpoint})
            continue
        found = endpoints.get(endpoint) or []
        if not found:
            matches.append({"config_name": name, "state": "no_device", "address": endpoint})
            continue
        if len(found) > 1:
            matches.append(
                {"config_name": name, "state": "ambiguous", "address": endpoint, "devices": len(found)}
            )
            continue
        device = found[0]
        internal_id = str(device.get("id") or "")
        matches.append(
            {
                "config_name": name,
                "state": "matched",
                "address": endpoint,
                "internal_id": internal_id,
                "device_id": storage.public_device_id(internal_id) if internal_id else "",
                "device_name": str(device.get("name") or ""),
            }
        )
    return {
        "ok": True,
        "configs": len(names),
        "devices": sum(len(items) for items in endpoints.values()),
        "matches": matches,
        "truncated": False,
    }


def public_config_matches(runtime: RuntimeState | None = None) -> dict:
    """管理页只读接口用的副本：剥掉内部设备 id。"""
    report = match_runtime_configs_to_devices(runtime)
    matches = []
    for item in report.get("matches") or []:
        matches.append({key: value for key, value in item.items() if key != "internal_id"})
    cleaned = {key: value for key, value in report.items() if key != "matches"}
    cleaned["matches"] = matches
    return cleaned


def auto_bind_admin_configs(username: str, runtime: RuntimeState | None = None) -> dict:
    """按 ALAS 配置里的模拟器 ADB 地址，给该管理员补齐缺失的配置关联。

    规则（用户确认过的口径）：
      * 只认**完全一致**的 `host:port`（`app.alas.adb_endpoint_parts` 解析）；
      * 回环地址（`127.0.0.1` / `localhost` / `::1` / `0.0.0.0`）一律跳过 ——
        同机多台转发设备会撞到同一个地址，宁可留给管理员手工绑定；
      * **只补缺失项**：该管理员已有该配置的绑定行时原样保留（手工绑定优先），
        指向别的设备也不改；
      * 不碰其它用户的数据（普通用户的 ALAS 权限仍需管理员显式授权）。

    返回逐条报告：`created` 为新建的绑定，`skipped` 带原因（`no_address` /
    `not_network_address` / `loopback` / `no_device` / `ambiguous` / `already_bound` /
    `device_conflict`）。
    """
    target = str(username or "").strip()
    account = storage.get_user(target) if target else None
    if not account or str(account["role"]) != "admin":
        return {"ok": False, "error": "admin_required", "created": [], "skipped": []}

    report = match_runtime_configs_to_devices(runtime)
    if not report.get("ok"):
        return {
            "ok": False,
            "error": str(report.get("error") or "ALAS_RUNTIME_NOT_CONFIGURED"),
            "created": [],
            "skipped": [],
        }

    bound = {
        str(row.get("config_name") or ""): row
        for row in storage.list_user_alas_bindings(username=target)
    }
    created: list[dict] = []
    skipped: list[dict] = []
    for item in report.get("matches") or []:
        name = str(item.get("config_name") or "")
        if not name:
            continue
        existing = bound.get(name)
        if existing is not None:
            existing_device = str(existing.get("device_id") or "").strip()
            skipped.append(
                {
                    "config_name": name,
                    "reason": "already_bound",
                    "device_id": storage.public_device_id(existing_device) if existing_device else "",
                }
            )
            continue
        state = str(item.get("state") or "")
        if state != "matched":
            entry: dict = {"config_name": name, "reason": state}
            if item.get("address"):
                entry["address"] = item["address"]
            if item.get("detail"):
                entry["detail"] = item["detail"]
            if item.get("devices"):
                entry["devices"] = item["devices"]
            skipped.append(entry)
            continue
        device_id = str(item.get("internal_id") or "")
        endpoint = str(item.get("address") or "")
        try:
            storage.upsert_user_alas_binding_with_view(
                target, name, True, True, device_id=device_id, grant_view=False
            )
        except storage.AlasConfigDeviceConflict:
            skipped.append({"config_name": name, "reason": "device_conflict", "address": endpoint})
        except ValueError as exc:
            skipped.append({"config_name": name, "reason": str(exc) or "bind_rejected", "address": endpoint})
        else:
            created.append(
                {
                    "config_name": name,
                    "address": endpoint,
                    "device_id": str(item.get("device_id") or ""),
                    "device_name": str(item.get("device_name") or ""),
                }
            )
    log.info(
        "ALAS_AUTO_BIND admin=%s configs=%s devices=%s created=%s skipped=%s",
        target,
        int(report.get("configs") or 0),
        int(report.get("devices") or 0),
        len(created),
        len(skipped),
    )
    return {
        "ok": True,
        "admin": target,
        "configs": int(report.get("configs") or 0),
        "devices": int(report.get("devices") or 0),
        "created": created,
        "skipped": skipped,
    }


async def public_alas_status(result: dict, binding: dict, *, user: dict) -> dict:
    # Allowlist the per-binding view: internal catalog rows contain other
    # instances' names, device addresses and tasks; settings contain the WebUI URL.
    keys = ("ok", "checked_at", "configured", "status", "task", "config", "error")
    cleaned = {key: result[key] for key in keys if key in result}
    cleaned["mode"] = "redawn"
    cleaned["config"] = binding.get("config_name") or cleaned.get("config") or ""
    cleaned["can_run"] = bool(binding.get("can_run"))
    cleaned["can_edit"] = bool(binding.get("can_edit"))
    if cleaned.get("error"):
        cleaned["error"] = public_error_detail(cleaned["error"])
    if user.get("role") != "admin" and cleaned.get("task"):
        try:
            rules = await asyncio.to_thread(redawn_visibility.load_rules, user["username"])
            visible = rules.visible(cleaned["task"])
        except Exception as exc:
            log.warning("REDAWN_TASK_VISIBILITY_FAILED error_type=%s", type(exc).__name__)
            visible = False
        if not visible:
            cleaned["task"] = ""
    return cleaned


async def cached_public_alas_status(user: dict, binding: dict) -> dict:
    """Share only the upstream snapshot, never a user's projected task visibility."""
    config_name = str(binding.get("config_name") or "").strip()
    if not config_name:
        return {
            "ok": False,
            "configured": False,
            "mode": "redawn",
            "status": "unbound",
            "config": "",
            "can_run": False,
            "can_edit": False,
            "error": i18n.translate("server.error.alas_config_not_bound"),
        }
    try:
        config_name = alas.sanitize_config_name(config_name)
    except ValueError:
        return {
            "ok": False,
            "configured": False,
            "mode": "redawn",
            "status": "invalid_config",
            "config": "",
            "can_run": False,
            "can_edit": False,
        }
    try:
        result = await asyncio.to_thread(alas.status_for_config, config_name, False)
    except Exception as exc:  # Runtime reachability is a user-visible state, not a 500.
        log.warning("ALAS_STATUS_FAILED config=%s error_type=%s", config_name, type(exc).__name__)
        result = {
            "ok": False,
            "status": "unreachable",
            "config": config_name,
            "error": _alas_internal_error(exc),
        }
    payload = await public_alas_status(result, {**binding, "config_name": config_name}, user=user)
    payload["checked_at"] = int(time.time())
    return payload


def clear_alas_status_cache(runtime: RuntimeState) -> None:
    """Invalidate runtime status after an explicit ALAS operation."""
    redawn.invalidate()


def bound_alas_config_names(bindings: list[dict] | None = None) -> list[str]:
    """Return unique ALAS config names that are explicitly bound to users."""
    seen: set[str] = set()
    names: list[str] = []
    for binding in bindings if bindings is not None else storage.list_user_alas_bindings():
        raw = str(binding.get("config_name") or "").strip()
        if not raw:
            continue
        try:
            name = alas.sanitize_config_name(raw)
        except ValueError:
            continue
        if name in seen:
            continue
        seen.add(name)
        names.append(name)
    return names


def admin_runtime_alas_config_names(*, prefer_default: bool = True) -> list[str]:
    """Keep catalog order when bindings already supply the initial selection."""
    settings = alas.public_settings()
    if not settings.get("enabled") or not settings.get("token_set"):
        return []
    try:
        result = alas.list_configs()
    except Exception as exc:
        log.warning("ALAS_ADMIN_CATALOG_FAILED error_type=%s", type(exc).__name__)
        return []
    names = _runtime_config_names(result)
    if prefer_default and names:
        preferred = alas.legacy_config_name()
        if preferred in names:
            names.remove(preferred)
            names.insert(0, preferred)
    return names


def _redawn_statuses(catalog: dict, names: list[str]) -> dict[str, dict]:
    """Build all rows from a single instances.list, without additional RPCs."""
    instances = {item["name"]: item for item in catalog.get("instances", [])}
    checked_at = int(time.time())
    statuses = {}
    for name in names:
        row = instances.get(name)
        if row is None:
            # A stored binding may outlive the upstream instance. Never create
            # one implicitly, or treat an absent instance as stopped.
            statuses[name] = {
                "ok": False, "config": name, "status": "disconnected", "task": "", "checked_at": checked_at,
                "error": public_error_detail(catalog.get("error") or "ALAS instance not found"),
            }
        else:
            statuses[name] = {
                "ok": True, "config": name, "status": row["status"], "checked_at": checked_at,
                "task": str(row.get("currentTask") or ""), "error": "",
            }
    return statuses


def admin_alas_status_for_config(
    config_name: str | None = None,
    bindings: list[dict] | None = None,
    runtime: RuntimeState | None = None,
) -> dict:
    settings = alas.public_settings()
    bound_configs = bound_alas_config_names(bindings)
    selected = str(config_name or "").strip()
    explicit = bool(selected)
    if explicit:
        try:
            selected = alas.sanitize_config_name(selected)
        except ValueError as exc:
            raise HTTPException(status_code=400, detail=i18n.translate("server.error.invalid_alas_config_name")) from exc
    elif bound_configs:
        selected = bound_configs[0]
    enabled = bool(settings.get("enabled"))
    token_set = bool(settings.get("token_set"))
    configured = bool(enabled and token_set)
    if not configured:
        error = i18n.translate("server.status.alas_control_disabled")
        config_names = list(bound_configs)
        if selected and selected not in config_names:
            config_names.insert(0, selected)
        return {
            "ok": True,
            "mode": "redawn",
            "settings": settings,
            "enabled": False,
            "token_set": token_set,
            "configured": False,
            "status": "disabled",
            "task": "",
            "config": selected,
            "configs": config_names,
            "bound_configs": list(bound_configs),
            "runtime_configs": [],
            "config_statuses": [
                {
                    "config": name,
                    "status": "disabled",
                    "task": "",
                    "ok": True,
                    "error": error,
                }
                for name in config_names
            ],
            "error": error,
        }
    try:
        catalog = runtime_catalog(runtime)
    except Exception as exc:
        catalog = {"ok": False, "error": _alas_internal_error(exc)}
        if isinstance(exc, OSError):
            catalog["connection_state"] = "unreachable"
    connected = catalog.get("ok") is True
    catalog_names = _runtime_config_names(catalog) if connected else []
    # Only the overview follows the live catalog. Retain stale bindings as separate rows.
    if not explicit and connected:
        selected = ""
        if catalog_names:
            preferred = alas.legacy_config_name()
            selected = preferred if preferred in catalog_names else catalog_names[0]
    names = list(dict.fromkeys(([selected] if selected else []) + bound_configs + catalog_names))
    # A failed catalog tells us nothing about the existence or state of a binding.
    statuses = _redawn_statuses(catalog, names) if connected else {}
    if selected in statuses:
        result = statuses[selected]
    else:
        # An empty WebUI is a valid target for the first explicit creation.
        result = {"ok": connected, "config": selected, "status": "unknown", "task": "",
                  "error": public_error_detail(catalog.get("error"))}
    return {
        **result, "mode": "redawn", "settings": settings, "enabled": enabled, "token_set": token_set,
        "configured": True, "configs": names, "bound_configs": bound_configs, "runtime_configs": catalog_names,
        "connection_state": "connected" if connected else redawn.connection_failure(catalog.get("connection_state")),
        "config_statuses": list(statuses.values()),
    }


def _alas_overview_owners(assignments: list[dict]) -> dict[str, str]:
    owners: dict[str, str] = {}
    for binding in assignments:
        try:
            name = alas.sanitize_config_name(binding.get("config_name"))
        except ValueError:
            continue
        owners[name] = "" if name in owners else str(binding.get("username") or "").strip()
    return owners


def admin_alas_overview_local(bindings: list[dict] | None = None) -> dict:
    """Build a network-free ALAS summary while preserving the legacy fields."""
    settings = alas.public_settings()
    assignments = bindings if bindings is not None else storage.list_user_alas_bindings()
    config_names = bound_alas_config_names(assignments)
    owners = _alas_overview_owners(assignments)
    enabled = bool(settings.get("enabled"))
    token_set = bool(settings.get("token_set"))
    configured = bool(enabled and token_set)
    selected = config_names[0] if config_names else ""
    status = "unknown" if configured else "disabled"
    error = "" if configured else i18n.translate("server.status.alas_control_disabled")
    config_statuses = [
        {
            "config": name,
            "username": owners.get(name, ""),
            "device_id": next((storage.public_device_id(str(item.get("device_id"))) for item in assignments if str(item.get("config_name") or "") == name and item.get("device_id")), ""),
            "status": status,
            "task": "",
            "ok": True,
            "error": error,
        }
        for name in config_names
    ] if not configured else []
    return {
        "ok": True,
        "mode": "redawn",
        "settings": settings,
        "enabled": enabled,
        "token_set": token_set,
        "configured": configured,
        "status": status,
        "task": "",
        "config": selected,
        "configs": config_names,
        "bound_configs": list(config_names),
        "runtime_configs": [],
        "config_statuses": config_statuses,
        "config_count": len(config_names),
        "running_count": 0,
        "error": error,
        "catalog_error": "",
        "bindings": public_admin_alas_bindings(assignments),
    }


async def _admin_alas_call(func, *args) -> dict:
    loop = asyncio.get_running_loop()
    return await loop.run_in_executor(alas_overview_executor, func, *args)


async def admin_alas_overview(bindings: list[dict] | None = None) -> dict:
    """Load every discoverable ALAS config without delaying the base overview."""
    assignments = bindings if bindings is not None else await asyncio.to_thread(storage.list_user_alas_bindings)
    summary = await asyncio.to_thread(admin_alas_overview_local, assignments)
    if not summary["configured"]:
        return summary

    bound_configs = list(summary["bound_configs"])
    owners = _alas_overview_owners(assignments)

    try:
        catalog = await _admin_alas_call(alas.list_configs)
    except Exception as exc:
        log.warning("ALAS_OVERVIEW_CATALOG_FAILED error_type=%s", type(exc).__name__)
        catalog = {"ok": False, "error": _alas_internal_error(exc)}
    if not catalog.get("ok"):
        error = public_error_detail(catalog.get("error") or "ALAS Runtime request failed")
        return {**summary, "ok": False, "error": error, "catalog_error": error}
    runtime_configs = _runtime_config_names(catalog)
    config_names = list(dict.fromkeys(runtime_configs + bound_configs))
    status_by_config = _redawn_statuses(catalog, config_names)

    config_statuses = []
    errors = [str(catalog.get("error") or "")]
    for name in config_names:
        result = status_by_config.get(name) or {}
        binding = next((item for item in assignments if str(item.get("config_name") or "") == name and item.get("device_id")), None)
        item = {
            "config": name,
            "username": owners.get(name, ""),
            "device_id": storage.public_device_id(str(binding.get("device_id"))) if binding else "",
            "checked_at": result.get("checked_at"),
            "status": str(result.get("status") or "unknown"),
            "task": str(result.get("task") or ""),
            "ok": bool(result.get("ok", not result.get("error"))),
            "error": public_error_detail(result.get("error")),
        }
        config_statuses.append(item)
        errors.append(item["error"])
    running_count = sum(item["status"] == "running" for item in config_statuses)
    has_error = bool(catalog.get("error")) or any(not item["ok"] or item["status"] == "error" for item in config_statuses)
    overall_status = "error" if has_error else "running" if running_count else "stopped" if config_statuses else "unknown"
    first_error = public_error_detail(next((error for error in errors if error), ""))
    primary_name = bound_configs[0] if bound_configs else config_names[0] if config_names else ""
    primary_status = status_by_config.get(primary_name) or {}
    return {
        **summary,
        "ok": not has_error,
        "status": overall_status,
        "task": str(primary_status.get("task") or ""),
        "config": primary_name,
        "configs": config_names,
        "bound_configs": bound_configs,
        "runtime_configs": runtime_configs,
        "config_statuses": config_statuses,
        "config_count": len(config_statuses),
        "running_count": running_count,
        "error": first_error,
        "catalog_error": public_error_detail(catalog.get("error")),
        "bindings": public_admin_alas_bindings(assignments),
    }


def admin_alas_payload(config_name: str | None = None, runtime: RuntimeState | None = None) -> dict:
    """ALAS 管理页首屏读模型；未传入 runtime 时强制刷新原生实例快照。"""
    bindings = storage.list_user_alas_configs()
    assignments = storage.list_user_alas_bindings()
    return {
        # token_key 只是密钥状态（是否配置/是否有效/来源），不含密钥本身。
        "settings": {**alas.public_settings(), "token_key": alas.token_key_state()},
        "status": admin_alas_status_for_config(config_name, assignments, runtime),
        "bindings": public_admin_alas_bindings(bindings),
        "assignments": public_admin_alas_bindings(assignments),
        "bound_configs": bound_alas_config_names(assignments),
    }


def _with_effective(bindings: list[dict], active_usernames: set[str]) -> list[dict]:
    """给归属行标出「这个账号现在到底能不能用这条授权」。

    停用/已到期的账号（``user_is_active`` 为假）写了绑定也不会生效，读模型里必须
    区分开，否则管理员看到的是一条看起来正常、实际全部被 user_can / require_alas_binding
    拒绝的授权。
    """
    rows = []
    for binding in bindings:
        item = dict(binding)
        username = str(item.get("username") or "")
        item["user_active"] = bool(username and username in active_usernames)
        item["effective"] = bool(item["user_active"] and item.get("config_name"))
        rows.append(item)
    return rows


def admin_alas_permissions_payload() -> dict:
    devices = storage.list_all_devices()
    users = storage.list_users()
    active_usernames = {str(user["username"]) for user in users if storage.user_is_active(user)}
    return {
        "bindings": _with_effective(public_admin_alas_bindings(storage.list_user_alas_configs()), active_usernames),
        "assignments": _with_effective(public_admin_alas_bindings(storage.list_user_alas_bindings()), active_usernames),
        "users": users,
        "devices": [
            {
                "device_id": storage.public_device_id(device["id"]),
                "name": str(device.get("name") or ""),
                "enabled": bool(device.get("enabled")),
            }
            for device in devices
        ],
    }


def admin_overview_storage_payload() -> tuple[list[dict], list[dict], list[dict], dict]:
    alas_bindings = storage.list_user_alas_bindings()
    return (
        storage.list_all_devices(),
        storage.list_users(),
        alas_bindings,
        admin_alas_overview_local(alas_bindings),
    )


def alas_device_for_user(user: dict, device_ref: str | None) -> str | None:
    """Resolve an optional public device reference and enforce view access."""
    ref = str(device_ref or "").strip()
    if not ref:
        return None
    device_id = resolve_device_or_404(ref)
    if not storage.user_can(user["username"], device_id, "view"):
        raise HTTPException(status_code=403, detail=i18n.translate("server.error.device_denied"))
    return device_id
