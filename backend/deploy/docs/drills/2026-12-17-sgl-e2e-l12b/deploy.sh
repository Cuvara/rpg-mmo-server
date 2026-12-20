#!/bin/bash
# Drill-only VM wrapper. Every tenant deploy output line receives a UTC millisecond timestamp.
set +x
set -uo pipefail
[[ $# == 2 && $2 =~ ^[a-zA-Z0-9_-]+$ ]] || { echo 'usage: deploy.sh <image-ref> <label>' >&2; exit 2; }
root=${L12B_ROOT:-"$HOME/l12b-drill"}; tenant=${L12B_TENANT:-l12btest}
cd "$root/base/backend/deploy" || exit 1
E="tenant/state/env/$tenant.env"
val() { local v; v=$(grep -E "^$1=" "$E" | tail -1 | cut -d= -f2-); v=${v%\"}; v=${v#\"}; printf '%s' "$v"; }
export NAKAMA_SERVER_KEY="$(val NAKAMA_SERVER_KEY)" TRANSPORT_KEY="$(val TRANSPORT_KEY)" JWT_SECRET="$(val JWT_SECRET)"
[[ -n $NAKAMA_SERVER_KEY && -n $TRANSPORT_KEY && -n $JWT_SECRET ]] || { echo 'Missing tenant credentials' >&2; exit 1; }
export PATH="$root/go/bin:$PATH"
s=$(date -u +%s%3N); echo "DEPLOY $2 start $(date -u +%Y-%m-%dT%H:%M:%S.%3NZ) image=$1"
log="$root/deploy-$2.log"; : > "$log" || exit 1
./tenant/tenant.sh deploy "$tenant" --image "$1" --apply 2>&1 | while IFS= read -r line || [[ -n $line ]]; do
  for secret in "$NAKAMA_SERVER_KEY" "$TRANSPORT_KEY" "$JWT_SECRET"; do line=${line//"$secret"/[REDACTED]}; done
  printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%S.%3NZ)" "$line"
done | tee -a "$log"
statuses=("${PIPESTATUS[@]}"); e=$(date -u +%s%3N); rc=${statuses[0]}
echo "DEPLOY $2 end $(date -u +%Y-%m-%dT%H:%M:%S.%3NZ) rc=$rc duration_ms=$((e-s))"
((rc != 0)) || { ((statuses[1] == 0 && statuses[2] == 0)) || rc=1; }; exit "$rc"
