#!/usr/bin/env bash
# Offline contract tests for `tenant.sh deploy` and `tenant.sh history`.
# Every docker, curl and go call goes to a shim on PATH that answers from fixture files
# under mktemp; nothing real is started or pulled.
# Run from the repository root: bash backend/deploy/tests/tenant/deploy_test.sh
# tenant_test.sh runs this file as one case; both print RESULT=PASS (N cases, 0 failures).
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
TENANT=$DEPLOY/tenant/tenant.sh
DEPLOY_VERB=$DEPLOY/tenant/deploy-tenant.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export TENANT_STATE_DIR=$WORK/state TENANT_PREFLIGHT=skip TENANT_DEPLOY_ROOT=$WORK/deploy
export TENANT_DEPLOY_POLL=0 TENANT_LOCK_TIMEOUT=0
export FX=$WORK/fx FX_PROJECT=rpg-t-alpha
unset TENANT_ENVIRONMENTS_TSV TENANT_ENV_EXAMPLE TENANT_DEPLOY_TIMEOUT TENANT_IMAGE_KEEP TENANT_SMOKE_TIMEOUT TENANT_SMOKE_FLAGS TENANT_SMOKETEST_BIN SMOKE_SEALED SMOKE_ENCODING
mkdir "$WORK/bin" || exit 1
source "$HERE/fake-age.sh"
tenant_test_secrets_setup "$WORK" || exit 1
SOURCE_DEPLOY=$DEPLOY
DEPLOY=$WORK/fixture/backend/deploy
mkdir -p "$DEPLOY/tenant" "$DEPLOY/../smoketest"
cp "$SOURCE_DEPLOY/tenant/"{tenant.sh,lib.sh,secrets.sh,smoke.sh,deploy-tenant.sh,compose.runtime-tls.yml,compose.runtime-secrets.yml,compose.logs.yml,tenant-secret-entrypoint.sh} "$DEPLOY/tenant/" || exit 1
cp "$SOURCE_DEPLOY/"{.env.example,environments.tsv,internal-ports.sh} "$DEPLOY/" || exit 1
TENANT=$DEPLOY/tenant/tenant.sh
DEPLOY_VERB=$DEPLOY/tenant/deploy-tenant.sh

# ---------------------------------------------------------------- shims ---
# Fixture files (all under $FX, rebuilt by new_case):
#   calls.log            every docker/curl/go call, one line each
#   images.tsv           ref<TAB>id of local images (an id maps to itself)
#   container-<project>  cid<TAB>image-ref<TAB>image-id<TAB>state of the game server container
#   pull-ok-<n>          `docker pull` of the ref listed inside succeeds and adds id from line 2
#   unhealthy-ids        image ids whose container never gets a heartbeat or /status
#   smoke-fail-ids       image ids whose smoketest fails
#   ancestor.list        refs that still have a container (docker ps -a --filter ancestor)
#   stop-fail, up-fail, rm-fail   make that command fail
#   arm-up-fail          the smoketest fails and makes every later `compose up` fail
#   compose-env.log      one line per compose call that had GAMESERVER_IMAGE in its environment
#   smoke-secrets.log    hashes of credentials received by smoke
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
printf 'docker %s\n' "$*" >> "$FX/calls.log"
lookup() { awk -F '\t' -v r="$1" '$1 == r { print $2; f = 1; exit } END { exit !f }' "$FX/images.tsv"; }
case "${1:-}" in
    image)
        case "${2:-}" in
            inspect) lookup "${@: -1}" || exit 1 ;;
            rm) [[ ! -e $FX/rm-fail ]] || exit 1
                ref=${3:-}
                awk -F '\t' -v r="$ref" '$1 != r' "$FX/images.tsv" > "$FX/images.tmp" && mv "$FX/images.tmp" "$FX/images.tsv" ;;
            *) exit 99 ;;
        esac ;;
    pull)
        ref=${2:-}
        for f in "$FX"/pull-ok-*; do
            [[ -f $f ]] || continue
            if [[ $(sed -n 1p "$f") == "$ref" ]]; then
                printf '%s\t%s\n' "$ref" "$(sed -n 2p "$f")" >> "$FX/images.tsv"
                exit 0
            fi
        done
        exit 1 ;;
    inspect)
        if [[ ${2:-} != --format ]]; then
            echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]'
            exit 0
        fi
        fmt=${3:-} cid=${4:-}
        for f in "$FX"/container-*; do
            [[ -f $f ]] || continue
            IFS=$'\t' read -r c ref id state < "$f"
            [[ $c == "$cid" ]] || continue
            case "$fmt" in
                *Config.Image*) printf '%s\t%s\n' "$ref" "$id" ;;
                *State.Status*) printf '%s\t%s\n' "$state" "$id" ;;
            esac
            exit 0
        done
        exit 1 ;;
    ps)
        if [[ ${2:-} == -a ]]; then
            ref=
            for a in "$@"; do case "$a" in ancestor=*) ref=${a#ancestor=} ;; esac; done
            if [[ -f $FX/ancestor.list ]] && grep -Fxq -- "$ref" "$FX/ancestor.list"; then printf 'deadbeef\n'; fi
        fi ;;
    compose)
        case " $* " in
            *" config --environment "*) echo BIND_INTERNAL=127.0.0.1; exit 0 ;;
            *" config --format json "*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}'; exit 0 ;;
        esac
        [[ -z ${GAMESERVER_IMAGE+x} ]] || printf 'compose call saw GAMESERVER_IMAGE
' >> "$FX/compose-env.log"
        project='' envfile='' sub='' prev=''
        for a in "$@"; do
            case "$prev" in -p) project=$a ;; --env-file) envfile=$a ;; esac
            if [[ -z $sub ]]; then case "$a" in ps|stop|up|exec) sub=$a ;; esac; fi
            prev=$a
        done
        [[ ! -v JWT_SECRET && ! -v REDIS_PASSWORD ]] || exit 71
        [[ -s $TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET ]] || exit 72
        value=$(cat "$TENANT_RUNTIME_SECRETS_DIR/JWT_SECRET")
        [[ $(printf '%s' "$value" | sha256sum | cut -d' ' -f1) == "$(cat "$FX/expected-jwt.hash")" ]] || exit 72
        for a in "$@"; do [[ $a != *"$value"* ]] || exit 73; done
        if [[ -n ${TLS_DIR:-} ]]; then
            [[ $TLS_DIR == "$TENANT_RUNTIME_DIR/alpha/tls" && -s $TLS_DIR/tls.key ]] || exit 74
        fi
        cfile=$FX/container-$project
        case "$sub" in
            ps) [[ ! -f $cfile ]] || cut -f1 "$cfile" ;;
            stop)
                [[ ! -e $FX/stop-fail ]] || exit 1
                if [[ -f $cfile ]]; then
                    IFS=$'\t' read -r c ref id state < "$cfile"
                    printf '%s\t%s\t%s\texited\n' "$c" "$ref" "$id" > "$cfile"
                fi ;;
            up)
                [[ ! -e $FX/up-fail ]] || exit 1
                ref=$(awk -F= '/^GAMESERVER_IMAGE=/ { v = $0; sub(/^GAMESERVER_IMAGE=/, "", v); sub(/\r$/, "", v); val = v } END { print val }' "$envfile")
                [[ -n $ref ]] || ref=rpg-mmo/gameserver-dotnet:dev
                id=$(lookup "$ref") || exit 1
                printf 'cid-%s\t%s\t%s\trunning\n' "$RANDOM" "$ref" "$id" > "$cfile" ;;
            exec)
                if [[ -f $cfile ]]; then
                    IFS=$'\t' read -r c ref id state < "$cfile"
                    if [[ $state == running ]] && ! grep -Fxq -- "$id" "$FX/unhealthy-ids" 2> /dev/null; then printf '10.0.0.1:9000\n'; fi
                fi ;;
            *) exit 99 ;;
        esac ;;
    *) exit 99 ;;
