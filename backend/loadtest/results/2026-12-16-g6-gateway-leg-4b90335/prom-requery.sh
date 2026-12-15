#!/usr/bin/env bash
# Re-evaluate the Prometheus cross-check after the session with a window that opens one scrape interval
# (plus margin) BEFORE the generator start: [start - 30 s, end + 30 s], evaluated at end + 30 s.
# The in-cell query (prometheus-quantiles.txt) opened the window at the generator start, so in the ramp
# cells the first in-window scrape often already held the post-ramp counter and increase() read 0.
# Run on the VM: prom-requery.sh <generator start ISO> <generator end ISO>
set -euo pipefail
P=http://127.0.0.1:9090
s=$(date -u -d "$1" +%s); e=$(date -u -d "$2" +%s); w=$(( e - s + 60 )); t=$(( e + 30 ))
q() { curl -s --max-time 10 "$P/api/v1/query" --data-urlencode "query=$1" --data-urlencode "time=$t" | jq -r '.data.result[0].value[1] // "none"'; }
echo "window_s=$w eval_unix=$t (generator start - 30 s to end + 30 s)"
for h in gateway_auth_duration_seconds gateway_session_setup_duration_seconds; do
  for p in 0.5 0.95 0.99; do echo "$h q=$p $(q "histogram_quantile($p, sum by (le) (increase(${h}_bucket{result=\"ok\"}[${w}s])))")"; done
  echo "$h ok_count_increase $(q "sum(increase(${h}_count{result=\"ok\"}[${w}s]))")"
  echo "$h ok_le_0.1_increase $(q "sum(increase(${h}_bucket{result=\"ok\",le=\"0.1\"}[${w}s]))")"
  echo "$h non_ok_count_increase $(q "sum(increase(${h}_count{result!=\"ok\"}[${w}s]))")"
done
echo "gateway_rate_limited_total increase $(q "sum(increase(gateway_rate_limited_total[${w}s]))")"
