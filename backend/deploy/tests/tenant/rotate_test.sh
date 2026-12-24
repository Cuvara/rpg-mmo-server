#!/usr/bin/env bash
# Offline rotation contracts. Real age when installed, otherwise fake-age.sh;
# Docker and smoke fixtures record hashes, never secret values.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
SOURCE_DEPLOY=$(cd -- "$HERE/../.." && pwd)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
source "$HERE/fake-age.sh"
tenant_test_secrets_setup "$WORK" || exit 1
export ROTATE_REAL_AGE_CMD=$TENANT_AGE_CMD
export TENANT_AGE_CMD="bash $WORK/age-wrapper.sh"
DEPLOY=$WORK/fixture/backend/deploy
TENANT=$DEPLOY/tenant/tenant.sh
mkdir -p "$WORK/bin" "$DEPLOY/tenant" "$DEPLOY/tls" "$DEPLOY/../smoketest" || exit 1
cp "$SOURCE_DEPLOY/tenant/"{lib.sh,secrets.sh,tenant.sh,provision-tenant.sh,rotate-tenant.sh,smoke.sh,compose.runtime-tls.yml,compose.runtime-secrets.yml,compose.logs.yml,tenant-secret-entrypoint.sh} "$DEPLOY/tenant/" || exit 1
cp "$SOURCE_DEPLOY/"{.env.example,environments.tsv,internal-ports.sh} "$DEPLOY/" || exit 1
cp "$SOURCE_DEPLOY/tls/make-self-signed.sh" "$DEPLOY/tls/" || exit 1
export TENANT_PREFLIGHT=skip TENANT_VOLUME_CHECK=skip TENANT_PORT_CHECK=skip TENANT_PLUGIN_CHECK=skip TENANT_LOCK_TIMEOUT=0 TENANT_DEPLOY_POLL=0
unset TENANT_ENV_EXAMPLE TENANT_ENVIRONMENTS_TSV TENANT_SMOKETEST_BIN TENANT_SMOKE_FLAGS SMOKE_SEALED SMOKE_ENCODING TENANT_DEPLOY_TIMEOUT TENANT_SMOKE_TIMEOUT
cat > "$WORK/age-wrapper.sh" <<'SHIM'
#!/usr/bin/env bash
decrypt=0
for arg in "$@"; do [[ $arg != -d ]] || decrypt=1; done
if [[ $decrypt == 1 && ${ROTATE_FX_REFUSE_DECRYPT:-0} == 1 ]]; then exit 81; fi
if [[ $decrypt == 0 && -e $ROTATE_FX/fail-encrypt-once ]]; then rm -- "$ROTATE_FX/fail-encrypt-once"; exit 82; fi
read -r -a command <<< "$ROTATE_REAL_AGE_CMD"
exec "${command[@]}" "$@"
SHIM
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
printf 'docker %s\n' "$*" >> "$ROTATE_FX/calls.log"
hash() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }
case ${1:-} in
    volume|ps) exit 0 ;;
    inspect)
        if [[ ${2:-} == --format ]]; then printf 'running\tsha256:fixture\n'
        else printf '%s\n' '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]'; fi ;;
    exec)
        [[ -n ${TENANT_ROTATION_PASSWORD:-} && -n ${TENANT_ROTATION_ROLE:-} ]] || exit 71
        for arg in "$@"; do [[ $arg != *"$TENANT_ROTATION_PASSWORD"* ]] || exit 72; done
        [[ " $* " == *' -e TENANT_ROTATION_PASSWORD '* ]] || exit 73
        sql=$(cat)
        [[ $sql == *'\getenv rotation_password TENANT_ROTATION_PASSWORD'* && $sql == *'ALTER ROLE :"rotation_role" PASSWORD '* ]] || exit 74
        printf '%s\t%s\n' "$TENANT_ROTATION_ROLE" "$(hash "$TENANT_ROTATION_PASSWORD")" >> "$ROTATE_FX/roles.log"
        printf '%s\n' "$(hash "$TENANT_ROTATION_PASSWORD")" > "$ROTATE_FX/db-$TENANT_ROTATION_ROLE.hash"
        if [[ -e $ROTATE_FX/fail-alter-once ]]; then rm -- "$ROTATE_FX/fail-alter-once"; exit 75; fi ;;
    compose)
        case " $* " in
            *' config --environment '*) echo BIND_INTERNAL=127.0.0.1 ;;
            *' config --format json '*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}' ;;
            *' ps --all --quiet '*) echo fixture-container ;;
            *' ps -q '*) printf 'cid-%s\n' "${!#}" ;;
            *' exec -T redis '*) printf '10.0.0.1:9000\n' ;;
            *' up -d '*)
                [[ ! -v JWT_SECRET && ! -v REDIS_PASSWORD ]] || exit 76
                for key in JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY REDIS_PASSWORD; do
                    value=$(cat "$TENANT_RUNTIME_SECRETS_DIR/$key") || exit 77
                    for arg in "$@"; do [[ $arg != *"$value"* ]] || exit 77; done
                    printf '%s=%s\n' "$key" "$(hash "$value")" >> "$ROTATE_FX/compose.hashes"
                done
                if [[ -n ${TLS_DIR:-} ]]; then
                    [[ $TLS_DIR == "$TENANT_RUNTIME_DIR/sample/tls" && -s $TLS_DIR/tls.key && $(stat -c %a "$TLS_DIR/tls.key") == 400 ]] || exit 78
                fi
                if [[ -e $ROTATE_FX/fail-compose-once ]]; then rm -- "$ROTATE_FX/fail-compose-once"; exit 79; fi ;;
            *) exit 99 ;;
        esac ;;
    *) exit 99 ;;
