#!/usr/bin/env python3
"""g1-r4 (2026-12-25) workstation driver. Record: backend/docs/measurements/2026-12-25-g1-half-cpu-r4.md.

Copy of backend/docs/measurements/2026-12-25-g1-cpu-shapes-r3/driver.py (never edited), reduced to the
0.5 vCPU / 256 MiB shape (`cpu050`), the 1 vCPU / 256 MiB anchor and the idle controls, and adapted to the
decisions of the r4 record:
  - server = the separate c7i-flex.large (`separate`), generator = the shared test VM (`shared`);
  - run-id prefix g1hc4-20261225-;
  - the VM slot is an argument (--slot-start / --slot-end), written to <results>/slot.json;
  - ONE deploy hold for the whole window (`window-hold`, owner g1-r4, expires at the slot end), cleared by
    `cleanup`; per cell the runner state is recorded before and after, nothing is set per cell;
  - co-tenant compose projects on the shared VM are stopped and restored by EXPLICIT project name only
    (`stacks-stop --projects a,b`, `stacks-restore`), with names and times recorded; never by image or pattern;
  - the co-tenant-starved rule is registered (record 3.6): such a run gets one repeat and does not stop
    higher levels (r3's post-hoc A1 is now the registered rule, one reading only).

Hosts are named, never roles. `shared` is the shared test VM (m7i-flex.large), `separate` the separate
host (c7i-flex.large). Only the separate host is ever started or stopped; no code path starts, stops or
restarts the shared VM, whatever the environment says (the two ids must differ, and start/stop read only
G1HC4_SEPARATE_INSTANCE).

Environment (nothing identifying is in this file):
  G1HC4_SHARED_INSTANCE    instance id of the shared test VM
  G1HC4_SEPARATE_INSTANCE  instance id of the separate host
  SSH_KEY                  path of the SSH private key for both hosts
  AWS_REGION               region (or the AWS CLI default)
  G1HC4_RESULTS            optional: results dir (default: <short sha of the pre-registration commit>/)
  G1HC4_PRIVATE_DIR        optional: unredacted receipts outside the repo (default: $TEMP/g1hc4-private-20261225)
  G1HC4_SLOT_START, G1HC4_SLOT_END   optional alternatives to the --slot-start / --slot-end arguments

Commands (order: README.md):
  inspect | authorize-ssh [shared|separate] | build | prepare | next | run <cell> | resume --note <text>
  window-hold | stacks-stop --projects a,b | stacks-restore
  hold-status | wait-for-hold | fetch | cleanup | revoke-rule [udp|ssh|all] | finish-cloud | verify-cleanup
  audit | analyze | slot
"""
import datetime as dt
import gzip
import hashlib
import io
import ipaddress
import json
import os
import re
import shlex
import statistics as st
import subprocess as sp
import sys
import tarfile
import time
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[3]
sys.path.insert(0, str(HERE))
import analyze  # noqa: E402

RECORD = REPO / 'backend/docs/measurements/2026-12-25-g1-half-cpu-r4.md'
REMOTE = '/home/ubuntu/g1-half-cpu-r4-20261225'
UPLOAD = '/tmp/g1hc4-upload-20261225'
OWNER = TASK = 'g1-r4'
PREFIX = analyze.PREFIX
GH_REPO = 'Cuvara/rpg-mmo-server'
UDP_PORT, MET_PORT, LOCAL_RELAY = 9600, 9601, 19601
SRV, GEN = 'separate', 'shared'          # reversal only: server on the dedicated host, generator on the shared VM
GEN_MPORT = 19601                         # loopback port of the metrics relay on the generator host (9101 there belongs to the stack)
RULE_DESC = 'temp g1-r4 2026-12-25'
CONTAINER = 'g1hc4-gs'
PINNED_TAG = 'g1hc4/gameserver:pinned'    # on the separate host
UTC = dt.timezone.utc
CELL_SEC_MIN = 240          # planning estimate per run: the retry observed 3 min 11 s to 5 min 8 s start to start
CELL_HOLD_SEC = 900         # parent rule: a per-cell deploy hold lasts at most 15 min
CHECK_RUNNER_WAIT = 60      # seconds to wait for the runner gate to stop idle runner units after a cell hold
LAST_CELL_BEFORE_END = dt.timedelta(minutes=25)
CLEANUP_BEFORE_END = dt.timedelta(minutes=20)
CELL_GATE_CHECKS, GATE_EVERY = 3, 60
FREE_TYPES = ('m7i-flex.large', 'c7i-flex.large')
SHAPES = analyze.SHAPES
HOSTS = ('shared', 'separate')
ENV_OF = {'shared': 'G1HC4_SHARED_INSTANCE', 'separate': 'G1HC4_SEPARATE_INSTANCE'}

# Reused binary of the first session (parent rule: no local go build).
BIN = Path(os.environ.get('TEMP', '/tmp')) / 'g1cs-20261223-loadtest'
BIN_SHA256 = 'a901d5dcc383751779b7461435646797a5e1419851603c3ed1b423dced78a6c2'
BIN_SOURCE = 'fb5e8011'
PRIV = Path(os.environ.get('G1HC4_PRIVATE_DIR') or Path(os.environ.get('TEMP', '/tmp')) / 'g1hc4-private-20261225')


def results_dir():
    if os.environ.get('G1HC4_RESULTS'):
        return Path(os.environ['G1HC4_RESULTS'])
    sha = sp.run(['git', '-C', str(REPO), 'log', '-n1', '--diff-filter=A', '--format=%h', '--', str(RECORD)],
                 capture_output=True, text=True).stdout.strip()
    if not sha:
        sys.exit('the pre-registration commit of the record is not found; commit it first or set G1HC4_RESULTS')
    return REPO / f'backend/loadtest/results/2026-12-25-g1-half-cpu-r4/{sha[:7]}'


ROOT = results_dir()


def need_env(name):
    v = os.environ.get(name, '').strip()
    if not v:
        sys.exit(f'{name} must be set (see the module docstring)')
    return v


def utcnow():
    return dt.datetime.now(UTC)


def utc():
    return utcnow().strftime('%Y-%m-%dT%H:%M:%SZ')


def banner(text):
    line = '=' * 72
    print(f'\n{line}\n{text}\n{line}\n', flush=True)


# ---------------------------------------------------------------- the VM slot (arguments, never constants)

def parse_utc(s):
    return dt.datetime.strptime(s.strip(), '%Y-%m-%dT%H:%M:%SZ').replace(tzinfo=UTC)


def set_slot(start, end, note=''):
    s, e = parse_utc(start), parse_utc(end)
    if e <= s:
        sys.exit('slot end must be after slot start')
    if e - s < dt.timedelta(minutes=60):
        sys.exit('slot shorter than 60 min: refused (the setup alone takes about 15 min)')
    p = ROOT / 'slot.json'
    cur = json.loads(p.read_text()) if p.exists() else {}
    hist = cur.get('history', [])
    if cur.get('start') != start or cur.get('end') != end:
        hist.append({'set_utc': utc(), 'start': start, 'end': end, 'note': note})
    ROOT.mkdir(parents=True, exist_ok=True)
    p.write_text(json.dumps({'start': start, 'end': end, 'history': hist}, indent=2) + '\n', encoding='utf-8', newline='\n')


def slot():
    p = ROOT / 'slot.json'
    if p.exists():
        d = json.loads(p.read_text())
        return parse_utc(d['start']), parse_utc(d['end'])
    s, e = os.environ.get('G1HC4_SLOT_START'), os.environ.get('G1HC4_SLOT_END')
    if s and e:
        return parse_utc(s), parse_utc(e)
    sys.exit('the VM slot is unknown: pass --slot-start <UTC> --slot-end <UTC> (2026-12-25T..:..:..Z) once')


def slot_start():
    return slot()[0]


def slot_end():
    return slot()[1]


def last_cell_end():
    return slot_end() - LAST_CELL_BEFORE_END


def cleanup_by():
    return slot_end() - CLEANUP_BEFORE_END


def require_slot_open():
    s = slot_start()
    if utcnow() < s:
        raise RuntimeError(f'BLOCKED: nothing runs on either host before the slot start {s:%Y-%m-%dT%H:%M:%SZ} (now {utc()})')


def arm_of(d):          # kept for the state files of the helpers: the only arm
    return 'reversal'


# ---------------------------------------------------------------- AWS, SSH, redaction

def command(args, **kw):
    return sp.run(args, check=True, stdout=sp.PIPE, stderr=sp.PIPE, **kw)


def aws(*args):
    region = os.environ.get('AWS_REGION', '').strip()
    extra = ['--region', region] if region else []
    return json.loads(command(['aws', *extra, *args, '--output', 'json']).stdout or b'null')


_INST = {}


def iid(host):
    """Instance id of a host by name. The two ids must differ, so no env swap can alias the hosts."""
    if host not in HOSTS:
        raise RuntimeError(f'unknown host {host!r}')
    shared, separate = need_env(ENV_OF['shared']), need_env(ENV_OF['separate'])
    if shared == separate:
        sys.exit('G1HC4_SHARED_INSTANCE and G1HC4_SEPARATE_INSTANCE must differ')
    return shared if host == 'shared' else separate


def instances(refresh=False):
    if refresh or not _INST:
        ids = [iid('shared'), iid('separate')]
        rows = aws('ec2', 'describe-instances', '--instance-ids', *ids)
        found = {i['InstanceId']: i for r in rows['Reservations'] for i in r['Instances']}
        _INST['shared'], _INST['separate'] = found[ids[0]], found[ids[1]]
    return _INST


def separate_state():
    return aws('ec2', 'describe-instances', '--instance-ids', iid('separate'),
               '--query', 'Reservations[].Instances[].State.Name')


def start_separate():
    """Start the separate host from `stopped` only. The shared VM is never started by this driver."""
    require_slot_open()
    if separate_state() != ['stopped']:
        raise RuntimeError('BLOCKED: the separate host is not stopped (another session may be using it)')
    res = aws('ec2', 'start-instances', '--instance-ids', iid('separate'),
              '--query', 'StartingInstances[].{previous:PreviousState.Name,current:CurrentState.Name}')
    d = state()
    d['separate_started'] = True
    d['separate_start_utc'] = utc()
    save_state(d)
    save('separate-start.json', json.dumps(res, indent=2) + '\n')
    for _ in range(60):
        inst = instances(refresh=True)['separate']
        if inst['State']['Name'] == 'running' and inst.get('PublicIpAddress'):
            break
        time.sleep(5)
    else:
        raise RuntimeError('BLOCKED: the separate host did not start')
    remember(addr('separate'), private_addr('separate'), addr('shared'), private_addr('shared'))
    time.sleep(20)
    for _ in range(12):
        try:
            ssh('separate', 'true', timeout=30)
            break
        except sp.SubprocessError:
            time.sleep(10)
    return d


