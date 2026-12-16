#!/usr/bin/env bash
# Run on the Linux VM. Never enable shell tracing around credentials.
set +x
set -euo pipefail
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
PYTHON_IMAGE='python:3.12-slim-bookworm@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64'
inventory_args=()
inventory_mount=()
if (( $# > 0 )) && [[ "$1" != --* ]]; then
    inventory=$(realpath -- "$1")
    shift
    [[ -f "$inventory" ]] || { echo 'Inventory is not a regular file' >&2; exit 2; }
    inventory_args=(--inventory /inventory.tsv)
    inventory_mount=(-v "$inventory:/inventory.tsv:ro")
else
    incident=false
    for option in "$@"; do
        [[ "$option" != --incident-post && "$option" != --incident-clear ]] || incident=true
    done
    if [[ "$incident" != true ]]; then
        echo 'Usage: bash run.sh INVENTORY [options] | --incident-post/--incident-clear [options]' >&2
        exit 2
    fi
fi
# Do not let extra flags bypass the read-only inventory/environment mounts.
offline=false
for option in "$@"; do
    case "$option" in
        --inventory|--inventory=*|--environments|--environments=*)
            echo 'Inventory and environments paths are managed by run.sh' >&2; exit 2 ;;
        --offline) offline=true ;;
    esac
done
if [[ "$offline" != true ]]; then
    if [[ -n "${KUMA_PASSWORD_FILE:-}" ]]; then
        secret_file=$(realpath -- "$KUMA_PASSWORD_FILE")
        [[ -f "$secret_file" && $(stat -c '%u' -- "$secret_file") == 0 ]] || {
            echo 'Password file must be a root-owned regular file' >&2; exit 2;
        }
        mode=$(stat -c '%a' -- "$secret_file")
        (( (8#$mode & 077) == 0 )) || { echo 'Password file must be root-only (0600 or 0400)' >&2; exit 2; }
        KUMA_PASSWORD=$(cat -- "$secret_file")
    elif [[ -z "${KUMA_PASSWORD:-}" ]]; then
        read -r -s -p 'Kuma admin password: ' KUMA_PASSWORD
        printf '\n' >&2
    fi
    if [[ -z "${KUMA_USERNAME:-}" ]]; then
        read -r -p 'Kuma admin username: ' KUMA_USERNAME
    fi
    export KUMA_USERNAME KUMA_PASSWORD
fi
trap 'unset KUMA_PASSWORD' EXIT
# The password value never appears in docker arguments, only its variable name.
docker run --rm --network host --read-only --tmpfs /tmp:rw,exec,nosuid,nodev,size=256m \
    --cap-drop ALL --security-opt no-new-privileges:true \
    -e KUMA_USERNAME -e KUMA_PASSWORD -e PYTHONDONTWRITEBYTECODE=1 \
    -v "$SCRIPT_DIR:/app/status:ro" \
    -v "$SCRIPT_DIR/../environments.tsv:/app/environments.tsv:ro" \
    "${inventory_mount[@]}" \
    "$PYTHON_IMAGE" sh -ec '
        for option in "$@"; do
            if [ "$option" = --offline ]; then
                exec python /app/status/provision.py "$@"
            fi
        done
        python -m venv /tmp/venv
        /tmp/venv/bin/pip --disable-pip-version-check --no-cache-dir install -q -r /app/status/requirements.txt
        exec /tmp/venv/bin/python /app/status/provision.py "$@"
    ' status-provisioner "${inventory_args[@]}" "$@"
