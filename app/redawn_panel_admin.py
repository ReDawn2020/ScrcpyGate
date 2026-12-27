"""Native administrator RPC: Gate owns login, ReDawn owns parameter validation."""

from __future__ import annotations


_LOGIN_FIELDS = {"password", "webuipassword", "gatepassword", "passwd", "pwd"}


def allowed(method: str, policy: dict) -> bool:
    return not method.startswith("auth.") and (
        method == "events.subscribe" or any(method in methods for methods in policy.values())
    )


def _login_field(key) -> bool:
    return isinstance(key, str) and key.casefold().replace("_", "").replace("-", "") in _LOGIN_FIELDS


def _protect(value, secret: str):
    # Preserve native ordering, structured options, remote settings and media
    # credentials. Only the bridge's own login is private to the server.
    if isinstance(value, dict):
        descriptor = _login_field(value.get("key"))
        return {key: "[redacted]" if _login_field(key) or descriptor and key == "value" else _protect(item, secret)
                for key, item in value.items() if not (secret and (key == secret or len(secret) >= 8 and secret in key))}
    if isinstance(value, list):
        return [_protect(item, secret) for item in value]
    if secret and isinstance(value, str):
        return value.replace(secret, "[redacted]")
    return value


def result(method: str, value, secret: str):
    # The random, socket-bound media token is not the upstream login. Even a
    # short login string may coincidentally occur inside the media token.
    if method == "background.access":
        if (not isinstance(value, dict) or value.keys() != {"token"} or not isinstance(value["token"], str)
                or not value["token"] or value["token"] == secret):
            raise ValueError("invalid media credential")
        return value
    protected = _protect(value, secret)
    if method == "config.export" and protected != value:
        raise ValueError("cannot redact a backup")
    return protected
