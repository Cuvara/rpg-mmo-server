#!/usr/bin/env bash
# Alloc G6 after E4: per-run figures from the stored files. Usage: bash summarize.sh [run dir...]
# - gate: result="ok" auth bucket deltas from gateway-metrics-{before,after}.txt; share in le="0.1" (exact)
# - server: loadtest's bucket-delta quantiles (server.gateway_lifecycle) and the Prometheus cross-check
# - client: session_lifecycle initial and rejoin arms (count p50/p95/p99/max ms) and failures
# Extended alloc-g6 reading includes all coordination counters and aggregates
# the supplementary replica's raw buckets. Python is the complete reading for
# this evidence set; the PR #606 directory retains its original jq reader.
if command -v python3 >/dev/null 2>&1; then
  exec python3 "$(dirname "$0")/summarize.py" "$@"
fi
echo "python3 is required for the complete alloc-g6 summary" >&2
exit 2
