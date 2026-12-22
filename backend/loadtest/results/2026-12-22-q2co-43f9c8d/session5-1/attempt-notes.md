# Session 5 attempt 1 (`session5-1`): STOPPED at F14 smoke, no timed data

Controller: `session5.py` at registration commit `43f9c8d8`, started 2026-12-22T17:07:17Z by the
s3-run5 worker (third s3 attempt; attempts 1-2 never reached the VM, see the task notes).
Controller outcome: `STOPPED`, reason `F14 smoke/shape failed on m01`
(`session/controller-result.json`). No ns, c0, A, B or Ap arm ran; there is no timed data. This
attempt yields no value and no verdict under section 11.

## What ran

| UTC | Event | Evidence |
|-----|-------|----------|
| 17:07:36Z | Preflight passed (F3, F4, F5, F7, F8, F10, F11; 18 meta containers) | `session/events/001-preflight-passed.json` |
| 17:07:41Z | Deploy hold taken (both paths free before) | `session/hold-free-before-take.json`, `session/hold-taken.json` |
| 17:08:49Z | Temporary rule 1: generator SSH | `session/events/002-rule-added.json` |
| 17:09:01Z | Generator start requested; ready 17:09:35Z after clock wait | events 003-004 |
| 17:11:15Z, 17:11:21Z | Temporary rules 2-3: game UDP 20002, 20018 from the generator /32 | events 005-006 |
| 17:11:25Z | Tenant provisioned (first tenant object) | `session/provision-output.json` |
| 17:11:49Z | Tenant ready, start-to-ready 21.5 s | `tenant/start-output.json` |
| 17:13:17Z-17:13:32Z | Smoke `q2co-20261222-s5-smoke-m01`, 5 players on `map_01` | `server/`, `generator/` |
| 17:14:30Z | Smoke judged failed; controller stops, teardown starts | `tenant/smoke-m01.json`, event 008 |

The smoke itself behaved: 5 requested, 5 joined, 5 sealed, 5 verified, 0 failed; `map_01`
peak 5 players, `map_02` peak 0; sealed required; critical 60 Hz, world 15 Hz; generator exit 0.
It failed only because `analyze5.py` marked the run INVALID: `missing bracketing overrun
scrapes` (both maps), `tick samples ...: None` (both maps) and `received ratio map01: None`.

## Root cause (helper bug, before data)

`host-sampler5.py` built the per-second histogram record (`hist`) only when the scrape contained
`gameserver_tick_overruns_total`. The game server exports that counter only after its first
increment (the counter is absent from `server/q2co-20261222-s5-smoke-m01/metrics-map0{1,2}-{before,after}.txt`
on both maps, and from 10 of the session 4 before-files). With no overrun, every one of the
43 one-second samples per map had `hist: null`, so the analyzer saw no tick samples, no
overrun scrapes and no snapshots-sent series. `host-sampler4.py` had read a missing counter
as 0, so session 4 did not hit this.

## Fix (to be committed by the task lead before the rerun)

- `host-sampler5.py`: a complete `/metrics` scrape (buckets, sum and count present) without
  the overrun series now reads `overruns: 0.0` and records the raw fact as
  `overruns_series_present: false`. A failed scrape still gives `hist: null`. A counter that
  goes from present to absent still reads as a decrease, so the section 11 reset rule
  (INVALID) still fires.
- `session5.py`: `Q2CO_PREREG_COMMIT` names the anchor commit that holds the fixed helpers.
  The controller requires the anchor to descend from `43f9c8d8` and be an ancestor of `HEAD`.
  Section 11 must still equal `43f9c8d8`'s section 11 byte for byte, and the helpers must equal
  the anchor's. The existing-evidence refusal now checks only
  `backend/loadtest/results/2026-12-22-q2co-<anchor shortsha>/session5-*`, which is section 11's
  own wording. `session/source.json` records both the registration commit and the anchor.

No rule, arm, rate, expected value or analysis rule of section 11 changes. The fix commit
is the anchor named in the task notes; this attempt's directory keeps the `43f9c8d` short sha.

## Teardown (mandatory, completed)

| UTC | Step | Evidence |
|-----|------|----------|
| 17:14:45Z | Tenant teardown verified (`tenant teardown verified`) | `cleanup/teardown-output.json` |
| 17:14:53Z | Server session directory absent | `cleanup/server-directory.json` |
| 17:14:55Z | Generator session directory absent | `cleanup/generator-directory.json` |
| 17:15:02Z | Deploy hold cleared; both paths absent | `session/hold-cleared.json` |
| 17:15:01Z-17:15:22Z | 3 temporary rules created, 3 revoked by id, 0 remaining | `cleanup/rules.json` |
| 17:15:58Z | Generator `rpg-mmo-loadgen-i1` reads `stopped` in `describe-instances` | `cleanup/generator-stopped.json` |
| 17:15:58Z | Cleanup finished with 0 errors | `cleanup/result.json` |

Independent worker check at 17:16:45Z: generator `stopped`; 0 rules with a `q2co` description
on either security group; 0 `rpgt-q2co` containers and 0 `q2co` volumes on the server; no
`q2co-session5-*` directory. The current hold path was present again at that time, owned by
another lane (`s8-k3-eng-gaps/backup-launch-host`, taken 17:16:06Z), not by this session.

**Tenant window:** 2026-12-22T17:11:25Z (provision) to 2026-12-22T17:14:45Z (teardown
verified), planned load from this lane for the burn-in addendum (section 12 item 3). It lies
outside the nightly-smoke window 09:41Z-16:02Z.

## Notes

- The hold file written by the reused session 2 plumbing carries `note=registered session 2`;
  the owner and task fields are this record's (`cohost-load`, `q2-cohost-load`).
- Rule ids are masked as `<resource>` in this evidence by the section 2.5 item 8 mask; counts
  are kept.
- Audit scan over this directory: 0 IPv4 values, 0 instance, security-group or rule ids,
  0 cloud host or DNS names, 0 key paths, 0 secrets. The only literal hit is the repository's
  public Go module path in `session/generator-build.json`.
