# Owner demo page: 2026-12-25

**MVP verdict: DONE**

DONE against mvp_definition at the pinned refs: feature-complete and verified by code, CI and git records. It is not a production-readiness or launch-readiness claim; the caveats below are the open evidence.

Counts: 160 of 211 rows VERIFIED, 29 PARTIAL, 20 OWNER_GATE, 2 MISSING. Every required row of the MVP definition is VERIFIED.

This page is rendered from `inventory.json` (schema `cuvara.demo-summary/1`), which is computed from `inventory/game.json` and `inventory/platform.json`. Detail per row: [game inventory](inventory/game.md), [platform inventory](inventory/platform.md), [game JSON](inventory/game.json), [platform JSON](inventory/platform.json), [summary JSON](inventory.json).

## Why the verdict is DONE

Rule: Verdict is DONE when every required row of every capability below is VERIFIED. VERIFIED means code at the pinned ref plus a green CI run on an identical git tree, or a measurement or drill record in git. It is not a statement about production.

Reasons that support DONE:

- Every row of the nine MVP capabilities in mvp_definition is VERIFIED (code merged at the pinned ref plus a green CI run, or a record in git). Rows: 35 rows, listed in the demo section below.
- The dungeon capability holds for the defined slice: instancing, party join, hold window and the origin-position return pass in CI, including the e2e test TestDungeonReturn_OriginRestoredThroughInstance. Rows: `server-gs-dungeon-instancing`.
- The only MISSING row on the gameplay path, encounter-level dungeon checkpoints, is deferred by ADR-26 and is not part of the MVP definition. Rows: `server-gs-dungeon-encounter-checkpoints`.
- No OWNER_GATE row sits on a required row. The remaining owner gates are release, publishing, commercial-launch or CI-capacity steps. Rows: `client-platform-release-builds`, `dots-support-openupm`, `hp-repo-connection`, `hp-sdk-editor`, `hub-billing-live-paddle`, `hub-legal-draft`, `hub-repo-installation-proof`, `hub-signup-reset`, `netcode-openupm`, `ops-ci-runners`, `s11-evals-live`, `s11-evals-skill`, `s11-llms-txt`, `s11-publication-api-url`, `s11-publication-mcp-npm`, `s11-publication-plugin`, `s11-secret-scanning`, `server-gate-g5-unity-churn`, `uitoolkit-figma-real-import`, `uitoolkit-openupm-support`.

Caveats (open evidence; they do not change the verdict, they limit what it claims):

- Stability is not proven: the 168 h burn-in FAILS rule R2 (5 unplanned in-scope events), so the manual stack has not passed a seven-day burn-in. Rows: `server-burn-in`.
- The per-server player ceiling is UNKNOWN by design and the readiness gates are provisional (G4 device frame time, G5 Unity churn, G6 WAN and Unity login path not measured). Rows: `server-capacity-ceiling`, `server-readiness-gates`, `server-gate-g5-unity-churn`, `server-gate-g6-nakama-login`.
- No release build of the client has ever succeeded; only development and cloud-test builds are recorded, and the baked cloud-test CI build has not run. WebGL and Linux have no build record. Rows: `client-platform-release-builds`, `client-cloud-test-build`, `client-webgl-linux-builds`.
- No release or rollback drill on a hosted tenant is recorded, no live first release with the backup fix is recorded, and the builder never published to a registry live. Platform rows are VERIFIED as code plus CI, not as a live deployment. Rows: `server-deploy-tenant-release-rollback`, `hp-first-release-backup`, `hp-builder`, `hp-metrics`.
- k3s and Agones have no recorded run on a real cluster; this is post-MVP by decision. Rows: `server-deploy-k3s-agones`.

This verdict is not a production-readiness or launch-readiness claim. Platform VERIFIED rows are code plus CI, not a live deployment.

### The nine MVP capabilities

