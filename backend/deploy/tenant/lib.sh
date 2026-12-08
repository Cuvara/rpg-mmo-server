#!/usr/bin/env bash
# Shared tenant state and command helpers. Sourcing this file runs no commands.
set -euo pipefail

tenant_fail() { printf 'tenant: %s\n' "$*" >&2; exit 1; }
tenant_init() {
    APPLY=0
    TENANT_ID=''
    local arg
    for arg in "$@"; do
        case "$arg" in
            --apply) APPLY=1 ;;
            -*) printf 'Unknown option: %s\n' "$arg" >&2; exit 2 ;;
            *) if [[ -n $TENANT_ID ]]; then printf 'Unexpected argument: %s\n' "$arg" >&2; exit 2; fi; TENANT_ID=$arg ;;
        esac
    done
    tenant_setup "$TENANT_ID"
}

# Callers with their own verb/option parser can initialize the same context.
tenant_setup() {
    TENANT_ID=${1:-}
    APPLY=${APPLY:-0}
    if [[ ! $TENANT_ID =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ || $TENANT_ID == *--* ]]; then
        printf 'Usage: %s <tenant-id> [--apply] (1..24 lowercase alnum/hyphen characters; no edge or doubled hyphens)\n' "${0##*/}" >&2
        exit 2
    fi
    case "$TENANT_ID" in dev|staging|production|local|scratch) printf 'Reserved tenant id: %s\n' "$TENANT_ID" >&2; exit 2 ;; esac
    DEPLOY_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
    STATE_DIR=$(realpath -m -- "${TENANT_STATE_DIR:-$DEPLOY_DIR/tenant/state}")
    REGISTRY=$STATE_DIR/tenants.tsv
    ENV_FILE=$STATE_DIR/env/$TENANT_ID.env
    RETIRED_ENV_FILE=$STATE_DIR/retired/$TENANT_ID.env
    EXAMPLE=${TENANT_ENV_EXAMPLE:-$DEPLOY_DIR/.env.example}
    ENVIRONMENTS=${TENANT_ENVIRONMENTS_TSV:-$DEPLOY_DIR/environments.tsv}
    ENVIRONMENT=tenant-$TENANT_ID
    PROJECT=rpg-t-$TENANT_ID
    PREFIX=rpgt-$TENANT_ID
    TENANT_DIR=$(realpath -m -- "${TENANT_DEPLOY_ROOT:-/opt/rpg-mmo-tenants}/$TENANT_ID")
    [[ $TENANT_DIR != *$'\t'* && $TENANT_DIR != *$'\n'* ]] || tenant_fail 'Deploy root cannot contain tabs or newlines'
    [[ -r $ENVIRONMENTS ]] || tenant_fail "Cannot read environment registry: $ENVIRONMENTS"
    case ${TENANT_PREFLIGHT:-auto} in auto|skip) ;; *) tenant_fail 'TENANT_PREFLIGHT must be auto or skip' ;; esac
    PORT_KEYS=(GATEWAY_CONTAINER_PORT GATEWAY_METRICS_PORT GAMESERVER_CONTAINER_PORT GAMESERVER_METRICS_PORT POSTGRES_PORT POSTGRES_GAME_PORT REDIS_PORT NAKAMA_GRPC_PORT NAKAMA_HTTP_PORT NAKAMA_CONSOLE_PORT NAKAMA_METRICS_PORT GRAFANA_PORT PROMETHEUS_PORT OTLP_GRPC_PORT OTLP_HTTP_PORT LOKI_PORT MINIO_PORT MINIO_CONSOLE_PORT)
    PORT_LABELS=(gateway gateway-metrics gameserver gameserver-metrics postgres postgres-game redis nakama-grpc nakama-http nakama-console nakama-metrics grafana prometheus otlp-grpc otlp-http loki minio minio-console)
    HEADER=$'environment\tdeploy_dir\tcompose_project\tname_prefix\tports'
    TEMP_ENV='' TEMP_REGISTRY='' LOCKED=0
    trap tenant_cleanup EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
}

# Diagnostic trace of lock events (only when TENANT_LOCK_TRACE names a file); builtins only.
tenant_ltrace() {
    [[ -n ${TENANT_LOCK_TRACE:-} ]] || return 0
    local d=no p=-
    [[ ! -d $STATE_DIR/.lock ]] || d=yes
    [[ ! -r $STATE_DIR/.lock/pid ]] || IFS= read -r p < "$STATE_DIR/.lock/pid" || true
    printf '%s %s pid=%s bp=%s %s | dir=%s pidfile=%s\n' "$EPOCHREALTIME" "$TENANT_ID" "$$" "${BASHPID:-}" "$*" "$d" "$p" >> "$TENANT_LOCK_TRACE"
}

tenant_cleanup() {
    tenant_ltrace cleanup-enter
    [[ -z $TEMP_ENV ]] || rm -f -- "$TEMP_ENV"
    [[ -z $TEMP_REGISTRY ]] || rm -f -- "$TEMP_REGISTRY"
    # Release only a lock this process itself holds: never a lock another
    # process took over, and never from a forked subshell that inherited the trap.
    if [[ $LOCKED == 1 && ${BASHPID:-$$} == "$$" ]] && tenant_lock_held; then
        rm -f -- "$STATE_DIR/.lock/pid"
        rmdir -- "$STATE_DIR/.lock" 2> /dev/null || true
        tenant_ltrace released
    fi
    return 0
}

