#!/usr/bin/env bash
# Adapted from the 2026-12-21 server arm (2026-12-14 before it). No server shaping or cotenant changes.
set -euo pipefail
ACT=$1; RUN_ID=${2:-session}
BASE=/home/ubuntu/g5-dc1-cells-20261222; OUT=$BASE/evidence/$RUN_ID
DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
M=http://127.0.0.1:9101
mkdir -p "$OUT"
facts() {
  docker inspect rpg-gameserver rpg-gameserver-map02 --format '{{.Name}} id={{.Id}} image={{.Image}} started={{.State.StartedAt}} restarts={{.RestartCount}} oom={{.State.OOMKilled}} status={{.State.Status}} quota={{.HostConfig.NanoCpus}}'
}
cotenants() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^(rpg-tc-|studio-hub|rpg-gameserver-map02|rpgt-)' | sort); do
    docker inspect "$c" --format '{{.Name}} {{.Id}} {{.State.StartedAt}} {{.RestartCount}} {{.State.Status}}'
  done
}
burnin() {
  systemctl is-active rpg-burn-in-collect.timer
  systemctl show rpg-burn-in-collect.timer -p ActiveState -p SubState -p ActiveEnterTimestamp
}
if [[ $ACT == snapshot ]]; then
  facts > "$BASE/evidence/session-container-before.txt"
  cotenants > "$BASE/evidence/session-cotenants-before.txt"
  burnin > "$BASE/evidence/session-burnin-before.txt"
  tc qdisc show > "$BASE/evidence/server-netem-before.txt"
  test ! -e /sys/class/net/ifb0
  curl -sf "$M/status" > "$BASE/evidence/session-status.json"
elif [[ $ACT == verify ]]; then
  actual=$(docker inspect rpg-gameserver --format '{{.Image}}')
  [[ $actual == "$(cat "$BASE/original-image")" ]]
  printf 'retained_original_image=%s\n' "$actual"
  facts > "$BASE/evidence/session-container-after.txt"
  cat "$BASE/evidence/session-container-after.txt"
  cotenants > "$BASE/evidence/session-cotenants-after.txt"
  diff "$BASE/evidence/session-cotenants-before.txt" "$BASE/evidence/session-cotenants-after.txt"
  echo cotenants-unchanged
  burnin > "$BASE/evidence/session-burnin-after.txt"
  diff "$BASE/evidence/session-burnin-before.txt" "$BASE/evidence/session-burnin-after.txt"
  echo burnin-timer-unchanged
  tc qdisc show > "$BASE/evidence/server-netem-after.txt"
  test ! -e /sys/class/net/ifb0
  # Docker restart can regenerate host veth names while keeping container ids.
  # Preserve that diff; the cleanup requirement is absence of shaping/ifb0.
  diff "$BASE/evidence/server-netem-before.txt" "$BASE/evidence/server-netem-after.txt" > "$BASE/evidence/server-qdiscs-diff.txt" || true
  ! grep -Eq 'qdisc (netem|ingress|clsact) ' "$BASE/evidence/server-netem-after.txt"
  echo server-netem-absent-ifb0-absent
  cd "$DEPLOY"; ./stack.sh health
elif [[ $ACT == start ]]; then
  cotenants > "$OUT/cotenants-before.txt"
  burnin > "$OUT/burnin-before.txt"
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
  jq -e '.players_online==0 and .connections==0' "$OUT/status-before.json" >/dev/null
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
  jq -c '{players_online,connections,sim_world_hz,sim_critical_hz,sealed_required,enemy_ai,capacity,snapshot_budget_bytes}' "$OUT/status-before.json"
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
  burnin > "$OUT/burnin-after.txt"
  docker logs --since "$(cat "$OUT/restart-utc.txt")" rpg-gameserver > "$OUT/gameserver.log" 2>&1
  diff "$OUT/container-before.txt" "$OUT/container-after.txt"
  diff "$OUT/cotenants-before.txt" "$OUT/cotenants-after.txt"
  diff "$OUT/burnin-before.txt" "$OUT/burnin-after.txt"
  echo identities-cotenants-and-burnin-unchanged
else exit 2; fi
