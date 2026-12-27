"""Offline administrator form, credential, upgrade and scheduler regressions."""
from contextlib import closing
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import patch

from fastapi import FastAPI
from fastapi.testclient import TestClient

from app import alas, storage
from app.routers import admin_alas, admin_settings


ADMIN = "/api/admin/alas"
ENDPOINT = "http://new:22267"
FORM = {"mode": "redawn", "enabled": True, "base_url": ENDPOINT}


class AlasOperationsTests(unittest.TestCase):
    def setUp(self):
        path = Path(self.enterContext(tempfile.TemporaryDirectory())) / "settings.sqlite"

        def connect():
            db = sqlite3.connect(path)
            db.row_factory = sqlite3.Row
            return closing(db)

        self.enterContext(patch.object(storage, "db_connect", connect))
        with connect() as db:
            db.execute("CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL)")
            db.execute("CREATE TABLE user_alas_configs(config_name TEXT)")
        self.original = {"alas_enabled": "true", "alas_base_url": "http://old:22267",
                         "alas_token": "test-old-value", "alas_current_config": "alpha",
                         "alas_redawn_ready": "true", "alas_redawn_url": "http://stale:22267",
                         alas.REDAWN_PASSWORD_KEY: "stale-value"}
        storage.set_settings(self.original)
        self.enterContext(patch.object(admin_alas.security, "verify_csrf"))
        self.enterContext(patch.object(admin_alas.security, "require_admin", return_value={"username": "admin"}))
        self.enterContext(patch.object(admin_alas, "runtime_for"))
        self.enterContext(patch.object(admin_alas, "clear_alas_status_cache"))
        self.enterContext(patch.object(admin_alas, "admin_alas_payload", return_value={}))
        self.audit = self.enterContext(patch.object(admin_alas, "audit_request"))
        self.enterContext(patch.object(admin_settings, "audit_request"))
        self.save_ui = self.enterContext(patch.object(admin_settings, "_save_ui_settings_guarded"))
        self.enterContext(patch.object(admin_settings, "admin_ui_settings_payload", return_value={}))
        self.probe = self.enterContext(patch.object(alas.redawn, "probe", return_value={
            "ok": True, "mode": "redawn", "state": "connected", "auth_required": True,
        }))
        self.decrypt = self.enterContext(patch.object(alas.alas_secrets, "decrypt_token", return_value=("saved", "file")))
        self.encrypt = self.enterContext(patch.object(alas.alas_secrets, "encrypt_token", return_value="sealed"))
        app = FastAPI()
        app.include_router(admin_alas.router)
        app.include_router(admin_settings.router)
        self.client = self.enterContext(TestClient(app))

    def persisted(self):
        with storage.db_connect() as db:
            return dict(db.execute("SELECT key,value FROM settings"))

    def test_old_enabled_database_never_uses_either_credential(self):
        with patch.object(alas.redawn, "request") as request:
            for mode in (None, "gyre", "unknown"):
                with self.subTest(mode=mode):
                    if mode is not None:
                        storage.set_setting("alas_mode", mode)
                    before = self.persisted()
                    settings = alas.public_settings()
                    self.assertEqual(settings["mode"], "redawn")
                    self.assertEqual(settings["base_url"], alas.DEFAULT_URL)
                    self.assertFalse(settings["enabled"] or settings["token_set"] or alas.runtime_enabled())
                    self.assertFalse(alas.list_configs()["ok"])
                    self.assertEqual(self.client.get(ADMIN + "/setup").json(), {"mode": "redawn", "initial": False})
                    self.assertEqual(self.client.put(ADMIN, json={"mode": "redawn", "enabled": True}).status_code, 400)
                    self.assertEqual(self.persisted(), before)
            request.assert_not_called()
        self.probe.assert_not_called()
        self.decrypt.assert_not_called()
        self.client.put(ADMIN, json={"mode": "redawn", "workbench_alas_visible": False}).raise_for_status()
        self.client.post(ADMIN + "/setup", json={"mode": "redawn", "action": "skip"}).raise_for_status()
        self.assertEqual(storage.get_setting("alas_mode"), "unknown")
        self.assertEqual(storage.get_setting(alas.REDAWN_PASSWORD_KEY), "stale-value")
        self.assertFalse(alas.runtime_enabled())
        self.assertEqual(storage.get_setting("alas_token"), "test-old-value")

    def test_rejected_save_changes_nothing(self):
        for invalid in ({"default_config": "template-copy"}, {"default_config": "deploy"},
                        {"redawn_url": "http://other:22267"}, {"workbench_alas_visible": "typo"},
                        {"clear_token": "typo"}, {alas.WEBUI_PASSWORD_FIELD: None}):
            with self.subTest(invalid=invalid):
                response = self.client.put(ADMIN, json={**FORM, **invalid})
                self.assertEqual(response.status_code, 400)
                self.assertEqual(self.persisted(), self.original)
        self.probe.assert_not_called()

    def test_removed_credentials_and_setup_actions_rejected_before_probe(self):
        for invalid in ({"mode": "gyre"}, {"mode": "unknown"}, {"api_token": "legacy"}, {"token": ""},
                        {"alas_token": "legacy"}):
            with self.subTest(invalid=invalid):
                body = {**FORM, **invalid}
                self.assertEqual(self.client.put(ADMIN, json=body).status_code, 400)
                self.assertEqual(self.client.post(ADMIN + "/check", json=body).status_code, 400)
                for action in ("connect", "skip"):
                    self.assertEqual(self.client.post(ADMIN + "/setup", json={**body, "action": action}).status_code, 400)
        for action in ("install", "start", "connect"):
            self.assertEqual(self.client.post(ADMIN + "/setup", json={"url": ENDPOINT, "action": action}).status_code, 400)
        self.assertEqual(self.client.put(ADMIN, json={"enabled": True, "base_url": ENDPOINT}).status_code, 400)
        self.assertEqual(self.persisted(), self.original)
        self.probe.assert_not_called()

    def test_failed_encryption_preserves_old_endpoint(self):
        self.encrypt.side_effect = alas.alas_secrets.AlasTokenError("test")
        response = self.client.put(ADMIN, json={**FORM, alas.WEBUI_PASSWORD_FIELD: "new-test-value"})
        self.assertEqual(response.status_code, 400)
        self.assertEqual(self.persisted(), self.original)
        self.assertNotIn("new-test-value", response.text)

    def test_successful_save_then_clear_never_touches_old_token(self):
        response = self.client.put(ADMIN, json={**FORM, alas.WEBUI_PASSWORD_FIELD: "new-test-value"})
        self.assertEqual(response.status_code, 200)
        self.assertNotIn("new-test-value", response.text + repr(self.audit.call_args))
        self.assertTrue(alas.runtime_enabled())
        self.assertEqual(storage.get_setting("alas_redawn_url"), ENDPOINT)
        self.assertEqual(storage.get_setting(alas.REDAWN_PASSWORD_KEY), "sealed")
        self.client.put(ADMIN, json={**FORM, "enabled": False}).raise_for_status()
        self.assertFalse(alas.runtime_enabled())
        self.assertEqual(storage.get_setting(alas.REDAWN_PASSWORD_KEY), "sealed")
        self.assertEqual(self.client.put(ADMIN, json={**FORM, "base_url": "", "enabled": False}).status_code, 400)
        self.client.put(ADMIN, json={"mode": "redawn", "default_config": "beta", "clear_token": True,
                                     "base_url": alas.DEFAULT_URL}).raise_for_status()
        self.assertEqual(storage.get_setting("alas_redawn_url"), ENDPOINT)
        self.assertEqual(storage.get_setting("alas_current_config"), "beta")
        self.assertEqual(storage.get_setting(alas.REDAWN_PASSWORD_KEY), "")
        self.assertFalse(alas.public_settings()["token_set"])
        self.assertEqual(storage.get_setting("alas_token"), "test-old-value")

    def test_connect_and_check_only_reuse_secrets_on_the_verified_endpoint(self):
        body = {"mode": "redawn", "action": "connect", "url": ENDPOINT, alas.WEBUI_PASSWORD_FIELD: "new-test-value"}
        result = self.client.post(ADMIN + "/setup", json=body)
        self.assertEqual(result.json()["state"], "connected")
        self.decrypt.assert_not_called()
        self.assertTrue(alas.runtime_enabled())
        before = self.persisted()
        for url, secret in ((ENDPOINT, "saved"), ("http://other:22267", ""), ("https://new:22267", "")):
            self.client.post(ADMIN + "/check", json={"mode": "redawn", "redawn_url": url}).raise_for_status()
            self.probe.assert_called_with(url, secret)
            self.assertEqual(self.persisted(), before)
        self.assertNotIn("new-test-value", repr(self.audit.call_args_list))
        self.probe.reset_mock()
        other = "http://other:22267"
        self.client.put(ADMIN, json={"mode": "redawn", "enabled": False, "redawn_url": other}).raise_for_status()
        self.probe.assert_not_called()
        self.assertEqual(alas.public_settings()["base_url"], other)
        self.assertFalse(alas.public_settings()["token_set"])
        self.assertEqual(storage.get_setting(alas.REDAWN_PASSWORD_KEY), "")

    def test_import_cannot_redirect_or_promote_an_unverified_connection(self):
        def restore(section):
            return self.client.post("/api/admin/settings/import", json={"settings": {"themeMode": "auto"}, "alas": section})

        self.assertEqual(restore({"mode": "redawn", "enabled": True, "token_set": True}).status_code, 400)
        storage.set_settings({"alas_mode": "redawn", "alas_redawn_url": ENDPOINT})
        before = self.persisted()
        for section in ({}, {"enabled": True}, {"mode": "gyre"}, {**FORM, "redawn_url": alas.DEFAULT_URL},
                        {**FORM, "base_url": alas.DEFAULT_URL}, {**FORM, "clear_token": True},
                        {**FORM, "api_token": "legacy"}, {**FORM, alas.WEBUI_PASSWORD_FIELD: "replaced"}):
            with self.subTest(section=section):
                self.assertEqual(restore(section).status_code, 400)
                self.assertEqual(self.persisted(), before)
        self.save_ui.assert_not_called()
        native = alas.public_settings()
        self.assertNotIn("gyre_url", native)
        restore({**native, "gyre_url": "http://retired:9999", "enabled": False,
                 "workbench_alas_visible": False}).raise_for_status()
        self.assertEqual(self.persisted(), {**before, "alas_enabled": "false", "workbench_alas_visible": "false"})
        self.probe.assert_not_called()
        self.encrypt.assert_not_called()

    def control(self, action):
        response = self.client.post(ADMIN + "/toggle", json={"config": "alpha", "action": action})
        self.assertEqual(response.status_code, 200)
        return response.json()

    def test_toggle_requires_unambiguous_status(self):
        for status in ({"ok": False, "status": "disconnected", "error": "ALAS Runtime unreachable"},
                       {"status": "updating"}, {"status": "running", "config": "beta"}):
            current = {"ok": True, "mode": "redawn", "config": "alpha", **status}
            with self.subTest(status=status), patch.object(alas, "status_for_config", return_value=current), \
                    patch.object(alas, "request_api") as api:
                self.assertFalse(self.control("toggle")["ok"])
                api.assert_not_called()

    def test_toggle_and_restart_never_fall_back_to_stop_start(self):
        for action, status, expected in (("toggle", "running", "stop"), ("toggle", "stopped", "start"),
                                         ("restart", "running", None), ("restart", "error", "start")):
            current = {"ok": True, "mode": "redawn", "config": "alpha", "status": status}
            with self.subTest(action=action, status=status), \
                    patch.object(alas, "status_for_config", return_value=current) as state, \
                    patch.object(alas, "request_api", return_value=({"ok": True}, 200, None)) as api:
                result = self.control(action)
                self.assertTrue(state.call_args_list[0].kwargs["fresh"])
                self.assertEqual(result.get("action"), expected)
                self.assertEqual(result["ok"], bool(expected))
                self.assertEqual([call.args[0] for call in api.call_args_list], [expected] if expected else [])


if __name__ == "__main__":
    unittest.main()
