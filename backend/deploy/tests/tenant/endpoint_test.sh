#!/usr/bin/env bash
# Offline endpoint contracts. All state, public addresses and AWS calls are fixtures.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
TENANT=$DEPLOY/tenant/tenant.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
# shellcheck source=fake-age.sh
source "$HERE/fake-age.sh"
tenant_test_secrets_setup "$WORK" || exit 1
unset TENANT_ENVIRONMENTS_TSV TENANT_ENV_EXAMPLE TENANT_AWS_BIN TENANT_FIREWALL_REGION
unset TENANT_FIREWALL_SG_ID TENANT_FIREWALL_CIDR TENANT_TLS TENANT_VOLUME_CHECK
export TENANT_STATE_DIR=$WORK/state TENANT_DEPLOY_ROOT=$WORK/deploy
export TENANT_PREFLIGHT=skip TENANT_PLUGIN_CHECK=skip TENANT_LOCK_TIMEOUT=0
export ENDPOINT_FX=$WORK
mkdir "$WORK/bin" || exit 1
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
case "$1" in
    volume|ps) exit 0 ;;
    inspect)
        echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]' ;;
    compose)
        # Answer the internal-port guard the way tenant_test.sh's shim does.
        case " $* " in
            *" config --environment "*) echo BIND_INTERNAL=127.0.0.1 ;;
            *" config --format json "*) echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}' ;;
            *" ps --all --quiet "*) echo fixture-container ;;
            *) printf 'gateway\trunning\thealthy\n' ;;
        esac ;;
    *) exit 99 ;;
