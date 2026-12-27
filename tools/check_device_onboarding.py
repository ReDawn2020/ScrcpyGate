"""Offline device onboarding regressions: python -m unittest tools.check_device_onboarding."""
import asyncio
import sqlite3
import tempfile
import unittest
from contextlib import closing
from pathlib import Path
from unittest.mock import patch

from fastapi import HTTPException

from app import storage, storage_schema
from app.adb_monitor import AdbDeviceMonitor
from app.device_labels import DEFAULT_DEVICE_LABEL
from app.devices import address_error, device_payload, normalize_address
from app.routers import admin_access as routes


class DeviceOnboarding(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        path = Path(self.enterContext(tempfile.TemporaryDirectory())) / 'test.db'

        def connect():
            db = sqlite3.connect(path)
            db.row_factory = sqlite3.Row
            return closing(db)

        self.enterContext(patch.object(storage, 'db_connect', connect))
        with connect() as db:
            storage_schema.create_base_schema(db)
            storage_schema.ensure_compatibility_schema(db)
            db.commit()
        self.enterContext(patch.object(storage, 'public_device_id', return_value='public-id'))
        self.enterContext(patch.object(routes.security, 'require_admin', return_value={'role': 'admin', 'username': 'root'}))
        self.enterContext(patch.object(routes.security, 'verify_csrf'))
        self.enterContext(patch.object(storage, 'set_permission'))
        self.enterContext(patch.object(routes, 'audit_request'))
        self.enterContext(patch.object(routes.manager, 'snapshot', return_value={}))
        self.monitor = AdbDeviceMonitor()
        self.monitor.autoconnect = self.monitor.codec_probe = False
        self.enterContext(patch.object(routes, 'adb_monitor', self.monitor))
        self.tcp = self.enterContext(patch('app.adb_monitor.socket.create_connection'))
        self.adb = self.enterContext(patch('app.adb_monitor.ADBManager')).return_value
        self.adb._run_adb_command.return_value = True, 'connected'
        self.adb.get_device_state.return_value = 'offline'

    async def save(self, **body):
        with patch.object(routes, 'parse_body', return_value=body):
            return await routes.admin_upsert_device(None)

    def test_addresses(self):
        for raw, target in [(' 192.0.2.10 ', '192.0.2.10:5555'), ('2001:db8::10', '[2001:db8::10]:5555'),
                            ('[2001:db8::10]:6000', '[2001:db8::10]:6000'), ('USB01', 'USB01'),
                            ('emulator-5554', 'emulator-5554'), ('example.test:6000', 'example.test:6000')]:
            self.assertEqual(normalize_address(raw), target)
            self.assertIsNone(address_error(raw))
        for invalid in ('', 'example.test', '192.0.2.105555', '[::1]:0', '[::1]:bad', 'host:65536'):
            self.assertIsNotNone(address_error(invalid))

    async def test_save_and_conflicts(self):
        self.adb.get_device_state.side_effect = ['offline', 'device']
        result = await self.save(address='2001:db8::10', name='')
        device_id = result['device_id']
        row, = result['devices']
        self.assertEqual(row['name'], '[2001:db8::10]:5555')
        self.assertEqual(row['address'], row['name'])
        self.assertEqual(row['adb_state'], 'online')
        public = device_payload(dict(storage.get_device(device_id)), include_address=False, public_id=True)
        self.assertEqual(public['name'], DEFAULT_DEVICE_LABEL)
        self.assertNotIn('address', public)
        other = storage.create_device('Other', 'USB01')
        for body in ({'address': row['address']}, {'device_id': other, 'address': '2001:db8::10'}):
            with self.assertRaises(HTTPException) as caught:
                await self.save(**body)
            self.assertEqual(caught.exception.status_code, 409)
        self.assertEqual(storage.get_device(other)['address'], 'USB01')
        self.adb.get_device_state.side_effect = None
        await self.save(device_id=device_id, name=row['name'], address=row['address'])
        self.assertEqual(storage.get_device(device_id)['name'], DEFAULT_DEVICE_LABEL)
        await self.save(device_id=other, enabled=False)
        self.assertEqual(self.monitor.snapshot(other)['state'], 'disabled')

    async def test_manual_only(self):
        device_id = storage.create_device('Test', '192.0.2.10:5555')
        await self.monitor.ensure_connected(dict(storage.get_device(device_id)), force=True)
        self.adb._run_adb_command.assert_not_called()
        self.adb.get_device_state.side_effect = ['offline', None, 'offline', 'device']
        self.adb._run_adb_command.side_effect = [(False, 'failed to authenticate'), (True, 'connected')]
        self.adb.get_devices.return_value = [{'id': '192.0.2.10:5555', 'state': 'unauthorized'}]
        self.assertEqual((await routes.admin_test_adb_device(device_id, None))['state'], 'unauthorized')
        self.assertTrue((await routes.admin_reconnect_adb_device(device_id, None))['ok'])
        self.assertEqual(self.adb._run_adb_command.call_count, 2)
        self.tcp.side_effect = OSError('offline')
        self.assertEqual((await self.monitor.reconnect_device(device_id))['state'], 'network_unreachable')
        self.adb.get_device_state.side_effect = None
        await self.monitor.reconnect_device(storage.create_device('USB', 'USB01'))
        self.assertEqual(self.adb._run_adb_command.call_count, 2)

    async def test_concurrent_create(self):
        results = await asyncio.gather(*(asyncio.to_thread(storage.create_device, 'Test', 'USB01') for _ in range(2)),
                                       return_exceptions=True)
        self.assertEqual(sum(isinstance(r, storage.DuplicateDeviceAddress) for r in results), 1)
        self.assertEqual(len(storage.list_all_devices()), 1)
