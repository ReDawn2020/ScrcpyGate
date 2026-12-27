"""Private, administrator-only HTTP media bridge for the native ReDawn panel."""

from __future__ import annotations

import asyncio
import re
from tempfile import SpooledTemporaryFile
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import Request as UpstreamRequest

from fastapi import HTTPException, Request, Response
from fastapi.responses import StreamingResponse

from . import redawn, security
from .alas_embed_transport import build_upstream_url
from .alas_network import build_outbound_opener
from .http_body import REQUEST_BODY_IDLE_TIMEOUT_SECONDS

ROOT = "api/v1/backgrounds"
MAX_UPLOAD_BYTES = 200 * 1024 * 1024
_MEDIA_TYPES = {"image/jpeg", "image/png", "image/webp", "image/gif", "image/avif", "video/mp4", "video/webm"}
_PRIVATE = {"Cache-Control": "private, no-store", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer"}


def is_item(path: str) -> bool:
    return bool(re.fullmatch(ROOT + r"/[a-f0-9]{32}", path))


def _validate(request: Request, path: str, is_gateway: bool):
    upload = request.method == "POST" and path == ROOT
    if request.headers.get("upgrade") or not (upload or request.method in {"GET", "HEAD"} and is_item(path)):
        raise HTTPException(403)
    allowed = {"name", "mime"} if upload else {"token"}
    if is_gateway:
        allowed.add("sg_ctx")
    query = request.query_params
    if any(key not in allowed or len(query.getlist(key)) != 1 for key in query):
        raise HTTPException(400)
    if upload:
        origins = request.headers.getlist("origin")
        if len(origins) != 1 or not origins[0] or origins[0].lower() != security.connection_origin(request):
            raise HTTPException(403)
        if not is_gateway:
            security.verify_csrf(request)
        auth = request.headers.getlist("authorization")
        token = auth[0][7:] if len(auth) == 1 and auth[0].startswith("Bearer ") else ""
    else:
        token = query.get("token", "")
    if not re.fullmatch(r"[A-Za-z0-9_-]{1,128}", token):
        raise HTTPException(401)
    # Even for <img>/<video>, never put the credential into an upstream URL.
    headers = {"Authorization": "Bearer " + token, "Accept-Encoding": "identity"}
    params = {}
    if upload:
        mime = query.get("mime", request.headers.get("content-type", "")).partition(";")[0].strip().lower()
        if mime not in _MEDIA_TYPES:
            raise HTTPException(400)
        params = {"name": query.get("name", ""), "mime": mime}
        headers["Content-Type"] = mime
    else:
        for key in ("Range", "If-Range"):
            if key in request.headers:
                headers[key] = request.headers[key]
    return params, headers


async def _spool(request: Request, file) -> int:
    lengths = request.headers.getlist("content-length")
    if lengths and (len(lengths) != 1 or not re.fullmatch(r"[0-9]{1,10}", lengths[0])
                    or int(lengths[0]) > MAX_UPLOAD_BYTES):
        raise HTTPException(413)
    size = 0
    chunks = request.stream()
    while True:
        try:
            chunk = await asyncio.wait_for(anext(chunks), REQUEST_BODY_IDLE_TIMEOUT_SECONDS)
        except StopAsyncIteration:
            break
        except TimeoutError:
            raise HTTPException(408) from None
        size += len(chunk)
        if size > MAX_UPLOAD_BYTES:
            raise HTTPException(413)
        if chunk:
            await asyncio.to_thread(file.write, chunk)
    await asyncio.to_thread(file.seek, 0)
    return size


def _open(base_url, path, method, params, headers, body):
    target = build_upstream_url(redawn._base(base_url), path, params)
    opener, _ = build_outbound_opener(target)
    if method == "POST":
        url = urlsplit(target)
        headers["Origin"] = f"{url.scheme}://{url.netloc}"
    upstream = UpstreamRequest(target, method=method, headers=headers, data=body)
    try:
        return opener.open(upstream, timeout=60)
    except HTTPError as exc:
        return exc


class _MediaStream(StreamingResponse):
    """Close the pinned connection even if the browser cancels a seek."""

    def __init__(self, upstream, headers):
        self.upstream = upstream
        super().__init__(iter(lambda: upstream.read(128 * 1024), b""), status_code=upstream.getcode(), headers=headers)

    async def __call__(self, scope, receive, send):
        try:
            await super().__call__(scope, receive, send)
        finally:
            self.upstream.close()


def _response(upstream, method: str) -> Response:
    status = upstream.getcode()
    headers = dict(_PRIVATE)
    try:
        if status not in {200, 206, 400, 401, 403, 404, 409, 413, 416, 422}:
            raise HTTPException(502)
        if upstream.headers.get("Content-Encoding", "identity").lower() != "identity":
            raise HTTPException(502)
        mime = upstream.headers.get("Content-Type", "").partition(";")[0].strip().lower()
        if method == "POST" or status >= 400:
            if status == 416 and upstream.headers.get("Content-Range"):
                headers["Content-Range"] = upstream.headers["Content-Range"]
            if status >= 400 and (mime != "application/json" or method == "HEAD"):
                return Response(status_code=status, headers=headers)
            if mime != "application/json" or status == 206:
                raise HTTPException(502)
            data = upstream.read(65537)
            if len(data) > 65536:
                raise HTTPException(502)
            return Response(data, status_code=status, headers=headers, media_type=mime)
        if mime not in _MEDIA_TYPES:
            raise HTTPException(502)
        length = int(upstream.headers.get("Content-Length", "-1"))
        if not 0 <= length <= MAX_UPLOAD_BYTES:
            raise HTTPException(502)
        headers.update({"Content-Type": mime, "Content-Length": str(length)})
        for key in ("Content-Range", "Accept-Ranges", "ETag", "Last-Modified", "Content-Disposition"):
            if key in upstream.headers:
                headers[key] = upstream.headers[key]
        if method == "HEAD":
            return Response(status_code=status, headers=headers)
        response = _MediaStream(upstream, headers)
        upstream = None  # The streaming response now owns the connection.
        return response
    finally:
        if upstream is not None:
            upstream.close()


async def proxy_http(request: Request, base_url: str, path: str, *, is_gateway: bool) -> Response:
    params, headers = _validate(request, path, is_gateway)
    try:
        if request.method == "POST":
            # Validate all bytes before forwarding, without keeping a 200 MiB copy in RAM.
            with SpooledTemporaryFile(max_size=1024 * 1024) as file:
                headers["Content-Length"] = str(await _spool(request, file))
                upstream = await asyncio.to_thread(_open, base_url, path, request.method, params, headers, file)
        else:
            upstream = await asyncio.to_thread(_open, base_url, path, request.method, params, headers, None)
        return await asyncio.to_thread(_response, upstream, request.method)
    except HTTPException:
        raise
    except Exception:
        raise HTTPException(502) from None
