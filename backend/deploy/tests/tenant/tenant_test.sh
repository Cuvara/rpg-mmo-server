#!/usr/bin/env bash
# Offline contract tests: all mutable state and fixtures live under mktemp.
# Run from the repository root: bash backend/deploy/tests/tenant/tenant_test.sh
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# PATH before the id/stat shim dir is prepended: standalone suites run on this one.
ORIGINAL_PATH=$PATH
DEPLOY=$(cd -- "$HERE/../.." && pwd)
PROVISION=$DEPLOY/tenant/provision-tenant.sh
DEPROVISION=$DEPLOY/tenant/deprovision-tenant.sh
TENANT=$DEPLOY/tenant/tenant.sh
DEPLOY_P=$(cd -- "$DEPLOY" && pwd -P)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
# shellcheck source=fake-age.sh
source "$HERE/fake-age.sh"
tenant_test_secrets_setup "$WORK" || exit 1
export TENANT_STATE_DIR=$WORK/state TENANT_PREFLIGHT=skip
export TENANT_WATCH_DIR=$WORK/watch
# Legacy lifecycle cases stub Docker and do not need a host-built plugin.
# Dedicated plugin cases below use auto and their own deploy-tree fixture.
export TENANT_PLUGIN_CHECK=skip
export TENANT_ENVIRONMENTS_TSV=$WORK/environments.tsv
export TENANT_ENV_EXAMPLE=$WORK/env.example TENANT_DEPLOY_ROOT=$WORK/deploy
export TENANT_DOCKER_LOG=$WORK/docker.log
export TENANT_DOCKER_WORK=$WORK
: > "$WORK/docker-ps.out"
: > "$WORK/compose-ps.out"
: > "$WORK/docker-calls.log"
mkdir "$WORK/bin" "$WORK/pytools" || exit 1
# The shim records every call (docker.log: arguments; docker-callers.log: calling
# script; docker-calls.log: caller, working directory, arguments) and answers from
# fixture files: docker-ps.out for `ps`, volumes-<project>.out for `volume ls`,
# compose-ps.out for `compose ... ps`, port-<container>.out for `port <container>`
# and project-<container>.out for the compose-project label `inspect`. docker-fail,
# volume-fail and compose-fail make the matching command fail.
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
w=$TENANT_DOCKER_WORK caller=${TENANT_DOCKER_CALLER:-unknown}
printf '%s\n' "$*" >> "$TENANT_DOCKER_LOG"
printf '%s\n' "$caller" >> "$w/docker-callers.log"
printf '%s\t%s\t%s\n' "$caller" "$(pwd -P)" "$*" >> "$w/docker-calls.log"
case "${1:-}" in
    build)
        [[ ! -e $w/plugin-build-fail.flag ]] || exit 96
        if [[ ! -e $w/plugin-build-empty.flag ]]; then
            mkdir -p modules
            printf 'fixture plugin\n' > modules/nakama.so
        fi ;;
    ps)
        [[ ! -e $w/docker-fail ]] || exit 99
        if [[ -e $w/anonymous-fixtures ]]; then
            for arg in "$@"; do
                case "$arg" in label=com.docker.compose.project=*)
                    file=$w/containers-${arg#*project=}.out
                    [[ ! -f $file ]] || cat "$file"
                    exit 0 ;;
                esac
            done
        fi
        cat "$w/docker-ps.out" ;;
    port)
        file=$w/port-${2:-}.out
        [[ ! -f $file ]] || cat "$file" ;;
    volume)
        if [[ ${2:-} == inspect ]]; then
            file=$w/label-${!#}.out
            [[ ! -e $w/volume-inspect-fail ]] || { echo 'Cannot connect to the Docker daemon' >&2; exit 98; }
            [[ -f $file ]] || { printf 'Error response from daemon: get %s: no such volume\n' "${!#}" >&2; exit 98; }
            cat "$file"; exit 0
        elif [[ ${2:-} == rm ]]; then
            printf '%s\n' "${!#}" >> "$w/removed-volumes.out"
            [[ ! -e $w/volume-rm-fail ]] || exit 98
            rm -f -- "$w/label-${!#}.out"
            exit 0
        fi
        [[ ! -e $w/volume-fail && ${2:-} == ls ]] || exit 98
        for arg in "$@"; do
            case "$arg" in
                label=com.docker.compose.project=*)
                    [[ ! -f $w/volumes-${arg#*project=}.out ]] || cat "$w/volumes-${arg#*project=}.out" ;;
            esac
        done ;;
    inspect)
        # Exactly the live-port owner lookup; the anonymous-volume mount lookup
        # also names the project label and must reach its own fixture below.
        if [[ ${2:-} == --format && ${3:-} == '{{index .Config.Labels "com.docker.compose.project"}}' ]]; then
            file=$w/project-${!#}.out
            [[ ! -f $file ]] || cat "$file"
            exit 0
        fi
        if [[ -e $w/anonymous-fixtures && ${2:-} == --format ]]; then
            cat "$w/mounts-${!#}.out"; exit $?
        fi
        echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]' ;;
    compose)
        case " $* " in
            *" config --environment "*) echo BIND_INTERNAL=127.0.0.1; exit 0 ;;
            *" config --format json "*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}'; exit 0 ;;
            *" ps --all --quiet "*) echo fixture-container; exit 0 ;;
        esac
        [[ ! -e $w/compose-fail ]] || exit 97
        if [[ -e $w/anonymous-fixtures && " $* " == *' down '* ]]; then
            if [[ -e $w/corrupt-ledger-on-down ]]; then
                printf 'invalid-volume\n' > "$TENANT_STATE_DIR/volumes/anon.anonymous"
            fi
            for ((i=1; i<=$#; i++)); do
                if [[ ${!i} == -p ]]; then
                    i=$((i+1)); : > "$w/containers-${!i}.out"; break
                fi
            done
        fi
        case " $* " in *" ps "*) cat "$w/compose-ps.out" ;; esac ;;
    *) exit 99 ;;
