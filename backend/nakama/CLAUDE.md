# Nakama Module — Agent Instructions

**Role**: Nakama Engineer (`agent-nakama`)
**Module**: `github.com/duycuong/rpg-mmo/nakama`
**Depends on**: `shared`

## Responsibilities

This module contains Nakama Go runtime plugins. All code runs inside Nakama process as registered hooks and RPCs.

### 1. Authentication (Drawio Page 2)
- Device auth (first login — auto-create account)
- Email auth (link after device)
- Social auth (Google, Apple, Facebook — progressive)
- Session token (JWT) + refresh token flow
- Account creation and validation against PostgreSQL (meta)

### 2. Economy & Transactions (Drawio Page 5)
- **Implemented as economy v1 (ADR-34), 2026-11-26** — packages `econ/` (contract), `catalog/`,
  `ledger/`, `admin/`, `purchase/`, `economy/reward_v2.go`; contract in `docs/API.md` →
  *Economy v1*, rationale in `docs/DESIGN.md`. Nakama owns **account-held** currencies only;
  character currencies and items are the game server's (handed over through `deliveries`).
  Every account change goes through `ledger.Apply` (receipt + `economy_state` + wallet in one
  `MultiUpdate`). The bullets below are the original target sketch.
- `BuyItem` RPC: rate limit check -> idempotency guard -> BEGIN TX -> check balance -> deduct + add -> COMMIT
- Atomic transactions with idempotency_key guard
- Wallet operations: credit, debit, balance check
- Inventory: add item, remove item, list items
- XADD `inventory_changed` to Redis Streams after transaction
- Rollback on insufficient funds / out-of-stock

### 3. Reward Granting (Internal RPC)
- Internal RPC endpoint for GameServer to grant rewards
- Signed request verification (not exposed externally)
- Credit currency + items after combat/dungeon clear
- Submit scores to leaderboard

### 4. Leaderboard (Drawio Page 5)
- Nakama sorted set operations — O(log N) ranking
- Write score record (kills, level, clear_time)
- Query rankings (top N, player rank, around-me)
- Season management: archive + reset + reward distribution
- XADD `season_ended` to Redis Streams

### 5. Social Features (Drawio Page 7)
- **Party**: IMPLEMENTED 2026-09-12, but **not** as the realtime API this line used to
  describe. `social/` ships four storage-backed RPCs -- `party_create`, `party_join`,
  `party_leave`, `party_get` -- cap 4, held by a version check rather than a read. The
  realtime names that stood here (`CreateParty`, `InvitePartyMember`, `AcceptPartyMember`,
  `SendPartyData`) are Nakama **socket** Party API concepts and were rejected for two
  reasons: this client has no Nakama socket (its two realtime sockets go to the gateway and
  the game server, ADR-3), and the **gateway** must be able to ask "is this user in that
  party" over `runtime.http_key` before allocating a dungeon instance (ADR-26 decision 3),
  which realtime party state cannot answer. Ready-check is not built.
