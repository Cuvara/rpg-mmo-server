#!/usr/bin/env bash
# Prints UTC time, load average and, for each ghrunner Runner.Worker, its pid and whether
# its job is still inside hooks/job-started.sh (blocked by the deploy hold).
printf '%s load=%s' "$(date -u +%FT%TZ)" "$(cut -d' ' -f1-3 /proc/loadavg)"
for w in $(pgrep -u ghrunner -f 'Runner.Worker spawnclient'); do
  hook=$(pgrep -u ghrunner -f 'hooks/job-started.sh' | while read -r h; do
    p=$h; while [ "$p" -gt 1 ]; do [ "$p" = "$w" ] && { echo "$h"; break; }; p=$(ps -o ppid= -p "$p" | tr -d ' '); [ -n "$p" ] || break; done; done | head -1)
  printf ' worker=%s hook=%s' "$w" "${hook:-none}"
done
printf ' ghrunner_cpu=%s\n' "$(ps -u ghrunner -o pcpu= | awk '{s+=$1} END {print s+0}')"
