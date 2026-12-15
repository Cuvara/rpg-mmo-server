# Noisy-neighbour isolation run iso-live-20261215

- run id: iso-live-20261215
- git SHA: unknown
- host: Linux i-054541bfd868824be 7.0.0-1021-aws #22~24.04.1-Ubuntu SMP PREEMPT Wed Dec  2 14:32:18 UTC 2026 x86_64 x86_64 x86_64 GNU/Linux
- date: 2026-12-15T04:19:05Z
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
| tick_rate_hz | 0 |
| tick_p50_ms | 0.500 |
| tick_p99_ms | 0.500 |
| pg_median_ms | 65.957 |
| pg_p95_ms | 103.838 |
| pg_failed_probes | 0 |
| redis_median_ms | 61.755 |
| redis_p95_ms | 115.571 |
| redis_failed_probes | 0 |
| rtt_median_ms | 2.828 |
| rtt_p95_ms | 3.318 |
| rtt_failed_probes | 0 |
| restarts_total | 0 |
| oom_killed_containers | 0 |
| gameserver_up | 1 |
| cpu_pct_gameserver | 0.78 |
| mem_pct_gameserver | 6.88 |
| cpu_pct_postgres-game | 0.03 |
| mem_pct_postgres-game | 5.28 |
| cpu_pct_redis | 0.45 |
| mem_pct_redis | 1.57 |
## Tenant B metrics (baseline vs stressed)

Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED.

### Phase cpu

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 0 | 59.98741447188412 | 100.0 | >= 0.000 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 65.957 | 90.294 | 36.9 | <= 79.148 | FAIL |
| pg_p95_ms | 103.838 | 136.722 | 31.7 | <= 124.606 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 61.755 | 85.309 | 38.1 | <= 74.106 | FAIL |
| redis_p95_ms | 115.571 | 116.150 | 0.5 | <= 138.685 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.828 | 3.969 | 40.3 | <= 12.828 | PASS |
| rtt_p95_ms | 3.318 | 4.410 | 32.9 | <= 13.318 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.78 | 0.61 | -21.8 | - | INFO |
| mem_pct_gameserver | 6.88 | 6.91 | 0.4 | - | INFO |
| cpu_pct_postgres-game | 0.03 | 0.02 | -33.3 | - | INFO |
| mem_pct_postgres-game | 5.28 | 5.60 | 6.1 | - | INFO |
| cpu_pct_redis | 0.45 | 0.49 | 8.9 | - | INFO |
| mem_pct_redis | 1.57 | 1.68 | 7.0 | - | INFO |

### Phase memory

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 0 | 59.9833421797196 | 100.0 | >= 0.000 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 65.957 | 62.656 | -5.0 | <= 79.148 | PASS |
| pg_p95_ms | 103.838 | 65.028 | -37.4 | <= 124.606 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 61.755 | 62.947 | 1.9 | <= 74.106 | PASS |
| redis_p95_ms | 115.571 | 89.860 | -22.2 | <= 138.685 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.828 | 2.856 | 1.0 | <= 12.828 | PASS |
| rtt_p95_ms | 3.318 | 2.999 | -9.6 | <= 13.318 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.78 | 0.70 | -10.3 | - | INFO |
| mem_pct_gameserver | 6.88 | 7.04 | 2.3 | - | INFO |
| cpu_pct_postgres-game | 0.03 | 0.02 | -33.3 | - | INFO |
| mem_pct_postgres-game | 5.28 | 5.72 | 8.3 | - | INFO |
| cpu_pct_redis | 0.45 | 0.48 | 6.7 | - | INFO |
| mem_pct_redis | 1.57 | 1.47 | -6.4 | - | INFO |

### Phase connections

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 0 | 60.01640550924613 | 100.0 | >= 0.000 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 65.957 | 61.668 | -6.5 | <= 79.148 | PASS |
| pg_p95_ms | 103.838 | 64.647 | -37.7 | <= 124.606 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 61.755 | 62.635 | 1.4 | <= 74.106 | PASS |
| redis_p95_ms | 115.571 | 95.326 | -17.5 | <= 138.685 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.828 | 2.849 | 0.7 | <= 12.828 | PASS |
| rtt_p95_ms | 3.318 | 3.063 | -7.7 | <= 13.318 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.78 | 0.76 | -2.6 | - | INFO |
| mem_pct_gameserver | 6.88 | 7.08 | 2.9 | - | INFO |
| cpu_pct_postgres-game | 0.03 | 0.02 | -33.3 | - | INFO |
| mem_pct_postgres-game | 5.28 | 5.72 | 8.3 | - | INFO |
| cpu_pct_redis | 0.45 | 0.47 | 4.4 | - | INFO |
| mem_pct_redis | 1.57 | 1.57 | 0.0 | - | INFO |

### Phase pgbench

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 0 | 59.98551601628225 | 100.0 | >= 0.000 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 65.957 | 98.496 | 49.3 | <= 79.148 | FAIL |
| pg_p95_ms | 103.838 | 103.050 | -0.8 | <= 124.606 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 61.755 | 96.159 | 55.7 | <= 74.106 | FAIL |
| redis_p95_ms | 115.571 | 125.006 | 8.2 | <= 138.685 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.828 | 4.173 | 47.6 | <= 12.828 | PASS |
| rtt_p95_ms | 3.318 | 6.045 | 82.2 | <= 13.318 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.78 | 0.64 | -17.9 | - | INFO |
| mem_pct_gameserver | 6.88 | 7.32 | 6.4 | - | INFO |
| cpu_pct_postgres-game | 0.03 | 0.00 | -100.0 | - | INFO |
| mem_pct_postgres-game | 5.28 | 5.72 | 8.3 | - | INFO |
| cpu_pct_redis | 0.45 | 0.56 | 24.4 | - | INFO |
| mem_pct_redis | 1.57 | 1.57 | 0.0 | - | INFO |

