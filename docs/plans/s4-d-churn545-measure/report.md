PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-churn545-measure / server (integration)

Candidate SHA: 427592471090b76fccdd7d264bc134ed473f9297   (`git rev-parse HEAD` in the QA tree: 427592471090b76fccdd7d264bc134ed473f9297 - equal)
QA agent: claude   Implementers: churn545-measure (burst-harness, churn545-runs, persistcheck-exception, readiness-docs): claude
Tree: C:/Workspaces/UnityIndie/int-churn545 (integration checkout, branch test/measure/churn545-fix)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| churn545-measure | three cells x2 with run ids, zero save failures or a filed issue with evidence | PASS | 6 run directories under `backend/loadtest/results/2026-12-15-churn545-fix-2fb2ce8/`: `churn545-c0-r1-20261215T180049Z`, `c1-r1-...T181419Z`, `c2-r1-...T182805Z`, `c0-r2-...T184226Z`, `c1-r2-...T185555Z`, `c2-r2-...T190944Z`. Independent re-grep of each `gameserver.log`: `Failed to save player` 0, `53300` 0, `too many connections` 0 in all 6. Record `backend/docs/measurements/2026-12-15-churn545-fix.md` §7: 6 of 6 PASS, retries 0, final failures 0; `metrics-after.txt` per record §5.1 |
| churn545-measure | gamestate rows verified against bot state | PASS | persistcheck rebuilt at HEAD (includes the `exception`-field fix of 70d1999b) and re-run by QA on the stored files of all 6 cells (`-since teardown.start_utc -until settle-end-utc`): exit 0 in 6 of 6, 25 `match` lines per cell (150/150), `players=25 failed_save=0 53300=0 too_many_connections=0 retries=0 final_failures=0`; `player-states.csv` has 25 rows per cell; stored `persistcheck-exit.txt` 0 in all 6. Reference is the server `hold_state` line; bot `last_self` comparison is in record §5.1 (25/25 graceful; abrupt cells differ by the documented 3.3 s dead-link window) |
| churn545-measure | READINESS-REVIEW condition 14 updated with evidence | PASS | `backend/docs/READINESS-REVIEW.md` condition 14 struck through and marked "Done 2026-12-15, PASS on all six cells" with run ids and record §7; G5 row updated with the six run ids and the §6.2 hp-0 finding; `backend/docs/TIER-SIZING.md` G5 paragraph updated |
| churn545-measure | VM restored and hold cleared | PASS (record evidence; VM not re-inspected by QA, read-only) | Record §10: hold `/var/lib/rpg-deploy-control/deploy-hold` removed 19:24:09Z, `./stack.sh health` all OK, `/status` players_online 0, same containers/images (`ae798d7c`), VM checkout `2f24ae0a` clean, generator VM stopped, samplers and tunnels stopped. Last cell `deploy-hold-after.txt` shows the hold owned by `task=churn545-measure` with `expires=2026-12-15T20:21:44Z` (so it lapses even if removal had failed). GitHub: CD run 49601240533 (develop push 17:21Z) "Check measurement deploy hold" success and deploy jobs skipped, i.e. the hold was honoured |

## Checks
`run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/int-churn545 --tier fast` (evidence `server-20261216T024508-31308-fc133968.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest go-vet | PASS | exit 0 |
| fast | server.loadtest go-test | PASS | passed=564, failed=0, skipped=0, discovered=564 |
| fast | server.loadtest go-build | PASS | exit 0 |
| fast | server.loadtest loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest encoding-report-smoke | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| manual | `go vet ./... && go test ./... -race -count=1` in backend/loadtest | PASS | 5 of 5 packages ok (churnjudge, faultprobe, loadtest, persistcheck, load) |
| external | CI green on the PR | NOT_RUN at QA | PR not yet opened; watched in integrator step 4 |

## Regressions
- Suites outside the owned paths: none run - the diff touches only `backend/loadtest/**`, `backend/docs/**` and `docs/plans/**`; no game server, gateway or shared code changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- persistcheck SQLSTATE in `exception` field - covered by the new unit test in `cmd/persistcheck/main_test.go` (70d1999b) and by the HEAD re-run on real logs (counts 0, consistent with raw grep 0).
- Committed results leak addresses - grep of all 7 `gameserver.log` files for dotted IPv4 (excluding 127.0.0.1 / 0.0.0.0) found none.
- Connection peak - `pg-peak.txt` per cell: gs_total 5, map01 4, map02 1, db_nonsuper 5, role_limit 20 in all 6.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not opened at QA time (integrator step 4).
- VM state re-inspection - SSH to the test VM - QA is read-only; relies on record §10.

## Findings
- backend/docs/measurements/2026-12-15-churn545-fix.md:440 nit - follow-up 1 (persistcheck reads only `msg`) is resolved by 70d1999b on this branch but still reads as open; also results README:86. Expected fix: mark follow-up 1 done in a later docs pass (statement stays true for the 2fb2ce8 binary that ran).
- (info) CD run 49601240533 (develop push 17:21Z) skipped its deploy under the measurement hold and was not re-run after the hold cleared; the VM stays on `2f24ae0a`. Not a defect of this task.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-churn545-measure.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none
- Notes: `churn545-measure: subtask churn545-runs SAME_MODEL (single verify)`
- Commands the gate printed: `git push -u origin test/measure/churn545-fix`; `gh pr create --base origin/develop --head test/measure/churn545-fix --title '...' --body-file <report>`; `gh pr checks <pr> --watch`. The PR is opened with `--base develop` (the remote branch name; `origin/develop` is not a valid base for `gh`).

## PR
- URL: pending
- Title: rpg-mmo-server: measure the #545 save-on-removal fix under a 25-player simultaneous release (Sprint 6 R4, K1 condition 14)
- Base: develop   Head: test/measure/churn545-fix

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Cost
- Sessions: task lead with 5 workers (Orca run `run_4dfa1f4600ae`), 1 reviewer/verify session, 1 integrator (this session)
- Models: claude-opus-5-5 for the integrator; task sessions per their `*.model.json` records
- Tokens: not recorded

VERDICT: PASS
