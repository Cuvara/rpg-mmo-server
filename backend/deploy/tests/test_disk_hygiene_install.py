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
HOST_MAINT = DEPLOY / "host" / "rpg-host-maint"
HOST_MAINT_ENV = DEPLOY / "host" / "host-maint.env.example"
HOST_MAINT_RULE = (
    "gha-runner ALL=(root) NOPASSWD: /usr/local/sbin/rpg-host-maint install *, "
    "/usr/local/sbin/rpg-host-maint prune\n"
)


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
        shutil.copy(HOST_MAINT, self.tree / "host" / HOST_MAINT.name)
        shutil.copy(HOST_MAINT_ENV, self.tree / "host" / HOST_MAINT_ENV.name)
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
        self.visudo_log = base / "visudo.log"
        self.visudo_fail = base / "visudo.fail"
        self.write_shim("visudo", 'echo "$@" >> "%s"\n[ ! -f "%s" ]'
                        % (posix(self.visudo_log), posix(self.visudo_fail)))
        # Fake docker: no test ever reaches a real daemon. It logs its arguments, prints
        # docker.out (default: nothing) and exits 1 when docker.fail exists, else 0.
        self.docker_log = base / "docker.log"
        self.docker_out = base / "docker.out"
        self.docker_fail = base / "docker.fail"
        self.write_shim("docker", 'echo "$@" >> "%s"\n[ -f "%s" ] && exit 1\n[ -f "%s" ] && cat "%s"\nexit 0'
                        % (posix(self.docker_log), posix(self.docker_fail),
                           posix(self.docker_out), posix(self.docker_out)))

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
        env["DISK_HYGIENE_DOCKER"] = posix(self.bin / "docker")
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
            "etc/rpg-mmo/host-maint.env",
            "etc/sudoers.d/rpg-host-maint",
            "etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf",
            "etc/systemd/system/rpg-disk-hygiene.service",
            "etc/systemd/system/rpg-disk-hygiene.timer",
            "etc/systemd/system/rpg-notify-failure@.service",
            "usr/local/sbin/rpg-disk-hygiene",
            "usr/local/sbin/rpg-disk-hygiene-probe",
            "usr/local/sbin/rpg-host-maint",
        ])
        self.assertEqual(self.dest("etc/systemd/system/rpg-notify-failure@.service").read_bytes(),
                         NOTIFIER.read_bytes())
        self.assertEqual(self.dest("usr/local/sbin/rpg-disk-hygiene").read_text(),
                         self.script_src.read_text())
        self.assertEqual(self.dest("etc/systemd/system/rpg-disk-hygiene.timer").read_bytes(),
                         TIMER.read_bytes())
        self.assertEqual(self.dest("etc/rpg-mmo/disk-hygiene.env").read_text(),
                         self.env_src.read_text())
        self.assertEqual(self.dest("usr/local/sbin/rpg-host-maint").read_bytes(), HOST_MAINT.read_bytes())
        self.assertEqual(self.dest("etc/rpg-mmo/host-maint.env").read_bytes(), HOST_MAINT_ENV.read_bytes())
        self.assertEqual(self.dest("etc/sudoers.d/rpg-host-maint").read_text(), HOST_MAINT_RULE)
        for label in ("script", "probe", "service", "timer", "notifier", "env"):
            self.assertIn(label + ": installed", result.stdout)
        if os.name == "posix":
            mode = self.dest("usr/local/sbin/rpg-disk-hygiene").stat().st_mode & 0o777
            self.assertEqual(mode, 0o755)
            self.assertEqual(self.dest("usr/local/sbin/rpg-host-maint").stat().st_mode & 0o777, 0o755)
            self.assertEqual(self.dest("etc/sudoers.d/rpg-host-maint").stat().st_mode & 0o777, 0o440)
            if os.geteuid() == 0:
                for path in ("usr/local/sbin/rpg-host-maint", "etc/rpg-mmo/host-maint.env",
                             "etc/sudoers.d/rpg-host-maint"):
                    self.assertEqual(self.dest(path).stat().st_uid, 0)
                    self.assertEqual(self.dest(path).stat().st_gid, 0)
        # --root never touches systemctl.
        self.assertEqual(self.systemctl_calls(), [])
        self.assertIn("systemctl: skipped", result.stdout)

    def test_existing_host_maint_config_is_preserved(self):
        config = self.dest("etc/rpg-mmo/host-maint.env")
        config.parent.mkdir(parents=True)
        self.write(config, "RPG_HOST_MAINT_BRANCH=release\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(config.read_text(), "RPG_HOST_MAINT_BRANCH=release\n")
        self.assertIn("host-maint-env: kept", result.stdout)

    def test_root_mode_skips_visudo(self):
        self.visudo_fail.touch()
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.visudo_log.exists())

    def test_real_destination_validates_sudoers_before_any_install(self):
        self.visudo_fail.touch()
        result = self.run_install("--dry-run", "--no-docker-log-caps", use_root=False)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.files(), [])
        self.assertTrue(self.visudo_log.read_text().startswith("-c -f "))
        self.assertEqual(self.systemctl_calls(), [])
        self.assertNotIn(": would be installed", result.stdout)

    def test_host_maint_mode_preserves_config_and_skips_bootstrap_files(self):
        config = self.dest("etc/rpg-mmo/disk-hygiene.env")
        config.parent.mkdir(parents=True)
        self.write(config, "# operator values\nDISK_HYGIENE_JOURNAL_MAX=17M\n")
        self.docker_out.write_text("example/control-plane:current\n")
        result = self.run_install("--host-maint", "--no-docker-log-caps")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(config.read_text(), "# operator values\nDISK_HYGIENE_JOURNAL_MAX=17M\n")
        for path in ("usr/local/sbin/rpg-host-maint", "etc/rpg-mmo/host-maint.env",
                     "etc/sudoers.d/rpg-host-maint", "etc/docker/daemon.json"):
            self.assertFalse(self.dest(path).exists(), path)
        self.assertEqual(self.systemctl_calls(), [])
        self.assertFalse(self.docker_log.exists())
        self.assertFalse(self.visudo_log.exists())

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

    # --- env keys: tenant state dirs and control-plane repositories ----------

    ENV = "etc/rpg-mmo/disk-hygiene.env"
    TENANTS = "DISK_HYGIENE_TENANT_STATE_DIRS"
    CPREPOS = "DISK_HYGIENE_CONTROL_PLANE_REPOS"

    def tenant_dir(self, path):
        """Create <path>/tenants.tsv and return the real path of <path>."""
        path = pathlib.Path(path)
        path.mkdir(parents=True, exist_ok=True)
        self.write(path / "tenants.tsv", "tenant-a\n")
        return posix(pathlib.Path(os.path.realpath(path)))

    def own_state_dir(self):
        return self.tenant_dir(self.tree / "tenant" / "state")

    def reset_root(self):
        """Empty the install root so a subtest cannot inherit files from the one before."""
        shutil.rmtree(self.root)
        self.root.mkdir()

    def env_text(self):
        return self.dest(self.ENV).read_text(encoding="utf-8")

    def active(self, text=None):
        """Active KEY=value lines of the installed env file."""
        text = self.env_text() if text is None else text
        return [ln for ln in text.splitlines() if ln.strip() and not ln.lstrip().startswith("#")]

    def set_docker(self, out=None, fail=False):
        if out is not None:
            self.write(self.docker_out, out)
        if fail:
            self.write(self.docker_fail, "")

    def put_env(self, text):
        env_dst = self.dest(self.ENV)
        env_dst.parent.mkdir(parents=True, exist_ok=True)
        env_dst.write_bytes(text.encode("utf-8"))
        return env_dst

    def test_fresh_install_detects_tenant_state_in_the_private_tree(self):
        state = self.own_state_dir()
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.active(), ["DISK_HYGIENE_JOURNAL_MAX=200M", "%s=%s" % (self.TENANTS, state)])
        self.assertIn("# Set by install-disk-hygiene.sh (detected).", self.env_text())
        self.assertIn("env: %s=%s (detected)" % (self.TENANTS, state), result.stdout)
        self.assertIn("env: installed", result.stdout)
        if os.name == "posix":
            self.assertEqual(self.dest(self.ENV).stat().st_mode & 0o777, 0o644)
        self.assertEqual([p for p in self.files() if "rpg-tmp" in p], [])

    def test_detects_tenant_state_from_tenant_backup_env_under_root(self):
        marker = pathlib.Path(self.tmp.name) / "pwned"
        plat = "/srv/platform/backend/deploy"
        self.tenant_dir(self.root / "srv" / "platform" / "backend" / "deploy" / "tenant" / "state")
        self.tenant_dir(self.root / "srv" / "primary")
        bk = self.dest("etc/rpg-mmo/tenant-backup.env")
        bk.parent.mkdir(parents=True)
        self.write(bk, "# TENANT_STATE_DIR=/nope\nTENANT_STATE_DIR='/srv/primary'\n"
                       "TENANT_PLATFORM_DIR=\"%s/\"\nTENANT_OTHER=$(touch %s)\n" % (plat, posix(marker)))
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        # Written without the --root prefix, primary state dir first; the file is data, never sourced.
        self.assertIn("%s=/srv/primary %s/tenant/state" % (self.TENANTS, plat), self.active())
        self.assertFalse(marker.exists())

    def test_tenant_backup_env_values_that_are_not_absolute_are_ignored(self):
        self.tenant_dir(self.root / "rel" / "state")
        bk = self.dest("etc/rpg-mmo/tenant-backup.env")
        bk.parent.mkdir(parents=True)
        self.write(bk, "TENANT_STATE_DIR=rel/state\nTENANT_PLATFORM_DIR=rel\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.active(), ["DISK_HYGIENE_JOURNAL_MAX=200M"])

    def test_detects_documented_install_path_and_runner_checkouts_in_order_without_duplicates(self):
        own = self.own_state_dir()
        self.tenant_dir(self.root / "opt" / "rpg-mmo" / "deploy" / "tenant" / "state")
        runner = "home/ubuntu/actions-runner-1/_work/rpg/rpg/backend/deploy/tenant/state"
        self.tenant_dir(self.root / runner)
        # A dir without tenants.tsv, and one whose tenants.tsv is a directory, are not selected.
        (self.root / "home/ubuntu/actions-runner-2/_work/rpg/rpg/backend/deploy/tenant/state").mkdir(parents=True)
        bad = self.root / "home/ubuntu/actions-runner-3/_work/rpg/rpg/backend/deploy/tenant/state"
        (bad / "tenants.tsv").mkdir(parents=True)
        # The documented path named again by tenant-backup.env is selected once.
        bk = self.dest("etc/rpg-mmo/tenant-backup.env")
        bk.parent.mkdir(parents=True)
        self.write(bk, "TENANT_STATE_DIR=/opt/rpg-mmo/deploy/tenant/state\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("%s=%s /opt/rpg-mmo/deploy/tenant/state /%s" % (self.TENANTS, own, runner),
                      self.active())

    def test_nothing_detected_writes_no_key_and_names_the_default(self):
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.env_text(), self.env_src.read_text())
        self.assertIn("env: %s not detected" % self.TENANTS, result.stdout)
        self.assertIn("built-in default /opt/rpg-mmo/deploy/tenant/state applies", result.stdout)
        self.assertIn("--tenant-state-dirs", result.stdout)
        self.assertIn("env: %s not detected" % self.CPREPOS, result.stdout)
        self.assertIn("--control-plane-repos", result.stdout)
        self.assertIn("env: installed", result.stdout)

    def test_control_plane_repos_are_detected_from_docker_output(self):
        self.set_docker(
            "registry.example.com:5000/team/control-plane:v1.2\n"
            "ghcr.io/acme/cp-api@sha256:" + "a" * 64 + "\n"
            "ghcr.io/acme/cp-api:1.0@sha256:" + "b" * 64 + "\n"
            "sha256:" + "c" * 64 + "\n"
            "0123456789ab\n"
            + "d" * 64 + "\n"
            "registry.example.com:5000/team/control-plane\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        want = "ghcr.io/acme/cp-api registry.example.com:5000/team/control-plane"
        self.assertIn("%s=%s" % (self.CPREPOS, want), self.active())
        self.assertIn("env: %s=%s (detected)" % (self.CPREPOS, want), result.stdout)
        self.assertIn("# Set by install-disk-hygiene.sh (detected).", self.env_text())
        # One read-only listing, limited to the control-plane service of the hp-control-plane
        # compose project (its db service runs a third-party image that must not be listed).
        self.assertEqual(self.docker_log.read_text(encoding="utf-8").splitlines(),
                         ["ps -a --filter label=com.docker.compose.project=hp-control-plane"
                          " --filter label=com.docker.compose.service=control-plane"
                          " --format {{.Image}}"])

    def test_docker_output_with_only_bare_ids_detects_nothing(self):
        self.set_docker("sha256:" + "c" * 64 + "\n0123456789ab\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.env_text(), self.env_src.read_text())
        self.assertIn("env: %s not detected" % self.CPREPOS, result.stdout)

    def test_docker_failing_or_missing_is_not_fatal(self):
        self.set_docker(out="ghcr.io/acme/cp-api:1\n", fail=True)
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.env_text(), self.env_src.read_text())
        self.assertIn("env: %s not detected (docker unavailable)" % self.CPREPOS, result.stdout)
        # A command that does not exist at all.
        self.dest(self.ENV).unlink()
        env = dict(os.environ, PATH=posix(self.bin) + os.pathsep + os.environ.get("PATH", ""),
                   DISK_HYGIENE_PYTHON=posix(self.bin / "python3"),
                   DISK_HYGIENE_DOCKER=posix(self.bin / "no-such-docker"))
        missing = subprocess.run([BASH, posix(self.tree / "host" / "install-disk-hygiene.sh"),
                                  "--root", posix(self.root)],
                                 env=env, capture_output=True, text=True, timeout=60)
        self.assertEqual(missing.returncode, 0, missing.stderr)
        self.assertIn("not detected (docker unavailable)", missing.stdout)

    def test_options_override_detection_and_allow_empty(self):
        self.own_state_dir()
        self.set_docker("ghcr.io/acme/cp-api:1\n")
        result = self.run_install("--tenant-state-dirs", "/srv/a  /srv/b",
                                  "--control-plane-repos", "reg.io/x/y z")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.active(), ["DISK_HYGIENE_JOURNAL_MAX=200M",
                                         "%s=/srv/a /srv/b" % self.TENANTS,
                                         "%s=reg.io/x/y z" % self.CPREPOS])
        self.assertIn("# Set by install-disk-hygiene.sh (option).", self.env_text())
        self.assertIn("env: %s=/srv/a /srv/b (option)" % self.TENANTS, result.stdout)
        self.assertFalse(self.docker_log.exists(), "an option skips detection")
        # An empty argument is 'explicitly none': the key is written empty.
        self.dest(self.ENV).unlink()
        empty = self.run_install("--tenant-state-dirs", "", "--control-plane-repos", "")
        self.assertEqual(empty.returncode, 0, empty.stderr)
        self.assertEqual(self.active(), ["DISK_HYGIENE_JOURNAL_MAX=200M",
                                         "%s=" % self.TENANTS, "%s=" % self.CPREPOS])

    def test_existing_operator_values_are_never_overwritten(self):
        self.own_state_dir()
        self.set_docker("ghcr.io/acme/cp-api:1\n")
        original = ("DISK_HYGIENE_JOURNAL_MAX=50M\n  %s=/srv/mine\n%s=\n" % (self.TENANTS, self.CPREPOS))
        env_dst = self.put_env(original)
        before = env_dst.read_bytes()
        # Detection finds values, but the active lines (an empty value counts) win.
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(env_dst.read_bytes(), before)
        self.assertIn("env: %s=/srv/mine (operator value kept)" % self.TENANTS, result.stdout)
        self.assertIn("env: %s= (operator value kept)" % self.CPREPOS, result.stdout)
        self.assertIn("env: kept (exists, never overwritten)", result.stdout)
        self.assertFalse(self.docker_log.exists(), "no detection for a key with an operator value")
        # Options do not override them either; each one is reported on stderr.
        again = self.run_install("--tenant-state-dirs", "/srv/other", "--control-plane-repos", "reg.io/x")
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertEqual(env_dst.read_bytes(), before)
        self.assertIn("--tenant-state-dirs ignored", again.stderr)
        self.assertIn("--control-plane-repos ignored", again.stderr)
        self.assertIn("env: kept (exists, never overwritten)", again.stdout)

    def test_only_the_missing_key_is_appended_to_an_existing_file(self):
        self.set_docker("ghcr.io/acme/cp-api:1\n")
        # No trailing newline: the append starts on its own line.
        env_dst = self.put_env("DISK_HYGIENE_JOURNAL_MAX=50M\n%s=/srv/mine" % self.TENANTS)
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(env_dst.read_text(encoding="utf-8"),
                         "DISK_HYGIENE_JOURNAL_MAX=50M\n%s=/srv/mine\n"
                         "# Set by install-disk-hygiene.sh (detected).\n%s=ghcr.io/acme/cp-api\n"
                         % (self.TENANTS, self.CPREPOS))
        self.assertIn("env: updated", result.stdout)
        self.assertNotIn("nothing changed", result.stdout)

    def test_a_commented_line_does_not_block_detection(self):
        state = self.own_state_dir()
        self.put_env("DISK_HYGIENE_JOURNAL_MAX=50M\n# %s=/opt/rpg-mmo/deploy/tenant/state\n#%s=\n"
                     % (self.TENANTS, self.CPREPOS))
        self.set_docker("ghcr.io/acme/cp-api:1\n")
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.active(), ["DISK_HYGIENE_JOURNAL_MAX=50M", "%s=%s" % (self.TENANTS, state),
                                         "%s=ghcr.io/acme/cp-api" % self.CPREPOS])
        self.assertIn("# %s=/opt/rpg-mmo/deploy/tenant/state" % self.TENANTS, self.env_text())

    def test_second_run_after_detection_changes_nothing(self):
        state = self.own_state_dir()
        self.set_docker("ghcr.io/acme/cp-api:1\n")
        self.assertEqual(self.run_install().returncode, 0)
        once = self.dest(self.ENV).read_bytes()
        result = self.run_install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.dest(self.ENV).read_bytes(), once)
        self.assertIn("env: kept (exists, never overwritten)", result.stdout)
        self.assertIn("env: %s=%s (operator value kept)" % (self.TENANTS, state), result.stdout)
        self.assertEqual(result.stderr, "")
        self.assertNotIn("installed", result.stdout)
        self.assertNotIn("updated", result.stdout)
        self.assertIn("nothing changed", result.stdout)

    def test_dry_run_prints_the_choice_and_writes_nothing(self):
        state = self.own_state_dir()
        self.set_docker("ghcr.io/acme/cp-api:1\n")
        result = self.run_install("--dry-run")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.files(), [])
        self.assertIn("env: %s=%s (detected)" % (self.TENANTS, state), result.stdout)
        self.assertIn("env: %s=ghcr.io/acme/cp-api (detected)" % self.CPREPOS, result.stdout)
        self.assertIn("env: would be installed (dry run)", result.stdout)
        # An existing file is announced as updated and left alone.
        env_dst = self.put_env("DISK_HYGIENE_JOURNAL_MAX=50M\n")
        again = self.run_install("--dry-run")
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertIn("env: would be updated (dry run)", again.stdout)
        self.assertEqual(env_dst.read_text(encoding="utf-8"), "DISK_HYGIENE_JOURNAL_MAX=50M\n")

    def test_bad_option_values_exit_2_and_write_nothing(self):
        cases = [
            ("--tenant-state-dirs", "relative/dir"),
            ("--tenant-state-dirs", "/ok relative"),
            ("--tenant-state-dirs", "/srv/a'b"),
            ("--tenant-state-dirs", '/srv/a"b'),
            ("--tenant-state-dirs", "/srv/a\\b"),
            ("--tenant-state-dirs", "/srv/$HOME"),
            ("--tenant-state-dirs", "/srv/`id`"),
            ("--tenant-state-dirs", "/srv/a\tb"),
            ("--tenant-state-dirs", "/srv/a\n/srv/b"),
            ("--control-plane-repos", "repo:tag"),
            ("--control-plane-repos", "reg.io:5000/team/app:v1"),
            ("--control-plane-repos", "reg.io/app@sha256:" + "a" * 64),
            ("--control-plane-repos", "/abs/repo"),
            ("--control-plane-repos", "good bad$"),
            ("--control-plane-repos", "a\tb"),
            ("--control-plane-repos", "a\nb"),
        ]
        for opt, value in cases:
            with self.subTest(opt=opt, value=value):
                self.reset_root()
                result = self.run_install(opt, value)
                self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                self.assertIn("Usage:", result.stderr)
                self.assertEqual(self.files(), [])
        for opt in ("--tenant-state-dirs", "--control-plane-repos"):
            with self.subTest(opt=opt, value="<missing>"):
                self.reset_root()
                # The option is last on the command line, so its argument is missing.
                result = self.run_install(opt)
                self.assertEqual(result.returncode, 2)
                self.assertIn("needs one argument", result.stderr)
                self.assertEqual(self.files(), [])

    def test_valid_option_forms_are_accepted(self):
        result = self.run_install("--tenant-state-dirs", "/srv/a.b/c-d_e",
                                  "--control-plane-repos", "localhost:5000/a/b ghcr.io/o/r-1.x")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("%s=/srv/a.b/c-d_e" % self.TENANTS, self.active())
        self.assertIn("%s=localhost:5000/a/b ghcr.io/o/r-1.x" % self.CPREPOS, self.active())


if __name__ == "__main__":
    unittest.main()
