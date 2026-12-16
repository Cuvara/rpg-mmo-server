#!/usr/bin/env bash
# Alloc G6 after E4: recreate ONLY the gateway of the manual stack (project rpg-mmo-meta) with the per-IP
# connection limiter disabled (off) or at the deployed default (default), from the same image and compose
# files, by a process-environment override. No file is changed. Run on the VM.
# Usage: gw-limiter.sh off|default <evidence dir>
set -euo pipefail
MODE="$1"; OUT="$2"; mkdir -p "$OUT"
cd /home/ubuntu/rpg-mmo-server/backend/deploy
F="-f docker-compose.yml -f docker-compose.override.yml -f docker-compose.tls.yml -f docker-compose.override.tls.yml"
snap() {
  for c in $(docker ps -a --format '{{.Names}}' | grep -E '^rpg-' | grep -v '^rpg-tc-' | sort); do
    docker inspect "$c" --format '{{.Name}} cid={{printf "%.12s" .Id}} image={{.Image}} started={{.State.StartedAt}} restarts={{.RestartCount}}'
  done
}
conf() {
  docker inspect rpg-gateway --format '{{range .Config.Env}}{{println .}}{{end}}' | grep -E '^GATEWAY_(CONN_RATE_PER_MIN|CONN_BURST)=' | sort
  docker inspect rpg-gateway --format 'config_hash={{index .Config.Labels "com.docker.compose.config-hash"}} image={{.Image}} cid={{printf "%.12s" .Id}} started={{.State.StartedAt}}'
}
snap > "$OUT/containers-before-$MODE.txt"; conf > "$OUT/gateway-conf-before-$MODE.txt"
date -u +%FT%T.%3NZ > "$OUT/recreate-$MODE-utc.txt"
if [ "$MODE" = off ]; then
  GATEWAY_CONN_RATE_PER_MIN=0 docker compose -p rpg-mmo-meta $F --env-file .env --profile realtime up -d --no-deps --no-build gateway 2>&1 \
    | sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' > "$OUT/compose-$MODE.txt"
elif [ "$MODE" = default ]; then
  env -u GATEWAY_CONN_RATE_PER_MIN docker compose -p rpg-mmo-meta $F --env-file .env --profile realtime up -d --no-deps --no-build gateway 2>&1 \
    | sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' > "$OUT/compose-$MODE.txt"
else
  echo "usage: gw-limiter.sh off|default <dir>" >&2; exit 2
fi
for _ in $(seq 1 30); do curl -sf http://localhost:9102/healthz > /dev/null 2>&1 && break; sleep 1; done
sleep 2
snap > "$OUT/containers-after-$MODE.txt"; conf > "$OUT/gateway-conf-after-$MODE.txt"
docker logs rpg-gateway 2>&1 | grep -E '"msg":"(starting gateway|gateway listening)"' | tail -2 \
  | sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' > "$OUT/gateway-startup-$MODE.txt"
(./stack.sh health 2>&1 || true) | sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' > "$OUT/stack-health-$MODE.txt"
cat "$OUT/compose-$MODE.txt" "$OUT/gateway-conf-after-$MODE.txt" "$OUT/gateway-startup-$MODE.txt" "$OUT/stack-health-$MODE.txt"
echo "--- containers other than rpg-gateway, before vs after:"
diff <(grep -v '^/rpg-gateway ' "$OUT/containers-before-$MODE.txt") <(grep -v '^/rpg-gateway ' "$OUT/containers-after-$MODE.txt") && echo others-unchanged
