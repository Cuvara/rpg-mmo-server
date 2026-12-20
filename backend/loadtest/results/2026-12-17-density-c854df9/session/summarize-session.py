#!/usr/bin/env python3
"""Render session-2 tables from retained evidence, without changing the driver."""
import csv
import io
import json
from pathlib import Path
import statistics
import sys

ROOT = Path(__file__).resolve().parents[5]
RESULTS = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "backend/docs/measurements/2026-12-17-tenant-density"))
import analyze as a  # noqa: E402


def median(values):
    values = [v for v in values if v is not None]
    return statistics.median(values) if values else None


def number(value, digits=2):
    return "NOT_MEASURED" if value is None else f"{value:.{digits}f}"


def main():
    runs = a.load_all(RESULTS)
    cells = a.cells(runs)
    stops_path = RESULTS / "session/tenant-start-stops.json"
    stops = json.loads(stops_path.read_text()) if stops_path.exists() else {}
    extra = {(key.split("-")[0], int(key.split("-")[1])): [tuple(s) for s in value]
             for key, value in stops.items()}
    text, summary = a.report(runs, extra)
    details = {"counts": {"runs": len(runs), "valid": sum(r["valid"] for r in runs),
                          "invalid": sum(not r["valid"] for r in runs)}, "cells": {},
               "density": summary["density"], "footprint": summary["footprint"]}
    lines = ["| N | Mode | Valid / excluded | Result | Min headroom (%) | Median available (MiB) | Host busy median (%) | Worst tenant p99: median / max (ms) | Run suffixes (`dens-20261217-`) |",
             "|---|---|---|---|---|---|---|---|---|"]
    for (mode, n), cell in sorted(cells.items(), key=lambda kv: (kv[0][1], kv[0][0])):
        valid = cell["runs"]
        worst = [max((d.get("tick_p99_ms") or 0) for d in r["per_tenant"].values()) for r in valid]
        row = {"pass": cell["pass"], "valid": len(valid), "excluded": len(cell["invalid"]),
               "stop": cell["stop"], "runs": [r["run"] for r in valid],
               "excluded_runs": [r["run"] for r in cell["invalid"]],
               "headroom_min_pct": min((r["host"]["headroom_min_pct"] for r in valid), default=None),
               "available_median_mib": median([r["host"]["avail_med_mib"] for r in valid]),
               "host_busy_median_pct": median([r["server_cpu"]["busy_med"] for r in valid]),
               "generator_busy_median_pct": median([r["gen_cpu"]["busy_med"] for r in valid]),
               "worst_p99_median_ms": median(worst), "worst_p99_max_ms": max(worst, default=None),
               "disk_min_mib": min((r["disk_after_mib"] for r in valid), default=None)}
        details["cells"][f"{mode}-{n}"] = row
        verdict = "PASS" if row["pass"] else ("STOP " + ",".join(sorted({s[0] for s in row["stop"]})) if row["stop"] else "INCOMPLETE")
        suffixes = ", ".join(r["run"].removeprefix("dens-20261217-") for r in valid + cell["invalid"])
        lines.append(f"| {n} | {mode} | {row['valid']} / {row['excluded']} | {verdict} | {number(row['headroom_min_pct'])} | {number(row['available_median_mib'], 0)} | {number(row['host_busy_median_pct'], 1)} | {number(row['worst_p99_median_ms'])} / {number(row['worst_p99_max_ms'])} | {suffixes} |")
    (RESULTS / "cell-results.md").write_text("\n".join(lines) + "\n", encoding="utf-8")

    controls = {mode: [r for r in runs if r.get("mode") == mode and r["valid"]] for mode in ("c0", "c0post")}
    details["controls"] = {}
    for mode, rows in controls.items():
        details["controls"][mode] = {
            "runs": [r["run"] for r in rows], "valid_count": len(rows),
            "available_median_mib": median([r["host"]["avail_med_mib"] for r in rows]),
            "busy_median_pct": median([r["server_cpu"]["busy_med"] for r in rows]),
            "steal_median_pct": median([r["server_cpu"]["st_med"] for r in rows]),
        }
    before, after = details["controls"]["c0"], details["controls"]["c0post"]
    if before["valid_count"] and after["valid_count"]:
        details["control_drift"] = {
            "available_delta_mib": after["available_median_mib"] - before["available_median_mib"],
            "busy_delta_points": after["busy_median_pct"] - before["busy_median_pct"],
            "steal_delta_points": after["steal_median_pct"] - before["steal_median_pct"],
        }
    fp = details["footprint"]["loaded"]["mem_per_tenant_mib"]
    c0 = controls["c0"]
    if c0 and fp and fp > 0:
        total = c0[0]["host"]["mem_total_mib"]
        avail = before["available_median_mib"]
        estimates = a.estimate_shapes(avail, total, fp)
        for est in estimates:
            exposed_total = est["nominal_gib"] * 1024 * total / 4096
            budget = 0.9 * exposed_total - (total - avail) - 524
            est["tenants_with_monitoring_est"] = max(0, int(budget // fp))
        details["memory_only_estimates"] = estimates
    tenant_disks = {}
    for path in sorted((RESULTS / "tenants").iterdir()):
        if not path.is_dir():
            continue
        before = a.disk_avail_mib(a.read(path / "before.txt"))
        after = a.disk_avail_mib(a.read(path / "after.txt"))
        tenant_disks[path.name] = {"before_free_mib": before, "after_free_mib": after,
                                  "drop_mib": before - after if before is not None and after is not None else None}
    details["tenant_disk"] = tenant_disks
    details["tenant_disk_drop_median_mib"] = median([d["drop_mib"] for d in tenant_disks.values()])

    index = io.StringIO()
    fields = ["run", "mode", "n", "valid", "invalid_reasons", "stop_kinds", "window"]
    writer = csv.DictWriter(index, fieldnames=fields, delimiter="\t", lineterminator="\n")
    writer.writeheader()
    for run in runs:
        writer.writerow({k: json.dumps(run.get(k), ensure_ascii=True) if isinstance(run.get(k), (list, dict)) else run.get(k) for k in fields})
    (RESULTS / "run-index.tsv").write_text(index.getvalue(), encoding="utf-8")

    output = io.StringIO()
    fields = ["run", "valid", "tenant", "players", "joined", "failed", "binding", "recv_ratio",
              "tick_p50_ms", "tick_p99_ms", "highest_bucket_ms", "overruns_window", "hz_med",
              "mem_sum_mib", "cpu_sum_pct", "gateway_n", "gateway_fail", "gateway_med_ms", "gateway_p95_ms",
              "nakama_n", "nakama_fail", "nakama_med_ms", "nakama_p95_ms"]
    writer = csv.DictWriter(output, fieldnames=fields, lineterminator="\n")
    writer.writeheader()
    for run in runs:
        for tid, tenant in run.get("per_tenant", {}).items():
            row = {k: tenant.get(k) for k in fields if k in tenant}
            row.update(run=run["run"], valid=run["valid"], tenant=tid)
            for k in ("highest_bucket_ms", "overruns_window"):
                row[k] = (tenant.get("hist") or {}).get(k)
            row["hz_med"] = (tenant.get("status") or {}).get("hz_med")
            for kind in ("gateway", "nakama"):
                probe = run.get("probes", {}).get(tid, {}).get(kind, {})
                for k in ("n", "fail", "med_ms", "p95_ms"):
                    row[f"{kind}_{k}"] = probe.get(k)
            writer.writerow(row)
    (RESULTS / "per-tenant-results.csv").write_text(output.getvalue(), encoding="utf-8")
    (RESULTS / "session/analysis-details.json").write_text(json.dumps(details, indent=1) + "\n", encoding="utf-8")
    print(json.dumps(details, indent=1))


if __name__ == "__main__":
    main()
