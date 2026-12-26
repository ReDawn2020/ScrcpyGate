"""Regression checks for explicit ALAS onboarding."""
from contextlib import nullcontext
import os
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from app import runtime_setup as setup
from deploy import runtime


class SetupTests(unittest.TestCase):
    def test_first_visit_is_read_only(self):
        defaults = dict(setup.storage.DEFAULT_SETTINGS)
        with patch.object(setup.storage, "get_settings", return_value=defaults) as read, \
                patch.object(setup.storage, "list_user_alas_bindings", return_value=[]) as bindings, \
                patch.object(setup.storage, "update_settings") as update, \
                patch.object(setup, "probe") as probe, patch.object(setup, "request_host") as host:
            self.assertTrue(setup.initial())
            read.return_value = dict(defaults, alas_redawn_url=setup.DEFAULT)
            self.assertTrue(setup.initial())
            for key, value in (("alas_setup_skipped", "true"), ("alas_mode", "gyre"),
                               ("alas_current_config", "custom"), ("alas_token", "legacy"),
                               (setup.storage.LEGACY_ALAS_TOKEN_PENDING_SETTING, "true"),
                               (setup.alas.REDAWN_PASSWORD_KEY, "stored"), ("alas_redawn_ready", "true")):
                with self.subTest(key=key):
                    read.return_value = {**defaults, key: value}
                    self.assertFalse(setup.initial())
            read.return_value = defaults
            bindings.return_value = [{"config_name": "custom"}]
            self.assertFalse(setup.initial())
            update.assert_not_called()
            probe.assert_not_called()
            host.assert_not_called()

    def test_skip_only_sets_mode_on_fresh_install(self):
        defaults = dict(setup.storage.DEFAULT_SETTINGS)
        skipped = {"alas_setup_skipped": "true"}
        with patch.object(setup.storage, "list_user_alas_bindings", return_value=[]) as bindings, \
                patch.object(setup.storage, "update_settings") as save:
            setup.skip("redawn")
            changes = save.call_args.args[0]
            self.assertEqual(changes(defaults), dict(skipped, alas_mode="redawn"))
            self.assertEqual(changes(dict(defaults, alas_token="legacy")), skipped)
            self.assertEqual(changes(dict(defaults, alas_mode="gyre")), skipped)
            bindings.return_value = [{"config_name": "custom"}]
            self.assertEqual(changes(defaults), skipped)

    def test_invalid_or_unprotected_runtime_preserves_settings(self):
        with patch.object(setup.storage, "update_settings") as update, \
                patch.object(setup, "probe", side_effect=["unprotected", "auth", "auth"]) as probe:
            for state in ("unprotected", "auth"):
                self.assertEqual(setup.connect(setup.DEFAULT, "bad", replace=True)["state"], state)
            self.assertEqual(probe.call_count, 3)
            update.assert_not_called()

    def test_each_step_requires_a_distinct_action(self):
        with tempfile.TemporaryDirectory() as folder:
            args = SimpleNamespace(root=Path(folder))
            lock = patch.object(runtime, "exclusive") if os.name == "nt" else nullcontext()
            with lock, \
                    patch.object(runtime, "detect", return_value={"state": "available"}), \
                    patch.object(runtime, "prepare") as prepare, patch.object(runtime, "start") as start, \
                    patch.object(runtime, "read_config") as token:
                self.assertEqual(runtime.perform(args, "link")["state"], "interrupted")
                self.assertEqual(runtime.perform(args, "start")["state"], "interrupted")
                prepare.assert_not_called()
                self.assertEqual(runtime.perform(args, "install")["state"], "stopped")
                prepare.assert_called_once()
                start.assert_not_called()
                token.assert_not_called()

    def test_local_bundle_matches_published_sources(self):
        """Ensure the deployment helper reads only pinned offline companion files."""
        for name in ("sitecustomize.py", "scrcpygate_runtime.py"):
            self.assertEqual(runtime.payload(name, None), (runtime.BUNDLE / name).read_bytes())

    def test_bad_overlay_is_never_installed(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            args = SimpleNamespace(source=root, dest=root / "runtime")
            (root / "sitecustomize.py").write_bytes(b"wrong digest")
            with self.assertRaisesRegex(ValueError, "SHA-256"):
                runtime.prepare(args)
            self.assertFalse(args.dest.exists())

    def test_stop_refuses_unrelated_container(self):
        with tempfile.TemporaryDirectory() as folder:
            args = SimpleNamespace(dest=Path(folder), service="ALAS")
            (args.dest / "compose.runtime.json").touch()
            with patch.object(runtime, "read_config"), patch.object(runtime, "service_ids", return_value=[b"id"]), \
                    patch.object(runtime.subprocess, "check_output", return_value=b'[{"Mounts":[]}]'), \
                    patch.object(runtime.subprocess, "run") as run:
                with self.assertRaises(ValueError):
                    runtime.stop(args)
                run.assert_not_called()
