#!/usr/bin/env bash
# Offline contract tests for host/sync-tenant-tree.sh. Self-contained: every path lives in a
# temp directory, the script runs without root (SYNC_TREE_ALLOW_NONROOT=1, --owner = the
# current user), and PATH shims stand in for the host tools.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
SYNC=$DEPLOY/host/sync-tenant-tree.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT

ME=$(id -un)
SHA=0123456789abcdef0123456789abcdef01234567
SHA2=fedcba9876543210fedcba9876543210fedcba98
REPO=$WORK/repo
TARGET=$WORK/target
HOME_DIR=$WORK/home
HOLD=$WORK/hold
RT=$WORK/runtime
SHIMS=$WORK/shims
ARCHIVE=$WORK/repo.tar
CALLS=$WORK/tenant-calls
PASS=0
FAIL=0

linux_host() { [[ $(uname -s) == Linux ]]; }

ok() { PASS=$((PASS + 1)); printf 'ok   %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL %s\n' "$1"; [[ -z ${2:-} ]] || printf '     %s\n' "$2"; }
check() { # check <name> <command...>
    local name=$1
    shift
    if "$@"; then ok "$name"; else bad "$name"; fi
}
contains() { [[ $OUTPUT == *"$1"* ]]; }
lacks() { [[ $OUTPUT != *"$1"* ]]; }

# Host tool shims so the prerequisite report is deterministic everywhere. Real
# age-keygen is used on Linux when present; otherwise a shim that writes a fake key.
mkdir -p "$SHIMS"
for tool in age python3 openssl curl go; do
    printf '#!/usr/bin/env bash\nexit 0\n' > "$SHIMS/$tool"
    chmod +x "$SHIMS/$tool"
done
# docker: `docker ps -q --filter label=com.docker.compose.project=<p>` prints a container id
# when <p> is one of the space-separated projects in FAKE_RUNNING; anything else exits 0 silently.
# It fails (exit 1) for the project named in FAKE_DOCKER_FAIL.
cat > "$SHIMS/docker" <<'SHIM'
#!/usr/bin/env bash
if [ "${1:-}" = ps ]; then
    for arg in "$@"; do
        case "$arg" in
            label=com.docker.compose.project=*)
                project=${arg#label=com.docker.compose.project=}
                [ "$project" != "${FAKE_DOCKER_FAIL:-}" ] || { echo "fake docker failed" >&2; exit 1; }
                for running in ${FAKE_RUNNING:-}; do
                    [ "$running" != "$project" ] || { echo "c0ffee-$project"; exit 0; }
                done ;;
        esac
    done
fi
exit 0
SHIM
chmod +x "$SHIMS/docker"
REAL_ID=$(command -v id)
cat > "$SHIMS/id" <<SHIM
#!/usr/bin/env bash
# The test user is rarely in the docker group; report it as a member.
if [ "\${1:-}" = -nG ]; then echo docker; exit 0; fi
exec "$REAL_ID" "\$@"
SHIM
chmod +x "$SHIMS/id"
if ! { linux_host && command -v age-keygen > /dev/null 2>&1; }; then
    cat > "$SHIMS/age-keygen" <<'SHIM'
#!/usr/bin/env bash
case "${1:-}" in
    -o) [[ ! -e ${2:-} ]] || { echo 'refusing to overwrite' >&2; exit 1; }
        (umask 077; printf 'AGE-SECRET-KEY-FAKE-TEST-ONLY\n' > "$2")
        echo 'Public key: age1faketestonly' >&2 ;;
    -y) printf 'age1faketestonly\n' ;;
    *) exit 2 ;;
esac
SHIM
    chmod +x "$SHIMS/age-keygen"
fi

