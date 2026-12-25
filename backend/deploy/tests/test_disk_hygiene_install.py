"""Offline contract for install-disk-hygiene.sh and the rpg-disk-hygiene systemd units."""

import configparser
import os
import pathlib
import json
import shutil
import subprocess
import sys
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix

INSTALLER = DEPLOY / "host" / "install-disk-hygiene.sh"
SERVICE = DEPLOY / "systemd" / "rpg-disk-hygiene.service"
TIMER = DEPLOY / "systemd" / "rpg-disk-hygiene.timer"
NOTIFIER = DEPLOY / "systemd" / "rpg-notify-failure@.service"
PROBE = DEPLOY / "host" / "disk-hygiene-probe.sh"


def read_unit(path):
    # Unit files allow repeated keys; strict=False keeps the last one.
    parser = configparser.ConfigParser(strict=False, interpolation=None)
    parser.optionxform = str
    parser.read_string(path.read_text(encoding="utf-8"))
    return parser


class UnitFileTests(unittest.TestCase):
    def test_service_keys(self):
        unit = read_unit(SERVICE)
        service = unit["Service"]
        self.assertEqual(service["Type"], "oneshot")
        self.assertEqual(service["ExecStart"], "/usr/local/sbin/rpg-disk-hygiene --apply")
        self.assertEqual(service["EnvironmentFile"], "-/etc/rpg-mmo/disk-hygiene.env")
        self.assertEqual(service["Nice"], "10")
        self.assertEqual(service["IOSchedulingClass"], "idle")
        self.assertIn("docker.service", unit["Unit"]["After"])

    def test_service_notifies_on_failure_and_the_installer_provides_the_notifier(self):
        unit = read_unit(SERVICE)
        self.assertEqual(unit["Unit"]["OnFailure"], "rpg-notify-failure@%n.service")
        self.assertNotIn("OnFailure", TIMER.read_text(encoding="utf-8"))
        self.assertTrue(NOTIFIER.is_file())
        installer = INSTALLER.read_text(encoding="utf-8")
        self.assertIn("rpg-notify-failure@.service", installer)

    def test_timer_keys(self):
        unit = read_unit(TIMER)
        timer = unit["Timer"]
        self.assertEqual(timer["OnCalendar"], "*-*-* 08,20:30:00 UTC")
        self.assertEqual(timer["Persistent"], "true")
        self.assertEqual(timer["RandomizedDelaySec"], "15m")
        self.assertEqual(timer["Unit"], "rpg-disk-hygiene.service")
        self.assertEqual(unit["Install"]["WantedBy"], "timers.target")


