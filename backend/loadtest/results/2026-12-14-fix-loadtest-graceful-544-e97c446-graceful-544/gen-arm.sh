#!/usr/bin/env bash
# Graceful churn re-run after #544 (copied from the churn-546 script): generator side of one cell, on the separate generator EC2 VM.
# Usage: gen-arm.sh <run_id> <server private addr> [churn flags...]   (no churn flags = control C0)
# /metrics and /status are read at 127.0.0.1:9101 through an SSH tunnel relayed by the operator's
# workstation (the server security group has no 9101 rule); gameplay is KCP/UDP direct over the VPC.
# Secrets: /home/ubuntu/secrets.env (0600) reach loadtest through the environment, never argv.
set -uo pipefail
RUN_ID="$1"; SRV="$2"; shift 2
OUT="/home/ubuntu/churn544/$RUN_ID"; mkdir -p "$OUT"
S=http://127.0.0.1:9101
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
ARGS=(-join direct -sealed -encoding proto -movement cluster -players 25 -ramp 2 -tick-rate 15
  -warmup 30s -duration 600s -baseline-entities 300
  -gameserver-addr "$SRV:9000" -server-id gs-dotnet-map_01
  -gateway-metrics '' -gameserver-metrics "$S/metrics"
  -run-id "$RUN_ID" -label "graceful-544 $RUN_ID" -json "$OUT/result.json" "$@")
# The command is stored with the server address masked.
printf '%q ' /home/ubuntu/loadtest "${ARGS[@]}" | sed "s/$SRV/<server-private-addr>/g" > "$OUT/command-loadtest.txt"
echo >> "$OUT/command-loadtest.txt"
sha256sum /home/ubuntu/loadtest | cut -d' ' -f1 > "$OUT/generator-sha256.txt"
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
set -a; . /home/ubuntu/secrets.env; set +a
/usr/bin/time -v /home/ubuntu/loadtest "${ARGS[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null
echo $? > "$OUT/loadtest-exit.txt"
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2>/dev/null
echo done > "$OUT/DONE"
