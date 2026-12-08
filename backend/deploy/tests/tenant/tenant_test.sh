#!/usr/bin/env bash
# Offline contract tests: all mutable state and fixtures live under mktemp.
# Run from the repository root: bash backend/deploy/tests/tenant/tenant_test.sh
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
PROVISION=$DEPLOY/tenant/provision-tenant.sh
DEPROVISION=$DEPLOY/tenant/deprovision-tenant.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export TENANT_STATE_DIR=$WORK/state TENANT_PREFLIGHT=skip
export TENANT_ENVIRONMENTS_TSV=$WORK/environments.tsv
export TENANT_ENV_EXAMPLE=$WORK/env.example TENANT_DEPLOY_ROOT=$WORK/deploy
export TENANT_DOCKER_LOG=$WORK/docker.log
export TENANT_DOCKER_WORK=$WORK
: > "$WORK/docker-ps.out"
mkdir "$WORK/bin" || exit 1
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_LOG"
printf '%s\n' "${TENANT_DOCKER_CALLER:-unknown}" >> "$TENANT_DOCKER_WORK/docker-callers.log"
[[ ! -e $TENANT_DOCKER_WORK/docker-fail && ${1:-} == ps ]] || exit 99
cat "$TENANT_DOCKER_WORK/docker-ps.out"
SHIM
chmod +x "$WORK/bin/docker" || exit 1
export PATH=$WORK/bin:$PATH
cp "$DEPLOY/.env.example" "$TENANT_ENV_EXAMPLE" || exit 1
cp "$DEPLOY/environments.tsv" "$TENANT_ENVIRONMENTS_TSV" || exit 1
# Reserve an interior port and a block's last port, not just block bases.
printf '\nfixture-a\t/fixture/a\tfixture-a\tfixture-a\t20009\nfixture-b\t/fixture/b\tfixture-b\tfixture-b\t20217\n' >> "$TENANT_ENVIRONMENTS_TSV"
cp "$TENANT_ENVIRONMENTS_TSV" "$WORK/environments.before" || exit 1
cases=0 failures=0
run_case() {
    local name=$1
    shift
    cases=$((cases+1))
    if ( "$@" ); then
        printf '%02d PASS %s\n' "$cases" "$name"
    else
        printf '%02d FAIL %s\n' "$cases" "$name"
        failures=$((failures+1))
    fi
}
expect_exit() {
    local expected=$1 actual
    shift
    TENANT_DOCKER_CALLER="${2:-unknown}" "$@" > "$WORK/stdout" 2> "$WORK/stderr"
    actual=$?
    [[ $actual == "$expected" ]] || {
        printf '    expected exit %s, got %s\n' "$expected" "$actual"
        return 1
    }
    if [[ $expected == 2 ]]; then [[ -s $WORK/stderr ]]; fi
}
env_value() {
    # The template also has commented examples of some keys. Read the effective
    # final assignment, as Compose does, without sourcing interpolation as code.
    awk -v key="$2=" 'index($0, key) == 1 {value=substr($0, length(key)+1); sub(/\r$/, "", value)} END {print value}' \
        "$TENANT_STATE_DIR/env/$1.env"
}
ports_for() { awk -F '\t' -v id="tenant-$1" '$1 == id {print $5}' "$TENANT_STATE_DIR/tenants.tsv"; }
snapshot() {
    if [[ -d $TENANT_STATE_DIR ]]; then
        (cd "$TENANT_STATE_DIR" && find . -type f -print0 | sort -z | xargs -0 -r sha256sum)
    fi
}
dry_provision() {
    expect_exit 0 bash "$PROVISION" preview || return 1
    [[ ! -e $TENANT_STATE_DIR ]] || return 1
    grep -q '^DRY RUN: nothing written (re-run with --apply)$' "$WORK/stdout" &&
        grep -q 'docker compose -p rpg-t-preview -f docker-compose.yml .*--profile realtime up -d$' "$WORK/stdout"
}
check_limits() {
    local id=$1 line key value count expected='Limits:'
    local -A limits=()
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*#?[[:space:]]*([A-Z0-9_]+_(CPU|MEM)_LIMIT)=(.*)$ ]]; then
            limits[${BASH_REMATCH[1]}]=${BASH_REMATCH[3]}
        fi
    done < "$TENANT_ENV_EXAMPLE"
    (( ${#limits[@]} > 0 )) || return 1
    while IFS= read -r key; do
        value=${limits[$key]}
        expected+=" $key=$value"
        if [[ -n $id ]]; then
            count=$(grep -Ec "^[[:space:]]*#?[[:space:]]*$key=" "$TENANT_STATE_DIR/env/$id.env")
            [[ $count == 1 && $(env_value "$id" "$key") == "$value" ]] || return 1
            grep -Fxq "$key=$value" "$TENANT_STATE_DIR/env/$id.env" || return 1
        fi
    done < <(printf '%s\n' "${!limits[@]}" | LC_ALL=C sort)
    [[ $(grep -c '^Limits:' "$WORK/stdout") == 1 ]] &&
        grep -Fxq "$expected" "$WORK/stdout"
}
dry_limits() {
    dry_provision && check_limits ''
}
fixture_limits() {
    local mode=$1 before after
    export TENANT_ENV_EXAMPLE=$WORK/limits-$mode.example
    case "$mode" in
        commented)
            sed -E 's/^([A-Z0-9_]+_(CPU|MEM)_LIMIT=)/# \1/' "$DEPLOY/.env.example" > "$TENANT_ENV_EXAMPLE" ;;
        repeated)
            cp "$DEPLOY/.env.example" "$TENANT_ENV_EXAMPLE"
            printf '\n# GATEWAY_CPU_LIMIT=0.75\r\nGATEWAY_MEM_LIMIT=192M\r\n' >> "$TENANT_ENV_EXAMPLE" ;;
        missing)
            sed -E '/^[[:space:]]*#?[[:space:]]*[A-Z0-9_]+_(CPU|MEM)_LIMIT=/d' "$DEPLOY/.env.example" > "$TENANT_ENV_EXAMPLE" ;;
        empty)
            cp "$DEPLOY/.env.example" "$TENANT_ENV_EXAMPLE"
            printf '\nGATEWAY_CPU_LIMIT=\r\n' >> "$TENANT_ENV_EXAMPLE" ;;
    esac
    if [[ $mode == missing || $mode == empty ]]; then
        before=$(snapshot)
        expect_exit 1 bash "$PROVISION" "limits-$mode" --apply || return 1
        after=$(snapshot)
        [[ $before == "$after" && ! -d $TENANT_STATE_DIR/.lock ]] &&
            grep -q 'resource limit' "$WORK/stderr"
    else
        apply_tenant "limits-$mode" && check_limits "limits-$mode"
    fi
}
apply_tenant() { expect_exit 0 bash "$PROVISION" "$1" --apply; }
check_ports() {
    local id csv port i base row ignored
    local -a ports=()
    local -A reserved=() allocated=()
    while IFS=$'\t' read -r row ignored ignored ignored csv; do
        case "$row" in ''|'#'*|environment) continue ;; esac
        IFS=, read -r -a ports <<< "${csv%$'\r'}"
        for port in "${ports[@]}"; do reserved[$port]=1; done
    done < "$TENANT_ENVIRONMENTS_TSV"
    for port in 6432 6433 7379 8349 8350 8351 9500 9000 9300 9502 9501 4100 8000 9002 9101 9103 {7000..7100}; do reserved[$port]=1; done
    for id in alpha bravo charlie; do
        csv=$(ports_for "$id")
        IFS=, read -r -a ports <<< "$csv"
        [[ ${#ports[@]} == 18 ]] || return 1
        base=${ports[0]}
        [[ $base =~ ^[0-9]+$ ]] || return 1
        (( base >= 20000 && base <= 29900 && (base-20000)%100 == 0 )) || return 1
        for ((i=0; i<18; i++)); do
            port=${ports[$i]}
            [[ $port == "$((base+i))" && -z ${reserved[$port]:-} && -z ${allocated[$port]:-} ]] || return 1
            allocated[$port]=1
        done
    done
    [[ ${#allocated[@]} == 54 ]] &&
        [[ $(ports_for alpha) == 20100,* && $(ports_for bravo) == 20300,* && $(ports_for charlie) == 20400,* ]]
}
check_identity() {
    local id=$1
    [[ $(env_value "$id" COMPOSE_PROJECT_NAME) == "rpg-t-$id" &&
       $(env_value "$id" COMPOSE_NAME_PREFIX) == "rpgt-$id" &&
       $(env_value "$id" DEPLOY_ENVIRONMENT) == "tenant-$id" ]] &&
        awk -F '\t' -v id="tenant-$id" -v dir="$TENANT_DEPLOY_ROOT/$id" \
            '$1 == id && $2 == dir {found++} END {exit found != 1}' "$TENANT_STATE_DIR/tenants.tsv"
}
check_secrets() {
    local id key value line default
    local -a keys=(POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY)
    local -A seen=() defaults=()
    while IFS= read -r key; do
        [[ -z $key ]] || keys+=("$key")
    done < <(sed -nE 's/^[[:space:]]*#?[[:space:]]*(MINIO_[A-Z0-9_]*(USER|PASSWORD|ACCESS_KEY|SECRET_KEY|TOKEN|CREDENTIALS?))=.*/\1/p' "$TENANT_ENV_EXAMPLE" | sort -u)
    for key in "${keys[@]}"; do
        while IFS= read -r line; do
            default=${line%$'\r'}
            [[ -z $default ]] || defaults[$default]=1
        done < <(sed -nE "s/^[[:space:]]*#?[[:space:]]*$key=(.*)/\1/p" "$TENANT_ENV_EXAMPLE")
    done
    for id in alpha bravo charlie; do
        for key in "${keys[@]}"; do
            value=$(env_value "$id" "$key")
            if [[ ! $value =~ ^[0-9a-f]{64}$ ]]; then
                printf '    missing or malformed secret: %s/%s\n' "$id" "$key"
                return 1
            fi
            [[ -z ${defaults[$value]:-} && -z ${seen[$value]:-} ]] || return 1
            seen[$value]=1
        done
    done
    (( ${#seen[@]} == 3*${#keys[@]} ))
}
duplicate_unchanged() {
    local before after
    before=$(snapshot)
    expect_exit 1 bash "$PROVISION" alpha --apply || return 1
    after=$(snapshot)
    [[ $before == "$after" ]]
}
dry_deprovision() {
    local before after docker_before docker_after
    before=$(snapshot)
    docker_before=$(cat "$TENANT_DOCKER_LOG" 2>/dev/null || true)
    expect_exit 0 bash "$DEPROVISION" bravo "$@" || return 1
    after=$(snapshot)
    docker_after=$(cat "$TENANT_DOCKER_LOG" 2>/dev/null || true)
    [[ $before == "$after" && $docker_before == "$docker_after" ]] &&
        grep -q -- '--profile realtime down$' "$WORK/stdout" &&
        grep -q -- '--profile realtime down --volumes$' "$WORK/stdout" &&
        grep -q '^DRY RUN: nothing written' "$WORK/stdout" || return 1
    if [[ ${1:-} == --force ]]; then
        grep -Fxq 'NOTE: --force has no effect without --apply; this is a dry run.' "$WORK/stderr"
    else
        [[ ! -s $WORK/stderr ]]
    fi
}
refuse_deprovision() {
    local mode=$1 before after
    if [[ $mode == containers ]]; then
        printf 'rpg-t-bravo-gateway-1\nrpg-t-bravo-redis-1\n' > "$WORK/docker-ps.out"
    else
        : > "$WORK/docker-fail"
    fi
    before=$(snapshot)
    expect_exit 1 bash "$DEPROVISION" bravo --apply || return 1
    after=$(snapshot)
    [[ $before == "$after" && ! -d $TENANT_STATE_DIR/.lock ]] || return 1
    grep -q -- '--profile realtime down$' "$WORK/stderr" || return 1
    if [[ $mode == containers ]]; then
        grep -q 'rpg-t-bravo-gateway-1' "$WORK/stderr" &&
            grep -q 'rpg-t-bravo-redis-1' "$WORK/stderr"
    else
        grep -q 'Docker is unavailable or docker ps failed' "$WORK/stderr"
    fi
}
force_deprovision() {
    local id=$1 mode=$2 before
    rm -f -- "$WORK/docker-fail"
    if [[ $mode == containers ]]; then
        printf 'rpg-t-%s-gateway-1\nrpg-t-%s-redis-1\n' "$id" "$id" > "$WORK/docker-ps.out"
    else
        : > "$WORK/docker-fail"
    fi
    apply_tenant "$id" || return 1
    awk -F '\t' -v id="tenant-$id" '$1 != id' "$TENANT_STATE_DIR/tenants.tsv" > "$WORK/force-remaining.tsv"
    before=$(sha256sum "$TENANT_STATE_DIR/env/bravo.env")
    expect_exit 0 bash "$DEPROVISION" --force "$id" --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/env/$id.env ]] &&
        cmp -s "$WORK/force-remaining.tsv" "$TENANT_STATE_DIR/tenants.tsv" &&
        [[ $(sha256sum "$TENANT_STATE_DIR/env/bravo.env") == "$before" ]] &&
        grep -q '^WARNING:.*env file the down commands need' "$WORK/stderr" || return 1
    if [[ $mode == containers ]]; then
        grep -q "these containers remain for rpg-t-$id:" "$WORK/stderr" &&
            grep -Fxq "rpg-t-$id-gateway-1" "$WORK/stderr" &&
            grep -Fxq "rpg-t-$id-redis-1" "$WORK/stderr" &&
            ! grep -q 'Docker is unavailable' "$WORK/stderr"
    else
        grep -q 'Docker is unavailable or docker ps failed, so remaining containers are unknown' "$WORK/stderr" &&
            ! grep -q 'these containers remain' "$WORK/stderr"
    fi
}
docker_calls_read_only() {
    [[ -s $TENANT_DOCKER_LOG && -s $WORK/docker-callers.log ]] || return 1
    ! grep -Fxq "$PROVISION" "$WORK/docker-callers.log" || return 1
    # Every invocation must be exactly the guarded read-only project query.
    ! grep -Ev '^ps -a --filter label=com\.docker\.compose\.project=rpg-t-[a-z0-9-]+ --format \{\{\.Names\}\}$' "$TENANT_DOCKER_LOG"
}
cleanup_one() {
    local before_alpha before_charlie
    rm -f -- "$WORK/docker-fail"
    : > "$WORK/docker-ps.out"
    before_alpha=$(sha256sum "$TENANT_STATE_DIR/env/alpha.env")
    before_charlie=$(sha256sum "$TENANT_STATE_DIR/env/charlie.env")
    awk -F '\t' '$1 != "tenant-bravo"' "$TENANT_STATE_DIR/tenants.tsv" > "$WORK/remaining.tsv"
    expect_exit 0 bash "$DEPROVISION" bravo --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/env/bravo.env ]] &&
        cmp -s "$WORK/remaining.tsv" "$TENANT_STATE_DIR/tenants.tsv" &&
        [[ $(sha256sum "$TENANT_STATE_DIR/env/alpha.env") == "$before_alpha" &&
           $(sha256sum "$TENANT_STATE_DIR/env/charlie.env") == "$before_charlie" ]]
}
reuse_slot() {
    apply_tenant delta && [[ $(ports_for delta) == 20300,* ]]
}
reserved_identity() {
    local column=$1
    local -a fields=(fixture /fixture/reserved fixture-project fixture-prefix 20500)
    case "$column" in
        0) fields[0]=tenant-reserved ;;
        1) fields[1]=$TENANT_DEPLOY_ROOT/reserved ;;
        2) fields[2]=rpg-t-reserved ;;
        3) fields[3]=rpgt-reserved ;;
    esac
    cp "$TENANT_ENVIRONMENTS_TSV" "$WORK/identity.tsv" || return 1
    printf '%s\t%s\t%s\t%s\t%s\n' "${fields[@]}" >> "$WORK/identity.tsv"
    TENANT_ENVIRONMENTS_TSV=$WORK/identity.tsv expect_exit 2 bash "$PROVISION" reserved
}

