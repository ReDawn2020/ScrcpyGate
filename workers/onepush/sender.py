"""Bounded, DNS-pinned HTTP transport for one Go-queued notification."""
from __future__ import annotations

import http.client
import ipaddress
import json
import os
import socket
from urllib.error import HTTPError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPHandler, HTTPRedirectHandler, HTTPSHandler, ProxyHandler, Request, build_opener


class _NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _pinned_opener(address: str):
    # Retain the URL hostname for Host, SNI and certificate verification. Only
    # the socket connects to the already validated IP; never resolve it again.
    def connect(endpoint, timeout, source_address=None):
        return socket.create_connection((address, endpoint[1]), timeout, source_address)

    def connection(cls):
        def create(host, **kwargs):
            client = cls(host, **kwargs)
            client._create_connection = connect
            return client
        return create

    class PinnedHTTP(HTTPHandler):
        def http_open(self, req):
            return self.do_open(connection(http.client.HTTPConnection), req)

    class PinnedHTTPS(HTTPSHandler):
        def https_open(self, req):
            return self.do_open(connection(http.client.HTTPSConnection), req, context=self._context)

    return build_opener(ProxyHandler({}), _NoRedirect(), PinnedHTTP(), PinnedHTTPS())


def _resolved_target(url: str) -> str:
    """Resolve once and validate all addresses before sending."""
    parsed = urlsplit(url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname or parsed.username or parsed.password or parsed.fragment:
        raise ValueError("invalid_notification_url")
    try:
        port = parsed.port
        if port is not None and not 1 <= port <= 65535:
            raise ValueError("invalid_notification_url")
        addresses = socket.getaddrinfo(parsed.hostname, port or (443 if parsed.scheme == "https" else 80), type=socket.SOCK_STREAM)
        private_allowed = {host.strip().lower() for host in os.environ.get("NOTIFICATION_ALLOWED_HOSTS", "").split(",") if host.strip()}
        if not addresses or not all(
            parsed.scheme == "https" if ipaddress.ip_address(entry[4][0]).is_global
            else parsed.hostname.lower() in private_allowed
            for entry in addresses
        ):
            raise ValueError("notification_target_unavailable")
        return addresses[0][4][0]
    except OSError as exc:
        raise ValueError("notification_target_unavailable") from exc


def send(config: dict, variables: dict[str, str]) -> None:
    """Perform a single delivery using a template already rendered by the caller."""
    if config["provider"] not in {"custom", "gocqhttp"}:
        raise ValueError("unsupported_provider")
    import requests
    from onepush import get_notifier

    url = config["url"].rstrip("/") if config["provider"] == "gocqhttp" else config["url"]
    notifier = get_notifier(config["provider"])

    def bounded_request(method, target, _proxies=None, **kwargs):
        """Enforce the chosen endpoint, time limit and response size."""
        if target != (url + "/send_msg" if config["provider"] == "gocqhttp" else url):
            raise ValueError("notification_target_changed")
        address = _resolved_target(target)
        headers = dict(config.get("headers") or {})
        body = None
        if "params" in kwargs:
            query = urlencode({key: value for key, value in kwargs["params"].items() if value is not None})
            target += ("&" if urlsplit(target).query else "?") + query
        elif "json" in kwargs:
            body = json.dumps(kwargs["json"], ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        else:
            raise ValueError("notification_request_unsupported")
        request = Request(target, data=body, headers=headers, method=method.upper())
        try:
            with _pinned_opener(address).open(request, timeout=5) as upstream:
                if upstream.length is not None and upstream.length > 65536:
                    raise ValueError("notification_response_too_large")
                content = upstream.read(65537)
                if len(content) > 65536:
                    raise ValueError("notification_response_too_large")
                status_code = upstream.status
                response_headers = dict(upstream.headers)
        except HTTPError as exc:
            exc.close()
            raise ValueError("notification_http_error") from None
        response = requests.Response()
        response.status_code = status_code
        response.url = target
        response.headers.update(response_headers)
        response._content = content
        return response

    notifier.request = bounded_request
    if config["provider"] == "gocqhttp":
        response = notifier.notify(
            endpoint=url, token=config.get("token"), user_id=int(variables["qq"]),
            message_type="private", title=variables["title"], content=variables["message"],
        )
    else:
        response = notifier.notify(
            url=url, method=config.get("method", "POST"), datatype="json",
            data=config["template"],
        )
    if response is None:
        raise RuntimeError("notification_no_response")
    if config["provider"] == "gocqhttp":
        try:
            result = response.json()
        except ValueError as exc:
            raise RuntimeError("notification_invalid_response") from exc
        if not isinstance(result, dict) or result.get("retcode") not in (0, "0") or result.get("status") == "failed":
            raise RuntimeError("notification_rejected")
