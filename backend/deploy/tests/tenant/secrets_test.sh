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
cp "$DEPLOY/"{.env.example,environments.tsv,Makefile,internal-ports.sh} "$WORK/deploy/" || exit 1
cp "$DEPLOY/tls/make-self-signed.sh" "$WORK/deploy/tls/" || exit 1
cp "$DEPLOY/tenant/compose.runtime-tls.yml" "$WORK/deploy/tenant/" || exit 1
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
export TENANT_PREFLIGHT=skip TENANT_VOLUME_CHECK=skip TENANT_PLUGIN_CHECK=skip TENANT_LOCK_TIMEOUT=0
unset TENANT_ENV_EXAMPLE TENANT_ENVIRONMENTS_TSV TENANT_TLS
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
case ${1:-} in
    volume|ps) exit 0 ;;
    inspect) echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]' ;;
    compose)
        case " $* " in
            *' config --environment '*) echo BIND_INTERNAL=127.0.0.1; exit 0 ;;
            *' config --format json '*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}'; exit 0 ;;
            *' ps --all --quiet '*) echo fixture-container; exit 0 ;;
        esac
        printf '%s\n' "$*" >> "$SECRETS_FX_LOG"
        case " $* " in
            *' up '*|*' create '*|*' run '*|*' restart '*)
                [[ -n ${JWT_SECRET:-} && -n ${REDIS_PASSWORD:-} ]] || exit 71
                [[ -z ${SECRETS_EXPECTED_JWT:-} || $JWT_SECRET == "$SECRETS_EXPECTED_JWT" ]] || exit 72
                for arg in "$@"; do [[ $arg != *"$JWT_SECRET"* && $arg != *"$REDIS_PASSWORD"* ]] || exit 73; done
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
[[ ${SECRETS_FX_CHOWN_FAIL:-0} != 1 ]]
SHIM
cat > "$WORK/bin/sudo" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == -n ]] || exit 1
shift
exec "$@"
SHIM
export SECRETS_REAL_STAT
SECRETS_REAL_STAT=$(command -v stat)
cat > "$WORK/bin/stat" <<'SHIM'
#!/usr/bin/env bash
if [[ ${SECRETS_FX_FOREIGN_IDENTITY:-0} == 1 && ${2:-} == %u && ${!#} == "$TENANT_SECRETS_IDENTITY" ]]; then
    printf '%s\n' "$(( $(id -u) + 1 ))"
elif [[ ${SECRETS_FX_FOREIGN_RUNTIME:-0} == 1 && ${2:-} == %u && ${!#} == "$TENANT_RUNTIME_DIR" ]]; then
    printf '%s\n' "$(( $(id -u) + 1 ))"
elif [[ -n ${SECRETS_FX_FOREIGN_PATH:-} && ${2:-} == %u && ${!#} == "$SECRETS_FX_FOREIGN_PATH" ]]; then
    printf '%s\n' "$(( $(id -u) + 1 ))"
elif [[ ${SECRETS_FX_NOT_TMPFS:-0} == 1 && ${1:-} == -f && ${3:-} == %T ]]; then
    printf 'ext2/ext3\n'
else exec "$SECRETS_REAL_STAT" "$@"; fi
SHIM
export SECRETS_REAL_MV SECRETS_REAL_MKDIR
SECRETS_REAL_MV=$(command -v mv)
SECRETS_REAL_MKDIR=$(command -v mkdir)
cat > "$WORK/bin/mv" <<'SHIM'
#!/usr/bin/env bash
if [[ ${SECRETS_FX_PUBLISH_FAIL:-0} == 1 && ${!#} == "$TENANT_STATE_DIR/tls/sample" ]]; then exit 81; fi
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
    ! grep -rFq -- "$value" "$TENANT_STATE_DIR" "$WORK/deploy" "${TENANT_RUNTIME_DIR:-/nonexistent}" "$WORK/stdout" "$WORK/stderr" 2>/dev/null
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
        unset JWT_SECRET REDIS_PASSWORD
        tenant_compose_run up -d
        [[ ! -v JWT_SECRET && ! -v REDIS_PASSWORD ]]
    ) > "$WORK/stdout" 2> "$WORK/stderr"
}
identity_refusal() {
    local kind=$1 path before
    path=$TENANT_SECRETS_IDENTITY
    case "$kind" in
        missing) TENANT_SECRETS_IDENTITY=$WORK/absent ;;
        permissions) chmod 644 "$path" ;;
        deploy) cp "$path" "$WORK/deploy/identity"; TENANT_SECRETS_IDENTITY=$WORK/deploy/identity ;;
        state) mkdir -p "$TENANT_STATE_DIR"; cp "$path" "$TENANT_STATE_DIR/identity"; TENANT_SECRETS_IDENTITY=$TENANT_STATE_DIR/identity ;;
        owner) export SECRETS_FX_FOREIGN_IDENTITY=1 ;;
    esac
    export TENANT_SECRETS_IDENTITY
    before=$(snapshot)
    expect_exit 1 bash "$TENANT" provision sample --no-tls --apply || return 1
    chmod 600 "$path"
    [[ $(snapshot) == "$before" && ! -e $TENANT_STATE_DIR/env/sample.env ]] && grep -Fq 'identity' "$WORK/stderr"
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

run_case 'migration defaults to a value-free dry run without writes or a key' dry_migrate
run_case 'apply migration encrypts, scrubs, round trips, and is byte-idempotent' apply_migrate
run_case 'migration refuses an overlapping encrypted/plaintext conflict atomically' conflicting_store
run_case 'migration merges equal overlapping encrypted/plaintext values' matching_store
run_case '--all migrates live and retired env stores separately' retired_all
run_case 'migration encrypts and removes a live TLS private key' migrate_tls
run_case 'migration encrypts and removes a retired TLS private key' migrate_tls 1
run_case 'migration refuses conflicting duplicate assignments' duplicate_conflict
run_case 'provision persists ciphertext and no plaintext secret or TLS key' provision_encrypted
run_case 'start supplies secrets in environment, uses runtime TLS, and stop cleans it' runtime_lifecycle
run_case 'failed compose start removes runtime plaintext through EXIT cleanup' failure_cleanup compose
run_case 'failed TLS ownership removes partial runtime plaintext through EXIT cleanup' failure_cleanup ownership
run_case 'start refuses a legacy plaintext env with the exact migration hint' legacy_start_refusal
run_case 'compose refuses container creation before secrets are loaded' compose_guard
run_case 'compose exports secrets only inside its subshell' subshell_environment
for kind in missing permissions deploy state owner; do run_case "identity refuses $kind" identity_refusal "$kind"; done
for kind in mode symlink filesystem owner; do run_case "runtime root refuses $kind" runtime_refusal "$kind"; done
run_case 'retirement moves ciphertext, removes runtime keys, and reuse reads retired secrets' retire_store
run_case 'failed env rename preserves the old config and migration can retry' interrupted_migrate before
run_case 'TERM after env rename preserves the new config and scrubs the old inode' interrupted_migrate after
run_case 'failed TLS publication removes an unpublished encrypted store and permits retry' provision_publication_failure
run_case 'TLS override merges by target with create_host_path false and is omitted without TLS' runtime_mount_override
for verb in start stop deprovision; do
    for location in root tenant tls certificate-directory; do
        run_case "$verb refuses foreign runtime $location before any mutation" foreign_runtime_refuses_before_mutation "$verb" "$location"
    done
done
if (( failures )); then printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1; fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
