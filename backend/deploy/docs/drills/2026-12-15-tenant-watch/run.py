#!/usr/bin/env python3
"""VM-only drill assertions; no existing checkout or tenant env is read."""
import datetime as dt
import json
import os
from pathlib import Path
import re
import shlex
import socket
import subprocess
import sys
import time
import urllib.parse
import urllib.request

ROOT = Path('/home/ubuntu/tw-drill')
REPO = ROOT/'rpg-mmo-server'
DEPLOY = REPO/'backend/deploy'
LOGS = ROOT/'evidence'
LOGS.mkdir(mode=0o700, exist_ok=True)
TENANT = 'twd1215'
PROJECT = 'rpg-t-'+TENANT
MONITOR = 'tw-mon-1215'
ENV = DEPLOY/'tenant/state/env'/f'{TENANT}.env'
TARGET = DEPLOY/'tenant/watch'/f'{TENANT}.targets'
IMAGE = 'rpg-mmo/gameserver-dotnet:tw-drill'
PORTS = dict(GRAFANA_PORT='33000', PROMETHEUS_PORT='33001', OTLP_GRPC_PORT='33002',
             OTLP_HTTP_PORT='33003', LOKI_PORT='33004', ALERTMANAGER_PORT='33005')

def now():
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec='milliseconds')

def event(name, **data):
    row = dict(event=name, time=now(), **data)
    with (LOGS/'events.jsonl').open('a') as f:
        f.write(json.dumps(row)+'\n')
    print(json.dumps(row), flush=True)
    return row

def values():
    return dict(line.split('=',1) for line in ENV.read_text().splitlines()
                if '=' in line and not line.lstrip().startswith('#')) if ENV.exists() else {}

