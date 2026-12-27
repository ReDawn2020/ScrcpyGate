"""Deployment preflight shared by ASGI startup and the read-only CLI."""
import ipaddress
import os
from pathlib import Path
import sqlite3
import sys
from urllib.parse import urlsplit

from .booleans import parse_bool_strict
from .config_defaults import DEFAULTS
from . import runtime_settings as rt

BOOLEAN_KEYS = {k for k, v in DEFAULTS.items() if type(v) is bool} | {
    "SESSION_COOKIE_SECURE", "LOGIN_RATE_LIMIT_ENABLED", "LOGIN_CAPTCHA_ENABLED",
    "SCRCPYGATE_ADMIN_PASSWORD_FILE", "SCRCPYGATE_COMPOSE_DEFAULTS", "GEO_ENFORCE_DISABLED",
}


def _bridge_gateway(routes):
    for line in routes.splitlines():
        fields = line.split()
        if (len(fields) < 4 or fields[1] != '00000000' or len(fields[2]) != 8 or fields[3] != '0003'
                or (len(fields) > 7 and fields[7] != '00000000')):
            continue
        try:
            address = ipaddress.IPv4Address(bytes.fromhex(fields[2])[::-1])
        except ValueError:
            continue
        if any(address in ipaddress.ip_network(net) for net in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')):
            return str(address)
    return ''


def _compose_overrides():
    # Security, IP bans and diagnostics all consume the process environment.
    for name in ('TRUST_PROXY', 'TRUSTED_PROXY_IPS'):
        tagged = os.getenv('SCRCPYGATE_COMPOSE_' + name, '')
        if tagged.startswith('set:'):
            value = tagged[4:].strip()
            if value:
                os.environ[name] = value
            else:
                os.environ.pop(name, None)


def _compose_proxy(url):
    if (not url or os.getenv('SCRCPYGATE_BRIDGE_BIND') != '127.0.0.1'
            or os.getenv('TRUSTED_PROXY_IPS', '').strip()
            or not parse_bool_strict(os.getenv('TRUST_PROXY') or 'true')):
        return
    host = urlsplit(url).hostname.rstrip('.')
    if not host or host == 'localhost':
        return
    try:
        address = ipaddress.ip_address(host)
    except ValueError:
        pass  # DNS name
    else:
        if not address.is_global:
            return
    try:
        gateway = _bridge_gateway(Path('/proc/net/route').read_text(encoding='ascii'))
    except (OSError, UnicodeError):
        return
    if gateway:
        os.environ['TRUSTED_PROXY_IPS'] = gateway
        if not os.getenv('TRUST_PROXY'):
            os.environ['TRUST_PROXY'] = 'true'


def _environment():
    rt.rtc_udp_port()
    compose = parse_bool_strict(os.getenv("SCRCPYGATE_COMPOSE_DEFAULTS") or "false")
    if compose:
        _compose_overrides()
    for key in sorted(BOOLEAN_KEYS | (rt.FIELDS.keys() & DEFAULTS.keys())):
        raw = rt.environment_value(key)
        if not raw:
            continue
        try:
            if key in BOOLEAN_KEYS:
                parse_bool_strict(raw)
                continue
            rule = rt.FIELDS[key][3]
            if isinstance(rule, int):
                rt.validate({key: raw})
            elif isinstance(rule, list):
                if raw.lower() not in {v.lower() for v in rule}:
                    raise ValueError
            else:
                value = type(DEFAULTS[key])(raw)
                if not rule[0] <= value <= rule[1]:
                    raise ValueError
        except (ValueError, OverflowError):
            raise ValueError(f"Invalid environment setting: {key}") from None
    url = os.getenv("PUBLIC_BASE_URL", "").strip()
    if url:
        try:
            parsed = urlsplit(url)
            if (parsed.scheme not in ("http", "https") or not parsed.hostname or parsed.username is not None
                    or parsed.port == 0 or parsed.query or parsed.fragment or any(c.isspace() for c in url)):
                raise ValueError
        except ValueError:
            raise ValueError("Invalid PUBLIC_BASE_URL") from None
    if compose:
        _compose_proxy(url)
    if parse_bool_strict(os.getenv("TRUST_PROXY") or "false"):
        for net in os.getenv("TRUSTED_PROXY_IPS", DEFAULTS["TRUSTED_PROXY_IPS"]).split(","):
            try:
                if not ipaddress.ip_network(net.strip(), strict=False).prefixlen:
                    raise ValueError
            except ValueError:
                raise ValueError("Invalid or unrestricted TRUSTED_PROXY_IPS") from None


def prepare():
    from . import alas_gateway, security
    from .config import secret_value

    _environment()
    if os.getenv(alas_gateway.ALAS_ORIGIN_ENV, "").strip():
        gateway = alas_gateway.configured_origin()
        if not gateway:
            raise ValueError("Invalid ALAS_EMBED_ORIGIN")
        if gateway == security.normalize_origin(os.getenv("PUBLIC_BASE_URL")):
            raise ValueError("ALAS_EMBED_ORIGIN must differ from PUBLIC_BASE_URL")
    # Startup resolves the initial administrator secret only after migration,
    # inside storage's empty-user transaction. Existing sites may unmount it.
    secret_value("GEO_LICENSE_KEY")
    guard = {field: os.environ[key] for field, (_, key, *_) in security.LOGIN_GUARD_FIELDS.items()
             if os.getenv(key, "").strip()}
    security.normalize_login_guard_config(guard, base=security.login_guard_defaults())
    rt.load_defaults()
    if rt._fallback("VIDEO_QUEUE_SOFT_LIMIT") >= rt._fallback("VIDEO_QUEUE_MAXSIZE"):
        raise ValueError("VIDEO_QUEUE_SOFT_LIMIT must be below VIDEO_QUEUE_MAXSIZE")
    if rt._fallback("SCRCPY_STREAM_START_RESPONSE_TIMEOUT") > rt.health_timeout():
        raise ValueError("SCRCPY_STREAM_START_RESPONSE_TIMEOUT exceeds stream health timeout")


def diagnostics():
    from .security import public_base_url, secure_cookie_enabled, trusted_proxy_nets
    url = public_base_url()
    proxy = parse_bool_strict(os.getenv("TRUST_PROXY") or "false")
    secure = secure_cookie_enabled()
    rows = [
        ["PUBLIC_BASE_URL", url.scheme.upper() if url else "—"],
        ["SESSION_COOKIE_SECURE", "ON" if secure else "OFF"],
        ["TRUST_PROXY", "ON" if proxy else "OFF"],
        ["TRUSTED_PROXY_IPS", str(len(trusted_proxy_nets())) if proxy else "—"],
    ]
    if url and url.scheme == "https" and os.getenv("SESSION_COOKIE_SECURE", "").strip().lower() in {"false", "no", "0", "off"}:
        rows.append(["⚠ HTTPS", "SESSION_COOKIE_SECURE forced ON"])
    if url and url.scheme == "http" and url.hostname not in {"localhost", "127.0.0.1", "::1"}:
        rows.append(["⚠ HTTP", "Use HTTPS for remote sign-in"])
    if rt.shadowed:
        rows.append(["YAML → ENV", ", ".join(rt.shadowed)])
    return rows


def main():
    if sys.argv[1:] != ["check"]:
        print("Usage: python -m app.deployment check", file=sys.stderr)
        return 2
    try:
        prepare()
        from . import storage_core
        from .config import secret_value
        has_users = False
        if storage_core.DB_PATH.exists():
            with storage_core.readonly_db_connect() as conn:
                if conn.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='users'").fetchone():
                    has_users = bool(conn.execute("SELECT 1 FROM users LIMIT 1").fetchone())
                if conn.execute("SELECT 1 FROM sqlite_master WHERE name='settings'").fetchone():
                    row = conn.execute("SELECT value FROM settings WHERE key=?", (rt.KEY,)).fetchone()
                    if row:
                        rt.decode(row[0], strict=True)
        if not has_users:
            secret_value("INITIAL_ADMIN_PASSWORD")
        for name, value in diagnostics():
            print(name, value)
        print("Configuration OK")
        return 0
    except (ValueError, OSError, sqlite3.Error) as exc:
        print("Configuration error:", str(exc) if isinstance(exc, ValueError) else type(exc).__name__, file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
