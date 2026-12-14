#!/usr/bin/env bash
# Graceful churn re-run after #544 (copied from the churn-546 script): one cell from the operator's workstation.
# Usage: SRV_HOST=... GEN_HOST=... SRV_PRIV=... driver.sh <run_id> [churn flags...]
# The metrics tunnel must be up (checked). No address is written into a result file.
set -u
RUN_ID="$1"; shift
K="-i $HOME/.ssh/oracle_a1 -o ServerAliveInterval=30 -o ConnectTimeout=20"
SRV=ubuntu@${SRV_HOST:?set SRV_HOST}; GEN=ubuntu@${GEN_HOST:?set GEN_HOST}
echo "RUN $RUN_ID $* $(date -u +%FT%TZ)"
ssh $K "$GEN" 'curl -sf --max-time 5 http://127.0.0.1:9101/healthz > /dev/null' \
  || { echo "ABORT $RUN_ID: metrics tunnel down"; exit 3; }
ssh $K "$SRV" "churn544/server-arm.sh start $RUN_ID" || { echo "ABORT $RUN_ID: server not ready"; exit 4; }
ssh $K "$GEN" "nohup ./gen-arm.sh $RUN_ID ${SRV_PRIV:?set SRV_PRIV} $* > /dev/null 2>&1 < /dev/null &"
until ssh $K "$GEN" "test -f churn544/$RUN_ID/DONE" 2>/dev/null; do sleep 15; done
ssh $K "$SRV" "churn544/server-arm.sh stop $RUN_ID"
ssh $K "$GEN" "cat churn544/$RUN_ID/loadtest-exit.txt; grep -E 'CHURN|DEGRADED|INVALID' churn544/$RUN_ID/loadtest-stdout.txt | tail -5"
echo "END $RUN_ID $(date -u +%FT%TZ)"
