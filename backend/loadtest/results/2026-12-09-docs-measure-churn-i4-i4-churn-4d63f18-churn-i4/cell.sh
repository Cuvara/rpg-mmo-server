#!/usr/bin/env bash
# churn-i4 cell driver (runs ON the VM). One cell per call.
# Env in: CELL RUNID DUR NETEM EXTRA LOAD PROBE PROBE_DELAY SETTLE RESTART
# Secrets: ~/churn-i4/gen.env (0600), passed to the container by --env-file; never printed.
set -uo pipefail
B=$HOME/churn-i4
D=$HOME/rpg-mmo-server/backend/deploy
RUN=$B/runs/$RUNID
C=ci4-$RUNID
NET_EDGE=rpg-mmo-meta_gameserver-edge
NET_DEF=rpg-mmo-meta_default
LOAD=${LOAD:-1}; PROBE=${PROBE:-0}; PROBE_DELAY=${PROBE_DELAY:-60}
SETTLE=${SETTLE:-90}; RESTART=${RESTART:-1}; NETEM=${NETEM:-}; EXTRA=${EXTRA:-}
mkdir -p "$RUN"
log() { echo "[$(date -u +%FT%TZ)] $*" | tee -a "$RUN/driver.log"; }
PIDS=()
cleanup() {
	for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null; done
	if docker inspect "$C" >/dev/null 2>&1; then
		[ -n "$NETEM" ] && sudo "$B/netem-guard.sh" clear --container "$C" >>"$RUN/netem-clear.txt" 2>&1
		docker rm -f "$C" >/dev/null 2>&1
	fi
	sudo chown -R "$(id -u):$(id -g)" "$RUN" 2>/dev/null
}
trap cleanup EXIT

snap() { # $1 = before|after
	curl -s -m 5 localhost:9101/status >"$RUN/status-$1.json"
	curl -s -m 5 localhost:9101/metrics >"$RUN/gs-metrics-$1.txt"
	curl -s -m 5 localhost:9102/metrics >"$RUN/gw-metrics-$1.txt"
	docker exec rpg-redis redis-cli --scan --pattern 'session:*' 2>/dev/null | wc -l >"$RUN/redis-sessions-$1.txt"
	docker inspect -f '{{.Id}} restarts={{.RestartCount}} started={{.State.StartedAt}}' rpg-gameserver >"$RUN/gs-inspect-$1.txt"
	docker ps --format '{{.Names}}\t{{.Status}}' >"$RUN/docker-ps-$1.txt"
}
status_field() { curl -s -m 5 localhost:9101/status | jq -r ".$1"; }

log "cell=$CELL run=$RUNID dur=$DUR load=$LOAD probe=$PROBE netem='$NETEM' extra='$EXTRA'"
if [ "$RESTART" = 1 ]; then
	log "restart rpg-gameserver"
	docker restart rpg-gameserver >/dev/null
	ok=0
	for i in $(seq 1 60); do
		sleep 3
		if (cd "$D" && ./stack.sh health >/dev/null 2>&1) && [ "$(status_field players_online)" = 0 ] && [ "$(status_field connections)" = 0 ]; then ok=1; break; fi
	done
	[ "$ok" = 1 ] || { log "PREFLIGHT FAIL: server not healthy/idle after restart"; exit 3; }
	sleep 20   # enemy spawn settles
fi
(cd "$D" && ./stack.sh health) >"$RUN/preflight-health.txt" 2>&1 || { log "PREFLIGHT FAIL: stack health"; exit 3; }
po=$(status_field players_online); co=$(status_field connections)
[ "$po" = 0 ] && [ "$co" = 0 ] || { log "PREFLIGHT FAIL: players_online=$po connections=$co"; exit 3; }
BASE=$(status_field enemies_alive)
log "preflight ok; enemies_alive=$BASE"
snap before

vmstat -t 1 >"$RUN/vmstat.log" 2>&1 & PIDS+=($!)
( while true; do date -u +%FT%TZ; docker stats --no-stream --format '{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.NetIO}}' 2>/dev/null; sleep 5; done ) >"$RUN/docker-stats.log" & PIDS+=($!)
GSID=$(docker inspect -f '{{.Id}}' rpg-gameserver)
CG=$(ls -d /sys/fs/cgroup/system.slice/docker-"$GSID".scope 2>/dev/null)
( while true; do echo "$(date -u +%FT%TZ) $(tr '\n' ' ' <"$CG/cpu.stat")"; sleep 5; done ) >"$RUN/gs-cpu-stat.log" 2>&1 & PIDS+=($!)

