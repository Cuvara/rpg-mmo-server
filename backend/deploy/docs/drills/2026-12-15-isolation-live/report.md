# Noisy-neighbour isolation run iso-live-20261215-r3

- run id: iso-live-20261215-r3
- git SHA: unknown
- host: Linux i-054541bfd868824be 7.0.0-1021-aws #22~24.04.1-Ubuntu SMP PREEMPT Wed Dec  2 14:32:18 UTC 2026 x86_64 x86_64 x86_64 GNU/Linux
- date: 2026-12-15T04:30:52Z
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
| tick_rate_hz | 59.984102413337396 |
| tick_p50_ms | 0.500 |
| tick_p99_ms | 0.500 |
| pg_median_ms | 63.047 |
| pg_p95_ms | 86.706 |
| pg_failed_probes | 0 |
| redis_median_ms | 60.831 |
| redis_p95_ms | 72.580 |
| redis_failed_probes | 0 |
| rtt_median_ms | 2.839 |
| rtt_p95_ms | 3.078 |
| rtt_failed_probes | 0 |
| restarts_total | 0 |
| oom_killed_containers | 0 |
| gameserver_up | 1 |
| cpu_pct_gameserver | 0.82 |
| mem_pct_gameserver | 6.77 |
| cpu_pct_postgres-game | 4.99 |
| mem_pct_postgres-game | 5.37 |
| cpu_pct_redis | 0.45 |
| mem_pct_redis | 1.66 |
## Tenant B metrics (baseline vs stressed)

Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED.

### Phase cpu

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.984102413337396 | 60.01679878133995 | 0.1 | >= 47.987 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.047 | 89.374 | 41.8 | <= 75.656 | FAIL |
| pg_p95_ms | 86.706 | 143.164 | 65.1 | <= 104.047 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.831 | 79.434 | 30.6 | <= 72.997 | FAIL |
| redis_p95_ms | 72.580 | 82.832 | 14.1 | <= 87.096 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.839 | 3.777 | 33.0 | <= 12.839 | PASS |
| rtt_p95_ms | 3.078 | 3.932 | 27.7 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.82 | 0.50 | -39.0 | - | INFO |
| mem_pct_gameserver | 6.77 | 6.88 | 1.6 | - | INFO |
| cpu_pct_postgres-game | 4.99 | 0.02 | -99.6 | - | INFO |
| mem_pct_postgres-game | 5.37 | 5.62 | 4.7 | - | INFO |
| cpu_pct_redis | 0.45 | 4.30 | 855.6 | - | INFO |
| mem_pct_redis | 1.66 | 1.57 | -5.4 | - | INFO |

### Phase memory

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.984102413337396 | 60.02733709423452 | 0.1 | >= 47.987 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.047 | 64.379 | 2.1 | <= 75.656 | PASS |
| pg_p95_ms | 86.706 | 65.477 | -24.5 | <= 104.047 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.831 | 62.115 | 2.1 | <= 72.997 | PASS |
| redis_p95_ms | 72.580 | 78.891 | 8.7 | <= 87.096 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.839 | 2.867 | 1.0 | <= 12.839 | PASS |
| rtt_p95_ms | 3.078 | 2.988 | -2.9 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.82 | 0.79 | -3.7 | - | INFO |
| mem_pct_gameserver | 6.77 | 7.02 | 3.7 | - | INFO |
| cpu_pct_postgres-game | 4.99 | 0.02 | -99.6 | - | INFO |
| mem_pct_postgres-game | 5.37 | 5.71 | 6.3 | - | INFO |
| cpu_pct_redis | 0.45 | 0.47 | 4.4 | - | INFO |
| mem_pct_redis | 1.66 | 1.66 | 0.0 | - | INFO |

### Phase connections

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.984102413337396 | 60.02858281310909 | 0.1 | >= 47.987 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.047 | 64.355 | 2.1 | <= 75.656 | PASS |
| pg_p95_ms | 86.706 | 66.103 | -23.8 | <= 104.047 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.831 | 60.739 | -0.2 | <= 72.997 | PASS |
| redis_p95_ms | 72.580 | 78.198 | 7.7 | <= 87.096 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.839 | 2.853 | 0.5 | <= 12.839 | PASS |
| rtt_p95_ms | 3.078 | 3.056 | -0.7 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.82 | 0.75 | -8.5 | - | INFO |
| mem_pct_gameserver | 6.77 | 7.16 | 5.8 | - | INFO |
| cpu_pct_postgres-game | 4.99 | 0.02 | -99.6 | - | INFO |
| mem_pct_postgres-game | 5.37 | 5.72 | 6.5 | - | INFO |
| cpu_pct_redis | 0.45 | 4.40 | 877.8 | - | INFO |
| mem_pct_redis | 1.66 | 1.66 | 0.0 | - | INFO |

