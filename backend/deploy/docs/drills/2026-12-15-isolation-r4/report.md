# Noisy-neighbour isolation run iso-r4-20261215-r1

- run id: iso-r4-20261215-r1
- git SHA: unknown
- host: Linux i-083ef2c7c27a9bc97 7.0.0-1021-aws #22~24.04.1-Ubuntu SMP PREEMPT Wed Dec  2 14:32:18 UTC 2026 x86_64 x86_64 x86_64 GNU/Linux
- date: 2026-12-15T06:54:02Z
- tenant A (stressed): isoa (project rpg-t-isoa)
- tenant B (measured): isob (project rpg-t-isob)
- stress duration per phase: 30s, samples per measurement: 20
- tolerance: 20% **PROPOSAL, UNMEASURED** (no hardware run has set it), latency floor 10 ms **PROPOSAL, UNMEASURED**

## Expected values (written before any measurement)

1. Tenant B tick rate stays within 20% of its baseline (not lower).
2. Tenant B tick p50 and tick p99 stay within 20% of baseline, or within 10 ms of it, whichever is larger.
   Gateway TCP connect RTT median/p95 use the same rule, including process overhead; failed RTT probes do not exceed baseline. This is host loopback connect latency, not player WAN or gameplay RTT.
3. Tenant B Postgres and Redis probe latency (median and p95) stay within 20% of baseline, or within 10 ms of it, whichever is larger. Failed probes do not exceed the baseline count.
   Persistent inner Postgres/Redis median and p95 use the SAME bounds. Each phase uses one psql session and one Redis socket connection (sidecar in B Redis network namespace); startup is excluded. Exec-only controls and old-probe minus control are INFO; differences of percentiles are descriptive, not paired service-time estimates.
4. No container of tenant B is OOM-killed or restarted.
5. Every cross-tenant probe from tenant A to tenant B is refused (a control probe to A itself must be reachable).
6. Tenant B game server is still running after the kill -9 of tenant A game server.

A metric that cannot be read is NOT_MEASURED, never PASS.

## Static isolation check: PASS

## Baseline of tenant B

| metric | value |
|---|---|
| tick_rate_hz | 59.98643277851883 |
| tick_p50_ms | 0.500 |
| tick_p99_ms | 0.500 |
| pg_median_ms | 64.296 |
| pg_p95_ms | 81.300 |
| pg_failed_probes | 0 |
| redis_median_ms | 60.837 |
| redis_p95_ms | 78.003 |
| redis_failed_probes | 0 |
| pg_inner_median_ms | 0.051 |
| pg_inner_p95_ms | 0.079 |
| pg_inner_failed_probes | 0 |
| exec_pg_median_ms | 58.918 |
| exec_pg_p95_ms | 59.900 |
| exec_pg_failed_probes | 0 |
| pg_minus_exec_median_ms | 5.378 |
| pg_minus_exec_p95_ms | 21.400 |
| redis_inner_median_ms | 0.035 |
| redis_inner_p95_ms | 0.075 |
| redis_inner_failed_probes | 0 |
| exec_redis_median_ms | 67.262 |
| exec_redis_p95_ms | 94.536 |
| exec_redis_failed_probes | 0 |
| redis_minus_exec_median_ms | -6.425 |
| redis_minus_exec_p95_ms | -16.533 |
| rtt_median_ms | 2.812 |
| rtt_p95_ms | 3.078 |
| rtt_failed_probes | 0 |
| restarts_total | 0 |
| oom_killed_containers | 0 |
| gameserver_up | 1 |
| cpu_pct_gameserver | 0.81 |
| mem_pct_gameserver | 6.79 |
| cpu_pct_postgres-game | 0.02 |
| mem_pct_postgres-game | 5.29 |
| cpu_pct_redis | 0.47 |
| mem_pct_redis | 1.56 |
## Tenant B metrics (baseline vs stressed)

Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED.

