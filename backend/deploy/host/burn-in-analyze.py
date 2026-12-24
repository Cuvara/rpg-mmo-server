#!/usr/bin/env python3
"""Offline burn-in verdicts. No network access or external commands.

Use --json to emit the same report as JSON instead of Markdown. Snapshot times
are inclusive at both boundaries; expected coverage includes the starting sample.
Malformed snapshot lines are counted and excluded, never echoed to the output.
Malformed container entries are counted and excluded without losing the snapshot.
Use --cut for an owner-decided shortened window within the pre-registered dates.
An open window measures backup and coverage gaps only through the latest snapshot.
A deploy run longer than --max-deploy-run-hours (default 6) gives no R2 planned
window and is listed in information.rejected_deploy_runs.
"""

import argparse
from collections import Counter
from datetime import datetime, timedelta, timezone
import json
import math
from pathlib import Path
import re
import sys


UTC = timezone.utc
HOUR = timedelta(hours=1)
DEFAULT_MAX_DEPLOY_RUN_HOURS = 6.0


def timestamp(value):
    result = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if result.tzinfo is None or result.utcoffset() != timedelta(0):
        raise ValueError("timestamps must have an explicit UTC offset")
    return result


def iso(value):
    return value.isoformat().replace("+00:00", "Z")


def safe(value):
    """Keep names useful while excluding addresses and Markdown control text."""
    value = re.sub(r"[a-zA-Z][a-zA-Z0-9+.-]*://\S+", "[redacted]", str(value))
    value = re.sub(r"\b(?:\d{1,3}\.){3}\d{1,3}\b", "[redacted]", value)
    value = re.sub(r"\b[0-9a-fA-F]*:[0-9a-fA-F:]+\b", "[redacted]", value)
    return re.sub(r"[^\w .:/+()=-]", "_", value)[:160]


def read_json(path, expected):
    value = json.loads(Path(path).read_text(encoding="utf-8-sig"))
    if not isinstance(value, expected):
        raise ValueError("invalid JSON document type")
    return value


def snapshots(path, start, end):
    rows, malformed, invalid_containers = {}, 0, {}
    with Path(path).open(encoding="utf-8-sig") as stream:
        for line in stream:
            try:
                row = json.loads(line)
                if row.get("schema") != "rpg-burn-in/1":
                    raise ValueError("schema")
                when = timestamp(row["ts"])
                if not isinstance(row.get("host"), dict):
                    raise ValueError("host")
                if not isinstance(row.get("containers"), list) or not isinstance(row.get("timers"), list):
                    raise ValueError("array")
                if not all(isinstance(item, dict) for item in row["timers"]):
                    raise ValueError("timer")
                if not isinstance(row.get("probes"), dict) or not isinstance(row.get("collector"), dict):
                    raise ValueError("object")
                valid_containers, invalid = [], 0
                for container in row["containers"]:
                    try:
                        if not isinstance(container, dict):
                            raise ValueError("container")
                        for key in ("name", "id"):
                            if not isinstance(container.get(key), str):
                                raise ValueError("container")
                        for key in ("project", "started_at"):
                            if container.get(key) is not None and not isinstance(container[key], str):
                                raise ValueError("container")
                        if type(container.get("restart_count")) is not int:
                            raise ValueError("restart count")
                    except ValueError:
                        invalid += 1
                        continue
                    valid_containers.append(dict(container, project=container.get("project"),
                                                 started_at=container.get("started_at")))
                if start <= when <= end:
                    row["containers"] = valid_containers
                    rows[when] = row
                    invalid_containers[when] = invalid
            except (ValueError, KeyError, TypeError, AttributeError):
                malformed += 1
    return sorted(rows.items()), malformed, sum(invalid_containers.values())


