#!/usr/bin/env python3
"""Load run I1: per-run and per-level summary from the raw evidence.

Usage: analyze.py <results dir>   (backend/loadtest/results/2026-12-10-develop-7f3ded9-load-i1)

Reads only committed raw files: generator/<run>/{result.json,loadtest-stdout.txt,
loadgen-vmstat.log,generator-start-utc.txt,generator-end-utc.txt} and
server/<run>/{status-1hz.ndjson,metrics-1hz.log,metrics-after.txt,cpu-stat.log,
docker-stats.log,server-vmstat.log,container-after.txt,ready.txt,cotenants-*.txt}.

The measured window is [start + ramp + 5 s warmup, +60 s] where start is result.json
"started" and ramp is the "ramp issued in" time from the loadtest stdout. For a control run
it is the generator's idle interval. Writes summary.json next to the results and prints
markdown tables.
"""
import json
import re
import statistics as st
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

WARMUP = 5.0
WINDOW = 60.0


def ts(s):
    s = s.strip().rstrip("Z")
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


def vmstat(path, w0, w1):
    rows, hdr = [], None
    for line in Path(path).read_text().splitlines():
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
    """[(t, {name+labels: value})] from metrics-1hz.log."""
    out, cur, t = [], None, None
    for line in Path(path).read_text().splitlines():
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
    cum = {e: bb[e] - ba.get(e, 0.0) for e in edges}
    total = cum[float("inf")]
    highest, prev = None, 0.0
    for e in edges:
        if cum[e] - prev > 0:
            highest = e
        prev = cum[e]
    def above(edge):
        return (total - cum[edge]) / total if total else None
    cnt = first_value(b[1], "gameserver_tick_duration_seconds_count") - first_value(a[1], "gameserver_tick_duration_seconds_count")
    sm = first_value(b[1], "gameserver_tick_duration_seconds_sum") - first_value(a[1], "gameserver_tick_duration_seconds_sum")
    ov = first_value(b[1], "gameserver_tick_overruns_total") - first_value(a[1], "gameserver_tick_overruns_total")
    return {"ticks": total, "highest_bucket_ms": None if highest is None else (highest * 1000 if highest != float("inf") else "+Inf"),
            "above_10ms": above(0.01), "above_25ms": above(0.025), "above_50ms": above(0.05),
            "mean_ms": sm / cnt * 1000 if cnt else None, "overruns_window": ov,
            "t_first": a[0].isoformat(), "t_last": b[0].isoformat(),
            "gc_pause_s": first_value(b[1], "gameserver_gc_pause_seconds_total") - first_value(a[1], "gameserver_gc_pause_seconds_total")}


def cpu(path, w0, w1):
    rows = []
    for line in Path(path).read_text().splitlines():
        parts = line.split()
        if len(parts) < 3:
            continue
        t = ts(parts[0])
        kv = dict(zip(parts[1::2], parts[2::2]))
        rows.append((t, int(kv["usage_usec"]), int(kv["nr_periods"]), int(kv["nr_throttled"]), int(kv["throttled_usec"])))
    inside = [r for r in rows if w0 <= r[0] <= w1]
    pct = []
    for a, b in zip(inside, inside[1:]):
        dt = (b[0] - a[0]).total_seconds()
        if dt > 0:
            pct.append((b[1] - a[1]) / (dt * 1e6) * 100)
    if len(inside) < 2:
        return None
    a, b = inside[0], inside[-1]
    per = b[2] - a[2]
    thr = b[3] - a[3]
    return {"cpu_med": med(pct), "cpu_max": max(pct) if pct else None, "periods": per, "throttled": thr,
            "throttled_share": thr / per if per else None, "throttled_ms": (b[4] - a[4]) / 1000}


def docker_stats(path, w0, w1):
    load1, mem = [], []
    t = None
    for line in Path(path).read_text().splitlines():
        if line.startswith("# t="):
            m = re.match(r"# t=(\S+) load (\S+)", line)
            t = ts(m.group(1))
            if w0 <= t <= w1:
                load1.append(float(m.group(2)))
            continue
        if t is None or not (w0 <= t <= w1):
            continue
        if line.startswith("rpg-gameserver "):
            mu = line.split()[2]
            m = re.match(r"([\d.]+)(MiB|GiB|KiB)", mu)
            if m:
                f = {"KiB": 1 / 1024, "MiB": 1, "GiB": 1024}[m.group(2)]
                mem.append(float(m.group(1)) * f)
    return {"load1_max": max(load1) if load1 else None, "load1_med": med(load1), "mem_max_mib": max(mem) if mem else None}


