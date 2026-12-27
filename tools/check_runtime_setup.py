"""Offline regression checks for explicit ReDawnUI onboarding."""
import sqlite3
import unittest
from unittest.mock import patch

from app import alas, runtime_setup as setup, storage


class SetupTests(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        self.db.row_factory = sqlite3.Row
        self.db.execute("CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT NOT NULL)")
        self.db.execute("CREATE TABLE user_alas_configs(config_name TEXT)")
        self.enterContext(patch.object(storage, "db_connect", return_value=self.db))
        storage.set_settings(storage.DEFAULT_SETTINGS)
        self.probe = self.enterContext(patch.object(alas.redawn, "probe"))

    def test_first_visit_is_read_only(self):
        self.assertNotIn("alas_mode", storage.DEFAULT_SETTINGS)
        before = self.db.total_changes
        self.assertTrue(setup.initial())
        self.assertEqual(self.db.total_changes, before)
        storage.set_settings({"alas_redawn_url": setup.DEFAULT, "alas_base_url": setup.DEFAULT})
        self.assertTrue(setup.initial())
        for key, value in (("alas_setup_skipped", "true"), ("alas_mode", "redawn"), ("alas_mode", "gyre"),
                           ("alas_current_config", "custom"), ("alas_token", "legacy"), ("alas_enabled", "true"),
                           ("_legacy_alas_token_pending_v1", "true"), ("alas_redawn_url", "http://webui:22267"),
                           (alas.REDAWN_PASSWORD_KEY, "stored"), ("alas_redawn_ready", "true")):
            with self.subTest(key=key):
                previous = storage.get_setting(key)
                storage.set_setting(key, value)
                self.assertFalse(setup.initial())
                storage.set_setting(key, previous)
                self.assertTrue(setup.initial())
        self.db.execute("INSERT INTO user_alas_configs VALUES ('custom')")
        self.assertFalse(setup.initial())
        self.probe.assert_not_called()

    def test_skip_only_records_acknowledgment(self):
        for extra in ({}, {"alas_enabled": "true", "alas_redawn_ready": "true", "alas_token": "legacy"}):
            with self.subTest(extra=extra):
                storage.set_settings(extra)
                before = storage.get_settings()
                setup.skip()
                self.assertFalse(setup.initial())
                self.assertEqual(storage.get_settings(), {**before, "alas_setup_skipped": "true"})
                self.assertFalse(alas.runtime_enabled())
        self.probe.assert_not_called()

    def test_unverified_endpoint_never_replaces_a_working_connection(self):
        storage.set_settings({"alas_mode": "redawn", "alas_redawn_ready": "true", "alas_enabled": "true",
                              "alas_redawn_url": "http://webui:22267", alas.REDAWN_PASSWORD_KEY: "sealed"})
        before = storage.get_settings()
        with patch.object(alas.alas_secrets, "decrypt_token", return_value=("saved", "file")):
            for url in (None, "", "http://embedded@webui", "https://webui/extra"):
                self.assertEqual(setup.connect(url)["state"], "invalid_url")
            self.probe.assert_not_called()
            for state in ("unprotected", "token_missing", "token_invalid", "unreachable"):
                self.probe.return_value = {"ok": False, "state": state}
                self.assertEqual(setup.connect(setup.DEFAULT)["state"], state)
                self.probe.assert_called_with(setup.DEFAULT, "")
                self.assertEqual(storage.get_settings(), before)

    def test_verified_loopback_requires_no_saved_credential(self):
        self.probe.return_value = {"ok": True, "auth_required": False}
        with patch.object(alas.alas_secrets, "encrypt_token") as encrypt:
            self.assertEqual(setup.connect(setup.DEFAULT, webui_password="unused")["state"], "connected")
            encrypt.assert_not_called()
        self.assertTrue(alas.runtime_enabled())
        self.assertTrue(alas.public_settings()["token_set"])
        self.assertEqual(storage.get_setting(alas.REDAWN_PASSWORD_KEY), "")
        self.assertFalse(setup.initial())


if __name__ == "__main__":
    unittest.main()
