#!/usr/bin/env python3
"""G1 A/B (2026-12-16) session controller. Runs on the operator workstation.

Plan, expected values, validity and stop rules: backend/docs/measurements/2026-12-16-g1-ab.md
(sections 2-3). This file only executes that plan; it does not decide anything the record did not.

Addresses and secrets stay in process memory or in mode-0600 files on the two hosts: every text
file written under the results directory passes through mask() (public IPv4 -> <addr>, private
10.x / 172.16-31.x / 127.x / 169.254.x / 192.168.x stay) and `audit` greps the tree before commit.

Usage:  python control.py <command> [args]

  plan [--level 100|50]          print the planned order and check its Latin-square properties (local only)
  preflight                      local git checks, instance states, hold, cd.yml, runners (read only)
  start_server                   start the dedicated host, wait for status ok, record times and facts
  server_setup                   upload scripts, apt install docker.io/docker-buildx/jq, record facts
  gen_setup                      build loadtest from 7723aa3f locally, upload binary and arm script
  setup_env                      generate JOIN_TOKEN_SECRET / JWT_SECRET (random, this session only), write
                                 mode-0600 env files on both hosts
  build_images                   build images a, c, b on the dedicated host, record ids and digests
  net_open | net_close           temporary SG ingress UDP 9000 / TCP 9101 from the generator /32 only
  hold_take | hold_clear         deploy hold on the shared VM (waits while another task holds it)
  smoke                          5-player, 15 s run per image
  control1 | control2            idle control arm (control2 waits 180 s first)
  block1                         18 runs, 25 and 50 players, Latin square
  gate                           decide the 100-player block from the 50-player runs
  block2                         9 runs, 100 players (only when the gate says GO)
  headroom                       no-limit cell with paired capped runs (level 100, or 50 when 100 did not run)
  run <run id>                   one run by id (for repeats)
  analyze                        run analyze.py over the results directory
  runner_pause | runner_resume   optional: stop / start the shared VM's runner services (recorded)
  cleanup                        remove container and env files, revoke SG rules, clear hold, resume runners,
                                 stop the dedicated host, verify, write cleanup evidence
  audit                          scan the results directory for public IPv4 and secret assignments
  status                         instance states, hold, SG rules, runner pause state

The results directory is backend/loadtest/results/2026-12-16-g1-ab-<shortsha of the commit that added
the record>/ (or $G1AB_RESULTS).
"""
import datetime as dt
import hashlib
import io
import json
import os
import re
import secrets
import shutil
import subprocess as sp
import sys
import tarfile
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
BACKEND = HERE.parents[2]
REPO = BACKEND.parent
sys.path.insert(0, str(HERE))
import analyze  # noqa: E402

REGION = "ap-southeast-2"
SERVER = "i-06c39713c4bc8202d"      # dedicated server host (stopped between sessions), Name rpg-mmo-loadgen-i1
GENERATOR = "i-0e0b34428ab071e3c"   # shared test VM, never stopped by this controller
SG = "sg-0ba3b602ecdcea981"
SERVER_PRIV = "172.31.46.50"
GEN_PRIV = "172.31.45.78"
SHAS = {
    "a": "ffc164c864553117c5066a5882e39e8e298e6b42",   # first parent of the PR #543 merge (pre-hooks)
    "c": "eea53a7bde6d8b1fbe11f740ed1de73c9c645d92",   # PR #543 merge (the hooks)
    "b": "7723aa3f02859140073b5e978e6f259ff18dabaf",   # develop when the record was written
}
DOCKERFILE_SHA = SHAS["b"]
DOCKERFILE_DIFF_SHA256 = "684cf6f88e6571e7139321b1bc99b4a7a602a0182a4876ebef0b35fd6575e72a"  # git diff A B -- Dockerfile
LOADTEST_SHA = SHAS["b"]
RUN_DATE = "20261216"
PREFIX = f"g1ab-{RUN_DATE}"
REMOTE = "/home/ubuntu/g1-ab"
TASK = "g1-ab"
HOLD = "/var/lib/rpg-deploy-control/deploy-hold"
LEGACY_HOLD = "/home/gha-runner/deploy-hold"
HOLD_MINUTES = 25
TIMED_PHASE_CAP_S = 3 * 3600
GH_REPO = "Cuvara/rpg-mmo-server"
KEY = os.environ.get("G1AB_SSH_KEY", str(Path.home() / ".ssh/oracle_a1"))
SSH = ["ssh", "-i", KEY, "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=20",
       "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=4"]
RECORD = "backend/docs/measurements/2026-12-16-g1-ab.md"

# Non-secret container environment (record 2.1). JOIN_TOKEN_SECRET is appended by setup_env.
SERVER_ENV = [
    "GAMESERVER_ADDR=:9000", "METRICS_ADDR=:9101", "GAMESERVER_MODE=map", "GAMESERVER_MAP_ID=map_01",
    "GAMESERVER_ID=gs-dotnet-map_01", "GAMESERVER_SEALED=require", "GAMESERVER_ENEMIES=true",
    "GAMESERVER_AOI_RADIUS=50", "GAMESERVER_IMPORTANCE=legacy", "GAMESERVER_REPLICATION_SCHEDULE=off",
    "GAMESERVER_FIELD_DELTA=on", "SIM_CRITICAL_HZ=60", "SIM_WORLD_HZ=15", "SIM_BACKGROUND_HZ=5",
    "GAMESERVER_KCP_MAX_SESSIONS_PER_IP=4096", "GAMESERVER_LOG_FORMAT=json", "GAMESERVER_LOG_LEVEL=Information",
    f"GAMESERVER_PUBLIC_ADDR={SERVER_PRIV}:9000", "GAMESERVER_CAPACITY=450",
]
EXPECT_STATUS = {"sim_critical_hz": 60, "sim_world_hz": 15, "sealed_required": True, "capacity": 450, "aoi_radius": 50,
                 "importance_profile": "legacy"}


class StopSession(RuntimeError):
    """A stop rule of record 3.7 fired: the remaining cells are NOT RUN."""


# ------------------------------------------------------------------ plumbing

_IPV4 = re.compile(r"(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d.])")


