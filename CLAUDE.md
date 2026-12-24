# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Indie RPG MMO — mobile/PC Unity client with server-authoritative multiplayer. Open-world maps + instanced dungeons. This repo contains the backend (Go gateway + C# .NET 10 game server, shared game logic library). All notes, comments, and code in English.

## Commands

Go modules are separate (own `go.mod`, linked via `replace` directives to `../shared`). Always `cd` into the module directory first — there is no root go.work. The C# game server is a separate .NET 10 solution.

```bash
# === Go modules (gateway, shared, integration_test) ===
# Tests (per module; CI runs Go 1.26)
cd backend/shared      && go test ./... -race
cd backend/gateway     && go test ./... -race
cd backend/integration_test && go test -v -race -timeout 60s -tags integration   # E2E: gateway + C# gameserver

# Vet (CI enforces)
go vet ./...

# Build binaries
cd backend/gateway    && go build ./cmd/gateway/

# Run locally (two terminals)
cd backend/gateway    && go run ./cmd/gateway/ --addr=:8000

# === C# game server (.NET 10) ===
cd backend/gameserver-dotnet

# Build
dotnet build
dotnet build -c Release

# Test
dotnet test
dotnet test --verbosity normal

# Run server locally
dotnet run --project GameServer -- --addr=:9000 --map-id=map_01

# Publish NativeAOT binary
dotnet publish GameServer/GameServer.csproj -c Release -o ./publish

# Docker build (from backend/ directory)
cd backend/
docker build -f deploy/docker/Dockerfile.gameserver-dotnet -t rpg-mmo/gameserver-dotnet:dev .
```

CI: Go — `.github/workflows/ci.yml`: test shared → gateway → integration → build. Triggered on `backend/**` paths only.
CI: C# — `.github/workflows/ci-dotnet.yml`: build + test gameserver-dotnet. Triggered on `backend/gameserver-dotnet/**` paths.

## Repo Structure & Current State

