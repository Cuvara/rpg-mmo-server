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
echo "dockerhome|${HOME:-}|$*" >> "$FAKE_LOG"
echo "dockerapi|${DOCKER_API_VERSION:-unset}|$*" >> "$FAKE_LOG"
F="$FAKE_DIR"
case "$1" in
  info) [[ -e $F/docker_down ]] && exit 1; exit 0 ;;
  ps)
    if [[ "$*" == *name=^buildx_buildkit_* ]]; then
      [[ -e $F/stale_list_fail ]] && exit 1
      cat "$F/stale_builders.txt" 2>/dev/null; exit 0
    fi
    cat "$F/ps.txt" 2>/dev/null; exit 0 ;;
  inspect)
    if [[ $3 == '{{.State.Running}}' ]]; then
      [[ -e $F/stale_running_fail ]] && exit 1
      awk -v c="$4" '$1 == c { print $2; f = 1 } END { exit !f }' "$F/stale_running.txt"
      exit $?
    fi
    if [[ $3 == '{{.Created}}' ]]; then
      [[ -e $F/stale_inspect_fail ]] && exit 1
      awk -v c="$4" '$1 == c { print substr($0, length($1) + 2); f = 1 } END { exit !f }' "$F/stale_created.txt"
      exit $?
    fi
    if [[ $3 == *LogPath* ]]; then
      [[ -e $F/loginspect_fail ]] && exit 1
      fmt=$3
      shift 3
      # Like the real docker inspect: a literal backslash-t in --format is not expanded.
      if [[ $fmt == *'\t'* ]]; then
        for c in "$@"; do awk -F'\t' -v c="$c" '$1 == c { gsub(/\t/, "\\t"); print }' "$F/logs.txt"; done
        exit 0
      fi
      for c in "$@"; do awk -F'\t' -v c="$c" '$1 == c' "$F/logs.txt"; done
      exit 0
    fi
    [[ -e $F/inspect_fail ]] && exit 1
    shift 3
    for c in "$@"; do awk -v c="$c" '$1 == c { print $2 }' "$F/containers.txt"; done
    exit 0 ;;
  image)
    case "$2" in
      ls) cat "$F/images.txt" 2>/dev/null; exit 0 ;;
      rm) [[ -e $F/rm_fail ]] && exit 1; exit 0 ;;
      inspect)
        # docker image inspect --format {{.Id}} <ref>: the image id of a tag or id from refs.txt
        # ("<ref> <id>"); a ref that is not listed does not resolve.
        if [[ $4 == '{{.Id}}' ]]; then
          awk -v r="$5" '$1 == r { print $2; f = 1 } END { exit !f }' "$F/refs.txt" 2>/dev/null
          exit $?
        fi
        # docker image inspect --format {{.Size}} <id>: one size per id from sizes.txt ("<id> <bytes>").
        awk -v i="$5" '$1 == i { print $2; f = 1 } END { exit !f }' "$F/sizes.txt" 2>/dev/null
        exit $? ;;
    esac ;;
  builder) [[ -e $F/builder_fail ]] && exit 1; exit 0 ;;
  rm) [[ -e $F/container_rm_fail ]] && exit 1; exit 0 ;;
  volume)
    [[ $2 == inspect && -e $F/state_absent ]] && exit 1
    [[ -e $F/volume_fail ]] && exit 1; exit 0 ;;
  version)
    # docker version --format {{.Server.Version}}: 27.3.1 unless a test sets docker_version.txt.
    [[ -e $F/version_fail ]] && exit 1
    if [[ -e $F/docker_version.txt ]]; then cat "$F/docker_version.txt"; else echo 27.3.1; fi
    exit 0 ;;
  buildx)
    case "$2" in
      du)
        if [[ "$*" == *--filter* ]]; then
          # Real buildx prints the header and the records only, never the Reclaimable/Total
          # summary, when a filter is set.
          [[ -e $F/buildx_du_filter_fail ]] && exit 1
          if [[ -e $F/buildx_du_filter.txt ]]; then cat "$F/buildx_du_filter.txt"; exit 0; fi
          grep -vE '^(Reclaimable|Total|Shared|Private):' "$F/buildx_du.txt" 2>/dev/null; exit 0
        fi
        cat "$F/buildx_du.txt" 2>/dev/null ;;
      ls)
        [[ -e $F/buildx_ls_fail ]] && exit 1
        suffix=system; [[ -n ${DOCKER_HOST:-} ]] && suffix=rootless
        f="$F/buildx_ls_$suffix.txt"; [[ -e $f ]] || f="$F/buildx_ls.txt"
        if [[ -e $f ]]; then
          if [[ -e $F/buildx_ls_stale_once && -s $F/buildx_removed.txt ]]; then
            cat "$f"; rm "$F/buildx_ls_stale_once"
          else
            awk 'FILENAME == ARGV[1] { removed[$1] = 1; next } !($1 in removed)' "$F/buildx_removed.txt" "$f"
          fi
        else printf 'default\tdocker\ndefault\tdefault\n'; fi ;;
      rm)
        [[ -e $F/buildx_rm_fail ]] && exit 1
        echo "$3" >> "$F/buildx_removed.txt"
        # Model buildx removing both its metadata and its containers across script runs.
        awk -v b="buildx_buildkit_$3" 'index($1, b) != 1 || substr($1, length(b) + 1) !~ /^[0-9]+$/' "$F/stale_builders.txt" > "$F/stale_builders.tmp"
        mv "$F/stale_builders.tmp" "$F/stale_builders.txt" ;;
      prune)
        [[ -e $F/buildx_prune_fail ]] && exit 1
        # A later prune of a removed builder would fail or recreate it on real Docker.
        grep -qxF -- "$4" "$F/buildx_removed.txt" && exit 1 ;;
    esac
    exit 0 ;;
