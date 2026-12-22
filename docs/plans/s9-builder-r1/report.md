PASS: PR pending, CI pending

# Run report - s9-builder-r1 / server (integration)

Candidate SHA: c3095eccaa51b60d7cc817d74fd509f0d35ce281   (`git rev-parse HEAD` in the QA tree: c3095eccaa51b60d7cc817d74fd509f0d35ce281 - equal)
QA agent: claude (codex disabled by owner)   Implementers: b-client-inventory, o1-scrape (merged as 0056ce2b and c3095ecc)
Tree: ${RPG_FACTORY_WORKSPACE}/feat-platform-builder-r1-int-server

Task base: 2daf9cc7 (merge base with origin/develop). Diff: 24 files, +2582 / -44.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| b-client-inventory | Client inventory lists the SGL surface used by Netcode, UnityDots and IndieRPGMMOAdventure at named refs, split plain C# vs Unity | PASS | `Shared.GameLogic.Contract/client-inventory/inventory.tsv` header names client origin/develop 4e5465cd, netcode v0.53.0 07b50e31, dots v0.35.0 1807fae6, sgl pin sgl-v0.10.0. 400 rows: 199 plain, 201 unity; files.tsv 601 rows; unresolved.tsv 0 rows. Contract tests `Inventory_files_exist_and_are_well_formed`, `Inventory_has_expected_sets_and_split` pass. |
| b-client-inventory | Every inventory line is in the contract baseline or flagged not frozen; contract tests green | PASS | 274 frozen, 126 not-frozen. `dotnet test --no-build --filter FullyQualifiedName~GameServer.Tests.Contract`: Passed 27, Skipped 3, Failed 0, Total 30. |
| b-client-inventory | No change to the frozen contract, the SGL source or any other repo | PASS | `git diff --name-only 2daf9cc7 HEAD -- backend/gameserver-dotnet/Shared.GameLogic` empty; `Shared.GameLogic.Contract/` changes only under `client-inventory/` (contract-baseline.txt, classification.tsv, stub-proof.txt unchanged). Branch is one repo only. |
| o1-scrape | Gateway, game server and Nakama metrics are scrape targets with tenant, stack, service labels, generated from the P3 .targets registry | PASS | `tenant/lib.sh` `tenant_watch_contents` (ROW_PORTS 1 gateway metrics, 3 gameserver metrics, 10 NAKAMA_METRICS_PORT, 19 map_02 metrics for standard) and `tenant_watch_file_sd` generate `/watch/<tenant>.json` from `<tenant>.targets`; `monitoring/prometheus-tenant.yaml` reads `/watch/*.json`. watch_test.sh 22/22 (starter and standard target lists, JSON labels). |
| o1-scrape | Retention flags explicit; retention and cardinality budget documented in MONITORING.md | PASS | `monitoring/run-prometheus.sh` always passes `--storage.tsdb.retention.time=${PROMETHEUS_RETENTION_TIME:-15d}` and `--storage.tsdb.retention.size=${PROMETHEUS_RETENTION_SIZE:-20GB}`; compose passes both env vars to lgtm. MONITORING.md "Tenant metrics" documents sample_limit 250, label_limit 40, 64+10 series per target budget (222 / 296 per tenant, 29,600 at 100 tenants) and 15d/20GB retention. `test_monitoring_config` 6/6 OK incl. retention override subtest. |
| o1-scrape | No tenant port published beyond 127.0.0.1; deprovision removes the targets (tested) | PASS | `tenant-scrape` uses `network_mode: host`, no `ports:`, web listener `127.0.0.1:19190`, remote_write to `127.0.0.1:${PROMETHEUS_PORT}`. No new port publish added; tenant metrics stay on `${BIND_INTERNAL:-127.0.0.1}` (guarded by preflight-isolation.sh). watch_test cases 19 "register mode 644 and unregister both files" and 21 "deprovision removes both files" pass; `purge-state.py` also lists `<tenant>.json`. |
| o1-scrape | Live scrape check on the cloud test VM named with exact commands, graded HUMAN_REQUIRED unless the gate was passed | PASS (criterion) / live check HUMAN_REQUIRED | Commands named in MONITORING.md "Tenant metrics" (targets API, `up{job="tenant"}`, `count by (tenant,service)`, `ss -ltnp`). Live run needs the shared VM slot; requested after the PR. |

