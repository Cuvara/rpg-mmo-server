# Tenant isolation r4, 2026-12-15

## 1. Plan and thresholds (written before measurement)

Plan `s4-d-isolation-r4`, run id `iso-r4-20261215-r1`. Input revision
`bcf270f160c88f3632f621d10a77e1bb86c65503` plus the uncommitted isolation
harness changes in this worktree. H-S4-1 authorizes the dedicated AWS drill.
The shared `rpg-test` VM is read through EC2 metadata only and is not changed.

Use Ubuntu AMI `ami-02929a2256f3ab695`, `m7i-flex.large`, region
`ap-southeast-2`, the source subnet and a throwaway drill-only key pair. Require IMDSv2,
30 GiB gp3 DeleteOnTermination, and a new security group permitting only SSH
from the operator /32. Instance and root volume tags:
`Name=rpg-mmo-isolation-r4`, `purpose=s4-d-isolation-r4`.
Build gateway/game-server locally and start tenants with `--build-plugin`.
Tenants: `isoa` stressed, `isob` measured, sealed, default resource limits.
Phases: cpu, memory, connections, pgbench, redis, kill; duration 30 s,
20 samples per phase and baseline. B's baseline is measured with A idle.

Thresholds are fixed before measurement: tolerance 20%, latency floor 10 ms.
For every latency median/p95 and tick p50/p99, upper bound is
`max(r4 baseline * 1.2, r4 baseline + 10 ms)`. Tick rate lower bound is
`r4 baseline * 0.8`. Failed probes and restarts must not increase; OOM count
must be zero; B game server must remain up; cross-tenant targets must refuse
connections with a working A-to-A control. Missing values are NOT_MEASURED.
Exec-only controls and old-probe minus exec-control are INFO. Subtracting
independent percentiles is descriptive and does not estimate paired SQL time.

**Closing rule:** condition 9 can close only when every persistent in-container
B latency median and p95 is PASS in every phase; any missing or failing inner
metric leaves it OPEN. r4 judges its own A-idle baseline, never r3's baseline.
This is intended: r3 has no inner metrics to baseline against, and r3 used the
same same-run rule. The r3 numbers are reference only.

| Reference only: r3 baseline | Value |
|---|---:|
| Tick Hz | 59.984 |
| Tick p50 / p99 ms | 0.500 / 0.500 |
| Postgres exec median / p95 ms | 63.047 / 86.706 |
| Redis exec median / p95 ms | 60.831 / 72.580 |
| Gateway TCP RTT median / p95 ms | 2.839 / 3.078 |

Each phase runs one persistent psql connection inside B game Postgres with
`\\timing`; SQL timing excludes docker-exec and psql startup. Redis uses one
stdlib Python RESP connection in a `python:3.12-alpine` sidecar sharing B Redis's
network namespace; authentication and process startup occur outside the timers.
This choice supplies precise per-PING samples without adding runtimes to tenant
images. The old docker-exec probes stay unchanged. Both B database containers
also receive 20 separately timed `docker exec <container> true` controls.

CPU limits are supported: provision copies `*_CPU_LIMIT` from the env template,
and compose consumes those keys. No tenant I/O-limit setting was found; do not
change tenant scripts. The optional second arm with explicit CPU limits on A was
not run. The spec makes it optional and the closing rule does not need it, so the
run kept r3's default limits for comparability. It is a follow-up, not a result.
The finding stays: no tenant I/O-limit setting exists.

Cleanup, also on failure: stop tenants, compose down with volumes, deprovision
both, terminate the dedicated instance, delete the new group; verify zero live
instances and zero EBS volumes with the purpose tag and InvalidGroup.NotFound.
Delete the temporary EC2 key pair and verify InvalidKeyPair.NotFound; delete
the local private key. Deviation from r3: the existing source key is unavailable
on this PC, so the coordinator authorized a tagged throwaway ed25519 key held
only in a new temporary directory outside the repository, referred to as `<key>`.

