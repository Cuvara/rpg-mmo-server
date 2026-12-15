#!/usr/bin/env bash
# Print the per-run numbers the record quotes, from the stored files only (needs jq, awk).
# Usage (from this directory): bash summarize.sh
cd "$(dirname "$0")"
m() { grep -E "^$2(\{| )" "$1" | grep -E "$3" | awk '{s+=$NF} END {print s+0}'; }
for d in churn545-*/; do
  d=${d%/}; [ -f "$d/result.json" ] || continue
  since=$(jq -r '.teardown.start_utc' "$d/result.json")
  log="$d/gameserver.log"; [ -f "$log" ] || log=<(gunzip -c "$d/gameserver.log.gz")
  holds=$(grep -h 'hold_state kind=' "$d/gameserver.log" 2>/dev/null | jq -r --arg s "$since" 'select(.ts >= $s) | .ts' | sort)
  echo "== $d"
  echo "  teardown mode=$(jq -r .teardown.mode "$d/result.json") start=$since final_hold_state: $(grep -h 'hold_state kind=' "$d/gameserver.log" | jq -r --arg s "$since" 'select(.ts >= $s) | .msg' | awk '{print $4}' | sort | uniq -c | xargs) first=$(echo "$holds" | head -1) last=$(echo "$holds" | tail -1)"
  echo "  removal saves (Entity hold expired lines after teardown): $(grep -h 'hold expired' "$d/gameserver.log" | jq -r --arg s "$since" 'select(.ts >= $s) | .ts' | sort | sed -n '1p;$p' | xargs)"
  echo "  persistcheck: $(jq -c '.classes' "$d/persistcheck.json") log_lines=$(jq -c '.log_lines' "$d/persistcheck.json") exit=$(cat "$d/persistcheck-exit.txt")"
  echo "  log-counts (whole cell): $(grep -E '^(failed_save_lines|save_retry_lines|save_final_failure_lines|raw_53300_lines|raw_too_many_connections_lines|hold_state_hold|hold_state_release|reconnected_hold_cancelled|player_states_rows) ' "$d/log-counts.txt" | xargs)"
  echo "  pg: $(grep -h whole_cell "$d/pg-peak.txt") | $(grep -h burst_window "$d/pg-peak.txt" | sed 's/.*samples/samples/')"
  for f in metrics-before metrics-after metrics-map02-before metrics-map02-after; do
    printf '  %s: saves_ok=%s saves_error=%s retries=%s failed=%s\n' "$f" \
      "$(m "$d/$f.txt" gameserver_player_saves_total 'status="ok"')" "$(m "$d/$f.txt" gameserver_player_saves_total 'status="error"')" \
      "$(m "$d/$f.txt" gameserver_player_save_retries_total .)" "$(m "$d/$f.txt" gameserver_player_saves_failed_total .)"
  done
  echo "  churn: $(jq -c '.churn | if . == null then null else {drops,rejoins_attempted,rejoins_succeeded,aborted,rejoins_after_hold,skipped_no_idle_bot,settled_to_baseline,settle_sec} end' "$d/result.json")"
  echo "  client: $(jq -c '{joined:.client.players_joined,failed:.client.players_failed,graceful_leaves:.client.graceful_leaves,ack_timeouts:.client.disconnect_ack_timeouts,snap_p99_ms:.client.snapshot_interval.p99_ms,snap_max_ms:.client.snapshot_interval.max_ms,ratio:.client.snapshots_received_ratio,ratio_raw:.client.snapshots_received_ratio_raw}' "$d/result.json")"
  echo "  server: $(jq -c '{tick_p99_ms:(.server.tick_p99_sec*1000),ticks_per_sec:.server.ticks_per_sec}' "$d/result.json") verdict=$(jq -c .verdict "$d/result.json")"
  echo "  status-after: $(jq -c '{players_online,entities,enemies_alive,player_saves_ok,player_saves_error,player_saves_failed}' "$d/status-after.json")"
done