def analyze(args, now=None):
    start, end = timestamp(args.start), timestamp(args.end)
    if start >= end or args.deploy_grace_min < 0:
        raise ValueError("invalid window or deploy grace")
    cut = timestamp(args.cut) if getattr(args, "cut", None) else None
    if cut is not None and not start + 24 * HOUR <= cut <= end:
        raise ValueError("invalid cut")
    window_end = cut if cut is not None else end
    now = now or datetime.now(UTC)
    window_open = now < window_end
    rows, malformed, invalid_containers = snapshots(args.log, start, window_end)
    observed_until = (rows[-1][0] if rows else start) if window_open else window_end
    smoke = read_json(args.smoke_runs, list)
    deploys = read_json(args.deploy_runs, list)
    projects = set(filter(None, (p.strip() for p in args.projects.split(","))))
    if not projects:
        raise ValueError("at least one project is required")
    planned, rejected_planned = [], []
    if args.planned:
        for line in Path(args.planned).read_text(encoding="utf-8-sig").splitlines():
            if not line.strip() or line.startswith("#"):
                continue
            fields = line.split("\t")
            if fields[0] == "start_iso":
                continue
            if len(fields) != 4:
                raise ValueError("planned TSV requires four columns")
            lo, hi = map(timestamp, fields[:2])
            if hi < lo:
                raise ValueError("reversed planned window")
            if hi - lo > 2 * HOUR:
                rejected_planned.append({"start": iso(lo), "end": iso(hi), "reason": "exceeds_2h"})
                continue
            planned.append((lo, hi))
    max_run = getattr(args, "max_deploy_run_hours", DEFAULT_MAX_DEPLOY_RUN_HOURS)
    if not (math.isfinite(max_run) and max_run > 0):
        raise ValueError("invalid maximum deploy run length")
    deploy_windows, deploy_info, rejected_deploys = [], [], []
    for run in deploys:
        lo, hi = timestamp(run["createdAt"]), timestamp(run["updatedAt"])
        if hi < lo:
            raise ValueError("reversed deploy window")
        end_with_grace = hi + timedelta(minutes=args.deploy_grace_min)
        if not (lo <= window_end and end_with_grace >= start):
            continue
        # GitHub moves updatedAt when it expires logs or artifacts, so a long
        # span is not a deploy window; accepting it would plan every event in it.
        if hi - lo > max_run * HOUR:
            rejected_deploys.append({"id": safe(run["databaseId"]), "start": iso(lo), "end": iso(hi),
                                     "reason": "exceeds_max_run"})
            continue
        deploy_windows.append((lo, end_with_grace))
        deploy_info.append({"id": safe(run["databaseId"]), "start": iso(lo), "end_with_grace": iso(end_with_grace)})

    rules = []

    def rule(code, label, verdict, evidence):
        rules.append({"rule": code, "label": label, "verdict": verdict, "evidence": evidence})

    scheduled, bad, pending, seen_runs = [], [], [], set()
    for run in smoke:
        if run.get("event") != "schedule" or not start <= timestamp(run["createdAt"]) <= window_end:
            continue
        run_id = str(run["databaseId"])
        if run_id in seen_runs:
            continue
        seen_runs.add(run_id)
        scheduled.append(run)
        if not run.get("conclusion"):
            pending.append(safe(run["databaseId"]))
            continue
        steps = [step for job in run.get("jobs", []) for step in job.get("steps", [])
                 if "smoke" in step.get("name", "").lower()
                 and "check configuration" not in step.get("name", "").lower()]
        if run.get("conclusion") != "success" or not steps or any(
            step.get("conclusion") != "success" for step in steps
        ):
            bad.append(safe(run["databaseId"]))
    # The pre-registered seven runs equal floor(168 h / 24 h); scale only for --cut.
    required = math.floor((window_end - start) / (24 * HOUR)) if cut is not None else 7
    verdict = ("FAIL" if bad else "INCOMPLETE" if pending else "PASS" if len(scheduled) >= required
               else "INCOMPLETE" if window_open else "FAIL")
    rule("R1", "Nightly smoke", verdict,
         {"scheduled_runs": len(scheduled), "required": required, "window_end": iso(window_end), "failed_or_unexecuted_run_ids": bad,
          "in_progress_run_ids": pending})

    events, previous, previous_containers, last_seen = [], None, None, {}
    missing_container_rows, preexisting_oom_names = 0, []

    def event(kind, name, lo, hi, scoped=True, host=False, oom=False):
        windows = planned + ([] if host else deploy_windows)
        # Event uncertainty interval is (lo, hi], not [lo, hi].
        is_planned = not oom and any(a <= hi and b > lo for a, b in windows)
        events.append({"kind": kind, "name": safe(name), "from": iso(lo), "to": iso(hi),
                       "scope": "in" if scoped else "out", "classification": "PLANNED" if is_planned else "UNPLANNED"})

    for when, row in rows:
        if previous:
            prev_ts, prev_row = previous
            if (row["host"].get("boot_id") and prev_row["host"].get("boot_id")
                    and row["host"]["boot_id"] != prev_row["host"]["boot_id"]):
                event("host_reboot", "host", prev_ts, when, host=True)
        previous = (when, row)
        collector_errors = row["collector"].get("errors", [])
        if isinstance(collector_errors, list) and any(
            code in collector_errors for code in ("docker_ps", "docker_inspect")
        ):
            # Missing/partial Docker data is not evidence of container removal.
            missing_container_rows += 1
            continue
        current = {c["name"]: c for c in row["containers"]}
        if previous_containers:
            prev_ts, old = previous_containers
            # Sorted: set order follows string hash randomisation, so the
            # unsorted output differed between runs on the same input.
            for name in sorted(old.keys() - current.keys()):
                event("disappeared", name, prev_ts, when, old[name]["project"] in projects)
            for name, container in current.items():
                scoped = container["project"] in projects
                prior = old.get(name)
                if prior is None:
                    event("reappeared" if name in last_seen else "appeared", name, prev_ts, when, scoped)
                    prior = last_seen.get(name)
                if prior:
                    if container["id"] != prior["id"]:
                        event("recreate", name, prev_ts, when, scoped)
                    elif container["restart_count"] > prior["restart_count"]:
                        event("restart_policy", name, prev_ts, when, scoped)
                    elif container["started_at"] != prior["started_at"]:
                        event("manual_start", name, prev_ts, when, scoped)
        for name, container in current.items():
            prior = last_seen.get(name)
            if container.get("oom_killed") is True:
                if prior and (prior.get("oom_killed") is not True
                              or container.get("finished_at") != prior.get("finished_at")):
                    event("oom", name, previous_containers[0], when,
                          container["project"] in projects, oom=True)
                elif previous_containers is None:
                    preexisting_oom_names.append(safe(name))
        last_seen.update(current)
        previous_containers = (when, current)
    unplanned = [e for e in events if e["scope"] == "in" and e["classification"] == "UNPLANNED"]
    rule("R2", "Zero unplanned restarts", "FAIL" if unplanned else "PASS" if previous_containers else "INCOMPLETE",
         {"unplanned_events": len(unplanned), "planned_events": sum(e["scope"] == "in" and e["classification"] == "PLANNED" for e in events)})

    expected = math.floor((window_end - start) / HOUR) + 1
    # Distinct hourly slots prevent duplicate/bursty samples hiding missing hours.
    slots = {math.floor((when - start) / HOUR) for when, _ in rows}
    coverage = min(100.0, len(slots) / expected * 100)
    boundaries = [start] + [when for when, _ in rows] + [observed_until]
    gaps = [{"from": iso(a), "to": iso(b), "hours": (b-a)/HOUR}
            for a, b in zip(boundaries, boundaries[1:]) if b-a > 2*HOUR]
    rule("R3", "Hourly coverage", "PASS" if coverage >= 95 else "INCOMPLETE",
         {"expected": expected, "found": len(rows), "hourly_slots": len(slots), "coverage_pct": round(coverage, 3),
          "gaps_over_2h": gaps, "malformed_lines": malformed})

    completions, failures = set(), set()
    for _, row in rows:
        for timer in row["timers"]:
            if timer.get("unit") != "rpg-offsite-backup.service":
                continue
            if timer.get("last_exit_ts"):
                when = timestamp(timer["last_exit_ts"])
                if start <= when <= window_end:
                    if timer.get("result") == "success":
                        completions.add(when)
                    else:
                        failures.add(iso(when))
    points = [start] + sorted(completions) + [observed_until]
    max_hours = max((b-a)/HOUR for a, b in zip(points, points[1:]))
    backup_evidence = {"successful_completions": len(completions), "max_interval_hours": max_hours,
                       "failure_times": sorted(failures)}
    if window_open:
        backup_evidence.update(window_open=True, observed_until=iso(observed_until))
    rule("R4", "Backup interval <= 26 h", "FAIL" if max_hours > 26 else
         "PASS" if completions and not window_open else "INCOMPLETE", backup_evidence)

    if args.spotcheck:
        spot = read_json(args.spotcheck, dict)
        when, finished = timestamp(spot["started_at"]), timestamp(spot["finished_at"])
        valid = (spot.get("result") == "PASS" and start + 48*HOUR <= when <= start + 120*HOUR
                 and when <= finished <= window_end)
        rule("R5", "Restore spot-check on day 3-5", "PASS" if valid else "FAIL",
             {"result": "PASS" if spot.get("result") == "PASS" else "FAIL", "started_at": iso(when), "finished_at": iso(finished)})
    else:
        rule("R5", "Restore spot-check on day 3-5", "INCOMPLETE", {"spotcheck": "missing"})

    disk, memory, alerts, errors, health_fail = [], [], {}, Counter(), 0
    for when, row in rows:
        for key, values in (("disk_root_pct", disk), ("mem_avail_pct", memory)):
            value = row["host"].get(key)
            if isinstance(value, (float, int)) and math.isfinite(value):
                values.append(value)
        probes = row["probes"]
        health = probes.get("nakama_health")
        if health is not None and health not in (True, "ok", "OK", "healthy", "success", 200, "skipped", "unknown"):
            health_fail += 1
        for name in (probes.get("prometheus", {}) or {}).get("alerts_firing_names") or []:
            label = safe(name)
            alerts.setdefault(label, {"first": iso(when)})["last"] = iso(when)
        # Raw error text can contain URLs, environment values or other secrets.
        collector_errors = row["collector"].get("errors", [])
        if isinstance(collector_errors, list):
            errors["total"] += len(collector_errors)
        elif isinstance(collector_errors, int):
            errors["total"] += collector_errors
    overall = "FAIL" if any(r["verdict"] == "FAIL" for r in rules) else "PASS" if all(r["verdict"] == "PASS" for r in rules) else "INCOMPLETE"
    return {"overall": overall, "start": iso(start), "end": iso(end),
            "window": {"analysis_end": iso(window_end), "cut": iso(cut) if cut is not None else None,
                       "shortened": window_end < end, "hours_covered": float((window_end-start)/HOUR),
                       "planned_hours": float((end-start)/HOUR)},
            "rules": rules, "events": events,
            "information": {"max_disk_root_pct": max(disk, default=None), "min_mem_avail_pct": min(memory, default=None),
                            "firing_alerts": alerts, "nakama_health_fail_count": health_fail,
                            "collector_error_count": errors["total"], "deploy_runs": deploy_info,
                            "rejected_deploy_runs": rejected_deploys,
                            "invalid_container_entries": invalid_containers,
                            "rejected_planned_windows": rejected_planned,
                            "missing_container_rows": missing_container_rows,
                            "preexisting_oom_names": preexisting_oom_names}}