## 2. Results

Run `iso-r4-20261215-r1`, 2026-12-15 UTC, dedicated instance
`i-083ef2c7c27a9bc97`, `m7i-flex.large`, security group
`sg-0984bfea7c75d8401`. The raw report date is 2026-12-15T06:54:02Z.

**Closing-rule verdict: PASS; condition 9 can be CLOSED by the task lead.** All 24
inner latency metric/phase checks passed (four metrics in each of six phases),
with zero failed inner probes and zero NOT_MEASURED values. The unchanged
exec-probe harness verdict remains **FAIL**, exit 1: its ten latency FAILs
are retained rather than relabelled. These are different declared judging paths.

Metric totals: 116 PASS, 10 FAIL, 96 INFO,
0 NOT_MEASURED. Cross-tenant probes: 16 PASS; A Redis control reachable.
All phases: zero B restarts, zero OOM containers, B game server up.

### r3 versus r4 (old probes retained)

Latency cells are median / p95 in ms; tick cells are Hz and p50 / p99 ms.
r3 numbers are reference only; each run uses its own baseline.

| Phase | r3 PG | r4 PG | r3 Redis | r4 Redis | r3 tick Hz; p50/p99 | r4 tick Hz; p50/p99 | r3 RTT | r4 RTT |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| baseline | 63.047 / 86.706 | 64.296 / 81.300 | 60.831 / 72.580 | 60.837 / 78.003 | 59.984; 0.500 / 0.500 | 59.986; 0.500 / 0.500 | 2.839 / 3.078 | 2.812 / 3.078 |
| cpu | 89.374 / 143.164 | 86.106 / 105.975 | 79.434 / 82.832 | 80.398 / 89.323 | 60.017; 0.500 / 0.500 | 59.993; 0.500 / 0.500 | 3.777 / 3.932 | 3.670 / 3.841 |
| memory | 64.379 / 65.477 | 63.710 / 65.877 | 62.115 / 78.891 | 61.144 / 76.934 | 60.027; 0.500 / 0.500 | 59.987; 0.500 / 0.500 | 2.867 / 2.988 | 2.909 / 3.085 |
| connections | 64.355 / 66.103 | 64.468 / 94.223 | 60.739 / 78.198 | 61.695 / 81.573 | 60.029; 0.500 / 0.500 | 59.971; 0.500 / 0.500 | 2.853 / 3.056 | 3.083 / 4.989 |
| pgbench | 96.215 / 104.463 | 97.876 / 112.154 | 94.903 / 135.749 | 92.292 / 113.862 | 60.015; 0.500 / 0.500 | 59.998; 0.500 / 0.500 | 4.236 / 7.983 | 4.282 / 6.004 |
| redis | 81.767 / 89.516 | 87.020 / 121.674 | 85.768 / 128.308 | 78.287 / 87.119 | 60.014; 0.500 / 0.500 | 59.986; 0.500 / 0.500 | 2.990 / 5.932 | 3.299 / 5.234 |
| kill | 62.501 / 74.604 | 65.200 / 81.537 | 65.846 / 80.966 | 61.547 / 86.631 | 60.016; 0.500 / 0.500 | 59.999; 0.500 / 0.500 | 2.909 / 5.206 | 3.994 / 6.347 |

### Inner B latencies and exec-only controls

All cells are median / p95 in ms. r3 did not measure inner or control metrics.
Exec controls and differences are INFO. Inner latency bounds (median/p95) are
Postgres 10.051 / 10.079 ms and
Redis 10.035 / 10.075 ms.

