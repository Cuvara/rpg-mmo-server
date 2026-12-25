#!/usr/bin/env bash
# Tenant lifecycle facade. Mutating compose commands require --apply.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

usage() {
    cat >&2 <<'USAGE'
Usage: tenant.sh provision <id> [--tier starter|standard] [--apply] [--reuse-secrets] [--tls-host <ip-or-dns>]... [--no-tls] [--no-sealed]
       tenant.sh deprovision <id> [--apply] [--force] [--firewall aws-sg]
       tenant.sh endpoint <id> (--host <dns-or-ipv4> | --close) [--apply] [--firewall aws-sg]
       tenant.sh tier <id> --to standard|starter [--apply]
       tenant.sh list [--json]
       tenant.sh status <id> [--json]
       tenant.sh logs <id> --since <RFC3339|unix> [--until <RFC3339|unix>] [--service <name>] [--max-lines N] [--max-bytes N] [--json]
       tenant.sh read-analytics-events <id> <after> <count>
       tenant.sh start <id> [--apply] [--build-plugin]
       tenant.sh stop <id> [--apply]
       tenant.sh deploy <id> --image <ref> [--apply]
       tenant.sh export <id> [--dir <export-root>] [--apply] [--json]
       tenant.sh purge <id> (--export-manifest <path> | --waiver <id>) [--apply] [--json]
       tenant.sh prune-retired [--apply] [--days N]
       tenant.sh history <id> [--json]
       tenant.sh secrets-migrate (<id> | --all) [--apply]
       tenant.sh rotate <id> <class> [--apply] [--client-release]
       tenant.sh check [--json]
TLS is on and sealed transport is required by default; --no-tls and --no-sealed are for local tests only.
USAGE
    exit 2
}

# Emit a JSON string without external runtime dependencies, including controls.
json_string() {
    local value=$1 char code i LC_ALL=C
    printf '"'
    for ((i=0; i<${#value}; i++)); do
        char=${value:i:1}
        case "$char" in
            '"') printf '\\"' ;;
            \\) printf '\\\\' ;;
            *)
                printf -v code '%d' "'$char"
                if ((code < 32)); then printf '\\u%04x' "$code"; else printf '%s' "$char"; fi
                ;;
        esac
    done
    printf '"'
}

# load_row and require_row live in lib.sh (shared with deploy-tenant.sh).

