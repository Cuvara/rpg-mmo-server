#!/usr/bin/env bash
# Plan an isolated tenant; --apply writes local state, never starts containers.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
REUSE_SECRETS=0
REQUESTED_TIER=''
TENANT_TLS=1
NO_SEALED=0
TLS_HOSTS=()
ARGS=()
usage() {
    printf 'Usage: provision-tenant.sh <tenant-id> [--tier starter|standard] [--apply] [--reuse-secrets] [--tls-host <ip-or-dns>]... [--no-tls] [--no-sealed]\nTLS is on and sealed transport is required by default; --no-tls and --no-sealed are for local tests only.\n' >&2
    exit 2
}
while (( $# )); do
    case "$1" in
        --tier) (( $# >= 2 )) || usage; REQUESTED_TIER=$2; [[ -n $REQUESTED_TIER ]] || usage; shift ;;
        --reuse-secrets) REUSE_SECRETS=1 ;;
        --no-tls) TENANT_TLS=0 ;;
        --no-sealed) NO_SEALED=1 ;;
        --tls-host)
            (( $# >= 2 )) || usage
            [[ -n $2 && $2 != -* && $2 != *[[:space:],/]* ]] || usage
            TLS_HOSTS+=("$2")
            shift ;;
        -h|--help) usage ;;
        *) ARGS+=("$1") ;;
    esac
    shift
done
if [[ -n $REQUESTED_TIER ]]; then tenant_tier_apply "$REQUESTED_TIER"; fi
[[ $TENANT_TLS == 1 || ${#TLS_HOSTS[@]} == 0 ]] || usage
tenant_init "${ARGS[@]}"
tenant_tier_apply "${REQUESTED_TIER:-starter}"
if [[ $APPLY == 1 ]]; then tenant_plugin_check warn; fi
[[ -r $EXAMPLE ]] || tenant_fail "Cannot read env template: $EXAMPLE"
case ${TENANT_VOLUME_CHECK:-auto} in auto|skip) ;; *) tenant_fail 'TENANT_VOLUME_CHECK must be auto or skip' ;; esac
case ${TENANT_PORT_CHECK:-auto} in auto|skip) ;; *) tenant_fail 'TENANT_PORT_CHECK must be auto or skip' ;; esac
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
# Resolve the effective tier and budget before a lock can create state. Reuse
# preserves the stored pool settings as well as the tier, including retirement.
BUDGET_ENV=$EXAMPLE
if [[ $REUSE_SECRETS == 1 ]]; then
    if [[ -f $ENV_FILE ]]; then BUDGET_ENV=$ENV_FILE
    elif [[ -f $RETIRED_ENV_FILE ]]; then BUDGET_ENV=$RETIRED_ENV_FILE; fi
    if [[ $BUDGET_ENV != "$EXAMPLE" ]]; then
        STORED_TIER=$(tenant_env_get "$BUDGET_ENV" TENANT_TIER) || STORED_TIER=starter
        if [[ -n $REQUESTED_TIER && $REQUESTED_TIER != "$STORED_TIER" ]]; then
            tenant_fail "Tier change: use tenant.sh tier $TENANT_ID --to $REQUESTED_TIER"
        fi
        tenant_tier_apply "$STORED_TIER"
    fi
fi
if REGISTERED_ROW=$(tenant_row "$TENANT_ID"); then
    EFFECTIVE_TIER=$TENANT_TIER
    (load_row "$REGISTERED_ROW"
        [[ $TENANT_TIER == "$EFFECTIVE_TIER" ]] || tenant_fail "Tenant tier mismatch: registry $TENANT_TIER, requested $EFFECTIVE_TIER")
