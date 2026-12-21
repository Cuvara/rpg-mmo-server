#!/usr/bin/env python3
"""Q2 co-host session 4: per-run validity, values and P/S rules (record 3.3-3.6, amendment A3).

Usage: analyze4.py <attempt dir>            print one JSON line per run found under <attempt dir>/server
       analyze4.py <attempt dir> --write    also write <attempt dir>/analysis.json

The controller imports `analyze_run` to decide INVALID repeats and stop rules before the next run
(record 3.7); the final numbers in the record come from a fresh run of this file over the pulled
evidence. It reports facts and rule outcomes per run; it states no verdict (A3.2).
File readers (vmstat, host series, tick histogram, docker stats) are reused from the density record's
analyze.py, unchanged.
"""
import importlib.util
import json
import re
import statistics as st
import sys
from datetime import timedelta
from pathlib import Path

HERE = Path(__file__).resolve().parent
_spec = importlib.util.spec_from_file_location("density_analyze", HERE.parent / "2026-12-17-tenant-density/analyze.py")
D = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(D)

GATE_P99_MS = 8.33
GATE_P99_FULL_MS = 16.67
GATE_KIB = 48.83           # 50 KB/s
GAP_MS = 250.0
OVERRUNS_MAX = 2
MEM_LIMIT_MIB = 256.0
HEADROOM_PCT = 10.0
DISK_MIN_MIB = 512.0
DB_LIMIT = 20
RATIO_MIN, RATIO_MAX = 0.95, 1.05
GEN_BUSY_MAX, STEAL_MAX, CLOCK_MAX = 70.0, 10.0, 0.2
MIN_TICK_SAMPLES, MIN_HOST_SAMPLES, MIN_DS_SAMPLES = 50, 50, 12
MAPS = {"m01": ("map01", "rpgt-q2co-gameserver"), "m02": ("map02", "rpgt-q2co-gameserver-map02")}
RUN_RE = re.compile(r"^q2co-20261221-s4-(?P<arm>c0|A|B|Ap|smoke)-(?P<k>r\d+|m01|m02)$")


def spec(run_id):
    m = RUN_RE.match(run_id)
    if not m:
        return None
    arm, k = m["arm"], m["k"]
    if arm == "smoke":
        return {"arm": "smoke", "players": 5, "seconds": 15, "loaded": [k]}
    loaded = {"c0": [], "A": ["m01"], "B": ["m01", "m02"], "Ap": ["m02"]}[arm]
    return {"arm": arm, "players": 25 if loaded else 0, "seconds": 70 if arm == "c0" else 60, "loaded": loaded}


def jload(path):
    try:
        return json.loads(Path(path).read_text(encoding="utf-8", errors="replace"))
    except (OSError, ValueError):
        return None


def stats_spacing(path):
    ts = []
    for line in D.read(path).splitlines():
        if line.startswith("# t="):
            try:
                ts.append(D.ts(line[4:].split()[0]))
            except ValueError:
                pass
    gaps = [(b - a).total_seconds() for a, b in zip(ts, ts[1:])]
    return st.median(gaps) if gaps else None


def pg_peaks(path, w0, w1):
    peaks, t = {}, None
    for line in D.read(path).splitlines():
        if line.startswith("# t="):
            try:
                t = D.ts(line[4:].split()[0])
            except ValueError:
                t = None
            continue
        parts = line.split()
        if t is None or len(parts) != 2 or not parts[1].isdigit():
            continue
        if w0 <= t <= w1:
            peaks[parts[0]] = max(peaks.get(parts[0], 0), int(parts[1]))
    return peaks


def cpustat(path):
    out, name = {}, None
    for line in D.read(path).splitlines():
        if line.startswith("## "):
            name = line.split()[1]
            out[name] = {}
        elif name and len(line.split()) == 2:
            k, v = line.split()
            out[name][k] = int(v)
    return out


def run_window(started, players, seconds, warmup=5.0, ramp=20.0):
    w0 = D.ts(started) + timedelta(seconds=players / ramp + warmup)
    return w0, w0 + timedelta(seconds=seconds)