esac
exit 0
SHIM
cat > "$WORK/bin/curl" <<'SHIM'
#!/usr/bin/env bash
printf 'curl %s\n' "$*" >> "$FX/calls.log"
cfile=$FX/container-$FX_PROJECT
[[ -f $cfile ]] || exit 7
IFS=$'\t' read -r c ref id state < "$cfile"
[[ $state == running ]] || exit 7
! grep -Fxq -- "$id" "$FX/unhealthy-ids" 2> /dev/null || exit 22
exit 0
SHIM
cat > "$WORK/bin/go" <<'SHIM'
#!/usr/bin/env bash
printf '%s cwd=%s %s\n' "${0##*/}" "$(basename -- "$(pwd)")" "$*" >> "$FX/calls.log"
printf 'SMOKE_SEALED=%s SMOKE_ENCODING=%s\n' "${SMOKE_SEALED-unset}" "${SMOKE_ENCODING-unset}" >> "$FX/smoke-env.log"
for key in JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY; do
    printf '%s=%s\n' "$key" "$(printf '%s' "${!key-unset}" | sha256sum | cut -d' ' -f1)" >> "$FX/smoke-secrets.log"
done
[[ ! -e $FX/arm-up-fail ]] || { : > "$FX/up-fail"; exit 1; }
IFS=$'\t' read -r c ref id state < "$FX/container-$FX_PROJECT" || exit 1
! grep -Fxq -- "$id" "$FX/smoke-fail-ids" 2> /dev/null || { echo 'smoketest: scenario failed' >&2; exit 1; }
exit 0
SHIM
cat > "$WORK/bin/chown" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == 65532:65532 ]]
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
chmod +x "$WORK/bin/docker" "$WORK/bin/curl" "$WORK/bin/go" "$WORK/bin/chown" "$WORK/bin/sudo" || exit 1
export PATH=$WORK/bin:$PATH

# -------------------------------------------------------------- fixtures ---
OLD=rpg/gs:v1 OLD_ID=sha256:old NEW=rpg/gs:v2 NEW_ID=sha256:new
TENANT_JWT=fixture-tenant-jwt-561 TENANT_NAKAMA=fixture-tenant-nakama-561 TENANT_TRANSPORT=fixture-tenant-transport-561
PORTS_ALPHA=20100,20101,20102,20103,20104,20105,20106,20107,20108,20109,20110,20111,20112,20113,20114,20115,20116,20117
PORTS_BRAVO=20300,20301,20302,20303,20304,20305,20306,20307,20308,20309,20310,20311,20312,20313,20314,20315,20316,20317
REG_HEADER=$'environment\tdeploy_dir\tcompose_project\tname_prefix\tports'
ENV_ALPHA="$WORK/state/env/alpha.env"
HIST_ALPHA="$WORK/state/history/alpha.tsv"
CALLS=$FX/calls.log

add_image() { printf '%s\t%s\n' "$1" "$2" >> "$FX/images.tsv"; }
set_container() { printf 'cid-%s\t%s\t%s\t%s\n' "$RANDOM" "$2" "$3" "${4:-running}" > "$FX/container-$1"; }
write_env() { # ID IMAGE-LINE(or empty) PORT-BASE
    local id=$1 image=$2 base=$3
    {
        printf '# tenant %s\n' "$id"
        printf 'COMPOSE_PROJECT_NAME=rpg-t-%s\n' "$id"
        printf 'GATEWAY_CONTAINER_PORT=%d\nGAMESERVER_METRICS_PORT=%d\nNAKAMA_HTTP_PORT=%d\n' "$base" "$((base+3))" "$((base+8))"
        printf 'GAMESERVER_MAP_ID=map_01\n'
        printf '# JWT_SECRET: encrypted in state/secrets/%s.env.age\n' "$id"
        [[ -z $image ]] || printf 'GAMESERVER_IMAGE=%s\n' "$image"
        printf 'GRAFANA_PORT=%d\n# trailing comment\n' "$((base+11))"
    } > "$WORK/state/env/$id.env"
    (
        source "$DEPLOY/tenant/lib.sh"
        APPLY=1; tenant_setup "$id"
        while IFS= read -r key; do TENANT_SECRETS[$key]="fixture-${id}-${key}-561"; done < <(tenant_secret_keys)
        TENANT_SECRETS[JWT_SECRET]=$TENANT_JWT
        TENANT_SECRETS[NAKAMA_SERVER_KEY]=$TENANT_NAKAMA
        TENANT_SECRETS[TRANSPORT_KEY]=$TENANT_TRANSPORT
        # 64 lowercase hex, as provisioning generates; distinct per tenant.
        TENANT_SECRETS[ANALYTICS_PLAYER_KEY]=$(printf 'analytics-%s-561' "$id" | sha256sum | cut -c1-64)
        tenant_secrets_write "$(tenant_secrets_path)"
    ) || return 1
}
add_tenant() { # ID PORTS BASE IMAGE
    printf 'tenant-%s\t%s/%s\trpg-t-%s\trpgt-%s\t%s\n' "$1" "$TENANT_DEPLOY_ROOT" "$1" "$1" "$1" "$2" >> "$WORK/state/tenants.tsv"
    write_env "$1" "$4" "$3"
}
new_case() {
    rm -rf -- "$WORK/state" "$FX" "$TENANT_RUNTIME_DIR"
    mkdir -p "$WORK/state/env" "$WORK/state/history" "$FX" || return 1
    : > "$FX/images.tsv"
    : > "$CALLS"
    printf '%s' "$TENANT_JWT" | sha256sum | cut -d' ' -f1 > "$FX/expected-jwt.hash"
    printf '%s\n' "$REG_HEADER" > "$WORK/state/tenants.tsv"
    add_tenant alpha "$PORTS_ALPHA" 20100 "$OLD"
    add_image "$OLD" "$OLD_ID"; add_image "$OLD_ID" "$OLD_ID"
    add_image "$NEW" "$NEW_ID"; add_image "$NEW_ID" "$NEW_ID"
    set_container "$FX_PROJECT" "$OLD" "$OLD_ID"
    cp "$ENV_ALPHA" "$WORK/env.orig"
}
seed_row() { # TENANT FROM TO RESULT REASON
    local file=$WORK/state/history/$1.tsv
    [[ -s $file ]] || printf 'time\ttenant\tfrom_image\tto_image\tresult\treason\n' > "$file"
    printf '2026-01-01T00:00:00Z\t%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$4" "${5:-seeded}" >> "$file"
}
snapshot() {
    (cd "$WORK/state" && find . -print | sort && find . -type f -print0 | sort -z | xargs -0 -r sha256sum)
}
run_exit() { # EXPECTED CMD...
    local expected=$1 actual
    shift
    "$@" > "$WORK/stdout" 2> "$WORK/stderr"
    actual=$?
    [[ $actual == "$expected" ]] || { printf '    expected exit %s, got %s\n    stderr: %s\n' "$expected" "$actual" "$(head -c 400 "$WORK/stderr")"; return 1; }
}
deploy() { bash "$TENANT" deploy alpha --image "$@"; }
hist_field() { awk -F '\t' -v r="$1" -v c="$2" 'NR == r { print $c }' "$HIST_ALPHA"; }
hist_rows() { awk 'END { print NR - 1 }' "$HIST_ALPHA"; }
no_calls() { [[ ! -s $CALLS ]]; }
no_lock() { [[ ! -d $WORK/state/.lock ]]; }
call_count() { grep -c -- "$1" "$CALLS" || true; }
container_id() { awk -F '\t' '{ print $3 }' "$FX/container-$FX_PROJECT"; }
container_state() { awk -F '\t' '{ print $4 }' "$FX/container-$FX_PROJECT"; }