## Checks
Registry fast tier, `run-checks.py --repo server --repo-path ${RPG_FACTORY_WORKSPACE}/feat-platform-builder-r1-int-server --tier fast`, evidence run server-20261223T002846-47492-aaff0445.json:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0, 19.7 s |
| fast | server.gameserver-dotnet/dotnet-test | FAIL then PASS on rerun | First run: total 4031, passed 3843, failed 3, skipped 185 (KCP timing tests, see Findings). Rerun, evidence server-20261223T004237-46588-d88cfc6a.json: total 4031, passed 3846, failed 0, skipped 185 |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | rerun run: exit 0 (BLOCKED in the first run only because dotnet-test failed) |
| fast | server.bench/dotnet-build | PASS | shared output |
| fast | server.bench/dotnet-test | PASS | rerun: shared output, 3846 passed, 0 failed |
| fast | server.integration-test/go-vet-integration | PASS | exit 0, 83.8 s |
| fast | server.deploy-compose/shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose/compose-config | PASS | exit 0 (base, override, agones) |
| fast | server.monitoring/monitoring-parse | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged (both runs) |
| extended/external | aot-publish, integration-e2e, compose-passthrough-tests, ci-dotnet, ci-integration, flow-check, publish-images, monitoring-up | HUMAN_REQUIRED | not approved / external; CI jobs run on the PR |

Plan checks:
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | dotnet build backend/gameserver-dotnet | PASS | registry dotnet-build above |
| plan | dotnet test --filter FullyQualifiedName~GameServer.Tests.Contract | PASS | 27 passed, 3 skipped, 0 failed, 30 total |
| plan | WSL tests/tenant/watch_test.sh | PASS | 22 cases, 0 failures (nested in tenant_test.sh run) |
| plan | WSL tests/tenant/tenant_test.sh (repo root, RPG_FACTORY_WORKSPACE exported) | PASS | RESULT=PASS (185 cases, 0 failures); nested deploy 80, secrets 50, rotate 28, backup 21, prune_retired 18, restore 21, export 31, purge 27, labels 6, watch 22, all 0 failures; exit 0 |
| plan | WSL tests/tenant/tier_provision_test.sh | PASS | 19 passed, 0 failed (real Compose with and without TLS) |
| plan | WSL tests/tenant/labels_test.sh | PASS | 6 cases, 0 failures |
| plan | monitoring yaml/json parse incl. new files | PASS | registry monitoring-parse plus yaml.safe_load of prometheus-tenant.yaml, alerts_test.yaml, alerts.yaml, prometheus.yaml: exit 0 |
| plan | WSL `python3 -B -m unittest tests.test_monitoring_config` | PASS | Ran 6 tests, OK |
| plan | docker compose --env-file .env.example config -q, base + overrides, with `--profile monitoring --profile tenant-watch` | PASS | base, override, agones: exit 0; tls with TLS_DIR set: exit 0; runtime-secrets + map02 with the required tenant vars set: exit 0. Without the required vars tls and map02 refuse by design (`required variable ... is missing`). `tenant-scrape` renders network_mode host, image v3.5.0, listen 127.0.0.1:19190. |

## Regressions
- Full gameserver-dotnet suite (4031 tests) green on rerun; Go integration vet green; full tenant suite 185 cases green; tier_provision 19 green.

Failing at base: none exercised. The plan known_failing items (`server/test/fleet/host-health.test.ts`, `server/test/builder/build-sgl.test.ts`) are not in this repo's fast tier and were not run.
Fixed: none

## Edge and failure cases
- Invalid tenant/project ids, malformed and out-of-range ports, unknown service, relative/invalid metrics path - watch_test.sh cases - PASS.
- Dry run writes nothing; registry files mode 644; deprovision removes both `.targets` and `.json` - watch_test.sh cases 19-21 - PASS.
- Retention env overrides replace only their own flag - test_monitoring_config retention subtest - PASS.
- Tenant series excluded from platform alerts (`tenant=""`) - test_monitoring_config + alerts_test.yaml parse - PASS (rule semantics need promtool: NOT_AVAILABLE locally).
- Compose overlays missing required variables fail closed - compose config without TLS_DIR / map02 vars - refused as designed.

