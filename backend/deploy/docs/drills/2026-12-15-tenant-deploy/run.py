#!/usr/bin/env python3
"""Drill-only runner. Copy into ~/tdp-drill; never reads another stack's env."""
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import time
import urllib.request

ROOT = Path.home() / "tdp-drill"
REPO = ROOT / "rpg-mmo-server"
DEPLOY = REPO / "backend/deploy"
TENANT = "tdp1215"
PROJECT = "rpg-t-" + TENANT
ENV = DEPLOY / "tenant/state/env" / (TENANT + ".env")
LOGS = ROOT / "evidence"
LOGS.mkdir(mode=0o700, exist_ok=True)
BASE = "rpg-mmo/gameserver-dotnet:tdp-base"
NEW = "rpg-mmo/gameserver-dotnet:tdp-new"
CREDENTIALS = ("JWT_SECRET", "NAKAMA_SERVER_KEY", "TRANSPORT_KEY")


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec="milliseconds")


def values():
    result = {}
    if ENV.exists():
        for line in ENV.read_text().splitlines():
            if "=" in line and not line.lstrip().startswith("#"):
                key, value = line.split("=", 1)
                result[key] = value.strip().strip("\"'")
    return result


def redact(output):
    hits = []
    for key, value in values().items():
        if re.search(r"SECRET|PASSWORD|TOKEN|KEY|DB_URL", key) and len(value) >= 8:
            if value in output:
                hits.append(key)
                output = output.replace(value, "<redacted:" + key + ">")
    return output, hits


def run(name, args, cwd=DEPLOY, env=None, expected=0):
    start = now()
    clock = time.monotonic()
    print("BEGIN", name, start, shlex.join(map(str, args)), flush=True)
    proc = subprocess.run(args, cwd=cwd, env=env, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True)
    output, hits = redact(proc.stdout)
    end = now()
    elapsed = round(time.monotonic() - clock, 3)
    record = {"phase": name, "command": list(map(str, args)), "start": start,
              "end": end, "seconds": elapsed, "exit": proc.returncode,
              "expected_exit": expected, "secret_value_matches": hits}
    (LOGS / (name + ".log")).write_text(output)
    with (LOGS / "phases.jsonl").open("a") as handle:
        handle.write(json.dumps(record) + "\n")
    print("\n".join(output.splitlines()[-32:]), flush=True)
    print("END", json.dumps(record), flush=True)
    if proc.returncode != expected or hits:
        raise RuntimeError("Unexpected exit or secret output: " + name)
    return output


def tenant(name, *args, expected=0, env=None):
    return run(name, ["./tenant/tenant.sh", *args], expected=expected, env=env)


def snapshot(name):
    ids = subprocess.check_output(["docker", "ps", "-aq"], text=True).split()
    rows = []
    for cid in ids:
        data = json.loads(subprocess.check_output(["docker", "inspect", cid], text=True))[0]
        rows.append({"id": data["Id"], "name": data["Name"].lstrip("/"),
                     "project": data["Config"].get("Labels", {}).get("com.docker.compose.project"),
                     "image": data["Image"], "status": data["State"]["Status"],
                     "started": data["State"]["StartedAt"], "restarts": data["RestartCount"]})
    (LOGS / (name + ".json")).write_text(json.dumps(rows, indent=2) + "\n")
    print(name, "containers=" + str(len(rows)))
    for row in rows:
        print(json.dumps(row))
    return rows


def rewrite(key, value):
    lines = ENV.read_text().splitlines()
    found = False
    for index, line in enumerate(lines):
        if line.startswith(key + "="):
            if found:
                raise RuntimeError("Duplicate env key " + key)
            found = True
            lines[index] = key + "=" + value
    if not found:
        lines.append(key + "=" + value)
    ENV.write_text("\n".join(lines) + "\n")


def clean_env():
    env = os.environ.copy()
    for key in (*CREDENTIALS, "GAMESERVER_IMAGE", "TENANT_PLUGIN_CHECK", "TENANT_PREFLIGHT"):
        env.pop(key, None)
    env["RPG_FACTORY_WORKSPACE"] = str(ROOT)
    return env


