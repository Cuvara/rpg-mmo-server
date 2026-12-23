PASS: https://github.com/Cuvara/rpg-mmo-server/pull/649 merged into develop as 4f8073ed (merge commit) on green CI: PR head c3aff8cd 18/18 checks pass; develop push CI Backend, GameServer .NET, SGL identity, Publish images green; READY_TO_TAG sgl-v0.12.0

# Run report - s9-social-mod / server (integration)

Candidate SHA: 7c406a43e746ff646a84221c9ad72ae55d550aed   (`git rev-parse HEAD` in the QA tree: 7c406a43e746ff646a84221c9ad72ae55d550aed - equal)
QA agent: claude (claude-opus-5-5; codex disabled by owner, same-family review)   Implementers: server tasks on claude-sonnet-5-5 (codex disabled by owner)
Tree: ${RPG_FACTORY_WORKSPACE}/int-s9-social-mod-server (integration checkout, branch feat/social/s9-social-mod)

Delta since the previous integration QA PASS at 39a68b44: merge of origin/develop d1ec1ee4 (PR #648 s9-dx-sdk, PR #650 s9-vm-measure) as 7c406a43, with a union resolution of backend/deploy/CHANGELOG.md. The develop side brings backend/loadtest/results, deploy monitoring/tenant tooling, docs, tools/sgl-template and two gameserver-dotnet Contract test files (client inventory). origin/develop is still d1ec1ee4, so the topic is up to date with develop.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| adr-social | ADR section with Status, Context, Decision 1-6, Consequences, Alternatives rejected, Follow-ups | PASS | backend/docs/ARCHITECTURE-DECISIONS.md:5859 `## ADR-37` (the social ADR is ADR-37 per run-lead notes; ADR-36 belongs to s9-extensibility). Decisions at :5924, :5957, :6027, :6147, :6208, :6323; Consequences, Alternatives rejected and Follow-ups present. Status reads "Accepted" (not "proposed") because the owner approved it on 2026-12-22 (:5861, :6497) - expected after the gate |
| adr-social | Each decision names the Nakama API (nakama-common version from go.sum) and owning module | PASS | ADR-37 header names `github.com/heroiclabs/nakama-common@v1.47.0`; "Owning module(s)" bullet in every decision (ADR lines +92, +167, +282, +348, +459, +485 from :5859) |
| adr-social | No wire.proto / protocol_version change, justified for matchmaking | PASS | ADR-37 "No `wire.proto` change and no `protocol_version` change" paragraph (:6298 region) with numbered justification; branch diff does not touch shared/proto |
| adr-social | Owner approval named as the human gate | PASS | "Approval gate" paragraph (:6496-6497), gate satisfied 2026-12-22 |
| chat-sgl | ChatHooks.Filter default behaviour covered by tests | PASS | GameServer.Tests/Chat/ChatHooksTests.cs, ChatFilterTests.cs; full dotnet-test at 7c406a43 (includes Chat, Contract, StubProofGate, SglIdentityFreshness): total 4115, passed 3928, failed 0, skipped 187 |
| chat-sgl | StubProofGateTests and full dotnet-test green; GoldenVectors unchanged | PASS | Full dotnet-test at 7c406a43: total 4115, passed 3928, failed 0, skipped 187 (StubProofGate included). `git diff origin/develop...HEAD` lists no GoldenVectors file |
| chat-sgl | check-metas green; CHANGELOG Unreleased entry; package.json not bumped | PASS | check-metas PASS; Shared.GameLogic/CHANGELOG.md `## [Unreleased]` entry; package.json `"version": "0.11.0"` and not in the diff |
| chat-sgl | READY_TO_TAG candidate named, client pin-bump follow-up | PASS | CHANGELOG targets 0.12.0 ("sgl-v0.11.0 is taken"); `git ls-remote --tags origin` shows sgl-v0.11.0 as newest, sgl-v0.12.0 free. Candidate sgl-v0.12.0; client pin-bump is a follow-up |
| mod-nakama | Admin RPC caller refusal, ban expiry, banned at gateway_token, audit, report rate limit, cross-game | PASS | moderation: TestEveryServerRPCRefusesClientSession, TestBanExpiry, TestActionAuditAndEvent, TestReportPlayerRateLimit, TestCrossGameIsolation(+ThroughRPCs); auth: TestGatewayTokenBan* |
| mod-nakama | go vet / go test -race green | PASS | nakama go-vet PASS; server.nakama/go-test at 7c406a43: passed 2509, failed 0 |
| mod-nakama | doc.go describes storage model and RPC payloads | PASS | backend/nakama/moderation/doc.go |
| chat-nakama | Rate limit, filter, mute, join refusals incl. cross-game rooms | PASS | chat: TestSendRateLimit, TestSendLimiter, TestFilterMask, TestSendFilterAndRewrite, TestSendModeration, TestSendMuteChecksBeforeRateLimit, TestBeforeChannelJoin, TestWhisperJoin |
| chat-nakama | go vet / go test -race green | PASS | as mod-nakama |
| friends-nakama | Invite/accept/block/remove, blocked cannot invite, cross-game list isolation | PASS | friends: TestFriendFlows, TestBlockedAndValidation, TestRPCFlow, TestListGameIsolationAndPagination, TestBeforeStatusFollowGameIsolation |
| friends-nakama | go vet / go test -race green | PASS | as mod-nakama |
| guild-nakama | Role matrix, last leader, officer vs leader, cross-game/guild, direct group API refused | PASS | guild: TestPermittedMatrix, TestRolePermissionMatrixThroughRPCs, TestGuildLeave, TestCrossGuildWritesRefused, TestCrossGameRefused, TestDirectGroupHooksRefuse |
| guild-nakama | go vet / go test -race green | PASS | as mod-nakama |
| mm-nakama | Non-leader refused, solo/party accepted, matched record, expired refused, cross-game refused | PASS | matchmaking: TestBeforeMatchmakerAddAccepted/Refused, TestBeforeMatchmakerAddGameScoping, TestMatchedWritesInOneMultiUpdate, TestMatchGetRPC, TestEndToEndTicketsToMatchGet, TestProcessCrossGameAndContentNeverMix |
| mm-nakama | go vet / go test -race green | PASS | as mod-nakama |
| nakama-wireup | Plugin builds; every RPC/hook registered once; ledger guard tests | PASS | nakama go-build PASS; main_test.go:304 TestInitModuleRegistersEverythingExactlyOnce; ledger/hooks_test.go |
| nakama-wireup | Docs list every new RPC with payloads and caller kind | PASS | backend/nakama/docs/API.md in diff (reviewed in task QA; delta review PASS) |
| nakama-wireup | go vet / go test -race green | PASS | as mod-nakama |
| nakama-wireup | ledger Before{Write,Delete}StorageObjects compose moderation.IsProtectedCollection | PASS | ledger/hooks.go:73; ledger/hooks_test.go:63 TestBeforeStorageModerationAndGuildCollections; moderation/forgery_test.go:159 |
| nakama-deploy-knobs | Manifests carry the knobs with ADR defaults | PASS | deploy/docker-compose.yml and deploy/k8s/data/nakama.yaml: MATCHMAKING_CONTENT, MATCHMAKING_TICKET_TTL, NAKAMA_MATCHMAKER_INTERVAL_SEC, NAKAMA_MATCHMAKER_MAX_INTERVALS, all empty/off by default |
| nakama-deploy-knobs | No .env or secret file touched | PASS | branch diff has no .env or secret file |
| mod-gateway | Banned refused at auth, timeout policy, ban closes socket + one kick per session, cursor survives restart | PASS | server: TestModeration_AuthCheck, TestEvictModerated_*; cmd/gateway: TestModerationSettingsPolicyAndClientTimeout; moderation: TestCheckHonoursContextDeadline, TestPollerCursorSurvivesRestart |
| mod-gateway | go vet / go test -race green for gateway | PASS | gateway go-vet, go-build PASS. server.gateway/go-test at 7c406a43: passed 1167, failed 0, skipped 1 (known_failing TestCoordinatedAssignmentSamePlayer/redis passed) |
| mm-gateway | Matched users same address, non-member refused, expired refused, party flow unchanged | PASS | transfer: TestTwoMatchedUsersGetTheSameInstanceFromOneAllocation, TestMatchEntryRefusals, TestAPassedDeadlineIsRefusedBeforeAnyClaim, TestPartyFlowThroughNakamaIsUnchanged |
| mm-gateway | go vet / go test -race green for gateway | PASS | as mod-gateway |
| it-moderation | integration test passes locally | PASS | integration-e2e at 7c406a43 (passed 105, failed 0) includes TestModeration_BannedUserRefusedAtAuth PASS, TestModeration_BanKicksLiveGatewaySocketAndGameServerSession PASS |
| it-moderation | No existing test changed | PASS | integration_test diff: CHANGELOG.md plus 2 new files only |
| it-matchmaking | integration test passes locally | PASS | TestMatchmaking_MembersShareDungeonAndRefusals PASS |
| it-matchmaking | No existing test changed | PASS | as it-moderation |
| sgl-version-sync | origin/develop merged (no rebase) | PASS | HEAD 7c406a43 is a merge commit (parents 06d250fb, origin/develop d1ec1ee4); merge-base with origin/develop = d1ec1ee4 = current origin/develop |
| sgl-version-sync | SglIdentityFreshnessTests and Contract tests green | PASS | full dotnet-test at 7c406a43: 0 failed |
| sgl-version-sync | CHANGELOG names next free version; no hand-merged generated file | PASS | CHANGELOG targets 0.12.0, free on origin; SglIdentity.cs regenerated (freshness test green) |
| sgl-version-sync | READY_TO_TAG candidate | PASS | sgl-v0.12.0 (after merge on green CI; parent tags) |

| nakama-deploy-knobs | (CI fix) tenant entrypoint forwards the knobs like docker-compose.yml | PASS | tenant-secret-entrypoint.sh:44-59; `secrets_test.sh` case 32 "Nakama and Redis runtime startup flags match shared Compose (with drift controls)": PASS at 7c406a43 (14 PASS / 36 FAIL overall, the 36 are Windows file-mode failures identical to the previous run) |

## Checks
`run-checks.py --repo server --tier all --approve integration-e2e` at 7c406a4 (evidence run server-20261223T063116-52192-3576cb9d):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gateway/go-vet | PASS | exit 0 |
| fast | server.gateway/go-test | PASS | passed=1167, failed=0, skipped=1 (Go cache); uncached `go test ./... -race -count=1`: pass 1167, fail 0, skip 1 |
| fast | server.gateway/go-build | PASS | exit 0 |
| fast | server.nakama/go-vet | PASS | exit 0 |
| fast | server.nakama/go-test | PASS | passed=2509, failed=0 (Go cache); uncached `go test ./... -race -count=1`: pass 2509, fail 0 |
| fast | server.nakama/go-build | PASS | exit 0 |
| fast | server.shared-gamelogic/check-metas | PASS | exit 0 |
| fast | server.shared-gamelogic/sgl-determinism | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-test | PASS | total=4115, passed=3928, failed=0, skipped=187 |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | exit 0 |
| fast | server.bench/dotnet-build, dotnet-test | PASS | shared output with gameserver-dotnet |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| extended | server.integration-test/integration-e2e | PASS | passed=105, failed=0, skipped=0 |
| fast | server.deploy-k8s/validate-manifests (yaml parses) | PASS | exit 0 |
| fast | server.deploy-k8s/autoscaler-rule-offline, shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose/shell-syntax, compose-config | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| external/extended | nakama-plugin-image, golden-regen, client-sgl-pin, aot-publish, ci-dotnet, ci-integration, validate-k8s-app, deploy-passthrough-tests, server-dry-run, k8s-verify, cd-deploy, compose-passthrough-tests, flow-check, publish-images | HUMAN_REQUIRED | external or not approved; ci-dotnet, ci-integration and AOT publish run on the PR |
Summary: PASS 21, HUMAN_REQUIRED 14, FAIL 0, BLOCKED 0.

Deploy offline tests (CI jobs "Test deploy shell scripts offline" / "Test deploy contracts offline"), run locally on Windows Git Bash; base = `git archive d1ec1ee4 backend/deploy` (origin/develop) in a state directory:
| Test | 7c406a43 | Base / note |
|---|---|---|
| backend/deploy/tests/tenant/secrets_test.sh | 50 cases, 14 PASS, 36 FAIL; case 32 "Nakama and Redis runtime startup flags match shared Compose (with drift controls)" PASS | same 14/36 split as the previous run; the 36 are POSIX mode/owner checks that cannot hold on NTFS ("Tenant secrets identity must have no group or other permissions") |
| backend/deploy/tests/stack_advertise_test.sh | passed 8, failed 0 | |
| backend/deploy/k8s/verify/tests/secret_check_test.sh | passed 269, failed 0 | |
| backend/deploy/tests/tenant/watch_test.sh (new on develop) | 22 cases, 0 failures | |
| backend/deploy/tests/tenant/purge_test.sh (new on develop) | 27 cases, 8 FAIL | Windows only: `AttributeError: module 'os' has no attribute 'geteuid'` and `mkdir: cannot change permissions`; purge files are not in the branch diff vs develop |
| `python -m unittest discover -s backend/deploy/tests -p "test_*.py"` | Ran 490, failures 22, skipped 34 | base: Ran 449, failures 25, errors 45 (the archive lacks .github, so the cd tests error). Every one of the 22 head failures also fails at base (disk_hygiene, burn_in_collect_install, tenant_watch_registration: Windows permissions/systemd) |

## Regressions
- Full gateway (1167), nakama (2509), gameserver-dotnet (4115 discovered / 3928 passed / 0 failed) and integration_test (105) suites ran at 7c406a43; 0 failures. Deploy suites: no failure that does not also fail at base d1ec1ee4.

Failing at base: none failed in this run among the listed checks. Local deploy failures (secrets_test.sh 36 cases, purge_test.sh 8, deploy unittest 22) are Windows environment failures, present at base; CI (ubuntu) is the gate.
Fixed: server.gateway/go-test known_failing TestCoordinatedAssignmentSamePlayer/redis passed in this run (cached and uncached; likely load dependent, not a code fix).

## Edge and failure cases
- Merge resolution: backend/deploy/CHANGELOG.md keeps both sides' entries; `git diff --name-only origin/develop...HEAD -- backend/deploy` lists only CHANGELOG.md, docker-compose.yml, k8s/data/nakama.yaml and tenant/tenant-secret-entrypoint.sh (this plan's knobs).
- Develop-side Contract tests (ClientInventoryTests) run in the full dotnet-test with SglIdentityFreshness and Contract suites: 0 failed.
- KCP loopback timing flakes did not occur in this run.
- SGL version: origin tags end at sgl-v0.11.0; develop package.json is 0.11.0; sgl-v0.12.0 is free.

