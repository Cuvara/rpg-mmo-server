"""Offline single-window analysis for rerun gate-e-20261227-r2, adapted from gate-e-20261227."""
import argparse
from datetime import datetime
import json
import math
from pathlib import Path
import re
import statistics
import sys

BASE = Path(__file__).resolve().parent
sys.path.insert(0, str(BASE))


# Low world arm of 2026-12-27-android-perf-attribution.md, copied from that record.
HISTORICAL_LOW = dict(median_ms=33.366953, p90_ms=49.979791, p99_ms=50.314479, max_ms=50.561979,
                      mean_ms=35.68, ge45_share_percent=14.360, gt50_share_percent=9.680, pss_median_mib=362.687988)


def presentation(raw):
    frames = sorted({int(p[1]) for line in raw.splitlines() if len(p := line.split()) == 3
                     and all(x.isdigit() for x in p) and 0 < int(p[1]) < 2**63-1})
    return frames, [(b-a)/1e6 for a, b in zip(frames, frames[1:])]


def memory(raw):
    return {key+"_mib": int(re.search(r"(?m)^\s*"+label+r":\s+(\d+)", raw)[1])/1024
            for key, label in dict(pss="TOTAL PSS", java="Java Heap", native="Native Heap", graphics="Graphics").items()}


def metrics(values):
    ordered = sorted(values)
    quantile = lambda p: ordered[max(0, math.ceil(p*len(values))-1)] if values else None
    return dict(intervals=len(values), median_ms=statistics.median(values) if values else None,
                mean_ms=statistics.mean(values) if values else None,
                p90_ms=quantile(.9), p99_ms=quantile(.99), min_ms=min(values) if values else None,
                max_ms=max(values) if values else None,
                three_vsync_share_percent=100*sum(x >= 45 for x in values)/len(values) if values else None,
                jank_share_percent=100*sum(x > 50 for x in values)/len(values) if values else None)


def read(out, name):
    return json.loads((out/name).read_text(encoding="utf-8"))


def analyze(out, arm):
    rows, pooled = [], []
    raw_rows = [json.loads(x) for x in (out/(arm+"-samples.jsonl")).read_text().splitlines()]
    for raw in raw_rows:
        frames, values = presentation(raw["surface_latency"])
        cmds = raw["commands"]
        assert "--latency " in cmds[0]["command"] and "--latency-clear " in cmds[1]["command"]
        assert all(c["start_monotonic"] >= cmds[1]["end_monotonic"] for c in cmds[2:])
        span = (frames[-1]-frames[0])/1e9 if len(frames) > 1 else None
        quiet = cmds[0]["start_monotonic"]-raw["previous_last_non_surface_end_monotonic"]
        passes = span is not None and quiet > span+1
        assert passes == raw["non_overlap"]["passes"]
        row = dict(arm=arm, index=raw["index"], utc=raw["utc"], elapsed_seconds=raw["monotonic_elapsed_seconds"],
                   frames=len(frames), hwui_frames=sum(bool(re.match(r"^\d+,\d+,\d+,", x)) for x in raw["gfxinfo"].splitlines()),
                   pid=raw["pid"], included=passes, quiet_gap_seconds=quiet, retained_span_seconds=span,
                   **metrics(values), **memory(raw["meminfo"]))
        rows.append(row)
        if passes:
            pooled.extend(values)
    included = [r for r in rows if r["included"]]
    assert included, "No overlap-safe samples"
    agg = dict(arm=arm, samples=len(rows), included_samples=len(included), excluded_samples=len(rows)-len(included),
               frames=sum(x["frames"] for x in included), hwui_frames=sum(x["hwui_frames"] for x in included),
               pids=sorted({x["pid"] for x in rows}), retained_interval_seconds=sum(pooled)/1000, **metrics(pooled))
    for key in ("pss_mib", "java_mib", "native_mib", "graphics_mib"):
        vals = [x[key] for x in included]
        agg[key] = dict(median=statistics.median(vals), min=min(vals), max=max(vals), first=vals[0], last=vals[-1])
    agg["cadence_seconds"] = [b["elapsed_seconds"]-a["elapsed_seconds"] for a, b in zip(rows, rows[1:])]
    return dict(rows=rows, aggregate=agg), raw_rows


