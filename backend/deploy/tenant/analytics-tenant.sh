#!/usr/bin/env bash
# Read-only host adapter for the analytics export (ADR 0004 section 2, read path).
# No locks, temporary files, compose or state writes; the control plane polls it.
#
#   tenant.sh read-analytics-events <tenant-id> <after> <count>
#
# Arguments, exactly three and nothing else (no option, not even --help):
#   tenant-id  a registered tenant (same validation as every tenant verb)
#   after      a stream id ^[0-9]{1,20}-[0-9]{1,20}$, each part at most 2^64-1;
#              0-0 for the first read; leading zeros are accepted (Redis parses
#              the decimal value)
#   count      1..200, ^[1-9][0-9]{0,2}$; a leading zero ("01") is rejected
# Anything else prints the usage line to stderr and exits 2 with empty stdout.
#
# OUTPUT FORMAT (normative; the control plane's delivery parser reads it):
#   stdout lines 'cuvara-analytics-read/1', then 'first_id <stream id or ->',
#   'last_id <stream id or ->' (oldest and newest id in the stream, '-' when
#   empty), then zero or more 'entry <stream id> <payload>' lines where <payload>
#   is the entry's compact single-line JSON payload field, then 'end'; at most
#   1 MiB (1048576 bytes) in total; exit 0 only when the 'end' line was written;
#   anything else is 'no data'.
#
# Implementation rules:
# - Reads run in the stack's single running Redis container (labels
#   com.docker.compose.project, cuvara.tenant.id, cuvara.tenant.service=redis,
#   verified again by docker inspect), through ONE `docker exec` with no TTY whose
#   argv holds no secret: inside the container the password is read from the
#   runtime secret file /run/tenant-secrets/REDIS_PASSWORD into REDISCLI_AUTH
#   (as the compose.runtime-secrets.yml healthcheck does), and after/count are
#   positional parameters of `sh -c`, never part of the script text.
# - Commands, in this order: XRANGE events:analytics - + COUNT 1 (first id),
#   XRANGE events:analytics (<after> + COUNT <count> (the page), XREVRANGE
#   events:analytics + - COUNT 1 (last id, read last so every page id <= last_id).
#   No consumer group and no command that changes stream state. A missing key is
#   an empty stream.
# - redis-cli --json prints each reply on one line (verified against
#   redis:7.4-alpine, redis-cli 7.4.12): '[]' for an empty reply or a missing
#   key, strings JSON-escaped with raw UTF-8 bytes, and an error reply as
#   'error:"..."' with exit status 0, which is not JSON and so fails closed here.
# - Every page entry needs exactly one 'payload' field whose value is valid UTF-8,
#   parses as a JSON object and holds no CR or LF; it is written verbatim, never
#   re-serialized. Any malformed reply or entry fails closed: stdout stays empty,
#   a one-line reason (never a payload or secret) goes to stderr, exit 1.
# - If the next entry would take the output past 1048576 bytes (counting the
#   final 'end' line), the page stops before it and 'end' is written; the caller
#   continues from the last printed id. If not even the first page entry fits,
#   the read fails (exit 1).
# - Each docker call runs under `timeout`, all of them within one deadline of
#   TENANT_ANALYTICS_TIMEOUT seconds (integer 1..60, default 10); a timeout is a
#   failure.
set -euo pipefail
set +x
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

usage() {
    printf 'Usage: tenant.sh read-analytics-events <id> <after> <count>\n' >&2
    exit 2
}

