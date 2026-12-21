#!/usr/bin/env python3
"""Q2 co-host session 4 controller: the registered design plus amendments A1, A2 and A3.

Usage: session4.py            run preflight, setup, smoke, the registered arms and teardown
       session4.py --plan     print the generator plan for every arm offline (fake address), no AWS/SSH

Reuses the session-2/3 AWS, SSH, hold, tenant and cleanup plumbing (session2.py, session3.py,
remote3.py) unchanged, and replaces the arm helpers that failed in session 3 (record section 8):
standard-gen4.sh (explicit targets, process-count guard), standard-arm4.sh (adds cpu.stat, gamestate
connections, snapshots-sent, 53300 scan) and host-sampler4.py. Per A3.2 this controller prints no
COMPLETE and no verdict: it records what ran, and analyze4.py decides validity and repeats.
The evidence mask is fixed so 12-digit float fractions are no longer replaced (section 8.2).
"""
import datetime as dt
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import subprocess as sp
import sys
import time
import urllib.request

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
import session3 as s3  # noqa: E402  (patches session2/preflight for A2; must import first)
import analyze4  # noqa: E402

P = s3.previous.p
PREV = s3.previous
DEADLINE = dt.datetime(2026, 12, 21, 9, 30, tzinfo=dt.timezone.utc)   # all load done before 09:30Z
ARM_BUDGET_S = 240
TIMED_CAP_S = 3 * 3600
AP_CAP_S = 2 * 3600


def mask(value):
    for token in sorted(P.KNOWN, key=len, reverse=True):
        if token:
            value = value.replace(token, "<identifier>")
    value = re.sub(r"(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d.])", "<addr>", value)
    value = re.sub(r"\b(?:i|eni|vpc|subnet|vol|sg|sgr)-[0-9a-f]{8,}\b", "<resource>", value)
    value = re.sub(r"(?<![\d.])\d{12}(?![\d.])", "<account>", value)   # not a float fraction (section 8.2)
    value = re.sub(r"\bip-(?:\d+-){3}\d+(?:\.[\w.-]+)?\b", "<host>", value)
    value = re.sub(r"\b[\w.-]+\.(?:compute\.internal|amazonaws\.com)\b", "<dns>", value)
    return value.replace("localhost", "<local>")


P.mask = mask


def now():
    return dt.datetime.now(dt.timezone.utc)


def next_attempt():
    n = 1
    while (s3.RESULTS / f"session4-{n}").exists():
        n += 1
    return s3.RESULTS / f"session4-{n}"


def targets(arm_loaded, ports):
    udp = {"m01": (ports[0], "map_01"), "m02": (ports[2], "map_02")}
    return ["%s:%d:%s" % (label, udp[label][0], udp[label][1]) for label in arm_loaded]


