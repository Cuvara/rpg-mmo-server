#!/usr/bin/env python3
"""Q2 co-host session 5 controller with cgroup samplers and a measured sampler-share arm.

Usage: session5.py            run preflight, setup, smoke, the registered arms and teardown
       session5.py --plan     print the generator plan for every arm offline (fake address), no AWS/SSH

Reuses the session-2/3 AWS, SSH, hold, tenant and cleanup plumbing (session2.py, session3.py,
remote3.py) unchanged, and replaces the arm helpers that failed in session 3 (record section 8):
standard-gen5.sh (explicit targets, process-count guard), standard-arm5.sh (adds cpu.stat, gamestate
connections, snapshots-sent, 53300 scan) and host-sampler5.py. Per A3.2 this controller prints no
COMPLETE and no verdict: it records what ran, and analyze5.py decides validity and repeats.
The evidence mask is fixed so 12-digit float fractions are no longer replaced (section 8.2).
"""
import datetime as dt
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import subprocess as sp
import sys
import time
import traceback

sys.dont_write_bytecode = True

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
import session3 as s3  # noqa: E402  (patches session2/preflight for A2; must import first)
import analyze5  # noqa: E402

P = s3.previous.p
PREV = s3.previous


# The commit that registered section 11.  Q2CO_PREREG_COMMIT may name a later
# anchor commit (a pre-data helper fix, attempt notes in session5-1); section 11
# must still equal this commit's section 11 byte for byte.
REGISTRATION_COMMIT = "43f9c8d8e55c07bee15c8eaf1cc7317bd299262d"


def preregistration_commit():
    value = os.environ.get("Q2CO_PREREG_COMMIT")
    if value:
        return value.strip()
    proc = sp.run(["git", "log", "-1", "--format=%H", "-G", "^## 11[.] Session 5 pre-registration", "--", str(P.RECORD)],
                  capture_output=True, text=True, cwd=PREV.REPO)
    return proc.stdout.strip()


PREREG_COMMIT = preregistration_commit()
SHORTSHA = PREREG_COMMIT[:7]
s3.SOURCE = PREREG_COMMIT
PREV.SOURCE = PREREG_COMMIT
s3.BASE = PREV.BASE = "/home/ubuntu/q2co-session5-" + SHORTSHA
RESULTS_ROOT = PREV.REPO / ("backend/loadtest/results/2026-12-22-q2co-" + SHORTSHA)
s3.RESULTS = PREV.RESULTS = P.RESULTS = RESULTS_ROOT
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
    # Bracketed IPv6 values in diagnostic text; numeric timestamps and floats
    # deliberately remain untouched (section 8.2).
    value = re.sub(r"\[(?:[0-9a-fA-F]{0,4}:){2,}[0-9a-fA-F:]*\]", "[<addr>]", value)
    return value.replace("localhost", "<local>")


P.mask = mask


def now():
    return dt.datetime.now(dt.timezone.utc)


def next_attempt():
    n = 1
    while (s3.RESULTS / f"session5-{n}").exists():
        n += 1
    return s3.RESULTS / f"session5-{n}"