def status(path, w0, w1):
    rows = []
    for line in Path(path).read_text().splitlines():
        try:
            d = json.loads(line)
        except ValueError:
            continue
        if "tick" not in d:
            continue
        rows.append((ts(d["t"]), d))
    inside = [r for r in rows if w0 <= r[0] <= w1]
    if len(inside) < 2:
        return None
    a, b = inside[0][1], inside[-1][1]
    g = (b["gathered"] or 0) - (a["gathered"] or 0)
    s = (b["shed"] or 0) - (a["shed"] or 0)
    return {"hz_med": med([r[1]["hz"] for r in inside]), "hz_min": min(r[1]["hz"] for r in inside),
            "shed_pct": s / g * 100 if g else None, "max_gather": max(r[1]["max_gather"] or 0 for r in inside),
            "players_med": med([r[1]["players"] for r in inside]), "entities_med": med([r[1]["entities"] for r in inside]),
            "max_gap_ms": max(r[1]["max_gap_ms"] or 0 for r in inside)}


def run(root, rid):
    g, s = root / "generator" / rid, root / "server" / rid
    out = {"run": rid}
    res = g / "result.json"
    if res.exists():
        r = json.loads(res.read_text())
        started = ts(r["started"])
        m = re.search(r"ramp issued in ([\d.]+)s", (g / "loadtest-stdout.txt").read_text())
        ramp = float(m.group(1)) if m else 0.0
        w0 = started + timedelta(seconds=ramp + WARMUP)
        w1 = w0 + timedelta(seconds=WINDOW)
        c, sv, v = r["client"], r["server"], r["verdict"]
        out.update({
            "players": r["config"]["players"], "joined": c["players_joined"], "failed": c["players_failed"],
            "sealed": c["sealed_players"], "binding": c["sealed_binding_verified"],
            "tick_p50_ms": sv["tick_p50_sec"] * 1000, "tick_p95_ms": sv["tick_p95_sec"] * 1000,
            "tick_p99_ms": sv["tick_p99_sec"] * 1000, "tick_mean_ms": sv["tick_mean_sec"] * 1000,
            "over10_ratio": sv["tick_over_budget_ratio"], "ticks_per_sec": sv["ticks_per_sec"],
            "rx_kib": c["rx_bytes_per_sec_per_player"] / 1024, "rx_kb": c["rx_bytes_per_sec_per_player"] / 1000,
            "tx_b": c["tx_bytes_per_sec_per_player"],
            "snap_p50_ms": c["snapshot_interval"]["p50_ms"], "snap_p99_ms": c["snapshot_interval"]["p99_ms"],
            "ack_p99_ms": c["ack_latency"]["p99_ms"], "recv_ratio": c["snapshots_received_ratio"],
            "retx_ratio": c["kcp"]["retrans_ratio"], "ws_mib": sv["working_set_bytes"] / 2**20,
            "alloc_mb_s": sv["alloc_bytes_per_sec"] / 1e6, "gc_pause_ratio": sv["gc_pause_ratio"],
            "server_cpu_cores_lt": sv["cpu_cores"], "verdict": "INVALID" if v["invalid"] else ("DEGRADED" if v["degraded"] else "ok"),
            "verdict_reason": v.get("reason", ""), "ramp_s": ramp,
        })
    else:
        w0 = ts((g / "generator-start-utc.txt").read_text())
        w1 = ts((g / "generator-end-utc.txt").read_text())
        out["players"] = 0
    out["window"] = [w0.isoformat(), w1.isoformat()]
    out["hist"] = window_hist(metric_samples(s / "metrics-1hz.log"), w0, w1)
    after = (s / "metrics-after.txt").read_text()
    m = re.search(r"^gameserver_tick_overruns_total\S* (\S+)$", after, re.M)
    out["overruns_since_restart"] = float(m.group(1)) if m else 0.0
    out["overrun_series_present"] = bool(m)
    out["container_cpu"] = cpu(s / "cpu-stat.log", w0, w1)
    out["server_host"] = vmstat(s / "server-vmstat.log", w0, w1)
    out["server_host"].update(docker_stats(s / "docker-stats.log", w0, w1))
    out["gen_host"] = vmstat(g / "loadgen-vmstat.log", w0, w1)
    out["status"] = status(s / "status-1hz.ndjson", w0, w1)
    ca = (s / "container-after.txt").read_text()
    out["oomkilled"] = "oomkilled=true" in ca
    out["restarts"] = int(re.search(r"restarts=(\d+)", ca).group(1))
    out["ready"] = (s / "ready.txt").read_text().strip()
    out["cotenants_unchanged"] = (s / "cotenants-before.txt").read_text() == (s / "cotenants-after.txt").read_text()
    # validity, record 3.5
    why = []
    if out["players"]:
        if out["joined"] < out["players"] or out["failed"] > 0:
            why.append("join/drop")
        if out["recv_ratio"] > 1.05:
            why.append("recv ratio > 1.05")
    if out["oomkilled"] or out["restarts"]:
        why.append("server restart/OOM")
    if not out["ready"].startswith("ready players_online=0 connections=0"):
        why.append("not clean at start")
    gh = out["gen_host"]
    if gh["busy_med"] is not None and (gh["busy_med"] > 70 or gh["st_med"] > 10):
        why.append("generator CPU/steal")
    sh = out["server_host"]
    if (sh["load1_max"] or 0) > 3 or (sh["st_med"] or 0) > 10:
        why.append("server host load/steal")
    if not out["cotenants_unchanged"]:
        why.append("co-tenant changed")
    out["invalid_reasons"] = why
    out["valid"] = not why
    return out


