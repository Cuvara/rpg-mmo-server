#!/usr/bin/env bash
# Soak I3-WAN: server side of the run, on the server VM (AWS test stack), from /home/ubuntu/soak-wan-i3/.
# Usage: server-arm.sh start <run_id> | stop <run_id> | restore
#
# start    Record co-tenants and docker ps, chrony and UDP counters, recreate the game server with the
#          trace override (the image already tagged :dev, no rebuild), wait until it is ready
#          (healthz, players_online 0, connections 0, advancing current_tick), require
#          `stack.sh health`, record /status, /metrics and container facts, start the samplers.
# stop     Final /status and /metrics, chrony and UDP counters, stop the samplers, container log since
#          the start, log counts, co-tenants after and their diff, sha256 of the trace files, gzip
#          copy of the 1 Hz kcp trace.
# restore  Recreate the game server without the override and with the trace off, wait until ready,
#          check the trace is off, `stack.sh health`, print the image id.
# Never prints or copies a secret (.env is read only by docker compose).
set -euo pipefail
ACT="${1:-}"; RUN_ID="${2:-}"
BASE=/home/ubuntu/soak-wan-i3; DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
M=http://127.0.0.1:9101
EXPECT_REV=7f3ded9bb1b6061d7385e3895517f098789d42a8
export LOCAL_ADVERTISE_HOST=16.178.84.194   # stack.sh exports it from STACK_ADVERTISE_HOST; a plain compose call does not

# dc <with-override|plain> <compose args...>
dc() {
  local mode="$1"; shift
  local files=(-f docker-compose.yml -f docker-compose.override.yml -f docker-compose.tls.yml -f docker-compose.override.tls.yml)
  if [ "$mode" = with-override ]; then files+=(-f "$BASE/soak-trace.override.yml"); fi
  cd "$DEPLOY"
  docker compose -p rpg-mmo-meta "${files[@]}" --env-file .env --profile realtime "$@"
}

cotenants() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^(rpg-tc-|studio-hub)' | sort); do
    docker inspect "$c" --format '{{.Name}} {{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} restarts={{.RestartCount}} started={{.State.StartedAt}}'
  done
}

facts() {
  docker inspect rpg-gameserver --format 'image={{.Config.Image}} digest={{.Image}} revision={{index .Config.Labels "org.opencontainers.image.revision"}} started={{.State.StartedAt}} oomkilled={{.State.OOMKilled}} restarts={{.RestartCount}} status={{.State.Status}}'
}

wait_ready() {  # $1 = output file for the ready line
  local a b pa ca ta pb cb tb
  for _ in $(seq 1 90); do curl -sf "$M/healthz" > /dev/null 2>&1 && break; sleep 1; done
  for _ in $(seq 1 60); do
    a=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    sleep 1
    b=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    if [ -n "$a" ] && [ -n "$b" ]; then
      read -r pa ca ta <<< "$a"; read -r pb cb tb <<< "$b"
      if [ "$pb" = 0 ] && [ "$cb" = 0 ] && [ "$tb" -gt "$ta" ]; then
        echo "ready players_online=$pb connections=$cb current_tick $ta -> $tb" > "$1"; return 0
      fi
    fi
  done
  echo "NOT READY: $a / $b" > "$1"; cat "$1"; return 1
}

status_sampler() {  # 1 Hz, a jq subset, one JSON object per line
  while true; do
    curl -s --max-time 1 "$M/status" | jq -c --arg t "$(date -u +%FT%T.%3NZ)" \
      '{t:$t,tick:.current_tick,hz:.achieved_tick_hz,players:.players_online,conn:.connections,entities:.entities,enemies:.enemies_alive,trace_written:.snapshot_trace_rows_written,trace_dropped:.snapshot_trace_rows_dropped,delivery_written:.snapshot_delivery_rows_written,delivery_dropped:.snapshot_delivery_rows_dropped,send_queue_depth_max:.snapshot_send_queue_depth_max,send_dropped_oldest:.snapshot_send_dropped_oldest,max_update_gap_ms:.snapshot_max_update_gap_ms}' \
      2>/dev/null || echo '{"status":null}'
    sleep 1
  done
}

metrics_sampler() {  # every 60 s, appended with a "# t=" header (retransmits over time)
  while true; do
    echo "# t=$(date -u +%FT%T.%3NZ)"
    curl -s --max-time 5 "$M/metrics" || echo "# scrape failed"
    sleep 60
  done
}

stats_sampler() {  # every 5 s: docker stats, cgroup cpu.stat, loadavg
  local cg="$1"
  while true; do
    printf '%s ' "$(date -u +%FT%TZ)"; docker stats --no-stream --format '{{.CPUPerc}} {{.MemUsage}}' rpg-gameserver
    printf 'cpustat %s\n' "$(tr '\n' ' ' < "$cg/cpu.stat")"
    printf 'load %s\n' "$(cat /proc/loadavg)"
    sleep 5
  done
}

