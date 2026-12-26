"""Offline checks for the native single-instance panel. No devices or services."""

import asyncio
import json
import unittest
from dataclasses import replace
from unittest.mock import AsyncMock, patch

from starlette.datastructures import QueryParams

from app import redawn_panel as panel
from app.alas_embed_policy import ProxyDecision


USER = ProxyDecision(True, config_name="alpha", filtered=True, can_run=False, can_edit=True)
ADMIN = replace(USER, filtered=False, can_run=True)


class PanelChecks(unittest.TestCase):
    def test_assets_do_not_include_documents_or_other_api_routes(self):
        for name in ("assets/index-3y_0.js", "assets/index.css", "ship-cards/en/name.webp", "level-exp.svg",
                     "setup-illustrations/emulator.json", "JetBrainsMonoNL-Regular.woff2",
                     "api/v1/statistics/icons/assets/redawn_stats/storage_templates/icon.png"):
            self.assertTrue(panel.is_asset(name), name)
        for name in ("", "index.html", "api/v1/ws", "healthz", "assets/../x.js", "assets/%2e/x.js",
                     "api/v1/background/a.png", "api/v1/statistics/icons/assets/unlisted/a.png", "assets/a.html"):
            self.assertFalse(panel.is_asset(name), name)

    def test_html_preserves_relative_modules_and_escapes_selectors(self):
        raw = b'<!DOCTYPE html>\r\n<!-- <head> -->\n<html><head class="ui"><script src="./assets/a.js"></script></head></html>'
        name = "</script>\u2028&"
        result = panel.inject_html(raw, replace(USER, config_name=name)).decode()
        tag = '<script data-scrcpygate-native-config>window.__REDawnGate='
        self.assertIn('<head class="ui">' + tag, result)
        self.assertNotIn(name, result)
        self.assertEqual(json.loads(result.split(tag)[1].split(";\n")[0])["config"], name)
        self.assertTrue(result.endswith('</script><script src="./assets/a.js"></script></head></html>'))

    def test_no_document_or_socket_fallback_to_asset_binding(self):
        user = {"role": "user"}
        row = {"config_name": "alpha", "device_id": "device"}
        self.assertTrue(panel.panel_decision(user, row, None, None, QueryParams(), asset=True).allowed)
        self.assertFalse(panel.panel_decision(user, row, None, None, QueryParams()).allowed)
        self.assertFalse(panel.panel_decision({"role": "admin"}, row, None, None,
                                              QueryParams("config=alpha&config=beta")).allowed)

    def test_authorization_and_patch_preconditions(self):
        params = {"instance": "alpha"}
        good = {"path": "Main.Scheduler.Enable", "value": True, "expected": False}
        self.assertTrue(panel.allowed("config.patch", dict(params, changes=[good]), USER))
        for change in ({"path": good["path"], "value": True}, dict(good, path="Main.Scheduler.NextRun"),
                       dict(good, path="Alas.Emulator.Serial"), dict(good, path="Benchmark.X.Y"),
                       dict(good, path="Main.X.Y.Z"), dict(good, value=[])):
            self.assertFalse(panel.allowed("config.patch", dict(params, changes=[change]), USER))
        for role in (USER, ADMIN):
            for method in ("settings.patch", "instances.create", "startup.set", "auth.login", "update.apply"):
                self.assertFalse(panel.allowed(method, params, role))
            self.assertFalse(panel.allowed("config.get", {"instance": "beta"}, role))
            self.assertTrue(panel.allowed("events.subscribe", {"instance": None, "topics": ["instances"]}, role))
            self.assertFalse(panel.allowed("events.subscribe", {"instance": None, "topics": ["logs"]}, role))
        runner = replace(USER, can_run=True)
        self.assertFalse(panel.allowed("tasks.run", dict(params, task="GameManager"), runner))
        self.assertTrue(panel.allowed("tasks.run", dict(params, task="GameManager"), ADMIN))
        with self.assertRaises(ValueError):
            panel._parse_request('{"v":1,"type":"request","id":"1","method":"config.get",'
                                 '"params":{"instance":"alpha","instance":"beta"}}')

    def test_menu_is_not_a_task_and_hidden_results_do_not_reappear(self):
        raw = {"menu": {"Alas": {"tasks": ["Alas", "General", "Restart"]}},
               "args": {"Alas": {}, "General": {}}, "translations": {"Menu": {"Alas": {}}, "Task": {"Alas": {}}}}
        schema = panel.project_result("schema.get", raw, USER)
        self.assertEqual(schema["menu"]["Alas"]["tasks"], ["General", "Restart"])
        self.assertIn("Alas", schema["translations"]["Menu"])
        self.assertNotIn("Alas", schema["translations"]["Task"])
        self.assertNotIn("Alas", schema["args"])
        config = {"instance": "alpha", "values": {"Alas": {}, "Main": {}}, "options": {"Alas.Emulator.Serial": []}}
        self.assertNotIn("Alas", json.dumps(panel.project_result("config.patch", config, USER)))
        self.assertEqual(panel.project_result("config.patch", config, ADMIN), config)

    def test_event_scope_and_safe_errors(self):
        rows = [{"name": "alpha", "serial": "xxx", "currentTask": "Hook"}, {"name": "beta"}]
        event = {"v": 1, "type": "event", "seq": 2, "topic": "instances", "data": rows}
        self.assertEqual(panel._reply(event, {}, USER)["data"], [{"name": "alpha", "currentTask": None}])
        self.assertEqual(panel._reply(event, {}, ADMIN)["data"], rows[:1])
        self.assertIsNone(panel._reply(dict(event, topic="logs", data={"instance": "beta"}), {}, ADMIN))
        logs = {"instance": "alpha", "entries": [{"text": "device 127.0.0.1:5555"}, {"text": "private fixture"}]}
        safe = panel._reply(dict(event, topic="logs", data=logs), {}, USER, "private fixture")
        self.assertNotIn("127.0.0.1", json.dumps(safe))
        self.assertNotIn("private fixture", json.dumps(safe))
        frame = {"v": 1, "type": "response", "id": "1", "ok": False,
                 "error": {"code": "CONFLICT", "message": "sensitive input", "details": "sensitive detail"}}
        self.assertIsNone(panel._reply(frame, {}, USER))
        error = panel._reply(frame, {"1": "config.patch"}, USER)
        self.assertEqual(error["error"]["code"], "CONFLICT")
        self.assertNotIn("sensitive", json.dumps(error))


