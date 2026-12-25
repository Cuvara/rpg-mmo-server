#!/usr/bin/env bash
# Offline encrypted-tenant contracts. No Docker daemon or operator identity used.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
# shellcheck source=fake-age.sh
source "$HERE/fake-age.sh"
tenant_test_secrets_setup "$WORK" || exit 1
export SECRETS_FX_WORK=$WORK
mkdir -p "$WORK/bin" "$WORK/deploy/tenant" "$WORK/deploy/tls" || exit 1
cp "$DEPLOY/tenant/"{lib.sh,secrets.sh,tenant.sh,provision-tenant.sh,deprovision-tenant.sh,secrets-migrate.sh} "$WORK/deploy/tenant/" || exit 1
cp "$DEPLOY/"{.env.example,environments.tsv,Makefile,internal-ports.sh,docker-compose.yml,docker-compose.tls.yml} "$WORK/deploy/" || exit 1
cp "$DEPLOY/tls/make-self-signed.sh" "$WORK/deploy/tls/" || exit 1
cp "$DEPLOY/tenant/"{compose.runtime-tls.yml,compose.runtime-secrets.yml,compose.logs.yml,tenant-secret-entrypoint.sh} "$WORK/deploy/tenant/" || exit 1
SECRETS_REAL_DOCKER=''
# The aggregate tenant suite contributes a Docker shim to PATH. Select a CLI
# that actually reports a Compose version, rather than mistaking that shim's
# successful no-op for a real config renderer.
while IFS= read -r candidate; do
    if [[ $("$candidate" compose version --short 2>/dev/null) =~ ^v?[0-9]+\.[0-9]+ ]]; then
        SECRETS_REAL_DOCKER=$candidate
        break
    fi
done < <(type -ap docker)
TENANT=$WORK/deploy/tenant/tenant.sh
export TENANT_PREFLIGHT=skip TENANT_VOLUME_CHECK=skip TENANT_PORT_CHECK=skip TENANT_PLUGIN_CHECK=skip TENANT_LOCK_TIMEOUT=0
unset TENANT_ENV_EXAMPLE TENANT_ENVIRONMENTS_TSV TENANT_TLS
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
case ${1:-} in
    volume) exit 0 ;;
    # SECRETS_FX_MOUNT: one project container bind-mounts that path (the legacy
    # runtime root cases). Only the runtime mount probes ask for .ID and .Source.
    ps) [[ -z ${SECRETS_FX_MOUNT:-} || " $* " != *'{{.ID}}'* ]] || echo fixture-mounted
        exit 0 ;;
    inspect)
        if [[ -n ${SECRETS_FX_MOUNT:-} && " $* " == *'.Source'* ]]; then printf '%s\n' "$SECRETS_FX_MOUNT"; exit 0; fi
        echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]' ;;
    compose)
        [[ ! -v JWT_SECRET && ! -v REDIS_PASSWORD && ! -v POSTGRES_PASSWORD ]] || exit 70
        case " $* " in
            *' config --environment '*) echo BIND_INTERNAL=127.0.0.1; exit 0 ;;
            *' config --format json '*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}'; exit 0 ;;
            *' ps --all --quiet '*) echo fixture-container; exit 0 ;;
        esac
        printf '%s\n' "$*" >> "$SECRETS_FX_LOG"
        case " $* " in
            *' up '*|*' create '*|*' run '*|*' restart '*)
                [[ ! -v JWT_SECRET && ! -v REDIS_PASSWORD ]] || exit 71
                [[ -n ${TENANT_RUNTIME_SECRETS_DIR:-} && -s $TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET ]] || exit 72
                value=$(cat "$TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET")
                [[ -z ${SECRETS_EXPECTED_JWT:-} || $value == "$SECRETS_EXPECTED_JWT" ]] || exit 72
                for arg in "$@"; do [[ $arg != *"$value"* ]] || exit 73; done
                if [[ -n ${TLS_DIR:-} ]]; then
                    [[ $TLS_DIR == "$TENANT_RUNTIME_DIR/"*/tls && -s $TLS_DIR/tls.key ]] || exit 74
                fi
                [[ ${SECRETS_FX_COMPOSE_FAIL:-0} != 1 ]] || exit 75 ;;
        esac ;;
    *) exit 99 ;;
