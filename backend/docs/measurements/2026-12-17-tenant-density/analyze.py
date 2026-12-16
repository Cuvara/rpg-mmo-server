#!/usr/bin/env python3
"""Tenant density (2026-12-17): per-run validity and stop rules, per-cell results, density, footprint.

Usage:
  analyze.py <results dir> [--json summary.json] [--run <run id>]
  analyze.py --self-test

<results dir> is backend/loadtest/results/2026-12-17-density-<shortsha>/ with
  server/<run>/     run-meta.json ready.json host-1hz.ndjson tenant-<id>-1hz.ndjson docker-stats.log
                    server-vmstat.log containers-before.txt containers-after.txt disk-before.txt
                    disk-after.txt chrony-before.txt chrony-after.txt sampler-cpu.txt
  generator/<run>/  generator-start-utc.txt generator-end-utc.txt mode.txt loadgen-vmstat.log
                    containers-before.txt containers-after.txt cd-before.txt cd-after.txt
                    chrony-before.txt chrony-after.txt probe.ndjson <tenant id>/result.json
                    <tenant id>/loadtest-stdout.txt <tenant id>/loadtest-exit.txt

Rules are the ones fixed in backend/docs/measurements/2026-12-17-tenant-density.md sections 3.4-3.10.
Tick percentiles come from the server-side 1 Hz scrape of each tenant's /metrics (the metrics ports
are bound to 127.0.0.1 on the host, so loadtest runs with -gameserver-metrics ''). The window of a
loaded run, per tenant, is [started + ramp + warmup, +60 s] (as I1 and G1); an idle or control run
uses [generator start + 5 s, +60 s].

control.py imports this module: load_run() after every run decides INVALID and the stop rules.
"""
import json
import re
import shutil
import statistics as st
import sys
import tempfile
from datetime import datetime, timedelta, timezone
from pathlib import Path

WARMUP_DEFAULT = 5.0
WINDOW = 60.0
IDLE_LEAD = 5.0
PLAYERS = 25
GATE_P99_MS = 8.33          # G1 proposed limit (READINESS-GATES G1; ASSUMPTION A4 OE-01)
BUDGET_P99_MS = 16.67       # G1 full budget at 60 Hz
HEADROOM_MIN_PCT = 10.0     # stop: MemAvailable below 10% of MemTotal
DISK_MIN_MIB = 512          # stop: root filesystem free below 512 MiB (host protection)
GEN_BUSY_MAX = 70.0
STEAL_MAX = 10.0
CLOCK_MAX_S = 0.2
MIN_SAMPLES = 50            # of the 60 one-second samples in a window
SERVICES = ("gameserver", "gateway", "nakama", "postgres", "postgres-game", "redis")

RUN_RE = re.compile(
    r"^dens-(?P<date>\d{8})-(?:n(?P<n>\d{2})-(?P<mode>idle|p025)-r(?P<k>\d+)"
    r"|(?P<ctl>c0|c0post)-r(?P<ck>\d+)|smoke-n(?P<sn>\d{2}))$")

# Binding-resource order when one failing run carries several stop reasons (record 3.10 rule 3).
STOP_ORDER = ("oom", "restart", "memory", "swap", "tick", "disk", "tenant-start")


# ---------------------------------------------------------------- helpers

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


def ndjson(path):
    rows = []
    for line in read(path).splitlines():
        try:
            d = json.loads(line)
        except ValueError:
            continue
        if isinstance(d, dict) and d.get("t"):
            try:
                rows.append((ts(d["t"]), d))
            except ValueError:
                continue
    return rows


def parse_id(run_id):
    m = RUN_RE.match(run_id)
    if not m:
        return None
    d = m.groupdict()
    if d["sn"]:
        return {"kind": "smoke", "n": int(d["sn"]), "mode": "smoke"}
    if d["ctl"]:
        return {"kind": "control", "n": 0, "mode": d["ctl"], "k": int(d["ck"])}
    return {"kind": "cell", "n": int(d["n"]), "mode": "idle" if d["mode"] == "idle" else "loaded", "k": int(d["k"])}


# ---------------------------------------------------------------- per-file readers

def vmstat(path, w0, w1):
    rows, hdr = [], None
    for line in read(path).splitlines():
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
        if w0 <= t <= w1:
            d = dict(zip(hdr, parts))
            rows.append((int(d["us"]) + int(d["sy"]), int(d["st"])))
    busy = [r[0] for r in rows]
    steal = [r[1] for r in rows]
    return {"n": len(rows), "busy_med": med(busy), "busy_max": max(busy) if busy else None,
            "st_med": med(steal), "st_max": max(steal) if steal else None}


def host_series(path, w0, w1):
    """host-1hz.ndjson: memory (kB), swap, oom_kill and swap counters, load1."""
    inside = [d for t, d in ndjson(path) if w0 <= t <= w1 and d.get("mem")]
    if not inside:
        return None
    total = inside[0]["mem"]["MemTotal"] / 1024
    avail = [d["mem"]["MemAvailable"] / 1024 for d in inside]
    swap_used = [(d["mem"].get("SwapTotal", 0) - d["mem"].get("SwapFree", 0)) / 1024 for d in inside]
    vm0, vm1 = inside[0].get("vm") or {}, inside[-1].get("vm") or {}
    return {"n": len(inside), "mem_total_mib": total,
            "avail_min_mib": min(avail), "avail_med_mib": med(avail),
            "headroom_min_pct": min(avail) / total * 100 if total else None,
            "swap_total_mib": inside[0]["mem"].get("SwapTotal", 0) / 1024,
            "swap_used_max_mib": max(swap_used),
            "oom_kill_delta": (vm1.get("oom_kill") or 0) - (vm0.get("oom_kill") or 0),
            "pswpout_delta": (vm1.get("pswpout") or 0) - (vm0.get("pswpout") or 0),
            "load1_max": max((d.get("load1") or 0) for d in inside)}


