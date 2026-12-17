#!/usr/bin/env bash
# Counts-only evidence; Python 3 builds JSON and uses fcntl.flock (no jq/flock CLI).
# Other commands: docker, curl, systemctl, df. EnvironmentFile is loaded by systemd,
# never sourced here. Raw command output and exception text never enter the log.
set -euo pipefail
exec python3 - <<'PY'
import datetime as dt
import fcntl
import json
import os
import pathlib
import re
import subprocess
import sys

errors = []
def error(code):
    if code not in errors:
        errors.append(code)

def run(command, *args, missing_unit=False, env=None):
    try:
        p = subprocess.run([command, *args], capture_output=True, text=True, timeout=20, env=env)
        if p.returncode == 0 or (missing_unit and 'LoadState=not-found' in p.stdout.splitlines()):
            return p.stdout
    except (OSError, subprocess.SubprocessError, UnicodeError):
        pass
    return None

def name(value):
    # Explicit allowlist: even name fields cannot carry addresses, URLs or free text.
    if (isinstance(value, str) and re.fullmatch(r'[A-Za-z0-9_.-]{1,160}', value)
            and not re.search(r'\d+\.\d+\.\d+\.\d+', value)):
        return value
    return None

def integer(value):
    try:
        return int(value)
    except (TypeError, ValueError, OverflowError):
        return None

def timestamp(value):
    if not value or not isinstance(value, str) or value.startswith('0001-'):
        return None
    try:
        # Docker uses nanoseconds, systemd uses 'Thu 2026-12-17 ... UTC'.
        if re.match(r'^[A-Z][a-z]{2} ', value):
            parsed = dt.datetime.strptime(value, '%a %Y-%m-%d %H:%M:%S %Z').replace(tzinfo=dt.timezone.utc)
        else:
            parsed = dt.datetime.fromisoformat(value.replace('Z', '+00:00'))
        if parsed.tzinfo is None:
            return None
        return parsed.astimezone(dt.timezone.utc).isoformat(timespec='seconds').replace('+00:00', 'Z')
    except (ValueError, TypeError):
        return None

def read_proc(relative):
    try:
        return (pathlib.Path(os.getenv('BURN_IN_PROC_DIR', '/proc')) / relative).read_text().strip()
    except (OSError, UnicodeError):
        error('proc_read')
        return ''

def disk(path):
    out = run(os.getenv('BURN_IN_DF_CMD', 'df'), '-P', path)
    if out:
        rows = out.splitlines()
        if len(rows) > 1:
            fields = rows[-1].split()
            if len(fields) >= 5 and re.fullmatch(r'\d+%', fields[4]):
                return int(fields[4][:-1])
    error('disk_read')
    return None

boot = read_proc('sys/kernel/random/boot_id')
boot = boot if re.fullmatch(r'[0-9a-fA-F-]{36}', boot) else None
try:
    uptime = int(float(read_proc('uptime').split()[0]))
except (ValueError, IndexError, OverflowError):
    uptime = None
    error('uptime_read')
mem = dict(re.findall(r'^(MemTotal|MemAvailable):\s+(\d+)', read_proc('meminfo'), re.M))
try:
    mem_pct = int(int(mem['MemAvailable']) * 100 / int(mem['MemTotal']))
except (KeyError, ValueError, ZeroDivisionError):
    mem_pct = None
    error('memory_read')

containers = []
docker = os.getenv('BURN_IN_DOCKER_CMD', 'docker')

def inspect_containers(ids):
    identifiers = ids.split()
    if not all(re.fullmatch(r'[0-9a-f]{12,64}', i) for i in identifiers):
        raise ValueError()
    if not identifiers:
        return []
    raw = run(docker, 'inspect', *identifiers)
    inspected = json.loads(raw) if raw is not None else None
    if not isinstance(inspected, list):
        raise ValueError()
    return inspected

ids = run(docker, 'ps', '-aq')
if ids is None:
    error('docker_ps')
elif ids.strip():
    try:
        try:
            inspected = inspect_containers(ids)
        except (ValueError, TypeError):
            # A container can vanish between ps and inspect (e.g. --rm jobs).
            # Re-list once rather than treating partial output as a full map.
            ids = run(docker, 'ps', '-aq')
            if ids is None:
                raise ValueError()
            inspected = inspect_containers(ids)
        for c in inspected:
            state = c.get('State') or {}
            cid = c.get('Id', '')[:12]
            if not re.fullmatch(r'[0-9a-f]{12}', cid):
                raise ValueError()
            raw_name = c.get('Name')
            container_name = name(raw_name.lstrip('/') if isinstance(raw_name, str) else None)
            if container_name is None:
                container_name = 'redacted-' + cid
                error('container_name_redacted')
            containers.append({
                'name': container_name, 'id': cid,
                'project': name(((c.get('Config') or {}).get('Labels') or {}).get('com.docker.compose.project')),
                'state': name(state.get('Status')), 'health': name((state.get('Health') or {}).get('Status')),
                'restart_count': integer(c.get('RestartCount')), 'started_at': timestamp(state.get('StartedAt')),
                'finished_at': timestamp(state.get('FinishedAt')), 'exit_code': integer(state.get('ExitCode')),
                'oom_killed': state.get('OOMKilled') is True,
            })
    except (ValueError, TypeError, AttributeError):
        error('docker_inspect')

