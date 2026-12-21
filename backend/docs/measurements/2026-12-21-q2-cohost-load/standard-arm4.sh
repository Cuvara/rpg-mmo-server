#!/usr/bin/env bash
# Q2 co-host session 4: server side of one run (record 2.4, amendment A3).
#
# Usage: standard-arm4.sh ports
#        standard-arm4.sh run-start <run id>
#        standard-arm4.sh run-stop <run id>
#
# Derived from the session-3 standard-arm.sh (run-start / run-stop only). Adds the instruments the
# session-3 helper lacked (section 8.2): cgroup cpu.stat of both map servers before and after, a 1 Hz
# sample of pg_stat_activity per role in the tenant's postgres-game (read only, `docker exec` into the
# tenant's own container), raw /metrics and /status of both map servers before and after, SQLSTATE 53300
# lines in both map servers' logs over the run, and the snapshots-sent counter in the 1 Hz sampler
# (host-sampler4.py). The docker stats loop covers the tenant's containers only, with `sleep 2`; one
# `docker stats --no-stream` of every container is read at the start and at the end (co-tenant context).
# Nothing outside project rpg-t-q2co is changed: every other command here is a read.
set -euo pipefail
LOOPBACK="${RPG_LOOPBACK_HOST:-localhost}"
ACT="${1:-}"
shift || true
BASE=/home/ubuntu/q2co-session3-fb78ea4
STATE="$BASE/src/backend/deploy/tenant/state"
P=rpgt-q2co
MAPS=("$P-gameserver" "$P-gameserver-map02")

utc() { date -u +%FT%T.%3NZ; }
tenant_port() { awk -F '\t' '$1 == "tenant-q2co" {print $5}' "$STATE/tenants.tsv" | cut -d, -f"$(( $1 + 1 ))"; }
container_facts() {
  local ids; ids=$(docker ps -aq); [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086
  docker inspect $ids --format 'name={{.Name}} project={{index .Config.Labels "com.docker.compose.project"}} service={{index .Config.Labels "com.docker.compose.service"}} status={{.State.Status}} restarts={{.RestartCount}} oomkilled={{.State.OOMKilled}} started={{.State.StartedAt}} exit={{.State.ExitCode}} image={{.Image}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' \
    | sed 's#name=/#name=#' | sort
}
cpu_stat() {  # <out file>: cgroup v2 cpu.stat of both map servers
  : > "$1"
  for c in "${MAPS[@]}"; do
    id=$(docker inspect -f '{{.Id}}' "$c")
    f=""
    for cand in "/sys/fs/cgroup/system.slice/docker-$id.scope/cpu.stat" "/sys/fs/cgroup/docker/$id/cpu.stat"; do
      [ -r "$cand" ] && f="$cand" && break
    done
    if [ -n "$f" ]; then
      echo "## $c t=$(utc)"; cat "$f"
    else
      echo "## $c t=$(utc) cpu.stat unavailable"
    fi
  done >> "$1"
}
scrape() {  # <out dir> <suffix>
  local m1 m2; m1=$(tenant_port 3); m2=$(tenant_port 19)
  curl -sf --max-time 3 "http://$LOOPBACK:$m1/metrics" > "$1/metrics-map01-$2.txt" || echo "scrape failed" > "$1/metrics-map01-$2.txt"
  curl -sf --max-time 3 "http://$LOOPBACK:$m2/metrics" > "$1/metrics-map02-$2.txt" || echo "scrape failed" > "$1/metrics-map02-$2.txt"
  curl -sf --max-time 3 "http://$LOOPBACK:$m1/status" > "$1/status-map01-$2.json" || echo '{}' > "$1/status-map01-$2.json"
  curl -sf --max-time 3 "http://$LOOPBACK:$m2/status" > "$1/status-map02-$2.json" || echo '{}' > "$1/status-map02-$2.json"
}
tenant_names() { docker ps --filter label=com.docker.compose.project=rpg-t-q2co --format '{{.Names}}' | sort | tr '\n' ' '; }

case "$ACT" in
ports)
  # "<map01 udp> <map01 metrics> <map02 udp> <map02 metrics>"
  echo "$(tenant_port 2) $(tenant_port 3) $(tenant_port 18) $(tenant_port 19)"
  ;;
