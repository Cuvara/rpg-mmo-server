#!/usr/bin/env bash
# Offline watch registry contracts; no Docker daemon or network access.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
cases=0 failures=0
run_case() {
    local name=$1
    shift
    cases=$((cases+1))
    if ( "$@" ); then printf 'ok %d - %s\n' "$cases" "$name"
    else printf 'not ok %d - %s\n' "$cases" "$name"; failures=$((failures+1)); fi
}

context() {
    # shellcheck source=../../tenant/lib.sh
    source "$DEPLOY/tenant/lib.sh"
    TENANT_ID=watch-check PROJECT=rpg-t-watch-check APPLY=1 TEMP_WATCH=''
    WATCH_DIR=$WORK/$1
    ROW_PORTS=({20000..20017})
    tenant_tier_apply starter
    if [[ ${2:-starter} == standard ]]; then
        ROW_PORTS+=(20018 20019)
        tenant_tier_apply standard
    fi
}

contents_contract() (
    local tier=$1 expected
    context "contents-$tier" "$tier"
    expected=$'gameserver 20003 /status\ngateway 20001 /metrics\nnakama 20010 /metrics'
    if [[ $tier == standard ]]; then expected+=$'\ngameserver-map02 20019 /status'; fi
    [[ $(tenant_watch_contents) == "$expected" ]] || return 1
)

json_contract() (
    local tier=$1 output count=3
    context "json-$tier" "$tier"
    output=$(tenant_watch_contents | tenant_watch_file_sd "$TENANT_ID" "$PROJECT")
    [[ $output == "$(tenant_watch_contents | tenant_watch_file_sd "$TENANT_ID" "$PROJECT")" ]] || return 1
    [[ $tier != standard ]] || count=4
    if command -v python3 >/dev/null 2>&1; then
        printf '%s\n' "$output" | python3 -c '
import json, sys
groups = json.load(sys.stdin)
expected = [(20003, "gameserver"), (20001, "gateway"), (20010, "nakama")]
if int(sys.argv[1]) == 4:
    expected.append((20019, "gameserver"))
assert groups == [{"targets": [f"127.0.0.1:{port}"], "labels": {
    "tenant": "watch-check", "stack": "rpg-t-watch-check", "service": service,
    "__metrics_path__": "/metrics"}} for port, service in expected]
' "$count"
    else
        [[ $(printf '%s\n' "$output" | grep -c '"targets":') == "$count" ]] || return 1
        [[ $(printf '%s\n' "$output" | grep -c '"tenant":"watch-check","stack":"rpg-t-watch-check"') == "$count" ]] || return 1
        [[ $(printf '%s\n' "$output" | grep -c '"__metrics_path__":"/metrics"') == "$count" ]] || return 1
        printf '%s\n' "$output" | grep -Fq '"targets":["127.0.0.1:20010"]'
        if [[ $tier == standard ]]; then
            printf '%s\n' "$output" | grep -Fq '"targets":["127.0.0.1:20019"],"labels":{"tenant":"watch-check","stack":"rpg-t-watch-check","service":"gameserver"'
        fi
    fi
)

reject_identity() (
    context identity
    ! (printf 'gateway 20001 /metrics\n' | tenant_watch_file_sd "$1" "$2") >/dev/null 2>&1
)

reject_target() (
    context invalid-target
    ! (printf '%s\n' "$1" | tenant_watch_file_sd "$TENANT_ID" "$PROJECT") >/dev/null 2>&1
)

register_contract() (
    context register standard
    tenant_watch_register > "$WORK/register.out"
    [[ -f $WATCH_DIR/$TENANT_ID.targets && -f $WATCH_DIR/$TENANT_ID.json ]] || return 1
    [[ $(stat -c %a "$WATCH_DIR/$TENANT_ID.targets") == 644 ]] || return 1
    [[ $(stat -c %a "$WATCH_DIR/$TENANT_ID.json") == 644 ]] || return 1
    [[ $(cat "$WATCH_DIR/$TENANT_ID.targets") == "$(tenant_watch_contents)" ]] || return 1
    [[ $(cat "$WATCH_DIR/$TENANT_ID.json") == "$(tenant_watch_file_sd "$TENANT_ID" "$PROJECT" < "$WATCH_DIR/$TENANT_ID.targets")" ]] || return 1
    APPLY=0
    tenant_watch_unregister > /dev/null
    [[ -f $WATCH_DIR/$TENANT_ID.targets && -f $WATCH_DIR/$TENANT_ID.json ]] || return 1
    APPLY=1
    tenant_watch_unregister > /dev/null
    [[ ! -e $WATCH_DIR/$TENANT_ID.targets && ! -e $WATCH_DIR/$TENANT_ID.json ]] || return 1
)

