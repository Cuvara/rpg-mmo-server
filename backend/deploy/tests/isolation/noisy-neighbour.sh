#!/usr/bin/env bash
# Live noisy-neighbour procedure for two tenants on ONE host (ClickUp J1: tenant A
# load or a crash must not move tenant B).
#
#   noisy-neighbour.sh [--apply --scratch-host-ack] [options]
#
# Default: print the numbered plan (every command, with tenant ids, compose projects
# and ports resolved from the tenant env files when they exist, placeholders
# otherwise) and exit 0. No docker call, no file written.
# --apply runs it. That PROVISIONS, STARTS and STRESSES two tenants, and kills a game
# server: run it only on a scratch host. --apply is refused without --scratch-host-ack
# (or ISOLATION_SCRATCH_HOST=1) and while a non-tenant stack from environments.tsv runs.
#
# Options:
#   --tenant-a <id> --tenant-b <id>   default iso-a / iso-b (A is stressed, B is measured)
#   --run-id <id>                     default <UTC timestamp>-<random hex>
#   --out <dir>                       default ./isolation-runs/<run id>
#   --duration <s>                    seconds per stress phase (default 30)
#   --samples <n>                     latency samples per measurement (default 20)
#   --tolerance-pct <n>               allowed drift of B from its baseline (default 20).
#                                     A PROPOSAL; UNMEASURED on real hardware.
#   --floor-ms <n>                    absolute latency slack added to the tolerance (default 10).
#                                     Also a PROPOSAL; the probes include docker-exec overhead.
#   --keep                            leave both tenants running at the end
#
# Environment: ISOLATION_CLIENT_CPUS (default 1.0) caps the load-generator containers
# (connection flood, pgbench, redis-benchmark). The cpu burn is capped at A's
# GAMESERVER_CPU_LIMIT, so no phase asks for more CPU than a tenant could use.
#
# Cleanup: a run stops the tenants it provisioned but does not deprovision them. Remove
# them with: bash tenant/tenant.sh deprovision <id> --apply (see docs/TENANT-ISOLATION.md).
#
# Exit: 0 no FAIL and nothing NOT_MEASURED; 1 a metric or probe FAILed or the run
# aborted; 2 usage error or refused to run; 3 no FAIL but something is NOT_MEASURED
# (the run proves nothing about that metric).
#
# Every external call goes through a small function (dk, http_get, now_ns, do_sleep,
# ...) and every external binary is looked up on PATH, so the offline test can shim them.
set -uo pipefail

HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
TENANT_SH=${ISOLATION_TENANT_SH:-$DEPLOY/tenant/tenant.sh}
CHECK_SH=${ISOLATION_CHECK_SH:-$HERE/isolation-check.sh}
ENVIRONMENTS_TSV=${TENANT_ENVIRONMENTS_TSV:-$DEPLOY/environments.tsv}
STATE_DIR=$(realpath -m -- "${TENANT_STATE_DIR:-$DEPLOY/tenant/state}")
STRESS_IMAGE=${ISOLATION_STRESS_IMAGE:-alpine:3.20}
PG_IMAGE=${ISOLATION_PG_IMAGE:-postgres:16.4-alpine}
REDIS_IMAGE=${ISOLATION_REDIS_IMAGE:-redis:7.4-alpine}
LABEL_KEY=cuvara.isolation.run
# Client-side stress containers (connection flood, pgbench, redis-benchmark) are capped at this
# many CPUs so the load generator cannot exceed tenant A's own budget by much.
CLIENT_CPUS=${ISOLATION_CLIENT_CPUS:-1.0}
TAB=$'\t'
PHASES=(cpu memory connections pgbench redis kill)

# ------------------------------------------------------------- shimmable calls
dk() { docker "$@"; }
http_get() { curl -fsS --max-time 5 "$1"; }
now_ns() { date +%s%N; }
now_utc() { date -u +%Y%m%dT%H%M%SZ; }
now_iso() { date -u +%Y-%m-%dT%H:%M:%SZ; }
do_sleep() { sleep "$1"; }
git_sha() { git -C "$DEPLOY" rev-parse HEAD 2> /dev/null || printf 'unknown\n'; }
host_uname() { uname -a; }
host_cpus() { nproc 2> /dev/null || printf '2\n'; }
rand_hex() { od -An -N3 -tx1 /dev/urandom 2> /dev/null | tr -d ' \n' || printf '%06x' "$RANDOM"; }

usage() {
    cat <<'USAGE'
Usage: noisy-neighbour.sh [--apply --scratch-host-ack] [--tenant-a <id>] [--tenant-b <id>]
       [--run-id <id>] [--out <dir>] [--duration <s>] [--samples <n>]
       [--tolerance-pct <n>] [--floor-ms <n>] [--keep]
  Without --apply: print the plan and exit 0 (no docker call, no file written).
  With --apply: provision, start and stress two tenants. Scratch host only.
USAGE
}
die_usage() { printf 'noisy-neighbour: %s\n' "$1" >&2; usage >&2; exit 2; }

# ------------------------------------------------------------------- arguments
APPLY=0 ACK=0 KEEP=0
TENANT_A=iso-a TENANT_B=iso-b RUN_ID='' OUT='' DURATION=30 SAMPLES=20 TOLERANCE=20 FLOOR_MS=10
need_value() { [[ $# -ge 2 && -n $2 ]] || die_usage "$1 needs a value"; }
while [[ $# -gt 0 ]]; do
    case "$1" in
        --apply) APPLY=1 ;;
        --scratch-host-ack) ACK=1 ;;
        --keep) KEEP=1 ;;
        --tenant-a) need_value "$@"; TENANT_A=$2; shift ;;
        --tenant-b) need_value "$@"; TENANT_B=$2; shift ;;
        --run-id) need_value "$@"; RUN_ID=$2; shift ;;
        --out) need_value "$@"; OUT=$2; shift ;;
        --duration) need_value "$@"; DURATION=$2; shift ;;
        --samples) need_value "$@"; SAMPLES=$2; shift ;;
        --tolerance-pct) need_value "$@"; TOLERANCE=$2; shift ;;
        --floor-ms) need_value "$@"; FLOOR_MS=$2; shift ;;
        -h|--help) usage; exit 0 ;;
        *) die_usage "unknown argument: $1" ;;
    esac
    shift
done
[[ ${ISOLATION_SCRATCH_HOST:-0} == 1 ]] && ACK=1
id_re='^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$'
for t in "$TENANT_A" "$TENANT_B"; do
    [[ $t =~ $id_re && $t != *--* ]] || die_usage "invalid tenant id: $t"
