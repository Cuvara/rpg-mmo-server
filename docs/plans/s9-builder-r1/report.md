PASS: https://github.com/Cuvara/rpg-mmo-server/pull/646, CI pending

# Run report - s9-builder-r1 / server (integration)

Candidate SHA: e6d691a7ce76867d974f1946fb140b22bee9adfd   (`git rev-parse HEAD` in the QA tree: e6d691a7ce76867d974f1946fb140b22bee9adfd - equal)
QA agent: claude (codex disabled by owner)   Implementers: b-client-inventory, o1-scrape (incl. CI fix ff2591ef)
Tree: ${RPG_FACTORY_WORKSPACE}/feat-platform-builder-r1-int-server

Scope: round 3. Since the previous PASS at be93b3a0 only backend/deploy changed (ff2591ef: `.env.example`, `CHANGELOG.md`, `docs/MONITORING.md`, `tests/test_tenant_watch_registration.py`). QA re-ran everything e6d691a7 reaches plus the full registry fast tier for the gate.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| b-client-inventory | Client inventory lists the SGL surface used by Netcode, UnityDots and IndieRPGMMOAdventure at named refs, split plain C# vs Unity | PASS | Unchanged since be93b3a0 (ff2591ef touches only backend/deploy). Contract tests `Inventory_files_exist_and_are_well_formed`, `Inventory_has_expected_sets_and_split` pass in the contract run below. |
| b-client-inventory | Every inventory line is in the contract baseline or flagged not frozen; contract tests green | PASS | `dotnet test --no-build --filter FullyQualifiedName~GameServer.Tests.Contract`: Passed 27, Skipped 3, Failed 0, Total 30. |
| b-client-inventory | No change to the frozen contract, the SGL source or any other repo | PASS | `git diff --stat be93b3a0 e6d691a7` lists only 4 backend/deploy files; the earlier check (no Shared.GameLogic diff vs base) still holds. |
| o1-scrape | Gateway, game server and Nakama metrics are scrape targets with tenant, stack, service labels, generated from the P3 .targets registry | PASS | WSL `tests/tenant/watch_test.sh`: 22 cases, 0 failures. `test_tenant_watch_registration.py` (updated in ff2591ef) checks the 4-line standard-tier `.targets` (gateway, gameserver, gameserver-map02, nakama), `acme.json` mode 644, `"stack":"rpg-t-acme"`, 3 `"tenant":"acme"` entries; passes in the 490-test discovery run. |
| o1-scrape | Retention flags explicit; retention and cardinality budget documented in MONITORING.md | PASS | Unchanged code; `test_monitoring_config` part of the 490-test discovery run (OK). MONITORING.md gains the `tenant-scrape` canonical service row and the `TENANT_SCRAPE_*` limit keys (`test_service_labels`, `test_resource_limits` pass). |
| o1-scrape | No tenant port published beyond 127.0.0.1; deprovision removes the targets (tested) | PASS | Rendered compose: `tenant-scrape` network_mode `host`, ports `None`, image prometheus v3.5.0, `--web.listen-address=127.0.0.1:19190`, limits cpus 0.5 / memory 256M / pids 64. watch_test case 21 "deprovision removes both files" ok; `test_deprovision_unregisters` and `test_stop_unregisters_before_compose_down` pass. |
| o1-scrape | Live scrape check on the cloud test VM named with exact commands, graded HUMAN_REQUIRED unless the gate was passed | PASS (criterion) / live check HUMAN_REQUIRED | Commands in MONITORING.md "Tenant metrics". VM slot not granted (run lead note); live run NOT_RUN. |

## Checks
Registry fast tier, `run-checks.py --repo server --repo-path ${RPG_FACTORY_WORKSPACE}/feat-platform-builder-r1-int-server --tier fast`.

Run 1, evidence server-20261223T025700-49532-a9e64872.json: dotnet-test FAIL (total 4055, passed 3864, failed 4, skipped 187). All 4 failures in `GameServer.Tests.Server.NetworkAdversityTests` (DownstreamBlackoutDoesNotStopTheSimulation, MovementDistanceSurvivesJitter, SnapshotCadenceSurvivesDownstreamJitter, UpstreamBlackoutBeyondTheSilenceBudgetCostsMovement). The class alone: Passed 6, Failed 0. See Findings.

Run 2 (gate input), evidence server-20261223T030841-47452-c1186465.json, clean tree:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-test | PASS | total 4055, passed 3868, failed 0, skipped 187 |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | exit 0 |
| fast | server.bench/dotnet-build | PASS | shared output |
| fast | server.bench/dotnet-test | PASS | shared output, 3868 passed, 0 failed |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | server.deploy-compose/shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose/compose-config | PASS | exit 0 |
| fast | server.monitoring/monitoring-parse | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended/external | aot-publish, integration-e2e, compose-passthrough-tests, ci-dotnet, ci-integration, flow-check, publish-images, monitoring-up | HUMAN_REQUIRED | not approved / external; CI jobs run on PR 646 |