| Phase | PG inner | Redis inner | Exec PG | Exec Redis | PG old minus exec | Redis old minus exec | Inner verdict |
|---|---:|---:|---:|---:|---:|---:|---|
| baseline | 0.051 / 0.079 | 0.035 / 0.075 | 58.918 / 59.900 | 67.262 / 94.536 | 5.378 / 21.400 | -6.425 / -16.533 | control |
| cpu | 0.030 / 0.067 | 0.042 / 0.092 | 83.801 / 142.314 | 79.311 / 83.443 | 2.305 / -36.339 | 1.087 / 5.880 | 4/4 PASS |
| memory | 0.052 / 0.107 | 0.020 / 0.028 | 59.428 / 89.971 | 59.301 / 74.433 | 4.282 / -24.094 | 1.843 / 2.501 | 4/4 PASS |
| connections | 0.043 / 0.072 | 0.038 / 0.091 | 59.605 / 69.741 | 69.836 / 98.555 | 4.863 / 24.482 | -8.141 / -16.982 | 4/4 PASS |
| pgbench | 0.086 / 0.124 | 0.063 / 0.133 | 90.043 / 95.125 | 97.156 / 139.067 | 7.833 / 17.029 | -4.864 / -25.205 | 4/4 PASS |
| redis | 0.062 / 0.177 | 0.038 / 0.075 | 76.740 / 89.150 | 78.147 / 119.459 | 10.280 / 32.524 | 0.140 / -32.340 | 4/4 PASS |
| kill | 0.050 / 0.091 | 0.020 / 0.037 | 58.962 / 61.066 | 61.526 / 78.247 | 6.238 / 20.471 | 0.021 / 8.384 | 4/4 PASS |

### Attribution and limits

The new measurements support exec/process-start contention as the cause of the
old trivial-query FAILs in this run. B Postgres inner p95 peaks at 0.177 ms
and Redis inner p95 at 0.133 ms; both stay far inside the declared roughly
10 ms bounds. Meanwhile exec-only median rises from 58.918 ms to 83.801 /
90.043 / 76.740 ms in CPU / pgbench / Redis phases for Postgres, and from
67.262 ms to 79.311 / 97.156 / 78.147 ms for Redis. Those shared exec increases
track the old-probe increases while actual persistent query roundtrips stay small.

The controls explain the common path and much of the old latency movement;
they do not permit exact subtraction of daemon overhead from each old query.
The independently sampled percentile differences include client startup and
scheduling variation and can be negative. They are INFO, not corrected service
latency estimates. The persistent probes supply the direct closing-rule evidence.

The queries are trivial and B is otherwise idle; 20 inner samples per phase
are short bursts, not a sustained loaded-B workload or a density/capacity test.
Postgres uses a Unix socket in its container; Redis uses loopback in its network
namespace. Sidecar scheduling is on the shared host. Shared kernel, disk I/O,
NIC, Docker daemon, memory overcommit and CPU-quota limits remain architectural
gaps. Tick and loopback gateway RTT passed; WAN/player gameplay is unmeasured.
The optional CPU-limit arm on A was not run (optional, not needed for the closing
rule; follow-up); no tenant I/O-limit setting exists.
No tenant scripts were changed, and no D3 tenant-count decision is inferred.

All 14 inner probe batches (two services, baseline plus six phases) contain
exactly 20 valid timing samples. A retained-evidence privacy scan covered 61
files and found zero numeric IP addresses, operator paths, 12-digit account-like
values, private-key blocks or secret assignments. Log line endings and trailing
terminal whitespace are normalized; numeric samples and judgments are unchanged.

### Per-metric judging, same-run baseline and limits

The following tables include every metric with a judgment or INFO status.
Raw timing output, paired histogram scrapes and machine-readable results are
in [the evidence directory](2026-12-15-isolation-r4/report.tsv).

#### cpu

