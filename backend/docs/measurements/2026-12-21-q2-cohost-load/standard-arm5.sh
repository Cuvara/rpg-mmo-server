#!/usr/bin/env bash
# Q2 co-host session 5 server arm.
#
# The only repeating sampler is host-sampler5.py (1 Hz HTTP, 2 s cgroup reads).
# There is deliberately no docker-stats or docker-exec loop.  docker stats is
# taken once for all containers at run start and once at run end for context.
set -euo pipefail

LOOPBACK="${RPG_LOOPBACK_HOST:?RPG_LOOPBACK_HOST is required}"
BASE="${Q2CO_BASE:?Q2CO_BASE is required}"
ACT="${1:-}"
RUN_ID="${2:-}"
MODE="${3:-all}"
P=rpgt-q2co
STATE="$BASE/src/backend/deploy/tenant/state"
MAPS=("$P-gameserver" "$P-gameserver-map02")

utc() { date -u +%FT%T.%3NZ; }

tenant_port() {
  awk -F '\t' '$1 == "tenant-q2co" {print $5}' "$STATE/tenants.tsv" | cut -d, -f"$(( $1 + 1 ))"
}

container_facts() {
  local ids
  ids=$(docker ps -aq)
  [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086
  docker inspect $ids --format 'name={{.Name}} project={{index .Config.Labels "com.docker.compose.project"}} service={{index .Config.Labels "com.docker.compose.service"}} status={{.State.Status}} restarts={{.RestartCount}} oomkilled={{.State.OOMKilled}} started={{.State.StartedAt}} exit={{.State.ExitCode}} image={{.Image}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' \
    | sed 's#name=/#name=#' | sort
}

scrape() {
  local out="$1" suffix="$2" m1 m2
  m1=$(tenant_port 3); m2=$(tenant_port 19)
  curl -sf --max-time 3 "http://$LOOPBACK:$m1/metrics" > "$out/metrics-map01-$suffix.txt" || echo "scrape failed" > "$out/metrics-map01-$suffix.txt"
  curl -sf --max-time 3 "http://$LOOPBACK:$m2/metrics" > "$out/metrics-map02-$suffix.txt" || echo "scrape failed" > "$out/metrics-map02-$suffix.txt"
  curl -sf --max-time 3 "http://$LOOPBACK:$m1/status" > "$out/status-map01-$suffix.json" || echo '{}' > "$out/status-map01-$suffix.json"
  curl -sf --max-time 3 "http://$LOOPBACK:$m2/status" > "$out/status-map02-$suffix.json" || echo '{}' > "$out/status-map02-$suffix.json"
}

tenant_names() {
  docker ps --filter label=com.docker.compose.project=rpg-t-q2co --format '{{.Names}}' | sort | tr '\n' ' '
}

resolve_cgroups() {
  local out="$1"
  python3 - "$out" <<'PY'
import json, pathlib, subprocess, sys
out = pathlib.Path(sys.argv[1])
layout = {}
ids = subprocess.check_output(["docker", "ps", "-q", "--filter", "label=com.docker.compose.project=rpg-t-q2co"], text=True).split()
containers = json.loads(subprocess.check_output(["docker", "inspect", *ids], text=True))
if len(containers) != 7:
    raise SystemExit("expected seven running tenant containers")
# The cgroup-v2 mount is verified, not assumed: a v1 or hybrid host exposes
# different files and would make every reading meaningless.
fstype = subprocess.check_output(["stat", "-fc", "%T", "/sys/fs/cgroup"], text=True).strip()
if fstype != "cgroup2fs":
    raise SystemExit("cgroup v2 not mounted at /sys/fs/cgroup: " + fstype)
# Two Docker layouts exist: the systemd driver (system.slice/docker-<id>.scope,
# expected on this host) and the cgroupfs driver (docker/<id>).  Exactly one
# layout must hold for all seven containers; the one found is recorded.
candidates = {"systemd": lambda cid: pathlib.Path("/sys/fs/cgroup/system.slice") / ("docker-" + cid + ".scope"),
              "cgroupfs": lambda cid: pathlib.Path("/sys/fs/cgroup/docker") / cid}
kinds = set()
for container in containers:
    name, cid = container['Name'].lstrip('/'), container['Id']
    found = [kind for kind, path in candidates.items() if (path(cid) / "cpu.stat").is_file()]
    if len(found) != 1:
        raise SystemExit("cgroup layout not unique for " + name + ": " + ",".join(found or ["none"]))
    kinds.add(found[0])
    root = candidates[found[0]](cid)
    files = [root / "cpu.stat", root / "memory.current", root / "memory.stat"]
    for path in files:
        path.read_text()
    cpu = dict(line.split(" ", 1) for line in (root / "cpu.stat").read_text().splitlines() if " " in line)
    mem = dict(line.split(" ", 1) for line in (root / "memory.stat").read_text().splitlines() if " " in line)
    missing = [k for k in ("usage_usec", "nr_throttled", "throttled_usec") if k not in cpu]
    missing += [k for k in ("anon", "file", "inactive_file") if k not in mem]
    if missing:
        raise SystemExit("cgroup fields missing for " + name + ": " + ",".join(missing))
    layout[name] = {"container_id": cid, "path": str(root), "files": [p.name for p in files]}
if len(kinds) != 1:
    raise SystemExit("mixed cgroup layouts: " + ",".join(sorted(kinds)))
kind = kinds.pop()
(out / "cgroup-layout.json").write_text(json.dumps({"layout": layout, "fstype": fstype, "driver_layout": kind,
                                                     "root": str(candidates[kind]("x").parent),
                                                     "verified": True}, indent=2) + "\n")
PY
}

snapshot_cgroup() {
  local out="$1" phase="$2"
  python3 - "$out/cgroup-layout.json" "$out/cpustat-$phase.txt" <<'PY'
import json, pathlib, sys
layout = json.loads(pathlib.Path(sys.argv[1]).read_text())['layout']
target = pathlib.Path(sys.argv[2])
with target.open('w') as handle:
    for name, item in layout.items():
        handle.write('## %s\n' % name)
        handle.write((pathlib.Path(item['path']) / 'cpu.stat').read_text())
PY
}

case "$ACT" in
ports)
  echo "$(tenant_port 2) $(tenant_port 3) $(tenant_port 18) $(tenant_port 19)"
  ;;
