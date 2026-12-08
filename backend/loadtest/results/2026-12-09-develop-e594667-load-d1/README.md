# 2026-12-09 load run D1: separate-host generator against the AWS test stack

The write-up, expected values, attribution and gate readings are in
[`backend/docs/measurements/2026-12-09-load-d1.md`](../../../docs/measurements/2026-12-09-load-d1.md).
Read that file before you quote any number from this directory.

- Server: EC2 `i-0e0b34428ab071e3c` (m7i-flex.large), `rpg-gameserver` from `develop@6b52a5b`,
  1-vCPU / 256 MiB container, `GAMESERVER_SEALED=require`, enemy AI on (budget 300), and
  `GAMESERVER_CAPACITY=250` for this run only.
- Generator: EC2 `i-05860f90c113e8bd8` (c7i-flex.large, same subnet, now terminated), loadtest built
  from `e594667`. `-join direct -sealed -encoding proto -movement cluster -baseline-entities 300`,
  60 s window, 5 s warmup, ramp 20/s.

| Run id | Players | Validity | tick p99 | downstream per client |
|---|---|---|---|---|
| `d1-20261209-c0-idle` | 0 (control) | valid | <= 0.5 ms | - |
| `d1-20261209-p025` | 25 | **INVALID** (harness send race, fixed in `e594667`); excluded | - | - |
| `d1-20261209-r2-p025` | 25 | ok | 0.95 ms | 29.7 KiB/s |
| `d1-20261209-r2-p050` | 50 | ok | 2.19 ms | 36.8 KiB/s |
| `d1-20261209-r2-p100` | 100 | ok | 4.72 ms | 57.6 KiB/s |
| `d1-20261209-r2-p200` | 200 | DEGRADED (CFS quota-bound) | 21.64 ms | 93.5 KiB/s |

One run per level, so no reading here is reproducible. This directory is not a capacity ceiling.

Layout: `server/<run id>/` has `status-{before,after}.json`, `metrics-{before,after}.txt`,
`docker-stats.log` (all stack containers, about every 2 s) and `cpu-stat.log` (the game server
container's cgroup `cpu.stat`). `generator/<run id>/` has `loadtest-stdout.txt`, `result.json`
(schema `rpg-mmo.loadtest/v1`), `loadtest.err` (`/usr/bin/time -v`) and `loadgen-vmstat.log`.
`loadgen-terminated.json` is the `describe-instances` proof that the generator VM is gone.
