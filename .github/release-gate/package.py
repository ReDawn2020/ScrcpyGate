"""从指定的干净源码树打包，核对跨平台程序、清单和启动文件。"""
import hashlib
import io
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import zipfile

VERSION = "2.11.1-redawngate.20261230.5"
SOURCE = "bcab0cfbed4b4e8741461ef1c0b8856009b87ce8"
OUT = Path(os.environ["RUNNER_TEMP"]) / "launchers"
BIN = Path(os.environ["RUNNER_TEMP"]) / "compiled"
LINUX = """#!/bin/sh
set -eu
cd "$(dirname "$0")"
export SCRCPYGATE_ROOT="$PWD"
export WEB_SCRCPY_DATA_DIR="${WEB_SCRCPY_DATA_DIR:-$PWD/preview-data}"
export WEB_SCRCPY_INTERNAL_BIND="${WEB_SCRCPY_INTERNAL_BIND:-127.0.0.1}"
export WEB_SCRCPY_INTERNAL_PORT="${WEB_SCRCPY_INTERNAL_PORT:-15000}"
export SG_RTC_BRIDGE="$PWD/bin/sg-bridge"
export SG_RTC_UDP_PORT="${SG_RTC_UDP_PORT:-15001}"
export SESSION_COOKIE_SECURE="${SESSION_COOKIE_SECURE:-false}"
umask 077
echo "ReDawnGate: http://$WEB_SCRCPY_INTERNAL_BIND:$WEB_SCRCPY_INTERNAL_PORT/login"
exec "$PWD/bin/scrcpygate" serve
"""


def output(*args, **kw):
    return subprocess.check_output(args, text=True, **kw).strip()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def build():
    assert output("git", "rev-parse", "HEAD") == SOURCE and not output("git", "status", "--porcelain")
    BIN.mkdir()
    licenses = {"licenses/Go": (Path(output("go", "env", "GOROOT")) / "LICENSE").read_bytes()}
    cache = Path(output("go", "env", "GOMODCACHE"))
    for system in ("linux", "windows"):
        for arch in ("amd64", "arm64"):
            env = dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED="0")
            for module, entry, kind in (("server", "./cmd/scrcpygate", "gate"), ("rtc", ".", "rtc")):
                path = BIN / f"{system}-{arch}-{kind}"
                print("构建", path.name, flush=True)
                subprocess.run(["go", "-C", module, "build", "-trimpath", "-mod=readonly", "-ldflags",
                                "-s -w", "-o", str(path), entry], env=env, check=True)
                info = output("go", "version", "-m", str(path))
                for flag in (f"GOOS={system}", f"GOARCH={arch}", "vcs.revision=" + SOURCE, "vcs.modified=false"):
                    assert flag in info, flag
                fmt = "{{with .Module}}{{if not .Main}}{{.Dir}}{{end}}{{end}}"
                dirs = output("go", "-C", module, "list", "-mod=readonly", "-deps", "-f", fmt, entry, env=env)
                for raw in set(dirs.splitlines()) - {""}:
                    folder = Path(raw)
                    label = "_".join(folder.relative_to(cache).parts)
                    found = [file for file in folder.glob("LICENSE*") if file.is_file()]
                    assert found, label
                    for file in found:
                        licenses[f"licenses/{label}-{file.name}"] = file.read_bytes()
    return licenses


