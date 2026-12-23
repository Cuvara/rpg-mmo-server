# Session 5 attempt at anchor `994f2b4f` (`session5-1`): STOPPED at F14 smoke, no timed data

Controller: `session5.py` with `Q2CO_PREREG_COMMIT=994f2b4f` (sampler fix `ee7fbee4` plus the
evidence of the two earlier attempts), started 2026-12-22T17:35:38Z by the s3-run5 worker.
Outcome: `STOPPED`, reason `F14 smoke/shape failed on m01` (`session/controller-result.json`).
No ns, c0, A, B or Ap arm ran; there is no timed data, no value and no verdict.

## What ran

| UTC | Event | Evidence |
|-----|-------|----------|
| 17:36:12Z | Temporary rule 1: server SSH (preflight SSH failed, so `access()` added this session's own rule) | `session/events/001-rule-added.json` |
| 17:36:25Z | Preflight passed; deploy hold taken (both paths free before) | events 002, `session/hold-taken.json` |
| 17:37:09Z | Temporary rule 2: generator SSH | event 003 |
| 17:37:20Z | Generator start requested; ready 17:37:54Z after clock wait | events 004-005 |
| 17:39:58Z, 17:40:05Z | Temporary rules 3-4: game UDP from the generator /32 | events 006-007 |
| 17:40:10Z | Tenant provisioned (first tenant object) | `session/provision-output.json` |
| 17:40:31Z | Tenant ready, start-to-ready 19.0 s | `tenant/start-output.json` |
| 17:41:29Z-17:41:44Z | Smoke `q2co-20261222-s5-smoke-m01`, 5 players on `map_01` | `server/`, `generator/` |
| 17:42:38Z | Smoke judged failed; controller stops, teardown starts | `tenant/smoke-m01.json`, events 008-009 |

The sampler fix of `ee7fbee4` worked: 15 one-second tick samples per map, `hist` present,
overrun increments 0 on both maps. The smoke shape held: 5 joined, sealed and verified, 0 failed,
`map_02` peak 0. The only INVALID reason was `3.5 received ratio map01: 1.0714285714285714`.

## Cause (helper fence-post, before data)

The client received 1125 snapshots in its 15 s window (5 players x 15 Hz x 15 s). The server
delta was 1050 = 5 x 15 Hz x 14 s, because `analyze5.py` takes `snapshots_sent` from the first
and last 1 Hz scrape inside `[w0, w1]`, which span one second less than the window. On a 60 s
arm the same bias gives about 60/59 = 1.017, inside the 1.05 validity bound; it only breaks the
15 s smoke. Section 11 names only sample-count gates for the F14 smoke (at least 10 HTTP/host
samples and 5 cgroup samples).

**Limitation for the result (stays as registered):** the `snapshots_sent` delta spans one
second less than the window, so P10's received ratio carries an upward bias of about
60/59 = 1.017 on every 60 s arm. The analyzer is not changed; the P10 computation and its
`>= 0.95` / `<= 1.05` bounds stay exactly as registered, and the result section must state
this bias.

## Fix (to be committed by the task lead before the rerun)

`session5.py` only: the F14 smoke check no longer treats the analyzer's
`3.5 received ratio ...` item as a smoke failure, which brings it back to the registered smoke
wording. Every other INVALID reason still fails the smoke, and the shape checks are unchanged.
`tenant/smoke-<label>.json` now records both the analyzer's INVALID list and the smoke's own
list. No change to `analyze5.py`, any rule, arm, rate or analysis of timed arms.

## Teardown (completed, 0 cleanup errors)

| UTC | Step | Evidence |
|-----|------|----------|
| 17:42:52Z | Tenant teardown verified (`tenant teardown verified`) | `cleanup/teardown-output.json` |
| 17:43:01Z, 17:43:06Z | Server and generator session directories absent | `cleanup/server-directory.json`, `cleanup/generator-directory.json` |
| 17:43:12Z | Deploy hold cleared; both paths absent | `session/hold-cleared.json` |
| to 17:43:30Z | 4 temporary rules created, 4 revoked by id, 0 remaining | `cleanup/rules.json` |
| 17:43:57Z | Generator `rpg-mmo-loadgen-i1` reads `stopped` | `cleanup/generator-stopped.json` |

Independent worker check at 17:45:02Z: generator `stopped`; 0 rules with a `q2co` description on
the server and generator groups. `session/vm-after-teardown.json` (taken before the hold clear)
shows no `q2co` tenant container, volume or network.

**Tenant window:** 2026-12-22T17:40:10Z (provision) to 2026-12-22T17:42:52Z (teardown verified),
planned load from this lane for the burn-in addendum (section 12 item 3).

## Co-tenant note

`session/vm-after-teardown.json` lists six `rpgt-bklaunch-*` containers of another lane's tenant
still running on the server after that lane released the deploy hold. Any later session 5
attempt beside it runs with an extra co-tenant; the ns and c0 arms measure it, but it moves host
busy relative to the section 11.2 expectation.

Audit scan over this directory: 0 IPv4 values, 0 instance, security-group or rule ids, 0 cloud
host or DNS names, 0 key paths, 0 secrets.
