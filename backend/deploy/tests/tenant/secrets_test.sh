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
elif [[ ${SECRETS_FX_NOT_TMPFS:-0} == 1 && ${1:-} == -f && ${3:-} == %T ]]; then
    printf 'ext2/ext3\n'
else exec "$SECRETS_REAL_STAT" "$@"; fi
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
if (( failures )); then printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1; fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