esac
SHIM
cat > "$WORK/bin/chown" <<'SHIM'
#!/usr/bin/env bash
# Leave fixture keys readable to the test operator; verify the owner request.
[[ ${1:-} == 65532:65532 || ${1:-} == "$(id -u):$(id -g)" ]] || exit 1
printf '%s\n' "$*" >> "$SECRETS_FX_WORK/chown.log"
[[ ${SECRETS_FX_CHOWN_FAIL:-0} != 1 ]]
SHIM
# `sudo -n -l <command>` is provision's permission probe for the chown it
# runs at start; it lists, never runs, the command.
cat > "$WORK/bin/sudo" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == -n ]] || exit 1
shift
if [[ ${1:-} == -l ]]; then exit 0; fi
exec "$@"
SHIM
# Resolve the real binaries with `command -p` so a shim a calling harness (for
# example tenant_test.sh's fake-root `id` and `stat`) left on PATH is never
# taken for the real one: a nested run must behave like a standalone run.
export SECRETS_REAL_STAT SECRETS_REAL_ID
SECRETS_REAL_STAT=$(command -p -v stat)
SECRETS_REAL_ID=$(command -p -v id)
# `id -u` reports $SECRETS_FX_UID when a case sets it (a case that needs an
# explicit uid); otherwise the real uid.
cat > "$WORK/bin/id" <<'SHIM'
#!/usr/bin/env bash
if [[ ${1:-} == -u && $# -eq 1 && -n ${SECRETS_FX_UID:-} ]]; then printf '%s\n' "$SECRETS_FX_UID"
else exec "$SECRETS_REAL_ID" "$@"; fi
SHIM
# A non-root uid for the cases that test the owner == effective uid rule.
SECRETS_NONROOT_UID=$("$SECRETS_REAL_ID" -u)
[[ $SECRETS_NONROOT_UID != 0 ]] || SECRETS_NONROOT_UID=65531
# A harness's fake-root `id`, placed behind the shim above on PATH by the
# control case that proves the leak cannot change the result.
mkdir -p "$WORK/leak" || exit 1
cat > "$WORK/leak/id" <<'SHIM'
#!/usr/bin/env bash
if [[ ${1:-} == -u ]]; then printf '0\n'; else exec "$SECRETS_REAL_ID" "$@"; fi
SHIM
chmod +x "$WORK/leak/id" || exit 1
cat > "$WORK/bin/stat" <<'SHIM'
#!/usr/bin/env bash
if [[ ${SECRETS_FX_FOREIGN_IDENTITY:-0} == 1 && ${2:-} == %u && ${!#} == "$TENANT_SECRETS_IDENTITY" ]]; then
    printf '%s\n' "$(( $(id -u) + 1 ))"
elif [[ ${SECRETS_FX_FOREIGN_RUNTIME:-0} == 1 && ${2:-} == %u && ${!#} == "$TENANT_RUNTIME_DIR" ]]; then
    printf '%s\n' "$(( $(id -u) + 1 ))"
elif [[ -n ${SECRETS_FX_FOREIGN_PATH:-} && ${2:-} == %u && ${!#} == "$SECRETS_FX_FOREIGN_PATH" ]]; then
    printf '%s\n' "$(( $(id -u) + 1 ))"
elif [[ -n ${SECRETS_FX_RUNTIME_FILE_OWNER:-} && ${2:-} == %u && -f ${!#} && ! -L ${!#} &&
        ( ${!#} == "$TENANT_RUNTIME_DIR"/*/secrets/* || ${!#} == "$TENANT_RUNTIME_DIR"/*/tls/tls.key ) ]]; then
    # On a host these files belong to the container uid 65532.
    printf '%s\n' "$SECRETS_FX_RUNTIME_FILE_OWNER"
elif [[ ${SECRETS_FX_NOT_TMPFS:-0} == 1 && ${1:-} == -f && ${3:-} == %T ]]; then
    printf 'ext2/ext3\n'
else exec "$SECRETS_REAL_STAT" "$@"; fi
SHIM
export SECRETS_REAL_MV SECRETS_REAL_MKDIR
SECRETS_REAL_MV=$(command -p -v mv)
SECRETS_REAL_MKDIR=$(command -p -v mkdir)
cat > "$WORK/bin/mv" <<'SHIM'
#!/usr/bin/env bash
if [[ ${SECRETS_FX_PUBLISH_FAIL:-0} == 1 && ${!#} == "$TENANT_STATE_DIR/tls/sample" ]]; then exit 81; fi
if [[ ${SECRETS_FX_TLS_KEY_FAIL:-0} == 1 && ${!#} == "$TENANT_RUNTIME_DIR/sample/tls/tls.key" ]]; then exit 81; fi
if [[ -n ${SECRETS_FX_MIGRATE_INTERRUPT:-} && " $* " == *'/.tenant-migrate.'* ]]; then
    [[ $SECRETS_FX_MIGRATE_INTERRUPT != before ]] || exit 82
    "$SECRETS_REAL_MV" "$@" || exit $?
    kill -TERM "$PPID"
    exit 143
fi
exec "$SECRETS_REAL_MV" "$@"
SHIM
cat > "$WORK/bin/mkdir" <<'SHIM'
#!/usr/bin/env bash
if [[ -n ${SECRETS_FX_MUTATION_LOG:-} ]]; then printf '%s\n' "$*" >> "$SECRETS_FX_MUTATION_LOG"; fi
exec "$SECRETS_REAL_MKDIR" "$@"
SHIM
chmod +x "$WORK/bin/"* || exit 1
export PATH=$WORK/bin:$PATH
cases=0 failures=0
run_case() {
    local label=$1
    shift
    cases=$((cases+1))
    if (
        export TENANT_STATE_DIR=$WORK/case-$cases/state TENANT_RUNTIME_DIR=$WORK/case-$cases/runtime
        export TENANT_DEPLOY_ROOT=$WORK/case-$cases/tenants SECRETS_FX_LOG=$WORK/case-$cases/docker.log
        export TENANT_WATCH_DIR=$WORK/case-$cases/watch
        mkdir -p "$WORK/case-$cases"
        "$@"
    ); then printf '%02d PASS %s\n' "$cases" "$label"
    else failures=$((failures+1)); printf '%02d FAIL %s\n' "$cases" "$label"; fi
}
expect_exit() {
    local expected=$1 actual=0
    shift
    "$@" > "$WORK/stdout" 2> "$WORK/stderr" || actual=$?
    [[ $actual == "$expected" ]] || { printf 'Expected exit %s, got %s\n' "$expected" "$actual"; cat "$WORK/stderr"; return 1; }
}
snapshot() {
    [[ -d $TENANT_STATE_DIR ]] || return 0
    find "$TENANT_STATE_DIR" -type f -exec sha256sum {} \; | LC_ALL=C sort
}
decrypt() {
    local -a args=()
    read -r -a args <<< "$TENANT_AGE_CMD"
    "${args[@]}" -d -i "$TENANT_SECRETS_IDENTITY" < "$1"
}
library() {
    # Isolate the library's set -e and EXIT trap from the test harness.
    (source "$WORK/deploy/tenant/lib.sh"; APPLY=1; tenant_setup sample; "$@")
}
encrypt_record() {
    local store=$1 key=$2 value=$3
    # Values are local parameters and process environment, never tool argv.
    (source "$WORK/deploy/tenant/lib.sh"; APPLY=1; tenant_setup sample
        TENANT_SECRETS=(); TENANT_SECRETS[$key]=$value; tenant_secrets_write "$store")
}
legacy() {
    local file=$1 value=$2
    mkdir -p "$(dirname -- "$file")"
    printf 'GATEWAY_CONTAINER_PORT=20000\nJWT_SECRET=%s\nREDIS_PASSWORD=%s\n' "$value" "$value" > "$file"
    chmod 600 "$file"
}
no_plain_value() {
    local value=$1
    ! grep -rFq -- "$value" "$TENANT_STATE_DIR" "$WORK/deploy" "$WORK/stdout" "$WORK/stderr" 2>/dev/null
}
scan_positive_control() {
    local value=$1 planted=$TENANT_STATE_DIR/planted
    mkdir -p "$TENANT_STATE_DIR"
    printf '%s' "$value" > "$planted"
    if no_plain_value "$value"; then rm -f "$planted"; return 1; fi
    rm -f "$planted"
    no_plain_value "$value"
}
dry_migrate() {
    local value before
    value=$(openssl rand -hex 32)
    legacy "$TENANT_STATE_DIR/env/sample.env" "$value"
    before=$(snapshot)
    expect_exit 0 bash "$TENANT" secrets-migrate sample || return 1
    [[ $(snapshot) == "$before" && ! -e $TENANT_STATE_DIR/secrets && ! -e $TENANT_STATE_DIR/.lock ]] &&
        grep -Fq JWT_SECRET "$WORK/stdout" && ! grep -Fq "$value" "$WORK/stdout" "$WORK/stderr"
}
apply_migrate() {
    local value before
    value=$(openssl rand -hex 32)
    legacy "$TENANT_STATE_DIR/env/sample.env" "$value"
    expect_exit 0 bash "$TENANT" secrets-migrate sample --apply || return 1
    [[ $(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") == *"JWT_SECRET=$value"* ]] || return 1
    grep -Fxq '# JWT_SECRET: encrypted in state/secrets/sample.env.age' "$TENANT_STATE_DIR/env/sample.env" || return 1
    no_plain_value "$value" && scan_positive_control "$value" || return 1
    before=$(snapshot)
    expect_exit 0 bash "$TENANT" secrets-migrate sample --apply && [[ $(snapshot) == "$before" ]] && grep -Fq 'already migrated' "$WORK/stdout"
}
conflicting_store() {
    local old fresh before
    old=$(openssl rand -hex 32); fresh=$(openssl rand -hex 32)
    legacy "$TENANT_STATE_DIR/env/sample.env" "$old"
    encrypt_record "$TENANT_STATE_DIR/secrets/sample.env.age" JWT_SECRET "$fresh" || return 1
    before=$(snapshot)
    expect_exit 1 bash "$TENANT" secrets-migrate sample --apply && [[ $(snapshot) == "$before" ]] && grep -Fq 'conflict' "$WORK/stderr"
}
matching_store() {
    local value
    value=$(openssl rand -hex 32)
    legacy "$TENANT_STATE_DIR/env/sample.env" "$value"
    encrypt_record "$TENANT_STATE_DIR/secrets/sample.env.age" JWT_SECRET "$value" || return 1
    expect_exit 0 bash "$TENANT" secrets-migrate sample --apply && no_plain_value "$value"
}
retired_all() {
    local value
    value=$(openssl rand -hex 32)
    legacy "$TENANT_STATE_DIR/env/sample.env" "$value"
    legacy "$TENANT_STATE_DIR/retired/older.env" "$value"
    expect_exit 0 bash "$TENANT" secrets-migrate --all --apply || return 1
    [[ -f $TENANT_STATE_DIR/secrets/sample.env.age && -f $TENANT_STATE_DIR/retired/older.secrets.age ]] &&
        grep -Fq 'state/retired/older.secrets.age' "$TENANT_STATE_DIR/retired/older.env" && no_plain_value "$value"
}
migrate_tls() {
    local retired=${1:-0} tls env id=sample key before
    tls=$TENANT_STATE_DIR/tls/$id; env=$TENANT_STATE_DIR/env/$id.env
    if [[ $retired == 1 ]]; then tls=$TENANT_STATE_DIR/retired/$id.tls; env=$TENANT_STATE_DIR/retired/$id.env; fi
    mkdir -p "$tls" "$(dirname -- "$env")"
    printf 'GATEWAY_CONTAINER_PORT=20000\n' > "$env"
    key=$(openssl rand -hex 64)
    printf '%s\n' "$key" > "$tls/tls.key"
    chmod 400 "$tls/tls.key"
    printf 'public-certificate\n' > "$tls/tls.crt"
    before=$(snapshot)
    expect_exit 0 bash "$TENANT" secrets-migrate sample || return 1
    [[ $(snapshot) == "$before" ]] || return 1
    expect_exit 0 bash "$TENANT" secrets-migrate sample --apply || return 1
    [[ ! -e $tls/tls.key && -f $tls/tls.key.age && $(decrypt "$tls/tls.key.age") == "$key" ]] && no_plain_value "$key"
}
duplicate_conflict() {
    local value before
    value=$(openssl rand -hex 32)
    legacy "$TENANT_STATE_DIR/env/sample.env" "$value"
    printf 'JWT_SECRET=different\n' >> "$TENANT_STATE_DIR/env/sample.env"
    before=$(snapshot)
    expect_exit 1 bash "$TENANT" secrets-migrate sample --apply && [[ $(snapshot) == "$before" ]] && grep -Fq 'Conflicting duplicate' "$WORK/stderr"
}
provision_encrypted() {
    local key value payload
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    payload=$(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") || return 1
    [[ ! -e $TENANT_STATE_DIR/tls/sample/tls.key && -s $TENANT_STATE_DIR/tls/sample/tls.key.age ]] || return 1
    [[ $(stat -c %a "$TENANT_STATE_DIR/secrets/sample.env.age") == 600 ]] || return 1
    while IFS='=' read -r key value; do
        [[ -n $value ]] || return 1
        no_plain_value "$value" || return 1
    done <<< "$payload"
    value=$(decrypt "$TENANT_STATE_DIR/tls/sample/tls.key.age" | sed -n '2p')
    [[ -n $value ]] && no_plain_value "$value" && scan_positive_control "$value"
}
runtime_lifecycle() {
    local value
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    value=$(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age" | sed -n 's/^JWT_SECRET=//p')
    SECRETS_EXPECTED_JWT=$value expect_exit 0 bash "$TENANT" start sample --apply || return 1
    [[ -s $TENANT_RUNTIME_DIR/sample/tls/tls.key ]] &&
        [[ $(stat -c %a "$TENANT_RUNTIME_DIR/sample/tls/tls.key") == 400 ]] &&
        [[ $(stat -c %a "$TENANT_RUNTIME_DIR/sample/secrets") == 700 &&
           $(stat -c %a "$TENANT_RUNTIME_DIR/sample/secrets/JWT_SECRET") == 400 &&
           $(cat "$TENANT_RUNTIME_DIR/sample/secrets/JWT_SECRET") == "$value" ]] &&
        grep -Fq "65532:65532 -- $TENANT_RUNTIME_DIR/sample/secrets/.JWT_SECRET." "$WORK/chown.log" &&
        no_plain_value "$value" && grep -Fq ' up -d' "$SECRETS_FX_LOG" || return 1
    expect_exit 0 bash "$TENANT" stop sample --apply && [[ ! -e $TENANT_RUNTIME_DIR/sample ]]
}
failure_cleanup() {
    local phase=$1
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    if [[ $phase == compose ]]; then
        SECRETS_FX_COMPOSE_FAIL=1 expect_exit 1 bash "$TENANT" start sample --apply || return 1
    else
        SECRETS_FX_CHOWN_FAIL=1 expect_exit 1 bash "$TENANT" start sample --apply || return 1
    fi
    [[ ! -e $TENANT_RUNTIME_DIR/sample && ! -e $TENANT_STATE_DIR/.lock ]] &&
        [[ -z $(find "$TENANT_STATE_DIR" -name '.tenant-secrets.*' -o -name '.tls-key.*') ]]
}
legacy_start_refusal() {
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    printf 'JWT_SECRET=legacy-not-safe\n' >> "$TENANT_STATE_DIR/env/sample.env"
    expect_exit 1 bash "$TENANT" start sample --apply && grep -Fq 'tenant.sh secrets-migrate sample --apply' "$WORK/stderr" && [[ ! -e $SECRETS_FX_LOG ]]
}
compose_guard() {
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    expect_exit 1 library tenant_compose_run up -d && grep -Fq 'without loaded tenant secrets' "$WORK/stderr"
}
subshell_environment() {
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    (
        source "$WORK/deploy/tenant/lib.sh"
        tenant_setup sample
        tenant_secrets_load
        export JWT_SECRET=operator-value REDIS_PASSWORD=operator-value POSTGRES_PASSWORD=operator-value
        tenant_compose_run up -d
        [[ $JWT_SECRET == operator-value && $REDIS_PASSWORD == operator-value ]]
    ) > "$WORK/stdout" 2> "$WORK/stderr"
}

runtime_secret_refresh() {
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    (
        source "$WORK/deploy/tenant/lib.sh"; APPLY=1; tenant_setup sample
        tenant_secrets_load; tenant_runtime_secrets_prepare
        first=$(stat -c %i "$TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET")
        dir_inode=$(stat -c %i "$TENANT_RUNTIME_SECRETS_DIR")
        # Open the old inode to model an existing container's file bind.
        exec 9< "$TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET"
        old=${TENANT_SECRETS[JWT_SECRET]}
        TENANT_SECRETS[JWT_SECRET]=rotated-runtime-fixture
        tenant_runtime_secrets_prepare
        [[ $(cat "$TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET") == rotated-runtime-fixture &&
           $(stat -c %i "$TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET") != "$first" &&
           $(stat -c %i "$TENANT_RUNTIME_SECRETS_DIR") == "$dir_inode" && $(cat <&9) == "$old" ]]
    )
}

tls_key_published_before_certificate() {
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    # shellcheck disable=SC2034 # read by the sourced library, or a placeholder field
    (
        source "$WORK/deploy/tenant/lib.sh"; APPLY=1; tenant_setup sample
        tenant_runtime_tls_prepare; TENANT_RUNTIME_KEEP=1
    ) || return 1
    local before
    before=$(sha256sum "$TENANT_RUNTIME_DIR/sample/tls/tls.crt")
    printf 'replacement public certificate\n' > "$TENANT_STATE_DIR/tls/sample/tls.crt"
    SECRETS_FX_TLS_KEY_FAIL=1 expect_exit 1 library tenant_runtime_tls_prepare || return 1
    [[ $(sha256sum "$TENANT_RUNTIME_DIR/sample/tls/tls.crt") == "$before" ]] || return 1
    library tenant_runtime_tls_prepare && cmp -s "$TENANT_STATE_DIR/tls/sample/tls.crt" "$TENANT_RUNTIME_DIR/sample/tls/tls.crt"
}

runtime_secret_unsafe() {
    local kind=$1 before
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    mkdir -p "$TENANT_RUNTIME_DIR/sample/secrets"
    chmod 700 "$TENANT_RUNTIME_DIR/sample/secrets"
    printf 'untouched\n' > "$WORK/outside-$cases"
    case $kind in
        symlink) ln -s "$WORK/outside-$cases" "$TENANT_RUNTIME_DIR/sample/secrets/JWT_SECRET" ;;
        directory) mkdir "$TENANT_RUNTIME_DIR/sample/secrets/JWT_SECRET" ;;
        mode) chmod 755 "$TENANT_RUNTIME_DIR/sample/secrets" ;;
        owner) export SECRETS_FX_FOREIGN_PATH=$TENANT_RUNTIME_DIR/sample/secrets ;;
    esac
    before=$(snapshot)
    expect_exit 1 bash "$TENANT" start sample --apply && [[ $(snapshot) == "$before" && ! -e $SECRETS_FX_LOG ]] &&
        grep -Fxq untouched "$WORK/outside-$cases"
}

runtime_secrets_render() {
    local tls=${1:-on}
    if [[ $tls == on ]]; then expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    else expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1; fi
    # shellcheck disable=SC2034 # read by the sourced library, or a placeholder field
    (
        source "$WORK/deploy/tenant/lib.sh"; APPLY=1; tenant_setup sample
        tenant_secrets_load; tenant_runtime_secrets_prepare; tenant_runtime_tls_prepare
        if [[ -n $SECRETS_REAL_DOCKER ]]; then
            docker() { "$SECRETS_REAL_DOCKER" "$@"; }
            tenant_compose_run --profile '*' config --format json > "$WORK/merged-secrets.json" || exit 1
            TENANT_AUDIT_SECRETS=$(decrypt "$(tenant_secrets_path)")
            export TENANT_AUDIT_SECRETS TENANT_RUNTIME_SECRETS_DIR
            python3 "$HERE/assert_runtime_secrets.py" "$WORK/merged-secrets.json"
        else
            tenant_compose_run up -d || exit 1
            grep -Fq -- "-f $WORK/deploy/tenant/compose.runtime-secrets.yml" "$SECRETS_FX_LOG"
        fi
    )
}

runtime_commands_match_shared_compose() {
    local service before after
    python3 "$HERE/assert_secret_wrapper_commands.py" "$DEPLOY/docker-compose.yml" "$DEPLOY/tenant/tenant-secret-entrypoint.sh" || return 1
    for service in nakama redis; do
        if [[ $service == nakama ]]; then before=--session.token_expiry_sec; else before=--maxmemory; fi
        after=--tenant-drift-positive-control
        sed "s/$before /$after /" "$DEPLOY/docker-compose.yml" > "$WORK/drift-base.yml" || return 1
        expect_exit 1 python3 "$HERE/assert_secret_wrapper_commands.py" "$WORK/drift-base.yml" "$DEPLOY/tenant/tenant-secret-entrypoint.sh" || return 1
        grep -Fq "$service startup flags drifted" "$WORK/stderr" || return 1
    done
}
identity_refusal() {
    local kind=$1 path before
    path=$TENANT_SECRETS_IDENTITY
    case "$kind" in
        missing) TENANT_SECRETS_IDENTITY=$WORK/absent ;;
        permissions) chmod 644 "$path" ;;
        deploy) cp "$path" "$WORK/deploy/identity"; TENANT_SECRETS_IDENTITY=$WORK/deploy/identity ;;
        state) mkdir -p "$TENANT_STATE_DIR"; cp "$path" "$TENANT_STATE_DIR/identity"; TENANT_SECRETS_IDENTITY=$TENANT_STATE_DIR/identity ;;
        owner) export SECRETS_FX_FOREIGN_IDENTITY=1 SECRETS_FX_UID=$SECRETS_NONROOT_UID ;;
        owner-leaked-root)
            # Same rule, with a harness's fake-root `id` behind the shim on
            # PATH: it must not turn the refusal into an acceptance.
            export SECRETS_FX_FOREIGN_IDENTITY=1 SECRETS_FX_UID=$SECRETS_NONROOT_UID
            export PATH=$WORK/bin:$WORK/leak:$PATH
            [[ $(id -u) == "$SECRETS_NONROOT_UID" && $(PATH=$WORK/leak:$PATH id -u) == 0 ]] || return 1 ;;
    esac
    export TENANT_SECRETS_IDENTITY
    before=$(snapshot)
    expect_exit 1 bash "$TENANT" provision sample --no-tls --apply || return 1
    chmod 600 "$path"
    [[ $(snapshot) == "$before" && ! -e $TENANT_STATE_DIR/env/sample.env ]] && grep -Fq 'identity' "$WORK/stderr"
}
# Source the library directly so the effective-uid seam can be redefined after
# sourcing (it is a function, never an environment variable). The stat shim
# reports the identity as owned by another uid when SECRETS_FX_FOREIGN_IDENTITY=1.
identity_config_as() {
    local effective=$1
    (
        cd "$WORK/deploy" || exit 1
        export DEPLOY_DIR=$WORK/deploy STATE_DIR=$TENANT_STATE_DIR TMPDIR=$WORK/case-$cases
        # shellcheck source=../../tenant/lib.sh
        source "$WORK/deploy/tenant/lib.sh"
        eval "tenant_effective_uid() { printf '%s\\n' '$effective'; }"
        [[ $(tenant_effective_uid) == "$effective" ]] || exit 3
        tenant_secrets_config
        [[ $TENANT_SECRETS_CONFIGURED == 1 && $TENANT_SECRETS_IDENTITY_RESOLVED == "$(realpath -m -- "$TENANT_SECRETS_IDENTITY")" ]]
    )
}
identity_foreign_owner() {
    local kind=$1 path=$TENANT_SECRETS_IDENTITY secret copies
    export SECRETS_FX_FOREIGN_IDENTITY=1
    case "$kind" in
        root-0600) chmod 600 "$path" ;;
        root-0640) chmod 640 "$path" ;;
        root-0604) chmod 604 "$path" ;;
        root-symlink)
            ln -s "$path" "$WORK/case-$cases/identity-link" || return 1
            TENANT_SECRETS_IDENTITY=$WORK/case-$cases/identity-link ;;
        non-root) chmod 600 "$path" ;;
    esac
    export TENANT_SECRETS_IDENTITY
    case "$kind" in
        root-0600)
            expect_exit 0 identity_config_as 0 || return 1
            # The key is read in place: nothing in the case tree (TMPDIR and
            # STATE_DIR live there) holds a copy of it.
            secret=$(grep -m1 '^AGE-SECRET-KEY-' "$path") || return 1
            copies=$(grep -rlF -- "$secret" "$WORK/case-$cases" || true)
            [[ -z $copies ]] || { printf 'identity key copied to: %s\n' "$copies"; return 1; } ;;
        root-0640|root-0604)
            expect_exit 1 identity_config_as 0 || { chmod 600 "$path"; return 1; }
            chmod 600 "$path"
            grep -Fq 'Tenant secrets identity must have no group or other permissions' "$WORK/stderr" ;;
        root-symlink)
            expect_exit 1 identity_config_as 0 || return 1
            grep -Fq 'Tenant secrets identity is missing' "$WORK/stderr" ;;
        non-root)
            expect_exit 1 identity_config_as "$(( $(id -u) + 2 ))" || return 1
            grep -Fq 'Tenant secrets identity must be owned by the effective user' "$WORK/stderr" ;;
    esac
}
runtime_refusal() {
    local kind=$1
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    case "$kind" in
        mode) chmod 755 "$TENANT_RUNTIME_DIR" ;;
        symlink) rmdir "$TENANT_RUNTIME_DIR"; mkdir "$WORK/runtime-target-$cases"; ln -s "$WORK/runtime-target-$cases" "$TENANT_RUNTIME_DIR" ;;
        filesystem) export TENANT_RUNTIME_FS_CHECK=auto SECRETS_FX_NOT_TMPFS=1 ;;
        owner) export SECRETS_FX_FOREIGN_RUNTIME=1 ;;
    esac
    expect_exit 1 bash "$TENANT" start sample --apply && [[ ! -e $TENANT_RUNTIME_DIR/sample ]] && grep -Fq 'TENANT_RUNTIME_DIR' "$WORK/stderr"
}
retire_store() {
    local checksum
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    checksum=$(sha256sum < "$TENANT_STATE_DIR/secrets/sample.env.age")
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    expect_exit 0 bash "$TENANT" deprovision sample --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/secrets/sample.env.age && ! -e $TENANT_RUNTIME_DIR/sample &&
       $(sha256sum < "$TENANT_STATE_DIR/retired/sample.secrets.age") == "$checksum" ]] || return 1
    expect_exit 0 bash "$TENANT" provision sample --reuse-secrets --apply && [[ ! -e $TENANT_STATE_DIR/retired/sample.secrets.age ]]
}

interrupted_migrate() {
    local phase=$1 value expected=143
    value=$(openssl rand -hex 32)
    legacy "$TENANT_STATE_DIR/env/sample.env" "$value"
    [[ $phase != before ]] || expected=82
    SECRETS_FX_MIGRATE_INTERRUPT=$phase expect_exit "$expected" bash "$TENANT" secrets-migrate sample --apply || return 1
    grep -Fxq GATEWAY_CONTAINER_PORT=20000 "$TENANT_STATE_DIR/env/sample.env" || return 1
    [[ -s $TENANT_STATE_DIR/secrets/sample.env.age &&
       -z $(find "$TENANT_STATE_DIR" -name '.tenant-migrate*') && ! -e $TENANT_STATE_DIR/.lock ]] || return 1
    if [[ $phase == before ]]; then grep -Fq "JWT_SECRET=$value" "$TENANT_STATE_DIR/env/sample.env" || return 1
    else no_plain_value "$value" || return 1; fi
    expect_exit 0 bash "$TENANT" secrets-migrate sample --apply && no_plain_value "$value"
}

provision_publication_failure() {
    SECRETS_FX_PUBLISH_FAIL=1 expect_exit 81 bash "$TENANT" provision sample --apply || return 1
    [[ ! -e $TENANT_STATE_DIR/secrets/sample.env.age && ! -e $TENANT_STATE_DIR/env/sample.env &&
       ! -e $TENANT_STATE_DIR/tls/sample && ! -e $TENANT_STATE_DIR/tenants.tsv && ! -e $TENANT_STATE_DIR/.lock ]] || return 1
    expect_exit 0 bash "$TENANT" provision sample --apply
}

foreign_runtime_refuses_before_mutation() {
    local verb=$1 location=$2 before runtime_before watch_before path
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    path=$TENANT_RUNTIME_DIR
    case "$location" in
        tenant) path+=/sample ;;
        tls) path+=/sample/tls ;;
        certificate-directory)
            path+=/sample/tls/tls.crt
            rm -f -- "$path"; mkdir "$path" ;;
    esac
    mkdir -p "$TENANT_RUNTIME_DIR/other"
    printf 'another tenant\n' > "$TENANT_RUNTIME_DIR/other/keep"
    before=$(snapshot)
    runtime_before=$(find "$TENANT_RUNTIME_DIR" -printf '%p %y %i\n' | LC_ALL=C sort)
    watch_before=$(sha256sum "$TENANT_WATCH_DIR/sample.targets")
    : > "$SECRETS_FX_LOG"
    export SECRETS_FX_MUTATION_LOG=$WORK/case-$cases/mutations.log
    SECRETS_FX_FOREIGN_PATH=$path expect_exit 1 bash "$TENANT" "$verb" sample --apply || return 1
    [[ $(snapshot) == "$before" && ! -s $SECRETS_FX_LOG && ! -e $SECRETS_FX_MUTATION_LOG &&
       $(find "$TENANT_RUNTIME_DIR" -printf '%p %y %i\n' | LC_ALL=C sort) == "$runtime_before" &&
       $(sha256sum "$TENANT_WATCH_DIR/sample.targets") == "$watch_before" && ! -e $TENANT_STATE_DIR/.lock ]] || return 1
    grep -Fxq "Remediation: docker ps -aq --filter label=com.docker.compose.project=rpg-t-sample | xargs -r docker stop; sudo rm -rf -- $TENANT_RUNTIME_DIR/sample" "$WORK/stderr" &&
        grep -Fxq "If the runtime root is empty of other tenants, remove it with: sudo rmdir -- $TENANT_RUNTIME_DIR" "$WORK/stderr"
}

