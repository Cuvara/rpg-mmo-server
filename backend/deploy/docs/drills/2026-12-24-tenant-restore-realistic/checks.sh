#!/usr/bin/env bash
# Drill-only, read-only: count and checksum every seeded table of one tenant.
# md5 over the ordered per-row digests keeps the aggregate far below the 1 GB
# text limit of string_agg; it changes when any row's text changes.
# Index and bitmap scans are disabled for the session: an ordered aggregate over
# the primary-key index reads the heap at random and took minutes per million
# rows on this disk; a sequential scan plus an in-memory sort takes seconds.
# Usage (root on the VM): checks.sh <tenant>
set -euo pipefail
id=${1:?tenant id}
game=rpgt-$id-postgres-game meta=rpgt-$id-postgres
q() { docker exec -i "$1" sh -c 'exec psql -X -q -tA -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"'; }
SET_SCAN="SET enable_indexscan=off; SET enable_indexonlyscan=off; SET enable_bitmapscan=off; SET work_mem='256MB';"
row() { # <container> <label> <table> <order by> [where]
    local out
    out=$(echo "$SET_SCAN SELECT count(*)||' '||coalesce(md5(string_agg(md5(t::text), '' ORDER BY $4)),'-') FROM $3 t ${5:-};" | q "$1")
    printf '%s %s\n' "$2" "$out"
}
echo "checks tenant=$id time=$(date -u +%FT%T.%3NZ)"
row "$game" game.player_states player_states user_id
row "$game" game.character_state character_state character_id
row "$game" game.character_items character_items instance_id
row "$game" game.character_currencies character_currencies 'character_id, currency_id'
row "$game" game.item_grants item_grants grant_id
row "$game" game.character_changesets character_changesets operation_id
row "$game" game.economy_ops economy_ops operation_id
row "$meta" meta.users_nonsystem users id "WHERE id <> '00000000-0000-0000-0000-000000000000'"
row "$meta" meta.storage storage 'collection, key, user_id'
echo "game.db_bytes $(echo 'SELECT pg_database_size(current_database());' | q "$game")"
echo "meta.db_bytes $(echo 'SELECT pg_database_size(current_database());' | q "$meta")"
echo "done time=$(date -u +%FT%T.%3NZ)"
