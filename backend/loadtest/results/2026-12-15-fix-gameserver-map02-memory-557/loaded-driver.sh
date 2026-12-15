#!/usr/bin/env bash
# loaded arm driver: <run id> <image> <metrics port base> <game port base>
set -u
R=results/2026-12-15-fix-gameserver-map02-memory-557
RUN=$1; IMG=$2; PB=$3; GB=$4
EXTRA_ENV=GAMESERVER_KCP_MAX_SESSIONS_PER_IP=64 IMAGE=$IMG INTERVAL=15 PORT_BASE=$PB GAME_PORT_BASE=$GB bash scripts/idle-memory.sh $RUN 9 $R map_01 map_02 > /tmp/$RUN.sampler.log 2>&1 &
sp=$!
sleep 60
i=0
for map in map_01 map_02; do
  /tmp/m557-loadtest.exe -join direct -gameserver-addr 127.0.0.1:$((GB+i)) -server-id gs-$map \
    -join-token-secret idle-memory-not-a-secret -jwt-secret x -map-id $map -players 25 -movement cluster \
    -baseline-entities 400 -gateway-metrics '' -gameserver-metrics http://127.0.0.1:$((PB+i))/metrics \
    -duration 5m -label $RUN-$map -json $R/$RUN/loadtest-$map.json > $R/$RUN/loadtest-$map.log 2>&1 &
  i=$((i+1))
done
wait $sp
wait
