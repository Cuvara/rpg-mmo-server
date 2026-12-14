"""Operator driver; addresses resolved in memory from AWS, never stored in evidence.

Usage: python driver.py inspect|prepare|run CELL|fetch|cleanup
Requires SSH_KEY, built Linux binaries in the operator temporary directory and existing SSH authorization.
"""
import datetime as dt
import gzip
import io
import json
import os
from pathlib import Path
import re
import shlex
import subprocess as sp
import sys
import tarfile
import time

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[3]
REMOTE = '/home/ubuntu/downlink-g5'
DEPLOY = '/home/ubuntu/rpg-mmo-server/backend/deploy'
KEY = os.environ.get('SSH_KEY', '').strip()
if not KEY:
    sys.exit('SSH_KEY must name the authorized SSH private key file')
SSH = ['ssh', '-i', KEY, '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=accept-new',
       '-o', 'ServerAliveInterval=20', '-o', 'ConnectTimeout=15']

def command(args, **kw):
    return sp.run(args, check=True, stdout=sp.PIPE, stderr=sp.PIPE, **kw)

instances = json.loads(command(['aws', 'ec2', 'describe-instances', '--instance-ids',
    'i-0e0b34428ab071e3c', 'i-06c39713c4bc8202d', '--output', 'json']).stdout)
instances = {i['InstanceId']: i for r in instances['Reservations'] for i in r['Instances']}
SRV = instances['i-0e0b34428ab071e3c']['PublicIpAddress']
GEN = instances['i-06c39713c4bc8202d'].get('PublicIpAddress', '')
PRIVATE = instances['i-0e0b34428ab071e3c']['PrivateIpAddress']

def redact(value):
    value = value.replace(KEY, '<ssh-key>')
    for instance in instances.values():
        for field in ('PrivateIpAddress','PublicIpAddress'):
            addr=instance.get(field)
            if addr:
                value=value.replace(''.join(f'{int(p):02x}' for p in addr.split('.')), '<redacted-ip-hex>')
    return re.sub(r'\b(?:\d{1,3}\.){3}\d{1,3}\b',
        lambda m: m[0] if m[0] in ('127.0.0.1', '0.0.0.0') else '<redacted-ip>', value)

def ssh(host, script, timeout=240):
    return command(SSH + ['ubuntu@' + host, 'bash -s'],
                   input=script.encode(), timeout=timeout).stdout.decode()

def save(name, value):
    (ROOT / name).write_text(redact(value), encoding='utf-8', newline='\n')

def upload(host, source, name):
    command(['scp', '-i', KEY, '-o', 'BatchMode=yes', str(source),
             'ubuntu@' + host + ':' + REMOTE + '/' + name])

def fetch():
    # Tar is held in memory; redact all text before writing local evidence.
    for host, part in [(SRV, 'server'), (GEN, 'generator')]:
        data = command(SSH + ['ubuntu@'+host, 'tar -C '+REMOTE+' -czf - evidence']).stdout
        with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tar:
            for member in tar.getmembers():
                if not member.isfile():
                    continue
                rel = Path(*Path(member.name).parts[1:])
                target = ROOT / part / rel
                target.parent.mkdir(parents=True, exist_ok=True)
                raw = tar.extractfile(member).read().decode('utf-8', errors='replace')
                clean=redact(raw).encode('utf-8')
                if len(clean)>500000 and target.suffix in ('.log','.txt','.ndjson'):
                    target.with_suffix(target.suffix+'.gz').write_bytes(gzip.compress(clean,mtime=0))
                else:
                    target.write_bytes(clean)