| Metric | Baseline | Stressed | Limit | Verdict |
|---|---:|---:|---|---|
| tick_rate_hz | 59.98643277851883 | 59.993372021505394 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 86.106 | <= 77.155 | FAIL |
| pg_p95_ms | 81.300 | 105.975 | <= 97.560 | FAIL |
| pg_failed_probes | 0 | 0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 80.398 | <= 73.004 | FAIL |
| redis_p95_ms | 78.003 | 89.323 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.030 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.067 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 83.801 | - | INFO |
| exec_pg_p95_ms | 59.900 | 142.314 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 2.305 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | -36.339 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.042 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.092 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 79.311 | - | INFO |
| exec_redis_p95_ms | 94.536 | 83.443 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 1.087 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | 5.880 | - | INFO |
| rtt_median_ms | 2.812 | 3.670 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 3.841 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | <= 0 | PASS |
| restarts_total | 0 | 0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | == 0 | PASS |
| gameserver_up | 1 | 1 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.54 | - | INFO |
| mem_pct_gameserver | 6.79 | 6.91 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 4.34 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.65 | - | INFO |
| cpu_pct_redis | 0.47 | 0.50 | - | INFO |
| mem_pct_redis | 1.56 | 1.60 | - | INFO |

#### memory

| Metric | Baseline | Stressed | Limit | Verdict |
|---|---:|---:|---|---|
| tick_rate_hz | 59.98643277851883 | 59.98708442080169 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 63.710 | <= 77.155 | PASS |
| pg_p95_ms | 81.300 | 65.877 | <= 97.560 | PASS |
| pg_failed_probes | 0 | 0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 61.144 | <= 73.004 | PASS |
| redis_p95_ms | 78.003 | 76.934 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.052 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.107 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 59.428 | - | INFO |
| exec_pg_p95_ms | 59.900 | 89.971 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 4.282 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | -24.094 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.020 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.028 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 59.301 | - | INFO |
| exec_redis_p95_ms | 94.536 | 74.433 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 1.843 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | 2.501 | - | INFO |
| rtt_median_ms | 2.812 | 2.909 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 3.085 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | <= 0 | PASS |
| restarts_total | 0 | 0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | == 0 | PASS |
| gameserver_up | 1 | 1 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.84 | - | INFO |
| mem_pct_gameserver | 6.79 | 6.96 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.02 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | - | INFO |
| cpu_pct_redis | 0.47 | 0.48 | - | INFO |
| mem_pct_redis | 1.56 | 1.66 | - | INFO |

#### connections

| Metric | Baseline | Stressed | Limit | Verdict |
|---|---:|---:|---|---|
| tick_rate_hz | 59.98643277851883 | 59.97130466027527 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 64.468 | <= 77.155 | PASS |
| pg_p95_ms | 81.300 | 94.223 | <= 97.560 | PASS |
| pg_failed_probes | 0 | 0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 61.695 | <= 73.004 | PASS |
| redis_p95_ms | 78.003 | 81.573 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.043 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.072 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 59.605 | - | INFO |
| exec_pg_p95_ms | 59.900 | 69.741 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 4.863 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 24.482 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.038 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.091 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 69.836 | - | INFO |
| exec_redis_p95_ms | 94.536 | 98.555 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | -8.141 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | -16.982 | - | INFO |
| rtt_median_ms | 2.812 | 3.083 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 4.989 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | <= 0 | PASS |
| restarts_total | 0 | 0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | == 0 | PASS |
| gameserver_up | 1 | 1 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.78 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.19 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | - | INFO |
| cpu_pct_redis | 0.47 | 0.43 | - | INFO |
| mem_pct_redis | 1.56 | 1.67 | - | INFO |

#### pgbench

