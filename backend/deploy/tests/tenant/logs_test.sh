#!/usr/bin/env bash
# Offline host-adapter contract: Python stdlib and a Docker shim only.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
# shellcheck source=fake-age.sh
source "$HERE/fake-age.sh"
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export FX=$WORK/fx
mkdir -p "$WORK/bin" "$FX/state/env"
export TENANT_STATE_DIR=$FX/state
unset TENANT_ENVIRONMENTS_TSV
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >> "$FX/docker.calls"
case $1 in
    ps)
        [[ " $* " == *' --filter label=com.docker.compose.project=rpg-t-alpha '* ]] || exit 90
        [[ " $* " == *' --filter label=cuvara.tenant.id=alpha '* ]] || exit 91
        if [[ ${FOREIGN:-0} == 1 ]]; then printf '%s\n' cccccccccccc; exit; fi
        if [[ " $* " == *' --filter label=cuvara.tenant.service=gateway '* ]]; then
            printf '%s\n' bbbbbbbbbbbb
        else printf '%s\n' aaaaaaaaaaaa bbbbbbbbbbbb; fi ;;
    inspect)
        case $2 in
            aaaaaaaaaaaa) tenant=alpha; project=rpg-t-alpha; service=gameserver ;;
            bbbbbbbbbbbb) tenant=alpha; project=rpg-t-alpha; service=gateway ;;
            cccccccccccc)
                tenant=beta; project=rpg-t-alpha; service=gateway
                if [[ ${FOREIGN_PROJECT:-0} == 1 ]]; then tenant=alpha; project=rpg-t-beta; fi ;;
            *) exit 92 ;;
        esac
        printf '[{"Config":{"Labels":{"com.docker.compose.project":"%s","cuvara.tenant.id":"%s","cuvara.tenant.service":"%s"}}}]\n' "$project" "$tenant" "$service" ;;
    logs)
        [[ $2 == --timestamps && $3 == --since && $5 == --until && $# -ge 7 ]] || exit 93
        # Real docker applies --tail BEFORE --since/--until (moby getTailFiles).
        tail=''
        if [[ $7 == --tail ]]; then tail=$8; fi
        case ${@: -1} in
            aaaaaaaaaaaa)
                case ${MODE:-normal} in
                    normal)
                        printf '2026-12-16T00:00:02.000000002Z later\n'
                        printf '2026-12-16T00:00:01.000000001Z earlier\n'
                        printf '2026-12-16T00:00:03Z diagnostic\n' >&2 ;;
                    secrets)
                        printf '2026-12-16T00:00:01Z literal=alpha-env-private quoted=quoted-env-private short=abcd level=info name=nakama public=8080 enabled=true\n'
                        printf '2026-12-16T00:00:02Z Bearer bearer-private\n'
                        printf '2026-12-16T00:00:03Z Authorization: Basic basic-private\n' >&2
                        printf '2026-12-16T00:00:04Z eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhIn0.signature\n'
                        printf '2026-12-16T00:00:05Z join_token=join-private join-token join-space-private\n'
                        printf '2026-12-16T00:00:06Z password=pass-private secret="secret private" token=token-private key=key-private\n'
                        printf '2026-12-16T00:00:07Z postgres://db-user:db-private@db:5432/game postgresql://user:other-private@db/game\n'
                        printf '2026-12-16T00:00:08Z {"password":"json-private","joinToken":"json-join-private"}\n' ;;
                    store_secrets)
                        printf '2026-12-16T00:00:01Z jwt in log store-jwt-private end\n'
                        printf '2026-12-16T00:00:02Z db pw db-store-private end\n'
                        printf '2026-12-16T00:00:03Z url pw alone url-pw-private end\n'
                        printf '2026-12-16T00:00:04Z level=info name=nakama public=8080 enabled=true\n' ;;
                    past_window)
                        python3 - "$4" "$6" "$tail" <<'PY'
import datetime as dt
import sys
since, until, tail = sys.argv[1:4]
rows = [f'2026-12-16T00:00:{n:02d}Z in-window-{n}' for n in (10, 11, 12)]
rows += [f'2026-12-16T02:00:{n:02d}Z after-window-{n}' for n in range(5)]
if tail:
    rows = rows[-int(tail):]
parse = lambda text: dt.datetime.fromisoformat(text.replace('Z', '+00:00'))
for row in rows:
    if parse(since) <= parse(row.split(' ', 1)[0]) <= parse(until):
        print(row)
PY
                        ;;
                    unicode) printf '2026-12-16T00:00:01Z café🚀\n' ;;
                    long_records)
                        python3 - <<'PY'
