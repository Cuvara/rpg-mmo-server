PASS: https://github.com/Cuvara/rpg-mmo-server/pull/670, CI green (15/15 checks pass)

# Run report - s28-g5-prereqs / server (integration)

Candidate SHA: 4c3dba6f5076d7e4c4ca050be04d47665f14af08   (`git rev-parse HEAD` in the QA tree: 4c3dba6f5076d7e4c4ca050be04d47665f14af08 - equal)
QA agent: claude   Implementers: r3-churnjudge-unity, r3b-unplanned-close (merged task branches)
Tree: C:/Workspaces/UnityIndie/feat-measure-s28-g5-prereqs-server

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| r3-churnjudge-unity | adapter reads the Unity TestLab events and produces the prereg verdict fields | PASS | `backend/loadtest/churnjudge/unity.go` (1621 lines) + `cmd/churnjudge-unity`; `TestParseEvents`, `TestParseEventsWallClock`, `TestOpenEventsGzip`, `TestU1CleanPass`, `TestU2GracefulTwoFilesPerUser`, `TestU0Control`, `TestCalibrationIsNotCounted`, `TestRun`, `TestRunCannotJudge` all PASS (38 top-level tests in churnjudge + cmd/churnjudge-unity, 0 failed) |
| r3b-unplanned-close | FAIL for unplanned close without client-side cause, INVALID with it, a test each | PASS | `TestU0Control/session_closed_without_a_client-side_cause_fails_it` (VerdictFail, cause=HeartbeatTimeout) PASS; `TestU0Control/a_close_with_a_client-side_cause_is_invalid` (table: finish error/aborted, error event, crash with no finish -> INVALID; finish completed/left -> FAIL) PASS; also `..._outranks_a_close_without_one`, `a_close_in_a_drop_cell_with_a_client-side_cause_is_invalid`, `a_reconnect_attempt_after_the_unplanned_close_is_judged_with_it` PASS |
| r3b-unplanned-close | prereg amendment dated and labelled post hoc, before any G5 run | PASS | `backend/docs/measurements/2026-12-21-g5-unity-churn-prereg.md` section 15 "Amendment, 2026-12-25 (post hoc, before any G5 run)"; sections 6.1 and 8.2 carry pointers only; section 14 verdict NOT READY; no Unity churn run record in `backend/docs/measurements/` (only prereg; other g5 files are the earlier DC1/downlink records); amendment commit e956c501 precedes code commit cfc31f9c |

## Checks
`run-checks.py --repo server --repo-path . --tier fast --paths <7 changed files>` (evidence run server-20261225T225423-22712-1fb8cece):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest go-vet | PASS | exit 0 |
| fast | server.loadtest go-test | PASS | passed=691, failed=0, skipped=0, discovered=691 |
| fast | server.loadtest go-build | PASS | exit 0 |
| fast | server.loadtest loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest encoding-report-smoke | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |

Plan checks: `go test ./...` in backend/loadtest (both tasks) - PASS, 7 packages ok (churnjudge, cmd/churnjudge-unity, cmd/churnjudge, cmd/faultprobe, cmd/loadtest, cmd/persistcheck, load). No Unity test run (none required).

## Regressions
- Whole backend/loadtest module ran (691 tests, 0 failed), including pre-existing `load` and `cmd/churnjudge` suites the adapter calls (`load.JudgeChurn`).
- `go test -race -count=1 ./churnjudge/...` - 2 packages ok.

Failing at base: none
Fixed: none

## Edge and failure cases
- Close followed by reconnect_attempt - `a_reconnect_attempt_after_the_unplanned_close_is_judged_with_it` - judged with the close (FAIL), not standalone INVALID.
- Reconnect_attempt after a `reconnected` - `a_reconnect_attempt_after_a_reconnected_is_standalone_again` - INVALID.
- Mixed closes in one cell - `a_close_with_a_client-side_cause_outranks_a_close_without_one` - INVALID outranks FAIL, per 15.2.
- Crash (file ends without finish) - table case in `a_close_with_a_client-side_cause_is_invalid` - INVALID.
- Drop cell with client-side close - `a_close_in_a_drop_cell_with_a_client-side_cause_is_invalid` - INVALID.
- Unlanded rejoin - `TestDropWithoutRejoinFails` - FAIL.
- Unreadable inputs - `TestRunCannotJudge`, `TestMalformedLogLineIsInconclusive` - exit 1 / INCONCLUSIVE.

## NOT_RUN
- none

## Findings
- backend/loadtest/CHANGELOG.md (Added entry) nit: says INVALID is a "new verdict value, exit code 3" while README line 553 lists "exit 0 is PASS, 3 FAIL"; code (`unity.go:1538`) returns 3 for every verdict except PASS/NOT_COUNTED, so both are true but README could name INVALID/INCONCLUSIVE under exit 3. Not blocking.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s28-g5-prereqs.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none
- Notes: r1-testlab-churn, r3-churnjudge-unity, r3b-unplanned-close verified SAME_MODEL (fallback: codex unavailable), single verify per subtask.
- Commands the gate printed: `git push -u origin feat/measure/s28-g5-prereqs`; `gh pr create --base origin/develop --head feat/measure/s28-g5-prereqs --title 'G5 Unity churn prerequisites R1-R4' --body-file <report.md>`; `gh pr checks <pr> --watch` (a separate rpg-factory plugin PR is printed too and is outside this integrator's repo)

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/670
- Title: G5 Unity churn prerequisites R1-R4
- Base: develop   Head: feat/measure/s28-g5-prereqs

## CI
Command: `gh pr checks 670 --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160178217341 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160178217245 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160176239953 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697163/job/160174797919 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160174798316 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697166/job/160178974703 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697166/job/160174798466 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160174798773 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160174798637 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160175538725 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160175538701 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160175538784 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160174798748 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160175538753 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51810697287/job/160175538838 |

Final state: green (15 pass, 0 fail, 0 pending)

## Cost
- Sessions: task leads and verify sessions for r3-churnjudge-unity and r3b-unplanned-close, plus this integrator session
- Models: claude-opus-5-5 (implement, verify, integrate; codex unavailable)
- Tokens: not recorded

VERDICT: PASS

🤖 Generated with [Claude Code](https://claude.com/claude-code)
