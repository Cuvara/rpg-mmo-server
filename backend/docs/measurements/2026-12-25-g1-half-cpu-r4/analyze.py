#!/usr/bin/env python3
"""g1-r4 (2026-12-25): per-run validity and figures, per-level verdicts, brackets per shape.

Copy of 2026-12-23-g1-cpu-shapes-retry/analyze.py (never edited), reduced to the reversal arm and adapted to
backend/docs/measurements/2026-12-25-g1-half-cpu-r4.md: run-id prefix g1hc4-20261225- (no arm marker),
server = the `separate` host dir, generator = the `shared` host dir.

Fixed defects of the retry:
  - a level with fewer than three valid runs is `fail` (or `mixed`) as soon as one valid run fails the threshold:
    a level passes only if all three runs pass, so one failing run already makes it "first failing level at most
    this one". Only a level with no failing run and fewer than three runs is `incomplete`;
  - the anchor tie is `evaluated: false` (not `ties: false`) with fewer than three valid anchor runs;
  - the generator host's co-tenant snapshot before and after each run is read (restart, state or health change of
    a container present before and after = event; appeared or vanished containers are recorded as churn only);
  - runner state (Runner.Worker count, deploy hold set/cleared) per cell is read from shared/runners/ and recorded;
  - a run INVALID only because the generator is starved or overloaded is `generator_bound` (stop rule (h)).

Usage:
  analyze.py <results dir> [--json summary.json] [--run <run id>]

<results dir> is backend/loadtest/results/2026-12-25-g1-half-cpu-r4/<sha>/. Evidence is named by host:
  separate/<run>/  (server)    status-1hz.ndjson metrics-1hz.log metrics-after.txt cpu-stat.log docker-stats.log
                               server-vmstat.log container-before.txt container-after.txt ready.txt
                               cotenants-before.txt cotenants-after.txt gate-<n>-vmstat.log gate-<n>-loadavg.txt
  shared/<run>/    (generator) result.json loadtest-stdout.txt loadgen-vmstat.log loadtest-proc.log
                               generator-start-utc.txt generator-end-utc.txt chrony-before.txt chrony-after.txt
                               cotenants-before.txt cotenants-after.txt
  separate/session/image.txt   id=<image id> revision=<sha> (server-arm.sh setup on that host)
  shared/runners/<run>-before|paused|after.txt   runner state around each cell

Rules: backend/docs/measurements/2026-12-25-g1-half-cpu-r4.md (validity, level and bracket rules).
Figures as the I1 and G1 A/B analyzers: the measured window is [started + ramp + warmup, +60 s];
tick quantiles come from the histogram bucket deltas over the window (1 Hz samples), cross-checked
with loadtest's own differencing.

The module is imported by driver.py: load_run() after every run, levels() and next_cell() logic
read the verdicts produced here.
"""
import json
import re
import statistics as st
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

WARMUP_DEFAULT = 5.0
WINDOW = 60.0
GATE_P99_MS = 8.33      # ASSUMPTION (READINESS-GATES G1): half the 60 Hz budget
BUDGET_P99_MS = 16.67   # the full 60 Hz budget
SUSTAINED_OVERRUN_SECONDS = 3   # overruns in >= 3 distinct one-second intervals of the window = sustained
PREFIX = "g1hc4-20261225-"
# Server and generator host dir (reversal only): roles map onto host names, never the reverse.
ARM_HOSTS = {"reversal": ("separate", "shared")}
# Anchor tie (reversal): the G1 A/B dedicated-host capped reading g1ab-20261216-b-p100-r1..r3 (4.59-4.61 ms)
# widened 25%. Never I1. (The 2026-12-23 retry's anchors, 4.93 and 4.69 ms, are not used to move the band.)
ANCHOR_TIE = {"reversal": (3.4, 5.8, "G1 A/B g1ab-20261216-b-p100-r1..r3 dedicated host, capped")}
# Reversal generator validity: loadtest process CPU median <= 70% of the host's vCPUs,
# shared-VM steal median <= 10%, shared-VM idle median >= 5%.
RV_LOADTEST_CPU_MAX, RV_STEAL_MAX, RV_IDLE_MIN = 70.0, 10.0, 5.0
# Co-tenant-starved (record 3.6, registered before the run; r3's post-hoc A1 item 1): a run INVALID only on the
# shared-VM idle rule while the loadtest process median CPU is at most this share of the generator host is
# co-tenant-starved, not generator-bound: one repeat, higher levels still run.
A1_LOADTEST_CPU_MAX = 10.0

# shape -> (docker --cpus, docker --memory, NanoCpus, memory bytes)
SHAPES = {
    "cpu050": ("0.5", "256m", "500000000", "268435456"),
    "cpu100": ("1", "256m", "1000000000", "268435456"),
}
EXPECT_STATUS = {"sim_critical_hz": 60, "sim_world_hz": 15, "sealed_required": True, "capacity": 450,
                 "aoi_radius": 50, "importance_profile": "legacy"}