| Capability | Required rows | All VERIFIED |
| --- | --- | --- |
| login | 4 | yes |
| enter_world | 6 | yes |
| move | 3 | yes |
| combat | 5 | yes |
| persistence | 3 | yes |
| dungeon | 1 | yes |
| deployable | 4 | yes |
| observable | 2 | yes |
| platform_can_host | 7 | yes |

## Counts per state

| Inventory | VERIFIED | PARTIAL | OWNER_GATE | MISSING | Total |
| --- | --- | --- | --- | --- | --- |
| Game (client, netcode, server) | 111 | 19 | 6 | 2 | 138 |
| Platform (StudioHub, hosting-platform, S11 plugin, ops) | 49 | 10 | 14 | 0 | 73 |
| **Total** | 160 | 29 | 20 | 2 | 211 |

Platform rows per section:

| Section | VERIFIED | PARTIAL | OWNER_GATE | MISSING | Total |
| --- | --- | --- | --- | --- | --- |
| StudioHub | 20 | 0 | 4 | 0 | 24 |
| hosting-platform | 19 | 7 | 2 | 0 | 28 |
| s11-plugin | 10 | 2 | 7 | 0 | 19 |
| ops | 0 | 1 | 1 | 0 | 2 |

State meanings: 
- VERIFIED: Code merged at the ref and a green CI run on a ref whose git tree contains it, or a measurement or drill record in git; PR and merge commit are named in evidence.
- PARTIAL: Part of the feature is proven; the gap field says what is missing.
- OWNER_GATE: The next step needs an owner action; the owner_action field names it. Evidence of what exists is still listed.
- MISSING: Not present at the ref.

## Top blockers

Ranking is an editorial judgement; row states and texts are copied from the inventories.

| Rank | Row | State | Impact |
| --- | --- | --- | --- |
| 1 | game `client-platform-release-builds` | OWNER_GATE | Distribution: no signed release client exists to hand to players. |
| 2 | game `server-burn-in` | PARTIAL | Stability evidence: the seven-day window failed rule R2. |
| 3 | game `server-deploy-tenant-release-rollback` | PARTIAL | Hosting proof: no release or rollback drill on a hosted tenant. |
| 4 | game `server-capacity-ceiling` | PARTIAL | Capacity: players per game server is unknown, so a launch cannot be sized. |
| 5 | platform `hp-builder` | PARTIAL | Hosting proof: the customer build path never published to a registry live. |
| 6 | game `server-gs-dungeon-encounter-checkpoints` | MISSING | Dungeon depth: encounter progress is lost on disconnect past the hold or on instance crash. |
| 7 | game `server-readiness-gates` | PARTIAL | Launch gates: G4, G5 and G6 lack the readings they name. |
| 8 | platform `ops-ci-runners` | OWNER_GATE | CI capacity: billing and a disabled runner block jobs on GitHub-hosted runners. |
| 9 | game `client-cloud-test-build` | PARTIAL | Playable build: the baked cloud-test CI build has not run against the shared stack. |
| 10 | platform `hp-metrics` | PARTIAL | Observability on the platform: the metrics API leg is NOT_RUN against a live tenant. |
| 11 | game `client-webgl-linux-builds` | MISSING | Platform reach: no WebGL or Linux build record; WebGL cannot join a KCP/UDP-only server. |
| 12 | platform `hub-billing-live-paddle` | OWNER_GATE | Commercial launch: no live payment path. |

Reasons:

