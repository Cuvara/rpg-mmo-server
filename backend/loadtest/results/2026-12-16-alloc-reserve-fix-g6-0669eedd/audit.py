"""Syntax and retained measurement evidence audit; no suites or live action."""
import ast
from datetime import datetime
import json
from pathlib import Path
import re
import subprocess

OUT=Path(__file__).resolve().parent
shells=list(OUT.glob('*.sh'))
for p in shells:
    subprocess.run(['C:/Program Files/Git/bin/bash.exe','-n',str(p)],check=True)
python=list(OUT.glob('*.py'))
for p in python:
    ast.parse(p.read_text(encoding='utf-8'))
jsons=list(OUT.rglob('*.json'))
for p in jsons:
    json.loads(p.read_text(encoding='utf-8'))
rows=json.loads((OUT/'summary.json').read_text(encoding='utf-8'))
valid=[r for r in rows if r['valid']]
checks=[]
quantile_exact=0
boundary_findings=[]
def check(name,condition):
    checks.append(dict(check=name,pass_=bool(condition)))
for r in valid:
    d=OUT/r['run_id']
    before=json.loads((d/'status-before.json').read_text(encoding='utf-8'))
    after=json.loads((d/'status-after.json').read_text(encoding='utf-8'))
    check(r['run_id']+' clean/advancing',before['players_online']==0 and before['connections']==0 and after['current_tick']>before['current_tick'])
    check(r['run_id']+' no restart/config mutation',(d/'containers-before.txt').read_text(encoding='utf-8')==(d/'containers-after.txt').read_text(encoding='utf-8') and (d/'gateway-conf-before.txt').read_text(encoding='utf-8')==(d/'gateway-conf-after.txt').read_text(encoding='utf-8'))
    check(r['run_id']+' generator journal','No entries' in (d/'generator-journal.txt').read_text(encoding='utf-8'))
    for side in ['before','after']:
        hold=dict(x.split('=',1) for x in (d/f'deploy-hold-{side}.txt').read_text(encoding='utf-8').splitlines() if '=' in x)
        time=(d/('server-arm-start-utc.txt' if side=='before' else 'server-arm-stop-utc.txt')).read_text(encoding='utf-8').strip()
        check(r['run_id']+' hold '+side,hold.get('task')=='alloc-reserve-fix' and datetime.fromisoformat(hold['expires'])>datetime.fromisoformat(time))
    check(r['run_id']+' generator identity',(d/'generator-sha256.txt').read_text(encoding='utf-8').strip()=='b48abfeb2a89fecf6ade146e0370afcc799d19a2d0da6fc4661bc8067bb264b7')
    expected=r.get('gateways',[r])[0]
    prom={}
    for line in (d/'prometheus-quantiles.txt').read_text(encoding='utf-8').splitlines():
        m=re.match(r'(gateway_auth_duration_seconds|gateway_session_setup_duration_seconds) q=(0.5|0.95|0.99) (.+)',line)
        if m:
            prom[(m[1],m[2])]=float(m[3])*1000
    for metric,field in [('gateway_auth_duration_seconds','auth'),('gateway_session_setup_duration_seconds','session_setup')]:
        for q,k in [('0.5','p50_ms'),('0.95','p95_ms'),('0.99','p99_ms')]:
            exact=abs(prom[(metric,q)]-expected[field][k])<1e-7
            quantile_exact+=int(exact)
            boundary=False
            if not exact and metric=='gateway_session_setup_duration_seconds' and q=='0.99' and (d/'prometheus-setup-buckets-requery.json').exists():
                data=json.loads((d/'prometheus-setup-buckets-requery.json').read_text(encoding='utf-8'))
                buckets={float(x['metric']['le']):float(x['value'][1]) for x in data['data']['result']}
                raw=expected[field]['buckets'];count=expected[field]['count']
                normalized_match=all(abs(v/count-buckets[float(edge)]/buckets[float('inf')])<1e-12 for edge,v in raw.items())
                plateau=[float(edge)*1000 for edge,v in raw.items() if abs(v-count*float(q))<1e-9]
                boundary=normalized_match and len(plateau)>1 and abs(expected[field][k]-min(plateau))<1e-7 and abs(prom[(metric,q)]-max(plateau))<1e-7
                if boundary:
                    boundary_findings.append(dict(run_id=r['run_id'],metric=metric,quantile=q,raw_ms=expected[field][k],prometheus_ms=prom[(metric,q)],normalized_buckets_checked=len(raw),explanation='Uniform scrape extrapolation plus floating-point rounding at a flat 99% bucket boundary; all bucket proportions match.'))
            check(r['run_id']+' Prometheus '+metric+' '+q,exact or boundary)
    if r['shape']=='2gw-ramp':
        relay=json.loads((d/'relay-evidence.json').read_text(encoding='utf-8'))
        check(r['run_id']+' two gateways',relay==dict(accepted=100,per_gateway=[50,50],errors=[],active=0))
    check(r['run_id']+' admission',r['client']['players_joined']==r['players'] and not r['fix_failures'])
    check(r['run_id']+' primary series live',r['auth']['count']>0 and r['session_setup']['count']>0 and not r['missing_counters'])
    if r['players']==100:
        check(r['run_id']+' capacity accounting',r['allocation_samples']['max_registry_players']==100 and r['allocation_samples']['max_admitted']==100 and r['allocation_samples']['capacity_violations']==0 and r['allocation_samples']['count_set_mismatches']==0)

