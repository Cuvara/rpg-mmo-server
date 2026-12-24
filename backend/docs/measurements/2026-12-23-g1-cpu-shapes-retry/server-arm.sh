#!/usr/bin/env bash
# g1-retry (2026-12-23): server side of one run. Copy of 2026-12-23-g1-cpu-shapes/server-arm.sh
# adapted to the retry record backend/docs/measurements/2026-12-23-g1-cpu-shapes-retry.md.
# Runs on the server host of the arm: the shared test VM (m7i-flex.large) in the primary arm and
# for the arm gate, the separate host (c7i-flex.large) in the reversal arm.
#
# Usage: server-arm.sh setup <image id> <private addr>   session dir, image facts, random env files
#        server-arm.sh facts                              host and image facts into evidence/session
#        server-arm.sh start <run_id> <cpus> <memory>     recreate g1cs-gs, wait ready, write ready.txt
#        server-arm.sh gate  <run_id> <attempt>           20 s settle: vmstat 1 x21 + loadavg (host gate)
#        server-arm.sh sample <run_id>                    start the samplers (after the gate passed)
#        server-arm.sh stop  <run_id>                     final reads, stop samplers, logs, remove g1cs-gs
#        server-arm.sh cotenants <file>                   co-tenant state (name id state health restarts started)
#        server-arm.sh demote                             reversal only, on the shared VM: remove g1cs-gs and
#                                                         shred both env files; the session dir stays as the
#                                                         generator session dir
#        server-arm.sh cleanup                            remove g1cs-gs, shred env files, remove the session dir
#
# Only our own container (g1cs-gs), our session dir and our env files are created or removed.
# The stack's rpg-gameserver (compose project rpg-mmo-meta, burn-in) is never touched.
# Docker runs without sudo where the user is in the docker group (shared VM), else with sudo
# (separate host, as 2026-12-16-g1-ab/server-arm.sh).
# Secrets: JOIN_TOKEN_SECRET and JWT_SECRET are generated here from /dev/urandom into mode-0600
# files; nothing prints them. Container env is read back filtered to GAMESERVER_*, SIM_*, METRICS_ADDR.
set -euo pipefail
ACT="${1:-}"; ARG2="${2:-}"; ARG3="${3:-}"; ARG4="${4:-}"
BASE=/home/ubuntu/g1-cpu-shapes-retry-20261223
EV="$BASE/evidence"
NAME=g1cs-gs
ENVF="$BASE/server.env"
GENF="$BASE/gen.env"
UDP_PORT=9600
MET_PORT=9601
M="http://127.0.0.1:$MET_PORT"
if docker info > /dev/null 2>&1; then D=(docker); else D=(sudo -n docker); fi

