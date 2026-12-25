#!/usr/bin/env bash
# Offline tier contracts. Only the optional Compose renderer uses the real CLI.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
TENANT=$DEPLOY/tenant/tenant.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
# Find the real Docker behind the parent tenant suite's fixture executable.
REAL_DOCKER=''
while IFS= read -r candidate; do
    [[ $candidate != "${TENANT_DOCKER_WORK:-}/bin/docker" ]] || continue
    REAL_DOCKER=$candidate
done < <(type -a -p docker 2>/dev/null)
source "$HERE/fake-age.sh"
tenant_test_secrets_setup "$WORK" || exit 1
export TENANT_STATE_DIR=$WORK/state TENANT_DEPLOY_ROOT=$WORK/deploy
export TENANT_ENVIRONMENTS_TSV=$WORK/environments.tsv TENANT_ENV_EXAMPLE=$WORK/env.example
export TENANT_PREFLIGHT=skip TENANT_PLUGIN_CHECK=skip TENANT_VOLUME_CHECK=skip TENANT_PORT_CHECK=skip
export TENANT_WATCH_DIR=$WORK/watch TIER_FX=$WORK TENANT_LOCK_TIMEOUT=0
cp "$DEPLOY/environments.tsv" "$TENANT_ENVIRONMENTS_TSV" || exit 1
cp "$DEPLOY/.env.example" "$TENANT_ENV_EXAMPLE" || exit 1
mkdir "$WORK/bin" || exit 1
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$TIER_FX/docker.log"
case " $* " in
    *" config --environment "*) echo BIND_INTERNAL=127.0.0.1 ;;
    *" config --format json "*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}' ;;
    *" ps --all --quiet "*) echo fixture-container ;;
    *" ps "*) printf 'gameserver-dotnet\trunning\thealthy\ngameserver-dotnet-map02\trunning\thealthy\n' ;;
esac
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
cat > "$WORK/bin/chown" <<'SHIM'
#!/usr/bin/env bash
exit 0
SHIM
chmod +x "$WORK/bin/"* || exit 1
export PATH=$WORK/bin:$PATH
PY=''
for candidate in python3 python 'C:\Users\duycu\AppData\Local\Python\pythoncore-3.14-64\python.exe'; do
    if "$candidate" -I -c 'import json' >/dev/null 2>&1; then PY=$candidate; break; fi
