#!/usr/bin/env python3
"""G1 A/B (2026-12-16): per-run validity, per-cell summaries, A/B/C comparison, controls, I1 comparison.

Usage:
  analyze.py <results dir> [--json summary.json] [--run <run id>]

<results dir> is backend/loadtest/results/2026-12-16-g1-ab-<shortsha>/ with
  server/<run>/     status-1hz.ndjson metrics-1hz.log metrics-after.txt cpu-stat.log docker-stats.log
                    server-vmstat.log container-before.txt container-after.txt ready.txt
                    docker-ps-before.txt docker-ps-after.txt chrony-before.txt chrony-after.txt
  generator/<run>/  result.json loadtest-stdout.txt loadgen-vmstat.log generator-start-utc.txt
                    generator-end-utc.txt containers-before.txt containers-after.txt
                    ci-runner-cpu.log chrony-before.txt chrony-after.txt cd-before.txt cd-after.txt
                    runners-before.txt runners-after.txt
  session/images.json   {"a": {"sha", "id", "revision"}, "c": ..., "b": ...} written by control.py

Rules are the ones fixed in backend/docs/measurements/2026-12-16-g1-ab.md (sections 3.5, 3.7, 3.8).
The measured window is [started + ramp + warmup, +60 s], as I1 (2026-12-10-load-i1/analyze.py).
Smoke runs (g1ab-*-smoke-*) are listed and not analysed.

The module is also imported by control.py: load_run() after every run, gate100() before the
100-player block.
"""
import json
import re
import statistics as st
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

WARMUP_DEFAULT = 5.0
WINDOW = 60.0
GATE_P99_MS = 8.33
BUDGET_P99_MS = 16.67

RUN_RE = re.compile(
    r"^g1ab-\d{8}-(?:(?P<img>[acb])(?P<nocap>-nocap)?-p(?P<lvl>\d{3})-r(?P<k>\d+)"
    r"|c0-idle-r(?P<ck>\d+)|smoke-(?P<smoke>[acb]))$")

# I1 (2026-12-10-load-i1.md section 5.2, build 7f3ded9, shared host): median, (min, max).
I1 = {
    25: {"p99": (0.99, 0.99, 1.48), "mean": (0.23, 0.23, 0.24), "p50": (0.28, 0.28, 0.28), "cpu": (7.6, None, None), "kib": (28.4, 28.3, 29.2), "ws": (76, None, None)},
    50: {"p99": (2.42, 2.40, 2.44), "mean": (0.34, 0.33, 0.34), "p50": (0.34, 0.33, 0.34), "cpu": (14.6, None, None), "kib": (38.5, 36.4, 39.2), "ws": (84, None, None)},
    100: {"p99": (7.36, 6.57, 7.90), "mean": (0.69, 0.67, 0.73), "p50": (0.34, 0.34, 0.34), "cpu": (33.8, None, None), "kib": (56.9, 56.5, 57.3), "ws": (105, None, None)},
}

# Noise bands (record 3.8 rule 2). Each takes the median of the first arm.
BANDS = {
    "tick_p99_ms": lambda m: max(0.25, 0.15 * m),
    "tick_mean_ms": lambda m: max(0.02, 0.08 * m),
    "cpu_med": lambda m: 3.0,
    "rx_kib": lambda m: 0.03 * m,
    "ws_mib": lambda m: 0.10 * m,
}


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
    return st.median(xs) if xs else None


def read(path, default=""):
    p = Path(path)
    return p.read_text(encoding="utf-8", errors="replace") if p.exists() else default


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
        t = ts(parts[-2] + "T" + parts[-1])
        if w0 <= t <= w1:
            d = dict(zip(hdr, parts))
            rows.append((int(d["us"]) + int(d["sy"]), int(d["st"])))
    busy = [r[0] for r in rows]
    steal = [r[1] for r in rows]
    return {"n": len(rows), "busy_med": med(busy), "busy_max": max(busy) if busy else None,
            "st_med": med(steal), "st_max": max(steal) if steal else None}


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


def first_value(sample, prefix):
    vals = [v for k, v in sample.items() if k.startswith(prefix)]
    return sum(vals) if vals else 0.0