| Metric | Baseline | Stressed | Limit | Verdict |
|---|---:|---:|---|---|
| tick_rate_hz | 59.98643277851883 | 59.99818094440727 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 97.876 | <= 77.155 | FAIL |
| pg_p95_ms | 81.300 | 112.154 | <= 97.560 | FAIL |
| pg_failed_probes | 0 | 0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 92.292 | <= 73.004 | FAIL |
| redis_p95_ms | 78.003 | 113.862 | <= 93.604 | FAIL |
| redis_failed_probes | 0 | 0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.086 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.124 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 90.043 | - | INFO |
| exec_pg_p95_ms | 59.900 | 95.125 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 7.833 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 17.029 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.063 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.133 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 97.156 | - | INFO |
| exec_redis_p95_ms | 94.536 | 139.067 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | -4.864 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | -25.205 | - | INFO |
| rtt_median_ms | 2.812 | 4.282 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 6.004 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | <= 0 | PASS |
| restarts_total | 0 | 0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | == 0 | PASS |
| gameserver_up | 1 | 1 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.78 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.34 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | - | INFO |
| cpu_pct_redis | 0.47 | 0.47 | - | INFO |
| mem_pct_redis | 1.56 | 1.57 | - | INFO |

#### redis

| Metric | Baseline | Stressed | Limit | Verdict |
|---|---:|---:|---|---|
| tick_rate_hz | 59.98643277851883 | 59.986229861004254 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 87.020 | <= 77.155 | FAIL |
| pg_p95_ms | 81.300 | 121.674 | <= 97.560 | FAIL |
| pg_failed_probes | 0 | 0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 78.287 | <= 73.004 | FAIL |
| redis_p95_ms | 78.003 | 87.119 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.062 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.177 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 76.740 | - | INFO |
| exec_pg_p95_ms | 59.900 | 89.150 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 10.280 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 32.524 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.038 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.075 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 78.147 | - | INFO |
| exec_redis_p95_ms | 94.536 | 119.459 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 0.140 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | -32.340 | - | INFO |
| rtt_median_ms | 2.812 | 3.299 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 5.234 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | <= 0 | PASS |
| restarts_total | 0 | 0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | == 0 | PASS |
| gameserver_up | 1 | 1 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.79 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.40 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | - | INFO |
| cpu_pct_redis | 0.47 | 0.47 | - | INFO |
| mem_pct_redis | 1.56 | 1.67 | - | INFO |

#### kill

| Metric | Baseline | Stressed | Limit | Verdict |
|---|---:|---:|---|---|
| tick_rate_hz | 59.98643277851883 | 59.99940543589184 | >= 47.989 | PASS |
| tick_p50_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| tick_p99_ms | 0.500 | 0.500 | <= 10.500 | PASS |
| pg_median_ms | 64.296 | 65.200 | <= 77.155 | PASS |
| pg_p95_ms | 81.300 | 81.537 | <= 97.560 | PASS |
| pg_failed_probes | 0 | 0 | <= 0 | PASS |
| redis_median_ms | 60.837 | 61.547 | <= 73.004 | PASS |
| redis_p95_ms | 78.003 | 86.631 | <= 93.604 | PASS |
| redis_failed_probes | 0 | 0 | <= 0 | PASS |
| pg_inner_median_ms | 0.051 | 0.050 | <= 10.051 | PASS |
| pg_inner_p95_ms | 0.079 | 0.091 | <= 10.079 | PASS |
| pg_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_pg_median_ms | 58.918 | 58.962 | - | INFO |
| exec_pg_p95_ms | 59.900 | 61.066 | - | INFO |
| exec_pg_failed_probes | 0 | 0 | - | INFO |
| pg_minus_exec_median_ms | 5.378 | 6.238 | - | INFO |
| pg_minus_exec_p95_ms | 21.400 | 20.471 | - | INFO |
| redis_inner_median_ms | 0.035 | 0.020 | <= 10.035 | PASS |
| redis_inner_p95_ms | 0.075 | 0.037 | <= 10.075 | PASS |
| redis_inner_failed_probes | 0 | 0 | <= 0 | PASS |
| exec_redis_median_ms | 67.262 | 61.526 | - | INFO |
| exec_redis_p95_ms | 94.536 | 78.247 | - | INFO |
| exec_redis_failed_probes | 0 | 0 | - | INFO |
| redis_minus_exec_median_ms | -6.425 | 0.021 | - | INFO |
| redis_minus_exec_p95_ms | -16.533 | 8.384 | - | INFO |
| rtt_median_ms | 2.812 | 3.994 | <= 12.812 | PASS |
| rtt_p95_ms | 3.078 | 6.347 | <= 13.078 | PASS |
| rtt_failed_probes | 0 | 0 | <= 0 | PASS |
| restarts_total | 0 | 0 | <= 0 | PASS |
| oom_killed_containers | 0 | 0 | == 0 | PASS |
| gameserver_up | 1 | 1 | == 1 | PASS |
| cpu_pct_gameserver | 0.81 | 0.99 | - | INFO |
| mem_pct_gameserver | 6.79 | 7.65 | - | INFO |
| cpu_pct_postgres-game | 0.02 | 0.00 | - | INFO |
| mem_pct_postgres-game | 5.29 | 5.72 | - | INFO |
| cpu_pct_redis | 0.47 | 0.46 | - | INFO |
| mem_pct_redis | 1.56 | 1.57 | - | INFO |