# ----------------------------------------------------------------- cases ---
good_image_live() {
    new_case || return 1
    run_exit 0 deploy "$NEW" --apply || return 1
    grep -q "^APPLIED: gameserver-dotnet live on $NEW$" "$WORK/stdout" || return 1
    # env: only the image line changed, every other line byte for byte
    sed "s#^GAMESERVER_IMAGE=.*#GAMESERVER_IMAGE=$NEW#" "$WORK/env.orig" | cmp -s - "$ENV_ALPHA" || return 1
    [[ $(container_id) == "$NEW_ID" && $(container_state) == running ]] || return 1
    [[ $(hist_rows) == 1 && $(hist_field 2 2) == alpha && $(hist_field 2 3) == "$OLD" && $(hist_field 2 4) == "$NEW" && $(hist_field 2 5) == live ]] || return 1
    [[ $(head -1 "$HIST_ALPHA") == $'time\ttenant\tfrom_image\tto_image\tresult\treason' ]] || return 1
    [[ $(hist_field 2 1) =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ ]] || return 1
    no_lock || return 1
    # graceful stop (no -t) comes before the start; every command was printed
    local stop_line up_line
    stop_line=$(grep -n -- ' stop gameserver-dotnet$' "$CALLS" | head -1 | cut -d: -f1)
    up_line=$(grep -n -- ' up -d --no-deps gameserver-dotnet$' "$CALLS" | head -1 | cut -d: -f1)
    [[ -n $stop_line && -n $up_line && $stop_line -lt $up_line ]] || return 1
    ! grep -Eq -- ' stop (-t|--timeout)' "$CALLS" || return 1
    grep -Fq 'stop gameserver-dotnet' "$WORK/stdout" && grep -Fq 'up -d --no-deps gameserver-dotnet' "$WORK/stdout" || return 1
    # health checks and smoketest ran against the tenant's own ports
    grep -Fq 'hget servers:id:gs-dotnet-map_01 addr' "$CALLS" || return 1
    grep -Fxq 'curl -fsS --max-time 5 http://127.0.0.1:20103/status' "$CALLS" || return 1
    grep -Fxq 'go cwd=smoketest run ./cmd/smoketest -nakama-url http://localhost:20108 -gateway-addr :20100 -map-id map_01' "$CALLS" || return 1
}

pull_then_live() {
    new_case || return 1
    printf 'rpg/gs:v3\nsha256:three\n' > "$FX/pull-ok-1"
    run_exit 0 deploy rpg/gs:v3 --apply || return 1
    grep -Fq 'docker pull rpg/gs:v3' "$CALLS" || return 1
    [[ $(hist_field 2 5) == live && $(hist_field 2 4) == rpg/gs:v3 && $(container_id) == sha256:three ]] || return 1
    grep -Fxq 'GAMESERVER_IMAGE=rpg/gs:v3' "$ENV_ALPHA"
}

already_live() {
    new_case || return 1
    run_exit 0 deploy "$OLD" --apply || return 1
    grep -Fxq "NO CHANGE: $OLD already live" "$WORK/stdout" || return 1
    [[ ! -e $HIST_ALPHA ]] && cmp -s "$WORK/env.orig" "$ENV_ALPHA" || return 1
    [[ $(call_count ' stop ') == 0 && $(call_count ' up ') == 0 ]] && no_lock
}

rollback_case() { # health|smoke
    local mode=$1
    new_case || return 1
    if [[ $mode == health ]]; then printf '%s\n' "$NEW_ID" > "$FX/unhealthy-ids"; else printf '%s\n' "$NEW_ID" > "$FX/smoke-fail-ids"; fi
    run_exit 1 deploy "$NEW" --apply || return 1
    grep -q 'ROLLED BACK' "$WORK/stderr" || return 1
    # old image serves again and the env file is byte-identical to the original
    cmp -s "$WORK/env.orig" "$ENV_ALPHA" || return 1
    [[ $(container_id) == "$OLD_ID" && $(container_state) == running ]] || return 1
    [[ $(hist_rows) == 1 && $(hist_field 2 3) == "$OLD" && $(hist_field 2 4) == "$NEW" && $(hist_field 2 5) == rolled-back ]] || return 1
    # rollback re-ran the health checks and never pruned anything
    [[ $(call_count ' stop gameserver-dotnet$') == 2 && $(call_count ' up -d --no-deps gameserver-dotnet$') == 2 ]] || return 1
    [[ $(call_count 'docker image rm') == 0 ]] || return 1
    no_lock || return 1
    if [[ $mode == health ]]; then
        [[ $(call_count '^go ') == 0 ]] && grep -q 'health:' <<< "$(hist_field 2 6)" || return 1
    else
        [[ $(call_count '^go ') == 1 ]] && grep -q 'smoketest' <<< "$(hist_field 2 6)" || return 1
    fi
}

failed_rollback() {
    new_case || return 1
    printf '%s\n%s\n' "$NEW_ID" "$OLD_ID" > "$FX/unhealthy-ids"
    run_exit 1 deploy "$NEW" --apply || return 1
    grep -q 'ROLLBACK FAILED' "$WORK/stderr" && grep -q 'alpha' "$WORK/stderr" && grep -Fq "$NEW" "$WORK/stderr" && grep -Fq "$OLD" "$WORK/stderr" || return 1
    [[ $(hist_rows) == 1 && $(hist_field 2 5) == failed-rollback && $(hist_field 2 3) == "$OLD" && $(hist_field 2 4) == "$NEW" ]] || return 1
    ! grep -q 'ROLLED BACK' "$WORK/stderr" || return 1
    no_lock
}

failed_rollback_up() {
    # the previous image cannot be started again: the smoketest fails and arms a failing `compose up`
    new_case || return 1
    : > "$FX/arm-up-fail"
    run_exit 1 deploy "$NEW" --apply || return 1
    grep -q 'ROLLBACK FAILED' "$WORK/stderr" && [[ $(hist_field 2 5) == failed-rollback ]] &&
        grep -q 'rollback: compose up failed' <<< "$(hist_field 2 6)" && no_lock
}

pull_failure_aborts() {
    new_case || return 1
    run_exit 1 deploy rpg/gs:missing --apply || return 1
    grep -q 'not found and pull failed' "$WORK/stderr" || return 1
    cmp -s "$WORK/env.orig" "$ENV_ALPHA" || return 1
    [[ $(hist_rows) == 1 && $(hist_field 2 5) == aborted && $(hist_field 2 4) == rpg/gs:missing ]] || return 1
    grep -q 'image not found and pull failed' <<< "$(hist_field 2 6)" || return 1
    [[ $(call_count ' stop ') == 0 && $(call_count ' up ') == 0 && $(container_id) == "$OLD_ID" && $(container_state) == running ]] && no_lock
}

stop_failure_aborts() {
    new_case || return 1
    : > "$FX/stop-fail"
    run_exit 1 deploy "$NEW" --apply || return 1
    cmp -s "$WORK/env.orig" "$ENV_ALPHA" || return 1
    [[ $(hist_field 2 5) == aborted ]] && grep -q 'graceful stop failed' <<< "$(hist_field 2 6)" || return 1
    # it tried to bring the old state back
    [[ $(call_count ' up -d --no-deps gameserver-dotnet$') == 1 && $(container_state) == running && $(container_id) == "$OLD_ID" ]] && no_lock
}

dry_run_changes_nothing() {
    new_case || return 1
    local before after
    before=$(snapshot)
    run_exit 0 deploy "$NEW" || return 1
    after=$(snapshot)
    [[ $before == "$after" ]] && no_calls && [[ ! -e $WORK/state/history/alpha.tsv ]] && no_lock || return 1
    grep -Fxq 'DRY RUN: nothing executed (re-run with --apply)' "$WORK/stdout" || return 1
    grep -Fq "docker pull $NEW" "$WORK/stdout" && grep -Fq ' stop gameserver-dotnet' "$WORK/stdout" &&
        grep -Fq ' up -d --no-deps gameserver-dotnet' "$WORK/stdout" && grep -Fq 'servers:id:gs-dotnet-map_01' "$WORK/stdout" &&
        grep -Fq '/status' "$WORK/stdout" && grep -Fq './cmd/smoketest' "$WORK/stdout"
}

dry_run_by_delegation_identical() {
    new_case || return 1
    run_exit 0 bash "$DEPLOY_VERB" alpha --image "$NEW" || return 1
    cp "$WORK/stdout" "$WORK/out.direct"
    run_exit 0 deploy "$NEW" || return 1
    cmp -s "$WORK/out.direct" "$WORK/stdout" && no_calls
}

