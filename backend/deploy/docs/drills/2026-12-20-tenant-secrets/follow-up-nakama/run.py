#!/usr/bin/env python3
"""Follow-up for the Nakama consumer restart fix; secret values never leave memory."""
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess as sp
import sys
import tarfile
import time
import traceback

ROOT = Path('/home/ubuntu/tsec-nakama-drill-20261220')
REPO = ROOT / 'candidate'
DEPLOY = REPO / 'backend/deploy'
STATE = DEPLOY / 'tenant/state'
TENANT = 'tsecn1220'
PROJECT = 'rpg-t-' + TENANT
CONFIG = STATE / 'env' / (TENANT + '.env')
STORE = STATE / 'secrets' / (TENANT + '.env.age')
LOGS = ROOT / 'evidence'
IDENTITY = Path('/dev/shm/tsecn1220-identity')
RUNTIME = Path('/dev/shm/tsecn1220-runtime')
SHA = 'a390a6a4961024ed086d4cc52d0f880d3a42b20b'
HOLD = Path('/var/lib/rpg-deploy-control/deploy-hold')
IMAGES = {'base': 'rpg-mmo/gameserver-dotnet:tsecn1220-base',
          'new': 'rpg-mmo/gameserver-dotnet:tsecn1220-new',
          'gateway': 'rpg-mmo/gateway:tsecn1220'}
KNOWN = {}


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec='milliseconds')


def private(args, **kwargs):
    result = sp.run(list(map(str, args)), stdout=sp.PIPE, stderr=sp.PIPE, **kwargs)
    if result.returncode:
        raise RuntimeError('Private-data command failed: ' + str(args[0]))
    return result.stdout


def secrets():
    payload = private(['age', '-d', '-i', IDENTITY], input=STORE.read_bytes()).decode()
    values = dict(line.split('=', 1) for line in payload.splitlines() if '=' in line)
    KNOWN.update({value: key for key, value in values.items() if len(value) >= 8})
    return values


def redact(output):
    hits = set()
    for value in sorted(KNOWN, key=len, reverse=True):
        if value in output:
            hits.add(KNOWN[value])
            output = output.replace(value, '<redacted:' + KNOWN[value] + '>')
    return output, sorted(hits)


def write_json(name, data):
    output, hits = redact(json.dumps(data, indent=2) + '\n')
    assert not hits, 'Secret-bearing evidence refused'
    (LOGS / name).write_text(output)


def run(name, args, cwd=DEPLOY, env=None):
    started, clock = now(), time.monotonic()
    print('BEGIN', name, started, flush=True)
    result = sp.run(list(map(str, args)), cwd=cwd, env=env, stdout=sp.PIPE,
                    stderr=sp.STDOUT, text=True, errors='replace')
    if STORE.exists():
        secrets()
    output, hits = redact(result.stdout)
    (LOGS / (name + '.log')).write_text(output)
    record = {'phase': name, 'started': started, 'ended': now(),
              'seconds': round(time.monotonic() - clock, 3), 'exit': result.returncode,
              'argv': list(map(str, args)), 'secret_output_matches': hits}
    if 'SMOKE=' in output:
        record['smoke'] = {label.lower(): len(re.findall('^' + label + r'\s', output, re.M))
                           for label in ('PASS', 'FAIL', 'SKIP')}
    with (LOGS / 'phases.jsonl').open('a') as stream:
        stream.write(json.dumps(record) + '\n')
    print('END', name, 'exit=' + str(result.returncode), 'seconds=' + str(record['seconds']), flush=True)
    if 'smoke' in record:
        print('SMOKE_COUNTS', name, json.dumps(record['smoke']), flush=True)
    if result.returncode or hits:
        print(output, flush=True)
        raise RuntimeError('STOP: ' + name + ' failed; do not patch product code')
    return output


def environment():
    env = os.environ.copy()
    for key in list(env):
        if re.search(r'PASSWORD|SECRET|TOKEN|^TRANSPORT_KEY$|^NAKAMA_.*KEY$|^GAME_DB_URL$', key):
            env.pop(key)
    for key in ('GAMESERVER_IMAGE', 'GATEWAY_IMAGE', 'TENANT_PREFLIGHT', 'TENANT_PLUGIN_CHECK',
                'TENANT_RUNTIME_FS_CHECK', 'COMPOSE_PROJECT_NAME', 'COMPOSE_NAME_PREFIX'):
        env.pop(key, None)
    env.update(TENANT_STATE_DIR=str(STATE), TENANT_DEPLOY_ROOT=str(ROOT / 'tenant-roots'),
               TENANT_BACKUP_ROOT=str(ROOT / 'backups'), TENANT_SECRETS_IDENTITY=str(IDENTITY),
               TENANT_RUNTIME_DIR=str(RUNTIME), TENANT_SMOKETEST_BIN=str(ROOT / 'smoketest'),
               RPG_FACTORY_WORKSPACE=str(ROOT))
    return env


