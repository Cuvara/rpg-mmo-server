# Owner demo page: 2026-12-25

**MVP verdict: DONE**

DONE against mvp_definition at the pinned refs: feature-complete and verified by code, CI and git records. It is not a production-readiness or launch-readiness claim; the caveats below are the open evidence. The mvp_definition was written by plan s21-mvp-final-inventory (task demo-page-final) on 2026-12-25 and is awaiting owner confirmation; the DONE verdict depends on it and must be recomputed if the owner changes the definition.

Counts: 162 of 211 rows VERIFIED, 27 PARTIAL, 20 OWNER_GATE, 2 MISSING. Every required row of the MVP definition is VERIFIED.

**MVP definition status: awaiting owner confirmation.** This MVP definition was written by plan s21-mvp-final-inventory (task demo-page-final) on 2026-12-25. The owner has not confirmed it yet. The DONE verdict depends on this definition: if the owner changes it, the verdict must be recomputed. Definition as written: "The MVP is a playable, server-authoritative vertical slice: login, enter world, move, combat, persistence and an instanced dungeon, deployable and observable, with the hosting platform able to host it."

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
- One live drill on a fresh test tenant is recorded (docs/demo/2026-12-25/drills/2026-12-25-s13-tenant-release-rollback.md): register, connect, build, release and rollback pass, and rows server-deploy-tenant-release-rollback and hp-first-release-backup are VERIFIED. Still open: the builder never published to a registry live (hp-builder) and the metrics API leg is NOT_RUN against a live tenant (hp-metrics). It is one drill on one shared test host, not a production deployment; the other platform rows are VERIFIED as code plus CI, not as a live deployment. Rows: `server-deploy-tenant-release-rollback`, `hp-first-release-backup`, `hp-builder`, `hp-metrics`.
- k3s and Agones have no recorded run on a real cluster; this is post-MVP by decision. Rows: `server-deploy-k3s-agones`.

This verdict is not a production-readiness or launch-readiness claim. Platform VERIFIED rows are code plus CI, not a live deployment, except where a row names the 2026-12-25 drill record.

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

## How to try it

A customer journey in order: sign up, connect a repository, build, deploy, play with the reference client. Each step names what works today, the exact screen or operation, its evidence (inventory row id plus PR, run or record) and its state (the row state in the inventories). Where a step needs an owner action or is not end to end yet, the step says so in plain words.

**Short answer: the journey is not end to end today.** Steps 1 to 4 work in whole or in part, and the 2026-12-25 drill walked register, connect, build, release and rollback through the control plane API on a fresh test tenant. Step 1 stops at production email (OA05). Step 2 lacks the installation ownership proof (OA08). Step 3 never published to a registry live. Step 5 has no hosted-tenant run: the drill did not connect a reference client to the tenant stack, and no signed release build of the client exists (OA01).

| Step | Rows and states | End to end today |
| --- | --- | --- |
| 1 Sign up | `hub-signup-reset` (OWNER_GATE) | No: production email is not set up (OA05) |
| 2 Connect repo | `hp-repo-connection` (OWNER_GATE), `hub-repo-installation-proof` (OWNER_GATE) | Partly: connect worked live in the drill; ownership proof needs OA08 |
| 3 Build | `hp-builder` (PARTIAL) | Partly: the build ran live, publish to a registry never ran live |
| 4 Deploy | `hp-stack-lifecycle` (VERIFIED), `hp-release-runner` (VERIFIED), `hp-rollback` (VERIFIED), `hp-first-release-backup` (VERIFIED), `server-deploy-tenant-release-rollback` (VERIFIED) | Yes on a test tenant through the API (one stack create needed a retry); not shown on the console |
| 5 Play | `client-session-flow-login` (VERIFIED), `client-login-screen` (VERIFIED), `client-inventory-screen` (VERIFIED), `client-cloud-test-build` (PARTIAL), `client-platform-release-builds` (OWNER_GATE), `client-webgl-linux-builds` (MISSING) | No: no reference client was connected to a hosted tenant stack |

### Step 1: sign up