def run(name, args, cwd=DEPLOY, env=None):
    start=now(); clock=time.monotonic()
    print('BEGIN', name, start, shlex.join(map(str,args)), flush=True)
    p=subprocess.run(args,cwd=cwd,env=env,text=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
    output=p.stdout; hits=[]
    for key,value in values().items():
        value=value.strip().strip('\"\'')
        if re.search('SECRET|PASSWORD|TOKEN|KEY|DB_URL',key) and len(value)>=8 and value in output:
            hits.append(key); output=output.replace(value,'<redacted:'+key+'>')
    row=dict(phase=name,command=list(map(str,args)),start=start,end=now(),seconds=round(time.monotonic()-clock,3),exit=p.returncode,secret_value_matches=hits)
    (LOGS/(name+'.log')).write_text(output)
    with (LOGS/'phases.jsonl').open('a') as f: f.write(json.dumps(row)+'\n')
    print('\n'.join(output.splitlines()[-20:]),flush=True)
    print('END',json.dumps(row),flush=True)
    assert p.returncode==0 and not hits, name
    return output

def clean_env():
    e=os.environ.copy()
    for key in ('JWT_SECRET','NAKAMA_SERVER_KEY','TRANSPORT_KEY','GAMESERVER_IMAGE','TENANT_PREFLIGHT','ALERTMANAGER_DISCORD_WEBHOOK_URL'):
        e.pop(key,None)
    e['RPG_FACTORY_WORKSPACE']=str(ROOT)
    return e

def tenant(name, *args):
    return run(name,['bash','tenant/tenant.sh',*args],env=clean_env())

def monitor(name,*args):
    e=clean_env(); e.update(PORTS)
    e.update(COMPOSE_NAME_PREFIX=MONITOR,BIND_INTERNAL='127.0.0.1',GRAFANA_BIND='127.0.0.1',
             TENANT_WATCH_DIR=str(DEPLOY/'tenant/watch'),ALERTMANAGER_DISCORD_WEBHOOK_URL='')
    return run(name,['docker','compose','--env-file','/dev/null','-p',MONITOR,'--profile','monitoring','--profile','tenant-watch',*args],env=e)

def snapshot(name):
    rows=[]
    ids=subprocess.check_output(['docker','ps','-aq'],text=True).split()
    for cid in ids:
        d=json.loads(subprocess.check_output(['docker','inspect',cid],text=True))[0]
        project=d['Config'].get('Labels',{}).get('com.docker.compose.project')
        if project in (MONITOR,PROJECT): continue
        rows.append(dict(id=d['Id'],name=d['Name'].lstrip('/'),project=project,image=d['Image'],
                         status=d['State']['Status'],started=d['State']['StartedAt'],restarts=d['RestartCount']))
    rows.sort(key=lambda row:row['id'])
    (LOGS/(name+'.json')).write_text(json.dumps(rows,indent=2)+'\n')
    event(name,containers=len(rows))
    return rows

def api(path, alertmanager=False):
    port=PORTS['ALERTMANAGER_PORT' if alertmanager else 'PROMETHEUS_PORT']
    with urllib.request.urlopen('http://127.0.0.1:'+port+path,timeout=8) as r: return json.load(r)

def metrics():
    return api('/api/v1/query?'+urllib.parse.urlencode({'query':'rpg_tenant_probe_up{tenant="'+TENANT+'"}'}))['data']['result']

def alerts(am=False):
    rows=api('/api/v2/alerts',True) if am else api('/api/v1/alerts')['data']['alerts']
    return [r for r in rows if r['labels'].get('tenant')==TENANT and r['labels'].get('alertname','').startswith('Tenant')]

def wait(name, fn, timeout=240):
    deadline=time.monotonic()+timeout
    while time.monotonic()<deadline:
        try:
            result=fn()
            if result:
                return event(name,result=result)
        except (OSError,ValueError,KeyError) as exc:
            event(name+'-retry',error=str(exc))
        time.sleep(2)
    raise RuntimeError('Timed out: '+name)

def service_id(service):
    ids=subprocess.check_output(['docker','ps','-aq','--filter','label=com.docker.compose.project='+PROJECT,
                                 '--filter','label=com.docker.compose.service='+service],text=True).split()
    assert len(ids)==1
    return ids[0]

phase=sys.argv[1]
if phase=='baseline':
    assert not ENV.exists() and not TARGET.exists()
    assert not subprocess.check_output(['docker','ps','-aq','--filter','label=com.docker.compose.project='+PROJECT],text=True).strip()
    assert not subprocess.check_output(['docker','ps','-aq','--filter','label=com.docker.compose.project='+MONITOR],text=True).strip()
    for port in PORTS.values():
        with socket.socket() as sock: sock.bind(('127.0.0.1',int(port)))
    snapshot('before')
    run('host',['bash','-c','date -u; df -h /; free -m; docker compose version'])
elif phase=='provision':
    tenant('provision','provision',TENANT,'--apply')
    assert not TARGET.exists()
    event('provision-unwatched',reason='Archived implementation registers on start, not provision')
elif phase=='image':
    data=values()
    run('image-build',['docker','build','-f','deploy/docker/Dockerfile.gameserver-dotnet','-t',IMAGE,'.'],cwd=REPO/'backend')
    lines=[line for line in ENV.read_text().splitlines() if not line.startswith('GAMESERVER_IMAGE=')]
    ENV.write_text('\n'.join([*lines,'GAMESERVER_IMAGE='+IMAGE])+'\n')
elif phase=='start':
    tenant('start-plugin','start',TENANT,'--build-plugin','--apply')
    data=values()
    expected=f'gameserver {data["GAMESERVER_METRICS_PORT"]} /status\ngateway {data["GATEWAY_METRICS_PORT"]} /metrics\n'
    assert TARGET.read_text()==expected
    event('registered',target=TARGET.read_text(),mode=oct(TARGET.stat().st_mode & 0o777))
elif phase=='monitor':
    monitor('monitor-up','up','-d','--no-deps','lgtm','alertmanager','node-exporter','tenant-watch')
elif phase=='healthy':
    def healthy():
        rows=metrics()
        return rows if len(rows)==2 and {r['metric']['service'] for r in rows}=={'gameserver','gateway'} and all(r['value'][1]=='1' for r in rows) else False
    wait('healthy',healthy)
    assert not alerts() and not alerts(True)
    event('healthy-no-tenant-alerts')
elif phase=='diagnose':
    for name,data in [('probe-label-conflict',metrics()),('targets',api('/api/v1/targets')),('rules',api('/api/v1/rules'))]:
        (LOGS/(name+'.json')).write_text(json.dumps(data,indent=2)+'\n')
    run('probe-textfile',['docker','exec',MONITOR+'-node-exporter','cat','/textfile/tenant_watch.prom'])
    event('label-conflict',metrics=metrics())
elif phase=='down':
    event('stop-request',container=service_id('gameserver-dotnet'))
    run('gameserver-stop',['docker','stop',service_id('gameserver-dotnet')])
    event('stopped')
    wait('pending',lambda:[r for r in alerts() if r['labels']['alertname']=='TenantGameServerDown' and r['state']=='pending'])
    wait('firing',lambda:[r for r in alerts() if r['labels']['alertname']=='TenantGameServerDown' and r['state']=='firing'])
    wait('alertmanager-firing',lambda:[r for r in alerts(True) if r['labels']['alertname']=='TenantGameServerDown'])
    assert not [r for r in alerts() if r['labels']['alertname']=='TenantGatewayDown']
elif phase=='up':
    event('start-request')
    run('gameserver-start',['docker','start',service_id('gameserver-dotnet')])
    event('started')
    wait('prometheus-resolved',lambda: not alerts())
    wait('alertmanager-resolved',lambda: not alerts(True),timeout=420)
    assert len(metrics())==2 and all(r['value'][1]=='1' for r in metrics())
elif phase=='stop':
    tenant('tenant-stop','stop',TENANT,'--apply')
    assert not TARGET.exists()
    wait('series-removed',lambda: not metrics())
    # Remain absent across > the one-minute alert hold, rather than sampling once.
    deadline=time.monotonic()+80; count=0
    while time.monotonic()<deadline:
        assert not alerts() and not alerts(True) and not metrics()
        count+=1; time.sleep(2)
    event('intentional-stop-no-alert',observations=count,seconds=80)
elif phase in ('cleanup','reset'):
    if phase=='reset':
        tenant('failed-run-stop','stop',TENANT,'--apply')
    monitor('monitor-down','down','--volumes','--remove-orphans')
    tenant('deprovision','deprovision',TENANT,'--apply')
    assert not TARGET.exists()
    volumes=subprocess.check_output(['docker','volume','ls','-q','--filter','label=com.docker.compose.project='+PROJECT],text=True).split()
    assert volumes and all(v.startswith(PROJECT+'_') for v in volumes)
    run('tenant-volumes-purge',['docker','volume','rm',*volumes])
    run('image-remove',['docker','image','rm',IMAGE])
    for project in (PROJECT,MONITOR):
        for kind,args in [('containers',['ps','-aq']),('volumes',['volume','ls','-q']),('networks',['network','ls','-q'])]:
            assert not run('clean-'+project+'-'+kind,['docker',*args,'--filter','label=com.docker.compose.project='+project]).strip()
    before=json.loads((LOGS/'before.json').read_text()); after=snapshot('after')
    assert before==after
    event('isolation-pass',unchanged=len(before))
else:
    raise SystemExit('Unknown phase')
