#!/usr/bin/env bash
# Offline tier-change contracts: Docker, HTTP and failures use local fixtures.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
TENANT=$DEPLOY/tenant/tenant.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
REAL_MV=$(command -v mv)
export REAL_MV
mkdir "$WORK/bin" || exit 1
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TIER_TEST_WORK/docker.log"
[[ ${1:-} == compose ]] || exit 99
case " $* " in
    *' ps '*)
        [[ ! -e $TIER_TEST_WORK/ps-fail ]] || exit 98
        cat "$TIER_TEST_WORK/ps.out" ;;
    *' exec -T postgres-game '*)
        cat >> "$TIER_TEST_WORK/sql.log"
        [[ ! -e $TIER_TEST_WORK/query-fail ]] || exit 97
        cat "$TIER_TEST_WORK/counts.out" ;;
    *' stop gameserver-dotnet-map02 '*)
        [[ ! -e $TIER_TEST_WORK/stop-fail ]] || exit 96
        sed -i 's/gameserver-dotnet-map02\trunning/gameserver-dotnet-map02\texited/' "$TIER_TEST_WORK/ps.out"
        [[ ! -e $TIER_TEST_WORK/saved-on-stop ]] || cp "$TIER_TEST_WORK/saved-on-stop" "$TIER_TEST_WORK/counts.out" ;;
    *' rm -f gameserver-dotnet-map02 '*) [[ ! -e $TIER_TEST_WORK/rm-fail ]] || exit 95 ;;
    *) exit 94 ;;
