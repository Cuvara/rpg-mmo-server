#!/usr/bin/env bash
# Soak I3 (#473, G3): one arm against a dedicated game server container.
# Runs inside WSL2 Ubuntu with the native dockerd. Usage:
#   run-arm.sh ctrl|soak|soakwin <duration seconds> <results root>
# ctrl = trace off, soak = GAMESERVER_SNAPSHOT_TRACE on, soakwin = trace on with the
# generator a Windows process (LOADTEST_BIN=/mnt/c/.../loadtest.exe) so its UDP crosses
# WSL localhost forwarding as the testlab players do. See ../2026-12-09-soak-i3.md.
set -euo pipefail

ARM="$1"; DURATION="$2"; ROOT="$3"
IMAGE="rpg-mmo/gameserver-dotnet:soak-i3-f576b72"
NAME="rpg-soak-i3-gs"
LOADTEST="${LOADTEST_BIN:?set LOADTEST_BIN}"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
RUN_ID="soak-i3-${ARM}-${STAMP}"
OUT="${ROOT}/${RUN_ID}"
TRACE_DIR="/tmp/soak-i3/${RUN_ID}/trace"
mkdir -p "$OUT" "$TRACE_DIR"
chmod 777 "$TRACE_DIR"

# Secrets made for this container only; never the stack's .env.
JWT_SECRET="$(openssl rand -hex 32)"
export JWT_SECRET
export JOIN_TOKEN_SECRET="$JWT_SECRET"

TRACE_ENV=()
TRACE_MOUNT=()
if [[ "$ARM" == soak* ]]; then
  TRACE_ENV=(-e GAMESERVER_SNAPSHOT_TRACE=/trace/trace.csv)
  TRACE_MOUNT=(-v "${TRACE_DIR}:/trace")
fi

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" \
  --read-only --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m \
  --user 65532:65532 --cap-drop ALL --security-opt no-new-privileges:true \
  --cpus 1.0 --memory 256m --pids-limit 256 \
  -p 9300:9000/udp -p 9301:9101/tcp \
  -e JWT_SECRET -e JOIN_TOKEN_SECRET \
  -e GAMESERVER_ADDR=:9000 -e METRICS_ADDR=:9101 \
  -e GAMESERVER_MODE=map -e GAMESERVER_MAP_ID=map_01 -e GAMESERVER_ID=gs-soak-i3 \
  -e SIM_CRITICAL_HZ=60 -e SIM_WORLD_HZ=15 -e SIM_BACKGROUND_HZ=5 \
  -e GAMESERVER_AOI_RADIUS=50 -e GAMESERVER_ENEMIES=true -e GAMESERVER_ENEMY_SEED=9 \
  -e GAMESERVER_SEALED=off -e GAMESERVER_KCP_MAX_SESSIONS_PER_IP=4096 \
  -e GAMESERVER_LOG_FORMAT=json \
  "${TRACE_ENV[@]}" "${TRACE_MOUNT[@]}" \
  "$IMAGE" > "$OUT/container-id.txt"

for _ in $(seq 1 60); do
  curl -sf http://127.0.0.1:9301/status > "$OUT/status-start.json" && break
  sleep 1
done
curl -sf http://127.0.0.1:9301/metrics > "$OUT/metrics-start.txt"
docker inspect "$NAME" > "$OUT/container-inspect.json"

# 1 Hz /status history and 5 s docker stats for the whole arm.
( while true; do
    printf '{"t_utc":"%s","status":' "$(date -u +%FT%T.%3NZ)"
    curl -s --max-time 1 http://127.0.0.1:9301/status || printf 'null'
    printf '}\n'
    sleep 1
  done ) > "$OUT/status.ndjson" 2>/dev/null &
STATUS_PID=$!
( while true; do
    docker stats --no-stream --format '{"t_utc":"'"$(date -u +%FT%TZ)"'","cpu":"{{.CPUPerc}}","mem":"{{.MemUsage}}"}' "$NAME"
    sleep 5
  done ) > "$OUT/container.ndjson" 2>/dev/null &
STATS_PID=$!
trap 'kill $STATUS_PID $STATS_PID 2>/dev/null || true' EXIT

JSON_PATH="$OUT/loadtest.json"
if [[ "$ARM" == "soakwin" ]]; then
  # A Windows process: pass the secrets through WSLENV and give it a Windows path.
  export WSLENV="JWT_SECRET:JOIN_TOKEN_SECRET${WSLENV:+:$WSLENV}"
  JSON_PATH="$(wslpath -w "$OUT/loadtest.json")"
fi
date -u +%FT%TZ > "$OUT/generator-start-utc.txt"
set +e
"$LOADTEST" -join direct -encoding proto -movement cluster -players 10 -ramp 2 \
  -tick-rate 15 -warmup 30s -baseline-entities 300 \
  -gameserver-addr 127.0.0.1:9300 -server-id gs-soak-i3 \
  -gateway-metrics '' -gameserver-metrics http://127.0.0.1:9301/metrics \
  -duration "${DURATION}s" -label "$RUN_ID" -json "$JSON_PATH" \
  > "$OUT/loadtest.log" 2>&1
echo "$?" > "$OUT/loadtest-exit.txt"
set -e
date -u +%FT%TZ > "$OUT/generator-end-utc.txt"

curl -sf http://127.0.0.1:9301/status > "$OUT/status-end.json" || true
curl -sf http://127.0.0.1:9301/metrics > "$OUT/metrics-end.txt" || true
kill $STATUS_PID $STATS_PID 2>/dev/null || true
docker logs "$NAME" > "$OUT/gameserver.log" 2>&1 || true
docker stop -t 10 "$NAME" >/dev/null
docker rm "$NAME" >/dev/null
if [[ "$ARM" == soak* ]]; then
  cp "$TRACE_DIR"/trace.csv* "$OUT/" || true
fi
echo "$RUN_ID"
