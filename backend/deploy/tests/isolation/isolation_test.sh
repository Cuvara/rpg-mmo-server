#!/usr/bin/env bash
# Offline contract tests for isolation-check.sh. Needs no docker: a shim stands in
# for it and the run fails if anything calls it. All mutable state lives under mktemp.
# Run from the repository root: bash backend/deploy/tests/isolation/isolation_test.sh
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
CHECK=$HERE/isolation-check.sh
FIX=$HERE/fixtures
PROVISION=$DEPLOY/tenant/provision-tenant.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export TENANT_STATE_DIR=$WORK/state TENANT_PREFLIGHT=skip TENANT_VOLUME_CHECK=skip TENANT_PORT_CHECK=skip
export TENANT_ENVIRONMENTS_TSV=$WORK/environments.tsv
export TENANT_ENV_EXAMPLE=$WORK/env.example TENANT_DEPLOY_ROOT=$WORK/deploy
export DOCKER_SHIM_LOG=$WORK/docker.log
export TENANT_DOCKER_WORK=$WORK
: > "$DOCKER_SHIM_LOG"
mkdir "$WORK/bin" || exit 1
# Provisioning renders the candidate compose config for its port preflight.
# Every other Docker call is recorded and fails; isolation-check stays offline.
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
case " $* " in
    *" config --environment "*) echo BIND_INTERNAL=127.0.0.1; exit 0 ;;
    *" config --format json "*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}'; exit 0 ;;
esac
printf '%s\n' "$*" >> "$DOCKER_SHIM_LOG"
exit 99
SHIM
chmod +x "$WORK/bin/docker" || exit 1
# Provisioning creates TLS keys as the container user.  Keep the ownership
# contract offline by recording chown/sudo requests instead of consulting the
# host sudo policy or changing fixture ownership.
export TENANT_TEST_REAL_ID TENANT_TEST_REAL_CHMOD
TENANT_TEST_REAL_ID=${TENANT_TEST_REAL_ID:-$(command -v id)}
TENANT_TEST_REAL_CHMOD=${TENANT_TEST_REAL_CHMOD:-$(command -v chmod)}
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
cat > "$WORK/bin/sudo" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/sudo.log"
[[ ${TENANT_TEST_SUDO_DENY:-0} != 1 && ${1:-} == -n ]] || exit 1
shift
# `sudo -n -l <command>` is provision's permission probe; it never runs it.
if [[ ${1:-} == -l ]]; then exit 0; fi
exec "$@"
SHIM
cat > "$WORK/bin/chmod" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/chmod.log"
exec "$TENANT_TEST_REAL_CHMOD" "$@"
SHIM
chmod +x "$WORK/bin/id" "$WORK/bin/chown" "$WORK/bin/sudo" "$WORK/bin/chmod" || exit 1
# provision-tenant.sh --apply needs `openssl rand -hex 32`; shim it only if missing.
if ! command -v openssl > /dev/null 2>&1; then
    cat > "$WORK/bin/openssl" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == rand && ${2:-} == -hex ]] || exit 1
od -An -N"${3:-32}" -tx1 /dev/urandom | tr -d ' \n'
printf '\n'
SHIM
    chmod +x "$WORK/bin/openssl" || exit 1
fi
export PATH=$WORK/bin:$PATH
cp "$DEPLOY/.env.example" "$TENANT_ENV_EXAMPLE" || exit 1
cp "$DEPLOY/environments.tsv" "$TENANT_ENVIRONMENTS_TSV" || exit 1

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