esac
exit 0
SHIM
chmod +x "$WORK/bin/docker" || exit 1
# The live port check reads `ss -ltun`: answer from ss.out so host listeners
# never leak into the allocation under test.
: > "$WORK/ss.out"
cat > "$WORK/bin/ss" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/ss.log"
cat "$TENANT_DOCKER_WORK/ss.out"
SHIM
chmod +x "$WORK/bin/ss" || exit 1
# Ownership is an offline contract: never chown fixture keys away from the test
# operator (snapshots must remain readable). Record the exact owner request and
# exercise both root and non-root paths, without using the host's sudo policy.
export TENANT_TEST_REAL_ID TENANT_TEST_REAL_CHMOD TENANT_TEST_REAL_STAT
TENANT_TEST_REAL_ID=$(command -v id)
TENANT_TEST_REAL_CHMOD=$(command -v chmod)
TENANT_TEST_REAL_STAT=$(command -v stat)
export TENANT_TEST_UID=0
cat > "$WORK/bin/id" <<'SHIM'
#!/usr/bin/env bash
if [[ ${1:-} == -u ]]; then printf '%s\n' "$TENANT_TEST_UID"; else exec "$TENANT_TEST_REAL_ID" "$@"; fi
SHIM
cat > "$WORK/bin/chown" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/chown.log"
[[ ${TENANT_TEST_CHOWN_FAIL:-0} != 1 ]]
SHIM
# TENANT_TEST_SUDO_STRICT=1 models the hp-deploy runner, whose only sudoers
# rule is `/usr/bin/chown 65532\:65532 *`: it permits exactly the probe
# `sudo -n -l /usr/bin/chown 65532:65532 -- <path>` and the call
# `sudo -n chown 65532:65532 -- <path>`, and refuses (exit 1, logged to
# sudo-refused.log) everything else. TENANT_TEST_SUDO_NO_CHOWN=1 models a
# policy that allows other commands (so the old `sudo -n true` probe would
# pass) but not chown. `-l` lists a command's permission without running it.
cat > "$WORK/bin/sudo" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/sudo.log"
[[ ${TENANT_TEST_SUDO_DENY:-0} != 1 && ${1:-} == -n ]] || exit 1
if [[ ${TENANT_TEST_SUDO_STRICT:-0} == 1 ]]; then
    if [[ $# == 6 && $2 == -l && $3 == /usr/bin/chown && $4 == 65532:65532 && $5 == -- ]]; then exit 0; fi
    if [[ $# == 5 && $2 == chown && $3 == 65532:65532 && $4 == -- ]]; then shift; exec "$@"; fi
    printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/sudo-refused.log"
    exit 1
fi
shift
if [[ ${1:-} == -l ]]; then
    shift
    [[ ${TENANT_TEST_SUDO_NO_CHOWN:-0} != 1 || ${1##*/} != chown ]] || exit 1
    exit 0
fi
[[ ${TENANT_TEST_SUDO_NO_CHOWN:-0} != 1 || ${1##*/} != chown ]] || exit 1
exec "$@"
SHIM
cat > "$WORK/bin/chmod" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/chmod.log"
exec "$TENANT_TEST_REAL_CHMOD" "$@"
SHIM
cat > "$WORK/bin/stat" <<'SHIM'
#!/usr/bin/env bash
# Match the effective-user simulation for fixture identity/runtime ownership.
path=${!#}
# Runtime secret files and the runtime TLS key belong to the container uid on a
# real host; report that owner so removal is proven not to depend on it.
if [[ -n ${TENANT_TEST_RUNTIME_FILE_OWNER:-} && ${2:-} == %u && -f $path && ! -L $path &&
      ( $path == "$TENANT_RUNTIME_DIR"/*/secrets/* || $path == "$TENANT_RUNTIME_DIR"/*/tls/tls.key ) ]]; then
    printf '%s\n' "$TENANT_TEST_RUNTIME_FILE_OWNER"
    exit 0
fi
if [[ $path == "$TENANT_SECRETS_IDENTITY" || $path == "$TENANT_RUNTIME_DIR" || $path == "$TENANT_RUNTIME_DIR/"* ]]; then
    case "${2:-}" in
        %u) printf '%s\n' "$TENANT_TEST_UID"; exit 0 ;;
        %u:%a) printf '%s:%s\n' "$TENANT_TEST_UID" "$("$TENANT_TEST_REAL_STAT" -c %a -- "$path")"; exit 0 ;;
    esac
fi
exec "$TENANT_TEST_REAL_STAT" "$@"
SHIM
chmod +x "$WORK/bin/id" "$WORK/bin/chown" "$WORK/bin/sudo" "$WORK/bin/chmod" "$WORK/bin/stat" || exit 1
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
    local key
    while IFS= read -r key; do
        if [[ $key == "$2" ]]; then
            decrypted_value "$TENANT_STATE_DIR/secrets/$1.env.age" "$2"
            return
        fi
    done < <(secret_keys; printf '%s\n' GAME_DB_URL)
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
    # shellcheck disable=SC2034 # read by the sourced library, or a placeholder field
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
    [[ $(env_value "$id" TENANT_ID) == "$id" &&
       $(env_value "$id" COMPOSE_PROJECT_NAME) == "rpg-t-$id" &&
       $(env_value "$id" COMPOSE_NAME_PREFIX) == "rpgt-$id" &&
       $(env_value "$id" DEPLOY_ENVIRONMENT) == "tenant-$id" ]] &&
        awk -F '\t' -v id="tenant-$id" -v dir="$TENANT_DEPLOY_ROOT/$id" \
            '$1 == id && $2 == dir {found++} END {exit found != 1}' "$TENANT_STATE_DIR/tenants.tsv"
}
check_secrets() {
    local id key value line default
    local -a keys=(POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY ANALYTICS_PLAYER_KEY)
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
    fi
    # Provision --apply fails closed without docker ps (live port check), so
    # Docker fails only for the deprovision under test.
    apply_tenant "$id" || return 1
    if [[ $mode != containers ]]; then : > "$WORK/docker-fail"; fi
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
    local caller cwd args
    [[ -s $WORK/docker-calls.log ]] || return 1
    # Each script may only run its own guarded read-only project query.
    # shellcheck disable=SC2034 # read by the sourced library, or a placeholder field
    while IFS=$'\t' read -r caller cwd args; do
        case "$caller" in
            "$PROVISION")
                printf '%s\n' "$args" | grep -Eq '^(volume ls -q --filter label=com\.docker\.compose\.project=rpg-t-[a-z0-9-]+|compose .* config --(environment|format json)|ps --format \{\{\.Names\}\}|port [A-Za-z0-9_.-]+|inspect --format \{\{index \.Config\.Labels "com\.docker\.compose\.project"\}\} [A-Za-z0-9_.-]+)$' || return 1 ;;
            "$DEPROVISION")
                printf '%s\n' "$args" | grep -Eq '^(ps -a --filter label=com\.docker\.compose\.project=rpg-t-[a-z0-9-]+ --format \{\{\.Names\}\}|inspect --format .* rpg-t-[a-z0-9-]+)$' || return 1 ;;
            *) printf '    unexpected docker caller: %s\n' "$caller"; return 1 ;;
        esac
    done < "$WORK/docker-calls.log"
    grep -Fxq "$PROVISION" "$WORK/docker-callers.log" && grep -Fxq "$DEPROVISION" "$WORK/docker-callers.log"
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

### Helpers for the provisioner verbs (re-provision, reuse, list/status, start/stop, locks).
PORT_LABELS=(gateway gateway-metrics gameserver gameserver-metrics postgres postgres-game redis nakama-grpc nakama-http nakama-console nakama-metrics grafana prometheus otlp-grpc otlp-http loki minio minio-console)
# A JSON parser is optional: structural greps always run, python adds a real parse.
PY=''
for candidate in python3 python 'C:\Users\duycu\AppData\Local\Python\pythoncore-3.14-64\python.exe'; do
    if "$candidate" -I -c 'import json' > /dev/null 2>&1; then PY=$candidate; break; fi
done
cat > "$WORK/pytools/list_flat.py" <<'PY'
import json, sys
doc = json.load(sys.stdin)
assert list(doc) == ["tenants"] and isinstance(doc["tenants"], list)
TOP = ["tenant_id", "tier", "environment", "compose_project", "name_prefix", "deploy_dir",
       "env_file", "env_file_present", "port_block", "ports", "endpoints"]
for t in doc["tenants"]:
    assert list(t) == TOP, list(t)
    i = t["tenant_id"]
    assert t["tier"] == "starter"
    for k in TOP[2:7]:
        assert isinstance(t[k], str)
        print(i, k, t[k], sep="\t")
    assert isinstance(t["env_file_present"], bool)
    print(i, "env_file_present", str(t["env_file_present"]).lower(), sep="\t")
    assert list(t["port_block"]) == ["start", "end"]
    for k, v in t["port_block"].items():
        assert type(v) is int
        print(i, k, v, sep="\t")
    assert len(t["ports"]) == 18
    for k, v in t["ports"].items():
        assert type(v) is int
        print(i, "port:" + k, v, sep="\t")
    assert list(t["endpoints"]) == ["gateway_tcp", "game_udp", "nakama_http"]
    for k, v in t["endpoints"].items():
        assert type(v) is int
        print(i, "endpoint:" + k, v, sep="\t")
PY
cat > "$WORK/pytools/status_flat.py" <<'PY'
import json, sys
doc = json.load(sys.stdin)
assert list(doc) == ["tenant_id", "tier", "compose_project", "state", "tls", "watched", "tls_fingerprint", "public_host", "endpoints", "services"]
assert doc["tier"] == "starter"
assert doc["state"] in ("running", "stopped", "partial")
assert doc["tls"] in ("on", "off")
assert type(doc["watched"]) is bool
assert isinstance(doc["tls_fingerprint"], str)
assert isinstance(doc["services"], list)
for k in ("tenant_id", "compose_project", "state", "tls", "watched", "tls_fingerprint"):
    value = str(doc[k]).lower() if k == "watched" else doc[k]
    print(k, value, sep="\t")
for s in doc["services"]:
    assert list(s) == ["service", "state", "health"]
    assert all(isinstance(v, str) for v in s.values())
    print("service", s["service"], s["state"], s["health"], sep="\t")
PY
log_lines() { if [[ -f $TENANT_DOCKER_LOG ]]; then wc -l < "$TENANT_DOCKER_LOG" | tr -d ' '; else echo 0; fi; }
file_value() {
    local key path=$1 id
    while IFS= read -r key; do
        if [[ $key == "$2" && ( $path == "$TENANT_STATE_DIR/env/"*.env || $path == "$TENANT_STATE_DIR/retired/"*.env ) ]]; then
            id=${path##*/}; id=${id%.env}
            if [[ $path == "$TENANT_STATE_DIR/retired/"* ]]; then path=$TENANT_STATE_DIR/retired/$id.secrets.age
            else path=$TENANT_STATE_DIR/secrets/$id.env.age; fi
            decrypted_value "$path" "$2"
            return
        fi
    done < <(secret_keys; printf '%s\n' GAME_DB_URL)
    awk -v key="$2=" 'index($0, key) == 1 {value=substr($0, length(key)+1); sub(/\r$/, "", value)} END {print value}' "$1"
}
decrypt_fixture() {
    local -a age_args=()
    read -r -a age_args <<< "$TENANT_AGE_CMD"
    "${age_args[@]}" -d -i "$TENANT_SECRETS_IDENTITY" < "$1"
}
decrypted_value() {
    decrypt_fixture "$1" | awk -v key="$2=" 'index($0,key)==1 {print substr($0,length(key)+1)}'
}
secret_keys() {
    printf '%s\n' POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY ANALYTICS_PLAYER_KEY
    sed -nE 's/^[[:space:]]*#?[[:space:]]*(MINIO_[A-Z0-9_]*(USER|PASSWORD|ACCESS_KEY|SECRET_KEY|TOKEN|CREDENTIALS?))=.*/\1/p' "$TENANT_ENV_EXAMPLE" | sort -u
}
# KEY=value for every secret key of an env file, in a stable order.
secrets_of() {
    local key
    while IFS= read -r key; do printf '%s=%s\n' "$key" "$(file_value "$1" "$key")"; done < <(secret_keys)
}
# No secret value of the given KEY=value lines may appear in the last run's output.
no_leak() {
    local line value
    while IFS= read -r line; do
        value=${line#*=}
        [[ -n $value ]] || return 1
        if grep -Fq -- "$value" "$WORK/stdout" "$WORK/stderr"; then printf '    secret leaked: %s\n' "${line%%=*}"; return 1; fi
    done <<< "$1"
}
tls_key_not_logged() {
    local line file=$1
    [[ -f $file ]] || file=$file.age
    # Check every encoded private-key line, not just a PEM header. The shim
    # leaves the key owned by this operator so this test can read its fixture.
    while IFS= read -r line; do
        [[ -n $line ]] || continue
        if grep -Fq -- "$line" "$WORK/stdout" "$WORK/stderr"; then
            printf '    private key appeared in captured output\n'
            return 1
        fi
    done < <(if [[ $file == *.age ]]; then decrypt_fixture "$file"; else cat -- "$file"; fi)
    ! grep -Eq -- '-----BEGIN .*PRIVATE KEY-----|-----END .*PRIVATE KEY-----' "$WORK/stdout" "$WORK/stderr"
}
# Provision must exit 1, change nothing, hold no lock, and match $1 on stderr.
refused() {
    local pattern=$1 before after
    shift
    before=$(snapshot)
    expect_exit 1 bash "$PROVISION" "$@" || return 1
    after=$(snapshot)
    [[ $before == "$after" && ! -d $TENANT_STATE_DIR/.lock ]] || { printf '    state changed or lock left behind\n'; return 1; }
    grep -Eq -- "$pattern" "$WORK/stderr" || { printf '    stderr lacks /%s/: %s\n' "$pattern" "$(cat "$WORK/stderr")"; return 1; }
}
reset_docker() {
    rm -f -- "$WORK/docker-fail" "$WORK/volume-fail" "$WORK/compose-fail" "$WORK"/port-*.out "$WORK"/project-*.out
    : > "$WORK/docker-ps.out"
    : > "$WORK/ss.out"
}
make_retired() {
    reset_docker
    apply_tenant "$1" && expect_exit 0 bash "$DEPROVISION" "$1" --apply
}
registry_ports_unique() {
    awk -F '\t' '$1 ~ /^tenant-/ {n=split($5, p, ","); for (i=1; i<=n; i++) c[p[i]]++}
        END {for (k in c) if (c[k] > 1) bad=1; exit bad}' "$TENANT_STATE_DIR/tenants.tsv"
}
registry_rows() { awk -F '\t' -v id="tenant-$1" '$1 == id' "$TENANT_STATE_DIR/tenants.tsv" | wc -l | tr -d ' '; }
balanced() {
    [[ $(tr -cd '{' < "$1" | wc -c) == "$(tr -cd '}' < "$1" | wc -c)" &&
       $(tr -cd '[' < "$1" | wc -c) == "$(tr -cd ']' < "$1" | wc -c)" ]]
}
# Flat key/value dump the list JSON must produce, built from the registry only.
list_expected_flat() {
    local env dir proj prefix csv id i rel present
    local -a p
    [[ -f $TENANT_STATE_DIR/tenants.tsv ]] || return 0
    while IFS=$'\t' read -r env dir proj prefix csv; do
        csv=${csv%$'\r'}
        [[ $env == tenant-* ]] || continue
        id=${env#tenant-}
        IFS=, read -r -a p <<< "$csv"
        rel=$(realpath -m --relative-to="$DEPLOY_P" -- "$TENANT_STATE_DIR/env/$id.env")
        present=false
        [[ ! -f $TENANT_STATE_DIR/env/$id.env ]] || present=true
        printf '%s\t%s\t%s\n' "$id" environment "$env" "$id" compose_project "$proj" "$id" name_prefix "$prefix" \
            "$id" deploy_dir "$dir" "$id" env_file "$rel" "$id" env_file_present "$present" \
            "$id" start "${p[0]}" "$id" end "${p[17]}"
        for ((i=0; i<18; i++)); do printf '%s\tport:%s\t%s\n' "$id" "${PORT_LABELS[i]}" "${p[i]}"; done
        printf '%s\t%s\t%s\n' "$id" endpoint:gateway_tcp "${p[0]}" "$id" endpoint:game_udp "${p[2]}" "$id" endpoint:nakama_http "${p[8]}"
    done < "$TENANT_STATE_DIR/tenants.tsv"
}
# `list --json` for the current TENANT_STATE_DIR: shape, one document, no stderr.
list_json_check() {
    local rows
    expect_exit 0 bash "$TENANT" list --json || return 1
    [[ ! -s $WORK/stderr && $(wc -l < "$WORK/stdout" | tr -d ' ') == 1 ]] || return 1
    grep -Eq '^\{"tenants":\[.*\]\}$' "$WORK/stdout" && balanced "$WORK/stdout" || return 1
    rows=$(list_expected_flat | awk -F '\t' '$2 == "environment"' | wc -l | tr -d ' ')
    [[ $(grep -o '"tenant_id":' "$WORK/stdout" | wc -l | tr -d ' ') == "$rows" ]] || return 1
    [[ -z $PY ]] && return 0
    list_expected_flat > "$WORK/flat.expected"
    "$PY" -I "$WORK/pytools/list_flat.py" < "$WORK/stdout" | tr -d '\r' > "$WORK/flat.actual" || return 1
    cmp -s "$WORK/flat.expected" "$WORK/flat.actual" || { diff "$WORK/flat.expected" "$WORK/flat.actual" | head -n 10; return 1; }
}
# Fixture lines (printf format) -> compose ps output; check one status call.
status_check() {
    local id=$1 want=$2 content=$3 watch=${4:-off} watched=false rel expected_cmd before lines_before fragment first=1 service state health fingerprint
    # shellcheck disable=SC2059
    printf "$content" > "$WORK/compose-ps.out"
    if [[ $watch == on ]]; then watched=true; fi
    rel=$(realpath -m --relative-to="$DEPLOY_P" -- "$TENANT_STATE_DIR/env/$id.env")
    fingerprint=$(openssl x509 -in "$TENANT_STATE_DIR/tls/$id/tls.crt" -noout -fingerprint -sha256)
    fingerprint=${fingerprint#*=}
    expected_cmd="compose -p rpg-t-$id -f docker-compose.yml -f docker-compose.tls.yml -f $DEPLOY/tenant/compose.runtime-tls.yml -f $DEPLOY/tenant/compose.logs.yml -f $DEPLOY/tenant/compose.runtime-secrets.yml --env-file $rel --profile realtime ps --all --format "'{{.Service}}\t{{.State}}\t{{.Health}}'
    before=$(snapshot)
    lines_before=$(log_lines)
    expect_exit 0 bash "$TENANT" status "$id" || return 1
    [[ $(snapshot) == "$before" && ! -d $TENANT_STATE_DIR/.lock && $(log_lines) == $((lines_before+1)) ]] || return 1
    [[ $(tail -n 1 "$TENANT_DOCKER_LOG") == "$expected_cmd" ]] || { printf '    docker args: %s\n' "$(tail -n 1 "$TENANT_DOCKER_LOG")"; return 1; }
    [[ $(tail -n 1 "$WORK/docker-calls.log") == "$TENANT"$'\t'"$DEPLOY_P"$'\t'"$expected_cmd" ]] || return 1
    [[ $(sed -n 1p "$WORK/stdout") == "TENANT $id PROJECT rpg-t-$id" ]] || return 1
    grep -Fxq 'TLS: on' "$WORK/stdout" &&
        grep -Fxq "Certificate SHA-256 fingerprint: $fingerprint" "$WORK/stdout" || return 1
    [[ $(sed -n 4p "$WORK/stdout") == "Watch: $watch" ]] || return 1
    tail -n +10 "$WORK/stdout" | cmp -s - "$WORK/compose-ps.out" || return 1
    grep -Fq "+ docker compose -p rpg-t-$id -f docker-compose.yml -f docker-compose.tls.yml -f $DEPLOY/tenant/compose.runtime-tls.yml -f $DEPLOY/tenant/compose.logs.yml -f $DEPLOY/tenant/compose.runtime-secrets.yml --env-file " "$WORK/stderr" || return 1
    # JSON form: the echoed command stays on stderr, stdout is a single document.
    expect_exit 0 bash "$TENANT" status "$id" --json || return 1
    grep -q '^+ docker compose ' "$WORK/stderr" && ! grep -q '^+ ' "$WORK/stdout" || return 1
    [[ $(wc -l < "$WORK/stdout" | tr -d ' ') == 1 ]] && balanced "$WORK/stdout" || return 1
    fragment=''
    while IFS=$'\t' read -r service state health; do
        [[ -n $service ]] || continue
        [[ $first == 1 ]] || fragment+=,
        first=0
        fragment+="{\"service\":\"$service\",\"state\":\"$state\",\"health\":\"$health\"}"
    done < "$WORK/compose-ps.out"
    grep -Fxq "{\"tenant_id\":\"$id\",\"tier\":\"starter\",\"compose_project\":\"rpg-t-$id\",\"state\":\"$want\",\"tls\":\"on\",\"watched\":$watched,\"tls_fingerprint\":\"$fingerprint\",\"public_host\":\"\",\"endpoints\":{\"gateway_tcp\":{\"protocol\":\"tcp\",\"host\":\"\",\"port\":$(env_value "$id" GATEWAY_CONTAINER_PORT)},\"game_udp\":{\"protocol\":\"udp\",\"host\":\"\",\"port\":$(env_value "$id" GAMESERVER_CONTAINER_PORT)},\"nakama_http\":{\"protocol\":\"tcp\",\"host\":\"\",\"port\":$(env_value "$id" NAKAMA_HTTP_PORT),\"scheme\":\"https\"}},\"services\":[$fragment]}" "$WORK/stdout" || {
        printf '    json: %s\n' "$(cat "$WORK/stdout")"; return 1; }
    tls_key_not_logged "$TENANT_STATE_DIR/tls/$id/tls.key" || return 1
    [[ -z $PY ]] && return 0
    {
        printf 'tenant_id\t%s\ncompose_project\trpg-t-%s\nstate\t%s\n' "$id" "$id" "$want"
        printf 'tls\ton\nwatched\t%s\ntls_fingerprint\t%s\n' "$watched" "$fingerprint"
        awk -F '\t' 'NF {print "service\t" $1 "\t" $2 "\t" $3}' "$WORK/compose-ps.out"
    } > "$WORK/flat.expected"
    "$PY" -I "$WORK/pytools/status_flat.py" < "$WORK/stdout" | tr -d '\r' > "$WORK/flat.actual" || return 1
    cmp -s "$WORK/flat.expected" "$WORK/flat.actual" || { diff "$WORK/flat.expected" "$WORK/flat.actual" | head -n 10; return 1; }
}
status_watched() {
    mkdir -p "$TENANT_WATCH_DIR" || return 1
    printf 'gameserver 20003 /status\ngateway 20001 /metrics\n' > "$TENANT_WATCH_DIR/alpha.targets"
    local result=0
    status_check alpha running 'gateway\trunning\thealthy\n' on || result=1
    rm -f "$TENANT_WATCH_DIR/alpha.targets"
    return "$result"
}
printed_command() { awk '/^Run from backend\/deploy:$/ {planned=1; next} planned && /^docker compose / {print; exit}' "$WORK/stdout"; }

# Copy only public scripts/configuration, never the host plugin or private env.
plugin_fixture() {
    local mode=$1
    PLUGIN_DEPLOY=$WORK/plugin-$mode
    mkdir -p "$PLUGIN_DEPLOY/tenant" "$PLUGIN_DEPLOY/modules" || return 1
    cp "$DEPLOY/tenant/tenant.sh" "$DEPLOY/tenant/lib.sh" "$DEPLOY/tenant/secrets.sh" "$DEPLOY/tenant/provision-tenant.sh" "$PLUGIN_DEPLOY/tenant/" || return 1
    cp "$DEPLOY/Makefile" "$DEPLOY/internal-ports.sh" "$PLUGIN_DEPLOY/" || return 1
    export TENANT_PLUGIN_CHECK=auto
    reset_docker
}
plugin_refuses() {
    local mode=$1 lines_before
    plugin_fixture "$mode" || return 1
    [[ $mode != empty ]] || : > "$PLUGIN_DEPLOY/modules/nakama.so"
    lines_before=$(log_lines)
    expect_exit 1 bash "$PLUGIN_DEPLOY/tenant/tenant.sh" start ops --apply || return 1
    [[ $(log_lines) == "$lines_before" && ! -d $TENANT_STATE_DIR/.lock ]] &&
        grep -Fq 'Nakama plugin is missing or empty:' "$WORK/stderr" &&
        grep -Fq 'docker build -f nakama-plugin.Dockerfile --build-arg NAKAMA_VERSION=3.40.0 --target export --output type=local\,dest=modules ..' "$WORK/stderr"
}
plugin_present() {
    local lines_before
    plugin_fixture present || return 1
    printf 'fixture plugin\n' > "$PLUGIN_DEPLOY/modules/nakama.so"
    lines_before=$(log_lines)
    expect_exit 0 bash "$PLUGIN_DEPLOY/tenant/tenant.sh" start ops --apply || return 1
    tail -n +"$((lines_before+1))" "$TENANT_DOCKER_LOG" | grep -q '^compose .* up -d$'
}
plugin_build_case() {
    local mode=$1 lines_before rc expected=0 build_line up_line
    plugin_fixture "build-$mode" || return 1
    case "$mode" in
        fail) : > "$WORK/plugin-build-fail.flag"; expected=1 ;;
        empty) : > "$WORK/plugin-build-empty.flag"; expected=1 ;;
    esac
    lines_before=$(log_lines)
    expect_exit "$expected" bash "$PLUGIN_DEPLOY/tenant/tenant.sh" start ops --build-plugin --apply
    rc=$?
    rm -f -- "$WORK/plugin-build-fail.flag" "$WORK/plugin-build-empty.flag"
    (( rc == 0 )) || return 1
    tail -n +"$((lines_before+1))" "$TENANT_DOCKER_LOG" > "$WORK/plugin-calls"
    grep -Fxq 'build -f nakama-plugin.Dockerfile --build-arg NAKAMA_VERSION=3.40.0 --target export --output type=local,dest=modules ..' "$WORK/plugin-calls" || return 1
    if [[ $mode != success ]]; then
        ! grep -q '^compose ' "$WORK/plugin-calls" && [[ ! -d $TENANT_STATE_DIR/.lock ]]
    else
        build_line=$(grep -n '^build ' "$WORK/plugin-calls" | cut -d: -f1)
        up_line=$(grep -n '^compose .* up -d$' "$WORK/plugin-calls" | cut -d: -f1)
        [[ -s $PLUGIN_DEPLOY/modules/nakama.so && -n $up_line && $build_line -lt $up_line ]] &&
            grep -Fxq 'APPLIED: started rpg-t-ops' "$WORK/stdout"
    fi
}
plugin_build_dry() {
    local lines_before before
    plugin_fixture dry || return 1
    lines_before=$(log_lines) before=$(snapshot)
    expect_exit 0 bash "$PLUGIN_DEPLOY/tenant/tenant.sh" start ops --build-plugin || return 1
    [[ $(log_lines) == "$lines_before" && $(snapshot) == "$before" && ! -e $PLUGIN_DEPLOY/modules/nakama.so ]] &&
        grep -Fq 'DOCKER_BUILDKIT=1 docker build -f nakama-plugin.Dockerfile --build-arg NAKAMA_VERSION=3.40.0 --target export --output type=local\,dest=modules ..' "$WORK/stdout" &&
        grep -Fxq 'DRY RUN: nothing executed (re-run with --apply)' "$WORK/stdout"
}
plugin_provision_warns() {
    plugin_fixture provision || return 1
    TENANT_STATE_DIR=$WORK/plugin-provision-state expect_exit 0 bash "$PLUGIN_DEPLOY/tenant/provision-tenant.sh" notice --no-tls --apply || return 1
    [[ -s $WORK/plugin-provision-state/env/notice.env ]] &&
        grep -Fq 'WARNING: Nakama plugin is missing or empty:' "$WORK/stderr" &&
        grep -Fq -- '--target export --output type=local\,dest=modules ..' "$WORK/stderr" &&
        grep -Fxq 'APPLIED: tenant state written; containers unchanged' "$WORK/stdout"
}

lifecycle_dry() {
    local verb=$1 id=ops suffix before lines_before printed
    suffix='up -d'
    [[ $verb == start ]] || suffix=down
    reset_docker
    before=$(snapshot)
    lines_before=$(log_lines)
    # A held lock must not matter for a dry run (it never takes the lock).
    mkdir "$TENANT_STATE_DIR/.lock" || return 1
    TENANT_LOCK_TIMEOUT=0 expect_exit 0 bash "$TENANT" "$verb" "$id"
    local rc=$?
    rmdir "$TENANT_STATE_DIR/.lock"
    (( rc == 0 )) || return 1
    [[ $(snapshot) == "$before" && $(log_lines) == "$lines_before" ]] || return 1
    printed=$(printed_command)
    if [[ $verb == start ]]; then
        grep -Fxq "export TENANT_RUNTIME_SECRETS_DIR=$TENANT_RUNTIME_DIR/$id/secrets" "$WORK/stdout" || return 1
    else
        ! grep -q '^export TENANT_RUNTIME_SECRETS_DIR=' "$WORK/stdout" || return 1
    fi
    [[ $printed == "docker compose -p rpg-t-$id -f docker-compose.yml -f docker-compose.tls.yml -f $DEPLOY/tenant/compose.runtime-tls.yml -f $DEPLOY/tenant/compose.logs.yml -f $DEPLOY/tenant/compose.runtime-secrets.yml --env-file "*" --profile realtime $suffix" ]] || {
        printf '    printed: %s\n' "$printed"; return 1; }
    grep -Fxq 'DRY RUN: nothing executed (re-run with --apply)' "$WORK/stdout" || return 1
    ! grep -q '^APPLIED' "$WORK/stdout" || return 1
    ! grep -q -- '--volumes' "$WORK/stdout" || return 1
}
lifecycle_apply() {
    local verb=$1 id=ops lines_before printed expected preflight_line applied_line last_noncheck
    local -a words
    reset_docker
    lines_before=$(log_lines)
    expect_exit 0 bash "$TENANT" "$verb" "$id" --apply || return 1
    printed=$(printed_command)
    if [[ $verb == start ]]; then
        grep -Fxq "export TENANT_RUNTIME_SECRETS_DIR=$TENANT_RUNTIME_DIR/$id/secrets" "$WORK/stdout" || return 1
    else
        ! grep -q '^export TENANT_RUNTIME_SECRETS_DIR=' "$WORK/stdout" || return 1
    fi
    eval "words=($printed)"
    expected="${words[*]:1}"
    [[ ${words[0]} == docker && $expected == "compose -p rpg-t-$id -f docker-compose.yml -f docker-compose.tls.yml -f $DEPLOY/tenant/compose.runtime-tls.yml -f $DEPLOY/tenant/compose.logs.yml -f $DEPLOY/tenant/compose.runtime-secrets.yml --env-file "*" --profile realtime "* ]] || return 1
    last_noncheck=$(awk '!/ config --environment( |$)| config --format json( |$)| ps --all --quiet( |$)|^ps -a --filter label=com.docker.compose.project=|(^| )inspect( |$)/ {last=$0} END {print last}' "$TENANT_DOCKER_LOG")
    [[ $(log_lines) -ge $((lines_before+1)) && $last_noncheck == "$expected" ]] || {
        printf '    last non-check docker call: %s (wanted: %s)\n' "$last_noncheck" "$expected"; return 1; }
    grep -Fq "$TENANT"$'\t'"$DEPLOY_P"$'\t'"$expected" "$WORK/docker-calls.log" || return 1
    ! grep -q -- '--volumes' "$TENANT_DOCKER_LOG" || return 1
    [[ ! -d $TENANT_STATE_DIR/.lock ]] || return 1
    if [[ $verb == start ]]; then
        [[ $expected == *" --profile realtime up -d" ]] || return 1
        grep -Fxq 'APPLIED: started rpg-t-ops' "$WORK/stdout" || return 1
        # The preflight runs before the stack starts.
        preflight_line=$(grep -n '^Isolation preflight: skipped (TENANT_PREFLIGHT=skip)$' "$WORK/stdout" | head -n 1 | cut -d: -f1)
        applied_line=$(grep -n '^APPLIED: started' "$WORK/stdout" | cut -d: -f1)
        [[ -n $preflight_line && $preflight_line -lt $applied_line ]]
    else
        [[ $expected == *" --profile realtime down" ]] || return 1
        grep -Fxq 'APPLIED: stopped rpg-t-ops' "$WORK/stdout" || return 1
        ! grep -q 'Isolation preflight' "$WORK/stdout"
    fi
}
start_preflight_blocks() {
    local root=$TENANT_DEPLOY_ROOT/ops lines_before printed runtime=$WORK/preflight-blocked-runtime guard=$WORK/preflight-guard
    reset_docker
    mkdir -p "$root/deploy" && printf 'DEPLOY_ENVIRONMENT=other\n' > "$root/deploy/.env" || return 1
    mkdir -p "$guard" || return 1
    export TENANT_PREFLIGHT_REAL_MKDIR TENANT_PREFLIGHT_REAL_MKTEMP TENANT_PREFLIGHT_RUNTIME_LOG=$WORK/preflight-runtime-writes.log
    TENANT_PREFLIGHT_REAL_MKDIR=$(command -v mkdir)
    TENANT_PREFLIGHT_REAL_MKTEMP=$(command -v mktemp)
    cat > "$guard/mkdir" <<'SHIM'
#!/usr/bin/env bash
for arg in "$@"; do
    if [[ $arg == "$TENANT_RUNTIME_DIR" || $arg == "$TENANT_RUNTIME_DIR/"* ]]; then
        printf '%s\n' "$arg" >> "$TENANT_PREFLIGHT_RUNTIME_LOG"
    fi
done
case ${0##*/} in
    mkdir) exec "$TENANT_PREFLIGHT_REAL_MKDIR" "$@" ;;
    mktemp) exec "$TENANT_PREFLIGHT_REAL_MKTEMP" "$@" ;;
esac
SHIM
    cp "$guard/mkdir" "$guard/mktemp" && chmod +x "$guard/mkdir" "$guard/mktemp" || return 1
    [[ ! -e $runtime && ! -e $TENANT_PREFLIGHT_RUNTIME_LOG ]] || return 1
    lines_before=$(log_lines)
    TENANT_PREFLIGHT=auto TENANT_RUNTIME_DIR=$runtime PATH=$guard:$PATH expect_exit 1 bash "$TENANT" start ops --apply
    local rc=$?
    rm -rf -- "$root"
    (( rc == 0 )) || return 1
    grep -Fq "owned by environment 'other', not 'tenant-ops'" "$WORK/stdout" &&
        grep -q 'Isolation preflight failed' "$WORK/stderr" &&
        ! grep -q '^APPLIED' "$WORK/stdout" || return 1
    printed=$(printed_command)
    [[ $printed == *" --profile realtime up -d" ]] || return 1
    # Detect transient creation too: cleanup must not hide an early secret write.
    [[ ! -e $runtime && ! -s $TENANT_PREFLIGHT_RUNTIME_LOG ]] || return 1
    # The preflight may query docker, but the stack must never be brought up.
    ! tail -n +"$((lines_before+1))" "$TENANT_DOCKER_LOG" | grep -q ' up -d$'
}
start_preflight_passes() {
    local root=$TENANT_DEPLOY_ROOT/ops lines_before
    local -a p
    reset_docker
    mkdir -p "$root/deploy" && printf 'DEPLOY_ENVIRONMENT=tenant-ops\n' > "$root/deploy/.env" || return 1
    IFS=, read -r -a p <<< "$(ports_for ops)"
    lines_before=$(log_lines)
    TENANT_PREFLIGHT=auto expect_exit 0 bash "$TENANT" start ops --apply
    local rc=$?
    rm -rf -- "$root"
    (( rc == 0 )) || { cat "$WORK/stdout"; return 1; }
    # The isolation ports come from the registry row, one pair per label.
    grep -q "isolation preflight: environment='tenant-ops'" "$WORK/stdout" &&
        grep -Eq "port ${p[0]} \(gateway\)" "$WORK/stdout" &&
        grep -Eq "port ${p[2]} \(gameserver\)" "$WORK/stdout" &&
        grep -Eq "port ${p[17]} \(minio-console\)" "$WORK/stdout" &&
        tail -n +"$((lines_before+1))" "$TENANT_DOCKER_LOG" | grep -q ' --profile realtime up -d$' &&
        grep -Fxq 'APPLIED: started rpg-t-ops' "$WORK/stdout"
}
compose_failure() {
    local verb=$1
    reset_docker
    : > "$WORK/compose-fail"
    expect_exit 1 bash "$TENANT" "$verb" ops --apply
    local rc=$?
    rm -f -- "$WORK/compose-fail"
    (( rc == 0 )) || return 1
    grep -q "Docker compose $verb failed" "$WORK/stderr" &&
        ! grep -q '^APPLIED' "$WORK/stdout" && [[ ! -d $TENANT_STATE_DIR/.lock ]]
}
unregistered_verbs() {
    local verb lines_before
    reset_docker
    lines_before=$(log_lines)
    for verb in start stop status; do
        expect_exit 1 bash "$TENANT" "$verb" nosuch || return 1
        grep -q 'Tenant is not registered' "$WORK/stderr" || return 1
    done
    expect_exit 1 bash "$TENANT" start nosuch --apply || return 1
    expect_exit 1 bash "$TENANT" stop nosuch --apply || return 1
    [[ $(log_lines) == "$lines_before" && ! -d $TENANT_STATE_DIR/.lock ]]
}
missing_env_file() {
    local s=$WORK/state-noenv verb
    reset_docker
    TENANT_STATE_DIR=$s apply_tenant noenv && rm -f -- "$s/env/noenv.env" || return 1
    for verb in status start stop; do
        TENANT_STATE_DIR=$s expect_exit 1 bash "$TENANT" "$verb" noenv || return 1
        grep -q 'Cannot read tenant env file' "$WORK/stderr" || return 1
    done
    TENANT_STATE_DIR=$s expect_exit 1 bash "$TENANT" start noenv --apply
}
status_failure() {
    reset_docker
    : > "$WORK/compose-fail"
    expect_exit 1 bash "$TENANT" status alpha
    local rc=$?
    rm -f -- "$WORK/compose-fail"
    (( rc == 0 )) || return 1
    grep -q 'Docker compose status failed' "$WORK/stderr" && [[ ! -s $WORK/stdout ]]
}
list_text() {
    local before lines_before csv first last
    local -a p
    reset_docker
    before=$(snapshot)
    lines_before=$(log_lines)
    expect_exit 0 bash "$TENANT" list || return 1
    [[ $(snapshot) == "$before" && $(log_lines) == "$lines_before" && ! -d $TENANT_STATE_DIR/.lock && ! -s $WORK/stderr ]] || return 1
    [[ $(sed -n 1p "$WORK/stdout") == $'TENANT\tPROJECT\tPORT_BLOCK\tGATEWAY\tGAME_UDP\tNAKAMA_HTTP\tTIER' ]] || return 1
    # One line per tenant row, in registry order.
    diff <(tail -n +2 "$WORK/stdout" | cut -f1) \
        <(awk -F '\t' '$1 ~ /^tenant-/ {sub(/^tenant-/, "", $1); print $1}' "$TENANT_STATE_DIR/tenants.tsv") > /dev/null || return 1
    csv=$(ports_for alpha)
    IFS=, read -r -a p <<< "$csv"
    first=${p[0]} last=${p[17]}
    grep -Fxq -- "$(printf 'alpha\trpg-t-alpha\t%s-%s\t%s\t%s\t%s\tstarter' "$first" "$last" "${p[0]}" "${p[2]}" "${p[8]}")" "$WORK/stdout"
}
list_empty() {
    local s=$WORK/state-none
    TENANT_STATE_DIR=$s expect_exit 0 bash "$TENANT" list --json || return 1
    [[ $(cat "$WORK/stdout") == '{"tenants":[]}' && ! -e $s ]] || return 1
    TENANT_STATE_DIR=$s expect_exit 0 bash "$TENANT" list || return 1
    [[ $(cat "$WORK/stdout") == $'TENANT\tPROJECT\tPORT_BLOCK\tGATEWAY\tGAME_UDP\tNAKAMA_HTTP\tTIER' ]]
}
list_json_weird() {
    local s=$WORK/state-weird ports dir='/x/"q"\b'
    ports=$(seq -s, 20700 20717)
    mkdir -p "$s" || return 1
    {
        printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n'
        printf '%s\t%s\t%s\t%s\t%s\n' tenant-q "$dir" rpg-t-q rpgt-q "$ports"
        printf '%s\t%s\t%s\t%s\t%s\n' fixture-other /fixture/other fixture-other fixture-other 20800
        printf '%s\t%s\t%s\t%s\t%s\n' tenant-r /x/r rpg-t-r rpgt-r "$(seq -s, 20900 20917)"
    } > "$s/tenants.tsv"
    TENANT_STATE_DIR=$s list_json_check || return 1
    grep -Fq '"deploy_dir":"/x/\"q\"\\b"' "$WORK/stdout" &&
        grep -Fq '"env_file_present":false' "$WORK/stdout" &&
        ! grep -q 'fixture-other' "$WORK/stdout"
}
reuse_registered() {
    local before_secrets reg_before ports_before base pw snap_before
    local -a p
    reset_docker
    before_secrets=$(secrets_of "$TENANT_STATE_DIR/env/alpha.env")
    reg_before=$(sha256sum < "$TENANT_STATE_DIR/tenants.tsv")
    ports_before=$(ports_for alpha)
    IFS=, read -r -a p <<< "$ports_before"
    base=${p[0]}
    pw=$(env_value alpha POSTGRES_GAME_APP_PASSWORD)
    # Dry run: reports reuse, never prints values, writes nothing.
    snap_before=$(snapshot)
    expect_exit 0 bash "$PROVISION" alpha --reuse-secrets || return 1
    [[ $(snapshot) == "$snap_before" ]] || return 1
    grep -Eq '^Secrets: reused from .*secrets/alpha\.env.age$' "$WORK/stdout" &&
        grep -Fxq 'POSTGRES_PASSWORD=<reused>' "$WORK/stdout" &&
        ! grep -q '<random>' "$WORK/stdout" &&
        grep -q '^DRY RUN: nothing written' "$WORK/stdout" && no_leak "$before_secrets" || return 1
    expect_exit 0 bash "$PROVISION" alpha --reuse-secrets --apply || return 1
    grep -Eq '^Secrets: reused from .*secrets/alpha\.env.age$' "$WORK/stdout" &&
        grep -q '^APPLIED: tenant state written' "$WORK/stdout" && no_leak "$before_secrets" || return 1
    [[ $(secrets_of "$TENANT_STATE_DIR/env/alpha.env") == "$before_secrets" &&
       $(sha256sum < "$TENANT_STATE_DIR/tenants.tsv") == "$reg_before" &&
       $(ports_for alpha) == "$ports_before" && $(registry_rows alpha) == 1 ]] || return 1
    # Derived values follow the kept ports and the reused password.
    [[ $(env_value alpha GAMESERVER_PUBLIC_ADDR) == ":$((base+2))" &&
       $(env_value alpha GAME_DB_URL) == *":$pw@localhost:$((base+5))/"* ]] || return 1
    check_identity alpha && ! compgen -G "$TENANT_STATE_DIR/env/.tenant.*" > /dev/null
}
reuse_keeps_free_block() {
    local id=keep ports_before secrets_before
    reset_docker
    apply_tenant $id || return 1
    ports_before=$(ports_for $id)
    secrets_before=$(secrets_of "$TENANT_STATE_DIR/env/$id.env")
    expect_exit 0 bash "$DEPROVISION" $id --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/env/$id.env && -f $TENANT_STATE_DIR/retired/$id.env && -z $(ports_for $id) ]] || return 1
    expect_exit 0 bash "$PROVISION" $id --reuse-secrets --apply || return 1
    grep -Eq '^Secrets: reused from .*retired/keep\.secrets.age$' "$WORK/stdout" && no_leak "$secrets_before" || return 1
    [[ $(ports_for $id) == "$ports_before" && $(registry_rows $id) == 1 &&
       $(secrets_of "$TENANT_STATE_DIR/env/$id.env") == "$secrets_before" &&
       -f $TENANT_STATE_DIR/env/$id.env && ! -e $TENANT_STATE_DIR/retired/$id.env ]] || return 1
    check_identity $id && registry_ports_unique
}
reuse_moves_taken_block() {
    local ports_before secrets_before base newbase pw host
    local -a p
    reset_docker
    apply_tenant moved || return 1
    host=$(printf '%s.%s' reuse-host invalid)
    printf 'TENANT_PUBLIC_HOST=%s\nGAMESERVER_PUBLIC_ADDR=%s:%s\n' "$host" "$host" "$(env_value moved GAMESERVER_CONTAINER_PORT)" >> "$TENANT_STATE_DIR/env/moved.env"
    ports_before=$(ports_for moved)
    secrets_before=$(secrets_of "$TENANT_STATE_DIR/env/moved.env")
    expect_exit 0 bash "$DEPROVISION" moved --apply || return 1
    # First fit hands the freed block to the next tenant.
    apply_tenant taker || return 1
    [[ $(ports_for taker) == "$ports_before" ]] || { printf '    precondition: taker did not take the freed block\n'; return 1; }
    expect_exit 0 bash "$PROVISION" moved --reuse-secrets --apply || return 1
    IFS=, read -r -a p <<< "$(ports_for moved)"
    newbase=${p[0]}
    base=${ports_before%%,*}
    pw=$(env_value moved POSTGRES_GAME_APP_PASSWORD)
    [[ $newbase != "$base" && $(secrets_of "$TENANT_STATE_DIR/env/moved.env") == "$secrets_before" &&
       $(registry_rows moved) == 1 && ! -e $TENANT_STATE_DIR/retired/moved.env ]] || return 1
    [[ $(env_value moved GATEWAY_CONTAINER_PORT) == "$newbase" &&
       $(env_value moved TENANT_PUBLIC_HOST) == "$host" &&
       $(env_value moved GAMESERVER_PUBLIC_ADDR) == "$host:$((newbase+2))" &&
       $(env_value moved GAME_DB_URL) == *":$pw@localhost:$((newbase+5))/"* ]] || return 1
    registry_ports_unique
}
reuse_incomplete_secrets() {
    local retired=$TENANT_STATE_DIR/retired/partial.env store=$TENANT_STATE_DIR/retired/partial.secrets.age payload
    local -a age_args=() keygen_args=()
    make_retired partial || return 1
    payload=$(decrypt_fixture "$store") || return 1
    read -r -a age_args <<< "$TENANT_AGE_CMD"
    read -r -a keygen_args <<< "$TENANT_AGE_KEYGEN_CMD"
    "${keygen_args[@]}" -y "$TENANT_SECRETS_IDENTITY" > "$WORK/partial.recipients" || return 1
    printf '%s\n' "$payload" | grep -v '^JWT_SECRET=' | "${age_args[@]}" -R "$WORK/partial.recipients" > "$store" || return 1
    refused 'missing or empty secret: JWT_SECRET' partial --reuse-secrets --apply || return 1
    # Dry runs intentionally do not decrypt, so validation is apply-only.
    expect_exit 0 bash "$PROVISION" partial --reuse-secrets || return 1
    printf '%s\n' "$payload" | sed 's/^JWT_SECRET=.*/JWT_SECRET=/' | "${age_args[@]}" -R "$WORK/partial.recipients" > "$store" || return 1
    refused 'missing or empty secret: JWT_SECRET' partial --reuse-secrets --apply || return 1
    # A refusal must leave the retired file in place for a later, complete retry.
    [[ -f $retired && ! -e $TENANT_STATE_DIR/env/partial.env && -z $(ports_for partial) ]]
}
reuse_foreign_identity() {
    local s=$WORK/state-foreign ports dir
    [[ -f $TENANT_STATE_DIR/retired/retonly.env ]] || return 1
    ports=$(seq -s, 20900 20917)
    dir=$(realpath -m -- "$TENANT_DEPLOY_ROOT/zeta")
    mkdir -p "$s/retired" && cp -- "$TENANT_STATE_DIR/retired/retonly.env" "$s/retired/zeta.env" || return 1
    # Another tenant owns zeta's deploy directory: the flag must not override that.
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\ntenant-foo\t%s\trpg-t-foo\trpgt-foo\t%s\n' "$dir" "$ports" > "$s/tenants.tsv"
    TENANT_STATE_DIR=$s refused 'identity already exists' zeta --reuse-secrets --apply || return 1
    # zeta's own row, but with another identity, is not reusable either.
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\ntenant-zeta\t/elsewhere\trpg-t-zeta\trpgt-zeta\t%s\n' "$ports" > "$s/tenants.tsv"
    TENANT_STATE_DIR=$s refused 'different registry identity' zeta --reuse-secrets --apply
}
deprovision_retires() {
    local id=retire sha
    reset_docker
    apply_tenant $id || return 1
    sha=$(sha256sum < "$TENANT_STATE_DIR/env/$id.env")
    expect_exit 0 bash "$DEPROVISION" $id || return 1
    grep -Fxq "Env file would be retired to state/retired/$id.env" "$WORK/stdout" &&
        [[ -f $TENANT_STATE_DIR/env/$id.env && ! -e $TENANT_STATE_DIR/retired/$id.env ]] || return 1
    expect_exit 0 bash "$DEPROVISION" $id --apply || return 1
    grep -Fxq "APPLIED: removed tenant registry row; env file retired to state/retired/$id.env; containers and named volumes retained; recorded anonymous volume cleanup attempted" "$WORK/stdout" &&
        [[ ! -e $TENANT_STATE_DIR/env/$id.env && $(sha256sum < "$TENANT_STATE_DIR/retired/$id.env") == "$sha" &&
           -z $(ports_for $id) ]] || return 1
    # Second cycle: reuse consumes the retired file, a new retirement replaces a stale one.
    expect_exit 0 bash "$PROVISION" $id --reuse-secrets --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/retired/$id.env && $(sha256sum < "$TENANT_STATE_DIR/env/$id.env") == "$sha" ]] || return 1
    printf 'STALE=1\n' > "$TENANT_STATE_DIR/retired/$id.env"
    expect_exit 0 bash "$DEPROVISION" $id --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/env/$id.env && $(sha256sum < "$TENANT_STATE_DIR/retired/$id.env") == "$sha" ]] &&
        ! grep -q STALE "$TENANT_STATE_DIR/retired/$id.env"
}
pruned_tombstone_provision() {
    # A tombstone left by prune-retired: --reuse-secrets names it and refuses;
    # a fresh provision (no named volumes left) replaces it.
    local id=pruned tomb=$TENANT_STATE_DIR/retired/pruned.env.pruned
    reset_docker
    mkdir -p "$TENANT_STATE_DIR/retired" &&
        printf 'schema=rpg-mmo.retired-env-pruned/1\ntenant=%s\n' "$id" > "$tomb" || return 1
    refused 'retired env file was pruned after 30 days \(tombstone .*pruned\.env\.pruned\).*purge' $id --reuse-secrets --apply || return 1
    apply_tenant $id || return 1
    [[ ! -e $tomb && -f $TENANT_STATE_DIR/env/$id.env ]]
}
envfile_only_refused() {
    local file=$TENANT_STATE_DIR/env/envonly.env rc
    mkdir -p "$TENANT_STATE_DIR/env" && printf 'POSTGRES_PASSWORD=stored\n' > "$file" || return 1
    refused 'existing state \(live env file .*envonly\.env\)' envonly --apply &&
        refused 'existing state \(live env file .*envonly\.env\).*--reuse-secrets' envonly &&
        refused 'plaintext secrets.*secrets-migrate' envonly --reuse-secrets --apply
    rc=$?
    rm -f -- "$file"
    return $rc
}
volumes_only_refused() {
    local id=volonly rc
    printf 'rpg-t-%s_postgres-data\n' "$id" > "$WORK/volumes-rpg-t-$id.out"
    refused 'existing state \(Docker volumes for rpg-t-volonly\)' $id --apply &&
        refused 'existing state \(Docker volumes for rpg-t-volonly\)' $id &&
        refused 'Cannot reuse secrets without a stored env file' $id --reuse-secrets --apply &&
        refused 'Cannot reuse secrets without a stored env file' $id --reuse-secrets
    rc=$?
    rm -f -- "$WORK/volumes-rpg-t-$id.out"
    (( rc == 0 )) || return $rc
    # The query is scoped to the tenant's compose project.
    grep -Fq "$PROVISION"$'\t' "$WORK/docker-calls.log" &&
        grep -Fq $'\t'"volume ls -q --filter label=com.docker.compose.project=rpg-t-$id" "$WORK/docker-calls.log"
}
volume_check_unavailable() {
    local before
    : > "$WORK/volume-fail"
    before=$(snapshot)
    expect_exit 0 bash "$PROVISION" vcheck
    local rc=$?
    (( rc == 0 )) && [[ $(snapshot) == "$before" ]] && grep -q '^WARNING: Cannot check existing Docker volumes' "$WORK/stderr"
    rc=$?
    (( rc == 0 )) && refused 'Cannot check existing Docker volumes' vcheck --apply
    rc=$?
    if (( rc == 0 )); then
        TENANT_VOLUME_CHECK=skip expect_exit 0 bash "$PROVISION" vcheck --apply &&
            grep -Fxq 'Volume check: skipped (TENANT_VOLUME_CHECK=skip)' "$WORK/stdout" &&
            [[ -f $TENANT_STATE_DIR/env/vcheck.env ]]
        rc=$?
    fi
    rm -f -- "$WORK/volume-fail"
    (( rc == 0 )) || return 1
    TENANT_VOLUME_CHECK=bogus refused 'TENANT_VOLUME_CHECK must be auto or skip' vcheck --apply
}
# Live host port check. Each case uses a private state dir and the stock
# environments.tsv, so slot 0 (20000-20017) is free in every registry and only
# the live check can move the allocation. The fixtures model the s12 incident:
# another tenant tree's containers publish slot 0 from their own registry.
live_case() {
    local rc
    cp -- "$WORK/docker-ps.out" "$WORK/docker-ps.saved" && cp -- "$WORK/ss.out" "$WORK/ss.saved" || return 1
    reset_docker
    export TENANT_STATE_DIR=$WORK/live-$1 TENANT_ENVIRONMENTS_TSV=$WORK/live-environments.tsv
    cp -- "$DEPLOY/environments.tsv" "$TENANT_ENVIRONMENTS_TSV" || return 1
    shift
    "$@"
    rc=$?
    reset_docker
    mv -- "$WORK/docker-ps.saved" "$WORK/docker-ps.out" && mv -- "$WORK/ss.saved" "$WORK/ss.out" || return 1
    return $rc
}
# A container of another compose project publishes 20000/tcp and 20002/udp.
live_foreign_container() {
    printf 'rpgt-bklaunch-gateway-1\n' > "$WORK/docker-ps.out"
    printf '8000/tcp -> 0.0.0.0:20000\n8000/tcp -> [::]:20000\n9000/udp -> 0.0.0.0:20002\n' > "$WORK/port-rpgt-bklaunch-gateway-1.out"
    printf 'rpg-t-bklaunch\n' > "$WORK/project-rpgt-bklaunch-gateway-1.out"
    # Its docker-proxy listeners, as ss reports them.
    printf 'Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port\ntcp LISTEN 0 4096 0.0.0.0:20000 0.0.0.0:*\nudp UNCONN 0 0 0.0.0.0:20002 0.0.0.0:*\n' > "$WORK/ss.out"
}
live_foreign_skips() {
    local id=lp-foreign
    live_foreign_container
    expect_exit 0 bash "$PROVISION" $id || return 1
    [[ ! -e $TENANT_STATE_DIR ]] &&
        grep -Fxq 'Live port check: skipped slot 0 (port 20000 held on this host)' "$WORK/stdout" &&
        grep -Fxq 'Slot: 1' "$WORK/stdout" && grep -q '^Ports: gateway:20100 ' "$WORK/stdout" || return 1
    expect_exit 0 bash "$PROVISION" $id --apply || return 1
    grep -Fxq 'Live port check: skipped slot 0 (port 20000 held on this host)' "$WORK/stdout" &&
        [[ $(ports_for $id) == 20100,* && $(env_value $id GATEWAY_CONTAINER_PORT) == 20100 ]] || return 1
    # The query reads every running container's published ports, once each.
    grep -Fxq 'ps --format {{.Names}}' "$TENANT_DOCKER_LOG" &&
        grep -Fxq 'port rpgt-bklaunch-gateway-1' "$TENANT_DOCKER_LOG"
}
live_own_project_reuse() {
    local id=lp-own ports_before
    apply_tenant $id || return 1
    ports_before=$(ports_for $id)
    [[ $ports_before == 20000,* ]] || { printf '    precondition: %s did not get slot 0\n' "$id"; return 1; }
    expect_exit 0 bash "$DEPROVISION" $id --apply || return 1
    [[ -z $(ports_for $id) ]] || return 1
    # The tenant's own containers still publish its stored block.
    printf 'rpgt-lp-own-gateway-1\n' > "$WORK/docker-ps.out"
    printf '8000/tcp -> 0.0.0.0:20000\n9000/udp -> 0.0.0.0:20002\n' > "$WORK/port-rpgt-lp-own-gateway-1.out"
    printf 'tcp LISTEN 0 4096 0.0.0.0:20000 0.0.0.0:*\nudp UNCONN 0 0 0.0.0.0:20002 0.0.0.0:*\n' > "$WORK/ss.out"
    # Control arm: the same container under another compose project is foreign.
    printf 'rpg-t-other\n' > "$WORK/project-rpgt-lp-own-gateway-1.out"
    expect_exit 0 bash "$PROVISION" $id --reuse-secrets || return 1
    grep -Fxq 'Live port check: stored block 20000 not reused (port 20000 held on this host)' "$WORK/stdout" &&
        grep -Fxq 'Slot: 1' "$WORK/stdout" || return 1
    printf 'rpg-t-lp-own\n' > "$WORK/project-rpgt-lp-own-gateway-1.out"
    expect_exit 0 bash "$PROVISION" $id --reuse-secrets --apply || return 1
    [[ $(ports_for $id) == "$ports_before" ]] && ! grep -q '^Live port check:' "$WORK/stdout"
}
live_docker_failure() {
    local id=lp-fail
    : > "$WORK/docker-fail"
    refused '^tenant: Cannot check live host ports: docker ps failed or Docker is unavailable \(TENANT_PORT_CHECK=skip explicitly bypasses this check\)$' $id --apply || return 1
    [[ -z $(snapshot) && ! -e $TENANT_STATE_DIR/tenants.tsv ]] || return 1
    # A dry run keeps the registry-only allocation and warns on stderr.
    expect_exit 0 bash "$PROVISION" $id || return 1
    grep -Fxq 'WARNING: Cannot check live host ports: docker ps failed or Docker is unavailable.' "$WORK/stderr" &&
        grep -Fxq 'Slot: 0' "$WORK/stdout"
}
live_check_skip() {
    local id=lp-skip calls
    live_foreign_container
    calls=$(grep -c '^ps --format' "$TENANT_DOCKER_LOG")
    TENANT_PORT_CHECK=skip expect_exit 0 bash "$PROVISION" $id --apply || return 1
    grep -Fxq 'Live port check: skipped (TENANT_PORT_CHECK=skip)' "$WORK/stdout" &&
        [[ $(ports_for $id) == 20000,* && $(grep -c '^ps --format' "$TENANT_DOCKER_LOG") == "$calls" ]] || return 1
    : > "$WORK/docker-fail"
    TENANT_PORT_CHECK=skip expect_exit 0 bash "$PROVISION" lp-skip-nodocker --apply || return 1
    [[ $(ports_for lp-skip-nodocker) == 20100,* ]] || return 1
    TENANT_PORT_CHECK=bogus refused 'TENANT_PORT_CHECK must be auto or skip' lp-skip-bogus --apply
}
live_ss_listener() {
    local id=lp-ss
    # Non-docker listeners only: TCP on slot 0 and UDP inside slot 1.
    printf 'Netid State Recv-Q Send-Q Local Address:Port Peer Address:Port\ntcp LISTEN 0 128 0.0.0.0:20000 0.0.0.0:*\nudp UNCONN 0 0 [::]:20102 [::]:*\n' > "$WORK/ss.out"
    expect_exit 0 bash "$PROVISION" $id --apply || return 1
    grep -Fxq 'Live port check: skipped slot 0 (port 20000 held on this host)' "$WORK/stdout" &&
        grep -Fxq 'Live port check: skipped slot 1 (port 20102 held on this host)' "$WORK/stdout" &&
        [[ $(ports_for $id) == 20200,* ]] && grep -Fxq -- '-ltun' "$WORK/ss.log"
}
lock_held_fails_fast() {
    local before start elapsed
    mkdir -p "$TENANT_STATE_DIR" && mkdir "$TENANT_STATE_DIR/.lock" || return 1
    before=$(snapshot)
    start=$SECONDS
    TENANT_LOCK_TIMEOUT=0 expect_exit 1 bash "$PROVISION" locked --apply
    local rc1=$?
    TENANT_LOCK_TIMEOUT=0 expect_exit 1 bash "$DEPROVISION" alpha --apply
    local rc2=$?
    elapsed=$((SECONDS-start))
    local held=0
    [[ -d $TENANT_STATE_DIR/.lock ]] || held=1
    rmdir "$TENANT_STATE_DIR/.lock" 2> /dev/null
    (( rc1 == 0 && rc2 == 0 && held == 0 && elapsed <= 5 )) || return 1
    [[ $(snapshot) == "$before" && -n $(ports_for alpha) ]]
}
lock_timeout_invalid() {
    TENANT_LOCK_TIMEOUT=abc refused 'TENANT_LOCK_TIMEOUT must be an integer' locked --apply &&
        TENANT_LOCK_TIMEOUT=-1 refused 'TENANT_LOCK_TIMEOUT must be an integer' locked --apply
}
lock_wait_succeeds() {
    local start elapsed
    mkdir -p "$TENANT_STATE_DIR" && mkdir "$TENANT_STATE_DIR/.lock" || return 1
    ( sleep 1; rmdir "$TENANT_STATE_DIR/.lock" ) &
    start=$SECONDS
    TENANT_LOCK_TIMEOUT=15 expect_exit 0 bash "$PROVISION" lockwait --apply
    local rc=$?
    wait
    elapsed=$((SECONDS-start))
    (( rc == 0 && elapsed >= 1 )) && [[ -f $TENANT_STATE_DIR/env/lockwait.env && ! -d $TENANT_STATE_DIR/.lock ]]
}
lifecycle_lock() {
    local verb lines_before
    reset_docker
    lines_before=$(log_lines)
    mkdir "$TENANT_STATE_DIR/.lock" || return 1
    for verb in start stop; do
        TENANT_LOCK_TIMEOUT=0 expect_exit 1 bash "$TENANT" "$verb" ops --apply || { rmdir "$TENANT_STATE_DIR/.lock"; return 1; }
        grep -q 'State is locked by another operation' "$WORK/stderr" || { rmdir "$TENANT_STATE_DIR/.lock"; return 1; }
    done
    local held=0
    [[ -d $TENANT_STATE_DIR/.lock ]] || held=1
    rmdir "$TENANT_STATE_DIR/.lock" 2> /dev/null
    (( held == 0 )) && [[ $(log_lines) == "$lines_before" ]]
}
race_round_ok() {
    local id1=$1 id2=$2
    [[ $(ports_for "$id1") != "$(ports_for "$id2")" &&
       $(ports_for "$id1" | cut -d, -f1) != "$(ports_for "$id2" | cut -d, -f1)" &&
       $(registry_rows "$id1") == 1 && $(registry_rows "$id2") == 1 &&
       -f $TENANT_STATE_DIR/env/$id1.env && -f $TENANT_STATE_DIR/env/$id2.env &&
       $(env_value "$id1" GATEWAY_CONTAINER_PORT) != "$(env_value "$id2" GATEWAY_CONTAINER_PORT)" ]]
}
# Print every value race_round_ok compares, so a failure names its condition.
race_report() {
    local id env_file
    for id in "$@"; do
        env_file=$TENANT_STATE_DIR/env/$id.env
        printf '    %s: ports=%s registry_rows=%s env_file=%s gateway_port=%s\n' "$id" "$(ports_for "$id")" \
            "$(registry_rows "$id")" "$([[ -f $env_file ]] && echo yes || echo no)" \
            "$([[ -f $env_file ]] && env_value "$id" GATEWAY_CONTAINER_PORT)"
    done
    cat "$WORK/$1.out" "$WORK/$2.out"
}
# uutils coreutils mkdir (GitHub's Ubuntu runners) reports success when a concurrent
# mkdir of the same directory wins. Emulate that worst case: mkdir exits 0 for an
# existing directory. A lock held by another pid must still keep us out.
lock_survives_lying_mkdir() {
    local rc
    mkdir -p "$WORK/lie" "$TENANT_STATE_DIR/.lock" || return 1
    printf '#!/usr/bin/env bash\nfor a; do last=$a; done\n[[ -d $last ]] && exit 0\nexec /bin/mkdir "$@"\n' > "$WORK/lie/mkdir"
    chmod +x "$WORK/lie/mkdir"
    printf '%s\n' 999999 > "$TENANT_STATE_DIR/.lock/pid"
    PATH=$WORK/lie:$PATH TENANT_LOCK_TIMEOUT=0 expect_exit 1 bash "$PROVISION" liar --apply
    rc=$?
    grep -q 'State is locked by another operation' "$WORK/stderr" || rc=1
    [[ $(< "$TENANT_STATE_DIR/.lock/pid") == 999999 && ! -e $TENANT_STATE_DIR/env/liar.env ]] || rc=1
    rm -f -- "$TENANT_STATE_DIR/.lock/pid"
    rmdir "$TENANT_STATE_DIR/.lock"
    return "$rc"
}
concurrent_provision() {
    local round id1 id2 pid1 pid2 rc1 rc2 total=0
    reset_docker
    for round in 1 2 3; do
        id1=race$round-a id2=race$round-b
        TENANT_DOCKER_CALLER=race bash "$PROVISION" "$id1" --apply > "$WORK/$id1.out" 2>&1 &
        pid1=$!
        TENANT_DOCKER_CALLER=race bash "$PROVISION" "$id2" --apply > "$WORK/$id2.out" 2>&1 &
        pid2=$!
        wait "$pid1"; rc1=$?
        wait "$pid2"; rc2=$?
        if (( rc1 != 0 || rc2 != 0 )); then
            printf '    round %s exit codes %s/%s\n' "$round" "$rc1" "$rc2"
            cat "$WORK/$id1.out" "$WORK/$id2.out"
            return 1
        fi
        if ! race_round_ok "$id1" "$id2"; then
            printf '    round %s post-conditions failed\n' "$round"
            race_report "$id1" "$id2"
            return 1
        fi
        total=$((total+2))
    done
    registry_ports_unique && [[ ! -d $TENANT_STATE_DIR/.lock ]] &&
        [[ $(awk -F '\t' '$1 ~ /^tenant-race/' "$TENANT_STATE_DIR/tenants.tsv" | wc -l | tr -d ' ') == "$total" ]]
}
usage_exit_2() {
    expect_exit 2 bash "$TENANT" "$@"
}

echo '== tenant scripts, offline fixtures (no containers touched) =='
printf '   json parser: %s\n' "${PY:-none (structural greps only)}"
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
run_case 'provision only runs volume ls and live port reads; deprovision only runs the read-only project ps' docker_calls_read_only
run_case 'commented template limits become uncommented tenant defaults' fixture_limits commented
run_case 'repeated CRLF limit assignments use the final value exactly once' fixture_limits repeated
run_case 'missing template limits fail closed without state changes' fixture_limits missing
run_case 'empty final template limit fails closed without state changes' fixture_limits empty

echo '== provisioner v0: re-provision rule, --reuse-secrets, verbs, locks =='
reprovision_registered() {
    refused 'existing state \(registry row; live env file .*alpha\.env; TLS certificate directory .*\).*--reuse-secrets' alpha --apply &&
        refused 'existing state \(registry row; live env file .*alpha\.env; TLS certificate directory .*\).*--reuse-secrets' alpha
}
retired_only_refused() {
    make_retired retonly || return 1
    refused 'existing state \(retired env file .*retonly\.env; retired TLS certificate directory .*\)' retonly --apply &&
        refused 'existing state \(retired env file .*retonly\.env; retired TLS certificate directory .*\)' retonly
}
tenant_wrappers() {
    expect_exit 0 bash "$TENANT" provision wrapdry || return 1
    grep -Fxq 'DRY RUN: nothing written (re-run with --apply)' "$WORK/stdout" || return 1
    expect_exit 1 bash "$TENANT" provision alpha || return 1
    expect_exit 1 bash "$TENANT" deprovision unknown || return 1
    expect_exit 0 bash "$TENANT" deprovision alpha || return 1
    grep -Fxq 'DRY RUN: nothing written (re-run with --apply)' "$WORK/stdout" &&
        grep -Fxq 'Env file would be retired to state/retired/alpha.env' "$WORK/stdout"
}
final_registry_untouched() {
    cmp -s "$WORK/environments.before" "$TENANT_ENVIRONMENTS_TSV" && [[ ! -d $TENANT_STATE_DIR/.lock ]]
}
run_case 're-provision of a registered id refuses with the reuse hint; state untouched' reprovision_registered
run_case 're-provision refuses when only an env file exists' envfile_only_refused
run_case 'a pruned-env tombstone refuses --reuse-secrets and a fresh provision replaces it' pruned_tombstone_provision
run_case 're-provision refuses when only a retired env file exists' retired_only_refused
run_case 're-provision refuses when only Docker volumes exist, with or without --reuse-secrets' volumes_only_refused
run_case 'volume check failure: dry run warns, --apply refuses, TENANT_VOLUME_CHECK=skip bypasses' volume_check_unavailable
run_case 'live port check: a foreign container publishing slot 0 moves a fresh provision to slot 1 (dry run and --apply)' live_case foreign live_foreign_skips
run_case 'live port check: own-project containers never count as foreign; --reuse-secrets keeps the stored block' live_case own live_own_project_reuse
run_case 'live port check: docker ps failure refuses --apply and writes nothing; dry run warns' live_case fail live_docker_failure
run_case 'live port check: TENANT_PORT_CHECK=skip restores the registry-only allocation' live_case skip live_check_skip
run_case 'live port check: non-docker TCP and UDP listeners from ss move the allocation' live_case ss live_ss_listener
run_case '--reuse-secrets with no existing state refuses: nothing to reuse' refused 'nothing to reuse' brandnew --reuse-secrets --apply
run_case '--reuse-secrets dry run with no existing state refuses too' refused 'nothing to reuse' brandnew --reuse-secrets
run_case '--reuse-secrets on a registered tenant keeps secrets, ports and registry byte-identical' reuse_registered
run_case '--reuse-secrets from the retired file keeps secrets and a still-free port block' reuse_keeps_free_block
run_case '--reuse-secrets moves to a free block and keeps the public host when the stored block was taken' reuse_moves_taken_block
run_case '--reuse-secrets refuses a stored env file with a missing or empty secret' reuse_incomplete_secrets
run_case '--reuse-secrets never overrides a foreign or mismatched registry identity' reuse_foreign_identity
run_case 'deprovision retires the env file; reuse consumes it; a stale retired file is replaced' deprovision_retires

run_case 'list prints a header and one line per tenant in registry order; no docker, no lock' list_text
run_case 'list --json has the documented shape for every registered tenant' list_json_check
run_case 'list on a missing state directory is an empty list and writes nothing' list_empty
run_case 'list --json escapes quotes and backslashes and reports a missing env file' list_json_weird
run_case 'status prints the exact compose ps command; running fixture reports running' status_check alpha running 'gateway\trunning\thealthy\nredis\trunning\thealthy\n'
run_case 'status reports partial when only some services run' status_check alpha partial 'gateway\trunning\thealthy\nnakama\texited\t\n'
run_case 'status reports stopped when no service runs' status_check alpha stopped 'gateway\texited\t\nredis\texited\t\n'
run_case 'status reports stopped with an empty service list' status_check alpha stopped ''
run_case 'status reports Watch on and watched true for an existing target' status_watched
run_case 'status fails when docker compose fails' status_failure
run_case 'status, start and stop refuse an unregistered tenant without calling docker' unregistered_verbs
run_case 'status, start and stop refuse a registered tenant whose env file is missing' missing_env_file

run_case 'provision a tenant for the lifecycle cases' apply_tenant ops
run_case 'start refuses a missing plugin before any Docker call' plugin_refuses missing
run_case 'start refuses an empty plugin before any Docker call' plugin_refuses empty
run_case 'start proceeds with a non-empty plugin' plugin_present
run_case '--build-plugin exports the plugin before compose up' plugin_build_case success
run_case 'failed plugin build refuses before any compose call' plugin_build_case fail
run_case 'successful build without an artifact refuses before any compose call' plugin_build_case empty
run_case '--build-plugin dry run prints the build and executes nothing' plugin_build_dry
run_case 'provision warns about a missing plugin and still writes tenant state' plugin_provision_warns
run_case 'start without --apply prints the up command and never calls docker' lifecycle_dry start
run_case 'stop without --apply prints the down command, no --volumes, never calls docker' lifecycle_dry stop
run_case 'start --apply runs preflight, then exactly the printed up command from backend/deploy' lifecycle_apply start
run_case 'stop --apply runs exactly the printed down command, never with --volumes' lifecycle_apply stop
run_case 'start --apply aborts before docker compose when the isolation preflight fails' start_preflight_blocks
run_case 'start --apply preflight is built from the registry ports and passes' start_preflight_passes
run_case 'start --apply fails when docker compose up fails' compose_failure start
run_case 'stop --apply fails when docker compose down fails' compose_failure stop
run_case 'start and stop --apply wait for a held lock and fail fast with TENANT_LOCK_TIMEOUT=0' lifecycle_lock
for args in '' bogus 'list alpha' 'list --apply' status 'status alpha --apply' start 'start alpha --json' 'stop alpha --json' 'stop alpha --build-plugin' 'status alpha --build-plugin' 'start alpha --bogus' 'start alpha extra' 'start Upper' 'status dev' 'provision --json' 'deprovision --json'; do
    # shellcheck disable=SC2086
    run_case "tenant.sh usage error exits 2: ${args:-<no arguments>}" usage_exit_2 $args
done
run_case 'tenant.sh provision and deprovision delegate to the existing scripts' tenant_wrappers

run_case 'TENANT_LOCK_TIMEOUT=0 fails at once on a held lock and leaves that lock alone' lock_held_fails_fast
run_case 'TENANT_LOCK_TIMEOUT must be an integer >= 0' lock_timeout_invalid
run_case 'a held lock that is released in time lets provision --apply succeed' lock_wait_succeeds
run_case 'a held lock stays held even when mkdir lies about an existing directory' lock_survives_lying_mkdir
run_case 'three rounds of two concurrent provisions all succeed with distinct port blocks' concurrent_provision
run_case 'registry port blocks are pairwise disjoint after all provisioning' registry_ports_unique
run_case 'environments.tsv stayed byte-identical and no lock is left behind' final_registry_untouched

echo '== tenant TLS: offline certificates, ownership shims and client pins =='
tls_fingerprint() {
    local value
    value=$(openssl x509 -in "$1" -noout -fingerprint -sha256) || return 1
    printf '%s' "${value#*=}"
}
tls_modes() {
    local dir=$1 env_file=$2 key_mode env_mode
    [[ $(stat -c %a "$dir") == 755 && $(stat -c %a "$dir/tls.crt") == 644 ]] || return 1
    [[ ! -e $dir/tls.key && -f $dir/tls.key.age ]] || return 1
    key_mode=$(stat -c %a "$dir/tls.key.age") env_mode=$(stat -c %a "$env_file")
    case "$(uname -s)" in
        MINGW*|MSYS*|CYGWIN*)
            # NTFS reports a read-only file as 444 and a writable file as 644;
            # check chmod's requested Unix modes too. WSL/Linux remain strict.
            [[ ( $key_mode == 644 || $key_mode == 600 ) && ( $env_mode == 644 || $env_mode == 600 ) ]] ;;
        *) [[ $key_mode == 600 && $env_mode == 600 ]] ;;
    esac || return 1
    grep -Eq '^0400 .*/\.tls\.key\.[0-9]+$' "$WORK/chmod.log" &&
        grep -Eq '^600 .*/env/\.tenant\.[^/]+$' "$WORK/chmod.log"
}
tls_dry_plan() {
    local mode=$1
    export TENANT_STATE_DIR=$WORK/tls-dry-$mode
    if [[ $mode == on ]]; then
        TENANT_TEST_UID=1000 TENANT_TEST_SUDO_DENY=1 expect_exit 0 bash "$PROVISION" preview || return 1
        grep -Fxq "TLS: on (per-tenant self-signed, $(realpath -m "$TENANT_STATE_DIR/tls/preview"))" "$WORK/stdout" &&
            grep -Fq -- "-f docker-compose.yml -f docker-compose.tls.yml -f $DEPLOY/tenant/compose.runtime-tls.yml -f $DEPLOY/tenant/compose.logs.yml -f $DEPLOY/tenant/compose.runtime-secrets.yml --env-file " "$WORK/stdout" || return 1
    else
        expect_exit 0 bash "$TENANT" provision preview --no-tls || return 1
        grep -Fxq 'TLS: off (--no-tls)' "$WORK/stdout" &&
            ! grep -Fq 'docker-compose.tls.yml' "$WORK/stdout" || return 1
    fi
    [[ ! -e $TENANT_STATE_DIR && ! -s $WORK/stderr ]] &&
        grep -Fxq 'DRY RUN: nothing written (re-run with --apply)' "$WORK/stdout"
}
tls_default_contract() {
    local dir key value fingerprint
    export TENANT_STATE_DIR=$WORK/tls-default
    apply_tenant secure || return 1
    dir=$(realpath -m "$TENANT_STATE_DIR/tls/secure")
    [[ $(env_value secure TLS_DIR) == "$dir" && -f $dir/tls.crt && -f $dir/tls.key.age && ! -e $dir/tls.key ]] || return 1
    for key in GATEWAY_TLS_CERT GATEWAY_TLS_KEY NAKAMA_TLS_CERT NAKAMA_TLS_KEY NAKAMA_URL NAKAMA_TLS_PIN; do
        case "$key" in
            GATEWAY_TLS_CERT) value=/etc/gateway/tls/tls.crt ;;
            GATEWAY_TLS_KEY) value=/etc/gateway/tls/tls.key ;;
            NAKAMA_TLS_CERT|NAKAMA_TLS_PIN) value=/nakama/tls/tls.crt ;;
            NAKAMA_TLS_KEY) value=/nakama/tls/tls.key ;;
            NAKAMA_URL) value=https://nakama:7350 ;;
        esac
        [[ $(env_value secure "$key") == "$value" ]] || return 1
    done
    tls_modes "$dir" "$TENANT_STATE_DIR/env/secure.env" || return 1
    # Provision encrypts the private key in tmpfs; uid 65532 is set at start.
    [[ $(env_value secure GAMESERVER_SEALED) == require ]] || return 1
    fingerprint=$(tls_fingerprint "$dir/tls.crt") || return 1
    [[ $(grep -Fc "TLS certificate: $dir/tls.crt" "$WORK/stdout") == 1 &&
       $(grep -Fc "Certificate SHA-256 fingerprint: $fingerprint" "$WORK/stdout") == 1 ]] &&
        grep -Fq -- "-f docker-compose.yml -f docker-compose.tls.yml -f $DEPLOY/tenant/compose.runtime-tls.yml -f $DEPLOY/tenant/compose.logs.yml -f $DEPLOY/tenant/compose.runtime-secrets.yml --env-file " "$WORK/stdout" &&
        ! grep -Fq 'docker-compose.override' "$WORK/stdout" && tls_key_not_logged "$dir/tls.key"
}
tls_public_hosts() {
    export TENANT_STATE_DIR=$WORK/tls-hosts
    expect_exit 0 bash "$TENANT" provision hosts --apply --tls-host 203.0.113.7 --tls-host tenant.example.org || return 1
    openssl x509 -in "$TENANT_STATE_DIR/tls/hosts/tls.crt" -noout -ext subjectAltName > "$WORK/sans.out" || return 1
    local san
    for san in DNS:nakama DNS:gateway DNS:localhost 'IP Address:127.0.0.1' 'IP Address:203.0.113.7' DNS:tenant.example.org; do
        grep -Fq "$san" "$WORK/sans.out" || return 1
    done
    tls_key_not_logged "$TENANT_STATE_DIR/tls/hosts/tls.key"
}
tls_opt_out() {
    local key verb
    export TENANT_STATE_DIR=$WORK/tls-off
    expect_exit 0 bash "$PROVISION" plain --no-tls --apply || return 1
    grep -Fxq 'TLS: off (--no-tls)' "$WORK/stdout" && [[ ! -e $TENANT_STATE_DIR/tls ]] || return 1
    for key in TLS_DIR GATEWAY_TLS_CERT GATEWAY_TLS_KEY NAKAMA_TLS_CERT NAKAMA_TLS_KEY NAKAMA_URL NAKAMA_TLS_PIN; do
        [[ $(env_value plain "$key") == "$(file_value "$TENANT_ENV_EXAMPLE" "$key")" ]] || return 1
    done
    for verb in start stop deprovision; do
        TENANT_TLS=1 expect_exit 0 bash "$TENANT" "$verb" plain || return 1
        ! grep -Fq 'docker-compose.tls.yml' "$WORK/stdout" || return 1
    done
    : > "$WORK/compose-ps.out"
    expect_exit 0 bash "$TENANT" status plain || return 1
    grep -Fxq 'TLS: off' "$WORK/stdout" && ! grep -Fq 'fingerprint:' "$WORK/stdout" || return 1
    expect_exit 0 bash "$TENANT" status plain --json || return 1
    grep -Fq '{"tenant_id":"plain","tier":"starter","compose_project":"rpg-t-plain","state":"stopped","tls":"off","watched":false,"tls_fingerprint":"","public_host":"",' "$WORK/stdout" &&
        grep -Fq '"nakama_http":{"protocol":"tcp","host":"","port":' "$WORK/stdout" &&
        grep -Fq ',"scheme":"http"}},"services":[]}' "$WORK/stdout" &&
        ! grep -Fq 'docker-compose.tls.yml' "$WORK/stderr"
}
tls_reuse_pin() {
    local dir fingerprint key_sha before
    export TENANT_STATE_DIR=$WORK/tls-reuse
    apply_tenant pinned || return 1
    dir=$TENANT_STATE_DIR/tls/pinned
    fingerprint=$(tls_fingerprint "$dir/tls.crt") key_sha=$(decrypt_fixture "$dir/tls.key.age" | sha256sum)
    before=$(snapshot)
    expect_exit 0 bash "$PROVISION" pinned --reuse-secrets || return 1
    [[ $(snapshot) == "$before" ]] && tls_key_not_logged "$dir/tls.key" || return 1
    expect_exit 0 bash "$PROVISION" pinned --reuse-secrets --apply --tls-host ignored.example.org || return 1
    [[ $(tls_fingerprint "$dir/tls.crt") == "$fingerprint" && $(decrypt_fixture "$dir/tls.key.age" | sha256sum) == "$key_sha" ]] &&
        tls_key_not_logged "$dir/tls.key"
}
tls_retire_restore() {
    local fingerprint key_sha retired_at now
    export TENANT_STATE_DIR=$WORK/tls-retire
    reset_docker
    apply_tenant pinned || return 1
    fingerprint=$(tls_fingerprint "$TENANT_STATE_DIR/tls/pinned/tls.crt")
    key_sha=$(decrypt_fixture "$TENANT_STATE_DIR/tls/pinned/tls.key.age" | sha256sum)
    expect_exit 0 bash "$DEPROVISION" pinned || return 1
    [[ $(grep -Fc -- "-f docker-compose.yml -f docker-compose.tls.yml -f $DEPLOY/tenant/compose.runtime-tls.yml -f $DEPLOY/tenant/compose.logs.yml -f $DEPLOY/tenant/compose.runtime-secrets.yml --env-file " "$WORK/stdout") == 2 ]] || return 1
    expect_exit 0 bash "$DEPROVISION" pinned --apply || return 1
    retired_at=$(stat -c %Y "$TENANT_STATE_DIR/retired/pinned.tls") || return 1
    now=$(date +%s) || return 1
    [[ ! -e $TENANT_STATE_DIR/tls/pinned && -f $TENANT_STATE_DIR/retired/pinned.tls/tls.key.age &&
       $(tls_fingerprint "$TENANT_STATE_DIR/retired/pinned.tls/tls.crt") == "$fingerprint" &&
       $retired_at -ge $((now - 10)) && $retired_at -le $now ]] &&
        tls_key_not_logged "$TENANT_STATE_DIR/retired/pinned.tls/tls.key" || return 1
    expect_exit 0 bash "$PROVISION" pinned --reuse-secrets --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/retired/pinned.tls && ! -e $TENANT_STATE_DIR/retired/pinned.env &&
       $(tls_fingerprint "$TENANT_STATE_DIR/tls/pinned/tls.crt") == "$fingerprint" &&
       $(decrypt_fixture "$TENANT_STATE_DIR/tls/pinned/tls.key.age" | sha256sum) == "$key_sha" ]] &&
        tls_key_not_logged "$TENANT_STATE_DIR/tls/pinned/tls.key"
}
tls_missing_pair() {
    local missing=$1
    export TENANT_STATE_DIR=$WORK/tls-missing-$missing
    apply_tenant pinned || return 1
    if [[ $missing == empty-key ]]; then
        : > "$TENANT_STATE_DIR/tls/pinned/tls.key.age"
    else
        if [[ $missing == key ]]; then rm -f -- "$TENANT_STATE_DIR/tls/pinned/tls.key.age"
        else rm -f -- "$TENANT_STATE_DIR/tls/pinned/tls.$missing"; fi
    fi
    refused 'Cannot reuse TLS:.*pair is missing' pinned --reuse-secrets --apply &&
        refused 'Cannot reuse TLS:.*pair is missing' pinned --reuse-secrets
}
tls_orphan_state() {
    local location=$1
    export TENANT_STATE_DIR=$WORK/tls-orphan-$location
    if [[ $location == live ]]; then
        mkdir -p "$TENANT_STATE_DIR/tls/orphan"
    else
        mkdir -p "$TENANT_STATE_DIR/retired/orphan.tls"
    fi
    refused 'existing state.*TLS certificate directory' orphan --apply &&
        refused 'Cannot reuse secrets without a stored env file' orphan --reuse-secrets --apply
}
NO_CHOWN_MESSAGE='tenant: Cannot set tenant runtime secret owner at start: sudo -n chown 65532:65532 is not permitted; nothing published'
tls_nonroot_refuses() {
    export TENANT_STATE_DIR=$WORK/tls-no-sudo
    TENANT_TEST_UID=1000 TENANT_TEST_SUDO_DENY=1 expect_exit 1 bash "$PROVISION" secure --apply || return 1
    [[ ! -e $TENANT_RUNTIME_DIR/secure && ! -e $TENANT_STATE_DIR/secrets/secure.env.age &&
       ! -e $TENANT_STATE_DIR/env/secure.env && ! -e $TENANT_STATE_DIR/tls/secure ]] &&
        grep -Fxq "$NO_CHOWN_MESSAGE" "$WORK/stderr" || return 1
    # --no-tls still needs sudo -n chown for the runtime secret files: refuse
    # before any state is written, with the same message.
    TENANT_TEST_UID=1000 TENANT_TEST_SUDO_DENY=1 expect_exit 1 bash "$PROVISION" plain --no-tls --apply || return 1
    grep -Fxq "$NO_CHOWN_MESSAGE" "$WORK/stderr" &&
        [[ ! -e $TENANT_RUNTIME_DIR/plain && ! -e $TENANT_STATE_DIR/secrets/plain.env.age &&
           ! -e $TENANT_STATE_DIR/env/plain.env && ! -e $TENANT_STATE_DIR/tls/plain &&
           ! -e $TENANT_STATE_DIR/tls/secure ]] || return 1
    # Root needs no sudo: --no-tls provisions without TLS state.
    TENANT_TEST_UID=0 TENANT_TEST_SUDO_DENY=1 expect_exit 0 bash "$PROVISION" plain --no-tls --apply || return 1
    [[ -f $TENANT_STATE_DIR/env/plain.env && ! -e $TENANT_STATE_DIR/tls/plain &&
       ! -e $TENANT_STATE_DIR/tls/secure ]]
}
tls_nonroot_sudo() {
    export TENANT_STATE_DIR=$WORK/tls-sudo
    TENANT_TEST_UID=1000 expect_exit 0 bash "$PROVISION" secure --apply || return 1
    TENANT_TEST_UID=1000 expect_exit 0 bash "$TENANT" start secure --apply || return 1
    grep -Eq '^-n chown 65532:65532 .*/\.tls\.key\.[0-9]+$' "$WORK/sudo.log" &&
        [[ ! -e $TENANT_STATE_DIR/tls/secure/tls.key && -f $TENANT_RUNTIME_DIR/secure/tls/tls.key ]] && tls_key_not_logged "$TENANT_STATE_DIR/tls/secure/tls.key"
}
# The hp-deploy runner: non-root, and its only sudo right is the chown rule.
# Provision, start, stop, start again and deprovision a TLS tenant whose
# runtime files report the container uid 65532; no other sudo call is made.
tls_nonroot_chown_only() {
    export TENANT_STATE_DIR=$WORK/tls-chown-only
    export TENANT_TEST_UID=1000 TENANT_TEST_SUDO_STRICT=1 TENANT_TEST_RUNTIME_FILE_OWNER=65532
    reset_docker
    : > "$WORK/sudo.log"; : > "$WORK/sudo-refused.log"
    expect_exit 0 bash "$PROVISION" chonly --apply || return 1
    [[ -f $TENANT_STATE_DIR/env/chonly.env && -s $TENANT_STATE_DIR/tls/chonly/tls.key.age ]] || return 1
    expect_exit 0 bash "$TENANT" start chonly --apply || return 1
    [[ -f $TENANT_RUNTIME_DIR/chonly/tls/tls.key && -n $(find "$TENANT_RUNTIME_DIR/chonly/secrets" -type f -print -quit) &&
       $(stat -c %u -- "$TENANT_RUNTIME_DIR/chonly/tls/tls.key") == 65532 ]] || return 1
    expect_exit 0 bash "$TENANT" stop chonly --apply || return 1
    [[ ! -e $TENANT_RUNTIME_DIR/chonly ]] || return 1
    expect_exit 0 bash "$TENANT" start chonly --apply || return 1
    [[ -f $TENANT_RUNTIME_DIR/chonly/tls/tls.key ]] || return 1
    expect_exit 0 bash "$DEPROVISION" chonly --apply || return 1
    [[ ! -e $TENANT_RUNTIME_DIR/chonly && ! -e $TENANT_STATE_DIR/env/chonly.env && ! -s $WORK/sudo-refused.log ]] || {
        cat "$WORK/sudo-refused.log"; return 1; }
    grep -Fxq -- '-n -l /usr/bin/chown 65532:65532 -- /nonexistent-probe' "$WORK/sudo.log" &&
        grep -Eq -- '^-n chown 65532:65532 -- .*/chonly/secrets/\.[A-Z0-9_]+\.[A-Za-z0-9]+$' "$WORK/sudo.log" &&
        grep -Eq -- '^-n chown 65532:65532 -- .*/chonly/tls/\.tls\.key\.[0-9]+$' "$WORK/sudo.log" &&
        ! grep -Ev -- '^-n (-l /usr/bin/chown|chown) 65532:65532 -- ' "$WORK/sudo.log"
}
# A policy that would pass the old `sudo -n true` probe but has no chown right
# refuses provision with the exact missing right, before any state is written.
tls_nonroot_no_chown() {
    export TENANT_STATE_DIR=$WORK/tls-no-chown
    export TENANT_TEST_UID=1000 TENANT_TEST_SUDO_NO_CHOWN=1
    sudo -n true || return 1
    expect_exit 1 bash "$PROVISION" nochown --apply || return 1
    nothing_written() {
        [[ ! -e $TENANT_RUNTIME_DIR/nochown && ! -e $TENANT_STATE_DIR/secrets/nochown.env.age &&
           ! -e $TENANT_STATE_DIR/env/nochown.env && ! -e $TENANT_STATE_DIR/tls/nochown &&
           ! -e $TENANT_STATE_DIR/tenants.tsv ]] &&
            [[ -z $(find "$TENANT_RUNTIME_DIR" -maxdepth 1 -name '.tenant-tls.*' -print -quit 2>/dev/null) ]]
    }
    grep -Fxq "$NO_CHOWN_MESSAGE" "$WORK/stderr" && nothing_written || return 1
    # The strict runner shim with the chown rule refused: same refusal.
    TENANT_TEST_SUDO_NO_CHOWN=0 TENANT_TEST_SUDO_STRICT=1 TENANT_TEST_SUDO_DENY=1 expect_exit 1 bash "$PROVISION" nochown --no-tls --apply || return 1
    grep -Fxq "$NO_CHOWN_MESSAGE" "$WORK/stderr" && nothing_written
}
tls_generator_owner_failure() {
    local dir=$WORK/tls-generator-failure
    TENANT_TEST_UID=1000 TENANT_TEST_SUDO_DENY=1 TLS_REQUIRE_OWNER=1 TLS_OUT_DIR=$dir \
        expect_exit 1 bash "$DEPLOY/tls/make-self-signed.sh" localhost || return 1
    [[ ! -e $dir/tls.crt && ! -e $dir/tls.key && -z $(find "$dir" -type f -print) ]] &&
        grep -Fq 'TLS requires the gateway key owner 65532:65532' "$WORK/stderr" &&
        ! grep -Eq -- '-----BEGIN .*PRIVATE KEY-----' "$WORK/stdout" "$WORK/stderr"
}
sealed_dry_plan() {
    local mode=$1
    local -a flags=()
    export TENANT_STATE_DIR=$WORK/sealed-dry-$mode
    [[ $mode != off ]] || flags+=(--no-sealed)
    expect_exit 0 bash "$TENANT" provision preview "${flags[@]}" || return 1
    if [[ $mode == off ]]; then
        grep -Fxq 'Sealed: off (--no-sealed)' "$WORK/stdout" || return 1
    else
        grep -Fxq 'Sealed: require' "$WORK/stdout" || return 1
    fi
    grep -Fxq 'Public endpoint: run tenant.sh endpoint preview --host <public-dns-or-ip> --apply to advertise a reachable address.' "$WORK/stdout" &&
        grep -Fxq 'DRY RUN: nothing written (re-run with --apply)' "$WORK/stdout" &&
        [[ ! -e $TENANT_STATE_DIR ]]
}
sealed_provision() {
    local mode=$1
    local -a flags=()
    export TENANT_STATE_DIR=$WORK/sealed-new-$mode
    [[ $mode != off ]] || flags+=(--no-sealed)
    expect_exit 0 bash "$TENANT" provision secure --no-tls "${flags[@]}" --apply || return 1
    [[ $(env_value secure GAMESERVER_SEALED) == "$mode" &&
       $(env_value secure GAMESERVER_PUBLIC_ADDR) == ":$(env_value secure GAMESERVER_CONTAINER_PORT)" ]] &&
        grep -Fq 'tenant.sh endpoint secure --host <public-dns-or-ip> --apply' "$WORK/stdout"
}
sealed_reuse() {
    local mode=$1 before
    local -a flags=()
    export TENANT_STATE_DIR=$WORK/sealed-reuse-$mode
    expect_exit 0 bash "$PROVISION" secure --no-tls --apply || return 1
    case "$mode" in
        off) sed -i 's/^GAMESERVER_SEALED=.*/GAMESERVER_SEALED=off/' "$TENANT_STATE_DIR/env/secure.env" ;;
        override) flags+=(--no-sealed) ;;
        missing) sed -i '/^GAMESERVER_SEALED=/d' "$TENANT_STATE_DIR/env/secure.env" ;;
        retired)
            sed -i 's/^GAMESERVER_SEALED=.*/GAMESERVER_SEALED=off/' "$TENANT_STATE_DIR/env/secure.env"
            expect_exit 0 bash "$DEPROVISION" secure --apply --force || return 1 ;;
    esac
    before=$(snapshot)
    expect_exit 0 bash "$PROVISION" secure --no-tls --reuse-secrets "${flags[@]}" || return 1
    [[ $(snapshot) == "$before" ]] || return 1
    expect_exit 0 bash "$PROVISION" secure --no-tls --reuse-secrets "${flags[@]}" --apply || return 1
    case "$mode" in
        require|missing) [[ $(env_value secure GAMESERVER_SEALED) == require ]] ;;
        *) [[ $(env_value secure GAMESERVER_SEALED) == off ]] ;;
    esac
}
run_case 'sealed default dry run prints require and the endpoint hint, writes nothing' sealed_dry_plan require
run_case '--no-sealed dry run prints the opt-out and writes nothing' sealed_dry_plan off
run_case 'new tenant requires sealed transport and retains the hostless public port' sealed_provision require
run_case '--no-sealed explicitly writes off for a local tenant' sealed_provision off
run_case 'reuse preserves sealed require' sealed_reuse require
run_case 'reuse preserves an existing sealed off value' sealed_reuse off
run_case '--no-sealed overrides a stored require value on reuse' sealed_reuse override
run_case 'reuse defaults a missing sealed key to require' sealed_reuse missing
run_case 'reuse preserves sealed off from the retired env file' sealed_reuse retired