RUN_RE = re.compile(r"^g1hc4-20261225-(?:(?P<shape>cpu050|cpu100)-p(?P<lvl>\d{3})-r(?P<k>\d+)"
                    r"|c0-idle-r(?P<ck>\d+))$")


def ts(s):
    s = s.strip()
    if s.endswith("+00:00"):
        s = s[:-6]
    s = s.rstrip("Z")
    if "." in s:
        head, frac = s.split(".", 1)
        s = head + "." + (frac + "000000")[:6]
    for fmt in ("%Y-%m-%dT%H:%M:%S.%f", "%Y-%m-%dT%H:%M:%S"):
        try:
            return datetime.strptime(s, fmt).replace(tzinfo=timezone.utc)
        except ValueError:
            pass
    raise ValueError(s)


def med(xs):
    xs = [x for x in xs if x is not None]
    return st.median(xs) if xs else None


def read(path, default=""):
    p = Path(path)
    return p.read_text(encoding="utf-8", errors="replace") if p.exists() else default


def parse_id(run_id):
    m = RUN_RE.match(run_id)
    if not m:
        return None
    d = m.groupdict()
    if d["ck"]:
        return {"kind": "control", "shape": "cpu100", "k": int(d["ck"]), "players": 0, "arm": "reversal"}
    return {"kind": "cell", "shape": d["shape"], "players": int(d["lvl"]), "k": int(d["k"]), "arm": "reversal"}


def hosts(arm):
    """(server host dir, generator host dir) of an arm."""
    return ARM_HOSTS[arm]


# ---------------------------------------------------------------- per-file readers

def vmstat_rows(text, w0=None, w1=None):
    rows, hdr = [], None
    for line in text.splitlines():
        parts = line.split()
        if not parts:
            continue
        if parts[0] == "r":
            hdr = parts
            continue
        if hdr is None or not parts[0].isdigit():
            continue
        try:
            t = ts(parts[-2] + "T" + parts[-1])
        except ValueError:
            continue
        if w0 is None or (w0 <= t <= w1):
            d = dict(zip(hdr, parts))
            rows.append((t, int(d["us"]) + int(d["sy"]), int(d["st"]), int(d["id"])))
    return rows


def vmstat(path, w0, w1):
    rows = vmstat_rows(read(path), w0, w1)
    busy = [r[1] for r in rows]
    steal = [r[2] for r in rows]
    idle = [r[3] for r in rows]
    return {"n": len(rows), "busy_med": med(busy), "busy_max": max(busy) if busy else None,
            "st_med": med(steal), "st_max": max(steal) if steal else None,
            "id_med": med(idle), "id_min": min(idle) if idle else None}


def loadtest_proc(path, w0, w1):
    """loadtest process CPU from gen-arm.sh's 1 Hz /proc/<pid>/stat samples: % of the host's vCPUs."""
    clk, ncpu, rows = None, None, []
    for line in read(path).splitlines():
        if line.startswith("#"):
            m = re.search(r"clk_tck=(\d+) nproc=(\d+)", line)
            if m:
                clk, ncpu = int(m.group(1)), int(m.group(2))
            continue
        parts = line.split()
        if len(parts) != 3:
            continue
        try:
            rows.append((ts(parts[0]), int(parts[1]) + int(parts[2])))
        except ValueError:
            continue
    inside = [r for r in rows if w0 <= r[0] <= w1]
    if not clk or not ncpu or len(inside) < 2:
        return None
    pct = []
    for a, b in zip(inside, inside[1:]):
        dt = (b[0] - a[0]).total_seconds()
        if dt > 0:
            pct.append((b[1] - a[1]) / clk / dt / ncpu * 100)
    return {"samples": len(inside), "nproc": ncpu, "cpu_med_pct_host": med(pct),
            "cpu_max_pct_host": max(pct) if pct else None}


def gate_figures(vmstat_text, loadavg_text):
    """Pre-run host gate: median us+sy over the 20 s settle (first vmstat line is since boot: dropped)."""
    rows = vmstat_rows(vmstat_text)[1:]
    busy = [r[1] for r in rows]
    try:
        load1 = float(loadavg_text.split()[0])
    except (IndexError, ValueError):
        load1 = None
    b = med(busy)
    return {"samples": len(rows), "busy_med": b, "load1": load1,
            "pass": bool(b is not None and load1 is not None and len(rows) >= 15 and b <= 40 and load1 <= 3.0)}


def metric_samples(path):
    out, cur, t = [], None, None
    for line in read(path).splitlines():
        if line.startswith("# t="):
            if cur is not None:
                out.append((t, cur))
            t, cur = ts(line[4:]), {}
            continue
        if cur is None or not line.strip():
            continue
        k, _, v = line.rpartition(" ")
        try:
            cur[k] = float(v)
        except ValueError:
            pass
    if cur is not None:
        out.append((t, cur))
    return [s for s in out if s[1]]


def buckets(sample):
    b = {}
    for k, v in sample.items():
        m = re.match(r'gameserver_tick_duration_seconds_bucket\{.*le="([^"]+)".*\}', k)
        if m:
            b[float("inf") if m.group(1) == "+Inf" else float(m.group(1))] = v
    return b


