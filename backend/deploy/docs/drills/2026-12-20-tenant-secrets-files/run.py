#!/usr/bin/env python3
"""File-delivery re-drill of one throwaway tenant. Never emits a secret or touches another compose project.

Phases: prepare | lifecycle | cleanup.  Stops on the first unexpected result; product scripts are never patched.
"""
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import ssl
import subprocess as sp
import sys
import tarfile
import time
import urllib.request

ROOT = Path('/home/ubuntu/tsecf-drill-20261220')
REPO = ROOT / 'candidate'
DEPLOY = REPO / 'backend/deploy'
STATE = DEPLOY / 'tenant/state'
TENANT = 'tsecf1220'
PROJECT = 'rpg-t-' + TENANT
CONFIG = STATE / 'env' / (TENANT + '.env')
STORE = STATE / 'secrets' / (TENANT + '.env.age')
TLS = STATE / 'tls' / TENANT
LOGS = ROOT / 'evidence'
IDENTITY = Path('/dev/shm/tsecf1220-identity')
RUNTIME = Path('/dev/shm/tsecf1220-runtime')
AUDIT = Path('/dev/shm/tsecf1220-audit')
HOLD = Path('/var/lib/rpg-deploy-control/deploy-hold')
HOLD_NOTE = 'ctx_cd5dd4f37252'
SHA = (ROOT / 'SHA').read_text().strip() if (ROOT / 'SHA').exists() else ''
IMAGES = {
    'base': 'rpg-mmo/gameserver-dotnet:tsecf1220-base',
    'new': 'rpg-mmo/gameserver-dotnet:tsecf1220-new',
    'gateway': 'rpg-mmo/gateway:tsecf1220',
}
CLASSES = {
    'database': ['POSTGRES_PASSWORD', 'POSTGRES_GAME_PASSWORD', 'POSTGRES_GAME_APP_PASSWORD', 'GAME_DB_URL'],
    'redis': ['REDIS_PASSWORD'], 'token': ['JWT_SECRET', 'JOIN_TOKEN_SECRET'],
    'nakama': ['NAKAMA_CONSOLE_PASSWORD', 'NAKAMA_HTTP_KEY'],
    'client': ['NAKAMA_SERVER_KEY', 'TRANSPORT_KEY'],
    'unused': ['GRAFANA_ADMIN_PASSWORD', 'MINIO_ROOT_USER', 'MINIO_ROOT_PASSWORD',
               'MINIO_UPLOAD_ACCESS_KEY', 'MINIO_UPLOAD_SECRET_KEY'],
    'tls': [],
}
KNOWN = {}      # secret value -> key name (memory only; encrypted history on disk)
AUDITS = []     # per-audit summaries, written as audits.json


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec='milliseconds')


def raw(args, **kwargs):
    return sp.run([str(a) for a in args], stdout=sp.PIPE, stderr=sp.PIPE, **kwargs)


def must(args, **kwargs):
    result = raw(args, **kwargs)
    if result.returncode:
        raise RuntimeError('Operation failed: ' + ' '.join(str(a) for a in args[:2]))
    return result.stdout


def config():
    result = {}
    if CONFIG.exists():
        for line in CONFIG.read_text().splitlines():
            if '=' in line and not line.lstrip().startswith('#'):
                key, value = line.split('=', 1)
                result[key] = value.strip().strip('"\'')
    return result


def current():
    payload = must(['age', '-d', '-i', IDENTITY], input=STORE.read_bytes()).decode()
    return dict(line.split('=', 1) for line in payload.splitlines() if '=' in line)


def collect():
    for key, value in current().items():
        if len(value) >= 8:
            KNOWN[value] = key
    if (TLS / 'tls.key.age').exists():
        pem = must(['age', '-d', '-i', IDENTITY], input=(TLS / 'tls.key.age').read_bytes()).decode()
        for line in pem.splitlines():
            if len(line) >= 32 and not line.startswith('-----'):
                KNOWN[line] = 'TLS_PRIVATE_KEY_LINE'
    if KNOWN and IDENTITY.exists():
        public = must(['age-keygen', '-y', IDENTITY]).decode().strip()
        encrypted = must(['age', '-r', public], input=json.dumps(KNOWN).encode())
        (ROOT / 'audit-values.age').write_bytes(encrypted)
        (ROOT / 'audit-values.age').chmod(0o600)


