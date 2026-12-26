"""Recompute tables from retained raw samples; no device or network access."""
import json
import math
import os
from pathlib import Path
import re
import statistics
from datetime import datetime

from PIL import Image

OUT = Path(__file__).parent


def percentile(values, p):
    return sorted(values)[max(0, math.ceil(p * len(values)) - 1)] if values else None


def presentation(raw):
    frames = []
    for line in raw.splitlines():
        columns = line.split()
        if len(columns) == 3 and all(x.isdigit() for x in columns):
            actual = int(columns[1])
            if 0 < actual < 2**63 - 1:
                frames.append(actual)
    frames = sorted(set(frames))
    intervals = [(b - a) / 1e6 for a, b in zip(frames, frames[1:])]
    return frames, intervals


def memory(raw):
    # App Summary columns are PSS, not Heap Size or Heap Alloc from the top table.
    labels = {"pss": "TOTAL PSS", "java": "Java Heap", "native": "Native Heap", "graphics": "Graphics"}
    return {key + "_mib": int(re.search(r"(?m)^\s*" + label + r":\s+(\d+)", raw)[1]) / 1024 for key, label in labels.items()}


def metrics(intervals):
    return dict(intervals=len(intervals), median_ms=statistics.median(intervals) if intervals else None, p90_ms=percentile(intervals, .90), p99_ms=percentile(intervals, .99), jank_share_percent=100 * sum(x > 50 for x in intervals) / len(intervals) if intervals else None, min_ms=min(intervals) if intervals else None, max_ms=max(intervals) if intervals else None)


def analyze(arm):
    path = OUT / (arm + "-samples.jsonl")
    if not path.exists():
        return None
    rows, pooled = [], []
    for line in path.read_text(encoding="utf-8").splitlines():
        raw = json.loads(line)
        frames, intervals = presentation(raw["surface_latency"])
        pooled.extend(intervals)
        hwui = re.search(r"Total frames rendered:\s*(\d+)", raw["gfxinfo"])
        frame_rows = sum(1 for line in raw["gfxinfo"].splitlines() if re.match(r"^\d+,\d+,\d+,", line))
        rows.append(dict(arm=arm, index=raw["index"], utc=raw["utc"], elapsed_seconds=raw["monotonic_elapsed_seconds"], frames=len(frames), hwui_frames=frame_rows, hwui_reported_total=int(hwui[1]) if hwui else None, pid=raw["pid"], **metrics(intervals), **memory(raw["meminfo"])))
    if not rows:
        return None
    aggregate = dict(arm=arm, samples=len(rows), frames=sum(r["frames"] for r in rows), hwui_frames=sum(r["hwui_frames"] or 0 for r in rows), pids=sorted(set(r["pid"] for r in rows)), retained_interval_seconds=sum(pooled) / 1000, **metrics(pooled))
    for key in ("pss_mib", "java_mib", "native_mib", "graphics_mib"):
        values = [r[key] for r in rows]
        aggregate[key] = dict(median=statistics.median(values), min=min(values), max=max(values), first=values[0], last=values[-1])
    aggregate["cadence_seconds"] = [b["elapsed_seconds"] - a["elapsed_seconds"] for a, b in zip(rows, rows[1:])]
    return dict(rows=rows, aggregate=aggregate)


def display(value):
    return "N/A" if value is None else f"{value:.2f}"


