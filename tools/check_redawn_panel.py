"""Offline role/visibility checks for the native panel. No devices or services."""

import asyncio
import json
import unittest
from dataclasses import replace
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from fastapi import HTTPException, Request
from starlette.datastructures import QueryParams

from app import redawn_panel as panel
from app.alas_policy_permissions import ProxyDecision
from app.redawn_visibility import TaskRules
from app.routers import alas_embed as routes


USER = ProxyDecision(True, config_name="alpha", filtered=True, can_run=False, can_edit=True)
ADMIN = replace(USER, filtered=False, can_run=True)
RUNNER = replace(USER, can_run=True)
RULES = TaskRules(frozenset({"General", "Alas", "Main2", "StorageStatistics", "FleetInfo", "DockScan"}),
                  frozenset({"Main", "FleetEquipment"}), "2:4")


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
        result = panel.inject_html(raw, replace(USER, config_name=name), RULES).decode()
        tag = '<script data-scrcpygate-native-config>window.__REDawnGate='
        self.assertIn('<head class="ui">' + tag, result)
        self.assertNotIn(name, result)
        scope = json.loads(result.split(tag)[1].split(";\n")[0])
        self.assertEqual(scope["config"], name)
        self.assertEqual(scope["visible_tasks"], sorted(RULES.visible_keys))
        admin_scope = panel.inject_html(raw, ADMIN).decode().split(tag)[1].split(";\n")[0]
        self.assertNotIn("visible_tasks", json.loads(admin_scope))
        self.assertTrue(result.endswith('</script><script src="./assets/a.js"></script></head></html>'))

    def test_no_document_or_socket_fallback_to_asset_binding(self):
        user = {"role": "user"}
        row = {"config_name": "alpha", "device_id": "device"}
        self.assertTrue(panel.panel_decision(user, row, None, None, QueryParams(), asset=True).allowed)
        self.assertFalse(panel.panel_decision(user, row, None, None, QueryParams()).allowed)
        for query in ("config=alpha&config=beta", "name=alpha&CONFIG=alpha", "config=", "sg_ctx=a&sg_ctx=b",
                      "device_id=a&device_id=b", "device_id=", "DEVICE_ID=a", "sg_ctx=a", "scrcpygate_context=a"):
            self.assertFalse(panel.panel_decision({"role": "admin"}, row, None, None, QueryParams(query)).allowed, query)

    def test_gateway_tab_cannot_switch_binding(self):
        user, row = {"role": "admin"}, {"config_name": "alpha"}
        record = SimpleNamespace(config_name="alpha", device_id="", context_id="tab")
        scope = panel.panel_decision(user, row, None, record, QueryParams("sg_ctx=tab&config=alpha"))
        self.assertTrue(scope.allowed)
        self.assertEqual(scope.gateway_context, "tab")
        self.assertFalse(panel.panel_decision(user, row, "other", record, QueryParams("sg_ctx=tab")).allowed)
        for query in ("sg_ctx=other", "SG_CTX=tab", "sg_ctx=tab&config=beta", "sg_ctx=tab&sg_ctx=tab"):
            self.assertFalse(panel.panel_decision(user, row, None, record, QueryParams(query)).allowed, query)

    def test_empty_catalog_requires_explicit_admin_entry(self):
        entry, admin = {"config_name": ""}, {"role": "admin"}
        scope = panel.panel_decision(admin, entry, None, None, QueryParams())
        self.assertTrue(scope.allowed)
        self.assertFalse(scope.filtered)
        self.assertEqual(scope.config_name, "")
        self.assertTrue(panel.allowed("instances.create", {"name": "first"}, scope))
        self.assertFalse(panel.panel_decision(admin, None, None, None, QueryParams()).allowed)
        self.assertFalse(panel.panel_decision({"role": "user"}, entry, None, None, QueryParams(), asset=True).allowed)
        self.assertFalse(panel.panel_decision(admin, entry, None, None, QueryParams("config=beta")).allowed)
        record = SimpleNamespace(config_name="alpha", device_id="", context_id="a")
        self.assertFalse(panel.panel_decision(admin, entry, None, record, QueryParams()).allowed)

    def test_authorization_and_patch_preconditions(self):
        params = {"instance": "alpha"}
        good = {"path": "Main.Scheduler.Enable", "value": True, "expected": False}
        self.assertTrue(panel.allowed("config.patch", dict(params, changes=[good]), USER))
        for change in ({"path": good["path"], "value": True}, dict(good, path="Main.Scheduler.NextRun"),
                       dict(good, path="Alas.Emulator.Serial"), dict(good, path="Benchmark.X.Y"),
                       dict(good, path="Main.X.Y.Z"), dict(good, value=[])):
            self.assertFalse(panel.allowed("config.patch", dict(params, changes=[change]), USER))
        for role in (USER, ADMIN):
            for method in ("auth.login", "auth.logout", "unknown.rpc"):
                self.assertFalse(panel.allowed(method, {}, role))
            self.assertEqual(panel.allowed("config.get", {"instance": "beta"}, role), role == ADMIN)
            self.assertEqual(panel.allowed("events.subscribe", {"instance": "beta", "topics": ["logs"]}, role),
                             role == ADMIN)
            self.assertTrue(panel.allowed("events.subscribe", {"instance": None, "topics": ["instances"]}, role))
        self.assertFalse(panel.allowed("config.get", {"instance": "../beta"}, USER))
        self.assertFalse(panel.allowed("events.subscribe", {"instance": None, "topics": ["logs"]}, USER))
        self.assertFalse(panel.allowed("tasks.run", dict(params, task="GameManager"), RUNNER))
        self.assertTrue(panel.allowed("tasks.run", dict(params, task="GameManager"), ADMIN))
        with self.assertRaises(ValueError):
            panel._parse_request('{"v":1,"type":"request","id":"1","method":"config.get",'
                                 '"params":{"instance":"alpha","instance":"beta"}}')

    def test_admin_instance_contracts_and_cache(self):
        raw = {"Alas": {"Emulator": {"Serial": "127.0.0.1:5555"}}, "Main": {"Scheduler": {"Enable": True}}}
        for method, params in (
            ("instances.create", {"name": "beta", "source": "alpha"}),
            ("instances.create", {"name": "beta", "import_file": "uploaded",
                                  "emulator": {"serial": "auto", "package_name": "auto", "server_name": "disabled"}}),
            ("instances.importable", {}), ("instances.importConfig", {"name": "beta", "content": json.dumps(raw)}),
            ("instances.delete", {"instance": "beta", "revision": "rev"}), ("config.export", {"instance": "beta"}),
            ("startup.set", {"instance": "beta", "enabled": False}),
            ("config.patch", {"instance": "beta", "revision": "rev", "changes": [
                {"path": "FleetInfo.FleetRotation.State", "value": {}}]}),
        ):
            self.assertTrue(panel.allowed(method, params, ADMIN), method)
            self.assertFalse(panel.allowed(method, params, RUNNER), method)
        self.assertEqual(panel.project_result("config.export", raw, ADMIN), raw)
        remark = {"Remark": {"Boss": {"Password": "example"}}}
        self.assertEqual(panel.project_result("config.export", remark, ADMIN), remark)
        for method in ("config.get", "config.patch", "instances.create", "fleetTraining.reset"):
            self.assertEqual(panel.project_result(method, {"values": remark}, ADMIN)["values"], remark)
            self.assertNotIn("example", str(panel.project_result(method, {"values": remark}, ADMIN, "example")))
        for payload in ({"Alas": {"X": {"WebuiPassword": "secret"}}}, {"Alas": {"X": {"Text": "runtime-secret"}}}):
            with self.assertRaises(ValueError):
                panel.project_result("config.export", payload, ADMIN, "runtime-secret")
        frame = {"v": 1, "type": "response", "ok": True, "id": "1"}
        for method, result in (("instances.create", {"instance": "beta", "values": raw}),
                               ("instances.importConfig", {"name": "beta"}), ("instances.delete", {"deleted": "beta"})):
            with patch.object(panel.redawn, "invalidate") as invalidate:
                self.assertEqual(panel._reply(dict(frame, result=result), {"1": method}, ADMIN)["result"], result)
                invalidate.assert_called_once_with()

    def test_native_admin_settings_and_events(self):
        remote = {"EnableRemoteAccess": True, "SSHServer": "example:10022", "SSHUser": "alice", "SSHExecutable": "ssh"}
        for method, params in (
            ("settings.patch", {"values": remote}), ("settings.remote", {"values": remote}),
            ("settings.ocrPatch", {"values": {"UseOcrServer": True}}), ("settings.ocrRestart", {}),
            ("update.status", {}), ("update.check", {}), ("update.apply", {"confirmationId": "x"}),
            ("app.restart", {}), ("background.gallery.remove", {"id": "abc"}),
        ):
            self.assertTrue(panel.allowed(method, params, ADMIN), method)
            self.assertFalse(panel.allowed(method, params, RUNNER), method)
        value = {"groups": [{"key": "Remote", "fields": [{"key": k, "value": v} for k, v in remote.items()]}],
                 "remote": {"address": "example"}, "sshServers": [{"value": "x", "label": "y"}],
                 "ocr": {"state": "ok", "error": None}}
        self.assertEqual(json.dumps(panel.project_result("settings.get", value, ADMIN)), json.dumps(value))
        value["groups"].append({"key": "Webui", "fields": [{"key": "WebuiPassword", "value": "private"}]})
        self.assertNotIn("private", json.dumps(panel.project_result("settings.get", value, ADMIN)))
        with self.assertRaises(ValueError):
            panel.project_result("settings.get", value, USER)
        for topic, data in (("preferences", {"revision": 42, "values": {"zoom": "1"}}),
                            ("language", {"language": "zh-CN"}), ("statistics", {"instance": "beta", "revision": "r"})):
            event = {"v": 1, "type": "event", "seq": 3, "topic": topic, "data": data}
            self.assertEqual(panel._reply(event, {}, ADMIN), event)
            self.assertIsNone(panel._reply(event, {}, USER))
        self.assertIsNone(panel._reply(dict(event, topic="session", data={"authRequired": True}), {}, ADMIN))
        error = {"v": 1, "type": "response", "ok": False, "id": "1", "error": {
            "code": "ALIGNMENT_REQUIRED", "message": "check pin42", "details": {"confirmationId": "abc"}}}
        result = panel._reply(error, {"1": "update.apply"}, ADMIN, "pin42")
        self.assertNotIn("pin42", json.dumps(result))
        self.assertEqual(result["error"]["details"], error["error"]["details"])
        self.assertEqual(result["error"]["code"], "ALIGNMENT_REQUIRED")
        with self.assertRaises(ValueError):
            panel.project_result("background.access", {"token": "runtime-secret"}, ADMIN, "runtime-secret")
        with self.assertRaises(ValueError):
            panel._parse_request('{"v":1,"type":"request","id":"1","method":"auth.login","method":"settings.get"}',
                                 admin=True)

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

    def test_dynamic_task_keys_references_and_private_fields(self):
        raw = {"menu": {"Main": {"tasks": ["Alas", "Main", "Main2", "Unknown"]}},
               "args": {"Alas": {"Emulator": {}, "Notification": {"OnePushConfig": {}, "Enable": {}}},
                        "Main": {}, "Unknown": {},
                        "General": {"FleetEquipment": {"Main": {}}, "TaskBalancer": {
                            "TaskCall": {"value": "Main", "option": ["Unknown", "Main", "Main2"]}}}},
               "translations": {"Task": {"Alas": {}, "Main": {}, "Unknown": {}}, "Menu": {"Main": {}},
                                "FleetEquipment": {"Main": {}}, "HiddenGroup": {"Enable": {}}}}
        schema = panel.project_result("schema.get", raw, USER, rules=RULES)
        self.assertEqual(schema["menu"], {"Main": {"tasks": ["Alas", "Main2"]}})
        self.assertEqual(set(schema["args"]), {"Alas", "General"})
        self.assertEqual(schema["args"]["Alas"], {"Notification": {"Enable": {}}})
        self.assertEqual(schema["args"]["General"]["TaskBalancer"]["TaskCall"], {"value": None, "option": ["Main2"]})
        self.assertEqual(schema["translations"]["Task"], {"Alas": {}})
        self.assertEqual(schema["translations"]["FleetEquipment"], {"Main": {}})
        self.assertNotIn("HiddenGroup", schema["translations"])
        config = {"instance": "alpha", "values": {"Alas": {"Emulator": {"Serial": "private"},
                  "Notification": {"OnePushConfig": "private", "Enable": True}}, "Main": {}, "Unknown": {},
                  "General": {"FleetEquipment": {"Main": "Main"}, "X": {"Endpoint": "127.0.0.1:5555"}}},
                  "options": {"Main.Scheduler.Enable": [], "Unknown.X.Y": [], "General.FleetEquipment.Main": ["Main"]}}
        for method in ("config.get", "config.patch", "fleetTraining.reset"):
            result = panel.project_result(method, config, USER, rules=RULES)
            self.assertEqual(set(result["values"]), {"Alas", "General"})
            self.assertEqual(result["options"], {"General.FleetEquipment.Main": ["Main"]})
            self.assertEqual(result["values"]["General"]["FleetEquipment"], {"Main": "Main"})
            self.assertNotIn("private", json.dumps(result))
            self.assertNotIn("5555", json.dumps(result))
        for task in ("Main", "Unknown", "alas", "Alas", "Main2"):
            self.assertEqual(panel.allowed("tasks.run", {"instance": "alpha", "task": task}, RUNNER, RULES),
                             task in {"Alas", "Main2"})
        for path, value in (("Main.X.Y", True), ("Unknown.X.Y", 1), ("Alas.Notification.OnePushConfig", "bad"),
                            ("Alas.Emulator.Serial", "bad"), ("Alas.X.Token", "bad"),
                            ("General.PublicEmotion.Tasks", "Main2, Main"), ("General.TaskBalancer.TaskCall", "Unknown"),
                            ("General.FleetEquipment.Main", "Main"), ("Alas.Notification.Enable", True)):
            params = {"instance": "alpha", "revision": "rev", "changes": [{"path": path, "value": value}]}
            self.assertEqual(panel.allowed("config.patch", params, USER, RULES),
                             path in {"General.FleetEquipment.Main", "Alas.Notification.Enable"}, path)

    def test_dynamic_search_overview_and_logs(self):
        hits = {"tasks": [{"task": task, "key": task} for task in ("Main", "Unknown", "Main2")],
                "groups": [{"task": "General", "key": "Main"}],
                "options": [{"task": "Alas", "key": key} for key in ("Alas.X.Token", "Alas.X.OnePushConfig",
                                                                   "Main.X.Y", "Alas.Main.Enable")]}
        result = panel.project_result("search.content", hits, USER, rules=RULES)
        self.assertEqual(result["tasks"], hits["tasks"][2:])
        self.assertEqual(result["groups"], hits["groups"])
        self.assertEqual(result["options"], hits["options"][3:])
        self.assertEqual(panel.project_result("search.content", hits, ADMIN), hits)
        tasks = [{"name": name} for name in ("Unknown", "Main", "Main2")]
        data = {"instance": "alpha", "tasks": tasks, "currentTask": "Main", "resources": [{"name": "Main"}]}
        event = {"v": 1, "type": "event", "seq": 2, "topic": "overview", "data": data}
        projected = panel._reply(event, {}, USER, rules=RULES)["data"]
        self.assertEqual(projected["tasks"], tasks[2:])
        self.assertIsNone(projected["currentTask"])
        self.assertEqual(projected["resources"], data["resources"])
        entries = [{"text": text} for text in ("[Main] failed", "Task: Unknown", "OnePushConfig: secret",
                                               "serial X", "Main2 ready")]
        logs = dict(event, topic="logs", data={"instance": "alpha", "entries": entries})
        safe = panel._reply(logs, {}, USER, rules=RULES)["data"]["entries"]
        self.assertEqual([row["text"] for row in safe], ["[redacted]"] * 4 + ["Main2 ready"])

    def test_log_snapshot_and_event_privacy(self):
        lines = ["Daily ready", "callback https://internal.example/private", "WSS://private/path",
                 "csrf private", "private/path?value"]
        data = {"instance": "alpha", "entries": [{"text": text} for text in lines]}
        event = {"v": 1, "type": "event", "seq": 2, "topic": "logs", "data": data}
        for role in (USER, ADMIN):
            expected = lines if role == ADMIN else [lines[0]] + ["[redacted]"] * 4
            for result in (panel.project_result("logs.get", data, role), panel._reply(event, {}, role)["data"]):
                self.assertEqual([entry["text"] for entry in result["entries"]], expected)

    def test_dynamic_statistics_and_feature_methods(self):
        tasks = ["Unknown", "Main", "Main2"]
        records = [{"task": task} for task in tasks]
        points = [{"source": task} for task in tasks]
        report = {"instance": "alpha", "filters": {"tasks": tasks}, "records": records,
                  "series": [{"points": points}]}
        result = panel.project_result("statistics.report", report, RUNNER, rules=RULES)
        self.assertEqual(result["filters"]["tasks"], ["Main2"])
        self.assertEqual(result["records"], records[2:])
        self.assertEqual(result["series"][0]["points"], points[2:])
        for task in tasks:
            params = {"instance": "alpha", "task": task}
            self.assertEqual(panel.allowed("statistics.resourceFlows", params, RUNNER, RULES), task == "Main2")
        no_stats = replace(RULES, visible_keys=frozenset({"FleetInfo"}))
        for method in ("statistics.report", "statistics.scan", "dock.report", "dock.configure"):
            self.assertTrue(panel.allowed(method, {"instance": "alpha"}, RUNNER, RULES))
            self.assertFalse(panel.allowed(method, {"instance": "alpha"}, RUNNER, no_stats))
        self.assertFalse(panel.allowed("events.subscribe", {"instance": "alpha", "topics": ["statistics"]},
                                       RUNNER, no_stats))
        event = {"v": 1, "type": "event", "seq": 2, "topic": "statistics", "data": {"instance": "alpha"}}
        self.assertIsNone(panel._reply(event, {}, USER, rules=no_stats))

    def test_event_scope_and_safe_errors(self):
        rows = [{"name": "alpha", "serial": "xxx", "currentTask": "Hook"}, {"name": "beta"}]
        event = {"v": 1, "type": "event", "seq": 2, "topic": "instances", "data": rows}
        self.assertEqual(panel._reply(event, {}, USER)["data"], [{"name": "alpha", "currentTask": None}])
        self.assertEqual(panel._reply(event, {}, ADMIN)["data"], rows)
        other = dict(event, topic="logs", data={"instance": "beta"})
        self.assertIsNone(panel._reply(other, {}, USER))
        self.assertEqual(panel._reply(other, {}, ADMIN)["data"]["instance"], "beta")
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