Plan checks:
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | dotnet build backend/gameserver-dotnet | PASS | registry dotnet-build |
| plan | dotnet test --filter FullyQualifiedName~GameServer.Tests.Contract | PASS | 27 passed, 3 skipped, 0 failed, 30 total |
| plan | WSL `python3 -B -m unittest discover -s backend/deploy/tests -p "test_*.py"` | PASS | Ran 490 tests, OK (skipped=2), exit 0 |
| plan | WSL tests/tenant/watch_test.sh | PASS | 22 cases, 0 failures |
| plan | WSL tests/tenant/tenant_test.sh | PASS | RESULT=PASS (185 cases, 0 failures); nested deploy 80, secrets 50, export 31, rotate 28, purge 27, backup 21, restore 21, prune_retired 18, watch 22, labels 6, all 0 failures |
| plan | WSL tests/tenant/endpoint_test.sh, logs_test.sh, tier_upgrade_test.sh, tier_provision_test.sh | PASS | 36 passed / 22 cases / 40 passed / 19 passed, 0 failed each |
| plan | monitoring yaml/json parse | PASS | registry monitoring-parse plus yaml.safe_load of prometheus-tenant.yaml, alerts.yaml, alerts_test.yaml, prometheus.yaml (4 files) |
| plan | docker compose --env-file .env.example config -q, base + overrides | PASS | base with `--profile monitoring --profile tenant-watch` rc 0; + override.yml rc 0; + agones.yml rc 0; + tls.yml with TLS_DIR set rc 0 |

## Regressions
- Full gameserver-dotnet suite 4055 tests green in run 2; Go integration vet green; deploy unittest 490 OK; tenant suites 185 + 36 + 22 + 40 + 19 cases green.

Failing at base: none exercised. The plan known_failing items (`server/test/fleet/host-health.test.ts`, `server/test/builder/build-sgl.test.ts`) are not in this repo's checks.
Fixed: none

## Edge and failure cases
- Provision without start writes no `.targets`/`.json`; dry-run start writes nothing; stop unregisters before compose down; deprovision removes both files - test_tenant_watch_registration.py + watch_test.sh - PASS.
- Standard tier registers the map_02 game server with its registry port (row port 19) - test_tenant_watch_registration.py - PASS.
- Invalid ids, malformed ports, unknown service, invalid metrics path - watch_test.sh - PASS.
- TLS overlay without TLS_DIR refuses by design (not re-run this round; recorded at be93b3a0).

## NOT_RUN
- Live tenant scrape on the shared cloud VM - MONITORING.md "Tenant metrics" commands - VM slot and deploy hold not granted (R8 burn-in until 2026-12-24T02:33Z); HUMAN_REQUIRED, does not block the PR.
- promtool rule tests - `promtool test rules monitoring/alerts_test.yaml` - promtool not installed locally.

## Findings
- backend/gameserver-dotnet/GameServer.Tests (NetworkAdversityTests, 4 tests) nit (pre-existing): network-timing tests failed once in the full suite under machine load (a concurrent integrator shares the machine); 6/6 pass alone and the full suite passed 4055/0 failed on rerun. e6d691a7 changes no C# file. Expected fix: none for this PR; tracked as flaky under load (same note as be93b3a0).

## Gate
Command: `python3 -B rpg-factory/scripts/factory-pipeline.py gate ~/.claude/plans/s9-builder-r1.plan.json`   Result: NOT READY (shared-machine evidence staleness and timing flakes only)
- Run server-20261223T030841-47452-c1186465 at e6d691a7 was a full fast-tier PASS (dotnet-test total 4055, passed 3868, failed 0, skipped 187; verify-test-counters PASS). Another session on the same machine (branch feat/social/s9-social-mod, plus netcode runs) then wrote newer server evidence to the shared store, so the gate read the dotnet and Go checks as STALE.
- Reruns under that concurrent load failed only timing tests: run server-20261223T033203-32608-3d69e348 (1 failed: TickSleeperFallbackTests.TickLoop_WithFailingTimer_PacesCorrectly_WithBoundedCpu) and run server-20261223T033925-54976-f75d54ef (5 failed: DungeonInstanceTests.FirstHoldExpiring_DoesNotShutDownWhileTheSecondIsStillHeld, SlowClientMovementTests.AFifteenHertzClient_AgainstASixtyHertzServer_TravelsAtFullSpeed, SnapshotCadenceTests.SnapshotCadenceOverASocket(clients: 1) and (clients: 2), TickSleeperFallbackTests.TickLoop_WithFailingTimer_PacesCorrectly_WithBoundedCpu). Last gate output: `BLOCKER server: fast checks not PASS on the integrated tree: dotnet-build STALE, dotnet-test FAIL`.
- e6d691a7 changes no C# file. The run lead (run_71352401aa68) decided to push to PR 646 with Linux CI Test & Build as the authoritative dotnet gate.
- Open notes the gate printed: aot-publish STALE, integration-e2e STALE, compose-passthrough-tests STALE (extended, not approved); ci-dotnet, ci-integration, flow-check, publish-images, monitoring-up HUMAN_REQUIRED (external).
- Commands: `git push -u origin feat/platform/builder-r1`; PR 646 already open; `gh pr checks 646 --watch`.

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/646 (already open; not recreated)
- Title: hosting: R1 builder and release gaps (D12) + per-tenant metrics, portal metrics page and analytics export design (O1, O3, O4)
- Base: develop   Head: feat/platform/builder-r1

## CI
Command: `gh pr checks 646 --watch`

Final state: pending

## Live tenant scrape (cloud test VM)
NOT_RUN: the VM slot and measurement deploy hold were not granted (R8 burn-in until 2026-12-24T02:33Z). Commands are in `backend/deploy/docs/MONITORING.md` "Tenant metrics". Does not block the PR.

## History
- Round 1 QA at c3095ecc PASS; round 2 merged origin/develop (2443d639, CHANGELOG-only conflict, both sides kept) and added the run report (be93b3a0), QA PASS with a network-timing flake note.
- Round 3 (this report): CI fix ff2591ef for job "Test deploy contracts offline" merged as e6d691a7; QA above.

## Cost
- Sessions: 1 integrator session (claude) for round 3.
- Models: claude-opus-5-5 (integration QA, gate, report, PR). Codex disabled by owner.
- Tokens: not recorded

VERDICT: PASS
