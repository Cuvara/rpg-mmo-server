"""Offline publication contracts; never run compose up or read the real .env."""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import unittest

DEPLOY = Path(__file__).resolve().parent.parent
POLICY = json.loads(re.search(r"^INTERNAL_PORTS_PUBLIC='(.*)'$",
                             (DEPLOY / "internal-ports.sh").read_text(), re.M)[1])
FIXED_LOOPBACK = json.loads(re.search(r"^INTERNAL_PORTS_FIXED_LOOPBACK='(.*)'$",
                                     (DEPLOY / "internal-ports.sh").read_text(), re.M)[1])
BASH = ("C:/Program Files/Git/bin/bash.exe" if os.name == "nt" else shutil.which("bash"))


class InternalPortTests(unittest.TestCase):
    def render(self, overlays, internal_bind=None, content_bind=None):
        docker = shutil.which("docker")
        if not docker:
            self.skipTest("Docker is missing; compose JSON rendering requires docker compose")
        command = [docker, "compose", "--env-file", ".env.example", "-f", "docker-compose.yml"]
        for overlay in overlays:
            command += ["-f", overlay]
        # Remove ambient interpolation overrides: .env.example is the contract.
        env = {k: v for k, v in os.environ.items()
               if not re.search(r"^(BIND_|COMPOSE_|GRAFANA_|GAMESERVER_CONTENT_BIND|INTERNAL_BIND_ALLOW|.*_PORT$|.*_BIND$)", k)}
        if internal_bind is not None:
            env["BIND_INTERNAL"] = internal_bind
        if content_bind is not None:
            env["GAMESERVER_CONTENT_BIND"] = content_bind
            env["INTERNAL_BIND_ALLOW"] = content_bind
        result = subprocess.run(command + ["--profile", "*", "config", "--format", "json"],
                                cwd=DEPLOY, env=env, capture_output=True, text=True, timeout=60)
        self.assertEqual(result.returncode, 0, result.stderr)
        services = json.loads(result.stdout)["services"]
        internal = public = 0
        for service, spec in services.items():
            for port in spec.get("ports", []):
                target = str(port["target"]) + "/" + port.get("protocol", "tcp")
                with self.subTest(service=service, port=port):
                    if target in FIXED_LOOPBACK.get(service, []):
                        internal += 1
                        self.assertEqual(port.get("host_ip"), "127.0.0.1")
                    elif target in POLICY.get(service, []):
                        public += 1
                        self.assertIn(port.get("host_ip", ""), ("", "0.0.0.0"))
                    else:
                        internal += 1
                        allowed = {internal_bind or "127.0.0.1"}
                        if service == "gameserver-dotnet" and target == "9101/tcp" and content_bind:
                            allowed.add(content_bind)
                        self.assertIn(port.get("host_ip"), allowed)
        self.assertGreater(internal, 0)
        self.assertGreater(public, 0)
        # Assert public host ports, so a deleted or remapped publication fails too.
        expected = {("gateway", 8000, "tcp", 8100), ("nakama", 7350, "tcp", 7350),
                    ("gameserver-dotnet", 9000, "udp", 9200), ("lgtm", 3000, "tcp", 3000)}
        if "docker-compose.override.yml" in overlays:
            expected |= {("gateway", 8000, "tcp", 8000), ("gameserver-dotnet", 9000, "udp", 9000),
                         ("gameserver-dotnet-map02", 9000, "udp", 9002)}
        actual = {(name, int(p["target"]), p.get("protocol", "tcp"), int(p["published"]))
                  for name, spec in services.items() for p in spec.get("ports", [])
                  if str(p["target"]) + "/" + p.get("protocol", "tcp") in POLICY.get(name, [])}
        self.assertEqual(actual, expected)
        # Host health must survive the extra StudioHub bridge publication.
        # The equal/unset case must render once, otherwise Docker cannot bind it.
        metrics = [p for p in services["gameserver-dotnet"].get("ports", [])
                   if p["target"] == 9101 and int(p["published"]) == 9101]
        expected_binds = {internal_bind or "127.0.0.1"}
        if content_bind:
            expected_binds.add(content_bind)
        self.assertCountEqual([p["host_ip"] for p in metrics], expected_binds)

    def test_base(self):
        self.render([])

    def test_override(self):
        self.render(["docker-compose.override.yml"])

    def test_agones(self):
        self.render(["docker-compose.agones.yml"])

    def test_content_bind_keeps_host_health_publication(self):
        for overlays in ([], ["docker-compose.override.yml"]):
            for content_bind in ("192.168.250.1", "127.0.0.1"):
                with self.subTest(overlays=overlays, content_bind=content_bind):
                    self.render(overlays, content_bind=content_bind)

    def test_local_opt_out_keeps_loki_loopback(self):
        self.assertEqual(FIXED_LOOPBACK, {"lgtm": ["3100/tcp"]})
        for overlays in ([], ["docker-compose.override.yml"], ["docker-compose.agones.yml"]):
            with self.subTest(overlays=overlays):
                self.render(overlays, internal_bind="0.0.0.0")

    @unittest.skipUnless(BASH, "bash is required for fake-Docker preflight cases")
    def test_preflight(self):
        result = subprocess.run([BASH, (DEPLOY / "tests/internal_ports_test.sh").as_posix()],
                                capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("passed: 34/34 failed: 0", result.stdout)

class LiveCheckScopeTests(unittest.TestCase):
    """CD run 49326272272: the data-tier live check judged old realtime containers."""

    def test_compose_up_stack_scopes_the_live_check_to_started_services(self):
        text = (DEPLOY / "compose-stack.sh").read_text(encoding="utf-8")
        self.assertIn('INTERNAL_PORTS_LIVE_SERVICES="${core[*]}" internal_ports_check live _compose', text)

    def test_live_mode_passes_the_service_list_to_compose_ps(self):
        text = (DEPLOY / "internal-ports.sh").read_text(encoding="utf-8")
        self.assertIn("ps --all --quiet ${INTERNAL_PORTS_LIVE_SERVICES:-}", text)
