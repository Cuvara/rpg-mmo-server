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

# Root-only backup configuration (offsite base, recipients, region, retention).
# Loaded when TENANT_BACKUP_ENV_FILE names it, or from the default path when
# running as root (the root timer and the sudo wrapper). The file is parsed,
# never sourced: KEY=value, KEY="value" (escapes \\ \" \$ \` as the host
# bootstrap writes them) and KEY='value'; blank and # lines are skipped. Any
# other line, a key outside the allowlist or a duplicate key refuses the whole
# file before any backup work. A variable already set in the environment wins:
# the wrapper and the systemd unit pin what they set, and sudo plus env -i give
# the caller no way to inject one. Messages name a key or a line number only,
# never a value. The owner must be the running uid (EUID, which the caller
# cannot set), so as root the file must be root-owned 0600 or 0400.
BACKUP_ENV_DEFAULT=/etc/rpg-mmo/tenant-backup.env
BACKUP_ENV_KEYS=(TENANT_OFFSITE_S3_BASE OFFSITE_AGE_RECIPIENTS OFFSITE_AGE_RECIPIENTS_FILE
    TENANT_SECRETS_RECIPIENTS_FILE TENANT_STATE_DIR TENANT_BACKUP_ROOT TENANT_SECRETS_IDENTITY
    TENANT_PLATFORM_DIR TENANT_PLATFORM_SECRETS_IDENTITY OFFSITE_S3_ENDPOINT OFFSITE_RETENTION_DAYS OFFSITE_PRUNE_MODE OFFSITE_KEEP_MIN
    OFFSITE_MAX_AGE_HOURS BACKUP_KEEP AWS_PROFILE AWS_DEFAULT_REGION AWS_REGION
    AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN ALERTMANAGER_URL)