def oom_since_start(path):
    """oom_kill delta from the first to the last sample of the whole file (not only the window)."""
    rows = [d for _, d in ndjson(path) if d.get("vm")]
    if len(rows) < 2:
        return 0
    return (rows[-1]["vm"].get("oom_kill") or 0) - (rows[0]["vm"].get("oom_kill") or 0)


def window_hist(rows, w0, w1):
    """Bucket-differenced tick histogram between the first and last sample inside the window."""
    inside = [d["hist"] for t, d in rows if w0 <= t <= w1 and d.get("hist")]
    if len(inside) < 2:
        return None
    a, b = inside[0], inside[-1]

    def edge(k):
        return float("inf") if k == "+Inf" else float(k)
    ba = {edge(k): v for k, v in a["le"].items()}
    bb = {edge(k): v for k, v in b["le"].items()}
    edges = sorted(bb)
    if not edges or float("inf") not in bb:
        return None
    cum = {e: bb[e] - ba.get(e, 0.0) for e in edges}
    total = cum[float("inf")]
    highest, prev = None, 0.0
    for e in edges:
        if cum[e] - prev > 0:
            highest = e
        prev = cum[e]

    def quantile(q):
        if total <= 0:
            return None
        want, lower, prior = total * q, 0.0, 0.0
        for e in edges:
            count = cum[e]
            if count >= want:
                if e == float("inf"):
                    return lower * 1000
                return (lower + (e - lower) * (want - prior) / (count - prior)) * 1000
            lower, prior = e, count
        return None

    cnt = (b.get("count") or 0) - (a.get("count") or 0)
    sm = (b.get("sum") or 0) - (a.get("sum") or 0)
    return {"ticks": total, "samples": len(inside),
            "highest_bucket_ms": None if highest is None else (highest * 1000 if highest != float("inf") else "+Inf"),
            "p50_ms": quantile(0.5), "p99_ms": quantile(0.99), "mean_ms": sm / cnt * 1000 if cnt else None,
            "overruns_window": (b.get("overruns") or 0) - (a.get("overruns") or 0)}


def status_series(rows, w0, w1):
    inside = [d["status"] for t, d in rows if w0 <= t <= w1 and d.get("status")]
    if not inside:
        return None
    hz = [s.get("hz") for s in inside]
    return {"hz_med": med(hz), "hz_min": min((h for h in hz if h is not None), default=None),
            "players_med": med([s.get("players") for s in inside]), "entities_med": med([s.get("entities") for s in inside])}


_UNITS = {"B": 1 / 2**20, "KiB": 1 / 1024, "kB": 1 / 1024, "MiB": 1.0, "MB": 1.0, "GiB": 1024.0, "GB": 1024.0}


def docker_stats(path, w0, w1):
    """Per container: CPU % (of one core) median/max and memory MiB median/max over the window."""
    per, t = {}, None
    for line in read(path).splitlines():
        if line.startswith("# t="):
            try:
                t = ts(line[4:].split()[0])
            except ValueError:
                t = None
            continue
        if t is None or not (w0 <= t <= w1):
            continue
        parts = line.split()
        if len(parts) < 3:
            continue
        name = parts[0]
        try:
            cpu = float(parts[1].rstrip("%"))
        except ValueError:
            cpu = None
        m = re.match(r"([\d.]+)([A-Za-z]+)", parts[2])
        mem = float(m.group(1)) * _UNITS.get(m.group(2), 0) if m else None
        per.setdefault(name, {"cpu": [], "mem": []})
        per[name]["cpu"].append(cpu)
        per[name]["mem"].append(mem)
    out = {}
    for name, d in per.items():
        cpu = [x for x in d["cpu"] if x is not None]
        mem = [x for x in d["mem"] if x is not None]
        out[name] = {"cpu_med": med(cpu), "cpu_max": max(cpu) if cpu else None,
                     "mem_med_mib": med(mem), "mem_max_mib": max(mem) if mem else None, "n": len(mem)}
    return out


def container_rows(text):
    rows = {}
    for line in text.splitlines():
        kv = dict(tok.partition("=")[::2] for tok in line.split() if "=" in tok)
        if kv.get("name"):
            rows[kv["name"]] = kv
    return rows


def disk_avail_mib(text):
    lines = [ln for ln in text.splitlines() if ln.strip()]
    if len(lines) < 2:
        return None
    parts = lines[-1].split()
    try:
        return float(parts[3].rstrip("M"))
    except (IndexError, ValueError):
        return None


def chrony_offset(text):
    m = re.search(r"System time\s*:\s*([\d.]+) seconds (fast|slow)", text)
    leap = re.search(r"Leap status\s*:\s*(\S+)", text)
    if not m or not leap:
        return None, False
    return float(m.group(1)), leap.group(1) == "Normal"