def total(sample, prefix):
    vals = [v for k, v in sample.items() if k.startswith(prefix)]
    return sum(vals) if vals else 0.0


def window_hist(samples, w0, w1):
    inside = [s for s in samples if w0 <= s[0] <= w1]
    if len(inside) < 2:
        return None
    a, b = inside[0], inside[-1]
    ba, bb = buckets(a[1]), buckets(b[1])
    edges = sorted(bb)
    if not edges or float("inf") not in bb:
        return None
    cum = {e: bb[e] - ba.get(e, 0.0) for e in edges}
    n = cum[float("inf")]
    highest, prev = None, 0.0
    for e in edges:
        if cum[e] - prev > 0:
            highest = e
        prev = cum[e]

    def quantile(q):
        if n <= 0:
            return None
        want, lower, prior = n * q, 0.0, 0.0
        for edge in edges:
            count = cum[edge]
            if count >= want:
                if edge == float("inf"):
                    return lower * 1000
                return (lower + (edge - lower) * (want - prior) / (count - prior)) * 1000
            lower, prior = edge, count
        return None

    cnt = total(b[1], "gameserver_tick_duration_seconds_count") - total(a[1], "gameserver_tick_duration_seconds_count")
    sm = total(b[1], "gameserver_tick_duration_seconds_sum") - total(a[1], "gameserver_tick_duration_seconds_sum")
    ov_series = [total(s[1], "gameserver_tick_overruns_total") for s in inside]
    ov_seconds = sum(1 for x, y in zip(ov_series, ov_series[1:]) if y > x)
    present = any(k.startswith("gameserver_tick_overruns_total") for s in inside for k in s[1])
    return {"ticks": n, "highest_bucket_ms": None if highest is None else (highest * 1000 if highest != float("inf") else "+Inf"),
            "mean_ms": sm / cnt * 1000 if cnt else None,
            "p50_ms": quantile(0.5), "p95_ms": quantile(0.95), "p99_ms": quantile(0.99),
            "overruns_window": ov_series[-1] - ov_series[0], "overrun_seconds": ov_seconds,
            "overrun_series_present": present,
            "overruns_sustained": ov_seconds >= SUSTAINED_OVERRUN_SECONDS,
            "span_s": (b[0] - a[0]).total_seconds()}


def cpu_stat(path, w0, w1, quota_cpus):
    rows = []
    for line in read(path).splitlines():
        parts = line.split()
        if len(parts) < 3:
            continue
        try:
            t = ts(parts[0])
        except ValueError:
            continue
        kv = dict(zip(parts[1::2], parts[2::2]))
        try:
            rows.append((t, int(kv["usage_usec"]), int(kv.get("nr_periods", 0)), int(kv.get("nr_throttled", 0)),
                         int(kv.get("throttled_usec", 0))))
        except (KeyError, ValueError):
            continue
    inside = [r for r in rows if w0 <= r[0] <= w1]
    if len(inside) < 2:
        return None
    pct = []
    for a, b in zip(inside, inside[1:]):
        dt = (b[0] - a[0]).total_seconds()
        if dt > 0:
            pct.append((b[1] - a[1]) / (dt * 1e6) * 100)   # % of one vCPU
    a, b = inside[0], inside[-1]
    per, thr = b[2] - a[2], b[3] - a[3]
    cm = med(pct)
    return {"cpu_med_pct_1vcpu": cm, "cpu_max_pct_1vcpu": max(pct) if pct else None,
            "cpu_med_pct_quota": cm / quota_cpus if cm is not None and quota_cpus else None,
            "periods": per, "throttled": thr, "throttled_share": thr / per if per else None,
            "throttled_ms": (b[4] - a[4]) / 1000}


def docker_stats(path, w0, w1, name="g1hc4-gs"):
    load1, mem, t = [], [], None
    for line in read(path).splitlines():
        if line.startswith("# t="):
            m = re.match(r"# t=(\S+) load (\S+)", line)
            if not m:
                continue
            t = ts(m.group(1))
            if w0 <= t <= w1:
                load1.append(float(m.group(2)))
            continue
        if t is None or not (w0 <= t <= w1) or not line.startswith(name + " "):
            continue
        parts = line.split()
        if len(parts) < 3:
            continue
        m = re.match(r"([\d.]+)(MiB|GiB|KiB)", parts[2])
        if m:
            mem.append(float(m.group(1)) * {"KiB": 1 / 1024, "MiB": 1, "GiB": 1024}[m.group(2)])
    return {"load1_max": max(load1) if load1 else None, "load1_med": med(load1),
            "docker_mem_max_mib": max(mem) if mem else None}


def status_series(path, w0, w1):
    rows = []
    for line in read(path).splitlines():
        try:
            d = json.loads(line)
        except ValueError:
            continue
        if d.get("tick") is None:
            continue
        rows.append((ts(d["t"]), d))
    inside = [r for r in rows if w0 <= r[0] <= w1]
    if len(inside) < 2:
        return None
    hz = [r[1]["hz"] for r in inside if r[1].get("hz") is not None]
    return {"hz_med": med(hz), "hz_min": min(hz) if hz else None,
            "players_med": med([r[1].get("players") for r in inside]),
            "entities_med": med([r[1].get("entities") for r in inside])}


