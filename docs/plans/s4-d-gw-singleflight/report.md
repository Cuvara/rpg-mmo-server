PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-gw-singleflight / server (integration)
Candidate SHA: d9c6785efc7e3e59863570a1f25de8fc09f61134   (`git rev-parse HEAD` in the QA tree: d9c6785efc7e3e59863570a1f25de8fc09f61134 - equal)
QA agent: claude   Implementers: gw-singleflight (shared-coordinator, gateway-wiring, adr-team-docs, integration-two-gateways)
Tree: C:/Workspaces/UnityIndie/int-singleflight (integration checkout, branch feat/gateway/singleflight-allocation)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| gw-singleflight | integration test with two gateway instances allocates once per player under concurrent joins | PASS | `backend/integration_test/singleflight_e2e_test.go`: `TestSingleflightSamePlayer` (two real TCP gateways on one Redis, same player joins on both replicas concurrently, 12 rounds, asserts one ZSET member and one reservation per round) and `TestSingleflightColdMap` (20 players across two gateways on a cold map, `allocator calls = 1`) both `--- PASS` in integration-e2e run `server-20261216T084319-740-a449dff5`. Unit level: `TestCoordinatedRegistryTwoReplicas`, `TestCoordinatedAssignmentSamePlayer/{memory,redis}` PASS |
| gw-singleflight | no map slot over capacity under concurrent joins (test) | PASS | `TestSingleflightNearFullMap` (capacity 10, reported 7, 40 concurrent joins over two gateways; 1 ms sampler asserts ZCARD never > 3; asserts 3 success / 37 `no server available for map`) PASS. Unit: `TestAllocationCoordinator/{memory,redis}/concurrent_capacity_{empty,near_full}`, `TestCoordinatedAssignmentCapacity/{memory,redis}` PASS |
| gw-singleflight | lock TTL and crash recovery covered by tests | PASS | `TestSingleflightCrashRecovery` (dead-owner player lock blocks with `server is starting, retry shortly`, lease survives until TTL, after miniredis FastForward the retry on the other replica succeeds) PASS; `TestCoordinatedRegistryCrashedLeaderExpires`, `TestAllocationCoordinator/{memory,redis}/crashed_holder_expires`, `.../expired_lease_cannot_reserve`, `.../replaced_lease_cannot_reserve`, `TestAllocationCoordinatorKeyTTLs`, `TestAllocationCoordinatorLostLeaseWritesNothing` PASS |
| gw-singleflight | no wire protocol change | PASS | `git diff --stat dc79eee8..HEAD -- backend/shared/proto backend/shared/messages '*.proto'` is empty. 33 files changed; none in `shared/messages`, `shared/proto`, JWT claims or the `servers:id` hash code. New keys only under `alloc:` (`backend/shared/constants/keys.go`) |

