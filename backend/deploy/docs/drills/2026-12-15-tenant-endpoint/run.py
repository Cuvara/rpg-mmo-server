#!/usr/bin/env python3
"""Operator-side live drill. Target and SSH identity come only from runtime env.

Run with DRILL_HOST, DRILL_REGION, DRILL_SSH_KEY and RPG_FACTORY_WORKSPACE set.
AWS credentials stay on the operator machine. No test suites are invoked.
"""
import concurrent.futures
import datetime as dt
import ipaddress
import json
import os
from pathlib import Path
import re
import shlex
import socket
import ssl
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[4]
HOST = os.environ["DRILL_HOST"]
REGION = os.environ["DRILL_REGION"]
KEY = os.environ["DRILL_SSH_KEY"]
SSH = ["ssh", "-i", KEY, "-o", "BatchMode=yes", "-o", "ConnectTimeout=12", "ubuntu@" + HOST]
REMOTE = "/home/ubuntu/tep1215-drill"
TENANT = "tep1215"
SECRETS = []
PRIVATE = Path(tempfile.mkdtemp(prefix="tep1215-operator-"))
RECORDS = []
BASH = "C:/Program Files/Git/bin/bash.exe"
BASELINE = None
GROUP = ""
CIDR = ""
CREATED = False
OPEN_ATTEMPTED = False
STARTED = False


def scrub(text):
    for value in SECRETS:
        if len(value) >= 8:
            text = text.replace(value, "<redacted>")
    for value, replacement in ((CIDR, "<operator-cidr>"), (HOST, "<vm-public-host>"),
                               (GROUP, "<security-group-id>"), (REGION, "<region>")):
        if value:
            text = text.replace(value, replacement)
    text = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}(?:/\d{1,2})?", "<address>", text)
    text = re.sub(r"\bsgr-[0-9a-f]{8,17}\b", "<rule-id>", text)
    text = re.sub(r"\bsg-[0-9a-f]{8,17}\b", "<security-group-id>", text)
    text = re.sub(r"\bi-[0-9a-f]{8,17}\b", "<instance-id>", text)
    text = re.sub(r"(?<![a-fA-F0-9])\d{12}(?![a-fA-F0-9])", "<account-id>", text)
    text = re.sub(r"\b[a-zA-Z0-9.-]+\.(?:com|org|net|io|dev|local)\b", "<dns-name>", text)
    return text


def save(name, text):
    (HERE / name).write_text(scrub(text), encoding="utf-8")


def run(name, args, *, cwd=None, env=None, data=None, check=True, timeout=900):
    start = dt.datetime.now(dt.timezone.utc).isoformat()
    t = time.monotonic()
    p = subprocess.run(args, cwd=cwd, env=env, input=data, capture_output=True, timeout=timeout)
    out = p.stdout.decode("utf-8", errors="replace")
    err = p.stderr.decode("utf-8", errors="replace")
    # Save only redacted output. Private env/cert transfers use separate calls.
    save(name + ".log", out + err)
    record = {"phase": name, "command": args, "utc": start,
              "seconds": round(time.monotonic() - t, 3), "exit": p.returncode}
    RECORDS.append(record)
    save("phases.json", json.dumps(RECORDS, indent=2))
    print(name, "exit=" + str(p.returncode), "seconds=" + str(record["seconds"]), flush=True)
    if check and p.returncode:
        raise RuntimeError(name + ": " + scrub((out + err)[-2000:]))
    return out


def remote(phase, *args, check=True):
    return run("vm-" + phase, SSH + [shlex.join(["python3", REMOTE + "/vm.py", phase, *args])], check=check)


def aws(name, *args):
    return json.loads(run(name, ["aws", "ec2", *args, "--region", REGION, "--output", "json"]))


def rules(name):
    data = aws(name, "describe-security-group-rules", "--filters", "Name=group-id,Values=" + GROUP)
    return sorted(data["SecurityGroupRules"], key=lambda r: r["SecurityGroupRuleId"])


def private_read(path):
    return subprocess.check_output(SSH + ["cat " + shlex.quote(path)])


def private_write(path, data):
    command = "umask 077; cat > " + shlex.quote(path)
    subprocess.run(SSH + [command], input=data, check=True, capture_output=True)


def gitpath(path):
    return "/" + path.drive[0].lower() + str(path)[2:].replace("\\", "/")


