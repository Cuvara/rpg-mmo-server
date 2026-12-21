#!/usr/bin/env python3
"""Read-only VM facts for Q2; print selected fields, never container environments."""
import datetime as dt
import json
import os
from pathlib import Path
import shutil
import subprocess as sp


def command(argv):
    p = sp.run(argv, capture_output=True, text=True, timeout=60)
    return {"exit": p.returncode, "stdout": p.stdout, "stderr": p.stderr}


def docker_json(argv):
    p = command(["docker", *argv])
    if p["exit"]:
        return [], p
    return json.loads(p["stdout"] or "[]"), None


now = dt.datetime.now(dt.timezone.utc)
facts = {"at": now.isoformat(), "holds": {}}
for name in ("/var/lib/rpg-deploy-control/deploy-hold", "/home/gha-runner/deploy-hold"):
    probe = command(["sudo", "-n", "test", "-e", name])
    facts["holds"][name] = {"present": probe["exit"] == 0, "probe_exit": probe["exit"]}
    if probe["exit"] == 0:
        facts["holds"][name]["read"] = command(["sudo", "-n", "cat", name])
facts["memory_kib"] = {
    k.rstrip(":"): int(v.split()[0])
    for k, v in (line.split(":", 1) for line in Path("/proc/meminfo").read_text().splitlines())
    if k in ("MemTotal", "MemAvailable", "SwapTotal", "SwapFree")
}
disk = os.statvfs("/")
facts["disk"] = {"available_bytes": disk.f_bavail * disk.f_frsize,
                 "total_bytes": disk.f_blocks * disk.f_frsize}
facts["df"] = command(["df", "-Pm", "/"])
facts["chrony"] = command(["chronyc", "tracking"])
facts["burn_in_timer"] = command([
    "systemctl", "show", "rpg-burn-in-collect.timer", "-p", "ActiveState", "-p", "SubState",
    "-p", "NextElapseUSecRealtime", "-p", "LastTriggerUSec"])
facts["compose"] = command(["docker", "compose", "version"])
facts["tools"] = {name: shutil.which(name) is not None for name in ("openssl", "python3", "flock")}
ids = command(["docker", "ps", "-aq"])
facts["docker_ps_exit"] = ids["exit"]
containers, error = docker_json(["inspect", *ids["stdout"].split()]) if ids["stdout"].strip() else ([], None)
facts["containers"] = []
for row in containers:
    labels = row["Config"].get("Labels") or {}
    state = row["State"]
    facts["containers"].append({
        "name": row["Name"].lstrip("/"), "id": row["Id"], "image_id": row["Image"],
        "image_tag": row["Config"]["Image"], "project": labels.get("com.docker.compose.project"),
        "service": labels.get("com.docker.compose.service"),
        "revision": labels.get("org.opencontainers.image.revision"),
        "status": state["Status"], "started_at": state["StartedAt"],
        "finished_at": state["FinishedAt"], "exit_code": state["ExitCode"],
        "restart_count": row["RestartCount"], "oom_killed": state["OOMKilled"],
        "health": state.get("Health", {}).get("Status"),
    })
facts["inspect_error"] = error
facts["images"] = {}
for tag in ("rpg-mmo/gameserver-dotnet:dev", "rpg-mmo/gateway:dev", "heroiclabs/nakama:3.40.0",
            "postgres:16.4-alpine", "redis:7.4-alpine"):
    rows, error = docker_json(["image", "inspect", tag])
    facts["images"][tag] = {"present": bool(rows), "error": error}
    if rows:
        row = rows[0]
        facts["images"][tag].update({"id": row["Id"],
            "revision": (row["Config"].get("Labels") or {}).get("org.opencontainers.image.revision")})
events = command(["docker", "events", "--since", (now-dt.timedelta(hours=1)).isoformat(),
                  "--until", now.isoformat(), "--filter", "label=com.docker.compose.project=rpg-mmo-meta",
                  "--format", "{{json .}}"])
facts["meta_events_last_hour"] = {"exit": events["exit"], "stderr": events["stderr"], "events": []}
if events["exit"] == 0:
    for line in events["stdout"].splitlines():
        row = json.loads(line)
        facts["meta_events_last_hour"]["events"].append({"action": row.get("Action"),
            "time": row.get("time"), "name": row.get("Actor", {}).get("Attributes", {}).get("name")})
facts["tenant_objects"] = {}
for kind, args in {
    "containers": ["ps", "-a", "--filter", "label=com.docker.compose.project=rpg-t-q2co", "--format", "{{.Names}}"],
    "volumes": ["volume", "ls", "--filter", "label=com.docker.compose.project=rpg-t-q2co", "--format", "{{.Name}}"],
    "networks": ["network", "ls", "--filter", "label=com.docker.compose.project=rpg-t-q2co", "--format", "{{.Name}}"],
}.items():
    facts["tenant_objects"][kind] = command(["docker", *args])
facts["tenant_prefix_objects"] = {}
for kind, args in {
    "containers": ["ps", "-a", "--format", "{{.Names}}"],
    "volumes": ["volume", "ls", "--format", "{{.Name}}"],
    "networks": ["network", "ls", "--format", "{{.Name}}"],
}.items():
    result = command(["docker", *args])
    facts["tenant_prefix_objects"][kind] = {"exit": result["exit"], "stderr": result["stderr"],
        "matches": [line for line in result["stdout"].splitlines()
                    if line.startswith(("rpgt-q2co", "rpg-t-q2co"))]}
print(json.dumps(facts, indent=2))
