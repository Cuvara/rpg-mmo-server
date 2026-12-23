# Owner demo 2026-12-23

This is the one page for the S12 owner demo. It says what the platform is, the order to show it in, how much of it works, where each record lives, what is not merged and what is still open.

All connection values stay out of this repository. The cloud test VM is written as `<vm-host>`.

## 1. What the platform is

The game is a server-authoritative multiplayer RPG with open-world maps and instanced dungeons. The Unity client logs in through Nakama (auth, economy, social), asks the Go gateway for a map, and then plays directly against a C# .NET 10 game server over KCP/UDP. The gateway is a redirector, not a proxy: it returns a server address and a join token and stays out of the gameplay path. The game server owns combat, movement and world state, and it shares its deterministic logic (`Shared.GameLogic`) with the client. Deploy is Docker Compose on the test VM, with k3s and Agones manifests for the target fleet.

Around the game sits a hosting platform and an AI agent kit. StudioHub is the console and public site: customers sign up, create an organisation and manage their stacks. The hosting-platform control plane builds, deploys and operates those stacks through a documented API and an SDK. The S11 AI agent kit adds the `cuvara` Claude Code plugin and the `@cuvara/mcp` server, so an agent can read stack state and run deploy and rollback behind a confirmation gate.

## 2. Demo order

| Step | What it shows | Record |
|---|---|---|
| 1. Environment | What runs on the VM, which commits, health and smoke results, deploy holds | [environment.md](environment.md) |
| 2. Console walkthrough | StudioHub console and site on the VM, step by step | [walkthrough/README.md](walkthrough/README.md) |
| 3. Unity client | The Windows `cloud-test` player against the VM: login and gateway work, the game-server join is refused by an SGL mismatch | [client/README.md](client/README.md) |
| 4. AI agent plugin | Offline harness, smoke eval and a scripted sample session against mocks | [agent-plugin/README.md](agent-plugin/README.md) |

### Console walkthrough: what is live and what is a preview

The walkthrough has 15 steps. Each section in [walkthrough/README.md](walkthrough/README.md) says where its screenshot came from.

- **Live on the VM:** sign-up, login, the three legal pages (terms, privacy, DPA), the stack list, and one stack in state `failed` with its status and events. The live suite run is 15 tests: 5 passed, 0 failed, 10 skipped. A second live round added the two failed-stack images (2 passed, 3 skipped).
- **Local preview, not the VM:** the stack lifecycle (create review, status of a running stack, logs, metrics, release, rollback) comes from StudioHub `main` run against its e2e fakes. The images carry the caption "local preview from StudioHub e2e fakes, not the live VM".
- **Local preview, UNMERGED:** the S11 pages (agent tokens issue and list, `/docs/ai-agents`, `/llms.txt`) come from the unmerged S11 branch. The images carry the caption "UNMERGED S11 branch, local preview, not the live VM".
- **Not captured:** the operator view. The staff owner account has MFA enrolled and no authenticator code was available unattended.

Why the live stack failed: after vm-deploy round 2 the demo organisation `s12-demo` has a complimentary (concierge) entitlement and a linked test tenant `s12-demo`. The console accepts a stack create. The hosting runner then fails the provision with "Tenant isolation preflight failed". The timebox ended before the cause was found, and the parent run lead routed the gap to the s13 `s13-platform-gaps` lane. Details: [environment.md](environment.md), section "Round 2".

For the client step, show the SGL refusal in [client/README.md](client/README.md): login and the gateway work, and the game-server join is refused (pin 0.10.0 against server 0.12.0 in `refuse` mode).

## 3. Status summary

Rolled up from the two inventories. Counts were taken from the tables in `inventory/game.md` and `inventory/platform.md` and match the row counts of `inventory/game.json` and `inventory/platform.json`.

| Inventory | Rows | Verified | Unverified | Partial | Missing | Parked |
|---|---|---|---|---|---|---|
| [Game side](inventory/game.md) | 114 | 83 | 9 | 17 | 4 | 1 |
| [Platform side](inventory/platform.md) | 58 | 40 | 7 | 7 | 2 | 2 |
| **Total** | **172** | **123** | **16** | **24** | **6** | **3** |

- Verified means a named passing test file, CI run or measurement record exists. Unverified means code exists with no named passing evidence. Partial means part of the feature exists. Missing means it is not at the ref read.
- Parked rows are owner decisions, not gaps. They are the real Figma import (game), the legal review of the terms and DPA drafts, and the public API URL or domain (platform).
- Game side per repo, rpg-mmo-server 47 verified, 4 partial, 2 missing; client 13 verified, 3 unverified, 5 partial, 2 missing; Netcode 7 / 3 / 4 / 0; UnityDots 8 / 1 / 2 / 0; UIToolkit 8 / 2 / 2 / 0 and 1 parked (verified / unverified / partial / missing).
- `inventory.json` holds 189 rows: 114 game rows, 58 platform rows and 17 demo rows for gaps found while preparing the demo (see section 6). Its status counts are in section 6.

## 4. Artifacts