dry_run_contract() (
    context dry-run
    APPLY=0
    tenant_watch_register > "$WORK/dry-run.out"
    [[ ! -e $WATCH_DIR ]] || return 1
    grep -Fq "$WATCH_DIR/$TENANT_ID.targets" "$WORK/dry-run.out" || return 1
    grep -Fq "$WATCH_DIR/$TENANT_ID.json" "$WORK/dry-run.out" || return 1
)

deprovision_contract() (
    context deprovision
    mkdir -p "$WATCH_DIR" "$WORK/deprovision-state" "$WORK/bin"
    local ports
    ports=$(IFS=,; printf '%s' "${ROW_PORTS[*]}")
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$WORK/environments.tsv"
    printf 'tenant-%s\t%s\t%s\trpgt-%s\t%s\n' "$TENANT_ID" "$WORK/deploy/$TENANT_ID" "$PROJECT" "$TENANT_ID" "$ports" > "$WORK/deprovision-state/tenants.tsv"
    tenant_watch_register > /dev/null
    printf '#!/bin/sh\nexit 0\n' > "$WORK/bin/docker"
    chmod +x "$WORK/bin/docker"
    PATH=$WORK/bin:$PATH TENANT_STATE_DIR=$WORK/deprovision-state \
        TENANT_WATCH_DIR=$WATCH_DIR TENANT_ENVIRONMENTS_TSV=$WORK/environments.tsv \
        TENANT_DEPLOY_ROOT=$WORK/deploy TENANT_RUNTIME_DIR=$WORK/runtime \
        bash "$DEPLOY/tenant/deprovision-tenant.sh" "$TENANT_ID" --apply > "$WORK/deprovision.out" 2>&1
    [[ ! -e $WATCH_DIR/$TENANT_ID.targets && ! -e $WATCH_DIR/$TENANT_ID.json ]] || return 1
)

probe_contract() (
    context probe standard
    mkdir -p "$WATCH_DIR" "$WORK/probe-bin"
    tenant_watch_contents > "$WATCH_DIR/$TENANT_ID.targets"
    printf '#!/bin/sh\nprintf "%%s\\n" "$*" >> "$WGET_LOG"\nexit 0\n' > "$WORK/probe-bin/wget"
    chmod +x "$WORK/probe-bin/wget"
    PATH=$WORK/probe-bin:$PATH WGET_LOG=$WORK/wget.log TENANT_WATCH_IN=$WATCH_DIR \
        TENANT_WATCH_OUT=$WORK/textfile TENANT_WATCH_ONCE=1 \
        sh "$DEPLOY/monitoring/tenant-watch.sh" 2> "$WORK/probe.err"
    [[ ! -s $WORK/probe.err ]] || return 1
    local service
    for service in gameserver gateway nakama gameserver-map02; do
        grep -Fxq "rpg_tenant_probe_up{tenant=\"$TENANT_ID\",service=\"$service\"} 1" "$WORK/textfile/tenant_watch.prom" || return 1
    done
    grep -Fxq 'rpg_tenant_watch_targets 4' "$WORK/textfile/tenant_watch.prom" || return 1
    grep -Fq 'http://127.0.0.1:20019/status' "$WORK/wget.log" || return 1
    grep -Fq 'http://127.0.0.1:20010/metrics' "$WORK/wget.log" || return 1
)

# Shared fixture: one target, a wget stub that succeeds, and a mv stub that
# fails its first $2 calls (counted in a file) then runs the real mv.
watch_fixture() {
    local name=$1 failures=$2 real_mv
    real_mv=$(command -v mv)
    FX=$WORK/$name
    mkdir -p "$FX/in" "$FX/bin"
    printf 'gateway 20001 /metrics\n' > "$FX/in/fx-tenant.targets"
    printf '#!/bin/sh\nexit 0\n' > "$FX/bin/wget"
    printf '#!/bin/sh\nn=$(cat "%s/count" 2>/dev/null || echo 0)\nn=$((n+1))\necho "$n" > "%s/count"\n[ "$n" -le %s ] && exit 1\nexec %s "$@"\n' \
        "$FX" "$FX" "$failures" "$real_mv" > "$FX/bin/mv"
    chmod +x "$FX/bin/wget" "$FX/bin/mv"
}

