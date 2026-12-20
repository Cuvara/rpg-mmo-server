#!/usr/bin/env bash
# Offline customer-export contract. No Docker daemon or real tenant is used.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export FX=$WORK/fx
mkdir -p "$WORK/bin"
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >> "$FX/docker.log"
case $1 in
    inspect)
        container=${@: -1}
        case $container in
            custom-alpha-postgres|custom-alpha-postgres-game|custom-alpha-nakama|custom-alpha-gameserver|custom-alpha-gateway) ;;
            *) exit 90 ;;
        esac
        case $3 in
            *Config.Image*) printf 'fixture/%s:1\n' "${container#custom-alpha-}" ;;
            *State.Running*)
                if [[ $container == "${UNHEALTHY_CONTAINER:-}" ]]; then echo 'true unhealthy'
                else echo 'true healthy'; fi ;;
            *) exit 91 ;;
        esac
        exit 0 ;;
    exec) shift ;;
    *) exit 92 ;;
esac
stdin=0 user=0 database=0
[[ ${1:-} != -i ]] || { stdin=1; shift; }
while [[ ${1:-} == -e ]]; do
    case $2 in PGUSER) user=1 ;; PGDATABASE) database=1 ;; *) exit 93 ;; esac
    shift 2
done
container=$1; shift
case $container in
    custom-alpha-postgres) expected_user=alpha-meta-user; expected_db=alpha-meta-db; kind=meta ;;
    custom-alpha-postgres-game) expected_user=alpha-game-user; expected_db=alpha-game-db; kind=gamestate ;;
    *) exit 94 ;;
esac
if [[ $1 != pg_restore ]]; then
    [[ $user == 1 && $database == 1 && ${PGUSER:-} == "$expected_user" && ${PGDATABASE:-} == "$expected_db" ]] || exit 95
fi
case $1 in
    pg_dump)
        if [[ ${2:-} == --version ]]; then echo 'pg_dump (PostgreSQL) 16.6'; exit 0; fi
        [[ " $* " == *' --no-owner '* && " $* " == *' --no-privileges '* ]] || exit 96
        if [[ ${FAIL_DUMP:-} == "$kind" ]]; then
            printf 'partial archive\n'
            echo 'pg_dump: fixture database read failed' >&2
            # Only the selected tenant container can produce diagnostics.
            for key in POSTGRES_PASSWORD JWT_SECRET MINIO_SECRET_KEY; do
                printf 'credential=%s\n' "alpha-$key-secret" >&2
            done
            exit 1
        fi
        case ${2:-} in
            -Fc)
                printf 'PGDMP synthetic %s selected-player-data\n' "$kind"
                if [[ $kind == meta ]]; then
                    printf 'SCHEMA console_user console_audit_log\n'
                    [[ " $* " == *' --exclude-table-data=public.console_user '* ]] ||
                        printf 'ROW console_user CONSOLE-CREDENTIAL-marker\n'
                    [[ " $* " == *' --exclude-table-data=public.console_audit_log '* ]] ||
                        printf 'ROW console_audit_log CONSOLE-AUDIT-marker\n'
                fi ;;
            *) exit 97 ;;
        esac ;;
    pg_restore)
        [[ $stdin == 1 ]] || exit 98
        archive=$(cat)
        [[ ${archive%%$'\n'*} == "PGDMP synthetic $kind selected-player-data" ]] || exit 99
        case "$*" in
            'pg_restore --list')
                [[ ${FAIL_RESTORE_LIST:-} != "$kind" ]] || exit 1
                if [[ ${EMPTY_RESTORE_LIST:-0} == 1 ]]; then echo '; archive comments only'
                else printf '; archive contents\n1; 1259 1 TABLE public selected_players\n'; fi ;;
            'pg_restore --no-owner --no-privileges -f -')
                if [[ ${FAIL_RENDER:-} == "$kind" ]]; then
                    echo 'pg_restore: fixture SQL rendering failed' >&2; exit 1
                fi
                printf -- '-- synthetic %s\nCREATE TABLE selected_players (id integer);\nINSERT INTO selected_players VALUES (7);\n' "$kind"
                if [[ $kind == meta ]]; then
                    printf 'CREATE TABLE console_user (value text);\nCREATE TABLE console_audit_log (value text);\n'
                    for table in console_user console_audit_log; do
                        while IFS= read -r row; do
                            [[ $row != "ROW $table "* ]] ||
                                printf "INSERT INTO %s VALUES ('%s');\n" "$table" "${row#ROW "$table" }"
                        done <<< "$archive"
                    done
                fi ;;
            *) exit 98 ;;
        esac ;;
    psql)
        [[ ${@: -1} == 'SHOW server_version' ]] || exit 100
        if [[ ${FAIL_VERSION:-} == "$kind" ]]; then echo 'psql: fixture version query failed' >&2; exit 1; fi
        echo 16.6 ;;
    *) exit 101 ;;
