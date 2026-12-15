"""VM phase code, sent on SSH stdin rather than installed on the VM."""
import datetime as dt
import hashlib
import json
import os
import pathlib
import re
import shlex
import shutil
import subprocess
import sys
import time
import traceback

ROOT = pathlib.Path('/home/ubuntu/rpg-mmo-server')
DEPLOY = ROOT / 'backend/deploy'
WORK = pathlib.Path('/home/ubuntu/migration-drill-1216')
HOLD = '/var/lib/rpg-deploy-control/deploy-hold'
OWNER = 'owner=s4-d-migration-drill'
PHASE = sys.argv[1]
COMMANDS = []
SECRETS = []


def utc():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def env_data():
    result = {}
    for line in (DEPLOY / '.env').read_text().splitlines():
        if not line.strip() or line.lstrip().startswith('#') or '=' not in line:
            continue
        key, value = line.split('=', 1)
        key = key.strip().removeprefix('export ')
        try:
            words = shlex.split(value, comments=True)
            result[key] = words[0] if words else ''
        except ValueError:
            result[key] = value.strip()
    return result


ENV = env_data()
SECRETS = [v for k, v in ENV.items() if len(v) >= 8 and re.search(r'SECRET|PASSWORD|TOKEN|WEBHOOK|PRIVATE|DSN|DB_URL|SERVER_KEY|HTTP_KEY|TRANSPORT_KEY', k)]


def safe(text):
    for secret in sorted(SECRETS, key=len, reverse=True):
        text = text.replace(secret, '<redacted>')
    text = re.sub(r'(?<![\w])(?:\d{1,3}[.-]){3}\d{1,3}(?![\w])', '<vm>', text)
    text = re.sub(r'https://(?:discord(?:app)?\.com)/api/webhooks/[^\s\"\']+', '<webhook>', text)
    text = re.sub(r'(postgres(?:ql)?://)[^\s@]+@', r'\1<redacted>@', text)
    return text


def run(args, *, cwd=DEPLOY, input=None, env=None, check=True, record=True):
    start = utc()
    tic = time.monotonic()
    p = subprocess.run(args, cwd=cwd, input=input, env=env, text=True, capture_output=True)
    if record:
        COMMANDS.append({'argv': args, 'start': start, 'end': utc(), 'seconds': round(time.monotonic()-tic, 3), 'exit': p.returncode, 'stdout': safe(p.stdout), 'stderr': safe(p.stderr)})
    if check and p.returncode:
        raise RuntimeError('command failed: ' + repr(args) + ' exit=' + str(p.returncode) + ' ' + safe(p.stderr[-2000:]))
    return p


def docker_json(args):
    return json.loads(run(['docker', *args], record=False).stdout)


def inventory():
    ids = run(['docker', 'ps', '-aq'], record=False).stdout.split()
    rows = docker_json(['inspect', *ids])
    return [{ 'name': r['Name'].lstrip('/'), 'id': r['Id'], 'image': r['Image'], 'reference': r['Config']['Image'], 'revision': r['Config'].get('Labels', {}).get('org.opencontainers.image.revision'), 'project': r['Config'].get('Labels', {}).get('com.docker.compose.project'), 'started': r['State']['StartedAt'], 'status': r['State']['Status'], 'restarts': r['RestartCount']} for r in rows]


def sql(container, query):
    conf = docker_json(['inspect', container])[0]
    ce = dict(s.split('=', 1) for s in conf['Config']['Env'] if '=' in s)
    return run(['docker', 'exec', '-i', container, 'psql', '-X', '-v', 'ON_ERROR_STOP=1', '-A', '-t', '-U', ce['POSTGRES_USER'], '-d', ce['POSTGRES_DB']], input=query).stdout.strip()


