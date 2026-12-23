#!/usr/bin/env bash
# Offline contract of `tenant.sh read-analytics-events` (analytics-tenant.sh):
# Python stdlib, coreutils timeout and a Docker shim only. The shim's Redis model
# prints replies the way redis-cli --json does; the captures below pin that model
# to the real bytes of redis:7.4-alpine (redis-cli 7.4.12).
# Runner: bash backend/deploy/tests/tenant/analytics_test.sh
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export FX=$WORK/fx
mkdir -p "$WORK/bin" "$FX/state/env"
export TENANT_STATE_DIR=$FX/state
unset TENANT_ENVIRONMENTS_TSV TENANT_ANALYTICS_TIMEOUT
# A host-side value that must never reach the docker argv.
export REDISCLI_AUTH=fixture-redis-private REDIS_PASSWORD=fixture-redis-private

# Redis model for the shim: XRANGE - + COUNT 1, XRANGE (<after> + COUNT <count>,
# XREVRANGE + - COUNT 1 over $FX/stream.json, one compact JSON line per reply.
cat > "$FX/redis_model.py" <<'PY'
import json
import os
import sys


def key(identifier):
    milliseconds, sequence = identifier.split('-')
    return int(milliseconds), int(sequence)


def encode(reply):
    # redis-cli --json: compact, UTF-8 kept raw, controls escaped (see captures).
    return json.dumps(reply, ensure_ascii=False, separators=(',', ':')).encode('utf-8') + b'\n'


if __name__ == '__main__':
    after, count = key(sys.argv[1]), int(sys.argv[2])
    path = os.environ['FX'] + '/stream.json'
    entries = []
    if os.path.exists(path):  # a missing file is a missing key
        with open(path, encoding='utf-8') as source:
            entries = json.load(source)
    page = [entry for entry in entries if key(entry[0]) > after][:count]
    sys.stdout.buffer.write(encode(entries[:1]) + encode(page) + encode(entries[-1:]))
PY

cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
{ printf '%q ' "$@"; printf '\n'; } >> "$FX/docker.calls"
case $1 in
    ps)
        [[ " $* " == *' --filter label=com.docker.compose.project=rpg-t-alpha '* ]] || exit 90
        [[ " $* " == *' --filter label=cuvara.tenant.id=alpha '* ]] || exit 91
        [[ " $* " == *' --filter label=cuvara.tenant.service=redis '* ]] || exit 92
        [[ " $* " != *' -a '* && " $* " != *' --all '* ]] || exit 93
        case ${PS_MODE:-one} in
            one) printf '%s\n' aaaaaaaaaaaa ;;
            none) ;;
            two) printf '%s\n' aaaaaaaaaaaa bbbbbbbbbbbb ;;
            foreign) printf '%s\n' cccccccccccc ;;
            bad) printf '%s\n' 'not-a-container' ;;
        esac ;;
    inspect)
        [[ $2 == --type && $3 == container && $# == 4 ]] || exit 94
        tenant=alpha project=rpg-t-alpha service=redis
        case $4 in
            aaaaaaaaaaaa) ;;
            cccccccccccc) tenant=beta ;;
            *) exit 95 ;;
        esac
        printf '[{"Config":{"Labels":{"com.docker.compose.project":"%s","cuvara.tenant.id":"%s","cuvara.tenant.service":"%s"}},"State":{"Running":%s}}]\n' \
            "$project" "$tenant" "$service" "${RUNNING:-true}" ;;
    exec)
        [[ $# == 8 && $2 == aaaaaaaaaaaa && $3 == sh && $4 == -c && $6 == sh ]] || exit 96
        printf '%s' "$5" > "$FX/exec.script"
        printf '%s\n%s\n' "$7" "$8" > "$FX/exec.args"
        case ${EXEC_MODE:-stream} in
            stream) exec python3 "$FX/redis_model.py" "$7" "$8" ;;
            raw) exec cat -- "$FX/raw" ;;
            fail) printf 'private-docker-diagnostic\n' >&2; exit 1 ;;
            sleep) exec sleep 8 ;;
        esac ;;
    *) exit 97 ;;
esac
SHIM
chmod +x "$WORK/bin/docker"
export PATH=$WORK/bin:$PATH
ports=''
for port in {21000..21017}; do ports+=${ports:+,}$port; done
printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\ntenant-alpha\t/fixture/alpha\trpg-t-alpha\trpgt-alpha\t%s\n' "$ports" > "$FX/state/tenants.tsv"
printf 'REDIS_PASSWORD=fixture-redis-private\nLOG_LEVEL=info\n' > "$FX/state/env/alpha.env"

