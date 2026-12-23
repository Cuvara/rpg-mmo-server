#!/usr/bin/env bash
# Drill-only, read-only: registry keys and TTLs of one tenant's Redis, run as root
# from the VM checkout's backend/deploy: redis-ttl.sh <tenant>. The password is read
# from the tenant's secret store into this process only and never printed.
set -euo pipefail
set +x
id=${1:?tenant id}
source tenant/lib.sh
tenant_setup "$id"
require_row
tenant_secrets_load
REDISCLI_AUTH=$(tenant_secret_get REDIS_PASSWORD)
export REDISCLI_AUTH
r() { docker exec -e REDISCLI_AUTH "$PREFIX-redis" redis-cli --no-auth-warning --raw "$@"; }
echo "dbsize $(r DBSIZE)"
for key in $(r --scan --pattern 'servers:*'); do
    echo "$key type=$(r TYPE "$key") ttl=$(r TTL "$key")"
done
