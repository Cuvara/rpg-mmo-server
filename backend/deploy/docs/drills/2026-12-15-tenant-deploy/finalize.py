#!/usr/bin/env python3
"""Remove only this drill's directory after evidence has been copied off-host."""
import datetime as dt
import json
from pathlib import Path
import shutil
import subprocess
import tarfile

root = Path("/home/ubuntu/tdp-drill")
assert not root.is_symlink() and root.resolve() == Path("/home/ubuntu/tdp-drill")
archive = Path("/home/ubuntu/tdp-drill-evidence.tar.gz")
assert not archive.is_symlink() and archive.resolve() == Path("/home/ubuntu/tdp-drill-evidence.tar.gz")
with tarfile.open(archive) as evidence:
    before = json.load(evidence.extractfile("./before.json"))
start = dt.datetime.now(dt.timezone.utc).isoformat(timespec="milliseconds")
shutil.rmtree(root)
archive.unlink()
assert not root.exists() and not archive.exists()
remaining = {}
for kind, args in (("containers", ["ps", "-aq"]), ("volumes", ["volume", "ls", "-q"]),
                   ("networks", ["network", "ls", "-q"])):
    output = subprocess.check_output(["docker", *args, "--filter",
             "label=com.docker.compose.project=rpg-t-tdp1215"], text=True)
    remaining[kind] = len(output.split())
    assert not output.strip()
output = subprocess.check_output(["docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}",
         "--filter", "reference=rpg-mmo/gameserver-dotnet:tdp-*"], text=True)
remaining["image_tags"] = len(output.split())
assert not output.strip()
unchanged = 0
for row in before:
    data = json.loads(subprocess.check_output(["docker", "inspect", row["id"]], text=True))[0]
    assert data["State"]["StartedAt"] == row["started"]
    assert data["State"]["Status"] == row["status"]
    assert data["RestartCount"] == row["restarts"]
    assert data["Image"] == row["image"]
    unchanged += 1
print(json.dumps({"start": start,
    "end": dt.datetime.now(dt.timezone.utc).isoformat(timespec="milliseconds"),
    "directory_removed": str(root), "evidence_archive_removed": str(archive),
    "remaining": remaining, "unchanged_baseline_containers": unchanged}, indent=2))