# Split one TSV line into FIELDS[0..5] without collapsing empty columns.
split_history_line() {
    local rest=$1 i
    FIELDS=()
    for ((i=0; i<5; i++)); do
        if [[ $rest == *$'\t'* ]]; then FIELDS+=("${rest%%$'\t'*}"); rest=${rest#*$'\t'}; else FIELDS+=("$rest"); rest=''; fi
    done
    FIELDS+=("$rest")
}

# Read only: prints the release history file as is, or JSON built from it.
print_history() {
    local line first=1 n=0 i
    local -a keys=(time tenant from_image to_image result reason)
    if [[ $JSON == 0 ]]; then
        if [[ -f $HISTORY_FILE ]]; then cat -- "$HISTORY_FILE"; else printf '%s\n' "$TENANT_HISTORY_HEADER"; fi
        return
    fi
    printf '{"tenant_id":'; json_string "$TENANT_ID"
    printf ',"deploys":['
    if [[ -f $HISTORY_FILE ]]; then
        while IFS= read -r line || [[ -n $line ]]; do
            line=${line%$'\r'}
            n=$((n+1))
            if ((n == 1)) || [[ -z $line ]]; then continue; fi
            split_history_line "$line"
            [[ $first == 1 ]] || printf ','
            first=0
            printf '{'
            for ((i=0; i<6; i++)); do
                ((i == 0)) || printf ','
                json_string "${keys[i]}"; printf ':'; json_string "${FIELDS[i]}"
            done
            printf '}'
        done < "$HISTORY_FILE"
    fi
    printf ']}\n'
}

list_tenants() {
    local row env first=1 i relative present
    if [[ $JSON == 1 ]]; then
        printf '{"tenants":['
    else
        printf 'TENANT\tPROJECT\tPORT_BLOCK\tGATEWAY\tGAME_UDP\tNAKAMA_HTTP\tTIER\n'
    fi
    if [[ -f $REGISTRY ]]; then
        while IFS= read -r row || [[ -n $row ]]; do
            row=${row%$'\r'}
            env=${row%%$'\t'*}
            [[ $env == tenant-* ]] || continue
            load_row "$row"
            if [[ $JSON == 0 ]]; then
                printf '%s\t%s\t%s-%s\t%s\t%s\t%s\t%s\n' "$TENANT_ID" "$PROJECT" "${ROW_PORTS[0]}" "${ROW_PORTS[${#ROW_PORTS[@]}-1]}" "${ROW_PORTS[0]}" "${ROW_PORTS[2]}" "${ROW_PORTS[8]}" "$TENANT_TIER"
                continue
            fi
            [[ $first == 1 ]] || printf ','
            first=0
            relative=$(realpath -m --relative-to="$DEPLOY_DIR" -- "$ENV_FILE")
            present=false
            [[ ! -f $ENV_FILE ]] || present=true
            printf '{"tenant_id":'; json_string "$TENANT_ID"
            printf ',"tier":'; json_string "$TENANT_TIER"
            printf ',"environment":'; json_string "$ENVIRONMENT"
            printf ',"compose_project":'; json_string "$PROJECT"
            printf ',"name_prefix":'; json_string "$PREFIX"
            printf ',"deploy_dir":'; json_string "$TENANT_DIR"
            printf ',"env_file":'; json_string "$relative"
            printf ',"env_file_present":%s,"port_block":{"start":%d,"end":%d},"ports":{' "$present" "$((10#${ROW_PORTS[0]}))" "$((10#${ROW_PORTS[${#ROW_PORTS[@]}-1]}))"
            for ((i=0; i<${#PORT_LABELS[@]}; i++)); do
                ((i == 0)) || printf ','
                json_string "${PORT_LABELS[i]}"
                printf ':%d' "$((10#${ROW_PORTS[i]}))"
            done
            printf '},"endpoints":{'
            for ((i=0; i<${#TENANT_ENDPOINT_INDICES[@]}; i++)); do
                ((i == 0)) || printf ','
                json_string "${TENANT_ENDPOINT_LABELS[i]}"
                printf ':%d' "$((10#${ROW_PORTS[${TENANT_ENDPOINT_INDICES[i]}]}))"
            done
            printf '}}'
        done < "$REGISTRY"
    fi
    if [[ $JSON == 1 ]]; then printf ']}\n'; fi
}

WATCH_START_COMMAND='docker compose --profile monitoring --profile tenant-watch up -d'

# Host readiness: a host with at least one registered tenant must run the
# platform tenant-watch container, or a tenant outage pages nobody (drill
# 2026-12-15-alert-webhook-coverage.md, gap 2). Read only. Needs tenant_setup.
# Sets CHECK_TENANTS, CHECK_WATCH_RUNNING (true|false), CHECK_READY (true|false),
# CHECK_REASON and CHECK_DOCKER_OK (true|false).
# The registry holds live tenants only: deprovision moves a tenant out of it
# (retired) and purge removes its state, so every tenant-* row counts.
tenant_watch_ready_eval() {
    local row env name out='' state
    CHECK_TENANTS=0 CHECK_WATCH_RUNNING=false CHECK_READY=false CHECK_REASON='' CHECK_DOCKER_OK=true
    if [[ -f $REGISTRY ]]; then
        while IFS= read -r row || [[ -n $row ]]; do
            row=${row%$'\r'}
            env=${row%%$'\t'*}
            [[ $env == tenant-* ]] || continue
            CHECK_TENANTS=$((CHECK_TENANTS+1))
        done < "$REGISTRY"
    fi
    name=${COMPOSE_NAME_PREFIX:-rpg}-tenant-watch
    if ! command -v docker >/dev/null 2>&1; then
        CHECK_DOCKER_OK=false
    else
        state=0
        if command -v timeout >/dev/null 2>&1; then
            out=$(timeout 15 docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null) || state=$?
        else
            out=$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null) || state=$?
        fi
        out=${out%$'\r'}
        [[ $state != 0 || $out != true ]] || CHECK_WATCH_RUNNING=true
        # Exit 1 is "no such container"; anything else means Docker itself failed.
        [[ $state == 0 || $state == 1 ]] || CHECK_DOCKER_OK=false
    fi
    if ((CHECK_TENANTS == 0)); then
        CHECK_READY=true
        CHECK_REASON='no registered tenants; tenant watch not required'
    elif [[ $CHECK_WATCH_RUNNING == true ]]; then
        CHECK_READY=true
        CHECK_REASON="tenant watch running, $CHECK_TENANTS registered tenant(s)"
    elif [[ $CHECK_DOCKER_OK == false ]]; then
        CHECK_REASON="tenant watch is not running on a host with $CHECK_TENANTS registered tenant(s); Docker is unavailable, so $name cannot be inspected"
    else
        CHECK_REASON="tenant watch is not running on a host with $CHECK_TENANTS registered tenant(s)"
    fi
}

# tenant.sh check [--json]: exit 0 when ready, 1 when not.
tenant_check() {
    tenant_watch_ready_eval
    if [[ $JSON == 1 ]]; then
        printf '{"ready":%s,"registered_tenants":%d,"tenant_watch_running":%s,"reason":' "$CHECK_READY" "$CHECK_TENANTS" "$CHECK_WATCH_RUNNING"
        json_string "$CHECK_REASON"
        printf '}\n'
    elif [[ $CHECK_READY == true ]]; then
        printf 'Host: READY (%s)\n' "$CHECK_REASON"
    else
        printf 'Host: NOT READY: tenant watch is not running on a host with %d registered tenant(s). Start it: %s (PILOT-ONBOARDING.md step 3.8)\n' "$CHECK_TENANTS" "$WATCH_START_COMMAND" >&2
        if [[ $CHECK_DOCKER_OK == false ]]; then printf 'Detail: Docker is unavailable, so the tenant-watch container cannot be inspected.\n' >&2; fi
    fi
    [[ $CHECK_READY == true ]]
}

# After a successful provision/start --apply: warn loudly, never change the
# exit status (the mutating action already succeeded). Always returns 0.
tenant_watch_warn() {
    tenant_watch_ready_eval
    [[ $CHECK_READY == false ]] || return 0
    {
        printf 'WARNING: ==============================================================\n'
        printf 'WARNING: HOST NOT READY: tenant watch is not running on a host with %d registered tenant(s).\n' "$CHECK_TENANTS"
        printf 'WARNING: Without it a tenant outage raises no alert.\n'
        printf 'WARNING: Start it: %s (PILOT-ONBOARDING.md step 3.8)\n' "$WATCH_START_COMMAND"
        printf 'WARNING: Verify with: tenant.sh check\n'
        printf 'WARNING: ==============================================================\n'
    } >&2
    return 0
}

tenant_status() {
    local output line service state health rest first=1 total=0 running=0 summary
    local tls=off tls_dir fingerprint='' public_host='' scheme=http i watched=false watch=off
    if [[ -f $WATCH_DIR/$TENANT_ID.targets ]]; then watched=true; watch=on; fi
    local -a services=() states=() healths=()
    tenant_compose_args ps --all --format '{{.Service}}\t{{.State}}\t{{.Health}}'
    { printf '+ '; printf '%q' "${COMPOSE_ARGS[0]}"; printf ' %q' "${COMPOSE_ARGS[@]:1}"; printf '\n'; } >&2
    output=$(tenant_compose_run ps --all --format '{{.Service}}\t{{.State}}\t{{.Health}}') || tenant_fail 'Docker compose status failed'
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        [[ -n $line ]] || continue
        # Parameter splitting preserves empty state and health columns.
        service=${line%%$'\t'*}
        rest=${line#*$'\t'}
        [[ $rest != "$line" ]] || tenant_fail 'Malformed Docker compose status output'
        state=${rest%%$'\t'*}
        if [[ $rest == *$'\t'* ]]; then health=${rest#*$'\t'}; else health=''; fi
        services+=("$service") states+=("$state") healths+=("$health")
        total=$((total+1))
        if [[ $state == running ]]; then running=$((running+1)); fi
    done <<< "$output"
    summary=partial
    if ((running == 0)); then summary=stopped; elif ((running == total)); then summary=running; fi
    tls_dir=$(tenant_env_get "$ENV_FILE" TLS_DIR) || true
    if [[ -n $tls_dir ]]; then
        tls=on
        scheme=https
        fingerprint=$(tenant_tls_fingerprint "$tls_dir/tls.crt") || tenant_fail 'Cannot read tenant TLS certificate'
    fi
    public_host=$(tenant_env_get "$ENV_FILE" TENANT_PUBLIC_HOST) || true
    if [[ $JSON == 0 ]]; then
        printf 'TENANT %s PROJECT %s\n' "$TENANT_ID" "$PROJECT"
        printf 'Tier: %s\n' "$TENANT_TIER"
        printf 'TLS: %s\n' "$tls"
        printf 'Watch: %s\n' "$watch"
        if [[ $tls == on ]]; then printf 'Certificate SHA-256 fingerprint: %s\n' "$fingerprint"; fi
        printf 'Public host: %s\n' "$public_host"
        for ((i=0; i<${#TENANT_ENDPOINT_INDICES[@]}; i++)); do
            printf '%s: %s %s:%s' "${TENANT_ENDPOINT_LABELS[i]}" "${TENANT_ENDPOINT_PROTOCOLS[i]}" "$public_host" "${ROW_PORTS[${TENANT_ENDPOINT_INDICES[i]}]}"
            if [[ ${TENANT_ENDPOINT_LABELS[i]} == nakama_http ]]; then printf ' (%s)' "$scheme"; fi
            printf '\n'
        done
        for ((i=0; i<total; i++)); do printf '%s\t%s\t%s\n' "${services[i]}" "${states[i]}" "${healths[i]}"; done
        return
    fi
    printf '{"tenant_id":'; json_string "$TENANT_ID"
    printf ',"tier":'; json_string "$TENANT_TIER"
    printf ',"compose_project":'; json_string "$PROJECT"
    printf ',"state":'; json_string "$summary"
    printf ',"tls":'; json_string "$tls"
    printf ',"watched":%s' "$watched"
    printf ',"tls_fingerprint":'; json_string "$fingerprint"
    printf ',"public_host":'; json_string "$public_host"
    printf ',"endpoints":{'
    for ((i=0; i<${#TENANT_ENDPOINT_INDICES[@]}; i++)); do
        ((i == 0)) || printf ','
        json_string "${TENANT_ENDPOINT_LABELS[i]}"; printf ':{"protocol":'; json_string "${TENANT_ENDPOINT_PROTOCOLS[i]}"
        printf ',"host":'; json_string "$public_host"
        printf ',"port":%d' "$((10#${ROW_PORTS[${TENANT_ENDPOINT_INDICES[i]}]}))"
        if [[ ${TENANT_ENDPOINT_LABELS[i]} == nakama_http ]]; then printf ',"scheme":'; json_string "$scheme"; fi
        printf '}'
    done
    printf '}'
    printf ',"services":['
    for ((i=0; i<total; i++)); do
        [[ $first == 1 ]] || printf ','
        first=0
        printf '{"service":'; json_string "${services[i]}"
        printf ',"state":'; json_string "${states[i]}"
        printf ',"health":'; json_string "${healths[i]}"
        printf '}'
    done
    printf ']}\n'
}

[[ $# -gt 0 ]] || usage
VERB=$1
shift
case "$VERB" in
    provision)
        # Not exec: after a successful --apply the host readiness is checked and
        # a WARNING is printed when the tenant watch is not running. The exit
        # status of provision-tenant.sh is returned unchanged.
        rc=0
        bash "$(dirname -- "${BASH_SOURCE[0]}")/provision-tenant.sh" "$@" || rc=$?
        if ((rc == 0)); then
            for arg in "$@"; do
                if [[ $arg == --apply ]]; then
                    # Own subshell: tenant_setup installs traps and may exit.
                    ( tenant_setup listing; tenant_watch_warn ) || true
                    break
                fi
            done
        fi
        exit "$rc" ;;
    deprovision) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/deprovision-tenant.sh" "$@" ;;
    deploy) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/deploy-tenant.sh" "$@" ;;
    export) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/export-tenant.sh" "$@" ;;
    purge) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/purge-tenant.sh" "$@" ;;
    prune-retired) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/prune-retired.sh" "$@" ;;
    endpoint) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/endpoint-tenant.sh" "$@" ;;
    tier) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/tier-tenant.sh" "$@" ;;
    logs) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/logs-tenant.sh" "$@" ;;
    read-analytics-events) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/analytics-tenant.sh" "$@" ;;
    secrets-migrate) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/secrets-migrate.sh" "$@" ;;
    rotate) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/rotate-tenant.sh" "$@" ;;
    list|status|start|stop|history|check) ;;
    *) usage ;;
esac
JSON=0 APPLY=0 BUILD_PLUGIN=0 ID=''
for arg in "$@"; do
    case "$arg" in
        --json) [[ $VERB == list || $VERB == status || $VERB == history || $VERB == check ]] || usage; JSON=1 ;;
        --apply) [[ $VERB == start || $VERB == stop ]] || usage; APPLY=1 ;;
        --build-plugin) [[ $VERB == start ]] || usage; BUILD_PLUGIN=1 ;;
        -*) usage ;;
        *) [[ $VERB != list && $VERB != check && -z $ID ]] || usage; ID=$arg ;;
    esac