for index, line in enumerate([
        '.' * 16384,
        '.' * 16385,
        '.' * 16383 + '\U0001f680',
        '.' * 16380 + 'alpha-env-private' + ' suffix',
        '.' * 16370 + 'alpha-env-private'], 1):
    print(f'2026-12-16T00:00:0{index}Z {line}')
PY
                        ;;
                    failure) printf 'private Docker diagnostic\n' >&2; exit 1 ;;
                esac ;;
            bbbbbbbbbbbb)
                if [[ ${MODE:-normal} == normal ]]; then
                    printf '2026-12-16T00:00:02.500000000Z gateway-middle\n'
                fi ;;
            *) exit 94 ;;
        esac ;;
    *) exit 95 ;;
esac
SHIM
chmod +x "$WORK/bin/docker"
export PATH=$WORK/bin:$PATH
ports=''
for port in {21000..21017}; do ports+=${ports:+,}$port; done
printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\ntenant-alpha\t/fixture/alpha\trpg-t-alpha\trpgt-alpha\t%s\n' "$ports" > "$FX/state/tenants.tsv"
cat > "$FX/state/env/alpha.env" <<'ENV'
PASSWORD=alpha-env-private
QUOTED='quoted-env-private'
API_KEY=abcd
LOG_LEVEL=info
SERVICE_NAME=nakama
PORT=8080
ENABLED=true
UNSAFE=$(touch /must-not-evaluate-tenant-env)
ENV
run() {
    STATUS=0
    bash "$DEPLOY/tenant/tenant.sh" logs "$@" > "$FX/stdout" 2> "$FX/stderr" || STATUS=$?
}
fetch() {
    run alpha --since 2026-12-16T00:00:00Z --until 2026-12-16T01:00:00Z "$@"
}
check_json() {
    python3 - "$FX/stdout" "$1" <<'PY'
import json
import sys
with open(sys.argv[1], encoding='utf-8') as source:
    value = json.load(source)
assert set(value) == {'tenant', 'since', 'until', 'services', 'lines', 'line_count',
                      'byte_count', 'truncated', 'redacted_count', 'lines_truncated',
                      'secret_store'}
assert value['tenant'] == 'alpha'
assert value['line_count'] == len(value['lines'])
assert all(set(row) == {'time', 'service', 'stream', 'line'} for row in value['lines'])
size = sum(len(f'{r["time"]} {r["service"]} {r["line"]}\n'.encode()) for r in value['lines'])
assert value['byte_count'] == size
assert eval(sys.argv[2], {'__builtins__': {}, 'len': len, 'all': all}, {'v': value})
PY
}
arguments() {
    local args
    for args in missing-since missing-value unknown-service bad-time reversed long zero-lines large-lines large-bytes negative unknown; do
        case $args in
            missing-since) run alpha ;;
            missing-value) fetch --max-lines ;;
            unknown-service) fetch --service other ;;
            bad-time) run alpha --since invalid --until 2026-12-16T01:00:00Z ;;
            reversed) run alpha --since 20 --until 10 ;;
            long) run alpha --since 0 --until 86401 ;;
            zero-lines) fetch --max-lines 0 ;;
            large-lines) fetch --max-lines 5001 ;;
            large-bytes) fetch --max-bytes 4194305 ;;
            negative) fetch --max-bytes -1 ;;
            unknown) fetch --apply ;;
        esac
        [[ $STATUS == 2 && ! -s $FX/docker.calls ]] || return 1
    done
}
unknown_tenant() {
    run beta --since 0 --until 3600
    [[ $STATUS == 1 && ! -s $FX/docker.calls && ! -s $FX/stdout ]]
}
merged() {
    fetch --json
    [[ $STATUS == 0 ]] && check_json 'v["line_count"] == 4 and not v["truncated"] and v["lines"][0]["line"] == "earlier" and v["lines"][-1]["stream"] == "stderr" and v["services"] == ["gameserver", "gateway"]'
}
service_filter() {
    fetch --service gateway --json
    [[ $STATUS == 0 ]] && check_json 'v["services"] == ["gateway"] and v["line_count"] == 1' &&
        ! grep -q 'logs .*aaaaaaaaaaaa' "$FX/docker.calls"
}
foreign_tenant() {
    export FOREIGN=1
    fetch --json
    unset FOREIGN
    [[ $STATUS == 1 && ! -s $FX/stdout ]] && ! grep -q '^logs ' "$FX/docker.calls"
}
foreign_project() {
    export FOREIGN=1 FOREIGN_PROJECT=1
    fetch --json
    unset FOREIGN FOREIGN_PROJECT
    [[ $STATUS == 1 && ! -s $FX/stdout ]] && ! grep -q '^logs ' "$FX/docker.calls"
}
line_cap() {
    fetch --max-lines 2 --json
    [[ $STATUS == 0 ]] && check_json 'v["line_count"] == 2 and v["truncated"] and v["lines"][0]["line"] == "gateway-middle" and v["lines"][-1]["line"] == "diagnostic"'
}
no_docker_tail() {
    fetch --max-lines 7 --json
    [[ $STATUS == 0 && $(grep -c '^logs ' "$FX/docker.calls") == 2 ]] &&
        ! grep -q -- '--tail' "$FX/docker.calls" &&
        check_json 'v["line_count"] == 4 and v["lines_truncated"] == 0'
}
past_window() {
    # Newest lines lie after --until: a --tail before the window filter would drop all.
    export MODE=past_window
    fetch --max-lines 3 --json
    unset MODE
    [[ $STATUS == 0 ]] && check_json 'v["line_count"] == 3 and not v["truncated"] and [r["line"] for r in v["lines"]] == ["in-window-10", "in-window-11", "in-window-12"]'
}
timestamp_parser() {
    # Strict stand-in for Python < 3.11 fromisoformat: only 0/3/6 fraction digits, no 'Z'.
    python3 - "$DEPLOY/tenant/logs-redact.py" <<'PY'
import datetime as dt
import importlib.util
import re
import sys
import types
spec = importlib.util.spec_from_file_location('logs_redact', sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class Strict(dt.datetime):
    @classmethod
    def fromisoformat(cls, text):
        fraction = re.search(r'\.(\d+)', text)
        if text.endswith('Z') or (fraction and len(fraction.group(1)) not in (3, 6)):
            raise ValueError('pre-3.11 fromisoformat')
        return super().fromisoformat(text)


module.dt = types.SimpleNamespace(datetime=Strict, timezone=dt.timezone, timedelta=dt.timedelta)
utc = dt.timezone.utc
base = dt.datetime(2026, 12, 16, 0, 0, 1, tzinfo=utc)
for text, want in (
        ('2026-12-16T00:00:01.123456789Z', base.replace(microsecond=123456)),
        ('2026-12-16T00:00:01Z', base),
        ('2026-12-16T00:00:01.5Z', base.replace(microsecond=500000)),
        ('2026-12-16T00:00:01.123Z', base.replace(microsecond=123000)),
        ('2026-12-16T07:00:01.000000001+07:00', base)):
    assert module.timestamp(text) == want, text
PY
}
record_cap() {
    export MODE=long_records
    fetch --json
    unset MODE
    [[ $STATUS == 0 ]] || return 1
    check_json 'v["line_count"] == 5 and v["lines_truncated"] == 3 and v["truncated"] and v["redacted_count"] == 2 and v["lines"][0]["line"] == "." * 16384 and v["lines"][1]["line"] == "." * 16384 + " [TRUNCATED]" and v["lines"][2]["line"] == "." * 16383 + " [TRUNCATED]" and v["lines"][3]["line"] == "." * 16380 + "[RED [TRUNCATED]" and v["lines"][4]["line"] == "." * 16370 + "[REDACTED]"' || return 1
    ! grep -Eq 'alpha-env-private|alpha-env|private|suffix' "$FX/stdout" "$FX/stderr"
}
byte_cap() {
    fetch --max-bytes 50 --json
    [[ $STATUS == 0 ]] && check_json 'v["byte_count"] <= 50 and v["line_count"] == 1 and v["truncated"] and v["lines"][0]["line"] == "diagnostic"'
}
tiny_cap() {
    fetch --max-bytes 1 --json
    [[ $STATUS == 0 ]] && check_json 'v["byte_count"] == 0 and v["line_count"] == 0 and v["truncated"]'
}
redaction() {
    export MODE=secrets
    fetch --json
    unset MODE
    [[ $STATUS == 0 ]] || return 1
    check_json 'v["redacted_count"] >= 16 and all("[REDACTED]" in row["line"] for row in v["lines"])' || return 1
    ! grep -Eq 'alpha-env-private|quoted-env-private|abc|bearer-private|basic-private|eyJ|join-private|join-space-private|pass-private|secret private|token-private|key-private|db-private|other-private|json-private|json-join-private' "$FX/stdout" "$FX/stderr" || return 1
    grep -q 'level=info name=nakama public=8080 enabled=true' "$FX/stdout"
}
unicode_cap() {
    export MODE=unicode
    fetch --max-bytes 40 --json
    unset MODE
    [[ $STATUS == 0 ]] && check_json 'v["byte_count"] <= 40 and v["truncated"]'
}
text_mode() {
    fetch --max-lines 1
    [[ $STATUS == 0 && $(wc -l < "$FX/stdout") == 1 ]] &&
        grep -q '^2026-12-16T00:00:03Z gameserver diagnostic$' "$FX/stdout" &&
        grep -q '"truncated": true' "$FX/stderr"
}
read_failure() {
    export MODE=failure
    fetch --json
    unset MODE
    [[ $STATUS == 1 && ! -s $FX/stdout ]] && ! grep -q 'private Docker' "$FX/stderr"
}
unix_window() {
    run alpha --since 1797379200 --until 1797465600 --json
    [[ $STATUS == 0 ]] && check_json 'not v["truncated"]'
}
store_fixture() {
    # Encrypted store as written by secrets.sh; the fixture identity lives outside
    # the deploy and state directories. Real age is used when installed.
    local recipients=$WORK/age/recipients keygen
    mkdir -p "$WORK/age" "$FX/state/secrets" || return 1
    tenant_test_secrets_setup "$WORK/age" || return 1
    read -r -a keygen <<< "$TENANT_AGE_KEYGEN_CMD"
    "${keygen[@]}" -y "$TENANT_SECRETS_IDENTITY" > "$recipients" || return 1
    local -a age
    read -r -a age <<< "$TENANT_AGE_CMD"
    printf 'JWT_SECRET=store-jwt-private\nPOSTGRES_PASSWORD=db-store-private\nGAME_DB_URL=postgres://rpg:url-pw-private@db:5432/game\n' |
        "${age[@]}" -R "$recipients" > "$FX/state/secrets/alpha.env.age" || return 1
}
store_cleanup() {
    rm -rf -- "$FX/state/secrets" "$WORK/age"
    unset TENANT_SECRETS_IDENTITY TENANT_AGE_CMD TENANT_AGE_KEYGEN_CMD TENANT_RUNTIME_DIR TENANT_RUNTIME_FS_CHECK
}
secret_store_none() {
    # A tenant without an encrypted store; a descriptor number from the caller is ignored.
    export TENANT_LOGS_SECRETS_FD=5
    fetch --json
    unset TENANT_LOGS_SECRETS_FD
    [[ $STATUS == 0 ]] && check_json 'v["secret_store"] == "none"' && ! grep -q 'not applied' "$FX/stderr"
}
secret_store_applied() {
    local ok=1
    store_fixture || { store_cleanup; return 1; }
    export MODE=store_secrets
    fetch --json
    unset MODE
    if [[ $STATUS == 0 ]] && check_json 'v["secret_store"] == "applied" and v["line_count"] == 4 and v["redacted_count"] == 3 and v["lines"][-1]["line"] == "level=info name=nakama public=8080 enabled=true"' &&
        ! grep -rqE 'store-jwt-private|db-store-private|url-pw-private' "$FX/stdout" "$FX/stderr" "$FX/docker.calls" &&
        ! grep -q 'not applied' "$FX/stderr"; then ok=0; fi
    # Plaintext must not reach any file under the fixture tree (state, work files).
    if ((ok == 0)) && grep -rqF -e store-jwt-private -e db-store-private -e url-pw-private "$FX/state" "$WORK/age"; then ok=1; fi
    store_cleanup
    return "$ok"
}
secret_store_unavailable() {
    # A loose identity is refused: the store is not read, the limit is reported.
    local ok=1
    store_fixture || { store_cleanup; return 1; }
    chmod 644 "$TENANT_SECRETS_IDENTITY"
    export MODE=store_secrets
    fetch --json
    unset MODE
    if [[ $STATUS == 0 ]] && check_json 'v["secret_store"] == "unavailable" and v["line_count"] == 4' &&
        grep -q 'tenant logs: encrypted secret store not applied' "$FX/stderr"; then ok=0; fi
    store_cleanup
    return "$ok"
}
secret_store_wrong_key() {
    # Decryption failure never aborts the fetch and never prints the age diagnostic.
    local ok=1
    store_fixture || { store_cleanup; return 1; }
    printf 'garbage\n' > "$FX/state/secrets/alpha.env.age"
    fetch --json
    if [[ $STATUS == 0 ]] && check_json 'v["secret_store"] == "unavailable"' &&
        ! grep -qi 'age' "$FX/stderr"; then ok=0; fi
    store_cleanup
    return "$ok"
}
cases=0 failures=0
for test in arguments unknown_tenant merged service_filter foreign_tenant foreign_project line_cap no_docker_tail past_window timestamp_parser record_cap byte_cap tiny_cap redaction secret_store_none secret_store_applied secret_store_unavailable secret_store_wrong_key unicode_cap text_mode read_failure unix_window; do
    : > "$FX/docker.calls"
    cases=$((cases+1))
    if "$test"; then printf 'ok %d - %s\n' "$cases" "$test"
    else printf 'not ok %d - %s\n' "$cases" "$test"; failures=$((failures+1)); fi
done
if ((failures == 0 && cases > 0)); then printf 'RESULT=PASS cases=%d\n' "$cases"; exit 0; fi
printf 'RESULT=FAIL cases=%d failures=%d\n' "$cases" "$failures"
exit 1