1. `client-platform-release-builds`: No release build has ever succeeded: the Windows release run failed at the environment gate and the signed Android AAB is not buildable on the current Linux GameCI lane (no keystore input).
2. `server-burn-in`: The seven-day claim is not proven: the full 168 h window FAILS rule R2 (zero unplanned restarts) with 5 unplanned in-scope events, so the manual stack has not passed a seven-day burn-in.
3. `server-deploy-tenant-release-rollback`: No release or rollback drill on a tenant is committed in this repository; the hosted release path rests on the 2026-12-10 manual-stack drill and on a record that this inventory could not find.
4. `server-capacity-ceiling`: The player ceiling per game server is still UNKNOWN by design: the brackets bound a container shape on synthetic load, not the server code, and no combat-heavy or real-client mix has been measured.
5. `hp-builder`: Publish to a registry was never run live (the BUILDER_TEST_REGISTRY case is NOT_RUN in the s13 report and no registry is configured on the build host); the scanner image is not on the build host; the Python builder suite `server/builder/test/run.sh` is not run by any workflow; builds still run on one shared build host.
6. `server-gs-dungeon-encounter-checkpoints`: A dungeon encounter has no checkpoint: a player who disconnects past the reconnect hold or a crashed dungeon instance loses encounter progress.
7. `server-readiness-gates`: Gates are provisional. G4 has no device frame-time reading for connected gameplay; G5 for the Unity client is NOT DECIDED; G2 covers 25 and 50 players only; G6 still lacks a WAN path, a many-address limiter run and the Unity login path.
8. `ops-ci-runners`: One runner serves hosting-platform; jobs on GitHub-hosted runners are blocked by billing; runs serialize on the single runner.
9. `client-cloud-test-build`: Both recorded builds used toolkit v7.1.2 and are unbaked: they reach a stack only through runtime flags.
10. `hp-metrics`: The host read is proven live, but `getStackMetrics` over the control plane HTTP API against a live tenant is NOT_RUN (the record says "API leg NOT_RUN").
11. `client-webgl-linux-builds`: No WebGL or Linux build record. WebGL cannot join a game server at all because gameplay is KCP/UDP only (ADR-32).
12. `hub-billing-live-paddle`: No live Paddle configuration and no live payment run is named anywhere; provider price ids are unset placeholders.

## Owner action list, in priority order

Engineering follow-ups on PARTIAL and MISSING rows have no owner action in the inventories; they are in the blockers above.

