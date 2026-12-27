"""ReDawnUI shell, authorized documents and assets, gallery and RPC socket."""

from __future__ import annotations

import asyncio
import uuid
from urllib.parse import urlencode

from fastapi import APIRouter, HTTPException, Request, WebSocket
from fastapi.responses import HTMLResponse, RedirectResponse

from .. import alas, alas_gateway, i18n, redawn_media, redawn_panel, security, storage
from ..account_access import account_connections
from ..alas_embed_content import embed_shell_html
from ..alas_policy_permissions import (
    CONFIG_QUERY_KEYS,
    SCRCPYGATE_CONTEXT_QUERY_KEYS,
    ProxyDecision,
    config_query_values,
    valid_context_selectors,
)
from ..http_helpers import (
    alas_embed_denial_detail,
    alas_embed_denied_html_response,
    alas_embed_denied_message,
    alas_embed_reason_code,
    alas_embed_route_class,
    redirect_to_login,
    register_current_user_websocket,
    requested_alas_config,
)
from ..services.audit_service import audit_request, audit_websocket_event
from ..services.alas_service import (
    alas_binding_for_user,
    alas_device_for_user,
    log_alas_embed_denied,
    log_alas_websocket_close,
)
from ..services.gateway_service import (
    _gateway_context,
    _gateway_iframe_src,
    _gateway_request_context,
    _gateway_websocket_context,
    gateway_websocket_session_valid,
)

router = APIRouter()


def _panel_binding(user: dict, device_id, requested):
    # An administrator can enter the native setup wizard before a first instance
    # exists. Never create an assignment or grant this fallback to task controls.
    admin = user.get("role") == "admin"
    if admin and not requested:
        return {"config_name": "", "device_id": device_id, "can_run": True, "can_edit": True}
    return alas_binding_for_user(user, allow_admin_global=admin, config_name=requested, device_id=device_id)


@router.get("/alas/embed")
@router.get("/alas/embed/", response_class=HTMLResponse)
async def alas_embed_page(request: Request):
    """Open a frame or hand the same authorized target to a standalone tab."""
    redirect = redirect_to_login(request)
    if redirect:
        return redirect
    user = security.require_active_user(request)
    selectors = config_query_values(request.query_params)
    if len(selectors) > 1 or selectors == [""] or not valid_context_selectors(request.query_params):
        raise HTTPException(status_code=400, detail=i18n.translate("server.error.invalid_alas_config"))
    requested = selectors[0] if selectors else None
    device_id = await asyncio.to_thread(alas_device_for_user, user, request.query_params.get("device_id"))
    binding = await asyncio.to_thread(_panel_binding, user, device_id, requested)
    if user.get("role") != "admin" and binding and device_id is None and binding.get("device_id"):
        bound_device_id = str(binding.get("device_id") or "").strip()
        if await asyncio.to_thread(storage.user_can, user["username"], bound_device_id, "view"):
            device_id = bound_device_id
        else:
            binding = None
    if user.get("role") != "admin" and not binding:
        audit_request(
            request,
            user,
            "alas_embed_denied",
            outcome="denied",
            reason="missing_binding",
            severity="warning",
            target_type="alas_shell",
            target_id="user",
            detail=alas_embed_denial_detail(request, "missing_binding", "/alas/embed/"),
        )
        raise HTTPException(status_code=403, detail=alas_embed_denied_message("missing_binding"))
    if not binding:
        raise HTTPException(
            status_code=400 if requested else 403,
            detail=i18n.translate("server.error.invalid_alas_config"),
        )
    config_name = alas.sanitize_config_name(binding["config_name"]) if binding.get("config_name") else ""
    proxy_params = {"config": config_name} if config_name else {}
    if device_id:
        proxy_params["device_id"] = storage.public_device_id(device_id)
    fallback_src = "/alas/embed/proxy/" + ("?" + urlencode(proxy_params) if proxy_params else "")
    iframe_src = _gateway_iframe_src(
        request,
        user,
        config_name=config_name,
        device_id=device_id,
        fallback=fallback_src,
    )
    audit_request(request, user, "alas_embed_open", target_type="alas_config", target_id=config_name)
    if request.query_params.get("standalone") == "1":
        return RedirectResponse(iframe_src, status_code=303, headers={
            "Cache-Control": "no-store", "Referrer-Policy": "no-referrer",
        })
    if user.get("role") == "admin":
        title = i18n.translate("alas.shell.admin_title")
        message = i18n.translate("alas.shell.admin_message")
    else:
        title = i18n.translate("alas.shell.user_title", config=config_name)
        message = i18n.translate("alas.shell.bound_message", config=config_name)
    # Clicking the shell's button must issue a new single-use gateway ticket.
    standalone = "/alas/embed/?" + urlencode({**proxy_params, "standalone": "1"})
    return HTMLResponse(embed_shell_html(title, iframe_src, message, standalone))