def redact(text):
    hits = set()
    for value in sorted(KNOWN, key=len, reverse=True):
        if value in text:
            hits.add(KNOWN[value])
            text = text.replace(value, '<redacted:' + KNOWN[value] + '>')
    return text, sorted(hits)


def write_json(name, value):
    text, hits = redact(json.dumps(value, indent=2) + '\n')
    assert not hits, 'Refusing secret-bearing JSON evidence'
    (LOGS / name).write_text(text)


def run(name, args, cwd=DEPLOY, env=None, expected=0):
    started, clock = now(), time.monotonic()
    print('BEGIN', name, started, flush=True)
    result = sp.run([str(a) for a in args], cwd=cwd, env=env, stdout=sp.PIPE,
                    stderr=sp.STDOUT, text=True, errors='replace')
    if STORE.exists() and IDENTITY.exists():
        collect()
    output, hits = redact(result.stdout)
    (LOGS / (name + '.log')).write_text(output)
    record = {'phase': name, 'started': started, 'ended': now(),
              'seconds': round(time.monotonic() - clock, 3), 'exit': result.returncode,
              'expected': expected, 'argv': list(map(str, args)), 'secret_output_matches': hits}
    if 'SMOKE=' in output:
        record['smoke'] = {label.lower(): len(re.findall('^' + label + r'\s', output, re.M))
                           for label in ('PASS', 'FAIL', 'SKIP')}
    with (LOGS / 'phases.jsonl').open('a') as stream:
        stream.write(json.dumps(record) + '\n')
    print('END', name, 'exit=' + str(result.returncode), 'seconds=' + str(record['seconds']), flush=True)
    if 'smoke' in record:
        print('SMOKE_COUNTS', name, json.dumps(record['smoke']), flush=True)
    if result.returncode != expected or hits:
        print(output, flush=True)
        raise RuntimeError('STOP: ' + name + ' unexpected result; product code must not be patched')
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
               TENANT_DEPLOY_TIMEOUT='120', TENANT_DEPLOY_POLL='2', TENANT_SMOKE_TIMEOUT='120',
               RPG_FACTORY_WORKSPACE=str(ROOT))
    return env


def tenant(name, *args, expected=0):
    return run(name, ['bash', DEPLOY / 'tenant/tenant.sh', *args], cwd=DEPLOY, env=environment(), expected=expected)


def check_hold():
    values = dict(line.split('=', 1) for line in HOLD.read_text().splitlines())
    assert values['owner'] == 'tenant-secrets-drill' and values['note'] == HOLD_NOTE
    assert values['task'] == 's4-e-tenant-secrets/tenant-secrets'
    expiry = dt.datetime.fromisoformat(values['expires'].replace('Z', '+00:00'))
    assert expiry > dt.datetime.now(dt.timezone.utc) + dt.timedelta(minutes=10), 'Hold expires within 10 minutes'
    return values


def snapshot(name):
    ids = must(['docker', 'ps', '-aq']).decode().split()
    rows = []
    if ids:
        for obj in json.loads(must(['docker', 'inspect', *ids])):
            if obj['Config']['Labels'].get('com.docker.compose.project') == PROJECT:
                continue
            rows.append({'id': obj['Id'], 'name': obj['Name'], 'image': obj['Image'],
                         'status': obj['State']['Status'], 'started': obj['State']['StartedAt'],
                         'restarts': obj['RestartCount']})
    rows.sort(key=lambda item: item['name'])
    write_json(name + '.json', rows)
    return rows


def tenant_ids(all_states=True):
    args = ['docker', 'ps', '--no-trunc', '-q', '--filter', 'label=com.docker.compose.project=' + PROJECT]
    if all_states:
        args.insert(2, '-a')
    return must(args).decode().split()


