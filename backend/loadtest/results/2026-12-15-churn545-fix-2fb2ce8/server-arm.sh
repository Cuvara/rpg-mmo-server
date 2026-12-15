#!/usr/bin/env bash
# #545 fix measurement (churn545, adapted from the graceful-544 script): server side of one cell, on the
# AWS test stack VM.
# Usage: server-arm.sh start <run_id> | stop <run_id>
#
# start  renew the deploy hold (only if it is ours), record map02 and co-tenant facts, docker restart
#        rpg-gameserver (stack configuration unchanged, enemy AI on as compose default), wait for /healthz,
#        players_online 0, connections 0, an advancing current_tick and stack.sh health OK, settle 20 s,
#        then start the samplers: /status 1 Hz, docker stats, cgroup cpu.stat, vmstat 1, and one persistent
#        psql session inside rpg-postgres-game (superuser, exempt from the gamestate limits) sampling
#        pg_stat_activity for role gamestate every 200 ms.
# stop   90 s post-run settle log (every 10 s), final /status and /metrics of both map servers, stop the
#        samplers, container facts, the game server log since the restart, log counts, and a CSV dump of
#        this run's player_states rows.
# Never prints or copies a secret. No address is written into an output file.
set -euo pipefail
ACT="$1"; RUN_ID="$2"
BASE=/home/ubuntu/churn545; OUT="$BASE/$RUN_ID"; DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
M=http://127.0.0.1:9101; M2=http://127.0.0.1:9103
HOLD=/var/lib/rpg-deploy-control/deploy-hold
PSQL=(docker exec -i rpg-postgres-game psql -X -q -U game -d gamestate)

cotenants() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^(rpg-tc-|studio-hub)' | sort); do
    docker inspect "$c" --format '{{.Name}} {{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} restarts={{.RestartCount}} started={{.State.StartedAt}}'
  done
}

facts() {
  for c in rpg-gameserver rpg-gameserver-map02 rpg-postgres-game; do
    docker inspect "$c" --format '{{.Name}} cid={{.Id}} image={{.Config.Image}} digest={{.Image}} rev={{index .Config.Labels "org.opencontainers.image.revision"}} started={{.State.StartedAt}} oomkilled={{.State.OOMKilled}} restarts={{.RestartCount}} status={{.State.Status}}'
  done
}

renew_hold() {
  # Renew only a hold this task owns; never overwrite another task's hold.
  if sudo -u gha-runner grep -qx 'task=churn545-measure' "$HOLD" 2>/dev/null; then
    sudo -u gha-runner sh -c 'umask 0027; printf "owner=%s\ntask=%s\nexpires=%s\n" "$2" "$3" "$4" > "$1"' \
      sh "$HOLD" run-lead-worker churn545-measure "$(date -u -d '+60 min' +%Y-%m-%dT%H:%M:%SZ)"
  else
    echo "HOLD NOT OURS OR ABSENT"; return 1
  fi
}

