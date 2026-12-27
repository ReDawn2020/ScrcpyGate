"""Opt-in, read-only ReDawnUI health checks."""

from __future__ import annotations

import asyncio
import logging
from collections.abc import Callable
from typing import Any

from .. import alas
from ..config import env_bool, env_float
from ..config_defaults import DEFAULTS
from ..logging_config import log_event

log = logging.getLogger("webscrcpy.alas")

ALAS_HEALTH_CHECK_INTERVAL_SECONDS = 86_400.0
ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS = 60.0
ALAS_HEALTH_CHECK_MIN_INTERVAL_SECONDS = 300.0
ALAS_HEALTH_CHECK_MAX_INTERVAL_SECONDS = 604_800.0
ALAS_HEALTH_CHECK_MAX_STARTUP_DELAY_SECONDS = 3_600.0

EXPLICITLY_UNHEALTHY_STATUSES = frozenset({"error", "unreachable"})


def _names_from_catalog(payload: object) -> list[str]:
    if not isinstance(payload, dict) or not payload.get("ok", False):
        return []
    names: list[str] = []
    seen: set[str] = set()
    for raw in payload.get("configs") or []:
        try:
            name = alas.sanitize_config_name(raw)
        except (TypeError, ValueError):
            continue
        if name not in seen:
            names.append(name)
            seen.add(name)
    return names


def _normal_status(result: object) -> str:
    if not isinstance(result, dict):
        return "unreachable"
    return str(result.get("status") or "unknown").strip().lower() or "unknown"


def check_once(
    *,
    settings_loader: Callable[[], dict] = alas.public_settings,
    catalog_loader: Callable[[], dict] = alas.list_configs,
) -> dict[str, Any]:
    """Report a single catalog snapshot without issuing control commands."""

    settings = settings_loader() or {}
    if settings.get("mode") != "redawn" or not settings.get("enabled") or not settings.get("token_set"):
        return {"ok": True, "skipped": "disabled", "checked": 0, "failed": [], "statuses": {}}

    try:
        catalog = catalog_loader() or {}
    except Exception as exc:  # pragma: no cover - injected failure path
        log_event(log, "ALAS_HEALTH_CATALOG_FAILED", level=logging.WARNING, error_type=type(exc).__name__)
        return {"ok": False, "skipped": "catalog_error", "checked": 0, "failed": [], "statuses": {}}
    if not isinstance(catalog, dict) or not catalog.get("ok", False):
        log_event(log, "ALAS_HEALTH_CATALOG_UNAVAILABLE", level=logging.WARNING)
        return {"ok": False, "skipped": "catalog_error", "checked": 0, "failed": [], "statuses": {}}
    names = _names_from_catalog(catalog)
    if not names:
        log_event(log, "ALAS_HEALTH_NO_CONFIGS", level=logging.INFO)
        return {"ok": True, "skipped": "no_configs", "checked": 0, "failed": [], "statuses": {}}

    statuses: dict[str, str] = {}
    failed: list[str] = []
    instances = {item["name"]: item for item in catalog.get("instances") or []
                 if isinstance(item, dict) and isinstance(item.get("name"), str)}
    for name in names:
        status = _normal_status(instances.get(name))
        statuses[name] = status
        if status in EXPLICITLY_UNHEALTHY_STATUSES:
            failed.append(name)
            log_event(log, "ALAS_HEALTH_UNHEALTHY", level=logging.WARNING, config=name, status=status)

    return {"ok": not failed, "skipped": "", "checked": len(names), "failed": failed, "statuses": statuses}


def health_check_interval_seconds() -> float:
    return env_float(
        "ALAS_HEALTH_CHECK_INTERVAL_SECONDS",
        float(DEFAULTS["ALAS_HEALTH_CHECK_INTERVAL_SECONDS"]),
        minimum=ALAS_HEALTH_CHECK_MIN_INTERVAL_SECONDS,
        maximum=ALAS_HEALTH_CHECK_MAX_INTERVAL_SECONDS,
    )


def health_check_startup_delay_seconds() -> float:
    return env_float(
        "ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS",
        float(DEFAULTS["ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS"]),
        minimum=0.0,
        maximum=ALAS_HEALTH_CHECK_MAX_STARTUP_DELAY_SECONDS,
    )


async def health_check_loop(state: Any) -> None:
    """Run a daily pass until the application lifecycle cancels this task."""

    if not env_bool("ALAS_HEALTH_CHECK_ENABLED", bool(DEFAULTS["ALAS_HEALTH_CHECK_ENABLED"])):
        log_event(log, "ALAS_HEALTH_DISABLED", level=logging.INFO)
        return
    delay = health_check_startup_delay_seconds()
    interval = health_check_interval_seconds()
    loop = asyncio.get_running_loop()
    due = None
    while True:
        try:
            # A daily sleep would miss activation until tomorrow. Poll only
            # the switch while dormant, and discard the stale report.
            if not await asyncio.to_thread(alas.runtime_enabled):
                due = None
                state.alas_health_last_result = {}
                await asyncio.sleep(60.0)
                continue
            if due is None:
                due = loop.time() + delay
            remaining = due - loop.time()
            if remaining > 0:
                await asyncio.sleep(min(10.0, remaining))
                continue
            result = await asyncio.to_thread(check_once)
            state.alas_health_last_result = dict(result)
            log_event(
                log,
                "ALAS_HEALTH_CHECK",
                level=logging.INFO if result.get("ok") else logging.WARNING,
                checked=int(result.get("checked") or 0),
                failed=len(result.get("failed") or []),
                skipped=str(result.get("skipped") or ""),
            )
        except asyncio.CancelledError:
            raise
        except Exception as exc:  # pragma: no cover - loop safety net
            log_event(log, "ALAS_HEALTH_LOOP_FAILED", level=logging.ERROR, error_type=type(exc).__name__)
            await asyncio.sleep(60.0)
            continue
        due = loop.time() + interval


__all__ = [
    "ALAS_HEALTH_CHECK_INTERVAL_SECONDS",
    "ALAS_HEALTH_CHECK_STARTUP_DELAY_SECONDS",
    "EXPLICITLY_UNHEALTHY_STATUSES",
    "check_once",
    "health_check_interval_seconds",
    "health_check_loop",
    "health_check_startup_delay_seconds",
]