timers = []
properties = ['LoadState', 'ActiveState', 'Result', 'ExecMainStatus', 'ExecMainExitTimestamp']
for unit in os.getenv('BURN_IN_UNITS', 'rpg-offsite-backup.service rpg-disk-hygiene.service rpg-tenant-backup.service').split():
    if name(unit) is None:
        error('unit_invalid')
        continue
    out = run(os.getenv('BURN_IN_SYSTEMCTL_CMD', 'systemctl'), 'show', '-p', ','.join(properties), unit,
              missing_unit=True, env=dict(os.environ, TZ='UTC', LC_ALL='C'))
    values = dict(line.split('=', 1) for line in (out or '').splitlines() if '=' in line)
    if out is None:
        error('systemctl_show')
    timers.append({'unit': unit, 'load_state': name(values.get('LoadState')) or 'not-found',
                   'active_state': name(values.get('ActiveState')), 'result': name(values.get('Result')),
                   'exec_main_status': integer(values.get('ExecMainStatus')),
                   'last_exit_ts': timestamp(values.get('ExecMainExitTimestamp'))})

curl = os.getenv('BURN_IN_CURL_CMD', 'curl')
nakama_url = os.getenv('BURN_IN_NAKAMA_URL', 'https://127.0.0.1:7350/healthcheck')
health = 'skipped'
if nakama_url:
    health = 'ok' if run(curl, '-k', '-f', '-sS', '--max-time', '5', '--output', '/dev/null', nakama_url) is not None else 'fail'
    if health == 'fail':
        error('nakama_health')
prom = {'targets_up': None, 'targets_down': None, 'alerts_firing': None, 'alerts_firing_names': None}
base = os.getenv('BURN_IN_PROM_URL', 'http://127.0.0.1:9090').rstrip('/')
for endpoint in ('targets', 'alerts'):
    try:
        raw = run(curl, '-f', '-sS', '--max-time', '5', base + '/api/v1/' + endpoint)
        response = json.loads(raw) if raw is not None else {}
        if response.get('status') != 'success':
            raise ValueError()
        data = response['data']
        if endpoint == 'targets':
            targets = data['activeTargets']
            prom['targets_up'] = sum(t.get('health') == 'up' for t in targets)
            prom['targets_down'] = sum(t.get('health') != 'up' for t in targets)
        else:
            alerts = [a for a in data['alerts'] if a.get('state') == 'firing']
            prom['alerts_firing'] = len(alerts)
            prom['alerts_firing_names'] = sorted({n for a in alerts if (n := name(a.get('labels', {}).get('alertname')))})
    except (ValueError, TypeError, KeyError, AttributeError):
        prom['error'] = 'unavailable'
        error('prometheus_' + endpoint)

now = timestamp(os.getenv('BURN_IN_NOW')) if os.getenv('BURN_IN_NOW') else None
snapshot = {
    'schema': 'rpg-burn-in/1', 'ts': now or dt.datetime.now(dt.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ'),
    'burn_in_id': name(os.getenv('BURN_IN_ID', 'unregistered')),
    'host': {'boot_id': boot, 'uptime_s': uptime, 'disk_root_pct': disk('/'),
             'disk_docker_pct': disk('/var/lib/docker') if os.path.exists('/var/lib/docker') else None,
             'mem_avail_pct': mem_pct},
    'containers': containers, 'timers': timers,
    'probes': {'nakama_health': health, 'prometheus': prom},
    'deploy_hold': [{'present': os.path.exists(p), 'path': p} for p in
                    ('/home/gha-runner/deploy-hold', '/var/lib/rpg-deploy-control/deploy-hold')],
    'collector': {'version': '1', 'errors': errors},
}
line = (json.dumps(snapshot, separators=(',', ':'), allow_nan=False) + '\n').encode()
try:
    log = os.getenv('BURN_IN_LOG', '/var/lib/rpg-burn-in/snapshots.jsonl')
    with open(log + '.lock', 'ab') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        fd = os.open(log, os.O_WRONLY | os.O_APPEND | os.O_CREAT, 0o640)
        try:
            if os.write(fd, line) != len(line):
                raise OSError()
        finally:
            os.close(fd)
except OSError:
    print('burn-in-collect: log_unwritable', file=sys.stderr)
    sys.exit(1)
PY
