#!/usr/bin/env bash
# #545 fix measurement (churn545, adapted from the graceful-544 script): one cell from the operator's
# workstation.
# Usage: SRV_HOST=... GEN_HOST=... SRV_PRIV=... LOCAL=<local results dir> driver.sh <run_id> -teardown <mode> [churn flags...]
# Waits until both self-hosted runners report busy=false, checks the metrics tunnel, runs the server and
# generator arms, then pulls both run directories into LOCAL/<run_id>. No address is written into a result.
set -u
RUN_ID="$1"; shift
K="-i ${SSH_KEY:?set SSH_KEY} -o ServerAliveInterval=30 -o ConnectTimeout=20"
SRV=ubuntu@${SRV_HOST:?set SRV_HOST}; GEN=ubuntu@${GEN_HOST:?set GEN_HOST}
D="${LOCAL:?set LOCAL}/$RUN_ID"; mkdir -p "$D"
runners() { gh api orgs/Cuvara/actions/runners --jq '.runners[]|"\(.name) status=\(.status) busy=\(.busy)"'; }
echo "RUN $RUN_ID $* $(date -u +%FT%TZ)"
# Run lead decision 2026-12-15T17:55Z: the parked StudioHub jobs wait on this task's own deploy hold, so the
# runners stay busy=true; their state is recorded per cell, not waited on.
{ date -u +%FT%TZ; runners; } > "$D/runners-before.txt"
ssh $K "$GEN" 'curl -sf --max-time 5 http://127.0.0.1:9101/healthz > /dev/null' \
  || { echo "ABORT $RUN_ID: metrics tunnel down"; exit 3; }
ssh $K "$SRV" "churn545/server-arm.sh start $RUN_ID" || { echo "ABORT $RUN_ID: server not ready"; exit 4; }
ssh $K "$GEN" "GEN_DURATION=${GEN_DURATION:-600s} GEN_PLAYERS=${GEN_PLAYERS:-25} nohup churn545/gen-arm.sh $RUN_ID ${SRV_PRIV:?set SRV_PRIV} $* > /dev/null 2>&1 < /dev/null &"
until ssh $K "$GEN" "test -f churn545/$RUN_ID/DONE" 2>/dev/null; do sleep 15; done
ssh $K "$SRV" "churn545/server-arm.sh stop $RUN_ID"
{ date -u +%FT%TZ; runners; } > "$D/runners-after.txt"
gh run list --repo Cuvara/rpg-mmo-server --limit 15 --json workflowName,status,conclusion,createdAt,updatedAt,headBranch \
  --jq '.[]|[.createdAt,.updatedAt,.workflowName,.status,.conclusion,.headBranch]|@tsv' > "$D/rpg-mmo-server-runs-after.txt"
scp -q $K -r "$SRV:churn545/$RUN_ID/." "$D/"
scp -q $K -r "$GEN:churn545/$RUN_ID/." "$D/"
cat "$D/loadtest-exit.txt"; grep -E 'CHURN|DEGRADED|INVALID|verdict' "$D/loadtest-stdout.txt" | tail -5
echo "END $RUN_ID $(date -u +%FT%TZ)"
