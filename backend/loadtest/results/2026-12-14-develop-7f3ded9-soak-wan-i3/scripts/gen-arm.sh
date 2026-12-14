#!/usr/bin/env bash
# Soak I3-WAN: generator side of the run, in Git Bash on the Windows workstation.
# Usage: gen-arm.sh <run_id> <duration_s> <out_dir> <env_file>
#
# env_file   exports JWT_SECRET and JOIN_TOKEN_SECRET (a temp file outside the repository, deleted by
#            the caller afterwards). Its content is never printed or copied.
# LOADTEST   path of loadtest.exe (default: the pipeline work dir bin/loadtest.exe).
# Needs an SSH local forward 127.0.0.1:19101 -> server 127.0.0.1:9101 (the /metrics scrape at start and
# end only; it is not on the game path). The game traffic goes straight to 16.178.84.194:9000 over UDP.
#
# Samplers (all stamped with `date -u +%FT%T.%3NZ`, all stopped at the end):
#   typeperf       1 Hz   workstation total CPU and the loadtest process CPU
#   tcp-rtt.log    ~1 Hz  TCP connect time to 16.178.84.194:443 (path RTT probe; ICMP is not open in the SG)
#   lan-ping.log   ~1 Hz  ping of the LAN default gateway (local hiccup probe; the address is not logged)
#   agents.log     300 s  process counts of agent sessions (claude, codex, node, dotnet, Unity)
#   netstat -s -p udp and w32tm stripchart (time.aws.com) before and after
set -uo pipefail
export MSYS_NO_PATHCONV=1

RUN_ID="${1:?run_id}"; DUR="${2:?duration_s}"; OUT="${3:?out_dir}"; ENVF="${4:?env_file}"
SERVER_IP=16.178.84.194
LOADTEST="${LOADTEST:-$HOME/.local/state/rpg-factory/pipeline/soak-wan-i3/work/bin/loadtest.exe}"
[ -f "$LOADTEST" ] || { echo "loadtest.exe not found: $LOADTEST" >&2; exit 2; }
[ -f "$ENVF" ] || { echo "env file not found" >&2; exit 2; }
mkdir -p "$OUT"
OUTW=$(cygpath -m "$OUT")

set -a; . "$ENVF"; set +a
[ -n "${JWT_SECRET:-}" ] && [ -n "${JOIN_TOKEN_SECRET:-}" ] || { echo "env file lacks JWT_SECRET or JOIN_TOKEN_SECRET" >&2; exit 2; }

now() { date -u +%FT%T.%3NZ; }
PIDS=()
cleanup() { for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null; done; }
trap cleanup EXIT

sha256sum "$LOADTEST" > "$OUT/loadtest-sha256.txt"
{ echo "run_id $RUN_ID"; echo "duration_s $DUR"; echo "host_cpus $NUMBER_OF_PROCESSORS"; } > "$OUT/generator-facts.txt"

# Before: UDP counters and clock offset against Amazon Time Sync's public pool name.
netstat -s -p UDP > "$OUT/netstat-udp-before.txt" 2>&1
w32tm /stripchart /computer:time.aws.com /samples:5 /dataonly > "$OUT/w32tm-before.txt" 2>&1

# Path RTT probe: TCP connect to :443 (no ICMP). Columns: stamp time_connect_s curl_exit.
( while true; do
    t=$(now)
    c=$(curl -s -o /dev/null -k --max-time 2 -w '%{time_connect}' "https://$SERVER_IP/" 2>/dev/null); rc=$?
    echo "$t ${c:-0} $rc"
    sleep 1
  done ) > "$OUT/tcp-rtt.log" 2>/dev/null &
PIDS+=($!)

# Local hiccup probe: LAN default gateway. Logs only the stamp and time= (or timeout), never the address.
GW=$(powershell.exe -NoProfile -Command "(Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object RouteMetric | Select-Object -First 1).NextHop" 2>/dev/null | tr -d '\r\n ')
if [ -n "$GW" ]; then
  ( while true; do
      t=$(now)
      r=$(ping -n 1 -w 1000 "$GW" 2>&1 | grep -oiE 'time[=<][0-9]+ms' | head -1)
      echo "$t ${r:-timeout}"
      sleep 1
    done ) > "$OUT/lan-ping.log" 2>/dev/null &
  PIDS+=($!)
else
  echo "no default gateway found; lan ping not sampled" > "$OUT/lan-ping.log"
fi

# Agent session counts every 5 minutes (a noise-source record, not a bound).
( while true; do
    l=$(tasklist /FO CSV /NH 2>/dev/null)
    printf '%s' "$(now)"
    for im in claude.exe codex.exe node.exe dotnet.exe Unity.exe; do
      printf ' %s=%s' "${im%.exe}" "$(printf '%s\n' "$l" | grep -ci "^\"$im\"")"
    done
    printf '\n'
    sleep 300
  done ) > "$OUT/agents.log" 2>/dev/null &
PIDS+=($!)

# The run. Started in the background so typeperf can attach to the loadtest process instance.
now > "$OUT/generator-start-utc.txt"
"$LOADTEST" -join direct -sealed -encoding proto -movement cluster -players 10 -ramp 2 \
  -tick-rate 15 -warmup 30s -baseline-entities 300 \
  -gameserver-addr "$SERVER_IP:9000" -server-id gs-dotnet-map_01 \
  -gateway-metrics '' -gameserver-metrics http://127.0.0.1:19101/metrics \
  -duration "${DUR}s" -label "$RUN_ID" -json "$OUTW/result.json" \
  > "$OUT/loadtest-stdout.txt" 2> "$OUT/loadtest.err" &
LT=$!
sleep 3
# typeperf self-terminates after the sample count (duration + 5 min margin); it logs to CSV at 1 Hz.
typeperf '\Processor(_Total)\% Processor Time' '\Process(loadtest)\% Processor Time' \
  -si 1 -sc $((DUR + 300)) -y -f CSV -o "$OUTW/typeperf.csv" > "$OUT/typeperf.out" 2>&1 &
PIDS+=($!)

wait "$LT"; echo $? > "$OUT/loadtest-exit.txt"
now > "$OUT/generator-end-utc.txt"

# After.
netstat -s -p UDP > "$OUT/netstat-udp-after.txt" 2>&1
w32tm /stripchart /computer:time.aws.com /samples:5 /dataonly > "$OUT/w32tm-after.txt" 2>&1
cleanup
PIDS=()
echo done > "$OUT/DONE"
