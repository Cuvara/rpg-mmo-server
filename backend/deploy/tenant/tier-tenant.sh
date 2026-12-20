#!/usr/bin/env bash
# Change the persisted map tier; upgrades only print the container start command.
set -euo pipefail
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

usage() {
    printf 'Usage: tenant.sh tier <id> --to standard|starter [--apply]\n' >&2
    exit 2
}
APPLY=0 ID='' TARGET=''
while (($#)); do
    case "$1" in
        --apply) APPLY=1 ;;
        --to) (($# >= 2)) && [[ -z $TARGET ]] || usage; TARGET=$2; shift ;;
        -*) usage ;;
        *) [[ -z $ID ]] || usage; ID=$1 ;;
    esac
    shift
done
[[ -n $ID && ( $TARGET == starter || $TARGET == standard ) ]] || usage
tenant_setup "$ID"
tenant_lock
require_row
if [[ $TENANT_TIER == "$TARGET" ]]; then printf 'Already %s\n' "$TARGET"; exit 0; fi

downgrade_refused() { tenant_fail "Downgrade refused: $*"; }

# A successful Docker query is required even when the map container is absent.
check_players() {
    local require_stopped=${1:-0} output line service state rest status players map_state='' database_state=''
    output=$(tenant_compose_run ps --all --format '{{.Service}}\t{{.State}}') ||
        downgrade_refused 'cannot determine map_02 or postgres-game container state'
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        [[ -n $line ]] || continue
        [[ $line == *$'\t'* ]] || downgrade_refused 'malformed Docker compose status'
        service=${line%%$'\t'*}; rest=${line#*$'\t'}; state=${rest%%$'\t'*}
        [[ -n $state ]] || downgrade_refused 'missing Docker container state'
        case "$service" in
            gameserver-dotnet-map02)
                [[ -z $map_state ]] || downgrade_refused 'multiple map_02 containers'
                map_state=$state ;;
            postgres-game)
                [[ -z $database_state ]] || downgrade_refused 'multiple postgres-game containers'
                database_state=$state ;;
        esac
    done <<< "$output"
    [[ $database_state == running ]] || downgrade_refused 'postgres-game must be running to prove map_02 state empty'
    case "$map_state" in
        ''|exited|created) return 0 ;;
        running) ;;
        *) downgrade_refused "cannot prove map_02 empty in container state $map_state" ;;
    esac
    [[ $require_stopped == 0 ]] || downgrade_refused 'map_02 is still running after stop'
    local metrics_port
    metrics_port=$(tenant_env_get "$ENV_FILE" GAMESERVER_MAP02_METRICS_PORT) ||
        downgrade_refused 'missing map_02 metrics port'
    [[ $metrics_port == "${ROW_PORTS[19]}" ]] || downgrade_refused 'map_02 metrics port differs from registry'
    status=$(curl -fsS --connect-timeout 3 --max-time 5 "http://127.0.0.1:$metrics_port/status") ||
        downgrade_refused 'map_02 /status is unreachable'
    # Require valid JSON and a top-level nonnegative integer, not a nested match,
    # a string, a boolean or an unrelated service response. Never print the body.
    players=$(printf '%s' "$status" | python3 -c '
import json, sys
def unique(pairs):
    result = {}
    for key, value in pairs:
        if key in result: raise ValueError("duplicate JSON key")
        result[key] = value
    return result
try:
    data = json.load(sys.stdin, object_pairs_hook=unique)
    players = data["players_online"]
    if type(players) is not int or players < 0:
        raise ValueError("invalid players_online")
    if data.get("map_id", "map_02") != "map_02":
        raise ValueError("wrong map")
    print(players)
except (ValueError, KeyError, TypeError):
    sys.exit(1)
') || downgrade_refused 'cannot prove players_online from map_02 /status'
    [[ $players == 0 ]] || downgrade_refused "map_02 has $players players online"
}