run_case 'TLS dry run is on by default, adds the overlay and writes nothing without sudo' tls_dry_plan on
run_case '--no-tls dry run says off, omits the overlay and writes nothing' tls_dry_plan off
run_case 'TLS default env keys, public pin, modes, owner request and sealed KCP are correct' tls_default_contract
run_case 'repeatable --tls-host passes through tenant.sh and adds IP/DNS SANs to fixed names' tls_public_hosts
run_case '--no-tls retains template keys, omits every compose overlay and reports status off' tls_opt_out
run_case 'TLS reuse preserves certificate and key bytes without logging the key' tls_reuse_pin
run_case 'deprovision retires TLS beside the env file and reuse restores the exact pin and key' tls_retire_restore
run_case 'TLS reuse refuses a missing key in dry run and apply without changing state' tls_missing_pair key
run_case 'TLS reuse refuses a missing certificate in dry run and apply without changing state' tls_missing_pair crt
run_case 'TLS reuse refuses an empty key in dry run and apply without changing state' tls_missing_pair empty-key
run_case 'a live certificate directory alone is existing state' tls_orphan_state live
run_case 'a retired certificate directory alone is existing state' tls_orphan_state retired
run_case 'non-root without sudo refuses TLS provision before publishing any state' tls_nonroot_refuses
run_case 'non-root start uses sudo -n chown and never logs the key' tls_nonroot_sudo
run_case 'non-root runner with only the chown sudo rule provisions, starts, stops and deprovisions TLS' tls_nonroot_chown_only
run_case 'non-root without the chown right refuses provision naming it, even when sudo -n true passes' tls_nonroot_no_chown
run_case 'the certificate generator refuses required ownership before publishing either file' tls_generator_owner_failure
for args in '--tls-host' '--tls-host --apply' '--no-tls --tls-host example.org'; do
    # shellcheck disable=SC2086
    run_case "invalid TLS options exit 2: $args" expect_exit 2 bash "$PROVISION" secure $args
