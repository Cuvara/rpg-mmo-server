#!/usr/bin/env bash
# Restore one offsite tenant set through the existing database helpers.
# Default: print a plan only (no Docker, download, decrypt or filesystem writes).
# Exit codes: 0 complete/plan, 1 refused/failed, 2 usage.
set -euo pipefail
set +x
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

usage() {
    echo 'Usage: restore-tenant.sh <id> (--set <YYYYMMDDTHHMMSSZ> | --latest) --identity <age-key-file> [--dir <work-dir>] [--apply] [--force]'
}
bad_usage() { usage >&2; exit 2; }
APPLY=0 FORCE=0 TENANT_ID='' SET_ARG='' IDENTITY='' OUT_DIR=''
while (($#)); do
    case $1 in
        --set) [[ $# -ge 2 && -z $SET_ARG && $2 =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || bad_usage; SET_ARG=$2; shift 2 ;;
        --latest) [[ -z $SET_ARG ]] || bad_usage; SET_ARG=latest; shift ;;
        --identity) [[ $# -ge 2 && -n $2 && -z $IDENTITY ]] || bad_usage; IDENTITY=$2; shift 2 ;;
        --dir) [[ $# -ge 2 && -n $2 && -z $OUT_DIR ]] || bad_usage; OUT_DIR=$2; shift 2 ;;
        --apply) APPLY=1; shift ;;
        --force) FORCE=1; shift ;;
        -h|--help) usage; exit 0 ;;
        -*) bad_usage ;;
        *) [[ -z $TENANT_ID ]] || bad_usage; TENANT_ID=$1; shift ;;
    esac
