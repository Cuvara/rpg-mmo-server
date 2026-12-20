#!/usr/bin/env bash
# Alloc G6 after E4: one cell from the operator's workstation.
# Usage: SRV_HOST=... GEN_HOST=... SSH_KEY=... LOCAL=<local results dir> driver.sh <run_id> <loadtest flags...>
#        IDLE_S=120 driver.sh <run_id>      (idle cell: server samplers only, no generator)
# Records runner state, checks both metrics tunnels, runs the server and generator arms, pulls both run
# directories into LOCAL/<run_id>, masks every address and summarises docker stats. No address in a result.
set -u
RUN_ID="$1"; shift
K="-i ${SSH_KEY:?set SSH_KEY} -o BatchMode=yes -o ServerAliveInterval=30 -o ConnectTimeout=20"
SRV=ubuntu@${SRV_HOST:?set SRV_HOST}; GEN=ubuntu@${GEN_HOST:?set GEN_HOST}
D="${LOCAL:?set LOCAL}/$RUN_ID"; mkdir -p "$D"
W="$(cd "$(dirname "$0")" && pwd)"
runners() { gh api orgs/Cuvara/actions/runners --jq '.runners[]|"\(.name) status=\(.status) busy=\(.busy)"'; }
echo "RUN $RUN_ID $* $(date -u +%FT%TZ)"
{ date -u +%FT%TZ; runners; } > "$D/runners-before.txt"
if [ -z "${IDLE_S:-}" ]; then
  ssh $K "$GEN" 'curl -sf --max-time 5 http://localhost:9101/healthz > /dev/null && curl -sf --max-time 5 http://localhost:9102/healthz > /dev/null' \
    || { echo "ABORT $RUN_ID: metrics tunnel down"; exit 3; }
fi
ssh $K "$SRV" "alloc-g6/server-arm.sh start $RUN_ID" || { echo "ABORT $RUN_ID: server not ready"; exit 4; }
if [ -n "${IDLE_S:-}" ]; then
  GS=$(date -u +%FT%T.%3NZ); sleep "$IDLE_S"; GE=$(date -u +%FT%T.%3NZ)
  printf '%s\n' "$GS" > "$D/idle-start-utc.txt"; printf '%s\n' "$GE" > "$D/idle-end-utc.txt"
else
  sleep 20   # docker stats and /status run 20 s before the generator starts
  ssh $K "$GEN" "GW_ADDR=$SRV_HOST nohup alloc-g6/gen-arm.sh $RUN_ID $* > /dev/null 2>&1 < /dev/null &"
  until ssh $K "$GEN" "test -f alloc-g6/$RUN_ID/DONE" 2>/dev/null; do sleep 10; done
  GS=$(ssh $K "$GEN" "cat alloc-g6/$RUN_ID/generator-start-utc.txt"); GE=$(ssh $K "$GEN" "cat alloc-g6/$RUN_ID/generator-end-utc.txt")
fi
ssh $K "$SRV" "alloc-g6/server-arm.sh stop $RUN_ID $GS $GE"
{ date -u +%FT%TZ; runners; } > "$D/runners-after.txt"
gh run list --repo Cuvara/rpg-mmo-server --limit 10 --json workflowName,status,conclusion,createdAt,updatedAt,headBranch \
  --jq '.[]|[.createdAt,.updatedAt,.workflowName,.status,.conclusion,.headBranch]|@tsv' > "$D/rpg-mmo-server-runs-after.txt"
scp -q $K -r "$SRV:alloc-g6/$RUN_ID/." "$D/"
[ -z "${IDLE_S:-}" ] && scp -q $K -r "$GEN:alloc-g6/$RUN_ID/." "$D/"
# Mask every address in the pulled files (the arms already mask; this is the backstop).
find "$D" -type f -exec sed -i -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/<addr>/g' {} +
bash "$W/stats-summary.sh" "$D/docker-stats.log" > "$D/docker-stats-summary.tsv"
bash "$W/stats-summary.sh" "$D/docker-stats.log" "$GS" "$GE" > "$D/docker-stats-summary-window.tsv"
[ -f "$D/loadtest-exit.txt" ] && { echo "exit=$(cat "$D/loadtest-exit.txt")"; grep -E 'verdict|DEGRADED|INVALID' "$D/loadtest-stdout.txt" | tail -3; }
echo "END $RUN_ID $(date -u +%FT%TZ)"
