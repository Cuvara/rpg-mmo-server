#!/usr/bin/env bash
# Drill step 4 (second half), run as root (sudo bash step4-dryrun.sh): the
# backup plan with the unit's environment file exported in a child shell, and
# a transient unit that reports the identity path the service will resolve.
# Redacts the bucket to <offsite>. Writes nothing (no --apply).
set -euo pipefail
DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
ENV_FILE=/etc/rpg-mmo/tenant-backup.env
[[ $(id -u) == 0 ]] || { echo 'run as root' >&2; exit 2; }
echo "dry_run_time=$(date -u +%Y-%m-%dT%H:%M:%S.%3NZ)"
(
    set -a
    # shellcheck disable=SC1090
    . "$ENV_FILE"
    set +a
    cd -- "$DEPLOY"
    bash tenant/backup-tenants.sh --tenant bklaunch
) 2>&1 | sed -E 's#s3://[^/[:space:]]+#<offsite>#g'
echo "dry_run_exit=${PIPESTATUS[0]}"
# HOME as the backup service sees it: systemd sets HOME only with User=, and
# backup-tenants.sh then falls back to /root for the identity path.
systemd-run --quiet --wait --pipe --collect -p EnvironmentFile="$ENV_FILE" -p UMask=0077 \
    /bin/bash -c 'id=${TENANT_SECRETS_IDENTITY:-${HOME:-/root}/.config/rpg-mmo/tenant-secrets/identity}; echo "service_home=${HOME:-unset} identity_path=$id"; stat -c "identity_stat %U:%G %a %F" "$id"'