def _denied_proxy_response(request: Request, user: dict, binding: dict | None, decision: ProxyDecision, path: str):
    """Audit one denied proxy request and return or raise its response."""
    reason_code = alas_embed_reason_code(decision.reason)
    denied_message = alas_embed_denied_message(decision.reason)
    log_alas_embed_denied(user, binding, "http", path or "/", reason_code)
    audit_request(
        request,
        user,
        "alas_embed_denied",
        outcome="denied",
        reason=reason_code,
        severity="warning",
        target_type="alas_proxy_route",
        target_id=alas_embed_route_class(path),
        detail=alas_embed_denial_detail(request, reason_code, path or "/"),
    )
    denied_html = alas_embed_denied_html_response(request, binding, decision.status_code, denied_message)
    if denied_html is not None:
        return denied_html
    raise HTTPException(status_code=decision.status_code, detail=denied_message)


def _require_alas_proxy_enabled(request: Request, user: dict, binding: dict | None, path: str, settings: dict) -> None:
    """Only serve resources from a verified, enabled WebUI endpoint."""
    if not settings.get("enabled"):
        reason, status, message = "disabled", 400, "server.status.alas_control_disabled"
    elif not settings.get("base_url") or not settings.get("token_set"):
        reason, status, message = "unconfigured", 502, "server.status.alas_runtime_not_configured"
    else:
        return
    log_alas_embed_denied(user, binding, "http", path or "/", reason)
    audit_request(
        request,
        user,
        "alas_embed_denied",
        outcome="denied" if reason == "disabled" else "failure",
        reason=reason,
        severity="warning" if reason == "disabled" else "error",
        target_type="alas_proxy_route",
        target_id=alas_embed_route_class(path),
        detail=alas_embed_denial_detail(request, reason, path or "/"),
    )
    raise HTTPException(status_code=status, detail=i18n.translate(message))


def _asset_gateway_context(request: Request, *, admin_only: bool = False):
    """Module imports and media elements don't inherit the document query."""
    prefix = alas_gateway.ALAS_COOKIE + "_"
    for key, value in request.cookies.items():
        if key.startswith(prefix):
            context_id = key[len(prefix):]
            if alas_gateway.cookie_name(context_id) == key:
                context = _gateway_context(context_id, value)
                if context and (not admin_only or context[0].get("role") == "admin"):
                    return context
    return None


def _asset_binding(user: dict) -> dict | None:
    # The default binding may have lost its view grant while a different
    # device is open. Only public static assets can use another active grant.
    for row in storage.list_user_alas_bindings(username=user["username"]):
        if row.get("device_id") and storage.user_can(user["username"], row["device_id"], "view"):
            return row
    return None


def _proxy_selection(user, query, gateway_record, *, asset=False, context_free=False):
    """Resolve the same device/config grants for the document and its socket."""
    device_id = alas_device_for_user(user, query.get("device_id"))
    requested = requested_alas_config(query)
    if gateway_record:
        if ((device_id and device_id != gateway_record.device_id)
                or (requested and requested != gateway_record.config_name)):
            return None, None, ProxyDecision(False, 403, reason="config mismatch")
        device_id = gateway_record.device_id or None
        requested = gateway_record.config_name
    binding = _panel_binding(user, device_id, requested)
    if context_free and not gateway_record and not binding:
        binding = _asset_binding(user)
    decision = redawn_panel.panel_decision(user, binding, device_id, gateway_record, query, asset=asset)
    return device_id, binding, decision


