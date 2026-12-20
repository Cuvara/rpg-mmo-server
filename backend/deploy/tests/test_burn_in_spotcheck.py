"""Offline spot-check contract. No daemon, credentials, network or restore tools."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / "host/burn-in-restore-spotcheck.sh"
BASH = shutil.which("bash")

FAKE = r'''import json, os, pathlib, sys
root = pathlib.Path(os.environ['FAKE_ROOT'])
args = sys.argv[1:]
kind = pathlib.Path(sys.argv[0]).name
with (root / 'calls').open('a') as f:
    f.write(json.dumps([kind, *args]) + '\n')
mode = os.environ.get('FAKE_MODE', '')
if kind == 'offsite':
    assert '--yes' not in args
    print('s3://private-bucket SECRET 192.0.2.1', file=sys.stderr)
    if mode == 'fetch_fail': sys.exit(1)
    dest = pathlib.Path(args[args.index('--dir') + 1])
    sid = '20261217T000000Z'
    (dest / 'manifest.txt').write_text('set_id=' + sid + '\n')
    for name in ('meta-' + sid + '.dump', 'gamestate-' + sid + '.dump', 'redis-' + sid + '.rdb'):
        if mode == 'missing_redis' and name.startswith('redis'): continue
        (dest / name).write_bytes(b'synthetic archive')
    sys.exit(0)
if args[:2] == ['network', 'create']:
    (root / args[-1]).write_text(args[args.index('--label') + 1].split('=', 1)[1])
elif args[0] == 'create':
    name = args[args.index('--name') + 1]
    (root / name).write_text(args[args.index('--label') + 1].split('=', 1)[1])
elif args[0] == 'inspect' or args[:2] == ['network', 'inspect']:
    file = root / args[-1]
    if not file.exists(): sys.exit(1)
    print('foreign-run' if mode == 'foreign_label' else file.read_text())
elif args[0] == 'rm' or args[:2] == ['network', 'rm']:
    if mode == 'cleanup_fail': sys.exit(1)
    (root / args[-1]).unlink()
elif args[0] == 'exec':
    if 'pg_restore' in args:
        sys.stdin.buffer.read()
        if mode == 'restore_fail': sys.exit(1)
    elif 'psql' in args:
        print('0' if mode == 'empty_tables' and 'pg_tables' in args[-1] else '3')
    elif 'redis-cli' in args:
        print('PONG' if args[-1] == 'PING' else '5')
'''


@unittest.skipUnless(BASH and os.name == "posix", "run with Linux/WSL Python and Bash")
class SpotcheckTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.fake = self.root / "fake"
        self.fake.mkdir()
        self.bin = self.root / "bin"
        self.bin.mkdir()
        for name in ("docker", "offsite"):
            file = self.bin / name
            file.write_text("#!" + sys.executable + "\n" + FAKE)
            file.chmod(0o755)
        (self.bin / "python3").symlink_to(sys.executable)
        self.identity = self.root / "identity"
        self.identity.write_text("synthetic identity")
        self.dumps = self.root / "decrypted"
        self.results = self.root / "results"
        self.env = dict(os.environ, FAKE_ROOT=str(self.fake),
                        PATH=str(self.bin) + os.pathsep + os.environ["PATH"],
                        BURN_IN_DOCKER_CMD=str(self.bin / "docker"),
                        BURN_IN_OFFSITE_RESTORE_CMD=str(self.bin / "offsite"),
                        BURN_IN_SPOTCHECK_DIR=str(self.results),
                        # Live target selectors must have no influence on direct Docker exec.
                        META_CONTAINER="rpg-postgres", GAME_CONTAINER="rpg-postgres-game",
                        REDIS_CONTAINER="rpg-redis", PGHOST="192.0.2.1",
                        BACKUP_KUBE_CONTEXT="live", DB_CONNECTION_MODE="host")

    def run_script(self, *extra, mode=""):
        return subprocess.run([BASH, str(SCRIPT), "--identity", str(self.identity),
                               "--dir", str(self.dumps), *extra],
                              env=dict(self.env, FAKE_MODE=mode), text=True,
                              capture_output=True, timeout=20)

    def calls(self):
        file = self.fake / "calls"
        return [json.loads(line) for line in file.read_text().splitlines()] if file.exists() else []

    def result(self):
        files = list(self.results.glob("spotcheck-*.json"))
        self.assertEqual(len(files), 1)
        return json.loads(files[0].read_text())

    def assert_clean(self):
        self.assertEqual(list(self.fake.glob("rpgbi-spot-*")), [])
        self.assertFalse(self.dumps.exists())

    def test_success_json_and_counts_only(self):
        proc = self.run_script()
        self.assertEqual(proc.returncode, 0, proc.stderr)
        result = self.result()
        self.assertEqual(result["schema"], "rpg-burn-in-spotcheck/1")
        self.assertEqual(result["result"], "PASS")
        self.assertEqual(result["set_id"], "20261217T000000Z")
        self.assertLessEqual(result["started_at"], result["finished_at"])
        self.assertEqual(set(result["durations"]), {"total_seconds", "fetch_seconds", "restore_seconds"})
        checks = {x["name"]: x for x in result["checks"]}
        for name in ("meta_tables", "game_tables", "meta_users_rows", "game_player_states_rows",
                     "game_schema_migrations_rows", "redis_dbsize"):
            self.assertEqual(checks[name]["result"], "PASS")
            self.assertIsInstance(checks[name]["value"], int)
        for secret in ("SECRET", "s3://", "192.0.2.1", "synthetic identity"):
            self.assertNotIn(secret, proc.stdout + proc.stderr + json.dumps(result))
        self.assertTrue(Path(proc.stdout.strip()).is_file())
        self.assert_clean()

    def test_no_yes_live_targets_or_published_ports(self):
        self.assertEqual(self.run_script().returncode, 0)
        calls = self.calls()
        offsite = [x for x in calls if x[0] == "offsite"]
        self.assertEqual(len(offsite), 1)
        self.assertEqual(offsite[0][1:3], ["--set", "latest"])
        for call in calls:
            self.assertNotIn("--yes", call)
            self.assertNotIn("-p", call)
            self.assertNotIn("--publish", call)
            for target in ("rpg-postgres", "rpg-postgres-game", "rpg-redis", "live", "192.0.2.1"):
                self.assertNotIn(target, call)
        created = [x[x.index("--name") + 1] for x in calls if x[1] == "create"]
        removed = [x[-1] for x in calls if x[1] == "rm"]
        self.assertEqual(len(created), 3)
        self.assertEqual(set(created), set(removed))
        self.assertTrue(all(x.startswith("rpgbi-spot-") for x in created))
        networks = [x for x in calls if x[1:3] == ["network", "create"]]
        self.assertEqual(len(networks), 1)
        self.assertIn("--internal", networks[0])

    def test_redis_loads_copied_dump_with_aof_off(self):
        self.assertEqual(self.run_script().returncode, 0)
        calls = self.calls()
        create = next(x for x in calls if x[1] == "create" and "redis-server" in x)
        self.assertIn("--user", create)
        self.assertEqual(create[-6:], ["--appendonly", "no", "--dir", "/tmp", "--dbfilename", "spotcheck.rdb"])
        cp_index = next(i for i,x in enumerate(calls) if x[1] == "cp")
        self.assertTrue(calls[cp_index][-1].endswith(":/tmp/spotcheck.rdb"))
        self.assertEqual(calls[cp_index + 1][1], "start")

    def test_restore_failure_still_cleans(self):
        self.assertNotEqual(self.run_script(mode="restore_fail").returncode, 0)
        self.assertEqual(self.result()["result"], "FAIL")
        self.assert_clean()

    def test_fetch_failure_is_redacted_and_cleans(self):
        proc = self.run_script(mode="fetch_fail")
        self.assertNotEqual(proc.returncode, 0)
        self.assertNotIn("SECRET", proc.stdout + proc.stderr)
        self.assertEqual(self.result()["result"], "FAIL")
        self.assert_clean()

    def test_zero_tables_fails_and_cleans(self):
        self.assertNotEqual(self.run_script(mode="empty_tables").returncode, 0)
        self.assertEqual(self.result()["result"], "FAIL")
        self.assert_clean()

    def test_missing_redis_fails_before_creating_targets(self):
        self.assertNotEqual(self.run_script(mode="missing_redis").returncode, 0)
        self.assertEqual(self.result()["result"], "FAIL")
        self.assertFalse(any(x[0] == "docker" for x in self.calls()))
        self.assert_clean()

    def test_keep_preserves_only_decrypted_directory(self):
        self.assertEqual(self.run_script("--keep").returncode, 0)
        self.assertTrue(self.dumps.is_dir())
        self.assertEqual(list(self.fake.glob("rpgbi-spot-*")), [])

    def test_dry_run_executes_nothing(self):
        proc = self.run_script("--dry-run")
        self.assertEqual(proc.returncode, 0)
        self.assertEqual(self.calls(), [])
        self.assertFalse(self.dumps.exists())
        self.assertFalse(self.results.exists())

    def test_existing_directory_is_untouched(self):
        self.dumps.mkdir()
        sentinel = self.dumps / "keep"
        sentinel.write_text("untouched")
        self.assertEqual(self.run_script().returncode, 2)
        self.assertEqual(sentinel.read_text(), "untouched")
        self.assertEqual(self.calls(), [])

    def test_foreign_label_is_not_removed(self):
        self.assertNotEqual(self.run_script(mode="foreign_label").returncode, 0)
        self.assertEqual(self.result()["result"], "FAIL")
        self.assertFalse(any(x[1] == "rm" or x[1:3] == ["network", "rm"] for x in self.calls()))

    def test_cleanup_failure_changes_verdict(self):
        self.assertNotEqual(self.run_script(mode="cleanup_fail").returncode, 0)
        result = self.result()
        self.assertEqual(result["result"], "FAIL")
        self.assertEqual(result["checks"][-1]["name"], "cleanup")
        self.assertEqual(result["checks"][-1]["result"], "FAIL")


if __name__ == "__main__":
    unittest.main()