def chrony_offset(text):
    m = re.search(r"System time\s*:\s*([\d.]+) seconds (fast|slow)", text)
    leap = re.search(r"Leap status\s*:\s*(\S+)", text)
    if not m or not leap:
        return None, False
    return float(m.group(1)), leap.group(1) == "Normal"


def container_kv(text):
    out = {}
    for tok in (text.splitlines()[0] if text.strip() else "").split():
        k, _, v = tok.partition("=")
        out[k] = v
    return out


def cotenant_rows(text):
    """name -> (state, health, restarts, started): the fields a restart or health change moves."""
    out = {}
    for line in text.splitlines():
        p = line.split()
        if len(p) >= 6:
            out[p[0]] = tuple(p[2:6])
    return out


def cotenant_change(before, after):
    b, a = cotenant_rows(before), cotenant_rows(after)
    changed = sorted(n for n in set(a) | set(b) if a.get(n) != b.get(n))
    unhealthy = sorted(n for n, v in a.items() if v[1] == "health=unhealthy")
    return changed, unhealthy


def cotenant_events(before, after):
    """Generator host (shared VM, many co-tenants): an event is a container present before and after whose
    state, health, restart count or start time moved, or a container that is unhealthy after. A container that
    appeared or vanished (CI job containers) is recorded as churn and is not an event."""
    b, a = cotenant_rows(before), cotenant_rows(after)
    events = sorted(n for n in set(a) & set(b) if a[n] != b[n])
    # Amendment B1 (record 3.13, written after the first run): a container that is `exited` in both snapshots
    # with an identical row is a co-tenant this task stopped for the window (3.9 (k)); docker reports a stopped
    # healthchecked container as `unhealthy`, which is not a health change. It is listed, not an event.
    stopped = sorted(n for n, v in a.items() if n in b and b[n] == v and "exited" in v)
    unhealthy = sorted(n for n, v in a.items() if v[1] == "health=unhealthy" and n not in stopped)
    churn = sorted(set(a) ^ set(b))
    return events, unhealthy, churn, stopped


# ---------------------------------------------------------------- one run

def session_image(root, arm="reversal"):
    """Image facts that server-arm.sh setup wrote on the server host (separate/session/image.txt)."""
    return container_kv(read(Path(root) / hosts(arm)[0] / "session" / "image.txt"))


