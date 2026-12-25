#!/usr/bin/env bash
# Offline destructive-cleanup contracts. Docker and all tenant data are fixtures.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export PURGE_FX=$WORK/fixture
export TENANT_STATE_DIR=$PURGE_FX/state TENANT_BACKUP_ROOT=$PURGE_FX/backups
export TENANT_WATCH_DIR=$PURGE_FX/watch TENANT_LOCK_TIMEOUT=0
unset TENANT_ENVIRONMENTS_TSV TENANT_ENV_EXAMPLE
mkdir -p "$WORK/bin"
FLOCK_AVAILABLE=1
if ! command -v flock >/dev/null 2>&1; then
    FLOCK_AVAILABLE=0
    # Keep non-lock cleanup contracts executable on Git Bash. This fixture is
    # never installed with the product; the real contention case prints SKIP.
    printf '#!/usr/bin/env bash\nexit 0\n' > "$WORK/bin/flock"
    chmod +x "$WORK/bin/flock"
fi
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$PURGE_FX/docker.log"
project=''
for arg in "$@"; do
    [[ $arg != label=com.docker.compose.project=* ]] || project=${arg#label=com.docker.compose.project=}
done
case "$1 $2" in
    'ps -a')
        [[ $project == rpg-t-${PURGE_TEST_ID:-alpha} ]] || exit 90
        [[ ! -f $PURGE_FX/docker-fail ]] || exit 1
        [[ ! -f $PURGE_FX/containers ]] || cat "$PURGE_FX/containers" ;;
    'volume ls')
        [[ $project == rpg-t-${PURGE_TEST_ID:-alpha} ]] || exit 91
        [[ ! -f $PURGE_FX/list-fail ]] || exit 1
        name=rpg-t-${PURGE_TEST_ID:-alpha}_meta
        [[ ! -f $PURGE_FX/volumes/$name ]] || echo "$name" ;;
    'volume inspect')
        name=${@: -1}
        [[ ! -f $PURGE_FX/inspect-fail ]] || exit 1
        if [[ ! -f $PURGE_FX/volumes/$name ]]; then echo "No such volume: $name" >&2; exit 1; fi
        cat "$PURGE_FX/volumes/$name" ;;
    'volume rm')
        [[ $3 == -- && $# == 4 ]] || exit 92
        [[ ! -f $PURGE_FX/remove-fail ]] || exit 1
        case $4 in
            rpg-t-${PURGE_TEST_ID:-alpha}_meta|aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa)
                rm -- "$PURGE_FX/volumes/$4" ;;
            *) exit 93 ;;
        esac ;;
    *) exit 94 ;;
