#!/usr/bin/env bash
# Remove retired tenant env files, encrypted stores and TLS directories after the restorability window.
# Default: read-only plan. A tombstone is written before each env file and encrypted store is removed.
set -euo pipefail
set +x
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
# shellcheck source=lib.sh
source "$HERE/lib.sh"

usage() {
    printf 'Usage: prune-retired.sh [--apply] [--days N]\n' >&2
    exit 2
}

APPLY=0
DAYS=${TENANT_RETIRED_ENV_DAYS:-30}
while (($#)); do
    case "$1" in
        --apply) APPLY=1 ;;
        --days)
            (( $# >= 2 )) || usage
            DAYS=$2
            shift ;;
        --help|-h) usage ;;
        *) usage ;;
    esac
    shift
done
[[ $DAYS =~ ^[0-9]+$ ]] && ((10#$DAYS >= 1)) || {
    printf 'tenant: --days must be an integer >= 1\n' >&2
    exit 2
}
DAYS=$((10#$DAYS))

DEPLOY_DIR=$(cd -- "$HERE/.." && pwd -P)
STATE_DIR=$(realpath -m -- "${TENANT_STATE_DIR:-$DEPLOY_DIR/tenant/state}")
REGISTRY=$STATE_DIR/tenants.tsv
RETIRED_DIR=$STATE_DIR/retired
NOW=${TENANT_RETIRED_NOW:-}
if [[ -z $NOW ]]; then
    NOW=$(date -u +%s)
fi
[[ $NOW =~ ^[0-9]+$ ]] || {
    printf 'tenant: TENANT_RETIRED_NOW must be an integer epoch\n' >&2
    exit 2
}
NOW=$((10#$NOW))

# Use the same tenant identity validator as tenant_setup, without requiring an
# individual tenant's environment registry row.
valid_tenant_id() {
    local id=$1
    [[ $id =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ && $id != *--* ]] || return 1
    case "$id" in dev|staging|production|local|scratch) return 1 ;; esac
}

if [[ $APPLY == 1 ]]; then
    TEMP_ENV='' TEMP_REGISTRY='' TEMP_TLS_DIR='' TEMP_WATCH='' LOCKED=0
    tenant_lock
    trap tenant_cleanup EXIT
fi

if [[ -e $RETIRED_DIR || -L $RETIRED_DIR ]]; then
    [[ -d $RETIRED_DIR && ! -L $RETIRED_DIR ]] || tenant_fail 'Retired state is not a directory'
fi

retired_at() {
    date -u -d "@$1" '+%Y-%m-%dT%H:%M:%SZ'
}

is_registered() {
    local id=$1
    [[ -f $REGISTRY ]] || return 1
    awk -F '\t' -v name="tenant-$id" '$1 == name { found=1; exit } END { exit(found ? 0 : 1) }' "$REGISTRY"
}

is_active() {
    local id=$1
    [[ -e $STATE_DIR/env/$id.env ]]
}

is_tls_active() {
    local id=$1
    [[ -e $STATE_DIR/env/$id.env || -e $STATE_DIR/tls/$id ]]
}

write_tombstone() {
    local id=$1 retirement=$2 secrets_pruned=${3:-0} tmp retired_text
    retired_text=$(retired_at "$retirement")
    tmp=$(mktemp "$RETIRED_DIR/.${id}.env.pruned.XXXXXX") || return 1
    if ! {
        chmod 600 "$tmp"
        printf 'schema=rpg-mmo.retired-env-pruned/1\ntenant_id=%s\nretired_at=%s\npruned_at=%s\ndays=%s\nsecrets_store_pruned=%s\n' \
            "$id" "$retired_text" "$(retired_at "$NOW")" "$DAYS" "$secrets_pruned" > "$tmp"
        chmod 600 "$tmp"
        mv -- "$tmp" "$RETIRED_DIR/$id.env.pruned"
    }; then
        rm -f -- "$tmp"
        return 1
    fi
}

env_eligible=0 env_pruned=0 env_kept=0 env_would=0
secrets_eligible=0 secrets_pruned=0 secrets_kept=0 secrets_would=0
tls_eligible=0 tls_pruned=0 tls_kept=0 tls_would=0
declare -A processed_secrets=()
shopt -s nullglob
entries=("$RETIRED_DIR"/*)
shopt -u nullglob
for path in "${entries[@]}"; do
    name=${path##*/}
    relative="state/retired/$name"
    kind=''
    case "$name" in
        *.env) id=${name%.env}; kind=env ;;
        *.secrets.age) id=${name%.secrets.age}; kind=secrets ;;
        *.tls) id=${name%.tls}; kind=tls ;;
        *) continue ;;
    esac
    if [[ $kind == env ]]; then
        eligible_var=env_eligible pruned_var=env_pruned kept_var=env_kept would_var=env_would
    elif [[ $kind == secrets ]]; then
        # An env entry owns its paired store. The env mtime is the retirement
        # clock, so do not evaluate the store a second time below.
        [[ ${processed_secrets[$path]:-0} == 1 ]] && continue
        [[ -e $RETIRED_DIR/$id.env || -L $RETIRED_DIR/$id.env ]] && continue
        eligible_var=secrets_eligible pruned_var=secrets_pruned kept_var=secrets_kept would_var=secrets_would
    else
        eligible_var=tls_eligible pruned_var=tls_pruned kept_var=tls_kept would_var=tls_would
    fi
    if [[ -L $path ]]; then
        printf 'skip (symlink): %s\n' "$relative"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        continue
    fi
    if [[ ( $kind == env || $kind == secrets ) && ! -f $path ]]; then
        printf 'skip (non-regular file): %s\n' "$relative"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        continue
    fi
    if [[ $kind == tls && ! -d $path ]]; then
        printf 'skip (non-directory): %s\n' "$relative"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        continue
    fi
    if ! valid_tenant_id "$id"; then
        printf 'skip (invalid tenant id): %s\n' "$relative"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        continue
    fi
    # A retired env file and its encrypted store form one retention unit. Keep
    # the existing ctime safety floor on that env's retirement clock; a late
    # store copy must not extend its window.
    paired_store=''
    if [[ $kind == env && ( -e $RETIRED_DIR/$id.secrets.age || -L $RETIRED_DIR/$id.secrets.age ) ]]; then
        paired_store=$RETIRED_DIR/$id.secrets.age
        processed_secrets[$paired_store]=1
        if [[ -L $paired_store ]]; then
            printf 'skip (symlink): state/retired/%s.secrets.age\n' "$id"
            printf -v secrets_kept '%d' "$((secrets_kept + 1))"
            printf 'skip (encrypted store is not a regular file): %s\n' "$relative"
            printf -v env_kept '%d' "$((env_kept + 1))"
            continue
        fi
        if [[ ! -f $paired_store ]]; then
            printf 'skip (non-regular file): state/retired/%s.secrets.age\n' "$id"
            printf -v secrets_kept '%d' "$((secrets_kept + 1))"
            printf 'skip (encrypted store is not a regular file): %s\n' "$relative"
            printf -v env_kept '%d' "$((env_kept + 1))"
            continue
        fi
    fi
    mtime=$(stat -c %Y -- "$path") || tenant_fail "Cannot stat $relative"
    ctime=$(stat -c %Z -- "$path") || tenant_fail "Cannot stat $relative"
    retirement=$mtime
    ((ctime > retirement)) && retirement=$ctime
    age_seconds=$((NOW - retirement))
    if ((age_seconds < 0)); then age_seconds=0; fi
    age_days=$((age_seconds / 86400))
    retirement_text=$(retired_at "$retirement")
    suffix="${relative} (retired ${retirement_text}, age ${age_days}d)"
    if ((age_seconds <= DAYS * 86400)); then
        until=$(retired_at "$((retirement + DAYS * 86400))")
        printf 'skip (too young: restorable until %s): %s\n' "$until" "$suffix"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        if [[ -n $paired_store ]]; then secrets_kept=$((secrets_kept + 1)); fi
        continue
    fi
    printf -v "$eligible_var" '%d' "$(( ${!eligible_var} + 1 ))"
    if [[ -n $paired_store ]]; then secrets_eligible=$((secrets_eligible + 1)); fi
    if is_registered "$id"; then
        printf 'skip (registered): %s\n' "$suffix"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        if [[ -n $paired_store ]]; then secrets_kept=$((secrets_kept + 1)); fi
        continue
    fi
    if [[ $kind == env || $kind == secrets ]] && is_active "$id"; then
        printf 'skip (active env): %s\n' "$suffix"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        if [[ -n $paired_store ]]; then secrets_kept=$((secrets_kept + 1)); fi
        continue
    fi
    if [[ $kind == tls ]] && is_tls_active "$id"; then
        printf 'skip (active tenant): %s\n' "$suffix"
        printf -v "$kept_var" '%d' "$(( ${!kept_var} + 1 ))"
        continue
    fi
    if [[ ( $kind == env || $kind == secrets ) && $APPLY == 1 ]]; then
        store_removed=0
        if [[ -n $paired_store || $kind == secrets ]]; then store_removed=1; fi
        write_tombstone "$id" "$retirement" "$store_removed" || tenant_fail "Cannot write tombstone for $id"
        if [[ -n $paired_store ]]; then
            rm -- "$paired_store" || tenant_fail "Cannot remove state/retired/$id.secrets.age"
            printf 'pruned: state/retired/%s.secrets.age\n' "$id"
            printf -v secrets_pruned '%d' "$((secrets_pruned + 1))"
        fi
        rm -- "$path" || tenant_fail "Cannot remove $relative after writing tombstone"
        printf 'pruned: %s\n' "$suffix"
        printf -v "$pruned_var" '%d' "$(( ${!pruned_var} + 1 ))"
    elif [[ $kind == env ]]; then
        printf 'would prune: %s\n' "$suffix"
        printf -v env_would '%d' "$((env_would + 1))"
        if [[ -n $paired_store ]]; then
            printf 'would prune: state/retired/%s.secrets.age (with %s)\n' "$id" "$suffix"
            printf -v secrets_would '%d' "$((secrets_would + 1))"
        fi
    elif [[ $APPLY == 1 ]]; then
        rm -rf -- "$path" || tenant_fail "Cannot remove $relative"
        printf 'pruned: %s\n' "$suffix"
        printf -v "$pruned_var" '%d' "$(( ${!pruned_var} + 1 ))"
    else
        printf 'would prune: %s\n' "$suffix"
        printf -v "$would_var" '%d' "$(( ${!would_var} + 1 ))"
    fi
done

# A dry run removes nothing: entries it would prune are still kept.
env_kept=$((env_kept + env_would))
secrets_kept=$((secrets_kept + secrets_would))
tls_kept=$((tls_kept + tls_would))
printf 'retired encrypted secret stores: %d eligible, %d pruned, %d kept\n' "$secrets_eligible" "$secrets_pruned" "$secrets_kept"
printf 'retired env files: %d eligible, %d pruned, %d kept\n' "$env_eligible" "$env_pruned" "$env_kept"
printf 'retired TLS directories: %d eligible, %d pruned, %d kept\n' "$tls_eligible" "$tls_pruned" "$tls_kept"