def firewall(verb):
    deploy = PRIVATE / "source/backend/deploy"
    env = os.environ.copy()
    env.update(TENANT_FIREWALL_SG_ID=GROUP, TENANT_FIREWALL_REGION=REGION,
               TENANT_FIREWALL_CIDR=CIDR, MSYS_NO_PATHCONV="1")
    # The Docker guard is read-only and queries the real VM, not a simulated state.
    wrapper = PRIVATE / "docker"
    wrapper.write_text("#!/usr/bin/env bash\n" + shlex.join(["/c/Windows/System32/OpenSSH/ssh.exe",
        "-i", KEY.replace("\\", "/"), "-o", "BatchMode=yes", "ubuntu@" + HOST])
        + " 'docker ps -a --filter label=com.docker.compose.project=rpg-t-tep1215 --format {{.Names}}'\n")
    env["PATH"] = str(PRIVATE) + os.pathsep + env["PATH"]
    args = [BASH, "tenant/tenant.sh", verb, TENANT]
    if verb == "endpoint":
        args += ["--host", HOST]
    args += ["--apply", "--firewall", "aws-sg"]
    return run("operator-" + verb, args, cwd=deploy, env=env)


def probe(port):
    t = time.monotonic()
    try:
        with socket.create_connection((HOST, port), timeout=3):
            result = "connected"
    except OSError as exc:
        result = type(exc).__name__ + ": " + str(exc)
    return {"port": port, "protocol": "tcp", "result": result,
            "seconds": round(time.monotonic() - t, 3)}


