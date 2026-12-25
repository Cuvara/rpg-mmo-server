#!/usr/bin/env bash
# Tenant secret storage and runtime secret handling.
# This file is intentionally side-effect free when sourced.

# `analytics` holds ANALYTICS_PLAYER_KEY (ADR 0004 section 3). It is a class for
# inventory only: rotate-tenant.sh refuses it, because a new key unlinks every
# pseudonym the tenant has exported, which is erasure of the history.
declare -ag TENANT_SECRET_CLASSES=(database redis token nakama client unused tls analytics)
declare -gA TENANT_SECRETS=()
TENANT_SECRETS_LOADED=${TENANT_SECRETS_LOADED:-0}
TENANT_RUNTIME_TLS_DIR=${TENANT_RUNTIME_TLS_DIR:-}
TENANT_RUNTIME_SECRETS_DIR=${TENANT_RUNTIME_SECRETS_DIR:-}
TENANT_RUNTIME_KEEP=${TENANT_RUNTIME_KEEP:-0}
TENANT_RUNTIME_CLEANUP_ON_EXIT=${TENANT_RUNTIME_CLEANUP_ON_EXIT:-0}
declare -ag TENANT_SECRET_TEMP_FILES=()

# The tmpfs root that holds the decrypted runtime files of every tenant this
# account runs. TENANT_RUNTIME_DIR names it explicitly and is used as given.
# Unset (or empty), the default is per account: <prefix>-<uid>, where <prefix>
# is /dev/shm/rpg-mmo-tenants and <uid> is the effective uid (`id -u`). Two
# accounts on one host therefore never share a root, so a root another account
# created first cannot refuse this one. TENANT_RUNTIME_DEFAULT_PREFIX replaces
# the prefix for tests; leave it unset on a host. The same default is computed
# in tenant/purge-state.py and host/sync-tenant-tree.sh; keep them in step.
tenant_runtime_root() {
    if [[ -n ${TENANT_RUNTIME_DIR:-} ]]; then
        printf '%s\n' "$TENANT_RUNTIME_DIR"
    else
        printf '%s-%s\n' "${TENANT_RUNTIME_DEFAULT_PREFIX:-/dev/shm/rpg-mmo-tenants}" "$(id -u)"
    fi
}

# The legacy shared default (the bare prefix) that tenants started before the
# per-account default still mount. Prints it, and succeeds, only when
# TENANT_RUNTIME_DIR is unset: an explicit root has no legacy counterpart.
tenant_runtime_legacy_root() {
    [[ -z ${TENANT_RUNTIME_DIR:-} ]] || return 1
    printf '%s\n' "${TENANT_RUNTIME_DEFAULT_PREFIX:-/dev/shm/rpg-mmo-tenants}"
}

