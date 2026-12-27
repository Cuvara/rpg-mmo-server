"""Offline analysis adapted from attempt 1; exclude overlap failures explicitly."""
import ast
from datetime import datetime
import json
import math
import re
import statistics
import subprocess
from PIL import Image
from preflight import OUT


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
                p90_ms=quantile(.9), p99_ms=quantile(.99), min_ms=min(values) if values else None,
                max_ms=max(values) if values else None, jank_share_percent=100*sum(x > 50 for x in values)/len(values) if values else None)


def analyze(arm):
    rows, pooled, included = [], [], []
    raw_rows = [json.loads(x) for x in (OUT/(arm+"-samples.jsonl")).read_text().splitlines()]
    for raw in raw_rows:
        frames, values = presentation(raw["surface_latency"])
        cmds = raw["commands"]
        assert "--latency " in cmds[0]["command"] and "--latency-clear " in cmds[1]["command"]
        assert all(c["start_monotonic"] >= cmds[1]["end_monotonic"] for c in cmds[2:])
        span = (frames[-1]-frames[0])/1e9 if len(frames) > 1 else None
        quiet = cmds[0]["start_monotonic"]-raw["previous_last_non_surface_end_monotonic"]
        passes = span is not None and quiet > span+1
        assert passes == raw["non_overlap"]["passes"]
        total = re.search(r"Total frames rendered:\s*(\d+)", raw["gfxinfo"])
        hwui = sum(bool(re.match(r"^\d+,\d+,\d+,", x)) for x in raw["gfxinfo"].splitlines())
        row = dict(arm=arm, index=raw["index"], utc=raw["utc"], elapsed_seconds=raw["monotonic_elapsed_seconds"],
                   frames=len(frames), hwui_frames=hwui, hwui_reported_total=int(total[1]) if total else None,
                   pid=raw["pid"], included=passes, quiet_gap_seconds=quiet, retained_span_seconds=span,
                   **metrics(values), **memory(raw["meminfo"]))
        rows.append(row)
        if passes:
            included.append(row)
            pooled.extend(values)
    assert included, "No overlap-safe samples to aggregate"
    agg = dict(arm=arm, samples=len(rows), included_samples=len(included), excluded_samples=len(rows)-len(included),
               frames=sum(x["frames"] for x in included), hwui_frames=sum(x["hwui_frames"] for x in included),
               pids=sorted({x["pid"] for x in rows}), retained_interval_seconds=sum(pooled)/1000, **metrics(pooled))
    for key in ("pss_mib", "java_mib", "native_mib", "graphics_mib"):
        vals = [x[key] for x in included]
        agg[key] = dict(median=statistics.median(vals), min=min(vals), max=max(vals), first=vals[0], last=vals[-1])
    agg["cadence_seconds"] = [b["elapsed_seconds"]-a["elapsed_seconds"] for a, b in zip(rows, rows[1:])]
    return dict(rows=rows, aggregate=agg), raw_rows