concurrent_blocked() {
    new_case || return 1
    mkdir -p "$WORK/state/.lock" && printf '%s\n' 4242 > "$WORK/state/.lock/pid" || return 1
    local before after
    before=$(snapshot)
    run_exit 1 deploy "$NEW" --apply || return 1
    after=$(snapshot)
    [[ $before == "$after" ]] && grep -q 'locked by another operation' "$WORK/stderr" && no_calls || return 1
    [[ $(cat "$WORK/state/.lock/pid") == 4242 && ! -e $HIST_ALPHA ]]
}

seed_images() { local n; : > "$FX/images.tsv"; for n in "$@"; do add_image "rpg/gs:v$n" "sha256:v$n"; add_image "sha256:v$n" "sha256:v$n"; done; }
use_running() { # N: tenant alpha runs rpg/gs:vN
    sed -i "s#^GAMESERVER_IMAGE=.*#GAMESERVER_IMAGE=rpg/gs:v$1#" "$ENV_ALPHA"
    set_container "$FX_PROJECT" "rpg/gs:v$1" "sha256:v$1"
}
rm_targets() { grep '^docker image rm ' "$CALLS" | sed 's/^docker image rm //' | sort | tr '\n' ' '; }

retention_keeps_last_n() {
    new_case || return 1
    seed_images 0 1 2 3 4 5
    use_running 4
    local n
    for n in 0 1 2 3; do seed_row alpha "rpg/gs:v$n" "rpg/gs:v$((n+1))" live; done
    TENANT_IMAGE_KEEP=2 run_exit 0 deploy rpg/gs:v5 --apply || return 1
    # kept: v5 and v4 (last two live); everything older goes
    [[ $(rm_targets) == 'rpg/gs:v0 rpg/gs:v1 rpg/gs:v2 rpg/gs:v3 ' ]] || { printf '    removed: %s\n' "$(rm_targets)"; return 1; }
    grep -Fq 'docker image rm rpg/gs:v0' "$WORK/stdout" || return 1
    [[ $(hist_field "$(($(hist_rows)+1))" 5) == live ]]
}

retention_default_is_three() {
    new_case || return 1
    seed_images 1 2 3 4
    use_running 3
    seed_row alpha '' rpg/gs:v1 live
    seed_row alpha rpg/gs:v1 rpg/gs:v2 live
    seed_row alpha rpg/gs:v2 rpg/gs:v3 live
    run_exit 0 deploy rpg/gs:v4 --apply || return 1
    # kept: v4 v3 v2
    [[ $(rm_targets) == 'rpg/gs:v1 ' ]] || { printf '    removed: %s\n' "$(rm_targets)"; return 1; }
}

retention_spares_other_tenants() {
    new_case || return 1
    seed_images 0 1 2 3 4 5
    use_running 4
    local n
    for n in 0 1 2 3; do seed_row alpha "rpg/gs:v$n" "rpg/gs:v$((n+1))" live; done
    add_tenant bravo "$PORTS_BRAVO" 20300 rpg/gs:v2       # bravo runs v2
    seed_row bravo '' rpg/gs:v3 live                      # bravo keeps v3
    printf 'rpg/gs:v1\n' > "$FX/ancestor.list"            # a container still uses v1
    TENANT_IMAGE_KEEP=2 run_exit 0 deploy rpg/gs:v5 --apply || return 1
    [[ $(rm_targets) == 'rpg/gs:v0 ' ]] || { printf '    removed: %s\n' "$(rm_targets)"; return 1; }
    grep -Fq 'Keeping rpg/gs:v1' "$WORK/stdout"
}