ALPHA=$TENANT_STATE_DIR/env/alpha.env
BRAVO=$TENANT_STATE_DIR/env/bravo.env
# check <expected-exit> <args...>: run the check, keep stdout in out and stderr in err.
check() {
    local expected=$1 actual
    shift
    bash "$CHECK" "$@" > "$WORK/out" 2> "$WORK/err"
    actual=$?
    [[ $actual == "$expected" ]] || {
        printf '    expected exit %s, got %s\n' "$expected" "$actual"
        sed 's/^/    | /' "$WORK/out" "$WORK/err" | head -20
        return 1
    }
}
has() { grep -Fq -- "$1" "$WORK/out"; }
has_line() { grep -Fxq -- "$1" "$WORK/out"; }
has_err() { grep -Fq -- "$1" "$WORK/err"; }
val() { awk -v key="$2=" 'index($0, key) == 1 {value=substr($0, length(key)+1); sub(/\r$/, "", value)} END {print value}' "$1"; }
# set_kv <file> <KEY> <value>: replace every active assignment, or append one.
set_kv() {
    local file=$1 key=$2 value=$3
    if grep -q "^$key=" "$file"; then
        awk -v key="$key" -v value="$value" 'index($0, key "=") == 1 {print key "=" value; next} {print}' "$file" > "$file.tmp" && mv "$file.tmp" "$file"
    else
        printf '%s=%s\n' "$key" "$value" >> "$file"
    fi
}
# b_copy <name>: a private copy of bravo's env to damage.
b_copy() { cp "$BRAVO" "$WORK/$1.env" && printf '%s' "$WORK/$1.env"; }
have_json_tool() {
    command -v jq > /dev/null 2>&1 || { command -v python3 > /dev/null 2>&1 && python3 -I -c 'import json' > /dev/null 2>&1; }
}
passes_listed() {
    local c
    for c in project prefix ports db credentials redis tls networks-volumes host-namespaces bind-mounts; do has_line "PASS $c" || { printf '    missing PASS %s\n' "$c"; return 1; }; done
}
no_fail() { ! grep -q '^FAIL' "$WORK/out"; }