# A fake tenant.sh. `list` prints the registry listing (three tenants: alpha, beta and gamma);
# `start` appends "<argv>|<cwd basename>|<TENANT_RUNTIME_DIR>" to $TENANT_CALLS and fails for
# the tenant named in $FAKE_FAIL. `list` fails when $FAKE_LIST_FAIL is set.
fake_tenant_sh() { # fake_tenant_sh <path> <version>
    cat > "$1" <<'FAKE'
#!/usr/bin/env bash
# fake tenant.sh VERSION
case "${1:-}" in
    list)
        [ -z "${FAKE_LIST_FAIL:-}" ] || { echo "fake list failed" >&2; exit 1; }
        printf 'TENANT\tPROJECT\tPORT_BLOCK\tGATEWAY\tGAME_UDP\tNAKAMA_HTTP\tTIER\n'
        for t in alpha beta gamma; do printf '%s\trpg-t-%s\t10000-10009\t1\t2\t3\tstarter\n' "$t" "$t"; done ;;
    start)
        printf '%s|%s|%s\n' "$*" "${PWD##*/}" "${TENANT_RUNTIME_DIR:-}" >> "$TENANT_CALLS"
        [ "${2:-}" != "${FAKE_FAIL:-}" ] || { echo "fake start failed: $2" >&2; exit 1; } ;;
    *) exit 2 ;;
esac
FAKE
    sed -i "s/VERSION/$2/" "$1"
    chmod 755 "$1"
}

# A tiny "repository": tracked files only. The archive also carries paths the overlay must
# never write (a state file, a .so, a .env) to prove the exclusion holds.
make_archive() { # make_archive <file> [with-tenant-sh|without-tenant-sh] [extras]
    local out=$1 variant=${2:-with-tenant-sh} extras=${3:-0}
    rm -rf -- "$REPO"
    mkdir -p "$REPO/backend/deploy/tenant" "$REPO/backend/deploy/modules"
    if [[ $variant == with-tenant-sh ]]; then
        printf '#!/usr/bin/env bash\necho tenant v2\n' > "$REPO/backend/deploy/tenant/tenant.sh"
        chmod 755 "$REPO/backend/deploy/tenant/tenant.sh"
    fi
    printf '#!/usr/bin/env bash\necho preflight v2\n' > "$REPO/backend/deploy/preflight-isolation.sh"
    chmod 755 "$REPO/backend/deploy/preflight-isolation.sh"
    printf 'lib v2\n' > "$REPO/backend/deploy/tenant/lib.sh"
    printf 'new tracked file\n' > "$REPO/backend/deploy/tenant/added-later.txt"
    printf 'example\n' > "$REPO/backend/deploy/.env.example"
    if [[ ${4:-} == overlay ]]; then
        fake_tenant_sh "$REPO/backend/deploy/tenant/tenant.sh" v2
        printf 'services: v2\n' > "$REPO/backend/deploy/docker-compose.yml"
        printf 'tls: v2\n' > "$REPO/backend/deploy/docker-compose.tls.yml"
        printf 'map02: v2\n' > "$REPO/backend/deploy/tenant/compose.map02.yml"
        printf '#!/bin/sh\necho entrypoint v2\n' > "$REPO/backend/deploy/tenant/tenant-secret-entrypoint.sh"
    fi
    if [[ $extras == 1 ]]; then
        mkdir -p "$REPO/backend/deploy/tenant/state/env"
        printf 'INJECTED\n' > "$REPO/backend/deploy/tenant/state/env/injected.env"
        printf 'INJECTED\n' > "$REPO/backend/deploy/tenant/state/tenants.tsv"
        printf 'INJECTED\n' > "$REPO/backend/deploy/modules/x.so"
        printf 'INJECTED\n' > "$REPO/backend/deploy/.env"
    fi
    tar -cf "$out" -C "$REPO" backend
}

