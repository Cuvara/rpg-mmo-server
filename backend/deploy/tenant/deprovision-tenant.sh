#!/usr/bin/env bash
# Print teardown commands; --apply retires local state only after containers are
# gone. --force overrides the read-only Docker guard; never stops containers.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
FORCE=0
FIREWALL=''
ARGS=()
while (($#)); do
    case "$1" in
        --force) FORCE=1 ;;
        --firewall)
            if [[ $# -lt 2 || $2 != aws-sg ]]; then
                printf 'Expected --firewall aws-sg\n' >&2; exit 2
            fi
            FIREWALL=$2; shift ;;
        *) ARGS+=("$1") ;;
    esac
    shift
done
tenant_init "${ARGS[@]}"
if [[ $APPLY == 1 ]]; then tenant_runtime_preflight; fi
if [[ $FORCE == 1 && $APPLY != 1 ]]; then
    printf 'NOTE: --force has no effect without --apply; this is a dry run.\n' >&2
fi
declare -A RESERVED=()
tenant_read_registry "$ENVIRONMENTS"
tenant_lock
[[ -f $REGISTRY ]] || tenant_fail 'Tenant is not registered'
ROW=$(tenant_row "$TENANT_ID") || tenant_fail 'Tenant is not registered'
IFS=$'\t' read -r ENVIRONMENT TENANT_DIR PROJECT PREFIX PORTS <<< "$ROW"
load_row "$ROW"
if [[ -f $ENV_FILE ]]; then tenant_firewall_use_recorded; fi
tenant_firewall_validate
tenant_commands down
printf 'WARNING: the following command deletes the tenant databases and other named volumes.\n'
tenant_commands 'down --volumes'
tenant_firewall revoke plan
if [[ $APPLY == 1 ]]; then
    if [[ -z $FIREWALL && -f $ENV_FILE && $(tenant_env_get "$ENV_FILE" TENANT_FIREWALL_APPLIED) == aws-sg ]]; then
        printf 'WARNING: the three cloud firewall ingress rules stay open because --firewall was omitted.\n' >&2
        printf 'Before retirement, close them with: tenant.sh endpoint %s --close --apply --firewall aws-sg\n' "$TENANT_ID" >&2
        printf 'After retirement, run the three printed revoke-security-group-ingress commands (TENANT_FIREWALL_SG_ID=<security-group-id>).\n' >&2
    fi
    DOCKER_FAILED=0
    CONTAINERS=$(docker ps -a --filter "label=com.docker.compose.project=$PROJECT" --format '{{.Names}}') || DOCKER_FAILED=1
    if [[ $FORCE == 1 ]]; then
        if [[ $DOCKER_FAILED == 1 ]]; then
            printf 'WARNING: --force is retiring the env file the down commands need; Docker is unavailable or docker ps failed, so remaining containers are unknown.\n' >&2
        elif [[ -n $CONTAINERS ]]; then
            printf 'WARNING: --force is retiring the env file the down commands need; these containers remain for %s:\n%s\n' "$PROJECT" "$CONTAINERS" >&2
        else
            printf 'WARNING: --force is retiring the env file the down commands need; no containers remain for %s.\n' "$PROJECT" >&2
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
    tenant_assert_locked
    # Before any retirement step: decrypted files a pre-per-account start left
    # in the legacy shared root must not outlive the tenant.
    if ! tenant_runtime_legacy_cleanup; then
        if [[ $FORCE == 1 ]]; then
            printf 'WARNING: --force retires the tenant with its legacy runtime directory left in place; remove it as shown above once its containers are gone.\n' >&2
        else
            tenant_fail 'Cannot remove the legacy tenant runtime directory; nothing retired'
        fi
    fi
    if [[ $FORCE == 1 && $DOCKER_FAILED == 0 && -n $CONTAINERS ]]; then
        if ! tenant_anon_volumes_record "$TENANT_ID" "$PROJECT"; then
            printf 'WARNING: cannot record remaining tenant anonymous volumes; existing ledger retained.\n' >&2
        fi
    fi
    if [[ -e $TLS_CERT_DIR && -e $RETIRED_TLS_DIR ]]; then
        tenant_fail "Cannot retire TLS: $RETIRED_TLS_DIR already exists; preserve the correct client pin and repair state first"
    fi
    if [[ -e $(tenant_secrets_path) && -e $(tenant_secrets_retired_path) ]]; then
        tenant_fail 'Cannot retire secrets: retired secret store already exists; repair state first'
    fi
    tenant_firewall revoke execute || tenant_fail 'Firewall revoke failed; tenant state retained; re-run deprovision (idempotent)'
    if [[ $FIREWALL == aws-sg && -f $ENV_FILE ]]; then
        # Do not leave a retired env file claiming that revoked rules are open.
        tenant_firewall_clear_recorded || tenant_fail 'Cannot clear recorded firewall configuration'
    fi
    TEMP_REGISTRY=$(mktemp "$STATE_DIR/.registry.XXXXXX")
    awk -F '\t' -v name="$ENVIRONMENT" '$1 != name' "$REGISTRY" > "$TEMP_REGISTRY"
    mkdir -p -- "$STATE_DIR/retired"
    if [[ -e $(tenant_secrets_path) ]]; then
        chmod 600 "$(tenant_secrets_path)"
        mv -- "$(tenant_secrets_path)" "$(tenant_secrets_retired_path)"
    fi
    tenant_runtime_tls_remove || tenant_fail 'Cannot remove tenant runtime TLS directory'
    if [[ -e $TLS_CERT_DIR ]]; then
        mv -- "$TLS_CERT_DIR" "$RETIRED_TLS_DIR"
        # A move preserves the old directory mtime; start retention at retirement.
        touch -- "$RETIRED_TLS_DIR"
        printf 'TLS certificate directory retired to state/retired/%s.tls\n' "$TENANT_ID"
    fi
    if [[ -e $ENV_FILE ]]; then
        chmod 600 "$ENV_FILE"
        mv -- "$ENV_FILE" "$RETIRED_ENV_FILE"
        # mv preserves the source mtime.  Retirement age is measured from this
        # point, so touch after publishing the retired path.
        touch -- "$RETIRED_ENV_FILE"
    fi
    tenant_watch_unregister
    tenant_anon_volumes_remove "$TENANT_ID" || printf 'WARNING: anonymous volume ledger cleanup failed; continuing tenant retirement.\n' >&2
    mv -- "$TEMP_REGISTRY" "$REGISTRY"
    TEMP_REGISTRY=''
    printf 'APPLIED: removed tenant registry row; env file retired to state/retired/%s.env; containers and named volumes retained; recorded anonymous volume cleanup attempted\n' "$TENANT_ID"
else
    tenant_anon_volumes_remove "$TENANT_ID"
    tenant_watch_unregister
    printf 'Env file would be retired to state/retired/%s.env\n' "$TENANT_ID"
    if [[ -e $(tenant_secrets_path) ]]; then printf 'Encrypted secrets would be retired to state/retired/%s.secrets.age\n' "$TENANT_ID"; fi
    if [[ -e $TLS_CERT_DIR ]]; then printf 'TLS certificate directory would be retired to state/retired/%s.tls\n' "$TENANT_ID"; fi
    printf 'DRY RUN: nothing written (re-run with --apply)\n'
fi
