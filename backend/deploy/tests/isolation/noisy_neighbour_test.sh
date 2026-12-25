#!/usr/bin/env bash
# Offline contract tests for noisy-neighbour.sh. No real docker, curl, sleep or clock:
# shims record every call and answer from fixture files under mktemp. Real tenant
# provisioning (tenant/provision-tenant.sh, tenant/tenant.sh) runs against a temp
# state dir, with its docker calls going to the shim.
# Run from the repository root: bash backend/deploy/tests/isolation/noisy_neighbour_test.sh
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
NN=$HERE/noisy-neighbour.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
REAL_DATE=$(command -v date)
export REAL_DATE ISO_WORK=$WORK ISO_REPORT=$WORK/run/report.md
export TENANT_STATE_DIR=$WORK/state TENANT_PREFLIGHT=skip TENANT_VOLUME_CHECK=skip TENANT_PORT_CHECK=skip TENANT_PLUGIN_CHECK=skip
export TENANT_ENVIRONMENTS_TSV=$WORK/environments.tsv
export TENANT_ENV_EXAMPLE=$WORK/env.example TENANT_DEPLOY_ROOT=$WORK/deploy
export TENANT_WATCH_DIR=$WORK/watch
export TENANT_DOCKER_WORK=$WORK
unset ISOLATION_SCRATCH_HOST
mkdir "$WORK/bin" "$WORK/cwd" || exit 1

# docker: every call is logged with whether the report header already existed.
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
w=$ISO_WORK
rep=no
if [[ -f $ISO_REPORT && $(<"$ISO_REPORT") == *'Expected values'* ]]; then rep=yes; fi
printf 'report=%s docker %s\n' "$rep" "$*" >> "$w/calls.log"
[[ ! -e $w/docker-fail ]] || exit 99
case "${1:-}" in
    ps)
        case " $* " in
            *" -aq "*) if [[ -e $w/stressed ]]; then echo stressid1; fi ;;
            *" -a "*) cat "$w/b-names.out" ;;
            *) cat "$w/docker-ps.out" ;;
        esac ;;
    rm) rm -f "$w/stressed" ;;
    kill) touch "$w/stressed" ;;
    run)
        case " $* " in
            *" python:3.12-alpine "*)
                phase=base; [[ ! -e $w/stressed ]] || phase=stress
                cat "$w/inner-redis.$phase"
                [[ ! -e $w/inner-fail ]] || exit 1 ;;
            *" -d "*) touch "$w/stressed"; echo fakeid ;;
            *)
                host=${*: -2:1}
                grep -Fxq -- "$host" "$w/reach" || exit 1 ;;
        esac ;;
    inspect)
        case " $* " in
            *IPAddress*) if [[ -f $w/b-ips ]]; then cat "$w/b-ips"; else echo "172.30.0.9 "; fi ;;
            " inspect internal-ports-container ")
                echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{"5432/tcp":[{"HostIp":"127.0.0.1"}]}},"NetworkSettings":{"Ports":{"5432/tcp":[{"HostIp":"127.0.0.1"}]}}}]' ;;
            *)
                shift 2
                restarts=0
                if [[ -e $w/stressed && -f $w/restarts.stress ]]; then restarts=$(cat "$w/restarts.stress"); fi
                for n in "$@"; do printf '/%s\t%s\tfalse\ttrue\n' "$n" "$restarts"; done ;;
        esac ;;
    stats)
        printf 'rpgt-iso-b-gameserver\t12.5%%\t30.1%%\nrpgt-iso-b-postgres-game\t3.0%%\t10.0%%\nrpgt-iso-b-redis\t1.0%%\t5.0%%\n' ;;
    compose)
        case " $* " in
            *" config --environment "*) echo BIND_INTERNAL=127.0.0.1 ;;
            *" config --format json "*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}' ;;
            *" ps --all --quiet "*) echo internal-ports-container ;;
        esac ;;
    exec)
        if [[ $* == *' psql -X '* ]]; then
            cat > /dev/null
            phase=base; [[ ! -e $w/stressed ]] || phase=stress
            cat "$w/inner-pg.$phase"
            [[ ! -e $w/inner-fail ]] || exit 1
        elif [[ ${*: -1} == true && -e $w/exec-fail ]]; then exit 1; fi ;;
    build) ;;
    *) exit 98 ;;
esac
exit 0
SHIM
# curl: /status and /metrics answered from fixtures; the stressed flag picks the file.
cat > "$WORK/bin/curl" <<'SHIM'
#!/usr/bin/env bash
w=$ISO_WORK
rep=no
if [[ -f $ISO_REPORT && $(<"$ISO_REPORT") == *'Expected values'* ]]; then rep=yes; fi
url=${*: -1}
printf 'report=%s curl %s\n' "$rep" "$url" >> "$w/calls.log"
[[ ! -e $w/curl-fail ]] || exit 22
phase=base
[[ ! -e $w/stressed ]] || phase=stress
case $url in
    */status) cat "$w/status.$phase.json" ;;
    */metrics)
        if [[ -e $w/metrics-hist ]]; then
            n=$(( $(cat "$w/metrics.n" 2> /dev/null || echo 0) + 1 )); echo "$n" > "$w/metrics.n"
            printf 'gameserver_tick_duration_seconds_bucket{map_id="m",le="0.01"} %d\n' "$((90 * n))"
            printf 'gameserver_tick_duration_seconds_bucket{map_id="m",le="0.1"} %d\n' "$((100 * n))"
            printf 'gameserver_tick_duration_seconds_bucket{map_id="m",le="+Inf"} %d\n' "$((100 * n))"
        fi ;;
