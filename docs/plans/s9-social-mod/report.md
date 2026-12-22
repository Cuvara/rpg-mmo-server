PASS: PR <pending>, CI <pending>

# Run report - s9-social-mod / server (integration)

Candidate SHA: 451dcb7d54918c27a3acb2056997e1adc656ea0a   (`git rev-parse HEAD` in the QA tree: 451dcb7d54918c27a3acb2056997e1adc656ea0a - equal)
QA agent: claude (claude-opus-5-5)   Implementers: claude-sonnet-5-5 per task (codex disabled by owner; same-family review, noted per task by the gate)
Tree: C:/Workspaces/UnityIndie/int-s9-social-mod-server (branch feat/social/s9-social-mod)

## Acceptance criteria
Integration QA for integration:server is recorded PASS at 451dcb7d (verdict current at HEAD, not rerun in this
session per the run-lead note). Every server task (adr-social, chat-sgl, mod-nakama, chat-nakama, friends-nakama,
guild-nakama, mm-nakama, nakama-wireup, nakama-deploy-knobs, mod-gateway, mm-gateway, it-moderation,
it-matchmaking, sgl-version-sync) shows review PASS and QA PASS at 451dcb7d in `factory-pipeline.py status`.

## Checks
Fresh fast tier run in this session on the integration checkout at 451dcb7d (`run-checks.py --repo server
--repo-path C:/Workspaces/UnityIndie/int-s9-social-mod-server --paths <all server task paths>`), rerun because
the shared evidence store had been overwritten by another plan. Summary: PASS 20, HUMAN_REQUIRED 15, FAIL 0.

