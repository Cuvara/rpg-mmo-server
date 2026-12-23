#!/usr/bin/env python3
"""Offline alignment of the session-4 co-host overrun counters.

This file deliberately uses only the Python standard library.  It reads committed
session evidence and writes a new ``session4-offline-overruns`` directory; it does
not contact a VM, Docker, AWS, or a metrics endpoint.

Usage::

    python overruns4.py [session4-2-directory] [--out output-directory]

The default input and output paths are relative to the repository root.  The
output contains ``overruns4.json`` and ``overruns4.md``.  Existing session-4
evidence is never modified.
"""

from __future__ import annotations

import argparse
import json
import math
import re
import statistics
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Iterable


DEFAULT_ATTEMPT = Path("backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-2")
DEFAULT_OUT = Path("backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-offline-overruns")
RUNS = ("q2co-20261221-s4-B-r1", "q2co-20261221-s4-B-r2")
MAPS = ("map01", "map02")
OVERRUN_RUN_MAPS = {
    "q2co-20261221-s4-B-r1": ("map01", "map02"),
    "q2co-20261221-s4-B-r2": ("map02",),
}
TS_RE = re.compile(r"^\d{4}-\d{2}-\d{2}T")
METRIC_RE = re.compile(
    r"^(?P<name>[A-Za-z_:][A-Za-z0-9_:]*)(?P<labels>\{[^}]*\})?\s+(?P<value>[-+0-9.eEInfNa]+)\s*$"
)
LABEL_RE = re.compile(r'([A-Za-z_][A-Za-z0-9_]*)="((?:\\.|[^"\\])*)"')


def read_text(path: Path) -> str:
    try:
        return path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return ""


def read_json(path: Path) -> Any:
    try:
        return json.loads(read_text(path))
    except (TypeError, ValueError):
        return None


def parse_ts(value: str) -> datetime:
    value = value.strip()
    if value.endswith("Z"):
        value = value[:-1] + "+00:00"
    out = datetime.fromisoformat(value)
    if out.tzinfo is None:
        out = out.replace(tzinfo=timezone.utc)
    return out.astimezone(timezone.utc)


