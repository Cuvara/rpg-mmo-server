#!/usr/bin/env python3
"""Session 2 controller; registered rules are in the adjacent record, sections 1-3/5.

AWS/SSH and secret transfer follow the 2026-12-17 density controller. All
evidence is append-only and passes through the session-1 identifier mask.
"""
import ast
import datetime as dt
import hashlib
import io
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import subprocess as sp
import sys
import tarfile
import tempfile
import time

import preflight as p

HERE, REPO = p.HERE, p.REPO
RESULTS = REPO / "backend/loadtest/results/2026-12-21-q2co-1de99ba"
p.RESULTS = RESULTS
SOURCE = "1de99ba5"
BASE = "/home/ubuntu/q2co-session2-1de99ba"
TASK = "q2-cohost-load"
HOLD = "/var/lib/rpg-deploy-control/deploy-hold"
LEGACY = "/home/gha-runner/deploy-hold"
GH_REPO = "Cuvara/rpg-mmo-server"
def ssh_args():
    key = os.environ.get("RPG_VM_SSH_KEY")
    if not key:
        raise RuntimeError("RPG_VM_SSH_KEY is required; set it to the SSH private key path")
    p.KNOWN.add(key)
    return ["ssh", "-i", key, "-o", "BatchMode=yes",
            "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=20",
            "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=4"]


def operator_cidr():
    raw = os.environ.get("Q2CO_OPERATOR_CIDR")
    if not raw:
        raise RuntimeError("Q2CO_OPERATOR_CIDR is required; set it to the operator IPv4 CIDR")
    try:
        network = ipaddress.ip_network(raw, strict=False)
    except ValueError as exc:
        raise RuntimeError("Q2CO_OPERATOR_CIDR must be a valid IPv4 CIDR") from exc
    if network.version != 4:
        raise RuntimeError("Q2CO_OPERATOR_CIDR must be an IPv4 CIDR")
    p.KNOWN.add(str(network.network_address))
    return str(network)


class Blocked(RuntimeError):
    pass


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def write(rel, value):
    p.write(rel, value)


def run(argv, timeout=120, **kwargs):
    return sp.run(argv, capture_output=True, timeout=timeout, **kwargs)


def require(condition, reason):
    if not condition:
        raise Blocked(reason)


def safe_error(error):
    return p.mask(str(error))


