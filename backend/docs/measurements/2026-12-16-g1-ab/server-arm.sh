#!/usr/bin/env bash
# G1 A/B: server side of one run, on the dedicated server host (rpg-mmo-loadgen-i1, c7i-flex.large).
#
# Usage: server-arm.sh setup
#        server-arm.sh facts <out dir>
#        server-arm.sh start <run_id> <img a|c|b> <cpus|none>
#        server-arm.sh stop  <run_id>
#        server-arm.sh cleanup
#
# setup    stop the apt timers and unattended-upgrades, install docker.io, docker-buildx and jq
#          from apt (versions recorded by `facts`). Timers stay stopped through the timed cells.
# facts    host facts into <out dir>: kernel, cpu, memory, disk, docker, apt/timer state, chrony.
# start    recreate the game server container from g1ab/gameserver:<img> with `docker run`, wait
#          for /healthz, players_online 0, connections 0 and an advancing current_tick, then
#          start the samplers (status 1 Hz, filtered /metrics 1 Hz, docker stats and cgroup
#          cpu.stat about every 2 s, vmstat 1). cpus "none" drops --cpus (host-headroom cell).
# stop     final /status and /metrics, stop the samplers, container facts and log, then remove
#          the container so nothing runs between runs.
# cleanup  remove the container, shred the env file, start the apt timers again.
#
# The container env comes from $BASE/server.env (mode 0600, written by control.py with a random
# per-session JOIN_TOKEN_SECRET). Nothing here prints or copies a secret: container env is
# filtered to GAMESERVER_*, SIM_* and METRICS_ADDR.
set -euo pipefail
ACT="${1:-}"; ARG2="${2:-}"
BASE=/home/ubuntu/g1-ab
M=http://127.0.0.1:9101
NAME=g1ab-gs
ENVF="$BASE/server.env"

wait_ready() {
  local out="$1" a="" b="" pa ca ta pb cb tb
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
  docker inspect "$NAME" --format 'image={{.Image}} revision={{index .Config.Labels "org.opencontainers.image.revision"}} created={{.Created}} started={{.State.StartedAt}} finished={{.State.FinishedAt}} nanocpus={{.HostConfig.NanoCpus}} memory={{.HostConfig.Memory}} memswap={{.HostConfig.MemorySwap}} pids={{.HostConfig.PidsLimit}} readonly={{.HostConfig.ReadonlyRootfs}} capdrop={{.HostConfig.CapDrop}} user={{.Config.User}} oomkilled={{.State.OOMKilled}} restarts={{.RestartCount}} status={{.State.Status}} exitcode={{.State.ExitCode}}'
  docker inspect "$NAME" --format '{{range .Config.Env}}{{println .}}{{end}}' | grep -E '^(GAMESERVER_|SIM_|METRICS_ADDR)' | sort || true
}

cgroup_dir() {
  local cid="$1" p
  for p in "/sys/fs/cgroup/system.slice/docker-$cid.scope" "/sys/fs/cgroup/docker/$cid"; do
    if [ -r "$p/cpu.stat" ]; then echo "$p"; return 0; fi
  done
  return 1
}

chrony_snapshot() {
  if command -v chronyc > /dev/null 2>&1; then chronyc tracking 2>&1 | head -14 || true; else echo "chronyc unavailable"; timedatectl show -p NTPSynchronized 2>&1 || true; fi
}

# Top processes by CPU; head closing the pipe must not abort the script under pipefail.
topps() { ps -eo pid,user,pcpu,etimes,comm --sort=-pcpu | head -"$1" || true; }