### Phase pgbench

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.984102413337396 | 60.01526257566446 | 0.1 | >= 47.987 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.047 | 96.215 | 52.6 | <= 75.656 | FAIL |
| pg_p95_ms | 86.706 | 104.463 | 20.5 | <= 104.047 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.831 | 94.903 | 56.0 | <= 72.997 | FAIL |
| redis_p95_ms | 72.580 | 135.749 | 87.0 | <= 87.096 | FAIL |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.839 | 4.236 | 49.2 | <= 12.839 | PASS |
| rtt_p95_ms | 3.078 | 7.983 | 159.4 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.82 | 0.86 | 4.9 | - | INFO |
| mem_pct_gameserver | 6.77 | 7.32 | 8.1 | - | INFO |
| cpu_pct_postgres-game | 4.99 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.37 | 5.72 | 6.5 | - | INFO |
| cpu_pct_redis | 0.45 | 0.47 | 4.4 | - | INFO |
| mem_pct_redis | 1.66 | 1.47 | -11.4 | - | INFO |

### Phase redis

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.984102413337396 | 60.013846940346504 | 0.0 | >= 47.987 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.047 | 81.767 | 29.7 | <= 75.656 | FAIL |
| pg_p95_ms | 86.706 | 89.516 | 3.2 | <= 104.047 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.831 | 85.768 | 41.0 | <= 72.997 | FAIL |
| redis_p95_ms | 72.580 | 128.308 | 76.8 | <= 87.096 | FAIL |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.839 | 2.990 | 5.3 | <= 12.839 | PASS |
| rtt_p95_ms | 3.078 | 5.932 | 92.7 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.82 | 0.76 | -7.3 | - | INFO |
| mem_pct_gameserver | 6.77 | 7.47 | 10.3 | - | INFO |
| cpu_pct_postgres-game | 4.99 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.37 | 5.72 | 6.5 | - | INFO |
| cpu_pct_redis | 0.45 | 0.52 | 15.6 | - | INFO |
| mem_pct_redis | 1.66 | 1.56 | -6.0 | - | INFO |

### Phase kill

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 59.984102413337396 | 60.01550494122209 | 0.1 | >= 47.987 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 63.047 | 62.501 | -0.9 | <= 75.656 | PASS |
| pg_p95_ms | 86.706 | 74.604 | -14.0 | <= 104.047 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 60.831 | 65.846 | 8.2 | <= 72.997 | PASS |
| redis_p95_ms | 72.580 | 80.966 | 11.6 | <= 87.096 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.839 | 2.909 | 2.5 | <= 12.839 | PASS |
| rtt_p95_ms | 3.078 | 5.206 | 69.1 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.82 | 0.82 | 0.0 | - | INFO |
| mem_pct_gameserver | 6.77 | 7.60 | 12.3 | - | INFO |
| cpu_pct_postgres-game | 4.99 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.37 | 5.72 | 6.5 | - | INFO |
| cpu_pct_redis | 0.45 | 0.46 | 2.2 | - | INFO |
| mem_pct_redis | 1.66 | 1.57 | -5.4 | - | INFO |

## Cross-tenant reachability (probe container on A's network rpg-t-isoa_default)

| probe | target | result | verdict |
|---|---|---|---|
| control | rpgt-isoa-redis:6379 | reachable | OK |
| A -> B | rpgt-isob-postgres:5432 (rpgt-isob-postgres) | REFUSED | PASS |
| A -> B | <network-address-c41d7c52>:5432 (rpgt-isob-postgres) | REFUSED | PASS |
| A -> B | rpgt-isob-postgres-game:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | <network-address-baab4746>:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | <network-address-3b44ed98>:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | rpgt-isob-redis:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | <network-address-a49ec596>:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | <network-address-f356e805>:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | rpgt-isob-gateway:8000 (rpgt-isob-gateway) | REFUSED | PASS |
| A -> B | <network-address-4f1b1a9e>:8000 (rpgt-isob-gateway) | REFUSED | PASS |
| A -> B | rpgt-isob-gameserver:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | <network-address-556505b6>:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | <network-address-dc943f47>:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | rpgt-isob-nakama:7350 (rpgt-isob-nakama) | REFUSED | PASS |
| A -> B | <network-address-b6dffbea>:7350 (rpgt-isob-nakama) | REFUSED | PASS |
| A -> B | <network-address-e4dd03fd>:7350 (rpgt-isob-nakama) | REFUSED | PASS |

## Verdict: FAIL

FAIL: 10, NOT_MEASURED: 0. Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED: one run on one scratch host does not prove isolation under production load. Shared kernel, disk I/O and NIC are known gaps (docs/TENANT-ISOLATION.md).
