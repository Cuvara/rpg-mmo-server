#!/usr/bin/env bash
# Load run I1: server side of one run, on the server VM (16.178.84.194).
# Usage: server-arm.sh start <run_id> | stop <run_id> | restore
#
# start   recreate rpg-gameserver with GAMESERVER_CAPACITY=450 (shell env, .env untouched),
#         wait for /healthz, players_online 0, connections 0 and an advancing current_tick,
#         then start the samplers (status 1 Hz, filtered /metrics 1 Hz, docker stats and
#         cgroup cpu.stat about every 2 s, vmstat 1).
# stop    final /status and /metrics, stop the samplers, container state and co-tenants.
# restore recreate rpg-gameserver with the stack's normal settings (no GAMESERVER_CAPACITY).
#
# Uses the stack's own compose files (the set the running container was created with), no
# trace override. Never prints or copies a secret: container env is filtered to four keys.
set -euo pipefail
ACT="$1"; RUN_ID="${2:-}"
BASE=/home/ubuntu/load-i1; DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
M=http://127.0.0.1:9101

dc() {
  (cd "$DEPLOY" && docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml \
    -f docker-compose.tls.yml -f docker-compose.override.tls.yml --env-file .env --profile realtime "$@")
}

cotenants() {
  # name, state, health, restart count, start time of every co-tenant the stop rule watches
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^(rpg-tc-|studio-hub)' | sort); do
    docker inspect "$c" --format '{{.Name}} {{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} restarts={{.RestartCount}} started={{.State.StartedAt}}'
  done
}

wait_ready() {
  local out="$1" a b
  for _ in $(seq 1 90); do curl -sf "$M/healthz" > /dev/null 2>&1 && break; sleep 1; done
  for _ in $(seq 1 60); do
    a=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    sleep 1
    b=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    if [ -n "$a" ] && [ -n "$b" ]; then
      read -r pa ca ta <<< "$a"; read -r pb cb tb <<< "$b"
      if [ "$pb" = 0 ] && [ "$cb" = 0 ] && [ "$tb" -gt "$ta" ]; then
        echo "ready players_online=$pb connections=$cb current_tick $ta -> $tb" > "$out"; return 0
      fi
    fi
  done
  echo "NOT READY: $a / $b" > "$out"; return 1
}

container_facts() {
  docker inspect rpg-gameserver --format 'image={{.Image}} created={{.Created}} started={{.State.StartedAt}} nanocpus={{.HostConfig.NanoCpus}} memory={{.HostConfig.Memory}} oomkilled={{.State.OOMKilled}} restarts={{.RestartCount}} status={{.State.Status}}'
  docker inspect rpg-gameserver --format '{{range .Config.Env}}{{println .}}{{end}}' \
    | grep -E '^GAMESERVER_(CAPACITY|PUBLIC_ADDR|SEALED|ID)=' || true
}