def tunnels():
    a = sp.Popen(SSH + ['-N', '-o', 'ExitOnForwardFailure=yes', '-L',
                       '127.0.0.1:19101:127.0.0.1:9101', 'ubuntu@'+SRV],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(1)
    b = sp.Popen(SSH + ['-N', '-o', 'ExitOnForwardFailure=yes', '-R',
                       '127.0.0.1:9101:127.0.0.1:19101', 'ubuntu@'+GEN],
                 stdout=sp.DEVNULL, stderr=sp.PIPE)
    time.sleep(1)
    if a.poll() is not None or b.poll() is not None:
        a.terminate(); b.terminate()
        raise RuntimeError('tunnel failed')
    return a, b

def run_cell(cell):
    if ssh(GEN, "pgrep -f '^/home/ubuntu/downlink-g5/loadtest ' || true").strip():
        raise RuntimeError('another generator process is running; refusing overlap')
    duration = 600 if cell.startswith('dc') else 300
    fault = {'d1':'--loss 2', 'd2':'--loss 5', 'd3':'--delay 100 --jitter 20', 'dc1':'--loss 5'}.get(cell, '')
    run = 'downlink-g5-'+cell+'-'+dt.datetime.now(dt.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    a,b = tunnels()
    try:
        print(run+' preflight', flush=True)
        print(redact(ssh(SRV, f'bash {REMOTE}/server-arm.sh start {run}', timeout=240)), flush=True)
        print(redact(ssh(GEN, f'''set -e
mkdir -p {REMOTE}/evidence/{run}
curl -sf --max-time 5 http://127.0.0.1:9101/healthz >/dev/null
sudo bash {REMOTE}/netem-ingress-guard.sh status > {REMOTE}/evidence/{run}/netem-before.txt
''')), flush=True)
        if fault:
            print(redact(ssh(GEN, f'''set -e
sudo bash {REMOTE}/netem-ingress-guard.sh apply --iface enp39s0 --server-ip {PRIVATE} --udp-port 9000 {fault} --duration {720 if duration==600 else 420} --detach > {REMOTE}/evidence/{run}/netem-apply.txt
date -u +%FT%T.%3NZ > {REMOTE}/evidence/{run}/netem-armed-utc.txt
''')), flush=True)
        ssh(GEN, f'nohup bash {REMOTE}/gen-arm.sh {run} {PRIVATE} {duration} {cell} >/dev/null 2>&1 </dev/null &')
        start = time.monotonic()
        while True:
            state = ssh(GEN, f'test -f {REMOTE}/evidence/{run}/DONE && echo done || echo running').strip()
            print(run+' '+state+' elapsed='+str(round(time.monotonic()-start)), flush=True)
            if state == 'done':
                break
            if time.monotonic()-start > duration+240:
                raise RuntimeError('generator timeout')
            time.sleep(30)
        ssh(GEN, f'''sudo tc -s qdisc show dev ifb0 > {REMOTE}/evidence/{run}/netem-counters-end.txt 2>&1 || true
sudo bash {REMOTE}/netem-ingress-guard.sh status > {REMOTE}/evidence/{run}/netem-end.txt
sudo bash {REMOTE}/netem-ingress-guard.sh clear > {REMOTE}/evidence/{run}/netem-clear.txt
''')
        print(redact(ssh(SRV, f'bash {REMOTE}/server-arm.sh stop {run}', timeout=180)), flush=True)
        if cell.startswith('dc'):
            # Copy only the cell log to the generator for the exact built churnjudge.
            log = command(SSH+['ubuntu@'+SRV, f'cat {REMOTE}/evidence/{run}/gameserver.log']).stdout
            command(SSH+['ubuntu@'+GEN, f'cat > {REMOTE}/evidence/{run}/gameserver.log'], input=log)
            print(redact(ssh(GEN, f'''cd {REMOTE}/evidence/{run}
printf '%s\n' 'churnjudge -result result.json -log gameserver.log -out churnjudge.json' > command-churnjudge.txt
{REMOTE}/churnjudge -result result.json -log gameserver.log -out churnjudge.json > churnjudge.txt
echo $? > churnjudge-exit.txt
cat churnjudge.txt
''')), flush=True)
        fetch()
        print(run+' collected', flush=True)
    finally:
        a.terminate(); b.terminate()
        if fault:
            print(redact(ssh(GEN, f'sudo bash {REMOTE}/netem-ingress-guard.sh clear')), flush=True)

if __name__ == '__main__':
    action = sys.argv[1]
    try:
        if action == 'inspect':
            print(redact(ssh(SRV, '''set -e
docker inspect rpg-gameserver --format '{{json .Config.Labels}}'
docker inspect rpg-gameserver --format '{{.Image}}'
docker image inspect rpg-mmo/gameserver-dotnet:dev --format '{{.Id}} {{json .Config.Labels}} {{json .RepoDigests}}'
docker image inspect rpg-mmo/gameserver-dotnet:prev-7f3ded9 --format '{{.Id}}'
test ! -f /home/gha-runner/deploy-hold || cat /home/gha-runner/deploy-hold
cd /home/ubuntu/rpg-mmo-server/backend/deploy
./stack.sh health
''')))
        elif action == 'prepare':
            print(redact(ssh(SRV, f'''set -e
mkdir -p {REMOTE}/evidence
test ! -e /home/gha-runner/deploy-hold
printf 'owner=downlink-g5\ntask=downlink\nexpires=%s\n' "$(date -u -d '+3 hours' +%FT%TZ)" | sudo -u gha-runner tee /home/gha-runner/deploy-hold
docker inspect rpg-gameserver --format '{{{{.Image}}}}' > {REMOTE}/original-image
docker image inspect rpg-mmo/gameserver-dotnet:dev --format '{{{{.Id}}}} {{{{json .Config.Labels}}}} {{{{json .RepoDigests}}}}' > {REMOTE}/evidence/session-image.txt
docker inspect rpg-gameserver --format '{{{{.Image}}}} {{{{json .Config.Labels}}}}' > {REMOTE}/evidence/original-image.txt
''')))
            ssh(GEN, f'mkdir -p {REMOTE}/evidence; chmod 700 {REMOTE}')
            for host in (SRV, GEN):
                for script in ('server-arm.sh','gen-arm.sh'):
                    upload(host, ROOT/script, script)
            upload(GEN, REPO/'backend/loadtest/scripts/netem-ingress-guard.sh', 'netem-ingress-guard.sh')
            for name in ('loadtest','churnjudge'):
                upload(GEN, Path(os.environ['TEMP'])/('downlink-'+name), name)
            # Never read secrets into Python or print them: direct process-to-process pipe.
            source = sp.Popen(SSH+['ubuntu@'+SRV, f"grep -E '^(JWT_SECRET|JOIN_TOKEN_SECRET|TRANSPORT_KEY)=' {DEPLOY}/.env"], stdout=sp.PIPE, stderr=sp.PIPE)
            command(SSH+['ubuntu@'+GEN, f'umask 077; cat > {REMOTE}/secrets.env; chmod 600 {REMOTE}/secrets.env'], stdin=source.stdout)
            source.stdout.close()
            if source.wait() != 0:
                raise RuntimeError('secret pipe source failed')
            print(redact(ssh(GEN, f'''set -e
chmod 700 {REMOTE}/loadtest {REMOTE}/churnjudge
sudo systemctl stop apt-daily.timer apt-daily-upgrade.timer
systemctl is-active apt-daily.service apt-daily-upgrade.service || true
stat -c '%a' {REMOTE}/secrets.env > {REMOTE}/evidence/secrets-mode.txt
sha256sum {REMOTE}/loadtest {REMOTE}/churnjudge > {REMOTE}/evidence/binary-sha256.txt
uname -r > {REMOTE}/evidence/kernel.txt
timedatectl show -p NTPSynchronized > {REMOTE}/evidence/time-sync.txt
sudo bash {REMOTE}/netem-ingress-guard.sh status > {REMOTE}/evidence/netem-session-before.txt
''')))
            print(redact(ssh(SRV, f'bash {REMOTE}/server-arm.sh swap')))
            save('build-metadata.txt', command(['go','version','-m',str(Path(os.environ['TEMP'])/'downlink-loadtest')]).stdout.decode())
        elif action == 'run':
            run_cell(sys.argv[2])
        elif action == 'recover-overlap':
            print(ssh(SRV,f'''set -e
for run in downlink-g5-dc0-20261214T132107Z downlink-g5-dc0-20261214T132121Z; do
 out={REMOTE}/evidence/$run
 if test -f "$out/samplers.pid"; then
  while read -r p; do pkill -P "$p" 2>/dev/null || true; kill "$p" 2>/dev/null || true; done < "$out/samplers.pid"
  rm "$out/samplers.pid"
 fi
 docker logs --since "$(cat "$out/restart-utc.txt")" rpg-gameserver > "$out/gameserver.log" 2>&1
 printf 'INVALID: operator started overlapping DC0 drivers; aborted, excluded, rerun required.\n' > "$out/INVALID.txt"
done
'''))
            print(ssh(GEN,f'''set -e
! pgrep -f '^/home/ubuntu/downlink-g5/loadtest '
for run in downlink-g5-dc0-20261214T132107Z downlink-g5-dc0-20261214T132121Z; do
 out={REMOTE}/evidence/$run
 printf 'INVALID: operator started overlapping DC0 drivers; aborted, excluded, rerun required.\n' > "$out/INVALID.txt"
done
'''))
            fetch()
        elif action == 'recover-d0-marker':
            print(ssh(GEN, f'''set -e
out={REMOTE}/evidence/downlink-g5-d0-20261214T124525Z
test -s "$out/result.json"
grep -q 'Exit status: 0' "$out/loadtest.err"
! pgrep -f '^/home/ubuntu/downlink-g5/loadtest '
printf '0\n' > "$out/loadtest-exit.txt"
date -u -r "$out/result.json" +%FT%T.%3NZ > "$out/generator-end-utc.txt"
printf 'D0 wrapper changed while loadtest was running; measurement completed, exit status recovered from time -v, end marker from result mtime.\n' > "$out/wrapper-recovery.txt"
printf 'done\n' > "$out/DONE"
'''))
        elif action == 'attach-softirq':
            print(ssh(GEN, f'''nohup timeout 180 bash -c 'while true; do date -u +%FT%T.%3NZ; head -1 /proc/stat; sleep 1; done' > {REMOTE}/evidence/{sys.argv[2]}/proc-stat.log 2>&1 </dev/null &
'''))
        elif action == 'fetch':
            fetch()
        elif action == 'cleanup':
            output=ssh(GEN, f'''set -e
sudo bash {REMOTE}/netem-ingress-guard.sh clear
sudo tc qdisc show
test ! -e /sys/class/net/ifb0
shred -u {REMOTE}/secrets.env
test ! -e {REMOTE}/secrets.env && echo secrets-file-absent
sudo systemctl start apt-daily.timer apt-daily-upgrade.timer
systemctl is-active apt-daily.timer apt-daily-upgrade.timer
''')
            save('cleanup-generator.txt',output)
            print(redact(output))
            output = ssh(SRV, f'bash {REMOTE}/server-arm.sh restore', timeout=240)
            save('cleanup-server.txt', output)
            print(redact(output))
        elif action == 'finish-cloud':
            # Only the exact rule supplied by the dispatch is revoked.
            group=instances['i-0e0b34428ab071e3c']['SecurityGroups'][0]['GroupId']
            rule='sgr-0f1f4bf1fd3bf48b5'
            revoked=command(['aws','ec2','revoke-security-group-ingress','--group-id',group,
                '--security-group-rule-ids',rule,'--query','Return','--output','json']).stdout.decode()
            remaining=command(['aws','ec2','describe-security-group-rules','--filters',
                'Name=security-group-rule-id,Values='+rule,'--query','length(SecurityGroupRules)',
                '--output','json']).stdout.decode()
            stopped=command(['aws','ec2','stop-instances','--instance-ids','i-06c39713c4bc8202d',
                '--query','StoppingInstances[].{InstanceId:InstanceId,Current:CurrentState.Name,Previous:PreviousState.Name}',
                '--output','json']).stdout.decode()
            save('cleanup-aws.txt','rule_id='+rule+'\nrevoked='+revoked+'remaining_rules='+remaining+'stop_response='+stopped)
            print('SSH rule revoked; generator stop requested',flush=True)
            for _ in range(60):
                state=command(['aws','ec2','describe-instances','--instance-ids','i-06c39713c4bc8202d',
                    '--query','Reservations[].Instances[].State.Name','--output','json']).stdout.decode()
                print('generator_state='+state.strip(),flush=True)
                if json.loads(state)==['stopped']:
                    with (ROOT/'cleanup-aws.txt').open('a',encoding='utf-8') as f:
                        f.write('final_state='+state)
                    break
                time.sleep(5)
            else:
                raise RuntimeError('generator did not stop')
        else:
            raise ValueError('unknown action')
    except sp.CalledProcessError as exc:
        print(redact(exc.stdout.decode(errors='replace') if exc.stdout else ''), flush=True)
        print(redact(exc.stderr.decode(errors='replace') if exc.stderr else ''), file=sys.stderr, flush=True)
        raise SystemExit(exc.returncode)
