#!/usr/bin/env bash
# Shared deploy/rotation health and smoke helpers. Sourcing runs no commands.

# Print a command the way the other verbs do ("+ " prefix, shell-quoted).
show() {
    [[ $SHOW_CMDS == 1 ]] || return 0
    local arg separator=''
    printf '+ '
    for arg in "$@"; do
        printf '%s' "$separator"
        case $arg in
            JWT_SECRET=*|NAKAMA_SERVER_KEY=*|TRANSPORT_KEY=*) printf '%s=<redacted>' "${arg%%=*}" ;;
            *) printf '%q' "$arg" ;;
        esac
        separator=' '
    done
    printf '\n'
}
# Everything runs from backend/deploy, like the compose --env-file path expects.
exec_cmd() { (cd -- "$DEPLOY_DIR" && "$@"); }
run() { show "$@"; exec_cmd "$@"; }
capture() { show "$@"; CAPTURED=$(exec_cmd "$@"); }
# Compose must always run through tenant_compose_run: that is where the
# secret values are excluded from Compose and runtime tmpfs paths are selected.
crun() { tenant_compose_args "$@"; show "${COMPOSE_ARGS[@]}"; tenant_compose_run "$@"; }
ccapture() { tenant_compose_args "$@"; show "${COMPOSE_ARGS[@]}"; CAPTURED=$(tenant_compose_run "$@"); }

env_val() {
    local value
    if value=$(tenant_env_get "$ENV_FILE" "$1"); then printf '%s' "$value"; else printf '%s' "${2:-}"; fi
}

