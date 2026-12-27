"""Offline checks for the workbench catalog and per-request task projection."""

import unittest
from unittest.mock import patch

from app.services import alas_service as service


ADMIN = {"role": "admin", "username": "owner"}
VIEWER = {"role": "user", "username": "viewer"}


class RedawnWorkbenchTests(unittest.IsolatedAsyncioTestCase):
    def test_native_overview_keeps_stale_bindings_out_of_the_default_selection(self):
        settings = {"mode": "redawn", "enabled": True, "token_set": True}
        bindings = [{"config_name": "Old"}]
        with (
            patch.object(service.alas, "public_settings", return_value=settings),
            patch.object(service.alas, "legacy_config_name", return_value="alas"),
            patch.object(service.alas, "list_configs") as catalog,
        ):
            for names, requested, expected in (
                (["Demo"], None, ("Demo", "idle", True)),
                (["Demo", "alas"], None, ("alas", "idle", True)),
                (["Demo"], "missing", ("missing", "disconnected", False)),
                ([], None, ("", "unknown", True)),
            ):
                with self.subTest(names=names, requested=requested):
                    catalog.return_value = {"ok": True, "configs": names, "instances": [
                        {"name": name, "status": "idle"} for name in names
                    ]}
                    status = service.admin_alas_status_for_config(requested, bindings)
                    self.assertEqual((status["config"], status["status"], status["ok"]), expected)
                    self.assertEqual(status["connection_state"], "connected")
                    self.assertEqual(status["bound_configs"], ["Old"])
                    rows = {row["config"]: row["status"] for row in status["config_statuses"]}
                    self.assertEqual(rows["Old"], "disconnected")

    async def test_failed_catalog_leaves_bindings_unchecked(self):
        settings = {"mode": "redawn", "enabled": True, "token_set": True}
        bindings = [{"config_name": "Old"}]
        failed = {"ok": False, "connection_state": "token_missing", "error": "private server detail"}
        with (patch.object(service.alas, "public_settings", return_value=settings),
              patch.object(service.alas, "list_configs", return_value=failed) as catalog):
            status = service.admin_alas_status_for_config("other", bindings)
            overview = await service.admin_alas_overview(bindings)
        self.assertEqual(catalog.call_count, 2)
        self.assertEqual((status["config"], status["connection_state"]), ("other", "token_missing"))
        self.assertTrue(overview["catalog_error"])
        for result in (status, overview):
            self.assertEqual((result["ok"], result["status"], result["config_statuses"]), (False, "unknown", []))
            self.assertEqual(result["bound_configs"], ["Old"])
            self.assertNotIn("private server detail", repr(result))

    def test_catalog_keeps_the_device_default_and_appends_only_missing_names(self):
        bound = {"config_name": "Beta", "is_default": False}
        with (
            patch.object(service.alas, "current_mode", return_value="redawn"),
            patch.object(service, "public_user_alas_bindings", return_value=[bound]),
            patch.object(service.storage, "public_device_id", return_value="public-id"),
            patch.object(service, "admin_runtime_alas_config_names", return_value=["alpha", "beta", "gamma"]),
        ):
            data = service.workbench_alas_configs(ADMIN, "internal-id")
        self.assertEqual(data["default_config"], "Beta")  # sole device binding even without a global default
        self.assertEqual([row["config_name"] for row in data["configs"]], ["Beta", "alpha", "gamma"])
        self.assertEqual(data["configs"][0], bound)
        for row in data["configs"][1:]:
            self.assertTrue(row["admin_fallback"] and row["can_edit"] and row["can_run"])
            self.assertFalse(row["is_default"])
            self.assertEqual(row["device_id"], "public-id")

    def test_no_catalog_request_for_viewer_or_bound_gyre_admin(self):
        bound = {"config_name": "beta", "is_default": True}
        for mode, user in (("redawn", VIEWER), ("gyre", ADMIN)):
            with (
                self.subTest(mode=mode),
                patch.object(service.alas, "current_mode", return_value=mode),
                patch.object(service, "public_user_alas_bindings", return_value=[bound]),
                patch.object(service, "admin_runtime_alas_config_names") as catalog,
            ):
                data = service.workbench_alas_configs(user, "device")
                catalog.assert_not_called()
                self.assertEqual(data["configs"], [bound])

    async def test_failed_rule_read_does_not_expose_or_mutate_shared_task(self):
        raw = {"mode": "redawn", "task": "Main", "status": "running"}
        with patch.object(service.redawn_visibility, "load_rules", side_effect=ValueError) as load:
            with self.assertLogs(service.log, level="WARNING"):
                hidden = await service.public_alas_status(raw, {}, user=VIEWER)
            self.assertEqual(hidden["task"], "")
            self.assertEqual(hidden["status"], "running")
            admin = await service.public_alas_status(raw, {}, user=ADMIN)
            legacy = await service.public_alas_status({**raw, "mode": "gyre"}, {}, user=VIEWER)
            load.assert_called_once_with("viewer")
        self.assertEqual((admin["task"], legacy["task"], raw["task"]), ("Main", "Main", "Main"))