def probes(path, w0, w1):
    out = {}
    for t, d in ndjson(path):
        if not (w0 - timedelta(seconds=10) <= t <= w1 + timedelta(seconds=10)):
            continue
        key = (d.get("tenant"), d.get("kind"))
        out.setdefault(key, {"ms": [], "fail": 0})
        if d.get("ok"):
            out[key]["ms"].append(d.get("ms"))
        else:
            out[key]["fail"] += 1
    res = {}
    for (tenant, kind), d in out.items():
        ms = sorted(x for x in d["ms"] if x is not None)
        p95 = ms[min(len(ms) - 1, int(round(0.95 * (len(ms) - 1))))] if ms else None
        res.setdefault(tenant, {})[kind] = {"n": len(ms), "fail": d["fail"], "med_ms": med(ms), "p95_ms": p95}
    return res


def service_of(name, tenant):
    prefix = f"rpgt-{tenant}-"
    return name[len(prefix):] if name.startswith(prefix) else None


# ---------------------------------------------------------------- one run

def load_run(root, rid):
    root = Path(root)
    meta = parse_id(rid) or {}
    g, s = root / "generator" / rid, root / "server" / rid
    out = {"run": rid, **meta}
    rm = json.loads(read(s / "run-meta.json", "{}") or "{}")
    tenants = list(rm.get("tenants", []))
    out["tenants"] = tenants
    why, stop = [], []
    if meta and rm.get("n") is not None and rm["n"] != meta.get("n"):
        why.append(f"run-meta n={rm['n']} differs from the run id")
    if len(tenants) != meta.get("n", -1):
        why.append(f"tenant list has {len(tenants)} entries, run id says {meta.get('n')}")
    gs = read(g / "generator-start-utc.txt").strip()
    if not gs:
        out.update(valid=False, invalid_reasons=["no generator evidence"], stop_reasons=[])
        return out
    g0 = ts(gs)
    loaded = meta.get("mode") in ("loaded", "smoke")
    windows, per = {}, {}
    for tid in tenants:
        tw = None
        if loaded:
            rf = g / tid / "result.json"
            r = json.loads(rf.read_text(encoding="utf-8")) if rf.exists() else None
            if r:
                m = re.search(r"ramp issued in ([\d.]+)s", read(g / tid / "loadtest-stdout.txt"))
                ramp = float(m.group(1)) if m else r["config"]["players"] / max(r["config"].get("ramp_players_per_sec") or 20, 1)
                warm = r["config"].get("warmup_sec")
                warm = float(warm) if isinstance(warm, (int, float)) else WARMUP_DEFAULT
                w0 = ts(r["started"]) + timedelta(seconds=ramp + warm)
                dur = float(r["config"].get("duration_sec") or WINDOW)
                tw = (w0, w0 + timedelta(seconds=dur))
                c = r["client"]
                per[tid] = {"players": r["config"]["players"], "joined": c["players_joined"], "failed": c["players_failed"],
                            "sealed": c.get("sealed_players", 0), "binding": c.get("sealed_binding_verified", 0),
                            "recv_ratio": c.get("snapshots_received_ratio"),
                            "rx_kib": (c.get("rx_bytes_per_sec_per_player") or 0) / 1024,
                            "loadtest_verdict": "INVALID" if r.get("verdict", {}).get("invalid") else
                            ("DEGRADED" if r.get("verdict", {}).get("degraded") else "ok"),
                            "loadtest_exit": read(g / tid / "loadtest-exit.txt").strip()}
            else:
                per[tid] = {"result_missing": True}
        else:
            w0 = g0 + timedelta(seconds=IDLE_LEAD)
            tw = (w0, w0 + timedelta(seconds=WINDOW))
            per.setdefault(tid, {})
        if tw:
            windows[tid] = tw
    if not tenants:
        w0 = g0 + timedelta(seconds=IDLE_LEAD)
        hw = (w0, w0 + timedelta(seconds=WINDOW))
    elif windows:
        hw = (min(w[0] for w in windows.values()), max(w[1] for w in windows.values()))
    else:
        hw = (g0, g0 + timedelta(seconds=WINDOW))
    out["window"] = [hw[0].isoformat(), hw[1].isoformat()]

    # ---- per tenant: tick, status, containers
    after = container_rows(read(s / "containers-after.txt"))
    before = container_rows(read(s / "containers-before.txt"))
    stats = docker_stats(s / "docker-stats.log", *hw)
    for tid in tenants:
        rows = ndjson(s / f"tenant-{tid}-1hz.ndjson")
        tw = windows.get(tid, hw)
        h = window_hist(rows, *tw)
        stt = status_series(rows, *tw)
        d = per.setdefault(tid, {})
        d["hist"], d["status"] = h, stt
        d["tick_p50_ms"] = h["p50_ms"] if h else None
        d["tick_p99_ms"] = h["p99_ms"] if h else None
        d["mem_mib"] = {svc: (stats.get(f"rpgt-{tid}-{svc}") or {}).get("mem_med_mib") for svc in SERVICES}
        d["cpu_pct"] = {svc: (stats.get(f"rpgt-{tid}-{svc}") or {}).get("cpu_med") for svc in SERVICES}
        mems = [v for v in d["mem_mib"].values() if v is not None]
        d["mem_sum_mib"] = sum(mems) if len(mems) == len(SERVICES) else None
        cpus = [v for v in d["cpu_pct"].values() if v is not None]
        d["cpu_sum_pct"] = sum(cpus) if len(cpus) == len(SERVICES) else None
        if h is None or h["samples"] < MIN_SAMPLES:
            why.append(f"{tid}: fewer than {MIN_SAMPLES} tick samples in the window")
        if loaded and not d.get("result_missing"):
            if d["joined"] < d["players"] or d["failed"] > 0:
                why.append(f"{tid}: join/drop ({d['joined']}/{d['players']} joined, {d['failed']} failed)")
            if d["sealed"] < d["players"] or d["binding"] < d["players"]:
                why.append(f"{tid}: sealed handshake or binding not verified for every player")
            if (d["recv_ratio"] or 0) > 1.05:
                why.append(f"{tid}: received ratio above 1.05")
        elif loaded:
            why.append(f"{tid}: loadtest result.json missing")
        if d["tick_p99_ms"] is not None and d["tick_p99_ms"] >= GATE_P99_MS:
            stop.append(("tick", f"{tid} tick p99 {d['tick_p99_ms']:.2f} ms >= {GATE_P99_MS} ms"))
        svc_names = {f"rpgt-{tid}-{svc}" for svc in SERVICES}
        for name in sorted(svc_names):
            a, b = after.get(name), before.get(name)
            if not a or not b:
                why.append(f"{name}: container facts missing")
                continue
            if a.get("oomkilled") == "true":
                stop.append(("oom", f"{name} OOMKilled"))
            if a.get("restarts") != b.get("restarts") or a.get("started") != b.get("started") or a.get("status") != "running":
                stop.append(("restart", f"{name} restarted or not running ({b.get('restarts')}->{a.get('restarts')}, {a.get('status')})"))
    out["per_tenant"] = per
    out["containers"] = stats
    expected = {f"rpgt-{t}-{svc}" for t in tenants for svc in SERVICES}
    running_after = {n for n, kv in after.items() if kv.get("status") == "running"}
    out["unexpected_containers"] = sorted(running_after - expected)
    if out["unexpected_containers"]:
        why.append("containers other than the tenants' services running: " + ",".join(out["unexpected_containers"]))
    ready = json.loads(read(s / "ready.json", "{}") or "{}")
    if not ready.get("ok"):
        why.append("not clean at start (ready.json)")

    # ---- host
    host = host_series(s / "host-1hz.ndjson", *hw)
    out["host"] = host
    vm = vmstat(s / "server-vmstat.log", *hw)
    out["server_cpu"] = vm
    out["disk_before_mib"] = disk_avail_mib(read(s / "disk-before.txt"))
    out["disk_after_mib"] = disk_avail_mib(read(s / "disk-after.txt"))
    out["oom_kill_whole_run"] = oom_since_start(s / "host-1hz.ndjson")
    if host is None or host["n"] < MIN_SAMPLES:
        why.append(f"fewer than {MIN_SAMPLES} host samples in the window")
    else:
        if host["headroom_min_pct"] < HEADROOM_MIN_PCT:
            stop.append(("memory", f"MemAvailable min {host['avail_min_mib']:.0f} MiB = {host['headroom_min_pct']:.1f}% of MemTotal"))
        if host["swap_used_max_mib"] > 0 or host["pswpout_delta"] > 0:
            stop.append(("swap", f"swap used {host['swap_used_max_mib']:.0f} MiB, pswpout +{host['pswpout_delta']}"))
    if out["oom_kill_whole_run"] > 0:
        stop.append(("oom", f"kernel oom_kill +{out['oom_kill_whole_run']}"))
    if out["disk_after_mib"] is not None and out["disk_after_mib"] < DISK_MIN_MIB:
        stop.append(("disk", f"root free {out['disk_after_mib']:.0f} MiB < {DISK_MIN_MIB}"))
    if vm["busy_med"] is None:
        why.append("no server vmstat in the window")
    elif (vm["st_med"] or 0) > STEAL_MAX:
        why.append("server host steal median above 10%")

    # ---- generator
    gv = vmstat(g / "loadgen-vmstat.log", *hw)
    out["gen_cpu"] = gv
    if gv["busy_med"] is None:
        why.append("no generator vmstat in the window")
    elif gv["busy_med"] > GEN_BUSY_MAX or (gv["st_med"] or 0) > STEAL_MAX:
        why.append("generator CPU/steal")
        out["generator_bound"] = True
    out["gen_containers_unchanged"] = read(g / "containers-before.txt") == read(g / "containers-after.txt")
    if not out["gen_containers_unchanged"]:
        why.append("shared VM container list changed")
    out["cd_active"] = any(read(g / f).strip().startswith("active=1") for f in ("cd-before.txt", "cd-after.txt"))
    if out["cd_active"]:
        why.append("cd.yml run active")
    offs = [chrony_offset(read(d / f)) for d in (s, g) for f in ("chrony-before.txt", "chrony-after.txt")]
    out["chrony_max_offset_s"] = max((o[0] for o in offs if o[0] is not None), default=None)
    if not all(o[0] is not None and o[1] for o in offs) or (out["chrony_max_offset_s"] or 0) > CLOCK_MAX_S:
        why.append("clock not NTP-true on both hosts")
    out["probes"] = probes(g / "probe.ndjson", *hw)

    out["invalid_reasons"] = why
    out["valid"] = not why
    # A stop rule is a result: it is read even from an INVALID run when the evidence for it is present
    # (OOM, restart, memory, swap, disk); a tick reading counts only in a valid run.
    out["stop_reasons"] = [x for x in stop if out["valid"] or x[0] != "tick"]
    out["stop_kinds"] = sorted({k for k, _ in out["stop_reasons"]}, key=STOP_ORDER.index)
    return out