if [ "$ACT" = start ]; then
  OUT="$BASE/$RUN_ID"; mkdir -p "$OUT"
  cotenants > "$OUT/cotenants-before.txt"
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  export LOCAL_ADVERTISE_HOST=16.178.84.194 GAMESERVER_CAPACITY=450
  dc up -d --no-deps --no-build --force-recreate gameserver-dotnet > "$OUT/compose-up.log" 2>&1
  wait_ready "$OUT/ready.txt"
  curl -sf "$M/status" > "$OUT/status-before.json"
  curl -sf "$M/metrics" > "$OUT/metrics-before.txt"
  container_facts > "$OUT/container-before.txt"
  CID=$(docker inspect rpg-gameserver --format '{{.Id}}')
  CG=/sys/fs/cgroup/system.slice/docker-$CID.scope
  # /status at 1 Hz, selected fields only (the full document is in status-before/after.json)
  nohup bash -c "while true; do curl -s --max-time 1 $M/status | jq -c --arg t \"\$(date -u +%FT%T.%3NZ)\" '{t:\$t,tick:.current_tick,hz:.achieved_tick_hz,players:.players_online,conn:.connections,entities:.entities,enemies:.enemies_alive,cap:.capacity,gathered:.snapshot_entities_gathered,shed:.snapshot_entities_shed,max_shed_age:.snapshot_max_shed_age,snap_bytes:.snapshot_bytes,send_dropped:.snapshot_send_dropped_oldest,kcp_retx:.kcp_segments_retransmitted,max_gap_ms:.snapshot_max_update_gap_ms,max_gather:.snapshot_max_gather,inputs_dropped:.inputs_dropped,hs_rej:.handshakes_rejected}' 2>/dev/null || echo '{\"t\":\"'\"\$(date -u +%FT%TZ)\"'\",\"status\":null}'; sleep 1; done" > "$OUT/status-1hz.ndjson" 2>/dev/null < /dev/null &
  echo $! > "$OUT/samplers.pid"
  # tick histogram, overruns, GC and working set from /metrics at 1 Hz
  nohup bash -c "while true; do echo \"# t=\$(date -u +%FT%T.%3NZ)\"; curl -s --max-time 1 $M/metrics | grep -E '^gameserver_(tick_duration_seconds_(bucket|sum|count)|tick_overruns_total|gc_|process_working_set_bytes|achieved_tick_hz)'; sleep 1; done" > "$OUT/metrics-1hz.log" 2>/dev/null < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  # docker stats (every container on the host) and the game server cgroup cpu.stat, ~2 s
  nohup bash -c "while true; do echo \"# t=\$(date -u +%FT%T.%3NZ) load \$(cut -d' ' -f1-3 /proc/loadavg)\"; docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}'; done" > "$OUT/docker-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup bash -c "while true; do printf '%s %s\n' \"\$(date -u +%FT%T.%3NZ)\" \"\$(tr '\n' ' ' < $CG/cpu.stat)\"; sleep 2; done" > "$OUT/cpu-stat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  jq -c '{players_online,connections,capacity,entities,current_tick,sealed_required,achieved_tick_hz}' "$OUT/status-before.json"
  cat "$OUT/ready.txt"
elif [ "$ACT" = stop ]; then
  OUT="$BASE/$RUN_ID"
  curl -sf "$M/status" > "$OUT/status-after.json" || echo '{}' > "$OUT/status-after.json"
  curl -sf "$M/metrics" > "$OUT/metrics-after.txt" || true
  while read -r p; do kill "$p" 2>/dev/null || true; done < "$OUT/samplers.pid"
  container_facts > "$OUT/container-after.txt"
  cotenants > "$OUT/cotenants-after.txt"
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  docker logs rpg-gameserver > "$OUT/gameserver.log.full" 2>&1 || true
  SZ=$(stat -c %s "$OUT/gameserver.log.full")
  if [ "$SZ" -gt 1000000 ]; then
    { head -c 500000 "$OUT/gameserver.log.full"; printf '\n[... truncated: full log was %s bytes; first and last 500000 bytes kept ...]\n' "$SZ"; tail -c 500000 "$OUT/gameserver.log.full"; } > "$OUT/gameserver.log"
  else
    mv "$OUT/gameserver.log.full" "$OUT/gameserver.log"
  fi
  rm -f "$OUT/gameserver.log.full" "$OUT/samplers.pid"
  cat "$OUT/container-after.txt"; diff "$OUT/cotenants-before.txt" "$OUT/cotenants-after.txt" && echo cotenants-unchanged
elif [ "$ACT" = restore ]; then
  OUT="$BASE/restore"; mkdir -p "$OUT"
  unset GAMESERVER_CAPACITY
  export LOCAL_ADVERTISE_HOST=16.178.84.194
  dc up -d --no-deps --no-build --force-recreate gameserver-dotnet > "$OUT/compose-up.log" 2>&1
  wait_ready "$OUT/ready.txt" || true
  curl -sf "$M/status" > "$OUT/status-restored.json"
  container_facts > "$OUT/container-restored.txt"
  jq -c '{capacity,sealed_required,players_online,connections,achieved_tick_hz}' "$OUT/status-restored.json"
  cat "$OUT/container-restored.txt"
else
  echo "usage: server-arm.sh start <run_id> | stop <run_id> | restore" >&2; exit 2
fi
