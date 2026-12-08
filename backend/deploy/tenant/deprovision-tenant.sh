#!/usr/bin/env bash
# Print teardown commands; --apply forgets local state, never stops containers.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
tenant_init "$@"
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
    TEMP_REGISTRY=$(mktemp "$STATE_DIR/.registry.XXXXXX")
    awk -F '\t' -v name="$ENVIRONMENT" '$1 != name' "$REGISTRY" > "$TEMP_REGISTRY"
    mv -- "$TEMP_REGISTRY" "$REGISTRY"
    TEMP_REGISTRY=''
    rm -f -- "$ENV_FILE"
    printf 'APPLIED: removed tenant registry row and env file; containers and volumes unchanged\n'
else
    printf 'DRY RUN: nothing written (re-run with --apply)\n'
fi
