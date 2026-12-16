# Alloc G6 after E4 - raw evidence

Record: [2026-12-16-alloc-g6.md](../../../docs/measurements/2026-12-16-alloc-g6.md).
Plan sections 1-3 committed before any timed cell as 2d03b9f2a333d7966ce000c9d0ddaa5f8a199737.
Server/generator source: 69675c0059f1311ae04e50f285fca6ae68be643a; exact build metadata in generator-build.txt.

Run python summarize.py to recompute raw histogram/counter deltas and summary.txt; bash summarize.sh
also prints the adapted baseline summary. Each run retains before/after metrics, status, container identities,
Prometheus cross-check, client JSON, generator/network journals, runner states, host CPU and every container's stats.
Evidence addresses are masked. SSH identity and secret bytes are never stored here.

## Server lifecycle

| Run id | Auth n | Auth p50/p95/p99 ms | Setup p50/p95/p99 ms | >5/>10/>100 ms auth | Valid | Baseline auth p99 ms | Result |
|---|---:|---|---|---|---|---:|---|
| ag6-idle-p0-r1-20261216T071704Z | 0 | -/-/- | -/-/- | 0/0/0 | True | - | control/idle |
| ag6-ctl-p5-r1-20261216T072007Z | 5 | 0.62/4.00/4.80 | 3.50/8.75/9.75 | 0/0/0 | True | - | control/idle |
| ag6-ramp-p25-r1-20261216T072411Z | 25 | 0.50/0.95/0.99 | 3.00/4.80/4.96 | 0/0/0 | True | 4.50 | PASS |
| ag6-churn-p25-r1-20261216T072819Z | 85 | 0.97/4.59/4.92 | 3.10/4.99/8.94 | 0/0/0 | True | 4.90 | PASS |
| ag6-ramp-p50-r1-20261216T073337Z | 50 | 0.51/0.97/3.00 | 3.04/4.88/7.50 | 0/0/0 | True | 4.50 | PASS |
| ag6-churn-p50-r1-20261216T073746Z | 170 | 0.76/4.41/4.88 | 3.04/4.87/7.17 | 0/0/0 | True | 4.82 | PASS |
| ag6-ramp-p100-r1-20261216T074300Z | 100 | 0.56/3.40/5.00 | 3.04/4.88/7.50 | 1/1/0 | False | 4.56 | INVALID |
| ag6-churn-p100-r1-20261216T074712Z | 340 | 0.67/4.26/4.89 | 3.06/4.91/8.64 | 1/1/0 | False | 4.91 | INVALID |
| ag6-ramp-p25-r2-20261216T075232Z | 25 | 0.60/3.75/4.75 | 3.00/4.80/4.96 | 0/0/0 | True | 4.50 | PASS |
| ag6-churn-p25-r2-20261216T075638Z | 85 | 0.89/4.54/4.91 | 3.05/4.89/7.88 | 0/0/0 | True | 4.90 | PASS |
| ag6-ramp-p50-r2-20261216T080152Z | 50 | 0.52/0.99/4.00 | 3.04/4.88/7.50 | 0/0/0 | True | 4.50 | PASS |
| ag6-churn-p50-r2-20261216T080603Z | 170 | 0.78/4.44/4.89 | 3.10/4.99/9.50 | 0/0/0 | True | 4.82 | PASS |
| ag6-ramp-p100-r2-20261216T081119Z | 100 | 0.60/3.75/4.75 | 3.13/5.83/9.17 | 0/0/0 | False | 4.56 | INVALID |
| ag6-churn-p100-r2-20261216T081532Z | 340 | 0.69/4.32/4.90 | 3.04/4.88/8.88 | 1/1/0 | False | 4.91 | INVALID |
| ag6-ctl-p5-r2-20261216T082051Z | 5 | 0.50/0.95/0.99 | 3.00/4.80/4.96 | 0/0/0 | True | - | control/idle |
| ag6-ramp-p100-r3-20261216T082719Z | 100 | 0.91/4.56/4.91 | 3.70/9.77/21.25 | 0/0/0 | False | 4.56 | INVALID |
| ag6-churn-p100-r3-20261216T083135Z | 340 | 0.89/4.57/4.94 | 3.34/8.53/10.50 | 1/0/0 | False | 4.91 | INVALID |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | 100 | 0.60/3.75/4.75 | 3.22/7.50/9.50 | 0/0/0 | False | 4.56 | INVALID |

## Allocation and kick counters

Exact labels and deltas are retained in each analysis.json and summary.txt; all metric families must be present.

| Run | Allocations | Lock contention | Lease lost | Retries | Slot reservations ok/existing/full/error | Kick publish | Gateway kick publish | Duplicate evictions |
|---|---:|---:|---:|---:|---|---:|---:|---:|
| ag6-idle-p0-r1-20261216T071704Z | 0 | 0 | 0 | 0 | 0/0/0/0 | 0 | 0 | 0 |
| ag6-ctl-p5-r1-20261216T072007Z | 0 | 0 | 0 | 0 | 5/0/0/0 | 0 | 0 | 0 |
| ag6-ramp-p25-r1-20261216T072411Z | 0 | 0 | 0 | 0 | 25/0/0/0 | 0 | 0 | 0 |
| ag6-churn-p25-r1-20261216T072819Z | 0 | 0 | 0 | 0 | 85/0/0/0 | 0 | 0 | 0 |
| ag6-ramp-p50-r1-20261216T073337Z | 0 | 0 | 0 | 0 | 50/0/0/0 | 0 | 0 | 0 |
| ag6-churn-p50-r1-20261216T073746Z | 0 | 0 | 0 | 0 | 170/0/0/0 | 0 | 0 | 0 |
| ag6-ramp-p100-r1-20261216T074300Z | 0 | 0 | 0 | 0 | 50/0/50/0 | 0 | 0 | 0 |
| ag6-churn-p100-r1-20261216T074712Z | 0 | 0 | 0 | 0 | 290/0/50/0 | 0 | 0 | 0 |
| ag6-ramp-p25-r2-20261216T075232Z | 0 | 0 | 0 | 0 | 25/0/0/0 | 0 | 0 | 0 |
| ag6-churn-p25-r2-20261216T075638Z | 0 | 0 | 0 | 0 | 85/0/0/0 | 0 | 0 | 0 |
| ag6-ramp-p50-r2-20261216T080152Z | 0 | 0 | 0 | 0 | 50/0/0/0 | 0 | 0 | 0 |
| ag6-churn-p50-r2-20261216T080603Z | 0 | 0 | 0 | 0 | 170/0/0/0 | 0 | 0 | 0 |
| ag6-ramp-p100-r2-20261216T081119Z | 0 | 0 | 0 | 0 | 50/0/50/0 | 0 | 0 | 0 |
| ag6-churn-p100-r2-20261216T081532Z | 0 | 0 | 0 | 0 | 290/0/50/0 | 0 | 0 | 0 |
| ag6-ctl-p5-r2-20261216T082051Z | 0 | 0 | 0 | 0 | 5/0/0/0 | 0 | 0 | 0 |
| ag6-ramp-p100-r3-20261216T082719Z | 0 | 0 | 0 | 0 | 50/0/50/0 | 0 | 0 | 0 |
| ag6-churn-p100-r3-20261216T083135Z | 0 | 0 | 0 | 0 | 290/0/50/0 | 0 | 0 | 0 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | 0 | 0 | 0 | 0 | 50/0/50/0 | 0 | 0 | 0 |

