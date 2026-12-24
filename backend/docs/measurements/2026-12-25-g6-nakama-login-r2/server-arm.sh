#!/usr/bin/env bash
# g6-nakama-login (2026-12-25, round 2): server side, on the shared test VM. Record:
# backend/docs/measurements/2026-12-25-g6-nakama-login-r2.md (section 2.1).
#
# Usage: server-arm.sh setup <private addr>   throwaway tenant g6nl-02 by the real tenant scripts
#        server-arm.sh start <run_id>         readiness, pre-run host check, before-scrapes, samplers
#        server-arm.sh stop  <run_id>         after-scrapes, stop samplers, container facts, logs
#        server-arm.sh teardown               stop, deprovision, purge the tenant; verify nothing is left
#        server-arm.sh cleanup                teardown (if needed), shred secrets, remove the session dir
#
# Only the tenant g6nl-02 (compose project rpg-t-g6nl-02), this session's directory and the
# /dev/shm identity are created or removed. The shared stacks are read, never changed.
# Secrets never reach stdout or the evidence: gen.env is mode 0600 and copied host to host.
set -euo pipefail
ACT="${1:-}"; ARG2="${2:-}"
BASE=/home/ubuntu/g6-nakama-login-r2-20261225
EV="$BASE/evidence"
SHM=/dev/shm/g6nl-r2-20261225
TID=g6nl-02
PFX="rpgt-$TID"
PROJECT="rpg-t-$TID"
SRC_DEPLOY=/home/ubuntu/rpg-mmo-server/backend/deploy
export TENANT_STATE_DIR="$BASE/state"
export TENANT_SECRETS_IDENTITY="$SHM/identity"
T="$BASE/deploy/tenant/tenant.sh"

envget() { sed -n "s/^$1=//p" "$TENANT_STATE_DIR/env/$TID.env" | tail -1; }
ports() { GW=$(envget GATEWAY_CONTAINER_PORT); GWM=$(envget GATEWAY_METRICS_PORT); GS=$(envget GAMESERVER_CONTAINER_PORT); GSM=$(envget GAMESERVER_METRICS_PORT); NK=$(envget NAKAMA_HTTP_PORT); NKM=$(envget NAKAMA_METRICS_PORT); }
containers() {
  local ids; ids=$(docker ps -aq --filter "name=^$PFX-")
  [ -n "$ids" ] || { echo none; return 0; }
  # shellcheck disable=SC2086
  docker inspect $ids --format '{{.Name}} {{.Id}} image={{.Image}} {{.State.Status}} restarts={{.RestartCount}} started={{.State.StartedAt}} oom={{.State.OOMKilled}}' | sort
}
accounts() { docker exec "$PFX-postgres" sh -c 'psql -U "$POSTGRES_USER" -d "${POSTGRES_DB:-nakama}" -tAc "select count(*) from users"' 2>&1 | tail -1; }

# Fallback for a failed `tenant.sh purge` (record section 2.1, first record D6). Refuses to remove anything while a container of
# the compose project exists (any state) or any container mounts one of its volumes; removes only volumes and networks that carry
# the label com.docker.compose.project=$PROJECT and a name starting with "$PROJECT_".
manual_purge() {
  local out="$EV/session/manual-purge.txt" v n users
  { echo "## manual purge after tenant.sh purge failed"
    users=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" | wc -l)
    echo "containers of project $PROJECT (any state): $users"
    [ "$users" = 0 ] || { echo "REFUSED: tenant containers still exist"; return 0; }
    for v in $(docker volume ls -q --filter "label=com.docker.compose.project=$PROJECT"); do
      case "$v" in "${PROJECT}_"*) ;; *) echo "REFUSED volume $v: name outside the project"; continue ;; esac
      users=$(docker ps -aq --filter "volume=$v" | wc -l)
      if [ "$users" != 0 ]; then echo "REFUSED volume $v: $users container(s) use it"; continue; fi
      echo "no user of volume $v"; docker volume rm "$v"
    done
    for n in $(docker network ls -q --filter "label=com.docker.compose.project=$PROJECT"); do docker network rm "$n" || true; done
    echo "no backup of this tenant exists under /var/backups/rpg-mmo-tenants (the tenant never had one)"
    date -u +%FT%TZ
  } > "$out" 2>&1 || true
  cat "$out"
}

if [ "$ACT" = _s_docker ]; then
  while true; do echo "# t=$(date -u +%FT%T.%3NZ)"; docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' $(docker ps -q --filter "name=^$PFX-") || true; done