1. **OA01 Release path for client builds** (game). Owner decides the release path: dispatch 11-build-release.yml from main or a release-* branch (or widen the production environment branch policy), name a self-hosted build-engine=local runner through RUNNER_LABELS, configure a custom Android keystore on it, and provide ANDROID_KEYSTORE_PASS and ANDROID_KEY_PASS. Unblocks: `client-platform-release-builds`. Unblocks the first signed release build; WebGL and Linux builds are a separate missing row.
2. **OA02 GitHub Actions billing or spending limit** (platform). Fix the payment or raise the limit so jobs on GitHub-hosted runners start. Unblocks: `ops-ci-runners`, `hp-sdk-editor`. Also needed by the editor-tests job of hp-sdk-editor together with G11.
3. **OA03 Self-hosted runner vm-2** (platform). Check why runner vm-2 is disabled (memory guard), then enable it. Unblocks: `ops-ci-runners`.
4. **OA04 Owner-workstation window for the G5 rendered-client churn run** (game). Grant an owner-workstation window with an elevated shell for the temporary per-client firewall rules and approve the temporary UDP rule on the VM security group (section 11 human gates 1-5), after R1-R3 are merged. Unblocks: `server-gate-g5-unity-churn`.
5. **OA05 Production SMTP relay and sender domain** (platform). Provide the relay account and verified sender domain; set STUDIO_EMAIL_TRANSPORT=smtp and STUDIO_SMTP_*. Unblocks: `hub-signup-reset`.
6. **OA06 Live Paddle account, price ids and webhook** (platform). Configure live products and prices, set the price ids and the webhook, run one live payment. Unblocks: `hub-billing-live-paddle`.
7. **OA07 Lawyer review of the legal pages** (platform). Review terms, privacy policy and DPA in English and Vietnamese; accept a final version. Unblocks: `hub-legal-draft`.
8. **OA08 GitHub App OAuth during installation and the hub proof flag** (platform). Turn on Request user authorization (OAuth) during installation; set client id and secret; turn on githubInstallationProof. Unblocks: `hp-repo-connection`, `hub-repo-installation-proof`. One owner step unblocks both rows; deploying the s13 control plane to the test host is part of it.
9. **OA09 Public API base URL (open question Q-4)** (platform). Decide the public control-plane API URL and domain. Unblocks: `s11-publication-api-url`.
10. **OA10 npm publish token for the MCP package** (platform). Create a granular npm token with bypass-2FA for the cuvara-pack organization, store it as NPM_TOKEN in hosting-platform, re-run mcp-publish. Unblocks: `s11-publication-mcp-npm`.
11. **OA11 Public plugin repository (O-7) and marketplace listing** (platform). Create the public plugin repository and list the marketplace in the Claude Code and Codex directories. Unblocks: `s11-publication-plugin`.
12. **OA12 Unity license secrets for hosting-platform** (platform). Set UNITY_LICENSE, UNITY_EMAIL, UNITY_PASSWORD so the editor-tests job can run (after G04). Unblocks: `hp-sdk-editor`. Needs G04 first so the job can start.
13. **OA13 StudioHub secrets APP_ID and APP_PRIVATE_KEY** (platform). Add both as repository secrets of Cuvara/StudioHub so the llms.txt drift check runs. Unblocks: `s11-llms-txt`.
14. **OA14 Agent eval secrets, scratch tenant and model-call budget (Q-11)** (platform). Set the CUVARA_EVAL_* secrets, provision a scratch tenant, approve the model-call budget. Unblocks: `s11-evals-live`, `s11-evals-skill`.
15. **OA15 GitHub secret-scanning pattern cuvara_agt_** (platform). Register the agent token prefix as a secret scanning pattern. Unblocks: `s11-secret-scanning`.
16. **OA16 OpenUPM submission of com.cuvara.netcode, com.cuvara.dots and com.cuvara.uitoolkit** (game). Submit com.cuvara.netcode, com.cuvara.dots and com.cuvara.uitoolkit to OpenUPM (human gate openupm-submission, steps in Documentation~/OPENUPM.md of each package). Unblocks: `netcode-openupm`, `dots-support-openupm`, `uitoolkit-openupm-support`. Three rows, one repeated human gate; the Git URL install route works until it is done.
17. **OA17 Re-run the real Figma import on Unity 6000.6 (parked by the owner)** (game). Owner decides whether to re-run the real Figma import on Unity 6000.6 (needs the owner's Figma connection and a lab project); parked by the owner until a design needs it. Unblocks: `uitoolkit-figma-real-import`.

## What to show in the demo

Every feature below is VERIFIED and required by the MVP definition. The how-to-see text is the check recorded in the inventory row; run it from the named repository. Per-row evidence is in the inventory pages.

### login

Device login to Nakama, gateway JWT auth, enter-world redirect

- `server-gateway-auth-redirect` (game): Gateway: JWT auth and enter-world redirect ({ServerAddr, JoinToken}, not a proxy). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51749732463 --json jobs
- `client-session-flow-login` (game): Device login to Nakama, gateway token, gateway hop, join map (MainSessionFlow). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51751534457 --log, grep <test-run> and test-case result per class
- `client-login-screen` (game): Login screen. How to see: git ls-tree origin/develop for the paths and the screenshot; gh run view 51751534457 --log, test-case results per class
- `netcode-gateway-kcp-session` (game): Gateway hop and KCP/UDP game session (NetworkClient, GatewayClient, GameSessionClient). How to see: git cat-file -e tag:<path> for each named path; gh run view 51739033547 --json jobs

### enter_world

Allocate a game server, join over KCP/UDP with a sealed session, admission and reconnect hold

- `server-gateway-registry-allocator` (game): Gateway: server registry, Agones allocator, single-flight allocation. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51749732463 --json jobs
- `server-gs-kcp-transport` (game): Game server: KCP/UDP-only gameplay transport (ADR-32). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `server-gs-sealed-session` (game): Game server: sealed session (authenticated datagram confidentiality). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `server-gs-admission-reconnect` (game): Game server: admission, capacity refusal, graceful leave, reconnect hold. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `client-world-dots-install` (game): World: DOTS session install, bridge, interpolation and prediction wiring. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51751534457 --log, grep <test-run> and test-case result per class
- `client-dots-views` (game): DOTS view prefabs (local player, remote player, mob, item, projectile) and view library. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51751534457 --log, grep <test-run> and test-case result per class

### move

Server-authoritative movement on the tick loop with AOI delta snapshots, client prediction and reconciliation

- `server-gs-tick-loop` (game): Game server: multi-rate tick loop (60 Hz critical, 15 Hz world). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `server-gs-aoi-snapshots` (game): Game server: AOI and delta snapshots. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `netcode-prediction` (game): Prediction and reconciliation (LocalMovePredictor, ProjectilePredictor, clock steering). How to see: git cat-file -e tag:<path> for each named path; gh run view 51739033547 --json jobs

### combat

Server-authoritative combat, abilities, enemy AI and loot, with client input, HUD and inventory

- `server-gs-core-v3-combat` (game): Game server: movement, combat, abilities, statuses, projectiles, hitbox rewind (core v3). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `server-gs-enemy-ai-loot-content` (game): Game server: enemy AI, spawn, loot, content loading. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `client-combat` (game): Combat: input, cast, aim, predicted projectiles. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51751534457 --log, grep <test-run> and test-case result per class
- `client-hud` (game): HUD (health and state from ECS through UI Toolkit). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51751534457 --log, grep <test-run> and test-case result per class
- `client-inventory-screen` (game): Inventory screen. How to see: git ls-tree origin/develop; gh run view 51751534457 --log, per-class results

### persistence

PostgreSQL player and character state with migrations, plus the server-side economy

- `server-gs-persistence` (game): Game server: PostgreSQL persistence, async save sweep, migrations 001-004. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `server-gs-characters-roster` (game): Characters roster (ADR-31): game-server character state, bag, equipment. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `server-gs-economy-core` (game): Economy core, server side (ADR-34): catalog, saga, outbox, kill rewards. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)

