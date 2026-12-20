#!/usr/bin/env bash
# Alloc reservation fix G6: server side of one cell, on the AWS test stack VM (adapted from churn545/server-arm.sh).
# Usage: server-arm.sh start <run_id>
#        server-arm.sh stop  <run_id> <generator start ISO UTC> <generator end ISO UTC>
#
# start  renew the deploy hold (only if it is ours), record container facts (every rpg-* container), the
#        gateway's limiter env and compose config hash, wait until players_online, connections and
#        gateway_connections_active read 0, store gateway and map-server /metrics, then start the samplers:
#        docker stats of every running container (3 s pause), /status 1 Hz, vmstat 1, CI-runner-user CPU.
# stop   10 s settle, /metrics after, Prometheus quantiles over the generator window, stop the samplers,
#        container facts after, gateway log since the cell start (addresses masked), docker-stats summary.
# Never prints or copies a secret. No address is written into an output file.
set -euo pipefail
ACT="$1"; RUN_ID="$2"
BASE=/home/ubuntu/alloc-reserve-fix-g6; OUT="$BASE/$RUN_ID"
M=http://localhost:9101; M2=http://localhost:9103; GW=http://localhost:9102; P=http://localhost:9090
HOLD=/var/lib/rpg-deploy-control/deploy-hold
TASK=alloc-reserve-fix

mask() { sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g'; }

renew_hold() {
  if sudo -u gha-runner grep -qx "task=$TASK" "$HOLD" 2>/dev/null; then
    sudo -u gha-runner sh -c 'umask 0027; printf "owner=%s\ntask=%s\nexpires=%s\nnote=%s\n" "$2" "$3" "$4" "$5" > "$1"' \
      sh "$HOLD" run-lead-worker "$TASK" "$(date -u -d '+45 min' +%Y-%m-%dT%H:%M:%SZ)" "Alloc reservation fix G6 measurement"
  else
    echo "HOLD NOT OURS OR ABSENT"; return 1
  fi
}

facts() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^rpg-' | grep -v '^rpg-tc-' | sort); do
    docker inspect "$c" --format '{{.Name}} cid={{printf "%.12s" .Id}} image={{.Config.Image}} digest={{.Image}} started={{.State.StartedAt}} oomkilled={{.State.OOMKilled}} restarts={{.RestartCount}} status={{.State.Status}} cpus={{.HostConfig.NanoCpus}} mem={{.HostConfig.Memory}}'
  done
}

gateway_conf() {
  docker inspect rpg-gateway --format '{{range .Config.Env}}{{println .}}{{end}}' | grep -E '^GATEWAY_(CONN_RATE_PER_MIN|CONN_BURST|TLS_CERT|TLS_KEY)=' | sort
  docker inspect rpg-gateway --format 'config_hash={{index .Config.Labels "com.docker.compose.config-hash"}} image={{.Image}} started={{.State.StartedAt}}'
  docker logs rpg-gateway 2>&1 | grep -E '"msg":"(starting gateway|gateway listening)"' | tail -2 | mask
}

cotenants() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^(rpg-tc-|studio-hub)' | sort); do
    docker inspect "$c" --format '{{.Name}} {{.State.Status}} restarts={{.RestartCount}} started={{.State.StartedAt}}'
  done
}

