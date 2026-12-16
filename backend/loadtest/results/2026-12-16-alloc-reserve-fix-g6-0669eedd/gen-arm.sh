#!/usr/bin/env bash
# Alloc reservation fix G6: generator side of one cell, on the separate generator EC2 VM (adapted from churn545/gen-arm.sh).
# Usage: GW_ADDR=<server public addr> gen-arm.sh <run_id> <loadtest flags...>
# Gateway hop: TCP + TLS to GW_ADDR:8000, verified against the stack's own certificate (g6/tls.crt).
# Gameplay hop: KCP to whatever ServerAddr the gateway returns. /metrics of the gateway and the map server are
# read at localhost:9102 and :9101 through SSH forwards relayed by the operator's workstation.
# Secrets: /home/ubuntu/alloc-reserve-fix-g6/secrets.env (0600: JWT_SECRET, JOIN_TOKEN_SECRET, TRANSPORT_KEY) reach loadtest through the
# environment, never argv.
set -uo pipefail
RUN_ID="$1"; shift
GWA="${GW_ADDR:?set GW_ADDR}"
B=/home/ubuntu/alloc-reserve-fix-g6; OUT="$B/$RUN_ID"; mkdir -p "$OUT"
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
export RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie
ARGS=(-join gateway -gateway-addr "$GWA:${GW_PORT:-8000}" -gateway-tls -gateway-ca "$B/tls.crt"
  -sealed -encoding proto -movement cluster -ramp "${RAMP_RATE:-10}" -tick-rate 15 -baseline-entities 300 -map-id map_01
  -gateway-metrics "http://localhost:${GW_METRICS_PORT:-9102}/metrics" -gameserver-metrics http://localhost:9101/metrics
  -run-id "$RUN_ID" -label "alloc-reserve-fix $RUN_ID" -json "$OUT/result.json" "$@")
printf '%q ' "$B/loadtest" "${ARGS[@]}" | sed "s/$GWA/<server-public-addr>/g" > "$OUT/command-loadtest.txt"
echo >> "$OUT/command-loadtest.txt"
sha256sum "$B/loadtest" | cut -d' ' -f1 > "$OUT/generator-sha256.txt"
START=$(date -u +%FT%T.%3NZ); echo "$START" > "$OUT/generator-start-utc.txt"
systemctl list-timers --all --no-pager 2>&1 | grep -E 'apt|unattended' > "$OUT/generator-apt-timers.txt" || true
set -a; . "$B/secrets.env"; set +a
/usr/bin/time -v "$B/loadtest" "${ARGS[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null
echo $? > "$OUT/loadtest-exit.txt"
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2>/dev/null
sed -i -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' "$OUT/loadtest.err" "$OUT/loadtest-stdout.txt"
sudo -n journalctl --no-pager -o short-iso-precise --since "$(date -d "$START" '+%F %T')" \
  -u systemd-networkd -u apt-daily.service -u apt-daily-upgrade.service -u unattended-upgrades.service 2>&1 \
  | sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' > "$OUT/generator-journal.txt"
echo done > "$OUT/DONE"
