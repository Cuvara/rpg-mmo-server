#!/usr/bin/env python3
"""Q2 co-host session 5 analysis with cgroup-v2 samples and procfs DB sockets.

Usage: analyze5.py <attempt dir>            print one JSON line per run found under <attempt dir>/server
       analyze5.py <attempt dir> --write    also write <attempt dir>/analysis.json

The controller imports `analyze_run` to decide INVALID repeats and stop rules before the next run
(record 3.7); the final numbers in the record come from a fresh run of this file over the pulled
evidence. It reports facts and rule outcomes per run; it states no verdict (A3.2).
The vmstat, host and histogram readers are reused from the density record.
"""
import importlib.util
import json
import re
import statistics as st
import sys
sys.dont_write_bytecode = True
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
RUN_RE = re.compile(r"^q2co-20261222-s5-(?P<arm>ns|c0|A|B|Ap|smoke)-(?P<k>r\d+|m01|m02)$")
MIN_CGROUP_SAMPLES = 25


def spec(run_id):
    m = RUN_RE.match(run_id)
    if not m:
        return None
    arm, k = m["arm"], m["k"]
    if arm == "smoke":
        return {"arm": "smoke", "players": 5, "seconds": 15, "loaded": [k]}
    loaded = {"ns": [], "c0": [], "A": ["m01"], "B": ["m01", "m02"], "Ap": ["m02"]}[arm]
    return {"arm": arm, "players": 25 if loaded else 0, "seconds": 70 if arm in ("c0", "ns") else 60, "loaded": loaded}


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


def cgroup_rows(path, w0=None, w1=None):
    rows = []
    for stamp, data in D.ndjson(path):
        if w0 is not None and not (w0 <= stamp <= w1):
            continue
        cgroup = data.get("cgroup")
        if isinstance(cgroup, dict) and cgroup and not any(isinstance(v, dict) and v.get("error") for v in cgroup.values()):
            cgroup = dict(cgroup)
            cgroup["__sample_monotonic_s"] = data.get("monotonic_s", stamp.timestamp())
            rows.append((stamp, cgroup))
    return rows


def cgroup_spacing(rows):
    gaps = [b[1]["__sample_monotonic_s"] - a[1]["__sample_monotonic_s"] for a, b in zip(rows, rows[1:])]
    return st.median(gaps) if gaps else None


def cgroup_metric(rows, key, name):
    return [(t, float(value[name][key])) for t, value in rows
            if isinstance(value.get(name), dict) and value[name].get(key) is not None]


def cgroup_cpu(rows, name):
    samples = [(data["__sample_monotonic_s"], data[name]["usage_usec"]) for _, data in rows
               if isinstance(data.get(name), dict) and data[name].get("usage_usec") is not None]
    values = []
    for (ta, va), (tb, vb) in zip(samples, samples[1:]):
        dt_s = tb - ta
        if dt_s > 0 and vb >= va:
            values.append((vb - va) / 1_000_000 / dt_s * 100)
    return values


def sampler_cpu(path):
    rows = {}
    for line in D.read(path).splitlines():
        fields = dict(item.split("=", 1) for item in line.split()[1:] if "=" in item)
        name = line.split()[0] if line.split() else ""
        if name and fields.get("cpu_seconds") is not None:
            try:
                rows[name] = {"cpu_seconds": float(fields["cpu_seconds"]),
                              "percent_of_2vCPU": float(fields.get("percent_of_2vCPU", "nan")),
                              "wall_seconds": float(fields.get("wall_seconds", "nan"))}
            except ValueError:
                pass
    return rows


def vmstat_points(path, w0, w1):
    rows, header = [], None
    for line in D.read(path).splitlines():
        fields = line.split()
        if fields and fields[0] == "r":
            header = fields
            continue
        if not header or not fields or not fields[0].isdigit():
            continue
        try:
            stamp = D.ts(fields[-2] + "T" + fields[-1])
            if w0 <= stamp <= w1:
                row = dict(zip(header, fields))
                rows.append({"t": stamp, "run_queue": int(row.get("r", 0)),
                             "steal": int(row.get("st", 0)), "busy": int(row.get("us", 0)) + int(row.get("sy", 0))})
        except (ValueError, KeyError):
            continue
    return rows


