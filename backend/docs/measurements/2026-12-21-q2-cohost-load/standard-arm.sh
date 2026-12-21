#!/usr/bin/env bash
# Tenant density: server side, on the dedicated host (rpg-mmo-loadgen-i1, c7i-flex.large).
#
# Usage: server-arm.sh setup
#        server-arm.sh facts <out dir>
#        server-arm.sh images-check
#        server-arm.sh tenant-up <tenant id>
#        server-arm.sh ports <tenant id>
#        server-arm.sh secrets <tenant id>
#        server-arm.sh run-start <run id> <tenant id>...
#        server-arm.sh run-stop <run id>
#        server-arm.sh teardown
#        server-arm.sh cleanup
#
# setup      stop the apt timers and unattended-upgrades; install jq and the Docker Compose plugin.
#            First try Ubuntu's docker-compose-v2 next to the installed docker.io; if the tenant
#            scripts' compose calls (`config --environment`, `config --format json`) do not work
#            with it, switch to Docker's official packages as RUNBOOK-CLOUD-VM section 2 and the
#            isolation r4 drill did. Records which path was taken. Lists the images present before
#            the session (cleanup removes only images that were not there).
# tenant-up  provision (dry run, then --apply), start (dry run, then --apply) with the real tenant
#            scripts from the session's checkout ($SRC/backend/deploy), then wait until the six
#            services run (health "healthy" where a healthcheck exists) and the game server's
#            /status reads players_online 0, connections 0 and an advancing tick. Evidence in
#            $BASE/tenants/<id>/.
# ports      "<id> <gateway tcp> <game udp> <game metrics> <nakama http>" from the tenant registry.
# secrets    the two values the generator needs (JOIN_TOKEN_SECRET, TRANSPORT_KEY) on stdout, read
#            from the tenant env file without sourcing it. Called only by control.py, which pipes
#            them straight into a mode-0600 file on the generator; they are never written to a log.
# run-start  clean-start check of every listed tenant, then the samplers (host-sampler.py 1 Hz,
#            docker stats loop, vmstat 1) and before-facts.
# run-stop   stop the samplers, after-facts (containers, disk, process RSS by command, dmesg OOM
#            lines, chrony).
# teardown   for every registered test tenant, newest first: stop --apply, deprovision --apply,
#            purge --waiver --apply; then verify no container, volume, network or registry row is
#            left. Evidence in $BASE/teardown/.
# cleanup    remove the images this session added, restart the apt timers, remove $BASE.
#            Called only after control.py pulled the evidence.
set -euo pipefail
LOOPBACK="${RPG_LOOPBACK_HOST:-localhost}"
ACT="${1:-}"
shift || true
BASE=/home/ubuntu/q2co-session3-fb78ea4
SRC="$BASE/src"
DEPLOY="$SRC/backend/deploy"
TENANT="$DEPLOY/tenant/tenant.sh"
STATE="$DEPLOY/tenant/state"
WAIVER=q2-cohost-load-test-tenant
TEST_ID_RE='^q2co$'