### Probe table

| Target from A default network | By service name | By each B IP | Verdict |
|---|---|---|---|
| A Redis control | reachable | not applicable | OK |
| B Postgres :5432 | refused | 1/1 refused | PASS |
| B game Postgres :5432 | refused | 2/2 refused | PASS |
| B Redis :6379 | refused | 2/2 refused | PASS |
| B gateway :8000 | refused | 1/1 refused | PASS |
| B game server :9101 | refused | 2/2 refused | PASS |
| B Nakama :7350 | refused | 2/2 refused | PASS |

Six service names and ten IP targets refused connections. Origins on A other
networks were not tested. Distinct addresses are consistently hash-scrubbed.

### Deviations, diagnostics and cleanup

The existing rpg-test private key was unavailable. The coordinator authorized
a temporary ed25519 key pair tagged with the drill purpose. The first setup
attempt (`i-01b75562c46295131`, `sg-06d816c960de834cd`) failed before any
measurement because Windows OWNER RIGHTS made its local key ACL too broad.
It created no tenants; its instance, group and key were removed and zero
tagged live instances/volumes verified. Sanitized evidence is in `setup-r1/`.
Removing that ACL entry fixed SSH for the replacement host used above.
There was one measured attempt, no harness bug discovered by the live run.
Docker official packages started through systemd normally, unlike r3.
The archive has no .git, so raw git SHA is unknown; the input revision is in
section 1. No source-VM SSH or stack changes occurred. The measured harness
files were overlaid on the archive before upload. Their local SHA-256 values:

| Input | SHA-256 |
|---|---|
| noisy-neighbour.sh | `8fa62d22b4bbfb382c192a135d6418f07aef48e8e7794cf57e9cc1361ef2c069` |
| noisy_neighbour_test.sh | `961db9d594a7823a7234dbae25e3d3410d07f9ba919615c63996bbcf8a941ee4` |

| Cleanup item | Verified result |
|---|---|
| isoa / isob | stop and compose down with volumes completed; both registry rows removed and env/TLS retired |
| Tenant named data volumes | Six removed (three per tenant); zero containers and zero tenant registry rows |
| Residual host Docker volumes | Four remained after compose teardown, not classified by this run; destroyed with the DeleteOnTermination root volume |
| Instance i-083ef2c7c27a9bc97 | terminated, waiter completed |
| Purpose-tagged live instances | 0 |
| Purpose-tagged EBS volumes | 0 |
| Group sg-0984bfea7c75d8401 | deleted; InvalidGroup.NotFound verified |
| Temporary EC2 key pair | deleted; InvalidKeyPair.NotFound verified |
| Local private key file | deleted; absence verified |
| Shared source VM | unchanged |

Final cleanup verification completed by 2026-12-15 07:05:56 UTC.

