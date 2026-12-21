#!/usr/bin/env python3
"""Session-owned server operations; no Docker mutation outside rpg-t-q2co.

The lifecycle commands and evidence layout follow the density server-arm.sh.
Only successful real-script operations may advance the controller.
"""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess as sp
import sys
import time

BASE = Path(__file__).resolve().parent
EXPECTED = Path("/home/ubuntu/q2co-session2-1de99ba")
DEPLOY = BASE / "src/backend/deploy"
STATE = DEPLOY / "tenant/state"
TENANT = DEPLOY / "tenant/tenant.sh"
ENV = dict(os.environ, TENANT_DEPLOY_ROOT=str(BASE / "tenant-deploy"),
    TENANT_BACKUP_ROOT=str(BASE / "backups"), TMPDIR=str(BASE / "tmp"))
WAIVER = "q2-cohost-load-test-tenant"


def stamp():
    import datetime
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def command(argv, check=True, **kwargs):
    p = sp.run(argv, capture_output=True, text=True, timeout=300, **kwargs)
    if check and p.returncode:
        raise RuntimeError(f"exit {p.returncode}: {p.stderr[-1500:]} {p.stdout[-1500:]}")
    return p


def write(rel, value):
    path = BASE / rel
    path.parent.mkdir(parents=True, exist_ok=True)
    if path.exists():
        raise RuntimeError("append-only path exists: " + rel)
    path.write_text(value if isinstance(value, str) else json.dumps(value, indent=2)+"\n")


def record_command(rel, argv, **kwargs):
    p = command(argv, check=False, **kwargs)
    write(rel, {"at": stamp(), "exit": p.returncode, "stdout": p.stdout, "stderr": p.stderr})
    return p


def tenant(verb, *args, check=True, label=None):
    p = record_command("tenant/" + (label or verb) + ".json", ["bash", str(TENANT), verb, "q2co", *args], cwd=DEPLOY, env=ENV)
    if check and p.returncode:
        raise RuntimeError(f"tenant {verb} exit {p.returncode}: {p.stderr[-2000:]} {p.stdout[-2000:]}")
    return p


def inspect(name):
    return json.loads(command(["docker", "inspect", name]).stdout)[0]


def registry_rows(text):
    return [line for line in text.splitlines() if line and not line.startswith("#") and not line.startswith("environment\t")]


def setup():
    for folder in ("tmp", "backups", "tenant", "session"):
        (BASE / folder).mkdir(mode=0o700, exist_ok=True)
    # Discover the live deployment roots from labels; never alter those trees.
    ids = command(["docker", "ps", "-aq"]).stdout.split()
    containers = json.loads(command(["docker", "inspect", *ids]).stdout)
    roots = {Path(c["Config"]["Labels"]["com.docker.compose.project.working_dir"])
             for c in containers if (c["Config"].get("Labels") or {}).get("com.docker.compose.project.working_dir")}
    reservations = registry_rows((DEPLOY / "environments.tsv").read_text())
    checked, state_paths = 0, []
    for root in sorted(roots):
        for path in (root / "environments.tsv", root / "tenant/state/tenants.tsv"):
            if not path.is_file():
                continue
            text = path.read_text()
            rows = registry_rows(text)
            if any(line.split("\t")[0] == "tenant-q2co" for line in rows):
                raise RuntimeError("F2 id-in-use: existing registry row")
            reservations.extend(rows)
            checked += 1
        state = root / "tenant/state"
        if state.is_dir():
            candidates = [state / "env/q2co.env", state / "retired/q2co.env", state / "retired/q2co.env.pruned",
                state / "purged/q2co.json", state / "tls/q2co", state / "retired/q2co.tls",
                state / "secrets/q2co.env.age", state / "retired/q2co.secrets.age"]
            state_paths.extend(str(path) for path in candidates if path.exists())
    if state_paths:
        raise RuntimeError("F2 id-in-use: pre-existing live/retired/purged state")
    # Merge reservations only, never tenant envs. Conflicting rows stop the session.
    by_identity = {}
    for line in reservations:
        cols = line.split("\t")
        if len(cols) != 5:
            raise RuntimeError("malformed external registry row")
        identity = cols[0]
        if identity in by_identity and by_identity[identity] != line:
            # Different checkout roots can describe the same reserved port block.
            if by_identity[identity].split("\t")[2:] != cols[2:]:
                raise RuntimeError("conflicting external registry reservations")
        else:
            by_identity[identity] = line
    (DEPLOY / "environments.tsv").write_text("environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n" +
        "\n".join(by_identity.values()) + "\n")
    # The only copied artifact is the existing plugin, never a dev env file.
    nakama = inspect("rpg-nakama")
    if nakama["Config"]["Image"] != "heroiclabs/nakama:3.40.0":
        raise RuntimeError("F6 plugin: dev Nakama version mismatch")
    mount = next((m for m in nakama["Mounts"] if m["Destination"].rstrip("/") == "/nakama/data/modules"), None)
    if mount is None:
        raise RuntimeError("F6 plugin: module mount missing")
    plugin = Path(mount["Source"]) / "nakama.so"
    target = DEPLOY / "modules/nakama.so"
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(plugin.read_bytes())
    # Compose probes use a local minimal config and do not contact a registry.
    probe = BASE / "tmp/compose.yml"
    probe.write_text("services:\n  probe:\n    image: unused\n")
    for label, args in (("environment", ["--environment"]), ("json", ["--format", "json"])):
        p = record_command("session/compose-" + label + ".json", ["docker", "compose", "-f", str(probe), "config", *args])
        if p.returncode:
            raise RuntimeError("F10 tooling: compose " + label)
    owner_probe = BASE / "tmp/owner-probe"
    owner_probe.touch(mode=0o600)
    command(["sudo", "-n", "chown", str(os.getuid()) + ":" + str(os.getgid()), str(owner_probe)])
    tools = {tool: bool(shutil.which(tool)) for tool in ("openssl", "python3", "flock", "age", "age-keygen")}
    write("session/setup.json", {"at": stamp(), "registries_read": checked,
        "reserved_rows": len(by_identity), "preexisting_q2co_state": len(state_paths),
        "plugin_sha256": hashlib.sha256(target.read_bytes()).hexdigest(), "tools": tools,
        "tenant_identity_present": (Path.home() / ".config/rpg-mmo/tenant-secrets/identity").is_file(),
        "backup_root_writable": os.access(BASE / "backups", os.W_OK)})
    if not all(tools[t] for t in ("openssl", "python3", "flock")):
        raise RuntimeError("F10 tooling: registered tools missing")
    # F2's dry run must not write tenant state.
    state_before = STATE.exists()
    p = tenant("provision", "--tier", "standard", label="provision-dry")
    if "Tier: standard" not in p.stdout or "2 x 8 + 4 reserved = 20 <= 20" not in p.stdout:
        raise RuntimeError("F2 provision-plan: tier/budget output mismatch")
    if not state_before and STATE.exists():
        raise RuntimeError("F2 provision-plan: dry run wrote state")
    line = next(line for line in p.stdout.splitlines() if line.startswith("Registry row: "))
    ports = [int(x) for x in line.removeprefix("Registry row: ").split("\t")[-1].split(",")]
    if len(ports) != 20:
        raise RuntimeError("F2 provision-plan: expected 20 ports")
    ss = command(["ss", "-H", "-lntu"]).stdout
    listeners = set()
    for row in ss.splitlines():
        cols = row.split()
        if len(cols) >= 5:
            tail = cols[4].rsplit(":", 1)[-1]
            if tail.isdigit():
                listeners.add(int(tail))
    conflicts = sorted(set(ports) & listeners)
    write("session/ports.json", {"at": stamp(), "ports": ports, "slot": (ports[0]-20000)//100,
        "listener_conflicts": conflicts, "reserved_registry_rows": len(by_identity)})
    if conflicts:
        raise RuntimeError("F9 port: block has listener conflicts")
    write("session/setup-complete.json", {"at": stamp(), "status": "ready for provision apply"})
    print(json.dumps({"ports": ports, "setup": "ok", "tools": tools}))