def load_all(root):
    root = Path(root)
    base = root / "server"
    ids = sorted(p.name for p in base.iterdir() if p.is_dir() and RUN_RE.match(p.name)) if base.is_dir() else []
    return [load_run(root, rid) for rid in ids]


# ---------------------------------------------------------------- cells and density (record 3.10)

SESSION_STOPS = {"oom", "restart", "disk", "tenant-start"}


def cells(runs):
    """{(mode, n): {"runs": [...valid...], "invalid": [...], "stop": [...], "pass": bool}} for idle and loaded cells."""
    out = {}
    for o in runs:
        if o.get("kind") != "cell":
            continue
        c = out.setdefault((o["mode"], o["n"]), {"runs": [], "invalid": [], "stop": []})
        (c["runs"] if o["valid"] else c["invalid"]).append(o)
        c["stop"] += o.get("stop_reasons", [])
    for c in out.values():
        c["pass"] = len(c["runs"]) >= 3 and not c["stop"]
    return out


def decide(cell_map, extra_stops=None):
    """Max tenants per host for each mode, first failing N and its binding resource (record 3.10 rules 1-3).

    extra_stops: {(mode, n): [(kind, text)]} for stops recorded outside a run (tenant start failure)."""
    extra_stops = extra_stops or {}
    res = {}
    for mode in ("idle", "loaded"):
        ns = sorted({n for (m, n) in list(cell_map) + list(extra_stops) if m == mode})
        last_pass, first_fail, binding, detail = 0, None, None, []
        for n in ns:
            c = cell_map.get((mode, n), {"pass": False, "stop": [], "runs": []})
            stops = list(c.get("stop", [])) + list(extra_stops.get((mode, n), []))
            if c.get("pass") and not stops:
                if n == last_pass + 1:
                    last_pass = n
                    continue
                break
            if stops:
                first_fail = n
                kinds = sorted({k for k, _ in stops}, key=STOP_ORDER.index)
                binding, detail = kinds[0], [t for _, t in stops]
            break
        # Zero is an outcome only with a recorded stop. An aborted setup,
        # invalid-only evidence or an incomplete cell cannot establish a maximum.
        measured = last_pass > 0 or first_fail is not None
        res[mode] = {"max_n": last_pass if measured else "NOT_MEASURED", "first_fail_n": first_fail, "binding": binding, "detail": detail,
                     "bracketed": first_fail is not None and first_fail == last_pass + 1}
    return res


