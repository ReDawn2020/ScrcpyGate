"""Exercise live ALAS activation without devices or an external Runtime."""

import asyncio
import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, Mock, patch

from app import alas, storage
from app.routers import public
from app.services import alas_health_guard as health, alas_service


class OnDemandChecks(unittest.IsolatedAsyncioTestCase):
    async def test_health_is_opt_in(self):
        self.enterContext(patch.object(health, "health_check_startup_delay_seconds", side_effect=AssertionError))
        for env in ({}, {"ALAS_HEALTH_CHECK_ENABLED": "false"}):
            with patch.dict("os.environ", env, clear=True):
                await health.health_check_loop(SimpleNamespace())

    def test_native_health_never_undoes_a_manual_stop(self):
        restart = Mock()
        result = health.check_once(
            {"alpha": "running"},
            settings_loader=lambda: {"enabled": True, "token_set": True, "mode": "redawn"},
            catalog_loader=lambda: {"ok": True, "configs": ["alpha"],
                                    "instances": [{"name": "alpha", "status": "stopped"}]},
            restart_loader=restart,
        )
        self.assertEqual(result["statuses"], {"alpha": "stopped"})
        restart.assert_not_called()

    async def test_live_workbench_and_admin_overview(self):
        data = {"alas_token": "fixture", "alas_enabled": "false"}
        request = SimpleNamespace(query_params={"device_id": "fixture"})
        user = {"role": "user", "username": "viewer"}
        self.enterContext(patch.object(storage, "get_settings", return_value=data))
        self.enterContext(patch.object(storage, "get_setting", return_value=""))
        self.enterContext(patch.object(storage, "public_device_id", return_value="fixture"))
        self.enterContext(patch.object(public.security, "require_user", return_value=user))
        for name, value in (("api_devices", {}), ("api_video_preferences", {}), ("user_payload", user),
                            ("alas_device_for_user", "device"), ("alas_binding_for_user", {"config_name": "alpha"}),
                            ("runtime_for", None)):
            self.enterContext(patch.object(public, name, return_value=value))
        status = self.enterContext(patch.object(public, "cached_public_alas_status", return_value={"status": "running"}))
        catalog = self.enterContext(patch.object(alas, "list_configs", return_value={"ok": True, "configs": []}))
        for enabled in (False, True, False):
            data["alas_enabled"] = str(enabled).lower()
            snapshot = await public.workbench_snapshot(request)
            self.assertIs(snapshot["alas_enabled"], enabled)
            self.assertIs(snapshot["workbench_alas_visible"], True)
            self.assertEqual(snapshot["alas"]["status"], "running" if enabled else "disabled")
            await alas_service.admin_alas_overview([])
            self.assertEqual(status.await_count, int(enabled))
            self.assertEqual(catalog.call_count, int(enabled))
            status.reset_mock()
            catalog.reset_mock()

    async def test_health_wakes_and_drops_stale_running_baseline(self):
        state = SimpleNamespace(alas_health_status={"alpha": "running"})
        self.enterContext(patch.dict("os.environ", ALAS_HEALTH_CHECK_ENABLED="true"))
        self.enterContext(patch.object(health, "health_check_startup_delay_seconds", return_value=0))
        self.enterContext(patch.object(alas, "runtime_enabled", side_effect=[False, True, True, False, True, True]))
        check = self.enterContext(patch.object(health, "check_once", return_value={"statuses": {"alpha": "running"}}))
        sleep = AsyncMock(side_effect=[None, None, None, asyncio.CancelledError])
        self.enterContext(patch.object(health.asyncio, "sleep", sleep))
        with self.assertRaises(asyncio.CancelledError):
            await health.health_check_loop(state)
        self.assertEqual([call.args for call in check.call_args_list], [({},), ({},)])
        self.assertEqual([call.args[0] for call in sleep.await_args_list], [60, 10, 60, 10])
