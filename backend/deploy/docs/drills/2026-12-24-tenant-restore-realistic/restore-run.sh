#!/usr/bin/env bash
# Drill-only: dry run, timed --apply, identity and plaintext shred, registry, checks
# and smoke for one restore. Run as root from the VM checkout's backend/deploy with
# /etc/rpg-mmo/tenant-backup.env exported and TENANT_RUNTIME_DIR set:
#   restore-run.sh <tenant> <set id> <drill dir>
set -uo pipefail
id=$1 set=$2 drill=$3
identity=/dev/shm/rrdrill/identity work=/dev/shm/rrdrill/set
ts() { date -u +%FT%T.%3NZ; }
echo "DRYRUN_START $(ts)"
bash tenant/restore-tenant.sh "$id" --set "$set" --identity "$identity" --dir "$work" || { echo "DRYRUN_FAILED $(ts)"; exit 1; }
echo "RTO_START $(ts)"
bash tenant/restore-tenant.sh "$id" --set "$set" --identity "$identity" --dir "$work" --apply
rc=$?
echo "APPLY_END $(ts) exit=$rc"
echo "work_dir_bytes $(du -sb "$work" 2>/dev/null | cut -f1)"
shred -u "$identity" /dev/shm/rrdrill/recipient.txt && echo "IDENTITY_SHREDDED $(ts)"
find "$work" -type f -exec shred -u {} + 2>/dev/null; rm -rf /dev/shm/rrdrill && echo "WORKDIR_REMOVED $(ts)"
[[ $rc == 0 ]] || exit "$rc"
sleep 5
bash "$drill/redis-ttl.sh" "$id"
bash "$drill/checks.sh" "$id"
echo "SMOKE_START $(ts)"
bash "$drill/smoke.sh" "$id"
src=$?
echo "SMOKE_END $(ts) exit=$src"