# ------------------------------------------------------------------ real tenants
# "Real dry-run tenants": a plain dry run of provision-tenant.sh writes no env file and
# prints <random> placeholders for every secret, which the credentials check rejects. So
# the tenants are provisioned with --apply into a mktemp state dir (TENANT_STATE_DIR);
# that makes no docker call and touches nothing outside $WORK.
provision() {
    local tenant=$1
    shift
    bash "$PROVISION" "$tenant" --apply "$@" > "$WORK/prov-$tenant.out" 2> "$WORK/prov-$tenant.err" && [[ -f $TENANT_STATE_DIR/env/$tenant.env ]]
}
# The warning count is pinned on purpose: it equals the read-only host binds
# (:ro) in docker-compose.yml today. A new host bind changes it and breaks this test, so
# every new bind is looked at by a person and then re-pinned here (drift detection).
real_pair_passes() {
    local a_tls b_tls
    a_tls=$(val "$ALPHA" TLS_DIR) b_tls=$(val "$BRAVO" TLS_DIR)
    [[ -n $a_tls && -n $b_tls && $a_tls != "$b_tls" &&
        -s $a_tls/tls.crt && -s $a_tls/tls.key && -s $b_tls/tls.crt && -s $b_tls/tls.key ]] || return 1
    check 0 "$ALPHA" "$BRAVO" && passes_listed && no_fail && has_line 'RESULT: PASS (0 failures, 0 known-gap warnings)' || return 1
}
real_plaintext_passes() {
    provision plain --no-tls || return 1
    [[ -z $(val "$TENANT_STATE_DIR/env/plain.env" TLS_DIR) && ! -e $TENANT_STATE_DIR/tls/plain ]] || return 1
    check 0 "$ALPHA" "$TENANT_STATE_DIR/env/plain.env" && passes_listed && no_fail
}
real_pair_swapped() { check 0 "$BRAVO" "$ALPHA" && passes_listed && no_fail; }
real_pair_warns() {
    check 0 "$ALPHA" "$BRAVO" || return 1
    local b
    # ./modules is mounted :ro, a repo-relative read-only bind, so it is not a gap.
    ! has 'WARN known-gap ./modules ' || { printf '    unexpected WARN for ./modules
'; return 1; }
    # Host exporters, socket proxy and watcher are in inactive host profiles.
    ! has 'read-only host bind in service'
}
same_file_twice() {
    check 1 "$ALPHA" "$ALPHA" &&
        has 'FAIL project: A.COMPOSE_PROJECT_NAME == B.COMPOSE_PROJECT_NAME' &&
        has 'FAIL prefix: A.COMPOSE_NAME_PREFIX == B.COMPOSE_NAME_PREFIX' &&
        has 'FAIL credentials: A.JWT_SECRET == B.JWT_SECRET'
}

# --------------------------------------------------------------------- fixtures
fixture_pair_passes() { check 0 "$FIX/ok-a.env" "$FIX/ok-b.env" && passes_listed && no_fail; }
fixture_pair_clashes() {
    check 1 "$FIX/clash-a.env" "$FIX/clash-b.env" || return 1
    local line
    for line in \
        'FAIL project: A.COMPOSE_PROJECT_NAME == B.COMPOSE_PROJECT_NAME' \
        'FAIL prefix: A.COMPOSE_NAME_PREFIX == B.COMPOSE_NAME_PREFIX' \
        'FAIL prefix: container name fxt-shared-redis is used by A and B' \
        'FAIL ports: A.REDIS_PORT == B.REDIS_PORT (port 21206)' \
        'FAIL ports: A.POSTGRES_PORT == B.POSTGRES_PORT (port 21204)' \
        'FAIL db: A.POSTGRES_PORT == B.POSTGRES_PORT' \
        'FAIL redis: A.REDIS_PASSWORD == B.REDIS_PASSWORD' \
        'FAIL credentials: A.REDIS_PASSWORD == B.REDIS_PASSWORD'; do
        has "$line" || { printf '    missing: %s\n' "$line"; return 1; }
    done
}

# ------------------------------------------------------- one clash per category
single_clash() { # <mutation> <expected FAIL text> -- the other categories must still PASS
    local mutation=$1 expect=$2 other=$3 b
    b=$(b_copy "single-$mutation") || return 1
    case $mutation in
        port) set_kv "$b" REDIS_PORT "$(val "$ALPHA" REDIS_PORT)" ;;
        portcross) set_kv "$b" GRAFANA_PORT "$(val "$ALPHA" LOKI_PORT)" ;;
        publicaddr) set_kv "$b" GAMESERVER_PUBLIC_ADDR ":$(val "$ALPHA" GATEWAY_CONTAINER_PORT)" ;;
        portdup) set_kv "$b" LOKI_PORT "$(val "$b" GRAFANA_PORT)" ;;
        portmissing) sed -i '/^LOKI_PORT=/d' "$b" ;;
        project) set_kv "$b" COMPOSE_PROJECT_NAME "$(val "$ALPHA" COMPOSE_PROJECT_NAME)" ;;
        prefix) set_kv "$b" COMPOSE_NAME_PREFIX "$(val "$ALPHA" COMPOSE_NAME_PREFIX)" ;;
        secret) set_kv "$b" JWT_SECRET "$(val "$ALPHA" JWT_SECRET)" ;;
        minio) set_kv "$b" MINIO_ROOT_PASSWORD "$(val "$ALPHA" MINIO_ROOT_PASSWORD)" ;;
        redispw) set_kv "$b" REDIS_PASSWORD '' ;;
        placeholder) set_kv "$b" JWT_SECRET '<random>' ;;
        dbport) set_kv "$b" POSTGRES_PORT "$(val "$ALPHA" POSTGRES_PORT)" ;;
        dburl) set_kv "$b" GAME_DB_URL 'postgres://gamestate:x@localhost:'"$(val "$ALPHA" POSTGRES_GAME_PORT)"'/gamestate' ;;
    esac
    check 1 "$ALPHA" "$b" || return 1
    has "$expect" || { printf '    missing: %s\n' "$expect"; return 1; }
    # The clash must be reported in its own category and leave the others alone.
    [[ -z $other ]] || has_line "PASS $other" || { printf '    category %s should still PASS\n' "$other"; return 1; }
}
secret_not_printed() {
    local b key
    b=$(b_copy leak) || return 1
    for key in POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY MINIO_ROOT_PASSWORD; do
        set_kv "$b" "$key" "$(val "$ALPHA" "$key")"
    done
    check 1 "$ALPHA" "$b" || return 1
    has 'FAIL credentials: A.JWT_SECRET == B.JWT_SECRET' || return 1
    for key in POSTGRES_PASSWORD REDIS_PASSWORD JWT_SECRET TRANSPORT_KEY MINIO_ROOT_PASSWORD; do
        if grep -Fq -- "$(val "$ALPHA" "$key")" "$WORK/out" "$WORK/err"; then printf '    secret value of %s was printed\n' "$key"; return 1; fi
    done
    # Fixture pair too: values are readable strings, so a leak is easy to grep for.
    check 1 "$FIX/clash-a.env" "$FIX/clash-b.env" || return 1
    for key in JWT_SECRET POSTGRES_PASSWORD; do
        if grep -Fq -- "$(val "$FIX/clash-a.env" "$key")" "$WORK/out" "$WORK/err"; then printf '    fixture secret %s was printed\n' "$key"; return 1; fi
    done
    if grep -Fq -- 'fixture-shared-redis-password-9d2a' "$WORK/out" "$WORK/err"; then printf '    shared fixture Redis password was printed\n'; return 1; fi
}
db_same_name_info() {
    local a b
    a=$WORK/dbname-a.env b=$(b_copy dbname-b) || return 1
    cp "$ALPHA" "$a"
    set_kv "$a" POSTGRES_DB shared_meta; set_kv "$b" POSTGRES_DB shared_meta
    check 0 "$a" "$b" || return 1
    has 'INFO db: POSTGRES_DB has the same name in A and B, in distinct instances' && has_line 'PASS db'
}
last_assignment_wins() {
    local b
    b=$(b_copy last) || return 1
    printf 'REDIS_PORT=%s\n' "$(val "$ALPHA" REDIS_PORT)" >> "$b"
    check 1 "$ALPHA" "$b" && has 'FAIL ports: A.REDIS_PORT == B.REDIS_PORT'
}
commented_line_ignored() {
    local b
    b=$(b_copy commented) || return 1
    printf '# REDIS_PORT=%s\n   # JWT_SECRET=%s\n' "$(val "$ALPHA" REDIS_PORT)" "$(val "$ALPHA" JWT_SECRET)" >> "$b"
    check 0 "$ALPHA" "$b" && no_fail
}
crlf_env_parsed() {
    local b
    b=$(b_copy crlf) || return 1
    sed -i 's/$/\r/' "$b"
    check 0 "$ALPHA" "$b" && no_fail
}
quoted_value_parsed() {
    local b
    b=$(b_copy quoted) || return 1
    set_kv "$b" REDIS_PORT "\"$(val "$ALPHA" REDIS_PORT)\""
    check 1 "$ALPHA" "$b" && has 'FAIL ports: A.REDIS_PORT == B.REDIS_PORT'
}
env_never_sourced() {
    local b
    b=$(b_copy sourced) || return 1
    printf 'EVIL=$(touch %s/pwned)\nEVIL2=`touch %s/pwned2`\n; touch %s/pwned3\nREDIS_HINT=a;touch %s/pwned4\n' "$WORK" "$WORK" "$WORK" "$WORK" >> "$b"
    check 0 "$ALPHA" "$b" || return 1
    [[ ! -e $WORK/pwned && ! -e $WORK/pwned2 && ! -e $WORK/pwned3 && ! -e $WORK/pwned4 ]]
}