def prepare():
    assert SHA, 'ROOT/SHA missing'
    check_hold()
    assert not REPO.exists() and not STATE.exists() and not IDENTITY.exists() and not RUNTIME.exists() and not AUDIT.exists()
    archive = ROOT / 'tenantsecrets-files.tar.gz'
    digest = (ROOT / 'archive.sha256').read_text().strip()
    assert hashlib.sha256(archive.read_bytes()).hexdigest() == digest
    REPO.mkdir(mode=0o700)
    with tarfile.open(archive) as stream:
        stream.extractall(REPO, filter='data')
    for image in IMAGES.values():
        assert raw(['docker', 'image', 'inspect', image]).returncode != 0
    assert not tenant_ids()
    snapshot('before')
    run('host', ['bash', '-c', 'date -u; uname -m; df -h / /dev/shm; free -m; docker compose version; command -v age age-keygen shred python3'])
    (ROOT / 'smoketest').chmod(0o700)
    write_json('source.json', {'candidate_sha': SHA, 'archive_sha256': digest,
               'smoketest_sha256': hashlib.sha256((ROOT / 'smoketest').read_bytes()).hexdigest()})
    for label in ('base', 'new', 'gateway'):
        check_hold()
        dockerfile = 'deploy/docker/Dockerfile.' + ('gateway' if label == 'gateway' else 'gameserver-dotnet')
        run('build-' + label, ['docker', 'build', '-f', dockerfile, '--build-arg', 'GIT_REVISION=' + SHA,
                              '--label', 'drill.tenant-secrets-files=' + label, '-t', IMAGES[label], '.'], cwd=REPO / 'backend')
    images = []
    for label, tag in IMAGES.items():
        obj = json.loads(must(['docker', 'image', 'inspect', tag]))[0]
        images.append({'tag': tag, 'id': obj['Id'], 'revision': obj['Config']['Labels']['org.opencontainers.image.revision']})
        assert images[-1]['revision'] == SHA
    assert images[0]['id'] != images[1]['id']
    write_json('images.json', images)


def rewrite(key, value):
    lines = CONFIG.read_text().splitlines()
    matches = [i for i, line in enumerate(lines) if line.startswith(key + '=')]
    assert len(matches) <= 1
    if matches:
        lines[matches[0]] = key + '=' + value
    else:
        lines.append(key + '=' + value)
    CONFIG.write_text('\n'.join(lines) + '\n')


def wait_ready():
    values = config()
    context = ssl.create_default_context(cafile=str(TLS / 'tls.crt'))
    targets = [('http://127.0.0.1:' + values['GAMESERVER_METRICS_PORT'] + '/status', None),
               ('https://localhost:' + values['NAKAMA_HTTP_PORT'] + '/healthcheck', context)]
    deadline = time.monotonic() + 120
    for url, ctx in targets:
        while True:
            try:
                with urllib.request.urlopen(url, context=ctx, timeout=3) as response:
                    assert response.status == 200
                break
            except Exception:
                if time.monotonic() > deadline:
                    raise RuntimeError('Readiness timeout: ' + url)
                time.sleep(2)


def smoke(name):
    values, secrets = config(), current()
    env = environment()
    env.update({key: secrets[key] for key in ('JWT_SECRET', 'NAKAMA_SERVER_KEY', 'TRANSPORT_KEY')})
    env.update(SMOKE_SEALED='1', SMOKE_ENCODING='proto')
    output = run(name, [ROOT / 'smoketest', '-nakama-url', 'https://localhost:' + values['NAKAMA_HTTP_PORT'],
                 '-gateway-addr', ':' + values['GATEWAY_CONTAINER_PORT'], '-map-id', values['GAMESERVER_MAP_ID'],
                 '-nakama-tls-cert', TLS / 'tls.crt', '-gateway-tls-cert', TLS / 'tls.crt'], env=env,
                 cwd=REPO / 'backend/smoketest')
    assert 'SMOKE=PASS' in output and 'sealed=true' in output and 'gateway_token_rpc' in output


# ---- plaintext audit -------------------------------------------------------------------------

def grep_files(patterns, targets, recursive):
    """Return (exit, matching paths, stderr). Targets are scanned as bytes; values never printed."""
    cmd = ['sudo', '-n', 'grep', '-a', '-F', '-l', '--devices=skip', '-f', str(patterns)]
    if recursive:
        cmd.append('-r')
    result = raw([*cmd, '--', *targets])
    return result.returncode, result.stdout.decode().splitlines(), result.stderr.decode()