status_sampler() {
  while true; do
    curl -s --max-time 1 "$M/status" | jq -c --arg t "$(date -u +%FT%T.%3NZ)" \
      '{t:$t,tick:.current_tick,hz:.achieved_tick_hz,players:.players_online,conn:.connections,entities:.entities,enemies:.enemies_alive}' \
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

ci_sampler() {
  while true; do
    printf '%s ghrunner_pcpu_sum=%s procs=%s\n' "$(date -u +%FT%T.%3NZ)" \
      "$(ps -u ghrunner,gha-runner -o pcpu= 2>/dev/null | awk '{s+=$1} END {printf "%.1f", s}')" "$(ps -u ghrunner,gha-runner -o pid= 2>/dev/null | wc -l)"
    sleep 5
  done
}

# Added after the first 100-player admission failure. Read only: do not prune or
# delete reservations. Expected diagnostic: 50 registered + 50 reservations =
# capacity 100; admitted membership reconciles committed and pending users.
allocation_sampler() {
  local lua='local t=redis.call("TIME"); local now=tonumber(t[1])*1000+math.floor(tonumber(t[2])/1000); return cjson.encode({registry_players=tonumber(redis.call("HGET","servers:id:gs-dotnet-map_01","player_count") or "0"), capacity=tonumber(redis.call("HGET","servers:id:gs-dotnet-map_01","capacity") or "0"), active_reservations=redis.call("ZCOUNT","alloc:slots:cuvara:gs-dotnet-map_01",now,"+inf"), slot_members=redis.call("ZCARD","alloc:slots:cuvara:gs-dotnet-map_01"), admitted=redis.call("SCARD","servers:admitted:cuvara:gs-dotnet-map_01"), slots_ttl_ms=redis.call("PTTL","alloc:slots:cuvara:gs-dotnet-map_01")})'
  while true; do
    printf '%s ' "$(date -u +%FT%T.%3NZ)"
    docker exec rpg-redis redis-cli --raw EVAL "$lua" 0
    sleep 1
  done
}

prom_q() {
  # $1 query, $2 eval time (unix) -> one line "<value>"
  curl -s --max-time 10 "$P/api/v1/query" --data-urlencode "query=$1" --data-urlencode "time=$2" \
    | jq -r '.data.result[0].value[1] // "none"'
}

if [ "$ACT" = start ]; then
  mkdir -p "$OUT"
  renew_hold
  date -u +%FT%T.%3NZ > "$OUT/server-arm-start-utc.txt"
  sudo -u gha-runner cat "$HOLD" > "$OUT/deploy-hold-before.txt"
  test ! -e /home/gha-runner/deploy-hold && echo "legacy hold absent" >> "$OUT/deploy-hold-before.txt" || true
  cotenants > "$OUT/cotenants-before.txt"
  ps -u ghrunner,gha-runner -o user,pid,etime,pcpu,comm 2>/dev/null > "$OUT/ci-procs-before.txt" || true
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  facts > "$OUT/containers-before.txt"
  gateway_conf > "$OUT/gateway-conf-before.txt"
  (cd /home/ubuntu/rpg-mmo-server && git log -1 --format='%H %s' && git status --short --untracked-files=no) > "$OUT/server-checkout.txt"
  ok=0
  for _ in $(seq 1 90); do
    s=$(curl -sf "$M/status" | jq -r '[.players_online,.connections]|@tsv' 2>/dev/null || true)
    g=$(curl -sf "$GW/metrics" | awk '$1=="gateway_connections_active"{print $2}' || true)
    if [ "$s" = "$(printf '0\t0')" ] && [ "$g" = 0 ]; then ok=1; break; fi
    sleep 2
  done
  echo "ready=$ok status=[$s] gateway_connections_active=$g" > "$OUT/ready.txt"
  if [ "$ok" != 1 ]; then cat "$OUT/ready.txt"; exit 3; fi
  curl -sf "$M/status" > "$OUT/status-before.json"
  curl -sf "$M/metrics" > "$OUT/metrics-map01-before.txt"
  curl -sf "$M2/metrics" > "$OUT/metrics-map02-before.txt" || echo "map02 metrics unavailable" > "$OUT/metrics-map02-before.txt"
  curl -sf "$GW/metrics" > "$OUT/gateway-metrics-before.txt"
  if docker inspect rpg-gateway-ag6f >/dev/null 2>&1; then curl -sf http://localhost:19102/metrics > "$OUT/gateway2-metrics-before.txt"; fi
  : > "$OUT/samplers.pid"
  status_sampler > "$OUT/status-1hz.ndjson" 2>/dev/null < /dev/null & echo $! >> "$OUT/samplers.pid"
  stats_sampler > "$OUT/docker-stats.log" 2>&1 < /dev/null & echo $! >> "$OUT/samplers.pid"
  vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null & echo $! >> "$OUT/samplers.pid"
  ci_sampler > "$OUT/ci-runner-cpu.log" 2>&1 < /dev/null & echo $! >> "$OUT/samplers.pid"
  case "$RUN_ID" in *-p100-*) allocation_sampler > "$OUT/allocation-state-1hz.ndjson" 2>&1 < /dev/null & echo $! >> "$OUT/samplers.pid" ;; esac
  disown -a
  jq -c '{players_online,connections,entities,enemies_alive,capacity,sim_world_hz,sim_critical_hz,sealed_required,enemy_ai}' "$OUT/status-before.json"
  cat "$OUT/ready.txt"
