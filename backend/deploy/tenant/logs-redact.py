#!/usr/bin/env python3
"""Read-only Docker log adapter; Python stdlib only.

Env literals are never evaluated. Literal env redaction masks (a) values of
at least 4 characters whose key names a secret (PASS/PASSWORD/PASSWD, SECRET, KEY,
TOKEN, PRIVATE, CREDENTIAL, DSN), (b) values that are URLs with credentials
(scheme://user[:pass]@host), and (c) any other value of at least 16 characters.
Short non-secret values (log levels, host/database/user names, map ids, ports,
booleans) are kept so logs stay readable. Pattern redaction (Bearer/Authorization,
JWT, join tokens, key=value secrets, postgres URLs) always applies.
Since tenant secrets are age encrypted at rest (docs/TENANTS.md, "Secrets at
rest"), the env file no longer holds them. When tenant.sh logs can decrypt the
store it passes the plaintext through an inherited pipe whose descriptor number is
in TENANT_LOGS_SECRETS_FD (never argv, never a file); every value of at least 4
characters, and the password inside a credentialed URL value, is then masked
literally. The result reports secret_store: 'applied', 'unavailable' (a store
exists but could not be read, so only env file and pattern redaction ran) or
'none' (no encrypted store, a plaintext tenant). The values stay in memory.
byte_count is the UTF-8 size of the selected text records, including timestamp,
service, spaces and newline; JSON framing is excluded. Caps keep newest whole
records, never partial records. redacted_count counts replacements in all read
records, including records discarded by caps. Text metadata goes to stderr.
Docker is called without --tail: docker applies --tail before --since/--until,
so a window in the past would lose its lines. Every record in the window is
streamed and filtered here; a bounded heap keeps only the newest max_lines
records and max_bytes bytes, so memory stays bounded. After redaction, payloads
over 16384 UTF-8 bytes keep a valid UTF-8 prefix and append ' [TRUNCATED]'.
lines_truncated counts shortened records, including records discarded by caps.
"""

import argparse
import datetime as dt
import heapq
import json
import os
import queue
import re
import subprocess
import sys
import threading
import urllib.parse

SERVICES = ('gameserver', 'gateway', 'nakama', 'redis', 'postgres',
            'postgres-game', 'postgres-game-roles')
MASK = '[REDACTED]'
UTC = dt.timezone.utc
MAX_RECORD_BYTES = 16384


class Refusal(Exception):
    pass


class Parser(argparse.ArgumentParser):
    def error(self, message):
        # argparse's default error includes rejected input, possibly credentials.
        raise Refusal('Invalid logs arguments; see --help')


def timestamp(value):
    if re.fullmatch(r'[0-9]+(?:\.[0-9]+)?', value):
        return dt.datetime.fromtimestamp(float(value), UTC)
    match = re.fullmatch(r'(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)', value)
    if not match:
        raise ValueError('Invalid timestamp')
    base, fraction, zone = match.groups()
    # Python < 3.11 fromisoformat accepts only 3 or 6 fraction digits and no 'Z';
    # Docker emits 9 (RFC3339Nano). Nanosecond ordering is kept by the caller.
    if fraction:
        base += '.' + fraction[:6].ljust(6, '0')
    return dt.datetime.fromisoformat(base + ('+00:00' if zone == 'Z' else zone)).astimezone(UTC)


def bounded(value, maximum):
    if not re.fullmatch(r'[0-9]{1,8}', value) or not 1 <= int(value) <= maximum:
        raise Refusal('Log cap must be a positive integer within the hard maximum')
    return int(value)


def env_values(path):
    values = set()
    with open(path, encoding='utf-8') as source:
        for raw in source:
            raw = raw.strip()
            if raw.startswith('export '):
                raw = raw[7:].lstrip()
            if not raw or raw.startswith('#') or '=' not in raw:
                continue
            key, value = raw.split('=', 1)
            value = value.strip()
            if value[:1] in ('"', "'") and value.endswith(value[0]):
                value = value[1:-1]
            else:
                value = re.split(r'\s+#', value, maxsplit=1)[0].rstrip()
            secret = re.search(r'pass|secret|key|token|private|credential|dsn', key, re.I)
            credentialed_url = re.search(r'://[^/\s]*@', value)
            if value and ((len(value) >= 4 and (secret or credentialed_url)) or len(value) >= 16):
                values.add(value)
    return sorted(values, key=lambda value: (-len(value), value))