Cleanup evidence: [cleanup.txt](2026-12-15-isolation-r4/cleanup.txt) and
[tenant-cleanup.log](2026-12-15-isolation-r4/tenant-cleanup.log). Retired tenant
files and the four remaining Docker volumes were on the deleted root volume;
none were copied into retained evidence. The deprovision output prints suggested
AWS firewall commands with a security-group placeholder; no tenant ports had
been opened, and those suggestions were not executed.

## 3. Verification

The follow-up dispatch lifted the initial test restriction and required both
offline suites and shellcheck before the live run. Eight offline cases have
been added for inner parsing, invalid/empty output, failed batches, thresholds,
exec controls, control failures, and sealed setup failures.

| Check | Result |
|---|---|
| bash -n tests/isolation/noisy-neighbour.sh (WSL Ubuntu) | PASS, 1 file |
| bash -n tests/isolation/noisy_neighbour_test.sh (WSL Ubuntu) | PASS, 1 file |
| RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash tests/isolation/noisy_neighbour_test.sh | PASS: 58 cases, 58 passed, 0 failed (WSL Ubuntu) |
| RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash tests/isolation/isolation_test.sh | PASS: 70 cases, 70 passed, 0 failed; includes the nested 58-case suite (WSL Ubuntu native git-archive copy) |
| shellcheck -S error tests/isolation/noisy-neighbour.sh tests/isolation/noisy_neighbour_test.sh | PASS: 2 files, 0 errors (WSL Ubuntu native git-archive copy) |

## 4. Commands (operator values are placeholders)

AWS CLI ran on the operator PC. `<dst>` is only the dedicated drill VM;
the shared VM was never an SSH destination. The automation holds addresses
in memory and writes only sanitized evidence. Private key material is held
only in the temporary `<key>` file and is never printed or put in the checkout.