# The deployed tree: an old copy plus untracked runtime state.
make_target() {
    rm -rf -- "$TARGET" "$HOME_DIR" "$RT" "$HOLD"
    mkdir -p "$TARGET/backend/deploy/tenant/state/env" "$TARGET/backend/deploy/tenant/state/tls/acme" \
        "$TARGET/backend/deploy/modules" "$HOME_DIR"
    printf '#!/usr/bin/env bash\necho tenant v1\n' > "$TARGET/backend/deploy/tenant/tenant.sh"
    chmod 755 "$TARGET/backend/deploy/tenant/tenant.sh"
    printf 'lib v1\n' > "$TARGET/backend/deploy/tenant/lib.sh"
    printf 'environment\tdeploy_dir\nacme\t/x\n' > "$TARGET/backend/deploy/tenant/state/tenants.tsv"
    printf 'JWT_SECRET=state-secret\n' > "$TARGET/backend/deploy/tenant/state/env/acme.env"
    printf 'tls-bytes\n' > "$TARGET/backend/deploy/tenant/state/tls/acme/tls.crt"
    printf 'built-plugin\n' > "$TARGET/backend/deploy/modules/x.so"
    printf 'SECRET=local-env\n' > "$TARGET/backend/deploy/.env"
    printf 'untracked runtime note\n' > "$TARGET/backend/deploy/tenant/watch-note.txt"
    # make_target overlay-old|overlay-same: a tree with a fake tenant.sh and the overlay files,
    # at the old content (the archive changes them) or at the archive's content (it does not).
    case "${1:-}" in
        overlay-old|overlay-same)
            local v=v1
            [[ $1 == overlay-same ]] && v=v2
            fake_tenant_sh "$TARGET/backend/deploy/tenant/tenant.sh" v1
            printf 'services: %s\n' "$v" > "$TARGET/backend/deploy/docker-compose.yml"
            printf 'tls: %s\n' "$v" > "$TARGET/backend/deploy/docker-compose.tls.yml"
            printf 'map02: %s\n' "$v" > "$TARGET/backend/deploy/tenant/compose.map02.yml"
            printf '#!/bin/sh\necho entrypoint %s\n' "$v" > "$TARGET/backend/deploy/tenant/tenant-secret-entrypoint.sh"
            ;;
    esac
}

snapshot() {
    (cd "$TARGET" && { find . -type f -print0 | sort -z | xargs -0 cksum; find . | sort; })
}
runtime_state() {
    (cd "$TARGET/backend/deploy" && cat tenant/state/tenants.tsv tenant/state/env/acme.env \
        tenant/state/tls/acme/tls.crt modules/x.so .env tenant/watch-note.txt | cksum)
}

run_sync() {
    STATUS=0
    OUTPUT=$(env SYNC_TREE_ALLOW_NONROOT=1 SYNC_TREE_HOLD_FILES="$HOLD" SYNC_TREE_OWNER_HOME="$HOME_DIR" \
        TENANT_RUNTIME_DIR="$RT" TENANT_RUNTIME_FS_CHECK=skip PATH="$SHIMS:$PATH" \
        TENANT_CALLS="$CALLS" FAKE_RUNNING="${FAKE_RUNNING:-}" FAKE_FAIL="${FAKE_FAIL:-}" \
        FAKE_LIST_FAIL="${FAKE_LIST_FAIL:-}" FAKE_DOCKER_FAIL="${FAKE_DOCKER_FAIL:-}" \
        bash "$SYNC" "$@" 2>&1) || STATUS=$?
}
sync_args() { # the common argument set; extra arguments are appended
    run_sync --archive "$ARCHIVE" --commit "$SHA" --target "$TARGET" --owner "$ME" "$@"
}

# ---------------------------------------------------------------------------------------
make_archive "$ARCHIVE" with-tenant-sh 1
make_target

# 1. dry run changes nothing
before=$(snapshot)
sync_args
after=$(snapshot)
check "dry run exits 0" test "$STATUS" -eq 0
check "dry run changes nothing" test "$before" = "$after"
check "dry run says so" contains 'dry run'
check "dry run prints the plan" contains "plan: commit $SHA over $TARGET"
check "dry run reports prerequisites" contains 'prereq docker: ok'
check "dry run reports a missing identity" contains 'prereq age-identity: missing'
check "dry run writes no COMMIT" test ! -e "$TARGET/COMMIT"

# 1b. dry run with --create-identity still creates nothing
sync_args --create-identity
check "dry run ignores --create-identity" test ! -e "$HOME_DIR/.config"

