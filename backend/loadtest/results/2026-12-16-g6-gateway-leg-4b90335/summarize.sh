#!/usr/bin/env bash
# G6 gateway leg: per-run figures from the stored files. Usage: bash summarize.sh [run dir...]
# - gate: result="ok" auth bucket deltas from gateway-metrics-{before,after}.txt; share in le="0.1" (exact)
# - server: loadtest's bucket-delta quantiles (server.gateway_lifecycle) and the Prometheus cross-check
# - client: session_lifecycle initial and rejoin arms (count p50/p95/p99/max ms) and failures
cd "$(dirname "$0")"
dirs=("$@"); [ ${#dirs[@]} -eq 0 ] && dirs=(g6-*/)
delta() { # $1 metric, $2 dir -> "le=count ..." deltas for result="ok", plus every non-ok label total
  awk -v m="$1" '
    FNR == 1 { f++ }
    $1 ~ "^"m"_bucket\\{" && $1 ~ /result="ok"/ { match($1, /le="[^"]+"/); le = substr($1, RSTART + 4, RLENGTH - 5); v[le] += (f == 1 ? -$2 : $2); if (!(le in o)) { o[le] = ++n; k[n] = le } }
    $1 ~ "^"m"_count\\{" && $1 !~ /result="ok"/ && $2 != 0 { match($1, /result="[^"]+"/); r = substr($1, RSTART + 8, RLENGTH - 9); nk[r] += (f == 1 ? -$2 : $2) }
    END { tot = v["+Inf"]; in100 = v["0.1"]; printf "ok_total=%d le_0.1=%d share_le_0.1=%s", tot, in100, (tot > 0 ? sprintf("%.4f", in100 / tot) : "n/a")
          printf " buckets="; for (i = 1; i <= n; i++) printf "%s%s:%d", (i > 1 ? "," : ""), k[i], v[k[i]]
          s = ""; for (r in nk) if (nk[r] != 0) s = s r ":" nk[r] " "; printf " non_ok=[%s]\n", s }' "$2/gateway-metrics-before.txt" "$2/gateway-metrics-after.txt"
}
for d in "${dirs[@]}"; do
  d=${d%/}; [ -f "$d/result.json" ] || { echo "== $d (no result.json)"; continue; }
  echo "== $d"
  echo "gate auth $(delta gateway_auth_duration_seconds "$d")"
  echo "gate setup $(delta gateway_session_setup_duration_seconds "$d")"
  jq -r '
    def q: "n=\(.count) p50=\(.p50_ms) p95=\(.p95_ms) p99=\(.p99_ms)";
    def c: "n=\(.count) p50=\(.p50_ms|.*100|round/100) p95=\(.p95_ms|.*100|round/100) p99=\(.p99_ms|.*100|round/100) max=\(.max_ms|.*100|round/100)";
    "server auth (loadtest delta) \(.server.gateway_lifecycle.auth | if .available then q else "unavailable: \(.reason)" end)",
    "server setup (loadtest delta) \(.server.gateway_lifecycle.session_setup | if .available then q else "unavailable: \(.reason)" end)",
    "server rate_limited_window=\(.server.gateway_rate_limited_window) auth_fail_window=\(.server.gateway_auth_fail_window) tick_p99_ms=\(.server.tick_p99_sec*1000|.*1000|round/1000)",
    (["initial","rejoin"][] as $a | .client.session_lifecycle[$a] as $l |
      "client \($a) dial[\($l.gateway_dial|c)] auth[\($l.auth|c)] enter[\($l.enter_world|c)] join[\($l.join|c)] in_world[\($l.in_world|c)] total[\($l.login_total|c)] failures=\($l.failures_by_phase // {} | tojson)"),
    "client connected=\(.client.connected // "?") failed=\(.client.failed // "?") failures_by_phase=\(.client.failures_by_phase // {} | tojson)",
    "churn \(if .churn then "drops=\(.churn.drops) rejoins=\(.churn.rejoins_succeeded)/\(.churn.rejoins_attempted) aborted=\(.churn.rejoins_aborted) pass=\(.churn.pass)" else "none" end)",
    "verdict invalid=\(.verdict.invalid) degraded=\(.verdict.degraded) reason=\(.verdict.reason // "")"' "$d/result.json"
  grep -E '^gateway_(auth|session_setup)_duration_seconds q=|ok_count|ok_le|non_ok|rate_limited' "$d/prometheus-quantiles.txt" 2>/dev/null | sed 's/^/prom /'
  [ -f "$d/loadgen-vmstat.log" ] && echo "generator cpu busy median $(awk 'NR > 2 && $1 ~ /^[0-9]+$/ { print 100 - $15 }' "$d/loadgen-vmstat.log" | sort -n | awk '{a[NR] = $1} END {print a[int((NR + 1) / 2)]}')%"
  echo "server host cpu busy median $(awk 'NR > 2 && $1 ~ /^[0-9]+$/ { print 100 - $15 }' "$d/server-vmstat.log" | sort -n | awk '{a[NR] = $1} END {print a[int((NR + 1) / 2)]}')% max $(awk 'NR > 2 && $1 ~ /^[0-9]+$/ { print 100 - $15 }' "$d/server-vmstat.log" | sort -n | tail -1)%"
done