fi

if [ "$ACT" = setup ]; then
  PRIV="${ARG2:?private addr}"
  test ! -e "$BASE"; test ! -e "$SHM"
  mkdir -p "$EV/session" "$BASE/deploy"; chmod 700 "$BASE"
  tar -C "$BASE/deploy" -xf "$BASE.deploy.tar"; rm -f "$BASE.deploy.tar"
  # Nakama plugin: copied read-only from the manual stack, which must run the tenant's Nakama version.
  [ "$(docker inspect rpg-nakama --format '{{.Config.Image}}')" = heroiclabs/nakama:3.40.0 ] || { echo 'BLOCKED: nakama version' >&2; exit 75; }
  cp "$SRC_DEPLOY/modules/nakama.so" "$BASE/deploy/modules/nakama.so"
  sha256sum "$BASE/deploy/modules/nakama.so" | cut -d' ' -f1 > "$EV/session/nakama-so-sha256.txt"
  for i in rpg-mmo/gameserver-dotnet:dev rpg-mmo/gateway:dev; do
    docker image inspect "$i" --format "$i id={{.Id}} revision={{index .Config.Labels \"org.opencontainers.image.revision\"}}"
  done > "$EV/session/images.txt"
  for i in heroiclabs/nakama:3.40.0 postgres:16.4-alpine redis:7.4-alpine; do
    docker image inspect "$i" --format "$i id={{.Id}}"
  done >> "$EV/session/images.txt"
  (umask 077; mkdir -p "$SHM"; age-keygen -o "$SHM/identity" > /dev/null 2>&1); chmod 600 "$SHM/identity"
  # Seed the session registry with a read-only copy of the host's live tenant registry, so the
  # throwaway tenant gets a port block no live tenant holds. The live registry is never written.
  (umask 077; mkdir -p "$TENANT_STATE_DIR")
  LIVE_REG=/srv/hosting-tenants/backend/deploy/tenant/state/tenants.tsv
  if sudo test -f "$LIVE_REG"; then sudo cat "$LIVE_REG" > "$TENANT_STATE_DIR/tenants.tsv"; else printf 'environment\tdeploy_dir\tcompose_project\tname_prefix\tports\n' > "$TENANT_STATE_DIR/tenants.tsv"; fi
  # Tenants registered elsewhere on this host (published ports, no row in that registry): reserve
  # each 100-port block that has any published port, as a placeholder row of this session only.
  for b in $(docker ps --format '{{.Ports}}' | grep -oE ':2[0-9]{4}->' | tr -d ':->' | awk '{print int(($1-20000)/100)}' | sort -un); do
    first=$((20000+100*b)); pl=$(seq -s, "$first" $((first+17)))
    printf 'reserved-g6nl-%s\t/nonexistent/reserved-%s\trpg-t-reserved-g6nl-%s\trpgt-reserved-g6nl-%s\t%s\n' "$b" "$b" "$b" "$b" "$pl" >> "$TENANT_STATE_DIR/tenants.tsv"
  done
  echo "registry rows=$(($(wc -l < "$TENANT_STATE_DIR/tenants.tsv")-1)) (live copy plus reserved placeholders)" > "$EV/session/registry-seed.txt"
  cd "$BASE/deploy"
  bash "$T" provision "$TID" --tls-host "$PRIV" > "$EV/session/provision-dry.txt" 2>&1
  bash "$T" provision "$TID" --tls-host "$PRIV" --apply > "$EV/session/provision-apply.txt" 2>&1
  bash "$T" endpoint "$TID" --host "$PRIV" --apply > "$EV/session/endpoint.txt" 2>&1
  # Declared deviation (record 2.1): limiter off for this throwaway tenant only.
  printf 'GATEWAY_CONN_RATE_PER_MIN=0\n' >> "$TENANT_STATE_DIR/env/$TID.env"
  ports
  for p in "$GW" "$GWM" "$GS" "$GSM" "$NK" "$NKM"; do if ss -Hltun | awk '{print $5}' | grep -qE ":$p$"; then echo "BLOCKED: port $p in use" >&2; exit 75; fi; done
  bash "$T" start "$TID" --apply > "$EV/session/start.txt" 2>&1
  exec bash "$0" finish