class SocketChecks(unittest.IsolatedAsyncioTestCase):
    async def test_permission_downgrade_then_binding_revocation(self):
        browser, upstream = AsyncMock(), AsyncMock()
        upstream.recv.side_effect = asyncio.Event().wait
        frame = {"v": 1, "type": "request", "method": "scheduler.start", "params": {"instance": "alpha"}}
        browser.receive.side_effect = [{"type": "websocket.receive", "text": json.dumps(dict(frame, id=str(i)))}
                                       for i in (1, 2)]
        binding = {"config_name": "alpha", "device_id": "device", "can_run": True}
        refresh = AsyncMock(side_effect=[binding, dict(binding, can_run=False), None])
        with patch.object(panel.redawn, "open_panel", return_value=upstream), patch.object(panel, "_current_scope", return_value=True):
            await asyncio.wait_for(panel.proxy_websocket(
                browser, {"base_url": "unused", "token": ""}, replace(USER, can_run=True), {}, "device",
                session_check=AsyncMock(return_value=True), refresh_binding=refresh, audit=AsyncMock(),
            ), 3)
        upstream.send.assert_not_awaited()
        self.assertEqual(browser.send_json.await_args_list[0].args[0]["data"], {"authRequired": False})
        self.assertEqual(browser.send_json.await_args_list[1].args[0]["error"]["code"], "FORBIDDEN")
        browser.close.assert_awaited_once_with(code=4403)
        upstream.close.assert_awaited_once()


if __name__ == "__main__":
    unittest.main()
