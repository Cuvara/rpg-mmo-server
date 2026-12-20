"""Offline contract for host/disk-hygiene.sh: the real script runs under bash against fake
docker, journalctl, pgrep, runuser, id and df commands put first on PATH. Every fake logs its
calls to one file and answers from fixture files, so the tests assert which commands ran."""

import datetime
import os
import pathlib
import re
import shutil
import stat
import subprocess
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix

SCRIPT = DEPLOY / "host" / "disk-hygiene.sh"

FAKES = {
    "docker": r'''#!/usr/bin/env bash
echo "docker|${DOCKER_HOST:-}|$*" >> "$FAKE_LOG"
F="$FAKE_DIR"
case "$1" in
  info) [[ -e $F/docker_down ]] && exit 1; exit 0 ;;
  ps) cat "$F/ps.txt" 2>/dev/null; exit 0 ;;
  inspect)
    [[ -e $F/inspect_fail ]] && exit 1
    shift 3
    for c in "$@"; do awk -v c="$c" '$1 == c { print $2 }' "$F/containers.txt"; done
    exit 0 ;;
  image)
    case "$2" in
      ls) cat "$F/images.txt" 2>/dev/null; exit 0 ;;
      rm) [[ -e $F/rm_fail ]] && exit 1; exit 0 ;;
    esac ;;
  builder) [[ -e $F/builder_fail ]] && exit 1; exit 0 ;;
  buildx) [[ $2 == du ]] && cat "$F/buildx_du.txt" 2>/dev/null; exit 0 ;;
esac
exit 0
''',
    "journalctl": ('#!/usr/bin/env bash\necho "journalctl|$*" >> "$FAKE_LOG"\n'
                   '[[ -e $FAKE_DIR/journal_fail ]] && exit 1\nexit 0\n'),
    "flock": ('#!/usr/bin/env bash\necho "flock|$*" >> "$FAKE_LOG"\n'
              '[[ -e $FAKE_DIR/lock_busy ]] && exit 75\nexit 0\n'),
    "runuser": '#!/usr/bin/env bash\necho "runuser|$*" >> "$FAKE_LOG"\nshift 3\nexec "$@"\n',
    "id": ('#!/usr/bin/env bash\necho "id|$*" >> "$FAKE_LOG"\n'
           '[[ $2 == ghrunner ]] && { echo 1002; exit 0; }\nexit 1\n'),
    "df": r'''#!/usr/bin/env bash
echo "df|$*" >> "$FAKE_LOG"
n=$(cat "$FAKE_DIR/df.count" 2>/dev/null || echo 0); n=$((n + 1)); echo "$n" > "$FAKE_DIR/df.count"
f="$FAKE_DIR/df$n.txt"; [[ -e $f ]] || f="$FAKE_DIR/df2.txt"
cat "$f"
''',
    "pgrep": r'''#!/usr/bin/env bash
echo "pgrep|$*" >> "$FAKE_LOG"
F="$FAKE_DIR"
if [[ "$*" == *Runner.Listener* ]]; then
  if [[ -e $F/pgrep.listener_after_stop && -e $F/systemctl.stopped ]]; then
    cat "$F/pgrep.listener_after_stop"; exit 0
  fi
  if [[ -s $F/pgrep.listener.txt ]]; then cat "$F/pgrep.listener.txt"; exit 0; fi
  exit 1
fi
if [[ -e $F/pgrep.worker_after_stop && -e $F/systemctl.stopped ]]; then
  cat "$F/pgrep.worker_after_stop"; exit 0
fi
n=$(cat "$F/pgrep.count" 2>/dev/null || echo 0); n=$((n + 1)); echo "$n" > "$F/pgrep.count"
if [[ -e $F/pgrep.busy_from ]] && (( n >= $(cat "$F/pgrep.busy_from") )); then
  cat "$F/pgrep.busy.txt"; exit 0
fi
[[ -e $F/pgrep.rc ]] && exit "$(cat "$F/pgrep.rc")"
if [[ -s $F/pgrep.txt ]]; then cat "$F/pgrep.txt"; exit 0; fi
exit 1
''',
    "systemctl": r'''#!/usr/bin/env bash
echo "systemctl|$*" >> "$FAKE_LOG"
F="$FAKE_DIR"
unit="${@: -1}"
watch() {
  [[ -n ${FAKE_WATCH:-} ]] || return 0
  if [[ -e $FAKE_WATCH ]]; then echo "$1 exists" >> "$F/watch.log"; else echo "$1 gone" >> "$F/watch.log"; fi
}
case "$1" in
  is-active) [[ -e $F/inactive-$unit ]] && exit 3; exit 0 ;;
  stop) watch stop; touch "$F/systemctl.stopped"; exit 0 ;;
  start) watch start; [[ -e $F/start_fail ]] && exit 1; exit 0 ;;
esac
exit 0
''',
}

UNIT = "actions.runner.Cuvara.cuvara-vm-1.service"

DF = ("Filesystem 1-blocks Used Available Capacity Mounted on\n"
      "/dev/x {total} {used} {avail} {pct}% /\n")
SUMMARY = re.compile(r"^disk-hygiene: mode=(apply|dry-run)( [a-z_]+=[^ ]+)+$")


def sha(n):
    return f"{n:040x}"


def image_id(n):
    return f"sha256:{n:064x}"


def created(days):
    when = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=days)
    return when.strftime("%Y-%m-%d %H:%M:%S +0000 UTC")


def age(path, days):
    """Backdate a file or a whole tree, directories last so their mtime stays old."""
    stamp = (datetime.datetime.now().timestamp()) - days * 86400
    path = pathlib.Path(path)
    if path.is_dir() and not path.is_symlink():
        for dirpath, dirnames, filenames in os.walk(path, topdown=False):
            for name in filenames:
                os.utime(os.path.join(dirpath, name), (stamp, stamp))
            os.utime(dirpath, (stamp, stamp))
    else:
        os.utime(path, (stamp, stamp))


REPO_A = "rpg-mmo/gameserver-dotnet"
REPO_B = "rpg-mmo/gateway"