secrets=[]
for p in OUT.rglob('*'):
    if not p.is_file() or p.suffix in ['.py','.sh','.pyc']: continue
    text=p.read_text(encoding='utf-8')
    if re.search(r'(?<![A-Za-z0-9])(?:\d{1,3}\.){3}\d{1,3}(?![A-Za-z0-9])',text):
        secrets.append(str(p.relative_to(OUT))+': numeric address')
    if '-----BEGIN '+'PRIVATE KEY-----' in text or re.search(r'AKIA[A-Z0-9]{16}',text):
        secrets.append(str(p.relative_to(OUT))+': secret pattern')
for name in ['cleanup/restore.txt','cleanup/runner-restarted.txt','cleanup/holds-clear.txt','cleanup/security-rule.txt','cleanup/second-gateway.txt','cleanup/generator.txt','cleanup/generator-final-state.json','cleanup/tunnels-matrix.txt']:
    check(name,(OUT/name).exists())
if (OUT/'cleanup/runner-restarted.txt').exists():
    check('both exact runners restarted',(OUT/'cleanup/runner-restarted.txt').read_text(encoding='utf-8').count('is-active=active')==2)
if (OUT/'cleanup/generator-final-state.json').exists():
    check('generator stopped',json.loads((OUT/'cleanup/generator-final-state.json').read_text(encoding='utf-8'))['state']=='stopped')
report=dict(shell_syntax=dict(checked=len(shells),failures=0),python_syntax=dict(checked=len(python),failures=0),json_parse=dict(checked=len(jsons),failures=0),evidence_checks=dict(checked=len(checks),failures=sum(not c['pass_'] for c in checks),checks=checks),sensitive_pattern_findings=secrets,
    prometheus_cross_check=dict(exact_quantiles=quantile_exact,proven_float_boundary_cases=boundary_findings),
    test_suites=dict(status='NOT_RUN',command='go test ./...; dotnet test; go test -tags integration -v -race -timeout 900s',reason='Dispatch restricts this worker to syntax checks; task verify session owns suites.'))
(OUT/'validation.json').write_text(json.dumps(report,indent=2)+'\n',encoding='utf-8')
print(json.dumps({k:v for k,v in report.items() if k!='evidence_checks'},indent=2))
print('evidence checks='+str(len(checks))+' failures='+str(report['evidence_checks']['failures']))
if secrets or report['evidence_checks']['failures']: raise SystemExit(1)