@router.api_route("/alas/embed/proxy/{path:path}", methods=["GET", "HEAD"])
async def alas_embed_proxy(request: Request, path: str):
    """Authorize documents, static assets and the private gallery separately."""
    is_gateway = security.is_alas_origin_request(request)
    if alas_gateway.enabled() and not is_gateway:
        # The workbench shell issues a gateway ticket. As with the WebSocket
        # route, never serve upstream content on the primary origin in this mode.
        raise HTTPException(status_code=404, detail="Not Found")
    settings = await asyncio.to_thread(alas.public_settings)
    media = path == redawn_media.ROOT or path.startswith(redawn_media.ROOT + "/")
    asset = request.method in {"GET", "HEAD"} and not request.headers.get("upgrade") and redawn_panel.is_asset(path)
    context_free = asset and not any(
        key.lower() in CONFIG_QUERY_KEYS or key.lower() in SCRCPYGATE_CONTEXT_QUERY_KEYS
        for key in request.query_params
    )
    gateway_context = await asyncio.to_thread(_gateway_request_context, request) if is_gateway else None
    if is_gateway and not gateway_context and context_free:
        gateway_context = await asyncio.to_thread(_asset_gateway_context, request)
    if (is_gateway and media and request.method in {"GET", "HEAD"}
            and redawn_media.is_item(path) and "sg_ctx" not in request.query_params):
        gateway_context = await asyncio.to_thread(_asset_gateway_context, request, admin_only=True)
    if is_gateway and not gateway_context:
        raise HTTPException(status_code=401, detail=i18n.translate("server.security.login_required"))
    if gateway_context:
        user, gateway_record = gateway_context
    else:
        user = security.require_active_user(request)
        gateway_record = None
    if media:
        # Backgrounds are installation-wide. `name` is a filename, not a config selector.
        if user.get("role") != "admin":
            return _denied_proxy_response(request, user, None, ProxyDecision(False, 403, reason="missing binding"), path)
        _require_alas_proxy_enabled(request, user, None, path, settings)
        return await redawn_media.proxy_http(request, settings["base_url"], path, is_gateway=is_gateway)
    _, binding, decision = await asyncio.to_thread(
        _proxy_selection, user, request.query_params, gateway_record, asset=asset, context_free=context_free,
    )
    if not decision.allowed:
        return _denied_proxy_response(request, user, binding, decision, path)
    _require_alas_proxy_enabled(request, user, binding, path, settings)
    return await redawn_panel.proxy_http(request, settings["base_url"], path, decision, username=user["username"])


@router.api_route("/alas/embed/proxy", methods=["GET", "HEAD"])
async def alas_embed_root(request: Request):
    return await alas_embed_proxy(request, "")


@router.post("/alas/embed/proxy/api/v1/backgrounds")
async def alas_embed_upload(request: Request):
    # The only HTTP write endpoint. The media bridge checks Origin, CSRF,
    # media authorization, MIME type and the upload budget before forwarding.
    return await alas_embed_proxy(request, redawn_media.ROOT)


