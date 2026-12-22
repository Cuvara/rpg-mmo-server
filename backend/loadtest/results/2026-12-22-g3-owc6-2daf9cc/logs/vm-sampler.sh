#!/usr/bin/env bash
# G3 option C VM sampler: every 60 s, foreign load row + UDP (/proc/net/snmp) + NIC (ip -s link).
out=$HOME/g3c6-samples; mkdir -p "$out"
iface=$(ip route show default | awk '{print $5; exit}')
echo "iface=$iface" > "$out/meta.txt"
echo "ts,load1,load5,load15,d_user,d_nice,d_system,d_idle,d_iowait,d_irq,d_softirq,d_steal,steal_pct,foreign_cpu_pct_sum,test_cpu_pct_sum,runner_workers,test_containers" > "$out/vm-foreign-load.csv"
prev=($(head -1 /proc/stat))
while true; do
  ts=$(date -u +%FT%TZ)
  read l1 l5 l15 _ < /proc/loadavg
  cur=($(head -1 /proc/stat))
  d=(); tot=0
  for i in 1 2 3 4 5 6 7 8; do v=$(( ${cur[$i]} - ${prev[$i]} )); d+=($v); tot=$((tot+v)); done
  prev=("${cur[@]}")
  steal=$(awk -v s=${d[7]} -v t=$tot 'BEGIN{printf "%.2f", t>0?100*s/t:0}')
  stats=$(docker stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' 2>/dev/null)
  echo "== $ts" >> "$out/docker-stats.txt"; echo "$stats" >> "$out/docker-stats.txt"
  fsum=$(echo "$stats" | awk '$1 !~ /^rpgs-/ {gsub("%","",$2); s+=$2} END{printf "%.2f", s}')
  tsum=$(echo "$stats" | awk '$1 ~ /^rpgs-/ {gsub("%","",$2); s+=$2} END{printf "%.2f", s}')
  tnames=$(echo "$stats" | awk '$1 ~ /^rpgs-/ {printf "%s;", $1}')
  rw=$(pgrep -c -f '[R]unner.Worker' || true)
  echo "$ts,$l1,$l5,$l15,${d[0]},${d[1]},${d[2]},${d[3]},${d[4]},${d[5]},${d[6]},${d[7]},$steal,$fsum,$tsum,$rw,$tnames" >> "$out/vm-foreign-load.csv"
  { echo "== $ts"; grep -E '^Udp:' /proc/net/snmp; } >> "$out/udp-vm.txt"
  { echo "== $ts"; ip -s link show "$iface"; } >> "$out/nic-vm.txt"
  sleep 50
done
