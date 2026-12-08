#!/usr/bin/env bash
# Print teardown commands; --apply forgets local state only after containers are
# gone. --force overrides the read-only Docker guard; never stops containers.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
FORCE=0
ARGS=()
for arg in "$@"; do
    if [[ $arg == --force ]]; then FORCE=1; else ARGS+=("$arg"); fi
done
tenant_init "${ARGS[@]}"
if [[ $FORCE == 1 && $APPLY != 1 ]]; then
    printf 'NOTE: --force has no effect without --apply; this is a dry run.\n' >&2
fi
declare -A RESERVED=()
tenant_read_registry "$ENVIRONMENTS"
tenant_lock
[[ -f $REGISTRY ]] || tenant_fail 'Tenant is not registered'
ROW=$(awk -F '\t' -v name="$ENVIRONMENT" '$1 == name { print; found=1 } END { if (!found) exit 1 }' "$REGISTRY") || tenant_fail 'Tenant is not registered'
[[ $ROW != *$'\n'* ]] || tenant_fail 'Duplicate tenant registry rows; repair registry first'
IFS=$'\t' read -r ENVIRONMENT TENANT_DIR PROJECT PREFIX PORTS <<< "$ROW"
tenant_commands down
printf 'WARNING: the following command deletes the tenant databases and other named volumes.\n'
tenant_commands 'down --volumes'
if [[ $APPLY == 1 ]]; then
    DOCKER_FAILED=0
    CONTAINERS=$(docker ps -a --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Names}}') || DOCKER_FAILED=1
    if [[ $FORCE == 1 ]]; then
        if [[ $DOCKER_FAILED == 1 ]]; then
            printf 'WARNING: --force is deleting the env file the down commands need; Docker is unavailable or docker ps failed, so remaining containers are unknown.\n' >&2
        elif [[ -n $CONTAINERS ]]; then
            printf 'WARNING: --force is deleting the env file the down commands need; these containers remain for %s:\n%s\n' "$PROJECT" "$CONTAINERS" >&2
        else
            printf 'WARNING: --force is deleting the env file the down commands need; no containers remain for %s.\n' "$PROJECT" >&2
        fi
    elif [[ $DOCKER_FAILED == 1 ]]; then
        printf 'tenant: Cannot check containers for %s: Docker is unavailable or docker ps failed; refusing to delete local state.\n' "$PROJECT" >&2
        tenant_commands down >&2
        exit 1
    elif [[ -n $CONTAINERS ]]; then
        printf 'tenant: Containers still exist for %s; run down before deprovisioning:\n%s\n' "$PROJECT" "$CONTAINERS" >&2
        tenant_commands down >&2
        exit 1
    fi
    TEMP_REGISTRY=$(mktemp "$STATE_DIR/.registry.XXXXXX")
    awk -F '\t' -v name="$ENVIRONMENT" '$1 != name' "$REGISTRY" > "$TEMP_REGISTRY"
    mv -- "$TEMP_REGISTRY" "$REGISTRY"
    TEMP_REGISTRY=''
    rm -f -- "$ENV_FILE"
    printf 'APPLIED: removed tenant registry row and env file; containers and volumes unchanged\n'
else
    printf 'DRY RUN: nothing written (re-run with --apply)\n'
fi
