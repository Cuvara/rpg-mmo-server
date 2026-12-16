"""Operator controller; addresses/secrets remain in process memory, never evidence."""
import datetime as dt
import hashlib
import functools
import io
import json
import os
from pathlib import Path
import re
import subprocess as sp
import sys
import tarfile
import time

ROOT = Path(__file__).resolve().parents[3]
OUT = Path(__file__).resolve().parent
REGION = "ap-southeast-2"
SERVER = "i-0e0b34428ab071e3c"
GENERATOR = "i-06c39713c4bc8202d"
SHA = "0669eedd5ebd38647fb2c4dc9b61835e9c95f4e6"
REMOTE = "/home/ubuntu/alloc-reserve-fix-g6"
KEY = str(Path.home() / ".ssh/oracle_a1")
SSH = ["ssh", "-i", KEY, "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=20", "-o", "ServerAliveInterval=30"]
BASE = OUT.parent / "2026-12-16-alloc-g6-69675c0"
os.environ["RPG_FACTORY_WORKSPACE"] = "C:/Workspaces/UnityIndie"

def mask(value):
    return re.sub(r"(?:\d{1,3}\.){3}\d{1,3}", "<addr>", value)

def log(value):
    print(mask(str(value)), flush=True)

def aws(*args):
    p = sp.run(["aws", "--region", REGION, *args, "--output", "json"], capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(mask(p.stderr))
    return json.loads(p.stdout)

def instance(which):
    return aws("ec2", "describe-instances", "--instance-ids", which)["Reservations"][0]["Instances"][0]

@functools.cache
def host(which):
    return "ubuntu@" + instance(which)["PublicIpAddress"]

def ssh(which, command, data=None, check=True):
    p = sp.run(SSH + [host(which), command], input=data, capture_output=True)
    if check and p.returncode:
        raise RuntimeError(f"remote exit {p.returncode}: " + mask(p.stderr.decode(errors="replace")[-3000:]))
    return p

def shell(which, script):
    return ssh(which, "bash -se", script.encode())

def write(name, data):
    p = OUT / name
    p.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(data, bytes):
        data = data.decode(errors="replace")
    p.write_text(mask(data), encoding="utf-8")

def put(which, path, data, mode="700"):
    if isinstance(data, str):
        data = data.encode()
    ssh(which, f"umask 077; mkdir -p {REMOTE}; cat > {path}; chmod {mode} {path}", data)

def upload_arms():
    for name in ["server-arm.sh", "gen-arm.sh"]:
        s = (BASE / name).read_text(encoding='utf-8').replace("/home/ubuntu/alloc-g6", REMOTE).replace("TASK=alloc-g6", "TASK=alloc-reserve-fix")
        s = s.replace("Alloc G6 after E4", "Alloc reservation fix G6").replace("alloc-g6 $RUN_ID", "alloc-reserve-fix $RUN_ID")
        if name == "server-arm.sh":
            s = s.replace("# capacity 100 although only 50 players have joined.", "# capacity 100; admitted membership reconciles committed and pending users.")
            s = s.replace('slots_ttl_ms=redis.call("PTTL"', 'admitted=redis.call("SCARD","servers:admitted:cuvara:gs-dotnet-map_01"), slots_ttl_ms=redis.call("PTTL"')
            s = s.replace("curl -sf \"$GW/metrics\" > \"$OUT/gateway-metrics-before.txt\"", "curl -sf \"$GW/metrics\" > \"$OUT/gateway-metrics-before.txt\"\n  if docker inspect rpg-gateway-ag6f >/dev/null 2>&1; then curl -sf http://localhost:19102/metrics > \"$OUT/gateway2-metrics-before.txt\"; fi")
            s = s.replace("curl -sf \"$GW/metrics\" > \"$OUT/gateway-metrics-after.txt\" || true", "curl -sf \"$GW/metrics\" > \"$OUT/gateway-metrics-after.txt\" || true\n  if docker inspect rpg-gateway-ag6f >/dev/null 2>&1; then curl -sf http://localhost:19102/metrics > \"$OUT/gateway2-metrics-after.txt\"; fi")
        (OUT / name).write_text(s, encoding="utf-8", newline="\n")
        put(SERVER if name == "server-arm.sh" else GENERATOR, f"{REMOTE}/{name}", s)

def preflight():
    p = shell(SERVER, '''
for p in /home/gha-runner/deploy-hold /var/lib/rpg-deploy-control/deploy-hold; do
  echo "$p"
  if sudo test -e "$p"; then sudo cat "$p"; exit 75; else echo absent; fi
done
sudo -u gha-runner sh -c 'umask 0027; printf "owner=alloc-reserve-fix-worker\\ntask=alloc-reserve-fix\\nexpires=%s\\nnote=issue-612-fixed-images\\n" "$2" > "$1"' sh /var/lib/rpg-deploy-control/deploy-hold "$(date -u -d '+45 min' +%FT%TZ)"
mkdir -p /home/ubuntu/alloc-reserve-fix-g6/preflight
python3 - <<'PY'
import json,subprocess as s
from pathlib import Path
out=Path('/home/ubuntu/alloc-reserve-fix-g6/preflight')
rows=json.loads(s.check_output(['docker','inspect','rpg-gateway','rpg-gameserver','rpg-gameserver-map02']))
facts=[]
for x in rows:
 e=dict(v.split('=',1) for v in x['Config']['Env'])
 facts.append(dict(name=x['Name'],id=x['Id'],image=x['Image'],tag=x['Config']['Image'],revision=x['Config']['Labels'].get('org.opencontainers.image.revision'),hash=x['Config']['Labels'].get('com.docker.compose.config-hash'),compose_files=x['Config']['Labels'].get('com.docker.compose.project.config_files'),state=x['State'],restarts=x['RestartCount'],env={k:v for k,v in e.items() if k in ['GATEWAY_CONN_RATE_PER_MIN','GATEWAY_CONN_BURST','ALLOCATOR','BACKEND','GAMES','TENANT_SCOPE','GAMESERVER_CAPACITY','GAMESERVER_GAME_ID']}))
text=json.dumps(facts,indent=2)
(out/'restore-targets.json').write_text(text+'\\n')
print(text)
PY
curl -sf http://localhost:9101/status
docker ps --format '{{.Names}} {{.Status}}'
date -u +%FT%TZ
''')
    write("preflight/server-preflight.txt", p.stdout)
    write("preflight/restore-targets.json", ssh(SERVER, f"cat {REMOTE}/preflight/restore-targets.json").stdout)
    log(p.stdout.decode())
    for command, name in [(["gh", "variable", "get", "DEPLOY_HOLD_FILE", "--repo", "Cuvara/rpg-mmo-server"], "hold-variable.txt"), (["gh", "run", "list", "--repo", "Cuvara/rpg-mmo-server", "--limit", "12", "--json", "workflowName,status,conclusion,createdAt,updatedAt,headBranch"], "workflow-runs.json")]:
        p = sp.run(command, capture_output=True, text=True)
        if p.returncode:
            raise RuntimeError(mask(p.stderr))
        write("preflight/"+name, p.stdout)
    plan = ROOT / "docs/measurements/2026-12-16-alloc-reserve-fix-g6.md"
    # ROOT is backend/, so the plan path stays within the assigned measurement scope.
    write("preflight/plan.json", json.dumps(dict(commit="ca28942a0741997340ee38d25c32c587e01071f6",sha256=hashlib.sha256(plan.read_bytes()).hexdigest(),mtime_utc=dt.datetime.fromtimestamp(plan.stat().st_mtime,dt.timezone.utc).isoformat(),candidate=SHA),indent=2)+"\n")

def build():
    remote = ssh(SERVER, f"mkdir -p {REMOTE}/source")
    archive = sp.Popen(["git", "archive", SHA], cwd=ROOT.parent, stdout=sp.PIPE)
    copy = sp.run(SSH + [host(SERVER), f"tar -xf - -C {REMOTE}/source"], stdin=archive.stdout, capture_output=True)
    archive.stdout.close()
    if archive.wait() or copy.returncode:
        raise RuntimeError("git archive export failed")
    script = f'''set -euo pipefail
cd {REMOTE}/source/backend
docker build -f deploy/docker/Dockerfile.gateway --build-arg GIT_REVISION={SHA} -t rpg-mmo/gateway:alloc-reserve-fix . > {REMOTE}/build-gateway.log 2>&1
docker build -f deploy/docker/Dockerfile.gameserver-dotnet --build-arg GIT_REVISION={SHA} -t rpg-mmo/gameserver-dotnet:alloc-reserve-fix . > {REMOTE}/build-gameserver.log 2>&1
docker image inspect rpg-mmo/gateway:alloc-reserve-fix rpg-mmo/gameserver-dotnet:alloc-reserve-fix --format '{{{{.Id}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}}' > {REMOTE}/built-images.txt
touch {REMOTE}/BUILD_DONE
'''
    put(SERVER, f"{REMOTE}/build.sh", script)
    ssh(SERVER, f"nohup bash {REMOTE}/build.sh > {REMOTE}/build-driver.log 2>&1 < /dev/null & echo $!")
    log("VM image builds started; no live image has changed.")

def probe():
    p=shell(SERVER, f'''date -u +%FT%TZ
sudo cat /var/lib/rpg-deploy-control/deploy-hold
for p in build-gateway.log build-gameserver.log build-driver.log built-images.txt; do echo "$p"; test ! -f {REMOTE}/$p || tail -4 {REMOTE}/$p; done
test ! -f {REMOTE}/BUILD_DONE || echo BUILD_DONE
df -h / | tail -1
''')
    log(p.stdout.decode())

def live():
    p=shell(SERVER,'''curl -sf http://localhost:9101/status | jq -c '{players_online,connections,current_tick,achieved_tick_hz}'
docker exec rpg-redis redis-cli --raw EVAL 'return {redis.call("HGET","servers:id:gs-dotnet-map_01","player_count"),redis.call("SCARD","servers:admitted:cuvara:gs-dotnet-map_01"),redis.call("ZCARD","alloc:slots:cuvara:gs-dotnet-map_01")}' 0
''')
    log(p.stdout.decode())

def diagnose():
    p=shell(SERVER,'''docker inspect rpg-gameserver | python3 -c 'import sys,json,ipaddress; r=json.load(sys.stdin)[0]; e=dict(v.split("=",1) for v in r["Config"]["Env"]); print("public_addr_is_loopback="+str(e.get("GAMESERVER_PUBLIC_ADDR","").startswith("127."))); print("public_addr_is_set="+str(bool(e.get("GAMESERVER_PUBLIC_ADDR"))))'
docker logs --tail 20 rpg-gameserver 2>&1 | sed -E 's/([0-9]{1,3}\\.){3}[0-9]{1,3}/<addr>/g'
''')
    log(p.stdout.decode())

def runner_probe():
    p=shell(SERVER,'''date -u +%FT%TZ
ps -u ghrunner,gha-runner -o user,pid,etime,pcpu,comm || true
systemctl list-units --all --type=service 'actions.runner.*' --no-pager --no-legend
sudo -u gha-runner grep -qx task=alloc-reserve-fix /var/lib/rpg-deploy-control/deploy-hold
sudo -u gha-runner sh -c 'umask 0027; printf "owner=alloc-reserve-fix-worker\\ntask=alloc-reserve-fix\\nexpires=%s\\nnote=waiting-for-authorized-quiet-window\\n" "$2" > "$1"' sh /var/lib/rpg-deploy-control/deploy-hold "$(date -u -d '+45 min' +%FT%TZ)"
''')
    now=dt.datetime.now(dt.timezone.utc).strftime('%Y%m%dT%H%M%SZ')
    write('quiet-window/'+now+'.txt',p.stdout)
    log(p.stdout.decode())

def runner_pause():
    p=shell(SERVER,'''if ps -u ghrunner,gha-runner -o comm= | grep -qx Runner.Worker; then echo worker-alive-no-service-change; exit 75; fi
date -u +%FT%TZ
for u in actions.runner.Cuvara.cuvara-vm-1.service actions.runner.Cuvara.oracle-a1-test-cloud.service; do
 echo "$u before=$(systemctl is-active "$u" || true)"
 sudo systemctl stop "$u"
 echo "$u after=$(systemctl is-active "$u" || true)"
done
''')
    write('preflight/runner-pause.txt',p.stdout)
    log(p.stdout.decode())

def collect():
    for name in ['build-gateway.log','build-gameserver.log','built-images.txt','build-driver.log']:
        p=ssh(SERVER,f'cat {REMOTE}/{name}')
        write('preflight/'+name,p.stdout)
    p=sp.run(['git','diff','69675c0059f1311ae04e50f285fca6ae68be643a',SHA,'--','backend/loadtest/cmd','backend/loadtest/load','backend/loadtest/go.mod','backend/loadtest/go.sum'],cwd=ROOT.parent,capture_output=True,text=True)
    write('preflight/generator-source-diff.txt',p.stdout or 'No generator source diff from #612 baseline.\n')
    log('Build logs and unchanged-generator source comparison collected.')

def final_state():
    state=instance(GENERATOR)['State']['Name']
    write('cleanup/generator-final-state.json',json.dumps(dict(instance=GENERATOR,state=state,time=dt.datetime.now(dt.timezone.utc).isoformat()),indent=2)+'\n')
    log('Generator final state='+state)

def prom_boundary():
    p=shell(SERVER,'''curl -sf http://localhost:9090/api/v1/query --data-urlencode 'query=sum by(le)(increase(gateway_session_setup_duration_seconds_bucket{result="ok",job="gateway-container"}[224s]))' --data-urlencode time=1797422015
''')
    write('ag6f-ramp-p100-r3-20261216T114954Z/prometheus-setup-buckets-requery.json',p.stdout)
    log('Historical setup bucket proportions re-queried; no live configuration changed.')

def start_generator():
    before=instance(GENERATOR)["State"]["Name"]
    write("preflight/generator-before.txt", f"state={before}\n")
    if before != "stopped":
        raise RuntimeError("Generator not stopped; ownership needs checking")
    aws("ec2","start-instances","--instance-ids",GENERATOR)
    log("Dedicated generator start requested; never terminate it.")

def generator_setup():
    p=shell(GENERATOR,f'''mkdir -p {REMOTE}
sudo systemctl stop apt-daily.timer apt-daily-upgrade.timer
if test -f /home/ubuntu/alloc-g6/loadtest; then cp /home/ubuntu/alloc-g6/loadtest {REMOTE}/loadtest; fi
sha256sum {REMOTE}/loadtest | cut -d' ' -f1
go version -m {REMOTE}/loadtest 2>/dev/null || true
''')
    write("preflight/generator-build.txt",p.stdout)
    log(p.stdout.decode())
    # Required env values are streamed directly between SSH processes, never printed or put in argv.
    get=sp.Popen(SSH+[host(SERVER),"docker inspect rpg-gateway rpg-gameserver | python3 -c 'import sys,json; r=json.load(sys.stdin); e=dict(v.split(\"=\",1) for x in r for v in x[\"Config\"][\"Env\"]); print(\"\\n\".join(k+\"=\"+e[k] for k in [\"JWT_SECRET\",\"JOIN_TOKEN_SECRET\",\"TRANSPORT_KEY\"] if k in e))'"],stdout=sp.PIPE,stderr=sp.PIPE)
    sink=sp.run(SSH+[host(GENERATOR),f"umask 077; cat > {REMOTE}/secrets.env; chmod 600 {REMOTE}/secrets.env; test $(grep -cE '^(JWT_SECRET|JOIN_TOKEN_SECRET|TRANSPORT_KEY)=' {REMOTE}/secrets.env) -eq 3"],stdin=get.stdout,capture_output=True)
    get.stdout.close()
    if get.wait() or sink.returncode:
        raise RuntimeError("Secret stream setup failed; contents suppressed")
    # The public certificate may be retained; it contains no private key.
    cert=ssh(SERVER,"docker inspect rpg-gateway | python3 -c 'import sys,json; r=json.load(sys.stdin)[0]; e=dict(v.split(\"=\",1) for v in r[\"Config\"][\"Env\"]); t=e[\"GATEWAY_TLS_CERT\"]; m=next(x for x in r[\"Mounts\"] if t==x[\"Destination\"] or t.startswith(x[\"Destination\"]+\"/\")); print(m[\"Source\"]+t[len(m[\"Destination\"]):])'")
    path=cert.stdout.decode().strip()
    public=ssh(SERVER,"sudo cat "+path).stdout
    put(GENERATOR,f"{REMOTE}/tls.crt",public,"644")
    upload_arms()
    log("Generator ready; three secret names streamed via SSH stdin and public TLS certificate copied.")

def swap():
    p=shell(SERVER,f'''test -f {REMOTE}/BUILD_DONE
grep -qx task=alloc-reserve-fix /var/lib/rpg-deploy-control/deploy-hold
cd /home/ubuntu/rpg-mmo-server/backend/deploy
docker tag rpg-mmo/gateway:alloc-reserve-fix rpg-mmo/gateway:dev
docker tag rpg-mmo/gameserver-dotnet:alloc-reserve-fix rpg-mmo/gameserver-dotnet:dev
LOCAL_ADVERTISE_HOST={instance(SERVER)['PublicIpAddress']} GATEWAY_CONN_RATE_PER_MIN=0 docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml -f docker-compose.tls.yml -f docker-compose.override.tls.yml --env-file .env --profile realtime up -d --no-deps --no-build gateway gameserver-dotnet gameserver-dotnet-map02
for i in $(seq 1 60); do if curl -sf http://localhost:9101/healthz >/dev/null && curl -sf http://localhost:9102/healthz >/dev/null && curl -sf http://localhost:9103/healthz >/dev/null; then break; fi; sleep 2; done
docker inspect rpg-gateway rpg-gameserver rpg-gameserver-map02 --format '{{{{.Name}}}} image={{{{.Image}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}} hash={{{{index .Config.Labels "com.docker.compose.config-hash"}}}}'
curl -sf http://localhost:9101/status
''')
    write("preflight/swap-fixed-images.txt",p.stdout+p.stderr)
    write("preflight/built-images.txt",ssh(SERVER,f"cat {REMOTE}/built-images.txt").stdout)
    log(p.stdout.decode())

def cleanup():
    p=ssh(SERVER,"bash -se",f'''
grep -qx task=alloc-reserve-fix /var/lib/rpg-deploy-control/deploy-hold
python3 - <<'PY'
import json,subprocess as s
from pathlib import Path
rows=json.loads(Path('{REMOTE}/preflight/restore-targets.json').read_text(encoding='utf-8'))
for row in rows:
 s.run(['docker','tag',row['image'],row['tag']],check=True)
PY
cd /home/ubuntu/rpg-mmo-server/backend/deploy
env -u GATEWAY_CONN_RATE_PER_MIN LOCAL_ADVERTISE_HOST={instance(SERVER)['PublicIpAddress']} docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml -f docker-compose.tls.yml -f docker-compose.override.tls.yml --env-file .env --profile realtime up -d --no-deps --no-build gateway gameserver-dotnet gameserver-dotnet-map02
for i in $(seq 1 60); do if curl -sf http://localhost:9101/healthz >/dev/null && curl -sf http://localhost:9102/healthz >/dev/null && curl -sf http://localhost:9103/healthz >/dev/null; then break; fi; sleep 2; done
python3 - <<'PY'
import json,subprocess as s
from pathlib import Path
before=json.loads(Path('{REMOTE}/preflight/restore-targets.json').read_text(encoding='utf-8'))
for b in before:
 a=json.loads(s.check_output(['docker','inspect',b['name'].lstrip('/')]))[0]
 assert a['Image']==b['image'], 'image not restored'
 assert a['Config']['Labels']['com.docker.compose.config-hash']==b['hash'], 'compose hash not restored'
 if b['name']=='/rpg-gateway':
  e=dict(x.split('=',1) for x in a['Config']['Env']); assert e['GATEWAY_CONN_RATE_PER_MIN']=='10'
 print(b['name']+' image='+a['Image']+' hash='+b['hash']+' restored=true')
PY
./stack.sh health
'''.encode(),check=False)
    write("cleanup/restore.txt",p.stdout+p.stderr)
    log(p.stdout.decode())
    # Always restart the exact paused units, including when restoration verification fails.
    restarted=shell(SERVER,'''date -u +%FT%TZ
for u in actions.runner.Cuvara.cuvara-vm-1.service actions.runner.Cuvara.oracle-a1-test-cloud.service; do sudo systemctl start "$u"; echo "$u is-active=$(systemctl is-active "$u")"; done
''')
    write('cleanup/runner-restarted.txt',restarted.stdout+restarted.stderr)
    log(restarted.stdout.decode())
    if p.returncode:
        raise RuntimeError('Restore verification failed; runner services restarted, hold retained for recovery')
    clear=shell(SERVER,'''sudo -u gha-runner grep -qx task=alloc-reserve-fix /var/lib/rpg-deploy-control/deploy-hold
sudo -u gha-runner rm -f /var/lib/rpg-deploy-control/deploy-hold
test ! -e /var/lib/rpg-deploy-control/deploy-hold && test ! -e /home/gha-runner/deploy-hold && echo holds-clear
''')
    write('cleanup/holds-clear.txt',clear.stdout)
    p=shell(GENERATOR,f'''test ! -f {REMOTE}/secrets.env || shred -u {REMOTE}/secrets.env
test ! -e {REMOTE}/secrets.env && echo secrets-shredded
sudo systemctl start apt-daily.timer apt-daily-upgrade.timer
systemctl is-active apt-daily.timer apt-daily-upgrade.timer
''')
    write("cleanup/generator.txt",p.stdout)
    aws("ec2","stop-instances","--instance-ids",GENERATOR)
    log("Restore verified; hold cleared, generator secret file shredded, generator stop requested.")

def runners():
    p=sp.run(["gh","api","orgs/Cuvara/actions/runners","--jq",'.runners[]|"\\(.name) status=\\(.status) busy=\\(.busy)"'],capture_output=True,text=True)
    if p.returncode: raise RuntimeError(mask(p.stderr))
    return dt.datetime.now(dt.timezone.utc).isoformat()+"\n"+p.stdout

def pull(which, run):
    raw=ssh(which,f"tar -cf - -C {REMOTE}/{run} .").stdout
    with tarfile.open(fileobj=io.BytesIO(raw)) as tf:
        for member in tf:
            if member.isfile():
                path=Path(member.name)
                if path.is_absolute() or ".." in path.parts: raise RuntimeError("unsafe evidence path")
                write(str(Path(run)/path),tf.extractfile(member).read())

def tunnels():
    processes=[]
    try:
        for which,args in [(SERVER,["-L","127.0.0.1:28101:127.0.0.1:9101","-L","127.0.0.1:28102:127.0.0.1:9102"]),
                           (GENERATOR,["-R","127.0.0.1:9101:127.0.0.1:28101","-R","127.0.0.1:9102:127.0.0.1:28102"])]:
            p=sp.Popen(SSH+["-N","-o","ExitOnForwardFailure=yes",*args,host(which)],stdout=sp.DEVNULL,stderr=sp.PIPE)
            processes.append(p)
            time.sleep(2)
            if p.poll() is not None: raise RuntimeError(mask(p.stderr.read().decode()))
        ssh(GENERATOR,"curl -sf --max-time 5 http://localhost:9101/healthz >/dev/null && curl -sf --max-time 5 http://localhost:9102/healthz >/dev/null")
        return processes
    except:
        for p in processes: p.terminate(); p.wait()
        raise

def one_cell(shape,n,rep):
    run=f"ag6f-{shape}-p{n}-r{rep}-"+dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    write(f"{run}/runners-before.txt",runners())
    log("START "+run)
    p=ssh(SERVER,f"{REMOTE}/server-arm.sh start {run}")
    write(f"{run}/server-start.txt",p.stdout+p.stderr)
    time.sleep(20)  # Baseline: start host samplers 20 seconds before the generator.
    flags=f"-players {n} -warmup 30s -duration "+("180s -churn-mode graceful -churn-interval 750ms -churn-offline 5s -churn-hold 30s" if shape=="churn" else "120s")
    env="GW_PORT=18000 " if shape.startswith("2gw-") else ""
    if shape.startswith("2gw-"):
        ssh(SERVER,f"kill -USR1 $(cat {REMOTE}/relay.pid)")
    ssh(GENERATOR,f"GW_ADDR={instance(SERVER)['PublicIpAddress']} {env}nohup {REMOTE}/gen-arm.sh {run} {flags} >/dev/null 2>&1 </dev/null &")
    deadline=time.monotonic()+900
    while True:
        p=ssh(GENERATOR,f"test -f {REMOTE}/{run}/DONE",check=False)
        if p.returncode==0: break
        if time.monotonic()>deadline: raise RuntimeError("generator timeout; samplers remain owned and must be stopped")
        time.sleep(10)
    start=ssh(GENERATOR,f"cat {REMOTE}/{run}/generator-start-utc.txt").stdout.decode().strip()
    end=ssh(GENERATOR,f"cat {REMOTE}/{run}/generator-end-utc.txt").stdout.decode().strip()
    p=ssh(SERVER,f"{REMOTE}/server-arm.sh stop {run} {start} {end}")
    write(f"{run}/server-stop.txt",p.stdout+p.stderr)
    if shape.startswith("2gw-"):
        p=ssh(SERVER,f"cat {REMOTE}/relay-evidence.json")
        write(f"{run}/relay-evidence.json",p.stdout)
    write(f"{run}/runners-after.txt",runners())
    p=sp.run(["gh","run","list","--repo","Cuvara/rpg-mmo-server","--limit","12","--json","workflowName,status,conclusion,createdAt,updatedAt,headBranch"],capture_output=True,text=True)
    write(f"{run}/workflow-runs-after.json",p.stdout)
    pull(SERVER,run); pull(GENERATOR,run)
    # Summarize the identical per-container footprint window as the baseline.
    for name,args in [("docker-stats-summary.tsv",[]),("docker-stats-summary-window.tsv",[start,end])]:
        p=sp.run(["C:/Program Files/Git/bin/bash.exe",str(BASE/"stats-summary.sh"),str(OUT/run/"docker-stats.log"),*args],capture_output=True,text=True)
        if p.returncode: raise RuntimeError(mask(p.stderr))
        write(f"{run}/{name}",p.stdout)
    result=json.loads((OUT/run/"result.json").read_text(encoding='utf-8'))
    log(f"END {run} joined={result.get('client',{}).get('players_joined')}/{n} verdict={result.get('verdict')}")
    return run

def run_cell():
    owned=tunnels()
    try: one_cell(sys.argv[2],int(sys.argv[3]),int(sys.argv[4]))
    finally:
        for p in owned: p.terminate(); p.wait()
        write("cleanup/tunnels-last.txt","All SSH tunnel PIDs started by this invocation terminated.\n")

def second_gateway():
    p=shell(SERVER,'''python3 - <<'PY'
import http.client,json,socket,subprocess as s
class Docker(http.client.HTTPConnection):
 def connect(self):
  self.sock=socket.socket(socket.AF_UNIX,socket.SOCK_STREAM);self.sock.connect('/var/run/docker.sock')
def api(method,path,data=None):
 c=Docker('localhost');c.request(method,'/v1.47'+path,json.dumps(data).encode() if data is not None else None,{'Content-Type':'application/json'});r=c.getresponse();body=r.read()
 if r.status>=300: raise RuntimeError('Docker API status '+str(r.status))
 return json.loads(body) if body else None
x=json.loads(s.check_output(['docker','inspect','rpg-gateway']))[0]
config=x['Config'].copy();config['Hostname']='ag6f-gateway2';config['Labels']={'measurement.owner':'alloc-reserve-fix'}
h=x['HostConfig'].copy();h['PortBindings']={'8000/tcp':[{'HostIp':'127.0.0.1','HostPort':'18001'}],'9102/tcp':[{'HostIp':'127.0.0.1','HostPort':'19102'}]}
config['HostConfig']=h
config['NetworkingConfig']={'EndpointsConfig':{n:{} for n in x['NetworkSettings']['Networks']}}
y=api('POST','/containers/create?name=rpg-gateway-ag6f',config)
api('POST','/containers/'+y['Id']+'/start')
print('name=rpg-gateway-ag6f cid='+y['Id']+' image='+x['Image'])
PY
for i in $(seq 1 30); do curl -sf http://localhost:19102/healthz >/dev/null && break; sleep 1; done
''')
    write("two-gateway/created.txt",p.stdout)
    put(SERVER,f"{REMOTE}/relay.py",(OUT/"relay.py").read_bytes())
    p=ssh(SERVER,f"nohup python3 {REMOTE}/relay.py > {REMOTE}/relay.log 2>&1 < /dev/null & echo $! > {REMOTE}/relay.pid; cat {REMOTE}/relay.pid")
    write("two-gateway/relay-pid.txt",p.stdout)
    server=instance(SERVER);gen=instance(GENERATOR)
    group=server['SecurityGroups'][0]['GroupId']
    cidr=gen['PublicIpAddress']+'/32'
    rule=aws('ec2','authorize-security-group-ingress','--group-id',group,'--ip-permissions',json.dumps([dict(IpProtocol='tcp',FromPort=18000,ToPort=18000,IpRanges=[dict(CidrIp=cidr,Description='alloc-reserve-fix-generator-only')])]))
    rid=rule['SecurityGroupRules'][0]['SecurityGroupRuleId']
    write('two-gateway/security-rule.json',json.dumps(dict(group=group,rule_id=rid,description='alloc-reserve-fix-generator-only'),indent=2)+'\n')
    log('Second gateway and alternating TLS relay ready; temporary ingress is generator-only.')

def remove_second():
    rule_path=OUT/'two-gateway/security-rule.json'
    if rule_path.exists():
        r=json.loads(rule_path.read_text(encoding='utf-8'))
        aws('ec2','revoke-security-group-ingress','--group-id',r['group'],'--security-group-rule-ids',r['rule_id'])
        remaining=aws('ec2','describe-security-group-rules','--filters',f"Name=group-id,Values={r['group']}")['SecurityGroupRules']
        assert not any(x['SecurityGroupRuleId']==r['rule_id'] for x in remaining)
        write('cleanup/security-rule.txt',f"temporary_rule_id={r['rule_id']}\nremaining_matching_rules=0\nexisting_ssh_rule_unchanged=true\n")
    p=ssh(SERVER,f"if test -f {REMOTE}/relay.pid; then kill $(cat {REMOTE}/relay.pid); rm {REMOTE}/relay.pid; fi; docker rm -f rpg-gateway-ag6f; echo extra-gateway-removed")
    write('cleanup/second-gateway.txt',p.stdout+p.stderr)
    log('Temporary generator-only ingress removed; extra gateway and owned relay stopped.')

def matrix():
    owned=tunnels()
    try:
        for cell in [('ctl',5,2),('ramp',100,2),('churn',100,1)]:
            one_cell(*cell)
        second_gateway()
        for rep in (1,2):
            one_cell('2gw-ramp',100,rep)
        remove_second()
        for cell in [('ramp',100,3),('churn',100,2),('ctl',5,3)]:
            one_cell(*cell)
    finally:
        for p in owned: p.terminate();p.wait()
        write('cleanup/tunnels-matrix.txt','All SSH tunnel PIDs started by the matrix invocation terminated.\n')

if __name__ == "__main__":
    try:
        dict(preflight=preflight, build=build, probe=probe, live=live, diagnose=diagnose, runner_probe=runner_probe, runner_pause=runner_pause, collect=collect, final_state=final_state, prom_boundary=prom_boundary, start_generator=start_generator, generator_setup=generator_setup, swap=swap, cleanup=cleanup, run=run_cell, second_gateway=second_gateway, remove_second=remove_second, matrix=matrix)[sys.argv[1]]()
    except Exception as exc:
        log(f"ERROR: {exc}")
        sys.exit(1)
