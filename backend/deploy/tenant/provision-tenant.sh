#!/usr/bin/env bash
# Plan an isolated tenant; --apply writes local state, never starts containers.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
REUSE_SECRETS=0
ARGS=()
for arg in "$@"; do
    if [[ $arg == --reuse-secrets ]]; then REUSE_SECRETS=1; else ARGS+=("$arg"); fi
done
tenant_init "${ARGS[@]}"
[[ -r $EXAMPLE ]] || tenant_fail "Cannot read env template: $EXAMPLE"
case ${TENANT_VOLUME_CHECK:-auto} in auto|skip) ;; *) tenant_fail 'TENANT_VOLUME_CHECK must be auto or skip' ;; esac
# Resolve limits before locking or creating state. The final template assignment wins.
declare -A LIMITS=()
while IFS= read -r line || [[ -n $line ]]; do
    line=${line%$'\r'}
    if [[ $line =~ ^[[:space:]]*#?[[:space:]]*([A-Z0-9_]+_(CPU|MEM)_LIMIT)=(.*)$ ]]; then
        LIMITS[${BASH_REMATCH[1]}]=${BASH_REMATCH[3]}
    fi
done < "$EXAMPLE"
[[ ${#LIMITS[@]} != 0 ]] || tenant_fail 'Env template has no resource limit keys'
mapfile -t LIMIT_KEYS < <(printf '%s\n' "${!LIMITS[@]}" | LC_ALL=C sort)
for key in "${LIMIT_KEYS[@]}"; do
    [[ -n ${LIMITS[$key]} ]] || tenant_fail "Empty resource limit: $key"
done
tenant_lock
declare -A RESERVED=() VALUES=() SEEN_SECRETS=() DEFAULT_SECRETS=() STORED_VALUES=()
for key in "${LIMIT_KEYS[@]}"; do VALUES[$key]=${LIMITS[$key]}; done
tenant_read_registry "$ENVIRONMENTS"
tenant_read_registry "$REGISTRY" 1
ROW=$(tenant_row "$TENANT_ID") || ROW=''
EXISTING=()
[[ -z $ROW ]] || EXISTING+=('registry row')
[[ ! -e $ENV_FILE ]] || EXISTING+=("live env file $ENV_FILE")
[[ ! -e $RETIRED_ENV_FILE ]] || EXISTING+=("retired env file $RETIRED_ENV_FILE")
refuse_existing() {
    local description
    printf -v description '%s; ' "${EXISTING[@]}"
    tenant_fail "Tenant has existing state (${description%; }); re-run with --reuse-secrets to reuse stored secrets"
}
if [[ ${#EXISTING[@]} != 0 && $REUSE_SECRETS == 0 ]]; then refuse_existing; fi
if [[ ${TENANT_VOLUME_CHECK:-auto} == skip ]]; then
    printf 'Volume check: skipped (TENANT_VOLUME_CHECK=skip)\n'
elif VOLUMES=$(docker volume ls -q --filter "label=com.docker.compose.project=$PROJECT" 2>/dev/null); then
    [[ -z $VOLUMES ]] || EXISTING+=("Docker volumes for $PROJECT")
elif [[ $APPLY == 1 ]]; then
    tenant_fail 'Cannot check existing Docker volumes: docker volume ls failed or Docker is unavailable (TENANT_VOLUME_CHECK=skip explicitly bypasses this check)'
else
    printf 'WARNING: Cannot check existing Docker volumes: docker volume ls failed or Docker is unavailable.\n' >&2
fi
if [[ ${#EXISTING[@]} != 0 && $REUSE_SECRETS == 0 ]]; then refuse_existing; fi
STORED_ENV=''
if [[ $REUSE_SECRETS == 1 ]]; then
    [[ ${#EXISTING[@]} != 0 ]] || tenant_fail 'There is nothing to reuse for this tenant'
    if [[ -f $ENV_FILE ]]; then
        STORED_ENV=$ENV_FILE
    elif [[ -f $RETIRED_ENV_FILE ]]; then
        STORED_ENV=$RETIRED_ENV_FILE
    else
        tenant_fail 'Cannot reuse secrets without a stored env file; restore the env file or purge the old volumes manually'
    fi
    [[ -r $STORED_ENV ]] || tenant_fail 'Cannot read stored tenant env file'
    # Never source an env file as shell code. The last active assignment wins.
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)=(.*)$ ]]; then
            STORED_VALUES[${BASH_REMATCH[1]}]=${BASH_REMATCH[2]}
        fi
    done < "$STORED_ENV"
fi
for port in 6432 6433 7379 8349 8350 8351 9500 9000 9300 9502 9501 4100 8000 9002 9101 9103 {7000..7100}; do RESERVED[$port]=1; done
# A stored block must follow the allocator's scheme and be free in its entirety.
tenant_block_free() {
    local first port i=0
    [[ $# == ${#PORT_KEYS[@]} && $1 =~ ^[0-9]{5}$ ]] || return 1
    first=$((10#$1))
    (( first >= 20000 && first <= 29900 && (first-20000)%100 == 0 )) || return 1
    for port in "$@"; do
        [[ $port =~ ^[0-9]{5}$ ]] || return 1
        (( 10#$port == first+i )) || return 1
        [[ -z ${RESERVED[$((10#$port))]:-} ]] || return 1
        i=$((i+1))
    done
}
base=-1
if [[ -n $ROW ]]; then
    IFS=, read -r -a candidate_ports <<< "${ROW##*$'\t'}"
    tenant_block_free "${candidate_ports[@]}" || tenant_fail 'Registered tenant port block is malformed or conflicts with another reserved block'
    base=$((10#${candidate_ports[0]}))
elif [[ $REUSE_SECRETS == 1 ]]; then
    candidate_ports=()
    for key in "${PORT_KEYS[@]}"; do candidate_ports+=("${STORED_VALUES[$key]:-}"); done
    if tenant_block_free "${candidate_ports[@]}"; then base=$((10#${candidate_ports[0]})); fi
fi
if [[ $base == -1 ]]; then
    for ((n=0; n<100; n++)); do
        candidate_ports=()
        for ((i=0; i<18; i++)); do candidate_ports+=("$((20000+100*n+i))"); done
        if tenant_block_free "${candidate_ports[@]}"; then base=$((20000+100*n)); break; fi
    done
fi
[[ $base != -1 ]] || tenant_fail 'No free tenant port block'
SLOT=$(((base-20000)/100))
PORTS='' ISOLATION_PORTS=''
for ((i=0; i<18; i++)); do
    port=$((base+i))
    VALUES[${PORT_KEYS[$i]}]=$port
    PORTS+=${PORTS:+,}$port
    ISOLATION_PORTS+=${ISOLATION_PORTS:+ }${PORT_LABELS[$i]}:$port
done
VALUES[COMPOSE_PROJECT_NAME]=$PROJECT
VALUES[COMPOSE_NAME_PREFIX]=$PREFIX
VALUES[DEPLOY_ENVIRONMENT]=$ENVIRONMENT
VALUES[GAMESERVER_PUBLIC_ADDR]=:$((base+2))
SECRET_KEYS=(POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY)
# Discover MinIO credentials even when commented out; ports/bucket are not credentials.
while IFS= read -r key; do
    [[ -z $key ]] || SECRET_KEYS+=("$key")
done < <(sed -nE 's/^[[:space:]]*#?[[:space:]]*(MINIO_[A-Z0-9_]*(USER|PASSWORD|ACCESS_KEY|SECRET_KEY|TOKEN|CREDENTIALS?))=.*/\1/p' "$EXAMPLE" | sort -u)
for key in "${SECRET_KEYS[@]}"; do SEEN_SECRETS[$key]=1; done
# Record all template defaults, then forbid reusing any of them for any key.
while IFS= read -r line || [[ -n $line ]]; do
    line=${line%$'\r'}
    if [[ $line =~ ^[[:space:]]*#?[[:space:]]*([A-Z0-9_]+)=(.*)$ ]]; then
        key=${BASH_REMATCH[1]} value=${BASH_REMATCH[2]}
        if [[ -n ${SEEN_SECRETS[$key]:-} && -n $value ]]; then DEFAULT_SECRETS[$value]=1; fi
    fi
done < "$EXAMPLE"
SEEN_SECRETS=()
for key in "${SECRET_KEYS[@]}"; do
    if [[ $REUSE_SECRETS == 1 ]]; then
        [[ -n ${STORED_VALUES[$key]:-} ]] || tenant_fail "Stored env file has a missing or empty secret: $key"
        VALUES[$key]=${STORED_VALUES[$key]}
    elif [[ $APPLY == 1 ]]; then
        value=$(openssl rand -hex 32) || tenant_fail 'openssl random generation failed'
        [[ $value =~ ^[0-9a-f]{64}$ && -z ${DEFAULT_SECRETS[$value]:-} && -z ${SEEN_SECRETS[$value]:-} ]] || tenant_fail 'Random secret failed validation'
        SEEN_SECRETS[$value]=1
        VALUES[$key]=$value
    else
        VALUES[$key]='<random>'
    fi
done
# Retain compose interpolation for template-controlled user and database names.
VALUES[GAME_DB_URL]='postgres://${POSTGRES_GAME_APP_USER:-gamestate}:'${VALUES[POSTGRES_GAME_APP_PASSWORD]}"@localhost:$((base+5))/"'${POSTGRES_GAME_DB:-gamestate}?sslmode=disable'
REGISTERED=0
[[ -z $ROW ]] || REGISTERED=1
ROW=$(printf '%s\t%s\t%s\t%s\t%s' "$ENVIRONMENT" "$TENANT_DIR" "$PROJECT" "$PREFIX" "$PORTS")
printf 'Tenant: %s\nEnvironment: %s\nCompose project: %s\nName prefix: %s\nDeploy directory: %s\nSlot: %s\nPorts: %s\nEnv file: %s\nRegistry row: %s\n' "$TENANT_ID" "$ENVIRONMENT" "$PROJECT" "$PREFIX" "$TENANT_DIR" "$SLOT" "$ISOLATION_PORTS" "$ENV_FILE" "$ROW"
if [[ $REUSE_SECRETS == 1 ]]; then
    printf 'Secrets: reused from %s\n' "$(realpath -m --relative-to="$DEPLOY_DIR" -- "$STORED_ENV")"
    SECRET_PLACEHOLDER='<reused>'
else
    printf 'Secrets: generated\n'
    SECRET_PLACEHOLDER='<random>'
fi
for key in "${SECRET_KEYS[@]}"; do printf '%s=%s\n' "$key" "$SECRET_PLACEHOLDER"; done
printf 'Limits:'
for key in "${LIMIT_KEYS[@]}"; do printf ' %s=%s' "$key" "${LIMITS[$key]}"; done
printf '\n'
tenant_preflight
if [[ $APPLY == 1 ]]; then
    mkdir -p -- "$STATE_DIR/env"
    TEMP_ENV=$(mktemp "$STATE_DIR/env/.tenant.XXXXXX")
    declare -A WRITTEN=()
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*#?[[:space:]]*([A-Z0-9_]+)= ]]; then
            key=${BASH_REMATCH[1]}
            if [[ -v VALUES[$key] ]]; then
                # A repeated limit default must produce only one effective key.
                if [[ -v LIMITS[$key] && -n ${WRITTEN[$key]:-} ]]; then continue; fi
                printf '%s=%s\n' "$key" "${VALUES[$key]}"
                WRITTEN[$key]=1
                continue
            fi
        fi
        printf '%s\n' "$line"
    done < "$EXAMPLE" > "$TEMP_ENV"
    for key in "${!VALUES[@]}"; do
        [[ -n ${WRITTEN[$key]:-} ]] || printf '%s=%s\n' "$key" "${VALUES[$key]}" >> "$TEMP_ENV"
    done
    chmod 600 "$TEMP_ENV"
    # Validate the candidate before publishing either env or registry state.
    (ENV_FILE=$TEMP_ENV; tenant_internal_ports config)
    if [[ $REGISTERED == 0 ]]; then
        TEMP_REGISTRY=$(mktemp "$STATE_DIR/.registry.XXXXXX")
        if [[ -f $REGISTRY ]]; then cat -- "$REGISTRY" > "$TEMP_REGISTRY"; else printf '%s\n' "$HEADER" > "$TEMP_REGISTRY"; fi
        printf '%s\n' "$ROW" >> "$TEMP_REGISTRY"
    fi
    tenant_assert_locked
    mv -- "$TEMP_ENV" "$ENV_FILE"
    TEMP_ENV=''
    if [[ $REGISTERED == 0 ]]; then
        mv -- "$TEMP_REGISTRY" "$REGISTRY" || tenant_fail 'Cannot publish tenant registry; env file retained for recovery with --reuse-secrets'
        TEMP_REGISTRY=''
    fi
    rm -f -- "$RETIRED_ENV_FILE"
    printf 'APPLIED: tenant state written; containers unchanged\n'
fi
tenant_commands 'up -d'
if [[ $APPLY == 0 ]]; then printf 'DRY RUN: nothing written (re-run with --apply)\n'; fi