done
cases=0 failures=0
run_case() {
    local label=$1
    shift
    cases=$((cases+1))
    if ( "$@" ); then printf ' PASS %s\n' "$label"; else
        failures=$((failures+1)); printf ' FAIL %s\n' "$label"
        cat "$WORK/stdout" "$WORK/stderr" 2>/dev/null
    fi
}
invoke() {
    bash "$TENANT" "$@" > "$WORK/stdout" 2> "$WORK/stderr"
}
refused() {
    local pattern=$1 code=0
    shift
    invoke "$@" || code=$?
    [[ $code == 1 ]] && grep -q "$pattern" "$WORK/stderr"
}
ports_for() { awk -F '\t' -v id="tenant-$1" '$1 == id {print $5}' "$TENANT_STATE_DIR/tenants.tsv"; }
env_value() { sed -n "s/^$2=//p" "$TENANT_STATE_DIR/env/$1.env" | tail -n 1; }
starter() {
    invoke provision starter --no-tls --apply || return 1
    [[ $(ports_for starter) == "$(seq -s, 20000 20017)" && $(env_value starter TENANT_TIER) == starter &&
       $(env_value starter GAMESERVER_PUBLIC_ADDR) == :20002 &&
       $(env_value starter GAMESERVER_DB_MAX_POOL_SIZE) == 8 && $(env_value starter GAMESERVER_SAVE_CONCURRENCY) == 4 ]] || return 1
    ! grep -q '^GAMESERVER_MAP02_' "$TENANT_STATE_DIR/env/starter.env" || return 1
    grep -Fxq 'Tier: starter' "$WORK/stdout" &&
        grep -Fxq 'DB connection budget: 1 x 8 + 4 reserved = 12 <= 20 (gamestate role)' "$WORK/stdout" &&
        ! grep -q 'compose.map02' "$WORK/stdout"
}
standard() {
    invoke provision standard --tier standard --no-tls --apply || return 1
    [[ $(ports_for standard) == "$(seq -s, 20100 20119)" && $(env_value standard TENANT_TIER) == standard &&
       $(env_value standard GAMESERVER_MAP02_CONTAINER_PORT) == 20118 &&
       $(env_value standard GAMESERVER_MAP02_METRICS_PORT) == 20119 &&
       $(env_value standard GAMESERVER_MAP02_PUBLIC_ADDR) == :20118 ]] || return 1
    grep -Fxq 'DB connection budget: 2 x 8 + 4 reserved = 20 <= 20 (gamestate role)' "$WORK/stdout" &&
        grep -q 'compose.map02.yml' "$WORK/stdout" && ! grep -q 'compose.map02-tls.yml' "$WORK/stdout"
}
explicit_starter() {
    invoke provision preview --no-tls || return 1
    cp "$WORK/stdout" "$WORK/default.plan" || return 1
    invoke provision preview --tier starter --no-tls || return 1
    cmp "$WORK/default.plan" "$WORK/stdout"
}
mixed_ports() {
    invoke provision third --no-tls --apply || return 1
    [[ $(ports_for third) == "$(seq -s, 20200 20217)" ]] || return 1
    awk -F '\t' '$1 ~ /^tenant-/ {n=split($5,p,","); for(i=1;i<=n;i++) {if (p[i] in seen) exit 1; seen[p[i]]=1; count++}} END {if(count!=56) exit 1}' "$TENANT_STATE_DIR/tenants.tsv"
}
reserved_extension() {
    local registry=$WORK/collision.tsv
    cp "$TENANT_ENVIRONMENTS_TSV" "$registry" || return 1
    printf 'reserved\t/fixture/reserved\treserved\treserved\t%s\n' "$(seq -s, 20018 20035)" >> "$registry"
    TENANT_STATE_DIR=$WORK/collision TENANT_ENVIRONMENTS_TSV=$registry invoke provision collision --tier standard --no-tls || return 1
    grep -Fxq 'Slot: 1' "$WORK/stdout" && [[ ! -e $WORK/collision ]]
}
budget_refused() {
    local assignment=$1 template=$WORK/budget.example
    cp "$TENANT_ENV_EXAMPLE" "$template" || return 1
    printf '%s\n' "$assignment" >> "$template"
    TENANT_STATE_DIR=$WORK/bad-budget TENANT_ENV_EXAMPLE=$template refused '[Gg]amestate connection budget' provision invalid --tier standard --no-tls --apply &&
        [[ ! -e $WORK/bad-budget ]]
}
reuse_standard() {
    cp "$TENANT_STATE_DIR/tenants.tsv" "$WORK/registry.before" || return 1
    cp "$TENANT_STATE_DIR/env/standard.env" "$WORK/env.before" || return 1
    invoke provision standard --reuse-secrets --no-tls --apply || return 1
    cmp "$WORK/registry.before" "$TENANT_STATE_DIR/tenants.tsv" && cmp "$WORK/env.before" "$TENANT_STATE_DIR/env/standard.env"
}
refuse_tier_change() {
    refused 'Tier change: use tenant.sh tier standard --to starter' provision standard --reuse-secrets --tier starter --no-tls --apply &&
        cmp "$WORK/env.before" "$TENANT_STATE_DIR/env/standard.env" && cmp "$WORK/registry.before" "$TENANT_STATE_DIR/tenants.tsv"
}
legacy() {
    sed '/^TENANT_TIER=/d' "$TENANT_STATE_DIR/env/starter.env" > "$WORK/legacy.env"
    cp "$WORK/legacy.env" "$TENANT_STATE_DIR/env/starter.env" || return 1
    invoke start starter || return 1
    ! grep -q compose.map02 "$WORK/stdout"
}
mismatch() {
    printf 'TENANT_TIER=standard\n' >> "$TENANT_STATE_DIR/env/starter.env"
    local result=0
    refused 'Tenant tier mismatch:' status starter || result=1
    cp "$WORK/legacy.env" "$TENANT_STATE_DIR/env/starter.env"
    return "$result"
}
unknown() {
    TENANT_STATE_DIR=$WORK/unknown refused 'Unknown tenant tier: invalid' provision unknown --tier invalid --no-tls --apply && [[ ! -e $WORK/unknown ]]
}
endpoint_standard() {
    invoke endpoint standard --host tier-test.invalid --apply || return 1
    [[ $(env_value standard GAMESERVER_MAP02_PUBLIC_ADDR) == tier-test.invalid:20118 ]] || return 1
    grep -Fq 'game_udp_map02 udp 20118' "$WORK/stdout" || return 1
    invoke provision standard --reuse-secrets --no-tls --apply || return 1
    [[ $(env_value standard GAMESERVER_MAP02_PUBLIC_ADDR) == tier-test.invalid:20118 ]] || return 1
    invoke endpoint standard --close --apply || return 1
    [[ $(env_value standard GAMESERVER_MAP02_PUBLIC_ADDR) == :20118 ]] && grep -Fq -- '--protocol udp --port 20118' "$WORK/stdout"
}
list_standard() {
    invoke list --json || return 1
    [[ -n $PY ]] || { echo 'Python is required to assert JSON'; return 1; }
    "$PY" -I -c 'import json,sys; t=next(t for t in json.load(sys.stdin)["tenants"] if t["tenant_id"]=="standard"); assert t["tier"]=="standard"; assert t["port_block"]=={"start":20100,"end":20119}; assert len(t["ports"])==20; assert t["endpoints"]["game_udp_map02"]==20118' < "$WORK/stdout"
}
deploy_standard() {
    invoke deploy standard --image fixture/gameserver:standard || return 1
    grep -Fq 'Game server services: gameserver-dotnet gameserver-dotnet-map02' "$WORK/stdout" &&
        grep -Fq 'stop gameserver-dotnet gameserver-dotnet-map02' "$WORK/stdout"
}
map02_health() {
    source "$DEPLOY/tenant/lib.sh"
    source "$DEPLOY/tenant/smoke.sh"
    tenant_setup standard
    require_row
    HEARTBEAT_SCRIPT=map01 STATUS_URL=http://127.0.0.1:20103/status
    ccapture() {
        if [[ $1 == ps ]]; then CAPTURED=fixture; else
            [[ ${!#} == *'servers:id:gs-dotnet-map_02 addr' ]] || return 1
            CAPTURED=:20118
        fi
    }
    capture() {
        if [[ $1 == docker ]]; then CAPTURED=$'running\tsha'; else
            [[ ${!#} == http://127.0.0.1:20119/status ]] || return 1
            CAPTURED='{}'
        fi
    }
    check_service gameserver-dotnet-map02 sha
    [[ $CHK_A == ok && $CHK_B == ok && $CHK_C == ok && $STATUS_URL == http://127.0.0.1:20103/status ]]
}
compose_standard() {
    local tls=${1:-0}
    if [[ -z $REAL_DOCKER ]]; then echo 'NOT_AVAILABLE: docker absent; Compose rendering skipped'; return 0; fi
    [[ -n $PY ]] || { echo 'Python is required to assert Compose JSON'; return 1; }
    if [[ $tls == 1 ]]; then printf 'TLS_DIR=%s/tls\n' "$WORK" >> "$TENANT_STATE_DIR/env/standard.env"; fi
    (
        source "$DEPLOY/tenant/lib.sh"
        tenant_setup standard
        require_row
        tenant_compose_environment
        tenant_compose_args config --format json
        COMPOSE_ARGS[0]=$REAL_DOCKER
        cd -- "$DEPLOY"
        "${COMPOSE_ARGS[@]}"
    ) > "$WORK/rendered.json" 2> "$WORK/stderr" || return 1
    "$PY" -I - "$WORK/rendered.json" "$tls" <<'PY'
import json, sys
s = json.load(open(sys.argv[1]))["services"]["gameserver-dotnet-map02"]
e = s["environment"]
assert e["GAMESERVER_MAP_ID"] == "map_02"
assert e["GAMESERVER_ID"] == "gs-dotnet-map_02"
assert e["GAMESERVER_PUBLIC_ADDR"] == ":20118"
assert e["TENANT_SECRET_WRAPPER"] == "gameserver-dotnet"
assert s["entrypoint"] == ["/bin/sh", "/run/tenant-secret-entrypoint.sh"]
assert not any(e.get(k) for k in ("JOIN_TOKEN_SECRET", "REDIS_PASSWORD", "TRANSPORT_KEY", "NAKAMA_HTTP_KEY", "GAME_DB_URL"))
p = {(int(p["published"]), p["target"], p["protocol"]): p for p in s["ports"]}
assert set(p) == {(20118, 9000, "udp"), (20119, 9101, "tcp")}
assert p[(20119, 9101, "tcp")]["host_ip"] == "127.0.0.1"
v = {v["target"]: v for v in s["volumes"]}
for key in ("JOIN_TOKEN_SECRET", "REDIS_PASSWORD", "TRANSPORT_KEY", "NAKAMA_HTTP_KEY", "GAME_DB_URL"):
    mount = v["/run/tenant-secrets/" + key]
    assert mount["read_only"] and not mount["bind"].get("create_host_path", False)
assert s["labels"]["cuvara.tenant.service"] == "gameserver-map02"
assert s["labels"]["cuvara.log.server_id"] == "gs-dotnet-map_02"
assert s["logging"]["driver"] == "local"
if sys.argv[2] == "1":
    cert = v["/nakama/tls/tls.crt"]
    assert cert["source"].endswith("/tls/tls.crt")
    assert cert["read_only"] and not cert["bind"].get("create_host_path", False)
    assert "/nakama/tls/tls.key" not in v
PY
}
run_case 'default starter retains 18 original ports, defaults and compose files' starter
run_case 'standard provisions map_02 with appended UDP and metrics ports' standard
run_case 'explicit starter has a byte-identical plan to the default tier' explicit_starter
run_case 'mixed tiers allocate 56 unique non-overlapping ports' mixed_ports
run_case 'standard checks reserved extension ports before selecting a slot' reserved_extension
run_case 'pool 9 refuses standard before any state write' budget_refused GAMESERVER_DB_MAX_POOL_SIZE=9
run_case 'pool 0 is refused before any state write' budget_refused GAMESERVER_DB_MAX_POOL_SIZE=0
run_case 'save concurrency above pool is refused before any state write' budget_refused GAMESERVER_SAVE_CONCURRENCY=9
run_case 'reuse without tier preserves standard row and env byte for byte' reuse_standard
run_case 'reuse cannot silently change tier' refuse_tier_change
run_case 'legacy env without TENANT_TIER still selects starter compose' legacy
run_case 'registry and env tier mismatch is refused' mismatch
run_case 'unknown tier refuses before state write' unknown
run_case 'standard endpoint updates, reuses and clears both public addresses' endpoint_standard
run_case 'list JSON reports standard tier, all ports and extended block end' list_standard
run_case 'deploy selects both game servers after loading the row' deploy_standard
run_case 'map_02 health checks its own registry id and status port' map02_health
run_case 'real Compose renders map_02 identity, ports and secret wrapper' compose_standard
run_case 'real Compose with TLS mounts only the public certificate for map_02' compose_standard 1
printf 'RESULT: %d passed, %d failed\n' "$((cases-failures))" "$failures"
((failures == 0 && cases > 0))
