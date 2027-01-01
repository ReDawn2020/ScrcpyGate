"""FB02 to Gate FBV1/H.264 or experimental FBV2/VP8/VP9."""
import argparse
import array
import ctypes as ct
import fcntl
import mmap
import os
from pathlib import Path
import re
import select
import signal
import socket
import stat
import struct
import subprocess
import threading
import time
from contextlib import contextmanager, suppress

WIDTH, HEIGHT = 1280, 720
HEADER = struct.Struct("!4s5I4Q")
CONFIG, KEY = 1 << 62, 1 << 61
LIMIT = threading.BoundedSemaphore(2)
STOP = threading.Event()


def peer_uid(sock):
    return struct.unpack("3i", sock.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12))[1]


def receive(sock, count):
    buf = bytearray(count)
    view = memoryview(buf)
    while view:
        n = sock.recv_into(view)
        if not n:
            raise EOFError
        view = view[n:]
    return buf


def slot(sock, marker):
    fds = array.array("i")
    try:
        data, rights, flags, _ = sock.recvmsg(1, socket.CMSG_SPACE(4), socket.MSG_CMSG_CLOEXEC)
        for level, kind, payload in rights:
            if level == socket.SOL_SOCKET and kind == socket.SCM_RIGHTS:
                fds.frombytes(payload)
        if not data and not fds:
            raise EOFError
        if data != bytes([marker]) or flags & socket.MSG_CTRUNC or len(fds) != 1:
            raise ValueError("invalid slot")
        fd = fds[0]
        # Require SEAL, SHRINK, GROW and FUTURE_WRITE before mapping a producer slot.
        if fcntl.fcntl(fd, fcntl.F_GET_SEALS) & 0x17 != 0x17 or os.fstat(fd).st_size != WIDTH * HEIGHT * 4:
            raise ValueError("invalid shared memory")
        return mmap.mmap(fd, 0, flags=mmap.MAP_SHARED, prot=mmap.PROT_READ)
    finally:
        for fd in fds:
            os.close(fd)


def capture(path):
    with socket.socket(socket.AF_UNIX) as sock:
        sock.settimeout(1.5)
        sock.connect(path)
        if peer_uid(sock) != 0:
            raise ValueError("untrusted capture service")
        slots = [slot(sock, 1), None]
        last = 0
        try:
            while True:
                sock.sendall(b"\x04")
                magic, w, h, mode, stride, flags, seq, *_ = HEADER.unpack(receive(sock, HEADER.size))
                idx = (flags >> 1) & 1
                if (magic != b"FB02" or (w, h) != (WIDTH, HEIGHT) or mode != 3 or
                        stride < w * 4 or flags > 15 or (idx and flags & 8) or seq < last):
                    raise ValueError("invalid FB02 header")
                last = seq
                if flags & 8 and slots[1] is not None:
                    slots[1].close()
                    slots[1] = None
                if flags & 4:
                    if slots[idx] is not None:
                        slots[idx].close()
                    slots[idx] = slot(sock, 2)
                if slots[idx] is None:
                    raise ValueError("missing FB02 slot")
                # Release the producer before scaling, encoding or downstream I/O.
                rgb = slots[idx][:w * h * 3 + 64]
                sock.sendall(b"\x05")
                yield rgb
        finally:
            for item in slots:
                if item is not None:
                    item.close()
            with suppress(OSError):
                sock.sendall(b"\0")


def continuous_capture(path):
    """Keep the encoder and FBV1 client while an app hands off its FB02 listener."""
    live = False
    deadline = None
    while True:
        try:
            for rgb in capture(path):
                live = True
                deadline = None
                yield rgb
            return
        except (EOFError, BrokenPipeError, ConnectionResetError, ConnectionRefusedError,
                FileNotFoundError, TimeoutError):
            # Never relax peer, descriptor, seal or frame validation on reconnect.
            now = time.monotonic()
            if not live or (deadline is not None and now >= deadline):
                raise
            if deadline is None:
                deadline = now + 2
            if STOP.wait(0.05):
                return