esac
exit 0
''',
    "journalctl": ('#!/usr/bin/env bash\necho "journalctl|$*" >> "$FAKE_LOG"\n'
                   'if [[ "$*" == *--disk-usage* ]]; then\n'
                   '  [[ -e $FAKE_DIR/journal_usage_fail ]] && exit 1\n'
                   '  cat "$FAKE_DIR/journal_usage.txt" 2>/dev/null; exit 0\nfi\n'
                   '[[ -e $FAKE_DIR/journal_fail ]] && exit 1\nexit 0\n'),
    "flock": ('#!/usr/bin/env bash\necho "flock|$*" >> "$FAKE_LOG"\n'
              '[[ -e $FAKE_DIR/lock_busy ]] && exit 75\nexit 0\n'),
    "getent": ('#!/usr/bin/env bash\necho "getent|$*" >> "$FAKE_LOG"\n'
               '[[ $2 == ghrunner ]] || exit 2\n'
               'home=$(cat "$FAKE_DIR/getent_home" 2>/dev/null || echo "$FAKE_HOME")\n'
               'echo "ghrunner:x:1002:1002::$home:/bin/bash"\n'),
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
# User-specific fixtures model pgrep -u without changing the host-wide runner fixtures.
if [[ $1 == -u ]]; then
  [[ -e $F/pgrep.$2.rc ]] && exit "$(cat "$F/pgrep.$2.rc")"
  if [[ -e $F/pgrep.$2.txt ]]; then
    if [[ -s $F/pgrep.$2.txt ]]; then cat "$F/pgrep.$2.txt"; exit 0; fi
    exit 1
  fi
fi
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


def cid(n):
    return f"{n:064x}"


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
        (self.fake / "buildx_removed.txt").touch()
        for name, body in FAKES.items():
            path = self.bin / name
            path.write_text(body, encoding="utf-8", newline="\n")
            path.chmod(path.stat().st_mode | stat.S_IEXEC | stat.S_IXGRP | stat.S_IXOTH)
        self.hold = self.root / "deploy-hold"
        self.home_dir = self.root / "ghrunner-home"
        self.home_dir.mkdir()
        self.docker_root = self.root / "docker-root"
        (self.docker_root / "containers").mkdir(parents=True)
        self.images = []
        self.sizes = {}
        self.refs = {}
        self.containers = []
        self.log_rows = []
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

    def add_size(self, n, size):
        """Size in bytes that `docker image inspect --format {{.Size}}` reports for image n."""
        self.sizes[image_id(n)] = size

    def add_container(self, cid, n):
        self.containers.append((cid, image_id(n)))

    def make_log(self, n, size, driver="json-file", logpath=None):
        """A container whose json log sits at the exact docker path; inspect reports logpath."""
        folder = self.docker_root / "containers" / cid(n)
        folder.mkdir(parents=True, exist_ok=True)
        log = folder / f"{cid(n)}-json.log"
        log.write_bytes(b"x" * size)
        self.add_container(cid(n), 900 + n)
        self.log_rows.append(f"{cid(n)}\t{driver}\t{posix(logpath or log)}")
        return log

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
        (self.fake / "sizes.txt").write_text("".join(f"{i} {b}\n" for i, b in self.sizes.items()),
                                             encoding="utf-8", newline="\n")
        (self.fake / "refs.txt").write_text("".join(f"{r} {i}\n" for r, i in self.refs.items()),
                                            encoding="utf-8", newline="\n")
        (self.fake / "ps.txt").write_text("".join(f"{c}\n" for c, _ in self.containers),
                                          encoding="utf-8", newline="\n")
        (self.fake / "containers.txt").write_text("".join(f"{c} {i}\n" for c, i in self.containers),
                                                  encoding="utf-8", newline="\n")
        (self.fake / "logs.txt").write_text("".join(f"{row}\n" for row in self.log_rows),
                                            encoding="utf-8", newline="\n")
        if not (self.fake / "buildx_du.txt").exists():
            (self.fake / "buildx_du.txt").write_text(
                "ID RECLAIMABLE SIZE LAST ACCESSED\n"
                "aaaaaaaaaa true 1.2GB 4 days ago\nbbbbbbbbbb true 300MB 5 days ago\n"
                "Reclaimable: 1.5GB\nTotal: 1.5GB\n", encoding="utf-8", newline="\n")

    def run_script(self, *args, env=None, runners=True, default_rootless=False):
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
            DISK_HYGIENE_DOCKER_ROOT=posix(self.docker_root),
            # New rules are off unless a test turns them on: no tenant state, no control plane,
            # no disk alert (the default df fixture is below the 5G default).
            DISK_HYGIENE_TENANT_STATE_DIRS="",
            DISK_HYGIENE_CONTROL_PLANE_REPOS="",
            DISK_HYGIENE_ALERT_MIN_FREE="0",
            DISK_HYGIENE_ALERT_MAX_USE_PCT="0",
            FAKE_HOME=posix(self.home_dir),
            HOME=posix(self.root),
        )
        if default_rootless:
            environ.pop("DISK_HYGIENE_ROOTLESS_USERS")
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
            if call[0] == "docker" and re.match(r"(builder prune|buildx (prune|rm)|image prune|image rm|rm |volume (prune|rm))", call[2]):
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
        self.assertEqual(self.rootless_mutations(), [])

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
        self.assertIn("image prune -f --filter until=24h", args)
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

    def test_invalid_or_missing_scope_is_a_usage_error(self):
        for args in (("--scope", "other"), ("--scope",), ("--scope", "--apply")):
            with self.subTest(args=args):
                proc = self.run_script(*args)
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
                self.assertEqual(self.calls(), [])

    def test_cd_scope_runs_cd_images_dangling_system_cache_and_idle_rootless(self):
        runner, workspace = self.full_scenario()
        (runner / ".service").write_text(UNIT + "\n", encoding="utf-8")
        log = self.make_log(1, 256)
        self.add_image("other/app", "old", 100, 30)
        for mode in ("--apply", "--dry-run"):
            with self.subTest(mode=mode):
                if self.log.exists():
                    self.log.unlink()
                proc = self.run_script(mode, "--scope", "cd", env={
                    "DISK_HYGIENE_ROOTLESS_USERS": "ghrunner",
                    "DISK_HYGIENE_CONTAINER_LOG_MAX": "100",
                    "DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0",
                    "DISK_HYGIENE_IMAGE_KEEP": "1",
                })
                _, kv = self.ok(proc)
                self.assertEqual(kv["scope"], "cd")
                self.assertEqual(kv["images_removed" if mode == "--apply" else "images_would_remove"], "4")
                self.assertTrue(workspace.exists())
                self.assertEqual(log.stat().st_size, 256)
                self.assertEqual(self.systemctl_calls(), [])
                skipped = {"journalctl"}
                self.assertFalse([c for c in self.calls() if c[0] in skipped])
                args = self.docker_args("")
                self.assertFalse([a for a in args if a.startswith(("buildx ls", "buildx prune", "volume"))])
                self.assertFalse([a for a in args if "LogPath" in a or "other/app:old" in a])
                self.assertEqual(kv["rootless_daemons"], "1")
                self.assertTrue(all(c[1] == "-u ghrunner -x Runner.Worker"
                                    for c in self.worker_pgrep_calls()))
                if mode == "--apply":
                    self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(self.rootless_host()))
                    self.assertIn("image prune -f --filter until=24h", args)
                    self.assertIn("builder prune -f --filter until=72h", args)
                    self.assertIn("builder prune -f --max-used-space 1gb", args)
                    self.assertTrue([c for c in self.calls() if c[0] == "flock"])
                else:
                    self.assertEqual(kv["rootless_would_prune"], "1")
                    self.assertEqual(self.rootless_mutations(), [])
                    self.assertEqual(self.mutating(), [])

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

    def test_an_empty_hold_files_value_disables_the_hold_check_for_that_run(self):
        # The runbook's drained-CI window runs under a hold with DISK_HYGIENE_HOLD_FILES= (empty):
        # the empty value must beat the built-in default, so the held run is not skipped.
        self.hold.write_text(f"owner=measure\ntask=t1\nexpires={self.future()}\n", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_HOLD_FILES": ""})
        _, kv = self.ok(proc)
        self.assertNotIn("skipped, deploy hold present", proc.stdout)
        self.assertEqual(kv["held"], "0")
        self.assertTrue(self.calls())

    # ---- images -----------------------------------------------------------------------
    def test_superseded_images_respect_safety_keeps_and_opt_out(self):
        cases = (
            ("young", 0.3, True, None, True),
            ("non-cd-in-use", 0.3, True, "non-cd-in-use", True),
            ("newer", 0.05, True, None, False),
            ("rollback", 0.2, True, None, False),
            ("tenant", 0.3, True, "tenant", False),
            ("control-plane", 0.3, True, "control-plane", False),
            ("non-cd-tag", 0.3, True, "non-cd-tag", False),
            ("in-use", 0.3, True, "in-use", False),
            ("disabled", 0.3, True, "disabled", False),
            ("no-in-use", 0.3, False, None, False),
            ("equal-time", 0.1, True, None, False),
        )
        for mode in ("--apply", "--dry-run"):
            for (name, days, in_use, protection, removed), keep in (
                    (case, keep) for keep in (0, 9) for case in cases):
                with self.subTest(mode=mode, case=name, keep=keep):
                    self.images = []
                    self.containers = []
                    self.refs = {}
                    if self.log.exists():
                        self.log.unlink()
                    self.add_image(REPO_A, sha(1), 1, 0.1)
                    # Isolate the equal-time candidate: it can occupy the rollback slot,
                    # which would otherwise make the unrelated older image 2 removable.
                    if name not in ("rollback", "equal-time"):
                        self.add_image(REPO_A, sha(2), 2, 0.2)
                    self.add_image(REPO_A, sha(3), 3, days)
                    if name == "equal-time":
                        # Use the same timestamp even if fixture generation crossed a second.
                        self.images[-1] = self.images[-1].rsplit("\t", 1)[0] + "\t" + self.images[0].rsplit("\t", 1)[1]
                    if in_use:
                        self.add_container("current", 1)
                    env = {"DISK_HYGIENE_IMAGE_KEEP": str(keep), "DISK_HYGIENE_IMAGE_AGE_DAYS": "1"}
                    if protection == "tenant":
                        state = self.tenant_state()
                        self.add_tenant(state, "demo", current=self.tag_ref(REPO_A, sha(3), 3))
                        env.update(self.tenant_env(state))
                    elif protection == "control-plane":
                        # With no container in this repository, its newest ID is kept by CP.
                        self.add_image(self.CP, "current", 3, days)
                        env["DISK_HYGIENE_CONTROL_PLANE_REPOS"] = self.CP
                    elif protection == "non-cd-tag":
                        self.add_image(REPO_A, "dev", 3, days)
                    elif protection == "non-cd-in-use":
                        self.add_image(REPO_A, "dev", 1, 0.1)
                    elif protection == "in-use":
                        self.add_container("previous", 3)
                    elif protection == "disabled":
                        env["DISK_HYGIENE_SUPERSEDED"] = "0"
                    _, kv = self.ok(self.run_script(mode, env=env))
                    self.assertEqual(kv["images_superseded_removed"], str(int(removed)))
                    self.assertEqual(kv["images_removed" if mode == "--apply" else "images_would_remove"],
                                     str(int(removed)))
                    self.assertEqual(self.removed_tags(),
                                     [f"{REPO_A}:{sha(3)}"] if removed and mode == "--apply" else [])

    def test_invalid_superseded_flag_is_a_usage_error(self):
        for value in ("2", "-1", "true", "01"):
            with self.subTest(value=value):
                proc = self.run_script("--apply", env={"DISK_HYGIENE_SUPERSEDED": value})
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
                self.assertEqual(self.calls(), [])

    def test_images_used_by_any_container_are_never_removed(self):
        for n in range(1, 6):
            self.add_image(REPO_A, sha(n), n, 10 + n)
        self.add_container("c-running", 2)
        self.add_container("c-exited", 3)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "1"}))
        # 2 and 3 are in use; 4 is the rollback image of 3 (3 is already kept for 2).
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(5)}"])
        self.assertEqual((kv["images_kept_in_use"], kv["images_kept_newest"], kv["images_removed"],
                          kv["images_kept_rollback"]), ("2", "1", "1", "1"))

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
        _, kv = self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_IMAGE_KEEP": "0", "DISK_HYGIENE_IMAGE_AGE_DAYS": "2"}))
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
            if "volume" in args:
                # The only volume command: the rootless daemon's anonymous-volume prune.
                self.assertEqual((bool(call[1]), args), (True, self.ROOTLESS_VOLUME_PRUNE))
            self.assertNotIn("system", args)
            if args.startswith("image rm"):
                self.assertNotRegex(args, r"( -f| --force)")
            # The only all-images prune is the rootless runner daemon's aged image prune.
            if "prune" in args and not (call[1] and args == self.ROOTLESS_PRUNE_A):
                self.assertNotRegex(args, r"(^| )(-a|--all)( |$)")
        self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(self.rootless_host()))
        self.assertNotIn(self.ROOTLESS_PRUNE_A, self.docker_args(""))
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

    def test_the_env_example_documents_the_one_day_image_age(self):
        text = (DEPLOY / "host" / "disk-hygiene.env.example").read_text(encoding="utf-8")
        self.assertIn("# DISK_HYGIENE_IMAGE_AGE_DAYS=1\n", text)
        self.assertNotIn("DISK_HYGIENE_IMAGE_AGE_DAYS=2", text)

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
            "builder prune -f --filter until=2h", "builder prune -f --max-used-space 1gb",
            "image prune -a -f --filter until=2h", "volume prune -f", "version --format {{.Server.Version}}",
            r"buildx ls --format {{.Name}}\t{{.DriverEndpoint}}", self.STALE_LS]))
        self.assertTrue([c for c in self.calls() if c[0] == "runuser" and c[1].startswith("-u ghrunner -- ")])
        order = [c[2].split(" -f")[0] for c in rootless]
        self.assertEqual(order[:3], ["image prune -a", "builder prune", "builder prune"])
        self.assertEqual(order[3:5], ["version --format {{.Server.Version}}", "volume prune"])
        self.assertEqual(order[-2], self.STALE_LS)
        self.assertEqual(order[-1], self.BUILDX_LS)

    def test_rootless_dry_run_only_reads_the_rootless_daemon(self):
        self.full_scenario()
        _, kv = self.ok(self.run_script(env={"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}))
        self.assertEqual(kv["rootless_daemons"], "1")
        self.assertEqual(self.rootless_mutations(), [])

    # ---- rootless runner daemons: aged all-images prune, gated on Runner.Worker (s31) ---------
    ROOTLESS_PRUNE_A = "image prune -a -f --filter until=2h"
    ROOTLESS_VOLUME_PRUNE = "volume prune -f"
    ROOTLESS_ENV = {"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}

    def rootless_host(self):
        return f"unix://{posix(self.run_user)}/1002/docker.sock"

    def rootless_calls(self):
        return [c for c in self.calls() if c[0] == "runuser" or (c[0] == "docker" and c[1])]

    STALE_LS = "ps -a --filter name=^buildx_buildkit_ --format {{.Names}} {{.Image}}"

    def rootless_mutations(self):
        return [a for a in self.docker_args(self.rootless_host())
                if a.startswith(("rm ", "buildx rm ", "volume rm ")) or "prune" in a]

    def worker_pgrep_calls(self):
        return [c for c in self.calls() if c[0] == "pgrep" and "Runner.Worker" in c[1]]

    def test_cd_scope_prunes_the_default_rootless_user_and_its_buildx_cache(self):
        host = self.make_rootless_socket()
        (self.fake / "buildx_ls_rootless.txt").write_text(
            "ci-builder\tdocker-container\n", encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script("--apply", "--scope", "cd", default_rootless=True))
        self.assertEqual((kv["rootless_daemons"], kv["rootless_pruned"], kv["step_failures"]),
                         ("1", "1", "0"))
        self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
        self.assertIn("builder prune -f --filter until=2h", self.docker_args(host))
        self.assertIn("builder prune -f --max-used-space 1gb", self.docker_args(host))
        self.assertIn("buildx prune --builder ci-builder -f --filter until=72h", self.docker_args(host))
        self.assertIn("buildx prune --builder ci-builder -f --max-used-space 1gb", self.docker_args(host))
        self.assertEqual(self.volume_prune_api_versions(), ["1.42"])
        self.assertFalse([a for a in self.docker_args("") if a.startswith(("buildx ls", "buildx prune", "volume"))])
        self.assertEqual([c[1] for c in self.worker_pgrep_calls()],
                         ["-u ghrunner -x Runner.Worker"] * 2)

    def test_another_users_worker_does_not_block_the_rootless_daemon_in_either_scope(self):
        host = self.make_rootless_socket()
        (self.fake / "pgrep.txt").write_text("4242 Runner.Worker\n", encoding="utf-8")
        (self.fake / "pgrep.gha-runner.txt").write_text("4242\n", encoding="utf-8")
        (self.fake / "pgrep.ghrunner.txt").write_text("", encoding="utf-8")
        for scope in ("all", "cd"):
            with self.subTest(scope=scope):
                self.log.unlink(missing_ok=True)
                _, kv = self.ok(self.run_script("--apply", "--scope", scope, default_rootless=True))
                self.assertEqual((kv["rootless_pruned"], kv["rootless_skipped_busy"]), ("1", "0"))
                self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
                self.assertEqual([c[1] for c in self.worker_pgrep_calls()],
                                 ["-u ghrunner -x Runner.Worker"] * 2)

    def test_cd_scope_busy_user_gets_busy_safe_pruning_in_both_modes(self):
        host = self.make_rootless_socket()
        (self.fake / "pgrep.ghrunner.txt").write_text("4242\n", encoding="utf-8")
        for mode, key, busy_key in (
                ("--apply", "rootless_pruned", "rootless_busy_pruned"),
                ("--dry-run", "rootless_would_prune", "rootless_busy_would_prune")):
            with self.subTest(mode=mode):
                self.log.unlink(missing_ok=True)
                _, kv = self.ok(self.run_script(mode, "--scope", "cd", default_rootless=True))
                self.assertEqual((kv["rootless_daemons"], kv["rootless_skipped_busy"],
                                  kv[key], kv[busy_key]), ("1", "1", "1", "1"))
                self.assertNotIn(self.ROOTLESS_VOLUME_PRUNE, self.docker_args(host))
                if mode == "--apply":
                    self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
                    self.assertIn("builder prune -f --filter until=2h", self.docker_args(host))
                    self.assertIn("builder prune -f --max-used-space 1gb", self.docker_args(host))
                else:
                    self.assertEqual(self.rootless_mutations(), [])

    def test_cd_scope_user_pgrep_errors_skip_only_volume_pruning(self):
        host = self.make_rootless_socket()
        for rc in ("2", "3"):
            with self.subTest(rc=rc):
                self.log.unlink(missing_ok=True)
                (self.fake / "pgrep.ghrunner.rc").write_text(rc, encoding="utf-8")
                _, kv = self.ok(self.run_script("--apply", "--scope", "cd", default_rootless=True))
                self.assertEqual((kv["rootless_skipped_busy"], kv["rootless_pruned"]), ("1", "1"))
                self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
                self.assertIn("builder prune -f --filter until=2h", self.docker_args(host))
                self.assertNotIn(self.ROOTLESS_VOLUME_PRUNE, self.docker_args(host))

    def test_cd_scope_dry_run_counts_the_default_rootless_daemon_without_pruning(self):
        self.make_rootless_socket()
        _, kv = self.ok(self.run_script("--scope", "cd", default_rootless=True))
        self.assertEqual((kv["rootless_daemons"], kv["rootless_would_prune"], kv["rootless_skipped_busy"]),
                         ("1", "1", "0"))
        self.assertEqual(self.rootless_mutations(), [])
        self.assertEqual(self.mutating(), [])
        self.assertFalse([c for c in self.calls() if c[0] == "docker" and "prune" in c[2]])

    def test_an_idle_rootless_daemon_gets_the_aged_all_images_prune_and_the_capped_cache_prune(self):
        host = self.make_rootless_socket()
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        args = self.docker_args(host)
        self.assertEqual([a for a in args if "prune" in a], [
            self.ROOTLESS_PRUNE_A, "builder prune -f --filter until=2h",
            "builder prune -f --max-used-space 1gb", self.ROOTLESS_VOLUME_PRUNE])
        self.assertEqual((kv["rootless_daemons"], kv["rootless_pruned"], kv["rootless_skipped_busy"],
                          kv["step_failures"]), ("1", "1", "0", "0"))
        # Per-user busy observation, then a re-check before idle-only volume pruning.
        self.assertEqual(len(self.worker_pgrep_calls()), 2)
        # The system daemon never gets an all-images prune.
        self.assertFalse([a for a in self.docker_args("") if re.search(r"prune.*(^| )(-a|--all)( |$)", a)])

    def test_the_rootless_volume_prune_has_no_all_flag_and_never_reaches_the_system_daemon(self):
        host = self.make_rootless_socket()
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        volume_calls = [c for c in self.calls() if c[0] == "docker" and "volume" in c[2]]
        self.assertEqual([(c[1], c[2]) for c in volume_calls], [(host, self.ROOTLESS_VOLUME_PRUNE)])
        self.assertFalse([c for c in volume_calls if re.search(r"(^| )(-a|--all)( |$)", c[2])])
        self.assertEqual(self.docker_args(""), [a for a in self.docker_args("") if "volume" not in a])
        self.assertEqual(kv["rootless_volumes_pruned"], "1")

    def test_a_rootless_volume_prune_failure_is_a_failed_step(self):
        self.make_rootless_socket()
        (self.fake / "volume_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False)
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual(kv["step_failures"], "1")

    def volume_prune_api_versions(self):
        return [c[1] for c in self.calls() if c[0] == "dockerapi" and c[2] == self.ROOTLESS_VOLUME_PRUNE]

    def test_the_rootless_volume_prune_pins_api_1_42_whatever_the_run_env_sets(self):
        self.make_rootless_socket()
        for inherited in (None, "1.41", "1.40", "1.50"):
            with self.subTest(inherited=inherited):
                self.log.unlink(missing_ok=True)
                env = dict(self.ROOTLESS_ENV)
                if inherited:
                    env["DOCKER_API_VERSION"] = inherited
                _, kv = self.ok(self.run_script("--apply", env=env, runners=False))
                self.assertEqual(self.volume_prune_api_versions(), ["1.42"])
                self.assertEqual(kv["rootless_volumes_pruned"], "1")
                # The pin is for that one call: the other rootless calls keep the inherited value.
                others = {c[1] for c in self.calls() if c[0] == "dockerapi" and c[2] != self.ROOTLESS_VOLUME_PRUNE}
                self.assertEqual(others, {inherited or "unset"})

    def test_a_server_that_rejects_api_1_42_fails_the_step_and_prunes_nothing_else_wrong(self):
        host = self.make_rootless_socket()
        # An engine older than API 1.42 rejects the pinned request (the fake volume command fails).
        (self.fake / "volume_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False)
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual(kv["step_failures"], "1")
        self.assertEqual(self.volume_prune_api_versions(), ["1.42"])
        self.assertIn("builder prune -f --max-used-space 1gb", self.docker_args(host))

    def test_the_rootless_volume_prune_runs_only_on_docker_23_or_newer(self):
        host = self.make_rootless_socket()
        for version, runs in (("27.3.1\n", True), ("23.0.0\n", True), ("20.10.24\n", False),
                              ("22.9.9\n", False), ("", False), ("garbage\n", False)):
            with self.subTest(version=version):
                self.log.unlink(missing_ok=True)
                (self.fake / "docker_version.txt").write_text(version, encoding="utf-8", newline="\n")
                _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
                args = self.docker_args(host)
                self.assertIn("version --format {{.Server.Version}}", args)
                self.assertEqual([a for a in args if "volume" in a], [self.ROOTLESS_VOLUME_PRUNE] if runs else [])
                self.assertEqual((kv["rootless_volumes_pruned"], kv["rootless_volume_prune_skipped_old"],
                                  kv["step_failures"]), (("1", "0", "0") if runs else ("0", "1", "0")))
                # The rest of the prune still runs, and the version is read on the rootless daemon only.
                self.assertIn(self.ROOTLESS_PRUNE_A, args)
                self.assertIn("builder prune -f --max-used-space 1gb", args)
                self.assertFalse([a for a in self.docker_args("") if a.startswith("version")])

    def test_an_unreadable_docker_version_skips_the_rootless_volume_prune(self):
        host = self.make_rootless_socket()
        (self.fake / "version_fail").write_text("", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual([a for a in self.docker_args(host) if "volume" in a], [])
        self.assertEqual((kv["rootless_volumes_pruned"], kv["rootless_volume_prune_skipped_old"],
                          kv["step_failures"]), ("0", "1", "0"))

    def test_a_dry_run_runs_no_volume_prune_and_reports_the_would_key(self):
        self.make_rootless_socket()
        _, kv = self.ok(self.run_script(env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual([c for c in self.calls() if c[0] == "docker" and "volume" in c[2]], [])
        self.assertEqual(kv["rootless_volumes_would_prune"], "1")
        self.assertNotIn("rootless_volumes_pruned", kv)

    def test_the_rootless_image_prune_carries_the_all_flag_and_the_2h_age(self):
        host = self.make_rootless_socket()
        self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        image_prunes = [a for a in self.docker_args(host) if a.startswith("image prune")]
        self.assertEqual(len(image_prunes), 1)
        self.assertRegex(image_prunes[0], r" -a( |$)")
        self.assertIn("--filter until=2h", image_prunes[0])

    def test_busy_user_in_all_scope_still_gets_image_and_cache_pruning(self):
        host = self.make_rootless_socket()
        (self.fake / "pgrep.ghrunner.txt").write_text("4242\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual((kv["rootless_pruned"], kv["rootless_busy_pruned"],
                          kv["rootless_skipped_busy"]), ("1", "1", "1"))
        self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
        self.assertIn("builder prune -f --filter until=2h", self.docker_args(host))
        self.assertNotIn(self.ROOTLESS_VOLUME_PRUNE, self.docker_args(host))

    def test_pgrep_failures_keep_volume_pruning_fail_closed(self):
        host = self.make_rootless_socket()
        for rc in ("2", "3"):
            with self.subTest(rc=rc):
                self.log.unlink(missing_ok=True)
                (self.fake / "pgrep.rc").write_text(rc, encoding="utf-8")
                _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
                self.assertEqual((kv["rootless_skipped_busy"], kv["rootless_pruned"]), ("1", "1"))
                self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
                self.assertNotIn(self.ROOTLESS_VOLUME_PRUNE, self.docker_args(host))

    def test_missing_pgrep_skips_only_idle_volume_pruning(self):
        host = self.make_rootless_socket()
        _, kv = self.ok(self.run_script("--apply", runners=False, env={
            **self.ROOTLESS_ENV, "DISK_HYGIENE_PGREP": posix(self.root / "no-such-pgrep")}))
        self.assertEqual((kv["rootless_skipped_busy"], kv["rootless_pruned"]), ("1", "1"))
        self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
        self.assertNotIn(self.ROOTLESS_VOLUME_PRUNE, self.docker_args(host))

    def test_worker_starting_during_prune_prevents_volume_pruning(self):
        host = self.make_rootless_socket()
        (self.fake / "pgrep.busy_from").write_text("2", encoding="utf-8")
        (self.fake / "pgrep.busy.txt").write_text("4242 Runner.Worker\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual((kv["rootless_skipped_busy"], kv["rootless_pruned"]), ("1", "1"))
        self.assertIn(self.ROOTLESS_PRUNE_A, self.docker_args(host))
        self.assertNotIn(self.ROOTLESS_VOLUME_PRUNE, self.docker_args(host))
        self.assertEqual(len(self.worker_pgrep_calls()), 2)

    def test_a_rootless_image_age_of_zero_keeps_the_dangling_only_prune(self):
        host = self.make_rootless_socket()
        _, kv = self.ok(self.run_script("--apply", runners=False, env={
            **self.ROOTLESS_ENV, "DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS": "0",
            "DISK_HYGIENE_IMAGE_AGE_DAYS": "2"}))
        args = self.docker_args(host)
        self.assertIn("image prune -f --filter until=48h", args)
        # The read-only `ps -a` listing of buildx builder containers is the only other -a.
        self.assertFalse([a for a in args
                          if re.search(r"(^| )(-a|--all)( |$)", a) and not a.startswith("ps -a ")])
        self.assertIn("builder prune -f --max-used-space 1gb", args)
        self.assertEqual(kv["rootless_pruned"], "1")

    def test_the_rootless_image_age_is_configurable(self):
        host = self.make_rootless_socket()
        self.ok(self.run_script("--apply", runners=False, env={
            **self.ROOTLESS_ENV, "DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS": "048",
            "DISK_HYGIENE_BUILD_CACHE_MAX": "3gb"}))
        args = self.docker_args(host)
        self.assertIn("image prune -a -f --filter until=48h", args)
        self.assertIn("builder prune -f --max-used-space 3gb", args)

    def test_invalid_rootless_image_ages_are_usage_errors(self):
        self.make_rootless_socket()
        for value in ("x", "-1", "1.5", "24h", "1;2"):
            with self.subTest(value=value):
                proc = self.run_script("--apply", env={**self.ROOTLESS_ENV,
                                                       "DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS": value})
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    def test_a_rootless_dry_run_prunes_nothing_and_counts_the_idle_daemon(self):
        self.make_rootless_socket()
        _, kv = self.ok(self.run_script(env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual(self.rootless_mutations(), [])
        self.assertEqual(self.mutating(), [])
        self.assertEqual((kv["rootless_daemons"], kv["rootless_would_prune"], kv["rootless_skipped_busy"]),
                         ("1", "1", "0"))
        self.assertNotIn("rootless_pruned", kv)

    def test_the_rootless_step_runs_only_the_anonymous_volume_prune_and_never_a_system_prune(self):
        host = self.make_rootless_socket()
        (self.fake / "buildx_ls_rootless.txt").write_text("b\tdocker-container\n", encoding="utf-8", newline="\n")
        self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        rootless = self.docker_args(host)
        self.assertTrue(rootless)
        for args in rootless:
            if "volume" in args:
                self.assertEqual(args, self.ROOTLESS_VOLUME_PRUNE)
            self.assertNotIn("system", args)
            self.assertNotRegex(args, r"^(container|network) ")
        self.assertEqual([a for a in rootless if "-a" in a.split() and not a.startswith("ps -a ")],
                         [self.ROOTLESS_PRUNE_A])
        self.assertEqual([a for a in rootless if "volume" in a], [self.ROOTLESS_VOLUME_PRUNE])

    def test_without_a_rootless_socket_pgrep_is_not_asked_for_the_rootless_step(self):
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual(self.worker_pgrep_calls(), [])
        self.assertEqual((kv["rootless_daemons"], kv["rootless_skipped_busy"], kv["rootless_pruned"]),
                         ("0", "0", "0"))

    # ---- keep-last-N with running and rollback protection (s13) --------------------------
    def test_the_rollback_image_of_an_in_use_id_is_kept_beyond_keep_and_age(self):
        for n in range(1, 7):
            self.add_image(REPO_A, sha(n), n, 10 + n)
        self.add_container("c1", 3)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "1"}))
        # 1 newest, 3 in use, 4 its rollback (next older); 2, 5 and 6 go.
        self.assertEqual(sorted(self.removed_tags()),
                         sorted([f"{REPO_A}:{sha(2)}", f"{REPO_A}:{sha(5)}", f"{REPO_A}:{sha(6)}"]))
        self.assertEqual((kv["images_kept_newest"], kv["images_kept_in_use"], kv["images_kept_rollback"],
                          kv["images_removed"]), ("1", "1", "1", "3"))

    def test_an_in_use_newest_but_old_id_keeps_its_predecessor(self):
        for n in range(1, 5):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        self.add_container("c1", 1)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(sorted(self.removed_tags()),
                         sorted([f"{REPO_A}:{sha(3)}", f"{REPO_A}:{sha(4)}"]))
        self.assertEqual((kv["images_kept_in_use"], kv["images_kept_rollback"]), ("1", "1"))

    def test_the_rollback_image_keeps_all_of_its_tags(self):
        self.add_image(REPO_A, sha(1), 1, 20)
        self.add_image(REPO_A, sha(2), 2, 21)
        self.add_image(REPO_A, "cuvara-" + sha(2), 2, 21)
        self.add_image(REPO_A, sha(3), 3, 22)
        self.add_container("c1", 1)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(3)}"])

    def test_a_rollback_is_never_taken_across_repositories(self):
        self.add_image(REPO_A, sha(1), 1, 30)
        self.add_image(REPO_B, sha(101), 101, 40)
        self.add_container("c1", 1)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [f"{REPO_B}:{sha(101)}"])
        self.assertEqual((kv["images_kept_in_use"], kv["images_kept_rollback"]), ("1", "0"))

    def test_the_oldest_in_use_id_has_no_rollback(self):
        self.add_image(REPO_A, sha(1), 1, 20)
        self.add_image(REPO_A, sha(2), 2, 30)
        self.add_container("c1", 2)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(1)}"])
        self.assertEqual(kv["images_kept_rollback"], "0")

    def test_a_superseded_rollback_is_counted_as_rollback_even_within_keep(self):
        for n in range(1, 4):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        self.add_container("c1", 1)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "2"}))
        # 2 is superseded despite being in the newest 2: counted once, as rollback.
        self.assertEqual((kv["images_kept_newest"], kv["images_kept_in_use"], kv["images_kept_rollback"]),
                         ("1", "0", "1"))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(3)}"])

    def test_in_use_stays_absolute_when_it_is_also_a_rollback_candidate(self):
        for n in range(1, 4):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        self.add_container("c1", 1)
        self.add_container("c2", 2)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual((kv["images_kept_in_use"], kv["images_kept_rollback"]), ("2", "1"))

    def test_dry_run_counts_the_rollback_image_and_removes_nothing(self):
        for n in range(1, 4):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        self.add_container("c1", 1)
        _, kv = self.ok(self.run_script(env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual((kv["images_would_remove"], kv["images_kept_rollback"]), ("1", "1"))
        self.assertEqual(self.mutating(), [])

    def test_the_new_defaults_are_pinned(self):
        text = SCRIPT.read_text(encoding="utf-8")
        for default in ("DISK_HYGIENE_IMAGE_AGE_DAYS:-1}", "DISK_HYGIENE_IMAGE_KEEP:-3}",
                        "DISK_HYGIENE_CONTAINER_LOG_MAX:-200M}", "DISK_HYGIENE_DIAG_AGE_DAYS:-2}",
                        "DISK_HYGIENE_WORKSPACE_AGE_DAYS:-7}", "DISK_HYGIENE_DOCKER_ROOT:-/var/lib/docker}"):
            self.assertIn(default, text)
        # The image age default is also behavioural: a 1.5 day old unused image goes by default.
        self.add_image(REPO_A, sha(1), 1, 0.5)
        self.add_image(REPO_A, sha(2), 2, 1.5)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(2)}"])
        self.assertIn("image prune -f --filter until=24h", self.docker_args())

    def test_the_new_env_keys_are_documented_in_the_examples(self):
        text = (DEPLOY / "host" / "disk-hygiene.env.example").read_text(encoding="utf-8")
        for line in ("# DISK_HYGIENE_CONTAINER_LOG_MAX=200M\n", "# DISK_HYGIENE_DIAG_AGE_DAYS=2\n",
                     "# DISK_HYGIENE_DOCKER_ROOT=/var/lib/docker\n", "# DISK_HYGIENE_IMAGE_KEEP=3\n"):
            self.assertIn(line, text)
        template = (DEPLOY / "aws" / "bootstrap" / "templates" / "disk-hygiene.env.example").read_text(
            encoding="utf-8")
        self.assertIn("# DISK_HYGIENE_CONTAINER_LOG_MAX=200M\n", template)

    def test_invalid_values_for_the_new_keys_are_usage_errors(self):
        for name, value in (("DISK_HYGIENE_CONTAINER_LOG_MAX", "-1"), ("DISK_HYGIENE_CONTAINER_LOG_MAX", "1.5G"),
                            ("DISK_HYGIENE_CONTAINER_LOG_MAX", "200MB"), ("DISK_HYGIENE_CONTAINER_LOG_MAX", "M"),
                            ("DISK_HYGIENE_CONTAINER_LOG_MAX", "1;2"), ("DISK_HYGIENE_DIAG_AGE_DAYS", "x"),
                            ("DISK_HYGIENE_DIAG_AGE_DAYS", "-1"), ("DISK_HYGIENE_DIAG_AGE_DAYS", "1.5"),
                            ("DISK_HYGIENE_DOCKER_ROOT", "relative/path"), ("DISK_HYGIENE_DOCKER_ROOT", "/a b"),
                            ("DISK_HYGIENE_DOCKER_ROOT", "/x;y")):
            with self.subTest(name=name, value=value):
                proc = self.run_script("--apply", env={name: value})
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    # ---- summary line (s13) ----------------------------------------------------------------
    OLD_KEYS = ["mode", "held", "use_before", "use_after", "avail_before", "avail_after",
                "build_cache_records", "images_removed", "images_rm_failed", "images_kept_in_use",
                "images_kept_newest", "images_kept_young", "images_kept_other_tags", "images_step_skipped",
                "rootless_daemons", "runners_idle", "runners_busy", "runner_entries_removed",
                "runner_entries_skipped", "runners_fenced", "runner_restart_failed", "hold_expired",
                "step_failures", "journal_max"]
    NEW_KEYS = ["images_kept_rollback", "buildx_builders", "container_logs_over_cap",
                "container_logs_truncated", "unused_images_removed", "unused_images_kept_in_use",
                "unused_images_kept_newest", "unused_images_kept_young", "unused_images_kept_excluded",
                "unused_images_rm_failed", "est_free_total", "est_images", "est_build_cache",
                "est_journal", "est_container_logs", "est_runner",
                "images_kept_tenant", "images_kept_control_plane", "tenant_refs_unresolved",
                "tenant_state_dirs_read", "tenant_state_failed", "images_kept_by_rule",
                "dangling_mode", "dangling_removed", "dangling_kept", "dangling_rm_failed",
                "disk_alert", "disk_alert_reason",
                "unused_images_kept_rollback", "rootless_skipped_busy", "rootless_pruned",
                "rootless_volumes_pruned", "rootless_volume_prune_skipped_old",
                "rootless_busy_pruned", "buildx_stale_removed",
                "scope", "images_superseded_removed"]

    def test_the_summary_keeps_every_old_key_in_order_and_appends_the_new_ones(self):
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(list(kv), self.OLD_KEYS + self.NEW_KEYS)

    def test_the_dry_run_summary_renames_only_the_would_keys(self):
        _, kv = self.ok(self.run_script())
        renamed = {"images_removed": "images_would_remove",
                   "runner_entries_removed": "runner_entries_would_remove",
                   "container_logs_truncated": "container_logs_would_truncate",
                   "unused_images_removed": "unused_images_would_remove",
                   "dangling_removed": "dangling_would_remove",
                   "rootless_pruned": "rootless_would_prune",
                   "rootless_volumes_pruned": "rootless_volumes_would_prune",
                   "rootless_busy_pruned": "rootless_busy_would_prune",
                   "buildx_stale_removed": "buildx_stale_would_remove"}
        self.assertEqual(list(kv), [renamed.get(k, k) for k in self.OLD_KEYS + self.NEW_KEYS])

    def test_a_held_run_prints_the_same_key_order(self):
        self.hold.write_text(f"expires={self.future()}\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(list(kv), self.OLD_KEYS + self.NEW_KEYS)

    # ---- buildx docker-container builders (s13) ------------------------------------------------
    LISTING = ("default\tdocker\ndefault\tdefault\nbuilder-abc\tdocker-container\n"
               "builder-abc0\tunix:///run/user/1002/docker.sock\nk8s\tkubernetes\nremote\tremote\n")
    BUILDX_LS = r"buildx ls --format {{.Name}}\t{{.DriverEndpoint}}"

    def buildx_args(self, host=None):
        # "buildx du" is the existing build-cache record count, not part of the builder step.
        return [a for a in self.docker_args(host)
                if a.startswith("buildx ") and not a.startswith("buildx du")]

    def test_buildx_prune_runs_only_for_docker_container_builders_in_apply(self):
        (self.fake / "buildx_ls.txt").write_text(self.LISTING, encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_BUILD_CACHE_AGE": "48h",
                                                        "DISK_HYGIENE_BUILD_CACHE_MAX": "2gb"}))
        self.assertEqual(self.buildx_args(""), [
            self.BUILDX_LS,
            "buildx prune --builder builder-abc -f --filter until=48h",
            "buildx prune --builder builder-abc -f --max-used-space 2gb"])
        self.assertEqual((kv["buildx_builders"], kv["step_failures"]), ("1", "0"))

    def test_buildx_is_only_listed_never_pruned_in_a_dry_run(self):
        (self.fake / "buildx_ls.txt").write_text(self.LISTING, encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script())
        self.assertEqual(self.buildx_args(), [self.BUILDX_LS])
        self.assertEqual(self.mutating(), [])
        self.assertEqual(kv["buildx_builders"], "1")

    def test_a_builder_is_pruned_once_and_never_removed(self):
        (self.fake / "buildx_ls.txt").write_text(
            "b1\tdocker-container\nb1\tdocker-container\nb2\tdocker-container\n", encoding="utf-8", newline="\n")
        self.ok(self.run_script("--apply"))
        pruned = [a for a in self.buildx_args() if a.startswith("buildx prune")]
        self.assertEqual(len(pruned), 4)
        for call in (c for c in self.calls() if c[0] == "docker"):
            self.assertNotRegex(call[2], r"buildx (rm|remove|stop|create|use)")
            self.assertNotIn("volume", call[2])

    def test_builder_names_that_are_not_plain_are_skipped(self):
        names = ["bad name", "semi;colon", "-flag", "$(touch x)", "ok-1.b_2"]
        (self.fake / "buildx_ls.txt").write_text(
            "".join(f"{n}\tdocker-container\n" for n in names), encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script("--apply"))
        pruned = [a for a in self.buildx_args() if a.startswith("buildx prune")]
        self.assertEqual(pruned, ["buildx prune --builder ok-1.b_2 -f --filter until=72h",
                                  "buildx prune --builder ok-1.b_2 -f --max-used-space 1gb"])
        self.assertEqual(kv["step_failures"], "0")
        self.assertFalse((self.root / "x").exists())

    def test_an_unusable_buildx_listing_skips_the_step_and_fails_it_in_apply(self):
        for label, content in (("no tab", "default docker\n"), ("empty", ""), ("three fields", "a\tb\tc\n")):
            with self.subTest(label=label):
                self.log.unlink(missing_ok=True)
                (self.fake / "buildx_ls.txt").write_text(content, encoding="utf-8", newline="\n")
                proc = self.run_script("--apply")
                self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
                _, kv = self.summary(proc)
                self.assertEqual((kv["step_failures"], kv["buildx_builders"]), ("1", "0"))
                self.assertEqual([a for a in self.buildx_args() if a.startswith("buildx prune")], [])
                self.assertTrue([c for c in self.calls() if c[0] == "journalctl"], "later steps still run")
                _, kv = self.ok(self.run_script())
                self.assertEqual(kv["step_failures"], "0")

    def test_a_failing_buildx_listing_command_fails_the_step_in_apply(self):
        (self.fake / "buildx_ls_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(self.summary(proc)[1]["step_failures"], "1")

    def test_a_failing_buildx_prune_is_counted_per_command_and_the_rest_runs(self):
        (self.fake / "buildx_ls.txt").write_text("b1\tdocker-container\n", encoding="utf-8", newline="\n")
        (self.fake / "buildx_prune_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply")
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(self.summary(proc)[1]["step_failures"], "2")
        self.assertEqual(len([a for a in self.buildx_args() if a.startswith("buildx prune")]), 2)

    def make_rootless_socket(self):
        sock = self.run_user / "1002" / "docker.sock"
        sock.parent.mkdir()
        sock.write_text("", encoding="utf-8")
        return f"unix://{posix(self.run_user)}/1002/docker.sock"

    def test_rootless_buildx_prune_runs_with_the_users_home(self):
        host = self.make_rootless_socket()
        (self.fake / "buildx_ls_rootless.txt").write_text(
            "default\tdocker\nbuilder-r\tdocker-container\nbuilder-r0\tunix:///x\n", encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}))
        self.assertEqual(self.buildx_args(host), [
            self.BUILDX_LS, "buildx prune --builder builder-r -f --filter until=72h",
            "buildx prune --builder builder-r -f --max-used-space 1gb"])
        self.assertEqual(kv["buildx_builders"], "1")
        # The fake logs a dockerhome line right after each docker line: HOME of that call.
        calls = self.calls()
        homes = {calls[i + 1][1] for i, c in enumerate(calls)
                 if c[0] == "docker" and c[1] == host and c[2].startswith("buildx ")}
        self.assertEqual(len(homes), 1)
        home = homes.pop()
        self.assertTrue(home.endswith("ghrunner-home"), home)
        self.assertNotEqual(home, posix(self.root))
        # The system daemon only lists; its calls carry no rootless prune.
        self.assertEqual(self.buildx_args(""), [self.BUILDX_LS])

    def test_rootless_buildx_is_skipped_without_a_usable_home(self):
        host = self.make_rootless_socket()
        (self.fake / "buildx_ls_rootless.txt").write_text("b\tdocker-container\n", encoding="utf-8", newline="\n")
        for label, home in (("missing dir", posix(self.root / "no-such-home")), ("relative", "relative/home")):
            with self.subTest(label=label):
                self.log.unlink(missing_ok=True)
                (self.fake / "getent_home").write_text(home, encoding="utf-8", newline="\n")
                _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}))
                self.assertEqual(self.buildx_args(host), [])
                # The other rootless prunes still run, and nothing failed.
                self.assertIn("builder prune -f --max-used-space 1gb", self.docker_args(host))
                self.assertEqual((kv["step_failures"], kv["buildx_builders"]), ("0", "0"))

    def test_rootless_buildx_is_not_touched_in_a_dry_run(self):
        self.make_rootless_socket()
        (self.fake / "buildx_ls_rootless.txt").write_text("b\tdocker-container\n", encoding="utf-8", newline="\n")
        self.ok(self.run_script(env={"DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}))
        self.assertEqual(self.rootless_mutations(), [])
        self.assertEqual(self.buildx_args(self.rootless_host()), [])

    # ---- stale rootless buildx containers (s37) ------------------------------------------
    def stale_builder(self, name="buildx_buildkit_old0", image="moby/buildkit:buildx-stable-1", days=4,
                      running=False):
        with (self.fake / "stale_builders.txt").open("a", encoding="utf-8") as f:
            f.write(f"{name} {image}\n")
        when = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=days)
        with (self.fake / "stale_created.txt").open("a", encoding="utf-8") as f:
            f.write(f"{name} {when.isoformat()}\n")
        with (self.fake / "stale_running.txt").open("a", encoding="utf-8") as f:
            f.write(f"{name} {str(running).lower()}\n")
        return name

    def test_stale_rootless_builder_removed_with_exact_state_volume_while_busy(self):
        host = self.make_rootless_socket()
        name = self.stale_builder()
        (self.fake / "pgrep.ghrunner.txt").write_text("4242\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        args = self.docker_args(host)
        self.assertIn(f"rm -f {name}", args)
        self.assertIn(f"volume inspect {name}_state", args)
        self.assertIn(f"volume rm {name}_state", args)
        self.assertLess(args.index(f"rm -f {name}"), args.index(f"volume rm {name}_state"))
        self.assertNotIn(self.ROOTLESS_VOLUME_PRUNE, args)
        self.assertEqual(kv["buildx_stale_removed"], "1")
        self.assertFalse([a for a in self.docker_args("") if a.startswith(("rm ", "volume "))])
        self.assertNotIn(self.STALE_LS, self.docker_args(""))

    def test_young_rootless_builder_is_kept_while_busy(self):
        self.make_rootless_socket()
        self.stale_builder(days=1)
        (self.fake / "pgrep.ghrunner.txt").write_text("4242\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual(kv["buildx_stale_removed"], "0")
        self.assertFalse([a for a in self.rootless_mutations() if a.startswith(("rm ", "volume rm "))])

    def test_known_stale_builder_is_removed_through_buildx_and_stays_gone_next_run(self):
        host = self.make_rootless_socket()
        self.stale_builder(name="buildx_buildkit_old12")
        (self.fake / "buildx_ls_rootless.txt").write_text(
            "default\tdocker\nold\tdocker-container\nold12\tunix:///x\n",
            encoding="utf-8", newline="\n")
        (self.fake / "pgrep.ghrunner.txt").write_text("4242\n", encoding="utf-8")
        # Simulate a stale ls snapshot in run 1 to exercise the same-run skip list too.
        (self.fake / "buildx_ls_stale_once").touch()
        for run in (1, 2):
            with self.subTest(run=run):
                self.log.unlink(missing_ok=True)
                _, kv = self.ok(self.run_script("--apply", "--scope", "cd", env=self.ROOTLESS_ENV))
                args = self.docker_args(host)
                self.assertEqual(kv["step_failures"], "0")
                self.assertEqual(kv["buildx_stale_removed"], "1" if run == 1 else "0")
                self.assertEqual(args.count("buildx rm old"), 1 if run == 1 else 0)
                self.assertFalse([a for a in args if a.startswith("buildx prune --builder old ")])
                self.assertFalse([a for a in args if a.startswith(("rm -f ", "volume rm "))])
                homes = [c[1] for c in self.calls() if c[0] == "dockerhome" and c[2] == "buildx rm old"]
                self.assertEqual(homes, [posix(self.home_dir)] if run == 1 else [])

    def test_running_stale_builder_requires_idle_user_even_with_buildx_metadata(self):
        host = self.make_rootless_socket()
        self.stale_builder(running=True)
        (self.fake / "buildx_ls_rootless.txt").write_text(
            "default\tdocker\nold\tdocker-container\n", encoding="utf-8", newline="\n")
        for rc in ("0", "2", "1"):
            with self.subTest(pgrep_rc=rc):
                self.log.unlink(missing_ok=True)
                (self.fake / "pgrep.ghrunner.rc").write_text(rc, encoding="utf-8")
                _, kv = self.ok(self.run_script("--apply", "--scope", "cd", env=self.ROOTLESS_ENV))
                removed = rc == "1"
                self.assertEqual(kv["buildx_stale_removed"], "1" if removed else "0")
                self.assertEqual("buildx rm old" in self.docker_args(host), removed)
                self.assertFalse([a for a in self.docker_args(host) if a.startswith("rm -f ")])
                if removed:
                    calls = self.calls()
                    index = calls.index(["docker", host, "buildx rm old"])
                    self.assertEqual(calls[index - 2], ["pgrep", "-u ghrunner -x Runner.Worker"])

    def test_running_stale_orphan_is_kept_if_user_becomes_busy_before_removal(self):
        host = self.make_rootless_socket()
        self.stale_builder(running=True)
        (self.fake / "pgrep.busy_from").write_text("3", encoding="utf-8")
        (self.fake / "pgrep.busy.txt").write_text("4242\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", "--scope", "cd", env=self.ROOTLESS_ENV))
        self.assertEqual(kv["buildx_stale_removed"], "0")
        self.assertFalse([a for a in self.docker_args(host) if a.startswith("rm -f ")])

    def test_unreadable_running_state_keeps_stale_builder(self):
        host = self.make_rootless_socket()
        self.stale_builder()
        (self.fake / "stale_running_fail").touch()
        proc = self.run_script("--apply", "--scope", "cd", env=self.ROOTLESS_ENV)
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(self.summary(proc)[1]["buildx_stale_removed"], "0")
        self.assertFalse([a for a in self.docker_args(host) if a.startswith(("buildx rm ", "rm -f "))])

    def test_stale_builder_with_unreadable_metadata_is_not_treated_as_orphan(self):
        host = self.make_rootless_socket()
        self.stale_builder()
        (self.fake / "buildx_ls_fail").touch()
        proc = self.run_script("--apply", "--scope", "cd", env=self.ROOTLESS_ENV)
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(self.summary(proc)[1]["buildx_stale_removed"], "0")
        self.assertFalse([a for a in self.docker_args(host) if a.startswith(("buildx rm ", "rm -f "))])

    def test_failed_buildx_removal_never_falls_back_to_container_removal(self):
        host = self.make_rootless_socket()
        self.stale_builder()
        (self.fake / "buildx_ls_rootless.txt").write_text(
            "old\tdocker-container\n", encoding="utf-8", newline="\n")
        (self.fake / "buildx_rm_fail").touch()
        proc = self.run_script("--apply", "--scope", "cd", env=self.ROOTLESS_ENV)
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(self.summary(proc)[1]["buildx_stale_removed"], "0")
        self.assertIn("buildx rm old", self.docker_args(host))
        self.assertFalse([a for a in self.docker_args(host) if a.startswith(("rm -f ", "volume rm "))])

    def test_ambiguous_builder_names_keep_the_stale_container(self):
        host = self.make_rootless_socket()
        self.stale_builder(name="buildx_buildkit_old10")
        (self.fake / "buildx_ls_rootless.txt").write_text(
            "old\tdocker-container\nold1\tdocker-container\n", encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script("--apply", "--scope", "cd", env=self.ROOTLESS_ENV))
        self.assertEqual(kv["buildx_stale_removed"], "0")
        self.assertFalse([a for a in self.docker_args(host) if a.startswith(("buildx rm ", "rm -f "))])

    def test_known_stale_builder_dry_run_keeps_metadata_and_containers(self):
        self.make_rootless_socket()
        self.stale_builder()
        (self.fake / "buildx_ls_rootless.txt").write_text(
            "old\tdocker-container\n", encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script("--scope", "cd", env=self.ROOTLESS_ENV))
        self.assertEqual(kv["buildx_stale_would_remove"], "1")
        self.assertEqual(self.mutating(), [])
        self.assertEqual((self.fake / "buildx_removed.txt").read_text(), "")

    def test_buildx_named_containers_with_other_images_or_wrong_prefix_are_kept(self):
        host = self.make_rootless_socket()
        for n, image in enumerate(("alpine:3", "evil/moby/buildkit:latest", "moby/buildkit-evil:latest")):
            self.stale_builder(name=f"buildx_buildkit_other{n}", image=image)
        self.stale_builder(name="other_buildx_buildkit_old0")
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual(kv["buildx_stale_removed"], "0")
        self.assertFalse([a for a in self.docker_args(host) if a.startswith("inspect --format {{.Created}}")])

    def test_stale_rootless_builder_dry_run_counts_without_removing(self):
        host = self.make_rootless_socket()
        name = self.stale_builder()
        _, kv = self.ok(self.run_script(env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual(kv["buildx_stale_would_remove"], "1")
        self.assertNotIn("buildx_stale_removed", kv)
        self.assertIn(f"inspect --format {{{{.Created}}}} {name}", self.docker_args(host))
        self.assertEqual(self.rootless_mutations(), [])
        self.assertEqual(self.mutating(), [])

    def test_stale_builder_age_zero_disables_discovery(self):
        host = self.make_rootless_socket()
        self.stale_builder()
        _, kv = self.ok(self.run_script("--apply", runners=False, env={
            **self.ROOTLESS_ENV, "DISK_HYGIENE_BUILDX_STALE_DAYS": "0"}))
        self.assertEqual(kv["buildx_stale_removed"], "0")
        self.assertNotIn(self.STALE_LS, self.docker_args(host))

    def test_stale_builder_age_is_configurable_and_accepts_decimal_leading_zero(self):
        self.make_rootless_socket()
        self.stale_builder(days=4)
        _, kv = self.ok(self.run_script("--apply", runners=False, env={
            **self.ROOTLESS_ENV, "DISK_HYGIENE_BUILDX_STALE_DAYS": "05"}))
        self.assertEqual(kv["buildx_stale_removed"], "0")

    def test_failed_stale_container_removal_keeps_its_state_volume(self):
        host = self.make_rootless_socket()
        self.stale_builder()
        (self.fake / "container_rm_fail").touch()
        proc = self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False)
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual((kv["buildx_stale_removed"], kv["step_failures"]), ("0", "1"))
        self.assertFalse([a for a in self.docker_args(host) if a.startswith(("volume inspect", "volume rm"))])

    def test_absent_stale_builder_state_volume_is_not_removed(self):
        host = self.make_rootless_socket()
        self.stale_builder()
        (self.fake / "state_absent").touch()
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual(kv["buildx_stale_removed"], "1")
        self.assertFalse([a for a in self.docker_args(host) if a.startswith("volume rm")])

    def test_unreadable_stale_creation_time_keeps_the_builder(self):
        self.make_rootless_socket()
        self.stale_builder()
        (self.fake / "stale_created.txt").write_text("buildx_buildkit_old0 invalid-time\n", encoding="utf-8")
        _, kv = self.ok(self.run_script("--apply", env=self.ROOTLESS_ENV, runners=False))
        self.assertEqual(kv["buildx_stale_removed"], "0")

    def test_rootless_cache_age_is_configurable_while_busy(self):
        host = self.make_rootless_socket()
        (self.fake / "pgrep.ghrunner.txt").write_text("4242\n", encoding="utf-8")
        self.ok(self.run_script("--apply", runners=False, env={
            **self.ROOTLESS_ENV, "DISK_HYGIENE_ROOTLESS_BUILD_CACHE_AGE_HOURS": "08"}))
        self.assertIn("builder prune -f --filter until=8h", self.docker_args(host))

    def test_invalid_rootless_cache_and_stale_builder_ages_are_usage_errors(self):
        for key in ("DISK_HYGIENE_ROOTLESS_BUILD_CACHE_AGE_HOURS", "DISK_HYGIENE_BUILDX_STALE_DAYS"):
            for value in ("x", "-1", "1.5", "2h", "1;2"):
                with self.subTest(key=key, value=value):
                    proc = self.run_script("--apply", env={key: value})
                    self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    def test_rootless_cache_age_zero_is_rejected_before_any_command(self):
        for value in ("0", "00", "000"):
            with self.subTest(value=value):
                proc = self.run_script("--apply", env={"DISK_HYGIENE_ROOTLESS_BUILD_CACHE_AGE_HOURS": value})
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
                self.assertIn("invalid value for DISK_HYGIENE_ROOTLESS_BUILD_CACHE_AGE_HOURS", proc.stderr)
                self.assertEqual(self.calls(), [])

    # ---- container json logs (s13) -----------------------------------------------------------
    LOG_ENV = {"DISK_HYGIENE_CONTAINER_LOG_MAX": "1K"}

    def test_an_oversized_json_log_is_truncated_in_place_and_others_stay(self):
        big = self.make_log(1, 5000)
        small = self.make_log(2, 500)
        edge = self.make_log(3, 1024)
        rotated = big.with_name(big.name + ".1")
        rotated.write_bytes(b"y" * 9000)
        _, kv = self.ok(self.run_script("--apply", env=self.LOG_ENV))
        self.assertEqual(big.stat().st_size, 0)
        self.assertEqual((small.stat().st_size, edge.stat().st_size, rotated.stat().st_size),
                         (500, 1024, 9000))
        self.assertEqual((kv["container_logs_over_cap"], kv["container_logs_truncated"]), ("1", "1"))
        self.assertEqual(kv["step_failures"], "0")
        call = next(a for a in self.docker_args("") if a.startswith("inspect --format {{.Id}}"))
        self.assertIn(cid(1), call)
        self.assertTrue(any(a.startswith("ps -aq --no-trunc") for a in self.docker_args("")))

    def test_a_dry_run_only_counts_the_oversized_logs(self):
        big = self.make_log(1, 5000)
        _, kv = self.ok(self.run_script(env=self.LOG_ENV))
        self.assertEqual(big.stat().st_size, 5000)
        self.assertEqual((kv["container_logs_over_cap"], kv["container_logs_would_truncate"]), ("1", "1"))
        self.assertNotIn("container_logs_truncated", kv)

    def test_the_log_cap_accepts_k_m_and_g_suffixes_and_plain_bytes(self):
        big = self.make_log(1, 3 * 1024 * 1024)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_CONTAINER_LOG_MAX": "4M"}))
        self.assertEqual(big.stat().st_size, 3 * 1024 * 1024)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_CONTAINER_LOG_MAX": "2M"}))
        self.assertEqual(big.stat().st_size, 0)
        big.write_bytes(b"x" * 100)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_CONTAINER_LOG_MAX": "1G"}))
        self.assertEqual(big.stat().st_size, 100)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_CONTAINER_LOG_MAX": "100"}))
        self.assertEqual(big.stat().st_size, 100)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_CONTAINER_LOG_MAX": "99"}))
        self.assertEqual(big.stat().st_size, 0)

    def test_a_log_cap_of_zero_disables_the_step(self):
        big = self.make_log(1, 5000)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_CONTAINER_LOG_MAX": "0"}))
        self.assertEqual(big.stat().st_size, 5000)
        self.assertEqual((kv["container_logs_over_cap"], kv["container_logs_truncated"]), ("0", "0"))
        self.assertFalse([a for a in self.docker_args("") if a.startswith("inspect --format {{.Id}}")])

    def test_only_json_file_logs_are_truncated(self):
        logs = [self.make_log(n, 5000, driver=d) for n, d in ((1, "local"), (2, "journald"), (3, "none"))]
        _, kv = self.ok(self.run_script("--apply", env=self.LOG_ENV))
        self.assertEqual([p.stat().st_size for p in logs], [5000] * 3)
        self.assertEqual(kv["container_logs_over_cap"], "0")

    def test_a_log_path_outside_the_exact_docker_path_is_never_truncated(self):
        elsewhere = self.root / "elsewhere"
        elsewhere.mkdir()
        outside = elsewhere / f"{cid(1)}-json.log"
        outside.write_bytes(b"x" * 5000)
        self.make_log(1, 10, logpath=outside)
        wrong_dir = self.docker_root / "containers" / cid(99)
        wrong_dir.mkdir()
        mismatched = wrong_dir / f"{cid(2)}-json.log"
        mismatched.write_bytes(b"x" * 5000)
        self.make_log(2, 10, logpath=mismatched)
        other_name = self.docker_root / "containers" / cid(3) / "other.log"
        self.make_log(3, 10, logpath=other_name)
        other_name.write_bytes(b"x" * 5000)
        evil_dir = self.root / "docker-root-evil" / "containers" / cid(4)
        evil_dir.mkdir(parents=True)
        evil = evil_dir / f"{cid(4)}-json.log"
        evil.write_bytes(b"x" * 5000)
        self.make_log(4, 10, logpath=evil)
        _, kv = self.ok(self.run_script("--apply", env=self.LOG_ENV))
        self.assertEqual([p.stat().st_size for p in (outside, mismatched, other_name, evil)], [5000] * 4)
        self.assertEqual((kv["container_logs_over_cap"], kv["container_logs_truncated"]), ("0", "0"))

    def test_a_symlinked_log_is_never_truncated(self):
        real = self.make_log(1, 5000)
        link = self.root / "link-json.log"
        victim = self.root / "victim.log"
        victim.write_bytes(b"x" * 5000)
        second = self.make_log(2, 10)
        try:
            os.symlink(real, link)
            second.unlink()
            os.symlink(victim, second)
        except (OSError, NotImplementedError) as exc:
            self.skipTest(f"cannot create symlinks here: {exc}")
        self.log_rows[0] = f"{cid(1)}\tjson-file\t{posix(link)}"
        _, kv = self.ok(self.run_script("--apply", env=self.LOG_ENV))
        self.assertEqual((real.stat().st_size, victim.stat().st_size), (5000, 5000))
        self.assertEqual(kv["container_logs_over_cap"], "0")

    def test_a_missing_log_file_is_skipped(self):
        log = self.make_log(1, 5000)
        log.unlink()
        _, kv = self.ok(self.run_script("--apply", env=self.LOG_ENV))
        self.assertEqual((kv["container_logs_over_cap"], kv["step_failures"]), ("0", "0"))

    def test_a_failed_log_inspect_or_a_missing_docker_root_fails_the_step_in_apply_only(self):
        big = self.make_log(1, 5000)
        (self.fake / "loginspect_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env=self.LOG_ENV)
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(self.summary(proc)[1]["step_failures"], "1")
        self.assertEqual(big.stat().st_size, 5000)
        self.ok(self.run_script(env=self.LOG_ENV))
        (self.fake / "loginspect_fail").unlink()
        proc = self.run_script("--apply", env={**self.LOG_ENV, "DISK_HYGIENE_DOCKER_ROOT": posix(self.root / "gone")})
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(big.stat().st_size, 5000)

    def test_no_container_name_or_path_is_printed(self):
        self.make_log(1, 5000)
        proc = self.run_script("--apply", env=self.LOG_ENV)
        self.ok(proc)
        everything = proc.stdout + proc.stderr
        self.assertNotIn(cid(1), everything)
        self.assertNotIn("json.log", everything)
        self.assertNotIn(self.root.name, everything)

    # ---- runner _diag age (s13) ---------------------------------------------------------------
    def test_diag_files_use_their_own_age_and_work_entries_keep_theirs(self):
        runner = self.make_runner("r1")
        ws = self.stale_workspace(runner, "repo")
        age(ws, 3)
        old_diag = self.put(runner / "_diag" / "Worker_old.log", days=3)
        young_diag = self.put(runner / "_diag" / "Worker_young.log", days=1)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertFalse(old_diag.exists())
        self.assertTrue(young_diag.exists())
        self.assertTrue(ws.exists(), "_work keeps the 7 day age")
        self.assertEqual(kv["runner_entries_removed"], "1")

    def test_the_diag_age_is_configurable_and_not_tied_to_the_workspace_age(self):
        runner = self.make_runner("r1")
        diag = self.put(runner / "_diag" / "Runner_1.log", days=3)
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_DIAG_AGE_DAYS": "5"}))
        self.assertTrue(diag.exists())
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_DIAG_AGE_DAYS": "5",
                                                "DISK_HYGIENE_WORKSPACE_AGE_DAYS": "1"}))
        self.assertTrue(diag.exists(), "WORKSPACE_AGE_DAYS must not shorten the _diag age")
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_DIAG_AGE_DAYS": "2",
                                                "DISK_HYGIENE_WORKSPACE_AGE_DAYS": "30"}))
        self.assertFalse(diag.exists())

    def test_a_dry_run_counts_old_diag_files_and_removes_none(self):
        runner = self.make_runner("r1")
        diag = self.put(runner / "_diag" / "Runner_1.log", days=3)
        _, kv = self.ok(self.run_script())
        self.assertTrue(diag.exists())
        self.assertEqual(kv["runner_entries_would_remove"], "1")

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

    # ---- unused images of other repositories and byte estimates (s23 host-disk-retention) --------
    OTHER = "other/app"

    def other_removed(self):
        return [t for t in self.removed_tags() if t.startswith(self.OTHER + ":")]

    def test_an_old_unused_image_of_another_repository_is_removed_by_repo_tag_in_apply(self):
        self.add_image(self.OTHER, "v1", 1, 40)
        self.add_image(self.OTHER, "v2", 2, 30)
        self.add_image(self.OTHER, "v3", 3, 20)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(sorted(self.removed_tags()), [f"{self.OTHER}:v1", f"{self.OTHER}:v2"])
        self.assertEqual((kv["unused_images_removed"], kv["unused_images_kept_newest"],
                          kv["unused_images_rm_failed"], kv["step_failures"]), ("2", "1", "0", "0"))
        # By repo:tag only, never by bare image ID.
        self.assertFalse([a for a in self.docker_args() if a.startswith("image rm ") and "sha256:" in a])
        # After step 3 and before the dangling prune.
        args = self.docker_args("")
        first_rm = next(i for i, a in enumerate(args) if a.startswith("image rm "))
        self.assertLess(first_rm, next(i for i, a in enumerate(args) if a.startswith("image prune")))

    def test_the_unused_image_step_in_a_dry_run_only_counts(self):
        self.add_image(self.OTHER, "v1", 1, 40)
        self.add_image(self.OTHER, "v2", 2, 30)
        self.add_image(self.OTHER, "v3", 3, 20)
        _, kv = self.ok(self.run_script())
        self.assertEqual(kv["unused_images_would_remove"], "2")
        self.assertNotIn("unused_images_removed", kv)
        self.assertEqual(self.mutating(), [])

    def test_an_image_used_by_a_running_or_a_stopped_container_is_never_removed(self):
        for n in range(1, 5):
            self.add_image(self.OTHER, f"v{n}", n, 40 + n)
        self.add_container("running1", 2)
        self.add_container("stopped1", 3)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        # v2 and v3 are in use, v4 is the rollback image of v3 (next older); only v1 goes.
        self.assertEqual(sorted(self.removed_tags()), [f"{self.OTHER}:v1"])
        self.assertEqual((kv["unused_images_kept_in_use"], kv["unused_images_kept_rollback"],
                          kv["unused_images_removed"]), ("2", "1", "1"))
        # Containers in every state are looked up (ps -a), and only once for both image steps.
        args = self.docker_args("")
        self.assertEqual(args.count("ps -aq"), 1)
        self.assertEqual(len([a for a in args if a.startswith("inspect --format {{.Image}}")]), 1)
        self.assertNotIn("ps -q", args)
        self.assertNotIn("ps", args)

    def test_the_rollback_image_of_an_in_use_id_in_another_repository_is_kept(self):
        # v1 newest (never run), v2 in use, v3 its rollback image, v4 and v5 older: they go.
        for n in range(1, 6):
            self.add_image(self.OTHER, f"v{n}", n, 20 + n)
        self.add_container("c1", 2)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(sorted(self.removed_tags()), [f"{self.OTHER}:v4", f"{self.OTHER}:v5"])
        self.assertEqual((kv["unused_images_kept_newest"], kv["unused_images_kept_in_use"],
                          kv["unused_images_kept_rollback"], kv["unused_images_removed"]), ("1", "1", "1", "2"))

    def test_an_in_use_newest_id_keeps_its_rollback_beyond_keep_and_age(self):
        for n in range(1, 5):
            self.add_image(self.OTHER, f"v{n}", n, 20 + n)
            self.add_image(self.OTHER, f"v{n}-alias", n, 20 + n)
        self.add_container("c1", 1)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        # v2 is the rollback image of v1 and keeps all of its tags; v3 and v4 go.
        self.assertEqual(sorted(self.removed_tags()), sorted([
            f"{self.OTHER}:v3", f"{self.OTHER}:v3-alias", f"{self.OTHER}:v4", f"{self.OTHER}:v4-alias"]))
        self.assertEqual(kv["unused_images_kept_rollback"], "1")

    def test_without_an_in_use_id_only_the_newest_is_kept(self):
        for n in range(1, 4):
            self.add_image(self.OTHER, f"v{n}", n, 20 + n)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(sorted(self.removed_tags()), [f"{self.OTHER}:v2", f"{self.OTHER}:v3"])
        self.assertEqual((kv["unused_images_kept_newest"], kv["unused_images_kept_rollback"]), ("1", "0"))

    def test_a_rollback_kept_for_another_reason_is_not_counted_and_never_crosses_repositories(self):
        # third/app: t1 in use, t2 newest-kept anyway. other/app: nothing in use, newest only.
        self.add_image("third/app", "t1", 11, 10)
        self.add_image("third/app", "t2", 12, 30)
        self.add_image("third/app", "t3", 13, 40)
        self.add_image(self.OTHER, "v1", 1, 20)
        self.add_image(self.OTHER, "v2", 2, 25)
        self.add_container("c1", 11)
        _, kv = self.ok(self.run_script("--apply"))
        # t2 is newest among candidates (t1 is in use, not a candidate): kept as newest, not rollback.
        self.assertEqual(sorted(self.removed_tags()), [f"{self.OTHER}:v2", "third/app:t3"])
        self.assertEqual((kv["unused_images_kept_newest"], kv["unused_images_kept_rollback"]), ("2", "0"))

    def test_an_unused_rollback_image_is_only_counted_in_a_dry_run(self):
        for n in range(1, 5):
            self.add_image(self.OTHER, f"v{n}", n, 20 + n)
        self.add_container("c1", 2)
        _, kv = self.ok(self.run_script())
        self.assertEqual((kv["unused_images_would_remove"], kv["unused_images_kept_rollback"]), ("1", "1"))
        self.assertEqual(self.mutating(), [])

    def test_tenant_and_control_plane_ids_stay_kept_next_to_the_rollback_rule(self):
        for n in range(1, 6):
            self.add_image(self.OTHER, f"v{n}", n, 20 + n)
        self.control_plane_images()
        self.add_container("c1", 1)
        self.add_container("cp-1", 41)
        state = self.tenant_state()
        self.add_tenant(state, "acme", current=self.tag_ref(self.OTHER, "v5", 5))
        _, kv = self.ok(self.run_script("--apply", env=self.tenant_env(
            state, DISK_HYGIENE_UNUSED_IMAGE_KEEP="0", DISK_HYGIENE_CONTROL_PLANE_REPOS=self.CP)))
        # other/app: v1 in use, v2 rollback, v5 tenant; v3 and v4 go. control plane: v1 in use,
        # v2 kept by the control-plane rule (absorbs the rollback), v3 and v4 go.
        self.assertEqual(sorted(self.removed_tags()), sorted([
            f"{self.OTHER}:v3", f"{self.OTHER}:v4", f"{self.CP}:v3", f"{self.CP}:v4"]))
        self.assertEqual((kv["unused_images_kept_rollback"], kv["images_kept_by_rule"],
                          kv["unused_images_kept_in_use"]), ("1", "2", "2"))

    def test_the_newest_n_images_per_repository_are_kept(self):
        for n in range(1, 5):
            self.add_image(self.OTHER, f"v{n}", n, 20 + n)
            self.add_image("third/app", f"t{n}", 10 + n, 20 + n)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "2"}))
        self.assertEqual(sorted(self.removed_tags()), sorted(
            [f"{self.OTHER}:v3", f"{self.OTHER}:v4", "third/app:t3", "third/app:t4"]))
        self.assertEqual((kv["unused_images_kept_newest"], kv["unused_images_removed"]), ("4", "4"))

    def test_images_younger_than_the_unused_age_are_kept(self):
        self.add_image(self.OTHER, "v1", 1, 5)
        self.add_image(self.OTHER, "v2", 2, 20)
        self.add_image(self.OTHER, "v3", 3, 30)
        self.images.append(f"{self.OTHER}\tv4\t{image_id(4)}\tnot a date")
        _, kv = self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0", "DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS": "10"}))
        self.assertEqual(sorted(self.removed_tags()), [f"{self.OTHER}:v2", f"{self.OTHER}:v3"])
        self.assertEqual(kv["unused_images_kept_young"], "2")

    def test_an_excluded_repository_is_kept(self):
        self.add_image(self.OTHER, "v1", 1, 40)
        self.add_image("keep/me", "old", 2, 40)
        self.add_image("keep/too", "old", 3, 40)
        _, kv = self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0",
            "DISK_HYGIENE_UNUSED_IMAGE_EXCLUDE_REPOS": "keep/me keep/too"}))
        self.assertEqual(self.removed_tags(), [f"{self.OTHER}:v1"])
        self.assertEqual(kv["unused_images_kept_excluded"], "2")

    def test_the_cd_repositories_are_not_touched_by_the_unused_image_step(self):
        # Non-CD tags of an IMAGE_REPOS repository: step 3 keeps them whole, so must step 3b.
        self.add_image(REPO_A, "dev", 1, 60)
        self.add_image(REPO_B, "latest", 2, 60)
        self.add_image(self.OTHER, "v1", 3, 60)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [f"{self.OTHER}:v1"])
        self.assertEqual(kv["images_kept_other_tags"], "2")
        # A custom CD repository list moves the boundary.
        self.log.unlink()
        self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0",
                                                "DISK_HYGIENE_IMAGE_REPOS": self.OTHER}))
        self.assertEqual(sorted(self.removed_tags()), [f"{REPO_A}:dev", f"{REPO_B}:latest"])

    def test_an_id_shared_with_a_cd_tag_is_kept_whole(self):
        self.add_image(self.OTHER, "v1", 1, 40)
        self.add_image(REPO_B, "dev", 1, 40)
        self.add_image(self.OTHER, "v2", 2, 40)
        self.add_image(REPO_A, sha(3), 3, 40)
        self.add_image(self.OTHER, "v3", 3, 40)
        self.add_image(self.OTHER, "v4", 4, 40)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        self.assertEqual(sorted(self.other_removed()), [f"{self.OTHER}:v2", f"{self.OTHER}:v4"])
        self.assertEqual(kv["unused_images_kept_excluded"], "2")
        self.assertNotIn(f"{self.OTHER}:v1", self.removed_tags())
        self.assertNotIn(f"{self.OTHER}:v3", self.removed_tags())

    def test_untagged_and_none_tag_images_are_kept(self):
        self.images.append(f"{self.OTHER}\t<none>\t{image_id(1)}\t{created(60)}")
        self.images.append(f"<none>\t<none>\t{image_id(2)}\t{created(60)}")
        self.images.append(f"<none>\tv1\t{image_id(3)}\t{created(60)}")
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual(kv["unused_images_removed"], "0")

    def test_an_unused_image_age_of_zero_disables_the_step(self):
        self.add_image(self.OTHER, "v1", 1, 400)
        self.add_image(self.OTHER, "v2", 2, 500)
        self.add_size(1, 1000)
        self.add_size(2, 2000)
        _, kv = self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS": "0", "DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual((kv["unused_images_removed"], kv["unused_images_kept_newest"],
                          kv["unused_images_kept_young"]), ("0", "0", "0"))
        self.assertFalse([a for a in self.docker_args() if a.startswith("image inspect")])
        self.assertEqual(kv["est_images"], "0.0M")

    def test_a_failed_container_lookup_removes_no_unused_image_and_exits_three_in_apply(self):
        self.add_image(self.OTHER, "v1", 1, 40)
        self.add_image(self.OTHER, "v2", 2, 41)
        self.add_container("c1", 1)
        (self.fake / "inspect_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual((kv["unused_images_removed"], kv["images_step_skipped"], kv["step_failures"]),
                         ("0", "1", "1"))
        self.log.unlink()
        _, kv = self.ok(self.run_script(env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        self.assertEqual((kv["unused_images_would_remove"], kv["step_failures"]), ("0", "0"))

    def test_a_failed_unused_image_removal_is_counted_and_exits_three(self):
        self.add_image(self.OTHER, "v1", 1, 40)
        self.add_image(self.OTHER, "v1b", 1, 40)
        self.add_image(self.OTHER, "v2", 2, 41)
        (self.fake / "rm_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"})
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual((kv["unused_images_rm_failed"], kv["unused_images_removed"], kv["step_failures"]),
                         ("2", "0", "2"))
        # Both tags of ID 1 were tried, each by repo:tag.
        self.assertEqual(sorted(self.removed_tags()), [f"{self.OTHER}:v1", f"{self.OTHER}:v1b", f"{self.OTHER}:v2"])

    def test_no_command_ever_uses_a_wide_prune_force_or_volume(self):
        self.full_scenario()
        for n in range(1, 4):
            self.add_image(self.OTHER, f"v{n}", 20 + n, 40 + n)
            self.add_size(20 + n, 1000 * n)
        self.add_container("c1", 21)
        self.make_log(7, 5000)
        for mode in (("--apply",), ()):
            with self.subTest(mode=mode):
                self.log.unlink(missing_ok=True)
                self.ok(self.run_script(*mode, env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0",
                                                    "DISK_HYGIENE_CONTAINER_LOG_MAX": "1K",
                                                    "DISK_HYGIENE_ROOTLESS_USERS": "ghrunner"}))
                for call in (c for c in self.calls() if c[0] in ("docker", "journalctl")):
                    text = call[2] if call[0] == "docker" else call[1]
                    if call[0] == "docker" and call[1] and text in (self.ROOTLESS_PRUNE_A, self.ROOTLESS_VOLUME_PRUNE):
                        continue  # the documented rootless runner exception, tested on its own
                    for banned in ("prune -a", "--all", "system prune", "image rm -f", "--force", "volume"):
                        self.assertNotIn(banned, text)
                    if text.startswith("image rm "):
                        self.assertNotRegex(text, r"image rm (-|sha256:)")
                    if "prune" in text:
                        self.assertNotRegex(text, r"(^| )(-a|--all)( |$)")

    def test_invalid_unused_image_values_are_usage_errors(self):
        for name, value in (("DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS", "x"),
                            ("DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS", "-1"),
                            ("DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS", "1.5"),
                            ("DISK_HYGIENE_UNUSED_IMAGE_KEEP", "-1"),
                            ("DISK_HYGIENE_UNUSED_IMAGE_KEEP", "two"),
                            ("DISK_HYGIENE_UNUSED_IMAGE_EXCLUDE_REPOS", "a;b"),
                            ("DISK_HYGIENE_UNUSED_IMAGE_EXCLUDE_REPOS", "a$(touch x)")):
            with self.subTest(name=name, value=value):
                proc = self.run_script("--apply", env={name: value})
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    def test_the_unused_image_keys_are_documented_in_the_example(self):
        text = (DEPLOY / "host" / "disk-hygiene.env.example").read_text(encoding="utf-8")
        for line in ("# DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS=1\n", "# DISK_HYGIENE_UNUSED_IMAGE_KEEP=1\n",
                     "# DISK_HYGIENE_UNUSED_IMAGE_EXCLUDE_REPOS=\n",
                     "# DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS=2\n",
                     "# DISK_HYGIENE_ROOTLESS_BUILD_CACHE_AGE_HOURS=2\n",
                     "# DISK_HYGIENE_BUILDX_STALE_DAYS=2\n"):
            self.assertIn(line, text)

    def test_the_unused_image_defaults_are_pinned(self):
        text = SCRIPT.read_text(encoding="utf-8")
        for default in ("DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS:-1}", "DISK_HYGIENE_UNUSED_IMAGE_KEEP:-1}",
                        "DISK_HYGIENE_UNUSED_IMAGE_EXCLUDE_REPOS-}", "DISK_HYGIENE_ROOTLESS_IMAGE_AGE_HOURS:-2}",
                        "DISK_HYGIENE_ROOTLESS_BUILD_CACHE_AGE_HOURS:-2}", "DISK_HYGIENE_BUILDX_STALE_DAYS:-2}"):
            self.assertIn(default, text)
        self.assertNotIn("DISK_HYGIENE_UNUSED_IMAGE_AGE_DAYS:-7}", text)
        # Behavioural: half a day old stays, 1.5 days old goes, the newest of the repository stays.
        self.add_image(self.OTHER, "new", 1, 0.2)
        self.add_image(self.OTHER, "mid", 2, 0.5)
        self.add_image(self.OTHER, "old", 3, 1.5)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(self.removed_tags(), [f"{self.OTHER}:old"])
        self.assertEqual((kv["unused_images_kept_newest"], kv["unused_images_kept_young"]), ("1", "1"))

    # Byte estimates. Fixture sizes are binary multiples so the human_bytes text is exact.
    GIB = 1073741824

    def estimate_scenario(self):
        """Removed: other/app v1 (2 GiB) and v0 (1 GiB), CD image (0.5 GiB). Kept: v2 as newest."""
        self.add_image(self.OTHER, "v2", 1, 30)
        self.add_image(self.OTHER, "v1", 2, 40)
        self.add_image(self.OTHER, "v0", 3, 50)
        self.add_image(REPO_A, sha(10), 10, 20)
        self.add_size(1, 5 * self.GIB)
        self.add_size(2, 2 * self.GIB)
        self.add_size(3, 1 * self.GIB)
        self.add_size(10, self.GIB // 2)
        (self.fake / "buildx_du_filter.txt").write_text(
            "ID RECLAIMABLE SIZE LAST ACCESSED\naaaaaaaaaa true 1.2GB* 4 days ago\n"
            "bbbbbbbbbb* true 2GB* 6 days ago\ncccccccccc false 5GB 1 hour ago\n",
            encoding="utf-8", newline="\n")
        (self.fake / "journal_usage.txt").write_text(
            "Archived and active journals take up 1.5G in the file system.\n", encoding="utf-8", newline="\n")
        self.make_log(1, 5000)
        return {"DISK_HYGIENE_IMAGE_KEEP": "0", "DISK_HYGIENE_CONTAINER_LOG_MAX": "1K",
                "DISK_HYGIENE_JOURNAL_MAX": "200M"}

    # images 3 GiB + 0.5 GiB = 3758096384; build cache 3.2 GB = 3200000000; journal 1.5 GiB - 200 MiB
    # = 1610612736 - 209715200 = 1400897536; logs 5000; runners 0. Total 8358998920 bytes = 7.78 GiB.
    WOULD_FREE = ("disk-hygiene: dry run would free about 7.8G (images 3.5G, build cache 3.0G, "
                  "journal 1.3G, container logs 0.0M, runner dirs 0.0M; images is an upper bound, "
                  "shared layers)")

    def test_the_dry_run_prints_the_exact_would_free_line_before_the_summary(self):
        env = self.estimate_scenario()
        proc = self.run_script(env=env)
        _, kv = self.ok(proc)
        lines = proc.stdout.splitlines()
        self.assertEqual([ln for ln in lines if "would free" in ln], [self.WOULD_FREE])
        self.assertEqual(lines.index(self.WOULD_FREE) + 1, len(lines) - 1)
        self.assertTrue(lines[-1].startswith("disk-hygiene: mode=dry-run "))
        self.assertEqual((kv["est_free_total"], kv["est_images"], kv["est_build_cache"], kv["est_journal"],
                          kv["est_container_logs"], kv["est_runner"]),
                         ("7.8G", "3.5G", "3.0G", "1.3G", "0.0M", "0.0M"))
        self.assertEqual(kv["unused_images_would_remove"], "2")
        self.assertEqual(kv["images_would_remove"], "1")
        self.assertEqual(self.mutating(), [])
        self.assertIn("buildx du --filter until=72h", self.docker_args(""))

    def test_an_apply_run_has_the_same_estimates_but_no_would_free_line(self):
        env = self.estimate_scenario()
        proc = self.run_script("--apply", env=env)
        _, kv = self.ok(proc)
        self.assertNotIn("would free", proc.stdout)
        self.assertEqual((kv["est_free_total"], kv["est_images"], kv["est_build_cache"], kv["est_journal"]),
                         ("7.8G", "3.5G", "3.0G", "1.3G"))
        self.assertEqual(sorted(self.removed_tags()), sorted(
            [f"{self.OTHER}:v1", f"{self.OTHER}:v0", f"{REPO_A}:{sha(10)}"]))

    def test_an_image_is_measured_before_it_is_removed(self):
        env = self.estimate_scenario()
        self.ok(self.run_script("--apply", env=env))
        args = self.docker_args("")
        for n, tag in ((2, "v1"), (3, "v0")):
            measured = args.index(f"image inspect --format {{{{.Size}}}} {image_id(n)}")
            removed = args.index(f"image rm {self.OTHER}:{tag}")
            self.assertLess(measured, removed)
        # Kept and in-use images are never measured.
        self.assertFalse([a for a in args if a.endswith(image_id(1)) or a.endswith(image_id(901))])

    def test_an_image_whose_size_is_unknown_makes_the_image_estimate_unknown(self):
        env = self.estimate_scenario()
        self.sizes.pop(image_id(3))
        _, kv = self.ok(self.run_script(env=env))
        self.assertEqual(kv["est_images"], "?")
        # The unknown part is left out of the total: 3.0G + 1.3G + 5000 bytes.
        self.assertEqual(kv["est_free_total"], "4.3G")

    def test_the_journal_estimate_never_goes_below_zero_and_is_unknown_for_odd_output(self):
        for text, expected in (("Archived and active journals take up 100.0M in the file system.\n", "0.0M"),
                               ("Archived and active journals take up 200.0M in the file system.\n", "0.0M"),
                               ("Archived and active journals take up 2.0G in the file system.\n", "1.8G"),
                               ("Archived and active journals take up 0B in the file system.\n", "0.0M"),
                               ("no usable number here\n", "?"), ("", "?")):
            with self.subTest(text=text):
                (self.fake / "journal_usage.txt").write_text(text, encoding="utf-8", newline="\n")
                _, kv = self.ok(self.run_script())
                self.assertEqual(kv["est_journal"], expected)
        (self.fake / "journal_usage_fail").write_text("", encoding="utf-8")
        _, kv = self.ok(self.run_script())
        self.assertEqual(kv["est_journal"], "?")

    def test_an_unknown_part_is_left_out_of_the_total(self):
        (self.fake / "journal_usage.txt").write_text("garbage\n", encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script())
        # Default fixture: Reclaimable 1.5GB (1.4G); images, logs and runners are 0.
        self.assertEqual((kv["est_journal"], kv["est_build_cache"], kv["est_free_total"]), ("?", "1.4G", "1.4G"))
        (self.fake / "buildx_du_filter_fail").write_text("", encoding="utf-8")
        (self.fake / "buildx_du.txt").write_text("nothing useful\n", encoding="utf-8", newline="\n")
        proc = self.run_script()
        _, kv = self.ok(proc)
        self.assertEqual((kv["est_build_cache"], kv["est_free_total"]), ("?", "0.0M"))

    HEADER = "ID RECLAIMABLE SIZE LAST ACCESSED\n"

    def test_the_build_cache_estimate_reads_docker_decimal_units(self):
        for size, expected in (("3.2GB", "3.0G"), ("1.5TB", "1397.0G"), ("2000000kB", "1.9G"),
                               ("2000000KB", "1.9G"), ("5000MB", "4.7G"), ("0B", "0.0M"), ("5MB", "4.8M"),
                               ("1.5PB", "1396983.9G"), ("1.2GB*", "1.1G"), ("1.5GiB", "?"), ("1.5GiB*", "?"),
                               ("1GB**", "?"), ("*", "?"), ("lots", "?")):
            with self.subTest(size=size):
                (self.fake / "buildx_du_filter.txt").write_text(
                    f"{self.HEADER}aaaaaaaaaa true {size} 4 days ago\n", encoding="utf-8", newline="\n")
                _, kv = self.ok(self.run_script())
                self.assertEqual(kv["est_build_cache"], expected)

    def test_the_build_cache_estimate_sums_only_reclaimable_rows_without_a_summary(self):
        # What real buildx prints with a filter: header and rows, no Reclaimable/Total lines.
        for rows, expected in (
                ("a true 1GB 1 day ago\nb* true 500MB 2 days ago\nc false 9GB 1 hour ago\n", "1.4G"),
                ("a false 9GB 1 hour ago\n", "0.0M"),
                ("", "0.0M"),
                ("a true 1GB 1 day ago\n\nb true 1GB 2 days ago\n", "1.9G"),
                ("a true 1GB 1 day ago\nb true\n", "?"),
                ("a true 1GB 1 day ago\nb maybe 1GB 2 days ago\n", "?"),
                ("a true 1GB 1 day ago\nb true 1.5GiB 2 days ago\n", "?"),
                ("a true 1GB 1 day ago\r\nb true 1GB 2 days ago\r\n", "1.9G"),
                # Shared records carry "*" on SIZE (ID may too): counted in full, not rejected.
                ("a true 1.2GB* 4 days ago\nb* true 2GB* 6 days ago\nc false 5GB* 1 hour ago\n", "3.0G"),
                ("a true 5MB* 1 day ago\n", "4.8M"),
                ("a true 1GB** 1 day ago\n", "?"),
                # LAST ACCESSED may be empty or several words; extra columns are ignored.
                ("a true 1GB\nb true 1GB 3 weeks ago extra column\n", "1.9G"),
                # Summary-style lines after the header are skipped, never summed.
                ("a true 1GB 1 day ago\nShared: 1GB\nPrivate: 2GB\nReclaimable: 3GB\nTotal: 3GB\n", "953.7M")):
            with self.subTest(rows=rows):
                (self.fake / "buildx_du_filter.txt").write_text(
                    self.HEADER + rows, encoding="utf-8", newline="\n")
                _, kv = self.ok(self.run_script())
                self.assertEqual(kv["est_build_cache"], expected)
        # No header at all (empty output or something else) is not trusted.
        for text in ("", "Reclaimable: 1.5GB\nTotal: 1.5GB\n"):
            with self.subTest(text=text):
                (self.fake / "buildx_du_filter.txt").write_text(text, encoding="utf-8", newline="\n")
                _, kv = self.ok(self.run_script())
                self.assertEqual(kv["est_build_cache"], "?")

    def test_the_build_cache_estimate_never_reads_a_summary_line(self):
        # The unfiltered listing keeps its summary; only the filtered one is summed by rows.
        (self.fake / "buildx_du.txt").write_text(
            self.HEADER + "a true 1GB 1 day ago\nReclaimable: 9GB\nTotal: 9GB\n", encoding="utf-8", newline="\n")
        _, kv = self.ok(self.run_script())
        self.assertEqual(kv["est_build_cache"], "953.7M")

    def test_the_build_cache_estimate_uses_the_prune_age(self):
        self.ok(self.run_script(env={"DISK_HYGIENE_BUILD_CACHE_AGE": "48h"}))
        self.assertIn("buildx du --filter until=48h", self.docker_args(""))

    def test_the_runner_and_log_estimates_sum_what_would_be_removed(self):
        runner = self.make_runner("r1")
        self.stale_workspace(runner, "repo1")
        self.stale_workspace(runner, "repo2")
        fake_du = self.bin / "du"
        fake_du.write_text("#!/usr/bin/env bash\necho \"du|$*\" >> \"$FAKE_LOG\"\n"
                           "printf '%s\\t%s\\n' 1073741824 \"${@: -1}\"\n", encoding="utf-8", newline="\n")
        fake_du.chmod(fake_du.stat().st_mode | stat.S_IEXEC | stat.S_IXGRP | stat.S_IXOTH)
        self.make_log(1, 3 * 1024)
        self.make_log(2, 500)
        proc = self.run_script(env={"DISK_HYGIENE_CONTAINER_LOG_MAX": "1K"})
        _, kv = self.ok(proc)
        self.assertEqual((kv["runner_entries_would_remove"], kv["est_runner"]), ("2", "2.0G"))
        self.assertEqual((kv["container_logs_over_cap"], kv["est_container_logs"]), ("1", "0.0M"))
        du_calls = [c[1] for c in self.calls() if c[0] == "du"]
        self.assertEqual(len(du_calls), 2)
        self.assertTrue(all(c.startswith("-sb --one-file-system -- ") for c in du_calls), du_calls)
        self.assertIn("runner dirs 2.0G", proc.stdout)

    def test_a_runner_entry_that_cannot_be_measured_makes_the_runner_estimate_unknown(self):
        runner = self.make_runner("r1")
        self.stale_workspace(runner)
        fake_du = self.bin / "du"
        fake_du.write_text("#!/usr/bin/env bash\nexit 1\n", encoding="utf-8", newline="\n")
        fake_du.chmod(fake_du.stat().st_mode | stat.S_IEXEC | stat.S_IXGRP | stat.S_IXOTH)
        _, kv = self.ok(self.run_script())
        self.assertEqual(kv["est_runner"], "?")
        self.assertEqual(kv["runner_entries_would_remove"], "1")

    def test_a_held_run_reports_every_estimate_as_unknown_and_prints_no_would_free_line(self):
        self.hold.write_text(f"expires={self.future()}\n", encoding="utf-8")
        proc = self.run_script()
        _, kv = self.ok(proc)
        self.assertNotIn("would free", proc.stdout)
        self.assertEqual([kv[k] for k in ("est_free_total", "est_images", "est_build_cache", "est_journal",
                                          "est_container_logs", "est_runner")], ["?"] * 6)

    def test_the_estimates_print_no_names_paths_or_addresses(self):
        env = self.estimate_scenario()
        proc = self.run_script(env=env)
        everything = proc.stdout + proc.stderr
        for secret in (self.OTHER, "rpg-mmo", sha(10), "sha256", self.root.name):
            self.assertNotIn(secret, everything)


    # ---- keep rules: tenant and control-plane images (s31 disk-hygiene-gaps) ----------------
    CP = "hp/control-plane"

    def tenant_state(self, name="state"):
        state = self.root / name
        (state / "env").mkdir(parents=True, exist_ok=True)
        (state / "history").mkdir(exist_ok=True)
        reg = state / "tenants.tsv"
        if not reg.exists():
            reg.write_text("environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n",
                           encoding="utf-8", newline="\n")
        return state

    def add_tenant(self, state, tid, current=None, history=()):
        """history: (to_image, result) rows, oldest first."""
        with (state / "tenants.tsv").open("a", encoding="utf-8", newline="\n") as f:
            f.write(f"tenant-{tid}\t/srv/t/{tid}\trpg-t-{tid}\trpgt-{tid}\t20000\n")
        if current is not None:
            (state / "env" / f"{tid}.env").write_text(
                f"TENANT_ID={tid}\n# GAMESERVER_IMAGE=commented/out:1\nGAMESERVER_IMAGE={current}\n",
                encoding="utf-8", newline="\n")
        if history:
            rows = ["time\ttenant\tfrom_image\tto_image\tresult\treason"]
            for i, (to, result) in enumerate(history):
                rows.append(f"2026-12-{10 + i:02d}T00:00:00Z\t{tid}\t-\t{to}\t{result}\tdeploy")
            (state / "history" / f"{tid}.tsv").write_text("\n".join(rows) + "\n",
                                                           encoding="utf-8", newline="\n")

    def tag_ref(self, repo, tag, n):
        self.refs[f"{repo}:{tag}"] = image_id(n)
        return f"{repo}:{tag}"

    def id_ref(self, n):
        self.refs[image_id(n)] = image_id(n)
        return image_id(n)

    def tenant_env(self, *states, **extra):
        env = {"DISK_HYGIENE_TENANT_STATE_DIRS": " ".join(posix(s) for s in states)}
        env.update(extra)
        return env

    def test_a_tenants_current_and_previous_release_are_kept_and_an_older_one_goes(self):
        for n in range(1, 5):
            self.add_image(REPO_A, sha(n), n, 9 + n)
        state = self.tenant_state()
        # Live deploys of 4, 3 and 2 (oldest first), then a failed deploy of 1: the last two
        # distinct live images are 2 (current) and 3 (previous release).
        self.add_tenant(state, "acme", current=self.tag_ref(REPO_A, sha(2), 2),
                        history=[(self.tag_ref(REPO_A, sha(4), 4), "live"),
                                 (self.tag_ref(REPO_A, sha(3), 3), "live"),
                                 (f"{REPO_A}:{sha(2)}", "live"),
                                 (self.tag_ref(REPO_A, sha(1), 1), "failed")])
        _, kv = self.ok(self.run_script("--apply", env=self.tenant_env(state, DISK_HYGIENE_IMAGE_KEEP="0")))
        self.assertEqual(sorted(self.removed_tags()), sorted([f"{REPO_A}:{sha(1)}", f"{REPO_A}:{sha(4)}"]))
        self.assertEqual((kv["images_kept_tenant"], kv["images_kept_by_rule"], kv["tenant_state_dirs_read"],
                          kv["tenant_refs_unresolved"], kv["tenant_state_failed"]), ("2", "2", "1", "0", "0"))

    def test_tenant_images_of_other_repositories_are_kept_by_tag_or_by_id(self):
        for n in range(1, 4):
            self.add_image(self.OTHER, f"v{n}", n, 20 + n)
        state = self.tenant_state()
        self.add_tenant(state, "beta", current=self.tag_ref(self.OTHER, "v2", 2),
                        history=[(self.id_ref(3), "live")])
        _, kv = self.ok(self.run_script("--apply", env=self.tenant_env(
            state, DISK_HYGIENE_UNUSED_IMAGE_KEEP="0")))
        self.assertEqual(self.other_removed(), [f"{self.OTHER}:v1"])
        self.assertEqual((kv["images_kept_tenant"], kv["images_kept_by_rule"], kv["unused_images_removed"]),
                         ("2", "2", "1"))

    def test_an_unresolvable_tenant_reference_is_skipped_and_counted_once(self):
        self.add_image(REPO_A, sha(1), 1, 20)
        state = self.tenant_state()
        self.add_tenant(state, "acme", current=f"{REPO_A}:gone",
                        history=[(f"{REPO_A}:gone", "live"), ("-rf", "live")])
        _, kv = self.ok(self.run_script("--apply", env=self.tenant_env(state, DISK_HYGIENE_IMAGE_KEEP="0")))
        self.assertEqual((kv["tenant_refs_unresolved"], kv["images_kept_tenant"], kv["tenant_state_failed"]),
                         ("2", "0", "0"))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(1)}"])
        # A reference that is not a plain image name never reaches docker.
        self.assertFalse([a for a in self.docker_args() if "-rf" in a])

    def test_a_missing_state_dir_registry_env_or_history_is_nothing_to_keep(self):
        self.add_image(REPO_A, sha(1), 1, 20)
        empty = self.root / "empty-state"
        empty.mkdir()
        state = self.tenant_state()
        self.add_tenant(state, "solo")  # no env file, no history file
        _, kv = self.ok(self.run_script("--apply", env=self.tenant_env(
            self.root / "missing", empty, state, DISK_HYGIENE_IMAGE_KEEP="0")))
        self.assertEqual((kv["tenant_state_dirs_read"], kv["tenant_state_failed"], kv["images_kept_tenant"]),
                         ("2", "0", "0"))
        self.assertEqual(self.removed_tags(), [f"{REPO_A}:{sha(1)}"])

    def broken_state(self, how):
        state = self.tenant_state(f"state-{how}")
        if how == "registry":
            (state / "tenants.tsv").unlink()
            (state / "tenants.tsv").mkdir()
        elif how == "env":
            self.add_tenant(state, "acme")
            (state / "env" / "acme.env").mkdir()
        elif how == "history":
            self.add_tenant(state, "acme")
            (state / "history" / "acme.tsv").mkdir()
        elif how == "id":
            self.add_tenant(state, "Bad--Id")
        elif how == "dir":
            state = self.put(self.root / "state-file", "not a dir")
        return state

    def test_an_unreadable_state_dir_fails_closed_and_removes_no_image(self):
        for how in ("registry", "env", "history", "id", "dir"):
            with self.subTest(how=how):
                self.images = []
                self.log.unlink(missing_ok=True)
                self.add_image(REPO_A, sha(1), 1, 20)
                self.add_image(self.OTHER, "v1", 2, 40)
                self.images.append(f"<none>\t<none>\t{image_id(3)}\t{created(30)}")
                good = self.tenant_state("state-good")
                state = self.broken_state(how)
                env = self.tenant_env(good, state, DISK_HYGIENE_IMAGE_KEEP="0", DISK_HYGIENE_UNUSED_IMAGE_KEEP="0")
                proc = self.run_script("--apply", env=env)
                self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
                _, kv = self.summary(proc)
                self.assertEqual(self.removed_tags(), [])
                self.assertFalse([a for a in self.docker_args() if a.startswith("image prune")])
                self.assertEqual((kv["tenant_state_failed"], kv["images_step_skipped"], kv["step_failures"],
                                  kv["dangling_mode"]), ("1", "1", "1", "skipped"))
                self.assertTrue([a for a in self.docker_args() if a.startswith("builder prune")],
                                "the other steps still run")
                self.log.unlink()
                _, kv = self.ok(self.run_script(env=env))
                self.assertEqual((kv["images_would_remove"], kv["unused_images_would_remove"],
                                  kv["step_failures"], kv["tenant_state_failed"]), ("0", "0", "0", "1"))
                self.assertEqual(self.mutating(), [])

    def control_plane_images(self):
        for n, days in ((1, 30), (2, 40), (3, 50), (4, 60)):
            self.add_image(self.CP, f"v{n}", 40 + n, days)

    def test_the_control_plane_image_in_use_and_its_rollback_are_kept_and_older_ones_go(self):
        self.control_plane_images()
        self.add_container("cp-1", 42)
        _, kv = self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_CONTROL_PLANE_REPOS": self.CP, "DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        # v2 runs, v3 is its rollback image; v1 (newer, never run) and v4 (older) go.
        self.assertEqual(sorted(self.removed_tags()), [f"{self.CP}:v1", f"{self.CP}:v4"])
        self.assertEqual((kv["images_kept_control_plane"], kv["images_kept_by_rule"],
                          kv["unused_images_kept_in_use"], kv["unused_images_kept_rollback"]), ("2", "1", "1", "0"))

    def test_without_a_running_control_plane_the_newest_image_is_kept(self):
        self.control_plane_images()
        _, kv = self.ok(self.run_script("--apply", env={
            "DISK_HYGIENE_CONTROL_PLANE_REPOS": self.CP, "DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        self.assertEqual(sorted(self.removed_tags()), [f"{self.CP}:v2", f"{self.CP}:v3", f"{self.CP}:v4"])
        self.assertEqual(kv["images_kept_control_plane"], "1")

    def test_without_the_control_plane_setting_the_generic_rollback_rule_still_keeps_it(self):
        self.control_plane_images()
        self.add_container("cp-1", 42)
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0"}))
        # No control-plane rule, but step 3b keeps the next older ID of an in-use ID per repository.
        self.assertEqual(sorted(self.removed_tags()), [f"{self.CP}:v1", f"{self.CP}:v4"])
        self.assertEqual((kv["images_kept_control_plane"], kv["unused_images_kept_rollback"]), ("0", "1"))

    def dangling_scenario(self):
        self.images.append(f"<none>\t<none>\t{image_id(50)}\t{created(30)}")   # tenant previous release
        self.images.append(f"<none>\t<none>\t{image_id(51)}\t{created(30)}")   # old, unreferenced
        self.images.append(f"<none>\t<none>\t{image_id(52)}\t{created(0.1)}")  # young
        self.images.append(f"<none>\t<none>\t{image_id(53)}\t{created(30)}")   # run by a container
        self.add_container("c-untagged", 53)
        self.add_size(51, 1000)
        state = self.tenant_state()
        self.add_tenant(state, "acme", history=[(self.id_ref(50), "live")])
        return self.tenant_env(state)

    def test_a_dangling_tenant_image_switches_to_per_id_removal_and_is_kept(self):
        env = self.dangling_scenario()
        _, kv = self.ok(self.run_script("--apply", env=env))
        args = self.docker_args()
        self.assertFalse([a for a in args if a.startswith("image prune")])
        self.assertEqual(self.removed_tags(), [image_id(51)])
        self.assertEqual((kv["dangling_mode"], kv["dangling_removed"], kv["dangling_kept"],
                          kv["dangling_rm_failed"], kv["images_kept_by_rule"]), ("per-id", "1", "3", "0", "1"))
        self.log.unlink()
        _, kv = self.ok(self.run_script(env=env))
        self.assertEqual(self.mutating(), [])
        self.assertEqual((kv["dangling_mode"], kv["dangling_would_remove"]), ("per-id", "1"))

    def test_a_dangling_image_a_container_runs_also_switches_to_per_id(self):
        self.images.append(f"<none>\t<none>\t{image_id(60)}\t{created(30)}")
        self.images.append(f"<none>\t<none>\t{image_id(61)}\t{created(30)}")
        self.add_container("c-untagged", 60)
        _, kv = self.ok(self.run_script("--apply"))
        self.assertEqual(self.removed_tags(), [image_id(61)])
        self.assertEqual(kv["dangling_mode"], "per-id")

    def test_a_refused_per_id_dangling_removal_is_counted_but_does_not_fail_the_run(self):
        # Docker refuses `image rm <id>` for an ID with child images or several digests;
        # with OnFailure= wired that must not alert on every run.
        env = self.dangling_scenario()
        (self.fake / "rm_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env=env)
        self.assertEqual(proc.returncode, 0, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual((kv["dangling_rm_failed"], kv["dangling_removed"], kv["step_failures"]), ("1", "0", "0"))

    def test_without_a_dangling_id_in_the_keep_set_the_bulk_prune_stays(self):
        self.images.append(f"<none>\t<none>\t{image_id(70)}\t{created(30)}")
        _, kv = self.ok(self.run_script("--apply"))
        self.assertIn("image prune -f --filter until=24h", self.docker_args())
        self.assertEqual(self.removed_tags(), [])
        self.assertEqual(kv["dangling_mode"], "bulk")

    def test_a_dry_run_with_every_keep_rule_removes_nothing(self):
        env = self.dangling_scenario()
        self.control_plane_images()
        self.add_container("cp-1", 42)
        for n in range(1, 4):
            self.add_image(REPO_A, sha(n), n, 20 + n)
        env.update({"DISK_HYGIENE_CONTROL_PLANE_REPOS": self.CP, "DISK_HYGIENE_IMAGE_KEEP": "0",
                    "DISK_HYGIENE_UNUSED_IMAGE_KEEP": "0", "DISK_HYGIENE_ALERT_MIN_FREE": "100G",
                    "DISK_HYGIENE_TEXTFILE": posix(self.root / "dry.prom")})
        proc = self.run_script(env=env)
        _, kv = self.ok(proc)
        self.assertEqual(self.mutating(), [])
        self.assertFalse((self.root / "dry.prom").exists())
        self.assertEqual((kv["images_would_remove"], kv["unused_images_would_remove"], kv["dangling_would_remove"],
                          kv["disk_alert"]), ("3", "2", "1", "low"))

    def test_invalid_values_for_the_keep_and_alert_keys_are_usage_errors(self):
        for name, value in (("DISK_HYGIENE_ALERT_MIN_FREE", "5GB"), ("DISK_HYGIENE_ALERT_MIN_FREE", "-1"),
                            ("DISK_HYGIENE_ALERT_MIN_FREE", "1.5G"), ("DISK_HYGIENE_ALERT_MIN_FREE", "x"),
                            ("DISK_HYGIENE_ALERT_MAX_USE_PCT", "101"), ("DISK_HYGIENE_ALERT_MAX_USE_PCT", "-1"),
                            ("DISK_HYGIENE_ALERT_MAX_USE_PCT", "9x"), ("DISK_HYGIENE_ALERT_MAX_USE_PCT", "1.5"),
                            ("DISK_HYGIENE_TEXTFILE", "relative.prom"), ("DISK_HYGIENE_TEXTFILE", "/tmp/x.txt"),
                            ("DISK_HYGIENE_TEXTFILE", "/a b.prom"), ("DISK_HYGIENE_TEXTFILE", "/x;y.prom"),
                            ("DISK_HYGIENE_TENANT_STATE_DIRS", "relative/state"),
                            ("DISK_HYGIENE_TENANT_STATE_DIRS", "/a;b"),
                            ("DISK_HYGIENE_CONTROL_PLANE_REPOS", "a;b"),
                            ("DISK_HYGIENE_CONTROL_PLANE_REPOS", "a$(touch x)")):
            with self.subTest(name=name, value=value):
                proc = self.run_script("--apply", env={name: value})
                self.assertEqual(proc.returncode, 2, proc.stdout + proc.stderr)
        self.assertEqual(self.calls(), [])

    # ---- disk alert and textfile metrics (s31 disk-hygiene-gaps) ------------------------------
    # Default df fixture: before 90% used, 3.0G free; after 84% used, 4.5G free.
    def test_the_alert_reads_free_space_and_used_percent_after_an_apply(self):
        cases = (({"DISK_HYGIENE_ALERT_MIN_FREE": "5G"}, 4, "low", "free"),
                 ({"DISK_HYGIENE_ALERT_MAX_USE_PCT": "80"}, 4, "low", "pct"),
                 ({"DISK_HYGIENE_ALERT_MIN_FREE": "5G", "DISK_HYGIENE_ALERT_MAX_USE_PCT": "80"}, 4, "low", "both"),
                 ({"DISK_HYGIENE_ALERT_MIN_FREE": "4G", "DISK_HYGIENE_ALERT_MAX_USE_PCT": "85"}, 0, "ok", "none"),
                 ({"DISK_HYGIENE_ALERT_MIN_FREE": "4608M"}, 0, "ok", "none"),
                 ({"DISK_HYGIENE_ALERT_MAX_USE_PCT": "84"}, 0, "ok", "none"),
                 ({}, 0, "ok", "none"))
        for env, rc, alert, reason in cases:
            with self.subTest(env=env):
                (self.fake / "df.count").unlink(missing_ok=True)
                proc = self.run_script("--apply", env=env)
                self.assertEqual(proc.returncode, rc, proc.stdout + proc.stderr)
                _, kv = self.summary(proc)
                self.assertEqual((kv["disk_alert"], kv["disk_alert_reason"]), (alert, reason))

    def test_a_dry_run_reads_the_before_values_and_never_exits_four(self):
        self.write_df(90, 3221225472, 50, 21474836480)
        env = {"DISK_HYGIENE_ALERT_MIN_FREE": "4G", "DISK_HYGIENE_ALERT_MAX_USE_PCT": "80"}
        _, kv = self.ok(self.run_script(env=env))
        self.assertEqual((kv["disk_alert"], kv["disk_alert_reason"]), ("low", "both"))
        (self.fake / "df.count").unlink()
        _, kv = self.ok(self.run_script("--apply", env=env))
        self.assertEqual((kv["disk_alert"], kv["disk_alert_reason"]), ("ok", "none"))

    def test_the_alert_defaults_are_5g_free_and_90_percent(self):
        text = SCRIPT.read_text(encoding="utf-8")
        for default in ("DISK_HYGIENE_ALERT_MIN_FREE:-5G}", "DISK_HYGIENE_ALERT_MAX_USE_PCT:-90}",
                        "DISK_HYGIENE_TENANT_STATE_DIRS-/opt/rpg-mmo/deploy/tenant/state}",
                        "DISK_HYGIENE_CONTROL_PLANE_REPOS-}", "DISK_HYGIENE_TEXTFILE:-}"):
            self.assertIn(default, text)
        proc = self.run_script("--apply", env={"DISK_HYGIENE_ALERT_MIN_FREE": "", "DISK_HYGIENE_ALERT_MAX_USE_PCT": ""})
        self.assertEqual(proc.returncode, 4, proc.stdout + proc.stderr)
        _, kv = self.summary(proc)
        self.assertEqual((kv["disk_alert"], kv["disk_alert_reason"]), ("low", "free"))

    def test_an_unreadable_df_makes_the_alert_unknown_and_never_exits_four(self):
        for n in (1, 2):
            (self.fake / f"df{n}.txt").write_text("garbage\n", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_ALERT_MIN_FREE": "5G"})
        _, kv = self.ok(proc)
        self.assertEqual((kv["disk_alert"], kv["disk_alert_reason"]), ("unknown", "unknown"))

    def test_failed_steps_win_over_a_low_disk(self):
        (self.fake / "builder_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_ALERT_MIN_FREE": "5G"})
        self.assertEqual(proc.returncode, 3, proc.stdout + proc.stderr)
        self.assertEqual(self.summary(proc)[1]["disk_alert"], "low")

    def test_a_runner_restart_failure_wins_over_a_low_disk(self):
        self.stale_workspace(self.make_runner("r1", UNIT))
        (self.fake / "start_fail").write_text("", encoding="utf-8")
        proc = self.run_script("--apply", env={"DISK_HYGIENE_ALERT_MIN_FREE": "5G"})
        self.assertEqual(proc.returncode, 1, proc.stdout + proc.stderr)

    def test_the_usage_and_the_env_example_document_exit_four_and_the_new_keys(self):
        usage = self.run_script("--help").stdout
        self.assertIn("4 (--apply only)", usage)
        text = (DEPLOY / "host" / "disk-hygiene.env.example").read_text(encoding="utf-8")
        for line in ("# DISK_HYGIENE_TENANT_STATE_DIRS=/opt/rpg-mmo/deploy/tenant/state\n",
                     "# DISK_HYGIENE_CONTROL_PLANE_REPOS=\n", "# DISK_HYGIENE_ALERT_MIN_FREE=5G\n",
                     "# DISK_HYGIENE_ALERT_MAX_USE_PCT=90\n", "# DISK_HYGIENE_TEXTFILE=\n"):
            self.assertIn(line, text)

    def test_the_service_notifies_on_failure(self):
        text = (DEPLOY / "systemd" / "rpg-disk-hygiene.service").read_text(encoding="utf-8")
        self.assertIn("OnFailure=rpg-notify-failure@%n.service\n", text)

    def metrics(self, path):
        out = {}
        for line in path.read_text(encoding="utf-8").splitlines():
            if line and not line.startswith("#"):
                name, value = line.split()
                out[name] = value
        return out

    def test_an_apply_writes_the_textfile_metrics_atomically(self):
        folder = self.root / "textfile"
        folder.mkdir()
        target = folder / "rpg_disk_hygiene.prom"
        target.write_text("stale 1\n", encoding="utf-8")
        before = int(datetime.datetime.now(datetime.timezone.utc).timestamp())
        _, kv = self.ok(self.run_script("--apply", env={"DISK_HYGIENE_TEXTFILE": posix(target)}))
        self.assertEqual(sorted(p.name for p in folder.iterdir()), ["rpg_disk_hygiene.prom"])
        m = self.metrics(target)
        self.assertNotIn("stale", m)
        self.assertEqual((m["rpg_disk_hygiene_avail_bytes"], m["rpg_disk_hygiene_alert"],
                          m["rpg_disk_hygiene_step_failures"]), ("4831838208", "0", "0"))
        self.assertGreaterEqual(int(m["rpg_disk_hygiene_last_run_timestamp_seconds"]), before)
        self.assertIn("rpg_disk_hygiene_est_free_bytes", m)
        # A temp file in the same directory, then a rename over the target.
        text = SCRIPT.read_text(encoding="utf-8")
        self.assertIn('mktemp "$dir/.rpg_disk_hygiene.XXXXXX"', text)
        self.assertIn('mv -f -- "$tmp" "$TEXTFILE"', text)

    def test_a_low_disk_sets_the_alert_metric(self):
        folder = self.root / "textfile"
        folder.mkdir()
        target = folder / "rpg_disk_hygiene.prom"
        proc = self.run_script("--apply", env={"DISK_HYGIENE_TEXTFILE": posix(target),
                                               "DISK_HYGIENE_ALERT_MIN_FREE": "5G"})
        self.assertEqual(proc.returncode, 4, proc.stdout + proc.stderr)
        self.assertEqual(self.metrics(target)["rpg_disk_hygiene_alert"], "1")

    def test_a_textfile_write_failure_is_a_warning_and_not_fatal(self):
        target = self.root / "no-such-dir" / "rpg_disk_hygiene.prom"
        proc = self.run_script("--apply", env={"DISK_HYGIENE_TEXTFILE": posix(target)})
        self.ok(proc)
        self.assertIn("warning: cannot write the textfile metrics", proc.stderr)
        self.assertFalse(target.exists())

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


# ======================================================================================
# probe_: host/disk-hygiene-probe.sh (read-only probe). One contiguous block; own helpers.
# ======================================================================================
PROBE_SCRIPT = DEPLOY / "host" / "disk-hygiene-probe.sh"
PROBE_INSTALLER = DEPLOY / "host" / "install-disk-hygiene.sh"

PROBE_FAKES = {
    "systemctl": r'''#!/usr/bin/env bash
