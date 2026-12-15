#!/usr/bin/env bash
# gen.sh <run-id> <udp-port> <server-id> <metrics-port> <players> <duration> [extra loadtest flags]
# Starts one loadtest generator in the background against a manual-stack game server on
# this host's loopback; writes runs/<run-id>/{cmd.txt,pid,out.log,result.json}.
set -euo pipefail
cd "$HOME/adl-drill"
run=$1 port=$2 sid=$3 mport=$4 players=$5 dur=$6; shift 6
d=runs/$run; mkdir -p "$d"
. ./secrets.env
cmd=(./loadtest -join direct -sealed -encoding proto -auth presigned -attack nearest
  -players "$players" -ramp 2 -duration "$dur" -tick-rate 15 -warmup 5s
  -baseline-entities 300 -gameserver-addr "127.0.0.1:$port" -server-id "$sid"
  -gameserver-metrics "http://127.0.0.1:$mport/metrics" -gateway-metrics ""
  -run-id "$run" -label "$run" -json "$d/result.json" "$@")
printf '%q ' "${cmd[@]}" > "$d/cmd.txt"; echo >> "$d/cmd.txt"
date -u +%FT%TZ > "$d/start.txt"
nohup "${cmd[@]}" > "$d/out.log" 2>&1 &
echo $! > "$d/pid"
echo "started $run pid $(cat "$d/pid") at $(cat "$d/start.txt")"
