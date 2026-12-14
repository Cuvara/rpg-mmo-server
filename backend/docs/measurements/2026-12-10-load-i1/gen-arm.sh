#!/usr/bin/env bash
# Load run I1: generator side of one run, on the generator VM (rpg-mmo-loadgen-i1).
# Usage: gen-arm.sh <run_id> <players>     players 0 = control arm: vmstat only for <idle s>
#        gen-arm.sh <run_id> 0 <idle s>
#
# The game server's :9101 is not open to the VPC (security group sg-028ae3cac9bf9e296 has no
# 9101 rule since 2026-12-10, and it is not changed for this run), so the generator reads
# /metrics and /status through an SSH tunnel: 127.0.0.1:9101 on this host -> the server's
# 127.0.0.1:9101, relayed by the operator's workstation (ssh -R here, ssh -L to the server).
# Gameplay traffic goes direct over the VPC: KCP/UDP to 172.31.45.78:9000.
#
# Secrets: /home/ubuntu/secrets.env (mode 0600, JWT_SECRET and JOIN_TOKEN_SECRET lines piped
# VM to VM, never printed). They reach loadtest through the environment, never argv.
set -uo pipefail
RUN_ID="$1"; N="$2"; IDLE="${3:-80}"
OUT="/home/ubuntu/load-i1/$RUN_ID"; mkdir -p "$OUT"
S=http://127.0.0.1:9101
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
if [ "$N" = 0 ]; then
  sleep "$IDLE"
  echo 0 > "$OUT/loadtest-exit.txt"
else
  set -a; . /home/ubuntu/secrets.env; set +a
  /usr/bin/time -v /home/ubuntu/loadtest -join direct -sealed -encoding proto -movement cluster \
    -baseline-entities 300 -duration 60s -warmup 5s -ramp 20 \
    -gameserver-addr 172.31.45.78:9000 -server-id gs-dotnet-map_01 \
    -gateway-metrics '' -gameserver-metrics "$S/metrics" \
    -players "$N" -run-id "$RUN_ID" -label "load-i1 $RUN_ID" -json "$OUT/result.json" \
    > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null
  echo $? > "$OUT/loadtest-exit.txt"
fi
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2>/dev/null
echo done > "$OUT/DONE"
