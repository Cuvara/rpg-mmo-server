#!/usr/bin/env bash
# Read-only observation of the first scheduled rpg-tenant-backup.service run.
# Runs as ubuntu on the VM; sudo for root-only reads. Redacts the bucket to
# <offsite> and encrypted object names to their prefix. Starts nothing.
set -u
red() { sed -E -e 's#s3://[^/[:space:]]+#<offsite>#g' \
  -e 's#\b(meta|gamestate|redis)-[0-9A-Za-z._-]*\.(dump|rdb)\.age#\1-<redacted>.\2.age#g'; }
echo "== now $(date -u +%FT%T.%3NZ)"
echo "== timer"
systemctl show rpg-tenant-backup.timer -p LastTriggerUSec -p NextElapseUSecRealtime -p UnitFileState -p ActiveState
systemctl list-timers rpg-tenant-backup.timer --no-pager
echo "== service"
systemctl show rpg-tenant-backup.service -p Result -p ExecMainStatus -p ExecMainStartTimestamp -p ExecMainExitTimestamp -p NRestarts
echo "== notify-failure unit"
systemctl show rpg-notify-failure@rpg-tenant-backup.service.service -p ActiveState -p ExecMainStartTimestamp -p Result
echo "== journal (rpg-tenant-backup.service since 2026-12-23 04:40)"
sudo journalctl -u rpg-tenant-backup.service --since '2026-12-23 04:40' --no-pager -o short-iso-precise | red
echo "== journal (systemd lines naming the timer/service since 04:40)"
sudo journalctl _PID=1 --since '2026-12-23 04:40' --until '2026-12-23 05:10' --no-pager -o short-iso-precise | grep -E 'rpg-tenant-backup|rpg-notify-failure' | red
echo "== run manifests (newest 5)"
sudo ls -l --time-style=+%FT%TZ /var/backups/rpg-mmo-tenants/runs/ | tail -n 5
NEW=$(sudo ls -1t /var/backups/rpg-mmo-tenants/runs/ | head -n 1)
echo "== newest run manifest: $NEW (columns tenant step result offsite_set_id)"
sudo cut -f1-4 "/var/backups/rpg-mmo-tenants/runs/$NEW"
echo "rows_excluding_header=$(sudo tail -n +2 "/var/backups/rpg-mmo-tenants/runs/$NEW" | wc -l)"
SET=$(sudo awk -F'\t' '$1=="bklaunch"{print $4}' "/var/backups/rpg-mmo-tenants/runs/$NEW" | tail -n 1)
echo "== off-host set $SET"
BASE=$(sudo sed -n 's/^TENANT_OFFSITE_S3_BASE=//p' /etc/rpg-mmo/tenant-backup.env | tr -d '"')
REGION=$(sudo sed -n 's/^AWS_DEFAULT_REGION=//p' /etc/rpg-mmo/tenant-backup.env | tr -d '"')
PFX="$BASE/bklaunch/$SET/"
if [ -n "$SET" ]; then
  L=$(AWS_DEFAULT_REGION="$REGION" aws s3 ls --recursive "$PFX" 2>&1); rc=$?
  echo "aws_s3_ls_exit=$rc"
  # columns: size, key relative to the set, with names redacted
  KEYROOT="${BASE#s3://}"; KEYROOT="${KEYROOT#*/}/bklaunch/$SET/"
  printf '%s\n' "$L" | awk -v k="$KEYROOT" '{size=$3; key=$4; sub("^" k, "", key); print size, key}' | red
  echo "object_count=$(printf '%s\n' "$L" | grep -c .)"
  echo "top_level_count=$(printf '%s\n' "$L" | awk -v k="$KEYROOT" '{key=$4; sub("^" k, "", key); if (key !~ /\//) n++} END{print n+0}')"
  T=$(mktemp -d /dev/shm/obs.XXXXXX)
  AWS_DEFAULT_REGION="$REGION" aws s3 cp --only-show-errors "${PFX}manifest.txt" "$T/manifest.txt"; echo "manifest_cp_exit=$?"
  echo "manifest_lines=$(wc -l < "$T/manifest.txt")"
  echo "== manifest.txt (redacted)"; red < "$T/manifest.txt"
  rm -rf "$T"
fi
echo "== local dumps for that set"
sudo ls -l --time-style=+%FT%TZ /var/backups/rpg-mmo-tenants/bklaunch/ 2>/dev/null | tail -n 8 | red
echo "== burn-in collector"
systemctl show rpg-burn-in-collect.service -p Result -p ExecMainExitTimestamp
systemctl show rpg-burn-in-collect.timer -p LastTriggerUSec -p NextElapseUSecRealtime
echo "== read-only extras"
stat -c '%a %U:%G %n' /etc/rpg-mmo
systemctl show rpg-offsite-backup.service -p Result -p ExecMainStatus -p ExecMainExitTimestamp
echo "== tenant list"
cd /home/ubuntu/rpg-mmo-server/backend/deploy && sudo TENANT_RUNTIME_DIR=/dev/shm/rpg-mmo-tenants-root bash tenant/tenant.sh list
df -h / | tail -n 1
echo "== end $(date -u +%FT%T.%3NZ)"