def window_hist(samples, w0, w1):
    inside = [s for s in samples if w0 <= s[0] <= w1]
    if len(inside) < 2:
        return None
    a, b = inside[0], inside[-1]
    ba, bb = buckets(a[1]), buckets(b[1])
    edges = sorted(bb)
    if not edges:
        return None
    cum = {e: bb[e] - ba.get(e, 0.0) for e in edges}
    total = cum[float("inf")]
    highest, prev = None, 0.0
    for e in edges:
        if cum[e] - prev > 0:
            highest = e
        prev = cum[e]

    def above(edge):
        # share of ticks above the largest exported edge that is <= `edge` (the edge itself when exported)
        es = [e for e in edges if e != float("inf") and e <= edge + 1e-12]
        return (total - cum[max(es)]) / total if (total and es) else None

    def quantile(q):
        if total <= 0:
            return None
        want, lower, prior = total * q, 0.0, 0.0
        for edge in edges:
            count = cum[edge]
            if count >= want:
                if edge == float("inf"):
                    return lower * 1000
                return (lower + (edge - lower) * (want - prior) / (count - prior)) * 1000
            lower, prior = edge, count
        return None

    cnt = first_value(b[1], "gameserver_tick_duration_seconds_count") - first_value(a[1], "gameserver_tick_duration_seconds_count")
    sm = first_value(b[1], "gameserver_tick_duration_seconds_sum") - first_value(a[1], "gameserver_tick_duration_seconds_sum")
    ov = first_value(b[1], "gameserver_tick_overruns_total") - first_value(a[1], "gameserver_tick_overruns_total")
    return {"ticks": total, "highest_bucket_ms": None if highest is None else (highest * 1000 if highest != float("inf") else "+Inf"),
            "p99_bucket_ms": next((e * 1000 if e != float("inf") else "+Inf"
                                   for e in edges if total > 0 and cum[e] >= total * 0.99), None),
            "above_10ms": above(0.01), "above_25ms": above(0.025), "above_50ms": above(0.05),
            "mean_ms": sm / cnt * 1000 if cnt else None, "overruns_window": ov,
            "p50_ms": quantile(0.5), "p99_ms": quantile(0.99),
            "span_s": (b[0] - a[0]).total_seconds()}


def cpu_stat(path, w0, w1):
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
            rows.append((t, int(kv["usage_usec"]), int(kv.get("nr_periods", 0)), int(kv.get("nr_throttled", 0)), int(kv.get("throttled_usec", 0))))
        except (KeyError, ValueError):
            continue
    inside = [r for r in rows if w0 <= r[0] <= w1]
    if len(inside) < 2:
        return None
    pct = []
    for a, b in zip(inside, inside[1:]):
        dt = (b[0] - a[0]).total_seconds()
        if dt > 0:
            pct.append((b[1] - a[1]) / (dt * 1e6) * 100)
    a, b = inside[0], inside[-1]
    per, thr = b[2] - a[2], b[3] - a[3]
    return {"cpu_med": med(pct), "cpu_max": max(pct) if pct else None, "periods": per, "throttled": thr,
            "throttled_share": thr / per if per else None, "throttled_ms": (b[4] - a[4]) / 1000}


def docker_stats(path, w0, w1):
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
        if t is None or not (w0 <= t <= w1) or not line.startswith("g1ab-gs "):
            continue
        m = re.match(r"([\d.]+)(MiB|GiB|KiB)", line.split()[2])
        if m:
            mem.append(float(m.group(1)) * {"KiB": 1 / 1024, "MiB": 1, "GiB": 1024}[m.group(2)])
    return {"load1_max": max(load1) if load1 else None, "load1_med": med(load1), "mem_max_mib": max(mem) if mem else None}


def status_series(path, w0, w1):
    rows = []
    for line in read(path).splitlines():
        try:
            d = json.loads(line)
        except ValueError:
            continue
        if "tick" not in d or d.get("tick") is None:
            continue
        rows.append((ts(d["t"]), d))
    inside = [r for r in rows if w0 <= r[0] <= w1]
    if len(inside) < 2:
        return None
    a, b = inside[0][1], inside[-1][1]
    g = (b.get("gathered") or 0) - (a.get("gathered") or 0)
    s = (b.get("shed") or 0) - (a.get("shed") or 0)
    hz = [r[1]["hz"] for r in inside if r[1].get("hz") is not None]
    return {"hz_med": med(hz), "hz_min": min(hz) if hz else None,
            "shed_pct": s / g * 100 if g else None, "max_gather": max((r[1].get("max_gather") or 0) for r in inside),
            "players_med": med([r[1].get("players") for r in inside if r[1].get("players") is not None]),
            "entities_med": med([r[1].get("entities") for r in inside if r[1].get("entities") is not None])}


def runner_cpu(path, w0, w1):
    """CPU of the runner services' cgroups over the window, as a share of 2 vCPU (cgroup usage_usec deltas)."""
    rows = []
    for line in read(path).splitlines():
        parts = line.split()
        if not parts:
            continue
        try:
            t = ts(parts[0])
        except ValueError:
            continue
        kv = {}
        for p in parts[1:]:
            k, _, v = p.partition("=")
            try:
                kv[k] = float(v)
            except ValueError:
                pass
        rows.append((t, kv))
    inside = [r for r in rows if w0 <= r[0] <= w1]
    if len(inside) < 2:
        return None
    a, b = inside[0], inside[-1]
    dt = (b[0] - a[0]).total_seconds()
    used = sum(b[1][k] - a[1].get(k, b[1][k]) for k in b[1] if k.startswith("actions.runner."))
    return {"runner_cpu_pct_of_2vcpu": used / (dt * 1e6 * 2) * 100 if dt > 0 else None,
            "ps_pcpu_sum_max": max((r[1].get("ps_pcpu_sum") or 0) for r in inside)}


def chrony_offset(text):
    """Seconds of system time offset, or None when it cannot be read. 'Leap status : Normal' is required."""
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