case "$ACT" in
start)
  [ -n "$RUN_ID" ] || { echo "usage: server-arm.sh start <run_id>" >&2; exit 2; }
  OUT="$BASE/$RUN_ID"; mkdir -p "$OUT/trace"; chmod 777 "$OUT/trace"
  cotenants > "$OUT/cotenants-before.txt"
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  { chronyc tracking; } > "$OUT/chrony-before.txt" 2>&1 || true
  netstat -su > "$OUT/netstat-su-before.txt" 2>&1 || true
  (cd /home/ubuntu/rpg-mmo-server && git log -1 --format='%H %s') > "$OUT/server-checkout.txt" 2>&1 || true
  date -u +%FT%T.%3NZ > "$OUT/recreate-utc.txt"
  export SOAK_TRACE_DIR="$OUT/trace" GAMESERVER_SNAPSHOT_TRACE=/trace/trace.csv
  unset GAMESERVER_IMAGE   # the stack's :dev image, not rebuilt
  dc with-override up -d --no-deps --force-recreate gameserver-dotnet > "$OUT/compose-up.log" 2>&1
  wait_ready "$OUT/ready.txt" || exit 3
  facts > "$OUT/container-before.txt"
  grep -q "revision=$EXPECT_REV" "$OUT/container-before.txt" || { echo "WRONG BUILD: $(cat "$OUT/container-before.txt")"; exit 3; }
  (cd "$DEPLOY" && ./stack.sh health) > "$OUT/preflight-health.txt" 2>&1 || { echo "PREFLIGHT FAIL: stack health"; exit 3; }
  curl -sf "$M/status" > "$OUT/status-start.json"
  curl -sf "$M/metrics" > "$OUT/metrics-start.txt"
  docker inspect rpg-gameserver > "$OUT/container-inspect.json"
  CID=$(docker inspect rpg-gameserver --format '{{.Id}}')
  CG=/sys/fs/cgroup/system.slice/docker-$CID.scope
  status_sampler  > "$OUT/status-1hz.ndjson" 2>/dev/null < /dev/null &
  echo $! > "$OUT/samplers.pid"
  metrics_sampler > "$OUT/metrics-60s.txt"   2>/dev/null < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  stats_sampler "$CG" > "$OUT/server-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  disown -a
  jq -c '{players_online,connections,entities,enemies_alive,sim_world_hz,sim_critical_hz,sim_background_hz,sealed_required,transport_key_configured,snapshot_trace_rows_written}' "$OUT/status-start.json"
  cat "$OUT/ready.txt" "$OUT/container-before.txt"
  ;;
stop)
  [ -n "$RUN_ID" ] || { echo "usage: server-arm.sh stop <run_id>" >&2; exit 2; }
  OUT="$BASE/$RUN_ID"
  curl -sf "$M/status"  > "$OUT/status-end.json"  || echo '{}' > "$OUT/status-end.json"
  curl -sf "$M/metrics" > "$OUT/metrics-end.txt"  || true
  { chronyc tracking; } > "$OUT/chrony-after.txt" 2>&1 || true
  netstat -su > "$OUT/netstat-su-after.txt" 2>&1 || true
  if [ -f "$OUT/samplers.pid" ]; then
    while read -r p; do pkill -P "$p" 2>/dev/null || true; kill "$p" 2>/dev/null || true; done < "$OUT/samplers.pid"
    rm -f "$OUT/samplers.pid"
  fi
  facts > "$OUT/container-after.txt"
  cotenants > "$OUT/cotenants-after.txt"
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  docker logs --since "$(cat "$OUT/recreate-utc.txt")" rpg-gameserver > "$OUT/gameserver.log" 2>&1 || true
  {
    echo "joined $(grep -c ' joined (total' "$OUT/gameserver.log" || true)"
    echo "left_saving_releasing $(grep -c 'left; saving and releasing' "$OUT/gameserver.log" || true)"
    echo "disconnected_holding $(grep -c 'disconnected, holding entity' "$OUT/gameserver.log" || true)"
    echo "kcp_dead_link $(grep -c 'closed: dead link' "$OUT/gameserver.log" || true)"
    echo "warn_or_error_lines $(grep -ciE 'warn|error|fail' "$OUT/gameserver.log" || true)"
  } > "$OUT/log-counts.txt"
  ( cd "$OUT/trace" && sha256sum trace.csv trace.csv.delivery.csv trace.csv.kcp.csv > "$OUT/trace-sha256.txt" 2>&1 ) || true
  gzip -9 -c "$OUT/trace/trace.csv.kcp.csv" > "$OUT/trace.csv.kcp.csv.gz" 2>/dev/null || true
  ls -la "$OUT" "$OUT/trace"
  cat "$OUT/container-after.txt" "$OUT/log-counts.txt" "$OUT/trace-sha256.txt"
  diff "$OUT/cotenants-before.txt" "$OUT/cotenants-after.txt" && echo cotenants-unchanged
  ;;
restore)
  OUTR="$BASE/restore-$(date -u +%Y%m%dT%H%M%SZ)"; mkdir -p "$OUTR"
  unset GAMESERVER_IMAGE SOAK_TRACE_DIR
  export GAMESERVER_SNAPSHOT_TRACE=
  dc plain up -d --no-deps --force-recreate gameserver-dotnet > "$OUTR/compose-up.log" 2>&1
  wait_ready "$OUTR/ready.txt" || exit 3
  W=$(curl -sf "$M/status" | jq -r '.snapshot_trace_rows_written')
  [ "$W" = "-1" ] || { echo "RESTORE FAIL: trace still on (snapshot_trace_rows_written=$W)"; exit 3; }
  (cd "$DEPLOY" && ./stack.sh health) > "$OUTR/health.txt" 2>&1 || { echo "RESTORE FAIL: stack health"; cat "$OUTR/health.txt"; exit 3; }
  facts | tee "$OUTR/container.txt"
  docker inspect rpg-gameserver --format 'image_id={{.Image}} public_addr={{range .Config.Env}}{{if eq (printf "%.23s" .) "GAMESERVER_PUBLIC_ADDR="}}{{.}}{{end}}{{end}}'
  echo "restore ok: trace off, stack health ok"
  ;;
*)
  echo "usage: server-arm.sh start <run_id> | stop <run_id> | restore" >&2; exit 2
  ;;
esac
