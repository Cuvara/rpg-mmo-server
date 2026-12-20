#!/bin/bash
# Drill-only VM wrapper for l12bprobe.
set +x
set -uo pipefail
[[ $# == 2 ]] || { echo 'usage: probe.sh <sgl-id> <label>' >&2; exit 2; }
root=${L12B_ROOT:-"$HOME/l12b-drill"}; tenant=${L12B_TENANT:-l12btest}
cd "$root/base/backend/deploy" || exit 1; E="tenant/state/env/$tenant.env"
val() { local v; v=$(grep -E "^$1=" "$E" | tail -1 | cut -d= -f2-); v=${v%\"}; v=${v#\"}; printf '%s' "$v"; }
key=$(val NAKAMA_SERVER_KEY); tk=$(val TRANSPORT_KEY)
[[ -n $key && -n $tk ]] || { echo 'Missing tenant credentials' >&2; exit 1; }
echo "PROBE $2 start $(date -u +%Y-%m-%dT%H:%M:%S.%3NZ) sgl=$1"
TRANSPORT_KEY="$tk" timeout 150 "$root/l12bprobe" -nakama "${L12B_NAKAMA:-http://127.0.0.1:20008}" -server-key "$key" -gateway "${L12B_GATEWAY:-127.0.0.1:20000}" -map map_01 -budget 120s -hits 4 -sgl-id "$1" 2>&1 | while IFS= read -r line || [[ -n $line ]]; do
  line=${line//"$key"/[REDACTED]}; line=${line//"$tk"/[REDACTED]}; printf '%s\n' "$line"
done
statuses=("${PIPESTATUS[@]}"); rc=${statuses[0]}
echo "PROBE $2 rc=$rc end $(date -u +%Y-%m-%dT%H:%M:%S.%3NZ)"; ((rc != 0)) || { ((statuses[1] == 0)) || rc=1; }; exit "$rc"