def store_values(fd):
    # Read KEY=VALUE records of the decrypted secret store from an inherited pipe.
    # Every value in the store is a secret by definition, so no key heuristic runs.
    values = set()
    try:
        with os.fdopen(fd, encoding='utf-8', errors='replace') as source:
            for raw in source:
                key, separator, value = raw.rstrip('\r\n').partition('=')
                if not separator or not re.fullmatch(r'[A-Z0-9_]+', key):
                    continue
                if len(value) >= 4:
                    values.add(value)
                # A connection URL embeds its password; mask that on its own too,
                # so a log line that prints the password alone is also caught.
                try:
                    password = urllib.parse.urlsplit(value).password
                except ValueError:
                    password = None
                if password and len(password) >= 4:
                    values.add(urllib.parse.unquote(password))
                    values.add(password)
    except (OSError, ValueError):
        return set()
    return values


def redactor(values):
    # Match known literals and token classes together so replacements cannot
    # destroy the context needed to recognize another sensitive value.
    patterns = [re.escape(value) for value in values]
    patterns += [
        r'(?i:authorization["\']?\s*[:=]\s*)[^\r\n]+',
        r'(?i:bearer\s+)[A-Za-z0-9._~+/=-]+',
        r'eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+',
        r'(?i:postgres(?:ql)?://)[^\s/]+@[^\s"\'<>]+',
        r'''(?i:(?:[A-Za-z0-9_]*?(?:password|secret|token|key)|join[-_ ]?token)["']?\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s,;}\]]+)''',
        r'(?i:join[-_ ]?token\s+)[A-Za-z0-9._~+/=-]+',
    ]
    regex = re.compile('|'.join(patterns))
    return lambda line: regex.subn(MASK, line)


def docker(*args):
    result = subprocess.run(['docker', *args], stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, check=False)
    if result.returncode:
        raise RuntimeError('Docker read failed')
    return result.stdout.decode('utf-8', errors='replace')


