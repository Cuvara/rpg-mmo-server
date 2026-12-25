#!/usr/bin/env bash
# Shared tenant state and command helpers. Sourcing this file runs no commands.
set -euo pipefail

tenant_fail() { printf 'tenant: %s\n' "$*" >&2; exit 1; }

# Secret storage is kept in a separate side-effect-free library so every tenant
# verb shares the same encryption, migration and runtime cleanup rules.
# shellcheck source=secrets.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/secrets.sh"

# Only these public listeners belong in the cloud ingress policy.
TENANT_ENDPOINT_INDICES=(0 2 8)
TENANT_ENDPOINT_PROTOCOLS=(tcp udp tcp)
TENANT_ENDPOINT_LABELS=(gateway_tcp game_udp nakama_http)

tenant_ipv4_valid() {
    local value=$1 octet
    local -a octets=()
    [[ $value =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] || return 1
    IFS=. read -r -a octets <<< "$value"
    for octet in "${octets[@]}"; do
        ((10#$octet <= 255)) || return 1
    done
}

tenant_public_host_valid() {
    local host=$1 label
    local -a labels=()
    [[ -n $host && ${#host} -le 253 ]] || return 1
    if [[ $host =~ ^[0-9.]+$ ]]; then tenant_ipv4_valid "$host"; return; fi
    [[ $host != .* && $host != *. && $host != *..* && $host != *[!A-Za-z0-9.-]* ]] || return 1
    IFS=. read -r -a labels <<< "$host"
    for label in "${labels[@]}"; do
        [[ ${#label} -le 63 && $label =~ ^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$ ]] || return 1
    done
}

# Validate before any env write or cloud mutation. Configuration is runtime-only.
tenant_firewall_validate() {
    local cidr=${TENANT_FIREWALL_CIDR:-0.0.0.0/0} bits
    [[ $cidr == */* ]] || tenant_fail 'TENANT_FIREWALL_CIDR must be an IPv4 CIDR'
    bits=${cidr#*/}
    tenant_ipv4_valid "${cidr%/*}" && [[ $bits =~ ^[0-9]{1,2}$ ]] && ((10#$bits <= 32)) ||
        tenant_fail 'TENANT_FIREWALL_CIDR must be an IPv4 CIDR'
    if [[ -n ${TENANT_FIREWALL_SG_ID:-} ]]; then
        [[ $TENANT_FIREWALL_SG_ID =~ ^sg-[0-9a-f]{8,17}$ ]] || tenant_fail 'Invalid TENANT_FIREWALL_SG_ID'
    fi
    if [[ -n ${TENANT_FIREWALL_REGION:-} ]]; then
        [[ $TENANT_FIREWALL_REGION =~ ^[a-z0-9-]+$ ]] || {
            printf 'tenant: Invalid TENANT_FIREWALL_REGION\n' >&2
            exit 2
        }
    fi
    if [[ ${FIREWALL:-} == aws-sg && $APPLY == 1 ]]; then
        [[ -n ${TENANT_FIREWALL_SG_ID:-} ]] || tenant_fail 'TENANT_FIREWALL_SG_ID is required for firewall apply'
        command -v "${TENANT_AWS_BIN:-aws}" >/dev/null || tenant_fail 'AWS CLI is required for firewall apply'
    fi
}

tenant_endpoint_rules() {
    local i
    for ((i=0; i<${#TENANT_ENDPOINT_INDICES[@]}; i++)); do
        printf '%s %s %s\n' "${TENANT_ENDPOINT_LABELS[i]}" "${TENANT_ENDPOINT_PROTOCOLS[i]}" "${ROW_PORTS[${TENANT_ENDPOINT_INDICES[i]}]}"
    done
}

# Always print the precise single-port commands. Execution requires both opt-ins.
tenant_firewall() {
    local action=$1 phase=${2:-both} i output expected
    local -a command_args=() plan_args=()
    if [[ $phase != execute ]]; then tenant_endpoint_rules; fi
    for ((i=0; i<${#TENANT_ENDPOINT_INDICES[@]}; i++)); do
        command_args=("${TENANT_AWS_BIN:-aws}" ec2 "$action-security-group-ingress"
            --group-id "${TENANT_FIREWALL_SG_ID:-<security-group-id>}"
            --protocol "${TENANT_ENDPOINT_PROTOCOLS[i]}" --port "${ROW_PORTS[${TENANT_ENDPOINT_INDICES[i]}]}"
            --cidr "${TENANT_FIREWALL_CIDR:-0.0.0.0/0}")
        if [[ -n ${TENANT_FIREWALL_REGION:-} ]]; then command_args+=(--region "$TENANT_FIREWALL_REGION"); fi
        if [[ $phase != execute ]]; then
            plan_args=("${command_args[@]}")
            if [[ -f $ENV_FILE && $(tenant_env_get "$ENV_FILE" TENANT_FIREWALL_APPLIED) == aws-sg ]]; then
                # Keep recovery configuration private even when printing teardown.
                plan_args[4]='<recorded-security-group-id>'
                plan_args[10]='<recorded-source-cidr>'
            fi
            printf '+ '; printf '%q ' "${plan_args[@]}"; printf '\n'
        fi
        if [[ $phase != plan && ${FIREWALL:-} == aws-sg && $APPLY == 1 ]]; then
            if output=$("${command_args[@]}" 2>&1); then continue; fi
            expected=InvalidPermission.Duplicate
            [[ $action != revoke ]] || expected=InvalidPermission.NotFound
            if [[ $output == *"$expected"* ]]; then
                printf 'Already in requested firewall state: %s\n' "$expected"
            else
                printf '%s\n' "$output" >&2
                return 1
            fi
        fi
    done
}

tenant_firewall_use_recorded() {
    local recorded key current variable
    [[ $(tenant_env_get "$ENV_FILE" TENANT_FIREWALL_APPLIED) == aws-sg ]] || return 0
    for key in CIDR SG_ID REGION; do
        recorded=$(tenant_env_get "$ENV_FILE" "TENANT_FIREWALL_APPLIED_$key") || recorded=''
        variable=TENANT_FIREWALL_$key
        current=${!variable:-}
        if [[ -n $current && $current != "$recorded" ]]; then
            printf 'NOTE: using recorded TENANT_FIREWALL_APPLIED_%s (environment value differs)\n' "$key" >&2
        fi
        case "$key" in
            CIDR) TENANT_FIREWALL_CIDR=$recorded ;;
            SG_ID) TENANT_FIREWALL_SG_ID=$recorded ;;
            REGION) TENANT_FIREWALL_REGION=$recorded ;;
        esac
    done
}

tenant_firewall_record_applied() {
    local key value
    tenant_env_rewrite "$ENV_FILE" TENANT_FIREWALL_APPLIED set aws-sg || return 1
    for key in CIDR SG_ID REGION; do
        case "$key" in
            CIDR) value=${TENANT_FIREWALL_CIDR:-0.0.0.0/0} ;;
            SG_ID) value=${TENANT_FIREWALL_SG_ID:-} ;;
            REGION) value=${TENANT_FIREWALL_REGION:-} ;;
        esac
        if [[ -n $value ]]; then
            tenant_env_rewrite "$ENV_FILE" "TENANT_FIREWALL_APPLIED_$key" set "$value" || return 1
        else
            tenant_env_rewrite "$ENV_FILE" "TENANT_FIREWALL_APPLIED_$key" unset || return 1
        fi
    done
}

tenant_firewall_clear_recorded() {
    local key
    for key in TENANT_FIREWALL_APPLIED TENANT_FIREWALL_APPLIED_CIDR TENANT_FIREWALL_APPLIED_SG_ID TENANT_FIREWALL_APPLIED_REGION; do
        while tenant_env_get "$ENV_FILE" "$key" >/dev/null; do
            tenant_env_rewrite "$ENV_FILE" "$key" unset || return 1
        done
    done
}

# Read the plugin target's literal defaults without requiring make or evaluating
# Makefile text as shell code. Keep paths relative for Docker Desktop/WSL.
tenant_plugin_build_args() {
    local key value context='' dockerfile='' version=''
    while IFS=$'\t' read -r key value; do
        case "$key" in
            CONTEXT) context=$value ;;
            DOCKERFILE) dockerfile=$value ;;
            NAKAMA_VERSION) version=$value ;;
        esac
    done < <(awk '$1 == "CONTEXT" || $1 == "DOCKERFILE" || $1 == "NAKAMA_VERSION" {
        if ($2 == ":=" || $2 == "?=") {sub(/\r$/, "", $3); print $1 "\t" $3}
    }' "$DEPLOY_DIR/Makefile")
    [[ -n $context && -n $dockerfile && -n $version ]] || tenant_fail 'Cannot read plugin build defaults from deploy/Makefile'
    PLUGIN_BUILD_ARGS=(docker build -f "$dockerfile" --build-arg "NAKAMA_VERSION=${NAKAMA_VERSION:-$version}"
        --target export --output type=local,dest=modules "$context")
}

tenant_plugin_build_command() {
    tenant_plugin_build_args
    printf 'cd %q && DOCKER_BUILDKIT=1' "$DEPLOY_DIR"
    printf ' %q' "${PLUGIN_BUILD_ARGS[@]}"
    printf '\n'
}

# TENANT_PLUGIN_CHECK=skip is only for offline harnesses that stub Docker;
# live starts must validate the actual bind-mounted plugin.
# A provision caller uses warn mode because it never starts containers.
tenant_plugin_check() {
    local mode=${1:-required} severity=ERROR
    [[ $mode != warn ]] || severity=WARNING
    case ${TENANT_PLUGIN_CHECK:-auto} in
        skip) return 0 ;;
        auto) ;;
        *) tenant_fail 'TENANT_PLUGIN_CHECK must be auto or skip' ;;
    esac
    [[ ! -f $DEPLOY_DIR/modules/nakama.so || ! -s $DEPLOY_DIR/modules/nakama.so ]] || return 0
    {
        printf '%s: Nakama plugin is missing or empty: %s/modules/nakama.so\n' "$severity" "$DEPLOY_DIR"
        printf 'Build it before starting the tenant (no make required):\n'
        tenant_plugin_build_command
        printf 'Or use tenant.sh start %s --build-plugin --apply.\n' "$TENANT_ID"
    } >&2
    [[ $mode == warn ]]
}

tenant_plugin_build() {
    printf 'Plugin build:\n'
    tenant_plugin_build_command
    [[ $APPLY == 1 ]] || return 0
    (cd -- "$DEPLOY_DIR" && DOCKER_BUILDKIT=1 "${PLUGIN_BUILD_ARGS[@]}") || tenant_fail 'Nakama plugin build failed; no containers started'
}

# Tier selection is explicit: the development override is never loaded.
TENANT_GAMESERVER_SERVICES=(gameserver-dotnet)
TENANT_GAMESTATE_CONNECTION_LIMIT=20
TENANT_GAMESTATE_RESERVED_CONNECTIONS=4

tenant_tier_apply() {
    local tier=$1
    case "$tier" in starter|standard) ;; *) tenant_fail "Unknown tenant tier: $tier" ;; esac
    TENANT_TIER=$tier
    PORT_KEYS=(GATEWAY_CONTAINER_PORT GATEWAY_METRICS_PORT GAMESERVER_CONTAINER_PORT GAMESERVER_METRICS_PORT POSTGRES_PORT POSTGRES_GAME_PORT REDIS_PORT NAKAMA_GRPC_PORT NAKAMA_HTTP_PORT NAKAMA_CONSOLE_PORT NAKAMA_METRICS_PORT GRAFANA_PORT PROMETHEUS_PORT OTLP_GRPC_PORT OTLP_HTTP_PORT LOKI_PORT MINIO_PORT MINIO_CONSOLE_PORT)
    PORT_LABELS=(gateway gateway-metrics gameserver gameserver-metrics postgres postgres-game redis nakama-grpc nakama-http nakama-console nakama-metrics grafana prometheus otlp-grpc otlp-http loki minio minio-console)
    TENANT_GAMESERVER_SERVICES=(gameserver-dotnet)
    TENANT_MAP_IDS=(map_01)
    TENANT_ENDPOINT_INDICES=(0 2 8)
    TENANT_ENDPOINT_PROTOCOLS=(tcp udp tcp)
    TENANT_ENDPOINT_LABELS=(gateway_tcp game_udp nakama_http)
    if [[ $tier == standard ]]; then
        PORT_KEYS+=(GAMESERVER_MAP02_CONTAINER_PORT GAMESERVER_MAP02_METRICS_PORT)
        PORT_LABELS+=(gameserver-map02 gameserver-map02-metrics)
        TENANT_GAMESERVER_SERVICES+=(gameserver-dotnet-map02)
        TENANT_MAP_IDS+=(map_02)
        TENANT_ENDPOINT_INDICES+=(18)
        TENANT_ENDPOINT_PROTOCOLS+=(udp)
        TENANT_ENDPOINT_LABELS+=(game_udp_map02)
    fi
}

tenant_fixed_reserved_ports() {
    printf '%s\n' 6432 6433 7379 8349 8350 8351 9500 9000 9300 9502 9501 4100 8000 9002 9101 9103 {7000..7100}
}

# Print every host port that something else holds on this host right now, one
# per line: host ports published by running containers whose compose project is
# not $1, plus TCP and UDP listeners reported by `ss -ltun` (when ss exists).
# Registries only know their own tree; two tenant trees on one Docker host see
# each other only here. Ports published by containers of project $1 never count:
# they are the tenant's own, and their docker-proxy listeners are excluded from
# the ss list too. Parsing matches preflight-isolation.sh check 3, which stays
# the authority: the HOST port is the tail after the last colon. Every docker
# call reads </dev/null, because the CLI reads stdin and would eat loop input.
# Returns 1 when Docker is unavailable or `docker ps` fails; callers fail closed.
tenant_live_ports() {
    local own=$1 names name line port owner addr
    local -a published=()
    local -A own_ports=() foreign=()
    command -v docker > /dev/null 2>&1 || return 1
    names=$(docker ps --format '{{.Names}}' < /dev/null 2> /dev/null) || return 1
    while IFS= read -r name; do
        name=${name%$'\r'}
        [[ -n $name ]] || continue
        published=()
        while IFS= read -r line; do
            port=${line##*:}
            port=${port%$'\r'}
            if [[ $port =~ ^[0-9]+$ ]]; then published+=("$((10#$port))"); fi
        done < <(docker port "$name" < /dev/null 2> /dev/null || true)
        (( ${#published[@]} )) || continue
        # A container we cannot attribute is foreign: never assume it is ours.
        owner=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' "$name" < /dev/null 2> /dev/null) || owner=''
        owner=${owner%$'\r'}
        for port in "${published[@]}"; do
            if [[ -n $own && $owner == "$own" ]]; then own_ports[$port]=1; else foreign[$port]=1; fi
        done
    done <<< "$names"
    if command -v ss > /dev/null 2>&1; then
        while IFS= read -r addr; do
            port=${addr##*[:.]}
            port=${port%$'\r'}
            [[ $port =~ ^[0-9]+$ ]] || continue
            port=$((10#$port))
            [[ -n ${own_ports[$port]:-} ]] || foreign[$port]=1
        done < <(ss -ltun 2> /dev/null < /dev/null | awk '{print $5}' || true)
    fi
    for port in "${!foreign[@]}"; do printf '%s\n' "$port"; done
}

# Backup/restore use POSTGRES_GAME_USER (admin); startup migrations share the
# game server pool. Keep four connections of conservative operator headroom.
tenant_db_budget_check() {
    local servers=$1 pool=$2 concurrency=$3
    [[ $servers =~ ^[1-9][0-9]?$ && $pool =~ ^[1-9][0-9]?$ && $concurrency =~ ^[1-9][0-9]?$ ]] ||
        tenant_fail 'Invalid gamestate connection budget: servers, pool and concurrency must be positive integers'
    (( concurrency <= pool && servers * pool + TENANT_GAMESTATE_RESERVED_CONNECTIONS <= TENANT_GAMESTATE_CONNECTION_LIMIT )) ||
        tenant_fail "Gamestate connection budget exceeded or invalid save concurrency: $servers x $pool + $TENANT_GAMESTATE_RESERVED_CONNECTIONS reserved must be <= $TENANT_GAMESTATE_CONNECTION_LIMIT; concurrency $concurrency must be <= pool"
}
TENANT_DEFAULT_GAMESERVER_IMAGE=rpg-mmo/gameserver-dotnet:dev
TENANT_HISTORY_HEADER=$'time\ttenant\tfrom_image\tto_image\tresult\treason'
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
    # Legacy tenant env files have no TENANT_ID; compose still needs the identity.
    export TENANT_ID
    DEPLOY_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
    STATE_DIR=$(realpath -m -- "${TENANT_STATE_DIR:-$DEPLOY_DIR/tenant/state}")
    WATCH_DIR=${TENANT_WATCH_DIR:-$DEPLOY_DIR/tenant/watch}
    REGISTRY=$STATE_DIR/tenants.tsv
    ENV_FILE=$STATE_DIR/env/$TENANT_ID.env
    RETIRED_ENV_FILE=$STATE_DIR/retired/$TENANT_ID.env
    RETIRED_PRUNED_FILE=$STATE_DIR/retired/$TENANT_ID.env.pruned
    TLS_CERT_DIR=$STATE_DIR/tls/$TENANT_ID
    RETIRED_TLS_DIR=$STATE_DIR/retired/$TENANT_ID.tls
    HISTORY_FILE=$STATE_DIR/history/$TENANT_ID.tsv
    EXAMPLE=${TENANT_ENV_EXAMPLE:-$DEPLOY_DIR/.env.example}
    ENVIRONMENTS=${TENANT_ENVIRONMENTS_TSV:-$DEPLOY_DIR/environments.tsv}
    ENVIRONMENT=tenant-$TENANT_ID
    PROJECT=rpg-t-$TENANT_ID
    PREFIX=rpgt-$TENANT_ID
    TENANT_DIR=$(realpath -m -- "${TENANT_DEPLOY_ROOT:-/opt/rpg-mmo-tenants}/$TENANT_ID")
    [[ $TENANT_DIR != *$'\t'* && $TENANT_DIR != *$'\n'* ]] || tenant_fail 'Deploy root cannot contain tabs or newlines'
    [[ -r $ENVIRONMENTS ]] || tenant_fail "Cannot read environment registry: $ENVIRONMENTS"
    case ${TENANT_PREFLIGHT:-auto} in auto|skip) ;; *) tenant_fail 'TENANT_PREFLIGHT must be auto or skip' ;; esac
    tenant_tier_apply starter
    HEADER=$'environment\tdeploy_dir\tcompose_project\tname_prefix\tports'
    TEMP_ENV='' TEMP_REGISTRY='' TEMP_TLS_DIR='' TEMP_WATCH='' LOCKED=0
    TENANT_CLEANUP_PID=${BASHPID:-$$}
    trap tenant_cleanup EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
}

tenant_cleanup() {
    # A Compose/config subshell must never remove its caller's runtime key or
    # temporary files if Bash propagates an EXIT trap into that subshell.
    [[ ${BASHPID:-$$} == "${TENANT_CLEANUP_PID:-${BASHPID:-$$}}" ]] || return 0
    [[ -z $TEMP_ENV ]] || rm -f -- "$TEMP_ENV"
    [[ -z $TEMP_REGISTRY ]] || rm -f -- "$TEMP_REGISTRY"
    [[ -z $TEMP_WATCH ]] || rm -f -- "$TEMP_WATCH"
    if [[ -n $TEMP_TLS_DIR ]]; then
        rm -f -- "$TEMP_TLS_DIR/tls.crt" "$TEMP_TLS_DIR/tls.key" "$TEMP_TLS_DIR/tls.key.age"
        rmdir -- "$TEMP_TLS_DIR" 2>/dev/null || true
    fi
    tenant_secrets_cleanup 2>/dev/null || true
    # Release only a lock this process itself holds: never a lock another
    # process took over, and never from a forked subshell that inherited the trap.
    if [[ $LOCKED == 1 && ${BASHPID:-$$} == "$$" ]] && tenant_lock_held; then
        rm -f -- "$STATE_DIR/.lock/pid"
        rmdir -- "$STATE_DIR/.lock" 2> /dev/null || true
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
    tenant_lock_held || tenant_fail "State lock lost while holding it (expected pid $$ in $STATE_DIR/.lock/pid); nothing published"
}

tenant_lock() {
    [[ $APPLY == 1 ]] || return 0
    local timeout=${TENANT_LOCK_TIMEOUT:-30} waits=0
    [[ $timeout =~ ^[0-9]+$ ]] || tenant_fail 'TENANT_LOCK_TIMEOUT must be an integer >= 0'
    timeout=$((10#$timeout))
    umask 077
    mkdir -p -- "$STATE_DIR"
    # mkdir alone is not a safe lock: uutils coreutils mkdir (the default on newer
    # Ubuntu, e.g. GitHub runners) reports success when a concurrent mkdir of the same
    # directory wins the race, so two processes could both "create" .lock. Ownership is
    # therefore claimed by creating .lock/pid exclusively (noclobber opens with O_EXCL):
    # exactly one process can succeed, the others keep waiting.
    while ! { mkdir -- "$STATE_DIR/.lock" 2>/dev/null && (set -o noclobber; printf '%s\n' "$$" > "$STATE_DIR/.lock/pid") 2>/dev/null; }; do
        if (( waits >= timeout * 5 )); then
            tenant_fail 'State is locked by another operation; retry after it finishes (inspect a stale .lock manually)'
        fi
        sleep 0.2
        waits=$((waits+1))
    done
    LOCKED=1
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

# Anonymous volumes have no Compose project label. Record their ownership while
# the project containers still exist; never try to infer ownership from a global
# volume listing after teardown. Keep the ledger after retirement for purge.
tenant_anon_volumes_list() {
    local id=$1 volume file
    [[ $id =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ && $id != *--* ]] || return 1
    file=$STATE_DIR/volumes/$id.anonymous
    [[ -f $file ]] || return 0
    while IFS= read -r volume || [[ -n $volume ]]; do
        [[ $volume =~ ^[0-9a-f]{64}$ ]] || { printf 'tenant: Invalid anonymous volume ledger: %s\n' "$file" >&2; return 1; }
        printf '%s\n' "$volume"
    done < "$file"
}

tenant_anon_volume_label() {
    docker volume inspect --format '{{range $key, $value := .Labels}}{{if eq $key "com.docker.volume.anonymous"}}anonymous{{end}}{{end}}|{{with index .Labels "com.docker.compose.project"}}{{.}}{{end}}' "$1"
}

# Called under the state lock, before down (and before/after up). A failed
# snapshot must prevent down, otherwise anonymous volume ownership is lost.
tenant_anon_volumes_record() {
    local id=$1 project=$2 containers container mounts owner volume label existing tmp
    local -a volumes=()
    [[ $project == "rpg-t-$id" ]] || return 1
    existing=$(tenant_anon_volumes_list "$id") || return 1
    containers=$(docker ps -a --filter "label=com.docker.compose.project=$project" --format '{{.Names}}') || return 1
    while IFS= read -r container; do
        [[ -n $container ]] || continue
        mounts=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}{{println}}{{range .Mounts}}{{if eq .Type "volume"}}{{println .Name}}{{end}}{{end}}' "$container") || return 1
        owner=${mounts%%$'\n'*}
        [[ $owner == "$project" ]] || return 1
        while IFS= read -r volume; do
            # Docker-generated anonymous names are 64 hex digits. Named mounts
            # are excluded by both this check and the anonymous-label check.
            [[ $volume =~ ^[0-9a-f]{64}$ ]] || continue
            label=$(tenant_anon_volume_label "$volume") || return 1
            [[ $label == 'anonymous|' ]] || continue
            volumes+=("$volume")
        done <<< "${mounts#*$'\n'}"
    done <<< "$containers"
    ((${#volumes[@]})) || return 0
    (umask 077 && mkdir -p -- "$STATE_DIR/volumes") || return 1
    tmp=$(umask 077 && mktemp "$STATE_DIR/volumes/.anonymous.XXXXXX") || return 1
    if ! { { [[ -z $existing ]] || printf '%s\n' "$existing"; printf '%s\n' "${volumes[@]}"; } |
        LC_ALL=C sort -u > "$tmp" && chmod 600 "$tmp" && mv -- "$tmp" "$STATE_DIR/volumes/$id.anonymous"; }; then
        rm -f -- "$tmp"
        return 1
    fi
}

# Works without a registry row. Dry runs read only the ledger, without Docker.
# Failed removals (notably in-use mounts during --force) must not prevent state
# retirement. Keep only unresolved entries for a subsequent cleanup/purge retry.
tenant_anon_volumes_remove() {
    local id=$1 volumes volume label file tmp
    local -a remaining=()
    volumes=$(tenant_anon_volumes_list "$id") || return 1
    while IFS= read -r volume; do
        [[ -n $volume ]] || continue
        printf 'Remove recorded anonymous volume: %s\n' "$volume"
        [[ $APPLY == 1 ]] || continue
        if ! label=$(LC_ALL=C tenant_anon_volume_label "$volume" 2>&1); then
            # Docker's explicit not-found response proves the ledger entry is
            # stale. Daemon/permission/transport failures do not prove absence.
            if [[ $label == *'No such volume:'* || $label == *'no such volume:'* || $label == *': no such volume' ]]; then continue; fi
            printf 'WARNING: cannot inspect recorded anonymous volume %s; retained ledger entry for retry.\n' "$volume" >&2
            remaining+=("$volume")
            continue
        fi
        if [[ $label != 'anonymous|' ]]; then
            printf 'WARNING: recorded volume %s no longer has anonymous-only labels; leaving it untouched.\n' "$volume" >&2
            remaining+=("$volume")
            continue
        fi
        if ! docker volume rm -- "$volume"; then
            printf 'WARNING: cannot remove recorded anonymous volume %s (possibly in use); retained ledger entry for retry.\n' "$volume" >&2
            remaining+=("$volume")
        fi
    done <<< "$volumes"
    [[ $APPLY == 1 && -n $volumes ]] || return 0
    file=$STATE_DIR/volumes/$id.anonymous
    if ((${#remaining[@]} == 0)); then
        rm -f -- "$file" || return 1
        return 0
    fi
    tmp=$(umask 077 && mktemp "$STATE_DIR/volumes/.anonymous.XXXXXX") || return 1
    if ! { printf '%s\n' "${remaining[@]}" > "$tmp" && chmod 600 "$tmp" && mv -- "$tmp" "$file"; }; then
        rm -f -- "$tmp"
        return 1
    fi
}

# COMPOSE_ARGS is an array suitable for both execution and shell-safe printing.
tenant_compose_args() {
    local relative tls=${TENANT_TLS:-0} tls_dir=''
    relative=$(realpath -m --relative-to="$DEPLOY_DIR" -- "$ENV_FILE")
    # The persisted env file decides for every lifecycle verb. Provision has no
    # env file yet during a dry run, so it supplies its planned TLS decision.
    if [[ -f $ENV_FILE ]]; then
        tls=0
        tls_dir=$(tenant_env_get "$ENV_FILE" TLS_DIR) || true
        [[ -z $tls_dir ]] || tls=1
    fi
    COMPOSE_ARGS=(docker compose -p "$PROJECT" -f docker-compose.yml)
    if [[ $tls == 1 ]]; then
        COMPOSE_ARGS+=(-f docker-compose.tls.yml -f "$DEPLOY_DIR/tenant/compose.runtime-tls.yml")
    fi
    export TENANT_RUNTIME_SECRETS_DIR=${TENANT_RUNTIME_DIR:-/dev/shm/rpg-mmo-tenants}/$TENANT_ID/secrets
    COMPOSE_ARGS+=(-f "$DEPLOY_DIR/tenant/compose.logs.yml")
    COMPOSE_ARGS+=(-f "$DEPLOY_DIR/tenant/compose.runtime-secrets.yml")
    if [[ $TENANT_TIER == standard ]]; then
        COMPOSE_ARGS+=(-f "$DEPLOY_DIR/tenant/compose.map02.yml")
        if [[ $tls == 1 ]]; then COMPOSE_ARGS+=(-f "$DEPLOY_DIR/tenant/compose.map02-tls.yml"); fi
    fi
    COMPOSE_ARGS+=(--env-file "$relative" --profile realtime "$@")
}

# Public certificate metadata only; neither status nor provisioning reads the key.
tenant_tls_fingerprint() {
    local fingerprint
    fingerprint=$(openssl x509 -in "$1" -noout -fingerprint -sha256) || return 1
    printf '%s' "${fingerprint#*=}"
}

tenant_commands() {
    local -a action=()
    # Preserve the original action-string interface as well as separate arguments.
    if [[ $# == 1 ]]; then read -r -a action <<< "$1"; else action=("$@"); fi
    tenant_compose_args "${action[@]}"
    printf 'Run from backend/deploy:\n'
    # compose.logs.yml requires TENANT_ID; env files written before tenant logs
    # do not carry it, so the printed commands export it for copy-paste use.
    printf 'export TENANT_ID=%q\n' "$TENANT_ID"
    case ${action[0]:-} in
        up|create|run|restart) printf 'export TENANT_RUNTIME_SECRETS_DIR=%q\n' "$TENANT_RUNTIME_SECRETS_DIR" ;;
    esac
    printf '%q' "${COMPOSE_ARGS[0]}"
    printf ' %q' "${COMPOSE_ARGS[@]:1}"
    printf '\n'
}

tenant_preflight() {
    if [[ ${TENANT_PREFLIGHT:-auto} == skip ]]; then
        printf 'Isolation preflight: skipped (TENANT_PREFLIGHT=skip)\n'
        return
    fi
    (tenant_compose_environment
    DEPLOY_ENVIRONMENT=$ENVIRONMENT RPG_DEPLOY_DIR=$TENANT_DIR \
        COMPOSE_PROJECT_NAME=$PROJECT COMPOSE_NAME_PREFIX=$PREFIX \
        ISOLATION_PORTS=$ISOLATION_PORTS bash "$DEPLOY_DIR/preflight-isolation.sh") || tenant_fail 'Isolation preflight failed; nothing written or started'
}

# Load one registry row into ENVIRONMENT, TENANT_DIR, PROJECT, PREFIX, PORTS, ROW_PORTS.
load_row() {
    local row=$1 port stored_tier
    IFS=$'\t' read -r ENVIRONMENT TENANT_DIR PROJECT PREFIX PORTS <<< "$row"
    TENANT_ID=${ENVIRONMENT#tenant-}
    ENV_FILE=$STATE_DIR/env/$TENANT_ID.env
    RETIRED_ENV_FILE=$STATE_DIR/retired/$TENANT_ID.env
    TLS_CERT_DIR=$STATE_DIR/tls/$TENANT_ID
    RETIRED_TLS_DIR=$STATE_DIR/retired/$TENANT_ID.tls
    HISTORY_FILE=$STATE_DIR/history/$TENANT_ID.tsv
    IFS=, read -r -a ROW_PORTS <<< "$PORTS"
    case ${#ROW_PORTS[@]} in
        18) tenant_tier_apply starter ;;
        20) tenant_tier_apply standard ;;
        *) tenant_fail 'Malformed tenant port block' ;;
    esac
    if [[ -f $ENV_FILE ]]; then
        stored_tier=$(tenant_env_get "$ENV_FILE" TENANT_TIER) || stored_tier=starter
        [[ $stored_tier == "$TENANT_TIER" ]] || tenant_fail "Tenant tier mismatch: registry $TENANT_TIER, env $stored_tier"
    fi
    for port in "${ROW_PORTS[@]}"; do
        [[ $port =~ ^[0-9]{1,5}$ ]] || tenant_fail 'Malformed tenant port block'
        ((10#$port > 0 && 10#$port <= 65535)) || tenant_fail 'Malformed tenant port block'
    done
}

require_row() {
    local row
    row=$(tenant_row "$TENANT_ID") || tenant_fail 'Tenant is not registered'
    load_row "$row"
    [[ -f $ENV_FILE && -r $ENV_FILE ]] || tenant_fail "Cannot read tenant env file: $ENV_FILE"
}

# Public, port-only handoff to the host watcher. Keep this independent of state.
tenant_watch_contents() {
    printf 'gameserver %s /status\ngateway %s /metrics\nnakama %s /metrics\n' \
        "${ROW_PORTS[3]}" "${ROW_PORTS[1]}" "${ROW_PORTS[10]}"
    if [[ ${#ROW_PORTS[@]} == 20 ]]; then
        printf 'gameserver-map02 %s /status\n' "${ROW_PORTS[19]}"
    fi
}

# Convert the port-only registry to Prometheus file_sd JSON.  Keep this pure
# bash so the tenant lifecycle has no jq/python runtime dependency.
tenant_watch_file_sd() {
    local tenant=${1:-} project=${2:-} service port path extra first=1 mapped
    [[ $tenant =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ ]] || tenant_fail 'Invalid tenant id for watch targets'
    [[ $project == "rpg-t-$tenant" ]] || tenant_fail 'Watch compose project does not match tenant id'
    printf '[\n'
    while IFS=' ' read -r service port path extra || [[ -n ${service:-} ]]; do
        [[ -n ${service:-} ]] || continue
        [[ -n ${port:-} && -n ${path:-} && -z ${extra:-} ]] || tenant_fail 'Malformed watch target line'
        case "$service" in
            gameserver|gameserver-map02|gateway|nakama) ;;
            *) tenant_fail "Unknown watch service: $service" ;;
        esac
        [[ $port =~ ^[0-9]{1,5}$ ]] && ((10#$port >= 1 && 10#$port <= 65535)) || tenant_fail 'Malformed watch target port'
        [[ $path == /metrics || $path == /status ]] || tenant_fail 'Malformed watch target path'
        mapped=$service
        [[ $service == gameserver-map02 ]] && mapped=gameserver
        (( first )) || printf ',\n'
        first=0
        printf '  {"targets":["127.0.0.1:%s"],"labels":{"tenant":"%s","stack":"rpg-t-%s","service":"%s","__metrics_path__":"/metrics"}}' \
            "$port" "$tenant" "$tenant" "$mapped"
    done
    printf '\n]\n'
}

tenant_watch_register() {
    local file=$WATCH_DIR/$TENANT_ID.targets json_file=$WATCH_DIR/$TENANT_ID.json
    printf 'Watch target file: %s\n' "$file"
    printf 'Watch file_sd file: %s\n' "$json_file"
    tenant_watch_contents
    [[ $APPLY == 1 ]] || return 0
    WATCH_ERROR=''
    if [[ ! -d $WATCH_DIR ]]; then
        (umask 022 && mkdir -p -m 755 -- "$WATCH_DIR") || {
            WATCH_ERROR="cannot create directory $WATCH_DIR"; return 1;
        }
    fi
    TEMP_WATCH=$(mktemp "$WATCH_DIR/.tenant-watch.XXXXXX") || {
        WATCH_ERROR="cannot create temporary file for $file"; return 1;
    }
    if ! tenant_watch_contents > "$TEMP_WATCH"; then
        WATCH_ERROR="cannot write $file"; return 1
    fi
    if ! chmod 644 "$TEMP_WATCH"; then
        WATCH_ERROR="cannot set permissions for $file"; return 1
    fi
    if ! mv -- "$TEMP_WATCH" "$file"; then
        WATCH_ERROR="cannot publish $file"; return 1
    fi
    TEMP_WATCH=''
    TEMP_WATCH=$(mktemp "$WATCH_DIR/.tenant-watch.XXXXXX") || {
        WATCH_ERROR="cannot create temporary file for $json_file"; return 1
    }
    if ! (tenant_watch_file_sd "$TENANT_ID" "$PROJECT" < "$file") > "$TEMP_WATCH"; then
        WATCH_ERROR="cannot write $json_file"; return 1
    fi
    if ! chmod 644 "$TEMP_WATCH" || ! mv -- "$TEMP_WATCH" "$json_file"; then
        WATCH_ERROR="cannot publish $json_file"; return 1
    fi
    TEMP_WATCH=''
}

tenant_watch_unregister() {
    local file=$WATCH_DIR/$TENANT_ID.targets json_file=$WATCH_DIR/$TENANT_ID.json
    printf 'Remove watch target file: %s\n' "$file"
    printf 'Remove watch file_sd file: %s\n' "$json_file"
    [[ $APPLY == 1 ]] || return 0
    rm -f -- "$file" "$json_file" || tenant_fail "Cannot remove tenant watch files: $file"
}

# Print the value of the last active KEY=value line of an env file (never sourced).
# Returns 1 when the key has no active assignment.
tenant_env_get() {
    local file=$1 key=$2 line found=1 value=''
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)=(.*)$ && ${BASH_REMATCH[1]} == "$key" ]]; then
            value=${BASH_REMATCH[2]}
            found=0
        fi
    done < "$file"
    printf '%s' "$value"
    return "$found"
}

# Rewrite one key of an env file atomically (temp file in the same directory, mode
# 600, then mv). set: replace the last active KEY= line or append one. unset: drop
# the last active KEY= line. Every other line is kept byte for byte.
tenant_env_rewrite() {
    local file=$1 key=$2 mode=$3 value=${4:-} line i last=-1 plain tmp
    local -a lines=()
    while IFS= read -r line || [[ -n $line ]]; do lines+=("$line"); done < "$file"
    for ((i=0; i<${#lines[@]}; i++)); do
        plain=${lines[i]%$'\r'}
        if [[ $plain =~ ^[[:space:]]*([A-Z0-9_]+)= && ${BASH_REMATCH[1]} == "$key" ]]; then last=$i; fi
    done
    tmp=$(umask 077 && mktemp "$(dirname -- "$file")/.tenant.XXXXXX") || return 1
    TEMP_ENV=$tmp
    {
        for ((i=0; i<${#lines[@]}; i++)); do
            if ((i == last)); then
                if [[ $mode == set ]]; then printf '%s=%s\n' "$key" "$value"; fi
                continue
            fi
            printf '%s\n' "${lines[i]}"
        done
        if [[ $mode == set && $last == -1 ]]; then printf '%s=%s\n' "$key" "$value"; fi
    } > "$tmp" || { rm -f -- "$tmp"; TEMP_ENV=''; return 1; }
    if ! { chmod 600 "$tmp" && mv -- "$tmp" "$file"; }; then rm -f -- "$tmp"; TEMP_ENV=''; return 1; fi
    TEMP_ENV=''
}

# Release history: one TSV file per tenant, kept after deprovision.
tenant_history_clean() {
    local value=$1
    value=${value//$'\t'/ }
    value=${value//$'\n'/ }
    value=${value//$'\r'/ }
    printf '%s' "$value"
}

# tenant_history_append FROM TO RESULT REASON (call while holding the state lock).
tenant_history_append() {
    local from to result reason
    from=$(tenant_history_clean "$1") to=$(tenant_history_clean "$2")
    result=$(tenant_history_clean "$3") reason=$(tenant_history_clean "$4")
    (umask 077 && mkdir -p -- "$(dirname -- "$HISTORY_FILE")") || return 1
    if [[ ! -s $HISTORY_FILE ]]; then
        (umask 077 && printf '%s\n' "$TENANT_HISTORY_HEADER" > "$HISTORY_FILE") || return 1
    fi
    printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$TENANT_ID" "$from" "$to" "$result" "$reason" >> "$HISTORY_FILE" || return 1
    chmod 600 "$HISTORY_FILE" 2> /dev/null || true
}

# tenant_history_live_images FILE N: the last N distinct images of live deploys, newest first.
tenant_history_live_images() {
    local file=$1 keep=$2
    [[ -f $file ]] || return 0
    awk -F '\t' -v n="$keep" 'NR > 1 { sub(/\r$/, ""); if ($5 == "live" && $4 != "") rows[++c] = $4 }
        END { for (i = c; i >= 1 && k < n; i--) if (!(rows[i] in seen)) { seen[rows[i]] = 1; print rows[i]; k++ } }' "$file"
}

# Port guards never honour TENANT_PREFLIGHT=skip: a tenant is a shared stack.
tenant_internal_ports() {
    local mode=$1
    # Keep the caller's prepared action (for example up -d) intact.
    (tenant_compose_environment
        if [[ -n ${TENANT_RUNTIME_TLS_DIR:-} ]]; then export TLS_DIR=$TENANT_RUNTIME_TLS_DIR; fi
        if [[ -n ${TENANT_RUNTIME_SECRETS_DIR:-} ]]; then export TENANT_RUNTIME_SECRETS_DIR; fi
        tenant_compose_args && cd -- "$DEPLOY_DIR" && source ./internal-ports.sh &&
        DEPLOY_ENVIRONMENT=$ENVIRONMENT internal_ports_check "$mode" "${COMPOSE_ARGS[@]}")
}