def overrun_alignment(rows, w0, w1, vm_rows, cgroup_calls):
    points = []
    previous = None
    for stamp, data in rows:
        hist = data.get("hist") or {}
        count = hist.get("overruns")
        if count is None:
            continue
        count = float(count)
        if previous is None:
            previous = (stamp, count, hist)
            continue
        prior_time, prior_count, prior_hist = previous
        if w0 <= stamp <= w1 and count > prior_count:
            near = min(vm_rows, key=lambda item: abs((item["t"] - stamp).total_seconds()), default={})
            if near and abs((near["t"] - stamp).total_seconds()) > 1.25:
                near = {}
            calls = [call for t, sample in rows if prior_time <= t <= stamp
                     for call in sample.get("calls", [])]
            cg = [{"start": t.isoformat(), "end": sample.get("end_utc"), "cgroup": sample.get("cgroup")}
                  for t, sample in cgroup_calls if prior_time - timedelta(seconds=2) <= t <= stamp]
            points.append({"scrape_second": stamp.replace(microsecond=0).isoformat(),
                           "interval_start_exclusive": prior_time.isoformat(), "interval_end_inclusive": stamp.isoformat(),
                           "increments": count - prior_count, "sampler_calls": calls,
                           "cgroup_calls_nearby": cg, "run_queue": near.get("run_queue"),
                           "steal": near.get("steal"), "busy": near.get("busy"),
                           "gc_phase_before": prior_hist.get("attribution_metrics", []),
                           "gc_phase_after": hist.get("attribution_metrics", []),
                           "limit": "counter localizes events to a scrape interval; it gives no exact event time or causal proof"})
        previous = (stamp, count, hist)
    return points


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


def pg_peaks5(path, w0, w1):
    peaks = {}
    for stamp, row in D.ndjson(path):
        if w0 <= stamp <= w1:
            value = row.get("gamestate_socket_established")
            if isinstance(value, (int, float)):
                peaks["gamestate_socket_established"] = max(peaks.get("gamestate_socket_established", 0), int(value))
    # Keep the old key so the table and P9 rule remain mechanically comparable;
    # this value is an upper bound because procfs has no PostgreSQL role label.
    if "gamestate_socket_established" in peaks:
        peaks["gamestate"] = peaks["gamestate_socket_established"]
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


def window_overruns(rows, w0, w1):
    """Use bracketing scrapes; reject an increment that straddles an edge."""
    counters = [(t, data["hist"].get("overruns")) for t, data in rows if data.get("hist")]
    before = [(t, n) for t, n in counters if t <= w0 and n is not None]
    after = [(t, n) for t, n in counters if t >= w1 and n is not None]
    if not before or not after:
        return None, "missing bracketing overrun scrapes"
    start, end = before[-1], after[0]
    if (w0-start[0]).total_seconds() > 1.5 or (end[0]-w1).total_seconds() > 1.5:
        return None, "overrun scrape edge more than 1.5 s from window"
    previous = None
    for stamp, count in counters:
        if count is None:
            continue
        if previous is not None:
            if count < previous[1]:
                return None, "overrun counter reset"
            if count > previous[1] and any(previous[0] < edge < stamp for edge in (w0, w1)):
                return None, "overrun increment straddles a window edge"
        previous = stamp, count
    return end[1] - start[1], None