def stop_separate():
    """Stop the separate host and verify `stopped`. The only stop call in this driver."""
    cur = separate_state()
    if cur != ['stopped']:
        res = aws('ec2', 'stop-instances', '--instance-ids', iid('separate'),
                  '--query', 'StoppingInstances[].{previous:PreviousState.Name,current:CurrentState.Name}')
        save('cleanup/separate-stop.json', json.dumps(res, indent=2) + '\n')
        for _ in range(90):
            cur = separate_state()
            if cur == ['stopped']:
                break
            time.sleep(5)
        else:
            raise RuntimeError('BLOCKED: the separate host did not reach stopped')
    return cur[0]


def addr(host):
    require_slot_open()
    a = instances()[host].get('PublicIpAddress')
    if not a:
        raise RuntimeError(f'BLOCKED: {host} has no public address (state {instances()[host]["State"]["Name"]})')
    return a


def private_addr(host):
    return instances()[host]['PrivateIpAddress']


def running(host):
    return instances(refresh=True)[host]['State']['Name'] == 'running'


def private_values():
    """Every identifying value known to this session: redacted literally, and the audit greps for them."""
    vals = set()
    for name in ('G1HC4_SHARED_INSTANCE', 'G1HC4_SEPARATE_INSTANCE', 'SSH_KEY'):
        if os.environ.get(name):
            vals.add(os.environ[name].strip())
    key = os.environ.get('SSH_KEY', '').strip()
    if key:
        vals.add(key.replace('\\', '/'))
        vals.add(Path(key).name)
    for i in _INST.values():
        for f in ('PrivateIpAddress', 'PublicIpAddress', 'PrivateDnsName', 'PublicDnsName', 'VpcId', 'SubnetId', 'ImageId', 'KeyName'):
            if i.get(f):
                vals.add(i[f])
        for g in i.get('SecurityGroups', []):
            vals.add(g['GroupId'])
            vals.add(g['GroupName'])
    pv = PRIV / 'values.json'
    if pv.exists():
        vals |= set(json.loads(pv.read_text()))
    return sorted((v for v in vals if v and len(v) >= 4), key=len, reverse=True)


def remember(*values):
    PRIV.mkdir(parents=True, exist_ok=True)
    pv = PRIV / 'values.json'
    cur = set(json.loads(pv.read_text())) if pv.exists() else set()
    cur |= {v.strip() for v in values if v and v.strip()}
    pv.write_text(json.dumps(sorted(cur)))


LEAK_PATTERNS = [
    (re.compile(r'\b(?:\d{1,3}\.){3}\d{1,3}\b'), '<redacted-ip>'),
    (re.compile(r'\bi-[0-9a-f]{8,17}\b'), '<instance-id>'),
    (re.compile(r'\b(?:sg|subnet|vpc|ami|eni|sgr|igw|rtb|acl)-[0-9a-f]{8,17}\b'), '<aws-id>'),
    (re.compile(r'\bip-(?:10|172|192)-\d{1,3}-\d{1,3}-\d{1,3}\b(?:\.[a-z0-9.-]+)?'), '<host-name>'),
    (re.compile(r'\b[a-z0-9.-]+\.compute(?:-1)?\.(?:internal|amazonaws\.com)\b'), '<ec2-dns>'),
    (re.compile(r'\b(JOIN_TOKEN_SECRET|JWT_SECRET|TRANSPORT_KEY)=(?![%$<"{])\S+'), r'\1=<secret>'),   # a value, not a format or variable
]
KEEP_IPS = ('127.0.0.1', '0.0.0.0')


def redact(text):
    for v in private_values():
        text = text.replace(v, '<redacted>')
        if re.fullmatch(r'(?:\d{1,3}\.){3}\d{1,3}', v):
            parts = [int(p) for p in v.split('.')]
            text = text.replace(''.join(f'{p:02x}' for p in parts), '<redacted-ip-hex>')
            text = text.replace(''.join(f'{p:02X}' for p in reversed(parts)), '<redacted-ip-hex>')
    for rx, rep in LEAK_PATTERNS:
        if rep == '<redacted-ip>':
            text = rx.sub(lambda m: m[0] if m[0] in KEEP_IPS else rep, text)
        else:
            text = rx.sub(rep, text)
    return text


def save(name, value):
    p = ROOT / name
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text(redact(value), encoding='utf-8', newline='\n')


def ssh_base():
    return ['ssh', '-i', need_env('SSH_KEY'), '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=accept-new',
            '-o', 'ServerAliveInterval=20', '-o', 'ConnectTimeout=15']


def ssh(role, script, timeout=300):
    return command(ssh_base() + ['ubuntu@' + addr(role), 'bash -s'], input=script.encode(), timeout=timeout).stdout.decode()


def upload(role, source, name):
    command(['scp', '-i', need_env('SSH_KEY'), '-o', 'BatchMode=yes', str(source), f'ubuntu@{addr(role)}:{REMOTE}/{name}'])


# ---------------------------------------------------------------- session state

def state():
    p = ROOT / 'session-state.json'
    return json.loads(p.read_text()) if p.exists() else {}


def a1_on():
    """The co-tenant-starved rule is registered in r4 (record 3.6): always on."""
    return True


def eff_gb(r):
    """Generator-bound as stop rule (h) sees it: under A1 a co-tenant-starved run (INVALID only on the shared-VM
    idle rule, loadtest process CPU median <= 10% of the host) is not generator-bound."""
    return bool(r.get('generator_bound')) and not (r.get('cotenant_starved') and a1_on())


def save_state(d):
    save('session-state.json', json.dumps(d, indent=2) + '\n')


def private_state():
    p = PRIV / 'receipts.json'
    return json.loads(p.read_text()) if p.exists() else {}


def save_private(d):
    PRIV.mkdir(parents=True, exist_ok=True)
    (PRIV / 'receipts.json').write_text(json.dumps(d, indent=2))


# ---------------------------------------------------------------- CI checks, per-cell hold, runner state

def ci_busy(tag):
    """Stop rule (c): a cd.yml or Nightly remote smoke run in progress means wait."""
    busy = []
    for wf in ('cd.yml', 'nightly-remote-smoke.yml'):
        rows = json.loads(command(['gh', 'run', 'list', '--repo', GH_REPO, '--workflow', wf, '--limit', '10',
                                   '--json', 'databaseId,status,conclusion,createdAt,headSha']).stdout)
        busy += [f'{wf}:{r["databaseId"]}:{r["status"]}' for r in rows if r['status'] != 'completed']
        save(f'ci/{tag}-{wf}.json', json.dumps(rows, indent=2) + '\n')
    return busy


def hold_path():
    p = ROOT / 'hold-path.txt'
    return p.read_text().strip() if p.exists() else ''


def hold_status():
    """Holds on the shared VM (the hold always lives there)."""
    hold = hold_path() or '/home/gha-runner/deploy-hold'
    out = ssh('shared', f'''set -e
now=$(date -u +%FT%TZ)
for f in {shlex.quote(hold)} /home/gha-runner/deploy-hold /var/lib/rpg-deploy-control/deploy-hold; do
  if test -e "$f"; then
    owner=$(sed -n 's/^owner=//p' "$f"); task=$(sed -n 's/^task=//p' "$f"); expires=$(sed -n 's/^expires=//p' "$f")
    st=active; ep=$(date -u -d "$expires" +%s 2>/dev/null || echo 9999999999); ((ep <= $(date -u +%s))) && st=expired
    jq -cn --arg t "$now" --arg f "$f" --arg s "$st" --arg o "$owner" --arg k "$task" --arg e "$expires" '{{observed_utc:$t,path:$f,state:$s,owner:$o,task:$k,expires:$e}}'
  fi
done
echo '{{"end":true}}'
''')
    rows = [json.loads(l) for l in out.splitlines() if l.strip().startswith('{')]
    rows = [r for r in rows if not r.get('end')]
    seen, uniq = set(), []
    for r in rows:
        if r['path'] not in seen:
            seen.add(r['path'])
            uniq.append(r)
    row = {'observed_utc': utc(), 'holds': uniq}
    ROOT.mkdir(parents=True, exist_ok=True)
    with (ROOT / 'hold-polls.ndjson').open('a', encoding='utf-8') as s:
        s.write(redact(json.dumps(row)) + '\n')
    print(json.dumps(row), flush=True)
    return uniq


def wait_for_hold():
    """Wait while another lane holds the VM (never remove another task's hold)."""
    while True:
        rows = [r for r in hold_status() if r['state'] == 'active' and r['owner'] != OWNER]
        if not rows:
            return
        if utcnow() + dt.timedelta(minutes=30) > last_cell_end():
            raise RuntimeError('BLOCKED: another lane still holds the VM and less than 30 min of the slot is left')
        time.sleep(120)


RUNNERS_SH = r'''
units=$(systemctl list-unit-files 'actions.runner.Cuvara.cuvara-vm-*.service' --no-legend 2>/dev/null | awk '{print $1}')
for u in $units; do
  n=${u#actions.runner.Cuvara.}; n=${n%.service}
  printf 'unit=%s active=%s paused_marker=%s\n' "$u" "$(systemctl is-active "$u" 2>/dev/null || true)" \
    "$(test -e /var/lib/ci-runner-gate/$n.paused && echo yes || echo no)"
done
[ -n "$units" ] || echo 'units=none'
printf 'runner_worker_processes=%s\n' "$(pgrep -u ghrunner -x Runner.Worker 2>/dev/null | wc -l)"
printf 'load=%s\n' "$(cut -d' ' -f1-3 /proc/loadavg)"
'''


def runner_snapshot():
    return ssh('shared', f'echo "observed_utc=$(date -u +%FT%TZ)"\n{RUNNERS_SH}', timeout=60)


def runner_state(tag):
    """Runner state on the shared VM: per unit is-active and the .paused marker, plus Runner.Worker count."""
    out = runner_snapshot()
    save(f'shared/runners/{tag}.txt', out)
    return out


def workers_of(text):
    m = re.search(r'runner_worker_processes=(\d+)', text)
    return int(m.group(1)) if m else None


def active_units(text):
    return sorted(m.group(1) for m in re.finditer(r'unit=(\S+) active=active\b', text))