# Prints this tenant's legacy subtree <prefix>/<id> when it is ours to handle:
# TENANT_RUNTIME_DIR is unset, the legacy root is a real directory owned by the
# effective user (the old scripts refused any other owner, so this account can
# only have deployed into a root it owns) and the subtree exists. Read-only.
tenant_runtime_legacy_dir() {
    local legacy owner
    legacy=$(tenant_runtime_legacy_root) || return 1
    [[ $legacy == /* && $legacy != / && -d $legacy && ! -L $legacy ]] || return 1
    owner=$(stat -c '%u' -- "$legacy" 2>/dev/null) || return 1
    [[ $owner == "$(id -u)" ]] || return 1
    [[ -e $legacy/$TENANT_ID || -L $legacy/$TENANT_ID ]] || return 1
    printf '%s\n' "$legacy/$TENANT_ID"
}

# Exit 0 when a container of this tenant's Compose project bind-mounts the given
# directory or anything below it, 1 when none does, 2 when Docker cannot tell.
tenant_runtime_mounted() {
    local dir=$1 containers container sources source
    containers=$(docker ps -a --filter "label=com.docker.compose.project=$PROJECT" --format '{{.ID}}' 2>/dev/null) || return 2
    while IFS= read -r container; do
        [[ -n $container ]] || continue
        sources=$(docker inspect --format '{{range .Mounts}}{{println .Source}}{{end}}' "$container" 2>/dev/null) || return 2
        while IFS= read -r source; do
            if [[ $source == "$dir" || $source == "$dir/"* ]]; then return 0; fi
        done <<< "$sources"
    done <<< "$containers"
    return 1
}

# Verbs that recreate only some services (deploy, rotate, restore) would split a
# tenant across the legacy and the per-account root. Refuse while a container
# still mounts the legacy subtree and name the move; an unmounted leftover is
# removed like a stop would. Call under the lock, only with --apply.
tenant_runtime_legacy_guard() {
    local dir status=0
    dir=$(tenant_runtime_legacy_dir) || return 0
    tenant_runtime_mounted "$dir" || status=$?
    case $status in
        0) printf 'tenant: %s still runs on the legacy shared runtime root: its containers mount %s\n' "$TENANT_ID" "$dir" >&2
           printf 'Move it first: tenant.sh start %s --apply recreates every container on the per-account root %s and removes %s.\n' "$TENANT_ID" "$(tenant_runtime_root)" "$dir" >&2
           printf 'To keep the legacy root for this one command instead, set TENANT_RUNTIME_DIR=%s\n' "${dir%/*}" >&2
           exit 1 ;;
        2) tenant_fail "Cannot check whether a container mounts the legacy runtime directory $dir: docker ps or docker inspect failed" ;;
    esac
    tenant_runtime_legacy_cleanup || tenant_fail "Cannot remove the unmounted legacy runtime directory $dir"
}

# Removes this tenant's legacy subtree once no container mounts it, with the
# same unlink proof as the per-account root. Returns 0 when nothing of it is
# left (or none applies); otherwise prints why and the remediation, returns 1.
tenant_runtime_legacy_cleanup() {
    local dir legacy status=0
    dir=$(tenant_runtime_legacy_dir) || return 0
    legacy=${dir%/*}
    tenant_runtime_mounted "$dir" || status=$?
    if [[ $status == 0 ]]; then
        printf 'tenant: legacy runtime directory %s is still mounted by a %s container; kept.\n' "$dir" "$PROJECT" >&2
        printf 'Remediation: tenant.sh start %s --apply (recreates the containers on %s), then stop or start removes it; or stop the containers and run: sudo rm -rf -- %q\n' "$TENANT_ID" "$(tenant_runtime_root)" "$dir" >&2
        return 1
    elif [[ $status == 2 ]]; then
        printf 'tenant: Cannot check whether a container mounts the legacy runtime directory %s: docker ps or docker inspect failed; kept.\n' "$dir" >&2
        return 1
    fi
    if ! tenant_runtime_unlink_check "$legacy" "$dir"; then
        printf 'Remediation: once no %s container runs, remove it with: sudo rm -rf -- %q\n' "$PROJECT" "$dir" >&2
        return 1
    fi
    rm -rf -- "$dir" || return 1
    printf 'Removed legacy runtime directory %s; tenant runtime files now live under %s\n' "$dir" "$(tenant_runtime_root)"
    if rmdir -- "$legacy" 2>/dev/null; then printf 'Removed the empty legacy runtime root %s\n' "$legacy"; fi
    return 0
}

tenant_secret_class_keys() {
    case "$1" in
        database) printf '%s\n' POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD GAME_DB_URL ;;
        redis) printf '%s\n' REDIS_PASSWORD ;;
        token) printf '%s\n' JWT_SECRET JOIN_TOKEN_SECRET ;;
        nakama) printf '%s\n' NAKAMA_CONSOLE_PASSWORD NAKAMA_HTTP_KEY ;;
        client) printf '%s\n' NAKAMA_SERVER_KEY TRANSPORT_KEY ;;
        unused) printf '%s\n' GRAFANA_ADMIN_PASSWORD; tenant_secret_keys | grep '^MINIO_' || true ;;
        tls) : ;;
        analytics) printf '%s\n' ANALYTICS_PLAYER_KEY ;;
        *) return 1 ;;
    esac
}

# ANALYTICS_PLAYER_KEY is the only optional key. A store from before ADR 0004
# lacks it, and that tenant runs with analytics disabled until
# `tenant.sh secrets-migrate <id> --apply` adds it. Every other key is required.
tenant_secret_optional() {
    [[ $1 == ANALYTICS_PLAYER_KEY ]]
}

# Fail closed on a present ANALYTICS_PLAYER_KEY that is not 32 bytes as 64
# lowercase hex: the game server and Nakama refuse anything else. The error
# names the key, never its value.
tenant_secrets_format_check() {
    local context=$1
    if [[ -v TENANT_SECRETS[ANALYTICS_PLAYER_KEY] && ! ${TENANT_SECRETS[ANALYTICS_PLAYER_KEY]} =~ ^[0-9a-f]{64}$ ]]; then
        tenant_fail "$context: tenant secret ANALYTICS_PLAYER_KEY is not 64 lowercase hex characters"
    fi
}

tenant_secret_keys() {
    local example=${EXAMPLE:-${DEPLOY_DIR:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}/.env.example}
    {
        printf '%s\n' POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD
        printf '%s\n' REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET
        printf '%s\n' NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY
        printf '%s\n' GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY GAME_DB_URL
        printf '%s\n' ANALYTICS_PLAYER_KEY
        if [[ -r $example ]]; then
            sed -nE 's/^[[:space:]]*#?[[:space:]]*(MINIO_[A-Z0-9_]*(USER|PASSWORD|ACCESS_KEY|SECRET_KEY|TOKEN|CREDENTIALS?))=.*/\1/p' "$example"
        fi
    } | LC_ALL=C sort -u
}

# The effective uid of this process. A function, not a variable, so a caller
# cannot choose it through the environment; the test suite redefines it after
# sourcing to reach the root branch of tenant_secrets_config without root.
tenant_effective_uid() { id -u; }

tenant_secrets_config() {
    [[ ${TENANT_SECRETS_CONFIGURED:-0} != 1 || ! -f ${TEMP_SECRETS_RECIPIENTS:-} ]] || return 0
    local identity=${TENANT_SECRETS_IDENTITY:-${HOME:-/root}/.config/rpg-mmo/tenant-secrets/identity}
    local mode owner uid path deploy state
    [[ -n $identity && -f $identity && ! -L $identity ]] || tenant_fail "Tenant secrets identity is missing: $identity"
    [[ -r $identity ]] || tenant_fail "Tenant secrets identity is not readable: $identity"
    [[ $(stat -c '%F' -- "$identity" 2>/dev/null || printf '') == 'regular file' ]] || tenant_fail 'Tenant secrets identity must be a regular file'
    uid=$(tenant_effective_uid)
    owner=$(stat -c '%u' -- "$identity" 2>/dev/null || printf '')
    mode=$(stat -c '%a' -- "$identity" 2>/dev/null || printf '')
    [[ $owner =~ ^[0-9]+$ ]] || tenant_fail "Tenant secrets identity owner cannot be read: $identity"
    [[ $mode =~ ^[0-7]+$ ]] && (( (8#$mode & 077) == 0 )) || tenant_fail 'Tenant secrets identity must have no group or other permissions'
    # A non-root caller may use only its own identity. Root (the release backup
    # wrapper, which reads the deploy account's identity in place) may use an
    # identity owned by another uid, still only as a regular file that is not a
    # symlink and has no group or other bits (checked above). The key is never
    # copied.
    [[ $owner == "$uid" || $uid == 0 ]] || tenant_fail "Tenant secrets identity must be owned by the effective user: $identity"
    path=$(realpath -m -- "$identity")
    deploy=$(realpath -m -- "${DEPLOY_DIR:-$(pwd)}")
    state=$(realpath -m -- "${STATE_DIR:-$deploy/tenant/state}")
    [[ $path != "$deploy"/* && $path != "$state"/* && $path != "$deploy" && $path != "$state" ]] ||
        tenant_fail 'Tenant secrets identity must be outside DEPLOY_DIR and STATE_DIR'
    TENANT_SECRETS_IDENTITY_RESOLVED=$path

    read -r -a TENANT_AGE_ARGS <<< "${TENANT_AGE_CMD:-age}"
    read -r -a TENANT_AGE_KEYGEN_ARGS <<< "${TENANT_AGE_KEYGEN_CMD:-age-keygen}"
    ((${#TENANT_AGE_ARGS[@]})) || tenant_fail 'TENANT_AGE_CMD is empty'
    ((${#TENANT_AGE_KEYGEN_ARGS[@]})) || tenant_fail 'TENANT_AGE_KEYGEN_CMD is empty'
    command -v "${TENANT_AGE_ARGS[0]}" >/dev/null 2>&1 || tenant_fail "Tenant age command is not on PATH: ${TENANT_AGE_ARGS[0]}"
    command -v "${TENANT_AGE_KEYGEN_ARGS[0]}" >/dev/null 2>&1 || tenant_fail "Tenant age-keygen command is not on PATH: ${TENANT_AGE_KEYGEN_ARGS[0]}"

    if [[ -n ${TENANT_SECRETS_RECIPIENTS_FILE:-} ]]; then
        [[ -r $TENANT_SECRETS_RECIPIENTS_FILE ]] || tenant_fail "Cannot read TENANT_SECRETS_RECIPIENTS_FILE"
    fi
    if [[ -n ${TEMP_SECRETS_RECIPIENTS:-} && -f $TEMP_SECRETS_RECIPIENTS ]]; then
        rm -f -- "$TEMP_SECRETS_RECIPIENTS"
    fi
    TEMP_SECRETS_RECIPIENTS=$(mktemp "${TMPDIR:-/tmp}/tenant-recipients.XXXXXX") || tenant_fail 'Cannot create temporary recipient file'
    chmod 600 "$TEMP_SECRETS_RECIPIENTS" || tenant_fail 'Cannot protect temporary recipient file'
    if ! "${TENANT_AGE_KEYGEN_ARGS[@]}" -y "$identity" > "$TEMP_SECRETS_RECIPIENTS"; then
        rm -f -- "$TEMP_SECRETS_RECIPIENTS"
        TEMP_SECRETS_RECIPIENTS=''
        tenant_fail 'Cannot derive the tenant secrets recipient from the identity'
    fi
    if [[ -n ${TENANT_SECRETS_RECIPIENTS_FILE:-} ]]; then
        awk 'NF && $1 !~ /^#/' "$TENANT_SECRETS_RECIPIENTS_FILE" >> "$TEMP_SECRETS_RECIPIENTS" || tenant_fail 'Cannot read recovery recipients'
    fi
    TENANT_SECRETS_CONFIGURED=1
}

tenant_secrets_path() {
    local id=${1:-$TENANT_ID}
    printf '%s/secrets/%s.env.age' "$STATE_DIR" "$id"
}

tenant_secrets_retired_path() {
    local id=${1:-$TENANT_ID}
    printf '%s/retired/%s.secrets.age' "$STATE_DIR" "$id"
}

tenant_secrets_decrypt_text() {
    local file=$1
    tenant_secrets_config
    [[ -r $file ]] || tenant_fail "Cannot read encrypted tenant secrets: $file"
    "${TENANT_AGE_ARGS[@]}" -d -i "$TENANT_SECRETS_IDENTITY_RESOLVED" < "$file"
}

tenant_secrets_load() {
    local file=${1:-$(tenant_secrets_path)} line key value payload
    local -A allowed=()
    tenant_secrets_config
    [[ -f $file ]] || tenant_fail "Encrypted tenant secrets are missing: $file"
    payload=$("${TENANT_AGE_ARGS[@]}" -d -i "$TENANT_SECRETS_IDENTITY_RESOLVED" < "$file") || tenant_fail "Cannot decrypt tenant secrets: $file"
    while IFS= read -r key; do allowed[$key]=1; done < <(tenant_secret_keys)
    TENANT_SECRETS_LOADED=0
    TENANT_RUNTIME_SECRETS_READY=0
    TENANT_SECRETS=()
    while IFS= read -r line; do
        [[ -z $line ]] && continue
        [[ $line == *=* ]] || tenant_fail "Malformed decrypted tenant secret record"
        key=${line%%=*}; value=${line#*=}
        [[ $key =~ ^[A-Z0-9_]+$ && -v allowed[$key] && ! -v TENANT_SECRETS[$key] ]] || tenant_fail 'Malformed or duplicate decrypted tenant secret key'
        TENANT_SECRETS[$key]=$value
    done < <(printf '%s\n' "$payload")
    [[ ${#TENANT_SECRETS[@]} != 0 ]] || tenant_fail 'Decrypted tenant secret store is empty'
    TENANT_SECRETS_LOADED=1
    TENANT_RUNTIME_SECRETS_READY=0
}

tenant_secret_get() {
    local key=$1
    [[ ${TENANT_SECRETS_LOADED:-0} == 1 && -v TENANT_SECRETS[$key] ]] || return 1
    printf '%s' "${TENANT_SECRETS[$key]}"
}

tenant_secrets_write() {
    local file=$1 dir tmp payload roundtrip expected
    tenant_secrets_config
    dir=$(dirname -- "$file")
    (umask 077; mkdir -p -- "$dir") || tenant_fail 'Cannot create encrypted secret directory'
    payload=$(for expected in $(tenant_secret_keys); do
        [[ -v TENANT_SECRETS[$expected] ]] || continue
        printf '%s=%s\n' "$expected" "${TENANT_SECRETS[$expected]}"
    done)
    [[ -n $payload ]] || tenant_fail 'No tenant secrets to encrypt'
    tmp=$(mktemp "$dir/.tenant-secrets.XXXXXX") || tenant_fail "Cannot create encrypted tenant secrets temporary file"
    TENANT_SECRET_TEMP_FILES+=("$tmp")
    chmod 600 "$tmp" || tenant_fail 'Cannot protect encrypted secret temporary file'
    if ! printf '%s\n' "$payload" | "${TENANT_AGE_ARGS[@]}" -R "$TEMP_SECRETS_RECIPIENTS" > "$tmp"; then
        rm -f -- "$tmp"
        tenant_fail "Cannot encrypt tenant secrets: $file"
    fi
    roundtrip=$("${TENANT_AGE_ARGS[@]}" -d -i "$TENANT_SECRETS_IDENTITY_RESOLVED" < "$tmp") || {
        rm -f -- "$tmp"
        tenant_fail 'Encrypted tenant secrets failed the decrypt round trip'
    }
    [[ $roundtrip == "$payload"$'\n' || $roundtrip == "$payload" ]] || {
        rm -f -- "$tmp"
        tenant_fail 'Encrypted tenant secrets failed the round trip comparison'
    }
    chmod 600 "$tmp" || tenant_fail 'Cannot protect encrypted secret store'
    mv -- "$tmp" "$file" || tenant_fail 'Cannot publish encrypted secret store'
    TENANT_SECRETS_LOADED=1
    TENANT_RUNTIME_SECRETS_READY=0
}

# Inherited operator exports must never reach Compose interpolation either.
# File paths and non-secret settings are provided by the tenant-only overlay.
tenant_compose_environment() {
    local key
    while IFS= read -r key; do unset "$key"; done < <(tenant_secret_keys)
    unset PGPASSWORD GAMESTATE_ROLE_PASSWORD DATA_SOURCE_PASS GF_SECURITY_ADMIN_PASSWORD
    unset REDISCLI_AUTH TENANT_ROTATION_PASSWORD SMOKE_JWT_SECRET
}

tenant_env_plain_secrets() {
    local file=$1 key value line
    local -A keys=() found=()
    [[ -r $file ]] || return 0
    while IFS= read -r key; do keys[$key]=1; done < <(tenant_secret_keys)
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)=(.*)$ ]]; then
            key=${BASH_REMATCH[1]} value=${BASH_REMATCH[2]}
            if [[ -v keys[$key] && -n $value && ! -v found[$key] ]]; then
                found[$key]=1
                printf '%s\n' "$key"
            fi
        fi
    done < "$file"
}

tenant_tls_key_encrypt() {
    local plain=$1 out=$2 dir tmp original roundtrip
    tenant_secrets_config
    [[ -r $plain || -f $plain ]] || tenant_fail "Cannot read TLS private key: $plain"
    dir=$(dirname -- "$out")
    (umask 077; mkdir -p -- "$dir") || tenant_fail 'Cannot create TLS ciphertext directory'
    tmp=$(mktemp "$dir/.tls-key.XXXXXX") || tenant_fail 'Cannot create TLS ciphertext temporary file'
    TENANT_SECRET_TEMP_FILES+=("$tmp")
    chmod 600 "$tmp" || tenant_fail 'Cannot protect TLS ciphertext temporary file'
    if [[ -r $plain ]]; then
        original=$(cat -- "$plain") || tenant_fail 'Cannot read TLS private key'
    else
        # Only reached for a legacy plaintext key owned by another uid, which
        # only the operator verb secrets-migrate meets. Provision and rotate
        # generate the key owned by the caller and never need this.
        original=$(sudo -n cat -- "$plain") ||
            tenant_fail "Cannot read TLS private key owned by another user: sudo -n cat is not permitted; run secrets-migrate as root: $plain"
    fi
    printf '%s\n' "$original" | "${TENANT_AGE_ARGS[@]}" -R "$TEMP_SECRETS_RECIPIENTS" > "$tmp" || tenant_fail 'Cannot encrypt TLS private key'
    roundtrip=$("${TENANT_AGE_ARGS[@]}" -d -i "$TENANT_SECRETS_IDENTITY_RESOLVED" < "$tmp") || tenant_fail 'Cannot verify encrypted TLS private key'
    [[ $original == "$roundtrip" ]] || tenant_fail 'Encrypted TLS private key failed round trip comparison'
    chmod 600 "$tmp" || tenant_fail 'Cannot protect TLS ciphertext'
    mv -- "$tmp" "$out" || tenant_fail 'Cannot publish TLS ciphertext'
}

tenant_runtime_ownership_refuse() {
    local root owner uid
    root=$(tenant_runtime_root)
    uid=$(id -u)
    owner=$(stat -c '%u' -- "$1" 2>/dev/null || printf 'unknown')
    printf 'tenant: TENANT_RUNTIME_DIR contains a path not owned by the effective user: %s\n' "$1" >&2
    printf 'The tenant runtime root %s, or a path in it, belongs to another account (uid %s); this command runs as uid %s.\n' "$root" "$owner" "$uid" >&2
    if [[ -n ${TENANT_RUNTIME_DIR:-} ]]; then
        printf 'TENANT_RUNTIME_DIR is set explicitly. Unset it to use the per-account default %s-%s, which no other account shares, or point it at a tmpfs directory this account owns.\n' \
            "${TENANT_RUNTIME_DEFAULT_PREFIX:-/dev/shm/rpg-mmo-tenants}" "$uid" >&2
    else
        printf 'This is the per-account default, which only this account should create; find out which process created it before removing it, or set TENANT_RUNTIME_DIR to a tmpfs directory this account owns.\n' >&2
    fi
    printf 'Remediation: docker ps -aq --filter label=com.docker.compose.project=%q | xargs -r docker stop; sudo rm -rf -- %q\n' "$PROJECT" "$root/$TENANT_ID" >&2
    printf 'If the runtime root is empty of other tenants, remove it with: sudo rmdir -- %q\n' "$root" >&2
    exit 1
}

# Read-only guard: callers run this BEFORE locking, watch/volume updates,
# firewall revocation or retirement. A TLS key owned by its container uid is
# expected; every directory (including Docker-created leftovers) must be ours.
tenant_runtime_preflight() {
    local root=$(tenant_runtime_root) path owner uid mode
    [[ $root == /* && $root != / && ! -L $root ]] || tenant_fail 'TENANT_RUNTIME_DIR must be an absolute directory without a symlink'
    [[ $(realpath -m -- "$root") == "$root" ]] || tenant_fail 'TENANT_RUNTIME_DIR must be a canonical path without symlinks'
    if [[ -e $root && ! -d $root ]]; then tenant_fail "TENANT_RUNTIME_DIR is not a directory"; fi
    uid=$(id -u)
    for path in "$root" "$root/$TENANT_ID" "$root/$TENANT_ID/tls" "$root/$TENANT_ID/secrets"; do
        [[ ! -L $path ]] || tenant_fail 'Tenant runtime TLS path must not be a symlink'
        [[ -e $path ]] || continue
        owner=$(stat -c '%u' -- "$path" 2>/dev/null || printf '')
        [[ $owner == "$uid" ]] || tenant_runtime_ownership_refuse "$path"
        [[ -d $path ]] || tenant_fail "Tenant runtime TLS path is not a directory: $path"
        if [[ $path == "$root/$TENANT_ID/secrets" ]]; then
            [[ $(stat -c '%a' -- "$path") == 700 ]] || tenant_fail 'Tenant runtime secrets directory must have mode 0700'
        fi
    done
    if [[ -d $root/$TENANT_ID ]]; then
        while IFS= read -r -d '' path; do
            [[ ! -L $path ]] || tenant_fail 'Tenant runtime TLS path must not be a symlink'
            if [[ $path == "$root/$TENANT_ID/secrets/"* ]]; then
                [[ -f $path && $(stat -c '%a' -- "$path") == 400 ]] || tenant_fail 'Tenant runtime secret entries must be regular files with mode 0400'
            fi
            owner=$(stat -c '%u' -- "$path" 2>/dev/null || printf '')
            [[ $owner != "$uid" ]] || continue
            if [[ $path == "$root/$TENANT_ID/tls/tls.key" && -f $path && $owner == 65532 ]]; then
                mode=$(stat -c '%a' -- "$path" 2>/dev/null || printf '')
                [[ $mode != 400 ]] || continue
            fi
            if [[ $path == "$root/$TENANT_ID/secrets/"* && -f $path && $owner == 65532 ]]; then
                mode=$(stat -c '%a' -- "$path" 2>/dev/null || printf '')
                [[ $mode == 400 ]] || tenant_fail 'Tenant runtime secret file must have mode 0400'
                continue
            fi
            tenant_runtime_ownership_refuse "$path"
        done < <(find "$root/$TENANT_ID" -mindepth 1 -print0)
    fi
}

tenant_runtime_root_validate() {
    local root=$(tenant_runtime_root) fs mode
    tenant_runtime_preflight
    if [[ ! -e $root ]]; then (umask 077; mkdir -m 700 -- "$root") || tenant_fail 'Cannot create TENANT_RUNTIME_DIR safely'; fi
    mode=$(stat -c '%a' -- "$root" 2>/dev/null || printf '')
    [[ $mode == 700 ]] || tenant_fail 'TENANT_RUNTIME_DIR must have mode 0700'
    case ${TENANT_RUNTIME_FS_CHECK:-auto} in
        skip) ;;
        auto)
            fs=$(stat -f -c '%T' -- "$root" 2>/dev/null || printf '')
            [[ $fs == tmpfs || $fs == ramfs ]] || tenant_fail "TENANT_RUNTIME_DIR must be tmpfs or ramfs (found $fs)" ;;
        *) tenant_fail 'TENANT_RUNTIME_FS_CHECK must be auto or skip' ;;
    esac
}

tenant_runtime_tls_prepare() {
    local root=$(tenant_runtime_root) tls_dir key_tmp keep=${TENANT_RUNTIME_KEEP:-0}
    [[ -n $(tenant_env_get "$ENV_FILE" TLS_DIR || true) ]] || return 0
    tenant_secrets_config
    [[ -f $TLS_CERT_DIR/tls.crt && -s $TLS_CERT_DIR/tls.crt ]] || tenant_fail "Tenant TLS certificate is missing"
    [[ -f $TLS_CERT_DIR/tls.key.age && -s $TLS_CERT_DIR/tls.key.age ]] || tenant_fail "Tenant TLS private key ciphertext is missing"
    tenant_runtime_root_validate
    tls_dir=$root/$TENANT_ID/tls
    [[ ! -L "$root/$TENANT_ID" && ! -L "$tls_dir" ]] || tenant_fail 'Tenant runtime TLS path must not be a symlink'
    TENANT_RUNTIME_TLS_DIR=$tls_dir
    TENANT_RUNTIME_CLEANUP_ON_EXIT=1
    TENANT_RUNTIME_KEEP=$keep
    # An existing directory may be mounted by any tenant container, including
    # during a failed rollback. Never unlink it, even when refreshing the pair.
    if [[ -d $tls_dir || ${1:-} == preserve ]]; then TENANT_RUNTIME_KEEP=1; fi
    if [[ -s $tls_dir/tls.key && -f $tls_dir/tls.key && -f $tls_dir/tls.crt &&
          $(stat -c '%a' -- "$tls_dir/tls.key") == 400 ]] && cmp -s -- "$TLS_CERT_DIR/tls.crt" "$tls_dir/tls.crt"; then
        return 0
    fi
    mkdir -p -- "$tls_dir" || tenant_fail 'Cannot create tenant runtime TLS directory'
    chmod 755 -- "$root/$TENANT_ID" "$tls_dir" || tenant_fail 'Cannot set tenant runtime TLS directory mode'
    key_tmp=$tls_dir/.tls.key.$$
    TENANT_SECRET_TEMP_FILES+=("$key_tmp")
    if ! (umask 077; "${TENANT_AGE_ARGS[@]}" -d -i "$TENANT_SECRETS_IDENTITY_RESOLVED" < "$TLS_CERT_DIR/tls.key.age" > "$key_tmp"); then
        rm -f -- "$key_tmp"
        tenant_fail 'Cannot decrypt tenant TLS private key'
    fi
    chmod 400 "$key_tmp" || tenant_fail 'Cannot protect tenant runtime TLS key'
    if [[ $(id -u) == 0 ]]; then chown 65532:65532 "$key_tmp" || tenant_fail 'Cannot set tenant TLS key owner 65532:65532'
    else sudo -n chown 65532:65532 -- "$key_tmp" 2>/dev/null || tenant_fail 'Cannot set tenant TLS key owner 65532:65532'; fi
    mv -- "$key_tmp" "$tls_dir/tls.key" || tenant_fail 'Cannot publish tenant runtime TLS key'
    # Publish the certificate last. An interruption before this rename leaves a
    # certificate mismatch, forcing the next prepare to refresh both files.
    cp -- "$TLS_CERT_DIR/tls.crt" "$tls_dir/tls.crt" || tenant_fail 'Cannot copy tenant runtime TLS certificate'
    chmod 644 "$tls_dir/tls.crt" || tenant_fail 'Cannot set tenant runtime TLS certificate mode'
    TENANT_RUNTIME_TLS_DIR=$tls_dir
    TENANT_RUNTIME_CLEANUP_ON_EXIT=1
}

tenant_runtime_secrets_prepare() {
    local root=$(tenant_runtime_root) dir key tmp file value app_user game_db existed=0
    [[ ${TENANT_SECRETS_LOADED:-0} == 1 ]] || tenant_fail 'Tenant secrets must be loaded before runtime preparation'
    tenant_secrets_format_check 'Cannot prepare runtime secrets'
    tenant_runtime_root_validate
    dir=$root/$TENANT_ID/secrets
    [[ ! -L "$root/$TENANT_ID" && ! -L $dir ]] || tenant_fail 'Tenant runtime secrets path must not be a symlink'
    if [[ -e $dir && ! -d $dir ]]; then tenant_fail 'Tenant runtime secrets path is not a directory'; fi
    if [[ -d $dir ]]; then existed=1; fi
    TENANT_RUNTIME_SECRETS_DIR=$dir
    TENANT_RUNTIME_CLEANUP_ON_EXIT=1
    if [[ $existed == 1 ]]; then TENANT_RUNTIME_KEEP=1; fi
    if [[ ! -e $dir ]]; then
        (umask 077; mkdir -p -m 755 -- "$root/$TENANT_ID"; mkdir -m 700 -- "$dir") || tenant_fail 'Cannot create tenant runtime secrets directory safely'
    fi
    [[ $(stat -c '%u:%a' -- "$dir") == "$(id -u):700" ]] || tenant_fail 'Tenant runtime secrets directory must be owned by the effective user at mode 0700'
    while IFS= read -r key; do
        if [[ $key == REDIS_EXPORTER_PASSWORDS ]]; then
            value=${TENANT_SECRETS[REDIS_PASSWORD]:-}
            value=${value//\\/\\\\}; value=${value//\"/\\\"}
            value=${value//$'\t'/\\t}; value=${value//$'\r'/\\r}
            value='{"redis://redis:6379":"'$value'"}'
        elif [[ $key == GAME_DB_URL ]]; then
            # The stored DSN is the host helper's template. Containers use the
            # internal game DB, exactly as the shared Compose stack does.
            app_user=$(tenant_env_get "$ENV_FILE" POSTGRES_GAME_APP_USER || true)
            game_db=$(tenant_env_get "$ENV_FILE" POSTGRES_GAME_DB || true)
            value="postgres://${app_user:-gamestate}:${TENANT_SECRETS[POSTGRES_GAME_APP_PASSWORD]:-}@postgres-game:5432/${game_db:-gamestate}?sslmode=disable"
        elif [[ $key == ANALYTICS_PLAYER_KEY ]]; then
            # Always published: the Compose bind mount has create_host_path
            # false. A legacy store without the key gets an EMPTY file, which
            # the entrypoint does not export, so analytics stays disabled.
            value=${TENANT_SECRETS[ANALYTICS_PLAYER_KEY]:-}
        else
            [[ -v TENANT_SECRETS[$key] ]] || continue
            value=${TENANT_SECRETS[$key]}
        fi
        file=$dir/$key
        [[ $key =~ ^[A-Z0-9_]+$ && $file == "$dir/"* ]] || tenant_fail 'Invalid tenant runtime secret key'
        tmp=$(mktemp "$dir/.${key}.XXXXXX") || tenant_fail "Cannot create runtime secret temporary file: $key"
        TENANT_SECRET_TEMP_FILES+=("$tmp")
        if ! printf '%s' "$value" > "$tmp"; then rm -f -- "$tmp"; tenant_fail "Cannot write runtime secret: $key"; fi
        chmod 400 -- "$tmp" || tenant_fail "Cannot protect runtime secret: $key"
        if [[ $(id -u) == 0 ]]; then
            chown 65532:65532 -- "$tmp" || tenant_fail "Cannot set runtime secret owner: $key"
        else
            sudo -n chown 65532:65532 -- "$tmp" 2>/dev/null || tenant_fail "Cannot set runtime secret owner: $key"
        fi
        mv -- "$tmp" "$file" || tenant_fail "Cannot publish runtime secret: $key"
    done < <(tenant_secret_keys; printf '%s\n' REDIS_EXPORTER_PASSWORDS)
    # Remove stale files after publishing the new set. Never follow symlinks.
    while IFS= read -r -d '' file; do
        [[ -f $file && ! -L $file ]] || tenant_fail 'Tenant runtime secret path contains an unsafe entry'
        key=${file##*/}
        [[ $key == REDIS_EXPORTER_PASSWORDS || $key == ANALYTICS_PLAYER_KEY || -v TENANT_SECRETS[$key] ]] || rm -f -- "$file" || tenant_fail "Cannot remove stale runtime secret: $key"
    done < <(find "$dir" -mindepth 1 -maxdepth 1 -print0)
    TENANT_RUNTIME_SECRETS_READY=1
}

# Runtime secret files and the runtime TLS key are owned by 65532 at mode
# 0400. A non-root caller cannot overwrite them (so shred cannot work, and on
# tmpfs it adds nothing over unlink) and needs no sudo to remove them: unlink
# needs write access to the containing directory, not ownership of the file.
# That holds only when the caller owns every directory involved and none has
# the sticky bit (on a sticky directory unlink of another uid's file depends
# on who owns the directory). Prove it before anything is removed: the
# runtime root, then every directory under the subtree, must be owned by the
# effective user, have no sticky bit and not be writable by group or others;
# the runtime root and the secrets directory must be exactly 0700. A symlink
# anywhere refuses; find never follows one. On refusal print the path and the
# problem, remove nothing and return 1 (fail closed).
tenant_runtime_unlink_check() {
    local root=$1 top=$2 uid path owner mode problem
    local -a parents=()
    [[ $top == "$root"/* ]] || { printf 'tenant: Refusing to remove tenant runtime files outside %s: %s\n' "$root" "$top" >&2; return 1; }
    uid=$(id -u)
    # The runtime root and every directory between it and the subtree.
    path=$top
    while [[ $path != "$root" ]]; do path=${path%/*}; parents+=("$path"); done
    for path in "${parents[@]}" "$top"; do
        [[ ! -L $path ]] || { printf 'tenant: Refusing to remove tenant runtime files: symlink at %s\n' "$path" >&2; return 1; }
    done
    [[ -e $top ]] || return 0
    while IFS= read -r -d '' path; do
        if [[ -L $path ]]; then
            printf 'tenant: Refusing to remove tenant runtime files: symlink at %s\n' "$path" >&2
            return 1
        fi
        [[ -d $path ]] || continue
        owner=$(stat -c '%u' -- "$path" 2>/dev/null || printf '')
        mode=$(stat -c '%a' -- "$path" 2>/dev/null || printf '')
        problem=''
        if [[ $owner != "$uid" ]]; then problem="directory owned by uid ${owner:-unknown}, not the effective user $uid"
        elif [[ ! $mode =~ ^[0-7]{3,4}$ ]]; then problem='directory mode is unreadable'
        elif (( (8#$mode & 01000) != 0 )); then problem="directory has the sticky bit (mode $mode)"
        elif (( (8#$mode & 022) != 0 )); then problem="directory is writable by group or others (mode $mode)"
        elif [[ ($path == "$root" || $path == "${top%/secrets}/secrets") && $mode != 700 ]]; then
            problem="directory must have mode 0700 (mode $mode)"
        fi
        if [[ -n $problem ]]; then
            printf 'tenant: Refusing to remove tenant runtime files: %s: %s\n' "$path" "$problem" >&2
            return 1
        fi
    done < <(printf '%s\0' "${parents[@]}"; find "$top" -print0)
}

tenant_runtime_secrets_remove() {
    local root=$(tenant_runtime_root) path
    path=${TENANT_RUNTIME_SECRETS_DIR:-$root/$TENANT_ID/secrets}
    [[ $TENANT_ID =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ && $TENANT_ID != *--* && $root == /* && $root != / && ! -L $root ]] || return 1
    [[ $path == "$root/$TENANT_ID/secrets" && ! -L "$root/$TENANT_ID" && ! -L $path ]] || return 1
    tenant_runtime_unlink_check "$root" "$path" || return 1
    [[ ! -e $path ]] || rm -rf -- "$path" || return 1
    rmdir -- "$root/$TENANT_ID" 2>/dev/null || true
    TENANT_RUNTIME_SECRETS_DIR=''
    TENANT_RUNTIME_SECRETS_READY=0
}

tenant_runtime_tls_remove() {
    local root=$(tenant_runtime_root) path
    path=${TENANT_RUNTIME_TLS_DIR:-$root/$TENANT_ID/tls}
    [[ $TENANT_ID =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ && $TENANT_ID != *--* && $root == /* && $root != / && ! -L $root ]] || return 1
    [[ $path == "$root/$TENANT_ID/tls" && ! -L "$root/$TENANT_ID" && ! -L $path ]] || return 1
    # Covers tls/ (the 65532-owned tls.key) and secrets/ (65532-owned files).
    tenant_runtime_unlink_check "$root" "$root/$TENANT_ID" || return 1
    rm -rf -- "$root/$TENANT_ID" || return 1
    TENANT_RUNTIME_TLS_DIR=''
    TENANT_RUNTIME_SECRETS_DIR=''
    TENANT_RUNTIME_SECRETS_READY=0
    TENANT_RUNTIME_KEEP=0
}

tenant_compose_run() {
    local action=${1:-} status=0
    local -a args=("$@")
    case "$action" in
        up|create|run|restart)
            [[ ${TENANT_SECRETS_LOADED:-0} == 1 ]] || tenant_fail "Cannot compose $action without loaded tenant secrets"
            local key
            while IFS= read -r key; do
                if tenant_secret_optional "$key" && [[ ! -v TENANT_SECRETS[$key] ]]; then continue; fi
                [[ -n ${TENANT_SECRETS[$key]:-} ]] || tenant_fail "Cannot compose $action: tenant secret missing or empty: $key"
            done < <(tenant_secret_keys)
            tenant_secrets_format_check "Cannot compose $action" ;;
    esac
    if [[ $action == up || $action == create || $action == run || $action == restart ]]; then
        if [[ ${TENANT_RUNTIME_SECRETS_READY:-0} != 1 ]]; then tenant_runtime_secrets_prepare; fi
    fi
    tenant_compose_args "${args[@]}"
    (
        tenant_compose_environment
        if [[ -n ${TENANT_RUNTIME_TLS_DIR:-} ]]; then export TLS_DIR=$TENANT_RUNTIME_TLS_DIR; fi
        if [[ -n ${TENANT_RUNTIME_SECRETS_DIR:-} ]]; then export TENANT_RUNTIME_SECRETS_DIR; fi
        cd -- "$DEPLOY_DIR"
        "${COMPOSE_ARGS[@]}"
    ) || status=$?
    if [[ $status == 0 ]]; then
        case "$action" in up|create|run|restart) TENANT_RUNTIME_KEEP=1 ;; esac
    fi
    return "$status"
}

tenant_secrets_refuse_plain() {
    [[ -z $(tenant_env_plain_secrets "$ENV_FILE") && ! -f $TLS_CERT_DIR/tls.key ]] ||
        tenant_fail "plaintext secrets in $ENV_FILE; run: tenant.sh secrets-migrate $TENANT_ID --apply"
}

# Destroys a plaintext secret outside the runtime root (state dir env inode or
# a legacy plaintext TLS key). Provision and rotate only pass files the caller
# just created, so the normal lifecycle never takes the sudo branch. Only the
# operator verb secrets-migrate can meet a file owned by another uid (a legacy
# plaintext key chowned to 65532); it keeps sudo and fails with the missing
# right named. Runtime-root files are removed by tenant_runtime_*_remove.
tenant_secret_plain_remove() {
    local file=$1
    [[ -e $file || -L $file ]] || return 0
    [[ ! -L $file ]] || { printf 'tenant: Refusing to destroy plaintext secret through a symlink: %s\n' "$file" >&2; return 1; }
    if [[ -O $file ]]; then
        if command -v shred >/dev/null 2>&1; then shred -f -u -- "$file"; else rm -f -- "$file"; fi
    elif command -v shred >/dev/null 2>&1; then
        sudo -n shred -f -u -- "$file" 2>/dev/null || {
            printf 'tenant: Cannot destroy plaintext secret owned by another user: sudo -n shred is not permitted; run secrets-migrate as root: %s\n' "$file" >&2
            return 1
        }
    else
        sudo -n rm -f -- "$file" 2>/dev/null || {
            printf 'tenant: Cannot remove plaintext secret owned by another user: sudo -n rm is not permitted; run secrets-migrate as root: %s\n' "$file" >&2
            return 1
        }
    fi
}

tenant_secrets_cleanup() {
    local file
    # A hard link retains the old env inode across the atomic rename. Before
    # rename, only unlink the extra name; afterwards destroy its secret bytes.
    if [[ -n ${TEMP_MIGRATE_OLD:-} && -e $TEMP_MIGRATE_OLD ]]; then
        if [[ $TEMP_MIGRATE_OLD -ef ${TEMP_MIGRATE_ENV:-} ]]; then rm -f -- "$TEMP_MIGRATE_OLD"
        else tenant_secret_plain_remove "$TEMP_MIGRATE_OLD"; fi
    fi
    if [[ -n ${TENANT_PROVISION_NEW_STORE:-} && ! -e $ENV_FILE ]]; then
        rm -f -- "$TENANT_PROVISION_NEW_STORE"
    fi
    for file in "${TENANT_SECRET_TEMP_FILES[@]}"; do rm -f -- "$file" || true; done
    [[ -z ${TEMP_SECRETS_RECIPIENTS:-} ]] || rm -f -- "$TEMP_SECRETS_RECIPIENTS"
    if [[ ${TENANT_RUNTIME_CLEANUP_ON_EXIT:-0} == 1 && ${TENANT_RUNTIME_KEEP:-0} != 1 ]]; then
        # Compose may fail after starting part of the stack. Retain mounted
        # files whenever a project container still references this subtree.
        local containers container sources root=$(tenant_runtime_root)
        if ! containers=$(docker ps -a --filter "label=com.docker.compose.project=$PROJECT" --format '{{.ID}}' 2>/dev/null); then
            TENANT_RUNTIME_KEEP=1
        else
            while IFS= read -r container; do
                [[ -n $container ]] || continue
                if ! sources=$(docker inspect --format '{{range .Mounts}}{{println .Source}}{{end}}' "$container" 2>/dev/null); then
                    TENANT_RUNTIME_KEEP=1; break
                fi
                while IFS= read -r file; do
                    if [[ $file == "$root/$TENANT_ID" || $file == "$root/$TENANT_ID/"* ]]; then TENANT_RUNTIME_KEEP=1; break; fi
                done <<< "$sources"
            done <<< "$containers"
        fi
    fi
    if [[ ${TENANT_RUNTIME_CLEANUP_ON_EXIT:-0} == 1 && ${TENANT_RUNTIME_KEEP:-0} != 1 ]]; then
        tenant_runtime_secrets_remove || true
        tenant_runtime_tls_remove || true
    fi
}