class GalleryChecks(unittest.IsolatedAsyncioTestCase):
    async def test_gallery_is_admin_only_and_upload_rechecks_origin_and_csrf(self):
        self.enterContext(patch.object(routes.alas_gateway, "enabled", return_value=False))
        self.enterContext(patch.object(routes.security, "is_alas_origin_request", return_value=False))
        user = self.enterContext(patch.object(routes.security, "require_active_user", return_value={"role": "user"}))
        self.enterContext(patch.object(routes, "audit_request"))
        self.enterContext(patch.object(routes.alas, "public_settings", return_value={
            "enabled": True, "token_set": True, "base_url": "http://localhost:22267",
        }))
        open_media = self.enterContext(patch.object(routes.redawn_media, "_open"))
        root = routes.redawn_media.ROOT

        def request(method, path, query, headers=()):
            return Request({"type": "http", "scheme": "http", "path": "/alas/embed/proxy/" + path,
                            "headers": [(b"host", b"localhost"), *headers], "method": method, "query_string": query})

        for method in ("GET", "HEAD"):
            path = root + "/" + "a" * 32
            with self.assertRaises(HTTPException) as denied:
                await routes.alas_embed_proxy(request(method, path, b"token=ticket"), path)
            self.assertEqual(denied.exception.status_code, 403)
        with self.assertRaises(HTTPException) as denied:
            await routes.alas_embed_upload(request("POST", root, b"name=photo.png"))
        self.assertEqual(denied.exception.status_code, 403)

        user.return_value = {"role": "admin"}
        with self.assertRaises(HTTPException) as denied:
            await routes.alas_embed_upload(request("POST", root, b"name=photo.png"))
        self.assertEqual(denied.exception.status_code, 403)
        with (patch.object(routes.security, "verify_csrf", side_effect=HTTPException(400)) as csrf,
              self.assertRaises(HTTPException) as denied):
            await routes.alas_embed_upload(request("POST", root, b"name=photo.png", [(b"origin", b"http://localhost")]))
        self.assertEqual(denied.exception.status_code, 400)
        csrf.assert_called_once()
        open_media.assert_not_called()