def load_run(root, rid, image=None):
    root = Path(root)
    meta = parse_id(rid) or {}
    shape = meta.get("shape")
    arm = meta.get("arm", "reversal")
    shost, ghost = hosts(arm)
    g, s = root / ghost / rid, root / shost / rid
    out = {"run": rid, **meta, "server_host_dir": shost, "generator_host_dir": ghost}
    if image is None:
        image = session_image(root, arm)
    if (s / "NOT_RUN.txt").exists() or (g / "NOT_RUN.txt").exists():
        out.update({"not_run": read(s / "NOT_RUN.txt") or read(g / "NOT_RUN.txt"), "valid": False,
                    "invalid_reasons": ["NOT RUN"]})
        return out
    resf = g / "result.json"
    r = json.loads(resf.read_text(encoding="utf-8")) if resf.exists() else None
    if r:
        started = ts(r["started"])
        m = re.search(r"ramp issued in ([\d.]+)s", read(g / "loadtest-stdout.txt"))
        ramp = float(m.group(1)) if m else 0.0
        warm = r.get("config", {}).get("warmup_sec")
        warm = float(warm) if isinstance(warm, (int, float)) else WARMUP_DEFAULT
        w0 = started + timedelta(seconds=ramp + warm)
        w1 = w0 + timedelta(seconds=WINDOW)
        c, sv, v = r["client"], r["server"], r["verdict"]
        out.update({
            "players": r["config"]["players"], "joined": c["players_joined"], "failed": c["players_failed"],
            "sealed": c.get("sealed_players"), "binding": c.get("sealed_binding_verified"),
            "lt_tick_p99_ms": sv["tick_p99_sec"] * 1000, "lt_tick_mean_ms": sv["tick_mean_sec"] * 1000,
            "lt_tick_count": sv.get("tick_count"),
            "restarted_mid_run": bool(sv.get("restarted_mid_run")),
            "rx_kib": c["rx_bytes_per_sec_per_player"] / 1024,
            "recv_ratio": c["snapshots_received_ratio"],
            "ws_mib": sv["working_set_bytes"] / 2**20,
            "verdict": "INVALID" if v.get("invalid") else ("DEGRADED" if v.get("degraded") else "ok"),
            "verdict_reason": v.get("reason", ""), "ramp_s": ramp, "started": started.isoformat(),
        })
    else:
        gs, ge = g / "generator-start-utc.txt", g / "generator-end-utc.txt"
        if not (gs.exists() and ge.exists()):
            out.update({"valid": False, "invalid_reasons": ["no generator evidence"]})
            return out
        w0, w1 = ts(read(gs)), ts(read(ge))
        out["started"] = w0.isoformat()
    out["window"] = [w0.isoformat(), w1.isoformat()]
    quota = float(SHAPES[shape][0]) if shape in SHAPES else None
    out["hist"] = window_hist(metric_samples(s / "metrics-1hz.log"), w0, w1)
    out["container_cpu"] = cpu_stat(s / "cpu-stat.log", w0, w1, quota)
    out["server_host"] = vmstat(s / "server-vmstat.log", w0, w1)
    out["server_host"].update(docker_stats(s / "docker-stats.log", w0, w1))
    out["gen_host"] = vmstat(g / "loadgen-vmstat.log", w0, w1)
    out["loadtest_proc"] = loadtest_proc(g / "loadtest-proc.log", w0, w1)
    out["status"] = status_series(s / "status-1hz.ndjson", w0, w1)
    out["ready"] = read(s / "ready.txt").strip()
    gates = sorted(s.glob("gate-*-vmstat.log"))
    if gates:
        last = gates[-1]
        n = last.name.split("-")[1]
        out["host_gate"] = gate_figures(read(last), read(s / f"gate-{n}-loadavg.txt"))
        out["host_gate"]["attempts"] = len(gates)
    else:
        out["host_gate"] = None
    sb = read(s / "status-before.json", "{}")
    try:
        sbj = json.loads(sb or "{}")
    except ValueError:
        sbj = {}
    out["status_config"] = {k: sbj.get(k) for k in EXPECT_STATUS}
    out["processor_count"] = sbj.get("processor_count")
    ca, cb = container_kv(read(s / "container-after.txt")), container_kv(read(s / "container-before.txt"))
    out["container"] = cb
    out["oomkilled"] = ca.get("oomkilled") == "true"
    out["restarts"] = int(ca.get("restarts", "0") or 0)
    out["container_status"] = ca.get("status")
    changed, unhealthy = cotenant_change(read(s / "cotenants-before.txt"), read(s / "cotenants-after.txt"))
    out["cotenants_changed"] = changed
    out["cotenants_unhealthy"] = unhealthy
    gb, ga = read(g / "cotenants-before.txt"), read(g / "cotenants-after.txt")
    out["gen_cotenants_recorded"] = bool(cotenant_rows(gb)) and bool(cotenant_rows(ga))
    ev, gun, churn, stopped = cotenant_events(gb, ga)
    out["gen_cotenant_events"], out["gen_cotenants_unhealthy"], out["gen_cotenant_churn"] = ev, gun, churn
    out["gen_cotenants_stopped_unchanged"] = stopped
    rw = {}
    for tag in ("before", "paused", "after"):
        txt = read(root / ghost / "runners" / f"{rid}-{tag}.txt")
        m = re.search(r"runner_worker_processes=(\d+)", txt)
        rw[tag] = int(m.group(1)) if m else None
    out["runner_workers"] = rw
    offs = [chrony_offset(read(d / f)) for d in (s, g) for f in ("chrony-before.txt", "chrony-after.txt")]
    out["chrony_max_offset_s"] = max((o[0] for o in offs if o[0] is not None), default=None)
    out["chrony_ok"] = all(o[0] is not None and o[1] for o in offs)

    # ---- validity before value ----
    why = []
    is_cell = meta.get("kind") == "cell"
    if is_cell and not r:
        why.append("loadtest result.json missing")
    required = [f"server/{f}" for f in ("status-1hz.ndjson", "metrics-1hz.log", "cpu-stat.log", "docker-stats.log",
                                        "server-vmstat.log") if not read(s / f).strip()]
    required += [f"generator/{f}" for f in ("loadgen-vmstat.log",) if not read(g / f).strip()]
    if required:
        why.append("sampler files missing/empty: " + ", ".join(required))
    if r:
        if r.get("verdict", {}).get("invalid"):
            why.append("loadtest INVALID: " + r["verdict"].get("reason", "unspecified"))
        if out["joined"] < out["players"] or out["failed"] > 0:
            why.append("join/drop (players_failed %s)" % out["failed"])
        if (out["sealed"] or 0) < out["players"] or (out["binding"] or 0) < out["players"]:
            why.append("sealed handshake or binding not verified for every player")
        if out["recv_ratio"] > 1.05:
            why.append("received ratio > 1.05")
        if out["restarted_mid_run"]:
            why.append("loadtest restarted_mid_run")
    if out["restarts"] or out["container_status"] != "running":
        if not out["oomkilled"]:
            why.append("server container restart/exit")
    if not out["ready"].startswith("ready players_online=0 connections=0"):
        why.append("not clean at start")
    if out["host_gate"] is None or not out["host_gate"]["pass"]:
        why.append("pre-run host gate not passed")
    if any(out["status_config"].get(k) != v for k, v in EXPECT_STATUS.items()):
        why.append("/status config differs: " + json.dumps(out["status_config"]))
    if image:
        if cb.get("image") != image.get("id") or cb.get("revision") != image.get("revision"):
            why.append("container image/revision differs from the session image")
    if not cb:
        why.append("container facts missing")
    elif shape in SHAPES:
        _, _, nano, mem = SHAPES[shape]
        if cb.get("nanocpus") != nano or cb.get("memory") != mem or cb.get("readonly") != "true" \
                or cb.get("user") != "65532:65532" or cb.get("pids") != "256" or cb.get("capdrop") != "[ALL]":
            why.append("container HostConfig differs from the shape")
    gh, lp = out["gen_host"], out["loadtest_proc"]
    gen_why = []
    if gh["busy_med"] is None:
        why.append("no generator vmstat")
    elif is_cell:
        # The busy shared VM fails a host-busy rule with no load, so the generator is judged by its own
        # process; shared-VM host busy is recorded, not a rule.
        if lp is None or lp["cpu_med_pct_host"] is None:
            why.append("loadtest process CPU not sampled")
        elif lp["cpu_med_pct_host"] > RV_LOADTEST_CPU_MAX:
            gen_why.append("loadtest process CPU > 70% of the generator host")
        if (gh["st_med"] or 0) > RV_STEAL_MAX:
            gen_why.append("generator (shared VM) steal > 10%")
        if gh["id_med"] is None or gh["id_med"] < RV_IDLE_MIN:
            gen_why.append("generator (shared VM) idle < 5% (generator starved)")
    why += gen_why
    # Stop rule (h): INVALID for generator reasons alone is generator-bound (not repeated, higher levels not run).
    out["generator_bound"] = bool(gen_why) and not [w for w in why if w not in gen_why]
    # Amendment A1 (record 3.13), second reading only: INVALID on the idle rule alone with a light loadtest process.
    out["cotenant_starved"] = bool(out["generator_bound"] and len(gen_why) == 1 and "idle < 5%" in gen_why[0]
                                   and lp is not None and lp["cpu_med_pct_host"] is not None
                                   and lp["cpu_med_pct_host"] <= A1_LOADTEST_CPU_MAX)
    sh = out["server_host"]
    if sh["busy_med"] is None:
        why.append("no server vmstat")
    elif (sh["st_med"] or 0) > 10:
        why.append("server host steal > 10%")
    if changed or unhealthy:
        why.append("co-tenant restart/health change: " + ",".join(changed + unhealthy))
    if not out["gen_cotenants_recorded"]:
        why.append("generator host co-tenant snapshot missing or empty")
    if ev or gun:
        why.append("generator host co-tenant restart/health change: " + ",".join(ev + gun))
    if not out["chrony_ok"] or (out["chrony_max_offset_s"] or 0) > 0.2:
        why.append("clock not NTP-true on both hosts")
    if r and out["hist"] and out.get("lt_tick_count"):
        diff = abs(out["hist"]["ticks"] - out["lt_tick_count"]) / out["lt_tick_count"]
        out["tick_count_diff"] = diff
        if diff > 0.05:
            why.append("1 Hz differencing and loadtest differencing disagree on tick count")
    if out["hist"] is None or out["container_cpu"] is None or out["status"] is None:
        why.append("sampler window incomplete")
    out["invalid_reasons"] = why
    out["valid"] = not why
    if out["hist"] and out["hist"].get("p99_ms") is not None:
        p99 = out["hist"]["p99_ms"]
        ok_ov = not out["hist"]["overruns_sustained"]
        out["pass_833"] = bool(p99 < GATE_P99_MS and ok_ov and not out["oomkilled"])
        out["pass_1667"] = bool(p99 < BUDGET_P99_MS and ok_ov and not out["oomkilled"])
    elif out["oomkilled"]:
        out["pass_833"] = out["pass_1667"] = False
    return out


