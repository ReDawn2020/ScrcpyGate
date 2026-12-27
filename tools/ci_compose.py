"""Run on disposable Linux CI runners. Never read the operator's .env or data."""
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request

from release_manifest import _release_files


def authenticate(base, password, replacement=None, *, rejected=False, remember=False, forced=None, setup_code=None):
    jar = http.cookiejar.CookieJar()
    client = urllib.request.build_opener(
        urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(jar)
    )

    def request(path, body, token=None):
        headers = {"Content-Type": "application/json", "Origin": base}
        if token:
            headers["X-CSRF-Token"] = token
        req = urllib.request.Request(
            base + path, json.dumps(body).encode(), headers, method="PUT" if token else "POST"
        )
        with client.open(req, timeout=15) as response:
            return json.load(response)

    try:
        data = {"username": "admin", "password": password, "remember": remember}
        if setup_code is not None:
            data.update(setup=True, setup_code=setup_code, confirm_password=password)
        session = request("/api/auth/login", data)
    except urllib.error.HTTPError as exc:
        if rejected and exc.code == 401 and json.load(exc).get("code") == "AUTH_INVALID":
            return
        raise
    if rejected or not session.get("csrf_token"):
        raise RuntimeError("Unexpected login result")
    if forced is not None and session["user"]["must_change_password"] is not forced:
        raise RuntimeError("Unexpected initial password policy")
    if not any(cookie.discard != remember for cookie in jar):
        raise RuntimeError("Unexpected session cookie persistence")
    if replacement:
        result = request("/api/account/password", {
            "current_password": password, "new_password": replacement, "confirm_password": replacement,
        }, session["csrf_token"])
        if not result.get("ok"):
            raise RuntimeError("Password change failed")
    return client


def check(root, image, mode, port):
    project = "sg-" + secrets.token_hex(6)
    base = f"http://127.0.0.1:{port}"
    data = root.parent / project
    data.mkdir()
    source = mode == "build"
    configured = secrets.token_urlsafe(24) if source else ""
    env = {
        "PATH": os.environ["PATH"], "HOME": os.environ["HOME"],
        "WEB_SCRCPY_BIND": "127.0.0.1", "WEB_SCRCPY_PORT": str(port),
        "SG_RTC_UDP_BIND": "127.0.0.1", "SG_RTC_UDP_PORT": str(port),
        "PUBLIC_BASE_URL": base, "SESSION_COOKIE_SECURE": "false",
        "WEB_SCRCPY_DATA_HOST": str(data),
        "SCRCPYGATE_IMAGE": project + ":local" if source else image,
        "INITIAL_ADMIN_PASSWORD": configured,
    }
    file = "compose.yaml" if mode == "bridge" else f"compose.{mode}.yaml"
    (root / "ci.yaml").write_text(f"services:\n  scrcpygate:\n    container_name: {project}\n")

    def compose(*args, capture=False, stdin=None):
        cmd = ["docker", "compose", "-p", project, "-f", file, "-f", "ci.yaml", *args]
        return subprocess.run(cmd, cwd=root, env=env, check=True, text=True, input=stdin,
                              stdout=subprocess.PIPE if capture else None).stdout

    def inside(code):
        return compose("exec", "-T", "scrcpygate", "python", "-c", code, capture=True).strip()

    def start():
        compose("up", "-d", "--force-recreate", "--no-build", "--pull", "never",
                "--wait", "--wait-timeout", "120")

    def owner(user):
        subprocess.run(["docker", "run", "--rm", "--user", "0", "-v", f"{data}:/data",
                        "--entrypoint", "chown", image, "-R", user, "/data"], check=True)

    probe = "from pathlib import Path; p=Path('/app/data/admin_setup_code.txt'); "
    print(f"Checking {file}: fresh data", flush=True)
    try:
        if mode == "bridge":
            candidate = env.pop("SCRCPYGATE_IMAGE")
            defaults = json.loads(compose("config", "--format", "json", capture=True))
            service = defaults["services"]["scrcpygate"]
            if service["image"] != "scrcpygate:local" or "build" in service:
                raise RuntimeError("Default Compose deployment must select the local image")
            env["SCRCPYGATE_IMAGE"] = candidate
        if source:
            config = json.loads(compose("config", "--format", "json", capture=True))
            if config["services"]["scrcpygate"]["build"].get("target") != "go-runtime":
                raise RuntimeError("Source builds must use the Go runtime target")
            compose("build")
        owner("app:app")
        version = compose("run", "--rm", "--no-deps", "-T", "scrcpygate", "version", capture=True)
        expected = (root / "VERSION").read_text().strip() if source else os.environ["EXPECTED_VERSION"]
        if version.strip() != expected:
            raise RuntimeError("Unexpected Go CLI version")
        start()
        password = configured or secrets.token_urlsafe(24)
        if configured:
            inside(probe + "assert not p.exists()")
        else:
            code = inside(probe + "assert p.stat().st_mode & 0o777 == 0o600; print(p.read_text())")
            if not code:
                raise RuntimeError("Empty setup code")
            inside("import sqlite3; db = sqlite3.connect('file:/app/data/webscrcpy.db?mode=ro', uri=True); "
                   "assert not db.execute('SELECT 1 FROM users LIMIT 1').fetchone()")
        print(f"Checking {file}: recreate before login", flush=True)
        start()
        if not configured:
            if code != inside(probe + "print(p.read_text())"):
                raise RuntimeError("Setup code changed across recreation")
            authenticate(base, password, setup_code=code, forced=False)
            inside(probe + "assert not p.exists()")
        if mode == "host":
            authenticate(base, password)
            password = compose("exec", "-T", "-e", "SCRCPYGATE_SHOW_GENERATED_PASSWORD=true",
                               "scrcpygate", "/app/bin/scrcpygate", "reset-admin",
                               capture=True).strip()
            inside(probe + "assert not p.exists()")
        replacement = secrets.token_urlsafe(24)
        authenticate(base, password, replacement, forced=mode == "host")
        inside(probe + "assert not p.exists()")
        remembered = authenticate(base, replacement, remember=True, forced=False)
        print(f"Checking {file}: recreate after password change", flush=True)
        env["INITIAL_ADMIN_PASSWORD"] = secrets.token_urlsafe(24)
        start()
        inside(probe + "assert not p.exists()")
        with remembered.open(base + "/api/me", timeout=15) as response:
            if not json.load(response).get("csrf_token"):
                raise RuntimeError("Remembered login lost across container recreation")
        authenticate(base, replacement)
        authenticate(base, password, rejected=True)
        if source:
            reset = secrets.token_urlsafe(24)
            output = compose("exec", "-T", "scrcpygate", "/app/bin/scrcpygate", "reset-admin", "--stdin",
                             stdin=reset + "\n", capture=True)
            if output.strip():
                raise RuntimeError("Unexpected output from non-echoing reset")
            authenticate(base, reset, forced=False)
    finally:
        try:
            compose("down", "--timeout", "10")
        finally:
            owner(f"{os.getuid()}:{os.getgid()}")


def main():
    if os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("Run only on disposable GitHub Actions runners")
    repo = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "source"
        for path in _release_files(repo):
            target = root / path.relative_to(repo)
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(path, target)
        for i, mode in enumerate(("bridge", "host", "build")):
            check(root, sys.argv[1], mode, 15101 + i)


if __name__ == "__main__":
    main()