utc() { date -u +%FT%T.%3NZ; }
topps() { ps -eo pid,user,pcpu,rss,etimes,comm --sort=-pcpu | head -"$1" || true; }
chrony_snapshot() {
  if command -v chronyc > /dev/null 2>&1; then chronyc tracking 2>&1 | head -14 || true; else echo "chronyc unavailable"; timedatectl show -p NTPSynchronized 2>&1 || true; fi
}
# Process memory grouped by command (KiB RSS and count): explains the part of a tenant's footprint
# that `docker stats` does not show (containerd-shim, docker-proxy, dockerd, containerd).
rss_by_comm() {
  ps -eo rss=,comm= | awk '{r[$2]+=$1; c[$2]++} END {for (k in r) printf "%s rss_kib=%d count=%d\n", k, r[k], c[k]}' | sort || true
}
container_facts() {
  local ids
  ids=$(docker ps -aq)
  [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086
  docker inspect $ids --format 'name={{.Name}} project={{index .Config.Labels "com.docker.compose.project"}} service={{index .Config.Labels "com.docker.compose.service"}} status={{.State.Status}} restarts={{.RestartCount}} oomkilled={{.State.OOMKilled}} started={{.State.StartedAt}} exit={{.State.ExitCode}} image={{.Image}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' \
    | sed 's#name=/#name=#' | sort
}
tenant_port() {  # <id> <index in the 18-port block>
  awk -F '\t' -v n="tenant-$1" '$1 == n {print $5}' "$STATE/tenants.tsv" | cut -d, -f"$(( $2 + 1 ))"
}
env_value() {  # <file> <key>: last active assignment, never sourced
  awk -F= -v k="$2" '$0 ~ "^[[:space:]]*"k"=" {sub("^[[:space:]]*"k"=", ""); v=$0} END {print v}' "$1"
}
check_id() { [[ $1 =~ $TEST_ID_RE ]] || { echo "refusing non-test tenant id: $1" >&2; exit 2; }; }

ready_one() {  # <metrics port>: two /status reads 1 s apart, players 0, connections 0, tick advancing
  local m="http://$LOOPBACK:$1" a b
  for _ in $(seq 1 120); do
    a=$(curl -sf --max-time 2 "$m/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    sleep 1
    b=$(curl -sf --max-time 2 "$m/status" | jq -r '[.players_online,.connections,.current_tick]|@tsv' 2>/dev/null || true)
    if [ -n "$a" ] && [ -n "$b" ]; then
      read -r _ _ ta <<< "$a"; read -r pb cb tb <<< "$b"
      if [ "$pb" = 0 ] && [ "$cb" = 0 ] && [ "$tb" -gt "$ta" ]; then echo "ok players_online=$pb connections=$cb tick $ta->$tb"; return 0; fi
    fi
  done
  echo "NOT READY: $a / $b"; return 1
}

case "$ACT" in
setup)
  sudo systemctl stop apt-daily.timer apt-daily-upgrade.timer || true
  sudo systemctl stop unattended-upgrades || true
  APT="sudo DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 -y"
  mkdir -p "$BASE"
  # Never overwrite a baseline on a setup retry after an import.
  if [ ! -f "$BASE/images-before-session.txt" ]; then
    docker image ls --no-trunc --format '{{.Repository}}:{{.Tag}} {{.ID}}' 2>/dev/null | sort > "$BASE/images-before-session.tmp" \
      || sudo docker image ls --no-trunc --format '{{.Repository}}:{{.Tag}} {{.ID}}' | sort > "$BASE/images-before-session.tmp"
    mv "$BASE/images-before-session.tmp" "$BASE/images-before-session.txt"
  fi
  $APT update
  $APT install jq openssl python3 curl
  if ! command -v docker > /dev/null; then $APT install docker.io; fi
  path=ubuntu-docker-compose-v2
  $APT install docker-compose-v2 || path=failed
  probe_dir=$(mktemp -d)
  printf 'services:\n  probe:\n    image: busybox\n    profiles: ["realtime"]\n' > "$probe_dir/c.yml"
  printf 'BIND_INTERNAL=%s\n' "$LOOPBACK" > "$probe_dir/e.env"
  if [ "$path" = failed ] || ! sudo docker compose -f "$probe_dir/c.yml" --env-file "$probe_dir/e.env" --profile realtime config --environment > /dev/null 2>&1 \
     || ! sudo docker compose -f "$probe_dir/c.yml" --env-file "$probe_dir/e.env" --profile realtime config --format json > /dev/null 2>&1; then
    path=docker-official-repo
    $APT remove docker-compose-v2 || true
    $APT remove docker.io containerd runc || true
    sudo install -m 0755 -d /etc/apt/keyrings
    sudo curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
    sudo chmod a+r /etc/apt/keyrings/docker.asc
    echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu noble stable" | sudo tee /etc/apt/sources.list.d/docker.list > /dev/null
    $APT update
    $APT install docker-ce docker-ce-cli containerd.io docker-compose-plugin
  fi
  sudo systemctl enable --now docker
  sudo usermod -aG docker ubuntu
  sudo docker compose -f "$probe_dir/c.yml" --env-file "$probe_dir/e.env" --profile realtime config --environment > /dev/null
  rm -rf "$probe_dir"
  echo "compose-path=$path"
  sudo docker compose version
  echo setup-done
  ;;
facts)
  OUT="$1"; mkdir -p "$OUT"
  { uname -a; echo; lscpu | grep -E '^(Model name|CPU\(s\)|Thread|Core|Socket|Hypervisor)'; echo; free -m; echo; df -Pm /; echo; cat /proc/meminfo | head -20; echo; cat /etc/os-release | head -4; } > "$OUT/host-facts.txt" 2>&1
  { docker version 2>&1; echo; docker compose version 2>&1; echo; docker info 2>&1 | grep -E 'Server Version|Storage Driver|Cgroup|Operating System|Total Memory|CPUs|Docker Root Dir|Userland|Logging Driver'; echo; dpkg -l docker.io docker-ce docker-compose-v2 docker-compose-plugin containerd containerd.io 2>/dev/null | grep '^ii' || true; } > "$OUT/docker-facts.txt" 2>&1
  { systemctl is-active apt-daily.timer apt-daily-upgrade.timer unattended-upgrades 2>&1 || true; } > "$OUT/apt-state.txt"
  docker image ls --format '{{.Repository}}:{{.Tag}} {{.ID}} {{.Size}}' | sort > "$OUT/images.txt" 2>&1 || true
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' > "$OUT/docker-ps.txt" 2>&1 || true
  cat /etc/docker/daemon.json > "$OUT/daemon-json.txt" 2>&1 || echo "no /etc/docker/daemon.json" > "$OUT/daemon-json.txt"
  chrony_snapshot > "$OUT/chrony.txt"
  topps 15 > "$OUT/top.txt"
  rss_by_comm > "$OUT/rss-by-comm.txt"
  ;;
