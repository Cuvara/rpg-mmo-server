#!/usr/bin/env bash
# Alloc G6 after E4: the timed cells back to back after the limiter is disabled.
# Order: control r1; ramp 25, churn 25, ramp 50, churn 50, ramp 100, churn 100 (r1); the same (r2); control r2.
# Usage: LOCAL=<results dir> matrix.sh [first-cell-index]
set -u
set -a; . "$HOME/.alloc-g6/hosts.env"; set +a
W="$(cd "$(dirname "$0")" && pwd)"
CELLS=(ctl:5:1 ramp:25:1 churn:25:1 ramp:50:1 churn:50:1 ramp:100:1 churn:100:1
       ramp:25:2 churn:25:2 ramp:50:2 churn:50:2 ramp:100:2 churn:100:2 ctl:5:2)
for ((i = ${1:-0}; i < ${#CELLS[@]}; i++)); do
  IFS=: read -r cell n rep < <(printf '%s\n' "${CELLS[$i]}")
  case $cell in
    ctl|ramp) FLAGS="-players $n -warmup 30s -duration 120s" ;;
    churn) case $n in 25) I=3s ;; 50) I=1.5s ;; 100) I=750ms ;; esac
           FLAGS="-players $n -warmup 30s -duration 180s -churn-mode graceful -churn-interval $I -churn-offline 5s -churn-hold 30s" ;;
  esac
  R="ag6-$cell-p$n-r$rep-$(date -u +%Y%m%dT%H%M%SZ)"
  bash "$W/driver.sh" "$R" $FLAGS > "$LOCAL/.$R.driver.log" 2>&1
  echo "CELL[$i] $R driver_exit=$? $(tail -4 "$LOCAL/.$R.driver.log" | tr '\n' ' ')"
done
echo MATRIX-DONE