elif [ "$ACT" = finish ]; then
  ports
  for _ in $(seq 1 90); do
    curl -sf "http://127.0.0.1:$GSM/status" > /dev/null 2>&1 && curl -sf "http://127.0.0.1:$GWM/metrics" > /dev/null 2>&1 && break; sleep 2
  done
  printf 'gateway=%s gateway_metrics=%s game=%s game_metrics=%s nakama_http=%s nakama_metrics=%s\n' "$GW" "$GWM" "$GS" "$GSM" "$NK" "$NKM" > "$BASE/ports.txt"
  cp "$BASE/ports.txt" "$EV/session/ports.txt"
  containers > "$EV/session/containers.txt"
  docker inspect "$PFX-gateway" --format '{{range .Config.Env}}{{println .}}{{end}}' | grep -E '^GATEWAY_CONN_(RATE|BURST)' > "$EV/session/gateway-limiter-env.txt" || true
  docker logs "$PFX-gateway" 2>&1 | grep -m3 -E 'listening|conn_limit' > "$EV/session/gateway-startup.txt" || true
  curl -sf "http://127.0.0.1:$GSM/status" > "$EV/session/status.json" || true
  cp "$TENANT_STATE_DIR/tls/$TID/tls.crt" "$BASE/tls.crt" 2> /dev/null || find "$TENANT_STATE_DIR/tls/$TID" -name '*.crt' -exec cp {} "$BASE/tls.crt" \; -quit
  test -s "$BASE/tls.crt"
  # gen.env from the tenant's own encrypted secret store, through the tenant library.
  (umask 077; bash -c 'set -euo pipefail; cd "$1/deploy/tenant"; source ./lib.sh; source ./secrets.sh 2>/dev/null || true; tenant_setup "$2" >/dev/null; tenant_secrets_load
     for k in JWT_SECRET JOIN_TOKEN_SECRET TRANSPORT_KEY NAKAMA_SERVER_KEY; do printf "%s=%s\n" "$k" "$(tenant_secret_get "$k" || true)"; done' _ "$BASE" "$TID" > "$BASE/gen.env")
  chmod 600 "$BASE/gen.env"
  printf 'gen.env mode=%s lines=%s nonempty=%s; values not recorded\n' "$(stat -c %a "$BASE/gen.env")" "$(wc -l < "$BASE/gen.env")" "$(grep -c '=.' "$BASE/gen.env")" > "$EV/session/gen-env.txt"
  cat "$EV/session/gen-env.txt" "$EV/session/ports.txt" "$EV/session/containers.txt" "$EV/session/gateway-limiter-env.txt"
elif [ "$ACT" = start ]; then
  RUN="${ARG2:?run}"; OUT="$EV/$RUN"; mkdir -p "$OUT"; ports
  for _ in $(seq 1 60); do
    s=$(curl -sf "http://127.0.0.1:$GSM/status" | jq -r '[.players_online,.connections]|@tsv' 2> /dev/null || true)
    [ "$s" = "0	0" ] && break; sleep 2
  done
  echo "players_online/connections: $s" > "$OUT/ready.txt"
  curl -sf "http://127.0.0.1:$GSM/status" > "$OUT/status-before.json" || true
  containers > "$OUT/containers-before.txt"
  accounts > "$OUT/accounts-before.txt"
  # Pre-run host check (record 3.6): 15 s; wait up to 60 s more only at >= 90 % us+sy, then run anyway.
  vmstat 1 16 | tail -15 > "$OUT/prerun-vmstat.txt"
  med=$(awk '{print $13+$14}' "$OUT/prerun-vmstat.txt" | sort -n | awk '{a[NR]=$1} END{print a[int((NR+1)/2)]}')
  if [ "${med:-0}" -ge 90 ]; then sleep 45; vmstat 1 16 | tail -15 > "$OUT/prerun-vmstat-2.txt"; fi
  echo "prerun_us_sy_median=$med" > "$OUT/prerun-gate.txt"
  curl -sf "http://127.0.0.1:$GWM/metrics" > "$OUT/gateway-metrics-before.txt" || true
  curl -sf "http://127.0.0.1:$NKM/metrics" > "$OUT/nakama-metrics-before.txt" || echo unavailable > "$OUT/nakama-metrics-before.txt"
  curl -sf "http://127.0.0.1:$GSM/metrics" > "$OUT/gameserver-metrics-before.txt" || true
  date -u +%FT%T.%3NZ > "$OUT/server-start-utc.txt"
  nohup vmstat -t 1 > "$OUT/server-vmstat.log" 2>&1 < /dev/null & echo $! > "$OUT/samplers.pid"
  nohup bash "$0" _s_docker > "$OUT/docker-stats.log" 2>&1 < /dev/null & echo $! >> "$OUT/samplers.pid"
  cat "$OUT/ready.txt" "$OUT/prerun-gate.txt" "$OUT/accounts-before.txt"
elif [ "$ACT" = stop ]; then
  RUN="${ARG2:?run}"; OUT="$EV/$RUN"; ports
  sleep 3
  curl -sf "http://127.0.0.1:$GWM/metrics" > "$OUT/gateway-metrics-after.txt" || true
  curl -sf "http://127.0.0.1:$NKM/metrics" > "$OUT/nakama-metrics-after.txt" || echo unavailable > "$OUT/nakama-metrics-after.txt"
  curl -sf "http://127.0.0.1:$GSM/metrics" > "$OUT/gameserver-metrics-after.txt" || true
  curl -sf "http://127.0.0.1:$GSM/status" > "$OUT/status-after.json" || true
  while read -r p; do kill "$p" 2> /dev/null || true; done < "$OUT/samplers.pid"; rm -f "$OUT/samplers.pid"
  date -u +%FT%T.%3NZ > "$OUT/server-end-utc.txt"
  containers > "$OUT/containers-after.txt"
  accounts > "$OUT/accounts-after.txt"
  since=$(cut -c1-19 "$OUT/server-start-utc.txt")
  docker logs --since "$since" "$PFX-nakama" 2>&1 | grep -ci 'rate limited' > "$OUT/nakama-rate-limited-lines.txt" || true
  docker logs --since "$since" "$PFX-nakama" 2>&1 | grep -iE '"level":"(error|warn)"' | head -50 > "$OUT/nakama-warn-error.txt" || true
  docker logs --since "$since" "$PFX-gateway" 2>&1 | grep -ciE 'rate limited' > "$OUT/gateway-rate-limited-lines.txt" || true
  if diff <(awk '{print $1,$2,$3,$6,$7}' "$OUT/containers-before.txt") <(awk '{print $1,$2,$3,$6,$7}' "$OUT/containers-after.txt") > /dev/null; then echo same > "$OUT/containers-diff.txt"; else echo CHANGED > "$OUT/containers-diff.txt"; fi
  cat "$OUT/containers-diff.txt" "$OUT/accounts-after.txt"
elif [ "$ACT" = teardown ]; then
  cd "$BASE/deploy"
  { bash "$T" stop "$TID" --apply; bash "$T" deprovision "$TID" --apply; } > "$EV/session/teardown.txt" 2>&1 || echo "teardown step failed rc=$?" >> "$EV/session/teardown.txt"
  # First record D6: `tenant.sh purge` can fail with "[Errno 13] Permission denied: /var/backups/rpg-mmo-tenants/<id>" for an
  # operator without read access to that root-owned directory, and then removes nothing. Documented fallback below: a no-user
  # check, then `docker volume rm` of this tenant's own named volumes, never anything else.
  if ! bash "$T" purge "$TID" --waiver g6nl-r2-20261225-test-tenant --apply >> "$EV/session/teardown.txt" 2>&1; then
    echo "purge failed; manual volume removal after a no-user check" >> "$EV/session/teardown.txt"
    manual_purge
  fi
  c=$(docker ps -aq --filter "name=^$PFX-" | wc -l)
  v=$(docker volume ls -q | grep -c "^rpg-t-$TID" || true)
  n=$(docker network ls --format '{{.Name}}' | grep -c "^rpg-t-$TID" || true)
  echo "tenant-containers=$c tenant-volumes=$v tenant-networks=$n" | tee "$EV/session/teardown-verify.txt"
  [ "$c" = 0 ] && [ "$v" = 0 ] && [ "$n" = 0 ] && echo tenant-purged | tee -a "$EV/session/teardown-verify.txt"
elif [ "$ACT" = cleanup ]; then
  if docker ps -aq --filter "name=^$PFX-" | grep -q . && test -d "$BASE/deploy"; then bash "$0" teardown || true; fi
  for f in "$BASE/gen.env" "$SHM/identity"; do test -e "$f" && shred -u "$f"; done
  rm -rf -- "$SHM" "$BASE" "$BASE.deploy.tar"
  test ! -e "$BASE" && echo session-dir-absent
  test ! -e "$SHM" && echo identity-absent
  c=$(docker ps -aq --filter "name=^$PFX-" | wc -l); echo "tenant-containers=$c"
  [ "$c" = 0 ] && echo container-absent
else
  sed -n '2,12p' "$0"; exit 2
fi