runtime_mount_override() {
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    library tenant_compose_args up -d > "$WORK/args" || return 1
    # Inspect the actual generated array, including overlay order and TLS gating.
    (
        source "$WORK/deploy/tenant/lib.sh"; tenant_setup sample
        tenant_compose_args up -d
        [[ ${COMPOSE_ARGS[7]} == docker-compose.tls.yml && ${COMPOSE_ARGS[9]} == "$WORK/deploy/tenant/compose.runtime-tls.yml" ]]
    ) || return 1
    expect_exit 0 bash "$TENANT" provision plain --no-tls --apply || return 1
    (
        source "$WORK/deploy/tenant/lib.sh"; tenant_setup plain
        tenant_compose_args up -d
        [[ " ${COMPOSE_ARGS[*]} " != *compose.runtime-tls.yml* && " ${COMPOSE_ARGS[*]} " != *docker-compose.tls.yml* ]]
    ) || return 1
    if [[ -z $SECRETS_REAL_DOCKER ]] || ! "$SECRETS_REAL_DOCKER" compose version >/dev/null 2>&1; then
        printf '    NOT_AVAILABLE: Docker Compose; verified generated overlay arguments instead\n'
        return 0
    fi
    cat > "$WORK/base.yml" <<'YAML'
services:
  nakama:
    image: fixture
  gateway:
    image: fixture
  gameserver-dotnet:
    image: fixture
YAML
    TLS_DIR=$TENANT_RUNTIME_DIR/sample/tls "$SECRETS_REAL_DOCKER" compose -f "$WORK/base.yml" \
        -f "$DEPLOY/docker-compose.tls.yml" -f "$WORK/deploy/tenant/compose.runtime-tls.yml" config --format json > "$WORK/merged.json" || return 1
    python3 - "$WORK/merged.json" <<'PY'
import json, sys
services = json.load(open(sys.argv[1]))['services']
for service, target in [('nakama', '/nakama/tls'), ('gateway', '/etc/gateway/tls'), ('gameserver-dotnet', '/nakama/tls/tls.crt')]:
    mounts = services[service]['volumes']
    assert len(mounts) == 1, (service, mounts)
    mount = mounts[0]
    assert mount['target'] == target and mount['type'] == 'bind'
    assert mount['read_only'] and mount['bind']['create_host_path'] is False
PY
}