def parse_id(run_id):
    m = RUN_RE.match(run_id)
    if not m:
        return None
    d = m.groupdict()
    if d["smoke"]:
        return {"kind": "smoke", "img": d["smoke"]}
    if d["ck"]:
        return {"kind": "control", "img": "b", "k": int(d["ck"]), "players": 0}
    return {"kind": "cell", "img": d["img"], "nocap": bool(d["nocap"]), "players": int(d["lvl"]), "k": int(d["k"])}


# ---------------------------------------------------------------- one run

def load_roles(root):
    """session/run-roles.json: {run id: "pair"} for the capped B runs placed next to the no-limit runs."""
    return json.loads(read(Path(root) / "session" / "run-roles.json", "{}") or "{}")


def load_run(root, rid, images=None, roles=None):
    root = Path(root)
    meta = parse_id(rid)
    g, s = root / "generator" / rid, root / "server" / rid
    out = {"run": rid, **(meta or {})}
    if images is None:
        images = json.loads(read(root / "session" / "images.json", "{}") or "{}")
    if roles is None:
        roles = load_roles(root)
    out["role"] = roles.get(rid, "cell")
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
            "sealed": c["sealed_players"], "binding": c["sealed_binding_verified"],
            "tick_p50_ms": sv["tick_p50_sec"] * 1000, "tick_p95_ms": sv["tick_p95_sec"] * 1000,
            "tick_p99_ms": sv["tick_p99_sec"] * 1000, "tick_mean_ms": sv["tick_mean_sec"] * 1000,
            "tick_count": sv.get("tick_count"), "ticks_per_sec": sv.get("ticks_per_sec"),
            "restarted_mid_run": bool(sv.get("restarted_mid_run")),
            "rx_kib": c["rx_bytes_per_sec_per_player"] / 1024, "rx_kb": c["rx_bytes_per_sec_per_player"] / 1000,
            "tx_b": c["tx_bytes_per_sec_per_player"],
            "snap_p99_ms": c["snapshot_interval"]["p99_ms"], "ack_p99_ms": c["ack_latency"]["p99_ms"],
            "recv_ratio": c["snapshots_received_ratio"], "retx_ratio": c["kcp"]["retrans_ratio"],
            "ws_mib": sv["working_set_bytes"] / 2**20, "alloc_mb_s": sv["alloc_bytes_per_sec"] / 1e6,
            "gc_gen0": sv.get("gc_gen0_window"), "gc_gen1": sv.get("gc_gen1_window"), "gc_gen2": sv.get("gc_gen2_window"),
            "gc_pause_ratio": sv.get("gc_pause_ratio"),
            "verdict": "INVALID" if v.get("invalid") else ("DEGRADED" if v.get("degraded") else "ok"),
            "verdict_reason": v.get("reason", ""), "ramp_s": ramp, "started": started.isoformat(),
        })
    else:
        gs, ge = g / "generator-start-utc.txt", g / "generator-end-utc.txt"
        if not (gs.exists() and ge.exists()):
            out.update({"valid": False, "invalid_reasons": ["no generator evidence"], "players": out.get("players", 0)})
            return out
        w0, w1 = ts(read(gs)), ts(read(ge))
        out.setdefault("players", 0)
        out["started"] = w0.isoformat()
    out["window"] = [w0.isoformat(), w1.isoformat()]
    out["hist"] = window_hist(metric_samples(s / "metrics-1hz.log"), w0, w1)
    after = read(s / "metrics-after.txt")
    m = re.search(r"^gameserver_tick_overruns_total\S* (\S+)$", after, re.M)
    out["overruns_since_restart"] = float(m.group(1)) if m else 0.0
    out["overrun_series_present"] = bool(m)
    out["container_cpu"] = cpu_stat(s / "cpu-stat.log", w0, w1)
    out["server_host"] = vmstat(s / "server-vmstat.log", w0, w1)
    out["server_host"].update(docker_stats(s / "docker-stats.log", w0, w1))
    out["gen_host"] = vmstat(g / "loadgen-vmstat.log", w0, w1)
    out["gen_runner_cpu"] = runner_cpu(g / "ci-runner-cpu.log", w0, w1)
    out["status"] = status_series(s / "status-1hz.ndjson", w0, w1)
    out["ready"] = read(s / "ready.txt").strip()
    ca, cb = container_kv(read(s / "container-after.txt")), container_kv(read(s / "container-before.txt"))
    out["container"] = cb
    out["oomkilled"] = ca.get("oomkilled") == "true"
    out["restarts"] = int(ca.get("restarts", "0") or 0)
    out["container_status"] = ca.get("status")
    out["co_containers"] = sorted({ln.split()[0] for f in ("docker-ps-before.txt", "docker-ps-after.txt")
                                   for ln in read(s / f).splitlines() if ln.strip() and ln.split()[0] != "g1ab-gs"})
    out["gen_containers_unchanged"] = read(g / "containers-before.txt") == read(g / "containers-after.txt")
    out["cd_active"] = any(read(g / f).strip().startswith("active=1") for f in ("cd-before.txt", "cd-after.txt"))
    out["runners_busy_before"] = [ln for ln in read(g / "runners-before.txt").splitlines() if "busy=true" in ln]
    out["runners_busy_after"] = [ln for ln in read(g / "runners-after.txt").splitlines() if "busy=true" in ln]
    offs = []
    for host_dir in (s, g):
        for f in ("chrony-before.txt", "chrony-after.txt"):
            offs.append(chrony_offset(read(host_dir / f)))
    out["chrony_max_offset_s"] = max((o[0] for o in offs if o[0] is not None), default=None)
    out["chrony_ok"] = all(o[0] is not None and o[1] for o in offs)

    # ---- validity, record 3.5 ----
    why = []
    if not r and meta and meta["kind"] == "cell":
        why.append("loadtest result.json missing")
    required_server = ("status-1hz.ndjson", "metrics-1hz.log", "cpu-stat.log", "docker-stats.log", "server-vmstat.log")
    required_generator = ("loadgen-vmstat.log", "ci-runner-cpu.log")
    missing = [f"server/{f}" for f in required_server if not read(s / f).strip()]
    missing += [f"generator/{f}" for f in required_generator if not read(g / f).strip()]
    if missing:
        why.append("sampler files missing/empty: " + ", ".join(missing))
    if r:
        if r.get("verdict", {}).get("invalid"):
            why.append("loadtest INVALID: " + r["verdict"].get("reason", "unspecified"))
        if out["joined"] < out["players"] or out["failed"] > 0:
            why.append("join/drop")
        if out["sealed"] < out["players"] or out["binding"] < out["players"]:
            why.append("sealed handshake or binding not verified for every player")
        if out["recv_ratio"] > 1.05:
            why.append("recv ratio > 1.05")
        if out["restarted_mid_run"]:
            why.append("loadtest restarted_mid_run")
    elif meta and meta["kind"] != "smoke" and out["hist"] is None:
        why.append("no server samples in the window")
    if out["oomkilled"] or out["restarts"] or out["container_status"] != "running":
        why.append("server restart/OOM")
    if not out["ready"].startswith("ready players_online=0 connections=0"):
        why.append("not clean at start")
    img = (meta or {}).get("img")
    if img and images.get(img):
        want = images[img]
        if out["container"].get("image") != want.get("id") or out["container"].get("revision") != want.get("sha"):
            why.append("container image/revision differs from the recorded build")
    if not out["container"]:
        why.append("container facts missing")
    else:
        cb = out["container"]
        nocap = bool(meta and meta.get("nocap"))
        if (cb.get("nanocpus") != ("0" if nocap else "1000000000")) or cb.get("memory") != "268435456" \
                or cb.get("readonly") != "true" or cb.get("user") != "65532:65532" \
                or cb.get("pids") != "256" or cb.get("capdrop") != "[ALL]":
            why.append("container HostConfig differs from the record")
    gh = out["gen_host"]
    if gh["busy_med"] is None:
        why.append("no generator vmstat")
    elif gh["busy_med"] > 70 or (gh["st_med"] or 0) > 10:
        why.append("generator CPU/steal")
    sh = out["server_host"]
    if sh["busy_med"] is None:
        why.append("no server vmstat")
    if (sh["load1_max"] or 0) > 3 or (sh["st_med"] or 0) > 10:
        why.append("server host load/steal")
    if out["co_containers"]:
        why.append("server host not quiet: " + ",".join(out["co_containers"]))
    if not out["gen_containers_unchanged"]:
        why.append("generator VM containers changed")
    if out["cd_active"]:
        why.append("cd.yml run active")
    if not out["chrony_ok"] or (out["chrony_max_offset_s"] or 0) > 0.2:
        why.append("clock not NTP-true on both hosts")
    if r and out["hist"] and out.get("tick_count"):
        diff = abs(out["hist"]["ticks"] - out["tick_count"]) / out["tick_count"]
        out["tick_count_diff"] = diff
        if diff > 0.05:
            why.append("1 Hz differencing and loadtest differencing disagree on tick count")
        out["tick_p99_crosscheck_delta_ms"] = out["hist"]["p99_ms"] - out["tick_p99_ms"]
    if out["hist"] is None or out["container_cpu"] is None or out["status"] is None or out["gen_runner_cpu"] is None:
        why.append("sampler window incomplete")
    out["invalid_reasons"] = why
    out["valid"] = not why
    if out.get("hist") and r:
        out["gate_pass"] = bool(out["valid"] and out["tick_p99_ms"] < GATE_P99_MS and out["hist"]["overruns_window"] == 0)
        out["budget_pass"] = out["tick_p99_ms"] < BUDGET_P99_MS
    return out


