"""Offline contract for install-burn-in-collect.sh and the rpg-burn-in-collect systemd units."""

import configparser
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix

INSTALLER = DEPLOY / "host" / "install-burn-in-collect.sh"
SERVICE = DEPLOY / "systemd" / "rpg-burn-in-collect.service"
TIMER = DEPLOY / "systemd" / "rpg-burn-in-collect.timer"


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
        self.assertEqual(service["ExecStart"], "/usr/local/sbin/rpg-burn-in-collect")
        self.assertEqual(service["EnvironmentFile"], "-/etc/rpg-mmo/burn-in.env")
        self.assertEqual(service["Nice"], "10")
        self.assertEqual(service["UMask"], "0027")
        self.assertIn("docker.service", unit["Unit"]["After"])

    def test_service_has_no_on_failure(self):
        # rpg-notify-failure@.service is not installed on the VM.
        self.assertNotIn("OnFailure", SERVICE.read_text(encoding="utf-8"))
        self.assertNotIn("OnFailure", TIMER.read_text(encoding="utf-8"))

    def test_timer_keys(self):
        unit = read_unit(TIMER)
        timer = unit["Timer"]
        self.assertEqual(timer["OnCalendar"], "*-*-* *:07:00 UTC")
        self.assertEqual(timer["Persistent"], "true")
        self.assertEqual(timer["RandomizedDelaySec"], "60")
        self.assertEqual(timer["Unit"], "rpg-burn-in-collect.service")
        self.assertEqual(unit["Install"]["WantedBy"], "timers.target")


@unittest.skipUnless(BASH, "bash is not available")
class InstallerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        base = pathlib.Path(self.tmp.name)
        # A private copy of the deploy tree: the installer resolves its sources
        # relative to itself. burn-in-collect.sh is an opaque fixture here.
        self.tree = base / "deploy"
        (self.tree / "host").mkdir(parents=True)
        (self.tree / "systemd").mkdir()
        shutil.copy(INSTALLER, self.tree / "host" / "install-burn-in-collect.sh")
        shutil.copy(SERVICE, self.tree / "systemd" / SERVICE.name)
        shutil.copy(TIMER, self.tree / "systemd" / TIMER.name)
        self.script_src = self.tree / "host" / "burn-in-collect.sh"
        self.env_src = self.tree / "host" / "burn-in.env.example"
        self.write(self.script_src, "#!/usr/bin/env bash\necho v1\n")
        self.write(self.env_src, "BURN_IN_ID=200M\n")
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

    @staticmethod
    def write(path, text):
        path.write_text(text, encoding="utf-8", newline="\n")

    def run_install(self, *args, use_root=True):
        env = dict(os.environ)
        env["PATH"] = posix(self.bin) + os.pathsep + env.get("PATH", "")
        cmd = [BASH, posix(self.tree / "host" / "install-burn-in-collect.sh")]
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
            "etc/rpg-mmo/burn-in.env",
            "etc/systemd/system/rpg-burn-in-collect.service",
            "etc/systemd/system/rpg-burn-in-collect.timer",
            "usr/local/sbin/rpg-burn-in-collect",
        ])
        self.assertEqual(self.dest("usr/local/sbin/rpg-burn-in-collect").read_text(),
                         self.script_src.read_text())
        self.assertEqual(self.dest("etc/systemd/system/rpg-burn-in-collect.timer").read_bytes(),
                         TIMER.read_bytes())
        self.assertEqual(self.dest("etc/rpg-mmo/burn-in.env").read_text(),
                         self.env_src.read_text())
        for label in ("script", "service", "timer", "env"):
            self.assertIn(label + ": installed", result.stdout)
        if os.name == "posix":
            mode = self.dest("usr/local/sbin/rpg-burn-in-collect").stat().st_mode & 0o777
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
        env_dst = self.dest("etc/rpg-mmo/burn-in.env")
        env_dst.parent.mkdir(parents=True)
        self.write(env_dst, "BURN_IN_ID=50M\n")
        for _ in range(2):
            result = self.run_install()
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("env: kept", result.stdout)
        self.assertEqual(env_dst.read_text(), "BURN_IN_ID=50M\n")
        # Even a changed example does not replace operator edits.
        self.write(self.env_src, "BURN_IN_ID=999M\n")
        self.assertEqual(self.run_install().returncode, 0)
        self.assertEqual(env_dst.read_text(), "BURN_IN_ID=50M\n")

    def test_changed_script_is_updated(self):
        self.assertEqual(self.run_install().returncode, 0)
        self.write(self.script_src, "#!/usr/bin/env bash\necho v2\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("script: updated", result.stdout)
        self.assertIn("service: unchanged", result.stdout)
        self.assertIn("v2", self.dest("usr/local/sbin/rpg-burn-in-collect").read_text())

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
        self.assertIn("v1", self.dest("usr/local/sbin/rpg-burn-in-collect").read_text())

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

    def test_evidence_directory_is_private(self):
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        directory = self.dest('var/lib/rpg-burn-in')
        self.assertTrue(directory.is_dir())
        if os.name == 'posix':
            self.assertEqual(directory.stat().st_mode & 0o777, 0o750)

    def test_uninstall_keeps_evidence_and_env(self):
        self.assertEqual(self.run_install().returncode, 0)
        log = self.dest('var/lib/rpg-burn-in/snapshots.jsonl')
        self.write(log, '{"evidence":true}\n')
        for _ in range(2):
            result = self.run_install('--uninstall')
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(log.read_text(), '{"evidence":true}\n')
            self.assertTrue(self.dest('etc/rpg-mmo/burn-in.env').exists())
            self.assertFalse(self.dest('usr/local/sbin/rpg-burn-in-collect').exists())
            self.assertFalse(self.dest('etc/systemd/system/rpg-burn-in-collect.timer').exists())
            self.assertFalse(self.dest('etc/systemd/system/rpg-burn-in-collect.service').exists())
        self.assertEqual(self.systemctl_calls(), [])

    def test_uninstall_dry_run_keeps_every_file(self):
        self.assertEqual(self.run_install().returncode, 0)
        before = self.files()
        result = self.run_install('--uninstall', '--dry-run')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.files(), before)

    def test_dry_run_creates_no_evidence_directory(self):
        self.assertEqual(self.run_install('--dry-run').returncode, 0)
        self.assertFalse(self.dest('var/lib/rpg-burn-in').exists())

    def test_real_install_starts_service_after_enabling_timer(self):
        # Static assertion avoids writing to the live host in an offline installer test.
        text = INSTALLER.read_text(encoding='utf-8')
        reload = text.rindex('  systemctl daemon-reload')
        enable = text.index('  systemctl enable --now rpg-burn-in-collect.timer', reload)
        start = text.index('  systemctl start rpg-burn-in-collect.service', enable)
        self.assertLess(reload, enable)
        self.assertLess(enable, start)


if __name__ == "__main__":
    unittest.main()
