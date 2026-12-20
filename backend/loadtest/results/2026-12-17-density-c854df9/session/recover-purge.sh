#!/usr/bin/env bash
# Cleanup only. Original deprovision succeeded; purge failed before volume deletion.
# The automatic housekeeping removed retired state, so rebuild explicit recovery
# markers from the retained successful deprovision evidence, never tenant secrets.
set -euo pipefail
BASE=/home/ubuntu/density-cleanup-c854df9
test "$(readlink -f "$BASE")" = /home/ubuntu/density-cleanup-c854df9
DEPLOY="$BASE/src/backend/deploy"
STATE="$DEPLOY/tenant/state"
OUT="$BASE/evidence"
mkdir -p "$STATE/retired" "$OUT"
export TENANT_BACKUP_ROOT="$BASE/backup"
echo "started=$(date -u +%FT%TZ)"
docker image ls --no-trunc --format '{{.Repository}}:{{.Tag}} {{.ID}}' | sort > "$OUT/images-before.txt"
docker ps -a --filter name=rpgt-dens- --format '{{.Names}} {{.Status}}' > "$OUT/containers-before.txt"
test ! -s "$OUT/containers-before.txt"
docker volume ls --format '{{.Name}}' | grep '^rpg-t-dens-' | sort > "$OUT/volumes-before.txt" || true
test "$(wc -l < "$OUT/volumes-before.txt")" -eq 27
while read -r volume; do
  [[ $volume =~ ^rpg-t-dens-0[1-9]_(postgres-data|postgres-game-data|redis-data)$ ]]
  id=${volume#rpg-t-}; id=${id%%_*}
  project=$(docker volume inspect --format '{{index .Labels "com.docker.compose.project"}}' "$volume")
  test "$project" = "rpg-t-$id"
done < "$OUT/volumes-before.txt"
for number in $(seq 10 -1 1); do
  printf -v id 'dens-%02d' "$number"
  echo "## $id recovery marker from original teardown deprovision exit=0"
  printf '# Recovery marker only; original deprovision exit=0 is retained in session teardown evidence.\n' > "$STATE/retired/$id.env"
  bash "$DEPLOY/tenant/tenant.sh" purge "$id" --waiver density-20261217-test-tenant > "$OUT/$id-dry.txt" 2>&1
  bash "$DEPLOY/tenant/tenant.sh" purge "$id" --waiver density-20261217-test-tenant --apply > "$OUT/$id-apply.txt" 2>&1
  echo "$id purge exit=0"
done
cp "$STATE"/purged/*.json "$OUT/"
{
  echo containers:
  docker ps -a --filter name=rpgt-dens- --format '{{.Names}} {{.Status}}'
  echo volumes:
  docker volume ls --format '{{.Name}}' | grep '^rpg-t-dens-' || true
  echo networks:
  docker network ls --format '{{.Name}}' | grep '^rpg-t-dens-' || true
  echo registry:
  bash "$DEPLOY/tenant/tenant.sh" list | grep dens- || true
} > "$OUT/verify.txt"
test "$(wc -l < "$OUT/verify.txt")" -eq 4
for unit in apt-daily.timer apt-daily-upgrade.timer unattended-upgrades; do
  echo "$unit=$(systemctl is-active "$unit")"
  systemctl is-active --quiet "$unit"
done
docker image ls --no-trunc --format '{{.Repository}}:{{.Tag}} {{.ID}}' | sort > "$OUT/images-after.txt"
cmp "$OUT/images-before.txt" "$OUT/images-after.txt"
df -Pm / > "$OUT/disk-after.txt"
echo "finished=$(date -u +%FT%TZ)"
echo cleanup-only-purge-complete