images-check)
  # The five images the tenant stack resolves (dry-run evidence, record 2.5) must be present.
  python3 "$BASE/image-tools.py" check || exit 4
  test -s "$DEPLOY/modules/nakama.so" && echo "nakama.so sha256=$(sha256sum "$DEPLOY/modules/nakama.so" | cut -d' ' -f1)" || { echo "MISSING modules/nakama.so"; exit 4; }
  df -Pm /
  ;;
tenant-up)
  ID="$1"; check_id "$ID"
  OUT="$BASE/tenants/$ID"; mkdir -p "$OUT"
  cd "$DEPLOY"
  { echo "t=$(utc)"; grep -E '^(MemTotal|MemAvailable)' /proc/meminfo; df -Pm /; } > "$OUT/before.txt"
  bash "$TENANT" provision "$ID" > "$OUT/provision-dry.txt" 2>&1
  bash "$TENANT" provision "$ID" --apply > "$OUT/provision-apply.txt" 2>&1
  bash "$TENANT" start "$ID" > "$OUT/start-dry.txt" 2>&1
  t0=$(date +%s.%N)
  rc=0
  bash "$TENANT" start "$ID" --apply > "$OUT/start-apply.txt" 2>&1 || rc=$?
  echo "$rc" > "$OUT/start-exit.txt"
  if [ "$rc" != 0 ]; then echo "start --apply failed ($rc)"; tail -20 "$OUT/start-apply.txt"; exit 5; fi
  # Wait for the six long-running services: running, and healthy where a healthcheck exists.
  ok=0
  for _ in $(seq 1 150); do
    rows=$(docker ps -a --filter "label=com.docker.compose.project=rpg-t-$ID" --format '{{.Label "com.docker.compose.service"}} {{.State}} {{.Status}}')
    n_run=$(printf '%s\n' "$rows" | awk '$2 == "running"' | grep -vc 'health: starting\|unhealthy' || true)
    if [ "$n_run" -ge 7 ]; then ok=1; break; fi
    sleep 2
  done
  printf '%s\n' "$rows" > "$OUT/services.txt"
  if [ "$ok" != 1 ]; then echo "tenant $ID services not up within 300 s"; cat "$OUT/services.txt"; exit 6; fi
  MP=$(tenant_port "$ID" 3); MP2=$(tenant_port "$ID" 19)
  ready_one "$MP" > "$OUT/ready-map01.txt" || { cat "$OUT/ready-map01.txt"; exit 7; }
  ready_one "$MP2" > "$OUT/ready-map02.txt" || { cat "$OUT/ready-map02.txt"; exit 7; }
  t1=$(date +%s.%N)
  echo "start_to_ready_s=$(echo "$t1 - $t0" | bc 2>/dev/null || awk -v a="$t0" -v b="$t1" 'BEGIN {print b-a}')" > "$OUT/times.txt"
  bash "$TENANT" status "$ID" --json > "$OUT/status.json" 2>&1 || true
  docker ps -a --filter "label=com.docker.compose.project=rpg-t-$ID" --format '{{.Names}} {{.Image}} {{.Status}}' > "$OUT/compose-ps.txt"
  docker inspect "rpgt-$ID-gameserver" --format '{{range .Config.Env}}{{println .}}{{end}}' | grep -E '^(GAMESERVER_|SIM_)' | sort > "$OUT/gameserver-env.txt" || true
  { curl -sf "http://$LOOPBACK:$MP/status"; curl -sf "http://$LOOPBACK:$MP2/status"; } | jq -sc '[.[] | {map_id,sealed_required,sim_critical_hz,sim_world_hz,aoi_radius,importance_profile,capacity,entities,enemies_alive}]' > "$OUT/status-config.json" || true
  { echo "t=$(utc)"; grep -E '^(MemTotal|MemAvailable)' /proc/meminfo; df -Pm /; } > "$OUT/after.txt"
  cat "$OUT/ready.txt" "$OUT/times.txt"
  ;;
