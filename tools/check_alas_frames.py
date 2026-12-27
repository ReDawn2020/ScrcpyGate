"""Offline checks for the payload limits at the native panel boundary."""

import gzip
import io
import json
import unittest
import zlib
from unittest.mock import Mock, patch
from urllib.error import HTTPError

from app import alas_embed_transport as transport, alas_policy_budget as budget, redawn_panel
from app.alas_response import ResponseBodyTooLarge


class NativeFrameChecks(unittest.TestCase):
    def test_require_v1_rpc_object_and_bound_utf8_bytes(self):
        request = {"v": 1, "type": "request", "id": "1", "method": "search.content", "params": {"query": "任务"}}
        for invalid in (None, [request], dict(request, v=True), dict(request, type="event"),
                        dict(request, params=[]), dict(request, extra=True)):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                redawn_panel._parse_request(json.dumps(invalid))
        text = json.dumps(request, ensure_ascii=False)
        with patch.object(budget, "ALAS_WS_MESSAGE_MAX_BYTES", len(text.encode())):
            self.assertEqual(redawn_panel._parse_request(text), request)
            with self.assertRaises(budget.PayloadBudgetExceeded):
                redawn_panel._parse_request(text + " ")

    def test_request_budget_limits_depth_and_node_count(self):
        frame = json.dumps({"v": 1, "type": "request", "id": "2", "method": "config.get",
                            "params": {"instance": "alpha"}})
        for limit, value in (("ALAS_POLICY_MAX_DEPTH", 1), ("ALAS_POLICY_MAX_NODES", 6)):
            with patch.object(budget, limit, value), self.assertRaises(budget.PayloadBudgetExceeded):
                redawn_panel._parse_request(frame)

    def test_only_one_normalized_target(self):
        for raw, expected in (("[::1]", "http://[::1]:22267"), ("192.168.1.1", "http://192.168.1.1:22267"),
                              ("https://panel.test/", "https://panel.test:443"),
                              ("http://panel.test:8100", "http://panel.test:8100")):
            self.assertEqual(transport.runtime_url_candidates(raw), [expected])
        for invalid in ("https://user@panel.test", "http://localhost:0", "localhost/path", "localhost?key=x",
                        "localhost#fragment", "ws://panel.test", "http://local host"):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                transport.runtime_url_candidates(invalid)

    def test_compression_limit_includes_all_members(self):
        raw = b"abcdef"
        with patch.object(transport, "ALAS_UPSTREAM_DECOMPRESSED_MAX_BYTES", len(raw)):
            for encoding, body in (("deflate", zlib.compress(raw)), ("gzip", gzip.compress(raw)),
                                   ("gzip", gzip.compress(raw[:3]) + gzip.compress(raw[3:]))):
                self.assertEqual(transport._decode_content_encoding(body, encoding), raw)
            for encoding, body in (("deflate", zlib.compress(raw + b"1")),
                                   ("gzip", gzip.compress(raw) + gzip.compress(b"1"))):
                with self.assertRaises(transport.UpstreamDecompressedTooLarge):
                    transport._decode_content_encoding(body, encoding)
            with self.assertRaises(ValueError):
                transport._decode_content_encoding(gzip.compress(raw)[:-4], "gzip")

    def test_oversized_error_response_is_bounded_and_closed(self):
        opener, body = Mock(), io.BytesIO(b"12345")
        opener.open.side_effect = HTTPError("http://localhost/", 500, "error", {}, body)
        with patch.object(transport, "ALAS_UPSTREAM_RESPONSE_MAX_BYTES", 4), self.assertRaises(ResponseBodyTooLarge):
            transport._read_upstream_response(opener, Mock(), 1.0)
        self.assertTrue(body.closed)
