#!/usr/bin/env python3
"""Strict export verification and local purge records; no network operations.

Backup run TSVs are shared: remove only this tenant's rows, retaining every
other row. Release history is deliberately retained (image references only).
"""
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sys
import tempfile

RUN_HEADER = ['tenant', 'step', 'result', 'offsite_set_id', 'local_dumps', 'log_file']


def is_run_header(row):
    return row.rstrip('\r\n').split('\t') == RUN_HEADER


def require(ok, message):
    if not ok:
        raise ValueError(message)


def digest(path):
    value = hashlib.sha256()
    with path.open('rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            value.update(chunk)
    return value.hexdigest()


def safe_path(path):
    """Reject symlinks at every level, including dangling leaf links."""
    for part in (path, *path.parents):
        require(not part.is_symlink(), 'Symlink in purge path')
    return path


def atomic_write(path, text):
    safe_path(path)
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    fd, temporary = tempfile.mkstemp(prefix='.purge-', dir=path.parent)
    try:
        with os.fdopen(fd, 'w', encoding='utf-8', newline='') as stream:
            stream.write(text)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def verify_export(name, tenant):
    manifest = safe_path(Path(name).absolute())
    require(manifest.name == 'manifest.json' and manifest.is_file(),
            'Expected an existing manifest.json')
    metadata = json.loads(manifest.read_text(encoding='utf-8'))
    require(metadata.get('schema') == 'rpg-mmo.tenant-export/1', 'Unknown export schema')
    require(metadata.get('tenant_id') == tenant, 'Export belongs to another tenant')
    entries = metadata.get('files')
    expected = {'meta.dump', 'meta.sql', 'gamestate.dump', 'gamestate.sql'}
    require(isinstance(entries, list) and len(entries) == 4, 'Incomplete export file list')
    require(all(isinstance(f, dict) and isinstance(f.get('name'), str) for f in entries),
            'Invalid export file list')
    require({f['name'] for f in entries} == expected, 'Invalid export file names')
    sums = safe_path(manifest.parent / 'SHA256SUMS')
    listed = {}
    for line in sums.read_text(encoding='utf-8').splitlines():
        match = re.fullmatch(r'([0-9a-f]{64}) [ *]([A-Za-z0-9_.-]+)', line)
        require(match is not None, 'Malformed SHA256SUMS')
        value, filename = match.groups()
        require(filename not in listed, 'Duplicate SHA256SUMS entry')
        listed[filename] = value
    require(set(listed) == expected | {'manifest.json'}, 'Incomplete SHA256SUMS')
    manifest_hash = digest(manifest)
    require(listed['manifest.json'] == manifest_hash, 'Manifest checksum mismatch')
    for entry in entries:
        path = safe_path(manifest.parent / entry['name'])
        require(path.is_file(), 'Missing export file')
        require(type(entry.get('bytes')) is int and entry['bytes'] > 0
                and path.stat().st_size == entry['bytes'], 'Export size mismatch')
        require(digest(path) == entry.get('sha256') == listed[entry['name']],
                'Export checksum mismatch')
    return {'export_manifest': str(manifest), 'sha256': manifest_hash}


def backup_rows(root, tenant):
    """Read only public set IDs from canonical run manifests, never raw logs."""
    manifests, sets = [], set()
    runs = safe_path(root / 'runs')
    if runs.exists():
        require(runs.is_dir(), 'Backup runs path is not a directory')
        for path in sorted(runs.glob('*.tsv')):
            safe_path(path)
            rows = path.read_text(encoding='utf-8').splitlines(keepends=True)
            # The canonical run manifest has a header whose first field is the
            # literal string ``tenant``.  A real tenant may use that id.
            own = [row for row in rows if not is_run_header(row)
                   and row.split('\t', 1)[0] == tenant]
            if not own:
                continue
            manifests.append(str(path))
            for row in own:
                fields = row.rstrip('\r\n').split('\t')
                require(len(fields) == 6, 'Malformed tenant backup row')
                if fields[3]:
                    require(re.fullmatch(r'\d{8}T\d{6}Z', fields[3]), 'Malformed off-host set ID')
                    sets.add(fields[3])
    off_host = []
    for stamp in sorted(sets):
        uploaded = dt.datetime.strptime(stamp, '%Y%m%dT%H%M%SZ').replace(tzinfo=dt.timezone.utc)
        # S3 rounds age-based expiration to the following UTC midnight. Individual
        # objects may have been uploaded after the set timestamp: eligibility is
        # an estimate, not evidence that the provider deleted those objects.
        current = (uploaded + dt.timedelta(days=36)).replace(hour=0, minute=0, second=0)
        off_host.append({'set_id': stamp, 'deleted': False,
                         'current_expiry_eligible_at': current.isoformat().replace('+00:00', 'Z'),
                         'noncurrent_expiry_eligible_at': (current + dt.timedelta(days=7)).isoformat().replace('+00:00', 'Z'),
                         'expiry_basis': 'set timestamp estimate; object LastModified and asynchronous bucket lifecycle govern actual deletion'})
    return manifests, off_host


def runtime_roots():
    """(runtime root, legacy root or None); mirrors tenant_runtime_root in secrets.sh.

    An explicit TENANT_RUNTIME_DIR is used as given and has no legacy root. Unset
    or empty, the root is per account, <prefix>-<euid>, and the bare prefix is the
    legacy shared root of tenants started before that default.
    """
    explicit = os.environ.get('TENANT_RUNTIME_DIR')
    if explicit:
        return Path(explicit), None
    prefix = os.environ.get('TENANT_RUNTIME_DEFAULT_PREFIX') or '/dev/shm/rpg-mmo-tenants'
    return Path(prefix + '-' + str(os.geteuid())), Path(prefix)


def plan(args):
    tenant, state_arg, backup_arg, watch_arg, manifest, waiver, named, anonymous = args
    state, backup, watch = (safe_path(Path(p).absolute()) for p in (state_arg, backup_arg, watch_arg))
    require(backup.parent != backup, 'Backup root cannot be a filesystem root')
    proof = verify_export(manifest, tenant) if manifest else {'waiver_id': waiver}
    local = [backup / tenant, watch / (tenant + '.targets'),
             watch / (tenant + '.json'),
             state / 'volumes' / (tenant + '.anonymous'),
             state / 'retired' / (tenant + '.tls'),
             state / 'retired' / (tenant + '.secrets.age'),
             state / 'retired' / (tenant + '.env.pruned'),
             state / 'retired' / (tenant + '.env')]
    runtime_root, legacy_root = runtime_roots()
    runtime_root = safe_path(runtime_root.absolute())
    require(runtime_root.parent != runtime_root, 'Runtime root cannot be a filesystem root')
    if runtime_root.exists():
        info = runtime_root.stat()
        require(runtime_root.is_dir() and info.st_uid == os.geteuid()
                and info.st_mode & 0o777 == 0o700, 'Unsafe tenant runtime root')
    local.append(runtime_root / tenant)
    runtime_targets = [runtime_root / tenant]
    # A tenant started before the per-account default left its decrypted files
    # in the legacy shared root. Purge them too when that root is ours: the old
    # scripts refused any other owner, so another account's root holds nothing
    # this account wrote.
    if legacy_root is not None:
        legacy_root = legacy_root.absolute()
        if (not legacy_root.is_symlink() and legacy_root.is_dir()
                and legacy_root.stat().st_uid == os.geteuid()):
            safe_path(legacy_root)
            require(legacy_root.parent != legacy_root
                    and legacy_root.stat().st_mode & 0o777 == 0o700, 'Unsafe legacy tenant runtime root')
            local.append(legacy_root / tenant)
            runtime_targets.append(legacy_root / tenant)
    for path in local:
        safe_path(path)
    # Prevent configured roots from making the backup subtree include the export
    # proof, state, watch directory, or any filesystem root.
    target = backup / tenant
    protected = [state, watch]
    if manifest:
        protected.append(Path(proof['export_manifest']))
    require(all(p != target and target not in p.parents for p in protected),
            'Backup subtree overlaps protected state or export')
    for runtime_target in runtime_targets:
        require(all(p != runtime_target and runtime_target not in p.parents
                    for p in protected + [backup]),
                'Runtime subtree overlaps protected state, backup or export')
    record_path = safe_path(state / 'purged' / (tenant + '.json'))
    require(not record_path.exists() or record_path.is_file(), 'Invalid purge record path')
    previous = {}
    archive_previous = None
    if record_path.exists():
        previous = json.loads(record_path.read_text(encoding='utf-8'))
        if previous.get('state') == 'purged':
            # A later provision/deprovision cycle with the same id starts a new
            # lifecycle. Keep the completed record as immutable history rather
            # than allowing it to block the new purge forever.
            reprovisioned = any((state / part).exists() for part in (
                'retired/' + tenant + '.env',
                'retired/' + tenant + '.tls',
                'retired/' + tenant + '.secrets.age',
                'volumes/' + tenant + '.anonymous'))
            require(reprovisioned, 'Tenant has already been purged')
            stamp = dt.datetime.now(dt.timezone.utc).strftime('%Y%m%dT%H%M%S.%fZ')
            archive_previous = str(safe_path(state / 'purged' / (tenant + '.' + stamp + '.json')))
            require(not Path(archive_previous).exists(), 'Purge record archive already exists; retry')
            previous = {}
        else:
            require(previous.get('state') == 'incomplete', 'Invalid purge record state')
    manifests, off_host = backup_rows(backup, tenant)
    # Preserve inventory from an interrupted attempt even if its run TSV rows
    # have already been removed during local cleanup.
    off_host = list({item['set_id']: item for item in
                     previous.get('off_host_sets', []) + off_host}.values())
    def volume_inventory(key, current):
        # A retry must still name volumes deleted before the interrupted attempt.
        items = {item['name']: 'removed' if item.get('status') == 'removed' else 'absent'
                 for item in previous.get(key, [])}
        for name in (v for v in current.splitlines() if v):
            items[name] = 'planned'
        return [{'name': name, 'status': items[name]} for name in sorted(items)]

    return {'schema': 'rpg-mmo.tenant-purge/1', 'tenant_id': tenant,
            'time': dt.datetime.now(dt.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ'),
            'state': 'planned', 'proof': proof, 'record_path': str(record_path),
            'archive_previous': archive_previous,
            'registry': {'path': str(state / 'tenants.tsv'), 'status': 'absent'},
            'named_volumes': volume_inventory('named_volumes', named),
            'anonymous_volumes': volume_inventory('anonymous_volumes', anonymous),
            'local_items': [{'path': str(p), 'status': 'planned' if p.exists() else 'absent'} for p in local],
            'backup_run_manifests': manifests, 'off_host_sets': off_host,
            'off_host_policy': {'deleted': False, 'current_days': 35, 'noncurrent_days': 7,
                                'source': 'DISASTER-RECOVERY.md Variant B',
                                'inventory': 'local backup run manifests only; remote inventory not queried'},
            'release_history': {'path': str(state / 'history' / (tenant + '.tsv')), 'status': 'retained'},
            'rotation_history': {'path': str(state / 'history' / (tenant + '.secrets.tsv')), 'status': 'retained'}}


def save(record):
    atomic_write(Path(record['record_path']), json.dumps(record, indent=2) + '\n')


def complete(record):
    # Recheck registry before any local destruction; external Docker users must
    # also respect the lifecycle lock for the shell's container check to hold.
    tenant = record['tenant_id']
    registry = safe_path(Path(record['registry']['path']))
    if registry.exists():
        require(all(line.split('\t', 1)[0] != 'tenant-' + tenant
                    for line in registry.read_text(encoding='utf-8').splitlines()),
                'Tenant became registered during purge')
    for name in record['backup_run_manifests']:
        path = safe_path(Path(name))
        rows = path.read_text(encoding='utf-8').splitlines(keepends=True)
        atomic_write(path, ''.join(row for row in rows
                                   if is_run_header(row) or row.split('\t', 1)[0] != tenant))
    for item in record['local_items']:
        path = safe_path(Path(item['path']))
        if path.exists():
            if path.is_dir():
                shutil.rmtree(path)
            else:
                path.unlink()
            item['status'] = 'removed'
        elif item['status'] == 'planned':
            # The shell already removed the anonymous ledger when successful.
            item['status'] = 'removed_or_absent'
    for item in record['named_volumes'] + record['anonymous_volumes']:
        require(item['status'] in ('removed', 'absent'), 'Volume cleanup was not recorded')
    record['state'] = 'purged'
    save(record)
    return record


def main():
    command = sys.argv[1]
    if command == 'plan':
        record = plan(sys.argv[2:])
    else:
        record = json.load(sys.stdin)
        if command == 'record':
            archive = record.get('archive_previous')
            if archive and Path(record['record_path']).exists():
                safe_path(Path(archive))
                os.replace(record['record_path'], archive)
            record['state'] = 'incomplete'
            save(record)
            return
        if command == 'complete':
            record = complete(record)
        elif command == 'volume':
            category, name, status = sys.argv[2:]
            require(category in ('named_volumes', 'anonymous_volumes')
                    and status in ('removed', 'absent'), 'Invalid volume result')
            item = next(item for item in record[category] if item['name'] == name)
            item['status'] = status
            record['state'] = 'incomplete'
            save(record)
        elif command == 'describe':
            print('APPLIED' if record['state'] == 'purged' else 'DRY RUN: nothing changed (re-run with --apply)')
            print(json.dumps(record, indent=2))
            return
    print(json.dumps(record, separators=(',', ':')))


if __name__ == '__main__':
    try:
        main()
    except (ValueError, OSError, KeyError, TypeError) as error:
        print('tenant: ' + str(error), file=sys.stderr)
        sys.exit(1)