def tenant(name, *args):
    return run(name, ['bash', DEPLOY / 'tenant/tenant.sh', *args], env=environment())


def check_hold():
    values = dict(line.split('=', 1) for line in HOLD.read_text().splitlines())
    assert values['owner'] == 'tenant-secrets-drill' and values['task'] == 's4-e-tenant-secrets/tenant-secrets'
    assert values['note'] == 'ctx_0b894f97307a'
    expiry = dt.datetime.fromisoformat(values['expires'].replace('Z', '+00:00'))
    assert expiry > dt.datetime.now(dt.timezone.utc) + dt.timedelta(minutes=10)
    return values


def snapshot(name):
    ids = private(['docker', 'ps', '-aq', '--no-trunc']).decode().split()
    rows = []
    for obj in json.loads(private(['docker', 'inspect', *ids])):
        if obj['Config']['Labels'].get('com.docker.compose.project') == PROJECT:
            continue
        rows.append({'id': obj['Id'], 'name': obj['Name'], 'image': obj['Image'],
                     'status': obj['State']['Status'], 'started': obj['State']['StartedAt'],
                     'restarts': obj['RestartCount']})
    rows.sort(key=lambda row: row['name'])
    write_json(name + '.json', rows)
    return rows


def config():
    return dict(line.split('=', 1) for line in CONFIG.read_text().splitlines()
                if '=' in line and not line.lstrip().startswith('#'))


def rewrite(key, value):
    lines = CONFIG.read_text().splitlines()
    found = [i for i, line in enumerate(lines) if line.startswith(key + '=')]
    assert len(found) <= 1
    if found:
        lines[found[0]] = key + '=' + value
    else:
        lines.append(key + '=' + value)
    CONFIG.write_text('\n'.join(lines) + '\n')


def smoke(name):
    values, config_values = secrets(), config()
    env = environment()
    env.update({key: values[key] for key in ('JWT_SECRET', 'NAKAMA_SERVER_KEY', 'TRANSPORT_KEY')})
    env.update(SMOKE_SEALED='1', SMOKE_ENCODING='proto')
    cert = STATE / 'tls' / TENANT / 'tls.crt'
    output = run(name, [ROOT / 'smoketest', '-nakama-url', 'https://localhost:' + config_values['NAKAMA_HTTP_PORT'],
                        '-gateway-addr', ':' + config_values['GATEWAY_CONTAINER_PORT'],
                        '-map-id', config_values['GAMESERVER_MAP_ID'], '-nakama-tls-cert', cert,
                        '-gateway-tls-cert', cert], cwd=REPO / 'backend/smoketest', env=env)
    assert 'SMOKE=PASS' in output and 'sealed=true' in output


def key_hash_snapshot():
    values = secrets()
    ids = private(['docker', 'ps', '-q', '--no-trunc', '--filter', 'label=com.docker.compose.project=' + PROJECT,
                   '--filter', 'label=com.docker.compose.service=gameserver-dotnet']).decode().split()
    assert len(ids) == 1, 'Expected one running game server'
    obj = json.loads(private(['docker', 'inspect', ids[0]]))[0]
    pairs = [entry.split('=', 1) for entry in obj['Config']['Env']]
    matches = [value for key, value in pairs if key == 'NAKAMA_HTTP_KEY']
    assert len(matches) == 1 and matches[0], 'Expected one nonempty game server HTTP key'
    store_hash = hashlib.sha256(values['NAKAMA_HTTP_KEY'].encode()).hexdigest()
    container_hash = hashlib.sha256(matches[0].encode()).hexdigest()
    assert store_hash == container_hash, 'Running consumer does not match encrypted store'
    return {'time': now(), 'container_id': obj['Id'], 'store_sha256': store_hash,
            'container_sha256': container_hash, 'equal': True}