def refuse_existing_results():
    if not PREREG_COMMIT or len(PREREG_COMMIT) < 7:
        raise PREV.Blocked("pre-registration commit is missing")
    if sp.run(["git", "merge-base", "--is-ancestor", PREREG_COMMIT, "HEAD"]).returncode != 0:
        raise PREV.Blocked("pre-registration commit is not an ancestor of HEAD")
    if sp.run(["git", "merge-base", "--is-ancestor", REGISTRATION_COMMIT, PREREG_COMMIT]).returncode != 0:
        raise PREV.Blocked("anchor commit does not descend from the section 11 registration commit")
    marker = b"## 11. Session 5 pre-registration (2026-12-22, before any session 5 data)"

    def section11(blob):
        return blob.split(marker, 1)[1].split(b"\n## 12.", 1)[0].replace(b"\r\n", b"\n").strip()
    current_record = (PREV.REPO / P.RECORD).read_bytes()
    PREV.require(marker in current_record, "record contains no session 5 pre-registration")
    for ref in (REGISTRATION_COMMIT, PREREG_COMMIT):
        committed = sp.run(["git", "show", ref + ":" + P.RECORD], capture_output=True)
        PREV.require(committed.returncode == 0 and marker in committed.stdout, "commit contains no session 5 pre-registration")
        PREV.require(section11(committed.stdout) == section11(current_record),
                     "section 11 differs from the committed pre-registration " + ref[:7])
    for name in ("session5.py", "standard-arm5.sh", "standard-gen5.sh", "host-sampler5.py", "analyze5.py", "summarize5.py"):
        relative = (ROOT / name).relative_to(PREV.REPO).as_posix()
        archived = sp.run(["git", "show", PREREG_COMMIT + ":" + relative], capture_output=True)
        PREV.require(archived.returncode == 0 and archived.stdout.replace(b"\r\n", b"\n") == (ROOT / name).read_bytes().replace(b"\r\n", b"\n"),
                     "helper differs from pre-registration commit: " + name)
    # Section 11 wording: no session5-* results under 2026-12-22-q2co-<shortsha>/
    # of the anchor commit.  Earlier anchors' attempts stay in their own dirs.
    existing = [path for path in RESULTS_ROOT.glob("session5-*/*") if path.exists()]
    if existing:
        raise PREV.Blocked("session 5 evidence already exists for anchor %s; a rerun requires a new anchor commit" % SHORTSHA)


def check_smoke_window():
    current = now()
    early = current.replace(hour=9, minute=30, second=0, microsecond=0)
    late = current.replace(hour=16, minute=15, second=0, microsecond=0)
    if current < early:
        if current + dt.timedelta(seconds=TIMED_CAP_S + 45 * 60) > early:
            raise PREV.Blocked("nightly-smoke rule 2.5 item 3: 3 h cap would cross 09:30Z")
        branch = "teardown before 09:30Z"
    elif current < late:
        raise PREV.Blocked("nightly-smoke rule 2.5 item 3: start after 16:15Z or finish before 09:30Z")
    else:
        branch = "start after 16:15Z"
    return branch


def loopback_host():
    value = os.environ.get("Q2CO_LOOPBACK_HOST")
    if not value:
        raise PREV.Blocked("Q2CO_LOOPBACK_HOST is required; no default metrics address is supplied")
    return value


def arm_command(action, *args):
    return shlex.join(["env", "Q2CO_BASE=" + s3.BASE, "RPG_LOOPBACK_HOST=" + loopback_host(),
                       "bash", s3.BASE + "/standard-arm5.sh", action, *map(str, args)])