# Removal of 65532-owned runtime files is a plain unlink, proven safe first:
# every directory owned by the caller, no sticky bit, not group or other
# writable, and the runtime root and secrets directory exactly 0700.
runtime_tree() {
    local t=$TENANT_RUNTIME_DIR/sample
    mkdir -p "$t/tls" "$t/secrets" &&
        chmod 700 "$TENANT_RUNTIME_DIR" "$t/secrets" && chmod 755 "$t" "$t/tls" &&
        printf 'fixture-key\n' > "$t/tls/tls.key" && chmod 400 "$t/tls/tls.key" &&
        printf 'fixture-crt\n' > "$t/tls/tls.crt" && chmod 644 "$t/tls/tls.crt" &&
        printf 'fixture-secret' > "$t/secrets/JWT_SECRET" && chmod 400 "$t/secrets/JWT_SECRET"
}
runtime_unlink() {
    local kind=$1 t=$TENANT_RUNTIME_DIR/sample fn=tenant_runtime_tls_remove path problem
    runtime_tree || return 1
    export SECRETS_FX_RUNTIME_FILE_OWNER=65532
    [[ $(stat -c %u -- "$t/secrets/JWT_SECRET") == 65532 && $(stat -c %u -- "$t/tls/tls.key") == 65532 ]] || return 1
    case "$kind" in
        owned)
            expect_exit 0 library tenant_runtime_tls_remove || return 1
            [[ ! -e $t && -d $TENANT_RUNTIME_DIR ]]
            return ;;
        owned-secrets)
            expect_exit 0 library tenant_runtime_secrets_remove || return 1
            [[ ! -e $t/secrets && -f $t/tls/tls.key ]]
            return ;;
        sticky-tls) chmod 1755 "$t/tls"; path=$t/tls; problem='directory has the sticky bit (mode 1755)' ;;
        sticky-secrets)
            chmod 1700 "$t/secrets"; path=$t/secrets; problem='directory has the sticky bit (mode 1700)'
            fn=tenant_runtime_secrets_remove ;;
        foreign-tls)
            export SECRETS_FX_FOREIGN_PATH=$t/tls; path=$t/tls
            problem="directory owned by uid $(( $(id -u) + 1 )), not the effective user $(id -u)" ;;
        foreign-secrets)
            export SECRETS_FX_FOREIGN_PATH=$t/secrets; path=$t/secrets fn=tenant_runtime_secrets_remove
            problem="directory owned by uid $(( $(id -u) + 1 )), not the effective user $(id -u)" ;;
        group-writable) chmod 775 "$t/tls"; path=$t/tls; problem='directory is writable by group or others (mode 775)' ;;
        secrets-mode) chmod 750 "$t/secrets"; path=$t/secrets; problem='directory must have mode 0700 (mode 750)' ;;
        *) return 1 ;;
    esac
    expect_exit 1 library "$fn" || return 1
    grep -Fxq "tenant: Refusing to remove tenant runtime files: $path: $problem" "$WORK/stderr" &&
        [[ -f $t/tls/tls.key && -f $t/tls/tls.crt && -f $t/secrets/JWT_SECRET ]]
}
# The same refusal through the customer verb: stop takes the containers down,
# then refuses to unlink in a sticky TLS directory and keeps every file.
runtime_unlink_stop_refuses_sticky() {
    local t=$TENANT_RUNTIME_DIR/sample
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    export SECRETS_FX_RUNTIME_FILE_OWNER=65532
    chmod 1755 "$t/tls" || return 1
    expect_exit 1 bash "$TENANT" stop sample --apply || return 1
    grep -Fxq "tenant: Refusing to remove tenant runtime files: $t/tls: directory has the sticky bit (mode 1755)" "$WORK/stderr" &&
        grep -Fq 'Cannot remove tenant runtime TLS directory' "$WORK/stderr" &&
        [[ -f $t/tls/tls.key && -f $t/secrets/JWT_SECRET ]] || return 1
    chmod 755 "$t/tls" && expect_exit 0 bash "$TENANT" stop sample --apply && [[ ! -e $t ]]
}
# Start and stop with runtime files reported as owned by the container uid.
runtime_lifecycle_container_owned() {
    export SECRETS_FX_RUNTIME_FILE_OWNER=65532
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    [[ $(stat -c %u -- "$TENANT_RUNTIME_DIR/sample/tls/tls.key") == 65532 ]] || return 1
    expect_exit 0 bash "$TENANT" stop sample --apply && [[ ! -e $TENANT_RUNTIME_DIR/sample ]] || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    expect_exit 0 bash "$TENANT" deprovision sample --apply && [[ ! -e $TENANT_RUNTIME_DIR/sample ]]
}