def records(container, since, until):
    # Drain both pipes concurrently; no raw logs touch disk and the queue has a
    # fixed bound. Docker errors are suppressed on failure, never echoed raw.
    process = subprocess.Popen(['docker', 'logs', '--timestamps', '--since', since,
                                '--until', until, container],
                               stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    pending = queue.Queue(maxsize=64)

    def drain(pipe, stream):
        try:
            for line in iter(pipe.readline, b''):
                pending.put((stream, line.decode('utf-8', errors='replace').rstrip('\r\n')))
        finally:
            pipe.close()
            pending.put(None)

    threads = [threading.Thread(target=drain, args=(process.stdout, 'stdout')),
               threading.Thread(target=drain, args=(process.stderr, 'stderr'))]
    for thread in threads:
        thread.start()
    finished = 0
    while finished < 2:
        item = pending.get()
        if item is None:
            finished += 1
        else:
            yield item
    for thread in threads:
        thread.join()
    if process.wait():
        raise RuntimeError('Docker log read failed')


def main():
    parser = Parser(description=__doc__)
    parser.add_argument('tenant')
    parser.add_argument('env_file')
    parser.add_argument('--since', required=True)
    parser.add_argument('--until')
    parser.add_argument('--service', choices=SERVICES)
    parser.add_argument('--max-lines', default='1000')
    parser.add_argument('--max-bytes', default='1048576')
    parser.add_argument('--json', action='store_true')
    args = parser.parse_args()
    max_lines = bounded(args.max_lines, 5000)
    max_bytes = bounded(args.max_bytes, 4194304)
    try:
        since = timestamp(args.since)
        until = timestamp(args.until) if args.until else dt.datetime.now(UTC)
    except (ValueError, OverflowError, OSError):
        raise Refusal('Expected an RFC3339 or Unix timestamp') from None
    if not dt.timedelta(0) < until - since <= dt.timedelta(hours=24):
        raise Refusal('Log window must be positive and at most 24 hours')
    since_arg, until_arg = since.isoformat(), until.isoformat()
    literals = set(env_values(args.env_file))
    secret_store = 'none'
    fd = os.environ.get('TENANT_LOGS_SECRETS_FD', '')
    if re.fullmatch(r'[3-9]', fd):
        stored = store_values(int(fd))
        secret_store = 'applied' if stored else 'unavailable'
        literals |= stored
        if not stored:
            print('tenant logs: encrypted secret store not applied; env file and pattern '
                  'redaction only', file=sys.stderr)
    redact = redactor(sorted(literals, key=lambda value: (-len(value), value)))
    filters = ['--filter', 'label=com.docker.compose.project=rpg-t-' + args.tenant,
               '--filter', 'label=cuvara.tenant.id=' + args.tenant]
    if args.service:
        filters += ['--filter', 'label=cuvara.tenant.service=' + args.service]
    containers = docker('ps', '-a', *filters, '--format', '{{.ID}}').splitlines()
    heap, services = [], set()
    total_bytes = sequence = redacted_count = lines_truncated = 0
    truncated = False
    for container in containers:
        if not re.fullmatch(r'[a-f0-9]{12,64}', container):
            raise RuntimeError('Malformed Docker container identifier')
        info = json.loads(docker('inspect', container))
        labels = info[0]['Config']['Labels'] or {}
        service = labels.get('cuvara.tenant.service')
        # Defense in depth: never read logs from mismatched or unlabelled IDs.
        if (labels.get('com.docker.compose.project') != 'rpg-t-' + args.tenant
                or labels.get('cuvara.tenant.id') != args.tenant
                or service not in SERVICES or (args.service and service != args.service)):
            raise RuntimeError('Container ownership or service label mismatch')
        services.add(service)
        for stream, raw in records(container, since_arg, until_arg):
            time, separator, line = raw.partition(' ')
            try:
                moment = timestamp(time)
            except (ValueError, OverflowError, OSError):
                # Untimestamped Docker diagnostics cannot be safely attributed.
                continue
            if not separator or not since <= moment <= until:
                continue
            line, count = redact(line)
            redacted_count += count
            encoded = line.encode('utf-8')
            if len(encoded) > MAX_RECORD_BYTES:
                # Cut only after complete redaction, then discard any incomplete
                # trailing UTF-8 character rather than emitting replacement bytes.
                line = encoded[:MAX_RECORD_BYTES].decode('utf-8', errors='ignore') + ' [TRUNCATED]'
                lines_truncated += 1
                truncated = True
            record = dict(time=time, service=service, stream=stream, line=line)
            size = len(f'{time} {service} {line}\n'.encode('utf-8'))
            sequence += 1
            # datetime stores microseconds; Docker timestamps carry nanoseconds.
            fraction = re.search(r'\.(\d+)', time)
            nanos = fraction.group(1).ljust(9, '0') if fraction else '000000000'
            heapq.heappush(heap, ((moment, nanos), sequence, size, record))
            total_bytes += size
            while len(heap) > max_lines or total_bytes > max_bytes:
                total_bytes -= heapq.heappop(heap)[2]
                truncated = True
    lines = [item[3] for item in sorted(heap)]
    result = dict(tenant=args.tenant, since=since_arg, until=until_arg,
                  services=sorted(services), lines=lines, line_count=len(lines),
                  byte_count=total_bytes, truncated=truncated,
                  redacted_count=redacted_count, lines_truncated=lines_truncated,
                  secret_store=secret_store)
    if args.json:
        print(json.dumps(result, ensure_ascii=False))
    else:
        for record in lines:
            print(f'{record["time"]} {record["service"]} {record["line"]}')
        del result['lines']
        print(json.dumps(result, ensure_ascii=False), file=sys.stderr)


if __name__ == '__main__':
    try:
        main()
    except Refusal as error:
        print('tenant logs: ' + str(error), file=sys.stderr)
        sys.exit(2)
    except (OSError, RuntimeError, ValueError, KeyError, IndexError, TypeError):
        print('tenant logs: cannot safely read tenant logs', file=sys.stderr)
        sys.exit(1)
