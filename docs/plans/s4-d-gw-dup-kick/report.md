PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-gw-dup-kick / server (integration)

Candidate SHA: 0f18f6d57d4df180c04c313bb380b059acd48d1c   (`git rev-parse HEAD` in the QA tree: 0f18f6d57d4df180c04c313bb380b059acd48d1c - equal)
QA agent: claude   Implementers: gw-dup-kick (docs-design, shared-ownership, gateway-kick, integration-e2e; commits co-authored by Claude Opus 5.5)
Tree: C:/Workspaces/UnityIndie/int-dup-kick (integration checkout, branch feat/gateway/dup-login-kick)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| gw-dup-kick | second login on another gateway instance kicks the first session (integration test) | PASS | `--- PASS: TestCrossGatewayDupLoginKick (0.06s)` (backend/integration_test/dup_login_cross_gateway_e2e_test.go:34), run with `go test -tags integration -v -race -timeout 300s ./...` |
| gw-dup-kick | simultaneous logins on two instances end with exactly one live session (test) | PASS | `--- PASS: TestCrossGatewayDupLoginRace (40.20s)` (dup_login_cross_gateway_e2e_test.go:57): 20 rounds, concurrent MsgAuth on both replicas, asserts `live == 1`, Redis owner equals winner, winner completes EnterWorld |
| gw-dup-kick | a crashed owner instance does not block a new login (test) | PASS | `--- PASS: TestCrossGatewayDupLoginOwnerCrash (0.09s)` (dup_login_cross_gateway_e2e_test.go:128): subtests `seeded_dead_owner` and `stopped_owner_without_session_release` (owner stopped, release suppressed, residue verified, B logs in and enters world) |
| gw-dup-kick | no wire protocol change | PASS | `git diff origin/develop...HEAD -- backend/shared/proto backend/shared/messages` = 0 lines; no file under backend/gameserver-dotnet changed. Only the internal Redis stream `events:gateway_kick` payload gains `old_session_token` (gateway-to-gateway, not client wire); `events:kick` payload unchanged (backend/gateway/docs/API.md) |

## Checks
`run-checks.py --repo server --paths <31 branch-diff paths> --tier all --approve integration-e2e`
(evidence: C:\Users\duycu\.local\state\rpg-factory\evidence\ee8bb0b032b6\runs\server-20261216T102257-27132-818d8a86.json)
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.shared go-vet | PASS | exit 0 |
| fast | server.shared go-test (`go test ./... -v -race -timeout 60s`) | PASS | passed=1099, failed=0, skipped=0 |
| fast | server.gateway go-vet | PASS | exit 0 |
| fast | server.gateway go-test (`go test ./... -v -race -timeout 60s`) | PASS | passed=716, failed=0, skipped=1 |
| fast | server.gateway go-build | PASS | exit 0 |
| fast | server.nakama go-vet / go-test / go-build | PASS | test passed=1203, failed=0 |
| fast | server.smoketest go-vet / go-test / go-build | PASS | test passed=119, failed=0 |
| fast | server.loadtest go-vet / go-test / go-build / shell-syntax / encoding-report-smoke | PASS | test passed=585, failed=0 |
| fast | server.verify-probe go-vet / go-build | PASS | exit 0 |
| fast | server.integration-test go-vet-integration | PASS | exit 0 |
| extended | server.integration-test integration-e2e (`go test -tags integration -v -race -timeout 300s ./...`) | PASS | passed=79, failed=0, skipped=0 |
| external | server.integration-test ci-integration | HUMAN_REQUIRED | runs on the PR (CI) |
| external | server.nakama nakama-plugin-image | HUMAN_REQUIRED | Docker plugin build; nakama code not changed by this plan |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |

Summary: PASS 21, HUMAN_REQUIRED 2, FAIL 0.

## Regressions
- Suites outside the owned paths that ran, with counts: nakama 1203/0, smoketest 119/0, loadtest 585/0, full integration suite 79/0 (includes existing singleflight e2e modified by this branch).

Failing at base: none
Fixed: none

## Edge and failure cases
- Same-gateway duplicate login still kicks locally - `TestDupLoginSameGatewayStillKicks` - PASS
- Supersede before EnterWorld (no jti/server id) - asserted in `TestCrossGatewayDupLoginKick` (previous.JoinTokenJTI empty) - PASS
- Concurrent logins (20 rounds) - `TestCrossGatewayDupLoginRace` - PASS, race detector on
- Crashed owner residue in Redis - `TestCrossGatewayDupLoginOwnerCrash/*` - PASS
- Fencing tokens, legacy jti events, post-claim verify, owned update fenced during mutation, TTL refresh only by owner - gateway/server/ownership_test.go, gateway/session/ownership_test.go, shared/storage/ownership_test.go (memory + Redis store) - PASS within the gateway and shared go-test counts above

## NOT_RUN
- ci-integration - CI job on the PR - pending until PR is opened
- nakama-plugin-image - `cd backend/deploy && make plugin` - external Docker build; nakama module untouched

## Findings
- none

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-gw-dup-kick.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr)
- Blockers: none. Note: server open items nakama-plugin-image HUMAN_REQUIRED, ci-integration HUMAN_REQUIRED (CI covers the latter)
- Commands the gate printed: `git push -u origin feat/gateway/dup-login-kick`; `gh pr create --base develop --head feat/gateway/dup-login-kick --title 'rpg-mmo-server gateway: cross-instance duplicate-login kick (K2 E4 4.3, Sprint 6 R7 part 2)' --body-file <report.md>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server gateway: cross-instance duplicate-login kick (K2 E4 4.3, Sprint 6 R7 part 2)
- Base: develop   Head: feat/gateway/dup-login-kick

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: not run - PR not yet opened

## Cost
- Sessions: 4 subtask implementers (docs-design, shared-ownership, gateway-kick, integration-e2e), task QA, integrator (this session)
- Models: integrator claude claude-opus-5-5; subtask models per the plan's dispatch records
- Tokens: not recorded

VERDICT: PASS