# -------------------------------------------------------------------------- TLS
tls_pair() { # case name; all certificate content below is public fixture text
    a=$WORK/tls-$1-a.env b=$WORK/tls-$1-b.env
    cp "$FIX/ok-a.env" "$a" && cp "$FIX/ok-b.env" "$b" || return 1
    da=$WORK/tls-$1/a db=$WORK/tls-$1/b
    mkdir -p "$da" "$db" || return 1
    set_kv "$a" TLS_DIR "$da"
    set_kv "$b" TLS_DIR "$db"
    # These are paths INSIDE containers and intentionally match across tenants.
    local f k v
    for f in "$a" "$b"; do
        for k in GATEWAY_TLS_CERT GATEWAY_TLS_KEY NAKAMA_TLS_CERT NAKAMA_TLS_KEY NAKAMA_TLS_PIN NAKAMA_URL; do
            case $k in
                GATEWAY_TLS_CERT) v=/etc/gateway/tls/tls.crt ;;
                GATEWAY_TLS_KEY) v=/etc/gateway/tls/tls.key ;;
                NAKAMA_TLS_CERT|NAKAMA_TLS_PIN) v=/nakama/tls/tls.crt ;;
                NAKAMA_TLS_KEY) v=/nakama/tls/tls.key ;;
                NAKAMA_URL) v=https://nakama:7350 ;;
            esac
            set_kv "$f" "$k" "$v"
        done
    done
}
tls_env_case() {
    local variant=$1 a b da db expected=0
    tls_pair "$variant" || return 1
    case $variant in
        distinct)
            printf 'public certificate A\n' > "$da/tls.crt"
            printf 'public certificate B\n' > "$db/tls.crt" ;;
        shared) set_kv "$b" TLS_DIR "$da"; expected=1 ;;
        normalised) set_kv "$b" TLS_DIR "$da/../a//."; expected=1 ;;
        plaintext)
            local k
            for k in TLS_DIR GATEWAY_TLS_CERT GATEWAY_TLS_KEY NAKAMA_TLS_CERT NAKAMA_TLS_KEY NAKAMA_TLS_PIN; do
                set_kv "$b" "$k" ''
            done
            set_kv "$b" NAKAMA_URL http://nakama:7350 ;;
        symlink)
            ln -s "$da" "$WORK/tls-$variant/alias" || return 1
            set_kv "$b" TLS_DIR "$WORK/tls-$variant/alias"; expected=1 ;;
        cert-symlink|cert-hardlink|cert-copy)
            printf 'public shared certificate fixture\n' > "$da/tls.crt"
            case $variant in
                cert-symlink) ln -s "$da/tls.crt" "$db/tls.crt" ;;
                cert-hardlink) ln "$da/tls.crt" "$db/tls.crt" ;;
                cert-copy) cp "$da/tls.crt" "$db/tls.crt" ;;
            esac || return 1
            expected=1 ;;
    esac
    check "$expected" "$a" "$b" || return 1
    if [[ $expected == 1 ]]; then
        has 'FAIL tls: A.TLS_DIR == B.TLS_DIR' &&
            ! has 'public shared certificate fixture' &&
            ! has 'FAIL credentials:'
    else
        has_line 'PASS tls' && no_fail
    fi
}
tls_config_case() { # tool variant
    local tool=$1 variant=$2 a b da db sa sb target expected=0
    if [[ $tool == auto ]]; then
        have_json_tool || { echo '    SKIP: no jq or python3'; return 0; }
    elif ! command -v "$tool" > /dev/null 2>&1; then
        printf '    SKIP: no %s\n' "$tool"; return 0
    fi
    tls_pair "config-$tool-$variant" || return 1
    # No TLS env hints: resolved mounts alone must be enough to find the clash.
    set_kv "$a" TLS_DIR ''; set_kv "$b" TLS_DIR ''
    sa=$da sb=$db target=/nakama/tls
    case $variant in
        shared) sb=$da/../a//.; expected=1 ;;
        certificate)
            printf 'public mount certificate fixture\n' > "$da/tls.crt"
            ln -s "$da/tls.crt" "$db/tls.crt" || return 1
            sa=$da/tls.crt sb=$db/tls.crt target=/nakama/tls/tls.crt; expected=1 ;;
    esac
    printf '{"name":"tls-a","services":{"app":{"volumes":[{"type":"bind","source":"%s","target":"%s","read_only":true}]}}}\n' "$sa" "$target" > "$WORK/tls-cfg-a.json"
    printf '{"name":"tls-b","services":{"app":{"volumes":[{"type":"bind","source":"%s","target":"%s","read_only":true}]}}}\n' "$sb" "$target" > "$WORK/tls-cfg-b.json"
    ISOLATION_JSON_TOOL=$tool check "$expected" "$a" "$b" --compose-config "$WORK/tls-cfg-a.json" "$WORK/tls-cfg-b.json" || return 1
    if [[ $expected == 1 ]]; then
        has 'FAIL compose-config: A.TLS_mount == B.TLS_mount'
    else
        has_line 'PASS compose-config' && no_fail
    fi
}