# 2. apply without an identity: tree written, then exit 4 for the missing prerequisite
state_before=$(runtime_state)
sync_args --apply
check "apply with no identity exits 4" test "$STATUS" -eq 4
check "apply prints the applied line" contains "sync-tenant-tree: commit $SHA applied to $TARGET"
check "apply names the missing identity" contains 'prereq age-identity: missing'

# 3. the overlay: tracked files in, untracked runtime state byte-identical
check "tracked file replaced" grep -q 'tenant v2' "$TARGET/backend/deploy/tenant/tenant.sh"
check "tracked file added" test -f "$TARGET/backend/deploy/tenant/added-later.txt"
check "archive mode kept (executable)" test -x "$TARGET/backend/deploy/tenant/tenant.sh"
if linux_host; then
    check "applied file is not group- or other-writable" test "$(( 8#$(stat -c '%a' "$TARGET/backend/deploy/tenant/tenant.sh") & 022 ))" -eq 0
fi
check "COMMIT holds the sha" test "$(cat "$TARGET/COMMIT")" = "$SHA"
check "state, .so, .env and untracked file byte-identical" test "$state_before" = "$(runtime_state)"
check "state file from the archive not written" test ! -e "$TARGET/backend/deploy/tenant/state/env/injected.env"
check "state registry not overwritten by the archive" grep -q 'acme' "$TARGET/backend/deploy/tenant/state/tenants.tsv"
check ".so not overwritten by the archive" grep -q 'built-plugin' "$TARGET/backend/deploy/modules/x.so"
check ".env not overwritten by the archive" grep -q 'local-env' "$TARGET/backend/deploy/.env"
check "nothing deleted" test -f "$TARGET/backend/deploy/tenant/watch-note.txt"
check "staging directory removed" test -z "$(find "$TARGET" -maxdepth 1 -name '.sync-tenant-tree.*')"

# 4. --create-identity creates a private identity and prints only the public recipient
sync_args --apply --create-identity
IDENTITY=$HOME_DIR/.config/rpg-mmo/tenant-secrets/identity
check "create-identity: exit 0" test "$STATUS" -eq 0
check "create-identity: identity exists" test -f "$IDENTITY"
if linux_host; then
    check "create-identity: identity mode 0600" test "$(stat -c '%a' "$IDENTITY")" = 600
    check "create-identity: directory mode 0700" test "$(stat -c '%a' "$(dirname "$IDENTITY")")" = 700
fi
check "create-identity: public recipient printed" contains 'identity recipient (public): age1'
check "create-identity: private key never printed" lacks 'AGE-SECRET-KEY'
check "create-identity: prerequisites ok" lacks ': missing'
check "state still byte-identical after the second apply" test "$state_before" = "$(runtime_state)"

# 4b. an existing identity is never replaced
key_before=$(cksum < "$IDENTITY")
sync_args --apply --create-identity
check "existing identity left alone" test "$key_before" = "$(cksum < "$IDENTITY")"
check "existing identity reported" contains 'identity: exists, not touched'
check "re-apply exits 0" test "$STATUS" -eq 0

# 5. input validation: exit 2
for bad_sha in abc 0123456789ABCDEF0123456789ABCDEF01234567 "${SHA}0" ''; do
    run_sync --archive "$ARCHIVE" --commit "$bad_sha" --target "$TARGET" --owner "$ME"
    check "bad sha '${bad_sha:0:12}' exits 2" test "$STATUS" -eq 2
done
run_sync --archive "$ARCHIVE" --target "$TARGET" --owner "$ME"
check "missing --commit exits 2" test "$STATUS" -eq 2
run_sync --commit "$SHA" --target "$TARGET" --owner "$ME"
check "missing --archive exits 2" test "$STATUS" -eq 2
run_sync --archive "$ARCHIVE" --commit "$SHA" --target "$WORK/nope" --owner "$ME"
check "missing target exits 2" test "$STATUS" -eq 2
run_sync --archive "$ARCHIVE" --commit "$SHA" --target relative/path --owner "$ME"
check "relative target exits 2" test "$STATUS" -eq 2
run_sync --archive "$ARCHIVE" --commit "$SHA" --target "$TARGET" --owner no-such-user-sync-test
check "unknown owner exits 2" test "$STATUS" -eq 2
run_sync --bogus
check "unknown argument exits 2" test "$STATUS" -eq 2

