PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-alloc-reserve-fix / server (integration)

Candidate SHA: 9e6f0cf28f9808448529f111368ee681db000530   (`git rev-parse HEAD` in the QA tree: 9e6f0cf28f9808448529f111368ee681db000530 - equal)
QA agent: claude   Implementers: alloc-reserve-fix subtasks go-reserve, cs-publish, e2e, fix-1, vm-g6 (commits co-authored by Claude Opus 5.5)
Tree: C:/Workspaces/UnityIndie/int-alloc-reserve (integration checkout, branch fix/gateway/alloc-reserve-count)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| alloc-reserve-fix | Each admitted user consumes exactly one slot (unit and integration tests) | PASS | Go: `TestAllocationCoordinatorAdmittedReservationCountedOnce`, `TestAllocationCoordinatorAdmissionRampToCapacity`, `TestAllocationCoordinatorAdmittedRequesterAtFullCapacity` (backend/shared/storage/redisstore/allocation_admissions_test.go:114,145,185) inside shared go-test 1143/0/0. C#: `AdmissionPublicationTests` (9 tests, GameServer.Tests/Registry/AdmissionPublicationTests.cs) inside dotnet-test 3990/0/31. Integration: `TestAllocationAdmissions_RealGameServer` (backend/integration_test/alloc_admissions_e2e_test.go:29, gateways_1 and gateways_2 admit capacity 8 of 8 with reservations still live) inside integration-e2e 89/0/0 |
| alloc-reserve-fix | No admission above capacity under concurrent cross-gateway reserve (test) | PASS | `TestAllocationCoordinatorAdmissionsConcurrentGateways` (allocation_admissions_test.go:220): 64 contenders on two coordinators, committed 0 and 7, asserts successes = capacity - committed and final ZCARD = capacity; e2e test refuses users capacity+1..capacity+3 through 1 and 2 gateways |
| alloc-reserve-fix | 100/100 admitted at capacity 100 in the rerun ramp, churn and two-gateway cells with run ids | PASS | backend/docs/measurements/2026-12-16-alloc-reserve-fix-g6.md section 6: ag6f-ramp-p100-r2-20261216T113128Z, ag6f-ramp-p100-r3-20261216T114954Z, ag6f-churn-p100-r1-20261216T113543Z, ag6f-churn-p100-r2-20261216T115405Z, ag6f-2gw-ramp-p100-r1-20261216T114110Z, ag6f-2gw-ramp-p100-r2-20261216T114531Z all 100/100 joined, slot full 0, above-capacity samples 0. Invalid ramp r1 (loopback advertise address, operator error) retained and labelled INVALID, not counted |
| alloc-reserve-fix | G6 100-player reading recorded against the PR #606 baseline | PASS | Same record sections 3, 6 and 9: auth p99 4.50-4.90 ms against PR #606 bounds 9.12 ms (ramp, two-gateway) and 9.82 ms (churn); 0 non-ok auth; verdict PASS; backend/docs/READINESS-GATES.md updated |
| alloc-reserve-fix | VM restored and hold cleared | PASS | Retained evidence only (not re-probed on the VM; QA is read-only): cleanup/restore.txt images and compose hashes restored=true and health OK; cleanup/holds-clear.txt; cleanup/runner-restarted.txt; cleanup/generator-final-state.json instance stopped 2026-12-16T12:07:14Z |

## Checks
Run 1 (`run-checks.py --repo server --paths <36 changed non-evidence paths + report.py> --tier all --approve integration-e2e`, evidence runs/server-20261216T193130-28224-7464c3de.json):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.shared go-vet | PASS | exit 0 |
| fast | server.shared go-test | PASS | passed=1143, failed=0, skipped=0 |
| fast | server.gateway go-vet | PASS | exit 0 |
| fast | server.gateway go-test | PASS | passed=805, failed=0, skipped=1 |
| fast | server.gateway go-build | PASS | exit 0 |
| fast | server.nakama go-vet / go-test / go-build | PASS | go-test passed=1203, failed=0, skipped=0 |
| fast | server.smoketest go-vet / go-test / go-build | PASS | go-test passed=119, failed=0, skipped=0 |
| fast | server.loadtest go-vet / go-test / go-build / loadtest-shell-syntax / encoding-report-smoke | PASS | go-test passed=585, failed=0, skipped=0 |
| fast | server.verify-probe go-vet / go-build | PASS | exit 0 |
| fast | server.gameserver-dotnet dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet dotnet-test | FAIL (run 1) | total=4021, passed=3987, failed=3, skipped=31 - see Edge and failure cases |
| fast | server.integration-test go-vet-integration | PASS | exit 0 |
| extended | server.integration-test integration-e2e (approved: plan check) | PASS | passed=89, failed=0, skipped=0 |
| fast | server.ci python-compile | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |

