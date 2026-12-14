#!/usr/bin/env bash
# Graceful churn re-run after #544 (copied from the churn-546 script): server side of one cell, on the server VM (the AWS test stack VM).
# Usage: server-arm.sh start <run_id> | stop <run_id>
#
# start  docker restart rpg-gameserver (the stack's own configuration, enemy AI on as compose
#        default, nothing overridden), wait for /healthz, players_online 0, connections 0 and an
#        advancing current_tick, stack.sh health OK, settle 20 s for the idle enemy population,
#        then start the samplers (/status 1 Hz, docker stats, cgroup cpu.stat, vmstat 1).
# stop   a 90 s post-run settle log (every 10 s), final /status and /metrics, stop the samplers,
#        container facts, co-tenant state and the game server log since the restart.
# Never prints or copies a secret.
set -euo pipefail
ACT="$1"; RUN_ID="$2"
BASE=/home/ubuntu/churn544; OUT="$BASE/$RUN_ID"; DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
M=http://127.0.0.1:9101

cotenants() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^(rpg-tc-|studio-hub)' | sort); do
    docker inspect "$c" --format '{{.Name}} {{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} restarts={{.RestartCount}} started={{.State.StartedAt}}'
  done
}

facts() {
  docker inspect rpg-gameserver --format 'image={{.Config.Image}} digest={{.Image}} started={{.State.StartedAt}} oomkilled={{.State.OOMKilled}} restarts={{.RestartCount}} status={{.State.Status}}'
}

status_sampler() {
  while true; do
    curl -s --max-time 1 "$M/status" | jq -c --arg t "$(date -u +%FT%T.%3NZ)" \
      '{t:$t,tick:.current_tick,hz:.achieved_tick_hz,players:.players_online,conn:.connections,entities:.entities,enemies:.enemies_alive,saves_ok:.player_saves_ok,saves_err:.player_saves_error,kills:.attack_kills}' \
      2>/dev/null || echo '{"status":null}'
    sleep 1
  done
}

stats_sampler() {
  while true; do
    echo "# t=$(date -u +%FT%T.%3NZ) load $(cut -d' ' -f1-3 /proc/loadavg)"
    docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}'
    sleep 3
  done
}

cpu_sampler() {
  local cg="$1"
  while true; do
    printf '%s %s\n' "$(date -u +%FT%T.%3NZ)" "$(tr '\n' ' ' < "$cg/cpu.stat")"
    sleep 2
  done
}

if [ "$ACT" = start ]; then
  mkdir -p "$OUT"
  cotenants > "$OUT/cotenants-before.txt"
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  (cd /home/ubuntu/rpg-mmo-server && git log -1 --format='%H %s') > "$OUT/server-checkout.txt"
  date -u +%FT%T.%3NZ > "$OUT/restart-utc.txt"
  docker restart rpg-gameserver > /dev/null
  for _ in $(seq 1 90); do curl -sf "$M/healthz" > /dev/null 2>&1 && break; sleep 1; done
  ok=0; a=""; b=""
  for _ in $(seq 1 60); do
    a=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    sleep 1
    b=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    if [ -n "$a" ] && [ -n "$b" ]; then
      read -r pa ca ta <<< "$a"; read -r pb cb tb <<< "$b"
      if [ "$pb" = 0 ] && [ "$cb" = 0 ] && [ "$tb" -gt "$ta" ]; then
        ok=1; echo "ready players_online=$pb connections=$cb current_tick $ta -> $tb" > "$OUT/ready.txt"; break
      fi
    fi
  done
  if [ "$ok" != 1 ]; then echo "NOT READY: $a / $b" > "$OUT/ready.txt"; cat "$OUT/ready.txt"; exit 3; fi
  (cd "$DEPLOY" && ./stack.sh health) > "$OUT/preflight-health.txt" 2>&1 || { echo "PREFLIGHT FAIL: stack health"; exit 3; }
  sleep 20
  curl -sf "$M/status" > "$OUT/status-before.json"
  curl -sf "$M/metrics" > "$OUT/metrics-before.txt"
  facts > "$OUT/container-before.txt"
  CID=$(docker inspect rpg-gameserver --format '{{.Id}}')
  CG=/sys/fs/cgroup/system.slice/docker-$CID.scope
  status_sampler > "$OUT/status-1hz.ndjson" 2>/dev/null < /dev/null &
  echo $! > "$OUT/samplers.pid"
  stats_sampler > "$OUT/docker-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  cpu_sampler "$CG" > "$OUT/cpu-stat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  disown -a
  jq -c '{players_online,connections,entities,enemies_alive,sim_world_hz,sim_critical_hz,sealed_required}' "$OUT/status-before.json"
  cat "$OUT/ready.txt"
elif [ "$ACT" = stop ]; then
  for i in $(seq 0 10 90); do
    echo "$(date -u +%FT%TZ) $(curl -s -m 5 "$M/status" | jq -c '{players_online,connections,entities,enemies_alive}') $(curl -s -m 5 "$M/metrics" | grep -E '^gameserver_kcp_sessions ')"
    if [ "$i" -lt 90 ]; then sleep 10; fi
  done > "$OUT/settle.log"
  curl -sf "$M/status" > "$OUT/status-after.json" || echo '{}' > "$OUT/status-after.json"
  curl -sf "$M/metrics" > "$OUT/metrics-after.txt" || true
  while read -r p; do pkill -P "$p" 2>/dev/null || true; kill "$p" 2>/dev/null || true; done < "$OUT/samplers.pid"
  rm -f "$OUT/samplers.pid"
  facts > "$OUT/container-after.txt"
  cotenants > "$OUT/cotenants-after.txt"
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  docker logs --since "$(cat "$OUT/restart-utc.txt")" rpg-gameserver > "$OUT/gameserver.log" 2>&1 || true
  {
    echo "joined $(grep -c ' joined (total' "$OUT/gameserver.log")"
    echo "reconnected_hold_cancelled $(grep -c 'reconnected, hold cancelled' "$OUT/gameserver.log")"
    echo "disconnected_holding $(grep -c 'disconnected, holding entity' "$OUT/gameserver.log")"
    echo "left_saving_releasing $(grep -c 'left; saving and releasing' "$OUT/gameserver.log")"
    echo "kcp_dead_link $(grep -c 'closed: dead link' "$OUT/gameserver.log")"
    echo "hold_state_hold $(grep -c 'hold_state kind=hold' "$OUT/gameserver.log")"
    echo "hold_state_release $(grep -c 'hold_state kind=release' "$OUT/gameserver.log")"
    echo "save_failed_on_removal $(grep -c 'Failed to save player' "$OUT/gameserver.log")"
    echo "hold_expired_lines $(grep -ci 'expired' "$OUT/gameserver.log")"
  } > "$OUT/log-counts.txt"
  if [ "$(stat -c %s "$OUT/gameserver.log")" -gt 3000000 ]; then gzip -9 "$OUT/gameserver.log"; fi
  cat "$OUT/container-after.txt" "$OUT/log-counts.txt"
  diff "$OUT/cotenants-before.txt" "$OUT/cotenants-after.txt" && echo cotenants-unchanged
else
  echo "usage: server-arm.sh start|stop <run_id>" >&2; exit 2
fi