class Runner:
    def __init__(self, session, attempt):
        self.s, self.attempt = session, attempt
        self.ports = None
        self.cd_by_run = {}
        self.ran = []
        self.timed_start = None

    def cd_wait(self, label):
        deadline = time.monotonic() + 1800
        while True:
            active = self.s.cd(label)
            if not active:
                return
            if time.monotonic() > deadline:
                raise PREV.Blocked("operational stop: cd.yml active for 30 minutes")
            self.s.event("cd-wait", label=label, active=len(active))
            time.sleep(30)
            label = label + "-w"

    def run_one(self, run_id, cd_label=None):
        sp_ = analyze4.spec(run_id)
        if now() + dt.timedelta(seconds=ARM_BUDGET_S) > DEADLINE:
            raise PREV.Blocked("operational stop: run %s would end after 09:30Z" % run_id)
        self.s.hold("renew", "before-" + run_id)
        self.cd_wait("run-" + run_id)
        start = self.s.ssh(self.s.server, "bash %s/standard-arm4.sh run-start %s" % (s3.BASE, run_id), check=False, timeout=300)
        time.sleep(10)
        gen_cmd = "GS_HOST=%s bash %s/standard-gen4.sh %s %d %d %d %s" % (
            self.s.server["PrivateIpAddress"], s3.BASE, run_id, sp_["players"], sp_["seconds"], len(sp_["loaded"]),
            " ".join(targets(sp_["loaded"], self.ports)))
        gen = self.s.ssh(self.s.generator, gen_cmd, check=False, timeout=sp_["seconds"] + 240)
        stop = self.s.ssh(self.s.server, "bash %s/standard-arm4.sh run-stop %s" % (s3.BASE, run_id), check=False, timeout=180)
        after_cd = self.s.cd("after-" + run_id)
        self.cd_by_run[run_id] = bool(after_cd)
        self.s.pull(self.s.server, s3.BASE + "/runs/" + run_id, "server/" + run_id)
        self.s.pull(self.s.generator, s3.BASE + "/runs/" + run_id, "generator/" + run_id)
        self.s.ssh(self.s.server, "rm -rf %s/runs/%s" % (s3.BASE, run_id), check=False)
        self.s.ssh(self.s.generator, "rm -rf %s/runs/%s" % (s3.BASE, run_id), check=False)
        PREV.write("session/gen-stderr-%s.txt" % run_id, gen.stderr.decode(errors="replace") or "(empty)\n")
        result = analyze4.analyze_run(self.attempt, run_id, self.cd_by_run[run_id])
        PREV.write("session/analysis-%s.json" % run_id, json.loads(json.dumps(result, default=str)))
        self.s.event("run-finished", run=run_id, start_exit=start.returncode, generator_exit=gen.returncode,
                     stop_exit=stop.returncode, processes_started=result.get("processes_started"),
                     result_files=sum(1 for v in result["processes"].values() if v.get("result")),
                     invalid=result["invalid"], stops=result["stops"])
        self.ran.append({"run": run_id, "generator_exit": gen.returncode, "invalid": result["invalid"], "stops": result["stops"]})
        if result["stops"]:
            raise PREV.Blocked("stop rule fired in %s: %s" % (run_id, "; ".join(result["stops"])))
        time.sleep(30)
        return result

    def smoke(self):
        for label, other, want_map in (("m01", "map02", "map_01"), ("m02", "map01", "map_02")):
            rid = "q2co-20261221-s4-smoke-" + label
            r = self.run_one(rid)
            mine = r["per_map"]["map01" if label == "m01" else "map02"]
            pr = r["processes"].get(label, {})
            ok = (pr.get("joined") == 5 and pr.get("sealed") == 5 and pr.get("verified") == 5 and pr.get("failed") == 0
                  and mine["players_peak"] == 5 and r["per_map"][other]["players_peak"] == 0
                  and mine["map_id"] == want_map and mine["sealed_required"] is True
                  and mine["sim_critical_hz"] == 60 and mine["sim_world_hz"] == 15)
            PREV.write("tenant/smoke-%s.json" % label, {"at": now().isoformat(), "ok": ok, "process": pr,
                       "target": {k: mine[k] for k in ("players_peak", "map_id", "sealed_required", "sim_critical_hz", "sim_world_hz")},
                       "other_players_peak": r["per_map"][other]["players_peak"]})
            if not ok:
                raise PREV.Blocked("F14 smoke/shape failed on " + label)

    def arm(self, arm, k_used):
        """Run one registered slot of `arm`; repeat once if INVALID (3.5)."""
        for attempt in (1, 2):
            k_used[arm] = k_used.get(arm, 0) + 1
            rid = "q2co-20261221-s4-%s-r%d" % (arm, k_used[arm])
            r = self.run_one(rid)
            if r["valid"]:
                return
            self.s.event("run-invalid", run=rid, reasons=r["invalid"], repeat=attempt == 1)
        raise PREV.Blocked("operational stop: second INVALID run of one %s slot" % arm)

    def timed(self):
        self.timed_start = now()
        PREV.write("session/timed-start.txt", self.timed_start.isoformat() + "\n")
        k = {}
        self.arm("c0", k)
        for _ in range(3):
            self.arm("A", k)
            self.arm("B", k)
        if (now() - self.timed_start).total_seconds() < AP_CAP_S and now() + dt.timedelta(seconds=2 * ARM_BUDGET_S) < DEADLINE:
            self.arm("Ap", k)
        else:
            self.s.event("ap-skipped", reason="timed phase over 2 h or too close to 09:30Z")
        self.arm("c0", k)
        PREV.write("session/timed-end.txt", now().isoformat() + "\n")