status_sampler() {
  while true; do
    curl -s --max-time 1 "$M/status" | jq -c --arg t "$(date -u +%FT%T.%3NZ)" \
      '{t:$t,tick:.current_tick,hz:.achieved_tick_hz,players:.players_online,conn:.connections,entities:.entities,enemies:.enemies_alive,saves_ok:.player_saves_ok,saves_err:.player_saves_error,saves_failed:.player_saves_failed,kills:.attack_kills}' \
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

ci_sampler() {
  # CPU of the self-hosted CI runner user (its jobs use a rootless dockerd that docker stats does not see).
  while true; do
    printf '%s ghrunner_pcpu_sum=%s procs=%s\n' "$(date -u +%FT%T.%3NZ)" \
      "$(ps -u ghrunner -o pcpu= 2>/dev/null | awk '{s+=$1} END {printf "%.1f", s}')" "$(ps -u ghrunner -o pid= 2>/dev/null | wc -l)"
    sleep 5
  done
}

ips_of() {
  docker inspect "$1" --format '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}'
}

pg_sampler_sql() {
  # Map the two map servers' container addresses to names inside SQL; the addresses stay out of the output.
  local a b
  a=$(ips_of rpg-gameserver | tr ' ' '\n' | grep -v '^$' | sed "s/.*/'&'/" | paste -sd, -)
  b=$(ips_of rpg-gameserver-map02 | tr ' ' '\n' | grep -v '^$' | sed "s/.*/'&'/" | paste -sd, -)
  cat <<SQL
set application_name = 'churn545-sampler';
\pset footer off
select to_char(clock_timestamp() at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') as t,
  count(*) filter (where usename = 'gamestate') as gs_total,
  count(*) filter (where usename = 'gamestate' and state = 'active') as gs_active,
  count(*) filter (where usename = 'gamestate' and state like 'idle%') as gs_idle,
  count(*) filter (where usename = 'gamestate' and host(client_addr) in ($a)) as gs_map01,
  count(*) filter (where usename = 'gamestate' and host(client_addr) in ($b)) as gs_map02,
  count(*) filter (where usename = 'gamestate' and coalesce(host(client_addr), '') not in ($a, $b)) as gs_other,
  count(*) filter (where datname = 'gamestate' and backend_type = 'client backend' and usename <> 'game') as db_nonsuper,
  (select rolconnlimit from pg_roles where rolname = 'gamestate') as role_limit
from pg_stat_activity
\watch i=0.2 c=9000
SQL
}

if [ "$ACT" = start ]; then
  mkdir -p "$OUT"
  renew_hold
  sudo -u gha-runner cat "$HOLD" > "$OUT/deploy-hold-before.txt"
  test ! -e /home/gha-runner/deploy-hold 2>/dev/null && echo "legacy hold absent" >> "$OUT/deploy-hold-before.txt" || true
  cotenants > "$OUT/cotenants-before.txt"
  ps -u ghrunner -o pid,etime,pcpu,comm 2>/dev/null > "$OUT/ci-procs-before.txt" || true
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  facts > "$OUT/containers-pre-restart.txt"
  (cd /home/ubuntu/rpg-mmo-server && git log -1 --format='%H %s' && git status --short --untracked-files=no) > "$OUT/server-checkout.txt"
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
  curl -sf "$M2/metrics" > "$OUT/metrics-map02-before.txt" || echo "map02 metrics unavailable" > "$OUT/metrics-map02-before.txt"
  facts > "$OUT/container-before.txt"
  CID=$(docker inspect rpg-gameserver --format '{{.Id}}')
  CG=/sys/fs/cgroup/system.slice/docker-$CID.scope
  pg_sampler_sql > "$OUT/.pg-sampler.sql"
  echo "t,gs_total,gs_active,gs_idle,gs_map01,gs_map02,gs_other,db_nonsuper,role_limit" > "$OUT/pg-gamestate-200ms.csv"
  nohup "${PSQL[@]}" -t -A -F, < "$OUT/.pg-sampler.sql" >> "$OUT/pg-gamestate-200ms.csv" 2> "$OUT/pg-sampler.err" &
  echo $! > "$OUT/samplers.pid"
  status_sampler > "$OUT/status-1hz.ndjson" 2>/dev/null < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  stats_sampler > "$OUT/docker-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  cpu_sampler "$CG" > "$OUT/cpu-stat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  ci_sampler > "$OUT/ci-runner-cpu.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  disown -a
  rm -f "$OUT/.pg-sampler.sql"
  jq -c '{players_online,connections,entities,enemies_alive,sim_world_hz,sim_critical_hz,sealed_required,player_saves_failed,enemy_ai}' "$OUT/status-before.json"
  cat "$OUT/ready.txt"
elif [ "$ACT" = stop ]; then
  renew_hold || true
  for i in $(seq 0 10 90); do
    echo "$(date -u +%FT%TZ) $(curl -s -m 5 "$M/status" | jq -c '{players_online,connections,entities,enemies_alive,player_saves_ok,player_saves_error,player_saves_failed}') $(curl -s -m 5 "$M/metrics" | grep -E '^gameserver_kcp_sessions ')"
    if [ "$i" -lt 90 ]; then sleep 10; fi
  done > "$OUT/settle.log"
  date -u +%FT%T.%3NZ > "$OUT/settle-end-utc.txt"
  curl -sf "$M/status" > "$OUT/status-after.json" || echo '{}' > "$OUT/status-after.json"
  curl -sf "$M/metrics" > "$OUT/metrics-after.txt" || true
  curl -sf "$M2/metrics" > "$OUT/metrics-map02-after.txt" || echo "map02 metrics unavailable" > "$OUT/metrics-map02-after.txt"
  # Stop the psql sampler from the server side (killing the docker exec client would not end it).
  echo "select pg_terminate_backend(pid) from pg_stat_activity where application_name = 'churn545-sampler';" \
    | "${PSQL[@]}" -At > "$OUT/pg-sampler-stop.txt" 2>&1 || true
  sleep 1
  while read -r p; do pkill -P "$p" 2>/dev/null || true; kill "$p" 2>/dev/null || true; done < "$OUT/samplers.pid"
  rm -f "$OUT/samplers.pid"
  facts > "$OUT/container-after.txt"
  cotenants > "$OUT/cotenants-after.txt"
  ps -u ghrunner -o pid,etime,pcpu,comm 2>/dev/null > "$OUT/ci-procs-after.txt" || true
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  sudo -u gha-runner cat "$HOLD" > "$OUT/deploy-hold-after.txt" 2>&1 || echo "no hold" > "$OUT/deploy-hold-after.txt"
  docker logs --since "$(cat "$OUT/restart-utc.txt")" rpg-gameserver > "$OUT/gameserver.log" 2>&1 || true
  printf '%s\n' "\\copy (select user_id,map_id,x,y,hp,max_hp,updated_at from player_states where user_id like 'lt-${RUN_ID}-%' order by user_id) to stdout csv header" \
    | "${PSQL[@]}" > "$OUT/player-states.csv"
  date -u +%FT%T.%3NZ > "$OUT/player-states-dump-utc.txt"
  L="$OUT/gameserver.log"
  {
    echo "joined $(grep -c ' joined (total' "$L" || true)"
    echo "reconnected_hold_cancelled $(grep -c 'reconnected, hold cancelled' "$L" || true)"
    echo "disconnected_holding $(grep -c 'disconnected, holding entity' "$L" || true)"
    echo "left_saving_releasing $(grep -c 'left; saving and releasing' "$L" || true)"
    echo "kcp_dead_link $(grep -c 'closed: dead link' "$L" || true)"
    echo "hold_state_hold $(grep -c 'hold_state kind=hold' "$L" || true)"
    echo "hold_state_release $(grep -c 'hold_state kind=release' "$L" || true)"
    echo "failed_save_lines $(grep -c 'Failed to save player' "$L" || true)"
    echo "save_retry_lines $(grep -cE 'Failed to save player [^ ]+ on removal \(attempt [0-9]+/[0-9]+\); retrying' "$L" || true)"
    echo "save_final_failure_lines $(grep -cE 'Failed to save player [^ ]+ on removal after [0-9]+ attempts; giving up' "$L" || true)"
    echo "raw_53300_lines $(grep -c '53300' "$L" || true)"
    echo "raw_too_many_connections_lines $(grep -ci 'too many connections' "$L" || true)"
    echo "hold_expired_lines $(grep -ci 'expired' "$L" || true)"
    echo "player_states_rows $(($(wc -l < "$OUT/player-states.csv") - 1))"
  } > "$OUT/log-counts.txt"
  cat "$OUT/container-after.txt" "$OUT/log-counts.txt"
  diff "$OUT/cotenants-before.txt" "$OUT/cotenants-after.txt" && echo cotenants-unchanged
else
  echo "usage: server-arm.sh start|stop <run_id>" >&2; exit 2
fi
