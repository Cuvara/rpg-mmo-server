"""Preflight/access subset adapted from the 2026-12-14 downlink driver.

This attempt stopped at SSH authentication. Measurement actions are deliberately
absent: no cell, hold, generator start, secret transfer or server restart occurred.
Addresses are resolved in memory and redacted before any evidence is written.
"""
import ipaddress
import json
import os
from pathlib import Path
import re
import shlex
import subprocess as sp
import sys
import urllib.request

ROOT = Path(__file__).resolve().parent
DEPLOY = '/home/ubuntu/rpg-mmo-server/backend/deploy'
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


def inspect():
    initial = {k: v['State']['Name'] for k, v in instances.items()}
    save('initial-instances.json', json.dumps(initial, indent=2)+'\n')
    if initial[SERVER] != 'running':
        raise RuntimeError('BLOCKED: server instance is not running')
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
test ! -e {shlex.quote(hold)}
test ! -e /home/gha-runner/deploy-hold
systemctl is-active rpg-burn-in-collect.timer
systemctl show rpg-burn-in-collect.timer -p ActiveState -p SubState -p ActiveEnterTimestamp
docker inspect rpg-gameserver --format '{{{{.Image}}}} {{{{json .Config.Labels}}}}'
docker image inspect "$(docker inspect rpg-gameserver --format '{{{{.Image}}}}')" --format '{{{{.Id}}}} {{{{json .Config.Labels}}}} {{{{json .RepoDigests}}}}'
cd {DEPLOY}
./stack.sh health
''')
    save('preflight-server.txt', output)
    print(redact(output))


def authorize_ssh():
    with urllib.request.urlopen('https://checkip.amazonaws.com', timeout=15) as response:
        operator = str(ipaddress.IPv4Address(response.read().decode().strip()))
    groups = instances[SERVER]['SecurityGroups']
    if len(groups) != 1:
        raise RuntimeError('BLOCKED: server security group selection is ambiguous')
    group = groups[0]['GroupId']
    rules = json.loads(command(['aws', 'ec2', 'describe-security-group-rules',
        '--filters', 'Name=group-id,Values='+group, '--output', 'json']).stdout)['SecurityGroupRules']
    allowed = [r for r in rules if not r['IsEgress'] and
        r.get('IpProtocol') in ('tcp', '-1') and
        (r.get('IpProtocol')=='-1' or r.get('FromPort', 65536)<=22<=r.get('ToPort', -1)) and
        r.get('CidrIpv4') and ipaddress.IPv4Address(operator) in ipaddress.IPv4Network(r['CidrIpv4'])]
    if allowed:
        raise RuntimeError('BLOCKED: SSH is already allowed but timed out; no rule added')
    result = json.loads(command(['aws', 'ec2', 'authorize-security-group-ingress',
        '--group-id', group, '--ip-permissions', json.dumps([{'IpProtocol':'tcp',
        'FromPort':22, 'ToPort':22, 'IpRanges':[{'CidrIp':operator+'/32',
        'Description':'g5-hp-miss measurement 2026-12-21; revoke after session'}]}]),
        '--output', 'json']).stdout)
    identifiers = [r['SecurityGroupRuleId'] for r in result['SecurityGroupRules']]
    save('temporary-ssh-rule.json', json.dumps({'group_id':group, 'rule_ids':identifiers}, indent=2)+'\n')
    print('Temporary SSH /32 rule created; only rule identifiers retained')


def revoke_ssh():
    receipt = json.loads((ROOT/'temporary-ssh-rule.json').read_text())
    command(['aws', 'ec2', 'revoke-security-group-ingress', '--group-id', receipt['group_id'],
        '--security-group-rule-ids', *receipt['rule_ids']])
    rows = json.loads(command(['aws', 'ec2', 'describe-security-group-rules', '--filters',
        'Name=group-id,Values='+receipt['group_id'], '--output', 'json']).stdout)['SecurityGroupRules']
    remaining = [r['SecurityGroupRuleId'] for r in rows if r['SecurityGroupRuleId'] in receipt['rule_ids']]
    save('cleanup-ssh-rule.json', json.dumps({'rule_ids':receipt['rule_ids'], 'remaining':remaining}, indent=2)+'\n')
    if remaining:
        raise RuntimeError('BLOCKED: temporary SSH rule still present')
    print('Temporary SSH rule revoked; zero matching rules remain')


if __name__ == '__main__':
    try:
        {'inspect': inspect, 'authorize-ssh': authorize_ssh, 'revoke-ssh': revoke_ssh}[sys.argv[1]]()
    except sp.CalledProcessError as exc:
        print(redact((exc.stdout or b'').decode(errors='replace')), flush=True)
        print(redact((exc.stderr or b'').decode(errors='replace')), file=sys.stderr, flush=True)
        raise SystemExit(exc.returncode)
    except Exception as exc:
        print(redact(str(exc)), file=sys.stderr, flush=True)
        raise SystemExit(1)