def preflight5(self):
    PREV.require(sp.run(["git", "branch", "--show-current"], capture_output=True, text=True).stdout.strip() ==
                 "test/measure/s9-vm-measure-q2c-cohost-rerun", "wrong branch")
    PREV.require(sp.run(["git", "rev-parse", PREREG_COMMIT], capture_output=True).returncode == 0,
                 "pre-registration commit is not available")
    PREV.write("session/source.json", {"at": now().isoformat(), "source_commit": PREREG_COMMIT,
                "registration_commit": REGISTRATION_COMMIT, "anchor_commit": PREREG_COMMIT})
    self.discover()
    PREV.require(self.server["State"]["Name"] == "running", "server not running")
    PREV.require(self.server["VpcId"] == self.generator["VpcId"] and
                 self.server["Placement"]["AvailabilityZone"] == self.generator["Placement"]["AvailabilityZone"],
                 "F11 generator: VPC/AZ mismatch")
    self.access(self.server, "server")
    deadline = time.monotonic() + 1800
    iteration = 0
    while True:
        iteration += 1
        facts = self.vm_facts("preflight-%d" % iteration)
        active = self.cd("preflight-%d" % iteration)
        holds = [key for key, value in facts["holds"].items() if value["present"]]
        if not active and not holds:
            break
        PREV.require(time.monotonic() < deadline, "F3 hold/cd: occupied for 30 minutes")
        self.event("preflight-wait", hold_paths=holds, active_cd=len(active))
        time.sleep(30)
    self.facts = facts
    PREV.require(self.generator["State"]["Name"] == "stopped", "F11 generator: occupied")
    PREV.require(all(not value["stdout"].strip() for value in facts["tenant_objects"].values()), "F2 id-in-use: Docker objects")
    meta = [c for c in facts["containers"] if c["project"] == "rpg-mmo-meta"]
    PREV.require(meta, "F4 meta-unhealthy: no containers")
    for container in meta:
        one_shot = container["service"] in ("postgres-game-roles", "minio-buckets")
        healthy = container["status"] == "running" and container["health"] in (None, "healthy")
        if one_shot:
            healthy = container["status"] == "exited" and container["exit_code"] == 0
        PREV.require(healthy and container["restart_count"] == 0 and not container["oom_killed"],
                     "F4 meta-unhealthy: " + container["service"])
    events = facts["meta_events_last_hour"]
    PREV.require(events["exit"] == 0 and not any(event["action"] in ("die", "restart", "oom", "destroy") for event in events["events"]),
                 "F4 meta-unhealthy: recent event")
    for service, tag in (("gameserver", "rpg-mmo/gameserver-dotnet:dev"), ("gateway", "rpg-mmo/gateway:dev")):
        dev = [container for container in facts["containers"] if container["name"] == "rpg-" + service]
        PREV.require(len(dev) == 1 and facts["images"][tag]["present"] and dev[0]["image_id"] == facts["images"][tag]["id"],
                     "F5 image: " + service)
    PREV.require(all(image["present"] for image in facts["images"].values()), "F5 image: required tag missing")
    PREV.require("ActiveState=active" in facts["burn_in_timer"]["stdout"], "burn-in timer inactive")
    PREV.require(facts["memory_kib"]["MemAvailable"] >= 1500 * 1024, "F7 memory")
    PREV.require(facts["disk"]["available_bytes"] >= 1.5 * 1024**3, "F8 disk")
    PREV.require(all(facts["tools"].values()), "F10 tooling")
    self.event("preflight-passed", conditions="F3,F4,F5,F7,F8,F10,F11", meta_containers=len(meta))


PREV.Session.preflight = preflight5


def server_setup5(self):
    self.hold("renew", "before-server-setup")
    self.ssh(self.server, "mkdir -m 700 " + shlex.quote(s3.BASE))
    self.remote_created = True
    self.shell(self.server, "mkdir -m 700 " + shlex.quote(s3.BASE + "/src"))
    archive = PREV.run(["git", "archive", PREREG_COMMIT, "backend/deploy"])
    PREV.require(archive.returncode == 0, "source archive failed")
    self.ssh(self.server, "tar -xf - -C " + shlex.quote(s3.BASE + "/src"), archive.stdout)
    self.put(self.server, "remote.py", (ROOT / "remote.py").read_bytes())
    remote_source = (ROOT / "remote3.py").read_text(encoding="utf-8")
    # Historical source remains immutable; only the scratch-root assertion in
    # this uploaded copy is rebound to the new session root.
    remote_source = remote_source.replace("EXPECTED = Path('/home/ubuntu/q2co-session3-fb78ea4')", "EXPECTED = Path(" + repr(s3.BASE) + ")")
    self.put(self.server, "remote3.py", remote_source.encode("utf-8"))
    setup = self.remote("setup", check=False)
    PREV.write("session/server-setup-output.json", {"at": now().isoformat(), "exit": setup.returncode,
               "stdout": setup.stdout.decode(errors="replace"), "stderr": setup.stderr.decode(errors="replace")})
    PREV.require(setup.returncode == 0, "server setup precondition failed: " + setup.stderr.decode(errors="replace")[-2000:])
    return json.loads(setup.stdout)


