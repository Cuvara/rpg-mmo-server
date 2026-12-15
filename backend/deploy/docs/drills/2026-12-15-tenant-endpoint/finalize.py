#!/usr/bin/env python3
"""Inspect residual resources and finish only this drill's cleanup."""
import json
from pathlib import Path
import shutil
import subprocess
import sys

root = Path('/home/ubuntu/tep1215-drill')
assert root.resolve() == root and not root.is_symlink()
before = json.loads((root / 'before.json').read_text())


def snapshot():
    resources = {}
    for kind in ('volume', 'network'):
        resources[kind] = sorted(subprocess.check_output(['docker', kind, 'ls', '-q'], text=True).split())
    ids = subprocess.check_output(['docker', 'ps', '-aq'], text=True).split()
    rows = []
    for cid in ids:
        d = json.loads(subprocess.check_output(['docker', 'inspect', cid], text=True))[0]
        rows.append(dict(id=d['Id'], name=d['Name'], image=d['Image'], status=d['State']['Status'],
                         started=d['State']['StartedAt'], restarts=d['RestartCount'],
                         project=d['Config'].get('Labels', {}).get('com.docker.compose.project')))
    resources['containers'] = sorted(rows, key=lambda r: r['id'])
    return resources


after = snapshot()
diff = {k: {'added': sorted(set(after[k]) - set(before[k])),
            'removed': sorted(set(before[k]) - set(after[k]))} for k in ('volume', 'network')}
print(json.dumps({'baseline_containers': len(before['containers']),
                  'containers_equal': before['containers'] == after['containers'], 'diff': diff}))
for volume in diff['volume']['added']:
    print(subprocess.check_output(['docker', 'volume', 'inspect', volume], text=True))
if sys.argv[1] == 'anonymous':
    assert before['containers'] == after['containers']
    assert not diff['volume']['removed'] and not diff['network']['added'] and not diff['network']['removed']
    assert len(diff['volume']['added']) == 2
    for volume in diff['volume']['added']:
        data = json.loads(subprocess.check_output(['docker', 'volume', 'inspect', volume], text=True))[0]
        assert data['Labels'] == {'com.docker.volume.anonymous': ''}
        assert '2026-12-15T02:10:00' <= data['CreatedAt'] <= '2026-12-15T02:10:59Z'
        assert not subprocess.check_output(['docker', 'ps', '-aq', '--filter', 'volume=' + volume], text=True).strip()
        subprocess.run(['docker', 'volume', 'rm', volume], check=True)
    after = snapshot()
    print(json.dumps({'anonymous_volumes_removed': 2, 'exact_baseline_equality': before == after}))
    assert before == after
if sys.argv[1] == 'purge':
    # No baseline resource can be removed; a mismatch must be inspected first.
    assert before == after
    assert not subprocess.check_output(['docker', 'ps', '-aq', '--filter',
        'label=com.docker.compose.project=rpg-t-tep1215'], text=True).strip()
    assert subprocess.run(['docker', 'image', 'inspect', 'rpg-mmo/gameserver-dotnet:tep1215-drill'],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0
    shutil.rmtree(root)
    print(json.dumps({'directory_removed': not root.exists(), 'existing_stacks_equal': True,
                      'baseline_containers': len(before['containers']),
                      'baseline_volumes': len(before['volume']), 'baseline_networks': len(before['network'])}))
