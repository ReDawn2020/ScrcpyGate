"""Local authorization contract for a deferred ReDawnUI start."""

import sqlite3
import tempfile
import unittest
from contextlib import closing
from pathlib import Path
from unittest.mock import ANY, patch

from app import storage, storage_schema
from app.services import alas_exit_guard


class ExitGuardAccessChecks(unittest.TestCase):
    def setUp(self):
        directory = Path(self.enterContext(tempfile.TemporaryDirectory()))

        def connect():
            db = sqlite3.connect(directory / "test.db")
            db.row_factory = sqlite3.Row
            return closing(db)

        self.enterContext(patch.object(storage, "db_connect", connect))
        with connect() as db:
            storage_schema.create_base_schema(db)
            storage_schema.ensure_compatibility_schema(db)
            db.execute("INSERT INTO users(username,password_hash,role,created_at) VALUES('viewer','-','user','now')")
            db.commit()
        self.device = storage.create_device("Lab tablet", "198.51.100.5:5555")
        storage.set_settings({"alas_mode": "redawn", "alas_redawn_ready": "true", "alas_enabled": "true"})
        storage.set_permission("viewer", self.device, True, False)
        storage.upsert_user_alas_binding("viewer", "alpha", True, False, device_id=self.device)
        self.check = self.enterContext(patch.object(
            alas_exit_guard.alas, "status_for_config",
            return_value={"ok": True, "mode": "redawn", "config": "alpha", "status": "stopped"},
        ))
        self.restart = self.enterContext(patch.object(alas_exit_guard.alas, "control_for_config", return_value={"ok": True}))

    def test_bound_viewer_with_run_grant_can_restart(self):
        self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), ["alpha"])
        self.check.assert_called_once_with("alpha", False, fresh=True)
        self.restart.assert_called_once_with(
            "start", "alpha", expected_mode="redawn", refresh_status=False, before_open=ANY,
        )
        may_open = self.restart.call_args.kwargs["before_open"]
        self.assertTrue(may_open())
        storage.set_permission("viewer", self.device, False, False)
        self.assertFalse(may_open())

    def test_only_stopped_or_failed_native_instances_are_started(self):
        for status in ("running", "updating", "idle", "unknown"):
            with self.subTest(status=status):
                self.check.return_value["status"] = status
                self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), [])
        self.restart.assert_not_called()
        self.check.return_value["status"] = "error"
        self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), ["alpha"])
        self.assertEqual(self.restart.call_args.args, ("start", "alpha"))

    def test_disabled_device_never_restarts(self):
        storage.update_device(self.device, "Lab tablet", "198.51.100.5:5555", enabled=False)
        self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), [])
        self.check.assert_not_called()
        self.restart.assert_not_called()

    def test_expired_account_never_checks_or_restarts(self):
        with storage.db_connect() as db:
            db.execute("UPDATE users SET expires_at=? WHERE username='viewer'", (storage.now_ts(),))
            db.commit()
        self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), [])
        self.check.assert_not_called()
        self.restart.assert_not_called()

    def test_unverified_or_disabled_runtime_never_checks_or_restarts(self):
        for key, value in (("alas_mode", ""), ("alas_redawn_ready", "false"), ("alas_enabled", "false")):
            with self.subTest(key=key):
                previous = storage.get_setting(key)
                storage.set_setting(key, value)
                self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), [])
                storage.set_setting(key, previous)
        self.check.assert_not_called()
        self.restart.assert_not_called()

    def test_status_must_confirm_the_same_native_configuration(self):
        state = self.check.return_value
        for change in ({"config": "other"}, {"mode": ""}, {"ok": False}):
            with self.subTest(change=change):
                self.check.return_value = {**state, **change}
                self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), [])
        self.restart.assert_not_called()

    def test_run_grant_revoked_during_read_cancels_start(self):
        def revoke(*_args, **_kwargs):
            storage.upsert_user_alas_binding("viewer", "alpha", False, False, device_id=self.device)
            return self.check.return_value

        self.check.side_effect = revoke
        self.assertEqual(alas_exit_guard._restart_stopped_configs("viewer"), [])
        self.check.assert_called_once()
        self.restart.assert_not_called()
