#!/usr/bin/env bash
# Tenant density: generator side of one run, on the shared test VM (i-0e0b34428ab071e3c).
#
# Usage: gen-arm.sh <run id> <players per tenant> <seconds> <tenant id>...
#   players 0    idle or control run: samplers and latency probes for <seconds>, no loadtest
#   players > 0  one loadtest per listed tenant, all started together, -duration <seconds>s
#
# Environment (set by control.py): GS_HOST (server private address), LT_WARMUP (default 5s).
# Inputs in $BASE (written by control.py): loadtest (binary), latency-probe.py, tenants.tsv
# ("<id> <gateway tcp> <game udp> <nakama http>") and env/<id>.env (mode 0600: JOIN_TOKEN_SECRET,
# TRANSPORT_KEY, JWT_SECRET) which reaches each loadtest through its environment only.
#
# The VM is shared with live stacks and GitHub runners, so the run also records the container list
# before and after, the runner services' cgroup CPU every 5 s, the runner users' processes and chrony.
set -uo pipefail
RUN_ID="$1"; PLAYERS="$2"; SECS="$3"; shift 3
BASE=/home/ubuntu/density
OUT="$BASE/runs/$RUN_ID"; mkdir -p "$OUT"
GS_HOST="${GS_HOST:-172.31.46.50}"
WARM="${LT_WARMUP:-5s}"

containers() {
  docker inspect $(docker ps -aq) --format '{{.Name}} {{.State.Status}} restarts={{.RestartCount}} started={{.State.StartedAt}}' 2>/dev/null | sort
}
chrony_snapshot() {
  if command -v chronyc > /dev/null 2>&1; then chronyc tracking 2>&1 | head -14 || true; else echo "chronyc unavailable"; timedatectl show -p NTPSynchronized 2>&1 || true; fi
}
ci_sampler() {
  while true; do
    line="$(date -u +%FT%T.%3NZ)"
    for d in /sys/fs/cgroup/system.slice/actions.runner.*.service; do
      [ -r "$d/cpu.stat" ] || continue
      line="$line $(basename "$d" .service)=$(awk '$1=="usage_usec"{print $2}' "$d/cpu.stat")"
    done
    echo "$line"
    sleep 5
  done
}

: > "$OUT/tenants.tsv"
for ID in "$@"; do
  grep -E "^$ID " "$BASE/tenants.tsv" >> "$OUT/tenants.tsv" || { echo "unknown tenant $ID" >&2; exit 2; }
done
printf 'players=%s seconds=%s tenants=%s\n' "$PLAYERS" "$SECS" "$*" > "$OUT/mode.txt"
containers > "$OUT/containers-before.txt"
ps -u ghrunner,gha-runner -o user,pid,etime,pcpu,comm > "$OUT/ci-procs-before.txt" 2>&1
chrony_snapshot > "$OUT/chrony-before.txt"
cat /proc/loadavg > "$OUT/loadavg-before.txt"
sha256sum "$BASE/loadtest" | cut -d' ' -f1 > "$OUT/generator-sha256.txt"

vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
ci_sampler > "$OUT/ci-runner-cpu.log" 2>&1 < /dev/null &
CP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
PIDS=()
if [ "$PLAYERS" = 0 ]; then
  python3 "$BASE/latency-probe.py" "$OUT/tenants.tsv" "$GS_HOST" "$SECS" "$OUT/probe.ndjson" &
  PIDS+=($!)
  sleep "$((SECS + 10))"
else
  while read -r ID GW UDP NK; do
    mkdir -p "$OUT/$ID"
    (
      set -a; . "$BASE/env/$ID.env"; set +a
      CMD=("$BASE/loadtest" -join direct -sealed -encoding proto -movement cluster
        -baseline-entities 300 -duration "${SECS}s" -warmup "$WARM" -ramp 20
        -gameserver-addr "$GS_HOST:$UDP" -server-id gs-dotnet-map_01
        -gateway-metrics '' -gameserver-metrics ''
        -players "$PLAYERS" -run-id "$RUN_ID-$ID" -label "density $RUN_ID $ID" -json "$OUT/$ID/result.json")
      printf '%s\n' "${CMD[*]}" > "$OUT/$ID/command-loadtest.txt"
      "${CMD[@]}" > "$OUT/$ID/loadtest-stdout.txt" 2> "$OUT/$ID/loadtest.err" < /dev/null
      echo $? > "$OUT/$ID/loadtest-exit.txt"
    ) &
    PIDS+=($!)
  done < "$OUT/tenants.tsv"
  # Probes over the measured part of the window (after ramp and warmup).
  (sleep 7; python3 "$BASE/latency-probe.py" "$OUT/tenants.tsv" "$GS_HOST" "$((SECS - 5))" "$OUT/probe.ndjson") &
  PIDS+=($!)
fi
for p in "${PIDS[@]}"; do wait "$p"; done
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" "$CP" 2> /dev/null
containers > "$OUT/containers-after.txt"
ps -u ghrunner,gha-runner -o user,pid,etime,pcpu,comm > "$OUT/ci-procs-after.txt" 2>&1
chrony_snapshot > "$OUT/chrony-after.txt"
cat /proc/loadavg > "$OUT/loadavg-after.txt"
echo done > "$OUT/DONE"