backup_env_refuse() {
    printf 'tenant-backup: refusing env file %s: %s\n' "$1" "$2" >&2
    exit 1
}
# Unquote one raw value into BACKUP_ENV_VALUE. Returns 1 for an ambiguous value.
# '\' below is a literal backslash, not an attempt to escape a quote.
# shellcheck disable=SC1003
backup_env_unquote() {
    local raw=$1 inner c n out='' i=0
    BACKUP_ENV_VALUE=''
    if [[ $raw == \"* ]]; then
        ((${#raw} >= 2)) && [[ $raw == *\" ]] || return 1
        inner=${raw:1:${#raw}-2}
        while ((i < ${#inner})); do
            c=${inner:i:1}
            if [[ $c == '\' ]]; then
                n=${inner:i+1:1}
                case $n in
                    '\'|'"'|'$'|'`') out+=$n; i=$((i+2)) ;;
                    *) return 1 ;;
                esac
            elif [[ $c == '"' || $c == '$' || $c == '`' ]]; then
                return 1
            else
                out+=$c; i=$((i+1))
            fi
        done
    elif [[ $raw == \'* ]]; then
        ((${#raw} >= 2)) && [[ $raw == *\' ]] || return 1
        out=${raw:1:${#raw}-2}
        [[ $out != *"'"* ]] || return 1
    else
        [[ $raw != *[[:space:]]* && $raw != *'"'* && $raw != *"'"* && $raw != *'\'* &&
            $raw != *'$'* && $raw != *'`'* ]] || return 1
        out=$raw
    fi
    BACKUP_ENV_VALUE=$out
}
# The path is only passed to messages on stderr; nothing writes the file.
# shellcheck disable=SC2094
backup_env_load() {
    local path=${TENANT_BACKUP_ENV_FILE:-}
    if [[ -z $path ]]; then
        ((EUID == 0)) || return 0
        path=$BACKUP_ENV_DEFAULT
    fi
    [[ ! -L $path ]] || backup_env_refuse "$path" 'is a symlink'
    [[ -e $path ]] || backup_env_refuse "$path" 'does not exist'
    [[ -f $path ]] || backup_env_refuse "$path" 'is not a regular file'
    local named opened owner mode
    named=$(stat -c '%d:%i:%u:%a' -- "$path" 2>/dev/null) || backup_env_refuse "$path" 'cannot be inspected'
    owner=${named#*:*:}; owner=${owner%%:*}
    mode=${named##*:}
    [[ $owner == "$EUID" ]] || backup_env_refuse "$path" "owner uid $owner is not the running uid $EUID"
    [[ $mode == 600 || $mode == 400 ]] || backup_env_refuse "$path" "mode $mode, expected 0600 or 0400"
    local line key raw number=0 allowed i
    local -a keys=() values=()
    local -A seen=()
    local -A allow=()
    for key in "${BACKUP_ENV_KEYS[@]}"; do allow[$key]=1; done
    {
        # The descriptor read below must be the inode that passed the checks.
        opened=$(stat -L -c '%d:%i:%u:%a' /dev/stdin 2>/dev/null) || opened=''
        [[ $opened == "$named" ]] || backup_env_refuse "$path" 'changed while it was opened'
        while IFS= read -r line || [[ -n $line ]]; do
            number=$((number+1))
            line=${line%$'\r'}
            [[ $line =~ ^[[:space:]]*(#.*)?$ ]] && continue
            [[ $line =~ ^[[:space:]]*([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]] ||
                backup_env_refuse "$path" "line $number is malformed"
            key=${BASH_REMATCH[1]} raw=${BASH_REMATCH[2]}
            allowed=${allow[$key]:-0}
            [[ $allowed == 1 ]] || backup_env_refuse "$path" "key $key is not allowed"
            [[ -z ${seen[$key]+x} ]] || backup_env_refuse "$path" "key $key appears more than once"
            seen[$key]=1
            backup_env_unquote "$raw" || backup_env_refuse "$path" "line $number ($key) has a malformed value"
            keys+=("$key"); values+=("$BACKUP_ENV_VALUE")
        done
        true
    } < "$path" || backup_env_refuse "$path" 'cannot be read'
    BACKUP_ENV_VALUE=''
    for i in "${!keys[@]}"; do
        [[ -v ${keys[i]} ]] || export "${keys[i]}=${values[i]}"
    done
    printf 'tenant-backup: loaded env file %s (%d keys)\n' "$path" "${#keys[@]}" >&2
}
backup_env_load
STATE_DIR=${TENANT_STATE_DIR:-$HERE/state}
ROOT=${TENANT_BACKUP_ROOT:-/var/backups/rpg-mmo-tenants}
BASE=${TENANT_OFFSITE_S3_BASE:-}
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

# Under the sudo wrapper root reads the encrypted store and the TLS key
# ciphertext from the deploy account's state directory. A symlink or any other
# non-regular file there could point root at a file the deploy account cannot
# read, so such a source fails the tenant and nothing is copied from it.
backup_source_unsafe() { [[ -L $1 || ( -e $1 && ! -f $1 ) ]]; }

# Copy one ciphertext without following a symlink: the source is checked, cp
# -P copies a symlink swapped in after the check as a link, never its target,
# and the copy is then refused and removed.
backup_copy_regular() {
    local source=$1 target=$2
    ! backup_source_unsafe "$source" && [[ -f $source ]] || {
        printf '[tenant-backup] refusing %s: not a regular file\n' "${source##*/}" >&2
        return 1
    }
    rm -f -- "$target" || return 1
    cp -P -- "$source" "$target" || return 1
    if [[ -L $target || ! -f $target ]]; then
        rm -f -- "$target"
        printf '[tenant-backup] refusing %s: changed to a non-regular file while copied\n' "${source##*/}" >&2
        return 1
    fi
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

# Two registry trees. The primary tree is STATE_DIR (the checkout this script
# runs from, or TENANT_STATE_DIR). TENANT_PLATFORM_DIR optionally names the
# backend/deploy directory of the hosting-platform runner tree, whose tenants
# the control plane provisions and whose secret stores are encrypted to that
# tree owner's age identity. Its state dir is $TENANT_PLATFORM_DIR/tenant/state;
# its identity is TENANT_PLATFORM_SECRETS_IDENTITY, or by default the identity
# under the home directory of the uid that owns that state dir (the pair the
# sudo wrapper pins). Each tenant runs with its own tree's state dir and
# identity; the backup root, run lock, manifest and notifications are shared.
# A platform state dir that resolves to STATE_DIR is read once, as primary.
PLATFORM_DIR=${TENANT_PLATFORM_DIR:-}
PLATFORM_STATE_DIR=''
PLATFORM_IDENTITY=''
if [[ -n $PLATFORM_DIR ]]; then
    [[ $PLATFORM_DIR == /* && $PLATFORM_DIR != *$'\t'* && $PLATFORM_DIR != *$'\n'* ]] ||
        { echo 'TENANT_PLATFORM_DIR must be an absolute path' >&2; exit 1; }
    PLATFORM_STATE_DIR=$PLATFORM_DIR/tenant/state
    if [[ $(realpath -m -- "$PLATFORM_STATE_DIR") == "$(realpath -m -- "$STATE_DIR")" ]]; then
        echo '[tenant-backup] platform state dir is the primary state dir; its registry is read once' >&2
        PLATFORM_STATE_DIR=''
    fi
fi
# The platform identity default: <home of the state dir owner>/.config/... .
# Returns 1 when the owner or its home cannot be resolved.
platform_identity_resolve() {
    local uid home
    if [[ -n ${TENANT_PLATFORM_SECRETS_IDENTITY:-} ]]; then
        PLATFORM_IDENTITY=$TENANT_PLATFORM_SECRETS_IDENTITY
        return 0
    fi
    uid=$(stat -c %u -- "$PLATFORM_STATE_DIR" 2>/dev/null) || return 1
    [[ $uid =~ ^[0-9]+$ ]] || return 1
    home=$(getent passwd "$uid" 2>/dev/null | head -n 1 | cut -d: -f6) || return 1
    [[ $home == /* ]] || return 1
    PLATFORM_IDENTITY=$home/.config/rpg-mmo/tenant-secrets/identity
}

# Capture each registry once; provisioning publishes it atomically. Never source
# tenant env files: only the explicit connection keys are read with lib.sh.
# A duplicate id inside one registry fails the run. An id present in both
# registries is refused for that id only: it is never backed up under the
# other tree's identity, and the other tenants still run.
IDS=() PREFIXES=() TREES=()
declare -A TREE_OF=()
registry_read() {
    local file=$1 tree=$2 row environment directory project prefix ports id
    local -a rows=()
    local -A here=()
    if [[ ! -e $file ]]; then
        [[ $tree == primary ]] ||
            printf '[tenant-backup] platform tenant registry %s does not exist; 0 platform tenants\n' "$file" >&2
        return 0
    fi
    if [[ ! -r $file ]]; then
        if [[ $tree == primary ]]; then echo 'Cannot read tenant registry' >&2
        else echo 'Cannot read platform tenant registry' >&2; fi
        exit 1
    fi
    mapfile -t rows < "$file"
    for row in "${rows[@]}"; do
        IFS=$'\t' read -r environment directory project prefix ports <<< "$row"
        [[ $environment == tenant-* ]] || continue
        id=${environment#tenant-}
        valid_id "$id" && [[ $prefix =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || { echo 'Malformed tenant registry identity' >&2; exit 1; }
        [[ -z ${here[$id]+x} ]] || { echo 'Duplicate tenant registry identity' >&2; exit 1; }
        here[$id]=1
        if [[ -n ${TREE_OF[$id]+x} ]]; then TREE_OF[$id]=both; continue; fi
        TREE_OF[$id]=$tree
        selected "$id" || continue
        IDS+=("$id"); PREFIXES+=("$prefix"); TREES+=("$tree")
    done
}
registry_read "$STATE_DIR/tenants.tsv" primary
[[ -z $PLATFORM_STATE_DIR ]] || registry_read "$PLATFORM_STATE_DIR/tenants.tsv" platform
for i in "${!IDS[@]}"; do
    [[ ${TREE_OF[${IDS[i]}]} != both ]] || TREES[i]=duplicate
done
for id in "${FILTER[@]}"; do
    [[ -n ${TREE_OF[$id]+x} ]] || { printf 'Tenant %s is not registered\n' "$id" >&2; exit 1; }
done
if ((${#IDS[@]} == 0)); then echo '[tenant-backup] no tenants selected (no tenants in registry)'; exit 0; fi
DUPLICATE_REASON='registered in both the primary and the platform tenant registry'
if [[ $APPLY == 0 ]]; then
    for i in "${!IDS[@]}"; do
        if [[ ${TREES[i]} == duplicate ]]; then
            printf '[tenant-backup] DRY RUN: tenant %s refused: %s\n' "${IDS[i]}" "$DUPLICATE_REASON"
            continue
        fi
        tree_note=''
        [[ -z $PLATFORM_DIR ]] || tree_note="; tree ${TREES[i]}"
        printf '[tenant-backup] DRY RUN: tenant %s containers %s-{postgres,postgres-game,redis}; dumps %s/%s; offsite %s/%s%s\n' \
            "${IDS[i]}" "${PREFIXES[i]}" "$ROOT" "${IDS[i]}" "$BASE" "${IDS[i]}" "$tree_note"
    done
    exit 0
fi
for tree in "${TREES[@]}"; do
    [[ $tree == platform ]] || continue
    platform_identity_resolve ||
        printf '[tenant-backup] cannot resolve the platform secrets identity; platform tenants fail\n' >&2
    break
done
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
    id=${IDS[i]} prefix=${PREFIXES[i]} tree=${TREES[i]}
    step=env result=failed set_id='' dumps=''
    log_dir=$ROOT/$id/logs
    mkdir -p -- "$log_dir"
    # Reserve a private file before pipeline subprocesses open it. mktemp
    # creates mode 0600 and prevents timestamp collisions from truncating
    # a previous run's diagnostics, even on clocks with coarse resolution.
    log_file=$(mktemp "$log_dir/$(date -u +%Y%m%dT%H%M%S%NZ)-XXXXXX.log")
    log_name=${log_file##*/}
    if [[ $tree == duplicate ]]; then
        # Refused before any secret is read: no dump, copy, upload or decrypt.
        step=registry
        printf '[tenant-backup] refusing tenant %s: %s\n' "$id" "$DUPLICATE_REASON" > "$log_file"
        prune_logs "$log_dir"
        printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$id" "$step" "$result" '' '' "$id/logs/$log_name" >> "$MANIFEST"
        printf '[tenant-backup] tenant %s: %s (%s: %s); log: %s\n' "$id" "$result" "$step" "$DUPLICATE_REASON" "$log_file"
        failed=1
        notify_backup "$id" "$step" "$result"
        continue
    fi
    # Each tenant reads its own tree's state dir and secrets identity.
    tenant_state=$STATE_DIR
    [[ $tree != platform ]] || tenant_state=$PLATFORM_STATE_DIR
    # Persist progress outside the subshell without exposing credentials to the
    # parent. Redact secrets before persisting the helper diagnostics.
    printf 'env\n' > "$WORK/step"
    : > "$WORK/set-id"
    if (
        set -e
        # Isolate each load failure so other tenants still back up. Both sides
        # of the inner pipeline inherit the same in-memory redaction values.
        trap tenant_secrets_cleanup EXIT
        STATE_DIR=$tenant_state
        if [[ $tree == platform ]]; then
            [[ -n $PLATFORM_IDENTITY ]] || tenant_fail 'platform secrets identity cannot be resolved'
            export TENANT_SECRETS_IDENTITY=$PLATFORM_IDENTITY
        fi
        # Configure age for this tenant's identity, never one a caller cached.
        TENANT_SECRETS_CONFIGURED=0
        export TENANT_ID=$id TENANT_SECRETS_LOADED=0
        TENANT_SECRETS=()
        [[ -r $STATE_DIR/env/$id.env ]] || exit 1
        if [[ -n $(tenant_env_plain_secrets "$STATE_DIR/env/$id.env") || -f $STATE_DIR/tls/$id/tls.key ]]; then
            tenant_fail "plaintext secrets in $STATE_DIR/env/$id.env; run: tenant.sh secrets-migrate $id --apply"
        fi
        if backup_source_unsafe "$(tenant_secrets_path "$id")"; then
            tenant_fail "encrypted tenant secrets for $id are not a regular file"
        fi
        if backup_source_unsafe "$STATE_DIR/tls/$id/tls.key.age"; then
            tenant_fail "TLS key ciphertext for $id is not a regular file"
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
        backup_copy_regular "$(tenant_secrets_path "$id")" "$ROOT/$id/secrets/$id.env.age" || exit 1
        rm -f -- "$ROOT/$id/secrets/tls.key.age"
        if [[ -e $STATE_DIR/tls/$id/tls.key.age || -L $STATE_DIR/tls/$id/tls.key.age ]]; then
            backup_copy_regular "$STATE_DIR/tls/$id/tls.key.age" "$ROOT/$id/secrets/tls.key.age" || exit 1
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
    if [[ -n $PLATFORM_DIR ]]; then
        printf '[tenant-backup] tenant %s: %s (%s); tree %s; log: %s\n' "$id" "$result" "$step" "$tree" "$log_file"
    else
        printf '[tenant-backup] tenant %s: %s (%s); log: %s\n' "$id" "$result" "$step" "$log_file"
    fi
    if [[ $result != success ]]; then failed=1; fi
    notify_backup "$id" "$step" "$result"
done
printf '[tenant-backup] run manifest: %s\n' "$MANIFEST"
exit "$failed"