def provision():
    write("tenant/first-provision.json", {"at": stamp()})
    tenant("provision", "--tier", "standard", "--apply", label="provision-apply")
    tenant("deprovision", label="deprovision-dry")
    # F13 explicitly requires success after a DRY deprovision plan. Never change
    # state to make this check pass: a refusal is the registered purge blocker.
    tenant("purge", "--waiver", WAIVER, label="purge-dry")
    print("provision and F13 purge plan passed")


def teardown():
    write("cleanup/started.json", {"at": stamp()})
    registry = STATE / "tenants.tsv"
    registered = registry.is_file() and any(line.split("\t")[0] == "tenant-q2co" for line in registry.read_text().splitlines())
    outcomes = {}
    if registered:
        for verb in ("stop", "deprovision"):
            result = tenant(verb, "--apply", check=False, label="cleanup-" + verb)
            outcomes[verb] = result.returncode
            if result.returncode:
                raise RuntimeError("cleanup " + verb + " failed; keep state for recovery")
    retired = STATE / "retired"
    has_retired = retired.is_dir() and any(retired.glob("q2co*"))
    if has_retired:
        result = tenant("purge", "--waiver", WAIVER, "--apply", check=False, label="cleanup-purge")
        outcomes["purge"] = result.returncode
        if result.returncode:
            raise RuntimeError("cleanup purge failed; keep state for recovery")
        purge = STATE / "purged/q2co.json"
        write("cleanup/purge-record.json", json.loads(purge.read_text()))
    found = {}
    for kind, args in (("containers", ["ps", "-a"]), ("volumes", ["volume", "ls"]), ("networks", ["network", "ls"])):
        fmt = "{{.Names}}" if kind == "containers" else "{{.Name}}"
        labelled = command(["docker", *args, "--filter", "label=com.docker.compose.project=rpg-t-q2co", "--format", fmt])
        all_rows = command(["docker", *args, "--format", fmt])
        found[kind] = {"label_matches": labelled.stdout.splitlines(),
            "prefix_matches": [x for x in all_rows.stdout.splitlines() if x.startswith(("rpgt-q2co", "rpg-t-q2co"))]}
    found["registry_rows"] = [line for line in registry.read_text().splitlines() if line.startswith("tenant-q2co\t")] if registry.exists() else []
    found["retired_paths"] = [str(path.relative_to(STATE)) for path in retired.glob("q2co*")] if retired.exists() else []
    write("cleanup/verify.json", {"at": stamp(), "outcomes": outcomes, **found})
    if any(row["label_matches"] or row["prefix_matches"] for row in found.values() if isinstance(row, dict)) or found["registry_rows"] or found["retired_paths"]:
        raise RuntimeError("cleanup incomplete: tenant objects or state remain")
    write("cleanup/finished.json", {"at": stamp(), "tenant_purged": outcomes.get("purge") == 0,
        "tenant_never_provisioned": not outcomes, "remaining_objects": 0})
    print("tenant teardown verified")


def main():
    if BASE != EXPECTED or BASE.is_symlink():
        raise RuntimeError("unexpected session root")
    action = sys.argv[1]
    if action == "setup":
        setup()
    elif action == "provision":
        provision()
    elif action == "teardown":
        teardown()
    else:
        raise RuntimeError("unknown action")


if __name__ == "__main__":
    main()