echo '== tenant scripts, offline fixtures (no containers touched) =='
for id in a 7 acme-42 abcdefghijklmnopqrstuvwx; do
    run_case "valid id: $id" expect_exit 0 bash "$PROVISION" "$id"
done
for script in "$PROVISION" "$DEPROVISION"; do
    for id in abcdefghijklmnopqrstuvwxy Upper under_score -edge edge- double--dash dev staging production local scratch; do
        run_case "${script##*/} rejects $id" expect_exit 2 bash "$script" "$id"
    done
    run_case "${script##*/} missing argument" expect_exit 2 bash "$script"
done
for column in 0 1 2 3; do
    run_case "derived identity reserved by column $column" reserved_identity "$column"
done
run_case 'provision dry run prints commands and writes nothing' dry_provision
run_case 'dry run prints sorted template limits and writes nothing' dry_limits
for id in alpha bravo charlie; do
    run_case "apply $id" apply_tenant "$id"
    run_case "template limits appear exactly once and uncommented: $id" check_limits "$id"
done
run_case 'three first-fit blocks: 54 unique ports, no reserved collision' check_ports
run_case 'all tenant secrets fresh, distinct, and free of template defaults' check_secrets
for id in alpha bravo charlie; do
    run_case "identity keys and deploy directory: $id" check_identity "$id"
