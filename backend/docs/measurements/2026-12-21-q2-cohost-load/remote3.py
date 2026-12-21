#!/usr/bin/env python3
"""Session 3 tenant operations, governed by registration amendments A1/A2."""
import hashlib
import json
import os
from pathlib import Path
import subprocess as sp
import sys
import tempfile

import remote as old

BASE = Path(__file__).resolve().parent
EXPECTED = Path('/home/ubuntu/q2co-session3-fb78ea4')
DEPLOY = BASE / 'src/backend/deploy'
STATE = DEPLOY / 'tenant/state'
IDENTITY_REF = BASE / '.identity-path'
LOOPBACK = os.environ.get('RPG_LOOPBACK_HOST', 'localhost')
old.BASE = BASE
old.EXPECTED = EXPECTED
old.ENV.update(TENANT_STATE_DIR=str(STATE))
if IDENTITY_REF.exists():
    old.ENV['TENANT_SECRETS_IDENTITY'] = IDENTITY_REF.read_text().strip()


def tenant(verb, *args, **kwargs):
    if verb == 'purge' and '--apply' in args:
        old.tenant('purge', '--waiver', old.WAIVER, label='cleanup-purge-dry')
    return old.tenant(verb, *args, **kwargs)


def protected_exists(path):
    result = old.command(['sudo', '-n', 'test', '-e', str(path)], check=False)
    if result.returncode not in (0, 1):
        raise RuntimeError('F2 provision-plan: protected existence check refused')
    return result.returncode == 0


