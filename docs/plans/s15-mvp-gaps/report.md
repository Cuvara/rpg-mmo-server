PENDING: integration QA PASS at 36e3ab05; gate, push, PR and CI follow this commit (final state in the report sent to the run lead).

# Run report - s15-mvp-gaps / server (integration)

Candidate SHA: 36e3ab055e18c2b5fdd1153385e9068820fd0f54   (`git rev-parse HEAD` in the QA tree: 36e3ab055e18c2b5fdd1153385e9068820fd0f54 - equal)
The spec named be0865197f7fee0ef000a86bc3dd72538e68a2d6; HEAD matched it at start. Per the session note the integrator then added one commit on the topic, `36e3ab05 docs(changelog): record G5 Unity churn readiness check NOT READY` (backend/CHANGELOG.md, one line), and QA ran at that HEAD.
QA agent: claude   Implementers: cmd-roundtrip, capacity-g1-g6, g5-unity-churn (merged into feat/mvp/s15-mvp-gaps)
Tree: C:/Workspaces/UnityIndie/s15-mvp-gaps-int-server (integration checkout, branch feat/mvp/s15-mvp-gaps)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| cmd-roundtrip | registered handler round trip proven in CI | PASS locally / CI NOT_RUN | `go test -tags integration -run TestCustomerCommand -race -count=1 -v` on Windows: `--- PASS: TestCustomerCommand_RegisteredRoundTrip (22.96s)` (json, proto), `--- PASS: TestCustomerCommand_UnregisteredRange (3.17s)` (json, proto), `ok ... 28.843s`. The Linux PR CI run is pending: no push in this session |
| cmd-roundtrip | test hook cannot be enabled in production builds | PASS | `dotnet publish GameServer/GameServer.csproj -c Release -p:CustomerCommandTestHook=true` exits 1 with `error GSCMD001` (GameServer.csproj:32) and writes no output; default build removes `Commands/TestHook/**` (GameServer.csproj `Compile Remove`), activation in Program.cs is `#if CUSTOMER_COMMAND_TEST_HOOK`; guard test `CustomerCommandTestHookTests.GameServerAssembly_DoesNotContainTheTestHook` passes (5 of 5 tests in the class) |
| capacity-g1-g6 | per-game-server player ceiling stated with run ids | PASS (as a per-shape bracket) | TIER-SIZING.md and READINESS-GATES.md G1: 2 vCPU / 512 MiB last pass 100 / first fail 125 at 8.33 ms (`g1cs3-20261225-cpu200-p100-r1..r3`, `-p125-r1..r3`), 1 vCPU anchor 4.85 ms (`g1cs3-20261225-cpu100-p100-r1..r3`). The docs state it as a bracket per container shape and explicitly not a capacity (ADR-7); that wording is required by ADR-7 and accepted here |
| capacity-g1-g6 | G1 and G6 verdicts updated | PASS | READINESS-GATES.md G1 third-attempt row and G6 Nakama login round 2 row; TIER-SIZING.md rows "G1 CPU shapes third attempt" and "G6 Nakama login round 2" (`g6n2-*`, gate PASS 11 of 11 valid Nakama cells) |
| g5-unity-churn | G5 verdict recorded with run id | PASS (NOT READY, no run id exists) | `backend/docs/measurements/2026-12-21-g5-unity-churn-prereg.md` section 14: NOT READY, R1-R3 not met, no cell started so no run id exists; G5 gap row in READINESS-GATES.md and G5b row in READINESS-REVIEW.md; CHANGELOG line added in 36e3ab05 |

