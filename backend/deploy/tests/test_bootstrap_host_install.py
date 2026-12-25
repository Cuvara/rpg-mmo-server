"""Offline contract for the bootstrap `files` phase host-installer step.

bootstrap.sh runs install-disk-hygiene.sh and install-burn-in-collect.sh with
--root into a staging tree and copies their public files into the host. The
journald drop-in and the docker json-file log caps must survive that copy on a
fresh or rebuilt VM, and daemon.json must be merged into the host's own file,
never replace it. These tests extract the real step from bootstrap.sh and drive
it against a fake host root with fake systemctl, docker and dockerd.
"""

import json
import os
import pathlib
import re
import subprocess
import sys
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix

BOOTSTRAP = DEPLOY / "aws" / "bootstrap" / "bootstrap.sh"
REPO_ROOT = DEPLOY.parents[1]
BLOCK = re.compile(
    r"# --- host installer staging \(tests extract this block\) ---\n(.*?)"
    r"# --- end host installer staging ---", re.S)

JOURNALD = "etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf"
DAEMON = "etc/docker/daemon.json"
CAPS = {"log-driver": "json-file", "log-opts": {"max-size": "50m", "max-file": "3"}}

HARNESS = r'''
set -euo pipefail
REPO_ROOT="$1"; HOST_ROOT="$2"; STAGE="$3"; LOG="$4"
CONTAINER=${TEST_CONTAINER:-0}
die() { echo "die: $*" >&2; exit 1; }
note() { echo "bootstrap: $*"; }
copy_file() {
  local mode=${3:-0755}
  mkdir -p -- "$(dirname -- "$2")"
  install -m "$mode" "$1" "$2"
  echo "copy $mode ${2#"$HOST_ROOT"}" >> "$LOG"
}
ensure_dir() { mkdir -p -- "$1"; }
source "$BLOCK_FILE"
stage_host_installers "$STAGE" "$HOST_ROOT"
install_staged_host_files "$STAGE" "$HOST_ROOT"
'''