echo "systemctl|$*" >> "$FAKE_LOG"
[[ $1 == show ]] || exit 1
f="$FAKE_DIR/systemctl_$2.txt"
[[ -e $f ]] || { echo "LoadState=not-found"; exit 0; }
cat "$f"
''',
    "journalctl": r'''#!/usr/bin/env bash
echo "journalctl|$*" >> "$FAKE_LOG"
cat "$FAKE_DIR/journal.txt" 2>/dev/null
exit 0
''',
    "df": r'''#!/usr/bin/env bash
echo "df|$*" >> "$FAKE_LOG"
cat "$FAKE_DIR/df.txt" 2>/dev/null
''',
    # du: answers from <FAKE_DIR>/du_<home basename>.txt; "@L@" stands for the .local argument.
    "du": r'''#!/usr/bin/env bash
echo "du|$*" >> "$FAKE_LOG"
arg="${@: -1}"
home="$(basename "$(dirname "$arg")")"
f="$FAKE_DIR/du_$home.txt"
[[ -e $f ]] || exit 1
sed "s#@L@#$arg#g" "$f"
''',
}

PROBE_DF = ("Filesystem 1-blocks Used Available Capacity Mounted on\n"
            "/dev/fake 50888671232 47174000000 3714671232 93% /\n")
PROBE_TIMER = ("LoadState=loaded\nUnitFileState=enabled\nActiveState=active\n"
               "LastTriggerUSec=Thu 2026-12-25 03:00:00 UTC\n"
               "NextElapseUSecRealtime=Fri 2026-12-26 03:00:00 UTC\n")
PROBE_SERVICE = ("Result=success\nExecMainStatus=0\n"
                 "ExecMainExitTimestamp=Thu 2026-12-25 03:01:10 UTC\nActiveState=inactive\n")
PROBE_SUMMARY = ("disk-hygiene: mode=apply held=0 use_before=93 use_after=88 "
                 "avail_before=3714671232 avail_after=6100000000 step_failures=0")
# size, path relative to .local ("" = the root itself)
PROBE_LOCAL_ROWS = [
    (9000, ""),
    (5000, "share"),
    (4000, "share/pnpm"),
    (3600, "share/containers"),
    (3500, "share/containers/storage"),
    (3000, "share/pnpm/store"),
    (2500, "state/app/logs"),
    (2100, "lib/python3.12"),
    (2000, "lib/python3.12/site-packages"),
    (1200, "share/other"),
    (900, "bin"),
    (600, "share/Trash"),
    (300, "share/docker"),
    (100, "state"),
]


@unittest.skipUnless(BASH, "bash is not available")
class DiskHygieneProbeTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        base = pathlib.Path(self.tmp.name)
        # Everything the probe may look at lives under self.tree; the call log lives outside it
        # so a tree snapshot proves the probe wrote nothing.
        self.tree = base / "tree"
        self.bin = self.tree / "bin"
        self.fake = self.tree / "fake"
        self.units = self.tree / "etc-systemd-system"
        self.sbin = self.tree / "usr-local-sbin"
        self.home_root = self.tree / "home"
        self.root_home = self.tree / "root-home"
        for d in (self.bin, self.fake, self.units, self.sbin, self.home_root, self.root_home):
            d.mkdir(parents=True)
        self.log = base / "calls.log"
        for name, body in PROBE_FAKES.items():
            path = self.bin / name
            path.write_text(body, encoding="utf-8", newline="\n")
            path.chmod(path.stat().st_mode | stat.S_IEXEC | stat.S_IXGRP | stat.S_IXOTH)
        self.probe_write(self.fake / "df.txt", PROBE_DF)

    # ---- helpers --------------------------------------------------------------------
    @staticmethod
    def probe_write(path, text):
        path = pathlib.Path(path)
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8", newline="\n")
        return path

    def probe_install_units(self, script_text="#!/usr/bin/env bash\necho installed\n"):
        self.probe_write(self.units / "rpg-disk-hygiene.service", "[Service]\n")
        self.probe_write(self.units / "rpg-disk-hygiene.timer", "[Timer]\n")
        self.probe_write(self.sbin / "rpg-disk-hygiene", script_text)
        self.probe_write(self.fake / "systemctl_rpg-disk-hygiene.timer.txt", PROBE_TIMER)
        self.probe_write(self.fake / "systemctl_rpg-disk-hygiene.service.txt", PROBE_SERVICE)

    def probe_make_home(self, name, rows=None, base=None):
        """A home with a .local; the fake du answers with rows (default PROBE_LOCAL_ROWS)."""
        home = (base or self.home_root) / name
        (home / ".local" / "share").mkdir(parents=True)
        self.probe_write(home / ".local" / "share" / "secret.txt", "SENTINEL-FILE-CONTENT")
        rows = PROBE_LOCAL_ROWS if rows is None else rows
        self.probe_write(self.fake / f"du_{name}.txt", "".join(
            f"{size}\t@L@{'/' + rel if rel else ''}\n" for size, rel in rows))
        return home

    def probe_run(self, *args, env=None, systemctl=True, journalctl=True, du=True):
        environ = {k: v for k, v in os.environ.items() if not k.startswith("DISK_HYGIENE_")}
        environ.update(
            FAKE_LOG=posix(self.log), FAKE_DIR=posix(self.fake),
            DISK_HYGIENE_PROBE_SYSTEMCTL=posix(self.bin / "systemctl") if systemctl else "no-such-systemctl",
            DISK_HYGIENE_PROBE_JOURNALCTL=posix(self.bin / "journalctl") if journalctl else "no-such-journalctl",
            DISK_HYGIENE_PROBE_DU=posix(self.bin / "du") if du else "no-such-du",
            DISK_HYGIENE_PROBE_DF=posix(self.bin / "df"),
            DISK_HYGIENE_PROBE_UNIT_DIR=posix(self.units),
            DISK_HYGIENE_PROBE_SBIN_DIR=posix(self.sbin),
            DISK_HYGIENE_PROBE_HOME_ROOT=posix(self.home_root),
            DISK_HYGIENE_PROBE_ROOT_HOME=posix(self.root_home),
        )
        environ.update(env or {})
        return subprocess.run([BASH, posix(PROBE_SCRIPT), *args], cwd=self.tree, env=environ,
                              capture_output=True, text=True)

    @staticmethod
    def probe_kv(proc):
        """key=value lines (first occurrence wins) of a probe run."""
        out = {}
        for line in proc.stdout.splitlines():
            if "=" in line and not line.startswith(("row ", "home=", "[")):
                key, _, value = line.partition("=")
                out.setdefault(key, value)
        return out

    @staticmethod
    def probe_rows(proc, home="~1"):
        rows = []
        for line in proc.stdout.splitlines():
            m = re.fullmatch(r"row home=(\S+) size_bytes=(\d+) depth=(\d+) regenerable=(\w+) path=(.*)", line)
            if m and m.group(1) == home:
                rows.append((int(m.group(2)), int(m.group(3)), m.group(4), m.group(5)))
        return rows

    def probe_snapshot(self):
        snap = {}
        for p in sorted(self.tree.rglob("*")):
            rel = p.relative_to(self.tree).as_posix()
            if p.is_dir():
                snap[rel] = ("dir",)
            else:
                st = p.stat()
                snap[rel] = ("file", st.st_size, st.st_mtime_ns, p.read_bytes())
        return snap

    def probe_calls(self):
        if not self.log.exists():
            return []
        return [line.split("|", 1) for line in self.log.read_text(encoding="utf-8").splitlines()]

    # ---- install state ----------------------------------------------------------------
    def test_probe_installed_timer_reports_files_and_systemctl_values(self):
        self.probe_install_units()
        proc = self.probe_run()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        kv = self.probe_kv(proc)
        self.assertEqual(kv["unit_service_file"], "present")
        self.assertEqual(kv["unit_timer_file"], "present")
        self.assertEqual(kv["script_file"], "present")
        self.assertEqual(kv["probe_script_file"], "absent")
        self.assertEqual(kv["timer.LoadState"], "loaded")
        self.assertEqual(kv["timer.UnitFileState"], "enabled")
        self.assertEqual(kv["timer.ActiveState"], "active")
        self.assertEqual(kv["timer.LastTriggerUSec"], "Thu 2026-12-25 03:00:00 UTC")
        self.assertEqual(kv["timer.NextElapseUSecRealtime"], "Fri 2026-12-26 03:00:00 UTC")
        self.assertEqual(kv["service.Result"], "success")
        self.assertEqual(kv["service.ExecMainStatus"], "0")
        self.assertEqual(kv["service.ExecMainExitTimestamp"], "Thu 2026-12-25 03:01:10 UTC")
        self.assertEqual(kv["service.ActiveState"], "inactive")
        shows = [c[1] for c in self.probe_calls() if c[0] == "systemctl"]
        self.assertEqual(shows, [
            "show rpg-disk-hygiene.timer -p LoadState,UnitFileState,ActiveState,LastTriggerUSec,NextElapseUSecRealtime",
            "show rpg-disk-hygiene.service -p Result,ExecMainStatus,ExecMainExitTimestamp,ActiveState"])

    def test_probe_absent_timer_reports_absent_files_and_not_found(self):
        proc = self.probe_run()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        kv = self.probe_kv(proc)
        for key in ("unit_service_file", "unit_timer_file", "script_file", "probe_script_file"):
            self.assertEqual(kv[key], "absent", key)
        self.assertEqual(kv["timer.LoadState"], "not-found")
        self.assertEqual(kv["timer.ActiveState"], "unknown")
        self.assertEqual(kv["service.Result"], "unknown")

    def test_probe_without_systemctl_and_journalctl_prints_unknown_and_exits_0(self):
        self.probe_install_units()
        proc = self.probe_run(systemctl=False, journalctl=False)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        kv = self.probe_kv(proc)
        for key in ("timer.LoadState", "timer.UnitFileState", "timer.ActiveState", "timer.LastTriggerUSec",
                    "timer.NextElapseUSecRealtime", "service.Result", "service.ExecMainStatus",
                    "service.ExecMainExitTimestamp", "service.ActiveState", "last_summary",
                    "last_exit_status", "last_result"):
            self.assertEqual(kv[key], "unknown", key)
        self.assertEqual(kv["unit_timer_file"], "present")

    # ---- sha256 -----------------------------------------------------------------------
    def probe_sha_case(self, installed, source):
        if installed is not None:
            self.probe_write(self.sbin / "rpg-disk-hygiene", installed)
        env = {}
        if source is not None:
            env["DISK_HYGIENE_PROBE_SOURCE"] = posix(self.probe_write(self.tree / "src.sh", source))
        proc = self.probe_run(env=env)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        return self.probe_kv(proc)["script_sha256_vs_source"]

    def test_probe_sha_match_differ_and_unknown(self):
        self.assertEqual(self.probe_sha_case("same\n", "same\n"), "match")
        self.assertEqual(self.probe_sha_case("same\n", "other\n"), "differ")

    def test_probe_sha_unknown_without_source_or_installed_script_or_tool(self):
        self.assertEqual(self.probe_sha_case("same\n", None), "unknown")
        # source given, installed script absent
        (self.sbin / "rpg-disk-hygiene").unlink()
        self.assertEqual(self.probe_sha_case(None, "same\n"), "unknown")
        # sha256sum missing
        self.probe_write(self.sbin / "rpg-disk-hygiene", "same\n")
        src = self.probe_write(self.tree / "src2.sh", "same\n")
        proc = self.probe_run(env={"DISK_HYGIENE_PROBE_SOURCE": posix(src),
                                   "DISK_HYGIENE_PROBE_SHA256SUM": "no-such-sha256sum"})
        self.assertEqual(self.probe_kv(proc)["script_sha256_vs_source"], "unknown")
        self.assertEqual(proc.returncode, 0)

    # ---- last result ------------------------------------------------------------------
    def test_probe_last_summary_is_only_the_newest_summary_line(self):
        self.probe_install_units()
        older = PROBE_SUMMARY.replace("use_after=88", "use_after=77")
        self.probe_write(self.fake / "journal.txt",
                         "Starting rpg-disk-hygiene\nimage /var/lib/docker/overlay2/SECRETPATH removed\n"
                         f"{older}\nFinished\n{PROBE_SUMMARY}\nDeactivated successfully\n")
        proc = self.probe_run()
        kv = self.probe_kv(proc)
        self.assertEqual(kv["last_summary"], PROBE_SUMMARY)
        self.assertEqual(kv["last_exit_status"], "0")
        self.assertEqual(kv["last_result"], "success")
        self.assertNotIn("SECRETPATH", proc.stdout)
        self.assertNotIn("Starting", proc.stdout)
        self.assertEqual([c[1] for c in self.probe_calls() if c[0] == "journalctl"],
                         ["-u rpg-disk-hygiene.service --no-pager -o cat"])

    def test_probe_last_summary_unknown_when_the_journal_has_no_summary(self):
        self.probe_write(self.fake / "journal.txt", "Starting\nFinished\n")
        kv = self.probe_kv(self.probe_run())
        self.assertEqual(kv["last_summary"], "unknown")

    # ---- df ---------------------------------------------------------------------------
    def test_probe_df_reports_avail_bytes_and_use_percent(self):
        proc = self.probe_run()
        kv = self.probe_kv(proc)
        self.assertEqual(kv["df_avail_bytes"], "3714671232")
        self.assertEqual(kv["df_use_pct"], "93")
        self.assertIn(["df", "-P -B1 /"], self.probe_calls())

    def test_probe_df_unreadable_output_is_unknown(self):
        self.probe_write(self.fake / "df.txt", "garbage\n")
        kv = self.probe_kv(self.probe_run())
        self.assertEqual((kv["df_avail_bytes"], kv["df_use_pct"]), ("unknown", "unknown"))

    # ---- .local breakdown ---------------------------------------------------------------
    def test_probe_local_rows_are_sorted_by_size_with_depth_and_regenerable_marks(self):
        self.probe_make_home("alice")
        proc = self.probe_run()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("home=~1 state=ok total_bytes=9000", proc.stdout)
        rows = self.probe_rows(proc)
        expected = [
            (5000, 2, "no", "share"),
            (4000, 2, "yes", "share/pnpm"),
            (3600, 2, "no", "share/containers"),
            (3500, 3, "docker", "share/containers/storage"),
            (3000, 3, "yes", "share/pnpm/store"),
            (2500, 3, "yes", "state/app/logs"),
            (2100, 2, "no", "lib/python3.12"),
            (2000, 3, "yes", "lib/python3.12/site-packages"),
            (1200, 3, "no", "share/other"),
            (900, 1, "no", "bin"),
            (600, 3, "yes", "share/Trash"),
            (300, 3, "docker", "share/docker"),
            (100, 1, "no", "state"),
        ]
        # depth is the number of path components under .local
        expected = [(s, p.count("/") + 1, r, p) for s, _, r, p in expected]
        self.assertEqual(rows, expected)
        self.assertEqual([r[0] for r in rows], sorted((r[0] for r in rows), reverse=True))
        self.assertIn(["du", f"-x -B1 --max-depth=3 {posix(self.home_root / 'alice' / '.local')}"],
                      self.probe_calls())

    def test_probe_top_limits_the_rows_per_home(self):
        self.probe_make_home("alice")
        self.probe_make_home("bob")
        proc = self.probe_run(env={"DISK_HYGIENE_PROBE_TOP": "3"})
        self.assertEqual([r[3] for r in self.probe_rows(proc, "~1")],
                         ["share", "share/pnpm", "share/containers"])
        self.assertEqual(len(self.probe_rows(proc, "~2")), 3)
        self.assertEqual(self.probe_kv(proc)["top"], "3")

    def test_probe_homes_are_labels_never_paths_or_names(self):
        self.probe_make_home("alice")
        self.probe_make_home("bob")
        self.probe_make_home("rootuser", base=self.tree)
        proc = self.probe_run(env={"DISK_HYGIENE_PROBE_ROOT_HOME": posix(self.tree / "rootuser")})
        self.assertEqual(proc.returncode, 0, proc.stderr)
        for label in ("~1", "~2", "~3"):
            self.assertIn(f"home={label} state=ok", proc.stdout)
        for secret in ("alice", "bob", "rootuser", self.tmp.name, posix(self.tree), "tree"):
            self.assertNotIn(secret, proc.stdout + proc.stderr)
        # default order: /home entries sorted by name, then the root user's home
        calls = [c[1] for c in self.probe_calls() if c[0] == "du"]
        self.assertEqual([pathlib.PurePosixPath(c.split()[-1]).parent.name for c in calls],
                         ["alice", "bob", "rootuser"])

    def test_probe_explicit_homes_override_the_default_list(self):
        self.probe_make_home("alice")
        self.probe_make_home("bob")
        proc = self.probe_run(env={"DISK_HYGIENE_PROBE_HOMES": posix(self.home_root / "bob")})
        self.assertIn("home=~1 state=ok", proc.stdout)
        self.assertNotIn("home=~2", proc.stdout)
        self.assertEqual([c for c in self.probe_calls() if c[0] == "du"][0][1].split()[-1],
                         posix(self.home_root / "bob" / ".local"))

    def test_probe_absent_and_unreadable_local_print_state_not_failure(self):
        (self.home_root / "nolocal").mkdir()
        self.probe_make_home("nodu")
        (self.fake / "du_nodu.txt").unlink()            # du prints nothing and fails
        (self.home_root / "filelocal").mkdir()
        self.probe_write(self.home_root / "filelocal" / ".local", "not a directory")
        proc = self.probe_run()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        # sorted: filelocal ~1, nodu ~2, nolocal ~3, root home (no .local) ~4
        self.assertIn("home=~1 state=unknown", proc.stdout)
        self.assertIn("home=~2 state=unknown", proc.stdout)
        self.assertIn("home=~3 state=absent", proc.stdout)
        self.assertIn("home=~4 state=absent", proc.stdout)
        self.assertEqual(self.probe_rows(proc, "~2"), [])

    def test_probe_missing_du_command_prints_unknown(self):
        self.probe_make_home("alice")
        proc = self.probe_run(du=False)
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("home=~1 state=unknown", proc.stdout)

    def test_probe_control_characters_in_names_cannot_forge_lines(self):
        self.probe_make_home("alice", rows=[(10, ""), (5, "share/evil\rrow home=~9 size_bytes=1")])
        proc = self.probe_run()
        self.assertIn("share/evil?row home=~9 size_bytes=1", proc.stdout)
        self.assertEqual(len(self.probe_rows(proc, "~9")), 0)

    # ---- read-only guarantees -----------------------------------------------------------
    def test_probe_changes_nothing_and_only_du_reads_the_local_tree(self):
        self.probe_install_units()
        self.probe_make_home("alice")
        self.probe_write(self.fake / "journal.txt", PROBE_SUMMARY + "\n")
        src = self.probe_write(self.tree / "src.sh", "x\n")
        before = self.probe_snapshot()
        proc = self.probe_run(env={"DISK_HYGIENE_PROBE_SOURCE": posix(src)})
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertEqual(self.probe_snapshot(), before)
        # no file contents in the output
        self.assertNotIn("SENTINEL-FILE-CONTENT", proc.stdout + proc.stderr)
        kinds = {c[0] for c in self.probe_calls()}
        self.assertLessEqual(kinds, {"systemctl", "journalctl", "df", "du"})
        # the .local tree is only ever handed to du
        for kind, args in self.probe_calls():
            if kind != "du":
                self.assertNotIn(".local", args)
        # no lock, no hold file, no docker
        self.assertNotIn("flock", proc.stdout)
        self.assertEqual([c for c in self.probe_calls() if c[0] in ("docker", "flock")], [])

    def test_probe_source_has_no_write_or_delete_commands(self):
        text = PROBE_SCRIPT.read_text(encoding="utf-8")
        code = "\n".join(l for l in text.splitlines() if not l.lstrip().startswith("#"))
        for forbidden in (r"\brm\b", r"\bmv\b", r"\btruncate\b", r"\btee\b", r"\bmkdir\b", r"\btouch\b",
                          r"\bflock\b", r"\bsudo\b", r"\bdocker\s+(rm|system|image|builder|volume|container)\b", r"\bsystemctl\s+(start|stop|restart|enable|disable)"):
            self.assertIsNone(re.search(forbidden, code), forbidden)
        # no redirection into a file (only /dev/null and fd duplication)
        for m in re.finditer(r">>?\s*([^\s&|;)]+)", code):
            self.assertIn(m.group(1), ("/dev/null", "&2"), m.group(0))

    # ---- usage ------------------------------------------------------------------------
    def test_probe_usage_errors_exit_2_and_help_exits_0(self):
        self.assertEqual(self.probe_run("--bogus").returncode, 2)
        self.assertEqual(self.probe_run(env={"DISK_HYGIENE_PROBE_TOP": "many"}).returncode, 2)
        proc = self.probe_run("--help")
        self.assertEqual(proc.returncode, 0)
        self.assertIn("Usage: rpg-disk-hygiene-probe", proc.stdout)

    # ---- installer ----------------------------------------------------------------------
    def probe_installer_run(self, *args):
        tree = pathlib.Path(self.tmp.name) / "deploy"
        (tree / "host").mkdir(parents=True, exist_ok=True)
        (tree / "systemd").mkdir(exist_ok=True)
        for src, dst in ((PROBE_INSTALLER, tree / "host" / "install-disk-hygiene.sh"),
                         (PROBE_SCRIPT, tree / "host" / "disk-hygiene-probe.sh"),
                         (DEPLOY / "host" / "disk-hygiene.sh", tree / "host" / "disk-hygiene.sh"),
                         (DEPLOY / "host" / "disk-hygiene.env.example", tree / "host" / "disk-hygiene.env.example"),
                         (DEPLOY / "host" / "rpg-host-maint", tree / "host" / "rpg-host-maint"),
                         (DEPLOY / "host" / "host-maint.env.example", tree / "host" / "host-maint.env.example"),
                         (DEPLOY / "systemd" / "rpg-disk-hygiene.service", tree / "systemd" / "rpg-disk-hygiene.service"),
                         (DEPLOY / "systemd" / "rpg-disk-hygiene.timer", tree / "systemd" / "rpg-disk-hygiene.timer"),
                         (DEPLOY / "systemd" / "rpg-notify-failure@.service",
                          tree / "systemd" / "rpg-notify-failure@.service")):
            shutil.copy(src, dst)
        root = pathlib.Path(self.tmp.name) / "inst-root"
        root.mkdir(exist_ok=True)
        proc = subprocess.run(
            [BASH, posix(tree / "host" / "install-disk-hygiene.sh"), "--root", posix(root),
             "--no-docker-log-caps", *args], capture_output=True, text=True, timeout=60)
        return proc, root

    def test_probe_installer_installs_the_probe_next_to_the_script(self):
        proc, root = self.probe_installer_run()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("probe: installed", proc.stdout)
        dst = root / "usr" / "local" / "sbin" / "rpg-disk-hygiene-probe"
        self.assertEqual(dst.read_bytes(), PROBE_SCRIPT.read_bytes())
        if os.name == "posix":
            self.assertEqual(dst.stat().st_mode & 0o777, 0o755)
        again, _ = self.probe_installer_run()
        self.assertIn("probe: unchanged", again.stdout)

    def test_probe_installer_dry_run_writes_nothing(self):
        proc, root = self.probe_installer_run("--dry-run")
        self.assertEqual(proc.returncode, 0, proc.stderr)
        self.assertIn("probe: would be installed (dry run)", proc.stdout)
        self.assertEqual(list(root.rglob("*")), [])


if __name__ == "__main__":
    unittest.main()
