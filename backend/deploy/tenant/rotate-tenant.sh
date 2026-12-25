#!/usr/bin/env bash
# Transactional rotation of an encrypted tenant secret class. Dry run by default.
set -euo pipefail
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
source "$(dirname -- "${BASH_SOURCE[0]}")/smoke.sh"

usage() {
    printf 'Usage: %s <tenant-id> <database|redis|token|nakama|client|unused|tls> [--apply] [--client-release]\n' "${0##*/}" >&2
    exit 2
}
TENANT_ID='' CLASS='' APPLY=0 CLIENT_RELEASE=0
while (($#)); do
    case "$1" in
        --apply) APPLY=1 ;;
        --client-release) CLIENT_RELEASE=1 ;;
        -*) usage ;;
        *) if [[ -z $TENANT_ID ]]; then TENANT_ID=$1
           elif [[ -z $CLASS ]]; then CLASS=$1
           else usage; fi ;;
    esac
    shift
done
[[ -n $TENANT_ID && -n $CLASS ]] || usage
# `analytics` (ANALYTICS_PLAYER_KEY) is deliberately not rotatable in v0: a new key
# unlinks every pseudonym the tenant has exported, which is erasure of the
# history (ADR 0004 section 3) and needs its own decision. It exits 2 as usage.
case "$CLASS" in database|redis|token|nakama|client|unused|tls) ;; *) usage ;; esac
if [[ ( $CLASS == client || $CLASS == tls ) && $CLIENT_RELEASE != 1 ]]; then
    printf 'tenant: %s rotation requires --client-release; clients must ship the new values or certificate pin\n' "$CLASS" >&2
    exit 2