# --- Per-account default runtime root (TENANT_RUNTIME_DIR unset) ---
# These cases set TENANT_RUNTIME_DIR empty, which every script treats as unset,
# and move the default prefix from /dev/shm into the case directory.
default_runtime_env() {
    export TENANT_RUNTIME_DIR='' TENANT_RUNTIME_DEFAULT_PREFIX=$WORK/case-$cases/shm/rpg-mmo-tenants
    mkdir -p "${TENANT_RUNTIME_DEFAULT_PREFIX%/*}" || return 1
    DEFAULT_ROOT=$TENANT_RUNTIME_DEFAULT_PREFIX-$(id -u)
}
runtime_default_root_per_account() {
    default_runtime_env || return 1
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    [[ $(library tenant_runtime_root) == "$DEFAULT_ROOT" &&
       $(SECRETS_FX_UID=4242 library tenant_runtime_root) == "$TENANT_RUNTIME_DEFAULT_PREFIX-4242" &&
       $(TENANT_RUNTIME_DIR=/explicit/root library tenant_runtime_root) == /explicit/root &&
       $(TENANT_RUNTIME_DEFAULT_PREFIX='' library tenant_runtime_root) == "/dev/shm/rpg-mmo-tenants-$(id -u)" ]] || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    [[ -s $DEFAULT_ROOT/sample/secrets/JWT_SECRET && -s $DEFAULT_ROOT/sample/tls/tls.key &&
       $(stat -c %a "$DEFAULT_ROOT") == 700 && ! -e $TENANT_RUNTIME_DEFAULT_PREFIX ]] || return 1
    expect_exit 0 bash "$TENANT" stop sample --apply && [[ ! -e $DEFAULT_ROOT/sample ]]
}
# The incident of 2026-12-25: another account created the shared root first.
legacy_foreign_root_does_not_block_default() {
    local legacy
    default_runtime_env || return 1
    legacy=$TENANT_RUNTIME_DEFAULT_PREFIX
    mkdir -m 700 "$legacy" && mkdir "$legacy/sample" || return 1
    export SECRETS_FX_FOREIGN_PATH=$legacy
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    ! grep -Fq 'not owned by the effective user' "$WORK/stderr" || return 1
    [[ -s $DEFAULT_ROOT/sample/secrets/JWT_SECRET && -d $legacy/sample ]] || return 1
    # Another account's legacy root is never ours to clean.
    expect_exit 0 bash "$TENANT" stop sample --apply || return 1
    [[ ! -e $DEFAULT_ROOT/sample && -d $legacy/sample ]] || return 1
    # Control: the same root named explicitly still refuses, before any write.
    TENANT_RUNTIME_DIR=$legacy expect_exit 1 bash "$TENANT" start sample --apply || return 1
    grep -Fq "TENANT_RUNTIME_DIR contains a path not owned by the effective user: $legacy" "$WORK/stderr" &&
        grep -Fq 'TENANT_RUNTIME_DIR is set explicitly. Unset it to use the per-account default' "$WORK/stderr" &&
        [[ -z $(find "$legacy" -mindepth 2 -print -quit) ]]
}
explicit_foreign_root_refuses_with_hint() {
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    SECRETS_FX_FOREIGN_RUNTIME=1 expect_exit 1 bash "$TENANT" start sample --apply || return 1
    grep -Fq "belongs to another account (uid $(( $(id -u) + 1 ))); this command runs as uid $(id -u)" "$WORK/stderr" &&
        grep -Fq "Unset it to use the per-account default /dev/shm/rpg-mmo-tenants-$(id -u)," "$WORK/stderr" || return 1
    [[ ! -e $TENANT_RUNTIME_DIR/sample ]]
}
default_root_foreign_owner_refuses() {
    default_runtime_env || return 1
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    mkdir -p "$DEFAULT_ROOT" && chmod 700 "$DEFAULT_ROOT" || return 1
    SECRETS_FX_FOREIGN_PATH=$DEFAULT_ROOT expect_exit 1 bash "$TENANT" start sample --apply || return 1
    grep -Fq 'belongs to another account' "$WORK/stderr" && grep -Fq 'This is the per-account default' "$WORK/stderr" &&
        [[ ! -e $DEFAULT_ROOT/sample ]]
}
# A tenant started before the per-account default: its files sit in the legacy
# shared root, which this account owns.
legacy_start() {
    TENANT_RUNTIME_DIR=$TENANT_RUNTIME_DEFAULT_PREFIX expect_exit 0 bash "$TENANT" start sample --apply || return 1
    [[ -s $TENANT_RUNTIME_DEFAULT_PREFIX/sample/secrets/JWT_SECRET && -s $TENANT_RUNTIME_DEFAULT_PREFIX/sample/tls/tls.key ]]
}
legacy_root_moves_on_start() {
    local legacy
    default_runtime_env || return 1
    legacy=$TENANT_RUNTIME_DEFAULT_PREFIX
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    legacy_start || return 1
    mkdir "$legacy/other" && printf 'another tenant\n' > "$legacy/other/keep" || return 1
    # Partial recreations refuse while a container still mounts the legacy subtree.
    SECRETS_FX_MOUNT=$legacy/sample/secrets expect_exit 1 library tenant_runtime_legacy_guard || return 1
    grep -Fq "sample still runs on the legacy shared runtime root: its containers mount $legacy/sample" "$WORK/stderr" &&
        grep -Fq "tenant.sh start sample --apply recreates every container on the per-account root $DEFAULT_ROOT" "$WORK/stderr" &&
        grep -Fq "set TENANT_RUNTIME_DIR=$legacy" "$WORK/stderr" && [[ -s $legacy/sample/secrets/JWT_SECRET ]] || return 1
    # A start whose containers still mount it keeps it and says so.
    SECRETS_FX_MOUNT=$legacy/sample/tls expect_exit 0 bash "$TENANT" start sample --apply || return 1
    grep -Fq 'WARNING: the legacy runtime directory of sample was kept' "$WORK/stderr" &&
        [[ -s $legacy/sample/secrets/JWT_SECRET && -s $DEFAULT_ROOT/sample/secrets/JWT_SECRET ]] || return 1
    # Once unmounted, start removes it; other entries of the root stay.
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    grep -Fxq "Removed legacy runtime directory $legacy/sample; tenant runtime files now live under $DEFAULT_ROOT" "$WORK/stdout" &&
        [[ ! -e $legacy/sample && -f $legacy/other/keep && -s $DEFAULT_ROOT/sample/secrets/JWT_SECRET ]] || return 1
    # The guard passes once nothing is left in the legacy root for this tenant.
    library tenant_runtime_legacy_guard > /dev/null
}
legacy_root_removed_on_stop_and_deprovision() {
    local legacy
    default_runtime_env || return 1
    legacy=$TENANT_RUNTIME_DEFAULT_PREFIX
    expect_exit 0 bash "$TENANT" provision sample --apply || return 1
    legacy_start || return 1
    expect_exit 0 bash "$TENANT" stop sample --apply || return 1
    grep -Fxq "Removed the empty legacy runtime root $legacy" "$WORK/stdout" && [[ ! -e $legacy ]] || return 1
    legacy_start || return 1
    # Deprovision refuses before retiring anything while the subtree is mounted.
    SECRETS_FX_MOUNT=$legacy/sample expect_exit 1 bash "$TENANT" deprovision sample --apply || return 1
    grep -Fq 'Cannot remove the legacy tenant runtime directory; nothing retired' "$WORK/stderr" &&
        [[ -f $TENANT_STATE_DIR/env/sample.env && -s $legacy/sample/secrets/JWT_SECRET ]] || return 1
    expect_exit 0 bash "$TENANT" deprovision sample --apply || return 1
    [[ ! -e $legacy && -f $TENANT_STATE_DIR/retired/sample.env ]]
}