esac
exit 0
SHIM
# date: +%s%N is a fake clock that advances by one step per call (so a timed command
# measures exactly one step); everything else is the real date.
cat > "$WORK/bin/date" <<'SHIM'
#!/usr/bin/env bash
w=$ISO_WORK
if [[ ${1:-} == +%s%N ]]; then
    read -r step < "$w/step.base"
    [[ ! -e $w/stressed ]] || read -r step < "$w/step.stress"
    read -r c < "$w/clock"
    c=$((c + step)); echo "$c" > "$w/clock"
    echo "$c"
else
    exec "$REAL_DATE" "$@"
fi
SHIM
printf '#!/usr/bin/env bash\nexit 0\n' > "$WORK/bin/sleep"
cat > "$WORK/bin/timeout" <<'SHIM'
#!/usr/bin/env bash
# Only the TCP connect probe is mocked; never open a real socket offline.
if [[ $* == *'/dev/tcp/'* ]]; then
    [[ ! -e $ISO_WORK/rtt-fail ]]
else
    shift
    exec "$@"
fi
SHIM
if ! command -v openssl > /dev/null 2>&1; then
    cat > "$WORK/bin/openssl" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == rand && ${2:-} == -hex ]] || exit 1
od -An -N"${3:-32}" -tx1 /dev/urandom | tr -d ' \n'
printf '\n'
SHIM
fi
# Match tenant_test.sh: exercise TLS key ownership without using host sudo.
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
exec "$@"
SHIM
cat > "$WORK/bin/chmod" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TENANT_DOCKER_WORK/chmod.log"
exec "$TENANT_TEST_REAL_CHMOD" "$@"
SHIM
chmod +x "$WORK"/bin/* || exit 1
export PATH=$WORK/bin:$PATH
cp "$DEPLOY/.env.example" "$TENANT_ENV_EXAMPLE" || exit 1
cp "$DEPLOY/environments.tsv" "$TENANT_ENVIRONMENTS_TSV" || exit 1

# Provision two tenants once with the real scripts; fast cases copy that state and use
# fake tenant.sh / isolation-check.sh so a live run needs no provisioning.
bash "$DEPLOY/tenant/provision-tenant.sh" iso-a --apply > /dev/null 2>&1 && bash "$DEPLOY/tenant/provision-tenant.sh" iso-b --apply > /dev/null 2>&1 || { echo 'cannot provision fixture tenants'; exit 1; }
cp -r "$TENANT_STATE_DIR" "$WORK/state-saved" && rm -rf -- "$TENANT_STATE_DIR" || exit 1
cat > "$WORK/fake-tenant.sh" <<'FAKE'
#!/usr/bin/env bash
case "$1" in
    provision) exit 0 ;;
    start) docker compose -p "rpg-t-$2" --profile realtime up -d ;;
    stop) docker compose -p "rpg-t-$2" --profile realtime down ;;
esac
FAKE
printf '#!/usr/bin/env bash\necho PASS\nexit 0\n' > "$WORK/fake-check-ok.sh"
chmod +x "$WORK/fake-tenant.sh" "$WORK/fake-check-ok.sh"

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

# ------------------------------------------------------------------- fixtures
status_json() { printf '{"ok": true, "achieved_tick_hz": %s, "tick_p50_ms": 5, "tick_p99_ms": %s, "players_online": 0}\n' "$1" "$2"; }
reset() {
    rm -f "$WORK/inner-fail" "$WORK/exec-fail"
    rm -rf -- "$TENANT_STATE_DIR" "$WORK/run" "$WORK/cwd"/* "$WORK/stressed" "$WORK/metrics-hist" "$WORK/metrics.n" "$WORK/restarts.stress" "$WORK/curl-fail" "$WORK/docker-fail" "$WORK/b-ips" "$WORK/rtt-fail"
    : > "$WORK/calls.log"
    : > "$WORK/docker-ps.out"
    printf 'rpgt-iso-b-gameserver\nrpgt-iso-b-postgres\nrpgt-iso-b-postgres-game\nrpgt-iso-b-redis\nrpgt-iso-b-nakama\nrpgt-iso-b-gateway\n' > "$WORK/b-names.out"
    printf 'rpgt-iso-a-redis\n' > "$WORK/reach"
    echo 1000000000000 > "$WORK/clock"
    echo 5000000 > "$WORK/step.base"      # 5 ms per timed call
    echo 6000000 > "$WORK/step.stress"    # 6 ms: inside tolerance
    status_json 59.9 10 > "$WORK/status.base.json"
    status_json 59.8 11 > "$WORK/status.stress.json"
    printf 'Time: 0.200 ms\n' > "$WORK/inner-pg.base"
    printf 'Time: 0.300 ms\n' > "$WORK/inner-pg.stress"
    printf 'INNER_MS 0.100\n' > "$WORK/inner-redis.base"
    printf 'INNER_MS 0.150\n' > "$WORK/inner-redis.stress"
}
calls() { grep -c . "$WORK/calls.log" 2> /dev/null || true; }
# nn <args...>: dry or live run from an empty cwd; stdout in out, stderr in err.
nn() {
    (cd "$WORK/cwd" && bash "$NN" "$@") > "$WORK/out" 2> "$WORK/err"
}
live() { nn --apply --scratch-host-ack --out "$WORK/run" --run-id test1 --duration 2 --samples 1 "$@"; }
# fast: pre-provisioned state, fake tenant and check scripts (the env vars apply to the next live).
fast() {
    cp -r "$WORK/state-saved" "$TENANT_STATE_DIR"
    export ISOLATION_TENANT_SH=$WORK/fake-tenant.sh ISOLATION_CHECK_SH=$WORK/fake-check-ok.sh
}
has() { grep -Fq -- "$1" "$WORK/out"; }
has_err() { grep -Fq -- "$1" "$WORK/err"; }
report_has() { grep -Fq -- "$1" "$WORK/run/report.md"; }
tsv_row() { awk -F '\t' -v k="$1" -v m="$2" -v v="$3" '$2 == k && $4 == m && $9 == v {f = 1} END {exit !f}' "$WORK/run/report.tsv"; }
rc_is() { local want=$1 got=$2; [[ $want == "$got" ]] || { printf '    expected exit %s, got %s\n' "$want" "$got"; sed 's/^/    | /' "$WORK/out" "$WORK/err" | tail -15; return 1; }; }

# ----------------------------------------------------------------- dry run
default_prints_plan() {
    reset
    live_args=()
    nn; rc_is 0 $? || return 1
    has 'NOISY-NEIGHBOUR PLAN' && has 'DRY RUN: nothing executed' && has '--apply' &&
        has 'docker kill -s KILL rpgt-iso-a-gameserver' && has 'pgbench' && has 'redis-benchmark' && has 'tail /dev/zero' &&
        has 'cuvara.isolation.run=' && has 'isolation-check.sh'
}
default_makes_no_docker_call() {
    reset
    nn; rc_is 0 $? || return 1
    [[ $(calls) == 0 ]] || { cat "$WORK/calls.log"; return 1; }
}
default_writes_no_files() {
    reset
    nn --out "$WORK/run"; rc_is 0 $? || return 1
    [[ ! -e $WORK/run && ! -e $TENANT_STATE_DIR ]] && [[ -z $(ls -A "$WORK/cwd") ]]
}
plan_uses_placeholders_without_env() {
    reset
    nn; rc_is 0 $? || return 1
    has '<B:GAMESERVER_METRICS_PORT>' && has 'rpg-t-iso-a_default'
}
plan_sealed_setup_is_replayable() {
    reset
    # Exercise quoting in the printed command and preserve an explicit setting.
    local TENANT_STATE_DIR="$WORK/sealed state" command attempt
    export TENANT_STATE_DIR
    mkdir -p "$TENANT_STATE_DIR/env" || return 1
    printf 'EXAMPLE=value\n' > "$TENANT_STATE_DIR/env/sealed-a.env"
    printf 'GAMESERVER_SEALED=off\n' > "$TENANT_STATE_DIR/env/sealed-b.env"
    nn --tenant-a sealed-a --tenant-b sealed-b; rc_is 0 $? || return 1
    [[ $(grep -c '^    \$ bash -c .*GAMESERVER_SEALED=require' "$WORK/out") == 2 ]] || return 1
    # Both provision/append pairs must precede both starts, as in --apply.
    awk '
        /\$ bash .* provision sealed-a --apply$/ { if (n != 0) exit 1; n++; next }
        /\$ bash -c .*GAMESERVER_SEALED=require/ { if (n != 1 && n != 3) exit 1; n++; next }
        /\$ bash .* provision sealed-b --apply$/ { if (n != 2) exit 1; n++; next }
        /\$ bash .* start sealed-a --build-plugin --apply$/ { if (n != 4) exit 1; n++; next }
        /\$ bash .* start sealed-b --build-plugin --apply$/ { if (n != 5) exit 1; n++; next }
        END { if (n != 6) exit 1 }
    ' "$WORK/out" || return 1
    ! grep -q '^GAMESERVER_SEALED=' "$TENANT_STATE_DIR/env/sealed-a.env" || return 1
    # Replay only the two setup commands generated by our own harness; no docker.
    # A second replay must neither duplicate the append nor override sealed-b.
    for attempt in 1 2; do
        while IFS= read -r command; do
            eval "${command#    \$ }" || return 1
        done < <(grep '^    \$ bash -c .*GAMESERVER_SEALED=require' "$WORK/out")
    done
    [[ $(grep -cx 'GAMESERVER_SEALED=require' "$TENANT_STATE_DIR/env/sealed-a.env") == 1 ]] &&
        [[ $(cat "$TENANT_STATE_DIR/env/sealed-b.env") == GAMESERVER_SEALED=off ]] &&
        [[ $(calls) == 0 ]]
}
plan_resolves_from_env_files() {
    reset
    cp -r "$WORK/state-saved" "$TENANT_STATE_DIR" || return 1
    local port mem
    port=$(awk -F= '$1 == "GAMESERVER_METRICS_PORT" {print $2}' "$TENANT_STATE_DIR/env/iso-b.env" | tail -1)
    mem=$(awk -F= '$1 == "GAMESERVER_MEM_LIMIT" {print $2}' "$TENANT_STATE_DIR/env/iso-a.env" | tail -1)
    [[ -n $port ]] || { echo '    no metrics port in env'; return 1; }
    nn; rc_is 0 $? || return 1
    has "http://127.0.0.1:$port/status" && ! has '<B:GAMESERVER_METRICS_PORT>' && has "--memory ${mem:-256M}" &&
        [[ $(calls) == 0 ]]
}
plan_never_prints_secrets() {
    reset
    cp -r "$WORK/state-saved" "$TENANT_STATE_DIR" || return 1
    local key val
    nn; rc_is 0 $? || return 1
    for key in POSTGRES_GAME_PASSWORD REDIS_PASSWORD JWT_SECRET; do
        val=$(awk -F= -v k="$key" '$1 == k {print substr($0, length(k)+2)}' "$TENANT_STATE_DIR/env/iso-a.env" | tail -1)
        [[ -z $val ]] || ! grep -Fq -- "$val" "$WORK/out" || { echo "    $key value printed"; return 1; }
    done
}

# ------------------------------------------------------------------ gates
apply_without_ack_refused() {
    reset
    nn --apply --out "$WORK/run"; local rc=$?
    [[ $rc != 0 && $rc != 2 ]] && { printf '    expected exit 2, got %s\n' "$rc"; return 1; }
    [[ $rc == 2 ]] && has_err 'scratch-host-ack' && [[ $(calls) == 0 && ! -e $WORK/run && ! -e $TENANT_STATE_DIR ]]
}
env_ack_is_accepted() {
    reset
    # ISOLATION_SCRATCH_HOST=1 stands in for the flag: it gets past the ack gate and
    # fails later, on the registered stack that is "running".
    local reg
    reg=$(awk -F '\t' '$1 !~ /^#/ && $1 != "" && $1 != "environment" && $1 !~ /^tenant-/ {print $3; exit}' "$TENANT_ENVIRONMENTS_TSV")
    printf '%s\n' "$reg" > "$WORK/docker-ps.out"
    ISOLATION_SCRATCH_HOST=1 nn --apply --out "$WORK/run"; local rc=$?
    rc_is 2 "$rc" && has_err "$reg" && ! has_err 'scratch-host-ack'
}
registered_stack_running_refused() {
    reset
    local reg
    reg=$(awk -F '\t' '$1 !~ /^#/ && $1 != "" && $1 != "environment" && $1 !~ /^tenant-/ {print $3; exit}' "$TENANT_ENVIRONMENTS_TSV")
    [[ -n $reg ]] || { echo '    no registered non-tenant project in environments.tsv'; return 1; }
    printf 'some-other-project\n%s\n' "$reg" > "$WORK/docker-ps.out"
    live; rc_is 2 $? || return 1
    has_err "$reg" && has_err 'refusing' &&
        ! grep -Eq 'docker (run|exec|kill|stats|compose|inspect)' "$WORK/calls.log" && [[ ! -e $WORK/run && ! -e $TENANT_STATE_DIR ]]
}
unrelated_stack_not_refused() {
    reset; fast
    printf 'some-other-project\nrpg-t-iso-b\n' > "$WORK/docker-ps.out"
    live; rc_is 0 $? || return 1
}
existing_report_not_overwritten() {
    reset
    mkdir "$WORK/run" && echo keep > "$WORK/run/report.md"
    live; rc_is 2 $? || return 1
    [[ $(cat "$WORK/run/report.md") == keep ]]
}
usage_errors_exit_2() {
    reset
    local args rc
    for args in '--bogus' '--tenant-a' '--tenant-a A_B' '--duration 0' '--samples x' '--tolerance-pct -1' '--tenant-a same --tenant-b same' '--run-id ../x'; do
        # shellcheck disable=SC2086
        nn $args; rc=$?
        [[ $rc == 2 ]] || { printf '    "%s": expected exit 2, got %s\n' "$args" "$rc"; return 1; }
    done
    [[ $(calls) == 0 ]]
}

# --------------------------------------------------------------- live runs
passes_within_tolerance() {
    reset; fast
    live; rc_is 0 $? || return 1
    report_has '## Verdict: PASS' &&
        tsv_row metric pg_median_ms PASS && tsv_row metric redis_p95_ms PASS && tsv_row metric tick_rate_hz PASS &&
        tsv_row metric tick_p99_ms PASS && tsv_row metric gameserver_up PASS && tsv_row metric restarts_total PASS &&
        ! awk -F '\t' '$9 == "FAIL" || $9 == "NOT_MEASURED" {f = 1} END {exit !f}' "$WORK/run/report.tsv" &&
        tsv_row verdict overall PASS
}
phases_all_measured() {
    reset; fast
    live; rc_is 0 $? || return 1
    local p
    for p in cpu memory connections pgbench redis kill; do
        [[ -s $WORK/run/measure-$p.tsv ]] || { echo "    no measurement for phase $p"; return 1; }
        report_has "### Phase $p" || return 1
    done
    grep -q 'run -d --name isorun-test1-memory .*--memory 256M' "$WORK/calls.log" || grep -Eq 'run -d --name isorun-test1-memory .*--memory [0-9]+[MG]' "$WORK/calls.log"
}
exceeding_tolerance_fails() {
    reset; fast
    echo 200000000 > "$WORK/step.stress"    # 200 ms against a 5 ms baseline
    live; rc_is 1 $? || return 1
    report_has '## Verdict: FAIL' && tsv_row metric pg_median_ms FAIL && tsv_row metric redis_p95_ms FAIL && tsv_row verdict overall FAIL
}
tick_drop_fails() {
    reset; fast
    status_json 30 10 > "$WORK/status.stress.json"
    live; rc_is 1 $? || return 1
    tsv_row metric tick_rate_hz FAIL
}
tick_p99_rise_fails() {
    reset; fast
    status_json 59.8 90 > "$WORK/status.stress.json"
    live; rc_is 1 $? || return 1
    tsv_row metric tick_p99_ms FAIL
}
restart_fails() {
    reset; fast
    echo 1 > "$WORK/restarts.stress"
    live; rc_is 1 $? || return 1
    tsv_row metric restarts_total FAIL
}
header_before_first_measurement() {
    reset; fast
    live; rc_is 0 $? || return 1
    local bad
    bad=$(grep -E 'docker (exec|stats|inspect|run|kill)|curl ' "$WORK/calls.log" | grep -v '^report=yes' || true)
    [[ -z $bad ]] || { printf '    call before the report header:\n%s\n' "$bad"; return 1; }
    grep -q 'docker exec' "$WORK/calls.log" && grep -q 'docker stats' "$WORK/calls.log" &&
        # The only call allowed without the header is the safety gate (docker ps).
        [[ $(grep '^report=no' "$WORK/calls.log" | grep -vc 'docker ps --format') == 0 ]]
}
expected_values_in_header() {
    reset; fast
    live; rc_is 0 $? || return 1
    local expected=1 line
    for line in 'Expected values (written before any measurement)' 'tick rate' 'tick p99' 'Postgres and Redis probe latency' 'OOM-killed or restarted' 'refused' 'kill -9'; do
        report_has "$line" || { printf '    header lacks: %s\n' "$line"; return 1; }
    done
    # Expected values come before the first measured table in the file.
    local exp_line first_table
    exp_line=$(grep -n 'Expected values' "$WORK/run/report.md" | head -1 | cut -d: -f1)
    first_table=$(grep -n '^## Baseline' "$WORK/run/report.md" | head -1 | cut -d: -f1)
    ((exp_line < first_table)) || return 1
    : "$expected"
}
tolerance_labelled_proposal() {
    reset; fast
    live --tolerance-pct 35; rc_is 0 $? || return 1
    report_has 'PROPOSAL, UNMEASURED' && report_has '35%' && report_has 'PROPOSAL' && report_has 'UNMEASURED'
}
cross_tenant_probes_refused_pass() {
    reset; fast
    live; rc_is 0 $? || return 1
    report_has 'Cross-tenant reachability' && tsv_row probe rpgt-iso-b-redis:6379 PASS && tsv_row probe rpgt-iso-b-postgres-game:5432 PASS &&
        tsv_row probe 172.30.0.9:6379 PASS && ! awk -F '\t' '$2 == "probe" && $9 == "FAIL" {f = 1} END {exit !f}' "$WORK/run/report.tsv"
}
reached_probe_fails() {
    reset; fast
    printf 'rpgt-iso-a-redis\nrpgt-iso-b-redis\n' > "$WORK/reach"
    live; rc_is 1 $? || return 1
    tsv_row probe rpgt-iso-b-redis:6379 FAIL && tsv_row probe rpgt-iso-b-postgres:5432 PASS && report_has '## Verdict: FAIL'
}
broken_control_probe_not_measured() {
    reset; fast
    : > "$WORK/reach"
    live; rc_is 3 $? || return 1
    report_has 'NOT_MEASURED' && report_has 'refusal proves nothing' && ! tsv_row probe rpgt-iso-b-redis:6379 PASS &&
        report_has '## Verdict: INCOMPLETE'
}
missing_status_field_not_measured() {
    reset; fast
    printf '{"ok": true, "tick_p99_ms": 10}\n' > "$WORK/status.base.json"
    printf '{"ok": true, "tick_p99_ms": 11}\n' > "$WORK/status.stress.json"
    live; rc_is 3 $? || return 1
    tsv_row metric tick_rate_hz NOT_MEASURED && ! tsv_row metric tick_rate_hz PASS && report_has '## Verdict: INCOMPLETE'
}
missing_p99_everywhere_not_measured() {
    reset; fast
    printf '{"ok": true, "achieved_tick_hz": 60}\n' > "$WORK/status.base.json"
    cp "$WORK/status.base.json" "$WORK/status.stress.json"
    live; rc_is 3 $? || return 1
    tsv_row metric tick_p99_ms NOT_MEASURED && ! tsv_row metric tick_p99_ms PASS
}
p99_from_metrics_histogram() {
    reset; fast
    printf '{"ok": true, "achieved_tick_hz": 60}\n' > "$WORK/status.base.json"
    cp "$WORK/status.base.json" "$WORK/status.stress.json"
    touch "$WORK/metrics-hist"
    live; rc_is 0 $? || return 1
    tsv_row metric tick_p99_ms PASS && awk -F '\t' '$2 == "metric" && $4 == "tick_p99_ms" && $5 == "100.000" {f = 1} END {exit !f}' "$WORK/run/report.tsv"
}
static_check_failure_aborts() {
    reset; fast
    printf '#!/usr/bin/env bash\necho "FAIL ports: A.REDIS_PORT == B.REDIS_PORT"\nexit 1\n' > "$WORK/fake-check.sh"
    ISOLATION_CHECK_SH=$WORK/fake-check.sh live; rc_is 1 $? || return 1
    report_has 'FAIL ports' && report_has 'ABORTED' && ! grep -q 'docker run -d' "$WORK/calls.log" && ! grep -q 'curl ' "$WORK/calls.log"
}
provision_failure_aborts() {
    reset
    printf '#!/usr/bin/env bash\nexit 1\n' > "$WORK/fake-tenant-fail.sh"
    ISOLATION_TENANT_SH=$WORK/fake-tenant-fail.sh live; rc_is 1 $? || return 1
    report_has 'ABORTED' && ! grep -q 'docker run' "$WORK/calls.log"
}
cleanup_removes_stress_and_stops_tenants() {
    reset; fast
    live; rc_is 0 $? || return 1
    grep -q 'docker rm -f stressid1' "$WORK/calls.log" &&
        grep -q 'docker compose -p rpg-t-iso-a .* down' "$WORK/calls.log" && grep -q 'docker compose -p rpg-t-iso-b .* down' "$WORK/calls.log" &&
        [[ ! -e $WORK/stressed ]]
}
keep_leaves_tenants_running() {
    reset; fast
    live --keep; rc_is 0 $? || return 1
    ! grep -q ' down' "$WORK/calls.log" && grep -q 'docker rm -f stressid1' "$WORK/calls.log"
}
cleanup_runs_on_failure() {
    reset; fast
    echo 200000000 > "$WORK/step.stress"
    live; rc_is 1 $? || return 1
    grep -q 'docker rm -f stressid1' "$WORK/calls.log" && grep -q ' down' "$WORK/calls.log"
}
stress_containers_labelled() {
    reset; fast
    live; rc_is 0 $? || return 1
    local phase
    for phase in cpu memory connections pgbench redis; do
        grep -q "docker run -d --name isorun-test1-$phase --label cuvara.isolation.run=test1 " "$WORK/calls.log" || { echo "    unlabelled: $phase"; return 1; }
    done
    grep -q 'docker kill -s KILL rpgt-iso-a-gameserver' "$WORK/calls.log"
}
cpu_burn_capped_to_tenant_a_budget() {
    reset; fast
    # Last assignment wins in the env file: A's game server budget is 2.5 CPUs.
    echo 'GAMESERVER_CPU_LIMIT=2.5' >> "$TENANT_STATE_DIR/env/iso-a.env"
    live; rc_is 0 $? || return 1
    local line
    line=$(grep -F 'docker run -d --name isorun-test1-cpu ' "$WORK/calls.log")
    [[ -n $line ]] || { echo '    no cpu stress call'; return 1; }
    # Cap equals A's limit, loops are the cap rounded up, never an unbounded per-host-CPU burn.
    [[ $line == *' --cpus 2.5 '* && $line == *'--label com.docker.compose.project=rpg-t-iso-a '* ]] &&
        [[ $line == *'--label cuvara.isolation.run=test1 '* && $line =~ \ sh\ 3$ ]] || { printf '    bad cpu call: %s\n' "$line"; return 1; }
    # A sub-CPU budget still runs one loop.
    reset; fast
    echo 'GAMESERVER_CPU_LIMIT=0.5' >> "$TENANT_STATE_DIR/env/iso-a.env"
    live; rc_is 0 $? || return 1
    line=$(grep -F 'docker run -d --name isorun-test1-cpu ' "$WORK/calls.log")
    [[ $line == *' --cpus 0.5 '* && $line =~ \ sh\ 1$ ]] || { printf '    bad 0.5 cpu call: %s\n' "$line"; return 1; }
}
cpu_cap_defaults_to_one_cpu() {
    reset
    nn; rc_is 0 $? || return 1
    has '--cpus 1.0' && has 'com.docker.compose.project=rpg-t-iso-a'
}
stress_containers_carry_project_label_and_cpu_cap() {
    reset; fast
    live; rc_is 0 $? || return 1
    local phase line
    for phase in cpu memory connections pgbench redis; do
        line=$(grep -F "docker run -d --name isorun-test1-$phase " "$WORK/calls.log")
        [[ $line == *'--label com.docker.compose.project=rpg-t-iso-a '* ]] || { echo "    no project label: $phase"; return 1; }
        [[ $line == *' --cpus '* ]] || { echo "    no --cpus: $phase"; return 1; }
    done
    # Client-side generators are capped at 1.0 CPU by default.
    for phase in connections pgbench redis; do
        grep -F "docker run -d --name isorun-test1-$phase " "$WORK/calls.log" | grep -Fq -- ' --cpus 1.0 ' || { echo "    client not capped: $phase"; return 1; }
    done
}
client_cpu_cap_overridable() {
    reset; fast
    ISOLATION_CLIENT_CPUS=0.5 live; rc_is 0 $? || return 1
    grep -F 'docker run -d --name isorun-test1-pgbench ' "$WORK/calls.log" | grep -Fq -- ' --cpus 0.5 '
}
every_b_ip_is_probed() {
    reset; fast
    printf '172.30.0.9 172.31.0.9 \n' > "$WORK/b-ips"
    live; rc_is 0 $? || return 1
    tsv_row probe 172.30.0.9:6379 PASS && tsv_row probe 172.31.0.9:6379 PASS &&
        tsv_row probe 172.31.0.9:5432 PASS && tsv_row probe rpgt-iso-b-redis:6379 PASS
}
second_b_ip_reached_fails() {
    reset; fast
    printf '172.30.0.9 172.31.0.9 \n' > "$WORK/b-ips"
    printf 'rpgt-iso-a-redis\n172.31.0.9\n' > "$WORK/reach"
    live; rc_is 1 $? || return 1
    tsv_row probe 172.31.0.9:6379 FAIL && tsv_row probe 172.30.0.9:6379 PASS
}
no_b_ip_is_not_measured() {
    reset; fast
    : > "$WORK/b-ips"
    live; rc_is 3 $? || return 1
    report_has 'no IP found' && tsv_row probe 'rpgt-iso-b-redis:6379 by IP' NOT_MEASURED && tsv_row probe rpgt-iso-b-redis:6379 PASS
}
report_files_written() {
    reset; fast
    live; rc_is 0 $? || return 1
    [[ -s $WORK/run/report.md && -s $WORK/run/report.tsv ]] &&
        head -1 "$WORK/run/report.tsv" | grep -q $'^run_id\tkind\tphase\tmetric\tbaseline\tstressed\tdelta_pct\tlimit\tverdict$' &&
        report_has 'run id: test1' && report_has 'git SHA' && report_has 'host:'
}
real_tenants_end_to_end() {
    # The real tenant.sh, provision-tenant.sh and isolation-check.sh against the docker shim.
    reset
    unset ISOLATION_TENANT_SH ISOLATION_CHECK_SH
    live; rc_is 0 $? || return 1
    report_has '## Static isolation check: PASS' && report_has '## Verdict: PASS' &&
        [[ -f $TENANT_STATE_DIR/env/iso-a.env && -f $TENANT_STATE_DIR/env/iso-b.env ]] &&
        grep -q 'docker compose -p rpg-t-iso-a .* up -d' "$WORK/calls.log" && grep -q 'docker compose -p rpg-t-iso-b .* down' "$WORK/calls.log"
}
new_metrics_judged() {
    reset; fast
    live; rc_is 0 $? || return 1
    tsv_row metric tick_p50_ms PASS && tsv_row metric rtt_median_ms PASS && tsv_row metric rtt_p95_ms PASS
}
sealed_and_default_state() {
    reset
    unset ISOLATION_TENANT_SH ISOLATION_CHECK_SH TENANT_STATE_DIR
    # Use a temporary harness deployment: never write state into the real repo.
    export TENANT_STATE_DIR=$WORK/state
    live; rc_is 0 $? || return 1
    grep -qx 'GAMESERVER_SEALED=require' "$TENANT_STATE_DIR/env/iso-a.env" &&
        grep -qx 'GAMESERVER_SEALED=require' "$TENANT_STATE_DIR/env/iso-b.env" &&
        grep -q 'docker build -f nakama-plugin.Dockerfile' "$WORK/calls.log"
}
zero_rate_not_ready() {
    reset; fast
    status_json 0 10 > "$WORK/status.base.json"
    ISOLATION_READY_TRIES=2 live; rc_is 1 $? && report_has 'ABORTED' &&
        [[ ! -f $WORK/run/measure-baseline.tsv ]]
}
tick_p50_rise_fails() {
    reset; fast
    sed -i 's/"tick_p50_ms": 5/"tick_p50_ms": 50/' "$WORK/status.stress.json"
    live; rc_is 1 $? && tsv_row metric tick_p50_ms FAIL
}
rtt_failure_not_measured() {
    reset; fast; touch "$WORK/rtt-fail"
    live; rc_is 3 $? && tsv_row metric rtt_median_ms NOT_MEASURED && ! tsv_row metric rtt_median_ms PASS
}
p50_from_metrics_histogram() {
    reset; fast
    printf '{"ok": true, "achieved_tick_hz": 60}\n' > "$WORK/status.base.json"
    cp "$WORK/status.base.json" "$WORK/status.stress.json"
    touch "$WORK/metrics-hist"
    live; rc_is 0 $? || return 1
    awk -F '\t' '$2 == "metric" && $4 == "tick_p50_ms" && $5 == "10.000" && $9 == "PASS" {f=1} END {exit !f}' "$WORK/run/report.tsv"
}
shell_syntax() { bash -n "$NN" && bash -n "$HERE/noisy_neighbour_test.sh"; }

inner_probes_normal() {
    reset; fast
    live; rc_is 0 $? || return 1
    tsv_row metric pg_inner_median_ms PASS && tsv_row metric redis_inner_p95_ms PASS &&
        grep -q $'^pg_inner_median_ms\t0.200$' "$WORK/run/measure-baseline.tsv" &&
        grep -q $'^redis_inner_median_ms\t0.150$' "$WORK/run/measure-cpu.tsv"
}
inner_probes_invalid() {
    reset; fast
    printf 'Time: garbage ms\nTime: -1 ms\n' > "$WORK/inner-pg.stress"
    : > "$WORK/inner-redis.stress"
    live; rc_is 1 $? || return 1
    tsv_row metric pg_inner_p95_ms NOT_MEASURED && tsv_row metric redis_inner_median_ms NOT_MEASURED &&
        tsv_row metric pg_inner_failed_probes FAIL && tsv_row metric redis_inner_failed_probes FAIL
}
inner_probes_failed_exit() {
    reset; fast; touch "$WORK/inner-fail"
    live; rc_is 3 $? || return 1
    tsv_row metric pg_inner_median_ms NOT_MEASURED && tsv_row metric redis_inner_p95_ms NOT_MEASURED &&
        grep -q $'^pg_inner_failed_probes\t1$' "$WORK/run/measure-baseline.tsv"
}
inner_probes_outside_bound() {
    reset; fast
    printf 'Time: 10.201 ms\n' > "$WORK/inner-pg.stress"
    printf 'INNER_MS 10.101\n' > "$WORK/inner-redis.stress"
    live; rc_is 1 $? || return 1
    tsv_row metric pg_inner_median_ms FAIL && tsv_row metric pg_inner_p95_ms FAIL &&
        tsv_row metric redis_inner_median_ms FAIL && tsv_row metric redis_inner_p95_ms FAIL
}
exec_controls_info() {
    reset; fast
    live; rc_is 0 $? || return 1
    tsv_row metric exec_pg_median_ms INFO && tsv_row metric exec_redis_p95_ms INFO &&
        tsv_row metric pg_minus_exec_median_ms INFO &&
        grep -q $'^pg_minus_exec_median_ms\t0.000$' "$WORK/run/measure-cpu.tsv" &&
        [[ $(grep -c 'docker exec rpgt-iso-b-postgres-game true$' "$WORK/calls.log") == 7 ]] &&
        [[ $(grep -c 'docker exec rpgt-iso-b-redis true$' "$WORK/calls.log") == 7 ]]
}
exec_control_failure() {
    reset; fast; touch "$WORK/exec-fail"
    live; rc_is 3 $? || return 1
    tsv_row metric exec_pg_median_ms NOT_MEASURED && tsv_row metric exec_redis_p95_ms NOT_MEASURED &&
        tsv_row metric exec_pg_failed_probes INFO &&
        tsv_row metric pg_minus_exec_median_ms NOT_MEASURED
}
sealed_missing_env_aborts() {
    reset; fast
    rm "$TENANT_STATE_DIR/env/iso-a.env"
    live; rc_is 1 $? || return 1
    report_has 'sealed setup iso-a failed' && ! grep -q ' up -d' "$WORK/calls.log"
}
sealed_append_failure_aborts() {
    reset; fast
    # procfs is read-only even when this suite runs as root.
    rm "$TENANT_STATE_DIR/env/iso-a.env"
    ln -s /proc/version "$TENANT_STATE_DIR/env/iso-a.env"
    live; rc_is 1 $? || return 1
    report_has 'sealed setup iso-a failed' && ! grep -q ' up -d' "$WORK/calls.log"
}

run_case 'persistent probes parse timing and RESP samples' inner_probes_normal
run_case 'garbage and empty inner output is NOT_MEASURED with failed counts' inner_probes_invalid
run_case 'failed inner command invalidates timing output' inner_probes_failed_exit
run_case 'inner metrics use the same baseline plus 10 ms bounds' inner_probes_outside_bound
run_case 'exec controls are measured each phase and residuals are INFO' exec_controls_info
run_case 'failed exec controls are NOT_MEASURED with failed count' exec_control_failure
run_case 'sealed setup aborts when provision leaves no env file' sealed_missing_env_aborts
run_case 'sealed setup aborts when its append fails' sealed_append_failure_aborts

run_case 'default run prints the plan, exits 0' default_prints_plan
run_case 'default run makes no docker, curl or tenant call' default_makes_no_docker_call
run_case 'default run writes no file and no tenant state' default_writes_no_files
run_case 'plan shows placeholders when the tenant env files do not exist' plan_uses_placeholders_without_env
run_case 'plan prints replayable conditional sealed setup before plugin-building starts' plan_sealed_setup_is_replayable
run_case 'plan resolves ports and limits from existing env files, still no call' plan_resolves_from_env_files
run_case 'plan never prints a secret value' plan_never_prints_secrets
run_case '--apply without the scratch-host ack exits 2, no docker call' apply_without_ack_refused
run_case 'ISOLATION_SCRATCH_HOST=1 counts as the ack' env_ack_is_accepted
run_case '--apply refuses while a registered non-tenant project is running' registered_stack_running_refused
run_case '--apply is not refused by unrelated running projects' unrelated_stack_not_refused
run_case '--apply does not overwrite an existing report' existing_report_not_overwritten
run_case 'usage errors exit 2 without any call' usage_errors_exit_2
run_case 'shimmed run within tolerance: PASS, exit 0, every metric PASS' passes_within_tolerance
run_case 'every stress phase is measured and reported' phases_all_measured
run_case 'report header with expected values exists before the first measurement call' header_before_first_measurement
run_case 'expected values name every metric and precede the tables' expected_values_in_header
run_case 'tolerance is labelled PROPOSAL / UNMEASURED' tolerance_labelled_proposal
run_case 'B latency beyond tolerance: FAIL, exit 1' exceeding_tolerance_fails
run_case 'B tick rate drop: FAIL' tick_drop_fails
run_case 'B tick p99 rise: FAIL' tick_p99_rise_fails
run_case 'B container restart: FAIL' restart_fails
run_case 'refused cross-tenant probes (by name and by IP): PASS' cross_tenant_probes_refused_pass
run_case 'a cross-tenant probe that connects: FAIL, exit 1' reached_probe_fails
run_case 'a broken control probe makes the probes NOT_MEASURED, exit 3' broken_control_probe_not_measured
run_case 'missing /status field is NOT_MEASURED, never PASS' missing_status_field_not_measured
run_case 'tick p99 absent from /status and /metrics is NOT_MEASURED' missing_p99_everywhere_not_measured
run_case 'tick p99 is derived from the /metrics histogram window' p99_from_metrics_histogram
run_case 'static check FAIL aborts before any stress or measurement' static_check_failure_aborts
run_case 'provision failure aborts and stops nothing it did not start' provision_failure_aborts
run_case 'cleanup removes stress containers and stops both tenants' cleanup_removes_stress_and_stops_tenants
run_case '--keep leaves the tenants running' keep_leaves_tenants_running
run_case 'cleanup also runs after a FAIL' cleanup_runs_on_failure
run_case 'stress containers carry the run-id label' stress_containers_labelled
run_case 'cpu burn is capped at the tenant A GAMESERVER_CPU_LIMIT, sized loops, labelled' cpu_burn_capped_to_tenant_a_budget
run_case 'plan shows the default 1.0 CPU cap and the compose project label' cpu_cap_defaults_to_one_cpu
run_case 'every stress container carries the A project label and a --cpus cap' stress_containers_carry_project_label_and_cpu_cap
run_case 'client generator CPU cap is overridable' client_cpu_cap_overridable
run_case 'every IP of each B container is probed' every_b_ip_is_probed
run_case 'a second B IP that connects: FAIL, exit 1' second_b_ip_reached_fails
run_case 'a B container with no IP is NOT_MEASURED, never PASS' no_b_ip_is_not_measured
run_case 'report.md and report.tsv are written with the run header' report_files_written
run_case 'real tenant.sh, provision-tenant.sh and isolation-check.sh end to end (docker shimmed)' real_tenants_end_to_end
run_case 'bash -n on noisy-neighbour.sh and this test' shell_syntax
run_case 'tick p50 and RTT metrics have PASS verdicts' new_metrics_judged
run_case 'tick p50 outside tolerance fails' tick_p50_rise_fails
run_case 'failed TCP RTT is NOT_MEASURED' rtt_failure_not_measured
run_case 'tick p50 uses the same histogram window as p99' p50_from_metrics_histogram
run_case 'sealed mode is set before starting both tenants' sealed_and_default_state
run_case 'startup zero tick rate cannot become the control baseline' zero_rate_not_ready

printf '%d cases, %d passed, %d failed\n' "$cases" "$((cases-failures))" "$failures"
(( failures == 0 ))