def analyze_run(attempt, run_id, cd_active=None):
    sp = spec(run_id)
    srv, gen = Path(attempt) / "server" / run_id, Path(attempt) / "generator" / run_id
    out = {"run": run_id, "arm": sp["arm"], "valid": False, "invalid": [], "stops": [], "per_map": {}, "processes": {},
           "window": [], "server_vmstat": {}, "generator_vmstat": {}, "pg_peaks": {}, "sqlstate_53300": ""}
    exits = jload(srv / "helper-exits.json")
    if not exits or any(exits.get(key) != 0 for key in ("start", "generator", "stop")):
        out["invalid"].append("3.5 missing or nonzero helper exit ledger")
    gstart = D.read(gen / "generator-start-utc.txt").strip()
    started = D.read(gen / "processes-started.txt").strip()
    out["processes_started"] = int(started) if started.isdigit() else None
    if out["processes_started"] != len(sp["loaded"]):
        out["invalid"].append(f"A3.1: {out['processes_started']} loadtest processes started, {len(sp['loaded'])} expected")
    if sp["loaded"] and D.read(gen / "processes-alive-3s.txt").strip() != str(len(sp["loaded"])):
        out["invalid"].append("A3.1 process liveness guard failed")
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
    # Session 5 has no docker-stats loop.  The two all-container snapshots are
    # context only; per-map CPU, memory and throttling come from cgroup-v2 files.
    ds = {}
    out["docker_stats"] = ds
    out["tenant_mem_sum_mib"] = None
    window_cpu = jload(srv / "window-cpu.json") or {}
    generator_cpu = jload(gen / "window-cpu.json") or {}
    host = D.host_series(srv / "host-1hz.ndjson", *hw)
    if sp["arm"] == "ns" and window_cpu.get("start", {}).get("mem") and window_cpu.get("end", {}).get("mem"):
        mem = [window_cpu[edge]["mem"] for edge in ("start", "end")]
        host = {"n": 2, "avail_min_mib": min(value["MemAvailable"] for value in mem) / 1024,
                "avail_med_mib": st.median(value["MemAvailable"] for value in mem) / 1024,
                "headroom_min_pct": min(value["MemAvailable"] / value["MemTotal"] * 100 for value in mem)}
    whole = [d for _, d in D.ndjson(srv / "host-1hz.ndjson") if d.get("mem")]
    out["host"] = host
    if whole:
        out["headroom_min_pct_run"] = min(d["mem"]["MemAvailable"] / d["mem"]["MemTotal"] * 100 for d in whole)
    out["oom_kill_delta_run"] = D.oom_since_start(srv / "host-1hz.ndjson")
    if host and sp["arm"] == "ns":
        out["headroom_min_pct_run"] = host["headroom_min_pct"]
        out["oom_kill_delta_run"] = window_cpu.get("end", {}).get("vm", {}).get("oom_kill", 0) - window_cpu.get("start", {}).get("vm", {}).get("oom_kill", 0)
    min_host = 2 if sp["arm"] == "ns" else (10 if sp["arm"] == "smoke" else MIN_HOST_SAMPLES)
    if not host or host["n"] < min_host:
        out["invalid"].append(f"3.5 host samples {host and host['n']}")
    sv, gv = D.vmstat(srv / "server-vmstat.log", *hw), D.vmstat(gen / "loadgen-vmstat.log", *hw)
    out["server_vmstat"], out["generator_vmstat"] = sv, gv
    vm_points = vmstat_points(srv / "server-vmstat.log", *hw)
    out["overrun_alignment"] = {}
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
    if disk is None:
        out["invalid"].append("3.5 root disk evidence missing")
    if cd_active is None:
        out["invalid"].append("3.5 cd.yml activity ledger missing")
    elif cd_active:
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
    out["pg_peaks"] = pg_peaks5(srv / "pg-connections.ndjson", *pg_w)
    if sp["arm"] != "ns" and not out["pg_peaks"]:
        out["invalid"].append("3.5 PostgreSQL socket series missing")
    out["sqlstate_53300"] = D.read(srv / "sqlstate-53300.txt").strip()
    cgroup = cgroup_rows(srv / "cgroup-2s.ndjson", *hw)
    cgroup_calls = D.ndjson(srv / "cgroup-2s.ndjson")
    out["cgroup_samples"] = len(cgroup)
    out["cgroup_spacing_s"] = cgroup_spacing(cgroup)
    min_cgroup = 5 if sp["arm"] == "smoke" else MIN_CGROUP_SAMPLES
    if sp["arm"] != "ns" and (len(cgroup) < min_cgroup or out["cgroup_spacing_s"] is None or
                                not 1.5 <= out["cgroup_spacing_s"] <= 3.5):
        out["invalid"].append(f"3.5 cgroup sample spacing/count {out['cgroup_spacing_s']}/{len(cgroup)}")
    out["sampler_cpu"] = window_cpu.get("processes", {})
    out["generator_sampler_cpu"] = generator_cpu.get("processes", {})
    out["window_cpu"] = window_cpu
    out["host_busy_procstat_pct"] = window_cpu.get("host_busy_percent_of_2vCPU")
    for host_label, evidence, names in (("server", window_cpu, ("vmstat", "window-observer") if sp["arm"] == "ns" else
                                         ("host-sampler", "vmstat", "window-observer")),
                                        ("generator", generator_cpu, ("vmstat", "window-observer"))):
        if not evidence:
            out["invalid"].append(f"3.5 {host_label} /proc/stat window observer missing")
            continue
        for name in names:
            process = evidence.get("processes", {}).get(name, {})
            if process.get("cpu_seconds") is None or process.get("error"):
                out["invalid"].append(f"3.5 {host_label} sampler CPU missing: {name}")
        try:
            if abs((D.ts(evidence["start"]["t"]) - hw[0]).total_seconds()) > 1 or abs((D.ts(evidence["end"]["t"]) - hw[1]).total_seconds()) > 1:
                out["invalid"].append(f"3.5 {host_label} sampler CPU edges more than 1 s from window")
        except (KeyError, ValueError, TypeError):
            out["invalid"].append(f"3.5 {host_label} sampler CPU window invalid")
    layout = jload(srv / "cgroup-layout.json") or {}
    if sp["arm"] != "ns" and (layout.get("verified") is not True or len(layout.get("layout", {})) != 7):
        out["invalid"].append("3.5 verified seven-container cgroup layout missing")
    out["container_footprint"] = {}
    for name in layout.get("layout", {}):
        values = cgroup_metric(cgroup, "memory_working_set_bytes", name)
        cpu = cgroup_cpu(cgroup, name)
        out["container_footprint"][name] = {"samples": len(values), "cpu_med_pct_one_core": D.med(cpu),
            "cpu_max_pct_one_core": max(cpu) if cpu else None,
            "memory_med_mib": D.med([v / 1024**2 for _, v in values]),
            "memory_max_mib": max((v / 1024**2 for _, v in values), default=None)}
        if sp["arm"] != "ns" and len(values) < min_cgroup:
            out["invalid"].append("3.5 missing per-container cgroup samples: " + name)
    if out["container_footprint"]:
        out["tenant_mem_sum_mib"] = sum(value.get("memory_med_mib") or 0 for value in out["container_footprint"].values())
    cs0, cs1 = cpustat(srv / "cpustat-before.txt"), cpustat(srv / "cpustat-after.txt")
    if sp["arm"] == "ns":
        out["per_map"] = {
            "map01": {"loaded": False, "tick": None, "rules": {}},
            "map02": {"loaded": False, "tick": None, "rules": {}},
        }
        out["valid"] = not out["invalid"]
        return out
    for label, (m, cname) in MAPS.items():
        rows = D.ndjson(srv / f"tenant-q2co-{m}-1hz.ndjson")
        w = windows.get(label, hw)
        h = D.window_hist(rows, *w)
        overrun_count, overrun_error = window_overruns(rows, *w)
        if overrun_error:
            out["invalid"].append("3.5 " + m + ": " + overrun_error)
        if h is not None:
            h["overruns_window"] = overrun_count
        stat = [d["status"] for t, d in rows if w[0] <= t <= w[1] and d.get("status")]
        allstat = [d["status"] for _, d in rows if d.get("status")]
        sent = [d["hist"].get("snapshots_sent") for t, d in rows if w[0] <= t <= w[1] and d.get("hist")]
        cg_name = "rpgt-q2co-gameserver" if label == "m01" else "rpgt-q2co-gameserver-map02"
        cpu_values = cgroup_cpu(cgroup, cg_name)
        if not cpu_values:
            out["invalid"].append("3.5 cgroup CPU deltas missing: " + m)
        cg_values = [float(v[cg_name]["memory_working_set_bytes"]) / 1024 / 1024 for _, v in cgroup
                     if isinstance(v.get(cg_name), dict) and v[cg_name].get("memory_working_set_bytes") is not None]
        cg_first = next((v[cg_name] for _, v in cgroup if isinstance(v.get(cg_name), dict)), {})
        cg_last = next((v[cg_name] for _, v in reversed(cgroup) if isinstance(v.get(cg_name), dict)), {})
        pm = {"loaded": label in sp["loaded"], "tick": h,
              "hz_med": D.med([s.get("hz") for s in stat]), "players_peak": max((s.get("players") or 0 for s in allstat), default=None),
              "entities_med": D.med([s.get("entities") for s in stat]), "map_id": (stat or [{}])[0].get("map_id"),
              "sim_world_hz": (stat or [{}])[0].get("sim_world_hz"), "sim_critical_hz": (stat or [{}])[0].get("sim_critical_hz"),
              "sealed_required": (stat or [{}])[0].get("sealed_required"),
              "cpu_med": st.median(cpu_values) if cpu_values else None,
              "cpu_max": max(cpu_values) if cpu_values else None,
              "mem_max_mib": max(cg_values) if cg_values else None,
              "mem_med_mib": st.median(cg_values) if cg_values else None,
              "ds_samples": len(cgroup),
              "cgroup_samples": len(cgroup),
              "throttled_periods": (cg_last.get("nr_throttled", 0) - cg_first.get("nr_throttled", 0)) if cg_first and cg_last else None,
              "periods": (cg_last.get("nr_periods", 0) - cg_first.get("nr_periods", 0)) if cg_first and cg_last else None,
              "throttled_usec": (cg_last.get("throttled_usec", 0) - cg_first.get("throttled_usec", 0)) if cg_first and cg_last else None}
        out["overrun_alignment"][m] = overrun_alignment(rows, w[0], w[1], vm_points, cgroup_calls)
        if any(data.get("hist") and data["hist"].get("overruns") is None for t, data in rows if w[0] <= t <= w[1]):
            out["invalid"].append(f"3.5 overrun counter missing {m}")
        sent = [x for x in sent if x is not None]
        pm["snapshots_sent_window"] = (sent[-1] - sent[0]) if len(sent) >= 2 else None
        if not h or h["samples"] < (10 if sp["arm"] == "smoke" else MIN_TICK_SAMPLES):
            out["invalid"].append(f"3.5 tick samples {m}: {h and h['samples']}")
        if sp["arm"] != "ns" and pm["cgroup_samples"] < min_cgroup:
            out["invalid"].append(f"3.5 cgroup samples {m}: {pm['cgroup_samples']}")
        if sp["arm"] != "ns" and not cg_values:
            out["invalid"].append(f"3.5 cgroup values missing {m}")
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
                "P2": h is not None and h.get("overruns_window") is not None and h["overruns_window"] <= OVERRUNS_MAX and (pm["hz_med"] or 0) > 59,
                "P3": pr.get("kib_s") is not None and pr["kib_s"] < GATE_KIB,
                "P4": (pm["mem_max_mib"] or 1e9) < MEM_LIMIT_MIB and a.get("oomkilled") == "false" and
                      a.get("restarts") == b.get("restarts") and a.get("started") == b.get("started"),
                "P5": pr.get("interval_max_ms") is not None and pr["interval_max_ms"] <= GAP_MS,
                "P6": period is not None and pr.get("interval_p99_ms") is not None and pr["interval_p99_ms"] <= period,
                "P7": pr.get("failed") == 0 and pr.get("joined") == sp["players"] and pr.get("sealed") == sp["players"]
                      and pr.get("verified") == sp["players"] and pr.get("graceful_leaves") == sp["players"],
                "P8": out.get("headroom_min_pct_run") is not None and out["headroom_min_pct_run"] >= HEADROOM_PCT,
                "P9": out["pg_peaks"].get("gamestate") is not None and out["pg_peaks"]["gamestate"] < DB_LIMIT
                      and out["sqlstate_53300"].count("sqlstate_53300_lines=0") == 2,
                "P10": pm["received_ratio"] is not None and pm["received_ratio"] >= RATIO_MIN,
            }
        out["per_map"][m] = pm
    out["valid"] = not out["invalid"]
    return out