def setup():
    for folder in ('tmp', 'backups', 'tenant', 'session'):
        (BASE / folder).mkdir(mode=0o700, exist_ok=True)
    ids = old.command(['docker', 'ps', '-aq']).stdout.split()
    containers = json.loads(old.command(['docker', 'inspect', *ids]).stdout)
    roots = {Path(c['Config']['Labels']['com.docker.compose.project.working_dir'])
             for c in containers if (c['Config'].get('Labels') or {}).get('com.docker.compose.project.working_dir')}
    reservations = old.registry_rows((DEPLOY / 'environments.tsv').read_text())
    checked, state_checks = 0, 0
    for root in sorted(roots):
        for path in (root / 'environments.tsv', root / 'tenant/state/tenants.tsv'):
            if not protected_exists(path):
                continue
            result = old.command(['sudo', '-n', 'cat', str(path)], check=False)
            if result.returncode:
                raise RuntimeError('F2 provision-plan: sudo read of registry refused')
            rows = old.registry_rows(result.stdout)
            if any(line.split('\t')[0] == 'tenant-q2co' for line in rows):
                raise RuntimeError('F2 id-in-use: live registry row')
            reservations.extend(rows)
            checked += 1
        state = root / 'tenant/state'
        if protected_exists(state):
            old.command(['sudo', '-n', 'ls', '-la', str(state)])
            for rel in ('env/q2co.env', 'retired/q2co.env', 'retired/q2co.env.pruned',
                        'purged/q2co.json', 'tls/q2co', 'retired/q2co.tls',
                        'secrets/q2co.env.age', 'retired/q2co.secrets.age'):
                state_checks += 1
                if protected_exists(state / rel):
                    raise RuntimeError('F2 id-in-use: live, retired or purged state')
    by_identity = {}
    for line in reservations:
        cols = line.split('\t')
        if len(cols) != 5:
            raise RuntimeError('F2 provision-plan: malformed registry reservation')
        if cols[0] in by_identity and by_identity[cols[0]].split('\t')[2:] != cols[2:]:
            raise RuntimeError('F9 port: conflicting external registry reservations')
        by_identity[cols[0]] = line
    (DEPLOY / 'environments.tsv').write_text('environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' +
                                           '\n'.join(by_identity.values()) + '\n')
    nakama = old.inspect('rpg-nakama')
    if nakama['Config']['Image'] != 'heroiclabs/nakama:3.40.0':
        raise RuntimeError('F6 plugin: version mismatch')
    mount = next((m for m in nakama['Mounts'] if m['Destination'].rstrip('/') == '/nakama/data/modules'), None)
    if mount is None:
        raise RuntimeError('F6 plugin: mount absent')
    plugin = Path(mount['Source']) / 'nakama.so'
    target = DEPLOY / 'modules/nakama.so'
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(plugin.read_bytes())
    probe = BASE / 'tmp/compose.yml'
    probe.write_text('services:\n  probe:\n    image: unused\n')
    for label, args in (('environment', ['--environment']), ('json', ['--format', 'json'])):
        result = old.record_command('session/compose-' + label + '.json',
                                   ['docker', 'compose', '-f', str(probe), 'config', *args])
        if result.returncode:
            raise RuntimeError('F10 tooling: compose ' + label)
    owner_probe = BASE / 'tmp/owner-probe'
    owner_probe.touch(mode=0o600)
    old.command(['sudo', '-n', 'chown', str(os.getuid()) + ':' + str(os.getgid()), str(owner_probe)])
    fd, identity = tempfile.mkstemp(prefix='q2co-session3-', dir='/dev/shm')
    os.close(fd)
    Path(identity).unlink()
    IDENTITY_REF.write_text(identity)
    IDENTITY_REF.chmod(0o600)
    # Neither the public key printed by keygen nor the identity enters evidence.
    result = sp.run(['age-keygen', '-o', identity], capture_output=True)
    if result.returncode:
        raise RuntimeError('F10 tooling: throwaway identity generation failed')
    Path(identity).chmod(0o600)
    old.ENV['TENANT_SECRETS_IDENTITY'] = identity
    old.write('session/setup.json', {'at': old.stamp(), 'registries_read': checked,
        'reserved_rows': len(by_identity), 'protected_state_paths_checked': state_checks,
        'preexisting_q2co_state': 0, 'plugin_sha256': hashlib.sha256(target.read_bytes()).hexdigest(),
        'throwaway_identity': {'created_in_tmpfs': True, 'mode': oct(Path(identity).stat().st_mode & 0o777),
                               'owned_by_effective_user': Path(identity).stat().st_uid == os.getuid()},
        'backup_root_writable': os.access(BASE / 'backups', os.W_OK)})
    if not os.access(BASE / 'backups', os.W_OK):
        raise RuntimeError('F13 purge: backup root not writable')
    state_before = STATE.exists()
    result = old.tenant('provision', '--tier', 'standard', label='provision-dry')
    if 'Tier: standard' not in result.stdout or '2 x 8 + 4 reserved = 20 <= 20' not in result.stdout:
        raise RuntimeError('F2 provision-plan: tier or budget mismatch')
    if not state_before and STATE.exists():
        raise RuntimeError('F2 provision-plan: dry run wrote state')
    line = next(line for line in result.stdout.splitlines() if line.startswith('Registry row: '))
    ports = [int(x) for x in line.removeprefix('Registry row: ').split('\t')[-1].split(',')]
    if len(ports) != 20:
        raise RuntimeError('F2 provision-plan: expected 20 ports')
    listeners = set()
    for row in old.command(['ss', '-H', '-lntu']).stdout.splitlines():
        cols = row.split()
        if len(cols) >= 5 and cols[4].rsplit(':', 1)[-1].isdigit():
            listeners.add(int(cols[4].rsplit(':', 1)[-1]))
    conflicts = sorted(set(ports) & listeners)
    old.write('session/ports.json', {'at': old.stamp(), 'ports': ports,
        'slot': (ports[0]-20000)//100, 'listener_conflicts': conflicts,
        'reserved_registry_rows': len(by_identity)})
    if conflicts:
        raise RuntimeError('F9 port: listener conflict')
    old.write('session/setup-complete.json', {'at': old.stamp(), 'setup': 'ok'})
    print(json.dumps({'ports': ports, 'setup': 'ok'}))