# 6. a held tenant state lock refuses (exit 3) and changes nothing
make_target
LOCK=$TARGET/backend/deploy/tenant/state/.lock
mkdir -p "$LOCK"
printf '%s\n' "$$" > "$LOCK/pid"
before=$(snapshot)
sync_args --apply
check "live lock exits 3" test "$STATUS" -eq 3
check "live lock names the lock" contains 'tenant state lock held'
check "live lock changes nothing" test "$before" = "$(snapshot)"
sync_args
check "dry run also refuses under a lock" test "$STATUS" -eq 3
sync_args --apply --hold-ok
check "--hold-ok does not bypass a lock" test "$STATUS" -eq 3
printf '999999\n' > "$LOCK/pid"
sync_args --apply
check "stale lock exits 3" test "$STATUS" -eq 3
check "stale lock says stale" contains 'stale lock'
rm -rf -- "$LOCK"

# 7. a valid deploy hold refuses; --hold-ok proceeds; an expired hold is ignored
make_target
soon=$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%SZ)
printf 'owner=test\ntask=sync\nexpires=%s\n' "$soon" > "$HOLD"
before=$(snapshot)
sync_args --apply
check "valid hold exits 3" test "$STATUS" -eq 3
check "valid hold names the hold" contains 'deploy hold in force'
check "valid hold changes nothing" test "$before" = "$(snapshot)"
sync_args --apply --hold-ok --create-identity
check "--hold-ok proceeds" test "$STATUS" -eq 0
check "--hold-ok applies the commit" test "$(cat "$TARGET/COMMIT")" = "$SHA"
check "--hold-ok leaves the hold file alone" test -f "$HOLD"

make_target
printf 'owner=test\nexpires=%s\n' "$(date -u -d '-1 hour' +%Y-%m-%dT%H:%M:%SZ)" > "$HOLD"
sync_args
check "expired hold ignored" test "$STATUS" -eq 0
printf 'owner=test\n' > "$HOLD"
sync_args
check "hold without expires= refuses" test "$STATUS" -eq 3
rm -f -- "$HOLD"

# 8. archives that are not repository archives are refused, nothing is written
make_target
BAD_ARCHIVE=$WORK/no-tenant.tar
make_archive "$BAD_ARCHIVE" without-tenant-sh
before=$(snapshot)
run_sync --archive "$BAD_ARCHIVE" --commit "$SHA" --target "$TARGET" --owner "$ME" --apply
check "archive without tenant.sh exits 1" test "$STATUS" -eq 1
check "archive without tenant.sh is named" contains 'backend/deploy/tenant/tenant.sh'
check "archive without tenant.sh changes nothing" test "$before" = "$(snapshot)"
printf 'not a tar\n' > "$WORK/garbage.tar"
run_sync --archive "$WORK/garbage.tar" --commit "$SHA" --target "$TARGET" --owner "$ME" --apply
check "unreadable archive exits 1" test "$STATUS" -eq 1
check "unreadable archive changes nothing" test "$before" = "$(snapshot)"

# 9. the archive can arrive on stdin (the documented ssh pipe)
make_archive "$ARCHIVE" with-tenant-sh 1
make_target
STATUS=0
OUTPUT=$(env SYNC_TREE_ALLOW_NONROOT=1 SYNC_TREE_HOLD_FILES="$HOLD" SYNC_TREE_OWNER_HOME="$HOME_DIR" \
    TENANT_RUNTIME_DIR="$RT" TENANT_RUNTIME_FS_CHECK=skip PATH="$SHIMS:$PATH" \
    bash "$SYNC" --archive - --commit "$SHA2" --target "$TARGET" --owner "$ME" --apply --create-identity \
    < "$ARCHIVE" 2>&1) || STATUS=$?