done
run_case 'duplicate id refused without state changes' duplicate_unchanged
run_case 'deprovision dry run preserves state and prints both commands' dry_deprovision
run_case 'force without apply notes dry run and preserves state without Docker calls' dry_deprovision --force
run_case 'deprovision apply refuses containers without state changes' refuse_deprovision containers
run_case 'force deprovision with containers succeeds and warns' force_deprovision force-containers containers
run_case 'deprovision apply fails closed on Docker failure' refuse_deprovision failure
run_case 'force deprovision with Docker failure succeeds and warns' force_deprovision force-failure failure
run_case 'deprovision apply removes only selected tenant' cleanup_one
run_case 'first-fit reuses deprovisioned slot' reuse_slot
run_case 'deprovision unknown tenant exits 1' expect_exit 1 bash "$DEPROVISION" unknown
run_case 'reserved environment registry remains byte-identical' cmp -s "$WORK/environments.before" "$TENANT_ENVIRONMENTS_TSV"
run_case 'provision never invokes docker; all deprovision calls are read-only project queries' docker_calls_read_only
run_case 'commented template limits become uncommented tenant defaults' fixture_limits commented
run_case 'repeated CRLF limit assignments use the final value exactly once' fixture_limits repeated
run_case 'missing template limits fail closed without state changes' fixture_limits missing
run_case 'empty final template limit fails closed without state changes' fixture_limits empty

if (( failures != 0 || cases == 0 )); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"
    exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