def main():
    analyzed = {a: analyze(a) for a in ("control", "world")}
    arms = {a: d[0] for a, d in analyzed.items()}
    (OUT/"summary.json").write_text(json.dumps(arms, indent=2)+"\n")
    lines = ["Run `aft2-20261227-52020626189`; retained presentations only; memory is App Summary PSS (MiB).", "",
             "| Arm/sample | UTC | Frames | HWUI | Median ms | p90 ms | p99 ms | >50 ms % | Total MiB | Java MiB | Native MiB | Graphics MiB | Quiet gap s | Retained span s | Included |",
             "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|"]
    for a, data in arms.items():
        for r in data["rows"]:
            vals = [f"{a}/{r['index']:02d}", r["utc"][11:23]+"Z", str(r["frames"]), str(r["hwui_frames"])]
            vals += [f"{r[k]:.2f}" if r[k] is not None else "N/A" for k in
                     ("median_ms", "p90_ms", "p99_ms", "jank_share_percent", "pss_mib", "java_mib", "native_mib", "graphics_mib", "quiet_gap_seconds", "retained_span_seconds")]
            lines.append("| "+" | ".join(vals+["yes" if r["included"] else "EXCLUDED"])+" |")
    (OUT/"sample-table.md").write_text("\n".join(lines)+"\n")
    checks = dict(arms={})
    for a, n in (("control", 6), ("world", 20)):
        result = arms[a]
        meta = json.loads((OUT/(a+"-meta.json")).read_text())
        assert len(result["rows"]) == meta["samples_completed"] == n and meta["elapsed_seconds"] >= n*30
        bounds = sum(r["frames"] > 1 and r["min_ms"] >= 1000/60-1 and all(0 <= r[k] <= r["pss_mib"] for k in ("java_mib", "native_mib", "graphics_mib")) for r in result["rows"])
        checks["arms"][a] = dict(duration_seconds=meta["elapsed_seconds"], samples=n, absolute_bounds_passed=bounds,
                                  non_overlap_passed=result["aggregate"]["included_samples"], excluded=result["aggregate"]["excluded_samples"],
                                  cadence_min_seconds=min(result["aggregate"]["cadence_seconds"]), cadence_max_seconds=max(result["aggregate"]["cadence_seconds"]))
    pids = {r["pid"] for a in arms.values() for r in a["rows"]}
    checks["same_process"] = len(pids) == 1 and all(pids)
    checks["rotation"] = {}
    for p in sorted(OUT.glob("rotation-*.json")):
        d = json.loads(p.read_text())
        vals = re.findall(r"m(?:Current)?Rotation=(?:ROTATION_)?(\d+)", d["window"])
        checks["rotation"][p.name] = dict(settings_locked=d["accelerometer_rotation"] == d["user_rotation"] == "0",
                                         display_rotation_values=vals, portrait_proven=bool(vals) and all(x == "0" for x in vals))
    checks["screenshots"] = {}
    for p in sorted(OUT.glob("*.png")):
        with Image.open(p) as img:
            checks["screenshots"][p.name] = dict(width=img.width, height=img.height, portrait=img.size == (720, 1600))
    expected_rotation = {f"rotation-{a}-{point}.json" for a in ("control", "world") for point in ("start", "mid", "end")}
    expected_screens = {"screen-picker-start.png", "screen-picker-end.png", "screen-world-start.png", "screen-world-mid.png", "screen-world-end.png"}
    checks["orientation_valid"] = expected_rotation.issubset(checks["rotation"]) and expected_screens.issubset(checks["screenshots"]) and all(x["portrait_proven"] and x["settings_locked"] for x in checks["rotation"].values()) and all(x["portrait"] for x in checks["screenshots"].values())
    end, window = [json.loads((OUT/name).read_text()) for name in ("end.json", "window.json")]
    checks["cleanup"] = end["app_stopped"] and end["exact_restoration"]
    checks["window_seconds"] = (datetime.fromisoformat(end["utc"])-datetime.fromisoformat(window["start_utc"])).total_seconds()
    checks["within_window"] = checks["window_seconds"] < 1800 and datetime.fromisoformat(end["utc"]) < datetime.fromisoformat(window["hard_stop_utc"])
    checks["status"] = [dict(file=p.name, **json.loads(p.read_text())) for p in sorted(OUT.glob("status-*.json"))]
    ordered = sorted(checks["status"], key=lambda x: x["utc"])
    uptimes = [x["body"]["uptime_seconds"] for x in ordered]
    checks["server_uptime_increases"] = all(b > a for a, b in zip(uptimes, uptimes[1:]))
    world_status = [x for x in ordered if "world" in x["file"]]
    checks["world_players_present"] = len(world_status) == 3 and all(x["body"].get("players_online", 0) >= 1 for x in world_status)
    log = (OUT/"logcat-world-end.txt").read_text()
    checks["diagnostics"] = dict(class_not_found_exception_headlines=len(re.findall(r"ClassNotFoundException:", log)), tls_exception_headlines=len(re.findall(r"Unity\s*:\s*TlsException:", log)), unity_fps_lines=len(re.findall(r"(?im)^.*Unity\s*:.*\bfps\b.*$", log)), catalog_failure_lines=len(re.findall(r"\[(?:Economy|Content)\].*(?:failed|could not fetch)", log)))
    operations = [json.loads(x) for x in (OUT/"operations.jsonl").read_text().splitlines()]
    proof = []
    for _, raw_rows in analyzed.values():
        for r in raw_rows:
            first, prev = r["commands"][0]["start_monotonic"], r["previous_clear_end_monotonic"]
            previous = [x["end_monotonic"] for x in operations if not x["surfaceflinger"] and x["start_monotonic"] >= prev and x["end_monotonic"] <= first]
            proof.append(bool(previous) and abs(max(previous)-r["previous_last_non_surface_end_monotonic"]) < 1e-6)
    checks["operation_log_last_non_surface_matches"] = dict(passed=sum(proof), total=len(proof))
    py = sorted(OUT.glob("*.py"))
    for p in py:
        ast.parse(p.read_text(encoding="utf-8"), filename=p.name)
    checks["python_syntax"] = dict(files=len(py), errors=0, method="ast.parse; python -B; no bytecode")
    (OUT/"measurement-checks.json").write_text("{}\n")
    jp = sorted(OUT.glob("*.json"))
    for p in jp:
        json.loads(p.read_text())
    counts = {p.name: len([json.loads(x) for x in p.read_text().splitlines() if x.strip()]) for p in sorted(OUT.glob("*.jsonl"))}
    checks["artifact_parse"] = dict(json_files=len(jp), jsonl_files=len(counts), jsonl_records=sum(counts.values()), records_by_file=counts, errors=0)
    checks["test_suites"] = "NOT_RUN: implementation spec reserves suites for verification"
    relative_doc = "backend/docs/measurements/2026-12-26-android-device-frametime.md"
    baseline = subprocess.run(["git", "show", "HEAD:"+relative_doc], capture_output=True, check=True).stdout.decode("utf-8")
    current = (OUT.parents[1]/"2026-12-26-android-device-frametime.md").read_text(encoding="utf-8")
    old_lines = baseline.split("## Attempt 2 (2026-12-27)", 1)[0].splitlines()
    new_lines = current.split("## Attempt 2 (2026-12-27)", 1)[0].splitlines()
    checks["attempt_1_preservation"] = dict(content_after_result_line_unchanged="\n".join(old_lines[3:]).rstrip() == "\n".join(new_lines[3:]).rstrip(), baseline_table_rows=sum(x.startswith("|") for x in old_lines), baseline_ref=subprocess.run(["git", "rev-parse", "HEAD"], capture_output=True, check=True, text=True).stdout.strip())
    assert checks["attempt_1_preservation"]["content_after_result_line_unchanged"]
    (OUT/"measurement-checks.json").write_text(json.dumps(checks, indent=2)+"\n")
    print(json.dumps(dict(aggregates={a: d["aggregate"] for a, d in arms.items()}, checks=checks), indent=2))


if __name__ == "__main__":
    main()