def window_hold_set():
    """Record 3.9 (j): ONE deploy hold for the whole window, owner g1-r4, expiring at the slot end. Never removes
    or overwrites another hold. Waits up to 10 min for running Runner.Worker jobs to end (never cancels them);
    the ci-runner-gate stops idle runner units under the hold."""
    hold = hold_path() or '/home/gha-runner/deploy-hold'
    d = state()
    if d.get('window_hold', {}).get('set_utc'):
        print('window hold already set: ' + json.dumps(d['window_hold']), flush=True)
        return
    wait_for_hold()
    before = runner_state('window-hold-before')
    expires = slot_end().strftime('%Y-%m-%dT%H:%M:%SZ')
    out = ssh('shared', f'''hold={shlex.quote(hold)}
if [ -e "$hold" ] || [ -e /home/gha-runner/deploy-hold ] || [ -e /var/lib/rpg-deploy-control/deploy-hold ]; then echo 'NO-HOLD reason=another-hold-exists'; exit 0; fi
printf 'owner={OWNER}\\ntask={TASK}\\nexpires=%s\\n' {expires} | sudo -u gha-runner sh -c 'umask 0027; set -C; cat > "$1"' sh "$hold" \\
  && printf 'HOLD-SET utc=%s expires=%s\\n' "$(date -u +%FT%TZ)" {expires} || echo 'NO-HOLD reason=write-failed'
''', timeout=60)
    m = re.search(r'HOLD-SET utc=(\S+) expires=(\S+)', out)
    if not m:
        raise RuntimeError('BLOCKED: window hold not set: ' + out.strip())
    print(f'DEPLOY HOLD SET {m.group(1)} for the window (expires {m.group(2)})', flush=True)
    info = {'set_utc': m.group(1), 'expires': m.group(2), 'workers_before': workers_of(before),
            'active_before': active_units(before)}
    t0 = time.monotonic()
    snap = ''
    while time.monotonic() - t0 < 600:
        snap = runner_snapshot()
        if not active_units(snap) and workers_of(snap) == 0:
            break
        time.sleep(15)
    save('shared/runners/window-hold-paused.txt', snap)
    info.update({'active_while_held': active_units(snap), 'workers_while_held': workers_of(snap),
                 'waited_s': round(time.monotonic() - t0)})
    d = state()
    d['window_hold'] = info
    save_state(d)
    print(redact(json.dumps(info)), flush=True)


def cell_hold_acquire(run_id):
    """Per cell: record the runner state and whether our window hold is present (no hold is set per cell)."""
    hold = hold_path() or '/home/gha-runner/deploy-hold'
    before = runner_state(f'{run_id}-before')
    present = ssh('shared', f'''hold={shlex.quote(hold)}
if [ -e "$hold" ] && grep -qx 'owner={OWNER}' "$hold"; then echo window-hold-present; else echo window-hold-absent; fi''', timeout=60).strip()
    info = {'workers_before': workers_of(before), 'active_before': active_units(before),
            'hold': 'window hold present' if present.endswith('present') else 'window hold ABSENT'}
    if not present.endswith('present'):
        print('WARNING: the window hold is absent; the cell runs and the record says so', flush=True)
    return info


def cell_hold_release(run_id, info):
    """Per cell: record the runner state after the cell (the window hold stays)."""
    try:
        after = runner_state(f'{run_id}-after')
        info['workers_after'] = workers_of(after)
        info['active_after'] = active_units(after)
    except Exception:  # noqa: BLE001
        info['workers_after'] = None
    return info


STACKS_LS = "docker compose ls -a --format json 2>/dev/null || echo '[]'"


def cmd_stacks_stop(projects):
    """Owner grant: stop co-tenant compose projects on the shared VM by explicit project name only; record the
    names, prior state and times. Refuses names that are not listed by `docker compose ls`."""
    names = [x.strip() for x in projects.split(',') if x.strip()]
    if not names:
        raise RuntimeError('BLOCKED: --projects needs explicit names')
    for n in names:
        if not re.fullmatch(r'[a-z0-9][a-z0-9_-]*', n):
            raise RuntimeError(f'BLOCKED: not a plain compose project name: {n}')
    require_slot_open()
    ls = json.loads(ssh('shared', STACKS_LS, timeout=60) or '[]')
    known = {r['Name']: r.get('Status', '') for r in ls}
    missing = [n for n in names if n not in known]
    if missing:
        raise RuntimeError(f'BLOCKED: unknown project(s): {missing}')
    d = state()
    rec = d.setdefault('stacks', [])
    for n in names:
        if any(r['project'] == n and not r.get('restored_utc') for r in rec):
            continue
        before = ssh('shared', f"docker ps -a --filter label=com.docker.compose.project={n} --format '{{{{.Names}}}} {{{{.State}}}}'", timeout=60)
        running = sorted(l.split()[0] for l in before.splitlines() if l.strip().endswith(' running'))
        out = ssh('shared', f"docker compose -p {n} stop 2>&1 | tail -5; echo stopped_utc=$(date -u +%FT%TZ)", timeout=300)
        m = re.search(r'stopped_utc=(\S+)', out)
        rec.append({'project': n, 'status_before': known[n], 'running_before': running,
                    'stopped_utc': m.group(1) if m else None})
        save(f'session/stacks-stop-{n}.txt', before + '\n' + out)
        print(redact(f'stopped {n} ({len(running)} running containers) at {m.group(1) if m else "?"}'), flush=True)
        save_state(d)
    save('session/stacks-after-stop.json', ssh('shared', STACKS_LS, timeout=60))


def cmd_stacks_restore():
    """Start every project this task stopped, only the containers that were running before, and read back."""
    d = state()
    for r in d.get('stacks', []):
        if r.get('restored_utc'):
            continue
        n = r['project']
        names = ' '.join(shlex.quote(c) for c in r.get('running_before', []))
        out = ssh('shared', f"docker start {names} 2>&1 | tail -20; echo started_utc=$(date -u +%FT%TZ)" if names
                  else 'echo nothing-was-running; echo started_utc=$(date -u +%FT%TZ)', timeout=300)
        time.sleep(5)
        after = ssh('shared', f"docker ps -a --filter label=com.docker.compose.project={n} --format '{{{{.Names}}}} {{{{.State}}}} {{{{.Status}}}}'", timeout=60)
        up = sorted(l.split()[0] for l in after.splitlines() if ' running ' in l + ' ')
        m = re.search(r'started_utc=(\S+)', out)
        r.update({'restored_utc': m.group(1) if m else None, 'running_after': up,
                  'restored_ok': set(r.get('running_before', [])) <= set(up)})
        save(f'cleanup/stacks-restore-{n}.txt', out + '\n' + after)
        print(redact(f'restored {n}: ok={r["restored_ok"]}'), flush=True)
        save_state(d)
    save('cleanup/stacks-after-restore.json', ssh('shared', STACKS_LS, timeout=60))
    bad = [r['project'] for r in d.get('stacks', []) if not r.get('restored_ok')]
    if bad:
        raise RuntimeError(f'stacks not fully restored: {bad}')


# ---------------------------------------------------------------- order and bracket rule (design 4)

LEVELS = (25, 50, 75, 100)


def base_slots(shape):
    return [(shape, x) for x in LEVELS + tuple(reversed(LEVELS)) + LEVELS]


def extras(shape, V):
    """Bracket extras (record 3.8): only upwards. 100 passes 8.33 ms in 3 of 3 -> 125; 125 passes 8.33 -> 150.
    100 failing adds nothing (75 is in the base order)."""
    ex = []
    v = V.get(100)
    if not v or v['833'] != 'pass':
        return ex
    ex.append(125)
    v125 = V.get(125)
    if v125 and v125['833'] == 'pass':
        ex.append(150)
    return ex


def level_bound(shape, runs, field):
    lv = [r['players'] for r in runs if r.get('shape') == shape and r.get('kind') == 'cell' and r.get(field)]
    return min(lv) if lv else None


def slot_runs(runs, slot_id):
    return [r for r in runs if r.get('slot') == slot_id]


def slot_done(rs):
    """A slot is settled by one valid run, an OOM result, a generator-bound result (stop rule (h): not repeated),
    or a first INVALID run plus its one repeat. A NOT_RUN (host busy) cell is settled through d['skipped']."""
    real = [r for r in rs if not r.get('not_run')]
    return any(r.get('valid') or r.get('oomkilled') or eff_gb(r) for r in real) or len(real) >= 2


def cell_key(shape, players):
    return 'c0-idle' if players == 0 else f'{shape}-p{players:03d}'


def plan(d):
    """Ordered list of (slot_id, shape, players, reserved) given the results so far (record 3.7):
    c0-idle-r1, anchor r1, cpu050 asc, anchor r2, cpu050 desc, cpu050 asc, bracket extras (three runs each),
    anchor r3, c0-idle-r2."""
    runs = d.get('runs', [])
    out = [('c0-r1', 'cpu100', 0, False), ('anchor-1', 'cpu100', 100, False)]
    sl = base_slots('cpu050')
    n = len(LEVELS)

    def rnd(r):
        return [(f'cpu050-base-{i}', 'cpu050', sl[i][1], False) for i in range(n * r, n * r + n)]
    out += rnd(0)
    out.append(('anchor-2', 'cpu100', 100, False))
    out += rnd(1) + rnd(2)
    V = analyze.levels([r for r in runs if r.get('shape') == 'cpu050'], True).get('cpu050', {})
    base_done = all(slot_done(slot_runs(runs, f'cpu050-base-{i}')) or f'cpu050-base-{i}' in d.get('skipped', {})
                    for i in range(3 * n))
    if base_done:
        for lvl in extras('cpu050', V):
            out += [(f'cpu050-x{lvl}-{k}', 'cpu050', lvl, False) for k in range(3)]
    out.append(('anchor-3', 'cpu100', 100, True))
    out.append(('c0-r2', 'cpu100', 0, True))
    # (d) memory-bound and (h) generator-bound proper: higher levels of that shape are not run. A level with two
    # generator-bound runs is not run again either.
    bound = {}
    for s_ in SHAPES:
        gruns = [dict(r, generator_bound=eff_gb(r)) for r in runs]
        cands = [x for x in (level_bound(s_, runs, 'oomkilled'), level_bound(s_, gruns, 'generator_bound')) if x]
        bound[s_] = min(cands) if cands else None
    twice = {(r['shape'], r['players']) for r in runs if eff_gb(r)
             and sum(1 for q in runs if eff_gb(q) and q['shape'] == r['shape'] and q['players'] == r['players']) >= 2}
    return [(sid, s_, p, res) for sid, s_, p, res in out
            if not (bound.get(s_) and s_ != 'cpu100' and p > bound[s_]) and not (s_, p) in twice]


def cell_sec(d):
    """Planning time of one run: the larger of CELL_SEC_MIN, the median run duration and the median observed
    start-to-start cadence (the retry's 116.5 s median understated it: 3 min 11 s to 5 min 8 s)."""
    runs = [r for r in d.get('runs', []) if r.get('start_utc')]
    dur = [r['duration_s'] for r in runs if r.get('duration_s')]
    starts = [analyze.ts(r['start_utc']) for r in runs]
    gaps = [(b - a).total_seconds() for a, b in zip(starts, starts[1:])]
    gaps = [g for g in gaps if 0 < g <= 900]          # a longer gap is a pause, not a cadence
    return max(CELL_SEC_MIN, int(st.median(dur)) if dur else 0, int(st.median(gaps)) if gaps else 0)


