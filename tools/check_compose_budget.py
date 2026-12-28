"""Render Compose configurations with fake env files, without starting Docker."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
BUDGET = "SG_AUTO_UPLINK_MBPS"
TAG = "SCRCPYGATE_COMPOSE_AUTO_UPLINK_MBPS"
NORMAL = (
    ("compose.yaml",),
    ("compose.host.yaml",),
    ("compose.ws.yaml",),
    ("compose.build.yaml",),
    ("compose.build.yaml", "compose.rtc.yaml"),
)
LAB = ("compose.build.yaml", "compose.rtc.yaml", "compose.rtc.lan.yaml")
VARIANTS = (*NORMAL, LAB)
EMPTY = "compose-no-budget.env"
CUSTOM = "compose-budget.env"
BLANK = "compose-blank-budget.env"
BAD = "compose-invalid-budget.env"


class ComposeBudgetTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        # The CI runner has the plugin; a standalone Compose binary works too.
        docker = shutil.which("docker")
        standalone = os.getenv("SCRCPYGATE_TEST_COMPOSE") or shutil.which("docker-compose")
        cls.command = [standalone] if standalone else ([docker, "compose"] if docker else [])
        cls.host = {k: os.environ[k] for k in ("PATH", "HOME", "DOCKER_CONFIG") if k in os.environ}
        if not cls.command or subprocess.run(
            [*cls.command, "version"], env=cls.host, capture_output=True, timeout=15,
        ).returncode:
            raise unittest.SkipTest("Docker Compose executable unavailable")

    def setUp(self):
        self.directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        for file in ROOT.glob("compose*.yaml"):
            shutil.copyfile(file, self.directory / file.name)
        for name, value in {
            EMPTY: "", CUSTOM: f"{BUDGET}=12.5\n", BLANK: f"{BUDGET}=\n", BAD: f"{BUDGET}=nan\n",
        }.items():
            (self.directory / name).write_text(value, encoding="utf-8")

    def service(self, variant, *, env_file=None, shell=None):
        flags = [arg for name in variant for arg in ("-f", name)]
        if env_file is not None:
            files = env_file if isinstance(env_file, tuple) else (env_file,)
            flags[:0] = [arg for file in files for arg in ("--env-file", file)]
        env = {**self.host, "SG_RTC_LAB_TARGET": "192.0.2.11:5555", "SG_RTC_LAB_LAN_IP": "192.0.2.10"}
        if shell is not None:
            env[BUDGET] = shell
        result = subprocess.run(
            [*self.command, *flags, "config", "--format", "json"], env=env, cwd=self.directory,
            capture_output=True, text=True, timeout=15, check=True,
        )
        return json.loads(result.stdout)["services"]["scrcpygate"]

    def render(self, variant, **kwargs):
        return self.service(variant, **kwargs)["environment"]

    def test_local_image_and_go_build_target(self):
        for variant in VARIANTS:
            with self.subTest(variant=variant):
                service = self.service(variant)
                image = "scrcpygate:rtc-lab" if variant == LAB else "scrcpygate:local"
                self.assertEqual(service["image"], image)
                self.assertEqual(service["environment"]["SCRCPYGATE_IMAGE"], image)
                if "compose.build.yaml" in variant:
                    self.assertEqual(service["build"]["target"], "go-runtime")
                else:
                    self.assertNotIn("build", service)

    def test_port_file_preserves_rtc_policy_and_addresses(self):
        project = dict(SG_RTC_ENABLED="false", SG_RTC_TARGET="192.0.2.21:5555",
                       SG_RTC_LAN_IP="192.0.2.22", SG_RTC_PUBLIC_HOST="rtc.example.org", SG_RTC_PUBLIC_PORT="55001")
        (self.directory / ".env").write_text("".join(f"{k}={v}\n" for k, v in project.items()), encoding="utf-8")
        (self.directory / EMPTY).write_text("WEB_SCRCPY_PORT=5100\n", encoding="utf-8")
        for variant in NORMAL:
            with self.subTest(variant=variant):
                env = self.render(variant, env_file=EMPTY)
                for key, value in project.items():
                    self.assertEqual(env[key], value)
                    self.assertEqual(env[f"SCRCPYGATE_COMPOSE_{key}"], "")

    def test_explicit_rtc_overrides_and_lab_isolation(self):
        (self.directory / ".env").write_text("SG_RTC_ENABLED=true\nSG_RTC_PUBLIC_HOST=old.example.org\n", encoding="utf-8")
        (self.directory / CUSTOM).write_text(
            "SG_RTC_ENABLED=false\nSG_RTC_TARGET=other\nSG_RTC_PUBLIC_HOST=\n",
            encoding="utf-8")
        for variant in VARIANTS:
            with self.subTest(variant=variant):
                env = self.render(variant, env_file=CUSTOM)
                self.assertEqual(env["SCRCPYGATE_COMPOSE_SG_RTC_ENABLED"], "set:false")
                if variant == LAB:
                    self.assertEqual(env["SG_RTC_TARGET"], "192.0.2.11:5555")
                    self.assertEqual(env["SCRCPYGATE_COMPOSE_SG_RTC_TARGET"], "")
                    self.assertEqual(env["SCRCPYGATE_COMPOSE_SG_RTC_PUBLIC_HOST"], "")
                    self.assertIsNone(env.get("SG_RTC_PUBLIC_HOST"))
                else:
                    self.assertEqual(env["SCRCPYGATE_COMPOSE_SG_RTC_TARGET"], "set:other")
                    self.assertEqual(env["SCRCPYGATE_COMPOSE_SG_RTC_PUBLIC_HOST"], "set:")

    @unittest.skipIf(os.name == "nt", "POSIX shell deployment")
    def test_deploy_compose_loads_project_first(self):
        shutil.copyfile(ROOT / "deploy.sh", self.directory / "deploy.sh")
        stub = self.directory / "docker"
        stub.write_text('#!/bin/sh\nprintf "%s\\n" "$@"\n', encoding="utf-8")
        stub.chmod(0o700)
        env = dict(self.host, PATH=str(self.directory) + os.pathsep + os.defpath)
        cmd = ["sh", "deploy.sh", "--compose", "--env-file", "ports.env", "config"]
        self.assertNotEqual(subprocess.run(cmd, cwd=self.directory, env=env, capture_output=True).returncode, 0)
        root = self.directory.resolve()
        for mode, file in (("bridge", "compose.yaml"), ("ws", "compose.ws.yaml"), ("host", "compose.host.yaml")):
            (root / ".env").write_text(f"SCRCPYGATE_NETWORK_MODE={mode}\n", encoding="utf-8")
            args = subprocess.check_output(cmd, cwd=root, env=env, text=True).splitlines()
            self.assertEqual(args, ["compose", "--env-file", str(root / ".env"), "--file",
                                    str(root / file), "--env-file", "ports.env", "config"])

    def test_bridge_proxy_scope(self):
        for variant in VARIANTS:
            with self.subTest(variant=variant):
                env = self.service(variant)["environment"]
                host = variant in (("compose.host.yaml",), LAB)
                self.assertEqual(env["SCRCPYGATE_BRIDGE_BIND"], "" if host else "127.0.0.1")
        (self.directory / ".env").write_text("TRUST_PROXY=false\nTRUSTED_PROXY_IPS=127.0.0.1,::1\n", encoding="utf-8")
        for env_file in (None, EMPTY):
            env = self.render(("compose.yaml",), env_file=env_file)
            for key, value in (("TRUST_PROXY", "false"), ("TRUSTED_PROXY_IPS", "127.0.0.1,::1")):
                self.assertEqual(env[key], value)
                self.assertEqual(env[f"SCRCPYGATE_COMPOSE_{key}"], f"set:{value}" if env_file is None else "")

    def test_layered_port_file_keeps_deployment(self):
        project = dict(SCRCPYGATE_IMAGE="local/audit:pinned", WEB_SCRCPY_DATA_HOST="./persistent",
                       SG_RTC_UDP_PORT="5101", SG_RTC_UDP_BIND="192.0.2.5", SG_RTC_IPS="192.0.2.5",
                       SESSION_COOKIE_SECURE="true", TRUST_PROXY="true", ALLOWED_HOSTS="example.org",
                       ALAS_TOKEN_ENCRYPTION_KEY="fixture-only", ADB_SERVER_SOCKET="localfilesystem:/tmp/test.sock")
        (self.directory / ".env").write_text("".join(f"{k}={v}\n" for k, v in project.items()), encoding="utf-8")
        (self.directory / EMPTY).write_text("WEB_SCRCPY_PORT=6100\n", encoding="utf-8")
        for variant in NORMAL:
            with self.subTest(variant=variant):
                svc = self.service(variant, env_file=(".env", EMPTY))
                self.assertEqual(svc["image"], project["SCRCPYGATE_IMAGE"])
                data, = (v for v in svc["volumes"] if v["target"] == "/app/data")
                self.assertEqual(Path(data["source"]).name, "persistent")
                for k in project.keys() - {"WEB_SCRCPY_DATA_HOST", "SG_RTC_UDP_BIND"}:
                    self.assertEqual(svc["environment"][k], project[k])
                if variant == ("compose.host.yaml",):
                    self.assertEqual(svc["environment"]["WEB_SCRCPY_INTERNAL_BIND"], "127.0.0.1")
                    self.assertEqual(svc["environment"]["WEB_SCRCPY_INTERNAL_PORT"], "6100")
                    continue
                ports = {(p["protocol"], p["host_ip"], str(p["published"])) for p in svc["ports"]}
                expected = {("tcp", "127.0.0.1", "6100")}
                if variant != ("compose.ws.yaml",):
                    expected.add(("udp", "192.0.2.5", "5101"))
                self.assertEqual(ports, expected)

    def test_lab_drops_inherited_credentials(self):
        keys = ("INITIAL_ADMIN_PASSWORD", "INITIAL_ADMIN_PASSWORD_FILE", "ALAS_TOKEN_ENCRYPTION_KEY",
                "ALAS_TOKEN_ENCRYPTION_KEY_PREVIOUS", "GEO_LICENSE_KEY", "GEO_LICENSE_KEY_PREVIOUS",
                "GEO_LICENSE_KEY_FILE", "SCRCPYGATE_CONFIG_FILE", "PIP_INDEX_URL")
        (self.directory / ".env").write_text("".join(f"{k}=synthetic-only\n" for k in keys), encoding="utf-8")
        with patch.dict(self.host, dict.fromkeys(keys, "synthetic-only")):
            self.assertNotIn("synthetic-only", json.dumps(self.service(LAB, env_file=EMPTY)))

    def test_legacy_policy_guard_sees_service_and_override_independently(self):
        guard = "SCRCPYGATE_COMPOSE_GEO_MODE"
        for original, override in (("enforce", ""), ("enforce", "off"), ("off", "enforce")):
            (self.directory / ".env").write_text(f"GEO_MODE={original}\n", encoding="utf-8")
            (self.directory / CUSTOM).write_text(f"GEO_MODE={override}\n", encoding="utf-8")
            for variant in NORMAL:
                with self.subTest(variant=variant, original=original, override=override):
                    env = self.render(variant, env_file=CUSTOM)
                    self.assertEqual((env["GEO_MODE"], env[guard]), (original, override))
            lab = self.render(LAB, env_file=CUSTOM)
            self.assertFalse(lab.get("GEO_MODE") or lab.get(guard))

    def test_gateway_udp_port_and_private_http(self):
        for variant in NORMAL:
            with self.subTest(variant=variant):
                service = self.service(variant)
                self.assertEqual(service['environment']['SG_RTC_UDP_PORT'], '5001')
                if variant == ('compose.host.yaml',):
                    self.assertFalse(service.get('ports'))
                    continue
                self.assertEqual(service["environment"]["WEB_SCRCPY_INTERNAL_PORT"], "5000")
                self.assertNotIn("%!s(", json.dumps(service))
                ports = {(item['protocol'], item['target'], str(item['published']), item['host_ip'])
                         for item in service['ports']}
                if variant == ('compose.ws.yaml',):
                    self.assertEqual(ports, {('tcp', 5000, '5000', '127.0.0.1')})
                    self.assertEqual(service['environment']['SCRCPYGATE_WS_ONLY'], 'true')
                    continue
                self.assertEqual(ports, {('tcp', 5000, '5000', '127.0.0.1'), ('udp', 5001, '5001', '0.0.0.0')})
        (self.directory / '.env').write_text('SG_RTC_UDP_BIND=192.168.1.25\nSG_RTC_UDP_PORT=5100\n'
                                              'SG_RTC_PUBLIC_PORT=55001\n', encoding='utf-8')
        service = self.service(NORMAL[0])
        udp, = (p for p in service['ports'] if p['protocol'] == 'udp')
        self.assertEqual((udp['host_ip'], udp['target'], str(udp['published'])), ('192.168.1.25', 5100, '5100'))
        self.assertEqual(service['environment']['SG_RTC_UDP_PORT'], '5100')
        self.assertEqual(service['environment']['SG_RTC_PUBLIC_PORT'], '55001')

    def assert_budget(self, rendered, *, service=None, tag=""):
        # Check the two raw inputs to the Go runtime independently. An absent
        # override ("") and an explicit blank ("set:") must stay distinct.
        self.assertEqual(rendered.get(BUDGET), service)
        self.assertEqual(rendered[TAG], tag)

    def test_unset_budget_is_not_overridden(self):
        for variant in VARIANTS:
            with self.subTest(variant=variant):
                self.assert_budget(self.render(variant))

    def test_project_dotenv_and_other_env_file_preserve_service_value(self):
        (self.directory / ".env").write_text(f"{BUDGET}=11\n", encoding="utf-8")
        for variant in NORMAL:
            with self.subTest(variant=variant):
                self.assert_budget(self.render(variant), service="11", tag="set:11")
                self.assert_budget(self.render(variant, env_file=EMPTY), service="11")
        # The isolated LAN profile deliberately does not import the service .env.
        self.assert_budget(self.render(LAB, env_file=EMPTY))

    def test_custom_env_file_and_shell_override_service_value(self):
        (self.directory / ".env").write_text(f"{BUDGET}=11\n", encoding="utf-8")
        for variant in VARIANTS:
            with self.subTest(variant=variant):
                service = None if variant == LAB else "11"
                file_override = self.render(variant, env_file=CUSTOM)
                self.assert_budget(file_override, service=service, tag="set:12.5")
                shell_override = self.render(variant, env_file=CUSTOM, shell="13")
                self.assert_budget(shell_override, service=service, tag="set:13")

    def test_explicit_blank_is_tagged(self):
        (self.directory / ".env").write_text(f"{BUDGET}=11\n", encoding="utf-8")
        for variant in VARIANTS:
            with self.subTest(variant=variant):
                service = None if variant == LAB else "11"
                blank_file = self.render(variant, env_file=BLANK)
                self.assert_budget(blank_file, service=service, tag="set:")
                blank_shell = self.render(variant, env_file=CUSTOM, shell="")
                self.assert_budget(blank_shell, service=service, tag="set:")

    def test_invalid_override_is_passed_to_runtime(self):
        self.assert_budget(self.render(NORMAL[0], env_file=BAD), tag="set:nan")