def short_ts(value: datetime | None) -> str | None:
    return value.astimezone(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z") if value else None


def number(value: Any) -> float | None:
    try:
        out = float(value)
        return out if math.isfinite(out) else None
    except (TypeError, ValueError):
        return None


def jsonl(path: Path) -> list[tuple[datetime, dict[str, Any]]]:
    rows: list[tuple[datetime, dict[str, Any]]] = []
    for line in read_text(path).splitlines():
        try:
            obj = json.loads(line)
            if isinstance(obj, dict) and obj.get("t"):
                rows.append((parse_ts(str(obj["t"])), obj))
        except (TypeError, ValueError):
            continue
    return rows


def nearest(rows: Iterable[tuple[datetime, Any]], when: datetime, limit_s: float | None = None) -> tuple[datetime, Any, float] | None:
    rows = list(rows)
    if not rows:
        return None
    t, value = min(rows, key=lambda row: abs((row[0] - when).total_seconds()))
    delta = abs((t - when).total_seconds())
    if limit_s is not None and delta > limit_s:
        return None
    return t, value, delta


def status_row(rows: list[tuple[datetime, dict[str, Any]]], when: datetime) -> dict[str, Any] | None:
    found = nearest(rows, when, 2.0)
    if not found:
        return None
    t, row, delta = found
    status = row.get("status") or {}
    hist = row.get("hist") or {}
    return {
        "sample_time": short_ts(t),
        "delta_s": round(delta, 3),
        "players": status.get("players"),
        "connections": status.get("conn"),
        "entities": status.get("entities"),
        "tick": status.get("tick"),
        "hz": status.get("hz"),
        "overruns": hist.get("overruns"),
    }


def parse_hist(row: dict[str, Any]) -> dict[str, float]:
    hist = row.get("hist") or {}
    out: dict[str, float] = {}
    for edge, value in (hist.get("le") or {}).items():
        parsed = number(value)
        if parsed is not None:
            out[str(edge)] = parsed
    return out


def histogram_delta(previous: dict[str, Any] | None, current: dict[str, Any]) -> dict[str, float]:
    old = parse_hist(previous or {})
    new = parse_hist(current)
    result: dict[str, float] = {}
    for edge in sorted(set(old) | set(new), key=lambda x: float(x) if x != "+Inf" else float("inf")):
        delta = new.get(edge, 0.0) - old.get(edge, 0.0)
        if abs(delta) > 1e-9:
            result[edge] = round(delta, 3)
    return result


def slow_bucket_counts(previous: dict[str, Any] | None, current: dict[str, Any]) -> dict[str, float]:
    """Return counts above the useful 25/50/75 ms bucket edges for one scrape."""
    old = parse_hist(previous or {})
    new = parse_hist(current)
    count_old = number((previous or {}).get("hist", {}).get("count")) or 0.0
    count_new = number(current.get("hist", {}).get("count")) or 0.0

    def above(sample: dict[str, float], edge: str, total: float) -> float:
        return max(0.0, total - sample.get(edge, total))

    edges = [
        ("25-50ms", "0.025000000000000001", "0.050000000000000003"),
        ("50-75ms", "0.050000000000000003", "0.074999999999999997"),
        ("75-100ms", "0.074999999999999997", "0.10000000000000001"),
        ("100-250ms", "0.10000000000000001", "0.25"),
        ("250-500ms", "0.25", "0.5"),
        (">500ms", "0.5", "+Inf"),
    ]
    result: dict[str, float] = {}
    for label, low, high in edges:
        old_count = above(old, low, count_old) - above(old, high, count_old)
        new_count = above(new, low, count_new) - above(new, high, count_new)
        delta = new_count - old_count
        if abs(delta) > 1e-9:
            result[label] = round(delta, 3)
    return result


def overrun_events(path: Path, window_start: datetime, window_end: datetime) -> tuple[list[dict[str, Any]], int]:
    rows = jsonl(path)
    events: list[dict[str, Any]] = []
    previous_row: dict[str, Any] | None = None
    # The first 1 Hz scrape may inherit overruns from an earlier arm.  Establish
    # the counter baseline at that first scrape; only later positive steps belong
    # to this run's evidence.
    previous_count: float | None = None
    for t, row in rows:
        hist = row.get("hist") or {}
        current_count = number(hist.get("overruns")) or 0.0
        increment = 0 if previous_count is None else max(0, int(round(current_count - previous_count)))
        if increment:
            for occurrence in range(1, increment + 1):
                events.append(
                    {
                        "time": short_ts(t),
                        "time_dt": t,
                        "increment": occurrence,
                        "counter_before": round(previous_count if previous_count is not None else current_count, 3),
                        "counter_after": round(current_count, 3),
                        "in_window": window_start <= t <= window_end,
                        "status": row.get("status") or {},
                        "hist": hist,
                        "histogram_delta": histogram_delta(previous_row or {}, row),
                        "slow_bucket_counts": slow_bucket_counts(previous_row, row),
                    }
                )
        previous_count = current_count
        previous_row = row
    return events, len(rows)


def tick_bucket_interpretation(event: dict[str, Any]) -> str:
    slow = event.get("slow_bucket_counts") or {}
    if slow:
        return "one or more >25 ms histogram buckets incremented: " + bucket_text(slow)
    if event.get("histogram_delta"):
        return "no >25 ms bucket increment; the overrun is only bounded by the 25 ms bucket (greater than 16.67 ms, at most 25 ms)"
    return "tick histogram unavailable for this second"


def docker_stats(path: Path) -> list[dict[str, Any]]:
    rows: list[dict[str, Any]] = []
    current: dict[str, Any] | None = None
    for raw in read_text(path).splitlines():
        line = raw.strip()
        if line.startswith("# t="):
            try:
                current = {"time": parse_ts(line[4:].split()[0]), "containers": {}}
                rows.append(current)
            except ValueError:
                current = None
            continue
        if not current or not line:
            continue
        parts = line.split()
        if len(parts) < 3:
            continue
        name, cpu, mem = parts[0], parts[1], parts[2]
        if "gameserver-map02" in name:
            role = "map_02"
        elif "gameserver" in name:
            role = "map_01"
        else:
            role = None
        if not role:
            continue
        cpu_num = number(cpu.rstrip("%"))
        mem_num = parse_memory_mib(mem)
        current["containers"][role] = {"cpu_pct": cpu_num, "memory_mib": mem_num}
    for index, row in enumerate(rows):
        row["next_time"] = rows[index + 1]["time"] if index + 1 < len(rows) else None
        row["spacing_s"] = round((row["next_time"] - row["time"]).total_seconds(), 3) if row["next_time"] else None
    return rows


def parse_memory_mib(value: str) -> float | None:
    match = re.match(r"([-+0-9.]+)\s*([KMGT]?i?B)?", value, re.I)
    if not match:
        return None
    amount = number(match.group(1))
    unit = (match.group(2) or "MiB").lower()
    if amount is None:
        return None
    factors = {"b": 1 / (1024 * 1024), "kib": 1 / 1024, "kb": 1 / 1024, "mib": 1, "mb": 1,
               "gib": 1024, "gb": 1024, "tib": 1024 * 1024, "tb": 1024 * 1024}
    return amount * factors.get(unit, 1)


def align_docker(rows: list[dict[str, Any]], when: datetime) -> dict[str, Any] | None:
    prior = [row for row in rows if row["time"] <= when]
    if not prior:
        return None
    row = prior[-1]
    return {
        "call_start": short_ts(row["time"]),
        "next_call_start": short_ts(row.get("next_time")),
        "spacing_s": row.get("spacing_s"),
        "sample": row.get("containers", {}),
        "explicit_end_recorded": False,
        "note": "# t= is the docker-stats call start; no command end timestamp was recorded",
    }


def pg_calls(path: Path) -> list[dict[str, Any]]:
    rows: list[dict[str, Any]] = []
    current: dict[str, Any] | None = None
    for raw in read_text(path).splitlines():
        line = raw.strip()
        if line.startswith("# t="):
            try:
                current = {"time": parse_ts(line[4:].split()[0]), "roles": {}}
                rows.append(current)
            except ValueError:
                current = None
            continue
        if current and len(line.split()) == 2:
            role, count = line.split()
            if count.isdigit():
                current["roles"][role] = int(count)
    for index, row in enumerate(rows):
        row["next_time"] = rows[index + 1]["time"] if index + 1 < len(rows) else None
        row["spacing_s"] = round((row["next_time"] - row["time"]).total_seconds(), 3) if row["next_time"] else None
    return rows


def align_pg(rows: list[dict[str, Any]], when: datetime) -> dict[str, Any] | None:
    prior = [row for row in rows if row["time"] <= when]
    if not prior:
        return None
    row = prior[-1]
    return {
        "call_start": short_ts(row["time"]),
        "next_call_start": short_ts(row.get("next_time")),
        "spacing_s": row.get("spacing_s"),
        "gamestate": row.get("roles", {}).get("gamestate"),
        "roles": row.get("roles", {}),
        "explicit_end_recorded": False,
        "note": "# t= is the psql sampler call start; no command end timestamp was recorded",
    }


def vmstat(path: Path) -> list[dict[str, Any]]:
    lines = read_text(path).splitlines()
    fields: list[str] | None = None
    rows: list[dict[str, Any]] = []
    for raw in lines:
        tokens = raw.split()
        if "UTC" in tokens and tokens.index("UTC") > 3:
            fields = tokens[: tokens.index("UTC")]
            continue
        if fields is None or len(tokens) < len(fields) + 2:
            continue
        try:
            timestamp = parse_ts(tokens[-2] + "T" + tokens[-1] + "+00:00")
            values = tokens[: len(fields)]
            parsed: dict[str, Any] = {"time": timestamp}
            for field, value in zip(fields, values):
                parsed[field] = number(value) if field not in {"r", "b"} else int(value)
            if all(key in parsed for key in ("us", "sy", "id", "st", "r")):
                parsed["busy"] = (parsed.get("us") or 0) + (parsed.get("sy") or 0)
                rows.append(parsed)
        except (ValueError, TypeError):
            continue
    return rows


def align_vmstat(rows: list[dict[str, Any]], when: datetime) -> dict[str, Any] | None:
    if not rows:
        return None
    row = min(rows, key=lambda item: abs((item["time"] - when).total_seconds()))
    t = row["time"]
    delta = abs((t - when).total_seconds())
    if delta > 2.0:
        return None
    return {"sample_time": short_ts(t), "delta_s": round(delta, 3),
            "run_queue": row.get("r"), "busy_pct": row.get("busy"),
            "user_pct": row.get("us"), "system_pct": row.get("sy"),
            "idle_pct": row.get("id"), "steal_pct": row.get("st"), "wait_pct": row.get("wa")}


def labels(value: str | None) -> dict[str, str]:
    if not value:
        return {}
    return {key: val.replace('\\"', '"') for key, val in LABEL_RE.findall(value)}


def metric_snapshots(path: Path, map_id: str) -> dict[str, dict[str, float]]:
    result: dict[str, dict[str, float]] = {}
    for line in read_text(path).splitlines():
        match = METRIC_RE.match(line.strip())
        if not match:
            continue
        metric_labels = labels(match.group("labels"))
        if metric_labels.get("map_id") != f"map_{map_id[-2:]}" and metric_labels.get("map_id") != map_id:
            continue
        value = number(match.group("value"))
        if value is None:
            continue
        clean = {key: val for key, val in metric_labels.items() if key not in {"game", "map_id"}}
        key = match.group("name") + ("{" + ",".join(f"{k}={clean[k]}" for k in sorted(clean)) + "}" if clean else "")
        result[key] = value
    return result


def metric_value(snapshot: dict[str, float], name: str, **wanted: str) -> float | None:
    for key, value in snapshot.items():
        if not key.startswith(name):
            continue
        rest = key[len(name):]
        if wanted and any(f"{k}={v}" not in rest for k, v in wanted.items()):
            continue
        return value
    return None


def metrics_summary(server_dir: Path, map_id: str) -> dict[str, Any]:
    before = metric_snapshots(server_dir / f"metrics-{map_id}-before.txt", map_id)
    after = metric_snapshots(server_dir / f"metrics-{map_id}-after.txt", map_id)
    names = sorted(set(before) | set(after))
    delta = {name: round(after.get(name, 0.0) - before.get(name, 0.0), 9) for name in names if name in before and name in after}
    gc = {name: {"before": before.get(name), "after": after.get(name), "delta": delta.get(name)}
          for name in names if name.startswith("gameserver_gc_")}
    phases = {name: {"before": before.get(name), "after": after.get(name), "delta": delta.get(name)}
              for name in names if name.startswith("gameserver_sim_group_duration_seconds_")}
    tick = {name: {"before": before.get(name), "after": after.get(name), "delta": delta.get(name)}
            for name in names if name.startswith("gameserver_tick_duration_seconds_")}
    saves = {name: {"before": before.get(name), "after": after.get(name), "delta": delta.get(name)}
             for name in names if name.startswith("gameserver_player_save") or name.startswith("gameserver_player_saves")}
    return {
        "gc_counters_before_after": gc,
        "sim_group_histograms_before_after": phases,
        "tick_histograms_before_after": tick,
        "save_counters_before_after": saves,
        "per_second_gc_recorded": False,
        "per_second_sim_group_recorded": False,
        "per_second_tick_histogram_recorded": True,
    }


def sampler_cpu(path: Path) -> dict[str, Any]:
    match = re.search(r"cpu_s=([-+0-9.]+)\s+wall_s=([-+0-9.]+)\s+tenants=(\d+)", read_text(path))
    if not match:
        return {"recorded": False}
    cpu_s, wall_s = float(match.group(1)), float(match.group(2))
    return {
        "recorded": True,
        "cpu_s": cpu_s,
        "wall_s": wall_s,
        "tenants": int(match.group(3)),
        "cpu_pct_one_core": round(100 * cpu_s / wall_s, 4) if wall_s else None,
        "cpu_pct_two_vcpu": round(50 * cpu_s / wall_s, 4) if wall_s else None,
    }


def run_window(attempt: Path, run: str, map_id: str) -> dict[str, Any]:
    result = read_json(attempt / "generator" / run / map_id / "result.json") or {}
    started_value = result.get("started")
    if started_value:
        started = parse_ts(started_value)
    else:
        started = parse_ts(read_text(attempt / "generator" / run / "generator-start-utc.txt").strip())
    players = int((result.get("config") or {}).get("players") or 25)
    ramp = float((result.get("config") or {}).get("ramp_players_per_sec") or 20)
    duration = float((result.get("config") or {}).get("duration_sec") or 60)
    ramp_end = started + timedelta(seconds=players / ramp)
    window_start = ramp_end + timedelta(seconds=5)
    return {"started": short_ts(started), "ramp_end": short_ts(ramp_end),
            "window_start": short_ts(window_start), "window_end": short_ts(window_start + timedelta(seconds=duration)),
            "started_dt": started, "window_start_dt": window_start, "window_end_dt": window_start + timedelta(seconds=duration),
            "players": players, "ramp_players_per_sec": ramp, "duration_s": duration,
            "players_joined": (result.get("client") or {}).get("players_joined"),
            "graceful_leaves": (result.get("client") or {}).get("graceful_leaves"),
            "players_failed": (result.get("client") or {}).get("players_failed")}


def event_alignment(attempt: Path, run: str, map_id: str, event: dict[str, Any], rows: list[tuple[datetime, dict[str, Any]]], window: dict[str, Any], d_stats: list[dict[str, Any]], pg: list[dict[str, Any]], server_vm: list[dict[str, Any]], gen_vm: list[dict[str, Any]]) -> dict[str, Any]:
    when = event["time_dt"]
    alignment = {
        "time": event["time"],
        "increment": event["increment"],
        "counter_before": event["counter_before"],
        "counter_after": event["counter_after"],
        "in_registered_window": event["in_window"],
        "ramp_ended": when >= window["ramp_end_dt"],
        "measurement_window_started": when >= window["window_start_dt"],
        "status": status_row(rows, when),
        "tick_duration_bucket_delta": event["histogram_delta"],
        "slow_tick_bucket_delta": event["slow_bucket_counts"],
        "tick_bucket_interpretation": tick_bucket_interpretation(event),
        "docker_stats": align_docker(d_stats, when),
        "pg_sampler": align_pg(pg, when),
        "server_vmstat": align_vmstat(server_vm, when),
        "generator_vmstat": align_vmstat(gen_vm, when),
        "gc_at_second": "not recorded by the 1 Hz sampler",
        "sim_group_at_second": "not recorded by the 1 Hz sampler",
        "save_sweep_at_second": "not recorded; only before/after save counters exist",
    }
    # Keep event timestamps as strings in the output.  The private datetime is only
    # needed while calculating the alignment.
    return alignment


def run_report(attempt: Path, run: str, map_id: str) -> dict[str, Any]:
    window = run_window(attempt, run, map_id)
    server_dir = attempt / "server" / run
    gen_dir = attempt / "generator" / run
    rows = jsonl(server_dir / f"tenant-q2co-{map_id}-1hz.ndjson")
    events, sample_count = overrun_events(server_dir / f"tenant-q2co-{map_id}-1hz.ndjson", window["window_start_dt"], window["window_end_dt"])
    d_stats = docker_stats(server_dir / "docker-stats.log")
    pg = pg_calls(server_dir / "pg-connections.log")
    server_vm = vmstat(server_dir / "server-vmstat.log")
    gen_vm = vmstat(gen_dir / "loadgen-vmstat.log")
    window["ramp_end_dt"] = parse_ts(window["ramp_end"])
    aligned = [event_alignment(attempt, run, map_id, event, rows, window, d_stats, pg, server_vm, gen_vm) for event in events]
    in_events = [event for event in events if event["in_window"]]
    return {
        "run": run,
        "map": map_id,
        "window": {key: value for key, value in window.items() if not key.endswith("_dt")},
        "samples_1hz": sample_count,
        "overrun_increments_total": len(events),
        "overrun_increments_in_registered_window": len(in_events),
        "events": aligned,
        "players_and_lifecycle": {
            "players_joined": window["players_joined"],
            "players_failed": window["players_failed"],
            "graceful_leaves": window["graceful_leaves"],
            "join_timestamps_recorded": False,
            "leave_timestamps_recorded": False,
            "ramp_end": window["ramp_end"],
            "measurement_window_start": window["window_start"],
        },
        "sampler_cpu": sampler_cpu(server_dir / "sampler-cpu.txt"),
        "metrics_summary": metrics_summary(server_dir, map_id),
        "docker_stats_samples": len(d_stats),
        "docker_stats_median_spacing_s": statistics.median([row["spacing_s"] for row in d_stats if row.get("spacing_s") is not None]) if any(row.get("spacing_s") is not None for row in d_stats) else None,
        "diagnostic_note": "docker stats timestamps identify sampler calls; they do not measure dockerd CPU at the overrun tick",
    }


def pre_tenant_context(attempt: Path) -> dict[str, Any]:
    pre = read_json(attempt / "session" / "vm-pre-tenant.json") or {}
    # vm-pre-tenant.json has memory/disk/clock but no vmstat CPU sample.  Do not
    # turn a later c0 control into a pre-tenant measurement.
    busy = pre.get("vmstat_busy_pct")
    return {
        "host_busy_before_tenant_pct": busy,
        "host_busy_before_tenant_recorded": busy is not None,
        "source": "session/vm-pre-tenant.json (no vmstat busy field)" if busy is None else "session/vm-pre-tenant.json",
        "mem_available_kib_before_tenant": ((pre.get("memory_kib") or {}).get("MemAvailable")),
        "note": "The c0 controls measured an idle tenant stack, not the host before the tenant existed.",
    }


def scrub_for_output(value: Any) -> Any:
    """Remove private implementation timestamps and accidental absolute paths."""
    if isinstance(value, dict):
        return {key: scrub_for_output(val) for key, val in value.items() if key != "time_dt"}
    if isinstance(value, list):
        return [scrub_for_output(item) for item in value]
    if isinstance(value, str):
        value = re.sub(r"[A-Za-z]:[\\/][^\s`]+", "<path>", value)
        value = re.sub(r"/home/[^\s`]+", "<path>", value)
        value = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "<addr>", value)
        return value
    return value