- **Friends, guild, chat, moderation, matchmaking: IMPLEMENTED and wired in `main.go` on
  2026-12-22 (ADR-37)**, in packages `friends/`, `guild/`, `chat/`, `moderation/` and
  `matchmaking/`. Contract: `docs/API.md` → *Social, moderation and matchmaking (ADR-37)*;
  rationale and limitations: `docs/DESIGN.md` (2026-12-22); operator steps: `docs/RUNBOOK.md`
  → *Moderation operations*. Rules to keep:
  - **Everything is per game** (`gamectx.Scoped`): friend edges, guilds (Nakama groups with
    metadata `game`), chat rooms, tickets and matches. Only the **account ban** is stack-wide.
  - **Clients use the RPCs, not Nakama's own friend and group APIs**: the direct APIs are
    refused by before-hooks (code 7). `friends` and `guild` own those hooks.
  - **One before-hook per Nakama API.** Never register a second hook for an API another
    package owns. The storage hooks belong to `ledger`, which composes
    `econ.IsSystemCollection`, `moderation.IsProtectedCollection`, `guild.IsGuildCollection`
    and its own list of the server-written social collections (`friend`, `mm_ticket`,
    `match`, `whisper_room`, `party`, `party_member`); add a new server-owned collection
    there, not in a new hook. A client can create an object it owns in any collection, so
    every collection the server writes for a user must be listed. `characters` and `player`
    are deliberately not guarded.
  - **Chat has no RPC.** The client uses Nakama's realtime socket for chat; the hooks do the
    work (mute/ban, room checks on every send, rate limit, 200 UTF-16 unit limit, word
    filter). `DIRECT_MESSAGE` joins are always refused; whispers are per-game rooms
    `w.<sha256(game|lo|hi)>`. `StatusFollow` is filtered to the caller's friends.
  - **Moderation RPCs are server-only** (`runtime.http_key`); `report_player` is the only
    client RPC. Gates (`gateway_token`, `moderation_check`, matchmaker ticket) read
    storage uncached; only the chat path uses the 10 s `moderation.Cache`.
  - **Matchmaking** runs on Nakama's matchmaker with a processor and `match_get`; Nakama's
    party-matchmaker and match messages are disabled, and `main.go` disables realtime
    `PartyCreate`/`PartyJoin` (the storage party is the only party). Content comes from
    `MATCHMAKING_CONTENT` (none built in).
  - Not done: a real map catalog for zone rooms (`nil`, any well-formed map id), per-game
    word lists (default list only), a client RPC to read a missed match record, presence
    beyond the filtered `StatusFollow`.

### 6. Matchmaking
- Implemented (see section 5): solo and party-leader tickets, player-count packing, match
  record + `match_get` for the gateway. Skill-based or level-based filtering is not built.

### 7. Notifications
- Push notifications for friend requests, party invites, rewards
- WebSocket real-time notifications
- Notification persistence and read tracking

## Key Design Constraints
- All code = Nakama Go plugin hooks (InitModule pattern)
- Economy = ALWAYS atomic DB transactions
- Rewards from GameServer (C# .NET 10) = internal RPC only (signed, no external network)
- Rate limiting on all client-facing RPCs
- All storage uses Nakama Storage Engine or direct PostgreSQL

## Integration Points
- **With Gateway**: JWT shared secret (Gateway verifies locally, no roundtrip to Nakama)
- **With GameServer (C# .NET 10)**: Internal RPC for reward granting (signed). The game server is now `backend/gameserver-dotnet/` (C# .NET 10), replacing the original Go binary. Wire protocol unchanged.
- **With Redis**: Streams for cross-service events (inventory_changed, season_ended)
- **With PostgreSQL (meta)**: accounts, storage, leaderboard data

## Documentation Requirements
- `docs/README.md` — Module overview, how to build plugin, how to deploy to Nakama
- `docs/API.md` — All RPCs with request/response, all hooks registered
- `docs/DESIGN.md` — Transaction safety, idempotency, rate limiting decisions
- `docs/RUNBOOK.md` — Deploy plugin, rollback, debug economy issues
- `CHANGELOG.md` — Every change logged

## File Structure Target
```
nakama/
  go.mod
  CLAUDE.md
  CHANGELOG.md
  docs/
    README.md
    API.md
    DESIGN.md
    RUNBOOK.md
  main.go              # InitModule — register all hooks/RPCs
  econ/ catalog/ ledger/ admin/ purchase/ internal/nkfake/   # economy v1 (ADR-34) — as built
  auth/
    auth.go            # device, email, social handlers
    session.go         # token management
  economy/
    transaction.go     # BuyItem, atomic TX
    wallet.go          # credit, debit, balance
    inventory.go       # item operations
    idempotency.go     # duplicate guard
  leaderboard/
    leaderboard.go     # write score, query ranking
    season.go          # archive, reset, rewards
  social/
    party.go           # Party as storage-backed RPCs (NOT the realtime Party API -- see above)
  friends/ guild/ chat/ moderation/ matchmaking/   # ADR-37 social surface — as built, wired in main.go
  notification/
    notification.go    # Push + WS notifications
  internal/
    rpc_reward.go      # Internal RPC for GameServer rewards
    rpc_verify.go      # Signature verification
```