def ols(points):
    """Least squares slope and intercept of y on x; None when fewer than two distinct x."""
    pts = [(x, y) for x, y in points if y is not None]
    xs = {x for x, _ in pts}
    if len(xs) < 2:
        return None
    n = len(pts)
    mx = sum(x for x, _ in pts) / n
    my = sum(y for _, y in pts) / n
    sxx = sum((x - mx) ** 2 for x, _ in pts)
    slope = sum((x - mx) * (y - my) for x, y in pts) / sxx
    return {"slope": slope, "intercept": my - slope * mx, "points": n}


def footprint(runs):
    """Per-tenant fixed footprint (record 3.10 rule 4): slope of MemAvailable and host busy against N."""
    res = {}
    for mode in ("idle", "loaded"):
        pts_mem, pts_cpu, stats_sum, cpu_sum = [], [], [], []
        for o in runs:
            if not o.get("valid"):
                continue
            if o.get("kind") == "control" and o.get("mode") == "c0":
                pass
            elif not (o.get("kind") == "cell" and o.get("mode") == mode):
                continue
            n = o.get("n", 0)
            if o.get("host"):
                pts_mem.append((n, o["host"]["avail_med_mib"]))
            if o.get("server_cpu", {}).get("busy_med") is not None:
                pts_cpu.append((n, o["server_cpu"]["busy_med"]))
            for d in (o.get("per_tenant") or {}).values():
                if d.get("mem_sum_mib") is not None:
                    stats_sum.append(d["mem_sum_mib"])
                if d.get("cpu_sum_pct") is not None:
                    cpu_sum.append(d["cpu_sum_pct"])
        fit_mem, fit_cpu = ols(pts_mem), ols(pts_cpu)
        per_mem = -fit_mem["slope"] if fit_mem else None
        res[mode] = {"mem_per_tenant_mib": per_mem, "mem_fit": fit_mem,
                     "busy_points_per_tenant": fit_cpu["slope"] if fit_cpu else None, "busy_fit": fit_cpu,
                     "docker_stats_sum_med_mib": med(stats_sum), "docker_stats_cpu_sum_med_pct": med(cpu_sum),
                     "outside_docker_stats_mib": (per_mem - med(stats_sum)) if (per_mem is not None and stats_sum) else None}
    return res