@contextmanager
def scaler(w, h):
    if (w, h) == (WIDTH, HEIGHT):
        yield lambda rgb: memoryview(rgb)[:w * h * 3]
        return
    lib = ct.CDLL("libswscale.so.6")
    ptr, integer = ct.c_void_p, ct.c_int
    lib.sws_getContext.argtypes = [integer] * 7 + [ptr] * 3
    lib.sws_getContext.restype = ptr
    lib.sws_scale.argtypes = [ptr, ptr, ptr, integer, integer, ptr, ptr]
    lib.sws_freeContext.argtypes = [ptr]
    lib.sws_freeContext.restype = None
    # AV_PIX_FMT_RGB24 = 2, SWS_BILINEAR = 2. Pad both buffers for SIMD reads.
    ctx = lib.sws_getContext(WIDTH, HEIGHT, 2, w, h, 2, 2, None, None, None)
    if not ctx:
        raise ValueError("scaler setup failed")
    try:
        output = bytearray(w * h * 3 + 64)
        dest = (ptr * 4)(ct.addressof(ct.c_char.from_buffer(output)))
        src_stride, dst_stride = (integer * 4)(WIDTH * 3), (integer * 4)(w * 3)

        def resize(rgb):
            src = (ct.c_char_p * 4)(rgb)
            if lib.sws_scale(ctx, src, src_stride, 0, HEIGHT, dest, dst_stride) != h:
                raise ValueError("scaling failed")
            return memoryview(output)[:w * h * 3]

        yield resize
    finally:
        lib.sws_freeContext(ctx)


@contextmanager
def encoder(command):
    # A socket pair lets both the input and output have bounded I/O times.
    io, child = socket.socketpair()
    with io, child:
        io.settimeout(2)
        proc = subprocess.Popen(command, stdin=child, stdout=child)
        child.close()
        try:
            yield io
        finally:
            io.close()
            try:
                proc.wait(timeout=0.25)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def packets(unit, pts):
    starts = [m.end() for m in re.finditer(b"\0\0\1", unit)]
    if not starts or starts[-1] == len(unit):
        raise ValueError("bad Annex B")
    types = [unit[i] & 31 for i in starts]
    if 5 not in types:
        if 1 not in types:
            raise ValueError("missing slice")
        yield pts, unit
        return
    # MPP emits SPS, PPS, optional SEI, then the IDR slices.
    prefix = 3 if types[:3] == [9, 7, 8] else 2
    if types[:2] != [7, 8] and prefix != 3:
        raise ValueError("missing SPS/PPS")
    if len(starts) <= prefix:
        raise ValueError("missing IDR")
    cut = starts[prefix] - 3
    if unit[cut - 1] == 0:
        cut -= 1
    yield CONFIG, unit[:cut]
    yield KEY | pts, unit[cut:]


def request(client):
    line = bytearray()
    deadline = time.monotonic() + 2
    while len(line) < 48 and not line.endswith(b"\n"):
        client.settimeout(deadline - time.monotonic())
        line.extend(receive(client, 1))
    match = re.fullmatch(rb"FBV1 ([0-9]+) ([0-9]+) ([0-9]+)\n", line)
    codec = 'h264'
    if not match:
        match = re.fullmatch(rb"FBV2 (vp8|vp9) ([0-9]+) ([0-9]+) ([0-9]+)\n", line)
        if match:
            codec = match[1].decode()
    if not match:
        raise ValueError("invalid request")
    w, fps, bitrate = map(int, match.groups()[-3:])
    if not (114 <= w <= WIDTH and 1 <= fps <= 30 and 10000 <= bitrate <= 100000000):
        raise ValueError("unsupported video options")
    w &= ~1
    h = 2 * round(w * HEIGHT / WIDTH / 2)
    client.settimeout(2)
    return codec, w, h, fps, bitrate


