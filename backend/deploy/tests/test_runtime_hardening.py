"""Offline game server runtime hardening contracts (ADR 0002 section 7, Follow-up 14).

Three layers, none of which starts a container:
  * static YAML assertions on both compose files;
  * rendered `docker compose config --format json` assertions (skipped when
    Docker Compose is unavailable);
  * preflight-isolation.sh check 5, driven with a read-only Docker shim that
    returns a mutated copy of a hardened config, one mutation per control.

Runnable by pytest and by unittest discovery.
"""

import copy
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile
import unittest

import yaml

DEPLOY = Path(__file__).resolve().parent.parent
BASE, OVERRIDE = "docker-compose.yml", "docker-compose.override.yml"
FILES = (BASE, OVERRIDE)
DATA_SERVICES = ("redis", "postgres-game", "nakama", "lgtm")
# Keys the hardening anchor sets on a game server service.
ANCHOR_KEYS = ("user", "read_only", "tmpfs", "cap_drop", "security_opt", "networks")


def find_bash():
    if os.name == "nt":
        candidate = Path("C:/Program Files/Git/bin/bash.exe")
        return str(candidate) if candidate.exists() else None
    return shutil.which("bash")


def load(filename):
    return yaml.safe_load((DEPLOY / filename).read_text(encoding="utf-8"))


def game_servers(config):
    return {name: service for name, service in config["services"].items()
            if "gameserver" in name.lower() or "gameserver" in str(service.get("image", "")).lower()}


def network_names(service):
    networks = service.get("networks") or {}
    return list(networks.keys() if isinstance(networks, dict) else networks)


def check_hardened(test, name, service, networks):
    """Assert every control on one game server service (rendered or merged)."""
    test.assertEqual(str(service.get("user")).split(":")[0], "65532", name)
    test.assertIs(service.get("read_only"), True, name)
    test.assertEqual([t.split(":")[0] for t in service.get("tmpfs", [])], ["/tmp"], name)
    test.assertFalse(service.get("volumes"), name + " must mount nothing writable")
    test.assertIn("ALL", service.get("cap_drop", []), name)
    options = service.get("security_opt", [])
    test.assertIn("no-new-privileges:true", options, name)
    test.assertFalse([o for o in options if "seccomp" in o], name + " keeps the default seccomp profile")
    limits = service["deploy"]["resources"]["limits"]
    test.assertGreater(int(limits["pids"]), 0, name)
    test.assertNotIn("pids_limit", service, name + ": Compose rejects pids_limit next to limits.pids")
    attached = network_names(service)
    test.assertNotIn("default", attached, name)
    test.assertIn("gameserver-data", attached, name)
    test.assertIn("gameserver-edge", attached, name)
    test.assertTrue(any(networks[n].get("internal") is True for n in attached), name)


