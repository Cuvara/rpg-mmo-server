#!/usr/bin/env bash
# Persist a public endpoint and plan (or explicitly apply) its three ingress rules.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"
usage() {
    printf 'Usage: tenant.sh endpoint <id> (--host <dns-or-ipv4> | --close) [--apply] [--firewall aws-sg]\n' >&2
    exit 2
}
APPLY=0 FIREWALL='' HOST='' CLOSE=0 ID=''
while (($#)); do
    case "$1" in
        --apply) APPLY=1 ;;
        --host) (($# >= 2)) && [[ -z $HOST ]] || usage; HOST=$2; tenant_public_host_valid "$HOST" || usage; shift ;;
        --close) CLOSE=1 ;;
        --firewall) (($# >= 2)) && [[ $2 == aws-sg ]] || usage; FIREWALL=$2; shift ;;
        -*) usage ;;
        *) [[ -z $ID ]] || usage; ID=$1 ;;
    esac
    shift
done
[[ -n $ID ]] || usage
if [[ $CLOSE == 1 ]]; then [[ -z $HOST ]] || usage; else [[ -n $HOST ]] || usage; fi
tenant_setup "$ID"
tenant_lock
require_row
if [[ $CLOSE == 1 ]]; then tenant_firewall_use_recorded; fi
tenant_firewall_validate
if [[ $APPLY == 1 && $FIREWALL == aws-sg && $CLOSE == 0 && $(tenant_env_get "$ENV_FILE" TENANT_FIREWALL_APPLIED) == aws-sg ]]; then
    # AWS authorization is additive: never orphan the rules needed for teardown.
    for key in CIDR SG_ID REGION; do
        recorded=$(tenant_env_get "$ENV_FILE" "TENANT_FIREWALL_APPLIED_$key") || recorded=''
        case "$key" in
            CIDR) requested=${TENANT_FIREWALL_CIDR:-0.0.0.0/0} ;;
            SG_ID) requested=${TENANT_FIREWALL_SG_ID:-} ;;
            REGION) requested=${TENANT_FIREWALL_REGION:-} ;;
        esac
        [[ $requested == "$recorded" ]] || tenant_fail "TENANT_FIREWALL_$key differs from TENANT_FIREWALL_APPLIED_$key; run tenant.sh endpoint $ID --close --apply --firewall aws-sg first"
    done
fi
ACTION=authorize
if [[ $CLOSE == 1 ]]; then
    ACTION=revoke
    printf 'Unset TENANT_PUBLIC_HOST\nGAMESERVER_PUBLIC_ADDR=:%s\n' "${ROW_PORTS[2]}"
else
    printf 'TENANT_PUBLIC_HOST=%s\nGAMESERVER_PUBLIC_ADDR=%s:%s\n' "$HOST" "$HOST" "${ROW_PORTS[2]}"
fi
if [[ $TENANT_TIER == standard ]]; then
    printf 'GAMESERVER_MAP02_PUBLIC_ADDR=%s:%s\n' "$HOST" "${ROW_PORTS[18]}"
fi
if [[ $APPLY == 1 ]]; then
    tenant_assert_locked
    if [[ $CLOSE == 1 ]]; then
        # Remove every duplicate assignment so an older host cannot become active.
        while tenant_env_get "$ENV_FILE" TENANT_PUBLIC_HOST >/dev/null; do
            tenant_env_rewrite "$ENV_FILE" TENANT_PUBLIC_HOST unset || tenant_fail 'Cannot unset public host'
        done
    else
        tenant_env_rewrite "$ENV_FILE" TENANT_PUBLIC_HOST set "$HOST" || tenant_fail 'Cannot write public host'
    fi
    tenant_env_rewrite "$ENV_FILE" GAMESERVER_PUBLIC_ADDR set "${HOST}:${ROW_PORTS[2]}" || tenant_fail 'Cannot write game public address'
    if [[ $TENANT_TIER == standard ]]; then
        tenant_env_rewrite "$ENV_FILE" GAMESERVER_MAP02_PUBLIC_ADDR set "${HOST}:${ROW_PORTS[18]}" || tenant_fail 'Cannot write map_02 public address'
    fi
fi
printf 'NOTE: restart the game server with tenant.sh stop/start or deploy to advertise the address.\n'
if [[ $APPLY == 1 && $FIREWALL == aws-sg && $CLOSE == 0 ]]; then
    # Keep recovery configuration even if authorize only partially succeeds.
    tenant_firewall_record_applied || tenant_fail 'Cannot record firewall configuration'
fi
tenant_firewall "$ACTION" || tenant_fail 'Firewall change failed; env changes remain; re-run the endpoint command (idempotent)'
if [[ $APPLY == 1 && $FIREWALL == aws-sg && $CLOSE == 1 ]]; then
    tenant_firewall_clear_recorded || tenant_fail 'Cannot clear recorded firewall configuration'
fi
if [[ $APPLY == 0 ]]; then printf 'DRY RUN: nothing written (re-run with --apply)\n'; fi