## Checks
`run-checks.py --repo server --repo-path . --tier fast --paths <changed gameserver-dotnet, integration_test, docs and analyzer paths>` (evidence `C:\Users\duycu\.local\state\rpg-factory\evidence\ee8bb0b032b6\runs\server-20261225T060111-26868-4b761132.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet dotnet-test | PASS | total=4737, passed=4548, failed=0, skipped=189 |
| fast | server.gameserver-dotnet verify-test-counters | PASS | exit 0 |
| fast | server.bench dotnet-build / dotnet-test | PASS | shared output with the rows above |
| fast | server.integration-test go-vet-integration | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | aot-publish | HUMAN_REQUIRED | not approved in this session; runs in ci-dotnet.yml |
| extended | integration-e2e (full suite) | HUMAN_REQUIRED | only `-run TestCustomerCommand` ran locally (above) |
| external | ci-dotnet, ci-integration | NOT_RUN | no push or PR in this session |

Analyzer verdicts (run on copies of the committed raw results in a temp directory, nothing in the tree changed):
| Check | State | Evidence |
|---|---|---|
| G1 r3 `analyze.py` | PASS (reproduces) | exit 0, 30 runs; as registered: cpu200 BRACKETED 100/125 at 8.33 (fail) and 16.67 (mixed), cpu050 INCONCLUSIVE at both; A1 (post hoc): cpu050 BRACKETED 75/100. Regenerated `summary.json` byte-identical to the committed one (diff 0 lines) |
| G6 r2 `analyze.py` | PASS (reproduces) | exit 0, `gateway auth gate on nak cells: {"nak_cells_valid": 11, "gate_pass": true}`; `--self-test` OK; regenerated `summary.json` byte-identical (diff 0 lines) |
| Host-gate pre-check recorded | PASS | G1: per-cell `gate-1-{loadavg.txt,status.json,vmstat.log}` under `loadtest/results/2026-12-25-g1-cpu-shapes-r3/f0c1849/separate/<run id>/`; G6: `prerun-gate.txt` per cell under `loadtest/results/2026-12-25-g6-nakama-login-r2/f37323c/server/<run id>/` |
| G5 pre-registration followed or deviations listed | PASS | section 14 states no cell started, no prerequisite replaced by a manual step, sections 1-13 not edited |

## Regressions
- Full gameserver-dotnet suite (4737 discovered, 0 failed) and `go vet` for integration_test ran. Go shared and gateway suites were not run: no Go source outside integration_test changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- Publish with the test hook property - `dotnet publish ... -p:CustomerCommandTestHook=true` - refused with GSCMD001, exit 1, no output directory.
- Unregistered customer opcodes stay unknown with the hook installed - `TestCustomerCommand_UnregisteredRange` (json, proto) and `OtherCustomerOpcodes_StayUnknownOpcode` - PASS.
- Refused command does not advance state - `Refuse_AnswersIntegrationRefused_AndTheNextEchoCounterContinuesTheCount` - PASS.
- G1 0.5 vCPU shape stays INCONCLUSIVE as registered with A1 labelled post hoc (allowed by the check) - confirmed in the record sections 3.13, 5 and 8 and in the analyzer output.

## NOT_RUN
- PR CI (ci-dotnet.yml, ci.yml incl. `go test -tags integration -run TestCustomerCommand -race` on Linux) - `gh pr checks <pr> --watch` - no push or PR by session instruction.
- aot-publish and full integration-e2e - `run-checks.py ... --approve aot-publish --approve integration-e2e` - extended, not approved; both run in PR CI.
- Container suites - Docker is off on this PC; left to PR CI.

## Findings
- none

## Base merge
`git fetch origin`; `git merge-base --is-ancestor origin/develop HEAD` returned true, so the topic already contains the repo base (`origin/develop`, plan repos.base). No merge commit was made and the QA above stands for the candidate tree. The STALE fast check (`verify-test-counters`, stale only because of this untracked report) is re-run after the report commit.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s15-mvp-gaps.plan.json`   Result: recorded in the final report sent to the run lead (this file is committed before the gate runs).

## PR
- URL: opened after the gate is READY_FOR_PR; recorded in the final report sent to the run lead.
- Base: develop   Head: feat/mvp/s15-mvp-gaps

## CI
Command: `gh pr checks <pr> --watch`. Results are recorded in the final report sent to the run lead.

## Cost
- Sessions: 3 task leads with implement, review and QA sessions each (cmd-roundtrip, capacity-g1-g6, g5-unity-churn), plus the server integrator.
- Models: implement claude-sonnet-5-5 high; lead claude-opus-5-5 medium; review claude-opus-5-5 high (SAME_MODEL, codex unavailable); QA claude-sonnet-5-5 high (SAME_MODEL, codex unavailable); integrator claude-opus-5-5.
- Tokens: not recorded

VERDICT: PASS
