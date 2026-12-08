"""Offline resource limits contracts, runnable by pytest and unittest discovery.

Compose rendering reads .env.example explicitly and never starts containers.
Preflight cases use an isolated directory and a read-only Docker shim.
"""

import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import unittest

import yaml

DEPLOY = Path(__file__).resolve().parent.parent
FILES = ("docker-compose.yml", "docker-compose.override.yml")
FALLBACK = re.compile(r"\$\{([A-Z_]+_(CPU|MEM)_LIMIT):-([^}]+)\}")


def find_bash():
    if os.name == "nt":
        candidate = Path("C:/Program Files/Git/bin/bash.exe")
        return str(candidate) if candidate.exists() else None
    return shutil.which("bash")


def defaults():
    return dict(re.findall(r"^([A-Z_]+)=([^\n]*)$",
                           (DEPLOY / ".env.example").read_text(encoding="utf-8"), re.M))


def memory_bytes(value):
    match = re.fullmatch(r"([0-9]+(?:\.[0-9]+)?)([KMG])", value, re.I)
    if not match:
        raise ValueError("Invalid Compose memory default: " + value)
    return float(match[1]) * 1024 ** ("KMG".index(match[2].upper()) + 1)


class ResourceLimitsStaticTests(unittest.TestCase):
    def check_file(self, filename):
        services = yaml.safe_load((DEPLOY / filename).read_text(encoding="utf-8"))["services"]
        self.assertTrue(services)
        env = defaults()
        for name, service in services.items():
            with self.subTest(file=filename, service=name):
                limits = service["deploy"]["resources"]["limits"]
                self.assertNotIn("mem_limit", service)
                self.assertNotIn("cpus", service)
                for field, suffix in (("cpus", "CPU"), ("memory", "MEM")):
                    match = FALLBACK.fullmatch(limits[field])
                    self.assertIsNotNone(match, limits[field])
                    self.assertEqual(match[2], suffix)
                    self.assertEqual(env[match[1]], match[3])
                    if field == "cpus":
                        self.assertGreater(float(match[3]), 0)

    def test_base_defaults(self):
        self.check_file(FILES[0])

    def test_override_defaults(self):
        self.check_file(FILES[1])

    def test_memory_defaults_and_redis_headroom(self):
        memories = {key: memory_bytes(value) for key, value in defaults().items()
                    if key.endswith("_MEM_LIMIT")}
        self.assertTrue(memories)
        for key, value in memories.items():
            with self.subTest(key=key):
                self.assertGreater(value, 0)
        self.assertGreater(memories["REDIS_MEM_LIMIT"], 128 * 1024 * 1024)


class ResourceLimitsComposeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        docker = shutil.which("docker")
        if not docker:
            raise unittest.SkipTest("docker compose unavailable")
        result = subprocess.run([docker, "compose", "version"], capture_output=True, text=True)
        if result.returncode:
            raise unittest.SkipTest("docker compose unavailable: " + result.stderr)
        cls.docker = docker

    def check_config(self, override):
        command = [self.docker, "compose", "--env-file", str(DEPLOY / ".env.example"),
                   "-f", str(DEPLOY / FILES[0])]
        expected = set()
        for filename in FILES[:2 if override else 1]:
            expected.update(yaml.safe_load((DEPLOY / filename).read_text(encoding="utf-8"))["services"])
        if override:
            command += ["-f", str(DEPLOY / FILES[1])]
        command += ["--profile", "*", "config", "--format", "json"]
        result = subprocess.run(command, capture_output=True, text=True, timeout=60)
        self.assertEqual(result.returncode, 0, result.stderr)
        services = json.loads(result.stdout)["services"]
        self.assertEqual(set(services), expected)
        for name, service in services.items():
            with self.subTest(service=name):
                limits = service["deploy"]["resources"]["limits"]
                self.assertGreater(float(limits["cpus"]), 0)
                self.assertGreater(int(limits["memory"]), 0)

    def test_base_config(self):
        self.check_config(False)

    def test_override_config(self):
        self.check_config(True)


@unittest.skipUnless(find_bash(), "bash unavailable")
class ResourceLimitsPreflightTests(unittest.TestCase):
    def run_preflight(self, collision=False, mode="ok"):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shutil.copyfile(DEPLOY / "preflight-isolation.sh", root / "preflight-isolation.sh")
            config = {"services": {
                "limited": {"image": "alpine", "deploy": {"resources": {
                    "limits": {"cpus": "0.25", "memory": 67108864}}}},
                "unlimited": {"image": "alpine", "deploy": {"resources": {
                    "limits": {"cpus": "0.25", "memory": 67108864}}}},
            }}
            del config["services"]["unlimited"]["deploy"]["resources"]["limits"]
            (root / FILES[0]).write_text(yaml.safe_dump(config), encoding="utf-8")
            (root / FILES[1]).write_text("services: {}\n", encoding="utf-8")
            (root / "config.json").write_text(json.dumps(config) if mode != "invalid" else "{", encoding="utf-8")
            (root / "environments.tsv").write_text(
                "test\t" + root.as_posix() + "\tproject\tprefix\t\n" +
                ("other\t/other\tproject\tother\t\n" if collision else ""), encoding="utf-8")
            docker = root / "docker"
            docker.write_text(
                '#!/usr/bin/env bash\n'
                'if [ "$1" = compose ]; then\n'
                '  if [ "$2" = version ]; then exit 0; fi\n'
                '  printf "%s\\n" "$*" > compose-args\n'
                + ('  exit 1\n' if mode == "fail" else '  cat config.json\n') +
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
            command = 'export PATH="$PWD:$PATH"; bash preflight-isolation.sh'
            result = subprocess.run([find_bash(), "-c", command], cwd=root, env=env,
                                    capture_output=True, text=True, timeout=30)
            args_path = root / "compose-args"
            self.assertTrue(args_path.exists(),
                            "Docker shim did not record Compose arguments. "
                            f"Exit code: {result.returncode}\n"
                            f"stdout:\n{result.stdout}\nstderr:\n{result.stderr}")
            args = args_path.read_text(encoding="utf-8")
            self.assertIn("-f docker-compose.yml -f docker-compose.override.yml --profile * config --format json", args)
            return result

    def test_missing_limits_warn_and_preserve_success(self):
        result = self.run_preflight()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("::warning::service unlimited has no resource limit for cpus, memory", result.stdout)
        self.assertNotIn("::warning::service limited ", result.stdout)

    def test_warning_preserves_existing_failure(self):
        result = self.run_preflight(collision=True)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("::warning::service unlimited", result.stdout)
        self.assertIn("reserved for environment 'other'", result.stdout)

    def test_failed_render_is_nonfatal(self):
        result = self.run_preflight(mode="fail")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("resource-limit check skipped: docker compose config failed", result.stdout)

    def test_invalid_json_is_nonfatal(self):
        result = self.run_preflight(mode="invalid")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("resource-limit check skipped: unable to parse compose JSON", result.stdout)


if __name__ == "__main__":
    unittest.main()