tenant_smoke_init() {
    # Values the checks need, read from the env file (never sourced).
    MAP_ID=$(env_val GAMESERVER_MAP_ID map_01)
    GAMESERVER_ID=$(env_val GAMESERVER_ID "gs-dotnet-$MAP_ID")
    METRICS_PORT=$(env_val GAMESERVER_METRICS_PORT "${ROW_PORTS[3]}")
    GATEWAY_PORT=$(env_val GATEWAY_CONTAINER_PORT "${ROW_PORTS[0]}")
    NAKAMA_PORT=$(env_val NAKAMA_HTTP_PORT "${ROW_PORTS[8]}")
    [[ $GAMESERVER_ID =~ ^[A-Za-z0-9._-]+$ ]] || tenant_fail "Unsafe GAMESERVER_ID in env file: $GAMESERVER_ID"
    [[ $MAP_ID =~ ^[A-Za-z0-9._-]+$ ]] || tenant_fail "Unsafe GAMESERVER_MAP_ID in env file: $MAP_ID"
    for port in "$METRICS_PORT" "$GATEWAY_PORT" "$NAKAMA_PORT"; do
        [[ $port =~ ^[0-9]{1,5}$ ]] || tenant_fail "Malformed port in env file: $port"
    done

    # The Redis process loads its credential after container creation, so exec
    # probes read the mounted file too; Docker receives no credential argument.
    HEARTBEAT_SCRIPT='REDISCLI_AUTH=$(cat /run/tenant-secrets/REDIS_PASSWORD) redis-cli --no-auth-warning hget servers:id:'$GAMESERVER_ID' addr'
    STATUS_URL=http://127.0.0.1:$METRICS_PORT/status

    # Sealed tenant: GAMESERVER_SEALED=require in the env file means the smoketest must run the
    # sealed handshake over protobuf, exactly as `stack.sh check` derives it. An operator value
    # already exported in this shell wins (SMOKE_SEALED=0 asserts the refusal on purpose).
    # The values differ on purpose: GAMESERVER_SEALED is off|require, SMOKE_SEALED is 0|1.
    SEALED_RAW=$(env_val GAMESERVER_SEALED off)
    SEALED_RAW=${SEALED_RAW%\"}; SEALED_RAW=${SEALED_RAW#\"}; SEALED_RAW=${SEALED_RAW%\'}; SEALED_RAW=${SEALED_RAW#\'}
    # Credentials come from the loaded encrypted store; never use argv to pass them.
    SMOKE_JWT_SECRET=$(tenant_secret_get JWT_SECRET || true)
    SMOKE_ENV=()
    SMOKE_PREFLIGHT_ERROR=''
    if [[ ${APPLY:-0} == 1 && -z $SMOKE_JWT_SECRET ]]; then SMOKE_PREFLIGHT_ERROR='JWT_SECRET is missing or empty in tenant secret store'; fi
    SMOKE_COMMAND=(go run ./cmd/smoketest)
    if [[ -n ${TENANT_SMOKETEST_BIN:-} ]]; then
        # Resolve relative paths before run_smoke changes its working directory.
        SMOKE_BIN=$(realpath -m -- "$TENANT_SMOKETEST_BIN")
        SMOKE_COMMAND=("$SMOKE_BIN")
        if [[ ! -f $SMOKE_BIN || ! -x $SMOKE_BIN ]]; then
            SMOKE_PREFLIGHT_ERROR=${SMOKE_PREFLIGHT_ERROR:-'TENANT_SMOKETEST_BIN must name an executable file'}
        fi
    fi
    if [[ $SEALED_RAW == require ]]; then
        SMOKE_SEALED_VALUE=${SMOKE_SEALED:-1}
        SMOKE_ENCODING_VALUE=${SMOKE_ENCODING:-proto}
        if [[ $SMOKE_SEALED_VALUE != 0 && $SMOKE_ENCODING_VALUE != proto ]]; then
            tenant_fail "tenant $TENANT_ID runs GAMESERVER_SEALED=require: SMOKE_ENCODING=$SMOKE_ENCODING_VALUE cannot seal (only proto can); set SMOKE_ENCODING=proto or SMOKE_SEALED=0"
        fi
        SMOKE_ENV+=("SMOKE_SEALED=$SMOKE_SEALED_VALUE" "SMOKE_ENCODING=$SMOKE_ENCODING_VALUE")
        if [[ $SMOKE_SEALED_VALUE == 0 ]]; then
            printf 'WARNING: GAMESERVER_SEALED=require and SMOKE_SEALED=0: the smoketest WILL be refused at the join\n' >&2
        fi
    fi

    # TLS flags use the host certificate, never the in-container certificate paths. Resolve
    # relative TLS_DIR against deploy before the smoketest changes its working directory.
    tls_env_val() {
        local value
        value=$(env_val "$1")
        value=${value%\"}; value=${value#\"}; value=${value%\'}; value=${value#\'}
        printf '%s' "$value"
    }
    NAKAMA_SCHEME=http TLS_HOST_CERT='' TLS_PREFLIGHT_ERROR=''
    SMOKE_TLS_ARGS=()
    NAKAMA_CERT=$(tls_env_val NAKAMA_TLS_CERT)
    GATEWAY_CERT=$(tls_env_val GATEWAY_TLS_CERT)
    if [[ -n $NAKAMA_CERT ]]; then NAKAMA_SCHEME=https; fi
    if [[ -n $NAKAMA_CERT$GATEWAY_CERT$(tls_env_val NAKAMA_TLS_KEY)$(tls_env_val GATEWAY_TLS_KEY) ]]; then
        TENANT_TLS_DIR=${TENANT_RUNTIME_TLS_DIR:-$(tls_env_val TLS_DIR)}
        if [[ -z $TENANT_TLS_DIR ]]; then
            TLS_PREFLIGHT_ERROR='TLS is configured but TLS_DIR is empty; no host certificate to pin'
        else
            [[ $TENANT_TLS_DIR == /* ]] || TENANT_TLS_DIR=$DEPLOY_DIR/$TENANT_TLS_DIR
            TLS_HOST_CERT=$(realpath -m -- "$TENANT_TLS_DIR/tls.crt")
            if [[ ! -f $TLS_HOST_CERT || ! -r $TLS_HOST_CERT ]]; then
                TLS_PREFLIGHT_ERROR='TLS is configured but TLS_DIR/tls.crt is missing or unreadable'
            fi
        fi
        if [[ -n $NAKAMA_CERT ]]; then SMOKE_TLS_ARGS+=(-nakama-tls-cert "$TLS_HOST_CERT"); fi
        if [[ -n $GATEWAY_CERT ]]; then SMOKE_TLS_ARGS+=(-gateway-tls-cert "$TLS_HOST_CERT"); fi
    fi
}

smoke_argv() {
    SMOKE_ARGS=("${SMOKE_COMMAND[@]}" -nakama-url "$NAKAMA_SCHEME://localhost:$NAKAMA_PORT" -gateway-addr ":$GATEWAY_PORT" -map-id "$MAP_ID" "${SMOKE_TLS_ARGS[@]}")
    local -a extra=()
    # shellcheck disable=SC2206
    extra=(${TENANT_SMOKE_FLAGS:-})
    if ((${#extra[@]} > 0)); then SMOKE_ARGS+=("${extra[@]}"); fi
    if command -v timeout > /dev/null 2>&1; then SMOKE_ARGS=(timeout "$SMOKE_TIMEOUT" "${SMOKE_ARGS[@]}"); fi
}

# Health: per service, container running the expected image, registry heartbeat, /status.
CHK_A=FAIL CHK_B=FAIL CHK_C=FAIL
check_service() { # SERVICE EXPECTED_IMAGE_ID (empty = any)
    local svc=$1 want=$2 cid state img hb
    local HEARTBEAT_SCRIPT=$HEARTBEAT_SCRIPT STATUS_URL=$STATUS_URL
    if [[ $svc == gameserver-dotnet-map02 ]]; then
        HEARTBEAT_SCRIPT='REDISCLI_AUTH=$(cat /run/tenant-secrets/REDIS_PASSWORD) redis-cli --no-auth-warning hget servers:id:gs-dotnet-map_02 addr'
        STATUS_URL=http://127.0.0.1:${ROW_PORTS[19]}/status
    fi
    CHK_A=FAIL CHK_B=FAIL CHK_C=FAIL
    if ccapture ps -q "$svc" && [[ -n $CAPTURED ]]; then
        cid=${CAPTURED%%$'\n'*}
        cid=${cid%$'\r'}
        if capture docker inspect --format $'{{.State.Status}}\t{{.Image}}' "$cid" && [[ $CAPTURED == *$'\t'* ]]; then
            state=${CAPTURED%%$'\t'*}
            img=${CAPTURED#*$'\t'}
            img=${img%$'\r'}
            if [[ $state == running && ( -z $want || $img == "$want" ) ]]; then CHK_A=ok; fi
        fi
    fi
    if ccapture exec -T redis sh -c "$HEARTBEAT_SCRIPT"; then
        hb=${CAPTURED//[$'\r\n ']/}
        if [[ -n $hb ]]; then CHK_B=ok; fi
    fi
    if command -v curl > /dev/null 2>&1 && capture curl -fsS --max-time 5 "$STATUS_URL"; then CHK_C=ok; fi
    return 0
}

# POLL=0 checks each service exactly once (no waiting).
wait_healthy() { # EXPECTED_IMAGE_ID
    local want=$1 svc start attempts
    HEALTH_REASON=''
    for svc in "${SERVICES[@]}"; do
        start=$SECONDS attempts=0
        SHOW_CMDS=1
        while :; do
            attempts=$((attempts+1))
            check_service "$svc" "$want"
            SHOW_CMDS=0
            printf 'health %s attempt %d: container=%s heartbeat=%s status=%s\n' "$svc" "$attempts" "$CHK_A" "$CHK_B" "$CHK_C"
            if [[ $CHK_A == ok && $CHK_B == ok && $CHK_C == ok ]]; then break; fi
            if ((POLL == 0 || SECONDS - start >= TIMEOUT)); then
                SHOW_CMDS=1
                HEALTH_REASON="health: $svc not healthy after ${attempts} check(s) / $((SECONDS - start))s (container=$CHK_A heartbeat=$CHK_B status=$CHK_C)"
                return 1
            fi
            sleep "$POLL"
        done
        SHOW_CMDS=1
    done
    return 0
}

run_smoke() {
    SMOKE_REASON=''
    local status=0
    if [[ -z ${TENANT_SMOKETEST_BIN:-} ]] && ! command -v go > /dev/null 2>&1; then SMOKE_REASON='smoketest: go not found'; return 1; fi
    smoke_argv
    show cd ../smoketest
    if ((${#SMOKE_ENV[@]})); then show "${SMOKE_ENV[@]}"; fi
    show "${SMOKE_ARGS[@]}"
    (
        export JWT_SECRET="$(tenant_secret_get JWT_SECRET || true)"
        export NAKAMA_SERVER_KEY="$(tenant_secret_get NAKAMA_SERVER_KEY || true)"
        export TRANSPORT_KEY="$(tenant_secret_get TRANSPORT_KEY || true)"
        local assignment
        for assignment in "${SMOKE_ENV[@]}"; do export "$assignment"; done
        cd -- "$DEPLOY_DIR/../smoketest" && "${SMOKE_ARGS[@]}"
    ) || status=$?
    if ((status == 0)); then return 0; fi
    if ((status == 124)); then SMOKE_REASON="smoketest: timed out after ${SMOKE_TIMEOUT}s"; else SMOKE_REASON="smoketest: failed (exit $status)"; fi
    return 1
}

