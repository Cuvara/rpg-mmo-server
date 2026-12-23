"""DC0 + DC1a-DC1d session driver adapted from the 2026-12-21 driver (itself from 2026-12-14).

The helpers live beside the record; the results root is a separate directory.
Addresses are resolved in memory and redacted before local evidence is written.
Cells: dc0 (control, no netem) then dc1a, dc1b, dc1c, dc1d (each: 5 % generator
ingress netem loss, exactly the 2026-12-21 DC1 definition).
"""
import datetime as dt
import gzip
import hashlib
import io
import ipaddress
import json
import os
from pathlib import Path
import re
import shlex
import subprocess as sp
import sys
import tarfile
import time
import urllib.request

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[3]
ROOT = REPO/'backend/loadtest/results/2026-12-22-test-measure-s9-vm-measure-i4b-dc1-cells'
DEPLOY = '/home/ubuntu/rpg-mmo-server/backend/deploy'
REMOTE = '/home/ubuntu/g5-dc1-cells-20261222'
OWNER = 'i4b-dc1-cells'
PREFIX = 'g5-dc1-cells-'
CELLS = ('dc0', 'dc1a', 'dc1b', 'dc1c', 'dc1d')   # order is the pre-registered order
HOLD_MINUTES = 150            # hold expiry at most 2 h 30 min after acquisition
RENEW_MINUTES = 60            # one renewal at most, expiry at most 60 min after it
MIN_HOLD_LEFT_SEC = 25*60     # stop rule 3: no cell with less than 25 min of hold left
CELL_SEC = 15*60              # planned VM time per cell
SMOKE_WINDOW = ((9, 41), (16, 2))   # nightly smoke rule, UTC: no tenant or load containers
# Pre-data addendum 2026-12-22: the scheduled s8 tenant backup (about 2026-12-23T04:52Z, short, small I/O);
# no cell may overlap 04:45Z-05:05Z that day (record section 2.3).
BLOCKED_WINDOWS = ((dt.datetime(2026, 12, 23, 4, 45, tzinfo=dt.timezone.utc),
                    dt.datetime(2026, 12, 23, 5, 5, tzinfo=dt.timezone.utc), 's8 tenant backup'),)
BINARIES = {name: Path(os.environ.get('TEMP', '/tmp'))/('g5-dc1-cells-'+name)
            for name in ('loadtest', 'churnjudge')}
SERVER = 'i-0e0b34428ab071e3c'
GENERATOR = 'i-06c39713c4bc8202d'
KEY = os.environ.get('SSH_KEY', '').strip()
if not KEY:
    sys.exit('SSH_KEY must name the authorized SSH private key file')
SSH = ['ssh', '-i', KEY, '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=accept-new',
       '-o', 'ServerAliveInterval=20', '-o', 'ConnectTimeout=15']


def command(args, **kw):
    return sp.run(args, check=True, stdout=sp.PIPE, stderr=sp.PIPE, **kw)


instances = json.loads(command(['aws', 'ec2', 'describe-instances', '--instance-ids',
    SERVER, GENERATOR, '--output', 'json']).stdout)
instances = {i['InstanceId']: i for r in instances['Reservations'] for i in r['Instances']}
SRV = instances[SERVER].get('PublicIpAddress', '')
GEN = instances[GENERATOR].get('PublicIpAddress', '')
PRIVATE = instances[SERVER]['PrivateIpAddress']


def redact(value):
    value = value.replace(KEY, '<ssh-key>')
    for instance in instances.values():
        for field in ('PrivateIpAddress', 'PublicIpAddress'):
            addr = instance.get(field)
            if addr:
                value = value.replace(''.join(f'{int(p):02x}' for p in addr.split('.')), '<redacted-ip-hex>')
    return re.sub(r'\b(?:\d{1,3}\.){3}\d{1,3}\b',
        lambda m: m[0] if m[0] in ('127.0.0.1', '0.0.0.0') else '<redacted-ip>', value)


def save(name, value):
    (ROOT/name).write_text(redact(value), encoding='utf-8', newline='\n')


def ssh(script):
    return command(SSH+['ubuntu@'+SRV, 'bash -s'], input=script.encode(), timeout=240).stdout.decode()


def ssh_host(host, script, timeout=240):
    return command(SSH+['ubuntu@'+host, 'bash -s'], input=script.encode(), timeout=timeout).stdout.decode()


