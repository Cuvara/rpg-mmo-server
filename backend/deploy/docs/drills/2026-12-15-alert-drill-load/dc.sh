#!/usr/bin/env bash
# Drill compose wrapper: reproduces the environment stack.sh/meta-deploy.sh give compose
# for the manual stack (rpg-mmo-meta): .env loaded with set -a, LOCAL_ADVERTISE_HOST from
# the advertised host the live map_01 container carries. Extra -f files come from DC_EXTRA.
set -euo pipefail
cd "$HOME/rpg-mmo-server/backend/deploy"
set -a; . ./.env; set +a
export TLS_DIR
adv=$(docker inspect rpg-gameserver --format '{{range .Config.Env}}{{println .}}{{end}}' | sed -n 's/^GAMESERVER_PUBLIC_ADDR=//p')
export LOCAL_ADVERTISE_HOST="${ADV_HOST:-${adv%:*}}"
exec docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml \
  -f docker-compose.tls.yml -f docker-compose.override.tls.yml ${DC_EXTRA:-} \
  --env-file .env --profile realtime --profile monitoring "$@"
