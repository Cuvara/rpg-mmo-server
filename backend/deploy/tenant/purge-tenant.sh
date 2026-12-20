#!/usr/bin/env bash
# Permanent cleanup of a deprovisioned tenant. Default: read-only plan.
# Release history is retained: it contains image references, never env contents.
# Requires Python 3 (stdlib only). Off-host sets are NEVER deleted; lifecycle
# eligibility follows DISASTER-RECOVERY.md, Variant B: 35 current + 7 noncurrent
# days. S3 execution is asynchronous; these dates are not deletion guarantees.
set -euo pipefail
set +x
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
source "$HERE/lib.sh"
usage() { echo 'Usage: purge-tenant.sh <id> (--export-manifest <path> | --waiver <id>) [--apply] [--json]'; }
APPLY=0 JSON=0 ID='' MANIFEST='' WAIVER=''
while (($#)); do
    case $1 in
        --apply) APPLY=1; shift ;;
        --json) JSON=1; shift ;;
        --export-manifest|--waiver)
            [[ $# -ge 2 && -n $2 && $2 != --* ]] || tenant_fail 'Missing purge proof value'
            if [[ $1 == --export-manifest ]]; then
                [[ -z $MANIFEST ]] || tenant_fail 'Duplicate export proof'
                MANIFEST=$2
            else
                [[ -z $WAIVER ]] || tenant_fail 'Duplicate waiver'
                WAIVER=$2
            fi
            shift 2 ;;
        -h|--help) usage; exit 0 ;;
        -*) usage >&2; exit 2 ;;
        *) [[ -z $ID ]] || { usage >&2; exit 2; }; ID=$1; shift ;;
    esac
done
[[ -n $ID ]] || { usage >&2; exit 2; }
[[ -n $MANIFEST && -z $WAIVER || -z $MANIFEST && -n $WAIVER ]] || tenant_fail 'Exactly one export manifest or waiver is required'
[[ -z $WAIVER || $WAIVER =~ ^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$ ]] || tenant_fail 'Waiver must be a safe non-empty token (maximum 128 characters)'
tenant_setup "$ID"
command -v python3 >/dev/null || tenant_fail 'Python 3 is required for purge verification'
# Applies serialize all checks and mutations with provision/start/deprovision.
# Dry runs acquire no lock and create no directories or temporary files.
[[ -d $STATE_DIR ]] || tenant_fail 'No retired tenant state exists'
tenant_lock
if [[ -e $REGISTRY ]]; then
    [[ -f $REGISTRY && -r $REGISTRY && ! -L $REGISTRY ]] || tenant_fail 'Cannot read tenant registry safely'
    registered=$(awk -F '\t' -v name="$ENVIRONMENT" '$1 == name {print "present"}' "$REGISTRY") || tenant_fail 'Cannot read tenant registry'
    [[ -z $registered ]] || tenant_fail 'Tenant is still registered; deprovision first'