def main():
    os.umask(0o077)
    assert Path.home() == Path('/home/ubuntu') and ROOT.resolve() == ROOT
    LOGS.mkdir(mode=0o700, exist_ok=True)
    try:
        hold = check_hold()
        archive = ROOT / 'source.tar.gz'
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        assert digest == '6b7179de390f75974772cff20b71b43c00793c2cbfd17118a0c2de17b7ba3cbe'
        assert not REPO.exists() and not IDENTITY.exists() and not RUNTIME.exists()
        assert not private(['docker', 'ps', '-aq', '--filter', 'label=com.docker.compose.project=' + PROJECT]).strip()
        for image in IMAGES.values():
            check = sp.run(['docker', 'image', 'inspect', image], stdout=sp.DEVNULL, stderr=sp.DEVNULL)
            assert check.returncode, 'Drill image tag already exists'
        REPO.mkdir(mode=0o700)
        with tarfile.open(archive) as stream:
            stream.extractall(REPO, filter='data')
        baseline = snapshot('before')
        write_json('hold-readback.json', hold)
        write_json('source.json', {'candidate': SHA, 'source_archive_sha256': digest,
                   'smoketest_sha256': hashlib.sha256((ROOT / 'smoketest').read_bytes()).hexdigest(),
                   'smoketest_build': 'Go 1.27.0; GOOS=linux GOARCH=amd64 CGO_ENABLED=0; -mod=readonly -trimpath'})
        run('host', ['bash', '-c', 'date -u; df -h / /dev/shm; docker compose version; command -v age age-keygen shred python3; command -v go || true'])
        for label in ('base', 'new', 'gateway'):
            check_hold()
            dockerfile = 'deploy/docker/Dockerfile.' + ('gateway' if label == 'gateway' else 'gameserver-dotnet')
            run('build-' + label, ['docker', 'build', '-f', dockerfile, '--build-arg', 'GIT_REVISION=' + SHA,
                                 '--label', 'drill.nakama-follow-up=' + label, '-t', IMAGES[label], '.'], cwd=REPO / 'backend')
        images = []
        for tag in IMAGES.values():
            obj = json.loads(private(['docker', 'image', 'inspect', tag]))[0]
            images.append({'tag': tag, 'id': obj['Id'], 'revision': obj['Config']['Labels']['org.opencontainers.image.revision']})
        assert images[0]['id'] != images[1]['id']
        write_json('images.json', images)
        (ROOT / 'smoketest').chmod(0o700)
        run('age-identity', ['age-keygen', '-o', IDENTITY], cwd=ROOT)
        IDENTITY.chmod(0o600)
        tenant('provision', 'provision', TENANT, '--apply')
        assert not set(secrets()).intersection(config()), 'Plaintext secret config assignment'
        assert not (STATE / 'tls' / TENANT / 'tls.key').exists()
        rewrite('GAMESERVER_IMAGE', IMAGES['base'])
        rewrite('GATEWAY_IMAGE', IMAGES['gateway'])
        tenant('start', 'start', TENANT, '--build-plugin', '--apply')
        output = tenant('deploy', 'deploy', TENANT, '--image', IMAGES['new'], '--apply')
        assert 'SMOKE=PASS' in output and 'APPLIED: gameserver-dotnet live' in output
        smoke('smoke-before-rotation')
        before = key_hash_snapshot()
        write_json('http-key-before.json', before)
        output = tenant('rotate-nakama', 'rotate', TENANT, 'nakama', '--apply')
        assert 'APPLIED: rotated nakama' in output and 'SMOKE=PASS' in output
        smoke('smoke-after-rotation')
        after = key_hash_snapshot()
        assert after['store_sha256'] != before['store_sha256'], 'Store key did not rotate'
        assert after['container_sha256'] != before['container_sha256'], 'Consumer key did not rotate'
        assert after['container_id'] != before['container_id'], 'Game server was not recreated'
        write_json('http-key-after.json', after)
        write_json('http-key-comparison.json', {'algorithm': 'sha256 of UTF-8 value without newline',
                   'before': before, 'after': after, 'store_and_container_match_before_and_after': True,
                   'both_hashes_changed_from_pre_rotation': True, 'game_server_recreated': True})
        print('HTTP_KEY_HASHES', json.dumps({'before': before['store_sha256'], 'after': after['store_sha256'],
              'store_equals_running_container': True, 'changed': True}), flush=True)
        tenant('stop', 'stop', TENANT, '--apply')
        assert not (RUNTIME / TENANT).exists()
        tenant('deprovision', 'deprovision', TENANT, '--apply')
        tenant('purge', 'purge', TENANT, '--waiver', 'nakama-fix-throwaway-20261220', '--apply', '--json')
        for path in (STATE / 'history' / (TENANT + '.tsv'), STATE / 'history' / (TENANT + '.secrets.tsv'),
                     STATE / 'purged' / (TENANT + '.json')):
            shutil.copyfile(path, LOGS / path.name)
        IDENTITY.unlink()
        RUNTIME.rmdir()
        run('remove-images', ['docker', 'image', 'rm', *IMAGES.values()])
        counts = {}
        for name, args in (('containers', ['ps', '-aq']), ('volumes', ['volume', 'ls', '-q']),
                           ('networks', ['network', 'ls', '-q'])):
            counts[name] = len(private(['docker', *args, '--filter', 'label=com.docker.compose.project=' + PROJECT]).decode().split())
        assert not any(counts.values()), 'Tenant resources remain'
        assert snapshot('after') == baseline, 'Other containers changed'
        write_json('cleanup.json', {'resource_counts': counts, 'other_containers_unchanged': len(baseline),
                   'identity_removed': not IDENTITY.exists(), 'runtime_root_removed': not RUNTIME.exists(),
                   'purge': 'complete', 'image_tags_removed': 3, 'build_cache': 'retained; no daemon-wide prune'})
        write_json('status.json', {'status': 'PASS', 'time': now()})
        return 0
    except Exception:
        output, _ = redact(traceback.format_exc())
        (LOGS / 'failure.log').write_text(output)
        print(output, flush=True)
        return 1


if __name__ == '__main__':
    sys.exit(main())
