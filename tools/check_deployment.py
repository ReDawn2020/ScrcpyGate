"""Exercise deployment checks without the operator database or shell environment."""
from contextlib import closing
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest

from app.config import secret_value
from unittest.mock import patch


# Preserve Winsock and the Python user site without inheriting operator settings.
CHILD_ENV = {k: os.environ[k] for k in ("SYSTEMROOT", "APPDATA") if os.name == "nt" and k in os.environ}


class DeploymentTests(unittest.TestCase):
    def check_config(self, **env):
        with tempfile.TemporaryDirectory() as directory:
            result = subprocess.run(
                [sys.executable, "-m", "app.deployment", "check"],
                env={**CHILD_ENV, "PYTHONIOENCODING": "utf-8", "WEB_SCRCPY_DATA_DIR": directory, **env},
                encoding="utf-8", capture_output=True, check=False,
            )
            self.assertEqual(list(Path(directory).iterdir()), [])
            return result

    def test_reject_invalid(self):
        for key, value in (
            ("SESSION_COOKIE_SECURE", "treu"), ("LOG_FILE_ENABLED", "treu"),
            ("SESSION_IDLE_HOURS", "0"), ("REMEMBER_ADMIN_DAYS", "91"),
            ("LOGIN_RATE_LIMIT_MAX", "-1"), ("MAX_SESSIONS_PER_USER", "bad"),
            ("VIDEO_QUEUE_SOFT_LIMIT", "24"), ("PUBLIC_BASE_URL", "https://host:invalid"),
        ):
            with self.subTest(key=key):
                result = self.check_config(**{key: value})
                self.assertEqual(result.returncode, 1)
                self.assertNotIn("treu", result.stderr)

    def test_proxy(self):
        for network in ("*", "0.0.0.0/0", "::/0", "10.1.1.1,broken"):
            self.assertEqual(self.check_config(TRUST_PROXY="true", TRUSTED_PROXY_IPS=network).returncode, 1)
        result = self.check_config(TRUST_PROXY="on", TRUSTED_PROXY_IPS="10.0.0.2,::1",
                                   PUBLIC_BASE_URL="https://example.com")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("SESSION_COOKIE_SECURE ON", result.stdout)

    def test_bridge_proxy(self):
        from app import deployment, security

        base = dict(SCRCPYGATE_COMPOSE_DEFAULTS="true", SCRCPYGATE_BRIDGE_BIND="127.0.0.1",
                    PUBLIC_BASE_URL="https://example.org")
        route = "eth0 00000000 010012AC 0003 0 0 0 00000000"
        with patch.dict(os.environ, base, clear=True), patch.object(Path, "read_text", return_value=route):
            deployment._environment()
            self.assertEqual(os.environ["TRUST_PROXY"], "true")
            self.assertTrue(security.is_trusted_proxy("172.18.0.1"))
            self.assertFalse(security.is_trusted_proxy("172.18.0.2"))
        for overrides in ({"SCRCPYGATE_COMPOSE_DEFAULTS": "false"}, {"SCRCPYGATE_BRIDGE_BIND": ""},
                          {"SCRCPYGATE_BRIDGE_BIND": "0.0.0.0"}, {"PUBLIC_BASE_URL": "http://127.0.0.1:5000"},
                          {"PUBLIC_BASE_URL": ""}, {"TRUST_PROXY": "false"}, {"TRUSTED_PROXY_IPS": "127.0.0.1,::1"},
                          {"SCRCPYGATE_COMPOSE_TRUST_PROXY": "set:false"}):
            with self.subTest(overrides=overrides), patch.dict(os.environ, base | overrides, clear=True), \
                    patch.object(Path, "read_text", return_value=route) as read:
                deployment._environment()
                read.assert_not_called()
                self.assertNotEqual(os.getenv("TRUST_PROXY"), "true")
                self.assertEqual(os.getenv("TRUSTED_PROXY_IPS"), overrides.get("TRUSTED_PROXY_IPS"))
        for bad in ("", "eth0 00000000 XXXXXXXX 0003", "eth0 00000000 010012AC 0001",
                    "eth0 000012AC 010012AC 0003", "eth0 00000000 08080808 0003"):
            self.assertFalse(deployment._bridge_gateway(bad))

    def test_file_secrets(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "key"
            path.write_text("private-test-value\n", encoding="utf-8")
            with patch.dict(os.environ, {"GEO_LICENSE_KEY_FILE": str(path)}, clear=True):
                self.assertEqual(secret_value("GEO_LICENSE_KEY"), "private-test-value")
            result = self.check_config(GEO_LICENSE_KEY_FILE=str(path), GEO_LICENSE_KEY="private-test-value")
            self.assertEqual(result.returncode, 1)
            self.assertNotIn("private-test-value", result.stderr + result.stdout)

    def test_example(self):
        result = self.check_config(SCRCPYGATE_CONFIG_FILE="config.example.yaml", SESSION_MAX_DAYS="5")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("YAML → ENV SESSION_MAX_DAYS", result.stdout)

    def test_credential_rotation(self):
        from app import alas_secrets as keys

        old, current = "1a" * 32, "2b" * 32
        with patch.dict(os.environ, {keys.TOKEN_KEY_ENV: old}, clear=True):
            native = keys.encrypt_token(" sample-native ")
            push = keys.encrypt_push_config("sample-push")

        with tempfile.TemporaryDirectory() as directory:
            env = {**CHILD_ENV, "WEB_SCRCPY_DATA_DIR": directory, "PYTHONIOENCODING": "utf-8",
                   keys.TOKEN_KEY_ENV: current, keys.TOKEN_PREVIOUS_KEY_ENV: old}
            database = Path(directory) / "webscrcpy.db"
            import_file = Path(directory) / ".env"
            original = b"FIXED_DEVICE=demo-device\nRETIRED_TOKEN=sample-unused\n"
            import_file.write_bytes(original)

            def cli(*args, expected=0):
                result = subprocess.run([sys.executable, "-m", "app.cli", *args], env=env,
                                        encoding="utf-8", capture_output=True, check=False)
                for secret in (old, current, native, push, "sample-"):
                    self.assertNotIn(secret, result.stdout + result.stderr)
                self.assertEqual(result.returncode, expected, result.stderr)
                out = json.loads(result.stdout)
                self.assertFalse(any(k.startswith("legacy_env") for k in out))
                return out

            self.assertFalse(cli("alas-token-status", "--check", expected=1)["ok"])
            self.assertFalse(database.exists())
            self.assertEqual(cli("migrate-alas-token")["state"], "empty")
            with closing(sqlite3.connect(database)) as db:
                def settings():
                    return dict(db.execute("SELECT key,value FROM settings"))

                self.assertNotIn("alas_token", settings())
                self.assertNotIn("alas_mode", settings())
                self.assertNotIn(keys.REDAWN_PASSWORD_SETTING, settings())
                self.assertEqual(db.execute("SELECT id FROM devices").fetchall(), [("demo-device",)])
                with db:
                    db.execute("DELETE FROM devices")
                    db.executemany("INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)", [
                        ("alas_token", "sample-retired"), (keys.REDAWN_PASSWORD_SETTING, native),
                        ("push_onepush_config", "p1:invalid"),
                    ])
                self.assertEqual(cli("migrate-alas-token", expected=1)["state"], "push_unreadable")
                self.assertEqual(settings()[keys.REDAWN_PASSWORD_SETTING], native)
                with db:
                    db.execute("UPDATE settings SET value=? WHERE key='push_onepush_config'", (push,))
                before = settings()
                status = cli("alas-token-status", "--check")
                self.assertTrue(status["needs_rotation"])
                self.assertEqual((status["key_source"], status["format"]), ("previous", "v1"))
                self.assertEqual(settings(), before)
                self.assertFalse(cli("migrate-alas-token")["needs_rotation"])
                env.pop(keys.TOKEN_PREVIOUS_KEY_ENV)
                self.assertEqual(cli("alas-token-status", "--check")["state"], "current")
                after = settings()
                self.assertEqual(after["alas_token"], "sample-retired")
                self.assertNotIn("alas_mode", after)
                self.assertEqual(db.execute("SELECT id FROM devices").fetchall(), [])
                self.assertEqual(import_file.read_bytes(), original)
                with patch.dict(os.environ, env, clear=True):
                    self.assertEqual(keys.decrypt_token(after[keys.REDAWN_PASSWORD_SETTING])[0], " sample-native ")
                    self.assertEqual(keys.decrypt_push_config(after["push_onepush_config"]), "sample-push")
                env.pop(keys.TOKEN_KEY_ENV)
                self.assertFalse(cli("generate-alas-key", expected=1)["ok"])
                self.assertFalse((Path(directory) / keys.TOKEN_KEY_FILE_NAME).exists())
                self.assertEqual(settings(), after)

    def test_session_policy(self):
        with tempfile.TemporaryDirectory() as directory:
            subprocess.run([sys.executable, "-c", """
import secrets
from app import deployment, runtime_settings as rt, storage
deployment.prepare()
storage.init_db()
storage.upsert_user('admin', secrets.token_urlsafe(22), 'admin')
storage.upsert_user('viewer', secrets.token_urlsafe(22), 'user')
rt.install({})
first = storage.create_session('admin', remember=True)
assert first['expires_at'] - first['created_at'] == 2 * 86400
regular = storage.create_session('viewer', remember=True)
assert regular['expires_at'] - regular['created_at'] == 9 * 86400
rt.install({'REMEMBER_ENABLED': False, 'MAX_SESSIONS_PER_USER': 1})
session = storage.create_session('admin', remember=True)
assert session['expires_at'] - session['created_at'] == 3 * 3600
assert storage.get_session(first['sid']) is None
assert storage.get_session(regular['sid']) is not None
rt.install({'SESSION_IDLE_HOURS': 72, 'SESSION_MAX_DAYS': 1})
short = storage.create_session('admin')
assert short['expires_at'] - short['created_at'] == 86400
assert storage.renew_session(short['sid'])['expires_at'] == short['absolute_expires_at']
"""], check=True, env={**CHILD_ENV, "WEB_SCRCPY_DATA_DIR": directory, "REMEMBER_ADMIN_DAYS": "2",
                       "REMEMBER_USER_DAYS": "9", "SESSION_IDLE_HOURS": "3"})