failure = None
try:
    # Discover the actual instance and security group; never use committed target IDs.
    data = aws("instance", "describe-instances", "--filters", "Name=ip-address,Values=" + HOST)
    instances = [i for r in data["Reservations"] for i in r["Instances"]]
    assert len(instances) == 1 and len(instances[0]["SecurityGroups"]) == 1
    GROUP = instances[0]["SecurityGroups"][0]["GroupId"]
    # Re-save now that the target group is known.
    save("instance.log", json.dumps({"InstanceId": instances[0]["InstanceId"],
                                     "GroupId": GROUP, "Region": REGION}))
    with urllib.request.urlopen("https://checkip.amazonaws.com", timeout=15) as response:
        operator_ip = response.read().decode().strip()
    CIDR = str(ipaddress.IPv4Address(operator_ip)) + "/32"
    BASELINE = rules("sg-before")
    sha = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=REPO, text=True).strip()
    run("archive", ["git", "archive", "--format=tar.gz", "-o", str(PRIVATE / "source.tar.gz"), sha], cwd=REPO)
    (PRIVATE / "source").mkdir()
    with tarfile.open(PRIVATE / "source.tar.gz") as archive:
        archive.extractall(PRIVATE / "source", filter="data")
    run("vm-directory", SSH + ["umask 077; test ! -e " + REMOTE + " && mkdir -p " + REMOTE + "/source"])
    CREATED = True
    private_write(REMOTE + "/source.tar.gz", (PRIVATE / "source.tar.gz").read_bytes())
    private_write(REMOTE + "/head.sha", (sha + "\n").encode())
    private_write(REMOTE + "/vm.py", (HERE / "vm.py").read_bytes())
    run("vm-extract", SSH + ["tar -xzf " + REMOTE + "/source.tar.gz -C " + REMOTE + "/source"])
    remote("baseline")
    remote("provision", HOST)
    remote("build")
    remote("start")
    STARTED = True
    env_bytes = private_read(REMOTE + "/source/backend/deploy/tenant/state/env/tep1215.env")
    values = dict(l.split("=", 1) for l in env_bytes.decode().splitlines() if "=" in l and not l.startswith("#"))
    SECRETS.extend(v.strip("\"'") for k, v in values.items()
                   if re.search("SECRET|PASSWORD|TOKEN|KEY|DB_URL", k))
    local_state = PRIVATE / "source/backend/deploy/tenant/state"
    (local_state / "env").mkdir(parents=True, exist_ok=True)
    (local_state / "env/tep1215.env").write_bytes(env_bytes)
    (local_state / "tenants.tsv").write_bytes(private_read(REMOTE + "/source/backend/deploy/tenant/state/tenants.tsv"))
    OPEN_ATTEMPTED = True
    firewall("endpoint")
    changed_env = (local_state / "env/tep1215.env").read_bytes()
    assert ("GAMESERVER_PUBLIC_ADDR=" + HOST + ":" + values["GAMESERVER_CONTAINER_PORT"]).encode() in changed_env
    private_write(REMOTE + "/source/backend/deploy/tenant/state/env/tep1215.env", changed_env)
    during = rules("sg-open")
    added = [r for r in during if r not in BASELINE]
    expected = {("tcp", int(values["GATEWAY_CONTAINER_PORT"])),
                ("udp", int(values["GAMESERVER_CONTAINER_PORT"])),
                ("tcp", int(values["NAKAMA_HTTP_PORT"]))}
    assert len(added) == 3 and {(r["IpProtocol"], r["FromPort"]) for r in added} == expected
    assert all(r["FromPort"] == r["ToPort"] and r["CidrIpv4"] == CIDR for r in added)
    assert all(r in during for r in BASELINE)
    save("firewall-check.json", json.dumps({"added": added, "added_count": 3,
         "existing_rules_unchanged": True, "indices": [0, 2, 8], "head": sha}, indent=2))
    remote("restart")
    remote("status")
    base = int(values["GATEWAY_CONTAINER_PORT"])
    with concurrent.futures.ThreadPoolExecutor(max_workers=18) as pool:
        probes = list(pool.map(probe, range(base, base + 18)))
    save("outside-tcp.json", json.dumps(probes, indent=2))
    context = ssl._create_unverified_context()
    with urllib.request.urlopen("https://" + HOST + ":" + values["NAKAMA_HTTP_PORT"] + "/healthcheck",
                                context=context, timeout=10) as response:
        save("outside-nakama.json", json.dumps({"status": response.status, "body": response.read().decode()}))
        assert response.status == 200
    cert_path = values["TLS_DIR"].strip("\"'")
    if not cert_path.startswith("/"):
        cert_path = REMOTE + "/source/backend/deploy/" + cert_path
    cert = PRIVATE / "tenant.crt"
    cert.write_bytes(private_read(cert_path + "/tls.crt"))
    smoke = PRIVATE / "smoketest.exe"
    run("smoketest-build", ["go", "build", "-o", str(smoke), "./cmd/smoketest"],
        cwd=PRIVATE / "source/backend/smoketest")
    env = os.environ.copy()
    env.update({k: values[k].strip("\"'") for k in ("JWT_SECRET", "NAKAMA_SERVER_KEY", "TRANSPORT_KEY")})
    env.update(SMOKE_SEALED="1", SMOKE_ENCODING="proto")
    output = run("outside-smoke", [str(smoke), "-nakama-url", "https://" + HOST + ":" + values["NAKAMA_HTTP_PORT"],
        "-gateway-addr", HOST + ":" + values["GATEWAY_CONTAINER_PORT"],
        "-map-id", values["GAMESERVER_MAP_ID"], "-nakama-tls-cert", str(cert), "-gateway-tls-cert", str(cert)], env=env)
    assert "SMOKE=PASS" in output and "sealed=true" in output
    assert probes[0]["result"] == probes[8]["result"] == "connected"
    assert all(r["result"] != "connected" for i, r in enumerate(probes) if i not in (0, 8))
except Exception as exc:
    failure = repr(exc)
    save("failure.log", failure)
    print(scrub(failure), flush=True)
finally:
    cleanup_errors = []
    if CREATED:
        try:
            remote("stop")
            if OPEN_ATTEMPTED:
                firewall("deprovision")
            remote("retire")
        except Exception as exc:
            cleanup_errors.append(repr(exc))
    if BASELINE is not None:
        try:
            after = rules("sg-after")
            save("sg-equality.json", json.dumps({"before_count": len(BASELINE), "after_count": len(after),
                                                  "exact_equality": after == BASELINE}, indent=2))
            assert after == BASELINE
        except Exception as exc:
            cleanup_errors.append(repr(exc))
    if CREATED and not cleanup_errors:
        try:
            run("vm-purge", SSH + ["sudo -n python3 " + REMOTE + "/vm.py purge"])
        except Exception as exc:
            cleanup_errors.append(repr(exc))
    save("result.json", json.dumps({"failure": failure, "cleanup_errors": cleanup_errors,
                                    "private_operator_directory": str(PRIVATE)}, indent=2))
    print("private_operator_directory=" + str(PRIVATE), flush=True)
    print("cleanup_errors=" + str(len(cleanup_errors)), flush=True)
    # A separate operator check removes this exact private path after reviewing cleanup.
    if failure or cleanup_errors:
        sys.exit(1)
