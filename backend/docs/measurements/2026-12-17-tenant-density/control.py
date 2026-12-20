#!/usr/bin/env python3
"""Tenant density (2026-12-17) session controller. Runs on the operator workstation.

Plan, expected values, validity and stop rules: backend/docs/measurements/2026-12-17-tenant-density.md
(sections 2-3). This file only executes that plan; it does not decide anything the record did not.

Addresses and secrets stay in process memory or in mode-0600 files on the two hosts. Every text file
written under the results directory passes through mask() (public IPv4 -> <addr>; private 10.x,
172.16-31.x, 127.x, 169.254.x, 192.168.x stay), and `audit` scans the tree before it is committed.
No command here writes the operator's address anywhere: the optional SSH rule is stored by rule id.

Usage:  python control.py <command>

  plan            print the planned run order and check every run id parses (local only)
  preflight       git, instance states, holds, cd.yml, runners, shared VM stack images (read only)
  hold_take       deploy hold on the shared VM as task tenant-density (waits while another task holds it)
  hold_clear      remove our hold only
  fetch_artifacts under the hold: `docker save` of the shared VM stack's game server and gateway images
                  and a copy of its nakama.so (read only on the VM) into a workstation temp directory
  gen_setup       build loadtest locally from the record commit, upload it and the generator scripts
  start_server    start the stopped dedicated host, wait for status ok, record times
  server_setup    upload scripts and the deploy checkout, install compose, pull and load the images
  net_open | net_close   temporary SG ingress UDP/TCP 20000-21999 from the generator /32 only
  cells           the registered sequence: controls, tenants N=1.., idle and loaded cells, stop rules,
                  teardown, post controls (run-session.py calls this inside its try/finally)
  teardown        stop, deprovision and purge every test tenant, verify nothing is left
  cleanup         teardown if needed, remove session files on both hosts, revoke SG rules, clear the
                  hold, resume any runner this session paused, stop the dedicated host, verify, audit
  runner_pause | runner_resume   optional, recorded; cleanup resumes exactly what was paused
  analyze         analyze.py over the results directory (summary.json, analysis.md)
  audit           scan the results directory for public IPv4 and secret assignments
  status          instance states, hold, SG rules of this session

The results directory is backend/loadtest/results/2026-12-17-density-<shortsha of the commit that added
the record>/ (or $DENSITY_RESULTS). $DENSITY_SSH_KEY overrides the SSH key (default ~/.ssh/oracle_a1).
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
SERVER = "i-06c39713c4bc8202d"      # dedicated host, Name rpg-mmo-loadgen-i1, stopped between sessions
GENERATOR = "i-0e0b34428ab071e3c"   # shared test VM, never stopped or changed by this controller
SG = "sg-0ba3b602ecdcea981"         # the dedicated host's security group
SERVER_PRIV = "172.31.46.50"
GEN_PRIV = "172.31.45.78"
RUN_DATE = "20261217"
PREFIX = f"dens-{RUN_DATE}"
REMOTE = "/home/ubuntu/density"     # same path on both hosts, session-owned, removed at cleanup
TASK = "tenant-density"
HOLD = "/var/lib/rpg-deploy-control/deploy-hold"
LEGACY_HOLD = "/home/gha-runner/deploy-hold"
HOLD_MINUTES = 25
TIMED_PHASE_CAP_S = 4 * 3600
GH_REPO = "Cuvara/rpg-mmo-server"
RECORD = "backend/docs/measurements/2026-12-17-tenant-density.md"
N_MAX = 20                          # test tenants dens-01..dens-20 (slots 0-19); stop rules end far earlier
PLAYERS = 25
IDLE_SECONDS = 70                   # 5 s lead + 60 s window + 5 s tail
LOADED_SECONDS = 60
RUN_SETTLE_S = 10
TENANT_SETTLE_S = 60
QUIET_GAP_S = 180
PORT_RANGE = (20000, 21999)
SG_DESC = "temp density 2026-12-17"
STACK_CONTAINERS = {"gameserver": "rpg-gameserver", "gateway": "rpg-gateway", "nakama": "rpg-nakama"}
NAKAMA_IMAGE = "heroiclabs/nakama:3.40.0"
THIRD_PARTY = ["postgres:16.4-alpine", "redis:7.4-alpine", NAKAMA_IMAGE]
TARGET_TAGS = {"gameserver": "rpg-mmo/gameserver-dotnet:dev", "gateway": "rpg-mmo/gateway:dev"}
ARTIFACTS = Path(os.environ.get("DENSITY_ARTIFACTS", str(Path(tempfile.gettempdir()) / "density-artifacts-20261217")))
KEY = os.environ.get("DENSITY_SSH_KEY", str(Path.home() / ".ssh/oracle_a1"))
SSH = ["ssh", "-i", KEY, "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=20",
       "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=4"]
SEEN_SECRETS = set()                # values that passed through this process; audit greps for them


class StopSession(RuntimeError):
    """A stop rule of record 3.4 fired: the remaining cells are NOT RUN."""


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
    text = _IPV4.sub(_mask_ip, value)
    for s in SEEN_SECRETS:
        text = text.replace(s, "<secret>")
    return text


def log(value):
    print(mask(str(value)), flush=True)


def utcnow():
    return dt.datetime.now(dt.timezone.utc)


def stamp():
    return utcnow().strftime("%Y-%m-%dT%H:%M:%SZ")


def git(*args, check=True):
    p = sp.run(["git", *args], cwd=REPO, capture_output=True, text=True)
    if check and p.returncode:
        raise RuntimeError(f"git {' '.join(args)}: {p.stderr[-500:]}")
    return p.stdout.strip()


def record_commit():
    sha = git("log", "-1", "--diff-filter=A", "--format=%H", "--", RECORD, check=False)
    if not sha:
        raise RuntimeError("the record is not committed yet: commit sections 1-3 first (proof of order)")
    return sha


def results_dir():
    env = os.environ.get("DENSITY_RESULTS")
    if env:
        return Path(env)
    return BACKEND / "loadtest" / "results" / f"2026-12-17-density-{record_commit()[:7]}"


def write(rel, data):
    p = results_dir() / rel
    p.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(data, bytes):
        data = data.decode(errors="replace")
    p.write_text(mask(data), encoding="utf-8", newline="\n")


def read_json(rel, default):
    p = results_dir() / rel
    return json.loads(p.read_text(encoding="utf-8")) if p.exists() else default


def append_log(entry):
    p = results_dir() / "session" / "run-log.ndjson"
    p.parent.mkdir(parents=True, exist_ok=True)
    with p.open("a", encoding="utf-8", newline="\n") as f:
        f.write(mask(json.dumps({"at": stamp(), **entry}, default=str)) + "\n")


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


_HOSTS = {}


def host(which):
    if which not in _HOSTS:
        ip = instance(which).get("PublicIpAddress")
        if not ip:
            raise RuntimeError(f"{which} has no public address")
        _HOSTS[which] = "ubuntu@" + ip
    return _HOSTS[which]


def ssh(which, command, data=None, check=True, timeout=1800):
    p = sp.run(SSH + [host(which), command], input=data, capture_output=True, timeout=timeout)
    if check and p.returncode:
        raise RuntimeError(f"remote exit {p.returncode}: " + mask(p.stderr.decode(errors="replace")[-3000:] +
                                                              p.stdout.decode(errors="replace")[-2000:]))
    return p


def shell(which, script, check=True, timeout=1800):
    return ssh(which, "bash -se", script.encode(), check=check, timeout=timeout)


def put(which, path, data, mode="700"):
    if isinstance(data, str):
        data = data.encode()
    ssh(which, f"umask 077; mkdir -p $(dirname {path}); cat > {path}; chmod {mode} {path}", data)


def pull(which, remote_dir, sub):
    """Copy a remote directory into results/<sub>/ through mask(); absent remote dir is not an error."""
    p = ssh(which, f"test -d {remote_dir} && tar -cf - -C {remote_dir} . || true")
    if not p.stdout:
        return
    with tarfile.open(fileobj=io.BytesIO(p.stdout)) as tf:
        for m in tf:
            if m.isfile():
                path = Path(m.name)
                if path.is_absolute() or ".." in path.parts:
                    raise RuntimeError("unsafe evidence path")
                write(str(Path(sub) / path), tf.extractfile(m).read())


def mark(name):
    d = read_json("session/instance-times.json", {})
    d[name] = stamp()
    write("session/instance-times.json", json.dumps(d, indent=1) + "\n")


def tid(n):
    return f"dens-{n:02d}"


def rid(kind, n=0, k=1):
    if kind in ("c0", "c0post"):
        return f"{PREFIX}-{kind}-r{k}"
    if kind == "smoke":
        return f"{PREFIX}-smoke-n{n:02d}"
    return f"{PREFIX}-n{n:02d}-{'idle' if kind == 'idle' else 'p025'}-r{k}"


# ------------------------------------------------------------------ plan, preflight

def planned_order(n_max=N_MAX):
    order = [("c0", 0, k) for k in (1, 2, 3)] + [("tenant-up", 1, 0), ("smoke", 1, 0)]
    for n in range(1, n_max + 1):
        if n > 1:
            order.append(("tenant-up", n, 0))
        order += [("idle", n, k) for k in (1, 2, 3)] + [("loaded", n, k) for k in (1, 2, 3)]
    order += [("teardown", 0, 0), ("quiet", 0, 0)] + [("c0post", 0, k) for k in (1, 2, 3)]
    return order


def cmd_plan(args):
    for step, n, k in planned_order(4):
        name = rid(step, n, k) if step in ("c0", "c0post", "smoke", "idle", "loaded") else f"{step} {tid(n) if n else ''}"
        if step in ("c0", "c0post", "smoke", "idle", "loaded"):
            assert analyze.parse_id(name), name
        print(name)
    print(f"... continues per N up to {N_MAX} until a stop rule (record 3.4); loaded cells stop at the first loaded fail")


def cmd_preflight(args):
    sha = record_commit()
    head = git("rev-parse", "HEAD")
    if sp.run(["git", "merge-base", "--is-ancestor", sha, head], cwd=REPO).returncode != 0:
        raise StopSession("the record commit is not an ancestor of HEAD")
    write("session/preflight-git.txt", f"record commit {sha}\nHEAD {head}\n")
    srv, gen = instance(SERVER), instance(GENERATOR)
    facts = {"server": {"id": SERVER, "state": srv["State"]["Name"], "type": srv["InstanceType"],
                        "az": srv["Placement"]["AvailabilityZone"], "private": srv.get("PrivateIpAddress"),
                        "root_volume": [b["Ebs"]["VolumeId"] for b in srv.get("BlockDeviceMappings", []) if "Ebs" in b]},
             "generator": {"id": GENERATOR, "state": gen["State"]["Name"], "type": gen["InstanceType"], "private": gen.get("PrivateIpAddress")}}
    assert srv.get("PrivateIpAddress") == SERVER_PRIV, "server private address changed"
    assert gen.get("PrivateIpAddress") == GEN_PRIV, "generator private address changed"
    assert gen["State"]["Name"] == "running", "generator VM is not running"
    if srv["State"]["Name"] != "stopped":
        raise StopSession(f"the dedicated host is {srv['State']['Name']}: another task may be using it; wait, never take it over")
    write("session/preflight-instances.json", json.dumps(facts, indent=1) + "\n")
    p = shell(GENERATOR, f'''for p in {HOLD} {LEGACY_HOLD}; do
  if sudo test -e "$p"; then echo "PRESENT $p"; sudo cat "$p"; else echo "ABSENT $p"; fi
done
date -u +%FT%TZ
df -Pm / | tail -1
for c in {' '.join(STACK_CONTAINERS.values())}; do docker inspect "$c" --format '{{{{.Name}}}} image={{{{.Config.Image}}}} id={{{{.Image}}}} revision={{{{index .Config.Labels "org.opencontainers.image.revision"}}}} status={{{{.State.Status}}}}' 2>&1; done
''')
    write("session/preflight-shared-vm.txt", p.stdout)
    write("session/preflight-cd.txt", cd_snapshot())
    write("session/preflight-runners.txt", runners())
    log(p.stdout.decode())


# ------------------------------------------------------------------ shared VM: hold, cd, runners

def hold_state():
    p = shell(GENERATOR, f'''for p in {HOLD} {LEGACY_HOLD}; do
  if sudo test -e "$p"; then echo "PRESENT $p"; sudo cat "$p"; else echo "ABSENT $p"; fi
done''')
    text = p.stdout.decode()
    present = [ln for ln in text.splitlines() if ln.startswith("PRESENT")]
    ours = f"task={TASK}" in text.splitlines()
    return text, present, ours


def hold_write():
    shell(GENERATOR, f'''sudo -u gha-runner sh -c 'umask 0027; printf "owner=density-worker\\ntask={TASK}\\nexpires=%s\\nnote=%s\\n" "$2" "$3" > "$1"' sh {HOLD} "$(date -u -d '+{HOLD_MINUTES} min' +%FT%TZ)" "tenant density measurement"''')


def cmd_hold_take(args):
    deadline = time.monotonic() + 30 * 60
    while True:
        text, present, ours = hold_state()
        if not present or (ours and len(present) == 1 and HOLD in present[0]):
            hold_write()
            break
        if time.monotonic() > deadline:
            raise StopSession("another task held the deploy hold for 30 minutes (never removed): " + text.replace("\n", " | "))
        log("hold held by another task; waiting 60 s")
        time.sleep(60)
    text, present, ours = hold_state()
    assert ours, "hold not ours after writing"
    write(f"session/hold-taken-{utcnow().strftime('%H%M%S')}.txt", f"taken {stamp()}\n{text}")
    log("hold taken as task " + TASK)


def hold_renew():
    text, present, ours = hold_state()
    if not ours:
        raise StopSession("the deploy hold is not ours any more: " + text.replace("\n", " | "))
    hold_write()


def cmd_hold_clear(args):
    p = shell(GENERATOR, f'''if sudo -u gha-runner grep -qx task={TASK} {HOLD} 2>/dev/null; then sudo -u gha-runner rm -f {HOLD}; echo removed-ours; else echo not-ours-or-absent; fi
sudo test ! -e {HOLD} && echo shared-hold-absent; sudo test ! -e {LEGACY_HOLD} && echo legacy-hold-absent''', check=False)
    write(f"session/hold-cleared-{utcnow().strftime('%H%M%S')}.txt", f"{stamp()}\n" + p.stdout.decode())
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
    return stamp() + "\n" + (p.stdout if p.returncode == 0 else "unavailable: " + mask(p.stderr))


def wait_no_cd(max_min=30):
    deadline = time.monotonic() + max_min * 60
    while True:
        snap = cd_snapshot()
        if snap.startswith("active=0"):
            return snap
        if time.monotonic() > deadline:
            raise StopSession("a cd.yml run stayed active for 30 minutes")
        log("cd.yml run active; waiting 60 s")
        time.sleep(60)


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
        write("cleanup/runner-resume.txt", f"{stamp()} no runner was paused by this session (no runner-paused.json units)\n")
        return
    units = " ".join(d["units"])
    p = shell(GENERATOR, f'for u in {units}; do sudo systemctl start "$u"; echo "$u is-active=$(systemctl is-active "$u")"; done')
    d.update(resumed=stamp(), after=p.stdout.decode())
    write("session/runner-paused.json", json.dumps(d, indent=1) + "\n")
    write("cleanup/runner-resume.txt", f"{stamp()}\n{p.stdout.decode()}")
    log(p.stdout.decode())


# ------------------------------------------------------------------ artifacts and setup

def cmd_fetch_artifacts(args):
    """Read-only on the shared VM, under the hold: the images its stack runs and its nakama.so."""
    text, present, ours = hold_state()
    if not ours:
        raise StopSession("fetch_artifacts needs our hold on the shared VM")
    ARTIFACTS.mkdir(parents=True, exist_ok=True)
    facts = {}
    for role, cname in STACK_CONTAINERS.items():
        out = ssh(GENERATOR, f"docker inspect {cname} --format '{{{{.Config.Image}}}}|{{{{.Image}}}}|"
                             f"{{{{index .Config.Labels \"org.opencontainers.image.revision\"}}}}|{{{{json .Mounts}}}}'").stdout.decode().strip()
        ref, image_id, revision, mounts = out.split("|", 3)
        facts[role] = {"container": cname, "ref": ref, "id": image_id, "revision": revision}
        if role == "nakama":
            if ref != NAKAMA_IMAGE:
                raise StopSession(f"the shared stack's Nakama is {ref}, not {NAKAMA_IMAGE}: its plugin cannot be reused (record 2.5)")
            src = next((m["Source"] for m in json.loads(mounts) if m.get("Destination") == "/nakama/data/modules"), None)
            if not src:
                raise StopSession("the shared stack's Nakama has no /nakama/data/modules mount")
            blob = ssh(GENERATOR, f"cat {src}/nakama.so").stdout
            (ARTIFACTS / "nakama.so").write_bytes(blob)
            facts[role]["plugin_sha256"] = hashlib.sha256(blob).hexdigest()
            facts[role]["plugin_bytes"] = len(blob)
            continue
        if ssh(GENERATOR, f"docker image inspect {ref} --format '{{{{.Id}}}}'").stdout.decode().strip() != image_id:
            raise StopSession(f"{ref} no longer resolves to the image {cname} runs: the stack changed, do not save a different image")
        layers = ssh(GENERATOR, f"docker image inspect {image_id} --format '{{{{json .RootFS.Layers}}}}'").stdout.strip()
        facts[role]["layers_sha256"] = hashlib.sha256(layers).hexdigest()
        tar_path = ARTIFACTS / f"{role}.tar"
        with tar_path.open("wb") as f:
            p = sp.run(SSH + [host(GENERATOR), f"docker save {ref}"], stdout=f, stderr=sp.PIPE)
        if p.returncode:
            raise RuntimeError("docker save failed: " + mask(p.stderr.decode(errors="replace")[-1000:]))
        facts[role]["tar_sha256"] = hashlib.sha256(tar_path.read_bytes()).hexdigest()
        facts[role]["tar_bytes"] = tar_path.stat().st_size
    write("session/artifacts.json", json.dumps({"at": stamp(), **facts}, indent=1) + "\n")
    log(json.dumps(facts, indent=1))


def cmd_gen_setup(args):
    sha = record_commit()
    with tempfile.TemporaryDirectory() as d:
        src = Path(d) / "src"
        src.mkdir()
        arch = sp.run(["git", "archive", sha, "backend/loadtest", "backend/shared"], cwd=REPO, capture_output=True, check=True).stdout
        with tarfile.open(fileobj=io.BytesIO(arch)) as tf:
            tf.extractall(src, filter="data")
        env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="amd64")
        out = Path(d) / "loadtest"
        sp.run(["go", "build", "-trimpath", "-o", str(out), "./cmd/loadtest"], cwd=src / "backend" / "loadtest", env=env, check=True)
        blob = out.read_bytes()
        ver = sp.run(["go", "version", "-m", str(out)], capture_output=True, text=True).stdout
    write("session/generator-build.txt", f"commit {sha}\nsha256 {hashlib.sha256(blob).hexdigest()}\n{ver}")
    put(GENERATOR, f"{REMOTE}/loadtest", blob, "700")
    for n in ("gen-arm.sh", "latency-probe.py"):
        put(GENERATOR, f"{REMOTE}/{n}", (HERE / n).read_bytes(), "700")
    ssh(GENERATOR, f"umask 077; mkdir -p {REMOTE}/env {REMOTE}/runs; : > {REMOTE}/tenants.tsv")
    log("generator ready")


def ssh_reachable(which, tries=6):
    for _ in range(tries):
        if ssh(which, "true", check=False, timeout=60).returncode == 0:
            return True
        time.sleep(5)
    return False


def cmd_start_server(args):
    state = instance(SERVER)["State"]["Name"]
    if state != "stopped":
        raise StopSession(f"dedicated host is {state}, expected stopped (start only a stopped host)")
    mark("start_requested")
    aws("ec2", "start-instances", "--instance-ids", SERVER)
    aws_raw("ec2", "wait", "instance-running", "--instance-ids", SERVER)
    mark("running")
    aws_raw("ec2", "wait", "instance-status-ok", "--instance-ids", SERVER)
    mark("status_ok")
    i = instance(SERVER)
    assert i.get("PrivateIpAddress") == SERVER_PRIV, "private address changed after start"
    write("session/server-instance-after-start.json", json.dumps({k: i.get(k) for k in ("InstanceId", "InstanceType", "LaunchTime", "State", "Placement")}, indent=1, default=str) + "\n")
    _HOSTS.pop(SERVER, None)
    if not ssh_reachable(SERVER):
        ssh_open()
        if not ssh_reachable(SERVER, 12):
            raise StopSession("ssh to the dedicated host is not reachable")
    log("dedicated host running and reachable")


def ssh_open():
    """Temporary SSH /32 for this workstation, stored by rule id only (the address is never written)."""
    import urllib.request
    ip = urllib.request.urlopen("https://checkip.amazonaws.com", timeout=10).read().decode().strip()
    perms = [dict(IpProtocol="tcp", FromPort=22, ToPort=22, IpRanges=[dict(CidrIp=ip + "/32", Description=SG_DESC + " ssh")])]
    r = aws("ec2", "authorize-security-group-ingress", "--group-id", SG, "--ip-permissions", json.dumps(perms))
    ids = [x["SecurityGroupRuleId"] for x in r["SecurityGroupRules"]]
    write("session/ssh-rule.json", json.dumps({"group": SG, "rule_ids": ids, "opened": stamp()}, indent=1) + "\n")
    log(f"opened temporary SSH rule {ids}")


def ssh_close():
    d = read_json("session/ssh-rule.json", None)
    if not d or d.get("closed"):
        return "no session SSH rule"
    aws("ec2", "revoke-security-group-ingress", "--group-id", d["group"], "--security-group-rule-ids", *d["rule_ids"])
    d["closed"] = stamp()
    write("session/ssh-rule.json", json.dumps(d, indent=1) + "\n")
    return f"revoked {d['rule_ids']}"


def cmd_server_setup(args):
    put(SERVER, f"{REMOTE}/image-tools.py", (HERE / "image-tools.py").read_bytes())
    put(SERVER, f"{REMOTE}/server-arm.sh", (HERE / "server-arm.sh").read_bytes())
    put(SERVER, f"{REMOTE}/host-sampler.py", (HERE / "host-sampler.py").read_bytes())
    p = ssh(SERVER, f"bash {REMOTE}/server-arm.sh setup", timeout=3600)
    write("session/server-setup.txt", p.stdout)
    # the session's checkout: backend/deploy at the record commit, plus the shared stack's plugin
    arch = sp.run(["git", "archive", record_commit(), "backend/deploy"], cwd=REPO, capture_output=True, check=True).stdout
    ssh(SERVER, f"rm -rf {REMOTE}/src && mkdir -p {REMOTE}/src && tar -xf - -C {REMOTE}/src", arch)
    put(SERVER, f"{REMOTE}/src/backend/deploy/modules/nakama.so", (ARTIFACTS / "nakama.so").read_bytes(), "644")
    loads = {}
    for role, tag in TARGET_TAGS.items():
        with (ARTIFACTS / f"{role}.tar").open("rb") as f:
            p = sp.run(SSH + [host(SERVER), f"python3 {REMOTE}/image-tools.py import {REMOTE} docker load"],
                       stdin=f, capture_output=True)
        if p.returncode:
            raise RuntimeError("docker load failed: " + mask(p.stderr.decode(errors="replace")[-1000:]))
        ref = read_json("session/artifacts.json", {})[role]["ref"]
        if ref != tag:
            ssh(SERVER, f"python3 {REMOTE}/image-tools.py import {REMOTE} docker tag {ref} {tag}")
        layers = ssh(SERVER, f"docker image inspect {tag} --format '{{{{json .RootFS.Layers}}}}'").stdout.strip()
        loads[role] = {"loaded": p.stdout.decode().strip(), "tag": tag,
                       "layers_match": hashlib.sha256(layers).hexdigest() == read_json("session/artifacts.json", {})[role]["layers_sha256"]}
        if not loads[role]["layers_match"]:
            raise StopSession(f"{role}: loaded image layers differ from the shared VM's image")
    for img in THIRD_PARTY:
        ssh(SERVER, f"python3 {REMOTE}/image-tools.py import {REMOTE} docker pull -q {img}", timeout=1200)
    write("session/image-transfers.json", json.dumps(loads, indent=1) + "\n")
    p = ssh(SERVER, f"bash {REMOTE}/server-arm.sh images-check")
    write("session/images-check.txt", p.stdout)
    ssh(SERVER, f"bash {REMOTE}/server-arm.sh facts {REMOTE}/facts")
    pull(SERVER, f"{REMOTE}/facts", "session/server-facts")
    avail = analyze.disk_avail_mib(p.stdout.decode().split("nakama.so", 1)[-1])
    if avail is not None and avail < 1536:
        raise StopSession(f"root filesystem has {avail:.0f} MiB free after images; the record needs 1.5 GiB before N=1 "
                          "(no volume resize is authorised; the run lead decides about images this session did not add)")
    log(f"server ready; root free {avail} MiB")


def cmd_net_open(args):
    cidr = GEN_PRIV + "/32"
    assert instance(GENERATOR)["PrivateIpAddress"] + "/32" == cidr
    perms = [dict(IpProtocol=proto, FromPort=PORT_RANGE[0], ToPort=PORT_RANGE[1], IpRanges=[dict(CidrIp=cidr, Description=SG_DESC)])
             for proto in ("udp", "tcp")]
    before = aws("ec2", "describe-security-group-rules", "--filters", f"Name=group-id,Values={SG}")["SecurityGroupRules"]
    r = aws("ec2", "authorize-security-group-ingress", "--group-id", SG, "--ip-permissions", json.dumps(perms))
    ids = [x["SecurityGroupRuleId"] for x in r["SecurityGroupRules"]]
    write("session/security-rules.json", json.dumps({"group": SG, "rule_ids": ids, "description": SG_DESC, "source": cidr,
                                                     "ports": list(PORT_RANGE), "opened": stamp(), "rules_before": len(before)}, indent=1) + "\n")
    log(f"opened {ids} (UDP and TCP {PORT_RANGE[0]}-{PORT_RANGE[1]} from the generator /32 only)")


def cmd_net_close(args):
    d = read_json("session/security-rules.json", None)
    if not d or d.get("closed"):
        log("no open session rule")
        return
    aws("ec2", "revoke-security-group-ingress", "--group-id", d["group"], "--security-group-rule-ids", *d["rule_ids"])
    now = aws("ec2", "describe-security-group-rules", "--filters", f"Name=group-id,Values={d['group']}")["SecurityGroupRules"]
    assert not [x for x in now if x["SecurityGroupRuleId"] in d["rule_ids"]], "temporary rules still present"
    d.update(closed=stamp(), rules_after=len(now), remaining_matching=0)
    write("session/security-rules.json", json.dumps(d, indent=1) + "\n")
    log(f"revoked {d['rule_ids']}")


# ------------------------------------------------------------------ tenants and runs

def check_time_cap():
    p = results_dir() / "session" / "timed-start.txt"
    if not p.exists():
        write("session/timed-start.txt", stamp() + "\n")
        return
    t0 = analyze.ts(p.read_text().strip())
    if (utcnow() - t0).total_seconds() > TIMED_PHASE_CAP_S:
        raise StopSession("timed phase reached 4 hours")


def tenant_up(n):
    t = tid(n)
    p = ssh(SERVER, f"bash {REMOTE}/server-arm.sh tenant-up {t}", check=False, timeout=900)
    pull(SERVER, f"{REMOTE}/tenants/{t}", f"tenants/{t}")
    append_log({"step": "tenant-up", "tenant": t, "exit": p.returncode, "out": p.stdout.decode(errors="replace")[-600:]})
    if p.returncode:
        return False, f"{t}: tenant-up exit {p.returncode}: {p.stdout.decode(errors='replace')[-300:]}"
    cfg = json.loads((results_dir() / "tenants" / t / "status-config.json").read_text() or "{}")
    if cfg.get("sealed_required") is not True or cfg.get("sim_critical_hz") != 60:
        raise StopSession(f"{t}: /status does not show the Starter shape as provisioned (sealed, 60 Hz): {cfg}")
    ports = ssh(SERVER, f"bash {REMOTE}/server-arm.sh ports {t}").stdout.decode().split()
    if len(ports) != 5 or not all(x.isdigit() for x in ports[1:]):
        raise StopSession(f"{t}: cannot read the tenant's port block")
    tenants = read_json("session/tenants.json", {})
    tenants[t] = {"gateway_tcp": int(ports[1]), "game_udp": int(ports[2]), "gameserver_metrics": int(ports[3]), "nakama_http": int(ports[4])}
    write("session/tenants.json", json.dumps(tenants, indent=1) + "\n")
    sec = ssh(SERVER, f"bash {REMOTE}/server-arm.sh secrets {t}").stdout.decode()
    vals = dict(line.split("=", 1) for line in sec.splitlines() if "=" in line)
    if not re.fullmatch(r"[0-9a-f]{64}", vals.get("JOIN_TOKEN_SECRET", "")) or not re.fullmatch(r"[0-9a-f]{64}", vals.get("TRANSPORT_KEY", "")):
        raise StopSession(f"{t}: tenant secrets not in the provisioned form")
    jwt = secrets.token_hex(32)       # loadtest refuses to start without it; nothing reads it with -join direct
    SEEN_SECRETS.update({vals["JOIN_TOKEN_SECRET"], vals["TRANSPORT_KEY"], jwt})
    put(GENERATOR, f"{REMOTE}/env/{t}.env",
        f"JOIN_TOKEN_SECRET={vals['JOIN_TOKEN_SECRET']}\nTRANSPORT_KEY={vals['TRANSPORT_KEY']}\nJWT_SECRET={jwt}\n", "600")
    ssh(GENERATOR, f"echo '{t} {ports[1]} {ports[2]} {ports[4]}' >> {REMOTE}/tenants.tsv")
    return True, ""


def tenants_up_list(n):
    return [tid(i) for i in range(1, n + 1)]


def run_one(run, n, players, seconds):
    """One run: clean-start check and samplers on the host, generator, stop, pull, analyse."""
    check_time_cap()
    hold_renew()
    cd_before = wait_no_cd()
    rn_before = runners()
    ids = tenants_up_list(n)
    p = ssh(SERVER, f"bash {REMOTE}/server-arm.sh run-start {run} {' '.join(ids)}", check=False, timeout=900)
    time.sleep(RUN_SETTLE_S)
    g = ssh(GENERATOR, f"GS_HOST={SERVER_PRIV} bash {REMOTE}/gen-arm.sh {run} {players} {seconds} {' '.join(ids)}",
            check=False, timeout=600)
    ssh(SERVER, f"bash {REMOTE}/server-arm.sh run-stop {run}", check=False)
    pull(SERVER, f"{REMOTE}/runs/{run}", f"server/{run}")
    pull(GENERATOR, f"{REMOTE}/runs/{run}", f"generator/{run}")
    write(f"generator/{run}/cd-before.txt", cd_before)
    write(f"generator/{run}/cd-after.txt", cd_snapshot())
    write(f"generator/{run}/runners-before.txt", rn_before)
    write(f"generator/{run}/runners-after.txt", runners())
    ssh(SERVER, f"rm -rf {REMOTE}/runs/{run}", check=False)
    ssh(GENERATOR, f"rm -rf {REMOTE}/runs/{run}", check=False)
    o = analyze.load_run(results_dir(), run)
    append_log({"step": "run", "run": run, "n": n, "players": players, "start_exit": p.returncode, "gen_exit": g.returncode,
                "valid": o.get("valid"), "invalid": o.get("invalid_reasons"), "stop": o.get("stop_reasons")})
    log(f"{run}: valid={o.get('valid')} stop={o.get('stop_kinds')} invalid={o.get('invalid_reasons')}")
    return o


def run_cell(mode, n, state):
    """Three repeats; an INVALID run is repeated once with the next k; a stop-rule run ends the cell."""
    players, seconds = (0, IDLE_SECONDS) if mode == "idle" else (PLAYERS, LOADED_SECONDS)
    k, valid, invalid_streak = 1, 0, 0
    while valid < 3:
        o = run_one(rid(mode, n, k), n, players, seconds)
        k += 1
        if o.get("stop_reasons"):
            return o["stop_kinds"]
        if o["valid"]:
            valid += 1
            invalid_streak = 0
            continue
        invalid_streak += 1
        if invalid_streak >= 2:
            if mode == "loaded" and o.get("generator_bound"):
                state["loaded_note"] = f"generator-bound at N={n}: loaded max N is a lower bound (record 3.4)"
                return ["generator"]
            raise StopSession(f"second INVALID in cell {mode} N={n}: {o['invalid_reasons']}")
    return []


def cmd_cells(args):
    state = {"loaded_active": True, "idle_active": True}
    stops = read_json("session/tenant-start-stops.json", {})
    for k in (1, 2, 3):
        run_one(rid("c0", 0, k), 0, 0, IDLE_SECONDS)
    ok, why = tenant_up(1)
    if not ok:
        raise StopSession("tenant 1 did not start: " + why)
    smoke = rid("smoke", 1)
    run_one(smoke, 1, 5, 15)
    r = json.loads((results_dir() / "generator" / smoke / tid(1) / "result.json").read_text() or "{}")
    c = r.get("client", {})
    if not (c.get("players_joined") == 5 and c.get("players_failed") == 0 and c.get("sealed_binding_verified") == 5):
        raise StopSession(f"smoke failed: {c.get('players_joined')} joined, {c.get('players_failed')} failed, "
                          f"{c.get('sealed_binding_verified')} sealed with binding")
    for n in range(1, N_MAX + 1):
        if n > 1:
            ok, why = tenant_up(n)
            if not ok:
                for mode in ("idle", "loaded"):
                    if state[f"{mode}_active"]:
                        stops[f"{mode}-{n}"] = [["tenant-start", why]]
                write("session/tenant-start-stops.json", json.dumps(stops, indent=1) + "\n")
                raise StopSession(why)
        time.sleep(TENANT_SETTLE_S)
        kinds = run_cell("idle", n, state)
        if kinds:
            state["idle_active"] = False
            if analyze.SESSION_STOPS & set(kinds):
                raise StopSession(f"session stop at idle N={n}: {kinds}")
            log(f"idle cell N={n} failed ({kinds}): idle bound found, loaded series ends with it")
            break
        if state["loaded_active"]:
            kinds = run_cell("loaded", n, state)
            if kinds:
                state["loaded_active"] = False
                if analyze.SESSION_STOPS & set(kinds):
                    raise StopSession(f"session stop at loaded N={n}: {kinds}")
                log(f"loaded cell N={n} failed ({kinds}); idle series continues")
        write("session/cells-state.json", json.dumps({"n": n, **state}, indent=1) + "\n")
    write("session/cells-state.json", json.dumps({"finished": stamp(), **state}, indent=1) + "\n")


def cmd_teardown(args):
    p = ssh(SERVER, f"bash {REMOTE}/server-arm.sh teardown", check=False, timeout=1800)
    pull(SERVER, f"{REMOTE}/teardown", "teardown")
    write("teardown/exit.txt", f"{stamp()} exit={p.returncode}\n{p.stdout.decode(errors='replace')[-2000:]}")
    if p.returncode:
        raise RuntimeError("teardown incomplete: read teardown/verify.txt")
    log("teardown verified: no test tenant container, volume, network or registry row left")


def post_controls():
    log(f"quiet gap {QUIET_GAP_S} s before the post controls")
    time.sleep(QUIET_GAP_S)
    for k in (1, 2, 3):
        run_one(rid("c0post", 0, k), 0, 0, IDLE_SECONDS)


# ------------------------------------------------------------------ cleanup, audit

def step(name, fn, out):
    try:
        res = fn()
        out.append(f"OK   {name}: {res if res is not None else ''}")
    except Exception as e:  # cleanup continues; every failure is written down
        out.append(f"FAIL {name}: {mask(str(e))[:500]}")


def cmd_cleanup(args):
    out = [f"cleanup started {stamp()}"]
    srv_state = instance(SERVER)["State"]["Name"]
    if srv_state == "running":
        if not (results_dir() / "teardown" / "verify.txt").exists():
            step("teardown", lambda: cmd_teardown(None), out)
        def server_cleanup():
            p = ssh(SERVER, f"bash {REMOTE}/server-arm.sh cleanup", check=False, timeout=900)
            write("cleanup/server-cleanup.txt", p.stdout + p.stderr)
            if p.returncode:
                raise RuntimeError(f"server cleanup exit {p.returncode}; see cleanup/server-cleanup.txt")
            return p.stdout.decode()[-800:]
        step("server cleanup", server_cleanup, out)
    else:
        out.append(f"--   server is {srv_state}: no server-side step")
    step("generator: shred env files, remove session directory",
         lambda: shell(GENERATOR, f'''if [ -d {REMOTE}/env ]; then find {REMOTE}/env -type f -exec shred -u {{}} +; fi
rm -rf {REMOTE}; test ! -e {REMOTE} && echo removed''').stdout.decode().strip(), out)
    step("security group rules", lambda: cmd_net_close(None), out)
    step("ssh rule", ssh_close, out)
    step("hold", lambda: cmd_hold_clear(None), out)
    step("runners", lambda: cmd_runner_resume(None), out)

    def stop_server():
        if instance(SERVER)["State"]["Name"] in ("stopped", "stopping"):
            aws_raw("ec2", "wait", "instance-stopped", "--instance-ids", SERVER)
            return "already stopped"
        mark("stop_requested")
        aws("ec2", "stop-instances", "--instance-ids", SERVER)
        aws_raw("ec2", "wait", "instance-stopped", "--instance-ids", SERVER)
        mark("stopped")
        return "stopped"
    step("stop dedicated host", stop_server, out)
    step("workstation artifacts", lambda: (shutil.rmtree(ARTIFACTS, ignore_errors=True), "removed" if not ARTIFACTS.exists() else "LEFT")[1], out)
    i = instance(SERVER)
    rules = aws("ec2", "describe-security-group-rules", "--filters", f"Name=group-id,Values={SG}")["SecurityGroupRules"]
    left = [r["SecurityGroupRuleId"] for r in rules if (r.get("Description") or "").startswith(SG_DESC)]
    hold_text, present, ours = hold_state()
    verify = {"server_state": i["State"]["Name"], "state_reason": i.get("StateTransitionReason"),
              "session_sg_rules_left": left, "hold_ours": ours, "holds_present": present,
              "runners": runners(), "at": stamp()}
    write("cleanup/verify.json", json.dumps(verify, indent=1) + "\n")
    out.append("verify " + json.dumps(verify))
    write("cleanup/cleanup.txt", "\n".join(out) + "\n")
    log("\n".join(out))
    cmd_audit(None)


SECRET_ASSIGN = re.compile(r"\b[A-Z0-9_]*(SECRET|PASSWORD|_KEY|TOKEN)[A-Z0-9_]*=(?!<random>|<reused>|<secret>|$)\S{8,}")


def cmd_audit(args):
    findings = []
    for p in sorted(results_dir().rglob("*")):
        if not p.is_file():
            continue
        text = p.read_text(encoding="utf-8", errors="replace")
        rel = p.relative_to(results_dir())
        for m in _IPV4.finditer(text):
            if _mask_ip(m) == "<addr>":
                findings.append(f"{rel}: public-looking IPv4")
        for m in SECRET_ASSIGN.finditer(text):
            findings.append(f"{rel}: secret-like assignment {m.group(0).split('=')[0]}")
        for s in SEEN_SECRETS:
            if s in text:
                findings.append(f"{rel}: a session secret value")
    write("session/audit.txt", f"{stamp()} findings={len(findings)}\n" + "\n".join(findings) + "\n")
    log(f"audit: {len(findings)} findings")
    if findings:
        raise RuntimeError("audit found possible leaks: read session/audit.txt before committing")


def cmd_analyze(args):
    p = sp.run([sys.executable, str(HERE / "analyze.py"), str(results_dir()), "--json", str(results_dir() / "summary.json")],
               capture_output=True, text=True)
    write("analysis.md", p.stdout + (p.stderr or ""))
    print(p.stdout)


def cmd_status(args):
    print(json.dumps({"server": instance(SERVER)["State"]["Name"], "generator": instance(GENERATOR)["State"]["Name"],
                      "hold": hold_state()[0], "rules": read_json("session/security-rules.json", {})}, indent=1))


COMMANDS = {n[4:]: f for n, f in list(globals().items()) if n.startswith("cmd_")}

if __name__ == "__main__":
    if len(sys.argv) < 2 or sys.argv[1] not in COMMANDS:
        print(__doc__)
        sys.exit(2)
    try:
        COMMANDS[sys.argv[1]](sys.argv[2:])
    except StopSession as e:
        log(f"STOP: {e}")
        sys.exit(3)