retention_spares_default_image() {
    new_case || return 1
    local dflt=rpg-mmo/gameserver-dotnet:dev
    seed_images 1 2 3 4 5
    add_image "$dflt" sha256:dflt; add_image sha256:dflt sha256:dflt
    use_running 4
    seed_row alpha "$dflt" rpg/gs:v1 live
    seed_row alpha rpg/gs:v1 rpg/gs:v2 live
    seed_row alpha rpg/gs:v2 rpg/gs:v3 live
    seed_row alpha rpg/gs:v3 rpg/gs:v4 live
    TENANT_IMAGE_KEEP=1 run_exit 0 deploy rpg/gs:v5 --apply || return 1
    # the default image is in the history and outside the kept list, yet never removed
    [[ $(rm_targets) == 'rpg/gs:v1 rpg/gs:v2 rpg/gs:v3 ' ]] || { printf '    removed: %s
' "$(rm_targets)"; return 1; }
    ! grep -Fq "docker image rm $dflt" "$CALLS"
}

retention_spares_other_tenant_env_image() {
    new_case || return 1
    seed_images 1 2 3 4 5
    use_running 4
    seed_row alpha rpg/gs:v1 rpg/gs:v2 live
    seed_row alpha rpg/gs:v2 rpg/gs:v3 live
    seed_row alpha rpg/gs:v3 rpg/gs:v4 live
    add_tenant bravo "$PORTS_BRAVO" 20300 rpg/gs:v2       # bravo's env file names v2, bravo has no history
    TENANT_IMAGE_KEEP=1 run_exit 0 deploy rpg/gs:v5 --apply || return 1
    [[ $(rm_targets) == 'rpg/gs:v1 rpg/gs:v3 ' ]] || { printf '    removed: %s
' "$(rm_targets)"; return 1; }
}

retention_spares_environments_tsv_image() {
    new_case || return 1
    seed_images 1 2 3 4 5
    use_running 4
    seed_row alpha rpg/gs:v1 rpg/gs:v2 live
    seed_row alpha rpg/gs:v2 rpg/gs:v3 live
    seed_row alpha rpg/gs:v3 rpg/gs:v4 live
    # a copy of environments.tsv whose dev deploy dir holds an .env that names v2
    local envdir=$WORK/envdir/dev
    mkdir -p "$envdir/backend/deploy" || return 1
    printf 'POSTGRES_PASSWORD=do-not-print
GAMESERVER_IMAGE=rpg/gs:v2
' > "$envdir/backend/deploy/.env"
    awk -F '	' -v d="$envdir" 'BEGIN { OFS = FS } $1 == "dev" { $2 = d } { print }' "$DEPLOY/environments.tsv" > "$WORK/environments.tsv"
    TENANT_ENVIRONMENTS_TSV=$WORK/environments.tsv TENANT_IMAGE_KEEP=1 run_exit 0 deploy rpg/gs:v5 --apply || return 1
    [[ $(rm_targets) == 'rpg/gs:v1 rpg/gs:v3 ' ]] || { printf '    removed: %s
' "$(rm_targets)"; return 1; }
    ! grep -Fq 'do-not-print' "$WORK/stdout" "$WORK/stderr"
}

exported_image_env_is_ignored() {
    new_case || return 1
    GAMESERVER_IMAGE=rpg/gs:other run_exit 0 deploy "$NEW" --apply || return 1
    grep -Fq 'NOTE: GAMESERVER_IMAGE is set in this shell' "$WORK/stderr" || return 1
    [[ $(call_count ' compose ') -gt 0 && ! -s $FX/compose-env.log ]] || return 1
    [[ $(container_id) == "$NEW_ID" && $(hist_field 2 5) == live && $(hist_field 2 4) == "$NEW" ]] || return 1
    # without the variable there is no NOTE
    new_case || return 1
    run_exit 0 deploy "$NEW" --apply && ! grep -q 'NOTE: GAMESERVER_IMAGE' "$WORK/stderr"
}

retention_rm_failure_is_warning() {
    new_case || return 1
    seed_images 0 1 2 3 4
    use_running 3
    seed_row alpha rpg/gs:v0 rpg/gs:v1 live
    seed_row alpha rpg/gs:v1 rpg/gs:v2 live
    seed_row alpha rpg/gs:v2 rpg/gs:v3 live
    : > "$FX/rm-fail"
    TENANT_IMAGE_KEEP=1 run_exit 0 deploy rpg/gs:v4 --apply || return 1
    grep -q 'WARNING: could not remove image' "$WORK/stderr" && grep -Fq 'APPLIED:' "$WORK/stdout" &&
        [[ $(hist_field "$(($(hist_rows)+1))" 5) == live ]]
}

retagged_ref_rolls_back_by_id() {
    new_case || return 1
    # the running container was started from rpg/gs:latest = old id; the tag now points at the new image
    sed -i "s#^GAMESERVER_IMAGE=.*#GAMESERVER_IMAGE=rpg/gs:latest#" "$ENV_ALPHA"
    cp "$ENV_ALPHA" "$WORK/env.orig"
    set_container "$FX_PROJECT" rpg/gs:latest "$OLD_ID"
    add_image rpg/gs:latest "$NEW_ID"
    printf '%s\n' "$NEW_ID" > "$FX/smoke-fail-ids"
    run_exit 1 deploy rpg/gs:latest --apply || return 1
    grep -Fxq "GAMESERVER_IMAGE=$OLD_ID" "$ENV_ALPHA" || return 1
    [[ $(container_id) == "$OLD_ID" && $(container_state) == running && $(hist_field 2 5) == rolled-back && $(hist_field 2 3) == rpg/gs:latest ]]
}

absent_image_key_restored() {
    new_case || return 1
    write_env alpha '' 20100
    cp "$ENV_ALPHA" "$WORK/env.orig"
    add_image rpg-mmo/gameserver-dotnet:dev "$OLD_ID"
    set_container "$FX_PROJECT" rpg-mmo/gameserver-dotnet:dev "$OLD_ID"
    printf '%s\n' "$NEW_ID" > "$FX/smoke-fail-ids"
    run_exit 1 deploy "$NEW" --apply || return 1
    cmp -s "$WORK/env.orig" "$ENV_ALPHA" && ! grep -q '^GAMESERVER_IMAGE=' "$ENV_ALPHA" &&
        [[ $(container_id) == "$OLD_ID" && $(hist_field 2 5) == rolled-back ]]
}

health_timeout_polls() {
    new_case || return 1
    printf '%s\n' "$NEW_ID" > "$FX/unhealthy-ids"
    TENANT_DEPLOY_TIMEOUT=1 TENANT_DEPLOY_POLL=1 run_exit 1 deploy "$NEW" --apply || return 1
    [[ $(grep -c '^health gameserver-dotnet attempt' "$WORK/stdout") -ge 2 && $(hist_field 2 5) == rolled-back ]] || return 1
    grep -q 'container=ok heartbeat=FAIL status=FAIL' "$WORK/stdout"
}

history_text() {
    new_case || return 1
    seed_row alpha "$OLD" "$NEW" live 'healthy and smoke passed'
    seed_row alpha "$NEW" rpg/gs:v3 rolled-back 'smoketest: failed (exit 1)'
    run_exit 0 bash "$TENANT" history alpha || return 1
    cmp -s "$HIST_ALPHA" "$WORK/stdout" && [[ $(wc -l < "$WORK/stdout") == 3 ]] && no_calls && no_lock
}

history_without_file() {
    new_case || return 1
    run_exit 0 bash "$TENANT" history ghost || return 1
    [[ $(cat "$WORK/stdout") == $'time\ttenant\tfrom_image\tto_image\tresult\treason' ]] || return 1
    run_exit 0 bash "$TENANT" history ghost --json || return 1
    [[ $(cat "$WORK/stdout") == '{"tenant_id":"ghost","deploys":[]}' ]] && no_calls && [[ ! -e $WORK/state/history/ghost.tsv ]]
}

history_json() {
    new_case || return 1
    seed_row alpha "$OLD" "$NEW" live 'healthy and smoke passed'
    seed_row alpha '' rpg/gs:v3 aborted 'say "hi" \ done'
    run_exit 0 bash "$TENANT" history alpha --json || return 1
    local expected='{"tenant_id":"alpha","deploys":['
    expected+='{"time":"2026-01-01T00:00:00Z","tenant":"alpha","from_image":"rpg/gs:v1","to_image":"rpg/gs:v2","result":"live","reason":"healthy and smoke passed"},'
    expected+='{"time":"2026-01-01T00:00:00Z","tenant":"alpha","from_image":"","to_image":"rpg/gs:v3","result":"aborted","reason":"say \"hi\" \\ done"}]}'
    [[ $(cat "$WORK/stdout") == "$expected" ]] || { printf '    got: %s\n' "$(cat "$WORK/stdout")"; return 1; }
    # option order does not matter
    run_exit 0 bash "$TENANT" history --json alpha && [[ $(cat "$WORK/stdout") == "$expected" ]] && no_calls
}

history_both_outcomes_via_deploys() {
    new_case || return 1
    printf '%s\n' "$NEW_ID" > "$FX/smoke-fail-ids"
    run_exit 1 deploy "$NEW" --apply || return 1
    rm -f "$FX/smoke-fail-ids"
    printf 'rpg/gs:v3\nsha256:three\n' > "$FX/pull-ok-1"
    run_exit 0 deploy rpg/gs:v3 --apply || return 1
    run_exit 0 bash "$TENANT" history alpha || return 1
    [[ $(wc -l < "$WORK/stdout") == 3 ]] || return 1
    # every row has exactly 6 tab-separated fields
    [[ $(awk -F '\t' 'NF != 6' "$WORK/stdout" | wc -l) == 0 ]] || return 1
    [[ $(awk -F '\t' 'NR == 2 { print $5 }' "$WORK/stdout") == rolled-back && $(awk -F '\t' 'NR == 3 { print $5 }' "$WORK/stdout") == live ]] || return 1
    # second deploy started from the image the rollback restored
    [[ $(awk -F '\t' 'NR == 3 { print $3 }' "$WORK/stdout") == "$OLD" ]]
}

unregistered_refused() {
    new_case || return 1
    run_exit 1 bash "$TENANT" deploy nobody --image "$NEW" || return 1
    grep -q 'not registered' "$WORK/stderr" || return 1
    run_exit 1 bash "$TENANT" deploy nobody --image "$NEW" --apply || return 1
    grep -q 'not registered' "$WORK/stderr" && no_calls && no_lock
}

bad_settings_refused() {
    new_case || return 1
    local var value
    for pair in TENANT_DEPLOY_TIMEOUT=0 TENANT_DEPLOY_TIMEOUT=abc TENANT_IMAGE_KEEP=0 TENANT_IMAGE_KEEP=x TENANT_DEPLOY_POLL=-1 TENANT_SMOKE_TIMEOUT=0; do
        var=${pair%%=*} value=${pair#*=}
        env "$var=$value" bash "$TENANT" deploy alpha --image "$NEW" --apply > "$WORK/stdout" 2> "$WORK/stderr"
        [[ $? == 1 ]] && grep -q "$var" "$WORK/stderr" || { printf '    not refused: %s\n' "$pair"; return 1; }
    done
    no_calls && no_lock
}

usage_exit_2() {
    new_case || return 1
    run_exit 2 bash "$TENANT" "$@" || return 1
    [[ -s $WORK/stderr ]] && no_calls && no_lock && [[ ! -e $HIST_ALPHA ]]
}

# A PATH that holds only the shims and thin wrappers around the system tools the scripts
# use, minus the tool named in $1 (go or curl). `command -v` then really fails for it.
minimal_path_without() {
    local missing=$1 dir=$WORK/min tool real
    rm -rf -- "$dir" && mkdir -p "$dir" || return 1
    for tool in env bash sh dirname basename rm rmdir mkdir mv cp id realpath readlink awk sed grep cat cut head tail tr sort uniq \
        mktemp date sleep chmod ls wc timeout find stat touch ln tee xargs hostname ps kill sha256sum expr python3 age age-keygen base64 openssl; do
        real=$(command -v "$tool") || continue
        [[ $real == "$WORK/bin/"* ]] && continue
        printf '#!%s\nexec %q "$@"\n' "$BASH" "$real" > "$dir/$tool" && chmod +x "$dir/$tool" || return 1
    done
    for tool in docker curl go chown sudo; do
        [[ $tool != "$missing" ]] || continue
        printf '#!%s\nexec %q "$@"\n' "$BASH" "$WORK/bin/$tool" > "$dir/$tool" && chmod +x "$dir/$tool" || return 1
    done
    printf '%s' "$dir"
}

missing_tool_aborts_before_stop() { # go|curl
    local tool=$1 minpath
    new_case || return 1
    minpath=$(minimal_path_without "$tool") || return 1
    run_exit 1 env PATH="$minpath" "$BASH" "$DEPLOY_VERB" alpha --image "$NEW" --apply || return 1
    grep -Fq "tenant: $tool not found on PATH" "$WORK/stderr" || return 1
    # nothing ran: no docker call at all, so no stop, no pull, no start; the old container still serves
    no_calls || return 1
    cmp -s "$WORK/env.orig" "$ENV_ALPHA" || return 1
    [[ $(container_id) == "$OLD_ID" && $(container_state) == running ]] || return 1
    [[ $(hist_field 2 5) == aborted ]] && grep -Fq "preflight: $tool not found" <<< "$(hist_field 2 6)" && no_lock
}

smoke_secrets_received() {
    local expected
    expected=$(printf 'JWT_SECRET=%s\nNAKAMA_SERVER_KEY=%s\nTRANSPORT_KEY=%s' \
        "$(printf '%s' "$TENANT_JWT" | sha256sum | cut -d' ' -f1)" \
        "$(printf '%s' "$TENANT_NAKAMA" | sha256sum | cut -d' ' -f1)" \
        "$(printf '%s' "$TENANT_TRANSPORT" | sha256sum | cut -d' ' -f1)")
    [[ $(cat "$FX/smoke-secrets.log") == "$expected" ]]
}

smoke_secrets_not_printed() {
    local value key
    for value in "$TENANT_JWT" "$TENANT_NAKAMA" "$TENANT_TRANSPORT" operator-jwt-561 operator-nakama-561 operator-transport-561; do
        ! grep -Fq -- "$value" "$WORK/stdout" "$WORK/stderr" "$CALLS" || return 1
    done
    ! grep -Eq 'JWT_SECRET=|NAKAMA_SERVER_KEY=|TRANSPORT_KEY=' "$CALLS"
}

tenant_smoke_credentials() { # apply|dry-run|operator|rollback
    new_case || return 1
    case $1 in
        apply) run_exit 0 deploy "$NEW" --apply && smoke_secrets_received || return 1 ;;
        dry-run) run_exit 0 deploy "$NEW" && no_calls && [[ ! -e $FX/smoke-secrets.log ]] || return 1 ;;
        operator)
            run_exit 0 env JWT_SECRET=operator-jwt-561 NAKAMA_SERVER_KEY=operator-nakama-561 TRANSPORT_KEY=operator-transport-561 \
                bash "$TENANT" deploy alpha --image "$NEW" --apply && smoke_secrets_received || return 1 ;;
        rollback)
            printf '%s\n' "$NEW_ID" > "$FX/smoke-fail-ids"
            run_exit 1 deploy "$NEW" --apply || return 1
            smoke_secrets_received && [[ $(hist_field 2 5) == rolled-back ]] || return 1 ;;
    esac
    smoke_secrets_not_printed && no_lock
}

