"""Pure protocol checks; no root, capture socket or physical encoder needed."""
import io
from pathlib import Path
import runpy
import socket
import sys
import types
import unittest

if sys.platform == 'win32':
    # Only SCM_RIGHTS capture uses fcntl. These tests never exercise that path.
    sys.modules.setdefault('fcntl', types.ModuleType('fcntl'))
MODULE = runpy.run_path(str(Path(__file__).with_name('video.py')))

class Reader:
    def __init__(self, data): self.data = io.BytesIO(data)
    def recv_into(self, view): return self.data.readinto(view)

class CodecProtocol(unittest.TestCase):
    def test_requests(self):
        for line, codec in [(b'FBV1 1280 30 2000000', 'h264'),
                            (b'FBV2 vp8 1280 30 2000000', 'vp8'),
                            (b'FBV2 vp9 1280 30 2000000', 'vp9')]:
            left, right = socket.socketpair()
            with left, right:
                right.sendall(line+bytes([10]))
                self.assertEqual(MODULE['request'](left), (codec,1280,720,30,2000000))
        left, right = socket.socketpair()
        with left, right:
            right.sendall(b'FBV2 av1 1280 30 2000000'+bytes([10]))
            with self.assertRaises(ValueError): MODULE['request'](left)

    def test_real_ivf(self):
        root = Path(__file__).resolve().parents[2] / 'server/internal/vpx/testdata'
        for codec in ('vp8','vp9'):
            frames = MODULE['ivf_units'](Reader((root/(codec+'.ivf')).read_bytes()), codec,64,36)
            values = [next(frames) for _ in range(12)]
            self.assertEqual(sum(key for key, _ in values),2)
            with self.assertRaises(EOFError): next(frames)
            with self.assertRaises(ValueError):
                next(MODULE['ivf_units'](Reader((root/(codec+'.ivf')).read_bytes()),codec,1280,720))

    def test_software_command_and_mpp_packet_compatibility(self):
        for codec, encoder in [('h264','libx264'),('vp8','libvpx'),('vp9','libvpx-vp9')]:
            args=MODULE['ffmpeg_command']('/usr/bin/ffmpeg',codec,640,360,30,2000000)
            self.assertIn(encoder,args)
            self.assertEqual(args[-1],'pipe:1')
        unit=bytes([0,0,0,1,0x67,1,0,0,0,1,0x68,2,0,0,0,1,0x65,3])
        packets=list(MODULE['packets'](unit,123))
        self.assertEqual(packets[0][0],1<<62)
        self.assertEqual(packets[1][0],(1<<61)|123)

if __name__=='__main__': unittest.main()