Run 2 (`--only` the dotnet checks, evidence runs/server-20261216T194445-12804-9855308e.json):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet dotnet-test | PASS | total=4021, passed=3990, failed=0, skipped=31 |
| fast | server.gameserver-dotnet verify-test-counters | PASS | exit 0 |
| fast | server.bench dotnet-build / dotnet-test | PASS | shared output, 3990/0/31 |
| fast | runner canonical-checkout-guard | PASS | unchanged |

The 31 skips are benches, golden/contract generators, a stub-proof report writer and two concurrency stress tests (env-gated), the expected class.

## Regressions
- Suites outside the owned paths that ran, with counts: nakama go-test 1203/0/0, smoketest 119/0/0, loadtest 585/0/0, integration-e2e 89/0/0, full dotnet 3990/0/31.

Failing at base: none known (not run at base)
Fixed: none

## Edge and failure cases
- dotnet-test run 1 failures: `RegistrationServiceTests.WipedRegistry_IsRepairedByTheNextHeartbeat_WithNoIntervention` (empty value after 13 s), `JoinTokenSecretTests.Join_TokenSignedWithAuthSecret_RejectedWhenSplitActive` (null join response after 13 s), `AtomicAdmissionTests.ConcurrentJoins_AgainstCapacityC_AdmitExactlyC` (null join response after 14 s). All three are timeout shapes during a loaded machine (other sessions plus the parallel integration-e2e run). Re-run in isolation 3 times with `dotnet test -c Release --no-build --filter ...`: 13/13 passed each time (39/39); full suite re-run: 3990/0. Graded timing flakes, not a regression; RegistrationServiceTests is touched by this branch, so it is listed as a finding to watch.
- Capacity+1 refusal on the VM: not probed by the measurement (stops at 100); covered by the integration test.

## NOT_RUN
- aot-publish - `run-checks.py --approve aot-publish` - extended, no csproj/serialization change; covered by CI ci-dotnet.
- nakama-plugin-image, ci-dotnet, ci-integration, ci-run - external; CI on the PR is checked after the PR opens (integrator step 4).

## Findings
- backend/gameserver-dotnet/GameServer.Tests/Registry/RegistrationServiceTests.cs:146 nit `WipedRegistry_IsRepairedByTheNextHeartbeat_WithNoIntervention` failed once under machine load (13 s wait), passed 4 times after; watch for flakiness in CI.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-alloc-reserve-fix.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none
- Notes: nakama-plugin-image HUMAN_REQUIRED, aot-publish STALE, ci-dotnet HUMAN_REQUIRED, ci-integration HUMAN_REQUIRED, ci-run HUMAN_REQUIRED
- Commands the gate printed: `git push -u origin fix/gateway/alloc-reserve-count`; `gh pr create --base origin/develop --head fix/gateway/alloc-reserve-count --title 'rpg-mmo-server: fix the allocation reservation double count (#612) and re-read G6 at 100 players' --body-file <report>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server: fix the allocation reservation double count (#612) and re-read G6 at 100 players
- Base: develop   Head: fix/gateway/alloc-reserve-count

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: not run - PR not yet opened

## Cost
- Sessions: task lead, subtask implementers (go-reserve, cs-publish, e2e, fix-1), vm-g6 measurement worker, verify session, integrator (this session)
- Models: implementers and measurement worker claude claude-opus-5-5 (per commit trailers); integrator claude claude-opus-5-5 (medium)
- Tokens: not recorded

VERDICT: PASS
