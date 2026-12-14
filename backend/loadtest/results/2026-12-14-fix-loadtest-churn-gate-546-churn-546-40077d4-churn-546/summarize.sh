#!/usr/bin/env bash
# Prints one JSON line per run dir: loadtest verdict, client and server readings, churn block,
# churnjudge (a144d80) summary and the server log counts. Usage: summarize.sh [run dir...]
set -euo pipefail
cd "$(dirname "$0")"
dirs=("$@"); [ ${#dirs[@]} -eq 0 ] && dirs=(churn546-*/)
for d in "${dirs[@]}"; do
  d=${d%/}
  jq -c --arg d "$d" '{run: $d,
    invalid: .verdict.invalid, degraded: .verdict.degraded, reason: .verdict.reason,
    joined: .client.players_joined, failed: .client.players_failed,
    ratio: .client.snapshots_received_ratio, raw: .client.snapshots_received_ratio_raw,
    snap_p99_ms: .client.snapshot_interval.p99_ms, ack_p99_ms: .client.ack_latency.p99_ms,
    tick_p99_ms: ((.server.tick_p99_sec // 0) * 1000), over_budget: .server.tick_over_budget_ratio,
    churn: (if .churn == null then null else (.churn | {drops, rejoins_attempted, rejoins_succeeded,
      rejoins_after_hold, aborted, skipped_no_idle_bot, no_baseline, quiesce_timeout,
      settled: .settled_to_baseline, settle_sec, pass, reason,
      rejoin_attempt_to_ok_p99_ms: .rejoin_join_latency.p99}) end)}' "$d/result.json"
  if [ -f "$d/churnjudge-a144d80.json" ]; then
    jq -c '{judge: (. | del(.samples?, .unevaluable_samples?, .failures_detail?) | with_entries(select(.value|type!="array")))}' "$d/churnjudge-a144d80.json" 2>/dev/null | cut -c1-1500
  fi
  [ -f "$d/log-counts.txt" ] && tr '\n' ' ' < "$d/log-counts.txt" && echo
done
