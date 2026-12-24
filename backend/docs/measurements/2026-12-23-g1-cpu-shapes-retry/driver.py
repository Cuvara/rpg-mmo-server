#!/usr/bin/env python3
"""g1-retry (2026-12-23) workstation driver. Record: backend/docs/measurements/2026-12-23-g1-cpu-shapes-retry.md.

Copy of backend/docs/measurements/2026-12-23-g1-cpu-shapes/driver.py adapted to every decision of the
retry design: run-id prefix g1csr-20261223- (rv- for the reversal arm), a deploy hold for the whole
session (expires 13:00Z), the mechanical arm gate, the interleaved order with the 12:35Z stop rule,
the 3-check per-cell gate without pause, and the reversal arm (2026-12-16-g1-ab.md roles).

Hosts are named, never roles. `shared` is the shared test VM (m7i-flex.large), `separate` the
separate host (c7i-flex.large). Each arm maps them to server and generator:
  primary   server = shared,   generator = separate   (the first record's roles)
  reversal  server = separate, generator = shared     (the G1 A/B roles)
Only the separate host is ever started or stopped; no code path starts, stops or restarts the
shared VM, whatever the environment says (the two ids must differ, and start/stop read only
G1CSR_SEPARATE_INSTANCE).

Environment (nothing identifying is in this file):
  G1CSR_SHARED_INSTANCE    instance id of the shared test VM
  G1CSR_SEPARATE_INSTANCE  instance id of the separate host
  SSH_KEY                  path of the SSH private key for both hosts
  AWS_REGION               region (or the AWS CLI default)
  G1CSR_RESULTS            optional: results dir (default: <short sha of the pre-registration commit>/)
  G1CSR_PRIVATE_DIR        optional: unredacted receipts outside the repo (default: $TEMP/g1csr-private-20261223)

Commands (order: README.md):
  inspect | authorize-ssh [shared|separate] | build | prepare | arm-gate | next | run <cell>
  hold-status | wait-for-hold | fetch | cleanup | revoke-rule | finish-cloud | verify-cleanup | audit | analyze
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

RECORD = REPO / 'backend/docs/measurements/2026-12-23-g1-cpu-shapes-retry.md'
REMOTE = '/home/ubuntu/g1-cpu-shapes-retry-20261223'
UPLOAD = '/tmp/g1csr-upload-20261223'
OWNER = TASK = 'g1-retry'
PREFIX = analyze.PREFIX
RV = analyze.RV
GH_REPO = 'Cuvara/rpg-mmo-server'
UDP_PORT, MET_PORT, LOCAL_RELAY = 9600, 9601, 19601
# Loopback port of the metrics relay on the generator host: 9101 on the separate host (primary, as
# the first record), 19601 on the shared VM (reversal; 9101 there belongs to the stack).
GEN_MPORT = {'primary': 9101, 'reversal': 19601}
RULE_DESC = 'temp g1-retry 2026-12-23'
CONTAINER = 'g1cs-gs'
PINNED_TAG = 'g1csr/gameserver:pinned'     # reversal only, on the separate host
# Pinned image (design 1, unchanged from the first record).
IMAGE_ID = 'sha256:b876911483e3227fe8312407704a0717b3fd5151c1883fcf562dbde70aca92ab'  # deviation 1: stack id re-read 11:37Z, record 2.1
IMAGE_REVISION = '2a109c4ff3d0b49a24fb97da137511f661554f8f'
# VM slot granted by the parent: 11:30Z to 13:00Z HARD END (design 2 and 4).
UTC = dt.timezone.utc
SLOT_START = dt.datetime(2026, 12, 23, 11, 30, tzinfo=UTC)
HOLD_END = dt.datetime(2026, 12, 23, 13, 0, tzinfo=UTC)
LAST_CELL_END = dt.datetime(2026, 12, 23, 12, 35, tzinfo=UTC)
CLEANUP_BY = dt.datetime(2026, 12, 23, 12, 40, tzinfo=UTC)
CELL_SEC_MIN = 170          # planning estimate per run; the driver uses max(this, median observed)
ARM_GATE_CHECKS, CELL_GATE_CHECKS, GATE_EVERY = 5, 3, 60
FREE_TYPES = ('m7i-flex.large', 'c7i-flex.large')
SHAPES = analyze.SHAPES
HOSTS = ('shared', 'separate')
ENV_OF = {'shared': 'G1CSR_SHARED_INSTANCE', 'separate': 'G1CSR_SEPARATE_INSTANCE'}

# Reused binary of the first session (lead change: no local go build).
BIN = Path(os.environ.get('TEMP', '/tmp')) / 'g1cs-20261223-loadtest'
BIN_SHA256 = 'a901d5dcc383751779b7461435646797a5e1419851603c3ed1b423dced78a6c2'
BIN_SOURCE = 'fb5e8011'
PRIV = Path(os.environ.get('G1CSR_PRIVATE_DIR') or Path(os.environ.get('TEMP', '/tmp')) / 'g1csr-private-20261223')


def results_dir():
    if os.environ.get('G1CSR_RESULTS'):
        return Path(os.environ['G1CSR_RESULTS'])
    sha = sp.run(['git', '-C', str(REPO), 'log', '-n1', '--diff-filter=A', '--format=%h', '--', str(RECORD)],
                 capture_output=True, text=True).stdout.strip()
    if not sha:
        sys.exit('the pre-registration commit of the record is not found; commit it first or set G1CSR_RESULTS')
    return REPO / f'backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/{sha[:7]}'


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


def arm_of(d):
    return d.get('arm') or 'primary'


def server_host(d):
    """Server host of the arm. Before the arm decision the shared VM serves the arm-gate container."""
    return analyze.hosts(arm_of(d))[0]


def gen_host(d):
    return analyze.hosts(arm_of(d))[1]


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
        sys.exit('G1CSR_SHARED_INSTANCE and G1CSR_SEPARATE_INSTANCE must differ')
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
    for name in ('G1CSR_SHARED_INSTANCE', 'G1CSR_SEPARATE_INSTANCE', 'SSH_KEY'):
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


def save_state(d):
    save('session-state.json', json.dumps(d, indent=2) + '\n')


def private_state():
    p = PRIV / 'receipts.json'
    return json.loads(p.read_text()) if p.exists() else {}


def save_private(d):
    PRIV.mkdir(parents=True, exist_ok=True)
    (PRIV / 'receipts.json').write_text(json.dumps(d, indent=2))


# ---------------------------------------------------------------- CI checks, hold, runner state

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
    """Holds on the shared VM (the hold always lives there, in both arms)."""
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
        if utcnow() + dt.timedelta(minutes=30) > LAST_CELL_END:
            raise RuntimeError('BLOCKED: another lane still holds the VM and less than 30 min of the slot is left')
        time.sleep(120)


def hold_left_sec():
    hold = state()['hold_file']
    out = ssh('shared', f'''set -e
grep -qx 'owner={OWNER}' {shlex.quote(hold)}
grep -qx 'task={TASK}' {shlex.quote(hold)}
expires=$(sed -n 's/^expires=//p' {shlex.quote(hold)})
echo $(( $(date -u -d "$expires" +%s) - $(date -u +%s) ))
''')
    return int(out.strip().splitlines()[-1])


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


def runner_state(tag):
    """Design 2: per runner unit is-active and the .paused marker, plus Runner.Worker count."""
    out = ssh('shared', f'echo "observed_utc=$(date -u +%FT%TZ)"\n{RUNNERS_SH}', timeout=60)
    save(f'shared/runners/{tag}.txt', out)
    return out


# Post-data tooling fix (2026-12-23, ci-runner-gate-race): the unit= lines above print the FULL unit name
# (actions.runner.Cuvara.cuvara-vm-N.service), and the first host-gate check waits for no Runner.Worker.
WORKER_WAIT_MAX_SEC = 1200
WORKER_WAIT_EVERY_SEC = 15


def wait_no_worker(label):
    """Wait until no Runner.Worker runs on the shared VM; BLOCKED after WORKER_WAIT_MAX_SEC."""
    t0 = time.monotonic()
    n = 0
    while True:
        n += 1
        out = runner_state(f'worker-wait-{label}-{n}')
        m = re.search(r'runner_worker_processes=(\d+)', out)
        workers = int(m.group(1)) if m else -1
        if workers == 0:
            print(f'runner worker wait {n}: no Runner.Worker running', flush=True)
            return out
        waited = round(time.monotonic() - t0)
        print(f'runner worker wait {n}: Runner.Worker count {workers}, waited {waited} s of {WORKER_WAIT_MAX_SEC} s', flush=True)
        if waited >= WORKER_WAIT_MAX_SEC:
            raise RuntimeError(f'BLOCKED: Runner.Worker still running after {waited} s (count {workers}); '
                               'no host-gate check taken')
        time.sleep(WORKER_WAIT_EVERY_SEC)


def runners_after_hold():
    """After the hold is set: wait up to 60 s for ci-runner-gate (20 s timer) to pause the runners."""
    out = ''
    for _ in range(7):
        out = runner_state('hold')
        if 'active=active' not in out:
            break
        time.sleep(10)
    save('runners.txt', out)
    print(redact(out), flush=True)
    return out


# ---------------------------------------------------------------- order and bracket rule (design 4)

def base_slots(shape):
    lv = (25, 50, 100) if shape == 'cpu050' else (100, 150, 200)
    return [(shape, x) for x in lv + tuple(reversed(lv)) + lv]


def extras(shape, V):
    """Bracket levels to add from the verdicts so far (pre-registered rule; mechanical; unchanged)."""
    f = analyze.fails
    ex = []
    if shape == 'cpu050':
        v = V.get(100)
        if not v or 'incomplete' in (v['833'], v['1667']):
            return []
        if f(v['833']):
            ex.append(75)
            if v['1667'] == 'pass':
                ex.append(125)
        elif v['833'] == 'pass':
            ex.append(150)
            v150 = V.get(150)
            if v150 and (f(v150['833']) or f(v150['1667'])):
                ex.append(125)
    else:
        v = V.get(200)
        if not v or 'incomplete' in (v['833'], v['1667']):
            return []
        if v['833'] == 'pass':
            ex.append(250)
        elif f(v['833']):
            v150 = V.get(150)
            if v150 and f(v150['833']):
                ex.append(125)
        if v['1667'] == 'pass' and 250 not in ex:
            ex.append(250)
    return ex


def memory_bound(shape, runs):
    lv = [r['players'] for r in runs if r.get('shape') == shape and r.get('kind') == 'cell' and r.get('oomkilled')]
    return min(lv) if lv else None


def slot_runs(runs, slot_id):
    return [r for r in runs if r.get('slot') == slot_id]


def slot_done(rs):
    """A slot is settled by one valid run, an OOM result, or a first INVALID run plus its one repeat.
    A NOT_RUN (host busy) cell is settled through d['skipped'] (design 4: no pause, next cell)."""
    real = [r for r in rs if not r.get('not_run')]
    return any(r.get('valid') or r.get('oomkilled') for r in real) or len(real) >= 2


def plan(d):
    """Ordered list of (slot_id, shape, players, reserved) given the results so far (design 4):
    c0-idle-r1, anchor r1, cpu050 asc, cpu200 asc, anchor r2, cpu050 desc, cpu200 desc, cpu050 asc,
    cpu200 asc, bracket extras (cpu050 then cpu200, three runs each), anchor r3, c0-idle-r2."""
    runs = d.get('runs', [])
    out = [('c0-r1', 'cpu100', 0, False), ('anchor-1', 'cpu100', 100, False)]
    slots = {s: base_slots(s) for s in ('cpu050', 'cpu200')}

    def rnd(r):
        return [(f'{s}-base-{i}', s, slots[s][i][1], False) for s in ('cpu050', 'cpu200') for i in range(3 * r, 3 * r + 3)]
    out += rnd(0)
    out.append(('anchor-2', 'cpu100', 100, False))
    out += rnd(1) + rnd(2)
    for shape in ('cpu050', 'cpu200'):
        V = analyze.levels([r for r in runs if r.get('shape') == shape]).get(shape, {})
        base_done = all(slot_done(slot_runs(runs, f'{shape}-base-{i}')) or f'{shape}-base-{i}' in d.get('skipped', {})
                        for i in range(9))
        if base_done:
            for lvl in extras(shape, V):
                out += [(f'{shape}-x{lvl}-{k}', shape, lvl, False) for k in range(3)]
    out.append(('anchor-3', 'cpu100', 100, True))
    out.append(('c0-r2', 'cpu100', 0, True))
    # (d) memory-bound: higher levels of that shape are not run.
    mb = {s: memory_bound(s, runs) for s in SHAPES}
    return [(sid, s, p, res) for sid, s, p, res in out if not (mb.get(s) and s != 'cpu100' and p > mb[s])]


def cell_sec(d):
    dur = [r['duration_s'] for r in d.get('runs', []) if r.get('duration_s')]
    return max(CELL_SEC_MIN, int(st.median(dur)) if dur else 0)


def run_id_for(d, shape, players):
    kind = 'c0-idle' if players == 0 else f'{shape}-p{players:03d}'
    k = 1 + sum(1 for r in d.get('runs', []) if r.get('cell') == kind)
    return f'{PREFIX}{RV if arm_of(d) == "reversal" else ""}{kind}-r{k}', kind


def next_cell(d, now=None):
    """(slot, run id, reason) of the next run, or (None, None, reason) when the series is over.
    Stop rule (a): a cell starts only if it, anchor r3 and c0-idle-r2 all end by 12:35Z."""
    now = now or utcnow()
    runs = d.get('runs', [])
    if d.get('arm') not in ('primary', 'reversal'):
        return None, None, 'no arm decided (run arm-gate first)' if not d.get('arm') else f'arm {d["arm"]}: no runs'
    sec = cell_sec(d)
    todo = [x for x in plan(d) if not slot_done(slot_runs(runs, x[0])) and x[0] not in d.get('skipped', {})]
    if not todo:
        return None, None, 'series complete'
    reserved_left = [x for x in todo if x[3]]
    for sid, shape, players, reserved in todo:
        if reserved:
            # A reserved cell needs itself plus every reserved cell after it.
            after = [x for x in reserved_left if plan(d).index(x) >= [p[0] for p in plan(d)].index(sid)]
            need = sec * len(after)
        else:
            need = sec * (1 + len(reserved_left))
        if now + dt.timedelta(seconds=need) > LAST_CELL_END:
            continue
        rid, _ = run_id_for(d, shape, players)
        return (sid, shape, players), rid, 'next in the pre-registered order'
    return None, None, f'stop rule (a): no remaining cell can end before {LAST_CELL_END:%H:%MZ}'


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
    """Mark every slot that can no longer run before LAST_CELL_END as NOT_RUN (stop rule (a))."""
    runs = d.get('runs', [])
    skipped = d.setdefault('skipped', {})
    for sid, shape, players, _ in plan(d):
        if not slot_done(slot_runs(runs, sid)) and sid not in skipped:
            skipped[sid] = {'shape': shape, 'players': players, 'reason': 'NOT RUN: stop rule (a), slot time', 'utc': utc()}
    save_state(d)


# ---------------------------------------------------------------- commands

def cmd_inspect():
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
    out = ssh('shared', f'''set -e
hostname
echo ---
docker inspect rpg-gameserver --format 'stack_image={{{{.Image}}}} nanocpus={{{{.HostConfig.NanoCpus}}}} memory={{{{.HostConfig.Memory}}}}'
docker image inspect {IMAGE_ID} --format 'pinned id={{{{.Id}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}} repodigests={{{{json .RepoDigests}}}}'
if ss -Hlun 'sport = :{UDP_PORT}' | grep -q .; then echo 'udp-{UDP_PORT}=IN-USE'; else echo 'udp-{UDP_PORT}=free'; fi
if ss -Hltn 'sport = :{MET_PORT}' | grep -q .; then echo 'tcp-{MET_PORT}=IN-USE'; else echo 'tcp-{MET_PORT}=free'; fi
if ss -Hltn 'sport = :{GEN_MPORT["reversal"]}' | grep -q .; then echo 'tcp-{GEN_MPORT["reversal"]}=IN-USE'; else echo 'tcp-{GEN_MPORT["reversal"]}=free'; fi
if docker inspect {CONTAINER} >/dev/null 2>&1; then echo '{CONTAINER}=PRESENT'; else echo '{CONTAINER}=absent'; fi
test -e {REMOTE} && echo 'session-dir=PRESENT' || echo 'session-dir=absent'
echo '--- docker ps -a'
docker ps -a --format '{{{{.Names}}}} {{{{.Status}}}} {{{{.RunningFor}}}}'
echo '--- load'
cat /proc/loadavg
uptime
df -h / | tail -1
''')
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
    for flag in (f'udp-{UDP_PORT}=IN-USE', f'tcp-{MET_PORT}=IN-USE', f'{CONTAINER}=PRESENT', 'session-dir=PRESENT'):
        if flag in out:
            problems.append(flag)
    if f'tcp-{GEN_MPORT["reversal"]}=IN-USE' in out:
        print(f'NOTE: tcp {GEN_MPORT["reversal"]} in use on the shared VM: the reversal relay would be refused', flush=True)
    if f'revision={IMAGE_REVISION}' not in out:
        problems.append('pinned image absent or revision label differs')
    print('inspect: ' + ('OK' if not problems else 'BLOCKED: ' + '; '.join(problems)), flush=True)


def cmd_authorize_ssh(host='shared'):
    if host not in HOSTS:
        raise RuntimeError('authorize-ssh takes shared or separate')
    if utcnow() < SLOT_START:
        raise RuntimeError(f'BLOCKED: authorize-ssh refuses before {SLOT_START:%H:%M:%SZ} (VM slot)')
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
    d.setdefault('ssh_rules', {})[host] = {'rules_created': len(ids), 'created_utc': utc(), 'description': RULE_DESC}
    save_state(d)
    save(f'ssh-access-{host}.json', json.dumps({'existing_rule_covers_operator': False, 'rules_created': len(ids),
                                                'created_utc': utc()}, indent=2) + '\n')
    print(f'{host}: temporary SSH /32 rule created ({len(ids)}); ids kept outside the repo', flush=True)


def cmd_build():
    """Binary reuse check (lead change, binding): no local go build. The first session's binary,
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
         f'reused=first g1-cpu-shapes session binary (no local build; lead change, parent memory rule)\n'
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
    """Design 5: the reversal only inside the AWS free plan. Writes only the plan type and status and
    the FreeTierEligible booleans; no credit amount, money figure or date is recorded."""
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
    out['reversal_allowed'] = bool(out['accountPlanType'] == 'FREE' and out['accountPlanStatus'] == 'ACTIVE'
                                   and all(out['FreeTierEligible'].get(t) is True for t in FREE_TYPES))
    save('free-plan.json', json.dumps(out, indent=2) + '\n')
    print('free plan: ' + json.dumps(out), flush=True)
    return out