### Phase cpu

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.98643277851883 | 59.993372021505394 | 0.0 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 86.106 | 33.9 | <= 77.155 | FAIL |
| pg_p95_ms | 81.300 | 105.975 | 30.4 | <= 97.560 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 80.398 | 32.2 | <= 73.004 | FAIL |
| redis_p95_ms | 78.003 | 89.323 | 14.5 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.030 | -41.2 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.067 | -15.2 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 83.801 | 42.2 | - | INFO |
| exec_pg_p95_ms | 59.900 | 142.314 | 137.6 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | 0.0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 2.305 | -57.1 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | -36.339 | -269.8 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.042 | 20.0 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.092 | 22.7 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 79.311 | 17.9 | - | INFO |
| exec_redis_p95_ms | 94.536 | 83.443 | -11.7 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | 0.0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 1.087 | -116.9 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | 5.880 | -135.6 | - | INFO |
| rtt_median_ms | 2.812 | 3.670 | 30.5 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 3.841 | 24.8 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.54 | -33.3 | - | INFO |
| mem_pct_gameserver | 6.79 | 6.91 | 1.8 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 4.34 | 21600.0 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.65 | 6.8 | - | INFO |
| cpu_pct_redis | 0.47 | 0.50 | 6.4 | - | INFO |
| mem_pct_redis | 1.56 | 1.60 | 2.6 | - | INFO |

### Phase memory

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.98643277851883 | 59.98708442080169 | 0.0 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 63.710 | -0.9 | <= 77.155 | PASS |
| pg_p95_ms | 81.300 | 65.877 | -19.0 | <= 97.560 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 61.144 | 0.5 | <= 73.004 | PASS |
| redis_p95_ms | 78.003 | 76.934 | -1.4 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.052 | 2.0 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.107 | 35.4 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 59.428 | 0.9 | - | INFO |
| exec_pg_p95_ms | 59.900 | 89.971 | 50.2 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | 0.0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 4.282 | -20.4 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | -24.094 | -212.6 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.020 | -42.9 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.028 | -62.7 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 59.301 | -11.8 | - | INFO |
| exec_redis_p95_ms | 94.536 | 74.433 | -21.3 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | 0.0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 1.843 | -128.7 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | 2.501 | -115.1 | - | INFO |
| rtt_median_ms | 2.812 | 2.909 | 3.4 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 3.085 | 0.2 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.84 | 3.7 | - | INFO |
| mem_pct_gameserver | 6.79 | 6.96 | 2.5 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.02 | 0.0 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | 8.1 | - | INFO |
| cpu_pct_redis | 0.47 | 0.48 | 2.1 | - | INFO |
| mem_pct_redis | 1.56 | 1.66 | 6.4 | - | INFO |

### Phase connections

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.98643277851883 | 59.97130466027527 | -0.0 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 64.468 | 0.3 | <= 77.155 | PASS |
| pg_p95_ms | 81.300 | 94.223 | 15.9 | <= 97.560 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 61.695 | 1.4 | <= 73.004 | PASS |
| redis_p95_ms | 78.003 | 81.573 | 4.6 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.043 | -15.7 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.072 | -8.9 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 59.605 | 1.2 | - | INFO |
| exec_pg_p95_ms | 59.900 | 69.741 | 16.4 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | 0.0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 4.863 | -9.6 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 24.482 | 14.4 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.038 | 8.6 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.091 | 21.3 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 69.836 | 3.8 | - | INFO |
| exec_redis_p95_ms | 94.536 | 98.555 | 4.3 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | 0.0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | -8.141 | 26.7 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | -16.982 | 2.7 | - | INFO |
| rtt_median_ms | 2.812 | 3.083 | 9.6 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 4.989 | 62.1 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.78 | -3.7 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.19 | 5.9 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | 8.1 | - | INFO |
| cpu_pct_redis | 0.47 | 0.43 | -8.5 | - | INFO |
| mem_pct_redis | 1.56 | 1.67 | 7.1 | - | INFO |

### Phase pgbench

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.98643277851883 | 59.99818094440727 | 0.0 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 97.876 | 52.2 | <= 77.155 | FAIL |
| pg_p95_ms | 81.300 | 112.154 | 38.0 | <= 97.560 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 92.292 | 51.7 | <= 73.004 | FAIL |
| redis_p95_ms | 78.003 | 113.862 | 46.0 | <= 93.604 | FAIL |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.086 | 68.6 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.124 | 57.0 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 90.043 | 52.8 | - | INFO |
| exec_pg_p95_ms | 59.900 | 95.125 | 58.8 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | 0.0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 7.833 | 45.6 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 17.029 | -20.4 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.063 | 80.0 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.133 | 77.3 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 97.156 | 44.4 | - | INFO |
| exec_redis_p95_ms | 94.536 | 139.067 | 47.1 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | 0.0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | -4.864 | -24.3 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | -25.205 | 52.5 | - | INFO |
| rtt_median_ms | 2.812 | 4.282 | 52.3 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 6.004 | 95.1 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.78 | -3.7 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.34 | 8.1 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | 8.1 | - | INFO |
| cpu_pct_redis | 0.47 | 0.47 | 0.0 | - | INFO |
| mem_pct_redis | 1.56 | 1.57 | 0.6 | - | INFO |

