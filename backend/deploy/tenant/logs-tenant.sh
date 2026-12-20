#!/usr/bin/env bash
# Read-only host adapter. No locks, temporary files, compose or state writes.
set -euo pipefail
set +x
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
source "$HERE/lib.sh"
if [[ $# -lt 1 || $1 == -* ]]; then
    printf 'Usage: tenant.sh logs <id> --since <RFC3339|unix> [--until <RFC3339|unix>] [--service <name>] [--max-lines N] [--max-bytes N] [--json]\n' >&2
    exit 2
fi
tenant_setup "$1"
shift
require_row
command -v python3 >/dev/null || tenant_fail 'Python 3 is required for tenant logs'

# Best effort, read only: decrypt the tenant's age secret store into a pipe so the
# helper can mask the secret values. The plaintext never touches disk, argv or the
# environment; only the descriptor number is passed. Any problem (no identity, loose
# identity permissions, no age, wrong key) prints nothing and the helper reports
# secret_store=unavailable; pattern and env file redaction still apply.
logs_secret_stream() {
    local file identity owner mode
    local -a age
    file=$(tenant_secrets_path)
    identity=${TENANT_SECRETS_IDENTITY:-${HOME:-/root}/.config/rpg-mmo/tenant-secrets/identity}
    [[ -f $file && ! -L $file && -r $file ]] || return 0
    [[ -f $identity && ! -L $identity && -r $identity ]] || return 0
    owner=$(stat -c '%u' -- "$identity" 2>/dev/null) || return 0
    mode=$(stat -c '%a' -- "$identity" 2>/dev/null) || return 0
    [[ $owner == "$(id -u)" && $mode =~ ^[0-7]+$ ]] && (( (8#$mode & 077) == 0 )) || return 0
    read -r -a age <<< "${TENANT_AGE_CMD:-age}"
    ((${#age[@]})) && command -v "${age[0]}" >/dev/null 2>&1 || return 0
    "${age[@]}" -d -i "$identity" < "$file" 2>/dev/null || true
}

# An inherited value must never select a descriptor; this script alone sets it.
unset TENANT_LOGS_SECRETS_FD
if [[ -f $(tenant_secrets_path) ]]; then
    exec 3< <(logs_secret_stream)
    export TENANT_LOGS_SECRETS_FD=3
fi
# Do not exec: retain tenant_setup cleanup/signal handling (no files are created).
python3 "$HERE/logs-redact.py" "$TENANT_ID" "$ENV_FILE" "$@"