done

# The deploy and history verbs have their own suite with its own fixtures (deploy_test.sh).
# Run it standalone with: bash backend/deploy/tests/tenant/deploy_test.sh
deploy_suite() {
    local out
    out=$(env -u TENANT_ENVIRONMENTS_TSV -u TENANT_ENV_EXAMPLE bash "$HERE/deploy_test.sh" 2>&1) || {
        printf '%s\n' "$out" | grep -v ' PASS ' | sed 's/^/    /'
        return 1
    }
    printf '    deploy_test.sh: %s\n' "$(printf '%s\n' "$out" | tail -n 1)"
}
run_case 'deploy and history verbs: deploy_test.sh passes (good, rollback, dry run, lock, retention, history, usage)' deploy_suite
run_case 'public endpoint and firewall contracts: endpoint_test.sh passes' env -u TENANT_STATE_DIR -u TENANT_ENVIRONMENTS_TSV -u TENANT_ENV_EXAMPLE bash "$HERE/endpoint_test.sh"
run_case 'encrypted tenant storage and runtime contracts: secrets_test.sh passes' env -u TENANT_STATE_DIR -u TENANT_ENVIRONMENTS_TSV -u TENANT_ENV_EXAMPLE bash "$HERE/secrets_test.sh"
# Standalone suites that build their own fixtures run in a clean environment: no
# exported TENANT_* / TENANT_TEST_* variable (TENANT_TEST_UID=0) and no id/stat shims.
run_case 'tenant entrypoint tolerates old analytics mounts: entrypoint_compat_test.sh passes' env -i HOME="$HOME" PATH="$ORIGINAL_PATH" ${TMPDIR:+TMPDIR="$TMPDIR"} bash "$HERE/entrypoint_compat_test.sh"
run_case 'tenant tree sync contracts: sync_tree_test.sh passes' env -i HOME="$HOME" PATH="$ORIGINAL_PATH" ${TMPDIR:+TMPDIR="$TMPDIR"} bash "$HERE/sync_tree_test.sh"
run_case 'secret class rotation and rollback contracts: rotate_test.sh passes' env -u TENANT_STATE_DIR -u TENANT_ENVIRONMENTS_TSV -u TENANT_ENV_EXAMPLE bash "$HERE/rotate_test.sh"