class RuntimeHardeningStaticTests(unittest.TestCase):
    def test_base_game_server_is_hardened(self):
        config = load(BASE)
        servers = game_servers(config)
        self.assertIn("gameserver-dotnet", servers)
        for name, service in servers.items():
            with self.subTest(service=name):
                check_hardened(self, name, service, config["networks"])

    def test_override_game_server_is_hardened(self):
        config = load(OVERRIDE)
        self.assertIn("gameserver-dotnet-map02", game_servers(config))
        networks = load(BASE)["networks"]  # the override declares no networks of its own
        for name, service in game_servers(config).items():
            if name == "gameserver-dotnet":
                continue  # re-declaration: must not undo the base controls, checked below
            with self.subTest(service=name):
                check_hardened(self, name, service, networks)

    def test_override_redeclaration_does_not_touch_controls(self):
        service = load(OVERRIDE)["services"]["gameserver-dotnet"]
        for key in ANCHOR_KEYS + ("pids_limit", "privileged", "network_mode"):
            with self.subTest(key=key):
                self.assertNotIn(key, service)

    def test_anchor_copies_are_identical(self):
        # YAML anchors do not cross files; the comment in each file says "keep identical".
        self.assertEqual(load(BASE)["x-gameserver-hardening"], load(OVERRIDE)["x-gameserver-hardening-override"])

    def test_no_file_weakens_isolation(self):
        for filename in FILES:
            for name, service in load(filename)["services"].items():
                with self.subTest(file=filename, service=name):
                    if "gameserver" in name:
                        self.assertNotIn("privileged", service)
                        self.assertNotIn("cap_add", service)
                        self.assertNotIn("pid", service)
                        self.assertNotIn("ipc", service)
                    self.assertFalse([o for o in service.get("security_opt", []) if "unconfined" in o])

    def test_networks(self):
        networks = load(BASE)["networks"]
        self.assertIs(networks["gameserver-data"]["internal"], True)
        edge = networks["gameserver-edge"]
        self.assertNotEqual(edge.get("internal"), True, "edge must publish the UDP port")
        self.assertEqual(edge["driver_opts"]["com.docker.network.bridge.enable_ip_masquerade"], "false")

    def test_data_services_join_data_network_and_keep_default(self):
        services = load(BASE)["services"]
        for name in DATA_SERVICES:
            with self.subTest(service=name):
                self.assertEqual(network_names(services[name]), ["default", "gameserver-data"])

    def test_only_allowlisted_services_join_the_data_network(self):
        # Allowlist: redis, postgres-game, nakama, lgtm (and the game servers).
        for filename in FILES:
            for name, service in load(filename)["services"].items():
                if name in DATA_SERVICES or "gameserver" in name:
                    continue
                with self.subTest(file=filename, service=name):
                    self.assertNotIn("gameserver-data", network_names(service))
                    self.assertNotIn("gameserver-edge", network_names(service))

    def test_snapshot_trace_comment_names_tmp(self):
        for filename in FILES:
            self.assertIn("path must be under /tmp", (DEPLOY / filename).read_text(encoding="utf-8"))


class RuntimeHardeningComposeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        docker = shutil.which("docker")
        if not docker:
            raise unittest.SkipTest("docker compose unavailable")
        result = subprocess.run([docker, "compose", "version"], capture_output=True, text=True)
        if result.returncode:
            raise unittest.SkipTest("docker compose unavailable: " + result.stderr)
        cls.docker = docker

    def render(self, override):
        command = [self.docker, "compose", "--env-file", str(DEPLOY / ".env.example"), "-f", str(DEPLOY / BASE)]
        if override:
            command += ["-f", str(DEPLOY / OVERRIDE)]
        command += ["--profile", "*", "config", "--format", "json"]
        result = subprocess.run(command, capture_output=True, text=True, timeout=60)
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def check(self, override, expected):
        config = self.render(override)
        servers = game_servers(config)
        self.assertEqual(set(servers), expected)
        for name, service in servers.items():
            with self.subTest(service=name):
                check_hardened(self, name, service, config["networks"])
        for name in DATA_SERVICES:
            with self.subTest(service=name):
                self.assertEqual(set(network_names(config["services"][name])), {"default", "gameserver-data"})

    def test_base_rendered(self):
        self.check(False, {"gameserver-dotnet"})

    def test_override_rendered(self):
        self.check(True, {"gameserver-dotnet", "gameserver-dotnet-map02"})


def hardened_service():
    return {
        "image": "rpg-mmo/gameserver-dotnet:dev",
        "user": "65532:65532",
        "read_only": True,
        "tmpfs": ["/tmp:rw,noexec,nosuid,nodev,size=16m"],
        "cap_drop": ["ALL"],
        "security_opt": ["no-new-privileges:true"],
        "networks": {"gameserver-data": None, "gameserver-edge": None},
        "deploy": {"resources": {"limits": {"cpus": 1, "memory": "268435456", "pids": 256}}},
    }


def hardened_config():
    # Rendered shape, including the top-level x-* keys preflight must ignore.
    return {
        "x-gameserver-hardening": {"user": "65532:65532"},
        "x-gameserver-hardening-override": {"user": "65532:65532"},
        "services": {
            "gameserver-dotnet": hardened_service(),
            "redis": {"image": "redis:7", "networks": {"default": None, "gameserver-data": None},
                      "deploy": {"resources": {"limits": {"cpus": 1, "memory": "1"}}}},
        },
        "networks": {"default": {"name": "p_default"},
                     "gameserver-data": {"name": "p_gameserver-data", "internal": True},
                     "gameserver-edge": {"name": "p_gameserver-edge"}},
    }


def mutate_remove(key):
    def apply(service):
        del service[key]
    return apply


