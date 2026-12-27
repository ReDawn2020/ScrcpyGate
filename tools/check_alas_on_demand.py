"""Exercise verified ReDawnUI activation without devices or an external server."""

import asyncio
import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from app import alas, storage
from app.routers import public
from app.services import alas_health_guard as health, alas_service


class OnDemandChecks(unittest.IsolatedAsyncioTestCase):
    async def test_health_is_opt_in(self):
        self.enterContext(patch.object(health, "health_check_startup_delay_seconds", side_effect=AssertionError))
        for env in ({}, {"ALAS_HEALTH_CHECK_ENABLED": "false"}):
            with patch.dict("os.environ", env, clear=True):
                await health.health_check_loop(SimpleNamespace())

    def test_native_health_only_reports_catalog_status(self):
        control = self.enterContext(patch.object(alas, "control_for_config"))
        status = self.enterContext(patch.object(alas, "status_for_config"))
        result = health.check_once(
            settings_loader=lambda: {"enabled": True, "token_set": True, "mode": "redawn"},
            catalog_loader=lambda: {"ok": True, "configs": ["alpha", "beta"], "instances": [
                {"name": "alpha", "status": "stopped"}, {"name": "beta", "status": "error"},
            ]},
        )
        self.assertEqual(result["statuses"], {"alpha": "stopped", "beta": "error"})
        self.assertEqual(result["failed"], ["beta"])
        status.assert_not_called()
        control.assert_not_called()

    async def test_live_workbench_and_admin_overview(self):
        data = {"alas_mode": "redawn", "alas_redawn_ready": "true", "alas_enabled": "true"}
        request = SimpleNamespace(query_params={"device_id": "fixture"})
        user = {"role": "user", "username": "viewer"}
        self.enterContext(patch.object(storage, "get_settings", return_value=data))
        self.enterContext(patch.object(storage, "get_setting", return_value=""))
        self.enterContext(patch.object(storage, "public_device_id", return_value="fixture"))
        self.enterContext(patch.object(public.security, "require_user", return_value=user))
        for name, value in (("api_devices", {}), ("api_video_preferences", {}), ("user_payload", user),
                            ("alas_device_for_user", "device"), ("alas_binding_for_user", {"config_name": "alpha"})):
            self.enterContext(patch.object(public, name, return_value=value))
        status = self.enterContext(patch.object(public, "cached_public_alas_status", return_value={"status": "running"}))
        catalog = self.enterContext(patch.object(
            alas, "list_configs", return_value={"ok": True, "configs": [], "instances": []},
        ))
        for mode, ready, switch, enabled in (
            ("", "true", "true", False),
            ("redawn", "false", "true", False),
            ("redawn", "true", "false", False),
            ("redawn", "true", "true", True),
            ("redawn", "true", "false", False),
        ):
            data.update(alas_mode=mode, alas_redawn_ready=ready, alas_enabled=switch)
            self.assertIs(alas.runtime_enabled(), enabled)
            snapshot = await public.workbench_snapshot(request)
            self.assertIs(snapshot["alas_enabled"], enabled)
            self.assertIs(snapshot["workbench_alas_visible"], True)
            self.assertEqual(snapshot["alas"]["status"], "running" if enabled else "disabled")
            overview = await alas_service.admin_alas_overview([])
            self.assertIs(overview["enabled"], enabled)
            self.assertEqual(status.await_count, int(enabled))
            self.assertEqual(catalog.call_count, int(enabled))
            status.reset_mock()
            catalog.reset_mock()

    async def test_health_wakes_and_drops_stale_report(self):
        state = SimpleNamespace(alas_health_last_result={"statuses": {"alpha": "running"}})
        self.enterContext(patch.dict("os.environ", ALAS_HEALTH_CHECK_ENABLED="true"))
        self.enterContext(patch.object(health, "health_check_startup_delay_seconds", return_value=0))
        self.enterContext(patch.object(alas, "runtime_enabled", side_effect=[False, True, True, False, True, True]))
        previous_reports = []

        def read_catalog():
            previous_reports.append(state.alas_health_last_result)
            return {"ok": True, "statuses": {"alpha": "running"}}

        self.enterContext(patch.object(health, "check_once", side_effect=read_catalog))
        sleep = AsyncMock(side_effect=[None, None, None, asyncio.CancelledError])
        self.enterContext(patch.object(health.asyncio, "sleep", sleep))
        with self.assertRaises(asyncio.CancelledError):
            await health.health_check_loop(state)
        self.assertEqual(previous_reports, [{}, {}])
        self.assertEqual(state.alas_health_last_result["statuses"], {"alpha": "running"})
        self.assertEqual([call.args[0] for call in sleep.await_args_list], [60, 10, 60, 10])