def main():
    root = Path(sys.argv[1])
    runs = sorted(p.name for p in (root / "server").iterdir() if p.is_dir() and p.name.startswith("i1-"))
    res = [run(root, r) for r in runs]
    (root / "summary.json").write_text(json.dumps(res, indent=1, default=str) + "\n")
    print("| run | valid | verdict | p50 | p99 | mean | top bucket | >10ms | overruns win/total | Hz | ctr CPU med/max | thr share | srv busy med/max | st max | load1 max | gen busy med/max | KiB/s | snap p99 | shed % | recv | retx | WS MiB |")
    print("|" + "---|" * 22)
    for o in res:
        h, c, sh, gh, ss = o["hist"] or {}, o["container_cpu"] or {}, o["server_host"], o["gen_host"], o["status"] or {}
        f = lambda x, n=2: "-" if x is None else (f"{x:.{n}f}" if isinstance(x, float) else str(x))
        print(f"| {o['run']} | {'valid' if o['valid'] else 'INVALID: ' + ', '.join(o['invalid_reasons'])} | {o.get('verdict', '-')} | "
              f"{f(o.get('tick_p50_ms'))} | {f(o.get('tick_p99_ms'))} | {f(o.get('tick_mean_ms') or h.get('mean_ms'), 3)} | {h.get('highest_bucket_ms')} | "
              f"{f(h.get('above_10ms') and h['above_10ms'] * 100, 2)}% | {f(h.get('overruns_window'), 0)}/{f(o['overruns_since_restart'], 0)} | {f(ss.get('hz_med'), 2)} | "
              f"{f(c.get('cpu_med'), 1)}/{f(c.get('cpu_max'), 1)} | {f(c.get('throttled_share') and c['throttled_share'] * 100, 1)}% ({c.get('throttled')}/{c.get('periods')}) | "
              f"{f(sh['busy_med'], 1)}/{sh['busy_max']} | {sh['st_max']} | {sh['load1_max']} | {f(gh['busy_med'], 1)}/{gh['busy_max']} | "
              f"{f(o.get('rx_kib'), 1)} | {f(o.get('snap_p99_ms'), 1)} | {f(ss.get('shed_pct'), 2)} | {f(o.get('recv_ratio'), 4)} | {f(o.get('retx_ratio'), 4)} | {f(o.get('ws_mib'), 0)} |")
    levels(res)


