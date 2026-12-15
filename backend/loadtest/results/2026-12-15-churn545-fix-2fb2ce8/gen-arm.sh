#!/usr/bin/env bash
# #545 fix measurement (churn545, adapted from the graceful-544 script): generator side of one cell, on the
# separate generator EC2 VM.
# Usage: gen-arm.sh <run_id> <server private addr> -teardown <mode> [churn flags...]
# /metrics and /status are read at 127.0.0.1:9101 through an SSH tunnel relayed by the operator's
# workstation; gameplay is KCP/UDP direct over the VPC.
# Secrets: /home/ubuntu/churn545/secrets.env (0600) reach loadtest through the environment, never argv.
set -uo pipefail
RUN_ID="$1"; SRV="$2"; shift 2
DUR="${GEN_DURATION:-600s}"; PLAYERS="${GEN_PLAYERS:-25}"
OUT="/home/ubuntu/churn545/$RUN_ID"; mkdir -p "$OUT"
S=http://127.0.0.1:9101
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
ARGS=(-join direct -sealed -encoding proto -movement cluster -players "$PLAYERS" -ramp 2 -tick-rate 15
  -warmup 30s -duration "$DUR" -baseline-entities 300
  -gameserver-addr "$SRV:9000" -server-id gs-dotnet-map_01
  -gateway-metrics '' -gameserver-metrics "$S/metrics"
  -run-id "$RUN_ID" -label "churn545 $RUN_ID" -json "$OUT/result.json" "$@")
# The command is stored with the server address masked.
printf '%q ' /home/ubuntu/churn545/loadtest "${ARGS[@]}" | sed "s/$SRV/<server-private-addr>/g" > "$OUT/command-loadtest.txt"
echo >> "$OUT/command-loadtest.txt"
sha256sum /home/ubuntu/churn545/loadtest | cut -d' ' -f1 > "$OUT/generator-sha256.txt"
START=$(date -u +%FT%T.%3NZ); echo "$START" > "$OUT/generator-start-utc.txt"
systemctl list-timers --all --no-pager 2>&1 | grep -E 'apt|unattended' > "$OUT/generator-apt-timers.txt" || true
set -a; . /home/ubuntu/churn545/secrets.env; set +a
/usr/bin/time -v /home/ubuntu/churn545/loadtest "${ARGS[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null
echo $? > "$OUT/loadtest-exit.txt"
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2>/dev/null
# Generator network and package activity inside the cell window (INVALID rule 2). No addresses kept.
sudo -n journalctl --no-pager -o short-iso-precise --since "$(date -d "$START" '+%F %T')" \
  -u systemd-networkd -u apt-daily.service -u apt-daily-upgrade.service -u unattended-upgrades.service 2>&1 \
  | sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' > "$OUT/generator-journal.txt"
echo done > "$OUT/DONE"