## Every container: docker stats

CPU is percent of one core, median/max; memory is MiB median/max. Sampling is restricted to the generator
window (idle uses its 120-second window). Co-tenants beginning rpg-tc- or studio-hub- are listed, not judged.

| Run | Container | Samples | CPU median/max % | Memory median/max MiB | Memory limit MiB |
|---|---|---:|---|---|---:|
| ag6-idle-p0-r1-20261216T071704Z | rpg-alertmanager | 24 | 0.00/0.08 | 16.3/16.3 | 128 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-alloy | 24 | 0.18/1.34 | 78.4/78.5 | 256 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-docker-proxy | 24 | 0.01/0.36 | 3.1/3.3 | 64 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-gameserver | 24 | 0.88/0.99 | 37.2/37.4 | 256 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-gameserver-map02 | 24 | 0.77/0.96 | 40.4/40.5 | 256 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-gateway | 24 | 0.08/0.27 | 10.3/10.6 | 128 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-lgtm | 24 | 1.75/7.13 | 418.8/428.2 | 2048 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-nakama | 24 | 0.02/4.83 | 20.1/20.1 | 1024 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-node-exporter | 24 | 0.00/2.67 | 14.4/14.9 | 64 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-postgres | 24 | 0.00/7.41 | 16.6/16.8 | 512 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-postgres-exporter-game | 24 | 0.00/1.63 | 11.9/12.7 | 64 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-postgres-exporter-meta | 24 | 0.00/1.43 | 11.8/12.4 | 64 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-postgres-game | 24 | 0.01/4.34 | 21.7/22.1 | 512 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-redis | 24 | 0.56/4.20 | 9.7/9.9 | 256 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-redis-exporter | 24 | 0.00/2.10 | 13.2/14.2 | 64 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-tc-gameserver | 24 | 0.81/0.92 | 34.3/34.6 | 256 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-tc-gateway | 24 | 0.06/0.10 | 5.3/5.7 | 128 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-tc-nakama | 24 | 0.02/4.93 | 26.2/26.5 | 1024 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-tc-postgres | 24 | 0.00/4.20 | 19.1/19.1 | 512 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-tc-postgres-game | 24 | 0.00/4.37 | 16.8/17.6 | 512 |
| ag6-idle-p0-r1-20261216T071704Z | rpg-tc-redis | 24 | 0.52/4.31 | 5.1/5.4 | 256 |
| ag6-idle-p0-r1-20261216T071704Z | studio-hub-api-1 | 24 | 0.06/16.61 | 89.5/89.7 | 768 |
| ag6-idle-p0-r1-20261216T071704Z | studio-hub-console-1 | 24 | 0.00/2.18 | 1.8/6.2 | 64 |
| ag6-idle-p0-r1-20261216T071704Z | studio-hub-db-1 | 24 | 0.01/4.00 | 7.8/8.0 | 256 |
| ag6-idle-p0-r1-20261216T071704Z | studio-hub-proxy-1 | 24 | 0.00/0.32 | 16.1/16.1 | 128 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-alertmanager | 30 | 0.00/0.01 | 16.3/16.3 | 128 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-alloy | 30 | 0.16/1.18 | 78.4/78.7 | 256 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-docker-proxy | 30 | 0.01/0.34 | 3.1/3.3 | 64 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-gameserver | 30 | 2.91/5.64 | 43.5/47.9 | 256 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-gameserver-map02 | 30 | 0.73/0.93 | 40.2/40.7 | 256 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-gateway | 30 | 0.06/0.44 | 8.9/9.6 | 128 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-lgtm | 30 | 1.71/6.99 | 387.4/393.6 | 2048 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-nakama | 30 | 0.01/4.89 | 20.5/24.2 | 1024 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-node-exporter | 30 | 0.00/2.32 | 13.9/14.8 | 64 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-postgres | 30 | 0.00/4.40 | 16.6/16.8 | 512 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-postgres-exporter-game | 30 | 0.00/1.08 | 11.1/12.3 | 64 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-postgres-exporter-meta | 30 | 0.00/1.69 | 12.2/12.5 | 64 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-postgres-game | 30 | 0.01/6.79 | 22.1/27.4 | 512 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-redis | 30 | 0.49/4.24 | 9.8/13.7 | 256 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-redis-exporter | 30 | 0.00/2.22 | 13.9/14.4 | 64 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-tc-gameserver | 30 | 0.76/0.91 | 34.4/34.6 | 256 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-tc-gateway | 30 | 0.06/0.09 | 5.2/5.5 | 128 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-tc-nakama | 30 | 0.02/5.16 | 26.2/26.5 | 1024 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-tc-postgres | 30 | 0.00/4.38 | 19.1/19.4 | 512 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-tc-postgres-game | 30 | 0.00/4.33 | 16.8/16.9 | 512 |
| ag6-ctl-p5-r1-20261216T072007Z | rpg-tc-redis | 30 | 0.50/5.19 | 5.1/5.4 | 256 |
| ag6-ctl-p5-r1-20261216T072007Z | studio-hub-api-1 | 30 | 0.06/15.88 | 89.5/89.7 | 768 |
| ag6-ctl-p5-r1-20261216T072007Z | studio-hub-console-1 | 30 | 0.00/3.32 | 1.8/1.8 | 64 |
| ag6-ctl-p5-r1-20261216T072007Z | studio-hub-db-1 | 30 | 0.01/4.38 | 7.8/8.0 | 256 |
| ag6-ctl-p5-r1-20261216T072007Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.1/16.1 | 128 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-alertmanager | 30 | 0.00/0.07 | 16.3/16.3 | 128 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-alloy | 30 | 0.17/1.35 | 78.5/79.0 | 256 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-docker-proxy | 30 | 0.01/0.38 | 3.1/3.3 | 64 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-gameserver | 30 | 6.77/14.12 | 53.4/55.4 | 256 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-gameserver-map02 | 30 | 0.73/1.08 | 40.3/40.5 | 256 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-gateway | 30 | 0.08/0.53 | 11.6/11.8 | 128 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-lgtm | 30 | 1.75/5.66 | 394.1/394.6 | 2048 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-nakama | 30 | 0.01/5.13 | 20.6/22.9 | 1024 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-node-exporter | 30 | 0.00/3.05 | 14.4/15.1 | 64 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-postgres | 30 | 0.00/7.57 | 16.6/19.0 | 512 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-postgres-exporter-game | 30 | 0.00/1.41 | 10.7/11.6 | 64 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-postgres-exporter-meta | 30 | 0.00/1.35 | 11.8/13.2 | 64 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-postgres-game | 30 | 0.01/4.08 | 28.0/32.6 | 512 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-redis | 30 | 0.52/5.21 | 9.8/10.1 | 256 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-redis-exporter | 30 | 0.00/2.38 | 14.0/15.2 | 64 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-tc-gameserver | 30 | 0.77/0.90 | 34.4/34.8 | 256 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-tc-gateway | 30 | 0.06/0.11 | 5.2/5.4 | 128 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-tc-nakama | 30 | 0.01/5.37 | 26.2/26.2 | 1024 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-tc-postgres | 30 | 0.00/4.16 | 19.1/23.2 | 512 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-tc-postgres-game | 30 | 0.00/4.37 | 16.8/20.7 | 512 |
| ag6-ramp-p25-r1-20261216T072411Z | rpg-tc-redis | 30 | 0.48/4.13 | 5.1/7.5 | 256 |
| ag6-ramp-p25-r1-20261216T072411Z | studio-hub-api-1 | 30 | 0.04/14.01 | 89.5/114.3 | 768 |
| ag6-ramp-p25-r1-20261216T072411Z | studio-hub-console-1 | 30 | 0.00/3.33 | 1.8/1.8 | 64 |
| ag6-ramp-p25-r1-20261216T072411Z | studio-hub-db-1 | 30 | 0.01/3.61 | 7.8/8.3 | 256 |
| ag6-ramp-p25-r1-20261216T072411Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.1/16.1 | 128 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-alertmanager | 43 | 0.00/0.01 | 16.3/16.3 | 128 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-alloy | 43 | 0.25/3.12 | 78.6/78.8 | 256 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-docker-proxy | 43 | 0.02/0.38 | 3.1/3.6 | 64 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-gameserver | 43 | 7.68/14.17 | 62.2/63.8 | 256 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-gameserver-map02 | 43 | 0.74/0.92 | 40.4/40.8 | 256 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-gateway | 43 | 0.14/2.78 | 12.6/13.4 | 128 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-lgtm | 43 | 1.73/5.88 | 410.4/412.2 | 2048 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-nakama | 43 | 0.05/6.00 | 22.2/25.0 | 1024 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-node-exporter | 43 | 0.00/3.69 | 14.1/14.9 | 64 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-postgres | 43 | 0.00/8.55 | 16.6/17.7 | 512 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-postgres-exporter-game | 43 | 0.00/1.25 | 11.7/12.7 | 64 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-postgres-exporter-meta | 43 | 0.00/1.70 | 12.3/13.1 | 64 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-postgres-game | 43 | 0.12/7.82 | 28.9/31.7 | 512 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-redis | 43 | 0.60/4.70 | 9.9/12.1 | 256 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-redis-exporter | 43 | 0.00/2.56 | 13.9/14.4 | 64 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-tc-gameserver | 43 | 0.78/0.99 | 34.4/34.7 | 256 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-tc-gateway | 43 | 0.06/0.16 | 5.2/5.5 | 128 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-tc-nakama | 43 | 0.01/6.47 | 26.2/26.2 | 1024 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-tc-postgres | 43 | 0.00/5.04 | 19.1/19.1 | 512 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-tc-postgres-game | 43 | 0.00/4.51 | 16.8/16.8 | 512 |
| ag6-churn-p25-r1-20261216T072819Z | rpg-tc-redis | 43 | 0.50/4.48 | 5.1/5.4 | 256 |
| ag6-churn-p25-r1-20261216T072819Z | studio-hub-api-1 | 43 | 0.04/17.24 | 89.5/90.0 | 768 |
| ag6-churn-p25-r1-20261216T072819Z | studio-hub-console-1 | 43 | 0.00/3.39 | 1.8/1.8 | 64 |
| ag6-churn-p25-r1-20261216T072819Z | studio-hub-db-1 | 43 | 0.01/3.55 | 7.8/7.8 | 256 |
| ag6-churn-p25-r1-20261216T072819Z | studio-hub-proxy-1 | 43 | 0.00/0.05 | 16.1/16.1 | 128 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-alertmanager | 30 | 0.00/0.01 | 16.3/16.3 | 128 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-alloy | 30 | 0.15/1.36 | 78.6/79.1 | 256 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-docker-proxy | 30 | 0.01/0.38 | 3.1/3.3 | 64 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-gameserver | 30 | 13.63/37.66 | 71.2/75.3 | 256 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-gameserver-map02 | 30 | 0.73/0.90 | 40.4/40.6 | 256 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-gateway | 30 | 0.22/2.90 | 14.1/14.6 | 128 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-lgtm | 30 | 1.69/6.53 | 399.3/400.0 | 2048 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-nakama | 30 | 0.02/5.34 | 22.4/23.1 | 1024 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-node-exporter | 30 | 0.00/2.67 | 13.8/15.1 | 64 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-postgres | 30 | 0.00/4.96 | 16.6/20.5 | 512 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-postgres-exporter-game | 30 | 0.00/1.33 | 10.7/11.1 | 64 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-postgres-exporter-meta | 30 | 0.00/1.41 | 12.3/13.1 | 64 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-postgres-game | 30 | 0.01/7.39 | 29.5/32.7 | 512 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-redis | 30 | 0.58/4.45 | 10.0/10.2 | 256 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-redis-exporter | 30 | 0.00/3.41 | 14.8/15.3 | 64 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-tc-gameserver | 30 | 0.75/0.95 | 34.5/34.7 | 256 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-tc-gateway | 30 | 0.06/0.09 | 5.2/5.7 | 128 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-tc-nakama | 30 | 0.02/5.46 | 26.2/26.2 | 1024 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-tc-postgres | 30 | 0.00/4.51 | 19.1/19.1 | 512 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-tc-postgres-game | 30 | 0.00/4.29 | 16.8/17.3 | 512 |
| ag6-ramp-p50-r1-20261216T073337Z | rpg-tc-redis | 30 | 0.49/4.21 | 5.1/5.4 | 256 |
| ag6-ramp-p50-r1-20261216T073337Z | studio-hub-api-1 | 30 | 0.06/17.71 | 89.5/90.0 | 768 |
| ag6-ramp-p50-r1-20261216T073337Z | studio-hub-console-1 | 30 | 0.00/3.89 | 1.8/1.8 | 64 |
| ag6-ramp-p50-r1-20261216T073337Z | studio-hub-db-1 | 30 | 0.01/3.67 | 7.8/8.0 | 256 |
| ag6-ramp-p50-r1-20261216T073337Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.1/16.1 | 128 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-alertmanager | 43 | 0.00/0.37 | 16.3/16.3 | 128 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-alloy | 43 | 0.32/2.92 | 78.9/79.1 | 256 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-docker-proxy | 43 | 0.03/0.38 | 3.1/3.6 | 64 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-gameserver | 43 | 15.14/31.34 | 90.6/94.6 | 256 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-gameserver-map02 | 43 | 0.74/0.92 | 40.4/40.6 | 256 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-gateway | 43 | 0.38/2.94 | 14.9/15.8 | 128 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-lgtm | 43 | 1.76/7.76 | 419.8/425.7 | 2048 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-nakama | 43 | 0.07/5.13 | 23.1/24.2 | 1024 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-node-exporter | 43 | 0.00/2.47 | 14.3/14.9 | 64 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-postgres | 43 | 0.00/7.96 | 16.6/16.6 | 512 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-postgres-exporter-game | 43 | 0.00/1.38 | 10.9/11.6 | 64 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-postgres-exporter-meta | 43 | 0.00/1.52 | 12.1/13.1 | 64 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-postgres-game | 43 | 0.19/5.20 | 29.9/32.0 | 512 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-redis | 43 | 0.67/5.01 | 10.0/10.3 | 256 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-redis-exporter | 43 | 0.00/2.57 | 13.8/15.0 | 64 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-tc-gameserver | 43 | 0.76/0.98 | 34.5/34.9 | 256 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-tc-gateway | 43 | 0.06/0.15 | 5.3/5.5 | 128 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-tc-nakama | 43 | 0.01/5.11 | 26.3/26.5 | 1024 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-tc-postgres | 43 | 0.00/4.68 | 19.1/19.1 | 512 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-tc-postgres-game | 43 | 0.00/5.09 | 16.8/20.2 | 512 |
| ag6-churn-p50-r1-20261216T073746Z | rpg-tc-redis | 43 | 0.49/5.15 | 4.9/8.8 | 256 |
| ag6-churn-p50-r1-20261216T073746Z | studio-hub-api-1 | 43 | 0.04/15.45 | 89.5/89.8 | 768 |
| ag6-churn-p50-r1-20261216T073746Z | studio-hub-console-1 | 43 | 0.00/3.55 | 1.8/1.8 | 64 |
| ag6-churn-p50-r1-20261216T073746Z | studio-hub-db-1 | 43 | 0.01/3.75 | 7.8/8.0 | 256 |
| ag6-churn-p50-r1-20261216T073746Z | studio-hub-proxy-1 | 43 | 0.00/0.01 | 16.1/16.1 | 128 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-alertmanager | 31 | 0.00/0.50 | 16.3/16.3 | 128 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-alloy | 31 | 0.16/2.63 | 79.0/79.3 | 256 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-docker-proxy | 31 | 0.01/0.38 | 3.1/3.3 | 64 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-gameserver | 31 | 14.34/25.80 | 80.9/83.6 | 256 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-gameserver-map02 | 31 | 0.73/0.92 | 40.4/40.6 | 256 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-gateway | 31 | 0.31/2.79 | 15.8/18.4 | 128 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-lgtm | 31 | 1.73/6.11 | 403.4/424.1 | 2048 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-nakama | 31 | 0.02/5.09 | 22.7/27.0 | 1024 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-node-exporter | 31 | 0.00/2.49 | 14.3/14.9 | 64 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-postgres | 31 | 0.00/8.88 | 16.6/16.9 | 512 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-postgres-exporter-game | 31 | 0.00/1.29 | 10.8/11.3 | 64 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-postgres-exporter-meta | 31 | 0.00/1.50 | 12.1/13.1 | 64 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-postgres-game | 31 | 0.03/11.85 | 30.5/31.1 | 512 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-redis | 31 | 0.58/5.06 | 10.0/12.9 | 256 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-redis-exporter | 31 | 0.00/2.28 | 13.8/14.7 | 64 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-tc-gameserver | 31 | 0.73/0.83 | 34.5/34.8 | 256 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-tc-gateway | 31 | 0.06/0.15 | 5.2/5.4 | 128 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-tc-nakama | 31 | 0.02/5.06 | 26.3/26.3 | 1024 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-tc-postgres | 31 | 0.00/4.85 | 19.1/22.9 | 512 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-tc-postgres-game | 31 | 0.00/4.54 | 16.8/16.8 | 512 |
| ag6-ramp-p100-r1-20261216T074300Z | rpg-tc-redis | 31 | 0.50/5.04 | 5.1/9.4 | 256 |
| ag6-ramp-p100-r1-20261216T074300Z | studio-hub-api-1 | 31 | 0.04/12.63 | 89.5/90.0 | 768 |
| ag6-ramp-p100-r1-20261216T074300Z | studio-hub-console-1 | 31 | 0.00/3.52 | 1.8/1.8 | 64 |
| ag6-ramp-p100-r1-20261216T074300Z | studio-hub-db-1 | 31 | 0.01/4.60 | 7.8/7.8 | 256 |
| ag6-ramp-p100-r1-20261216T074300Z | studio-hub-proxy-1 | 31 | 0.00/0.01 | 16.1/16.1 | 128 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-alertmanager | 44 | 0.00/0.08 | 16.3/16.3 | 128 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-alloy | 44 | 0.37/1.57 | 79.1/79.5 | 256 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-docker-proxy | 44 | 0.05/0.52 | 3.1/3.3 | 64 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-gameserver | 44 | 11.36/28.00 | 87.0/95.8 | 256 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-gameserver-map02 | 44 | 0.70/0.93 | 40.4/40.8 | 256 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-gateway | 44 | 0.51/2.93 | 15.5/16.7 | 128 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-lgtm | 44 | 1.75/7.79 | 401.5/421.8 | 2048 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-nakama | 44 | 0.10/5.78 | 23.6/28.0 | 1024 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-node-exporter | 44 | 0.00/2.42 | 14.4/15.0 | 64 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-postgres | 44 | 0.00/4.40 | 16.6/18.1 | 512 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-postgres-exporter-game | 44 | 0.00/1.28 | 11.0/13.1 | 64 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-postgres-exporter-meta | 44 | 0.00/1.98 | 12.1/13.2 | 64 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-postgres-game | 44 | 0.28/5.49 | 31.0/35.3 | 512 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-redis | 44 | 0.76/4.89 | 10.0/10.3 | 256 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-redis-exporter | 44 | 0.00/3.98 | 14.2/15.5 | 64 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-tc-gameserver | 44 | 0.76/1.23 | 34.6/34.9 | 256 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-tc-gateway | 44 | 0.06/0.17 | 5.2/5.7 | 128 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-tc-nakama | 44 | 0.02/5.17 | 26.3/26.6 | 1024 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-tc-postgres | 44 | 0.00/4.82 | 19.1/19.1 | 512 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-tc-postgres-game | 44 | 0.00/4.57 | 16.8/16.8 | 512 |
| ag6-churn-p100-r1-20261216T074712Z | rpg-tc-redis | 44 | 0.50/4.73 | 5.1/5.4 | 256 |
| ag6-churn-p100-r1-20261216T074712Z | studio-hub-api-1 | 44 | 0.04/16.77 | 89.5/90.0 | 768 |
| ag6-churn-p100-r1-20261216T074712Z | studio-hub-console-1 | 44 | 0.00/3.53 | 1.8/1.8 | 64 |
| ag6-churn-p100-r1-20261216T074712Z | studio-hub-db-1 | 44 | 0.01/3.74 | 7.8/8.0 | 256 |
| ag6-churn-p100-r1-20261216T074712Z | studio-hub-proxy-1 | 44 | 0.00/0.01 | 16.3/16.4 | 128 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-alertmanager | 30 | 0.00/0.03 | 16.3/16.3 | 128 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-alloy | 30 | 0.17/2.89 | 79.1/79.4 | 256 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-docker-proxy | 30 | 0.01/0.40 | 3.1/3.1 | 64 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-gameserver | 30 | 6.93/18.92 | 69.6/75.7 | 256 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-gameserver-map02 | 30 | 0.77/0.95 | 40.4/40.6 | 256 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-gateway | 30 | 0.08/0.48 | 15.6/16.1 | 128 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-lgtm | 30 | 1.71/8.68 | 407.6/408.1 | 2048 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-nakama | 30 | 0.02/5.18 | 22.2/23.7 | 1024 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-node-exporter | 30 | 0.00/2.50 | 14.2/14.8 | 64 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-postgres | 30 | 0.00/4.33 | 16.6/20.7 | 512 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-postgres-exporter-game | 30 | 0.00/1.38 | 10.9/12.7 | 64 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-postgres-exporter-meta | 30 | 0.00/1.40 | 12.3/13.2 | 64 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-postgres-game | 30 | 0.01/8.39 | 31.5/32.8 | 512 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-redis | 30 | 0.56/5.77 | 10.1/10.3 | 256 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-redis-exporter | 30 | 0.00/2.36 | 13.8/15.3 | 64 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-tc-gameserver | 30 | 0.76/1.13 | 34.6/34.9 | 256 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-tc-gateway | 30 | 0.06/0.11 | 5.2/5.7 | 128 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-tc-nakama | 30 | 0.02/5.06 | 26.3/26.4 | 1024 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-tc-postgres | 30 | 0.00/4.41 | 19.1/19.4 | 512 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-tc-postgres-game | 30 | 0.00/5.13 | 16.8/20.9 | 512 |
| ag6-ramp-p25-r2-20261216T075232Z | rpg-tc-redis | 30 | 0.49/4.24 | 5.1/5.4 | 256 |
| ag6-ramp-p25-r2-20261216T075232Z | studio-hub-api-1 | 30 | 0.04/15.62 | 89.6/89.9 | 768 |
| ag6-ramp-p25-r2-20261216T075232Z | studio-hub-console-1 | 30 | 0.00/3.27 | 1.8/2.0 | 64 |
| ag6-ramp-p25-r2-20261216T075232Z | studio-hub-db-1 | 30 | 0.01/3.61 | 7.8/8.3 | 256 |
| ag6-ramp-p25-r2-20261216T075232Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.3/16.3 | 128 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-alertmanager | 43 | 0.00/0.07 | 16.3/16.3 | 128 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-alloy | 43 | 0.23/2.88 | 79.2/79.6 | 256 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-docker-proxy | 43 | 0.02/0.40 | 3.1/3.1 | 64 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-gameserver | 43 | 6.56/16.57 | 69.7/76.1 | 256 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-gameserver-map02 | 43 | 0.74/0.94 | 40.4/40.8 | 256 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-gateway | 43 | 0.14/0.44 | 14.6/15.4 | 128 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-lgtm | 43 | 1.72/5.80 | 399.8/401.9 | 2048 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-nakama | 43 | 0.05/6.31 | 22.2/22.7 | 1024 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-node-exporter | 43 | 0.00/3.10 | 14.2/15.8 | 64 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-postgres | 43 | 0.00/4.31 | 16.6/16.8 | 512 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-postgres-exporter-game | 43 | 0.00/1.46 | 11.3/12.5 | 64 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-postgres-exporter-meta | 43 | 0.00/1.36 | 12.3/13.4 | 64 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-postgres-game | 43 | 0.09/7.01 | 25.8/31.2 | 512 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-redis | 43 | 0.59/5.27 | 10.1/13.7 | 256 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-redis-exporter | 43 | 0.00/2.48 | 14.1/14.9 | 64 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-tc-gameserver | 43 | 0.75/1.08 | 34.6/34.9 | 256 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-tc-gateway | 43 | 0.05/0.10 | 5.2/5.5 | 128 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-tc-nakama | 43 | 0.02/4.67 | 26.3/28.2 | 1024 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-tc-postgres | 43 | 0.00/4.93 | 19.1/22.4 | 512 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-tc-postgres-game | 43 | 0.00/4.49 | 16.8/20.9 | 512 |
| ag6-churn-p25-r2-20261216T075638Z | rpg-tc-redis | 43 | 0.48/4.82 | 5.1/5.3 | 256 |
| ag6-churn-p25-r2-20261216T075638Z | studio-hub-api-1 | 43 | 0.06/17.54 | 89.6/89.9 | 768 |
| ag6-churn-p25-r2-20261216T075638Z | studio-hub-console-1 | 43 | 0.00/3.32 | 1.8/1.8 | 64 |
| ag6-churn-p25-r2-20261216T075638Z | studio-hub-db-1 | 43 | 0.01/3.64 | 7.8/8.0 | 256 |
| ag6-churn-p25-r2-20261216T075638Z | studio-hub-proxy-1 | 43 | 0.00/0.01 | 16.3/16.3 | 128 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-alertmanager | 30 | 0.00/0.02 | 16.3/16.3 | 128 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-alloy | 30 | 0.18/1.75 | 79.2/79.4 | 256 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-docker-proxy | 30 | 0.01/0.56 | 3.1/3.1 | 64 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-gameserver | 30 | 14.71/33.84 | 78.3/78.6 | 256 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-gameserver-map02 | 30 | 0.74/0.96 | 40.4/40.6 | 256 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-gateway | 30 | 0.27/3.15 | 16.2/16.7 | 128 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-lgtm | 30 | 1.69/6.24 | 399.5/400.3 | 2048 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-nakama | 30 | 0.01/5.60 | 22.8/22.9 | 1024 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-node-exporter | 30 | 0.00/3.38 | 14.5/15.2 | 64 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-postgres | 30 | 0.00/6.71 | 16.6/20.6 | 512 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-postgres-exporter-game | 30 | 0.00/1.37 | 11.1/12.0 | 64 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-postgres-exporter-meta | 30 | 0.00/1.83 | 12.3/12.9 | 64 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-postgres-game | 30 | 0.01/5.77 | 30.3/30.6 | 512 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-redis | 30 | 0.58/5.26 | 10.0/10.3 | 256 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-redis-exporter | 30 | 0.00/3.03 | 13.6/14.2 | 64 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-tc-gameserver | 30 | 0.77/0.89 | 34.6/34.9 | 256 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-tc-gateway | 30 | 0.06/0.09 | 5.2/5.7 | 128 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-tc-nakama | 30 | 0.01/5.44 | 26.3/26.8 | 1024 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-tc-postgres | 30 | 0.00/5.09 | 19.1/23.1 | 512 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-tc-postgres-game | 30 | 0.00/5.05 | 16.8/17.4 | 512 |
| ag6-ramp-p50-r2-20261216T080152Z | rpg-tc-redis | 30 | 0.49/5.11 | 5.1/5.4 | 256 |
| ag6-ramp-p50-r2-20261216T080152Z | studio-hub-api-1 | 30 | 0.06/10.82 | 89.6/106.2 | 768 |
| ag6-ramp-p50-r2-20261216T080152Z | studio-hub-console-1 | 30 | 0.00/4.25 | 1.8/1.8 | 64 |
| ag6-ramp-p50-r2-20261216T080152Z | studio-hub-db-1 | 30 | 0.01/2.01 | 7.8/8.0 | 256 |
| ag6-ramp-p50-r2-20261216T080152Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.3/16.3 | 128 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-alertmanager | 43 | 0.00/0.04 | 16.3/16.3 | 128 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-alloy | 43 | 0.30/3.27 | 79.2/79.7 | 256 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-docker-proxy | 43 | 0.03/0.36 | 3.1/3.3 | 64 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-gameserver | 43 | 13.15/35.36 | 89.0/92.1 | 256 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-gameserver-map02 | 43 | 0.74/0.91 | 40.4/40.6 | 256 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-gateway | 43 | 0.40/3.63 | 16.0/16.8 | 128 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-lgtm | 43 | 1.84/11.33 | 408.4/410.2 | 2048 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-nakama | 43 | 0.07/6.04 | 22.9/23.9 | 1024 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-node-exporter | 43 | 0.00/2.83 | 14.6/15.3 | 64 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-postgres | 43 | 0.00/8.12 | 16.6/21.0 | 512 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-postgres-exporter-game | 43 | 0.00/1.44 | 11.3/12.1 | 64 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-postgres-exporter-meta | 43 | 0.00/1.61 | 12.3/13.1 | 64 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-postgres-game | 43 | 0.21/9.60 | 28.5/32.1 | 512 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-redis | 43 | 0.68/4.53 | 10.1/10.3 | 256 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-redis-exporter | 43 | 0.00/2.63 | 13.8/14.5 | 64 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-tc-gameserver | 43 | 0.75/0.95 | 34.6/34.9 | 256 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-tc-gateway | 43 | 0.06/0.09 | 5.2/5.5 | 128 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-tc-nakama | 43 | 0.02/5.56 | 26.3/26.3 | 1024 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-tc-postgres | 43 | 0.00/5.11 | 19.1/23.2 | 512 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-tc-postgres-game | 43 | 0.00/4.41 | 16.8/20.6 | 512 |
| ag6-churn-p50-r2-20261216T080603Z | rpg-tc-redis | 43 | 0.51/5.07 | 5.1/9.0 | 256 |
| ag6-churn-p50-r2-20261216T080603Z | studio-hub-api-1 | 43 | 0.06/13.00 | 89.6/89.9 | 768 |
| ag6-churn-p50-r2-20261216T080603Z | studio-hub-console-1 | 43 | 0.00/3.36 | 1.8/1.8 | 64 |
| ag6-churn-p50-r2-20261216T080603Z | studio-hub-db-1 | 43 | 0.01/3.77 | 7.8/8.0 | 256 |
| ag6-churn-p50-r2-20261216T080603Z | studio-hub-proxy-1 | 43 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-alertmanager | 31 | 0.00/0.76 | 16.3/16.3 | 128 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-alloy | 31 | 0.16/2.45 | 79.2/79.7 | 256 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-docker-proxy | 31 | 0.01/0.70 | 3.1/3.3 | 64 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-gameserver | 31 | 17.09/29.64 | 79.9/82.3 | 256 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-gameserver-map02 | 31 | 0.68/0.87 | 40.4/40.6 | 256 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-gateway | 31 | 0.26/3.47 | 15.9/16.8 | 128 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-lgtm | 31 | 1.70/5.87 | 408.3/408.9 | 2048 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-nakama | 31 | 0.02/6.20 | 23.7/27.9 | 1024 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-node-exporter | 31 | 0.00/2.60 | 14.6/15.4 | 64 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-postgres | 31 | 0.00/4.53 | 16.6/17.0 | 512 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-postgres-exporter-game | 31 | 0.00/1.26 | 11.3/12.6 | 64 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-postgres-exporter-meta | 31 | 0.00/1.62 | 12.2/12.6 | 64 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-postgres-game | 31 | 0.01/8.46 | 28.7/32.5 | 512 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-redis | 31 | 4.24/9.05 | 10.1/14.0 | 256 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-redis-exporter | 31 | 0.00/3.09 | 13.8/14.8 | 64 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-tc-gameserver | 31 | 0.69/0.87 | 34.6/34.9 | 256 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-tc-gateway | 31 | 0.06/0.20 | 5.2/5.5 | 128 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-tc-nakama | 31 | 0.02/4.99 | 26.3/30.4 | 1024 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-tc-postgres | 31 | 0.00/5.24 | 19.1/19.3 | 512 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-tc-postgres-game | 31 | 0.00/4.53 | 16.8/20.5 | 512 |
| ag6-ramp-p100-r2-20261216T081119Z | rpg-tc-redis | 31 | 0.50/4.55 | 5.1/5.4 | 256 |
| ag6-ramp-p100-r2-20261216T081119Z | studio-hub-api-1 | 31 | 0.04/17.99 | 89.6/89.9 | 768 |
| ag6-ramp-p100-r2-20261216T081119Z | studio-hub-console-1 | 31 | 0.00/3.84 | 1.8/1.8 | 64 |
| ag6-ramp-p100-r2-20261216T081119Z | studio-hub-db-1 | 31 | 0.01/0.34 | 7.8/8.3 | 256 |
| ag6-ramp-p100-r2-20261216T081119Z | studio-hub-proxy-1 | 31 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-alertmanager | 44 | 0.00/0.04 | 16.3/16.3 | 128 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-alloy | 44 | 0.39/1.68 | 79.4/79.9 | 256 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-docker-proxy | 44 | 0.05/0.53 | 3.1/3.3 | 64 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-gameserver | 44 | 12.70/35.41 | 88.2/97.9 | 256 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-gameserver-map02 | 44 | 0.78/1.02 | 40.4/40.6 | 256 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-gateway | 44 | 0.51/3.63 | 16.4/17.9 | 128 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-lgtm | 44 | 1.83/6.12 | 420.3/426.5 | 2048 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-nakama | 44 | 0.07/5.21 | 23.7/26.9 | 1024 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-node-exporter | 44 | 0.00/3.43 | 14.6/15.1 | 64 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-postgres | 44 | 0.00/8.07 | 16.6/17.6 | 512 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-postgres-exporter-game | 44 | 0.00/1.17 | 10.9/11.6 | 64 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-postgres-exporter-meta | 44 | 0.00/1.99 | 12.0/12.8 | 64 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-postgres-game | 44 | 0.34/8.55 | 28.7/34.5 | 512 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-redis | 44 | 4.38/9.17 | 10.1/13.9 | 256 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-redis-exporter | 44 | 0.00/3.11 | 13.8/14.1 | 64 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-tc-gameserver | 44 | 0.80/1.03 | 34.6/34.9 | 256 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-tc-gateway | 44 | 0.08/0.12 | 5.2/5.5 | 128 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-tc-nakama | 44 | 0.01/5.28 | 26.3/26.3 | 1024 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-tc-postgres | 44 | 0.00/4.67 | 19.1/19.2 | 512 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-tc-postgres-game | 44 | 0.00/5.34 | 16.8/20.2 | 512 |
| ag6-churn-p100-r2-20261216T081532Z | rpg-tc-redis | 44 | 0.52/4.85 | 5.1/5.4 | 256 |
| ag6-churn-p100-r2-20261216T081532Z | studio-hub-api-1 | 44 | 0.06/6.50 | 89.6/99.5 | 768 |
| ag6-churn-p100-r2-20261216T081532Z | studio-hub-console-1 | 44 | 0.00/3.53 | 1.8/1.8 | 64 |
| ag6-churn-p100-r2-20261216T081532Z | studio-hub-db-1 | 44 | 0.01/4.96 | 7.8/8.0 | 256 |
| ag6-churn-p100-r2-20261216T081532Z | studio-hub-proxy-1 | 44 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-alertmanager | 30 | 0.00/0.00 | 16.3/16.3 | 128 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-alloy | 30 | 0.16/2.73 | 79.4/79.6 | 256 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-docker-proxy | 30 | 0.01/0.32 | 3.1/3.3 | 64 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-gameserver | 30 | 3.00/3.89 | 70.3/71.3 | 256 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-gameserver-map02 | 30 | 0.74/0.89 | 40.4/40.6 | 256 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-gateway | 30 | 0.08/0.24 | 13.8/14.8 | 128 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-lgtm | 30 | 1.78/7.58 | 409.8/410.5 | 2048 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-nakama | 30 | 0.01/4.85 | 23.0/29.0 | 1024 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-node-exporter | 30 | 0.00/3.18 | 14.4/15.5 | 64 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-postgres | 30 | 0.00/3.93 | 16.6/16.8 | 512 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-postgres-exporter-game | 30 | 0.00/1.36 | 11.1/11.8 | 64 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-postgres-exporter-meta | 30 | 0.00/1.65 | 12.2/12.8 | 64 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-postgres-game | 30 | 0.03/6.89 | 28.8/32.9 | 512 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-redis | 30 | 0.54/4.21 | 10.1/10.4 | 256 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-redis-exporter | 30 | 0.00/2.49 | 13.4/14.1 | 64 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-tc-gameserver | 30 | 0.76/0.90 | 34.6/34.9 | 256 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-tc-gateway | 30 | 0.08/0.21 | 5.2/5.5 | 128 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-tc-nakama | 30 | 0.01/4.96 | 26.3/26.9 | 1024 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-tc-postgres | 30 | 0.00/4.48 | 19.1/19.2 | 512 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-tc-postgres-game | 30 | 0.00/4.42 | 16.8/17.2 | 512 |
| ag6-ctl-p5-r2-20261216T082051Z | rpg-tc-redis | 30 | 0.49/4.24 | 5.1/5.4 | 256 |
| ag6-ctl-p5-r2-20261216T082051Z | studio-hub-api-1 | 30 | 0.04/25.39 | 89.6/89.9 | 768 |
| ag6-ctl-p5-r2-20261216T082051Z | studio-hub-console-1 | 30 | 0.00/3.30 | 1.8/1.8 | 64 |
| ag6-ctl-p5-r2-20261216T082051Z | studio-hub-db-1 | 30 | 0.01/0.34 | 7.8/8.3 | 256 |
| ag6-ctl-p5-r2-20261216T082051Z | studio-hub-proxy-1 | 30 | 0.00/0.02 | 16.4/16.4 | 128 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-alertmanager | 30 | 0.00/0.62 | 16.3/16.3 | 128 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-alloy | 30 | 0.18/1.40 | 79.7/79.9 | 256 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-docker-proxy | 30 | 0.01/0.44 | 3.1/3.3 | 64 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-gameserver | 30 | 17.76/40.32 | 69.1/69.3 | 256 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-gameserver-map02 | 30 | 0.86/0.99 | 40.4/40.9 | 256 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-gateway | 30 | 0.26/3.83 | 11.1/11.6 | 128 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-lgtm | 30 | 1.85/7.16 | 400.4/457.7 | 2048 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-nakama | 30 | 0.01/6.23 | 23.2/26.2 | 1024 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-node-exporter | 30 | 0.00/3.28 | 14.0/15.2 | 64 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-postgres | 30 | 0.00/7.19 | 16.6/16.6 | 512 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-postgres-exporter-game | 30 | 0.00/1.30 | 11.3/11.6 | 64 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-postgres-exporter-meta | 30 | 0.00/1.88 | 12.1/12.9 | 64 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-postgres-game | 30 | 0.01/6.77 | 26.7/32.1 | 512 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-redis | 30 | 4.88/9.57 | 10.0/13.6 | 256 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-redis-exporter | 30 | 0.00/0.45 | 13.4/13.8 | 64 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-tc-gameserver | 30 | 0.85/1.09 | 34.6/35.1 | 256 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-tc-gateway | 30 | 0.09/0.12 | 5.2/5.4 | 128 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-tc-nakama | 30 | 0.01/6.12 | 26.6/26.9 | 1024 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-tc-postgres | 30 | 0.00/5.07 | 19.1/23.2 | 512 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-tc-postgres-game | 30 | 0.00/4.91 | 16.8/20.0 | 512 |
| ag6-ramp-p100-r3-20261216T082719Z | rpg-tc-redis | 30 | 0.60/4.93 | 5.1/6.4 | 256 |
| ag6-ramp-p100-r3-20261216T082719Z | studio-hub-api-1 | 30 | 0.04/21.20 | 89.6/89.9 | 768 |
| ag6-ramp-p100-r3-20261216T082719Z | studio-hub-console-1 | 30 | 0.00/4.36 | 1.8/1.8 | 64 |
| ag6-ramp-p100-r3-20261216T082719Z | studio-hub-db-1 | 30 | 0.01/4.74 | 7.8/7.8 | 256 |
| ag6-ramp-p100-r3-20261216T082719Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-alertmanager | 43 | 0.00/0.41 | 16.3/16.3 | 128 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-alloy | 43 | 0.43/3.57 | 80.0/80.5 | 256 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-docker-proxy | 43 | 0.06/0.43 | 3.1/3.3 | 64 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-gameserver | 43 | 13.33/35.92 | 80.6/97.7 | 256 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-gameserver-map02 | 43 | 0.89/1.12 | 40.4/40.6 | 256 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-gateway | 43 | 0.66/4.22 | 13.8/14.2 | 128 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-lgtm | 43 | 1.98/10.19 | 422.4/429.9 | 2048 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-nakama | 43 | 0.10/7.10 | 23.7/28.7 | 1024 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-node-exporter | 43 | 0.00/3.63 | 14.2/15.0 | 64 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-postgres | 43 | 0.00/9.74 | 16.6/20.2 | 512 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-postgres-exporter-game | 43 | 0.00/1.36 | 11.0/11.7 | 64 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-postgres-exporter-meta | 43 | 0.00/1.77 | 12.1/12.9 | 64 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-postgres-game | 43 | 0.34/8.07 | 31.0/32.8 | 512 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-redis | 43 | 4.89/9.74 | 10.1/14.2 | 256 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-redis-exporter | 43 | 0.00/3.59 | 13.8/14.5 | 64 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-tc-gameserver | 43 | 0.83/1.11 | 34.6/34.9 | 256 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-tc-gateway | 43 | 0.09/0.14 | 5.2/5.5 | 128 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-tc-nakama | 43 | 0.01/6.54 | 26.7/26.7 | 1024 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-tc-postgres | 43 | 0.00/5.26 | 19.1/23.4 | 512 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-tc-postgres-game | 43 | 0.00/4.75 | 16.8/17.1 | 512 |
| ag6-churn-p100-r3-20261216T083135Z | rpg-tc-redis | 43 | 0.56/5.52 | 5.1/5.4 | 256 |
| ag6-churn-p100-r3-20261216T083135Z | studio-hub-api-1 | 43 | 0.06/20.17 | 89.6/106.1 | 768 |
| ag6-churn-p100-r3-20261216T083135Z | studio-hub-console-1 | 43 | 0.00/0.00 | 1.8/1.8 | 64 |
| ag6-churn-p100-r3-20261216T083135Z | studio-hub-db-1 | 43 | 0.01/4.64 | 7.8/8.0 | 256 |
| ag6-churn-p100-r3-20261216T083135Z | studio-hub-proxy-1 | 43 | 0.00/0.32 | 16.4/16.4 | 128 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-alertmanager | 31 | 0.00/0.87 | 16.3/16.3 | 128 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-alloy | 31 | 0.19/3.66 | 80.0/80.3 | 256 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-docker-proxy | 31 | 0.01/0.38 | 3.1/3.1 | 64 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-gameserver | 31 | 16.25/33.05 | 78.6/100.2 | 256 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-gameserver-map02 | 31 | 0.85/1.03 | 40.4/40.7 | 256 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-gateway | 31 | 0.21/2.15 | 15.1/15.3 | 128 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-gateway-ag6 | 31 | 0.18/1.82 | 7.8/8.1 | 128 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-lgtm | 31 | 1.85/6.90 | 434.4/458.0 | 2048 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-nakama | 31 | 0.01/6.39 | 23.2/26.5 | 1024 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-node-exporter | 31 | 0.00/3.73 | 14.3/15.2 | 64 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-postgres | 31 | 0.00/9.44 | 16.6/16.6 | 512 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-postgres-exporter-game | 31 | 0.00/1.84 | 11.0/11.9 | 64 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-postgres-exporter-meta | 31 | 0.00/1.74 | 12.2/12.9 | 64 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-postgres-game | 31 | 0.01/5.78 | 26.9/32.2 | 512 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-redis | 31 | 4.59/9.91 | 10.2/13.8 | 256 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-redis-exporter | 31 | 0.00/2.52 | 14.0/14.5 | 64 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-tc-gameserver | 31 | 0.87/1.05 | 34.6/34.9 | 256 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-tc-gateway | 31 | 0.08/0.14 | 5.2/5.5 | 128 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-tc-nakama | 31 | 0.02/6.26 | 26.7/26.8 | 1024 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-tc-postgres | 31 | 0.00/5.14 | 19.1/22.4 | 512 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-tc-postgres-game | 31 | 0.00/5.33 | 16.8/21.0 | 512 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | rpg-tc-redis | 31 | 0.55/5.54 | 4.9/5.4 | 256 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | studio-hub-api-1 | 31 | 0.04/0.14 | 89.6/89.9 | 768 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | studio-hub-console-1 | 31 | 0.00/3.61 | 1.8/1.8 | 64 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | studio-hub-db-1 | 31 | 0.01/3.68 | 7.8/7.8 | 256 |
| ag6-2gw-ramp-p100-r1-20261216T083713Z | studio-hub-proxy-1 | 31 | 0.00/0.34 | 16.4/16.4 | 128 |

## Scripts

The eight shell scripts were copied and adapted from PR #606's evidence directory; that directory is unchanged.
The Windows-only operator launchers were removed after cleanup; raw evidence and these shell arms are retained.
The disposable supplementary cell's split, TLS relay, temporary ingress and removal evidence is retained under `two-gateway/`.
CI instrument evidence is retained in `preflight/gateway-metric-ci.txt`; it does not execute tests.
`summarize.py` is the complete offline reader for raw histogram buckets, coordination counters, separate-gateway deltas,
validity, client lifecycle and docker stats; `summary.json` and `summary.txt` are its output.
