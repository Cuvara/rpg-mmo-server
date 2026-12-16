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
# Do not exec: retain tenant_setup cleanup/signal handling (no files are created).
python3 "$HERE/logs-redact.py" "$TENANT_ID" "$ENV_FILE" "$@"