watch_loop_start() {
    # $1 out dir. Starts the loop in the background; sets WPID.
    PATH=$FX/bin:$PATH TENANT_WATCH_IN=$FX/in TENANT_WATCH_OUT=$1 TENANT_WATCH_INTERVAL=1 \
        timeout 30 sh "$DEPLOY/monitoring/tenant-watch.sh" 2> "$FX/err" > /dev/null &
    WPID=$!
}

watch_wait_for() {
    local i
    for i in $(seq 1 100); do
        [[ -e $1 ]] && return 0
        sleep 0.1
    done
    return 1
}

watch_stop() {
    kill "$WPID" 2>/dev/null
    wait "$WPID" 2>/dev/null
    return 0
}

loop_survives_mv_failure() (
    watch_fixture loop-mv 2
    watch_loop_start "$FX/out"
    watch_wait_for "$FX/out/tenant_watch.prom" || { watch_stop; return 1; }
    kill -0 "$WPID" 2>/dev/null || return 1
    watch_stop
    grep -Fq 'tenant-watch: run failed, retrying in 1s' "$FX/err" || return 1
    [[ $(grep -c 'run failed' "$FX/err") == 2 ]] || return 1
    grep -Fxq 'rpg_tenant_probe_up{tenant="fx-tenant",service="gateway"} 1' "$FX/out/tenant_watch.prom" || return 1
    grep -Fxq 'rpg_tenant_watch_targets 1' "$FX/out/tenant_watch.prom" || return 1
    [[ -z $(ls -A "$FX/out" | grep '^\.tenant_watch\.prom\.') ]]
)

once_failure_exits_clean() (
    watch_fixture once-fail 1000000
    mkdir -p "$FX/out"
    printf 'previous\n' > "$FX/out/tenant_watch.prom"
    local status=0
    PATH=$FX/bin:$PATH TENANT_WATCH_IN=$FX/in TENANT_WATCH_OUT=$FX/out TENANT_WATCH_ONCE=1 \
        timeout 20 sh "$DEPLOY/monitoring/tenant-watch.sh" 2> "$FX/err" || status=$?
    [[ $status == 1 ]] || return 1
    [[ $(cat "$FX/out/tenant_watch.prom") == previous ]] || return 1
    [[ -z $(ls -A "$FX/out" | grep '^\.tenant_watch\.prom\.') ]]
)

loop_survives_unwritable_dir() (
    watch_fixture loop-dir 0
    printf 'not a directory\n' > "$FX/afile"
    watch_loop_start "$FX/afile/sub"
    sleep 2.5
    if ! kill -0 "$WPID" 2>/dev/null; then watch_stop; return 1; fi
    watch_stop
    [[ $(grep -c 'tenant-watch: run failed, retrying in 1s' "$FX/err") -ge 2 ]]
)

for tier in starter standard; do
    run_case "$tier registry contents" contents_contract "$tier"
    run_case "$tier file_sd JSON and stable labels" json_contract "$tier"
done
for id in Watch-check -watch watch- abcdefghijklmnopqrstuvwxy '../watch' 'watch/check'; do
    run_case "reject tenant id $id" reject_identity "$id" "rpg-t-$id"
done
run_case 'reject project mismatch' reject_identity watch-check rpg-t-other
for line in 'unknown 20001 /metrics' 'gateway 0 /metrics' 'nakama 65536 /metrics' \
    'gateway 999999999999999999999999 /metrics' 'gateway x /metrics' \
    'gateway 20001 /metrics extra' 'gateway 20001 relative'; do
    run_case "reject target $line" reject_target "$line"
done
run_case 'register mode 644 and unregister both files' register_contract
run_case 'dry run prints both paths and writes nothing' dry_run_contract
run_case 'deprovision removes both files' deprovision_contract
run_case 'watch probes all four services without malformed errors' probe_contract
run_case 'loop survives failed mv and recovers' loop_survives_mv_failure
run_case 'once mode failure exits 1 and leaves no partial file' once_failure_exits_clean
run_case 'loop retries when the out dir cannot be created' loop_survives_unwritable_dir
if (( failures != 0 || cases == 0 )); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"
    exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