esac
SHIM
chmod +x "$WORK/bin/docker"
export PATH=$WORK/bin:$PATH
new_case() {
    rm -rf -- "$PURGE_FX"
    mkdir -p "$TENANT_STATE_DIR/retired/alpha.tls" "$TENANT_STATE_DIR/env" \
        "$TENANT_STATE_DIR/volumes" "$TENANT_STATE_DIR/history" "$TENANT_BACKUP_ROOT/alpha/meta" \
        "$TENANT_BACKUP_ROOT/beta/meta" "$TENANT_BACKUP_ROOT/runs" "$TENANT_WATCH_DIR" "$PURGE_FX/volumes"
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\ntenant-beta\t/beta\trpg-t-beta\trpgt-beta\t22000\n' > "$TENANT_STATE_DIR/tenants.tsv"
    printf '# PASSWORD: encrypted\n' > "$TENANT_STATE_DIR/retired/alpha.env"
    printf 'age-encryption.org/v1\nY2lwaGVydGV4dA==\n' > "$TENANT_STATE_DIR/retired/alpha.secrets.age"
    printf 'beta-secret-marker\n' > "$TENANT_STATE_DIR/env/beta.env"
    printf 'age-encryption.org/v1\nY2lwaGVydGV4dA==\n' > "$TENANT_STATE_DIR/retired/alpha.tls/tls.key.age"
    printf 'image-history\n' > "$TENANT_STATE_DIR/history/alpha.tsv"
    printf 'time\tredis\tREDIS_PASSWORD\trotated\tok\n' > "$TENANT_STATE_DIR/history/alpha.secrets.tsv"
    export TENANT_RUNTIME_DIR=$PURGE_FX/runtime
    mkdir -p "$TENANT_RUNTIME_DIR/alpha/tls"
    chmod 700 "$TENANT_RUNTIME_DIR"
    printf 'runtime-key\n' > "$TENANT_RUNTIME_DIR/alpha/tls/tls.key"
    mkdir -m 700 "$TENANT_RUNTIME_DIR/alpha/secrets"
    printf 'runtime-password\n' > "$TENANT_RUNTIME_DIR/alpha/secrets/REDIS_PASSWORD"
    chmod 400 "$TENANT_RUNTIME_DIR/alpha/secrets/REDIS_PASSWORD"
    printf '%064d\n' 0 | tr 0 a > "$TENANT_STATE_DIR/volumes/alpha.anonymous"
    printf '%064d\n' 0 | tr 0 b > "$TENANT_STATE_DIR/volumes/beta.anonymous"
    printf 'rpg-t-alpha\n' > "$PURGE_FX/volumes/rpg-t-alpha_meta"
    printf 'anonymous|\n' > "$PURGE_FX/volumes/$(printf '%064d' 0 | tr 0 a)"
    printf 'rpg-t-beta\n' > "$PURGE_FX/volumes/rpg-t-beta_meta"
    printf 'rpg-main\n' > "$PURGE_FX/volumes/rpg-main_meta"
    printf 'anonymous|\n' > "$PURGE_FX/volumes/$(printf '%064d' 0 | tr 0 b)"
    printf 'alpha-player-data\n' > "$TENANT_BACKUP_ROOT/alpha/meta/meta.dump"
    printf 'beta-player-data\n' > "$TENANT_BACKUP_ROOT/beta/meta/meta.dump"
    printf 'alpha-watch\n' > "$TENANT_WATCH_DIR/alpha.targets"
    printf 'beta-watch\n' > "$TENANT_WATCH_DIR/beta.targets"
    printf '[{"targets":["127.0.0.1:20001"],"labels":{"tenant":"alpha"}}]\n' > "$TENANT_WATCH_DIR/alpha.json"
    printf '[{"targets":["127.0.0.1:20101"],"labels":{"tenant":"beta"}}]\n' > "$TENANT_WATCH_DIR/beta.json"
    printf 'tenant\tstep\tresult\toffsite_set_id\tlocal_dumps\tlog_file\nalpha\toffsite\tsuccess\t20261215T010203Z\tmeta/a.dump\talpha/logs/a.log\nbeta\toffsite\tsuccess\t20261215T020304Z\tmeta/b.dump\tbeta/logs/b.log\n' > "$TENANT_BACKUP_ROOT/runs/run.tsv"
    : > "$TENANT_BACKUP_ROOT/.backup-tenants.lock"
    python3 - "$PURGE_FX/export" <<'PY'
import hashlib, json, pathlib, sys
p = pathlib.Path(sys.argv[1]); p.mkdir()
entries = []
for name in ('meta.dump', 'meta.sql', 'gamestate.dump', 'gamestate.sql'):
    b = ('fixture ' + name).encode(); (p / name).write_bytes(b)
    entries.append(dict(name=name, bytes=len(b), sha256=hashlib.sha256(b).hexdigest()))
(p / 'manifest.json').write_text(json.dumps(dict(schema='rpg-mmo.tenant-export/1', tenant_id='alpha', files=entries)))
(p / 'SHA256SUMS').write_text(''.join(hashlib.sha256(f.read_bytes()).hexdigest() + '  ' + f.name + '\n' for f in sorted(p.iterdir()) if f.name != 'SHA256SUMS'))
PY
}
run() {
    STATUS=0
    bash "$DEPLOY/tenant/tenant.sh" purge "${PURGE_TEST_ID:-alpha}" "$@" > "$WORK/stdout" 2> "$WORK/stderr" || STATUS=$?
}
snapshot() {
    python3 - "$PURGE_FX" <<'PY'
import hashlib, pathlib, sys
p = pathlib.Path(sys.argv[1])
for f in sorted(p.rglob('*')):
    if f.name == 'docker.log': continue
    print(str(f.relative_to(p)), hashlib.sha256(f.read_bytes()).hexdigest() if f.is_file() else 'directory')
PY
}
isolated() {
    [[ -f $TENANT_STATE_DIR/env/beta.env && -f $TENANT_STATE_DIR/volumes/beta.anonymous &&
       -f $TENANT_BACKUP_ROOT/beta/meta/meta.dump && -f $TENANT_WATCH_DIR/beta.targets && -f $TENANT_WATCH_DIR/beta.json &&
       -f $PURGE_FX/volumes/rpg-t-beta_meta && -f $PURGE_FX/volumes/rpg-main_meta &&
       -f $PURGE_FX/volumes/$(printf '%064d' 0 | tr 0 b) ]] || return 1
    grep -q '^tenant-beta' "$TENANT_STATE_DIR/tenants.tsv" || return 1
    grep -q '^beta' "$TENANT_BACKUP_ROOT/runs/run.tsv" || return 1
    ! grep -E 'volume (rm|inspect).*rpg-(t-beta|main)|^compose |prune|^aws |^s3 ' "$PURGE_FX/docker.log"
}
refusal() {
    local mode=$1 before
    new_case || return 1
    case $mode in
        running) echo rpgt-alpha-running > "$PURGE_FX/containers" ;;
        stopped) echo rpgt-alpha-exited > "$PURGE_FX/containers" ;;
        registered) printf 'tenant-alpha\t/a\trpg-t-alpha\trpgt-alpha\t21000\n' >> "$TENANT_STATE_DIR/tenants.tsv" ;;
        active-env) echo active > "$TENANT_STATE_DIR/env/alpha.env" ;;
        missing-proof|both-proofs|bad-waiver) ;;
        unknown) rm -rf "$TENANT_STATE_DIR/retired/alpha.env" "$TENANT_STATE_DIR/retired/alpha.secrets.age" "$TENANT_STATE_DIR/retired/alpha.tls" "$TENANT_STATE_DIR/volumes/alpha.anonymous" ;;
        other-tenant) sed -i 's/"alpha"/"beta"/' "$PURGE_FX/export/manifest.json" ;;
        tampered) sed -i 's/fixture/changed/' "$PURGE_FX/export/meta.dump" ;;
        missing-file) rm "$PURGE_FX/export/gamestate.sql" ;;
        checksums) echo malformed > "$PURGE_FX/export/SHA256SUMS" ;;
        manifest-hash) echo ' ' >> "$PURGE_FX/export/manifest.json" ;;
        docker-fail|list-fail|inspect-fail) touch "$PURGE_FX/$mode" ;;
        relabelled) echo 'anonymous|rpg-t-beta' > "$PURGE_FX/volumes/$(printf '%064d' 0 | tr 0 a)" ;;
        corrupt-ledger) echo invalid >> "$TENANT_STATE_DIR/volumes/alpha.anonymous" ;;
    esac
    before=$(snapshot) || return 1
    case $mode in
        missing-proof) run --apply ;;
        both-proofs) run --waiver approval --export-manifest "$PURGE_FX/export/manifest.json" --apply ;;
        bad-waiver) run --waiver '../bad waiver' --apply ;;
        *) run --export-manifest "$PURGE_FX/export/manifest.json" --apply ;;
    esac
    [[ $STATUS == 1 && $(snapshot) == "$before" ]] || return 1
    [[ ! -f $PURGE_FX/docker.log ]] || ! grep -q 'volume rm' "$PURGE_FX/docker.log"
}
happy() {
    local mode=$1 before
    new_case || return 1
    before=$(snapshot) || return 1
    case $mode in
        export) run --export-manifest "$PURGE_FX/export/manifest.json" --apply --json ;;
        waiver) run --waiver TICKET-594:approved --apply --json ;;
        dry) run --export-manifest "$PURGE_FX/export/manifest.json" --json ;;
    esac
    [[ $STATUS == 0 ]] || { cat "$WORK/stderr"; return 1; }
    if [[ $mode == dry ]]; then
        [[ $(snapshot) == "$before" ]] || return 1
        ! grep -q 'volume rm' "$PURGE_FX/docker.log" || return 1
    else
        [[ ! -e $TENANT_STATE_DIR/retired/alpha.env && ! -e $TENANT_STATE_DIR/retired/alpha.tls &&
           ! -e $TENANT_STATE_DIR/retired/alpha.secrets.age && ! -e $TENANT_RUNTIME_DIR/alpha &&
           -f $TENANT_STATE_DIR/history/alpha.secrets.tsv &&
           ! -e $TENANT_STATE_DIR/volumes/alpha.anonymous && ! -e $TENANT_BACKUP_ROOT/alpha &&
           ! -e $TENANT_WATCH_DIR/alpha.targets && ! -e $TENANT_WATCH_DIR/alpha.json && ! -e $PURGE_FX/volumes/rpg-t-alpha_meta &&
           ! -e $PURGE_FX/volumes/$(printf '%064d' 0 | tr 0 a) &&
           -f $TENANT_STATE_DIR/history/alpha.tsv ]] || return 1
        ! grep -q '^alpha' "$TENANT_BACKUP_ROOT/runs/run.tsv" || return 1
    fi
    python3 - "$WORK/stdout" "$mode" <<'PY'