def load_all(root):
    root = Path(root)
    images = json.loads(read(root / "session" / "images.json", "{}") or "{}")
    roles = load_roles(root)
    ids = sorted(p.name for p in (root / "server").iterdir() if p.is_dir() and RUN_RE.match(p.name)) if (root / "server").is_dir() else []
    return [load_run(root, rid, images, roles) for rid in ids if (parse_id(rid) or {}).get("kind") != "smoke"]


# ---------------------------------------------------------------- statistics and decisions

def arm_of(o):
    """a, c, b for the Latin-square cells; b-nocap for the no-limit runs; b-pair for the capped B runs next to them."""
    if o.get("nocap"):
        return "b-nocap"
    return "b-pair" if o.get("role") == "pair" else o["img"]


def cells(res):
    """{(arm, level): [valid runs]}"""
    by = {}
    for o in res:
        if o.get("kind") == "cell" and o["valid"]:
            by.setdefault((arm_of(o), o["players"]), []).append(o)
    return by


def vals(runs, key):
    xs = []
    for o in runs:
        x = o
        for part in key.split("."):
            x = x.get(part) if isinstance(x, dict) else None
        if isinstance(x, (int, float)):
            xs.append(float(x))
    return xs


def compare(xs_a, xs_b, band_fn):
    """Record 3.8 rule 2: counts only if the min-max ranges do not overlap AND |delta of medians| > band."""
    if not xs_a or not xs_b:
        return None
    ma, mb = st.median(xs_a), st.median(xs_b)
    band = band_fn(ma)
    disjoint = max(xs_a) < min(xs_b) or max(xs_b) < min(xs_a)
    d = mb - ma
    enough = len(xs_a) >= 3 and len(xs_b) >= 3
    return {"med_a": ma, "med_b": mb, "delta": d, "rel": d / ma if ma else None, "band": band,
            "ranges_disjoint": disjoint, "over_band": abs(d) > band, "enough_repeats": enough,
            "counts": enough and disjoint and abs(d) > band,
            "range_a": (min(xs_a), max(xs_a)), "range_b": (min(xs_b), max(xs_b)), "n_a": len(xs_a), "n_b": len(xs_b)}