def schemas():
    cols = sql('rpg-postgres', "SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name='migration_info' ORDER BY ordinal_position;")
    return {'gamestate': sql('rpg-postgres-game', 'SELECT version,name,checksum,applied_at FROM schema_migrations ORDER BY version;'), 'nakama_tables': sql('rpg-postgres', "SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_name LIKE '%migration%' ORDER BY 1;"), 'nakama_columns': cols, 'nakama': sql('rpg-postgres', 'SELECT * FROM migration_info;')}


def host():
    processes = run(['ps','-eo','user,pid,ppid,comm,pcpu,pmem'], record=False).stdout
    code = '''import json,pathlib,pwd
uids={pwd.getpwnam(n).pw_uid for n in ('ghrunner','gha-runner')}
rows=set()
for p in pathlib.Path('/proc').iterdir():
 if not p.name.isdigit(): continue
 try:
  if p.stat().st_uid not in uids: continue
  env=dict(v.split('=',1) for v in (p/'environ').read_bytes().decode(errors='replace').split('\\0') if '=' in v)
  row={k:env[k] for k in ('GITHUB_REPOSITORY','GITHUB_RUN_ID','GITHUB_JOB','GITHUB_WORKFLOW') if k in env}
  if row: rows.add(json.dumps(row,sort_keys=True))
 except (OSError,ValueError): pass
print(json.dumps([json.loads(v) for v in sorted(rows)]))
'''
    jobs = run(['sudo','-n','python3','-c',code], record=False, check=False)
    return {'utc': utc(), 'uptime': run(['uptime']).stdout.strip(), 'free_m': run(['free', '-m']).stdout.strip(), 'runner_processes': '\n'.join(line for line in processes.splitlines() if re.search(r'ghrunner|gha-runner|Runner\.', line)), 'runner_job_environment': json.loads(jobs.stdout) if jobs.returncode==0 else 'NOT_AVAILABLE'}


def state():
    return json.loads((WORK/'state.json').read_text())


def save(data):
    p = WORK/'state.json'
    p.write_text(json.dumps(data, indent=2))
    p.chmod(0o600)


def require_hold():
    p = run(['sudo', '-n', 'cat', HOLD])
    assert OWNER in p.stdout and 'task=migration-drill' in p.stdout, 'drill hold is absent or belongs to someone else'


def holds():
    result = {}
    for path in ['/home/gha-runner/deploy-hold', HOLD]:
        p = run(['sudo', '-n', 'test', '-e', path], check=False)
        result[path] = run(['sudo', '-n', 'cat', path]).stdout if p.returncode == 0 else None
    return result


def preflight():
    result = {'holds': holds(), 'sha': run(['git', 'rev-parse', 'HEAD'], cwd=ROOT).stdout.strip(), 'branch': run(['git', 'branch', '--show-current'], cwd=ROOT).stdout.strip(), 'status': run(['git', 'status', '--short'], cwd=ROOT).stdout, 'host': host(), 'inventory': inventory(), 'schemas': schemas(), 'env_sha256_prefix': hashlib.sha256((DEPLOY/'.env').read_bytes()).hexdigest()[:16]}
    result['migrations'] = sorted(p.name for p in (ROOT/'backend/gameserver-dotnet/GameServer/Persistence/Migrations').glob('*.sql'))
    result['tools'] = run(['bash', '-c', 'command -v go || true; command -v gh || true; ls /usr/local/go/bin/go /opt/go/bin/go /opt/rpg-mmo-test-cloud/bin/smoketest 2>/dev/null || true']).stdout
    for name in ['rpg-gateway', 'rpg-gameserver']:
        row = next(r for r in result['inventory'] if r['name'] == name)
        p = run(['docker', 'image', 'inspect', row['image']], check=False, record=False)
        result[name + '_image_available'] = p.returncode == 0
        if p.returncode == 0:
            im = json.loads(p.stdout)[0]
            result[name + '_image_identity'] = {'id': im['Id'], 'tags': im.get('RepoTags'), 'digests': im.get('RepoDigests'), 'revision': im['Config']['Labels'].get('org.opencontainers.image.revision')}
    return result