def run_dirs(root):
    root = Path(root)
    names = set()
    for part in ("shared", "separate"):
        d = root / part
        if d.is_dir():
            names |= {p.name for p in d.iterdir() if p.is_dir() and RUN_RE.match(p.name)}
    return sorted(names)


def load_all(root):
    out = []
    for rid in run_dirs(root):
        arm = "reversal"
        out.append(load_run(root, rid, session_image(root, arm)))
    return out


# ---------------------------------------------------------------- levels and brackets

def level_verdict(runs, a1=False):
    """runs: the runs of one shape at one level. Returns per-threshold pass|fail|mixed|incomplete|memory.

    A level passes a threshold only if at least three valid runs all pass it. One failing valid run already
    makes the level fail (all failing) or mixed (some passing), even with fewer than three runs: it cannot
    pass any more (retry defect: such a level was reported `incomplete`). `incomplete` is only a level with
    no failing run and fewer than three valid runs."""
    if any(r.get("oomkilled") for r in runs):
        return {"833": "memory", "1667": "memory", "valid_runs": sum(1 for r in runs if r.get("valid")),
                "note": "OOM kill: memory-bound at this level"}
    valid = [r for r in runs if r.get("valid")]
    out = {"valid_runs": len(valid), "runs": [r["run"] for r in runs]}
    gb = [r["run"] for r in runs if r.get("generator_bound") and not (a1 and r.get("cotenant_starved"))]
    if gb:
        out["generator_bound_runs"] = gb
    for key, field in (("833", "pass_833"), ("1667", "pass_1667")):
        v = [bool(r.get(field)) for r in valid]
        if v and not any(v):
            out[key] = "fail"
        elif v and not all(v):
            out[key] = "mixed"
        elif len(v) >= 3:
            out[key] = "pass"
        else:
            out[key] = "incomplete"
    p99 = [r["hist"]["p99_ms"] for r in valid if r.get("hist") and r["hist"].get("p99_ms") is not None]
    out["p99_med_ms"] = med(p99)
    out["p99_min_ms"] = min(p99) if p99 else None
    out["p99_max_ms"] = max(p99) if p99 else None
    return out