missing_jwt_aborts_before_stop() { # absent|empty
    new_case || return 1
    (
        source "$DEPLOY/tenant/lib.sh"
        APPLY=1; tenant_setup alpha; tenant_secrets_load
        if [[ $1 == empty ]]; then TENANT_SECRETS[JWT_SECRET]=''; else unset 'TENANT_SECRETS[JWT_SECRET]'; fi
        tenant_secrets_write "$(tenant_secrets_path)"
    ) || return 1
    cp "$ENV_ALPHA" "$WORK/env.orig"
    # An operator export cannot hide a missing tenant credential.
    run_exit 1 env JWT_SECRET=operator-jwt-561 bash "$TENANT" deploy alpha --image "$NEW" --apply || return 1
    grep -Fq 'JWT_SECRET is missing or empty in tenant secret store' "$WORK/stderr" || return 1
    no_calls && no_lock && cmp -s "$WORK/env.orig" "$ENV_ALPHA" || return 1
    [[ $(container_id) == "$OLD_ID" && $(container_state) == running && $(hist_field 2 5) == aborted ]] || return 1
    [[ $(hist_field 2 6) == 'preflight: JWT_SECRET is missing or empty in tenant secret store' ]] || return 1
    ! grep -Fq 'operator-jwt-561' "$WORK/stdout" "$WORK/stderr"
}

prebuilt_smoke_without_go() {
    new_case || return 1
    local minpath binary="$FX/prebuilt smoke"
    cp "$WORK/bin/go" "$binary" && chmod +x "$binary" || return 1
    minpath=$(minimal_path_without go) || return 1
    run_exit 0 env PATH="$minpath" TENANT_SMOKETEST_BIN="$binary" "$BASH" "$DEPLOY_VERB" alpha --image "$NEW" --apply || return 1
    grep -Fxq 'prebuilt smoke cwd=smoketest -nakama-url http://localhost:20108 -gateway-addr :20100 -map-id map_01' "$CALLS" || return 1
    ! grep -q '^go ' "$CALLS" || return 1
    smoke_secrets_received && smoke_secrets_not_printed && [[ $(hist_field 2 5) == live ]] && no_lock
}

invalid_prebuilt_smoke_aborts() {
    new_case || return 1
    run_exit 1 env TENANT_SMOKETEST_BIN="$FX/absent-smoketest" bash "$TENANT" deploy alpha --image "$NEW" --apply || return 1
    grep -Fq 'TENANT_SMOKETEST_BIN must name an executable file' "$WORK/stderr" || return 1
    no_calls && no_lock && [[ $(hist_field 2 5) == aborted && $(container_state) == running ]]
}

set_tenant_sealed() { printf 'GAMESERVER_SEALED=require\n' >> "$ENV_ALPHA"; cp "$ENV_ALPHA" "$WORK/env.orig"; }

sealed_tenant_smoke_sealed() {
    new_case || return 1
    set_tenant_sealed
    run_exit 0 deploy "$NEW" --apply || return 1
    [[ $(wc -l < "$FX/smoke-env.log") == 1 && $(cat "$FX/smoke-env.log") == 'SMOKE_SEALED=1 SMOKE_ENCODING=proto' ]] || return 1
    # same command line as for an unsealed tenant: the values travel in the environment
    grep -Fxq 'go cwd=smoketest run ./cmd/smoketest -nakama-url http://localhost:20108 -gateway-addr :20100 -map-id map_01' "$CALLS"
}

unsealed_tenant_smoke_untouched() {
    new_case || return 1
    run_exit 0 deploy "$NEW" --apply || return 1
    [[ $(cat "$FX/smoke-env.log") == 'SMOKE_SEALED=unset SMOKE_ENCODING=unset' ]] || return 1
    new_case || return 1
    printf 'GAMESERVER_SEALED=off\n' >> "$ENV_ALPHA"
    run_exit 0 deploy "$NEW" --apply || return 1
    [[ $(cat "$FX/smoke-env.log") == 'SMOKE_SEALED=unset SMOKE_ENCODING=unset' ]]
}

sealed_tenant_operator_values() {
    new_case || return 1
    set_tenant_sealed
    # an exported SMOKE_SEALED=0 asserts the refusal: honoured, with a warning
    run_exit 0 env SMOKE_SEALED=0 bash "$TENANT" deploy alpha --image "$NEW" --apply || return 1
    [[ $(cat "$FX/smoke-env.log") == 'SMOKE_SEALED=0 SMOKE_ENCODING=proto' ]] && grep -q 'SMOKE_SEALED=0' "$WORK/stderr" || return 1
    # JSON cannot seal: refused before any docker call
    new_case || return 1
    set_tenant_sealed
    run_exit 1 env SMOKE_ENCODING=json bash "$TENANT" deploy alpha --image "$NEW" --apply || return 1
    grep -q 'cannot seal' "$WORK/stderr" && no_calls && no_lock
}

sealed_tenant_dry_run_plan() {
    new_case || return 1
    set_tenant_sealed
    run_exit 0 deploy "$NEW" || return 1
    grep -Fq 'SMOKE_SEALED=1 SMOKE_ENCODING=proto' "$WORK/stdout" && no_calls && [[ ! -e $FX/smoke-env.log ]]
}

