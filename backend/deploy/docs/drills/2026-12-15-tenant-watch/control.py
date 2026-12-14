"""Local transport for the explicitly authorized isolated tenant-watch drill."""
import datetime as dt
import hashlib
import json
from pathlib import Path
import subprocess
import shutil
import sys

HERE = Path(__file__).resolve().parent
SSH = ['ssh', '-i', 'C:/Users/duycu/.ssh/oracle_a1', '-o', 'BatchMode=yes', '-o', 'ConnectTimeout=10', 'ubuntu@16.178.84.194']
SCP = ['scp', '-i', 'C:/Users/duycu/.ssh/oracle_a1']

def run(args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)

phase = sys.argv[1]
if phase == 'preserve-failed':
    dest=HERE/'failed-first-run'
    dest.mkdir(exist_ok=True)
    names=('phases.jsonl','events.jsonl','before.json','after.json','probe-label-conflict.json','targets.json','rules.json','healthy-cancelled.json','final-cleanup.json','source.json')
    items=[f for f in HERE.iterdir() if f.is_file() and (f.suffix=='.log' or f.name in names)]
    for f in items: shutil.move(str(f),str(dest/f.name))
    print('preserved',len(items),'failed-run artifacts')
elif phase == 'hold':
    script = '''import os, subprocess, datetime as dt, pathlib, json
p=pathlib.Path('/var/lib/rpg-deploy-control/deploy-hold')
assert not p.exists(), 'Existing hold belongs to another operator'
assert subprocess.run(['sudo','-u','gha-runner','test','!','-e','/home/gha-runner/deploy-hold']).returncode == 0
stamp=dt.datetime.now(dt.timezone.utc)
content='owner=tenant-watch-drill\\ntask=task_4db872db6562\\nexpires='+ (stamp+dt.timedelta(hours=2)).strftime('%Y-%m-%dT%H:%M:%SZ')+'\\n'
subprocess.run(['sudo','-u','gha-runner','sh','-c','umask 0027; set -C; cat > "$1"','sh',str(p)],input=content,text=True,check=True)
assert p.read_text()==content
print(json.dumps({'time':stamp.isoformat(),'path':str(p),'content':content,'mode':oct(p.stat().st_mode & 0o777)}))
'''
    result = subprocess.check_output([*SSH, 'python3 -'], input=script, text=True)
    (HERE / 'hold-set.json').write_text(result)
    print(result)
elif phase == 'archive':
    sha = subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()
    archive = HERE / 'source.tar.gz'
    run(['git','archive','--format=tar.gz','-o',str(archive),sha])
    (HERE/'source.json').write_text(json.dumps({'sha':sha, 'archive_sha256':hashlib.sha256(archive.read_bytes()).hexdigest(), 'time':dt.datetime.now(dt.timezone.utc).isoformat()},indent=2)+'\n')
    run([*SSH, 'umask 077; test ! -e /home/ubuntu/tw-drill && mkdir -p /home/ubuntu/tw-drill/rpg-mmo-server'])
    for path in (archive, HERE/'run.py'):
        run([*SCP,str(path),'ubuntu@16.178.84.194:tw-drill/'+path.name])
    run([*SSH,'tar -xzf /home/ubuntu/tw-drill/source.tar.gz -C /home/ubuntu/tw-drill/rpg-mmo-server'])
    archive.unlink()
elif phase == 'collect':
    run([*SSH,'tar -czf /home/ubuntu/tw-evidence.tar.gz -C /home/ubuntu/tw-drill/evidence .'])
    archive=HERE/'evidence.tar.gz'
    run([*SCP,'ubuntu@16.178.84.194:tw-evidence.tar.gz',str(archive)])
    run(['tar','-xzf',str(archive),'-C',str(HERE)])
    archive.unlink()