The MVP is intentionally interface-driven: the default wiring is JSON + in-memory stores, but the production implementations (PostgreSQL, Redis, Agones allocation, Protobuf) are already written and selected by flag/env. The realtime gameplay transport is **not** selectable: it is KCP/UDP only (ADR-32); the gateway hop is TCP (optionally TLS). Architecture rationale and known limitations: **`backend/docs/ARCHITECTURE-DECISIONS.md`** (read this before trusting any older diagram; `backend/docs/CORE_FLOW.md` predates the C# migration and is partly stale). Before implementing a core gameplay feature (ability, enemy type, item effect, movement mode), read **`backend/docs/GAMEPLAY-CONTRACT.md`**: what the server owns, the input and tick contract, replication and lifecycle rules, and the tests a gameplay PR must run.

| Module | Path | Status | Contents |
|--------|------|--------|----------|
| shared | `backend/shared/` | ✅ | Foundation, no deps: config, constants (tick rates, TTLs, Redis keys), error codes, JWT (HS256), logger (slog), wire protocol (`messages/` — Envelope + codec), storage interfaces + in-memory impls |
| gameserver-dotnet | `backend/gameserver-dotnet/` | ✅ | C# .NET 10 game server (primary). `Shared.GameLogic/` (pure C# logic shared with Unity client), `GameServer/` (NativeAOT console app), `GameServer.Tests/` (xUnit). Wire-compatible with Go gateway |
| gateway | `backend/gateway/` | ✅ | TCP listener, optional TLS (auth + redirect, **not** a gameplay proxy), JWT auth + session manager (`session/`), server registry + Agones allocator (`registry/`), join-token/map transfer (`transfer/`), Redis Streams event relay (`events/`) |
| integration_test | `backend/integration_test/` | ✅ | E2E tests: gateway + C# gameserver interop (build tag `integration`) |
| nakama | `backend/nakama/` | Partial | Nakama Go plugins. **Implemented**: `auth/` (gateway-token issue + validate, JWT keyring, per-user rate limit, profile), `economy/` (leaderboard, reward). **Not started**: social, matchmaking |
| deploy | `backend/deploy/` | Partial | Agones fleet manifests (`agones/fleet-map.yaml`, `fleet-dungeon.yaml`, autoscaler, allocation) |

Each module has its own `CLAUDE.md` with detailed role-specific instructions, plus `docs/` and `CHANGELOG.md`. Read the module CLAUDE.md before working in a module. `backend/TEAM.md` defines cross-module contracts and mandatory rules:

- **Changelog**: every change gets a `CHANGELOG.md` entry (Keep a Changelog format) in the touched module.
- **Docs**: update module `docs/` (README/API/DESIGN/RUNBOOK) before marking work complete.
- **Errors**: always wrap — `fmt.Errorf("context: %w", err)`.
- **Tests**: table-driven, `_test.go` alongside source.
- **Git**: branch `feat/<module>/<feature>`, conventional commits (`feat(gateway): ...`).

### Connection Flow (wire protocol in `shared/messages/`)

```
   (Client → Gateway is TCP, optionally TLS. Client → GameServer is KCP over UDP ONLY.)
1. Client → Gateway:    MsgAuth { JWT }            (JWT verified locally, shared secret — no Nakama roundtrip;
                                                    may carry `gid`, ADR-33)
2. Gateway → Client:    MsgAuthResp { OK, UserID }
3. Client → Gateway:    MsgEnterWorld { MapID }
4. Gateway → Client:    MsgEnterWorldResp { ServerAddr, JoinToken }
5. Client → GameServer: MsgJoinToken { Token }     (join token carries the same `gid` from ADR-33 leg 3)
6. GameServer → Client: MsgJoinTokenResp { OK }
7. Client → GameServer: MsgInput { MoveX, MoveY, AttackTargetID }  (per tick)
8. GameServer → Client: MsgSnapshot { Tick, AckTick, Full, Entities[], Removed[] }  (per tick)
9. Client → GameServer: MsgResync {}                               (optional: force a keyframe)
```

Snapshots are delta-encoded: a full keyframe on join / on `MsgResync` / every N
snapshots (default 30), deltas in between carrying only changed entities plus a
despawn list. `AckTick` is the newest client input tick the server accepted for that
player — the client's reconciliation anchor. Normative wire reference and client
merge algorithm: **`backend/gameserver-dotnet/docs/API.md`**.

The game id travels in tokens, not in wire messages (ADR-33 in
`backend/docs/ARCHITECTURE-DECISIONS.md`). The gateway token that Nakama
`gateway_token` mints carries an optional JWT claim `gid` next to `cid` (Go
`jwt.Claims.GameID`, tag `json:"gid,omitempty"`; C# `JwtValidator` claim `gid`).
Nakama omits it for the default game and sets it for any other game in the `GAMES`
allow-list. Absent `gid` means the default game, `DefaultGameID = "cuvara"` (Go
`constants.DefaultGameID`, C# `GameServer.Games.GameId.DefaultGameId`). The gateway
copies `gid` into the join token as it does `cid`, and the game server compares it
with its own `GAMESERVER_GAME_ID` after the `sid` check and refuses a mismatch
(ADR-33 D1 item 4). Both are implemented: the gateway mints the join token with
`jwt.Keyring.SignWithGame` and that game's join keyring
(`transfer.JoinKeyrings.For`), omitting `gid` for the default game, and the game
server refuses a mismatch with "Token is for a different game". The client never
names the game: `MsgEnterWorld { MapID }` is unchanged and the gateway composes `(game, map_id)` from the authenticated `gid`
(ADR-33 D1 item 3, option C). `wire.proto` does not change and the protocol version
is not bumped.

### Extension Seams (MVP → Production)

| Layer | MVP (current) | Production |
|-------|---------------|------------|
| Transport | **Gameplay: KCP/UDP only** (ADR-32 — no TCP fallback; `GAMESERVER_TRANSPORT` other than `kcp` is fatal; `GATEWAY_TRANSPORT`/`ALLOCATOR_TRANSPORT` removed). Gateway hop: TCP, optional TLS. Optional `TRANSPORT_KEY` datagram PSK; sealed session for authenticated confidentiality. See `backend/docs/NETWORKING.md` | Same; per-session keys per ADR-22/25 |
| Encoding | **Protobuf + entity-type enum + entity-id interning** (`shared/proto/wire.proto`, one schema -> Go + C#), **81% smaller than the original JSON**; legacy JSON still accepted and distinguished by the first body byte - ADR-9 | Protobuf only, once no pre-Protobuf client remains |
| Player store | In-memory default; **PostgreSQL implemented** (C# `PostgresPlayerStore`, set `GAME_DB_URL`) | PostgreSQL everywhere |
| Session/Registry stores | In-memory default; **Redis implemented** (gateway `--backend=redis`) | Redis everywhere |
| Event stream | Go channels default; **Redis Streams implemented** (consumer group + ACK). C# side publishes into `events:game` when `REDIS_ADDR` is set, noop otherwise — ADR-5 | Redis Streams end to end |
| AOI | **Uniform spatial grid, gated on population spread** — brute-force scan below the gate | **Both, and the gate picks.** The grid is rebuilt once per gather scope with the `EntityView` composed into it; queries take it only when the population occupies >= 96 cells, and matches are reordered by sorting an **int permutation** rather than the view structs. **1.5-2.25x on the stock map and 0.85-1.5x on clustered hotspot layouts** — one modelled clustered layout still reads ~0.86x and is recorded in Part XI rather than tuned away. Two earlier attempts got this wrong in opposite directions: the first index lost 2.8x and was reverted (Part V); the second shipped a struct sort that made it **1.3-2.3x slower on clustered maps** while the gate waved it through (Part XI). Read `backend/docs/BENCHMARK.md` **Part XI first**, then X and V, before proposing any further AOI work |
| Orchestration | Manual | Agones on k3s (SDK already integrated in gameserver) |
| GameServer language | C# .NET 10 | C# .NET 10 with NativeAOT — shared game logic with Unity client via `Shared.GameLogic` |

## Target Architecture

### Two Communication Channels
- **Meta (HTTPS/WebSocket)**: Unity Client <-> Nakama — auth, economy, social, leaderboard, inventory
- **Realtime**: Unity Client <-> Gateway over TCP (optionally TLS) for auth + map assignment only, then Unity Client <-> Game Server **directly over KCP/UDP (the only gameplay transport, ADR-32)** for combat, movement and world state. The gateway is not in the gameplay data path (ADR-3)

### Server Stack
- **Nakama (Go)**: Meta services — authentication (device/email/social), economy + storage, leaderboard, party/chat/friends, notifications + presence, matchmaking queue
- **Gateway (Go, custom)**: Session manager, server registry, map assignment, event-stream relay. It is a **redirector, not a proxy** — it authenticates the client and hands back `{ServerAddr, JoinToken}`; gameplay traffic never flows through it (see `backend/docs/ARCHITECTURE-DECISIONS.md`, ADR-3)
- **Game Servers (C# .NET 10 NativeAOT, RAM/pod unbenchmarked — ADR-7)**: Map servers (combat/skill/movement at 10-15Hz tick, **one live server per `map_id`** — ADR-2) and Dungeon servers (instanced per party, 60s reconnect window). Shared game logic (`Shared.GameLogic`) used by both server and Unity client
- **Agones on k3s**: Game server lifecycle — allocation, health checks, scaling. k3s chosen over full K8s (~500MB vs 2GB+ control plane)
- **PostgreSQL**: 2 instances — meta (accounts, storage, leaderboard, owned by Nakama) and game state (`player_states`, written only by the game server)
- **Redis**: Sessions (TTL), server registry, and cross-server events via **Redis Streams with consumer-group ACK**. Not a cache and not evictable — `maxmemory-policy noeviction` (ADR-4). Raw pub/sub is not used anywhere (ADR-5)

### Netcode Model
- **Simulation tick**: Fixed 10-15Hz, render at 60fps independent
- **Server authoritative**: validate anti-cheat, cooldown, range, speed; client predicts + reconciles (rewind/replay)
- **Remote entities**: interpolation with 2-3 snapshot buffer; dead reckoning ~200ms max on bad mobile networks
- **Disconnect**: server holds entity 30s (60s in dungeon), client re-handshakes with session token

## Key Design Patterns

- **Economy transactions**: Atomic (BEGIN TX -> check balance -> deduct + add -> COMMIT), idempotency_key guard, rate limiting at Nakama RPC
- **Gameplay rewards**: Server-authoritative — Map Server -> Nakama internal RPC (signed, no external network)
- **Loot**: Server-side roll only
- **State persistence**: Async batch save every 30s (never blocks tick loop), plus a save when an entity leaves the world. Accepted crash-loss window is ≤30s of position/HP — anything of value (currency, items) must be written through Nakama transactionally at grant time, never left to the sweep (ADR-6)
- **Dungeon lifecycle** (ADR-26): `EnterWorld` with a `party_id` allocates one instance per party (Redis `dungeon:party:{party_id}`; later members get the same address). The "checkpoint" is the player at the instance boundary, saved on the way in and out; a dungeon server persists HP only, never `map_id` or position, so the origin position survives. The return is client-driven: `MsgTransferMap` to the origin map, then `MsgEnterWorld` without `party_id`. The instance shuts itself down when it empties (reconnect-hold expiry, kick or transfer-out of the last member) and 90s after allocation if nobody joined. Encounter checkpoints (`dungeon_checkpoints`) are explicitly deferred. Covered end to end by `backend/integration_test/dungeon_return_e2e_test.go` `TestDungeonReturn_OriginRestoredThroughInstance`
- **Leaderboard**: Nakama sorted set, season reset with archive + reward distribution
- **Social**: Nakama built-in — Party API (max 4), Friends, Chat channels, Guild via Groups API

## Deployment Tiers (VPS + k3s, all open-source $0 license)

> **⚠️ COST AND TIER CCU FIGURES ARE STILL ESTIMATES.** Costs below are planning
> figures and no VPS-hardware load test has been run. Do not size a launch on the
> tier rows. What *has* been measured is **bandwidth per client** and, since I1,
> **tick p99 per level on one container shape**, below; the per-server player ceiling
> is currently **unknown**.

**Measured per-game-server readings** (separate-host load run I1,
`backend/docs/measurements/2026-12-10-load-i1.md`, 2026-12-14, develop @ `7f3ded9`,
sealed, `cluster` mix with 300 enemies, one **1-vCPU / 256 MiB container** on an
`m7i-flex.large` host that also runs other stacks, generator on its own host; three
runs per level, run ids `i1-20261210-p<level>-r1..r3`):

| Metric | Measured | Notes |
|--------|----------|-------|
| Base-tick p99 (median of 3, 60 Hz budget 16.67 ms) | **0.99 ms at 25**, **2.42 at 50**, **7.36 at 100**, **9.37 at 125**, **18.38 at 150**, **24.05 at 200** | `i1-20261210-p025…p200`. Passes the proposed `< 8.33 ms` gate up to 100 and the full 16.67 ms budget up to 125. At 200 the container is CFS-throttled in 48% of periods: quota-bound. **Bounds this container shape, not the code.** |
| Downstream bandwidth | **29.0 KB/s per client at 25 players** (the declared mix), **58.3 at 100**, **91.3 at 200** | `i1-20261210-p025`, `p100`, `p200`. Passes ADR-7's `< 50 KB/s` at 25 and 50 (39.4) players, fails from 100 on this mix. The older 45.9 KB/s at 200 (`cb31656`, 2026-08-07) was a different build and mix and is superseded |
| Wire encoding | Protobuf + entity-type enum + id interning | **81% smaller than the original JSON** |
| Memory (256 MiB container, sealed, AI on) | working set **76 MiB at 25**, **105 at 100**, **162 at 200** players; idle ~17-28 MiB | `i1-20261210-p025`, `p100`, `p200`, `c0-idle-r1`. Never OOM-killed |
| **Players per game server** | **UNKNOWN** | ⛔ see below — I1 brackets one container shape, it is not a ceiling |

> ### ⛔ The per-server player ceiling is currently unknown
>
> An earlier revision of this table said **150**. That figure is **stale**: it was
> measured before Protobuf, the entity-type enum and id interning — three changes
> that removed 81% of the wire and with it the constraint that produced it. **Do
> not quote 150 as the current ceiling.**
>
> **What changed (2026-12-14, run I1):** the load generator now runs on its own host
> in the server's VPC, so tick p99 is no longer measured with the generator on the
> server's CPU (the old co-located readings swung **3.3×**: 67.4–70.8 ms quiet,
> 224.7–240.6 ms with a deploy sharing the host, and stay lower bounds of unknown
> tightness). The first bracket is in the table above: last pass 100 / first fail 125
> at 8.33 ms and last pass 125 / first fail 150 at 16.67 ms, for **one** 1-vCPU
> container, three runs per level.
>
> **Why it is still not a ceiling (ADR-7):** that bracket is about a 1-vCPU quota on a
> burstable host shared with other stacks, under synthetic bots that never attack. What
> the code does with more CPU, on a dedicated host, or under real combat is not
> measured, and the 100-player result is 56% above the earlier single D1 run for a
> reason the record cannot attribute. **Do not quote 100 or 125 as a capacity.**
>
> **Next:** other container CPU shapes, a server host with no co-tenant stack and an
> A/B of the pre- and post-engine-hooks images. Tracked in
> [ADR-7](backend/docs/ARCHITECTURE-DECISIONS.md).
>
> **Which limit binds depends on the mix.** On the I1 mix (300 enemies inside every
> player's AOI) bandwidth already fails the `< 50 KB/s` threshold at 100 players, where
> tick p99 still passes the 8.33 ms gate; at 200 players the CPU quota binds the tick.

| Tier | Cost/mo ⚠️ | Setup | CCU ⚠️ |
|------|---------|-------|-----|
| Dev/Alpha | $40-60 | 1 VPS all-in-one, pg_dump daily | <200 |
| Beta | $80-150 | 2 VPS (app+DB), CDN, Grafana | 200-500 |
| Soft Launch | $200-400 | 3 VPS (Nakama+GW, game servers, DB), Redis dedicated | 500-2000 |
| Growth | $400-1000+ | Multi-node k3s, managed DB optional, Redis Sentinel | 2000-5000+ |

The **"game servers implied" column has been removed.** It divided tier CCU by
150, so it propagated a stale ceiling into the one place someone sizing a fleet
would actually read. It can come back when there is a ceiling worth dividing by.

## Tech Stack Reference

| Component | Technology |
|-----------|-----------|
| Game Backend | Nakama (Go) |
| Game Servers | C# .NET 10 (NativeAOT) |
| Gateway | Custom Go binary |
| Orchestration | k3s + Agones |
| Database / Cache | PostgreSQL / Redis |
| Client | Unity 6 (6000.3.9f1) with DOTS |
| Realtime Transport | KCP/UDP to game servers (only); TCP (+TLS) to the gateway |
| Serialization | Protobuf / FlatBuffers (target) |
| Monitoring | Grafana Cloud free + Prometheus |
| CI/CD | GitHub Actions |