def run_id_for(d, sid, shape, players):
    """Run id by SLOT, so a NOT RUN slot never shifts the later ids (the retry's closing anchor was r2).
    First attempt of a slot: k = its ordinal among the planned slots of the same cell. A repeat takes the next
    free k above every planned ordinal of that cell and every k already issued."""
    runs = d.get('runs', [])
    kind = cell_key(shape, players)
    same = [s for s, sh, p, _ in plan(d) if cell_key(sh, p) == kind]
    issued = [r['k'] for r in runs if r.get('cell') == kind and r.get('k')]
    if [r for r in slot_runs(runs, sid) if not r.get('not_run')]:
        k = max([len(same)] + issued) + 1
    else:
        k = same.index(sid) + 1 if sid in same else max([len(same)] + issued) + 1
    return f'{PREFIX}{kind}-r{k}', kind


def next_cell(d, now=None):
    """(slot, run id, reason) of the next run, or (None, None, reason) when the series is over.
    Stop rule (a): a cell starts only if it, anchor r3 and c0-idle-r2 all end by the last-cell bound."""
    now = now or utcnow()
    runs = d.get('runs', [])
    if not d.get('prepared'):
        return None, None, 'not prepared (run prepare first)'
    sec = cell_sec(d)
    todo = [x for x in plan(d) if not slot_done(slot_runs(runs, x[0])) and x[0] not in d.get('skipped', {})]
    if not todo:
        return None, None, 'series complete'
    reserved_left = [x for x in todo if x[3]]
    ids = [p[0] for p in plan(d)]
    bound = last_cell_end()
    for sid, shape, players, reserved in todo:
        if reserved:
            after = [x for x in reserved_left if ids.index(x[0]) >= ids.index(sid)]
            need = sec * len(after)
        else:
            need = sec * (1 + len(reserved_left))
        if now + dt.timedelta(seconds=need) > bound:
            continue
        rid, _ = run_id_for(d, sid, shape, players)
        return (sid, shape, players), rid, 'next in the pre-registered order'
    return None, None, f'stop rule (a): no remaining cell can end before {bound:%H:%MZ}'


def skip_before(d, sid):
    """When the slot rule jumps ahead, the earlier unsettled slots become NOT_RUN (stop rule (a))."""
    runs, skipped, changed = d.get('runs', []), d.setdefault('skipped', {}), False
    for s, shape, players, _ in plan(d):
        if s == sid:
            break
        if not slot_done(slot_runs(runs, s)) and s not in skipped:
            skipped[s] = {'shape': shape, 'players': players, 'reason': 'NOT RUN: stop rule (a), slot time', 'utc': utc()}
            changed = True
    if changed:
        save_state(d)


def skip_unreachable(d):
    """Mark every slot that can no longer run before the last-cell bound as NOT_RUN (stop rule (a))."""
    runs = d.get('runs', [])
    skipped = d.setdefault('skipped', {})
    for sid, shape, players, _ in plan(d):
        if not slot_done(slot_runs(runs, sid)) and sid not in skipped:
            skipped[sid] = {'shape': shape, 'players': players, 'reason': 'NOT RUN: stop rule (a), slot time', 'utc': utc()}
    save_state(d)


# ---------------------------------------------------------------- commands

def read_stack_image():
    """Id and revision label of the image the shared VM's stack runs (re-read, never hard-coded)."""
    out = ssh('shared', '''set -e
s=$(docker inspect rpg-gameserver --format '{{.Image}}')
docker image inspect "$s" --format 'stack_id={{.Id}} stack_revision={{index .Config.Labels "org.opencontainers.image.revision"}} created={{.Created}} repodigests={{json .RepoDigests}}'
docker inspect rpg-gameserver --format 'stack_nanocpus={{.HostConfig.NanoCpus}} stack_memory={{.HostConfig.Memory}}'
''')
    mid = re.search(r'stack_id=(sha256:[0-9a-f]{64})', out)
    mrev = re.search(r'stack_revision=([0-9a-f]{40})', out)
    if not mid or not mrev:
        raise RuntimeError('BLOCKED: the stack image id or revision label cannot be read')
    return mid.group(1), mrev.group(1), out


def ancestor_ok(rev):
    """The pinned revision must be an ancestor-or-equal of origin/develop (record 2.1)."""
    r = sp.run(['git', '-C', str(REPO), 'merge-base', '--is-ancestor', rev, 'origin/develop'], capture_output=True)
    if r.returncode == 0:
        return True
    if r.returncode == 1:
        return False
    raise RuntimeError(f'BLOCKED: revision {rev[:8]} unknown to local git; fetch origin first')


def cmd_inspect():
    require_slot_open()
    inst = instances(refresh=True)
    states = {host: i['State']['Name'] for host, i in inst.items()}
    save('initial-instances.json', json.dumps(states, indent=2) + '\n')
    if states['shared'] != 'running':
        raise RuntimeError('BLOCKED: the shared VM is not running (this driver never starts it)')
    if states['separate'] != 'stopped':
        raise RuntimeError('BLOCKED: the separate host is not stopped (another session may be using it)')
    busy = ci_busy('inspect')
    variables = json.loads(command(['gh', 'variable', 'list', '--repo', GH_REPO, '--json', 'name,value']).stdout)
    hold = next((v['value'] for v in variables if v['name'] == 'DEPLOY_HOLD_FILE'), '') or '/home/gha-runner/deploy-hold'
    save('hold-path.txt', hold + '\n')
    image_id, image_rev, image_out = read_stack_image()
    out = ssh('shared', f'''set -e
hostname
echo ---
if ss -Hlun 'sport = :{UDP_PORT}' | grep -q .; then echo 'udp-{UDP_PORT}=IN-USE'; else echo 'udp-{UDP_PORT}=free'; fi
if ss -Hltn 'sport = :{MET_PORT}' | grep -q .; then echo 'tcp-{MET_PORT}=IN-USE'; else echo 'tcp-{MET_PORT}=free'; fi
if ss -Hltn 'sport = :{GEN_MPORT}' | grep -q .; then echo 'tcp-{GEN_MPORT}=IN-USE'; else echo 'tcp-{GEN_MPORT}=free'; fi
if docker inspect {CONTAINER} >/dev/null 2>&1; then echo '{CONTAINER}=PRESENT'; else echo '{CONTAINER}=absent'; fi
test -e {REMOTE} && echo 'session-dir=PRESENT' || echo 'session-dir=absent'
echo '--- docker ps -a'
docker ps -a --format '{{{{.Names}}}} {{{{.Status}}}} {{{{.RunningFor}}}}'
echo '--- load'
cat /proc/loadavg
uptime
df -h / | tail -1
echo '--- runners'
{RUNNERS_SH}
''') + '--- image\n' + image_out
    host = out.split('---', 1)[0].strip()
    remember(host)
    save('preflight-shared.txt', out)
    print(redact(out), flush=True)
    rows = hold_status()
    problems = []
    if busy:
        problems.append('CI busy: ' + ','.join(busy))
    if any(r['state'] == 'active' for r in rows):
        problems.append('a deploy hold is active: ' + json.dumps([{k: r[k] for k in ('owner', 'task', 'expires')} for r in rows]))
    for flag in (f'udp-{UDP_PORT}=IN-USE', f'tcp-{MET_PORT}=IN-USE', f'tcp-{GEN_MPORT}=IN-USE', f'{CONTAINER}=PRESENT', 'session-dir=PRESENT'):
        if flag in out:
            problems.append(flag)
    anc = ancestor_ok(image_rev)
    print(f'stack image {image_id} revision {image_rev[:8]} ancestor-or-equal of origin/develop: {anc}', flush=True)
    if not anc:
        problems.append('stack image revision is not an ancestor-or-equal of origin/develop')
    print('inspect: ' + ('OK' if not problems else 'BLOCKED: ' + '; '.join(problems)), flush=True)


def cmd_authorize_ssh(host='shared'):
    if host not in HOSTS:
        raise RuntimeError('authorize-ssh takes shared or separate')
    require_slot_open()
    with urllib.request.urlopen('https://checkip.amazonaws.com', timeout=15) as response:
        operator = str(ipaddress.IPv4Address(response.read().decode().strip()))
    remember(operator)
    groups = instances()[host]['SecurityGroups']
    if len(groups) != 1:
        raise RuntimeError(f'BLOCKED: {host} security group selection is ambiguous')
    group = groups[0]['GroupId']
    rules = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + group)['SecurityGroupRules']
    covered = [r for r in rules if not r['IsEgress'] and r.get('IpProtocol') in ('tcp', '-1')
               and (r.get('IpProtocol') == '-1' or r.get('FromPort', 65536) <= 22 <= r.get('ToPort', -1))
               and r.get('CidrIpv4') and ipaddress.IPv4Address(operator) in ipaddress.IPv4Network(r['CidrIpv4'])]
    p = private_state()
    if covered:
        p.setdefault('ssh_rules', {})[host] = {'group_id': group, 'rule_ids': []}
        save_private(p)
        save(f'ssh-access-{host}.json', json.dumps({'existing_rule_covers_operator': True, 'rules_created': 0}, indent=2) + '\n')
        print(f'{host}: existing SSH authorization covers this operator; no rule added', flush=True)
        return
    res = aws('ec2', 'authorize-security-group-ingress', '--group-id', group, '--ip-permissions', json.dumps([{
        'IpProtocol': 'tcp', 'FromPort': 22, 'ToPort': 22,
        'IpRanges': [{'CidrIp': operator + '/32', 'Description': RULE_DESC}]}]))
    ids = [r['SecurityGroupRuleId'] for r in res['SecurityGroupRules']]
    p.setdefault('ssh_rules', {})[host] = {'group_id': group, 'rule_ids': ids}
    save_private(p)
    d = state()
    d.setdefault('ssh_rules', {}).setdefault(host, []).append({'rules_created': len(ids), 'created_utc': utc(), 'description': RULE_DESC})
    save_state(d)
    # One receipt per creation (the retry kept only the last one and lost the first creation time).
    n = len(list(ROOT.glob(f'ssh-access-{host}*.json'))) + 1
    save(f'ssh-access-{host}.json' if n == 1 else f'ssh-access-{host}-{n}.json',
         json.dumps({'existing_rule_covers_operator': False, 'rules_created': len(ids), 'created_utc': utc()}, indent=2) + '\n')
    print(f'{host}: temporary SSH /32 rule created ({len(ids)}); ids kept outside the repo', flush=True)


