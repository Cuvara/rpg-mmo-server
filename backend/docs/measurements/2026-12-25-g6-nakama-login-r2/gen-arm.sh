#!/usr/bin/env bash
# g6-nakama-login (2026-12-25, round 2): generator side of one cell, on the separate-host generator.
# Record: backend/docs/measurements/2026-12-25-g6-nakama-login-r2.md (section 2.2 flags).
#
# Usage: gen-arm.sh <run_id> <arm> <players> <server private addr> <gateway port> <nakama port>
#   arm: pre-ramp | nak-ramp | nak-churn
#
# Secrets: $BASE/gen.env (mode 0600: JWT_SECRET, JOIN_TOKEN_SECRET, TRANSPORT_KEY, NAKAMA_SERVER_KEY
# of the throwaway tenant) reaches loadtest through the environment only. $BASE/tls.crt is the
# tenant's public self-signed certificate: -gateway-ca for the gateway hop, SSL_CERT_FILE for Nakama.
set -uo pipefail
RUN_ID="$1"; ARM="$2"; N="$3"; SRV="$4"; GWP="$5"; NKP="$6"
BASE=/home/ubuntu/g6-nakama-login-r2-20261225
OUT="$BASE/evidence/$RUN_ID"; mkdir -p "$OUT"

case "$N" in 25) IV=3s ;; 50) IV=1.5s ;; 100) IV=750ms ;; *) IV=3s ;; esac
case "$ARM" in
  pre-ramp) AUTH=presigned; DUR=60s; CH=() ;;
  nak-ramp) AUTH=nakama; DUR=60s; CH=() ;;
  nak-churn) AUTH=nakama; DUR=120s; CH=(-churn-mode graceful -churn-interval "$IV" -churn-offline 5s -churn-hold 30s) ;;
  *) echo "unknown arm $ARM" >&2; exit 2 ;;
esac

cat /proc/loadavg > "$OUT/loadavg-before.txt"
sha256sum "$BASE/loadtest" | cut -d' ' -f1 > "$OUT/generator-sha256.txt"
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
set -a; . "$BASE/gen.env"; set +a
export SSL_CERT_FILE="$BASE/tls.crt"
ARGS=(-join gateway -gateway-addr "$SRV:$GWP" -gateway-tls -gateway-ca "$BASE/tls.crt"
  -auth "$AUTH" -nakama-url "https://$SRV:$NKP"
  -sealed -encoding proto -movement cluster -players "$N" -ramp 10 -tick-rate 15
  -warmup 10s -duration "$DUR" -baseline-entities 300 -map-id map_01
  -gateway-metrics '' -gameserver-metrics ''
  -run-id "$RUN_ID" -label "g6-nakama-login $RUN_ID" -json "$OUT/result.json" "${CH[@]}")
printf '%q ' loadtest "${ARGS[@]}" | sed "s/$SRV/<server-private-address>/g" > "$OUT/command-loadtest.txt"
printf '\n' >> "$OUT/command-loadtest.txt"
"$BASE/loadtest" "${ARGS[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null
echo $? > "$OUT/loadtest-exit.txt"
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2> /dev/null || true
journalctl --since "$(cat "$OUT/generator-start-utc.txt" | cut -c1-19 | tr T ' ')" -u systemd-networkd -u 'apt*' -u unattended-upgrades --no-pager > "$OUT/generator-journal.txt" 2>&1 || true
cat /proc/loadavg > "$OUT/loadavg-after.txt"
echo done > "$OUT/DONE"