fi
DB_POOL=$(tenant_env_get "$BUDGET_ENV" GAMESERVER_DB_MAX_POOL_SIZE) || DB_POOL=8
SAVE_CONCURRENCY=$(tenant_env_get "$BUDGET_ENV" GAMESERVER_SAVE_CONCURRENCY) || SAVE_CONCURRENCY=4
tenant_db_budget_check "${#TENANT_GAMESERVER_SERVICES[@]}" "$DB_POOL" "$SAVE_CONCURRENCY"
if [[ $APPLY == 1 ]]; then tenant_secrets_config; fi
# Runtime secret files (and the TLS key, when TLS is on) are chowned to 65532
# with `sudo -n chown 65532:65532 -- <file>` at start and deploy, so a non-root
# operator needs exactly that right, with or without TLS, and no other sudo
# right: removal at stop and deprovision is a plain unlink in directories the
# caller owns (tenant_runtime_unlink_check). `sudo -l <command>` asks the
# policy whether that one command is allowed without running it, so a runner
# whose sudoers holds only the chown rule passes. The probe path is never
# touched. Refuse before any state is written.
if [[ $APPLY == 1 && $(id -u) != 0 ]]; then
    sudo -n -l /usr/bin/chown 65532:65532 -- /nonexistent-probe >/dev/null 2>&1 ||
        tenant_fail 'Cannot set tenant runtime secret owner at start: sudo -n chown 65532:65532 is not permitted; nothing published'
fi
tenant_lock
declare -A RESERVED=() LIVE=() VALUES=() SEEN_SECRETS=() DEFAULT_SECRETS=() STORED_VALUES=()
VALUES[TENANT_TIER]=$TENANT_TIER
VALUES[GAMESERVER_DB_MAX_POOL_SIZE]=$DB_POOL
VALUES[GAMESERVER_SAVE_CONCURRENCY]=$SAVE_CONCURRENCY
for key in "${LIMIT_KEYS[@]}"; do VALUES[$key]=${LIMITS[$key]}; done
tenant_read_registry "$ENVIRONMENTS"
tenant_read_registry "$REGISTRY" 1
ROW=$(tenant_row "$TENANT_ID") || ROW=''
EXISTING=()
[[ -z $ROW ]] || EXISTING+=('registry row')
[[ ! -e $ENV_FILE ]] || EXISTING+=("live env file $ENV_FILE")
[[ ! -e $RETIRED_ENV_FILE ]] || EXISTING+=("retired env file $RETIRED_ENV_FILE")
[[ ! -e $TLS_CERT_DIR ]] || EXISTING+=("TLS certificate directory $TLS_CERT_DIR")
[[ ! -e $RETIRED_TLS_DIR ]] || EXISTING+=("retired TLS certificate directory $RETIRED_TLS_DIR")
[[ ! -e $(tenant_secrets_path) ]] || EXISTING+=("encrypted live secrets $(tenant_secrets_path)")
[[ ! -e $(tenant_secrets_retired_path) ]] || EXISTING+=("encrypted retired secrets $(tenant_secrets_retired_path)")
# A tombstone contains no secrets.  It is state for --reuse-secrets refusal,
# but a fresh provision may safely replace it.
if [[ $REUSE_SECRETS == 1 && -e $RETIRED_PRUNED_FILE ]]; then
    EXISTING+=("retired env tombstone $RETIRED_PRUNED_FILE")
fi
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
STORED_SECRETS=''
if [[ $REUSE_SECRETS == 1 ]]; then
    [[ ${#EXISTING[@]} != 0 ]] || tenant_fail 'There is nothing to reuse for this tenant'
    if [[ -f $ENV_FILE ]]; then
        STORED_ENV=$ENV_FILE
    elif [[ -f $RETIRED_ENV_FILE ]]; then
        STORED_ENV=$RETIRED_ENV_FILE
    elif [[ -e $RETIRED_PRUNED_FILE ]]; then
        tenant_fail "Cannot reuse secrets: the retired env file was pruned after 30 days (tombstone $RETIRED_PRUNED_FILE); purge the tenant before provisioning this id again"
    else
        tenant_fail 'Cannot reuse secrets without a stored env file; restore the env file or purge the old volumes manually'
    fi
    [[ -r $STORED_ENV ]] || tenant_fail 'Cannot read stored tenant env file'
    [[ -z $(tenant_env_plain_secrets "$STORED_ENV") ]] ||
        tenant_fail "plaintext secrets in $STORED_ENV; run: tenant.sh secrets-migrate $TENANT_ID --apply"
    if [[ -f $(tenant_secrets_path) ]]; then STORED_SECRETS=$(tenant_secrets_path)
    elif [[ -f $(tenant_secrets_retired_path) ]]; then STORED_SECRETS=$(tenant_secrets_retired_path)
    else tenant_fail 'Cannot reuse secrets without an encrypted tenant secret store; run tenant.sh secrets-migrate first'; fi
    if [[ $APPLY == 1 ]]; then tenant_secrets_load "$STORED_SECRETS"; fi
    # Never source an env file as shell code. The last active assignment wins.
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)=(.*)$ ]]; then
            STORED_VALUES[${BASH_REMATCH[1]}]=${BASH_REMATCH[2]}
        fi
    done < "$STORED_ENV"