fi
[[ ! -e $ENV_FILE && ! -L $ENV_FILE && ! -e $TLS_CERT_DIR && ! -L $TLS_CERT_DIR ]] || tenant_fail 'Active tenant state remains; deprovision first'
[[ ! -e $(tenant_secrets_path) && ! -L $(tenant_secrets_path) ]] || tenant_fail 'Active tenant secret store remains; deprovision first'
[[ -f $RETIRED_ENV_FILE || -f $RETIRED_PRUNED_FILE || -f $(tenant_secrets_retired_path) || -d $RETIRED_TLS_DIR || -f $STATE_DIR/volumes/$TENANT_ID.anonymous || -f $STATE_DIR/purged/$TENANT_ID.json ]] || tenant_fail 'No retired tenant state proves this tenant existed'
containers=$(docker ps -a --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Names}}') || tenant_fail 'Cannot check Docker containers; refusing purge'
[[ -z $containers ]] || tenant_fail 'Tenant containers still exist (running or stopped); remove them before purge'
named=$(docker volume ls --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Name}}') || tenant_fail 'Cannot list tenant volumes'
anonymous=$(tenant_anon_volumes_list "$TENANT_ID") || tenant_fail 'Cannot read anonymous volume ledger'
NAMED=()
while IFS= read -r volume; do
    [[ -n $volume ]] || continue
    [[ $volume =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || tenant_fail 'Malformed Docker volume name'
    owner=$(docker volume inspect --format '{{index .Labels "com.docker.compose.project"}}' "$volume") || tenant_fail 'Cannot inspect named volume ownership'
    [[ $owner == "$PROJECT" ]] || tenant_fail 'Named volume belongs to another project'
    NAMED+=("$volume")
done <<< "$named"
# Validate every ledger entry before deleting anything. The shared remover
# additionally checks labels immediately before removal and retains failures.
while IFS= read -r volume; do
    [[ -n $volume ]] || continue
    if ! owner=$(LC_ALL=C tenant_anon_volume_label "$volume" 2>&1); then
        [[ $owner == *'No such volume:'* || $owner == *'no such volume:'* || $owner == *': no such volume' ]] || tenant_fail 'Cannot inspect anonymous volume ownership'
    else
        [[ $owner == 'anonymous|' ]] || tenant_fail 'Recorded anonymous volume ownership changed; refusing purge'
    fi
done <<< "$anonymous"
BACKUP_ROOT=$(realpath -ms -- "${TENANT_BACKUP_ROOT:-/var/backups/rpg-mmo-tenants}") || tenant_fail 'Cannot resolve backup root'
WATCH_DIR=$(realpath -ms -- "$WATCH_DIR") || tenant_fail 'Cannot resolve watch directory'
PLAN=$(python3 "$HERE/purge-state.py" plan "$TENANT_ID" "$STATE_DIR" "$BACKUP_ROOT" "$WATCH_DIR" "$MANIFEST" "$WAIVER" "$named" "$anonymous") || tenant_fail 'Purge verification failed; nothing removed'
if [[ $APPLY == 1 ]]; then
    # backup-tenants.sh serializes its run manifests and local dump tree with
    # this same non-blocking flock. Dry runs deliberately take neither lock.
    command -v flock >/dev/null 2>&1 || tenant_fail 'flock is required for purge apply; no cleanup performed'
    mkdir -p -- "$BACKUP_ROOT" || tenant_fail 'Cannot create backup root for run lock'
    [[ ! -L $BACKUP_ROOT/.backup-tenants.lock ]] || tenant_fail 'Backup run lock must not be a symlink'
    exec 8>> "$BACKUP_ROOT/.backup-tenants.lock" || tenant_fail 'Cannot open backup run lock'
    flock -n 8 || tenant_fail 'A tenant backup run is active; retry purge after it finishes'
    # The initial read-only validation can race a backup; rebuild the local
    # inventory after acquiring its lock and hold descriptor 8 until exit.
    PLAN=$(python3 "$HERE/purge-state.py" plan "$TENANT_ID" "$STATE_DIR" "$BACKUP_ROOT" "$WATCH_DIR" "$MANIFEST" "$WAIVER" "$named" "$anonymous") || tenant_fail 'Purge verification failed; nothing removed'
fi
if [[ $APPLY == 1 ]]; then
    tenant_assert_locked
    # Persist the verified plan before irreversible volume removals. On failure
    # the incomplete record and retired state permit inspection and retry.
    printf '%s\n' "$PLAN" | python3 "$HERE/purge-state.py" record || tenant_fail 'Cannot persist purge intent'
    record_volume() {
        PLAN=$(printf '%s\n' "$PLAN" | python3 "$HERE/purge-state.py" volume "$1" "$2" "$3") || tenant_fail 'Cannot persist volume cleanup result; purge incomplete'
    }
    for volume in "${NAMED[@]}"; do
        tenant_assert_locked
        owner=$(docker volume inspect --format '{{index .Labels "com.docker.compose.project"}}' "$volume") || tenant_fail 'Cannot recheck named volume ownership'
        [[ $owner == "$PROJECT" ]] || tenant_fail 'Named volume ownership changed'
        docker volume rm -- "$volume" >&2 || tenant_fail 'Cannot remove named volume; purge incomplete'
        record_volume named_volumes "$volume" removed
    done
    # Record the inspect result for every anonymous entry, including volumes
    # deprovision already removed, before the shared remover clears the ledger.
    while IFS= read -r volume; do
        [[ -n $volume ]] || continue
        tenant_assert_locked
        if ! owner=$(LC_ALL=C tenant_anon_volume_label "$volume" 2>&1); then
            [[ $owner == *'No such volume:'* || $owner == *'no such volume:'* || $owner == *': no such volume' ]] || tenant_fail 'Cannot recheck anonymous volume ownership'
            record_volume anonymous_volumes "$volume" absent
        else
            [[ $owner == 'anonymous|' ]] || tenant_fail 'Anonymous volume ownership changed'
            docker volume rm -- "$volume" >&2 || tenant_fail 'Cannot remove anonymous volume; purge incomplete'
            record_volume anonymous_volumes "$volume" removed
        fi
    done <<< "$anonymous"
    tenant_anon_volumes_remove "$TENANT_ID" >&2 || tenant_fail 'Cannot remove anonymous volumes; purge incomplete'
    remaining=$(tenant_anon_volumes_list "$TENANT_ID") || tenant_fail 'Cannot verify anonymous cleanup'
    [[ -z $remaining ]] || tenant_fail 'Anonymous volumes remain; purge incomplete'
    tenant_assert_locked
    PLAN=$(printf '%s\n' "$PLAN" | python3 "$HERE/purge-state.py" complete) || tenant_fail 'Local cleanup failed; purge incomplete'
fi
if [[ $JSON == 1 ]]; then printf '%s\n' "$PLAN"
else
    printf '%s\n' "$PLAN" | python3 "$HERE/purge-state.py" describe
fi