def mutate_set(key, value):
    def apply(service):
        service[key] = value
    return apply


def mutate_pids_limit_form(service):
    del service["deploy"]["resources"]["limits"]["pids"]
    service["pids_limit"] = 256


def mutate_networks(networks):
    return mutate_set("networks", networks)


# name -> (mutation, text the failure must contain)
FAILURES = {
    "user unset": (mutate_remove("user"), "runs as root or has no user set"),
    "user root": (mutate_set("user", "root"), "runs as root"),
    "user 0:0": (mutate_set("user", "0:0"), "runs as root"),
    "read_only false": (mutate_set("read_only", False), "read_only is not true"),
    "read_only unset": (mutate_remove("read_only"), "read_only is not true"),
    "cap_drop unset": (mutate_remove("cap_drop"), "cap_drop does not contain ALL"),
    "cap_drop partial": (mutate_set("cap_drop", ["NET_RAW"]), "cap_drop does not contain ALL"),
    "no-new-privileges unset": (mutate_remove("security_opt"), "lacks no-new-privileges:true"),
    "no-new-privileges false": (mutate_set("security_opt", ["no-new-privileges:false"]),
                                "lacks no-new-privileges:true"),
    "seccomp unconfined": (mutate_set("security_opt", ["no-new-privileges:true", "seccomp:unconfined"]),
                           "disables the default seccomp profile"),
    "seccomp unconfined with equals": (mutate_set("security_opt", ["no-new-privileges:true", "seccomp=unconfined"]),
                                       "disables the default seccomp profile"),
    "pids unset": (lambda s: s["deploy"]["resources"]["limits"].pop("pids"), "no pids limit"),
    "pids unlimited": (lambda s: s["deploy"]["resources"]["limits"].update(pids=-1), "no pids limit"),
    "tmpfs elsewhere": (mutate_set("tmpfs", ["/tmp:rw", "/var/cache:rw"]), "writable path /var/cache"),
    "writable bind": (mutate_set("volumes", [{"type": "bind", "source": "/srv", "target": "/data"}]),
                      "writable path /data"),
    "writable volume": (mutate_set("volumes", [{"type": "volume", "source": "v", "target": "/var/lib/x",
                                                "read_only": False}]), "writable path /var/lib/x"),
    "tmpfs volume elsewhere": (mutate_set("volumes", [{"type": "tmpfs", "target": "/run"}]),
                               "writable path /run"),
    "on default": (mutate_networks({"default": None, "gameserver-data": None, "gameserver-edge": None}),
                   "attached to `default`"),
    "no networks": (mutate_remove("networks"), "attached to no network"),
    "only non-internal network": (mutate_networks({"gameserver-edge": None}), "no internal network"),
    "host network": (mutate_set("network_mode", "host"), "bypasses the internal network"),
}


