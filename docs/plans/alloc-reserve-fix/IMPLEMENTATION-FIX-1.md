# Allocation reservation reconciliation: fix round 1

Dispatch: `ctx_092f11e47554`; task: `task_1ddc52d15801`.
Candidate reviewed: `0642bc449636a77718a41bb4e9031a6a8881028a`.
The task lead explicitly requested all four suites, overriding the generic
no-test footer of the dispatch spec. No commits, staging, stashing, merges,
pushes, branch switches, worktrees or helper workers were used.

## Changes

- Move the admitted-user set to game-server-owned
  `servers:admitted:{game}:{server_id}`. Go derives it from
  `constants.ServerRegistryKey`; the gateway reserve script only reads the
  registry hash and set. The canonical Lua fixture, C# constant, key tests and
  real-server integration observer use the new key. `alloc:` stays gateway-only.
- Delete the admitted set with the hash inside ownership-checked deregistration
  scripts in both languages. The legacy deregistration overloads first discover
  the game and then use the ownership-checked path. A foreign or absent hash
  does not authorize deletion of its admitted set.
- Add `RegisterWithAdmissionsAsync`. Redis composes the existing canonical
  register and publish scripts in one call using one snapshot. Hash fields,
  canonical register fixture and join tokens are unchanged. The service retains
  its publication semaphore and logs a later publish failure separately without
  reporting successful registration as failed. There is no count/set mismatch
  window during Redis (re)registration.
- Add Go ownership/cleanup and lookup/index-pruning regressions, C# concurrent
  re-registration/cleanup/lookup regressions, and a service logging regression.
- Update TEAM, module docs, module changelogs and the design. Add the Lua fixture
  to the C# workflow's push filter; pull requests already run without a path
  filter, so no pull-request filter was introduced.

## Validation

Every test command set `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`.
Go JSON output counts include subtests; top-level counts are also reported.

| Module/check | Result |
|---|---|
| shared: `go vet ./...` | PASS, exit 0 |
| shared: `go test ./... -race -count=1 -json` | PASS: 1,143 passed cases (280 top-level), 0 failed, 0 skipped tests; 12 passing packages, 2 packages without tests (`logger`, `proto/gen`) |
| gateway: `go vet ./...` | PASS, exit 0 |
| gateway: `go test ./... -race -count=1 -json` | PASS: 805 passed cases (286 top-level), 0 failed, 1 skipped test; 7 passing packages |
| gameserver-dotnet: `dotnet build` | PASS: 0 errors, 28 warnings |
| gameserver-dotnet: `dotnet test --logger 'trx;LogFileName=dotnet.trx' --results-directory <evidence>` | FAIL: Passed 3,989 / Failed 1 / Skipped 31 / Total 4,021; all 102 registry cases passed, with no registry skips |
| gameserver-dotnet: `dotnet test --no-build --filter 'FullyQualifiedName~GameServer.Tests.Net.KcpListenerHardeningTests.WriterWaitsAtTheSoftLimit_UntilThePeerAcknowledges' --logger 'trx;LogFileName=kcp-rerun.trx' --results-directory <evidence>` | PASS: Passed 1 / Failed 0 / Skipped 0 |
| integration_test: `go vet -tags integration ./...` | PASS, exit 0 |
| integration_test: `go test -v -race -timeout 900s -tags integration` | PASS: 89 `--- PASS` lines (43 top-level), 0 `--- FAIL`, 0 `--- SKIP`; 139.776 s |
| `git diff --check` | PASS |

Gateway skip: `TestKeyringSeparationChild` is the subprocess helper; its parent
tests execute it with the necessary environment.

The C# full suite reported
`KcpListenerHardeningTests.WriterWaitsAtTheSoftLimit_UntilThePeerAcknowledges`:
`WaitSnd` was 0, expected 1..22, at line 438 of the unchanged test. It passed an
isolated rerun (891 ms). This is an intermittent failure in unchanged transport
test code; the full-suite result remains a failure, not a clean pass.

C# skips (31) were all opt-in families: `Bench.*` (17 cases),
`World.ParallelPrimitiveBenchmark` (7), `World.AoiGatherBenchmark` (1),
`World.EcsWorldConcurrencyStress` (2), `Golden.*Generator.Regenerate` (2), and
`Contract.*` report/regeneration cases (2). Counts are from the TRX;
no Redis/Postgres dependency cases skipped.

Integration skip list: empty. `TestAllocationAdmissions_RealGameServer` passed
both one- and two-gateway cells, each admitting 8/8 real C# users and rejecting
overflow while all gateway reservations remained live. All ten existing named
4.1/4.3/4.4 cases passed: four `TestSingleflight*`, three
`TestCrossGatewayDupLogin*`, `TestDupLoginSameGatewayStillKicks`,
`TestTenantScopeSharedRedis`, and `TestTenantScopeLegacyEntry`.

Raw local evidence directory:
`C:/Users/duycu/AppData/Local/Temp/alloc-reserve-fix-ctx_092f11e47554/`.

## Changed paths

```text
.github/workflows/ci-dotnet.yml
backend/TEAM.md
backend/gameserver-dotnet/CHANGELOG.md
backend/gameserver-dotnet/GameServer/Registry/IServerRegistry.cs
backend/gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs
backend/gameserver-dotnet/GameServer/Registry/RegistrationService.cs
backend/gameserver-dotnet/GameServer.Tests/Registry/AdmissionPublicationTests.cs
backend/gameserver-dotnet/GameServer.Tests/Registry/RegistrationServiceTests.cs
backend/gameserver-dotnet/docs/API.md
backend/gameserver-dotnet/docs/DESIGN.md
backend/gameserver-dotnet/docs/README.md
backend/gateway/CHANGELOG.md
backend/gateway/docs/DESIGN.md
backend/gateway/docs/RUNBOOK.md
backend/integration_test/CHANGELOG.md
backend/integration_test/alloc_admissions_e2e_test.go
backend/shared/CHANGELOG.md
backend/shared/docs/API.md
backend/shared/docs/DESIGN.md
backend/shared/storage/redisstore/admissions_test.go
backend/shared/storage/redisstore/allocation.go
backend/shared/storage/redisstore/registry.go
backend/shared/storage/redisstore/registry_admissions_test.go
backend/shared/storage/redisstore/testdata/publish_admissions.lua
docs/plans/alloc-reserve-fix/DESIGN.md
docs/plans/alloc-reserve-fix/IMPLEMENTATION-FIX-1.md
```

## Scope and limitations

Registry scan/cleanup audit: Go uses explicit `servers:id:` keys and map indexes
for every registry lookup and lazy prune; C# does likewise and has no broad
registry SCAN/KEYS path. Gateway watchers, loadtest, deploy registry cleanup and
verify probes do not assume all `servers:*` keys are hashes. Backup/restore
scans are type/TTL aware or prefix counters. The tenant-restore bootstrap-only
guard treats admitted-user sets as data and conservatively refuses a non-empty
target, matching its treatment of the previous namespace.

Cloud measurements, G6 readiness changes, deploy-hold cleanup and PR issue closure
are outside this fix worker's assigned paths/objective and remain with the run
lead. This worker made no VM or deployment changes. Existing package/compiler
warnings and the unrelated KCP test failure are reported without changing those
modules' behavior to suppress them.