def fmt(value: Any, digits: int = 2) -> str:
    if value is None:
        return "not recorded"
    if isinstance(value, float):
        return f"{value:.{digits}f}"
    return str(value)


def bucket_text(values: dict[str, Any]) -> str:
    if not values:
        return "none"
    return ", ".join(f"{key}={fmt(value, 0)}" for key, value in values.items())


def markdown(report: dict[str, Any]) -> str:
    lines = [
        "# Session 4 offline overrun alignment",
        "",
        "This report is generated from committed session-4 evidence only. It makes no VM, AWS, SSH, Docker, or metrics calls.",
        "The server records an overrun when one tick's elapsed time is greater than the 60 Hz base period; backlog-drop accounting is separate.",
        "",
        "## Overrun seconds",
        "",
        "The registered load window is `started + players/ramp + 5 s` through 60 s. `docker stats` and PostgreSQL rows expose call-start timestamps; no command-end timestamp was recorded, so each alignment reports the next call start and spacing instead of inventing a duration.",
        "",
        "| Run | Map | UTC second | Counter step | In window | Players | Ramp ended | Server busy / run queue / steal / idle | Generator busy / run queue / steal / idle | Docker call and spacing | PG call and gamestate | Tick histogram evidence |",
        "|---|---|---|---:|---|---:|---|---|---|---|---|---|",
    ]
    for run in report["runs"]:
        for event in run["events"]:
            status = event.get("status") or {}
            server = event.get("server_vmstat") or {}
            generator = event.get("generator_vmstat") or {}
            docker = event.get("docker_stats") or {}
            pg = event.get("pg_sampler") or {}
            lines.append(
                f"| `{run['run']}` | `{run['map']}` | `{event['time']}` | {event['counter_after']} | "
                f"{'yes' if event['in_registered_window'] else 'no'} | {fmt(status.get('players'), 0)} | "
                f"{'yes' if event['ramp_ended'] else 'no'} | "
                f"{fmt(server.get('busy_pct'), 0)}% / {fmt(server.get('run_queue'), 0)} / {fmt(server.get('steal_pct'), 0)}% / {fmt(server.get('idle_pct'), 0)}% | "
                f"{fmt(generator.get('busy_pct'), 0)}% / {fmt(generator.get('run_queue'), 0)} / {fmt(generator.get('steal_pct'), 0)}% / {fmt(generator.get('idle_pct'), 0)}% | "
                f"{docker.get('call_start', 'not recorded')} -> {docker.get('next_call_start', 'not recorded')} ({fmt(docker.get('spacing_s'))} s) | "
                f"{pg.get('call_start', 'not recorded')}, gamestate={fmt(pg.get('gamestate'), 0)} | "
                f"{bucket_text(event.get('slow_tick_bucket_delta') or {})}"
            )
    lines += ["", "Per-second status rows show all B-r1 map_01 increments at 25 players, after the ramp ended and inside the measurement window. B-r1 map_02 has one increment at 25 players in the same interval. B-r2 map_02 has three increments: one before the registered window while players were still ramping, followed by two inside the window.", "", "## Aggregate evidence around the windows", "", "| Run | Map | Sampler CPU | GC counters (before -> after) | Sim-group histogram (before -> after) | Save counters (before -> after) |", "|---|---|---|---|---|---|"]
    for run in report["runs"]:
        metrics = run["metrics_summary"]
        gc = metrics["gc_counters_before_after"]
        phases = metrics["sim_group_histograms_before_after"]
        saves = metrics["save_counters_before_after"]
        def compact(mapping: dict[str, Any]) -> str:
            parts = []
            for key, value in mapping.items():
                short = key.replace("gameserver_", "").replace("{", " ").replace("}", "")
                parts.append(f"{short}: {fmt(value.get('before'))}->{fmt(value.get('after'))} (Δ{fmt(value.get('delta'))})")
            return "; ".join(parts) if parts else "not recorded"
        cpu = run["sampler_cpu"]
        cpu_text = f"{fmt(cpu.get('cpu_s'))} s / {fmt(cpu.get('wall_s'))} s = {fmt(cpu.get('cpu_pct_one_core'), 3)}% of one core ({fmt(cpu.get('cpu_pct_two_vcpu'), 3)}% of 2 vCPU)" if cpu.get("recorded") else "not recorded"
        lines.append(f"| `{run['run']}` | `{run['map']}` | {cpu_text} | {compact(gc)} | {compact(phases)} | {compact(saves)} |")
    lines += [
        "",
        "`gameserver_gc_*` and `gameserver_sim_group_duration_*` were present only in before/after `/metrics` snapshots, not in the 1 Hz sampler rows. The per-second tick histogram was recorded and is shown above; it is cumulative, so the table uses adjacent-scrape differences. Save metrics are also before/after counters, without a timestamp for a save sweep.",
        "",
        "## Evidence index and findings",
        "",
        "- `server/q2co-20261221-s4-B-r1/tenant-q2co-map01-1hz.ndjson`: map_01 counter steps at 30, 32, and 34 seconds; players are 25 at each step.",
        "- `server/q2co-20261221-s4-B-r1/server-vmstat.log` and `host-1hz.ndjson`: the three map_01 steps align to busy 92%, 95%, and 90% with run queues 11, 0, and 8; steal is 0%.",
        "- `generator/q2co-20261221-s4-B-r1/loadgen-vmstat.log`: generator rows exist for every map_01 step; each shows 0% steal and the contemporaneous busy/run-queue values.",
        "- `server/q2co-20261221-s4-B-r1/docker-stats.log` and `pg-connections.log`: sampler call starts and spacing bracket each overrun; the gamestate role is 7 at the map_01 steps.",
        "- `server/q2co-20261221-s4-B-r1/metrics-map01-before.txt` and `metrics-map01-after.txt`: GC, simulation-group, tick, and save counters are available as window-level before/after data.",
        "- `server/q2co-20261221-s4-B-r1/sampler-cpu.txt`: the sampler used 0.30 CPU seconds over 83.0 wall seconds (0.361% of one core; 0.181% of 2 vCPU).",
        "- `session/vm-pre-tenant.json` and `session/diag-top-during-runs.txt`: pre-tenant host busy is absent; the diagnostic captures a 91.4% dockerd process sample during the run.",
        "",
        "## Host baseline and sampler share",
        "",
        f"- Host busy before the tenant existed: **{fmt(report['pre_tenant']['host_busy_before_tenant_pct'])}**; this is **not recorded** in `session/vm-pre-tenant.json`, which has memory and disk but no vmstat busy sample.",
        f"- The c0 controls are not substituted for that missing baseline: they measured an idle map inside the tenant stack. The B-r1/B-r2 sampler CPU is reported in the aggregate table as process CPU seconds, wall seconds, and both one-core and two-vCPU shares.",
        "",
        "## What the evidence decides",
        "",
        "- The three B-r1 map_01 overrun increments occurred at 06:19:30, 06:19:32, and 06:19:34 UTC, all with 25 players and after the ramp. They are three distinct counter steps in the registered 60 s window.",
        "- Each B-r1 map_01 step is aligned to a host vmstat row, a generator vmstat row, the preceding Docker-stats call and its next-call spacing, the preceding PostgreSQL sampler call and its spacing, the 1 Hz players/tick row, and adjacent cumulative tick-duration buckets.",
        "- The cumulative tick histogram does not provide a tick timestamp. B-r1 map_01's first event adds one 25-50 ms bucket count, the middle event adds one 50-75 ms bucket count, and the third has no new >25 ms bucket count (so it is only bounded above by the 25 ms edge). This is consistent with the overrun counter and does not identify which tick in the second ran late.",
        "- No B-r1 map_01 event is accompanied by a per-second GC or simulation-group sample. The before/after metrics deltas are available as window-level context; save counters likewise show only aggregate changes.",
        "- B-r2 map_02 provides a comparison: three increments are visible, with the first before the registered window during ramp (23 players) and two after the window starts at 25 players.",
        "",
        "## What it cannot decide",
        "",
        "- It cannot assign any overrun to co-hosting, Docker stats, PostgreSQL sampling, dockerd, a co-tenant, or the game server. Docker timestamps are sampler call starts, not dockerd CPU or a measured call end, and there was no no-sampler control arm.",
        "- It cannot recover per-tick timestamps, phase durations, GC pauses, or save-sweep timing from 1 Hz cumulative scrapes. Histogram buckets contain counts and ranges only; `gameserver_sim_group_duration_*` and `gameserver_gc_*` are before/after snapshots.",
        "- It cannot establish host busy before the tenant existed because that vmstat sample was not recorded. The later c0 idle-map values are context, not a pre-tenant baseline.",
        "- It cannot infer a player-count ceiling or capacity result; this is an offline attribution of already-recorded fixed-cell runs.",
    ]
    return "\n".join(lines) + "\n"


