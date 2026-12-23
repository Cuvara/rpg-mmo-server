#!/usr/bin/env bash
# Drill-only, read-only: print every container (running or not) as a JSON array
# with id and image id (first 12 hex digits), name, state, start time and restart
# count. No env, no labels.
set -euo pipefail
ids=$(docker ps -aq --no-trunc)
if [[ -z $ids ]]; then echo '[]'; exit 0; fi
# shellcheck disable=SC2086
docker inspect $ids --format '{{json .Id}} {{json .Name}} {{json .Image}} {{json .State.Status}} {{json .State.StartedAt}} {{.RestartCount}}' |
    sort -k2 |
    awk 'BEGIN { print "[" } { if (NR > 1) print ","; printf "  {\"id\": %s\", \"name\": %s, \"image\": %s\", \"status\": %s, \"started\": %s, \"restarts\": %s}", substr($1, 1, 13), $2, substr($3, 1, 20), $4, $5, $6 } END { print ""; print "]" }'