run-start)
  OUT="$BASE/runs/$RUN_ID"
  mkdir -p "$BASE/runs"
  mkdir "$OUT"
  printf '%s\n' "$MODE" > "$OUT/sampler-mode.txt"
  printf 'q2co-map01 %s rpgt-q2co-gameserver\nq2co-map02 %s rpgt-q2co-gameserver-map02\n' "$(tenant_port 3)" "$(tenant_port 19)" > "$OUT/tenants.tsv"
  printf 't=%s\n' "$(utc)" > "$OUT/run-start-utc.txt"
  date +%s.%N > "$OUT/run-start-epoch.txt"
  container_facts > "$OUT/containers-before.txt"
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt"
  docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' > "$OUT/docker-stats-all-before.txt" 2>&1 || true
  awk '/^cpu / {print}' /proc/stat > "$OUT/procstat-before.txt"
  df -Pm / > "$OUT/disk-before.txt"
  chronyc tracking > "$OUT/chrony-before.txt" 2>&1 || true
  scrape "$OUT" before
  resolve_cgroups "$OUT"
  snapshot_cgroup "$OUT" before
  docker inspect -f '{{.State.Pid}}' "$P-postgres-game" > "$OUT/postgres-game-pid.txt"
  : > "$OUT/samplers.pid"
  if [ "$MODE" != "ns" ]; then
    # The postgres namespace's proc files require root on this host.  Capture
    # Python's own PID; the sudo launcher PID is not the sampler's CPU account.
    nohup sudo -n env RPG_LOOPBACK_HOST="$LOOPBACK" python3 "$BASE/host-sampler5.py" "$OUT" "$OUT/tenants.tsv" "$OUT/cgroup-layout.json" "$OUT/postgres-game-pid.txt" > "$OUT/sampler.err" 2>&1 < /dev/null &
    launcher=$!
    for _ in 1 2 3 4 5 6 7 8 9 10; do [ -s "$OUT/sampler-process.json" ] && break; sleep 0.5; done
    test -s "$OUT/sampler-process.json" || { kill "$launcher" 2>/dev/null || true; exit 5; }
    sampler_pid=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["pid"])' "$OUT/sampler-process.json")
    echo "host-sampler $sampler_pid" >> "$OUT/samplers.pid"
  fi
  nohup vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null &
  echo "vmstat $!" >> "$OUT/samplers.pid"
  python3 - "$OUT" <<'PY'
