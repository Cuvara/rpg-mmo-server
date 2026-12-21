PASS: PR pending, CI pending (QA PASS at dc84f706)

# Run report - s3-i4-hp-miss / server (integration)

Candidate SHA: dc84f7069bb99eac7967cd78bc7de571002968ca   (`git rev-parse HEAD` in the QA tree: dc84f7069bb99eac7967cd78bc7de571002968ca - equal)
QA agent: claude   Implementers: g5-hp-miss: claude (plan notes, dc1-record, unity-prereg, gate-docs), codex (harness, dc1-run, fix-1)
Tree: integration checkout of branch test/measure/g5-hp-miss (base origin/develop 385edcf5)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| g5-hp-miss | DC1 hp miss attributed with evidence (combat or defect) | PASS (under run lead decision A, not as written) | The harness now records server DAMAGE/HEAL events and churnjudge judges against the server hp at resume (`backend/loadtest/load/churnjudge_events.go`, `churn_events.go`). The pre-registered re-run (`backend/docs/measurements/2026-12-21-g5-dc1-rerun.md`; `g5-dc1-rerun-dc0-20261221T035158Z`, `g5-dc1-rerun-dc1-20261221T040552Z`) shows 0 hp differences in 400 samples, damage_during_hold 0, and 93501 / 102568 server events observed before dedup. QA re-ran churnjudge on both cells and got CHURNJUDGE PASS: DC0 clean 164/164 and damaged 36/36 restored, DC1 clean 161/161 and damaged 39/39 restored. The 2026-12-14 miss was not reproduced. The tree records it as unattributed, with leading hypothesis (a) post-resume combat (`docs/plans/g5-hp-miss/attribution.md`) and no restore defect shown. Strictly, acceptance as written ("attributed") is not met. The run lead's decision A (leave it NOT REPRODUCED and open, 3-5 extra DC1 cells later) is recorded in the `READINESS-GATES.md` G5 Gap and in the task lead report. |
| g5-hp-miss | G5 row updated with the remaining item (Unity client churn run) and its pre-registration | PASS | `backend/docs/READINESS-GATES.md` G5 Status, Gap ("Remaining item (2026-12-21): the Unity rendered-client churn run") and the evidence-table G5 row all cite `2026-12-21-g5-unity-churn-prereg.md`. That record is marked "PRE-REGISTERED, not run" and has cells (section 4), expected values (section 6), bounds and validity (section 8), and gates (section 11). `READINESS-REVIEW.md` and `backend/CHANGELOG.md` are updated too. |

## Checks
`run-checks.py --repo server --tier fast --paths <branch diff without results/>` at dc84f706 (the dry run with the default paths resolves the same five checks):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest go-vet | PASS | exit 0 |
| fast | server.loadtest go-test | PASS | passed=615, failed=0, skipped=0, discovered=615 |
| fast | server.loadtest go-build | PASS | exit 0 |
| fast | server.loadtest loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest encoding-report-smoke | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |

I also ran `go test ./... -race` in `backend/loadtest` by hand. All 5 packages printed ok: cmd/churnjudge, cmd/faultprobe, cmd/loadtest, cmd/persistcheck and load.

The plan check "churnjudge tests cover the new hp-at-resume rule if added" is PASS. These tests cover it:
- `TestJudgeChurnServerEvents`: explained damage, explained heal, unexplained with coverage, unexplained without an observer (unevaluable), and damage during the hold (fails).
- `TestJudgeChurnHoldBoundaryEvents`.
- `TestJudgeChurnDC100020Shape`.
- `TestJudgeChurnCommittedDC1Unchanged`.
- `TestChurnEventRecorder*` (deduplication across observers, disabled without accounting).
- `TestChurnObserverCoverage`.
- `TestChurnJudgeHoldMarginRoundsAtRecordedHz`.

39 subtests in the Churn/Judge/Event selection PASS with -race.

"CI green on the PR" is NOT_RUN at QA time: no PR exists yet. CI is watched after the PR is opened.

## Regressions
- Only the loadtest module is in the change. No suites outside the owned paths apply.
- Old behaviour: the new churnjudge binary on the committed 2026-12-14 DC1 evidence prints the same result as the stored `churnjudge.txt`: samples 199, clean 168/168, damaged 30/31 restored, "CHURNJUDGE FAIL: 1/31 damaged_before_hold sample(s) not restored". Sample 00020 stays not restored.

Failing at base: none
Fixed: none

## Edge and failure cases
- Old result.json without an events schema: judged exactly as before (CLI re-run above, plus `TestJudgeChurnCommittedDC1Unchanged`). Result: unchanged.
- Damage during the hold: fails the verdict (`TestJudgeChurnServerEvents` "damage during hold"). Result: PASS.
- A difference with no observer: unevaluable, never a pass (subtest "unexplained without observer"). Result: PASS.
- Reproducibility of the recorded cells: QA rebuilt churnjudge at the candidate and re-judged both 2026-12-21 cells. The counts match the committed `churnjudge.txt`. Result: PASS.
- Privacy scan of the added lines: the only IPv4 literals are 127.0.0.1 and 0.0.0.0. There are no cloud host names, no private keys and no access keys. Machine paths are limited to the generic `~/.ssh/id_ed25519` name and remote runner paths. Result: PASS.

## NOT_RUN
- CI on the PR: `gh pr checks <pr> --watch`. Not run because no PR exists at QA time; it is the integrator's step 4.

## Findings
- `docs/plans/g5-hp-miss/attribution.md` (acceptance 1), info: the miss is not attributed as the criterion is written. It rests on run lead decision A (open G5 item, extra DC1 cells later). Expected fix: none in this PR; the follow-up is the extra DC1 cells.
- Review nits carried from task review 56ed271e (non-blocking):
  - The `churnjudge.go` damaged bracket may exceed damaged_before_hold.
  - The reattach-nil no_observer branch is untested.
  - The comment and the margin disagree in `churnjudge_events.go`.

## Gate
Command: `factory-pipeline.py gate s3-i4-hp-miss.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr)
- Blockers: none
- Commands the gate printed: `git push -u origin test/measure/g5-hp-miss`; `gh pr create --base develop --head test/measure/g5-hp-miss --title '...' --body-file <report>`; `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/637 (run lead merged origin/develop 514903bd into the topic to resolve a backend/CHANGELOG.md conflict, keeping both entries)
- Title: rpg-mmo-server measure: G5 DC1 hp-miss attribution (combat after resume vs restore bug) and churn gate update
- Base: develop   Head: test/measure/g5-hp-miss

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: task lead, implementers (dc1-record, unity-prereg, harness, dc1-run, gate-docs, fix-1), two verify sessions, integrator (this session)
- Models: dc1-record, unity-prereg and gate-docs on claude-sonnet-5-5; plan notes by the task lead (claude); harness on codex gpt-6.1-sol (medium); dc1-run on codex (xhigh); fix-1 on codex (high); review and task QA on claude-opus-5-5 (high); integrator on claude-opus-5-5 (medium)
- Cloud VM: one session, run window 03:51:27Z-04:21:38Z on 2026-12-21, under the deploy hold (cleared 04:20:44Z)
- Tokens: not recorded

VERDICT: PASS
