# Load run I1: three runs per level and a bracket, separate-host generator, AWS test stack

The write-up, expected values, attribution and gate readings are in
[`backend/docs/measurements/2026-12-10-load-i1.md`](../../../docs/measurements/2026-12-10-load-i1.md).
Read that file before you quote any number from this directory.

**Naming.** The directory is named after the **server** build (`develop@7f3ded9`, image
`sha256:b3c15686…953`), not the generator build as record §3.6 says. The run ids keep the
record's `i1-20261210-…` prefix, but every run happened on **2026-12-14 UTC** (03:35-04:16).

- Server: EC2 `i-0e0b34428ab071e3c` (m7i-flex.large), container `rpg-gameserver` (compose service
  `gameserver-dotnet`, project `rpg-mmo-meta`), 1-vCPU quota / 256 MiB, `GAMESERVER_SEALED=require`,
  enemy AI on (budget 300), and `GAMESERVER_CAPACITY=450` for the runs only (shell environment,
  `.env` untouched). Restarted before every run.
- Generator: EC2 `i-06c39713c4bc8202d` (c7i-flex.large, same subnet, **stopped** after the runs,
  see `loadgen-stopped.json`). loadtest built from `docs/measure/load-g1-i1-i1-load@6e9fe14`
  (no loadtest or shared change since `7f3ded9`), go1.27.0, `CGO_ENABLED=0 GOOS=linux GOARCH=amd64
  -trimpath`, sha256 `85ba98eb…4414c1`. Flags: `-join direct -sealed -encoding proto -movement
  cluster -baseline-entities 300 -duration 60s -warmup 5s -ramp 20 -players N`.
- Scripts that produced this directory: `backend/docs/measurements/2026-12-10-load-i1/`
  (`driver.sh`, `server-arm.sh`, `gen-arm.sh`); `analyze.py` there produced `summary.json`.

| Run id | Players | Start (UTC, 2026-12-14) | Validity | loadtest verdict | tick p99 | downstream per client |
|---|---|---|---|---|---|---|
| `i1-20261210-c0-idle-r1` | 0 (control) | 03:35:39 | valid | - | <= 0.5 ms (bucket) | - |
| `i1-20261210-p025-r1` | 25 | 03:37:27 | valid | ok | 0.99 ms | 29.2 KiB/s |
| `i1-20261210-p050-r1` | 50 | 03:39:17 | valid | ok | 2.42 ms | 39.2 KiB/s |
| `i1-20261210-p100-r1` | 100 | 03:41:07 | valid | ok | 7.36 ms | 56.9 KiB/s |
| `i1-20261210-p200-r1` | 200 | 03:42:56 | valid | DEGRADED | 23.98 ms | 89.2 KiB/s |
| `i1-20261210-p200-r2` | 200 | 03:45:07 | valid | DEGRADED | 24.41 ms | 88.9 KiB/s |
| `i1-20261210-p100-r2` | 100 | 03:47:09 | valid | ok | 7.90 ms | 57.3 KiB/s |
| `i1-20261210-p050-r2` | 50 | 03:48:59 | valid | ok | 2.44 ms | 36.4 KiB/s |
| `i1-20261210-p025-r2` | 25 | 03:50:48 | valid | ok | 1.48 ms | 28.3 KiB/s |
| `i1-20261210-p025-r3` | 25 | 03:52:38 | valid | ok | 0.99 ms | 28.4 KiB/s |
| `i1-20261210-p050-r3` | 50 | 03:54:28 | valid | ok | 2.40 ms | 38.5 KiB/s |
| `i1-20261210-p100-r3` | 100 | 03:56:17 | valid | ok | 6.57 ms | 56.5 KiB/s |
| `i1-20261210-p200-r3` | 200 | 03:58:07 | valid | DEGRADED | 24.05 ms | 89.2 KiB/s |
| `i1-20261210-p150-r1` | 150 | 04:03:14 | valid | DEGRADED | 19.13 ms | 75.3 KiB/s |
| `i1-20261210-p150-r2` | 150 | 04:05:16 | valid | DEGRADED | 18.38 ms | 75.3 KiB/s |
| `i1-20261210-p150-r3` | 150 | 04:07:18 | valid | DEGRADED | 16.94 ms | 75.7 KiB/s |
| `i1-20261210-p125-r1` | 125 | 04:09:26 | valid | ok | 9.37 ms | 66.4 KiB/s |
| `i1-20261210-p125-r2` | 125 | 04:11:17 | valid | ok | 9.54 ms | 67.1 KiB/s |
| `i1-20261210-p125-r3` | 125 | 04:13:07 | valid | ok | 8.88 ms | 66.8 KiB/s |
| `i1-20261210-c0-idle-r2` | 0 (control) | 04:15:04 | valid | - | <= 0.5 ms (bucket) | - |

No run was INVALID. Three runs per level: tick numbers are host-bound readings of one container
shape, not a capacity ceiling (ADR-7).

## Layout

`server/<run id>/` (server VM):

| File | Content |
|---|---|
| `ready.txt` | the start check: `players_online 0`, `connections 0`, `current_tick` advancing |
| `status-{before,after}.json`, `metrics-{before,after}.txt` | full `/status` and `/metrics` at start and end |
| `status-1hz.ndjson` | selected `/status` fields at 1 Hz (tick, achieved Hz, players, entities, gathered, shed, shed age, update gap, max gather, KCP retransmits) |
| `metrics-1hz.log` | tick histogram, `gameserver_tick_overruns_total`, GC and working set from `/metrics` at 1 Hz (`# t=` lines are UTC sample times) |
| `cpu-stat.log` | the game server cgroup `cpu.stat` every 2 s (`usage_usec`, `nr_periods`, `nr_throttled`, `throttled_usec`) |
| `docker-stats.log` | `docker stats` of every container on the host, about every 2 s, with `load1/5/15` on each `# t=` line |
| `server-vmstat.log` | `vmstat -t 1` on the server VM (host `us`, `sy`, `st`) |
| `container-{before,after}.txt` | image, limits, `OOMKilled`, `RestartCount`, and only the `GAMESERVER_{CAPACITY,PUBLIC_ADDR,SEALED,ID}` env lines |
| `cotenants-{before,after}.txt`, `docker-ps-{before,after}.txt` | state, health, restart count and start time of every `rpg-tc-*` and `studio-hub-*` container |
| `gameserver.log`, `compose-up.log` | container log (all under 1 MB, none truncated) and the recreate output |

`generator/<run id>/` (generator VM): `loadtest-stdout.txt`, `result.json` (schema
`rpg-mmo.loadtest/v1`), `loadtest.err` (`/usr/bin/time -v`), `loadgen-vmstat.log` (`vmstat -t 1`),
`generator-{start,end}-utc.txt`, `loadtest-exit.txt`. Control runs have no loadtest files.

`server/preflight/` and `server/cleanup/`: stack health, studio-hub HTTPS status, `docker ps`,
`docker stats` before the first run and after the restore; `server/cleanup/env-cmp.txt` (the
`.env` byte comparison), `status-final.txt`, `sg-revoke.txt`. `server/restore/`: the recreate
with the stack's normal settings (`capacity` 100). `loadgen-stopped.json`: `describe-instances`
of the stopped generator (no secrets). `summary.json`: per-run figures from `analyze.py`.
