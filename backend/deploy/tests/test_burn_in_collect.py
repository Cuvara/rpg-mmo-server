"""Offline collector contract; run on Linux (Python fcntl is required by the VM script)."""
import json
import copy
import os
import pathlib
import subprocess
import tempfile
import unittest

from test_cd_deploy import BASH, DEPLOY, posix

SCRIPT = DEPLOY / 'host' / 'burn-in-collect.sh'
FAKES = {
    'docker': '''#!/usr/bin/env bash
echo "$*" >> "$FAKE_DIR/docker.calls"
[[ -e $FAKE_DIR/docker_fail ]] && exit 1
case "$1" in
  ps) cat "$FAKE_DIR/ids" ;;
  inspect)
    cat "$FAKE_DIR/inspect.json"
    if [[ -e $FAKE_DIR/inspect_partial_once ]]; then
      rm "$FAKE_DIR/inspect_partial_once"
      head -n1 "$FAKE_DIR/ids" > "$FAKE_DIR/ids.next"
      mv "$FAKE_DIR/ids.next" "$FAKE_DIR/ids"
      echo 'private inspect error https://192.0.2.55' >&2
      exit 1
    fi
    [[ -e $FAKE_DIR/inspect_fail ]] && exit 1
    exit 0 ;;
esac
''',
    'systemctl': '''#!/usr/bin/env bash
unit="${@: -1}"
if [[ $unit == missing.service ]]; then
  echo LoadState=not-found
  exit 1
fi
if [[ -e $FAKE_DIR/unit_timezone ]]; then
  date '+ExecMainExitTimestamp=%a %Y-%m-%d %H:%M:%S %Z' -d '2026-12-17 02:03:04 UTC'
else
  cat "$FAKE_DIR/unit"
fi
''',
    'curl': '''#!/usr/bin/env bash
[[ -e $FAKE_DIR/probe_fail ]] && exit 22
case "${@: -1}" in
  */targets) cat "$FAKE_DIR/targets.json" ;;
  */alerts) cat "$FAKE_DIR/alerts.json" ;;
esac
exit 0
''',
    'df': '''#!/usr/bin/env bash
echo 'Filesystem 1024-blocks Used Available Capacity Mounted on'
echo '192.0.2.55:/private 100 40 60 40% /'
''',
}