esac
SHIM
# Freeze only the export timestamp so collision refusal is deterministic.
REAL_DATE=$(type -P date)
export REAL_DATE
cat > "$WORK/bin/date" <<'SHIM'
#!/usr/bin/env bash
if [[ $* == '-u +%Y%m%dT%H%M%SZ' ]]; then echo 20261215T010203Z
else exec "$REAL_DATE" "$@"; fi
SHIM
chmod +x "$WORK/bin/docker" "$WORK/bin/date"
export PATH=$WORK/bin:$PATH
export TENANT_STATE_DIR=$FX/state TENANT_EXPORT_ROOT=$FX/exports TENANT_LOCK_TIMEOUT=0
unset TENANT_ENVIRONMENTS_TSV TENANT_ENV_EXAMPLE TENANT_PREFLIGHT
NAMES=(meta.dump meta.sql gamestate.dump gamestate.sql manifest.json SHA256SUMS)
SECRET_KEYS=(POSTGRES_PASSWORD POSTGRES_ADMIN_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD
    REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY
    GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY MINIO_ROOT_USER MINIO_ROOT_PASSWORD MINIO_ACCESS_KEY MINIO_SECRET_KEY)
new_case() {
    rm -rf -- "$FX"
    mkdir -p "$FX/state/env" "$FX/state/tls/alpha"
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$FX/state/tenants.tsv"
    local id key ports='' port
    for port in {21000..21017}; do ports+=${ports:+,}$port; done
    for id in alpha beta; do
        printf 'tenant-%s\t/fixture/%s\trpg-t-%s\tcustom-%s\t%s\n' "$id" "$id" "$id" "$id" "$ports" >> "$FX/state/tenants.tsv"
        printf 'POSTGRES_USER=%s-meta-user\nPOSTGRES_DB=%s-meta-db\nPOSTGRES_GAME_USER=%s-game-user\nPOSTGRES_GAME_DB=%s-game-db\n' "$id" "$id" "$id" "$id" > "$FX/state/env/$id.env"
        for key in "${SECRET_KEYS[@]}"; do printf '# %s: encrypted in state/secrets/%s.env.age\n' "$key" "$id" >> "$FX/state/env/$id.env"; done
        mkdir -p "$FX/state/secrets"
        printf 'age-encryption.org/v1\nY2lwaGVydGV4dA==\n' > "$FX/state/secrets/$id.env.age"
        printf 'IGNORED=$(touch "%s/env-was-sourced")\n' "$FX" >> "$FX/state/env/$id.env"
    done
    printf 'age-encryption.org/v1\nY2lwaGVydGV4dA==\n' > "$FX/state/tls/alpha/tls.key.age"
    printf 'AGE-SECRET-KEY-marker\n' > "$FX/identity"
    export SOPS_AGE_KEY_FILE=$FX/identity
    unset FAIL_DUMP FAIL_RESTORE_LIST FAIL_RENDER FAIL_VERSION UNHEALTHY_CONTAINER EMPTY_RESTORE_LIST
    OUT_DIR=$TENANT_EXPORT_ROOT/alpha/20261215T010203Z
}
run() {
    STATUS=0
    bash "$DEPLOY/tenant/tenant.sh" export "$@" > "$FX/stdout" 2> "$FX/stderr" || STATUS=$?
}
no_leaks() {
    local id key value
    local -a targets=("$FX/stdout" "$FX/stderr")
    [[ ! -f $FX/docker.log ]] || targets+=("$FX/docker.log")
    [[ ! -d $OUT_DIR ]] || targets+=("$OUT_DIR")
    for id in alpha beta; do
        for key in "${SECRET_KEYS[@]}"; do
            ! grep -rFq -- "$id-$key-secret" "${targets[@]}" || return 1
        done
    done
    for value in beta TLS-PRIVATE-KEY-marker AGE-SECRET-KEY-marker CONSOLE-CREDENTIAL-marker CONSOLE-AUDIT-marker "$FX/identity" "$FX/state/env"; do
        ! grep -rFq -- "$value" "${targets[@]}" || return 1
    done
    [[ ! -e $FX/env-was-sourced ]] || return 1
    if [[ -f $FX/docker.log ]]; then
        ! grep -Eq 'PGPASSWORD|PASSWORD=|alpha-(meta|game)-(user|db)|redis|compose| run ' "$FX/docker.log" || return 1
    fi
}
dry_run() {
    new_case; run alpha
    [[ $STATUS == 0 && ! -e $TENANT_EXPORT_ROOT && ! -e $FX/docker.log ]] || return 1
    grep -Fq 'PLAN_COMPLETE tenant=alpha' "$FX/stdout" && no_leaks
}
validate_manifest() {
    # json.load rejects extra output and validates types, hashes and byte counts.
    python3 - "$OUT_DIR/manifest.json" <<'PY'
import hashlib, json, pathlib, sys
p = pathlib.Path(sys.argv[1])
m = json.loads(p.read_text())
assert m['schema'] == 'rpg-mmo.tenant-export/1'
assert m['tenant_id'] == 'alpha'
assert m['created_at'] == '2026-12-15T01:02:03Z'
assert m['versions'] == {
    'postgres_meta_server': '16.6', 'postgres_game_server': '16.6',
    'pg_dump': 'pg_dump (PostgreSQL) 16.6',
    **{k + '_image': 'fixture/' + k + ':1' for k in ('nakama', 'gameserver', 'gateway')}}
assert set(m['excluded']) == {'redis', 'secrets', 'tls', 'object-storage', 'nakama-console-users'}
expected = {'meta.dump', 'meta.sql', 'gamestate.dump', 'gamestate.sql'}
assert len(m['files']) == 4 and {f['name'] for f in m['files']} == expected
for f in m['files']:
    b = (p.parent / f['name']).read_bytes()
    assert type(f['bytes']) is int and f['bytes'] == len(b) > 0
    assert f['sha256'] == hashlib.sha256(b).hexdigest()
    assert f['database'] == f['name'].split('.')[0]
    assert f['format'] == ('custom' if f['name'].endswith('.dump') else 'plain')
PY
}
apply_export() {
    new_case; run alpha --apply
    [[ $STATUS == 0 && -d $OUT_DIR ]] || return 1
    [[ $(find "$OUT_DIR" -type f | wc -l) == 6 ]] || return 1
    local name
    for name in "${NAMES[@]}"; do [[ -s $OUT_DIR/$name ]] || return 1; done
    [[ $(wc -l < "$OUT_DIR/SHA256SUMS") == 5 ]] || return 1
    (cd -- "$OUT_DIR" && sha256sum -c SHA256SUMS) || return 1
    validate_manifest && no_leaks || return 1
    grep -Fq 'EXPORT_COMPLETE tenant=alpha' "$FX/stdout" || return 1
    [[ $(grep -c ' pg_dump -Fc ' "$FX/docker.log") == 2 &&
       $(grep -c ' pg_restore --no-owner --no-privileges -f -' "$FX/docker.log") == 2 &&
       $(grep -c ' pg_restore --list' "$FX/docker.log") == 2 ]]
}
console_credentials_excluded() {
    # Prove the fake archive/SQL renderer would leak both rows without filtering.
    new_case
    PGUSER=alpha-meta-user PGDATABASE=alpha-meta-db docker exec -e PGUSER -e PGDATABASE \
        custom-alpha-postgres pg_dump -Fc --no-owner --no-privileges > "$FX/unfiltered.dump" || return 1
    docker exec -i custom-alpha-postgres pg_restore --no-owner --no-privileges -f - \
        < "$FX/unfiltered.dump" > "$FX/unfiltered.sql" || return 1
    local marker table
    for marker in CONSOLE-CREDENTIAL-marker CONSOLE-AUDIT-marker; do
        grep -Fq "$marker" "$FX/unfiltered.dump" && grep -Fq "$marker" "$FX/unfiltered.sql" || return 1
    done
    new_case; run alpha --apply
    [[ $STATUS == 0 ]] || return 1
    for marker in CONSOLE-CREDENTIAL-marker CONSOLE-AUDIT-marker; do
        ! grep -Fq "$marker" "$OUT_DIR/meta.dump" "$OUT_DIR/meta.sql" || return 1
    done
    grep -Fxq 'SCHEMA console_user console_audit_log' "$OUT_DIR/meta.dump" || return 1
    for table in console_user console_audit_log; do
        grep -Fq "CREATE TABLE $table " "$OUT_DIR/meta.sql" || return 1
        [[ $(grep -Fc -- "--exclude-table-data=public.$table" "$FX/docker.log") == 1 ]] || return 1
        grep -F 'custom-alpha-postgres pg_dump -Fc ' "$FX/docker.log" |
            grep -Fq -- "--exclude-table-data=public.$table" || return 1
    done
    ! grep -F 'custom-alpha-postgres-game pg_dump -Fc ' "$FX/docker.log" |
        grep -Fq -- '--exclude-table-data=' || return 1
    validate_manifest && no_leaks
}
private_modes() {
    new_case; run alpha --apply
    [[ $STATUS == 0 ]] || return 1
    local private_view public_view path expected
    private_view=$(umask 077; stat -c %a "$OUT_DIR/meta.dump") || return 1
    public_view=$(umask 022; stat -c %a "$OUT_DIR/meta.dump") || return 1
    if [[ $private_view != "$public_view" ]]; then
        printf '    NOT_AVAILABLE: POSIX export modes; stat follows observer umask (%s vs %s)\n' "$private_view" "$public_view"
        return 0
    fi
    for path in "$TENANT_EXPORT_ROOT" "$TENANT_EXPORT_ROOT/alpha" "$OUT_DIR" "$OUT_DIR/"*; do
        expected=600; [[ ! -d $path ]] || expected=700
        [[ $(stat -c %a "$path") == "$expected" ]] || return 1
    done
}
json_summary() {
    local state=$1
    new_case
    if [[ $state == exported ]]; then run alpha --apply --json; else run alpha --json; fi
    [[ $STATUS == 0 ]] || return 1
    python3 - "$FX/stdout" "$state" "$OUT_DIR" <<'PY'
import json, pathlib, sys
s = json.loads(pathlib.Path(sys.argv[1]).read_text())
assert s['tenant_id'] == 'alpha' and s['state'] == sys.argv[2]
# Git Bash may render the same path using a Windows drive or /tmp prefix.
assert s['export_dir'].replace('\\', '/').endswith('/alpha/20261215T010203Z')
if s['state'] == 'planned':
    assert s['files'] == ['meta.dump', 'meta.sql', 'gamestate.dump', 'gamestate.sql', 'manifest.json', 'SHA256SUMS']
else:
    assert s['created_at'] == '2026-12-15T01:02:03Z' and s['manifest'] == 'manifest.json'
    p = pathlib.Path(sys.argv[3])
    m = json.loads((p / 'manifest.json').read_text())
    assert s['files'] == [{k: f[k] for k in ('name', 'bytes', 'sha256')} for f in m['files']]
PY
    [[ $? == 0 ]] || return 1
    if [[ $state == planned ]]; then
        [[ ! -e $TENANT_EXPORT_ROOT && ! -e $FX/docker.log ]] || return 1
        grep -Fq PLAN_COMPLETE "$FX/stderr" || return 1
    else grep -Fq EXPORT_COMPLETE "$FX/stderr" || return 1; fi
    no_leaks
}
failure_cleanup() {
    local mode=$1
    new_case
    case $mode in
        dump-meta) export FAIL_DUMP=meta ;;
        dump-game) export FAIL_DUMP=gamestate ;;
        list-meta) export FAIL_RESTORE_LIST=meta ;;
        list-game) export FAIL_RESTORE_LIST=gamestate ;;
        render-meta) export FAIL_RENDER=meta ;;
        render-game) export FAIL_RENDER=gamestate ;;
        version-meta) export FAIL_VERSION=meta ;;
        version-game) export FAIL_VERSION=gamestate ;;
        empty-list) export EMPTY_RESTORE_LIST=1 ;;
        unhealthy-meta) export UNHEALTHY_CONTAINER=custom-alpha-postgres ;;
        unhealthy-game) export UNHEALTHY_CONTAINER=custom-alpha-postgres-game ;;
    esac
    run alpha --apply
    [[ $STATUS == 1 && ! -e $OUT_DIR && ! -d $TENANT_STATE_DIR/.lock ]] || return 1
    if [[ $mode == unhealthy-* ]]; then
        grep -Fxq 'tenant: Export failed' "$FX/stderr" || return 1
        ! grep -Fq 'incomplete export removed' "$FX/stderr" || return 1
    else
        grep -Fxq 'tenant: Export failed; incomplete export removed' "$FX/stderr" || return 1
    fi
    no_leaks
}
dump_diagnostic() {
    failure_cleanup dump-meta || return 1
    grep -Fxq '[tenant-export] database diagnostic withheld (encrypted tenant)' "$FX/stderr"
}
unknown_tenant() {
    new_case; run unknown --apply
    [[ $STATUS == 1 && ! -e $TENANT_EXPORT_ROOT && ! -e $FX/docker.log ]] && no_leaks
}
bad_usage() {
    new_case; run "$@"
    [[ $STATUS == 2 && ! -e $TENANT_EXPORT_ROOT && ! -e $FX/docker.log ]]
}
existing_directory() {
    new_case
    mkdir -p "$OUT_DIR"
    printf 'preserve existing export\n' > "$OUT_DIR/sentinel"
    run alpha --apply
    [[ $STATUS == 1 && ! -e $FX/docker.log && $(find "$OUT_DIR" -type f | wc -l) == 1 ]] || return 1
    grep -Fxq 'preserve existing export' "$OUT_DIR/sentinel" && no_leaks
}
# Match the exporter's umask: Git Bash mkdir -m otherwise tries an unsupported
# permission adjustment when the requested mode differs from the inherited mask.
mkdir_private() { (umask 077; mkdir -m 700 -- "$@"); }
unsafe_parent() {
    local level=$1 path private_view public_view
    new_case
    path=$TENANT_EXPORT_ROOT
    if [[ $level == tenant ]]; then
        mkdir_private "$path" || return 1
        path=$path/alpha
    fi
    mkdir -m 755 -- "$path" || return 1
    private_view=$(umask 077; stat -c %a "$path") || return 1
    public_view=$(umask 022; stat -c %a "$path") || return 1
    if [[ $private_view != "$public_view" ]]; then
        printf '    NOT_AVAILABLE: unsafe-parent POSIX mode check; stat follows observer umask (%s vs %s)\n' "$private_view" "$public_view"
        return 0
    fi
    [[ $private_view == 755 ]] || return 1
    run alpha --apply
    [[ $STATUS == 1 && $(stat -c %a "$path") == 755 && ! -e $OUT_DIR && ! -e $FX/docker.log ]] || return 1
    [[ -z $(find "$path" -mindepth 1 -print -quit) ]] && no_leaks
}
symlink_parent() {
    local level=$1 path target
    new_case
    path=$TENANT_EXPORT_ROOT; target=$FX/symlink-target
    if [[ $level == tenant ]]; then
        mkdir_private "$path" || return 1
        path=$path/alpha
    fi
    mkdir_private "$target" || return 1
    ln -s -- "$target" "$path" || return 1
    if [[ ! -L $path ]]; then
        printf '    NOT_AVAILABLE: filesystem does not create directory symlinks\n'
        return 0
    fi
    run alpha --apply
    [[ $STATUS == 1 && -L $path && ! -e $OUT_DIR && ! -e $FX/docker.log ]] || return 1
    [[ -z $(find "$target" -mindepth 1 -print -quit) ]] && no_leaks
}
existing_private_parents() {
    new_case
    mkdir_private "$TENANT_EXPORT_ROOT" "$TENANT_EXPORT_ROOT/alpha" || return 1
    run alpha --apply
    [[ $STATUS == 0 && -d $OUT_DIR ]] && validate_manifest && no_leaks
}
explicit_root() {
    new_case
    OUT_DIR=$FX/custom-root/alpha/20261215T010203Z
    run alpha --dir "$FX/custom-root" --apply
    [[ $STATUS == 0 && -d $OUT_DIR && ! -e $TENANT_EXPORT_ROOT ]] && validate_manifest && no_leaks
}
cases=0 failures=0
check() {
    local label=$1; shift; cases=$((cases+1))
    if ( "$@" ); then printf '%02d PASS %s\n' "$cases" "$label"
    else printf '%02d FAIL %s\n' "$cases" "$label"; failures=$((failures+1)); fi
}
check 'dry run writes nothing, calls no Docker and prints PLAN_COMPLETE' dry_run
check 'apply writes four isolated dumps, manifest and valid checksums' apply_export
check 'operator console credentials and audit data are excluded only from meta; schemas remain' console_credentials_excluded
check 'export directories are 0700 and files 0600 on POSIX filesystems' private_modes
check 'JSON dry run is one parseable planned object' json_summary planned
check 'JSON apply is one parseable exported object with matching metadata' json_summary exported
check 'explicit --dir overrides TENANT_EXPORT_ROOT' explicit_root
for mode in dump-meta dump-game list-meta list-game render-meta render-game version-meta version-game empty-list unhealthy-meta unhealthy-game; do
    check "$mode fails, removes incomplete export and releases lock" failure_cleanup "$mode"
done
check 'pg_dump failure retains its diagnostic and redacts tenant secrets' dump_diagnostic
for level in root tenant; do
    check "pre-existing 0755 $level is refused without chmod or writes" unsafe_parent "$level"
    check "symlink $level is refused without writes" symlink_parent "$level"
done
check 'pre-existing private export parents can be reused' existing_private_parents
check 'unregistered tenant exits 1 before any export or Docker call' unknown_tenant
check 'missing tenant exits 2' bad_usage
check 'unknown flag exits 2' bad_usage alpha --bogus
check 'missing --dir argument exits 2' bad_usage alpha --dir
check 'extra tenant argument exits 2' bad_usage alpha beta
check 'invalid tenant id exits 2' bad_usage INVALID
check 'existing export directory is refused and preserved' existing_directory
if (( failures != 0 || cases == 0 )); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"
    exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