def main(argv):
    if argv == ["--selftest"]:
        return fixture_selftest()
    attempt = Path(argv[0])
    cd = jload(attempt / "session/cd-by-run.json") or {}
    rows = [analyze_run(attempt, d.name, cd.get(d.name)) for d in sorted((attempt / "server").iterdir())
            if d.is_dir() and spec(d.name)]
    for r in rows:
        print(json.dumps({k: r[k] for k in ("run", "arm", "valid", "invalid", "stops")}))
    if "--write" in argv:
        with (attempt / "analysis5.json").open("x", encoding="utf-8") as output:
            output.write(json.dumps(rows, indent=1, default=str) + "\n")


def fixture_selftest():
    """Build synthetic evidence offline, including a nonzero P2 positive control."""
    import tempfile
    from datetime import datetime, timezone
    with tempfile.TemporaryDirectory(prefix="q2co-s5-analysis-") as temporary:
        root = Path(temporary)
        rid = "q2co-20261222-s5-B-r1"
        srv, gen = root / "server" / rid, root / "generator" / rid
        srv.mkdir(parents=True); gen.mkdir(parents=True)
        base = datetime(2026, 12, 22, tzinfo=timezone.utc)
        stamp = lambda seconds: (base + timedelta(seconds=seconds)).isoformat()
        def write(path, value):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(value if isinstance(value, str) else json.dumps(value), encoding="utf-8")
        mem = {"MemTotal": 8 * 1024**2, "MemAvailable": 6 * 1024**2, "SwapTotal": 0, "SwapFree": 0}
        names = ["rpgt-q2co-" + service for service in
                 ("gameserver", "gameserver-map02", "gateway", "nakama", "postgres", "postgres-game", "redis")]
        write(srv / "helper-exits.json", {"start": 0, "generator": 0, "stop": 0})
        write(srv / "ready.json", {"clean_start": True})
        write(gen / "generator-start-utc.txt", stamp(0))
        write(gen / "processes-started.txt", "2")
        write(gen / "processes-alive-3s.txt", "2")
        facts = "\n".join("name=%s project=rpg-t-q2co status=running restarts=0 oomkilled=false started=same exit=0" % n for n in names)
        for side in ("before", "after"):
            write(srv / ("containers-" + side + ".txt"), facts)
            for host in (srv, gen):
                write(host / ("chrony-" + side + ".txt"), "System time : 0.000001 seconds fast\nLeap status : Normal\n")
        write(srv / "disk-after.txt", "Filesystem blocks Used Available Use% Mounted\nroot 30000 10000 20000 33% /\n")
        write(srv / "sqlstate-53300.txt", "\n".join(n + " sqlstate_53300_lines=0" for n in names[:2]))
        write(srv / "cgroup-layout.json", {"verified": True, "layout": {n: {"path": "synthetic"} for n in names}})
        host_rows = [{"t": stamp(i), "mem": mem, "vm": {"oom_kill": 0}, "load1": 1} for i in range(81)]
        write(srv / "host-1hz.ndjson", "\n".join(map(json.dumps, host_rows)))
        cg = [{"t": stamp(i), "monotonic_s": i, "end_utc": stamp(i + .001),
               "cgroup": {n: {"usage_usec": i * 100000, "nr_throttled": 0, "nr_periods": i * 10,
                               "throttled_usec": 0, "memory_working_set_bytes": 50 * 1024**2,
                               "memory_current_bytes": 51 * 1024**2, "memory_anon_bytes": 40 * 1024**2,
                               "memory_file_bytes": 11 * 1024**2} for n in names}} for i in range(0, 81, 2)]
        write(srv / "cgroup-2s.ndjson", "\n".join(map(json.dumps, cg)))
        pg = [{"t": stamp(i), "gamestate_socket_established": 8} for i in range(81)]
        write(srv / "pg-connections.ndjson", "\n".join(map(json.dumps, pg)))
        vm = ["r b swpd free buff cache si so bi bo in cs us sy id wa st UTC"]
        for i in range(81):
            moment = base + timedelta(seconds=i)
            vm.append("1 0 0 0 0 0 0 0 0 0 0 0 15 5 80 0 0 " + moment.strftime("%Y-%m-%d %H:%M:%S"))
        write(srv / "server-vmstat.log", "\n".join(vm))
        write(gen / "loadgen-vmstat.log", "\n".join(vm))
        for host, process_names in ((srv, ("host-sampler", "vmstat", "window-observer")),
                                    (gen, ("vmstat", "window-observer"))):
            write(host / "window-cpu.json", {
                "start": {"t": stamp(6.25), "mem": mem, "vm": {"oom_kill": 0}},
                "end": {"t": stamp(66.25), "mem": mem, "vm": {"oom_kill": 0}},
                "host_busy_percent_of_2vCPU": 20,
                "processes": {n: {"cpu_seconds": .01, "percent_of_2vCPU": .01, "wall_seconds": 60} for n in process_names}})
        for label in ("m01", "m02"):
            write(gen / label / "result.json", {"started": stamp(0), "config": {"duration_sec": 60}, "client": {
                "players_requested": 25, "players_joined": 25, "players_failed": 0, "sealed_players": 25,
                "sealed_binding_verified": 25, "graceful_leaves": 25, "snapshots_total": 22500,
                "rx_bytes_per_sec_per_player": 28000, "snapshot_interval": {"p99_ms": 70, "max_ms": 100}}})
            write(gen / label / "loadtest-exit.txt", "0")
            rows = [{"t": stamp(i), "status": {"hz": 60, "players": 25, "entities": 325, "map_id": "map_01" if label == "m01" else "map_02",
                "sim_world_hz": 15, "sim_critical_hz": 60, "sealed_required": True}, "hist": {
                    "le": {"0.0005": i*60, "0.001": i*60, "+Inf": i*60}, "count": i*60, "sum": i*.002,
                    "overruns": min(3, i//10) if label == "m01" else 0, "snapshots_sent": i*375}}
                    for i in range(81)]
            write(srv / ("tenant-q2co-map01-1hz.ndjson" if label == "m01" else "tenant-q2co-map02-1hz.ndjson"),
                  "\n".join(map(json.dumps, rows)))
        first = analyze_run(root, rid, False)
        assert first["valid"], first["invalid"]
        assert first["per_map"]["map01"]["tick"]["overruns_window"] == 3
        assert first["per_map"]["map01"]["rules"]["P2"] is False
        assert first["per_map"]["map02"]["rules"]["P2"] is True
        (srv / "cgroup-2s.ndjson").unlink()
        missing = analyze_run(root, rid, False)
        assert not missing["valid"]
        print(json.dumps({"fixture_runs": 2, "valid_runs": 1, "invalid_runs": 1,
                          "positive_overruns": 3, "P2_positive_control": "FAIL", "missing_cgroup": "INVALID"}))


if __name__ == "__main__":
    main(sys.argv[1:])
