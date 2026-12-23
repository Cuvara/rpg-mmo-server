#!/usr/bin/env bash
# Offline restore contract: real offsite/PostgreSQL/Redis helpers, fake tools.
# No Docker daemon, network, real identity or bucket is used.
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
    info) exit 0 ;;
    inspect)
        container=${@: -1}
        case ${3:-} in
            *State.Health*) [[ $container != "${UNHEALTHY_CONTAINER:-}" ]] && echo 'true healthy' || echo 'true unhealthy' ;;
            *State.Running*) echo true ;;
            *Config.Image*) echo redis:7.4-alpine ;;
            *Mounts*) echo fixture-live-volume ;;
            *) [[ $container == custom-alpha-redis ]] || exit 1 ;;
        esac
        exit 0 ;;
    compose)
        [[ ! -v REDISCLI_AUTH && ! -v REDIS_PASSWORD && ! -v PGPASSWORD ]] || exit 89
        [[ ${COMPOSE_NAME_PREFIX:-} == custom-alpha && ${COMPOSE_PROJECT_NAME:-} == rpg-t-alpha ]] || exit 90
        case " $* " in
            *' stop '*)
                echo writers-stop >> "$FX/mutations"
                [[ ${DATA_ON_STOP:-0} != 1 ]] || echo 1 > "$FX/player-rows" ;;
            *' run '*)
                [[ ! -v POSTGRES_GAME_APP_PASSWORD && ! -v REDIS_PASSWORD ]] || exit 91
                [[ $(cat "$TENANT_RUNTIME_SECRETS_DIR/POSTGRES_GAME_APP_PASSWORD") == app-secret-marker ]] || exit 91
                echo roles >> "$FX/mutations" ;;
            *' up '*)
                echo writers-start >> "$FX/mutations"
                [[ ${FAIL_WRITER_RESTART:-0} != 1 ]] || exit 111 ;;
            *) exit 92 ;;
        esac
        exit 0 ;;
    stop) echo redis-stop >> "$FX/mutations"; exit 0 ;;
    start)
        echo redis-restore >> "$FX/mutations"
        printf '6\n' > "$FX/redis-keys"; printf '2\n' > "$FX/redis-data"
        rm -f "$FX/sentinel"; exit 0 ;;
    run)
        echo redis-seed >> "$FX/mutations"
        if [[ " $* " == *' -i '* ]]; then cat > "$FX/injected.rdb"; else echo seed-id; fi
        exit 0 ;;
    rm) exit 0 ;;
    exec) shift ;;
    *) exit 93 ;;
esac
[[ ${1:-} != -i ]] || shift
auth=0 pguser=0 pgdb=0
while [[ ${1:-} == -e ]]; do
    case $2 in
        REDISCLI_AUTH) auth=1; [[ ${REDISCLI_AUTH:-} == redis-secret-marker ]] || exit 94 ;;
        PGUSER) pguser=1 ;;
        PGDATABASE) pgdb=1 ;;
        *) exit 95 ;;
    esac
    shift 2