- Works today: the public StudioHub site has sign-up, email verification, forgot password and reset password pages. They work with the fake and dev-outbox mail transports, and a Mailpit round trip is recorded.
- Screen: StudioHub public site `/signup`, then the verification mail link, then console sign-in. Code: `apps/site/src/app/signup`, `verify-email`, `forgot-password`, `reset-password` (StudioHub).
- Evidence: row `hub-signup-reset` (OWNER_GATE); StudioHub CI run 51729685512 success on `ac7d79f` (tree equals `origin/main` `22dfa99`); PR #50 (SMTP transport). Screenshots: `docs/demo/2026-12-23/walkthrough/screenshots/01-signup.png` and `02-login.png` (rpg-mmo-server commit `e0ce939a`, captured on the live test VM on 2026-12-23).
- State: OWNER_GATE. **Owner action OA05** (gate G06, production SMTP relay and sender domain). Until then production mail stays queued: no real verification or reset mail has been sent, so sign-up is not end to end.

### Step 2: connect repo

- Works today: a tenant connects one GitHub repository through a read-only GitHub App installation token. In the 2026-12-25 drill the connect call returned 201 with status `active`, and the disconnect call returned 204.
- Operation: control plane API `connectRepository` (also `getRepositoryConnection`, `disconnectRepository`); StudioHub guide `docs/guides/connect-repository.md`. The drill used the API with a tenant-scoped token, not the StudioHub console screen.
- Evidence: rows `hp-repo-connection` (OWNER_GATE) and `hub-repo-installation-proof` (OWNER_GATE); hosting-platform PR #44 (merge `f5e0aea`, signed single-use setup state); drill record `docs/demo/2026-12-25/drills/2026-12-25-s13-tenant-release-rollback.md` steps 3 and 12.
- State: OWNER_GATE for both rows. **Owner action OA08** (gate G09): turn on OAuth during GitHub App installation and the hub proof flag. Without it, the setup state binds a connect to a tenant but does not prove that the caller controls the installation.

### Step 3: build

- Works today: the builder fetches the customer commit, runs shape check, static validation, SGL identity, contract check, client compile check, customer tests, content validation and the NativeAOT publish. In the drill a build of one customer commit succeeded in about five minutes (02:50:39 to 02:55:49 UTC) and produced a 183 MB image.
- Operation: control plane API `createBuild` (also `getBuild`, `listBuilds`, `listEngineVersions`).
- Evidence: row `hp-builder` (PARTIAL); drill record `docs/demo/2026-12-25/drills/2026-12-25-s13-tenant-release-rollback.md` steps 4 to 6 and the build steps table; hosting-platform PR #44; live acceptance `docs/acceptance/2026-12-20-build-release-hub.md` (hosting-platform).
- State: PARTIAL. The build ran live, but the `publish` step was skipped because no registry credential is configured: publish to a registry never ran live. Builds also run on one shared build host. The inventory lists no owner action for this row; it is an engineering follow-up (top blocker rank 4).

### Step 4: deploy