@router.websocket("/alas/embed/proxy/api/v1/ws")
async def alas_embed_websocket(websocket: WebSocket):
    """Bind an authenticated socket to one authorized ReDawnUI session."""
    connection_id = uuid.uuid4().hex[:12]
    handshake = security.websocket_access_decision(websocket)
    if not handshake.allowed:
        log_alas_websocket_close(connection_id, None, handshake.reason or "access_denied", 4403)
        await audit_websocket_event(
            websocket,
            None,
            "websocket_access",
            outcome="denied",
            reason=handshake.reason or "access_denied",
            target_id="/alas/embed/proxy/api/v1/ws",
        )
        await websocket.close(code=4403)
        return
    is_gateway = security.is_alas_origin_request(websocket)
    gateway_context = None
    if is_gateway:
        if security.normalize_origin(websocket.headers.get("origin", "")) == alas_gateway.configured_origin():
            gateway_context = await asyncio.to_thread(_gateway_websocket_context, websocket)
        if not gateway_context:
            log_alas_websocket_close(connection_id, None, "authentication_required", 1008)
            await websocket.close(code=1008)
            return
    elif alas_gateway.enabled():
        log_alas_websocket_close(connection_id, None, "main_origin_disabled", 4403)
        await websocket.close(code=4403)
        return
    user = gateway_context[0] if gateway_context else await security.websocket_user(websocket)
    gateway_record = gateway_context[1] if gateway_context else None
    if not user or not storage.user_is_active(user):
        log_alas_websocket_close(connection_id, None, "authentication_required", 1008)
        await audit_websocket_event(
            websocket,
            None,
            "websocket_access",
            outcome="denied",
            reason="authentication_required",
            target_id="/alas/embed/proxy/api/v1/ws",
        )
        await websocket.close(code=1008)
        return

    async def proxy_audit(action: str, **fields):
        metadata = dict(fields.pop("metadata", {}) or {})
        metadata["connection_id"] = connection_id
        await audit_websocket_event(
            websocket,
            user,
            action,
            target_type="alas_proxy_route",
            target_id="api",
            metadata=metadata,
            **fields,
        )

    try:
        device_id, _, decision = await asyncio.to_thread(_proxy_selection, user, websocket.query_params, gateway_record)
    except HTTPException:
        log_alas_websocket_close(connection_id, user, "device_permission_denied", 1008)
        await proxy_audit("alas_embed_ws_denied", outcome="denied", reason="device_permission_denied")
        await websocket.close(code=1008)
        return
    if not decision.allowed:
        reason_code = alas_embed_reason_code(decision.reason)
        log_alas_websocket_close(connection_id, user, reason_code, 1008, permission="restricted")
        await proxy_audit("alas_embed_ws_denied", outcome="denied", reason=reason_code, metadata={"permission": "restricted"})
        await websocket.close(code=1008)
        return
    settings = await asyncio.to_thread(alas._settings, True)
    if not settings.get("enabled"):
        log_alas_websocket_close(connection_id, user, "disabled", 1011, phase="configuration")
        await proxy_audit("alas_embed_ws_denied", outcome="failure", reason="disabled", severity="error")
        await websocket.close(code=1011)
        return
    if not settings.get("token_set") or settings.get("token_error") or not (settings.get("base_url") or "").strip():
        log_alas_websocket_close(connection_id, user, "unconfigured", 1011, phase="configuration")
        await proxy_audit("alas_embed_ws_denied", outcome="failure", reason="unconfigured", severity="error")
        await websocket.close(code=1011)
        return

    async def refresh_binding():
        if not decision.filtered:
            return None
        # alas_binding_for_user verifies the bound device's current view grant.
        return await asyncio.to_thread(
            alas_binding_for_user, user, config_name=decision.config_name, device_id=device_id,
        )

    username = user.get("username", "")
    session_id = gateway_record.session_id if gateway_record else security.websocket_session_id(websocket)

    async def session_check() -> bool:
        if gateway_record:
            return await asyncio.to_thread(gateway_websocket_session_valid, websocket, gateway_record)
        return await asyncio.to_thread(security.websocket_session_valid, websocket, username, session_id)

    if not await register_current_user_websocket(
        websocket,
        user,
        session_id=session_id,
        device_id=device_id,
        verifier=session_check,
    ):
        return
    try:
        await redawn_panel.proxy_websocket(
            websocket, settings, decision, user, device_id,
            session_check=session_check, refresh_binding=refresh_binding, audit=proxy_audit,
        )
    finally:
        await account_connections.unregister(username, websocket, session_id)