esac
SHIM
cat > "$WORK/bin/aws" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$ENDPOINT_FX/aws.log"
if [[ -n ${ENDPOINT_AWS_ERROR:-} ]]; then printf '%s\n' "$ENDPOINT_AWS_ERROR" >&2; exit 42; fi
SHIM
chmod +x "$WORK/bin/docker" "$WORK/bin/aws" || exit 1
export PATH=$WORK/bin:$PATH
# Construct disposable values at runtime; no operator address or group is stored.
HOST=$(printf '%s.%s' endpoint-test invalid)
SG=$(printf 'sg-%08x' 123)
IP=$(printf '%d.%d.%d.%d' 192 0 2 19)
BAD_IP=$(printf '%d.%d.%d.%d' 999 1 1 1)
export TENANT_FIREWALL_SG_ID=$SG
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
expect_exit() {
    local want=$1 got=0
    shift
    "$@" > "$WORK/stdout" 2> "$WORK/stderr" || got=$?
    [[ $got == "$want" ]] || { printf 'Expected exit %s, got %s\n' "$want" "$got"; return 1; }
}
value() {
    awk -F= -v key="$2" '$1 == key {v=substr($0,length(key)+2); sub(/\r$/, "", v)} END {print v}' "$TENANT_STATE_DIR/env/$1.env"
}
snapshot() {
    find "$TENANT_STATE_DIR" -type f -exec sha256sum {} \; | LC_ALL=C sort
}
expected_rules() {
    local action=$1 base=$2 region=${3:-} cidr=${4:-0.0.0.0/0}
    printf 'ec2 %s-security-group-ingress --group-id %s --protocol tcp --port %s --cidr %s%s\n' "$action" "$SG" "$base" "$cidr" "$region"
    printf 'ec2 %s-security-group-ingress --group-id %s --protocol udp --port %s --cidr %s%s\n' "$action" "$SG" "$((base+2))" "$cidr" "$region"
    printf 'ec2 %s-security-group-ingress --group-id %s --protocol tcp --port %s --cidr %s%s\n' "$action" "$SG" "$((base+8))" "$cidr" "$region"
}
exact_rules() {
    expected_rules "$@" > "$WORK/expected"
    cmp -s "$WORK/expected" "$WORK/aws.log" || { diff -u "$WORK/expected" "$WORK/aws.log"; return 1; }
}
provision_three() {
    local id
    for id in alpha bravo charlie; do
        expect_exit 0 bash "$TENANT" provision "$id" --no-tls --apply || return 1
    done
    [[ $(value alpha GATEWAY_CONTAINER_PORT) == 20000 && $(value bravo GATEWAY_CONTAINER_PORT) == 20100 && $(value charlie GATEWAY_CONTAINER_PORT) == 20200 ]]
}
apply_block() {
    local id=$1 base=$2
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint "$id" --host "$HOST" --apply --firewall aws-sg &&
        exact_rules authorize "$base" && [[ $(value "$id" TENANT_PUBLIC_HOST) == "$HOST" && $(value "$id" GAMESERVER_PUBLIC_ADDR) == "$HOST:$((base+2))" ]] &&
        [[ $(value "$id" TENANT_FIREWALL_APPLIED) == aws-sg && $(value "$id" TENANT_FIREWALL_APPLIED_CIDR) == 0.0.0.0/0 && $(value "$id" TENANT_FIREWALL_APPLIED_SG_ID) == "$SG" ]]
}
dry_run() {
    local before
    before=$(snapshot)
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint alpha --host "$IP" --firewall aws-sg &&
        [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]] &&
        grep -Fxq "TENANT_PUBLIC_HOST=$IP" "$WORK/stdout" &&
        grep -Fxq "GAMESERVER_PUBLIC_ADDR=$IP:20002" "$WORK/stdout" &&
        grep -Fq 'authorize-security-group-ingress' "$WORK/stdout"
}
no_firewall() {
    local id=$1 recorded
    recorded=$(grep '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/$id.env")
    : > "$WORK/aws.log"
    unset TENANT_FIREWALL_SG_ID
    expect_exit 0 bash "$TENANT" endpoint "$id" --host "$HOST" --apply &&
        [[ ! -s $WORK/aws.log && $(value "$id" TENANT_PUBLIC_HOST) == "$HOST" &&
            $(grep '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/$id.env") == "$recorded" ]] &&
        grep -Fq 'security-group-id' "$WORK/stdout"
}
reapply_changed() {
    local key=$1 val=$2
    cp "$TENANT_STATE_DIR/env/alpha.env" "$WORK/reapply.env" || return 1
    cp "$WORK/aws.log" "$WORK/reapply.aws.log" || return 1
    # Start from the recorded configuration so only $key differs.
    export TENANT_FIREWALL_CIDR="$(value alpha TENANT_FIREWALL_APPLIED_CIDR)"
    export TENANT_FIREWALL_SG_ID="$(value alpha TENANT_FIREWALL_APPLIED_SG_ID)"
    export TENANT_FIREWALL_REGION="$(value alpha TENANT_FIREWALL_APPLIED_REGION)"
    if [[ $val == unset ]]; then unset "$key"; else export "$key=$val"; fi
    expect_exit 1 bash "$TENANT" endpoint alpha --host "$IP" --apply --firewall aws-sg &&
        cmp -s "$WORK/reapply.env" "$TENANT_STATE_DIR/env/alpha.env" &&
        cmp -s "$WORK/reapply.aws.log" "$WORK/aws.log" &&
        grep -Fq "$key differs from TENANT_FIREWALL_APPLIED_${key#TENANT_FIREWALL_}" "$WORK/stderr" &&
        grep -Fq 'tenant.sh endpoint alpha --close --apply --firewall aws-sg first' "$WORK/stderr" &&
        ! grep -Fq -- "$SG" "$WORK/stderr" && ! grep -Fq -- "$IP" "$WORK/stderr" &&
        { [[ $val == unset ]] || ! grep -Fq -- "$val" "$WORK/stderr"; }
}
reapply_same() {
    local recorded
    recorded=$(grep '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/alpha.env")
    export ENDPOINT_AWS_ERROR=InvalidPermission.Duplicate
    # An explicit default is equivalent to the initially omitted CIDR/region.
    export TENANT_FIREWALL_CIDR=0.0.0.0/0 TENANT_FIREWALL_REGION=''
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint alpha --host "$IP" --apply --firewall aws-sg &&
        exact_rules authorize 20000 &&
        [[ $(value alpha TENANT_PUBLIC_HOST) == "$IP" && $(value alpha GAMESERVER_PUBLIC_ADDR) == "$IP:20002" &&
            $(grep '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/alpha.env") == "$recorded" ]]
}
missing_sg() {
    local before
    before=$(snapshot)
    : > "$WORK/aws.log"
    unset TENANT_FIREWALL_SG_ID
    expect_exit 1 bash "$TENANT" endpoint alpha --host "$IP" --apply --firewall aws-sg &&
        [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]]
}
bad_config() {
    local key=$1 val=$2 before
    before=$(snapshot)
    export "$key=$val"
    : > "$WORK/aws.log"
    expect_exit 1 bash "$TENANT" endpoint alpha --host "$HOST" --apply --firewall aws-sg &&
        [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]]
}
invalid_regions() {
    local id=region-invalid region before
    expect_exit 0 bash "$TENANT" provision "$id" --no-tls --apply || return 1
    before=$(snapshot)
    : > "$WORK/aws.log"
    for region in 'has space' 'Uppercase' 'region/name' 'region_name'; do
        export TENANT_FIREWALL_REGION=$region
        expect_exit 2 bash "$TENANT" endpoint "$id" --host "$HOST" --apply --firewall aws-sg &&
            grep -Fq 'Invalid TENANT_FIREWALL_REGION' "$WORK/stderr" &&
            [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]] || return 1
        # Validation also precedes the changed-config guard on published tenants.
        expect_exit 2 bash "$TENANT" endpoint alpha --host "$HOST" --apply --firewall aws-sg &&
            grep -Fq 'Invalid TENANT_FIREWALL_REGION' "$WORK/stderr" &&
            [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]] || return 1
    done
    unset TENANT_FIREWALL_REGION
    expect_exit 0 bash "$TENANT" deprovision "$id" --apply
}
invalid_hosts() {
    local host before
    before=$(snapshot)
    : > "$WORK/aws.log"
    for host in '' 'has space' 'https://host' 'host:123' 'path/name' '::1' '.edge' 'edge.' 'a..b' '-edge' 'edge-' "$BAD_IP" 'a_b'; do
        expect_exit 2 bash "$TENANT" endpoint alpha --host "$host" --apply --firewall aws-sg || return 1
    done
    [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]]
}
PY=''
for candidate in python3 python; do
    if command -v "$candidate" >/dev/null && "$candidate" -c 'import json' >/dev/null 2>&1; then PY=$candidate; break; fi
done
status_endpoints() {
    local id=$1 base=$2 host=$3 scheme=${4:-http}
    expect_exit 0 bash "$TENANT" status "$id" --json || return 1
    if [[ -n $PY ]]; then
        "$PY" - "$WORK/stdout" "$id" "$base" "$host" "$scheme" <<'PY'
import json, sys
path, tenant, base, host, scheme = sys.argv[1:]
doc = json.load(open(path))
assert doc['tenant_id'] == tenant and doc['public_host'] == host
assert set(doc) == {'tenant_id', 'tier', 'compose_project', 'state', 'tls', 'watched', 'tls_fingerprint', 'public_host', 'endpoints', 'services'}
assert doc['tier'] == 'starter'
expected = {}
for label, protocol, offset in [('gateway_tcp', 'tcp', 0), ('game_udp', 'udp', 2), ('nakama_http', 'tcp', 8)]:
    expected[label] = dict(protocol=protocol, host=host, port=int(base)+offset)
expected['nakama_http']['scheme'] = scheme
assert doc['endpoints'] == expected
PY
    else
        printf '    Python unavailable; validating serialized endpoint fields with grep\n'
        grep -Fq "\"public_host\":\"$host\"" "$WORK/stdout" &&
            grep -Fq "\"gateway_tcp\":{\"protocol\":\"tcp\",\"host\":\"$host\",\"port\":$base}" "$WORK/stdout" &&
            grep -Fq "\"game_udp\":{\"protocol\":\"udp\",\"host\":\"$host\",\"port\":$((base+2))}" "$WORK/stdout" &&
            grep -Fq "\"nakama_http\":{\"protocol\":\"tcp\",\"host\":\"$host\",\"port\":$((base+8)),\"scheme\":\"$scheme\"}" "$WORK/stdout"
    fi
}
close_endpoint() {
    export TENANT_FIREWALL_CIDR=$IP/32 TENANT_FIREWALL_SG_ID=$(printf 'sg-%08x' 456)
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint bravo --close --apply --firewall aws-sg && exact_rules revoke 20100 &&
        grep -Fq 'environment value differs' "$WORK/stderr" &&
        ! grep -q '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/bravo.env" &&
        ! grep -q '^TENANT_PUBLIC_HOST=' "$TENANT_STATE_DIR/env/bravo.env" &&
        [[ $(value bravo GAMESERVER_PUBLIC_ADDR) == :20102 ]] && status_endpoints bravo 20100 ''
}
close_dry() {
    local before
    before=$(snapshot)
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint alpha --close --firewall aws-sg &&
        [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]]
}
deprovision_block() {
    local id=$1 base=$2
    local region='' cidr=0.0.0.0/0
    if [[ $id == alpha ]]; then region=' --region fixture-region'; cidr=$IP/32; fi
    export TENANT_FIREWALL_CIDR=$IP/24 TENANT_FIREWALL_SG_ID=$(printf 'sg-%08x' 456) TENANT_FIREWALL_REGION=changed-region
    # Bravo was explicitly closed and has no recorded configuration to prefer.
    if [[ $id == bravo ]]; then export TENANT_FIREWALL_SG_ID=$SG TENANT_FIREWALL_CIDR=0.0.0.0/0; unset TENANT_FIREWALL_REGION; fi
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" deprovision "$id" --apply --firewall aws-sg && exact_rules revoke "$base" "$region" "$cidr" &&
        [[ ! -f $TENANT_STATE_DIR/env/$id.env && -f $TENANT_STATE_DIR/retired/$id.env ]] &&
        ! grep -q '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/retired/$id.env" &&
        ! grep -q "^tenant-$id"$'\t' "$TENANT_STATE_DIR/tenants.tsv"
}
reuse_endpoint() {
    local mode=$1 id=reuse-$1 base before recorded key
    export TENANT_FIREWALL_CIDR=$IP/32 TENANT_FIREWALL_REGION=fixture-region
    expect_exit 0 bash "$TENANT" provision "$id" --no-tls --apply || return 1
    base=$(value "$id" GATEWAY_CONTAINER_PORT)
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint "$id" --host "$HOST" --apply --firewall aws-sg &&
        exact_rules authorize "$base" ' --region fixture-region' "$IP/32" || return 1
    recorded=$(grep '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/$id.env" | LC_ALL=C sort)
    : > "$WORK/aws.log"
    if [[ $mode == retired ]]; then
        expect_exit 0 bash "$TENANT" deprovision "$id" --apply &&
            [[ $(grep '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/retired/$id.env" | LC_ALL=C sort) == "$recorded" ]] || return 1
    fi
    before=$(snapshot)
    expect_exit 0 bash "$TENANT" provision "$id" --no-tls --reuse-secrets &&
        [[ $(snapshot) == "$before" && ! -s $WORK/aws.log ]] || return 1
    for key in TENANT_FIREWALL_APPLIED TENANT_FIREWALL_APPLIED_CIDR TENANT_FIREWALL_APPLIED_SG_ID TENANT_FIREWALL_APPLIED_REGION; do
        grep -Fxq "$key=<reused>" "$WORK/stdout" || return 1
    done
    ! grep -Fq -- "$SG" "$WORK/stdout" && ! grep -Fq -- "$IP/32" "$WORK/stdout" || return 1
    expect_exit 0 bash "$TENANT" provision "$id" --no-tls --reuse-secrets --apply &&
        [[ ! -s $WORK/aws.log && $(value "$id" TENANT_PUBLIC_HOST) == "$HOST" &&
            $(value "$id" GAMESERVER_PUBLIC_ADDR) == "$HOST:$((base+2))" &&
            $(grep '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/$id.env" | LC_ALL=C sort) == "$recorded" ]] &&
        ! grep -Fq -- "$SG" "$WORK/stdout" && ! grep -Fq -- "$IP/32" "$WORK/stdout" || return 1
    status_endpoints "$id" "$base" "$HOST" || return 1
    # Teardown must prefer the reused record even after operator settings change.
    export TENANT_FIREWALL_SG_ID=$(printf 'sg-%08x' 456) TENANT_FIREWALL_CIDR=0.0.0.0/0 TENANT_FIREWALL_REGION=changed-region
    expect_exit 0 bash "$TENANT" deprovision "$id" --apply --force --firewall aws-sg &&
        exact_rules revoke "$base" ' --region fixture-region' "$IP/32" &&
        ! grep -Fq -- '--cidr 0.0.0.0/0' "$WORK/aws.log" &&
        ! grep -Fq -- "$SG" "$WORK/stdout" && ! grep -Fq -- "$IP/32" "$WORK/stdout" &&
        ! grep -Fq -- "$SG" "$WORK/stderr" && ! grep -Fq -- "$IP/32" "$WORK/stderr" &&
        ! grep -q '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/retired/$id.env" || return 1
    : > "$WORK/aws.log"
    # A successful revoke must not be resurrected by later retired-file reuse.
    expect_exit 0 bash "$TENANT" provision "$id" --no-tls --reuse-secrets --apply &&
        [[ $(value "$id" TENANT_PUBLIC_HOST) == "$HOST" &&
            $(value "$id" GAMESERVER_PUBLIC_ADDR) == "$HOST:$((base+2))" && ! -s $WORK/aws.log ]] &&
        ! grep -q '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/$id.env" || return 1
    expect_exit 0 bash "$TENANT" deprovision "$id" --apply &&
        [[ ! -s $WORK/aws.log ]] && ! grep -Fq 'ingress rules stay open' "$WORK/stderr"
}
aws_error() {
    local error=$1 action=$2 want=$3
    export ENDPOINT_AWS_ERROR=$error
    : > "$WORK/aws.log"
    if [[ $action == authorize ]]; then
        expect_exit "$want" bash "$TENANT" endpoint alpha --host "$IP" --apply --firewall aws-sg || return 1
        [[ $(value alpha TENANT_PUBLIC_HOST) == "$IP" && $(value alpha GAMESERVER_PUBLIC_ADDR) == "$IP:20002" ]] || return 1
        if [[ $want == 1 ]]; then grep -Fq 'env changes remain; re-run' "$WORK/stderr" || return 1; fi
    else
        expect_exit "$want" bash "$TENANT" endpoint alpha --close --apply --firewall aws-sg || return 1
    fi
    if [[ $want == 0 ]]; then exact_rules "$action" 20000; else [[ $(wc -l < "$WORK/aws.log") == 1 ]]; fi
}
deprovision_failure() {
    local before
    before=$(snapshot)
    export ENDPOINT_AWS_ERROR=AccessDenied
    : > "$WORK/aws.log"
    expect_exit 1 bash "$TENANT" deprovision alpha --apply --firewall aws-sg &&
        [[ $(snapshot) == "$before" && $(wc -l < "$WORK/aws.log") == 1 ]] &&
        grep -Fq 'tenant state retained' "$WORK/stderr"
}
region_cidr() {
    # Existing authorization must be closed before its configuration changes.
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint alpha --close --apply --firewall aws-sg &&
        exact_rules revoke 20000 &&
        ! grep -q '^TENANT_FIREWALL_APPLIED' "$TENANT_STATE_DIR/env/alpha.env" || return 1
    export TENANT_FIREWALL_REGION=fixture-region TENANT_FIREWALL_CIDR=$IP/32
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" endpoint alpha --host "$IP" --apply --firewall aws-sg &&
        exact_rules authorize 20000 ' --region fixture-region' "$IP/32" &&
        [[ $(value alpha TENANT_FIREWALL_APPLIED_REGION) == fixture-region && $(value alpha TENANT_FIREWALL_APPLIED_CIDR) == "$IP/32" ]]
}
deprovision_warning() {
    local applied=$1 id=warning-$1
    expect_exit 0 bash "$TENANT" provision "$id" --no-tls --apply || return 1
    if [[ $applied == yes ]]; then
        expect_exit 0 bash "$TENANT" endpoint "$id" --host "$HOST" --apply --firewall aws-sg || return 1
    fi
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" deprovision "$id" --apply || return 1
    [[ ! -s $WORK/aws.log ]] || return 1
    if [[ $applied == yes ]]; then
        grep -Fq 'three cloud firewall ingress rules stay open' "$WORK/stderr" &&
            grep -Fq "tenant.sh endpoint $id --close --apply --firewall aws-sg" "$WORK/stderr" &&
            grep -Fq 'revoke-security-group-ingress' "$WORK/stdout"
    else
        ! grep -Fq 'ingress rules stay open' "$WORK/stderr"
    fi
}
deprovision_missing_env() {
    local id=missing-env
    expect_exit 0 bash "$TENANT" provision "$id" --no-tls --apply || return 1
    rm -- "$TENANT_STATE_DIR/env/$id.env" || return 1
    : > "$WORK/aws.log"
    expect_exit 0 bash "$TENANT" deprovision "$id" --apply &&
        [[ ! -s $WORK/stderr && ! -s $WORK/aws.log ]] &&
        ! grep -q "^tenant-$id"$'\t' "$TENANT_STATE_DIR/tenants.tsv"
}
status_tls() {
    local tls=$WORK/tls
    mkdir "$tls" || return 1
    # Git Bash would rewrite /CN=... into a Windows path; the variable is inert on Linux.
    MSYS2_ARG_CONV_EXCL=/CN= openssl req -x509 -newkey rsa:2048 -nodes -keyout "$WORK/endpoint.key" -out "$tls/tls.crt" -days 1 -subj /CN=localhost >/dev/null 2>&1 || return 1
    rm -f -- "$WORK/endpoint.key"
    printf 'TLS_DIR=%s\n' "$tls" >> "$TENANT_STATE_DIR/env/alpha.env"
    status_endpoints alpha 20000 "$HOST" https
}
no_hardcoded_addresses() {
    # Filter documented loopback/wildcard defaults; inspect scripts, never runtime state.
    ! grep -En 'sg-[0-9a-f]{8,17}|([0-9]{1,3}\.){3}[0-9]{1,3}|[A-Za-z0-9-]+\.(com|net|org|io|invalid|example)([^A-Za-z0-9-]|$)' "$DEPLOY"/tenant/*.sh |
        grep -vE '127\.0\.0\.1|0\.0\.0\.0|com\.docker\.compose|\.env\.example|age-encryption\.org/v1'
}
run_case 'provision allocates three different blocks' provision_three
for item in 'alpha 20000' 'bravo 20100' 'charlie 20200'; do
    read -r id base <<< "$item"
    run_case "apply $id opens exactly indices 0, 2, 8 and persists host" apply_block "$id" "$base"
done
run_case 'status JSON includes host and all three endpoints' status_endpoints alpha 20000 "$HOST"
run_case 'status JSON with TLS reports HTTPS' status_tls
run_case 'changed CIDR refuses reapply without AWS calls or env writes' reapply_changed TENANT_FIREWALL_CIDR "$IP/32"
run_case 'changed group refuses reapply without AWS calls or env writes' reapply_changed TENANT_FIREWALL_SG_ID "$(printf 'sg-%08x' 456)"
run_case 'changed region refuses reapply without AWS calls or env writes' reapply_changed TENANT_FIREWALL_REGION changed-region
run_case 'same config reapply tolerates duplicates and host changes while preserving record' reapply_same
run_case 'dry run prints address and AWS plan without changes' dry_run
run_case 'apply without firewall opt-in never invokes AWS and preserves recorded rules' no_firewall charlie
run_case 'missing security group fails before writing' missing_sg
run_case 'malformed group fails before writing' bad_config TENANT_FIREWALL_SG_ID bad
run_case 'malformed CIDR fails before writing' bad_config TENANT_FIREWALL_CIDR "$IP/33"
run_case 'malformed CIDR address fails before writing' bad_config TENANT_FIREWALL_CIDR "$BAD_IP/24"
run_case 'invalid regions exit 2 before env writes or AWS calls' invalid_regions
run_case 'invalid public hosts exit 2 before changes' invalid_hosts
run_case 'close dry run writes nothing and calls no AWS' close_dry
run_case 'close revokes exactly three ports and clears advertised host' close_endpoint
run_case 'authorize duplicate is idempotent' aws_error InvalidPermission.Duplicate authorize 0
run_case 'revoke missing rule is idempotent' aws_error InvalidPermission.NotFound revoke 0
run_case 'authorize errors fail with env changes retained' aws_error AccessDenied authorize 1
run_case 'revoke errors fail' aws_error AccessDenied revoke 1
run_case 'deprovision errors retain all local state' deprovision_failure
run_case 'after close a new CIDR and region apply and are recorded' region_cidr
run_case 'omitted recorded region refuses reapply without AWS calls or env writes' reapply_changed TENANT_FIREWALL_REGION unset
run_case 'deprovision without firewall warns for applied rules' deprovision_warning yes
run_case 'deprovision without applied rules does not warn' deprovision_warning no
run_case 'deprovision with missing env succeeds without stderr noise' deprovision_missing_env
run_case 'live reuse preserves host and firewall record until successful revoke' reuse_endpoint live
run_case 'retired reuse preserves host and firewall record until successful revoke' reuse_endpoint retired
for item in 'bravo 20100' 'charlie 20200' 'alpha 20000'; do
    read -r id base <<< "$item"
    run_case "deprovision $id revokes exactly indices 0, 2, 8" deprovision_block "$id" "$base"
done
run_case 'tenant scripts contain no operator address or security group literal' no_hardcoded_addresses
printf 'RESULT: %d passed, %d failed\n' "$((cases-failures))" "$failures"
((failures == 0 && cases > 0))