def cmd_build():
    """Binary reuse check (parent rule, binding): no local go build. The first session's binary,
    built at BIN_SOURCE from a clean tree, is reused when its sha256 matches and backend/loadtest and
    backend/shared are identical between BIN_SOURCE and HEAD (results excluded)."""
    if not BIN.exists():
        raise RuntimeError(f'BLOCKED: the first session binary is absent ({BIN.name} in $TEMP)')
    digest = hashlib.sha256(BIN.read_bytes()).hexdigest()
    if digest != BIN_SHA256:
        raise RuntimeError('BLOCKED: the reused loadtest binary sha256 differs from the first session')
    head = sp.run(['git', '-C', str(REPO), 'rev-parse', 'HEAD'], capture_output=True, text=True).stdout.strip()
    diff = sp.run(['git', '-C', str(REPO), 'diff', '--quiet', BIN_SOURCE, 'HEAD', '--', 'backend/loadtest', 'backend/shared',
                   ':(exclude)backend/loadtest/results'])
    if diff.returncode != 0:
        raise RuntimeError(f'BLOCKED: backend/loadtest or backend/shared differ between {BIN_SOURCE} and HEAD')
    ver = command(['go', 'version', '-m', str(BIN)]).stdout.decode().replace(str(BIN), '<binary>')
    save('build-metadata.txt', f'commit={head}\nsource_commit={BIN_SOURCE}\nbinary=loadtest sha256={digest}\n'
         f'reused=first g1-cpu-shapes session binary (no local build; parent rule)\n'
         f'identity_check=git diff --quiet {BIN_SOURCE} HEAD -- backend/loadtest backend/shared '
         f':(exclude)backend/loadtest/results -> empty (identical)\nchecked_utc={utc()}\n'
         f'flags_at_source=CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath\n\n{ver}')
    print(f'loadtest reused: sha256={digest} source {BIN_SOURCE}, identical tree at HEAD {head[:12]}', flush=True)


def check_binary():
    meta = (ROOT / 'build-metadata.txt').read_text()
    digest = hashlib.sha256(BIN.read_bytes()).hexdigest()
    if f'binary=loadtest sha256={digest}' not in meta:
        raise RuntimeError('BLOCKED: loadtest binary hash differs from build-metadata.txt')
    return digest


def free_plan_check():
    """The run only inside the AWS free plan. Writes only the plan type and status and the
    FreeTierEligible booleans; no credit amount, money figure or date is recorded."""
    out = {'checked_utc': utc(), 'accountPlanType': None, 'accountPlanStatus': None, 'FreeTierEligible': {}}
    try:
        plan_state = json.loads(command(['aws', 'freetier', 'get-account-plan-state', '--region', 'us-east-1',
                                         '--output', 'json']).stdout or b'{}')
        out['accountPlanType'] = plan_state.get('accountPlanType')
        out['accountPlanStatus'] = plan_state.get('accountPlanStatus')
    except (sp.CalledProcessError, ValueError) as exc:
        out['plan_read_error'] = type(exc).__name__
    try:
        rows = aws('ec2', 'describe-instance-types', '--instance-types', *FREE_TYPES,
                   '--query', 'InstanceTypes[].[InstanceType,FreeTierEligible]')
        out['FreeTierEligible'] = {t: bool(e) for t, e in rows}
    except (sp.CalledProcessError, ValueError) as exc:
        out['types_read_error'] = type(exc).__name__
    out['allowed'] = bool(out['accountPlanType'] == 'FREE' and out['accountPlanStatus'] == 'ACTIVE'
                          and all(out['FreeTierEligible'].get(t) is True for t in FREE_TYPES))
    save('free-plan.json', json.dumps(out, indent=2) + '\n')
    print('free plan: ' + json.dumps(out), flush=True)
    return out


def cmd_prepare():
    """Checks, image pin, runner baseline, then the reversal setup. No hold is set here: holds are per cell."""
    now = utcnow()
    require_slot_open()
    if now >= last_cell_end():
        raise RuntimeError(f'BLOCKED: no cell can end before {last_cell_end():%H:%MZ}')
    d = state()
    if d.get('prepare_utc'):
        raise RuntimeError('BLOCKED: session already prepared')
    check_binary()
    init = json.loads((ROOT / 'initial-instances.json').read_text())
    if init.get('separate') != 'stopped' or init.get('shared') != 'running':
        raise RuntimeError('BLOCKED: run inspect first (shared running, separate stopped)')
    busy = ci_busy('prepare')
    if busy:
        raise RuntimeError('BLOCKED: stop rule (c): ' + ','.join(busy))
    fp = free_plan_check()
    if not fp['allowed']:
        raise RuntimeError('UNKNOWN (free plan): the free-plan check did not pass; nothing was started')
    wait_for_hold()
    out = ssh('shared', '''echo "observed_utc=$(date -u +%FT%TZ)"
echo '--- docker ps -a'
docker ps -a --format '{{.Names}} {{.Status}} {{.RunningFor}}'
echo '--- load'
cat /proc/loadavg
''')
    save('session/prepare-shared-docker-ps.txt', out)
    print(redact(out), flush=True)
    image_id, image_rev, image_out = read_stack_image()
    if not ancestor_ok(image_rev):
        raise RuntimeError('BLOCKED: the stack image revision is not an ancestor-or-equal of origin/develop')
    save('session/image-check.txt', image_out)
    base = runner_state('prepare')
    print(redact(base), flush=True)
    save('runners.txt', base)
    d.update({'runs': [], 'skipped': {}, 'prepare_utc': utc(), 'image_id': image_id, 'image_revision': image_rev,
              'runner_units_active': active_units(base), 'free_plan': True, 'slot': [slot_start().isoformat(), slot_end().isoformat()]})
    save_state(d)
    try:
        remember(addr('shared'), private_addr('shared'))
        setup_reversal()
    except Exception:
        print('prepare failed after the first VM action: run `cleanup`, `finish-cloud`, `verify-cleanup` now', file=sys.stderr)
        raise


def gate_check(host, run_id, n):
    out = ssh(host, f'bash {REMOTE}/server-arm.sh gate {run_id} {n}', timeout=120)
    lines = out.splitlines()
    return analyze.gate_figures(out, lines[-2] if len(lines) >= 2 else '')


def setup_generator(gen, srv):
    """Generator session on `gen`: loadtest binary, gen-arm.sh, and gen.env piped from the server host."""
    out = ssh(gen, f'''set -e
hostname
echo ---
test ! -e {REMOTE}
mkdir -p {REMOTE}/evidence/session; chmod 700 {REMOTE}
if ss -Hltn 'sport = :{GEN_MPORT}' | grep -q .; then echo 'BLOCKED: generator 127.0.0.1:{GEN_MPORT} in use' >&2; exit 75; fi
if docker info >/dev/null 2>&1; then D=docker; else D="sudo -n docker"; fi
n=$($D ps -aq 2>/dev/null | wc -l)
echo "generator-docker-containers=$n" > {REMOTE}/evidence/session/generator-cotenant-probe.txt
[ "$n" -gt 0 ] || {{ echo 'BLOCKED: docker ps cannot list the co-tenants on the generator host' >&2; exit 76; }}
uname -r > {REMOTE}/evidence/session/kernel.txt
lscpu | grep -E '^(Model name|CPU\\(s\\))' > {REMOTE}/evidence/session/generator-host-facts.txt
timedatectl show -p NTPSynchronized > {REMOTE}/evidence/session/time-sync.txt
''')
    remember(out.split('---', 1)[0].strip())
    upload(gen, HERE / 'gen-arm.sh', 'gen-arm.sh')
    upload(gen, BIN, 'loadtest')
    # gen.env: generated on the server host, piped host to host; never through Python memory or evidence.
    src = sp.Popen(ssh_base() + ['ubuntu@' + addr(srv), f'cat {REMOTE}/gen.env'], stdout=sp.PIPE, stderr=sp.PIPE)
    command(ssh_base() + ['ubuntu@' + addr(gen), f'umask 077; cat > {REMOTE}/gen.env; chmod 600 {REMOTE}/gen.env'],
            stdin=src.stdout)
    src.stdout.close()
    if src.wait() != 0:
        raise RuntimeError('gen.env pipe failed')
    out = ssh(gen, f'''set -e
chmod 700 {REMOTE}/loadtest {REMOTE}/gen-arm.sh
stat -c 'gen.env mode=%a' {REMOTE}/gen.env > {REMOTE}/evidence/session/env-mode.txt
wc -l < {REMOTE}/gen.env >> {REMOTE}/evidence/session/env-mode.txt
sha256sum {REMOTE}/loadtest | cut -d' ' -f1 > {REMOTE}/evidence/session/binary-sha256.txt
cat {REMOTE}/evidence/session/env-mode.txt {REMOTE}/evidence/session/binary-sha256.txt
''')
    if check_binary() not in out:
        raise RuntimeError('BLOCKED: uploaded binary hash differs')


def udp_rule(srv, gen):
    """One temporary ingress rule: UDP 9600 from the generator's private /32 on the server host's group."""
    require_slot_open()
    groups = instances(refresh=True)[srv]['SecurityGroups']
    if len(groups) != 1:
        raise RuntimeError(f'BLOCKED: {srv} security group selection is ambiguous')
    res = aws('ec2', 'authorize-security-group-ingress', '--group-id', groups[0]['GroupId'], '--ip-permissions', json.dumps([{
        'IpProtocol': 'udp', 'FromPort': UDP_PORT, 'ToPort': UDP_PORT,
        'IpRanges': [{'CidrIp': private_addr(gen) + '/32', 'Description': RULE_DESC}]}]))
    p = private_state()
    p['udp_rule'] = {'group_id': groups[0]['GroupId'], 'rule_ids': [r['SecurityGroupRuleId'] for r in res['SecurityGroupRules']]}
    save_private(p)
    d = state()
    d['udp_rule_created_utc'] = utc()
    save_state(d)
    save('udp-rule.json', json.dumps({'protocol': 'udp', 'port': UDP_PORT, 'group_of': srv, 'source': f'<{gen}-private>/32',
                                      'description': RULE_DESC, 'rules_created': len(p['udp_rule']['rule_ids']),
                                      'created_utc': d['udp_rule_created_utc']}, indent=2) + '\n')


def ensure_ssh(host):
    if host not in (private_state().get('ssh_rules') or {}):
        cmd_authorize_ssh(host)


def docker_cmd():
    return 'if docker info >/dev/null 2>&1; then D="docker"; else D="sudo -n docker"; fi'


