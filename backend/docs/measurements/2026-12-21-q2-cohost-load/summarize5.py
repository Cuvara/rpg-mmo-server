#!/usr/bin/env python3
"""Q2 co-host session 5: aggregate analyze5.py rows into the record's run table, control rule (3.4),
drift check, rule table (3.3) and footprint (3.9 item 4).

Usage: summarize5.py <attempt dir>     prints markdown/JSON without modifying evidence
       summarize5.py <attempt dir> --write  writes a new summary5.json (refuses overwrite)

It applies the registered rules mechanically; the record's analysis reads the output and states
the verdict (A3.2: no script states it on its own). `rule_outcome` below is the mechanical reading
of 3.9 item 2 and is labelled as such.
"""
import json
import statistics as st
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import analyze5  # noqa: E402


def med(xs):
    xs = [x for x in xs if x is not None]
    return st.median(xs) if xs else None


def rng(xs):
    xs = [x for x in xs if x is not None]
    return (min(xs), max(xs)) if xs else (None, None)


def f(x, nd=2):
    return "n/a" if x is None else (f"{x:.{nd}f}" if isinstance(x, float) else str(x))


def main(attempt):
    attempt = Path(attempt)
    cd = analyze5.jload(attempt / "session/cd-by-run.json") or {}
    rows = [analyze5.analyze_run(attempt, d.name, cd.get(d.name)) for d in sorted((attempt / "server").iterdir())
            if d.is_dir() and analyze5.spec(d.name) and analyze5.spec(d.name)["arm"] != "smoke"]
    order = analyze5.jload(attempt / "session/controller-result.json") or {}
    seq = [r["run"] for r in order.get("runs", [])]
    rows.sort(key=lambda r: (seq.index(r["run"]) if r["run"] in seq else 999,
                             (r.get("window") or [r["run"]])[0]))
    table = []
    for r in rows:
        for m, pm in r["per_map"].items():
            label = "m01" if m == "map01" else "m02"
            pr = r["processes"].get(label, {})
            t = pm.get("tick") or {}
            table.append({"run": r["run"], "arm": r["arm"], "valid": r["valid"], "map": m, "loaded": pm["loaded"],
                          "p99_ms": t.get("p99_ms"), "p50_ms": t.get("p50_ms"), "mean_ms": t.get("mean_ms"),
                          "highest_bucket_ms": t.get("highest_bucket_ms"), "overruns": t.get("overruns_window"),
                          "ticks": t.get("ticks"), "hz_med": pm.get("hz_med"),
                          "cpu_med": pm.get("cpu_med"), "cpu_max": pm.get("cpu_max"), "mem_max_mib": pm.get("mem_max_mib"),
                          "throttled": pm.get("throttled_periods"), "periods": pm.get("periods"),
                          "kib_s": pr.get("kib_s"), "interval_p99_ms": pr.get("interval_p99_ms"),
                          "max_gap_ms": pr.get("interval_max_ms"), "ratio": pm.get("received_ratio"),
                          "joined": pr.get("joined"), "failed": pr.get("failed"), "sealed": pr.get("sealed"),
                          "verified": pr.get("verified"), "players_peak": pm.get("players_peak"),
                          "entities_med": pm.get("entities_med"), "rules": pm.get("rules"),
                          "host_busy_med": r["server_vmstat"].get("busy_med"), "host_steal_med": r["server_vmstat"].get("st_med"),
                          "gen_busy_med": r["generator_vmstat"].get("busy_med"),
                          "mem_avail_min_mib": (r.get("host") or {}).get("avail_min_mib"),
                          "mem_avail_med_mib": (r.get("host") or {}).get("avail_med_mib"),
                          "headroom_min_pct": r.get("headroom_min_pct_run"),
                          "gamestate_peak": r["pg_peaks"].get("gamestate"), "pg_peaks": r["pg_peaks"],
                          "sqlstate_53300": r["sqlstate_53300"], "tenant_mem_sum_mib": r.get("tenant_mem_sum_mib"),
                          "cgroup_spacing_s": r.get("cgroup_spacing_s"), "sampler_cpu": r.get("sampler_cpu"),
                          "generator_sampler_cpu": r.get("generator_sampler_cpu"), "host_busy_procstat_pct": r.get("host_busy_procstat_pct"),
                          "overrun_alignment": r.get("overrun_alignment"),
                          "disk_free_after_mib": r.get("disk_free_after_mib"),
                          "invalid": r["invalid"], "stops": r["stops"]})

    def vals(arm, m, key, loaded=None):
        return [x[key] for x in table if x["arm"] == arm and x["map"] == m and x["valid"] and x.get(key) is not None
                and (loaded is None or x["loaded"] == loaded)]

    control = {}
    for m, ref_arm, ref_map, note in (("map01", "A", "map01", "same container"),
                                      ("map02", "Ap", "map02", "same container (A')")):
        ref = vals(ref_arm, ref_map, "p99_ms", True)
        if not ref:
            ref_arm, ref_map, note = "A", "map01", "cross-container comparison (A map01; A' not valid or not run)"
            ref = vals("A", "map01", "p99_ms", True)
        b = vals("B", m, "p99_ms", True)
        if ref and b:
            lo, hi = rng(ref)
            thr = (hi - lo) + max(0.5, 0.5 * med(ref))
            diff = med(b) - med(ref)
            control[m] = {"reference": f"{ref_arm} {ref_map}", "note": note, "ref_median": med(ref), "ref_range": [lo, hi],
                          "b_median": med(b), "b_range": list(rng(b)), "difference_ms": diff, "threshold_ms": thr,
                          "co_hosting_effect_counted": diff > thr}
            for key in ("cpu_med", "mem_max_mib", "interval_p99_ms", "host_busy_med", "kib_s"):
                control[m][key] = {"ref_median": med(vals(ref_arm, ref_map, key, True)), "b_median": med(vals("B", m, key, True))}
    c0 = [r for r in rows if r["arm"] == "c0" and r["valid"]]
    ns = [r for r in rows if r["arm"] == "ns" and r["valid"]]
    drift = None
    sampler_share = None
    direct = [{"run": r["run"], "cpu_seconds": sum(p["cpu_seconds"] for p in r.get("sampler_cpu", {}).values() if "cpu_seconds" in p),
               "percent_of_2vCPU": sum(p["percent_of_2vCPU"] for p in r.get("sampler_cpu", {}).values() if "percent_of_2vCPU" in p),
               "processes": r.get("sampler_cpu", {})} for r in rows if r["valid"]]
    if len(c0) == 2 and len(ns) == 2:
        a, b = c0[0], c0[-1]
        pairs = [{"c0": c["run"], "ns": n["run"],
                  "share_points_of_2vCPU": c["server_vmstat"]["busy_med"] - n["server_vmstat"]["busy_med"],
                  "procstat_share_points": (c["host_busy_procstat_pct"] - n["host_busy_procstat_pct"]
                                            if c.get("host_busy_procstat_pct") is not None
                                            and n.get("host_busy_procstat_pct") is not None else None)}
                 for c, n in zip(c0, ns)]
        direct_max = max((r["percent_of_2vCPU"] for r in direct), default=None)
        sampler_share = {"pairs": pairs, "share_points_of_2vCPU": med([p["share_points_of_2vCPU"] for p in pairs]),
                         "bound_points": 3.0, "direct_sampler_cpu": direct, "direct_max_percent_of_2vCPU": direct_max,
                         "ok": all(-3.0 <= p["share_points_of_2vCPU"] <= 3.0 for p in pairs)
                               and direct_max is not None and direct_max <= 3.0}
        drift = {"runs": [a["run"], b["run"]],
                 "mem_avail_med_diff_mib": b["host"]["avail_med_mib"] - a["host"]["avail_med_mib"],
                 "busy_diff_pts": b["server_vmstat"]["busy_med"] - a["server_vmstat"]["busy_med"],
                 "ns_busy_diff_pts": ns[-1]["server_vmstat"]["busy_med"] - ns[0]["server_vmstat"]["busy_med"],
                 "paired_share_diff_pts": pairs[-1]["share_points_of_2vCPU"] - pairs[0]["share_points_of_2vCPU"],
                 "steal_diff_pts": b["server_vmstat"]["st_med"] - a["server_vmstat"]["st_med"]}
        drift["ok"] = (abs(drift["mem_avail_med_diff_mib"]) <= 150 and abs(drift["ns_busy_diff_pts"]) <= 5
                       and abs(drift["paired_share_diff_pts"]) <= 2 and abs(drift["steal_diff_pts"]) <= 1)
    # Pre-tenant host busy is context for the expected idle busy (section 11.2), never a gate.
    from datetime import datetime, timezone
    pre_rows = analyze5.vmstat_points(attempt / "session/pre-tenant-server-vmstat.log",
                                      datetime(2000, 1, 1, tzinfo=timezone.utc), datetime(2100, 1, 1, tzinfo=timezone.utc))[1:]
    pre_tenant = {"n": len(pre_rows), "busy_med": med([r["busy"] for r in pre_rows]),
                  "steal_med": med([r["steal"] for r in pre_rows])}
    valid_a = [x for x in table if x["arm"] == "A" and x["map"] == "map01" and x["valid"]]
    valid_b = [x for x in table if x["arm"] == "B" and x["valid"]]
    stops = [s for r in rows for s in r["stops"]]
    ab_stops = [s for r in rows if r["arm"] in ("A", "B") for s in r["stops"]]
    b_fail = [(x["run"], x["map"], k) for x in valid_b for k, v in (x["rules"] or {}).items() if not v]
    a_fail = [(x["run"], k) for x in valid_a for k, v in (x["rules"] or {}).items() if not v]
    n_b_runs = len({x["run"] for x in valid_b if len([y for y in valid_b if y["run"] == x["run"]]) == 2})
    comparison_valid = (len(valid_a) >= 3 and not a_fail and drift is not None and drift["ok"]
                        and sampler_share is not None and sampler_share["ok"])
    if ab_stops or b_fail:
        mech = "FAIL"
    elif n_b_runs >= 3 and comparison_valid and not stops and order.get("controller") == "RAN" and not order.get("cleanup_errors"):
        mech = "PASS"
    else:
        mech = "INCONCLUSIVE"
    for result in control.values():
        result["difference_exceeds_threshold"] = result["co_hosting_effect_counted"]
        result["comparison_valid"] = comparison_valid
        result["co_hosting_effect_counted"] = comparison_valid and result["difference_exceeds_threshold"]
    summary = {"attempt": attempt.name, "runs": [{k: r[k] for k in ("run", "arm", "valid", "invalid", "stops", "window")} for r in rows],
               "table": table, "control": control, "drift": drift, "valid_A_runs": len(valid_a), "valid_B_runs": n_b_runs,
               "B_rule_failures": b_fail, "A_rule_failures": a_fail, "stop_rules": stops,
               "rule_outcome_mechanical_3_9": mech, "sampler_share": sampler_share, "pre_tenant_host": pre_tenant,
               "comparison_outcome": "VALID" if comparison_valid else "INCONCLUSIVE",
               "note": "section 11 precedence: a valid B failure is FAIL even when drift/share invalidates comparison"}
    if "--write" in sys.argv:
        with (attempt / "summary5.json").open("x", encoding="utf-8", newline="\n") as output:
            output.write(json.dumps(summary, indent=1, default=str) + "\n")
    print("| run | map | valid | loaded | p99 ms | mean ms | overruns | Hz | CPU med/max % | mem max MiB | throttled | KiB/s | int p99 ms | max gap ms | ratio | joined/sealed/verified | host busy % | MemAvail min MiB | gamestate peak |")
    print("|" + "---|" * 19)
    for x in table:
        print(f"| `{x['run'].replace('q2co-20261222-s5-', 's5-')}` | {x['map']} | {'yes' if x['valid'] else 'NO'} | {'25' if x['loaded'] else 'idle'} | "
              f"{f(x['p99_ms'])} | {f(x['mean_ms'], 3)} | {f(x['overruns'], 0)} | {f(x['hz_med'])} | {f(x['cpu_med'])}/{f(x['cpu_max'])} | "
              f"{f(x['mem_max_mib'], 1)} | {f(x['throttled'])} | {f(x['kib_s'])} | {f(x['interval_p99_ms'])} | {f(x['max_gap_ms'])} | "
              f"{f(x['ratio'], 3)} | {x['joined']}/{x['sealed']}/{x['verified']} | {f(x['host_busy_med'], 1)} | {f(x['mem_avail_min_mib'], 0)} | {x['gamestate_peak']} |")
    print(json.dumps({k: summary[k] for k in ("control", "drift", "valid_A_runs", "valid_B_runs", "B_rule_failures",
                                               "A_rule_failures", "stop_rules", "rule_outcome_mechanical_3_9", "sampler_share",
                                               "pre_tenant_host")}, indent=1, default=str))
    for r in rows:
        if r["invalid"]:
            print("INVALID", r["run"], r["invalid"])


if __name__ == "__main__":
    main(sys.argv[1])