### Phase redis

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 0 | 60.01021653602485 | 100.0 | >= 0.000 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 65.957 | 86.651 | 31.4 | <= 79.148 | FAIL |
| pg_p95_ms | 103.838 | 127.573 | 22.9 | <= 124.606 | FAIL |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 61.755 | 80.237 | 29.9 | <= 74.106 | FAIL |
| redis_p95_ms | 115.571 | 104.973 | -9.2 | <= 138.685 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.828 | 3.720 | 31.5 | <= 12.828 | PASS |
| rtt_p95_ms | 3.318 | 5.221 | 57.4 | <= 13.318 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.78 | 0.74 | -5.1 | - | INFO |
| mem_pct_gameserver | 6.88 | 7.46 | 8.4 | - | INFO |
| cpu_pct_postgres-game | 0.03 | 3.33 | 11000.0 | - | INFO |
| mem_pct_postgres-game | 5.28 | 6.53 | 23.7 | - | INFO |
| cpu_pct_redis | 0.45 | 0.52 | 15.6 | - | INFO |
| mem_pct_redis | 1.57 | 1.66 | 5.7 | - | INFO |

### Phase kill

| metric | baseline | stressed | delta % | limit | verdict |
|---|---|---|---|---|---|
| tick_rate_hz | 0 | 60.00884488714603 | 100.0 | >= 0.000 | PASS |
| tick_p50_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | 0.0 | <= 10.500 | PASS |
| pg_median_ms | 65.957 | 63.133 | -4.3 | <= 79.148 | PASS |
| pg_p95_ms | 103.838 | 64.508 | -37.9 | <= 124.606 | PASS |
| pg_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| redis_median_ms | 61.755 | 61.364 | -0.6 | <= 74.106 | PASS |
| redis_p95_ms | 115.571 | 77.359 | -33.1 | <= 138.685 | PASS |
| redis_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| rtt_median_ms | 2.828 | 2.826 | -0.1 | <= 12.828 | PASS |
| rtt_p95_ms | 3.318 | 3.062 | -7.7 | <= 13.318 | PASS |
| rtt_failed_probes | 0 | 0 | 0.0 | <= 0 | PASS |
| restarts_total | 0 | 0 | 0.0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | 0.0 | == 0 | PASS |
| gameserver_up | 1 | 1 | 0.0 | == 1 | PASS |
| cpu_pct_gameserver | 0.78 | 1.07 | 37.2 | - | INFO |
| mem_pct_gameserver | 6.88 | 7.60 | 10.5 | - | INFO |
| cpu_pct_postgres-game | 0.03 | 2.95 | 9733.3 | - | INFO |
| mem_pct_postgres-game | 5.28 | 6.48 | 22.7 | - | INFO |
| cpu_pct_redis | 0.45 | 0.45 | 0.0 | - | INFO |
| mem_pct_redis | 1.57 | 1.66 | 5.7 | - | INFO |

## Cross-tenant reachability (probe container on A's network rpg-t-isoa_default)

| probe | target | result | verdict |
|---|---|---|---|
| control | rpgt-isoa-redis:6379 | reachable | OK |
| A -> B | rpgt-isob-postgres:5432 (rpgt-isob-postgres) | REFUSED | PASS |
| A -> B | <network-address-dc943f47>:5432 (rpgt-isob-postgres) | REFUSED | PASS |
| A -> B | rpgt-isob-postgres-game:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | <network-address-7f4aa10d>:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | <network-address-c41d7c52>:5432 (rpgt-isob-postgres-game) | REFUSED | PASS |
| A -> B | rpgt-isob-redis:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | <network-address-536eb84a>:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | <network-address-baab4746>:6379 (rpgt-isob-redis) | REFUSED | PASS |
| A -> B | rpgt-isob-gateway:8000 (rpgt-isob-gateway) | REFUSED | PASS |
| A -> B | <network-address-ef8cd04d>:8000 (rpgt-isob-gateway) | REFUSED | PASS |
| A -> B | rpgt-isob-gameserver:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | <network-address-b6dffbea>:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | <network-address-3b44ed98>:9101 (rpgt-isob-gameserver) | REFUSED | PASS |
| A -> B | rpgt-isob-nakama:7350 (rpgt-isob-nakama) | REFUSED | PASS |
| A -> B | <network-address-b0af1c91>:7350 (rpgt-isob-nakama) | REFUSED | PASS |
| A -> B | <network-address-a49ec596>:7350 (rpgt-isob-nakama) | REFUSED | PASS |

## Verdict: FAIL

FAIL: 8, NOT_MEASURED: 0. Tolerance 20% and floor 10 ms are a PROPOSAL, UNMEASURED: one run on one scratch host does not prove isolation under production load. Shared kernel, disk I/O and NIC are known gaps (docs/TENANT-ISOLATION.md).
