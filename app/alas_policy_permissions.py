"""Entry selectors and the authenticated scope of a native panel request."""

from __future__ import annotations

from dataclasses import dataclass


CONFIG_QUERY_KEYS = ("config", "name", "config_name")
# A URL containing any of these selectors is not a context-free asset request.
SCRCPYGATE_CONTEXT_QUERY_KEYS = frozenset({"device_id", "sg_ctx", "scrcpygate_context"})


@dataclass(frozen=True)
class ProxyDecision:
    allowed: bool
    status_code: int = 200
    config_name: str = ""
    filtered: bool = False
    reason: str = ""
    can_run: bool = True
    can_edit: bool = True
    device_context: str = ""
    gateway_context: str = ""


def config_query_values(query) -> list[str]:
    """Keep duplicate and empty selectors so they cannot become implicit access."""
    return [value.strip() for key, value in query.multi_items() if key.lower() in CONFIG_QUERY_KEYS]


def valid_context_selectors(query, gateway_record=None) -> bool:
    """A context-free URL must not override a tab's device or gateway cookie."""
    for key in query:
        if key.lower() not in SCRCPYGATE_CONTEXT_QUERY_KEYS:
            continue
        if len(query.getlist(key)) != 1 or not query[key].strip():
            return False
        if key == "device_id":
            continue
        if key != "sg_ctx" or not gateway_record or query[key] != gateway_record.context_id:
            return False
    return True