def utc():
    return dt.datetime.now(dt.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')


def cd_check(name):
    rows = json.loads(command(['gh', 'run', 'list', '--repo', 'Cuvara/rpg-mmo-server',
        '--workflow', 'cd.yml', '--limit', '30', '--json',
        'databaseId,status,conclusion,headSha,createdAt']).stdout)
    save(name, json.dumps(rows, indent=2)+'\n')
    if any(r['status'] != 'completed' for r in rows):
        raise RuntimeError('BLOCKED: cd.yml has a non-completed run')


def wait_for_cd(run_id):
    """Wait for a cd.yml run that started after the hold; give up when too little hold is left."""
    if not re.fullmatch(r'\d{6,}', run_id):
        raise RuntimeError('cd run id must be digits')
    while True:
        row = json.loads(command(['gh','run','view',run_id,'--repo','Cuvara/rpg-mmo-server',
            '--json','databaseId,status,conclusion,headSha,createdAt,updatedAt,jobs']).stdout)
        save('cd-run-'+run_id+'.json', json.dumps(row,indent=2)+'\n')
        status = {'observed_utc':utc(), 'status':row['status'], 'conclusion':row['conclusion'],
            'running_jobs':[j['name'] for j in row['jobs'] if j['status']=='in_progress']}
        with (ROOT/'cd-wait.ndjson').open('a',encoding='utf-8') as stream:
            stream.write(json.dumps(status)+'\n')
        print(json.dumps(status),flush=True)
        if row['status']=='completed':
            print(json.dumps([{'name':j['name'],'conclusion':j['conclusion']} for j in row['jobs']]),flush=True)
            return
        if hold_left_sec() < MIN_HOLD_LEFT_SEC:
            raise RuntimeError('BLOCKED: CD run did not complete with 25 min of hold left; cleanup required')
        time.sleep(60)


def refresh_preflight(run_id):
    row = json.loads((ROOT/('cd-run-'+run_id+'.json')).read_text())
    if row['status'] != 'completed':
        raise RuntimeError('CD run is not complete')
    jobs = {j['name']:j for j in row['jobs']}
    deploy_names = [name for name in jobs if name.startswith('Deploy to ')]
    if len(deploy_names) != 1:
        raise RuntimeError('BLOCKED: cannot identify the CD deployment job')
    required = {'Back up databases', 'Deploy manual rpg-mmo-meta', deploy_names[0]}
    if not required.issubset(jobs) or any(jobs[name]['conclusion']!='skipped' for name in required):
        raise RuntimeError('BLOCKED: expected CD deploy/database jobs were not all skipped')
    hold_job = jobs['Check measurement deploy hold']
    if hold_job['conclusion'] != 'success':
        raise RuntimeError('BLOCKED: measurement hold job was not successful')
    output = command(['gh','run','view',run_id,'--repo','Cuvara/rpg-mmo-server',
        '--job',str(hold_job['databaseId']),'--log']).stdout.decode()
    save('cd-hold-check-'+run_id+'.log', output)
    output = ssh(f'''set -e
test "$(docker inspect rpg-gameserver --format '{{{{.Image}}}}')" = "$(cat {REMOTE}/original-image)"
if pgrep -x Runner.Worker >/dev/null; then echo 'BLOCKED: runner worker is still active' >&2; exit 75; fi
echo runner-idle
uptime
vmstat -t 1 21
bash {REMOTE}/server-arm.sh verify
''')
    save('preflight-after-cd-server.txt', output)
    print(redact(output), flush=True)
    output = ssh_host(GEN, 'set -e; uptime; vmstat -t 1 21')
    save('preflight-after-cd-generator.txt', output)
    print(redact(output), flush=True)
    cd_check('cd-after-wait.json')
    print('CD complete, deploy jobs skipped, image unchanged, runner idle, host baseline samples recorded', flush=True)


def session():
    return json.loads((ROOT/'session-state.json').read_text())


def save_session(data):
    save('session-state.json', json.dumps(data, indent=2)+'\n')


def hold_status():
    hold = (ROOT/'hold-path.txt').read_text().strip()
    output = ssh(f'''set -e
now=$(date -u +%FT%TZ)
if test ! -e {shlex.quote(hold)}; then
  jq -cn --arg t "$now" '{{state:"absent",observed_utc:$t}}'
else
  owner=$(sed -n 's/^owner=//p' {shlex.quote(hold)})
  task=$(sed -n 's/^task=//p' {shlex.quote(hold)})
  expires=$(sed -n 's/^expires=//p' {shlex.quote(hold)})
  status=active
  epoch=$(date -u -d "$expires" +%s 2>/dev/null || echo 9999999999)
  if ((epoch <= $(date -u +%s))); then status=expired; fi
  jq -cn --arg t "$now" --arg state "$status" --arg owner "$owner" --arg task "$task" --arg expires "$expires" '{{state:$state,owner:$owner,task:$task,expires:$expires,observed_utc:$t}}'
fi
''')
    row = json.loads(output)
    with (ROOT/'hold-polls.ndjson').open('a', encoding='utf-8') as stream:
        stream.write(json.dumps(row)+'\n')
    print(json.dumps(row), flush=True)
    return row


def hold_left_sec():
    """Seconds until the session hold expires (the hold file must carry this task's owner)."""
    hold = session()['hold_file']
    output = ssh(f'''set -e
grep -qx 'owner={OWNER}' {shlex.quote(hold)}
grep -qx 'task={OWNER}' {shlex.quote(hold)}
expires=$(sed -n 's/^expires=//p' {shlex.quote(hold)})
echo $(( $(date -u -d "$expires" +%s) - $(date -u +%s) ))
''')
    return int(output.strip().splitlines()[-1])


def renew_hold():
    """One renewal at most; recorded in session-state.json and hold-renewal.txt."""
    data = session()
    if data.get('hold_renewals', 0) >= 1:
        raise RuntimeError('BLOCKED: the hold was already renewed once')
    hold = data['hold_file']
    output = ssh(f'''set -e
grep -qx 'owner={OWNER}' {shlex.quote(hold)}
grep -qx 'task={OWNER}' {shlex.quote(hold)}
printf 'owner={OWNER}\ntask={OWNER}\nexpires=%s\n' "$(date -u -d '+{RENEW_MINUTES} minutes' +%FT%TZ)" | sudo -u gha-runner sh -c 'umask 0027; cat > "$1"' sh {shlex.quote(hold)}
cat {shlex.quote(hold)}
printf 'hold_renewed_utc=%s\n' "$(date -u +%FT%TZ)"
''')
    save('hold-renewal.txt', output)
    data['hold_renewals'] = data.get('hold_renewals', 0) + 1
    save_session(data)
    print(redact(output), flush=True)


def smoke_overlap(now, seconds):
    """True when [now, now+seconds] touches the nightly smoke window (UTC)."""
    end = now + dt.timedelta(seconds=seconds)
    for day in (-1, 0, 1):
        base = (now + dt.timedelta(days=day)).replace(hour=0, minute=0, second=0, microsecond=0)
        lo = base.replace(hour=SMOKE_WINDOW[0][0], minute=SMOKE_WINDOW[0][1])
        hi = base.replace(hour=SMOKE_WINDOW[1][0], minute=SMOKE_WINDOW[1][1])
        if now < hi and end > lo:
            return True
    return False


def guard(cell, rerun):
    """Stop-rule checks that must pass before a cell starts (record section 2.5)."""
    data = session()
    if data.get('series_stopped'):
        raise RuntimeError('BLOCKED: series stopped: '+data['series_stopped'])
    pending = data.get('invalid_pending')
    if rerun and not pending:
        raise RuntimeError('BLOCKED: --rerun needs an INVALID cell awaiting its one rerun')
    if pending and not (rerun and pending['cell'] == cell):
        raise RuntimeError('BLOCKED: cell '+pending['run']+' is INVALID; rerun it once with `run '+pending['cell']+' --rerun` or stop the series')
    done = data.setdefault('cells_done', [])
    if not rerun:
        expected = next((c for c in CELLS if c not in done), None)
        if cell != expected:
            raise RuntimeError('BLOCKED: next cell in the pre-registered order is '+str(expected))
    left = hold_left_sec()
    if left < MIN_HOLD_LEFT_SEC:
        raise RuntimeError('BLOCKED: stop rule 3: less than 25 min of hold left ('+str(left)+' s)')
    if smoke_overlap(dt.datetime.now(dt.timezone.utc), CELL_SEC):
        raise RuntimeError('BLOCKED: stop rule 3: the nightly smoke window (09:41Z-16:02Z) would be entered')
    now = dt.datetime.now(dt.timezone.utc)
    for lo, hi, why in BLOCKED_WINDOWS:
        if now < hi and now + dt.timedelta(seconds=CELL_SEC) > lo:
            raise RuntimeError('BLOCKED: stop rule 3: the '+why+' window ('+lo.isoformat()+' to '+hi.isoformat()+') would be entered')
    return left


def judge_stop_check(run, cell):
    """After a cell: invalid -> INVALID.txt; (b) candidate or hold defect -> stop the series."""
    data = session()
    result = json.loads((ROOT/run/'result.json').read_text())
    churn = result.get('churn', {})
    reasons = []
    verdict = result.get('verdict', {})
    if verdict.get('invalid'):
        reasons.append('harness verdict invalid')
    if churn.get('events_schema') != 'rpg-mmo.churn-events/v1' or not churn.get('events'):
        reasons.append('event field absent or zero events (instrument not live)')
    judge_path = ROOT/run/'churnjudge.json'
    judge = json.loads(judge_path.read_text()) if judge_path.exists() else None
    if judge is None:
        reasons.append('churnjudge.json missing')
    elif not judge.get('log', {}).get('hold_state_lines', 0):
        # The deployed image does not log hold_state: no cell of this series can be judged.
        reasons.append('server log has no hold_state line (image not valid for this record)')
        data['series_stopped'] = run+': no hold_state line in the server log'
    if reasons:
        (ROOT/run/'INVALID.txt').write_text('; '.join(reasons)+'\n', encoding='utf-8', newline='\n')
        data['invalid_pending'] = {'cell': cell, 'run': run, 'reasons': reasons}
        if run.endswith('-r2'):
            data['series_stopped'] = run+': the one allowed rerun is INVALID too'
        save_session(data)
        print('INVALID '+run+': '+'; '.join(reasons), flush=True)
        return
    stop = []
    if judge.get('damage_during_hold', 0):
        stop.append('hold defect candidate: damage_during_hold='+str(judge['damage_during_hold']))
    if judge.get('damaged_not_restored', 0) or judge.get('hp_fail', 0):
        stop.append('outcome (b) restore-defect candidate: damaged_not_restored='+str(judge.get('damaged_not_restored', 0))+' hp_fail='+str(judge.get('hp_fail', 0)))
    if stop:
        data['series_stopped'] = run+': '+'; '.join(stop)
        print('STOP SERIES '+data['series_stopped'], flush=True)
    elif not judge.get('pass', False):
        print('REVIEW '+run+': churnjudge pass=false without an hp or hold finding (entity/position/unevaluable); the series continues', flush=True)
    if cell not in data.setdefault('cells_done', []):
        data['cells_done'].append(cell)
    data['invalid_pending'] = None
    save_session(data)


def wait_for_hold():
    start = time.monotonic()
    while True:
        try:
            row = hold_status()
        except sp.CalledProcessError as exc:
            if exc.returncode != 255 or b'Connection timed out' not in (exc.stderr or b''):
                raise
            # The preceding session may revoke its temporary SSH rule when it
            # releases the host. Recreate only the pre-registered /32 if needed.
            authorize_ssh()
            row = hold_status()
        if row['state'] in ('absent', 'expired'):
            return
        if time.monotonic()-start >= 5400:
            raise RuntimeError('BLOCKED: hold was not released within the authorized 90 minutes')
        time.sleep(min(300, 5400-(time.monotonic()-start)))


def upload(host, source, name):
    command(['scp', '-i', KEY, '-o', 'BatchMode=yes', str(source),
        'ubuntu@'+host+':'+REMOTE+'/'+name])


def fetch():
    for host, part in [(SRV, 'server'), (GEN, 'generator')]:
        data = command(SSH+['ubuntu@'+host, 'tar -C '+REMOTE+' -czf - evidence']).stdout
        with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tar:
            for member in tar.getmembers():
                if not member.isfile():
                    continue
                parts = Path(member.name).parts[1:]
                if '..' in parts:
                    raise RuntimeError('unsafe remote evidence path')
                if parts and parts[0].startswith(PREFIX):
                    target = ROOT/parts[0]
                    if part == 'server':
                        target = target/'server'
                    target = target.joinpath(*parts[1:])
                else:
                    target = (ROOT/part).joinpath(*parts)
                target.parent.mkdir(parents=True, exist_ok=True)
                clean = redact(tar.extractfile(member).read().decode('utf-8', errors='replace')).encode()
                if len(clean)>500000 and target.suffix in ('.log', '.txt', '.ndjson'):
                    target.with_suffix(target.suffix+'.gz').write_bytes(gzip.compress(clean, mtime=0))
                else:
                    target.write_bytes(clean)


def prepare():
    global GEN
    initial = json.loads((ROOT/'initial-instances.json').read_text())
    hold = (ROOT/'hold-path.txt').read_text().strip()
    data = {'initial_instances':initial, 'hold_file':hold, 'hold_acquired':False,
            'generator_started':False, 'attempt':1, 'prepare_utc':utc(),
            'hold_renewals':0, 'cells_done':[], 'series_stopped':None, 'invalid_pending':None}
    save_session(data)
    # Binaries come from `build` at the pre-registration commit and must match the metadata.
    metadata = (ROOT/'build-metadata.txt').read_text()
    for name in ('loadtest', 'churnjudge'):
        binary = BINARIES[name]
        digest = hashlib.sha256(binary.read_bytes()).hexdigest()
        if 'binary='+name+' sha256='+digest not in metadata:
            raise RuntimeError('binary provenance hash mismatch')
    output = ssh(f'''set -e
test ! -e {shlex.quote(hold)}
test ! -e {REMOTE}
printf 'owner={OWNER}\ntask={OWNER}\nexpires=%s\n' "$(date -u -d '+{HOLD_MINUTES} minutes' +%FT%TZ)" | sudo -u gha-runner sh -c 'umask 0027; set -C; cat > "$1"' sh {shlex.quote(hold)}
cat {shlex.quote(hold)}
mkdir -p {REMOTE}/evidence
docker inspect rpg-gameserver --format '{{{{.Image}}}}' > {REMOTE}/original-image
docker image inspect "$(cat {REMOTE}/original-image)" --format '{{{{.Id}}}} {{{{json .Config.Labels}}}} {{{{json .RepoDigests}}}}' > {REMOTE}/evidence/session-image.txt
''')
    data['hold_acquired'] = True
    save_session(data)
    save('deploy-hold.txt', output)
    cd_check('cd-after-hold.json')
    prepare_generator()


def prepare_generator():
    global GEN
    data = session()
    initial = data['initial_instances']
    if initial[GENERATOR] == 'running':
        raise RuntimeError('BLOCKED: the generator is already running; the previous session must stop it before this one starts')
    if initial[GENERATOR] == 'stopped':
        response = command(['aws','ec2','start-instances','--instance-ids',GENERATOR,
            '--query','StartingInstances[].{id:InstanceId,previous:PreviousState.Name,current:CurrentState.Name}',
            '--output','json']).stdout.decode()
        data['generator_started'] = True
        save_session(data)
        save('generator-start.json', response)
    else:
        raise RuntimeError('BLOCKED: generator state is not stopped')
    for _ in range(60):
        response = json.loads(command(['aws','ec2','describe-instances','--instance-ids',GENERATOR,'--output','json']).stdout)
        current = response['Reservations'][0]['Instances'][0]
        if current['State']['Name']=='running' and current.get('PublicIpAddress'):
            instances[GENERATOR] = current
            GEN = current['PublicIpAddress']
            break
        time.sleep(5)
    else:
        raise RuntimeError('BLOCKED: generator did not start')
    time.sleep(15)
    print(redact(ssh_host(GEN, f'set -e; test ! -e {REMOTE}; mkdir -p {REMOTE}/evidence; chmod 700 {REMOTE}; uname -r')), flush=True)
    for host in (SRV, GEN):
        for name in ('server-arm.sh', 'gen-arm.sh'):
            upload(host, HERE/name, name)
    upload(GEN, REPO/'backend/loadtest/scripts/netem-ingress-guard.sh', 'netem-ingress-guard.sh')
    for name in ('loadtest', 'churnjudge'):
        upload(GEN, BINARIES[name], name)
    # Direct SSH pipe: Python and evidence never contain the secret values.
    source = sp.Popen(SSH+['ubuntu@'+SRV,
        f"grep -E '^(JWT_SECRET|JOIN_TOKEN_SECRET|TRANSPORT_KEY)=' {DEPLOY}/.env"], stdout=sp.PIPE, stderr=sp.PIPE)
    command(SSH+['ubuntu@'+GEN, f'umask 077; cat > {REMOTE}/secrets.env; chmod 600 {REMOTE}/secrets.env'], stdin=source.stdout)
    source.stdout.close()
    if source.wait() != 0:
        raise RuntimeError('secret pipe source failed')
    print(redact(ssh_host(GEN, f'''set -e
chmod 700 {REMOTE}/loadtest {REMOTE}/churnjudge
stat -c '%a' {REMOTE}/secrets.env > {REMOTE}/evidence/secrets-mode.txt
sha256sum {REMOTE}/loadtest {REMOTE}/churnjudge > {REMOTE}/evidence/binary-sha256.txt
uname -r > {REMOTE}/evidence/kernel.txt
timedatectl show -p NTPSynchronized > {REMOTE}/evidence/time-sync.txt
sudo bash {REMOTE}/netem-ingress-guard.sh status > {REMOTE}/evidence/netem-session-before.txt
test ! -e /sys/class/net/ifb0
''')), flush=True)
    print(redact(ssh_host(SRV, f'bash {REMOTE}/server-arm.sh snapshot')), flush=True)
    data['prepared'] = True
    save_session(data)
    fetch()
    print('Hold acquired; generator ready; immutable current server image retained', flush=True)


def tunnels():
    a = sp.Popen(SSH+['-N','-o','ExitOnForwardFailure=yes','-L',
        '127.0.0.1:19101:127.0.0.1:9101','ubuntu@'+SRV], stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(1)
    b = sp.Popen(SSH+['-N','-o','ExitOnForwardFailure=yes','-R',
        '127.0.0.1:9101:127.0.0.1:19101','ubuntu@'+GEN], stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(1)
    if a.poll() is not None or b.poll() is not None:
        a.terminate(); b.terminate()
        raise RuntimeError('tunnel failed')
    return a,b


def run_cell(cell, rerun=False):
    # dc1a..dc1d are the netem cells; dc0 is the control without any shaping.
    if cell not in CELLS:
        raise RuntimeError('invalid cell')
    netem = cell.startswith('dc1')
    existing = sorted(p.name for p in ROOT.glob(PREFIX+cell+'-*') if p.is_dir())
    if rerun:
        # Stop rule 2: one rerun, new labelled run id with suffix -r2, only after an INVALID first run.
        if len(existing) != 1 or existing[0].endswith('-r2') or not (ROOT/existing[0]/'INVALID.txt').exists():
            raise RuntimeError('rerun needs exactly one INVALID first run and no -r2 run')
    elif existing:
        raise RuntimeError('existing cell evidence; refusing a silent rerun')
    data = session()
    if not data.get('prepared'):
        raise RuntimeError('session is not prepared')
    left = guard(cell, rerun)
    print('stop-rule guard passed: hold left '+str(left)+' s', flush=True)
    data = session()
    cd_check('cd-before-'+cell+'.json')
    if ssh_host(GEN, f"pgrep -f '^{REMOTE}/loadtest ' || true").strip():
        raise RuntimeError('generator already running')
    a,b = tunnels()
    try:
        if 'run_window_start_utc' not in data:
            data['run_window_start_utc'] = utc()
            save_session(data)
        token = 'preflight-'+cell
        print(cell+' preflight', flush=True)
        print(redact(ssh_host(SRV, f'bash {REMOTE}/server-arm.sh start {token}', timeout=240)), flush=True)
        ssh_host(GEN, f'''set -e
mkdir -p {REMOTE}/evidence/{token}
curl -sf --max-time 5 http://127.0.0.1:9101/healthz >/dev/null
sudo bash {REMOTE}/netem-ingress-guard.sh status > {REMOTE}/evidence/{token}/netem-before.txt
''')
        if netem:
            print(redact(ssh_host(GEN, f'''set -e
sudo bash {REMOTE}/netem-ingress-guard.sh apply --iface enp39s0 --server-ip {PRIVATE} --udp-port 9000 --loss 5 --duration 720 --detach > {REMOTE}/evidence/{token}/netem-apply.txt
date -u +%FT%T.%3NZ > {REMOTE}/evidence/{token}/netem-armed-utc.txt
''')), flush=True)
        suffix = '-r2' if rerun else ''
        ssh_host(GEN, f'rm -f {REMOTE}/current-run-{cell}')
        ssh_host(GEN, f'nohup bash {REMOTE}/gen-arm.sh {cell} {PRIVATE} 600 {suffix} >/dev/null 2>&1 </dev/null &')
        time.sleep(1)
        run = ssh_host(GEN, f'cat {REMOTE}/current-run-{cell}').strip()
        if not re.fullmatch(re.escape(PREFIX+cell)+r'-\d{8}T\d{6}Z'+re.escape(suffix), run):
            raise RuntimeError('invalid remote run marker')
        (ROOT/run).mkdir()
        ssh_host(SRV, f'mv {REMOTE}/evidence/{token} {REMOTE}/evidence/{run}')
        start = time.monotonic()
        while True:
            status = ssh_host(GEN, f'test -f {REMOTE}/evidence/{run}/DONE && echo done || echo running').strip()
            print(run+' '+status+' elapsed='+str(round(time.monotonic()-start)), flush=True)
            if status == 'done':
                break
            if time.monotonic()-start>840:
                raise RuntimeError('generator timeout')
            time.sleep(25)
        ssh_host(GEN, f'''sudo tc -s qdisc show dev ifb0 > {REMOTE}/evidence/{run}/netem-counters-end.txt 2>&1 || true
sudo bash {REMOTE}/netem-ingress-guard.sh status > {REMOTE}/evidence/{run}/netem-end.txt
sudo bash {REMOTE}/netem-ingress-guard.sh clear > {REMOTE}/evidence/{run}/netem-clear.txt
sudo bash {REMOTE}/netem-ingress-guard.sh status > {REMOTE}/evidence/{run}/netem-after.txt
''')
        print(redact(ssh_host(SRV, f'bash {REMOTE}/server-arm.sh stop {run}', timeout=180)), flush=True)
        log = command(SSH+['ubuntu@'+SRV, f'cat {REMOTE}/evidence/{run}/gameserver.log']).stdout
        command(SSH+['ubuntu@'+GEN, f'cat > {REMOTE}/evidence/{run}/gameserver.log'], input=log)
        print(redact(ssh_host(GEN, f'''cd {REMOTE}/evidence/{run}
printf '%s\n' 'churnjudge -result result.json -log gameserver.log -out churnjudge.json' > command-churnjudge.txt
{REMOTE}/churnjudge -result result.json -log gameserver.log -out churnjudge.json > churnjudge.txt
echo $? > churnjudge-exit.txt
cat churnjudge.txt
''')), flush=True)
        fetch()
        cd_check('cd-after-'+run+'.json')
        print(run+' collected', flush=True)
        judge_stop_check(run, cell)
    finally:
        a.terminate(); b.terminate()
        if netem:
            print(redact(ssh_host(GEN, f'sudo bash {REMOTE}/netem-ingress-guard.sh clear')), flush=True)


def cleanup():
    data = session()
    output = ssh_host(GEN, f'''set -e
sudo bash {REMOTE}/netem-ingress-guard.sh clear
sudo tc qdisc show
test ! -e /sys/class/net/ifb0
if test -e {REMOTE}/secrets.env; then shred -u {REMOTE}/secrets.env; fi
test ! -e {REMOTE}/secrets.env && echo secrets-file-absent
''')
    save('cleanup-generator.txt', output)
    output = ssh_host(SRV, f'bash {REMOTE}/server-arm.sh verify', timeout=240)
    save('cleanup-server.txt', output)
    if data.get('hold_acquired'):
        output = ssh(f'''set -e
grep -qx 'owner={OWNER}' {shlex.quote(data['hold_file'])}
grep -qx 'task={OWNER}' {shlex.quote(data['hold_file'])}
sudo -u gha-runner rm -- {shlex.quote(data['hold_file'])}
test ! -e {shlex.quote(data['hold_file'])}
echo deploy-hold-absent
printf 'hold_cleared_utc=%s\n' "$(date -u +%FT%TZ)"
''')
        save('cleanup-hold.txt', output)
        data['hold_acquired'] = False
        data['hold_cleared_utc'] = next(line.split('=',1)[1] for line in output.splitlines()
            if line.startswith('hold_cleared_utc='))
        save_session(data)
    fetch()
    print('netem cleared; secrets shredded; image, cotenants, burn-in verified; hold released', flush=True)


def finish_cloud():
    data = session()
    # The generator is started for this session and stopped afterwards, never terminated.
    if instances[GENERATOR]['State']['Name'] == 'running':
        output = command(['aws','ec2','stop-instances','--instance-ids',GENERATOR,
            '--query','StoppingInstances[].{id:InstanceId,previous:PreviousState.Name,current:CurrentState.Name}',
            '--output','json']).stdout.decode()
        save('generator-stop.json', output)
        for _ in range(60):
            rows = json.loads(command(['aws','ec2','describe-instances','--instance-ids',GENERATOR,
                '--query','Reservations[].Instances[].State.Name','--output','json']).stdout)
            if rows == ['stopped']:
                break
            time.sleep(5)
        else:
            raise RuntimeError('generator did not stop')
    rows = json.loads(command(['aws','ec2','describe-instances','--instance-ids',SERVER,GENERATOR,
        '--output','json']).stdout)
    final = {i['InstanceId']:i['State']['Name'] for r in rows['Reservations'] for i in r['Instances']}
    expected = dict(data['initial_instances'])
    expected[GENERATOR] = 'stopped'
    if final != expected:
        raise RuntimeError('required final instance states not reached')
    data['final_instances'] = final
    data['run_window_end_utc'] = utc()
    data['cleanup_verified'] = False
    save_session(data)
    save('cleanup-state.json', json.dumps(data, indent=2)+'\n')
    print('server state preserved; generator verified stopped per run-lead instruction', flush=True)


def verify_cleanup():
    data=session()
    actual={key:value['State']['Name'] for key,value in instances.items()}
    if actual[SERVER]!='running' or actual[GENERATOR]!='stopped' or data.get('hold_acquired'):
        raise RuntimeError('BLOCKED: final host/hold state is wrong')
    if 'deploy-hold-absent' not in (ROOT/'cleanup-hold.txt').read_text():
        raise RuntimeError('BLOCKED: hold absence is unproven')
    generator=(ROOT/'cleanup-generator.txt').read_text()
    server=(ROOT/'cleanup-server.txt').read_text()
    if 'secrets-file-absent' not in generator or 'ifb0: absent' not in generator or 'qdisc netem' in generator:
        raise RuntimeError('BLOCKED: generator netem/secret cleanup is unproven')
    for required in ('cotenants-unchanged','burnin-timer-unchanged','server-netem-absent-ifb0-absent',
            'retained_original_image=', 'game server OK', 'registry    OK'):
        if required not in server:
            raise RuntimeError('BLOCKED: server cleanup evidence missing '+required)
    rule_checks=[]
    for name in ('temporary-ssh-rule.json','temporary-generator-ssh-rule.json'):
        receipt=json.loads((ROOT/name).read_text())
        rules=json.loads(command(['aws','ec2','describe-security-group-rules','--filters',
            'Name=group-id,Values='+receipt['group_id'],'--query','SecurityGroupRules[].SecurityGroupRuleId',
            '--output','json']).stdout)
        remaining=[rule for rule in rules if rule in receipt['rule_ids']]
        if remaining:
            raise RuntimeError('BLOCKED: a session SSH rule remains')
        rule_checks.append({'group_id':receipt['group_id'],'rule_ids':receipt['rule_ids'],
            'group_rules_observed':len(rules),'remaining':remaining})
    data['final_instances']=actual
    data['ssh_rule_checks']=rule_checks
    data['run_window_end_utc']=utc()
    data['cleanup_verified']=True
    save_session(data)
    save('cleanup-state.json',json.dumps(data,indent=2)+'\n')
    print('All final cleanup checks verified; hold_cleared_utc='+data['hold_cleared_utc'],flush=True)


def inspect():
    initial = {k: v['State']['Name'] for k, v in instances.items()}
    save('initial-instances.json', json.dumps(initial, indent=2)+'\n')
    if initial[SERVER] != 'running':
        raise RuntimeError('BLOCKED: server instance is not running')
    if initial[GENERATOR] != 'stopped':
        raise RuntimeError('BLOCKED: the generator is not stopped; the q2c-cohost-rerun session has not finished')
    rows = json.loads(command(['gh', 'run', 'list', '--repo', 'Cuvara/rpg-mmo-server',
        '--workflow', 'cd.yml', '--limit', '30', '--json',
        'databaseId,status,conclusion,headSha,createdAt']).stdout)
    save('cd-preflight.json', json.dumps(rows, indent=2)+'\n')
    if any(r['status'] != 'completed' for r in rows):
        raise RuntimeError('BLOCKED: cd.yml has a non-completed run')
    variables = json.loads(command(['gh', 'variable', 'list', '--repo',
        'Cuvara/rpg-mmo-server', '--json', 'name,value']).stdout)
    hold = next((v['value'] for v in variables if v['name']=='DEPLOY_HOLD_FILE'), '')
    if not hold:
        runner_home = ssh("getent passwd gha-runner | cut -d: -f6").strip()
        if not runner_home.startswith('/'):
            raise RuntimeError('BLOCKED: runner home could not be resolved')
        hold = runner_home+'/deploy-hold'
    save('hold-path.txt', hold+'\n')
    output = ssh(f'''set -e
if test -e {shlex.quote(hold)}; then cat {shlex.quote(hold)}; echo 'BLOCKED: an active-path deploy hold already exists' >&2; exit 75; fi
if test -e /home/gha-runner/deploy-hold; then cat /home/gha-runner/deploy-hold; echo 'BLOCKED: a legacy deploy hold already exists' >&2; exit 75; fi
systemctl is-active rpg-burn-in-collect.timer
systemctl show rpg-burn-in-collect.timer -p ActiveState -p SubState -p ActiveEnterTimestamp
docker inspect rpg-gameserver --format '{{{{.Image}}}} {{{{json .Config.Labels}}}}'
docker image inspect "$(docker inspect rpg-gameserver --format '{{{{.Image}}}}')" --format '{{{{.Id}}}} {{{{json .Config.Labels}}}} {{{{json .RepoDigests}}}}'
cd {DEPLOY}
./stack.sh health
''')
    save('preflight-server.txt', output)
    print(redact(output))


def authorize_ssh(instance_id=SERVER):
    with urllib.request.urlopen('https://checkip.amazonaws.com', timeout=15) as response:
        operator = str(ipaddress.IPv4Address(response.read().decode().strip()))
    groups = instances[instance_id]['SecurityGroups']
    if len(groups) != 1:
        raise RuntimeError('BLOCKED: server security group selection is ambiguous')
    group = groups[0]['GroupId']
    receipt_name = 'temporary-ssh-rule.json' if instance_id==SERVER else 'temporary-generator-ssh-rule.json'
    rules = json.loads(command(['aws', 'ec2', 'describe-security-group-rules',
        '--filters', 'Name=group-id,Values='+group, '--output', 'json']).stdout)['SecurityGroupRules']
    allowed = [r for r in rules if not r['IsEgress'] and
        r.get('IpProtocol') in ('tcp', '-1') and
        (r.get('IpProtocol')=='-1' or r.get('FromPort', 65536)<=22<=r.get('ToPort', -1)) and
        r.get('CidrIpv4') and ipaddress.IPv4Address(operator) in ipaddress.IPv4Network(r['CidrIpv4'])]
    if allowed:
        save('ssh-access-existing.json', json.dumps({'group_id':group,
            'existing_rule_ids':[r['SecurityGroupRuleId'] for r in allowed]}, indent=2)+'\n')
        save(receipt_name, json.dumps({'group_id':group, 'rule_ids':[],
            'note':'existing authorization; no rule created by this attempt'}, indent=2)+'\n')
        print('Existing SSH authorization covers this operator; no new rule added')
        return
    result = json.loads(command(['aws', 'ec2', 'authorize-security-group-ingress',
        '--group-id', group, '--ip-permissions', json.dumps([{'IpProtocol':'tcp',
        'FromPort':22, 'ToPort':22, 'IpRanges':[{'CidrIp':operator+'/32',
        'Description':'i4b-dc1-cells measurement 2026-12-22; revoke after session'}]}]),
        '--output', 'json']).stdout)
    identifiers = [r['SecurityGroupRuleId'] for r in result['SecurityGroupRules']]
    save(receipt_name, json.dumps({'group_id':group, 'rule_ids':identifiers}, indent=2)+'\n')
    print('Temporary SSH /32 rule created; only rule identifiers retained')


def revoke_ssh(instance_id=SERVER):
    receipt_name = 'temporary-ssh-rule.json' if instance_id==SERVER else 'temporary-generator-ssh-rule.json'
    cleanup_name = 'cleanup-ssh-rule.json' if instance_id==SERVER else 'cleanup-generator-ssh-rule.json'
    receipt = json.loads((ROOT/receipt_name).read_text())
    if receipt['rule_ids']:
        command(['aws', 'ec2', 'revoke-security-group-ingress', '--group-id', receipt['group_id'],
            '--security-group-rule-ids', *receipt['rule_ids']])
    rows = json.loads(command(['aws', 'ec2', 'describe-security-group-rules', '--filters',
        'Name=group-id,Values='+receipt['group_id'], '--output', 'json']).stdout)['SecurityGroupRules']
    remaining = [r['SecurityGroupRuleId'] for r in rows if r['SecurityGroupRuleId'] in receipt['rule_ids']]
    save(cleanup_name, json.dumps({'rule_ids':receipt['rule_ids'], 'remaining':remaining,
        'group_rules_observed':len(rows)}, indent=2)+'\n')
    if remaining:
        raise RuntimeError('BLOCKED: temporary SSH rule still present')
    print('Temporary SSH rule revoked; zero matching rules remain')


if __name__ == '__main__':
    try:
        ROOT.mkdir(parents=True, exist_ok=True)
        if sys.argv[1] == 'run':
            run_cell(sys.argv[2], rerun='--rerun' in sys.argv[3:])
        elif sys.argv[1] in ('wait-for-cd', 'refresh-preflight'):
            {'wait-for-cd': wait_for_cd, 'refresh-preflight': refresh_preflight}[sys.argv[1]](sys.argv[2])
        else:
            {'inspect': inspect, 'authorize-ssh': authorize_ssh, 'revoke-ssh': revoke_ssh,
             'prepare':prepare, 'fetch':fetch, 'cleanup':cleanup, 'finish-cloud':finish_cloud,
             'continue-prepare':prepare_generator,
             'authorize-generator-ssh':lambda:authorize_ssh(GENERATOR),
             'revoke-generator-ssh':lambda:revoke_ssh(GENERATOR),
             'hold-status':hold_status, 'wait-for-hold':wait_for_hold, 'renew-hold':renew_hold,
             'verify-cleanup':verify_cleanup,
             'upload-cleanup-script':lambda:upload(SRV,HERE/'server-arm.sh','server-arm.sh')}[sys.argv[1]]()
    except sp.CalledProcessError as exc:
        print(redact((exc.stdout or b'').decode(errors='replace')), flush=True)
        print(redact((exc.stderr or b'').decode(errors='replace')), file=sys.stderr, flush=True)
        raise SystemExit(exc.returncode)
    except Exception as exc:
        print(redact(str(exc)), file=sys.stderr, flush=True)
        raise SystemExit(1)