def set_hold(d):
    hold = hold_path()
    expires = HOLD_END.strftime('%Y-%m-%dT%H:%M:%SZ')
    out = ssh('shared', f'''set -e
test ! -e {shlex.quote(hold)}
test ! -e /home/gha-runner/deploy-hold
printf 'owner={OWNER}\\ntask={TASK}\\nexpires=%s\\n' {expires} | sudo -u gha-runner sh -c 'umask 0027; set -C; cat > "$1"' sh {shlex.quote(hold)}
cat {shlex.quote(hold)}
printf 'hold_set_utc=%s\\n' "$(date -u +%FT%TZ)"
''')
    hold_set = re.search(r'hold_set_utc=(\S+)', out).group(1)
    d.update({'hold_file': hold, 'hold_acquired': True, 'hold_set_utc': hold_set, 'hold_expires': expires})
    save_state(d)
    save('deploy-hold.txt', out)
    banner(f'DEPLOY HOLD SET {hold_set} (expires {expires}) - send this to the run lead')


def cmd_prepare():
    """Design 2: hold for the whole session, then the shared VM's session dir for the arm gate."""
    now = utcnow()
    if now < SLOT_START:
        raise RuntimeError(f'BLOCKED: prepare refuses before {SLOT_START:%H:%M:%SZ} (now {now:%H:%M:%SZ})')
    if now >= LAST_CELL_END:
        raise RuntimeError(f'BLOCKED: no cell can end before {LAST_CELL_END:%H:%MZ}')
    d = state()
    if d.get('hold_acquired') or d.get('prepare_utc'):
        raise RuntimeError('BLOCKED: session already prepared')
    check_binary()
    init = json.loads((ROOT / 'initial-instances.json').read_text())
    if init.get('separate') != 'stopped' or init.get('shared') != 'running':
        raise RuntimeError('BLOCKED: run inspect first (shared running, separate stopped)')
    busy = ci_busy('prepare')
    if busy:
        raise RuntimeError('BLOCKED: stop rule (c): ' + ','.join(busy))
    out = ssh('shared', '''echo "observed_utc=$(date -u +%FT%TZ)"
echo '--- docker ps -a'
docker ps -a --format '{{.Names}} {{.Status}} {{.RunningFor}}'
echo '--- load'
cat /proc/loadavg
''')
    save('session/prepare-shared-docker-ps.txt', out)
    print(redact(out), flush=True)
    d['free_plan'] = free_plan_check()['reversal_allowed']
    save_state(d)
    wait_for_hold()
    # Image: pinned id present with the pinned revision; a moved stack image must be ancestor-or-equal of origin/develop.
    out = ssh('shared', f'''set -e
docker image inspect {IMAGE_ID} --format 'id={{{{.Id}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}}'
s=$(docker inspect rpg-gameserver --format '{{{{.Image}}}}')
docker image inspect "$s" --format 'stack_id={{{{.Id}}}} stack_revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}}'
''')
    if f'revision={IMAGE_REVISION}' not in out:
        raise RuntimeError('BLOCKED: pinned image missing or revision differs')
    srev = re.search(r'stack_revision=(\S+)', out)
    if srev and srev.group(1) != IMAGE_REVISION:
        anc = sp.run(['git', '-C', str(REPO), 'merge-base', '--is-ancestor', srev.group(1), 'origin/develop'])
        if anc.returncode != 0:
            raise RuntimeError('BLOCKED: the stack image moved to a revision that is not an ancestor-or-equal of origin/develop')
    save('session/image-check.txt', out)
    d.update({'separate_started': False, 'runs': [], 'skipped': {}, 'arm': None, 'prepare_utc': utc()})
    set_hold(d)
    try:
        runners_after_hold()
        remember(addr('shared'), private_addr('shared'))
        # server-arm.sh setup refuses an existing session dir, so the script travels through /tmp first.
        ssh('shared', f'mkdir -p {UPLOAD}')
        command(['scp', '-i', need_env('SSH_KEY'), '-o', 'BatchMode=yes', str(HERE / 'server-arm.sh'),
                 f'ubuntu@{addr("shared")}:{UPLOAD}/server-arm.sh'])
        out = ssh('shared', f'''set -e
bash {UPLOAD}/server-arm.sh setup {IMAGE_ID} {private_addr('shared')}
mv {UPLOAD}/server-arm.sh {REMOTE}/server-arm.sh; rmdir {UPLOAD}
chmod 700 {REMOTE}/server-arm.sh
bash {REMOTE}/server-arm.sh facts
''')
        save('session/shared-setup.txt', out)
        d = state()
        d['prepared_shared'] = True
        save_state(d)
        cmd_fetch()
    except Exception:
        print('prepare failed after the hold was taken: run `cleanup`, `finish-cloud`, `verify-cleanup` now', file=sys.stderr)
        raise
    print('prepared: hold set, runner state recorded, shared VM session dir and env files written; next: arm-gate', flush=True)


