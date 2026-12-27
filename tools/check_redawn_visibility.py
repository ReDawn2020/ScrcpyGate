"""Offline ReDawn task catalog and revision checks. Uses only a disposable SQLite DB."""

import json
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from functools import partial
from pathlib import Path
from unittest.mock import patch

from fastapi import HTTPException

from app import alas, redawn, redawn_visibility as tasks, storage, storage_core, storage_schema


class RedawnVisibilityTests(unittest.TestCase):
    def setUp(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.multiple(storage_core, DATA_DIR=root, DB_PATH=root / "visibility.db"))
        with storage.db_connect() as conn:
            conn.execute("CREATE TABLE settings(key TEXT PRIMARY KEY,value TEXT NOT NULL)")
            storage_schema.create_users_table(conn)
            storage_schema.create_sessions_table(conn)
            conn.executemany("INSERT INTO users(username,password_hash,role,created_at) VALUES(?,'-',?,'now')",
                             [("alice", "user"), ("bob", "user"), ("root", "admin")])
            deadline = storage.now_ts() + 600
            conn.execute("INSERT INTO sessions(sid,username,csrf_token,created_at,expires_at,idle_expires_at,"
                         "absolute_expires_at) VALUES('test','root','-',0,?,?,?)", (deadline, deadline, deadline))
        self.visibility = partial(tasks.admin_visibility, "test")
        self.endpoint = {"mode": "redawn", "enabled": True, "token_set": True,
                         "base_url": "http://127.0.0.1:22267", "token": ""}
        self.enterContext(patch.object(alas, "_settings", return_value=self.endpoint))
        self.schema = {
            "menu": {"Tools": {"tasks": ["Main", "Alas"]}, "Events": {"tasks": ["Main", "FutureTask"]}},
            "args": {"Zed": {}, "Another": {}, "Main": {"internal": "not-public"}},
            "translations": {"Menu": {"Events": {"name": "活动"}}, "Task": {"FutureTask": {"name": "新任务"}}},
        }
        self.rpc = self.enterContext(patch.object(redawn, "rpc", return_value=self.schema))

    def rejected(self, status, func, *args, **kwargs):
        with self.assertRaises(HTTPException) as caught:
            func(*args, **kwargs)
        self.assertEqual(caught.exception.status_code, status)

    def test_projection_and_revalidation_at_save(self):
        data = self.visibility("")
        self.rpc.assert_called_once_with(self.endpoint["base_url"], "", "schema.get", {"language": "zh-CN"})
        groups = data["groups"]
        self.assertNotIn("not-public", json.dumps(data))
        self.assertEqual([g["id"] for g in groups], ["Tools", "Events", "_extra"])
        self.assertEqual(groups[1]["label"], "活动")
        self.assertEqual([item["label"] for item in groups[1]["items"]], ["新任务"])
        self.assertEqual([item["id"] for item in groups[2]["items"]], ["Another", "Zed"])
        del self.schema["menu"]["Events"]
        self.rejected(400, self.visibility, "", revision=data["revision"], rules={"FutureTask": True})
        self.assertEqual(self.rpc.call_count, 2)
        self.assertEqual(tasks.load_rules("alice").revision, "0:0")

    def test_history_and_socket_revision(self):
        initial = tasks.load_rules("alice")
        self.assertEqual(initial, tasks.default_rules())
        self.assertFalse(initial.visible("FutureTask"))
        self.assertFalse(initial.visible("main"))
        self.visibility("alice", revision="0:0", rules={"Main": False, "Alas": True, "Zed": True})
        self.assertFalse(tasks.revision_is_current("alice", initial.revision))
        self.assertTrue(tasks.revision_is_current("bob", initial.revision))
        personal = tasks.load_rules("alice")
        self.assertIn("Alas", personal.visible_keys)
        self.assertNotIn("Alas", personal.hidden_keys)
        self.assertIn("Main", personal.hidden_keys)
        self.visibility("", revision="0:0", rules={"FutureTask": True})
        self.assertFalse(tasks.revision_is_current("alice", personal.revision))
        self.rejected(409, self.visibility, "alice", revision=personal.revision, rules={})
        del self.schema["args"]["Zed"]
        reset = self.visibility("alice", revision="1:1", rules={})
        self.assertEqual(reset["revision"], "1:2")
        record = json.loads(storage.get_setting("redawn_task_rules:alice"))
        self.assertEqual(record, {"version": 1, "revision": 2, "rules": {"Zed": True}})
        self.assertNotIn("redawn_task_rules:alice", storage.get_settings())
        self.assertTrue(tasks.load_rules("alice").visible("FutureTask"))
        self.assertTrue(tasks.load_rules("alice").visible("Zed"))
        self.assertFalse(tasks.load_rules("bob").visible("Zed"))

    def test_concurrent_resets_have_only_one_winner(self):
        def save(_):
            try:
                return self.visibility("alice", revision="0:0", rules={})["revision"]
            except HTTPException as exc:
                return exc.status_code

        with ThreadPoolExecutor(max_workers=2) as pool:
            self.assertCountEqual(pool.map(save, range(2)), ["0:1", 409])

    def test_invalid_scope_or_json(self):
        for username in ("root", "unknown", " ", " alice"):
            self.rejected(400, self.visibility, username)
        for body in (b'{"revision":"0:0","rules":{}}', b'{"username":"","revision":"0:0","rules":null}',
                     b'{"username":"","revision":"0:0","rules":{"Main":1}}',
                     b'{"username":"","revision":"0:0","rules":{"Main":true,"Main":false}}',
                     b'{"username":"","revision":"0:0","rules":{"constructor":true}}'):
            self.rejected(400, tasks.parse_update, body)
        self.endpoint["mode"] = "gyre"
        self.rejected(503, self.visibility, "")
        self.rpc.assert_not_called()

    def test_failed_catalog_or_disappearing_user_does_not_write(self):
        for invalid in ({}, {"menu": {}, "args": {}}, {"menu": {}, "args": {"bad.id": {}}},
                        {"menu": {"Group": {"tasks": "Main"}}, "args": {"Main": {}}}):
            self.rpc.return_value = invalid
            self.rejected(502, self.visibility, "alice", revision="0:0", rules={})

        def drop_user(*args):
            with storage.db_connect() as conn:
                conn.execute("DELETE FROM users WHERE username='alice'")
            return self.schema

        self.rpc.side_effect = drop_user
        self.rejected(400, self.visibility, "alice", revision="0:0", rules={"Main": False})
        self.assertEqual(storage.get_setting("redawn_task_rules:alice"), "")

    def test_context_cannot_change_during_rpc(self):
        with patch.object(alas, "_settings", side_effect=[self.endpoint, dict(self.endpoint, enabled=False)]):
            self.rejected(409, self.visibility, "", revision="0:0", rules={})
        with storage.db_connect() as conn:
            conn.execute("DELETE FROM sessions")
        self.rejected(409, self.visibility, "", revision="0:0", rules={})
        self.assertEqual(storage.get_setting("redawn_task_rules:"), "")

    def test_malformed_storage_cannot_restore_access(self):
        storage.set_setting("redawn_task_rules:", '{"version":true,"revision":1,"rules":{}}')
        self.assertFalse(tasks.revision_is_current("bob", "1:0"))
        storage.set_setting("redawn_task_rules:", '{"version":1,"revision":1,"rules":{"Main":"false"}}')
        with self.assertRaises(ValueError):
            tasks.load_rules("bob")


if __name__ == "__main__":
    unittest.main()