cotenants() {
  # Every container on the host except ours; one inspect call.
  local ids
  ids=$("${D[@]}" ps -aq)
  [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086
  "${D[@]}" inspect $ids --format '{{.Name}} {{.Id}} {{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} restarts={{.RestartCount}} started={{.State.StartedAt}} oom={{.State.OOMKilled}}' 2> /dev/null \
    | grep -v "^/$NAME " | sort || true
}

container_facts() {
  "${D[@]}" inspect "$NAME" --format 'image={{.Image}} revision={{index .Config.Labels "org.opencontainers.image.revision"}} created={{.Created}} started={{.State.StartedAt}} finished={{.State.FinishedAt}} nanocpus={{.HostConfig.NanoCpus}} memory={{.HostConfig.Memory}} memswap={{.HostConfig.MemorySwap}} pids={{.HostConfig.PidsLimit}} readonly={{.HostConfig.ReadonlyRootfs}} capdrop={{.HostConfig.CapDrop}} user={{.Config.User}} oomkilled={{.State.OOMKilled}} restarts={{.RestartCount}} status={{.State.Status}} exitcode={{.State.ExitCode}}'
  "${D[@]}" inspect "$NAME" --format '{{range .Config.Env}}{{println .}}{{end}}' | grep -E '^(GAMESERVER_|SIM_|METRICS_ADDR)' | sort || true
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

topps() { ps -eo pid,user,pcpu,etimes,comm --sort=-pcpu | head -"$1" || true; }

wait_ready() {
  local out="$1" a="" b="" pa ca ta pb cb tb
  for _ in $(seq 1 90); do curl -sf "$M/healthz" > /dev/null 2>&1 && break; sleep 1; done
  for _ in $(seq 1 60); do
    a=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2> /dev/null || true)
    sleep 1
    b=$(curl -sf "$M/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2> /dev/null || true)
    if [ -n "$a" ] && [ -n "$b" ]; then
      read -r pa ca ta <<< "$a"; read -r pb cb tb <<< "$b"
      if [ "$pb" = 0 ] && [ "$cb" = 0 ] && [ "$tb" -gt "$ta" ]; then
        echo "ready players_online=$pb connections=$cb current_tick $ta -> $tb" > "$out"; return 0
      fi
    fi
  done
  echo "NOT READY: $a / $b" > "$out"; return 1
}

# ---- hidden sampler loops, re-invoked under nohup so they survive the ssh session ----
if [ "$ACT" = _s_status ]; then
  while true; do
    curl -s --max-time 1 "$M/status" | jq -c --arg t "$(date -u +%FT%T.%3NZ)" '{t:$t,tick:.current_tick,hz:.achieved_tick_hz,players:.players_online,conn:.connections,entities:.entities,enemies:.enemies_alive,cap:.capacity,gathered:.snapshot_entities_gathered,shed:.snapshot_entities_shed,snap_bytes:.snapshot_bytes,send_dropped:.snapshot_send_dropped_oldest,kcp_retx:.kcp_segments_retransmitted,max_gather:.snapshot_max_gather,inputs_dropped:.inputs_dropped,hs_rej:.handshakes_rejected}' 2> /dev/null \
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
    # docker stats --no-stream itself takes about 2 s: no extra sleep (about one sample per 2 s).
    "${D[@]}" stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' "$NAME" || true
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
  IMG="${ARG2:?image id}"; PRIV="${ARG3:?server private addr}"
  test ! -e "$BASE"
  mkdir -p "$EV/session"; chmod 700 "$BASE"
  # Ports must be free (UDP 9600, TCP 9601) and our container absent.
  if ss -Hlun "sport = :$UDP_PORT" | grep -q .; then echo "BLOCKED: UDP $UDP_PORT in use" >&2; exit 75; fi
  if ss -Hltn "sport = :$MET_PORT" | grep -q .; then echo "BLOCKED: TCP $MET_PORT in use" >&2; exit 75; fi
  if "${D[@]}" inspect "$NAME" > /dev/null 2>&1; then echo "BLOCKED: $NAME already exists" >&2; exit 75; fi
  "${D[@]}" image inspect "$IMG" --format 'id={{.Id}} revision={{index .Config.Labels "org.opencontainers.image.revision"}} repodigests={{json .RepoDigests}} created={{.Created}}' > "$EV/session/image.txt"
  "${D[@]}" inspect rpg-gameserver --format 'stack_image={{.Image}} nanocpus={{.HostConfig.NanoCpus}} memory={{.HostConfig.Memory}}' > "$EV/session/stack-gameserver.txt" 2> /dev/null \
    || echo 'stack_image=absent (no rpg-gameserver on this host)' > "$EV/session/stack-gameserver.txt"
  echo "$IMG" > "$BASE/image-id"
  umask 077
  JOIN=$(head -c 32 /dev/urandom | base64 | tr -d '\n=+/')
  JWT=$(head -c 32 /dev/urandom | base64 | tr -d '\n=+/')
  {
    printf '%s\n' GAMESERVER_ADDR=:9000 METRICS_ADDR=:9101 GAMESERVER_MODE=map GAMESERVER_MAP_ID=map_01 \
      GAMESERVER_ID=gs-dotnet-map_01 GAMESERVER_SEALED=require GAMESERVER_ENEMIES=true \
      GAMESERVER_AOI_RADIUS=50 GAMESERVER_IMPORTANCE=legacy GAMESERVER_REPLICATION_SCHEDULE=off \
      GAMESERVER_FIELD_DELTA=on SIM_CRITICAL_HZ=60 SIM_WORLD_HZ=15 SIM_BACKGROUND_HZ=5 \
      GAMESERVER_KCP_MAX_SESSIONS_PER_IP=4096 GAMESERVER_LOG_FORMAT=json GAMESERVER_LOG_LEVEL=Information \
      GAMESERVER_CAPACITY=450 "GAMESERVER_PUBLIC_ADDR=$PRIV:$UDP_PORT"
    printf 'JOIN_TOKEN_SECRET=%s\n' "$JOIN"
  } > "$ENVF"
  printf 'JWT_SECRET=%s\nJOIN_TOKEN_SECRET=%s\n' "$JWT" "$JOIN" > "$GENF"
  unset JOIN JWT
  chmod 600 "$ENVF" "$GENF"
  printf 'server.env mode=%s lines=%s; gen.env mode=%s lines=%s; values not recorded\n' \
    "$(stat -c %a "$ENVF")" "$(wc -l < "$ENVF")" "$(stat -c %a "$GENF")" "$(wc -l < "$GENF")" > "$EV/session/env-files.txt"
  cat "$EV/session/env-files.txt"
  cat "$EV/session/image.txt"
elif [ "$ACT" = facts ]; then
  OUT="$EV/session"; mkdir -p "$OUT"
  { uname -a; echo; lscpu | grep -E '^(Model name|CPU\(s\)|Thread|Core|Socket|Hypervisor)'; echo; free -m; echo; df -h /; echo; head -4 /etc/os-release; } > "$OUT/host-facts.txt" 2>&1
  { "${D[@]}" version --format '{{.Server.Version}}' 2>&1; "${D[@]}" info 2>&1 | grep -E 'Server Version|Storage Driver|Cgroup|CPUs|Total Memory' || true; } > "$OUT/docker-facts.txt"
  chrony_snapshot > "$OUT/chrony.txt"
  cotenants > "$OUT/cotenants.txt"
  topps 15 > "$OUT/top.txt"
  cat /proc/loadavg > "$OUT/loadavg.txt"
  echo facts-done
elif [ "$ACT" = cotenants ]; then
  cotenants > "${ARG2:?file}"
elif [ "$ACT" = start ]; then
  RUN_ID="${ARG2:?run id}"; CPUS="${ARG3:?cpus}"; MEM="${ARG4:?memory}"
  OUT="$EV/$RUN_ID"; mkdir -p "$OUT"
  test -s "$ENVF"
  IMG=$(cat "$BASE/image-id")
  "${D[@]}" rm -f "$NAME" > /dev/null 2>&1 || true
  cotenants > "$OUT/cotenants-before.txt"
  topps 12 > "$OUT/top-before.txt"
  chrony_snapshot > "$OUT/chrony-before.txt"
  cat /proc/loadavg > "$OUT/loadavg-before.txt"
  date -u +%FT%T.%3NZ > "$OUT/container-start-utc.txt"
  RUNCMD=("${D[@]}" run -d --name "$NAME" --cpus "$CPUS" --memory "$MEM" --pids-limit 256 --read-only
    --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m --cap-drop ALL --security-opt no-new-privileges:true
    --user 65532:65532 -p "$UDP_PORT:9000/udp" -p "127.0.0.1:$MET_PORT:9101/tcp" --env-file "$ENVF" "$IMG")
  printf '%s\n' "${RUNCMD[*]}" > "$OUT/command-docker-run.txt"
  "${RUNCMD[@]}" > "$OUT/container-id.txt" 2> "$OUT/docker-run.err"
  wait_ready "$OUT/ready.txt" || true
  curl -sf "$M/status" > "$OUT/status-before.json" || echo '{}' > "$OUT/status-before.json"
  container_facts > "$OUT/container-before.txt" || true
  CID=$("${D[@]}" inspect "$NAME" --format '{{.Id}}')
  CG=$(cgroup_dir "$CID" || true)
  { echo "cgroup=${CG:-NOT FOUND}"; [ -n "$CG" ] && cat "$CG/cpu.max" "$CG/memory.max" 2> /dev/null || true; } > "$OUT/cgroup.txt"
  if [ -z "$CG" ]; then echo "cgroup directory not found" >&2; exit 5; fi
  jq -c '{players_online,connections,capacity,entities,current_tick,sealed_required,achieved_tick_hz,sim_critical_hz,sim_world_hz,aoi_radius,importance_profile,processor_count}' "$OUT/status-before.json"
  cat "$OUT/ready.txt"
elif [ "$ACT" = gate ]; then
  # Pre-run host gate: 20 s settle measured with vmstat (21 lines -> 20 one-second samples after the first).
  RUN_ID="${ARG2:?run id}"; N="${ARG3:-1}"; OUT="$EV/$RUN_ID"; mkdir -p "$OUT"
  vmstat -t 1 21 > "$OUT/gate-$N-vmstat.log"
  cat /proc/loadavg > "$OUT/gate-$N-loadavg.txt"
  curl -sf "$M/status" | jq -c '{players_online,connections,current_tick}' > "$OUT/gate-$N-status.json" || echo '{}' > "$OUT/gate-$N-status.json"
  cat "$OUT/gate-$N-vmstat.log" "$OUT/gate-$N-loadavg.txt" "$OUT/gate-$N-status.json"
elif [ "$ACT" = sample ]; then
  RUN_ID="${ARG2:?run id}"; OUT="$EV/$RUN_ID"
  CG=$(sed -n 's/^cgroup=//p' "$OUT/cgroup.txt" | head -1)
  curl -sf "$M/metrics" > "$OUT/metrics-before.txt" || true
  nohup "$0" _s_status > "$OUT/status-1hz.ndjson" 2> /dev/null < /dev/null &
  echo $! > "$OUT/samplers.pid"
  nohup "$0" _s_metrics > "$OUT/metrics-1hz.log" 2> /dev/null < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup "$0" _s_docker > "$OUT/docker-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup "$0" _s_cpu "$CG" > "$OUT/cpu-stat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  date -u +%FT%T.%3NZ > "$OUT/samplers-start-utc.txt"
  echo samplers-started
elif [ "$ACT" = stop ]; then
  RUN_ID="${ARG2:?run id}"; OUT="$EV/$RUN_ID"
  curl -sf "$M/status" > "$OUT/status-after.json" || echo '{}' > "$OUT/status-after.json"
  curl -sf "$M/metrics" > "$OUT/metrics-after.txt" || true
  if [ -f "$OUT/samplers.pid" ]; then
    while read -r p; do pkill -P "$p" 2> /dev/null || true; kill "$p" 2> /dev/null || true; done < "$OUT/samplers.pid"
  fi
  container_facts > "$OUT/container-after.txt" || true
  cotenants > "$OUT/cotenants-after.txt"
  topps 12 > "$OUT/top-after.txt"
  chrony_snapshot > "$OUT/chrony-after.txt"
  cat /proc/loadavg > "$OUT/loadavg-after.txt"
  "${D[@]}" logs "$NAME" > "$OUT/gameserver.log.full" 2>&1 || true
  SZ=$(stat -c %s "$OUT/gameserver.log.full")
  if [ "$SZ" -gt 1000000 ]; then
    { head -c 500000 "$OUT/gameserver.log.full"; printf '\n[... truncated: full log was %s bytes; first and last 500000 bytes kept ...]\n' "$SZ"; tail -c 500000 "$OUT/gameserver.log.full"; } > "$OUT/gameserver.log"
  else
    mv "$OUT/gameserver.log.full" "$OUT/gameserver.log"
  fi
  rm -f "$OUT/gameserver.log.full" "$OUT/samplers.pid"
  "${D[@]}" rm -f "$NAME" > /dev/null 2>&1 || true
  date -u +%FT%T.%3NZ > "$OUT/container-removed-utc.txt"
  head -1 "$OUT/container-after.txt"
  # deviation 4 (2026-12-23 12:07Z): blank lines ignored; an empty host wrote "" before and "\n" after.
  if diff -q <(cut -d' ' -f1-7 "$OUT/cotenants-before.txt" | sed '/^$/d') <(cut -d' ' -f1-7 "$OUT/cotenants-after.txt" | sed '/^$/d') > /dev/null; then
    echo cotenants-unchanged
  else
    echo COTENANTS-CHANGED
    diff <(cut -d' ' -f1-7 "$OUT/cotenants-before.txt") <(cut -d' ' -f1-7 "$OUT/cotenants-after.txt") || true
  fi
elif [ "$ACT" = demote ]; then
  # Reversal arm, shared VM only: the arm-gate container and the shared VM's env files go; the
  # evidence and the session dir stay (the shared VM becomes the generator host).
  "${D[@]}" rm -f "$NAME" > /dev/null 2>&1 || true
  if "${D[@]}" inspect "$NAME" > /dev/null 2>&1; then echo "container-still-present"; exit 1; fi
  echo container-absent
  for f in "$ENVF" "$GENF"; do if [ -e "$f" ]; then shred -u "$f"; fi; done
  test ! -e "$ENVF" && test ! -e "$GENF" && echo env-files-shredded
  rm -f "$BASE/image-id"
  echo demoted
elif [ "$ACT" = cleanup ]; then
  "${D[@]}" rm -f "$NAME" > /dev/null 2>&1 || true
  if "${D[@]}" inspect "$NAME" > /dev/null 2>&1; then echo "container-still-present"; exit 1; fi
  echo container-absent
  for f in "$ENVF" "$GENF"; do if [ -e "$f" ]; then shred -u "$f"; fi; done
  test ! -e "$ENVF" && test ! -e "$GENF" && echo env-files-shredded
  # The session dir is removed only after `fetch` copied the evidence (driver order).
  rm -rf -- "$BASE"
  test ! -e "$BASE" && echo session-dir-absent
  if ss -Hlun "sport = :$UDP_PORT" | grep -q .; then echo "udp-$UDP_PORT-still-bound"; exit 1; fi
  echo "udp-$UDP_PORT-free"
else
  echo "usage: server-arm.sh setup <image> <addr> | facts | start <run> <cpus> <mem> | gate <run> <n> | sample <run> | stop <run> | cotenants <file> | demote | cleanup" >&2
  exit 2
fi