def put_helpers(session):
    for name in ("standard-arm4.sh", "host-sampler4.py"):
        session.put(session.server, name, (ROOT / name).read_bytes())
    session.put(session.generator, "standard-gen4.sh", (ROOT / "standard-gen4.sh").read_bytes())


def source_equivalence():
    # backend/loadtest/results/ changes with every evidence commit; the generator source is cmd/, load/, go.mod, go.sum.
    trees = ("backend/deploy", "backend/shared", "backend/loadtest/cmd", "backend/loadtest/load",
             "backend/loadtest/go.mod", "backend/loadtest/go.sum")
    rows = {}
    for ref in ("8ead4b86", s3.SOURCE):
        for tree in trees:
            rows[ref + ":" + tree] = sp.run(["git", "rev-parse", ref + ":" + tree], capture_output=True, text=True).stdout.strip()
    equal = all(rows["8ead4b86:" + t] == rows[s3.SOURCE + ":" + t] and rows[s3.SOURCE + ":" + t] for t in trees)
    PREV.write("session/source-trees.json", {"at": now().isoformat(), "trees": rows, "equal": equal})
    if not equal:
        raise PREV.Blocked("source trees differ from the pre-registration commit")


def execute():
    os.chdir(PREV.REPO)
    attempt = next_attempt()
    P.RESULTS = attempt
    s3.previous.RESULTS = attempt
    session = PREV.Session()
    runner = Runner(session, attempt)
    outcome, reason = "RAN", None
    try:
        source_equivalence()
        session.preflight()
        session.check_clock(session.server, "server-setup")
        session.hold("take", "taken")
        blob = session.build()
        session.hold("renew", "before-generator")
        with urllib.request.urlopen(os.environ["Q2CO_ADDRESS_DISCOVERY_URL"], timeout=20) as response:
            operator_ip = str(ipaddress.IPv4Address(response.read().decode().strip()))
        P.KNOWN.add(operator_ip)
        session.add_rule(session.generator, "tcp", 22, operator_ip + "/32", "generator-ssh-prestart")
        try:
            session.start_generator(blob)
        except Exception as exc:
            if "clock" not in str(exc).lower() or not session.started_generator:
                raise
            for _ in range(18):   # a fresh boot needs a short time to discipline NTP (session 3, run4)
                time.sleep(10)
                try:
                    session.check_clock(session.generator, "generator-retry")
                    break
                except Exception:
                    continue
            else:
                raise
            session.ssh(session.generator, "mkdir -m 700 " + shlex.quote(s3.BASE))
            session.generator_dir_created = True
            session.put(session.generator, "loadtest", blob)
            session.event("generator-ready-after-clock-wait", state="running")
        session.vm_facts("pre-tenant")
        setup = session.server_setup()
        put_helpers(session)
        session.hold("renew", "before-provision")
        for port in (setup["ports"][2], setup["ports"][18]):
            session.add_rule(session.server, "udp", port, session.generator["PrivateIpAddress"] + "/32", "game-udp")
        session.tenant_attempted = True
        provision = session.remote("provision", check=False)
        PREV.write("session/provision-output.json", {"at": now().isoformat(), "exit": provision.returncode,
                   "stdout": provision.stdout.decode(errors="replace"), "stderr": provision.stderr.decode(errors="replace")})
        if provision.returncode:
            raise PREV.Blocked("provision failed")
        session.hold("renew", "before-start")
        t0 = time.monotonic()
        started = session.remote("start", check=False, timeout=600)
        PREV.write("tenant/start-output.json", {"at": now().isoformat(), "exit": started.returncode,
                   "start_to_ready_s": round(time.monotonic() - t0, 1),
                   "stdout": started.stdout.decode(errors="replace"), "stderr": started.stderr.decode(errors="replace")})
        if started.returncode:
            raise PREV.Blocked("operational stop: tenant not ready")
        session.vm_facts("tenant-ready")
        runner.ports = [int(x) for x in session.ssh(session.server, "bash %s/standard-arm4.sh ports" % s3.BASE).stdout.split()]
        if len(runner.ports) != 4 or runner.ports != [setup["ports"][2], setup["ports"][3], setup["ports"][18], setup["ports"][19]]:
            raise PREV.Blocked("F9 port: registry ports differ from the setup plan")
        vals = dict(line.split("=", 1) for line in session.remote("secrets").stdout.decode().splitlines() if "=" in line)
        if set(vals) != {"JOIN_TOKEN_SECRET", "TRANSPORT_KEY"}:
            raise PREV.Blocked("tenant secrets incomplete")
        jwt = secrets.token_hex(32)
        P.KNOWN.update(vals.values())
        P.KNOWN.add(jwt)
        session.ssh(session.generator, "mkdir -p -m 700 %s/env" % s3.BASE)
        session.put(session.generator, "env/q2co.env", ("JOIN_TOKEN_SECRET=%s\nTRANSPORT_KEY=%s\nJWT_SECRET=%s\n" %
                    (vals["JOIN_TOKEN_SECRET"], vals["TRANSPORT_KEY"], jwt)).encode(), "600")
        del vals, jwt
        # Dry check of A3.1 on the generator itself: the planned commands, no process started.
        plan = []
        for arm in ("c0", "A", "B", "Ap"):
            rid = "q2co-20261221-s4-%s-plan" % arm
            loaded = analyze4.spec("q2co-20261221-s4-%s-r1" % arm)["loaded"]
            out = session.ssh(session.generator, "GS_HOST=%s bash %s/standard-gen4.sh --plan %s 25 60 %d %s" % (
                session.server["PrivateIpAddress"], s3.BASE, rid, len(loaded), " ".join(targets(loaded, runner.ports))))
            plan.append(out.stdout.decode())
        PREV.write("session/generator-plan.txt", "\n".join(plan))
        runner.smoke()
        runner.timed()
    except Exception as exc:
        outcome, reason = "STOPPED", P.mask(str(exc))
        session.event("stopped", reason=reason)
    finally:
        PREV.write("session/cd-by-run.json", runner.cd_by_run)
        if session.generator and session.generator_dir_created:
            try:
                session.ssh(session.generator, "find %s/env -type f -exec shred -u {} + 2>/dev/null || true" % s3.BASE, check=False)
            except Exception:
                pass
        session.cleanup()
        PREV.write("session/controller-result.json", {"at": now().isoformat(), "controller": outcome, "reason": reason,
                   "runs": runner.ran, "cleanup_errors": session.cleanup_errors,
                   "note": "no verdict here (A3.2); validity and rules are in analyze4.py output and the record"})
    print(outcome, reason or "", flush=True)