def setup_reversal():
    """Separate host = server, shared VM = generator."""
    d = state()
    image_id = d['image_id']
    image_rev = d['image_revision']
    ensure_ssh('separate')
    start_separate()
    out = ssh('separate', f'''{docker_cmd()}
command -v docker >/dev/null && echo docker-present || echo docker-ABSENT
$D info --format 'docker_server={{{{.ServerVersion}}}}' 2>/dev/null || echo docker-daemon-UNREACHABLE
avail=$(df -B1 --output=avail / | tail -1 | tr -d ' ')
echo "root_avail_bytes=$avail"
[ "$avail" -ge 2147483648 ] && echo disk-ok || echo disk-LOW
if ss -Hlun 'sport = :{UDP_PORT}' | grep -q .; then echo 'udp-{UDP_PORT}=IN-USE'; else echo 'udp-{UDP_PORT}=free'; fi
if ss -Hltn 'sport = :{MET_PORT}' | grep -q .; then echo 'tcp-{MET_PORT}=IN-USE'; else echo 'tcp-{MET_PORT}=free'; fi
test -e {REMOTE} && echo session-dir=PRESENT || echo session-dir=absent
''')
    save('session/separate-preflight.txt', out)
    print(redact(out), flush=True)
    bad = [f for f in ('docker-ABSENT', 'docker-daemon-UNREACHABLE', 'disk-LOW', 'IN-USE', 'session-dir=PRESENT') if f in out]
    if bad:
        d = state()
        d['setup_unknown_reason'] = 'separate host check failed: ' + ','.join(bad)
        save_state(d)
        raise RuntimeError('UNKNOWN: ' + d['setup_unknown_reason'] + ' (no installs); run cleanup, finish-cloud, verify-cleanup')
    if f'tcp-{GEN_MPORT}=free' not in ssh('shared', f"if ss -Hltn 'sport = :{GEN_MPORT}' | grep -q .; then echo tcp-{GEN_MPORT}=IN-USE; else echo tcp-{GEN_MPORT}=free; fi"):
        raise RuntimeError(f'BLOCKED: tcp {GEN_MPORT} in use on the shared VM (metrics relay)')
    # Image transfer host to host through the workstation SSH pipes (2026-12-16-g1-ab/control.py).
    t0 = utc()
    source = sp.Popen(ssh_base() + ['ubuntu@' + addr('shared'), f'docker save {image_id}'], stdout=sp.PIPE, stderr=sp.PIPE)
    target = sp.run(ssh_base() + ['ubuntu@' + addr('separate'), f'{docker_cmd()}; $D load'], stdin=source.stdout,
                    capture_output=True, timeout=1200)
    source.stdout.close()
    if source.wait() != 0 or target.returncode != 0:
        raise RuntimeError('BLOCKED: docker save | docker load failed: ' + target.stderr.decode(errors='replace')[-300:])
    out = ssh('separate', f'''set -e
{docker_cmd()}
$D tag {image_id} {PINNED_TAG}
$D image inspect {PINNED_TAG} --format 'loaded_id={{{{.Id}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}}'
df -h / | tail -1
''')
    d = state()
    d['image_tag_on_separate'] = True
    save_state(d)
    save('session/image-transfer.txt', f'started_utc={t0}\nended_utc={utc()}\nload_stdout={target.stdout.decode(errors="replace").strip()}\n{out}')
    if f'loaded_id={image_id}' not in out or f'revision={image_rev}' not in out:
        raise RuntimeError('BLOCKED: the image id on the separate host differs from the pinned id')
    print(f'image transferred; id identical on both hosts: {image_id}', flush=True)
    # Separate host: server session dir and env files.
    ssh('separate', f'mkdir -p {UPLOAD}')
    command(['scp', '-i', need_env('SSH_KEY'), '-o', 'BatchMode=yes', str(HERE / 'server-arm.sh'),
             f'ubuntu@{addr("separate")}:{UPLOAD}/server-arm.sh'])
    out = ssh('separate', f'''set -e
bash {UPLOAD}/server-arm.sh setup {image_id} {private_addr('separate')}
mv {UPLOAD}/server-arm.sh {REMOTE}/server-arm.sh; rmdir {UPLOAD}
chmod 700 {REMOTE}/server-arm.sh
bash {REMOTE}/server-arm.sh facts
''')
    save('session/separate-setup.txt', out)
    udp_rule('separate', 'shared')
    setup_generator('shared', 'separate')
    d = state()
    d['prepared'] = True
    save_state(d)
    cmd_fetch()
    print('prepared: separate host = server, shared VM = generator, UDP rule on the separate host group; next: next', flush=True)
    cmd_next()