import json, pathlib, sys
p = json.loads(pathlib.Path(sys.argv[1]).read_text()); mode = sys.argv[2]
assert p['tenant_id'] == 'alpha' and p['state'] == ('planned' if mode == 'dry' else 'purged')
if mode == 'waiver': assert p['proof'] == {'waiver_id': 'TICKET-594:approved'}
else: assert len(p['proof']['sha256']) == 64
assert len(p['off_host_sets']) == 1
s = p['off_host_sets'][0]
assert s['set_id'] == '20261215T010203Z' and s['deleted'] is False
assert s['current_expiry_eligible_at'] == '2027-01-20T00:00:00Z'
assert s['noncurrent_expiry_eligible_at'] == '2027-01-27T00:00:00Z'
if mode != 'dry':
    assert json.loads(pathlib.Path(p['record_path']).read_text()) == p
    assert all(v['status'] == 'removed' for v in p['named_volumes'] + p['anonymous_volumes'])
assert not any(s in json.dumps(p) for s in ('alpha-secret-marker', 'beta-secret-marker', 'TLS-PRIVATE-marker', 'player-data'))
PY
    [[ $? == 0 ]] && isolated
}
retry_failure() {
    new_case || return 1
    touch "$PURGE_FX/remove-fail"
    run --waiver approval --apply --json
    [[ $STATUS == 1 && -f $TENANT_STATE_DIR/retired/alpha.env && -f $TENANT_STATE_DIR/purged/alpha.json ]] || return 1
    grep -q 'incomplete' "$TENANT_STATE_DIR/purged/alpha.json" || return 1
    rm "$PURGE_FX/remove-fail"
    run --waiver approval --apply --json
    [[ $STATUS == 0 && ! -e $TENANT_STATE_DIR/retired/alpha.env ]] && isolated
}
backup_lock_refusal() {
    if [[ $FLOCK_AVAILABLE == 0 ]]; then
        printf '    SKIP flock unavailable on this host\n'
        return 0
    fi
    local before status
    new_case || return 1
    before=$(snapshot) || return 1
    ( exec 8>> "$TENANT_BACKUP_ROOT/.backup-tenants.lock"
      flock -n 8 || exit 90
      run --waiver approval --apply --json
      printf '%s\n' "$STATUS" > "$WORK/lock-status" )
    status=$(cat "$WORK/lock-status") || return 1
    [[ $status == 1 && $(snapshot) == "$before" ]] || return 1
    grep -Fq 'A tenant backup run is active' "$WORK/stderr" || return 1
    ! grep -q 'volume rm' "$PURGE_FX/docker.log"
}
header_named_tenant() {
    new_case || return 1
    export PURGE_TEST_ID=tenant
    mv "$TENANT_STATE_DIR/retired/alpha.env" "$TENANT_STATE_DIR/retired/tenant.env" || return 1
    mv "$TENANT_STATE_DIR/retired/alpha.secrets.age" "$TENANT_STATE_DIR/retired/tenant.secrets.age" || return 1
    mv "$TENANT_STATE_DIR/retired/alpha.tls" "$TENANT_STATE_DIR/retired/tenant.tls" || return 1
    mv "$TENANT_RUNTIME_DIR/alpha" "$TENANT_RUNTIME_DIR/tenant" || return 1
    mv "$TENANT_STATE_DIR/volumes/alpha.anonymous" "$TENANT_STATE_DIR/volumes/tenant.anonymous" || return 1
    mv "$TENANT_BACKUP_ROOT/alpha" "$TENANT_BACKUP_ROOT/tenant" || return 1
    mv "$TENANT_WATCH_DIR/alpha.targets" "$TENANT_WATCH_DIR/tenant.targets" || return 1
    mv "$TENANT_WATCH_DIR/alpha.json" "$TENANT_WATCH_DIR/tenant.json" || return 1
    mv "$PURGE_FX/volumes/rpg-t-alpha_meta" "$PURGE_FX/volumes/rpg-t-tenant_meta" || return 1
    printf 'rpg-t-tenant\n' > "$PURGE_FX/volumes/rpg-t-tenant_meta"
    sed -i 's/^alpha\t/tenant\t/' "$TENANT_BACKUP_ROOT/runs/run.tsv"
    local before
    before=$(snapshot) || return 1
    run --waiver header-proof --json
    [[ $STATUS == 0 && $(snapshot) == "$before" ]] || return 1
    run --waiver header-proof --apply --json
    [[ $STATUS == 0 ]] || { cat "$WORK/stderr"; return 1; }
    python3 - "$TENANT_BACKUP_ROOT/runs/run.tsv" "$WORK/stdout" "$TENANT_STATE_DIR" <<'PY'
import json, pathlib, sys
rows = pathlib.Path(sys.argv[1]).read_text().splitlines()
assert rows[0] == 'tenant\tstep\tresult\toffsite_set_id\tlocal_dumps\tlog_file'
assert len(rows) == 2 and rows[1].startswith('beta\t')
record = json.loads(pathlib.Path(sys.argv[2]).read_text())
assert record['tenant_id'] == 'tenant' and record['state'] == 'purged'
assert [s['set_id'] for s in record['off_host_sets']] == ['20261215T010203Z']
assert not (pathlib.Path(sys.argv[3]) / 'retired/tenant.env').exists()
PY
    [[ $? == 0 && ! -e $TENANT_BACKUP_ROOT/tenant && ! -e $PURGE_FX/volumes/rpg-t-tenant_meta ]] && isolated
}
reprovisioned_id() {
    new_case || return 1
    run --waiver first-cycle --apply --json
    [[ $STATUS == 0 ]] || return 1
    cp "$TENANT_STATE_DIR/purged/alpha.json" "$WORK/first-record.json" || return 1
    # Retired state from a second provision/deprovision cycle proves reuse.
    printf 'second-cycle-secret\n' > "$TENANT_STATE_DIR/retired/alpha.env"
    printf 'rpg-t-alpha\n' > "$PURGE_FX/volumes/rpg-t-alpha_meta"
    printf 'alpha\toffsite\tsuccess\t20261215T040506Z\tmeta/new.dump\talpha/new.log\n' >> "$TENANT_BACKUP_ROOT/runs/run.tsv"
    local before
    before=$(snapshot) || return 1
    run --waiver second-cycle --json
    [[ $STATUS == 0 && $(snapshot) == "$before" ]] || return 1
    run --waiver second-cycle --apply --json
    [[ $STATUS == 0 ]] || { cat "$WORK/stderr"; return 1; }
    python3 - "$TENANT_STATE_DIR/purged" "$WORK/first-record.json" <<'PY'
import json, pathlib, sys
root = pathlib.Path(sys.argv[1]); archives = list(root.glob('alpha.*.json'))
assert len(archives) == 1
assert archives[0].read_bytes() == pathlib.Path(sys.argv[2]).read_bytes()
record = json.loads((root / 'alpha.json').read_text())
assert record['state'] == 'purged' and record['proof'] == {'waiver_id': 'second-cycle'}
assert [s['set_id'] for s in record['off_host_sets']] == ['20261215T040506Z']
assert pathlib.Path(record['archive_previous']) == archives[0]
PY
    [[ $? == 0 ]] || return 1
    before=$(snapshot) || return 1
    run --waiver already-purged --apply --json
    [[ $STATUS == 1 && $(snapshot) == "$before" ]] && isolated
}
volume_results() {
    new_case || return 1
    # An already-gone ledger volume must not be claimed as removed by purge.
    rm "$PURGE_FX/volumes/$(printf '%064d' 0 | tr 0 a)" || return 1
    run --waiver exact-volume-results --apply --json
    [[ $STATUS == 0 ]] || return 1
    python3 - "$WORK/stdout" <<'PY'
import json, pathlib, sys
record = json.loads(pathlib.Path(sys.argv[1]).read_text())
assert record['named_volumes'] == [{'name': 'rpg-t-alpha_meta', 'status': 'removed'}]
assert record['anonymous_volumes'] == [{'name': 'a' * 64, 'status': 'absent'}]
assert json.loads(pathlib.Path(record['record_path']).read_text()) == record
PY
    [[ $? == 0 ]] && isolated
}
tombstone_proof() {
    new_case || return 1
    rm -- "$TENANT_STATE_DIR/retired/alpha.env" || return 1
    printf 'schema=rpg-mmo.retired-env-pruned/1\ntenant_id=alpha\nretired_at=2026-11-01T00:00:00Z\npruned_at=2026-12-02T00:00:00Z\ndays=30\n' > "$TENANT_STATE_DIR/retired/alpha.env.pruned"
    chmod 600 "$TENANT_STATE_DIR/retired/alpha.env.pruned"
    run --waiver tombstone-proof --apply --json
    [[ $STATUS == 0 && ! -e "$TENANT_STATE_DIR/retired/alpha.env.pruned" ]] || return 1
    grep -q '"state":"purged"' "$WORK/stdout"
}
# ADR 0004 section 3 erasure: ANALYTICS_PLAYER_KEY lives only in the encrypted
# store (and the tmpfs runtime file while the stack runs). Purge must leave no
# file that holds the key or its ciphertext, so every pseudonym becomes
# unlinkable. purge-tenant.sh needs no analytics-specific code for this.
analytics_key_erased() {
    local key cipher
    new_case || return 1
    key=$(openssl rand -hex 32)
    cipher=$(printf 'ANALYTICS_PLAYER_KEY=%s\nREDIS_PASSWORD=alpha-secret-marker\n' "$key" | base64 | tr -d '\n')
    printf 'age-encryption.org/v1\n%s\n' "$cipher" > "$TENANT_STATE_DIR/retired/alpha.secrets.age"
    printf '%s' "$key" > "$TENANT_RUNTIME_DIR/alpha/secrets/ANALYTICS_PLAYER_KEY"
    chmod 400 "$TENANT_RUNTIME_DIR/alpha/secrets/ANALYTICS_PLAYER_KEY"
    # Positive control: the scan finds both forms before purge.
    grep -rlF -- "$cipher" "$PURGE_FX" > /dev/null && grep -rlF -- "$key" "$PURGE_FX" > /dev/null || return 1
    run --waiver analytics-erasure --apply --json
    [[ $STATUS == 0 ]] || { cat "$WORK/stderr"; return 1; }
    [[ ! -e $TENANT_STATE_DIR/retired/alpha.secrets.age && ! -e $TENANT_RUNTIME_DIR/alpha ]] || return 1
    ! grep -rlF -- "$key" "$PURGE_FX" "$WORK/stdout" "$WORK/stderr" && ! grep -rlF -- "$cipher" "$PURGE_FX" && isolated
}
# Default runtime root (TENANT_RUNTIME_DIR unset, here empty): purge removes the
# tenant from the per-account root <prefix>-<uid> and from the legacy shared
# root <prefix> it may still have files in, and leaves other tenants there.
legacy_runtime_purged() {
    local prefix uid
    new_case || return 1
    # The uid purge-state.py uses (os.geteuid), not `id -u`: a calling harness
    # such as tenant_test.sh puts a fake-root `id` on PATH.
    uid=$(python3 -c 'import os; print(os.geteuid())') || return 1
    prefix=$PURGE_FX/shm/rpg-mmo-tenants
    mkdir -p "$PURGE_FX/shm" && mv "$TENANT_RUNTIME_DIR" "$prefix" || return 1
    mkdir -m 700 "$prefix-$uid" && mkdir -p "$prefix-$uid/alpha/secrets" "$prefix/beta" || return 1
    printf 'runtime-password\n' > "$prefix-$uid/alpha/secrets/REDIS_PASSWORD"
    printf 'beta-runtime\n' > "$prefix/beta/keep"
    export TENANT_RUNTIME_DIR='' TENANT_RUNTIME_DEFAULT_PREFIX=$prefix
    run --waiver legacy-runtime --apply --json
    [[ $STATUS == 0 ]] || { cat "$WORK/stderr"; return 1; }
    [[ ! -e $prefix/alpha && ! -e $prefix-$uid/alpha && -f $prefix/beta/keep ]] || return 1
    grep -Fq "\"path\": \"$prefix/alpha\"" "$TENANT_STATE_DIR/purged/alpha.json" && isolated
}
cases=0 failures=0
check() {
    local label=$1; shift; cases=$((cases+1))
    if ( "$@" ); then printf '%02d PASS %s\n' "$cases" "$label"
    else printf '%02d FAIL %s\n' "$cases" "$label"; failures=$((failures+1)); fi
}
for mode in running stopped registered active-env missing-proof both-proofs bad-waiver unknown other-tenant tampered missing-file checksums manifest-hash docker-fail list-fail inspect-fail relabelled corrupt-ledger; do
    check "$mode refuses with exit 1, no deletion or persistent state changes" refusal "$mode"
done
check 'verified export removes only this tenant and records lifecycle expiry without secrets' happy export
check 'waiver is recorded exactly and tenant/main isolation holds' happy waiver
check 'default dry run produces JSON and changes nothing' happy dry
check 'failed volume deletion leaves an incomplete record and can be retried' retry_failure
check 'backup run lock refuses apply without changing state' backup_lock_refusal
check 'tenant id tenant preserves the run-manifest header and other rows' header_named_tenant
check 'reprovisioned id archives its prior record on apply and can be purged again' reprovisioned_id
check 'each volume records removed or absent from its inspect result' volume_results
check 'purge accepts a retired env tombstone as proof and removes it' tombstone_proof
check 'purge --apply leaves no file holding ANALYTICS_PLAYER_KEY or its ciphertext' analytics_key_erased
check 'default runtime root: purge removes the per-account and the legacy shared copy, keeps other tenants' legacy_runtime_purged
if ((failures != 0 || cases == 0)); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