### dungeon

Instanced dungeon per party with hold window and origin-position return (encounter checkpoints are deferred by ADR-26)

- `server-gs-dungeon-instancing` (game): Dungeon instancing (allocate instance, party join, hold window). How to see: git cat-file -e on each path; git merge-base --is-ancestor bb320579 origin/develop (true); gh run view 51749732463 --log then grep TestDungeonReturn; git show origin/develop:CLAUDE.md line 153

### deployable

Compose stack release and rollback, CD image publish, nightly smoke, backup and restore

- `server-deploy-compose-release` (game): Deploy: compose stack, stack script, release and rollback. How to see: git cat-file -e origin/develop:<path> for each named path
- `server-deploy-cd-publish` (game): CD on push to develop and publish images. How to see: gh run view 51749732538 --json jobs; gh run list --workflow publish-images.yml
- `server-deploy-nightly-smoke` (game): Nightly remote smoke. How to see: gh run list --workflow nightly-remote-smoke.yml
- `server-backups-restore` (game): Backups and restore (offsite backup, restore drill, DR drill). How to see: gh run list --workflow restore-drill.yml; git ls-tree for the drill records

### observable

Server metrics and /status, Prometheus rules, alerting and dashboards

- `server-gs-metrics-status` (game): Metrics and /status (tick, rates, SGL id, GC). How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51691741877 --log (Total tests line); git log 031079fc..origin/develop -- backend/gameserver-dotnet (empty)
- `server-monitoring-alerts` (game): Monitoring: Prometheus rules, Alertmanager to chat, Grafana dashboards, log shipping. How to see: git cat-file -e origin/develop:<path> for each named path; gh run view 51749732463 --json jobs

### platform_can_host

Hosting platform control plane: contract, hosts, tenants, stack lifecycle, release, rollback, logs