check_state() {
    local output count i
    local -a counts=() tables=(player_states character_state characters)
    # The deployed schema uses character_state (migration 002_characters).
    # Also guard a characters table if a deployment has that schema variant.
    # Missing player_states, both character tables, or any query error refuses.
    output=$(printf '%s\n' \
        "SELECT count(*) FROM public.player_states WHERE map_id = 'map_02';" \
        "SELECT CASE WHEN to_regclass('public.character_state') IS NULL THEN 'SELECT -1;' ELSE 'SELECT count(*) FROM public.character_state WHERE map_id = ''map_02'';' END" \
        '\gexec' \
        "SELECT CASE WHEN to_regclass('public.characters') IS NULL THEN 'SELECT -1;' ELSE 'SELECT count(*) FROM public.characters WHERE map_id = ''map_02'';' END" \
        '\gexec' |
        tenant_compose_run exec -T postgres-game sh -c \
            'export PGCONNECT_TIMEOUT=5 PGOPTIONS="-c statement_timeout=5000 -c lock_timeout=5000"; exec psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 -At' 2>/dev/null) ||
        downgrade_refused 'cannot query postgres-game map_02 state'
    mapfile -t counts <<< "$output"
    [[ ${#counts[@]} == 3 ]] || downgrade_refused 'cannot prove map_02 state from database response'
    for ((i=0; i<3; i++)); do
        count=${counts[i]%$'\r'}; counts[i]=$count
        if ((i > 0)) && [[ $count == -1 ]]; then continue; fi
        [[ $count =~ ^[0-9]+$ ]] || downgrade_refused "cannot query ${tables[i]} map_02 state"
        [[ $count =~ ^0+$ ]] || downgrade_refused "${tables[i]} has $count rows for map_02"
    done
    [[ ${counts[1]} != -1 || ${counts[2]} != -1 ]] ||
        downgrade_refused 'neither character_state nor characters could be queried'
}

# A tier change only accepts the allocator's contiguous block, retaining every
# existing port. Check the entire resulting block against all other owners.
BASE=$((10#${ROW_PORTS[0]}))
((BASE >= 20000 && BASE <= 29900 && (BASE-20000)%100 == 0)) || tenant_fail 'Malformed tenant port block'
for ((i=0; i<${#ROW_PORTS[@]}; i++)); do
    ((10#${ROW_PORTS[i]} == BASE+i)) || tenant_fail 'Malformed tenant port block'
done
declare -A RESERVED=()
tenant_read_registry "$ENVIRONMENTS"
tenant_read_registry "$REGISTRY" 1
while IFS= read -r port; do RESERVED[$port]=1; done < <(tenant_fixed_reserved_ports)
tenant_tier_apply "$TARGET"
NEW_PORTS=''
for ((i=0; i<${#PORT_KEYS[@]}; i++)); do
    port=$((BASE+i))
    [[ -z ${RESERVED[$port]:-} ]] || tenant_fail "Tenant port $port conflicts with another reserved port"
    NEW_PORTS+=${NEW_PORTS:+,}$port
done
NEW_ROW=$(printf '%s\t%s\t%s\t%s\t%s' "$ENVIRONMENT" "$TENANT_DIR" "$PROJECT" "$PREFIX" "$NEW_PORTS")
DB_POOL=$(tenant_env_get "$ENV_FILE" GAMESERVER_DB_MAX_POOL_SIZE) || DB_POOL=8
SAVE_CONCURRENCY=$(tenant_env_get "$ENV_FILE" GAMESERVER_SAVE_CONCURRENCY) || SAVE_CONCURRENCY=4
DB_SERVERS=${#TENANT_GAMESERVER_SERVICES[@]}
tenant_db_budget_check "$DB_SERVERS" "$DB_POOL" "$SAVE_CONCURRENCY"
HOST=$(tenant_env_get "$ENV_FILE" TENANT_PUBLIC_HOST) || HOST=''
[[ -z $HOST ]] || tenant_public_host_valid "$HOST" || tenant_fail 'Stored env file has an invalid TENANT_PUBLIC_HOST'

# Probes/removal need the old standard overlay until publication is complete.
if [[ $TARGET == starter ]]; then
    tenant_tier_apply standard
    check_players
    check_state
fi
printf 'Tenant: %s\nTarget tier: %s\nRegistry row: %s\nTENANT_TIER=%s\n' "$TENANT_ID" "$TARGET" "$NEW_ROW" "$TARGET"
printf 'DB connection budget: %s x %s + %s reserved = %s <= %s (gamestate role)\n' \
    "$DB_SERVERS" "$DB_POOL" "$TENANT_GAMESTATE_RESERVED_CONNECTIONS" \
    "$((DB_SERVERS * DB_POOL + TENANT_GAMESTATE_RESERVED_CONNECTIONS))" "$TENANT_GAMESTATE_CONNECTION_LIMIT"
if [[ $TARGET == standard ]]; then
    printf 'GAMESERVER_MAP02_CONTAINER_PORT=%s\nGAMESERVER_MAP02_METRICS_PORT=%s\nGAMESERVER_MAP02_PUBLIC_ADDR=%s:%s\n' \
        "$((BASE+18))" "$((BASE+19))" "$HOST" "$((BASE+18))"
else
    printf 'Unset GAMESERVER_MAP02_CONTAINER_PORT GAMESERVER_MAP02_METRICS_PORT GAMESERVER_MAP02_PUBLIC_ADDR\n'
    tenant_commands stop gameserver-dotnet-map02
    tenant_commands rm -f gameserver-dotnet-map02
fi
# Print just the appended UDP rule; cloud changes remain operator actions.
tenant_firewall_use_recorded
tenant_firewall_validate
TENANT_ENDPOINT_INDICES=(18) TENANT_ENDPOINT_PROTOCOLS=(udp) TENANT_ENDPOINT_LABELS=(game_udp_map02)
ROW_PORTS[18]=$((BASE+18))
if [[ $TARGET == standard ]]; then
    tenant_firewall authorize plan
    tenant_commands up -d --no-deps gameserver-dotnet-map02
else
    tenant_firewall revoke plan
fi
if [[ $APPLY == 0 ]]; then
    printf 'DRY RUN: nothing written or stopped (re-run with --apply)\n'
    exit 0
fi

# Build both candidates under the state lock. Each file is published by rename;
# retain the old env until the registry rename succeeds, restoring it on error.
# This is not a filesystem-wide transaction across power loss: the normal
# registry/env tier cross-check refuses an interrupted pair for manual recovery.
TIER_CANDIDATE='' TIER_BACKUP='' TIER_PUBLISHING=0
tier_cleanup() {
    local result=$?
    [[ ${BASHPID:-$$} == "$TENANT_CLEANUP_PID" ]] || return "$result"
    if [[ $TIER_PUBLISHING == 1 && -n $TEMP_REGISTRY && -e $TEMP_REGISTRY ]]; then
        if ! mv -f -- "$TIER_BACKUP" "$ENV_FILE"; then
            printf 'tenant: Cannot restore tier env; recover it from %s before another operation\n' "$TIER_BACKUP" >&2
            TIER_BACKUP=''
            result=1
        fi
    fi
    [[ -z $TIER_CANDIDATE ]] || rm -f -- "$TIER_CANDIDATE"
    [[ -z $TIER_BACKUP ]] || rm -f -- "$TIER_BACKUP"
    tenant_cleanup
    return "$result"
}
trap tier_cleanup EXIT
TIER_CANDIDATE=$(mktemp "$STATE_DIR/env/.tier-env.XXXXXX")
cp -- "$ENV_FILE" "$TIER_CANDIDATE"
tenant_env_rewrite "$TIER_CANDIDATE" TENANT_TIER set "$TARGET"
if [[ $TARGET == standard ]]; then
    tenant_env_rewrite "$TIER_CANDIDATE" GAMESERVER_MAP02_CONTAINER_PORT set "$((BASE+18))"
    tenant_env_rewrite "$TIER_CANDIDATE" GAMESERVER_MAP02_METRICS_PORT set "$((BASE+19))"
    tenant_env_rewrite "$TIER_CANDIDATE" GAMESERVER_MAP02_PUBLIC_ADDR set "$HOST:$((BASE+18))"
else
    for key in GAMESERVER_MAP02_CONTAINER_PORT GAMESERVER_MAP02_METRICS_PORT GAMESERVER_MAP02_PUBLIC_ADDR; do
        while tenant_env_get "$TIER_CANDIDATE" "$key" >/dev/null; do
            tenant_env_rewrite "$TIER_CANDIDATE" "$key" unset
        done
    done
fi
TEMP_REGISTRY=$(mktemp "$STATE_DIR/.tier-registry.XXXXXX")
while IFS= read -r line || [[ -n $line ]]; do
    if [[ ${line%%$'\t'*} == "$ENVIRONMENT" ]]; then printf '%s\n' "$NEW_ROW";
    else printf '%s\n' "$line"; fi
done < "$REGISTRY" > "$TEMP_REGISTRY"
chmod 600 "$TIER_CANDIDATE" "$TEMP_REGISTRY"
TIER_BACKUP=$(mktemp "$STATE_DIR/env/.tier-backup.XXXXXX")
cp -p -- "$ENV_FILE" "$TIER_BACKUP"
if [[ $TARGET == starter ]]; then
    tenant_assert_locked
    tenant_compose_run stop gameserver-dotnet-map02 || downgrade_refused 'cannot stop map_02; tenant state unchanged'
    # Graceful stop may flush state that arrived after the initial probes.
    check_players 1
    check_state
    tenant_compose_run rm -f gameserver-dotnet-map02 || downgrade_refused 'cannot remove map_02; tenant state unchanged'
fi
tenant_assert_locked
TIER_PUBLISHING=1
mv -f -- "$TIER_CANDIDATE" "$ENV_FILE"
TIER_CANDIDATE=''
mv -f -- "$TEMP_REGISTRY" "$REGISTRY" || tenant_fail 'Cannot publish tier registry; restoring previous env'
TEMP_REGISTRY=''
TIER_PUBLISHING=0
if [[ $TARGET == standard ]]; then
    printf 'APPLIED: tier standard written; containers unchanged\n'
else
    printf 'APPLIED: tier starter written; map_02 container removed\n'
fi