# ---- hidden sampler loops: re-invoked by `start` under nohup so they survive the ssh session ----
if [ "$ACT" = _s_status ]; then
  while true; do
    curl -s --max-time 1 "$M/status" | jq -c --arg t "$(date -u +%FT%T.%3NZ)" '{t:$t,tick:.current_tick,hz:.achieved_tick_hz,players:.players_online,conn:.connections,entities:.entities,enemies:.enemies_alive,cap:.capacity,gathered:.snapshot_entities_gathered,shed:.snapshot_entities_shed,max_shed_age:.snapshot_max_shed_age,snap_bytes:.snapshot_bytes,send_dropped:.snapshot_send_dropped_oldest,kcp_retx:.kcp_segments_retransmitted,max_gap_ms:.snapshot_max_update_gap_ms,max_gather:.snapshot_max_gather,inputs_dropped:.inputs_dropped,hs_rej:.handshakes_rejected}' 2>/dev/null \
      || echo "{\"t\":\"$(date -u +%FT%TZ)\",\"status\":null}"
    sleep 1
  done
fi
if [ "$ACT" = _s_metrics ]; then
  while true; do
    echo "# t=$(date -u +%FT%T.%3NZ)"
    curl -s --max-time 1 "$M/metrics" | grep -E '^gameserver_(tick_duration_seconds_(bucket|sum|count)|tick_overruns_total|gc_|process_|achieved_tick_hz)' || true
    sleep 1
  done
fi
if [ "$ACT" = _s_docker ]; then
  while true; do
    echo "# t=$(date -u +%FT%T.%3NZ) load $(cut -d' ' -f1-3 /proc/loadavg)"
    docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' "$NAME" || true
  done
fi
if [ "$ACT" = _s_cpu ]; then
  CG="$ARG2"
  while true; do
    printf '%s %s\n' "$(date -u +%FT%T.%3NZ)" "$(tr '\n' ' ' < "$CG/cpu.stat")"
    sleep 2
  done
fi

if [ "$ACT" = setup ]; then
  sudo systemctl stop apt-daily.timer apt-daily-upgrade.timer || true
  sudo systemctl stop unattended-upgrades || true
  APT="sudo DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 -y"
  $APT update
  $APT install docker.io docker-buildx jq
  sudo systemctl enable --now docker
  sudo usermod -aG docker ubuntu
  mkdir -p "$BASE"
  echo setup-done
elif [ "$ACT" = facts ]; then
  OUT="$ARG2"; mkdir -p "$OUT"
  { uname -a; echo; lscpu | grep -E '^(Model name|CPU\(s\)|Thread|Core|Socket|Hypervisor)'; echo; free -m; echo; df -h /; echo; cat /etc/os-release | head -4; } > "$OUT/host-facts.txt" 2>&1
  { sudo docker version 2>&1; echo; sudo docker info 2>&1 | grep -E 'Server Version|Storage Driver|Cgroup|Operating System|Total Memory|CPUs' ; echo; dpkg -l docker.io docker-buildx jq 2>&1 | tail -3; } > "$OUT/docker-facts.txt" 2>&1
  { systemctl list-timers --all --no-pager 2>&1 | grep -E 'apt|NEXT' || true; systemctl is-active apt-daily.timer apt-daily-upgrade.timer unattended-upgrades 2>&1 || true; } > "$OUT/apt-state.txt"
  chrony_snapshot > "$OUT/chrony.txt"
  sudo docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' > "$OUT/docker-ps.txt" 2>&1 || true
  topps 15 > "$OUT/top.txt"