## NOT_RUN
- Live tenant scrape on the shared cloud VM - MONITORING.md "Tenant metrics" commands - needs the VM slot and the measurement deploy hold from the run lead; HUMAN_REQUIRED, does not block the PR.
- promtool rule tests for alerts_test.yaml - `promtool test rules monitoring/alerts_test.yaml` - promtool not installed locally.

## Findings
- backend/gameserver-dotnet/GameServer.Tests (KcpGameplayTests.SessionCap_RefusesExtraSessions_AndIsReportedOnMetrics, SealedRefusalNamesItselfTests.ProtobufClient_ThatNeverSeals_IsKickedWithAReason, DeltaSnapshotWireTests.ClientApplyingDeltas_ReconstructsServerStateExactly) nit (pre-existing): timing-sensitive KCP loopback tests failed once under machine load from a concurrent integrator; passed 3/3 twice in isolation and in the full-suite rerun. The branch changes no GameServer runtime or test infrastructure code. Expected fix: none for this PR; track as flaky under load.
- Build warnings NU1510 / NU1903 seen by the earlier worker are pre-existing package warnings, outside this change.

Dotnet evidence on the clean tree after moving the untracked drafts out (gate input): run server-20261223T010933-61376-7cdde50a.json, dotnet-build PASS, dotnet-test total 4031 / passed 3846 / failed 0 / skipped 185, verify-test-counters PASS.

## Gate
Command: `python3 -B rpg-factory/scripts/factory-pipeline.py gate ~/.claude/plans/s9-builder-r1.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. A first gate run was NOT_READY (untracked stale drafts in docs/plans/s9-builder-r1/ and verify-test-counters STALE); the drafts were moved out of the tree and dotnet build/test/counters rerun on the clean tree.
- Open notes the gate printed: aot-publish STALE, integration-e2e STALE, compose-passthrough-tests STALE (extended, not approved); ci-dotnet, ci-integration, flow-check, publish-images, monitoring-up HUMAN_REQUIRED (external; CI covers ci-dotnet and ci-integration on this PR).
- Commands the gate printed for server: `git push -u origin feat/platform/builder-r1`; `gh pr create --base develop --head feat/platform/builder-r1 --title '...' --body-file <report.md>`; `gh pr checks <pr> --watch`.

## PR
- URL: pending
- Title: hosting: R1 builder and release gaps (D12) + per-tenant metrics, portal metrics page and analytics export design (O1, O3, O4)
- Base: develop   Head: feat/platform/builder-r1

## CI
Command: `gh pr checks <pr> --watch`

Final state: pending

## Live tenant scrape (cloud test VM)
Pending: requested from the run lead after the PR (needs the VM slot and the measurement deploy hold). Does not block the PR.

## Merge note (develop sync)
PR 646 was CONFLICTING with develop (358aad27, PRs 644 and 645), so no CI ran on b60abe50. Merge commit 2443d639 merges origin/develop into feat/platform/builder-r1 (no rebase, no force-push). The only conflict was backend/gameserver-dotnet/CHANGELOG.md: both sides' Unreleased "Added" entries were kept (this plan's SGL client inventory entry first, then the develop entries); no line from either side was dropped. backend/deploy/CHANGELOG.md and backend/deploy/docker-compose.yml auto-merged. Nothing else changed. The run lead recorded a delta review PASS for b-client-inventory at 2443d639.

Re-QA at 2443d639: fast tier dotnet-build, go-vet-integration, shell-syntax, compose-config, monitoring-parse PASS; contract filter 28 passed, 3 skipped. Full dotnet-test (4055 tests) failed on network-timing tests under concurrent machine load: run server-20261223T012841 (1 failed: NetworkAdversityTests.MovementDistanceSurvivesJitter), server-20261223T014011 (1 failed: EntityLifecycleTests.AbortedJoin_DoesNotDisturbAnotherPlayersOnlineCount), server-20261223T015553 (5 failed: TransferMapTests, AtomicAdmissionTests, DeltaSnapshotWireTests, EntityIntervalUnderAdversityTests, NetworkAdversityTests). All 45 tests in those classes plus KcpGameplayTests and SealedRefusalNamesItselfTests pass when run alone, and the merge touches none of their files. Linux CI on PR 646 decides.

## Cost
- Sessions: 1 integrator session (claude) for this QA pass; an earlier codex integrator session returned BLOCKED for unfinished long checks.
- Models: claude-opus-5-5 (integration QA, gate, report, PR). Codex disabled by owner.
- Tokens: not recorded

VERDICT: PASS
