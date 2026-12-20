PENDING: docs-only integration QA PASS and gate READY_FOR_PR; PR creation and CI validation follow this report commit. The measurement outcome remains BLOCKED and G3 remains OPEN.

# Run report - s6-d-g3-clean-host / server (integration)

Candidate SHA: 3a1316549fad3f358731f52fe467e5876d0922eb (`git rev-parse HEAD` in the independent QA tree: equal).
QA agent: codex. Implementer: g3-soak / codex. No subagents.
Tree: C:/Workspaces/UnityIndie/int-g3-clean-host. Branch: test/measure/g3-clean-host.

## Acceptance criteria

Run-lead message msg_bc7e41755005 accepts the BLOCKED feasibility outcome for delivery as a docs-only PR. Follow-up dispatch ctx_0199b5f65e29 authorizes refreshing the integrated-tree fast checks and completing delivery. PASS describes the accepted documentation deliverable; it does not establish a clean-host soak or a #473 cause.

| Task | Criterion | State | Evidence |
|---|---|---|---|
| g3-soak | Preflight P1-P7 and S01/S04 PASS on a clean host with run ids | DEFERRED | Measurement record sections 1-2: 0 preflight, 0 S01, 0 S04 runs and 0 new run ids. Linux host cannot run the pinned Windows/WSL harness. |
| g3-soak | One-hour rendered-client S09 with run id, or BLOCKED with costed options | PASS for BLOCKED alternative; S09 DEFERRED | Record sections 2 and 4 document feasibility failure and compare Windows EC2, a Linux harness port and a free owner-workstation window; 0 S09 runs. |
| g3-soak | #473 closed with evidence or its cause filed | DEFERRED | #473 remains OPEN. Comment issuecomment-7782610151 states no run and no closure; section 3.4 pre-registers attribution without claiming a cause. |
| g3-soak | G3 status updated with evidence; dedicated instance stopped afterwards | PASS | READINESS-GATES.md:73; READINESS-REVIEW.md:64,213. Independent AWS query confirms i-06c39713c4bc8202d stopped, Linux/UNIX, c7i-flex.large; 2 vCPU, 4096 MiB, no GPU. No infrastructure mutation by integration QA. |
| g3-soak | Documentation pre-registration and issue updates | PASS | 4 Markdown implementation files, 267 insertions and 2 deletions, 0 code files. Plan commits 972b6b84, 4a3a3868 and 5339f39c precede any future run. All 3 issues have blocked-status comments and remain OPEN. |

## Checks

Executed with RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie and Windows Python 3.14:

`run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/int-g3-clean-host --paths backend/docs/measurements/ backend/docs/READINESS-REVIEW.md backend/docs/READINESS-GATES.md backend/docs/TIER-SIZING.md backend/loadtest/ backend/deploy/docs/ backend/CHANGELOG.md docs/plans/g1-ab/ --tier fast`

| Tier | Module | Check | State | Evidence / reason | Time |
|---|---|---|---|---|---|
| fast | server.loadtest | go-vet | PASS | exit 0 | 1.4 s |
| fast | server.loadtest | go-test | PASS | passed=585, failed=0, skipped=0, discovered=585 | 1.1 s |
| fast | server.loadtest | go-build | PASS | exit 0 | 1.1 s |
| fast | server.loadtest | loadtest-shell-syntax | PASS | exit 0 | 0.2 s |
| fast | server.loadtest | encoding-report-smoke | PASS | exit 0 | 0.3 s |
| fast | runner | canonical-checkout-guard | PASS | canonical checkout C:/Workspaces/UnityIndie/rpg-mmo-server unchanged | - |

Summary: PASS 6, exit 0. Evidence: C:/Users/duycu/.local/state/rpg-factory/evidence/ee8bb0b032b6/runs/server-20261217T024002-4016-2d3ea92d.json, at candidate 3a1316549f.

