#!/usr/bin/env bash
# Encrypt existing live and retired tenant secrets, and add ANALYTICS_PLAYER_KEY
# to a store from before ADR 0004. Dry run unless --apply.
set -euo pipefail
set +x
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

usage() {
    printf 'Usage: tenant.sh secrets-migrate (<id> | --all) [--apply]\n' >&2
    exit 2
}
APPLY=0 ALL=0 ID=''
for arg in "$@"; do
    case "$arg" in
        --apply) APPLY=1 ;;
        --all) ALL=1 ;;
        -*) usage ;;
        *) [[ -z $ID ]] || usage; ID=$arg ;;
    esac
done
if [[ $ALL == 1 ]]; then [[ -z $ID ]] || usage; tenant_setup migration
else [[ -n $ID ]] || usage; tenant_setup "$ID"; fi
tenant_lock
if [[ $APPLY == 1 ]]; then tenant_secrets_config; fi

# Ciphertext is committed and verified before the plaintext env is replaced.
# All comparisons and env rendering keep the original values in shell memory.
migrate_env() {
    local file=$1 store=$2 tls=$3 id=$4 key value line marker tmp any=0 tls_pending=0 analytics_pending=0 existing
    local -A legacy=() secret_names=()
    [[ -f $file ]] || return 0
    while IFS= read -r key; do secret_names[$key]=1; done < <(tenant_secret_keys)
    # Inspect every assignment: duplicates with different values are ambiguous.
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)=(.*)$ ]]; then
            key=${BASH_REMATCH[1]} value=${BASH_REMATCH[2]}
            [[ -v secret_names[$key] ]] || continue
            any=1
            if [[ -v legacy[$key] && ${legacy[$key]} != "$value" ]]; then
                tenant_fail "Conflicting duplicate secret $key in $file; repair manually"
            fi
            legacy[$key]=$value
        fi
    done < "$file"
    [[ ! -f $tls/tls.key ]] || tls_pending=1
    # ADR 0004 section 3: a store from before analytics lacks
    # ANALYTICS_PLAYER_KEY. Knowing that needs a decrypt, so the dry run also
    # decrypts an existing store (read-only, in memory). A store that will be
    # created from plaintext gets the key in the same write. A present key is
    # never replaced: rotating it would unlink every exported pseudonym.
    TENANT_SECRETS=() TENANT_SECRETS_LOADED=0
    if [[ -f $store ]]; then
        tenant_secrets_load "$store"
        # A malformed present key is refused, never replaced or reported as migrated.
        tenant_secrets_format_check "Cannot migrate $id"
        [[ -v TENANT_SECRETS[ANALYTICS_PLAYER_KEY] ]] || analytics_pending=1
    elif [[ $any == 1 && ! -v legacy[ANALYTICS_PLAYER_KEY] ]]; then
        analytics_pending=1
    fi
    if [[ $any == 0 && $tls_pending == 0 && $analytics_pending == 0 ]]; then
        printf '%s (%s): already migrated\n' "$id" "$file"
        return
    fi
    if [[ $any == 1 || $tls_pending == 1 ]]; then
        printf '%s (%s): encrypt secret keys:' "$id" "$file"
        for key in $(printf '%s\n' "${!legacy[@]}" | LC_ALL=C sort); do printf ' %s' "$key"; done
        printf '\nEncrypted secret store: %s\n' "$store"
        if [[ $tls_pending == 1 ]]; then printf 'Encrypt TLS private key: %s/tls.key -> %s/tls.key.age\n' "$tls" "$tls"; fi
    fi
    # Names only: the generated value is never printed, logged or put on argv.
    if [[ $analytics_pending == 1 ]]; then printf '%s: add ANALYTICS_PLAYER_KEY to %s\n' "$id" "$store"; fi
    [[ $APPLY == 1 ]] || return 0

    for key in "${!legacy[@]}"; do
        if [[ -v TENANT_SECRETS[$key] && ${TENANT_SECRETS[$key]} != "${legacy[$key]}" ]]; then
            tenant_fail "Encrypted/plaintext secret conflict for $key in $file; repair manually"
        fi
        TENANT_SECRETS[$key]=${legacy[$key]}
    done
    if [[ $analytics_pending == 1 && ! -v TENANT_SECRETS[ANALYTICS_PLAYER_KEY] ]]; then
        # Same generator and validation as provisioning: 32 random bytes as 64
        # lowercase hex, distinct from every other value in this store.
        value=$(openssl rand -hex 32) || tenant_fail 'openssl random generation failed'
        [[ $value =~ ^[0-9a-f]{64}$ ]] || tenant_fail 'Random secret failed validation'
        for key in "${!TENANT_SECRETS[@]}"; do
            [[ ${TENANT_SECRETS[$key]} != "$value" ]] || tenant_fail 'Random secret failed validation'
        done
        TENANT_SECRETS[ANALYTICS_PLAYER_KEY]=$value
        value=''
    fi
    tenant_secrets_format_check "Cannot migrate $id"
    # Verify an existing key ciphertext too: a retry must never replace a
    # potentially different private key without detecting the conflict.
    if [[ $tls_pending == 1 && -f $tls/tls.key.age ]]; then
        existing=$(tenant_secrets_decrypt_text "$tls/tls.key.age") || tenant_fail 'Cannot verify existing TLS ciphertext'
        if [[ -r $tls/tls.key ]]; then value=$(cat -- "$tls/tls.key")
        else
            # Operator-only: a legacy key owned by 65532 needs sudo to read.
            value=$(sudo -n cat -- "$tls/tls.key") ||
                tenant_fail "Cannot read TLS private key owned by another user: sudo -n cat is not permitted; run secrets-migrate as root: $tls/tls.key"
        fi
        [[ $existing == "$value" ]] || tenant_fail "Encrypted/plaintext TLS key conflict in $tls; repair manually"
    fi
    tenant_assert_locked
    # tenant_secrets_write encrypts, decrypts and compares before it renames,
    # so an interrupted write leaves the previous store intact. Running
    # services read the new key only on their next start or deploy, which
    # republishes /run/tenant-secrets/ANALYTICS_PLAYER_KEY from this store.
    if [[ $any == 1 || $analytics_pending == 1 ]]; then tenant_secrets_write "$store"; fi
    if [[ $analytics_pending == 1 ]]; then printf '%s: added ANALYTICS_PLAYER_KEY to %s\n' "$id" "$store"; fi
    if [[ $any == 1 ]]; then
        tmp=$(mktemp "$(dirname -- "$file")/.tenant-migrate.XXXXXX")
        TEMP_ENV=$tmp
        chmod 600 "$tmp"
        marker=state/secrets/$id.env.age
        [[ $store != "$STATE_DIR/retired/"* ]] || marker=state/retired/$id.secrets.age
        while IFS= read -r line || [[ -n $line ]]; do
            line=${line%$'\r'}
            if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)= && -v secret_names[${BASH_REMATCH[1]}] ]]; then
                printf '# %s: encrypted in %s\n' "${BASH_REMATCH[1]}" "$marker"
            else printf '%s\n' "$line"; fi
        done < "$file" > "$tmp"
        # Retain the old inode under a private hard link, atomically publish the
        # complete config, THEN destroy the plaintext. EXIT handles interruption
        # on either side of rename without ever destroying the only env file.
        TEMP_MIGRATE_ENV=$file
        TEMP_MIGRATE_OLD=$(mktemp "$(dirname -- "$file")/.tenant-migrate-old.XXXXXX")
        ln -f -- "$file" "$TEMP_MIGRATE_OLD"
        mv -- "$tmp" "$file"
        TEMP_ENV=''
        tenant_secret_plain_remove "$TEMP_MIGRATE_OLD"
        TEMP_MIGRATE_OLD=''
    fi
    if [[ $tls_pending == 1 ]]; then
        tenant_tls_key_encrypt "$tls/tls.key" "$tls/tls.key.age"
        tenant_secret_plain_remove "$tls/tls.key"
    fi
    printf '%s: migrated\n' "$id"
}

migrate_id() {
    local id=$1
    [[ $id =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ && $id != *--* ]] || tenant_fail 'Invalid tenant id in migration state'
    migrate_env "$STATE_DIR/env/$id.env" "$(tenant_secrets_path "$id")" "$STATE_DIR/tls/$id" "$id"
    migrate_env "$STATE_DIR/retired/$id.env" "$(tenant_secrets_retired_path "$id")" "$STATE_DIR/retired/$id.tls" "$id"
}
if [[ $ALL == 1 ]]; then
    declare -A ids=()
    shopt -s nullglob
    for file in "$STATE_DIR/env/"*.env "$STATE_DIR/retired/"*.env; do
        id=${file##*/}; ids[${id%.env}]=1
    done
    for id in $(printf '%s\n' "${!ids[@]}" | LC_ALL=C sort); do migrate_id "$id"; done
else
    [[ -f $STATE_DIR/env/$ID.env || -f $STATE_DIR/retired/$ID.env ]] || tenant_fail 'No live or retired tenant env file to migrate'
    migrate_id "$ID"
fi
if [[ $APPLY == 0 ]]; then printf 'DRY RUN: nothing written (re-run with --apply)\n'; fi
