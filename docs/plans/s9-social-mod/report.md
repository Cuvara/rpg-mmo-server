BLOCKED: https://github.com/Cuvara/rpg-mmo-server/pull/649 conflicts with develop (backend/deploy/CHANGELOG.md), so GitHub ran no CI on 2fe25184; integration QA PASS and gate READY at 39a68b44

# Run report - s9-social-mod / server (integration)

Candidate SHA: 39a68b442b7e57ef105b24a38683440f015fddc4   (`git rev-parse HEAD` in the QA tree: 39a68b442b7e57ef105b24a38683440f015fddc4 - equal)
QA agent: claude (claude-opus-5-5; codex disabled by owner, same-family review)   Implementers: server tasks on claude-sonnet-5-5 (codex disabled by owner)
Tree: ${RPG_FACTORY_WORKSPACE}/int-s9-social-mod-server (integration checkout, branch feat/social/s9-social-mod)

Delta since the previous integration QA PASS at 451dcb7d: `backend/deploy/tenant/tenant-secret-entrypoint.sh` (+16, forwards the four optional matchmaking flags in the tenant nakama wrapper), `backend/deploy/CHANGELOG.md` (+1 Fixed entry), `docs/plans/s9-social-mod/report.md` (run report). No Go, C# or Shared.GameLogic file changed, so the acceptance evidence below carries over from 451dcb7d, re-confirmed by a fresh full run of the server checks at 39a68b44.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| adr-social | ADR section with Status, Context, Decision 1-6, Consequences, Alternatives rejected, Follow-ups | PASS | backend/docs/ARCHITECTURE-DECISIONS.md:5859 `## ADR-37` (the social ADR is ADR-37 per run-lead notes; ADR-36 belongs to s9-extensibility). Decisions at :5924, :5957, :6027, :6147, :6208, :6323; Consequences, Alternatives rejected and Follow-ups present. Status reads "Accepted" (not "proposed") because the owner approved it on 2026-12-22 (:5861, :6497) - expected after the gate |
| adr-social | Each decision names the Nakama API (nakama-common version from go.sum) and owning module | PASS | ADR-37 header names `github.com/heroiclabs/nakama-common@v1.47.0`; "Owning module(s)" bullet in every decision (ADR lines +92, +167, +282, +348, +459, +485 from :5859) |
| adr-social | No wire.proto / protocol_version change, justified for matchmaking | PASS | ADR-37 "No `wire.proto` change and no `protocol_version` change" paragraph (:6298 region) with numbered justification; branch diff does not touch shared/proto |
| adr-social | Owner approval named as the human gate | PASS | "Approval gate" paragraph (:6496-6497), gate satisfied 2026-12-22 |
| chat-sgl | ChatHooks.Filter default behaviour covered by tests | PASS | GameServer.Tests/Chat/ChatHooksTests.cs, ChatFilterTests.cs; filter run `FullyQualifiedName~GameServer.Tests.Chat|~Contract|~StubProofGate|~SglIdentityFreshness`: Passed 85, Skipped 2, Failed 0 |
| chat-sgl | StubProofGateTests and full dotnet-test green; GoldenVectors unchanged | PASS (flaky noted) | StubProofGate in the filter run above (0 failed). Full run 4110 total / 3922 passed / 2 failed / 186 skipped; the 2 failures are KCP/socket timing tests outside the branch diff, 3/3 isolated reruns 12/12 PASS (see Edge cases). `git diff origin/develop...HEAD` lists no GoldenVectors file |
| chat-sgl | check-metas green; CHANGELOG Unreleased entry; package.json not bumped | PASS | check-metas PASS; Shared.GameLogic/CHANGELOG.md `## [Unreleased]` entry; package.json `"version": "0.11.0"` and not in the diff |
| chat-sgl | READY_TO_TAG candidate named, client pin-bump follow-up | PASS | CHANGELOG targets 0.12.0 ("sgl-v0.11.0 is taken"); `git ls-remote --tags origin` shows sgl-v0.11.0 as newest, sgl-v0.12.0 free. Candidate sgl-v0.12.0; client pin-bump is a follow-up |
| mod-nakama | Admin RPC caller refusal, ban expiry, banned at gateway_token, audit, report rate limit, cross-game | PASS | moderation: TestEveryServerRPCRefusesClientSession, TestBanExpiry, TestActionAuditAndEvent, TestReportPlayerRateLimit, TestCrossGameIsolation(+ThroughRPCs); auth: TestGatewayTokenBan* |
| mod-nakama | go vet / go test -race green | PASS | nakama go-vet PASS; `go test ./... -race -count=1`: exit 0, 2509 tests passed |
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
| mod-gateway | go vet / go test -race green for gateway | PASS (FAIL_AT_BASE noted) | gateway go-vet, go-build PASS. `go test ./... -race -count=1`: only failure transfer TestCoordinatedAssignmentSamePlayer/redis (plan known_failing); a second uncached run passed all 1167 |
| mm-gateway | Matched users same address, non-member refused, expired refused, party flow unchanged | PASS | transfer: TestTwoMatchedUsersGetTheSameInstanceFromOneAllocation, TestMatchEntryRefusals, TestAPassedDeadlineIsRefusedBeforeAnyClaim, TestPartyFlowThroughNakamaIsUnchanged |
| mm-gateway | go vet / go test -race green for gateway | PASS (FAIL_AT_BASE noted) | as mod-gateway |
| it-moderation | integration test passes locally | PASS | `go test -tags integration -race -count=1 -run 'Moderation|Matchmaking'`: TestModeration_BannedUserRefusedAtAuth PASS, TestModeration_BanKicksLiveGatewaySocketAndGameServerSession PASS |
| it-moderation | No existing test changed | PASS | integration_test diff: CHANGELOG.md plus 2 new files only |
| it-matchmaking | integration test passes locally | PASS | TestMatchmaking_MembersShareDungeonAndRefusals PASS |
| it-matchmaking | No existing test changed | PASS | as it-moderation |
| sgl-version-sync | origin/develop merged (no rebase) | PASS | HEAD 451dcb7d is a merge of origin/develop 20e0f824; merge-base with origin/develop = 20e0f824 |
| sgl-version-sync | SglIdentityFreshnessTests and Contract tests green | PASS | filter run above: 85 passed, 0 failed |
| sgl-version-sync | CHANGELOG names next free version; no hand-merged generated file | PASS | CHANGELOG targets 0.12.0, free on origin; SglIdentity.cs regenerated (freshness test green) |
| sgl-version-sync | READY_TO_TAG candidate | PASS | sgl-v0.12.0 (after merge on green CI; parent tags) |