def ffmpeg_command(executable, codec, w, h, fps, bitrate):
    command = [executable, '-hide_banner', '-loglevel', 'error', '-nostdin',
               '-f', 'rawvideo', '-pix_fmt', 'rgb24', '-s', f'{WIDTH}x{HEIGHT}',
               '-r', str(fps), '-probesize', '32', '-analyzeduration', '0', '-i', 'pipe:0',
               '-an', '-vf', f'scale={w}:{h}:flags=fast_bilinear,format=yuv420p',
               '-threads', '2', '-b:v', str(bitrate), '-g', str(max(1, fps // 2))]
    if codec == 'h264':
        command += ['-c:v', 'libx264', '-preset', 'ultrafast', '-tune', 'zerolatency',
                    '-bf', '0', '-x264-params', 'aud=1:repeat-headers=1:scenecut=0', '-f', 'h264']
    else:
        command += ['-c:v', 'libvpx-vp9' if codec == 'vp9' else 'libvpx',
                    '-deadline', 'realtime', '-cpu-used', '8', '-lag-in-frames', '0',
                    '-auto-alt-ref', '0', '-error-resilient', '1']
        if codec == 'vp9':
            command += ['-row-mt', '1']
        command += ['-f', 'ivf']
    return command + ['-flush_packets', '1', 'pipe:1']


def ivf_units(io, codec, w, h):
    header = receive(io, 32)
    magic = b'VP80' if codec == 'vp8' else b'VP90'
    if (header[:8] != b'DKIF\0\0\x20\0' or header[8:12] != magic or
            struct.unpack_from('<HH', header, 12) != (w, h)):
        raise ValueError('invalid IVF header')
    while True:
        size, _ = struct.unpack('<IQ', receive(io, 12))
        if not 0 < size <= 8 << 20:
            raise ValueError('invalid IVF frame size')
        unit = receive(io, size)
        # Profile 0 only, no show-existing frames (auto-alt-ref is disabled).
        if codec == 'vp8':
            key = not unit[0] & 1
            if len(unit) < 3 or (key and (len(unit) < 10 or unit[3:6] != b'\x9d\x01\x2a' or
                    (int.from_bytes(unit[6:8], 'little') & 0x3fff,
                     int.from_bytes(unit[8:10], 'little') & 0x3fff) != (w, h))):
                raise ValueError('invalid VP8 frame')
        else:
            if unit[0] & 0xf8 != 0x80:
                raise ValueError('invalid VP9 profile/frame')
            key = not unit[0] & 4
            if key and (len(unit) < 9 or unit[1:4] != b'\x49\x83\x42'):
                raise ValueError('invalid VP9 keyframe')
        yield key, unit


def annexb_units(io):
    aud, buffer = b'\0\0\0\1\x09', bytearray()
    while True:
        chunk = io.recv(65536)
        if not chunk:
            if buffer:
                yield buffer
            return
        buffer.extend(chunk)
        if len(buffer) > 8 << 20 or (len(buffer) >= 5 and not buffer.startswith(aud)):
            raise ValueError('invalid H.264 access unit')
        while True:
            end = buffer.find(aud, len(aud))
            if end < 0:
                break
            yield bytes(buffer[:end])
            del buffer[:end]


def stream_ffmpeg(client, args, codec, w, h, fps, bitrate):
    if not args.ffmpeg:
        raise ValueError('VP8/VP9 or software H.264 requires --ffmpeg /absolute/path')
    command = ffmpeg_command(args.ffmpeg, codec, w, h, fps, bitrate)
    done = threading.Event()
    with encoder(command) as io:
        def produce():
            frames = continuous_capture(args.capture)
            try:
                due = time.monotonic()
                for rgb in frames:
                    if done.is_set() or STOP.is_set():
                        break
                    io.sendall(memoryview(rgb)[:WIDTH * HEIGHT * 3])
                    due = max(due, time.monotonic()) + 1 / fps
                    if done.wait(max(0, due - time.monotonic())):
                        break
            except (OSError, EOFError, ValueError):
                pass
            finally:
                frames.close()
                done.set()
                with suppress(OSError):
                    io.shutdown(socket.SHUT_RDWR)

        def control():
            try:
                while not done.is_set() and not STOP.is_set():
                    ready, _, _ = select.select([client], [], [], 0.25)
                    if ready:
                        data = client.recv(256)
                        if not data or data.strip(b'K'):
                            break
                        # A fixed half-second GOP bounds keyframe recovery.
            except OSError:
                pass
            finally:
                done.set()
                with suppress(OSError):
                    io.shutdown(socket.SHUT_RDWR)

        threads = [threading.Thread(target=produce), threading.Thread(target=control)]
        for thread in threads:
            thread.start()
        try:
            magic = 0x80000000 if codec == 'h264' else int.from_bytes(b'VP80' if codec == 'vp8' else b'VP90', 'big')
            client.sendall(struct.pack('!III', magic, w, h))
            units = ((None, unit) for unit in annexb_units(io)) if codec == 'h264' else ivf_units(io, codec, w, h)
            for index, (key, unit) in enumerate(units):
                pts = index * 1_000_000 // fps
                for flags, payload in packets(unit, pts) if codec == 'h264' else [(pts | (KEY if key else 0), unit)]:
                    client.sendall(struct.pack('!QI', flags, len(payload)))
                    client.sendall(payload)
        finally:
            done.set()
            with suppress(OSError):
                io.shutdown(socket.SHUT_RDWR)
            for thread in threads:
                thread.join(timeout=2)


def stream(client, args):
    codec, w, h, fps, bitrate = request(client)
    if codec != 'h264' or not args.encoder:
        return stream_ffmpeg(client, args, codec, w, h, fps, bitrate)
    command = [args.encoder, *map(str, (w, h, fps, bitrate))]
    frames = continuous_capture(args.capture)
    try:
        with scaler(w, h) as resize:
            first = True
            while not STOP.is_set():
                with encoder(command) as io:
                    started = due = time.monotonic()
                    pending = False
                    while not STOP.is_set():
                        ready, _, _ = select.select([client], [], [], max(0, due - time.monotonic()))
                        if ready:
                            data = client.recv(256)
                            if not data or data.strip(b"K"):
                                return
                            # Keep one pending request, including during the cooldown.
                            pending = True
                            if STOP.wait(max(0, due - time.monotonic())):
                                return
                        now = time.monotonic()
                        if pending and now - started >= 0.35:
                            break
                        due = max(now, due) + 1 / fps
                        frame = next(frames, None)
                        if frame is None:
                            return
                        io.sendall(resize(frame))
                        length, = struct.unpack("!I", receive(io, 4))
                        if not 0 < length <= 8 << 20:
                            raise ValueError("bad access unit size")
                        unit = receive(io, length)
                        if first:
                            client.sendall(struct.pack("!III", 0x80000000, w, h))
                            first = False
                        for flags, payload in packets(unit, int(now * 1_000_000)):
                            client.sendall(struct.pack("!QI", flags, len(payload)))
                            client.sendall(payload)
                            if flags & KEY:
                                pending = False
    finally:
        frames.close()


def handle(client, args):
    try:
        with client:
            stream(client, args)
    except (EOFError, OSError, ValueError):
        pass
    finally:
        LIMIT.release()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--capture", required=True)
    parser.add_argument("--encoder", help="Absolute MPP H.264 encoder path (RK3588)")
    parser.add_argument("--ffmpeg", help="Absolute FFmpeg path with libvpx/libvpx-vp9; also libx264 for software H.264")
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--uid", type=int, default=100)
    args = parser.parse_args()
    if not args.encoder and not args.ffmpeg:
        parser.error('requires --encoder or --ffmpeg')
    for executable in (args.encoder, args.ffmpeg):
        if executable:
            binary = Path(executable)
            info = binary.stat()
            if not binary.is_absolute() or not binary.is_file() or info.st_uid or info.st_mode & 0o022:
                parser.error('encoder executables must be absolute, root-owned and not writable by other users')
    path = args.output
    parent = path.parent.stat()
    if (os.geteuid() != 0 or args.uid <= 0 or path.parent.is_symlink() or parent.st_uid
            or parent.st_mode & 0o022 or path.resolve() == Path(args.capture).resolve()):
        parser.error("require root, non-root client UID and a dedicated protected socket path")
    os.umask(0o077)
    signal.signal(signal.SIGTERM, lambda *_: STOP.set())
    with socket.socket(socket.AF_UNIX) as listener:
        if path.exists() and stat.S_ISSOCK(path.lstat().st_mode):
            path.unlink()
        listener.bind(str(path))
        try:
            os.chown(path, args.uid, -1)
            os.chmod(path, 0o600)
            listener.listen(4)
            listener.settimeout(0.25)
            while not STOP.is_set():
                try:
                    client, _ = listener.accept()
                except socket.timeout:
                    continue
                if peer_uid(client) != args.uid or not LIMIT.acquire(blocking=False):
                    client.close()
                    continue
                threading.Thread(target=handle, args=(client, args)).start()
        finally:
            STOP.set()
            path.unlink(missing_ok=True)


if __name__ == "__main__":
    main()
