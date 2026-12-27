"""URL construction and bounded HTTP reads for the native ReDawnUI bridges."""

from __future__ import annotations

import ipaddress
import zlib
from contextlib import suppress
from urllib.error import HTTPError
from urllib.parse import quote, urlencode, urlparse, urlunparse
from urllib.request import Request

from .alas_policy_budget import bounded_env_int
from .alas_response import read_bounded_response
from .config_defaults import DEFAULTS


ALAS_DEFAULT_PORT = 22267
ALAS_WS_AUTHORIZATION_RECHECK_SECONDS = 15.0
ALAS_UPSTREAM_RESPONSE_MAX_BYTES = bounded_env_int(
    "ALAS_UPSTREAM_RESPONSE_MAX_BYTES",
    DEFAULTS["ALAS_UPSTREAM_RESPONSE_MAX_BYTES"],
    64 * 1024,
    DEFAULTS["ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES"],
)
# Compressed bytes do not bound the size of a decoded document.
ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES = bounded_env_int(
    "ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES",
    DEFAULTS["ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES"],
    1024 * 1024,
    1024 * 1024 * 1024,
)


def _is_ip_address(hostname: str) -> bool:
    try:
        ipaddress.ip_address(hostname)
    except ValueError:
        return False
    return True


def runtime_url_candidates(raw_url: str) -> list[str]:
    """Normalize one native endpoint; never probe alternative ports or schemes."""
    value = str(raw_url or "").strip()
    if not value or any(c in value for c in "?#\\%\x00"):
        raise ValueError("invalid ALAS runtime URL")
    parsed = urlparse(value if "://" in value else f"http://{value}")
    if parsed.scheme not in ("http", "https"):
        raise ValueError("invalid ALAS runtime URL scheme")
    if not parsed.hostname or any(c.isspace() for c in value):
        raise ValueError("invalid ALAS runtime URL host")
    if parsed.username is not None or parsed.password is not None:
        raise ValueError("ALAS runtime URL must not include credentials")
    if parsed.path not in ("", "/") or parsed.params or parsed.query or parsed.fragment:
        raise ValueError("ALAS runtime URL must not include path, params, query or fragment")
    try:
        port = parsed.port
    except ValueError as exc:
        raise ValueError("invalid ALAS runtime URL port") from exc
    if port == 0:
        raise ValueError("invalid ALAS runtime URL port")
    if port is None:
        if _is_ip_address(parsed.hostname) or "." not in parsed.hostname:
            port = ALAS_DEFAULT_PORT
        else:
            port = 443 if parsed.scheme == "https" else 80
    host = f"[{parsed.hostname}]" if ":" in parsed.hostname else parsed.hostname
    return [f"{parsed.scheme}://{host}:{port}"]


def build_upstream_url(base_url: str, path: str, query_items) -> str:
    """Build a target from an authorized path and explicit upstream parameters."""
    parsed_base = urlparse(str(base_url or "").rstrip("/") + "/")
    if parsed_base.scheme not in ("http", "https") or not parsed_base.netloc:
        raise ValueError("invalid ALAS upstream URL")
    raw_path = str(path or "").replace("\\", "/")
    parsed_path = urlparse(raw_path)
    if parsed_path.scheme or parsed_path.netloc or "\x00" in raw_path:
        raise ValueError("invalid ALAS proxy path")
    safe_parts = []
    for part in raw_path.split("/"):
        if part in ("", "."):
            continue
        if part == "..":
            raise ValueError("invalid ALAS proxy path")
        safe_parts.append(quote(part, safe="!$&'()*+,;=:@"))
    base_path = parsed_base.path.rstrip("/")
    upstream_path = "/".join(part for part in (base_path.lstrip("/"), "/".join(safe_parts)) if part)
    query = urlencode(query_items, doseq=True) if query_items else ""
    return urlunparse((parsed_base.scheme, parsed_base.netloc, "/" + upstream_path, "", query, ""))


def websocket_target_url(base_url: str, path: str, query_items) -> str:
    target = build_upstream_url(base_url, path, query_items)
    if target.startswith("https://"):
        return "wss://" + target[len("https://"):]
    if target.startswith("http://"):
        return "ws://" + target[len("http://"):]
    raise ValueError("invalid ALAS websocket URL")


async def _close_websocket_safely(websocket, code: int = 1000) -> None:
    """Both peers may already be closed by a concurrent session revocation."""
    with suppress(Exception):
        await websocket.close(code=code)


def _read_upstream_response(opener, request: Request, timeout: float):
    """Bound both successful and error responses and release the connection."""
    try:
        with opener.open(request, timeout=timeout) as response:
            body = read_bounded_response(response, ALAS_UPSTREAM_RESPONSE_MAX_BYTES)
            return body, response.getcode(), response.headers
    except HTTPError as exc:
        try:
            return read_bounded_response(exc, ALAS_UPSTREAM_RESPONSE_MAX_BYTES), exc.code, exc.headers
        finally:
            with suppress(Exception):
                exc.close()


class UpstreamDecompressedTooLarge(Exception):
    """Decompressed upstream body exceeds the configured output limit."""


def _pump_decompressor(decompressor: zlib.decompressobj, data: bytes, budget: int) -> bytes:
    chunks: list[bytes] = []
    size = 0
    while True:
        out = decompressor.decompress(data, budget - size + 1)
        size += len(out)
        if size > budget:
            raise UpstreamDecompressedTooLarge
        chunks.append(out)
        data = decompressor.unconsumed_tail
        if not data:
            break
    if not decompressor.eof:
        raise ValueError("incomplete upstream compressed stream")
    tail = decompressor.flush()
    if size + len(tail) > budget:
        raise UpstreamDecompressedTooLarge
    chunks.append(tail)
    return b"".join(chunks)


def _bounded_gzip_decompress(raw: bytes) -> bytes:
    chunks: list[bytes] = []
    size = 0
    data = raw
    while data:
        decompressor = zlib.decompressobj(31)
        out = _pump_decompressor(decompressor, data, ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES - size)
        size += len(out)
        chunks.append(out)
        # gzip 允许多成员串联，成员间以 NUL 填充对齐。
        data = decompressor.unused_data.lstrip(b"\x00")
    return b"".join(chunks)


def _bounded_deflate_decompress(raw: bytes) -> bytes:
    try:
        return _pump_decompressor(zlib.decompressobj(15), raw, ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES)
    except zlib.error:
        return _pump_decompressor(zlib.decompressobj(-zlib.MAX_WBITS), raw, ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES)


def _decode_content_encoding(raw: bytes, content_encoding: str) -> bytes:
    """Decode the upstream document or asset before serving it to the browser."""
    decoded = raw
    encodings = [
        item.strip().lower()
        for item in str(content_encoding or "").split(",")
        if item.strip()
    ]
    for encoding in reversed(encodings):
        if encoding in {"identity", "none"}:
            continue
        if encoding in {"gzip", "x-gzip"}:
            decoded = _bounded_gzip_decompress(decoded)
            continue
        if encoding == "deflate":
            decoded = _bounded_deflate_decompress(decoded)
            continue
        raise ValueError(f"unsupported upstream content encoding: {encoding}")
    return decoded
