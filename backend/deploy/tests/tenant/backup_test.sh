#!/usr/bin/env bash
# Offline contract tests, including the unchanged database/offsite helpers.
# No Docker daemon, network, age identity or real bucket is used.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
export FX=$WORK/fx
mkdir -p "$WORK/bin"
# fake-docker.sh in db/tests models rehearsal resource ownership rather than
# dump/RDB bytes. This fixture models only the backup transport and verifies
# that credentials reach it through environment variables, never argv.
cat > "$WORK/bin/docker" <<'SHIM'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >> "$FX/docker.log"
case $1 in
    info) exit 0 ;;
    inspect)
        [[ ${@: -1} != "${MISSING_CONTAINER:-}" ]] || exit 1
        echo true; exit 0 ;;
    exec) shift ;;
    *) exit 98 ;;
esac
[[ ${1:-} != -i ]] || shift
while [[ ${1:-} == -e ]]; do
    case $2 in
        REDISCLI_AUTH) [[ ${REDISCLI_AUTH:-} == 'redis-secret-marker' ]] || exit 91 ;;
        PGUSER) [[ ${PGUSER:-} == 'pg-user-marker' ]] || exit 92 ;;
        PGDATABASE) [[ ${PGDATABASE:-} == pg-db-marker || ${PGDATABASE:-} == game || ${PGDATABASE:-} == gamestate ]] || exit 93 ;;
        *) exit 94 ;;
    esac
    shift 2
done
container=$1; shift
case ${1:-} in
    pg_dump)
        if [[ ${LOG_SECRETS:-0} == 1 ]]; then
            printf '%s\n' 'gamestate game pg-user-marker redis-secret-marker pg-secret-marker pg-game-secret-marker pg-app-secret-marker aws-id-marker aws-secret-marker aws-token-marker' >&2
            # backup.sh forwards pg_dump diagnostics only on failure.
            exit 1
        fi
        printf 'PGDMP synthetic archive\n' ;;
    sh)
        # The unchanged db_put stages an archive over docker exec stdin.
        path=${3#*\'}; path=${path%\'}
        cat > "$FX/$(basename "$path")" ;;
    md5sum)
        if [[ $2 == /data/dump.rdb ]]; then printf 'REDIS0011 synthetic RDB bytes\n' | md5sum
        else md5sum "$FX/$(basename "$2")"; fi ;;
    pg_restore) [[ -s $FX/$(basename "${@: -1}") ]] ;;
    rm) rm -f -- "$FX/$(basename "${@: -1}")" ;;
    redis-cli)
        shift
        [[ ${1:-} != --no-auth-warning ]] || shift
        case $1 in
            DBSIZE) echo 3 ;;
            LASTSAVE) if [[ -f $FX/save-$container ]]; then echo 200; else echo 100; fi ;;
            BGSAVE) touch "$FX/save-$container" ;;
            INFO) echo rdb_last_bgsave_status:ok ;;
            *) exit 95 ;;
        esac ;;
    cat) printf 'REDIS0011 synthetic RDB bytes\n' ;;
    redis-check-rdb) exit 0 ;;
    *) exit 96 ;;
esac
SHIM
cat > "$WORK/bin/notify" <<'SHIM'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$FX/notify.log"
[[ ${NOTIFY_FAIL:-0} != 1 ]]
SHIM
# Platform-tree cases decrypt through this shim. It records which identity
# opened which store and refuses a store opened with the other tree's identity,
# so a tenant decrypted under the wrong tree fails its backup.
cat > "$WORK/tree-age" <<'SHIM'
#!/usr/bin/env bash
set -euo pipefail
identity='' decrypt=0
args=("$@")
while (($#)); do
    case $1 in
        -d) decrypt=1 ;;
        -i) shift; identity=${1:-} ;;
    esac
    shift
