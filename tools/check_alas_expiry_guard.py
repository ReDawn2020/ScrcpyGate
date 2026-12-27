"""Check local account revocation independently of ReDawnUI instance control."""

import asyncio
from contextlib import closing
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import patch

from fastapi import FastAPI, WebSocket, WebSocketDisconnect
from fastapi.testclient import TestClient

from app import alas, runtime, security, storage, storage_schema
from app.account_access import UserConnectionRegistry, revoke_expired_user_connections
from app.routers import admin_access
from app.routers.alas import router as alas_router


class AccountExpiryTests(unittest.TestCase):
    now = 1_775_000_000

    def setUp(self):
        directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        database = directory / "test.db"

        def connect(readonly=False):
            db = sqlite3.connect(database.as_uri() + "?mode=ro" if readonly else database, uri=readonly)
            db.row_factory = sqlite3.Row
            db.execute("PRAGMA foreign_keys=ON")
            return closing(db)

        self.enterContext(patch.object(storage, "db_connect", connect))
        self.enterContext(patch.object(storage, "readonly_db_connect", lambda: connect(readonly=True)))
        self.enterContext(patch.object(storage, "now_ts", lambda: self.now))
        with connect() as db:
            storage_schema.create_base_schema(db)
            storage_schema.ensure_compatibility_schema(db)
            storage._migrate_audit_log(db)
            db.commit()
        self.device = storage.create_device("Lab Android", "test-android")
        self.add_user("expired", expires=self.now)
        self.add_user("unbound-admin", role="admin")
        self.bind("expired")
        storage.set_settings({"alas_mode": "redawn", "alas_redawn_ready": "true", "alas_enabled": "true"})
        self.status = self.enterContext(patch.object(alas, "status_for_config"))
        self.control = self.enterContext(patch.object(
            alas, "control_for_config", return_value={"ok": True, "action": "stop"},
        ))

    def add_user(self, username, *, role="user", expires=None):
        with storage.db_connect() as db:
            db.execute(
                "INSERT INTO users(username,password_hash,role,created_at,enabled,expires_at,must_change_password)"
                " VALUES(?,'-',?,'now',1,?,0)",
                (username, role, expires),
            )
            db.commit()

    def bind(self, user):
        storage.set_permission(user, self.device, True, False)
        storage.upsert_user_alas_binding(user, "alpha", True, False, device_id=self.device)

    def revoke(self, sid=None):
        closed = []

        class VideoSocket:
            async def close(self, *, code, reason):
                closed.append((code, reason))

        async def expire():
            registry = UserConnectionRegistry()
            await registry.register("expired", VideoSocket(), sid)
            return await revoke_expired_user_connections(runtime.revoke_expired_access_with_audit, registry=registry)

        self.assertEqual(asyncio.run(expire()), 1)
        self.assertEqual(closed, [(4403, "account expired")])
        self.status.assert_not_called()
        self.control.assert_not_called()

    def test_expiry_clears_lock_and_keeps_login_without_controlling_instance(self):
        login = storage.create_session("expired")
        with storage.db_connect() as db:
            db.execute(
                "INSERT INTO control_locks(device_id,username,client_id,acquired_at,expires_at) VALUES(?,?,?,?,?)",
                (self.device, "expired", "video", self.now, self.now + 90),
            )
            db.commit()
        self.revoke(login["sid"])
        self.assertTrue(storage.get_session(login["sid"]))
        with storage.db_connect() as db:
            self.assertIsNone(db.execute("SELECT 1 FROM control_locks WHERE device_id=?", (self.device,)).fetchone())
        self.assertEqual(storage.recent_audit()[0]["action"], "account_expired")

    def test_disabled_account_also_loses_login(self):
        login = storage.create_session("expired")
        with storage.db_connect() as db:
            db.execute("UPDATE users SET enabled=0, expires_at=NULL WHERE username='expired'")
            db.commit()
        self.revoke(login["sid"])
        with storage.db_connect() as db:
            self.assertIsNone(db.execute("SELECT 1 FROM sessions WHERE username='expired'").fetchone())
        self.assertEqual(storage.recent_audit()[0]["action"], "account_expired")

    def test_audit_exception_does_not_skip_revoking_existing_connections(self):
        with (patch.object(storage, "record_audit_event", side_effect=sqlite3.OperationalError("fixture")),
              self.assertLogs("webscrcpy.main", level="ERROR")):
            self.revoke()

    def test_admin_disables_and_closes_before_optional_qq_sync(self):
        app = FastAPI()
        registry = UserConnectionRegistry()
        runtime.install_runtime(app)
        app.include_router(admin_access.router)
        sockets = []
        admin_session = storage.create_session("unbound-admin")

        @app.websocket("/fixture-video")
        async def video(websocket: WebSocket):
            sockets.append(websocket)
            await registry.register("expired", websocket)
            await websocket.accept()
            try:
                await websocket.receive_text()
            except WebSocketDisconnect:
                pass
            finally:
                await registry.unregister("expired", websocket)

        sync_result = {"status": "error", "reason": "fixture_runtime_unavailable"}

        def optional_sync(username):
            self.assertEqual(username, "expired")
            self.assertEqual(sockets[0].application_state.name, "DISCONNECTED")
            return sync_result

        with (patch.object(admin_access, "account_connections", registry),
              patch.object(admin_access, "sync_user_bindings", side_effect=optional_sync),
              TestClient(app, base_url="https://testserver") as client):
            client.cookies.set(security.session_cookie_name(), admin_session["sid"])
            with client.websocket_connect("/fixture-video") as ws:
                result = client.put("/api/admin/users", json={
                    "username": "expired", "enabled": False, "qq": "12345",
                }, headers={"X-CSRF-Token": admin_session["csrf_token"]})
                self.assertEqual(result.status_code, 200, result.text)
                self.assertEqual(result.json()["push_setup"], sync_result)
                close = ws.receive()
                self.assertEqual((close["code"], close["reason"]), (4403, "account expired"))
        self.status.assert_not_called()
        self.control.assert_not_called()

    def manual_stop(self, session):
        app = FastAPI()
        runtime.install_runtime(app)
        app.include_router(alas_router)
        with TestClient(app, base_url="https://testserver") as client:
            client.cookies.set(security.session_cookie_name(), session["sid"])
            return client.post(
                "/api/alas/toggle",
                json={"config_name": "alpha", "action": "stop"},
                headers={"X-CSRF-Token": session["csrf_token"]},
            )

    def test_expired_session_cannot_issue_manual_stop(self):
        session = storage.create_session("expired")
        self.revoke(session["sid"])
        response = self.manual_stop(session)
        self.assertEqual(response.status_code, 403, response.text)
        self.control.assert_not_called()

    def test_manual_stop_is_not_blocked_by_sharing(self):
        self.add_user("operator")
        self.bind("operator")
        self.add_user("keeper")
        self.bind("keeper")
        response = self.manual_stop(storage.create_session("operator"))
        self.assertEqual(response.status_code, 200, response.text)
        self.assertTrue(response.json()["ok"])
        self.control.assert_called_once_with("stop", "alpha")