def attribute(targets, recursive):
    """Key names (never values) that match somewhere in targets; run only after a scope has hits."""
    names = {}
    for value, key in KNOWN.items():
        names.setdefault(key, []).append(value)
    found = []
    for key, values in sorted(names.items()):
        one = AUDIT / ('one-' + key)
        one.write_text('\n'.join(values) + '\n')
        one.chmod(0o600)
        code, _, _ = grep_files(one, targets, recursive)
        one.unlink()
        if code == 0:
            found.append(key)
    return found


def audit(name, full=True):
    """Count tenant-secret matches per scope. Prints counts only. Positive controls precede the scan."""
    collect()
    AUDIT.mkdir(mode=0o700)
    patterns = AUDIT / 'patterns'
    patterns.write_text('\n'.join(KNOWN) + '\n')
    patterns.chmod(0o600)
    planted = ROOT / '.positive-control'
    fake_dir = ROOT / '.positive-control-docker'
    result = {'audit': name, 'time': now(), 'patterns': len(KNOWN), 'positive_control': {}, 'scopes': []}
    try:
        value = next(iter(KNOWN))
        planted.write_text(value + '\n')
        planted.chmod(0o600)
        code, paths, err = grep_files(patterns, [planted], False)
        assert code == 0 and paths == [str(planted)] and not err
        # Same code path the container-metadata scan uses (one file, JSON-shaped).
        fake_dir.mkdir(mode=0o700)
        fake = fake_dir / 'config.v2.json'
        fake.write_text(json.dumps({'Config': {'Env': ['PLANTED=' + value]}}))
        fake.chmod(0o600)
        code, paths, err = grep_files(patterns, [fake], False)
        assert code == 0 and paths == [str(fake)] and not err
        result['positive_control'] = {'tmp_file_found': True, 'docker_shaped_json_found': True,
                                      'values_printed': False}
        must(['shred', '-f', '-u', planted, fake])
        fake_dir.rmdir()

        ids = tenant_ids()
        data_root = must(['docker', 'info', '--format', '{{.DockerRootDir}}']).decode().strip()
        scopes = [('docker-config.v2.json', [Path(data_root) / 'containers' / c / 'config.v2.json' for c in ids], False),
                  ('docker-hostconfig.json', [Path(data_root) / 'containers' / c / 'hostconfig.json' for c in ids], False)]
        if full:
            compose_files = sorted(str(p) for p in DEPLOY.glob('*.yml')) + sorted(str(p) for p in (DEPLOY / 'tenant').glob('*.yml'))
            scopes += [('tenant-state-dir', [STATE], True),
                       ('deploy-dir', [DEPLOY], True),
                       ('compose-project-files', compose_files, False),
                       ('tenant-deploy-root', [ROOT / 'tenant-roots'], True),
                       ('tmp', [Path('/tmp')], True), ('var-tmp', [Path('/var/tmp')], True),
                       ('home-ubuntu', [Path('/home/ubuntu')], True)]
        for label, targets, recursive in scopes:
            existing = [t for t in targets if label.startswith('docker-') or Path(t).exists()]
            row = {'scope': label, 'targets_scanned': len(existing), 'recursive': recursive}
            if label.startswith('docker-'):
                assert ids, 'No tenant containers to scan'
            if not existing:
                row.update(matching_files=0, exit=1, note='absent')
                result['scopes'].append(row)
                continue
            code, paths, err = grep_files(patterns, existing, recursive)
            assert code in (0, 1) and not err, 'grep error in scope ' + label
            row.update(exit=code, matching_files=len(paths))
            if paths:
                row['matching_key_names'] = attribute(existing, recursive)
            result['scopes'].append(row)
        # docker inspect text, searched in memory.
        per_container = []
        for obj in json.loads(must(['docker', 'inspect', *ids])):
            text = json.dumps(obj)
            per_container.append(sum(1 for v in KNOWN if v in text))
        result['scopes'].append({'scope': 'docker-inspect-output', 'targets_scanned': len(ids),
                                 'matching_files': sum(1 for n in per_container if n)})
        if full:
            secrets_dir = RUNTIME / TENANT / 'secrets'
            files = sorted(secrets_dir.iterdir()) if secrets_dir.exists() else []
            result['runtime_tmpfs'] = {
                'filesystem': must(['stat', '-f', '-c', '%T', RUNTIME]).decode().strip(),
                'secret_files': len(files),
                'modes': sorted({oct(p.stat().st_mode & 0o777) for p in files}),
                'owner_uids': sorted({p.stat().st_uid for p in files})}
            assert result['runtime_tmpfs']['filesystem'] == 'tmpfs'
        bad = [row for row in result['scopes'] if row['matching_files']]
        result['plaintext_matching_files_total'] = sum(row['matching_files'] for row in result['scopes'])
        AUDITS.append(result)
        write_json('audits.json', AUDITS)
        write_json(name + '.json', result)
        print('AUDIT', name, 'patterns=' + str(len(KNOWN)),
              ' '.join(r['scope'] + '=' + str(r['matching_files']) for r in result['scopes']), flush=True)
        assert not bad, 'STOP: tenant secret found on disk in scope(s): ' + ','.join(r['scope'] for r in bad)
    finally:
        for p in (planted, fake_dir / 'config.v2.json'):
            if p.exists():
                must(['shred', '-f', '-u', p])
        if fake_dir.exists():
            fake_dir.rmdir()
        shutil.rmtree(AUDIT, ignore_errors=True)