## Checks
`run-checks.py --repo server --paths <33 branch-diff paths> --tier fast`, run `server-20261216T084120-40372-c3dddb18` (go-test runs `go test ./... -v -race -timeout 60s`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.shared/go-vet | PASS | exit 0 |
| fast | server.shared/go-test | PASS | passed=984, failed=0, skipped=0, discovered=984 |
| fast | server.gateway/go-vet | PASS | exit 0 |
| fast | server.gateway/go-test | PASS | passed=645, failed=0, skipped=1, discovered=646 (skip: `TestKeyringSeparationChild`, a subprocess helper) |
| fast | server.gateway/go-build | PASS | exit 0 |
| fast | server.nakama/go-vet, go-test, go-build | PASS | passed=1203, failed=0, skipped=0 |
| fast | server.smoketest/go-vet, go-test, go-build | PASS | passed=119, failed=0, skipped=0 |
| fast | server.loadtest/go-vet, go-test, go-build, loadtest-shell-syntax, encoding-report-smoke | PASS | go-test passed=585, failed=0, skipped=0 |
| fast | server.verify-probe/go-vet, go-build | PASS | exit 0 |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | server.integration-test/integration-e2e | PASS | approved by the plan's check list; run `server-20261216T084319-740-a449dff5` (`go test -tags integration -v -race -timeout 300s ./...`): passed=53, failed=0, skipped=0, discovered=53; 0 `DATA RACE` lines |
| external | server.integration-test/ci-integration | HUMAN_REQUIRED | CI on the PR (integrator step 4) |
| external | server.nakama/nakama-plugin-image | HUMAN_REQUIRED | Docker plugin build; nakama code is unchanged by this branch |

## Regressions
- Suites outside the owned paths that ran, with counts: nakama go-test 1203/1203, smoketest 119/119, loadtest 585/585, full integration suite 53/53 (all pre-existing e2e tests, not only the four new ones).

Failing at base: none
Fixed: none

## Edge and failure cases
- Dead lock owner (crash) - pre-set player lock with 1 s TTL, join refused retryably, FastForward, retry on second replica - recovers, one slot.
- Fenced writes after lease loss - `TestAllocationCoordinatorLostLeaseWritesNothing`, `replaced_lease_cannot_reserve`, `stale_tokens_cannot_extend_or_release` - no write, `ErrLeaseLost`.
- Redis unavailable / coordinator error - `TestCoordinatedAssignmentFailsClosed/{acquire,lookup,release,reserve}`, `TestCoordinatedRegistryFailsClosed` - fails closed, never allocates unguarded.
- Fencing tokens above 2^53 - `TestAllocationCoordinatorLargeFencingTokens` - exact int64 kept.
- Stale reservation on another map, game or expired server - `TestCoordinatedAssignmentReplacesStaleReservation` - replaced.
- Nil coordinator (memory backend) - `nil_coordinator_preserves_legacy`, `TestEnterWorldUsesAllocationCoordinator/nil_keeps_legacy` - legacy behaviour kept.
- Wiring removal - `TestMainWiresSharedAllocationCoordinator` guards main.go construction and the TTL flag.

## NOT_RUN
- ci-integration / ci.yml on the PR - `gh pr checks <pr> --watch` - runs after push in integrator step 4.
- nakama-plugin-image - `cd backend/deploy && make plugin` - external Docker build; no nakama path changed.

## Findings
- backend/shared/storage/redisstore/allocation.go:156 nit - the reserve and lookup scripts touch `alloc:slots:{game}:{previous}`, a key built from data, not declared in KEYS. Works on standalone Redis and Sentinel (documented at line 17), but blocks a later move to Redis Cluster. No action now; note for any Cluster migration.
- backend/shared/storage/redisstore/allocation.go:164 nit - capacity counts reported `PlayerCount` plus live reservations, so a joined player counts twice until the reservation expires (conservative, never over capacity; documented in gateway DESIGN Decision 3d). No action.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-gw-singleflight.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr)
- Blockers: none. Note: open external checks nakama-plugin-image HUMAN_REQUIRED, ci-integration HUMAN_REQUIRED (ci-integration is covered by CI below).
- Commands the gate printed: `git push -u origin feat/gateway/singleflight-allocation`; `gh pr create --base origin/develop --head feat/gateway/singleflight-allocation --title 'rpg-mmo-server gateway: single-flight allocation across gateway replicas (K2 E4 4.1, Sprint 6 R7 part 1)' --body-file <report.md>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server gateway: single-flight allocation across gateway replicas (K2 E4 4.1, Sprint 6 R7 part 1)
- Base: develop   Head: feat/gateway/singleflight-allocation

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: not run - PR not yet opened

## Cost
- Sessions: 4 subtask implementers, reviewer, task QA, integrator (this session)
- Models: shared-coordinator codex gpt-6.1-sol xhigh; gateway-wiring codex gpt-6.1-sol xhigh; integration-two-gateways codex gpt-6.1-sol medium; adr-team-docs claude claude-sonnet-5-5 medium; task QA claude; integrator claude claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