phase = sys.argv[1]
if phase == "baseline":
    assert not REPO.joinpath("backend/deploy/modules/nakama.so").exists()
    assert not subprocess.check_output(["docker", "ps", "-aq", "--filter",
               "label=com.docker.compose.project=" + PROJECT], text=True).strip()
    for image in (BASE, NEW):
        assert subprocess.run(["docker", "image", "inspect", image],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0
    snapshot("before")
    run("host", ["bash", "-c", "date -u; uname -m; df -h /; free -m; docker compose version; command -v go || true; command -v make || true"])
    print("fresh_plugin_absent=true; tenant_and_tags_absent=true")
elif phase == "provision":
    output = tenant("provision", "provision", TENANT, "--apply", env=clean_env())
    assert "WARNING" in output and "nakama.so" in output
elif phase == "refuse":
    output = tenant("start-refuse", "start", TENANT, "--apply", expected=1, env=clean_env())
    assert "Nakama plugin required; no containers started" in output
    output = run("refuse-containers", ["docker", "ps", "-aq", "--filter",
                 "label=com.docker.compose.project=" + PROJECT])
    assert not output.strip()
    print("refusal_exit=1; tenant_containers=0")
elif phase == "images":
    sha = (ROOT / "head.sha").read_text().strip()
    for label, image in (("base", BASE), ("new", NEW)):
        run("image-" + label, ["docker", "build", "-f", "deploy/docker/Dockerfile.gameserver-dotnet",
            "--build-arg", "GIT_REVISION=" + sha, "--label", "drill.tenant-deploy=" + label,
            "-t", image, "."], cwd=REPO / "backend")
    run("image-ids", ["docker", "image", "inspect", BASE, NEW, "--format",
                      "{{json .RepoTags}} {{.Id}} {{index .Config.Labels \"org.opencontainers.image.revision\"}}"])
    rewrite("GAMESERVER_IMAGE", BASE)
    rewrite("GAMESERVER_SEALED", "require")
elif phase == "toolchain":
    version = "go1.26.0"
    filename = version + ".linux-amd64.tar.gz"
    with urllib.request.urlopen("https://go.dev/dl/?mode=json&include=all") as response:
        releases = json.load(response)
    entry = next(f for r in releases if r["version"] == version for f in r["files"] if f["filename"] == filename)
    tarball = ROOT / filename
    run("go-download", ["curl", "-fLsS", "https://go.dev/dl/" + filename, "-o", str(tarball)])
    actual = hashlib.sha256(tarball.read_bytes()).hexdigest()
    assert actual == entry["sha256"]
    print("go_archive_sha256=" + actual)
    run("go-extract", ["tar", "-xzf", str(tarball), "-C", str(ROOT)])
    env = clean_env()
    env["GOPATH"] = str(ROOT / "gopath")
    env["GOCACHE"] = str(ROOT / "gocache")
    env["PATH"] = str(ROOT / "go/bin") + ":" + env["PATH"]
    run("go-version", [str(ROOT / "go/bin/go"), "version"], env=env)
    run("smoketest-build", [str(ROOT / "go/bin/go"), "build", "-o", str(ROOT / "smoketest"),
                           "./cmd/smoketest"], cwd=REPO / "backend/smoketest", env=env)
elif phase == "start":
    tenant("start-build-plugin", "start", TENANT, "--build-plugin", "--apply", env=clean_env())
    run("plugin-size", ["stat", "--printf=nakama.so bytes=%s mode=%a\\n", "modules/nakama.so"])
    run("tenant-running", ["docker", "ps", "-a", "--filter", "label=com.docker.compose.project=" + PROJECT,
                           "--format", "{{.Names}} {{.State}} {{.Status}}"])
elif phase == "smoke":
    data = values()
    env = clean_env()
    env.update({key: data[key] for key in CREDENTIALS})
    env.update(SMOKE_SEALED="1", SMOKE_ENCODING="proto")
    args = [str(ROOT / "smoketest"), "-nakama-url", "https://localhost:" + data["NAKAMA_HTTP_PORT"],
            "-gateway-addr", ":" + data["GATEWAY_CONTAINER_PORT"], "-map-id", data["GAMESERVER_MAP_ID"]]
    cert = str((DEPLOY / data["TLS_DIR"] / "tls.crt").resolve())
    args.extend(["-nakama-tls-cert", cert, "-gateway-tls-cert", cert])
    output = run("initial-smoke", args, cwd=REPO / "backend/smoketest", env=env)
    assert "SMOKE=PASS" in output and "gateway_token_rpc" in output
elif phase in ("deploy", "rollback"):
    env = clean_env()
    assert all(key not in env for key in CREDENTIALS)
    env["TENANT_SMOKETEST_BIN"] = str(ROOT / "smoketest")
    print("operator_credentials_absent=3; go_on_operator_PATH=false")
    output = tenant(phase, "deploy", TENANT, "--image", NEW if phase == "deploy" else BASE, "--apply", env=env)
    assert "SMOKE=PASS" in output and "APPLIED: gameserver-dotnet live" in output
    assert all(key + "=<redacted>" in output for key in CREDENTIALS)
    tenant(phase + "-history", "history", TENANT, env=env)
elif phase == "audit":
    data = values()
    patterns = ROOT / "secret-patterns.private"
    patterns.touch(mode=0o600, exist_ok=False)
    try:
        patterns.write_text("\n".join(data[key] for key in CREDENTIALS) + "\n")
        logs = [str(LOGS / (name + ".log")) for name in ("initial-smoke", "deploy", "rollback")]
        run("secret-grep", ["grep", "-F", "-q", "-f", str(patterns), *logs], expected=1)
        positive = subprocess.run(["grep", "-F", "-q", "-f", str(patterns)],
                                  input=data["JWT_SECRET"], text=True)
        assert positive.returncode == 0
        print("secret_patterns=3; matching_logs=0/3; grep_exit=1; positive_control_exit=0")
        (LOGS / "secret-audit.json").write_text(json.dumps({"patterns": 3, "logs": 3,
            "matching_logs": 0, "grep_exit": 1, "positive_control_exit": 0,
            "raw_scan": "run() checked each raw subprocess output before redaction; zero matches"}, indent=2) + "\n")
    finally:
        patterns.unlink()
elif phase == "cleanup":
    tenant("stop", "stop", TENANT, "--apply", env=clean_env())
    tenant("deprovision", "deprovision", TENANT, "--apply", env=clean_env())
    volumes = subprocess.check_output(["docker", "volume", "ls", "-q", "--filter",
              "label=com.docker.compose.project=" + PROJECT], text=True).split()
    print("retained_volumes=" + json.dumps(volumes))
    assert volumes and all(v.startswith(PROJECT + "_") for v in volumes)
    run("volume-remove", ["docker", "volume", "rm", *volumes])
    run("image-remove", ["docker", "image", "rm", BASE, NEW])
    for kind, args in (("containers", ["ps", "-aq"]), ("volumes", ["volume", "ls", "-q"]),
                       ("networks", ["network", "ls", "-q"])):
        output = run("cleanup-" + kind, ["docker", *args, "--filter", "label=com.docker.compose.project=" + PROJECT])
        assert not output.strip()
    output = run("cleanup-images", ["docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}", "--filter", "reference=rpg-mmo/gameserver-dotnet:tdp-*"])
    assert not output.strip()
    before = json.loads((LOGS / "before.json").read_text())
    after = snapshot("after")
    after_by_id = {row["id"]: row for row in after}
    differences = [row["name"] for row in before if after_by_id.get(row["id"]) != row]
    summary = {"baseline_containers": len(before), "final_containers": len(after),
               "unchanged": len(before) - len(differences), "differences": differences}
    (LOGS / "isolation.json").write_text(json.dumps(summary, indent=2) + "\n")
    print("isolation=" + json.dumps(summary))
    assert not differences
    shutil.make_archive(str(Path.home() / "tdp-drill-evidence"), "gztar", LOGS)
else:
    raise SystemExit("Unknown phase")
