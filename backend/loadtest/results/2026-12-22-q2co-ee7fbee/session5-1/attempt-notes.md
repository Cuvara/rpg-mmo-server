# Session 5 attempt at anchor `ee7fbee4` (`session5-1`): STOPPED on SSH, no tenant, no data

Controller: `session5.py` with `Q2CO_PREREG_COMMIT=ee7fbee4` (the pre-data sampler fix after
attempt `2026-12-22-q2co-43f9c8d/session5-1`), started 2026-12-22T17:24:42Z by the s3-run5
worker. Outcome: `STOPPED`, reason `remote exit 255: ssh: connect to host <identifier> port 22:
Connection timed out` (`session/controller-result.json`). No generator start, no temporary rule
by the controller, no server session directory, no tenant, no smoke and no arm. This attempt
yields no value and no verdict.

## What ran

| UTC | Event | Evidence |
|-----|-------|----------|
| 17:25:20Z | Preflight passed (F3, F4, F5, F7, F8, F10, F11; 18 meta containers); server SSH answered | `session/events/001-preflight-passed.json`, `session/vm-preflight-1.json` |
| 17:25:25Z | Deploy hold taken (both paths free before) | `session/hold-free-before-take.json`, `session/hold-taken.json` |
| 17:25-17:28Z | Local generator cross-build | `session/build.json`, `session/generator-build.json` |
| 17:28:33Z | Hold renew before the generator step: server SSH timed out; controller stops | `session/events/002-stopped.json` |
| 17:28:53Z, 17:29:17Z | Cleanup steps `final-vm-facts` and `hold-clear` fail on the same SSH timeout | `session/events/003-004`, `cleanup/result.json` |

## Cause

The server's security group had no SSH rule for the operator workstation; its only SSH rule is
an older owner /32 for a different address. Preflight SSH at 17:25Z worked through another
lane's temporary rule, which was removed between 17:25Z and 17:28Z (the other lane's teardown
had just released the deploy hold at about 17:24Z). The reused `session2.Session.access()` adds
this session's own SSH rule only when the preflight SSH fails, so the session had no rule of
its own when the other one went away. Not a session 5 helper change; no rule, arm, rate or
analysis is involved.

## Recovery and teardown

The controller left the deploy hold in place (ours, expiry 17:45:25Z). The worker cleared it:

| UTC | Step | Evidence |
|-----|------|----------|
| 17:31:39Z | One temporary tcp/22 rule, operator /32, description `temp q2co 2026-12-21` | `cleanup/manual-hold-clear.json` |
| 17:31:52Z | Hold cleared with the unchanged `session2.py` hold-clear script as `gha-runner`; before = this task's hold; both paths absent after | `cleanup/manual-hold-clear.json` |
| 17:31:55Z | The rule revoked by id; 0 remaining | `cleanup/manual-hold-clear.json` |
| 17:32:22Z | Verified: `rpg-mmo-loadgen-i1` reads `stopped` (never started in this attempt); 0 `q2co` rules on the server and generator groups | `cleanup/manual-hold-clear.json` |

`cleanup/rules.json` lists the controller's own rules: 0 created. No tenant object was created,
so there is no tenant window for this attempt. Deploy hold window: 17:25:25Z-17:31:52Z.

## For the next attempt

With no foreign SSH rule present, the preflight SSH fails and `access()` adds this session's own
server SSH rule for the whole run, so no helper change is needed. `session5.py` refuses to run
again at anchor `ee7fbee4` because this directory exists; a retry needs a new anchor commit.

Audit scan over this directory: 0 IPv4 values, 0 instance, security-group or rule ids, 0 cloud
host or DNS names, 0 key paths, 0 secrets.
