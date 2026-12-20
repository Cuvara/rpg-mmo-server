#!/usr/bin/env bash
# Customer plaintext database export; default is a read-only plan.
set -euo pipefail
set +x
# shellcheck source=lib.sh
source "$(dirname -- "${BASH_SOURCE[0]}")/lib.sh"

usage() { echo 'Usage: export-tenant.sh <id> [--dir <export-root>] [--apply] [--json]'; }
bad_usage() { usage >&2; exit 2; }
APPLY=0 JSON=0 TENANT_ID='' ROOT=''
while (($#)); do
    case $1 in
        --dir) [[ $# -ge 2 && -n $2 && -z $ROOT ]] || bad_usage; ROOT=$2; shift 2 ;;
        --apply) APPLY=1; shift ;;
        --json) JSON=1; shift ;;
        -h|--help) usage; exit 0 ;;
        -*) bad_usage ;;
        *) [[ -z $TENANT_ID ]] || bad_usage; TENANT_ID=$1; shift ;;
    esac
done
[[ -n $TENANT_ID ]] || bad_usage

# Keep this identical to the facade's JSON string encoder.
json_string() {
    local value=$1 char code i LC_ALL=C
    printf '"'
    for ((i=0; i<${#value}; i++)); do
        char=${value:i:1}
        case "$char" in
            '"') printf '\\"' ;;
            \\) printf '\\\\' ;;
            *)
                printf -v code '%d' "'$char"
                if ((code < 32)); then printf '\\u%04x' "$code"; else printf '%s' "$char"; fi
                ;;
        esac
    done
    printf '"'
}
progress() {
    if [[ $JSON == 1 ]]; then printf "$@" >&2; else printf "$@"; fi
}
tenant_setup "$TENANT_ID"
require_row
validate_identity() {
    [[ $PREFIX =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ && $PROJECT =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || tenant_fail 'Malformed tenant registry identity'
}
validate_identity
# Preserve symlinks for the directory checks below instead of resolving them away.
ROOT=$(realpath -ms -- "${ROOT:-${TENANT_EXPORT_ROOT:-/var/lib/rpg-mmo-tenant-exports}}") || tenant_fail 'Cannot resolve export root'
STAMP=$(date -u +%Y%m%dT%H%M%SZ) || tenant_fail 'Cannot read UTC time'
CREATED_AT=${STAMP:0:4}-${STAMP:4:2}-${STAMP:6:2}T${STAMP:9:2}:${STAMP:11:2}:${STAMP:13:2}Z
OUT_DIR=$ROOT/$TENANT_ID/$STAMP
NAMES=(meta.dump meta.sql gamestate.dump gamestate.sql)
[[ ! -e $OUT_DIR && ! -L $OUT_DIR ]] || tenant_fail 'Export directory already exists'
progress '[tenant-export] tenant=%s containers=%s-postgres,%s-postgres-game dir=%s\n' "$TENANT_ID" "$PREFIX" "$PREFIX" "$OUT_DIR"
progress '[tenant-export] files: meta.dump meta.sql gamestate.dump gamestate.sql manifest.json SHA256SUMS\n'
if [[ $APPLY == 0 ]]; then
    progress '[tenant-export] PLAN_COMPLETE tenant=%s; pass --apply to act.\n' "$TENANT_ID"
    if [[ $JSON == 1 ]]; then
        printf '{"tenant_id":'; json_string "$TENANT_ID"
        printf ',"state":"planned","export_dir":'; json_string "$OUT_DIR"
        printf ',"files":["meta.dump","meta.sql","gamestate.dump","gamestate.sql","manifest.json","SHA256SUMS"]}\n'
    fi
    exit 0
fi

umask 077
PARTIAL_DIR='' ERROR_LOG=''
export_cleanup() {
    local status=$?
    [[ -z $ERROR_LOG ]] || rm -f -- "$ERROR_LOG"
    if ((status != 0)); then
        if [[ -n $PARTIAL_DIR ]]; then
            printf 'tenant: Export failed; incomplete export removed\n' >&2
            rm -rf -- "$PARTIAL_DIR" || printf 'tenant: Cannot remove incomplete export: %s\n' "$PARTIAL_DIR" >&2
        else
            printf 'tenant: Export failed\n' >&2
        fi
    fi
    tenant_cleanup
    if ((status != 0)); then exit 1; fi
}
trap export_cleanup EXIT
tenant_lock
require_row
validate_identity
private_directory() {
    local path=$1 required_mode=${2:-} owner mode
    [[ ! -L $path ]] || tenant_fail 'Export parent must not be a symlink'
    if [[ -e $path ]]; then
        [[ -d $path ]] || tenant_fail 'Export parent must be a directory'
        owner=$(stat -c %u -- "$path") || tenant_fail 'Cannot read export parent owner'
        mode=$(stat -c %a -- "$path") || tenant_fail 'Cannot read export parent mode'
        [[ $owner == "$EUID" && $mode =~ ^[0-7]{3,4}$ ]] || tenant_fail 'Export parent must belong to the effective user'
        (( (8#$mode & 0077) == 0 )) || tenant_fail 'Export parent must have no group or other permissions'
        [[ -z $required_mode || $mode == "$required_mode" ]] || tenant_fail 'Tenant export parent must be mode 0700'
    else
        # Do not create or change any ancestor of the configured export root.
        mkdir -m 700 -- "$path" || tenant_fail 'Cannot create private export parent; its parent must exist'
    fi
}
private_directory "$ROOT"
private_directory "$ROOT/$TENANT_ID" 700
META_CONTAINER=$PREFIX-postgres GAME_CONTAINER=$PREFIX-postgres-game
DOCKER=$(type -P docker || type -P docker.exe || true)
[[ -n $DOCKER ]] || tenant_fail 'Docker CLI is required'
for key in POSTGRES_USER POSTGRES_DB POSTGRES_GAME_USER POSTGRES_GAME_DB; do
    value=$(tenant_env_get "$ENV_FILE" "$key") || tenant_fail "Missing tenant connection key: $key"
    [[ -n $value ]] || tenant_fail "Empty tenant connection key: $key"
    printf -v "$key" '%s' "$value"
done
unset value
for container in "$META_CONTAINER" "$GAME_CONTAINER"; do
    state=$("$DOCKER" inspect -f '{{.State.Running}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' "$container" 2>/dev/null) || tenant_fail 'Cannot inspect data container'
    [[ ${state%$'\r'} == 'true healthy' ]] || tenant_fail 'Data containers must be running and healthy'
done

mkdir -m 700 -- "$OUT_DIR" || tenant_fail 'Export directory already exists or cannot be created'
PARTIAL_DIR=$OUT_DIR
ERROR_LOG=$(mktemp "$OUT_DIR/.stderr.XXXXXX") || tenant_fail 'Cannot create private diagnostic file'

# Read secret values only for literal redaction, never source or export them.
# As in restore-tenant.sh redact_log, quoted substitution treats secrets literally.
redact_log() {
    local key secret line
    local -a secrets=()
    # Export never decrypts a migrated tenant. Container diagnostics can contain
    # credentials, so retain only a fixed diagnostic rather than unknown values.
    if [[ -f $(tenant_secrets_path) ]]; then
        while IFS= read -r line || [[ -n $line ]]; do
            printf '[tenant-export] database diagnostic withheld (encrypted tenant)\n'
        done
        return 0
    fi
    while IFS= read -r line || [[ -n $line ]]; do
        if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)= ]]; then
            key=${BASH_REMATCH[1]}
            case $key in
                *PASSWORD*|*SECRET*|*KEY*|*TOKEN*|MINIO_ROOT_USER)
                    secret=$(tenant_env_get "$ENV_FILE" "$key") || true
                    [[ -z $secret ]] || secrets+=("$secret") ;;
            esac
        fi
    done < "$ENV_FILE"
    while IFS= read -r line || [[ -n $line ]]; do
        for secret in "${secrets[@]}"; do line=${line//"$secret"/[REDACTED]}; done
        printf '%s\n' "$line" || return 1
    done
}
pg_command() {
    local status=0 diagnostic_fd diagnostic_pid
    # Sanitize before writing diagnostics to disk, including failure paths.
    exec {diagnostic_fd}> >(redact_log > "$ERROR_LOG")
    diagnostic_pid=$!
    "$@" 2>&$diagnostic_fd || status=$?
    exec {diagnostic_fd}>&-
    wait "$diagnostic_pid" || return 1
    ((status != 0)) || return 0
    tail -n 5 -- "$ERROR_LOG" >&2
    return 1
}

# Local socket authentication inside each exact tenant container; no passwords.
pg_exec() {
    local container=$1 PGUSER=$2 PGDATABASE=$3
    shift 3
    export PGUSER PGDATABASE
    pg_command "$DOCKER" exec -e PGUSER -e PGDATABASE "$container" "$@"
}
write_dump() {
    local name=$1 format=$2 container=$3 user=$4 database=$5
    shift 5
    pg_exec "$container" "$user" "$database" pg_dump "$format" --no-owner --no-privileges "$@" > "$OUT_DIR/$name.partial" || tenant_fail "Cannot dump $name"
    [[ -s $OUT_DIR/$name.partial ]] || tenant_fail "Empty dump: $name"
    chmod 600 -- "$OUT_DIR/$name.partial"
    mv -- "$OUT_DIR/$name.partial" "$OUT_DIR/$name"
}
# Nakama v3.40.0 migrate/sql: 20201005180855-console.sql creates console_user;
# 20240801100859-add-console-user-mfa.sql adds its MFA secrets/recovery codes;
# 20250926112031-console-fine-grained-acl.sql keeps ACLs on that same table;
# 20251015150737-add-user-notes-audit-acl-templates.sql adds console_audit_log.
# Exclude operator credentials and console audit data, retaining their schemas.
# console_acl_template and setting contain permissions/preferences, not credentials
# or audit records (20250703094700-add-console-settings.sql creates setting).
write_dump meta.dump -Fc "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB" \
    --exclude-table-data=public.console_user --exclude-table-data=public.console_audit_log
write_dump gamestate.dump -Fc "$GAME_CONTAINER" "$POSTGRES_GAME_USER" "$POSTGRES_GAME_DB"
for kind in meta gamestate; do
    container=$META_CONTAINER; [[ $kind != gamestate ]] || container=$GAME_CONTAINER
    listing=$(pg_command "$DOCKER" exec -i "$container" pg_restore --list < "$OUT_DIR/$kind.dump") || tenant_fail "Unreadable archive: $kind.dump"
    # pg_restore emits semicolon-prefixed comments even for an empty archive.
    [[ -n $(printf '%s\n' "$listing" | sed '/^[[:space:]]*;/d; /^[[:space:]]*$/d') ]] || tenant_fail "Archive has no entries: $kind.dump"
    pg_command "$DOCKER" exec -i "$container" pg_restore --no-owner --no-privileges -f - < "$OUT_DIR/$kind.dump" > "$OUT_DIR/$kind.sql.partial" || tenant_fail "Cannot render $kind.sql"
    [[ -s $OUT_DIR/$kind.sql.partial ]] || tenant_fail "Empty SQL copy: $kind.sql"
    mv -- "$OUT_DIR/$kind.sql.partial" "$OUT_DIR/$kind.sql"
done

META_VERSION=$(pg_exec "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB" psql -X -v ON_ERROR_STOP=1 -tA -c 'SHOW server_version') || tenant_fail 'Cannot read meta version'
GAME_VERSION=$(pg_exec "$GAME_CONTAINER" "$POSTGRES_GAME_USER" "$POSTGRES_GAME_DB" psql -X -v ON_ERROR_STOP=1 -tA -c 'SHOW server_version') || tenant_fail 'Cannot read game version'
DUMP_VERSION=$(pg_exec "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB" pg_dump --version) || tenant_fail 'Cannot read pg_dump version'
image_version() { "$DOCKER" inspect -f '{{.Config.Image}}' "$PREFIX-$1" 2>/dev/null || true; }
NAKAMA_IMAGE=$(image_version nakama)
GAME_IMAGE=$(image_version gameserver)
GATEWAY_IMAGE=$(image_version gateway)
rm -f -- "$ERROR_LOG"
ERROR_LOG=''
SIZES=() HASHES=()
for name in "${NAMES[@]}"; do
    size=$(wc -c < "$OUT_DIR/$name"); size=${size//[[:space:]]/}
    hash=$(sha256sum < "$OUT_DIR/$name"); hash=${hash%% *}
    [[ $size =~ ^[0-9]+$ && $hash =~ ^[0-9a-f]{64}$ ]] || tenant_fail 'Invalid file metadata'
    SIZES+=("$size"); HASHES+=("$hash")
done
file_entries() {
    local i
    for i in "${!NAMES[@]}"; do
        ((i == 0)) || printf ','
        printf '{"name":'; json_string "${NAMES[i]}"
        if [[ ${1:-} == manifest ]]; then
            printf ',"database":'; json_string "${NAMES[i]%%.*}"
            printf ',"format":'
            if [[ ${NAMES[i]} == *.dump ]]; then json_string custom; else json_string plain; fi
        fi
        printf ',"bytes":%s,"sha256":' "${SIZES[i]}"; json_string "${HASHES[i]}"; printf '}'
    done
}
write_manifest() {
    printf '{"schema":"rpg-mmo.tenant-export/1","tenant_id":'; json_string "$TENANT_ID"
    printf ',"created_at":'; json_string "$CREATED_AT"
    printf ',"versions":{"postgres_meta_server":'; json_string "$META_VERSION"
    printf ',"postgres_game_server":'; json_string "$GAME_VERSION"
    printf ',"pg_dump":'; json_string "$DUMP_VERSION"
    printf ',"nakama_image":'; json_string "$NAKAMA_IMAGE"
    printf ',"gameserver_image":'; json_string "$GAME_IMAGE"
    printf ',"gateway_image":'; json_string "$GATEWAY_IMAGE"
    printf '},"files":['; file_entries manifest
    printf '],"excluded":["redis","secrets","tls","object-storage","nakama-console-users"]}\n'
}
write_manifest > "$OUT_DIR/manifest.json.partial"
mv -- "$OUT_DIR/manifest.json.partial" "$OUT_DIR/manifest.json"
(cd -- "$OUT_DIR" && sha256sum -- "${NAMES[@]}" manifest.json) > "$OUT_DIR/SHA256SUMS.partial"
mv -- "$OUT_DIR/SHA256SUMS.partial" "$OUT_DIR/SHA256SUMS"
chmod 600 -- "$OUT_DIR/"*
tenant_assert_locked
progress '[tenant-export] EXPORT_COMPLETE tenant=%s dir=%s\n' "$TENANT_ID" "$OUT_DIR"
if [[ $JSON == 1 ]]; then
    printf '{"tenant_id":'; json_string "$TENANT_ID"
    printf ',"state":"exported","export_dir":'; json_string "$OUT_DIR"
    printf ',"created_at":'; json_string "$CREATED_AT"
    printf ',"manifest":"manifest.json","files":['; file_entries
    printf ']}\n'
fi
PARTIAL_DIR=''
