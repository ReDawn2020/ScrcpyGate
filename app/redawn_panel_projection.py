"""Project native snapshots by protocol position, not by matching arbitrary JSON keys."""

from __future__ import annotations

import re

from .logging_config import ANSI_ESCAPE_RE, CONTROL_RE, sanitize_log_multiline_text
from .redawn_visibility import TaskRules


_PRIVATE = {
    "password", "passwd", "webuipassword", "secret", "token", "apikey", "accesstoken", "authorization",
    "cookie", "bearer", "sshserver", "sshuser", "sshexecutable", "enableremoteaccess", "privatekey",
    "pwd", "apitoken", "refreshtoken", "sessionid", "serial", "emulator", "emulatorinfo", "adbserial",
    "deviceaddress", "deviceid", "onepushconfig",
}


def restricted(key: str) -> bool:
    return any(part.casefold().replace("_", "").replace("-", "") in _PRIVATE for part in key.split("."))


_REFERENCES = {("Scheduler", "Command"), ("TaskBalancer", "TaskCall"), ("PublicEmotion", "Tasks")}
_DEVICE = re.compile(
    r"(?i)(?:\b(?:\d{1,3}\.){3}\d{1,3}\b|\[[0-9a-f]*:[:0-9a-f]+\]|\blocalhost)(?::\d{1,5})?|\bemulator-\d+\b"
)
_LOG_DEVICE = re.compile(r"(?i)\badb\b|serial|emulator|模拟器|序列号|\b[a-z][a-z0-9.-]{0,252}:\d{2,5}\b")
# Match Gate's logSensitive policy on ordinary log entries, not on config values.
_LOG_SENSITIVE = re.compile(
    r"(?i)https?://|wss?://|[a-z0-9_.-]\?|(?:\d{1,3}\.){3}\d{1,3}:|\[[0-9a-f:]+\]:|"
    r"passw|\bpwd\b|token|secret|authorization|cookie|\bbearer\b|bearer |basic |csrf|"
    r"api[_ -]?key|onepush|private[_ -]?key|session[_ -]?id|密码|口令|令牌|"
    r"(?:endpoint|address|device_id|pwd|sid)[\"']?\s*[:=]"
)
_LOG_TASK = re.compile(
    r"(?i)(?:\btask(?:\s+to\s+call)?\b|任务(?:调用)?)[\s:=：`'\"(\[]*([a-z][a-z0-9_]*)"
    r"|\b([a-z][a-z0-9_]*)\.[a-z][a-z0-9_]*\.[a-z][a-z0-9_]*\b"
)


def allowed_reference(group: str, field: str, value, rules: TaskRules) -> bool:
    if (group, field) == ("PublicEmotion", "Tasks"):
        return value is None or isinstance(value, str) and all(
            rules.visible(task.strip()) for task in value.split(",") if task.strip()
        )
    return (group, field) not in _REFERENCES or rules.visible(value)


def _sanitize(value, depth=0):
    """Only credentials and device privacy apply to arbitrary paths or nested storage."""
    if depth > 64:
        raise ValueError("excessive nesting")
    if isinstance(value, dict):
        return {key: _sanitize(item, depth + 1) for key, item in value.items() if not restricted(key)}
    if isinstance(value, list):
        return [_sanitize(item, depth + 1) for item in value]
    if isinstance(value, str) and ("." in value or ":" in value or "-" in value):
        return _DEVICE.sub("[device]", value)
    return value


def _fields(tasks: dict, rules: TaskRules, *, schema=False) -> dict:
    # Only the first component names a task. A group/field named like a hidden
    # task is legitimate under a visible task (especially FleetEquipment).
    result = {task: groups for task, groups in tasks.items() if rules.visible(task)}
    for groups in result.values():
        for group, key in _REFERENCES:
            fields = groups.get(group, {})
            if key not in fields:
                continue
            item = fields[key]
            if not schema:
                if not allowed_reference(group, key, item, rules):
                    fields[key] = None
                continue
            for attr, value in item.items():
                if attr == "value" and not allowed_reference(group, key, value, rules):
                    item[attr] = None
                elif attr == "option" or attr.startswith("option_"):
                    item[attr] = [option for option in value if rules.visible(option)]
    return result


