#!/usr/bin/env bash
# Q2 co-host session 5 generator arm.  Every target is explicit so A3.1 can
# prove that c0/ns/A/B/Ap started exactly 0/0/1/2/1 loadtest processes.
set -uo pipefail
PLAN=0
if [ "${1:-}" = "--plan" ]; then PLAN=1; shift; fi
RUN_ID="${1:-}"; PLAYERS="${2:-}"; SECS="${3:-}"; EXPECTED="${4:-}"
shift 4 || true
TARGETS=("$@")
BASE="${Q2CO_BASE:?Q2CO_BASE is required}"
GS_HOST="${GS_HOST:?GS_HOST is required}"
WARM="${LT_WARMUP:-5s}"

if [ "${#TARGETS[@]}" != "$EXPECTED" ]; then
  echo "REFUSED: ${#TARGETS[@]} targets for $EXPECTED expected loadtest processes" >&2
  exit 3
fi
if [ "$EXPECTED" != 0 ] && [ "$PLAYERS" -le 0 ]; then
  echo "REFUSED: loaded arm with $PLAYERS players" >&2
  exit 3
fi

build_cmd() {
  local label="$1" port="$2" map="$3" sid
  case "$map" in
    map_01) sid=gs-dotnet-map_01 ;;
    map_02) sid=gs-dotnet-map_02 ;;
    *) echo "bad map $map" >&2; exit 3 ;;
  esac
  CMD=("$BASE/loadtest" -join direct -sealed -encoding proto -movement cluster -baseline-entities 300
    -duration "${SECS}s" -warmup "$WARM" -ramp 20 -players "$PLAYERS"
    -gameserver-addr "$GS_HOST:$port" -server-id "$sid" -map-id "$map"
    -run-id "$RUN_ID-$label" -label "$RUN_ID" -json "$OUT/$label/result.json"
    -gateway-metrics '' -gameserver-metrics '')
}

OUT="$BASE/runs/$RUN_ID"
if [ "$PLAN" = 1 ]; then
  for target in "${TARGETS[@]}"; do
    IFS=: read -r label port map <<< "$target"
    build_cmd "$label" "$port" "$map"
    printf '%q ' "${CMD[@]}"; echo
  done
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
echo "vmstat $VP" > "$OUT/samplers.pid"
window_start=$(python3 - "$OUT/generator-start-utc.txt" "$PLAYERS" <<'PY'
import datetime,pathlib,sys
start=datetime.datetime.fromisoformat(pathlib.Path(sys.argv[1]).read_text().strip().replace('Z','+00:00'))
print((start+datetime.timedelta(seconds=5+int(sys.argv[2])/20)).isoformat())
PY
)
window_secs="$SECS"; [ "$EXPECTED" != 0 ] || window_secs=60
python3 "$BASE/host-sampler5.py" --window "$OUT" "$window_start" "$window_secs" > "$OUT/window-cpu.err" 2>&1 & WP=$!
PIDS=(); LABELS=()
cleanup() {
  kill "$VP" "$WP" 2>/dev/null || true
  for pid in "${PIDS[@]}"; do kill "$pid" 2>/dev/null || true; done
}
trap cleanup EXIT INT TERM
set -a; . "$BASE/env/q2co.env"; set +a
for target in "${TARGETS[@]}"; do
  IFS=: read -r label port map <<< "$target"
  mkdir -p "$OUT/$label"
  build_cmd "$label" "$port" "$map"
  printf '%q ' "${CMD[@]}" > "$OUT/$label/command-loadtest.txt"; echo >> "$OUT/$label/command-loadtest.txt"
  "${CMD[@]}" > "$OUT/$label/loadtest-stdout.txt" 2> "$OUT/$label/loadtest.err" < /dev/null &
  PIDS+=("$!"); LABELS+=("$label")
done
echo "${#PIDS[@]}" > "$OUT/processes-started.txt"
if [ "$EXPECTED" = 0 ]; then
  sleep "$((SECS + 10))"
else
  sleep 3
  alive=0
  for i in "${!PIDS[@]}"; do
    if kill -0 "${PIDS[$i]}" 2>/dev/null; then
      alive=$((alive + 1))
    fi
  done
  echo "$alive" > "$OUT/processes-alive-3s.txt"
  if [ "$alive" -lt "$EXPECTED" ]; then
    echo "REFUSED: only $alive/$EXPECTED loadtest processes alive at 3 s" >&2
    kill "${PIDS[@]}" 2>/dev/null || true
    kill "$VP" 2>/dev/null || true
    exit 4
  fi
fi
wait_status=0
for i in "${!PIDS[@]}"; do
  wait "${PIDS[$i]}"; code=$?
  echo "$code" > "$OUT/${LABELS[$i]}/loadtest-exit.txt"
  [ "$code" = 0 ] || wait_status=1
done
wait "$WP" || wait_status=1
kill "$VP" 2>/dev/null || true
wait "$VP" 2>/dev/null || true
date -u +%FT%T.%3NZ > "$OUT/generator-end-utc.txt"
containers > "$OUT/containers-after.txt"
chronyc tracking > "$OUT/chrony-after.txt" 2>&1 || true
for label in "${LABELS[@]}"; do
  test -s "$OUT/$label/result.json" || { echo "MISSING: $label/result.json" >&2; wait_status=1; }
done
exit "$wait_status"