### Phase redis

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.98643277851883 | 59.986229861004254 | -0.0 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 87.020 | 35.3 | <= 77.155 | FAIL |
| pg_p95_ms | 81.300 | 121.674 | 49.7 | <= 97.560 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 78.287 | 28.7 | <= 73.004 | FAIL |
| redis_p95_ms | 78.003 | 87.119 | 11.7 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.062 | 21.6 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.177 | 124.1 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 76.740 | 30.2 | - | INFO |
| exec_pg_p95_ms | 59.900 | 89.150 | 48.8 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | 0.0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 10.280 | 91.1 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 32.524 | 52.0 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.038 | 8.6 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.075 | 0.0 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 78.147 | 16.2 | - | INFO |
| exec_redis_p95_ms | 94.536 | 119.459 | 26.4 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | 0.0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 0.140 | -102.2 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | -32.340 | 95.6 | - | INFO |
| rtt_median_ms | 2.812 | 3.299 | 17.3 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 5.234 | 70.0 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.79 | -2.5 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.40 | 9.0 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | 8.1 | - | INFO |
| cpu_pct_redis | 0.47 | 0.47 | 0.0 | - | INFO |
| mem_pct_redis | 1.56 | 1.67 | 7.1 | - | INFO |

### Phase kill

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.98643277851883 | 59.99940543589184 | 0.0 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 65.200 | 1.4 | <= 77.155 | PASS |
| pg_p95_ms | 81.300 | 81.537 | 0.3 | <= 97.560 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 61.547 | 1.2 | <= 73.004 | PASS |
| redis_p95_ms | 78.003 | 86.631 | 11.1 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.050 | -2.0 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.091 | 15.2 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 58.962 | 0.1 | - | INFO |
| exec_pg_p95_ms | 59.900 | 61.066 | 1.9 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | 0.0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 6.238 | 16.0 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 20.471 | -4.3 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.020 | -42.9 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.037 | -50.7 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 61.526 | -8.5 | - | INFO |
| exec_redis_p95_ms | 94.536 | 78.247 | -17.2 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | 0.0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 0.021 | -100.3 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | 8.384 | -150.7 | - | INFO |
| rtt_median_ms | 2.812 | 3.994 | 42.0 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 6.347 | 106.2 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.99 | 22.2 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.65 | 12.7 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | 8.1 | - | INFO |
| cpu_pct_redis | 0.47 | 0.46 | -2.1 | - | INFO |
| mem_pct_redis | 1.56 | 1.57 | 0.6 | - | INFO |

## Cross-tenant reachability (probe container on A's network rpg-t-isoa_default)

| probe | target | result | verdict |
|---|---|---|---|
| control | rpgt-isoa-redis:6379 | reachable | OK |
| A -> B | rpgt-isob-postgres:5432 (rpgt-isob-postgres) | REFUSED | PASS |
| A -> B | <network-address-3b44ed98>:5432 (rpgt-isob-postgres) | REFUSED | PASS |
| A -> B | rpgt-isob-postgres-game:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | <network-address-f356e805>:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | <network-address-dc943f47>:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | rpgt-isob-redis:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | <network-address-e4dd03fd>:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | <network-address-7f4aa10d>:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | rpgt-isob-gateway:8000 (rpgt-isob-gateway) | REFUSED | PASS |
| A -> B | <network-address-bf9fe322>:8000 (rpgt-isob-gateway) | REFUSED | PASS |
| A -> B | rpgt-isob-gameserver:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | <network-address-b0af1c91>:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | <network-address-c41d7c52>:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | rpgt-isob-nakama:7350 (rpgt-isob-nakama) | REFUSED | PASS |
| A -> B | <network-address-556505b6>:7350 (rpgt-isob-nakama) | REFUSED | PASS |
| A -> B | <network-address-536eb84a>:7350 (rpgt-isob-nakama) | REFUSED | PASS |

## Verdict: FAIL

FAIL: 10, NOT_MEASURED: 0. Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED: one run on one scratch host does not prove isolation under production load. Shared kernel, disk I/O and NIC are known gaps (docs/TENANT-ISOLATION.md).