def _schema(value: dict, rules: TaskRules) -> dict:
    menu = {}
    for key, group in value.get("menu", {}).items():
        tasks = [task for task in group["tasks"] if rules.visible(task)]
        if tasks:
            menu[key] = dict(group, tasks=tasks)
    args = _fields(value.get("args", {}), rules, schema=True)
    groups = {group for item in args.values() for group in item}
    translations = value.get("translations", {})
    labels = {key: item for key, item in translations.items() if key in groups or key == "Gui"}
    labels["Menu"] = {key: item for key, item in translations.get("Menu", {}).items() if key in menu}
    labels["Task"] = {key: item for key, item in translations.get("Task", {}).items() if rules.visible(key)}
    for group, field in _REFERENCES:
        if field in labels.get(group, {}):
            # PublicEmotion.Tasks help enumerates task IDs in free text.
            labels[group][field] = {key: text for key, text in labels[group][field].items()
                                    if key == "name" or key == "help" and group != "PublicEmotion" or rules.visible(key)}
    return {"menu": menu, "args": args, "translations": labels}


def _config(value: dict, rules: TaskRules) -> dict:
    result = {key: value[key] for key in ("instance", "revision") if key in value}
    result["values"] = _fields(value.get("values", {}), rules)
    options = {}
    for path, choices in value.get("options", {}).items():
        parts = path.split(".")
        if len(parts) == 3 and rules.visible(parts[0]):
            if tuple(parts[1:]) in _REFERENCES:
                choices = [option for option in choices if rules.visible(option)]
            options[path] = choices
    result["options"] = options
    return result


def _search(value: dict, rules: TaskRules) -> dict:
    hits = {"tasks": [], "groups": [], "options": []}
    for kind, output in hits.items():
        for row in value.get(kind, []):
            task, key = row.get("task"), row.get("key")
            if not isinstance(key, str) or restricted(key):
                continue
            if not rules.visible(task):
                continue
            if kind == "tasks" and key != task:
                continue
            if kind == "options":
                parts = key.split(".")
                if len(parts) != 3 or parts[0] != task:
                    continue
                if tuple(parts[1:]) in _REFERENCES:
                    row["values"] = ""  # Flattened IDs and translations cannot be separated reliably.
                    if parts[1] == "PublicEmotion":
                        row["help"] = ""
            output.append(row)
    return hits


def _statistics(value: dict, rules: TaskRules) -> None:
    for data in (value, value.get("filters", {})):
        if "tasks" in data:
            data["tasks"] = [task for task in data["tasks"] if rules.visible(task)]
    for key in ("entries", "records", "flows"):
        if key in value:
            value[key] = [row for row in value[key] if rules.visible(row.get("task"))]
    for series in value.get("series", []):
        if "points" in series:
            series["points"] = [row for row in series["points"] if rules.visible(row.get("source"))]


def snapshot(method: str, value: dict, rules: TaskRules) -> dict:
    # Sanitization creates private copies before any method-specific mutation.
    value = _sanitize(value)
    if method == "search.content":
        return _search(value, rules)
    if method == "schema.get":
        return _schema(value, rules)
    if method in {"config.get", "config.patch", "fleetTraining.reset"}:
        return _config(value, rules)
    for key in ("currentTask", "task"):
        if key in value and not rules.visible(value[key]):
            value[key] = None
    if method in {"statistics.report", "statistics.resourceFlows"}:
        _statistics(value, rules)
    if method in {"overview.get", "scheduler.start", "scheduler.stop", "tasks.run", "statistics.scan"}:
        value["tasks"] = [item for item in value.get("tasks", []) if rules.visible(item.get("name"))]
        if not rules.visible("StorageStatistics") and "resources" in value:
            value["resources"] = [row for row in value["resources"] if not row.get("category")]
    return value


def log_entries(entries: list, rules: TaskRules, secret: str) -> list:
    result = []
    hidden = {key.casefold() for key in rules.hidden_keys}
    for entry in entries:
        if not isinstance(entry, dict) or not isinstance(entry.get("text"), str):
            continue
        text = entry["text"]
        # Normalize escape markup before checking task and credential tokens.
        text = "[redacted]" if len(text) > 32768 else CONTROL_RE.sub(" ", ANSI_ESCAPE_RE.sub("", text))
        if (_LOG_SENSITIVE.search(text) or secret and secret in text or _LOG_DEVICE.search(text) or _DEVICE.search(text)
                or any(word.casefold() in hidden or restricted(word) for word in re.findall(r"[A-Za-z][A-Za-z0-9_]*", text))
                or any(not rules.visible(task or path) for task, path in _LOG_TASK.findall(text))
                or "task" in entry and not rules.visible(entry["task"])):
            text = "[redacted]"
        else:
            text = sanitize_log_multiline_text(text)
        index, level = entry.get("id"), entry.get("level")
        result.append({"id": index if type(index) is int else 0, "text": text,
                       "level": level if level in ("debug", "info", "warning", "error", "critical") else "info"})
    return result
