#!/usr/bin/env python3
"""Scoped live-drill helper; upload beside a fresh source archive."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path.home() / "tep1215-drill"
REPO = ROOT / "source"
DEPLOY = REPO / "backend/deploy"
TENANT = "tep1215"
PROJECT = "rpg-t-" + TENANT
IMAGE = "rpg-mmo/gameserver-dotnet:tep1215-drill"
ENV = DEPLOY / "tenant/state/env/tep1215.env"


def call(args, cwd=DEPLOY):
    result = subprocess.run(args, cwd=cwd, text=True, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT)
    print(result.stdout, end="", flush=True)
    if result.returncode:
        raise RuntimeError("command failed: " + str(args) + " exit=" + str(result.returncode))
    return result.stdout


def tenant(*args):
    return call(["bash", "tenant/tenant.sh", *args])


def snapshot():
    ids = subprocess.check_output(["docker", "ps", "-aq"], text=True).split()
    rows = []
    for cid in ids:
        d = json.loads(subprocess.check_output(["docker", "inspect", cid], text=True))[0]
        rows.append(dict(id=d["Id"], name=d["Name"], image=d["Image"],
                         status=d["State"]["Status"], started=d["State"]["StartedAt"],
                         restarts=d["RestartCount"],
                         project=d["Config"].get("Labels", {}).get("com.docker.compose.project")))
    resources = {}
    for kind in ("volume", "network"):
        resources[kind] = sorted(subprocess.check_output(
            ["docker", kind, "ls", "-q"], text=True).split())
    return {"containers": sorted(rows, key=lambda r: r["id"]), **resources}


def vals():
    return dict(line.split("=", 1) for line in ENV.read_text().splitlines()
                if "=" in line and not line.startswith("#"))


phase = sys.argv[1]
os.environ["RPG_FACTORY_WORKSPACE"] = str(ROOT)
if phase == "baseline":
    assert not ENV.exists()
    assert not subprocess.check_output(["docker", "ps", "-aq", "--filter",
               "label=com.docker.compose.project=" + PROJECT], text=True).strip()
    assert subprocess.run(["docker", "image", "inspect", IMAGE],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0
    data = snapshot()
    (ROOT / "before.json").write_text(json.dumps(data))
    print(json.dumps(data))
elif phase == "provision":
    tenant("provision", TENANT, "--tls-host", sys.argv[2], "--apply")
    assert vals()["GAMESERVER_SEALED"] == "require"
elif phase == "build":
    sha = (ROOT / "head.sha").read_text().strip()
    call(["docker", "build", "-f", "deploy/docker/Dockerfile.gameserver-dotnet",
          "--build-arg", "GIT_REVISION=" + sha, "--label", "drill.tenant-endpoint=tep1215",
          "-t", IMAGE, "."], cwd=REPO / "backend")
    lines = ENV.read_text().splitlines()
    lines = ["GAMESERVER_IMAGE=" + IMAGE if l.startswith("GAMESERVER_IMAGE=") else l for l in lines]
    ENV.write_text("\n".join(lines) + "\n")
elif phase == "start":
    tenant("start", TENANT, "--build-plugin", "--apply")
elif phase == "restart":
    tenant("stop", TENANT, "--apply")
    tenant("start", TENANT, "--apply")
elif phase == "status":
    tenant("status", TENANT, "--json")
elif phase == "stop":
    tenant("stop", TENANT, "--apply")
elif phase == "retire":
    tenant("deprovision", TENANT, "--apply")
    volumes = subprocess.check_output(["docker", "volume", "ls", "-q", "--filter",
              "label=com.docker.compose.project=" + PROJECT], text=True).split()
    assert len(volumes) == 3 and all(v.startswith(PROJECT + "_") for v in volumes)
    call(["docker", "volume", "rm", *volumes])
    call(["docker", "image", "rm", IMAGE])
    remaining = {}
    for kind, args in (("containers", ["ps", "-aq"]), ("volumes", ["volume", "ls", "-q"]),
                       ("networks", ["network", "ls", "-q"])):
        out = subprocess.check_output(["docker", *args, "--filter",
              "label=com.docker.compose.project=" + PROJECT], text=True)
        remaining[kind] = len(out.split())
        assert not out.strip()
    after = snapshot()
    before = json.loads((ROOT / "before.json").read_text())
    print(json.dumps({"remaining": remaining, "baseline_containers": len(before["containers"]),
                      "existing_stacks_equal": before == after, "after": after}))
    assert before == after
elif phase == "purge":
    assert ROOT.resolve() == Path("/home/ubuntu/tep1215-drill") and not ROOT.is_symlink()
    shutil.rmtree(ROOT)
    print(json.dumps({"drill_directory_removed": not ROOT.exists()}))
else:
    raise SystemExit("unknown phase")
