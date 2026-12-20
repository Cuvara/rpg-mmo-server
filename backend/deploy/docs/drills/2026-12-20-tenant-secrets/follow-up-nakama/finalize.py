#!/usr/bin/env python3
"""Remove only this drill's directory/archive after successful tenant purge."""
import datetime as dt
import json
from pathlib import Path
import shutil
import subprocess as sp

ROOT = Path('/home/ubuntu/tsec-nakama-drill-20261220')
ARCHIVE = Path('/home/ubuntu/tsec-nakama-evidence-20261220.tar.gz')
PROJECT = 'rpg-t-tsecn1220'


def output(args):
    return sp.check_output(args, text=True)


def main():
    assert ROOT.resolve() == ROOT and ROOT.parent == Path('/home/ubuntu')
    assert not ROOT.is_symlink() and not ARCHIVE.is_symlink()
    assert json.loads((ROOT / 'evidence/cleanup.json').read_text())['purge'] == 'complete'
    before = json.loads((ROOT / 'evidence/before.json').read_text())
    counts = {}
    for name, args in (('containers', ['ps', '-aq']), ('volumes', ['volume', 'ls', '-q']),
                       ('networks', ['network', 'ls', '-q'])):
        counts[name] = len(output(['docker', *args, '--filter', 'label=com.docker.compose.project=' + PROJECT]).split())
    assert not any(counts.values())
    assert not Path('/dev/shm/tsecn1220-identity').exists()
    assert not Path('/dev/shm/tsecn1220-runtime').exists()
    assert not Path('/dev/shm/tsecn1220-audit').exists()
    after = []
    for obj in json.loads(output(['docker', 'inspect', *output(['docker', 'ps', '-aq']).split()])):
        after.append({'id': obj['Id'], 'name': obj['Name'], 'image': obj['Image'],
                      'status': obj['State']['Status'], 'started': obj['State']['StartedAt'],
                      'restarts': obj['RestartCount']})
    after.sort(key=lambda item: item['name'])
    assert before == after
    shutil.rmtree(ROOT)
    ARCHIVE.unlink()
    print(json.dumps({'time': dt.datetime.now(dt.timezone.utc).isoformat(),
                      'resource_counts': counts, 'other_containers_unchanged': len(before),
                      'drill_directory_removed': not ROOT.exists(),
                      'evidence_archive_removed': not ARCHIVE.exists()}))


if __name__ == '__main__':
    main()