elif [ "$ACT" = start ]; then
  RUN_ID="$ARG2"; IMG="${3:?img a|c|b}"; CPUS="${4:?cpus or none}"
  OUT="$BASE/$RUN_ID"; mkdir -p "$OUT"
  docker rm -f "$NAME" > /dev/null 2>&1 || true
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  topps 12 > "$OUT/top-before.txt"
  chrony_snapshot > "$OUT/chrony-before.txt"
  cat /proc/loadavg > "$OUT/loadavg-before.txt"
  systemctl is-active apt-daily.timer apt-daily-upgrade.timer unattended-upgrades > "$OUT/apt-state-before.txt" 2>&1 || true
  CPUARG=()
  if [ "$CPUS" != none ]; then CPUARG=(--cpus "$CPUS"); fi
  RUNCMD=(docker run -d --name "$NAME" "${CPUARG[@]}" --memory 256m --pids-limit 256 --read-only
    --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m --cap-drop ALL --security-opt no-new-privileges:true
    --user 65532:65532 -p 9000:9000/udp -p 9101:9101/tcp --env-file "$ENVF" "g1ab/gameserver:$IMG")
  printf '%s\n' "${RUNCMD[*]}" > "$OUT/command-docker-run.txt"
  "${RUNCMD[@]}" > "$OUT/container-id.txt" 2> "$OUT/docker-run.err"
  wait_ready "$OUT/ready.txt" || true
  curl -sf "$M/status" > "$OUT/status-before.json" || echo '{}' > "$OUT/status-before.json"
  curl -sf "$M/metrics" > "$OUT/metrics-before.txt" || true
  container_facts > "$OUT/container-before.txt" || true
  CID=$(docker inspect "$NAME" --format '{{.Id}}')
  CG=$(cgroup_dir "$CID" || true)
  { echo "cgroup=${CG:-NOT FOUND}"; [ -n "$CG" ] && cat "$CG/cpu.max" 2>/dev/null || true; } > "$OUT/cgroup.txt"
  if [ -z "$CG" ]; then echo "cgroup directory not found for $CID" >&2; exit 5; fi
  nohup "$0" _s_status > "$OUT/status-1hz.ndjson" 2>/dev/null < /dev/null &
  echo $! > "$OUT/samplers.pid"
  nohup "$0" _s_metrics > "$OUT/metrics-1hz.log" 2>/dev/null < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup "$0" _s_docker > "$OUT/docker-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup "$0" _s_cpu "$CG" > "$OUT/cpu-stat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  jq -c '{players_online,connections,capacity,entities,current_tick,sealed_required,achieved_tick_hz,sim_critical_hz,sim_world_hz,aoi_radius,importance_profile}' "$OUT/status-before.json"
  cat "$OUT/ready.txt"
elif [ "$ACT" = stop ]; then
  RUN_ID="$ARG2"; OUT="$BASE/$RUN_ID"
  curl -sf "$M/status" > "$OUT/status-after.json" || echo '{}' > "$OUT/status-after.json"
  curl -sf "$M/metrics" > "$OUT/metrics-after.txt" || true
  while read -r p; do kill "$p" 2> /dev/null || true; done < "$OUT/samplers.pid"
  container_facts > "$OUT/container-after.txt" || true
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  topps 12 > "$OUT/top-after.txt"
  chrony_snapshot > "$OUT/chrony-after.txt"
  docker logs "$NAME" > "$OUT/gameserver.log.full" 2>&1 || true
  SZ=$(stat -c %s "$OUT/gameserver.log.full")
  if [ "$SZ" -gt 1000000 ]; then
    { head -c 500000 "$OUT/gameserver.log.full"; printf '\n[... truncated: full log was %s bytes; first and last 500000 bytes kept ...]\n' "$SZ"; tail -c 500000 "$OUT/gameserver.log.full"; } > "$OUT/gameserver.log"
  else
    mv "$OUT/gameserver.log.full" "$OUT/gameserver.log"
  fi
  rm -f "$OUT/gameserver.log.full" "$OUT/samplers.pid"
  cat "$OUT/container-after.txt"
  docker rm -f "$NAME" > /dev/null 2>&1 || true
elif [ "$ACT" = cleanup ]; then
  docker rm -f "$NAME" > /dev/null 2>&1 || true
  if [ -e "$ENVF" ]; then shred -u "$ENVF"; fi
  test ! -e "$ENVF" && echo env-file-shredded
  sudo systemctl start apt-daily.timer apt-daily-upgrade.timer || true
  systemctl is-active apt-daily.timer apt-daily-upgrade.timer || true
  sudo systemctl start unattended-upgrades
  systemctl is-active unattended-upgrades
else
  echo "usage: server-arm.sh setup | facts <out> | start <run_id> <img> <cpus|none> | stop <run_id> | cleanup" >&2; exit 2
fi