def gate100(res):
    """Record 3.7: run 100 players only if every 50-player run of A and of B is valid and passes."""
    c = [o for o in res if o.get("kind") == "cell" and o["players"] == 50 and arm_of(o) in ("a", "b")]
    # an INVALID run that was repeated is replaced by its repeat: judge the latest valid runs and
    # require that no (img, 50) cell is left without 3 valid runs
    problems = []
    for img in ("a", "b"):
        runs = [o for o in c if o["img"] == img]
        ok = [o for o in runs if o["valid"]]
        if len(ok) < 3:
            problems.append(f"{img}: {len(ok)} valid 50-player runs (need 3)")
        for o in ok:
            if not o.get("gate_pass"):
                problems.append(f"{o['run']}: p99 {o['tick_p99_ms']:.2f} ms, overruns in window {o['hist']['overruns_window'] if o.get('hist') else 'n/a'}")
    return {"go": not problems, "reason": "; ".join(problems) if problems else "every valid 50-player run of A and B passed"}


def fmt(x, nd=2):
    if x is None:
        return "-"
    if isinstance(x, str):
        return x
    return f"{x:.{nd}f}"


def triple(xs, nd=2):
    if not xs:
        return "-"
    return f"{fmt(st.median(xs), nd)} ({fmt(min(xs), nd)}-{fmt(max(xs), nd)})"


GETTERS = [
    ("base-tick p50 (ms)", "tick_p50_ms", 2),
    ("**base-tick p99 (ms)**", "tick_p99_ms", 2),
    ("base-tick mean (ms)", "tick_mean_ms", 3),
    ("server 1 Hz tick p99 (ms)", "hist.p99_ms", 3),
    ("1 Hz minus loadtest p99 (ms)", "tick_p99_crosscheck_delta_ms", 3),
    ("ticks above 10 ms (share 0-1)", "hist.above_10ms", 4),
    ("ticks above 25 ms (share 0-1)", "hist.above_25ms", 4),
    ("ticks above 50 ms (share 0-1)", "hist.above_50ms", 4),
    ("overruns in the window", "hist.overruns_window", 0),
    ("overruns since restart", "overruns_since_restart", 0),
    ("achieved tick, /status median (Hz)", "status.hz_med", 2),
    ("container CPU median (% of one core)", "container_cpu.cpu_med", 1),
    ("container CPU max (% of one core)", "container_cpu.cpu_max", 1),
    ("CFS throttled share of periods (frac)", "container_cpu.throttled_share", 4),
    ("CFS throttled time in window (ms)", "container_cpu.throttled_ms", 1),
    ("server host busy us+sy median (%)", "server_host.busy_med", 1),
    ("server host busy us+sy max (%)", "server_host.busy_max", 0),
    ("server host steal max (%)", "server_host.st_max", 0),
    ("server host load1 max", "server_host.load1_max", 2),
    ("generator busy median (% of 2 vCPU)", "gen_host.busy_med", 1),
    ("generator busy max (%)", "gen_host.busy_max", 0),
    ("generator steal max (%)", "gen_host.st_max", 0),
    ("runner services CPU (% of 2 vCPU)", "gen_runner_cpu.runner_cpu_pct_of_2vcpu", 2),
    ("downstream per client (KiB/s)", "rx_kib", 1),
    ("downstream per client (KB/s)", "rx_kb", 1),
    ("snapshot interval p99 (ms)", "snap_p99_ms", 1),
    ("shed / gathered (%)", "status.shed_pct", 2),
    ("snapshots received ratio", "recv_ratio", 4),
    ("working set, loadtest scrape (MiB)", "ws_mib", 0),
    ("docker stats memory max (MiB)", "server_host.mem_max_mib", 0),
    ("allocation rate (MB/s)", "alloc_mb_s", 1),
    ("GC gen0 / window", "gc_gen0", 0),
    ("GC gen1 / window", "gc_gen1", 0),
    ("GC gen2 / window", "gc_gen2", 0),
    ("GC pause share of wall time (0-1)", "gc_pause_ratio", 4),
]


