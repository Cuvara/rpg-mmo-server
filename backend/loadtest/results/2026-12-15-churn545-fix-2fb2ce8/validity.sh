#!/usr/bin/env bash
# #545 fix measurement: validity facts of one stored run directory (section 3.6 INVALID rules).
D="$1"
f() { sed -E 's/.*(started=[^ ]+).*(restarts=[0-9]+).*/\1 \2/' ; }
for c in rpg-gameserver rpg-gameserver-map02 rpg-postgres-game; do
  b=$(grep "^/$c " "$D/container-before.txt" | f); a=$(grep "^/$c " "$D/container-after.txt" | f)
  bi=$(grep "^/$c " "$D/container-before.txt" | sed -E 's/.*digest=([^ ]+).*/\1/'); ai=$(grep "^/$c " "$D/container-after.txt" | sed -E 's/.*digest=([^ ]+).*/\1/')
  [ "$b" = "$a" ] && [ "$bi" = "$ai" ] && echo "$c unchanged ($a, image ${ai:7:12})" || echo "$c CHANGED before=[$b ${bi:7:12}] after=[$a ${ai:7:12}]"
done
cmp -s "$D/cotenants-before.txt" "$D/cotenants-after.txt" && echo "cotenants unchanged" || echo "cotenants CHANGED"
echo "generator_journal_entries $(grep -vc 'No entries' "$D/generator-journal.txt")"
echo "generator_cpu_busy_median $(awk 'NR>2 && $15 ~ /^[0-9]+$/ {print 100-$15}' "$D/loadgen-vmstat.log" | sort -n | awk '{a[NR]=$1} END {print a[int((NR+1)/2)] "% (n=" NR ", max " a[NR] "%)"}')"
echo "server_host_cpu_busy_median $(awk 'NR>2 && $15 ~ /^[0-9]+$/ {print 100-$15}' "$D/server-vmstat.log" | sort -n | awk '{a[NR]=$1} END {print a[int((NR+1)/2)] "% (max " a[NR] "%)"}')"
echo "ci_runner_pcpu_max $(sed -E 's/.*pcpu_sum=([0-9.]+).*/\1/' "$D/ci-runner-cpu.log" | sort -n | tail -1) (samples $(wc -l < "$D/ci-runner-cpu.log"))"
echo "players_online_start $(jq -r .players_online "$D/status-before.json") enemy_ai_on $(jq -r '.enemy_ai|startswith("chase=on")' "$D/status-before.json")"
echo "raw_recv_ratio $(jq -r '.client.snapshots_received_ratio_raw // .client.snapshots_received_ratio // empty' "$D/result.json")"
echo "loadtest_exit $(cat "$D/loadtest-exit.txt") invalid $(jq -r .verdict.invalid "$D/result.json") degraded $(jq -r .verdict.degraded "$D/result.json")"
echo "runners_before $(tail -n +2 "$D/runners-before.txt" | tr '\n' ';')"
echo "runners_after $(tail -n +2 "$D/runners-after.txt" | tr '\n' ';')"
echo "hold_before $(grep -h '^task=\|^expires=' "$D/deploy-hold-before.txt" | tr '\n' ' ') hold_after $(grep -h '^task=\|^expires=' "$D/deploy-hold-after.txt" | tr '\n' ' ')"
echo "cd_runs_in_window $(awk -F'\t' -v s="$(cat "$D/restart-utc.txt")" '$1 >= substr(s,1,19) || $2 >= substr(s,1,19)' "$D/rpg-mmo-server-runs-after.txt" | cut -f3,4,5 | tr '\n' ';')"
echo "gen_window $(cat "$D/generator-start-utc.txt") .. $(cat "$D/generator-end-utc.txt")"