fi
tenant_setup "$TENANT_ID"
TIMEOUT=${TENANT_DEPLOY_TIMEOUT:-120} POLL=${TENANT_DEPLOY_POLL:-2} SMOKE_TIMEOUT=${TENANT_SMOKE_TIMEOUT:-120}
[[ $TIMEOUT =~ ^[0-9]+$ && $((10#$TIMEOUT)) -ge 1 ]] || tenant_fail 'TENANT_DEPLOY_TIMEOUT must be an integer >= 1'
[[ $POLL =~ ^[0-9]+$ ]] || tenant_fail 'TENANT_DEPLOY_POLL must be an integer >= 0'
[[ $SMOKE_TIMEOUT =~ ^[0-9]+$ && $((10#$SMOKE_TIMEOUT)) -ge 1 ]] || tenant_fail 'TENANT_SMOKE_TIMEOUT must be an integer >= 1'
TIMEOUT=$((10#$TIMEOUT)) POLL=$((10#$POLL)) SMOKE_TIMEOUT=$((10#$SMOKE_TIMEOUT))
SHOW_CMDS=1 CAPTURED=''
if [[ $APPLY == 1 ]]; then tenant_runtime_preflight; fi
tenant_lock
require_row
tenant_secrets_refuse_plain
mapfile -t KEYS < <(tenant_secret_class_keys "$CLASS")
SERVICES=()
case "$CLASS" in
    database) SERVICES=(nakama postgres-game-roles "${TENANT_GAMESERVER_SERVICES[@]}") ;;
    redis) SERVICES=(redis nakama gateway "${TENANT_GAMESERVER_SERVICES[@]}") ;;  # Nakama publishes analytics events with REDIS_PASSWORD
    token) SERVICES=(nakama gateway "${TENANT_GAMESERVER_SERVICES[@]}") ;;
    nakama) SERVICES=(nakama "${TENANT_GAMESERVER_SERVICES[@]}") ;;  # GameServer calls Nakama with NAKAMA_HTTP_KEY
    client) SERVICES=(nakama "${TENANT_GAMESERVER_SERVICES[@]}") ;;
    tls) SERVICES=(nakama gateway "${TENANT_GAMESERVER_SERVICES[@]}"); KEYS=(tls.crt tls.key.age)
         [[ -n $(env_val TLS_DIR) && -s $TLS_CERT_DIR/tls.crt && -s $TLS_CERT_DIR/tls.key.age ]] || tenant_fail 'TLS rotation requires an existing encrypted TLS pair' ;;
esac
printf 'Tenant: %s\nSecret class: %s\nKeys: %s\nRecreate services: %s\n' "$TENANT_ID" "$CLASS" "${KEYS[*]}" "${SERVICES[*]:-none}"
if [[ $APPLY == 0 ]]; then
    printf 'Plan: generate class values, update encrypted state, recreate listed services, verify health and smoke, restore previous values on failure.\n'
    printf 'DRY RUN: nothing decrypted or written (re-run with --apply)\n'
    exit 0
fi
# Recreating only the listed services must not split a tenant that still
# mounts the legacy shared runtime root (secrets.sh).
tenant_runtime_legacy_guard

tenant_secrets_load
STORE=$(tenant_secrets_path)
declare -A OLD_SECRETS=() SEEN_VALUES=() DEFAULT_VALUES=()
for key in "${!TENANT_SECRETS[@]}"; do
    OLD_SECRETS[$key]=${TENANT_SECRETS[$key]}
    [[ -z ${TENANT_SECRETS[$key]} ]] || SEEN_VALUES[${TENANT_SECRETS[$key]}]=1
done
while IFS= read -r line || [[ -n $line ]]; do
    if [[ $line =~ ^[[:space:]]*#?[[:space:]]*([A-Z0-9_]+)=(.+)$ ]]; then DEFAULT_VALUES[${BASH_REMATCH[2]}]=1; fi
done < "$EXAMPLE"
# A store without ANALYTICS_PLAYER_KEY (legacy tenant, analytics disabled)
# rotates normally; a present malformed key stops the rotation first.
tenant_secrets_format_check 'Cannot rotate; nothing changed'
if [[ $CLASS != unused ]]; then
    while IFS= read -r key; do
        if tenant_secret_optional "$key" && [[ ! -v TENANT_SECRETS[$key] ]]; then continue; fi
        [[ -n ${TENANT_SECRETS[$key]:-} ]] || tenant_fail "Missing or empty tenant secret: $key; nothing changed"
    done < <(tenant_secret_keys)
    tenant_smoke_init
    [[ -z $SMOKE_PREFLIGHT_ERROR && -z $TLS_PREFLIGHT_ERROR ]] || tenant_fail "${SMOKE_PREFLIGHT_ERROR:-$TLS_PREFLIGHT_ERROR}"
    command -v curl >/dev/null 2>&1 || tenant_fail 'curl not found; nothing changed'
    if [[ -z ${TENANT_SMOKETEST_BIN:-} ]]; then command -v go >/dev/null 2>&1 || tenant_fail 'go not found; nothing changed'; fi
    tenant_internal_ports config
fi

ROTATION_ACTIVE=0 ROTATION_REASON='rotation interrupted' DB_TOUCHED=0 FORWARD_COMPOSE_UP=0 RUNTIME_TOUCHED=0
OLD_STORE='' OLD_TLS='' ROTATION_PID=${BASHPID:-$$}
rotation_log() {
    local file=$STATE_DIR/history/$TENANT_ID.secrets.tsv result=$1 reason=$2
    tenant_assert_locked
    (umask 077; mkdir -p -- "$STATE_DIR/history"; if [[ ! -f $file ]]; then printf 'time\tclass\tkeys\tresult\treason\n' > "$file"; fi) || return 1
    chmod 600 "$file" || return 1
    printf '%s\t%s\t%s\t%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$CLASS" "${KEYS[*]}" "$result" "$reason" >> "$file"
}
abort_rotation() { ROTATION_REASON=$1; exit 1; }

# psql reads the new password from its environment. docker receives names only,
# and SQL is static stdin: no password appears on any host or container argv.
database_role() {
    local container=$1 admin=$2 db=$3 role=$4 password=$5
    printf '%s\n' '\getenv rotation_password TENANT_ROTATION_PASSWORD' '\getenv rotation_role TENANT_ROTATION_ROLE' 'ALTER ROLE :"rotation_role" PASSWORD :'"'rotation_password';" |
        (export TENANT_ROTATION_PASSWORD="$password" TENANT_ROTATION_ROLE="$role" TENANT_ROTATION_ADMIN="$admin" TENANT_ROTATION_DB="$db"
         docker exec -i -e TENANT_ROTATION_PASSWORD -e TENANT_ROTATION_ROLE -e TENANT_ROTATION_ADMIN -e TENANT_ROTATION_DB "$container" \
             sh -c 'exec psql -X -U "$TENANT_ROTATION_ADMIN" -d "$TENANT_ROTATION_DB" -v ON_ERROR_STOP=1' >/dev/null 2>&1)
}
database_apply() {
    local failed=0
    database_role "$PREFIX-postgres" "$DB_ADMIN" "$DB_NAME" "$DB_ADMIN" "${TENANT_SECRETS[POSTGRES_PASSWORD]}" || failed=1
    database_role "$PREFIX-postgres-game" "$GAME_ADMIN" "$GAME_DB" "$GAME_ADMIN" "${TENANT_SECRETS[POSTGRES_GAME_PASSWORD]}" || failed=1
    database_role "$PREFIX-postgres-game" "$GAME_ADMIN" "$GAME_DB" "$GAME_APP" "${TENANT_SECRETS[POSTGRES_GAME_APP_PASSWORD]}" || failed=1
    return "$failed"
}
verify_rotation() {
    # The end-to-end health probe belongs to the game server even when only
    # Nakama is recreated; postgres-game-roles is a successful one-shot service.
    local -a SERVICES=("${TENANT_GAMESERVER_SERVICES[@]}")
    tenant_internal_ports live || return 1
    wait_healthy '' || return 1
    run_smoke
}
restore_rotation() {
    local failed=0
    TENANT_SECRETS=()
    for key in "${!OLD_SECRETS[@]}"; do TENANT_SECRETS[$key]=${OLD_SECRETS[$key]}; done
    TENANT_RUNTIME_SECRETS_READY=0
    if [[ -n $OLD_STORE ]]; then
        if mv -- "$OLD_STORE" "$STORE"; then OLD_STORE=''; else failed=1; fi
    fi
    if [[ -n $OLD_TLS ]]; then
        cp -- "$OLD_TLS/tls.crt" "$TLS_CERT_DIR/tls.crt" || failed=1
        cp -- "$OLD_TLS/tls.key.age" "$TLS_CERT_DIR/tls.key.age" || failed=1
    fi
    if [[ $DB_TOUCHED == 1 ]]; then database_apply || failed=1; fi
    if [[ $RUNTIME_TOUCHED == 1 ]]; then
        if ! (tenant_runtime_secrets_prepare; tenant_runtime_tls_prepare); then
            # Running containers can still use the old bind mounts. Never
            # remove their directory or recreate against incomplete files.
            TENANT_RUNTIME_KEEP=1
            return 1
        else
            # Preparation ran in a child to contain tenant_fail; resolve the
            # same runtime path here for Compose and the smoke certificate.
            if [[ -n $(env_val TLS_DIR) ]]; then TENANT_RUNTIME_TLS_DIR=$(tenant_runtime_root)/$TENANT_ID/tls; fi
            TENANT_RUNTIME_SECRETS_DIR=$(tenant_runtime_root)/$TENANT_ID/secrets
            TENANT_RUNTIME_SECRETS_READY=1
            TENANT_RUNTIME_KEEP=1
        fi
    fi
    if [[ $FORWARD_COMPOSE_UP == 1 ]]; then
        tenant_smoke_init
        crun up -d --no-deps --force-recreate "${SERVICES[@]}" || failed=1
        verify_rotation || failed=1
    fi
    return "$failed"
}
rotation_exit() {
    local status=$? result
    [[ ${BASHPID:-$$} == "$ROTATION_PID" ]] || return "$status"
    trap - EXIT
    set +e
    if [[ $ROTATION_ACTIVE == 1 ]]; then
        if restore_rotation; then result=rolled-back
        else
            result=failed-rollback
            printf 'WARNING: recovery incomplete; retaining any ciphertext recovery copies: %s %s\n' "$OLD_STORE" "$OLD_TLS" >&2
        fi
        rotation_log "$result" "$ROTATION_REASON" || printf 'WARNING: cannot write rotation history\n' >&2
        printf '%s: %s rotation failed; %s\n' "${result^^}" "$CLASS" "$ROTATION_REASON" >&2
        status=1
    fi
    if [[ ${result:-} != failed-rollback ]]; then
        [[ -z $OLD_STORE ]] || rm -f -- "$OLD_STORE"
        if [[ -n $OLD_TLS ]]; then rm -f -- "$OLD_TLS/tls.crt" "$OLD_TLS/tls.key.age"; rmdir -- "$OLD_TLS"; fi
    fi
    tenant_cleanup
    exit "$status"
}
trap rotation_exit EXIT

if [[ $CLASS == database ]]; then
    DB_ADMIN=$(env_val POSTGRES_USER nakama) DB_NAME=$(env_val POSTGRES_DB nakama)
    GAME_ADMIN=$(env_val POSTGRES_GAME_USER game) GAME_DB=$(env_val POSTGRES_GAME_DB gamestate) GAME_APP=$(env_val POSTGRES_GAME_APP_USER gamestate)
    for name in "$DB_ADMIN" "$DB_NAME" "$GAME_ADMIN" "$GAME_DB" "$GAME_APP"; do
        [[ $name =~ ^[A-Za-z_][A-Za-z0-9_-]*$ ]] || tenant_fail 'Invalid database role or name in tenant config'
    done
fi
if [[ $CLASS == tls ]]; then
    # Retain every SAN, including public endpoints; reject unsupported SAN types.
    sans=$(openssl x509 -in "$TLS_CERT_DIR/tls.crt" -noout -ext subjectAltName) || tenant_fail 'Cannot read current TLS SANs'
    hosts=()
    while IFS= read -r san; do
        san=${san#"${san%%[![:space:]]*}"}; san=${san%"${san##*[![:space:]]}"}
        case "$san" in
            DNS:*) hosts+=("${san#DNS:}") ;;
            'IP Address:'*) hosts+=("${san#IP Address:}") ;;
            '') ;;
            *) tenant_fail 'Unsupported TLS SAN type; nothing changed' ;;
        esac
    done < <(printf '%s\n' "$sans" | tail -n +2 | tr ',' '\n')
    ((${#hosts[@]})) || tenant_fail 'Current TLS certificate has no SANs'
    tenant_runtime_root_validate
    TEMP_TLS_DIR=$(mktemp -d "$(tenant_runtime_root)/.tenant-rotate-new.XXXXXX")
    TLS_OUT_DIR=$TEMP_TLS_DIR TLS_OWNER="$(id -u):$(id -g)" TLS_REQUIRE_OWNER=0 TLS_FORCE=0 \
        bash "$DEPLOY_DIR/tls/make-self-signed.sh" "${hosts[@]}" >/dev/null || tenant_fail 'Cannot generate replacement TLS pair'
    tenant_tls_key_encrypt "$TEMP_TLS_DIR/tls.key" "$TEMP_TLS_DIR/tls.key.age"
    tenant_secret_plain_remove "$TEMP_TLS_DIR/tls.key"
    OLD_TLS=$(mktemp -d "$TLS_CERT_DIR/.rotation.XXXXXX")
    cp -- "$TLS_CERT_DIR/tls.crt" "$OLD_TLS/tls.crt"
    cp -- "$TLS_CERT_DIR/tls.key.age" "$OLD_TLS/tls.key.age"
else
    for key in "${KEYS[@]}"; do
        [[ $key != GAME_DB_URL ]] || continue
        value=$(openssl rand -hex 32) || tenant_fail 'openssl random generation failed'
        [[ $value =~ ^[0-9a-f]{64}$ && -z ${SEEN_VALUES[$value]:-} && -z ${DEFAULT_VALUES[$value]:-} ]] || tenant_fail 'Random secret failed validation'
        TENANT_SECRETS[$key]=$value; SEEN_VALUES[$value]=1
    done
    if [[ $CLASS == database ]]; then
        old_password=${OLD_SECRETS[POSTGRES_GAME_APP_PASSWORD]}
        url=${OLD_SECRETS[GAME_DB_URL]}
        [[ -n $old_password && $url == *":$old_password@"* ]] || tenant_fail 'GAME_DB_URL does not contain the current app password; nothing changed'
        TENANT_SECRETS[GAME_DB_URL]=${url/":$old_password@"/":${TENANT_SECRETS[POSTGRES_GAME_APP_PASSWORD]}@"}
    fi
    OLD_STORE=$(mktemp "$STATE_DIR/secrets/.rotation.XXXXXX")
    chmod 600 "$OLD_STORE"
    cp -- "$STORE" "$OLD_STORE"
fi

tenant_assert_locked
ROTATION_ACTIVE=1
if [[ $CLASS == database ]]; then
    DB_TOUCHED=1
    database_apply || abort_rotation 'ALTER ROLE failed'
fi
if [[ $CLASS == tls ]]; then
    cp -- "$TEMP_TLS_DIR/tls.crt" "$TLS_CERT_DIR/tls.crt" || abort_rotation 'cannot publish TLS certificate'
    cp -- "$TEMP_TLS_DIR/tls.key.age" "$TLS_CERT_DIR/tls.key.age" || abort_rotation 'cannot publish TLS ciphertext'
    chmod 644 "$TLS_CERT_DIR/tls.crt"; chmod 600 "$TLS_CERT_DIR/tls.key.age"
else
    ROTATION_REASON='cannot publish encrypted secret store'
    tenant_secrets_write "$STORE"
fi
if ((${#SERVICES[@]})); then
    ROTATION_REASON='cannot prepare runtime secrets or TLS'
    RUNTIME_TOUCHED=1
    tenant_runtime_secrets_prepare
    tenant_runtime_tls_prepare
    tenant_smoke_init
    FORWARD_COMPOSE_UP=1
    crun up -d --no-deps --force-recreate "${SERVICES[@]}" || abort_rotation 'compose recreation failed'
    verify_rotation || abort_rotation 'health or smoke verification failed'
    TENANT_RUNTIME_KEEP=1
elif [[ -d $(tenant_runtime_root)/$TENANT_ID/secrets ]]; then
    # Inactive monitoring/storage credentials still have runtime files when a
    # tenant is up, even though this class has no live consumers to restart.
    RUNTIME_TOUCHED=1
    tenant_runtime_secrets_prepare
fi
rotation_log rotated 'verified' || abort_rotation 'cannot write rotation history'
ROTATION_ACTIVE=0
printf 'APPLIED: rotated %s for tenant %s\n' "$CLASS" "$TENANT_ID"
