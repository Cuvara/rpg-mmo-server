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
        [[ $project == rpg-t-alpha ]] || exit 90
        [[ ! -f $PURGE_FX/docker-fail ]] || exit 1
        [[ ! -f $PURGE_FX/containers ]] || cat "$PURGE_FX/containers" ;;
    'volume ls')
        [[ $project == rpg-t-alpha ]] || exit 91
        [[ ! -f $PURGE_FX/list-fail ]] || exit 1
        [[ ! -f $PURGE_FX/volumes/rpg-t-alpha_meta ]] || echo rpg-t-alpha_meta ;;
    'volume inspect')
        name=${@: -1}
        [[ ! -f $PURGE_FX/inspect-fail ]] || exit 1
        if [[ ! -f $PURGE_FX/volumes/$name ]]; then echo "No such volume: $name" >&2; exit 1; fi
        cat "$PURGE_FX/volumes/$name" ;;
    'volume rm')
        [[ $3 == -- && $# == 4 ]] || exit 92
        [[ ! -f $PURGE_FX/remove-fail ]] || exit 1
        case $4 in
            rpg-t-alpha_meta|aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa)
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
    printf 'PASSWORD=alpha-secret-marker\n' > "$TENANT_STATE_DIR/retired/alpha.env"
    printf 'beta-secret-marker\n' > "$TENANT_STATE_DIR/env/beta.env"
    printf 'TLS-PRIVATE-marker\n' > "$TENANT_STATE_DIR/retired/alpha.tls/tls.key"
    printf 'image-history\n' > "$TENANT_STATE_DIR/history/alpha.tsv"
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
    bash "$DEPLOY/tenant/tenant.sh" purge alpha "$@" > "$WORK/stdout" 2> "$WORK/stderr" || STATUS=$?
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
       -f $TENANT_BACKUP_ROOT/beta/meta/meta.dump && -f $TENANT_WATCH_DIR/beta.targets &&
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
        unknown) rm -rf "$TENANT_STATE_DIR/retired/alpha.env" "$TENANT_STATE_DIR/retired/alpha.tls" "$TENANT_STATE_DIR/volumes/alpha.anonymous" ;;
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
           ! -e $TENANT_STATE_DIR/volumes/alpha.anonymous && ! -e $TENANT_BACKUP_ROOT/alpha &&
           ! -e $TENANT_WATCH_DIR/alpha.targets && ! -e $PURGE_FX/volumes/rpg-t-alpha_meta &&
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
if mode != 'dry': assert json.loads(pathlib.Path(p['record_path']).read_text()) == p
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
if ((failures != 0 || cases == 0)); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