# ---------------------------------------------------------------- compose files
compose_clean() {
    check 0 "$ALPHA" "$BRAVO" --compose-file "$FIX/compose-clean.yml" && no_fail &&
        has 'WARN known-gap ./data ' && has 'WARN known-gap /var/run/docker.sock ' &&
        ! has 'WARN known-gap ./config/app.yaml' && ! has 'WARN known-gap ./db/init.sql'
}
compose_fails() { # <fixture> <expected text>...
    local fixture=$1 line
    shift
    check 1 "$ALPHA" "$BRAVO" --compose-file "$FIX/$fixture" || return 1
    for line in "$@"; do has "$line" || { printf '    missing: %s\n' "$line"; return 1; }; done
}
real_compose_unchanged_binds() {
    # Only the realtime services are part of a tenant's executed stack.
    check 0 "$ALPHA" "$BRAVO" --compose-file "$DEPLOY/docker-compose.yml" && no_fail && has_line 'RESULT: PASS (0 failures, 0 known-gap warnings)'
}
profile_scope() {
    local f=$WORK/profiles.yml
    printf 'services:\n  watcher:\n    network_mode: host\n    volumes:\n      - /host:/data\n    profiles: ["tenant-watch"]\n  app:\n    profiles:\n      - storage\n      - realtime\n    network_mode: host\n' > "$f"
    check 1 "$ALPHA" "$BRAVO" --compose-file "$f" &&
        has 'FAIL host-namespaces: service app sets network_mode: host' &&
        ! has 'service watcher' && ! has '/host is a writable host bind'
}