PREV.Session.server_setup = server_setup5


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
        self.timed_mono = None

    def check_budget(self):
        current = now()
        cutoff = current.replace(hour=9, minute=15, second=0, microsecond=0)
        if current.hour >= 16:
            cutoff += dt.timedelta(days=1)
        PREV.require(current + dt.timedelta(seconds=ARM_BUDGET_S) < cutoff,
                     "nightly-smoke guard: reserve 15 min for purge before 09:30Z")
        if self.timed_mono is not None:
            PREV.require(time.monotonic() + ARM_BUDGET_S < self.timed_mono + TIMED_CAP_S,
                         "operational stop: three-hour timed cap")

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

    def salvage(self, run_id):
        """Pull the server and generator run directories after a failed run; never raises."""
        for instance, side in ((self.s.server, "server"), (self.s.generator, "generator")):
            try:
                self.s.pull(instance, s3.BASE + "/runs/" + run_id, side + "/" + run_id)
                self.s.event("salvage-pulled", run=run_id, side=side)
            except Exception as exc:
                self.s.event("salvage-error", run=run_id, side=side, error=P.mask(repr(exc)))

    def run_one(self, run_id, cd_label=None, mode="all"):
        sp_ = analyze5.spec(run_id)
        self.check_budget()
        self.cd_wait("run-" + run_id)
        self.check_budget()
        self.s.hold("renew", "before-" + run_id)
        start = self.s.ssh(self.s.server, arm_command("run-start", run_id, mode), check=False, timeout=90)
        PREV.require(start.returncode == 0, "run-start failed: " + start.stderr.decode(errors="replace")[-1800:])
        time.sleep(10)
        gen_cmd = "Q2CO_BASE=%s GS_HOST=%s bash %s/standard-gen5.sh %s %d %d %d %s" % (
            s3.BASE,
            self.s.server["PrivateIpAddress"], s3.BASE, run_id, sp_["players"], sp_["seconds"], len(sp_["loaded"]),
            " ".join(targets(sp_["loaded"], self.ports)) or "")
        # The SSH task only runs the generator shell.  One extra generator read
        # obtains its UTC start so the server's two procfs captures bracket the
        # same window; there is no server-side SSH polling during the window.
        # A stop inside the window must not lose the run's evidence: the except
        # path pulls both run directories before re-raising (attempt
        # fcc25a6/session5-1 lost its smoke directory).  The normal path is unchanged.
        try:
            with ThreadPoolExecutor(max_workers=1) as executor:
                future = executor.submit(self.s.ssh, self.s.generator, gen_cmd, check=False, timeout=sp_["seconds"] + 150)
                try:
                    query = "import pathlib,time; p=pathlib.Path(" + repr(s3.BASE + "/runs/" + run_id + "/generator-start-utc.txt") + "); "
                    # `date > file` creates the file before it writes the line, so a read
                    # can see it empty (attempt fcc25a6/session5-1: ValueError('') from
                    # ts('')).  Only a complete line counts; the bound is 30 s, not 10 s,
                    # because the generator takes about 9 s to reach the marker.
                    query += ("\nfor _ in range(300):\n t=p.read_text() if p.is_file() else ''\n"
                              " if t.endswith('\\n') and t.strip(): print(t.strip()); break\n time.sleep(.1)\n"
                              "else: raise RuntimeError('generator start marker missing')\n")
                    stamp = self.s.ssh(self.s.generator, "python3 -", query.encode(), timeout=45).stdout.decode().strip()
                    PREV.require(bool(stamp), "generator start marker empty")
                    cpu_start = analyze5.D.ts(stamp) + dt.timedelta(seconds=5 + sp_["players"] / 20)
                    duration = sp_["seconds"] if sp_["loaded"] else 60
                    self.s.ssh(self.s.server, arm_command("window", run_id, cpu_start.isoformat(), duration), timeout=20)
                    gen = future.result(timeout=sp_["seconds"] + 160)
                finally:
                    stop = self.s.ssh(self.s.server, arm_command("run-stop", run_id), check=False, timeout=90)
            after_cd = self.s.cd("after-" + run_id)
            self.cd_by_run[run_id] = bool(after_cd)
            self.s.pull(self.s.server, s3.BASE + "/runs/" + run_id, "server/" + run_id)
            self.s.pull(self.s.generator, s3.BASE + "/runs/" + run_id, "generator/" + run_id)
        except BaseException:
            self.salvage(run_id)
            raise
        PREV.write("server/" + run_id + "/helper-exits.json",
                   {"start": start.returncode, "generator": gen.returncode, "stop": stop.returncode})
        self.s.ssh(self.s.server, "rm -rf %s/runs/%s" % (s3.BASE, run_id), check=False)
        self.s.ssh(self.s.generator, "rm -rf %s/runs/%s" % (s3.BASE, run_id), check=False)
        PREV.write("session/gen-stderr-%s.txt" % run_id, gen.stderr.decode(errors="replace") or "(empty)\n")
        result = analyze5.analyze_run(self.attempt, run_id, self.cd_by_run[run_id])
        if gen.returncode or stop.returncode:
            result["invalid"].append("helper exit: generator=%s run-stop=%s" % (gen.returncode, stop.returncode))
            result["valid"] = False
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
            rid = "q2co-20261222-s5-smoke-" + label
            r = self.run_one(rid)
            mine = r["per_map"]["map01" if label == "m01" else "map02"]
            pr = r["processes"].get(label, {})
            # Section 11.1 registers only sample-count gates for the F14 smoke, not the
            # P10 received ratio.  On a 15 s window the snapshots_sent delta between the
            # first and last in-window 1 Hz scrapes spans 14 s (15/14 = 1.071, attempt
            # 994f2b4/session5-1), so that one item is not a smoke failure; every other
            # INVALID reason still is.  Timed arms keep the analyzer's validity unchanged.
            smoke_invalid = [reason for reason in r["invalid"] if not reason.startswith("3.5 received ratio ")]
            ok = (not smoke_invalid and pr.get("joined") == 5 and pr.get("sealed") == 5 and pr.get("verified") == 5 and pr.get("failed") == 0
                  and mine["players_peak"] == 5 and r["per_map"][other]["players_peak"] == 0
                  and mine["map_id"] == want_map and mine["sealed_required"] is True
                  and mine["sim_critical_hz"] == 60 and mine["sim_world_hz"] == 15)
            PREV.write("tenant/smoke-%s.json" % label, {"at": now().isoformat(), "ok": ok, "process": pr,
                       "analyzer_invalid": r["invalid"], "smoke_invalid": smoke_invalid,
                       "target": {k: mine[k] for k in ("players_peak", "map_id", "sealed_required", "sim_critical_hz", "sim_world_hz")},
                       "other_players_peak": r["per_map"][other]["players_peak"]})
            if not ok:
                raise PREV.Blocked("F14 smoke/shape failed on " + label)

    def arm(self, arm, k_used):
        """Run one registered slot of `arm`; repeat once if INVALID (3.5)."""
        for attempt in (1, 2):
            k_used[arm] = k_used.get(arm, 0) + 1
            rid = "q2co-20261222-s5-%s-r%d" % (arm, k_used[arm])
            r = self.run_one(rid, mode="ns" if arm == "ns" else "all")
            if r["valid"]:
                return
            self.s.event("run-invalid", run=rid, reasons=r["invalid"], repeat=attempt == 1)
        raise PREV.Blocked("operational stop: second INVALID run of one %s slot" % arm)

    def timed(self):
        self.timed_start = now()
        self.timed_mono = time.monotonic()
        PREV.write("session/timed-start.txt", self.timed_start.isoformat() + "\n")
        k = {}
        # The sampler-share arm is interleaved around the ordinary control: ns has
        # only vmstat and /proc/stat, c0 has all samplers and no players.
        self.arm("ns", k)
        self.arm("c0", k)
        for _ in range(3):
            self.arm("A", k)
            self.arm("B", k)
        if time.monotonic() - self.timed_mono < AP_CAP_S and time.monotonic() + 3 * ARM_BUDGET_S < self.timed_mono + TIMED_CAP_S:
            self.arm("Ap", k)
        else:
            self.s.event("ap-skipped", reason="timed phase over 2 h")
        self.arm("c0", k)
        self.arm("ns", k)
        PREV.write("session/timed-end.txt", now().isoformat() + "\n")