def print_runs(res):
    print("| run | valid | verdict | p50 | p99 | mean | top bucket | overruns win/total | Hz | ctr CPU med/max | thr share | srv busy med | gen busy med | runner CPU | KiB/s | WS MiB | gate |")
    print("|" + "---|" * 17)
    for o in res:
        h, c, sh, gh = o.get("hist") or {}, o.get("container_cpu") or {}, o["server_host"], o["gen_host"]
        rc = (o.get("gen_runner_cpu") or {}).get("runner_cpu_pct_of_2vcpu")
        print(f"| {o['run']} | {'valid' if o['valid'] else 'INVALID: ' + ', '.join(o['invalid_reasons'])} | {o.get('verdict', '-')} | "
              f"{fmt(o.get('tick_p50_ms'))} | {fmt(o.get('tick_p99_ms'))} | {fmt(o.get('tick_mean_ms') or h.get('mean_ms'), 3)} | {h.get('highest_bucket_ms')} | "
              f"{fmt(h.get('overruns_window'), 0)}/{fmt(o['overruns_since_restart'], 0)} | {fmt((o.get('status') or {}).get('hz_med'))} | "
              f"{fmt(c.get('cpu_med'), 1)}/{fmt(c.get('cpu_max'), 1)} | {fmt(c.get('throttled_share'), 3)} | "
              f"{fmt(sh['busy_med'], 1)} | {fmt(gh['busy_med'], 1)} | {fmt(rc, 2)} | {fmt(o.get('rx_kib'), 1)} | {fmt(o.get('ws_mib'), 0)} | "
              f"{'PASS' if o.get('gate_pass') else ('-' if 'gate_pass' not in o else 'FAIL')} |")


def print_levels(res):
    by = cells(res)
    for lvl in sorted({k[1] for k in by}):
        arms = [(arm, by[(arm, l)]) for (arm, l) in sorted(by, key=lambda k: (ARM_ORDER.index(k[0]), k[1])) if l == lvl]
        print()
        print(f"#### {lvl} players (median (min-max) of valid runs)")
        print("| quantity | " + " | ".join(f"{n} (n={len(r)})" for n, r in arms) + " |")
        print("|---|" + "---|" * len(arms))
        for name, key, nd in GETTERS:
            print(f"| {name} | " + " | ".join(triple(vals(r, key), nd) for _, r in arms) + " |")
        gp = [f"{sum(1 for o in r if o.get('gate_pass'))}/{len(r)}" for _, r in arms]
        print("| runs passing the gate (p99 < 8.33 ms, 0 overruns) | " + " | ".join(gp) + " |")
        bp = [f"{sum(1 for o in r if o.get('budget_pass'))}/{len(r)}" for _, r in arms]
        print("| runs under 16.67 ms | " + " | ".join(bp) + " |")


ARM_ORDER = ["a", "c", "b", "b-nocap", "b-pair"]

METRICS = [("tick p99 (ms)", "tick_p99_ms", 2), ("tick mean (ms)", "tick_mean_ms", 3), ("container CPU median (%)", "cpu_med", 1),
           ("downstream (KiB/s)", "rx_kib", 1), ("working set (MiB)", "ws_mib", 0)]


def getv(runs, key):
    return vals(runs, "container_cpu.cpu_med" if key == "cpu_med" else key)


def print_ab(res):
    by = cells(res)
    print()
    print("### A / C / B comparison (record 3.8 rules 2 and 3: counts = ranges disjoint AND |delta| above the band)")
    print("| level | metric | pair | median first -> second | delta (rel) | band | ranges disjoint | counts |")
    print("|---|---|---|---|---|---|---|---|")
    signs = {}
    for lvl in sorted({k[1] for k in by}):
        for pair in (("a", "c"), ("c", "b"), ("a", "b")):
            ra, rb = by.get((pair[0], lvl)), by.get((pair[1], lvl))
            if not ra or not rb:
                continue
            for name, key, nd in METRICS:
                band_key = {"cpu_med": "cpu_med"}.get(key, key)
                cmp_ = compare(getv(ra, key), getv(rb, key), BANDS[band_key])
                if not cmp_:
                    continue
                rel = "-" if cmp_["rel"] is None else f"{cmp_['rel'] * 100:+.1f}%"
                print(f"| {lvl} | {name} | {pair[0].upper()}->{pair[1].upper()} | {fmt(cmp_['med_a'], nd)} -> {fmt(cmp_['med_b'], nd)} | "
                      f"{cmp_['delta']:+.{nd}f} ({rel}) | {fmt(cmp_['band'], nd)} | {'yes' if cmp_['ranges_disjoint'] else 'no'} | **{'COUNTS' if cmp_['counts'] else 'no'}** |")
                if pair == ("a", "b") and key in ("tick_p99_ms", "tick_mean_ms"):
                    signs.setdefault(key, {})[lvl] = (1 if cmp_["delta"] > 0 else -1 if cmp_["delta"] < 0 else 0, cmp_["counts"])
    print()
    for key, d in signs.items():
        same = len({v[0] for v in d.values()}) == 1
        any_counts = any(v[1] for v in d.values())
        print(f"- {key}: A->B sign by level {{{', '.join(f'{l}: {v[0]:+d}' for l, v in sorted(d.items()))}}}; counted at {sorted(l for l, v in d.items() if v[1]) or 'no level'}; "
              f"headline 'B differs from A' needs a counted level and one sign everywhere: {'MET' if (same and any_counts) else 'NOT MET'}")


