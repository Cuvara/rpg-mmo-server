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

Note on step 2: `walkthrough/` is not on this branch yet. The link above is the path where the walkthrough task puts its README, and it does not resolve until that task is merged.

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
- `inventory.json` holds all 172 rows plus the demo rows for gaps found while preparing the demo (see section 6).

## 4. Artifacts

| Artifact | Content |
|---|---|
| [inventory/game.md](inventory/game.md), [inventory/game.json](inventory/game.json) | Game-side feature inventory: gateway, game server, Nakama plugin, deploy, client and the three Unity packages |
| [inventory/platform.md](inventory/platform.md), [inventory/platform.json](inventory/platform.json) | Platform inventory: StudioHub, hosting-platform, the public SDK package and the S11 agent kit |
| [inventory.json](inventory.json) | Game rows, platform rows and the demo rows in one file |
| [environment.md](environment.md) | VM versions, health, remote smoke runs, demo customer account, deploy holds |
| [walkthrough/README.md](walkthrough/README.md) | Console walkthrough record (not on this branch yet) |
| [client/README.md](client/README.md), [client/build/build.md](client/build/build.md) | Unity client run against the VM and how the player was built |
| [agent-plugin/README.md](agent-plugin/README.md) | S11 plugin eval and sample-session record, with results under `agent-plugin/results/` |

## 5. What needs an unmerged branch

- **S11 AI agent kit**, branch `feat/agents/s11-ai-agent-kit` in hosting-platform (`4335cd32`) and StudioHub (`bfef7b60`). Pushed, PRs not merged. It brings the `/docs/ai-agents` page, `/llms.txt`, the console agent-token page and the `cuvara` plugin with the `@cuvara/mcp` server.
- The VM runs `main` for both repositories, so the S11 pages are not deployed there. Show them from a local preview and label them **UNMERGED**. The reason is in [environment.md](environment.md), section "S11 AI agent kit: not deployed".
- The plugin eval results describe SHA `4335cd32` only. Run the commands in [agent-plugin/README.md](agent-plugin/README.md) again if the S11 PRs change.

Everything else in the demo runs from merged refs (see the version table in [environment.md](environment.md)).

## 6. Known gaps and follow-ups

Found while preparing the demo:

- **Client cannot enter the world.** The player is pinned to Shared.GameLogic 0.10.0 and the VM runs 0.12.0 in `refuse` mode. The join is refused, so world entry, movement, combat and two-client visibility are blocked. The pin bump is in flight in the s9 lanes. Rerun the full flow after it lands.
- **Stack pages need an active plan and tenant.** The demo organisation links to a tenant that the control plane never provisioned, so its stack pages can show no stacks. The walkthrough record says whether a live or fallback view was shown.
- **`BuildConfig/cloud-test.json` hard-codes the VM address** in the client repo. It should read the host from a launch flag or build input.
- **Client `docs/BACKEND-PROFILE.md` has drifted** from the profile files it describes.
- **`10-build-development.yml` cannot select `cloud-test`.** It offers `development` and `staging` only, so the player was built locally.
- **vm-client `STATUS_URL` returns 404.** The `cloud-test` profile also has no status or content URL key, so every launch needs `-cuvara-status-url` and `-cuvara-content-url`.
- **VM disk headroom is thin.** The disk was 96% full at task start; 4.4 GB was free after the deploy. Prune and monitor it before the next deploy.
- **No deploy hold is in place.** The standing hold was waived so CI could run. Set a short hold again before any protected step.
- **Smoke covers five of ten steps.** The five database steps are skipped on the remote run.

Top missing and partial rows from the inventories:

- Missing: per-game-server player ceiling (unknown); ADR-36 customer commands on the server; client login screen; client friends, guild, chat, report and matchmaking screens; analytics export (platform); public install route for the plugin and MCP server.
- Partial: dungeon checkpoint and transfer-back; seven-day burn-in (97 h of 168 h recorded); k3s and Agones verify has no recorded run; Netcode, UnityDots and UIToolkit are not on OpenUPM; client CI on develop is red on one timing-sensitive case; no release build has ever run; no production mail adapter; guides are not readable on the site; builder and repository connection need operator help; the 55-case plugin suites and live-tenant evals have never run.

## 7. Burn-in R8 note

The planned load and planned downtime windows for the R8 addendum are in [environment.md](environment.md), section "Burn-in R8 note". The client run window is in [client/README.md](client/README.md), section "Client run window". The inventory row for the burn-in itself is `server-burn-in` in [inventory/game.md](inventory/game.md).
