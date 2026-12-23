#!/usr/bin/env python3
"""g1-cpu-shapes (2026-12-23) workstation driver. Record: backend/docs/measurements/2026-12-23-g1-cpu-shapes.md.

Adapted from backend/docs/measurements/2026-12-22-g5-dc1-cells/driver.py (deploy hold, generator
start/stop, SSH relay, fetch with redaction) for one extra container `g1cs-gs` on the shared test VM.

Environment (nothing identifying is in this file):
  G1CS_SERVER_INSTANCE     instance id of the shared test VM (server host)
  G1CS_GENERATOR_INSTANCE  instance id of the separate-host generator
  SSH_KEY                  path of the SSH private key for both hosts
  AWS_REGION               region (or the AWS CLI default)
  G1CS_RESULTS             optional: results dir (default: the -<sha> dir of the pre-registration commit)
  G1CS_PRIVATE_DIR         optional: unredacted receipts outside the repo (default: $TEMP/g1cs-private-20261223)

Commands (order: README.md):
  inspect | authorize-ssh [server|generator] | build | prepare --slot HH:MMZ-HH:MMZ | next | run <cell>
  resume --note <text> | hold-status | wait-for-hold | fetch | cleanup | revoke-rule | finish-cloud
  verify-cleanup | audit | analyze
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

RECORD = REPO / 'backend/docs/measurements/2026-12-23-g1-cpu-shapes.md'
REMOTE = '/home/ubuntu/g1-cpu-shapes-20261223'
DEPLOY = '/home/ubuntu/rpg-mmo-server/backend/deploy'
OWNER = TASK = 'g1-cpu-shapes'
PREFIX = analyze.PREFIX
GH_REPO = 'Cuvara/rpg-mmo-server'
UDP_PORT, MET_PORT, LOCAL_RELAY = 9600, 9601, 19601
RULE_DESC = 'temp g1-cpu-shapes 2026-12-23'
# Pinned image (design decision 1): the stack image at 2026-12-23 05:21Z, revision = origin/develop tip.
IMAGE_ID = 'sha256:a73d8d9817c5e48d3e388d17eeca2d508432fa1a53e71f4114011048947af381'
IMAGE_REVISION = 'fe029dd4cba450170b63102b1afff2760839e8bb'
# Slot granted by the run lead (binding update 2026-12-23): hold never past HOLD_END; no cell may
# end after LAST_CELL_END; cleanup starts by CLEANUP_BY.
UTC = dt.timezone.utc
HOLD_END = dt.datetime(2026, 12, 23, 8, 30, tzinfo=UTC)
LAST_CELL_END = dt.datetime(2026, 12, 23, 8, 5, tzinfo=UTC)
CLEANUP_BY = dt.datetime(2026, 12, 23, 8, 10, tzinfo=UTC)
HOLD_MINUTES = 150
CELL_SEC_MIN = 180          # planning estimate per run; the driver uses max(this, median observed)
GATE_ATTEMPTS, GATE_EVERY = 10, 60
SHAPES = analyze.SHAPES

BIN = Path(os.environ.get('TEMP', '/tmp')) / 'g1cs-20261223-loadtest'
PRIV = Path(os.environ.get('G1CS_PRIVATE_DIR') or Path(os.environ.get('TEMP', '/tmp')) / 'g1cs-private-20261223')


def results_dir():
    if os.environ.get('G1CS_RESULTS'):
        return Path(os.environ['G1CS_RESULTS'])
    sha = sp.run(['git', '-C', str(REPO), 'log', '-n1', '--diff-filter=A', '--format=%h', '--', str(RECORD)],
                 capture_output=True, text=True).stdout.strip()
    if not sha:
        sys.exit('the pre-registration commit of the record is not found; commit it first or set G1CS_RESULTS')
    return REPO / f'backend/loadtest/results/2026-12-23-g1-cpu-shapes-{sha[:7]}'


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


# ---------------------------------------------------------------- AWS, SSH, redaction

def command(args, **kw):
    return sp.run(args, check=True, stdout=sp.PIPE, stderr=sp.PIPE, **kw)


def aws(*args):
    region = os.environ.get('AWS_REGION', '').strip()
    extra = ['--region', region] if region else []
    return json.loads(command(['aws', *extra, *args, '--output', 'json']).stdout or b'null')


_INST = {}


def instances(refresh=False):
    if refresh or not _INST:
        ids = [need_env('G1CS_SERVER_INSTANCE'), need_env('G1CS_GENERATOR_INSTANCE')]
        rows = aws('ec2', 'describe-instances', '--instance-ids', *ids)
        found = {i['InstanceId']: i for r in rows['Reservations'] for i in r['Instances']}
        _INST['server'], _INST['generator'] = found[ids[0]], found[ids[1]]
    return _INST


def iid(role):
    return need_env('G1CS_SERVER_INSTANCE' if role == 'server' else 'G1CS_GENERATOR_INSTANCE')


def addr(role):
    a = instances()[role].get('PublicIpAddress')
    if not a:
        raise RuntimeError(f'BLOCKED: {role} has no public address (state {instances()[role]["State"]["Name"]})')
    return a


def private_addr(role):
    return instances()[role]['PrivateIpAddress']


def private_values():
    """Every identifying value known to this session: redacted literally, and the audit greps for them."""
    vals = set()
    for name in ('G1CS_SERVER_INSTANCE', 'G1CS_GENERATOR_INSTANCE', 'SSH_KEY'):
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


# ---------------------------------------------------------------- CI checks, hold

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
    hold = hold_path()
    out = ssh('server', f'''set -e
now=$(date -u +%FT%TZ)
for f in {shlex.quote(hold)} /home/gha-runner/deploy-hold; do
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
    row = {'observed_utc': utc(), 'holds': rows}
    with (ROOT / 'hold-polls.ndjson').open('a', encoding='utf-8') as s:
        s.write(redact(json.dumps(row)) + '\n')
    print(json.dumps(row), flush=True)
    return rows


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
    out = ssh('server', f'''set -e
grep -qx 'owner={OWNER}' {shlex.quote(hold)}
grep -qx 'task={TASK}' {shlex.quote(hold)}
expires=$(sed -n 's/^expires=//p' {shlex.quote(hold)})
echo $(( $(date -u -d "$expires" +%s) - $(date -u +%s) ))
''')
    return int(out.strip().splitlines()[-1])


# Post-data tooling fix (2026-12-23, ci-runner-gate-race): runner query with the FULL real unit names
# and a wait for no Runner.Worker before the first host-gate check. See README.md.
WORKER_WAIT_MAX_SEC = 1200
WORKER_WAIT_EVERY_SEC = 15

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
    """Per runner unit (full unit name) is-active and the .paused marker, plus the Runner.Worker count."""
    out = ssh('server', f'echo "observed_utc=$(date -u +%FT%TZ)"\n{RUNNERS_SH}', timeout=60)
    save(f'server/runners/{tag}.txt', out)
    return out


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


# ---------------------------------------------------------------- order and bracket rule (design 4, 5)

def base_slots(shape):
    lv = (25, 50, 100) if shape == 'cpu050' else (100, 150, 200)
    return [(shape, x) for x in lv + tuple(reversed(lv)) + lv]


def extras(shape, V):
    """Bracket levels to add from the verdicts so far (pre-registered rule; mechanical)."""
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
    """A slot is settled by one valid run, an OOM result, or a first INVALID run plus its one repeat."""
    real = [r for r in rs if not r.get('not_run')]
    return any(r.get('valid') or r.get('oomkilled') for r in real) or len(real) >= 2


def plan(d):
    """Ordered list of (slot_id, shape, players, reserved) given the results so far."""
    runs = d.get('runs', [])
    out = [('c0-r1', 'cpu100', 0, False), ('anchor-1', 'cpu100', 100, False)]
    for shape, anchor in (('cpu050', 'anchor-2'), ('cpu200', 'anchor-3')):
        out += [(f'{shape}-base-{i}', s, p, False) for i, (s, p) in enumerate(base_slots(shape))]
        V = analyze.levels([r for r in runs if r.get('shape') == shape]).get(shape, {})
        base_done = all(slot_done(slot_runs(runs, f'{shape}-base-{i}')) for i in range(9))
        if base_done:
            for lvl in extras(shape, V):
                out += [(f'{shape}-x{lvl}-{k}', shape, lvl, False) for k in range(3)]
        out.append((anchor, 'cpu100', 100, anchor == 'anchor-3'))
    out.append(('c0-r2', 'cpu100', 0, True))
    # (d) memory-bound: higher levels of that shape are not run.
    mb = {s: memory_bound(s, runs) for s in SHAPES}
    return [(sid, s, p, res) for sid, s, p, res in out if not (mb.get(s) and s != 'cpu100' and p > mb[s])]


def cell_sec(d):
    dur = [r['duration_s'] for r in d.get('runs', []) if r.get('duration_s')]
    return max(CELL_SEC_MIN, int(st.median(dur)) if dur else 0)


def next_cell(d, now=None):
    """(slot, run id, reason) of the next run, or (None, None, reason) when the series is over."""
    now = now or utcnow()
    runs = d.get('runs', [])
    if d.get('paused'):
        return None, None, 'PAUSED: ' + d['paused']
    sec = cell_sec(d)
    todo = [x for x in plan(d) if not slot_done(slot_runs(runs, x[0])) and x[0] not in d.get('skipped', {})]
    if not todo:
        return None, None, 'series complete'
    reserved_left = [x for x in todo if x[3]]
    for sid, shape, players, reserved in todo:
        need = sec * (1 + (0 if reserved else len(reserved_left)))
        if reserved and sid == 'anchor-3' and len(reserved_left) == 2 and now + dt.timedelta(seconds=2 * sec) > LAST_CELL_END:
            need = 10 ** 9     # anchor r3 only if c0-idle-r2 still fits after it
        if now + dt.timedelta(seconds=need) > LAST_CELL_END:
            continue
        kind = 'c0-idle' if players == 0 else f'{shape}-p{players:03d}'
        k = 1 + sum(1 for r in runs if r.get('cell') == kind)
        return (sid, shape, players), f'{PREFIX}{kind}-r{k}', 'next in the pre-registered order'
    return None, None, f'stop rule (a): no remaining cell can end before {LAST_CELL_END:%H:%MZ}'


def skip_before(d, sid):
    """When the slot rule jumps to a reserved cell, the earlier unsettled slots become NOT_RUN (stop rule (a))."""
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
    states = {role: i['State']['Name'] for role, i in inst.items()}
    save('initial-instances.json', json.dumps(states, indent=2) + '\n')
    if states['server'] != 'running':
        raise RuntimeError('BLOCKED: server host is not running')
    if states['generator'] != 'stopped':
        raise RuntimeError('BLOCKED: the generator is not stopped (another session may be using it)')
    busy = ci_busy('inspect')
    variables = json.loads(command(['gh', 'variable', 'list', '--repo', GH_REPO, '--json', 'name,value']).stdout)
    hold = next((v['value'] for v in variables if v['name'] == 'DEPLOY_HOLD_FILE'), '') or '/home/gha-runner/deploy-hold'
    save('hold-path.txt', hold + '\n')
    out = ssh('server', f'''set -e
hostname
echo ---
docker inspect rpg-gameserver --format 'stack_image={{{{.Image}}}} nanocpus={{{{.HostConfig.NanoCpus}}}} memory={{{{.HostConfig.Memory}}}}'
docker image inspect {IMAGE_ID} --format 'pinned id={{{{.Id}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}} repodigests={{{{json .RepoDigests}}}}'
if ss -Hlun 'sport = :{UDP_PORT}' | grep -q .; then echo 'udp-{UDP_PORT}=IN-USE'; else echo 'udp-{UDP_PORT}=free'; fi
if ss -Hltn 'sport = :{MET_PORT}' | grep -q .; then echo 'tcp-{MET_PORT}=IN-USE'; else echo 'tcp-{MET_PORT}=free'; fi
if docker inspect g1cs-gs >/dev/null 2>&1; then echo 'g1cs-gs=PRESENT'; else echo 'g1cs-gs=absent'; fi
test -e {REMOTE} && echo 'session-dir=PRESENT' || echo 'session-dir=absent'
uptime
df -h / | tail -1
''')
    host = out.split('---', 1)[0].strip()
    remember(host)
    save('preflight-server.txt', out)
    print(redact(out), flush=True)
    rows = hold_status()
    problems = []
    if busy:
        problems.append('CI busy: ' + ','.join(busy))
    if any(r['state'] == 'active' for r in rows):
        problems.append('a deploy hold is active: ' + json.dumps([{k: r[k] for k in ('owner', 'task', 'expires')} for r in rows]))
    for flag in (f'udp-{UDP_PORT}=IN-USE', f'tcp-{MET_PORT}=IN-USE', 'g1cs-gs=PRESENT', 'session-dir=PRESENT'):
        if flag in out:
            problems.append(flag)
    if f'revision={IMAGE_REVISION}' not in out:
        problems.append('pinned image absent or revision label differs')
    m = re.search(r'stack_image=(\S+)', out)
    if m and m.group(1) != IMAGE_ID:
        print('NOTE: the stack image moved from the pinned id; prepare checks its revision', flush=True)
    print('inspect: ' + ('OK' if not problems else 'BLOCKED: ' + '; '.join(problems)), flush=True)


def cmd_authorize_ssh(role='server'):
    with urllib.request.urlopen('https://checkip.amazonaws.com', timeout=15) as response:
        operator = str(ipaddress.IPv4Address(response.read().decode().strip()))
    remember(operator)
    groups = instances()[role]['SecurityGroups']
    if len(groups) != 1:
        raise RuntimeError(f'BLOCKED: {role} security group selection is ambiguous')
    group = groups[0]['GroupId']
    rules = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + group)['SecurityGroupRules']
    covered = [r for r in rules if not r['IsEgress'] and r.get('IpProtocol') in ('tcp', '-1')
               and (r.get('IpProtocol') == '-1' or r.get('FromPort', 65536) <= 22 <= r.get('ToPort', -1))
               and r.get('CidrIpv4') and ipaddress.IPv4Address(operator) in ipaddress.IPv4Network(r['CidrIpv4'])]
    p = private_state()
    if covered:
        p.setdefault('ssh_rules', {})[role] = {'group_id': group, 'rule_ids': []}
        save_private(p)
        save(f'ssh-access-{role}.json', json.dumps({'existing_rule_covers_operator': True, 'rules_created': 0}, indent=2) + '\n')
        print(f'{role}: existing SSH authorization covers this operator; no rule added', flush=True)
        return
    res = aws('ec2', 'authorize-security-group-ingress', '--group-id', group, '--ip-permissions', json.dumps([{
        'IpProtocol': 'tcp', 'FromPort': 22, 'ToPort': 22,
        'IpRanges': [{'CidrIp': operator + '/32', 'Description': RULE_DESC + ' ssh'}]}]))
    ids = [r['SecurityGroupRuleId'] for r in res['SecurityGroupRules']]
    p.setdefault('ssh_rules', {})[role] = {'group_id': group, 'rule_ids': ids}
    save_private(p)
    save(f'ssh-access-{role}.json', json.dumps({'existing_rule_covers_operator': False, 'rules_created': len(ids),
                                                'created_utc': utc()}, indent=2) + '\n')
    print(f'{role}: temporary SSH /32 rule created ({len(ids)}); ids kept outside the repo', flush=True)


def cmd_build():
    if sp.run(['git', '-C', str(REPO), 'status', '--porcelain', '--', 'backend/loadtest', 'backend/shared'],
              capture_output=True, text=True).stdout.strip():
        raise RuntimeError('BLOCKED: loadtest/shared tree is not clean')
    head = sp.run(['git', '-C', str(REPO), 'rev-parse', 'HEAD'], capture_output=True, text=True).stdout.strip()
    env = dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH='amd64')
    command(['go', 'build', '-trimpath', '-o', str(BIN), './cmd/loadtest'], cwd=REPO / 'backend/loadtest', env=env)
    digest = hashlib.sha256(BIN.read_bytes()).hexdigest()
    ver = command(['go', 'version', '-m', str(BIN)]).stdout.decode()
    ver = ver.replace(str(BIN), '<binary>')
    save('build-metadata.txt', f'commit={head}\nbinary=loadtest sha256={digest}\nbuilt_utc={utc()}\n'
         f'flags=CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath\n\n{ver}')
    print(f'loadtest built at {head[:12]} sha256={digest}', flush=True)


def check_binary():
    meta = (ROOT / 'build-metadata.txt').read_text()
    digest = hashlib.sha256(BIN.read_bytes()).hexdigest()
    if f'binary=loadtest sha256={digest}' not in meta:
        raise RuntimeError('BLOCKED: loadtest binary hash differs from build-metadata.txt')
    return digest


def cmd_prepare(slot):
    m = re.fullmatch(r'(\d\d):(\d\d)Z-(\d\d):(\d\d)Z', slot or '')
    if not m:
        raise RuntimeError('BLOCKED: prepare needs --slot HH:MMZ-HH:MMZ granted by the run lead (stop rule (e))')
    day = utcnow().replace(second=0, microsecond=0)
    s0 = day.replace(hour=int(m[1]), minute=int(m[2]))
    s1 = min(day.replace(hour=int(m[3]), minute=int(m[4])), HOLD_END)
    now = utcnow()
    if not (s0 <= now < s1):
        raise RuntimeError(f'BLOCKED: now ({now:%H:%MZ}) is outside the granted slot {slot}')
    d = state()
    if d.get('hold_acquired'):
        raise RuntimeError('BLOCKED: session already prepared')
    check_binary()
    if json.loads((ROOT / 'initial-instances.json').read_text())['generator'] != 'stopped':
        raise RuntimeError('BLOCKED: generator was not stopped at inspect')
    busy = ci_busy('prepare')
    if busy:
        raise RuntimeError('BLOCKED: stop rule (c): ' + ','.join(busy))
    wait_for_hold()
    # Image: pinned id present with the pinned revision; a moved stack image must be ancestor-or-equal of origin/develop.
    out = ssh('server', f'''set -e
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
    hold = hold_path()
    expires = min(utcnow() + dt.timedelta(minutes=HOLD_MINUTES), HOLD_END).strftime('%Y-%m-%dT%H:%M:%SZ')
    out = ssh('server', f'''set -e
test ! -e {shlex.quote(hold)}
test ! -e /home/gha-runner/deploy-hold
printf 'owner={OWNER}\\ntask={TASK}\\nexpires=%s\\n' {expires} | sudo -u gha-runner sh -c 'umask 0027; set -C; cat > "$1"' sh {shlex.quote(hold)}
cat {shlex.quote(hold)}
printf 'hold_set_utc=%s\\n' "$(date -u +%FT%TZ)"
''')
    hold_set = re.search(r'hold_set_utc=(\S+)', out).group(1)
    d = {'hold_file': hold, 'hold_acquired': True, 'hold_set_utc': hold_set, 'hold_expires': expires, 'slot': slot,
         'generator_started': False, 'runs': [], 'skipped': {}, 'paused': None, 'prepare_utc': utc()}
    save_state(d)
    save('deploy-hold.txt', out)
    banner(f'DEPLOY HOLD SET {hold_set} (expires {expires}) - send this to the run lead')
    try:
        _prepare_rest(d)
    except Exception:
        print('prepare failed after the hold was taken: run `cleanup`, `revoke-rule`, `finish-cloud` now', file=sys.stderr)
        raise


def _prepare_rest(d):
    # Generator: start from stopped only.
    gstate = aws('ec2', 'describe-instances', '--instance-ids', iid('generator'),
                 '--query', 'Reservations[].Instances[].State.Name')
    if gstate != ['stopped']:
        raise RuntimeError('BLOCKED: generator is not stopped')
    res = aws('ec2', 'start-instances', '--instance-ids', iid('generator'),
              '--query', 'StartingInstances[].{previous:PreviousState.Name,current:CurrentState.Name}')
    d['generator_started'] = True
    d['generator_start_utc'] = utc()
    save_state(d)
    save('generator-start.json', json.dumps(res, indent=2) + '\n')
    for _ in range(60):
        inst = instances(refresh=True)['generator']
        if inst['State']['Name'] == 'running' and inst.get('PublicIpAddress'):
            break
        time.sleep(5)
    else:
        raise RuntimeError('BLOCKED: generator did not start')
    remember(addr('generator'), private_addr('generator'), addr('server'), private_addr('server'))
    # One temporary ingress rule: UDP 9600 from the generator's private /32 on the server's group.
    groups = instances()['server']['SecurityGroups']
    if len(groups) != 1:
        raise RuntimeError('BLOCKED: server security group selection is ambiguous')
    res = aws('ec2', 'authorize-security-group-ingress', '--group-id', groups[0]['GroupId'], '--ip-permissions', json.dumps([{
        'IpProtocol': 'udp', 'FromPort': UDP_PORT, 'ToPort': UDP_PORT,
        'IpRanges': [{'CidrIp': private_addr('generator') + '/32', 'Description': RULE_DESC}]}]))
    p = private_state()
    p['udp_rule'] = {'group_id': groups[0]['GroupId'], 'rule_ids': [r['SecurityGroupRuleId'] for r in res['SecurityGroupRules']]}
    save_private(p)
    d['udp_rule_created_utc'] = utc()
    save_state(d)
    save('udp-rule.json', json.dumps({'protocol': 'udp', 'port': UDP_PORT, 'source': '<generator-private>/32',
                                      'description': RULE_DESC, 'rules_created': len(p['udp_rule']['rule_ids']),
                                      'created_utc': d['udp_rule_created_utc']}, indent=2) + '\n')
    time.sleep(20)
    for _ in range(12):
        try:
            ssh('generator', 'true', timeout=30)
            break
        except sp.SubprocessError:
            time.sleep(10)
    out = ssh('generator', f'''set -e
hostname
echo ---
test ! -e {REMOTE}
mkdir -p {REMOTE}/evidence/session; chmod 700 {REMOTE}
if ss -Hltn 'sport = :9101' | grep -q .; then echo 'BLOCKED: generator 127.0.0.1:9101 in use' >&2; exit 75; fi
uname -r > {REMOTE}/evidence/session/kernel.txt
lscpu | grep -E '^(Model name|CPU\\(s\\))' > {REMOTE}/evidence/session/host-facts.txt
timedatectl show -p NTPSynchronized > {REMOTE}/evidence/session/time-sync.txt
''')
    remember(out.split('---', 1)[0].strip())
    # server-arm.sh setup refuses an existing session dir, so the script travels through /tmp first.
    ssh('server', 'mkdir -p /tmp/g1cs-upload-20261223')
    command(['scp', '-i', need_env('SSH_KEY'), '-o', 'BatchMode=yes', str(HERE / 'server-arm.sh'),
             f'ubuntu@{addr("server")}:/tmp/g1cs-upload-20261223/server-arm.sh'])
    upload('generator', HERE / 'gen-arm.sh', 'gen-arm.sh')
    upload('generator', BIN, 'loadtest')
    out = ssh('server', f'''set -e
bash /tmp/g1cs-upload-20261223/server-arm.sh setup {IMAGE_ID} {private_addr('server')}
mv /tmp/g1cs-upload-20261223/server-arm.sh {REMOTE}/server-arm.sh; rmdir /tmp/g1cs-upload-20261223
chmod 700 {REMOTE}/server-arm.sh
bash {REMOTE}/server-arm.sh facts
''')
    save('session/server-setup.txt', out)
    # gen.env: generated on the server host, piped host to host; never through Python memory or evidence.
    src = sp.Popen(ssh_base() + ['ubuntu@' + addr('server'), f'cat {REMOTE}/gen.env'], stdout=sp.PIPE, stderr=sp.PIPE)
    command(ssh_base() + ['ubuntu@' + addr('generator'), f'umask 077; cat > {REMOTE}/gen.env; chmod 600 {REMOTE}/gen.env'],
            stdin=src.stdout)
    src.stdout.close()
    if src.wait() != 0:
        raise RuntimeError('gen.env pipe failed')
    out = ssh('generator', f'''set -e
chmod 700 {REMOTE}/loadtest {REMOTE}/gen-arm.sh
stat -c 'gen.env mode=%a' {REMOTE}/gen.env > {REMOTE}/evidence/session/env-mode.txt
wc -l < {REMOTE}/gen.env >> {REMOTE}/evidence/session/env-mode.txt
sha256sum {REMOTE}/loadtest | cut -d' ' -f1 > {REMOTE}/evidence/session/binary-sha256.txt
cat {REMOTE}/evidence/session/env-mode.txt {REMOTE}/evidence/session/binary-sha256.txt
''')
    if check_binary() not in out:
        raise RuntimeError('BLOCKED: uploaded binary hash differs')
    d['prepared'] = True
    save_state(d)
    cmd_fetch()
    print('prepared: hold set, generator running, UDP rule created, g1cs env files written', flush=True)


def tunnels():
    a = sp.Popen(ssh_base() + ['-N', '-o', 'ExitOnForwardFailure=yes', '-L',
                               f'127.0.0.1:{LOCAL_RELAY}:127.0.0.1:{MET_PORT}', 'ubuntu@' + addr('server')],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(2)
    b = sp.Popen(ssh_base() + ['-N', '-o', 'ExitOnForwardFailure=yes', '-R',
                               f'127.0.0.1:9101:127.0.0.1:{LOCAL_RELAY}', 'ubuntu@' + addr('generator')],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(2)
    if a.poll() is not None or b.poll() is not None:
        a.terminate()
        b.terminate()
        raise RuntimeError('tunnel failed')
    return a, b


def mark_not_run(run_id, reason):
    for part in ('server', 'generator'):
        save(f'{part}/{run_id}/NOT_RUN.txt', reason + '\n')


def cmd_run(cell):
    d = state()
    if not d.get('prepared'):
        raise RuntimeError('BLOCKED: session is not prepared')
    slot, run_id, why = next_cell(d)
    if run_id is None:
        if why.startswith('stop rule (a)'):
            skip_unreachable(d)
        raise RuntimeError('BLOCKED: ' + why)
    if cell not in (run_id, run_id[len(PREFIX):]):
        raise RuntimeError(f'BLOCKED: the next cell in the pre-registered order is {run_id[len(PREFIX):]} ({why})')
    sid, shape, players = slot
    skip_before(d, sid)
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
    wait_no_worker(run_id[len(PREFIX):])
    left = hold_left_sec()
    if left < cell_sec(d) + 60:
        raise RuntimeError(f'BLOCKED: hold has {left} s left')
    if ssh('generator', "pgrep -f 'g1-cpu-shapes-20261223/loadtest ' || true").strip():
        raise RuntimeError('BLOCKED: a loadtest process already runs on the generator')
    t0 = time.monotonic()
    rec = {'run': run_id, 'slot': sid, 'shape': shape, 'players': players,
           'kind': 'control' if players == 0 else 'cell', 'cell': run_id[len(PREFIX):].rsplit('-r', 1)[0],
           'k': int(run_id.rsplit('-r', 1)[1]), 'start_utc': utc()}
    if 'first_run_start_utc' not in d:
        d['first_run_start_utc'] = rec['start_utc']
    a, b = tunnels()
    try:
        print(redact(ssh('server', f'bash {REMOTE}/server-arm.sh start {run_id} {cpus} {mem}', timeout=240)), flush=True)
        if not ssh('generator', f'curl -sf --max-time 5 http://127.0.0.1:9101/healthz >/dev/null && echo relay-ok || echo relay-FAIL').strip().endswith('relay-ok'):
            raise RuntimeError('metrics relay to the generator failed')
        gate = None
        for n in range(1, GATE_ATTEMPTS + 1):
            out = ssh('server', f'bash {REMOTE}/server-arm.sh gate {run_id} {n}', timeout=120)
            gate = analyze.gate_figures(out, out.splitlines()[-2] if len(out.splitlines()) >= 2 else '')
            print(f'host gate {n}: busy median {gate["busy_med"]} (<= 40), load1 {gate["load1"]} (<= 3.0) -> '
                  f'{"PASS" if gate["pass"] else "wait"}', flush=True)
            if gate['pass']:
                break
            if n < GATE_ATTEMPTS:
                time.sleep(GATE_EVERY - 20)
        rec['host_gate'] = gate
        if not gate or not gate['pass']:
            ssh('server', f'bash {REMOTE}/server-arm.sh stop {run_id}', timeout=180)
            cmd_fetch()
            mark_not_run(run_id, 'NOT RUN: host busy (pre-run host gate failed for 10 min)')
            rec.update({'not_run': 'host busy', 'valid': False})
            d = state()
            d.setdefault('runs', []).append(rec)
            d['paused'] = f'{run_id}: host busy at the pre-run gate; manual look required'
            save_state(d)
            print('NOT RUN host busy; series PAUSED (resume --note after a manual look)', flush=True)
            return
        print(ssh('server', f'bash {REMOTE}/server-arm.sh sample {run_id}', timeout=60).strip(), flush=True)
        ssh('generator', f'nohup bash {REMOTE}/gen-arm.sh {run_id} {players} {private_addr("server")} 60 >/dev/null 2>&1 </dev/null &')
        start = time.monotonic()
        while True:
            done = ssh('generator', f'test -f {REMOTE}/evidence/{run_id}/DONE && echo done || echo running').strip()
            print(f'{run_id} {done} elapsed={round(time.monotonic() - start)}', flush=True)
            if done == 'done':
                break
            if time.monotonic() - start > 360:
                raise RuntimeError('generator timeout')
            time.sleep(15)
        out = ssh('server', f'bash {REMOTE}/server-arm.sh stop {run_id}', timeout=180)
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
        d['paused'] = f'{run_id}: stop rule (b) co-tenant restart/health change; manual look required'
    if not r.get('valid') and not r.get('oomkilled'):
        (ROOT / 'server' / run_id).mkdir(parents=True, exist_ok=True)
        save(f'server/{run_id}/INVALID.txt', '; '.join(r.get('invalid_reasons') or []) + '\n')
    if r.get('oomkilled'):
        print(f'stop rule (d): OOM kill: memory-bound at {players} for {shape}; higher levels are not run', flush=True)
    save_state(d)
    analyze.print_run(r)
    if d.get('paused'):
        print('series PAUSED: ' + d['paused'], flush=True)
    cmd_next()


def cmd_next():
    d = state()
    slot, run_id, why = next_cell(d)
    try:
        left = hold_left_sec() if d.get('hold_acquired') else None
    except Exception:
        left = None
    print(json.dumps({'next': run_id[len(PREFIX):] if run_id else None, 'run_id': run_id, 'slot': slot[0] if slot else None,
                      'reason': why, 'now_utc': utc(), 'last_cell_end': LAST_CELL_END.strftime('%H:%MZ'),
                      'hold_left_s': left, 'cell_sec_estimate': cell_sec(d)}, indent=2), flush=True)
    for shape in ('cpu050', 'cpu200'):
        V = analyze.levels([r for r in d.get('runs', []) if r.get('shape') == shape]).get(shape, {})
        if V:
            print(shape, {lvl: (v['833'], v['1667'], v.get('p99_med_ms')) for lvl, v in V.items()}, flush=True)


def cmd_resume(note):
    if not note:
        raise RuntimeError('resume needs --note <what the manual look found>')
    d = state()
    d.setdefault('resumes', []).append({'utc': utc(), 'paused_was': d.get('paused'), 'note': note})
    d['paused'] = None
    save_state(d)
    cmd_next()


def cmd_fetch():
    for role in ('server', 'generator'):
        try:
            data = command(ssh_base() + ['ubuntu@' + addr(role), f'test -d {REMOTE}/evidence && tar -C {REMOTE} -czf - evidence']).stdout
        except sp.CalledProcessError:
            print(f'fetch: no evidence on {role}', flush=True)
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
                target = (ROOT / role).joinpath(*parts)
                target.parent.mkdir(parents=True, exist_ok=True)
                clean = redact(tar.extractfile(member).read().decode('utf-8', errors='replace')).encode()
                if len(clean) > 500000 and target.suffix in ('.log', '.txt', '.ndjson'):
                    target.with_suffix(target.suffix + '.gz').write_bytes(gzip.compress(clean, mtime=0))
                else:
                    target.write_bytes(clean)


def cmd_cleanup():
    d = state()
    if utcnow() > CLEANUP_BY:
        print(f'WARNING: cleanup started after {CLEANUP_BY:%H:%MZ}', flush=True)
    cmd_fetch()
    out = ''
    for role, script in (('server', f'if test -e {REMOTE}/server-arm.sh; then bash {REMOTE}/server-arm.sh cleanup; '
                                    f'else docker rm -f g1cs-gs >/dev/null 2>&1 || true; echo container-absent; echo session-dir-absent; fi'),
                         ('generator', f'''set -e
pkill -f 'g1-cpu-shapes-20261223/loadtest ' || true
if test -e {REMOTE}/gen.env; then shred -u {REMOTE}/gen.env; fi
test ! -e {REMOTE}/gen.env && echo gen-env-shredded
rm -rf -- {REMOTE}
test ! -e {REMOTE} && echo generator-session-dir-absent
''')):
        try:
            o = ssh(role, script, timeout=180)
        except Exception as exc:
            o = f'{role} cleanup FAILED: {exc}'
        out += f'## {role}\n{o}\n'
    save('cleanup/hosts.txt', out)
    print(redact(out), flush=True)
    if d.get('hold_acquired'):
        hold = d['hold_file']
        o = ssh('server', f'''set -e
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
                if b'InvalidPermission.NotFound' not in (exc.stderr or b'') and b'NotFound' not in (exc.stderr or b''):
                    raise
        rows = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + receipt['group_id'])['SecurityGroupRules']
        remaining = [r['SecurityGroupRuleId'] for r in rows if r['SecurityGroupRuleId'] in receipt['rule_ids']]
        report[name] = {'rules_created': len(receipt['rule_ids']), 'remaining': len(remaining), 'checked_utc': utc()}
        if remaining:
            save('cleanup/rules.json', json.dumps(report, indent=2) + '\n')
            raise RuntimeError(f'BLOCKED: temporary {name} rule still present')
    save('cleanup/rules.json', json.dumps(report, indent=2) + '\n')
    print('temporary rules revoked; zero session rules remain: ' + json.dumps(report), flush=True)


def cmd_finish_cloud():
    d = state()
    cur = aws('ec2', 'describe-instances', '--instance-ids', iid('generator'), '--query', 'Reservations[].Instances[].State.Name')
    if cur != ['stopped']:
        res = aws('ec2', 'stop-instances', '--instance-ids', iid('generator'),
                  '--query', 'StoppingInstances[].{previous:PreviousState.Name,current:CurrentState.Name}')
        save('cleanup/generator-stop.json', json.dumps(res, indent=2) + '\n')
        for _ in range(90):
            cur = aws('ec2', 'describe-instances', '--instance-ids', iid('generator'), '--query', 'Reservations[].Instances[].State.Name')
            if cur == ['stopped']:
                break
            time.sleep(5)
        else:
            raise RuntimeError('BLOCKED: generator did not reach stopped')
    d['generator_stopped_utc'] = utc()
    d['generator_final_state'] = cur[0]
    save_state(d)
    print(f'generator verified {cur[0]} at {d["generator_stopped_utc"]}', flush=True)


def cmd_verify_cleanup():
    d = state()
    inst = instances(refresh=True)
    final = {role: i['State']['Name'] for role, i in inst.items()}
    errors = []
    if final['generator'] != 'stopped':
        errors.append('generator not stopped')
    if final['server'] != 'running':
        errors.append('server host not running')
    if d.get('hold_acquired'):
        errors.append('hold still marked acquired')
    hold_txt = (ROOT / 'cleanup/hold.txt').read_text() if (ROOT / 'cleanup/hold.txt').exists() else ''
    if 'deploy-hold-absent' not in hold_txt:
        errors.append('hold absence unproven')
    hosts = (ROOT / 'cleanup/hosts.txt').read_text() if (ROOT / 'cleanup/hosts.txt').exists() else ''
    for need in ('container-absent', 'env-files-shredded', 'session-dir-absent', 'udp-9600-free'):
        if need not in hosts:
            errors.append('server cleanup evidence missing: ' + need)
    out = ssh('server', f'''docker inspect g1cs-gs >/dev/null 2>&1 && echo g1cs-gs=PRESENT || echo g1cs-gs=absent
test -e {REMOTE} && echo session-dir=PRESENT || echo session-dir=absent
for f in {shlex.quote(d.get('hold_file') or '/home/gha-runner/deploy-hold')} /home/gha-runner/deploy-hold; do test -e "$f" && sed -n 's/^owner=/hold-owner=/p' "$f"; done; true
''')
    if 'PRESENT' in out or f'hold-owner={OWNER}' in out:
        errors.append('server host still has session state: ' + out.replace('\n', ' '))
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
    d['window'] = {k: d.get(k) for k in ('hold_set_utc', 'first_run_start_utc', 'last_run_end_utc', 'hold_cleared_utc',
                                          'generator_start_utc', 'generator_stopped_utc')}
    save_state(d)
    save('cleanup/verify.txt', json.dumps({'final_instances': final, 'errors': errors, 'window': d['window']}, indent=2) + '\n')
    if errors:
        raise RuntimeError('cleanup NOT verified: ' + '; '.join(errors))
    banner('CLEANUP VERIFIED\n' + '\n'.join(f'{k} = {v}' for k, v in d['window'].items()))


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
        'authorize-ssh': lambda: cmd_authorize_ssh(rest[0] if rest else 'server'),
        'prepare': lambda: cmd_prepare(opt('--slot')),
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
