#!/usr/bin/env bash
# Shared publication policy. All ports are internal except these service/target
# pairs. Grafana deliberately retains its separately authenticated public UI.
INTERNAL_PORTS_PUBLIC='{"gateway":["8000/tcp"],"nakama":["7350/tcp"],"gameserver-dotnet":["9000/udp"],"gameserver-dotnet-map02":["9000/udp"],"lgtm":["3000/tcp"]}'
# Unauthenticated Loki must never use the local opt-out or address allow-list.
INTERNAL_PORTS_FIXED_LOOPBACK='{"lgtm":["3100/tcp"]}'

# internal_ports_check config|live COMPOSE_COMMAND [COMPOSE_ARGUMENTS...]
# The command may also be a caller's shell function (dc / _compose).
# No host-wide scan: inspect only IDs returned by this project's compose ps.
internal_ports_check() {
    local mode=$1 settings bind environment allow=0 allowed allow_all payload ids
    shift
    settings=$("$@" config --environment) || return
    settings=${settings//$'\r'/}
    bind=$(printf '%s\n' "$settings" | sed -n 's/^BIND_INTERNAL=//p')
    environment=$(printf '%s\n' "$settings" | sed -n 's/^DEPLOY_ENVIRONMENT=//p')
    environment=${DEPLOY_ENVIRONMENT:-$environment}
    allowed=$(printf '%s\n' "$settings" | sed -n 's/^INTERNAL_BIND_ALLOW=//p')
    allow_all=$(printf '%s\n' "$settings" | sed -n 's/^INTERNAL_BIND_ALLOW_ALL=//p')
    if [ "$allow_all" = 1 ] && [ "$environment" != dev ]; then
        echo "ERROR: INTERNAL_BIND_ALLOW_ALL=1 is only supported for DEPLOY_ENVIRONMENT=dev" >&2
        return 1
    fi
    if [ "$bind" = 0.0.0.0 ]; then
        case "$environment" in
            ''|local|scratch)
                echo 'WARNING: BIND_INTERNAL=0.0.0.0 exposes internal ports on this local dev stack' >&2
                allow=1 ;;
            dev)
                if [ "$allow_all" != 1 ]; then
                    echo 'ERROR: dev requires the explicit hybrid opt-out INTERNAL_BIND_ALLOW_ALL=1 for BIND_INTERNAL=0.0.0.0' >&2
                    return 1
                fi
                echo 'WARNING: hybrid dev INTERNAL_BIND_ALLOW_ALL=1 exposes internal ports on all IPv4 interfaces; never use on a cloud host' >&2
                allow=1 ;;
            *) echo "ERROR: BIND_INTERNAL=0.0.0.0 is forbidden for DEPLOY_ENVIRONMENT=$environment" >&2; return 1 ;;
        esac
    fi
    case "$mode" in
        config) payload=$("$@" config --format json) || return ;;
        live)
            # INTERNAL_PORTS_LIVE_SERVICES limits the live check to the services
            # the caller just started. Without it, containers of services that
            # this step did not (re)create, such as the realtime profile during
            # the data-tier step, are judged by their old bindings (CD run
            # 49326272272 failed on the pre-#560 gateway and gameserver).
            # shellcheck disable=SC2086
            ids=$("$@" ps --all --quiet ${INTERNAL_PORTS_LIVE_SERVICES:-}) || return
            [ -n "$ids" ] || { echo 'ERROR: no containers found for this compose project' >&2; return 1; }
            # Docker IDs contain no shell metacharacters; split the ID list only.
            payload=$(docker inspect $ids) || return ;;
        *) echo "ERROR: unknown internal-port check mode: $mode" >&2; return 2 ;;
    esac
    printf '%s\n' "$payload" | python3 -c '
import ipaddress, json, sys
policy = json.loads(sys.argv[1])
allow = sys.argv[2] == "1"
mode = sys.argv[3]
allowed = sys.argv[4].split()
fixed_loopback = json.loads(sys.argv[5])
data = json.load(sys.stdin)
faults = []
def check(service, target, host):
    fixed = target in fixed_loopback.get(service, [])
    if not fixed and target in policy.get(service, []):
        return
    try:
        address = ipaddress.ip_address(host)
        loopback = address.is_loopback or (not fixed and host in allowed and not address.is_unspecified and not address.is_multicast)
    except ValueError:
        loopback = False
    if not loopback and not (not fixed and allow and host == "0.0.0.0"):
        requirement = "loopback (fixed-loopback port)" if fixed else "loopback or explicitly allowed"
        faults.append(f"{service} {target}: internal host binding {host or chr(42)} is not {requirement}")
if mode == "config":
    services = data["services"]
    if not services:
        raise ValueError("compose config contains no services")
    for service, spec in services.items():
        for port in spec.get("ports", []):
            check(service, str(port["target"]) + "/" + port.get("protocol", "tcp"), port.get("host_ip", ""))
else:
    if not data:
        raise ValueError("docker inspect contains no containers")
    for container in data:
        service = container["Config"]["Labels"]["com.docker.compose.service"]
        # HostConfig also covers stopped containers; NetworkSettings records
        # the actual Docker publications (including automatic IPv6 bindings).
        for ports in (container["HostConfig"].get("PortBindings", {}),
                      container["NetworkSettings"].get("Ports", {})):
            for target, bindings in (ports or {}).items():
                for binding in bindings or []:
                    check(service, target, binding.get("HostIp", ""))
for fault in faults:
    print("ERROR: " + fault, file=sys.stderr)
sys.exit(bool(faults))
' "$INTERNAL_PORTS_PUBLIC" "$allow" "$mode" "$allowed" "$INTERNAL_PORTS_FIXED_LOOPBACK"
}

# Called only by the local hybrid setup/rollback paths, before any live change.
# Read the compose environment first so a non-dev .env cannot be overridden.
internal_ports_enable_hybrid_dev() {
    local settings environment
    settings=$("$@" config --environment) || return
    settings=${settings//$'\r'/}
    environment=$(printf '%s\n' "$settings" | sed -n 's/^DEPLOY_ENVIRONMENT=//p')
    case "${DEPLOY_ENVIRONMENT:-$environment}" in
        ''|dev) ;;
        *) echo 'ERROR: hybrid compose publications require DEPLOY_ENVIRONMENT=dev' >&2; return 1 ;;
    esac
    export DEPLOY_ENVIRONMENT=dev BIND_INTERNAL=0.0.0.0 INTERNAL_BIND_ALLOW_ALL=1
    echo 'WARNING: local hybrid dev enables BIND_INTERNAL=0.0.0.0 and INTERNAL_BIND_ALLOW_ALL=1 for pod access to compose Redis/Postgres' >&2
    internal_ports_check config "$@"
}