# --------------------------------------------------------------- compose config
config_ok() {
    have_json_tool || { echo '    SKIP: no jq or python3'; return 0; }
    check 0 "$FIX/ok-a.env" "$FIX/ok-b.env" --compose-config "$FIX/config-a.json" "$FIX/config-b.json" && has_line 'PASS compose-config'
}
config_clash() {
    have_json_tool || { echo '    SKIP: no jq or python3'; return 0; }
    check 1 "$FIX/ok-a.env" "$FIX/ok-b.env" --compose-config "$FIX/config-a.json" "$FIX/config-clash-b.json" || return 1
    local line
    for line in \
        "FAIL compose-config: project name 'fx-a' is used by A and B" \
        "FAIL compose-config: container name 'fxt-a-app' is used by A and B" \
        "FAIL compose-config: network 'fx-a_backend' is used by A and B" \
        "FAIL compose-config: volume 'fx-a_app-data' is used by A and B" \
        "FAIL compose-config: writable bind source '/opt/fx/a/modules' is used by A and B" \
        'FAIL compose-config: B: service app sets network_mode: host' \
        'FAIL compose-config: B: service app sets pid: host'; do
        has "$line" || { printf '    missing: %s\n' "$line"; return 1; }
    done
    # A read-only bind of the same host path in both projects is not a clash.
    ! has "bind source '/opt/fx/a/db'"
}
config_python_path() {
    command -v python3 > /dev/null 2>&1 && python3 -I -c 'import json' > /dev/null 2>&1 || { echo '    SKIP: no python3'; return 0; }
    ISOLATION_JSON_TOOL=python3 check 0 "$FIX/ok-a.env" "$FIX/ok-b.env" --compose-config "$FIX/config-a.json" "$FIX/config-b.json" || return 1
    ISOLATION_JSON_TOOL=python3 check 1 "$FIX/ok-a.env" "$FIX/ok-b.env" --compose-config "$FIX/config-a.json" "$FIX/config-clash-b.json" &&
        has "FAIL compose-config: writable bind source '/opt/fx/a/modules' is used by A and B" &&
        has 'FAIL compose-config: B: service app sets pid: host'
}
config_jq_path() {
    command -v jq > /dev/null 2>&1 || { echo '    SKIP: no jq'; return 0; }
    ISOLATION_JSON_TOOL=jq check 1 "$FIX/ok-a.env" "$FIX/ok-b.env" --compose-config "$FIX/config-a.json" "$FIX/config-clash-b.json" &&
        has "FAIL compose-config: network 'fx-a_backend' is used by A and B"
}
config_no_tool() {
    ISOLATION_JSON_TOOL=none check 0 "$FIX/ok-a.env" "$FIX/ok-b.env" --compose-config "$FIX/config-a.json" "$FIX/config-clash-b.json" &&
        has_line 'SKIP compose-config: no json tool'
}
config_bad_json() {
    have_json_tool || { echo '    SKIP: no jq or python3'; return 0; }
    printf '{ not json' > "$WORK/bad.json"
    check 1 "$FIX/ok-a.env" "$FIX/ok-b.env" --compose-config "$WORK/bad.json" "$FIX/config-b.json" && has 'FAIL compose-config: cannot parse'
}

# ----------------------------------------------------------------------- usage
usage_error() { # <args...>: exit 2, a message on stderr, nothing on stdout
    check 2 "$@" && [[ -s $WORK/err && ! -s $WORK/out ]]
}
help_exits_zero() { check 0 --help && has 'Usage: isolation-check.sh'; }
shell_syntax() {
    local f
    for f in "$CHECK" "$HERE/isolation_test.sh" "$HERE"/noisy-neighbour.sh "$HERE"/noisy_neighbour_test.sh; do
        [[ -f $f ]] || continue
        bash -n "$f" || { printf '    syntax error: %s\n' "$f"; return 1; }
    done
}
docker_never_called() { [[ ! -s $DOCKER_SHIM_LOG ]] || { cat "$DOCKER_SHIM_LOG"; return 1; }; }
check_is_read_only() {
    # The check must not write: run it on a read-only copy of its inputs.
    local dir=$WORK/ro
    mkdir "$dir" && cp "$ALPHA" "$dir/a.env" && cp "$BRAVO" "$dir/b.env" && chmod a-w "$dir/a.env" "$dir/b.env" "$dir" &&
        (cd "$dir" && check 0 a.env b.env) ; local rc=$?
    chmod u+w "$dir" 2> /dev/null
    return $rc
}