| Tier | Module | Check | State | Evidence / reason | Time |
|---|---|---|---|---|---|
| fast | server.gateway | go-vet | **PASS** | exit 0 | 7.6 |
| fast | server.gateway | go-test | **PASS** | passed=1167, failed=0, skipped=1, discovered=1168 | 7.9 |
| fast | server.gateway | go-build | **PASS** | exit 0 | 4.7 |
| fast | server.nakama | go-vet | **PASS** | exit 0 | 7.1 |
| fast | server.nakama | go-test | **PASS** | passed=2509, failed=0, skipped=0, discovered=2509 | 3.8 |
| fast | server.nakama | go-build | **PASS** | exit 0 | 3.4 |
| external | server.nakama | nakama-plugin-image | **HUMAN_REQUIRED** | external: cd backend/deploy && make plugin (Docker build of the .so plugin against the Nakama image) | - |
| fast | server.shared-gamelogic | check-metas | **PASS** | exit 0 | 0.2 |
| fast | server.shared-gamelogic | sgl-determinism | **PASS** | exit 0 | 0.4 |
| extended | server.shared-gamelogic | golden-regen | **HUMAN_REQUIRED** | extended check - ask the user (trigger: Intended behaviour change in movement/combat/validation/aoi/snapshot logic), then rerun with --approve golden-regen | - |
| external | server.shared-gamelogic | client-sgl-pin | **HUMAN_REQUIRED** | external: Client CI sgl-pin-check.yml / 02-package-pins.yml after the lead tags sgl-vX.Y.Z | - |
| fast | server.gameserver-dotnet | dotnet-build | **PASS** | exit 0 | 11.6 |
| fast | server.gameserver-dotnet | dotnet-test | **PASS** | total=4110, passed=3924, failed=0, skipped=186, discovered=4110 | 505.3 |
| fast | server.gameserver-dotnet | verify-test-counters | **PASS** | exit 0 | 0.4 |
| extended | server.gameserver-dotnet | aot-publish | **HUMAN_REQUIRED** | extended check - ask the user (trigger: New component types, serialization, reflection-adjacent code, or csproj changes), then rerun with --approve aot-publish | - |
| external | server.gameserver-dotnet | ci-dotnet | **HUMAN_REQUIRED** | external: CI ci-dotnet.yml (every PR to main/master/develop/staging): build, test, counters, AOT publish + native TestDotnetInterop | - |
| fast | server.bench | dotnet-build | **PASS** | exit 0; same command already ran for server.gameserver-dotnet/dotnet-build; output shared | 0.0 |
| fast | server.bench | dotnet-test | **PASS** | total=4110, passed=3924, failed=0, skipped=186, discovered=4110; same command already ran for server.gameserver-dotnet/dotnet-test; output shared | 0.0 |
| fast | server.integration-test | go-vet-integration | **PASS** | exit 0 | 1.4 |
| extended | server.integration-test | integration-e2e | **HUMAN_REQUIRED** | extended check - ask the user (trigger: Any change to a wire type, handshake, JoinToken, redirect, or registry contract - or on request), then rerun with --approve integration-e2e | - |
| external | server.integration-test | ci-integration | **HUMAN_REQUIRED** | external: CI ci.yml job 'Integration tests / backend/integration_test' (runs on every PR to main/master/develop/staging - fact ci-integration-on-pull-request) | - |
| fast | server.deploy-k8s | validate-manifests | **PASS** | exit 0 | 7.9 |
| fast | server.deploy-k8s | autoscaler-rule-offline | **PASS** | exit 0 | 1.8 |
| fast | server.deploy-k8s | shell-syntax | **PASS** | exit 0 | 1.3 |
| extended | server.deploy-k8s | validate-k8s-app | **HUMAN_REQUIRED** | extended check - ask the user (trigger: k8s/app/*.yaml changed), then rerun with --approve validate-k8s-app | - |
| extended | server.deploy-k8s | deploy-passthrough-tests | **HUMAN_REQUIRED** | extended check - ask the user (trigger: env: blocks in fleet manifests changed), then rerun with --approve deploy-passthrough-tests | - |
| external | server.deploy-k8s | server-dry-run | **HUMAN_REQUIRED** | external: kubectl apply --dry-run=server -f <file> (human gate shared-infra) | - |
| external | server.deploy-k8s | k8s-verify | **HUMAN_REQUIRED** | external: backend/deploy/k8s/verify/verify.sh --target dev-agones|k8s-dev|k8s-stg (human gate shared-infra) | - |
| external | server.deploy-k8s | cd-deploy | **HUMAN_REQUIRED** | external: cd.yml deploy + post-deploy-smoke (a merge to develop deploys to dev) | - |
| fast | server.deploy-compose | shell-syntax | **PASS** | exit 0 | 0.2 |
| fast | server.deploy-compose | compose-config | **PASS** | exit 0 | 2.0 |
| extended | server.deploy-compose | compose-passthrough-tests | **HUMAN_REQUIRED** | extended check - ask the user (trigger: gameserver service environment edits), then rerun with --approve compose-passthrough-tests | - |
| external | server.deploy-compose | flow-check | **HUMAN_REQUIRED** | external: cd backend/deploy && make flow-up && make flow-check (human gate local-stack) | - |
| external | server.deploy-compose | publish-images | **HUMAN_REQUIRED** | external: publish-images.yml (push to develop / core-baseline-* tags) | - |
| fast | runner | canonical-checkout-guard | **PASS** | canonical checkout C:\Workspaces\UnityIndie\rpg-mmo-server unchanged | - |

## Regressions
- Full suites ran for every touched module: gateway go-test 1167 passed / 0 failed / 1 skipped; nakama go-test
  2509 passed / 0 failed; gameserver-dotnet dotnet-test 4110 discovered, 3924 passed, 0 failed, 186 skipped.

Failing at base: none failed in this run
Fixed: server.gateway/go-test (plan known_failing: transfer TestCoordinatedAssignmentSamePlayer/redis miniredis timeout) passed in this run (1167/0); likely machine-load dependent, not a code fix

## Edge and failure cases
- Covered by the per-task QA verdicts recorded at 451dcb7d (not repeated here).

## NOT_RUN
- Extended and external checks listed HUMAN_REQUIRED in the table above (Docker plugin image, golden-regen,
  client sgl pin, AOT publish, integration-e2e, k8s/compose passthrough, cluster dry-run/verify, CD, publish-images).
  CI covers ci-dotnet, ci-integration and the AOT publish on the PR.

## Findings
- none blocking. Follow-ups carried from task leads: ADR-37 decision 4 says guild_join while API.md and Go use
  guild_invite/guild_accept; IChatService.ChannelLeft carries no reason (Netcode); KCP loopback timing tests flake
  under machine load; gateway transfer miniredis test flaky locally.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s9-social-mod.plan.json`   Result: READY (READY_FOR_PR, exit 0)
- Blockers: none
- Open notes: netcode ci-unity/ci-samples/ci HUMAN_REQUIRED, release-ready STALE; server extended/external checks
  as in the table; uitoolkit ci-unity/ci HUMAN_REQUIRED, release-ready STALE; every task SAME_MODEL review (codex disabled by owner)
- Commands the gate printed: `git push -u origin feat/social/s9-social-mod`; `gh pr create --base develop --head feat/social/s9-social-mod --title 'S9 epic F: chat, friends and guilds, matchmaking, moderation on Nakama'`; `gh pr checks <pr> --watch`

## PR
- URL: <pending>
- Title: S9 epic F: chat, friends and guilds, matchmaking, moderation on Nakama
- Base: develop   Head: feat/social/s9-social-mod

## CI
Command: `gh pr checks <pr> --watch`
Final state: <pending>

## Release follow-up
- READY_TO_TAG candidate after merge: Shared.GameLogic sgl-v0.12.0 (re-check free at merge). The parent creates the tag; the client pin-bump follows.

## Cost
- Sessions: integrator (this session) plus the task leads and verify sessions recorded in the plan
- Models: claude-opus-5-5 (integrator, QA, review), claude-sonnet-5-5 (implementation)
- Tokens: not recorded

VERDICT: PASS
