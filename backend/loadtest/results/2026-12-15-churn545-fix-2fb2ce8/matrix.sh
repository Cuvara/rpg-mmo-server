#!/usr/bin/env bash
# #545 fix measurement: the six timed cells back to back (C0 r1, C1 r1, C2 r1, C0 r2, C1 r2, C2 r2).
set -u
set -a; . "$HOME/.churn545/hosts.env"; set +a
export LOCAL=C:/Workspaces/UnityIndie/test-measure-churn545-fix-churn545-measure/backend/loadtest/results/2026-12-15-churn545-fix-2fb2ce8
W="$HOME/.churn545/w"
CH="-churn-interval 3s -churn-hold 30s -churn-offline 5s"
for rep in 1 2; do
  for cell in c0 c1 c2; do
    case $cell in
      c0) FLAGS="-teardown abrupt" ;;
      c1) FLAGS="-teardown graceful -churn-mode graceful $CH" ;;
      c2) FLAGS="-teardown abrupt -churn-mode abrupt $CH" ;;
    esac
    R="churn545-$cell-r$rep-$(date -u +%Y%m%dT%H%M%SZ)"
    bash "$W/driver.sh" "$R" $FLAGS > "$LOCAL/.$R.driver.log" 2>&1
    echo "DRIVER $R exit=$?"
    bash "$W/post.sh" "$LOCAL/$R" "$HOME/.churn545/persistcheck.exe" > /dev/null 2>&1
    echo "CELL $R $(grep -h '^persistcheck ' "$LOCAL/$R/summary.txt" | sed 's/JSON=[^ ]*//') $(grep -h 'burst_window' "$LOCAL/$R/pg-peak.txt" | sed 's/.*peak gs_total/peak/') $(grep -hE '^(raw_53300_lines|save_retry_lines|save_final_failure_lines)' "$LOCAL/$R/log-counts.txt" | tr '\n' ' ') $(grep -h '^churn ' "$LOCAL/$R/summary.txt")"
  done
done
echo MATRIX-DONE
