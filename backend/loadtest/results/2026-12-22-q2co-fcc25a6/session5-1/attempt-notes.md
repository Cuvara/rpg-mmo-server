# Session 5 attempt at anchor `fcc25a68` (`session5-1`): STOPPED in the first smoke, empty reason, no data

Controller: `session5.py` with `Q2CO_PREREG_COMMIT=fcc25a68` (smoke gate on the registered
sample-count wording), started 2026-12-22T17:54:02Z by the s3-run5 worker. Outcome: `STOPPED`
with an empty reason (`session/controller-result.json`, `session/events/008-stopped.json`).
No smoke completed, no ns, c0, A, B or Ap arm ran; there is no value and no verdict. The run
directory of the smoke was not pulled, because the exception skipped the pull; the server and
generator run directories were removed by teardown.

## What ran

| UTC | Event | Evidence |
|-----|-------|----------|
| 17:54:30Z | Temporary rule 1: server SSH (this session's own) | `session/events/001-rule-added.json` |
| 17:54:40Z | Preflight passed | event 002 |
| 17:54:45Z | Deploy hold taken (both paths free before) | `session/hold-taken.json` |
| 17:55:32Z | Temporary rule 2: generator SSH | event 003 |
| 17:55:42Z | Generator start requested; ready 17:56:14Z after clock wait | events 004-005 |
| 17:57:52Z, 17:58:02Z | Temporary rules 3-4: game UDP 20102, 20118 from the generator /32 | events 006-007 |
| 17:58:08Z | Tenant provisioned (first tenant object) | `session/provision-output.json` |
| 17:58:30Z | Tenant ready, start-to-ready 20.0 s, both maps ready | `tenant/start-output.json` |
| 17:58:56Z | Hold renewed before `q2co-20261222-s5-smoke-m01` | `session/hold-before-q2co-20261222-s5-smoke-m01.json` |
| 17:59:36Z | Controller stops with an empty exception message | event 008 |

## Cause (controller race, before data)

`Runner.run_one` asks the generator for its start marker `generator-start-utc.txt` with a short
Python loop that printed the file as soon as `is_file()` was true. `standard-gen5.sh` writes the
marker with `date ... > file`; the shell creates the file before `date` writes its line, so the
loop can read an empty file. The controller then called `ts('')`, which raises `ValueError('')`;
its message is empty, which is exactly the recorded reason `""` (reproduced offline:
`ValueError ''`). The two earlier attempts read the marker after the line was written; this
time the read fell between create and write. The loop also allowed only 10 s, while the
generator takes about 9 s to reach the marker (attempt `994f2b4`: renew 17:41:03Z, marker
17:41:24Z, with a 10 s controller sleep between), so the bound had little margin.

## Fix (to be committed by the task lead before the rerun)

`session5.py` only:

1. The marker loop accepts only a complete, non-empty line (ending in a newline), waits up to
   30 s instead of 10 s, the SSH call allows 45 s instead of 20 s, and an empty stamp stops with
   the explicit reason `generator start marker empty`. Detection is still within 0.1 s of the
   write, so the window observer start is not delayed.
2. A stop records `repr(exc)` (type and message) as the reason, the exception type in the
   `stopped` event, and the masked traceback in `session/stop-traceback.txt`.
3. If anything raises between the generator start and the end of the run's two pulls, the
   except path first pulls the server and generator run directories (`salvage-pulled` or
   `salvage-error` events), then re-raises. `run-stop` still runs first in its `finally`.
   The normal path performs the same calls in the same order as before.

No change to any helper that runs on the VM, to `analyze5.py`, or to any rule, arm, rate or
analysis. Offline checks: the marker loop ignores an empty file and returns the line once
written; a dry run of `Runner.run_one` with a fake session and an empty marker stops with
`Blocked('generator start marker empty')`, still calls `run-stop`, and pulls both run
directories; a dry run of `Runner.smoke` with a good marker passes both smokes when the only
analyzer item is the received ratio; `repr(ValueError(''))` is `ValueError('')`.

## Teardown (completed, 0 cleanup errors)

| UTC | Step | Evidence |
|-----|------|----------|
| 17:59:51Z | Tenant teardown verified (`tenant teardown verified`) | `cleanup/teardown-output.json` |
| 17:59:59Z, 18:00:01Z | Server and generator session directories absent | `cleanup/server-directory.json`, `cleanup/generator-directory.json` |
| 18:00:08Z | Deploy hold cleared | `session/hold-cleared.json` |
| to 18:00:24Z | 4 temporary rules created, 4 revoked by id, 0 remaining | `cleanup/rules.json` |
| 18:00:53Z | Generator `rpg-mmo-loadgen-i1` reads `stopped` | `cleanup/generator-stopped.json` |

Independent worker check at 18:01:38Z: generator `stopped`;
0 rules with a `q2co` description on the server and generator groups;
`session/vm-after-teardown.json` (taken before the hold clear) shows no `q2co` tenant
container, volume or network.

**Tenant window:** 2026-12-22T17:58:08Z (provision) to 2026-12-22T17:59:51Z (teardown verified),
planned load from this lane for the burn-in addendum (section 12 item 3).

## Co-tenant background

The other lane's tenant `rpgt-bklaunch-*` (6 containers) stayed by the run lead's decision. Its
containers' `StartedAt` (17:19:32Z-17:19:40Z) and `restart_count` 0 are the same in
`session/vm-pre-tenant.json` and `session/vm-after-teardown.json`.

Audit scan over this directory: 0 IPv4 values, 0 instance, security-group or rule ids, 0 cloud
host or DNS names, 0 key paths, 0 secrets.