def fails(v):
    """mixed counts as failing (never rounded to a pass); memory counts as failing."""
    return v in ("fail", "mixed", "memory")


def levels(runs, a1=False):
    by = {}
    for r in runs:
        if r.get("kind") != "cell":
            continue
        by.setdefault(r["shape"], {}).setdefault(r["players"], []).append(r)
    return {shape: {lvl: level_verdict(rs, a1) for lvl, rs in sorted(d.items())} for shape, d in by.items()}


def bracket(shape_levels, key, top):
    """Last passing level below the first failing level, at threshold key ('833' or '1667')."""
    lv = sorted(shape_levels)
    first_fail = next((l for l in lv if fails(shape_levels[l][key])), None)
    short = [l for l in lv if shape_levels[l][key] == "incomplete" and (first_fail is None or l < first_fail)]
    gen = [l for l in lv if shape_levels[l].get("generator_bound_runs")]
    if short:
        where = "below the first failing level" if first_fail is not None else "and no failing level was found"
        reason = f"level(s) {short} have fewer than 3 valid runs {where}"
        if gen:
            reason += f"; generator-bound at {gen}"
        out = {"outcome": "INCONCLUSIVE", "reason": reason}
        if first_fail is not None:
            out["first_fail_at_most"] = first_fail
        return out
    if first_fail is None:
        hi = lv[-1] if lv else None
        reason = f"no failing level found up to {hi}; not bracketed"
        if hi is not None and hi >= top:
            reason += " (generator-bound)"
        if gen:
            reason += f"; generator-bound at {gen}"
        return {"outcome": "INCONCLUSIVE", "reason": reason, "last_pass": hi}
    passes = [l for l in lv if l < first_fail and shape_levels[l][key] == "pass"]
    if not passes:
        return {"outcome": "INCONCLUSIVE", "reason": f"fails at the lowest level run ({first_fail})", "first_fail": first_fail}
    return {"outcome": "BRACKETED", "last_pass": passes[-1], "first_fail": first_fail,
            "first_fail_verdict": shape_levels[first_fail][key]}


TOP = {"cpu050": 150, "cpu100": 100}


def as_registered(runs):
    """Reading 1 (primary, record 3.9 (h) as pre-registered): drop every run that stop rule (h) would not have
    started. After a generator-bound run of a shape at level L (any cause under the pre-registered rule), the
    shape's runs at levels >= L that start after that run's window ends are not run (no repeat, no higher level).
    Returns (kept runs, excluded run ids)."""
    kept, excluded = [], []
    cells = [r for r in runs if r.get("kind") == "cell" and r.get("window")]
    for r in runs:
        if r not in cells:
            kept.append(r)
    for shape in sorted({r["shape"] for r in cells}):
        rs = sorted((r for r in cells if r["shape"] == shape), key=lambda r: r["window"][0])
        bound = None   # (level, window end)
        for r in rs:
            if shape != "cpu100" and bound and r["players"] >= bound[0] and r["window"][0] > bound[1]:
                excluded.append(r["run"])
                continue
            kept.append(r)
            if r.get("generator_bound") and not r.get("cotenant_starved") and bound is None:
                bound = (r["players"], r["window"][1])
    return kept, sorted(excluded)


def reading(runs, a1):
    lv = levels(runs, a1)
    out = {"levels": {s: {str(k): v for k, v in d.items()} for s, d in lv.items()}, "brackets": {}}
    for shape, d in lv.items():
        if shape == "cpu100":
            continue
        out["brackets"][shape] = {"8.33": bracket(d, "833", TOP[shape]), "16.67": bracket(d, "1667", TOP[shape])}
    return out


