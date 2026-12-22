# Session 5 attempt at anchor `d5c2300a` (`session5-1`): controller RAN, all registered arms ran

Controller: `session5.py` with `Q2CO_PREREG_COMMIT=d5c2300a` (section 11 byte-identical to
`43f9c8d8`; helper fixes `ee7fbee4`, `fcc25a68`, `d5c2300a` made before any timed data),
started 2026-12-22T20:05:10Z by the s3-run5 worker. Outcome: `RAN`, 0 cleanup errors
(`session/controller-result.json`). This file records what ran. The verdict belongs to the
record's result section; `summary5.json` and `analysis5.json` are the mechanical outputs of
`summarize5.py --write` and `analyze5.py --write`.

## CI window (run lead rule, before the hold)

GO 2026-12-22T19:24:25Z; the controller started at the 40 min cap, 2026-12-22T20:05:10Z. The
CI queue never cleared inside the window: `cuvara-vm-1` was online and busy in every poll,
`cuvara-vm-2` offline, and the queued run count across Cuvara repositories was 1 for most of
the window and 8 at the end (`session/ci-window.log`, 35 polls).

## Timeline

| UTC | Event | Evidence |
|-----|-------|----------|
| 20:05:53Z | Deploy hold taken (both paths free before) | `session/hold-taken.json` |
| 20:09:09Z | Tenant provisioned (first tenant object) | `session/provision-output.json` |
| 20:09:35Z | Tenant ready, start-to-ready 23.8 s | `tenant/start-output.json` |
| 20:11:47Z, 20:13:21Z | Smoke `m01` and `m02` passed (`ok: true`; the only analyzer item was the received ratio, 15/14) | `tenant/smoke-m01.json`, `tenant/smoke-m02.json` |
| 20:13:21Z-20:42:44Z | Timed phase | `session/timed-start.txt`, `session/timed-end.txt` |
| 20:42:58Z | Tenant teardown verified | `cleanup/teardown-output.json` |

Run order as executed: `ns-r1`, `c0-r1`, `A-r1`, `B-r1` (INVALID), `B-r2` (repeat of the same
slot), `A-r2`, `B-r3`, `A-r3`, `B-r4`, `Ap-r1`, `c0-r2`, `ns-r2`. The controller numbers a repeat
with the next run number, so the three B slots are `B-r2` (slot 1 repeat), `B-r3` and `B-r4`.

## Validity

- 12 timed runs; 11 valid. `B-r1` INVALID: `3.5 map01: overrun increment straddles a window
  edge` (section 11.1 edge rule), repeated once as `B-r2`, valid. No second INVALID repeat.
- No stop rule fired (S1-S4); no OOM, restart or state change; headroom minimum 61.3%.
- Valid A runs: 3. Valid B runs: 3. `Ap-r1` valid. Two valid ns/c0 pairs.
- cgroup samples: 30 per 60 s window, median spacing 2.0 s.

## Teardown (completed, 0 cleanup errors)

| UTC | Step | Evidence |
|-----|------|----------|
| 20:42:58Z | Tenant teardown verified | `cleanup/teardown-output.json` |
| 20:43:06Z, 20:43:08Z | Server and generator session directories absent | `cleanup/server-directory.json`, `cleanup/generator-directory.json` |
| 20:43:15Z | Deploy hold cleared; both paths absent | `session/hold-cleared.json` |
| to 20:43:28Z | 4 temporary rules created, 4 revoked by id, 0 remaining | `cleanup/rules.json` |
| 20:43:50Z | Generator `rpg-mmo-loadgen-i1` reads `stopped` | `cleanup/generator-stopped.json` |

Independent worker check at 20:44:18Z: generator `stopped`; 0 rules with a `q2co` description on
the server and generator groups; `session/vm-after-teardown.json` (taken before the hold clear)
shows no `q2co` tenant container, volume or network.

**Tenant window:** 2026-12-22T20:09:09Z (provision) to 2026-12-22T20:42:58Z (teardown verified),
planned load from this lane for the burn-in addendum (section 12 item 3).

## Background on the host

- The other lane's tenant `rpgt-bklaunch-*` (6 containers) stayed by the run lead's decision.
  Its `StartedAt` and `restart_count` are the same in `session/vm-pre-tenant.json` and
  `session/vm-after-teardown.json`.
- The pre-tenant `vmstat` (`session/pre-tenant-server-vmstat.log`, before provisioning) reads a
  host busy median of about 98-99% of two vCPUs. The 28 all-container `docker stats` snapshots
  (before and after each window) sum to 10.3-50.2% of one core (median 27.6%), at most 25% of
  two vCPUs, so most of the host load was outside containers; `cuvara-vm-1` was busy with a CI
  job through the CI window. Which process it was is not recorded. Host busy medians during the
  session moved between about 57% and 85%, far above the section 11.2 expectation of 20-24.5%.

## Mechanical outputs to read in the result (not a verdict)

- P1-P10 pass for both containers in `B-r2`, `B-r3`, `B-r4` and for the loaded map in every A
  and Ap run; `summary5.json` lists no A or B rule failure and no stop rule.
- Drift check (section 11.2): ns medians 63.0 and 72.0 (|n2-n1| = 9.0 > 5.0); paired shares
  s1 = 11.5 and s2 = -14.5 points (|s2-s1| = 26.0 > 2.0); steal difference 0.0; MemAvailable
  median difference -96.6 MiB. `summary5.json` `drift.ok` = false.
- Sampler share: s1 = 11.5 points (above 3.0), s2 = -14.5 points (below -3.0), median -1.5.
  Direct sampler CPU: at most 0.37 CPU-seconds per 60 s, 0.31% of two vCPUs (bound 3.0%); the
  `/proc/stat` delta shares are -0.22 and 0.03 points. `summary5.json` `sampler_share.ok` = false.
- `summarize5.py` mechanical reading of 3.9 item 2: `INCONCLUSIVE`.
- Overruns in valid B runs: 0 in every container. `B-r1` (INVALID) had three overrun intervals:
  `map_01` 20:21:18.4Z-20:21:19.4Z and 20:21:23.4Z-20:21:24.4Z, `map_02` 20:21:24.4Z-20:21:25.4Z.
  Each interval has one gen-0 GC (pauses 9.9 ms, 3.7 ms and 3.5 ms), host busy 89-93%, run
  queue 14, 10 and 3, steal 0, no throttling. In the first `map_01` interval one critical-group
  run fell in the 10-25 ms bucket; in the `map_02` interval every critical-group run was below
  1 ms. This is coincidence data; it does not assign a cause.
- P10 received ratio reads 1.016-1.017 in every loaded run, the 60/59 bias recorded in
  `2026-12-22-q2co-994f2b4/session5-1/attempt-notes.md`.

Audit scan over this directory: 0 IPv4 values, 0 instance, security-group or rule ids, 0 cloud
host or DNS names, 0 key paths, 0 secrets.