def provision():
    old.write('tenant/first-provision.json', {'at': old.stamp()})
    old.tenant('provision', '--tier', 'standard', '--apply', label='provision-apply')
    print('provision apply passed; F13 purge dry run deferred to teardown by A2')


def start():
    old.tenant('start', label='start-dry')
    old.tenant('start', '--apply', label='start-apply')
    for _ in range(150):
        rows = old.command(['docker', 'ps', '-a', '--filter', 'label=com.docker.compose.project=rpg-t-q2co',
                            '--format', '{{.State}}']).stdout.splitlines()
        if sum(row == 'running' for row in rows) >= 7:
            break
        import time; time.sleep(2)
    else:
        raise RuntimeError('tenant q2co services not ready within 300 seconds')
    row = next(line for line in (STATE / 'tenants.tsv').read_text().splitlines() if line.startswith('tenant-q2co\t'))
    ports = [int(x) for x in row.split('\t')[4].split(',')]
    statuses = []
    import urllib.request, time
    for port in (ports[3], ports[19]):
        for _ in range(120):
            try:
                a = json.loads(urllib.request.urlopen('http://%s:%d/status' % (LOOPBACK, port), timeout=2).read())
                time.sleep(1)
                b = json.loads(urllib.request.urlopen('http://%s:%d/status' % (LOOPBACK, port), timeout=2).read())
                if b.get('players_online') == 0 and b.get('connections') == 0 and b.get('current_tick', 0) > a.get('current_tick', 0):
                    statuses.append({'port_index': 3 if port == ports[3] else 19, 'status': b})
                    break
            except Exception:
                pass
        else:
            raise RuntimeError('map status not ready')
    old.write('tenant/start-status.json', {'at': old.stamp(), 'maps': statuses, 'services': len(rows)})
    print(json.dumps({'ports': ports, 'maps_ready': len(statuses)}))


def secrets():
    identity = Path(IDENTITY_REF.read_text().strip())
    path = STATE / 'secrets/q2co.env.age'
    result = old.command(['age', '-d', '-i', str(identity), str(path)], check=False)
    if result.returncode:
        raise RuntimeError('cannot decrypt throwaway tenant secrets')
    vals = {}
    for line in result.stdout.splitlines():
        if line.startswith(('JOIN_TOKEN_SECRET=', 'TRANSPORT_KEY=')):
            vals[line.split('=', 1)[0]] = line.split('=', 1)[1]
    if set(vals) != {'JOIN_TOKEN_SECRET', 'TRANSPORT_KEY'}:
        raise RuntimeError('tenant secret store missing loadtest keys')
    print('\n'.join('%s=%s' % item for item in vals.items()))


def ports():
    row = next(line for line in (STATE / 'tenants.tsv').read_text().splitlines() if line.startswith('tenant-q2co\t'))
    p = row.split('\t')[4].split(',')
    print('q2co %s %s %s %s %s' % (p[0], p[2], p[3], p[18], p[8]))


def teardown():
    saved = old.tenant
    old.tenant = lambda verb, *args, **kwargs: (
        saved('purge', '--waiver', old.WAIVER, label='cleanup-purge-dry')
        and saved(verb, *args, **kwargs)) if verb == 'purge' and '--apply' in args else saved(verb, *args, **kwargs)
    old.teardown()
    if IDENTITY_REF.exists():
        identity = Path(IDENTITY_REF.read_text().strip())
        if identity.parent != Path('/dev/shm') or not identity.name.startswith('q2co-session3-'):
            raise RuntimeError('unexpected identity target retained for recovery')
        if identity.exists():
            old.command(['shred', '-u', str(identity)])
        old.write('cleanup/identity.json', {'at': old.stamp(), 'absent': not identity.exists()})
        IDENTITY_REF.unlink()


if __name__ == '__main__':
    if BASE != EXPECTED or BASE.is_symlink():
        raise RuntimeError('unexpected session root')
    {'setup': setup, 'provision': provision, 'start': start, 'secrets': secrets,
     'ports': ports, 'teardown': teardown}[sys.argv[1]]()