- Works today: create a stack, release a build, roll back to the previous deployment. In the drill on a fresh test tenant: stack create failed once (the provision script refused) and `retry-provision` passed; release passed (backup skipped, first release on the tenant); rollback passed with its backup taken through the sudo wrapper; deprovision, disconnect, purge and token revoke passed.
- Operations: control plane API `createStack`, `getStack`, `createRelease`, `rollbackRelease` (also `listStacks`, `deleteStack`, `startStack`, `stopStack`, `getStackHealth`, `listStackEvents`, `getStackLogs`). Console screens: StudioHub Stacks, Create stack, stack status, release and rollback.
- Evidence: rows `hp-stack-lifecycle` (VERIFIED), `hp-release-runner` (VERIFIED), `hp-rollback` (VERIFIED), `hp-first-release-backup` (VERIFIED) and `server-deploy-tenant-release-rollback` (VERIFIED), VERIFIED by the drill record `docs/demo/2026-12-25/drills/2026-12-25-s13-tenant-release-rollback.md` (2026-12-25, 02:50 to 02:59 UTC; hosting-platform `f5e0aea`, PR #44).
- Console captures from 2026-12-23, none from the drill itself:
  - Live: `docs/demo/2026-12-23/walkthrough/screenshots/03-stack-create.png` (rpg-mmo-server `e0ce939a`, the refusal page of an organization without an active plan).
  - Live, second round: `screenshots/live/04-stack-status-failed.png` and `live/04a-stack-list.png` (`c6f5b251`, the stack that failed at the runner isolation preflight on 2026-12-23).
  - Local fakes, not live: `screenshots/local-fakes/03-stack-create.png` to `08-rollback.png` (`576283da`, StudioHub e2e fakes with a burnt-in caption).
- State: VERIFIED for the five rows. Not end to end for a paying customer on the console: live payment is not set up (`hub-billing-live-paddle` (OWNER_GATE), **owner action OA06**), the drill drove the API and not the console, and the first stack create needed a retry. The drill is one test tenant on one shared test host, not a production deployment and not a load result.

### Step 5: play with the reference client

- Works today: the reference client (IndieRPGMMOAdventure, Unity 6) logs in to Nakama, gets a gateway token, joins a map over KCP/UDP and shows the world, HUD, combat and inventory.
- Screen: MainScene login flow (MainSessionFlow): login screen, character picker, then the world. Cloud-test build: `gh workflow run 10-build-development.yml --repo Cuvara/IndieRPGMMOAdventure --ref develop -f platform=Windows -f environment=cloud-test`.
- Evidence: rows `client-session-flow-login` (VERIFIED), `client-login-screen` (VERIFIED), `client-inventory-screen` (VERIFIED), `client-world-dots-install` (VERIFIED), `client-combat` (VERIFIED) and `client-hud` (VERIFIED), VERIFIED as code plus CI (client CI run 51751534457 on `3ea529d9`). A CI player built for the cloud test environment reached IN WORLD in about 15 s against a scratch stack (`docs/BUILDS.md`, client repo). Captures are listed below.
- State: `client-cloud-test-build` (PARTIAL): no baked build against the shared stack. `client-platform-release-builds` (OWNER_GATE): no release build has succeeded (**owner action OA01**). `client-webgl-linux-builds` (MISSING): no WebGL or Linux build record.
- **Not end to end:** the 2026-12-25 drill did not connect a reference client to the tenant stack. Its `join_smoke` phase is the platform's own smoke check. So "play on a hosted tenant with the reference client" has no run on record, and no signed client exists to hand to a player.

### Captures

No new captures were taken for this page. Existing captures:

- 2026-12-23 console walkthrough (rpg-mmo-server): `docs/demo/2026-12-23/walkthrough/README.md` and the screenshots cited in steps 1 and 4, at commits `e0ce939a`, `c6f5b251` and `576283da`.
- 2026-12-23 client capture (rpg-mmo-server): `docs/demo/2026-12-23/client/media/01-sgl-refusal.png` (commit `0b2cd369`).
- Client screen captures (IndieRPGMMOAdventure, commit `d492ad6c`, 2026-12-25 09:32 +0700, on `origin/develop` and an ancestor of the inventory ref `3ea529d9`): `docs/plans/s14-client-mvp/shots/login.png`, `character-picker.png`, `inventory.png`, `party.png`, `recover-account.png`, `secure-account.png`.
- 2026-12-24: no screenshot or video capture exists in either repository. The only 2026-12-24 client record is the testlab S01 text record in IndieRPGMMOAdventure `docs/plans/s9-sgl-join-compat/report.md` (commit `2a9f257d`): run 20261224T143532Z-S01-3bym, RESULT PASS 13 of 13, 3 players in world, 15.0 Hz snapshots.

## Counts per state

| Inventory | VERIFIED | PARTIAL | OWNER_GATE | MISSING | Total |
| --- | --- | --- | --- | --- | --- |
| Game (client, netcode, server) | 112 | 18 | 6 | 2 | 138 |
| Platform (StudioHub, hosting-platform, S11 plugin, ops) | 50 | 9 | 14 | 0 | 73 |
| **Total** | 162 | 27 | 20 | 2 | 211 |

Platform rows per section:

| Section | VERIFIED | PARTIAL | OWNER_GATE | MISSING | Total |
| --- | --- | --- | --- | --- | --- |
| StudioHub | 20 | 0 | 4 | 0 | 24 |
| hosting-platform | 20 | 6 | 2 | 0 | 28 |
| s11-plugin | 10 | 2 | 7 | 0 | 19 |
| ops | 0 | 1 | 1 | 0 | 2 |

State meanings:

- VERIFIED: Code merged at the ref and a green CI run on a ref whose git tree contains it, or a measurement or drill record in git; PR and merge commit are named in evidence.
- PARTIAL: Part of the feature is proven; the gap field says what is missing.
- OWNER_GATE: The next step needs an owner action; the owner_action field names it. Evidence of what exists is still listed.
- MISSING: Not present at the ref.

## Top blockers

Ranking is an editorial judgement. Each reason below is the full gap text of its row; none is shortened.

| Rank | Row | State | Impact |
| --- | --- | --- | --- |
| 1 | game `client-platform-release-builds` | OWNER_GATE | Distribution: no signed release client exists to hand to players. |
| 2 | game `server-burn-in` | PARTIAL | Stability evidence: the seven-day window failed rule R2. |
| 3 | game `server-capacity-ceiling` | PARTIAL | Capacity: players per game server is unknown, so a launch cannot be sized. |
| 4 | platform `hp-builder` | PARTIAL | Hosting proof: the customer build path never published to a registry live. |
| 5 | game `server-gs-dungeon-encounter-checkpoints` | MISSING | Dungeon depth: encounter progress is lost on disconnect past the hold or on instance crash. |
| 6 | game `server-readiness-gates` | PARTIAL | Launch gates: G4, G5 and G6 lack the readings they name. |
| 7 | platform `ops-ci-runners` | OWNER_GATE | CI capacity: billing and a disabled runner block jobs on GitHub-hosted runners. |
| 8 | game `client-cloud-test-build` | PARTIAL | Playable build: the baked cloud-test CI build has not run against the shared stack. |
| 9 | platform `hp-metrics` | PARTIAL | Observability on the platform: the metrics API leg is NOT_RUN against a live tenant. |
| 10 | game `client-webgl-linux-builds` | MISSING | Platform reach: no WebGL or Linux build record; WebGL cannot join a KCP/UDP-only server. |
| 11 | platform `hub-billing-live-paddle` | OWNER_GATE | Commercial launch: no live payment path. |

Reasons:

1. `client-platform-release-builds`: No release build has ever succeeded: the Windows release run failed at the environment gate and the signed Android AAB is not buildable on the current Linux GameCI lane (no keystore input).
2. `server-burn-in`: The seven-day claim is not proven: the full 168 h window FAILS rule R2 (zero unplanned restarts) with 5 unplanned in-scope events, so the manual stack has not passed a seven-day burn-in.
3. `server-capacity-ceiling`: The player ceiling per game server is still UNKNOWN by design: the brackets bound a container shape on synthetic load, not the server code, and no combat-heavy or real-client mix has been measured. The docs must keep saying UNKNOWN.
4. `hp-builder`: Publish to a registry was never run live (no registry credential on the build host; the BUILDER_TEST_REGISTRY case is NOT_RUN in the s13 report); the Python builder suite `server/builder/test/run.sh` is not run by any workflow; builds still run on one shared build host.
5. `server-gs-dungeon-encounter-checkpoints`: A dungeon encounter has no checkpoint: a player who disconnects past the reconnect hold or a crashed dungeon instance loses encounter progress. The origin-position return works, the encounter checkpoint does not exist.
6. `server-readiness-gates`: Gates are provisional. G4 has no device frame-time reading for connected gameplay; G5 for the Unity client is NOT DECIDED; G2 covers 25 and 50 players only; G6 still lacks a WAN path, a many-address limiter run and the Unity login path.
7. `ops-ci-runners`: One runner serves hosting-platform; jobs on GitHub-hosted runners are blocked by billing; runs serialize on the single runner.
8. `client-cloud-test-build`: Both recorded builds used toolkit v7.1.2 and are unbaked: they reach a stack only through runtime flags. A baked cloud-test CI build (toolkit v7.5.0 passes BUILD_BACKEND_PROFILE through build-env, PR #199) has not been run; the boot was against a scratch stack, not the shared long-lived cloud test stack, and exercised no TLS or sealing.
9. `hp-metrics`: The host read is proven live, but `getStackMetrics` over the control plane HTTP API against a live tenant is NOT_RUN (the record says "API leg NOT_RUN"). Three tenant-metrics runbook triage rows failed in the runbook walk while host Prometheus was down, and the rpg-lgtm healthcheck does not cover the Prometheus process.
10. `client-webgl-linux-builds`: No WebGL or Linux build record. WebGL cannot join a game server at all because gameplay is KCP/UDP only (ADR-32).
11. `hub-billing-live-paddle`: No live Paddle configuration and no live payment run is named anywhere; provider price ids are unset placeholders.

## Owner action list, in priority order

Engineering follow-ups on PARTIAL and MISSING rows have no owner action in the inventories; they are in the blockers above. Gate ids such as G04 and G11 are the owner gates of the platform inventory, defined in the [owner gates section](inventory/platform.md#owner-gates); each action below names its own gate id and title.

1. **OA01 Release path for client builds** (game). Owner decides the release path: dispatch 11-build-release.yml from main or a release-* branch (or widen the production environment branch policy), name a self-hosted build-engine=local runner through RUNNER_LABELS, configure a custom Android keystore on it, and provide ANDROID_KEYSTORE_PASS and ANDROID_KEY_PASS. Unblocks: `client-platform-release-builds`. Unblocks the first signed release build; WebGL and Linux builds are a separate missing row.
2. **OA02 GitHub Actions billing or spending limit** (platform, gate G04). Fix the payment or raise the limit so jobs on GitHub-hosted runners start. Unblocks: `ops-ci-runners`, `hp-sdk-editor`. Also needed by the editor-tests job of hp-sdk-editor together with G11 (Unity license secrets for hosting-platform).
3. **OA03 Second self-hosted runner** (platform, gate G05). Check why the second self-hosted runner is disabled (memory guard), then enable it. Unblocks: `ops-ci-runners`.
4. **OA04 Owner-workstation window for the G5 rendered-client churn run** (game). Grant an owner-workstation window with an elevated shell for the temporary per-client firewall rules and approve the temporary UDP rule on the VM security group (section 11 human gates 1-5), after R1-R3 are merged. Unblocks: `server-gate-g5-unity-churn`.
5. **OA05 Production SMTP relay and sender domain** (platform, gate G06). Provide the relay account and verified sender domain; set STUDIO_EMAIL_TRANSPORT=smtp and STUDIO_SMTP_*. Unblocks: `hub-signup-reset`.
6. **OA06 Live Paddle account, price ids and webhook** (platform, gate G07). Configure live products and prices, set the price ids and the webhook, run one live payment. Unblocks: `hub-billing-live-paddle`.
7. **OA07 Lawyer review of the legal pages** (platform, gate G08). Review terms, privacy policy and DPA in English and Vietnamese; accept a final version. Unblocks: `hub-legal-draft`.
8. **OA08 GitHub App OAuth during installation and the hub proof flag** (platform, gate G09). Turn on Request user authorization (OAuth) during installation; set client id and secret; turn on githubInstallationProof. Unblocks: `hp-repo-connection`, `hub-repo-installation-proof`. One owner step unblocks both rows.
9. **OA09 Public API base URL (open question Q-4)** (platform, gate G02). Decide the public control-plane API URL and domain. Unblocks: `s11-publication-api-url`.
10. **OA10 npm publish token for the MCP package** (platform, gate G01). Create a granular npm token with bypass-2FA for the cuvara-pack organization, store it as NPM_TOKEN in hosting-platform, re-run mcp-publish. Unblocks: `s11-publication-mcp-npm`.
11. **OA11 Public plugin repository (O-7) and marketplace listing** (platform, gate G03). Create the public plugin repository and list the marketplace in the Claude Code and Codex directories. Unblocks: `s11-publication-plugin`.
12. **OA12 Unity license secrets for hosting-platform** (platform, gate G11). Set UNITY_LICENSE, UNITY_EMAIL, UNITY_PASSWORD so the editor-tests job can run (after G04). Unblocks: `hp-sdk-editor`. Needs G04 (GitHub Actions billing or spending limit) first so the job can start.
13. **OA13 StudioHub secrets APP_ID and APP_PRIVATE_KEY** (platform, gate G10). Add both as repository secrets of Cuvara/StudioHub so the llms.txt drift check runs. Unblocks: `s11-llms-txt`.
14. **OA14 Agent eval secrets, scratch tenant and model-call budget (Q-11)** (platform, gate G12). Set the CUVARA_EVAL_* secrets, provision a scratch tenant, approve the model-call budget. Unblocks: `s11-evals-live`, `s11-evals-skill`.
15. **OA15 GitHub secret-scanning pattern cuvara_agt_** (platform, gate G13). Register the agent token prefix as a secret scanning pattern. Unblocks: `s11-secret-scanning`.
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
- Top blocker ranking and owner-action order are editorial judgements; the rows, states and texts are copied from the sources. Each top blocker reason is the full source text (reason_shortened false).
- Engineering follow-ups on PARTIAL and MISSING rows carry no owner_action in the sources, so they are in top_blockers and the row gaps, not in owner_actions.
- One live drill record is cited (docs/demo/2026-12-25/drills/2026-12-25-s13-tenant-release-rollback.md): a fresh test tenant on one shared test host, one run. It is a record in git; this summary did not query any deployed system, and the drill does not cover publish to a registry or a load or capacity result.
- mvp_definition was written by this plan, not by the owner, and is awaiting owner confirmation; the DONE verdict depends on it.
- Owner actions carry platform_gates so a reader can resolve gate ids such as G04 and G11 to their titles in platform.json owner_gates; actions that come only from game rows map to no platform gate.

