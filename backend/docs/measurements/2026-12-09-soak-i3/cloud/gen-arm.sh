#!/usr/bin/env bash
# Soak I3 cloud: generator side of one arm. Usage: gen-arm.sh <run_id> <duration s>
set -uo pipefail
RUN_ID="$1"; DUR="$2"; OUT="/home/ubuntu/soak-i3/$RUN_ID"; mkdir -p "$OUT"
source /home/ubuntu/secrets.env
S=http://172.31.45.78:9101
( while true; do printf '{"t_utc":"%s","status":' "$(date -u +%FT%T.%3NZ)"; curl -s --max-time 1 $S/status || printf 'null'; printf '}\n'; sleep 1; done ) > "$OUT/status.ndjson" 2>/dev/null &
SP=$!
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 &
VP=$!
date -u +%FT%TZ > "$OUT/generator-start-utc.txt"
/home/ubuntu/loadtest -join direct -sealed -encoding proto -movement cluster -players 10 -ramp 2 \
  -tick-rate 15 -warmup 30s -baseline-entities 300 \
  -gameserver-addr 172.31.45.78:9000 -server-id gs-dotnet-map_01 \
  -gateway-metrics '' -gameserver-metrics $S/metrics \
  -duration "${DUR}s" -label "$RUN_ID" -json "$OUT/result.json" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err"
echo $? > "$OUT/loadtest-exit.txt"
date -u +%FT%TZ > "$OUT/generator-end-utc.txt"
kill $SP $VP 2>/dev/null
echo done > "$OUT/DONE"