def hold():
    assert all(v is None for v in holds().values()), 'another hold exists'
    expires = (dt.datetime.now(dt.timezone.utc) + dt.timedelta(hours=2)).strftime('%Y-%m-%dT%H:%M:%SZ')
    content = OWNER + '\ntask=migration-drill\nexpires=' + expires + '\n'
    code = 'import os,sys; fd=os.open(sys.argv[1],os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o640); os.write(fd,sys.stdin.buffer.read()); os.close(fd)'
    run(['sudo', '-n', '-u', 'gha-runner', 'python3', '-c', code, HOLD], input=content)
    assert not WORK.exists(), 'existing drill directory needs inspection'
    WORK.mkdir(mode=0o700)
    baseline = preflight()
    assert [int(r.split('|',1)[0]) for r in baseline['schemas']['gamestate'].splitlines()] == [1,2,3,4]
    assert baseline['rpg-gateway_image_available'] and baseline['rpg-gameserver_image_available']
    raw = (DEPLOY/'.env').read_bytes()
    (WORK/'original.env').write_bytes(raw)
    (WORK/'original.env').chmod(0o600)
    save({'baseline': baseline, 'hold_taken': utc(), 'expires': expires, 'branch': 'drill/migration-1216-' + baseline['sha'][:8]})
    return {'taken': utc(), 'expires': expires, 'baseline': baseline}


def stack_env():
    result = os.environ.copy()
    # Use the source address of this established SSH session, never print it.
    result['STACK_ADVERTISE_HOST'] = os.environ['SSH_CONNECTION'].split()[2]
    result['STACK_GIT_REVISION'] = state()['baseline']['sha']
    result['RPG_FACTORY_WORKSPACE'] = '/home/ubuntu'
    return result


def baseline():
    require_hold()
    s = state()
    sha = s['baseline']['sha']
    tags = {}
    for name, repo in [('rpg-gateway', 'rpg-mmo/gateway'), ('rpg-gameserver', 'rpg-mmo/gameserver-dotnet')]:
        original = next(r for r in s['baseline']['inventory'] if r['name'] == name)
        tag = repo + ':prev-' + sha[:8]
        existing = run(['docker', 'image', 'inspect', tag], check=False, record=False)
        assert existing.returncode != 0 or json.loads(existing.stdout)[0]['Id'] == original['image'], 'existing prev tag has different image'
        run(['docker', 'tag', original['image'], tag])
        identity = docker_json(['image', 'inspect', tag])[0]
        assert identity['Id'] == original['image']
        tags[name] = tag
    s['prev_tags'] = tags
    save(s)
    run(['bash', './stack.sh', 'health'], env=stack_env())
    run(['bash', 'db/backup.sh', '--dir', '/home/ubuntu/backups'])
    # Copy the existing smoke executable; the CD stack and its checkout stay read-only.
    shutil.copy2('/opt/rpg-mmo-test-cloud/bin/smoketest', WORK/'smoketest')
    return {'schemas': schemas(), 'prev_tags': tags, 'inventory': inventory(), 'smoketest_sha256': hashlib.sha256((WORK/'smoketest').read_bytes()).hexdigest(), 'backup_files': [{'name': p.name, 'bytes': p.stat().st_size} for p in pathlib.Path('/home/ubuntu/backups').glob('*') if p.is_file()]}


MIGRATION = '''-- Throwaway migration: migration-release drill only; never ship to develop.
ALTER TABLE player_states ADD COLUMN drill_migration_note text NULL;
CREATE TABLE drill_migration_release_005 (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    note text NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
'''