@unittest.skipUnless(BASH, "bash is not available")
class DiskHygieneTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)
        self.bin = self.root / "bin"
        self.fake = self.root / "fake"
        self.run_user = self.root / "runuser-dir"
        self.log = self.root / "calls.log"
        for d in (self.bin, self.fake, self.run_user):
            d.mkdir()
        for name, body in FAKES.items():
            path = self.bin / name
            path.write_text(body, encoding="utf-8", newline="\n")
            path.chmod(path.stat().st_mode | stat.S_IEXEC | stat.S_IXGRP | stat.S_IXOTH)
        self.hold = self.root / "deploy-hold"
        self.images = []
        self.containers = []
        self.runners = []
        self.write_df(90, 3221225472, 84, 4831838208)

    # ---- fixtures -------------------------------------------------------------------
    def write_df(self, pct1, avail1, pct2, avail2):
        total = 31138512896
        for n, (pct, avail) in enumerate(((pct1, avail1), (pct2, avail2)), start=1):
            (self.fake / f"df{n}.txt").write_text(
                DF.format(total=total, used=total - avail, avail=avail, pct=pct),
                encoding="utf-8", newline="\n")

    def add_image(self, repo, tag, n, days):
        self.images.append(f"{repo}\t{tag}\t{image_id(n)}\t{created(days)}")

    def add_container(self, cid, n):
        self.containers.append((cid, image_id(n)))

    def make_runner(self, name, unit=None):
        runner = self.root / name
        for sub in ("bin", "_work/_tool", "_work/_actions", "_work/_temp", "_diag"):
            (runner / sub).mkdir(parents=True)
        if unit is not None:
            (runner / ".service").write_text(unit + "\n", encoding="utf-8", newline="\n")
        self.runners.append(runner)
        return runner

    def put(self, path, content="x", days=0):
        path = pathlib.Path(path)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")
        if days:
            age(path, days)
        return path

    def flush_fixtures(self):
        (self.fake / "images.txt").write_text("\n".join(self.images) + ("\n" if self.images else ""),
                                              encoding="utf-8", newline="\n")
        (self.fake / "ps.txt").write_text("".join(f"{c}\n" for c, _ in self.containers),
                                          encoding="utf-8", newline="\n")
        (self.fake / "containers.txt").write_text("".join(f"{c} {i}\n" for c, i in self.containers),
                                                  encoding="utf-8", newline="\n")
        if not (self.fake / "buildx_du.txt").exists():
            (self.fake / "buildx_du.txt").write_text(
                "ID RECLAIMABLE SIZE LAST ACCESSED\n"
                "aaaaaaaaaa true 1.2GB 4 days ago\nbbbbbbbbbb true 300MB 5 days ago\n"
                "Reclaimable: 1.5GB\nTotal: 1.5GB\n", encoding="utf-8", newline="\n")

    def run_script(self, *args, env=None, runners=True):
        self.flush_fixtures()
        environ = {k: v for k, v in os.environ.items() if not k.startswith("DISK_HYGIENE_")}
        environ["PATH"] = os.pathsep.join([str(self.bin), *self.tool_dirs(), environ.get("PATH", "")])
        environ.update(
            FAKE_LOG=posix(self.log), FAKE_DIR=posix(self.fake),
            DISK_HYGIENE_HOLD_FILES=posix(self.hold),
            DISK_HYGIENE_RUNNER_DIRS=" ".join(posix(r) for r in self.runners) if runners else "",
            DISK_HYGIENE_ROOTLESS_USERS="",
            DISK_HYGIENE_RUN_USER_DIR=posix(self.run_user),
            DISK_HYGIENE_LOCK_FILE=posix(self.root / "disk-hygiene.lock"),
            HOME=posix(self.root),
        )
        environ.update(env or {})
        return subprocess.run([BASH, posix(SCRIPT), *args], cwd=self.root, env=environ,
                              capture_output=True, text=True)

    @staticmethod
    def tool_dirs():
        """On Windows put Git's POSIX tools ahead of System32 (find.exe, sort.exe there differ)."""
        if os.name != "nt":
            return []
        base = pathlib.Path(BASH).parent
        return [str(d) for d in (base, base.parent / "usr" / "bin") if (d / "sort.exe").exists()]

    def calls(self):
        if not self.log.exists():
            return []
        return [line.split("|", 2) for line in self.log.read_text(encoding="utf-8").splitlines()]

    def docker_args(self, host=None):
        return [c[2] for c in self.calls()
                if c[0] == "docker" and (host is None or c[1] == host)]

    def mutating(self):
        out = []
        for call in self.calls():
            if call[0] == "docker" and re.match(r"(builder prune|image prune|image rm)", call[2]):
                out.append(call)
            elif call[0] == "journalctl" and "--vacuum" in call[1]:
                out.append(call)
        return out

    def systemctl_calls(self):
        return [c[1] for c in self.calls() if c[0] == "systemctl"]

    def watch_log(self):
        path = self.fake / "watch.log"
        return path.read_text(encoding="utf-8").split("\n")[:-1] if path.exists() else []

    def removed_tags(self):
        return [a[len("image rm "):] for a in self.docker_args() if a.startswith("image rm ")]

    @staticmethod
    def summary(proc):
        lines = [ln for ln in proc.stdout.splitlines() if ln.startswith("disk-hygiene: mode=")]
        assert lines, proc.stdout + proc.stderr
        return lines[-1], dict(kv.split("=", 1) for kv in lines[-1].split()[1:])

    def ok(self, proc):
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        return self.summary(proc)

    @staticmethod
    def future():
        return (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(days=1)
                ).strftime("%Y-%m-%dT%H:%M:%SZ")

    def full_scenario(self):
        """Old images, a stale runner workspace, a rootless socket: something to delete."""
        for n in range(1, 6):
            self.add_image(REPO_A, sha(n), n, 10 + n)
        runner = self.make_runner("runner1")
        stale = self.put(runner / "_work" / "repo1" / "a.txt")
        age(stale.parent, 30)
        sock = self.run_user / "1002" / "docker.sock"
        sock.parent.mkdir()
        sock.write_text("", encoding="utf-8")
        return runner, stale.parent

    # ---- dry run, mode and arguments --------------------------------------------------
    def test_dry_run_is_default_and_calls_no_mutating_command(self):
        _, ws = self.full_scenario()
        proc = self.run_script(env={"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner", "DISK_HYGIENE_IMAGE_KEEP": "1"})
        line, kv = self.ok(proc)
        self.assertEqual(kv["mode"], "dry-run")
        self.assertEqual(self.mutating(), [])
        self.assertEqual(kv["images_would_remove"], "4")
        self.assertEqual(kv["runner_entries_would_remove"], "1")
        self.assertEqual(kv["rootless_daemons"], "1")
        self.assertTrue(ws.exists())
        self.assertEqual(kv["build_cache_records"], "2")
        self.assertFalse([c for c in self.calls() if c[0] == "runuser"])

    def test_explicit_dry_run_flag_is_the_same(self):
        self.full_scenario()
        self.ok(self.run_script("--dry-run"))
        self.assertEqual(self.mutating(), [])

    def test_apply_prunes_cache_images_and_journal_with_the_configured_limits(self):
        self.full_scenario()
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "1"})
        _, kv = self.ok(proc)
        self.assertEqual(kv["mode"], "apply")
        args = self.docker_args()
        self.assertIn("builder prune -f --filter until=72h", args)
        self.assertIn("builder prune -f --max-used-space 1gb", args)
        self.assertIn("image prune -f --filter until=48h", args)
        self.assertTrue([c for c in self.calls() if c[0] == "journalctl" and "--vacuum-size=200M" in c[1]])
        self.assertEqual(kv["images_removed"], "4")
        self.assertEqual(kv["use_before"], "90%")
        self.assertEqual(kv["use_after"], "84%")
        self.assertEqual(kv["avail_before"], "3.0G")
        self.assertEqual(kv["avail_after"], "4.5G")

    def test_unknown_argument_is_a_usage_error(self):
        proc = self.run_script("--bogus")
        self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    def test_help_exits_zero_and_changes_nothing(self):
        proc = self.run_script("--help")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("Dry run is the default", proc.stdout)
        self.assertEqual(self.calls(), [])

    def test_invalid_configuration_is_a_usage_error(self):
        for name, value in (("DISK_HYGIENE_IMAGE_KEEP", "-1"), ("DISK_HYGIENE_IMAGE_AGE_DAYS", "x"),
                            ("DISK_HYGIENE_BUILD_CACHE_AGE", "--all"), ("DISK_HYGIENE_JOURNAL_MAX", "1;2"),
                            ("DISK_HYGIENE_WORKSPACE_AGE_DAYS", "1.5")):
            with self.subTest(name=name):
                proc = self.run_script("--apply", env={name: value})
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.mutating(), [])

    def test_unreachable_docker_exits_one_and_changes_nothing(self):
        (self.fake / "docker_down").write_text("", encoding="utf-8")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)
        self.assertEqual(self.mutating(), [])

    # ---- deploy hold ------------------------------------------------------------------
    def test_valid_hold_skips_everything(self):
        _, ws = self.full_scenario()
        self.hold.write_text(f"owner=measure\ntask=t1\nexpires={self.future()}\n", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"})
        line, kv = self.ok(proc)
        self.assertIn("disk-hygiene: skipped, deploy hold present", proc.stdout)
        self.assertEqual(kv["held"], "1")
        self.assertEqual(self.calls(), [])
        self.assertTrue(ws.exists())

    def test_expired_hold_does_not_hold(self):
        self.full_scenario()
        self.hold.write_text("expires=2000-01-01T00:00:00Z\n", encoding="utf-8")
        proc = self.run_script("--apply")
        line, kv = self.ok(proc)
        self.assertEqual(kv["held"], "0")
        self.assertEqual(kv["hold_expired"], "1")
        self.assertTrue(self.mutating())
        self.assertTrue(self.hold.exists())

    def test_hold_without_expires_holds(self):
        self.full_scenario()
        self.hold.write_text("owner=measure\ntask=t1\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(kv["held"], "1")
        self.assertEqual(self.calls(), [])

    def test_hold_with_unparsable_expires_holds_and_is_never_executed(self):
        self.hold.write_text("expires=$(touch executed)\nowner=`touch executed2`\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(kv["held"], "1")
        self.assertFalse((self.root / "executed").exists())
        self.assertFalse((self.root / "executed2").exists())

    def test_hold_with_crlf_line_endings_is_parsed(self):
        self.hold.write_bytes(f"expires=2000-01-01T00:00:00Z\r\n".encode())
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(kv["held"], "0")

    def test_any_one_of_several_hold_files_holds(self):
        second = self.root / "second-hold"
        second.write_text(f"expires={self.future()}\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_HOLD_FILES": f"{posix(self.hold)} {posix(second)}"}))
        self.assertEqual(kv["held"], "1")
        self.assertEqual(self.calls(), [])

    # ---- images -----------------------------------------------------------------------
    def test_images_used_by_any_container_are_never_removed(self):
        for n in range(1, 6):
            self.add_image(REPO_A, sha(n), n, 10 + n)
        self.add_container("c-running", 2)
        self.add_container("c-exited", 3)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "1"}))
        self.assertEqual(sorted(self.removed_tags()), sorted([f"{REPO_A}:{sha(4)}", f"{REPO_A}:{sha(5)}"]))
        self.assertEqual((kv["images_kept_in_use"], kv["images_kept_newest"], kv["images_removed"]),
                         ("2", "1", "2"))

    def test_a_failed_container_lookup_removes_no_image(self):
        for n in range(1, 4):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        self.add_container("c1", 3)
        (self.fake / "inspect_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual((kv["images_step_skipped"], kv["step_failures"]), ("1", "1"))
        self.assertTrue(any(c[0] == "docker" and c[2].startswith("builder prune") for c in self.mutating()),
                        "remaining steps still run after a skipped image step")

    def test_a_failed_container_lookup_in_dry_run_exits_zero(self):
        for n in range(1, 4):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        self.add_container("c1", 3)
        (self.fake / "inspect_fail").write_text("", encoding="utf-8")
        _, kv = self.ok(self.run_script(env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual((kv["images_step_skipped"], kv["step_failures"]), ("1", "0"))

    def test_non_sha_tags_and_other_repositories_are_never_removed(self):
        self.add_image(REPO_A, "dev", 1, 30)
        self.add_image(REPO_A, "cuvara-dev", 2, 30)
        self.add_image(REPO_A, "prev-abc", 3, 30)
        self.add_image(REPO_B, "drill-prev-x", 4, 30)
        self.add_image("other/app", sha(5), 5, 30)
        self.add_image("<none>", "<none>", 6, 30)
        self.add_image(REPO_A, sha(0xabc).upper(), 7, 30)
        self.add_image(REPO_A, sha(8)[:-1], 8, 30)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual(kv["images_kept_other_tags"], "6")

    def test_newest_keep_images_are_kept_per_repository(self):
        for n in range(1, 6):
            self.add_image(REPO_A, sha(n), n, 10 + n)
            self.add_image(REPO_B, sha(100 + n), 100 + n, 10 + n)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "3"}))
        self.assertEqual(sorted(self.removed_tags()), sorted(
            [f"{REPO_A}:{sha(4)}", f"{REPO_A}:{sha(5)}", f"{REPO_B}:{sha(104)}", f"{REPO_B}:{sha(105)}"]))
        self.assertEqual(kv["images_kept_newest"], "6")

    def test_images_younger_than_the_age_limit_are_kept(self):
        self.add_image(REPO_A, sha(1), 1, 0.5)
        self.add_image(REPO_A, sha(2), 2, 1.5)
        self.add_image(REPO_A, sha(3), 3, 9)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(3)}"])
        self.assertEqual(kv["images_kept_young"], "2")

    def test_an_unparsable_creation_time_keeps_the_image(self):
        self.images.append(f"{REPO_A}\t{sha(1)}\t{image_id(1)}\tnot a date")
        self.add_image(REPO_A, sha(2), 2, 30)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(2)}"])

    def test_a_failed_image_removal_is_counted_and_does_not_abort(self):
        self.add_image(REPO_A, sha(1), 1, 30)
        self.add_image(REPO_A, sha(2), 2, 31)
        (self.fake / "rm_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual((kv["images_rm_failed"], kv["images_removed"]), ("2", "0"))
        self.assertEqual(kv["step_failures"], "2")
        self.assertTrue([c for c in self.calls() if c[0] == "journalctl"])

    def test_image_removal_never_forces_and_no_wide_prune_or_volume_command_ever_runs(self):
        self.full_scenario()
        self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_ROOTLESS_USERS": "ghrunner", "DISK_HYGIENE_IMAGE_KEEP": "0"}))
        for call in (c for c in self.calls() if c[0] == "docker"):
            args = call[2]
            self.assertNotIn("volume", args)
            self.assertNotIn("system", args)
            if args.startswith("image rm"):
                self.assertNotRegex(args, r"( -f| --force)")
            if "prune" in args:
                self.assertNotRegex(args, r"(^| )(-a|--all)( |$)")
        self.assertTrue(self.removed_tags())

    # ---- images grouped by image ID (Revision 1) ---------------------------------------
    def test_an_id_with_a_bare_sha_and_a_game_sha_tag_is_removed_by_both_tags(self):
        self.add_image(REPO_A, sha(1), 1, 10)
        self.add_image(REPO_A, "cuvara-" + sha(1), 1, 10)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(sorted(self.removed_tags()),
                         sorted([f"{REPO_A}:{sha(1)}", f"{REPO_A}:cuvara-{sha(1)}"]))
        self.assertEqual((kv["images_removed"], kv["images_rm_failed"]), ("1", "0"))

    def test_an_id_that_also_carries_dev_or_a_task_tag_is_kept_whole(self):
        self.add_image(REPO_A, sha(1), 1, 10)
        self.add_image(REPO_A, "dev", 1, 10)
        self.add_image(REPO_A, sha(2), 2, 10)
        self.add_image(REPO_A, "cuvara-" + sha(2), 2, 10)
        self.add_image(REPO_A, "prev-x", 2, 10)
        self.add_image(REPO_B, "cuvara-" + sha(3), 3, 10)
        self.add_image(REPO_B, "cuvara-dev", 3, 10)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual(kv["images_kept_other_tags"], "3")

    def test_keep_newest_counts_image_ids_not_tags(self):
        for n in range(1, 5):
            self.add_image(REPO_A, sha(n), n, 10 + n)
            self.add_image(REPO_A, "cuvara-" + sha(n), n, 10 + n)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "2"}))
        self.assertEqual(sorted(self.removed_tags()), sorted(
            [f"{REPO_A}:{sha(3)}", f"{REPO_A}:cuvara-{sha(3)}",
             f"{REPO_A}:{sha(4)}", f"{REPO_A}:cuvara-{sha(4)}"]))
        self.assertEqual((kv["images_kept_newest"], kv["images_removed"]), ("2", "2"))

    def test_an_id_used_by_a_container_keeps_all_of_its_tags(self):
        self.add_image(REPO_A, sha(1), 1, 20)
        self.add_image(REPO_A, "cuvara-" + sha(1), 1, 20)
        self.add_container("c1", 1)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual(kv["images_kept_in_use"], "1")

    def test_one_failed_tag_removal_counts_the_id_once_as_failed(self):
        self.add_image(REPO_A, sha(1), 1, 20)
        self.add_image(REPO_A, "cuvara-" + sha(1), 1, 20)
        (self.fake / "rm_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual(len(self.removed_tags()), 2)
        self.assertEqual((kv["images_rm_failed"], kv["images_removed"], kv["step_failures"]),
                         ("1", "0", "1"))

    def test_dry_run_counts_ids_and_removes_nothing(self):
        self.add_image(REPO_A, sha(1), 1, 20)
        self.add_image(REPO_A, "cuvara-" + sha(1), 1, 20)
        _, kv = self.ok(self.run_script(env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(kv["images_would_remove"], "1")
        self.assertEqual(self.mutating(), [])

    def test_image_steps_run_before_the_build_cache_prune(self):
        self.full_scenario()
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        args = self.docker_args("")
        first_rm = next(i for i, a in enumerate(args) if a.startswith("image rm "))
        dangling = next(i for i, a in enumerate(args) if a.startswith("image prune"))
        builders = [i for i, a in enumerate(args) if a.startswith("builder prune")]
        self.assertEqual(len(builders), 2)
        self.assertLess(first_rm, dangling)
        self.assertLess(dangling, min(builders))

    def test_the_env_example_documents_the_two_day_image_age(self):
        text = (DEPLOY / "host" / "disk-hygiene.env.example").read_text(encoding="utf-8")
        self.assertIn("# DISK_HYGIENE_IMAGE_AGE_DAYS=2\n", text)
        self.assertNotIn("DISK_HYGIENE_IMAGE_AGE_DAYS=3", text)

    # ---- rootless daemons -------------------------------------------------------------
    def test_rootless_prune_runs_only_when_the_socket_exists(self):
        env = {"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}
        self.add_image(REPO_A, sha(1), 1, 30)
        self.ok(self.run_script("--apply", env=env))
        self.assertEqual([c for c in self.calls() if c[0] == "runuser"], [])
        self.assertEqual([c for c in self.calls() if c[0] == "docker" and c[1]], [])

        self.log.unlink()
        sock = self.run_user / "1002" / "docker.sock"
        sock.parent.mkdir()
        sock.write_text("", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env=env))
        self.assertEqual(kv["rootless_daemons"], "1")
        rootless = [c for c in self.calls() if c[0] == "docker" and c[1]]
        self.assertTrue(all(c[1].startswith("unix://") and c[1].endswith("/1002/docker.sock") for c in rootless))
        self.assertEqual(sorted(c[2] for c in rootless), sorted([
            "builder prune -f --filter until=72h", "builder prune -f --max-used-space 1gb",
            "image prune -f --filter until=48h"]))
        self.assertTrue([c for c in self.calls() if c[0] == "runuser" and c[1].startswith("-u ghrunner -- ")])
        # Dangling images go before the build cache on the rootless daemon too.
        order = [c[2].split(" -f")[0] for c in rootless]
        self.assertEqual(order[0], "image prune")
        self.assertEqual(order[1:], ["builder prune", "builder prune"])

    def test_rootless_dry_run_calls_nothing_on_the_rootless_daemon(self):
        self.full_scenario()
        _, kv = self.ok(self.run_script(env={"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}))
        self.assertEqual(kv["rootless_daemons"], "1")
        self.assertEqual([c for c in self.calls() if c[0] in ("runuser",) or (c[0] == "docker" and c[1])], [])

    # ---- runner work dirs -------------------------------------------------------------
    def worker_line(self, runner, pid=4242):
        return f"{pid} {posix(runner)}/bin/Runner.Worker spawnclient 3 4\n"

    def test_a_busy_runners_workspace_is_untouched(self):
        busy = self.make_runner("busy")
        idle = self.make_runner("idle")
        busy_ws = self.put(busy / "_work" / "repo" / "f.txt").parent
        idle_ws = self.put(idle / "_work" / "repo" / "f.txt").parent
        age(busy_ws, 30)
        age(idle_ws, 30)
        (self.fake / "pgrep.txt").write_text(self.worker_line(busy), encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(busy_ws.exists())
        self.assertFalse(idle_ws.exists())
        self.assertEqual((kv["runners_busy"], kv["runners_idle"], kv["runner_entries_removed"]), ("1", "1", "1"))

    def test_a_worker_that_cannot_be_attributed_blocks_every_runner(self):
        first = self.make_runner("r1")
        second = self.make_runner("r2")
        spaces = [self.put(r / "_work" / "repo" / "f.txt").parent for r in (first, second)]
        for ws in spaces:
            age(ws, 30)
        (self.fake / "pgrep.txt").write_text("4242 /opt/other/bin/Runner.Worker spawnclient 3 4\n",
                                             encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(all(ws.exists() for ws in spaces))
        self.assertEqual((kv["runners_busy"], kv["runners_idle"], kv["runner_entries_removed"]), ("2", "0", "0"))

    def test_a_pgrep_error_blocks_every_runner(self):
        runner = self.make_runner("r1")
        ws = self.put(runner / "_work" / "repo" / "f.txt").parent
        age(ws, 30)
        (self.fake / "pgrep.rc").write_text("2", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(ws.exists())
        self.assertEqual(kv["runners_busy"], "1")

    def test_a_runner_that_turns_busy_before_a_removal_is_left_alone(self):
        runner = self.make_runner("r1")
        ws = self.put(runner / "_work" / "repo" / "f.txt").parent
        age(ws, 30)
        (self.fake / "pgrep.busy_from").write_text("2", encoding="utf-8")
        (self.fake / "pgrep.busy.txt").write_text(self.worker_line(runner), encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(ws.exists())
        self.assertEqual(kv["runner_entries_removed"], "0")

    def test_stale_entries_go_fresh_ones_and_runner_files_stay(self):
        runner = self.make_runner("r1")
        work = runner / "_work"
        stale_ws = self.put(work / "old_repo" / "a" / "f.txt").parents[1]
        fresh_ws = self.put(work / "new_repo" / "f.txt").parent
        mixed_ws = self.put(work / "mixed" / "old.txt").parent
        self.put(mixed_ws / "new.txt")
        age(mixed_ws / "old.txt", 30)
        age(stale_ws, 30)
        stale_tmp = self.put(work / "_temp" / "old_tmp" / "f.txt").parent
        fresh_tmp = self.put(work / "_temp" / "new_tmp" / "f.txt").parent
        age(stale_tmp, 30)
        stale_diag = self.put(runner / "_diag" / "Worker_old.log", days=30)
        fresh_diag = self.put(runner / "_diag" / "Worker_new.log")
        keep = [
            self.put(work / "_tool" / "node" / "bin", days=30),
            self.put(work / "_actions" / "x" / "action.yml", days=30),
            self.put(runner / ".runner", days=30),
            self.put(runner / ".credentials", days=30),
            self.put(runner / "bin" / "Runner.Listener", days=30),
        ]
        for path in (work / "_tool", work / "_actions"):
            age(path, 30)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertFalse(stale_ws.exists())
        self.assertFalse(stale_tmp.exists())
        self.assertFalse(stale_diag.exists())
        for path in (fresh_ws, mixed_ws, fresh_tmp, fresh_diag, *keep, work / "_temp", work / "_tool"):
            self.assertTrue(path.exists(), path)
        self.assertEqual(kv["runner_entries_removed"], "3")

    def test_a_symlink_entry_pointing_outside_the_runner_is_not_followed(self):
        runner = self.make_runner("r1")
        outside = self.root / "outside"
        victim = self.put(outside / "precious.txt", days=30)
        age(outside, 30)
        try:
            os.symlink(outside, runner / "_work" / "link", target_is_directory=True)
            os.symlink(outside, runner / "_work" / "_temp" / "link2", target_is_directory=True)
            os.symlink(victim, runner / "_diag" / "link3")
        except (OSError, NotImplementedError) as exc:
            self.skipTest(f"cannot create symlinks here: {exc}")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(victim.exists())
        self.assertTrue(outside.exists())
        self.assertEqual(kv["runner_entries_removed"], "0")

    def test_a_missing_runner_dir_is_skipped(self):
        self.runners.append(self.root / "does-not-exist")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual((kv["runners_idle"], kv["runners_busy"]), ("0", "0"))

    def test_the_workspace_age_limit_is_configurable(self):
        runner = self.make_runner("r1")
        ws = self.put(runner / "_work" / "repo" / "f.txt").parent
        age(ws, 3)
        self.ok(self.run_script("--apply"))
        self.assertTrue(ws.exists())
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_WORKSPACE_AGE_DAYS": "2"}))
        self.assertFalse(ws.exists())

    # ---- runner fence (Revision 2) ------------------------------------------------------
    def stale_workspace(self, runner, name="repo"):
        ws = self.put(runner / "_work" / name / "f.txt").parent
        age(ws, 30)
        return ws

    def listener_line(self, runner, pid=4343):
        return f"{pid} {posix(runner)}/bin/Runner.Listener run --startuptype service\n"

    def test_an_active_runner_unit_is_stopped_before_the_removal_and_started_after_it(self):
        runner = self.make_runner("r1", UNIT)
        ws = self.stale_workspace(runner)
        _, kv = self.ok(self.run_script("--apply", env={"FAKE_WATCH": posix(ws)}))
        self.assertEqual(self.systemctl_calls(),
                         [f"is-active -q {UNIT}", f"stop {UNIT}", f"start {UNIT}"])
        # The workspace still existed when the unit stopped and was gone when it started.
        self.assertEqual(self.watch_log(), ["stop exists", "start gone"])
        self.assertFalse(ws.exists())
        self.assertEqual((kv["runners_fenced"], kv["runner_restart_failed"], kv["runner_entries_removed"]),
                         ("1", "0", "1"))

    def test_a_worker_that_appears_after_the_stop_blocks_the_removal_and_the_unit_restarts(self):
        runner = self.make_runner("r1", UNIT)
        ws = self.stale_workspace(runner)
        (self.fake / "pgrep.worker_after_stop").write_text(self.worker_line(runner), encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(ws.exists())
        self.assertEqual(self.systemctl_calls(),
                         [f"is-active -q {UNIT}", f"stop {UNIT}", f"start {UNIT}"])
        self.assertEqual((kv["runners_busy"], kv["runners_idle"], kv["runner_entries_removed"]),
                         ("1", "0", "0"))

    def test_a_listener_still_running_after_the_stop_blocks_the_removal(self):
        runner = self.make_runner("r1", UNIT)
        ws = self.stale_workspace(runner)
        (self.fake / "pgrep.listener_after_stop").write_text(self.listener_line(runner), encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(ws.exists())
        self.assertIn(f"start {UNIT}", self.systemctl_calls())
        self.assertEqual(kv["runners_busy"], "1")

    def test_an_inactive_runner_unit_is_never_started(self):
        runner = self.make_runner("r1", UNIT)
        ws = self.stale_workspace(runner)
        (self.fake / f"inactive-{UNIT}").write_text("", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertFalse(ws.exists())
        self.assertEqual(self.systemctl_calls(), [f"is-active -q {UNIT}"])
        self.assertEqual(kv["runners_fenced"], "0")

    def test_without_a_unit_a_live_listener_of_the_runner_skips_it(self):
        runner = self.make_runner("r1")
        ws = self.stale_workspace(runner)
        (self.fake / "pgrep.listener.txt").write_text(self.listener_line(runner), encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(ws.exists())
        self.assertEqual(self.systemctl_calls(), [])
        self.assertEqual((kv["runners_busy"], kv["runners_idle"]), ("1", "0"))

    def test_an_invalid_service_file_is_not_used_and_a_live_listener_skips_the_runner(self):
        runner = self.make_runner("r1", "actions.runner.x.service; touch executed")
        ws = self.stale_workspace(runner)
        (self.fake / "pgrep.listener.txt").write_text(self.listener_line(runner), encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(ws.exists())
        self.assertEqual(self.systemctl_calls(), [])
        self.assertFalse((self.root / "executed").exists())
        self.assertEqual(kv["runners_busy"], "1")

    def test_a_listener_of_another_install_does_not_block_this_runner(self):
        runner = self.make_runner("r1")
        ws = self.stale_workspace(runner)
        (self.fake / "pgrep.listener.txt").write_text(
            "4343 /opt/other/bin/Runner.Listener run\n", encoding="utf-8")
        self.ok(self.run_script("--apply"))
        self.assertFalse(ws.exists())

    def test_without_a_unit_and_without_a_listener_the_runner_is_cleaned_without_systemctl(self):
        runner = self.make_runner("r1")
        ws = self.stale_workspace(runner)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertFalse(ws.exists())
        self.assertEqual(self.systemctl_calls(), [])
        self.assertEqual((kv["runner_entries_removed"], kv["runners_fenced"]), ("1", "0"))

    def test_dry_run_never_calls_systemctl(self):
        runner = self.make_runner("r1", UNIT)
        ws = self.stale_workspace(runner)
        _, kv = self.ok(self.run_script())
        self.assertTrue(ws.exists())
        self.assertEqual(self.systemctl_calls(), [])
        self.assertEqual(kv["runner_entries_would_remove"], "1")

    def test_a_runner_without_stale_entries_is_not_stopped(self):
        runner = self.make_runner("r1", UNIT)
        fresh = self.put(runner / "_work" / "repo" / "f.txt").parent
        _, kv = self.ok(self.run_script("--apply"))
        self.assertTrue(fresh.exists())
        self.assertEqual(self.systemctl_calls(), [])
        self.assertEqual(kv["runners_fenced"], "0")

    def test_a_failed_restart_is_counted_and_the_script_exits_one(self):
        runner = self.make_runner("r1", UNIT)
        ws = self.stale_workspace(runner)
        (self.fake / "start_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual((kv["runner_restart_failed"], kv["runners_fenced"]), ("1", "0"))
        self.assertGreaterEqual(int(kv["step_failures"]), 1)
        self.assertFalse(ws.exists())
        # One attempt only: the exit trap must not retry a unit that already failed.
        self.assertEqual(self.systemctl_calls().count(f"start {UNIT}"), 1)

    def test_the_exit_trap_restarts_the_unit_when_the_removal_is_interrupted(self):
        runner = self.make_runner("r1", UNIT)
        ws = self.stale_workspace(runner)
        fake_rm = self.bin / "rm"
        fake_rm.write_text('#!/usr/bin/env bash\nkill -TERM "$PPID"\nexit 1\n', encoding="utf-8", newline="\n")
        fake_rm.chmod(fake_rm.stat().st_mode | stat.S_IEXEC | stat.S_IXGRP | stat.S_IXOTH)
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 143, proc.stdout + proc.stderr)
        self.assertTrue(ws.exists())
        self.assertEqual(self.systemctl_calls().count(f"start {UNIT}"), 1)
        self.assertLess(self.systemctl_calls().index(f"stop {UNIT}"),
                        self.systemctl_calls().index(f"start {UNIT}"))

    # ---- single-instance lock and exit codes (Revision 3) --------------------------------
    def lock_scenario(self):
        """Something for every step to do: old images, a stale workspace behind an active unit."""
        for n in range(1, 4):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        runner = self.make_runner("r1", UNIT)
        return self.stale_workspace(runner)

    def test_a_busy_lock_skips_the_run_and_touches_nothing(self):
        ws = self.lock_scenario()
        (self.fake / "lock_busy").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("disk-hygiene: skipped, another run holds the lock", proc.stdout)
        self.assertEqual([c[0] for c in self.calls()], ["flock"])
        self.assertEqual(self.mutating(), [])
        self.assertEqual(self.systemctl_calls(), [])
        self.assertTrue(ws.exists())

    def test_the_lock_is_taken_before_any_change_and_the_fd_is_held(self):
        self.lock_scenario()
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        calls = self.calls()
        first = [i for i, c in enumerate(calls) if c[0] == "flock"]
        self.assertEqual(len(first), 1)
        self.assertEqual(calls[first[0]][1], "-n -E 75 9")
        for kind in ("docker", "systemctl", "journalctl", "df"):
            self.assertTrue([i for i, c in enumerate(calls) if c[0] == kind and i < first[0]] == [],
                            f"{kind} ran before the lock")
        self.assertTrue((self.root / "disk-hygiene.lock").exists())

    def test_a_dry_run_takes_no_lock_and_never_opens_the_lock_file(self):
        self.lock_scenario()
        proc = self.run_script(env={"DISK_HYGIENE_LOCK_FILE": posix(self.root / "no-such-dir" / "x.lock"),
                                    "DISK_HYGIENE_FLOCK": "no-such-flock-command"})
        self.ok(proc)
        self.assertEqual([c for c in self.calls() if c[0] == "flock"], [])
        self.assertFalse((self.root / "no-such-dir").exists())

    def test_a_missing_flock_is_a_configuration_error_before_any_change(self):
        self.lock_scenario()
        proc = self.run_script("--apply", env={"DISK_HYGIENE_FLOCK": "no-such-flock-command"})
        self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    def test_an_unopenable_lock_file_is_a_configuration_error_before_any_change(self):
        self.lock_scenario()
        proc = self.run_script("--apply", env={
            "DISK_HYGIENE_LOCK_FILE": posix(self.root / "no-such-dir" / "x.lock")})
        self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    def test_a_lock_failure_other_than_busy_is_a_configuration_error(self):
        fake = self.bin / "flock"
        fake.write_text('#!/usr/bin/env bash\nexit 64\n', encoding="utf-8", newline="\n")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.mutating(), [])

    def test_the_lock_env_key_is_documented_in_the_example(self):
        text = (DEPLOY / "host" / "disk-hygiene.env.example").read_text(encoding="utf-8")
        self.assertIn("# DISK_HYGIENE_LOCK_FILE=/run/rpg-disk-hygiene.lock\n", text)

    def test_the_service_unit_lets_exit_three_fail_the_unit(self):
        text = (DEPLOY / "systemd" / "rpg-disk-hygiene.service").read_text(encoding="utf-8")
        self.assertNotIn("SuccessExitStatus", text)

    # Real util-linux flock: a held lock is honoured and released on every exit path.
    def real_flock(self):
        if os.name == "nt" or not shutil.which("flock"):
            self.skipTest("util-linux flock is not available")
        (self.bin / "flock").unlink()

    def hold_lock(self):
        path = self.root / "disk-hygiene.lock"
        holder = subprocess.Popen(
            [BASH, "-c", 'exec 9>>"$1"; flock 9; echo ready; exec sleep 60', "_", posix(path)],
            stdout=subprocess.PIPE, text=True)
        self.addCleanup(holder.wait)
        self.addCleanup(holder.terminate)
        self.assertEqual(holder.stdout.readline().strip(), "ready")
        return holder

    def test_a_real_held_lock_makes_a_second_run_skip_and_release_lets_it_run(self):
        self.real_flock()
        ws = self.lock_scenario()
        holder = self.hold_lock()
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertIn("another run holds the lock", proc.stdout)
        self.assertEqual(self.calls(), [])
        self.assertTrue(ws.exists())
        holder.terminate()
        holder.wait()
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(kv["mode"], "apply")
        self.assertFalse(ws.exists())

    def test_the_lock_is_released_after_a_normal_run_and_after_failed_runs(self):
        self.real_flock()
        self.lock_scenario()
        self.ok(self.run_script("--apply"))
        (self.fake / "start_fail").write_text("", encoding="utf-8")
        self.stale_workspace(self.runners[0], "repo2")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)
        (self.fake / "start_fail").unlink()
        (self.fake / "docker_down").write_text("", encoding="utf-8")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)
        (self.fake / "docker_down").unlink()
        (self.fake / "builder_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertNotIn("another run holds the lock", proc.stdout)
        (self.fake / "builder_fail").unlink()
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        self.assertNotIn("another run holds the lock", proc.stdout)

    # Failed best-effort steps: the rest still runs, the summary prints, the exit code is 3.
    def assert_partial_failure(self, proc, ws=None):
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        line, kv = self.summary(proc)
        self.assertRegex(line, SUMMARY)
        self.assertGreaterEqual(int(kv["step_failures"]), 1)
        self.assertTrue([c for c in self.calls() if c[0] == "journalctl" and "--vacuum" in c[1]]
                        or (self.fake / "journal_fail").exists())
        return kv

    def test_a_failing_builder_prune_still_runs_the_remaining_steps_and_exits_three(self):
        ws = self.lock_scenario()
        (self.fake / "builder_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        kv = self.assert_partial_failure(proc)
        self.assertEqual(kv["step_failures"], "2")
        self.assertFalse(ws.exists())
        self.assertIn(f"start {UNIT}", self.systemctl_calls())
        self.assertEqual(kv["images_removed"], "3")

    def test_a_failing_journal_vacuum_still_prints_the_summary_and_exits_three(self):
        ws = self.lock_scenario()
        (self.fake / "journal_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        kv = self.assert_partial_failure(proc)
        self.assertEqual(kv["step_failures"], "1")
        self.assertFalse(ws.exists())
        self.assertEqual(kv["images_removed"], "3")
        self.assertEqual(kv["use_after"], "84%")

    def test_a_failing_workspace_removal_still_runs_the_later_steps_and_exits_three(self):
        runner = self.make_runner("r1")
        ws = self.stale_workspace(runner)
        fake_rm = self.bin / "rm"
        fake_rm.write_text("#!/usr/bin/env bash\nexit 1\n", encoding="utf-8", newline="\n")
        fake_rm.chmod(fake_rm.stat().st_mode | stat.S_IEXEC | stat.S_IXGRP | stat.S_IXOTH)
        proc = self.run_script("--apply")
        kv = self.assert_partial_failure(proc)
        self.assertEqual((kv["step_failures"], kv["runner_entries_removed"]), ("1", "0"))
        self.assertTrue(ws.exists())

    def test_a_failing_image_removal_exits_three_and_the_rest_still_runs(self):
        self.lock_scenario()
        (self.fake / "rm_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        kv = self.assert_partial_failure(proc)
        self.assertEqual(kv["images_rm_failed"], "3")
        self.assertIn("builder prune -f --filter until=72h", self.docker_args())
        self.assertIn(f"start {UNIT}", self.systemctl_calls())

    def test_a_runner_restart_failure_wins_over_other_failed_steps(self):
        self.lock_scenario()
        (self.fake / "start_fail").write_text("", encoding="utf-8")
        (self.fake / "builder_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual(kv["runner_restart_failed"], "1")
        self.assertGreaterEqual(int(kv["step_failures"]), 3)

    def test_a_clean_run_still_exits_zero_and_a_dry_run_never_exits_three(self):
        self.lock_scenario()
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(kv["step_failures"], "0")
        (self.fake / "rm_fail").write_text("", encoding="utf-8")
        (self.fake / "builder_fail").write_text("", encoding="utf-8")
        self.ok(self.run_script())

    def test_the_env_example_documents_the_systemctl_override(self):
        text = (DEPLOY / "host" / "disk-hygiene.env.example").read_text(encoding="utf-8")
        self.assertIn("# DISK_HYGIENE_SYSTEMCTL=systemctl\n", text)

    # ---- output -----------------------------------------------------------------------
    def test_summary_is_counts_only_with_no_names_paths_or_addresses(self):
        self.full_scenario()
        self.add_container("c1", 2)
        proc = self.run_script("--apply", env={
            "DISK_HYGIENE_ROOTLESS_USERS": "ghrunner", "DISK_HYGIENE_IMAGE_KEEP": "1"})
        line, _ = self.ok(proc)
        self.assertRegex(line, SUMMARY)
        everything = proc.stdout + proc.stderr
        for secret in ("rpg-mmo", "gameserver", sha(1), "sha256", self.root.name, "/home", "runner1",
                       "ghrunner"):
            self.assertNotIn(secret, everything)
        self.assertNotRegex(everything, r"\d+\.\d+\.\d+\.\d+")

    def test_dry_run_summary_uses_would_keys(self):
        self.full_scenario()
        line, kv = self.ok(self.run_script())
        self.assertRegex(line, SUMMARY)
        self.assertIn("images_would_remove", kv)
        self.assertNotIn("images_removed", kv)


if __name__ == "__main__":
    unittest.main()