@unittest.skipUnless(BASH, "bash is not available")
class HostInstallTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        base = pathlib.Path(self.tmp.name)
        self.host = base / "host"
        self.host.mkdir()
        self.bin = base / "bin"
        self.bin.mkdir()
        self.log = base / "copies.log"
        self.calls = base / "calls.log"
        self.block = base / "block.sh"
        match = BLOCK.search(BOOTSTRAP.read_text(encoding="utf-8"))
        self.assertIsNotNone(match, "bootstrap.sh lost its host installer staging block")
        self.write(self.block, match.group(1))
        self.harness = base / "harness.sh"
        self.write(self.harness, HARNESS)
        calls = posix(self.calls)
        self.shim("systemctl", 'echo "systemctl $*" >> "%s"\n'
                  '[ "$1" = is-active ] && [ "${FAKE_DOCKER_ACTIVE:-1}" = 0 ] && exit 3\nexit 0' % calls)
        self.shim("docker", 'echo "docker $*" >> "%s"\n'
                  'if [ "$1" = ps ]; then\n  [ "${FAKE_DOCKER_PS_FAIL:-0}" = 1 ] && exit 1\n'
                  '  printf "%%s" "${FAKE_DOCKER_PS:-}"\nfi\nexit 0' % calls)
        self.shim("dockerd", 'echo "dockerd $*" >> "%s"\n[ "${FAKE_DOCKERD_REJECT:-0}" = 1 ] && exit 1\nexit 0' % calls)
        # The host python3 may be a broken Store alias.
        self.shim("python3", 'exec "%s" "$@"' % posix(pathlib.Path(sys.executable)))

    def shim(self, name, body):
        path = self.bin / name
        path.write_text("#!/bin/sh\n%s\n" % body, encoding="utf-8", newline="\n")
        path.chmod(0o755)

    @staticmethod
    def write(path, text):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8", newline="\n")

    def run_step(self, **extra):
        stage = self.host.parent / ("stage-%d" % len(list(self.host.parent.glob("stage-*"))))
        env = dict(os.environ)
        env["PATH"] = posix(self.bin) + os.pathsep + env.get("PATH", "")
        env["DISK_HYGIENE_PYTHON"] = posix(self.bin / "python3")
        env["BLOCK_FILE"] = posix(self.block)
        env.update({key: str(value) for key, value in extra.items()})
        return subprocess.run(
            [BASH, posix(self.harness), posix(REPO_ROOT), posix(self.host), posix(stage / "host-install"),
             posix(self.log)],
            env=env, capture_output=True, text=True, timeout=120)

    def copies(self):
        return self.log.read_text(encoding="utf-8").splitlines() if self.log.exists() else []

    def systemctl_calls(self):
        if not self.calls.exists():
            return []
        return [line for line in self.calls.read_text(encoding="utf-8").splitlines()
                if line.startswith("systemctl ") and "is-active" not in line]

    def daemon(self):
        return json.loads((self.host / DAEMON).read_text(encoding="utf-8"))

    def test_fresh_vm_keeps_the_log_caps(self):
        result = self.run_step()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual((self.host / JOURNALD).read_text(encoding="utf-8"),
                         "[Journal]\nSystemMaxUse=200M\n")
        self.assertEqual(self.daemon(), CAPS)
        self.assertIn("copy 0644 /" + JOURNALD, self.copies())
        self.assertIn("copy 0644 /" + DAEMON, self.copies())
        # The pre-existing public files still land with their old modes.
        self.assertIn("copy 0755 /usr/local/sbin/rpg-disk-hygiene", self.copies())
        self.assertIn("copy 0644 /etc/systemd/system/rpg-disk-hygiene.timer", self.copies())
        self.assertIn("copy 0644 /etc/rpg-mmo/disk-hygiene.env", self.copies())
        # Fresh VM: journald restarts, dockerd is idle so it restarts too.
        self.assertIn("systemctl restart systemd-journald", self.systemctl_calls())
        self.assertIn("systemctl restart docker.service", self.systemctl_calls())

    def test_existing_daemon_json_is_merged_not_replaced(self):
        self.write(self.host / DAEMON, json.dumps({"live-restore": True, "log-level": "warn"}))
        result = self.run_step()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual(self.daemon(), dict(CAPS, **{"live-restore": True, "log-level": "warn"}))

    def test_daemon_json_with_log_settings_is_kept_and_docker_not_restarted(self):
        original = json.dumps({"log-driver": "local", "log-opts": {"max-size": "5m"}})
        self.write(self.host / DAEMON, original)
        result = self.run_step()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual((self.host / DAEMON).read_text(encoding="utf-8"), original)
        self.assertNotIn("copy 0644 /" + DAEMON, self.copies())
        self.assertNotIn("systemctl restart docker.service", self.systemctl_calls())
        self.assertIn("copy 0644 /" + JOURNALD, self.copies())

    def test_rerun_changes_and_restarts_nothing(self):
        self.assertEqual(self.run_step().returncode, 0)
        self.log.unlink()
        self.calls.unlink()
        result = self.run_step()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertNotIn("copy 0644 /" + JOURNALD, self.copies())
        self.assertNotIn("copy 0644 /" + DAEMON, self.copies())
        self.assertEqual(self.systemctl_calls(), [])

    def test_running_containers_block_the_docker_restart(self):
        result = self.run_step(FAKE_DOCKER_PS="abc123\n")
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual(self.daemon(), CAPS)
        self.assertNotIn("systemctl restart docker.service", self.systemctl_calls())
        self.assertIn("dockerd not restarted", result.stdout)

    def test_failing_docker_ps_blocks_the_docker_restart(self):
        result = self.run_step(FAKE_DOCKER_PS_FAIL=1)
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertNotIn("systemctl restart docker.service", self.systemctl_calls())

    def test_stopped_docker_is_not_restarted(self):
        result = self.run_step(FAKE_DOCKER_ACTIVE=0)
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertNotIn("systemctl restart docker.service", self.systemctl_calls())

    def test_container_rehearsal_restarts_nothing(self):
        result = self.run_step(TEST_CONTAINER=1)
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        self.assertEqual(self.daemon(), CAPS)
        self.assertEqual(self.systemctl_calls(), [])

    def test_rejected_daemon_json_is_never_installed(self):
        original = json.dumps({"live-restore": True})
        self.write(self.host / DAEMON, original)
        result = self.run_step(FAKE_DOCKERD_REJECT=1)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("dockerd --validate rejected", result.stderr)
        self.assertEqual((self.host / DAEMON).read_text(encoding="utf-8"), original)
        self.assertNotIn("copy 0644 /" + DAEMON, self.copies())
        self.assertNotIn("systemctl restart docker.service", self.systemctl_calls())

    def test_invalid_daemon_json_refuses_the_whole_step(self):
        self.write(self.host / DAEMON, "{not json")
        result = self.run_step()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual((self.host / DAEMON).read_text(encoding="utf-8"), "{not json")
        self.assertEqual(self.copies(), [])


@unittest.skipUnless(BASH, "bash is not available")
class PhaseWiringTests(unittest.TestCase):
    def test_files_phase_calls_the_step_and_dry_run_names_both_files(self):
        text = BOOTSTRAP.read_text(encoding="utf-8")
        self.assertIn('stage_host_installers "$TEMP_DIR/host-install"', text)
        self.assertIn('install_staged_host_files "$TEMP_DIR/host-install"', text)
        result = subprocess.run([BASH, posix(BOOTSTRAP), "--dry-run", "--phase", "files"],
                                capture_output=True, text=True, timeout=120)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("/etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf", result.stdout)
        self.assertIn("/etc/docker/daemon.json", result.stdout)


if __name__ == "__main__":
    unittest.main()