def build():
    require_hold()
    s = state()
    assert run(['git', 'rev-parse', 'HEAD'], cwd=ROOT).stdout.strip() == s['baseline']['sha']
    run(['git', 'switch', '-c', s['branch']], cwd=ROOT)
    paths = [ROOT/'backend/gameserver-dotnet/GameServer/Persistence/Migrations/005_drill_additive.sql', DEPLOY/'db/migrations/gamestate/005_drill_additive.sql']
    for p in paths:
        assert not p.exists()
        p.write_text(MIGRATION)
    s['drill_tags'] = {'rpg-gateway': 'rpg-mmo/gateway:drill-mig-' + s['baseline']['sha'][:8], 'rpg-gameserver': 'rpg-mmo/gameserver-dotnet:drill-mig-' + s['baseline']['sha'][:8]}
    save(s)
    for service, dockerfile in [('rpg-gateway', 'Dockerfile.gateway'), ('rpg-gameserver', 'Dockerfile.gameserver-dotnet')]:
        run(['docker', 'build', '-f', 'docker/' + dockerfile, '--build-arg', 'GIT_REVISION=' + s['baseline']['sha'], '--label', 'drill.migration=005_drill_additive', '-t', s['drill_tags'][service], '..'], env=stack_env())
    images = []
    for tag in s['drill_tags'].values():
        im = docker_json(['image', 'inspect', tag])[0]
        images.append({'tag': tag, 'id': im['Id'], 'digests': im.get('RepoDigests'), 'revision': im['Config']['Labels'].get('org.opencontainers.image.revision'), 'drill_label': im['Config']['Labels'].get('drill.migration')})
    s['drill_images'] = images
    save(s)
    return {'images': images, 'schema': schemas(), 'migration': MIGRATION, 'migration_raw_sha256': hashlib.sha256(MIGRATION.encode()).hexdigest(), 'status': run(['git', 'status', '--short'], cwd=ROOT).stdout}


def set_images(tags):
    raw = (WORK/'original.env').read_bytes()
    for key, service in [(b'GATEWAY_IMAGE', 'rpg-gateway'), (b'GAMESERVER_IMAGE', 'rpg-gameserver')]:
        raw, count = re.subn(rb'(?m)^' + key + rb'=[^\r\n]*', key + b'=' + tags[service].encode(), raw)
        assert count == 1, 'expected exactly one image assignment'
    (DEPLOY/'.env').write_bytes(raw)


def live():
    names = ['rpg-gateway', 'rpg-gameserver', 'rpg-gameserver-map02']
    rows = [r for r in inventory() if r['name'] in names]
    result = {'images': rows, 'schemas': schemas(), 'player_rows': sql('rpg-postgres-game', 'SELECT count(*),max(updated_at) FROM player_states;')}
    for name in names:
        out = run(['docker', 'logs', '--since', next(r['started'] for r in rows if r['name']==name), name], check=False)
        text = out.stdout + out.stderr
        result[name + '_relevant_logs'] = '\n'.join(line for line in text.splitlines() if re.search(r'migration|schema|postgres player store|Sealed session|ERROR|Error|error', line))
    for port in [ENV.get('GAMESERVER_METRICS_PORT','9101'), '9103']:
        result['status_' + port] = run(['curl','-fsS','--max-time','5','http://localhost:' + port + '/status'], check=False).stdout
    return result