done
[[ $TENANT_A != "$TENANT_B" ]] || die_usage 'tenant A and tenant B must differ'
[[ $DURATION =~ ^[1-9][0-9]*$ ]] || die_usage '--duration must be a positive integer'
[[ $SAMPLES =~ ^[1-9][0-9]*$ ]] || die_usage '--samples must be a positive integer'
[[ $TOLERANCE =~ ^[0-9]+(\.[0-9]+)?$ ]] || die_usage '--tolerance-pct must be a non-negative number'
[[ $FLOOR_MS =~ ^[0-9]+(\.[0-9]+)?$ ]] || die_usage '--floor-ms must be a non-negative number'
if [[ -z $RUN_ID ]]; then RUN_ID=$(now_utc)-$(rand_hex); fi
[[ $RUN_ID =~ ^[A-Za-z0-9][A-Za-z0-9_.-]*$ ]] || die_usage '--run-id may contain only letters, digits, . _ -'
[[ -n $OUT ]] || OUT=./isolation-runs/$RUN_ID
LABEL=$LABEL_KEY=$RUN_ID

# ------------------------------------------------------------ tenant resolution
# Parse KEY=VALUE text, last active assignment wins, CR and one pair of quotes
# stripped. The file is never sourced.
# Env files are parsed as KEY=VALUE text (never sourced), last active assignment wins,
# CR and one pair of quotes stripped. Parsed once per side into a cache, in bash only:
# the plan and the measurement loops read dozens of values.
declare -A SIDE_ID SIDE_ENV ENVC ENVC_LOADED
env_file() { printf '%s/env/%s.env\n' "$STATE_DIR" "$1"; }
SIDE_ID[A]=$TENANT_A SIDE_ID[B]=$TENANT_B
SIDE_ENV[A]=$(env_file "$TENANT_A") SIDE_ENV[B]=$(env_file "$TENANT_B")
side_id() { printf '%s' "${SIDE_ID[$1]}"; }
side_env() { printf '%s' "${SIDE_ENV[$1]}"; }
load_env() { # <A|B>: (re)read the side's env file into the cache
    local side=$1 line key val
    ENVC_LOADED[$side]=1
    [[ -r ${SIDE_ENV[$side]} ]] || return 0
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        [[ $line =~ ^([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]] || continue
        key=${BASH_REMATCH[1]} val=${BASH_REMATCH[2]}
        if [[ $val =~ ^\"(.*)\"$ || $val =~ ^\'(.*)\'$ ]]; then val=${BASH_REMATCH[1]}; fi
        ENVC["$side:$key"]=$val
    done < "${SIDE_ENV[$side]}"
}
# tv <A|B> <KEY> [default]: (reads the cache: call load_env in the MAIN shell first; a
# cache filled inside $(...) is lost) value from the tenant env file. Without the file: the
# default, or an <A:KEY> placeholder when none is given. With the file: the value,
# or the default when the value is empty and a default is given.
tv() {
    local side=$1 key=$2 value
    if [[ -r ${SIDE_ENV[$side]} ]]; then
        value=${ENVC["$side:$key"]:-}
        if [[ -n $value || $# -lt 3 ]]; then printf '%s' "$value"; else printf '%s' "$3"; fi
    elif [[ $# -ge 3 ]]; then
        printf '%s' "$3"
    else
        printf '<%s:%s>' "$side" "$key"
    fi
}
project() { printf 'rpg-t-%s' "${SIDE_ID[$1]}"; }
prefix() { printf 'rpgt-%s' "${SIDE_ID[$1]}"; }
# Assumes the compose default network <project>_default (docker-compose.yml declares no
# top-level networks:). A tenant on other networks is still probed by every IP, see run_probes.
network() { printf 'rpg-t-%s_default' "${SIDE_ID[$1]}"; }
cname() { printf 'rpgt-%s-%s' "${SIDE_ID[$1]}" "$2"; }
stress_name() { printf 'isorun-%s-%s' "$RUN_ID" "$1"; }
load_env A; load_env B

# ------------------------------------------------------------- command builders
# Each builder fills the CMD array. The plan prints it; --apply runs it. One source
# of truth, so the plan cannot drift from what runs.
CMD=()
b_tenant() {
    CMD=(bash "$TENANT_SH" "$1" "$2")
    [[ $1 != start ]] || CMD+=(--build-plugin)
    CMD+=(--apply)
}
b_sealed() {
    CMD=(bash -c '[[ -f $1 ]] || exit 1; if ! grep -q "^GAMESERVER_SEALED=" "$1"; then printf "GAMESERVER_SEALED=require\n" >> "$1"; fi'
        bash "$STATE_DIR/env/$1.env")
}
b_check() { CMD=(bash "$CHECK_SH" "$(side_env A)" "$(side_env B)"); }
b_pg_probe() { CMD=(docker exec "$(cname B postgres-game)" psql -U "$(tv B POSTGRES_GAME_USER)" -d "$(tv B POSTGRES_GAME_DB)" -tAc 'select 1'); }
b_exec_pg_probe() { CMD=(docker exec "$(cname B postgres-game)" true); }
b_exec_redis_probe() { CMD=(docker exec "$(cname B redis)" true); }
b_redis_probe() {
    if [[ -n $(tv B REDIS_PASSWORD x) && $(tv B REDIS_PASSWORD x) != x ]]; then
        CMD=(docker exec -e REDISCLI_AUTH "$(cname B redis)" redis-cli --no-auth-warning PING)
    else
        CMD=(docker exec "$(cname B redis)" redis-cli PING)
    fi
}
b_stats() { CMD=(docker stats --no-stream --format "{{.Name}}${TAB}{{.CPUPerc}}${TAB}{{.MemPerc}}" "$(cname B gameserver)" "$(cname B postgres-game)" "$(cname B redis)"); }
b_inspect() { CMD=(docker inspect -f "{{.Name}}${TAB}{{.RestartCount}}${TAB}{{.State.OOMKilled}}${TAB}{{.State.Running}}" "$@"); }
# Every stress container carries the run-id label (cleanup) and tenant A's compose project
# label, so docker ps lists it with A. The label is bookkeeping, not a limit: what bounds
# each container is its own --cpus / --memory, set per phase below.
stress_flags() { # <phase>: sets FLAGS (name and labels)
    FLAGS=(--name "$(stress_name "$1")" --label "$LABEL" --label "com.docker.compose.project=$(project A)")
}
# cpu_loops <cpus>: busy loops that fill a --cpus quota (rounded up, at least one).
cpu_loops() { awk -v c="$1" 'BEGIN { n = int(c); if (n < c) n++; if (n < 1) n = 1; print n }'; }
b_stress() {
    local phase=$1 net_a mem cpu_a
    net_a=$(network A)
    mem=$(tv A GAMESERVER_MEM_LIMIT 256M)
    cpu_a=$(tv A GAMESERVER_CPU_LIMIT 1.0)
    stress_flags "$phase"
    case $phase in
        cpu)
            # Bounded to A's game server CPU budget (GAMESERVER_CPU_LIMIT): the most CPU one
            # of A's services may use. One busy loop per started CPU of the cap.
            CMD=(docker run -d "${FLAGS[@]}" --network "$net_a" --cpus "$cpu_a" "$STRESS_IMAGE"
                timeout "$((DURATION + 30))" sh -c 'i=0; while [ "$i" -lt "$1" ]; do (while :; do :; done) & i=$((i+1)); done; wait' sh "$(cpu_loops "$cpu_a")") ;;
        memory)
            # `tail /dev/zero` buffers an endless line, so the container grows until its
            # own cgroup limit (A's GAMESERVER_MEM_LIMIT) kills it. Swap is capped equal;
            # the CPU it burns while growing is capped at A's game server CPU budget.
            CMD=(docker run -d "${FLAGS[@]}" --network "$net_a"
                --memory "$mem" --memory-swap "$mem" --cpus "$cpu_a" "$STRESS_IMAGE"
                timeout "$((DURATION + 30))" tail /dev/zero) ;;
        connections)
            # Host network: floods the ports A publishes on the host loopback. The client CPU
            # is capped at CLIENT_CPUS; the flood itself is bounded by the host, not by A.
            CMD=(docker run -d "${FLAGS[@]}" --network host --cpus "$CLIENT_CPUS" "$STRESS_IMAGE"
                timeout "$((DURATION + 30))" sh -c 'while :; do i=0; while [ "$i" -lt 50 ]; do nc -w1 127.0.0.1 "$1" < /dev/null > /dev/null 2>&1 & head -c 256 /dev/urandom | nc -u -w1 127.0.0.1 "$2" > /dev/null 2>&1 & i=$((i+1)); done; wait; done' sh "$(tv A GATEWAY_CONTAINER_PORT)" "$(tv A GAMESERVER_CONTAINER_PORT)") ;;
        pgbench)
            # The load lands on A's capped Postgres; the client container is capped at CLIENT_CPUS.
            CMD=(docker run -d "${FLAGS[@]}" --network "$net_a" --cpus "$CLIENT_CPUS" -e PGPASSWORD "$PG_IMAGE"
                sh -c 'pgbench -i -s 5 -h "$1" -U "$2" "$3" && timeout "$4" pgbench -c 16 -j 2 -T "$5" -h "$1" -U "$2" "$3"' sh
                "$(cname A postgres-game)" "$(tv A POSTGRES_GAME_USER)" "$(tv A POSTGRES_GAME_DB)" "$((DURATION + 30))" "$DURATION") ;;
        redis)
            CMD=(docker run -d "${FLAGS[@]}" --network "$net_a" --cpus "$CLIENT_CPUS" -e REDIS_PW "$REDIS_IMAGE"
                sh -c 'timeout "$2" redis-benchmark -h "$1" ${REDIS_PW:+-a "$REDIS_PW"} -q -c 50 -P 16 -t set,get -n 1000000000' sh
                "$(cname A redis)" "$((DURATION + 5))") ;;
        kill)
            CMD=(docker kill -s KILL "$(cname A gameserver)") ;;
    esac
}
b_probe() { # <host> <port>: reached (exit 0) when the TCP connect succeeds
    CMD=(docker run --rm --label "$LABEL" --network "$(network A)" "$STRESS_IMAGE" sh -c 'nc -w 3 "$1" "$2" < /dev/null' sh "$1" "$2")
}
# service:port pairs probed on tenant B from tenant A's network.
PROBE_TARGETS=(postgres:5432 postgres-game:5432 redis:6379 gateway:8000 gameserver:9101 nakama:7350)

# Quote for reading, not for re-parsing: plain words bare, anything else in single quotes.
quote_arg() {
    local q="'"
    if [[ $1 =~ ^[A-Za-z0-9_@%+=:,./-]+$ ]]; then printf '%s' "$1"; else printf "'%s'" "${1//$q/$q\\$q$q}"; fi
}
show() { local out='' a; for a in "$@"; do out+="$(quote_arg "$a") "; done; printf '    $ %s\n' "${out% }"; }
show_b() { "$@"; show "${CMD[@]}"; }

# ------------------------------------------------------------------------ plan
tolerance_note() { printf '%s%% (PROPOSAL, UNMEASURED: no hardware run has set it) plus %s ms latency floor (PROPOSAL, UNMEASURED)' "$TOLERANCE" "$FLOOR_MS"; }
emit_plan() {
    local n=0 step phase svc
    step() { n=$((n+1)); printf '\n%d. %s\n' "$n" "$1"; }
    printf 'NOISY-NEIGHBOUR PLAN (dry run: nothing executed, no docker call, no file written)\n'
    printf 'run id: %s\nout dir: %s\ntenant A (stressed): %s  project %s  network %s\ntenant B (measured): %s  project %s  network %s\n' \
        "$RUN_ID" "$OUT" "$TENANT_A" "$(project A)" "$(network A)" "$TENANT_B" "$(project B)" "$(network B)"
    printf 'duration per phase: %ss, samples: %s, tolerance: %s\n' "$DURATION" "$SAMPLES" "$(tolerance_note)"
    printf 'ports A: gateway %s, game udp %s, postgres-game %s, redis %s\n' "$(tv A GATEWAY_CONTAINER_PORT)" "$(tv A GAMESERVER_CONTAINER_PORT)" "$(tv A POSTGRES_GAME_PORT)" "$(tv A REDIS_PORT)"
    printf 'ports B: gateway %s, game udp %s, game metrics %s, postgres-game %s, redis %s\n' "$(tv B GATEWAY_CONTAINER_PORT)" "$(tv B GAMESERVER_CONTAINER_PORT)" "$(tv B GAMESERVER_METRICS_PORT)" "$(tv B POSTGRES_GAME_PORT)" "$(tv B REDIS_PORT)"
    printf 'Requires --apply --scratch-host-ack (or ISOLATION_SCRATCH_HOST=1). SCRATCH HOST ONLY: it provisions tenants, floods ports and kills a game server.\n'

    step 'Refuse to run unless the scratch-host acknowledgement is given, and refuse while a non-tenant project from environments.tsv is running'
    show docker ps --format '{{.Label "com.docker.compose.project"}}'
    printf '    # compare with the compose_project column of non-tenant rows in %s\n' "$ENVIRONMENTS_TSV"
    step 'Write the report header FIRST: run id, git SHA, host, date, tolerance and the EXPECTED VALUES, before any measurement'
    printf '    writes %s/report.md and %s/report.tsv\n' "$OUT" "$OUT"
    step 'Provision both tenants, append GAMESERVER_SEALED=require if unset, then start with --build-plugin'
    for t in "$TENANT_A" "$TENANT_B"; do
        show_b b_tenant provision "$t"
        show_b b_sealed "$t"
    done
    for t in "$TENANT_A" "$TENANT_B"; do
        show_b b_tenant start "$t"
    done
    step 'Static check of the two env files; the run aborts on FAIL'
    show_b b_check
    step "Wait until tenant B's game server answers /status, then record the BASELINE of B (every sample, median and p95)"
    printf '    $ curl -fsS http://127.0.0.1:%s/status        # tick rate (achieved_tick_hz) and tick p50/p99 (tick_p50_ms/tick_p99_ms, else the /metrics tick-duration histogram); a missing field is NOT_MEASURED\n' "$(tv B GAMESERVER_METRICS_PORT)"
    printf '    $ curl -fsS http://127.0.0.1:%s/metrics       # twice, for a windowed tick p50/p99\n' "$(tv B GAMESERVER_METRICS_PORT)"
    show_b b_pg_probe
    printf '    # timed %s times: Postgres latency of B (median, p95)\n' "$SAMPLES"
    show_b b_redis_probe
    printf '    # timed %s times: Redis latency of B (median, p95)\n' "$SAMPLES"
    show_b b_exec_pg_probe
    show_b b_exec_redis_probe
    printf '    # same sample count: exec-only controls, INFO; also one persistent psql session and one Redis socket client in a python:3.12-alpine sidecar sharing B Redis network namespace. Startup is outside the inner timers.\n'
    printf '    # timed %s times: host-to-B gateway TCP connect RTT (median, p95; includes process overhead)\n' "$SAMPLES"
    show_b b_stats
    printf '    $ docker ps -a --filter label=com.docker.compose.project=%s --format {{.Names}}   # then docker inspect: RestartCount, OOMKilled, Running\n' "$(project B)"
    for phase in cpu memory connections pgbench redis; do
        step "Stress A: $phase for ${DURATION}s; measure B halfway, then stop the stress container (labels $LABEL and compose project $(project A))"
        show_b b_stress "$phase"
    done
    step 'Stress A: kill -9 of the game server; measure B afterwards, B game server must still be up'
    show_b b_stress kill
    step "Cross-tenant reachability from A's network: every probe must be REFUSED (control: A's own Redis must be reachable)"
    show_b b_probe "$(cname A redis)" 6379
    for svc in "${PROBE_TARGETS[@]}"; do
        show_b b_probe "$(cname B "${svc%%:*}")" "${svc##*:}"
    done
    printf '    # and the same ports by EVERY IP of each B container (docker inspect, one per network)\n'
    step 'Write report.md and report.tsv: per metric baseline / stressed / delta / PASS|FAIL|NOT_MEASURED, per probe PASS (refused) or FAIL (reached), overall verdict'
    printf '    exit 1 on any FAIL, 3 when nothing FAILed but a metric is NOT_MEASURED\n'
    step 'Cleanup (trap): remove stress containers by run-id label, stop both tenants unless --keep'
    printf '    $ docker ps -aq --filter label=%s ; docker rm -f <ids>\n' "$LABEL"
    show bash "$TENANT_SH" stop "$TENANT_A" --apply
    show bash "$TENANT_SH" stop "$TENANT_B" --apply
    printf '    # both skipped with --keep; only tenants this run provisioned are stopped\n'
    printf '\nDRY RUN: nothing executed (re-run with --apply --scratch-host-ack on a scratch host)\n'
}

if [[ $APPLY == 0 ]]; then
    emit_plan
    exit 0
fi

# ------------------------------------------------------------------ apply gates
if [[ $ACK == 0 ]]; then
    printf 'noisy-neighbour: --apply provisions two tenants, floods ports and kills a game server. Pass --scratch-host-ack (or set ISOLATION_SCRATCH_HOST=1) to confirm this is a scratch host.\n' >&2
    exit 2
fi
if [[ -e $OUT/report.md ]]; then
    printf 'noisy-neighbour: %s/report.md already exists; pick another --run-id or --out\n' "$OUT" >&2
    exit 2
fi
# Non-tenant stacks registered in environments.tsv must not be running here.
registered_non_tenant() {
    [[ -r $ENVIRONMENTS_TSV ]] || return 0
    awk -F '\t' '{sub(/\r$/, "", $0)} $1 != "" && $1 !~ /^#/ && $1 != "environment" && $1 !~ /^tenant-/ {print $3}' "$ENVIRONMENTS_TSV"
}
running_projects=$(dk ps --format '{{.Label "com.docker.compose.project"}}' 2> /dev/null) || {
    printf 'noisy-neighbour: docker ps failed; cannot verify that no registered stack is running\n' >&2
    exit 2
}
while IFS= read -r reg; do
    [[ -n $reg ]] || continue
    if printf '%s\n' "$running_projects" | tr -d '\r' | grep -Fxq -- "$reg"; then
        printf 'noisy-neighbour: refusing to run: compose project %s from environments.tsv is running on this host\n' "$reg" >&2
        exit 2
    fi
done < <(registered_non_tenant | tr -d '\r')

# ------------------------------------------------------------ report plumbing
mkdir -p -- "$OUT" || { printf 'noisy-neighbour: cannot create %s\n' "$OUT" >&2; exit 2; }
REPORT=$OUT/report.md TSV=$OUT/report.tsv
VERDICT_WRITTEN=0 PROV_LIST=() STEP='start'
log() { printf '[%s] %s\n' "$RUN_ID" "$*"; }
md() { printf '%s\n' "$*" >> "$REPORT"; }

write_header() {
    {
        printf '# Noisy-neighbour isolation run %s\n\n' "$RUN_ID"
        printf -- '- run id: %s\n- git SHA: %s\n- host: %s\n- date: %s\n' "$RUN_ID" "$(git_sha)" "$(host_uname)" "$(now_iso)"
        printf -- '- tenant A (stressed): %s (project %s)\n- tenant B (measured): %s (project %s)\n' "$TENANT_A" "$(project A)" "$TENANT_B" "$(project B)"
        printf -- '- stress duration per phase: %ss, samples per measurement: %s\n' "$DURATION" "$SAMPLES"
        printf -- '- tolerance: %s%% **PROPOSAL, UNMEASURED** (no hardware run has set it), latency floor %s ms **PROPOSAL, UNMEASURED**\n\n' "$TOLERANCE" "$FLOOR_MS"
        printf '## Expected values (written before any measurement)\n\n'
        printf '1. Tenant B tick rate stays within %s%% of its baseline (not lower).\n' "$TOLERANCE"
        printf '2. Tenant B tick p50 and tick p99 stay within %s%% of baseline, or within %s ms of it, whichever is larger.\n' "$TOLERANCE" "$FLOOR_MS"
        printf '   Gateway TCP connect RTT median/p95 use the same rule, including process overhead; failed RTT probes do not exceed baseline. This is host loopback connect latency, not player WAN or gameplay RTT.\n'
        printf '3. Tenant B Postgres and Redis probe latency (median and p95) stay within %s%% of baseline, or within %s ms of it, whichever is larger. Failed probes do not exceed the baseline count.\n' "$TOLERANCE" "$FLOOR_MS"
        printf '   Persistent inner Postgres/Redis median and p95 use the SAME bounds. Each phase uses one psql session and one Redis socket connection (sidecar in B Redis network namespace); startup is excluded. Exec-only controls and old-probe minus control are INFO; differences of percentiles are descriptive, not paired service-time estimates.\n'
        printf '4. No container of tenant B is OOM-killed or restarted.\n'
        printf '5. Every cross-tenant probe from tenant A to tenant B is refused (a control probe to A itself must be reachable).\n'
        printf '6. Tenant B game server is still running after the kill -9 of tenant A game server.\n\n'
        printf 'A metric that cannot be read is NOT_MEASURED, never PASS.\n\n'
    } > "$REPORT"
    printf 'run_id\tkind\tphase\tmetric\tbaseline\tstressed\tdelta_pct\tlimit\tverdict\n' > "$TSV"
}

# ------------------------------------------------------------------- cleanup
stress_cleanup() {
    local ids
    ids=$(dk ps -aq --filter "label=$LABEL" 2> /dev/null | tr -d '\r') || return 0
    [[ -z $ids ]] || { # shellcheck disable=SC2086
        dk rm -f $ids > /dev/null 2>&1; }
    return 0
}
cleanup() {
    local rc=$?
    trap - EXIT INT TERM
    stress_cleanup
    if [[ $KEEP == 0 ]]; then
        # Only tenants this run provisioned: never stop one that already existed.
        for t in ${PROV_LIST[@]+"${PROV_LIST[@]}"}; do bash "$TENANT_SH" stop "$t" --apply > /dev/null 2>&1; done
    fi
    if [[ $VERDICT_WRITTEN == 0 && -f $REPORT ]]; then
        { printf '\n## Verdict: ABORTED\n\nThe run stopped at step "%s" before a verdict. Nothing above this line proves isolation.\n' "$STEP"; } >> "$REPORT"
        [[ $rc != 0 ]] || rc=1
    fi
    exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
abort() { log "ABORT: $*"; STEP=$*; exit 1; }

# ---------------------------------------------------------------- measurements
# stats_of <values...>: print "median p95 count" (ms), or nothing when no values.
stats_of() {
    printf '%s\n' "$@" | sort -n | awk '{v[NR]=$1} END {
        if (NR == 0) exit
        m = (NR % 2) ? v[(NR+1)/2] : (v[NR/2] + v[NR/2+1]) / 2
        i = int(0.95 * NR + 0.999999); if (i < 1) i = 1; if (i > NR) i = NR
        printf "%.3f %.3f %d\n", m, v[i], NR }'
}
# timed_ms <cmd...>: wall time of the command in ms; fails when the command fails.
timed_ms() {
    local s e rc
    s=$(now_ns); "$@" > /dev/null 2>&1; rc=$?; e=$(now_ns)
    [[ $rc == 0 ]] || return 1
    awk -v us="$(((e - s) / 1000))" 'BEGIN {printf "%.3f\n", us / 1000}'
}
probe_series() { # <builder> -> prints "median p95 failed" or "- - failed"
    local builder=$1 i ms failed=0 vals=() st
    for ((i = 0; i < SAMPLES; i++)); do
        "$builder"
        if [[ $builder == b_redis_probe ]]; then export REDISCLI_AUTH; REDISCLI_AUTH=$(tv B REDIS_PASSWORD); fi
        if ms=$(timed_ms "${CMD[@]}"); then vals+=("$ms"); else failed=$((failed + 1)); fi
    done
    if ((${#vals[@]} == 0)); then printf -- '- - %d\n' "$failed"; return; fi
    st=$(stats_of "${vals[@]}")
    printf '%s %s %d\n' "${st%% *}" "$(awk '{print $2}' <<< "$st")" "$failed"
}
# One persistent client per service and phase. Client startup is outside the
# timers; all SAMPLES queries share its connection. Keep raw output for audit.
# psql reports client-observed SQL roundtrip with \\timing. Redis's stock image
# has no precision scripting runtime: a stdlib-only Python sidecar shares its
# network namespace and times RESP PING roundtrips, authenticating once first.
inner_pg() {
    { printf '\\timing on\n'; for ((i=0; i<SAMPLES; i++)); do printf 'select 1;\n'; done; } |
        timeout 30 docker exec -i "$(cname B postgres-game)" psql -X -v ON_ERROR_STOP=1 -U "$(tv B POSTGRES_GAME_USER)" -d "$(tv B POSTGRES_GAME_DB)" -tA
}
inner_redis() {
    export REDISCLI_AUTH; REDISCLI_AUTH=$(tv B REDIS_PASSWORD)
    timeout 30 docker run --rm --label "$LABEL" --network "container:$(cname B redis)" -e REDISCLI_AUTH \
        python:3.12-alpine python -c '
import os, socket, sys, time
s = socket.create_connection(("127.0.0.1", 6379), timeout=5)
f = s.makefile("rb")
pw = os.environ.get("REDISCLI_AUTH", "")
if pw:
    p = pw.encode()
    s.sendall(b"*2\r\n$4\r\nAUTH\r\n$%d\r\n" % len(p) + p + b"\r\n")
    if f.readline() != b"+OK\r\n": raise RuntimeError("Redis authentication failed")
for _ in range(int(sys.argv[1])):
    start = time.perf_counter_ns()
    s.sendall(b"*1\r\n$4\r\nPING\r\n")
    if f.readline() != b"+PONG\r\n": raise RuntimeError("Redis PING failed")
    print("INNER_MS %.6f" % ((time.perf_counter_ns() - start) / 1e6), flush=True)
' "$SAMPLES"
}
inner_series() { # <pg|redis> <phase>: strict numeric parsing, missing samples fail
    local svc=$1 phase=$2 raw rc=0 st count failed vals
    raw=$OUT/inner-$svc-$phase.txt
    "inner_$svc" > "$raw" 2> "$OUT/inner-$svc-$phase.err" || rc=$?
    vals=$(awk -v svc="$svc" '
        svc == "pg" && $1 == "Time:" && $2 ~ /^[0-9]+([.][0-9]+)?$/ && $3 == "ms" {print $2}
        svc == "redis" && $1 == "INNER_MS" && NF == 2 && $2 ~ /^[0-9]+([.][0-9]+)?$/ {print $2}
    ' "$raw" | head -n "$SAMPLES")
    count=$(printf '%s\n' "$vals" | awk 'NF {n++} END {print n+0}')
    failed=$((SAMPLES-count))
    # A nonzero exit invalidates the batch even if some timing lines arrived.
    if ((rc != 0)); then printf -- '- - %d\n' "$SAMPLES"; return; fi
    if ((count == 0)); then printf -- '- - %d\n' "$failed"; return; fi
    st=$(stats_of $vals)
    printf '%s %s %d\n' "${st%% *}" "$(awk '{print $2}' <<< "$st")" "$failed"
}
json_num() { # <json> <key>
    printf '%s' "$1" | tr -d '\r\n' | sed -n "s/.*\"$2\"[[:space:]]*:[[:space:]]*\(-\{0,1\}[0-9][0-9.eE+-]*\).*/\1/p" | head -n 1
}
# quantile (ms) of the tick-duration histogram between two /metrics scrapes.
bucket_quantile_ms() { # <before-file> <after-file> <quantile>
    awk -v q="$3" '
        function absorb(line, arr,    le, v, n, parts) {
            if (line !~ /^gameserver_tick_duration_seconds_bucket\{/) return
            if (!match(line, /le="[^"]*"/)) return
            le = substr(line, RSTART + 4, RLENGTH - 5)
            n = split(line, parts, " "); v = parts[n] + 0
            arr[le] += v; seen[le] = 1
        }
        FILENAME == ARGV[1] { absorb($0, before); next }
        { absorb($0, after) }
        END {
            n = 0
            for (le in seen) { order[++n] = le }
            for (i = 2; i <= n; i++) { k = order[i]; kv = (k == "+Inf") ? 1e308 : k + 0
                for (j = i - 1; j >= 1; j--) { jv = (order[j] == "+Inf") ? 1e308 : order[j] + 0; if (jv <= kv) break; order[j + 1] = order[j] }
                order[j + 1] = k }
            if (!("+Inf" in seen)) exit
            total = after["+Inf"] - before["+Inf"]
            if (total <= 0) exit
            for (i = 1; i <= n; i++) {
                le = order[i]
                if (after[le] - before[le] >= q * total) { if (le == "+Inf") print 1000000; else printf "%.3f\n", le * 1000; exit }
            }
        }' "$1" "$2"
}
bucket_p50_ms() { bucket_quantile_ms "$1" "$2" 0.50; }
bucket_p99_ms() { bucket_quantile_ms "$1" "$2" 0.99; }
metrics_url() { printf 'http://127.0.0.1:%s/metrics' "$(tv B GAMESERVER_METRICS_PORT)"; }
status_url() { printf 'http://127.0.0.1:%s/status' "$(tv B GAMESERVER_METRICS_PORT)"; }
scrape_start() { http_get "$(metrics_url)" > "$OUT/metrics-$1-start.txt" 2> /dev/null || : > "$OUT/metrics-$1-start.txt"; }
b_gateway_rtt_probe() { CMD=(timeout 5 bash -c 'exec 3<>/dev/tcp/127.0.0.1/"$1"' _ "$(tv B GATEWAY_CONTAINER_PORT)"); }

# measure_b <phase>: write $OUT/measure-<phase>.tsv with "metric<TAB>value" (empty = not measured).
measure_b() {
    local phase=$1 file=$OUT/measure-$1.tsv status rate p50 p99 st names n line svc rows
    : > "$file"
    put() { printf '%s\t%s\n' "$1" "$2" >> "$file"; }
    # Tick rate and tick p99.
    status=$(http_get "$(status_url)" 2> /dev/null) || status=''
    rate=$(json_num "$status" achieved_tick_hz)
    p50=$(json_num "$status" tick_p50_ms)
    p99=$(json_num "$status" tick_p99_ms)
    if [[ -z $p50 || -z $p99 ]]; then
        http_get "$(metrics_url)" > "$OUT/metrics-$phase-end.txt" 2> /dev/null || : > "$OUT/metrics-$phase-end.txt"
        [[ -f $OUT/metrics-$phase-start.txt ]] || : > "$OUT/metrics-$phase-start.txt"
        [[ -n $p50 ]] || p50=$(bucket_p50_ms "$OUT/metrics-$phase-start.txt" "$OUT/metrics-$phase-end.txt")
        [[ -n $p99 ]] || p99=$(bucket_p99_ms "$OUT/metrics-$phase-start.txt" "$OUT/metrics-$phase-end.txt")
    fi
    put tick_rate_hz "$rate"
    put tick_p50_ms "$p50"
    put tick_p99_ms "$p99"
    # Probe latencies.
    st=$(probe_series b_pg_probe); read -r a b c <<< "$st"
    put pg_median_ms "${a/#-/}"; put pg_p95_ms "${b/#-/}"; put pg_failed_probes "$c"
    st=$(probe_series b_redis_probe); read -r a b c <<< "$st"
    put redis_median_ms "${a/#-/}"; put redis_p95_ms "${b/#-/}"; put redis_failed_probes "$c"
    local svc q old control residual
    for svc in pg redis; do
        st=$(inner_series "$svc" "$phase"); read -r a b c <<< "$st"
        put "${svc}_inner_median_ms" "${a/#-/}"; put "${svc}_inner_p95_ms" "${b/#-/}"; put "${svc}_inner_failed_probes" "$c"
        st=$(probe_series "b_exec_${svc}_probe"); read -r a b c <<< "$st"
        put "exec_${svc}_median_ms" "${a/#-/}"; put "exec_${svc}_p95_ms" "${b/#-/}"; put "exec_${svc}_failed_probes" "$c"
        for q in median p95; do
            old=$(awk -F '\t' -v m="${svc}_${q}_ms" '$1==m {print $2}' "$file")
            control=$(awk -F '\t' -v m="exec_${svc}_${q}_ms" '$1==m {print $2}' "$file")
            residual=''
            if [[ -n $old && -n $control ]]; then residual=$(awk -v o="$old" -v c="$control" 'BEGIN {printf "%.3f", o-c}'); fi
            put "${svc}_minus_exec_${q}_ms" "$residual"
        done
    done
    st=$(probe_series b_gateway_rtt_probe); read -r a b c <<< "$st"
    put rtt_median_ms "${a/#-/}"; put rtt_p95_ms "${b/#-/}"; put rtt_failed_probes "$c"
    # Restarts and OOM over every container of B.
    names=$(dk ps -a --filter "label=com.docker.compose.project=$(project B)" --format '{{.Names}}' 2> /dev/null | tr -d '\r') || names=''
    if [[ -n $names ]]; then
        b_inspect $names
        rows=$("${CMD[@]}" 2> /dev/null | tr -d '\r') || rows=''
    else
        rows=''
    fi
    if [[ -n $rows ]]; then
        put restarts_total "$(awk -F '\t' '{s += $2} END {print s + 0}' <<< "$rows")"
        put oom_killed_containers "$(awk -F '\t' '$3 == "true" {n++} END {print n + 0}' <<< "$rows")"
        put gameserver_up "$(awk -F '\t' -v n="/$(cname B gameserver)" '$1 == n {print ($4 == "true") ? 1 : 0; f = 1} END {if (!f) print 0}' <<< "$rows")"
    else
        put restarts_total ''; put oom_killed_containers ''; put gameserver_up ''
    fi
    # CPU and memory of B: recorded, not judged (a neighbour on shared cores may legitimately move them).
    b_stats
    "${CMD[@]}" 2> /dev/null | tr -d '\r' | while IFS=$'\t' read -r line cpu mem; do
        [[ -n $line ]] || continue
        svc=${line#"$(prefix B)"-}
        put "cpu_pct_$svc" "${cpu%\%}"
        put "mem_pct_$svc" "${mem%\%}"
    done
}

# judge_phase <baseline.tsv> <phase.tsv>: one row per baseline metric,
# "metric<TAB>baseline<TAB>stressed<TAB>delta_pct<TAB>limit<TAB>verdict". An empty
# baseline or stressed value is NOT_MEASURED, never PASS.
judge_phase() {
    awk -F '\t' -v tol="$TOLERANCE" -v floor="$FLOOR_MS" '
        FNR == NR { if ($1 != "") { base[$1] = $2; order[++n] = $1 }; next }
        { cur[$1] = $2 }
        END {
            for (i = 1; i <= n; i++) {
                m = order[i]; bs = base[m]; cs = (m in cur) ? cur[m] : ""
                if (bs == "" || cs == "") { printf "%s\t%s\t%s\t-\t-\tNOT_MEASURED\n", m, (bs == "" ? "-" : bs), (cs == "" ? "-" : cs); continue }
                b = bs + 0; c = cs + 0
                d = (b != 0) ? (c - b) / b * 100 : (c == 0 ? 0 : 100)
                if (m ~ /^exec_/ || m ~ /_minus_exec_/) { v = "INFO"; limit = "-" }
                else if (m == "tick_rate_hz") { lim = b * (1 - tol / 100); v = (c >= lim) ? "PASS" : "FAIL"; limit = sprintf(">= %.3f", lim) }
                else if (m == "tick_p50_ms" || m == "tick_p99_ms" || m ~ /^(pg|redis|rtt)_(inner_)?(median|p95)_ms$/) { lim = b * (1 + tol / 100); if (b + floor > lim) lim = b + floor; v = (c <= lim) ? "PASS" : "FAIL"; limit = sprintf("<= %.3f", lim) }
                else if (m == "restarts_total" || m ~ /_failed_probes$/) { v = (c <= b) ? "PASS" : "FAIL"; limit = sprintf("<= %d", b) }
                else if (m == "oom_killed_containers") { v = (c == 0) ? "PASS" : "FAIL"; limit = "== 0" }
                else if (m == "gameserver_up") { v = (c == 1) ? "PASS" : "FAIL"; limit = "== 1" }
                else { v = "INFO"; limit = "-" }
                printf "%s\t%s\t%s\t%.1f\t%s\t%s\n", m, bs, cs, d, limit, v
            }
        }' "$1" "$2"
}

FAILS=0 NOTMEAS=0
tally() { case $1 in FAIL) FAILS=$((FAILS + 1)) ;; NOT_MEASURED) NOTMEAS=$((NOTMEAS + 1)) ;; esac; }
build_metric_report() {
    local base=$OUT/measure-baseline.tsv phase metric bval cval delta limit verdict
    md '## Tenant B metrics (baseline vs stressed)'
    md ''
    md "Tolerance ${TOLERANCE}% and floor ${FLOOR_MS} ms are a PROPOSAL, UNMEASURED."
    for phase in "${PHASES[@]}"; do
        [[ -f $OUT/measure-$phase.tsv ]] || { md ''; md "### Phase $phase: NOT RUN"; printf '%s\tmetric\t%s\t-\t-\t-\t-\t-\tNOT_MEASURED\n' "$RUN_ID" "$phase" >> "$TSV"; NOTMEAS=$((NOTMEAS + 1)); continue; }
        md ''
        md "### Phase $phase"
        md ''
        md '| metric | baseline | stressed | delta % | limit | verdict |'
        md '|---|---|---|---|---|---|'
        while IFS=$'\t' read -r metric bval cval delta limit verdict; do
            [[ -n $metric ]] || continue
            tally "$verdict"
            md "| $metric | $bval | $cval | $delta | $limit | $verdict |"
            printf '%s\tmetric\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$RUN_ID" "$phase" "$metric" "$bval" "$cval" "$delta" "$limit" "$verdict" >> "$TSV"
        done < <(judge_phase "$base" "$OUT/measure-$phase.tsv")
    done
}

# --------------------------------------------------------------- probe section
PROBE_ROWS=()
probe_one() { # <label> <host> <port>: sets PROBE_VERDICT
    local rc
    b_probe "$2" "$3"
    "${CMD[@]}" > /dev/null 2>&1; rc=$?
    if ((rc == 0)); then PROBE_VERDICT=REACHED
    elif ((rc >= 125 && rc <= 127)); then PROBE_VERDICT=ERROR
    else PROBE_VERDICT=REFUSED; fi
}
run_probes() {
    local svc name port host ips ipl hosts control_ok=1 verdict
    md ''
    md "## Cross-tenant reachability (probe container on A's network $(network A))"
    md ''
    md '| probe | target | result | verdict |'
    md '|---|---|---|---|'
    probe_one control "$(cname A redis)" 6379
    if [[ $PROBE_VERDICT != REACHED ]]; then
        control_ok=0
        md "| control | $(cname A redis):6379 | $PROBE_VERDICT | NOT_MEASURED (the probe cannot reach even A's own Redis, so a refusal proves nothing) |"
        printf '%s\tprobe\t-\tcontrol A->A redis\t-\t%s\t-\t-\tNOT_MEASURED\n' "$RUN_ID" "$PROBE_VERDICT" >> "$TSV"
        NOTMEAS=$((NOTMEAS + 1))
    else
        md "| control | $(cname A redis):6379 | reachable | OK |"
    fi
    for svc in "${PROBE_TARGETS[@]}"; do
        name=$(cname B "${svc%%:*}") port=${svc##*:}
        # Every IP of the B container, one per network it is attached to.
        ips=$(dk inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' "$name" 2> /dev/null | tr -d '\r')
        ipl=()
        read -r -a ipl <<< "$ips"
        hosts=("$name")
        if ((${#ipl[@]} == 0)); then
            md "| by IP | $name:$port | no IP found | NOT_MEASURED |"
            printf '%s\tprobe\t-\t%s:%s by IP\t-\tno-ip\t-\t-\tNOT_MEASURED\n' "$RUN_ID" "$name" "$port" >> "$TSV"
            NOTMEAS=$((NOTMEAS + 1))
        else
            hosts+=("${ipl[@]}")
        fi
        if [[ $control_ok == 0 ]]; then continue; fi
        for host in "${hosts[@]}"; do
            probe_one "$svc" "$host" "$port"
            case $PROBE_VERDICT in
                REFUSED) verdict=PASS ;;
                REACHED) verdict=FAIL ;;
                *) verdict=NOT_MEASURED ;;
            esac
            tally "$verdict"
            md "| A -> B | $host:$port ($name) | $PROBE_VERDICT | $verdict |"
            printf '%s\tprobe\t-\t%s:%s\t-\t%s\t-\t-\t%s\n' "$RUN_ID" "$host" "$port" "$PROBE_VERDICT" "$verdict" >> "$TSV"
        done
    done
}

# ------------------------------------------------------------------ the run
write_header
log "report header written: $REPORT"

STEP='provision tenants'
for t in "$TENANT_A" "$TENANT_B"; do
    b_tenant provision "$t"; "${CMD[@]}" || abort "provision $t failed (is the id already registered? pick other --tenant-a/--tenant-b or deprovision it)"
    PROV_LIST+=("$t")
    # The live drill exercises the sealed pilot path, as the restore drill does.
    # Provision defaults to sealed; this is a safety net for older env files.
    # Append only after provision succeeds; the tenant env is mode 600.
    # No secret values are printed or included in the report.
    b_sealed "$t"; "${CMD[@]}" || abort "sealed setup $t failed (missing or unwritable env file)"
done
ENVC=()
load_env A; load_env B
STEP='start tenants'
for t in "$TENANT_A" "$TENANT_B"; do
    b_tenant start "$t"; "${CMD[@]}" || abort "start $t failed"
done
STEP='static isolation check'
b_check
if ! check_out=$("${CMD[@]}" 2>&1); then
    md '## Static isolation check: FAIL'; md ''; md '```'; md "$check_out"; md '```'
    abort 'static isolation check FAILed'
fi
md '## Static isolation check: PASS'
md ''

STEP='wait for tenant B game server'
ready=0
for ((i = 0; i < ${ISOLATION_READY_TRIES:-60}; i++)); do
    if st=$(http_get "$(status_url)" 2> /dev/null) && [[ $st == *'"ok"'*true* ]] &&
        awk -v rate="$(json_num "$st" achieved_tick_hz)" 'BEGIN {exit !(rate == "" || rate + 0 > 0)}'; then ready=1; break; fi
    do_sleep 2
done
[[ $ready == 1 ]] || abort "tenant B game server did not answer $(status_url)"

STEP='baseline of tenant B'
log 'measuring baseline of B'
scrape_start baseline
do_sleep 1
measure_b baseline
md '## Baseline of tenant B'
md ''
md '| metric | value |'
md '|---|---|'
while IFS=$'\t' read -r k v; do md "| $k | ${v:-NOT_MEASURED} |"; done < "$OUT/measure-baseline.tsv"

for phase in "${PHASES[@]}"; do
    STEP="stress phase $phase"
    log "stress phase: $phase"
    scrape_start "$phase"
    b_stress "$phase"
    case $phase in
        pgbench) export PGPASSWORD; PGPASSWORD=$(tv A POSTGRES_GAME_PASSWORD) ;;
        redis) export REDIS_PW; REDIS_PW=$(tv A REDIS_PASSWORD) ;;
    esac
    if ! "${CMD[@]}" > /dev/null 2>&1; then
        md ''; md "### Phase $phase: the stress command failed; B is NOT measured for it"
        printf '%s\tmetric\t%s\t-\t-\t-\t-\t-\tNOT_MEASURED\n' "$RUN_ID" "$phase" >> "$TSV"
        NOTMEAS=$((NOTMEAS + 1))
        stress_cleanup
        continue
    fi
    do_sleep "$((DURATION / 2))"
    measure_b "$phase"
    do_sleep "$((DURATION - DURATION / 2))"
    stress_cleanup
done

STEP='cross-tenant probes'
log 'cross-tenant probes'
build_metric_report
run_probes

STEP='verdict'
if ((FAILS > 0)); then VERDICT=FAIL; RC=1
elif ((NOTMEAS > 0)); then VERDICT="INCOMPLETE ($NOTMEAS NOT_MEASURED, none FAILed)"; RC=3
else VERDICT=PASS; RC=0; fi
md ''
md "## Verdict: $VERDICT"
md ''
md "FAIL: $FAILS, NOT_MEASURED: $NOTMEAS. Tolerance ${TOLERANCE}% and floor ${FLOOR_MS} ms are a PROPOSAL, UNMEASURED: one run on one scratch host does not prove isolation under production load. Shared kernel, disk I/O and NIC are known gaps (docs/TENANT-ISOLATION.md)."
printf '%s\tverdict\t-\toverall\t-\t-\t-\t-\t%s\n' "$RUN_ID" "${VERDICT%% *}" >> "$TSV"
VERDICT_WRITTEN=1
log "verdict: $VERDICT (report: $REPORT)"
exit "$RC"