| Tier | Check | State | Evidence |
|---|---|---|---|
| manual | Candidate identity and diff | PASS | HEAD matched dispatched candidate; git diff --check origin/develop...HEAD returned exit 0, 0 errors. |
| manual | Harness citations | PASS | README/util.py and S01 v2, S04 v3, S09 v5 at pinned harness e367f27 match quoted requirements and values. |
| manual | Evidence-loss and invalid-run handling | PASS | Plan preserves all 3 trace files before teardown, checks row counts and drop counters, makes missing evidence INCONCLUSIVE and dirty-host runs invalid. Plan review only. |
| manual | Issues | PASS | 3/3 OPEN; comments verified: #473 issuecomment-7782610151, #506 issuecomment-7782611224, #507 issuecomment-7782611977. |
| manual | Test-slot cleanup | PASS | Started 0 tests/run-all.sh processes; 0 matching checkout slots before verdict/report. |
| external | PR CI | PENDING | Validation follows PR creation. |

Independent QA report: C:/Users/duycu/.local/state/rpg-factory/pipeline/s6-d-g3-clean-host/integration-server-qa.md. QA PASS recorded at the exact candidate before the initial gate. The follow-up fast-tier run closes that gate's stale-evidence blocker.

## Regressions

- Loadtest Go regression suite: 585 passed, 0 failed, 0 skipped, race enabled. Vet, build, shell syntax and encoding-report smoke all passed.
- Testlab code unchanged; its unit tests are not applicable to this docs-only change. No Unity Editor or Unity test resource started.
- Failing at base: none established. Fixed: no code defect; five stale check records refreshed.

## Edge and failure cases

- Linux host with Windows-only testlab: no preflight bypass, no fabricated run ids or cause.
- Missing trace siblings, trace drops, unavailable P3 and dirty-host invalidation are handled explicitly in the plan.
- Future CPU/render feasibility remains unmeasured and requires a short S01 probe or owner decision.
- First follow-up check run reported go-build FAIL despite exit 0 because relocating the earlier blocker report changed the tree during that check; after relocation finished, all six rows passed on a stable tree.

## NOT_RUN

- DEFERRED: testlab.py preflight-soak; testlab.py run S01; testlab.py run S04 (three runs); testlab.py run S09 --duration 3600 --snapshot-trace --keep-stack. No compatible dedicated host exists in the accepted scope.
- No new soak, infrastructure start or Unity player build was attempted.

## Findings

- No blocking documentation defect found in the accepted scope.
- Measurement feasibility remains BLOCKED. G3 and #473/#506/#507 remain OPEN. Preflight, S09 and #473 attribution remain DEFERRED pending the owner host decision.

## Gate

Command: `factory-pipeline.py gate C:/Users/duycu/.claude/plans/s6-d-g3-clean-host.plan.json`
Result: READY_FOR_PR, exit 0 after fresh integrated-tree evidence. Blockers: none.

Delivery commands: git push -u origin test/measure/g3-clean-host; gh pr create --base develop --head test/measure/g3-clean-host --body-file docs/plans/s6-d-g3-clean-host/report.md; gh pr checks <pr> --watch. The gate printed origin/develop as base; the GitHub branch name is develop.

## PR

- URL: pending creation after the report commit.
- Title: docs(measure): record blocked G3 clean-host feasibility and pre-register soak.
- Base: develop. Head: test/measure/g3-clean-host.

## CI

Command: `gh pr checks <pr> --watch`.

| Check | State | Link |
|---|---|---|
| PR checks | pending PR creation | pending |

Final state: pending; final delivery evidence will replace this section.

## Cost

- Sessions: 1 continuing integration session with 2 dispatched tasks; 0 subagents. Prior implementation/lead/review/QA sessions are recorded in pipeline state.
- Configured model for this worker: gpt-6.1-sol, high effort. Prior models per pipeline status: implementer gpt-6.1-sol medium, lead claude-opus-5-5 medium, review claude-opus-5-5 high, task QA claude-sonnet-5-5 high.
- Tokens: not recorded.
- Dedicated instance not started by the measurement task; no infrastructure mutation by integration QA.

VERDICT: PASS
