#!/usr/bin/env bash
set -uo pipefail
RUN_ID="$1"; PLAYERS="$2"; SECS="$3"; TARGET="${4:-both}"; BASE=/home/ubuntu/q2co-session3-fb78ea4
OUT="$BASE/runs/$RUN_ID"; mkdir -p "$OUT"
GS_HOST="${GS_HOST:?GS_HOST is required}"; WARM="${LT_WARMUP:-5s}"
containers() { docker ps -a --format '{{.Names}} {{.Status}}' | sort; }
containers > "$OUT/containers-before.txt"
chronyc tracking > "$OUT/chrony-before.txt" 2>&1 || true
cat /proc/loadavg > "$OUT/loadavg-before.txt"
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null & VP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
PIDS=()
while read -r ID UDP; do
  [[ "$ID" == *-map01 ]] && MAP=map_01 && SID=gs-dotnet-map_01 || { MAP=map_02; SID=gs-dotnet-map_02; }
  [[ "$TARGET" == "map01" && "$MAP" != "map_01" ]] && continue
  [[ "$TARGET" == "map02" && "$MAP" != "map_02" ]] && continue
  if [ "$PLAYERS" = 0 ]; then continue; fi
  mkdir -p "$OUT/$ID"
  (
    set -a; . "$BASE/env/q2co.env"; set +a
    CMD=("$BASE/loadtest" -join direct -sealed -encoding proto -movement cluster -baseline-entities 300
      -duration "${SECS}s" -warmup "$WARM" -ramp 20 -gameserver-addr "$GS_HOST:$UDP"
      -server-id "$SID" -map-id "$MAP" -gateway-metrics '' -gameserver-metrics ''
      -players "$PLAYERS" -run-id "$RUN_ID-$ID" -label "q2co $RUN_ID $ID" -json "$OUT/$ID/result.json")
    printf '%s\n' "${CMD[*]}" > "$OUT/$ID/command-loadtest.txt"
    "${CMD[@]}" > "$OUT/$ID/loadtest-stdout.txt" 2> "$OUT/$ID/loadtest.err" < /dev/null
    echo $? > "$OUT/$ID/loadtest-exit.txt"
  ) & PIDS+=("$!")
done < "$BASE/tenants.tsv"
if [ "$PLAYERS" = 0 ]; then sleep "$((SECS + 10))"; else sleep 7; fi
for p in "${PIDS[@]}"; do wait "$p"; done
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2>/dev/null || true
containers > "$OUT/containers-after.txt"
chronyc tracking > "$OUT/chrony-after.txt" 2>&1 || true
cat /proc/loadavg > "$OUT/loadavg-after.txt"
echo done > "$OUT/DONE"