def print_i1(res):
    by = cells(res)
    print()
    print("### Dedicated host versus I1 (shared host, build 7f3ded9 lies between C and B; five things differ, record 2.1)")
    print("| level | metric | I1 median (min-max) | C median (min-max) | B median (min-max) | B minus I1 | B below I1 range by more than the p99 band |")
    print("|---|---|---|---|---|---|---|")
    for lvl in sorted({k[1] for k in by if k[1] in I1}):
        for name, key, ik, nd in (("tick p99 (ms)", "tick_p99_ms", "p99", 2), ("tick mean (ms)", "tick_mean_ms", "mean", 3),
                                  ("tick p50 (ms)", "tick_p50_ms", "p50", 2), ("downstream (KiB/s)", "rx_kib", "kib", 1)):
            i1 = I1[lvl][ik]
            xc, xb = vals(by.get(("c", lvl), []), key), vals(by.get(("b", lvl), []), key)
            delta = (st.median(xb) - i1[0]) if xb else None
            below = ""
            if key == "tick_p99_ms" and xb and i1[1] is not None:
                below = "yes" if max(xb) < i1[1] - BANDS["tick_p99_ms"](i1[0]) else "no"
            rng = f"{fmt(i1[0], nd)}" + (f" ({fmt(i1[1], nd)}-{fmt(i1[2], nd)})" if i1[1] is not None else "")
            print(f"| {lvl} | {name} | {rng} | {triple(xc, nd)} | {triple(xb, nd)} | {fmt(delta, nd) if delta is None else f'{delta:+.{nd}f}'} | {below} |")


def print_attribution(res):
    by = cells(res)
    print()
    print("### Attribution of the 100-player change (record 3.8 rule 5)")
    ra, rb, rc = (by.get((i, 100)) for i in ("a", "b", "c"))
    if len(ra or []) < 3 or len(rb or []) < 3:
        print("- The 100-player block did not run or is incomplete: the TIER-SIZING 5.1 question stays OPEN and condition 13 is not CLOSED.")
        return
    ab = compare(getv(ra, "tick_p99_ms"), getv(rb, "tick_p99_ms"), BANDS["tick_p99_ms"])
    ac = compare(getv(ra, "tick_p99_ms"), getv(rc, "tick_p99_ms"), BANDS["tick_p99_ms"]) if rc else None
    cb = compare(getv(rc, "tick_p99_ms"), getv(rb, "tick_p99_ms"), BANDS["tick_p99_ms"]) if rc else None
    xb = vals(rb, "tick_p99_ms")
    below_i1 = bool(xb) and max(xb) < I1[100]["p99"][1] - BANDS["tick_p99_ms"](I1[100]["p99"][0])
    if ab and ab["counts"]:
        which = "the hooks step (A->C)" if (ac and ac["counts"]) else ("the later changes (C->B)" if (cb and cb["counts"]) else "neither step alone (both inside the band)")
        print(f"- A->B counted at 100 players ({ab['delta']:+.2f} ms): the code contributes; the larger step is {which}.")
    elif below_i1:
        print("- A->B not counted, and B's p99 range sits below I1's range by more than the band: "
              "the preregistered rule 5 selects 'the shared host's co-tenants contributed'. "
              "The five simultaneous changes in record 2.1/3.10 prevent isolating co-tenant causation or its size.")
    else:
        print("- A->B not counted and B is not below I1's range: the I1 reading is NOT ATTRIBUTED to the code or to the co-tenants; "
              "remaining candidates (untested): the Postgres/Redis store, the generator host, the day.")


def print_headroom(res):
    by = cells(res)
    print()
    print("### Host-headroom cell (record 3.8 rule 6)")
    for lvl in sorted({k[1] for k in by if k[0] == "b-nocap"}):
        nc, cp = by.get(("b-nocap", lvl)), by.get(("b-pair", lvl))
        if not nc or not cp:
            print(f"- {lvl} players: no-limit runs {len(nc or [])}, paired capped runs {len(cp or [])}: comparison needs both")
            continue
        for name, key, nd in METRICS:
            cmp_ = compare(getv(cp, key), getv(nc, key), BANDS["cpu_med" if key == "cpu_med" else key])
            if cmp_:
                print(f"- {lvl} players, {name}: capped B {fmt(cmp_['med_a'], nd)} {cmp_['range_a']} -> no-limit B {fmt(cmp_['med_b'], nd)} {cmp_['range_b']}; "
                      f"delta {cmp_['delta']:+.{nd}f}, band {fmt(cmp_['band'], nd)}, {'COUNTS' if cmp_['counts'] else 'does not count'}")