def evidence_checks(arms):
    checks = {}
    for arm, expected in (("control", 6), ("world", 20)):
        result = arms[arm]
        meta = json.loads((OUT / (arm + "-meta.json")).read_text(encoding="utf-8"))
        assert result["aggregate"]["samples"] == expected
        assert meta["samples_completed"] == expected
        assert meta["elapsed_seconds"] >= expected * 30
        assert result["aggregate"]["pids"] == ["21539"]
        for row in result["rows"]:
            assert row["frames"] > 1 and row["min_ms"] >= 1000 / 60 - 1
            assert all(0 <= row[k] <= row["pss_mib"] for k in ("java_mib", "native_mib", "graphics_mib"))
        checks[arm] = dict(samples=expected, retained_frames=result["aggregate"]["frames"], duration_seconds=meta["elapsed_seconds"], cadence_min_seconds=min(result["aggregate"]["cadence_seconds"]), cadence_max_seconds=max(result["aggregate"]["cadence_seconds"]), all_frame_and_memory_bounds_met=True)
    end = json.loads((OUT / "end.json").read_text(encoding="utf-8"))
    window = json.loads((OUT / "window.json").read_text(encoding="utf-8"))
    assert end["app_stopped"] and end["restored_stay_awake"] == "7"
    checks["window_seconds"] = (datetime.fromisoformat(end["utc"]) - datetime.fromisoformat(window["start_utc"])).total_seconds()
    assert checks["window_seconds"] < 1800
    checks["screenshots"] = {}
    for path in sorted(OUT.glob("*.png")):
        with Image.open(path) as img:
            checks["screenshots"][path.name] = dict(width=img.width, height=img.height)
    checks["control_comparison_validity"] = "CONFOUNDED: portrait picker/world-start, landscape world-mid/end; rotation time and cause unknown"
    checks["status_readings"] = []
    for path in sorted(OUT.glob("status-*.json")):
        data = json.loads(path.read_text(encoding="utf-8"))
        body = data["body"]
        checks["status_readings"].append(dict(file=path.name, utc=data["utc"], **{k: body[k] for k in ("sim_critical_hz", "sim_world_hz", "sim_background_hz", "achieved_tick_hz", "players_online", "entities", "enemies_alive", "player_respawns", "uptime_seconds")}))
    log = (OUT / "logcat-final.txt").read_text(encoding="utf-8")
    checks["unity_fps_lines"] = len(re.findall(r"(?im)^.*Unity\s*:.*\bfps\b.*$", log))
    checks["social_tls_exception_lines"] = len(re.findall(r"Unity\s*:\s*TlsException:", log))
    checks["catalog_failure_lines"] = len(re.findall(r"\[(?:Economy|Content)\].*(?:failed|could not fetch)", log))
    patterns = {
        "address": r"\b(?:\d{1,3}\.){3}\d{1,3}\b",
        "deployment_host": r"\b[\w.-]+\.sslip\.io\b",
        "uuid_identity": r"\b[0-9a-fA-F]{8}-(?:[0-9a-fA-F]{4}-){3}[0-9a-fA-F]{12}\b",
        "jwt": r"\beyJ[\w-]{15,}\.[\w-]{15,}\.[\w-]{15,}\b",
        "pem": r"-----BEGIN (?:CERTIFICATE|(?:RSA |EC )?PRIVATE KEY)-----",
    }
    for name, value in (("adb_serial", os.environ.get("FRAMETIME_ADB_SERIAL")), ("local_username", os.environ.get("USERNAME"))):
        if value:
            patterns[name] = re.escape(value)
    hits = {k: 0 for k in patterns}
    files = [p for p in OUT.iterdir() if p.is_file() and p.suffix in (".json", ".jsonl", ".txt", ".md", ".py")]
    files.append(OUT.with_suffix(".md"))
    for path in files:
        text = path.read_text(encoding="utf-8")
        for name, pattern in patterns.items():
            hits[name] += len(re.findall(pattern, text, re.I))
    checks["privacy_scan"] = dict(text_files=len(files), hits=hits)
    assert not any(hits.values()), "Unredacted evidence pattern detected; values are intentionally not printed"
    json_paths = sorted(OUT.glob("*.json"))
    for path in json_paths:
        json.loads(path.read_text(encoding="utf-8"))
    jsonl_counts = {}
    for path in sorted(OUT.glob("*.jsonl")):
        records = [json.loads(line) for line in path.read_text(encoding="utf-8").splitlines() if line.strip()]
        jsonl_counts[path.name] = len(records)
    checks["artifact_parse"] = dict(json_files=len(json_paths), jsonl_files=len(jsonl_counts), jsonl_records=sum(jsonl_counts.values()), records_by_file=jsonl_counts, parse_errors=0)
    (OUT / "measurement-checks.json").write_text(json.dumps(checks, indent=2) + "\n", encoding="utf-8")


def main():
    arms = {arm: result for arm in ("control", "world") if (result := analyze(arm))}
    (OUT / "summary.json").write_text(json.dumps(arms, indent=2) + "\n", encoding="utf-8")
    lines = ["All rows: run `aft-20261226-51968822133`; memory in MiB of App Summary PSS; frames are retained SurfaceFlinger presentations, not the complete arm.", "", "| Arm/sample | UTC (2026-12-26) | Frames | HWUI | Median ms | p90 ms | p99 ms | >50 ms % | Total PSS MiB | Java MiB | Native MiB | Graphics MiB |", "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|"]
    for arm, result in arms.items():
        for row in result["rows"]:
            values = [f"{arm}/{row['index']:02d}", row["utc"][11:23] + "Z", str(row["frames"]), str(row["hwui_frames"])]
            values.extend(display(row[k]) for k in ("median_ms", "p90_ms", "p99_ms", "jank_share_percent", "pss_mib", "java_mib", "native_mib", "graphics_mib"))
            lines.append("| " + " | ".join(values) + " |")
    (OUT / "sample-table.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
    evidence_checks(arms)
    print(json.dumps({arm: value["aggregate"] for arm, value in arms.items()}, indent=2))


if __name__ == "__main__":
    main()