done
[[ -n $TENANT_ID && -n $SET_ARG && -n $IDENTITY ]] || bad_usage
tenant_setup "$TENANT_ID"
require_row
[[ $PREFIX =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ && $PROJECT =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || tenant_fail 'Malformed tenant registry identity'
BASE=${TENANT_OFFSITE_S3_BASE:-}
[[ $BASE =~ ^s3://[^/[:space:]]+(/[^[:space:]]*)?$ ]] || tenant_fail 'TENANT_OFFSITE_S3_BASE must be s3://bucket[/prefix]'
export OFFSITE_S3_URI=${BASE%/}/$TENANT_ID
[[ -f $IDENTITY && -r $IDENTITY ]] || tenant_fail 'Age identity must be a readable regular file'
IDENTITY=$(realpath -- "$IDENTITY")
[[ -z $OUT_DIR ]] || OUT_DIR=$(realpath -m -- "$OUT_DIR")
export META_CONTAINER=$PREFIX-postgres GAME_CONTAINER=$PREFIX-postgres-game REDIS_CONTAINER=$PREFIX-redis

printf '[tenant-restore] tenant %s; containers %s, %s, %s; offsite %s; set %s\n' \
    "$TENANT_ID" "$META_CONTAINER" "$GAME_CONTAINER" "$REDIS_CONTAINER" "$OFFSITE_S3_URI" "$SET_ARG"
if [[ $APPLY == 0 ]]; then
    printf '[tenant-restore] DRY RUN: no Docker calls, downloads, decryption or writes.\n'
    printf '1. Lock tenant state; require all three data containers running and healthy.\n'
    printf '2. Count player_states, non-system Nakama users and non-bootstrap Redis keys; '
    if [[ $FORCE == 1 ]]; then printf 'overwrite permitted (--force).\n'; else printf 'refuse existing data (use --force to replace it).\n'; fi
    printf '3. Download/verify/decrypt via: bash %q --set %q --identity %q --dir %q (without --yes).\n' \
        "$DEPLOY_DIR/db/offsite-restore.sh" "$SET_ARG" "$IDENTITY" "${OUT_DIR:-<new-private-temp-dir>}"
    printf '4. Require meta, gamestate and Redis files; stop this tenant\047s nakama, gateway and %s; recheck data.\n' "${TENANT_GAMESERVER_SERVICES[*]}"
    printf '5. bash db/restore.sh --file <verified-meta-dump> --db meta --yes (META_CONTAINER=%s).\n' "$META_CONTAINER"
    printf '6. bash db/restore.sh --file <verified-gamestate-dump> --db gamestate --yes (GAME_CONTAINER=%s).\n' "$GAME_CONTAINER"
    printf '7. bash db/redis-restore.sh --file <verified-redis-rdb> --mode live --yes (REDIS_CONTAINER=%s).\n' "$REDIS_CONTAINER"
    printf '8. Print counts; reapply postgres-game-roles; restart writers; remove any wrapper-created work directory; remind the operator to check registry TTLs and run the tenant smoke test.\n'
    printf '[tenant-restore] PLAN_COMPLETE tenant=%s; pass --apply to act.\n' "$TENANT_ID"
    exit 0
fi

STARTED=$SECONDS WRITERS_STOPPED=0 RESTORE_REFUSED=0 RESTORE_TEMP_DIR=''
restore_cleanup() {
    if [[ $WRITERS_STOPPED == 1 ]]; then
        # Resume only a refusal before any restore. A failed restore may be
        # partial, so stop even writers a failed compose up already restarted.
        if [[ $RESTORE_REFUSED == 1 ]]; then
            printf '[tenant-restore] Restore refused after writer stop: tenant has data; nothing was restored.\n' >&2
            if compose_run up -d --no-deps nakama gateway "${TENANT_GAMESERVER_SERVICES[@]}"; then
                WRITERS_STOPPED=0
                TENANT_RUNTIME_KEEP=1
                printf '[tenant-restore] Tenant writers restarted after refusal.\n' >&2
            else
                printf '[tenant-restore] Writer restart failed; restart with: TENANT_STATE_DIR=%q bash %q start %q --apply\n' \
                    "$STATE_DIR" "$DEPLOY_DIR/tenant/tenant.sh" "$TENANT_ID" >&2
            fi
        elif compose_run stop gateway "${TENANT_GAMESERVER_SERVICES[@]}" nakama >/dev/null 2>&1; then
            printf '[tenant-restore] Restore incomplete: tenant writers remain stopped. Repair the failure, reapply postgres-game-roles and start the tenant before smoke testing.\n' >&2
        else
            printf '[tenant-restore] Restore incomplete and writer stop failed: inspect tenant status and stop writers before repairing the stores.\n' >&2
        fi
    fi
    if [[ -n $RESTORE_TEMP_DIR ]]; then
        rm -rf -- "$RESTORE_TEMP_DIR" || printf '[tenant-restore] Could not remove private plaintext work directory; remove it manually: %s\n' "$RESTORE_TEMP_DIR" >&2
    fi
    tenant_cleanup
}
trap restore_cleanup EXIT
tenant_lock
# Lifecycle operations publish the row under this same lock; reread it now.
require_row
[[ $PREFIX =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ && $PROJECT =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || tenant_fail 'Malformed tenant registry identity'
export META_CONTAINER=$PREFIX-postgres GAME_CONTAINER=$PREFIX-postgres-game REDIS_CONTAINER=$PREFIX-redis
TENANT_RESTORE_DOCKER=$(type -P docker || type -P docker.exe || true)
[[ -n $TENANT_RESTORE_DOCKER ]] || tenant_fail 'Docker CLI is required'
export TENANT_RESTORE_DOCKER
# Recreating only the writers must not split a tenant that still mounts the
# legacy shared runtime root (secrets.sh).
tenant_runtime_legacy_guard

# Read only explicit keys, never source an env file or put credentials in argv.
tenant_secrets_refuse_plain
tenant_secrets_load
REDIS_PASSWORD=$(tenant_secret_get REDIS_PASSWORD) || tenant_fail 'Missing tenant Redis password'
export REDIS_PASSWORD
for key in POSTGRES_USER POSTGRES_DB POSTGRES_GAME_USER POSTGRES_GAME_DB; do
    value=$(tenant_env_get "$ENV_FILE" "$key") || tenant_fail "Missing tenant connection key: $key"
    [[ -n $value ]] || tenant_fail "Empty tenant connection key: $key"
    export "$key=$value"
done
for key in POSTGRES_GAME_APP_USER; do
    if value=$(tenant_env_get "$ENV_FILE" "$key"); then export "$key=$value"; else unset "$key"; fi
done
unset value
# The registry and tenant env file decide identities and compose credentials.
export COMPOSE_NAME_PREFIX=$PREFIX COMPOSE_PROJECT_NAME=$PROJECT
unset BACKUP_KUBE_CONTEXT DB_CONNECTION_MODE REDIS_CONNECTION_MODE OFFSITE_RESTORE_CMD OFFSITE_REDIS_RESTORE_CMD GAMESERVER_IMAGE

# The helpers use -U/-d and redis-cli -a internally. Forward users and passwords
# through the environment; retain non-secret -d because pg_restore requires it.
# Authenticate EVERY exec on the live Redis container,
# including redis-restore.sh's `sh -c 'redis-cli ...'` durable-key verification.
# Its temporary seed has no password, so never forward auth to that container.
docker() {
    local container interactive='' pg=0
    local PGUSER=${PGUSER:-} PGDATABASE=${PGDATABASE:-} REDISCLI_AUTH=${REDIS_PASSWORD:-}
    local -a args=() envs=() call=(exec)
    if [[ ${1:-} != exec ]]; then "$TENANT_RESTORE_DOCKER" "$@"; return; fi
    shift
    if [[ ${1:-} == -i ]]; then interactive=-i; shift; fi
    container=$1; shift
    case ${1:-} in psql|pg_restore) pg=1 ;; esac
    while (($#)); do
        if [[ $pg == 1 && $1 == -U ]]; then PGUSER=$2; shift 2
        elif [[ $pg == 1 && $1 == -d ]]; then PGDATABASE=$2; args+=("$1" "$2"); shift 2
        elif [[ ${args[0]:-} == redis-cli && $1 == -a ]]; then shift 2
        else args+=("$1"); shift; fi
    done
    if [[ $pg == 1 ]]; then export PGUSER PGDATABASE; envs+=(-e PGUSER -e PGDATABASE); fi
    if [[ $container == "$REDIS_CONTAINER" ]]; then export REDISCLI_AUTH; envs+=(-e REDISCLI_AUTH); fi
    [[ -z $interactive ]] || call+=("$interactive")
    "$TENANT_RESTORE_DOCKER" "${call[@]}" "${envs[@]}" "$container" "${args[@]}"
}
docker.exe() { docker "$@"; }
export -f docker docker.exe

# Redact only secret values, keeping database names (game/gamestate) readable.
redact_log() {
    local key secret line
    local -a secrets=()
    for key in "${!TENANT_SECRETS[@]}"; do
        secret=${TENANT_SECRETS[$key]}
        [[ -z $secret ]] || secrets+=("$secret")
    done
    for key in AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN; do
        secret=${!key:-}; [[ -z $secret ]] || secrets+=("$secret")
    done
    while IFS= read -r line || [[ -n $line ]]; do
        for secret in "${secrets[@]}"; do line=${line//"$secret"/[REDACTED]}; done
        printf '%s\n' "$line" || return 1
    done
}
healthy_stores() {
    local container state
    for container in "$META_CONTAINER" "$GAME_CONTAINER" "$REDIS_CONTAINER"; do
        state=$("$TENANT_RESTORE_DOCKER" inspect -f '{{.State.Running}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$container" 2>/dev/null) || tenant_fail "Cannot inspect $container"
        [[ ${state%$'\r'} == 'true healthy' ]] || tenant_fail "Data container must be running and healthy: $container"
    done
}
pg_count() {
    local container=$1
    export PGUSER=$2 PGDATABASE=$3
    "$TENANT_RESTORE_DOCKER" exec -e PGUSER -e PGDATABASE "$container" psql -X -v ON_ERROR_STOP=1 -tA -c "$4" 2>/dev/null
}
redis_read() {
    export REDISCLI_AUTH=$REDIS_PASSWORD
    "$TENANT_RESTORE_DOCKER" exec -e REDISCLI_AUTH "$REDIS_CONTAINER" redis-cli --raw --no-auth-warning "$@" 2>/dev/null
}
# Fresh running stacks have registry hashes (+ TTL), map-index sets, and virgin
# event streams created with XGROUP CREATE MKSTREAM. Count everything else as
# data. Empty streams with any prior entry remain protected (last id != 0-0).
# Sources: RedisServerRegistry.cs, redisstore/stream.go, Nakama v3.40.0's
# migrate/sql/20180103142001_initial_schema.sql (the all-zero system user).
REDIS_DATA_CHECK="local cursor = '0'; local count = 0
repeat
    local page = redis.call('SCAN', cursor, 'COUNT', 1000); cursor = page[1]
    for _, key in ipairs(page[2]) do
        local kind = redis.call('TYPE', key).ok
        local bootstrap = kind == 'none'
            or (string.match(key, '^servers:id:') and kind == 'hash' and redis.call('TTL', key) > 0)
            or (string.match(key, '^servers:map:') and kind == 'set')
        if string.match(key, '^events:') and kind == 'stream' and redis.call('XLEN', key) == 0 then
            local info = redis.call('XINFO', 'STREAM', key)
            for i = 1, #info, 2 do
                if info[i] == 'last-generated-id' and info[i + 1] == '0-0' then bootstrap = true end
            end
        end
        if not bootstrap then count = count + 1 end
    end
until cursor == '0'
return count"
read_counts() {
    PLAYER_ROWS=$(pg_count "$GAME_CONTAINER" "$POSTGRES_GAME_USER" "$POSTGRES_GAME_DB" 'SELECT count(*) FROM public.player_states;') || tenant_fail 'Cannot count game-state player rows'
    META_USERS=$(pg_count "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB" "SELECT count(*) FROM public.users WHERE id <> '00000000-0000-0000-0000-000000000000'::uuid;") || tenant_fail 'Cannot count Nakama users'
    REDIS_KEYS=$(redis_read DBSIZE) || tenant_fail 'Cannot count Redis keys'
    REDIS_DATA=$(redis_read EVAL "$REDIS_DATA_CHECK" 0) || tenant_fail 'Cannot inspect Redis data keys'
    PLAYER_ROWS=${PLAYER_ROWS%$'\r'} META_USERS=${META_USERS%$'\r'} REDIS_KEYS=${REDIS_KEYS%$'\r'} REDIS_DATA=${REDIS_DATA%$'\r'}
    local count
    for count in "$PLAYER_ROWS" "$META_USERS" "$REDIS_KEYS" "$REDIS_DATA"; do
        [[ $count =~ ^[0-9]+$ ]] || tenant_fail 'Invalid store count; refusing to continue'
    done
    printf '[tenant-restore] counts: gamestate.player_states=%s meta.users_without_system=%s redis.keys=%s redis.data_keys=%s\n' "$PLAYER_ROWS" "$META_USERS" "$REDIS_KEYS" "$REDIS_DATA"
}
guard_empty() {
    if [[ $FORCE == 0 && ( $PLAYER_ROWS != 0 || $META_USERS != 0 || $REDIS_DATA != 0 ) ]]; then
        # The second guard can detect writes flushed while stopping. No store
        # has been restored yet, so cleanup may safely restart these writers.
        [[ $WRITERS_STOPPED != 1 ]] || RESTORE_REFUSED=1
        tenant_fail 'Tenant has data; refusing overwrite without --force (no restore run)'
    fi
}
compose_run() {
    tenant_compose_run "$@" 2>&1 | redact_log
}

healthy_stores
read_counts
guard_empty
# No work directory, download or writer stop happens before the overwrite gate.
umask 077
if [[ -z $OUT_DIR ]]; then
    OUT_DIR=$(mktemp -d) || tenant_fail 'Cannot create private restore directory'
    RESTORE_TEMP_DIR=$OUT_DIR
    printf '[tenant-restore] work directory (plaintext; automatically removed on exit): %s\n' "$OUT_DIR"
else
    [[ ! -e $OUT_DIR || ( -d $OUT_DIR && -z $(find "$OUT_DIR" -mindepth 1 -maxdepth 1 -print -quit) ) ]] || tenant_fail 'Restore work directory must be new or empty'
    mkdir -p -- "$OUT_DIR"
    chmod 700 "$OUT_DIR"
    printf '[tenant-restore] work directory (plaintext; remove after verification): %s\n' "$OUT_DIR"
fi
bash "$DEPLOY_DIR/db/offsite-restore.sh" --set "$SET_ARG" --identity "$IDENTITY" --dir "$OUT_DIR" 2>&1 | redact_log
# offsite-restore.sh already validates names, sizes, hashes and decrypts all
# files. Resolve its verified manifest, requiring Redis too, before any restore.
META_SRC='' GAME_SRC='' REDIS_SRC='' RESOLVED_SET=''
while IFS= read -r line; do
    case $line in
        set_id=*) RESOLVED_SET=${line#set_id=} ;;
        file=*)
            src=${line##* source=}
            case $src in
                meta-*) META_SRC=$src ;;
                gamestate-*) GAME_SRC=$src ;;
                redis-*) REDIS_SRC=$src ;;
            esac ;;
    esac
done < "$OUT_DIR/manifest.txt"
[[ $RESOLVED_SET =~ ^[0-9]{8}T[0-9]{6}Z$ && $META_SRC =~ ^meta-[0-9]{8}T[0-9]{6}Z\.dump$ && \
    $GAME_SRC =~ ^gamestate-[0-9]{8}T[0-9]{6}Z\.dump$ && $REDIS_SRC =~ ^redis-[0-9]{8}T[0-9]{6}Z\.rdb$ ]] || tenant_fail 'A complete tenant set must contain meta, gamestate and Redis'
for src in "$META_SRC" "$GAME_SRC" "$REDIS_SRC"; do [[ -s $OUT_DIR/$src ]] || tenant_fail 'Verified tenant set is missing a plaintext store'; done
tenant_assert_locked
tenant_runtime_secrets_prepare
if [[ -n $(tenant_env_get "$ENV_FILE" TLS_DIR || true) ]]; then
    tenant_runtime_root_validate
    runtime_tls=$(tenant_runtime_root)/$TENANT_ID/tls
    if [[ -f $runtime_tls/tls.key && -f $runtime_tls/tls.crt ]]; then
        # Existing container bind mounts must keep their directory inode.
        [[ ! -L ${runtime_tls%/tls} && ! -L $runtime_tls && ! -L $runtime_tls/tls.key && ! -L $runtime_tls/tls.crt ]] || tenant_fail 'Unsafe runtime TLS path'
        TENANT_RUNTIME_TLS_DIR=$runtime_tls
    else
        tenant_runtime_tls_prepare
    fi
fi
WRITERS_STOPPED=1
compose_run stop gateway "${TENANT_GAMESERVER_SERVICES[@]}" nakama
healthy_stores
read_counts
guard_empty
printf '[tenant-restore] restoring verified set %s (writers stopped).\n' "$RESOLVED_SET"
bash "$DEPLOY_DIR/db/restore.sh" --file "$OUT_DIR/$META_SRC" --db meta --yes 2>&1 | redact_log
bash "$DEPLOY_DIR/db/restore.sh" --file "$OUT_DIR/$GAME_SRC" --db gamestate --yes 2>&1 | redact_log
bash "$DEPLOY_DIR/db/redis-restore.sh" --file "$OUT_DIR/$REDIS_SRC" --mode live --yes 2>&1 | redact_log
read_counts
# A fresh host can have new app-role credentials. Reapply ownership and password
# before any writer reconnects (DATABASE.md section 4).
compose_run run --rm --no-deps postgres-game-roles
compose_run up -d --no-deps nakama gateway "${TENANT_GAMESERVER_SERVICES[@]}"
WRITERS_STOPPED=0
TENANT_RUNTIME_KEEP=1
printf '[tenant-restore] After Redis restore: verify servers:id:* re-register within ~5s with TTL 1..15; map indexes have no TTL. Clients re-authenticate. See DISASTER-RECOVERY.md, After any Redis restore.\n'
printf '[tenant-restore] Run tenant status and smoke next; remove any --dir work directory and temporary age identity after verification. This completion line does not mean smoke PASS.\n'
printf 'RESTORE_COMPLETE tenant=%s set=%s elapsed_seconds=%s\n' "$TENANT_ID" "$RESOLVED_SET" "$((SECONDS-STARTED))"