def offline_plan():
    """Exercise standard-gen4.sh --plan and the guard locally with a fake address and ports."""
    ports = [20002, 20003, 20018, 20019]
    gen = ROOT / "standard-gen4.sh"
    env = dict(os.environ, GS_HOST="192.0.2.10")
    for arm in ("c0", "A", "B", "Ap"):
        s = analyze4.spec("q2co-20261221-s4-%s-r1" % arm)
        argv = ["bash", str(gen), "--plan", "q2co-20261221-s4-%s-r1" % arm, str(s["players"]), str(s["seconds"]),
                str(len(s["loaded"])), *targets(s["loaded"], ports)]
        p = sp.run(argv, capture_output=True, text=True, env=env)
        print("##", arm, "exit", p.returncode)
        print(p.stdout.replace("192.0.2.10", "<addr>"), p.stderr, end="")
    p = sp.run(["bash", str(gen), "--plan", "x", "25", "60", "2", *targets(["m01"], ports)], capture_output=True, text=True, env=env)
    print("## guard: B with one target -> exit", p.returncode, p.stderr.strip())


if __name__ == "__main__":
    os.environ.setdefault("Q2CO_ADDRESS_DISCOVERY_URL", "https://checkip.amazonaws.com")
    if "--plan" in sys.argv:
        offline_plan()
    else:
        execute()
