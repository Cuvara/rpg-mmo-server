#!/usr/bin/env python3
"""Q2 read-only preflight, based on the density controller's AWS/SSH plumbing.

All addresses and instance identities stay in memory. Selected evidence is masked
before writing. This phase never takes a hold, starts an instance or creates a tenant.
"""
import ast
import argparse
import datetime as dt
import json
import os
from pathlib import Path
import re
import subprocess as sp

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[3]
RESULTS = REPO / "backend/loadtest/results/2026-12-21-q2co-8ead4b8"
REGION = "ap-southeast-2"
RECORD = "backend/docs/measurements/2026-12-21-q2-cohost-load.md"
KNOWN = set()
ATTEMPT = ""


def run(argv, **kwargs):
    return sp.run(argv, capture_output=True, text=True, timeout=120, **kwargs)


def mask(value):
    for token in sorted(KNOWN, key=len, reverse=True):
        if token:
            value = value.replace(token, "<identifier>")
    value = re.sub(r"(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d.])", "<addr>", value)
    value = re.sub(r"\b(?:i|eni|vpc|subnet|vol)-[0-9a-f]{8,}\b", "<resource>", value)
    value = re.sub(r"\b\d{12}\b", "<account>", value)
    value = re.sub(r"\bip-(?:\d+-){3}\d+(?:\.[\w.-]+)?\b", "<host>", value)
    value = re.sub(r"\b[\w.-]+\.(?:compute\.internal|amazonaws\.com)\b", "<dns>", value)
    return value


def write(rel, data):
    if ATTEMPT and rel.startswith("session/"):
        rel = "session/" + ATTEMPT + "/" + rel.removeprefix("session/")
    path = RESULTS / rel
    path.parent.mkdir(parents=True, exist_ok=True)
    text = json.dumps(data, indent=2) + "\n" if not isinstance(data, str) else data
    if path.exists():
        raise RuntimeError("append-only evidence already exists: " + str(path.relative_to(REPO)))
    path.write_text(mask(text), encoding="utf-8", newline="\n")


def aws(*args):
    p = run(["aws", "--region", REGION, *args, "--output", "json"])
    if p.returncode:
        raise RuntimeError(mask(p.stderr))
    return json.loads(p.stdout)