@unittest.skipUnless(BASH, "bash is not available")
class InstallerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        base = pathlib.Path(self.tmp.name)
        # A private copy of the deploy tree: the installer resolves its sources
        # relative to itself. disk-hygiene.sh is an opaque fixture here.
        self.tree = base / "deploy"
        (self.tree / "host").mkdir(parents=True)
        (self.tree / "systemd").mkdir()
        shutil.copy(INSTALLER, self.tree / "host" / "install-disk-hygiene.sh")
        shutil.copy(SERVICE, self.tree / "systemd" / SERVICE.name)
        shutil.copy(TIMER, self.tree / "systemd" / TIMER.name)
        shutil.copy(NOTIFIER, self.tree / "systemd" / NOTIFIER.name)
        shutil.copy(PROBE, self.tree / "host" / PROBE.name)
        self.script_src = self.tree / "host" / "disk-hygiene.sh"
        self.env_src = self.tree / "host" / "disk-hygiene.env.example"
        self.write(self.script_src, "#!/usr/bin/env bash\necho v1\n")
        self.write(self.env_src, "DISK_HYGIENE_JOURNAL_MAX=200M\n")
        self.root = base / "root"
        self.root.mkdir()
        # Fake systemctl logs every call.
        self.bin = base / "bin"
        self.bin.mkdir()
        self.calls = base / "systemctl.log"
        fake = self.bin / "systemctl"
        fake.write_text('#!/bin/sh\necho "$@" >> "%s"\n' % posix(self.calls),
                        encoding="utf-8", newline="\n")
        fake.chmod(0o755)
        # python3 shim: the host python3 may be a broken Store alias.
        self.write_shim("python3", 'exec "%s" "$@"' % posix(pathlib.Path(sys.executable)))

    def write_shim(self, name, body):
        shim = self.bin / name
        shim.write_text("#!/bin/sh\n%s\n" % body, encoding="utf-8", newline="\n")
        shim.chmod(0o755)

    @staticmethod
    def write(path, text):
        path.write_text(text, encoding="utf-8", newline="\n")

    def run_install(self, *args, use_root=True):
        env = dict(os.environ)
        env["PATH"] = posix(self.bin) + os.pathsep + env.get("PATH", "")
        env["DISK_HYGIENE_PYTHON"] = posix(self.bin / "python3")
        cmd = [BASH, posix(self.tree / "host" / "install-disk-hygiene.sh")]
        if use_root:
            cmd += ["--root", posix(self.root)]
        cmd += list(args)
        return subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=60)

    def dest(self, rel):
        return self.root / rel

    def files(self):
        return sorted(p.relative_to(self.root).as_posix()
                      for p in self.root.rglob("*") if p.is_file())

    def systemctl_calls(self):
        if not self.calls.exists():
            return []
        return self.calls.read_text(encoding="utf-8").splitlines()

    def test_fresh_install(self):
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.files(), [
            "etc/docker/daemon.json",
            "etc/rpg-mmo/disk-hygiene.env",
            "etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf",
            "etc/systemd/system/rpg-disk-hygiene.service",
            "etc/systemd/system/rpg-disk-hygiene.timer",
            "etc/systemd/system/rpg-notify-failure@.service",
            "usr/local/sbin/rpg-disk-hygiene",
            "usr/local/sbin/rpg-disk-hygiene-probe",
        ])
        self.assertEqual(self.dest("etc/systemd/system/rpg-notify-failure@.service").read_bytes(),
                         NOTIFIER.read_bytes())
        self.assertEqual(self.dest("usr/local/sbin/rpg-disk-hygiene").read_text(),
                         self.script_src.read_text())
        self.assertEqual(self.dest("etc/systemd/system/rpg-disk-hygiene.timer").read_bytes(),
                         TIMER.read_bytes())
        self.assertEqual(self.dest("etc/rpg-mmo/disk-hygiene.env").read_text(),
                         self.env_src.read_text())
        for label in ("script", "probe", "service", "timer", "notifier", "env"):
            self.assertIn(label + ": installed", result.stdout)
        if os.name == "posix":
            mode = self.dest("usr/local/sbin/rpg-disk-hygiene").stat().st_mode & 0o777
            self.assertEqual(mode, 0o755)
        # --root never touches systemctl.
        self.assertEqual(self.systemctl_calls(), [])
        self.assertIn("systemctl: skipped", result.stdout)

    def test_second_run_is_unchanged(self):
        self.assertEqual(self.run_install().returncode, 0)
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("script: unchanged", result.stdout)
        self.assertIn("service: unchanged", result.stdout)
        self.assertIn("timer: unchanged", result.stdout)
        self.assertNotIn("installed", result.stdout)
        self.assertNotIn("updated", result.stdout)
        self.assertIn("nothing changed", result.stdout)

    def test_existing_env_is_never_overwritten(self):
        env_dst = self.dest("etc/rpg-mmo/disk-hygiene.env")
        env_dst.parent.mkdir(parents=True)
        self.write(env_dst, "DISK_HYGIENE_JOURNAL_MAX=50M\n")
        for _ in range(2):
            result = self.run_install()
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("env: kept", result.stdout)
        self.assertEqual(env_dst.read_text(), "DISK_HYGIENE_JOURNAL_MAX=50M\n")
        # Even a changed example does not replace operator edits.
        self.write(self.env_src, "DISK_HYGIENE_JOURNAL_MAX=999M\n")
        self.assertEqual(self.run_install().returncode, 0)
        self.assertEqual(env_dst.read_text(), "DISK_HYGIENE_JOURNAL_MAX=50M\n")

    NOTIFIER_DST = "etc/systemd/system/rpg-notify-failure@.service"

    def test_existing_notifier_unit_is_left_untouched(self):
        # Other units on the VM use it, and it carries a host-specific RPG_DEPLOY_DIR line.
        dst = self.dest(self.NOTIFIER_DST)
        dst.parent.mkdir(parents=True)
        host_copy = NOTIFIER.read_text(encoding="utf-8").replace(
            "/opt/rpg-mmo/deploy", "/home/ubuntu/rpg/deploy")
        self.write(dst, host_copy)
        for _ in range(2):
            result = self.run_install()
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("notifier: kept", result.stdout)
            self.assertEqual(dst.read_text(encoding="utf-8"), host_copy)
        # A changed source does not replace the host copy either.
        self.write(self.tree / "systemd" / NOTIFIER.name, "[Unit]\nDescription=changed\n")
        self.assertEqual(self.run_install().returncode, 0)
        self.assertEqual(dst.read_text(encoding="utf-8"), host_copy)

    def test_dry_run_announces_the_notifier_and_writes_nothing(self):
        result = self.run_install("--dry-run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("notifier: would be installed (dry run)", result.stdout)
        self.assertFalse(self.dest(self.NOTIFIER_DST).exists())

    def test_changed_script_is_updated(self):
        self.assertEqual(self.run_install().returncode, 0)
        self.write(self.script_src, "#!/usr/bin/env bash\necho v2\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("script: updated", result.stdout)
        self.assertIn("service: unchanged", result.stdout)
        self.assertIn("v2", self.dest("usr/local/sbin/rpg-disk-hygiene").read_text())

    def test_dry_run_writes_nothing(self):
        result = self.run_install("--dry-run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.files(), [])
        self.assertIn("would be installed", result.stdout)

    def test_dry_run_reports_update_but_keeps_old_file(self):
        self.assertEqual(self.run_install().returncode, 0)
        self.write(self.script_src, "#!/usr/bin/env bash\necho v2\n")
        result = self.run_install("--dry-run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("script: would be updated", result.stdout)
        self.assertIn("v1", self.dest("usr/local/sbin/rpg-disk-hygiene").read_text())

    def test_dry_run_without_root_runs_no_systemctl(self):
        result = self.run_install("--dry-run", use_root=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.systemctl_calls(), [])
        self.assertIn("systemctl: would run", result.stdout)

    def test_unknown_argument_is_usage_error(self):
        result = self.run_install("--bogus")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(self.files(), [])

    def test_missing_source_fails_without_writing(self):
        self.script_src.unlink()
        result = self.run_install()
        self.assertEqual(result.returncode, 1)
        self.assertIn("missing source file", result.stderr)
        self.assertEqual(self.files(), [])

    # --- journald cap -------------------------------------------------

    JOURNALD = "etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf"
    DAEMON = "etc/docker/daemon.json"
    LOG_CAPS = {"log-driver": "json-file",
                "log-opts": {"max-size": "50m", "max-file": "3"}}

    def test_journald_dropin_exact_content_and_idempotent(self):
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("journald: installed", result.stdout)
        self.assertEqual(self.dest(self.JOURNALD).read_bytes(),
                         b"[Journal]\nSystemMaxUse=200M\n")
        if os.name == "posix":
            self.assertEqual(self.dest(self.JOURNALD).stat().st_mode & 0o777, 0o644)
        # --root never restarts anything.
        self.assertIn("journald: restart skipped", result.stdout)
        self.assertEqual(self.systemctl_calls(), [])
        again = self.run_install()
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertIn("journald: unchanged", again.stdout)
        self.assertNotIn("restart", again.stdout)

    def test_changed_journald_dropin_is_updated(self):
        self.assertEqual(self.run_install().returncode, 0)
        self.write(self.dest(self.JOURNALD), "[Journal]\nSystemMaxUse=1G\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("journald: updated", result.stdout)
        self.assertEqual(self.dest(self.JOURNALD).read_bytes(),
                         b"[Journal]\nSystemMaxUse=200M\n")

    def test_dry_run_without_root_only_announces_journald_restart(self):
        result = self.run_install("--dry-run", use_root=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("journald: would restart systemd-journald (dry run)", result.stdout)
        self.assertEqual(self.systemctl_calls(), [])

    # --- docker log caps ----------------------------------------------

    def test_daemon_json_absent_is_written(self):
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("daemon.json: installed", result.stdout)
        self.assertEqual(json.loads(self.dest(self.DAEMON).read_text()), self.LOG_CAPS)
        self.assertIn("dockerd was not restarted", result.stdout)
        again = self.run_install()
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertIn("daemon.json: kept (log settings already present)", again.stdout)
        self.assertEqual(json.loads(self.dest(self.DAEMON).read_text()), self.LOG_CAPS)

    def test_daemon_json_without_log_keys_is_merged(self):
        daemon = self.dest(self.DAEMON)
        daemon.parent.mkdir(parents=True)
        original = {"live-restore": True, "features": {"containerd-snapshotter": True},
                    "dns": ["1.1.1.1"]}
        self.write(daemon, json.dumps(original))
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("daemon.json: updated", result.stdout)
        self.assertIn("dockerd was not restarted", result.stdout)
        merged = json.loads(daemon.read_text())
        self.assertEqual(merged, dict(original, **self.LOG_CAPS))
        self.assertEqual([p for p in self.files() if "rpg-tmp" in p], [])

    def test_daemon_json_with_log_opts_is_kept_byte_identical(self):
        for body in ('{"log-opts":{"max-size":"5m"}}',
                     '{ "log-driver" : "local" ,\n  "dns": [] }\n'):
            with self.subTest(body=body):
                daemon = self.dest(self.DAEMON)
                daemon.parent.mkdir(parents=True, exist_ok=True)
                daemon.write_bytes(body.encode("utf-8"))
                result = self.run_install()
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("daemon.json: kept (log settings already present)", result.stdout)
                self.assertNotIn("dockerd was not restarted", result.stdout)
                self.assertEqual(daemon.read_bytes(), body.encode("utf-8"))

    def test_invalid_daemon_json_refuses_before_writing_anything(self):
        for body in ("{not json", "[1, 2]", '"text"', ""):
            with self.subTest(body=body):
                daemon = self.dest(self.DAEMON)
                daemon.parent.mkdir(parents=True, exist_ok=True)
                daemon.write_bytes(body.encode("utf-8"))
                result = self.run_install()
                self.assertEqual(result.returncode, 1)
                self.assertIn("refusing to change", result.stderr)
                self.assertEqual(self.files(), [self.DAEMON])
                self.assertEqual(daemon.read_bytes(), body.encode("utf-8"))

    def test_missing_python3_refuses_when_daemon_json_exists(self):
        daemon = self.dest(self.DAEMON)
        daemon.parent.mkdir(parents=True)
        self.write(daemon, "{}")
        self.write_shim("python3", "exit 127")
        result = self.run_install()
        self.assertEqual(result.returncode, 1)
        self.assertIn("python3 is required", result.stderr)
        self.assertEqual(self.files(), [self.DAEMON])
        self.assertEqual(daemon.read_text(), "{}")

    def test_missing_python3_is_fine_when_daemon_json_absent(self):
        self.write_shim("python3", "exit 127")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(self.dest(self.DAEMON).read_text()), self.LOG_CAPS)

    def test_no_docker_log_caps_leaves_daemon_json_alone(self):
        result = self.run_install("--no-docker-log-caps")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("daemon.json: skipped (--no-docker-log-caps)", result.stdout)
        self.assertFalse(self.dest(self.DAEMON).exists())
        self.assertTrue(self.dest(self.JOURNALD).exists())
        # An existing file, even an invalid one, is not read or changed.
        daemon = self.dest(self.DAEMON)
        daemon.parent.mkdir(parents=True)
        self.write(daemon, "{not json")
        again = self.run_install("--no-docker-log-caps")
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertEqual(daemon.read_text(), "{not json")

    def test_dry_run_writes_no_docker_or_journald_file(self):
        result = self.run_install("--dry-run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.files(), [])
        self.assertIn("daemon.json: would be installed (dry run)", result.stdout)
        self.assertIn("journald: would be installed (dry run)", result.stdout)

    def test_dry_run_merge_keeps_daemon_json(self):
        daemon = self.dest(self.DAEMON)
        daemon.parent.mkdir(parents=True)
        self.write(daemon, '{"dns": []}')
        result = self.run_install("--dry-run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("daemon.json: would be updated (dry run)", result.stdout)
        self.assertEqual(daemon.read_text(), '{"dns": []}')

    def test_installer_never_restarts_or_reloads_docker(self):
        source = INSTALLER.read_text(encoding="utf-8")
        for forbidden in ("systemctl restart docker", "systemctl reload docker",
                          "systemctl try-restart docker", "kill -HUP", "service docker"):
            self.assertNotIn(forbidden, source)
        # Every systemctl call in the installer is on a known unit.
        for line in source.splitlines():
            code = line.split("#", 1)[0]
            if code.strip().startswith("systemctl "):
                self.assertRegex(code, r"systemctl (restart systemd-journald|daemon-reload|"
                                       r"enable --now rpg-disk-hygiene\.timer)\s*$")


if __name__ == "__main__":
    unittest.main()
