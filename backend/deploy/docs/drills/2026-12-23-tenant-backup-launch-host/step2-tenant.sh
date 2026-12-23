#!/usr/bin/env bash
# Drill step 2, run as root (sudo bash step2-tenant.sh): create the host's
# tenant-secrets identity once (TENANTS.md "Create the key (once per host)"),
# then provision, start and inspect the throwaway tenant bklaunch.
# Prints no secret value: the private key is never echoed, the provisioner
# prints <random> placeholders, and the final scan prints match counts only.
set -uo pipefail
DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
ID_DIR=/root/.config/rpg-mmo/tenant-secrets
ID_FILE=$ID_DIR/identity
LOG_DIR=${1:?usage: step2-tenant.sh <log-dir>}
# The age private-key line marker, split so this file never contains it whole.
KEY_MARKER=AGE-SECRET; KEY_MARKER+=-KEY
stamp() { date -u +%Y-%m-%dT%H:%M:%S.%3NZ; }
[[ $(id -u) == 0 ]] || { echo 'run as root' >&2; exit 2; }
cd -- "$DEPLOY"

echo "identity_step_start=$(stamp)"
if [[ -e $ID_FILE ]]; then
    echo 'identity=existing (not replaced)'
else
    mkdir -p -- /root/.config/rpg-mmo
    install -d -m 700 -- "$ID_DIR"
    (umask 077; age-keygen -o "$ID_FILE" >/dev/null 2>&1) || { echo 'age-keygen failed' >&2; exit 1; }
    chmod 600 -- "$ID_FILE"
    echo 'identity=created'
fi
stat -c 'identity_dir %U:%G %a' -- "$ID_DIR"
stat -c 'identity_file %U:%G %a %F' -- "$ID_FILE"
echo "identity_secret_key_lines=$(grep -c "$KEY_MARKER" -- "$ID_FILE")"
export TENANT_SECRETS_RECIPIENTS_FILE=/etc/rpg-mmo/offsite-recipients.txt
# Deviation (run lead decision): the default /dev/shm/rpg-mmo-tenants is owned by
# another user and may belong to another task; root's tenants use their own root.
export TENANT_RUNTIME_DIR=/dev/shm/rpg-mmo-tenants-root
echo "TENANT_RUNTIME_DIR=$TENANT_RUNTIME_DIR"
echo "recovery_recipient_lines=$(awk 'NF && $1 !~ /^#/' "$TENANT_SECRETS_RECIPIENTS_FILE" | grep -c '^age1')"

rc=0
echo "provision_start=$(stamp)"
bash tenant/tenant.sh provision bklaunch --apply > "$LOG_DIR/provision.log" 2>&1; p=$?
echo "provision_end=$(stamp) exit=$p"
((p == 0)) || exit 1
echo "start_start=$(stamp)"
bash tenant/tenant.sh start bklaunch --apply > "$LOG_DIR/start.log" 2>&1; s=$?
echo "start_end=$(stamp) exit=$s"
((s == 0)) || rc=1
sleep 20
echo "status_time=$(stamp)"
bash tenant/tenant.sh status bklaunch > "$LOG_DIR/status.log" 2>&1; echo "status_exit=$?"
bash tenant/tenant.sh list > "$LOG_DIR/list.log" 2>&1; echo "list_exit=$?"

# Secret scan: decrypt the store in memory and count each value's occurrences
# in the logs written above. Only the total count is printed.
matches=0
while IFS= read -r line; do
    value=${line#*=}
    [[ ${#value} -ge 8 ]] || continue
    n=$(cat "$LOG_DIR"/provision.log "$LOG_DIR"/start.log "$LOG_DIR"/status.log "$LOG_DIR"/list.log | grep -cF -- "$value" || true)
    matches=$((matches + n))
done < <(age -d -i "$ID_FILE" < tenant/state/secrets/bklaunch.env.age | grep -E '^[A-Z0-9_]+=')
echo "secret_values_in_logs=$matches"
exit "$rc"