def gate_check(host, run_id, n):
    out = ssh(host, f'bash {REMOTE}/server-arm.sh gate {run_id} {n}', timeout=120)
    lines = out.splitlines()
    g = analyze.gate_figures(out, lines[-2] if len(lines) >= 2 else '')
    return g


def cmd_arm_gate():
    """Design 3: up to 5 host-gate checks, 60 s apart, on the shared VM with an idle cpu100 container.
    Any pass -> primary arm; 5 fails -> reversal if the free-plan check passed; else UNKNOWN and stop."""
    d = state()
    if not d.get('prepared_shared') or d.get('arm'):
        raise RuntimeError('BLOCKED: arm-gate needs a prepared session with no arm decided')
    cpus, mem = SHAPES['cpu100'][0], SHAPES['cpu100'][1]
    first = f'{PREFIX}gate-1'
    wait_no_worker('arm-gate')
    print(redact(ssh('shared', f'bash {REMOTE}/server-arm.sh start {first} {cpus} {mem}', timeout=240)), flush=True)
    checks, decision = [], None
    for n in range(1, ARM_GATE_CHECKS + 1):
        rid = f'{PREFIX}gate-{n}'
        runner_state(rid)
        g = gate_check('shared', rid, 1)
        g['check'] = rid
        checks.append(g)
        print(f'arm gate {n}/{ARM_GATE_CHECKS}: busy median {g["busy_med"]} (<= 40), load1 {g["load1"]} (<= 3.0) -> '
              f'{"PASS" if g["pass"] else "fail"}', flush=True)
        if g['pass']:
            decision = 'primary'
            break
        if n < ARM_GATE_CHECKS:
            time.sleep(GATE_EVERY - 20)
    ssh('shared', f'bash {REMOTE}/server-arm.sh stop {first}', timeout=180)
    if decision is None:
        decision = 'reversal' if d.get('free_plan') else 'unknown-free-plan'
    d = state()
    d['arm'] = decision
    d['arm_decision_utc'] = utc()
    d['arm_gate'] = [{k: c.get(k) for k in ('check', 'busy_med', 'load1', 'pass')} for c in checks]
    save_state(d)
    save('arm-decision.json', json.dumps({'decision': decision, 'utc': d['arm_decision_utc'], 'checks': d['arm_gate'],
                                          'free_plan_reversal_allowed': d.get('free_plan')}, indent=2) + '\n')
    banner(f'ARM DECISION {decision} at {d["arm_decision_utc"]} - send this to the run lead')
    cmd_fetch()
    if decision == 'primary':
        setup_primary()
    elif decision == 'reversal':
        setup_reversal()
    else:
        print('reversal refused: the free-plan check did not pass. Record the reversal UNKNOWN (free plan) and '
              'run cleanup, finish-cloud, verify-cleanup now.', flush=True)
        return
    cmd_next()