def window():
    out = BASE
    analyzed = {a: analyze(out, a) for a in ("control", "world")}
    arms = {a: d[0] for a, d in analyzed.items()}
    checks = dict(arms={})
    operations = [json.loads(x) for x in (out/"operations.jsonl").read_text().splitlines()]
    proof = []
    for a, n in (("control", 6), ("world", 20)):
        rows = arms[a]["rows"]
        meta = read(out, a+"-meta.json")
        assert len(rows) == meta["samples_completed"] == n
        bounds = sum(r["frames"] > 1 and r["min_ms"] >= 1000/60-1 and
                     all(0 <= r[k] <= r["pss_mib"] for k in ("java_mib", "native_mib", "graphics_mib")) for r in rows)
        cadence = arms[a]["aggregate"]["cadence_seconds"]
        checks["arms"][a] = dict(duration_seconds=meta["elapsed_seconds"], samples=n,
            duration_met=meta["elapsed_seconds"] >= n*30, absolute_bounds_passed=bounds,
            non_overlap_passed=arms[a]["aggregate"]["included_samples"],
            cadence_min_seconds=min(cadence), cadence_max_seconds=max(cadence))
        for r in analyzed[a][1]:
            first, prev = r["commands"][0]["start_monotonic"], r["previous_clear_end_monotonic"]
            previous = [x["end_monotonic"] for x in operations if not x["surfaceflinger"] and x["start_monotonic"] >= prev and x["end_monotonic"] <= first]
            proof.append(bool(previous) and abs(max(previous)-r["previous_last_non_surface_end_monotonic"]) < 1e-6)
    pids = {r["pid"] for a in arms.values() for r in a["rows"]}
    checks["same_process"] = len(pids) == 1 and all(pids)
    checks["rotation"] = {}
    for a in ("control", "world"):
        for point in ("start", "mid", "end"):
            filename = f"rotation-{a}-{point}.json"
            d = read(out, filename)
            vals = re.findall(r"m(?:Current)?Rotation=(?:ROTATION_)?(\d+)", d["window"])
            checks["rotation"][filename] = dict(settings_locked=d["accelerometer_rotation"] == d["user_rotation"] == "0",
                display_rotation_values=vals, portrait_proven=bool(vals) and all(x == "0" for x in vals))
    checks["orientation_valid"] = len(checks["rotation"]) == 6 and all(x["portrait_proven"] and x["settings_locked"] for x in checks["rotation"].values())
    win = read(out, "window.json")
    if (out/"end.json").exists():
        end = read(out, "end.json")
        checks["cleanup"] = end["app_stopped"] and end["exact_restoration"]
        last_utc = end["utc"]
    else:
        # No end capture: the task lead deferred force-stop and OS-setting
        # restoration to leg d. Cleanup is not a pre-registered validity
        # criterion of this leg, so it is reported, not graded.
        checks["cleanup"] = "DEFERRED_TO_LEG_D (no end.json)"
        last_utc = max(x["end_utc"] for x in operations if "end_utc" in x)
    checks["last_phone_or_status_operation_utc"] = last_utc
    checks["window_seconds"] = (datetime.fromisoformat(last_utc)-datetime.fromisoformat(win["start_utc"])).total_seconds()
    checks["within_window"] = checks["window_seconds"] < 1800 and datetime.fromisoformat(last_utc) < datetime.fromisoformat(win["hard_stop_utc"])
    statuses = [dict(file=p.name, **read(out, p.name)) for p in sorted(out.glob("status-*.json"))]
    checks["status"] = sorted(statuses, key=lambda x: x["utc"])
    uptimes = [x["body"]["uptime_seconds"] for x in checks["status"]]
    checks["server_uptime_increases"] = all(b > a for a, b in zip(uptimes, uptimes[1:]))
    world_status = [x for x in checks["status"] if "world" in x["file"]]
    checks["world_players_present"] = len(world_status) == 3 and all(x["body"].get("players_online", 0) >= 1 for x in world_status)
    checks["operation_log_last_non_surface_matches"] = dict(passed=sum(proof), total=len(proof))
    world = arms["world"]["aggregate"]
    checks["registered_bounds"] = dict(p99_ms=world["p99_ms"], p99_bound_ms=50.5,
        p99_pass=world["p99_ms"] <= 50.5,
        ge45_share_percent=world["three_vsync_share_percent"], ge45_bound_percent=14.36,
        ge45_pass=world["three_vsync_share_percent"] <= 14.36)
    checks["pooled_min_ms"] = world["min_ms"]
    checks["pooled_min_pass"] = world["min_ms"] >= 1000/60-1
    checks["world_seconds_met"] = read(out, "world-meta.json")["elapsed_seconds"] >= 600
    checks["historical_low_reference"] = dict(source="2026-12-27-android-perf-attribution.md Low world arm (perf-b-20261227-52094320270); historical, not a same-session control",
        **HISTORICAL_LOW, delta=dict({k: world[m]-HISTORICAL_LOW[k] for k, m in (("median_ms", "median_ms"), ("p90_ms", "p90_ms"), ("p99_ms", "p99_ms"), ("max_ms", "max_ms"), ("mean_ms", "mean_ms"), ("ge45_share_percent", "three_vsync_share_percent"), ("gt50_share_percent", "jank_share_percent"))}, pss_median_mib=world["pss_mib"]["median"]-HISTORICAL_LOW["pss_median_mib"]))
    r1 = json.loads((out.parent/"summary.json").read_text(encoding="utf-8"))["world"]["aggregate"]
    checks["gate_e_20261227_reference"] = dict(source="../summary.json world arm of run gate-e-20261227 (client 17be89d9, 30 fps target, Swappy on); same phone and method, earlier session and build, not a same-session control",
        median_ms=r1["median_ms"], mean_ms=r1["mean_ms"], p90_ms=r1["p90_ms"], p99_ms=r1["p99_ms"], max_ms=r1["max_ms"], min_ms=r1["min_ms"],
        ge45_share_percent=r1["three_vsync_share_percent"], gt50_share_percent=r1["jank_share_percent"], pss_median_mib=r1["pss_mib"]["median"],
        delta={k: world[k]-r1[k] for k in ("median_ms", "mean_ms", "p90_ms", "p99_ms", "max_ms", "min_ms", "three_vsync_share_percent", "jank_share_percent")})
    checks["validity"] = "VALID" if all(checks[k] for k in ("same_process", "orientation_valid", "within_window", "pooled_min_pass", "world_seconds_met", "server_uptime_increases", "world_players_present")) and sum(proof) == 26 and all(x["absolute_bounds_passed"] == x["non_overlap_passed"] == x["samples"] and x["duration_met"] for x in checks["arms"].values()) else "INVALID (see checks)"
    (out/"summary.json").write_text(json.dumps(arms, indent=2)+"\n")
    (out/"measurement-checks.json").write_text(json.dumps(checks, indent=2)+"\n")
    lines = ["| Arm/sample | UTC | Frames | Median ms | p90 ms | p99 ms | >=45 ms % | >50 ms % | PSS MiB | Java MiB | Native MiB | Graphics MiB | Quiet s | Span s | Included |",
             "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|"]
    for a, data in arms.items():
        for r in data["rows"]:
            values = [f"{a}/{r['index']:02d}", r["utc"][11:23]+"Z", str(r["frames"])]
            values += [f"{r[k]:.2f}" if r[k] is not None else "N/A" for k in ("median_ms", "p90_ms", "p99_ms", "three_vsync_share_percent", "jank_share_percent", "pss_mib", "java_mib", "native_mib", "graphics_mib", "quiet_gap_seconds", "retained_span_seconds")]
            lines.append("| "+" | ".join(values+["yes" if r["included"] else "EXCLUDED"])+" |")
    (out/"sample-table.md").write_text("\n".join(lines)+"\n")
    return dict(aggregates={a: d["aggregate"] for a, d in arms.items()}, checks=checks)


def main():
    print(json.dumps(window(), indent=2))


if __name__ == "__main__":
    main()
