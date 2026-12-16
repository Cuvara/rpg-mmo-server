#!/usr/bin/env bash
# G1 A/B: generator side of one run, on the shared test VM (i-0e0b34428ab071e3c).
# Usage: gen-arm.sh <run_id> <players>            timed run, loadtest
#        gen-arm.sh <run_id> 0 <idle seconds>     control arm: samplers only
# Environment (set by control.py): GS_HOST (server private address), LT_DURATION (default 60s),
# LT_WARMUP (default 5s).
#
# The generator host is shared with live stacks and two GitHub runners, so besides vmstat this
# records what else ran: the container list and `docker stats` before and after, the runner
# services' cgroup CPU every 5 s, the runner users' processes, chrony. Secrets: $BASE/gen.env
# (mode 0600, JWT_SECRET and JOIN_TOKEN_SECRET) reaches loadtest through the environment only.
set -uo pipefail
RUN_ID="$1"; N="$2"; IDLE="${3:-60}"
BASE=/home/ubuntu/g1-ab
OUT="$BASE/$RUN_ID"; mkdir -p "$OUT"
GS_HOST="${GS_HOST:-172.31.46.50}"
DUR="${LT_DURATION:-60s}"; WARM="${LT_WARMUP:-5s}"

containers() {
  # name, state, restart count, start time of every container on the shared VM (one inspect call)
  docker inspect $(docker ps -aq) --format '{{.Name}} {{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} restarts={{.RestartCount}} started={{.State.StartedAt}}' 2>/dev/null | sort
}
chrony_snapshot() {
  if command -v chronyc > /dev/null 2>&1; then chronyc tracking 2>&1 | head -14 || true; else echo "chronyc unavailable"; timedatectl show -p NTPSynchronized 2>&1 || true; fi
}
ci_sampler() {
  # One line per sample: <utc> <cgroup name>=<usage_usec> ... for each runner service cgroup, plus
  # the summed ps pcpu of the runner users (a lifetime average: read the cgroup columns instead).
  while true; do
    line="$(date -u +%FT%T.%3NZ)"
    for d in /sys/fs/cgroup/system.slice/actions.runner.*.service; do
      [ -r "$d/cpu.stat" ] || continue
      u=$(awk '$1=="usage_usec"{print $2}' "$d/cpu.stat")
      line="$line $(basename "$d" .service)=$u"
    done
    echo "$line ps_pcpu_sum=$(ps -u ghrunner,gha-runner -o pcpu= 2>/dev/null | awk '{s+=$1} END {printf "%.1f", s}')"
    sleep 5
  done
}

containers > "$OUT/containers-before.txt"
docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-before.txt" 2>&1
docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' > "$OUT/docker-stats-before.txt" 2>&1
ps -u ghrunner,gha-runner -o user,pid,etime,pcpu,comm > "$OUT/ci-procs-before.txt" 2>&1
systemctl is-active apt-daily.timer apt-daily-upgrade.timer > "$OUT/apt-timers.txt" 2>&1
chrony_snapshot > "$OUT/chrony-before.txt"
cat /proc/loadavg > "$OUT/loadavg-before.txt"
sha256sum "$BASE/loadtest" | cut -d' ' -f1 > "$OUT/generator-sha256.txt"

vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
ci_sampler > "$OUT/ci-runner-cpu.log" 2>&1 < /dev/null &
CP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
if [ "$N" = 0 ]; then
  sleep "$IDLE"
  echo 0 > "$OUT/loadtest-exit.txt"
else
  set -a; . "$BASE/gen.env"; set +a
  TIMEV=""; [ -x /usr/bin/time ] && TIMEV="/usr/bin/time -v"
  CMD=("$BASE/loadtest" -join direct -sealed -encoding proto -movement cluster
    -baseline-entities 300 -duration "$DUR" -warmup "$WARM" -ramp 20
    -gameserver-addr "$GS_HOST:9000" -server-id gs-dotnet-map_01
    -gateway-metrics '' -gameserver-metrics "http://$GS_HOST:9101/metrics"
    -players "$N" -run-id "$RUN_ID" -label "g1-ab $RUN_ID" -json "$OUT/result.json")
  printf '%s\n' "${CMD[*]}" > "$OUT/command-loadtest.txt"
  $TIMEV "${CMD[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null
  echo $? > "$OUT/loadtest-exit.txt"
fi
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" "$CP" 2> /dev/null
containers > "$OUT/containers-after.txt"
docker ps --format '{{.Names}} {{.Status}}' | sort > "$OUT/docker-ps-after.txt" 2>&1
docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' > "$OUT/docker-stats-after.txt" 2>&1
ps -u ghrunner,gha-runner -o user,pid,etime,pcpu,comm > "$OUT/ci-procs-after.txt" 2>&1
chrony_snapshot > "$OUT/chrony-after.txt"
cat /proc/loadavg > "$OUT/loadavg-after.txt"
echo done > "$OUT/DONE"