run_case 'provision tenant alpha (--apply, temp state dir)' provision alpha
TENANT_TEST_UID=1000 run_case 'provision tenant bravo (--apply, non-root ownership shim, temp state dir)' provision bravo
run_case 'two real provisioned tenants pass every check' real_pair_passes
run_case 'real TLS tenant and provisioned --no-tls tenant pass every check' real_plaintext_passes
run_case 'real pair passes in swapped order' real_pair_swapped
run_case 'real pair: inactive host-profile binds are outside realtime tenant scope' real_pair_warns
run_case 'real docker-compose.yml: no FAIL or known-gap warnings in realtime scope' real_compose_unchanged_binds
run_case 'profiles after dangerous settings and block lists select only realtime services' profile_scope
run_case 'the same tenant against itself clashes on project, prefix and secrets' same_file_twice
run_case 'fixture pair ok-a/ok-b passes' fixture_pair_passes
run_case 'deliberately clashing fixture pair fails and names every clash' fixture_pair_clashes
run_case 'single clash: port (REDIS_PORT)' single_clash port 'FAIL ports: A.REDIS_PORT == B.REDIS_PORT (port' project
run_case 'single clash: port shared across different keys' single_clash portcross 'FAIL ports: A.LOKI_PORT == B.GRAFANA_PORT' project
run_case 'single clash: GAMESERVER_PUBLIC_ADDR port' single_clash publicaddr 'FAIL ports: A.GATEWAY_CONTAINER_PORT == B.GAMESERVER_PUBLIC_ADDR' project
run_case 'single clash: port duplicated inside one tenant' single_clash portdup 'FAIL ports: B.GRAFANA_PORT == B.LOKI_PORT' project
run_case 'single clash: port key missing' single_clash portmissing 'FAIL ports: B.LOKI_PORT missing' project
run_case 'single clash: compose project' single_clash project 'FAIL project: A.COMPOSE_PROJECT_NAME == B.COMPOSE_PROJECT_NAME' prefix
run_case 'single clash: name prefix' single_clash prefix 'FAIL prefix: A.COMPOSE_NAME_PREFIX == B.COMPOSE_NAME_PREFIX' project
run_case 'single clash: JWT secret reused' single_clash secret 'FAIL credentials: A.JWT_SECRET == B.JWT_SECRET' ports
run_case 'single clash: MinIO secret reused' single_clash minio 'FAIL credentials: A.MINIO_ROOT_PASSWORD == B.MINIO_ROOT_PASSWORD' ports
run_case 'single clash: empty Redis password' single_clash redispw 'FAIL redis: B.REDIS_PASSWORD empty or missing' ports
run_case 'single clash: placeholder secret' single_clash placeholder 'FAIL credentials: B.JWT_SECRET is a placeholder' ports
run_case 'single clash: same meta DB instance' single_clash dbport 'FAIL db: A.POSTGRES_PORT == B.POSTGRES_PORT' project
run_case 'single clash: GAME_DB_URL host port points at the other tenant' single_clash dburl 'FAIL db: A.POSTGRES_GAME_PORT == B.GAME_DB_URL' project
run_case 'same DB name in distinct instances is INFO, not FAIL' db_same_name_info
run_case 'last active assignment wins' last_assignment_wins
run_case 'commented-out lines are ignored' commented_line_ignored
run_case 'CRLF env file is parsed' crlf_env_parsed
run_case 'quoted values are unquoted before comparing' quoted_value_parsed
run_case 'env files are never sourced as shell code' env_never_sourced
run_case 'no secret value appears in the output of a failing run' secret_not_printed
run_case 'TLS: distinct directories and certificates pass; container paths may match' tls_env_case distinct
run_case 'TLS: shared directory fails' tls_env_case shared
run_case 'TLS: normalised directory alias fails' tls_env_case normalised
run_case 'TLS: one TLS and one plaintext tenant pass' tls_env_case plaintext
run_case 'TLS: directory symlink alias fails' tls_env_case symlink
run_case 'TLS: shared certificate symlink fails' tls_env_case cert-symlink
run_case 'TLS: shared certificate hardlink fails' tls_env_case cert-hardlink
run_case 'TLS: copied public certificate fails without printing its content' tls_env_case cert-copy
run_case '--compose-config TLS: distinct read-only mounts pass' tls_config_case auto distinct
run_case '--compose-config TLS: shared read-only directory fails (jq)' tls_config_case jq shared
run_case '--compose-config TLS: shared read-only directory fails (python3)' tls_config_case python3 shared
run_case '--compose-config TLS: shared read-only certificate file fails' tls_config_case auto certificate
run_case 'compose fixture: clean file passes (comment, tmpfs, ro binds, name with project var)' compose_clean
run_case 'compose fixture: network_mode/pid/ipc host fail' compose_fails compose-host-namespaces.yml \
    'FAIL host-namespaces: service a sets network_mode: host' 'FAIL host-namespaces: service b sets pid: host' 'FAIL host-namespaces: service c sets ipc: host'