def package(files, system, arch):
    target = f"{system}-{arch}"
    stem = f"ReDawnGate-{VERSION}-{target}"
    win = system == "windows"
    path = OUT / (stem + (".zip" if win else ".tar.gz"))
    files["BUILD.txt"] = f"ReDawnGate {SOURCE}\n{system}/{arch} CGO_ENABLED=0\n".encode()
    files["scrcpygate.exe" if win else "bin/scrcpygate"] = (BIN / f"{target}-gate").read_bytes()
    files["bin/sg-bridge.exe" if win else "bin/sg-bridge"] = (BIN / f"{target}-rtc").read_bytes()
    if win:
        files["start-preview.bat"] = Path("tools/start-preview.bat").read_text().replace("\n", "\r\n").encode()
        files["PREVIEW.md"] = Path("server/PREVIEW.md").read_bytes()
    else:
        files["start.sh"] = LINUX.encode()
    start = "双击 start-preview.bat" if win else "运行 ./start.sh"
    files["README.zh-CN.txt"] = f"""ReDawnGate {VERSION}  {target}
源代码 https://github.com/ReDawn2020/ScrcpyGate/commit/{SOURCE}

解压到可写目录，{start}。首次访问 http://127.0.0.1:15000/login 时设置管理员账号和密码。
默认使用本机 TCP 15000 和 UDP 15001。请先在本机完成初始化，再配置远程访问。
升级前先停服，备份 preview-data、密钥和自定义配置。请勿分享数据目录。
连接安卓设备前请确保 ADB 可用。使用 OnePush 时需安装 Python 3.12 和 workers/onepush/requirements.txt 中的依赖。
在 ALAS 管理中连接已运行的 ALAS++ 原生 WebUI。任务和设备电源开关只作用于当前绑定。
点击画质旁的实时数据查看投屏诊断。在显示设置中可启用 WebRTC 直解，下次单设备连接时生效。
同步控制支持选择设备。发送文本前请核对接收设备，避免将敏感内容存为快捷文本。
""".encode("utf-8-sig")
    files["FILES.sha256"] = "".join(f"{digest(b)}  {n}\n" for n, b in sorted(files.items())).encode()
    if win:
        with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
            for n, b in sorted(files.items()):
                archive.writestr(n, b)
        with zipfile.ZipFile(path) as archive:
            assert set(archive.namelist()) == set(files) and all(archive.read(n) == b for n, b in files.items())
    else:
        with tarfile.open(path, "w:gz", compresslevel=6) as archive:
            for n, b in sorted(files.items()):
                member = tarfile.TarInfo(stem + "/" + n)
                member.size = len(b)
                member.mode = 0o755 if n.startswith("bin/") or n == "start.sh" else 0o644
                archive.addfile(member, io.BytesIO(b))
        with tarfile.open(path) as archive:
            assert len(archive.getmembers()) == len(files)
            for member in archive.getmembers():
                name = member.name.split("/", 1)[1]
                assert member.isfile() and archive.extractfile(member).read() == files[name]
                if name.startswith("bin/") or name == "start.sh":
                    assert member.mode == 0o755
        if arch == "amd64":
            subprocess.run(["tar", "xzf", str(path), "-C", str(BIN)], check=True)
            folder = BIN / stem
            assert output("./bin/scrcpygate", "version", cwd=folder) == VERSION
            subprocess.run(["sha256sum", "--quiet", "-c", "FILES.sha256"], cwd=folder, check=True)
    return f"{digest(path.read_bytes())}  {path.name}\n"


if __name__ == "__main__":
    OUT.mkdir()
    common = build()
    for name in ("LICENSE", "THIRD_PARTY.md", "scrcpy-server", "scrcpy-server-auto-5.1", "app/codec/codec-probe.jar",
                 "workers/onepush/__main__.py", "workers/onepush/requirements.txt", "workers/onepush/sender.py"):
        common[name] = Path(name).read_bytes()
    common["app/cli.py"] = Path("server/cmd/scrcpygate/cli.py").read_bytes()
    common["VERSION"] = (VERSION + "\n").encode()
    common["licenses/frontend.txt"] = Path("server/internal/web/dist/licenses.txt").read_bytes()
    common["licenses/LUCIDE_LICENSE"] = Path("server/internal/web/dist/assets/LUCIDE_LICENSE").read_bytes()
    common["bin/sg-android"] = (BIN / "linux-arm64-rtc").read_bytes()
    common["bin/sg-android-amd64"] = (BIN / "linux-amd64-rtc").read_bytes()
    (OUT / "SHA256SUMS.txt").write_text("".join(package(common.copy(), s, a) for s in ("linux", "windows")
                                                for a in ("amd64", "arm64")))