done
if [[ $VERB == list ]]; then
    # Setup paths and shared port labels; no tenant row, lock or Docker needed.
    tenant_setup listing
    list_tenants
    exit 0
fi
if [[ $VERB == check ]]; then
    # Read only host readiness: no tenant id, no lock, no --apply.
    tenant_setup listing
    tenant_check
    exit $?
fi
[[ -n $ID ]] || usage
tenant_setup "$ID"
if [[ $VERB == history ]]; then
    # No lock, no Docker, no registry row: history survives deprovision.
    print_history
    exit 0
fi
if [[ $VERB == status ]]; then
    require_row
    tenant_status
    exit 0
fi
# Serialize the row lookup and command execution with provisioning/deprovisioning.
if [[ $APPLY == 1 ]]; then tenant_runtime_preflight; fi
tenant_lock
require_row
if [[ $VERB == start ]]; then
    tenant_secrets_refuse_plain
    if [[ $BUILD_PLUGIN == 1 ]]; then tenant_plugin_build; fi
    if [[ $APPLY == 1 ]]; then tenant_plugin_check || tenant_fail 'Nakama plugin required; no containers started'; fi
fi
if [[ $VERB == start ]]; then tenant_commands up -d; else tenant_commands down; fi
if [[ $APPLY == 0 ]]; then
    if [[ $VERB == stop ]]; then tenant_anon_volumes_remove "$TENANT_ID"; fi
    if [[ $VERB == start ]]; then tenant_watch_register; else tenant_watch_unregister; fi
    printf 'DRY RUN: nothing executed (re-run with --apply)\n'
    exit 0