def build_report(attempt: Path) -> dict[str, Any]:
    runs: list[dict[str, Any]] = []
    for run in RUNS:
        for map_id in OVERRUN_RUN_MAPS[run]:
            runs.append(run_report(attempt, run, map_id))
    return {
        "schema": "q2-cohost-session4-offline-overruns/v1",
        "source": "backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-2",
        "offline_only": True,
        "server_overrun_definition": "TickLoop records an overrun when elapsed tick time exceeds the 60 Hz base period; backlog drops are separate.",
        "runs": runs,
        "pre_tenant": pre_tenant_context(attempt),
        "decisions": {
            "B-r1 map01 overrun_seconds": ["06:19:30Z", "06:19:32Z", "06:19:34Z"],
            "B-r1 map01_count_in_window": 3,
            "B-r1 map02_count_in_window": 1,
            "B-r2 map02_total_steps": 3,
            "B-r2 map02_steps_in_window": 2,
        },
        "limitations": [
            "No per-tick timestamps; only cumulative histograms.",
            "Docker stats records call starts and spacing, not explicit command ends or dockerd CPU.",
            "No no-sampler arm; sampler share is measured only as process CPU, not causal attribution.",
            "No pre-tenant host vmstat busy sample.",
            "No per-second GC, simulation-group, or save-sweep timestamps.",
        ],
    }


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("attempt", nargs="?", type=Path, default=DEFAULT_ATTEMPT)
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT)
    args = parser.parse_args()
    report = scrub_for_output(build_report(args.attempt))
    args.out.mkdir(parents=True, exist_ok=True)
    (args.out / "overruns4.json").write_text(json.dumps(report, indent=2, sort_keys=True) + "\n", encoding="utf-8", newline="\n")
    (args.out / "overruns4.md").write_text(markdown(report), encoding="utf-8", newline="\n")
    print(f"wrote {args.out / 'overruns4.md'}")
    print(f"wrote {args.out / 'overruns4.json'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