elif [ "$ACT" = stop ]; then
  GSTART="$3"; GEND="$4"
  renew_hold || true
  sleep 10
  date -u +%FT%T.%3NZ > "$OUT/server-arm-stop-utc.txt"
  curl -sf "$M/status" > "$OUT/status-after.json" || echo '{}' > "$OUT/status-after.json"
  curl -sf "$M/metrics" > "$OUT/metrics-map01-after.txt" || true
  curl -sf "$M2/metrics" > "$OUT/metrics-map02-after.txt" || echo "map02 metrics unavailable" > "$OUT/metrics-map02-after.txt"
  curl -sf "$GW/metrics" > "$OUT/gateway-metrics-after.txt" || true
  if docker inspect rpg-gateway-ag6f >/dev/null 2>&1; then curl -sf http://localhost:19102/metrics > "$OUT/gateway2-metrics-after.txt"; fi
  # Prometheus cross-check: the window is the generator start to its end plus one scrape interval,
  # evaluated after the next scrape has landed.
  sleep 31
  # Baseline D4 fixed up front: include two scrapes before the first login.
  s=$(date -u -d "$GSTART" +%s); e=$(date -u -d "$GEND" +%s); w=$(( e - s + 60 )); t=$(( e + 30 ))
  {
    echo "window_s=$w eval_unix=$t generator_start=$GSTART generator_end=$GEND scrape_interval=15s"
    for h in gateway_auth_duration_seconds gateway_session_setup_duration_seconds; do
      for q in 0.5 0.95 0.99; do
        echo "$h q=$q $(prom_q "histogram_quantile($q, sum by (le) (increase(${h}_bucket{result=\"ok\",job=\"gateway-container\"}[${w}s])))" "$t")"
      done
      echo "$h ok_count_increase $(prom_q "sum(increase(${h}_count{result=\"ok\"}[${w}s]))" "$t")"
      echo "$h non_ok_count_increase $(prom_q "sum(increase(${h}_count{result!=\"ok\"}[${w}s]))" "$t")"
      echo "$h ok_le_0.1_increase $(prom_q "sum(increase(${h}_bucket{result=\"ok\",le=\"0.1\"}[${w}s]))" "$t")"
    done
    echo "gateway_rate_limited_total increase $(prom_q "sum(increase(gateway_rate_limited_total[${w}s]))" "$t")"
    echo "up_gateway_container $(prom_q 'up{job="gateway-container"}' "$t")"
  } > "$OUT/prometheus-quantiles.txt"
  while read -r p; do kill "$p" 2>/dev/null || true; done < "$OUT/samplers.pid"
  rm -f "$OUT/samplers.pid"
  facts > "$OUT/containers-after.txt"
  gateway_conf > "$OUT/gateway-conf-after.txt"
  cotenants > "$OUT/cotenants-after.txt"
  ps -u ghrunner,gha-runner -o user,pid,etime,pcpu,comm 2>/dev/null > "$OUT/ci-procs-after.txt" || true
  docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  sudo -u gha-runner cat "$HOLD" > "$OUT/deploy-hold-after.txt" 2>&1 || echo "no hold" > "$OUT/deploy-hold-after.txt"
  docker logs --since "$(cat "$OUT/server-arm-start-utc.txt")" rpg-gateway 2>&1 | mask > "$OUT/gateway.log" || true
  cat "$OUT/prometheus-quantiles.txt"
  diff -q "$OUT/containers-before.txt" "$OUT/containers-after.txt" > /dev/null \
    && echo containers-unchanged || echo CONTAINERS-CHANGED
  diff "$OUT/cotenants-before.txt" "$OUT/cotenants-after.txt" > /dev/null && echo cotenants-unchanged || echo COTENANTS-CHANGED
else
  echo "usage: server-arm.sh start|stop <run_id> [gen start] [gen end]" >&2; exit 2
fi