def main():
    started = dt.datetime.now(dt.timezone.utc).isoformat()
    sha = run(["git", "log", "-1", "--diff-filter=A", "--format=%H", "--", RECORD], cwd=REPO).stdout.strip()
    branch = run(["git", "branch", "--show-current"], cwd=REPO).stdout.strip()
    assert sha.startswith("8ead4b86"), "pre-registration commit mismatch"
    assert branch == "test/measure/q2-cohost-load-cohost-load", "wrong branch"
    write("session/preflight-git.json", {"record_commit": sha, "branch": branch, "at": started})
    cd = run(["gh", "run", "list", "--repo", "Cuvara/rpg-mmo-server", "--workflow", "cd.yml",
              "--limit", "100", "--json", "databaseId,status,conclusion,createdAt,updatedAt,headBranch"])
    if cd.returncode:
        raise RuntimeError(mask(cd.stderr))
    cd_rows = json.loads(cd.stdout)
    write("session/preflight-cd.json", {"at": started, "runs": cd_rows})
    old = ast.parse((HERE.parent / "2026-12-17-tenant-density/control.py").read_text(encoding="utf-8"))
    server_id = next(ast.literal_eval(n.value) for n in old.body if isinstance(n, ast.Assign)
                     and any(isinstance(t, ast.Name) and t.id == "GENERATOR" for t in n.targets))
    server = aws("ec2", "describe-instances", "--instance-ids", server_id)["Reservations"][0]["Instances"][0]
    gen_rows = aws("ec2", "describe-instances", "--filters", "Name=tag:Name,Values=rpg-mmo-loadgen-i1")
    generators = [i for r in gen_rows["Reservations"] for i in r["Instances"]
                  if i["State"]["Name"] != "terminated"]
    assert len(generators) == 1, "generator name must identify exactly one instance"
    generator = generators[0]
    for instance in (server, generator):
        for key in ("PublicIpAddress", "PrivateIpAddress", "PublicDnsName", "PrivateDnsName", "InstanceId"):
            if instance.get(key):
                KNOWN.add(instance[key])
    def public_facts(i):
        return {"state": i["State"]["Name"], "type": i["InstanceType"],
                "az": i["Placement"]["AvailabilityZone"], "public_address_present": bool(i.get("PublicIpAddress"))}
    write("session/preflight-instances.json", {"at": started, "server": public_facts(server),
        "generator": public_facts(generator), "same_vpc": server["VpcId"] == generator["VpcId"],
        "same_az": server["Placement"]["AvailabilityZone"] == generator["Placement"]["AvailabilityZone"]})
    assert server["State"]["Name"] == "running", "server VM not running"
    key = os.environ.get("RPG_VM_SSH_KEY")
    if not key:
        raise RuntimeError("RPG_VM_SSH_KEY is required; set it to the SSH private key path")
    KNOWN.add(key)
    remote = run(["ssh", "-i", key, "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new",
                  "-o", "ConnectTimeout=20", "ubuntu@" + server["PublicIpAddress"], "python3 -"],
                 input=(HERE / "preflight-vm.py").read_text(encoding="utf-8"))
    if remote.returncode:
        write("session/preflight-ssh-error.txt", remote.stderr)
        raise RuntimeError("read-only SSH preflight failed: " + mask(remote.stderr))
    facts = json.loads(remote.stdout)
    write("session/preflight-vm.json", facts)
    reasons = []
    meta = [c for c in facts["containers"] if c["project"] == "rpg-mmo-meta"]
    not_running = [c for c in meta if c["status"] != "running"]
    if not meta or not_running or any(c["oom_killed"] for c in meta):
        reasons.append({"condition": "F4", "reason": "meta-unhealthy",
                        "detail": "registered F4 requires every meta-project container running",
                        "not_running": [{k: c.get(k) for k in ("name", "service", "status", "exit_code", "restart_count", "oom_killed")}
                                        for c in not_running]})
    if facts["memory_kib"]["MemAvailable"] < 1500 * 1024:
        reasons.append({"condition": "F7", "reason": "memory", "measured_mib": facts["memory_kib"]["MemAvailable"] / 1024,
                        "minimum_mib": 1500})
    if facts["disk"]["available_bytes"] < 1.5 * 1024**3:
        reasons.append({"condition": "F8", "reason": "disk", "measured_mib": facts["disk"]["available_bytes"] / 1024**2,
                        "minimum_mib": 1536})
    tags = {"gameserver": "rpg-mmo/gameserver-dotnet:dev", "gateway": "rpg-mmo/gateway:dev"}
    for service, tag in tags.items():
        dev = [c for c in facts["containers"] if c["name"] == "rpg-" + service]
        image = facts["images"][tag]
        if len(dev) != 1 or not image["present"] or dev[0]["image_id"] != image.get("id"):
            reasons.append({"condition": "F5", "reason": "image", "service": service,
                            "detail": "local dev tag must equal running dev container image"})
    for tag, image in facts["images"].items():
        if not image["present"]:
            reasons.append({"condition": "F5", "reason": "image", "missing_tag": tag})
    summary = {"started_at": started, "finished_at": dt.datetime.now(dt.timezone.utc).isoformat(),
        "status": "BLOCKED" if reasons else "PARTIAL",
        "phase": "read-only preflight", "blocking_conditions": reasons,
        "cd_active": sum(r["status"] in ("queued", "in_progress", "waiting", "pending", "requested") for r in cd_rows),
        "hold_files_present": [p for p, v in facts["holds"].items() if v["present"]],
        "generator_state": generator["State"]["Name"], "remote_mutations": 0,
        "memory_available_mib": facts["memory_kib"]["MemAvailable"] / 1024,
        "disk_available_mib": facts["disk"]["available_bytes"] / 1024**2}
    write("session/preflight-assessment.json", summary)
    print(mask(json.dumps(summary, indent=2)))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--attempt", default="")
    options = parser.parse_args()
    if options.attempt and not re.fullmatch(r"[a-z0-9-]+", options.attempt):
        parser.error("attempt must be a simple directory name")
    ATTEMPT = options.attempt
    main()
