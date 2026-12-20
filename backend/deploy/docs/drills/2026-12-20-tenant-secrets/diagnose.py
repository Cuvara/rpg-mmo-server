#!/usr/bin/env python3
"""Read-only counts after the drill assertion; never print values."""
import json
import sys
from pathlib import Path
import tempfile

sys.path.insert(0, '/home/ubuntu/tsec-drill-20261220')
import run as drill

payload = drill.must(['age', '-d', '-i', drill.IDENTITY], input=(drill.ROOT / 'audit-values.age').read_bytes())
values = list(json.loads(payload))
ids = drill.must(['docker', 'ps', '-aq', '--filter', 'label=com.docker.compose.project=' + drill.PROJECT]).decode().split()
rows = []
for obj in json.loads(drill.must(['docker', 'inspect', *ids])):
    path = Path('/var/lib/docker/containers') / obj['Id'] / 'config.v2.json'
    result = drill.raw(['sudo', '-n', 'cat', path])
    env = '\n'.join(obj['Config'].get('Env') or [])
    rows.append({'name': obj['Name'], 'file_read_exit': result.returncode,
                 'inspect_value_matches': sum(value in env for value in values),
                 'disk_value_matches': sum(value.encode() in result.stdout for value in values)})
key = drill.RUNTIME / drill.TENANT / 'tls/tls.key'
info = key.stat()
diagnostic = {'docker': rows, 'patterns': len(values), 'runtime': {
    'mode': oct(info.st_mode & 0o777), 'uid': info.st_uid,
    'filesystem': drill.must(['stat', '-f', '-c', '%T', key]).decode().strip()}}
with tempfile.TemporaryDirectory(prefix='tsec1220-diagnostic-', dir='/dev/shm') as temp:
    directory = Path(temp)
    patterns, control = directory / 'patterns', directory / '.positive-control'
    patterns.write_text('\n'.join(values) + '\n')
    control.write_text(values[0] + '\n')
    result = drill.raw(['sudo', '-n', 'grep', '-r', '-a', '-F', '-l', '--devices=skip', '-f', patterns, '--', control])
    diagnostic['control'] = {'exit': result.returncode, 'paths': result.stdout.decode().splitlines(),
                             'stderr': result.stderr.decode()}
    for row, cid in zip(rows, ids):
        result = drill.raw(['sudo', '-n', 'grep', '-a', '-F', '-q', '-f', patterns, '--',
                            Path('/var/lib/docker/containers') / cid / 'config.v2.json'])
        row['grep_exit'] = result.returncode
        row['grep_stderr'] = result.stderr.decode()
print(json.dumps(diagnostic, indent=2))
(drill.LOGS / 'assertion-diagnostic.json').write_text(json.dumps(diagnostic, indent=2) + '\n')