def restore():
    require_hold()
    s = state()
    before = schemas()
    original = (WORK/'original.env').read_bytes()
    assert hashlib.sha256(original).hexdigest()[:16] == s['baseline']['env_sha256_prefix']
    for name, tag in s['prev_tags'].items():
        assert docker_json(['image','inspect',tag])[0]['Id'] == next(r['image'] for r in s['baseline']['inventory'] if r['name']==name)
    (DEPLOY/'.env').write_bytes(original)
    run(['bash','./stack.sh','up','--no-build'], env=stack_env())
    for row in inventory():
        if row['name'] in ('rpg-gateway','rpg-gameserver','rpg-gameserver-map02'):
            assert row['image'] == next(r['image'] for r in s['baseline']['inventory'] if r['name']==row['name'])
    history = sql('rpg-postgres-game', "SELECT name FROM schema_migrations WHERE version=5;")
    assert history == '005_drill_additive', 'refusing to remove an unexpected migration 005'
    normalized = ' '.join(' '.join(line.strip() for line in MIGRATION.splitlines() if line.strip() and not line.strip().startswith('--')).split())
    expected_checksum = 'sha256:' + hashlib.sha256(normalized.encode()).hexdigest()
    assert sql('rpg-postgres-game', 'SELECT checksum FROM schema_migrations WHERE version=5;') == expected_checksum
    cleanup_sql = '''BEGIN;
SET LOCAL lock_timeout = '10s';
ALTER TABLE player_states DROP COLUMN drill_migration_note;
DROP TABLE drill_migration_release_005;
DELETE FROM schema_migrations WHERE version=5 AND name='005_drill_additive';
COMMIT;
'''
    sql('rpg-postgres-game', cleanup_sql)
    after = schemas()
    assert after['gamestate'] == s['baseline']['schemas']['gamestate']
    assert sorted(after['nakama'].splitlines()) == sorted(s['baseline']['schemas']['nakama'].splitlines())
    assert sql('rpg-postgres-game', "SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND table_name='player_states' AND column_name='drill_migration_note';") == '0'
    assert sql('rpg-postgres-game', "SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name='drill_migration_release_005';") == '0'
    for p in [ROOT/'backend/gameserver-dotnet/GameServer/Persistence/Migrations/005_drill_additive.sql', DEPLOY/'db/migrations/gamestate/005_drill_additive.sql']:
        assert p.read_text() == MIGRATION
        p.unlink()
    run(['git','switch',s['baseline']['branch']],cwd=ROOT)
    run(['git','branch','-d',s['branch']],cwd=ROOT)
    for tag in s['drill_tags'].values():
        run(['docker','image','rm',tag])
    health = run(['bash','./stack.sh','health'], env=stack_env()).stdout
    assert len(re.findall(r' OK',health)) == 5
    assert hashlib.sha256((DEPLOY/'.env').read_bytes()).hexdigest()[:16] == s['baseline']['env_sha256_prefix']
    inv = inventory()
    protected = [r for r in s['baseline']['inventory'] if r['project'] in ('rpg-mmo-test-cloud','studio-hub')]
    changed = [r['name'] for r in protected if next((x for x in inv if x['name']==r['name']),None) != r]
    assert not changed, 'protected containers changed: ' + repr(changed)
    s['restored'] = True
    save(s)
    return {'schema_before': before,'schema_after':after,'cleanup_sql':cleanup_sql,'health':health,'env_sha256_prefix':hashlib.sha256((DEPLOY/'.env').read_bytes()).hexdigest()[:16],'protected_unchanged':len(protected),'protected_changes':changed,'inventory':inv,'status':run(['git','status','--short'],cwd=ROOT).stdout,'checkout':run(['git','rev-parse','HEAD'],cwd=ROOT).stdout.strip()}


def clear_hold():
    require_hold()
    s = state()
    assert s.get('restored'), 'VM restoration has not been verified'
    result = {'health':run(['bash','./stack.sh','health'], env=stack_env()).stdout,'schema':schemas(),'inventory':inventory()}
    assert WORK.resolve() == pathlib.Path('/home/ubuntu/migration-drill-1216') and not WORK.is_symlink()
    # The directory contains only the private env copy, state, and smoke executable.
    assert set(p.name for p in WORK.iterdir()) == {'original.env','state.json','smoketest'}
    shutil.rmtree(WORK)
    run(['sudo','-n','-u','gha-runner','rm','--',HOLD])
    result['cleared'] = utc()
    result['holds_after'] = holds()
    assert all(v is None for v in result['holds_after'].values())
    result['temporary_directory_absent'] = not WORK.exists()
    return result


def inspect_rollback():
    lines = {}
    for name in ('rpg-gameserver','rpg-gameserver-map02'):
        p = run(['docker','logs',name], check=False)
        lines[name] = '\n'.join(line for line in (p.stdout+p.stderr).splitlines() if re.search(r'(?i)migrat|schema|unknown|newer|older|database',line))
    return lines


