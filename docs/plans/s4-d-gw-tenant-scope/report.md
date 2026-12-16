PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-gw-tenant-scope / server (integration)

Candidate SHA: 7802610101ba8be5636d19961e9bd35f9d037311   (`git rev-parse HEAD` in the QA tree: 7802610101ba8be5636d19961e9bd35f9d037311 - equal)
QA agent: claude   Implementers: gw-tenant-scope (registry-scope, gateway-wiring-docs, tenant-e2e: codex gpt-6.1-sol; task review and QA: claude)
Tree: C:/Workspaces/UnityIndie/int-tenant-scope (integration checkout, branch feat/gateway/tenant-scope; base origin/develop 1395a451)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| gw-tenant-scope | no cross-tenant allocation with two tenants in one registry (integration test) | PASS | `--- PASS: TestTenantScopeSharedRedis` with `/tenanta` and `/tenantb` (backend/integration_test/tenant_scope_e2e_test.go:26), run with `go test -race -count=1 -v -tags integration -run TenantScope`: two tenants share one Redis registry and map id; each scoped gateway assigns only its own server, the join token verifies with that game's key, and a foreign `gid` is refused with "no server available for map" and no address or token. `--- PASS: TestTenantScopeLegacyEntry` `/empty` and `/absent`: an unlabeled entry is refused under scope `tenanta` and still served as `cuvara` by an unscoped gateway. Unit: `TestScopedAllocationTwoTenants`, `TestScopedRequestsRefusedBeforeRegistryOrAllocator`, `TestScopedCandidateFilter`, `TestScopedAllocatedRegistrationBoundary` PASS |
| gw-tenant-scope | allocator interface mirrors GameServerAllocation selectors and response (unit test) | PASS | `ServerAllocator.Allocate(ctx, GameServerAllocation) (GameServerAllocationStatus, error)` (backend/gateway/registry/allocation.go:50): `selectors[].matchLabels` / `gameServerState`, response `state` / `gameServerName` / `address` / `ports`. `TestNewGameServerAllocation`, `TestAllocationSelectorValidation`, `TestAllocationSelectorOrderAndMapping`, `TestAllocationFailureStates`, `TestRegistryAllocationStatusRejectsMalformedAddress` PASS |
| gw-tenant-scope | one-tenant stack behaviour unchanged (existing tests green) | PASS | Zero-value `Scope` is unscoped and allows every game (backend/gateway/registry/scope.go `Allows`). gateway `go test ./... -race`: 805 passed, 0 failed, 1 skipped. shared: 1099 passed, 0 failed. integration-e2e: 85 passed, 0 failed. `TestCheckTenantScope/unset_preserves_default` PASS |
| gw-tenant-scope | no wire or registry contract change without the run lead's approval | PASS | `git diff --stat origin/develop...HEAD -- backend/shared backend/gameserver-dotnet` is empty: no `wire.proto`, message, JWT claim or `servers:id` hash change. Scope reads the existing `gid` claim and registered `game_id`; refusal reuses the existing client message `msgNoServerAvailable` (backend/gateway/server/server.go:1460) |

## Checks
`run-checks.py --repo server --tier fast --paths <plan task paths>` (evidence: C:\Users\duycu\.local\state\rpg-factory\evidence\ee8bb0b032b6\runs\, run 20261216T1119+), plus
`run-checks.py --repo server --tier extended --approve integration-e2e --only server.integration-test/integration-e2e`
(evidence run server-20261216T111350-13872-f464bac9.json). The plan names integration tests as a check, so integration-e2e was run.
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.shared/go-vet | PASS | exit 0 |
| fast | server.shared/go-test | PASS | passed=1099, failed=0, skipped=0 |
| fast | server.gateway/go-vet | PASS | exit 0 |
| fast | server.gateway/go-test | PASS | passed=805, failed=0, skipped=1 |
| fast | server.gateway/go-build | PASS | exit 0 |
| fast | server.nakama/go-vet | PASS | exit 0 |
| fast | server.nakama/go-test | PASS | passed=1203, failed=0, skipped=0 |
| fast | server.nakama/go-build | PASS | exit 0 |
| fast | server.smoketest/go-vet | PASS | exit 0 |
| fast | server.smoketest/go-test | PASS | passed=119, failed=0, skipped=0 |
| fast | server.smoketest/go-build | PASS | exit 0 |
| fast | server.loadtest/go-vet | PASS | exit 0 |
| fast | server.loadtest/go-test | PASS | passed=585, failed=0, skipped=0 |
| fast | server.loadtest/go-build | PASS | exit 0 |
| fast | server.loadtest/loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest/encoding-report-smoke | PASS | exit 0 |
| fast | server.verify-probe/go-vet | PASS | exit 0 |
| fast | server.verify-probe/go-build | PASS | exit 0 |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| extended | server.integration-test/integration-e2e | PASS | passed=85, failed=0, skipped=0 |
| external | server.nakama/nakama-plugin-image | HUMAN_REQUIRED | Docker plugin build; no nakama file changed in this branch |
| external | server.integration-test/ci-integration | see CI below | runs on the PR |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |

