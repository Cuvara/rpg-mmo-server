#!/usr/bin/env bash
# Swap a tenant's game server image: stop gracefully (players are saved, ADR-6), start the
# new image, wait for the registry heartbeat and /status, run the smoketest, and restore the
# previous image by itself on any failure. Dry run by default; --apply acts.
# Exit codes: 0 live (or no change) / 1 refused, aborted, rolled back or failed / 2 usage.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
# Shared health/smoke primitives are also used by tenant rotation.  Keep the
# deploy-specific presentation and rollback policy in this file.
source "$(dirname -- "${BASH_SOURCE[0]}")/smoke.sh"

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

SHOW_CMDS=1
CAPTURED=''

tenant_lock
require_row
SERVICES=("${TENANT_GAMESERVER_SERVICES[@]}")
tenant_secrets_refuse_plain
if [[ $APPLY == 1 ]]; then
    # Recreating only the game servers must not split a tenant that still
    # mounts the legacy shared runtime root (secrets.sh).
    tenant_runtime_legacy_guard
    tenant_secrets_load
fi

tenant_smoke_init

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
        if ((${#SMOKE_ENV[@]})); then show "${SMOKE_ENV[@]}"; fi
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
# From this first compose call onwards, containers may mount the runtime pair.
# Keep it through every abort/rollback, and reuse its directory inode.
tenant_runtime_tls_prepare preserve
tenant_runtime_secrets_prepare
tenant_smoke_init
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
    TENANT_RUNTIME_KEEP=1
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
    if crun up -d --no-deps "${SERVICES[@]}"; then TENANT_RUNTIME_KEEP=1
    else printf 'WARNING: could not restart %s after the failed stop\n' "${SERVICES[*]}" >&2; fi
    record aborted 'graceful stop failed'
    exit 1
fi

if swap_and_verify; then
    TENANT_RUNTIME_KEEP=1
    record live 'healthy and smoke passed'
    prune_images
    printf 'APPLIED: %s live on %s\n' "${SERVICES[*]}" "$IMAGE"
    exit 0
fi

printf 'tenant: deploy of %s to %s failed (%s); rolling back to %s\n' "$TENANT_ID" "$IMAGE" "$FAIL_REASON" "$ROLLBACK_TARGET" >&2
if rollback; then
    TENANT_RUNTIME_KEEP=1
    record rolled-back "$FAIL_REASON"
    printf 'ROLLED BACK: %s serves %s again; deploy failed: %s\n' "${SERVICES[*]}" "$ROLLBACK_TARGET" "$FAIL_REASON" >&2
    exit 1
fi
record failed-rollback "$FAIL_REASON; $RB_REASON"
printf 'ROLLBACK FAILED: tenant %s is not healthy; wanted %s, previous image %s (%s). %s\n' "$TENANT_ID" "$IMAGE" "$FROM_REF" "$ROLLBACK_TARGET" "$RB_REASON" >&2
exit 1
