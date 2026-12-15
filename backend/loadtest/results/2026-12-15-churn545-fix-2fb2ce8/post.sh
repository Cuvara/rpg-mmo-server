#!/usr/bin/env bash
# #545 fix measurement: workstation post-processing of one stored run directory (no network).
# Usage: post.sh <run dir> <persistcheck binary>
# Runs persistcheck over [teardown start_utc, settle end] and summarises the pg_stat_activity samples.
set -u
D="$1"; PC="$2"
SINCE=$(jq -r '.teardown.start_utc // empty' "$D/result.json")
UNTIL=$(cat "$D/settle-end-utc.txt")
[ -n "$SINCE" ] || { echo "no teardown block in result.json"; exit 1; }
LOG="$D/gameserver.log"; [ -f "$LOG" ] || { gunzip -k "$D/gameserver.log.gz" && LOG="$D/gameserver.log"; }
"$PC" -log "$LOG" -states "$D/player-states.csv" -result "$D/result.json" -since "$SINCE" -until "$UNTIL" \
  -out "$D/persistcheck.json" > "$D/persistcheck-stdout.txt" 2> "$D/persistcheck-stderr.txt"
echo "$?" > "$D/persistcheck-exit.txt"
awk -F, -v s="$SINCE" -v u="$UNTIL" 'NR>1 && $1 ~ /^20/ {
    n++; if ($2>mt) mt=$2; if ($5>m1) m1=$5; if ($6>m2) m2=$6; if ($8>md) md=$8; lim=$9
    if ($1>=s && $1<=u) { w++; if ($2>wt) {wt=$2; wtt=$1}; if ($5>w1) w1=$5; if ($3>wa) wa=$3 }
    if (first=="") first=$1; last=$1 }
  END { printf "samples %d first %s last %s\nwhole_cell peak gs_total %d map01 %d map02 %d db_nonsuper %d role_limit %s\nburst_window [%s, %s] samples %d peak gs_total %d at %s peak map01 %d peak active %d\n", n, first, last, mt, m1, m2, md, lim, s, u, w, wt, wtt, w1, wa }' \
  "$D/pg-gamestate-200ms.csv" > "$D/pg-peak.txt"
{
  echo "teardown $(jq -c '{mode:.teardown.mode,start:.teardown.start_utc,end:.teardown.end_utc,players:(.teardown.players|length),last_self_null:([.teardown.players[]|select(.last_self==null)]|length),msg_disconnect_sent:([.teardown.players[]|select(.msg_disconnect_sent)]|length)}' "$D/result.json")"
  echo "final_hold_state $(grep -h 'hold_state kind=' "$LOG" | jq -r --arg s "$SINCE" 'select(.ts >= $s) | .msg' | awk '{print $4}' | sort | uniq -c | tr '\n' ' ')"
  echo "final_hold_state_ts $(grep -h 'hold_state kind=' "$LOG" | jq -r --arg s "$SINCE" 'select(.ts >= $s) | .ts' | sort | sed -n '1p;$p' | tr '\n' ' ')"
  echo "removal_save_lines_after_teardown $(grep -hE 'Failed to save|saving and releasing|hold expired|Entity hold expired' "$LOG" | jq -r --arg s "$SINCE" 'select(.ts >= $s) | .ts' | sort | sed -n '1p;$p' | tr '\n' ' ')"
  echo "churn $(jq -c '.churn | if . == null then null else {drops,rejoins_attempted,rejoins_succeeded,aborted,rejoins_after_hold,skipped_no_idle_bot,settled_to_baseline,settle_sec} end' "$D/result.json")"
  echo "verdict $(jq -c '.verdict' "$D/result.json")"
  echo "players $(jq -c '{joined:.client.players_joined, failed:.client.players_failed, graceful_leaves:.client.graceful_leaves, ack_timeouts:.client.disconnect_ack_timeouts}' "$D/result.json")"
  for f in metrics-before.txt metrics-after.txt metrics-map02-before.txt metrics-map02-after.txt; do
    echo "$f $(grep -E '^gameserver_player_save' "$D/$f" | sed -E 's/\{[^}]*status="([a-z]+)"[^}]*\}/[\1]/; s/\{[^}]*\}//' | tr '\n' ' ')"
  done
  echo "persistcheck $(tail -1 "$D/persistcheck-stdout.txt") exit=$(cat "$D/persistcheck-exit.txt")"
  echo "persistcheck_classes $(jq -c '.classes' "$D/persistcheck.json" 2>/dev/null)"
  echo "persistcheck_log_lines $(jq -c '.log_lines' "$D/persistcheck.json" 2>/dev/null)"
} > "$D/summary.txt"
cat "$D/summary.txt" "$D/pg-peak.txt" "$D/log-counts.txt"