@unittest.skipUnless(find_bash(), "bash unavailable")
class RuntimeHardeningPreflightTests(unittest.TestCase):
    def run_preflight(self, config, mode="ok"):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shutil.copyfile(DEPLOY / "preflight-isolation.sh", root / "preflight-isolation.sh")
            (root / BASE).write_text("services: {}\n", encoding="utf-8")
            (root / OVERRIDE).write_text("services: {}\n", encoding="utf-8")
            (root / "config.json").write_text("{" if mode == "invalid" else json.dumps(config), encoding="utf-8")
            (root / "environments.tsv").write_text(
                "test\t" + root.as_posix() + "\tproject\tprefix\t\n", encoding="utf-8")
            docker = root / "docker"
            docker.write_text(
                '#!/usr/bin/env bash\n'
                'if [ "$1" = compose ]; then\n'
                '  if [ "$2" = version ]; then exit %d; fi\n' % (1 if mode == "no-compose" else 0) +
                ('  exit 1\n' if mode == "fail" else '  cat config.json\n') +
                'fi\n', encoding="utf-8", newline="\n")
            python = root / "python3"
            python.write_text('#!/usr/bin/env bash\nexec ' + shlex.quote(Path(sys.executable).as_posix()) +
                              ' "$@"\n', encoding="utf-8", newline="\n")
            docker.chmod(0o755)
            python.chmod(0o755)
            env = dict(os.environ, DEPLOY_ENVIRONMENT="test", RPG_DEPLOY_DIR=root.as_posix(),
                       COMPOSE_PROJECT_NAME="project", COMPOSE_NAME_PREFIX="prefix", ISOLATION_PORTS="")
            # Bash's PWD uses /c/... on Windows; a C:/... PATH entry would split
            # at the drive-letter colon and hide the Docker/Python shims.
            result = subprocess.run([find_bash(), "-c", 'export PATH="$PWD:$PATH"; bash preflight-isolation.sh'],
                                    cwd=root, env=env, capture_output=True, text=True, timeout=30)
            return result

    def test_hardened_stack_passes(self):
        result = self.run_preflight(hardened_config())
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("game server gameserver-dotnet: hardened", result.stdout)
        self.assertNotIn("::error::", result.stdout)

    def test_x_keys_are_ignored(self):
        config = hardened_config()
        config["x-gameserver-hardening"] = {"user": "root", "privileged": True}
        result = self.run_preflight(config)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_pids_limit_form_is_accepted(self):
        config = hardened_config()
        mutate_pids_limit_form(config["services"]["gameserver-dotnet"])
        result = self.run_preflight(config)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_stack_without_game_server_passes(self):
        config = hardened_config()
        del config["services"]["gameserver-dotnet"]
        result = self.run_preflight(config)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("no game server service in this stack", result.stdout)

    def test_each_failure_mode_fails(self):
        for label, (mutation, expected) in FAILURES.items():
            with self.subTest(control=label):
                config = hardened_config()
                mutation(config["services"]["gameserver-dotnet"])
                result = self.run_preflight(config)
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn("::error::game server gameserver-dotnet: ", result.stdout)
                self.assertIn(expected, result.stdout)
                self.assertIn("isolation preflight FAILED", result.stdout)

    def test_failure_is_detected_by_image_name(self):
        config = hardened_config()
        config["services"]["worker"] = config["services"].pop("gameserver-dotnet")
        config["services"]["worker"]["read_only"] = False
        result = self.run_preflight(config)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("::error::game server worker: read_only is not true", result.stdout)

    def test_second_game_server_is_checked_too(self):
        config = hardened_config()
        config["services"]["gameserver-dotnet-map02"] = copy.deepcopy(config["services"]["gameserver-dotnet"])
        config["services"]["gameserver-dotnet-map02"]["cap_drop"] = []
        result = self.run_preflight(config)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("::error::game server gameserver-dotnet-map02: cap_drop", result.stdout)
        self.assertNotIn("::error::game server gameserver-dotnet: ", result.stdout)

    def test_failed_render_is_skipped(self):
        result = self.run_preflight(hardened_config(), mode="fail")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("game server hardening check skipped: docker compose config failed", result.stdout)

    def test_invalid_json_is_skipped(self):
        result = self.run_preflight(None, mode="invalid")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("game server hardening check skipped: unable to parse compose JSON", result.stdout)

    def test_compose_unavailable_is_skipped(self):
        result = self.run_preflight(hardened_config(), mode="no-compose")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("game server hardening check skipped: docker compose unavailable", result.stdout)

    def test_real_compose_files_pass_preflight(self):
        if not shutil.which("docker") or subprocess.run(
                ["docker", "compose", "version"], capture_output=True).returncode:
            self.skipTest("docker compose unavailable")
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for name in (*FILES, "preflight-isolation.sh", ".env.example"):
                shutil.copyfile(DEPLOY / name, root / name)
            shutil.copyfile(DEPLOY / ".env.example", root / ".env")
            env = dict(os.environ, DEPLOY_ENVIRONMENT="test", RPG_DEPLOY_DIR=root.as_posix(),
                       COMPOSE_PROJECT_NAME="project", COMPOSE_NAME_PREFIX="prefix", ISOLATION_PORTS="")
            result = subprocess.run([find_bash(), "preflight-isolation.sh"], cwd=root, env=env,
                                    capture_output=True, text=True, timeout=90)
            self.assertNotIn("game server hardening check skipped", result.stdout)
            self.assertNotIn("::error::game server", result.stdout)
            self.assertIn("game server gameserver-dotnet-map02: hardened", result.stdout)
            self.assertIn("game server gameserver-dotnet: hardened", result.stdout)


if __name__ == "__main__":
    unittest.main()
