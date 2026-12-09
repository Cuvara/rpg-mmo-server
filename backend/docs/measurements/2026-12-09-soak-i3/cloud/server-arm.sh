#!/usr/bin/env bash
# Soak I3 cloud: server side of one arm. Usage: server-arm.sh start <run_id> on|off | stop <run_id>
set -euo pipefail
ACT="$1"; RUN_ID="$2"
BASE=/home/ubuntu/soak-i3; OUT="$BASE/$RUN_ID"; DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
dc() {
  cd "$DEPLOY"
  docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml \
    -f docker-compose.tls.yml -f docker-compose.override.tls.yml -f "$BASE/soak-trace.override.yml" \
    --env-file .env --profile realtime "$@"
}
if [ "$ACT" = start ]; then
  TRACE="$3"; mkdir -p "$OUT/trace"; chmod 777 "$OUT/trace"
  export LOCAL_ADVERTISE_HOST=16.178.84.194 SOAK_TRACE_DIR="$OUT/trace" GAMESERVER_IMAGE=rpg-mmo/gameserver-dotnet:soak-i3-f576b72
  if [ "$TRACE" = on ]; then export GAMESERVER_SNAPSHOT_TRACE=/trace/trace.csv; else export GAMESERVER_SNAPSHOT_TRACE=; fi
  dc up -d --no-deps --force-recreate gameserver-dotnet > "$OUT/compose-up.log" 2>&1
  for _ in $(seq 1 60); do curl -sf http://127.0.0.1:9101/status > "$OUT/status-start.json" && break; sleep 1; done
  curl -sf http://127.0.0.1:9101/metrics > "$OUT/metrics-start.txt"
  docker inspect rpg-gameserver > "$OUT/container-inspect.json"
  CID=$(docker inspect rpg-gameserver --format '{{.Id}}')
  nohup bash -c "while true; do printf '%s ' \"\$(date -u +%FT%TZ)\"; docker stats --no-stream --format '{{.CPUPerc}} {{.MemUsage}}' rpg-gameserver; printf 'cpustat %s\n' \"\$(tr '\n' ' ' < /sys/fs/cgroup/system.slice/docker-$CID.scope/cpu.stat)\"; printf 'load %s\n' \"\$(cat /proc/loadavg)\"; sleep 5; done" > "$OUT/server-stats.log" 2>&1 &
  echo $! > "$OUT/sampler.pid"
  cat "$OUT/status-start.json"; echo
elif [ "$ACT" = stop ]; then
  curl -sf http://127.0.0.1:9101/status > "$OUT/status-end.json" || true
  curl -sf http://127.0.0.1:9101/metrics > "$OUT/metrics-end.txt" || true
  kill "$(cat "$OUT/sampler.pid")" 2>/dev/null || true
  docker logs rpg-gameserver > "$OUT/gameserver.log" 2>&1 || true
  ls -la "$OUT" "$OUT/trace"
fi
