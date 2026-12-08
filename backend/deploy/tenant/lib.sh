#!/usr/bin/env bash
# Shared tenant planning helpers. No container lifecycle commands are executed.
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
    if [[ ! $TENANT_ID =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ || $TENANT_ID == *--* ]]; then
        printf 'Usage: %s <tenant-id> [--apply] (1..24 lowercase alnum/hyphen characters; no edge or doubled hyphens)\n' "${0##*/}" >&2
        exit 2
    fi
    case "$TENANT_ID" in dev|staging|production|local|scratch) printf 'Reserved tenant id: %s\n' "$TENANT_ID" >&2; exit 2 ;; esac
    DEPLOY_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
    STATE_DIR=$(realpath -m -- "${TENANT_STATE_DIR:-$DEPLOY_DIR/tenant/state}")
    REGISTRY=$STATE_DIR/tenants.tsv
    ENV_FILE=$STATE_DIR/env/$TENANT_ID.env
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

tenant_cleanup() {
    [[ -z $TEMP_ENV ]] || rm -f -- "$TEMP_ENV"
    [[ -z $TEMP_REGISTRY ]] || rm -f -- "$TEMP_REGISTRY"
    if [[ $LOCKED == 1 ]]; then rmdir -- "$STATE_DIR/.lock"; fi
    return 0
}

tenant_lock() {
    [[ $APPLY == 1 ]] || return 0
    umask 077
    mkdir -p -- "$STATE_DIR"
    mkdir -- "$STATE_DIR/.lock" 2>/dev/null || tenant_fail 'State is locked by another operation; retry after it finishes (inspect a stale .lock manually)'
    LOCKED=1
}

# Check reserved identities as well as ports before allocating or writing state.
tenant_read_registry() {
    local file=$1 env dir project prefix ports port value identity
    [[ -f $file ]] || return 0
    while IFS=$'\t' read -r env dir project prefix ports || [[ -n $env ]]; do
        ports=${ports%$'\r'}
        case "$env" in ''|'#'*|environment) continue ;; esac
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

tenant_commands() {
    local action=$1 relative
    relative=$(realpath -m --relative-to="$DEPLOY_DIR" -- "$ENV_FILE")
    printf 'Run from backend/deploy:\n'
    printf 'docker compose -p %q -f docker-compose.yml --env-file %q --profile realtime %s\n' "$PROJECT" "$relative" "$action"
}

tenant_preflight() {
    if [[ ${TENANT_PREFLIGHT:-auto} == skip ]]; then
        printf 'Isolation preflight: skipped (TENANT_PREFLIGHT=skip)\n'
        return
    fi
    DEPLOY_ENVIRONMENT=$ENVIRONMENT RPG_DEPLOY_DIR=$TENANT_DIR \
        COMPOSE_PROJECT_NAME=$PROJECT COMPOSE_NAME_PREFIX=$PREFIX \
        ISOLATION_PORTS=$ISOLATION_PORTS bash "$DEPLOY_DIR/preflight-isolation.sh" || tenant_fail 'Isolation preflight failed; nothing provisioned'
}
