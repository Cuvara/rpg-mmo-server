#!/usr/bin/env bash
# g1-cpu-shapes (2026-12-23): generator side of one run, on the separate-host generator
# (c7i-flex.large, same VPC/AZ). Flags are the I1 / G1 A/B flags; only the port differs (9600).
#
# Usage: gen-arm.sh <run_id> <players> <server private addr>   timed run, loadtest
#        gen-arm.sh <run_id> 0 <server private addr> [idle s]   control: samplers only (default 60 s)
#
# Metrics/status reach this host through the driver's SSH relay at 127.0.0.1:9101 (never a TCP
# security-group rule). Gameplay is KCP/UDP direct to <server private addr>:9600.
# Secrets: $BASE/gen.env (mode 0600, JWT_SECRET and JOIN_TOKEN_SECRET, piped from the server host
# by the driver) reaches loadtest through the environment only.
set -uo pipefail
RUN_ID="$1"; N="$2"; SRV="$3"; IDLE="${4:-60}"
BASE=/home/ubuntu/g1-cpu-shapes-20261223
OUT="$BASE/evidence/$RUN_ID"; mkdir -p "$OUT"
S=http://127.0.0.1:9101
DUR="${LT_DURATION:-60s}"; WARM="${LT_WARMUP:-5s}"

chrony_snapshot() {
  if command -v chronyc > /dev/null 2>&1; then chronyc tracking 2>&1 | head -14 || true; else echo "chronyc unavailable"; timedatectl show -p NTPSynchronized 2>&1 || true; fi
}

chrony_snapshot > "$OUT/chrony-before.txt"
cat /proc/loadavg > "$OUT/loadavg-before.txt"
sha256sum "$BASE/loadtest" | cut -d' ' -f1 > "$OUT/generator-sha256.txt"
curl -sf --max-time 3 "$S/status" > "$OUT/status-start.json" || echo '{}' > "$OUT/status-start.json"

vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
(
  while true; do date -u +%FT%T.%3NZ; head -1 /proc/stat; sleep 1; done
) > "$OUT/proc-stat.log" 2>&1 < /dev/null &
PP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
if [ "$N" = 0 ]; then
  sleep "$IDLE"
  echo 0 > "$OUT/loadtest-exit.txt"
else
  set -a; . "$BASE/gen.env"; set +a
  TIMEV=(); [ -x /usr/bin/time ] && TIMEV=(/usr/bin/time -v)
  ARGS=(-join direct -sealed -encoding proto -movement cluster
    -baseline-entities 300 -duration "$DUR" -warmup "$WARM" -ramp 20
    -gameserver-addr "$SRV:9600" -server-id gs-dotnet-map_01
    -gateway-metrics '' -gameserver-metrics "$S/metrics"
    -players "$N" -run-id "$RUN_ID" -label "g1-cpu-shapes $RUN_ID" -json "$OUT/result.json")
  printf '%q ' loadtest "${ARGS[@]}" | sed "s/$SRV/<server-private-address>/g" > "$OUT/command-loadtest.txt"
  printf '\n' >> "$OUT/command-loadtest.txt"
  "${TIMEV[@]}" "$BASE/loadtest" "${ARGS[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null
  echo $? > "$OUT/loadtest-exit.txt"
fi
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2> /dev/null || true
pkill -P "$PP" 2> /dev/null || true
kill "$PP" 2> /dev/null || true
chrony_snapshot > "$OUT/chrony-after.txt"
cat /proc/loadavg > "$OUT/loadavg-after.txt"
echo done > "$OUT/DONE"