def levels(res):
    """Per level: median of the valid runs, then min..max."""
    getters = [
        ("base-tick p50 (ms)", lambda o: o["tick_p50_ms"], 2),
        ("base-tick p99 (ms)", lambda o: o["tick_p99_ms"], 2),
        ("base-tick mean (ms)", lambda o: o["tick_mean_ms"], 2),
        ("highest non-empty bucket, upper edge (ms)", lambda o: o["hist"]["highest_bucket_ms"], 0),
        ("ticks above 10 ms (%)", lambda o: o["hist"]["above_10ms"] * 100, 2),
        ("ticks above 25 ms (%)", lambda o: o["hist"]["above_25ms"] * 100, 2),
        ("ticks above 50 ms (%)", lambda o: o["hist"]["above_50ms"] * 100, 3),
        ("overruns in the window", lambda o: o["hist"]["overruns_window"], 0),
        ("overruns since restart", lambda o: o["overruns_since_restart"], 0),
        ("achieved tick, /status median (Hz)", lambda o: o["status"]["hz_med"], 2),
        ("container CPU median (% of quota)", lambda o: o["container_cpu"]["cpu_med"], 1),
        ("container CPU max (% of quota)", lambda o: o["container_cpu"]["cpu_max"], 1),
        ("CFS throttled share of periods (%)", lambda o: o["container_cpu"]["throttled_share"] * 100, 1),
        ("CFS throttled time in window (s)", lambda o: o["container_cpu"]["throttled_ms"] / 1000, 2),
        ("server host busy us+sy median (%)", lambda o: o["server_host"]["busy_med"], 1),
        ("server host busy us+sy max (%)", lambda o: o["server_host"]["busy_max"], 0),
        ("server host steal max (%)", lambda o: o["server_host"]["st_max"], 0),
        ("server host load1 max", lambda o: o["server_host"]["load1_max"], 2),
        ("generator busy median (%)", lambda o: o["gen_host"]["busy_med"], 1),
        ("generator busy max (%)", lambda o: o["gen_host"]["busy_max"], 0),
        ("generator steal max (%)", lambda o: o["gen_host"]["st_max"], 0),
        ("downstream per client (KiB/s)", lambda o: o["rx_kib"], 1),
        ("downstream per client (KB/s)", lambda o: o["rx_kb"], 1),
        ("upstream per client (B/s)", lambda o: o["tx_b"], 0),
        ("snapshot interval p99 (ms)", lambda o: o["snap_p99_ms"], 1),
        ("input->ack p99 (ms)", lambda o: o["ack_p99_ms"], 1),
        ("shed / gathered (%)", lambda o: o["status"]["shed_pct"], 2),
        ("max single-viewer gather", lambda o: o["status"]["max_gather"], 0),
        ("snapshots received ratio", lambda o: o["recv_ratio"], 4),
        ("KCP retransmit ratio (%)", lambda o: o["retx_ratio"] * 100, 3),
        ("working set, loadtest scrape (MiB)", lambda o: o["ws_mib"], 0),
        ("docker stats memory max (MiB)", lambda o: o["server_host"]["mem_max_mib"], 0),
        ("allocation rate (MB/s)", lambda o: o["alloc_mb_s"], 1),
        ("GC pause share of wall time (%)", lambda o: o["gc_pause_ratio"] * 100, 2),
    ]
    by = {}
    for o in res:
        if o["players"] and o["valid"]:
            by.setdefault(o["players"], []).append(o)
    lv = sorted(by)
    print()
    print("| quantity | " + " | ".join(str(n) for n in lv) + " |")
    print("|---|" + "---|" * len(lv))
    print("| valid runs | " + " | ".join(str(len(by[n])) for n in lv) + " |")
    for name, g, nd in getters:
        cells = []
        for n in lv:
            xs = []
            for o in by[n]:
                try:
                    x = g(o)
                except (TypeError, KeyError):
                    x = None
                if x == "+Inf":
                    x = float("inf")
                if x is not None:
                    xs.append(float(x))
            if not xs:
                cells.append("-")
                continue
            m, lo, hi = st.median(xs), min(xs), max(xs)
            cells.append(f"{m:.{nd}f} ({lo:.{nd}f}-{hi:.{nd}f})")
        print(f"| {name} | " + " | ".join(cells) + " |")


if __name__ == "__main__":
    main()
