# Noisy-neighbour isolation run iso-live-20261215-r2

- run id: iso-live-20261215-r2
- git SHA: unknown
- host: Linux i-054541bfd868824be 7.0.0-1021-aws #22~24.04.1-Ubuntu SMP PREEMPT Wed Dec  2 14:32:18 UTC 2026 x86_64 x86_64 x86_64 GNU/Linux
- date: 2026-12-15T04:24:51Z
- tenant A (stressed): isoa (project rpg-t-isoa)
- tenant B (measured): isob (project rpg-t-isob)
- stress duration per phase: 30s, samples per measurement: 20
- tolerance: 20% **PROPOSAL, UNMEASURED** (no hardware run has set it), latency floor 10 ms **PROPOSAL, UNMEASURED**

## Expected values (written before any measurement)

1. Tenant B tick rate stays within 20% of its baseline (not lower).
2. Tenant B tick p50 and tick p99 stay within 20% of baseline, or within 10 ms of it, whichever is larger.
   Gateway TCP connect RTT median/p95 use the same rule, including process overhead; failed RTT probes do not exceed baseline. This is host loopback connect latency, not player WAN or gameplay RTT.
3. Tenant B Postgres and Redis probe latency (median and p95) stay within 20% of baseline, or within 10 ms of it, whichever is larger. Failed probes do not exceed the baseline count.
4. No container of tenant B is OOM-killed or restarted.
5. Every cross-tenant probe from tenant A to tenant B is refused (a control probe to A itself must be reachable).
6. Tenant B game server is still running after the kill -9 of tenant A game server.

A metric that cannot be read is NOT_MEASURED, never PASS.

## Static isolation check: PASS

## Baseline of tenant B

| metric | value |
|---|---|
| tick_rate_hz | 59.99138133820005 |
| tick_p50_ms | 0.500 |
| tick_p99_ms | 0.500 |
| pg_median_ms | 63.689 |
| pg_p95_ms | 78.048 |
| pg_failed_probes | 0 |
| redis_median_ms | 60.815 |
| redis_p95_ms | 81.970 |
| redis_failed_probes | 0 |
| rtt_median_ms | 2.793 |
| rtt_p95_ms | 2.973 |
| rtt_failed_probes | 0 |
| restarts_total | 0 |
| oom_killed_containers | 0 |
| gameserver_up | 1 |
| cpu_pct_gameserver | 0.76 |
| mem_pct_gameserver | 6.76 |
| cpu_pct_postgres-game | 5.03 |
| mem_pct_postgres-game | 5.35 |
| cpu_pct_redis | 0.45 |
| mem_pct_redis | 1.56 |
## Tenant B metrics (baseline vs stressed)

Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED.

### Phase cpu

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.99138133820005 | 59.99121561024698 | -0.0 | >= 47.993 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.689 | 90.894 | 42.7 | <= 76.427 | FAIL |
| pg_p95_ms | 78.048 | 136.728 | 75.2 | <= 93.658 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.815 | 80.523 | 32.4 | <= 72.978 | FAIL |
| redis_p95_ms | 81.970 | 85.353 | 4.1 | <= 98.364 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.793 | 3.700 | 32.5 | <= 12.793 | PASS |
| rtt_p95_ms | 2.973 | 3.848 | 29.4 | <= 12.973 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.76 | 0.54 | -28.9 | - | INFO |
| mem_pct_gameserver | 6.76 | 6.87 | 1.6 | - | INFO |
| cpu_pct_postgres-game | 5.03 | 0.02 | -99.6 | - | INFO |
| mem_pct_postgres-game | 5.35 | 5.60 | 4.7 | - | INFO |
| cpu_pct_redis | 0.45 | 4.51 | 902.2 | - | INFO |
| mem_pct_redis | 1.56 | 1.61 | 3.2 | - | INFO |

### Phase memory

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.99138133820005 | 60.01210021496796 | 0.0 | >= 47.993 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.689 | 64.787 | 1.7 | <= 76.427 | PASS |
| pg_p95_ms | 78.048 | 84.980 | 8.9 | <= 93.658 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.815 | 62.052 | 2.0 | <= 72.978 | PASS |
| redis_p95_ms | 81.970 | 78.416 | -4.3 | <= 98.364 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.793 | 2.996 | 7.3 | <= 12.793 | PASS |
| rtt_p95_ms | 2.973 | 3.098 | 4.2 | <= 12.973 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.76 | 0.96 | 26.3 | - | INFO |
| mem_pct_gameserver | 6.76 | 7.02 | 3.8 | - | INFO |
| cpu_pct_postgres-game | 5.03 | 0.02 | -99.6 | - | INFO |
| mem_pct_postgres-game | 5.35 | 5.71 | 6.7 | - | INFO |
| cpu_pct_redis | 0.45 | 3.88 | 762.2 | - | INFO |
| mem_pct_redis | 1.56 | 1.55 | -0.6 | - | INFO |

