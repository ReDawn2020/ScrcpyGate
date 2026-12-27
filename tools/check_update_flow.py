"""Exercise image selection and updates with disposable files and simulated Docker."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
SH = shutil.which("sh") or shutil.which("sh", path="C:/Program Files/Git/bin")
INSTALL_HARNESS = r'''
select_python_image() { :; }
compose() { echo "compose $1 ${2##*/} $3 ${4:-}" >>actions; }
docker() { echo "docker $*" >>actions; }
run_docker_pull() { echo "pull $1" >>actions; }
pin_pulled_application_image() { DEPLOY_IMAGE_REF=$1; }
set_install_compose_file
prepare_application_image
echo "run ${COMPOSE_FILE##*/} $(runtime_image_ref)" >>actions
'''
HARNESS = r'''
prepare_readonly_deployment() {
  DEPLOY_NETWORK_MODE=$MODE
  PUBLIC_BASE_URL=https://example.org
  WEB_SCRCPY_BIND=127.0.0.1
  WEB_SCRCPY_PORT=6100
  DATA_DIR=./data
  UPDATE_SKIP_BACKUP=true
  if [ "$CASE" != local ]; then UPDATE_IMAGE=local/test:next; fi
}
compose_command_available() { :; }
detect_scrcpygate_instance() {
  EXISTING_SCRCPYGATE_STATE=running
  EXISTING_SCRCPYGATE_IMAGE=local/test:old
  if [ "$CASE" = local ]; then EXISTING_SCRCPYGATE_IMAGE=scrcpygate:local; fi
  EXISTING_SCRCPYGATE_CONFIG_FILES="$SCRIPT_DIR/compose.yaml"
  if [ "$MODE" != bridge ]; then EXISTING_SCRCPYGATE_CONFIG_FILES="$SCRIPT_DIR/compose.$MODE.yaml"; fi
  EXISTING_SCRCPYGATE_DATA_SOURCE=./data
}
existing_instance_can_be_managed() { :; }
prepare_data_directory() { :; }
run_docker_pull() { echo "$1" >pulled; [ "$CASE" != pull_error ]; }
docker() {
  case "$1 $2" in
    'image tag') echo tag >>actions ;;
    'image inspect')
      case "$4" in
        *ExposedPorts*) if [ "$CASE" != legacy ]; then echo 5001/udp; fi ;;
        *Labels*) echo v2-test ;;
        *RepoDigests*) echo local/test@sha256:fixture ;;
        *Config.Env*) : ;;
        *) echo "$TARGET" ;;
      esac ;;
    'inspect --format') cat current ;;
    'port scrcpygate') [ "$CASE" = ready ] || [ -f applied ] || return 1
      [ "$CASE" != missing ] || return 1
      echo 192.0.2.10:5101 ;;
    *) return 1 ;;
  esac
}
compose() {
  if [ "$1" = -f ]; then
    [ "$CASE" != invalid ] || return 1
    if [ -n "$RENDER" ]; then "$RENDER" "$@"; fi
    return
  fi
  echo "$*" >>actions
  if grep -q '^SCRCPYGATE_IMAGE=scrcpygate:rollback-' .env; then
    echo old >current
  else
    [ "$CASE" != conflict ] || return 1
    touch applied
    echo "$TARGET" >current
  fi
}
wait_for_health() { if [ "$CASE" = unhealthy ] && [ "$(cat current)" != old ]; then exit 1; fi; }
update_service
'''


@unittest.skipUnless(SH, "requires POSIX sh")
class UpdateFlow(unittest.TestCase):
    def harness(self, root, body):
        script, marker, _ = (ROOT / "deploy.sh").read_text(encoding="utf8").partition('if [ "$ACTION" = compose ]; then')
        self.assertTrue(marker, "deployment dispatch changed; refuse to run the full installer")
        (root / "run.sh").write_bytes((script + body).encode())
        return {k: os.environ[k] for k in ("PATH", "SystemRoot", "TEMP", "TMP", "HOME") if k in os.environ}

    def install_actions(self, *flags, mode="bridge", source=False, settings="", code=0):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        env = self.harness(root, INSTALL_HARNESS)
        for name in ("compose.yaml", "compose.host.yaml", "compose.ws.yaml", "compose.unpublished.yaml"):
            (root / name).touch()
        if source:
            (root / "Dockerfile").touch()
            (root / "compose.build.yaml").touch()
            main = root / "server/cmd/scrcpygate/main.go"
            main.parent.mkdir(parents=True)
            main.touch()
        (root / ".env").write_bytes(f"SCRCPYGATE_NETWORK_MODE={mode}\n{settings}".encode())
        result = subprocess.run([SH, "run.sh", "--install", *flags], cwd=root, env=env,
                                capture_output=True, timeout=15, encoding="utf8")
        self.assertEqual(result.returncode, code, result.stdout + result.stderr)
        actions = root / "actions"
        return [line.rstrip() for line in actions.read_text().splitlines()] if actions.exists() else []

    def test_fresh_install_builds_local_go_image(self):
        for mode, file in (("bridge", "compose.build.yaml"), ("host", "compose.host.yaml"), ("ws", "compose.ws.yaml")):
            with self.subTest(mode=mode):
                self.assertEqual(self.install_actions(mode=mode, source=True), [
                    "compose -f compose.build.yaml build", f"run {file} scrcpygate:local",
                ])
        self.assertEqual(self.install_actions("--pull", source=True), [
            "compose -f compose.build.yaml build --pull", "run compose.build.yaml scrcpygate:local",
        ])

    def test_build_cannot_overwrite_a_rollback_image(self):
        settings = "SCRCPYGATE_IMAGE=scrcpygate:rollback-test\n"
        self.assertEqual(self.install_actions("--build-from-source", source=True, settings=settings, code=1), [])

    def test_optional_browser_message_ceiling(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        env = self.harness(root, 'load_settings\nvalidate_ws_limit\n')
        for value, valid in (("", True), ("65536", True), ("1023", False), ("67108865", False), ("bad", False)):
            with self.subTest(value=value):
                result = subprocess.run([SH, "run.sh"], cwd=root, env={**env, "SCRCPYGATE_WS_MAX_SIZE": value},
                                        capture_output=True, timeout=15)
                self.assertEqual(result.returncode == 0, valid, result.stderr)

    def test_source_free_install_requires_explicit_image_or_skip_build(self):
        self.assertEqual(self.install_actions(code=1), [])
        self.assertEqual(self.install_actions("--skip-build"), [
            "docker image inspect scrcpygate:local", "run compose.yaml scrcpygate:local",
        ])
        for owner in ("redawn2020", "ange-katrina"):
            image = f"ghcr.io/{owner}/scrcpygate:pinned"
            for key in ("SCRCPYGATE_IMAGE", "SCRCPYGATE_UPDATE_IMAGE"):
                with self.subTest(key=key, owner=owner):
                    self.assertEqual(self.install_actions(settings=f"{key}={image}\n"), [
                        f"pull {image}", f"run compose.yaml {image}",
                    ])
        self.assertEqual(self.install_actions(settings="SCRCPYGATE_IMAGE=ghcr.io/unrelated/scrcpygate:tag\n", code=1), [])

    def test_switch_registry_preserves_repository_and_tag(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        env = self.harness(root, r'''
published_update_images() { printf '%s/%s:edge\n' "$1" "$2"; }
prompt_confirm_no() { return 0; }
select_update_image || exit 1
echo "selected=$UPDATE_IMAGE"
''')
        for owner in ("redawn2020", "ange-katrina"):
            with self.subTest(owner=owner):
                target = f"{owner}/scrcpygate:v1.2.3"
                (root / ".env").write_bytes(f"SCRCPYGATE_UPDATE_IMAGE=ghcr.io/{target}\n".encode())
                result = subprocess.run([SH, "run.sh"], cwd=root, env=env, input="s\n2\n1\n",
                                        capture_output=True, check=True, timeout=15, encoding="utf8")
                self.assertIn(f"selected=ghcr.nju.edu.cn/{target}", result.stdout)

    def test_menu_layouts_keep_original_shortcuts(self):
        with tempfile.TemporaryDirectory() as folder:
            shutil.copyfile(ROOT / "deploy.sh", Path(folder) / "deploy.sh")
            for width in (40, 80):
                env = {k: os.environ[k] for k in ("PATH", "SystemRoot", "TEMP", "TMP", "HOME") if k in os.environ}
                env.update(COLUMNS=str(width), SCRCPYGATE_FORCE_INTERACTIVE="1", SCRCPYGATE_COLOR="never")
                out = subprocess.run(
                    [SH, "deploy.sh", "--menu"], cwd=folder, env=env, input="0\n",
                    capture_output=True, check=True, timeout=15, encoding="utf8",
                ).stdout
                keys = re.findall(r"\[ *(\d+)\]|^ +(\d+)\)", out, re.MULTILINE)
                self.assertCountEqual([int(a or b) for a, b in keys], [*range(17), *range(18, 26)])
                self.assertIn("[ 4] 更新镜像" if width >= 72 else "4) 更新镜像", out)
                self.assertNotIn("\x1b", out)

    def run_case(self, case, code=0, *, mode="bridge", target="new", stock=False):
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        env = self.harness(root, HARNESS)
        template = (ROOT / "compose.yaml").read_bytes()
        if stock:
            result = subprocess.run(["git", "show", "207aeab:compose.yaml"], cwd=ROOT, capture_output=True)
            if result.returncode:
                self.skipTest("old template absent from shallow checkout")
            template = result.stdout
        if case == "custom":
            template += b"\n# local changes\n"
        if case == "manual":
            template = template.replace(b"${SG_RTC_UDP_BIND:-0.0.0.0}", b"127.0.0.1")
        (root / "compose.yaml").write_bytes(template)
        (root / "current").write_text("old")
        (root / ".env").write_bytes(b"SG_RTC_UDP_BIND=192.0.2.10\nSG_RTC_UDP_PORT=5101\nWEB_SCRCPY_PORT=6100\n")
        binary = os.getenv("SCRCPYGATE_TEST_COMPOSE", "")
        env.update(CASE=case, MODE=mode, TARGET=target, RENDER=Path(binary).as_posix() if binary else "")
        r = subprocess.run([SH, "run.sh"], cwd=root, env=env, capture_output=True, timeout=15, encoding="utf8")
        self.assertEqual(r.returncode, code, r.stdout + r.stderr)
        if code or case == "custom" or mode != "bridge":
            self.assertEqual(template, (root / "compose.yaml").read_bytes())
        if code:
            self.assertEqual((root / "current").read_text().strip(), "old")
        return root, r.stdout

    def test_current_image_and_port_unchanged(self):
        root, out = self.run_case("ready", target="old")
        self.assertFalse((root / "actions").exists())
        self.assertIn("无需重建", out)

    def test_local_update_needs_explicit_target_before_pull(self):
        root, _ = self.run_case("local", code=1)
        self.assertFalse((root / "pulled").exists())
        self.assertFalse((root / "actions").exists())

    def test_same_image_missing_binding(self):
        root, out = self.run_case("sync", target="old")
        self.assertIn("--force-recreate", (root / "actions").read_text())
        self.assertIn("[5/5]", out)
        self.assertIn("重新发布媒体端口", out)

    def test_old_template_and_rollback(self):
        root, out = self.run_case("migrate", target="old", stock=True)
        self.assertEqual((root / "compose.yaml").read_text(encoding="utf8").count("/udp"), 1)
        self.assertIn("192.0.2.10:5101", out)
        for case, code in (("invalid", 1), ("conflict", 2), ("unhealthy", 2), ("missing", 2)):
            with self.subTest(case=case):
                self.run_case(case, code, stock=True)

    def test_custom_and_non_bridge(self):
        self.run_case("custom", stock=True)
        root, out = self.run_case("manual", target="old")
        self.assertFalse((root / "actions").exists())
        self.assertIn("无需重建", out)
        for mode in ("host", "ws"):
            self.run_case("normal", mode=mode)
        self.run_case("legacy")
        self.run_case("pull_error", 1)
