PASS: https://github.com/Cuvara/rpg-mmo-server/pull/647, CI pending (6 checks queued; self-hosted runners cuvara-vm-1/2 paused by a deploy hold until about 20:37Z; runs 51146871924, 51146871936, 51146871975)

# Run report - s8-owner-decisions / server (integration)

Candidate SHA: 2691122928c6cdb5585ef54265c5f1b810b8e392   (`git rev-parse HEAD` in the QA tree: 2691122928c6cdb5585ef54265c5f1b810b8e392 - equal)
QA agent: claude   Implementers: owner-decisions-docs: claude (claude-sonnet-5-5)
Tree: integration worktree of rpg-mmo-server on branch `docs/legal/s8-owner-decisions`

The server integration QA verdict PASS was first recorded at this SHA by an earlier integrator session. HEAD has not changed since, so this session reused that verdict and re-ran the checks below as spot checks.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| owner-decisions-docs | K3 records entity Cuvara, D8, D9 and the G3 attempt 6 acceptance; K3.7 is signed CONDITIONAL GO with the hard-criteria condition | PASS | `backend/docs/READINESS-REVIEW.md` K3.6.5 table (selling entity Cuvara; K3 D8 GitHub free plan; K3 D9 clean-host VPS skipped, attempt 6 run `20261222T040831Z-S09-hnio` accepted); K3.7 rows "Decision: CONDITIONAL GO" and "launch happens only when every hard criterion is PASS: C3, C4, C5, C7, C8/H9, H10, H11" |
| owner-decisions-docs | READINESS-GATES.md G3 closed by owner decision | PASS | `backend/docs/READINESS-GATES.md:73` "CLOSED by owner decision, 2026-12-22" |
| owner-decisions-docs | ADR summary rows 27-35 present | PASS | 9 added rows `\| 27 \|` to `\| 35 \|` in `backend/docs/ARCHITECTURE-DECISIONS.md` |
| owner-decisions-docs | PACKAGE-1.0-RC-PLAN.md status Approved | PASS | `backend/docs/PACKAGE-1.0-RC-PLAN.md:3` "Status: Approved (owner blanket approval 2026-12-22 ...)" |
| owner-decisions-docs | backend/CHANGELOG.md entry; one docs PR merged to develop on green CI | PASS (entry) / pending (merge) | 4 added Unreleased lines in `backend/CHANGELOG.md`. The merge is the owner's; CI is pending (see CI) |
| owner-decisions-docs | #506 and #507 closed as not planned citing the owner decision | pending (post-merge) | `gh issue view` today: 506 OPEN, 507 OPEN. Closing is a post-merge step and is not done by the integrator |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner canonical-checkout-guard (`run-checks.py --repo server --paths <5 changed docs>`) | PASS | Summary: PASS 1 (run `server-20261223T021603-34680-2a476d82`) |
| spec | K1 part of READINESS-REVIEW.md unchanged | PASS | all 16 diff hunks start at line 1139 or later; Part K3 starts at line 1137 |
| spec | no 'stay open' claim for #506/#507; no 'signature line stays blank' in K3 | PASS | 0 matches for each grep |
| spec | K3 scoreboard lists C3, C4, C5, C7, C8, H9, H10, H11 OPEN; sign-off condition names exactly those | PASS | K3.1 table: C1, C2, C6 PASS; the other 8 OPEN. K3.7 condition lists the same 8 (C8/H9 written together) |
| spec | ADR summary rows ADR-27..ADR-35 consistent with each ADR status line | PASS | 9 of 9 rows match the accepted date of the ADR's own `**Status:**` line (2026-09-18, 4x 2026-10-02, 2026-10-08, 2026-11-13, 2026-11-26, 2026-12-09) |
| spec | CI green on the PR | pending | runners paused, see CI |
| spec | after merge: #506 / #507 CLOSED, NOT_PLANNED | pending (post-merge) | both OPEN today |

## Regressions
- none run - docs-only change (5 Markdown files under `backend/`); no code or test path touched.

Failing at base: none
Fixed: none

## Edge and failure cases
- K3 D8/D9 confused with K1 D8/D9 - the K3.6.5 text states they are not the K1 decisions - PASS.
- Sign-off claims a criterion PASS - K3.7 states the sign-off turns no OPEN criterion PASS - PASS.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - self-hosted runners cuvara-vm-1 and cuvara-vm-2 are paused by a deploy hold until about 20:37Z; the run lead said not to wait.

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s8-owner-decisions.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none (an earlier NOT_READY was caused by the hub run lead report; the hub fixed it in f78a1df)
- Commands the gate printed: `git push -u origin docs/legal/s8-owner-decisions`; `gh pr create --base develop --head docs/legal/s8-owner-decisions ...`; `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/647
- Title: docs(readiness): record owner decisions of 2026-12-22 (K3 CONDITIONAL GO, G3, ADR rows 27-35, RC plan approved)
- Base: develop   Head: docs/legal/s8-owner-decisions

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| PostgreSQL and Redis restore rehearsal | pending | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51146871975/job/157956772847 |
| Proto bindings up to date | pending | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51146871924/job/157956775276 |
| Test & Build | pending | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51146871936/job/157956774278 |
| Test deploy contracts offline | pending | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51146871924/job/157956776038 |
| Test deploy shell scripts offline | pending | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51146871924/job/157956775971 |
| Test shared / backend/shared | pending | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51146871924/job/157956776206 |

Final state: pending - 6 of 6 checks queued; self-hosted runners paused by a deploy hold (by design). Not watched to completion on the run lead's instruction.

## Cost
- Sessions: 5 for this repo's task (task lead, implementer, review, QA, integrator) plus one earlier integrator session
- Models: implement claude-sonnet-5-5 high; lead claude-opus-5-5 medium; review claude-opus-5-5 high (SAME_MODEL, codex unavailable); qa claude-sonnet-5-5 high; integrator claude-opus-5-5 medium
- Tokens: not recorded

VERDICT: PASS