def tunnels():
    """Metrics relay: -L to the server host loopback 9601, -R onto the generator host loopback."""
    a = sp.Popen(ssh_base() + ['-N', '-o', 'ExitOnForwardFailure=yes', '-L',
                               f'127.0.0.1:{LOCAL_RELAY}:127.0.0.1:{MET_PORT}', 'ubuntu@' + addr(SRV)],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(2)
    b = sp.Popen(ssh_base() + ['-N', '-o', 'ExitOnForwardFailure=yes', '-R',
                               f'127.0.0.1:{GEN_MPORT}:127.0.0.1:{LOCAL_RELAY}', 'ubuntu@' + addr(GEN)],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(2)
    if a.poll() is not None or b.poll() is not None:
        a.terminate()
        b.terminate()
        raise RuntimeError('tunnel failed')
    return a, b


def mark_not_run(run_id, reason):
    for host in (SRV, GEN):
        save(f'{host}/{run_id}/NOT_RUN.txt', reason + '\n')


def cmd_run(cell):
    d = state()
    if not d.get('prepared'):
        raise RuntimeError('BLOCKED: session is not prepared (run prepare first)')
    if d.get('paused'):
        raise RuntimeError('BLOCKED: PAUSED: ' + d['paused'] + ' (resume --note after a manual look)')
    slot_, run_id, why = next_cell(d)
    if run_id is None:
        if why.startswith('stop rule (a)'):
            skip_unreachable(d)
        raise RuntimeError('BLOCKED: ' + why)
    if cell not in (run_id, run_id[len(PREFIX):]):
        raise RuntimeError(f'BLOCKED: the next cell in the pre-registered order is {run_id[len(PREFIX):]} ({why})')
    sid, shape, players = slot_
    skip_before(d, sid)
    d = state()
    cpus, mem = SHAPES[shape][0], SHAPES[shape][1]
    # (c) CI in progress: wait, re-checking every 60 s, while the slot rule still allows this cell.
    while True:
        busy = ci_busy('before-' + run_id[len(PREFIX):])
        if not busy:
            break
        print('stop rule (c): waiting for ' + ','.join(busy), flush=True)
        time.sleep(60)
        if next_cell(state())[1] != run_id:
            raise RuntimeError('BLOCKED: the slot rule no longer allows this cell after the CI wait')
    wait_for_hold()      # another lane's hold: wait, never remove
    if ssh(GEN, f"pgrep -f '{REMOTE}/loadtest ' || true").strip():
        raise RuntimeError('BLOCKED: a loadtest process already runs on the generator host')
    t0 = time.monotonic()
    rec = {'run': run_id, 'slot': sid, 'shape': shape, 'players': players, 'arm': 'reversal',
           'server_host': SRV, 'generator_host': GEN,
           'kind': 'control' if players == 0 else 'cell', 'cell': run_id_for(d, sid, shape, players)[1],
           'k': int(run_id.rsplit('-r', 1)[1]), 'start_utc': utc()}
    if 'first_run_start_utc' not in d:
        d['first_run_start_utc'] = rec['start_utc']
        save_state(d)
    runner = cell_hold_acquire(run_id)
    rec['runner'] = runner
    a = b = None
    out = ''
    try:
        a, b = tunnels()
        print(redact(ssh(SRV, f'bash {REMOTE}/server-arm.sh start {run_id} {cpus} {mem}', timeout=240)), flush=True)
        if not ssh(GEN, f'curl -sf --max-time 5 http://127.0.0.1:{GEN_MPORT}/healthz >/dev/null && echo relay-ok || echo relay-FAIL').strip().endswith('relay-ok'):
            raise RuntimeError('metrics relay to the generator host failed')
        gate = None
        for n in range(1, CELL_GATE_CHECKS + 1):
            gate = gate_check(SRV, run_id, n)
            print(f'host gate {n}/{CELL_GATE_CHECKS} on {SRV}: busy median {gate["busy_med"]} (<= 40), load1 {gate["load1"]} (<= 3.0) -> '
                  f'{"PASS" if gate["pass"] else "wait"}', flush=True)
            if gate['pass']:
                break
            if n < CELL_GATE_CHECKS:
                time.sleep(GATE_EVERY - 20)
        rec['host_gate'] = gate
        if not gate or not gate['pass']:
            ssh(SRV, f'bash {REMOTE}/server-arm.sh stop {run_id}', timeout=180)
            cmd_fetch()
            mark_not_run(run_id, 'NOT RUN: host busy (per-cell host gate failed 3 checks over 3 min)')
            rec.update({'not_run': 'host busy', 'valid': False, 'end_utc': utc()})
            d = state()
            d.setdefault('runs', []).append(rec)
            d.setdefault('skipped', {})[sid] = {'shape': shape, 'players': players, 'run': run_id,
                                                'reason': 'NOT RUN: host busy at the per-cell gate', 'utc': utc()}
            save_state(d)
            print('NOT RUN host busy; the series continues with the next cell (no pause)', flush=True)
            return_after = True
        else:
            return_after = False
            print(ssh(SRV, f'bash {REMOTE}/server-arm.sh sample {run_id}', timeout=60).strip(), flush=True)
            ssh(GEN, f'nohup bash {REMOTE}/gen-arm.sh {run_id} {players} {private_addr(SRV)} 60 {GEN_MPORT} >/dev/null 2>&1 </dev/null &')
            start = time.monotonic()
            while True:
                done = ssh(GEN, f'test -f {REMOTE}/evidence/{run_id}/DONE && echo done || echo running').strip()
                print(f'{run_id} {done} elapsed={round(time.monotonic() - start)}', flush=True)
                if done == 'done':
                    break
                if time.monotonic() - start > 360:
                    raise RuntimeError('generator timeout')
                time.sleep(15)
            out = ssh(SRV, f'bash {REMOTE}/server-arm.sh stop {run_id}', timeout=180)
            print(redact(out), flush=True)
    finally:
        for p in (a, b):
            if p is not None:
                p.terminate()
        try:
            cell_hold_release(run_id, runner)      # right after the cell, whatever happened
        except Exception as exc:  # noqa: BLE001
            print(redact(f'HOLD RELEASE FAILED for {run_id}: {exc}; run `cleanup` and check hold-status now'), file=sys.stderr, flush=True)
            dd = state()
            dd['paused'] = f'{run_id}: stop rule (i) the per-cell hold could not be cleared; clear it by hand and tell the run lead'
            save_state(dd)
    if return_after:
        cmd_next()
        return
    rec['end_utc'] = utc()
    rec['duration_s'] = round(time.monotonic() - t0)
    cmd_fetch()
    r = analyze.load_run(ROOT, run_id)
    rec.update({'valid': r.get('valid'), 'invalid_reasons': r.get('invalid_reasons'), 'oomkilled': r.get('oomkilled'),
                'generator_bound': r.get('generator_bound'), 'cotenant_starved': r.get('cotenant_starved'),
                'pass_833': r.get('pass_833'), 'pass_1667': r.get('pass_1667'),
                'hist': {'p99_ms': (r.get('hist') or {}).get('p99_ms'), 'overruns_window': (r.get('hist') or {}).get('overruns_window')}})
    d = state()
    d.setdefault('runs', []).append(rec)
    d['last_run_end_utc'] = rec['end_utc']
    if (r.get('cotenants_changed') or r.get('cotenants_unhealthy') or r.get('gen_cotenant_events')
            or r.get('gen_cotenants_unhealthy') or 'COTENANTS-CHANGED' in out):
        d.setdefault('notes', []).append(f'{run_id}: stop rule (b) co-tenant restart/health change ({utc()})')
        d['paused'] = f'{run_id}: stop rule (b) co-tenant restart/health change; manual look required'
    if not r.get('valid') and not r.get('oomkilled'):
        save(f'{SRV}/{run_id}/INVALID.txt', '; '.join(r.get('invalid_reasons') or []) + '\n')
    if r.get('oomkilled'):
        print(f'stop rule (d): OOM kill: memory-bound at {players} for {shape}; higher levels are not run', flush=True)
    if eff_gb(rec):
        print(f'stop rule (h): generator-bound at {players} for {shape}: not repeated; higher levels are not run', flush=True)
    save_state(d)
    analyze.print_run(r)
    if d.get('paused'):
        print('series PAUSED: ' + d['paused'] + ' (resume --note after a manual look)', flush=True)
    cmd_next()


def cmd_next():
    d = state()
    if d.get('paused'):
        slot_, run_id, why = None, None, 'PAUSED: ' + d['paused']
    else:
        slot_, run_id, why = next_cell(d)
    print(json.dumps({'next': run_id[len(PREFIX):] if run_id else None, 'run_id': run_id,
                      'slot': slot_[0] if slot_ else None, 'reason': why, 'now_utc': utc(),
                      'slot_end': slot_end().strftime('%Y-%m-%dT%H:%M:%SZ'),
                      'last_cell_end': last_cell_end().strftime('%H:%MZ'), 'cleanup_by': cleanup_by().strftime('%H:%MZ'),
                      'cell_sec_estimate': cell_sec(d)}, indent=2), flush=True)
    for shape in ('cpu050', 'cpu200'):
        V = analyze.levels([r for r in d.get('runs', []) if r.get('shape') == shape]).get(shape, {})
        if V:
            print(shape, {lvl: (v['833'], v['1667'], v.get('p99_med_ms')) for lvl, v in V.items()}, flush=True)


def cmd_slot():
    s, e = slot()
    print(json.dumps({'start': s.strftime('%Y-%m-%dT%H:%M:%SZ'), 'end': e.strftime('%Y-%m-%dT%H:%M:%SZ'),
                      'last_cell_end': last_cell_end().strftime('%Y-%m-%dT%H:%M:%SZ'),
                      'cleanup_by': cleanup_by().strftime('%Y-%m-%dT%H:%M:%SZ'),
                      'now': utc()}, indent=2), flush=True)


def cmd_a1_enable():
    """Amendment A1 (record 3.13), opt-in and post hoc: backfill `cotenant_starved` on the runs done so far
    (re-read from the evidence, same rule as analyze.py) and switch the scheduling to the A1 reading."""
    d = state()
    if d.get('a1'):
        print('A1 already enabled: ' + json.dumps(d['a1']), flush=True)
        return
    n = 0
    for rec in d.get('runs', []):
        if rec.get('generator_bound'):
            rec['cotenant_starved'] = bool(analyze.load_run(ROOT, rec['run']).get('cotenant_starved'))
            n += rec['cotenant_starved']
    d['a1'] = {'enabled_utc': utc(), 'runs_done': len(d.get('runs', [])), 'cotenant_starved_runs': n}
    d.setdefault('notes', []).append(f"Amendment A1 enabled ({utc()}) after {len(d.get('runs', []))} runs; {n} co-tenant-starved run(s)")
    save_state(d)
    print('A1 enabled: ' + json.dumps(d['a1']), flush=True)
    cmd_next()


def cmd_resume(note):
    """Only for stop rule (b) (co-tenant change). A host-busy cell never pauses the series."""
    if not note:
        raise RuntimeError('resume needs --note <what the manual look found>')
    d = state()
    d.setdefault('resumes', []).append({'utc': utc(), 'paused_was': d.get('paused'), 'note': note})
    d['paused'] = None
    save_state(d)
    cmd_next()


def cmd_fetch():
    """Evidence of each running host into <root>/<host>/ (named by host, never by role)."""
    for host in HOSTS:
        try:
            if not running(host):
                continue
            data = command(ssh_base() + ['ubuntu@' + addr(host), f'test -d {REMOTE}/evidence && tar -C {REMOTE} -czf - evidence']).stdout
        except (sp.CalledProcessError, RuntimeError, KeyError):
            print(f'fetch: no evidence on {host}', flush=True)
            continue
        with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tar:
            for member in tar.getmembers():
                if not member.isfile():
                    continue
                parts = Path(member.name).parts[1:]
                if not parts or '..' in parts or Path(member.name).is_absolute():
                    raise RuntimeError('unsafe remote evidence path')
                if parts[-1] in ('server.env', 'gen.env', 'samplers.pid'):
                    continue
                target = (ROOT / host).joinpath(*parts)
                target.parent.mkdir(parents=True, exist_ok=True)
                clean = redact(tar.extractfile(member).read().decode('utf-8', errors='replace')).encode()
                if len(clean) > 500000 and target.suffix in ('.log', '.txt', '.ndjson'):
                    target.with_suffix(target.suffix + '.gz').write_bytes(gzip.compress(clean, mtime=0))
                else:
                    target.write_bytes(clean)


def host_cleanup_script(host, d):
    pk = f"pkill -f '{REMOTE}/loadtest ' || true"
    if host == 'shared':
        # The shared VM runs no server container of ours: only read-only check, the env file and the session dir.
        return f'''{pk}
{docker_cmd()}
if $D inspect {CONTAINER} >/dev/null 2>&1; then echo container-PRESENT-UNEXPECTED; else echo container-absent; fi
for f in {REMOTE}/server.env {REMOTE}/gen.env; do test -e "$f" && shred -u "$f"; done; echo env-files-shredded
rm -rf -- {REMOTE}; test ! -e {REMOTE} && echo session-dir-absent
'''
    tag = ''
    if d.get('image_tag_on_separate'):
        tag = f'''{docker_cmd()}
$D image rm {PINNED_TAG} >/dev/null 2>&1 || true
if $D image inspect {PINNED_TAG} >/dev/null 2>&1; then echo image-tag-PRESENT; else echo image-tag-absent; fi
'''
    return f'''{pk}
if test -e {REMOTE}/server-arm.sh; then bash {REMOTE}/server-arm.sh cleanup; else
  {docker_cmd()}; $D rm -f {CONTAINER} >/dev/null 2>&1 || true; echo container-absent
  for f in {REMOTE}/server.env {REMOTE}/gen.env; do test -e "$f" && shred -u "$f"; done; echo env-files-shredded
  rm -rf -- {REMOTE}; test ! -e {REMOTE} && echo session-dir-absent
fi
{tag}'''


def clear_own_hold():
    hold = hold_path() or '/home/gha-runner/deploy-hold'
    return ssh('shared', f'''hold={shlex.quote(hold)}
if [ -e "$hold" ] && grep -qx 'owner={OWNER}' "$hold" && grep -qx 'task={TASK}' "$hold"; then
  sudo -u gha-runner rm -- "$hold"; test ! -e "$hold" && echo deploy-hold-absent
  printf 'hold_cleared_utc=%s\\n' "$(date -u +%FT%TZ)"
elif [ -e "$hold" ]; then echo 'hold-exists-not-ours-left-alone'; else echo deploy-hold-absent; fi
''', timeout=60)


def cmd_cleanup():
    """Container, env files, session dirs on both hosts, image tag, any hold of this task, then the UDP rule.
    The SSH rules stay: verify-cleanup needs them and revokes them last (retry defect, 4.5 item 5)."""
    d = state()
    if utcnow() > cleanup_by():
        print(f'WARNING: cleanup started after {cleanup_by():%H:%MZ}', flush=True)
    cmd_fetch()
    out = ''
    for host in HOSTS:
        try:
            if not running(host):
                out += f'## {host}\nnot running: nothing on the host to clean\n'
                continue
            o = ssh(host, host_cleanup_script(host, d), timeout=180)
        except Exception as exc:  # noqa: BLE001
            o = f'{host} cleanup FAILED: {exc}'
        out += f'## {host}\n{o}\n'
    save('cleanup/hosts.txt', out)
    print(redact(out), flush=True)
    o = clear_own_hold()
    save('cleanup/hold.txt', o)
    m = re.search(r'hold_cleared_utc=(\S+)', o)
    if m:
        d['hold_cleared_utc'] = m.group(1)
    save_state(d)
    # Runner units that were active at prepare must be active again (the gate resumes them within about 20 s).
    want = d.get('runner_units_active') or []
    snap = ''
    for _ in range(12):
        snap = runner_snapshot()
        if all(u in active_units(snap) for u in want):
            break
        time.sleep(10)
    save('cleanup/runners-restored.txt', snap)
    print(redact(snap), flush=True)
    cmd_revoke_rule('udp')


def cmd_revoke_rule(which='all'):
    if which not in ('udp', 'ssh', 'all'):
        raise RuntimeError('revoke-rule takes udp, ssh or all')
    p = private_state()
    report = json.loads((ROOT / 'cleanup/rules.json').read_text()) if (ROOT / 'cleanup/rules.json').exists() else {}
    rules = []
    if which in ('udp', 'all'):
        rules.append(('udp', p.get('udp_rule')))
    if which in ('ssh', 'all'):
        rules += [(f'ssh-{k}', v) for k, v in (p.get('ssh_rules') or {}).items()]
    for name, receipt in rules:
        if not receipt:
            continue
        if receipt['rule_ids']:
            try:
                aws('ec2', 'revoke-security-group-ingress', '--group-id', receipt['group_id'],
                    '--security-group-rule-ids', *receipt['rule_ids'])
            except sp.CalledProcessError as exc:
                if b'NotFound' not in (exc.stderr or b''):
                    raise
        rows = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + receipt['group_id'])['SecurityGroupRules']
        remaining = [r['SecurityGroupRuleId'] for r in rows if r['SecurityGroupRuleId'] in receipt['rule_ids']]
        report[name] = {'rules_created': len(receipt['rule_ids']), 'remaining': len(remaining), 'checked_utc': utc()}
        if remaining:
            save('cleanup/rules.json', json.dumps(report, indent=2) + '\n')
            raise RuntimeError(f'BLOCKED: temporary {name} rule still present')
    save('cleanup/rules.json', json.dumps(report, indent=2) + '\n')
    d = state()
    d['rules_revoked'] = report
    save_state(d)
    print(f'temporary {which} rules revoked; zero remain: ' + json.dumps(report), flush=True)


def cmd_finish_cloud():
    """Stop the separate host (if this session started it, or it runs) and verify `stopped`. Revokes the UDP
    rule again (idempotent). The shared VM is never stopped: there is no call for it."""
    final = stop_separate()
    cmd_revoke_rule('udp')
    d = state()
    d['separate_stopped_utc'] = utc()
    d['separate_final_state'] = final
    save_state(d)
    print(f'separate host verified {final} at {d["separate_stopped_utc"]}', flush=True)


def cmd_verify_cleanup():
    """Read everything back with the SSH rules still in place, THEN revoke the SSH rules and read them back."""
    d = state()
    inst = instances(refresh=True)
    final = {host: i['State']['Name'] for host, i in inst.items()}
    errors = []
    if final['separate'] != 'stopped':
        errors.append('separate host not stopped')
    if final['shared'] != 'running':
        errors.append('shared VM not running')
    hold_txt = (ROOT / 'cleanup/hold.txt').read_text() if (ROOT / 'cleanup/hold.txt').exists() else ''
    if 'deploy-hold-absent' not in hold_txt:
        errors.append('hold absence unproven')
    hosts = (ROOT / 'cleanup/hosts.txt').read_text() if (ROOT / 'cleanup/hosts.txt').exists() else ''
    shared_part = hosts.split('## separate', 1)[0]
    if d.get('prepare_utc'):
        for need in ('container-absent', 'env-files-shredded', 'session-dir-absent'):
            if need not in shared_part:
                errors.append('shared VM cleanup evidence missing: ' + need)
    if d.get('separate_started'):
        sep_part = hosts.split('## separate', 1)[1] if '## separate' in hosts else ''
        if 'session-dir-absent' not in sep_part:
            errors.append('separate host cleanup evidence missing: session-dir-absent')
        if d.get('image_tag_on_separate') and 'image-tag-absent' not in sep_part:
            errors.append('separate host image tag removal unproven')
    out = ssh('shared', f'''docker inspect {CONTAINER} >/dev/null 2>&1 && echo {CONTAINER}=PRESENT || echo {CONTAINER}=absent
test -e {REMOTE} && echo session-dir=PRESENT || echo session-dir=absent
pgrep -f '{REMOTE}/loadtest ' >/dev/null && echo loadtest=PRESENT || echo loadtest=absent
for f in {shlex.quote(hold_path() or '/home/gha-runner/deploy-hold')} /home/gha-runner/deploy-hold; do test -e "$f" && sed -n 's/^owner=/hold-owner=/p' "$f"; done; true
{RUNNERS_SH}
''')
    save('cleanup/verify-shared.txt', out)
    if 'PRESENT' in out or f'hold-owner={OWNER}' in out:
        errors.append('shared VM still has session state: ' + out.replace('\n', ' '))
    for u in d.get('runner_units_active') or []:
        if u not in active_units(out):
            errors.append(f'runner unit not active again: {u.split(".")[-2]}')
    p = private_state()
    if p.get('udp_rule'):
        rows = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + p['udp_rule']['group_id'])['SecurityGroupRules']
        if any(r['SecurityGroupRuleId'] in p['udp_rule']['rule_ids'] for r in rows):
            errors.append('udp rule remains')
    # Everything that needs SSH is read. Now the SSH rules go, and are read back.
    try:
        cmd_revoke_rule('ssh')
    except Exception as exc:  # noqa: BLE001
        errors.append(f'ssh rule revoke failed: {exc}')
    d = state()
    d['final_instances'] = final
    d['cleanup_verified'] = not errors
    d['cleanup_verified_utc'] = utc()
    d['rules_zero_utc'] = utc() if not errors else None
    d['window'] = {k: d.get(k) for k in ('arm_decision_utc', 'first_run_start_utc', 'last_run_end_utc',
                                          'hold_cleared_utc', 'separate_start_utc', 'separate_stopped_utc', 'rules_zero_utc')}
    save_state(d)
    save('cleanup/verify.txt', json.dumps({'final_instances': final, 'errors': errors, 'window': d['window']}, indent=2) + '\n')
    if errors:
        raise RuntimeError('cleanup NOT verified: ' + '; '.join(errors) + ' (the SSH rules were revoked anyway)')
    banner('CLEANUP VERIFIED\n' + '\n'.join(f'{k} = {v}' for k, v in d['window'].items()))