set_tenant_tls() {
    local dir=${1:-$FX/tls}
    mkdir -p "$FX/tls" "$TENANT_STATE_DIR/tls/alpha" || return 1
    printf 'dummy public certificate\n' > "$FX/tls/tls.crt"
    cp "$FX/tls/tls.crt" "$TENANT_STATE_DIR/tls/alpha/tls.crt"
    (
        source "$DEPLOY/tenant/lib.sh"; APPLY=1; tenant_setup alpha; tenant_secrets_config
        printf 'fixture-tls-private-key-561\n' | "${TENANT_AGE_ARGS[@]}" -R "$TEMP_SECRETS_RECIPIENTS" > "$TLS_CERT_DIR/tls.key.age"
    ) || return 1
    printf 'TLS_DIR=%s\nGATEWAY_TLS_CERT=/etc/gateway/tls/tls.crt\nGATEWAY_TLS_KEY=/private-key-path-never-print\nNAKAMA_TLS_CERT=/nakama/tls/tls.crt\nNAKAMA_TLS_KEY=/another-private-key-path-never-print\n' "$dir" >> "$ENV_ALPHA"
    cp "$ENV_ALPHA" "$WORK/env.orig"
}

tls_tenant_smoke_pins() { # absolute|relative
    new_case || return 1
    local dir=$FX/tls cert
    cert=$TENANT_RUNTIME_DIR/alpha/tls/tls.crt
    if [[ $1 == relative ]]; then dir=$(realpath --relative-to="$DEPLOY" -- "$dir"); fi
    set_tenant_tls "$dir" || return 1
    # Exported values must not override the tenant's recorded TLS decision.
    TLS_DIR=/ignored GATEWAY_TLS_CERT='' NAKAMA_TLS_CERT='' run_exit 0 deploy "$NEW" --apply || return 1
    grep -Fxq "go cwd=smoketest run ./cmd/smoketest -nakama-url https://localhost:20108 -gateway-addr :20100 -map-id map_01 -nakama-tls-cert $cert -gateway-tls-cert $cert" "$CALLS" || return 1
    ! grep -Fq 'private-key-path-never-print' "$WORK/stdout" "$WORK/stderr" "$CALLS"
}

plaintext_tenant_smoke_argv() {
    new_case || return 1
    run_exit 0 deploy "$NEW" --apply || return 1
    grep -Fxq 'go cwd=smoketest run ./cmd/smoketest -nakama-url http://localhost:20108 -gateway-addr :20100 -map-id map_01' "$CALLS"
}

tls_tenant_operator_flags_last() {
    new_case || return 1
    set_tenant_tls || return 1
    TENANT_SMOKE_FLAGS='-nakama-url https://override:7350 -nakama-tls-cert /override.crt -gateway-tls-cert /override.crt' run_exit 0 deploy "$NEW" --apply || return 1
    grep -Fxq "go cwd=smoketest run ./cmd/smoketest -nakama-url https://localhost:20108 -gateway-addr :20100 -map-id map_01 -nakama-tls-cert $TENANT_RUNTIME_DIR/alpha/tls/tls.crt -gateway-tls-cert $TENANT_RUNTIME_DIR/alpha/tls/tls.crt -nakama-url https://override:7350 -nakama-tls-cert /override.crt -gateway-tls-cert /override.crt" "$CALLS"
}

tls_preflight_aborts() { # missing|empty|directory|key-only
    new_case || return 1
    set_tenant_tls || return 1
    case $1 in
        missing) rm "$FX/tls/tls.crt" ;;
        empty) printf 'TLS_DIR=\n' >> "$ENV_ALPHA" ;;
        directory) rm "$FX/tls/tls.crt"; mkdir "$FX/tls/tls.crt" ;;
        key-only) printf 'GATEWAY_TLS_CERT=\nNAKAMA_TLS_CERT=\nTLS_DIR=\n' >> "$ENV_ALPHA" ;;
    esac
    cp "$ENV_ALPHA" "$WORK/env.orig"
    run_exit 1 deploy "$NEW" --apply || return 1
    grep -Fq 'TLS is configured but TLS_DIR' "$WORK/stderr" || return 1
    no_calls && no_lock && cmp -s "$WORK/env.orig" "$ENV_ALPHA" || return 1
    [[ $(container_id) == "$OLD_ID" && $(container_state) == running && $(hist_field 2 5) == aborted ]] || return 1
    [[ $(hist_field 2 6) == 'preflight: TLS is configured but TLS_DIR'* ]] || return 1
    ! grep -Fq 'private-key-path-never-print' "$WORK/stdout" "$WORK/stderr" "$HIST_ALPHA"
}

tls_tenant_dry_run_plan() {
    new_case || return 1
    set_tenant_tls || return 1
    run_exit 0 deploy "$NEW" || return 1
    grep -Fq -- "-nakama-url https://localhost:20108 -gateway-addr :20100 -map-id map_01 -nakama-tls-cert $FX/tls/tls.crt -gateway-tls-cert $FX/tls/tls.crt" "$WORK/stdout" || return 1
    ! grep -Fq 'private-key-path-never-print' "$WORK/stdout" "$WORK/stderr" || return 1
    no_calls && [[ ! -e $HIST_ALPHA ]] || return 1
    rm "$FX/tls/tls.crt"
    run_exit 0 deploy "$NEW" || return 1
    grep -Fq 'TLS_DIR/tls.crt is missing or unreadable' "$WORK/stderr" && no_calls && [[ ! -e $HIST_ALPHA ]]
}

dummy_256() { printf 'a%.0s' $(seq 1 256); }

# Assert confidentiality across persistent state, fixture deployment and runtime.
no_plain_after_deploy() {
    local mode=$1 key value payload store_before
    new_case || return 1
    store_before=$(sha256sum "$TENANT_STATE_DIR/secrets/alpha.env.age")
    if [[ $mode == failed-rollback ]]; then
        set_tenant_tls || return 1
        : > "$FX/arm-up-fail"
        run_exit 1 deploy "$NEW" --apply || return 1
        [[ -s $TENANT_RUNTIME_DIR/alpha/tls/tls.key ]] || return 1
    else run_exit 0 deploy "$NEW" --apply || return 1; fi
    [[ $(sha256sum "$TENANT_STATE_DIR/secrets/alpha.env.age") == "$store_before" ]] || return 1
    payload=$(decrypt_store) || return 1
    while IFS='=' read -r key value; do
        [[ -n $value ]] || continue
        ! grep -rFq -- "$value" "$TENANT_STATE_DIR" "$DEPLOY" "$FX" "$WORK/stdout" "$WORK/stderr" 2>/dev/null || return 1
    done <<< "$payload"
    printf '%s' "$TENANT_JWT" > "$TENANT_STATE_DIR/planted"
    grep -rFq -- "$TENANT_JWT" "$TENANT_STATE_DIR" || return 1
    rm -- "$TENANT_STATE_DIR/planted"
    ! grep -rFq -- "$TENANT_JWT" "$TENANT_STATE_DIR" "$DEPLOY" 2>/dev/null
}
decrypt_store() {
    local -a age_args
    read -r -a age_args <<< "$TENANT_AGE_CMD"
    "${age_args[@]}" -d -i "$TENANT_SECRETS_IDENTITY" < "$TENANT_STATE_DIR/secrets/alpha.env.age"
}
live_tls_survives_deploy() {
    local mode=$1 dir inode key_before
    new_case || return 1
    set_tenant_tls || return 1
    (
        source "$DEPLOY/tenant/lib.sh"; APPLY=1; tenant_setup alpha
        tenant_runtime_tls_prepare; TENANT_RUNTIME_KEEP=1
    ) || return 1
    dir=$TENANT_RUNTIME_DIR/alpha/tls
    inode=$(stat -c %i "$dir")
    key_before=$(sha256sum "$dir/tls.key")
    case "$mode" in
        pull-failure) run_exit 1 deploy registry.example/game:missing --apply || return 1 ;;
        failed-rollback) : > "$FX/arm-up-fail"; run_exit 1 deploy "$NEW" --apply || return 1 ;;
        live) run_exit 0 deploy "$NEW" --apply || return 1 ;;
    esac
    [[ $(stat -c %i "$dir") == "$inode" && $(sha256sum "$dir/tls.key") == "$key_before" ]] || return 1
    if [[ $mode == pull-failure ]]; then
        [[ $(container_id) == "$OLD_ID" && $(container_state) == running ]] && ! grep -Fq 'compose ' "$CALLS"
    fi
}
legacy_refused() {
    local mode=$1
    new_case || return 1
    printf 'JWT_SECRET=legacy-sensitive-561\n' >> "$ENV_ALPHA"
    local before
    before=$(snapshot)
    if [[ $mode == apply ]]; then run_exit 1 deploy "$NEW" --apply || return 1
    else run_exit 1 deploy "$NEW" || return 1; fi
    grep -Fq 'tenant.sh secrets-migrate alpha --apply' "$WORK/stderr" && no_calls && [[ $(snapshot) == "$before" ]] && no_lock
}
# ------------------------------------------------------------------- run ---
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