# --- ANALYTICS_PLAYER_KEY (ADR 0004 section 3) ---
stored_value() { decrypt "$1" | sed -n "s/^$2=//p"; }
# Rewrite an encrypted store without ANALYTICS_PLAYER_KEY (drop) or with the
# value in SECRETS_FX_ANALYTICS (set). The value is environment, never argv.
rewrite_analytics() {
    local mode=$1 store=$2
    # shellcheck disable=SC2034 # APPLY and TENANT_SECRETS are read by the sourced library.
    (source "$WORK/deploy/tenant/lib.sh"; APPLY=1; tenant_setup sample; tenant_secrets_load "$store"
        if [[ $mode == drop ]]; then unset 'TENANT_SECRETS[ANALYTICS_PLAYER_KEY]'
        else TENANT_SECRETS[ANALYTICS_PLAYER_KEY]=$SECRETS_FX_ANALYTICS; fi
        tenant_secrets_write "$store") > /dev/null 2>&1
}
# The value may appear only inside an .age store and in its own runtime file.
analytics_value_contained() {
    local value=$1 file
    while IFS= read -r file; do
        [[ $file == *.age || $file == "$TENANT_RUNTIME_DIR/"*/secrets/ANALYTICS_PLAYER_KEY ]] || { printf '    leaked into %s\n' "$file"; return 1; }
    done < <(grep -rlF -- "$value" "$TENANT_STATE_DIR" "$TENANT_RUNTIME_DIR" "$WORK/deploy" "$WORK/stdout" "$WORK/stderr" \
        "$SECRETS_FX_LOG" "$WORK/chown.log" 2>/dev/null)
    return 0
}
analytics_provision() {
    local first second
    expect_exit 0 bash "$TENANT" provision sample --no-tls || return 1
    grep -Fxq 'ANALYTICS_PLAYER_KEY=<random>' "$WORK/stdout" || return 1
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    first=$(stored_value "$TENANT_STATE_DIR/secrets/sample.env.age" ANALYTICS_PLAYER_KEY)
    analytics_value_contained "$first" || return 1
    expect_exit 0 bash "$TENANT" provision other --no-tls --apply || return 1
    second=$(stored_value "$TENANT_STATE_DIR/secrets/other.env.age" ANALYTICS_PLAYER_KEY)
    [[ $first =~ ^[0-9a-f]{64}$ && $second =~ ^[0-9a-f]{64}$ && $first != "$second" ]] || return 1
    grep -Fxq '# ANALYTICS_PLAYER_KEY: encrypted in state/secrets/sample.env.age' "$TENANT_STATE_DIR/env/sample.env" || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    [[ $(cat "$TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY") == "$first" &&
       $(stat -c %a "$TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY") == 400 ]] || return 1
    grep -Fq "65532:65532 -- $TENANT_RUNTIME_DIR/sample/secrets/.ANALYTICS_PLAYER_KEY." "$WORK/chown.log" || return 1
    analytics_value_contained "$first" && analytics_value_contained "$second" && scan_positive_control "$first"
}
analytics_legacy_start() {
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    rewrite_analytics drop "$TENANT_STATE_DIR/secrets/sample.env.age" || return 1
    [[ $(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") != *ANALYTICS_PLAYER_KEY=* ]] || return 1
    expect_exit 0 bash "$TENANT" start sample --apply || return 1
    [[ -f $TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY && ! -s $TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY &&
       $(stat -c %a "$TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY") == 400 ]] && grep -Fq ' up -d' "$SECRETS_FX_LOG" || return 1
    # A refresh keeps the empty file: stale cleanup must not remove it.
    # shellcheck disable=SC2034 # APPLY and TENANT_RUNTIME_KEEP are read by the sourced library.
    (source "$WORK/deploy/tenant/lib.sh"; APPLY=1; tenant_setup sample; tenant_secrets_load
        tenant_runtime_secrets_prepare; TENANT_RUNTIME_KEEP=1) > /dev/null 2>&1 || return 1
    [[ -f $TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY ]] || return 1
    # Reuse provisioning accepts the legacy store and does not add the key.
    expect_exit 0 bash "$TENANT" stop sample --apply || return 1
    expect_exit 0 bash "$TENANT" provision sample --no-tls --reuse-secrets --apply || return 1
    [[ $(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") != *ANALYTICS_PLAYER_KEY=* ]]
}
analytics_migrate() {
    local where=$1 store before value others
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    store=$TENANT_STATE_DIR/secrets/sample.env.age
    if [[ $where == retired ]]; then
        expect_exit 0 bash "$TENANT" start sample --apply || return 1
        expect_exit 0 bash "$TENANT" deprovision sample --apply || return 1
        store=$TENANT_STATE_DIR/retired/sample.secrets.age
    fi
    [[ -f $store ]] || return 1
    rewrite_analytics drop "$store" || return 1
    others=$(decrypt "$store")
    before=$(snapshot)
    expect_exit 0 bash "$TENANT" secrets-migrate sample || return 1
    grep -Fxq "sample: add ANALYTICS_PLAYER_KEY to $store" "$WORK/stdout" && grep -Fq 'DRY RUN: nothing written' "$WORK/stdout" &&
        [[ $(snapshot) == "$before" ]] || return 1
    expect_exit 0 bash "$TENANT" secrets-migrate sample --apply || return 1
    grep -Fxq "sample: added ANALYTICS_PLAYER_KEY to $store" "$WORK/stdout" || return 1
    value=$(stored_value "$store" ANALYTICS_PLAYER_KEY)
    [[ $value =~ ^[0-9a-f]{64}$ ]] || return 1
    # Every other record is unchanged; only the key was added.
    [[ $(decrypt "$store" | grep -v '^ANALYTICS_PLAYER_KEY=') == "$others" ]] || return 1
    analytics_value_contained "$value" || return 1
    before=$(snapshot)
    expect_exit 0 bash "$TENANT" secrets-migrate sample --apply || return 1
    grep -Fq 'already migrated' "$WORK/stdout" && ! grep -Fq 'ANALYTICS_PLAYER_KEY' "$WORK/stdout" &&
        [[ $(snapshot) == "$before" && $(stored_value "$store" ANALYTICS_PLAYER_KEY) == "$value" ]]
}
analytics_malformed() {
    local value before
    expect_exit 0 bash "$TENANT" provision sample --no-tls --apply || return 1
    value=$(openssl rand -hex 32 | tr 'a-f' 'A-F')
    SECRETS_FX_ANALYTICS=$value rewrite_analytics set "$TENANT_STATE_DIR/secrets/sample.env.age" || return 1
    before=$(snapshot)
    expect_exit 1 bash "$TENANT" start sample --apply || return 1
    grep -Fq 'ANALYTICS_PLAYER_KEY is not 64 lowercase hex characters' "$WORK/stderr" &&
        ! grep -Fq -- "$value" "$WORK/stdout" "$WORK/stderr" && [[ ! -e $SECRETS_FX_LOG && $(snapshot) == "$before" ]] || return 1
    [[ ! -e $TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY ]] || return 1
    # Migration never replaces a present key, even a malformed one: it refuses.
    expect_exit 1 bash "$TENANT" secrets-migrate sample --apply || return 1
    ! grep -Fq -- "$value" "$WORK/stdout" "$WORK/stderr" && [[ $(snapshot) == "$before" ]]
}

run_case 'provision generates a distinct 64-hex ANALYTICS_PLAYER_KEY per tenant that leaks nowhere' analytics_provision
run_case 'legacy store without ANALYTICS_PLAYER_KEY starts with an empty runtime file and reuses as is' analytics_legacy_start
run_case 'secrets-migrate adds ANALYTICS_PLAYER_KEY to a live store: dry run, apply, idempotent' analytics_migrate live
run_case 'secrets-migrate adds ANALYTICS_PLAYER_KEY to a retired store: dry run, apply, idempotent' analytics_migrate retired
run_case 'malformed stored ANALYTICS_PLAYER_KEY fails start and migration without printing it' analytics_malformed
run_case 'migration defaults to a value-free dry run without writes or a key' dry_migrate
run_case 'apply migration encrypts, scrubs, round trips, and is byte-idempotent' apply_migrate
run_case 'migration refuses an overlapping encrypted/plaintext conflict atomically' conflicting_store
run_case 'migration merges equal overlapping encrypted/plaintext values' matching_store
run_case '--all migrates live and retired env stores separately' retired_all
run_case 'migration encrypts and removes a live TLS private key' migrate_tls
run_case 'migration encrypts and removes a retired TLS private key' migrate_tls 1
run_case 'migration refuses conflicting duplicate assignments' duplicate_conflict
run_case 'provision persists ciphertext and no plaintext secret or TLS key' provision_encrypted
run_case 'start supplies only tmpfs secret files, uses runtime TLS, and stop cleans both' runtime_lifecycle
run_case 'failed compose start removes runtime plaintext through EXIT cleanup' failure_cleanup compose
run_case 'failed TLS ownership removes partial runtime plaintext through EXIT cleanup' failure_cleanup ownership
run_case 'start refuses a legacy plaintext env with the exact migration hint' legacy_start_refusal
run_case 'compose refuses container creation before secrets are loaded' compose_guard
run_case 'compose receives file paths without exporting secret values' subshell_environment
for kind in missing permissions deploy state owner; do run_case "identity refuses $kind" identity_refusal "$kind"; done
run_case 'identity refuses owner even with a fake-root id behind the shim on PATH' identity_refusal owner-leaked-root
run_case 'root accepts a foreign-owned 0600 identity in place, without a copy' identity_foreign_owner root-0600
for kind in root-0640 root-0604 root-symlink; do run_case "root refuses a foreign-owned identity: $kind" identity_foreign_owner "$kind"; done
run_case 'non-root refuses a foreign-owned 0600 identity (direct library call)' identity_foreign_owner non-root
for kind in mode symlink filesystem owner; do run_case "runtime root refuses $kind" runtime_refusal "$kind"; done
run_case 'retirement moves ciphertext, removes runtime keys, and reuse reads retired secrets' retire_store
run_case 'failed env rename preserves the old config and migration can retry' interrupted_migrate before
run_case 'TERM after env rename preserves the new config and scrubs the old inode' interrupted_migrate after
run_case 'failed TLS publication removes an unpublished encrypted store and permits retry' provision_publication_failure
merge_label='TLS override merges by target with create_host_path false and is omitted without TLS'
secret_label='merged tenant config contains 0 secret values and restricts each service to its keys'
if [[ -z $SECRETS_REAL_DOCKER ]]; then
    merge_label='TLS overlay arguments (NOT_AVAILABLE: Docker Compose merge)'
    secret_label='secret overlay arguments and secret-free environment (NOT_AVAILABLE: Docker Compose merge)'
fi
run_case "$merge_label" runtime_mount_override
run_case "$secret_label, with TLS" runtime_secrets_render on
run_case "$secret_label, without TLS" runtime_secrets_render off
run_case 'Nakama and Redis runtime startup flags match shared Compose (with drift controls)' runtime_commands_match_shared_compose
run_case 'runtime refresh publishes new files while preserving mounted old inodes' runtime_secret_refresh
run_case 'failed runtime key publication keeps the old certificate and the next prepare retries' tls_key_published_before_certificate
for kind in symlink directory mode owner; do
    run_case "runtime secrets refuses $kind before mutation" runtime_secret_unsafe "$kind"
done
for verb in start stop deprovision; do
    for location in root tenant tls certificate-directory; do
        run_case "$verb refuses foreign runtime $location before any mutation" foreign_runtime_refuses_before_mutation "$verb" "$location"
    done
done
for kind in owned owned-secrets; do
    run_case "runtime removal unlinks 65532-owned files in caller-owned directories ($kind)" runtime_unlink "$kind"
done
for kind in sticky-tls sticky-secrets foreign-tls foreign-secrets group-writable secrets-mode; do
    run_case "runtime removal refuses $kind and removes nothing" runtime_unlink "$kind"
done
run_case 'stop refuses to unlink runtime files in a sticky TLS directory and keeps them' runtime_unlink_stop_refuses_sticky
run_case 'start, stop and deprovision remove runtime files owned by the container uid' runtime_lifecycle_container_owned
run_case 'default runtime root is per account (<prefix>-<uid>); an explicit TENANT_RUNTIME_DIR is used as given' runtime_default_root_per_account
run_case 'a legacy shared root owned by another account does not block the default; named explicitly it still refuses' legacy_foreign_root_does_not_block_default
run_case 'an explicit runtime root owned by another uid refuses and names the per-account default' explicit_foreign_root_refuses_with_hint
run_case 'a per-account default root owned by another uid still refuses' default_root_foreign_owner_refuses
run_case 'a legacy-root tenant: partial recreations refuse while mounted, start moves it and removes the legacy copy' legacy_root_moves_on_start
run_case 'a legacy-root tenant: stop removes the legacy copy, deprovision refuses while mounted and removes it otherwise' legacy_root_removed_on_stop_and_deprovision
if (( failures )); then printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1; fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