check "stdin archive applies" test "$STATUS" -eq 0
check "stdin archive records its commit" test "$(cat "$TARGET/COMMIT")" = "$SHA2"
check "stdin archive replaced tenant.sh" grep -q 'tenant v2' "$TARGET/backend/deploy/tenant/tenant.sh"

# 10. without root and without the test switch the script refuses
if [[ $(id -u) -ne 0 ]]; then
    STATUS=0
    OUTPUT=$(env PATH="$SHIMS:$PATH" bash "$SYNC" --archive "$ARCHIVE" --commit "$SHA" --target "$TARGET" \
        --owner "$ME" 2>&1) || STATUS=$?
    check "non-root without the switch exits 1" test "$STATUS" -eq 1
    check "non-root refusal says root" contains 'must run as root'
fi

# 11. a missing tool shows up as a prerequisite line
make_target
export TENANT_AGE_CMD=no-such-age-tool-for-sync-test
sync_args
check "missing age reported" contains 'prereq age: missing'
check "dry run with a missing prerequisite still exits 0" test "$STATUS" -eq 0
sync_args --apply --create-identity
check "apply with a missing prerequisite exits 4" test "$STATUS" -eq 4
unset TENANT_AGE_CMD

# 12. a planted COMMIT symlink is refused before anything is written, and never followed
make_target
printf 'victim\n' > "$WORK/victim"
ln -s "$WORK/victim" "$TARGET/COMMIT"
before=$(snapshot)
sync_args --apply --create-identity
check "COMMIT symlink exits 3" test "$STATUS" -eq 3
check "COMMIT symlink is named" contains 'COMMIT is a symlink'
check "COMMIT symlink changes nothing" test "$before" = "$(snapshot)"
check "COMMIT symlink target untouched" test "$(cat "$WORK/victim")" = victim
rm -f -- "$TARGET/COMMIT"
sync_args --apply --create-identity
check "COMMIT written as a regular file" test -f "$TARGET/COMMIT" -a ! -L "$TARGET/COMMIT"
check "COMMIT mode 0644" test "$(stat -c %a "$TARGET/COMMIT")" = 644

# 13. running tenants are recreated after an overlay change (compose files, entrypoint)
# alpha and beta run, gamma is registered but stopped. The fake tenant.sh records every start.
recreate_case() { # recreate_case <overlay-old|overlay-same> <running projects> <sync args...>
    local variant=$1 running=$2
    shift 2
    rm -f -- "$CALLS"
    make_archive "$ARCHIVE" with-tenant-sh 0 overlay
    make_target "$variant"
    FAKE_RUNNING=$running sync_args "$@"
}
calls() { [[ -f $CALLS ]] && cat "$CALLS"; }
no_calls() { [[ ! -s $CALLS ]]; }
BOTH=$(printf 'start alpha --apply|deploy|%s\nstart beta --apply|deploy|%s' "$RT" "$RT")

recreate_case overlay-old "rpg-t-alpha rpg-t-beta" --apply --create-identity
check "recreate: exit 0" test "$STATUS" -eq 0
check "recreate: overlay change reported" contains 'backend/deploy/docker-compose.yml'
check "recreate: running tenants recreated in order, from deploy dir, with TENANT_RUNTIME_DIR" test "$(calls)" = "$BOTH"
check "recreate: alpha reported ok" contains 'start alpha --apply: ok'
check "recreate: beta reported ok" contains 'start beta --apply: ok'
check "recreate: stopped tenant left alone" lacks 'gamma'
check "recreate: overlay file written before recreate" grep -q 'services: v2' "$TARGET/backend/deploy/docker-compose.yml"

# the entrypoint alone is enough
rm -f -- "$CALLS"
make_target overlay-same
printf '#!/bin/sh\necho entrypoint v1\n' > "$TARGET/backend/deploy/tenant/tenant-secret-entrypoint.sh"
FAKE_RUNNING="rpg-t-beta" sync_args --apply --create-identity
check "recreate: entrypoint change alone recreates" test "$(calls)" = "$(printf 'start beta --apply|deploy|%s' "$RT")"
check "recreate: entrypoint change is named" contains 'tenant-secret-entrypoint.sh'