run_case 'encrypted deploy leaves no plaintext values on disk (positive scan control)' no_plain_after_deploy live
run_case 'failed deploy and rollback retain runtime TLS without plaintext persistent values' no_plain_after_deploy failed-rollback
run_case 'image pull failure preserves a running tenant TLS key and directory inode' live_tls_survives_deploy pull-failure
run_case 'failed rollback preserves a mounted TLS key and directory inode' live_tls_survives_deploy failed-rollback
run_case 'successful deploy reuses the mounted TLS key and directory inode' live_tls_survives_deploy live
run_case 'legacy plaintext apply refuses with migration hint' legacy_refused apply
run_case 'legacy plaintext dry run refuses with migration hint' legacy_refused dry-run

run_case 'good image goes live: graceful stop, swap, heartbeat, /status, smoketest; env key and history updated' good_image_live
run_case 'an image missing locally is pulled and goes live' pull_then_live
run_case 'deploying the image that already runs is NO CHANGE: no stop, no history' already_live
run_case 'broken image (no heartbeat, no /status) rolls back by itself; old image serves again; history rolled-back' rollback_case health
run_case 'broken image (smoketest fails) rolls back by itself; old image serves again; history rolled-back' rollback_case smoke
run_case 'rollback that is itself unhealthy ends as failed-rollback with a loud message naming both images' failed_rollback
run_case 'rollback whose start fails ends as failed-rollback' failed_rollback_up
run_case 'image not found and pull failed: aborted, env untouched, old container never stopped' pull_failure_aborts
run_case 'graceful stop failure: aborted, restart attempted, env untouched' stop_failure_aborts
run_case 'a ref retagged to the new image rolls back by image id' retagged_ref_rolls_back_by_id
run_case 'rollback of a tenant without a GAMESERVER_IMAGE key removes the key again' absent_image_key_restored
run_case 'health polling honours TENANT_DEPLOY_TIMEOUT / TENANT_DEPLOY_POLL and names the failing checks' health_timeout_polls
run_case 'a rolled-back and a live deploy both appear in the history, 6 fields per row' history_both_outcomes_via_deploys
run_case 'dry run (default) changes nothing and calls no docker, curl or go; prints every planned command' dry_run_changes_nothing
run_case 'tenant.sh deploy delegates to deploy-tenant.sh with identical dry-run output' dry_run_by_delegation_identical
run_case 'a concurrent deploy is blocked by the state lock and writes nothing' concurrent_blocked
run_case 'retention keeps the last TENANT_IMAGE_KEEP live images and prunes older ones' retention_keeps_last_n
run_case 'retention keeps 3 images by default' retention_default_is_three
run_case 'retention never prunes the image another tenant runs or keeps, nor one with a container' retention_spares_other_tenants
run_case 'retention never prunes the default image, though it falls out of the kept list' retention_spares_default_image
run_case 'retention never prunes an image named by another tenant env file' retention_spares_other_tenant_env_image
run_case 'retention never prunes an image named by an environments.tsv deploy dir .env' retention_spares_environments_tsv_image
run_case 'an exported GAMESERVER_IMAGE is unset with a NOTE; compose never sees it; deploy goes live' exported_image_env_is_ignored
run_case 'a failed image rm is a warning, the deploy stays live' retention_rm_failure_is_warning
run_case 'a host without go aborts before any docker call: no stop, no pull, history aborted' missing_tool_aborts_before_stop go
run_case 'a host without curl aborts before any docker call: no stop, no pull, history aborted' missing_tool_aborts_before_stop curl
run_case 'tenant credentials reach smoke and the apply trace redacts all three' tenant_smoke_credentials apply
run_case 'dry run redacts tenant credentials and executes nothing' tenant_smoke_credentials dry-run
run_case 'tenant credentials override different operator exports' tenant_smoke_credentials operator
run_case 'failed smoke receives credentials and automatic rollback output keeps them redacted' tenant_smoke_credentials rollback
run_case 'missing tenant JWT_SECRET aborts before any container stop despite operator export' missing_jwt_aborts_before_stop absent
run_case 'empty tenant JWT_SECRET aborts before any container stop despite operator export' missing_jwt_aborts_before_stop empty
run_case 'prebuilt smoketest path with spaces runs without go and receives tenant credentials' prebuilt_smoke_without_go
run_case 'invalid prebuilt smoketest aborts before docker' invalid_prebuilt_smoke_aborts
run_case 'a sealed tenant (GAMESERVER_SEALED=require) runs the smoketest with SMOKE_SEALED=1 and SMOKE_ENCODING=proto' sealed_tenant_smoke_sealed
run_case 'an unsealed tenant leaves SMOKE_SEALED and SMOKE_ENCODING unset' unsealed_tenant_smoke_untouched
run_case 'a sealed tenant honours an exported SMOKE_SEALED=0 and refuses SMOKE_ENCODING=json before any docker call' sealed_tenant_operator_values
run_case 'a sealed tenant dry run shows the sealed smoketest environment and calls nothing' sealed_tenant_dry_run_plan
run_case 'TLS tenant pins both hops using the absolute host certificate' tls_tenant_smoke_pins absolute
run_case 'TLS tenant resolves relative TLS_DIR against deploy before running smoke' tls_tenant_smoke_pins relative
run_case 'plaintext tenant retains the exact smoketest argv' plaintext_tenant_smoke_argv
run_case 'TENANT_SMOKE_FLAGS follow derived TLS pins and win' tls_tenant_operator_flags_last
run_case 'missing TLS certificate aborts before docker with history aborted' tls_preflight_aborts missing
run_case 'empty TLS_DIR aborts before docker with history aborted' tls_preflight_aborts empty
run_case 'a directory in place of the TLS certificate aborts before docker' tls_preflight_aborts directory
run_case 'TLS private key configuration alone still requires a host certificate' tls_preflight_aborts key-only
run_case 'TLS dry run prints pins or missing-certificate problem without revealing key paths' tls_tenant_dry_run_plan
run_case 'history prints the file as is; no docker, no lock' history_text
run_case 'history of an id without a file is the header only (JSON: empty list), tenant need not exist' history_without_file
run_case 'history --json has the documented shape and escapes quotes and backslashes' history_json
run_case 'deploy of an unregistered tenant is refused (dry run and --apply) without docker' unregistered_refused
run_case 'invalid TENANT_DEPLOY_TIMEOUT / IMAGE_KEEP / DEPLOY_POLL / SMOKE_TIMEOUT are refused before any docker call' bad_settings_refused
for args in 'deploy alpha' 'deploy' 'deploy alpha --image' 'deploy --image x' 'deploy alpha --image x --bogus' 'deploy alpha --image x extra' 'deploy Upper --image x' 'deploy dev --image x' \
    'deploy alpha --image -x' 'deploy alpha --image a;b' 'deploy alpha --image a$b' 'deploy alpha --image .x' 'deploy alpha --json --image x' 'history' 'history alpha --apply' 'history alpha extra' 'history Upper' 'history alpha --bogus'; do
    # shellcheck disable=SC2086
    run_case "tenant.sh usage error exits 2: $args" usage_exit_2 $args
done
run_case 'tenant.sh deploy rejects an image reference with a space' usage_exit_2 deploy alpha --image 'a b'
run_case 'tenant.sh deploy rejects an image reference with a newline' usage_exit_2 deploy alpha --image $'a\nb'
run_case 'tenant.sh deploy rejects an image reference longer than 255 characters' usage_exit_2 deploy alpha --image "$(dummy_256)"

if (( failures != 0 || cases == 0 )); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"
    exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
