#!/usr/bin/env bash
# Offline policy checks: the Docker shim never starts containers or uses a daemon.
set -euo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
source "$HERE/../internal-ports.sh"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir "$WORK/bin"
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
case "$*" in
    'compose -p own config --environment') printf '%s\n' "BIND_INTERNAL=${FX_BIND:-127.0.0.1}" "DEPLOY_ENVIRONMENT=${FX_ENV:-local}" "INTERNAL_BIND_ALLOW=${FX_ALLOW:-}" ;;
    'compose -p own config --format json') printf '%s\n' "{\"services\":{\"${FX_SERVICE:-postgres}\":{\"ports\":[{\"target\":${FX_TARGET:-5432},\"host_ip\":\"${FX_IP:-127.0.0.1}\"}]}}}" ;;
    'compose -p own ps --all --quiet') echo own-container ;;
    'inspect own-container') printf '%s\n' "[{\"Config\":{\"Labels\":{\"com.docker.compose.service\":\"${FX_SERVICE:-postgres}\"}},\"HostConfig\":{\"PortBindings\":{}},\"NetworkSettings\":{\"Ports\":{\"${FX_TARGET:-5432}/tcp\":[{\"HostIp\":\"${FX_IP:-127.0.0.1}\"}]}}}]" ;;
    *) echo "Unexpected or unscoped Docker call: $*" >&2; exit 99 ;;
esac
SHIM
chmod +x "$WORK/bin/docker"
export PATH="$WORK/bin:$PATH"
unset DEPLOY_ENVIRONMENT
passed=0 failed=0
check() {
    local expected=$1 name=$2 rc=0
    shift 2
    "$@" > "$WORK/output" 2>&1 || rc=$?
    if [ "$rc" = "$expected" ]; then
        passed=$((passed+1)); echo "PASS $name"
    else
        failed=$((failed+1)); echo "FAIL $name (exit $rc, expected $expected)"; cat "$WORK/output"
    fi
}
check 0 default internal_ports_check config docker compose -p own
FX_IP=0.0.0.0 check 1 wildcard internal_ports_check config docker compose -p own
FX_IP=192.168.1.2 check 1 lan internal_ports_check config docker compose -p own
FX_IP=0.0.0.0 FX_BIND=0.0.0.0 check 0 local-opt-out internal_ports_check config docker compose -p own
cp "$WORK/output" "$WORK/warning"
check 0 opt-out-warning grep -q WARNING "$WORK/warning"
FX_IP=0.0.0.0 FX_BIND=0.0.0.0 FX_ENV=dev check 1 shared-dev-refusal internal_ports_check config docker compose -p own
FX_IP=192.168.250.1 FX_ALLOW=192.168.250.1 FX_ENV=dev check 0 allowed-bridge internal_ports_check config docker compose -p own
FX_IP=0.0.0.0 FX_ALLOW=0.0.0.0 FX_ENV=dev check 1 wildcard-never-allowlisted internal_ports_check config docker compose -p own
check 0 own-project-live internal_ports_check live docker compose -p own
FX_IP=:: check 1 live-ipv6-wildcard internal_ports_check live docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 FX_BIND=0.0.0.0 check 0 loki-loopback-with-local-opt-out internal_ports_check config docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 FX_BIND=0.0.0.0 FX_IP=0.0.0.0 check 1 loki-refuses-local-opt-out internal_ports_check config docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 FX_IP=192.168.250.1 FX_ALLOW=192.168.250.1 FX_ENV=dev check 1 loki-refuses-allowed-bridge internal_ports_check config docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 check 0 loki-live-loopback internal_ports_check live docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 FX_BIND=0.0.0.0 FX_IP=0.0.0.0 check 1 loki-live-refuses-local-opt-out internal_ports_check live docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 FX_IP=192.168.250.1 FX_ALLOW=192.168.250.1 FX_ENV=dev check 1 loki-live-refuses-allowed-bridge internal_ports_check live docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 FX_IP=::1 check 0 loki-ipv6-loopback internal_ports_check config docker compose -p own
FX_SERVICE=lgtm FX_TARGET=3100 FX_IP=:: check 1 loki-live-ipv6-wildcard internal_ports_check live docker compose -p own
echo "passed: $passed/$((passed+failed)) failed: $failed"
[ "$failed" = 0 ]