### Phase connections

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.99138133820005 | 59.993786863451064 | 0.0 | >= 47.993 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.689 | 64.719 | 1.6 | <= 76.427 | PASS |
| pg_p95_ms | 78.048 | 79.514 | 1.9 | <= 93.658 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.815 | 61.882 | 1.8 | <= 72.978 | PASS |
| redis_p95_ms | 81.970 | 82.026 | 0.1 | <= 98.364 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.793 | 2.833 | 1.4 | <= 12.793 | PASS |
| rtt_p95_ms | 2.973 | 2.937 | -1.2 | <= 12.973 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.76 | 0.81 | 6.6 | - | INFO |
| mem_pct_gameserver | 6.76 | 7.15 | 5.8 | - | INFO |
| cpu_pct_postgres-game | 5.03 | 0.03 | -99.4 | - | INFO |
| mem_pct_postgres-game | 5.35 | 5.72 | 6.9 | - | INFO |
| cpu_pct_redis | 0.45 | 3.85 | 755.6 | - | INFO |
| mem_pct_redis | 1.56 | 1.59 | 1.9 | - | INFO |

### Phase pgbench

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.99138133820005 | 59.984419466934405 | -0.0 | >= 47.993 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.689 | 99.162 | 55.7 | <= 76.427 | FAIL |
| pg_p95_ms | 78.048 | 198.319 | 154.1 | <= 93.658 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.815 | 92.649 | 52.3 | <= 72.978 | FAIL |
| redis_p95_ms | 81.970 | 146.550 | 78.8 | <= 98.364 | FAIL |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.793 | 4.505 | 61.3 | <= 12.793 | PASS |
| rtt_p95_ms | 2.973 | 5.358 | 80.2 | <= 12.973 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.76 | 0.78 | 2.6 | - | INFO |
| mem_pct_gameserver | 6.76 | 7.31 | 8.1 | - | INFO |
| cpu_pct_postgres-game | 5.03 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.35 | 5.72 | 6.9 | - | INFO |
| cpu_pct_redis | 0.45 | 0.52 | 15.6 | - | INFO |
| mem_pct_redis | 1.56 | 1.47 | -5.8 | - | INFO |

### Phase redis

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.99138133820005 | 59.99116305378481 | -0.0 | >= 47.993 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.689 | 84.913 | 33.3 | <= 76.427 | FAIL |
| pg_p95_ms | 78.048 | 95.241 | 22.0 | <= 93.658 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.815 | 82.648 | 35.9 | <= 72.978 | FAIL |
| redis_p95_ms | 81.970 | 119.682 | 46.0 | <= 98.364 | FAIL |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.793 | 3.644 | 30.5 | <= 12.793 | PASS |
| rtt_p95_ms | 2.973 | 4.070 | 36.9 | <= 12.973 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.76 | 0.72 | -5.3 | - | INFO |
| mem_pct_gameserver | 6.76 | 7.36 | 8.9 | - | INFO |
| cpu_pct_postgres-game | 5.03 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.35 | 5.72 | 6.9 | - | INFO |
| cpu_pct_redis | 0.45 | 0.46 | 2.2 | - | INFO |
| mem_pct_redis | 1.56 | 1.57 | 0.6 | - | INFO |

### Phase kill

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.99138133820005 | 59.99304932529127 | 0.0 | >= 47.993 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.689 | 63.534 | -0.2 | <= 76.427 | PASS |
| pg_p95_ms | 78.048 | 101.551 | 30.1 | <= 93.658 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.815 | 64.358 | 5.8 | <= 72.978 | PASS |
| redis_p95_ms | 81.970 | 78.698 | -4.0 | <= 98.364 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.793 | 2.885 | 3.3 | <= 12.793 | PASS |
| rtt_p95_ms | 2.973 | 3.056 | 2.8 | <= 12.973 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.76 | 0.96 | 26.3 | - | INFO |
| mem_pct_gameserver | 6.76 | 7.70 | 13.9 | - | INFO |
| cpu_pct_postgres-game | 5.03 | 0.10 | -98.0 | - | INFO |
| mem_pct_postgres-game | 5.35 | 5.79 | 8.2 | - | INFO |
| cpu_pct_redis | 0.45 | 0.49 | 8.9 | - | INFO |
| mem_pct_redis | 1.56 | 1.47 | -5.8 | - | INFO |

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

FAIL: 12, NOT_MEASURED: 0. Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED: one run on one scratch host does not prove isolation under production load. Shared kernel, disk I/O and NIC are known gaps (docs/TENANT-ISOLATION.md).