done
container=$1; shift
if [[ $container == custom-alpha-redis ]]; then [[ $auth == 1 ]] || exit 96
elif [[ $container == rpg-redis-restore-seed-* ]]; then [[ $auth == 0 ]] || exit 97; fi
case $1 in
    psql)
        [[ $pguser == 1 && $pgdb == 1 ]] || exit 98
        sql=${@: -1}
        if [[ $container == custom-alpha-postgres ]]; then
            [[ ${PGUSER:-} == meta-user-marker && ${PGDATABASE:-} == game ]] || exit 99
            if [[ $sql == *'count(*)'* ]]; then
                # A real Nakama fresh DB contains the all-zero system user.
                if [[ $sql == *"WHERE id <> '00000000-0000-0000-0000-000000000000'::uuid"* ]]; then cat "$FX/meta-users"
                else echo 1; fi
            else echo 'users | approximate rows'; fi
        elif [[ $container == custom-alpha-postgres-game ]]; then
            [[ ${PGUSER:-} == game-user-marker && ${PGDATABASE:-} == gamestate ]] || exit 100
            if [[ $sql == *'count(*)'* ]]; then cat "$FX/player-rows"; else echo 'player_states | approximate rows'; fi
        else exit 101; fi ;;
    pg_restore)
        [[ -s $FX/$(basename "${@: -1}") ]] || exit 102
        if [[ " $* " == *' --clean '* ]]; then
            [[ $pguser == 1 && $pgdb == 1 ]] || exit 103
            # PGDATABASE does not select a target for pg_restore. Archive-only
            # validation (-f /dev/null) above needs no DB; a restore requires -d.
            database=''
            restore_args=("$@")
            for ((i=1; i<${#restore_args[@]}; i++)); do
                [[ ${restore_args[i]} != -d ]] || database=${restore_args[i+1]:-}
            done
            [[ -n $database ]] || { echo 'fixture pg_restore requires -d <db> for a restore' >&2; exit 110; }
            if [[ $container == custom-alpha-postgres ]]; then
                [[ ${PGUSER:-} == meta-user-marker && ${PGDATABASE:-} == game && $database == game ]] || exit 104
                echo pg-meta >> "$FX/mutations"
                if [[ ${FAIL_META_RESTORE:-0} == 1 ]]; then
                    echo 'fixture error: redis-secret-marker aws-secret-marker game gamestate' >&2; exit 1
                fi
                echo 5 > "$FX/meta-users"
            elif [[ $container == custom-alpha-postgres-game ]]; then
                [[ ${PGUSER:-} == game-user-marker && ${PGDATABASE:-} == gamestate && $database == gamestate ]] || exit 105
                echo pg-gamestate >> "$FX/mutations"; echo 7 > "$FX/player-rows"
            else exit 106; fi
        fi ;;
    sh)
        if [[ $3 == *'cat > '* ]]; then
            path=${3#*\'}; path=${path%\'}; cat > "$FX/$(basename "$path")"
        elif [[ $3 == *'redis-cli --scan'* ]]; then
            # The unchanged helper's live verification must receive auth too.
            echo 'durable:one string'
        else exit 107; fi ;;
    md5sum) md5sum "$FX/$(basename "$2")" ;;
    rm) rm -f -- "$FX/$(basename "${@: -1}")" ;;
    redis-cli)
        shift
        while [[ ${1:-} == --raw || ${1:-} == --no-auth-warning ]]; do shift; done
        case $1 in
            DBSIZE) if [[ $container == custom-alpha-redis ]]; then cat "$FX/redis-keys"; else echo 6; fi ;;
            EVAL) cat "$FX/redis-data" ;;
            PING) echo PONG ;;
            SET) touch "$FX/sentinel"; echo OK ;;
            EXISTS) if [[ $container == custom-alpha-redis && -f $FX/sentinel ]]; then echo 1; else echo 0; fi ;;
            CONFIG) echo OK ;;
            INFO) printf 'aof_rewrite_in_progress:0\naof_last_bgrewrite_status:ok\n' ;;
            SHUTDOWN) exit 1 ;;
            --scan) echo durable:one ;;
            *) exit 108 ;;
        esac ;;
    *) exit 109 ;;
esac
SHIM
chmod +x "$WORK/bin/docker"
cat > "$WORK/bin/chown" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == 65532:65532 ]]
SHIM
cat > "$WORK/bin/sudo" <<'SHIM'
#!/usr/bin/env bash
[[ ${1:-} == -n ]] || exit 1
shift
exec "$@"
SHIM
chmod +x "$WORK/bin/chown" "$WORK/bin/sudo"
export PATH=$WORK/bin:$PATH
export TENANT_STATE_DIR=$FX/state TENANT_LOCK_TIMEOUT=0
export TENANT_OFFSITE_S3_BASE=s3://fixture-bucket/tenants
export OFFSITE_AGE_CMD="bash $DEPLOY/db/tests/fake-age.sh"
export OFFSITE_AWS_CMD="bash $DEPLOY/db/tests/fake-aws.sh"
export FAKE_AWS_DIR=$FX/s3 FAKE_AGE_LOG=$FX/age.log
export AWS_ACCESS_KEY_ID=aws-id-marker AWS_SECRET_ACCESS_KEY=aws-secret-marker AWS_SESSION_TOKEN=aws-token-marker
SET_ID=20261214T181930Z
unset TENANT_ENVIRONMENTS_TSV TENANT_PREFLIGHT OFFSITE_S3_ENDPOINT TMPDIR
unset FAKE_AWS_FAIL_LS FAKE_AWS_FAIL_CP_MATCH FAKE_AWS_TRUNCATE_MATCH FAKE_AWS_CORRUPT_MATCH \
    FAKE_AWS_FAIL_HEAD FAKE_AWS_FAIL_RM FAKE_AGE_FAIL FAKE_AGE_PLAINTEXT
