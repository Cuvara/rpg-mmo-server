PENDING: first line is filled after PR and CI.

# Run report - s10-analytics-export / server (integration)

Candidate SHA: 7c25956b4c90fda52c7775c7fafd56dec9e4a4ca   (`git rev-parse HEAD` in the QA tree: 7c25956b4c90fda52c7775c7fafd56dec9e4a4ca - equal)
QA agent: claude (claude-opus-5-5)   Implementers: f1-sgl-hook, f1b-sgl-rebump, f1c-develop-merge, f2-gameserver, f2-measure, f3-nakama, f3b-login-bound, f4-tenant (see the task lead reports)
Tree: C:/Workspaces/UnityIndie/srv-feat-analytics-s10-analytics-export (branch feat/analytics/s10-analytics-export, clean before and after)

Run conditions: one suite at a time (about 6 GB free), `dotnet build-server shutdown` after each dotnet run, no Unity, no Docker daemon (local Docker off by owner decision; only the compose CLI was used). origin/develop is still 349d896f, already merged; no new merge was needed.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| f1-sgl-hook | Emit NoSink with null Sink, Accepted through a test sink; Rejected test per ADR section 3 limit | PASS | AnalyticsHooksTests 89/89 passed: `Emit_WithNullSink_ReturnsNoSink`, `Emit_ValidEvent_ReachesSinkWithSameArguments`, `Validate_DataOver512Bytes_IsDataTooLarge`, `Validate_EventOver1024Bytes_IsEventTooLarge`, `Add_NinthKey_FailsAndSetsOverflowed_EventIsTooManyKeys`, `Validate_DuplicateKey_IsDuplicateKey`, `Validate_InvalidKey_IsKeyInvalid`, `Validate_DefaultEmptyAllowlist_RejectsEveryName`, `Emit_NullOrEmptyEntityId_IsRejected` |
| f1-sgl-hook | Emit allocates nothing on Accepted | PASS | `Emit_AcceptedPath_AllocatesNothing` passed |
| f1-sgl-hook | SGL 0.13.0 / contract 0.3, regenerated identity and baseline, StubProofGateTests, template stub | PASS (superseded by f1b/f1c) | package.json 0.14.0, SglIdentity.cs:13-14 `0.14.0` / `0.4`, engine-contract-version `0.4`. `StubProofGateTests.Engine_compiles_against_the_class_a_stub` passed. Develop's own 0.13.0 / 0.3 is the base |
| f1-sgl-hook | READY_TO_TAG, no tag created | PASS | `git ls-remote --tags origin 'sgl-v0.14*'` empty. `sgl-v0.13.0` is develop's own tag on 349d896f, not created by this plan |
| f3-nakama | login and new-purchase events with ADR envelope; replay writes none | PASS | `go test ./... -race`: nakama/auth ok, nakama/purchase ok, nakama/analytics ok (TestNewPurchaseEmitsOneEventAndReplayEmitsNone in purchase) |
| f3-nakama | login within bound with Redis unreachable or slow | PASS | `go test ./auth/ -race -run TestLoginDoesNotWaitOnAnalytics -count=20`: 20/20 PASS (3.27-3.62 s each, 69.2 s total) |
| f3-nakama | player_id, purchase_ref, event_id equal the cross-language vectors | PASS | nakama/analytics ok (TestPseudonymVectors, TestPurchaseEventIDStableAcrossEmits) |
| f3-nakama | no forbidden field; env names for f4 | PASS | nakama/analytics ok (TestNoForbiddenFields). Env names: REDIS_ADDR, REDIS_PASSWORD, ANALYTICS_PLAYER_KEY, ANALYTICS_STREAM_MAXLEN |
| f2-gameserver | session_end, level, custom reach events:analytics with envelope; reconnect inside hold yields one session_end | PASS | AnalyticsEmitterTests 36/36, AnalyticsLifecycleTests 7/7: `SessionEnd_EnvelopeFieldsInOrder`, `Level_WithAndWithoutPreviousLevel`, `Custom_DataSlotsInOrderWithEachValueKind`, `ReconnectInsideTheHold_YieldsOneSessionEnd_WithTheDurationFromTheFirstJoin`, `AReconnectInsideTheHold_DoesNotEndTheStay_OneSessionEndCoversTheFirstJoin` |
| f2-gameserver | every ADR section 4 limit drops and counts by reason; /status and METRICS.md | PASS | `EveryReason_IsCountedInTheEmitterCounters`, `RateSession_AfterBurstTen_ThenRefillsOnePerSecond`, `RateProcess_After100EventsAcrossPlayersAndTypes`, `QueueFull_WhenTheStreamBlocks_DropsOldestAndCounts`, `TooLarge_OversizedData`; ServerStatusAnalyticsTests 4/4 (`DroppedFieldNames_AreTheMetricReasonLabels`) |
| f2-gameserver | player_id equals plan vector; disabled without key counts no_sink | PASS | `AnalyticsSettingsTests.PlayerId_MatchesThePlanVector`, `DisabledEmitter_CountsNoSinkForEveryType`, `CreateAsync_IsDisabledWithoutKeyOrRedis` passed |
| f2-gameserver | knob passthrough, GoldenVectors unchanged, snapshot allocation test | PASS | Deploy filter 24/24; `git diff origin/develop --stat -- .../GoldenVectors/` empty; SnapshotAllocationTests 10/10 |
| f4-tenant | ANALYTICS_PLAYER_KEY provisioned, purged, never printed | PASS | tenant_test.sh case `encrypted tenant storage and runtime contracts: secrets_test.sh passes` and purge_test PASS inside the 186-case run (185 PASS; the one FAIL is the WSL compose-plugin case below) |
| f4-tenant | read-analytics-events: only id/after/count, exact output format | PASS | `bash backend/deploy/tests/tenant/analytics_test.sh` (WSL): `RESULT=PASS cases=26` (normal page, empty stream, trimmed range, bad arguments, caps) |
| f4-tenant | game server and Nakama get Redis addr, password, key, MAXLEN in tenant compose | PASS | `docker compose -f docker-compose.yml -f tenant/compose.logs.yml -f tenant/compose.runtime-secrets.yml --env-file .env.example --profile realtime config --format json` (TENANT_ID=qa): nakama and gameserver-dotnet have REDIS_ADDR=redis:6379, ANALYTICS_STREAM_MAXLEN passed through, mounts /run/tenant-secrets/REDIS_PASSWORD and /run/tenant-secrets/ANALYTICS_PLAYER_KEY, entrypoint /run/tenant-secret-entrypoint.sh. map_02 covered by tier_provision_test real-Compose cases (19/19 with the plugin) |
| f4-tenant | deploy docs and CHANGELOG updated | PASS | backend/deploy/docs/TENANTS.md:43,53,93,125; backend/deploy/CHANGELOG.md in the diff |
| f1b-sgl-rebump | contains origin/develop bb0c52c4+ through a merge commit | PASS | merges b7fb6ef7 and f3899ab3; `git merge-base --is-ancestor origin/develop HEAD` true; no rebase |
| f1b-sgl-rebump | SGL 0.14.0 / contract 0.4; develop 0.13.0 / 0.3 content intact | PASS | versions as above; `git diff origin/develop -- Shared.GameLogic/CHANGELOG.md` removes 0 lines |
| f1b-sgl-rebump | hooks build and test together; baseline additions only | PASS | dotnet-build PASS, dotnet-test 4543 passed / 0 failed; contract-baseline.txt numstat vs origin/develop: 62 added, 0 removed |
| f1b-sgl-rebump | template stub exported, builds against 0.4 | PASS (FAIL_AT_BASE test) | `tools/sgl-template/export.sh <tmp> --ref HEAD` -> `contract=0.4`; exported platform tests build and run: 255 passed, 1 failed (VectorCoverageTests, FAIL_AT_BASE), 1 skipped |
| f2-measure | record-only doc: expected values, control arm, bound, NOT_RUN, follow-up steps | PASS | backend/docs/measurements/analytics-stream-redis-budget.md (checked by the previous integrator at 9484cc7c; file unchanged since) |
| f2-measure | MAXLEN 20000 UNMEASURED; ADR 0004 open question 3 open | PASS | same doc, lines 75-78 |
| f2-measure | VM untouched | PASS | doc line 61; no leg started |
| f3b-login-bound | root cause stated with evidence | PASS | f3b lead report: measurement noise (GC STW 316-551 ms under -race; control arm with analytics off max 217 ms), probe f3b/probe-race.txt |
| f3b-login-bound | TestLoginDoesNotWaitOnAnalytics 20/20 -race; fails if login waits | PASS | 20/20 here (above). Fault injection shown by the f3b lead and verify ("login 4097 did not return within 5s"); not repeated here (read-only QA) |
| f3b-login-bound | all backend/nakama tests green | PASS | `go vet ./...` clean; `go test ./... -race`: 18/18 packages ok; run-checks go-test 2620/2620 |
| f1c-develop-merge | contains origin/develop 349d896f through a merge commit | PASS | f3899ab3 "Merge origin/develop (349d896f)"; origin/develop still 349d896f |
| f1c-develop-merge | SGL 0.14.0 / contract 0.4; develop content intact | PASS | as f1b |
| f1c-develop-merge | hooks build and test together; baseline additions only | PASS | as f1b |
| f1c-develop-merge | template stub exported, builds against 0.4 | PASS (FAIL_AT_BASE test) | as f1b |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.nakama/go-vet | PASS | exit 0, 17.2 s |
| fast | server.nakama/go-test | PASS | passed=2620, failed=0, skipped=0 |
| fast | server.nakama/go-build | PASS | exit 0 |
| fast | server.shared-gamelogic/check-metas | PASS | exit 0 |
| fast | server.shared-gamelogic/sgl-determinism | PASS | exit 0 |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | server.content/content-json | PASS | exit 0 |
| fast | server.content/content-loader-tests | PASS | total=529, passed=529 |
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0, 112 s |
| fast | server.gameserver-dotnet/dotnet-test | PASS | total=4732, passed=4543, failed=0, skipped=189 (skip families: Redis/Postgres container tests, Bench, golden Regenerate) |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | exit 0 |
| fast | server.bench/dotnet-build, dotnet-test | PASS | 4543 passed / 0 failed / 189 skipped |
| fast | server.deploy-k8s/validate-manifests, autoscaler-rule-offline, shell-syntax | PASS | exit 0 each |
| fast | server.deploy-compose/shell-syntax, compose-config | PASS | exit 0 each |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged in all four runs |
| task | `dotnet test GameServer.Tests --filter Contract|Deploy|Analytics|SnapshotAllocationTests` | PASS | 362 total, 359 passed, 3 skipped (the three `Regenerate`/report-writer tests), 0 failed |
| task | `BENCH_TICK=1 dotnet test --filter TickAllocationBench` | PASS | 4/4; CustomEventEmitAllocation: custom events (phase emit) 0.0 bytes/tick over 2000/2000 ticks |
| task | `go test ./auth/ -race -run TestLoginDoesNotWaitOnAnalytics -count=20` | PASS | 20/20 |
| task | `go vet ./... && go test ./... -race` (backend/nakama) | PASS | 18/18 packages ok |
| task | shellcheck 0.9.0 (WSL) on 14 touched tenant scripts and tests vs origin/develop | PASS | no new error or warning; rotate_test.sh 1 fewer and secrets_test.sh 2 fewer SC2034 warnings; the 2 new files have none |
| task | tenant_test.sh (runner `bash backend/deploy/tests/tenant/tenant_test.sh`, WSL) | PASS (env) | 185/186. The 1 FAIL is case `tenant tiers: provisioning, port blocks, connection budgets and compose`: its two real-Compose subcases fail because WSL `docker` does not find the compose plugin (`docker: unknown command: docker compose`). With a temp DOCKER_CONFIG linking /usr/libexec/docker/cli-plugins/docker-compose (compose CLI only, no daemon): `tier_provision_test.sh` 19 passed, 0 failed. Same finding as the f4 lead |
| task | analytics_test.sh | PASS | 26/26 |
| task | tools/sgl-template/export.sh + exported platform tests | PASS (FAIL_AT_BASE test) | contract=0.4; 255 passed / 1 failed / 1 skipped |
| extended / external | aot-publish, integration-e2e, ci-dotnet, ci-integration, nakama-plugin-image, compose/deploy passthrough, cd-deploy, client-sgl-pin | HUMAN_REQUIRED | covered by PR CI where applicable |