## NOT_RUN
- tenant_test.sh - `bash backend/deploy/tests/tenant/tenant_test.sh` - times out at 900 s on Windows (previous run); CI runs it
- nakama-plugin-image - `cd backend/deploy && make plugin` - external Docker build
- aot-publish - not approved locally; the PR's Publish AOT job covers it
- Section 9 Nakama runtime behaviours on a running Nakama - external, run-lead follow-up

## Findings
- none new. Carried follow-ups: GATEWAY_MODERATION_* knobs in no deploy manifest; ADR-37 decision 4 says guild_join while API.md and Go use guild_invite/guild_accept; IChatService.ChannelLeft carries no reason.

## Gate
Command: `factory-pipeline.py gate <plan>/s9-social-mod.plan.json`   Result: READY (READY_FOR_PR, exit 0) at 7c406a43
- Blockers: none
- Open notes: netcode ci-unity/ci-samples/ci HUMAN_REQUIRED, release-ready STALE; server extended/external checks
  HUMAN_REQUIRED or STALE as in the table; uitoolkit ci-unity/ci HUMAN_REQUIRED, release-ready STALE; every task
  SAME_MODEL review (codex disabled by owner)
- Commands the gate printed: `git push -u origin feat/social/s9-social-mod`; `gh pr create --base origin/develop --head feat/social/s9-social-mod --title 'S9 epic F: chat, friends and guilds, matchmaking, moderation on Nakama'`; `gh pr checks <pr> --watch` (PR #649 was already open, so only push and watch ran)

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/649
- Title: S9 epic F: chat, friends and guilds, matchmaking, moderation on Nakama
- Base: develop   Head: feat/social/s9-social-mod

## CI history
- Round 1 (PR head 09262498, run 51176268056): every check green except "Test deploy shell scripts offline":
  `secrets_test.sh` case 32 failed (tenant nakama wrapper did not forward the four matchmaking flags). Fixed by
  50bbc987, merged into the topic as 39a68b44.
- Round 2 (head 2fe25184): no CI started; the PR conflicted with develop d1ec1ee4 in backend/deploy/CHANGELOG.md.
- Merge: the run lead merged origin/develop d1ec1ee4 into the topic as 7c406a43 (CHANGELOG union, no rebase);
  nakama-deploy-knobs delta review PASS at 7c406a43; integration QA PASS at 7c406a43 above.

## CI
Command: `gh pr checks 649 --watch`
Result: 18 pass, 0 fail, 0 pending on PR head c3aff8cd (runs 51202982126, 51202982130, 51202982133, 51202982157,
51202982159): Build gateway, Build smoketest, Integration tests, PostgreSQL and Redis restore rehearsal, Proto bindings
up to date, Publish AOT, SglIdentity.cs is fresh, Shared.GameLogic changes are covered by a version bump,
Shared.GameLogic files all have .meta, Test & Build, Test deploy contracts offline, Test deploy shell scripts offline,
Test gateway, Test loadtest, Test nakama, Test shared, Test smoketest, Test verify probe. mergeStateStatus CLEAN.

Merge: `gh pr merge 649 --merge` (owner approval for this plan, relayed by the run lead) at 2026-12-23T00:11:20Z;
develop merge commit 4f8073ed4a4c61dfdda42b09c8e64ea8e47692cf. Post-merge develop runs on 4f8073ed: CI - Backend
51205470988 success, CI - GameServer .NET 51205470993 success, SGL identity 51205470975 success, Shared.GameLogic
release reminder 51205471117 success, Publish images 51205470901 success, CD - Build & Deploy 51205471038 in progress
at report time.

## Release follow-up
- READY_TO_TAG: Shared.GameLogic sgl-v0.12.0 at develop 4f8073ed (re-checked free after merge: `git ls-remote --tags
  origin sgl-v0.12*` empty; newest tag sgl-v0.11.0). The parent creates the tag; the client pin-bump follows.

## Cost
- Sessions: integrator (this session) plus the task leads and verify sessions recorded in the plan
- Models: claude-opus-5-5 (integrator, QA, review), claude-sonnet-5-5 (implementation)
- Tokens: not recorded

VERDICT: PASS