new_case() {
    rm -rf -- "$FX"
    mkdir -p "$FX/state/env" "$FX/s3/bucket/fixture-bucket/tenants/alpha/$SET_ID" "$FX/plain"
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$FX/state/tenants.tsv"
    local ports='' port kind src remote=$FX/s3/bucket/fixture-bucket/tenants/alpha/$SET_ID
    for port in {21000..21017}; do ports+=${ports:+,}$port; done
    printf 'tenant-alpha\t/fixture/alpha\trpg-t-alpha\tcustom-alpha\t%s\n' "$ports" >> "$FX/state/tenants.tsv"
    # Migrated tenant fixture: secrets live in age ciphertext; env keeps only
    # connection/config keys and comments.
    printf '%s\n' POSTGRES_USER=meta-user-marker POSTGRES_DB=game POSTGRES_GAME_USER=game-user-marker POSTGRES_GAME_DB=gamestate '# REDIS_PASSWORD: encrypted' 'IGNORED=$(touch forbidden-restore)' > "$FX/state/env/alpha.env"
    mkdir -p "$FX/state/secrets"
    printf 'AGE-SECRET-KEY-fixture\n' > "$FX/identity"
    export TENANT_SECRETS_IDENTITY=$FX/identity TENANT_AGE_CMD="bash $DEPLOY/tests/tenant/fake-age.sh" TENANT_AGE_KEYGEN_CMD="bash $DEPLOY/tests/tenant/fake-age.sh keygen" TENANT_RUNTIME_DIR=$FX/runtime TENANT_RUNTIME_FS_CHECK=skip
    printf 'age1fakeofflineonly\n' > "$FX/recipients"
    (
        source "$DEPLOY/tenant/secrets.sh"
        while IFS= read -r key; do
            case $key in
                POSTGRES_PASSWORD) value=meta-secret-marker ;;
                POSTGRES_GAME_PASSWORD) value=game-secret-marker ;;
                POSTGRES_GAME_APP_PASSWORD) value=app-secret-marker ;;
                REDIS_PASSWORD) value=redis-secret-marker ;;
                ANALYTICS_PLAYER_KEY) value=0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9 ;;
                *) value=fixture-secret-marker ;;
            esac
            printf '%s=%s\n' "$key" "$value"
        done < <(tenant_secret_keys)
    ) | bash "$DEPLOY/tests/tenant/fake-age.sh" -R "$FX/recipients" > "$FX/state/secrets/alpha.env.age"
    chmod 600 "$FX/identity" "$FX/state/secrets/alpha.env.age"
    printf '0\n' > "$FX/player-rows"; printf '0\n' > "$FX/meta-users"
    # Fresh stack: registry hash, map index and empty subscribed event streams.
    printf '5\n' > "$FX/redis-keys"; printf '0\n' > "$FX/redis-data"
    printf '# rpg-mmo offsite backup set\nformat=1\nset_id=%s\ngit_sha=fixture\n' "$SET_ID" > "$remote/manifest.txt"
    for kind in meta gamestate redis; do
        src=$kind-$SET_ID.dump
        if [[ $kind == redis ]]; then src=$kind-$SET_ID.rdb; printf 'REDIS0011 synthetic RDB\n' > "$FX/plain/$src"
        else printf 'PGDMP synthetic %s archive\n' "$kind" > "$FX/plain/$src"; fi
        bash "$DEPLOY/db/tests/fake-age.sh" -r age1fixture -o "$remote/$src.age" "$FX/plain/$src" || return 1
        printf 'file=%s.age sha256=%s bytes=%s source=%s\n' "$src" "$(sha256sum "$remote/$src.age" | cut -d' ' -f1)" \
            "$(wc -c < "$remote/$src.age" | tr -d '[:space:]')" "$src" >> "$remote/manifest.txt"
    done
    rm -f "$FX/age.log"
    unset UNHEALTHY_CONTAINER FAIL_META_RESTORE FAKE_AWS_CORRUPT_MATCH DATA_ON_STOP FAIL_WRITER_RESTART
}
run() {
    STATUS=0
    bash "$DEPLOY/tenant/restore-tenant.sh" "$@" > "$FX/output" 2>&1 || STATUS=$?
}
restore_alpha() { run alpha --set "$SET_ID" --identity "$FX/identity" --dir "$FX/restored" "$@"; }
no_actions() { [[ ! -e $FX/mutations && ! -e $FX/s3/calls.log && ! -e $FX/age.log && ! -e $FX/restored && ! -e $FX/state/.lock ]]; }
dry_run() {
    new_case || return 1
    local before after
    before=$(cksum "$FX/state/tenants.tsv" "$FX/state/env/alpha.env")
    restore_alpha
    after=$(cksum "$FX/state/tenants.tsv" "$FX/state/env/alpha.env")
    [[ $STATUS == 0 && $before == "$after" && ! -e $FX/docker.log ]] && no_actions && grep -Fq DRY\ RUN "$FX/output"
}
unknown_tenant() {
    new_case || return 1
    run unknown --latest --identity "$FX/identity" --apply
    [[ $STATUS == 1 && ! -e $FX/docker.log ]] && no_actions && grep -Fq 'not registered' "$FX/output"
}
has_data() {
    local store=$1
    new_case || return 1
    echo 1 > "$FX/$store"
    restore_alpha --apply
    [[ $STATUS == 1 ]] && no_actions && grep -Fq 'refusing overwrite without --force' "$FX/output"
}
data_after_stop() {
    local fail_restart=$1
    new_case || return 1
    export DATA_ON_STOP=1 FAIL_WRITER_RESTART=$fail_restart
    restore_alpha --apply
    [[ $STATUS == 1 && ! -e $FX/state/.lock ]] || return 1
    [[ $(cat "$FX/mutations") == $'writers-stop\nwriters-start' ]] || return 1
    [[ $(cat "$FX/player-rows") == 1 && $(cat "$FX/meta-users") == 0 && $(cat "$FX/redis-keys") == 5 ]] || return 1
    grep -Fq 'Restore refused after writer stop: tenant has data; nothing was restored.' "$FX/output" || return 1
    ! grep -Eq 'Restore incomplete|RESTORE_COMPLETE' "$FX/output" || return 1
    if [[ $fail_restart == 1 ]]; then
        grep -Fq "Writer restart failed; restart with: TENANT_STATE_DIR=$FX/state bash $DEPLOY/tenant/tenant.sh start alpha --apply" "$FX/output" &&
            ! grep -Fq 'Tenant writers restarted' "$FX/output"
    else
        grep -Fq 'Tenant writers restarted after refusal.' "$FX/output"
    fi
}
applies() {
    new_case || return 1
    # Ambient single-stack configuration must never redirect this restore.
    export BACKUP_KUBE_CONTEXT=forbidden-cluster DB_CONNECTION_MODE=host REDIS_CONNECTION_MODE=host
    restore_alpha --apply
    [[ $STATUS == 0 && ! -e $FX/state/.lock && -s $FX/injected.rdb && -s $FX/restored/meta-$SET_ID.dump ]] || return 1
    [[ $(cat "$FX/player-rows") == 7 && $(cat "$FX/meta-users") == 5 && $(cat "$FX/redis-keys") == 6 ]] || return 1
    [[ $(grep -Ec '^pg-(meta|gamestate)$' "$FX/mutations") == 2 ]] || return 1
    [[ $(sed -n '1p' "$FX/mutations") == writers-stop && $(tail -n 2 "$FX/mutations") == $'roles\nwriters-start' ]] || return 1
    grep -Fq 'gamestate.player_states=7 meta.users_without_system=5 redis.keys=6' "$FX/output" || return 1
    grep -Eq "^RESTORE_COMPLETE tenant=alpha set=$SET_ID elapsed_seconds=[0-9]+$" "$FX/output" || return 1
    grep -Fq 'After Redis restore:' "$FX/output" || return 1
    grep -Fq 'custom-alpha-postgres pg_restore -d game --clean ' "$FX/docker.log" &&
        grep -Fq 'custom-alpha-postgres-game pg_restore -d gamestate --clean ' "$FX/docker.log" &&
        grep -Fq 'custom-alpha-redis' "$FX/docker.log" && ! grep -Fq 'forbidden-cluster' "$FX/docker.log"
}
forced() {
    new_case || return 1
    echo 3 > "$FX/player-rows"; echo 2 > "$FX/meta-users"; echo 4 > "$FX/redis-data"
    restore_alpha --apply --force
    [[ $STATUS == 0 ]] && grep -Fq RESTORE_COMPLETE "$FX/output"
}
no_secrets() {
    applies || return 1
    local marker
    for marker in meta-user-marker game-user-marker meta-secret-marker game-secret-marker app-secret-marker redis-secret-marker \
        aws-id-marker aws-secret-marker aws-token-marker AGE-SECRET-KEY-fixture; do
        ! grep -Fq "$marker" "$FX/output" "$FX/docker.log" "$FX/age.log" "$FX/s3/calls.log" || return 1
    done
    for marker in meta-secret-marker game-secret-marker app-secret-marker redis-secret-marker fixture-secret-marker; do
        ! grep -rFq "$marker" "$FX/state" || return 1
    done
    [[ ! -e forbidden-restore ]] && grep -Fq -- '-e PGUSER -e PGDATABASE' "$FX/docker.log" && grep -Fq -- '-e REDISCLI_AUTH' "$FX/docker.log"
}
bad_set() {
    new_case || return 1
    run alpha --set '../../other-tenant' --identity "$FX/identity" --apply
    [[ $STATUS == 2 && ! -e $FX/docker.log ]] && no_actions
}
latest() {
    new_case || return 1
    run alpha --latest --identity "$FX/identity" --dir "$FX/restored" --apply
    [[ $STATUS == 0 ]] && grep -Fq "RESTORE_COMPLETE tenant=alpha set=$SET_ID" "$FX/output" &&
        ! grep -Fq 's3://fixture-bucket/tenants/beta' "$FX/s3/calls.log"
}
unhealthy() {
    new_case || return 1
    export UNHEALTHY_CONTAINER=custom-alpha-postgres-game
    restore_alpha --apply --force
    [[ $STATUS == 1 ]] && no_actions && grep -Fq 'must be running and healthy' "$FX/output"
}
corrupt_set() {
    new_case || return 1
    export FAKE_AWS_CORRUPT_MATCH=gamestate-
    restore_alpha --apply
    [[ $STATUS == 1 && ! -e $FX/mutations && ! -e $FX/age.log && ! -e $FX/state/.lock ]] && grep -Fq 'sha256 mismatch' "$FX/output"
}
missing_redis() {
    new_case || return 1
    local manifest=$FX/s3/bucket/fixture-bucket/tenants/alpha/$SET_ID/manifest.txt
    sed '/^file=redis-/d' "$manifest" > "$manifest.new"; mv "$manifest.new" "$manifest"
    restore_alpha --apply
    [[ $STATUS == 1 && ! -e $FX/mutations && ! -e $FX/state/.lock ]] && grep -Fq 'must contain meta, gamestate and Redis' "$FX/output"
}
partial_failure() {
    new_case || return 1
    export FAIL_META_RESTORE=1
    restore_alpha --apply
    [[ $STATUS == 1 && ! -e $FX/state/.lock && -s $FX/restored/meta-$SET_ID.dump ]] || return 1
    grep -Fxq pg-meta "$FX/mutations" && ! grep -Eq '^pg-gamestate$|^writers-start$' "$FX/mutations" &&
        grep -Fq 'writers remain stopped' "$FX/output" && ! grep -Fq RESTORE_COMPLETE "$FX/output" &&
        grep -Fq 'fixture error: [REDACTED] [REDACTED] game gamestate' "$FX/output"
}
nonempty_workdir() {
    new_case || return 1
    mkdir "$FX/restored"; echo keep > "$FX/restored/keep"
    restore_alpha --apply
    [[ $STATUS == 1 && $(cat "$FX/restored/keep") == keep && ! -e $FX/mutations && ! -e $FX/s3/calls.log ]] &&
        grep -Fq 'work directory must be new or empty' "$FX/output"
}
conflicting_selectors() {
    new_case || return 1
    restore_alpha --latest --apply
    [[ $STATUS == 2 && ! -e $FX/docker.log ]] && no_actions
}
private_workdir_cleanup() {
    local failure=$1 workdir
    new_case || return 1
    # Confine every helper's temporary files to this fixture. The wrapper's
    # printed work directory must disappear while its parent remains intact.
    mkdir "$FX/tmp"
    export TMPDIR=$FX/tmp
    case $failure in
        download) export FAKE_AWS_CORRUPT_MATCH=gamestate- ;;
        restore) export FAIL_META_RESTORE=1 ;;
    esac
    run alpha --set "$SET_ID" --identity "$FX/identity" --apply
    workdir=$(sed -n 's/^\[tenant-restore\] work directory (plaintext; automatically removed on exit): //p' "$FX/output")
    [[ $workdir == "$TMPDIR/"* && ! -e $workdir && -d $TMPDIR && ! -e $FX/state/.lock ]] || return 1
    if [[ $failure == none ]]; then
        [[ $STATUS == 0 ]] && grep -Fq RESTORE_COMPLETE "$FX/output"
    else
        [[ $STATUS == 1 ]] && ! grep -Fq RESTORE_COMPLETE "$FX/output"
    fi
}
cases=0 failures=0
check() {
    local label=$1; shift; cases=$((cases+1))
    if ( "$@" ); then printf '%02d PASS %s\n' "$cases" "$label"
    else printf '%02d FAIL %s\n' "$cases" "$label"; failures=$((failures+1)); fi
}
check 'dry run writes nothing and calls no Docker, age or S3 tool' dry_run
check 'unregistered tenant refuses before Docker or downloads' unknown_tenant
check 'player rows refuse overwrite before any action' has_data player-rows
check 'non-system Nakama users refuse overwrite before any action' has_data meta-users
check 'non-bootstrap Redis keys refuse overwrite before any action' has_data redis-data
check 'data flushed during writer stop refuses restore and restarts writers' data_after_stop 0
check 'writer restart failure after refusal prints the exact recovery command' data_after_stop 1
check 'fresh system user and bootstrap Redis pass; all three real helpers target registry containers' applies
check '--force replaces an existing dataset' forced
check 'credentials absent from argv and output; env file never executed' no_secrets
check 'invalid set id exits 2 before any action' bad_set
check '--latest resolves only the selected tenant prefix' latest
check 'unhealthy data container refuses even with --force' unhealthy
check 'corrupt ciphertext refuses before decrypt or stopping writers' corrupt_set
check 'set without Redis refuses before stopping writers' missing_redis
check 'helper failure leaves writers stopped, unlocks and redacts only secrets' partial_failure
check 'existing nonempty work directory is preserved and refused' nonempty_workdir
check '--set and --latest together refuse' conflicting_selectors
check 'wrapper-created plaintext work directory is removed after success' private_workdir_cleanup none
check 'wrapper-created work directory is removed after download verification failure' private_workdir_cleanup download
check 'wrapper-created plaintext work directory is removed after restore failure' private_workdir_cleanup restore
if ((failures || !cases)); then printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"; exit 1; fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
