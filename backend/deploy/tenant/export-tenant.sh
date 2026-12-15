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
ROOT=$(realpath -m -- "${ROOT:-${TENANT_EXPORT_ROOT:-/var/lib/rpg-mmo-tenant-exports}}") || tenant_fail 'Cannot resolve export root'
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
PARTIAL_DIR=''
export_cleanup() {
    local status=$?
    if ((status != 0)); then
        printf 'tenant: Export failed; incomplete export removed\n' >&2
        if [[ -n $PARTIAL_DIR ]]; then
            rm -rf -- "$PARTIAL_DIR" || printf 'tenant: Cannot remove incomplete export: %s\n' "$PARTIAL_DIR" >&2
        fi
    fi
    tenant_cleanup
    if ((status != 0)); then exit 1; fi
}
trap export_cleanup EXIT
tenant_lock
require_row
validate_identity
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

# Never follow a tenant-directory symlink to another tenant's export tree.
[[ ! -L $ROOT/$TENANT_ID ]] || tenant_fail 'Tenant export parent must not be a symlink'
mkdir -p -- "$ROOT/$TENANT_ID" || tenant_fail 'Cannot create export parent'
chmod 700 -- "$ROOT" "$ROOT/$TENANT_ID" || tenant_fail 'Cannot protect export parents'
mkdir -- "$OUT_DIR" || tenant_fail 'Export directory already exists or cannot be created'
PARTIAL_DIR=$OUT_DIR
chmod 700 -- "$OUT_DIR"

# Local socket authentication inside each exact tenant container; no passwords.
pg_exec() {
    local container=$1 PGUSER=$2 PGDATABASE=$3
    shift 3
    export PGUSER PGDATABASE
    "$DOCKER" exec -e PGUSER -e PGDATABASE "$container" "$@" 2>/dev/null
}
write_dump() {
    local name=$1 format=$2 container=$3 user=$4 database=$5
    pg_exec "$container" "$user" "$database" pg_dump "$format" --no-owner --no-privileges > "$OUT_DIR/$name.partial" || tenant_fail "Cannot dump $name"
    [[ -s $OUT_DIR/$name.partial ]] || tenant_fail "Empty dump: $name"
    chmod 600 -- "$OUT_DIR/$name.partial"
    mv -- "$OUT_DIR/$name.partial" "$OUT_DIR/$name"
}
write_dump meta.dump -Fc "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB"
write_dump meta.sql --format=plain "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB"
write_dump gamestate.dump -Fc "$GAME_CONTAINER" "$POSTGRES_GAME_USER" "$POSTGRES_GAME_DB"
write_dump gamestate.sql --format=plain "$GAME_CONTAINER" "$POSTGRES_GAME_USER" "$POSTGRES_GAME_DB"
for kind in meta gamestate; do
    container=$META_CONTAINER; [[ $kind != gamestate ]] || container=$GAME_CONTAINER
    listing=$("$DOCKER" exec -i "$container" pg_restore --list < "$OUT_DIR/$kind.dump" 2>/dev/null) || tenant_fail "Unreadable archive: $kind.dump"
    # pg_restore emits semicolon-prefixed comments even for an empty archive.
    [[ -n $(printf '%s\n' "$listing" | sed '/^[[:space:]]*;/d; /^[[:space:]]*$/d') ]] || tenant_fail "Archive has no entries: $kind.dump"
done

META_VERSION=$(pg_exec "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB" psql -X -v ON_ERROR_STOP=1 -tA -c 'SHOW server_version') || tenant_fail 'Cannot read meta version'
GAME_VERSION=$(pg_exec "$GAME_CONTAINER" "$POSTGRES_GAME_USER" "$POSTGRES_GAME_DB" psql -X -v ON_ERROR_STOP=1 -tA -c 'SHOW server_version') || tenant_fail 'Cannot read game version'
DUMP_VERSION=$(pg_exec "$META_CONTAINER" "$POSTGRES_USER" "$POSTGRES_DB" pg_dump --version) || tenant_fail 'Cannot read pg_dump version'
image_version() { "$DOCKER" inspect -f '{{.Config.Image}}' "$PREFIX-$1" 2>/dev/null || true; }
NAKAMA_IMAGE=$(image_version nakama)
GAME_IMAGE=$(image_version gameserver)
GATEWAY_IMAGE=$(image_version gateway)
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
    printf '],"excluded":["redis","secrets","tls","object-storage"]}\n'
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
