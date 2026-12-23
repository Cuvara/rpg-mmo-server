#!/usr/bin/env bash
# Offline contracts; Python stdlib only, no Docker daemon or YAML package.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
# shellcheck source=fake-age.sh
source "$HERE/fake-age.sh"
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

overlay_contract() {
    python3 - "$DEPLOY" <<'PY'
import pathlib
import re
import sys

deploy = pathlib.Path(sys.argv[1])

def services(path):
    # Read this repository's block-style service mappings, stopping at the next
    # top-level section (networks/volumes). Fail if their layout changes.
    result = {}
    active = False
    current = None
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        if not line.startswith(" "):
            active = line == "services:"
            current = None
        elif active:
            match = re.fullmatch(r"  ([a-z0-9-]+):", line)
            if match:
                current = match[1]
                assert current not in result, f"Duplicate service: {current}"
                result[current] = []
            elif current:
                result[current].append(line)
            else:
                raise AssertionError(f"Unsupported services layout: {line}")
    assert result, f"No services parsed from {path}"
    return result

base = services(deploy / "docker-compose.yml")
tls = services(deploy / "docker-compose.tls.yml")
overlay = services(deploy / "tenant/compose.logs.yml")
assert tls.keys() <= base.keys(), "TLS overlay introduces a new service"
enabled = set()
for name, lines in base.items():
    profiles = [line for line in lines if line.startswith("    profiles:")]
    if not profiles:
        enabled.add(name)
    else:
        assert len(profiles) == 1
        match = re.fullmatch(r"    profiles: \[(.*)\]", profiles[0])
        assert match, f"Update parser for profile layout: {name}"
        values = {value.strip().strip('\"\'') for value in match[1].split(",")}
        if "realtime" in values:
            enabled.add(name)
assert set(overlay) == enabled, f"Missing/extra tenant services: {set(overlay) ^ enabled}"
caps = {
    "postgres": (16, 8, 1, 512),
    "postgres-game": (16, 8, 1, 512),
    "postgres-game-roles": (4, 2, 0.01, 512),
    "nakama": (128, 12, 20, 512),
    "redis": (8, 8, 1, 256),
    "gateway": (64, 8, 5, 512),
    "gameserver-dotnet": (64, 8, 5, 512),
}
assert enabled == set(caps), "Document a capacity budget for every tenant service"
total = 0
for name in sorted(enabled):
    text = "\n".join(overlay[name])
    canonical = "gameserver" if name == "gameserver-dotnet" else name
    for key, value in {
        "id": "${TENANT_ID:?TENANT_ID must name the tenant}",
        "stack": "${COMPOSE_PROJECT_NAME:?COMPOSE_PROJECT_NAME must name the tenant stack}",
        "service": canonical,
    }.items():
        assert f"      cuvara.tenant.{key}: {value}" in text, (name, key)
    assert "    labels:" in text and "    logging:" in text, name
    assert "      driver: local" in text and "      options:" in text, name
    assert '        compress: "true"' in text, name
    # Forbid changes to the base's cuvara.log.* mapping during overlay merge.
    assert "cuvara.log." not in text, name
    size = re.findall(r'^        max-size: "([1-9][0-9]*)m"$', text, re.M)
    count = re.findall(r'^        max-file: "([1-9][0-9]*)"$', text, re.M)
    assert len(size) == len(count) == 1, name
    size, count = int(size[0]), int(count[0])
    max_size, max_count, rate, line_bytes = caps[name]
    assert size <= max_size and 2 <= count <= max_count, name
    # Include 50% encoding/headroom and allow the active file to be empty.
    assert (count - 1) * size * 1024**2 >= rate * line_bytes * 86400 * 1.5, name
    total += size * count
    print(f"{name}: labels and rotation OK")
assert total <= 2888, total
PY
}

compose_contract() (
    local tls=$1 persisted=$2 relative
    # shellcheck source=../../tenant/lib.sh
    source "$DEPLOY/tenant/lib.sh"
    export TENANT_STATE_DIR=$WORK/compose-$tls-$persisted
    tenant_setup labels-check
    # shellcheck disable=SC2034 # TENANT_TLS is read by tenant_compose_args from lib.sh.
    if [[ $persisted == 1 ]]; then
        mkdir -p -- "$STATE_DIR/env"
        # Deliberately omit TENANT_ID, as on pre-overlay tenants.
        printf 'COMPOSE_PROJECT_NAME=%s\n' "$PROJECT" > "$ENV_FILE"
        if [[ $tls == 1 ]]; then printf 'TLS_DIR=./fixture-tls\n' >> "$ENV_FILE"; fi
        TENANT_TLS=$((1-tls)) # Persisted config must beat the planned setting.
    else
        TENANT_TLS=$tls
    fi
    [[ $(bash -c 'printf "%s" "$TENANT_ID"') == labels-check ]] || return 1
    tenant_compose_args up -d
    relative=$(realpath -m --relative-to="$DEPLOY_DIR" -- "$ENV_FILE")
    local -a expected=(docker compose -p rpg-t-labels-check -f docker-compose.yml)
    if [[ $tls == 1 ]]; then expected+=(-f docker-compose.tls.yml -f "$DEPLOY/tenant/compose.runtime-tls.yml"); fi
    expected+=(-f "$DEPLOY/tenant/compose.logs.yml" -f "$DEPLOY/tenant/compose.runtime-secrets.yml")
    expected+=(--env-file "$relative" --profile realtime up -d)
    [[ ${#COMPOSE_ARGS[@]} == "${#expected[@]}" ]] || return 1
    local i
    for i in "${!expected[@]}"; do [[ ${COMPOSE_ARGS[i]} == "${expected[i]}" ]] || return 1; done
)

provision_contract() (
    mkdir -p -- "$WORK/bin"
    cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
case " $* " in
    *' config --environment '*) echo BIND_INTERNAL=127.0.0.1 ;;
    *' config --format json '*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}' ;;
    *) exit 99 ;;
esac
SHIM
    chmod +x "$WORK/bin/docker"
    export PATH=$WORK/bin:$PATH TENANT_STATE_DIR=$WORK/provision
    mkdir -p "$WORK/age" && tenant_test_secrets_setup "$WORK/age" || return 1
    export TENANT_DEPLOY_ROOT=$WORK/deploy TENANT_WATCH_DIR=$WORK/watch
    export TENANT_ENV_EXAMPLE=$DEPLOY/.env.example
    export TENANT_ENVIRONMENTS_TSV=$DEPLOY/environments.tsv
    export TENANT_PREFLIGHT=skip TENANT_VOLUME_CHECK=skip TENANT_PORT_CHECK=skip TENANT_PLUGIN_CHECK=skip
    bash "$DEPLOY/tenant/provision-tenant.sh" labels-check --no-tls --apply > "$WORK/provision.out" || return 1
    [[ $(grep -cx 'TENANT_ID=labels-check' "$TENANT_STATE_DIR/env/labels-check.env") == 1 ]]
)

run_case 'all default/realtime services have tenant labels and documented rotation caps' overlay_contract
for tls in 0 1; do
    for persisted in 0 1; do
        run_case "compose global overlay and exported identity: tls=$tls persisted=$persisted" compose_contract "$tls" "$persisted"
    done
done
run_case 'provision persists TENANT_ID exactly once for operator compose commands' provision_contract
if (( failures != 0 || cases == 0 )); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"
    exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
