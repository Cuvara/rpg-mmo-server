"""Offline contract for the privileged CD maintenance wrapper; no host services."""

import io
import os
import pathlib
import re
import shlex
import shutil
import subprocess
import tarfile
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix


WRAPPER = DEPLOY / "host" / "rpg-host-maint"
COMMIT = "0123456789abcdef0123456789abcdef01234567"
ARCHIVE_PATHS = ["backend/deploy/host/", "backend/deploy/systemd/",
                 "backend/deploy/aws/bootstrap/host/ci-runner-gate"]
DESTINATIONS = [
    "usr/local/sbin/rpg-disk-hygiene",
    "usr/local/sbin/rpg-disk-hygiene-probe",
    "etc/systemd/system/rpg-disk-hygiene.service",
    "etc/systemd/system/rpg-disk-hygiene.timer",
    "etc/systemd/system/rpg-notify-failure@.service",
    "etc/rpg-mmo/disk-hygiene.env",
    "etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf",
    "usr/local/sbin/ci-runner-gate",
    "etc/systemd/system/ci-runner-gate.service",
    "etc/systemd/system/ci-runner-gate.timer",
]


def quote(path):
    return shlex.quote(posix(path))


@unittest.skipUnless(BASH, "bash is not available")
class HostMaintTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.base = pathlib.Path(self.tmp.name)
        self.root = self.base / "root"
        self.source = self.root / "source"
        (self.source / ".git").mkdir(parents=True)
        (self.root / "run").mkdir()
        self.config = self.root / "etc/rpg-mmo/host-maint.env"
        self.config.parent.mkdir(parents=True)
        self.write(self.config, "RPG_HOST_MAINT_SOURCE_DIR=/source\n"
                               "RPG_HOST_MAINT_SOURCE_USER=ubuntu\n"
                               "RPG_HOST_MAINT_BRANCH=develop\n")
        self.bin = self.base / "bin"
        self.bin.mkdir()
        self.log = self.base / "git.log"
        self.service_log = self.base / "systemctl.log"
        self.runuser_log = self.base / "runuser.log"
        self.systemd_run_log = self.base / "systemd-run.log"
        self.archive = self.base / "source.tar"
        self.fetch_status = self.base / "fetch-status"
        self.ancestor_status = self.base / "ancestor-status"
        self.write(self.fetch_status, "0\n")
        self.write(self.ancestor_status, "0\n")
        self.source_uid = self.base / "source-uid"
        self.source_mode = self.base / "source-mode"
        self.git_mode = self.base / "git-mode"
        self.source_gid = self.base / "source-gid"
        self.git_gid = self.base / "git-gid"
        self.lock_held = self.base / "lock-held"
        self.write(self.source_mode, "755\n")
        self.write(self.git_mode, "755\n")
        self.write(self.source_gid, "1000\n")
        self.write(self.git_gid, "1000\n")
        # Git Bash on Windows cannot express POSIX ownership/modes. Keep those
        # policy inputs explicit, with unsafe cases exercising the same checks.
        self.shim("stat", f'''case "${{@: -1}}" in
  {quote(self.config)}) printf '%s 644\\n' "$(id -u)" ;;
  {quote(self.source)}) uid=$(id -u); [ ! -f {quote(self.source_uid)} ] || uid=$(cat {quote(self.source_uid)}); printf '%s %s %s\\n' "$uid" "$(cat {quote(self.source_gid)})" "$(cat {quote(self.source_mode)})" ;;
  {quote(self.source / '.git')}) printf '%s %s %s\\n' "$(id -u)" "$(cat {quote(self.git_gid)})" "$(cat {quote(self.git_mode)})" ;;
  *) exit 91 ;;
esac''')
        # Account database inputs: by default the source account ubuntu owns
        # the user-private group 1000 and gha-runner is outside it.
        self.lookup_log = self.base / "lookup.log"
        self.id_status = self.base / "id-status"
        self.source_primary_gid = self.base / "source-primary-gid"
        self.runner_gid = self.base / "runner-gid"
        self.runner_groups = self.base / "runner-groups"
        self.getent_status = self.base / "getent-status"
        self.group_db = self.base / "group-db"
        self.passwd_db = self.base / "passwd-db"
        self.write(self.id_status, "0\n")
        self.write(self.source_primary_gid, "1000\n")
        self.write(self.runner_gid, "1001\n")
        self.write(self.runner_groups, "1001 999\n")
        self.write(self.getent_status, "0\n")
        self.write(self.group_db, "root:x:0:\nubuntu:x:1000:\ngha-runner:x:1001:\ndocker:x:999:gha-runner\n")
        self.write(self.passwd_db, "root:x:0:0:root:/root:/bin/bash\n"
                                   "ubuntu:x:1000:1000::/home/ubuntu:/bin/bash\n"
                                   "gha-runner:x:1001:1001::/home/gha-runner:/bin/bash\n")
        # Calls without a user operand (the stat shim's own) use the real id.
        self.shim("id", f'''if [[ $# == 1 ]]; then exec /usr/bin/id "$@"; fi
printf 'id %s\\n' "$*" >> {quote(self.lookup_log)}
status=$(cat {quote(self.id_status)}); [[ $status == 0 ]] || exit "$status"
case "$1 $2" in
  "-g ubuntu") cat {quote(self.source_primary_gid)} ;;
  "-g gha-runner") cat {quote(self.runner_gid)} ;;
  "-G gha-runner") cat {quote(self.runner_groups)} ;;
  *) exit 1 ;;
esac''')
        self.shim("getent", f'''printf 'getent %s\\n' "$*" >> {quote(self.lookup_log)}
status=$(cat {quote(self.getent_status)}); [[ $status == 0 ]] || exit "$status"
case "$1" in
  group) awk -F: -v gid="$2" '$3 == gid {{ print; found = 1 }} END {{ exit found ? 0 : 2 }}' {quote(self.group_db)} ;;
  passwd) [[ $# == 1 ]] || exit 1; cat {quote(self.passwd_db)} ;;
  *) exit 1 ;;
esac''')
        self.shim("flock", f'[ ! -f {quote(self.lock_held)} ] || exit 75\nexit 0')
        self.shim("git", f'''printf '%s\\t' "$@" >> {quote(self.log)}
printf '\\n' >> {quote(self.log)}
case "$3" in
  fetch) exit "$(cat {quote(self.fetch_status)})" ;;
  merge-base) exit "$(cat {quote(self.ancestor_status)})" ;;
  archive) cat {quote(self.archive)} ;;
  *) exit 92 ;;
esac''')
        self.shim("systemctl", f'printf "%s\\n" "$*" >> {quote(self.service_log)}\nexit 93')
        self.shim("runuser", f'printf "%s\\n" "$*" >> {quote(self.runuser_log)}\nexit 94')
        # Record the transient unit contract without starting any host service.
        self.shim("systemd-run", f'''printf '%s\\t' "$@" >> {quote(self.systemd_run_log)}
printf '\\n' >> {quote(self.systemd_run_log)}
while [[ ${{1:-}} == --* ]]; do shift; done
exec "$@"''')
        self.archive_files = {}
        for name in ("install-disk-hygiene.sh", "rpg-host-maint", "host-maint.env.example",
                     "disk-hygiene.env.example"):
            self.archive_files["backend/deploy/host/" + name] = (DEPLOY / "host" / name).read_bytes()
        for name in ("rpg-disk-hygiene.service", "rpg-disk-hygiene.timer",
                     "rpg-notify-failure@.service", "ci-runner-gate.service", "ci-runner-gate.timer"):
            self.archive_files["backend/deploy/systemd/" + name] = (DEPLOY / "systemd" / name).read_bytes()
        self.archive_files["backend/deploy/host/disk-hygiene.sh"] = b"#!/bin/bash\nexit 0\n"
        self.archive_files["backend/deploy/host/disk-hygiene-probe.sh"] = b"#!/bin/bash\nexit 0\n"
        self.archive_files["backend/deploy/aws/bootstrap/host/ci-runner-gate"] = b"#!/bin/bash\n# new gate\n"
        self.make_archive()

    @staticmethod
    def write(path, text):
        path.write_text(text, encoding="utf-8", newline="\n")

    def shim(self, name, body):
        path = self.bin / name
        self.write(path, "#!/bin/bash\n" + body + "\n")
        path.chmod(0o755)

    def make_archive(self, symlink=False):
        with tarfile.open(self.archive, "w") as archive:
            for name, data in self.archive_files.items():
                item = tarfile.TarInfo(name)
                item.mode = 0o755 if name.endswith(".sh") else 0o644
                item.size = len(data)
                archive.addfile(item, io.BytesIO(data))
            if symlink:
                item = tarfile.TarInfo("backend/deploy/host/unsafe")
                item.type = tarfile.SYMTYPE
                item.linkname = "/tmp/untrusted"
                archive.addfile(item)

    def run_wrapper(self, *args, **extra):
        env = dict(os.environ)
        env["PATH"] = posix(self.bin) + os.pathsep + env.get("PATH", "")
        env["RPG_HOST_MAINT_ROOT"] = posix(self.root)
        env.pop("SUDO_UID", None)
        env.update(extra)
        return subprocess.run([BASH, posix(WRAPPER), *args], env=env,
                              capture_output=True, text=True, timeout=60)

    def calls(self):
        if not self.log.exists():
            return []
        return [line.rstrip("\t").split("\t") for line in self.log.read_text().splitlines()]

    def installed(self):
        return [name for name in DESTINATIONS if (self.root / name).exists()]

    def assert_no_services(self):
        self.assertFalse(self.service_log.exists())
        self.assertFalse(self.runuser_log.exists())

    def test_usage_and_bad_commit_format(self):
        cases = [(), ("--help",), ("unknown",), ("install",), ("prune", "extra"),
                 ("install", COMMIT, "extra"), ("install", "a" * 39),
                 ("install", "a" * 41), ("install", "A" * 40),
                 ("install", "g" * 40), ("install", "-" * 40),
                 ("install", COMMIT + "\n"), ("install", "$(id)"), ("install", "")]
        for args in cases:
            with self.subTest(args=args):
                result = self.run_wrapper(*args)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertIn("usage:", result.stderr)
                self.assertEqual(self.calls(), [])
                self.assertEqual(self.installed(), [])

    def test_non_ancestor_exits_five_and_installs_nothing(self):
        for status in ("1\n", "128\n"):
            with self.subTest(status=status.strip()):
                self.write(self.ancestor_status, status)
                if self.log.exists():
                    self.log.unlink()
                result = self.run_wrapper("install", COMMIT)
                self.assertEqual(result.returncode, 5, result.stderr)
                self.assertEqual(self.installed(), [])
                self.assertEqual([call[2] for call in self.calls()], ["fetch", "merge-base"])
        self.assert_no_services()

    def test_git_fetch_errors_are_other_failures(self):
        self.write(self.fetch_status, "128\n")
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(self.installed(), [])

    def test_unsafe_source_ownership_is_refused(self):
        self.write(self.source_uid, "4294967294\n")
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertEqual(self.calls(), [])
        self.assertEqual(self.installed(), [])

    def test_test_root_is_rejected_through_sudo(self):
        result = self.run_wrapper("install", COMMIT, SUDO_UID="1001")
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertEqual(self.calls(), [])
        self.assertEqual(self.installed(), [])

    def lookups(self):
        if not self.lookup_log.exists():
            return []
        return self.lookup_log.read_text().splitlines()

    def test_strict_source_modes_need_no_account_lookups(self):
        for mode in ("755\n", "750\n", "700\n"):
            with self.subTest(mode=mode.strip()):
                self.write(self.source_mode, mode)
                self.write(self.git_mode, mode)
                result = self.run_wrapper("install", COMMIT)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(self.lookups(), [])

    def test_private_group_writable_checkout_is_accepted_and_installs(self):
        # Ubuntu's default umask 0002 with user-private groups gives 775.
        cases = [("775\n", "775\n"), ("775\n", "755\n"), ("755\n", "775\n"), ("2775\n", "2775\n")]
        for source_mode, git_mode in cases:
            with self.subTest(source=source_mode.strip(), git=git_mode.strip()):
                for path in (self.log, self.lookup_log):
                    if path.exists():
                        path.unlink()
                self.write(self.source_mode, source_mode)
                self.write(self.git_mode, git_mode)
                result = self.run_wrapper("install", COMMIT)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual([call[2] for call in self.calls()], ["fetch", "merge-base", "archive"])
                self.assertEqual(self.installed(), DESTINATIONS)
                # The verdict is computed once even when both entries need it.
                self.assertEqual(self.lookups(), ["id -g ubuntu", "getent group 1000", "getent passwd",
                                                  "id -g gha-runner", "id -G gha-runner"])
        self.assert_no_services()

    def test_unsafe_group_or_other_write_is_refused(self):
        member_group = "ubuntu:x:1000:alice\n"
        cases = {
            "other-write 757": {"mode": "757"},
            "other-write 777": {"mode": "777"},
            "other-write next to a private-group 775": {"mode": "757", "git_mode": "775"},
            "group differs from primary gid": {"gid": "1002"},
            "group has a member": {"group_db": member_group},
            "group name differs from source user": {"group_db": "staff:x:1000:\n"},
            "another account has the gid as primary": {
                "passwd_add": "alice:x:1002:1000::/home/alice:/bin/sh\n"},
            "source account primary gid is root": {"primary": "0", "gid": "0",
                                                    "group_db": "ubuntu:x:0:\n"},
            "runner is a member": {"runner_groups": "1001 999 1000"},
            "runner primary gid is the group": {"runner_gid": "1000"},
            "group lookup fails": {"getent_status": "2"},
            "group lookup has no entry": {"group_db": "ubuntu:x:1002:\n"},
            "group lookup is malformed": {"group_db": "ubuntu:x:1000\n"},
            "id fails": {"id_status": "1"},
            "id output is not numeric": {"primary": "ubuntu"},
            "runner groups are malformed": {"runner_groups": "1001,999"},
        }
        defaults = {name: path.read_text() for name, path in (
            ("group_db", self.group_db), ("passwd_db", self.passwd_db))}
        for name, case in cases.items():
            for target in ("source", "git"):
                with self.subTest(case=name, target=target):
                    mode_file, gid_file = ((self.source_mode, self.source_gid) if target == "source"
                                           else (self.git_mode, self.git_gid))
                    self.write(mode_file, case.get("mode", "775") + "\n")
                    other_mode = self.git_mode if target == "source" else self.source_mode
                    self.write(other_mode, case.get("git_mode", "755") + "\n")
                    self.write(gid_file, case.get("gid", "1000") + "\n")
                    self.write(self.source_primary_gid, case.get("primary", "1000") + "\n")
                    self.write(self.runner_gid, case.get("runner_gid", "1001") + "\n")
                    self.write(self.runner_groups, case.get("runner_groups", "1001 999") + "\n")
                    self.write(self.getent_status, case.get("getent_status", "0") + "\n")
                    self.write(self.id_status, case.get("id_status", "0") + "\n")
                    self.write(self.group_db, case.get("group_db", defaults["group_db"]))
                    self.write(self.passwd_db, defaults["passwd_db"] + case.get("passwd_add", ""))
                    result = self.run_wrapper("install", COMMIT)
                    self.assertEqual(result.returncode, 2, result.stderr)
                    self.assertRegex(result.stderr, r"writable by group or others|cannot verify")
                    self.assertEqual(self.calls(), [])
                    self.assertEqual(self.installed(), [])
                    for path in (self.source_mode, self.git_mode):
                        self.write(path, "755\n")
                    for path in (self.source_gid, self.git_gid):
                        self.write(path, "1000\n")

    def test_config_is_strict_data_and_never_executed(self):
        original = self.config.read_text()
        marker = self.base / "executed"
        cases = ["UNKNOWN=value\n", "export RPG_HOST_MAINT_BRANCH=develop\n",
                 "RPG_HOST_MAINT_BRANCH='develop'\n", "RPG_HOST_MAINT_BRANCH=develop # comment\n",
                 "RPG_HOST_MAINT_BRANCH=main\nRPG_HOST_MAINT_BRANCH=develop\n",
                 f"RPG_HOST_MAINT_BRANCH=$(touch {posix(marker)})\n",
                 "RPG_HOST_MAINT_SOURCE_USER=gha-runner\n", "RPG_HOST_MAINT_SOURCE_USER=root\n",
                 "RPG_HOST_MAINT_SOURCE_DIR=/source/../runner\n"]
        for suffix in cases:
            with self.subTest(suffix=suffix):
                self.write(self.config, original + suffix)
                result = self.run_wrapper("install", COMMIT)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertFalse(marker.exists())
                self.assertEqual(self.calls(), [])
                self.assertEqual(self.installed(), [])

    def test_only_the_three_paths_are_archived_from_the_checked_commit(self):
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.calls()
        self.assertEqual(len(calls), 3)
        self.assertEqual(calls[0][2:], ["fetch", "--quiet", "origin", "develop"])
        self.assertEqual(calls[1][2:], ["merge-base", "--is-ancestor", COMMIT, "origin/develop"])
        self.assertEqual(calls[2][2:], ["archive", COMMIT, "--", *ARCHIVE_PATHS])
        self.assertEqual(self.installed(), DESTINATIONS)
        self.assertEqual(len(result.stdout.splitlines()), len(DESTINATIONS) + 1)
        for line, destination in zip(result.stdout.splitlines(), DESTINATIONS):
            self.assertEqual(line, "/" + destination + ": installed")
        self.assertEqual(result.stdout.splitlines()[-1], "commit: " + COMMIT)
        self.assertNotIn(posix(self.root), result.stdout + result.stderr)
        self.assert_no_services()

    def test_existing_files_are_not_rewritten(self):
        self.assertEqual(self.run_wrapper("install", COMMIT).returncode, 0)
        before = {name: ((self.root / name).stat().st_ino,
                         (self.root / name).stat().st_mtime_ns) for name in DESTINATIONS}
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 0, result.stderr)
        for name in DESTINATIONS:
            path = self.root / name
            self.assertEqual((path.stat().st_ino, path.stat().st_mtime_ns), before[name], name)
            self.assertIn("/" + name + ": unchanged", result.stdout)
        self.assert_no_services()

    def test_changed_gate_is_replaced_atomically_and_keeps_open_inode(self):
        self.assertEqual(self.run_wrapper("install", COMMIT).returncode, 0)
        gate = self.root / "usr/local/sbin/ci-runner-gate"
        old_bytes = gate.read_bytes()
        self.archive_files["backend/deploy/aws/bootstrap/host/ci-runner-gate"] = b"#!/bin/bash\n# next gate\n"
        self.make_archive()
        # POSIX permits renaming an open executable; Windows file sharing does not.
        if os.name == "posix":
            with gate.open("rb") as running:
                result = self.run_wrapper("install", COMMIT)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(running.read(), old_bytes)
                self.assertNotEqual(os.fstat(running.fileno()).st_ino, gate.stat().st_ino)
        else:
            result = self.run_wrapper("install", COMMIT)
            self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(gate.read_bytes(), b"#!/bin/bash\n# next gate\n")
        self.assertEqual(list(gate.parent.glob("*.tmp.*")), [])
        self.assert_no_services()

    def test_operator_configuration_and_wrapper_are_never_replaced(self):
        operator_env = self.root / "etc/rpg-mmo/disk-hygiene.env"
        self.write(operator_env, "# private operator values\nDISK_HYGIENE_JOURNAL_MAX=17M\n")
        installed_wrapper = self.root / "usr/local/sbin/rpg-host-maint"
        installed_wrapper.parent.mkdir(parents=True)
        self.write(installed_wrapper, "manually installed wrapper\n")
        before = self.config.read_bytes()
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(installed_wrapper.read_text(), "manually installed wrapper\n")
        self.assertEqual(self.config.read_bytes(), before)
        self.assertEqual(operator_env.read_text(), "# private operator values\nDISK_HYGIENE_JOURNAL_MAX=17M\n")
        self.assertNotIn("17M", result.stdout + result.stderr)
        self.assertFalse((self.root / "etc/sudoers.d/rpg-host-maint").exists())

    def test_working_tree_scripts_are_never_read(self):
        worktree = self.source / "backend/deploy/host"
        worktree.mkdir(parents=True)
        self.write(worktree / "install-disk-hygiene.sh", "exit 96\n")
        result = self.run_wrapper("install", COMMIT, GIT_CONFIG_COUNT="1",
                                  GIT_CONFIG_KEY_0="core.hooksPath", GIT_CONFIG_VALUE_0="/untrusted")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_no_services()

    def test_archive_symlinks_are_refused_and_staging_is_cleaned(self):
        if os.name == "nt":
            self.skipTest("Git Bash extracts archive symlinks as plain files on Windows")
        self.make_archive(symlink=True)
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(self.installed(), [])
        self.assertEqual(list((self.root / "run").glob("rpg-host-maint.*")),
                         [self.root / "run/rpg-host-maint.lock"])

    def test_staging_is_cleaned_after_success_and_installer_failure(self):
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any(path.is_dir() for path in (self.root / "run").iterdir()))
        self.archive_files["backend/deploy/host/install-disk-hygiene.sh"] = b"exit 7\n"
        self.make_archive()
        result = self.run_wrapper("install", COMMIT)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertFalse(any(path.is_dir() for path in (self.root / "run").iterdir()))

    def test_prune_passes_exit_codes_and_exact_arguments_through(self):
        # prune is independent of the Git checkout and install configuration.
        self.config.unlink()
        operator_env = self.root / "etc/rpg-mmo/disk-hygiene.env"
        settings = ("DISK_HYGIENE_TENANT_STATE_DIRS=/srv/tenants/state\n"
                    "DISK_HYGIENE_HOLD_FILES=/run/operator.hold\n"
                    "DISK_HYGIENE_IMAGE_REPOS=operator/gateway\n"
                    "DISK_HYGIENE_ALERT_MIN_FREE=9G\n"
                    "DISK_HYGIENE_CONTROL_PLANE_REPOS=operator/control-plane\n"
                    "DISK_HYGIENE_SUPERSEDED=0\n")
        self.write(operator_env, settings)
        helper = self.root / "usr/local/sbin/rpg-disk-hygiene"
        helper.parent.mkdir(parents=True)
        expected = ["--wait", "--pipe", "--collect", "--quiet",
                    "--property=EnvironmentFile=" + posix(operator_env),
                    "--property=Nice=10", "--property=IOSchedulingClass=idle",
                    posix(helper), "--apply", "--scope", "cd"]
        for status in (0, 1, 2, 3, 4):
            with self.subTest(status=status):
                self.write(helper, '#!/bin/bash\n'
                                   '[[ "$*" == "--apply --scope cd" ]] || exit 97\n'
                                   '[[ -z ${DOCKER_HOST+x} && -z ${DISK_HYGIENE_SUPERSEDED+x} ]] || exit 98\n'
                                   f'exit {status}\n')
                helper.chmod(0o755)
                result = self.run_wrapper("prune", DOCKER_HOST="unix:///untrusted.sock",
                                          DISK_HYGIENE_SUPERSEDED="1")
                self.assertEqual(result.returncode, status, result.stderr)
                calls = self.systemd_run_log.read_text().splitlines()
                self.assertEqual(calls[-1].rstrip("\t").split("\t"), expected)
                self.assertEqual(len(calls), status + 1)
                self.assertEqual(operator_env.read_text(), settings)
                self.assertEqual(self.calls(), [])
        self.assert_no_services()

    def test_prune_missing_environment_file_refuses_without_starting_prune(self):
        result = self.run_wrapper("prune")
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("missing or unreadable disk hygiene configuration", result.stderr)
        self.assertFalse(self.systemd_run_log.exists())
        self.assertEqual(self.calls(), [])
        self.assert_no_services()

    @unittest.skipUnless(os.name == "posix" and os.geteuid() != 0,
                         "requires POSIX read permissions without root bypass")
    def test_prune_unreadable_environment_file_refuses_without_starting_prune(self):
        operator_env = self.root / "etc/rpg-mmo/disk-hygiene.env"
        self.write(operator_env, "DISK_HYGIENE_SUPERSEDED=0\n")
        operator_env.chmod(0o000)
        try:
            result = self.run_wrapper("prune")
        finally:
            operator_env.chmod(0o600)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("missing or unreadable disk hygiene configuration", result.stderr)
        self.assertFalse(self.systemd_run_log.exists())
        self.assertEqual(self.calls(), [])
        self.assert_no_services()

    def test_lock_contention_exits_seventy_five_without_work(self):
        self.lock_held.touch()
        for args in (("install", COMMIT), ("prune",)):
            with self.subTest(args=args):
                result = self.run_wrapper(*args)
                self.assertEqual(result.returncode, 75, result.stderr)
                self.assertEqual(self.calls(), [])
                self.assertEqual(self.installed(), [])
        self.assert_no_services()

    @unittest.skipUnless(os.name == "posix" and shutil.which("flock"), "requires POSIX flock")
    def test_a_real_held_flock_prevents_installation(self):
        import fcntl

        (self.bin / "flock").unlink()
        with (self.root / "run/rpg-host-maint.lock").open("w") as held:
            fcntl.flock(held, fcntl.LOCK_EX | fcntl.LOCK_NB)
            result = self.run_wrapper("install", COMMIT)
            self.assertEqual(result.returncode, 75, result.stderr)
            self.assertEqual(self.calls(), [])
            self.assertEqual(self.installed(), [])
        self.assert_no_services()