fi
while IFS= read -r port; do RESERVED[$port]=1; done < <(tenant_fixed_reserved_ports)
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
# Registries only know this tree's tenants: a port another tree (or anything
# else) holds on this host is taken too. A registered row keeps its block (its
# own containers hold it), so only a fresh or a stored --reuse-secrets block is
# checked, and ports held by this tenant's own compose project never count.
# preflight-isolation.sh stays the authority; this only steers the allocator.
if [[ -z $ROW ]]; then
    if [[ ${TENANT_PORT_CHECK:-auto} == skip ]]; then
        printf 'Live port check: skipped (TENANT_PORT_CHECK=skip)\n'
    elif LIVE_PORTS=$(tenant_live_ports "$PROJECT"); then
        while IFS= read -r port; do [[ -z $port ]] || LIVE[$port]=1; done <<< "$LIVE_PORTS"
    elif [[ $APPLY == 1 ]]; then
        tenant_fail 'Cannot check live host ports: docker ps failed or Docker is unavailable (TENANT_PORT_CHECK=skip explicitly bypasses this check)'
    else
        printf 'WARNING: Cannot check live host ports: docker ps failed or Docker is unavailable.\n' >&2
    fi
fi
# Print the first port of the block that is held on this host; 1 when none is.
tenant_block_live() {
    local port
    for port in "$@"; do
        if [[ -n ${LIVE[$((10#$port))]:-} ]]; then printf '%s' "$((10#$port))"; return 0; fi
    done
    return 1
}
base=-1
if [[ -n $ROW ]]; then
    IFS=, read -r -a candidate_ports <<< "${ROW##*$'\t'}"
    tenant_block_free "${candidate_ports[@]}" || tenant_fail 'Registered tenant port block is malformed or conflicts with another reserved block'
    base=$((10#${candidate_ports[0]}))
elif [[ $REUSE_SECRETS == 1 ]]; then
    candidate_ports=()
    for key in "${PORT_KEYS[@]}"; do candidate_ports+=("${STORED_VALUES[$key]:-}"); done
    if tenant_block_free "${candidate_ports[@]}"; then
        if live_port=$(tenant_block_live "${candidate_ports[@]}"); then
            printf 'Live port check: stored block %s not reused (port %s held on this host)\n' "$((10#${candidate_ports[0]}))" "$live_port"
        else
            base=$((10#${candidate_ports[0]}))
        fi
    fi
fi
if [[ $base == -1 ]]; then
    for ((n=0; n<100; n++)); do
        candidate_ports=()
        for ((i=0; i<${#PORT_KEYS[@]}; i++)); do candidate_ports+=("$((20000+100*n+i))"); done
        tenant_block_free "${candidate_ports[@]}" || continue
        if live_port=$(tenant_block_live "${candidate_ports[@]}"); then
            printf 'Live port check: skipped slot %s (port %s held on this host)\n' "$n" "$live_port"
            continue
        fi
        base=$((20000+100*n))
        break
    done
fi
[[ $base != -1 ]] || tenant_fail 'No free tenant port block'
SLOT=$(((base-20000)/100))
PORTS='' ISOLATION_PORTS=''
for ((i=0; i<${#PORT_KEYS[@]}; i++)); do
    port=$((base+i))
    VALUES[${PORT_KEYS[$i]}]=$port
    PORTS+=${PORTS:+,}$port
    ISOLATION_PORTS+=${ISOLATION_PORTS:+ }${PORT_LABELS[$i]}:$port
done
VALUES[COMPOSE_PROJECT_NAME]=$PROJECT
VALUES[TENANT_ID]=$TENANT_ID
VALUES[COMPOSE_NAME_PREFIX]=$PREFIX
VALUES[DEPLOY_ENVIRONMENT]=$ENVIRONMENT
VALUES[GAMESERVER_PUBLIC_ADDR]=:$((base+2))
if [[ $TENANT_TIER == standard ]]; then VALUES[GAMESERVER_MAP02_PUBLIC_ADDR]=:$((base+18)); fi
if [[ $REUSE_SECRETS == 1 ]]; then
    # Endpoint and firewall state belongs to the tenant identity, so preserve
    # it when rebuilding the env file from either live or retired state.
    if [[ -v STORED_VALUES[TENANT_PUBLIC_HOST] ]]; then
        VALUES[TENANT_PUBLIC_HOST]=${STORED_VALUES[TENANT_PUBLIC_HOST]}
        if [[ -n ${VALUES[TENANT_PUBLIC_HOST]} ]]; then
            tenant_public_host_valid "${VALUES[TENANT_PUBLIC_HOST]}" ||
                tenant_fail 'Stored env file has an invalid TENANT_PUBLIC_HOST'
            VALUES[GAMESERVER_PUBLIC_ADDR]=${VALUES[TENANT_PUBLIC_HOST]}:$((base+2))
            if [[ $TENANT_TIER == standard ]]; then VALUES[GAMESERVER_MAP02_PUBLIC_ADDR]=${VALUES[TENANT_PUBLIC_HOST]}:$((base+18)); fi
        fi
    fi
    for key in TENANT_FIREWALL_APPLIED TENANT_FIREWALL_APPLIED_CIDR TENANT_FIREWALL_APPLIED_SG_ID TENANT_FIREWALL_APPLIED_REGION; do
        if [[ -v STORED_VALUES[$key] ]]; then VALUES[$key]=${STORED_VALUES[$key]}; fi
    done
fi
VALUES[GAMESERVER_SEALED]=require
if [[ $NO_SEALED == 1 ]]; then
    VALUES[GAMESERVER_SEALED]=off
elif [[ $REUSE_SECRETS == 1 && -v STORED_VALUES[GAMESERVER_SEALED] ]]; then
    # Re-provisioning must keep the operator's stored transport policy.
    VALUES[GAMESERVER_SEALED]=${STORED_VALUES[GAMESERVER_SEALED]}
fi
mapfile -t SECRET_KEYS < <(tenant_secret_keys | grep -v '^GAME_DB_URL$')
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
    if [[ $REUSE_SECRETS == 1 && $APPLY == 1 ]]; then
        # A legacy store without ANALYTICS_PLAYER_KEY is reused as it is
        # (analytics disabled); secrets-migrate adds the key, reuse never does.
        if tenant_secret_optional "$key" && [[ ! -v TENANT_SECRETS[$key] ]]; then continue; fi
        [[ -n ${TENANT_SECRETS[$key]:-} ]] || tenant_fail "Stored secret store has a missing or empty secret: $key"
    elif [[ $REUSE_SECRETS == 1 ]]; then
        TENANT_SECRETS[$key]='<reused>'
    elif [[ $APPLY == 1 ]]; then
        value=$(openssl rand -hex 32) || tenant_fail 'openssl random generation failed'
        [[ $value =~ ^[0-9a-f]{64}$ && -z ${DEFAULT_SECRETS[$value]:-} && -z ${SEEN_SECRETS[$value]:-} ]] || tenant_fail 'Random secret failed validation'
        SEEN_SECRETS[$value]=1
        TENANT_SECRETS[$key]=$value
    else
        TENANT_SECRETS[$key]='<random>'
    fi
done
if [[ $APPLY == 1 ]]; then tenant_secrets_format_check 'Cannot provision'; fi
# Reuse is deliberately unable to rotate or silently repair a missing pair:
# every client pins these exact certificate bytes, including after retirement.
STORED_TLS_DIR=''
if [[ $TENANT_TLS == 1 ]]; then
    if [[ $REUSE_SECRETS == 1 ]]; then
        if [[ -d $TLS_CERT_DIR ]]; then STORED_TLS_DIR=$TLS_CERT_DIR; else STORED_TLS_DIR=$RETIRED_TLS_DIR; fi
        [[ -f $STORED_TLS_DIR/tls.crt && -r $STORED_TLS_DIR/tls.crt && -s $STORED_TLS_DIR/tls.crt &&
           -f $STORED_TLS_DIR/tls.key.age && -s $STORED_TLS_DIR/tls.key.age && ! -e $STORED_TLS_DIR/tls.key ]] ||
            tenant_fail 'Cannot reuse TLS: stored tls.crt and tls.key.age pair is missing; run secrets-migrate for legacy keys or restore the original pair (or --no-tls for local tests only)'
        tenant_tls_fingerprint "$STORED_TLS_DIR/tls.crt" >/dev/null || tenant_fail 'Cannot read stored TLS certificate'
    fi
    VALUES[TLS_DIR]=$TLS_CERT_DIR
    VALUES[GATEWAY_TLS_CERT]=/etc/gateway/tls/tls.crt
    VALUES[GATEWAY_TLS_KEY]=/etc/gateway/tls/tls.key
    VALUES[NAKAMA_TLS_CERT]=/nakama/tls/tls.crt
    VALUES[NAKAMA_TLS_KEY]=/nakama/tls/tls.key
    VALUES[NAKAMA_URL]=https://nakama:7350
    VALUES[NAKAMA_TLS_PIN]=/nakama/tls/tls.crt
fi
# Retain compose interpolation for template-controlled user and database names.
TENANT_SECRETS[GAME_DB_URL]='postgres://${POSTGRES_GAME_APP_USER:-gamestate}:'${TENANT_SECRETS[POSTGRES_GAME_APP_PASSWORD]}"@localhost:$((base+5))/"'${POSTGRES_GAME_DB:-gamestate}?sslmode=disable'
REGISTERED=0
[[ -z $ROW ]] || REGISTERED=1
ROW=$(printf '%s\t%s\t%s\t%s\t%s' "$ENVIRONMENT" "$TENANT_DIR" "$PROJECT" "$PREFIX" "$PORTS")
printf 'Tenant: %s\nEnvironment: %s\nCompose project: %s\nName prefix: %s\nDeploy directory: %s\nSlot: %s\nPorts: %s\nEnv file: %s\nRegistry row: %s\n' "$TENANT_ID" "$ENVIRONMENT" "$PROJECT" "$PREFIX" "$TENANT_DIR" "$SLOT" "$ISOLATION_PORTS" "$ENV_FILE" "$ROW"
printf 'Tier: %s\nDB connection budget: %s x %s + %s reserved = %s <= %s (gamestate role)\n' "$TENANT_TIER" "${#TENANT_GAMESERVER_SERVICES[@]}" "$DB_POOL" "$TENANT_GAMESTATE_RESERVED_CONNECTIONS" "$((${#TENANT_GAMESERVER_SERVICES[@]} * DB_POOL + TENANT_GAMESTATE_RESERVED_CONNECTIONS))" "$TENANT_GAMESTATE_CONNECTION_LIMIT"
if [[ $TENANT_TLS == 1 ]]; then
    printf 'TLS: on (per-tenant self-signed, %s)\n' "$TLS_CERT_DIR"
else
    printf 'TLS: off (--no-tls)\n'
fi
if [[ $NO_SEALED == 1 ]]; then
    printf 'Sealed: off (--no-sealed)\n'
else
    printf 'Sealed: %s\n' "${VALUES[GAMESERVER_SEALED]}"
fi
if [[ -n ${VALUES[TENANT_PUBLIC_HOST]:-} ]]; then
    printf 'Public endpoint: reused\nTENANT_PUBLIC_HOST=%s\nGAMESERVER_PUBLIC_ADDR=%s\n' \
        "${VALUES[TENANT_PUBLIC_HOST]}" "${VALUES[GAMESERVER_PUBLIC_ADDR]}"
else
    printf 'Public endpoint: run tenant.sh endpoint %s --host <public-dns-or-ip> --apply to advertise a reachable address.\n' "$TENANT_ID"
fi
for key in TENANT_FIREWALL_APPLIED TENANT_FIREWALL_APPLIED_CIDR TENANT_FIREWALL_APPLIED_SG_ID TENANT_FIREWALL_APPLIED_REGION; do
    if [[ -v VALUES[$key] ]]; then printf '%s=<reused>\n' "$key"; fi
done
if [[ $REUSE_SECRETS == 1 ]]; then
    printf 'Secrets: reused from %s\n' "$(realpath -m --relative-to="$DEPLOY_DIR" -- "$STORED_SECRETS")"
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
    if [[ $TENANT_TLS == 1 && $REUSE_SECRETS == 0 ]]; then
        tenant_runtime_root_validate
        TEMP_TLS_DIR=$(mktemp -d "${TENANT_RUNTIME_DIR:-/dev/shm/rpg-mmo-tenants}/.tenant-tls.XXXXXX")
        TLS_OUT_DIR=$TEMP_TLS_DIR TLS_OWNER="$(id -u):$(id -g)" TLS_FORCE=0 TLS_REQUIRE_OWNER=0 \
            bash "$DEPLOY_DIR/tls/make-self-signed.sh" localhost "${TLS_HOSTS[@]}" >/dev/null ||
            tenant_fail 'Cannot prepare tenant TLS; nothing published'
        tenant_tls_key_encrypt "$TEMP_TLS_DIR/tls.key" "$TEMP_TLS_DIR/tls.key.age"
        tenant_secret_plain_remove "$TEMP_TLS_DIR/tls.key"
    fi
    mkdir -p -- "$STATE_DIR/env"
    TEMP_ENV=$(mktemp "$STATE_DIR/env/.tenant.XXXXXX")
    declare -A WRITTEN=()
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*#?[[:space:]]*([A-Z0-9_]+)= ]]; then
            key=${BASH_REMATCH[1]}
            if [[ -v TENANT_SECRETS[$key] ]]; then
                printf '# %s: encrypted in state/secrets/%s.env.age\n' "$key" "$TENANT_ID"
                WRITTEN[$key]=1
                continue
            fi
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
    for key in "${!TENANT_SECRETS[@]}"; do
        [[ -n ${WRITTEN[$key]:-} ]] || printf '# %s: encrypted in state/secrets/%s.env.age\n' "$key" "$TENANT_ID" >> "$TEMP_ENV"
    done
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
    # Until the env is published, a new store is an unpublished candidate.
    # EXIT must remove it if publishing the TLS pair or env fails.
    if [[ ! -e $(tenant_secrets_path) ]]; then TENANT_PROVISION_NEW_STORE=$(tenant_secrets_path); fi
    tenant_secrets_write "$(tenant_secrets_path)"
    if [[ $TENANT_TLS == 1 && ! -d $TLS_CERT_DIR ]]; then
        mkdir -p -- "$STATE_DIR/tls"
        if [[ $REUSE_SECRETS == 1 ]]; then
            mv -- "$STORED_TLS_DIR" "$TLS_CERT_DIR"
        else
            mv -- "$TEMP_TLS_DIR" "$TLS_CERT_DIR"
            TEMP_TLS_DIR=''
        fi
    fi
    mv -- "$TEMP_ENV" "$ENV_FILE"
    TEMP_ENV=''
    if [[ $REGISTERED == 0 ]]; then
        mv -- "$TEMP_REGISTRY" "$REGISTRY" || tenant_fail 'Cannot publish tenant registry; env file retained for recovery with --reuse-secrets'
        TEMP_REGISTRY=''
    fi
    rm -f -- "$RETIRED_ENV_FILE"
    rm -f -- "$(tenant_secrets_retired_path)"
    rm -f -- "$RETIRED_PRUNED_FILE"
    if [[ $TENANT_TLS == 1 ]]; then
        printf 'TLS certificate: %s/tls.crt\nCertificate SHA-256 fingerprint: %s\n' \
            "$TLS_CERT_DIR" "$(tenant_tls_fingerprint "$TLS_CERT_DIR/tls.crt")"
    fi
    printf 'APPLIED: tenant state written; containers unchanged\n'
fi
tenant_commands 'up -d'
printf 'Watch: tenant is watched once started.\n'
if [[ $APPLY == 0 ]]; then printf 'DRY RUN: nothing written (re-run with --apply)\n'; fi
