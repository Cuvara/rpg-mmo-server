PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-migration-drill / server (integration)

Candidate SHA: 21f2d49e3f217799df4a20fded8a2fd796e917e7   (`git rev-parse HEAD` in the QA tree: 21f2d49e3f217799df4a20fded8a2fd796e917e7 - equal)
QA agent: claude   Implementers: migration-drill (task worker), run lead (runbook, readiness, client record)
Tree: C:/Workspaces/UnityIndie/int-migration-drill (integration checkout, branch test/deploy/migration-drill)

Change under test: `a2e9bcd2..21f2d49e`, 22 files, +1036/-12, docs and drill evidence only
(`backend/deploy/CHANGELOG.md`, `backend/deploy/docs/drills/2026-12-16-*`, 15 evidence JSON files,
`remote.py`, `run.py`, `backend/docs/READINESS-REVIEW.md`, `backend/docs/RELEASE-RUNBOOK.md`). No shell
script, source code or workflow changed.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| migration-drill | previous image ran against the newer schema with a passing sealed smoke (drill record with digests and schema versions) | PASS | `backend/deploy/docs/drills/2026-12-16-migration-release.md` §2, §3.2 (previous image IDs `sha256:b0c13c4d...` / `sha256:891ada46...`, drill IDs `sha256:37d68c6b...` / `sha256:5da904a1...`, game-state schema 4 to 5 to 5 to 5 to 4, Nakama 19 rows unchanged). Evidence JSON `rollback-smoke-20261215T202113.json`: `"passed": 10, "failed": 0, "skipped": 0`, `SMOKE=PASS`, reload at persisted `x=5.6137`. All four smoke JSON files parsed by QA: 10/0/0 each, 40/0/0 total. `005_drill_additive` present in release, rollback, rollback-smoke, rollforward and restore evidence |
| migration-drill | client revert rollback dry run recorded, or NOT_RUN with the owner step | PASS | `backend/deploy/docs/drills/2026-12-16-client-revert-rollback.md`: line 3 result (isolated revert PASS, Unity compile and CI NOT_RUN); lines 116-135 "CI and Unity: NOT_RUN" with the owner steps; lines 157-162 throwaway branch deleted, never pushed, clone removed |
| migration-drill | RELEASE-RUNBOOK migration rule written and READINESS-REVIEW condition 15 updated | PASS | `backend/docs/RELEASE-RUNBOOK.md` §3 "Migration rule: expand, then contract" (three rules, previous-image behaviour, pre-merge check), Status and rollback table updated; `backend/docs/READINESS-REVIEW.md` O4 row evidence and §6.1 item 15 marked done with remaining items (a) NullLogger warning gap and (b) client compile/CI NOT_RUN |
| migration-drill | VM restored and hold cleared | PASS | Drill record §2 rows "Restore and cleanup" and "Hold clear", §6 (`.env` hash restored, schema back to 4, original image IDs, 12 CD/studio containers unchanged). `clear-hold-20261215T202629.json`: `rm -- /var/lib/rpg-deploy-control/deploy-hold` at 20:26:32Z, followed by `test -e` on both hold paths. Verified from recorded evidence only; QA has no VM access and made no live read |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | `run-checks.py --repo server --paths <22 changed files> --tier fast`: "Summary: PASS 1", exit 0, evidence `server-20261216T034322-25972-5559fdf3.json`. The registry declares no other fast check for these doc/evidence paths |
| task | shell-syntax and shellcheck green when scripts change | PASS (not applicable) | `git diff --name-only a2e9bcd2..HEAD | grep -E '\.sh$' | wc -l` = 0: no script changed |
| QA extra | Python syntax of drill helpers | PASS | `ast.parse` on `remote.py`, `run.py`: 2 files, 0 errors (no bytecode written) |
| QA extra | Evidence JSON parse | PASS | 15 of 15 files parsed; each has `phase`, `start`, `end`, `seconds`, `ssh_exit` |
| QA extra | Whitespace | PASS | `git diff --check a2e9bcd2..HEAD` exit 0 |
| QA extra | Secret / address scan | PASS | Public IPv4 pattern over the full diff (excluding loopback and private ranges): 0 matches; Discord webhook, private key, `password=`, AWS key patterns: 0 matches |
| QA extra | Doc links | PASS | Both new drill records and the evidence directory resolve from `RELEASE-RUNBOOK.md` and from each other |
| task | CI green on the PR | NOT_RUN (pending) | Runs after the PR is opened (integration step 4) |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - the change is docs and drill evidence only; no code, script or workflow path changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- Failed preflight query (nonexistent Nakama `version` column) - retained as `preflight-20261215T200931.json` and corrected in `preflight-20261215T201003.json` - recorded honestly, no mutation.
- Previous image on unknown newer schema row - drill §3.3 - boots, smoke passes; warning not emitted because of `NullLogger`, recorded as open follow-up in runbook §4 and readiness item 15(a).
- Early runner busy detail - drill §3.1 - NOT_MEASURED for hold through build, recorded explicitly.
- Migration 003 data caveat (`character_state.xp`) - drill §3.3 and runbook pre-merge check - recorded.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - runs after the PR exists (integration step 4).
- Live VM re-read of restoration - no VM access in QA; graded from recorded evidence.
- Client Unity compile, EditMode tests, client CI - owner step in the client revert record (acceptance allows NOT_RUN with the owner step).

## Findings
- none blocking.
- backend/deploy/docs/drills/2026-12-16-migration-release.md §6 nit: "No test suites were run in this implementation session" is correct for the implementer; QA ran only the registry fast tier, which declares no suite for these paths.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-migration-drill.plan.json`   Result: READY (`Gate: READY_FOR_PR  (deliver: pr)`, exit 0)
- Blockers: none
- Commands the gate printed: `git push -u origin test/deploy/migration-drill`; `gh pr create --base origin/develop --head test/deploy/migration-drill --title '...' --body-file '<final report.md>'` (run with base `develop`); `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server: migration release drill and revert-based client rollback (Sprint 6 R6, K1 condition 15)
- Base: develop   Head: test/deploy/migration-drill

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Cost
- Sessions: task lead and workers for `migration-drill`, run lead edits (runbook, readiness, client record), 1 integrator (this session)
- Models: claude-opus-5-5 for the integrator; task sessions per their `*.model.json` records
- Tokens: not recorded

VERDICT: PASS