class HostMaintPolicyTests(unittest.TestCase):
    def test_no_service_activation_and_only_one_reload_call(self):
        source = WRAPPER.read_text(encoding="utf-8")
        commands = re.findall(r"^\s*systemctl\s+([^\n]+)", source, re.M)
        self.assertEqual(commands, ["daemon-reload >/dev/null 2>&1 || fail 1 'daemon reload failed'"])
        self.assertNotRegex(source, r"(?m)^\s*(?:kill|pkill|killall|service)\s")
        self.assertIn("--no-docker-log-caps --host-maint", source)

    def test_production_git_commands_drop_root_and_clear_the_environment(self):
        source = WRAPPER.read_text(encoding="utf-8")
        self.assertIn('runuser -u "$source_user" --', source)
        self.assertIn('env -i PATH="$PATH"', source)
        self.assertIn('runuser -u gha-runner -- /usr/bin/test -w "$path"', source)
        self.assertIn('runuser -u gha-runner -- /usr/bin/test -w "$parent"', source)
        self.assertNotIn("stat -c '%u %a' -- \"$path\"", source)
        self.assertEqual(source.count("stat -c '%u %g %a'"), 2)
        self.assertNotRegex(source, r"(?m)^\s*(?:source|eval|\.)\s")


if __name__ == "__main__":
    unittest.main()
