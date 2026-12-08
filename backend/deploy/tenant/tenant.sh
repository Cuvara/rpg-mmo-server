#!/usr/bin/env bash
# Tenant lifecycle facade. Mutating compose commands require --apply.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

usage() {
    printf 'Usage: tenant.sh provision <id> [--apply] [--reuse-secrets]\n       tenant.sh deprovision <id> [--apply] [--force]\n       tenant.sh list [--json]\n       tenant.sh status <id> [--json]\n       tenant.sh start|stop <id> [--apply]\n' >&2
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

load_row() {
    local row=$1 port
    IFS=$'\t' read -r ENVIRONMENT TENANT_DIR PROJECT PREFIX PORTS <<< "$row"
    TENANT_ID=${ENVIRONMENT#tenant-}
    ENV_FILE=$STATE_DIR/env/$TENANT_ID.env
    IFS=, read -r -a ROW_PORTS <<< "$PORTS"
    [[ ${#ROW_PORTS[@]} == ${#PORT_LABELS[@]} ]] || tenant_fail 'Malformed tenant port block'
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

list_tenants() {
    local row env first=1 i relative present
    if [[ $JSON == 1 ]]; then
        printf '{"tenants":['
    else
        printf 'TENANT\tPROJECT\tPORT_BLOCK\tGATEWAY\tGAME_UDP\tNAKAMA_HTTP\n'
    fi
    if [[ -f $REGISTRY ]]; then
        while IFS= read -r row || [[ -n $row ]]; do
            row=${row%$'\r'}
            env=${row%%$'\t'*}
            [[ $env == tenant-* ]] || continue
            load_row "$row"
            if [[ $JSON == 0 ]]; then
                printf '%s\t%s\t%s-%s\t%s\t%s\t%s\n' "$TENANT_ID" "$PROJECT" "${ROW_PORTS[0]}" "${ROW_PORTS[17]}" "${ROW_PORTS[0]}" "${ROW_PORTS[2]}" "${ROW_PORTS[8]}"
                continue
            fi
            [[ $first == 1 ]] || printf ','
            first=0
            relative=$(realpath -m --relative-to="$DEPLOY_DIR" -- "$ENV_FILE")
            present=false
            [[ ! -f $ENV_FILE ]] || present=true
            printf '{"tenant_id":'; json_string "$TENANT_ID"
            printf ',"environment":'; json_string "$ENVIRONMENT"
            printf ',"compose_project":'; json_string "$PROJECT"
            printf ',"name_prefix":'; json_string "$PREFIX"
            printf ',"deploy_dir":'; json_string "$TENANT_DIR"
            printf ',"env_file":'; json_string "$relative"
            printf ',"env_file_present":%s,"port_block":{"start":%d,"end":%d},"ports":{' "$present" "$((10#${ROW_PORTS[0]}))" "$((10#${ROW_PORTS[17]}))"
            for ((i=0; i<${#PORT_LABELS[@]}; i++)); do
                ((i == 0)) || printf ','
                json_string "${PORT_LABELS[i]}"
                printf ':%d' "$((10#${ROW_PORTS[i]}))"
            done
            printf '},"endpoints":{"gateway_tcp":%d,"game_udp":%d,"nakama_http":%d}}' "$((10#${ROW_PORTS[0]}))" "$((10#${ROW_PORTS[2]}))" "$((10#${ROW_PORTS[8]}))"
        done < "$REGISTRY"
    fi
    if [[ $JSON == 1 ]]; then printf ']}\n'; fi
}

tenant_status() {
    local output line service state health rest first=1 total=0 running=0 summary
    local -a services=() states=() healths=()
    tenant_compose_args ps --all --format '{{.Service}}\t{{.State}}\t{{.Health}}'
    { printf '+ '; printf '%q' "${COMPOSE_ARGS[0]}"; printf ' %q' "${COMPOSE_ARGS[@]:1}"; printf '\n'; } >&2
    output=$(cd -- "$DEPLOY_DIR" && "${COMPOSE_ARGS[@]}") || tenant_fail 'Docker compose status failed'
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
    if [[ $JSON == 0 ]]; then
        printf 'TENANT %s PROJECT %s\n' "$TENANT_ID" "$PROJECT"
        for ((i=0; i<total; i++)); do printf '%s\t%s\t%s\n' "${services[i]}" "${states[i]}" "${healths[i]}"; done
        return
    fi
    printf '{"tenant_id":'; json_string "$TENANT_ID"
    printf ',"compose_project":'; json_string "$PROJECT"
    printf ',"state":'; json_string "$summary"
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
    provision) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/provision-tenant.sh" "$@" ;;
    deprovision) exec bash "$(dirname -- "${BASH_SOURCE[0]}")/deprovision-tenant.sh" "$@" ;;
    list|status|start|stop) ;;
    *) usage ;;
esac
JSON=0 APPLY=0 ID=''
for arg in "$@"; do
    case "$arg" in
        --json) [[ $VERB == list || $VERB == status ]] || usage; JSON=1 ;;
        --apply) [[ $VERB == start || $VERB == stop ]] || usage; APPLY=1 ;;
        -*) usage ;;
        *) [[ $VERB != list && -z $ID ]] || usage; ID=$arg ;;
    esac
done
if [[ $VERB == list ]]; then
    # Setup paths and shared port labels; no tenant row, lock or Docker needed.
    tenant_setup listing
    list_tenants
    exit 0
fi
[[ -n $ID ]] || usage
tenant_setup "$ID"
if [[ $VERB == status ]]; then
    require_row
    tenant_status
    exit 0
fi
# Serialize the row lookup and command execution with provisioning/deprovisioning.
tenant_lock
require_row
if [[ $VERB == start ]]; then tenant_commands up -d; else tenant_commands down; fi
if [[ $APPLY == 0 ]]; then
    printf 'DRY RUN: nothing executed (re-run with --apply)\n'
    exit 0
fi
if [[ $VERB == start ]]; then
    ISOLATION_PORTS=''
    for ((i=0; i<${#PORT_LABELS[@]}; i++)); do
        ISOLATION_PORTS+=${ISOLATION_PORTS:+ }${PORT_LABELS[i]}:${ROW_PORTS[i]}
    done
    tenant_preflight
fi
(cd -- "$DEPLOY_DIR" && "${COMPOSE_ARGS[@]}") || tenant_fail "Docker compose $VERB failed"
if [[ $VERB == start ]]; then printf 'APPLIED: started %s\n' "$PROJECT"; else printf 'APPLIED: stopped %s\n' "$PROJECT"; fi