| nakama-deploy-knobs | (CI fix) tenant entrypoint forwards the knobs like docker-compose.yml | PASS | tenant-secret-entrypoint.sh:44-59; `secrets_test.sh` case 32 "Nakama and Redis runtime startup flags match shared Compose (with drift controls)": FAIL at 451dcb7d, PASS at 39a68b44 |

## Checks
`run-checks.py --repo server --tier all --approve integration-e2e` at 39a68b4 (evidence run server-20261223T053549-25872-abc82003):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gateway/go-vet | PASS | exit 0 |
| fast | server.gateway/go-test | PASS | passed=1167, failed=0, skipped=1 |
| fast | server.gateway/go-build | PASS | exit 0 |
| fast | server.nakama/go-vet | PASS | exit 0 |
| fast | server.nakama/go-test | PASS | passed=2509, failed=0 |
| fast | server.nakama/go-build | PASS | exit 0 |
| fast | server.shared-gamelogic/check-metas | PASS | exit 0 |
| fast | server.shared-gamelogic/sgl-determinism | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-test | PASS | total=4110, passed=3924, failed=0, skipped=186 |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | exit 0 |
| fast | server.bench/dotnet-build, dotnet-test | PASS | shared output with gameserver-dotnet |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| extended | server.integration-test/integration-e2e | PASS | passed=105, failed=0 |
| fast | server.deploy-k8s/validate-manifests (yaml parses) | PASS | exit 0 |
| fast | server.deploy-k8s/autoscaler-rule-offline, shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose/shell-syntax, compose-config | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| external/extended | nakama-plugin-image, golden-regen, client-sgl-pin, aot-publish, ci-dotnet, ci-integration, validate-k8s-app, deploy-passthrough-tests, server-dry-run, k8s-verify, cd-deploy, compose-passthrough-tests, flow-check, publish-images | HUMAN_REQUIRED | external or not approved; ci-dotnet, ci-integration and AOT publish run on the PR |
Summary: PASS 21 (counting the shared bench rows once each), FAIL 0, BLOCKED 0.

Deploy offline shell tests (CI job "Test deploy shell scripts offline" and "Test deploy contracts offline"), run locally on Windows Git Bash; base = `git archive 451dcb7d backend/deploy` extracted to a state directory:
| Script | 39a68b44 | 451dcb7d (base) | Note |
|---|---|---|---|
| backend/deploy/tests/tenant/secrets_test.sh | 50 cases, 14 PASS, 36 FAIL | 50 cases, 13 PASS, 37 FAIL | the only difference is case 32 (FAIL at base, PASS now). The other 36 fail identically at base: POSIX mode/owner checks ("Tenant secrets identity must have no group or other permissions") cannot hold on NTFS under Git Bash. CI (ubuntu) is the gate |
| backend/deploy/tests/tenant/tenant_test.sh | timed out at 900 s after case 164, same at base | timed out at 900 s after case 164 | per-case results identical except case 32 of the nested secrets suite; case 160 (nested secrets_test.sh) FAIL on both for the Windows reason above |
| backend/deploy/tests/stack_advertise_test.sh | passed 8, failed 0 | - | |
| backend/deploy/k8s/verify/tests/secret_check_test.sh | passed 269, failed 0 | - | |

