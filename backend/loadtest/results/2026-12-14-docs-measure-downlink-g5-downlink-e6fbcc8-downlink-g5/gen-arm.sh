#!/usr/bin/env bash
set -uo pipefail
RUN_ID=$1; SRV=$2; DURATION=$3; CELL=$4
BASE=/home/ubuntu/downlink-g5; OUT=$BASE/evidence/$RUN_ID
mkdir -p "$OUT"
S=http://127.0.0.1:9101
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 </dev/null & VP=$!
(
  while true; do date -u +%FT%T.%3NZ; head -1 /proc/stat; sleep 1; done
) > "$OUT/proc-stat.log" 2>&1 </dev/null & PP=$!
ARGS=(-join direct -sealed -encoding proto -movement cluster -players 25 -ramp 2 -tick-rate 15
  -warmup 30s -duration "${DURATION}s" -baseline-entities 300
  -gameserver-addr "$SRV:9000" -server-id gs-dotnet-map_01
  -gateway-metrics '' -gameserver-metrics "$S/metrics"
  -run-id "$RUN_ID" -label "$RUN_ID" -json "$OUT/result.json")
if [[ $CELL == dc* ]]; then
  ARGS+=(-churn-mode abrupt -churn-offline 5s -churn-interval 3s -churn-hold 30s -churn-pos-tolerance 3.0)
fi
printf '%q ' loadtest "${ARGS[@]}" | sed "s/$SRV/<server-private-address>/g" > "$OUT/command-loadtest.txt"
printf '\n' >> "$OUT/command-loadtest.txt"
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
curl -sf "$S/status" > "$OUT/status-start.json"
set -a; . "$BASE/secrets.env"; set +a
/usr/bin/time -v "$BASE/loadtest" "${ARGS[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" </dev/null
echo $? > "$OUT/loadtest-exit.txt"
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2>/dev/null || true
pkill -P "$PP" 2>/dev/null || true
kill "$PP" 2>/dev/null || true
echo done > "$OUT/DONE"