def _mask_ip(m):
    a = m.group(0)
    p = [int(x) for x in a.split(".")]
    if any(x > 255 for x in p):
        return a
    if p[0] in (10, 127) or (p[0] == 172 and 16 <= p[1] <= 31) or (p[0] == 169 and p[1] == 254) \
            or (p[0] == 192 and p[1] == 168) or a == "0.0.0.0":
        return a
    return "<addr>"


def mask(value):
    return _IPV4.sub(_mask_ip, value)


def log(value):
    print(mask(str(value)), flush=True)


def utcnow():
    return dt.datetime.now(dt.timezone.utc)


def stamp():
    return utcnow().strftime("%Y-%m-%dT%H:%M:%SZ")


def results_dir():
    env = os.environ.get("G1AB_RESULTS")
    if env:
        return Path(env)
    r = sp.run(["git", "log", "-1", "--diff-filter=A", "--format=%h", "--", RECORD], cwd=REPO, capture_output=True, text=True)
    sha = r.stdout.strip()
    if not sha:
        raise RuntimeError("the record is not committed yet: set G1AB_RESULTS or commit sections 1-3 first")
    return BACKEND / "loadtest" / "results" / f"2026-12-16-g1-ab-{sha}"


def write(rel, data):
    p = results_dir() / rel
    p.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(data, bytes):
        data = data.decode(errors="replace")
    p.write_text(mask(data), encoding="utf-8", newline="\n")


def read_json(rel, default):
    p = results_dir() / rel
    return json.loads(p.read_text(encoding="utf-8")) if p.exists() else default


