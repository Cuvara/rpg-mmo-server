#!/usr/bin/env bash
# Plan an isolated tenant; --apply writes local state, never starts containers.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
tenant_init "$@"
[[ -r $EXAMPLE ]] || tenant_fail "Cannot read env template: $EXAMPLE"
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
[[ ! -e $ENV_FILE ]] || tenant_fail 'Tenant env file already exists'
declare -A RESERVED=() VALUES=() SEEN_SECRETS=() DEFAULT_SECRETS=()
for key in "${LIMIT_KEYS[@]}"; do VALUES[$key]=${LIMITS[$key]}; done
tenant_read_registry "$ENVIRONMENTS"
tenant_read_registry "$REGISTRY"
for port in 6432 6433 7379 8349 8350 8351 9500 9000 9300 9502 9501 4100 8000 9002 9101 9103 {7000..7100}; do RESERVED[$port]=1; done
SLOT=-1
for ((n=0; n<100; n++)); do
    base=$((20000 + 100*n))
    free=1
    for ((i=0; i<18; i++)); do
        [[ -z ${RESERVED[$((base+i))]:-} ]] || free=0
    done
    if [[ $free == 1 ]]; then SLOT=$n; break; fi
done
[[ $SLOT != -1 ]] || tenant_fail 'No free tenant port block'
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
    if [[ $APPLY == 1 ]]; then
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
ROW=$(printf '%s\t%s\t%s\t%s\t%s' "$ENVIRONMENT" "$TENANT_DIR" "$PROJECT" "$PREFIX" "$PORTS")
printf 'Tenant: %s\nEnvironment: %s\nCompose project: %s\nName prefix: %s\nDeploy directory: %s\nSlot: %s\nPorts: %s\nEnv file: %s\nRegistry row: %s\n' "$TENANT_ID" "$ENVIRONMENT" "$PROJECT" "$PREFIX" "$TENANT_DIR" "$SLOT" "$ISOLATION_PORTS" "$ENV_FILE" "$ROW"
for key in "${SECRET_KEYS[@]}"; do printf '%s=<random>\n' "$key"; done
printf 'Limits:'
for key in "${LIMIT_KEYS[@]}"; do printf ' %s=%s' "$key" "${LIMITS[$key]}"; done
printf '\n'
tenant_preflight
if [[ $APPLY == 1 ]]; then
    mkdir -p -- "$STATE_DIR/env"
    TEMP_ENV=$(mktemp "$STATE_DIR/env/.tenant.XXXXXX")
    TEMP_REGISTRY=$(mktemp "$STATE_DIR/.registry.XXXXXX")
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
    if [[ -f $REGISTRY ]]; then cat -- "$REGISTRY" > "$TEMP_REGISTRY"; else printf '%s\n' "$HEADER" > "$TEMP_REGISTRY"; fi
    printf '%s\n' "$ROW" >> "$TEMP_REGISTRY"
    mv -- "$TEMP_ENV" "$ENV_FILE"
    TEMP_ENV=''
    if ! mv -- "$TEMP_REGISTRY" "$REGISTRY"; then rm -f -- "$ENV_FILE"; tenant_fail 'Cannot publish tenant registry'; fi
    TEMP_REGISTRY=''
    printf 'APPLIED: tenant state written; containers unchanged\n'
fi
tenant_commands 'up -d'
if [[ $APPLY == 0 ]]; then printf 'DRY RUN: nothing written (re-run with --apply)\n'; fi
