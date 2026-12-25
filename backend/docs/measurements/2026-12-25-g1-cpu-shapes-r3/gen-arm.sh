#!/usr/bin/env bash
# g1-r3 (2026-12-25): generator side of one run. Copy of 2026-12-23-g1-cpu-shapes-retry/gen-arm.sh
# (never edited), reduced to the reversal arm and extended with a per-run co-tenant snapshot of the
# generator host. Record: backend/docs/measurements/2026-12-25-g1-cpu-shapes-r3.md.
# Runs on the generator host, the shared test VM (m7i-flex.large). Flags are the I1 / G1 A/B flags; only
# the port differs (9600).
#
# Usage: gen-arm.sh <run_id> <players> <server private addr> <idle s> <metrics port>
#        players 0 = control: samplers only for <idle s> (default 60 s)
#        <metrics port>: loopback port of the driver's SSH relay (19601)
#
# Metrics/status reach this host through the driver's SSH relay at 127.0.0.1:<metrics port> (never
# a TCP security-group rule). Gameplay is KCP/UDP direct to <server private addr>:9600.
# Generator validity: the loadtest process's own CPU is sampled at 1 Hz from
# /proc/<pid>/stat (utime and stime in clock ticks) into loadtest-proc.log.
# Secrets: $BASE/gen.env (mode 0600, JWT_SECRET and JOIN_TOKEN_SECRET, piped from the server host
# by the driver) reaches loadtest through the environment only.
set -uo pipefail
RUN_ID="$1"; N="$2"; SRV="$3"; IDLE="${4:-60}"; MPORT="${5:-19601}"
BASE=/home/ubuntu/g1-cpu-shapes-r3-20261225
OUT="$BASE/evidence/$RUN_ID"; mkdir -p "$OUT"
S="http://127.0.0.1:$MPORT"
DUR="${LT_DURATION:-60s}"; WARM="${LT_WARMUP:-5s}"

if docker info > /dev/null 2>&1; then D=(docker); else D=(sudo -n docker); fi

# Co-tenants of the generator host (every container): name id state health restarts started oom, one inspect call.
# The shared VM runs many stacks; the analyzer treats a restart, state or health change of a container present
# before and after as an event, and appeared or vanished containers as churn only.
cotenants() {
  local ids
  ids=$("${D[@]}" ps -aq 2> /dev/null || true)
  [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086
  "${D[@]}" inspect $ids --format '{{.Name}} {{.Id}} {{.State.Status}} health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}} restarts={{.RestartCount}} started={{.State.StartedAt}} oom={{.State.OOMKilled}}' 2> /dev/null | sort || true
}

chrony_snapshot() {
  if command -v chronyc > /dev/null 2>&1; then chronyc tracking 2>&1 | head -14 || true; else echo "chronyc unavailable"; timedatectl show -p NTPSynchronized 2>&1 || true; fi
}

# 1 Hz utime+stime of one pid; fields after "pid (comm) " start at field 3 (state), so utime and
# stime (fields 14 and 15 of /proc/<pid>/stat) are fields 12 and 13 of the remainder.
proc_sampler() {
  local pid="$1"
  echo "# clk_tck=$(getconf CLK_TCK) nproc=$(nproc) pid=$pid"
  while kill -0 "$pid" 2> /dev/null; do
    printf '%s %s\n' "$(date -u +%FT%T.%3NZ)" "$(sed 's/^.*) //' "/proc/$pid/stat" 2> /dev/null | cut -d' ' -f12,13)"
    sleep 1
  done
}

chrony_snapshot > "$OUT/chrony-before.txt"
cat /proc/loadavg > "$OUT/loadavg-before.txt"
cotenants > "$OUT/cotenants-before.txt"
sha256sum "$BASE/loadtest" | cut -d' ' -f1 > "$OUT/generator-sha256.txt"
curl -sf --max-time 3 "$S/status" > "$OUT/status-start.json" || echo '{}' > "$OUT/status-start.json"

vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null &
VP=$!
(
  while true; do date -u +%FT%T.%3NZ; head -1 /proc/stat; sleep 1; done
) > "$OUT/proc-stat.log" 2>&1 < /dev/null &
PP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
if [ "$N" = 0 ]; then
  sleep "$IDLE"
  echo 0 > "$OUT/loadtest-exit.txt"
else
  set -a; . "$BASE/gen.env"; set +a
  TIMEV=(); [ -x /usr/bin/time ] && TIMEV=(/usr/bin/time -v)
  ARGS=(-join direct -sealed -encoding proto -movement cluster
    -baseline-entities 300 -duration "$DUR" -warmup "$WARM" -ramp 20
    -gameserver-addr "$SRV:9600" -server-id gs-dotnet-map_01
    -gateway-metrics '' -gameserver-metrics "$S/metrics"
    -players "$N" -run-id "$RUN_ID" -label "g1-r3 $RUN_ID" -json "$OUT/result.json")
  printf '%q ' loadtest "${ARGS[@]}" | sed "s/$SRV/<server-private-address>/g" > "$OUT/command-loadtest.txt"
  printf '\n' >> "$OUT/command-loadtest.txt"
  "${TIMEV[@]}" "$BASE/loadtest" "${ARGS[@]}" > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" < /dev/null &
  TP=$!
  # With /usr/bin/time the loadtest process is its child; without it, TP is loadtest itself.
  LP=""
  for _ in $(seq 1 50); do
    if [ ${#TIMEV[@]} -eq 0 ]; then LP=$TP; break; fi
    LP=$(pgrep -P "$TP" -x loadtest | head -1 || true)
    [ -n "$LP" ] && break
    sleep 0.1
  done
  if [ -n "$LP" ]; then
    proc_sampler "$LP" > "$OUT/loadtest-proc.log" 2>&1 < /dev/null &
    SP=$!
  else
    echo "# loadtest pid not found" > "$OUT/loadtest-proc.log"; SP=""
  fi
  wait "$TP"
  echo $? > "$OUT/loadtest-exit.txt"
  [ -n "$SP" ] && { kill "$SP" 2> /dev/null || true; }
fi
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2> /dev/null || true
pkill -P "$PP" 2> /dev/null || true
kill "$PP" 2> /dev/null || true
chrony_snapshot > "$OUT/chrony-after.txt"
cat /proc/loadavg > "$OUT/loadavg-after.txt"
cotenants > "$OUT/cotenants-after.txt"
echo done > "$OUT/DONE"