def arm_summary(runs, arm="reversal"):
    # One reading, as registered (record 3.6 / 3.9): co-tenant-starved runs are repeat cases, generator-bound
    # runs proper stop the shape's higher levels.
    ar_runs, excluded = as_registered(runs)
    primary = reading(ar_runs, True)
    out = {"levels": primary["levels"], "brackets": primary["brackets"], "reading": "as registered (r4 3.6, 3.9)",
           "as_registered_excluded_runs": excluded,
           "cotenant_starved_runs": sorted(r["run"] for r in runs if r.get("cotenant_starved"))}
    out["overrun_counter_demonstrated"] = any((r.get("hist") or {}).get("overruns_window", 0) > 0 for r in runs)
    lo, hi, ref = ANCHOR_TIE[arm]
    anchor = [r for r in runs if r.get("shape") == "cpu100" and r.get("kind") == "cell" and r.get("valid")]
    ap = [r["hist"]["p99_ms"] for r in anchor if r.get("hist") and r["hist"].get("p99_ms") is not None]
    both = bool(anchor) and all(r.get("pass_833") and r.get("pass_1667") for r in anchor)
    evaluated = len(anchor) >= 3
    out["anchor"] = {"runs": [r["run"] for r in anchor], "p99_med_ms": med(ap), "all_pass_both": both,
                     "tie_reference": ref, "tie_range_ms": [lo, hi], "evaluated": evaluated,
                     "ties": (bool(med(ap) is not None and lo <= med(ap) <= hi and both) if evaluated else None)}
    # Start and end controls: the first and the last valid control by k (a repeat shifts the k).
    ctl = sorted((r for r in runs if r.get("kind") == "control" and r.get("valid")), key=lambda r: r["k"])
    a, b = (ctl[0], ctl[-1]) if len(ctl) >= 2 else (None, None)
    if a and b and a.get("hist") and b.get("hist"):
        def dv(x, y):
            return None if x is None or y is None else y - x
        drift = {
            "host_busy": dv(a["server_host"]["busy_med"], b["server_host"]["busy_med"]),
            "container_cpu": dv((a["container_cpu"] or {}).get("cpu_med_pct_1vcpu"), (b["container_cpu"] or {}).get("cpu_med_pct_1vcpu")),
            "tick_p99_bucket": [a["hist"]["highest_bucket_ms"], b["hist"]["highest_bucket_ms"]],
            "steal": dv(a["server_host"]["st_med"], b["server_host"]["st_med"]),
            "load1": dv(a["server_host"]["load1_med"], b["server_host"]["load1_med"]),
        }
        drift["pass"] = bool(drift["host_busy"] is not None and abs(drift["host_busy"]) <= 3
                             and drift["container_cpu"] is not None and abs(drift["container_cpu"]) <= 1
                             and drift["tick_p99_bucket"][0] == drift["tick_p99_bucket"][1]
                             and drift["steal"] is not None and abs(drift["steal"]) <= 1
                             and drift["load1"] is not None and abs(drift["load1"]) <= 0.3)
        drift["controls"] = [a["run"], b["run"]]
        out["drift"] = drift
    else:
        out["drift"] = None
    return out


def summary(root):
    runs = load_all(root)
    out = {"runs": runs, "arms": {}}
    if runs:
        out["arms"]["reversal"] = arm_summary(runs)
    return out


def fmt(x, nd=2):
    return "-" if x is None else (f"{x:.{nd}f}" if isinstance(x, float) else str(x))


def print_run(r):
    h, c, sh, gh = r.get("hist") or {}, r.get("container_cpu") or {}, r.get("server_host") or {}, r.get("gen_host") or {}
    print(f"{r['run']}: valid={r.get('valid')} {'; '.join(r.get('invalid_reasons') or [])}")
    print(f"  tick p50/p95/p99/mean ms {fmt(h.get('p50_ms'))}/{fmt(h.get('p95_ms'))}/{fmt(h.get('p99_ms'))}/{fmt(h.get('mean_ms'))}"
          f" overruns {fmt(h.get('overruns_window'))} in {fmt(h.get('overrun_seconds'))} s"
          f" | cpu med/max %1vCPU {fmt(c.get('cpu_med_pct_1vcpu'), 1)}/{fmt(c.get('cpu_max_pct_1vcpu'), 1)}"
          f" throttled {fmt(c.get('throttled_share'), 3)}")
    print(f"  host busy {fmt(sh.get('busy_med'))} steal {fmt(sh.get('st_med'))} load1 med/max {fmt(sh.get('load1_med'))}/{fmt(sh.get('load1_max'))}"
          f" | gen busy {fmt(gh.get('busy_med'))} steal {fmt(gh.get('st_med'))} idle {fmt(gh.get('id_med'))}"
          f" loadtest cpu %host {fmt((r.get('loadtest_proc') or {}).get('cpu_med_pct_host'), 1)}"
          f" | rx KiB/s {fmt(r.get('rx_kib'), 1)} recv {fmt(r.get('recv_ratio'), 3)} ws MiB {fmt(r.get('ws_mib'), 0)}"
          f" | pass 8.33={r.get('pass_833')} 16.67={r.get('pass_1667')}")


def main(argv):
    if not argv:
        print(__doc__)
        return 2
    root = Path(argv[0])
    if "--run" in argv:
        print_run(load_run(root, argv[argv.index("--run") + 1]))
        return 0
    s = summary(root)
    for r in s["runs"]:
        print_run(r)
    print(json.dumps({"arms": s["arms"]}, indent=2, default=str))
    if "--json" in argv:
        Path(argv[argv.index("--json") + 1]).write_text(json.dumps(s, indent=2, default=str) + "\n", encoding="utf-8", newline="\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
