"""Analyze collected leg-f evidence offline; never infer a missing server check."""
import json
from pathlib import Path

OUT = Path(__file__).resolve().parent


def read(name):
    return json.loads((OUT / name).read_text(encoding="utf-8"))


def main():
    span = read("soak-span.json")
    rows = [json.loads(line) for line in (OUT / "samples.jsonl").read_text().splitlines() if line.strip()]
    good = [r for r in rows if "status" in r]
    gaps = [b["status"]["start_monotonic"] - a["status"]["start_monotonic"] for a, b in zip(good, good[1:])]
    band = read("tick-band.json")
    bodies = [r["status"]["body"] for r in good]
    uptimes = [b.get("uptime_seconds") for b in bodies]
    ticks = [b.get(band["observed_field"]) for b in bodies]
    players4 = sum(b.get("players_online") == 4 for b in bodies)
    tick_ok = sum(isinstance(t, (int, float)) and band["lower_hz"] <= t <= band["upper_hz"] for t in ticks)
    events = read("client-events.json")
    peers = read("peer-result-redacted.json")
    if isinstance(peers, dict):
        peers = peers.get("results", [peers])
    client = peers[0]["client"]
    cleanup = read("cleanup.json")
    parent_path = OUT / "parent-server-check.json"
    parent = read(parent_path.name) if parent_path.exists() else None
    results = []
    def row(name, passed, values):
        results.append(dict(criterion=name, result="PASS" if passed else "FAIL", values=values))
    row("monotonic duration >= 1800 seconds", span.get("elapsed_seconds", 0) >= 1800, dict(elapsed_seconds=span.get("elapsed_seconds"), start_utc=span["start_utc"], end_utc=span.get("end_utc")))
    row("status cadence and completeness", len(good) >= 29 and len(rows)-len(good) <= 1 and bool(gaps) and max(gaps) <= 90, dict(requested=31, attempted=len(rows), valid=len(good), invalid=len(rows)-len(good), max_gap_seconds=max(gaps) if gaps else None))
    row("players_online exactly 4", bool(good) and players4 == len(rows), dict(equal_four=players4, samples=len(rows), observed=[b.get("players_online") for b in bodies]))
    row("achieved tick rate inside configured +/-5 percent band", bool(good) and tick_ok == len(rows), dict(configured_field=band["configured_field"], observed_field=band["observed_field"], lower_hz=band["lower_hz"], upper_hz=band["upper_hz"], in_band=tick_ok, samples=len(rows), minimum=min(ticks) if all(isinstance(t, (int, float)) for t in ticks) and ticks else None, maximum=max(ticks) if all(isinstance(t, (int, float)) for t in ticks) and ticks else None))
    row("server uptime monotonic", len(uptimes) > 1 and all(isinstance(u, (int, float)) for u in uptimes) and all(b > a for a, b in zip(uptimes, uptimes[1:])), dict(first=uptimes[0] if uptimes else None, last=uptimes[-1] if uptimes else None, samples=len(uptimes)))
    event_counts = events["full_segment_counts"]
    bad_events = sum(counts[k] for counts in event_counts.values() for k in ("disconnect", "reconnect"))
    state_failures = sum(not r.get(k, False) for r in rows for k in ("phone_same_process", "windows_process_alive", "peers_process_alive", "phone_log_stream_alive"))
    row("rendered clients have zero disconnects and reconnects", bad_events == 0 and state_failures == 0, dict(event_counts=event_counts, process_or_log_stream_failures=state_failures))
    row("two scripted clients join and have zero connection failures", client["players_joined"] == 2 and client["players_failed"] == 0 and not any(client.get("failures_by_phase", {}).values()), {k: client.get(k) for k in ("players_requested", "players_joined", "players_failed", "failures_by_phase", "sealed_players", "graceful_leaves", "disconnect_send_failures", "disconnect_ack_timeouts")})
    row("cleanup and exact OS settings restoration", cleanup["phone_stopped"] and cleanup["exact_settings_restored"] and cleanup["owned_processes_stopped"], cleanup)
    if parent:
        row("parent server log check: zero errors and exceptions", parent.get("errors") == 0 and parent.get("exceptions") == 0 and parent.get("start_utc") == span["start_utc"] and parent.get("end_utc") == span["end_utc"] and parent.get("pattern_positive_control_matches", 0) > 0, parent)
    else:
        results.append(dict(criterion="parent server log check: zero errors and exceptions", result="FAIL-blocked", values=dict(reason="worker cannot read server logs; parent evidence pending", start_utc=span["start_utc"], end_utc=span.get("end_utc"))))
    report = dict(run_id="gate-f-20261227", verdict="PASS" if all(r["result"] == "PASS" for r in results) else "FAIL-blocked" if all(r["result"] in ("PASS", "FAIL-blocked") for r in results) else "FAIL", criteria=results, status_error_failure_counters=[r["status"]["error_failure_counters"] for r in good], limitations=["Server logs require parent evidence", "Loadtest phase counters available only in the final result", "Four idle clients; no combat or capacity claim"])
    (OUT / "results.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
