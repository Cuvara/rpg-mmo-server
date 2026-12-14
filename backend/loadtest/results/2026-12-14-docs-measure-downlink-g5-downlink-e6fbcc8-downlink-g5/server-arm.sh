#!/usr/bin/env bash
# Runs only on the server. No shaping or changes to cotenants.
set -euo pipefail
ACT=$1; RUN_ID=${2:-session}
BASE=/home/ubuntu/downlink-g5; OUT=$BASE/evidence/$RUN_ID
DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
M=http://127.0.0.1:9101
mkdir -p "$OUT"
facts() {
  docker inspect rpg-gameserver rpg-gameserver-map02 --format '{{.Name}} id={{.Id}} image={{.Image}} started={{.State.StartedAt}} restarts={{.RestartCount}} oom={{.State.OOMKilled}} status={{.State.Status}} quota={{.HostConfig.NanoCpus}}'
}
cotenants() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^(rpg-tc-|studio-hub)' | sort); do
    docker inspect "$c" --format '{{.Name}} {{.Id}} {{.State.StartedAt}} {{.RestartCount}} {{.State.Status}}'
  done
}
compose() {
  cd "$DEPLOY"
  # Exact existing file set comes from container labels, without printing environment.
  files=$(docker inspect rpg-gameserver --format '{{index .Config.Labels "com.docker.compose.project.config_files"}}')
  args=(); IFS=, read -ra paths <<< "$files"
  for f in "${paths[@]}"; do args+=(-f "$f"); done
  project=$(docker inspect rpg-gameserver --format '{{index .Config.Labels "com.docker.compose.project"}}')
  if [[ ${1:-} == restore ]]; then
    # Pin only map_01 to its original immutable image; do not move the shared :dev tag.
    printf 'services:\n  gameserver-dotnet:\n    image: %s\n' "$(cat "$BASE/original-image")" > "$BASE/restore.yaml"
    args+=(-f "$BASE/restore.yaml")
  fi
  printf 'compose_project=%s\ncompose_files=%s\n' "$project" "$files"
  docker compose -p "$project" "${args[@]}" up -d --no-deps --no-build --force-recreate gameserver-dotnet
}
if [[ $ACT == swap ]]; then
  facts > "$BASE/evidence/session-container-before.txt"
  cotenants > "$BASE/evidence/session-cotenants-before.txt"
  compose
  sleep 15
  facts > "$BASE/evidence/session-container-swapped.txt"
  curl -sf "$M/status" > "$BASE/evidence/session-status.json"
elif [[ $ACT == restore ]]; then
  compose restore
  sleep 20
  actual=$(docker inspect rpg-gameserver --format '{{.Image}}')
  [[ $actual == "$(cat "$BASE/original-image")" ]]
  printf 'restored_image=%s\n' "$actual"
  facts
  cotenants > "$BASE/evidence/session-cotenants-after.txt"
  diff "$BASE/evidence/session-cotenants-before.txt" "$BASE/evidence/session-cotenants-after.txt"
  echo cotenants-unchanged
  cd "$DEPLOY"; ./stack.sh health
  sudo -u gha-runner rm /home/gha-runner/deploy-hold
  sudo -u gha-runner test ! -e /home/gha-runner/deploy-hold && echo deploy-hold-absent
  tc qdisc show
elif [[ $ACT == start ]]; then
  cotenants > "$OUT/cotenants-before.txt"
  date -u +%FT%T.%3NZ > "$OUT/restart-utc.txt"
  docker restart rpg-gameserver >/dev/null
  ready=0
  for _ in {1..90}; do
    if curl -sf --max-time 3 "$M/status" > "$OUT/ready-a.json"; then
      sleep 1
      curl -sf --max-time 3 "$M/status" > "$OUT/ready-b.json" || continue
      if jq -e --slurp '.[1].players_online==0 and .[1].connections==0 and (.[1].current_tick>.[0].current_tick)' "$OUT/ready-a.json" "$OUT/ready-b.json" >/dev/null; then ready=1; break; fi
    fi
    sleep 1
  done
  [[ $ready == 1 ]]
  (cd "$DEPLOY" && ./stack.sh health) > "$OUT/preflight-health.txt" 2>&1
  sleep 20
  curl -sf "$M/status" > "$OUT/status-before.json"
  curl -sf "$M/metrics" > "$OUT/metrics-before.txt"
  facts > "$OUT/container-before.txt"
  CID=$(docker inspect rpg-gameserver --format '{{.Id}}')
  CG=/sys/fs/cgroup/system.slice/docker-$CID.scope
  (
    while true; do
      t=$(date -u +%FT%T.%3NZ)
      curl -sf -m 3 "$M/status" | jq -c --arg t "$t" '. + {sample_utc:$t}' || echo '{"status":null}'
      sleep 1
    done
  ) > "$OUT/status-1hz.ndjson" 2>&1 </dev/null & echo $! > "$OUT/samplers.pid"
  (
    while true; do
      printf '# %s\n' "$(date -u +%FT%T.%3NZ)"
      curl -sf -m 3 "$M/metrics" || echo '# scrape-failed'
      sleep 2
    done
  ) > "$OUT/metrics-2s.txt" 2>&1 </dev/null & echo $! >> "$OUT/samplers.pid"
  (
    while true; do
      printf '# %s\n' "$(date -u +%FT%T.%3NZ)"
      docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' rpg-gameserver
      sleep 2
    done
  ) > "$OUT/docker-stats.log" 2>&1 </dev/null & echo $! >> "$OUT/samplers.pid"
  (
    while true; do
      printf '%s %s\n' "$(date -u +%FT%T.%3NZ)" "$(tr '\n' ' ' < "$CG/cpu.stat")"
      sleep 2
    done
  ) > "$OUT/cpu-stat.log" 2>&1 </dev/null & echo $! >> "$OUT/samplers.pid"
  vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 </dev/null & echo $! >> "$OUT/samplers.pid"
  disown -a
  jq -c '{players_online,connections,sim_world_hz,sim_critical_hz,sealed_required,enemy_ai,capacity}' "$OUT/status-before.json"
elif [[ $ACT == stop ]]; then
  for i in $(seq 0 10 90); do
    printf '%s ' "$(date -u +%FT%T.%3NZ)"
    curl -sf -m 5 "$M/status" | jq -c '{players_online,connections,entities,enemies_alive}'
    curl -sf -m 5 "$M/metrics" | grep -E '^gameserver_kcp_sessions ' || true
    [[ $i == 90 ]] || sleep 10
  done > "$OUT/settle.log"
  curl -sf "$M/status" > "$OUT/status-after.json"
  curl -sf "$M/metrics" > "$OUT/metrics-after.txt"
  while read -r p; do pkill -P "$p" 2>/dev/null || true; kill "$p" 2>/dev/null || true; done < "$OUT/samplers.pid"
  rm "$OUT/samplers.pid"
  facts > "$OUT/container-after.txt"
  cotenants > "$OUT/cotenants-after.txt"
  docker logs --since "$(cat "$OUT/restart-utc.txt")" rpg-gameserver > "$OUT/gameserver.log" 2>&1
  diff "$OUT/container-before.txt" "$OUT/container-after.txt"
  diff "$OUT/cotenants-before.txt" "$OUT/cotenants-after.txt"
  echo identities-and-cotenants-unchanged
else exit 2; fi