- `hp-contract` (platform): API contract `api/openapi.yaml` 0.26.0 on hosting-platform origin/main (the public package `com.cuvara.hosting` is version 0.1.0 and targets contract 0.20.0), every operation with a scenario test. How to see: see the Where and tests line in the [platform inventory](inventory/platform.md) row; contract check `git show origin/main:api/openapi.yaml | grep -c 'operationId:'`
- `hp-hosts` (platform): Host operations (6): `registerHost`, `listHosts`, `getHost`, `updateHostBudget`, `cordonHost`, `uncordonHost` (scope `operator`). How to see: see the Where and tests line in the [platform inventory](inventory/platform.md) row `hp-hosts`
- `hp-tenants` (platform): Tenants (3): `createTenant`, `listTenants`, `getTenant`. How to see: see the Where and tests line in the [platform inventory](inventory/platform.md) row `hp-tenants`
- `hp-stack-lifecycle` (platform): Stack lifecycle (8 of the 10 stack operations): `createStack`, `getStack`, `listStacks`, `deleteStack`, `startStack`, `stopStack`, `getStackHealth`, `listStackEvents`. How to see: see the Where and tests line in the [platform inventory](inventory/platform.md) row `hp-stack-lifecycle`
- `hp-release-runner` (platform): Release runner (3): `createRelease`, `listReleases`, `getRelease`; phases graceful stop, start, health check, join smoke; automatic rollback; engine-change backup guard. How to see: see the Where and tests line in the [platform inventory](inventory/platform.md) row `hp-release-runner`
- `hp-rollback` (platform): Rollback (1): `rollbackRelease` to the previous succeeded deployment or a named build; refused when an older engine would meet newer game-state migrations. How to see: see the Where and tests line in the [platform inventory](inventory/platform.md) row `hp-rollback`
- `hp-logs` (platform): Tenant logs (1): `getStackLogs`, 1 to 24 hours, line and byte caps, per-principal rate limit. How to see: see the Where and tests line in the [platform inventory](inventory/platform.md) row `hp-logs`

### Hosting platform contract versions

The API contract `api/openapi.yaml` on hosting-platform main is 0.26.0 with 53 operations. The public package `com.cuvara.hosting` is at version 0.1.0 (tag v0.1.0) and targets contract 0.20.0. The SDK staged in hosting-platform at `sdk/com.cuvara.hosting` carries contract 0.26.0.

## Refs read

Game inventory (schema `inventory-game/2`, 138 rows, date 2026-12-25):

- rpg-mmo-server: origin/develop at `1315c6e022c9bc9f9a9b9c5ef6f45187a740f5f7`
- IndieRPGMMOAdventure: origin/develop at `3ea529d90934560fc2be8708582f75d553c3337e`
- Netcode: tag v0.57.1 at `54a076d2e2c365add895b7e0be7286235eedb542`
- UnityDots: tag v0.35.1 (default branch main) at `1f87b692791e3697aab82b02ecc8ba9f8b1bde00`
- UIToolkit: tag v0.14.1 (default branch main) at `5230074d11669159e2d0baa5cc2ba8a68403f11f`

Platform inventory (schema `cuvara.platform-inventory/2`, 73 rows, date 2026-12-25):

- StudioHub: origin/main at `22dfa99`
- hosting-platform: origin/main at `fedf3f8`
- com.cuvara.hosting: origin/main at `7fb8e88`
- com.cuvara.hosting: tag v0.1.0 at `7a47771`

## Limitations

- Counts and verdict are computed from the committed inventory rows only; no deployed system, CI run or repository was re-read for this summary.
- The platform inventory states that no deployed system was read: platform VERIFIED rows are code plus CI, not live deployment.
- Top blocker ranking and owner-action order are editorial judgements; the rows, states and texts are copied from the sources.
- Engineering follow-ups on PARTIAL and MISSING rows carry no owner_action in the sources, so they are in top_blockers and the row gaps, not in owner_actions.
