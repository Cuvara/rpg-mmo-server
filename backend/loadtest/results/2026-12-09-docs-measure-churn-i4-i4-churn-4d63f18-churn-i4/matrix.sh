#!/usr/bin/env bash
# churn-i4 matrix runner (runs ON the VM, under nohup setsid). Cells in order; one id per cell.
set -uo pipefail
cd "$HOME/churn-i4"
CH="-churn-interval 3s -churn-hold 30s"
M2DUR=${M2DUR:-420}
run() { # cell prefix dur netem extra load probe
	local cell=$1 prefix=$2 dur=$3 netem=$4 extra=$5 load=$6 probe=$7 rid rc try
	for try in 1 2; do
		rid="churn-i4-$prefix-$(date -u +%Y%m%dT%H%M%SZ)"
		echo "$cell $rid" >>matrix.ids
		CELL=$cell RUNID=$rid DUR=$dur NETEM="$netem" EXTRA="$extra" LOAD=$load PROBE=$probe ./cell.sh >>matrix.out 2>&1
		rc=$?
		echo "$(date -u +%FT%TZ) $cell $rid rc=$rc" >>matrix.ids
		[ "$rc" = 3 ] || return 0
		sleep 60
	done
}
[ -n "${ONLY:-}" ] && { eval "$ONLY"; exit 0; }
run C0  c0-ctrl              600 ""                         ""                                                         1 0
run C1  c1-abrupt            600 ""                         "-churn-mode abrupt -churn-offline 5s $CH"                 1 0
run C2  c2-graceful          600 ""                         "-churn-mode graceful -churn-offline 5s $CH"               1 0
run C3  c3-abrupt-long       600 ""                         "-churn-mode abrupt -churn-offline 25s $CH"                1 0
run L0  l0-ctrl              300 ""                         ""                                                         1 0
run L1  l1-loss1             300 "--loss 1"                 ""                                                         1 0
run L2  l2-loss5             300 "--loss 5"                 ""                                                         1 0
run L3  l3-jitter            300 "--delay 50 --jitter 20"   ""                                                         1 0
run L4  l4-reorder           300 "--delay 10 --reorder 5"   ""                                                         1 0
run LC1 lc1-loss5-abrupt     600 "--loss 5"                 "-churn-mode abrupt -churn-offline 5s $CH -churn-pos-tolerance 3.0" 1 0
run LC2 lc2-jitter-abrupt    600 "--delay 50 --jitter 20"   "-churn-mode abrupt -churn-offline 5s $CH -churn-pos-tolerance 3.0" 1 0
run M2  m2-probe-load        "$M2DUR" ""                    ""                                                         1 1
echo "$(date -u +%FT%TZ) MATRIX DONE" >>matrix.ids