# ---- lifecycle -------------------------------------------------------------------------------

def simulated_reboot():
    """Stop only this tenant's containers, remove its tmpfs runtime dir, show a plain start fails closed."""
    check_hold()
    ids = tenant_ids(all_states=False)
    assert ids
    must(['docker', 'stop', *ids])
    must(['sudo', '-n', 'rm', '-rf', '--', RUNTIME / TENANT])
    assert not (RUNTIME / TENANT).exists()
    rows = []
    for cid in ids:
        info = json.loads(must(['docker', 'inspect', cid]))[0]
        service = info['Config']['Labels'].get('com.docker.compose.service')
        started = raw(['docker', 'start', cid])
        state = json.loads(must(['docker', 'inspect', cid]))[0]['State']
        lines = [line for line in started.stderr.decode().splitlines() if line.strip()]
        rows.append({'service': service, 'start_exit': started.returncode, 'running_after': bool(state['Running']),
                     'error_line': redact(lines[0])[0][:240] if lines else None})
        if state['Running']:
            must(['docker', 'stop', cid])
    write_json('simulated-reboot.json', {'time': now(), 'containers_stopped': len(ids),
               'runtime_dir_removed': True, 'plain_start_results': rows,
               'runtime_dir_recreated_by_docker': (RUNTIME / TENANT).exists()})
    failed = {r['service'] for r in rows if r['start_exit'] != 0}
    for service in ('nakama', 'gameserver-dotnet', 'gateway'):
        assert service in failed, 'Plain docker start did not fail closed for ' + service
    print('REBOOT_SIM stopped=%d failed_closed=%d' % (len(ids), len(failed)), flush=True)


def lifecycle():
    check_hold()
    run('age-identity', ['age-keygen', '-o', IDENTITY], cwd=ROOT)
    IDENTITY.chmod(0o600)
    tenant('provision', 'provision', TENANT, '--apply')
    assert STORE.exists() and (TLS / 'tls.key.age').exists() and not (TLS / 'tls.key').exists()
    assert not set(current()).intersection(config()), 'Secret key present in env file'
    collect()
    rewrite('GAMESERVER_IMAGE', IMAGES['base'])
    rewrite('GATEWAY_IMAGE', IMAGES['gateway'])
    tenant('start', 'start', TENANT, '--build-plugin', '--apply')
    wait_ready()
    smoke('initial-smoke')
    output = tenant('deploy', 'deploy', TENANT, '--image', IMAGES['new'], '--apply')
    assert 'APPLIED: gameserver-dotnet live' in output and 'SMOKE=PASS' in output
    after_deploy()