def setup_generator(gen, srv):
    """Generator session on `gen`: loadtest binary, gen-arm.sh, and gen.env piped from the server host."""
    out = ssh(gen, f'''set -e
hostname
echo ---
mkdir -p {REMOTE}/evidence/session; chmod 700 {REMOTE}
if ss -Hltn 'sport = :{GEN_MPORT[arm_of(state())]}' | grep -q .; then echo 'BLOCKED: generator 127.0.0.1:{GEN_MPORT[arm_of(state())]} in use' >&2; exit 75; fi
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


def setup_primary():
    """Primary arm: shared VM = server (already set up by prepare), separate host = generator."""
    ensure_ssh('separate')
    start_separate()
    udp_rule('shared', 'separate')
    setup_generator('separate', 'shared')
    d = state()
    d['prepared'] = True
    save_state(d)
    cmd_fetch()
    print('primary arm prepared: separate host running as generator, UDP rule on the shared VM group', flush=True)


def docker_cmd():
    return 'if docker info >/dev/null 2>&1; then D="docker"; else D="sudo -n docker"; fi'


def setup_reversal():
    """Reversal arm (design 5): separate host = server, shared VM = generator."""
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
        d['arm'] = 'unknown-separate-host'
        d['arm_unknown_reason'] = 'separate host check failed: ' + ','.join(bad)
        save_state(d)
        raise RuntimeError('UNKNOWN: ' + d['arm_unknown_reason'] + ' (no installs); run cleanup, finish-cloud, verify-cleanup')
    port = GEN_MPORT['reversal']
    if f'tcp-{port}=free' not in ssh('shared', f"if ss -Hltn 'sport = :{port}' | grep -q .; then echo tcp-{port}=IN-USE; else echo tcp-{port}=free; fi"):
        raise RuntimeError(f'BLOCKED: tcp {port} in use on the shared VM (reversal metrics relay)')
    # Image transfer host to host through the workstation SSH pipes (2026-12-16-g1-ab/control.py).
    t0 = utc()
    source = sp.Popen(ssh_base() + ['ubuntu@' + addr('shared'), f'docker save {IMAGE_ID}'], stdout=sp.PIPE, stderr=sp.PIPE)
    target = sp.run(ssh_base() + ['ubuntu@' + addr('separate'), f'{docker_cmd()}; $D load'], stdin=source.stdout,
                    capture_output=True, timeout=1200)
    source.stdout.close()
    if source.wait() != 0 or target.returncode != 0:
        raise RuntimeError('BLOCKED: docker save | docker load failed: ' + target.stderr.decode(errors='replace')[-300:])
    out = ssh('separate', f'''set -e
{docker_cmd()}
$D tag {IMAGE_ID} {PINNED_TAG}
$D image inspect {PINNED_TAG} --format 'loaded_id={{{{.Id}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}}'
df -h / | tail -1
''')
    save('session/image-transfer.txt', f'started_utc={t0}\nended_utc={utc()}\nload_stdout={target.stdout.decode(errors="replace").strip()}\n{out}')
    if f'loaded_id={IMAGE_ID}' not in out or f'revision={IMAGE_REVISION}' not in out:
        raise RuntimeError('BLOCKED: the image id on the separate host differs from the pinned id')
    print(f'image transferred; id identical on both hosts: {IMAGE_ID}', flush=True)
    # Shared VM: the arm-gate container and its env files go; the session dir stays as the generator dir.
    save('session/shared-demote.txt', ssh('shared', f'bash {REMOTE}/server-arm.sh demote'))
    # Separate host: server session dir and env files.
    ssh('separate', f'mkdir -p {UPLOAD}')
    command(['scp', '-i', need_env('SSH_KEY'), '-o', 'BatchMode=yes', str(HERE / 'server-arm.sh'),
             f'ubuntu@{addr("separate")}:{UPLOAD}/server-arm.sh'])
    out = ssh('separate', f'''set -e
bash {UPLOAD}/server-arm.sh setup {IMAGE_ID} {private_addr('separate')}
mv {UPLOAD}/server-arm.sh {REMOTE}/server-arm.sh; rmdir {UPLOAD}
chmod 700 {REMOTE}/server-arm.sh
bash {REMOTE}/server-arm.sh facts
''')
    save('session/separate-setup.txt', out)
    udp_rule('separate', 'shared')
    setup_generator('shared', 'separate')
    d = state()
    d['prepared'] = True
    d['image_tag_on_separate'] = True
    save_state(d)
    cmd_fetch()
    print('reversal arm prepared: separate host = server, shared VM = generator, UDP rule on the separate host group', flush=True)


def tunnels(d):
    """Metrics relay: -L to the server host loopback 9601, -R onto the generator host loopback."""
    srv, gen, gport = server_host(d), gen_host(d), GEN_MPORT[arm_of(d)]
    a = sp.Popen(ssh_base() + ['-N', '-o', 'ExitOnForwardFailure=yes', '-L',
                               f'127.0.0.1:{LOCAL_RELAY}:127.0.0.1:{MET_PORT}', 'ubuntu@' + addr(srv)],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(2)
    b = sp.Popen(ssh_base() + ['-N', '-o', 'ExitOnForwardFailure=yes', '-R',
                               f'127.0.0.1:{gport}:127.0.0.1:{LOCAL_RELAY}', 'ubuntu@' + addr(gen)],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(2)
    if a.poll() is not None or b.poll() is not None:
        a.terminate()
        b.terminate()
        raise RuntimeError('tunnel failed')
    return a, b


def mark_not_run(d, run_id, reason):
    for host in (server_host(d), gen_host(d)):
        save(f'{host}/{run_id}/NOT_RUN.txt', reason + '\n')


def cmd_run(cell):
    d = state()
    if not d.get('prepared'):
        raise RuntimeError('BLOCKED: session is not prepared (prepare, then arm-gate)')
    if d.get('paused'):
        raise RuntimeError('BLOCKED: PAUSED: ' + d['paused'] + ' (resume --note after a manual look)')
    slot, run_id, why = next_cell(d)
    if run_id is None:
        if why.startswith('stop rule (a)'):
            skip_unreachable(d)
        raise RuntimeError('BLOCKED: ' + why)
    if cell not in (run_id, run_id[len(PREFIX):]):
        raise RuntimeError(f'BLOCKED: the next cell in the pre-registered order is {run_id[len(PREFIX):]} ({why})')
    sid, shape, players = slot
    skip_before(d, sid)
    d = state()
    srv, gen, gport = server_host(d), gen_host(d), GEN_MPORT[arm_of(d)]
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
    if srv == 'shared':
        wait_no_worker(run_id[len(PREFIX):])
    left = hold_left_sec()
    if left < cell_sec(d) + 60:
        raise RuntimeError(f'BLOCKED: hold has {left} s left')
    if ssh(gen, f"pgrep -f '{REMOTE}/loadtest ' || true").strip():
        raise RuntimeError('BLOCKED: a loadtest process already runs on the generator host')
    t0 = time.monotonic()
    rec = {'run': run_id, 'slot': sid, 'shape': shape, 'players': players, 'arm': arm_of(d),
           'server_host': srv, 'generator_host': gen,
           'kind': 'control' if players == 0 else 'cell', 'cell': run_id_for(d, shape, players)[1],
           'k': int(run_id.rsplit('-r', 1)[1]), 'start_utc': utc()}
    if 'first_run_start_utc' not in d:
        d['first_run_start_utc'] = rec['start_utc']
        save_state(d)
    a, b = tunnels(d)
    out = ''
    try:
        print(redact(ssh(srv, f'bash {REMOTE}/server-arm.sh start {run_id} {cpus} {mem}', timeout=240)), flush=True)
        if not ssh(gen, f'curl -sf --max-time 5 http://127.0.0.1:{gport}/healthz >/dev/null && echo relay-ok || echo relay-FAIL').strip().endswith('relay-ok'):
            raise RuntimeError('metrics relay to the generator host failed')
        gate = None
        for n in range(1, CELL_GATE_CHECKS + 1):
            if srv == 'shared':
                runner_state(f'{run_id}-gate-{n}')
            gate = gate_check(srv, run_id, n)
            print(f'host gate {n}/{CELL_GATE_CHECKS} on {srv}: busy median {gate["busy_med"]} (<= 40), load1 {gate["load1"]} (<= 3.0) -> '
                  f'{"PASS" if gate["pass"] else "wait"}', flush=True)
            if gate['pass']:
                break
            if n < CELL_GATE_CHECKS:
                time.sleep(GATE_EVERY - 20)
        rec['host_gate'] = gate
        if not gate or not gate['pass']:
            ssh(srv, f'bash {REMOTE}/server-arm.sh stop {run_id}', timeout=180)
            cmd_fetch()
            mark_not_run(d, run_id, 'NOT RUN: host busy (per-cell host gate failed 3 checks over 3 min)')
            rec.update({'not_run': 'host busy', 'valid': False, 'end_utc': utc()})
            d = state()
            d.setdefault('runs', []).append(rec)
            d.setdefault('skipped', {})[sid] = {'shape': shape, 'players': players, 'run': run_id,
                                                'reason': 'NOT RUN: host busy at the per-cell gate', 'utc': utc()}
            save_state(d)
            print('NOT RUN host busy; the series continues with the next cell (no pause, design 4)', flush=True)
            cmd_next()
            return
        print(ssh(srv, f'bash {REMOTE}/server-arm.sh sample {run_id}', timeout=60).strip(), flush=True)
        ssh(gen, f'nohup bash {REMOTE}/gen-arm.sh {run_id} {players} {private_addr(srv)} 60 {gport} >/dev/null 2>&1 </dev/null &')
        start = time.monotonic()
        while True:
            done = ssh(gen, f'test -f {REMOTE}/evidence/{run_id}/DONE && echo done || echo running').strip()
            print(f'{run_id} {done} elapsed={round(time.monotonic() - start)}', flush=True)
            if done == 'done':
                break
            if time.monotonic() - start > 360:
                raise RuntimeError('generator timeout')
            time.sleep(15)
        out = ssh(srv, f'bash {REMOTE}/server-arm.sh stop {run_id}', timeout=180)
        print(redact(out), flush=True)
    finally:
        a.terminate()
        b.terminate()
    rec['end_utc'] = utc()
    rec['duration_s'] = round(time.monotonic() - t0)
    cmd_fetch()
    r = analyze.load_run(ROOT, run_id)
    rec.update({'valid': r.get('valid'), 'invalid_reasons': r.get('invalid_reasons'), 'oomkilled': r.get('oomkilled'),
                'pass_833': r.get('pass_833'), 'pass_1667': r.get('pass_1667'),
                'hist': {'p99_ms': (r.get('hist') or {}).get('p99_ms'), 'overruns_window': (r.get('hist') or {}).get('overruns_window')}})
    d = state()
    d.setdefault('runs', []).append(rec)
    d['last_run_end_utc'] = rec['end_utc']
    if r.get('cotenants_changed') or r.get('cotenants_unhealthy') or 'COTENANTS-CHANGED' in out:
        d.setdefault('notes', []).append(f'{run_id}: stop rule (b) co-tenant restart/health change ({utc()})')
        d['paused'] = f'{run_id}: stop rule (b) co-tenant restart/health change; manual look required'
    if not r.get('valid') and not r.get('oomkilled'):
        save(f'{srv}/{run_id}/INVALID.txt', '; '.join(r.get('invalid_reasons') or []) + '\n')
    if r.get('oomkilled'):
        print(f'stop rule (d): OOM kill: memory-bound at {players} for {shape}; higher levels are not run', flush=True)
    save_state(d)
    analyze.print_run(r)
    if d.get('paused'):
        print('series PAUSED: ' + d['paused'] + ' (resume --note after a manual look)', flush=True)
    cmd_next()


def cmd_next():
    d = state()
    if d.get('paused'):
        slot, run_id, why = None, None, 'PAUSED: ' + d['paused']
    else:
        slot, run_id, why = next_cell(d)
    try:
        left = hold_left_sec() if d.get('hold_acquired') else None
    except Exception:
        left = None
    print(json.dumps({'arm': d.get('arm'), 'next': run_id[len(PREFIX):] if run_id else None, 'run_id': run_id,
                      'slot': slot[0] if slot else None, 'reason': why, 'now_utc': utc(),
                      'last_cell_end': LAST_CELL_END.strftime('%H:%MZ'), 'hold_left_s': left,
                      'cell_sec_estimate': cell_sec(d)}, indent=2), flush=True)
    for shape in ('cpu050', 'cpu200'):
        V = analyze.levels([r for r in d.get('runs', []) if r.get('shape') == shape]).get(shape, {})
        if V:
            print(shape, {lvl: (v['833'], v['1667'], v.get('p99_med_ms')) for lvl, v in V.items()}, flush=True)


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
    tag = ''
    if host == 'separate' and d.get('image_tag_on_separate'):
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


def cmd_cleanup():
    """Container, env files, session dirs on both hosts, image tag (reversal), then the hold, then rules."""
    d = state()
    if utcnow() > CLEANUP_BY:
        print(f'WARNING: cleanup started after {CLEANUP_BY:%H:%MZ}', flush=True)
    cmd_fetch()
    out = ''
    for host in HOSTS:
        try:
            if not running(host):
                out += f'## {host}\nnot running: nothing on the host to clean\n'
                continue
            o = ssh(host, host_cleanup_script(host, d), timeout=180)
        except Exception as exc:
            o = f'{host} cleanup FAILED: {exc}'
        out += f'## {host}\n{o}\n'
    save('cleanup/hosts.txt', out)
    print(redact(out), flush=True)
    if d.get('hold_acquired'):
        hold = d['hold_file']
        o = ssh('shared', f'''set -e
grep -qx 'owner={OWNER}' {shlex.quote(hold)}
grep -qx 'task={TASK}' {shlex.quote(hold)}
sudo -u gha-runner rm -- {shlex.quote(hold)}
test ! -e {shlex.quote(hold)}
echo deploy-hold-absent
printf 'hold_cleared_utc=%s\\n' "$(date -u +%FT%TZ)"
''')
        save('cleanup/hold.txt', o)
        d['hold_acquired'] = False
        d['hold_cleared_utc'] = re.search(r'hold_cleared_utc=(\S+)', o).group(1)
        save_state(d)
        banner(f'DEPLOY HOLD CLEARED {d["hold_cleared_utc"]} (set {d.get("hold_set_utc")}) - send this to the run lead')
        try:
            runner_state('after-hold-cleared')
        except Exception:  # noqa: BLE001
            pass
    cmd_revoke_rule()


def cmd_revoke_rule():
    p = private_state()
    report = {}
    rules = [('udp', p.get('udp_rule'))] + [(f'ssh-{k}', v) for k, v in (p.get('ssh_rules') or {}).items()]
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
    print('temporary rules revoked; zero session rules remain: ' + json.dumps(report), flush=True)


def cmd_finish_cloud():
    """Stop the separate host (if this session started it, or it runs) and verify `stopped`.
    The shared VM is never stopped: there is no call for it."""
    d = state()
    final = stop_separate()
    cmd_revoke_rule()
    d = state()
    d['separate_stopped_utc'] = utc()
    d['separate_final_state'] = final
    save_state(d)
    print(f'separate host verified {final} at {d["separate_stopped_utc"]}', flush=True)


def cmd_verify_cleanup():
    d = state()
    inst = instances(refresh=True)
    final = {host: i['State']['Name'] for host, i in inst.items()}
    errors = []
    if final['separate'] != 'stopped':
        errors.append('separate host not stopped')
    if final['shared'] != 'running':
        errors.append('shared VM not running')
    if d.get('hold_acquired'):
        errors.append('hold still marked acquired')
    if d.get('hold_set_utc'):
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
for f in {shlex.quote(d.get('hold_file') or '/home/gha-runner/deploy-hold')} /home/gha-runner/deploy-hold; do test -e "$f" && sed -n 's/^owner=/hold-owner=/p' "$f"; done; true
''')
    if 'PRESENT' in out or f'hold-owner={OWNER}' in out:
        errors.append('shared VM still has session state: ' + out.replace('\n', ' '))
    p = private_state()
    for name, receipt in [('udp', p.get('udp_rule'))] + [(f'ssh-{k}', v) for k, v in (p.get('ssh_rules') or {}).items()]:
        if not receipt:
            continue
        rows = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + receipt['group_id'])['SecurityGroupRules']
        if any(r['SecurityGroupRuleId'] in receipt['rule_ids'] for r in rows):
            errors.append(f'{name} rule remains')
    d['final_instances'] = final
    d['cleanup_verified'] = not errors
    d['cleanup_verified_utc'] = utc()
    d['window'] = {k: d.get(k) for k in ('hold_set_utc', 'arm_decision_utc', 'arm', 'first_run_start_utc', 'last_run_end_utc',
                                          'hold_cleared_utc', 'separate_start_utc', 'separate_stopped_utc')}
    save_state(d)
    save('cleanup/verify.txt', json.dumps({'final_instances': final, 'errors': errors, 'window': d['window']}, indent=2) + '\n')
    if errors:
        raise RuntimeError('cleanup NOT verified: ' + '; '.join(errors))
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


def main(argv):
    if not argv:
        print(__doc__)
        return 2
    cmd, rest = argv[0], argv[1:]
    ROOT.mkdir(parents=True, exist_ok=True)
    opt = lambda name: rest[rest.index(name) + 1] if name in rest else None  # noqa: E731
    table = {
        'inspect': cmd_inspect, 'build': cmd_build, 'next': cmd_next, 'fetch': cmd_fetch, 'cleanup': cmd_cleanup,
        'revoke-rule': cmd_revoke_rule, 'finish-cloud': cmd_finish_cloud, 'verify-cleanup': cmd_verify_cleanup,
        'audit': cmd_audit, 'analyze': cmd_analyze, 'hold-status': hold_status, 'wait-for-hold': wait_for_hold,
        'authorize-ssh': lambda: cmd_authorize_ssh(rest[0] if rest else 'shared'),
        'prepare': cmd_prepare, 'arm-gate': cmd_arm_gate,
        'run': lambda: cmd_run(rest[0]),
        'resume': lambda: cmd_resume(opt('--note')),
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