elif phase == 'cancel-healthy':
    script = '''import pathlib, os, signal, json, datetime as dt
matched=[]
for p in pathlib.Path('/proc').iterdir():
    if not p.name.isdigit(): continue
    try: cmd=(p/'cmdline').read_bytes().split(b'\\0')
    except (FileNotFoundError,PermissionError): continue
    if cmd==[b'python3',b'/home/ubuntu/tw-drill/run.py',b'healthy',b'']:
        os.kill(int(p.name), signal.SIGTERM); matched.append(int(p.name))
row={'time':dt.datetime.now(dt.timezone.utc).isoformat(),'cancelled_pids':matched,'reason':'Known service label clash; healthy assertion cannot pass on first HEAD'}
pathlib.Path('/home/ubuntu/tw-drill/evidence/healthy-cancelled.json').write_text(json.dumps(row,indent=2)+'\\n')
print(json.dumps(row))
'''
    run([*SSH,'python3 -'],input=script,text=True)
elif phase in ('finalize','finalize-keep-hold'):
    run([*SCP,str(HERE/'finalize.py'),'ubuntu@16.178.84.194:tw-drill/finalize.py'])
    command='sudo -n python3 /home/ubuntu/tw-drill/finalize.py'
    if phase.endswith('keep-hold'): command+=' --keep-hold'
    output=subprocess.check_output([*SSH,command],text=True)
    (HERE/'final-cleanup.json').write_text(output)
    print(output)
elif phase == 'revoke-ssh':
    path=HERE/'ssh-rule-added.json'
    raw=path.read_bytes()
    added=json.loads(raw.decode('utf-16' if raw.startswith(b'\xff\xfe') else 'utf-8-sig'))
    path.write_text(json.dumps(added,indent=2)+'\n')
    rule=added['SecurityGroupRules'][0]['SecurityGroupRuleId']
    args=['aws','ec2','revoke-security-group-ingress','--region','ap-southeast-2','--group-id','sg-028ae3cac9bf9e296','--security-group-rule-ids',rule,'--output','json']
    start=dt.datetime.now(dt.timezone.utc).isoformat()
    response=json.loads(subprocess.check_output(args,text=True))
    after=json.loads(subprocess.check_output(['aws','ec2','describe-security-group-rules','--region','ap-southeast-2','--filters','Name=group-id,Values=sg-028ae3cac9bf9e296','--output','json'],text=True))
    assert rule not in [r['SecurityGroupRuleId'] for r in after['SecurityGroupRules']]
    record=dict(start=start,end=dt.datetime.now(dt.timezone.utc).isoformat(),rule_id=rule,response=response,absent_after=True)
    (HERE/'ssh-rule-revoked.json').write_text(json.dumps(record,indent=2)+'\n')
    print(json.dumps(record))
elif phase == 'audit':
    docs=records=0; phases=[]
    for path in HERE.rglob('*'):
        if path.suffix=='.json':
            json.loads(path.read_text(encoding='utf-8-sig')); docs+=1
        elif path.suffix=='.jsonl':
            rows=[json.loads(line) for line in path.read_text().splitlines() if line.strip()]
            records+=len(rows)
            if path.name=='phases.jsonl': phases.extend(rows)
    report=dict(json_documents=docs,jsonl_records=records,command_phases=len(phases),unexpected_exits=sum(r['exit']!=0 for r in phases),secret_matches=sum(len(r['secret_value_matches']) for r in phases))
    print(json.dumps(report))
    before=json.loads((HERE/'failed-first-run/before.json').read_text())
    assert before==json.loads((HERE/'before.json').read_text())==json.loads((HERE/'after.json').read_text())
    projects={row['project']:sum(other['project']==row['project'] for other in before) for row in before}
    print('unchanged across both runs:',json.dumps(projects))
    for path in HERE.rglob('phases.jsonl'):
        print(str(path.relative_to(HERE)),len(path.read_text().splitlines()))
    events={r['event']:r for r in map(json.loads,(HERE/'events.jsonl').read_text().splitlines())}
    for start,end in [('stop-request','pending'),('stop-request','firing'),('stopped','pending'),('stopped','firing'),('stop-request','alertmanager-firing'),('start-request','prometheus-resolved'),('start-request','alertmanager-resolved'),('started','prometheus-resolved'),('started','alertmanager-resolved')]:
        seconds=(dt.datetime.fromisoformat(events[end]['time'])-dt.datetime.fromisoformat(events[start]['time'])).total_seconds()
        print(start,'->',end,seconds)
else:
    run([*SSH,'python3 /home/ubuntu/tw-drill/run.py '+phase])
