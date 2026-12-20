#!/usr/bin/env bash
# Offline age-compatible stdin/stdout shim. It deliberately does not claim
# confidentiality; tests use it only when age is unavailable. The envelope
# keeps plaintext out of files while preserving the age header and CLI shape.

# Shared setup for offline suites. Call in a fixture tree outside DEPLOY_DIR.
tenant_test_secrets_setup() {
    local work=$1 here
    here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
    export TENANT_SECRETS_IDENTITY=$work/identity
    export TENANT_RUNTIME_DIR=$work/runtime TENANT_RUNTIME_FS_CHECK=skip
    unset TENANT_SECRETS_RECIPIENTS_FILE TENANT_SECRETS_CONFIGURED TEMP_SECRETS_RECIPIENTS
    if command -v age >/dev/null 2>&1 && command -v age-keygen >/dev/null 2>&1; then
        export TENANT_AGE_CMD=age TENANT_AGE_KEYGEN_CMD=age-keygen
        age-keygen -o "$TENANT_SECRETS_IDENTITY" 2>/dev/null || return 1
    else
        export TENANT_AGE_CMD="bash $here/fake-age.sh" TENANT_AGE_KEYGEN_CMD="bash $here/fake-age.sh keygen"
        printf 'AGE-SECRET-KEY-FAKE-OFFLINE-ONLY\n' > "$TENANT_SECRETS_IDENTITY" || return 1
    fi
    chmod 600 "$TENANT_SECRETS_IDENTITY"
}

if [[ ${BASH_SOURCE[0]} != "$0" ]]; then return 0; fi
set -euo pipefail
if [[ ${1:-} == keygen ]]; then
    [[ ${2:-} == -y && -r ${3:-} ]] || exit 2
    printf 'age1fakeofflineonly\n'
    exit 0
fi
mode=encrypt identity='' recipients=''
while (($#)); do
    case "$1" in
        -d) mode=decrypt ;;
        -i) shift; identity=${1:-} ;;
        -R) shift; recipients=${1:-} ;;
        -o) echo 'fake-age: -o is forbidden; use stdout redirection' >&2; exit 2 ;;
        -*) ;;
    esac
    shift
done
if [[ $mode == encrypt ]]; then
    [[ -n $recipients ]] || { echo 'fake-age: recipient file required' >&2; exit 2; }
    printf 'age-encryption.org/v1\n'
    base64 | tr -d '\n'
    printf '\n'
else
    [[ -n $identity ]] || { echo 'fake-age: identity file required' >&2; exit 2; }
    IFS= read -r header || true
    [[ $header == age-encryption.org/v1 ]] || { echo 'fake-age: invalid header' >&2; exit 1; }
    body=$(cat)
    body=${body//$'\n'/}
    printf '%s' "$body" | base64 -d
fi