| Artifact | Content |
|---|---|
| [inventory/game.md](inventory/game.md), [inventory/game.json](inventory/game.json) | Game-side feature inventory: gateway, game server, Nakama plugin, deploy, client and the three Unity packages |
| [inventory/platform.md](inventory/platform.md), [inventory/platform.json](inventory/platform.json) | Platform inventory: StudioHub, hosting-platform, the public SDK package and the S11 agent kit |
| [inventory.json](inventory.json) | Game rows, platform rows and the demo rows in one file |
| [environment.md](environment.md) | VM versions, health, remote smoke runs, demo customer account, deploy holds |
| [walkthrough/README.md](walkthrough/README.md) | Console walkthrough record: 15 steps, screenshots under `walkthrough/screenshots/` (`live/`, `local-fakes/`, `local-s11/`), capture suite in `walkthrough/capture/` |
| [client/README.md](client/README.md), [client/build/build.md](client/build/build.md) | Unity client run against the VM and how the player was built |
| [agent-plugin/README.md](agent-plugin/README.md) | S11 plugin eval and sample-session record, with results under `agent-plugin/results/` |

## 5. What needs an unmerged branch

- **S11 AI agent kit**, branch `feat/agents/s11-ai-agent-kit` in hosting-platform (`4335cd32`) and StudioHub (`bfef7b60`). Pushed, PRs not merged. It brings the `/docs/ai-agents` page, `/llms.txt`, the console agent-token page and the `cuvara` plugin with the `@cuvara/mcp` server.
- The VM runs `main` for both repositories, so the S11 pages (walkthrough steps 09, 10, 14 and 15) are not deployed there. Show them from a local preview and label them **UNMERGED**. The reason is in [environment.md](environment.md), section "S11 AI agent kit: not deployed".
- The plugin eval results describe SHA `4335cd32` only. Run the commands in [agent-plugin/README.md](agent-plugin/README.md) again if the S11 PRs change.

- **Stack lifecycle pages** (walkthrough steps 03 to 08 beyond the failed stack) are not unmerged code. They are a local preview because the live stack failed at the runner preflight, not because a branch is open.

Everything else in the demo runs from merged refs (see the version table in [environment.md](environment.md)).

## 6. Known gaps and follow-ups

Found while preparing the demo:

- **Client cannot enter the world.** The player is pinned to Shared.GameLogic 0.10.0 and the VM runs 0.12.0 in `refuse` mode. The join is refused, so world entry, movement, combat and two-client visibility are blocked. The pin bump is in flight in the s9 lanes. Rerun the full flow after it lands.
- **Live stack provision fails at the runner isolation preflight.** The demo organisation has a tenant and a complimentary entitlement, and the console accepts the create, but the runner fails it ("Tenant isolation preflight failed"). The live VM shows one stack in state `failed`. Start, logs, metrics, release and rollback of a running stack are shown from a labelled local preview. Routed to the s13 `s13-platform-gaps` lane.
- **Operator view not captured.** The staff owner account has MFA enrolled and no authenticator code was available unattended, so release and rollback (steps 07 and 08) are preview only.
- **Demo-only settings are kept on for s13.** `allowProductionWrites=true` and the concierge override stay set on the test VM until s13 verifies the preflight fix. Reset both afterwards.
- **Capture masks over-redact.** Two metrics charts, some AI agents page blocks and some tool-name prefixes are hidden by dark bars in the previews.
- **`BuildConfig/cloud-test.json` hard-codes the VM address** in the client repo. It should read the host from a launch flag or build input.
- **Client `docs/BACKEND-PROFILE.md` has drifted** from the profile files it describes.
- **`10-build-development.yml` cannot select `cloud-test`.** It offers `development` and `staging` only, so the player was built locally.
- **vm-client `STATUS_URL` returns 404.** The `cloud-test` profile also has no status or content URL key, so every launch needs `-cuvara-status-url` and `-cuvara-content-url`.
- **VM disk headroom is thin.** The disk was 96% full at task start; 4.4 GB was free after the deploy. Prune and monitor it before the next deploy.
- **No deploy hold is in place.** The standing hold was waived so CI could run. Set a short hold again before any protected step.
- **Smoke covers five of ten steps.** The five database steps are skipped on the remote run.

`inventory.json` status counts, from the file: game 114, platform 58, demo 17, total 189. By status: 123 verified, 16 unverified, 37 partial, 10 missing, 3 parked (the 17 demo rows are 13 partial and 4 missing).

Top missing and partial rows from the inventories:

- Missing: per-game-server player ceiling (unknown); ADR-36 customer commands on the server; client login screen; client friends, guild, chat, report and matchmaking screens; analytics export (platform); public install route for the plugin and MCP server.
- Partial: dungeon checkpoint and transfer-back; seven-day burn-in (97 h of 168 h recorded); k3s and Agones verify has no recorded run; Netcode, UnityDots and UIToolkit are not on OpenUPM; client CI on develop is red on one timing-sensitive case; no release build has ever run; no production mail adapter; guides are not readable on the site; builder and repository connection need operator help; the 55-case plugin suites and live-tenant evals have never run.

## 7. Burn-in R8 note

The planned load and planned downtime windows for the R8 addendum are in [environment.md](environment.md), section "Burn-in R8 note". The client run window is in [client/README.md](client/README.md), section "Client run window". The inventory row for the burn-in itself is `server-burn-in` in [inventory/game.md](inventory/game.md).