backup_suite() {
    local out
    out=$(bash "$HERE/backup_test.sh" 2>&1) || {
        printf '%s\n' "$out" | grep -v ' PASS ' | sed 's/^/    /'
        return 1
    }
    printf '    backup_test.sh: %s\n' "$(printf '%s\n' "$out" | tail -n 1)"
}
run_case 'per-tenant backups: backup_test.sh passes (offsite, alerts, isolation, credentials, dry run)' backup_suite

prune_retired_suite() {
    local out
    out=$(bash "$HERE/prune_retired_test.sh" 2>&1) || {
        printf '%s\n' "$out" | grep -v ' PASS ' | sed 's/^/    /'
        return 1
    }
    printf '    prune_retired_test.sh: %s\n' "$(printf '%s\n' "$out" | tail -n 1)"
}
run_case 'retired env pruning: prune_retired_test.sh passes (dry run, age, tombstone, locking)' prune_retired_suite

offsite_backup_suite() {
    local out
    out=$(bash "$DEPLOY/db/tests/offsite_backup_test.sh" 2>&1) || {
        printf '%s\n' "$out" | grep -v ' PASS ' | sed 's/^/    /'
        return 1
    }
    printf '    offsite_backup_test.sh: %s\n' "$(printf '%s\n' "$out" | tail -n 1)"
}
run_case 'offsite DB backup retention suite runs from tenant tests' offsite_backup_suite