# docker-compose.tls.yml alone is enough (tenant_compose_args loads it for every TLS tenant)
rm -f -- "$CALLS"
make_target overlay-same
printf 'tls: v1\n' > "$TARGET/backend/deploy/docker-compose.tls.yml"
FAKE_RUNNING="rpg-t-alpha" sync_args --apply --create-identity
check "recreate: tls compose change alone recreates" test "$(calls)" = "$(printf 'start alpha --apply|deploy|%s' "$RT")"
check "recreate: tls compose change is named" contains 'backend/deploy/docker-compose.tls.yml'
check "recreate: tls compose change names only that file" lacks 'docker-compose.yml'
# a tls compose file that the target never had is also a change
rm -f -- "$CALLS"
make_target overlay-same
rm -f -- "$TARGET/backend/deploy/docker-compose.tls.yml"
FAKE_RUNNING="rpg-t-alpha" sync_args --apply --create-identity
check "recreate: new tls compose file recreates" test "$(calls)" = "$(printf 'start alpha --apply|deploy|%s' "$RT")"

# unchanged overlay: nothing recreated, tenant.sh is not even asked
recreate_case overlay-same "rpg-t-alpha rpg-t-beta" --apply --create-identity
check "no overlay change: exit 0" test "$STATUS" -eq 0
check "no overlay change: nothing recreated" no_calls
check "no overlay change: says so" contains 'unchanged, no tenant recreate needed'
check "no overlay change: no recreate line" lacks 'recreate alpha'

# --no-recreate: nothing started; the needed recreates and the exact command are printed
recreate_case overlay-old "rpg-t-alpha rpg-t-beta" --apply --create-identity --no-recreate
check "--no-recreate: exit 0" test "$STATUS" -eq 0
check "--no-recreate: nothing recreated" no_calls
check "--no-recreate: alpha needed" contains 'recreate-needed alpha'
check "--no-recreate: beta needed" contains 'recreate-needed beta'
check "--no-recreate: stopped tenant not listed" lacks 'recreate-needed gamma'
check "--no-recreate: exact command printed" contains "bash tenant/tenant.sh start alpha --apply"
check "--no-recreate: the tree is still refreshed" grep -q 'services: v2' "$TARGET/backend/deploy/docker-compose.yml"

# dry run: reports what it would do, recreates nothing, writes nothing
recreate_case overlay-old "rpg-t-alpha rpg-t-beta"
check "dry run recreate: exit 0" test "$STATUS" -eq 0
check "dry run recreate: nothing recreated" no_calls
check "dry run recreate: alpha planned" contains 'plan: would start alpha --apply'
check "dry run recreate: beta planned" contains 'plan: would start beta --apply'
check "dry run recreate: overlay file not written" grep -q 'services: v1' "$TARGET/backend/deploy/docker-compose.yml"
recreate_case overlay-old "rpg-t-alpha" --no-recreate
check "dry run --no-recreate: nothing recreated" no_calls
check "dry run --no-recreate: prints recreate-needed" contains 'plan: recreate-needed alpha'
recreate_case overlay-same "rpg-t-alpha"
check "dry run, overlay unchanged: nothing planned" lacks 'would start'

# a failed recreate: the rest are still tried, then exit 5
rm -f -- "$CALLS"
make_archive "$ARCHIVE" with-tenant-sh 0 overlay
make_target overlay-old
FAKE_FAIL=alpha FAKE_RUNNING="rpg-t-alpha rpg-t-beta" sync_args --apply --create-identity
check "failed recreate exits 5" test "$STATUS" -eq 5
check "failed recreate is reported" contains 'start alpha --apply: failed'
check "failed recreate gives the retry command" contains 'tenant/tenant.sh start alpha --apply'
check "failed recreate does not stop the others" contains 'start beta --apply: ok'
check "failed recreate tried both tenants" test "$(calls)" = "$BOTH"
check "failed recreate still applied the tree" test "$(cat "$TARGET/COMMIT")" = "$SHA"

