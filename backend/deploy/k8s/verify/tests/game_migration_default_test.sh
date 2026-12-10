#!/usr/bin/env bash
# Offline regression for the default of VERIFY_GAME_MIGRATION.
# The literal default `2` went stale when migrations 003 and 004 were added, and
# every check that compares schema_migrations with it failed against a correct
# database. verify.sh now derives the default from the migration files
# (latest_game_migration in lib/common.sh). This test proves that:
#   1. latest_game_migration prints the highest NNN_ prefix of
#      backend/deploy/db/migrations/gamestate and of the canonical
#      GameServer/Persistence/Migrations (the two must agree);
#   2. no target file and no check pins a literal migration version again.
# Run: bash backend/deploy/k8s/verify/tests/game_migration_default_test.sh
set -uo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
VERIFY="$(cd -- "$HERE/.." && pwd)"
DEPLOY="$(cd -- "$VERIFY/../.." && pwd)"
BACKEND="$(cd -- "$DEPLOY/.." && pwd)"
PASS=0
FAIL=0
ok() { PASS=$((PASS + 1)); echo "ok   - $1"; }
bad() { FAIL=$((FAIL + 1)); echo "FAIL - $1"; }

highest() {
  local f n max=0
  for f in "$1"/[0-9][0-9][0-9]_*.sql; do
    [ -e "$f" ] || continue
    n=$((10#$(basename "$f" | cut -c1-3)))
    [ "$n" -gt "$max" ] && max=$n
  done
  echo "$max"
}

ops=$(highest "$DEPLOY/db/migrations/gamestate")
canon=$(highest "$BACKEND/gameserver-dotnet/GameServer/Persistence/Migrations")
if [ "$ops" -gt 0 ] && [ "$ops" = "$canon" ]; then
  ok "ops copies and canonical migrations agree on the highest version ($ops)"
else
  bad "highest migration: ops copies $ops, canonical $canon"
fi

# shellcheck source=../lib/common.sh
source "$VERIFY/lib/common.sh"
got=$(latest_game_migration)
if [ "$got" = "$ops" ]; then
  ok "latest_game_migration prints $got"
else
  bad "latest_game_migration printed '$got', want '$ops'"
fi

if grep -q 'VERIFY_GAME_MIGRATION:=$(latest_game_migration)' "$VERIFY/verify.sh"; then
  ok "verify.sh derives the default from latest_game_migration"
else
  bad "verify.sh does not default VERIFY_GAME_MIGRATION to \$(latest_game_migration)"
fi

pinned=$(grep -nE '^[[:space:]]*(export[[:space:]]+)?VERIFY_GAME_MIGRATION=[0-9]' "$VERIFY"/targets/*.env 2>/dev/null)
if [ -z "$pinned" ]; then
  ok "no target pins a literal VERIFY_GAME_MIGRATION"
else
  bad "a target pins a literal VERIFY_GAME_MIGRATION (it goes stale on the next migration): $pinned"
fi

literal=$(grep -nE 'VERIFY_GAME_MIGRATION:[-=][0-9]' "$VERIFY"/verify.sh "$VERIFY"/lib/*.sh 2>/dev/null)
if [ -z "$literal" ]; then
  ok "no check falls back to a literal migration version"
else
  bad "a literal fallback for VERIFY_GAME_MIGRATION is back: $literal"
fi

echo "RESULT: $PASS passed, $FAIL failed"
[ "$FAIL" -eq 0 ] && echo "RESULT=PASS" || { echo "RESULT=FAIL"; exit 1; }