ports)
  ID="$1"; check_id "$ID"
  echo "$ID $(tenant_port "$ID" 0) $(tenant_port "$ID" 2) $(tenant_port "$ID" 3) $(tenant_port "$ID" 8)"
  ;;
secrets)
  ID="$1"; check_id "$ID"
  F="$STATE/env/$ID.env"
  test -r "$F" || { echo "no env file for $ID" >&2; exit 3; }
  printf 'JOIN_TOKEN_SECRET=%s\nTRANSPORT_KEY=%s\n' "$(env_value "$F" JOIN_TOKEN_SECRET)" "$(env_value "$F" TRANSPORT_KEY)"
  ;;
run-start)
  RUN_ID="$1"; shift
  OUT="$BASE/runs/$RUN_ID"; mkdir -p "$OUT"
  : > "$OUT/tenants.tsv"
  for ID in "$@"; do check_id "$ID"; echo "$ID-map01 $(tenant_port "$ID" 3)" >> "$OUT/tenants.tsv"; echo "$ID-map02 $(tenant_port "$ID" 19)" >> "$OUT/tenants.tsv"; done
  python3 -c 'import json,sys; print(json.dumps({"run": sys.argv[1], "n": len(sys.argv) - 2, "tenants": sys.argv[2:]}))' "$RUN_ID" "$@" > "$OUT/run-meta.json"
  container_facts > "$OUT/containers-before.txt"
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  df -Pm / > "$OUT/disk-before.txt"
  rss_by_comm > "$OUT/rss-by-comm-before.txt"
  topps 15 > "$OUT/top-before.txt"
  chrony_snapshot > "$OUT/chrony-before.txt"
  # Clean start: every tenant at players 0 / connections 0 with an advancing tick.
  allok=true
  echo '{' > "$OUT/ready.parts"
  while read -r ID MP; do
    if r=$(ready_one "$MP"); then :; else allok=false; fi
    printf '"%s": "%s",\n' "$ID" "$r" >> "$OUT/ready.parts"
  done < "$OUT/tenants.tsv"
  python3 - "$OUT" "$allok" << 'PY'
import json, sys, pathlib
out = pathlib.Path(sys.argv[1])
lines = [l.rstrip(",\n") for l in (out / "ready.parts").read_text().splitlines()[1:] if l.strip()]
tenants = json.loads("{" + ",".join(lines) + "}") if lines else {}
(out / "ready.json").write_text(json.dumps({"ok": sys.argv[2] == "true", "tenants": tenants}) + "\n")
PY
  rm -f "$OUT/ready.parts"
  nohup python3 "$BASE/host-sampler.py" "$OUT" "$OUT/tenants.tsv" > "$OUT/sampler.err" 2>&1 < /dev/null &
  echo $! > "$OUT/samplers.pid"
  nohup bash -c 'while true; do echo "# t=$(date -u +%FT%T.%3NZ)"; docker stats --no-stream --format "{{.Name}} {{.CPUPerc}} {{.MemUsage}}" || true; sleep 2; done' > "$OUT/docker-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  cat "$OUT/ready.json"
  ;;