MONEY_PATTERNS = [
    # Currency symbols before a number; a bare $ only with cents or two or more digits ($1 is shell).
    re.compile(r'(?i)(?:US\$|€|£)\s?\d|\$\s?\d+\.\d{2}\b|\$\s?\d{2,}'),
    re.compile(r'(?i)\b\d[\d,]*(?:\.\d+)?\s?(?:USD|EUR|dollars?)\b'),
    re.compile(r'(?i)\bcredits?\b\W{0,3}(?:remaining|balance|amount|left)?\W{0,3}\d'),
    re.compile(r'(?i)"(?:remainingCredits?|creditBalance|amount|cost|price)"'),
]


def cmd_audit():
    """Grep the results dir, the record and the helper sources for leaks; must print zero hits before a commit."""
    targets = [p for p in ROOT.rglob('*') if p.is_file()] if ROOT.exists() else []
    targets += [p for p in HERE.rglob('*') if p.is_file() and p.suffix in ('.py', '.sh', '.md', '.json', '.txt')]
    if RECORD.exists():
        targets.append(RECORD)
    values = private_values()
    for v in list(values):
        if re.fullmatch(r'(?:\d{1,3}\.){3}\d{1,3}', v):
            parts = [int(x) for x in v.split('.')]
            values += [''.join(f'{x:02x}' for x in parts), ''.join(f'{x:02X}' for x in reversed(parts))]
    hits = []
    for p in targets:
        if '__pycache__' in p.parts:
            continue
        raw = p.read_bytes()
        text = (gzip.decompress(raw) if p.suffix == '.gz' else raw).decode('utf-8', errors='replace')
        rel = p.relative_to(REPO) if REPO in p.parents else p
        for v in values:
            if v in text:
                hits.append(f'{rel}: known private value')
        for rx, rep in LEAK_PATTERNS:
            for m in rx.finditer(text):
                if rep == '<redacted-ip>' and m[0] in KEEP_IPS:
                    continue
                if rep.endswith('<secret>') and m[0].endswith('=<secret>'):
                    continue
                hits.append(f'{rel}: {rep} pattern')
                break
        if p.name in ('server.env', 'gen.env', 'receipts.json', 'values.json'):
            hits.append(f'{rel}: private file in tree')
        if re.search(r'(?i)\$\s?\d+(?:\.\d+)?\s*(?:/\s*(?:h|hr|hour|mo|month))', text):
            hits.append(f'{rel}: price-like text')
        for rx in MONEY_PATTERNS:
            if p.suffix == '.py' and p.parent == HERE:
                break   # the patterns themselves live in this file
            if rx.search(text):
                hits.append(f'{rel}: money or credit amount')
                break
    print(f'audit: {len(targets)} files, {len(hits)} hits', flush=True)
    for h in sorted(set(hits)):
        print('  ' + h)
    if hits:
        raise SystemExit(1)


def cmd_analyze():
    s = analyze.summary(ROOT)
    (ROOT / 'summary.json').write_text(json.dumps(s, indent=2, default=str) + '\n', encoding='utf-8', newline='\n')
    analyze.main([str(ROOT)])


def pull_option(argv, name):
    """Remove `name value` from argv and return the value (or None)."""
    if name not in argv:
        return None
    i = argv.index(name)
    if i + 1 >= len(argv):
        sys.exit(f'{name} needs a value')
    v = argv[i + 1]
    del argv[i:i + 2]
    return v


def main(argv):
    argv = list(argv)
    s_arg, e_arg = pull_option(argv, '--slot-start'), pull_option(argv, '--slot-end')
    if not argv:
        print(__doc__)
        return 2
    cmd, rest = argv[0], argv[1:]
    ROOT.mkdir(parents=True, exist_ok=True)
    if s_arg or e_arg:
        if not (s_arg and e_arg):
            sys.exit('--slot-start and --slot-end go together')
        set_slot(s_arg, e_arg, note=f'passed with `{cmd}`')
    opt = lambda name: rest[rest.index(name) + 1] if name in rest else None  # noqa: E731
    table = {
        'inspect': cmd_inspect, 'build': cmd_build, 'next': cmd_next, 'fetch': cmd_fetch, 'cleanup': cmd_cleanup,
        'revoke-rule': lambda: cmd_revoke_rule(rest[0] if rest else 'all'),
        'finish-cloud': cmd_finish_cloud, 'verify-cleanup': cmd_verify_cleanup,
        'audit': cmd_audit, 'analyze': cmd_analyze, 'hold-status': hold_status, 'wait-for-hold': wait_for_hold,
        'authorize-ssh': lambda: cmd_authorize_ssh(rest[0] if rest else 'shared'),
        'prepare': cmd_prepare, 'slot': cmd_slot,
        'run': lambda: cmd_run(rest[0]),
        'resume': lambda: cmd_resume(opt('--note')),
        'stacks-stop': lambda: cmd_stacks_stop(opt('--projects') or ''),
        'window-hold': window_hold_set,
        'stacks-restore': cmd_stacks_restore,
    }
    if cmd not in table:
        print(__doc__)
        return 2
    try:
        table[cmd]()
    except sp.CalledProcessError as exc:
        print(redact((exc.stdout or b'').decode(errors='replace')), flush=True)
        print(redact((exc.stderr or b'').decode(errors='replace')), file=sys.stderr, flush=True)
        return exc.returncode or 1
    except Exception as exc:  # noqa: BLE001
        print(redact(f'{type(exc).__name__}: {exc}'), file=sys.stderr, flush=True)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