# True while this process owns the state lock (its pid is recorded in the lock).
tenant_lock_held() {
    local owner=
    [[ -r $STATE_DIR/.lock/pid ]] || return 1
    IFS= read -r owner < "$STATE_DIR/.lock/pid" || true
    [[ $owner == "$$" ]]
}

# Abort before publishing state if the lock was lost: a lost lock would let a
# concurrent provision read the same registry and allocate the same port block.
tenant_assert_locked() {
    [[ $APPLY == 1 ]] || return 0
    tenant_ltrace assert
    tenant_lock_held || tenant_fail "State lock lost while holding it (expected pid $$ in $STATE_DIR/.lock/pid); nothing published"
}

tenant_lock() {
    [[ $APPLY == 1 ]] || return 0
    local timeout=${TENANT_LOCK_TIMEOUT:-30} waits=0
    [[ $timeout =~ ^[0-9]+$ ]] || tenant_fail 'TENANT_LOCK_TIMEOUT must be an integer >= 0'
    timeout=$((10#$timeout))
    umask 077
    mkdir -p -- "$STATE_DIR"
    tenant_ltrace lock-start
    while ! mkdir -- "$STATE_DIR/.lock" 2>/dev/null; do
        if (( waits >= timeout * 5 )); then
            tenant_fail 'State is locked by another operation; retry after it finishes (inspect a stale .lock manually)'
        fi
        tenant_ltrace mkdir-failed-waiting
        sleep 0.2
        waits=$((waits+1))
    done
    tenant_ltrace mkdir-ok
    LOCKED=1
    printf '%s\n' "$$" > "$STATE_DIR/.lock/pid"
    tenant_ltrace lock-acquired; [[ -z ${TENANT_LOCK_TRACE:-} ]] || { ls -di "$STATE_DIR/.lock" "$STATE_DIR" >> "$TENANT_LOCK_TRACE" 2>&1; }
}

# Check reserved identities as well as ports before allocating or writing state.
# The optional second argument excludes this tenant's exact row for re-provision.
tenant_read_registry() {
    local file=$1 allow_own=${2:-0} own_seen=0 env dir project prefix ports port value identity
    [[ -f $file ]] || return 0
    while IFS=$'\t' read -r env dir project prefix ports || [[ -n $env ]]; do
        ports=${ports%$'\r'}
        case "$env" in ''|'#'*|environment) continue ;; esac
        if [[ $allow_own == 1 && $file == "$REGISTRY" && $env == "$ENVIRONMENT" ]]; then
            [[ $own_seen == 0 ]] || tenant_fail 'Duplicate tenant registry rows; repair registry first'
            own_seen=1
            [[ $dir == "$TENANT_DIR" && $project == "$PROJECT" && $prefix == "$PREFIX" ]] || tenant_fail 'Tenant id or identity already exists with a different registry identity'
            continue
        fi
        for value in "$env" "$dir" "$project" "$prefix"; do
            for identity in "$ENVIRONMENT" "$TENANT_DIR" "$PROJECT" "$PREFIX"; do
                if [[ $value == "$identity" ]]; then
                    if [[ $file == "$ENVIRONMENTS" ]]; then
                        printf 'Tenant identity is reserved in environments.tsv\n' >&2; exit 2
                    fi
                    tenant_fail 'Tenant id or identity already exists'
                fi
            done
        done
        local -a row_ports=()
        IFS=, read -r -a row_ports <<< "$ports"
        for port in "${row_ports[@]}"; do
            [[ $port =~ ^[0-9]+$ ]] || tenant_fail "Malformed port in registry: $file"
            RESERVED[$((10#$port))]=1
        done
    done < "$file"
}

# Print a single registry row; return 1 when the tenant is not registered.
tenant_row() {
    local id=${1:-$TENANT_ID} row
    [[ -f $REGISTRY ]] || return 1
    row=$(awk -F '\t' -v name="tenant-$id" '$1 == name { sub(/\r$/, ""); print }' "$REGISTRY") || return 1
    [[ -n $row ]] || return 1
    [[ $row != *$'\n'* ]] || tenant_fail 'Duplicate tenant registry rows; repair registry first'
    printf '%s\n' "$row"
}

# COMPOSE_ARGS is an array suitable for both execution and shell-safe printing.
tenant_compose_args() {
    local relative
    relative=$(realpath -m --relative-to="$DEPLOY_DIR" -- "$ENV_FILE")
    COMPOSE_ARGS=(docker compose -p "$PROJECT" -f docker-compose.yml --env-file "$relative" --profile realtime "$@")
}

tenant_commands() {
    local -a action=()
    # Preserve the original action-string interface as well as separate arguments.
    if [[ $# == 1 ]]; then read -r -a action <<< "$1"; else action=("$@"); fi
    tenant_compose_args "${action[@]}"
    printf 'Run from backend/deploy:\n'
    printf '%q' "${COMPOSE_ARGS[0]}"
    printf ' %q' "${COMPOSE_ARGS[@]:1}"
    printf '\n'
}

tenant_preflight() {
    if [[ ${TENANT_PREFLIGHT:-auto} == skip ]]; then
        printf 'Isolation preflight: skipped (TENANT_PREFLIGHT=skip)\n'
        return
    fi
    DEPLOY_ENVIRONMENT=$ENVIRONMENT RPG_DEPLOY_DIR=$TENANT_DIR \
        COMPOSE_PROJECT_NAME=$PROJECT COMPOSE_NAME_PREFIX=$PREFIX \
        ISOLATION_PORTS=$ISOLATION_PORTS bash "$DEPLOY_DIR/preflight-isolation.sh" || tenant_fail 'Isolation preflight failed; nothing written or started'
}