## Regressions
- Full gateway (1167), nakama (2509), gameserver-dotnet (4110 discovered / 3924 passed / 0 failed) and integration_test (105) suites ran at 39a68b44; 0 failures. Deploy shell suites: no new failure against base (diffed per case).

Failing at base: none failed in this run. secrets_test.sh / tenant_test.sh local failures other than case 32 are environment failures (Windows file modes), identical at base 451dcb7d.
Fixed: server.gateway/go-test known_failing TestCoordinatedAssignmentSamePlayer/redis passed in this run (likely load dependent, not a code fix); secrets_test.sh case 32 (the CI red on PR #649) fixed by 50bbc987.

## Edge and failure cases
- Matchmaking flag forwarding: each flag is appended only when its variable is non-empty (`${VAR:-}` guards), matching docker-compose.yml; the drift control in case 32 checks both lists.
- Comma-containing MATCHMAKING_CONTENT through `--runtime.env` is marked UNVERIFIED on a running Nakama in the script itself (follow-up with the section 9 runtime checks).
- Go test cache: the Go suites were cached for unchanged modules; the delta touches no Go file, and uncached `-race -count=1` runs passed at 451dcb7d.

## NOT_RUN
- tenant_test.sh beyond case 164 - `bash backend/deploy/tests/tenant/tenant_test.sh` - local 900 s timeout on Windows, same at base; CI runs it in full
- nakama-plugin-image - `cd backend/deploy && make plugin` - external Docker build
- aot-publish - not approved locally; the PR's Publish AOT job covers it
- Section 9 Nakama runtime behaviours on a running Nakama - external, run-lead follow-up

## Findings
- origin/develop has moved to d1ec1ee4 (PR #648 s9-dx-sdk, PR #650 s9-vm-measure). `git merge-tree HEAD origin/develop` reports one conflict: backend/deploy/CHANGELOG.md. Not merged here per the run-lead note; the PR will need a develop merge before it can merge.
- Carried follow-ups: GATEWAY_MODERATION_* knobs in no deploy manifest; ADR-37 decision 4 says guild_join while API.md and Go use guild_invite/guild_accept.

## Gate
Command: `factory-pipeline.py gate <plan>/s9-social-mod.plan.json`   Result: READY (READY_FOR_PR, exit 0) at 39a68b44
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
  `backend/deploy/tests/tenant/secrets_test.sh` case 32 "Nakama and Redis runtime startup flags match shared
  Compose (with drift controls)" failed, because docker-compose.yml gained four optional matchmaking flags
  (nakama-deploy-knobs) that the tenant nakama wrapper did not forward.
- Fix: 50bbc987 `fix(deploy): forward matchmaking flags in tenant nakama entrypoint`, merged into the topic as
  39a68b44; re-reviewed and re-QAed in the nakama-deploy-knobs task, then integration QA PASS at 39a68b44 above.
- Round 2 (head 2fe25184): no CI started, the PR conflicts with develop; see CI below.

## CI
Command: `gh pr checks 649 --watch`
Result: `no checks reported on the 'feat/social/s9-social-mod' branch`. After the push of 2fe25184 the PR reads
`mergeable: CONFLICTING`, `mergeStateStatus: DIRTY`, and `gh run list --branch feat/social/s9-social-mod` shows no
run for 2fe25184 (the newest runs are for 09262498). GitHub does not start `pull_request` workflows while the PR
cannot produce a test merge commit.

Final state: not run - merge conflict with origin/develop d1ec1ee4 in backend/deploy/CHANGELOG.md (develop gained
PR #648 s9-dx-sdk and PR #650 s9-vm-measure). Next step for the run lead: merge origin/develop into the topic
(union of the two CHANGELOG entries, no rebase), then rerun integration QA on the merged tree and push.

## Release follow-up
- READY_TO_TAG candidate after merge: Shared.GameLogic sgl-v0.12.0 (origin tags end at sgl-v0.11.0; develop
  package.json is 0.11.0; re-check free at merge). The parent creates the tag; the client pin-bump follows.
- Merge blocker to resolve first: origin/develop is at d1ec1ee4 and conflicts with the topic in
  backend/deploy/CHANGELOG.md (git merge-tree). Reported to the run lead; not merged in this session.

## Cost
- Sessions: integrator (this session) plus the task leads and verify sessions recorded in the plan
- Models: claude-opus-5-5 (integrator, QA, review), claude-sonnet-5-5 (implementation)
- Tokens: not recorded

VERDICT: BLOCKED
