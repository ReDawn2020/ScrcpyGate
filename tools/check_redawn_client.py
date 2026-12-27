"""Offline checks for the ReDawn client: python -m unittest tools.check_redawn_client."""

import json
import sqlite3
import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from app import alas, redawn, storage, storage_schema
from app.services import alas_push


class RedawnClientTests(unittest.TestCase):
    def setUp(self):
        self.settings = {"base_url": "http://example.test:22267", "mode": "redawn", "enabled": True, "token": ""}
        self.target = SimpleNamespace(address="127.0.0.1", port=22267, scheme="http")
        self.enterContext(patch.object(redawn, "_health", return_value=self.target))
        self.ws = AsyncMock(remote_address=(self.target.address, 22267))
        self.connect = self.enterContext(patch.object(redawn, "_PinnedConnect", AsyncMock(return_value=self.ws)))
        self.session = 0
        self.protected = False
        self.login_result = None
        self.state = "stopped"
        self.sent = []
        self.ws.recv.side_effect = self.receive
        self.ws.send.side_effect = lambda msg: self.sent.append(json.loads(msg))
        self.config = {"Alas": {"Error": {"OnePushConfig": "old\n"}, "Emulator": {"Serial": "auto"}},
                       "Fleet": {"Storage": {"ReadOnly": {"value": 1}}}}
        redawn.invalidate()
        self.addCleanup(redawn.invalidate)

    def receive(self):
        if self.connect.await_count > self.session:
            self.session = self.connect.await_count
            return json.dumps({"v": 1, "type": "event", "topic": "session", "data": {"authRequired": self.protected}})
        frame = self.sent[-1]
        reply = {"v": 1, "type": "response", "ok": True, "id": frame["id"]}
        method = frame["method"]
        if method == "auth.login" and self.login_result is not None:
            reply["result"] = self.login_result
        elif method in ("auth.login", "system.ping"):
            reply.update(ok=False, error={"code": "UNAUTHORIZED", "message": "private server detail"})
        elif method == "instances.list":
            reply["result"] = [{"name": "demo", "status": self.state, "currentTask": "Exercise"},
                               {"name": "template-copy", "status": "stopped"}]
        elif method == "scheduler.start":
            self.state = "running"
            reply["result"] = {"instance": "demo", "status": self.state, "emulator": {"private": True}}
        elif method in ("config.get", "config.patch", "instances.create"):
            revision = "a" if method == "config.get" else "b"
            reply["result"] = {"instance": "demo", "revision": revision, "values": self.config}
        else:
            self.fail("unexpected RPC: " + method)
        return json.dumps(reply)

    def request(self, path, method="GET", body=None, **kwargs):
        return redawn.request(self.settings, path, method, {"config": "demo"}, body, **kwargs)

    def test_only_actual_loopback_can_skip_login(self):
        self.target.address = "192.168.1.30"
        self.ws.remote_address = (self.target.address, 22267)
        self.assertEqual(redawn.probe(self.settings["base_url"], "")["state"], "unprotected")
        self.assertEqual(self.connect.await_args.kwargs["host"], self.target.address)
        self.assertFalse(self.sent)
        self.protected = True
        self.assertEqual(redawn.probe(self.settings["base_url"], "")["state"], "token_missing")
        self.assertFalse(self.sent)
        result = redawn.probe(self.settings["base_url"], "unused-test-value")
        self.assertEqual(result["state"], "token_invalid")
        self.assertNotIn("unused-test-value", repr(result))
        self.assertNotIn("private server detail", repr(result))

    def test_only_an_explicit_login_rejection_means_invalid_credentials(self):
        self.protected = True
        with patch.object(alas, "_settings", return_value={**self.settings, "token_set": True, "token": "test"}):
            for login, expected in (({"authenticated": False}, "token_invalid"), ({}, "invalid_response")):
                self.login_result = login
                self.assertEqual(alas.list_configs()["connection_state"], expected)
        self.login_result = {"authenticated": True}
        with self.assertRaises(redawn.RedawnError) as denied:
            redawn.rpc(self.settings["base_url"], "test", "system.ping", {})
        self.assertEqual(denied.exception.state, "invalid_response")

    def test_native_credentials_are_read_only_after_mode_and_ready_are_verified(self):
        recorded = {"alas_redawn_url": self.settings["base_url"], "alas_enabled": "true",
                    alas.REDAWN_PASSWORD_KEY: "sealed", "alas_token": "legacy"}
        with (patch.object(storage, "get_settings", return_value=recorded),
              patch.object(alas.alas_secrets, "decrypt_token", return_value=("test", "file")) as decrypt):
            for mode, ready in (("", "true"), ("other", "true"), ("redawn", "false")):
                recorded.update(alas_mode=mode, alas_redawn_ready=ready)
                self.assertEqual(alas.current_mode(), "redawn")
                self.assertFalse(alas.runtime_enabled())
                self.assertEqual(alas._settings(True)["token"], "")
                self.assertFalse(alas.list_configs()["ok"])
            decrypt.assert_not_called()
            self.connect.assert_not_awaited()
            recorded.update(alas_mode="redawn", alas_redawn_ready="true")
            self.assertTrue(alas.runtime_enabled())
            self.assertNotIn("token", alas.public_settings())
            decrypt.assert_not_called()
            self.assertEqual(alas._settings(True, mode="redawn")["token"], "test")
            decrypt.assert_called_once_with("sealed")
            with self.assertRaises(ValueError):
                alas._settings(True, mode="other")

    def test_restart_is_a_fresh_conditional_start(self):
        self.assertEqual(self.request("configs")[0]["configs"], ["demo"])
        self.assertEqual(self.request("status")[0]["task"], "Exercise")
        self.assertEqual(len(self.sent), 1)
        self.state = "running"
        self.assertEqual(self.request("restart", "POST")[1], 409)
        self.state = "error"
        self.assertEqual(self.request("restart", "POST", before_open=lambda: len(self.sent) < 3)[1], 409)
        self.assertEqual(self.request("restart", "POST")[0], {"ok": True, "config": "demo", "status": "running"})
        self.assertEqual(self.request("status")[0]["status"], "running")
        self.assertEqual([f["method"] for f in self.sent], ["instances.list"] * 4 + ["scheduler.start", "instances.list"])

    def test_revisioned_delta_and_copy(self):
        values = self.request("config")[0]["data"]
        values["Alas"]["Emulator"]["Serial"] = "changed"
        for revision in (None, "old"):
            self.assertEqual(self.request("config", "PUT", {"data": values, "revision": revision})[1], 409)
        self.assertFalse(any(frame["method"] == "config.patch" for frame in self.sent))
        result = self.request("config", "PUT", {"data": values, "revision": "a"})[0]
        self.assertEqual(result, {"ok": True, "config": "demo", "revision": "b"})
        self.assertEqual(self.sent[-1]["params"], {"instance": "demo", "revision": "a", "changes": [
            {"path": "Alas.Emulator.Serial", "value": "changed"}]})
        self.assertEqual(self.request("create", "POST", {"source": "template-copy"})[1], 400)
        self.assertEqual(self.request("create", "POST", {"source": "base"})[1], 200)
        self.assertEqual(self.sent[-1]["method"], "instances.create")
        self.assertEqual(self.sent[-1]["params"], {"name": "demo", "source": "base"})

    def test_onepush_is_one_conditional_field(self):
        body = {"expected": "old\n", "value": "new"}
        self.assertEqual(self.request("onepush", "PUT", {**body, "path": "Alas.Emulator.Serial"})[1], 400)
        self.assertEqual(self.request("config-fields")[1], 501)
        self.assertEqual(self.request("onepush", "PUT", body)[1], 200)
        self.assertEqual(len(self.sent), 1)
        self.assertEqual(self.sent[0]["method"], "config.patch")
        self.assertEqual(self.sent[0]["params"], {"instance": "demo", "changes": [
            {"path": "Alas.Error.OnePushConfig", **body}]})

    def test_onepush_rechecks_template_and_recipient_after_status(self):
        def get_config(name, **kwargs):
            text = "provider: null\n" if name == "demo" else "provider: gocqhttp\nuser_id: 10"
            return {"ok": True, "data": {"Alas": {"Error": {"OnePushConfig": text}}}}

        db = sqlite3.connect(":memory:")
        self.addCleanup(db.close)
        db.row_factory = sqlite3.Row
        self.enterContext(patch.object(storage, "db_connect", return_value=db))
        storage_schema.create_base_schema(db)
        db.execute("INSERT INTO users(username,password_hash,role,created_at,qq) VALUES('alice','-','user','now','123')")
        db.execute("INSERT INTO user_alas_configs(username,config_name,config_key,updated_at) "
                   "VALUES('alice','demo','demo',0)")
        storage.set_settings({"alas_mode": "redawn", "alas_enabled": "true", "alas_redawn_ready": "true"})
        self.enterContext(patch.object(alas, "_settings", return_value={**self.settings, "token_set": True}))
        self.enterContext(patch.object(alas, "get_config", get_config))
        for change in ("DELETE FROM settings WHERE key='alas_push_template'", "UPDATE users SET qq='456'",
                       "DELETE FROM user_alas_configs"):
            alas_push.save_template("source", "user_id")
            with self.subTest(change=change), patch.object(alas, "redawn_writable", lambda _: db.execute(change)):
                self.assertEqual(alas_push.apply_to_binding("alice", "demo")["reason"], "runtime_rejected")
                self.assertFalse(self.sent)
                self.assertFalse(storage.get_setting("alas_push_managed:demo"))


if __name__ == "__main__":
    unittest.main()