run() {
    STATUS=0
    bash "$DEPLOY/tenant/tenant.sh" read-analytics-events "$@" > "$FX/stdout" 2> "$FX/stderr" || STATUS=$?
}
stream() { printf '%s\n' "$1" > "$FX/stream.json"; }
failed_closed() {
    [[ $STATUS == 1 && ! -s $FX/stdout ]] && ! grep -q 'leak-marker\|private' "$FX/stderr"
}
golden() {
    cmp -s -- "$FX/stdout" "$FX/expected"
}
# Normal fixture: a quote, a backslash and non-ASCII characters in payloads.
NORMAL='[["1-1",["type","t","payload","{\"a\":\"q\\\"b\\\\c\"}"]],["2-0",["type","t","payload","{\"n\":\"café 🚀\"}"]],["3-0",["type","t","payload","{\"k\":1}"]]]'

bad() {
    run "$@"
    if [[ $STATUS == 2 && ! -s $FX/stdout && ! -s $FX/docker.calls ]]; then return 0; fi
    { printf 'argument case accepted:'; printf ' %q' "$@"; printf ' (status %s)\n' "$STATUS"; } >&2
    return 1
}
arguments() {
    stream "$NORMAL"
    bad || return 1
    bad alpha || return 1
    bad alpha 0-0 || return 1
    bad alpha 0-0 1 extra || return 1
    bad alpha 0-0 1 --json || return 1
    bad alpha 0-0 --json || return 1
    bad --json alpha 0-0 || return 1
    bad -h || return 1
    bad --help || return 1
    bad alpha -h 1 || return 1
    bad alpha 0-0 -h || return 1
    bad -- alpha 0-0 || return 1
    local after count
    for after in 0 1- -1-0 a-0 1-2-3 ' 0-0' '0-0 ' $'0-0\n' '' '0-' '-0' 1.0-0 '(0-0' '+' '-' \
        123456789012345678901-0 0-123456789012345678901 18446744073709551616-0 0-18446744073709551616; do
        bad alpha "$after" 1 || return 1
    done
    for count in 0 201 01 001 x '' -1 1.0 ' 1' 1000 2000; do
        bad alpha 0-0 "$count" || return 1
    done
    bad '' 0-0 1 || return 1
    bad Alpha 0-0 1 || return 1
    bad dev 0-0 1 || return 1
}
bad_timeout() {
    local value
    for value in 0 61 x 1.5 -1 010; do
        export TENANT_ANALYTICS_TIMEOUT=$value
        bad alpha 0-0 1 || return 1
    done
}
unknown_tenant() {
    run beta 0-0 1
    [[ $STATUS == 1 && ! -s $FX/stdout && ! -s $FX/docker.calls ]]
}
normal_page() {
    stream "$NORMAL"
    run alpha 0-0 2
    printf 'cuvara-analytics-read/1\nfirst_id 1-1\nlast_id 3-0\nentry 1-1 {"a":"q\\"b\\\\c"}\nentry 2-0 {"n":"café 🚀"}\nend\n' > "$FX/expected"
    [[ $STATUS == 0 ]] && golden && [[ $(grep -c '^exec ' "$FX/docker.calls") == 1 ]]
}
next_page() {
    stream "$NORMAL"
    run alpha 2-0 200
    printf 'cuvara-analytics-read/1\nfirst_id 1-1\nlast_id 3-0\nentry 3-0 {"k":1}\nend\n' > "$FX/expected"
    [[ $STATUS == 0 ]] && golden
}
caught_up() {
    stream "$NORMAL"
    run alpha 3-0 1
    printf 'cuvara-analytics-read/1\nfirst_id 1-1\nlast_id 3-0\nend\n' > "$FX/expected"
    [[ $STATUS == 0 ]] && golden
}
largest_after() {
    stream "$NORMAL"
    run alpha 18446744073709551615-18446744073709551615 200
    printf 'cuvara-analytics-read/1\nfirst_id 1-1\nlast_id 3-0\nend\n' > "$FX/expected"
    [[ $STATUS == 0 ]] && golden
}
empty_stream() {
    # No stream file: the key is missing, which is an empty stream.
    run alpha 0-0 200
    printf 'cuvara-analytics-read/1\nfirst_id -\nlast_id -\nend\n' > "$FX/expected"
    [[ $STATUS == 0 ]] && golden
}
trimmed_range() {
    # after is older than first_id: the stream trimmed unread entries.
    stream '[["10-0",["type","t","payload","{\"k\":10}"]],["11-5",["type","t","payload","{\"k\":11}"]]]'
    run alpha 2-0 5
    printf 'cuvara-analytics-read/1\nfirst_id 10-0\nlast_id 11-5\nentry 10-0 {"k":10}\nentry 11-5 {"k":11}\nend\n' > "$FX/expected"
    [[ $STATUS == 0 ]] && golden
}
# Stream of the given payload sizes (bytes of the whole payload JSON text).
sized_stream() {
    python3 - "$FX/stream.json" "$@" <<'PY'
import json
import sys
entries = []
for index, size in enumerate(sys.argv[2:], 1):
    payload = '{"p":"' + 'x' * (int(size) - 8) + '"}'
    entries.append(['%d-0' % index, ['payload', payload]])
with open(sys.argv[1], 'w', encoding='utf-8') as target:
    json.dump(entries, target)
PY
}
exact_cap() {
    # Header 49 + 'entry 1-0 ' 10 + newline 1 + 'end\n' 4 = 64 bytes besides the payload.
    sized_stream $((1048576 - 64)) || return 1
    run alpha 0-0 1
    [[ $STATUS == 0 && $(wc -c < "$FX/stdout") == 1048576 && $(tail -n 1 "$FX/stdout") == end ]]
}
single_over_cap() {
    sized_stream $((1048576 - 63)) || return 1
    run alpha 0-0 1
    failed_closed
}
page_cap() {
    sized_stream 400000 400000 400000 100 || return 1
    run alpha 0-0 200
    [[ $STATUS == 0 && $(wc -c < "$FX/stdout") -le 1048576 ]] || return 1
    python3 - "$FX/stdout" <<'PY'
import sys
lines = open(sys.argv[1], 'rb').read().split(b'\n')
assert lines[-1] == b'' and lines[-2] == b'end', 'no end line'
assert lines[:3] == [b'cuvara-analytics-read/1', b'first_id 1-0', b'last_id 4-0'], lines[:3]
ids = [line.split(b' ')[1] for line in lines[3:-2]]
assert ids == [b'1-0', b'2-0'], ids  # a prefix of the page, cut before the cap
PY
}
malformed_payloads() {
    local payload
    for payload in '["payload","not json leak-marker"]' \
        '["payload","{\"leak-marker\":1}\n{\"b\":2}"]' \
        '["payload","{\"leak-marker\":1}\r"]' \
        '["payload","[\"leak-marker\"]"]' \
        '["payload","\"leak-marker\""]' \
        '["payload","{\"leak-marker\":NaN}"]' \
        '["payload","{\"leak-marker\":\"a\tb\"}"]' \
        '["payload","{\"leak-marker\":1} trailing"]' \
        '["type","leak-marker"]' \
        '["payload","{\"a\":1}","payload","{\"leak-marker\":2}"]' \
        '["payload"]'; do
        stream '[["1-0",["payload","{\"k\":0}"]],["2-0",'"$payload"']]'
        run alpha 1-0 5
        if ! failed_closed; then printf 'malformed payload accepted: %s\n' "$payload" >&2; return 1; fi
    done
}
malformed_outside_page() {
    # An entry the page does not reach is not validated, so it cannot fail the read.
    stream '[["1-0",["payload","{\"k\":0}"]],["2-0",["payload","not json"]]]'
    run alpha 0-0 1
    printf 'cuvara-analytics-read/1\nfirst_id 1-0\nlast_id 2-0\nentry 1-0 {"k":0}\nend\n' > "$FX/expected"
    [[ $STATUS == 0 ]] && golden
}
raw_reply() {
    export EXEC_MODE=raw
    # The reply fixture is a printf format on purpose: it carries \n, \r and \377.
    # shellcheck disable=SC2059
    printf "$1" > "$FX/raw"
    run alpha "${2:-0-0}" 5
    if failed_closed; then return 0; fi
    printf 'malformed reply accepted: %s\n' "$1" >&2
    return 1
}
OK_ENTRY='[["1-0",["payload","{}"]]]'
malformed_replies() {
    # Captured redis-cli 7.4.12 --json error replies (exit status 0, not JSON).
    raw_reply '[]\nerror:"NOAUTH Authentication required."\n[]\n' || return 1
    raw_reply 'error:"WRONGTYPE Operation against a key holding the wrong kind of value"\nerror:"WRONGTYPE Operation against a key holding the wrong kind of value"\nerror:"WRONGTYPE Operation against a key holding the wrong kind of value"\n' || return 1
    # Captured: a stored payload byte that is not UTF-8 comes through raw.
    raw_reply "$OK_ENTRY"'\n[["2-0",["payload","{\\"x\\":\\"\377\\"}"]]]\n[["2-0",["payload","{}"]]]\n' || return 1
    raw_reply '[]\n[]\n' || return 1
    raw_reply '[]\n[]\n[]\n[]\n' || return 1
    raw_reply '[]\n[]\n[]' || return 1
    raw_reply '[]\r\n[]\r\n[]\r\n' || return 1
    raw_reply '' || return 1
    raw_reply "$OK_ENTRY"'\n[["abc",["payload","{}"]]]\n'"$OK_ENTRY"'\n' || return 1
    raw_reply "$OK_ENTRY"'\n[["1-0",["payload","{}"]]]\n'"$OK_ENTRY"'\n' 1-0 || return 1
    raw_reply "$OK_ENTRY"'\n[["3-0",["payload","{}"]],["2-0",["payload","{}"]]]\n[["3-0",["payload","{}"]]]\n' || return 1
    raw_reply "$OK_ENTRY"'\n[["2-0",["payload","{}"]]]\n'"$OK_ENTRY"'\n' || return 1
    raw_reply '[]\n[["1-0",["payload","{}"]]]\n'"$OK_ENTRY"'\n' || return 1
    raw_reply "$OK_ENTRY"'\n[["1-0",{"payload":"{}"}]]\n'"$OK_ENTRY"'\n' || return 1
    raw_reply "$OK_ENTRY"'\n{"1-0":["payload","{}"]}\n'"$OK_ENTRY"'\n' || return 1
    raw_reply '[["1-0",["payload","{}"]],["2-0",["payload","{}"]]]\n[]\n'"$OK_ENTRY"'\n' || return 1
    raw_reply "$OK_ENTRY"'\n[["1-0",["payload",1]]]\n'"$OK_ENTRY"'\n' || return 1
    raw_reply "$OK_ENTRY"'\n[["1-0",["payload","{}"]]]\nNaN\n' || return 1
}
exec_failure() {
    export EXEC_MODE=fail
    stream "$NORMAL"
    run alpha 0-0 1
    failed_closed
}
timeout_failure() {
    export EXEC_MODE=sleep TENANT_ANALYTICS_TIMEOUT=1
    stream "$NORMAL"
    local start=$SECONDS
    run alpha 0-0 1
    failed_closed && ((SECONDS - start < 6)) && grep -q 'timed out' "$FX/stderr"
}
argv_safety() {
    stream "$NORMAL"
    run alpha 2-0 7
    [[ $STATUS == 0 ]] || return 1
    # No secret anywhere on the docker argv, no environment or TTY option on exec.
    ! grep -q 'fixture-redis-private' "$FX/docker.calls" "$FX/exec.script" || return 1
    [[ $(grep -c '^exec ' "$FX/docker.calls") == 1 ]] || return 1
    grep -q '^exec aaaaaaaaaaaa sh -c ' "$FX/docker.calls" || return 1
    # after and count are positional parameters, not script text.
    [[ $(cat "$FX/exec.args") == $'2-0\n7' ]] || return 1
    ! grep -qF -e '2-0' -e 'COUNT 7' "$FX/exec.script" || return 1
    # Exactly the three read commands, in order, and nothing that changes stream state.
    # The expected script text is literal: $1, $2 and $(...) must not expand here.
    # shellcheck disable=SC2016
    [[ $(grep -o 'redis-cli.*' "$FX/exec.script") == "$(printf '%s\n' \
        'redis-cli --no-auth-warning --json XRANGE events:analytics - + COUNT 1' \
        'redis-cli --no-auth-warning --json XRANGE events:analytics "($1" + COUNT "$2"' \
        'redis-cli --no-auth-warning --json XREVRANGE events:analytics + - COUNT 1')" ]] || return 1
    ! grep -qiE 'XADD|XDEL|XTRIM|XGROUP|XREADGROUP|XACK|XCLAIM|XAUTOCLAIM|XSETID|UNLINK|FLUSH|EXPIRE|RENAME' "$FX/exec.script" "$FX/docker.calls" || return 1
    # Case-sensitive: the script's own 'set -eu' is shell, not the Redis SET command.
    ! grep -qE '\b(DEL|SET|CONFIG|EVAL|EVALSHA|FCALL|MULTI)\b' "$FX/exec.script" || return 1
    # shellcheck disable=SC2016
    grep -q 'REDISCLI_AUTH=$(cat /run/tenant-secrets/REDIS_PASSWORD)' "$FX/exec.script"
}
no_state_writes() {
    stream "$NORMAL"
    local before after
    before=$(find "$FX/state" -printf '%P %s %T@\n' | sort)
    run alpha 0-0 2
    after=$(find "$FX/state" -printf '%P %s %T@\n' | sort)
    [[ $STATUS == 0 && $before == "$after" && ! -e $FX/state/.lock ]]
}
no_redis() {
    export PS_MODE=none
    run alpha 0-0 1
    failed_closed && ! grep -q '^exec ' "$FX/docker.calls"
}
two_redis() {
    export PS_MODE=two
    run alpha 0-0 1
    failed_closed && ! grep -q '^exec ' "$FX/docker.calls"
}
foreign_redis() {
    export PS_MODE=foreign
    run alpha 0-0 1
    failed_closed && ! grep -q '^exec ' "$FX/docker.calls"
}
bad_container_id() {
    export PS_MODE=bad
    run alpha 0-0 1
    failed_closed && ! grep -qE '^(inspect|exec) ' "$FX/docker.calls"
}
stopped_redis() {
    export RUNNING=false
    run alpha 0-0 1
    failed_closed && ! grep -q '^exec ' "$FX/docker.calls"
}
usage_lists_verb() {
    STATUS=0
    bash "$DEPLOY/tenant/tenant.sh" > "$FX/stdout" 2> "$FX/stderr" || STATUS=$?
    [[ $STATUS == 2 ]] && grep -qF 'tenant.sh read-analytics-events <id> <after> <count>' "$FX/stderr"
}
model_matches_redis_cli() {
    # Bytes captured from redis:7.4-alpine (redis-cli 7.4.12, --json) in a throwaway
    # container; the shim's model must print the same bytes for the same data.
    python3 - "$FX" <<'PY'
import sys
sys.path.insert(0, sys.argv[1])
from redis_model import encode
captures = [
    # Missing key and empty range.
    ([], b'[]\n'),
    # A quote, a backslash, non-ASCII, and an escaped line break in payloads.
    ([['1-1', ['type', 't', 'payload', '{"a":"q\\"b\\\\c"}']],
      ['2-0', ['type', 't', 'payload', '{"n":"café \U0001f680"}']],
      ['3-0', ['payload', '{"a":1}\n{"b":2}']]],
     b'[["1-1",["type","t","payload","{\\"a\\":\\"q\\\\\\"b\\\\\\\\c\\"}"]],'
     b'["2-0",["type","t","payload","{\\"n\\":\\"caf\xc3\xa9 \xf0\x9f\x9a\x80\\"}"]],'
     b'["3-0",["payload","{\\"a\\":1}\\n{\\"b\\":2}"]]]\n'),
    # Control characters: \u0001, \t and \r escaped, DEL (0x7f) raw.
    ([['1-0', ['payload', '{"c":"\x01\t\r\x7f"}']]],
     b'[["1-0",["payload","{\\"c\\":\\"\\u0001\\t\\r\x7f\\"}"]]]\n'),
]
for data, raw in captures:
    assert encode(data) == raw, (encode(data), raw)
PY
}

cases=0 failures=0
for test in arguments bad_timeout unknown_tenant normal_page next_page caught_up largest_after empty_stream trimmed_range exact_cap single_over_cap page_cap malformed_payloads malformed_outside_page malformed_replies exec_failure timeout_failure argv_safety no_state_writes no_redis two_redis foreign_redis bad_container_id stopped_redis usage_lists_verb model_matches_redis_cli; do
    : > "$FX/docker.calls"
    rm -f -- "$FX/stream.json" "$FX/raw" "$FX/exec.script" "$FX/exec.args" "$FX/expected"
    unset EXEC_MODE PS_MODE RUNNING TENANT_ANALYTICS_TIMEOUT
    cases=$((cases+1))
    if "$test"; then printf 'ok %d - %s\n' "$cases" "$test"
    else printf 'not ok %d - %s\n' "$cases" "$test"; failures=$((failures+1)); fi
done
if ((failures == 0 && cases > 0)); then printf 'RESULT=PASS cases=%d\n' "$cases"; exit 0; fi
printf 'RESULT=FAIL cases=%d failures=%d\n' "$cases" "$failures"
exit 1