esac
SHIM
cat > "$WORK/bin/curl" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TIER_TEST_WORK/curl.log"
[[ ! -e $TIER_TEST_WORK/curl-fail ]] || exit 93
cat "$TIER_TEST_WORK/status.out"
SHIM
cat > "$WORK/bin/mv" <<'SHIM'
#!/usr/bin/env bash
if [[ ${!#} == "$TENANT_STATE_DIR/tenants.tsv" && " $* " == *'/.tier-registry.'* ]]; then
    [[ -f $TENANT_STATE_DIR/.lock/pid ]] || exit 92
    [[ ! -e $TIER_TEST_WORK/registry-fail ]] || exit 91
fi
exec "$REAL_MV" "$@"
SHIM
chmod +x "$WORK/bin/"* || exit 1
export PATH=$WORK/bin:$PATH
cases=0 failures=0

setup_fixture() {
    export TIER_TEST_WORK=$WORK/case-$cases
    export TENANT_STATE_DIR=$TIER_TEST_WORK/state TENANT_DEPLOY_ROOT=$TIER_TEST_WORK/deploy
    export TENANT_ENVIRONMENTS_TSV=$TIER_TEST_WORK/environments.tsv
    export TENANT_PREFLIGHT=skip TENANT_PLUGIN_CHECK=skip TENANT_LOCK_TIMEOUT=0
    # Avoid inheriting a parent suite's shim secrets/template/runtime settings.
    export TENANT_ENV_EXAMPLE=$DEPLOY/.env.example
    unset TENANT_FIREWALL_SG_ID TENANT_FIREWALL_CIDR TENANT_FIREWALL_REGION
    mkdir -p "$TENANT_STATE_DIR/env" || return 1
    cp "$DEPLOY/environments.tsv" "$TENANT_ENVIRONMENTS_TSV" || return 1
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$TENANT_STATE_DIR/tenants.tsv"
    printf 'tenant-sample\t%s/sample\trpg-t-sample\trpgt-sample\t%s\n' "$TENANT_DEPLOY_ROOT" "$(seq -s, 20000 20017)" >> "$TENANT_STATE_DIR/tenants.tsv"
    printf 'tenant-other\t%s/other\trpg-t-other\trpgt-other\t%s\n' "$TENANT_DEPLOY_ROOT" "$(seq -s, 20100 20117)" >> "$TENANT_STATE_DIR/tenants.tsv"
    # No tier key: legacy tenants must upgrade with the same original 18 ports.
    printf '# preserved operator comment\nTENANT_ID=sample\nGAMESERVER_CONTAINER_PORT=20002\nGAMESERVER_DB_MAX_POOL_SIZE=8\nGAMESERVER_SAVE_CONCURRENCY=4\nGAMESERVER_IMAGE=fixture:v1\n' > "$TENANT_STATE_DIR/env/sample.env"
    printf 'gameserver-dotnet-map02\trunning\npostgres-game\trunning\n' > "$TIER_TEST_WORK/ps.out"
    printf '{"map_id":"map_02","players_online":0}\n' > "$TIER_TEST_WORK/status.out"
    printf '0\n0\n-1\n' > "$TIER_TEST_WORK/counts.out"
    : > "$TIER_TEST_WORK/docker.log"
    : > "$TIER_TEST_WORK/curl.log"
}
run_case() {
    local label=$1
    shift
    cases=$((cases+1))
    if (setup_fixture && "$@"); then printf ' PASS %s\n' "$label"; else
        failures=$((failures+1)); printf ' FAIL %s\n' "$label"
        cat "$WORK/case-$cases/stdout" "$WORK/case-$cases/stderr" 2>/dev/null
    fi
}
invoke() { bash "$TENANT" tier sample "$@" > "$TIER_TEST_WORK/stdout" 2> "$TIER_TEST_WORK/stderr"; }
env_value() { sed -n "s/^$1=//p" "$TENANT_STATE_DIR/env/sample.env" | tail -n 1; }
ports() { awk -F '\t' '$1 == "tenant-sample" {print $5}' "$TENANT_STATE_DIR/tenants.tsv"; }
snapshot() {
    cp "$TENANT_STATE_DIR/env/sample.env" "$TIER_TEST_WORK/env.before" &&
        cp "$TENANT_STATE_DIR/tenants.tsv" "$TIER_TEST_WORK/registry.before"
}
unchanged() {
    cmp "$TIER_TEST_WORK/env.before" "$TENANT_STATE_DIR/env/sample.env" &&
        cmp "$TIER_TEST_WORK/registry.before" "$TENANT_STATE_DIR/tenants.tsv" &&
        [[ ! -e $TENANT_STATE_DIR/.lock && -z $(find "$TENANT_STATE_DIR" -name '.tier-*' -o -name '.tenant.*') ]]
}
no_mutations() { ! grep -Eq ' (stop|rm|up|down) ' "$TIER_TEST_WORK/docker.log"; }
make_standard() {
    invoke --to standard --apply || return 1
    : > "$TIER_TEST_WORK/docker.log"
    : > "$TIER_TEST_WORK/curl.log"
}
expect_refusal() {
    local pattern=$1 code=0
    shift
    snapshot || return 1
    invoke --to starter "$@" || code=$?
    [[ $code == 1 ]] && grep -q "Downgrade refused:.*$pattern" "$TIER_TEST_WORK/stderr" && unchanged
}
upgrade_dry() {
    snapshot && invoke --to standard && unchanged || return 1
    [[ ! -s $TIER_TEST_WORK/docker.log ]] &&
        grep -q 'Registry row:.*20018,20019' "$TIER_TEST_WORK/stdout" &&
        grep -Fxq 'TENANT_TIER=standard' "$TIER_TEST_WORK/stdout" &&
        grep -Fxq 'GAMESERVER_MAP02_CONTAINER_PORT=20018' "$TIER_TEST_WORK/stdout" &&
        grep -Fxq 'GAMESERVER_MAP02_METRICS_PORT=20019' "$TIER_TEST_WORK/stdout" &&
        grep -Fxq 'GAMESERVER_MAP02_PUBLIC_ADDR=:20018' "$TIER_TEST_WORK/stdout" &&
        grep -q 'authorize-security-group-ingress.*--protocol udp --port 20018' "$TIER_TEST_WORK/stdout" &&
        grep -q 'compose.map02.yml.*up -d --no-deps gameserver-dotnet-map02' "$TIER_TEST_WORK/stdout" &&
        grep -q '^DRY RUN:' "$TIER_TEST_WORK/stdout"
}
upgrade_apply() {
    invoke --to standard --apply || return 1
    [[ $(ports) == "$(seq -s, 20000 20019)" && $(env_value TENANT_TIER) == standard &&
       $(env_value GAMESERVER_MAP02_CONTAINER_PORT) == 20018 && $(env_value GAMESERVER_MAP02_METRICS_PORT) == 20019 &&
       $(env_value GAMESERVER_MAP02_PUBLIC_ADDR) == :20018 && $(env_value GAMESERVER_IMAGE) == fixture:v1 &&
       $(stat -c %a "$TENANT_STATE_DIR/env/sample.env") == 600 && ! -s $TIER_TEST_WORK/docker.log ]] || return 1
    grep -Fxq '# preserved operator comment' "$TENANT_STATE_DIR/env/sample.env" &&
        grep -q '^tenant-other.*20100,20101' "$TENANT_STATE_DIR/tenants.tsv" &&
        grep -Fxq 'DB connection budget: 2 x 8 + 4 reserved = 20 <= 20 (gamestate role)' "$TIER_TEST_WORK/stdout" &&
        grep -Fxq 'APPLIED: tier standard written; containers unchanged' "$TIER_TEST_WORK/stdout"
}
idempotent() {
    make_standard && snapshot && invoke --to standard --apply && unchanged &&
        grep -Fxq 'Already standard' "$TIER_TEST_WORK/stdout" && [[ ! -s $TIER_TEST_WORK/docker.log ]]
}
public_host() {
    printf 'TENANT_PUBLIC_HOST=game.example.com\n' >> "$TENANT_STATE_DIR/env/sample.env"
    invoke --to standard --apply && [[ $(env_value GAMESERVER_MAP02_PUBLIC_ADDR) == game.example.com:20018 ]]
}
upgrade_collision() {
    local source=$1 port=$2 file=$TENANT_ENVIRONMENTS_TSV code=0
    [[ $source != registry ]] || file=$TENANT_STATE_DIR/tenants.tsv
    printf 'reserved-extension\t/fixture/reserved\treserved-extension\treserved-extension\t%s\n' "$port" >> "$file"
    snapshot && { invoke --to standard --apply || code=$?; } &&
        [[ $code == 1 ]] && grep -q "port $port conflicts" "$TIER_TEST_WORK/stderr" && unchanged && no_mutations
}
bad_budget() {
    local key=$1 value=$2 code=0
    printf '%s=%s\n' "$key" "$value" >> "$TENANT_STATE_DIR/env/sample.env"
    snapshot && { invoke --to standard --apply || code=$?; } &&
        [[ $code == 1 ]] && grep -qi 'gamestate connection budget' "$TIER_TEST_WORK/stderr" && unchanged && no_mutations
}
players_present() {
    make_standard || return 1
    printf '{"players_online":3}\n' > "$TIER_TEST_WORK/status.out"
    expect_refusal '3 players online' --apply && no_mutations
}
invalid_status() {
    local body=$1
    make_standard || return 1
    printf '%s\n' "$body" > "$TIER_TEST_WORK/status.out"
    expect_refusal 'players_online' --apply && no_mutations
}
status_unreachable() {
    make_standard || return 1
    : > "$TIER_TEST_WORK/curl-fail"
    expect_refusal 'unreachable' --apply && no_mutations
}
state_present() {
    local counts=$1 table=$2
    make_standard || return 1
    printf '%b' "$counts" > "$TIER_TEST_WORK/counts.out"
    expect_refusal "$table.*rows for map_02" --apply && no_mutations
}
database_failure() {
    local mode=$1
    make_standard || return 1
    case "$mode" in
        down) printf 'gameserver-dotnet-map02\trunning\npostgres-game\texited\n' > "$TIER_TEST_WORK/ps.out" ;;
        query) : > "$TIER_TEST_WORK/query-fail" ;;
        missing) printf '0\n-1\n-1\n' > "$TIER_TEST_WORK/counts.out" ;;
        malformed) printf '0\nunknown\n-1\n' > "$TIER_TEST_WORK/counts.out" ;;
        inspect) : > "$TIER_TEST_WORK/ps-fail" ;;
    esac
    expect_refusal 'state\|query\|queried' --apply && no_mutations
}
downgrade_dry() {
    make_standard && snapshot && invoke --to starter && unchanged && no_mutations &&
        grep -q 'revoke-security-group-ingress.*--protocol udp --port 20018' "$TIER_TEST_WORK/stdout" &&
        grep -q 'stop gameserver-dotnet-map02' "$TIER_TEST_WORK/stdout"
}
downgrade_empty() {
    local mode=${1:-running}
    make_standard || return 1
    case "$mode" in
        absent) printf 'postgres-game\trunning\n' > "$TIER_TEST_WORK/ps.out"; : > "$TIER_TEST_WORK/curl-fail" ;;
        stopped) printf 'gameserver-dotnet-map02\texited\npostgres-game\trunning\n' > "$TIER_TEST_WORK/ps.out"; : > "$TIER_TEST_WORK/curl-fail" ;;
        duplicate-keys) printf 'GAMESERVER_MAP02_CONTAINER_PORT=12345\nGAMESERVER_MAP02_PUBLIC_ADDR=old:1\nGAMESERVER_MAP02_PUBLIC_ADDR=new:2\n' >> "$TENANT_STATE_DIR/env/sample.env" ;;
        alternate-schema) printf '0\n-1\n0\n' > "$TIER_TEST_WORK/counts.out" ;;
    esac
    invoke --to starter --apply || return 1
    [[ $(ports) == "$(seq -s, 20000 20017)" && $(env_value TENANT_TIER) == starter ]] &&
        ! grep -q '^GAMESERVER_MAP02_' "$TENANT_STATE_DIR/env/sample.env" &&
        grep -q ' stop gameserver-dotnet-map02$' "$TIER_TEST_WORK/docker.log" &&
        grep -q ' rm -f gameserver-dotnet-map02$' "$TIER_TEST_WORK/docker.log" &&
        [[ $(grep -c ' exec -T postgres-game ' "$TIER_TEST_WORK/docker.log") == 2 ]] &&
        grep -q 'public.character_state.*map_02' "$TIER_TEST_WORK/sql.log" &&
        grep -q 'public.characters.*map_02' "$TIER_TEST_WORK/sql.log" &&
        no_unrelated_mutations && invoke --to starter --apply && grep -Fxq 'Already starter' "$TIER_TEST_WORK/stdout"
}
no_unrelated_mutations() { ! grep -Eq ' (up|down) | (stop|rm -f) gameserver-dotnet$' "$TIER_TEST_WORK/docker.log"; }
save_on_stop() {
    make_standard || return 1
    printf '0\n1\n-1\n' > "$TIER_TEST_WORK/saved-on-stop"
    expect_refusal 'character_state.*rows for map_02' --apply &&
        grep -q ' stop gameserver-dotnet-map02$' "$TIER_TEST_WORK/docker.log" &&
        ! grep -q ' rm ' "$TIER_TEST_WORK/docker.log"
}
stop_or_remove_failure() {
    local mode=$1 action=$1
    make_standard || return 1
    : > "$TIER_TEST_WORK/$mode-fail"
    [[ $mode != rm ]] || action=remove
    expect_refusal "cannot $action map_02" --apply
}
publish_failure() {
    local direction=$1 code=0
    [[ $direction != starter ]] || make_standard || return 1
    : > "$TIER_TEST_WORK/registry-fail"
    snapshot && { invoke --to "$direction" --apply || code=$?; } &&
        [[ $code == 1 ]] && grep -q 'Cannot publish tier registry' "$TIER_TEST_WORK/stderr" && unchanged
}
locked() {
    local code=0
    snapshot || return 1
    mkdir "$TENANT_STATE_DIR/.lock"; printf 'other\n' > "$TENANT_STATE_DIR/.lock/pid"
    invoke --to standard --apply || code=$?
    [[ $code == 1 && $(cat "$TENANT_STATE_DIR/.lock/pid") == other ]] &&
        cmp "$TIER_TEST_WORK/env.before" "$TENANT_STATE_DIR/env/sample.env" &&
        cmp "$TIER_TEST_WORK/registry.before" "$TENANT_STATE_DIR/tenants.tsv"
}
usage_error() {
    local code=0
    snapshot && { invoke "$@" || code=$?; } && [[ $code == 2 ]] && unchanged
}
run_case 'legacy starter upgrade dry run prints row, keys, firewall and map_02 start without writes' upgrade_dry
run_case 'upgrade apply preserves 18 ports and adds map_02 atomically without Docker mutation' upgrade_apply
run_case 'second upgrade is idempotent' idempotent
run_case 'upgrade uses the tenant public hostname for map_02' public_host
run_case 'upgrade refuses an environments.tsv collision on new UDP port' upgrade_collision environment 20018
run_case 'upgrade refuses a registry collision on new metrics port' upgrade_collision registry 20019
run_case 'upgrade refuses a gamestate pool budget of 9' bad_budget GAMESERVER_DB_MAX_POOL_SIZE 9
run_case 'upgrade refuses invalid save concurrency' bad_budget GAMESERVER_SAVE_CONCURRENCY 9
run_case 'downgrade refuses players online without stopping containers' players_present
run_case 'downgrade refuses unreachable running map_02 status' status_unreachable
run_case 'downgrade refuses malformed status JSON' invalid_status '{"players_online":0'
run_case 'downgrade refuses missing player count' invalid_status '{}'
run_case 'downgrade refuses nested player count' invalid_status '{"other":{"players_online":0}}'
run_case 'downgrade refuses string player count' invalid_status '{"players_online":"0"}'
run_case 'downgrade refuses boolean player count' invalid_status '{"players_online":false}'
run_case 'downgrade refuses duplicate player counts' invalid_status '{"players_online":1,"players_online":0}'
run_case 'downgrade refuses status for a different map' invalid_status '{"players_online":0,"map_id":"map_01"}'
run_case 'downgrade refuses map_02 player_states rows' state_present '1\n0\n-1\n' player_states
run_case 'downgrade refuses deployed character_state rows' state_present '0\n2\n-1\n' character_state
run_case 'downgrade also refuses characters rows when that table exists' state_present '0\n0\n3\n' characters
run_case 'downgrade refuses postgres-game down' database_failure down
run_case 'downgrade refuses failed database queries' database_failure query
run_case 'downgrade refuses unproven character schema' database_failure missing
run_case 'downgrade refuses malformed database response' database_failure malformed
run_case 'downgrade refuses unavailable Docker status' database_failure inspect
run_case 'empty downgrade dry run probes without writes or container mutation' downgrade_dry
run_case 'empty downgrade stops and removes only map_02 and removes its keys' downgrade_empty
run_case 'absent map_02 still requires empty database state' downgrade_empty absent
run_case 'stopped map_02 does not require an HTTP response' downgrade_empty stopped
run_case 'downgrade removes every duplicate map_02 env assignment' downgrade_empty duplicate-keys
run_case 'downgrade supports an empty characters schema variant' downgrade_empty alternate-schema
run_case 'downgrade checks state again after graceful stop flushes saves' save_on_stop
run_case 'failed map_02 stop preserves tier state' stop_or_remove_failure stop
run_case 'failed map_02 removal preserves tier state' stop_or_remove_failure rm
run_case 'failed upgrade registry publication restores previous env and cleans candidates' publish_failure standard
run_case 'failed downgrade registry publication restores previous env and cleans candidates' publish_failure starter
run_case 'apply respects another operation holding the state lock' locked
run_case 'missing tier is a usage error' usage_error
run_case 'unknown tier is a usage error' usage_error --to unknown
run_case 'repeated tier option is a usage error' usage_error --to standard --to starter
printf 'RESULT: %d passed, %d failed\n' "$((cases-failures))" "$failures"
((failures == 0 && cases > 0))