run_case 'compose fixture: 4-space indentation is understood' compose_fails compose-indent4.yml \
    'FAIL host-namespaces: service a sets network_mode: host' 'FAIL bind-mounts: /srv/shared is a writable host bind'
run_case 'compose fixture: named external network fails' compose_fails compose-external-network.yml \
    'FAIL networks-volumes: network shared-net' 'FAIL networks-volumes: network fixed-net' 'FAIL networks-volumes: network inline-net'
run_case 'compose fixture: named and external volumes fail' compose_fails compose-named-volume.yml \
    'FAIL networks-volumes: volume fixed-data' 'FAIL networks-volumes: volume ext-data'
run_case 'compose fixture: writable bind fails (short and long syntax)' compose_fails compose-writable-bind.yml \
    'FAIL bind-mounts: /srv/shared-data is a writable host bind' 'FAIL bind-mounts: ~/cache is a writable host bind' 'FAIL bind-mounts: /srv/long-form is a writable host bind'
run_case 'compose fixture: container_name without the prefix fails' compose_fails compose-literal-name.yml \
    "FAIL prefix: container_name 'shared-literal-name' does not use COMPOSE_NAME_PREFIX"
run_case '--compose-config: distinct projects pass' config_ok
run_case '--compose-config: clashing projects fail and name each clash' config_clash
run_case '--compose-config: jq path' config_jq_path
run_case '--compose-config: python3 path' config_python_path
run_case '--compose-config: no json tool is a SKIP' config_no_tool
run_case '--compose-config: unparsable JSON fails' config_bad_json
run_case 'usage: no arguments exits 2' usage_error
run_case 'usage: one env file exits 2' usage_error "$ALPHA"
run_case 'usage: three env files exit 2' usage_error "$ALPHA" "$BRAVO" "$ALPHA"
run_case 'usage: unknown option exits 2' usage_error "$ALPHA" "$BRAVO" --bogus
run_case 'usage: missing env file exits 2' usage_error "$ALPHA" "$WORK/does-not-exist.env"
run_case 'usage: --compose-config with one file exits 2' usage_error "$ALPHA" "$BRAVO" --compose-config "$FIX/config-a.json"
run_case 'usage: --compose-config with a missing file exits 2' usage_error "$ALPHA" "$BRAVO" --compose-config "$FIX/config-a.json" "$WORK/nope.json"
run_case 'usage: --compose-file without a value exits 2' usage_error "$ALPHA" "$BRAVO" --compose-file
run_case 'usage: unreadable compose file exits 2' usage_error "$ALPHA" "$BRAVO" --compose-file "$WORK/nope.yml"
run_case '--help exits 0' help_exits_zero
run_case 'the check works on read-only inputs' check_is_read_only
run_case 'bash -n on every script in this directory' shell_syntax
run_case 'no Docker operations beyond candidate config rendering' docker_never_called

# The noisy-neighbour harness has its own offline test; fold its result in.
if [[ -f $HERE/noisy_neighbour_test.sh ]]; then
    cases=$((cases+1))
    if bash "$HERE/noisy_neighbour_test.sh"; then
        printf '%02d PASS noisy_neighbour_test.sh\n' "$cases"
    else
        printf '%02d FAIL noisy_neighbour_test.sh\n' "$cases"
        failures=$((failures+1))
    fi
fi

printf '%d cases, %d passed, %d failed\n' "$cases" "$((cases-failures))" "$failures"
(( failures == 0 ))