## Regressions
- Suites outside the owned paths that ran, with counts: full GameServer.Tests (4543 passed), all 18 nakama packages, content loader (529), all tenant suites (186 cases), k8s and compose checks.

Failing at base: exported sgl-template `VectorCoverageTests.EveryShippedVectorFileHasAReplay` (FAIL_AT_BASE - an export of origin/develop 349d896f fails the same way: 255 passed, 1 failed; develop's GoldenVectors/custom_fields.json has no template replay)
Fixed: none (the listed known_failing TS tests are in the platform repo, not run here)

## Edge and failure cases
- Login with blocked writer, unreachable Redis, queue overflow - TestLoginDoesNotWaitOnAnalytics x20 with -race - PASS 20/20.
- Reconnect inside the hold, duplicate-login kick, transfer, hold expiry - AnalyticsLifecycleTests 7/7 - one session_end each.
- Disabled emitter (no key) - `DisabledEmitter_CountsNoSinkForEveryType`, `WithoutAnEmitter_TheServerOwnsADisabledOne_CountingNoSink` - PASS.
- read-analytics-events bad arguments, empty stream, trimmed range, 1 MiB cap - analytics_test.sh 26/26.
- Compose stack without the compose plugin (WSL) - tier_provision real-Compose subcases fail; pass 19/19 with the plugin.

## NOT_RUN
- Live redis-cli read on a running tenant stack - needs a Docker daemon - local docker off by owner decision.
- f3b fault injection rerun - needs a source edit - read-only QA; the f3b lead and verify sessions recorded it.
- aot-publish, integration-e2e and other extended/external checks - HUMAN_REQUIRED, run in PR CI (ci-dotnet.yml, ci.yml).

## Findings
- tools/sgl-template/template/SglTools/Shared.GameLogic.Tests/VectorCoverageTests.cs:34 pre_existing. The exported template test fails because develop's custom_fields.json has no template replay. `.github/workflows/sgl-template-release.yml:67` runs `tools/sgl-template/tests/export_test.sh` on release, so the sgl-v0.14.0 template asset release fails until develop adds a custom_fields replay or lists the file. Fix on develop before the tag.
- WSL docker CLI on this host does not find the compose plugin by default (environment, not code). The tenant real-Compose subcases need DOCKER_CONFIG or the plugin path locally.


## Analytics stream budget (UNMEASURED)
- `ANALYTICS_STREAM_MAXLEN` 20000 is an UNMEASURED working default: see backend/docs/measurements/analytics-stream-redis-budget.md. The expected worst case of about 20 MiB against the 128 MiB noeviction budget is arithmetic, not a result. ADR 0004 open question 3 stays open.
- SGL is 0.14.0 with engine contract 0.4. No tag is created by anyone in this plan; the parent tags sgl-v0.14.0 after the develop merge.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s10-analytics-export.plan.json`   Result: NOT READY (exit 1)
- Blockers: `BLOCKER client: integration branch feat/analytics/s10-analytics-export does not exist`. This is the client leg (f1-client-pin waits for the sgl-v0.14.0 tag and the Unity freeze). The run lead's note 2 (2026-12-24) says to deliver the server PR anyway and list the client leg as pending.
- Server notes: open checks for CI or a person: nakama-plugin-image, client-sgl-pin, ci-dotnet, ci-integration, server-dry-run, k8s-verify, cd-deploy, flow-check, publish-images (HUMAN_REQUIRED); golden-regen, aot-publish, integration-e2e, validate-k8s-app, deploy-passthrough-tests, compose-passthrough-tests (STALE, extended).
- Commands the gate printed: none (NOT READY). The push and PR follow the run lead's note 2.

## Pending
- Client leg f1-client-pin: waits for the sgl-v0.14.0 tag and the end of the Unity freeze.

## Follow-up tasks
- f2-measure-run: loadtest analytics rate driver (backend/loadtest) + measured VM run on CD :dev under the measurement deploy hold, 90+ minute window, typical and 100 events/s rates, control arm, MAXLEN keep/change recommendation; closes ADR 0004 open question 3. Ready to dispatch right after the develop merge.
- Develop fix before the sgl-v0.14.0 tag: add a custom_fields.json replay to the sgl-template tests (or list the file), otherwise sgl-template-release.yml fails on export_test.sh.
- After the develop merge: READY_TO_TAG sgl-v0.14.0 goes to the parent, with the merge commit on develop as the target.

## PR
- URL: see the first line (filled after the PR is opened)
- Title: feat(analytics): S10 analytics events export (SGL AnalyticsHooks, game server and Nakama emitters, tenant read verb)
- Base: develop   Head: feat/analytics/s10-analytics-export

## CI
Command: `gh pr checks <pr> --watch`. Results are in the run lead report.

## Cost
- Sessions: integrator 1 (this session) plus the task leads, verify sessions and the earlier integrator listed in the task lead reports
- Models: claude-opus-5-5 (integrator and verify sessions); codex unavailable (SAME_MODEL)
- Tokens: not recorded

VERDICT: PASS