import json,pathlib,sys
out=pathlib.Path(sys.argv[1]); owned={}
for line in (out/'samplers.pid').read_text().splitlines():
    name,pid=line.split()
    fields=pathlib.Path('/proc/'+pid+'/stat').read_text().rsplit(')',1)[1].split()
    owned[name]={'pid':int(pid),'starttime':int(fields[19])}
(out/'samplers-owned.json').write_text(json.dumps(owned)+'\n')
PY
  sleep 2
  python3 - "$OUT" <<'PY'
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
(out / "ready.json").write_text(json.dumps({"clean_start": ok, "maps": res}) + "\n")
if not ok:
    raise SystemExit("server was not empty at run start")
PY
  ;;
window)
  OUT="$BASE/runs/$RUN_ID"
  # $3 is an explicit UTC start from the generator; no HTTP, Docker, SQL or
  # repeated procfs reads occur in this observer, including in ns.
  nohup sudo -n env RPG_LOOPBACK_HOST="$LOOPBACK" python3 "$BASE/host-sampler5.py" --window "$OUT" "$3" "$4" > "$OUT/window-cpu.err" 2>&1 < /dev/null &
  echo "$!" > "$OUT/window.pid"
  ;;
run-stop)
  OUT="$BASE/runs/$RUN_ID"
  # The observer must finish before terminating a process it accounts for.
  if [ -s "$OUT/window.pid" ]; then
    for _ in 1 2 3 4 5; do [ -s "$OUT/window-cpu.json" ] && break; sleep 1; done
  fi
  # Verify starttime before signalling; PID reuse cannot kill a co-tenant.
  sudo -n python3 "$BASE/host-sampler5.py" --stop "$OUT"
  printf 't=%s\n' "$(utc)" > "$OUT/run-stop-utc.txt"
  scrape "$OUT" after
  snapshot_cgroup "$OUT" after
  container_facts > "$OUT/containers-after.txt"
  docker ps -a --format '{{.Names}} {{.Image}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt"
  docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' > "$OUT/docker-stats-all-after.txt" 2>&1 || true
  awk '/^cpu / {print}' /proc/stat > "$OUT/procstat-after.txt"
  df -Pm / > "$OUT/disk-after.txt"
  { sudo -n dmesg -T 2>/dev/null | grep -iE 'out of memory|oom-kill|killed process' | tail -20 || true; } > "$OUT/dmesg-oom.txt"
  for c in "${MAPS[@]}"; do
    docker logs --timestamps --since "$(sed -n 's/^t=//p' "$OUT/run-start-utc.txt")" "$c" > "$OUT/$c-server.log" 2>&1
    n=$(grep -c '53300' "$OUT/$c-server.log" || true)
    echo "$c sqlstate_53300_lines=$n"
  done > "$OUT/sqlstate-53300.txt"
  chronyc tracking > "$OUT/chrony-after.txt" 2>&1 || true
  echo "stopped $RUN_ID"
  ;;
*)
  echo "usage: standard-arm5.sh ports | run-start <run id> [all|ns] | window <run id> <UTC start> <seconds> | run-stop <run id>" >&2
  exit 2
  ;;
esac