```bash
aws ec2 describe-instances --region ap-southeast-2 \
  --filters Name=tag:Name,Values=rpg-test
aws ec2 create-key-pair --region ap-southeast-2 \
  --key-name rpg-mmo-isolation-r4-20261215 --key-type ed25519 \
  --tag-specifications 'ResourceType=key-pair,Tags=[{Key=purpose,Value=s4-d-isolation-r4}]' \
  --query KeyMaterial --output text > <key>
chmod 600 <key>
# On Windows also restrict the ACL to the current user and remove OWNER RIGHTS:
icacls <key> /inheritance:r
icacls <key> /grant:r <operator-user>:R
icacls <key> /remove '*S-1-3-4'
aws ec2 create-security-group --region ap-southeast-2 \
  --group-name rpg-mmo-isolation-r4-sg-20261215 --vpc-id <vpc> \
  --description 'Dedicated isolation r4 SSH only' \
  --tag-specifications 'ResourceType=security-group,Tags=[{Key=Name,Value=rpg-mmo-isolation-r4},{Key=purpose,Value=s4-d-isolation-r4}]'
aws ec2 authorize-security-group-ingress --region ap-southeast-2 \
  --group-id <sg> --protocol tcp --port 22 --cidr <op>/32
aws ec2 run-instances --region ap-southeast-2 \
  --image-id ami-02929a2256f3ab695 --instance-type m7i-flex.large \
  --key-name rpg-mmo-isolation-r4-20261215 --subnet-id <subnet> \
  --security-group-ids <sg> --associate-public-ip-address \
  --metadata-options HttpTokens=required,HttpPutResponseHopLimit=2 \
  --block-device-mappings 'DeviceName=/dev/sda1,Ebs={VolumeSize=30,VolumeType=gp3,DeleteOnTermination=true}' \
  --tag-specifications 'ResourceType=instance,Tags=[{Key=Name,Value=rpg-mmo-isolation-r4},{Key=purpose,Value=s4-d-isolation-r4}]' \
  'ResourceType=volume,Tags=[{Key=Name,Value=rpg-mmo-isolation-r4},{Key=purpose,Value=s4-d-isolation-r4}]'
aws ec2 wait instance-running --region ap-southeast-2 --instance-ids <instance-id>
aws ec2 describe-instances --region ap-southeast-2 --instance-ids <instance-id>
git archive --format=tar -o <archive> HEAD backend
scp -i <key> <archive> ubuntu@<dst>:/tmp/repo.tar
ssh -i <key> ubuntu@<dst> 'mkdir -p ~/repo && tar xf /tmp/repo.tar -C ~/repo'
scp -i <key> backend/deploy/tests/isolation/*.sh ubuntu@<dst>:/home/ubuntu/repo/backend/deploy/tests/isolation/
ssh -i <key> ubuntu@<dst>
# Dedicated VM only:
sudo hostnamectl set-hostname <instance-id>
sudo cloud-init status --wait
sudo sysctl -w net.core.rmem_max=7500000 net.core.wmem_max=7500000
sudo apt-get update -qq
sudo apt-get install -y -qq ca-certificates curl jq git netcat-openbsd postgresql-client redis-tools
sudo install -m 0755 -d /etc/apt/keyrings
sudo curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
sudo chmod a+r /etc/apt/keyrings/docker.asc
echo 'deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu noble stable' | sudo tee /etc/apt/sources.list.d/docker.list
sudo apt-get update -qq
sudo apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
sudo usermod -aG docker ubuntu
sudo systemctl start docker
# New SSH connection picks up docker group membership.
cd ~/repo/backend
docker build -f deploy/docker/Dockerfile.gateway --build-arg GIT_REVISION=bcf270f160c88f3632f621d10a77e1bb86c65503 -t rpg-mmo/gateway:dev .
docker build -f deploy/docker/Dockerfile.gameserver-dotnet --build-arg GIT_REVISION=bcf270f160c88f3632f621d10a77e1bb86c65503 -t rpg-mmo/gameserver-dotnet:dev .
docker pull python:3.12-alpine
cd deploy
DOCKER_BUILDKIT=1 docker build -f nakama-plugin.Dockerfile --build-arg NAKAMA_VERSION=3.40.0 --target export --output type=local,dest=modules ..
bash tests/isolation/noisy-neighbour.sh --apply --scratch-host-ack \
  --tenant-a isoa --tenant-b isob --run-id iso-r4-20261215-r1 \
  --out /tmp/r4-evidence --duration 30 --samples 20
# Evidence collected over SSH as tar bytes, sanitized before writing locally.
tar czf - -C /tmp/r4-evidence .
# Dedicated VM cleanup, including on failure:
for t in isoa isob; do
  if test -f "tenant/state/env/$t.env"; then
    bash tenant/tenant.sh stop "$t" --apply
    docker compose -p "rpg-t-$t" -f docker-compose.yml -f docker-compose.tls.yml \
      --env-file "tenant/state/env/$t.env" --profile realtime down --volumes
    bash tenant/tenant.sh deprovision "$t" --apply
  fi
done
docker ps -aq | wc -l
docker volume ls -q | wc -l
grep -c '^tenant-' tenant/state/tenants.tsv
# PC:
aws ec2 terminate-instances --region ap-southeast-2 --instance-ids <instance-id>
aws ec2 wait instance-terminated --region ap-southeast-2 --instance-ids <instance-id>
aws ec2 delete-security-group --region ap-southeast-2 --group-id <sg>
aws ec2 describe-security-groups --region ap-southeast-2 --group-ids <sg>
aws ec2 delete-key-pair --region ap-southeast-2 --key-name rpg-mmo-isolation-r4-20261215
aws ec2 describe-key-pairs --region ap-southeast-2 --key-names rpg-mmo-isolation-r4-20261215
rm <key>
aws ec2 describe-instances --region ap-southeast-2 \
  --filters Name=tag:purpose,Values=s4-d-isolation-r4 \
    Name=instance-state-name,Values=pending,running,stopping,stopped,shutting-down
aws ec2 describe-volumes --region ap-southeast-2 \
  --filters Name=tag:purpose,Values=s4-d-isolation-r4
```