def analyze_run(attempt, run_id, cd_active=None):
    sp = spec(run_id)
    srv, gen = Path(attempt) / "server" / run_id, Path(attempt) / "generator" / run_id
    out = {"run": run_id, "arm": sp["arm"], "invalid": [], "stops": [], "per_map": {}, "processes": {}}
    gstart = D.read(gen / "generator-start-utc.txt").strip()
    started = D.read(gen / "processes-started.txt").strip()
    out["processes_started"] = int(started) if started.isdigit() else None
    if out["processes_started"] != len(sp["loaded"]):
        out["invalid"].append(f"A3.1: {out['processes_started']} loadtest processes started, {len(sp['loaded'])} expected")
    windows = {}
    for label in sp["loaded"]:
        r = jload(gen / label / "result.json")
        c = (r or {}).get("client") or {}
        pr = {"result": r is not None}
        if r is None:
            out["invalid"].append(f"A3.1: {label}/result.json missing")
        else:
            windows[label] = run_window(r["started"], sp["players"], r["config"]["duration_sec"])
            iv = c.get("snapshot_interval") or {}
            pr.update(requested=c.get("players_requested"), joined=c.get("players_joined"), failed=c.get("players_failed"),
                      sealed=c.get("sealed_players"), verified=c.get("sealed_binding_verified"),
                      graceful_leaves=c.get("graceful_leaves"), snapshots=c.get("snapshots_total"),
                      kib_s=(c.get("rx_bytes_per_sec_per_player") or 0) / 1024,
                      interval_p99_ms=iv.get("p99_ms"), interval_max_ms=iv.get("max_ms"),
                      loadtest_verdict=r.get("verdict"), exit=D.read(gen / label / "loadtest-exit.txt").strip(),
                      window=[windows[label][0].isoformat(), windows[label][1].isoformat()])
            if pr["requested"] != sp["players"] or pr["joined"] != sp["players"]:
                out["invalid"].append(f"A3.1: {label} joined {pr['joined']} of requested {pr['requested']} (want {sp['players']})")
            if (pr["sealed"] or 0) < sp["players"] or (pr["verified"] or 0) < (pr["sealed"] or 0):
                out["invalid"].append(f"3.5 sealed: {label} sealed {pr['sealed']} verified {pr['verified']}")
        out["processes"][label] = pr
    if sp["loaded"] and windows:
        hw = (min(w[0] for w in windows.values()), max(w[1] for w in windows.values()))
    elif gstart:
        hw = (D.ts(gstart) + timedelta(seconds=5), D.ts(gstart) + timedelta(seconds=65))
    else:
        out["invalid"].append("no generator start time")
        return out
    out["window"] = [hw[0].isoformat(), hw[1].isoformat()]
    ds = D.docker_stats(srv / "docker-stats.log", *hw)
    out["docker_stats"] = ds
    out["tenant_mem_sum_mib"] = sum(v["mem_med_mib"] or 0 for k, v in ds.items() if k.startswith("rpgt-q2co-"))
    out["stats_spacing_s"] = stats_spacing(srv / "docker-stats.log")
    if out["stats_spacing_s"] is None or not 1.5 <= out["stats_spacing_s"] <= 8:
        out["invalid"].append(f"3.5 docker stats spacing {out['stats_spacing_s']}")
    host = D.host_series(srv / "host-1hz.ndjson", *hw)
    whole = [d for _, d in D.ndjson(srv / "host-1hz.ndjson") if d.get("mem")]
    out["host"] = host
    if whole:
        out["headroom_min_pct_run"] = min(d["mem"]["MemAvailable"] / d["mem"]["MemTotal"] * 100 for d in whole)
    out["oom_kill_delta_run"] = D.oom_since_start(srv / "host-1hz.ndjson")
    if not host or host["n"] < MIN_HOST_SAMPLES:
        out["invalid"].append(f"3.5 host samples {host and host['n']}")
    sv, gv = D.vmstat(srv / "server-vmstat.log", *hw), D.vmstat(gen / "loadgen-vmstat.log", *hw)
    out["server_vmstat"], out["generator_vmstat"] = sv, gv
    if not sv["n"] or not gv["n"]:
        out["invalid"].append("3.5 vmstat missing")
    else:
        if gv["busy_med"] > GEN_BUSY_MAX or gv["st_med"] > STEAL_MAX:
            out["invalid"].append(f"3.5 generator busy {gv['busy_med']} steal {gv['st_med']}")
        if sv["st_med"] > STEAL_MAX:
            out["invalid"].append(f"3.5 server steal {sv['st_med']}")
    ready = jload(srv / "ready.json") or {}
    out["clean_start"] = ready.get("clean_start")
    if not ready.get("clean_start"):
        out["invalid"].append("3.5 server not empty at start")
    before, after = D.container_rows(D.read(srv / "containers-before.txt")), D.container_rows(D.read(srv / "containers-after.txt"))
    if not before or not after:
        out["invalid"].append("3.5 container facts missing")
    outside_b = {n for n, r in before.items() if r.get("project") != "rpg-t-q2co"}
    outside_a = {n for n, r in after.items() if r.get("project") != "rpg-t-q2co"}
    if outside_b != outside_a:
        out["invalid"].append(f"3.5 container set outside rpg-t-q2co changed: {sorted(outside_b ^ outside_a)}")
    changed = [n for n, r in before.items() if (r.get("project") in ("rpg-t-q2co", "rpg-mmo-meta")) and
               (n not in after or any(after[n].get(k) != r.get(k) for k in ("started", "restarts", "status", "exit")))]
    if changed:
        out["stops"].append(f"S2 restart/state change: {changed}")
    oomk = [n for n, r in after.items() if r.get("project") == "rpg-t-q2co" and r.get("oomkilled") == "true"]
    if out["oom_kill_delta_run"] or oomk:
        out["stops"].append(f"S1 oom: delta {out['oom_kill_delta_run']} oomkilled {oomk}")
    if out.get("headroom_min_pct_run") is not None and out["headroom_min_pct_run"] < HEADROOM_PCT:
        out["stops"].append(f"S3 headroom {out['headroom_min_pct_run']:.1f}%")
    disk = D.disk_avail_mib(D.read(srv / "disk-after.txt"))
    out["disk_free_after_mib"] = disk
    if disk is not None and disk < DISK_MIN_MIB:
        out["stops"].append(f"S4 disk {disk} MiB")
    if cd_active:
        out["invalid"].append("3.5 cd.yml active")
    clocks = {}
    for host_name, d in (("server", srv), ("generator", gen)):
        for side in ("before", "after"):
            off, ok = D.chrony_offset(D.read(d / f"chrony-{side}.txt"))
            clocks[f"{host_name}-{side}"] = off
            if off is None or not ok or off > CLOCK_MAX:
                out["invalid"].append(f"3.5 clock {host_name} {side}: {off}")
    out["clock_offsets_s"] = clocks
    pg_w = (hw[0] - timedelta(seconds=10), hw[1] + timedelta(seconds=20))
    out["pg_peaks"] = pg_peaks(srv / "pg-connections.log", *pg_w)
    out["sqlstate_53300"] = D.read(srv / "sqlstate-53300.txt").strip()
    cs0, cs1 = cpustat(srv / "cpustat-before.txt"), cpustat(srv / "cpustat-after.txt")
    for label, (m, cname) in MAPS.items():
        rows = D.ndjson(srv / f"tenant-q2co-{m}-1hz.ndjson")
        w = windows.get(label, hw)
        h = D.window_hist(rows, *w)
        stat = [d["status"] for t, d in rows if w[0] <= t <= w[1] and d.get("status")]
        allstat = [d["status"] for _, d in rows if d.get("status")]
        sent = [d["hist"].get("snapshots_sent") for t, d in rows if w[0] <= t <= w[1] and d.get("hist")]
        dsc = ds.get(cname, {})
        pm = {"loaded": label in sp["loaded"], "tick": h,
              "hz_med": D.med([s.get("hz") for s in stat]), "players_peak": max((s.get("players") or 0 for s in allstat), default=None),
              "entities_med": D.med([s.get("entities") for s in stat]), "map_id": (stat or [{}])[0].get("map_id"),
              "sim_world_hz": (stat or [{}])[0].get("sim_world_hz"), "sim_critical_hz": (stat or [{}])[0].get("sim_critical_hz"),
              "sealed_required": (stat or [{}])[0].get("sealed_required"),
              "cpu_med": dsc.get("cpu_med"), "cpu_max": dsc.get("cpu_max"), "mem_max_mib": dsc.get("mem_max_mib"),
              "mem_med_mib": dsc.get("mem_med_mib"), "ds_samples": dsc.get("n", 0),
              "throttled_periods": (cs1.get(cname, {}).get("nr_throttled", 0) - cs0.get(cname, {}).get("nr_throttled", 0)) if cs0.get(cname) and cs1.get(cname) else None,
              "periods": (cs1.get(cname, {}).get("nr_periods", 0) - cs0.get(cname, {}).get("nr_periods", 0)) if cs0.get(cname) and cs1.get(cname) else None}
        sent = [x for x in sent if x is not None]
        pm["snapshots_sent_window"] = (sent[-1] - sent[0]) if len(sent) >= 2 else None
        if not h or h["samples"] < MIN_TICK_SAMPLES:
            out["invalid"].append(f"3.5 tick samples {m}: {h and h['samples']}")
        if pm["ds_samples"] < MIN_DS_SAMPLES:
            out["invalid"].append(f"3.5 docker stats samples {m}: {pm['ds_samples']}")
        want_players = sp["players"] if pm["loaded"] else 0
        if pm["players_peak"] != want_players:
            out["invalid"].append(f"3.5 wrong container: {m} players peak {pm['players_peak']}, want {want_players}")
        if pm["loaded"]:
            pr = out["processes"].get(label, {})
            if pr.get("snapshots") is not None and pm["snapshots_sent_window"]:
                pm["received_ratio"] = pr["snapshots"] / pm["snapshots_sent_window"]
            else:
                pm["received_ratio"] = None
            if pm["received_ratio"] is None or pm["received_ratio"] > RATIO_MAX:
                out["invalid"].append(f"3.5 received ratio {m}: {pm['received_ratio']}")
            b, a = before.get(cname, {}), after.get(cname, {})
            period = 2000.0 / pm["sim_world_hz"] if pm["sim_world_hz"] else None
            p99 = h["p99_ms"] if h else None
            pm["rules"] = {
                "P1": p99 is not None and p99 < GATE_P99_MS,
                "P2": h is not None and h["overruns_window"] <= OVERRUNS_MAX and (pm["hz_med"] or 0) > 59,
                "P3": pr.get("kib_s") is not None and pr["kib_s"] < GATE_KIB,
                "P4": (pm["mem_max_mib"] or 1e9) < MEM_LIMIT_MIB and a.get("oomkilled") == "false" and
                      a.get("restarts") == b.get("restarts") and a.get("started") == b.get("started"),
                "P5": pr.get("interval_max_ms") is not None and pr["interval_max_ms"] <= GAP_MS,
                "P6": period is not None and pr.get("interval_p99_ms") is not None and pr["interval_p99_ms"] <= period,
                "P7": pr.get("failed") == 0 and pr.get("joined") == sp["players"] and pr.get("sealed") == sp["players"]
                      and pr.get("verified") == sp["players"] and pr.get("graceful_leaves") == sp["players"],
                "P8": out.get("headroom_min_pct_run") is not None and out["headroom_min_pct_run"] >= HEADROOM_PCT,
                "P9": out["pg_peaks"].get("gamestate", 0) < DB_LIMIT
                      and out["sqlstate_53300"].count("sqlstate_53300_lines=0") == 2,
                "P10": pm["received_ratio"] is not None and pm["received_ratio"] >= RATIO_MIN,
            }
        out["per_map"][m] = pm
    out["valid"] = not out["invalid"]
    return out


def main(argv):
    attempt = Path(argv[0])
    cd = jload(attempt / "session/cd-by-run.json") or {}
    rows = [analyze_run(attempt, d.name, cd.get(d.name)) for d in sorted((attempt / "server").iterdir())
            if d.is_dir() and spec(d.name)]
    for r in rows:
        print(json.dumps({k: r[k] for k in ("run", "arm", "valid", "invalid", "stops")}))
    if "--write" in argv:
        (attempt / "analysis.json").write_text(json.dumps(rows, indent=1, default=str) + "\n")


if __name__ == "__main__":
    main(sys.argv[1:])
