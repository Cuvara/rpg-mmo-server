PASS: PR pending, CI pending

# Run report - s6-d-tenant-density / server (integration)

Candidate SHA: 71b83a2afaa1b1c86e620a606f0bee191ec9d23f   (`git rev-parse HEAD` in the QA tree: 71b83a2afaa1b1c86e620a606f0bee191ec9d23f - equal)
QA agent: claude (claude-opus-5-5, integrator session)   Implementers: density: codex gpt-6.1-sol (implement), claude claude-opus-5-5 (lead, review), claude claude-sonnet-5-5 (task QA)
Tree: C:/Workspaces/UnityIndie/int-tenant-density (integration checkout, branch test/measure/tenant-density)

Branch diff against `origin/develop` (ancestor of HEAD): 7 commits, 3,052 files. 3,034 files are raw
results under `backend/loadtest/results/2026-12-17-density-{9ba863a,c854df9}/`; the rest are the
measurement record, its driver scripts under `backend/docs/measurements/2026-12-17-tenant-density/`,
and doc write-backs (`CHANGELOG.md`, `TIER-SIZING.md`, `READINESS-REVIEW.md`, `READINESS-GATES.md`,
`deploy/docs/TENANTS.md`, `deploy/docs/PILOT-ONBOARDING.md`). No Go, C# or loadtest source changed.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| density | Pre-registered plan committed before timed cells | PASS | Pre-registration commit `9ba863a9` at 2026-12-17T03:23:28+07:00 (= 2026-12-16T20:23:28Z), adds sections 1-3 and no results file (`git show --stat 9ba863a` lists 0 `results/` paths). First timed phase started 2026-12-16T20:57:30Z (`results/2026-12-17-density-c854df9/session/timed-start.txt`). First session (`density-9ba863a`) aborted at setup with no timed cell. Driver amendment `c854df93` (section 11) committed before the second session; sections 1-3 unchanged by it |
| density | Density cells N=1.. with idle and loaded results, 3 repeats, run ids | PASS | `summary.json` recount: idle N=1..9 3 valid runs each (N=1: r1, r2, r4; r3 invalid), loaded N=1..6 3 valid each, loaded N=7 1 valid stop run (registered stop rule ends the cell), c0 controls 3 valid, smoke 1 excluded. Run ids `dens-20261217-*` in `run-index.tsv`, record section 14-15 |
| density | Max tenants per host and binding resource stated with evidence | PASS | Record section 14.1/14.2: loaded 6 last pass / 7 first fail on S2 tick (`dens-20261217-n07-p025-r1`, per-tenant p99 table); idle 9 / 10 on S7 tenant start (Docker address-pool exhaustion, `tenant-start-stops.json`). Post-hoc N>=1 CPU refit reproduced from `summary.json`: idle 27 runs slope 4.00833, loaded 19 runs slope 10.90558, matching the record's 4.0083333333 / 10.9055829228 |
| density | Test tenants purged, instance stopped, runners restarted | PASS | `cleanup/final-verify.json`: server_state stopped, 0 session SG rules, no own hold, test_tenant_inventory_empty true, purge_recovery purged dens-01..dens-10 with 27 named volumes removed, image inventory matches baseline, runner_units_paused_by_session []. `cleanup/runner-resume.txt`: no runner paused, so none needed restart. Runner states at end equal the preflight snapshot (`session/preflight-runners.txt`: cuvara-vm-2 already offline before the session). The original automatic teardown failed (purge backup-root permission) and is disclosed in section 15/15.1 with the recovery evidence |

## Checks
`run-checks.py --repo server --tier fast --dry-run` (default paths and explicit `--paths` over the changed
CHANGELOG, TIER-SIZING, TENANTS, analyze.py and summary.json):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | (none for docs/results file paths) | n/a | "Checks: none registered for these paths - nothing to verify." |

`run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/int-tenant-density --tier fast --paths backend/loadtest/`
(the plan task's owned module path; evidence `server-20261217T063135-6528-8f19c416.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest go-vet | PASS | exit 0 |
| fast | server.loadtest go-test | PASS | passed=585, failed=0, skipped=0, discovered=585 |
| fast | server.loadtest go-build | PASS | exit 0 |
| fast | server.loadtest loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest encoding-report-smoke | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |

Plan checks:
| Check | State | Evidence |
|---|---|---|
| Measurement plan committed before timed cells | PASS | see acceptance row 1 |
| Loadtest unit tests green if loadtest code changed | PASS | no loadtest source changed (only `results/`); the module's go-test ran anyway: 585 passed, 0 failed |
| CI green on the PR | pending | recorded in the integrator report after `gh pr checks --watch` |

Measurement-driver self-tests (run by this QA session):
- `analyze.py --self-test`: `self-test: PASS (0 failed)`, exit 0.
- `image-tools.py --self-test`: exit 0; prints the five fixture image records.
- `ast.parse` of all 7 Python drivers: 7/7 ok. `bash -n gen-arm.sh server-arm.sh`: 2/2 ok.

## Regressions
- server.loadtest go-test: 585 passed, 0 failed (fast tier). No other module source changed; gateway, shared and .NET suites not run.

Failing at base: none
Fixed: none

## Edge and failure cases
- Empty or invalid-only evidence in analyzer - covered by `analyze.py --self-test` (NOT_MEASURED cases) - PASS.
- Unlabelled third-party images and genuinely missing image - covered by `image-tools.py --self-test` - exit 0.
- Teardown failure path - exercised live in the session; failure retained in `teardown/` and recovered by official purge; final inventory empty.
- Stop rule ends loaded series after one failing run - N=7 loaded has exactly 1 run, no later loaded cells.

## NOT_RUN
- none

## Findings
- backend/docs/measurements/2026-12-17-tenant-density.md:876 nit: the final read-only verification time is given as 23:01:10 UTC, but `cleanup/final-verify.json` records `"at": "2026-12-16T23:04:07Z"`. Align the timestamp in a later doc edit.
- Disclosed limitations, not defects of this diff: N=0 CPU control contaminated by a no-sleep `docker stats` loop, received-snapshot ratio unavailable, latency probes include TLS context construction, `c0post` drift runs NOT RUN, results-directory naming deviation (section 16).

## Gate
Command: `python3 -B rpg-factory/scripts/factory-pipeline.py gate C:\Users\duycu\.claude\plans\s6-d-tenant-density.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none (a first gate run was NOT_READY on STALE server.loadtest fast checks; the fast tier was then run on the integrated tree, 6/6 PASS, and the gate passed)
- Notes: density subtask docs SAME_MODEL (single verify); density subtask record SAME_MODEL (single verify)
- Commands the gate printed: `git push -u origin test/measure/tenant-density`; `gh pr create --base origin/develop --head test/measure/tenant-density --title 'rpg-mmo-server: tenant density measurement - tenant stacks per host (Sprint 6 R7)' --body-file <report>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server: tenant density measurement - tenant stacks per host (Sprint 6 R7)
- Base: develop   Head: test/measure/tenant-density

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: task lead, implement, review and task QA sessions for density (not counted here), 1 integrator session
- Models: implement codex gpt-6.1-sol; lead and review claude-opus-5-5; task QA claude-sonnet-5-5; integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
