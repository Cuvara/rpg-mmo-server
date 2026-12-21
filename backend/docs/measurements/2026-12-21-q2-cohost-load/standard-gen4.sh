#!/usr/bin/env bash
# Q2 co-host session 4: generator side, one arm (amendment A3, record section 9).
#
# Usage: standard-gen4.sh <run id> <players> <seconds> <expected processes> [<label>:<udp port>:<map>]...
#        standard-gen4.sh --plan <run id> <players> <seconds> <expected processes> [<label>:<udp port>:<map>]...
#
# Replaces standard-gen.sh, which read a tenants.tsv that only existed on the server (section 8.2) and
# so started no process. Every target is passed on the command line: label (m01 | m02), the game UDP
# port and the map (map_01 | map_02). The script refuses to run when the number of targets differs from
# <expected processes> (0 for c0, 1 for A and Ap, 2 for B), and exits non-zero when fewer processes are
# alive 3 s after the start or when an expected result.json is missing after the run.
# GS_HOST (the server's private address) comes from the environment. The tenant secrets are read from
# the mode-0600 env file $BASE/env/q2co.env, never from argv.
# --plan prints the loadtest commands it would run (no secret appears in them) and starts nothing.
set -uo pipefail
PLAN=0
if [ "${1:-}" = "--plan" ]; then PLAN=1; shift; fi
RUN_ID="$1"; PLAYERS="$2"; SECS="$3"; EXPECTED="$4"; shift 4
TARGETS=("$@")
BASE="${Q2CO_BASE:-/home/ubuntu/q2co-session3-fb78ea4}"
GS_HOST="${GS_HOST:?GS_HOST is required}"
WARM="${LT_WARMUP:-5s}"
if [ "${#TARGETS[@]}" != "$EXPECTED" ]; then
  echo "REFUSED: ${#TARGETS[@]} targets for $EXPECTED expected loadtest processes" >&2
  exit 3
fi
if [ "$EXPECTED" != 0 ] && [ "$PLAYERS" -le 0 ]; then echo "REFUSED: loaded arm with $PLAYERS players" >&2; exit 3; fi

build_cmd() {  # <label> <port> <map>; fills CMD
  local label="$1" port="$2" map="$3" sid
  case "$map" in map_01) sid=gs-dotnet-map_01 ;; map_02) sid=gs-dotnet-map_02 ;; *) echo "bad map $map" >&2; exit 3 ;; esac
  CMD=("$BASE/loadtest" -join direct -sealed -encoding proto -movement cluster -baseline-entities 300
    -duration "${SECS}s" -warmup "$WARM" -ramp 20 -players "$PLAYERS"
    -gameserver-addr "$GS_HOST:$port" -server-id "$sid" -map-id "$map"
    -run-id "$RUN_ID-$label" -label "$RUN_ID" -json "$OUT/$label/result.json"
    -gateway-metrics '' -gameserver-metrics '')
}

print_cmd() {
  local rendered
  printf -v rendered '%q ' "${CMD[@]}"
  printf '%s' "${rendered% }"
}

OUT="$BASE/runs/$RUN_ID"
if [ "$PLAN" = 1 ]; then
  for t in "${TARGETS[@]}"; do IFS=: read -r label port map <<< "$t"; build_cmd "$label" "$port" "$map"; print_cmd; echo; done
  echo "planned processes: ${#TARGETS[@]} (expected $EXPECTED)"
  exit 0
fi
test -s "$BASE/env/q2co.env" || { echo "REFUSED: no env file" >&2; exit 3; }
test -x "$BASE/loadtest" || { echo "REFUSED: no loadtest binary" >&2; exit 3; }
mkdir -p "$OUT"
containers() { docker ps -a --format '{{.Names}} {{.Status}}' 2>/dev/null | sort; }
containers > "$OUT/containers-before.txt"
chronyc tracking > "$OUT/chrony-before.txt" 2>&1 || true
cat /proc/loadavg > "$OUT/loadavg-before.txt"
vmstat -t 1 > "$OUT/loadgen-vmstat.log" 2>&1 < /dev/null & VP=$!
date -u +%FT%T.%3NZ > "$OUT/generator-start-utc.txt"
PIDS=()
LABELS=()
for t in "${TARGETS[@]}"; do
  IFS=: read -r label port map <<< "$t"
  mkdir -p "$OUT/$label"
  build_cmd "$label" "$port" "$map"
  print_cmd > "$OUT/$label/command-loadtest.txt"; echo >> "$OUT/$label/command-loadtest.txt"
  (
    set -a; . "$BASE/env/q2co.env"; set +a
    "${CMD[@]}" > "$OUT/$label/loadtest-stdout.txt" 2> "$OUT/$label/loadtest.err" < /dev/null
    echo $? > "$OUT/$label/loadtest-exit.txt"
  ) &
  PIDS+=("$!"); LABELS+=("$label")
done
echo "${#PIDS[@]}" > "$OUT/processes-started.txt"
if [ "$EXPECTED" = 0 ]; then
  sleep "$((SECS + 10))"
else
  sleep 3
  alive=0
  for i in "${!PIDS[@]}"; do
    # The subshell writes loadtest-exit.txt as soon as its loadtest ends; a process that died at once
    # has written it (or the subshell is gone) after 3 s.
    if kill -0 "${PIDS[$i]}" 2>/dev/null && [ ! -e "$OUT/${LABELS[$i]}/loadtest-exit.txt" ]; then alive=$((alive + 1)); fi
  done
  echo "$alive" > "$OUT/processes-alive-3s.txt"
fi
for p in "${PIDS[@]}"; do wait "$p"; done
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
kill "$VP" 2>/dev/null || true
containers > "$OUT/containers-after.txt"
chronyc tracking > "$OUT/chrony-after.txt" 2>&1 || true
cat /proc/loadavg > "$OUT/loadavg-after.txt"
rc=0
if [ "$EXPECTED" != 0 ]; then
  if [ "$(cat "$OUT/processes-alive-3s.txt")" != "$EXPECTED" ]; then echo "GUARD: $(cat "$OUT/processes-alive-3s.txt") of $EXPECTED processes alive at 3 s" >&2; rc=4; fi
  for label in "${LABELS[@]}"; do
    test -s "$OUT/$label/result.json" || { echo "GUARD: missing $label/result.json" >&2; rc=4; }
  done
fi
echo "rc=$rc" > "$OUT/DONE"
exit "$rc"