@unittest.skipUnless(BASH and os.name == 'posix', 'collector requires Linux Python fcntl; use WSL on Windows')
class CollectorTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)
        self.fake = self.root / 'fake'
        self.fake.mkdir()
        self.proc = self.root / 'proc'
        (self.proc / 'sys/kernel/random').mkdir(parents=True)
        (self.proc / 'sys/kernel/random/boot_id').write_text('12345678-abcd-1234-abcd-123456789abc\n')
        (self.proc / 'uptime').write_text('1234.56 700.10\n')
        (self.proc / 'meminfo').write_text('MemTotal: 1000 kB\nMemAvailable: 650 kB\n')
        for cmd, text in FAKES.items():
            target = self.fake / cmd
            target.write_text(text, newline='\n')
            target.chmod(0o755)
        self.log = self.root / 'snapshots.jsonl'
        self.env = dict(os.environ, FAKE_DIR=posix(self.fake), BURN_IN_PROC_DIR=posix(self.proc),
                        BURN_IN_LOG=posix(self.log), BURN_IN_ID='test-burn-in',
                        BURN_IN_NOW='2026-12-17T04:00:00Z',
                        BURN_IN_UNITS='backup.service missing.service')
        for cmd in FAKES:
            self.env['BURN_IN_' + cmd.upper() + '_CMD'] = posix(self.fake / cmd)
        (self.fake / 'ids').write_text('a' * 64 + '\n')
        self.inspected = [{
            'Id': 'a' * 64, 'Name': '/pilot-server', 'RestartCount': 3,
            'Config': {'Labels': {'com.docker.compose.project': 'pilot', 'secret': 'https://192.0.2.10'}},
            'Args': ['private-token'], 'NetworkSettings': {'IPAddress': '192.0.2.10'},
            'State': {'Status': 'running', 'Health': {'Status': 'healthy'}, 'ExitCode': 0,
                      'OOMKilled': False, 'StartedAt': '2026-12-17T01:02:03.123456789Z',
                      'FinishedAt': '0001-01-01T00:00:00Z'},
        }]
        self.write_inspect()
        (self.fake / 'unit').write_text('LoadState=loaded\nActiveState=inactive\nResult=success\n'
                                      'ExecMainStatus=0\nExecMainExitTimestamp=Thu 2026-12-17 02:03:04 UTC\n')
        (self.fake / 'targets.json').write_text(json.dumps({'status': 'success', 'data': {'activeTargets': [
            {'health': 'up', 'scrapeUrl': 'http://192.0.2.10'}, {'health': 'down'}]}}))
        (self.fake / 'alerts.json').write_text(json.dumps({'status': 'success', 'data': {'alerts': [
            {'state': 'firing', 'labels': {'alertname': 'Zulu', 'instance': '192.0.2.10'}},
            {'state': 'firing', 'labels': {'alertname': 'Alpha'}},
            {'state': 'pending', 'labels': {'alertname': 'Pending'}}]}}))

    def write_inspect(self):
        (self.fake / 'inspect.json').write_text(json.dumps(self.inspected))

    def run_collector(self, **env):
        return subprocess.run([BASH, posix(SCRIPT)], env=dict(self.env, **env),
                              capture_output=True, text=True, timeout=60)

    def snapshot(self):
        result = self.run_collector()
        self.assertEqual(result.returncode, 0, result.stderr)
        lines = self.log.read_text().splitlines()
        self.assertEqual(len(lines), 1)
        return json.loads(lines[0])

    def test_snapshot_fields_and_single_inspect(self):
        s = self.snapshot()
        self.assertEqual(s['schema'], 'rpg-burn-in/1')
        self.assertEqual(s['ts'], '2026-12-17T04:00:00Z')
        self.assertEqual(s['burn_in_id'], 'test-burn-in')
        self.assertEqual(s['host'], {'boot_id': '12345678-abcd-1234-abcd-123456789abc',
                                   'uptime_s': 1234, 'disk_root_pct': 40,
                                   'disk_docker_pct': 40 if pathlib.Path('/var/lib/docker').exists() else None,
                                   'mem_avail_pct': 65})
        self.assertEqual(s['containers'], [{'name': 'pilot-server', 'id': 'a' * 12, 'project': 'pilot',
            'state': 'running', 'health': 'healthy', 'restart_count': 3,
            'started_at': '2026-12-17T01:02:03Z', 'finished_at': None, 'exit_code': 0, 'oom_killed': False}])
        self.assertEqual(s['timers'][0]['last_exit_ts'], '2026-12-17T02:03:04Z')
        self.assertEqual(s['probes'], {'nakama_health': 'ok', 'prometheus': {
            'targets_up': 1, 'targets_down': 1, 'alerts_firing': 2, 'alerts_firing_names': ['Alpha', 'Zulu']}})
        self.assertEqual(s['collector'], {'version': '1', 'errors': []})
        self.assertEqual(len(s['deploy_hold']), 2)
        for hold in s['deploy_hold']:
            self.assertEqual(hold['present'], pathlib.Path(hold['path']).exists())
        calls = (self.fake / 'docker.calls').read_text().splitlines()
        self.assertEqual(len([c for c in calls if c.startswith('inspect ')]), 1)

    def test_two_runs_append_two_lines(self):
        for _ in range(2):
            self.assertEqual(self.run_collector().returncode, 0)
        self.assertEqual(len([json.loads(line) for line in self.log.read_text().splitlines()]), 2)

    def test_probe_failure_still_appends(self):
        (self.fake / 'probe_fail').touch()
        s = self.snapshot()
        self.assertEqual(s['probes']['nakama_health'], 'fail')
        self.assertEqual(s['probes']['prometheus'], {'targets_up': None, 'targets_down': None,
            'alerts_firing': None, 'alerts_firing_names': None, 'error': 'unavailable'})
        self.assertIn('nakama_health', s['collector']['errors'])
        self.assertIn('prometheus_targets', s['collector']['errors'])

    def test_missing_unit_is_not_an_error(self):
        s = self.snapshot()
        self.assertEqual(s['timers'][1]['load_state'], 'not-found')
        self.assertIsNone(s['timers'][1]['last_exit_ts'])
        self.assertNotIn('systemctl_show', s['collector']['errors'])

    def test_unwritable_log_fails(self):
        # A directory destination fails even when tests run as root.
        self.log.mkdir()
        result = self.run_collector()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('log_unwritable', result.stderr)

    def test_names_cannot_leak_urls_or_addresses(self):
        other = copy.deepcopy(self.inspected[0])
        other.update(Id='b' * 64, Name='/healthy-container')
        self.inspected.append(other)
        (self.fake / 'ids').write_text('a' * 64 + '\n' + 'b' * 64 + '\n')
        self.inspected[0]['Name'] = '/192.0.2.55'
        self.inspected[0]['Config']['Labels']['com.docker.compose.project'] = 'https://private.invalid'
        self.write_inspect()
        s = self.snapshot()
        self.assertEqual([c['name'] for c in s['containers']], ['redacted-' + 'a' * 12, 'healthy-container'])
        self.assertEqual(s['containers'][0]['restart_count'], 3)
        self.assertEqual(s['containers'][0]['started_at'], '2026-12-17T01:02:03Z')
        self.assertEqual(s['collector']['errors'], ['container_name_redacted'])
        text = self.log.read_text()
        self.assertNotIn('://', text)
        self.assertNotRegex(text, r'\d+\.\d+\.\d+\.\d+')
        self.assertNotIn('private-token', text)

    def test_redacted_name_stays_stable_across_snapshots(self):
        self.inspected[0]['Name'] = '/192.0.2.55'
        for restart_count in (3, 4):
            self.inspected[0]['RestartCount'] = restart_count
            self.write_inspect()
            result = self.run_collector()
            self.assertEqual(result.returncode, 0, result.stderr)
        rows = [json.loads(line) for line in self.log.read_text().splitlines()]
        self.assertEqual([r['containers'][0]['name'] for r in rows], ['redacted-' + 'a' * 12] * 2)
        self.assertEqual([r['containers'][0]['restart_count'] for r in rows], [3, 4])

    def test_empty_nakama_url_skips_probe(self):
        self.env['BURN_IN_NAKAMA_URL'] = ''
        self.assertEqual(self.snapshot()['probes']['nakama_health'], 'skipped')

    def test_docker_failure_still_appends(self):
        (self.fake / 'docker_fail').touch()
        s = self.snapshot()
        self.assertEqual(s['containers'], [])
        self.assertIn('docker_ps', s['collector']['errors'])

    def test_partial_inspect_retries_with_fresh_container_list(self):
        (self.fake / 'ids').write_text('a' * 64 + '\n' + 'b' * 64 + '\n')
        (self.fake / 'inspect_partial_once').touch()
        s = self.snapshot()
        self.assertEqual(len(s['containers']), 1)
        self.assertEqual(s['containers'][0]['id'], 'a' * 12)
        self.assertEqual(s['collector']['errors'], [])
        self.assertEqual((self.fake / 'docker.calls').read_text().splitlines(), [
            'ps -aq', 'inspect ' + 'a' * 64 + ' ' + 'b' * 64,
            'ps -aq', 'inspect ' + 'a' * 64])
        self.assertNotIn('private inspect error', self.log.read_text())

    def test_persistent_inspect_failure_is_marked_after_one_retry(self):
        (self.fake / 'inspect_fail').touch()
        s = self.snapshot()
        self.assertEqual(s['containers'], [])
        self.assertEqual(s['collector']['errors'], ['docker_inspect'])
        calls = (self.fake / 'docker.calls').read_text().splitlines()
        self.assertEqual(sum(c.startswith('inspect ') for c in calls), 2)

    def test_systemd_timestamps_are_utc_on_non_utc_host(self):
        (self.fake / 'unit_timezone').touch()
        self.env.update(TZ='Asia/Bangkok', LC_ALL='C')
        self.assertEqual(self.snapshot()['timers'][0]['last_exit_ts'], '2026-12-17T02:03:04Z')

    def test_malformed_probe_data_still_appends(self):
        (self.fake / 'alerts.json').write_text('not json https://192.0.2.55')
        self.assertIn('prometheus_alerts', self.snapshot()['collector']['errors'])

    def test_no_containers_needs_no_inspect(self):
        (self.fake / 'ids').write_text('')
        self.assertEqual(self.snapshot()['containers'], [])
        self.assertEqual((self.fake / 'docker.calls').read_text().splitlines(), ['ps -aq'])

    def test_exited_and_non_compose_containers_are_included(self):
        stopped = copy.deepcopy(self.inspected[0])
        stopped.update(Id='b' * 64, Name='/stopped-job', Config={'Labels': None})
        stopped['State'].update(Status='exited', Health=None, ExitCode=137, OOMKilled=True,
                                FinishedAt='2026-12-17T03:00:00Z')
        self.inspected.append(stopped)
        (self.fake / 'ids').write_text('a' * 64 + '\n' + 'b' * 64 + '\n')
        self.write_inspect()
        stopped_row = self.snapshot()['containers'][1]
        self.assertEqual(stopped_row['state'], 'exited')
        self.assertEqual(stopped_row['exit_code'], 137)
        self.assertTrue(stopped_row['oom_killed'])
        self.assertIsNone(stopped_row['project'])
        self.assertIsNone(stopped_row['health'])
        self.assertEqual(stopped_row['finished_at'], '2026-12-17T03:00:00Z')

    def test_concurrent_runs_append_complete_lines(self):
        children = [subprocess.Popen([BASH, posix(SCRIPT)], env=self.env,
                                     stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                    for _ in range(4)]
        try:
            for child in children:
                _, stderr = child.communicate(timeout=60)
                self.assertEqual(child.returncode, 0, stderr)
        finally:
            for child in children:
                if child.poll() is None:
                    child.kill()
                    child.communicate()
        rows = [json.loads(line) for line in self.log.read_text().splitlines()]
        self.assertEqual(len(rows), 4)
        self.assertTrue(all(row['schema'] == 'rpg-burn-in/1' for row in rows))


if __name__ == '__main__':
    unittest.main()