restore_suite() {
    local out
    out=$(bash "$HERE/restore_test.sh" 2>&1) || {
        printf '%s\n' "$out" | grep -v ' PASS ' | sed 's/^/    /'
        return 1
    }
    printf '    restore_test.sh: %s\n' "$(printf '%s\n' "$out" | tail -n 1)"
}
run_case 'per-tenant restores: restore_test.sh passes (dry run, overwrite refusal, helpers, credentials, recovery)' restore_suite

export_suite() {
    local out
    out=$(bash "$HERE/export_test.sh" 2>&1) || {
        printf '%s\n' "$out" | grep -v ' PASS ' | sed 's/^/    /'
        return 1
    }
    printf '    export_test.sh: %s\n' "$(printf '%s\n' "$out" | tail -n 1)"
}
run_case 'customer exports: export_test.sh passes (dumps, manifest, JSON, isolation, cleanup, modes)' export_suite

purge_suite() {
    local out
    out=$(bash "$HERE/purge_test.sh" 2>&1) || {
        printf '%s\n' "$out" | grep -v ' PASS ' | sed 's/^/    /'
        return 1
    }
    printf '    purge_test.sh: %s\n' "$(printf '%s\n' "$out" | tail -n 1)"
}
run_case 'tenant purge: purge_test.sh passes (proof, guards, dry run, isolation, audit)' purge_suite

