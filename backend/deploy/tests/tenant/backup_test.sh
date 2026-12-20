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
chmod +x "$WORK/bin/docker" "$WORK/bin/notify"
export PATH=$WORK/bin:$PATH
export TENANT_BACKUP_NOTIFY_CMD=$WORK/bin/notify
export OFFSITE_AGE_CMD="bash $DEPLOY/db/tests/fake-age.sh"
export OFFSITE_AWS_CMD="bash $DEPLOY/db/tests/fake-aws.sh"
export OFFSITE_AGE_RECIPIENTS=age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq
export TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants
export TENANT_STATE_DIR=$FX/state TENANT_BACKUP_ROOT=$FX/backups
export FAKE_AWS_DIR=$FX/s3 FAKE_AGE_LOG=$FX/age.log
export AWS_ACCESS_KEY_ID=aws-id-marker AWS_SECRET_ACCESS_KEY=aws-secret-marker AWS_SESSION_TOKEN=aws-token-marker
unset OFFSITE_S3_ENDPOINT OFFSITE_AGE_RECIPIENTS_FILE OFFSITE_RETENTION_DAYS OFFSITE_MAX_AGE_HOURS \
    FAKE_AWS_FAIL_LS FAKE_AWS_FAIL_CP_MATCH FAKE_AWS_TRUNCATE_MATCH FAKE_AWS_CORRUPT_MATCH FAKE_AWS_FAIL_HEAD FAKE_AWS_FAIL_RM \
    FAKE_AGE_FAIL FAKE_AGE_PLAINTEXT BACKUP_KEEP
new_case() {
    rm -rf -- "$FX"
    mkdir -p "$FX/state/env" "$FX/state/secrets" "$FX/state/tls/alpha" "$FX/state/tls/beta"
    export TENANT_SECRETS_IDENTITY=$WORK/tenant-identity TENANT_AGE_CMD="bash $HERE/fake-age.sh" TENANT_AGE_KEYGEN_CMD="bash $HERE/fake-age.sh keygen"
    printf 'AGE-SECRET-KEY-FAKE-OFFLINE-ONLY\n' > "$TENANT_SECRETS_IDENTITY"
    chmod 600 "$TENANT_SECRETS_IDENTITY"
    printf 'age1fakeofflineonly\n' > "$WORK/recipients"
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$FX/state/tenants.tsv"
    local id
    for id in alpha beta; do
        printf 'tenant-%s\t/fixture/%s\trpg-t-%s\tcustom-%s\t21000\n' "$id" "$id" "$id" "$id" >> "$FX/state/tenants.tsv"
        printf '%s\n' POSTGRES_USER=pg-user-marker POSTGRES_DB=pg-db-marker \
            POSTGRES_GAME_USER=pg-user-marker POSTGRES_GAME_DB=pg-db-marker \
            '# REDIS_PASSWORD: encrypted' 'IGNORED=$(touch forbidden)' > "$FX/state/env/$id.env"
        printf '%s\n' REDIS_PASSWORD=redis-secret-marker POSTGRES_PASSWORD=pg-secret-marker POSTGRES_GAME_PASSWORD=pg-game-secret-marker POSTGRES_GAME_APP_PASSWORD=pg-app-secret-marker | bash "$HERE/fake-age.sh" -R "$WORK/recipients" > "$FX/state/secrets/$id.env.age"
        printf 'TLS-PRIVATE-marker\n' | bash "$HERE/fake-age.sh" -R "$WORK/recipients" > "$FX/state/tls/$id/tls.key.age"
    done
    unset MISSING_CONTAINER NOTIFY_FAIL FAKE_AWS_FAIL_CP_MATCH FAKE_AGE_FAIL LOG_SECRETS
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
cases=0 failures=0
check() {
    local label=$1; shift; cases=$((cases+1))
    if ( "$@" ); then printf '%02d PASS %s\n' "$cases" "$label"
    else printf '%02d FAIL %s\n' "$cases" "$label"; failures=$((failures+1)); fi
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
check 'legacy tenant fails with its migration command while other tenants back up' legacy_tenant
check 'secrets never enter output, argv logs, manifest or tenant logs' no_secrets
check 'failed tenant log preserves helper error, is private and is linked from result and manifest' failure_log
check 'only the newest fourteen tenant logs are retained' log_retention
check 'database names survive while Redis, all PostgreSQL passwords and AWS secrets are masked' secret_redaction
check 'failure lasts 1500 minutes and a later success resolves the same tenant labels' recovery_notification
check 'resolution delivery failure does not fail a successful backup' resolve_failure
check 'held run lock refuses apply without manifest or page, permits dry run and releases on exit' run_locked
if ((failures || !cases)); then printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1; fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
