#!/usr/bin/env bash
# Runs one arm: server restart, generator under nohup, wait for DONE, collect server side.
set -u
ARM="$1"; TRACE="$2"; DUR="$3"
K="-i $HOME/.ssh/oracle_a1 -o ServerAliveInterval=30"
SRV=ubuntu@16.178.84.194; GEN=ubuntu@16.179.67.152
R="soak-i3-${ARM}-$(date -u +%Y%m%dT%H%M%SZ)"; echo "RUN $R $(date -u +%FT%TZ)"
ssh $K $SRV "soak-i3/server-arm.sh start $R $TRACE" > /tmp/soakcloud/$R.start.json
grep -o '"players_online":[0-9]*,"connections":[0-9]*' /tmp/soakcloud/$R.start.json
ssh $K $GEN "nohup ./gen-arm.sh $R $DUR > /dev/null 2>&1 < /dev/null &"
until ssh $K $GEN "test -f soak-i3/$R/DONE" 2>/dev/null; do sleep 30; done
ssh $K $SRV "soak-i3/server-arm.sh stop $R" > /tmp/soakcloud/$R.stop.txt 2>&1
ssh $K $GEN "cat soak-i3/$R/loadtest-exit.txt; grep -A3 '^players' soak-i3/$R/loadtest-stdout.txt | head -4"
echo "END $R $(date -u +%FT%TZ)"