def put_helpers(session):
    for name in ("standard-arm5.sh", "host-sampler5.py"):
        session.put(session.server, name, (ROOT / name).read_bytes())
    session.put(session.generator, "standard-gen5.sh", (ROOT / "standard-gen5.sh").read_bytes())
    session.put(session.generator, "host-sampler5.py", (ROOT / "host-sampler5.py").read_bytes())


def source_equivalence():
    # backend/loadtest/results/ changes with every evidence commit; the generator source is cmd/, load/, go.mod, go.sum.
    trees = ("backend/deploy", "backend/shared", "backend/loadtest/cmd", "backend/loadtest/load",
             "backend/loadtest/go.mod", "backend/loadtest/go.sum")
    rows = {}
    for ref in ("HEAD", s3.SOURCE):
        for tree in trees:
            rows[ref + ":" + tree] = sp.run(["git", "rev-parse", ref + ":" + tree], capture_output=True, text=True).stdout.strip()
    equal = all(rows["HEAD:" + t] == rows[s3.SOURCE + ":" + t] and rows[s3.SOURCE + ":" + t] for t in trees)
    PREV.write("session/source-trees.json", {"at": now().isoformat(), "trees": rows, "equal": equal})
    if not equal:
        raise PREV.Blocked("source trees differ from the pre-registration commit")


