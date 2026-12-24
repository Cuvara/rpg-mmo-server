#!/usr/bin/env bash
# Drill copy of the TENANTS.md "Restore a tenant" smoke snippet, run as root from
# the VM checkout's backend/deploy: smoke.sh <tenant>.
# One change: the three smoke secrets and the app password come from the tenant's
# decrypted secret store (in memory, tenant_secrets_load), because the env file no
# longer holds them (Secrets at rest). Values are exported to the smoketest process
# only and never printed.
set -euo pipefail
set +x
id=${1:?tenant id}
source tenant/lib.sh
tenant_setup "$id"
require_row
tenant_secrets_load
for key in JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY; do
    value=$(tenant_secret_get "$key") || value=''
    export "$key=$value"
done
app_user=$(tenant_env_get "$ENV_FILE" POSTGRES_GAME_APP_USER) || app_user=gamestate
app_pass=$(tenant_secret_get POSTGRES_GAME_APP_PASSWORD) || tenant_fail 'Missing app password in the secret store'
export GAME_DB_URL="postgres://$app_user:$app_pass@127.0.0.1:${ROW_PORTS[5]}/$(tenant_env_get "$ENV_FILE" POSTGRES_GAME_DB)?sslmode=disable"
unset value app_pass
scheme=http; pins=()
tls_dir=$(tenant_env_get "$ENV_FILE" TLS_DIR) || tls_dir=''
if [[ -n $tls_dir ]]; then
    [[ $tls_dir == /* ]] || tls_dir=$DEPLOY_DIR/$tls_dir
    scheme=https
    pins=(-nakama-tls-cert "$tls_dir/tls.crt" -gateway-tls-cert "$tls_dir/tls.crt")
fi
map_id=$(tenant_env_get "$ENV_FILE" GAMESERVER_MAP_ID) || map_id=map_01
cd "$DEPLOY_DIR/../smoketest"
go run ./cmd/smoketest -nakama-url "$scheme://127.0.0.1:${ROW_PORTS[8]}" \
    -gateway-addr "127.0.0.1:${ROW_PORTS[0]}" -map-id "$map_id" \
    --require-db -expect-migration-version 4 -sealed -encoding proto "${pins[@]}"