class SocketChecks(unittest.IsolatedAsyncioTestCase):
    async def test_login_failure_close_requires_current_access_and_sends_no_session(self):
        for state, current, code in (("token_missing", True, 4502), ("token_invalid", False, 4403),
                                     ("unreachable", True, 1011)):
            browser = AsyncMock()
            with (self.subTest(state=state),
                  patch.object(panel.redawn, "open_panel", side_effect=panel.redawn.RedawnError(state)),
                  patch.object(panel, "_current_scope", return_value=current)):
                await panel.proxy_websocket(
                    browser, {"base_url": "unused", "token": ""}, ADMIN, {"username": "tester"}, None,
                    session_check=AsyncMock(return_value=True), refresh_binding=AsyncMock(), audit=AsyncMock(),
                )
                self.assertEqual(browser.accept.await_count, int(code == 4502))
                browser.send_json.assert_not_awaited()
                browser.close.assert_awaited_once_with(code=code)

    async def test_revoked_admin_cannot_restart(self):
        browser, upstream = AsyncMock(), AsyncMock()
        upstream.recv.side_effect = asyncio.Event().wait
        frame = {"v": 1, "type": "request", "id": "1", "method": "app.restart"}
        browser.receive.return_value = {"type": "websocket.receive", "text": json.dumps(frame)}
        with (patch.object(panel.redawn, "open_panel", return_value=upstream),
              patch.object(panel, "_current_scope", return_value=True)):
            await asyncio.wait_for(panel.proxy_websocket(
                browser, {"base_url": "unused", "token": ""}, ADMIN, {"username": "tester"}, None,
                session_check=AsyncMock(side_effect=[True, False]), refresh_binding=AsyncMock(), audit=AsyncMock(),
            ), 3)
        upstream.send.assert_not_awaited()
        browser.close.assert_awaited_once_with(code=4403)

    async def test_admin_uses_authenticated_socket_and_users_keep_stubs(self):
        calls = {
            "settings.get": ({}, {"groups": [{"key": "Remote"}]}),
            "preferences.get": ({"initial": {}}, {"revision": 1, "values": {"zoom": "1"}}),
            "preferences.patch": ({"values": {"zoom": "2"}}, {"revision": 2, "values": {"zoom": "2"}}),
            "background.access": ({}, {"token": "media-pin-token"}),
            "background.gallery.list": ({}, [{"id": "b"}, {"id": "a"}]),
            "system.ping": ({}, {"pong": True}),
        }
        for role in (ADMIN, RUNNER):
            browser, upstream = AsyncMock(), AsyncMock()
            requests, replies = asyncio.Queue(), asyncio.Queue()
            for method, (params, _) in {"auth.login": ({}, None), **calls}.items():
                frame = {"v": 1, "type": "request", "id": method, "method": method, "params": params}
                requests.put_nowait({"type": "websocket.receive", "text": json.dumps(frame)})

            async def reply(text):
                request = json.loads(text)
                replies.put_nowait(json.dumps(panel._success(request["id"], calls[request["method"]][1])))

            def delivered(message):
                if message.get("id") == "system.ping":
                    requests.put_nowait({"type": "websocket.disconnect"})

            browser.receive.side_effect = requests.get
            browser.send_json.side_effect = delivered
            upstream.send.side_effect = reply
            upstream.recv.side_effect = replies.get
            binding = {"config_name": "alpha", "device_id": "device", "can_run": True, "can_edit": True}
            with (patch.object(panel.redawn, "open_panel", return_value=upstream) as connect,
                  patch.object(panel, "_current_scope", return_value=True),
                  patch.object(panel.redawn_visibility, "load_rules", return_value=RULES),
                  patch.object(panel.redawn_visibility, "revision_is_current", return_value=True)):
                await asyncio.wait_for(panel.proxy_websocket(
                    browser, {"base_url": "unused", "token": "pin"}, role, {"username": "tester"}, "device",
                    session_check=AsyncMock(return_value=True), refresh_binding=AsyncMock(return_value=binding),
                    audit=AsyncMock(),
                ), 3)
            connect.assert_awaited_once_with("unused", "pin")
            sent = [json.loads(call.args[0])["method"] for call in upstream.send.await_args_list]
            self.assertEqual(sent, list(calls) if role == ADMIN else [])
            messages = [call.args[0] for call in browser.send_json.await_args_list]
            self.assertEqual(messages[0]["data"], {"authRequired": False})
            self.assertFalse(messages[1]["ok"])
            self.assertEqual([m["id"] for m in messages[2:]], list(calls))
            for message in messages[2:]:
                method = message["id"]
                self.assertEqual(message["result"], calls[method][1] if role == ADMIN else panel._LOCAL[method])

    async def test_binding_or_permission_change_closes_before_next_request(self):
        binding = {"config_name": "alpha", "device_id": "device", "can_run": True, "can_edit": True}
        for change in (dict(binding, can_run=False), dict(binding, can_edit=False), None):
            with self.subTest(current=change):
                await self._check_revocation(binding, change)

    async def _check_revocation(self, binding, change):
        browser, upstream = AsyncMock(), AsyncMock()
        upstream.recv.side_effect = asyncio.Event().wait
        frame = {"v": 1, "type": "request", "id": "1", "method": "scheduler.start", "params": {"instance": "alpha"}}
        browser.receive.return_value = {"type": "websocket.receive", "text": json.dumps(frame)}
        refresh = AsyncMock(side_effect=[binding, change])
        with (patch.object(panel.redawn, "open_panel", return_value=upstream),
              patch.object(panel, "_current_scope", return_value=True),
              patch.object(panel.redawn_visibility, "load_rules", return_value=RULES),
              patch.object(panel.redawn_visibility, "revision_is_current", return_value=True)):
            await asyncio.wait_for(panel.proxy_websocket(
                browser, {"base_url": "unused", "token": ""}, RUNNER, {"username": "tester"}, "device",
                session_check=AsyncMock(return_value=True), refresh_binding=refresh, audit=AsyncMock(),
            ), 3)
        upstream.send.assert_not_awaited()
        browser.send_json.assert_awaited_once()
        self.assertEqual(browser.send_json.await_args.args[0]["data"], {"authRequired": False})
        browser.close.assert_awaited_once_with(code=4403)
        upstream.close.assert_awaited_once()

    async def test_visibility_revoked_before_sending_snapshot(self):
        browser, upstream = AsyncMock(), AsyncMock()
        browser.receive.side_effect = asyncio.Event().wait
        upstream.recv.return_value = json.dumps({"v": 1, "type": "event", "seq": 2, "topic": "instances",
                                                 "data": [{"name": "alpha", "currentTask": "Main2"}]})
        binding = {"config_name": "alpha", "device_id": "device", "can_run": True, "can_edit": True}
        with (patch.object(panel.redawn, "open_panel", return_value=upstream),
              patch.object(panel, "_current_scope", return_value=True),
              patch.object(panel.redawn_visibility, "load_rules", return_value=RULES) as load,
              patch.object(panel.redawn_visibility, "revision_is_current", side_effect=[True, False]) as check):
            await asyncio.wait_for(panel.proxy_websocket(
                browser, {"base_url": "unused", "token": ""}, RUNNER, {"username": "tester"}, "device",
                session_check=AsyncMock(return_value=True), refresh_binding=AsyncMock(return_value=binding),
                audit=AsyncMock(),
            ), 3)
        load.assert_called_once_with("tester")
        check.assert_called_with("tester", RULES.revision)
        browser.send_json.assert_awaited_once()
        browser.close.assert_awaited_once_with(code=4403)


if __name__ == "__main__":
    unittest.main()
