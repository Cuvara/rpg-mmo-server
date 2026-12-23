#!/usr/bin/env python3
"""g6-nakama-login (2026-12-23) workstation driver. Record: backend/docs/measurements/2026-12-23-g6-nakama-login.md.

Adapted from backend/docs/measurements/2026-12-23-g1-cpu-shapes/driver.py (AWS/SSH helpers, deploy hold,
generator start/stop, redaction, audit) for one throwaway tenant g6nl-01 on the shared test VM.

Environment (nothing identifying is in this file):
  G6NL_SERVER_INSTANCE     instance id of the shared test VM (server host)
  G6NL_GENERATOR_INSTANCE  instance id of the separate-host generator
  SSH_KEY                  path of the SSH private key for both hosts
  AWS_REGION               region (or the AWS CLI default)
  G6NL_PRIVATE_DIR         optional: unredacted receipts outside the repo

Commands, in order:
  inspect | authorize-ssh [server|generator] | build | prepare | cells | cleanup | finish-cloud
  verify-cleanup | audit | analyze        (also: fetch, hold-status, revoke-rule)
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

RECORD = REPO / 'backend/docs/measurements/2026-12-23-g6-nakama-login.md'
REMOTE = '/home/ubuntu/g6-nakama-login-20261223'
OWNER = TASK = 'g6-nakama-login'
GH_REPO = 'Cuvara/rpg-mmo-server'
RULE_DESC = 'temp g6-nakama-login 2026-12-23'
UTC = dt.timezone.utc
SLOT_START = dt.datetime(2026, 12, 23, 9, 45, tzinfo=UTC)
HOLD_END = dt.datetime(2026, 12, 23, 11, 15, tzinfo=UTC)
LAST_CELL_START = dt.datetime(2026, 12, 23, 10, 50, tzinfo=UTC)
LEVELS = (25, 50, 100)
ARMS = ('pre-ramp', 'nak-ramp', 'nak-churn')

BIN = Path(os.environ.get('TEMP', '/tmp')) / 'g6nl-20261223-loadtest'
PRIV = Path(os.environ.get('G6NL_PRIVATE_DIR') or Path(os.environ.get('TEMP', '/tmp')) / 'g6nl-private-20261223')


def results_dir():
    sha = sp.run(['git', '-C', str(REPO), 'log', '-n1', '--diff-filter=A', '--format=%h', '--', str(RECORD)],
                 capture_output=True, text=True).stdout.strip()
    if not sha:
        sys.exit('the pre-registration commit of the record is not found')
    return REPO / f'backend/loadtest/results/2026-12-23-g6-nakama-login/{sha[:7]}'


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


def stamp():
    return utcnow().strftime('%Y%m%dT%H%M%SZ')


def banner(text):
    line = '=' * 72
    print(f'\n{line}\n{text}\n{line}\n', flush=True)


# ---------------------------------------------------------------- AWS, SSH, redaction (from g1-cpu-shapes)

def command(args, **kw):
    return sp.run(args, check=True, stdout=sp.PIPE, stderr=sp.PIPE, **kw)


def aws(*args):
    region = os.environ.get('AWS_REGION', '').strip()
    extra = ['--region', region] if region else []
    return json.loads(command(['aws', *extra, *args, '--output', 'json']).stdout or b'null')


_INST = {}


def instances(refresh=False):
    if refresh or not _INST:
        ids = [need_env('G6NL_SERVER_INSTANCE'), need_env('G6NL_GENERATOR_INSTANCE')]
        rows = aws('ec2', 'describe-instances', '--instance-ids', *ids)
        found = {i['InstanceId']: i for r in rows['Reservations'] for i in r['Instances']}
        _INST['server'], _INST['generator'] = found[ids[0]], found[ids[1]]
    return _INST


def iid(role):
    return need_env('G6NL_SERVER_INSTANCE' if role == 'server' else 'G6NL_GENERATOR_INSTANCE')


def addr(role):
    a = instances()[role].get('PublicIpAddress')
    if not a:
        a = instances(refresh=True)[role].get('PublicIpAddress')
    if not a:
        raise RuntimeError(f'BLOCKED: {role} has no public address')
    return a


def private_addr(role):
    return instances()[role]['PrivateIpAddress']


def private_values():
    vals = set()
    for name in ('G6NL_SERVER_INSTANCE', 'G6NL_GENERATOR_INSTANCE', 'SSH_KEY'):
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
    (re.compile(r'\b(JOIN_TOKEN_SECRET|JWT_SECRET|TRANSPORT_KEY|NAKAMA_SERVER_KEY)=(?![%$<"{])\S+'), r'\1=<secret>'),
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


def scp(role, source, dest):
    command(['scp', '-i', need_env('SSH_KEY'), '-o', 'BatchMode=yes', str(source), f'ubuntu@{addr(role)}:{dest}'])


# ---------------------------------------------------------------- session state, CI, hold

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


def ci_busy(tag):
    busy = []
    for wf in ('cd.yml', 'nightly-remote-smoke.yml'):
        rows = json.loads(command(['gh', 'run', 'list', '--repo', GH_REPO, '--workflow', wf, '--limit', '10',
                                   '--json', 'databaseId,status,conclusion,createdAt,headSha']).stdout)
        busy += [f'{wf}:{r["databaseId"]}:{r["status"]}' for r in rows if r['status'] != 'completed']
        save(f'ci/{tag}-{wf}.json', json.dumps(rows, indent=2) + '\n')
    return busy


def hold_path():
    p = ROOT / 'hold-path.txt'
    return p.read_text().strip() if p.exists() else '/home/gha-runner/deploy-hold'


def hold_status():
    hold = hold_path()
    out = ssh('server', f'''for f in {shlex.quote(hold)} /home/gha-runner/deploy-hold; do
  if test -e "$f"; then echo "path=$f $(tr '\\n' ' ' < "$f")"; fi
done
echo end
''')
    rows = [line for line in out.splitlines() if line.startswith('path=')]
    with (ROOT / 'hold-polls.ndjson').open('a', encoding='utf-8') as s:
        s.write(redact(json.dumps({'observed_utc': utc(), 'holds': rows})) + '\n')
    print(rows, flush=True)
    return rows


# ---------------------------------------------------------------- commands

def cmd_inspect():
    inst = instances(refresh=True)
    states = {role: i['State']['Name'] for role, i in inst.items()}
    save('initial-instances.json', json.dumps(states, indent=2) + '\n')
    if states['server'] != 'running' or states['generator'] != 'stopped':
        raise RuntimeError(f'BLOCKED: instance states {states}')
    busy = ci_busy('inspect')
    variables = json.loads(command(['gh', 'variable', 'list', '--repo', GH_REPO, '--json', 'name,value']).stdout)
    hold = next((v['value'] for v in variables if v['name'] == 'DEPLOY_HOLD_FILE'), '') or '/home/gha-runner/deploy-hold'
    save('hold-path.txt', hold + '\n')
    out = ssh('server', f'''hostname
echo ---
for c in age age-keygen jq openssl python3; do command -v $c >/dev/null && echo "tool-ok $c" || echo "tool-MISSING $c"; done
sudo -n true && echo sudo-ok || echo sudo-MISSING
docker inspect rpg-nakama --format 'shared_nakama={{{{.Config.Image}}}}'
test -r /home/ubuntu/rpg-mmo-server/backend/deploy/modules/nakama.so && echo nakama-so-ok || echo nakama-so-MISSING
for i in rpg-mmo/gameserver-dotnet:dev rpg-mmo/gateway:dev heroiclabs/nakama:3.40.0 postgres:16.4-alpine redis:7.4-alpine; do docker image inspect "$i" >/dev/null 2>&1 && echo "image-ok $i" || echo "image-MISSING $i"; done
echo "listening-2xxxx=$(ss -Hltun | awk '{{print $5}}' | grep -cE ':2[0-9]{{4}}$')"
echo "tenant-containers=$(docker ps -a --format '{{{{.Names}}}}' | grep -c '^rpgt-')"
test -e {REMOTE} && echo session-dir=PRESENT || echo session-dir=absent
uptime
free -m | head -2
df -h / | tail -1
''')
    remember(out.split('---', 1)[0].strip())
    save('preflight-server.txt', out)
    print(redact(out), flush=True)
    rows = hold_status()
    problems = (['CI busy: ' + ','.join(busy)] if busy else []) + (['hold present'] if rows else [])
    problems += [line for line in out.splitlines() if 'MISSING' in line or 'PRESENT' in line]
    print('inspect: ' + ('OK' if not problems else 'PROBLEMS ' + '; '.join(problems)), flush=True)


def cmd_authorize_ssh(role='server'):
    with urllib.request.urlopen('https://checkip.amazonaws.com', timeout=15) as response:
        operator = str(ipaddress.IPv4Address(response.read().decode().strip()))
    remember(operator)
    group = instances()[role]['SecurityGroups'][0]['GroupId']
    rules = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + group)['SecurityGroupRules']
    covered = [r for r in rules if not r['IsEgress'] and r.get('IpProtocol') in ('tcp', '-1')
               and (r.get('IpProtocol') == '-1' or r.get('FromPort', 65536) <= 22 <= r.get('ToPort', -1))
               and r.get('CidrIpv4') and ipaddress.IPv4Address(operator) in ipaddress.IPv4Network(r['CidrIpv4'])]
    p = private_state()
    if covered:
        p.setdefault('ssh_rules', {})[role] = {'group_id': group, 'rule_ids': []}
        save_private(p)
        print(f'{role}: existing SSH rule covers this operator; no rule added', flush=True)
        return
    res = aws('ec2', 'authorize-security-group-ingress', '--group-id', group, '--ip-permissions', json.dumps([{
        'IpProtocol': 'tcp', 'FromPort': 22, 'ToPort': 22,
        'IpRanges': [{'CidrIp': operator + '/32', 'Description': RULE_DESC + ' ssh'}]}]))
    p.setdefault('ssh_rules', {})[role] = {'group_id': group, 'rule_ids': [r['SecurityGroupRuleId'] for r in res['SecurityGroupRules']]}
    save_private(p)
    save(f'ssh-access-{role}.json', json.dumps({'rules_created': len(p['ssh_rules'][role]['rule_ids']), 'created_utc': utc()}) + '\n')
    print(f'{role}: temporary SSH /32 rule created (ids kept outside the repo)', flush=True)


def cmd_build():
    if sp.run(['git', '-C', str(REPO), 'status', '--porcelain', '--', 'backend/loadtest', 'backend/shared', ':!backend/loadtest/results'],
              capture_output=True, text=True).stdout.strip():
        raise RuntimeError('BLOCKED: loadtest/shared tree is not clean')
    head = sp.run(['git', '-C', str(REPO), 'rev-parse', 'HEAD'], capture_output=True, text=True).stdout.strip()
    env = dict(os.environ, CGO_ENABLED='0', GOOS='linux', GOARCH='amd64')
    command(['go', 'build', '-trimpath', '-o', str(BIN), './cmd/loadtest'], cwd=REPO / 'backend/loadtest', env=env)
    digest = hashlib.sha256(BIN.read_bytes()).hexdigest()
    ver = command(['go', 'version', '-m', str(BIN)]).stdout.decode().replace(str(BIN), '<binary>')
    save('build-metadata.txt', f'commit={head}\nbinary=loadtest sha256={digest}\nbuilt_utc={utc()}\n'
         f'flags=CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath\n\n{ver}')
    print(f'loadtest built at {head[:12]} sha256={digest}', flush=True)


def check_binary():
    meta = (ROOT / 'build-metadata.txt').read_text()
    digest = hashlib.sha256(BIN.read_bytes()).hexdigest()
    if f'binary=loadtest sha256={digest}' not in meta:
        raise RuntimeError('BLOCKED: loadtest binary hash differs from build-metadata.txt')
    return digest


def deploy_archive():
    head = sp.run(['git', '-C', str(REPO), 'rev-parse', 'HEAD'], capture_output=True, text=True).stdout.strip()
    PRIV.mkdir(parents=True, exist_ok=True)
    tar = PRIV / 'deploy.tar'
    data = command(['git', '-C', str(REPO), 'archive', '--format=tar', f'{head}:backend/deploy']).stdout
    tar.write_bytes(data)
    save('session/deploy-archive.txt', f'git archive {head}:backend/deploy sha256={hashlib.sha256(data).hexdigest()}\n')
    return tar


def cmd_prepare():
    now = utcnow()
    if not (SLOT_START <= now < LAST_CELL_START):
        raise RuntimeError(f'BLOCKED: now {now:%H:%MZ} is outside the slot')
    d = state()
    if d.get('hold_acquired'):
        raise RuntimeError('BLOCKED: already prepared')
    check_binary()
    busy = ci_busy('prepare')
    if busy:
        raise RuntimeError('BLOCKED: CI busy: ' + ','.join(busy))
    if hold_status():
        raise RuntimeError('BLOCKED: a deploy hold exists (another lane); wait')
    hold = hold_path()
    expires = HOLD_END.strftime('%Y-%m-%dT%H:%M:%SZ')
    out = ssh('server', f'''set -e
test ! -e {shlex.quote(hold)}
test ! -e /home/gha-runner/deploy-hold
printf 'owner={OWNER}\\ntask={TASK}\\nexpires=%s\\n' {expires} | sudo -u gha-runner sh -c 'umask 0027; set -C; cat > "$1"' sh {shlex.quote(hold)}
cat {shlex.quote(hold)}
printf 'hold_set_utc=%s\\n' "$(date -u +%FT%TZ)"
''')
    d = {'hold_file': hold, 'hold_acquired': True, 'hold_set_utc': re.search(r'hold_set_utc=(\S+)', out).group(1),
         'hold_expires': expires, 'runs': [], 'prepare_utc': utc()}
    save_state(d)
    save('deploy-hold.txt', out)
    banner(f'DEPLOY HOLD SET {d["hold_set_utc"]} (expires {expires}) - send this to the run lead')
    try:
        prepare_rest(d)
    except Exception:
        print('prepare failed after the hold was taken: run cleanup, finish-cloud, verify-cleanup', file=sys.stderr)
        raise


def prepare_rest(d):
    # Throwaway tenant first (it decides the port block), then the generator and the rule.
    if not d.get('deploy_archive_sent'):
        tar = deploy_archive()
        scp('server', tar, f'{REMOTE}.deploy.tar')
    scp('server', HERE / 'server-arm.sh', '/tmp/g6nl-server-arm.sh')
    remember(private_addr('server'), addr('server'))
    out = ssh('server', f'''set -e
if test -d {REMOTE}/state/env; then bash /tmp/g6nl-server-arm.sh finish; else bash /tmp/g6nl-server-arm.sh setup {private_addr('server')}; fi
mv /tmp/g6nl-server-arm.sh {REMOTE}/server-arm.sh; chmod 700 {REMOTE}/server-arm.sh
''', timeout=900)
    print(redact(out), flush=True)
    m = re.search(r'gateway=(\d+) gateway_metrics=(\d+) game=(\d+) game_metrics=(\d+) nakama_http=(\d+) nakama_metrics=(\d+)', out)
    if not m:
        raise RuntimeError('BLOCKED: tenant ports not found')
    d['ports'] = dict(zip(('gateway', 'gateway_metrics', 'game', 'game_metrics', 'nakama_http', 'nakama_metrics'), map(int, m.groups())))
    d['tenant_up_utc'] = utc()
    save_state(d)
    gstate = aws('ec2', 'describe-instances', '--instance-ids', iid('generator'), '--query', 'Reservations[].Instances[].State.Name')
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
    remember(addr('generator'), private_addr('generator'))
    group = instances()['server']['SecurityGroups'][0]['GroupId']
    src = private_addr('generator') + '/32'
    P = d['ports']
    perms = [{'IpProtocol': proto, 'FromPort': P[k], 'ToPort': P[k], 'IpRanges': [{'CidrIp': src, 'Description': RULE_DESC}]}
             for proto, k in (('tcp', 'gateway'), ('tcp', 'nakama_http'), ('udp', 'game'))]
    res = aws('ec2', 'authorize-security-group-ingress', '--group-id', group, '--ip-permissions', json.dumps(perms))
    p = private_state()
    p['tenant_rule'] = {'group_id': group, 'rule_ids': [r['SecurityGroupRuleId'] for r in res['SecurityGroupRules']]}
    save_private(p)
    save('tenant-rule.json', json.dumps({'ports': ['tcp gateway', 'tcp nakama_http', 'udp game'], 'source': '<generator-private>/32',
                                         'description': RULE_DESC, 'rules_created': len(p['tenant_rule']['rule_ids']),
                                         'created_utc': utc()}, indent=2) + '\n')
    time.sleep(20)
    for _ in range(12):
        try:
            ssh('generator', 'true', timeout=30)
            break
        except (sp.SubprocessError, RuntimeError):
            time.sleep(10)
    out = ssh('generator', f'''set -e
hostname
echo ---
test ! -e {REMOTE}
mkdir -p {REMOTE}/evidence/session; chmod 700 {REMOTE}
sudo systemctl stop apt-daily.timer apt-daily-upgrade.timer unattended-upgrades 2>/dev/null || true
lscpu | grep -E '^(Model name|CPU\\(s\\))' > {REMOTE}/evidence/session/host-facts.txt
''')
    remember(out.split('---', 1)[0].strip())
    scp('generator', HERE / 'gen-arm.sh', f'{REMOTE}/gen-arm.sh')
    scp('generator', BIN, f'{REMOTE}/loadtest')
    for name, mode in (('gen.env', '600'), ('tls.crt', '644')):
        srcp = sp.Popen(ssh_base() + ['ubuntu@' + addr('server'), f'cat {REMOTE}/{name}'], stdout=sp.PIPE, stderr=sp.PIPE)
        command(ssh_base() + ['ubuntu@' + addr('generator'), f'umask 077; cat > {REMOTE}/{name}; chmod {mode} {REMOTE}/{name}'],
                stdin=srcp.stdout)
        srcp.stdout.close()
        if srcp.wait() != 0:
            raise RuntimeError(f'{name} pipe failed')
    out = ssh('generator', f'''set -e
chmod 700 {REMOTE}/loadtest {REMOTE}/gen-arm.sh
stat -c 'gen.env mode=%a' {REMOTE}/gen.env
sha256sum {REMOTE}/loadtest | cut -d' ' -f1 | tee {REMOTE}/evidence/session/binary-sha256.txt
''')
    if check_binary() not in out:
        raise RuntimeError('BLOCKED: uploaded binary hash differs')
    d['prepared'] = True
    save_state(d)
    cmd_fetch()
    print('prepared: hold set, tenant up, generator running, tenant rule created', flush=True)


def order():
    cells = [('idle', 0, 1)]
    for k in (1, 2):
        for n in LEVELS:
            cells += [(arm, n, k) for arm in ARMS]
    return cells


def run_cell(arm, n, k):
    d = state()
    rid = f'g6n-{arm}-p{n}-r{k}-{stamp()}'
    rec = {'run': rid, 'arm': arm, 'players': n, 'round': k, 'start_utc': utc(), 'ci_busy': ci_busy('before-' + rid)}
    print(redact(ssh('server', f'bash {REMOTE}/server-arm.sh start {rid}', timeout=240)), flush=True)
    if arm == 'idle':
        time.sleep(60)
    else:
        P = d['ports']
        ssh('generator', f'nohup bash {REMOTE}/gen-arm.sh {rid} {arm} {n} {private_addr("server")} '
                         f'{P["gateway"]} {P["nakama_http"]} >/dev/null 2>&1 </dev/null &')
        t0 = time.monotonic()
        while True:
            done = ssh('generator', f'test -f {REMOTE}/evidence/{rid}/DONE && echo done || echo running').strip()
            print(f'{rid} {done} elapsed={round(time.monotonic() - t0)}', flush=True)
            if done == 'done':
                break
            if time.monotonic() - t0 > 420:
                ssh('generator', "pkill -f 'g6-nakama-login-20261223/loadtest ' || true")
                rec['timeout'] = True
                break
            time.sleep(10)
    print(redact(ssh('server', f'bash {REMOTE}/server-arm.sh stop {rid}', timeout=180)), flush=True)
    rec['end_utc'] = utc()
    rec['ci_busy_after'] = ci_busy('after-' + rid)
    d = state()
    d.setdefault('runs', []).append(rec)
    d.setdefault('first_run_start_utc', rec['start_utc'])
    d['last_run_end_utc'] = rec['end_utc']
    save_state(d)
    cmd_fetch()
    try:
        analyze.print_run(analyze.load_run(ROOT, rid))
    except Exception as exc:  # noqa: BLE001
        print(f'analyze failed for {rid}: {exc}', flush=True)


def cmd_cells():
    d = state()
    if not d.get('prepared'):
        raise RuntimeError('BLOCKED: not prepared')
    done = {(r['arm'], r['players'], r['round']) for r in d.get('runs', [])}
    budget = int(os.environ.get('G6NL_MAX_CELLS', '99'))
    for arm, n, k in order():
        if budget <= 0:
            return
        if (arm, n, k) in done:
            continue
        if utcnow() >= LAST_CELL_START:
            d = state()
            d.setdefault('not_run', []).append(f'{arm}-p{n}-r{k}')
            save_state(d)
            print(f'NOT_RUN {arm}-p{n}-r{k}: past {LAST_CELL_START:%H:%MZ}', flush=True)
            continue
        run_cell(arm, n, k)
        budget -= 1


def cmd_fetch():
    for role in ('server', 'generator'):
        try:
            data = command(ssh_base() + ['ubuntu@' + addr(role), f'test -d {REMOTE}/evidence && tar -C {REMOTE} -czf - evidence']).stdout
        except (sp.CalledProcessError, RuntimeError):
            print(f'fetch: no evidence on {role}', flush=True)
            continue
        with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tar:
            for member in tar.getmembers():
                if not member.isfile():
                    continue
                parts = Path(member.name).parts[1:]
                if not parts or '..' in parts or Path(member.name).is_absolute():
                    raise RuntimeError('unsafe remote evidence path')
                if parts[-1] in ('gen.env', 'samplers.pid', 'tls.crt'):
                    continue
                target = (ROOT / role).joinpath(*parts)
                target.parent.mkdir(parents=True, exist_ok=True)
                clean = redact(tar.extractfile(member).read().decode('utf-8', errors='replace')).encode()
                if len(clean) > 500000:
                    target.with_suffix(target.suffix + '.gz').write_bytes(gzip.compress(clean, mtime=0))
                else:
                    target.write_bytes(clean)


def cmd_cleanup():
    d = state()
    out = ''
    try:
        o = ssh('server', f'test -e {REMOTE}/server-arm.sh && bash {REMOTE}/server-arm.sh teardown || echo no-session', timeout=600)
    except Exception as exc:  # noqa: BLE001
        o = f'teardown FAILED: {exc}'
    out += f'## server teardown\n{o}\n'
    cmd_fetch()
    for role, script in (('server', f'if test -e {REMOTE}/server-arm.sh; then bash {REMOTE}/server-arm.sh cleanup; '
                                    f'else rm -f /tmp/g6nl-server-arm.sh {REMOTE}.deploy.tar; echo session-dir-absent; fi'),
                         ('generator', f'''pkill -f 'g6-nakama-login-20261223/loadtest ' || true
if test -e {REMOTE}/gen.env; then shred -u {REMOTE}/gen.env; fi
sudo systemctl start apt-daily.timer apt-daily-upgrade.timer 2>/dev/null || true
rm -rf -- {REMOTE}; test ! -e {REMOTE} && echo generator-session-dir-absent''')):
        try:
            o = ssh(role, script, timeout=300)
        except Exception as exc:  # noqa: BLE001
            o = f'{role} cleanup FAILED: {exc}'
        out += f'## {role}\n{o}\n'
    save('cleanup/hosts.txt', out)
    print(redact(out), flush=True)
    if d.get('hold_acquired'):
        hold = d['hold_file']
        o = ssh('server', f'''set -e
grep -qx 'owner={OWNER}' {shlex.quote(hold)}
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


def receipts():
    p = private_state()
    return [('tenant', p.get('tenant_rule'))] + [(f'ssh-{k}', v) for k, v in (p.get('ssh_rules') or {}).items()]


def cmd_revoke_rule():
    report = {}
    for name, receipt in receipts():
        if not receipt:
            continue
        if receipt['rule_ids']:
            try:
                aws('ec2', 'revoke-security-group-ingress', '--group-id', receipt['group_id'], '--security-group-rule-ids', *receipt['rule_ids'])
            except sp.CalledProcessError as exc:
                if b'NotFound' not in (exc.stderr or b''):
                    raise
        rows = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + receipt['group_id'])['SecurityGroupRules']
        remaining = [r for r in rows if r['SecurityGroupRuleId'] in receipt['rule_ids']]
        report[name] = {'rules_created': len(receipt['rule_ids']), 'remaining': len(remaining), 'checked_utc': utc()}
    save('cleanup/rules.json', json.dumps(report, indent=2) + '\n')
    print('rules: ' + json.dumps(report), flush=True)
    if any(v['remaining'] for v in report.values()):
        raise RuntimeError('BLOCKED: a temporary rule remains')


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
    final = {role: i['State']['Name'] for role, i in instances(refresh=True).items()}
    errors = []
    if final['generator'] != 'stopped':
        errors.append('generator not stopped')
    if d.get('hold_acquired'):
        errors.append('hold still acquired')
    hosts = (ROOT / 'cleanup/hosts.txt').read_text() if (ROOT / 'cleanup/hosts.txt').exists() else ''
    for need in ('tenant-purged', 'session-dir-absent', 'identity-absent', 'container-absent', 'generator-session-dir-absent'):
        if need not in hosts:
            errors.append('cleanup evidence missing: ' + need)
    out = ssh('server', f'''echo "tenant-containers=$(docker ps -aq --filter name=^rpgt-g6nl-01- | wc -l)"
echo "tenant-volumes=$(docker volume ls -q | grep -c '^rpg-t-g6nl-01')"
test -e {REMOTE} && echo session-dir=PRESENT || echo session-dir=absent
test -e /dev/shm/g6nl-20261223 && echo identity=PRESENT || echo identity=absent
for f in {shlex.quote(d.get('hold_file') or '/home/gha-runner/deploy-hold')} /home/gha-runner/deploy-hold; do test -e "$f" && sed -n 's/^owner=/hold-owner=/p' "$f"; done; true
''')
    if 'PRESENT' in out or f'hold-owner={OWNER}' in out or 'tenant-containers=0' not in out or 'tenant-volumes=0' not in out:
        errors.append('server still has session state: ' + out.replace('\n', ' '))
    for name, receipt in receipts():
        if receipt:
            rows = aws('ec2', 'describe-security-group-rules', '--filters', 'Name=group-id,Values=' + receipt['group_id'])['SecurityGroupRules']
            if any(r['SecurityGroupRuleId'] in receipt['rule_ids'] for r in rows):
                errors.append(f'{name} rule remains')
    d['window'] = {k: d.get(k) for k in ('hold_set_utc', 'tenant_up_utc', 'generator_start_utc', 'first_run_start_utc',
                                          'last_run_end_utc', 'hold_cleared_utc', 'generator_stopped_utc')}
    d['cleanup_verified'] = not errors
    d['cleanup_verified_utc'] = utc()
    save_state(d)
    save('cleanup/verify.txt', json.dumps({'final_instances': final, 'server': out, 'errors': errors, 'window': d['window']}, indent=2) + '\n')
    if errors:
        raise RuntimeError('cleanup NOT verified: ' + '; '.join(errors))
    banner('CLEANUP VERIFIED\n' + '\n'.join(f'{k} = {v}' for k, v in d['window'].items()))


def cmd_audit():
    targets = [p for p in ROOT.rglob('*') if p.is_file()] if ROOT.exists() else []
    targets += [p for p in HERE.rglob('*') if p.is_file() and p.suffix in ('.py', '.sh', '.md', '.json', '.txt')]
    targets.append(RECORD)
    values = private_values()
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
        if re.search('-' * 5 + 'BEGIN [A-Z ]*PRIVATE ' + 'KEY' + '-' * 5 + '|AGE-SECRET' + '-KEY-', text):
            hits.append(f'{rel}: key material')
        if re.search(r'(?i)\$\s?\d+(?:\.\d+)?\s*(?:/\s*(?:h|hr|hour|mo|month))', text):
            hits.append(f'{rel}: price-like text')
    print(f'audit: {len(targets)} files, {len(hits)} hits', flush=True)
    for h in sorted(set(hits)):
        print('  ' + h)
    if hits:
        raise SystemExit(1)


def cmd_analyze():
    analyze.main([str(ROOT)])


def main(argv):
    if not argv:
        print(__doc__)
        return 2
    cmd, rest = argv[0], argv[1:]
    ROOT.mkdir(parents=True, exist_ok=True)
    table = {'inspect': cmd_inspect, 'build': cmd_build, 'prepare': cmd_prepare, 'cells': cmd_cells, 'fetch': cmd_fetch,
             'cleanup': cmd_cleanup, 'revoke-rule': cmd_revoke_rule, 'finish-cloud': cmd_finish_cloud,
             'verify-cleanup': cmd_verify_cleanup, 'audit': cmd_audit, 'analyze': cmd_analyze, 'hold-status': hold_status,
             'prepare-resume': lambda: prepare_rest(state()),
             'authorize-ssh': lambda: cmd_authorize_ssh(rest[0] if rest else 'server')}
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