def markdown(report):
    window = report["window"]
    lines = [f'Window: {report["start"]} .. {window["analysis_end"]} '
             f'({window["hours_covered"]} h of {window["planned_hours"]} h pre-registered)']
    if window["shortened"]:
        lines.append("SHORTENED by --cut (owner decision): this is not the pre-registered 7-day result.")
    lines.extend(["", "| Rule | Verdict | Evidence |", "| --- | --- | --- |"])
    for rule in report["rules"]:
        lines.append(f'| {rule["rule"]} {rule["label"]} | {rule["verdict"]} | {json.dumps(rule["evidence"], sort_keys=True)} |')
    lines.extend(["", f'Overall: {report["overall"]}', "", "Events:"])
    lines.extend("- " + json.dumps(event, sort_keys=True) for event in report["events"])
    if not report["events"]:
        lines.append("- None")
    lines.extend(["", "Information: " + json.dumps(report["information"], sort_keys=True)])
    return "\n".join(lines)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("log", "start", "end", "smoke-runs", "deploy-runs"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--projects", default="rpg-mmo-meta")
    parser.add_argument("--planned")
    parser.add_argument("--spotcheck")
    parser.add_argument("--cut", help="owner-decided analysis end within START + 24 h and END")
    parser.add_argument("--deploy-grace-min", type=int, default=20)
    parser.add_argument("--max-deploy-run-hours", type=float, default=DEFAULT_MAX_DEPLOY_RUN_HOURS,
                        help="deploy runs with updatedAt - createdAt above this give no R2 window "
                             "and are listed as rejected (default 6; must be > 0)")
    parser.add_argument("--json", action="store_true", help="emit a machine-readable JSON report")
    args = parser.parse_args(argv)
    try:
        report = analyze(args)
    except (OSError, ValueError, TypeError, KeyError, AttributeError, OverflowError):
        # Do not echo file contents, addresses, or operator-provided error strings.
        print("Input error: check file readability, JSON structure and UTC timestamps.", file=sys.stderr)
        return 2
    print(json.dumps(report, indent=2, sort_keys=True) if args.json else markdown(report))
    return {"PASS": 0, "FAIL": 1, "INCOMPLETE": 3}[report["overall"]]


if __name__ == "__main__":
    sys.exit(main())
