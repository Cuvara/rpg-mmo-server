#!/usr/bin/env bash
# Offline contract tests for the retired environment pruner.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
PRUNE=$DEPLOY/tenant/prune-retired.sh
TENANT=$DEPLOY/tenant/tenant.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT
STATE=$WORK/state
export TENANT_STATE_DIR=$STATE TENANT_RETIRED_ENV_DAYS=30
BASE=$(date +%s)

reset_fixture() {
    rm -rf -- "$STATE"
    mkdir -p "$STATE/retired" "$STATE/env" "$STATE/tls/keep"
    printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$STATE/tenants.tsv"
}

make_file() {
    local id=$1
    printf 'JWT_SECRET=fixture-secret-%s\n' "$id" > "$STATE/retired/$id.env"
    chmod 600 "$STATE/retired/$id.env"
}

run_prune() {
    STATUS=0
    OUTPUT=$(TENANT_RETIRED_NOW=${NOW:-$BASE} bash "$PRUNE" "$@" 2>&1) || STATUS=$?
}

snapshot() {
    find "$STATE" -mindepth 1 -print | sort | while IFS= read -r path; do
        if [[ -f $path ]]; then
            printf '%s ' "${path#"$WORK/"}"
            sha256sum "$path"
        else
            printf '%s directory\n' "${path#"$WORK/"}"
        fi
    done
}

cases=0 failures=0
check() {
    local label=$1; shift
    cases=$((cases+1))
    if ( "$@" ); then printf '%02d PASS %s\n' "$cases" "$label"
    else printf '%02d FAIL %s\n' "$cases" "$label"; failures=$((failures+1)); fi
}

dry_run_writes_nothing() {
    reset_fixture; make_file old
    touch -d "@$((BASE - 31 * 86400))" "$STATE/retired/old.env"
    NOW=$((BASE + 31 * 86400 + 1))
    local before after
    before=$(snapshot) || return 1
    run_prune
    after=$(snapshot) || return 1
    [[ $STATUS == 0 && $OUTPUT == *'would prune: state/retired/old.env'* && $before == "$after" &&
       ! -e $STATE/retired/old.env.pruned && $OUTPUT == *'0 pruned'* ]]
}

apply_writes_tombstone() {
    reset_fixture; make_file old
    touch -d "@$((BASE - 31 * 86400))" "$STATE/retired/old.env"
    NOW=$((BASE + 31 * 86400 + 1))
    run_prune --apply
    [[ $STATUS == 0 && ! -e $STATE/retired/old.env && -f $STATE/retired/old.env.pruned &&
       $(stat -c %a "$STATE/retired/old.env.pruned") == 600 &&
       $OUTPUT == *'pruned: state/retired/old.env'* &&
       $(cat "$STATE/retired/old.env.pruned") != *fixture-secret* &&
       $(cat "$STATE/retired/old.env.pruned") == *'schema=rpg-mmo.retired-env-pruned/1'* ]]
}

young_kept() {
    reset_fixture; make_file young
    touch -d "@$((BASE - 29 * 86400))" "$STATE/retired/young.env"
    NOW=$BASE
    run_prune --apply
    [[ $STATUS == 0 && -f $STATE/retired/young.env && ! -e $STATE/retired/young.env.pruned &&
       $OUTPUT == *'too young: restorable until'* ]]
}

fresh_ctime_kept() {
    reset_fixture; make_file fresh
    touch -d "@$((BASE - 365 * 86400))" "$STATE/retired/fresh.env"
    NOW=$BASE
    run_prune
    [[ $STATUS == 0 && -f $STATE/retired/fresh.env && $OUTPUT == *'age 0d'* ]]
}

registered_and_active_skipped() {
    reset_fixture; make_file registered; make_file active
    printf 'tenant-registered\t/r\trpg-t-registered\trpgt-registered\t20000\n' >> "$STATE/tenants.tsv"
    printf 'live\n' > "$STATE/env/active.env"
    touch -d "@$((BASE - 31 * 86400))" "$STATE/retired/registered.env" "$STATE/retired/active.env"
    NOW=$((BASE + 31 * 86400 + 1))
    run_prune
    [[ $STATUS == 0 && -f $STATE/retired/registered.env && -f $STATE/retired/active.env &&
       $OUTPUT == *'skip (registered)'* && $OUTPUT == *'skip (active env)'* ]]
}

symlink_and_tls_skipped() {
    reset_fixture; make_file target
    ln -s target.env "$STATE/retired/link.env"
    printf 'private-key\n' > "$STATE/tls/keep/tls.key"
    NOW=$((BASE + 31 * 86400 + 1))
    run_prune --apply
    [[ $STATUS == 0 && -L $STATE/retired/link.env && -f $STATE/tls/keep/tls.key &&
       ! -e $STATE/retired/target.env && -f $STATE/retired/target.env.pruned &&
       $OUTPUT == *'skip (symlink): state/retired/link.env'* ]]
}

idempotent_and_days() {
    reset_fixture; make_file one
    touch -d "@$((BASE - 2 * 86400))" "$STATE/retired/one.env"
    NOW=$((BASE + 2 * 86400 + 1))
    run_prune --apply --days 1
    [[ $STATUS == 0 && -f $STATE/retired/one.env.pruned ]] || return 1
    run_prune --apply --days 1
    [[ $STATUS == 0 && $OUTPUT == *'0 eligible, 0 pruned, 0 kept'* ]]
}

invalid_days() {
    reset_fixture
    run_prune --days 0
    [[ $STATUS == 2 ]]
}

tenant_wrapper() {
    reset_fixture
    STATUS=0
    TENANT_RETIRED_NOW=$BASE bash "$TENANT" prune-retired >"$WORK/wrapper.out" 2>&1 || STATUS=$?
    [[ $STATUS == 0 && -f $WORK/wrapper.out && $(tail -n 1 "$WORK/wrapper.out") == *'retired env files:'* ]]
}

check 'dry run writes nothing' dry_run_writes_nothing
check 'apply prunes old env and writes a mode 600 non-secret tombstone' apply_writes_tombstone
check '29-day env is kept with a restorable-until date' young_kept
check 'old mtime with fresh ctime is kept' fresh_ctime_kept
check 'registered and active tenants are skipped' registered_and_active_skipped
check 'symlink is skipped and TLS state is untouched' symlink_and_tls_skipped
check '--days 1 works and the second run is idempotent' idempotent_and_days
check 'invalid --days exits 2' invalid_days
check 'tenant.sh exposes prune-retired' tenant_wrapper

if ((failures != 0 || cases == 0)); then
    printf 'RESULT=FAIL (%d cases, %d failures)\n' "$cases" "$failures"
    exit 1
fi
printf 'RESULT=PASS (%d cases, 0 failures)\n' "$cases"