def execute():
    os.chdir(PREV.REPO)
    for name in ("RPG_VM_SSH_KEY", "Q2CO_OPERATOR_CIDR", "Q2CO_LOOPBACK_HOST"):
        PREV.require(bool(os.environ.get(name)), name + " is required; session 5 supplies no default secret or address")
    refuse_existing_results()
    attempt = next_attempt()
    P.RESULTS = attempt
    s3.previous.RESULTS = attempt
    session = PREV.Session()
    runner = Runner(session, attempt)
    outcome, reason = "RAN", None
    try:
        PREV.require("--leave-generator-running" not in sys.argv, "session 5 requires stopped-generator teardown")
        source_equivalence()
        session.preflight()
        for token in (os.environ.get("RPG_VM_SSH_KEY"), os.environ.get("Q2CO_OPERATOR_CIDR"), loopback_host()):
            if token:
                P.KNOWN.add(token)
        window_branch = check_smoke_window()
        PREV.write("session/nightly-window-check.json", {"at": now().isoformat(), "rule": "2.5 item 3",
                    "branch": window_branch, "timed_cap_seconds": TIMED_CAP_S})
        # preflight already read both hold paths; this explicit check is kept next
        # to the take so a stale hold can never be overwritten.
        holds = [key for key, value in (session.facts or {}).get("holds", {}).items() if value["present"]]
        PREV.require(not holds, "deploy hold is occupied: " + ",".join(holds))
        PREV.write("session/hold-free-before-take.json", {"at": now().isoformat(), "holds": holds, "free": True})
        session.check_clock(session.server, "server-setup")
        session.hold("take", "taken")
        blob = session.build()
        session.hold("renew", "before-generator")
        session.add_rule(session.generator, "tcp", 22, PREV.operator_cidr(), "generator-ssh-prestart")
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
        # Pre-tenant host busy (section 11.2 context, no gate): session 4 never
        # recorded it (offline analysis 2026-12-21-q2co-fb78ea4/session4-offline-overruns).
        # 61 one-second vmstat rows; the first row is since-boot and is dropped by summarize5.py.
        pre_tenant = session.ssh(session.server, "vmstat -t 1 61", timeout=120, check=False)
        PREV.write("session/pre-tenant-server-vmstat.log", pre_tenant.stdout.decode(errors="replace"))
        session.hold("renew", "before-provision")
        check_smoke_window()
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
        started = session.remote("start", check=False, timeout=330)
        PREV.write("tenant/start-output.json", {"at": now().isoformat(), "exit": started.returncode,
                   "start_to_ready_s": round(time.monotonic() - t0, 1),
                   "stdout": started.stdout.decode(errors="replace"), "stderr": started.stderr.decode(errors="replace")})
        if started.returncode or time.monotonic() - t0 > 300:
            raise PREV.Blocked("operational stop: tenant not ready")
        session.vm_facts("tenant-ready")
        runner.ports = [int(x) for x in session.ssh(session.server, arm_command("ports")).stdout.split()]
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
            rid = "q2co-20261222-s5-%s-plan" % arm
            loaded = analyze5.spec("q2co-20261222-s5-%s-r1" % arm)["loaded"]
            out = session.ssh(session.generator, "Q2CO_BASE=%s GS_HOST=%s bash %s/standard-gen5.sh --plan %s 25 60 %d %s" % (
                s3.BASE,
                session.server["PrivateIpAddress"], s3.BASE, rid, len(loaded), " ".join(targets(loaded, runner.ports))))
            plan.append(out.stdout.decode())
        PREV.write("session/generator-plan.txt", "\n".join(plan))
        runner.smoke()
        runner.timed()
    except Exception as exc:
        # repr, not str: ValueError('') gave an empty reason in attempt fcc25a6/session5-1.
        outcome, reason = "STOPPED", P.mask(repr(exc))
        PREV.write("session/stop-traceback.txt", P.mask(traceback.format_exc()))
        session.event("stopped", reason=reason, exception_type=type(exc).__name__)
    finally:
        PREV.write("session/cd-by-run.json", runner.cd_by_run)
        if session.remote_created:
            try:
                # The exact session directory is the only root searched.  Each
                # stop verifies PID starttime and cannot signal a reused PID.
                script = "from pathlib import Path\nimport subprocess\nroot=Path(" + repr(s3.BASE) + ")\n"
                script += "\nfor out in (root/'runs').glob('*'):\n subprocess.run(['sudo','-n','python3',str(root/'host-sampler5.py'),'--stop',str(out)],check=True)\n"
                session.ssh(session.server, "python3 -", script.encode(), timeout=90)
            except Exception as exc:
                session.cleanup_errors.append({"step": "sampler-stop", "error": P.mask(str(exc))})
        if session.generator and session.generator_dir_created:
            try:
                session.ssh(session.generator, "find %s/env -type f -exec shred -u {} + 2>/dev/null || true" % s3.BASE, check=False)
            except Exception:
                pass
        session.cleanup()
        PREV.write("session/controller-result.json", {"at": now().isoformat(), "controller": outcome, "reason": reason,
                   "runs": runner.ran, "cleanup_errors": session.cleanup_errors,
                   "note": "no verdict here (A3.2); validity and rules are in analyze5.py output and the record"})
    print(outcome, reason or "", flush=True)


