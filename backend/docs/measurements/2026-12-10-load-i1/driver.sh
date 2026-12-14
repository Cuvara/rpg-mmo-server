#!/usr/bin/env bash
# Load run I1: runs one run from the operator's workstation.
# Usage: driver.sh <run_id> <players>      (players 0 = control arm, 60 s window)
#
# Order per run (record 3.6): recreate the game server (server-arm.sh start, which waits for
# /healthz, players_online 0, connections 0 and an advancing tick), a fixed 20 s settle, the
# generator side under nohup, wait for DONE, then server-arm.sh stop.
# The metrics tunnel must be up before a run (see gen-arm.sh): this script checks it.
set -u
RUN_ID="$1"; N="$2"
K="-i $HOME/.ssh/oracle_a1 -o ServerAliveInterval=30 -o ConnectTimeout=20"
SRV=ubuntu@16.178.84.194; GEN=ubuntu@${GEN_HOST:?set GEN_HOST to the generator public IP}
echo "RUN $RUN_ID players=$N $(date -u +%FT%TZ)"
ssh $K $GEN 'curl -sf --max-time 3 http://127.0.0.1:9101/healthz > /dev/null' \
  || { echo "ABORT $RUN_ID: metrics tunnel down"; exit 3; }
ssh $K $SRV "load-i1/server-arm.sh start $RUN_ID" || { echo "ABORT $RUN_ID: server not ready"; exit 4; }
sleep 20
if [ "$N" = 0 ]; then
  ssh $K $GEN "nohup ./gen-arm.sh $RUN_ID 0 60 > /dev/null 2>&1 < /dev/null &"
else
  ssh $K $GEN "nohup ./gen-arm.sh $RUN_ID $N > /dev/null 2>&1 < /dev/null &"
fi
until ssh $K $GEN "test -f load-i1/$RUN_ID/DONE" 2>/dev/null; do sleep 10; done
ssh $K $SRV "load-i1/server-arm.sh stop $RUN_ID"
ssh $K $GEN "cat load-i1/$RUN_ID/loadtest-exit.txt; grep -A2 '^players' load-i1/$RUN_ID/loadtest-stdout.txt 2>/dev/null | tail -1"
echo "END $RUN_ID $(date -u +%FT%TZ)"