fi
if [[ $VERB == start ]]; then
    ISOLATION_PORTS=''
    for ((i=0; i<${#PORT_LABELS[@]}; i++)); do
        ISOLATION_PORTS+=${ISOLATION_PORTS:+ }${PORT_LABELS[i]}:${ROW_PORTS[i]}
    done
    tenant_preflight
    tenant_secrets_load
    tenant_runtime_secrets_prepare
    tenant_runtime_tls_prepare
    tenant_internal_ports config
fi
tenant_anon_volumes_record "$TENANT_ID" "$PROJECT" || tenant_fail 'Cannot record tenant anonymous volumes; containers retained'
if [[ $VERB == stop ]]; then tenant_watch_unregister; fi
if [[ $VERB == start ]]; then
    tenant_compose_run up -d || tenant_fail "Docker compose $VERB failed"
else
    tenant_compose_run down || tenant_fail "Docker compose $VERB failed"
fi
if [[ $VERB == stop ]]; then
    tenant_runtime_tls_remove || tenant_fail 'Cannot remove tenant runtime TLS directory'
    # A tenant started before the per-account default also left files in the
    # legacy shared root; the containers are gone, so remove them too.
    tenant_runtime_legacy_cleanup || tenant_fail 'Cannot remove the legacy tenant runtime directory; containers already stopped'
    tenant_anon_volumes_remove "$TENANT_ID" || printf 'WARNING: anonymous volume ledger cleanup failed; tenant containers already stopped.\n' >&2
fi
if [[ $VERB == start ]]; then
    tenant_anon_volumes_record "$TENANT_ID" "$PROJECT" || tenant_fail 'Cannot record anonymous volumes of started tenant; retry stop before removing containers'
    if ! tenant_watch_register; then
        printf 'WARNING: tenant watch registration failed: %s\n' "$WATCH_ERROR" >&2
    fi
fi
if [[ $VERB == start ]]; then tenant_internal_ports live; fi
# `up -d` recreated every container whose runtime mount moved from the legacy
# shared root to the per-account root; drop the legacy copy once unmounted.
if [[ $VERB == start ]] && ! tenant_runtime_legacy_cleanup; then
    printf 'WARNING: the legacy runtime directory of %s was kept; see the message above.\n' "$TENANT_ID" >&2
fi
if [[ $VERB == start ]]; then TENANT_RUNTIME_KEEP=1; fi
if [[ $VERB == start ]]; then printf 'APPLIED: started %s\n' "$PROJECT"; else printf 'APPLIED: stopped %s\n' "$PROJECT"; fi
if [[ $VERB == start ]]; then tenant_watch_warn; fi
