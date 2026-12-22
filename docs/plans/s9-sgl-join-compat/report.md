PENDING: server PR opened on run lead decision; CI pending.

# QA report - s9-sgl-join-compat / server (integration)

Candidate SHA: f12bd9bbdf5d51509897364377569adeba916d14   (`git rev-parse HEAD` in the QA tree: f12bd9bbdf5d51509897364377569adeba916d14 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: ec-source, gw-wire, ec-registry, gw-check, gw-interop, deploy-flags (task leads per plan; codex unavailable, same-family review)
Tree: C:/Workspaces/UnityIndie/int-sgl-join-compat-server (integration checkout, branch feat/wire/sgl-join-compat)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| ec-source | SglIdentity.cs carries EngineContract = "0.2", written by the tool; Id byte-identical to origin/develop | PASS | `Shared.GameLogic/SglIdentity.cs:15` `EngineContract = "0.2"`; `git diff origin/develop` on the file changes only Version and adds EngineContract, Id line unchanged; `sgl-identity.py --check` prints `ok: sgl1-sha256:76940bea...` exit 0 |
| ec-source | --check fails on a stale EngineContract | PASS | `sgl-identity.py --check --engine-contract-file <temp file "0.3">` exit 1, `error: SglIdentity.cs is stale` + fix command. Proved without editing the tree (temp contract file, removed after) |
| ec-source | GameServer EngineContract.Version equals tools/sgl-template/engine-contract-version by test | PASS | `GameServer.Tests/Sgl/EngineContractTests.cs:11-16` reads the file and asserts equality; dotnet-test 3864 passed, 0 failed |
| ec-source | Shared.GameLogic 0.11.0 with CHANGELOG; gate sgl-release sgl-v0.11.0 pending | PASS | `package.json` 0.11.0 (origin/develop still 0.10.0; remote tags end at sgl-v0.10.0, so 0.11.0 is the next free version); CHANGELOG Unreleased entries. **Pending gate: sgl-release `sgl-v0.11.0` (no tag created; parent creates it after the develop merge)** |
| gw-wire | four new fields with stated numbers; no number reused; WireProtocolVersion unchanged | PASS | `wire.proto`: EnterWorldRequest sgl_id=4, engine_contract=5 (existing 1-3); EnterWorldResponse server_sgl_id=7, server_engine_contract=8 (existing 1-4, 6; 5 reserved). wire-parity.sh: `OK: wire protocol version = 3 in C# server, Go shared/messages, Netcode` |
| gw-wire | generated trees regenerated at CI pins, not hand-edited | PASS | Regenerated in WSL into /tmp with protoc 29.3 + protoc-gen-go v1.36.6 (ci.yml pins): `diff -r` vs `shared/proto/gen` GO_SAME, vs `GameServer/Net/Generated` CS_SAME. Diff vs develop touches only EnterWorldRequest/EnterWorldResponse symbols |
| gw-wire | Go JSON + protobuf round-trip tests pass; legacy JSON keys snake_case, omitted when empty | PASS | shared go-test: TestSglJoinCompatRoundTripsBothEncodings, TestSglJoinCompatLegacyJSONKeys, TestSglJoinCompatFieldNumbers PASS |
| gw-wire | API.md documents fields, two typed codes, empty-means-not-checked | PASS | `backend/gameserver-dotnet/docs/API.md` (+62 lines) and `backend/gateway/docs/API.md` (+96) |
| ec-registry | servers:id hash eleven fields in order in Go, C#, Lua testdata, registry.json | PASS | `testdata/multigame/registry.json` hash_fields ends `sgl_id, sgl_version, engine_contract`; `register.lua` HSET ARGV[3..13]; `RedisServerRegistry.cs:91` same script; Go TestRegistry_EngineContractContract PASS |
| ec-registry | entry without engine_contract reads empty in Go; C# writer always passes ARGV[13] | PASS | TestRegistry_EngineContractAbsentOnOlderEntries PASS; C# RegistryContractTests in dotnet-test PASS |
| ec-registry | TEAM.md and shared/docs/API.md list the field; both CHANGELOGs | PASS | TEAM.md field list now eleven + engine_contract sentence; shared/docs/API.md +10; shared and gameserver-dotnet CHANGELOG updated |
| gw-check | table tests cover equal, different id, major mismatch, client minor ahead, server minor ahead, empty client, empty server, malformed | PASS | `gateway/registry/compat_test.go:34-70` rows for every case; gateway go-test 133 SGL/compat tests PASS |
| gw-check | mixed fleet assigns compatible; all-incompatible refuses with typed code and echoes server values | PASS | TestFindServerFor_MixedFleetAssignsCompatibleServer, TestFindServerFor_AllIncompatibleRefuses PASS |
| gw-check | empty-field legacy client admitted by default, refused only with --require-sgl-id | PASS | TestFindServerFor_LegacyClient, compat_test rows `empty client` / `... with require`; TestResolveCompatPolicy PASS |
| gw-check | gateway API.md, DESIGN.md, CHANGELOG | PASS | diffstat: API.md +96, DESIGN.md +117, CHANGELOG +18 |
| gw-interop | match and mismatch (sgl id, engine contract) cases exist and pass in integration suite | PASS (exist, vet) / pending CI run | `integration_test/sgl_join_compat_interop_test.go:194-198` rows match, sgl_id_mismatch, engine_contract_other_major, engine_contract_newer_minor over JSON and proto; go-vet-integration PASS. Execution: CI ci-integration on the PR (local integration-e2e is a local-stack human gate, not run) |
| gw-interop | legacy empty-field case admitted | PASS (exists) / pending CI run | row `legacy_empty_fields` wantAdmitted=true |
| gw-interop | CHANGELOG entry | PASS | `backend/integration_test/CHANGELOG.md` +1 |
| deploy-flags | gateway flags reachable from compose and k8s, defaults unchanged | PASS | compose `GATEWAY_REQUIRE_SGL_ID: ${...:-false}`, `GATEWAY_SGL_MISMATCH: ${...:-refuse}`; k8s 40-gateway.yaml optional configMapKeyRef, keys absent in 20-configmaps.yaml; main.go flag defaults false/""(refuse); compose-config PASS, passthrough tests 24/24 |
| deploy-flags | CHANGELOG; no cluster or host change | PASS | deploy CHANGELOG +1; no kubectl/host command run |

## Checks
Run 1: `run-checks.py --repo server --approve validate-k8s-app deploy-passthrough-tests compose-passthrough-tests` (evidence runs/server-20261222T194900-15000-7f935344.json). Run 2: `--only server.shared/go-test server.gameserver-dotnet/dotnet-build dotnet-test verify-test-counters` (runs/server-20261222T202909-15340-4784ed2a.json).
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.shared/go-vet | PASS | exit 0 |
| fast | server.shared/go-test | PASS (run 2) | run 2: passed=1235 failed=0. Run 1: 1233/2 failed, TestMemoryServerRegistry_TTLExpiry/heartbeat_keeps_alive (timing under load; 5/5 PASS isolated with -race, PASS in run 2) |
| fast | server.gateway/go-vet | PASS | exit 0 |
| fast | server.gateway/go-test | FAIL (FAIL_AT_BASE) | passed=964 failed=2 skipped=1: TestCoordinatedAssignmentSamePlayer/redis only (`redis acquire allocation lock: context deadline exceeded`). Fails identically on merge-base 2daf9cc7 and origin/develop on this machine; untouched by this change. All SGL tests PASS |
| fast | server.gateway/go-build | PASS | exit 0 |
| fast | server.nakama go-vet/go-test/go-build | PASS | go-test 1203/0 |
| fast | server.smoketest go-vet/go-test/go-build | PASS | go-test 119/0 |
| fast | server.loadtest go-vet/go-test/go-build/shell-syntax/encoding-report-smoke | PASS | go-test 615/0 |
| fast | server.verify-probe go-vet/go-build | PASS | exit 0 |
| fast | server.shared-gamelogic/check-metas, sgl-determinism | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-test | PASS (run 2) | run 2: total=4050 passed=3864 failed=0 skipped=186. Run 1: 2 failed, EntityIntervalUnderAdversityTests (timing under parallel load; 6/6 PASS isolated, PASS in run 2) |
| fast | server.gameserver-dotnet/verify-test-counters | PASS (run 2) | exit 0 |
| fast | server.bench dotnet-build/dotnet-test | PASS (run 2 shared output) | same command as gameserver-dotnet |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | server.deploy-k8s validate-manifests/autoscaler-rule-offline/shell-syntax | PASS | exit 0 |
| extended | server.deploy-k8s/validate-k8s-app | FAIL (FAIL_AT_BASE) | 2 failures: 50-fleet-map/60-fleet-dungeon namespace `rpg-k8s-realtime` vs allocator default `rpg-realtime`. Same 2 failures on merge-base 2daf9cc7; files untouched |
| extended | deploy-passthrough-tests / compose-passthrough-tests | PASS | 24/24 |
| fast | server.deploy-compose shell-syntax/compose-config | PASS | exit 0 |
| fast | server.content content-json/content-loader-tests | PASS | 351/0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| plan | tools/sgl-identity/test_sgl_identity.py | PASS | Ran 28 tests, OK (skipped=4) |
| plan | sgl-identity.py --check | PASS | exit 0 |
| plan | backend/deploy/tests/test_build_offline.py | PASS | Ran 43 tests, OK (skipped=1) |
| plan | proto regen at CI pins | PASS | GO_SAME, CS_SAME (see above) |
| plan | wire-parity.sh | expected FAIL (Wire.cs) / PASS (version) | Netcode Wire.cs differs (expected until nc-resync; Netcode checkout already differed from develop's Wire.cs), protocol version 3 everywhere |
| extended | server.integration-test/integration-e2e | HUMAN_REQUIRED | local-stack gate; CI ci-integration runs it on the PR |
| external | ci-proto-generated, ci-dotnet, ci-integration, others | HUMAN_REQUIRED | CI on the PR |

## Regressions
- Suites outside owned paths ran: nakama 1203/0, smoketest 119/0, loadtest 615/0, content-loader 351/0, deploy test_build_offline 43 OK.

Failing at base: server.gateway/go-test TestCoordinatedAssignmentSamePlayer/redis (FAIL_AT_BASE on this machine, merge-base and origin/develop); server.deploy-k8s/validate-k8s-app namespace check (FAIL_AT_BASE)
Fixed: none

## Edge and failure cases
- Stale engine contract - --check with temp contract file 0.3 - exit 1 with fix command.
- Malformed contracts (`1`, `1.2.3`, `a.b`, `-1.2`, whitespace, overlong, Arabic digits) - compat_test.go:69 rows - refused with engine_contract_mismatch.
- Warn mode, compatible-but-full server, allocated and coordinated allocation paths - compat_selection_test.go - PASS.
- Older registry entry without engine_contract - TestRegistry_EngineContractAbsentOnOlderEntries - reads empty.

## NOT_RUN
- integration-e2e - `run-checks.py --repo server --approve integration-e2e` - local-stack human gate; CI ci-integration covers it on the PR.
- aot-publish - extended; CI ci-dotnet runs AOT publish.

## Findings
- backend/TEAM.md (servers:id bullet) nit: still says `sgl_id` is "provenance only, never compared by the gateway", while the gateway now compares the client's id with it at EnterWorld (shared/docs/DESIGN.md was updated). Expected fix: reword in a follow-up.
- ADR 0002 follow-up 21 note lives in Cuvara/hosting-platform, outside this repo; not part of this integration.
- backend/gateway/transfer TestCoordinatedAssignmentSamePlayer/redis pre_existing: fails locally on Windows at base too; watch CI.


QA verdict recorded: PASS (integration:server, f12bd9bb, integration_server__qa.json).

## Gate
Command: `python3 -B rpg-factory/scripts/factory-pipeline.py gate C:\Users\duycu\.claude\plans\s9-sgl-join-compat.plan.json`   Result: NOT READY (exit 1)
- Blockers:
  - client: integration branch feat/wire/sgl-join-compat does not exist
  - netcode: fast checks not PASS on the integrated tree: check-metas STALE, wire-parity STALE, headless-tests STALE
  - integration:netcode: no qa verdict
  - server: fast checks not PASS on the integrated tree: go-test FAIL, dotnet-build STALE, dotnet-test STALE, go-vet-integration STALE
- Server detail: go-test FAIL is server.gateway TestCoordinatedAssignmentSamePlayer/redis (`redis acquire allocation lock: context deadline exceeded`), deterministic on this Windows machine with and without -race, and it fails identically on merge-base 2daf9cc7 and origin/develop; ci.yml on develop is green (e42a3d17, 2026-12-22T11:13Z), so it is a local-only pre-existing failure. The STALE rows are evidence entries overwritten by checks other worktrees ran at 089013c / c2ab17b in the shared evidence store after this session's runs (this session's run 2 at f12bd9b had dotnet-build, dotnet-test, verify-test-counters, shared go-test PASS).
- Run lead decision (2026-12-22, owner approved PR and merge on green CI for this plan): the gate is plan-wide, but this wire-contract plan is staged by design. The server PR must merge to develop before the Netcode CI job `wire` can pass, and client-pin starts only after the sgl and Netcode tags. So the client branch and netcode QA blockers are expected at this stage and do not block the server PR. The gateway TestCoordinatedAssignmentSamePlayer/redis failure is accepted as a Windows-only pre-existing failure (fails on merge-base and origin/develop on this machine; develop CI green); CI `ci-ok` is the merge gate. The server STALE rows are shared-evidence overwrites; the QA rerun at f12bd9bb (shared go-test 1235/0, dotnet-test 3864/0) stands.
- Server PR opened on that decision, for repo server only.
- Commands the gate printed: not printed - gate NOT READY; push and PR run per the run lead decision

## PR
- URL: this pull request
- Title: feat(wire): SGL compatibility check at join
- Base: develop   Head: feat/wire/sgl-join-compat

## CI
Command: `gh pr checks <pr> --watch`
Results: the checks of this pull request (recorded in the run lead report after CI settles).

## Cost
- Sessions: 1 integrator (this report); task-lead sessions not counted here
- Models: integrator claude-opus-5-5
- Tokens: not recorded

## Pending after merge
- sgl-release gate: tag `sgl-v0.11.0` (run lead creates it after the develop merge).
- Netcode resync (nc-resync) QA and the Netcode tag, then the client pin.

VERDICT: PASS