done
if ((decrypt)); then
    store=$(readlink -f /proc/self/fd/0)
    tag=$(head -n 1 -- "$identity")
    printf '%s %s\n' "$store" "$identity" >> "$FX/identity.log"
    case $store in
        "$(readlink -f "$FX")"/platform/*) [[ $tag == *PLATFORM* ]] || exit 1 ;;
        *) [[ $tag != *PLATFORM* ]] || exit 1 ;;
    esac
fi
exec bash "$TREE_AGE_REAL" "${args[@]}"
SHIM
# getent stand-in for the default platform identity: answers only for the uid
# that owns the platform state dir, with the home directory the case chose.
mkdir -p "$WORK/getent-bin"
cat > "$WORK/getent-bin/getent" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == passwd && ${2:-} == "${GETENT_UID:-}" && -n ${GETENT_HOME:-} ]] || exit 2
printf 'platform:x:%s:%s::%s:/bin/sh\n' "$2" "$2" "$GETENT_HOME"
SHIM
chmod +x "$WORK/bin/docker" "$WORK/bin/notify" "$WORK/getent-bin/getent"
export TREE_AGE_REAL=$HERE/fake-age.sh
export PATH=$WORK/bin:$PATH
export TENANT_BACKUP_NOTIFY_CMD=$WORK/bin/notify
export OFFSITE_AGE_CMD="bash $DEPLOY/db/tests/fake-age.sh"
export OFFSITE_AWS_CMD="bash $DEPLOY/db/tests/fake-aws.sh"
export OFFSITE_AGE_RECIPIENTS=age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq
export TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants
export TENANT_STATE_DIR=$FX/state TENANT_BACKUP_ROOT=$FX/backups
export FAKE_AWS_DIR=$FX/s3 FAKE_AGE_LOG=$FX/age.log
export AWS_ACCESS_KEY_ID=aws-id-marker AWS_SECRET_ACCESS_KEY=aws-secret-marker AWS_SESSION_TOKEN=aws-token-marker
# The env-file loader also runs for every root invocation (default path), so a
# root run would test the operator's host file instead of these fixtures.
if ((EUID == 0)); then echo 'RESULT=FAIL (run these tests as a non-root user)'; exit 1; fi
unset TENANT_BACKUP_ENV_FILE AWS_PROFILE AWS_DEFAULT_REGION AWS_REGION ALERTMANAGER_URL OFFSITE_PRUNE_MODE OFFSITE_KEEP_MIN
unset OFFSITE_S3_ENDPOINT OFFSITE_AGE_RECIPIENTS_FILE OFFSITE_RETENTION_DAYS OFFSITE_MAX_AGE_HOURS \
    FAKE_AWS_FAIL_LS FAKE_AWS_FAIL_CP_MATCH FAKE_AWS_TRUNCATE_MATCH FAKE_AWS_CORRUPT_MATCH FAKE_AWS_FAIL_HEAD FAKE_AWS_FAIL_RM \
    FAKE_AGE_FAIL FAKE_AGE_PLAINTEXT BACKUP_KEEP TENANT_PLATFORM_DIR TENANT_PLATFORM_SECRETS_IDENTITY
new_case() {
    rm -rf -- "$FX"
    mkdir -p "$FX/state/env" "$FX/state/secrets" "$FX/state/tls/alpha" "$FX/state/tls/beta"
    export TENANT_SECRETS_IDENTITY=$WORK/tenant-identity TENANT_AGE_CMD="bash $HERE/fake-age.sh" TENANT_AGE_KEYGEN_CMD="bash $HERE/fake-age.sh keygen"
    printf 'AGE-SECRET-KEY-FAKE-OFFLINE-ONLY\n' > "$TENANT_SECRETS_IDENTITY"
    chmod 600 "$TENANT_SECRETS_IDENTITY"
    printf 'age1fakeofflineonly\n' > "$WORK/recipients"
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$FX/state/tenants.tsv"
    local id
    for id in alpha beta; do fixture_tenant "$FX/state" "$id" custom; done
    unset MISSING_CONTAINER NOTIFY_FAIL FAKE_AWS_FAIL_CP_MATCH FAKE_AGE_FAIL LOG_SECRETS
}
# One registered tenant in a state dir: registry row, env file, encrypted store
# and TLS key ciphertext. Containers are named <prefix>-<id>-<kind>.
fixture_tenant() {
    local state=$1 id=$2 prefix=$3
    mkdir -p "$state/env" "$state/secrets" "$state/tls/$id"
    printf 'tenant-%s\t/fixture/%s\trpg-t-%s\t%s-%s\t21000\n' "$id" "$id" "$id" "$prefix" "$id" >> "$state/tenants.tsv"
    printf '%s\n' POSTGRES_USER=pg-user-marker POSTGRES_DB=pg-db-marker \
        POSTGRES_GAME_USER=pg-user-marker POSTGRES_GAME_DB=pg-db-marker \
        '# REDIS_PASSWORD: encrypted' 'IGNORED=$(touch forbidden)' > "$state/env/$id.env"
    printf '%s\n' REDIS_PASSWORD=redis-secret-marker POSTGRES_PASSWORD=pg-secret-marker POSTGRES_GAME_PASSWORD=pg-game-secret-marker POSTGRES_GAME_APP_PASSWORD=pg-app-secret-marker | bash "$HERE/fake-age.sh" -R "$WORK/recipients" > "$state/secrets/$id.env.age"
    printf 'TLS-PRIVATE-marker\n' | bash "$HERE/fake-age.sh" -R "$WORK/recipients" > "$state/tls/$id/tls.key.age"
}
run() {
    STATUS=0
    bash "$DEPLOY/tenant/backup-tenants.sh" "$@" > "$FX/output" 2>&1 || STATUS=$?
}
manifest() { find "$FX/backups/runs" -name '*.tsv' -type f | head -n 1; }
remote_manifest_count() { find "$FX/s3/bucket/fixture-bucket/tenants" -name manifest.txt -type f 2>/dev/null | wc -l; }
two_succeed() {
    new_case; run --apply
    [[ $STATUS == 0 && $(remote_manifest_count) == 2 ]] || return 1
    [[ $(awk -F '\t' '$3 == "success" && $4 ~ /^[0-9]+T[0-9]+Z$/ {n++} END {print n+0}' "$(manifest)") == 2 ]] || return 1
    local id kind
    for id in alpha beta; do
        [[ $(find "$FX/s3/bucket/fixture-bucket/tenants/$id" -name '*.age' | wc -l) == 5 ]] || return 1
        cmp "$FX/state/secrets/$id.env.age" "$FX/backups/$id/secrets/$id.env.age" || return 1
        cmp "$FX/state/tls/$id/tls.key.age" "$FX/backups/$id/secrets/tls.key.age" || return 1
        cmp "$FX/state/secrets/$id.env.age" "$(find "$FX/s3/bucket/fixture-bucket/tenants/$id" -name "$id.env.age")" || return 1
        for kind in postgres postgres-game redis; do
            grep -Fq "custom-$id-$kind" "$FX/docker.log" || return 1
        done
    done
    [[ $(grep -c -- '--resolve' "$FX/notify.log") == 2 && ! -e forbidden ]]
}
missing_container() {
    local kind=$1
    new_case; export MISSING_CONTAINER=custom-alpha-$kind; run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 1 ]] || return 1
    [[ -n $(find "$FX/s3/bucket/fixture-bucket/tenants/beta" -name manifest.txt) ]] || return 1
    [[ $(wc -l < "$FX/notify.log") == 2 && $(grep -c -- '--resolve' "$FX/notify.log") == 1 ]] || return 1
    grep -Fq -- '--tenant alpha' "$FX/notify.log" && grep -Fq -- '--alertname TenantBackupFailed --severity critical --source backup' "$FX/notify.log"
}
missing_env() {
    new_case; rm "$FX/state/env/alpha.env"; run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 1 && $(wc -l < "$FX/notify.log") == 2 ]] || return 1
    grep -Fq $'alpha\tenv\tfailed\t' "$(manifest)"
}
notify_fails() {
    new_case; rm "$FX/state/env/alpha.env"; export NOTIFY_FAIL=1; run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 1 ]] && grep -Fq 'notification failed for tenant alpha' "$FX/output"
}
dry_run() {
    new_case; run
    [[ $STATUS == 0 && ! -e $FX/backups && ! -e $FX/docker.log && ! -e $FX/s3 && ! -e $FX/notify.log ]] && grep -Fq 'DRY RUN' "$FX/output"
}
filter() {
    new_case; run --apply --tenant beta --tenant beta
    [[ $STATUS == 0 && $(remote_manifest_count) == 1 && ! -e $FX/backups/alpha ]] || return 1
    [[ $(wc -l < "$(manifest)") == 2 ]] && ! grep -Fq custom-alpha "$FX/docker.log"
}
empty_registry() {
    new_case; : > "$FX/state/tenants.tsv"; run --apply
    [[ $STATUS == 0 && ! -e $FX/backups && ! -e $FX/docker.log ]] && grep -Fq 'no tenants' "$FX/output"
}
unknown_filter() {
    new_case; run --apply --tenant unknown
    [[ $STATUS == 1 && ! -e $FX/backups ]]
}
offsite_fails() {
    new_case; export FAKE_AWS_FAIL_CP_MATCH=/alpha/; run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 1 && $(wc -l < "$FX/notify.log") == 2 ]] || return 1
    grep -Fq $'alpha\toffsite\tfailed\t' "$(manifest)"
}
secret_upload_fails() {
    new_case; export FAKE_AWS_FAIL_CP_MATCH=/secrets/; run --apply --tenant alpha
    [[ $STATUS == 1 ]] || return 1
    grep -Fq $'alpha\tsecrets\tfailed\t' "$(manifest)"
}
missing_store() {
    new_case; rm "$FX/state/secrets/alpha.env.age"; run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 1 ]] || return 1
    grep -Fq $'alpha\tenv\tfailed\t' "$(manifest)"
}
# A symlink in the state directory points at a valid ciphertext elsewhere, so
# only the source check can stop it; a directory stands for any other type.
unsafe_source() {
    local kind=$1 source
    new_case
    case $kind in
        secrets-symlink) source=$FX/state/secrets/alpha.env.age ;;
        tls-symlink|tls-directory) source=$FX/state/tls/alpha/tls.key.age ;;
    esac
    mv -- "$source" "$FX/elsewhere.age"
    case $kind in
        *-symlink) ln -s -- "$FX/elsewhere.age" "$source" ;;
        *-directory) mkdir -- "$source" ;;
    esac
    run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 1 ]] || return 1
    [[ -n $(find "$FX/s3/bucket/fixture-bucket/tenants/beta" -name manifest.txt) ]] || return 1
    [[ ! -e $FX/s3/bucket/fixture-bucket/tenants/alpha ]] || return 1
    grep -Fq $'alpha\tenv\tfailed\t' "$(manifest)" || return 1
    [[ -z $(find "$FX/backups/alpha" -name '*.age' 2>/dev/null) ]] || return 1
    ! grep -Fq custom-alpha "$FX/docker.log" &&
        grep -Fq 'not a regular file' "$FX/backups/$(awk -F '\t' '$1 == "alpha" {print $6}' "$(manifest)")"
}
legacy_tenant() {
    new_case
    rm "$FX/state/secrets/alpha.env.age"
    printf 'REDIS_PASSWORD=legacy-secret-marker\n' >> "$FX/state/env/alpha.env"
    run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 1 ]] || return 1
    grep -Fq $'alpha\tenv\tfailed\t' "$(manifest)" &&
        grep -Fq 'tenant.sh secrets-migrate alpha --apply' "$FX/backups/$(awk -F '\t' '$1 == "alpha" {print $6}' "$(manifest)")" &&
        ! grep -rFq legacy-secret-marker "$FX/backups" &&
        ! grep -Fq custom-alpha "$FX/docker.log"
}
no_secrets() {
    new_case; run --apply
    [[ $STATUS == 0 ]] || return 1
    local marker
    local -a logs=()
    mapfile -t logs < <(find "$FX/backups" -path '*/logs/*.log' -type f)
    [[ ${#logs[@]} == 2 ]] || return 1
    for marker in redis-secret-marker pg-secret-marker pg-game-secret-marker pg-app-secret-marker TLS-PRIVATE-marker aws-id-marker aws-secret-marker aws-token-marker; do
        ! grep -Fq "$marker" "$FX/output" "$FX/docker.log" "$FX/age.log" "$FX/s3/calls.log" "$(manifest)" "${logs[@]}" || return 1
        ! grep -rFq "$marker" "$FX/state" "$FX/backups" "$FX/s3/bucket" || return 1
    done
    # Public connection names remain in diagnostic logs, but not process argv.
    ! grep -Eq 'pg-user-marker|pg-db-marker' "$FX/docker.log" || return 1
    grep -Fq -- '-e REDISCLI_AUTH' "$FX/docker.log" && grep -Fq -- '-e PGUSER -e PGDATABASE' "$FX/docker.log"
}
secret_redaction() {
    new_case
    printf '%s\n' POSTGRES_DB=game POSTGRES_GAME_DB=gamestate >> "$FX/state/env/alpha.env"
    export LOG_SECRETS=1
    run --apply --tenant alpha
    [[ $STATUS == 1 ]] || return 1
    local log marker
    log=$(find "$FX/backups/alpha/logs" -name '*.log' -type f | head -n 1)
    grep -Fq 'gamestate game pg-user-marker' "$log" || return 1
    grep -Fq '[REDACTED]' "$log" || return 1
    for marker in redis-secret-marker pg-secret-marker pg-game-secret-marker pg-app-secret-marker \
        aws-id-marker aws-secret-marker aws-token-marker; do
        ! grep -Fq "$marker" "$log" || return 1
    done
}
recovery_notification() {
    new_case
    export MISSING_CONTAINER=custom-alpha-postgres
    run --apply --tenant alpha
    [[ $STATUS == 1 ]] || return 1
    grep -Fq -- '--minutes 1500' "$FX/notify.log" || return 1
    ! grep -Fq -- '--resolve' "$FX/notify.log" || return 1
    unset MISSING_CONTAINER
    run --apply --tenant alpha
    [[ $STATUS == 0 && $(wc -l < "$FX/notify.log") == 2 ]] || return 1
    grep -Fq -- '--resolve' "$FX/notify.log" || return 1
    [[ $(grep -c -- '--alertname TenantBackupFailed --severity critical --source backup --tenant alpha' "$FX/notify.log") == 2 ]]
}
resolve_failure() {
    new_case; export NOTIFY_FAIL=1; run --apply --tenant alpha
    [[ $STATUS == 0 && $(remote_manifest_count) == 1 ]] || return 1
    grep -Fq -- '--resolve' "$FX/notify.log" && grep -Fq 'notification failed for tenant alpha' "$FX/output"
}
run_locked() {
    new_case
    mkdir -p "$FX/backups"
    (
        exec 8> "$FX/backups/.backup-tenants.lock"
        flock -n 8 || exit 1
        run --apply
        [[ $STATUS == 1 && ! -d $FX/backups/runs && ! -e $FX/docker.log && ! -e $FX/notify.log ]] || exit 1
        grep -Fq 'another backup run holds the run lock' "$FX/output" || exit 1
        run
        [[ $STATUS == 0 && ! -d $FX/backups/runs ]] || exit 1
        grep -Fq 'DRY RUN' "$FX/output"
    ) || return 1
    # The same lock file can be acquired after the holder exits.
    run --apply --tenant alpha
    [[ $STATUS == 0 && -n $(manifest) ]]
}
failure_log() {
    new_case; export MISSING_CONTAINER=custom-alpha-postgres; run --apply
    [[ $STATUS == 1 ]] || return 1
    local relative mode private_view public_view
    relative=$(awk -F '\t' '$1 == "alpha" {print $6}' "$(manifest)")
    [[ $relative == alpha/logs/*.log && -f $FX/backups/$relative ]] || return 1
    grep -Fq "[backup] ERROR: 'custom-alpha-postgres' not running" "$FX/backups/$relative" || {
        echo 'Missing helper error in failed tenant log'; return 1;
    }
    grep -Fq "log: $FX/backups/$relative" "$FX/output" || {
        echo 'Result line does not link the manifest log'; return 1;
    }
    mode=$(stat -c %a "$FX/backups/$relative") || return 1
    # Git Bash noacl mounts synthesize modes using the observing process's
    # umask: the same file reports 600 under 077 and 644 under 022, even after
    # chmod 600. Detect that limitation rather than weakening the POSIX check
    # or changing this test's umask to manufacture a passing stat result.
    private_view=$(umask 077; stat -c %a "$FX/backups/$relative") || return 1
    public_view=$(umask 022; stat -c %a "$FX/backups/$relative") || return 1
    if [[ $private_view != "$public_view" ]]; then
        printf '    NOT_AVAILABLE: POSIX log mode; stat follows observer umask (%s vs %s)\n' "$private_view" "$public_view"
        return 0
    fi
    [[ $mode == 600 ]] || { printf 'Tenant log mode: expected 600, got %s\n' "$mode"; return 1; }
}
log_retention() {
    new_case
    mkdir -p "$FX/backups/alpha/logs"
    local day name
    for day in {01..15}; do
        name=202601${day}T000000Z.log
        printf 'old diagnostic\n' > "$FX/backups/alpha/logs/$name"
    done
    run --apply --tenant alpha
    [[ $STATUS == 0 && $(find "$FX/backups/alpha/logs" -name '*.log' | wc -l) == 14 ]] &&
        [[ ! -e $FX/backups/alpha/logs/20260101T000000Z.log && ! -e $FX/backups/alpha/logs/20260102T000000Z.log && -e $FX/backups/alpha/logs/20260103T000000Z.log ]]
}
# Root-only env file (TENANT_BACKUP_ENV_FILE). Each case runs in a subshell, so
# its exports and unsets do not reach the other cases. The fixture file lives in
# $WORK (a native temp directory), not in the checkout, so POSIX modes apply.
# Not covered offline, by design: the root-owned default path, because the
# owner check compares with EUID, which a non-root test cannot become and no
# caller can set. A root-owned file is still refused here for its owner, and
# the root path itself is covered by the live check on the test VM.
env_case() {
    new_case
    ENV_FILE=$WORK/backup.env
    rm -rf -- "$ENV_FILE" "$WORK/backup-link.env"
    printf '%s\n' "$@" > "$ENV_FILE"
    chmod 600 "$ENV_FILE"
    export TENANT_BACKUP_ENV_FILE=$ENV_FILE
}
# A refusal exits 1 before the registry is read: no run lock, manifest, dump,
# Docker call, upload or page.
no_backup_work() {
    [[ $STATUS == 1 && ! -e $FX/backups && ! -e $FX/docker.log && ! -e $FX/s3 && ! -e $FX/notify.log ]]
}
refused_for() {
    no_backup_work && grep -Fq "tenant-backup: refusing env file $1: $2" "$FX/output"
}
env_supplies_base() {
    env_case '# offsite base for the fixture' '' 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants' 'AWS_DEFAULT_REGION=eu-central-1'
    unset TENANT_OFFSITE_S3_BASE
    run --apply --tenant alpha
    [[ $STATUS == 0 && $(remote_manifest_count) == 1 ]] || return 1
    grep -Fq "tenant-backup: loaded env file $ENV_FILE (2 keys)" "$FX/output" || return 1
    # The value itself is never printed, only the count of keys.
    ! grep -Fq eu-central-1 "$FX/output"
}
env_read_only_mode() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants'
    chmod 400 "$ENV_FILE"
    unset TENANT_OFFSITE_S3_BASE
    run --apply --tenant alpha
    [[ $STATUS == 0 && $(remote_manifest_count) == 1 ]]
}
env_group_readable() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants'
    chmod 640 "$ENV_FILE"
    run --apply
    refused_for "$ENV_FILE" 'mode 640, expected 0600 or 0400' || return 1
    # A dry run plans nothing either.
    run
    refused_for "$ENV_FILE" 'mode 640'
}
env_missing() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants'
    export TENANT_BACKUP_ENV_FILE=$WORK/absent.env
    run --apply
    refused_for "$WORK/absent.env" 'does not exist'
}
env_symlink() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants'
    ln -s "$ENV_FILE" "$WORK/backup-link.env" || return 1
    [[ -L $WORK/backup-link.env ]] || return 1
    export TENANT_BACKUP_ENV_FILE=$WORK/backup-link.env
    run --apply
    refused_for "$WORK/backup-link.env" 'is a symlink'
}
env_directory() {
    env_case
    rm -f -- "$ENV_FILE"; mkdir -m 700 "$ENV_FILE"
    run --apply
    refused_for "$ENV_FILE" 'is not a regular file'
}
env_foreign_owner() {
    local foreign=/etc/passwd
    [[ -f $foreign && ! -L $foreign && $(stat -c %u "$foreign") != "$EUID" ]] || {
        echo '    NOT_AVAILABLE: no regular file owned by another uid'; return 1;
    }
    env_case
    export TENANT_BACKUP_ENV_FILE=$foreign
    run --apply
    refused_for "$foreign" "owner uid $(stat -c %u "$foreign") is not the running uid $EUID"
}
env_unknown_key() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants' 'BOGUS_SETTING=envfile-secret-marker'
    run --apply
    refused_for "$ENV_FILE" 'key BOGUS_SETTING is not allowed' && ! grep -Fq envfile-secret-marker "$FX/output"
}
env_malformed() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants' 'not an assignment envfile-secret-marker'
    run --apply
    refused_for "$ENV_FILE" 'line 2 is malformed' && ! grep -Fq envfile-secret-marker "$FX/output" || return 1
    local value
    # Literal fixture lines: nothing in them may expand here.
    # shellcheck disable=SC1003,SC2016
    for value in '"unterminated envfile-secret-marker' 'two words envfile-secret-marker' \
        '"unescaped $HOME envfile-secret-marker"' "'it's envfile-secret-marker'" 'trailing\' \
        '"bad \n escape envfile-secret-marker"'; do
        env_case "AWS_SECRET_ACCESS_KEY=$value"
        run --apply
        refused_for "$ENV_FILE" 'line 1 (AWS_SECRET_ACCESS_KEY) has a malformed value' || return 1
        ! grep -Fq envfile-secret-marker "$FX/output" || return 1
    done
    env_case 'OFFSITE_PRUNE_MODE=lifecycle' 'OFFSITE_PRUNE_MODE=lifecycle'
    run --apply
    refused_for "$ENV_FILE" 'key OFFSITE_PRUNE_MODE appears more than once'
}
env_double_quoted() {
    # Written as bootstrap render_template writes Bash/systemd files.
    local expected='s3://fixture-bucket/e$x"y\z`w'
    env_case 'TENANT_OFFSITE_S3_BASE="s3://fixture-bucket/e\$x\"y\\z\`w"'
    unset TENANT_OFFSITE_S3_BASE
    run --apply --tenant alpha
    grep -Fq -- "$expected/alpha/" "$FX/s3/calls.log"
}
env_single_quoted() {
    local expected='s3://fixture-bucket/l$x\y"z'
    env_case "TENANT_OFFSITE_S3_BASE='$expected'"
    unset TENANT_OFFSITE_S3_BASE
    run --apply --tenant alpha
    grep -Fq -- "$expected/alpha/" "$FX/s3/calls.log"
}
env_values_hidden() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants' 'AWS_SECRET_ACCESS_KEY=aws-secret-marker'
    unset TENANT_OFFSITE_S3_BASE AWS_SECRET_ACCESS_KEY
    run --apply --tenant alpha
    [[ $STATUS == 0 ]] || return 1
    local log
    log=$(find "$FX/backups/alpha/logs" -name '*.log' -type f | head -n 1)
    ! grep -Fq aws-secret-marker "$FX/output" "$FX/docker.log" "$FX/s3/calls.log" "$(manifest)" "$log" || return 1
    # A helper that prints the loaded credential is redacted in the tenant log.
    export LOG_SECRETS=1
    run --apply --tenant alpha
    [[ $STATUS == 1 ]] || return 1
    grep -rFq '[REDACTED]' "$FX/backups/alpha/logs" || return 1
    ! grep -rFq aws-secret-marker "$FX/output" "$FX/backups"
}
env_environment_wins() {
    env_case 'TENANT_OFFSITE_S3_BASE=s3://other-bucket/tenants'
    export TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants
    run --apply --tenant alpha
    [[ $STATUS == 0 && $(remote_manifest_count) == 1 ]] || return 1
    ! grep -Fq other-bucket "$FX/s3/calls.log" && [[ ! -e $FX/s3/bucket/other-bucket ]]
}
# Hosting-platform runner tree (TENANT_PLATFORM_DIR). The fixture is a second
# backend/deploy tree under $FX/platform with its own registry, state dir and
# identity; container prefixes differ per tree so the Docker log shows which
# tree each dump came from.
platform_case() {
    new_case
    PLATFORM=$FX/platform/backend/deploy
    PSTATE=$PLATFORM/tenant/state
    mkdir -p "$PSTATE"
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$PSTATE/tenants.tsv"
    local id
    for id in "$@"; do fixture_tenant "$PSTATE" "$id" platform; done
    export TENANT_PLATFORM_DIR=$PLATFORM TENANT_PLATFORM_SECRETS_IDENTITY=$WORK/platform-identity
    printf 'AGE-SECRET-KEY-FAKE-PLATFORM-ONLY\n' > "$TENANT_PLATFORM_SECRETS_IDENTITY"
    chmod 600 "$TENANT_PLATFORM_SECRETS_IDENTITY"
    export TENANT_AGE_CMD="bash $WORK/tree-age"
}
row_for() { awk -F '\t' -v id="$1" '$1 == id {print $2 "\t" $3}' "$(manifest)"; }
opened_with() {
    local store=$1 identity=$2
    grep -Fxq "$(readlink -f "$store") $identity" "$FX/identity.log"
}
platform_both_trees() {
    platform_case gamma
    run --apply
    [[ $STATUS == 0 && $(remote_manifest_count) == 3 ]] || return 1
    [[ $(awk -F '\t' '$3 == "success" && $4 ~ /^[0-9]+T[0-9]+Z$/ {n++} END {print n+0}' "$(manifest)") == 3 ]] || return 1
    opened_with "$PSTATE/secrets/gamma.env.age" "$WORK/platform-identity" || return 1
    opened_with "$FX/state/secrets/alpha.env.age" "$WORK/tenant-identity" || return 1
    opened_with "$FX/state/secrets/beta.env.age" "$WORK/tenant-identity" || return 1
    [[ $(wc -l < "$FX/identity.log") == 3 ]] || return 1
    cmp "$PSTATE/secrets/gamma.env.age" "$FX/backups/gamma/secrets/gamma.env.age" || return 1
    cmp "$PSTATE/tls/gamma/tls.key.age" "$FX/backups/gamma/secrets/tls.key.age" || return 1
    local kind
    for kind in postgres postgres-game redis; do
        grep -Fq "platform-gamma-$kind" "$FX/docker.log" && grep -Fq "custom-alpha-$kind" "$FX/docker.log" || return 1
    done
    ! grep -Fq custom-gamma "$FX/docker.log" || return 1
    [[ $(find "$FX/backups/runs" -name '*.tsv' | wc -l) == 1 && $(grep -c -- '--resolve' "$FX/notify.log") == 3 ]] || return 1
    grep -Fq 'tenant gamma: success (offsite); tree platform' "$FX/output" &&
        grep -Fq 'tenant alpha: success (offsite); tree primary' "$FX/output"
}
platform_wrong_identity() {
    # The platform store opened with the primary identity fails that tenant only.
    platform_case gamma
    export TENANT_PLATFORM_SECRETS_IDENTITY=$WORK/tenant-identity
    run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 2 ]] || return 1
    [[ $(row_for gamma) == $'env\tfailed' && $(row_for alpha) == $'offsite\tsuccess' ]] || return 1
    ! grep -Fq platform-gamma "$FX/docker.log"
}
platform_unset() {
    # A platform tree on disk is ignored while TENANT_PLATFORM_DIR is unset.
    platform_case gamma
    unset TENANT_PLATFORM_DIR TENANT_PLATFORM_SECRETS_IDENTITY
    run --apply
    [[ $STATUS == 0 && $(remote_manifest_count) == 2 && ! -e $FX/backups/gamma ]] || return 1
    [[ $(wc -l < "$(manifest)") == 3 ]] || return 1
    ! grep -Fq platform-gamma "$FX/docker.log" && ! grep -Fq 'tree ' "$FX/output" &&
        ! grep -Fq 'platform' "$FX/output" || return 1
    run
    [[ $STATUS == 0 ]] && grep -Fq 'DRY RUN: tenant alpha containers custom-alpha-{postgres,postgres-game,redis}' "$FX/output" &&
        ! grep -Fq 'tree ' "$FX/output" && ! grep -Fq gamma "$FX/output"
}
platform_same_dir() {
    # The wrapper case: the platform state dir is the primary one, read once
    # and with the primary identity only.
    new_case
    mkdir -p "$FX/pd/tenant"
    mv -- "$FX/state" "$FX/pd/tenant/state"
    export TENANT_STATE_DIR=$FX/pd/tenant/state TENANT_PLATFORM_DIR=$FX/pd/./ \
        TENANT_PLATFORM_SECRETS_IDENTITY=$WORK/platform-identity TENANT_AGE_CMD="bash $WORK/tree-age"
    printf 'AGE-SECRET-KEY-FAKE-PLATFORM-ONLY\n' > "$TENANT_PLATFORM_SECRETS_IDENTITY"
    chmod 600 "$TENANT_PLATFORM_SECRETS_IDENTITY"
    run --apply
    [[ $STATUS == 0 && $(remote_manifest_count) == 2 && $(wc -l < "$(manifest)") == 3 ]] || return 1
    ! grep -Fq 'registry' "$(manifest)" || return 1
    ! grep -Fq platform-identity "$FX/identity.log" || return 1
    [[ $(grep -c 'its registry is read once' "$FX/output") == 1 ]]
}
platform_duplicate_id() {
    platform_case alpha gamma
    run --apply
    [[ $STATUS == 1 && $(remote_manifest_count) == 2 ]] || return 1
    [[ $(row_for alpha) == $'registry\tfailed' && $(row_for beta) == $'offsite\tsuccess' && $(row_for gamma) == $'offsite\tsuccess' ]] || return 1
    [[ $(awk -F '\t' '$1 == "alpha"' "$(manifest)" | wc -l) == 1 ]] || return 1
    # Nothing of alpha is read, dumped, copied or uploaded from either tree.
    ! grep -Fq alpha "$FX/identity.log" || return 1
    ! grep -Eq 'custom-alpha|platform-alpha' "$FX/docker.log" || return 1
    [[ ! -e $FX/backups/alpha/secrets && ! -e $FX/s3/bucket/fixture-bucket/tenants/alpha ]] || return 1
    grep -Fq 'registered in both the primary and the platform tenant registry' \
        "$FX/backups/$(awk -F '\t' '$1 == "alpha" {print $6}' "$(manifest)")" || return 1
    grep -- '--tenant alpha' "$FX/notify.log" | grep -Fq -- '--minutes 1500' &&
        ! grep -- '--tenant alpha' "$FX/notify.log" | grep -Fq -- '--resolve'
}
platform_filter() {
    platform_case gamma
    run --apply --tenant gamma
    [[ $STATUS == 0 && $(remote_manifest_count) == 1 && $(wc -l < "$(manifest)") == 2 ]] || return 1
    [[ $(row_for gamma) == $'offsite\tsuccess' && ! -e $FX/backups/alpha ]] || return 1
    ! grep -Fq custom- "$FX/docker.log" || return 1
    run --apply --tenant unknown
    [[ $STATUS == 1 ]] && grep -Fq 'Tenant unknown is not registered' "$FX/output"
}
platform_missing_registry() {
    platform_case gamma
    rm -- "$PSTATE/tenants.tsv"
    run --apply
    [[ $STATUS == 0 && $(remote_manifest_count) == 2 && $(wc -l < "$(manifest)") == 3 ]] || return 1
    [[ $(grep -c '0 platform tenants' "$FX/output") == 1 ]] || return 1
    # A platform directory that does not exist at all is the same case. The
    # Docker stand-in keeps a BGSAVE marker per container; clear it so the rerun
    # sees a fresh LASTSAVE.
    rm -f -- "$FX"/save-*
    export TENANT_PLATFORM_DIR=$FX/absent/backend/deploy
    run --apply --tenant alpha
    [[ $STATUS == 0 && $(grep -c '0 platform tenants' "$FX/output") == 1 ]] || return 1
    # A relative path is a configuration error before any backup work.
    rm -rf -- "$FX/backups" "$FX/docker.log" "$FX/notify.log" "$FX/s3"
    export TENANT_PLATFORM_DIR=relative/backend/deploy
    run --apply
    no_backup_work && grep -Fq 'TENANT_PLATFORM_DIR must be an absolute path' "$FX/output"
}
platform_unreadable_registry() {
    platform_case gamma
    chmod 000 "$PSTATE/tenants.tsv"
    run --apply
    no_backup_work && grep -Fq 'Cannot read platform tenant registry' "$FX/output"
}
platform_dry_run() {
    platform_case gamma
    run
    [[ $STATUS == 0 && ! -e $FX/backups && ! -e $FX/docker.log && ! -e $FX/s3 && ! -e $FX/notify.log && ! -e $FX/identity.log ]] || return 1
    grep -Fq 'DRY RUN: tenant alpha containers custom-alpha-{postgres,postgres-game,redis}' "$FX/output" || return 1
    grep -q '^\[tenant-backup\] DRY RUN: tenant alpha .*; tree primary$' "$FX/output" &&
        grep -q '^\[tenant-backup\] DRY RUN: tenant gamma containers platform-gamma-.*; tree platform$' "$FX/output" || return 1
    platform_case beta gamma
    run
    [[ $STATUS == 0 ]] && grep -Fq 'DRY RUN: tenant beta refused: registered in both the primary and the platform tenant registry' "$FX/output" &&
        ! grep -Fq 'DRY RUN: tenant beta containers' "$FX/output"
}
platform_default_identity() {
    # Unset TENANT_PLATFORM_SECRETS_IDENTITY: the identity under the home of
    # the state dir owner, as getent reports it.
    platform_case gamma
    unset TENANT_PLATFORM_SECRETS_IDENTITY
    local identity=$FX/phome/.config/rpg-mmo/tenant-secrets/identity
    mkdir -p "${identity%/*}"
    printf 'AGE-SECRET-KEY-FAKE-PLATFORM-HOME\n' > "$identity"
    chmod 600 "$identity"
    export PATH=$WORK/getent-bin:$PATH GETENT_HOME=$FX/phome GETENT_UID
    GETENT_UID=$(stat -c %u "$PSTATE")
    run --apply --tenant gamma
    [[ $STATUS == 0 && $(row_for gamma) == $'offsite\tsuccess' ]] || return 1
    opened_with "$PSTATE/secrets/gamma.env.age" "$identity" || return 1
    # No passwd entry for the owner: the platform tenant fails, primary ones run.
    rm -rf -- "$FX/backups"
    export GETENT_UID=none
    run --apply
    [[ $STATUS == 1 && $(row_for gamma) == $'env\tfailed' && $(row_for alpha) == $'offsite\tsuccess' ]] || return 1
    grep -Fq 'cannot resolve the platform secrets identity' "$FX/output"
}
cases=0 failures=0 unavailable=0
check() {
    local label=$1; shift; cases=$((cases+1))
    if ( "$@" ); then printf '%02d PASS %s\n' "$cases" "$label"
    else printf '%02d FAIL %s\n' "$cases" "$label"; failures=$((failures+1)); fi
}
# Env-file cases need POSIX owner and mode bits. Git Bash noacl mounts fake
# them (see failure_log), so there these cases report NOT_AVAILABLE and the
# suite cannot pass; run it under WSL or Linux.
POSIX_FS=1
probe=$WORK/mode-probe
: > "$probe" && chmod 600 "$probe"
if [[ $(umask 022; stat -c %a "$probe" 2>/dev/null) != 600 || $(stat -c %u "$probe" 2>/dev/null) != "$EUID" ]]; then POSIX_FS=0; fi
rm -f -- "$probe"
check_env() {
    if [[ $POSIX_FS == 1 ]]; then check "$@"; return; fi
    cases=$((cases+1)) unavailable=$((unavailable+1))
    printf '%02d NOT_AVAILABLE %s (no POSIX owner/mode bits here)\n' "$cases" "$1"
}
check 'two tenants: all three stores, separate prefixes, successful manifests' two_succeed
check 'missing meta container alerts once and continues' missing_container postgres
check 'missing game container alerts once and continues' missing_container postgres-game
check 'missing Redis container alerts once and continues' missing_container redis
check 'missing env fails and alerts' missing_env
check 'notification failure preserves backup failure and continues' notify_fails
check 'dry run writes nothing and calls no backup or notification' dry_run
check 'repeatable tenant filter selects a tenant only once' filter
check 'zero tenants exits zero with an explicit message' empty_registry
check 'unknown selected tenant fails before writes' unknown_filter
check 'offsite failure alerts once and continues' offsite_fails
check 'ciphertext upload failure fails the tenant backup' secret_upload_fails
check 'missing encrypted store fails one tenant and continues' missing_store
for kind in secrets-symlink tls-symlink tls-directory; do
    check "unsafe ciphertext source ($kind) fails one tenant before any copy and continues" unsafe_source "$kind"
done
check 'legacy tenant fails with its migration command while other tenants back up' legacy_tenant
check 'secrets never enter output, argv logs, manifest or tenant logs' no_secrets
check 'failed tenant log preserves helper error, is private and is linked from result and manifest' failure_log
check 'only the newest fourteen tenant logs are retained' log_retention
check 'database names survive while Redis, all PostgreSQL passwords and AWS secrets are masked' secret_redaction
check 'failure lasts 1500 minutes and a later success resolves the same tenant labels' recovery_notification
check 'resolution delivery failure does not fail a successful backup' resolve_failure
check 'held run lock refuses apply without manifest or page, permits dry run and releases on exit' run_locked
check 'platform tree: both trees in one run, each tenant with its own state dir and identity' platform_both_trees
check 'platform tree: a store opened with the other tree identity fails that tenant only' platform_wrong_identity
check 'platform tree unset: platform registry ignored, output unchanged' platform_unset
check 'platform state dir equal to the primary one is read once with the primary identity' platform_same_dir
check 'tenant id in both registries is refused for that id only and paged' platform_duplicate_id
check 'tenant filter selects a platform tenant' platform_filter
check 'missing platform registry is zero platform tenants with one note; relative dir refused' platform_missing_registry
check 'dry run names the tree of each tenant and the refused duplicate' platform_dry_run
check 'default platform identity is under the home of the state dir owner' platform_default_identity
check_env 'unreadable platform registry fails the run before any backup work' platform_unreadable_registry
check_env 'env file 0600 owned by the running user supplies the offsite base' env_supplies_base
check_env 'env file mode 0400 is accepted' env_read_only_mode
check_env 'env file mode 0640 is refused before any backup work' env_group_readable
check_env 'missing env file is refused before any backup work' env_missing
check_env 'symlinked env file is refused before any backup work' env_symlink
check_env 'env file that is a directory is refused' env_directory
check_env 'env file owned by another uid is refused' env_foreign_owner
check_env 'unknown env key is refused naming only the key' env_unknown_key
check_env 'malformed lines, values and duplicate keys are refused naming only a line or key' env_malformed
check_env 'double-quoted value with bootstrap escapes reaches the offsite path' env_double_quoted
check_env 'single-quoted value is literal and reaches the offsite path' env_single_quoted
check_env 'credential loaded from the env file never enters output, argv logs or tenant logs' env_values_hidden
check_env 'a variable already set in the environment wins over the env file' env_environment_wins
if ((failures || !cases)); then printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1; fi
if ((unavailable)); then printf 'RESULT=INCOMPLETE (%d cases, 0 failures, %d not available)\n' "$cases" "$unavailable"; exit 1; fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