def after_deploy():
    audit('audit-after-deploy')
    rotations = []
    for secret_class, expected in CLASSES.items():
        check_hold()
        before = current()
        pin_before = hashlib.sha256((TLS / 'tls.crt').read_bytes()).hexdigest()
        args = ['rotate', TENANT, secret_class, '--apply']
        if secret_class in ('client', 'tls'):
            args.append('--client-release')
        output = tenant('rotate-' + secret_class, *args)
        assert 'APPLIED: rotated ' + secret_class in output
        after = current()
        changed = sorted(key for key in after if before.get(key) != after[key])
        assert changed == sorted(expected), 'Unexpected changed key names: ' + secret_class
        pin_changed = pin_before != hashlib.sha256((TLS / 'tls.crt').read_bytes()).hexdigest()
        assert pin_changed == (secret_class == 'tls')
        smoke('smoke-after-' + secret_class)
        audit('audit-after-rotate-' + secret_class, full=False)
        rotations.append({'class': secret_class, 'changed_keys': changed, 'pin_changed': pin_changed,
                          'client_release': secret_class in ('client', 'tls'), 'external_smoke': 'PASS'})
        write_json('rotations.json', rotations)
    audit('audit-after-rotations')
    tenant('stop-1', 'stop', TENANT, '--apply')
    assert not (RUNTIME / TENANT).exists()
    tenant('start-after-stop', 'start', TENANT, '--apply')
    wait_ready()
    smoke('smoke-after-start')
    audit('audit-after-start')
    simulated_reboot()
    tenant('recover-start', 'start', TENANT, '--apply')
    wait_ready()
    smoke('smoke-after-recover')
    audit('audit-after-recover')
    tenant('status-final', 'status', TENANT, '--json')
    finish()


def finish():
    tenant('stop-2', 'stop', TENANT, '--apply')
    assert not (RUNTIME / TENANT).exists()
    retained = must(['docker', 'volume', 'ls', '-q', '--filter', 'label=com.docker.compose.project=' + PROJECT]).decode().split()
    assert len(retained) == 3
    tenant('deprovision', 'deprovision', TENANT, '--apply')
    tenant('purge', 'purge', TENANT, '--waiver', 'disposable-tenant-secrets-files-drill-20261220', '--apply', '--json')
    for path in (STATE / 'history' / (TENANT + '.tsv'), STATE / 'history' / (TENANT + '.secrets.tsv'),
                 STATE / 'purged' / (TENANT + '.json')):
        if path.exists():
            shutil.copyfile(path, LOGS / path.name)
    runtime_gone = not (RUNTIME / TENANT).exists()
    IDENTITY.unlink()
    (ROOT / 'audit-values.age').unlink()
    RUNTIME.rmdir()
    run('remove-images', ['docker', 'image', 'rm', *IMAGES.values()])
    counts = {}
    for name, args in (('containers', ['ps', '-aq']), ('volumes', ['volume', 'ls', '-q']),
                       ('networks', ['network', 'ls', '-q'])):
        counts[name] = len(must(['docker', *args, '--filter', 'label=com.docker.compose.project=' + PROJECT]).decode().split())
    assert not any(counts.values()) and runtime_gone
    before = json.loads((LOGS / 'before.json').read_text())
    after = snapshot('after')
    assert before == after, 'Other stack baseline changed'
    write_json('cleanup.json', {'resource_counts': counts, 'other_containers_unchanged': len(before),
               'volumes_retained_by_stop': len(retained), 'tenant_runtime_dir_removed': runtime_gone,
               'identity_removed': not IDENTITY.exists(), 'runtime_root_removed': not RUNTIME.exists(),
               'purge': 'complete', 'scoped_image_tags_removed': 3,
               'build_cache': 'retained; no daemon-wide prune'})


def main():
    assert Path.home() == Path('/home/ubuntu') and ROOT.resolve() == ROOT
    os.umask(0o077)
    LOGS.mkdir(mode=0o700, exist_ok=True)
    phase = sys.argv[1]
    try:
        if phase == 'prepare':
            prepare()
        elif phase == 'lifecycle':
            lifecycle()
        elif phase == 'resume':           # after a harness-only STOP following deploy
            check_hold()
            KNOWN.update(json.loads(must(['age', '-d', '-i', IDENTITY], input=(ROOT / 'audit-values.age').read_bytes())))
            after_deploy()
        elif phase == 'cleanup':          # after a STOP: resume known values, then stop/deprovision/purge
            check_hold()
            KNOWN.update(json.loads(must(['age', '-d', '-i', IDENTITY], input=(ROOT / 'audit-values.age').read_bytes())))
            finish()
        else:
            raise ValueError('Unknown phase')
        write_json('status-' + phase + '.json', {'phase': phase, 'status': 'PASS', 'time': now()})
    except Exception as error:
        message, _ = redact(str(error))
        write_json('status-' + phase + '.json', {'phase': phase, 'status': 'STOPPED', 'time': now(), 'reason': message})
        print(message, flush=True)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