Direct `-race` runs: `cd backend/shared && go test ./... -race -count=1` all packages ok; `cd backend/gateway && go test ./... -race -count=1` all 7 packages ok (805 pass, 1 skip).

## Regressions
- Suites outside the owned paths that ran, with counts: nakama 1203 / 0 failed, smoketest 119 / 0, loadtest 585 / 0, full integration-e2e 85 / 0 (includes the earlier single-flight and duplicate-login e2e suites).

Failing at base: none
Fixed: none

## Edge and failure cases
- Invalid scope (`Ember`, trailing comma) - `TestCheckTenantScope` - startup error names `GATEWAY_TENANT_SCOPE` / `--tenant-scope` - PASS
- `GAMES` entry outside scope, including the implicit default `cuvara` - `TestCheckTenantScope` - `ErrOutOfScope` at startup - PASS
- Flag overrides env, including an explicit empty flag - `TestTenantScopeFlagOverridesEnvironment` - PASS
- Out-of-scope request never reaches registry or allocator - `TestScopedRequestsRefusedBeforeRegistryOrAllocator` - PASS
- Allocated pod that registers with a different game - `TestScopedAllocatedRegistrationBoundary` - refused - PASS
- Legacy hash with empty or absent `game_id` under a non-default scope - `TestTenantScopeLegacyEntry` - refused; unscoped gateway still serves it as `cuvara` - PASS
- Malformed registry address in the allocation response - `TestRegistryAllocationStatusRejectsMalformedAddress` - error - PASS

## NOT_RUN
- nakama-plugin-image - `cd backend/deploy && make plugin` - external Docker build; no Nakama code changed

## Findings
- backend/integration_test/tenant_scope_e2e_test.go:63 nit: the foreign-tenant probe returns early when auth is refused, so the e2e would pass without exercising the scope refusal if auth ever rejected the foreign `gid`. Today `GAMES` includes both tenants, so auth succeeds, and the unit test `TestScopedRequestsRefusedBeforeRegistryOrAllocator` covers the path. Optional follow-up: assert `foreignAuth.OK`.
- backend/gateway/registry/allocation.go:72 nit: a selector `gameServerState` of `Allocated` is accepted but treated like `Ready`, because the registry backend has no state distinction. Documented as informational; no fix needed now.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-gw-tenant-scope.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none (a first gate run reported the fast checks STALE for the plan's task paths; the fast tier was re-run on those paths and the gate then returned READY)
- Notes: nakama-plugin-image HUMAN_REQUIRED, ci-integration HUMAN_REQUIRED
- Commands the gate printed: `git push -u origin feat/gateway/tenant-scope`; `gh pr create --base origin/develop --head feat/gateway/tenant-scope --title 'rpg-mmo-server gateway: per-tenant allocation scope and an Agones-compatible allocation interface (K2 E4 4.4, Sprint 6 R7 part 3)' --body-file <report>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server gateway: per-tenant allocation scope and an Agones-compatible allocation interface (K2 E4 4.4, Sprint 6 R7 part 3)
- Base: develop   Head: feat/gateway/tenant-scope

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: not run - PR not yet opened

## Cost
- Sessions: 3 subtask implementers (registry-scope, gateway-wiring-docs, tenant-e2e), task review, task QA, integrator (this session)
- Models: implementers codex gpt-6.1-sol (medium); task review and QA claude; integrator claude claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