def aws(*args):
    p = sp.run(["aws", "--region", REGION, *args, "--output", "json"], capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(mask(p.stderr))
    return json.loads(p.stdout) if p.stdout.strip() else {}


def aws_raw(*args):
    p = sp.run(["aws", "--region", REGION, *args], capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(mask(p.stderr))
    return p.stdout


def instance(which):
    return aws("ec2", "describe-instances", "--instance-ids", which)["Reservations"][0]["Instances"][0]


def host(which):
    ip = instance(which).get("PublicIpAddress")
    if not ip:
        raise RuntimeError(f"{which} has no public address (state {instance(which)['State']['Name']})")
    return "ubuntu@" + ip


def ssh(which, command, data=None, check=True):
    p = sp.run(SSH + [host(which), command], input=data, capture_output=True)
    if check and p.returncode:
        raise RuntimeError(f"remote exit {p.returncode}: " + mask(p.stderr.decode(errors="replace")[-3000:]))
    return p


def shell(which, script, check=True):
    return ssh(which, "bash -se", script.encode(), check=check)


def put(which, path, data, mode="700"):
    if isinstance(data, str):
        data = data.encode()
    ssh(which, f"umask 077; mkdir -p {REMOTE}; cat > {path}; chmod {mode} {path}", data)


def pull(which, run, sub):
    raw = ssh(which, f"tar -cf - -C {REMOTE}/{run} .").stdout
    with tarfile.open(fileobj=io.BytesIO(raw)) as tf:
        for m in tf:
            if m.isfile():
                path = Path(m.name)
                if path.is_absolute() or ".." in path.parts:
                    raise RuntimeError("unsafe evidence path")
                write(str(Path(sub) / run / path), tf.extractfile(m).read())


def mark(name):
    d = read_json("session/instance-times.json", {})
    d[name] = stamp()
    write("session/instance-times.json", json.dumps(d, indent=1) + "\n")


def git(*args, check=True, text=True):
    p = sp.run(["git", *args], cwd=REPO, capture_output=True, text=text)
    if check and p.returncode:
        raise RuntimeError(f"git {' '.join(args)}: {p.stderr[-500:] if text else p.stderr[-500:].decode(errors='replace')}")
    return p


# ------------------------------------------------------------------ the plan (record 3.6)

def rid(img, lvl, k, nocap=False):
    return f"{PREFIX}-{img}{'-nocap' if nocap else ''}-p{lvl:03d}-r{k}"


def block1():
    out = []
    for rep, (levels, imgs) in enumerate([((25, 50), "acb"), ((50, 25), "cba"), ((25, 50), "bac")], 1):
        for lvl in levels:
            for img in imgs:
                out.append(dict(run=rid(img, lvl, rep), img=img, players=lvl, cpus="1", role="cell"))
    return out


def block2():
    out = []
    for rep, imgs in enumerate(["acb", "cba", "bac"], 1):
        for img in imgs:
            out.append(dict(run=rid(img, 100, rep), img=img, players=100, cpus="1", role="cell"))
    return out


def headroom(level):
    seq = [("nocap", 1), ("pair", 4), ("pair", 5), ("nocap", 2), ("nocap", 3), ("pair", 6)]
    return [dict(run=rid("b", level, k, nocap=(kind == "nocap")), img="b", players=level,
                 cpus="none" if kind == "nocap" else "1", role="nocap" if kind == "nocap" else "pair") for kind, k in seq]


def cmd_plan(args):
    level = int(args[args.index("--level") + 1]) if "--level" in args else 100
    b1, b2, hr = block1(), block2(), headroom(level)
    assert len(b1) == 18 and len(b2) == 9 and len(hr) == 6
    # Latin property: every image holds every position of its triple exactly once per level
    for lvl in (25, 50):
        pos = {i: [] for i in "acb"}
        for n, r in enumerate([x for x in b1 if x["players"] == lvl]):
            pos[r["img"]].append(n % 3)
        assert all(sorted(v) == [0, 1, 2] for v in pos.values()), pos
    pos = {i: sorted(n % 3 for n, r in enumerate(b2) if r["img"] == i) for i in "acb"}
    assert all(v == [0, 1, 2] for v in pos.values()), pos
    n = 0
    print(f"0  {PREFIX}-c0-idle-r1 (image b, capped, 60 s idle)")
    for blk, name in ((b1, "block1"), (b2, "block2 (only if the gate says GO)"), (hr, f"headroom at {level}")):
        print(f"-- {name}")
        for r in blk:
            n += 1
            print(f"{n:<3}{r['run']}  img={r['img']} players={r['players']} cpus={r['cpus']} role={r['role']}")
    print(f"{n + 1:<3}(180 s quiet gap) {PREFIX}-c0-idle-r2")
    print("plan OK: 18 + 9 + 6 runs, Latin square verified")


# ------------------------------------------------------------------ instance, network, hold

def cmd_preflight(args):
    for img, sha in SHAS.items():
        git("cat-file", "-e", f"{sha}^{{commit}}")
    assert git("rev-parse", f"{SHAS['c']}^1").stdout.strip() == SHAS["a"], "A is not the first parent of C"
    assert git("rev-parse", "HEAD").stdout.strip(), "no HEAD"
    for x, y in (("a", "c"), ("c", "b")):
        assert git("merge-base", "--is-ancestor", SHAS[x], SHAS[y], check=False).returncode == 0, f"{x} is not an ancestor of {y}"
    diff = git("diff", SHAS["a"], SHAS["b"], "--", "backend/deploy/docker/Dockerfile.gameserver-dotnet", text=False).stdout
    h = hashlib.sha256(diff).hexdigest()
    write("session/dockerfile-diff-a-b.txt", diff.decode())
    if h != DOCKERFILE_DIFF_SHA256:
        raise RuntimeError(f"Dockerfile diff A..B differs from the one the record describes ({h}); read session/dockerfile-diff-a-b.txt before building")
    log(f"git: all three shas present, A is first parent of C, ancestry holds, Dockerfile diff pinned ({h[:12]})")
    srv, gen = instance(SERVER), instance(GENERATOR)
    facts = {"server": {"id": SERVER, "state": srv["State"]["Name"], "type": srv["InstanceType"], "az": srv["Placement"]["AvailabilityZone"],
                        "private": srv.get("PrivateIpAddress")},
             "generator": {"id": GENERATOR, "state": gen["State"]["Name"], "type": gen["InstanceType"], "private": gen.get("PrivateIpAddress")}}
    assert srv.get("PrivateIpAddress") == SERVER_PRIV, "server private address changed"
    assert gen.get("PrivateIpAddress") == GEN_PRIV, "generator private address changed"
    assert gen["State"]["Name"] == "running", "generator VM is not running"
    write("session/preflight-instances.json", json.dumps(facts, indent=1) + "\n")
    log(json.dumps(facts))
    p = shell(GENERATOR, f'''for p in {HOLD} {LEGACY_HOLD}; do
  if sudo test -e "$p"; then echo "PRESENT $p"; sudo cat "$p"; else echo "ABSENT $p"; fi
done
date -u +%FT%TZ
docker ps --format '{{{{.Names}}}}' | wc -l
''')
    write("session/preflight-hold.txt", p.stdout)
    log(p.stdout.decode())
    cd = cd_snapshot()
    write("session/preflight-cd.txt", cd)
    write("session/preflight-runners.txt", runners())
    log("cd.yml: " + cd.splitlines()[0])


def cmd_start_server(args):
    state = instance(SERVER)["State"]["Name"]
    if state != "stopped":
        raise RuntimeError(f"dedicated host is {state}, expected stopped (start only a stopped host)")
    write("session/server-before.json", json.dumps({"state": state, "at": stamp()}) + "\n")
    mark("start_requested")
    aws("ec2", "start-instances", "--instance-ids", SERVER)
    aws_raw("ec2", "wait", "instance-running", "--instance-ids", SERVER)
    mark("running")
    aws_raw("ec2", "wait", "instance-status-ok", "--instance-ids", SERVER)
    mark("status_ok")
    i = instance(SERVER)
    assert i.get("PrivateIpAddress") == SERVER_PRIV, "private address changed after start"
    write("session/server-instance-after-start.json", json.dumps(i, indent=1, default=str) + "\n")
    log(f"dedicated host running; LaunchTime {i['LaunchTime']}")
    for _ in range(30):
        if ssh(SERVER, "true", check=False).returncode == 0:
            log("ssh reachable")
            return
        time.sleep(5)
    raise RuntimeError("ssh did not become reachable")


def cmd_net_open(args):
    gen = instance(GENERATOR)
    cidr = gen["PrivateIpAddress"] + "/32"
    assert cidr == GEN_PRIV + "/32"
    perms = [dict(IpProtocol=proto, FromPort=port, ToPort=port, IpRanges=[dict(CidrIp=cidr, Description="temp g1-ab 2026-12-16")])
             for proto, port in (("udp", 9000), ("tcp", 9101))]
    before = aws("ec2", "describe-security-group-rules", "--filters", f"Name=group-id,Values={SG}")["SecurityGroupRules"]
    r = aws("ec2", "authorize-security-group-ingress", "--group-id", SG, "--ip-permissions", json.dumps(perms))
    ids = [x["SecurityGroupRuleId"] for x in r["SecurityGroupRules"]]
    write("session/security-rules.json", json.dumps({"group": SG, "rule_ids": ids, "description": "temp g1-ab 2026-12-16",
                                                     "source": cidr, "opened": stamp(), "rules_before": len(before)}, indent=1) + "\n")
    log(f"opened {ids} (UDP 9000, TCP 9101 from the generator /32 only)")


def cmd_net_close(args):
    d = read_json("session/security-rules.json", None)
    if not d:
        log("no security-rules.json: nothing to revoke")
        return
    aws("ec2", "revoke-security-group-ingress", "--group-id", d["group"], "--security-group-rule-ids", *d["rule_ids"])
    now = aws("ec2", "describe-security-group-rules", "--filters", f"Name=group-id,Values={d['group']}")["SecurityGroupRules"]
    left = [x for x in now if x["SecurityGroupRuleId"] in d["rule_ids"]]
    assert not left, "temporary rules still present"
    d.update(closed=stamp(), rules_after=len(now), remaining_matching=0)
    write("session/security-rules.json", json.dumps(d, indent=1) + "\n")
    log(f"revoked {d['rule_ids']}; rules in the group: {d['rules_before']} before, {len(now)} after")


def hold_state():
    p = shell(GENERATOR, f'''for p in {HOLD} {LEGACY_HOLD}; do
  if sudo test -e "$p"; then echo "PRESENT $p"; sudo cat "$p"; else echo "ABSENT $p"; fi
done''')
    text = p.stdout.decode()
    present = [ln for ln in text.splitlines() if ln.startswith("PRESENT")]
    ours = f"task={TASK}" in text.splitlines()
    return text, present, ours


def hold_write():
    shell(GENERATOR, f'''sudo -u gha-runner sh -c 'umask 0027; printf "owner=g1-ab-worker\\ntask={TASK}\\nexpires=%s\\nnote=%s\\n" "$2" "$3" > "$1"' sh {HOLD} "$(date -u -d '+{HOLD_MINUTES} min' +%FT%TZ)" "g1-ab measurement"''')


def cmd_hold_take(args):
    deadline = time.monotonic() + 30 * 60
    while True:
        text, present, ours = hold_state()
        if not present:
            hold_write()
            break
        if ours and len(present) == 1 and HOLD in present[0]:
            hold_write()
            break
        if time.monotonic() > deadline:
            raise StopSession("stop rule 5: another task holds the deploy hold for 30 minutes (never removed): " + text.replace("\n", " | "))
        log("hold held by another task; waiting 60 s: " + text.replace("\n", " | "))
        time.sleep(60)
    text, present, ours = hold_state()
    assert ours, "hold not ours after writing"
    write("session/hold-taken.txt", f"taken {stamp()}\n{text}")
    if not (results_dir() / "session/timed-start.txt").exists():
        write("session/timed-start.txt", stamp() + "\n")
    log("hold taken as task " + TASK)


def hold_renew():
    text, present, ours = hold_state()
    if not ours:
        raise StopSession("stop rule 5: the deploy hold is not ours any more: " + text.replace("\n", " | "))
    hold_write()


def cmd_hold_clear(args):
    p = shell(GENERATOR, f'''if sudo -u gha-runner grep -qx task={TASK} {HOLD} 2>/dev/null; then sudo -u gha-runner rm -f {HOLD}; echo removed-ours; else echo not-ours-or-absent; fi
sudo test ! -e {HOLD} && sudo test ! -e {LEGACY_HOLD} && echo holds-clear''', check=False)
    write("session/hold-cleared.txt", f"{stamp()}\n" + p.stdout.decode())
    log(p.stdout.decode())


def cd_snapshot():
    p = sp.run(["gh", "run", "list", "--repo", GH_REPO, "--workflow", "cd.yml", "--limit", "5", "--json",
                "databaseId,status,conclusion,createdAt,updatedAt,headBranch"], capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(mask(p.stderr))
    rows = json.loads(p.stdout or "[]")
    active = any(r["status"] in ("in_progress", "queued") for r in rows)
    return f"active={1 if active else 0} at={stamp()}\n{p.stdout}"


def runners():
    p = sp.run(["gh", "api", "orgs/Cuvara/actions/runners", "--jq", '.runners[]|"\\(.name) status=\\(.status) busy=\\(.busy)"'],
               capture_output=True, text=True)
    if p.returncode:
        raise RuntimeError(mask(p.stderr))
    return stamp() + "\n" + p.stdout


def cmd_runner_pause(args):
    p = shell(GENERATOR, '''if ps -eo comm= | grep -qx Runner.Worker; then echo worker-alive-no-service-change; exit 75; fi
units=$(systemctl list-units --all --type=service 'actions.runner.*' --plain --no-legend | awk '{print $1}')
for u in $units; do echo "$u before=$(systemctl is-active "$u" || true)"; sudo systemctl stop "$u"; echo "$u after=$(systemctl is-active "$u" || true)"; done''', check=False)
    out = p.stdout.decode()
    if p.returncode:
        raise RuntimeError("runner pause refused (a Runner.Worker is alive): " + out)
    units = [ln.split()[0] for ln in out.splitlines() if " before=active" in ln]
    write("session/runner-paused.json", json.dumps({"units": units, "paused": stamp()}, indent=1) + "\n")
    log(out)


def cmd_runner_resume(args):
    d = read_json("session/runner-paused.json", None)
    if not d or not d.get("units"):
        log("no runner was paused by this session")
        return
    units = " ".join(d["units"])
    p = shell(GENERATOR, f'for u in {units}; do sudo systemctl start "$u"; echo "$u is-active=$(systemctl is-active "$u")"; done')
    d["resumed"] = stamp()
    d["after"] = p.stdout.decode()
    write("session/runner-paused.json", json.dumps(d, indent=1) + "\n")
    log(p.stdout.decode())


# ------------------------------------------------------------------ setup and builds

def upload_scripts(which):
    names = ["server-arm.sh", "build.sh"] if which == SERVER else ["gen-arm.sh"]
    for n in names:
        put(which, f"{REMOTE}/{n}", (HERE / n).read_bytes())


def cmd_server_setup(args):
    upload_scripts(SERVER)
    p = ssh(SERVER, f"bash -c 'set -o pipefail; {REMOTE}/server-arm.sh setup 2>&1 | tail -n 40'")
    write("session/server-setup.txt", p.stdout)
    p = ssh(SERVER, f"{REMOTE}/server-arm.sh facts {REMOTE}/facts && tar -cf - -C {REMOTE}/facts .")
    with tarfile.open(fileobj=io.BytesIO(p.stdout)) as tf:
        for m in tf:
            if m.isfile():
                write("session/server-facts/" + Path(m.name).name, tf.extractfile(m).read())
    log("server setup done; facts in session/server-facts/ (docker and apt versions, timers, chrony, cpu)")


def cmd_gen_setup(args):
    if shutil.which("go") is None:
        raise RuntimeError("go is not on PATH: needed to build the generator binary")
    tmp = Path(tempfile.mkdtemp(prefix="g1ab-lt-"))
    try:
        arch = sp.Popen(["git", "archive", LOADTEST_SHA, "backend/loadtest", "backend/shared"], cwd=REPO, stdout=sp.PIPE)
        with tarfile.open(fileobj=arch.stdout, mode="r|") as tf:
            tf.extractall(tmp)
        if arch.wait():
            raise RuntimeError("git archive failed")
        env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="amd64")
        binp = tmp / "loadtest-bin"
        b = sp.run(["go", "build", "-trimpath", "-o", str(binp), "./cmd/loadtest"], cwd=tmp / "backend/loadtest", env=env, capture_output=True, text=True)
        if b.returncode:
            raise RuntimeError("go build failed: " + b.stderr[-2000:])
        data = binp.read_bytes()
        digest = hashlib.sha256(data).hexdigest()
        info = sp.run(["go", "version", "-m", str(binp)], capture_output=True, text=True).stdout
        write("session/generator-build.txt", f"source={LOADTEST_SHA}\nCGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath\nsha256={digest}\n{sp.run(['go', 'version'], capture_output=True, text=True).stdout}\n{info}")
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    upload_scripts(GENERATOR)
    put(GENERATOR, f"{REMOTE}/loadtest", data, "755")
    got = ssh(GENERATOR, f"sha256sum {REMOTE}/loadtest | cut -d' ' -f1").stdout.decode().strip()
    if got != digest:
        raise RuntimeError("uploaded binary sha256 differs")
    log(f"generator binary uploaded, sha256 {digest}")


def cmd_setup_env(args):
    join, jwt = secrets.token_hex(32), secrets.token_hex(32)
    server_env = "\n".join(SERVER_ENV + [f"JOIN_TOKEN_SECRET={join}"]) + "\n"
    gen_env = f"JWT_SECRET={jwt}\nJOIN_TOKEN_SECRET={join}\n"
    put(SERVER, f"{REMOTE}/server.env", server_env, "600")
    put(GENERATOR, f"{REMOTE}/gen.env", gen_env, "600")
    for which, name, n in ((SERVER, "server.env", len(SERVER_ENV) + 1), (GENERATOR, "gen.env", 2)):
        got = ssh(which, f"stat -c '%a %s' {REMOTE}/{name}; grep -c '=' {REMOTE}/{name}").stdout.decode().split()
        if got[0] != "600":
            raise RuntimeError(f"{name} mode is {got[0]}, expected 600")
    del join, jwt, server_env, gen_env
    write("session/env-files.txt", f"{stamp()} server.env and gen.env written, mode 600, random per-session secrets (never the stack's); values not recorded\n")
    log("env files written on both hosts (mode 600); secret values not shown")


def cmd_build_images(args):
    build_host = GENERATOR  # coordinator-directed deviation: no dedicated-volume resize
    hold_renew()
    write("session/build-cd-before.txt", wait_no_cd())
    df = ssh(build_host, "df --output=avail -BM / | tail -1").stdout.decode().strip()
    avail = int(df.rstrip("M"))
    write("session/shared-disk-before-build.txt", df + "\n")
    if avail < 3000:
        raise RuntimeError(f"only {avail} MiB free on the shared build host; need about 3 GiB")
    write("session/build-cache-before.jsonl", ssh(build_host, "docker buildx du --format=json").stdout)
    write("session/build-runners-before.txt", runners())
    tags = [f"rpg-mmo/gameserver-dotnet:g1ab-{img}" for img in SHAS]
    for tag in tags:
        if ssh(build_host, f"docker image inspect {tag} >/dev/null 2>&1", check=False).returncode == 0:
            raise RuntimeError(f"refusing to overwrite an existing shared-host tag: {tag}")
    write("session/build-owned-tags.json", json.dumps(tags, indent=1) + "\n")
    ssh(build_host, f"mkdir -p {REMOTE}/src")
    for img, sha in SHAS.items():
        arch = sp.Popen(["git", "archive", sha, "backend"], cwd=REPO, stdout=sp.PIPE)
        cp = sp.run(SSH + [host(build_host), f"rm -rf {REMOTE}/src/{img} && mkdir -p {REMOTE}/src/{img} && tar -xf - -C {REMOTE}/src/{img}"],
                    stdin=arch.stdout, capture_output=True)
        arch.stdout.close()
        if arch.wait() or cp.returncode:
            raise RuntimeError(f"git archive export of {img} failed: " + mask(cp.stderr.decode(errors='replace')))
        put(build_host, f"{REMOTE}/src/{img}.sha", sha + "\n", "644")
    df_ = git("show", f"{DOCKERFILE_SHA}:backend/deploy/docker/Dockerfile.gameserver-dotnet", text=False).stdout
    put(build_host, f"{REMOTE}/Dockerfile.gameserver-dotnet", df_, "644")
    write("session/dockerfile-sha256.txt", hashlib.sha256(df_).hexdigest() + "\n")
    put(build_host, f"{REMOTE}/build.sh", (HERE / "build.sh").read_bytes())
    ssh(build_host, f"test ! -e {REMOTE}/build || exit 75; nohup setsid {REMOTE}/build.sh > {REMOTE}/build-driver.log 2>&1 < /dev/null & echo $! > {REMOTE}/build-driver.pid; echo started")
    log("builds started on the shared VM under task g1-ab hold (one after the other)")
    t0 = time.monotonic()
    while ssh(build_host, f"test -f {REMOTE}/build/BUILD_DONE", check=False).returncode:
        hold_renew()
        if ssh(build_host, f"test -f {REMOTE}/build/BUILD_FAILED", check=False).returncode == 0:
            tail = ssh(build_host, f"tail -n 30 {REMOTE}/build-driver.log; ls {REMOTE}/build; for f in {REMOTE}/build/build-*.log; do echo $f; tail -n 15 $f; done", check=False).stdout.decode()
            write("session/build/build-failed.txt", tail)
            raise RuntimeError("a build failed; tail in session/build/build-failed.txt")
        if time.monotonic() - t0 > 3 * 3600:
            raise RuntimeError("builds took longer than 3 h")
        time.sleep(30)
    collect_build()
    write("session/build-cache-after.jsonl", ssh(build_host, "docker buildx du --format=json").stdout)
    write("session/build-runners-after.txt", runners())


def collect_build():
    images = {}
    for name in ("preflight.txt", "base-digests.txt", "summary.txt", "image-ls.txt", "disk-after-build.txt"):
        write("session/build/" + name, ssh(GENERATOR, f"cat {REMOTE}/build/{name}").stdout)
    for img, sha in SHAS.items():
        write(f"session/build/build-{img}.log", ssh(GENERATOR, f"cat {REMOTE}/build/build-{img}.log").stdout)
        line = ssh(GENERATOR, f"cat {REMOTE}/build/image-{img}.txt").stdout.decode().strip()
        kv = dict(tok.partition("=")[::2] for tok in line.split())
        images[img] = {"sha": sha, "id": kv["id"], "revision": kv["revision"], "size": kv.get("size")}
        assert kv["revision"] == sha, f"image {img} revision label {kv['revision']} != {sha}"
    write("session/images.json", json.dumps(images, indent=1) + "\n")
    log("images: " + json.dumps({k: v["id"][:19] for k, v in images.items()}))


def cmd_load_images(args):
    images = read_json("session/images.json", {})
    transfers = []
    for img in SHAS:
        tag = f"rpg-mmo/gameserver-dotnet:g1ab-{img}"
        started = stamp()
        source = sp.Popen(SSH + [host(GENERATOR), f"docker save {tag}"], stdout=sp.PIPE, stderr=sp.PIPE)
        target = sp.run(SSH + [host(SERVER), "docker load"], stdin=source.stdout, capture_output=True)
        source.stdout.close()
        source.stdout = None  # communicate() must not start a Windows reader on the closed pipe
        _, source_err = source.communicate()
        if source.returncode or target.returncode:
            raise RuntimeError("image transfer failed: " + mask((source_err + target.stderr).decode(errors="replace")))
        ssh(SERVER, f"docker tag {tag} g1ab/gameserver:{img}")
        got = ssh(SERVER, f"docker image inspect g1ab/gameserver:{img} --format '{{{{.Id}}}}'").stdout.decode().strip()
        assert got == images[img]["id"], f"transferred image {img} digest mismatch"
        transfers.append(dict(img=img, image_id=got, source=GENERATOR, target=SERVER, start=started, end=stamp()))
        write("session/image-transfers.json", json.dumps(transfers, indent=1) + "\n")
        log(f"image {img} loaded; Docker image id identical on both hosts: {got}")
    df = ssh(SERVER, "df --output=avail -BM / | tail -1").stdout.decode().strip()
    write("session/dedicated-disk-after-load.txt", df + "\n")
    if int(df.rstrip("M")) < 1536:
        raise RuntimeError("dedicated host has less than 1.5 GiB free after image load")


def cmd_build_cleanup(args):
    tags = read_json("session/build-owned-tags.json", [])
    if not tags:
        return
    # Only the session-owned build process group, never an image-name process kill.
    p = shell(GENERATOR, f'''if test -f {REMOTE}/build-driver.pid; then
  p=$(cat {REMOTE}/build-driver.pid)
  if test -r /proc/$p/cmdline && tr '\\0' ' ' < /proc/$p/cmdline | grep -q '{REMOTE}/build.sh'; then
    kill -TERM -- -"$p" 2>/dev/null || true
  fi
fi
''')
    out = p.stdout.decode()
    for img, sha in SHAS.items():
        tag = f"rpg-mmo/gameserver-dotnet:g1ab-{img}"
        if tag not in tags:
            continue
        p = ssh(GENERATOR, f"docker image inspect {tag} --format '{{{{index .Config.Labels \"org.opencontainers.image.revision\"}}}}'", check=False)
        if p.returncode:
            out += f"{tag}: absent\n"
            continue
        if p.stdout.decode().strip() != sha:
            raise RuntimeError(f"refusing to remove {tag}: revision no longer ours")
        out += ssh(GENERATOR, f"docker image rm {tag}").stdout.decode()
    write("cleanup/shared-build-tags.txt", stamp() + "\n" + out)
    write("cleanup/shared-build-cache-left.jsonl", ssh(GENERATOR, "docker buildx du --format=json").stdout)
    write("cleanup/shared-build-cache-policy.txt", "No shared builder cache pruned: new cache records can be reused by other builds, so exclusive ownership is not proven; full remaining cache inventory is retained.\n")


# ------------------------------------------------------------------ one run

def next_k(img, lvl, nocap):
    base = results_dir() / "server"
    ks = [int(m.group(1)) for p in (base.iterdir() if base.exists() else []) if (m := re.match(rf"^{re.escape(PREFIX)}-{img}{'-nocap' if nocap else ''}-p{lvl:03d}-r(\d+)$", p.name))]
    # Reserve all future planned ids so an immediate INVALID repeat cannot be overwritten.
    reserved = [x for x in block1() + block2() + headroom(lvl)
                if x["img"] == img and x["players"] == lvl and (x["cpus"] == "none") == nocap]
    ks += [int(x["run"].rsplit("-r", 1)[1]) for x in reserved]
    return max(ks, default=0) + 1


def wait_no_cd(max_min=30):
    deadline = time.monotonic() + max_min * 60
    while True:
        snap = cd_snapshot()
        if snap.startswith("active=0"):
            return snap
        if time.monotonic() > deadline:
            raise StopSession("stop rule 6: a cd.yml run stayed in progress for 30 minutes")
        log("cd.yml run in progress; waiting 60 s")
        time.sleep(60)


def check_time_cap():
    p = results_dir() / "session/timed-start.txt"
    if p.exists():
        t0 = dt.datetime.strptime(p.read_text().strip(), "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=dt.timezone.utc)
        if (utcnow() - t0).total_seconds() > TIMED_PHASE_CAP_S:
            raise StopSession("stop rule 7: the timed phase has run for 3 hours")


def parse_status_line(text):
    for ln in text.splitlines():
        if ln.startswith("{") and "players_online" in ln:
            return json.loads(ln)
    raise RuntimeError("server-arm start printed no status line: " + text[-500:])


def run_one(run, img, players, cpus, idle=0, smoke=False, role="cell"):
    check_time_cap()
    hold_renew()
    pre = wait_no_cd()
    log(f"START {run} img={img} players={players} cpus={cpus}")
    write(f"generator/{run}/runners-before.txt", runners())
    write(f"generator/{run}/cd-before.txt", pre)
    started = stamp()
    p = ssh(SERVER, f"{REMOTE}/server-arm.sh start {run} {img} {cpus}")
    out = p.stdout.decode()
    write(f"server/{run}/server-start.txt", out + p.stderr.decode())
    status = parse_status_line(out)
    bad = {k: (status.get(k), v) for k, v in EXPECT_STATUS.items() if status.get(k) is not None and status.get(k) != v}
    if bad or status.get("players_online") != 0 or status.get("connections") != 0:
        ssh(SERVER, f"{REMOTE}/server-arm.sh stop {run}", check=False)
        raise StopSession(f"{run}: /status differs from the record's config or is not clean: {bad} {status}")
    time.sleep(20)  # fixed settle (record 3.6)
    envs = f"GS_HOST={SERVER_PRIV}" + (" LT_DURATION=15s LT_WARMUP=3s" if smoke else "")
    ssh(GENERATOR, f"{envs} nohup {REMOTE}/gen-arm.sh {run} {players} {idle or 60} > /dev/null 2>&1 < /dev/null & echo launched")
    deadline = time.monotonic() + (300 if smoke else 900)
    while ssh(GENERATOR, f"test -f {REMOTE}/{run}/DONE", check=False).returncode:
        if time.monotonic() > deadline:
            raise RuntimeError("generator timeout; samplers on the server host remain and must be stopped (server-arm.sh stop)")
        time.sleep(10)
    p = ssh(SERVER, f"{REMOTE}/server-arm.sh stop {run}")
    write(f"server/{run}/server-stop.txt", p.stdout + p.stderr)
    write(f"generator/{run}/runners-after.txt", runners())
    write(f"generator/{run}/cd-after.txt", cd_snapshot())
    pull(SERVER, run, "server")
    pull(GENERATOR, run, "generator")
    ended = stamp()
    entry = dict(run=run, img=img, players=players, cpus=cpus, role=role, start=started, end=ended, smoke=smoke)
    with (results_dir() / "session/run-log.ndjson").open("a", encoding="utf-8", newline="\n") as f:
        f.write(json.dumps(entry) + "\n")
    if role == "pair":
        roles = read_json("session/run-roles.json", {})
        roles[run] = "pair"
        write("session/run-roles.json", json.dumps(roles, indent=1) + "\n")
    if smoke:
        r = json.loads((results_dir() / f"generator/{run}/result.json").read_text(encoding="utf-8"))
        c = r["client"]
        if c["players_joined"] != players or c["players_failed"] or c["sealed_players"] != players:
            raise StopSession(f"stop rule 1: smoke {run} joined {c['players_joined']}/{players}, failed {c['players_failed']}, sealed {c['sealed_players']}")
        log(f"END {run} smoke ok: {players}/{players} joined and sealed")
        return None
    o = analyze.load_run(results_dir(), run, None, None)
    log(f"END {run} {'valid' if o['valid'] else 'INVALID ' + str(o['invalid_reasons'])} verdict={o.get('verdict')} "
        f"p99={o.get('tick_p99_ms') and round(o['tick_p99_ms'], 2)} ms overruns={(o.get('hist') or {}).get('overruns_window')}")
    return o


def mark_done(run):
    d = read_json("session/done.json", [])
    if run not in d:
        d.append(run)
    write("session/done.json", json.dumps(d, indent=1) + "\n")


def stop_rules():
    res = analyze.load_all(results_dir())
    if any(o["oomkilled"] or o["restarts"] for o in res):
        raise StopSession("stop rule 3: the server container was OOM-killed or restarted in a run")
    noisy = [o["run"] for o in res if any(x in " ".join(o["invalid_reasons"]) for x in ("generator CPU/steal", "server host load/steal"))]
    if len(noisy) >= 2:
        raise StopSession(f"stop rule 4: host steal/load or generator CPU invalid in two runs: {noisy}")


def execute(spec):
    """One planned run, with the single repeat of an INVALID run (record 3.5)."""
    done = read_json("session/done.json", [])
    if spec["run"] in done:
        log(f"skip {spec['run']} (done)")
        return
    o = run_one(spec["run"], spec["img"], spec["players"], spec["cpus"], role=spec["role"])
    mark_done(spec["run"])
    stop_rules()
    if o and not o["valid"]:
        nocap = spec["role"] == "nocap"
        if spec["role"] == "control":
            base = results_dir() / "server"
            ks = [int(m.group(1)) for p in base.iterdir() if (m := re.match(rf"^{PREFIX}-c0-idle-r(\d+)$", p.name))]
            repeat = f"{PREFIX}-c0-idle-r{max(ks + [2]) + 1}"
        else:
            repeat = rid(spec["img"], spec["players"], next_k(spec["img"], spec["players"], nocap), nocap)
        log(f"{spec['run']} INVALID ({o['invalid_reasons']}); repeating once as {repeat}, out of its rotation slot")
        o2 = run_one(repeat, spec["img"], spec["players"], spec["cpus"], role=spec["role"])
        mark_done(repeat)
        stop_rules()
        if o2 and not o2["valid"]:
            raise StopSession(f"stop rule 2: second INVALID run in the cell: {o2['invalid_reasons']}")


def cmd_smoke(args):
    for img in "acb":
        run_one(f"{PREFIX}-smoke-{img}", img, 5, "1", smoke=True)


def cmd_control1(args):
    execute(dict(run=f"{PREFIX}-c0-idle-r1", img="b", players=0, cpus="1", role="control"))


def cmd_control2(args):
    log("180 s quiet gap before the end control (record 3.4)")
    time.sleep(180)
    execute(dict(run=f"{PREFIX}-c0-idle-r2", img="b", players=0, cpus="1", role="control"))


def cmd_block1(args):
    for spec in block1():
        execute(spec)
    cmd_gate([])


def cmd_gate(args):
    g = analyze.gate100(analyze.load_all(results_dir()))
    g["decided"] = stamp()
    write("session/gate100.json", json.dumps(g, indent=1) + "\n")
    log(f"gate for the 100-player block: {'GO' if g['go'] else 'NO GO'} - {g['reason']}")


def cmd_block2(args):
    g = read_json("session/gate100.json", None)
    if not g or not g["go"]:
        raise StopSession("the 100-player gate is not GO (record 3.7): block2 is not run")
    for spec in block2():
        execute(spec)


def cmd_headroom(args):
    g = read_json("session/gate100.json", None)
    if g is None:
        raise StopSession("run `gate` first")
    level = 100 if g["go"] else 50
    if g["go"] and not any((results_dir() / "server").glob(f"{PREFIX}-*-p100-r*")):
        raise StopSession("the gate says GO but no 100-player run exists: run block2 first")
    for spec in headroom(level):
        execute(spec)


def cmd_run(args):
    run = args[0]
    m = analyze.parse_id(run)
    if not m or m["kind"] != "cell":
        raise RuntimeError("run takes a cell run id")
    nocap = bool(m.get("nocap"))
    execute(dict(run=run, img=m["img"], players=m["players"], cpus="none" if nocap else "1", role="nocap" if nocap else "cell"))


def cmd_analyze(args):
    sp.run([sys.executable, str(HERE / "analyze.py"), str(results_dir()), "--json", str(results_dir() / "summary.json")], check=False)


# ------------------------------------------------------------------ cleanup, audit, status

def cmd_cleanup(args):
    errors = []
    steps = [
        ("server container, env file, apt timers", lambda: write("cleanup/server-cleanup.txt", ssh(SERVER, f"{REMOTE}/server-arm.sh cleanup").stdout)),
        ("shared build tags and cache inventory", lambda: cmd_build_cleanup([])),
        ("generator env file, binary and run dirs", lambda: write("cleanup/generator-cleanup.txt", shell(GENERATOR, f'''test ! -f {REMOTE}/gen.env || shred -u {REMOTE}/gen.env
test ! -e {REMOTE}/gen.env && echo gen-env-shredded
rm -rf {REMOTE}
test ! -e {REMOTE} && echo remote-dir-removed''').stdout)),
        ("security group rules", lambda: cmd_net_close([])),
        ("deploy hold", lambda: cmd_hold_clear([])),
        ("runners", lambda: cmd_runner_resume([])),
        ("runner final state", lambda: write("cleanup/runners-final.txt", runners())),
    ]
    for name, fn in steps:
        try:
            fn()
            log(f"cleanup ok: {name}")
        except Exception as e:  # keep going: every later step is independent
            errors.append(f"{name}: {mask(str(e))}")
            log(f"cleanup FAILED: {name}: {mask(str(e))}")
    try:
        mark("stop_requested")
        aws("ec2", "stop-instances", "--instance-ids", SERVER)
        aws_raw("ec2", "wait", "instance-stopped", "--instance-ids", SERVER)
        mark("stopped")
    except Exception as e:
        errors.append(f"stop dedicated host: {mask(str(e))}")
    i = instance(SERVER)
    write("cleanup/server-instance-final.json", json.dumps({"state": i["State"]["Name"], "StateTransitionReason": i.get("StateTransitionReason"),
                                                          "checked": stamp()}, indent=1) + "\n")
    text, present, ours = hold_state()
    rules = read_json("session/security-rules.json", {})
    paused = read_json("session/runner-paused.json", {})
    verify = [f"dedicated host state: {i['State']['Name']} ({i.get('StateTransitionReason')})",
              f"deploy hold: {'absent' if not present else 'PRESENT ' + text}",
              f"temporary SG rules: {rules.get('rule_ids')} remaining matching {rules.get('remaining_matching')}",
              f"paused runners: {paused.get('units', 'none paused')}, resumed {paused.get('resumed', 'n/a')}",
              f"generator VM left running (shared, not ours to stop): {instance(GENERATOR)['State']['Name']}",
              "errors: " + (" | ".join(errors) if errors else "none")]
    write("cleanup/verify.txt", "\n".join(verify) + "\n")
    log("\n".join(verify))
    if errors or i["State"]["Name"] != "stopped" or present:
        raise RuntimeError("cleanup incomplete: see cleanup/verify.txt")


def cmd_audit(args):
    root = results_dir()
    bad = []
    secret = re.compile(r"(JOIN_TOKEN_SECRET|JWT_SECRET)=\S+")
    for p in root.rglob("*"):
        if not p.is_file():
            continue
        text = p.read_text(encoding="utf-8", errors="replace")
        for m in _IPV4.finditer(text):
            if _mask_ip(m) == "<addr>":
                bad.append(f"{p.relative_to(root)}: public-looking address {m.group(0)}")
                break
        if secret.search(text):
            bad.append(f"{p.relative_to(root)}: secret assignment")
        if p.name in ("server.env", "gen.env"):
            bad.append(f"{p.relative_to(root)}: env file in evidence")
    log("audit: clean" if not bad else "audit FAILED:\n" + "\n".join(bad))
    if bad:
        raise RuntimeError("audit failed")


def cmd_status(args):
    for n, w in (("server", SERVER), ("generator", GENERATOR)):
        log(f"{n}: {instance(w)['State']['Name']}")
    try:
        log(hold_state()[0])
    except Exception as e:
        log("hold: " + str(e))
    log(json.dumps(read_json("session/security-rules.json", {})))
    log(json.dumps(read_json("session/runner-paused.json", {})))
    log("done runs: " + str(len(read_json("session/done.json", []))))


COMMANDS = {
    "plan": cmd_plan, "preflight": cmd_preflight, "start_server": cmd_start_server, "server_setup": cmd_server_setup,
    "gen_setup": cmd_gen_setup, "setup_env": cmd_setup_env, "build_images": cmd_build_images, "net_open": cmd_net_open,
    "net_close": cmd_net_close, "hold_take": cmd_hold_take, "hold_clear": cmd_hold_clear, "smoke": cmd_smoke,
    "load_images": cmd_load_images,
    "control1": cmd_control1, "control2": cmd_control2, "block1": cmd_block1, "gate": cmd_gate, "block2": cmd_block2,
    "headroom": cmd_headroom, "run": cmd_run, "analyze": cmd_analyze, "runner_pause": cmd_runner_pause,
    "runner_resume": cmd_runner_resume, "cleanup": cmd_cleanup, "audit": cmd_audit, "status": cmd_status,
}

if __name__ == "__main__":
    if len(sys.argv) < 2 or sys.argv[1] not in COMMANDS:
        print(__doc__)
        sys.exit(2)
    try:
        COMMANDS[sys.argv[1]](sys.argv[2:])
    except StopSession as exc:
        log(f"STOP: {exc}")
        sys.exit(3)
    except Exception as exc:
        log(f"ERROR: {exc}")
        sys.exit(1)
