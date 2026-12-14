#!/usr/bin/env bash
# Swap a tenant's game server image: stop gracefully (players are saved, ADR-6), start the
# new image, wait for the registry heartbeat and /status, run the smoketest, and restore the
# previous image by itself on any failure. Dry run by default; --apply acts.
# Exit codes: 0 live (or no change) / 1 refused, aborted, rolled back or failed / 2 usage.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

usage() {
    printf 'Usage: %s <tenant-id> --image <ref> [--apply]\n' "${0##*/}" >&2
    exit 2
}

IMAGE='' APPLY=0 TENANT_ID=''
while (($# > 0)); do
    case "$1" in
        --apply) APPLY=1 ;;
        --image) (($# >= 2)) || usage; IMAGE=$2; shift ;;
        --image=*) IMAGE=${1#--image=} ;;
        -*) printf 'Unknown option: %s\n' "$1" >&2; exit 2 ;;
        *) if [[ -n $TENANT_ID ]]; then printf 'Unexpected argument: %s\n' "$1" >&2; exit 2; fi; TENANT_ID=$1 ;;
    esac
    shift
done
[[ -n $IMAGE ]] || { printf 'Missing required option: --image <ref>\n' >&2; usage; }
if [[ ! $IMAGE =~ ^[A-Za-z0-9][A-Za-z0-9._/:@-]*$ || ${#IMAGE} -gt 255 ]]; then
    printf 'Invalid image reference (allowed: [A-Za-z0-9._/:@-], at most 255 characters, no leading punctuation): %s\n' "$IMAGE" >&2
    exit 2
fi
tenant_setup "$TENANT_ID"
# An exported GAMESERVER_IMAGE beats --env-file in compose interpolation: the env file decides.
if [[ -n ${GAMESERVER_IMAGE+x} ]]; then
    printf 'NOTE: GAMESERVER_IMAGE is set in this shell and is ignored; the tenant env file decides the image\n' >&2
    unset GAMESERVER_IMAGE
fi

TIMEOUT=${TENANT_DEPLOY_TIMEOUT:-120}
POLL=${TENANT_DEPLOY_POLL:-2}
KEEP=${TENANT_IMAGE_KEEP:-3}
SMOKE_TIMEOUT=${TENANT_SMOKE_TIMEOUT:-120}
[[ $TIMEOUT =~ ^[0-9]+$ && $((10#$TIMEOUT)) -ge 1 ]] || tenant_fail 'TENANT_DEPLOY_TIMEOUT must be an integer >= 1'
[[ $POLL =~ ^[0-9]+$ ]] || tenant_fail 'TENANT_DEPLOY_POLL must be an integer >= 0'
[[ $KEEP =~ ^[0-9]+$ && $((10#$KEEP)) -ge 1 ]] || tenant_fail 'TENANT_IMAGE_KEEP must be an integer >= 1'
[[ $SMOKE_TIMEOUT =~ ^[0-9]+$ && $((10#$SMOKE_TIMEOUT)) -ge 1 ]] || tenant_fail 'TENANT_SMOKE_TIMEOUT must be an integer >= 1'
TIMEOUT=$((10#$TIMEOUT)) POLL=$((10#$POLL)) KEEP=$((10#$KEEP)) SMOKE_TIMEOUT=$((10#$SMOKE_TIMEOUT))

SERVICES=("${TENANT_GAMESERVER_SERVICES[@]}")
SHOW_CMDS=1
CAPTURED=''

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
crun() { tenant_compose_args "$@"; run "${COMPOSE_ARGS[@]}"; }
ccapture() { tenant_compose_args "$@"; capture "${COMPOSE_ARGS[@]}"; }

env_val() {
    local value
    if value=$(tenant_env_get "$ENV_FILE" "$1"); then printf '%s' "$value"; else printf '%s' "${2:-}"; fi
}

tenant_lock
require_row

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

# Heartbeat probe: the single quotes keep $REDIS_PASSWORD for the container shell.
HEARTBEAT_SCRIPT='redis-cli ${REDIS_PASSWORD:+-a "$REDIS_PASSWORD"} --no-auth-warning hget servers:id:'$GAMESERVER_ID' addr'
STATUS_URL=http://127.0.0.1:$METRICS_PORT/status

# Sealed tenant: GAMESERVER_SEALED=require in the env file means the smoketest must run the
# sealed handshake over protobuf, exactly as `stack.sh check` derives it. An operator value
# already exported in this shell wins (SMOKE_SEALED=0 asserts the refusal on purpose).
# The values differ on purpose: GAMESERVER_SEALED is off|require, SMOKE_SEALED is 0|1.
SEALED_RAW=$(env_val GAMESERVER_SEALED off)
SEALED_RAW=${SEALED_RAW%\"}; SEALED_RAW=${SEALED_RAW#\"}; SEALED_RAW=${SEALED_RAW%\'}; SEALED_RAW=${SEALED_RAW#\'}
# Credentials always come from the tenant file, overriding operator exports (including
# with an empty value if an optional key is absent): the running tenant uses this file.
# Keep them unexported here; only the smoketest's `env` invocation receives these values.
SMOKE_JWT_SECRET=$(env_val JWT_SECRET)
SMOKE_ENV=(env "JWT_SECRET=$SMOKE_JWT_SECRET" "NAKAMA_SERVER_KEY=$(env_val NAKAMA_SERVER_KEY)" "TRANSPORT_KEY=$(env_val TRANSPORT_KEY)")
SMOKE_PREFLIGHT_ERROR=''
if [[ -z $SMOKE_JWT_SECRET ]]; then SMOKE_PREFLIGHT_ERROR='JWT_SECRET is missing or empty in tenant env file'; fi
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
    TENANT_TLS_DIR=$(tls_env_val TLS_DIR)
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

smoke_argv() {
    SMOKE_ARGS=("${SMOKE_COMMAND[@]}" -nakama-url "$NAKAMA_SCHEME://localhost:$NAKAMA_PORT" -gateway-addr ":$GATEWAY_PORT" -map-id "$MAP_ID" "${SMOKE_TLS_ARGS[@]}")
    local -a extra=()
    # shellcheck disable=SC2206
    extra=(${TENANT_SMOKE_FLAGS:-})
    if ((${#extra[@]} > 0)); then SMOKE_ARGS+=("${extra[@]}"); fi
    if ((${#SMOKE_ENV[@]} > 0)); then SMOKE_ARGS=("${SMOKE_ENV[@]}" "${SMOKE_ARGS[@]}"); fi
    if command -v timeout > /dev/null 2>&1; then SMOKE_ARGS=(timeout "$SMOKE_TIMEOUT" "${SMOKE_ARGS[@]}"); fi
}

ENV_PREV_PRESENT=0 ENV_PREV_RAW=''
if ENV_PREV_RAW=$(tenant_env_get "$ENV_FILE" GAMESERVER_IMAGE); then ENV_PREV_PRESENT=1; fi
ENV_IMAGE=${ENV_PREV_RAW:-$TENANT_DEFAULT_GAMESERVER_IMAGE}

printf 'Tenant: %s\nCompose project: %s\nTarget image: %s\nCurrent env image: %s\nEnv file: %s\n' "$TENANT_ID" "$PROJECT" "$IMAGE" "$ENV_IMAGE" "$ENV_FILE"
printf 'Game server services: %s\nHealth timeout: %ss, poll: %ss\n' "${SERVICES[*]}" "$TIMEOUT" "$POLL"

if [[ $APPLY == 0 ]]; then
    if [[ -n $SMOKE_PREFLIGHT_ERROR ]]; then printf 'tenant: preflight: %s\n' "$SMOKE_PREFLIGHT_ERROR" >&2; fi
    if [[ -n $TLS_PREFLIGHT_ERROR ]]; then printf 'tenant: preflight: %s\n' "$TLS_PREFLIGHT_ERROR" >&2; fi
    printf 'Plan (nothing below runs without --apply):\n'
    run_plan() {
        printf '# 1. verify the image exists locally, else pull it\n'
        show docker image inspect --format '{{.Id}}' "$IMAGE"
        show docker pull "$IMAGE"
        printf '# 2. record the running image\n'
        tenant_compose_args ps -q "${SERVICES[0]}"; show "${COMPOSE_ARGS[@]}"
        show docker inspect --format $'{{.Config.Image}}\t{{.Image}}' '<container>'
        printf '# 3. save players: graceful stop (SIGTERM, compose stop grace period)\n'
        tenant_compose_args stop "${SERVICES[@]}"; show "${COMPOSE_ARGS[@]}"
        printf '# 4. swap: set GAMESERVER_IMAGE=%s in %s, then start\n' "$IMAGE" "$ENV_FILE"
        tenant_compose_args up -d --no-deps "${SERVICES[@]}"; show "${COMPOSE_ARGS[@]}"
        printf '# 5. health within %ss: container running the new image, registry heartbeat, /status\n' "$TIMEOUT"
        tenant_compose_args ps -q "${SERVICES[0]}"; show "${COMPOSE_ARGS[@]}"
        show docker inspect --format $'{{.State.Status}}\t{{.Image}}' '<container>'
        tenant_compose_args exec -T redis sh -c "$HEARTBEAT_SCRIPT"; show "${COMPOSE_ARGS[@]}"
        show curl -fsS --max-time 5 "$STATUS_URL"
        printf '# 6. smoketest\n'
        smoke_argv
        show cd ../smoketest
        show "${SMOKE_ARGS[@]}"
        printf '# 7. on any failure: automatic rollback to the previous image, then the same health checks\n'
        tenant_compose_args stop "${SERVICES[@]}"; show "${COMPOSE_ARGS[@]}"
        printf '#    restore GAMESERVER_IMAGE in %s\n' "$ENV_FILE"
        tenant_compose_args up -d --no-deps "${SERVICES[@]}"; show "${COMPOSE_ARGS[@]}"
        printf '# 8. record the attempt in %s; keep the last %s live images, prune older unused ones\n' "$HISTORY_FILE" "$KEEP"
    }
    run_plan
    printf 'DRY RUN: nothing executed (re-run with --apply)\n'
    exit 0
fi

# ---------------------------------------------------------------- apply ---

# Preflight, BEFORE anything stops a container: the swap needs tenant credentials,
# `go` (unless a prebuilt smoketest is provided) and `curl`
# (/status health check). A host without them would otherwise disconnect the players, fail
# the health or smoke step and only then roll back.
PREFLIGHT_ERROR=${SMOKE_PREFLIGHT_ERROR:-$TLS_PREFLIGHT_ERROR}
if [[ -n $PREFLIGHT_ERROR ]]; then
    printf 'tenant: %s; nothing changed (no container was stopped)\n' "$PREFLIGHT_ERROR" >&2
    tenant_history_append "$ENV_IMAGE" "$IMAGE" aborted "preflight: $PREFLIGHT_ERROR" ||
        printf 'WARNING: cannot write release history %s\n' "$HISTORY_FILE" >&2
    exit 1
fi
PREFLIGHT_MISSING=()
PREFLIGHT_TOOLS=(curl)
if [[ -z ${TENANT_SMOKETEST_BIN:-} ]]; then PREFLIGHT_TOOLS=(go curl); fi
for tool in "${PREFLIGHT_TOOLS[@]}"; do
    command -v "$tool" > /dev/null 2>&1 || PREFLIGHT_MISSING+=("$tool")
done
if ((${#PREFLIGHT_MISSING[@]} > 0)); then
    printf 'tenant: %s not found on PATH; nothing changed (no container was stopped)\n' "${PREFLIGHT_MISSING[*]}" >&2
    tenant_history_append "$ENV_IMAGE" "$IMAGE" aborted "preflight: ${PREFLIGHT_MISSING[*]} not found" ||
        printf 'WARNING: cannot write release history %s\n' "$HISTORY_FILE" >&2
    exit 1
fi

FROM_REF=$ENV_IMAGE FROM_ID='' HAD_CONTAINER=0 TO_ID='' FAIL_REASON='' HEALTH_REASON=''
ROLLBACK_BY_ID=0 ROLLBACK_TARGET=''

record() { # RESULT REASON
    tenant_history_append "$FROM_REF" "$IMAGE" "$1" "$2" || printf 'WARNING: cannot write release history %s\n' "$HISTORY_FILE" >&2
}

image_id() { # prints the local id of a ref, fails when absent
    local out
    show docker image inspect --format '{{.Id}}' "$1" >&2
    out=$(exec_cmd docker image inspect --format '{{.Id}}' "$1" 2> /dev/null) || return 1
    [[ -n $out ]] || return 1
    printf '%s' "${out%%$'\n'*}"
}

# Step 2: the image must exist locally or be pullable.
if capture docker image inspect --format '{{.Id}}' "$IMAGE" && [[ -n $CAPTURED ]]; then
    TO_ID=${CAPTURED%%$'\n'*}
else
    if run docker pull "$IMAGE" && capture docker image inspect --format '{{.Id}}' "$IMAGE" && [[ -n $CAPTURED ]]; then
        TO_ID=${CAPTURED%%$'\n'*}
    else
        printf 'tenant: image %s not found and pull failed; nothing changed\n' "$IMAGE" >&2
        record aborted 'image not found and pull failed'
        exit 1
    fi
fi
TO_ID=${TO_ID%$'\r'}

# Step 3: the image the tenant runs now.
if ccapture ps -q "${SERVICES[0]}" && [[ -n $CAPTURED ]]; then
    CONTAINER=${CAPTURED%%$'\n'*}
    CONTAINER=${CONTAINER%$'\r'}
    if capture docker inspect --format $'{{.Config.Image}}\t{{.Image}}' "$CONTAINER" && [[ $CAPTURED == *$'\t'* ]]; then
        FROM_REF=${CAPTURED%%$'\t'*}
        FROM_ID=${CAPTURED#*$'\t'}
        FROM_ID=${FROM_ID%$'\r'}
        HAD_CONTAINER=1
    fi
fi
if [[ $HAD_CONTAINER == 0 ]]; then
    FROM_ID=$(image_id "$FROM_REF") || FROM_ID=''
fi
if [[ $HAD_CONTAINER == 1 && $TO_ID == "$FROM_ID" ]]; then
    printf 'NO CHANGE: %s already live\n' "$IMAGE"
    exit 0
fi

# Step 4: a retagged ref must not roll back to the new image.
ROLLBACK_TARGET=$FROM_REF
if [[ -n $FROM_ID ]]; then
    NOW_ID=$(image_id "$FROM_REF") || NOW_ID=''
    if [[ $NOW_ID != "$FROM_ID" ]]; then ROLLBACK_BY_ID=1 ROLLBACK_TARGET=$FROM_ID; fi
fi
printf 'From image: %s (%s)\nTo image: %s (%s)\nRollback target: %s\n' "$FROM_REF" "${FROM_ID:-unknown}" "$IMAGE" "$TO_ID" "$ROLLBACK_TARGET"

# Health: per service, container running the expected image, registry heartbeat, /status.
CHK_A=FAIL CHK_B=FAIL CHK_C=FAIL
check_service() { # SERVICE EXPECTED_IMAGE_ID (empty = any)
    local svc=$1 want=$2 cid state img hb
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
    show "${SMOKE_ARGS[@]}"
    (cd -- "$DEPLOY_DIR/../smoketest" && "${SMOKE_ARGS[@]}") || status=$?
    if ((status == 0)); then return 0; fi
    if ((status == 124)); then SMOKE_REASON="smoketest: timed out after ${SMOKE_TIMEOUT}s"; else SMOKE_REASON="smoketest: failed (exit $status)"; fi
    return 1
}

swap_and_verify() {
    tenant_lock_held || { FAIL_REASON='state lock lost before swap'; return 1; }
    printf 'Env: GAMESERVER_IMAGE=%s in %s\n' "$IMAGE" "$ENV_FILE"
    tenant_env_rewrite "$ENV_FILE" GAMESERVER_IMAGE set "$IMAGE" || { FAIL_REASON='cannot rewrite env file'; return 1; }
    crun up -d --no-deps "${SERVICES[@]}" || { FAIL_REASON='compose up failed'; return 1; }
    tenant_internal_ports live || { FAIL_REASON='internal port exposure'; return 1; }
    wait_healthy "$TO_ID" || { FAIL_REASON=$HEALTH_REASON; return 1; }
    run_smoke || { FAIL_REASON=$SMOKE_REASON; return 1; }
    return 0
}

RB_REASON=''
rollback() {
    tenant_assert_locked
    crun stop "${SERVICES[@]}" || { RB_REASON='rollback: compose stop failed'; return 1; }
    if [[ $ROLLBACK_BY_ID == 1 ]]; then
        printf 'Env: GAMESERVER_IMAGE=%s (previous image by id) in %s\n' "$FROM_ID" "$ENV_FILE"
        tenant_env_rewrite "$ENV_FILE" GAMESERVER_IMAGE set "$FROM_ID" || { RB_REASON='rollback: cannot rewrite env file'; return 1; }
    elif [[ $ENV_PREV_PRESENT == 1 ]]; then
        printf 'Env: GAMESERVER_IMAGE=%s (previous value) in %s\n' "$ENV_PREV_RAW" "$ENV_FILE"
        tenant_env_rewrite "$ENV_FILE" GAMESERVER_IMAGE set "$ENV_PREV_RAW" || { RB_REASON='rollback: cannot rewrite env file'; return 1; }
    else
        printf 'Env: GAMESERVER_IMAGE removed (it was absent) from %s\n' "$ENV_FILE"
        tenant_env_rewrite "$ENV_FILE" GAMESERVER_IMAGE unset || { RB_REASON='rollback: cannot rewrite env file'; return 1; }
    fi
    crun up -d --no-deps "${SERVICES[@]}" || { RB_REASON='rollback: compose up failed'; return 1; }
    tenant_internal_ports live || { RB_REASON='rollback: internal port exposure'; return 1; }
    wait_healthy "$FROM_ID" || { RB_REASON="rollback: $HEALTH_REASON"; return 1; }
    return 0
}

# Keep the last KEEP live images per tenant; prune older ones that no tenant uses.
prune_images() {
    local img row env id other_env dir
    local -A protect=()
    local -a kept=() cands=()
    mapfile -t kept < <(tenant_history_live_images "$HISTORY_FILE" "$KEEP")
    for img in ${kept[@]+"${kept[@]}"} "$IMAGE" "$FROM_REF" "$FROM_ID" "$ROLLBACK_TARGET"; do
        if [[ -n $img ]]; then protect[$img]=1; fi
    done
    # The image the dev/staging/production stacks run, and what environments.tsv deploy dirs name.
    protect[$TENANT_DEFAULT_GAMESERVER_IMAGE]=1
    if [[ -r $ENVIRONMENTS ]]; then
        while IFS= read -r row || [[ -n $row ]]; do
            row=${row%$'\r'}
            [[ -n $row && $row != '#'* && $row != environment$'\t'* ]] || continue
            IFS=$'\t' read -r _ dir _ <<< "$row"
            if [[ -n $dir && -r $dir/backend/deploy/.env ]] && other_env=$(tenant_env_get "$dir/backend/deploy/.env" GAMESERVER_IMAGE) && [[ -n $other_env ]]; then
                protect[$other_env]=1
            fi
        done < "$ENVIRONMENTS"
    fi
    if [[ -f $REGISTRY ]]; then
        while IFS= read -r row || [[ -n $row ]]; do
            row=${row%$'\r'}
            env=${row%%$'\t'*}
            [[ $env == tenant-* ]] || continue
            id=${env#tenant-}
            [[ $id != "$TENANT_ID" ]] || continue
            if [[ -r $STATE_DIR/env/$id.env ]]; then
                if other_env=$(tenant_env_get "$STATE_DIR/env/$id.env" GAMESERVER_IMAGE) && [[ -n $other_env ]]; then
                    protect[$other_env]=1
                else
                    protect[$TENANT_DEFAULT_GAMESERVER_IMAGE]=1
                fi
            fi
            mapfile -t kept < <(tenant_history_live_images "$STATE_DIR/history/$id.tsv" "$KEEP")
            for img in ${kept[@]+"${kept[@]}"}; do
                if [[ -n $img ]]; then protect[$img]=1; fi
            done
        done < "$REGISTRY"
    fi
    [[ -f $HISTORY_FILE ]] || return 0
    mapfile -t cands < <(awk -F '\t' 'NR > 1 { sub(/\r$/, ""); if ($3 != "") print $3; if ($4 != "") print $4 }' "$HISTORY_FILE" | sort -u)
    for img in ${cands[@]+"${cands[@]}"}; do
        [[ -z ${protect[$img]:-} ]] || continue
        if capture docker ps -a --filter "ancestor=$img" -q && [[ -n $CAPTURED ]]; then
            printf 'Keeping %s: a container still uses it\n' "$img"
            continue
        fi
        if ! run docker image rm "$img"; then
            printf 'WARNING: could not remove image %s; deploy result unchanged\n' "$img" >&2
        fi
    done
    return 0
}

tenant_internal_ports config

# Step 5: save players. No -t: compose applies the service's stop grace period (SIGTERM first).
tenant_assert_locked
if ! crun stop "${SERVICES[@]}"; then
    printf 'tenant: graceful stop failed; trying to restore the running state\n' >&2
    crun up -d --no-deps "${SERVICES[@]}" || printf 'WARNING: could not restart %s after the failed stop\n' "${SERVICES[*]}" >&2
    record aborted 'graceful stop failed'
    exit 1
fi

if swap_and_verify; then
    record live 'healthy and smoke passed'
    prune_images
    printf 'APPLIED: %s live on %s\n' "${SERVICES[*]}" "$IMAGE"
    exit 0
fi

printf 'tenant: deploy of %s to %s failed (%s); rolling back to %s\n' "$TENANT_ID" "$IMAGE" "$FAIL_REASON" "$ROLLBACK_TARGET" >&2
if rollback; then
    record rolled-back "$FAIL_REASON"
    printf 'ROLLED BACK: %s serves %s again; deploy failed: %s\n' "${SERVICES[*]}" "$ROLLBACK_TARGET" "$FAIL_REASON" >&2
    exit 1
fi
record failed-rollback "$FAIL_REASON; $RB_REASON"
printf 'ROLLBACK FAILED: tenant %s is not healthy; wanted %s, previous image %s (%s). %s\n' "$TENANT_ID" "$IMAGE" "$FROM_REF" "$ROLLBACK_TARGET" "$RB_REASON" >&2
exit 1