esac
SHIM
cat > "$WORK/bin/curl" <<'SHIM'
#!/usr/bin/env bash
printf 'curl %s\n' "$*" >> "$ROTATE_FX/calls.log"
if [[ -e $ROTATE_FX/fail-health-once ]]; then rm -- "$ROTATE_FX/fail-health-once"; exit 22; fi
SHIM
cat > "$WORK/bin/go" <<'SHIM'
#!/usr/bin/env bash
printf 'go %s\n' "$*" >> "$ROTATE_FX/calls.log"
for key in JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY; do
    printf '%s=%s\n' "$key" "$(printf '%s' "${!key-unset}" | sha256sum | cut -d' ' -f1)" >> "$ROTATE_FX/smoke.hashes"
done
if [[ -e $ROTATE_FX/fail-smoke-once ]]; then rm -- "$ROTATE_FX/fail-smoke-once"; exit 1; fi
SHIM
cat > "$WORK/bin/chown" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == 65532:65532 || ${1:-} == "$(id -u):$(id -g)" ]] || exit 1
if [[ -e $ROTATE_FX/fail-tls-chown && ${!#} == */tls/.tls.key.* ]]; then exit 80; fi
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
chmod +x "$WORK/bin/"* || exit 1
export PATH=$WORK/bin:$PATH
cases=0 failures=0
run_case() {
    local label=$1
    shift
    cases=$((cases+1))
    if (
        export ROTATE_FX=$WORK/case-$cases TENANT_STATE_DIR=$WORK/case-$cases/state TENANT_RUNTIME_DIR=$WORK/case-$cases/runtime TENANT_DEPLOY_ROOT=$WORK/case-$cases/tenants
        mkdir -p "$ROTATE_FX"
        "$@"
    ); then printf '%02d PASS %s\n' "$cases" "$label"
    else failures=$((failures+1)); printf '%02d FAIL %s\n' "$cases" "$label"; fi
}
expect_exit() {
    local expected=$1 actual=0
    shift
    "$@" > "$ROTATE_FX/stdout" 2> "$ROTATE_FX/stderr" || actual=$?
    [[ $actual == "$expected" ]] || { printf 'Expected exit %s, got %s\n' "$expected" "$actual"; cat "$ROTATE_FX/stderr"; return 1; }
}
decrypt() {
    local -a command
    read -r -a command <<< "$TENANT_AGE_CMD"
    "${command[@]}" -d -i "$TENANT_SECRETS_IDENTITY" < "$1"
}
hash() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }
snapshot() { find "$TENANT_STATE_DIR" -type f -exec sha256sum {} \; | LC_ALL=C sort; }
prepare() {
    local class=$1 key value
    local -a flags=(--no-tls)
    if [[ $class == tls ]]; then flags=(--tls-host rotate.example.test --tls-host 192.0.2.51); fi
    expect_exit 0 bash "$TENANT" provision sample "${flags[@]}" --apply || return 1
    BEFORE=$(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") || return 1
    STORE_HASH=$(sha256sum "$TENANT_STATE_DIR/secrets/sample.env.age" | cut -d' ' -f1)
    declare -gA PREVIOUS=()
    while IFS='=' read -r key value; do PREVIOUS[$key]=$value; done <<< "$BEFORE"
    if [[ $class == tls ]]; then
        CERT_HASH=$(sha256sum "$TENANT_STATE_DIR/tls/sample/tls.crt" | cut -d' ' -f1)
        TLS_KEY_HASH=$(decrypt "$TENANT_STATE_DIR/tls/sample/tls.key.age" | sha256sum | cut -d' ' -f1)
        OLD_SANS=$(openssl x509 -in "$TENANT_STATE_DIR/tls/sample/tls.crt" -noout -ext subjectAltName)
    fi
    : > "$ROTATE_FX/calls.log"
}
rotate() {
    local class=$1
    shift
    local -a flags=()
    if [[ $class == client || $class == tls ]]; then flags+=(--client-release); fi
    bash "$TENANT" rotate sample "$class" "${flags[@]}" "$@"
}
class_keys() { (source "$DEPLOY/tenant/lib.sh"; tenant_setup sample; tenant_secret_class_keys "$1"); }
expected_services() {
    case "$1" in
        database) printf 'nakama postgres-game-roles gameserver-dotnet' ;;
        redis) printf 'redis nakama gateway gameserver-dotnet' ;;  # Nakama publishes analytics with REDIS_PASSWORD
        token|tls) printf 'nakama gateway gameserver-dotnet' ;;
        nakama) printf 'nakama gameserver-dotnet' ;;
        client) printf 'nakama gameserver-dotnet' ;;
    esac
}
no_plain() {
    local payload=$1 key value
    while IFS='=' read -r key value; do
        [[ -n $value ]] || continue
        ! grep -rFq --exclude-dir=runtime -- "$value" "$TENANT_STATE_DIR" "$DEPLOY" "$ROTATE_FX" 2>/dev/null || return 1
    done <<< "$payload"
    local planted=$TENANT_STATE_DIR/positive-control
    printf '%s' "${PREVIOUS[JWT_SECRET]}" > "$planted"
    grep -rFq -- "${PREVIOUS[JWT_SECRET]}" "$TENANT_STATE_DIR" || return 1
    rm -- "$planted"
    ! grep -rFq -- "${PREVIOUS[JWT_SECRET]}" "$TENANT_STATE_DIR" "$DEPLOY" 2>/dev/null
}
dry_run() {
    local class=$1 before runtime_before
    prepare "$class" || return 1
    before=$(snapshot)
    # Provision of a TLS tenant creates the runtime root; the dry run must add nothing under it.
    runtime_before=$(find "$TENANT_RUNTIME_DIR" 2>/dev/null | LC_ALL=C sort)
    ROTATE_FX_REFUSE_DECRYPT=1 TENANT_SECRETS_IDENTITY=$ROTATE_FX/missing-identity expect_exit 0 rotate "$class" || return 1
    [[ $(snapshot) == "$before" && ! -s $ROTATE_FX/calls.log && ! -e $TENANT_STATE_DIR/.lock &&
       $(find "$TENANT_RUNTIME_DIR" 2>/dev/null | LC_ALL=C sort) == "$runtime_before" ]] &&
        grep -Fq 'DRY RUN: nothing decrypted or written' "$ROTATE_FX/stdout"
}
apply_class() {
    local class=$1 key value after keys
    prepare "$class" || return 1
    expect_exit 0 rotate "$class" --apply || return 1
    after=$(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") || return 1
    keys=$(class_keys "$class")
    declare -A current=()
    while IFS='=' read -r key value; do current[$key]=$value; done <<< "$after"
    [[ ${#current[@]} == ${#PREVIOUS[@]} ]] || return 1
    for key in "${!PREVIOUS[@]}"; do
        if grep -Fxq "$key" <<< "$keys"; then [[ ${current[$key]} != "${PREVIOUS[$key]}" ]] || return 1
        else [[ ${current[$key]} == "${PREVIOUS[$key]}" ]] || return 1; fi
    done
    if [[ $class == unused ]]; then
        [[ ! -s $ROTATE_FX/calls.log && ! -e $ROTATE_FX/smoke.hashes ]] || return 1
    else
        grep -Fq " up -d --no-deps --force-recreate $(expected_services "$class")" "$ROTATE_FX/calls.log" || return 1
        for key in JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY; do
            grep -Fxq "$key=$(hash "${current[$key]}")" "$ROTATE_FX/smoke.hashes" || return 1
            grep -Fxq "$key=$(hash "${current[$key]}")" "$ROTATE_FX/compose.hashes" || return 1
        done
    fi
    if [[ $class == database ]]; then
        [[ $(cat "$ROTATE_FX/db-nakama.hash") == "$(hash "${current[POSTGRES_PASSWORD]}")" &&
           $(cat "$ROTATE_FX/db-game.hash") == "$(hash "${current[POSTGRES_GAME_PASSWORD]}")" &&
           $(cat "$ROTATE_FX/db-gamestate.hash") == "$(hash "${current[POSTGRES_GAME_APP_PASSWORD]}")" &&
           ${current[GAME_DB_URL]} == *":${current[POSTGRES_GAME_APP_PASSWORD]}@"* ]] || return 1
    fi
    if [[ $class == tls ]]; then
        [[ $(sha256sum "$TENANT_STATE_DIR/tls/sample/tls.crt" | cut -d' ' -f1) != "$CERT_HASH" &&
           $(decrypt "$TENANT_STATE_DIR/tls/sample/tls.key.age" | sha256sum | cut -d' ' -f1) != "$TLS_KEY_HASH" &&
           $(openssl x509 -in "$TENANT_STATE_DIR/tls/sample/tls.crt" -noout -ext subjectAltName) == "$OLD_SANS" &&
           -s $TENANT_RUNTIME_DIR/sample/tls/tls.key && ! -e $TENANT_STATE_DIR/tls/sample/tls.key ]] || return 1
    fi
    local log=$TENANT_STATE_DIR/history/sample.secrets.tsv
    [[ $(stat -c %a "$log") == 600 && $(wc -l < "$log") == 2 ]] || return 1
    [[ $(awk -F '\t' 'NR == 2 {print $2}' "$log") == "$class" && $(awk -F '\t' 'NF != 5 {print NR}' "$log") == '' ]] || return 1
    if [[ $class == tls ]]; then keys='tls.crt tls.key.age'
    else keys=$(printf '%s\n' "$keys" | paste -sd' ' -); fi
    [[ $(awk -F '\t' 'NR == 2 {print $3}' "$log") == "$keys" ]] || return 1
    grep -Fq $'\trotated\t' "$log" && no_plain "$BEFORE" && no_plain "$after" && [[ ! -e $TENANT_STATE_DIR/.lock ]]
}
failure_rolls_back() {
    local class=$1 mode=${2:-smoke} after
    prepare "$class" || return 1
    if [[ $class == unused ]]; then : > "$ROTATE_FX/fail-encrypt-once"
    else : > "$ROTATE_FX/fail-$mode-once"; fi
    expect_exit 1 rotate "$class" --apply || return 1
    after=$(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") || return 1
    [[ $after == "$BEFORE" && $(sha256sum "$TENANT_STATE_DIR/secrets/sample.env.age" | cut -d' ' -f1) == "$STORE_HASH" ]] || return 1
    grep -Fq $'\trolled-back\t' "$TENANT_STATE_DIR/history/sample.secrets.tsv" || return 1
    if [[ $class != unused ]]; then
        local recreations=2
        [[ $mode != alter ]] || recreations=0
        [[ $(grep -c ' up -d --no-deps --force-recreate ' "$ROTATE_FX/calls.log") == "$recreations" ]] || return 1
        if [[ $mode != alter ]]; then
            [[ $(tail -n 3 "$ROTATE_FX/smoke.hashes") == "$(printf 'JWT_SECRET=%s\nNAKAMA_SERVER_KEY=%s\nTRANSPORT_KEY=%s' "$(hash "${PREVIOUS[JWT_SECRET]}")" "$(hash "${PREVIOUS[NAKAMA_SERVER_KEY]}")" "$(hash "${PREVIOUS[TRANSPORT_KEY]}")")" ]] || return 1
        fi
    fi
    if [[ $class == database ]]; then
        [[ $(cat "$ROTATE_FX/db-nakama.hash") == "$(hash "${PREVIOUS[POSTGRES_PASSWORD]}")" &&
           $(cat "$ROTATE_FX/db-game.hash") == "$(hash "${PREVIOUS[POSTGRES_GAME_PASSWORD]}")" &&
           $(cat "$ROTATE_FX/db-gamestate.hash") == "$(hash "${PREVIOUS[POSTGRES_GAME_APP_PASSWORD]}")" ]] || return 1
    fi
    if [[ $class == tls ]]; then
        [[ $(sha256sum "$TENANT_STATE_DIR/tls/sample/tls.crt" | cut -d' ' -f1) == "$CERT_HASH" &&
           $(decrypt "$TENANT_STATE_DIR/tls/sample/tls.key.age" | sha256sum | cut -d' ' -f1) == "$TLS_KEY_HASH" &&
           $(sha256sum "$TENANT_RUNTIME_DIR/sample/tls/tls.crt" | cut -d' ' -f1) == "$CERT_HASH" ]] || return 1
    fi
    no_plain "$BEFORE" && [[ ! -e $TENANT_STATE_DIR/.lock && -z $(find "$TENANT_STATE_DIR" -name '.rotation.*' -print) ]]
}
client_release_required() {
    local class=$1 before
    prepare "$class" || return 1
    before=$(snapshot)
    expect_exit 2 bash "$TENANT" rotate sample "$class" --apply || return 1
    grep -Fq -- '--client-release' "$ROTATE_FX/stderr" && [[ $(snapshot) == "$before" && ! -s $ROTATE_FX/calls.log ]]
}
legacy_refused() {
    prepare token || return 1
    printf 'JWT_SECRET=legacy-plaintext-value\n' >> "$TENANT_STATE_DIR/env/sample.env"
    expect_exit 1 rotate token --apply || return 1
    grep -Fq 'tenant.sh secrets-migrate sample --apply' "$ROTATE_FX/stderr" && [[ ! -s $ROTATE_FX/calls.log ]]
}
prepare_failure_keeps_running_stack() {
    prepare tls || return 1
    (
        source "$DEPLOY/tenant/lib.sh"; APPLY=1; tenant_setup sample
        tenant_secrets_load; tenant_runtime_secrets_prepare; tenant_runtime_tls_prepare
        TENANT_RUNTIME_KEEP=1
    ) || return 1
    local inode key_before cert_before
    inode=$(stat -c %i "$TENANT_RUNTIME_DIR/sample")
    key_before=$(sha256sum "$TENANT_RUNTIME_DIR/sample/tls/tls.key")
    cert_before=$(sha256sum "$TENANT_RUNTIME_DIR/sample/tls/tls.crt")
    touch "$ROTATE_FX/fail-tls-chown"
    expect_exit 1 rotate tls --apply || return 1
    [[ $(stat -c %i "$TENANT_RUNTIME_DIR/sample") == "$inode" &&
       $(sha256sum "$TENANT_RUNTIME_DIR/sample/tls/tls.key") == "$key_before" &&
       $(sha256sum "$TENANT_RUNTIME_DIR/sample/tls/tls.crt") == "$cert_before" &&
       $(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") == "$BEFORE" ]] || return 1
    ! grep -Fq ' up -d ' "$ROTATE_FX/calls.log" && grep -Fq $'\trolled-back\t' "$TENANT_STATE_DIR/history/sample.secrets.tsv"
}
# Rewrite the store without ANALYTICS_PLAYER_KEY (drop) or with the value in
# ROTATE_FX_ANALYTICS_VALUE (set). The value travels in the environment only.
rewrite_analytics_key() {
    # shellcheck disable=SC2034 # APPLY and TENANT_SECRETS are read by the sourced library.
    (source "$DEPLOY/tenant/lib.sh"; APPLY=1; tenant_setup sample; tenant_secrets_load
        if [[ $1 == drop ]]; then unset 'TENANT_SECRETS[ANALYTICS_PLAYER_KEY]'
        else TENANT_SECRETS[ANALYTICS_PLAYER_KEY]=$ROTATE_FX_ANALYTICS_VALUE; fi
        tenant_secrets_write "$(tenant_secrets_path)") > /dev/null 2>&1
}
analytics_class_refused() {
    local before
    prepare token || return 1
    before=$(snapshot)
    expect_exit 2 bash "$TENANT" rotate sample analytics --apply || return 1
    expect_exit 2 bash "$TENANT" rotate sample analytics || return 1
    grep -Fq 'Usage:' "$ROTATE_FX/stderr" && [[ $(snapshot) == "$before" && ! -s $ROTATE_FX/calls.log ]] &&
        [[ $(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") == "$BEFORE" ]]
}
legacy_store_rotates() {
    local after
    prepare token || return 1
    [[ ${PREVIOUS[ANALYTICS_PLAYER_KEY]:-} =~ ^[0-9a-f]{64}$ ]] || return 1
    rewrite_analytics_key drop || return 1
    expect_exit 0 rotate token --apply || return 1
    after=$(decrypt "$TENANT_STATE_DIR/secrets/sample.env.age") || return 1
    # Rotation never adds the key (secrets-migrate does) and publishes an empty
    # runtime file, so the Compose bind mount source exists.
    [[ $after != *ANALYTICS_PLAYER_KEY=* && -f $TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY &&
       ! -s $TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY &&
       $(stat -c %a "$TENANT_RUNTIME_DIR/sample/secrets/ANALYTICS_PLAYER_KEY") == 400 ]] || return 1
    grep -Fq ' up -d --no-deps --force-recreate nakama gateway gameserver-dotnet' "$ROTATE_FX/calls.log"
}
malformed_key_refused() {
    local value before
    prepare token || return 1
    value=$(openssl rand -hex 32 | tr 'a-f' 'A-F')
    ROTATE_FX_ANALYTICS_VALUE=${value}X rewrite_analytics_key set || return 1
    before=$(snapshot)
    expect_exit 1 rotate token --apply || return 1
    grep -Fq 'ANALYTICS_PLAYER_KEY is not 64 lowercase hex characters' "$ROTATE_FX/stderr" &&
        ! grep -Fq -- "$value" "$ROTATE_FX/stdout" "$ROTATE_FX/stderr" &&
        [[ $(snapshot) == "$before" && ! -s $ROTATE_FX/calls.log && ! -e $TENANT_STATE_DIR/.lock ]]
}
run_case 'TLS prepare failure before compose preserves the running stack and never recreates it' prepare_failure_keeps_running_stack
run_case 'analytics class is not rotatable in v0 (usage exit 2, nothing changed)' analytics_class_refused
run_case 'legacy store without ANALYTICS_PLAYER_KEY rotates and publishes an empty runtime file' legacy_store_rotates
run_case 'malformed stored ANALYTICS_PLAYER_KEY stops rotation without printing it' malformed_key_refused
for class in database redis token nakama client unused tls; do
    run_case "$class dry run needs no identity, decrypts nothing and changes nothing" dry_run "$class"
    run_case "$class apply changes only its keys, verifies new credentials and logs names only" apply_class "$class"
    run_case "$class failure restores ciphertext, dependent services and old credentials" failure_rolls_back "$class"
done
run_case 'database partial ALTER ROLE failure restores every old role' failure_rolls_back database alter
run_case 'recreation failure restores the store and recreates again' failure_rolls_back token compose
run_case 'health failure restores the store and verifies old credentials' failure_rolls_back redis health
run_case 'client values require an explicit coordinated release' client_release_required client
run_case 'TLS pin changes require an explicit coordinated release' client_release_required tls
run_case 'legacy plaintext rotation refuses with a migration hint' legacy_refused
if ((failures || cases == 0)); then printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1; fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