# Largest stream id part (2^64-1); a 20 digit part above it is not a stream id.
U64_MAX=18446744073709551615
part_ok() {
    local LC_ALL=C
    ((${#1} < 20)) && return 0
    # Both strings are 20 digits here, so the string order is the numeric order
    # (an integer test would overflow bash's signed 64-bit arithmetic).
    # shellcheck disable=SC2071
    [[ ! $1 > $U64_MAX ]]
}

if [[ $# -ne 3 ]]; then usage; fi
for arg in "$@"; do
    if [[ -z $arg || $arg == -* ]]; then usage; fi
done
AFTER=$2
COUNT=$3
if [[ ! $AFTER =~ ^([0-9]{1,20})-([0-9]{1,20})$ ]]; then usage; fi
if ! part_ok "${BASH_REMATCH[1]}" || ! part_ok "${BASH_REMATCH[2]}"; then usage; fi
if [[ ! $COUNT =~ ^[1-9][0-9]{0,2}$ ]] || ((COUNT > 200)); then usage; fi
TIMEOUT=${TENANT_ANALYTICS_TIMEOUT:-10}
if [[ ! $TIMEOUT =~ ^[1-9][0-9]?$ ]] || ((TIMEOUT > 60)); then
    printf 'tenant analytics: TENANT_ANALYTICS_TIMEOUT must be an integer from 1 to 60\n' >&2
    exit 2
fi

# shellcheck source=lib.sh
source "$HERE/lib.sh"
tenant_setup "$1"
require_row
command -v python3 >/dev/null || tenant_fail 'Python 3 is required for tenant analytics reads'
command -v timeout >/dev/null || tenant_fail 'timeout (coreutils) is required for tenant analytics reads'

# Do not exec: retain tenant_setup cleanup/signal handling (no files are created).
python3 -I - "$TENANT_ID" "$AFTER" "$COUNT" "$TIMEOUT" <<'PY'
import json
import math
import re
import subprocess
import sys
import time

TENANT, AFTER, COUNT, LIMIT = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
PROJECT = 'rpg-t-' + TENANT
CAP = 1048576
STREAM_ID = re.compile(r'[0-9]+-[0-9]+')
CONTAINER_ID = re.compile(r'[a-f0-9]{12,64}')
# Constant script text: after and count arrive as $1 and $2, never interpolated.
SCRIPT = (
    'set -eu\n'
    'REDISCLI_AUTH=$(cat /run/tenant-secrets/REDIS_PASSWORD)\n'
    'export REDISCLI_AUTH\n'
    'redis-cli --no-auth-warning --json XRANGE events:analytics - + COUNT 1\n'
    'redis-cli --no-auth-warning --json XRANGE events:analytics "($1" + COUNT "$2"\n'
    'redis-cli --no-auth-warning --json XREVRANGE events:analytics + - COUNT 1\n'
)
DEADLINE = time.monotonic() + LIMIT


class Failure(Exception):
    pass


def docker(*args):
    remaining = DEADLINE - time.monotonic()
    if remaining <= 0:
        raise Failure('read timed out')
    seconds = max(1, math.ceil(remaining))
    try:
        result = subprocess.run(
            ['timeout', '--kill-after=2', str(seconds), 'docker', *args],
            stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
            timeout=seconds + 5, check=False)
    except subprocess.TimeoutExpired:
        raise Failure('read timed out')
    except OSError:
        raise Failure('cannot run docker')
    if result.returncode in (124, 137):
        raise Failure('read timed out')
    if result.returncode:
        raise Failure('docker read failed')
    return result.stdout


def redis_container():
    listed = docker('ps',
                    '--filter', 'label=com.docker.compose.project=' + PROJECT,
                    '--filter', 'label=cuvara.tenant.id=' + TENANT,
                    '--filter', 'label=cuvara.tenant.service=redis',
                    '--format', '{{.ID}}')
    try:
        ids = listed.decode('ascii').split()
    except UnicodeDecodeError:
        raise Failure('malformed docker container list')
    if len(ids) != 1:
        raise Failure('expected exactly one running redis container, found %d' % len(ids))
    container = ids[0]
    if not CONTAINER_ID.fullmatch(container):
        raise Failure('malformed docker container identifier')
    try:
        info = json.loads(docker('inspect', '--type', 'container', container))
        labels = info[0]['Config']['Labels'] or {}
        running = info[0]['State']['Running']
    except (ValueError, LookupError, TypeError):
        raise Failure('malformed docker inspect output')
    # Defense in depth: never read from a mismatched, unlabelled or stopped container.
    if (labels.get('com.docker.compose.project') != PROJECT
            or labels.get('cuvara.tenant.id') != TENANT
            or labels.get('cuvara.tenant.service') != 'redis'
            or running is not True):
        raise Failure('redis container ownership, service label or state mismatch')
    return container


def reject_constant(name):
    raise ValueError('non-JSON constant')


def stream_id(value):
    if not isinstance(value, str) or not STREAM_ID.fullmatch(value):
        raise Failure('malformed stream id in redis reply')
    milliseconds, sequence = value.split('-')
    return int(milliseconds), int(sequence)


def entries(reply, limit):
    """Validate one XRANGE/XREVRANGE reply; return [(id, fields)]."""
    if not isinstance(reply, list) or len(reply) > limit:
        raise Failure('malformed redis reply')
    result = []
    for entry in reply:
        if not isinstance(entry, list) or len(entry) != 2:
            raise Failure('malformed stream entry in redis reply')
        identifier, fields = entry
        stream_id(identifier)
        if (not isinstance(fields, list) or len(fields) % 2
                or not all(isinstance(item, str) for item in fields)):
            raise Failure('malformed stream entry fields in redis reply')
        result.append((identifier, fields))
    return result


def payload_bytes(fields):
    values = [fields[i + 1] for i in range(0, len(fields), 2) if fields[i] == 'payload']
    if len(values) != 1:
        raise Failure('stream entry must have exactly one payload field')
    payload = values[0]
    if '\r' in payload or '\n' in payload:
        raise Failure('stream entry payload contains a line break')
    try:
        data = payload.encode('utf-8')
        document = json.loads(payload, parse_constant=reject_constant)
    except (UnicodeEncodeError, ValueError, RecursionError):
        raise Failure('stream entry payload is not a JSON object')
    if not isinstance(document, dict):
        raise Failure('stream entry payload is not a JSON object')
    return data


def main():
    container = redis_container()
    raw = docker('exec', container, 'sh', '-c', SCRIPT, 'sh', AFTER, str(COUNT))
    try:
        text = raw.decode('utf-8')
    except UnicodeDecodeError:
        raise Failure('redis reply is not valid UTF-8')
    lines = text.split('\n')
    if len(lines) != 4 or lines[3] != '' or any('\r' in line for line in lines):
        raise Failure('redis reply does not have exactly three lines')
    try:
        replies = [json.loads(line, parse_constant=reject_constant) for line in lines[:3]]
    except (ValueError, RecursionError):
        raise Failure('redis reply is not JSON (error reply or unexpected output)')
    first = entries(replies[0], 1)
    page = entries(replies[1], COUNT)
    last = entries(replies[2], 1)
    after = stream_id(AFTER)
    previous = after
    for identifier, _ in page:
        current = stream_id(identifier)
        if current <= previous:
            raise Failure('page ids are not ascending after the requested id')
        previous = current
    if page:
        # first is read before the page and last after it.
        if not first or not last:
            raise Failure('stream changed during the read')
        if stream_id(page[0][0]) < stream_id(first[0][0]) or previous > stream_id(last[0][0]):
            raise Failure('page ids lie outside first_id..last_id')
    first_id = first[0][0] if first else '-'
    last_id = last[0][0] if last else '-'
    out = bytearray(b'cuvara-analytics-read/1\n')
    out += ('first_id %s\nlast_id %s\n' % (first_id, last_id)).encode('ascii')
    end = b'end\n'
    written = 0
    for identifier, fields in page:
        line = b'entry ' + identifier.encode('ascii') + b' ' + payload_bytes(fields) + b'\n'
        if len(out) + len(line) + len(end) > CAP:
            if written == 0:
                raise Failure('first page entry does not fit in 1 MiB')
            break
        out += line
        written += 1
    out += end
    sys.stdout.buffer.write(bytes(out))
    sys.stdout.buffer.flush()


try:
    main()
except Failure as error:
    print('tenant analytics: %s' % error, file=sys.stderr)
    sys.exit(1)
except Exception:
    # Never echo an exception text: it could carry reply content.
    print('tenant analytics: unexpected read failure', file=sys.stderr)
    sys.exit(1)
PY