run-stop)
  RUN_ID="$1"; OUT="$BASE/runs/$RUN_ID"
  # SIGTERM lets the sampler write sampler-cpu.txt; the docker stats loop is a bash -c child tree.
  while read -r p; do pkill -TERM -P "$p" 2> /dev/null || true; kill -TERM "$p" 2> /dev/null || true; done < "$OUT/samplers.pid"
  sleep 2
  rm -f "$OUT/samplers.pid"
  container_facts > "$OUT/containers-after.txt"
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  df -Pm / > "$OUT/disk-after.txt"
  { sudo du -sm /var/lib/docker/volumes /var/lib/docker/containers /var/lib/docker/overlay2 2>/dev/null || true; } > "$OUT/docker-du.txt"
  rss_by_comm > "$OUT/rss-by-comm-after.txt"
  topps 15 > "$OUT/top-after.txt"
  { sudo dmesg -T 2>/dev/null | grep -iE 'out of memory|oom-kill|killed process' | tail -20 || true; } > "$OUT/dmesg-oom.txt"
  chrony_snapshot > "$OUT/chrony-after.txt"
  echo "stopped $RUN_ID"
  ;;
teardown)
  OUT="$BASE/teardown"; mkdir -p "$OUT"
  cd "$DEPLOY"
  ids=$(awk -F '\t' '$1 == "tenant-q2co" {print "q2co"}' "$STATE/tenants.tsv" 2>/dev/null | sort -r || true)
  for ID in $ids; do
    check_id "$ID"
    { echo "## $ID $(utc)"
      bash "$TENANT" stop "$ID" --apply 2>&1; echo "stop exit=$?"
      bash "$TENANT" deprovision "$ID" --apply 2>&1; echo "deprovision exit=$?"
      bash "$TENANT" purge "$ID" --waiver "$WAIVER" --apply 2>&1; echo "purge exit=$?"
    } >> "$OUT/teardown.txt" 2>&1 || true
  done
  { echo "containers:"; docker ps -a --filter "name=rpgt-q2co" --format '{{.Names}} {{.Status}}'
    echo "volumes:"; docker volume ls --format '{{.Name}} {{.Labels}}' | grep -E 'rpg-t-q2co' || true
    echo "networks:"; docker network ls --format '{{.Name}}' | grep -E '^rpg-t-q2co' || true
    echo "registry:"; bash "$TENANT" list 2>&1 | grep -E 'dens-' || true
  } > "$OUT/verify.txt" 2>&1
  cat "$OUT/verify.txt"
  # Nothing may be left: the four lists must be empty.
  left=$(grep -vcE '^(containers|volumes|networks|registry):$' "$OUT/verify.txt" || true)
  if [ "$left" != 0 ]; then echo "TEARDOWN INCOMPLETE ($left lines)"; exit 8; fi
  echo teardown-verified
  ;;
cleanup)
  cleanup_status=0
  if [ -f "$BASE/images-before-session.txt" ]; then
    python3 "$BASE/image-tools.py" cleanup "$BASE" || cleanup_status=$?
  fi
  # Housekeeping still resumes if image restoration failed; keep its ledger for recovery.
  sudo systemctl start apt-daily.timer apt-daily-upgrade.timer unattended-upgrades || cleanup_status=1
  systemctl is-active --quiet apt-daily.timer apt-daily-upgrade.timer unattended-upgrades || cleanup_status=1
  df -Pm /
  if [ "$cleanup_status" = 0 ]; then
    test "$(readlink -f "$BASE")" = /home/ubuntu/q2co-session3-fb78ea4
    rm -rf -- "$BASE"
    test ! -e "$BASE" && echo base-removed
  fi
  exit "$cleanup_status"
  ;;
*)
  echo "usage: server-arm.sh setup | facts <out> | images-check | tenant-up <id> | ports <id> | secrets <id> | run-start <run> <id>... | run-stop <run> | teardown | cleanup" >&2
  exit 2
  ;;
esac