def print_controls(res):
    ctl = sorted([o for o in res if o.get("kind") == "control"], key=lambda o: o["started"])
    print()
    print("### Controls and drift check (record 3.4)")
    for o in ctl:
        h, c, sh = o.get("hist") or {}, o.get("container_cpu") or {}, o["server_host"]
        print(f"- {o['run']}: {'valid' if o['valid'] else 'INVALID ' + str(o['invalid_reasons'])}; ticks {fmt(h.get('ticks'), 0)}, top bucket {h.get('highest_bucket_ms')}, "
              f"mean {fmt(h.get('mean_ms'), 4)} ms, hz {fmt((o.get('status') or {}).get('hz_med'))}, ctr CPU {fmt(c.get('cpu_med'), 2)}/{fmt(c.get('cpu_max'), 2)} %, "
              f"host busy med {fmt(sh['busy_med'], 1)} / max {sh['busy_max']}, steal max {sh['st_max']}, load1 max {sh['load1_max']}")
    valid_ctl = [o for o in ctl if o["valid"]]
    if len(valid_ctl) >= 2:
        a, b = valid_ctl[0], valid_ctl[-1]
        checks = [("host busy (+-2)", (b["server_host"]["busy_med"] or 0) - (a["server_host"]["busy_med"] or 0), 2),
                  ("container CPU (+-1)", ((b.get("container_cpu") or {}).get("cpu_med") or 0) - ((a.get("container_cpu") or {}).get("cpu_med") or 0), 1),
                  ("steal (+-1)", (b["server_host"]["st_max"] or 0) - (a["server_host"]["st_max"] or 0), 1),
                  ("load1 (+-0.3)", (b["server_host"]["load1_max"] or 0) - (a["server_host"]["load1_max"] or 0), 0.3)]
        same_bucket = (a.get("hist") or {}).get("p99_bucket_ms") == (b.get("hist") or {}).get("p99_bucket_ms")
        for name, d, bound in checks:
            print(f"  - r2 - r1 {name}: {d:+.2f} {'within' if abs(d) <= bound else 'OUTSIDE'}")
        print(f"  - tick bucket {'same' if same_bucket else 'DIFFERENT'}")


def print_position(res):
    """Order effect: slope of the tick mean against run start time, per level, after removing each (image, level) median."""
    by = cells(res)
    print()
    print("### Order effect (tick mean residual against run order, per level)")
    for lvl in sorted({k[1] for k in by}):
        for arm in ("a", "c", "b"):
            runs = sorted(by.get((arm, lvl), []), key=lambda o: ts(o["started"]))
            if len(runs) < 3:
                continue
            ys_arm = [o["tick_mean_ms"] for o in runs]
            slope_arm = st.linear_regression(list(range(len(runs))), ys_arm).slope
            delta_arm = slope_arm * (len(runs) - 1)
            band = BANDS["tick_mean_ms"](st.median(ys_arm))
            print(f"- {arm.upper()}, {lvl} players: {len(runs)} chronological repeats, slope {slope_arm:+.5f} ms per repeat, "
                  f"session movement {delta_arm:+.4f} ms, band {band:.4f} ms: {'OUTSIDE' if abs(delta_arm) > band else 'within'}")
        pts = []
        for (arm, l), runs in by.items():
            if l != lvl or arm in ("b-nocap", "b-pair"):
                continue
            m = st.median(vals(runs, "tick_mean_ms") or [0])
            for o in runs:
                pts.append((ts(o["started"]), o["tick_mean_ms"] - m))
        pts.sort()
        if len(pts) < 4:
            continue
        xs = list(range(len(pts)))
        ys = [p[1] for p in pts]
        slope = st.linear_regression(xs, ys).slope
        total = slope * (len(pts) - 1)
        print(f"- {lvl} players: {len(pts)} runs, slope {slope:+.5f} ms per run position, over the block {total:+.4f} ms (mean band max(0.02 ms, 8%))")


def main():
    args = sys.argv[1:]
    if not args:
        print(__doc__)
        return 2
    root = Path(args[0])
    only = args[args.index("--run") + 1] if "--run" in args else None
    res = [load_run(root, only)] if only else load_all(root)
    if "--json" in args:
        Path(args[args.index("--json") + 1]).write_text(json.dumps(res, indent=1, default=str) + "\n", encoding="utf-8")
    print_runs(res)
    if only:
        return 0
    print_levels(res)
    print_ab(res)
    print_i1(res)
    print_attribution(res)
    print_headroom(res)
    print_controls(res)
    print_position(res)
    g = gate100(res)
    print()
    print(f"### Gate for the 100-player block: {'GO' if g['go'] else 'NO GO'} - {g['reason']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