run-start)
  RUN_ID="$1"; OUT="$BASE/runs/$RUN_ID"; mkdir -p "$OUT"
  printf 'q2co-map01 %s\nq2co-map02 %s\n' "$(tenant_port 3)" "$(tenant_port 19)" > "$OUT/tenants.tsv"
  echo "t=$(utc)" > "$OUT/run-start-utc.txt"
  container_facts > "$OUT/containers-before.txt"
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' > "$OUT/docker-stats-all-before.txt" 2>&1 || true
  df -Pm / > "$OUT/disk-before.txt"
  chronyc tracking > "$OUT/chrony-before.txt" 2>&1 || true
  cpu_stat "$OUT/cpustat-before.txt"
  scrape "$OUT" before
  for c in "${MAPS[@]}"; do docker inspect -f '{{.State.StartedAt}}' "$c"; done > "$OUT/maps-started-at.txt"
  NAMES=$(tenant_names)
  echo "$NAMES" > "$OUT/tenant-containers.txt"
  PGUSER_GAME=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$P-postgres-game" | sed -n 's/^POSTGRES_USER=//p' | head -1)
  nohup python3 "$BASE/host-sampler4.py" "$OUT" "$OUT/tenants.tsv" > "$OUT/sampler.err" 2>&1 < /dev/null &
  echo $! > "$OUT/samplers.pid"
  # shellcheck disable=SC2016
  nohup bash -c 'while true; do echo "# t=$(date -u +%FT%T.%3NZ)"; docker stats --no-stream --format "{{.Name}} {{.CPUPerc}} {{.MemUsage}}" $0 || true; sleep 2; done' "$NAMES" > "$OUT/docker-stats.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  nohup vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  # shellcheck disable=SC2016
  nohup bash -c 'while true; do echo "# t=$(date -u +%FT%T.%3NZ)"; docker exec "$0" psql -U "$1" -d postgres -tAF " " -c "select coalesce(usename::text, backend_type), count(*) from pg_stat_activity group by 1 order by 1" 2>&1 || true; sleep 1; done' "$P-postgres-game" "${PGUSER_GAME:-game}" > "$OUT/pg-connections.log" 2>&1 < /dev/null &
  echo $! >> "$OUT/samplers.pid"
  sleep 2
  python3 - "$OUT" << 'PY'
import json, pathlib, sys
out = pathlib.Path(sys.argv[1])
res = {}
for m in ("map01", "map02"):
    try:
        s = json.loads((out / f"status-{m}-before.json").read_text() or "{}")
    except ValueError:
        s = {}
    res[m] = {k: s.get(k) for k in ("map_id", "players_online", "connections", "entities", "current_tick",
                                    "sealed_required", "sim_critical_hz", "sim_world_hz", "achieved_tick_hz")}
ok = all(r["players_online"] == 0 and r["connections"] == 0 and (r["entities"] or 0) <= 300 for r in res.values())
print(json.dumps({"clean_start": ok, "maps": res}))
(out / "ready.json").write_text(json.dumps({"clean_start": ok, "maps": res}) + "\n")
PY
  ;;
run-stop)
  RUN_ID="$1"; OUT="$BASE/runs/$RUN_ID"
  T0=$(sed -n 's/^t=//p' "$OUT/run-start-utc.txt")
  while read -r p; do pkill -TERM -P "$p" 2> /dev/null || true; kill -TERM "$p" 2> /dev/null || true; done < "$OUT/samplers.pid"
  sleep 2
  rm -f "$OUT/samplers.pid"
  echo "t=$(utc)" > "$OUT/run-stop-utc.txt"
  scrape "$OUT" after
  cpu_stat "$OUT/cpustat-after.txt"
  container_facts > "$OUT/containers-after.txt"
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' > "$OUT/docker-stats-all-after.txt" 2>&1 || true
  df -Pm / > "$OUT/disk-after.txt"
  { sudo -n dmesg -T 2>/dev/null | grep -iE 'out of memory|oom-kill|killed process' | tail -20 || true; } > "$OUT/dmesg-oom.txt"
  for c in "${MAPS[@]}"; do
    n=$(docker logs --since "$T0" "$c" 2>&1 | grep -c '53300' || true)
    echo "$c sqlstate_53300_lines=$n"
  done > "$OUT/sqlstate-53300.txt"
  chronyc tracking > "$OUT/chrony-after.txt" 2>&1 || true
  echo "stopped $RUN_ID"
  ;;
*)
  echo "usage: standard-arm4.sh ports | run-start <run id> | run-stop <run id>" >&2
  exit 2
  ;;
esac