def offline_plan():
    """Exercise standard-gen5.sh --plan and the guard locally with a fake address and ports."""
    ports = [20002, 20003, 20018, 20019]
    # The script is fed on stdin (`bash -s`), so no Windows/WSL/Git-Bash path
    # translation is needed.  Variables are set inside the bash command because
    # the Windows `bash` launcher may not forward the parent environment.  The
    # VM command remains env-driven and has no default address or key.
    script = (ROOT / "standard-gen5.sh").read_bytes().replace(b"\r\n", b"\n").decode("utf-8")
    env = dict(os.environ, GS_HOST="<generator-target>", Q2CO_BASE="/tmp/q2co-session5-plan")

    def plan_cmd(args):
        return ["bash", "-c", "Q2CO_BASE=/tmp/q2co-session5-plan GS_HOST='<generator-target>' bash -s -- " + shlex.join(args)]
    for arm in ("ns", "c0", "A", "B", "Ap"):
        s = analyze5.spec("q2co-20261222-s5-%s-r1" % arm)
        args = ["--plan", "q2co-20261222-s5-%s-r1" % arm, str(s["players"]), str(s["seconds"]),
                str(len(s["loaded"])), *targets(s["loaded"], ports)]
        p = sp.run(plan_cmd(args), input=script, capture_output=True, text=True, env=env, cwd=PREV.REPO)
        print("##", arm, "exit", p.returncode)
        print(p.stdout, p.stderr, end="")
        if p.returncode or "planned processes: %d (expected %d)" % (len(s["loaded"]), len(s["loaded"])) not in p.stdout:
            raise RuntimeError("offline generator plan failed for " + arm)
    p = sp.run(plan_cmd(["--plan", "x", "25", "60", "2", *targets(["m01"], ports)]),
               input=script, capture_output=True, text=True, env=env, cwd=PREV.REPO)
    print("## guard: B with one target -> exit", p.returncode, p.stderr.strip())
    if p.returncode != 3:
        raise RuntimeError("A3.1 process-count guard failed")


if __name__ == "__main__":
    if "--selftest" in sys.argv:
        import importlib.util
        sampler_spec = importlib.util.spec_from_file_location("host_sampler5", ROOT / "host-sampler5.py")
        sampler = importlib.util.module_from_spec(sampler_spec)
        sampler_spec.loader.exec_module(sampler)
        offline_plan()
        sampler.selftest()
        analyze5.fixture_selftest()
    elif "--plan" in sys.argv:
        offline_plan()
    else:
        execute()
