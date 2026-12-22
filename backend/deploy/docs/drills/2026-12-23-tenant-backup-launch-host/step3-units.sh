#!/usr/bin/env bash
# Drill steps 3 and 4, run as root (sudo bash step3-units.sh): install the
# tenant backup units only if missing (PILOT-ONBOARDING.md step 5.1), compose
# /etc/rpg-mmo/tenant-backup.env from the host's offsite.env without printing a
# value, write the two RPG_DEPLOY_DIR drop-ins, reload and show the result.
# It never starts rpg-tenant-backup.service and never enables the timer.
set -euo pipefail
DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
ETC=/etc/systemd/system
CONF=/etc/rpg-mmo
ENV_FILE=$CONF/tenant-backup.env
RECIPIENTS=$CONF/offsite-recipients.txt
# The age private-key line marker, split so this file never contains it whole.
KEY_MARKER=AGE-SECRET; KEY_MARKER+=-KEY
stamp() { date -u +%Y-%m-%dT%H:%M:%S.%3NZ; }
[[ $(id -u) == 0 ]] || { echo 'run as root' >&2; exit 2; }
cd -- "$DEPLOY"
[[ $(pwd -P) == "$DEPLOY" ]] || { echo 'deploy directory is not canonical' >&2; exit 1; }

echo "units_step_start=$(stamp)"
for unit in rpg-notify-failure@.service rpg-tenant-backup.service rpg-tenant-backup.timer; do
    if [[ -e $ETC/$unit ]]; then echo "refuse: $ETC/$unit already exists" >&2; exit 1; fi
done
[[ ! -e $ENV_FILE ]] || { echo "refuse: $ENV_FILE already exists" >&2; exit 1; }
for unit in rpg-tenant-backup.service rpg-notify-failure@.service; do
    [[ ! -e $ETC/$unit.d ]] || { echo "refuse: $ETC/$unit.d already exists" >&2; exit 1; }
done

# Step 5.1 install line. /etc/rpg-mmo already exists (0755) and holds files the
# ubuntu-run offsite job reads, so the `install -d -m 0750 /etc/rpg-mmo` line is
# not run here: it would change the mode of the existing directory.
install -m 0644 systemd/rpg-notify-failure@.service systemd/rpg-tenant-backup.service \
    systemd/rpg-tenant-backup.timer "$ETC/"
for unit in rpg-notify-failure@.service rpg-tenant-backup.service rpg-tenant-backup.timer; do
    cmp -s "systemd/$unit" "$ETC/$unit" && echo "installed $unit (identical to checkout)"
done

# Compose the environment file from the host offsite configuration. Values stay
# in shell variables; only key names and shape checks are printed.
uri=$(sed -n 's/^OFFSITE_S3_URI=//p' "$CONF/offsite.env")
region=$(sed -n 's/^AWS_DEFAULT_REGION=//p' "$CONF/offsite.env")
[[ $uri =~ ^s3://[^/[:space:]\"\']+/[^[:space:]\"\']*$ ]] || { echo 'unexpected OFFSITE_S3_URI shape' >&2; exit 1; }
[[ $region =~ ^[a-z]{2}-[a-z]+-[0-9]$ ]] || { echo 'unexpected AWS_DEFAULT_REGION shape' >&2; exit 1; }
tmp=$(umask 077; mktemp "$CONF/.tenant-backup.env.XXXXXX")
{
    echo '# Tenant backup configuration (root-only). Composed from offsite.env for'
    echo '# s8-k3-eng-gaps/backup-launch-host; public age recipients only.'
    echo '# Never set RPG_DEPLOY_DIR here: the unit drop-in owns it.'
    printf 'TENANT_OFFSITE_S3_BASE=%s/tenants\n' "${uri%/}"
    printf 'OFFSITE_AGE_RECIPIENTS_FILE=%s\n' "$RECIPIENTS"
    printf 'AWS_DEFAULT_REGION=%s\n' "$region"
    echo 'OFFSITE_PRUNE_MODE=lifecycle'
    echo 'OFFSITE_RETENTION_DAYS=35'
    printf 'TENANT_SECRETS_RECIPIENTS_FILE=%s\n' "$RECIPIENTS"
} > "$tmp"
chown root:root -- "$tmp"
chmod 600 -- "$tmp"
mv -n -- "$tmp" "$ENV_FILE"
[[ ! -e $tmp ]] || { echo 'environment file was not published' >&2; rm -f -- "$tmp"; exit 1; }
stat -c 'env_file %n %U:%G %a' -- "$ENV_FILE"
echo "env_keys=$(grep -E '^[A-Z_]+=' "$ENV_FILE" | sed 's/=.*//' | tr '\n' ' ')"
echo "env_rpg_deploy_dir_lines=$(grep -c '^RPG_DEPLOY_DIR' "$ENV_FILE" || true)"
echo "env_base_shape_ok=$(grep -Ec '^TENANT_OFFSITE_S3_BASE=s3://[^/]+/.+/tenants$' "$ENV_FILE")"
echo "env_empty_assignments=$(grep -Ec '^[A-Z_]+=$' "$ENV_FILE" || true)"
echo "recipient_lines=$(grep -Ec '^[[:space:]]*[^#[:space:]]' "$RECIPIENTS")"
echo "recipient_lines_age1=$(grep -Ec '^age1' "$RECIPIENTS")"
echo "recipient_lines_ssh_public=$(grep -Ec '^(ssh-ed25519|ssh-rsa) ' "$RECIPIENTS" || true)"
echo "secret_key_lines_env=$(grep -c "$KEY_MARKER" "$ENV_FILE" || true)"
echo "secret_key_lines_recipients=$(grep -c "$KEY_MARKER" "$RECIPIENTS" || true)"
echo "secret_key_lines_etc_rpg_mmo=$(grep -rc "$KEY_MARKER" "$CONF" | awk -F: '{s += $NF} END {print s + 0}')"

# Step 5.1 drop-ins, the content `systemctl edit` would save.
for unit in rpg-tenant-backup.service rpg-notify-failure@.service; do
    install -d -m 0755 -- "$ETC/$unit.d"
    printf '[Service]\nEnvironment="RPG_DEPLOY_DIR=%s"\n' "$(pwd -P)" > "$ETC/$unit.d/override.conf"
    chmod 0644 -- "$ETC/$unit.d/override.conf"
    echo "--- $ETC/$unit.d/override.conf"
    cat -- "$ETC/$unit.d/override.conf"
done
systemctl daemon-reload
echo "daemon_reload=$(stamp)"
echo '--- systemctl show rpg-tenant-backup.service -p Environment -p EnvironmentFiles -p DropInPaths'
systemctl show rpg-tenant-backup.service -p Environment -p EnvironmentFiles -p DropInPaths
echo '--- systemctl show rpg-notify-failure@rpg-tenant-backup.service.service -p Environment -p DropInPaths'
systemctl show rpg-notify-failure@rpg-tenant-backup.service.service -p Environment -p DropInPaths
echo '--- systemd-analyze verify'
systemd-analyze verify "$ETC/rpg-tenant-backup.service" "$ETC/rpg-tenant-backup.timer" \
    "$ETC/rpg-notify-failure@.service" 2>&1 || echo "verify_exit=$?"
echo '--- timer state (not enabled by this step)'
systemctl is-enabled rpg-tenant-backup.timer || true
systemctl is-active rpg-tenant-backup.timer || true
echo "units_step_end=$(stamp)"
