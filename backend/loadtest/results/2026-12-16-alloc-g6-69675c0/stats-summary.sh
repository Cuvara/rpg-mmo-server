#!/usr/bin/env bash
# Summarise a docker-stats.log (lines "<name> <cpu%> <used> / <limit>", blocks headed "# t=...") per container:
# samples, CPU % median and max (100 % = one core), memory MiB median and max, memory limit MiB.
# Usage: stats-summary.sh docker-stats.log [first_utc last_utc]  (optional ISO window on the block headers)
set -euo pipefail
LOG="$1"; FROM="${2:-}"; TO="${3:-}"
awk -v from="$FROM" -v to="$TO" '
function mib(s,   v, u) {
  v = s; sub(/[A-Za-z]+$/, "", v); u = s; sub(/^[0-9.]+/, "", u)
  if (u == "B") return v / 1048576; if (u == "KiB" || u == "kB") return v / 1024
  if (u == "MiB" || u == "MB") return v + 0; if (u == "GiB" || u == "GB") return v * 1024
  return v + 0
}
/^# t=/ { t = substr($2, 3); inwin = ((from == "" || t >= from) && (to == "" || t <= to)); next }
NF >= 5 && inwin {
  n = $1; c = $2; sub(/%$/, "", c)
  if (c == "--") next
  k = ++cnt[n]; cpu[n, k] = c + 0; mem[n, k] = mib($3); lim[n] = mib($5)
}
END {
  printf "container\tsamples\tcpu_median_pct\tcpu_max_pct\tmem_median_mib\tmem_max_mib\tmem_limit_mib\n"
  for (n in cnt) {
    m = cnt[n]
    for (i = 1; i <= m; i++) { a[i] = cpu[n, i]; b[i] = mem[n, i] }
    asort(a); asort(b)
    med_c = (m % 2) ? a[(m + 1) / 2] : (a[m / 2] + a[m / 2 + 1]) / 2
    med_m = (m % 2) ? b[(m + 1) / 2] : (b[m / 2] + b[m / 2 + 1]) / 2
    printf "%s\t%d\t%.2f\t%.2f\t%.1f\t%.1f\t%.0f\n", n, m, med_c, a[m], med_m, b[m], lim[n]
    delete a; delete b
  }
}' "$LOG" | { read -r h; echo "$h"; sort; }