def deploy_phase(kind):
    require_hold()
    s = state()
    before = schemas()
    tags = s['prev_tags'] if kind == 'rollback' else s['drill_tags']
    set_images(tags)
    run(['bash', './stack.sh', 'up', '--no-build'], env=stack_env())
    run(['bash', './stack.sh', 'health'], env=stack_env())
    result = {'schema_before': before, 'live': live()}
    for row in result['live']['images']:
        target_service = 'rpg-gameserver' if row['name']=='rpg-gameserver-map02' else row['name']
        expected = docker_json(['image','inspect',tags[target_service]])[0]['Id']
        assert row['image'] == expected and row['status'] == 'running'
    assert sql('rpg-postgres-game', 'SELECT max(version) FROM schema_migrations;') == '5'
    return result


def smoke():
    require_hold()
    conf = docker_json(['inspect', 'rpg-gameserver'])[0]
    ce = dict(s.split('=',1) for s in conf['Config']['Env'] if '=' in s)
    env = os.environ.copy()
    env.update(ENV)
    env['GAME_DB_URL'] = ce['GAME_DB_URL'].replace('postgres-game:5432', 'localhost:' + ENV.get('POSTGRES_GAME_PORT','5433'))
    env['SMOKE_SEALED'] = '1'
    env['SMOKE_ENCODING'] = 'proto'
    env['RPG_FACTORY_WORKSPACE'] = '/home/ubuntu'
    SECRETS.append(env['GAME_DB_URL'])
    cert = pathlib.Path(os.path.expandvars(ENV['TLS_DIR'])).expanduser()
    if not cert.is_absolute():
        cert = DEPLOY/cert
    cert = cert/'tls.crt'
    expected = '4' if PHASE == 'baseline-smoke' else '5'
    args = [str(WORK/'smoketest'), '-nakama-url','https://localhost:' + ENV.get('NAKAMA_HTTP_PORT','7350'), '-gateway-addr', 'localhost:' + ENV.get('GATEWAY_PORT','8000'), '-map-id','map_01', '--require-db', '-expect-migration-version',expected, '-sealed','-encoding','proto','-nakama-tls-cert',str(cert),'-gateway-tls-cert',str(cert)]
    p = run(args, env=env, check=False)
    result = {'run_id': 'mig-' + PHASE + '-' + dt.datetime.now(dt.timezone.utc).strftime('%Y%m%dT%H%M%SZ'), 'exit':p.returncode, 'output':safe(p.stdout), 'passed':len(re.findall(r'^PASS\s',p.stdout,re.M)), 'failed':len(re.findall(r'^FAIL\s',p.stdout,re.M)), 'skipped':len(re.findall(r'^SKIP\s',p.stdout,re.M)), 'live':live()}
    assert p.returncode == 0 and result['passed'] == 10 and result['failed'] == 0 and result['skipped'] == 0, 'smoke did not pass all ten legs'
    return result


def main():
    started = utc()
    result = {'phase': PHASE, 'start': started, 'host_before': host()}
    try:
        if PHASE == 'preflight':
            result['result'] = preflight()
        elif PHASE == 'hold':
            result['result'] = hold()
        elif PHASE == 'baseline':
            result['result'] = baseline()
        elif PHASE == 'build':
            result['result'] = build()
        elif PHASE in ('release','rollback','rollforward'):
            result['result'] = deploy_phase(PHASE)
        elif PHASE.endswith('-smoke'):
            result['result'] = smoke()
        elif PHASE == 'restore':
            result['result'] = restore()
        elif PHASE == 'clear-hold':
            result['result'] = clear_hold()
        elif PHASE == 'inspect-rollback':
            result['result'] = inspect_rollback()
        else:
            raise ValueError('Unknown phase: ' + PHASE)
        result['ok'] = True
    except Exception as ex:
        result['ok'] = False
        result['error'] = str(ex)
        result['traceback'] = traceback.format_exc()
    result.update(end=utc(), host_after=host(), commands=COMMANDS)
    print(safe(json.dumps(result, indent=2)))
    raise SystemExit(0 if result['ok'] else 1)


if __name__ == '__main__':
    main()