class Session:
    def __init__(self):
        self.rules = []
        self.started_generator = False
        self.hold_owned = False
        self.remote_created = False
        self.tenant_attempted = False
        self.generator_dir_created = False
        self.cleanup_errors = []
        self.server = self.generator = None
        self.facts = None
        self.events = []

    def event(self, event, **data):
        row = {"at": now(), "event": event, **data}
        self.events.append(row)
        print(p.mask(json.dumps(row)), flush=True)
        # Each event has its own file so a crash cannot erase an earlier ledger.
        write(f"session/events/{len(self.events):03d}-{event}.json", row)

    def discover(self):
        tree = ast.parse((HERE.parent / "2026-12-17-tenant-density/control.py").read_text())
        server_id = next(ast.literal_eval(n.value) for n in tree.body if isinstance(n, ast.Assign)
                         and any(isinstance(t, ast.Name) and t.id == "GENERATOR" for t in n.targets))
        self.server = p.aws("ec2", "describe-instances", "--instance-ids", server_id)["Reservations"][0]["Instances"][0]
        rows = p.aws("ec2", "describe-instances", "--filters", "Name=tag:Name,Values=rpg-mmo-loadgen-i1")
        candidates = [i for r in rows["Reservations"] for i in r["Instances"] if i["State"]["Name"] != "terminated"]
        require(len(candidates) == 1, "F11 generator: expected one named instance")
        self.generator = candidates[0]
        for instance in (self.server, self.generator):
            for key in ("PublicIpAddress", "PrivateIpAddress", "PublicDnsName", "PrivateDnsName", "InstanceId"):
                if instance.get(key):
                    p.KNOWN.add(instance[key])
        write("session/instances.json", {"at": now(), "server_type": self.server["InstanceType"],
            "generator_type": self.generator["InstanceType"], "server_state": self.server["State"]["Name"],
            "generator_state": self.generator["State"]["Name"],
            "same_vpc": self.server["VpcId"] == self.generator["VpcId"],
            "same_az": self.server["Placement"]["AvailabilityZone"] == self.generator["Placement"]["AvailabilityZone"]})

    def ssh(self, instance, command, data=None, check=True, timeout=180):
        proc = run(ssh_args() + ["ubuntu@" + instance["PublicIpAddress"], command], input=data, timeout=timeout)
        if check and proc.returncode:
            raise Blocked(f"remote exit {proc.returncode}: " + safe_error(proc.stderr.decode(errors="replace")[-2500:]
                + proc.stdout.decode(errors="replace")[-2500:]))
        return proc

    def shell(self, instance, script, **kwargs):
        return self.ssh(instance, "bash -se", script.encode(), **kwargs)

    def remote(self, action, *args, check=True, timeout=300):
        return self.ssh(self.server, " ".join(shlex.quote(x) for x in
            ["python3", BASE + "/remote.py", action, *map(str, args)]), check=check, timeout=timeout)

    def add_rule(self, instance, protocol, port, cidr, kind):
        group = instance["SecurityGroups"][0]["GroupId"]
        permission = [{"IpProtocol": protocol, "FromPort": port, "ToPort": port,
            "IpRanges": [{"CidrIp": cidr, "Description": "temp q2co 2026-12-21"}]}]
        reply = p.aws("ec2", "authorize-security-group-ingress", "--group-id", group,
                      "--ip-permissions", json.dumps(permission))
        for rule in reply["SecurityGroupRules"]:
            self.rules.append((group, rule["SecurityGroupRuleId"]))
        self.event("rule-added", kind=kind, protocol=protocol, port=port,
                   rule_ids=[r["SecurityGroupRuleId"] for r in reply["SecurityGroupRules"]])

    def access(self, instance, kind):
        proc = self.ssh(instance, "true", check=False, timeout=30)
        if proc.returncode == 0:
            return
        self.add_rule(instance, "tcp", 22, operator_cidr(), kind + "-ssh")
        self.ssh(instance, "true", timeout=30)

    def cd(self, label):
        proc = run(["gh", "run", "list", "--repo", GH_REPO, "--workflow", "cd.yml", "--limit", "100",
                    "--json", "databaseId,status,conclusion,createdAt,updatedAt"])
        require(proc.returncode == 0, "F3 cd: cannot read workflow state")
        rows = json.loads(proc.stdout)
        write(f"session/cd-{label}.json", {"at": now(), "runs": rows})
        return [r for r in rows if r["status"] != "completed"]

    def vm_facts(self, label):
        proc = self.ssh(self.server, "python3 -", (HERE / "preflight-vm.py").read_bytes())
        facts = json.loads(proc.stdout)
        write(f"session/vm-{label}.json", facts)
        return facts

    def preflight(self):
        require(run(["git", "branch", "--show-current"]).stdout.decode().strip() ==
                "test/measure/q2-cohost-load-cohost-load", "wrong branch")
        require(run(["git", "rev-parse", SOURCE]).returncode == 0, "amendment not committed")
        write("session/source.json", {"at": now(), "source_commit": run(["git", "rev-parse", SOURCE]).stdout.decode().strip(),
            "original_registration": run(["git", "log", "-1", "--diff-filter=A", "--format=%H", "--", p.RECORD]).stdout.decode().strip()})
        self.discover()
        require(self.server["State"]["Name"] == "running", "server not running")
        require(self.server["VpcId"] == self.generator["VpcId"] and
            self.server["Placement"]["AvailabilityZone"] == self.generator["Placement"]["AvailabilityZone"], "F11 generator: VPC/AZ mismatch")
        self.access(self.server, "server")
        deadline = time.monotonic() + 1800
        attempt = 0
        while True:
            attempt += 1
            cd_active = self.cd(f"preflight-{attempt}")
            facts = self.vm_facts(f"preflight-{attempt}")
            holds = [k for k, v in facts["holds"].items() if v["present"]]
            if not cd_active and not holds:
                break
            require(time.monotonic() < deadline, "F3 hold/cd: occupied for 30 minutes")
            self.event("preflight-wait", hold_paths=holds, active_cd=len(cd_active))
            time.sleep(30)
        self.facts = facts
        meta = [c for c in facts["containers"] if c["project"] == "rpg-mmo-meta"]
        require(meta, "F4 meta-unhealthy: no containers")
        for c in meta:
            one_shot = c["service"] in ("postgres-game-roles", "minio-buckets")
            healthy = c["status"] == "running" and c["health"] in (None, "healthy")
            if one_shot:
                healthy = c["status"] == "exited" and c["exit_code"] == 0
            require(healthy and c["restart_count"] == 0 and not c["oom_killed"], "F4 meta-unhealthy: " + c["service"])
        events = facts["meta_events_last_hour"]
        require(events["exit"] == 0 and not any(e["action"] in ("die", "restart", "oom", "destroy") for e in events["events"]),
                "F4 meta-unhealthy: recent event")
        for service, tag in (("gameserver", "rpg-mmo/gameserver-dotnet:dev"), ("gateway", "rpg-mmo/gateway:dev")):
            dev = [c for c in facts["containers"] if c["name"] == "rpg-" + service]
            require(len(dev) == 1 and facts["images"][tag]["present"] and dev[0]["image_id"] == facts["images"][tag]["id"], "F5 image: " + service)
        require(all(i["present"] for i in facts["images"].values()), "F5 image: missing required tag")
        require(facts["memory_kib"]["MemAvailable"] >= 1500*1024, "F7 memory")
        require(facts["disk"]["available_bytes"] >= 1.5*1024**3, "F8 disk")
        require("ActiveState=active" in facts["burn_in_timer"]["stdout"], "burn-in timer inactive")
        require(all(facts["tools"].values()), "F10 tooling")
        require(all(not v["stdout"].strip() for v in facts["tenant_objects"].values()), "F2 id-in-use: Docker objects")
        deadline = time.monotonic() + 1800
        while self.generator["State"]["Name"] != "stopped":
            require(time.monotonic() < deadline, "F11 generator: occupied for 30 minutes")
            self.event("generator-wait", state=self.generator["State"]["Name"])
            time.sleep(30)
            self.generator = p.aws("ec2", "describe-instances", "--instance-ids", self.generator["InstanceId"])["Reservations"][0]["Instances"][0]
        self.event("preflight-passed", conditions="F3,F4(A1),F5,F7,F8,partial F10/F11", meta_containers=len(meta))

    def hold(self, action, label):
        script = '''import datetime,json,os,pathlib,sys
action=sys.argv[1]
current=pathlib.Path(sys.argv[2]); legacy=pathlib.Path(sys.argv[3]); task=sys.argv[4]
if legacy.exists(): raise RuntimeError("legacy deploy hold appeared; never removed")
before=current.read_text() if current.exists() else None
ours=before is not None and ("task="+task) in before.splitlines()
if action=="take":
    if before is not None: raise RuntimeError("deploy hold occupied; never overwritten")
elif action=="renew":
    if not ours: raise RuntimeError("deploy hold lost; never overwritten")
elif action=="clear":
    if before is not None and not ours: raise RuntimeError("deploy hold belongs to another task; never removed")
    if ours: current.unlink()
    print(json.dumps({"at":datetime.datetime.now(datetime.timezone.utc).isoformat(),"action":action,"before":before,"current_absent":not current.exists(),"legacy_absent":not legacy.exists()})); sys.exit()
expiry=datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(minutes=20)
content="owner=cohost-load\\ntask="+task+"\\nexpires="+expiry.strftime("%Y-%m-%dT%H:%M:%SZ")+"\\nnote=registered session 2\\n"
flags=os.O_WRONLY|os.O_CREAT|(os.O_EXCL if action=="take" else os.O_TRUNC)
with os.fdopen(os.open(current,flags,0o640),"w") as f: f.write(content)
print(json.dumps({"at":datetime.datetime.now(datetime.timezone.utc).isoformat(),"action":action,"before":before,"after":current.read_text(),"legacy_absent":not legacy.exists()}))
'''
        proc = self.ssh(self.server, " ".join(map(shlex.quote,
            ["sudo", "-n", "-u", "gha-runner", "python3", "-", action, HOLD, LEGACY, TASK])), script.encode())
        write("session/hold-" + label + ".json", json.loads(proc.stdout))
        self.hold_owned = action != "clear"

    def put(self, instance, name, blob, mode="700"):
        path = BASE + "/" + name
        self.ssh(instance, f"umask 077; cat > {shlex.quote(path)}; chmod {mode} {shlex.quote(path)}", blob)

    def check_clock(self, instance, label):
        text = self.ssh(instance, "chronyc tracking").stdout.decode()
        write("session/chrony-" + label + ".txt", text)
        match = re.search(r"System time\s*:\s*([0-9.]+)", text)
        require("Leap status     : Normal" in text and match is not None and float(match[1]) < 0.2, "F11 clock: unsynchronised or offset >= 0.2s")

    def build(self):
        with tempfile.TemporaryDirectory(prefix="q2co-build-") as temporary:
            root = Path(temporary)
            archive = run(["git", "archive", SOURCE, "backend/loadtest", "backend/shared"])
            require(archive.returncode == 0, "F11 generator: source archive failed")
            with tarfile.open(fileobj=io.BytesIO(archive.stdout)) as tf:
                tf.extractall(root, filter="data")
            env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="amd64")
            binary = root / "loadtest"
            built = run(["go", "build", "-trimpath", "-o", str(binary), "./cmd/loadtest"],
                cwd=root / "backend/loadtest", env=env, timeout=600)
            write("session/build.json", {"at": now(), "source": SOURCE, "exit": built.returncode,
                "stdout": built.stdout.decode(errors="replace"), "stderr": built.stderr.decode(errors="replace")})
            require(built.returncode == 0, "F11 generator: cross build failed")
            blob = binary.read_bytes()
            version = run(["go", "version", "-m", str(binary)]).stdout.decode()
            version = version.replace(str(binary), "<temporary-build>/loadtest")
            write("session/generator-build.json", {"at": now(), "sha256": hashlib.sha256(blob).hexdigest(),
                "bytes": len(blob), "go_version_m": version, "source": SOURCE})
        return blob

    def start_generator(self, blob):
        # A stopped-state recheck prevents taking over a generator already in use.
        fresh = p.aws("ec2", "describe-instances", "--instance-ids", self.generator["InstanceId"])["Reservations"][0]["Instances"][0]
        require(fresh["State"]["Name"] == "stopped", "F11 generator: state changed before start")
        for operation in ("start-instances", "stop-instances"):
            proc = run(["aws", "--region", p.REGION, "ec2", operation, "--instance-ids", fresh["InstanceId"], "--dry-run"])
            write("session/aws-" + operation + "-permission.json", {"at": now(), "exit": proc.returncode,
                "permission_granted": b"DryRunOperation" in proc.stderr})
            require(b"DryRunOperation" in proc.stderr, "F12 aws: " + operation + " permission")
        self.started_generator = True
        reply = p.aws("ec2", "start-instances", "--instance-ids", fresh["InstanceId"])
        self.event("generator-start-requested", response=reply)
        deadline = time.monotonic() + 600
        while True:
            fresh = p.aws("ec2", "describe-instances", "--instance-ids", fresh["InstanceId"])["Reservations"][0]["Instances"][0]
            if fresh["State"]["Name"] == "running" and fresh.get("PublicIpAddress"):
                self.generator = fresh
                for key in ("PublicIpAddress", "PrivateIpAddress", "PublicDnsName", "PrivateDnsName"):
                    if fresh.get(key): p.KNOWN.add(fresh[key])
                break
            require(time.monotonic() < deadline, "F11 generator: start timeout")
            time.sleep(5)
        deadline = time.monotonic() + 300
        while self.ssh(self.generator, "true", check=False, timeout=30).returncode:
            if time.monotonic() > deadline:
                self.access(self.generator, "generator")
                break
            time.sleep(5)
        self.check_clock(self.generator, "generator-setup")
        self.ssh(self.generator, "mkdir -m 700 " + shlex.quote(BASE))
        self.generator_dir_created = True
        self.put(self.generator, "loadtest", blob)
        self.event("generator-ready", state="running", binary_sha256=hashlib.sha256(blob).hexdigest())

    def server_setup(self):
        self.hold("renew", "before-server-setup")
        self.ssh(self.server, "mkdir -m 700 " + shlex.quote(BASE))
        self.remote_created = True
        self.shell(self.server, "mkdir -m 700 " + shlex.quote(BASE + "/src"))
        archive = run(["git", "archive", SOURCE, "backend/deploy"])
        require(archive.returncode == 0, "source archive failed")
        self.ssh(self.server, "tar -xf - -C " + shlex.quote(BASE + "/src"), archive.stdout)
        self.put(self.server, "remote.py", (HERE / "remote.py").read_bytes())
        setup = self.remote("setup", check=False)
        write("session/server-setup-output.json", {"at": now(), "exit": setup.returncode,
            "stdout": setup.stdout.decode(errors="replace"), "stderr": setup.stderr.decode(errors="replace")})
        require(setup.returncode == 0, "server setup precondition failed: " + setup.stderr.decode(errors="replace")[-2000:])
        return json.loads(setup.stdout)

    def pull(self, instance, source, target):
        proc = self.ssh(instance, "test ! -d " + shlex.quote(source) + " || tar -cf - -C " + shlex.quote(source) + " .")
        if not proc.stdout:
            return
        with tarfile.open(fileobj=io.BytesIO(proc.stdout)) as tf:
            for member in tf:
                if not member.isfile():
                    continue
                relative = Path(member.name)
                require(not relative.is_absolute() and ".." not in relative.parts, "unsafe evidence path")
                write(str(Path(target) / relative), tf.extractfile(member).read().decode(errors="replace"))

    def execute(self):
        self.preflight()
        self.check_clock(self.server, "server-setup")
        hour = dt.datetime.now(dt.timezone.utc).hour
        require(hour < 6 or hour >= 17, "nightly exclusion: insufficient time for 3h cap plus teardown")
        self.hold("take", "taken")
        blob = self.build()
        self.hold("renew", "before-generator")
        self.start_generator(blob)
        setup = self.server_setup()
        self.hold("renew", "before-provision")
        for port in (setup["ports"][2], setup["ports"][18]):
            self.add_rule(self.server, "udp", port, self.generator["PrivateIpAddress"] + "/32", "game-udp")
        self.tenant_attempted = True
        result = self.remote("provision", check=False)
        write("session/provision-output.json", {"at": now(), "exit": result.returncode,
            "stdout": result.stdout.decode(errors="replace"), "stderr": result.stderr.decode(errors="replace")})
        require(result.returncode == 0, "provision/purge precondition failed: " + result.stderr.decode(errors="replace")[-2200:])
        self.event("preparation-complete", conditions="provision and purge feasibility passed")

    def cleanup(self):
        def step(label, operation):
            try:
                operation()
            except Exception as error:
                self.cleanup_errors.append({"step": label, "error": safe_error(error)})
                self.event("cleanup-error", step=label, error=safe_error(error))
        def tenant_cleanup():
            if not self.remote_created:
                return
            self.hold("renew", "before-teardown")
            result = self.remote("teardown", check=False)
            write("cleanup/teardown-output.json", {"at": now(), "exit": result.returncode,
                "stdout": result.stdout.decode(errors="replace"), "stderr": result.stderr.decode(errors="replace")})
            # Always pull partial cleanup evidence before deciding whether it succeeded.
            for sub in ("session", "tenant", "cleanup"):
                self.pull(self.server, BASE + "/" + sub, "server-setup/" + sub)
            require(result.returncode == 0, "tenant teardown failed; remote state retained")
            # Only this exact session root may be removed; no broad filesystem cleanup.
            script = "import pathlib,shutil; p=pathlib.Path(" + repr(BASE) + "); assert str(p.resolve())==" + repr(BASE) + "; shutil.rmtree(p); print(p.exists())"
            result = self.ssh(self.server, "python3 -", (script + "\n").encode())
            write("cleanup/server-directory.json", {"at": now(), "absent": result.stdout.strip() == b"False"})
        step("tenant", tenant_cleanup)
        if self.generator_dir_created:
            def generator_dir_cleanup():
                script = "import pathlib,shutil; p=pathlib.Path(" + repr(BASE) + "); assert str(p.resolve())==" + repr(BASE) + "; shutil.rmtree(p); print(p.exists())"
                result = self.ssh(self.generator, "python3 -", (script + "\n").encode())
                write("cleanup/generator-directory.json", {"at": now(), "absent": result.stdout.strip() == b"False"})
            step("generator-directory", generator_dir_cleanup)
        if self.server:
            step("final-vm-facts", lambda: self.vm_facts("after-teardown"))
        if self.hold_owned:
            step("hold-clear", lambda: self.hold("clear", "cleared"))
            if not self.hold_owned:
                print("HOLD_CLEARED_NOTIFY_COORDINATOR_NOW", flush=True)
        step("rules", self.revoke_rules)
        if self.started_generator and "--leave-generator-running" in sys.argv:
            def generator_handover():
                fresh = p.aws("ec2", "describe-instances", "--instance-ids", self.generator["InstanceId"])["Reservations"][0]["Instances"][0]
                require(fresh["State"]["Name"] == "running", "generator handover: expected running")
                write("cleanup/generator-handover.json", {"at": now(), "state": fresh["State"]["Name"],
                    "left_running_by_instruction": True, "next_owner": "lane E", "stop_responsibility": "lane E",
                    "instruction_message": "msg_387cf35255c6"})
            step("generator-handover", generator_handover)
        elif self.started_generator:
            def stop_generator():
                p.aws("ec2", "stop-instances", "--instance-ids", self.generator["InstanceId"])
                deadline = time.monotonic() + 600
                while True:
                    fresh = p.aws("ec2", "describe-instances", "--instance-ids", self.generator["InstanceId"])["Reservations"][0]["Instances"][0]
                    if fresh["State"]["Name"] == "stopped":
                        break
                    require(time.monotonic() < deadline, "generator stop timeout")
                    time.sleep(5)
                write("cleanup/generator-stopped.json", {"at": now(), "state": fresh["State"]["Name"]})
            step("generator-stop", stop_generator)
        write("cleanup/result.json", {"at": now(), "errors": self.cleanup_errors})

    def revoke_rules(self):
        evidence = {"started_at": now(), "created": [r for _, r in self.rules], "revoked": [], "remaining": []}
        for group, rule in reversed(self.rules):
            p.aws("ec2", "revoke-security-group-ingress", "--group-id", group, "--security-group-rule-ids", rule)
            evidence["revoked"].append(rule)
        for group in set(g for g, _ in self.rules):
            after = p.aws("ec2", "describe-security-group-rules", "--filters", "Name=group-id,Values=" + group)
            evidence["remaining"].extend(r["SecurityGroupRuleId"] for r in after["SecurityGroupRules"]
                if r["SecurityGroupRuleId"] in evidence["created"])
        evidence["finished_at"] = now()
        write("cleanup/rules.json", evidence)
        require(not evidence["remaining"], "temporary rule remains")


def main():
    session = Session()
    status, reason = "PREPARED", None
    try:
        if "--probe" in sys.argv:
            session.preflight()
        else:
            session.execute()
    except Exception as error:
        status, reason = "BLOCKED", safe_error(error)
        session.event("blocked", reason=reason)
    finally:
        if "--probe" in sys.argv:
            session.revoke_rules()
        else:
            session.cleanup()
    write("session/execution-result.json", {"at": now(), "status": status, "reason": reason,
        "cleanup_errors": session.cleanup_errors})
    print(status, reason or "", flush=True)


if __name__ == "__main__":
    if "--probe" in sys.argv:
        p.RESULTS = RESULTS / "preflight-probe"
    main()