# tenant.sh list fails: no tenant is touched, a clear message, the manual command, exit 5
rm -f -- "$CALLS"
make_archive "$ARCHIVE" with-tenant-sh 0 overlay
make_target overlay-old
FAKE_LIST_FAIL=1 FAKE_RUNNING="rpg-t-alpha rpg-t-beta" sync_args --apply --create-identity
check "list failure exits 5" test "$STATUS" -eq 5
check "list failure recreates nothing" no_calls
check "list failure is reported" contains 'cannot list tenants'
check "list failure prints the manual command" contains 'bash tenant/tenant.sh start'
check "list failure still applied the tree" test "$(cat "$TARGET/COMMIT")" = "$SHA"
make_target overlay-old
FAKE_LIST_FAIL=1 FAKE_RUNNING="rpg-t-alpha" sync_args
check "list failure in a dry run exits 0" test "$STATUS" -eq 0
check "list failure in a dry run recreates nothing" no_calls

# docker ps fails for one tenant: that tenant is not touched, the message names it and the
# manual command, exit 5; the other running tenant is still started
rm -f -- "$CALLS"
make_target overlay-old
FAKE_DOCKER_FAIL=rpg-t-alpha FAKE_RUNNING="rpg-t-alpha rpg-t-beta" sync_args --apply --create-identity
check "inspect failure exits 5" test "$STATUS" -eq 5
check "inspect failure is reported for the tenant" contains 'recreate alpha: failed (cannot inspect its containers'
check "inspect failure prints the manual command" contains 'bash tenant/tenant.sh start alpha --apply'
check "inspect failure does not touch that tenant" test "$(calls)" = "$(printf 'start beta --apply|deploy|%s' "$RT")"
rm -f -- "$CALLS"
make_target overlay-old
FAKE_DOCKER_FAIL=rpg-t-alpha FAKE_RUNNING="rpg-t-alpha" sync_args --apply --create-identity
check "inspect failure, nothing else running: exits 5" test "$STATUS" -eq 5
check "inspect failure, nothing else running: recreates nothing" no_calls

# no running tenant: nothing to do
recreate_case overlay-old "" --apply --create-identity
check "no running tenant: exit 0" test "$STATUS" -eq 0
check "no running tenant: nothing recreated" no_calls
check "no running tenant: says so" contains 'no running tenant to recreate'

# a missing prerequisite wins over recreate: skipped with the commands printed, exit 4
export TENANT_AGE_CMD=no-such-age-tool-for-sync-test
recreate_case overlay-old "rpg-t-alpha" --apply --create-identity
unset TENANT_AGE_CMD
check "missing prerequisite: exit 4" test "$STATUS" -eq 4
check "missing prerequisite: nothing recreated" no_calls
check "missing prerequisite: recreate skipped, command printed" contains 'recreate-needed alpha'

# the refusals come before any recreate
rm -f -- "$CALLS"
make_archive "$ARCHIVE" with-tenant-sh 0 overlay
make_target overlay-old
mkdir -p "$TARGET/backend/deploy/tenant/state/.lock"
printf '%s\n' "$$" > "$TARGET/backend/deploy/tenant/state/.lock/pid"
FAKE_RUNNING="rpg-t-alpha" sync_args --apply --create-identity
check "lock refusal exits 3 before any recreate" test "$STATUS" -eq 3
check "lock refusal recreates nothing" no_calls
rm -f -- "$CALLS"
make_target overlay-old
printf 'owner=test\nexpires=%s\n' "$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%SZ)" > "$HOLD"
FAKE_RUNNING="rpg-t-alpha" sync_args --apply --create-identity
check "hold refusal exits 3 before any recreate" test "$STATUS" -eq 3
check "hold refusal recreates nothing" no_calls
rm -f -- "$HOLD"

printf '\nsync_tree_test: %d passed, %d failed\n' "$PASS" "$FAIL"
[[ $FAIL -eq 0 ]]