def estimate_shapes(c0_avail_mib, mem_total_mib, per_tenant_mib, shapes=((4, 2), (8, 2), (16, 4), (32, 8))):
    """LINEAR ESTIMATE (record 3.10 rule 5): tenants by memory on other host sizes, from this host's numbers.

    Assumes the measured OS+Docker baseline (MemTotal - MemAvailable at N=0) and the measured per-tenant
    footprint carry over unchanged, and that the kernel exposes the same share of nominal RAM as here."""
    if not (c0_avail_mib and mem_total_mib and per_tenant_mib):
        return []
    baseline = mem_total_mib - c0_avail_mib
    exposed = mem_total_mib / 4096.0     # MemTotal of this "4 GiB" host against its nominal size
    out = []
    for gib, vcpu in shapes:
        total = gib * 1024 * exposed
        budget = total - baseline - HEADROOM_MIN_PCT / 100 * total
        out.append({"nominal_gib": gib, "vcpu": vcpu, "mem_total_mib_est": round(total),
                    "tenants_by_memory_est": max(0, int(budget // per_tenant_mib)), "label": "ESTIMATE (linear)"})
    return out


# ---------------------------------------------------------------- report

def fmt(x, nd=1):
    if x is None:
        return "-"
    if isinstance(x, str):
        return x
    return f"{x:.{nd}f}"


def report(runs, extra_stops=None):
    lines = ["| Run | N | valid | stop | MemAvailable min / med (MiB) | headroom min (%) | host busy med / max (%) | steal max | "
             "worst tenant p99 (ms) | gen busy med (%) | disk free after (MiB) |",
             "|---|---|---|---|---|---|---|---|---|---|---|"]
    for o in runs:
        h = o.get("host") or {}
        p99 = [d.get("tick_p99_ms") for d in (o.get("per_tenant") or {}).values() if d.get("tick_p99_ms") is not None]
        lines.append(f"| `{o['run']}` | {o.get('n')} | {'yes' if o.get('valid') else 'NO: ' + '; '.join(o.get('invalid_reasons', []))} | "
                     f"{', '.join(o.get('stop_kinds', [])) or '-'} | {fmt(h.get('avail_min_mib'), 0)} / {fmt(h.get('avail_med_mib'), 0)} | "
                     f"{fmt(h.get('headroom_min_pct'))} | {fmt((o.get('server_cpu') or {}).get('busy_med'), 0)} / "
                     f"{fmt((o.get('server_cpu') or {}).get('busy_max'), 0)} | {fmt((o.get('server_cpu') or {}).get('st_max'), 0)} | "
                     f"{fmt(max(p99) if p99 else None, 2)} | {fmt((o.get('gen_cpu') or {}).get('busy_med'), 0)} | {fmt(o.get('disk_after_mib'), 0)} |")
    cm = cells(runs)
    dec = decide(cm, extra_stops)
    fp = footprint(runs)
    lines += ["", "## Density (record 3.10 rules 1-3)", ""]
    for mode, d in dec.items():
        lines.append(f"- {mode}: max tenants per host **{d['max_n']}**, first failing N {d['first_fail_n'] or 'not reached'}, "
                     f"binding {d['binding'] or 'none observed'}{' (bracketed)' if d['bracketed'] else ''}; {'; '.join(d['detail'])}")
    lines += ["", "## Per-tenant footprint (rule 4)", ""]
    for mode, d in fp.items():
        lines.append(f"- {mode}: MemAvailable drop per tenant {fmt(d['mem_per_tenant_mib'], 0)} MiB, docker stats sum per tenant "
                     f"{fmt(d['docker_stats_sum_med_mib'], 0)} MiB, outside docker stats {fmt(d['outside_docker_stats_mib'], 0)} MiB, "
                     f"host busy per tenant {fmt(d['busy_points_per_tenant'], 2)} points of 2 vCPU")
    c0 = [o for o in runs if o.get("kind") == "control" and o.get("mode") == "c0" and o.get("valid") and o.get("host")]
    if c0 and fp["loaded"]["mem_per_tenant_mib"]:
        est = estimate_shapes(med([o["host"]["avail_med_mib"] for o in c0]), c0[0]["host"]["mem_total_mib"], fp["loaded"]["mem_per_tenant_mib"])
        lines += ["", "## Other host sizes, loaded, by memory only: ESTIMATE (linear), not measured (rule 5)", ""]
        lines += [f"- {e['nominal_gib']} GiB / {e['vcpu']} vCPU: about {e['tenants_by_memory_est']} tenants by memory ({e['label']})" for e in est]
    return "\n".join(lines) + "\n", {"cells": {f"{m}-{n}": {"pass": c["pass"], "valid_runs": [r["run"] for r in c["runs"]],
                                                         "invalid_runs": [r["run"] for r in c["invalid"]], "stop": c["stop"]}
                                              for (m, n), c in sorted(cm.items())},
                                    "density": dec, "footprint": fp}


def main(argv):
    if "--self-test" in argv:
        return self_test()
    if not argv or argv[0].startswith("-"):
        print(__doc__)
        return 2
    root = Path(argv[0])
    if "--run" in argv:
        print(json.dumps(load_run(root, argv[argv.index("--run") + 1]), indent=1, default=str))
        return 0
    runs = load_all(root)
    extra = json.loads(read(root / "session" / "tenant-start-stops.json", "{}") or "{}")
    extra_stops = {(k.split("-")[0], int(k.split("-")[1])): [tuple(x) for x in v] for k, v in extra.items()}
    text, summary = report(runs, extra_stops)
    print(text)
    if "--json" in argv:
        Path(argv[argv.index("--json") + 1]).write_text(json.dumps({"runs": runs, **summary}, indent=1, default=str) + "\n", encoding="utf-8")
    return 0


# ---------------------------------------------------------------- offline self-test (no host, no network)

def _write_run(root, rid, tenants, mode, mem_avail_mib, p99_bucket="0.0005", oom=0, restart=False, gen_busy=20):
    """Synthetic evidence for one run: 75 one-second samples, every tick in `p99_bucket`."""
    s, g = root / "server" / rid, root / "generator" / rid
    s.mkdir(parents=True)
    g.mkdir(parents=True)
    t0 = datetime(2026, 12, 17, 10, 0, 0, tzinfo=timezone.utc)
    iso = lambda t: t.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"
    (s / "run-meta.json").write_text(json.dumps({"run": rid, "n": len(tenants), "tenants": tenants}))
    (s / "ready.json").write_text(json.dumps({"ok": True}))
    edges = ["0.0005", "0.001", "0.0025", "0.005", "0.01", "0.025", "+Inf"]
    host, vm_lines = [], ["procs -----------memory---------- ---swap-- -----io---- -system-- -------cpu------- -----timestamp-----",
                          " r  b   swpd   free   buff  cache   si   so    bi    bo   in   cs us sy id wa st                 UTC"]
    gvm = list(vm_lines)
    for i in range(80):
        t = t0 + timedelta(seconds=i)
        host.append({"t": iso(t), "mem": {"MemTotal": 3812 * 1024, "MemAvailable": mem_avail_mib * 1024, "SwapTotal": 0, "SwapFree": 0},
                     "vm": {"oom_kill": oom if i > 40 else 0, "pswpout": 0}, "load1": 0.2})
        stamp = t.strftime("%Y-%m-%d %H:%M:%S")
        vm_lines.append(f" 0  0      0 1000 10 700 0 0 0 0 100 200 4 2 94 0 0 {stamp}")
        gvm.append(f" 0  0      0 1000 10 700 0 0 0 0 100 200 {gen_busy} 0 {100 - gen_busy} 0 0 {stamp}")
    (s / "host-1hz.ndjson").write_text("\n".join(json.dumps(h) for h in host) + "\n")
    (s / "server-vmstat.log").write_text("\n".join(vm_lines) + "\n")
    (g / "loadgen-vmstat.log").write_text("\n".join(gvm) + "\n")
    stats, before, after = [], [], []
    for i in range(0, 80, 2):
        stats.append(f"# t={iso(t0 + timedelta(seconds=i))}")
        for tid in tenants:
            for svc in SERVICES:
                stats.append(f"rpgt-{tid}-{svc} 1.00% 20MiB / 256MiB")
    (s / "docker-stats.log").write_text("\n".join(stats) + "\n")
    for tid in tenants:
        rows = []
        for i in range(80):
            n = 60.0 * i
            le = {e: (n if edges.index(e) >= edges.index(p99_bucket) else 0.0) for e in edges}
            rows.append({"t": iso(t0 + timedelta(seconds=i)), "hist": {"le": le, "count": n, "sum": n * 0.0002, "overruns": 0},
                         "status": {"hz": 60.0, "players": PLAYERS if mode == "loaded" else 0, "entities": 6}})
        (s / f"tenant-{tid}-1hz.ndjson").write_text("\n".join(json.dumps(r) for r in rows) + "\n")
        for svc in SERVICES:
            name = f"rpgt-{tid}-{svc}"
            before.append(f"name={name} status=running restarts=0 oomkilled=false started=2026-12-17T09:00:00Z")
            after.append(f"name={name} status=running restarts={1 if restart else 0} oomkilled=false started=2026-12-17T09:00:00Z")
        if mode == "loaded":
            (g / tid).mkdir()
            (g / tid / "result.json").write_text(json.dumps({
                "started": iso(t0), "config": {"players": PLAYERS, "ramp_players_per_sec": 20, "warmup_sec": 5, "duration_sec": 60},
                "client": {"players_joined": PLAYERS, "players_failed": 0, "sealed_players": PLAYERS, "sealed_binding_verified": PLAYERS,
                           "snapshots_received_ratio": 1.0, "rx_bytes_per_sec_per_player": 29000}, "verdict": {}}))
            (g / tid / "loadtest-stdout.txt").write_text("ramp issued in 1.25s\n")
    (s / "containers-before.txt").write_text("\n".join(before) + "\n")
    (s / "containers-after.txt").write_text("\n".join(after) + "\n")
    df = "Filesystem 1M-blocks Used Available Use% Mounted on\n/dev/root 6963M 4000M 2000M 60% /\n"
    (s / "disk-before.txt").write_text(df)
    (s / "disk-after.txt").write_text(df)
    chrony = "System time     : 0.000001000 seconds fast of NTP time\nLeap status     : Normal\n"
    for d in (s, g):
        (d / "chrony-before.txt").write_text(chrony)
        (d / "chrony-after.txt").write_text(chrony)
    (g / "generator-start-utc.txt").write_text(iso(t0) + "\n")
    (g / "generator-end-utc.txt").write_text(iso(t0 + timedelta(seconds=75)) + "\n")
    for f in ("containers-before.txt", "containers-after.txt"):
        (g / f).write_text("/rpg-nakama running\n")
    for f in ("cd-before.txt", "cd-after.txt"):
        (g / f).write_text("active=0\n")


def self_test():
    root = Path(tempfile.mkdtemp(prefix="density-selftest-"))
    fails = []

    def check(name, cond):
        print(("ok   " if cond else "FAIL ") + name)
        if not cond:
            fails.append(name)
    try:
        D = "dens-20261217"
        check("run id: cell", parse_id(f"{D}-n03-p025-r2") == {"kind": "cell", "n": 3, "mode": "loaded", "k": 2})
        check("run id: control", parse_id(f"{D}-c0post-r1") == {"kind": "control", "n": 0, "mode": "c0post", "k": 1})
        check("run id: smoke", parse_id(f"{D}-smoke-n01")["kind"] == "smoke")
        check("run id: rejects other prefix", parse_id("g1ab-20261216-c0-idle-r1") is None)
        text, summary = report([])
        check("empty maxima NOT_MEASURED in JSON", all(d["max_n"] == "NOT_MEASURED" for d in summary["density"].values()))
        check("empty maxima NOT_MEASURED in Markdown", text.count("max tenants per host **NOT_MEASURED**") == 2)
        invalid = {("idle", 1): {"pass": False, "runs": [], "stop": []}}
        check("invalid-only maximum NOT_MEASURED", decide(invalid)["idle"]["max_n"] == "NOT_MEASURED")
        incomplete = {("loaded", 1): {"pass": False, "runs": [{"valid": True}], "stop": []}}
        check("incomplete cell maximum NOT_MEASURED", decide(incomplete)["loaded"]["max_n"] == "NOT_MEASURED")
        stopped = decide({}, {("loaded", 1): [("tenant-start", "start failed")]})
        check("observed N=1 stop retains zero", stopped["loaded"]["max_n"] == 0 and stopped["loaded"]["bracketed"])
        for k in (1, 2, 3):
            _write_run(root, f"{D}-c0-r{k}", [], "c0", 3260)
            _write_run(root, f"{D}-n01-idle-r{k}", ["dens-01"], "idle", 2990)
            _write_run(root, f"{D}-n01-p025-r{k}", ["dens-01"], "loaded", 2950, p99_bucket="0.001")
            _write_run(root, f"{D}-n02-idle-r{k}", ["dens-01", "dens-02"], "idle", 2720)
        _write_run(root, f"{D}-n02-p025-r1", ["dens-01", "dens-02"], "loaded", 360, p99_bucket="0.01")
        r = load_run(root, f"{D}-n01-idle-r1")
        check("idle run valid", r["valid"])
        check("idle p99 inside the first bucket", r["per_tenant"]["dens-01"]["tick_p99_ms"] is not None
              and 0.49 < r["per_tenant"]["dens-01"]["tick_p99_ms"] <= 0.5)
        check("headroom computed", abs(r["host"]["headroom_min_pct"] - 2990 / 3812 * 100) < 1e-6)
        check("docker stats sum per tenant", r["per_tenant"]["dens-01"]["mem_sum_mib"] == 120.0)
        r = load_run(root, f"{D}-n01-p025-r1")
        check("loaded run valid", r["valid"])
        check("loaded p99 interpolated in 0.5-1 ms", 0.99 < r["per_tenant"]["dens-01"]["tick_p99_ms"] <= 1.0)
        check("loaded run no stop", r["stop_reasons"] == [])
        r = load_run(root, f"{D}-n02-p025-r1")
        check("memory stop at 360 MiB of 3812", "memory" in r["stop_kinds"])
        check("tick stop at p99 in 5-10 ms bucket", "tick" in r["stop_kinds"])
        check("binding order puts memory before tick", r["stop_kinds"][0] == "memory")
        dec = decide(cells(load_all(root)))
        check("idle max N = 2 (not bracketed)", dec["idle"]["max_n"] == 2 and dec["idle"]["first_fail_n"] is None)
        check("loaded max N = 1, first fail 2, memory", dec["loaded"] == {
            "max_n": 1, "first_fail_n": 2, "binding": "memory", "detail": dec["loaded"]["detail"], "bracketed": True})
        fp = footprint(load_all(root))
        check("idle footprint slope 270 MiB per tenant", abs(fp["idle"]["mem_per_tenant_mib"] - 270) < 1e-6)
        check("idle footprint outside docker stats 150 MiB", abs(fp["idle"]["outside_docker_stats_mib"] - 150) < 1e-6)
        est = estimate_shapes(3260, 3812, 310)
        check("estimate 4 GiB host = (3812-552-381.2)/310 = 9", est[0]["tenants_by_memory_est"] == 9)
        check("estimates are labelled", all(e["label"] == "ESTIMATE (linear)" for e in est))
        _write_run(root, f"{D}-n03-idle-r1", ["dens-01", "dens-02", "dens-03"], "idle", 2400, oom=1)
        r = load_run(root, f"{D}-n03-idle-r1")
        check("oom_kill counter fires the oom stop", r["stop_kinds"][:1] == ["oom"])
        _write_run(root, f"{D}-n03-idle-r2", ["dens-01", "dens-02", "dens-03"], "idle", 2400, restart=True)
        check("restart fires the restart stop", "restart" in load_run(root, f"{D}-n03-idle-r2")["stop_kinds"])
        _write_run(root, f"{D}-n03-idle-r3", ["dens-01", "dens-02", "dens-03"], "idle", 2400, gen_busy=80)
        r = load_run(root, f"{D}-n03-idle-r3")
        check("generator above 70% is INVALID", not r["valid"] and r.get("generator_bound"))
        dec = decide(cells(load_all(root)), {("idle", 4): [("tenant-start", "dens-04 not healthy")]})
        check("idle first fail 3 on oom", dec["idle"]["first_fail_n"] == 3 and dec["idle"]["binding"] == "oom")
        text, _ = report(load_all(root))
        check("report renders", "max tenants per host" in text)
        check("ols", ols([(0, 10), (1, 8), (2, 6)])["slope"] == -2)
    finally:
        shutil.rmtree(root, ignore_errors=True)
    print(f"self-test: {'PASS' if not fails else 'FAIL'} ({len(fails)} failed)")
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
