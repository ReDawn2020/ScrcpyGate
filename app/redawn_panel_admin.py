"""Explicit instance-management and deploy-field contracts for native panel admins."""

from __future__ import annotations

import json
import math

from . import redawn


# Use native field names, never a prefix like 'Ocr*' or the group label alone.
_SETTINGS = {
    "Webui": {"Language", "Theme", "DpiScaling"},
    "Misc": {"DiscordRichPresence"},
    "Ocr": {
        "UseOcrServer", "StartOcrServer", "OcrServerPort", "OcrClientAddress", "OcrCpuAffinity",
        "OcrBackend", "OcrDevice", "OcrWindowsMlVendorEp", "OcrModelVersionEnglish",
        "OcrModelVersionChinese", "OcrModelVersionJapanese", "OcrModelVersionTraditionalChinese",
    },
}
_SETTING_KEYS = frozenset().union(*_SETTINGS.values())
_CREDENTIALS = {
    "password", "passwd", "webuipassword", "secret", "token", "apikey", "accesstoken", "authorization",
    "cookie", "bearer", "sshserver", "sshuser", "sshexecutable", "enableremoteaccess", "privatekey",
    "pwd", "apitoken", "refreshtoken", "sessionid",
}
_PRIVATE = {"serial", "emulator", "emulatorinfo", "adbserial", "deviceaddress", "deviceid", "onepushconfig"}


def restricted(key: str, filtered: bool) -> bool:
    """Field privacy applies independently of which tasks a user may see."""
    for part in key.split("."):
        normalized = part.casefold().replace("_", "").replace("-", "")
        if normalized in _CREDENTIALS or filtered and normalized in _PRIVATE:
            return True
    return False


def strict_object(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("duplicate key")
    return obj


def safe_payload(value, secret: str = "", depth=0) -> bool:
    if depth > 64:
        return False
    if isinstance(value, dict):
        return all(not restricted(key, False) and not (secret and secret in key)
                   and safe_payload(item, secret, depth + 1) for key, item in value.items())
    if isinstance(value, list):
        return all(safe_payload(item, secret, depth + 1) for item in value)
    if isinstance(value, float):
        return math.isfinite(value)
    return not (secret and isinstance(value, str) and secret in value)


def safe_config(value, secret="") -> bool:
    """Import/export uses a bare task -> group -> fields tree, not a Config wrapper."""
    return (isinstance(value, dict) and all(
        isinstance(groups, dict) and all(isinstance(fields, dict) for fields in groups.values())
        for groups in value.values()
    ) and safe_payload(value, secret))


def _valid_create(params: dict) -> bool:
    if params.keys() - {"name", "source", "import_file", "emulator"} or not redawn.valid_name(params.get("name")):
        return False
    sources = [params[key] for key in ("source", "import_file") if params.get(key) is not None]
    if len(sources) > 1 or not all(map(redawn.valid_name, sources)):
        return False
    emulator = params.get("emulator")
    return (emulator is None or isinstance(emulator, dict)
            and emulator.keys() == {"serial", "package_name", "server_name"}
            and all(isinstance(value, str) and len(value) <= 256 for value in emulator.values()))


def allowed(method: str, params: dict) -> bool:
    if method in {"instances.importable", "settings.get"}:
        return not params
    if method == "instances.create":
        return _valid_create(params)
    if method == "instances.importConfig":
        if (params.keys() != {"name", "content"} or not redawn.valid_name(params["name"])
                or not isinstance(params["content"], str) or len(params["content"]) > 8 * 1024 * 1024):
            return False
        try:
            return safe_config(json.loads(params["content"], object_pairs_hook=strict_object))
        except (ValueError, RecursionError):
            return False
    if method in {"settings.patch", "settings.ocrPatch"}:
        values = params.get("values")
        keys = _SETTINGS["Ocr"] if method == "settings.ocrPatch" else _SETTING_KEYS
        # ReDawn validates individual options, ranges and cross-field constraints.
        return (params.keys() == {"values"} and isinstance(values, dict) and bool(values)
                and values.keys() <= keys and all(type(item) in (bool, int, str) for item in values.values()))
    if not redawn.valid_name(params.get("instance")):
        return False
    if method == "config.export":
        return params.keys() == {"instance"}
    if method == "instances.delete":
        revision = params.get("revision")
        return params.keys() == {"instance", "revision"} and isinstance(revision, str) and 1 <= len(revision) <= 128
    if method == "startup.set":
        flags = (params.get("enabled"), params.get("remember"))
        return (not params.keys() - {"instance", "enabled", "remember"} and any(item is not None for item in flags)
                and all(item is None or type(item) is bool for item in flags))
    return False


def settings_result(method: str, value: dict) -> dict:
    if method != "settings.get":
        keys = _SETTINGS["Ocr"] if method == "settings.ocrPatch" else _SETTING_KEYS
        return {"updated": [key for key in value["updated"] if key in keys]}
    groups = []
    for group in value["groups"]:
        key = group.get("key")
        if key not in _SETTINGS:
            continue
        fields = []
        for field in group.get("fields", []):
            if field.get("key") not in _SETTINGS[key] or isinstance(field.get("value"), (list, dict)):
                continue
            projected = {k: field[k] for k in ("key", "label", "type", "help", "value") if k in field
                         and not isinstance(field[k], (dict, list))}
            projected["options"] = [option for option in field.get("options", []) if isinstance(option, str)]
            fields.append(projected)
        if fields:
            label = group.get("label")
            groups.append({"key": key, "label": label if isinstance(label, str) else "", "fields": fields})
    ocr = value.get("ocr")
    status = None
    if isinstance(ocr, dict) and not isinstance(ocr.get("port"), (dict, list)):
        state = ocr.get("state")
        status = {"state": state if isinstance(state, str) else "", "port": ocr.get("port")}
    notice = value.get("notice")
    return {"groups": groups, "demo": value.get("demo") is True, "ocr": status,
            "notice": notice if isinstance(notice, str) else ""}