docker run -d --rm --name "$C" --label churn-i4=1 --network "$NET_EDGE" --env-file "$B/gen.env" \
	-v "$B:/opt/ci4:ro" -v "$RUN:/out" -v "$D/tls/certs/tls.crt:/certs/tls.crt:ro" \
	--entrypoint sleep redis:7.4-alpine 7200 >/dev/null || { log "container start failed"; exit 4; }
docker network connect "$NET_DEF" "$C"
if [ -n "$NETEM" ]; then
	# shellcheck disable=SC2086
	sudo "$B/netem-guard.sh" apply --container "$C" $NETEM --udp-port 9000 --duration $((DUR + 400)) --detach >"$RUN/netem-apply.txt" 2>&1 || { log "netem apply failed"; exit 5; }
	sudo "$B/netem-guard.sh" status --container "$C" >"$RUN/netem-status-start.txt" 2>&1
	log "netem applied: $NETEM"
fi

LT_COMMON="-join direct -sealed -encoding proto -movement cluster -players 25 -ramp 2 -tick-rate 15 -warmup 30s \
 -baseline-entities ${BASELINE_ENTITIES:-300} -gameserver-addr rpg-gameserver:9000 -server-id gs-dotnet-map_01 \
 -gameserver-metrics http://rpg-gameserver:9101/metrics -gateway-metrics http://rpg-gateway:9102/metrics \
 -duration ${DUR}s -json /out/result.json -label $RUNID"
echo "loadtest $LT_COMMON $EXTRA" >"$RUN/command-loadtest.txt"
FP_ARGS="-gateway-addr rpg-gateway:8000 -gateway-tls -gateway-ca /certs/tls.crt -gateway-server-name gateway \
 -gameserver-addr rpg-gameserver:9000 -server-id gs-dotnet-map_01 -join direct -sealed \
 -gameserver-metrics http://rpg-gameserver:9101/metrics -gateway-metrics http://rpg-gateway:9102/metrics \
 -gameserver-status http://rpg-gameserver:9101/status -allow-overruns 0 -strict -run-id $RUNID -json /out/faultprobe.json"
LTP=""
if [ "$LOAD" = 1 ]; then
	log "loadtest start"
	# shellcheck disable=SC2086
	docker exec "$C" /opt/ci4/loadtest $LT_COMMON $EXTRA >"$RUN/loadtest-stdout.txt" 2>"$RUN/loadtest-stderr.txt" &
	LTP=$!
fi
if [ "$PROBE" = 1 ]; then
	[ "$LOAD" = 1 ] && sleep "$PROBE_DELAY"
	echo "faultprobe $FP_ARGS" >"$RUN/command-faultprobe.txt"
	log "faultprobe start"
	snap probe-before
	# shellcheck disable=SC2086
	docker exec "$C" /opt/ci4/faultprobe $FP_ARGS >"$RUN/faultprobe-stdout.txt" 2>"$RUN/faultprobe-stderr.txt"
	log "faultprobe exit=$?"
	snap probe-after
fi
if [ -n "$LTP" ]; then wait "$LTP"; log "loadtest exit=$?"; fi
if [ -n "$NETEM" ]; then
	sudo "$B/netem-guard.sh" status --container "$C" >"$RUN/netem-status-end.txt" 2>&1
	sudo "$B/netem-guard.sh" clear --container "$C" >"$RUN/netem-clear.txt" 2>&1
	sudo "$B/netem-guard.sh" status --container "$C" >"$RUN/netem-status-after-clear.txt" 2>&1
fi
docker rm -f "$C" >/dev/null 2>&1
log "settle ${SETTLE}s"
( for i in $(seq 0 10 "$SETTLE"); do echo "$(date -u +%FT%TZ) $(curl -s -m 5 localhost:9101/status | jq -c '{players_online,connections,entities,enemies_alive}') $(curl -s -m 5 localhost:9101/metrics | grep -E '^gameserver_kcp_sessions ' )"; sleep 10; done ) >"$RUN/settle.log"
snap after
log "cell done"