# Each anonymous-volume case owns a Docker fixture directory and tenant state.
# Project-filtered ps fixtures include another tenant and the main stack so a
# missing/wrong filter cannot accidentally pass an isolation assertion.
anonymous_volumes() (
    local mode=$1 fixture=$WORK/anonymous-$1 own other main named before
    fixture=$WORK/anonymous-$mode
    mkdir -p "$fixture" || return 1
    export TENANT_STATE_DIR=$fixture/state TENANT_WATCH_DIR=$fixture/watch
    export TENANT_DOCKER_WORK=$fixture TENANT_DOCKER_LOG=$fixture/docker.log
    : > "$fixture/docker-ps.out"
    : > "$fixture/compose-ps.out"
    : > "$fixture/anonymous-fixtures"
    : > "$fixture/removed-volumes.out"
    printf -v own '%064d' 1
    printf -v other '%064d' 2
    printf -v main '%064d' 3
    named=rpg-t-anon_postgres
    expect_exit 0 bash "$PROVISION" anon --no-tls --apply || return 1
    printf 'rpg-t-anon-db\n' > "$fixture/containers-rpg-t-anon.out"
    printf 'rpg-t-other-db\n' > "$fixture/containers-rpg-t-other.out"
    printf 'rpg-main-db\n' > "$fixture/containers-rpg-main.out"
    printf 'rpg-t-anon\n%s\n%s\n' "$own" "$named" > "$fixture/mounts-rpg-t-anon-db.out"
    printf 'rpg-t-other\n%s\n' "$other" > "$fixture/mounts-rpg-t-other-db.out"
    printf 'rpg-main\n%s\n' "$main" > "$fixture/mounts-rpg-main-db.out"
    printf 'anonymous|\n' | tee "$fixture/label-$own.out" "$fixture/label-$other.out" > "$fixture/label-$main.out"
    printf '|rpg-t-anon\n' > "$fixture/label-$named.out"
    # A named volume whose name happens to look anonymous must also be excluded.
    local hex_named
    printf -v hex_named '%064d' 4
    printf '%s\n' "$hex_named" >> "$fixture/mounts-rpg-t-anon-db.out"
    printf '|rpg-t-anon\n' > "$fixture/label-$hex_named.out"
    if [[ $mode == wrong-project || $mode == inspect-failure ]]; then
        if [[ $mode == wrong-project ]]; then
            printf 'rpg-t-other\n%s\n' "$other" > "$fixture/mounts-rpg-t-anon-db.out"
        else
            rm -- "$fixture/mounts-rpg-t-anon-db.out"
        fi
        expect_exit 1 bash "$TENANT" stop anon --apply || return 1
        [[ ! -s $fixture/removed-volumes.out && ! -e $TENANT_STATE_DIR/volumes/anon.anonymous ]] &&
            ! grep -q ' --profile realtime down$' "$TENANT_DOCKER_LOG"
        return
    fi
    # start captures ownership before and after up, deduplicating the ledger.
    expect_exit 0 bash "$TENANT" start anon --apply || return 1
    [[ $(cat "$TENANT_STATE_DIR/volumes/anon.anonymous") == "$own" ]] || return 1
    grep -Fq "600 $TENANT_STATE_DIR/volumes/.anonymous." "$fixture/chmod.log" || return 1
    if [[ $mode == dry-stop || $mode == dry-deprovision ]]; then
        local verb=stop
        [[ $mode != dry-deprovision ]] || verb=deprovision
        before=$(snapshot)
        cp "$TENANT_DOCKER_LOG" "$fixture/before.log"
        expect_exit 0 bash "$TENANT" "$verb" anon || return 1
        [[ $(snapshot) == "$before" && ! -s $fixture/removed-volumes.out ]] &&
            cmp -s "$TENANT_DOCKER_LOG" "$fixture/before.log" &&
            grep -Fxq "Remove recorded anonymous volume: $own" "$WORK/stdout"
        return
    fi
    case "$mode" in
        invalid-stop|invalid-deprovision)
            local verb=deprovision
            if [[ $mode == invalid-stop ]]; then
                verb=stop
                : > "$fixture/corrupt-ledger-on-down"
            else
                : > "$fixture/containers-rpg-t-anon.out"
                printf 'invalid-volume\n' > "$TENANT_STATE_DIR/volumes/anon.anonymous"
            fi
            expect_exit 0 bash "$TENANT" "$verb" anon --apply || return 1
            grep -q 'WARNING: anonymous volume ledger cleanup failed' "$WORK/stderr" &&
                grep -q '^APPLIED:' "$WORK/stdout" && [[ ! -s $fixture/removed-volumes.out ]] || return 1
            if [[ $verb == deprovision ]]; then
                [[ ! -e $TENANT_STATE_DIR/env/anon.env && -f $TENANT_STATE_DIR/retired/anon.env && $(registry_rows anon) == 0 ]] || return 1
            fi
            [[ $(cat "$TENANT_STATE_DIR/volumes/anon.anonymous") == invalid-volume ]]
            return ;;
        absent|inspect-error|mixed)
            : > "$fixture/containers-rpg-t-anon.out"
            if [[ $mode == absent ]]; then
                rm -- "$fixture/label-$own.out"
            elif [[ $mode == inspect-error ]]; then
                : > "$fixture/volume-inspect-fail"
            else
                local missing
                printf -v missing '%064d' 5
                printf '%s\n' "$missing" >> "$TENANT_STATE_DIR/volumes/anon.anonymous"
                : > "$fixture/volume-rm-fail"
            fi
            expect_exit 0 bash "$DEPROVISION" anon --apply || return 1
            if [[ $mode == absent ]]; then
                [[ ! -e $TENANT_STATE_DIR/volumes/anon.anonymous && ! -s $fixture/removed-volumes.out && ! -s $WORK/stderr ]] || return 1
                # Already retired; exercise the helper directly for an idempotent retry.
                # shellcheck disable=SC2034 # read by the sourced library, or a placeholder field
                (source "$DEPLOY/tenant/lib.sh"; STATE_DIR=$TENANT_STATE_DIR APPLY=1; tenant_anon_volumes_remove anon) > "$fixture/retry.out" 2> "$fixture/retry.err"
                [[ ! -s $fixture/retry.out && ! -s $fixture/retry.err ]]
            else
                [[ $(cat "$TENANT_STATE_DIR/volumes/anon.anonymous") == "$own" ]] &&
                    grep -Fq "600 $TENANT_STATE_DIR/volumes/.anonymous." "$fixture/chmod.log"
            fi
            return ;;
        stop) expect_exit 0 bash "$TENANT" stop anon --apply || return 1 ;;
        deprovision)
            # Containers already removed externally: only the saved ownership
            # permits attributing the otherwise unlabelled volume now.
            : > "$fixture/containers-rpg-t-anon.out"
            expect_exit 0 bash "$DEPROVISION" anon --apply || return 1 ;;
        in-use)
            : > "$fixture/volume-rm-fail"
            expect_exit 0 bash "$DEPROVISION" anon --force --apply || return 1
            grep -q 'WARNING: cannot remove recorded anonymous volume' "$WORK/stderr" || return 1 ;;
        relabelled)
            printf 'anonymous|rpg-t-other\n' > "$fixture/label-$own.out"
            : > "$fixture/containers-rpg-t-anon.out"
            expect_exit 0 bash "$DEPROVISION" anon --apply || return 1
            [[ ! -s $fixture/removed-volumes.out ]] &&
                grep -q 'leaving it untouched' "$WORK/stderr"
            return ;;
    esac
    # Assert the complete rm argument set, including no cross-tenant/main/named
    # volume. The failed in-use attempt is logged too, and must retire state.
    [[ $(cat "$fixture/removed-volumes.out") == "$own" &&
       -f $fixture/label-$other.out && -f $fixture/label-$main.out &&
       -f $fixture/label-$named.out && -f $fixture/label-$hex_named.out &&
       -s $fixture/containers-rpg-t-other.out && -s $fixture/containers-rpg-main.out ]] || return 1
    if [[ $mode != stop ]]; then
        [[ ! -e $TENANT_STATE_DIR/env/anon.env && -f $TENANT_STATE_DIR/retired/anon.env &&
           $(registry_rows anon) == 0 ]] || return 1
        # The helper remains usable after retirement, without a registry row.
        local listed
        # shellcheck disable=SC2034 # read by the sourced library, or a placeholder field
        listed=$(source "$DEPLOY/tenant/lib.sh"; STATE_DIR=$TENANT_STATE_DIR; tenant_anon_volumes_list anon) || return 1
        if [[ $mode == in-use ]]; then [[ $listed == "$own" ]] || return 1; else [[ -z $listed ]] || return 1; fi
    fi
    if [[ $mode == in-use ]]; then
        [[ -f $TENANT_STATE_DIR/volumes/anon.anonymous ]]
    else
        [[ ! -e $TENANT_STATE_DIR/volumes/anon.anonymous ]]
    fi
)
run_case 'stop removes only project-attributed anonymous volumes, retaining named/other/main volumes' anonymous_volumes stop
run_case 'deprovision removes anonymous volumes using the ledger after containers are gone' anonymous_volumes deprovision
run_case 'stop dry run prints recorded anonymous removals and changes nothing' anonymous_volumes dry-stop
run_case 'deprovision dry run prints recorded anonymous removals and changes nothing' anonymous_volumes dry-deprovision
run_case 'in-use anonymous volume removal warns and does not prevent force retirement' anonymous_volumes in-use
run_case 'container project mismatch refuses stop before down or volume deletion' anonymous_volumes wrong-project
run_case 'container inspection failure refuses stop before down or volume deletion' anonymous_volumes inspect-failure
run_case 'recorded volume with a new project label remains untouched' anonymous_volumes relabelled
run_case 'invalid ledger warns without interrupting deprovision retirement' anonymous_volumes invalid-deprovision
run_case 'ledger corrupted during down warns without failing completed stop' anonymous_volumes invalid-stop
run_case 'already absent volume is pruned and cleanup retry has no stale warnings' anonymous_volumes absent
run_case 'Docker inspection failure retains the ledger for retry' anonymous_volumes inspect-error
run_case 'mixed ledger atomically prunes absent ids while retaining in-use ids' anonymous_volumes mixed

run_case 'tenant log labels, bounded rotation and compose overlay' bash "$HERE/labels_test.sh"
run_case 'tenant tiers: provisioning, port blocks, connection budgets and compose' bash "$HERE/tier_provision_test.sh"
run_case 'tenant tier changes: dry run, upgrade and guarded downgrade' bash "$HERE/tier_upgrade_test.sh"
run_case 'tenant logs fetch: logs_test.sh passes (arguments, isolation, caps, redaction, JSON)' bash "$HERE/logs_test.sh"
run_case 'analytics read verb: analytics_test.sh passes (arguments, format, empty, trimmed, caps)' bash "$HERE/analytics_test.sh"
run_case 'tenant watch registry and file_sd: watch_test.sh passes (targets, tenant id validation, file_sd, deprovision removal)' env -u TENANT_STATE_DIR -u TENANT_WATCH_DIR bash "$HERE/watch_test.sh"

if (( failures != 0 || cases == 0 )); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"
    exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
