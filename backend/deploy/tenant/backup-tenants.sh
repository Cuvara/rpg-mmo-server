#!/usr/bin/env bash
# Back up registered tenants. Read-only registry snapshot; no tenant state lock:
# concurrent lifecycle changes fail the affected backup and page its owner.
# Default: plan only. --apply writes dumps, encrypted offsite sets and a run TSV.
set -euo pipefail
set +x
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/.." && pwd)
DEPLOY_DIR=$DEPLOY
source "$HERE/lib.sh"
STATE_DIR=${TENANT_STATE_DIR:-$HERE/state}
ROOT=${TENANT_BACKUP_ROOT:-/var/backups/rpg-mmo-tenants}
BASE=${TENANT_OFFSITE_S3_BASE:-}
APPLY=0
FILTER=()
usage() { echo 'Usage: backup-tenants.sh [--apply] [--tenant <id>]...'; }
valid_id() { [[ $1 =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ && $1 != *--* ]]; }
while (($#)); do
    case $1 in
        --apply) APPLY=1; shift ;;
        --tenant) [[ $# -ge 2 ]] && valid_id "$2" || { usage >&2; exit 2; }; FILTER+=("$2"); shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
done
[[ $ROOT != *$'\t'* && $ROOT != *$'\n'* ]] || exit 2
selected() {
    local wanted
    ((${#FILTER[@]})) || return 0
    for wanted in "${FILTER[@]}"; do [[ $wanted != "$1" ]] || return 0; done
    return 1
}

# The unchanged Redis helper calls docker with `redis-cli -a PASSWORD`.
# Intercept that call as an inherited Bash function, before exec creates a
# process, and forward REDISCLI_AUTH by name only. PostgreSQL connection names
# are likewise passed through PGUSER/PGDATABASE rather than process arguments.
# No shim files contain credentials; all values exist only in child environments.
docker() {
    local container interactive='' auth=0 pg=0
    local -a args=() envs=()
    if [[ ${1:-} != exec ]]; then "$TENANT_BACKUP_DOCKER" "$@"; return; fi
    shift
    if [[ ${1:-} == -i ]]; then interactive=-i; shift; fi
    container=$1; shift
    if [[ ${1:-} == redis-cli ]]; then
        args+=(redis-cli); shift
        if [[ ${1:-} == -a ]]; then
            export REDISCLI_AUTH=$2
            auth=1; shift 2
        fi
    elif [[ ${1:-} == pg_dump ]]; then
        args+=(pg_dump); shift; pg=1
    fi
    while (($#)); do
        if [[ $pg == 1 && $1 == -U ]]; then export PGUSER=$2; shift 2
        elif [[ $pg == 1 && $1 == -d ]]; then export PGDATABASE=$2; shift 2
        else args+=("$1"); shift; fi
    done
    [[ $auth == 0 ]] || envs+=(-e REDISCLI_AUTH)
    [[ $pg == 0 ]] || envs+=(-e PGUSER -e PGDATABASE)
    local -a call=(exec)
    [[ -z $interactive ]] || call+=("$interactive")
    "$TENANT_BACKUP_DOCKER" "${call[@]}" "${envs[@]}" "$container" "${args[@]}"
}
docker.exe() { docker "$@"; }

notify_backup() {
    local id=$1 step=$2 result=$3
    local -a cmd lifetime=(--minutes 1500)
    [[ $result != success ]] || lifetime=(--resolve)
    read -r -a cmd <<< "${TENANT_BACKUP_NOTIFY_CMD:-bash $DEPLOY/monitoring/notify.sh}"
    if ! "${cmd[@]}" --alertname TenantBackupFailed --severity critical --source backup \
        --tenant "$id" --summary "$step $result for tenant $id" "${lifetime[@]}" >/dev/null 2>&1; then
        printf '[tenant-backup] notification failed for tenant %s\n' "$id" >&2
    fi
}

# Database and user names identify connections and are not authentication secrets;
# preserve them for diagnostics. Mask passwords and AWS credentials only.
redact_log() {
    local file=$1 key value line
    local -a secrets=()
    if [[ ${TENANT_SECRETS_LOADED:-0} == 1 ]]; then
        for key in "${!TENANT_SECRETS[@]}"; do
            value=${TENANT_SECRETS[$key]}
            [[ -z $value ]] || secrets+=("$value")
        done
    fi
    if [[ -r $file ]]; then
        local -a password_keys=(REDIS_PASSWORD)
        while IFS= read -r line || [[ -n $line ]]; do
            if [[ $line =~ ^[[:space:]]*(POSTGRES_[A-Z0-9_]*PASSWORD)= ]]; then
                password_keys+=("${BASH_REMATCH[1]}")
            fi
        done < "$file"
        for key in "${password_keys[@]}"; do
            value=$(tenant_env_get "$file" "$key") || true
            [[ -z $value ]] || secrets+=("$value")
        done
    fi
    for key in AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN; do
        value=${!key:-}
        [[ -z $value ]] || secrets+=("$value")
    done
    while IFS= read -r line || [[ -n $line ]]; do
        for value in "${secrets[@]}"; do line=${line//"$value"/[REDACTED]}; done
        printf '%s\n' "$line" || return 1
    done
}

prune_logs() {
    local dir=$1 name index=0
    local -a names=()
    mapfile -t names < <(find "$dir" -maxdepth 1 -type f -name '*.log' -printf '%f\n' | sort -r)
    for name in "${names[@]}"; do
        [[ $name =~ ^[0-9]{8}T[0-9]{6}([0-9]{9})?Z(-[a-zA-Z0-9]{6})?\.log$ ]] || continue
        index=$((index+1))
        if ((index > 14)); then rm -f -- "$dir/$name"; fi
    done
}

# Extract only the public set id before redaction: a short credential could
# otherwise match text in the helper's final status message.
record_offsite_set() {
    local line
    while IFS= read -r line || [[ -n $line ]]; do
        if [[ $line =~ ^\[offsite-backup\]\ done:\ set\ ([0-9]{8}T[0-9]{6}Z)$ ]]; then
            printf '%s\n' "${BASH_REMATCH[1]}" > "$WORK/set-id" || return 1
        fi
        printf '%s\n' "$line" || return 1
    done
}

# Capture the registry once; provisioning publishes it atomically. Never source
# tenant env files: only the explicit connection keys are read with lib.sh.
ROWS=()
if [[ -e $STATE_DIR/tenants.tsv ]]; then
    [[ -r $STATE_DIR/tenants.tsv ]] || { echo 'Cannot read tenant registry' >&2; exit 1; }
    mapfile -t ROWS < "$STATE_DIR/tenants.tsv"
fi
IDS=() PREFIXES=()
declare -A SEEN=()
for row in "${ROWS[@]}"; do
    IFS=$'\t' read -r environment directory project prefix ports <<< "$row"
    [[ $environment == tenant-* ]] || continue
    id=${environment#tenant-}
    valid_id "$id" && [[ $prefix =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || { echo 'Malformed tenant registry identity' >&2; exit 1; }
    [[ -z ${SEEN[$id]+x} ]] || { echo 'Duplicate tenant registry identity' >&2; exit 1; }
    SEEN[$id]=1
    selected "$id" || continue
    IDS+=("$id"); PREFIXES+=("$prefix")
done
for id in "${FILTER[@]}"; do
    [[ -n ${SEEN[$id]+x} ]] || { printf 'Tenant %s is not registered\n' "$id" >&2; exit 1; }
done
if ((${#IDS[@]} == 0)); then echo '[tenant-backup] no tenants selected (no tenants in registry)'; exit 0; fi
if [[ $APPLY == 0 ]]; then
    for i in "${!IDS[@]}"; do
        printf '[tenant-backup] DRY RUN: tenant %s containers %s-{postgres,postgres-game,redis}; dumps %s/%s; offsite %s/%s\n' \
            "${IDS[i]}" "${PREFIXES[i]}" "$ROOT" "${IDS[i]}" "$BASE" "${IDS[i]}"
    done
    exit 0
fi
umask 077
# Serialize applies sharing this backup root, before any manifest or dump writes.
# Contention is an operator/run error, not a tenant failure: exit without paging.
mkdir -p -- "$ROOT"
exec 9> "$ROOT/.backup-tenants.lock"
flock -n 9 || { echo '[tenant-backup] another backup run holds the run lock' >&2; exit 1; }
mkdir -p -- "$ROOT/runs"
MANIFEST=$(mktemp "$ROOT/runs/$(date -u +%Y%m%dT%H%M%SZ)-XXXXXX.tsv")
printf 'tenant\tstep\tresult\toffsite_set_id\tlocal_dumps\tlog_file\n' > "$MANIFEST"
WORK=$(mktemp -d)
trap 'rm -rf -- "$WORK"; tenant_secrets_cleanup' EXIT
TENANT_BACKUP_DOCKER=$(type -P docker || type -P docker.exe || true)
export TENANT_BACKUP_DOCKER
export -f docker docker.exe
failed=0
for i in "${!IDS[@]}"; do
    id=${IDS[i]} prefix=${PREFIXES[i]}
    step=env result=failed set_id='' dumps=''
    log_dir=$ROOT/$id/logs
    mkdir -p -- "$log_dir"
    # Reserve a private file before pipeline subprocesses open it. mktemp
    # creates mode 0600 and prevents timestamp collisions from truncating
    # a previous run's diagnostics, even on clocks with coarse resolution.
    log_file=$(mktemp "$log_dir/$(date -u +%Y%m%dT%H%M%S%NZ)-XXXXXX.log")
    log_name=${log_file##*/}
    # Persist progress outside the subshell without exposing credentials to the
    # parent. Redact secrets before persisting the helper diagnostics.
    printf 'env\n' > "$WORK/step"
    : > "$WORK/set-id"
    if (
        set -e
        # Isolate each load failure so other tenants still back up. Both sides
        # of the inner pipeline inherit the same in-memory redaction values.
        trap tenant_secrets_cleanup EXIT
        export TENANT_ID=$id TENANT_SECRETS_LOADED=0
        TENANT_SECRETS=()
        [[ -r $STATE_DIR/env/$id.env ]] || exit 1
        if [[ -n $(tenant_env_plain_secrets "$STATE_DIR/env/$id.env") || -f $STATE_DIR/tls/$id/tls.key ]]; then
            tenant_fail "plaintext secrets in $STATE_DIR/env/$id.env; run: tenant.sh secrets-migrate $id --apply"
        fi
        tenant_secrets_load "$(tenant_secrets_path "$id")"
        (
        env_file=$STATE_DIR/env/$id.env
        [[ -r $env_file ]] || exit 1
        for key in POSTGRES_USER POSTGRES_DB POSTGRES_GAME_USER POSTGRES_GAME_DB; do
            value=$(tenant_env_get "$env_file" "$key") || exit 1
            [[ -n $value ]] || exit 1
            export "$key=$value"
        done
        REDIS_PASSWORD=$(tenant_secret_get REDIS_PASSWORD) || exit 1
        [[ -n $REDIS_PASSWORD ]] || exit 1
        export REDIS_PASSWORD
        export META_CONTAINER=$prefix-postgres GAME_CONTAINER=$prefix-postgres-game REDIS_CONTAINER=$prefix-redis
        # Force compose transport and all three data stores, regardless of the
        # operator's ambient single-stack backup configuration.
        unset BACKUP_KUBE_CONTEXT DB_CONNECTION_MODE REDIS_CONNECTION_MODE
        export BACKUP_DIR=$ROOT/$id REDIS_BACKUP_DIR=$ROOT/$id/redis OFFSITE_INCLUDE_REDIS=1
        # Optional retention controls are inherited when set by the backup job.
        [[ -v OFFSITE_PRUNE_MODE ]] && export OFFSITE_PRUNE_MODE
        [[ -v OFFSITE_KEEP_MIN ]] && export OFFSITE_KEEP_MIN
        printf 'config\n' > "$WORK/step"
        [[ $BASE =~ ^s3://[^/[:space:]]+(/[^[:space:]]*)?$ ]] || exit 1
        export OFFSITE_S3_URI=${BASE%/}/$id
        [[ -n $TENANT_BACKUP_DOCKER ]] || exit 1
        printf 'postgres\n' > "$WORK/step"
        bash "$DEPLOY/db/backup.sh" --dir "$ROOT/$id" || exit 1
        printf 'redis\n' > "$WORK/step"
        bash "$DEPLOY/db/redis-backup.sh" --dir "$ROOT/$id/redis" || exit 1
        printf 'offsite\n' > "$WORK/step"
        bash "$DEPLOY/db/offsite-backup.sh" --apply --dir "$ROOT/$id" | record_offsite_set || exit 1
        printf 'secrets\n' > "$WORK/step"
        set_id=$(cat "$WORK/set-id")
        [[ $set_id =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || exit 1
        mkdir -p -- "$ROOT/$id/secrets" || exit 1
        # Replace only ciphertext; never persist the decrypted environment.
        cp -- "$(tenant_secrets_path "$id")" "$ROOT/$id/secrets/$id.env.age" || exit 1
        rm -f -- "$ROOT/$id/secrets/tls.key.age"
        if [[ -f $STATE_DIR/tls/$id/tls.key.age ]]; then
            cp -- "$STATE_DIR/tls/$id/tls.key.age" "$ROOT/$id/secrets/tls.key.age" || exit 1
        fi
        read -r -a aws_cmd <<< "${OFFSITE_AWS_CMD:-aws}"
        endpoint=()
        [[ -z ${OFFSITE_S3_ENDPOINT:-} ]] || endpoint=(--endpoint-url "$OFFSITE_S3_ENDPOINT")
        for ciphertext in "$ROOT/$id/secrets/"*.age; do
            IFS= read -r header < "$ciphertext" || exit 1
            [[ $header == age-encryption.org/v1 ]] || exit 1
            chmod 600 -- "$ciphertext" || exit 1
            "${aws_cmd[@]}" s3 cp --only-show-errors "$ciphertext" \
                "$OFFSITE_S3_URI/$set_id/secrets/${ciphertext##*/}" "${endpoint[@]}" || exit 1
        done
        printf 'offsite\n' > "$WORK/step"
        ) 2>&1 | redact_log "$STATE_DIR/env/$id.env"
    ) > "$log_file" 2>&1; then
        # A successful offsite exit includes its committed remote set id.
        set_id=$(cat "$WORK/set-id")
        if [[ $set_id =~ ^[0-9]{8}T[0-9]{6}Z$ ]]; then result=success; fi
    fi
    step=$(cat "$WORK/step")
    # Only timestamped canonical names enter the manifest, never arbitrary paths.
    for kind in meta gamestate redis; do
        extension=dump; [[ $kind != redis ]] || extension=rdb
        latest=$(find "$ROOT/$id/$kind" -maxdepth 1 -type f -name "$kind-*.$extension" -printf '%f\n' 2>/dev/null | sort -r | head -n 1) || true
        if [[ $latest =~ ^(meta|gamestate|redis)-[0-9]{8}T[0-9]{6}Z\.(dump|rdb)$ ]]; then dumps+=${dumps:+,}$kind/$latest; fi
    done
    prune_logs "$log_dir"
    printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$id" "$step" "$result" "$set_id" "$dumps" "$id/logs/$log_name" >> "$MANIFEST"
    printf '[tenant-backup] tenant %s: %s (%s); log: %s\n' "$id" "$result" "$step" "$log_file"
    if [[ $result != success ]]; then failed=1; fi
    notify_backup "$id" "$step" "$result"
done
printf '[tenant-backup] run manifest: %s\n' "$MANIFEST"
exit "$failed"
