# Nakama Module — API Reference

## RPCs

### `gateway_token`

Issues a realtime session token (HS256 JWT) that the Gateway verifies locally.

- **Auth**: required (Nakama session). Unauthenticated callers get code `16`.
- **Registered in**: `main.go` → `auth.GatewayTokenRPC`

Request payload (optional, may be an empty string):

```json
{ "server_id": "map_01-abc", "character_id": "5f0c…-uuid", "game_id": "foo" }
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `server_id` | string | no | Pins the token to a specific game server instance. Omitted → the `sid` claim is not emitted. |
| `character_id` | string | no | ADR-31. Roster character this realtime session plays. Must be in the caller's own roster (`character_list`) for the session game, checked by `character.Owns` in `Scoped(game, "characters")` — `characters` for `cuvara`, `<game>.characters` for any other game, with no fallback to `characters`; otherwise code `5` `character not found` (same answer for "not yours" and "does not exist"). Emitted as the `cid` claim, which the gateway copies into the join token. Omitted → no `cid` claim → the account's default character (protocol 2 behaviour). |
| `game_id` | string | no | ADR-33. Never selects the game: the game is the session variable `game` (absent = `cuvara`). When supplied it must equal that session game, otherwise code `7` `game_id does not match the session game`. Omitting it is the normal case. |

The game is resolved by `gamectx.GameFromContext` (see *Game identity* below)
before the roster check. For a non-default game the RPC also creates the
caller's `<game>.player`/`profile` record if it is missing (same record and
rules as the after-authenticate hooks), so an account that predates the game
gets its profile on its first token.

Response payload:

```json
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.…",
  "user_id": "3f9c…",
  "expires_in": 3600,
  "character_id": "5f0c…-uuid",
  "game_id": "foo"
}
```

| Field | Type | Description |
|-------|------|-------------|
| `token` | string | HS256 JWT, signed with the Gateway's shared secret |
| `user_id` | string | Nakama user ID, equal to the token's `sub` claim |
| `expires_in` | int | Token lifetime in seconds (`constants.SessionTTL`, 3600) |
| `character_id` | string | Echo of the `cid` claim; omitted for the default character |
| `game_id` | string | ADR-33. Echo of the `gid` claim; omitted for the default game `cuvara` |

Token claims (produced by `shared/jwt`, consumed by `gateway/session`):

| Claim | Source | Description |
|-------|--------|-------------|
| `sub` | Nakama user ID | Read by `session.VerifyClientJWT` |
| `sid` | request `server_id` | Optional, omitted when empty |
| `cid` | request `character_id` (ownership-checked) | Optional (ADR-31), omitted when empty = default character. The gateway copies it into the join token; the game server echoes it in `JoinTokenResponse.character_id` |
| `gid` | session var `game` (allow-listed) | Optional (ADR-33), minted through `shared/jwt` `SignWithGame`; **omitted for `cuvara`**, so a default-game token is byte-for-byte the pre-ADR-33 shape. `Claims.Game()` reads absent as `cuvara` |
| `iat` | now | Issued-at, Unix seconds |
| `exp` | now + TTL | Expiry, Unix seconds; `jwt.Verify` rejects expired tokens |

Errors:

| Code | Message | Cause |
|------|---------|-------|
| 16 | `unauthenticated` | No user ID in the request context |
| 3 | `invalid payload` | Payload is not valid JSON |
| 3 | `game not allowed` | The session game is not in `GAMES` (or not a valid game id) |
| 7 | `game_id does not match the session game` | Request `game_id` differs from the session var `game` |
| 5 | `character not found` | `character_id` is not in the caller's roster (the game's own roster for a non-default game) |
| 13 | `internal error` | Signing, marshalling, roster-read or profile-write failure, or an invalid `GAMES` value (logged server-side) |

### `character_list`, `character_create`, `character_delete` (ADR-31)

The character roster. Nakama owns the roster (id, slot, name, created); the game server owns
each character's state, bag and equipment in the game-state DB, keyed by the id minted here
(ADR-1, ADR-31). The plugin makes no outbound call: deleting a character does **not** touch
its game-state rows.

- **Auth**: client session required for all three (code `16` otherwise; a
  `runtime.http_key` call has no subject).
- **Registered in**: `main.go` → `character.ListRPC`, `character.CreateRPC`, `character.DeleteRPC`.
- **Game**: the session var `game` (absent = `cuvara`), resolved after the rate limit and
  before the payload is read. The RPCs take no `game_id`. See *Game identity* below.
- **Storage**: collection `Scoped(game, "characters")` — `characters` for `cuvara`,
  `<game>.characters` for any other game — key `roster`, owner = the user; one object per
  user per game holding the whole roster, permission read `1` (owner), write `0` (only these
  RPCs). A character belongs to exactly one game's roster; nothing reads another game's
  collection. Every mutation is a version-checked write retried up to 5 times, so two
  concurrent creates cannot exceed the slot cap or share a slot.

**Placeholder limits (pending design, ADR-31 "Consequences")** — `character/character.go`:

| Constant | Placeholder value |
|----------|-------------------|
| `MaxCharacterSlots` | 4 |
| `NameMinLength` / `NameMaxLength` | 3 / 16 (bytes; ASCII alphabet) |
| `NamePatternPlaceholder` | `^[A-Za-z0-9_]+$` (no uniqueness, no localisation, no profanity filter) |

`character_list` — no payload. Response:

```json
{ "characters": [ { "id": "5f0c…", "slot": 0, "name": "Arthas", "created_at": 1700000000 } ], "max_slots": 4 }
```

Characters are ordered by slot; `characters` is `[]` (never `null`) for an empty roster.

`character_create` — payload `{ "name": "Arthas", "slot": 2 }`; `slot` optional (absent or
negative = lowest free slot). Response `{ "character": { "id", "slot", "name", "created_at" } }`.
`id` is a random UUID v4.

`character_delete` — payload `{ "character_id": "5f0c…" }`. Response
`{ "character_id": "5f0c…", "deleted": true }`.

Errors:

| Code | Message | Cause |
|------|---------|-------|
| 16 | `unauthenticated` | No client session |
| 3 | `invalid payload` | Payload missing (create) or not valid JSON |
| 3 | `invalid character name` | Name fails the placeholder rule |
| 3 | `invalid character slot` | `slot >= max_slots` |
| 3 | `character_id is required` | Delete without an id |
| 9 | `character roster is full` | Already `max_slots` characters |
| 9 | `character slot is taken` | Requested slot already used |
| 5 | `character not found` | Delete of an id not in the caller's roster |
| 10 | `roster is being modified concurrently, retry` | All 5 version-checked attempts lost (retryable) |
| 8 | `rate limited` | See rate limits below |
| 3 | `game not allowed` | The session game is not in `GAMES` |
| 13 | `internal error` | Storage failure, or an invalid `GAMES` value (detail logged, not returned) |

Rate limits (per user, in-process — same multi-instance caveat as `gateway_token`):

| Bucket | RPCs | Rate | Burst |
|--------|------|------|-------|
| roster write | `character_create` + `character_delete` (shared) | 0.2/s | 5 |
| roster read | `character_list` | 1/s | 10 |

Client end (follow-up, `client-integration`): a character-select screen calling these three,
then `gateway_token` with `character_id`, then `EnterWorldRequest.character_id` (optional;
if sent it must equal the token's `cid`, else the gateway answers `character_mismatch`).

### `reward_kills`

> This section is **v1** (`kills`). v2 (`kills_by_type`, resolved through the
> catalog reward tables) extends it without changing anything below; see
> *Economy v1 (ADR-34)* → `reward_kills` v2.

Grants gold **and** leaderboard score for a batch of kills in one call,
**exactly once per `batch_id`**. This is the RPC the game server uses; it
replaced the per-kill `reward_kill` + `submit_kill` pair, which cost 2 HTTP
requests and 2 separate meta-DB transactions per mob kill (rpg-mmo-server#233).

- **Auth**: **server-only** — `runtime.http_key` (server-to-server). A call
  carrying a Nakama client session (user id / session id / session expiry in
  the request context) is rejected with code `7` (`PERMISSION_DENIED`, HTTP
  403) **before the payload is parsed** and before any wallet or leaderboard
  write. Enforced by `economy.requireServerCaller`, which delegates to
  `econ.RequireServerCaller` (shared by every economy v1 server-only RPC).
- **Registered in**: `main.go` → `economy.RewardKillsRPC`

> ⚠️ **`runtime.http_key` is a static, never-expiring bearer secret, and it travels
> in the URL QUERY STRING** — `POST /v2/rpc/reward_kills?http_key=…`, both as Nakama
> requires it and as `GameServer/Nakama/NakamaClient.cs` sends it.
>
> Two consequences worth stating rather than discovering (ADR-24):
>
> 1. **Left at Nakama's published default it authenticates.** Measured on the live
>    stack: no key → `401 "Auth token or HTTP key required"`; a wrong key → `401
>    "HTTP key invalid"`; `defaulthttpkey` → `400 "user_id is required"`, i.e. past
>    auth and into the handler. Anyone who can reach `:7350` could grant rewards.
>    CD now refuses to deploy an environment whose `NAKAMA_HTTP_KEY` is unset or
>    default — it previously never wrote the variable at all, so every deployed
>    environment ran the default.
> 2. **A query-string credential survives TLS into logs.** Making the hop
>    confidential (ADR-24) stops it being read off the wire; it does not stop it
>    appearing in Nakama's own access logs or any future proxy's. That is an
>    upstream API shape, not something this repo can change.

Request payload:

```json
{ "game_id": "foo", "user_id": "3f9c…", "kills": 3, "map_id": "map_01", "batch_id": "9c41…" }
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `game_id` | string | no | ADR-33. The game the kills belong to; absent = `cuvara`. Must be in `GAMES` (code `3`). Selects the wallet currency `Scoped(game, "gold")`, the receipt collection `Scoped(game, "reward_receipts")` and the board `Scoped(game, "kills_alltime")`. The game server fills it from `GAMESERVER_GAME_ID` |
| `user_id` | string | yes | Nakama user id of the killer |
| `kills` | int | yes | 1..1000 (`MaxKillsPerBatch`). Out of range → code `11`, nothing granted; the caller splits |
| `map_id` | string | no | Recorded in the wallet metadata and the receipt |
| `batch_id` | string | **yes** | **Idempotency key.** Must be stable across every retry of the same batch. A `batch_id` already granted is replayed from its receipt with no second wallet change |

Response payload:

```json
{ "success": true, "status": "granted", "replayed": false, "gold": 30, "balance": 480, "score": 41, "rank": 2 }
```

| Field | Type | Description |
|-------|------|-------------|
| `success` | bool | Always `true` on 2xx |
| `status` | string | `granted` — gold and score committed. `partial` — gold committed, leaderboard write failed; **resend the same `batch_id`**, the replay retries only the leaderboard |
| `replayed` | bool | `true` when this `batch_id` had already been granted by an earlier call; the wallet was not touched again |
| `gold` | int | Gold granted for this batch (`GoldPerKill × kills`) — on the original call and on replays |
| `balance` | int | Wallet balance of the game's currency key (`gold`, or `<game>.gold`) after the grant; present only on the call that performed it |
| `score`, `rank` | int | Leaderboard state; `0` with `status: partial` |
| `leaderboard_error` | string | Set with `status: partial` |

**Wallet ledger metadata**: `source: "enemy_kills"`, `kills`, `map_id`,
`batch_id`, plus `game_id` for a non-default game (omitted for `cuvara`, so its
ledger rows are unchanged).

**Exactly-once mechanics.** The wallet update and a receipt
(storage collection `Scoped(game, "reward_receipts")`, key = `batch_id`,
owner = `user_id`, permissions read 0 / write 0) are committed in one transaction via
`nk.MultiUpdate`, with the receipt written create-only (`version: "*"`). A
resent `batch_id` finds the receipt and is answered as a replay; two duplicates
racing past the lookup both reach `MultiUpdate`, the loser fails the version
check, its whole transaction (wallet included) rolls back, and it is answered
as a replay too. The leaderboard increment is **not** in that transaction
(Nakama's `MultiUpdate` does not cover leaderboards): its outcome is recorded
in the receipt afterwards (`leaderboard_done`), which is what lets a replay
retry only the leaderboard. If that receipt update itself fails after the
score landed, a later replay increments the score once more — bounded score
drift on a double fault is the accepted cost (ADR-6); it is logged as
`receipt update failed for batch …`.

**Error contract — load-bearing for the caller's retry policy.** An error
(non-2xx) is returned **only when nothing was granted by this call**, so any
error — and any timeout — may be answered by resending the **same**
`batch_id`. Never mint a new id for a retry: that is the one way to grant
twice.

| Code | Message | Cause |
|------|---------|-------|
| 7 | `server-only rpc` | Caller is a client session, not `runtime.http_key`; nothing granted, do not retry |
| 3 | `invalid payload` / `user_id is required` / `batch_id is required` | Malformed request; nothing granted |
| 11 | `kills must be in 1..1000` | `OUT_OF_RANGE` (`CodeKillsOutOfRange`); nothing granted. Split the batch — each part under a **new** id, since this one never reached the wallet |
| 3 | `game not allowed` | `game_id` not in `GAMES` (checked after the payload checks, before the receipt lookup); nothing granted, do not retry until `GAMES` is fixed |
| 13 | `receipt lookup failed: …` / `wallet update failed: …` | Storage or transaction failure; nothing granted, safe to resend the same id |
| 13 | `internal error` | Invalid `GAMES` value at request time (logged); nothing granted |

**Receipt retention.** One receipt per granted batch, i.e. one per killer per
game-server flush that carried kills (a 3s flush ≈ ≤1,200 rows per grinding
player per hour, a few hundred bytes each). Nothing prunes them yet; they are
the audit trail for a disputed grant (`SELECT` on storage collection
`reward_receipts`, or `<game>.reward_receipts` for a non-default game, or the Console's Storage page). A retention job is a
follow-up, not a blocker at current scale.

### `reward_kill`, `submit_kill` (legacy per-kill pair)

Still registered for compatibility; the game server no longer calls them. Each
grants one kill's gold (`reward_kill`) or one leaderboard point (`submit_kill`)
per HTTP call — the per-kill amplification `reward_kills` exists to remove. New
callers should use `reward_kills`.

Both are **server-only** under the same guard as `reward_kills`: a client
session gets code `7` `server-only rpc` before the payload is read.

Request payloads:

```json
{ "game_id": "foo", "user_id": "3f9c…", "victim_id": "mob_17", "map_id": "map_01" }
{ "game_id": "foo", "user_id": "3f9c…" }
```

`game_id` is optional on both (ADR-33), absent = `cuvara`, and must be in
`GAMES` (code `3`; an invalid `GAMES` answers code `13` `internal error`). It is
checked after `user_id` and before any write. `reward_kill` credits
`Scoped(game, "gold")` and adds `game_id` to the ledger metadata for a
non-default game; `submit_kill` writes `Scoped(game, "kills_alltime")`, so a
non-default game never touches `kills_alltime`.

### `get_leaderboard`

Returns the top 10 of the game's kills board as
`{ "leaderboard_id": …, "records": [{ "rank", "user_id", "username", "score" }] }`.
`leaderboard_id` is the board read: `kills_alltime` for `cuvara`,
`<game>.kills_alltime` for any other game. The game is the session var `game`;
the RPC takes no `game_id`, so an `http_key` call (no session) reads
`kills_alltime`. A session game not in `GAMES` gets code `3` before any read;
an invalid `GAMES` gets code `13`.
Read-only, so it carries no caller guard: callable with `http_key` or by a
client session. Every kills board is **authoritative** — records can be
written only by the runtime (the server-only RPCs above); a client's own
`WriteLeaderboardRecord` against it is refused by Nakama. Clients may still
*read* it through Nakama's own REST API.

### `party_create`, `party_join`, `party_leave`, `party_get`

Storage-backed party, capped at **4 members** (`social.MaxPartyMembers`). Not
Nakama's realtime/socket Party API — see `DESIGN.md` for why.

- **Registered in**: `main.go` → `social.PartyCreateRPC` / `PartyJoinRPC` /
  `PartyLeaveRPC` / `PartyGetRPC`
- **Auth**: `party_create`, `party_join` and `party_leave` require a Nakama
  client session; a `http_key` caller has no subject and gets code `16`.
  **`party_get` accepts both** — the gateway calls it server-to-server to
  verify party membership before allocating a dungeon instance.

- **Game** (ADR-33): `party_create` and `party_leave` use the session var
  `game`. `party_join` and `party_get` resolve it through
  `gamectx.GameFromContext` after the `party_id` check: with a client session
  the session var decides and a differing `game_id` is refused with code `7`;
  without a session (the gateway's `http_key` call to `party_get`) the payload
  `game_id` selects the game, absent = `cuvara`. The gateway fills it from the
  session's latched `gid`. Every party RPC reads and writes only that game's
  collections, so a party cannot span games.

Request payload — `party_join` and `party_get` only (`party_create` and
`party_leave` act on the caller and take no payload):

```json
{ "party_id": "8f14e45fceea167a5a36dedd4bea2543", "game_id": "foo" }
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `party_id` | string | yes | Party to join or read |
| `game_id` | string | no | Selects the game only without a session (absent = `cuvara`); with a session it must equal the session game. Must be in `GAMES` |

Response payload (all four RPCs share it):

```json
{
  "party_id": "8f14e45fceea167a5a36dedd4bea2543",
  "leader_id": "3f9c…",
  "members": ["3f9c…", "a71b…"],
  "member_count": 2,
  "max_members": 4,
  "created_at": 1785801600,
  "updated_at": 1785801742
}
```

| Field | Type | Description |
|-------|------|-------------|
| `party_id` | string | 128-bit hex id. **Empty** when the call left the caller in no party — i.e. the last member leaving, which deletes the party. |
| `leader_id` | string | Always one of `members` |
| `members` | string[] | Join order, leader first at creation. Order is load-bearing: leadership transfers to `members[0]` after the leader is removed. |
| `member_count` | int | `len(members)` |
| `max_members` | int | Always `MaxPartyMembers` (4), so a client can render "3/4" without hardcoding the cap |

Behaviour:

| RPC | Effect |
|-----|--------|
| `party_create` | Caller becomes leader of a new party of one. Fails if the caller is already in a party. |
| `party_join` | Adds the caller. The 5th member is refused with code `9`. Re-joining the party you are already in is **idempotent success**, so a client retrying after a timeout is not told "already in a party" about itself. |
| `party_leave` | Removes the caller. Leader leaving transfers leadership to `members[0]`; last member leaving **deletes** the party. |
| `party_get` | Reads leader + members. The gateway's check is `GetParty(...).IsMember(userID)`. |

Errors:

| Code | Message | Cause |
|------|---------|-------|
| 16 | `unauthenticated` | No user id in the context. Mutations only; `party_get` never returns it. |
| 3 | `invalid payload` | Payload is not valid JSON |
| 3 | `party_id is required` | `party_id` missing or empty on `party_join` / `party_get` |
| 5 | `party not found` | No party under that id. Normal for a stale id: a party is deleted when its last member leaves. |
| 9 | `party is full` | Join would exceed `MaxPartyMembers`. `FAILED_PRECONDITION`, not `RESOURCE_EXHAUSTED`: it is a game rule and retrying cannot help. |
| 9 | `already in a party` | Caller is in a **different** party. Call `party_leave` first — the join does **not** move you silently. |
| 9 | `not in a party` | `party_leave` with no membership |
| 10 | `party is being modified concurrently, retry` | 5 optimistic-concurrency attempts all lost the version check. The **one** party error worth retrying. |
| 8 | `rate limited` | Mutation rate limit (below). `party_get` is not limited. |
| 3 | `game not allowed` | The resolved game is not in `GAMES`; refused before any storage access |
| 7 | `game_id does not match the session game` | `party_join` / `party_get` from a client session with a `game_id` other than the session var |
| 13 | `internal error` | Storage failure, or an invalid `GAMES` value. Detail is logged, never returned. |

Storage records:

| Property | Party | Membership index |
|----------|-------|------------------|
| Collection | `Scoped(game, "party")`: `party` (`cuvara`), `<game>.party` | `Scoped(game, "party_member")`: `party_member` (`cuvara`), `<game>.party_member` |
| Key | party id | `current` (one per user per game — the fixed key is what makes the create-only write enforce one party per user in each game) |
| Owner | **system** (empty user id) | the member |
| Permission read | `0` | `1` (owner may read "which party am I in" without an RPC) |
| Permission write | `0` | `0` |

Both records are written in **one `nk.MultiUpdate`** per mutation, so the party
and its reverse index can never disagree.

### `party` mutation rate limit

| Limit | Value | Key |
|-------|-------|-----|
| Sustained | `PartyWriteRatePerSec` = 0.5/s (one per 2s) | authenticated user id |
| Burst | `PartyWriteBurst` = 10 | authenticated user id |

One bucket shared by `party_create`, `party_join` and `party_leave`, because
the abuse shape is a create/leave or join/leave loop and per-RPC buckets would
let it run at the sum of the limits. Same per-process caveat as `gateway_token`.

`party_get` is deliberately **not** limited: the gateway's calls carry no user
id to key a bucket on, and keying them all to the empty string would let one
player's joins throttle the whole cluster's dungeon allocations.

## Economy v1 (ADR-34)

> **Contract**, fixed 2026-11-26 for the `economy-core` work (ADR-34 in
> `backend/docs/ARCHITECTURE-DECISIONS.md`). Every name, payload, error and
> collection below is declared in package `econ` (`backend/nakama/econ/`);
> the two change together. The handlers live in `catalog/`, `ledger/`,
> `admin/`, `purchase/` and `economy/` (reward_kills v2). The game server
> (`gs-catalog`, `gs-economy`) and the hub (`hub-economy`) build on this part.
>
> **Registered in**: `main.go` registers every RPC below (the `econ.RPC*` names) and
> both storage before-hooks, and sets `ledger.CatalogSource = catalog.Load` before any
> RPC is served.

### Summary

| RPC | Caller | Rate limit | Purpose |
|-----|--------|------------|---------|
| `admin_catalog_publish` | server only (`http_key`) | — | Validate and publish one catalog document per game |
| `catalog_get` | client session **or** server | session: 1/s, burst 10 per user | Read the current (or a history) catalog version |
| `economy_apply` | server only | — | Apply an account-side changeset exactly once |
| `admin_wallet_adjust` | server only | — | Operator wallet change with an `admin_audit` record |
| `admin_deliver` | server only | — | Operator grant of character-held resources (a delivery) |
| `delivery_list_pending` | server only | — | Game server lists a user's pending deliveries |
| `delivery_ack` | server only | — | Game server marks a delivery applied |
| `admin_ledger_list` | server only | — | Page a user's wallet ledger for one game |
| `admin_purchase_list` | server only | — | Page the purchase records of one game |
| `admin_player_search` | server only | — | Exact-match player lookup (user id or username) for the admin console, with the roster of one game |
| `purchase_validate` | client session **only** | 1/s, burst 5 per user | Validate a store receipt and grant its bundle exactly once |
| `reward_kills` (v2) | server only | — | Kill rewards by mob type through the catalog; v1 still accepted |

"Server only" means `econ.RequireServerCaller` runs **first, before the payload
is parsed**: a call carrying a client session (user id, session id or session
expiry in the context) gets code `7` `server-only rpc` and nothing is read or
written. The operator RPCs are called by the hub, the others by the game
server, both over `runtime.http_key` (see the warning under `reward_kills`).

### Common rules

- **Game.** Every request takes an optional `game_id` (ADR-33). Server callers:
  the payload selects the game (absent = `cuvara`). Session callers: the
  session var `game`; a differing `game_id` is code `7` `game_id does not match
  the session game`. Not in `GAMES` → code `3` `game not allowed`; an invalid
  `GAMES` → code `13` `internal error` (`econ.ResolveGame`). Every collection
  and every wallet currency key is `gamectx.Scoped(game, name)`: bare for
  `cuvara`, `<game>.<name>` otherwise. Payloads and responses always carry
  **unscoped** resource ids.
- **Errors.** A refusal is a Nakama runtime error whose message starts with a
  stable machine-readable **reason**, optionally followed by `: <detail>`, e.g.
  `insufficient_balance: gold`. Match on the code and the reason prefix, never
  on the detail. The full list is in *Refusal reasons* below.

  | Code | Name | Used for |
  |------|------|----------|
  | 3 | INVALID_ARGUMENT | malformed payload, bad or missing field, invalid catalog document |
  | 5 | NOT_FOUND | unknown character, delivery, product, catalog version |
  | 7 | PERMISSION_DENIED | server-only RPC called by a client, purchase of another user, client write to a system collection |
  | 8 | RESOURCE_EXHAUSTED | rate limit (`rate limited`) |
  | 9 | FAILED_PRECONDITION | negative balance, cap, unknown resource, wrong holder, operation id reused, catalog version conflict, publish rule refused |
  | 11 | OUT_OF_RANGE | too many entries, delta out of range, kills out of range |
  | 13 | INTERNAL | storage or wallet failure (`internal error`; the cause is logged, not returned) |

  A **replay is a success** (2xx with `replayed: true`), never code 6.
- **Error contract.** Every mutation RPC returns an error **only when it
  changed nothing**. Any error or timeout may be answered by resending the
  **same** operation id / delivery id / batch id / receipt; never mint a new id
  for a retry.
- **Ids.** Resource, table, vendor, offer and bundle ids: `^[a-z0-9_]{1,64}$`
  (the content id rule; `econ.ValidID`). Operation ids and delivery ids:
  `^[A-Za-z0-9_.:-]{1,128}$` (`econ.ValidOperationID`).
- **Changesets** (`entries`): 1 to 64 entries (`econ.MaxChangesetEntries`;
  more → `11 too_many_entries`), each `{resource_id, delta}` with a non-zero
  delta (`3 zero_delta: <id>`) and `|delta| <= 1e12` (`11 delta_out_of_range:
  <id>`), no resource id twice (`3 duplicate_resource: <id>`). An empty or
  missing list is `3 invalid_field: entries`.
- **Strings.** `reason` non-empty, at most 256 bytes; `actor` (operator RPCs)
  non-empty, at most 128 bytes; otherwise `3 invalid_field: <name>`.
- **Lists.** `limit` 1..100, absent or 0 = 50, anything else `3 invalid_field:
  limit`. `cursor` is opaque; an empty response cursor means the last page.
  Filtering happens within a page of the underlying Nakama list, so **a page
  may hold fewer than `limit` items (even none) and still return a cursor**:
  keep paging until the cursor is empty.
- **Times** are unix seconds.
- **Permissions.** Every economy object is written with permission read `0` and
  write `0`: clients can neither read nor write it through the storage API.
  System-owned objects use the system user (owner `""`).
- **Wallet ledger metadata** of every economy wallet update: `operation_id`,
  `reason`, `source`, `catalog_version`, plus `actor` (operator RPCs), `store`
  and `transaction_id` (purchases) and `game_id` (non-default game only).
  Every economy wallet update is written with the ledger on.

### Collections

Bare names (`econ.Collection*`), scoped per game with `gamectx.Scoped`.

| Collection | Owner | Key | Value | Write rule |
|------------|-------|-----|-------|------------|
| `economy_catalog` | system | `current` (latest) and `v<version>` (immutable history) | `CatalogDocument` | publish writes both in one `MultiUpdate`: `current` version-checked against what was read (`*` on the first publish), `v<n>` create-only |
| `economy_receipts` | user | operation id | `Receipt` | create-only, in the same `MultiUpdate` as the wallet change |
| `economy_state` | user | `state` | `EconomyState` `{last_operation_id, updated_at, applies}` | written by every apply with the version read (`*` when absent), in the same `MultiUpdate`: serialises concurrent applies for one user so caps and the no-negative rule hold |
| `admin_audit` | user (target) | operation id | `AuditRecord` | create-only, same `MultiUpdate` as wallet + receipt |
| `deliveries` | user | delivery id | `Delivery` | create-only; the ack is a version-checked update |
| `purchases` | system | `<store>.<transaction_id>` | `PurchaseRecord` | create-only, same `MultiUpdate` as wallet + receipt (+ delivery) |
| `reward_receipts` | user | batch id | reward receipt (see `reward_kills`) | unchanged; create-only with the wallet |

All seven are **system collections** (`econ.SystemCollections`): client storage
writes and deletes are refused by the before-hooks (below).

Stored records (JSON field names; Go types in `econ/records.go`):

```json
// economy_receipts/<operation_id>
{ "operation_id": "gs.kill.123", "user_id": "3f9c…", "reason": "vendor_buy",
  "catalog_version": 3, "catalog_version_applied": 4,
  "entries": [{"resource_id": "gold", "delta": -50}],
  "applied": [{"resource_id": "gold", "delta": -50}],
  "balances_after": {"gold": 430}, "source": "economy_apply", "actor": "", "created_at": 1795000000 }

// admin_audit/<operation_id>
{ "operation_id": "hub.adj.77", "user_id": "3f9c…", "actor": "ops@hub", "reason": "refund ticket 12",
  "entries": [{"resource_id": "gem", "delta": 100}],
  "before": {"gem": 0}, "after": {"gem": 100}, "created_at": 1795000000 }

// deliveries/<delivery_id>
{ "delivery_id": "hub.del.9", "user_id": "3f9c…", "character_id": "c-1",
  "entries": [{"resource_id": "iron_sword", "delta": 1}], "reason": "event prize", "actor": "ops@hub",
  "source": "admin", "catalog_version": 4, "state": "pending", "created_at": 1795000000,
  "acked_at": 0, "applied_character_id": "" }

// purchases/<store>.<transaction_id>   (system-owned)
{ "store": "apple", "transaction_id": "1000000123", "product_id": "com.x.gems_small",
  "bundle_id": "gems_small", "user_id": "3f9c…", "operation_id": "purchase.apple.1000000123",
  "account_entries": [{"resource_id": "gem", "delta": 100}], "balances_after": {"gem": 100},
  "delivery_id": "", "catalog_version": 4, "environment": "sandbox", "purchase_time": 1795000000,
  "created_at": 1795000001 }
```

### Catalog document

One versioned document per game (and per environment, i.e. per Nakama
stack). Stored envelope `CatalogDocument`:

```json
{ "version": 4, "hash": "<64 hex>", "published_at": 1795000000, "actor": "ops@hub",
  "reason": "add gems", "catalog": { … } }
```

`version` is 1, 2, 3…; **0 means nothing published**. `hash` is the lowercase
hex SHA-256 of the canonical catalog JSON (Go `encoding/json` of `econ.Catalog`:
struct field order, map keys sorted).

`catalog` (`econ.Catalog`):

```json
{
  "schema": "cuvara.economy-catalog/1",
  "default_locale": "en",
  "currencies": [{"id": "gold", "name": {"en": "Gold"}, "description": {"en": "…"},
                  "holder": "account", "kind": "soft", "cap": 0,
                  "icon": {"url": "https://cdn.example/…", "sha256": "<64 hex>", "width": 64, "height": 64},
                  "hud_visible": true, "deprecated": false}],
  "items": [{"id": "iron_sword", "name": {"en": "Iron Sword"}, "description": {"en": "…"},
             "slot": "weapon", "rarity": "uncommon", "stack_max": 1, "attack": 7, "defense": 0,
             "level_requirement": 5, "sell_value": [{"resource_id": "gold", "delta": 5}],
             "icon": {…}, "visual_key": "drop/iron_sword",
             "use_effect": {"type": "heal", "params": {"amount": 50}}, "deprecated": false}],
  "reward_tables": [{"id": "default", "mob_types": ["*"], "entries": [{"resource_id": "gold", "delta": 10}]}],
  "loot_tables": [{"id": "mob_default", "entity_type": "mob", "despawn_ticks": 3600,
                   "entries": [{"item_id": "wolf_pelt", "chance_permille": 600, "min": 1, "max": 2}]}],
  "vendors": [{"id": "blacksmith", "name": {"en": "Blacksmith"}, "offer_ids": ["buy_potion"]}],
  "offers": [{"id": "buy_potion", "name": {"en": "…"}, "cost": [{"resource_id": "gold", "delta": 50}],
              "give": [{"resource_id": "minor_health_potion", "delta": 1}], "level_requirement": 0}],
  "level_curve": {"resource_id": "experience", "thresholds": [0, 100, 250]},
  "bundles": [{"id": "gems_small", "name": {"en": "…"},
               "products": {"apple": "com.x.gems_small", "google": "gems_small", "steam": "1001", "fake": "gems_small"},
               "give": [{"resource_id": "gem", "delta": 100}]}]
}
```

| Field | Rule (checked by `admin_catalog_publish`) | Reason on failure |
|-------|-------------------------------------------|-------------------|
| `schema` | exactly `cuvara.economy-catalog/1` | `invalid_schema` |
| `default_locale` | non-empty | `invalid_locale` |
| every `id` | `^[a-z0-9_]{1,64}$` | `invalid_id: <path>` |
| ids | unique per kind, **and** unique across currencies + items together (a changeset `resource_id` names either) | `duplicate_id: <kind>.<id>` |
| `name` (required), `description` (optional) | a locale map holding `default_locale` with a non-empty value | `missing_default_locale: <kind>.<id>.<field>` |
| `currencies[].holder` | `account` or `character`; never changes once published | `invalid_holder` |
| `currencies[].kind` | `soft`, `premium` or `progression` | `invalid_kind` |
| `currencies[].cap` | `>= 0`, `0` = no cap | `invalid_cap` |
| `icon` (optional) | `http://` or `https://` url, 64 lowercase hex `sha256`, `width` and `height` 1..4096 | `invalid_asset_ref: <kind>.<id>.icon` |
| `items[].visual_key` (optional) | non-empty, at most 256 bytes of `[A-Za-z0-9_./-]` | `invalid_visual_key: items.<id>.visual_key` |
| `items[].use_effect` (optional) | `type` in `heal`, `apply_status`, `grant_changeset`; `params` free-form, except `grant_changeset`'s `params.entries` (a list of entries) must resolve | `invalid_use_effect` |
| `items[].stack_max` | `>= 1` | `invalid_stack_max` |
| `resource_id` of every entry in `sell_value`, `reward_tables`, `offers` (`cost`, `give`), `bundles`, `grant_changeset` | resolves to a currency or an item | `unresolved_reference: <path>=<id>` |
| entry deltas | non-zero; reward, offer cost, offer give, sell value and bundle deltas **positive** (a cost is an amount to take) | `invalid_delta: <path>` |
| `loot_tables[].entries[].item_id` | resolves to an item | `unresolved_reference` |
| `loot_tables[].entries[]` | `chance_permille` 1..1000, `1 <= min <= max` | `invalid_loot_entry` |
| `vendors[].offer_ids` | resolve to offers | `unresolved_reference` |
| `level_curve` (optional) | `resource_id` is a **character-held `progression`** currency; `thresholds` non-empty, start at 0, non-decreasing | `invalid_level_curve` |
| `reward_tables[].mob_types` | non-empty list of non-empty strings; a mob type in at most one table; `*` (the default table) at most once | `invalid_mob_type`, `duplicate_mob_type` |
| `bundles[].products` | at least one store; keys in `apple`, `google`, `steam`, `fake`; non-empty product ids; a (store, product id) pair in at most one bundle | `invalid_product` |
| whole document | canonical JSON at most 1 MiB (`econ.MaxCatalogBytes`) | `catalog_too_large` |

Deprecated entries stay valid references. `slot` and `rarity` are not checked by
Nakama in v1; the game server's content loader checks them when it loads the
catalog. Loot tables are **server-only** data (loot is a server-side roll):
`catalog_get` strips `loot_tables` for client sessions.

**Built-in default** (`econ.DefaultCatalog()`, version 0): one currency `gold`
(account, soft, no cap) and one reward table `default` with `mob_types: ["*"]`
and 10 gold. Until the first publish every economy path behaves exactly as
before ADR-34: `economy_apply` accepts only `gold`, a kill credits 10 gold.

### `admin_catalog_publish`

- **Caller**: server only (the hub). **Go**: `catalog`.

Request (`econ.CatalogPublishRequest`):

```json
{ "game_id": "foo", "expected_version": 3, "actor": "ops@hub", "reason": "add gems",
  "dry_run": false, "catalog": { … } }
```

| Field | Required | Description |
|-------|----------|-------------|
| `expected_version` | yes | Must equal the current version (`0` before the first publish) |
| `actor`, `reason` | yes | Recorded in the document |
| `dry_run` | no | Validate and check the publish rules; write nothing; answer the would-be version and hash |
| `catalog` | yes | The document above |

Order: validation (all errors, code `3`), then `expected_version`
(`9 catalog_version_conflict: current=<n>`), then the **publish rules**
against the current version (all failures, code `9`):

- every currency and item id of the current version must still be present
  (deprecate instead): `resource_removed: <id>`;
- a present currency's `holder` must not change: `holder_changed: <id>`.

"Players hold it" is approximated **conservatively** by "it was in the previously
published catalog": Nakama cannot see game-state holdings (character currencies
and items live in game-state Postgres), and every account currency of a
published catalog may be in a wallet. So nothing that was ever published can be
removed or re-homed, only deprecated.

Several validation or rule failures are reported together, at most 20
(`econ.MaxValidationErrors`), joined with `"; "`; the message's prefix is the
first failure's reason, e.g. `unresolved_reference: offers[2].give[0].resource_id=bar; duplicate_id: items.iron_sword`.

On success `current` and `v<n>` are written in one `MultiUpdate`. Two racing
publishes with the same `expected_version`: one wins the `current` version
check, the other is answered `catalog_version_conflict`.

Response (`econ.CatalogPublishResponse`):

```json
{ "success": true, "dry_run": false, "version": 4, "hash": "<64 hex>", "previous_version": 3, "published_at": 1795000000 }
```

| Code | Reason | Cause |
|------|--------|-------|
| 7 | `server-only rpc` | client session |
| 3 | `invalid_payload` / `invalid_field: actor\|reason` | malformed request |
| 3 | validation reasons (table above) | invalid document |
| 9 | `catalog_version_conflict` | `expected_version` is not the current version |
| 9 | `resource_removed`, `holder_changed` | publish rule refused |
| 3 / 13 | `game not allowed` / `internal error` | game resolution, storage failure |

### `catalog_get`

- **Caller**: client session (rate-limited: `econ.CatalogGetRatePerSec` 1/s,
  burst 10, per user id, checked before parsing) or server (not limited).
  **Go**: `catalog`.

Request (`econ.CatalogGetRequest`), every field optional:

```json
{ "game_id": "foo", "version": 0, "if_hash": "<64 hex>" }
```

`version` absent or 0 = current; otherwise that history version (`v<n>`).
`if_hash` equal to the current hash (and no `version`) answers without the
catalog — a cheap poll for the game server and the client.

Responses (`econ.CatalogGetResponse`):

```json
{ "version": 4, "hash": "<64 hex>", "published": true, "published_at": 1795000000, "catalog": { … } }
{ "version": 4, "hash": "<64 hex>", "published": true, "not_modified": true }
{ "version": 0, "published": false }
```

With nothing published the response carries no catalog; callers use the
built-in default. For a client session `catalog.loot_tables` is omitted; `hash`
is still the stored document's hash (a version token, not a hash of the
response).

| Code | Reason | Cause |
|------|--------|-------|
| 8 | `rate limited` | client over the limit |
| 3 | `invalid_payload` | malformed request |
| 5 | `unknown_catalog_version: <n>` | no such history version |
| 3 / 7 / 13 | `game not allowed` / `game_id does not match the session game` / `internal error` | game resolution, storage failure |

### `economy_apply`

- **Caller**: server only (the game server's economy core, ADR-34 decision 5).
  **Go**: `ledger` (`ledger.Apply` is reused by `admin_wallet_adjust` and
  `purchase_validate`).

Request (`econ.ApplyRequest`):

```json
{ "game_id": "foo", "user_id": "3f9c…", "operation_id": "gs.buy.8812", "reason": "vendor_buy",
  "catalog_version": 4, "entries": [{"resource_id": "gold", "delta": -50}], "source": "vendor" }
```

| Field | Required | Description |
|-------|----------|-------------|
| `user_id` | yes | Wallet owner |
| `operation_id` | yes | Idempotency key |
| `reason` | yes | Recorded in the receipt and the ledger |
| `catalog_version` | yes | The version the caller used (0 = default catalog). Recorded; the entries are checked against the **current** version, and a differing version still applies when every entry is an account currency of the current version |
| `entries` | yes | Changeset; every entry an **account-held currency** of the current catalog (`gold` only before the first publish) |
| `source` | no | Default `economy_apply` |

Algorithm:

1. Read the receipt `economy_receipts/<operation_id>` (owner `user_id`). Present
   with equal entries → return its stored result with `replayed: true`, no
   write. Present with different entries → `9 operation_id_reused`.
2. Read the wallet (`AccountGetId`) and the `economy_state` object version;
   compute every after-balance; refuse **as a whole**, before any write, a
   negative result (`insufficient_balance: <id>`) or one above a cap
   (`cap_exceeded: <id>`).
3. One `MultiUpdate`: the receipt (create-only), `economy_state` (version read,
   `*` if absent), the caller's extra writes (audit, purchase record,
   delivery), and the wallet update with ledger metadata.
4. On error: re-read the receipt — present → replay result; a version conflict
   on `economy_state` → retry from step 2 (at most 3 attempts in all,
   `econ.MaxApplyAttempts`); otherwise `13`.

Response (`econ.ApplyResponse`):

```json
{ "success": true, "replayed": false, "operation_id": "gs.buy.8812", "catalog_version": 4,
  "applied": [{"resource_id": "gold", "delta": -50}], "balances": {"gold": 430} }
```

`catalog_version` is the version the entries were checked against;
`balances` are the after-balances of the applied resources (the stored ones on
a replay).

| Code | Reason | Cause |
|------|--------|-------|
| 7 | `server-only rpc` | client session |
| 3 | `invalid_payload`, `invalid_field: <field>`, `zero_delta`, `duplicate_resource` | malformed request |
| 11 | `too_many_entries`, `delta_out_of_range` | limits |
| 9 | `unknown_resource: <id>` | not a currency or item of the current catalog |
| 9 | `wrong_holder: <id>` | an item or a character-held currency (the game server's store) |
| 9 | `insufficient_balance: <id>`, `cap_exceeded: <id>` | refused as a whole |
| 9 | `operation_id_reused: <operation_id>` | same id, different entries |
| 3 / 13 | `game not allowed` / `internal error` | game resolution, storage or wallet failure (nothing changed; resend the same id) |

### `admin_wallet_adjust`

- **Caller**: server only (the hub). **Go**: `admin`.

Request (`econ.WalletAdjustRequest`):

```json
{ "game_id": "foo", "user_id": "3f9c…", "operation_id": "hub.adj.77", "actor": "ops@hub",
  "reason": "refund ticket 12", "entries": [{"resource_id": "gem", "delta": 100}] }
```

Any **account** currency, credit or debit. `ledger.Apply` with source `admin`,
ledger metadata including `actor`, and an extra create-only write
`admin_audit/<operation_id>` holding `actor`, `reason`, `entries`, `before` and
`after` balances — wallet, receipt, `economy_state` and audit in **one**
`MultiUpdate`. A replay returns the stored result and writes nothing.

Response (`econ.WalletAdjustResponse`) = the `economy_apply` response plus
`"audit_key": "hub.adj.77"`.

Errors: as `economy_apply`, plus:

| Code | Reason | Cause |
|------|--------|-------|
| 3 | `invalid_field: actor\|reason` | Missing or invalid operator fields |
| 9 | `operation_id_reused: <operation_id>` | Different entries, or a receipt without a matching audit |

### `admin_deliver`

- **Caller**: server only (the hub). **Go**: `admin`.

Request (`econ.DeliverRequest`):

```json
{ "game_id": "foo", "user_id": "3f9c…", "character_id": "c-1", "delivery_id": "hub.del.9",
  "actor": "ops@hub", "reason": "event prize", "entries": [{"resource_id": "iron_sword", "delta": 1}] }
```

Entries must be **character-held** currencies or items (an account currency →
`9 wrong_holder: <id>`; use `admin_wallet_adjust`). `character_id` is optional
(empty = the user's next character in the world); when given it must be owned
by the user (`character.Owns`, else `5 unknown_character`). Nakama cannot see
character balances: a negative delta (an operator removal) is accepted here and
the game server applies or refuses it as a changeset.

Writes `deliveries/<delivery_id>` create-only, `state: "pending"`, `source:
"admin"`, the current catalog version. An existing delivery with equal entries
is returned with `replayed: true`; different entries → `9 operation_id_reused`.

Response (`econ.DeliverResponse`): `{ "success": true, "replayed": false, "delivery": { … } }`.

| Code | Reason | Cause |
|------|--------|-------|
| 7 | `server-only rpc` | client session |
| 3 | `invalid_payload`, `invalid_field: delivery_id\|actor\|reason\|entries`, `zero_delta`, `duplicate_resource` | malformed request |
| 11 | `too_many_entries`, `delta_out_of_range` | limits |
| 9 | `unknown_resource`, `wrong_holder`, `operation_id_reused` | refused |
| 5 | `unknown_character` | `character_id` not in the user's roster |
| 3 / 13 | `game not allowed` / `internal error` | game resolution, storage failure |

### `delivery_list_pending`

- **Caller**: server only (the game server's delivery puller). **Go**: `admin`.

Request (`econ.DeliveryListPendingRequest`):
`{ "game_id": "foo", "user_id": "3f9c…", "character_id": "c-1", "limit": 50, "cursor": "" }`

Pages the user's `deliveries` and returns only `state: "pending"` ones; with
`character_id`, only deliveries for that character plus those with an empty
`character_id`. Response (`econ.DeliveryListPendingResponse`):
`{ "deliveries": [ … ], "cursor": "…" }`.

The game server applies each delivery as a changeset with the **delivery id as
operation id** (so a re-applied delivery is a replay on its side too), then
calls `delivery_ack`.

Errors: `7 server-only rpc`, `3 invalid_payload | invalid_field: user_id|limit`,
`3 game not allowed`, `13 internal error`.

### `delivery_ack`

- **Caller**: server only. **Go**: `admin`.

Request (`econ.DeliveryAckRequest`):
`{ "game_id": "foo", "user_id": "3f9c…", "delivery_id": "hub.del.9", "character_id": "c-1" }`

Sets `state: "acked"`, `acked_at` and `applied_character_id` with a
version-checked write. Acking an acked delivery returns it with `replayed:
true` and writes nothing. Response (`econ.DeliveryAckResponse`):
`{ "success": true, "replayed": false, "delivery": { … } }`.

| Code | Reason | Cause |
|------|--------|-------|
| 7 | `server-only rpc` | client session |
| 3 | `invalid_payload`, `invalid_field: user_id\|delivery_id\|character_id` | malformed request |
| 5 | `unknown_delivery: <id>` | no such delivery for the user |
| 5 | `unknown_character: <id>` | `character_id` not in the user's roster |
| 9 | `character_mismatch` | the delivery targets another character |
| 3 / 13 | `game not allowed` / `internal error` | game resolution, storage failure (a lost version race is retried, then 13) |

### `admin_ledger_list`

- **Caller**: server only (the hub). **Go**: `admin`.

Request (`econ.LedgerListRequest`): `{ "game_id": "foo", "user_id": "3f9c…", "limit": 50, "cursor": "" }`

Pages Nakama's `WalletLedgerList` for the user and keeps the items touching at
least one currency key **of this game** (`<game>.` prefix, or no `.` for
`cuvara`); keys of other games are dropped from the item, keys are reported
unscoped. Response (`econ.LedgerListResponse`):

```json
{ "items": [{ "id": "…", "changeset": {"gem": 100},
              "metadata": {"operation_id": "hub.adj.77", "reason": "refund ticket 12", "source": "admin",
                           "actor": "ops@hub", "catalog_version": 4},
              "create_time": 1795000000, "update_time": 1795000000 }],
  "cursor": "…" }
```

Errors: `7 server-only rpc`, `3 invalid_payload | invalid_field: user_id|limit`,
`3 game not allowed`, `13 internal error`.

### `admin_purchase_list`

- **Caller**: server only (the hub). **Go**: `admin`.

Request (`econ.PurchaseListRequest`): `{ "game_id": "foo", "user_id": "", "limit": 50, "cursor": "" }`

Pages `StorageList` of the system-owned `purchases` collection of the game;
`user_id`, when set, filters within each page. Response
(`econ.PurchaseListResponse`): `{ "purchases": [PurchaseRecord, …], "cursor": "…" }`.

Errors: `7 server-only rpc`, `3 invalid_payload | invalid_field: limit`,
`3 game not allowed`, `13 internal error`.

### `admin_player_search`

- **Caller**: server only (the hub, `runtime.http_key`). A client session gets
  `7 server-only rpc` before the payload is parsed. **Go**: `admin`
  (`admin.PlayerSearchRPC`, name `econ.RPCPlayerSearch`).

Request: `{ "game_id": "foo", "query": "3f9c…" }`

`query` is trimmed and must be 1..128 bytes. Matching is **exact only**: the query
is matched against the user id (when it is a UUID) and against the exact
username. Results are deduplicated, the id match comes first, and there are at
most 2. There is no prefix, display-name or character-name search: the Nakama
runtime has no user search API, and a character-name index is future work (see
`DESIGN.md`, 2026-12-25). Response:

```json
{ "players": [{ "user_id": "3f9c…", "username": "hero", "display_name": "Hero",
                "create_time": 1795000000, "online": false,
                "characters": [{ "character_id": "c1", "name": "Aria", "slot": 0 }] }] }
```

`players` is empty when nothing matches. `characters` is the roster of the
resolved game only.

Errors: `7 server-only rpc`, `3 invalid_payload | invalid_field: query`,
`3 game not allowed`, `13 internal error` (a Nakama call failed).

### `purchase_validate`

- **Caller**: client session **only**; the beneficiary is the session user, never
  a payload field. A call without a session is `3 session_required`. Rate
  limit 1/s, burst 5 per user (`econ.PurchaseValidate*`), checked before
  parsing. **Go**: `purchase`.

Request (`econ.PurchaseValidateRequest`):

```json
{ "game_id": "foo", "store": "apple", "receipt": "<store receipt as the SDK returns it>" }
```

| `store` | Validator |
|---------|-----------|
| `apple` | `nk.PurchaseValidateApple(…, persist=true)` |
| `google` | `nk.PurchaseValidateGoogle(…, persist=true)` |
| `steam` | `SteamTxnClient` (Steam microtransaction `QueryTxn`); **no client is wired in v1**, so the store answers `9 store_unavailable` |
| `fake` | `receipt` is JSON `{"transaction_id": "…", "product_id": "…"}`, environment `fake`; enabled only when the runtime env `ECONOMY_FAKE_PURCHASES=true`, otherwise `9 fake_purchases_disabled`. Never enable it in production |

Steps: validate → the first validated purchase gives `transaction_id`,
`product_id`, environment → the bundle whose `products[store]` equals the
product id (`5 unknown_product`) → record `purchases/<store>.<transaction_id>`:
present for this user → its stored result with `replayed: true`; present for
another user → `7 purchase_owned_by_other_user` → `ledger.Apply` with operation
id `purchase.<store>.<transaction_id>`, source `purchase`, the bundle's
**account** entries, and extra writes in the same `MultiUpdate`: the purchase
record (create-only, system-owned) and, when the bundle has character-held
currencies or items, a `deliveries/purchase.<store>.<transaction_id>` object
(no `character_id`, source `purchase`). A bundle with only character-held
entries writes the record and the delivery in one `MultiUpdate` with no wallet
update. Two racing submissions of one transaction: one wins the create-only
record, the other is answered from it as a replay.

Response (`econ.PurchaseValidateResponse`):

```json
{ "success": true, "replayed": false, "store": "apple", "transaction_id": "1000000123",
  "bundle_id": "gems_small", "applied": [{"resource_id": "gem", "delta": 100}],
  "balances": {"gem": 100}, "delivery_id": "" }
```

| Code | Reason | Cause |
|------|--------|-------|
| 3 | `session_required` | no client session |
| 8 | `rate limited` | over the limit |
| 3 | `invalid_payload`, `invalid_field: receipt`, `invalid_store` | malformed request |
| 3 | `invalid_receipt` | the store refused the receipt, or it validated to no usable transaction (also a store outage; resubmitting the same receipt is safe) |
| 9 | `fake_purchases_disabled`, `store_unavailable` | validator not enabled |
| 5 | `unknown_product: <product_id>` | no bundle sells this product in the current catalog |
| 7 | `purchase_owned_by_other_user` | the transaction was granted to another user |
| 9 | `cap_exceeded: <id>` | the grant would exceed a cap: nothing granted, the purchase stays unconsumed on our side; support resolves it (`RUNBOOK.md`) |
| 3 / 7 / 13 | `game not allowed` / `game_id does not match the session game` / `internal error` | game resolution, storage failure |

Logs never contain a receipt; fixtures and tests use synthetic receipts only.

### `reward_kills` v2

Same RPC, same server-only guard, same `batch_id` exactly-once and
`status: partial` contract as v1 (above). v2 adds:

```json
{ "game_id": "foo", "user_id": "3f9c…", "kills_by_type": {"wolf": 2, "bat": 1},
  "catalog_version": 4, "map_id": "map_01", "batch_id": "9c41…" }
```

| Field | Description |
|-------|-------------|
| `kills_by_type` | Kill count per mob type; every count `>= 1`; total 1..1000 |
| `kills` | v1 form, still accepted, means `{"*": kills}` |
| `catalog_version` | The version the game server used; recorded. Nakama resolves against its current version |

Both `kills` and `kills_by_type` → `3 ambiguous_kills`. Neither, a count below
1, or a total outside 1..1000 → `11 kills must be in 1..1000` (the v1 message,
kept). Resolution per mob type: the reward table listing it, else the `*`
table, else the built-in 10 gold. Nakama grants **only account-held currency
entries** (character-held currencies and items in reward tables are the game
server's), each multiplied by the kill count. A grant that would pass a cap is
**clamped to the cap** (rewards never fail on a cap) and the currency is listed
in `capped`. When a granted currency has a cap, the `MultiUpdate` also writes
`economy_state` version-checked (retrying on a conflict, as `economy_apply`),
so the clamp holds under concurrent grants; with no capped currency it is
exactly the v1 transaction. The leaderboard score stays the total kills.

Response — v1 fields unchanged, plus:

```json
{ "success": true, "status": "granted", "replayed": false, "gold": 30, "balance": 480, "score": 41, "rank": 2,
  "granted": {"gold": 30}, "catalog_version": 4, "capped": [] }
```

`gold` is the gold granted (0 when the catalog grants none), `balance` the gold
balance. The receipt (`reward_receipts/<batch_id>`) additionally records
`kills_by_type`, `granted` and `catalog_version`. **With no published catalog,
v1 and v2 both credit exactly 10 gold per kill.** `reward_kill` (legacy
single kill) resolves through the `*` table the same way.

### Storage before-hooks

`RegisterBeforeWriteStorageObjects` and `RegisterBeforeDeleteStorageObjects`
(`ledger`) refuse, with code `7` `system_collection: <collection>`, any client
request touching a system collection in **any** game scope: the bare name or
`<anything>.<name>` (`econ.IsSystemCollection`, which fails closed for game ids
outside `GAMES`). Permission write `0` already stops a client overwriting an
existing object; the hook stops the other attack — a client **creating** an
object in its own space, e.g. `economy_receipts/<operation id>` to pre-empt a
receipt. Server runtime writes do not pass through before-hooks.

### Rate limits

| RPC | Sustained | Burst | Key | Server caller |
|-----|-----------|-------|-----|---------------|
| `catalog_get` | 1/s | 10 | session user id | not limited |
| `purchase_validate` | 1/s | 5 | session user id | refused (`session_required`) |

Exceeding a limit is `8 rate limited`, before the payload is parsed. Same
per-process caveat as the other limiters (`shared/ratelimit`, ADR-8).

### Refusal reasons

| Reason | Code | Raised by |
|--------|------|-----------|
| `server-only rpc` | 7 | every server-only RPC |
| `invalid_payload` | 3 | all |
| `invalid_field: <field>` | 3 | all |
| `zero_delta: <id>`, `duplicate_resource: <id>` | 3 | changeset RPCs |
| `too_many_entries`, `delta_out_of_range: <id>` | 11 | changeset RPCs |
| `ambiguous_kills` | 3 | `reward_kills` |
| `session_required` | 3 | `purchase_validate` |
| `invalid_store`, `invalid_receipt` | 3 | `purchase_validate` |
| `invalid_schema`, `invalid_locale`, `invalid_id`, `duplicate_id`, `missing_default_locale`, `invalid_holder`, `invalid_kind`, `invalid_cap`, `invalid_asset_ref`, `invalid_visual_key`, `invalid_use_effect`, `invalid_stack_max`, `invalid_delta`, `unresolved_reference`, `invalid_level_curve`, `invalid_mob_type`, `duplicate_mob_type`, `invalid_loot_entry`, `invalid_product`, `catalog_too_large` | 3 | `admin_catalog_publish` |
| `catalog_version_conflict`, `resource_removed`, `holder_changed` | 9 | `admin_catalog_publish` |
| `insufficient_balance`, `cap_exceeded` | 9 | `economy_apply`, `admin_wallet_adjust`, `purchase_validate` |
| `unknown_resource`, `wrong_holder` | 9 | `economy_apply`, `admin_wallet_adjust`, `admin_deliver` |
| `operation_id_reused` | 9 | `economy_apply`, `admin_wallet_adjust`, `admin_deliver` |
| `character_mismatch` | 9 | `delivery_ack` |
| `fake_purchases_disabled`, `store_unavailable` | 9 | `purchase_validate` |
| `unknown_character`, `unknown_delivery`, `unknown_product`, `unknown_catalog_version` | 5 | `admin_deliver`, `delivery_ack`, `purchase_validate`, `catalog_get` |
| `purchase_owned_by_other_user` | 7 | `purchase_validate` |
| `system_collection: <collection>` | 7 | storage before-hooks |
| `rate limited` | 8 | `catalog_get`, `purchase_validate` |
| `internal error` | 13 | all |

### Exported Go API (economy v1)

| Symbol | Description |
|--------|-------------|
| `econ.RPC*` | RPC name constants (`RPCCatalogPublish`, `RPCCatalogGet`, `RPCEconomyApply`, `RPCWalletAdjust`, `RPCDeliver`, `RPCDeliveryListPending`, `RPCDeliveryAck`, `RPCLedgerList`, `RPCPurchaseList`, `RPCPurchaseValidate`) |
| `econ.Collection*`, `SystemCollections`, `IsSystemCollection` | Collection names and the before-hook test |
| `econ.CatalogCurrentKey`, `StateKey`, `CatalogVersionKey`, `PurchaseKey`, `PurchaseOperationID` | Storage keys |
| `econ.Store*`, `Environment*`, `EnvFakePurchases`, `Delivery*`, `Source*`, `Meta*` | Store, environment, state, source and ledger-metadata names |
| `econ.Max*`, `DefaultListLimit`, `CatalogGet*`, `PurchaseValidate*`, `RateLimitIdleTTL` | Limits and rate limits |
| `econ.ValidID`, `ValidOperationID` | Id rules |
| `econ.Code*`, `Reason*`, `Err*`, `Refuse`, `ReasonOf`, `CodeOf` | Error codes, reasons and builders |
| `econ.RequireServerCaller`, `SessionUserID`, `ResolveGame` | Caller and game helpers (`economy.requireServerCaller` delegates; `economy.ErrServerOnly` is `econ.ErrServerOnly`) |
| `econ.NK` | The `runtime.NakamaModule` subset the economy uses |
| `econ.Catalog`, `Currency`, `Item`, `RewardTable`, `LootTable`, `LootEntry`, `Vendor`, `Offer`, `LevelCurve`, `Bundle`, `AssetRef`, `LocalizedText`, `UseEffect`, `CatalogDocument`, `DefaultCatalog` | Catalog types; lookups `CurrencyByID`, `ItemByID`, `IsAccountCurrency`, `RewardTableFor`, `BundleForProduct` |
| `econ.Entry`, `Changeset`, `Receipt`, `EconomyState`, `AuditRecord`, `Delivery`, `PurchaseRecord` | Changesets and stored records |
| `econ.*Request`, `*Response`, `LedgerItem` | RPC payloads |
| `internal/nkfake.Fake` | In-memory `econ.NK` for tests: versioned storage, all-or-nothing `MultiUpdate`, wallet ledger, cursors, `FailOn`, `Calls`, `OnCall` |
| `catalog.PublishRPC`, `GetRPC`, `Load` | `admin_catalog_publish`, `catalog_get`; `Load(ctx, nk, game)` returns the current document or the built-in default at version 0 |
| `ledger.ApplyRPC`, `Apply`, `CatalogSource`, `NewDeliveryWrite`, `BeforeWriteStorageObjects`, `BeforeDeleteStorageObjects` | `economy_apply`, the shared apply path, its catalog source (default: built-in catalog; `InitModule` sets it to `catalog.Load`), the delivery write helper and the storage before-hooks |
| `admin.WalletAdjustRPC`, `DeliverRPC`, `DeliveryListPendingRPC`, `DeliveryAckRPC`, `LedgerListRPC`, `PurchaseListRPC`, `PlayerSearchRPC` | The operator and delivery RPCs |
| `purchase.ValidateRPC`, `NewValidateRPC(Validator)` | `purchase_validate` with the Apple/Google validators (no Steam client), or with an injected validator |

## Social, moderation and matchmaking (ADR-37)

> **Wired in `main.go`** (`InitModule`) on 2026-12-22. The contract below is taken from
> the package code (`moderation/`, `friends/`, `guild/`, `chat/`, `matchmaking/`), not
> from the ADR. Rationale and the wiring choices: `DESIGN.md` (2026-12-22). Operator
> steps: `RUNBOOK.md` → *Moderation operations*.

### Conventions

| Item | Value |
|------|-------|
| Payloads and responses | JSON objects, `snake_case` fields exactly as listed |
| **Client session** RPC | Needs a Nakama session. A `runtime.http_key` call has no user id and gets code `16` (friends, guild, `report_player`) |
| **Server-only** RPC | Called by the hub or the gateway with `runtime.http_key`. A client session gets code `7` (`server-to-server only` for `match_get`; `econ.ErrServerOnly` for `moderation_*`). The caller check runs **before** the payload is parsed |
| Game | A client session's game is the session variable `game`; a non-empty payload `game_id` must equal it (code `7`) and be in `GAMES` (code `3`). A server caller has no session: `game_id` selects the game (empty = `cuvara`) and must be in `GAMES` |
| Errors | `*runtime.Error` with a gRPC-style code: `3` invalid argument/payload, `5` not found, `6` already exists, `7` permission denied, `8` rate limited, `9` failed precondition, `10` aborted (version conflict, retry), `13` internal (detail only in the Nakama log), `16` unauthenticated |
| Rate limits | In process memory, per user (`shared/ratelimit`, ADR-8). With N Nakama instances a user gets N times the rate |

### Moderation (`moderation/`)

Two record scopes. **Game scope** (`moderation`, `moderation_audit`, `moderation_event`,
`moderation_report`, scoped per game with `gamectx.Scoped`) acts in one game only: a ban
or mute in game A is invisible in game B. **Account scope** (`account_moderation`,
`account_moderation_audit`, `account_moderation_event`) is one record per user for the
whole stack: an account ban refuses the user in every game and applies Nakama's native ban
(`UsersBanId`). A user is banned in a game when the game record **or** the account record
is active. A timer is active while `until > now`; `9999-12-31T23:59:59Z`
(`253402300799`) is the permanent sentinel.

Common request rules of the server-only RPCs: `actor` is 1..128 bytes, `reason` is
1..256 bytes, `user_id` is required, `scope` is `"game"` (default) or `"account"`. A timed
ban or mute takes exactly one of `duration_seconds` (1..315360000, ten years) and
`permanent: true`; both, or neither, is code `3`. Every state change writes the record,
an append-only audit object and a gateway event in one `MultiUpdate`. A version conflict
returns code `10` after one attempt (no retry loop).

| RPC | Caller | Request | Response |
|-----|--------|---------|----------|
| `moderation_ban` | server-only | `{game_id, user_id, actor, reason, duration_seconds, permanent, scope}` | `{"ok":true,"until":<unix>,"scope":"game"\|"account"}` |
| `moderation_mute` | server-only | `{game_id, user_id, actor, reason, duration_seconds, permanent}` (game scope only) | `{"ok":true,"until":<unix>}` |
| `moderation_lift` | server-only | `{game_id, user_id, actor, reason, scope, what}` where `what` is `ban`, `mute` or `all` (`mute` is not valid for `scope: "account"`) | `{"ok":true,"lifted":<bool>}` (`false` when there was nothing to lift) |
| `moderation_kick` | server-only | `{game_id, user_id, actor, reason, scope}` | `{"ok":true}`. Writes the audit and a `kick` event, no record. The user may log in again at once |
| `moderation_get` | server-only | `{game_id, user_id}` | `Status` (below) plus `"game_record":{mute_until,ban_until,reason,actor,updated_at}\|null` and `"account_record":{ban_until,reason,actor,updated_at,native_ban}\|null` |
| `moderation_check` | server-only (gateway at `MsgAuth`) | `{game_id, user_id}` | `Status` |
| `moderation_events` | server-only (gateway poller) | `{game_id, scope, cursor, limit}` | `{"events":[Event],"cursor":"<event id>"}` |
| `moderation_audit_list` | server-only | `{game_id, user_id?, scope, limit, cursor}` | `{"entries":[Audit],"cursor":"<storage cursor>"}` |
| `moderation_reports_list` | server-only | `{game_id, status?, limit, cursor}` with `status` `open` or `resolved` | `{"reports":[Report],"cursor":"<storage cursor>"}` |
| `moderation_report_resolve` | server-only | `{game_id, report_id, actor, resolution, note?}`; `resolution` 1..64 bytes, `note` at most 500 bytes | `{"ok":true}` |
| `moderation_lift_expired` | server-only (periodic sweep) | `{game_id, limit}` | `{"lifted":<int>,"failed":<int>}` |
| `report_player` | **client session** | `{target_user_id, reason, note?, channel_id?, message_id?}` | `{"report_id":"<32 hex>"}` |

`Status` (every `*_until` is `0` when that restriction is not active at that instant;
`muted` covers the game mute only, so a chat check must refuse when `banned` is true too):

```json
{"banned":false,"game_banned":false,"account_banned":false,"muted":false,
 "ban_until":0,"game_ban_until":0,"account_ban_until":0,"mute_until":0}
```

`Audit`: `{audit_id, action, scope, actor, reason, user_id, before, after, created_at}`.
`action` is `ban`, `mute`, `lift_ban`, `lift_mute`, `kick`, `lift_expired` or
`report_resolve`; `before` and `after` are the record snapshots (`null` when none).
`Event`: `{seq, event_id, kind, user_id, scope, until, what?, created_at}`; `kind` is
`ban`, `kick`, `mute` or `lift` (a `lift` carries `what` = `ban` or `mute`). `seq` is a
nanosecond timestamp and `event_id` is `"%020d-%08x"` of it, so ids order by time.
`Report`: `{report_id, reporter_id, target_user_id, reason, note?, channel_id?,
message_id?, status, created_at, resolved_at?, actor?, resolution?, resolution_note?}`.

Behaviour that is not obvious from the table:

- **`moderation_get` and `moderation_check` lift lazily.** They first lift an expired
  native account ban (`UsersUnbanId`, record cleared, `lift_expired` audit and a `lift`
  event), then read both scopes. A failed lift is logged and ignored (the timer already
  says the ban is over); a failed read is code `13` (fail closed: the gateway must refuse).
- **`moderation_events` is a cursor feed.** Scope `"account"` reads the account stream,
  anything else the stream of `game_id`. An **empty cursor returns no events** and the id
  of the newest settled event (`""` when there is none): the gateway starts from there. A
  cursor must be an event id (`^[0-9]{20}-[0-9a-f]{8}$`, else code `3`) and returns the
  events after it, ascending, `limit` 1..500 (default 100); with nothing newer the cursor
  comes back unchanged. Only events older than 2 s (`EventSettleWindow`) are returned,
  so a reader cannot pass an event that commits late. Rows that are not genuine events
  (owner, key, id or `seq` wrong) are skipped with a warning.
- **`moderation_audit_list` and `moderation_reports_list` page storage in key order and
  filter in Go.** A filtered page can hold fewer than `limit` entries while `cursor` is
  non-empty: keep paging until the cursor is empty. `limit` 1..500, default 100, more is
  code `3`. One call reads at most 10 storage pages.
- **`moderation_lift_expired`** sweeps due native account bans (`ban_until` index,
  `native_ban` true), lifting each like the lazy lift. A due ban that keeps failing is
  counted in `failed` and logged. The permanent sentinel never qualifies.
- **`moderation_report_resolve`** is version checked and writes the resolved report plus a
  `report_resolve` audit in one `MultiUpdate`. Code `5` for an unknown report, code `10`
  for a report that is already resolved or lost a race.
- **Ending sessions.** An account-scope `moderation_ban` and `moderation_kick` also
  disconnect every Nakama realtime session of the user (notification-stream presences,
  `SessionDisconnect`), after the write committed; a failure there is logged and never
  fails the RPC. A game-scope ban or kick disconnects no Nakama socket, because a
  presence does not say which game it belongs to. Lifts and the sweep never disconnect.
  The gateway and the game server end their own sessions from the event feed.
- **`report_player`** needs a session (code `16` otherwise), refuses a report about oneself
  (code `3`), takes the game from the session, and writes only a system-owned report object
  (permissions `0/0`, create-only). `target_user_id`, `channel_id` and `message_id` are at
  most 128 bytes, `reason` 1..64 bytes, `note` at most 500 bytes. Rate limit: burst `3`,
  then 1 per minute, per user, code `8`.

### Gateway and token enforcement

| Where | Call | Cache | Failure |
|-------|------|-------|---------|
| `gateway_token` (`auth`) | `moderation.IsBanned(game, user)`, both scopes | none | Banned: code `7` `account banned`. Storage failure: code `13` (refused, no token) |
| Gateway at `MsgAuth` | `moderation_check` over `runtime.http_key` | none | Gateway policy (ADR-37) |
| Gateway live sessions | `moderation_events` poll | n/a | Gateway acts on `ban` and `kick` events |
| Matchmaker ticket | `moderation.IsBanned` | none | Banned: code `7` `banned`. Read failure: code `13` |
| Chat hooks | `moderation.Cache` (10 s) | 10 s | Read failure: code `13` |

### Friends (`friends/`)

All five are **client session** RPCs. Friendship is **per game**: an edge is a storage
record in `Scoped(game, "friend")`, owned by one user and keyed by the other user's UUID,
value `{state, since}`. Only the server writes edges, and the two directions of a pair
change together in one version-checked `MultiUpdate` (retried on a conflict). States:
`invite_sent`, `invite_received`, `friend`, `blocked`; a missing edge is no relation.
Every payload may carry `game_id` (must equal the session game). `user_id` must be a UUID
(code `3`) and not the caller (code `3`); an unknown target is code `5`.

| RPC | Request | Response | Behaviour |
|-----|---------|----------|-----------|
| `friend_add` | `{user_id}` | `{"user_id","state"}` | Invites, or accepts an incoming invitation (a crossed pair becomes `friend`). Adding an existing invitation or friend is a no-op that returns the state |
| `friend_accept` | `{user_id}` | `{"user_id","state"}` | Accepts an incoming invitation; code `9` `no incoming friend invitation` when there is none |
| `friend_remove` | `{user_id}` | `{"user_id","state"}` | Cancels, declines, unfriends or unblocks the caller's edge. Never clears a block the target holds. `state` is `""` when the edge is gone |
| `friend_block` | `{user_id}` | `{"user_id","state"}` | Writes `blocked` for the caller and deletes the target's edge unless the target also blocked |
| `friend_list` | `{state?, limit?, cursor?, game_id?}` | `{"friends":[{"user_id","username","state","since"}],"cursor":""}` | One storage page of the caller's edges, `limit` 1..100 (default 100), optional `state` filter (applied after the page, so a page can be short while `cursor` is non-empty) |

`state` in a mutation response is the caller's resulting edge state. Errors: `16` no
session, `3` bad payload/user id/self, `5` user not found, `8` rate limited, `9` blocked
in either direction (`friend interaction unavailable`) or no invitation, `10` the pair
kept changing (retry), `13` internal.

Rate limits: `friend_add`, `friend_accept`, `friend_remove` and `friend_block` share one
bucket (0.5/s, burst 10); `friend_list` has its own (2/s, burst 20). Both per user.

Notifications: `friend_add` of a new invitation sends a `friend_request`, and an accept
sends `friend_accepted`, to the other user. They are **non-persistent**, content
`{game, kind, ids}` (`ids` holds the acting user), best effort after the commit. A client
drops a notification whose `game` is not its own and reads durable state with `friend_list`.

### Guild (`guild/`)

All nine are **client session** RPCs. A guild is a Nakama group created only by the
server, with metadata `{"game", "display_name"}` and group name `Scoped(game, name)`;
every read compares the metadata game with the session game, so a guild of another game
answers `guild not found`. One guild per user per game (create-only `guild_member/current`
record). Roles: `leader` (Nakama SUPERADMIN), `officer` (ADMIN), `member`. Request fields
are optional per RPC; the one shared struct is `{game_id?, name?, description?, user_id?,
guild_id?, name_prefix?, limit?, cursor?}` and unknown fields are ignored.

| RPC | Request | Response | Who |
|-----|---------|----------|-----|
| `guild_create` | `{name, description?}` | `GuildView` | Anyone not in a guild; becomes leader. Name 1..64 runes, no `.`, no control characters; description at most 256 runes. Guild size limit `DefaultMaxMembers` (100) |
| `guild_invite` | `{user_id}` | `{"guild_id","user_id"}` | Leader, officer. Writes an invite record and a non-persistent `guild_invite` notification |
| `guild_accept` | `{guild_id}` | `GuildView` | The invited user; consumes the invite |
| `guild_leave` | `{}` | `{"guild_id","user_id"}` (sole member leaving deletes the guild: `{"user_id"}`) | Any member; the last leader cannot leave while others remain |
| `guild_kick` | `{user_id}` | `{"guild_id","user_id"}` | Leader kicks officer or member; officer kicks member |
| `guild_promote` | `{user_id}` | `{"guild_id","user_id","role"}` | Leader only: member to officer, officer to leader (the leadership transfer) |
| `guild_demote` | `{user_id}` | `{"guild_id","user_id","role"}` | Leader only: officer to member |
| `guild_list` | `{name_prefix?, limit?, cursor?}` | `{"guilds":[GuildView],"cursor":""}` | Any session. `limit` default 20, max 100 (larger is clamped). Guilds of other games are dropped after the page, so a page can be short while `cursor` is non-empty. `name_prefix` may not hold `%`, `_` or control characters |
| `guild_get` | `{guild_id?}` | `{"guild":GuildView,"members":[{"user_id","username","role"}]}` | The named guild, or the caller's own when `guild_id` is empty |

`GuildView` is `{"guild_id","name","description"?,"member_count","max_count"}`.
`role` in a response is the target's role after the call.

Errors: `16` no session, `3` invalid payload/name/`guild_id`/`user_id`/self target, `5`
guild not found (also another game's guild) or `no invite for this guild`, `6` name
taken, `7` role not permitted (`permission denied`), `8` rate limited, `9`
already in a guild / not a member of this guild / guild full / last leader cannot leave,
`10` concurrent change (retry), `13` internal.

Rate limits: the seven mutations share one bucket (0.5/s, burst 20); `guild_list` and
`guild_get` share another (2/s, burst 30). Both per user.

### Matchmaking (`matchmaking/`)

Matchmaking runs on Nakama's matchmaker, without a Nakama realtime party and without a
change to `wire.proto`. Configuration is the runtime env: `MATCHMAKING_CONTENT` (JSON
`{"<game>":{"<content>":{"min_players":N,"max_players":M}}}`, `min_players >= 2`,
`max_players <= 64`, no built-in content: with none, every ticket is refused as `unknown
content`) and `MATCHMAKING_TICKET_TTL` (Go duration, default `5m`). A bad value fails
`InitModule`.

| RPC | Caller | Request | Response |
|-----|--------|---------|----------|
| `match_get` | server-only (gateway, when `party_id` is `m:<match id>`) | `{game_id, match_id}` (`match_id` with or without the `m:` prefix; 32 lowercase hex) | `{"match_id","game_id","content","members":[user id],"created_at","expires_at"}` |

`match_get` errors: `7` `server-to-server only` for a client session, `3` empty payload,
bad JSON or empty `match_id`, `5` unknown match, malformed id, a match of another game or
a game outside `GAMES` (indistinguishable on purpose), `9` `match expired` (a match record
is enterable for 120 s from `created_at`), `13` internal. There is no client RPC to read a
missed match record: the client relies on the `match_found` notification.

Realtime hooks (ids are checked against the `rtapi.Envelope` message names at start-up,
so a typo fails `InitModule` instead of registering a hook that never runs):

| Hook | Behaviour |
|------|-----------|
| `BeforeRt MatchmakerAdd` | Needs a session (code `16`). Accepts a ticket only from a solo player or the **leader** of a storage party (`social`). The only client value used is the string property `content`; every other client property, `min_count`, `max_count`, `count_multiple` and `query` are overwritten with server values (`game`, `content`, `party_id`, `party_version`, numeric `party_size`; `min_count` 2, `max_count` the content's `max_players`; query scoped to game and content). Refusals: `7` `banned` (ban check through `moderation.IsBanned`, uncached, fail closed), `3` `unknown content`, `9` `only the party leader can queue`, `9` `party already fills the content` |
| `AfterRt MatchmakerAdd` | Writes the ticket record (one per user and game, `Scoped(game, "mm_ticket")/current`, a requeue overwrites it) with an expiry |
| `BeforeRt MatchmakerRemove` | Deletes the caller's ticket record when it is the cancelled ticket, so the processor skips it. Never refuses; a failed read or delete is logged and the cancel proceeds |
| Matchmaker processor | Matches on player counts (a ticket stands for a whole party, a party is never split), per game and content; skips expired, missing or stale tickets and tells their owners |
| `MatchmakerMatched` | Re-checks tickets and parties, writes a system-owned match record (`Scoped(game, "match")/<match id>`, `expires_at` = `created_at` + 120 s) and deletes the ticket records in one `MultiUpdate`, then notifies every member. Returns `""` always (a relayed match). A refusal sends `match_cancelled`, never an error |
| `BeforeRt PartyMatchmakerAdd`, `PartyMatchmakerRemove`, `MatchCreate`, `MatchJoin`, `MatchDataSend` | **Disabled**: return `nil, nil`, the message never reaches Nakama and the client gets no reply |
| `BeforeRt PartyCreate`, `PartyJoin` | **Disabled** the same way (ADR-37 decision 1). Registered by `main.go` (`registerDisabledParty`), not by `matchmaking`, after checking both ids against `rtapi.Envelope` at start-up. The storage party (`party_create`, `party_join`, `party_leave`, `party_get`, package `social`) is the only party |

Notifications (non-persistent, subject = `kind`, content always carries `game` and
`kind`):

| `kind` | Code | Extra content |
|--------|------|---------------|
| `match_found` | 3701 | `match_id`, `party_id` (`m:<match id>`), `content`, `expires_at` |
| `matchmaker_timeout` | 3702 | `ticket`, `reason` (`expired` or `party_changed`) |
| `match_cancelled` | 3703 | `reason` (`party_changed`, `ticket_gone` or `conflict`). The client queues again |

The client enters the match with the unchanged `EnterWorldRequest` and `party_id` set to
`m:<match id>`; the gateway resolves it with `match_get`.

### Chat (`chat/`)

Chat has **no RPC**: the client uses Nakama's realtime socket and these hooks enforce the
rules. Every hook needs a session user (a send with no user id, i.e. server-side, skips the
pipeline) and resolves the session game.

Room kinds:

| Kind | Client `ChannelJoin` target / type | Rule |
|------|------------------------------------|------|
| Zone | `zone.<game>.<map_id>`, type `ROOM` | Game must be the session game; map id well formed (the map catalog is not set, so any well-formed id is accepted) |
| Party | `party.<game>.<party id>`, type `ROOM` | Game must be the session game; caller must be in the **storage** party (`social`), never a Nakama realtime party |
| Guild | the Nakama group id, type `GROUP` | Group metadata `game` must be the session game and the caller a member |
| Whisper | `whisper.<target user id>`, type `ROOM` | The hook rewrites the target to the per-game room `w.<sha256(game\|lo\|hi)[:40 hex]>` (`lo`/`hi` = the two user ids in byte order) and records it in the system-owned, create-only `Scoped(game, "whisper_room")` record. A raw `w.` or malformed `whisper.` target is refused. The target must exist and may not block, or be blocked by, the caller (same `permission denied` as any refusal) |
| Direct message | type `DIRECT_MESSAGE` | **Always refused** (code `7`): a Nakama direct channel is keyed by the user pair for the whole stack, so its history would span games |

| Hook | Behaviour |
|------|-----------|
| `BeforeRt ChannelJoin` | Mute and ban check first, then the room checks above. Refusals use code `7` `chat: not permitted` for every "not allowed" cause (other game, not a member, unknown group, blocked), so rooms and groups cannot be probed |
| `BeforeRt ChannelMessageSend` | In order: mute and ban check, channel re-check (the join check, on **every** send, because a user keeps the presence after leaving a party or guild), per-user rate limit, content shape `{"text": "<string>"}` and nothing else, length at most 200 UTF-16 code units (refused, not truncated), word filter (`*` per UTF-16 unit, default word list only), rewrite to `{"text": <masked>, "game": <session game>}`. A refused send spends no rate-limit token |
| `AfterRt ChannelMessageSend` | For a whisper room only: non-persistent notification to the other user, subject `whisper`, code `2001`, content `{game, kind:"whisper", from}`, no message text |
| `BeforeRt ChannelMessageUpdate` | Returns `nil, nil`: edits are off |
| `BeforeListChannelMessages` | Applies the same checks to the channel id of a REST history call; an id that does not decode, a direct-message id, another game's room and a muted or banned caller are refused |

Errors: `7` `chat: not permitted`, `7` `chat: you are muted`, `7` `chat: you are banned`
(ban wins over mute), `8` `chat: sending too fast`, `3` `chat: content must be {"text":
"<string>"}`, `3` `chat: invalid channel`, `3` message too long or empty, `13`
`internal error`. Rate limit: 1 message/s, burst 5, per user and game (key
`<game>/<user id>`).

### Refused direct Nakama APIs

Nakama allows **one** before-hook per API, so each API below belongs to one package.
Every hook returns the error unconditionally; server runtime calls (the RPCs above) do not
pass before-hooks.

| Package | Refused client APIs | Error |
|---------|---------------------|-------|
| `friends` | `AddFriends`, `DeleteFriends`, `BlockFriends`, `ListFriends`, `ListFriendsOfFriends`, `ImportFacebookFriends`, `ImportSteamFriends` | code `7` `use the friend_* RPCs` |
| `guild` | `CreateGroup`, `UpdateGroup`, `DeleteGroup`, `JoinGroup`, `LeaveGroup`, `AddGroupUsers`, `KickGroupUsers`, `BanGroupUsers`, `PromoteGroupUsers`, `DemoteGroupUsers`, `ListGroups`, `ListGroupUsers`, `ListUserGroups` | code `7` `direct group API is disabled, use the guild RPCs` |

`friends` also registers `BeforeRt StatusFollow`: it keeps only the `user_ids` that are
friend edges of the caller in the session game, drops duplicates and the caller, and
clears `usernames`, so a client cannot follow a stranger, a pending or blocked user, or
another game's friend (an empty result is valid; status itself stays per account).

### Storage guard (`ledger` before-hooks)

`BeforeWriteStorageObjects` and `BeforeDeleteStorageObjects` (`ledger`) compose four
guards, because Nakama allows one hook per API. A client request that names a protected
collection, bare or `<game>.<name>`, is refused with code `7`:

| Collections | Predicate | Error |
|-------------|-----------|-------|
| Economy system collections | `econ.IsSystemCollection` | `system_collection: <collection>` |
| `moderation`, `moderation_audit`, `moderation_event`, `moderation_report`, `account_moderation`, `account_moderation_audit`, `account_moderation_event` | `moderation.IsProtectedCollection` | `system_collection: <collection>` |
| `friend` (`friends.FriendCollection`), `mm_ticket` (`matchmaking.TicketCollection`), `match` (`matchmaking.MatchCollection`), `whisper_room` (`chat.WhisperRoomCollection`), `party` (`social.PartyCollection`), `party_member` (`social.MembershipCollection`) | `ledger` list of those constants | `system_collection: <collection>` |
| `guild_member`, `guild_invite` | `guild.IsGuildCollection` | `guild collections are server-owned` |

The match is on the part after the last `.`, so it fails closed for any game id. Names
that merely resemble a protected one (`friends`, `mm_ticket_x`, `matches`, `partyx`,
`party_members`) are ordinary collections and pass.

Why every server-written collection is listed: Nakama lets a client **create** a storage
object it owns in any collection when none exists (permission `0` only blocks updates of
an existing row), so a collection the server writes for a user is forgeable unless the
hook refuses it. Without the friend guard a client could forge a friend edge and follow
the status of a stranger; without the ticket guard it could write its own matchmaker
ticket record; without the party guard it could forge a party the chat party room trusts;
without the moderation guard it could write its own account record or forge event rows.

Not guarded (outside ADR-37, pre-existing): the character collection `characters` and the
auth collection `player`. The client may write its own profile, so these two stay open.

### Exported Go API (social)

| Symbol | Description |
|--------|-------------|
| `moderation.Register(ctx, logger, initializer)` | Registers the eleven server RPCs, `report_player` and the storage indexes (`moderation_event_seq.<game>` per allowed game, `account_moderation_event_seq`, `account_moderation_ban_until`) |
| `moderation.Ban`, `Mute`, `Lift`, `Kick`, `LiftIfExpired`, `GetStatus`, `IsBanned`, `IsMuted`, `LoadRecords`, `NewCache`, `Cache` | Actions and lookups; `Cache` has a 10 s TTL (`CacheTTL`) and never caches an error |
| `moderation.IsProtectedCollection`, `Collection`, `EventIndex`, `ServerRPCs` | Guard predicate, scoped names, the server-only id list |
| `friends.Register(initializer)` | Five RPCs, seven before-hooks, `BeforeRt StatusFollow`; `friends.Blocked` is the block reader |
| `guild.RegisterRPCs(initializer)`, `guild.RegisterHooks(initializer)`, `guild.IsGuildCollection` | Nine RPCs, thirteen before-hooks, the guard predicate |
| `matchmaking.Register(ctx, logger, initializer, Options{Bans, Now})` | Hooks, processor, matched hook, `match_get`, the disabled messages |
| `chat.Register(initializer, Deps{Filter, Limiter, Parties, Guilds, Moderation, Blocks, Maps, Now, Logger})` | Five hooks; `chat.DefaultWords`, `NewSendLimiter`, `SocialPartyReader`, `WhisperRoomName` |

## Analytics events export (ADR 0004 F3)

Nakama writes two event types, `login` and `purchase`, to the tenant Redis stream
`events:analytics` (hosting-platform ADR 0004). The package is `analytics`; no RPC is added.

**Entry.** One stream entry per event, appended with
`XADD events:analytics MAXLEN ~ <maxlen> * type <type> payload <json>`. The entry has two
fields: `type` (`login` or `purchase`) and `payload` (one JSON object). `<maxlen>` is
`ANALYTICS_STREAM_MAXLEN` (default 20000).

**Envelope** (every payload):

| Field | Value |
|-------|-------|
| `schema` | `cuvara.analytics-event` |
| `schema_version` | `1` |
| `event_id` | UUID. `login`: random UUIDv7. `purchase`: deterministic pseudonym (below), so a retry of one purchase has the same id |
| `type` | `login` or `purchase` |
| `occurred_at` | RFC 3339, UTC, millisecond precision |
| `game_id` | The game of the session (`GAMES`, default `cuvara`) |
| `player_id` | Pseudonym of the Nakama user id (below) |

**`login` fields:** `method` (`device` or `email`) and `created` (`true` when this login
created the profile).

**`purchase` fields:** `store`, `product_id`, `bundle_id`, `environment` and `purchase_ref`.
There is no price and no raw transaction id.

**Pseudonyms.** `player_id`, `purchase_ref` and the purchase `event_id` are the first 16 bytes
of HMAC-SHA256, keyed with `ANALYTICS_PLAYER_KEY`, over a prefixed input: `player:` plus the
user id; `purchase-ref:` plus `<store>:<transaction id>`; `purchase-event:` plus
`econ.PurchaseOperationID(store, transaction id)`. The purchase `event_id` is that value with
the UUID version nibble set to 8 and the RFC 4122 variant bits set. The prefixes differ, so the three values cannot be derived from each other.

**Emission points.**
- `login`: in `afterAuthenticate`, after the profile is ensured.
- `purchase`: in the purchase `grant`, only after a new grant. A replayed purchase (the
  transaction was already granted) emits nothing.

**Delivery guarantees.** Best effort. The emitter never returns an error to the caller and
never waits on Redis. If Redis is down or slow, the event is retried briefly and then dropped
and counted. See `DESIGN.md` (2026-12-23) for the bounds.

**Personal data rule (ADR 0004 section 3).** `player_id` is a pseudonym, and it is still
personal data. These are forbidden in every field: IP address, email address, device id,
username or display name, chat or any free text, store transaction id, position data and the
raw Nakama user id.

## Game identity (ADR-33)

A client selects its game once, at login, through Nakama session variables:

```json
POST /v2/account/authenticate/device?create=true
{ "id": "<device id>", "vars": { "game": "foo" } }
```

Absent `game` = `cuvara`. Nakama copies `vars` into the session token, and the
plugin reads them back from `runtime.RUNTIME_CTX_VARS` on every later call
(`gamectx.GameFromContext`). The game must be in the `GAMES` allow-list
(`README.md` → *Configuration*); otherwise the login, the refresh or the RPC is
refused with code `3` `game not allowed`.

| Error | Code | Raised by |
|-------|------|-----------|
| `game not allowed` (`gamectx.ErrGameNotAllowed`) | 3 | Every before-auth hook, `BeforeSessionRefresh`, and every RPC below |
| `game_id does not match the session game` (`gamectx.ErrGameMismatch`) | 7 | `gateway_token`, `party_join`, `party_get` called with a session and a differing `game_id` |
| `internal error` | 13 | Invalid `GAMES` reached at request time (normally `InitModule` already refused to start) |

Which game each RPC uses:

| RPC | Game source |
|-----|-------------|
| `gateway_token`, `character_list`, `character_create`, `character_delete`, `party_create`, `party_leave`, `get_leaderboard` | Session var `game` (absent = `cuvara`). `gateway_token` also accepts a matching `game_id`; the others take none, so `get_leaderboard` over `http_key` reads `cuvara`'s board |
| `party_join`, `party_get` | Session var with a session (payload `game_id` must match); payload `game_id` without one (absent = `cuvara`) |
| `reward_kill`, `reward_kills`, `submit_kill` | Payload `game_id` (absent = `cuvara`). Server-only, so there is never a session |
| `admin_catalog_publish`, `economy_apply`, `admin_wallet_adjust`, `admin_deliver`, `delivery_list_pending`, `delivery_ack`, `admin_ledger_list`, `admin_purchase_list`, `admin_player_search` | Payload `game_id` (absent = `cuvara`). Server-only (ADR-34) |
| `catalog_get` | Session var with a session (payload `game_id` must match); payload `game_id` without one |
| `purchase_validate` | Session var (payload `game_id` must match); a call without a session is refused |

Per-game data names come from `gamectx.Scoped(game, name)`: `name` for `cuvara`,
`<game>.<name>` otherwise (ADR-33 D4). No call ever reads another game's name,
and the default game's names, data and payloads are exactly as before:

| Data | Kind | `cuvara` | other game |
|------|------|----------|------------|
| Profile | collection | `player` | `<game>.player` |
| Roster | collection | `characters` | `<game>.characters` |
| Gold | wallet currency key | `gold` | `<game>.gold` |
| Reward receipts | collection | `reward_receipts` | `<game>.reward_receipts` |
| Party | collection | `party` | `<game>.party` |
| Party membership | collection | `party_member` | `<game>.party_member` |
| Kills board | leaderboard id | `kills_alltime` | `<game>.kills_alltime` |
| Economy catalog | collection | `economy_catalog` | `<game>.economy_catalog` |
| Economy receipts, state | collection | `economy_receipts`, `economy_state` | `<game>.economy_receipts`, `<game>.economy_state` |
| Operator audit | collection | `admin_audit` | `<game>.admin_audit` |
| Deliveries | collection | `deliveries` | `<game>.deliveries` |
| Purchases | collection | `purchases` | `<game>.purchases` |
| Any catalog account currency `<id>` | wallet currency key | `<id>` | `<game>.<id>` |

The wallet is one Nakama object per user, so a player of two games holds both
`gold` and `<game>.gold` in it; no currency is shared between games.
`InitModule` creates `<game>.kills_alltime` for each non-default game in
`GAMES` (*Leaderboards* in `RUNBOOK.md`).

## Hooks

| Hook | Game check | Other behaviour |
|------|------------|-----------------|
| `BeforeAuthenticateApple`, `Custom`, `Device`, `Facebook`, `FacebookInstantGame`, `GameCenter`, `Google`, `Steam` | `account.vars.game` must be in `GAMES` (code 3) | Request passed through unchanged; a request with no `account` passes through |
| `BeforeAuthenticateEmail` | Same, checked first | Credential validation and email normalisation (below) |
| `BeforeSessionRefresh` | A non-empty `vars` object is validated as a replacement: `vars.game` must be in `GAMES` (code 3), absent `game` = `cuvara` | An omitted or empty `vars` keeps the refresh token's vars and the game (real Nakama 3.40.0, 2026-11-14: over JSON/protobuf an empty map cannot be told apart from an absent one) |
| `AfterAuthenticateDevice`, `AfterAuthenticateEmail` | Re-validates `vars.game` | Creates the profile in `Scoped(game, "player")` (below) |

### `BeforeAuthenticateEmail`

Refuses a `vars.game` outside `GAMES` (code 3), then validates the
email/password pair before Nakama processes the request, and normalises the
email to lower case (trimmed).

Validation rules (`auth.ValidateEmailCredentials`):

| Rule | Error | Code |
|------|-------|------|
| Non-empty, RFC-5322 parsable, bare address (no display-name form) | `invalid email address` | 3 |
| Domain part contains a `.` | `invalid email address` | 3 |
| Password length ≥ 8 (`DefaultMinPasswordLength`) | `password too short` | 3 |

### `AfterAuthenticateDevice` / `AfterAuthenticateEmail`

Bootstraps the player profile on first login for the login's game
(`vars.game`, absent = `cuvara`). Reads the profile record first;
writes only when it does not exist, so repeat logins are a no-op. The
collection is `gamectx.Scoped(game, "player")`: `player` for `cuvara` (unchanged),
`<game>.player` for any other game. A missing user
ID in the context is logged at WARN and treated as a no-op (never blocks login).

Storage record:

| Property | Value |
|----------|-------|
| Collection | `player` (`cuvara`), `<game>.player` (other games) |
| Key | `profile` |
| Owner | the authenticating user |
| Permission read | `2` (public) |
| Permission write | `0` (server-authoritative only) |

```json
{
  "level": 1,
  "created_at": 1785801600,
  "display_name": "Arthas"
}
```

`display_name` defaults to the Nakama username; when that is empty it falls back
to `Player-<first 8 chars of user id>`.

## Exported Go API

| Symbol | Description |
|--------|-------------|
| `InitModule` | Nakama plugin entry point (package `main`) |
| `auth.RPCGatewayToken` | RPC id constant `"gateway_token"` |
| `auth.GatewayTokenRPC` | RPC handler |
| `auth.IssueGatewayToken(userID, serverID, cfg)` | Signs a Gateway-compatible JWT |
| `auth.IssueGatewayTokenForCharacter(userID, serverID, characterID, cfg)` | Same, with the `cid` claim; does not check ownership (the RPC does) |
| `auth.IssueGatewayTokenForGame(userID, serverID, characterID, gameID, cfg)` | Same, with the `gid` claim (ADR-33; omitted for empty/`cuvara`); does not check the allow-list or ownership (the RPC does) |
| `auth.GatewayTokenRequest` / `GatewayTokenResponse` | RPC payload types |
| `auth.EnsureProfile(ctx, nk, userID, displayName)` | Idempotent profile creation; reports whether it created one |
| `auth.EnsureGameProfile(ctx, nk, game, userID, displayName)` | Same, in `Scoped(game, "player")`; the caller must have validated `game` |
| `auth.Profile` | Stored profile record |
| `auth.ValidateEmailCredentials(email, password, minLen)` | Credential validation |
| `auth.AfterAuthenticateDevice` / `AfterAuthenticateEmail` / `BeforeAuthenticateEmail` | Hook handlers |
| `auth.BeforeAuthenticateApple` / `Custom` / `Device` / `Facebook` / `FacebookInstantGame` / `GameCenter` / `Google` / `Steam`, `auth.BeforeSessionRefresh` | ADR-33 game allow-list hooks |
| `gamectx.VarGame`, `EnvGames` | Session var name `"game"`, allow-list env name `"GAMES"` |
| `gamectx.ParseAllowList(raw)` / `AllowList(ctx)` / `Allowed(ctx, game)` | `GAMES` parsing (runtime env first, process env fallback) |
| `gamectx.GameFromVars(ctx, vars)` | Validated game from a `vars` map (auth and refresh hooks) |
| `gamectx.GameFromContext(ctx, payloadGameID)` | Validated game of a call: session var with a session (payload must match), payload without one (`http_key`) |
| `gamectx.Scoped(game, name)` | `name` for `cuvara`, `<game>.<name>` otherwise |
| `gamectx.ErrGameNotAllowed` (3), `ErrGameMismatch` (7), `ErrGamesConfig` (13) | Runtime errors |
| `auth.LoadConfig(ctx)` / `auth.Config` | Env-driven configuration |
| `auth.ErrUnauthenticated`, `ErrInvalidPayload`, `ErrInternal`, `ErrInvalidEmail`, `ErrWeakPassword`, `ErrRateLimited` | Client-facing runtime errors |
| `auth.ProfileCollection`, `ProfileKey`, `StartingLevel`, `DefaultMinPasswordLength` | Constants |
| `auth.TokenRatePerSec`, `TokenBurst`, `TokenIdleTTL` | `gateway_token` rate-limit constants |
| `economy.RPCRewardKill`, `RPCRewardKills`, `RPCSubmitKill`, `RPCGetLeaderboard` | RPC id constants |
| `economy.RewardKillRPC`, `RewardKillsRPC`, `SubmitKillRPC`, `GetLeaderboardRPC` | RPC handlers |
| `economy.ErrServerOnly` | Code `7` error returned to client sessions by the mutation RPCs |
| `economy.SetupLeaderboards(ctx, logger, nk, games)` | Creates `kills_alltime` and `<game>.kills_alltime` for each non-default game in `games` (authoritative), or fails init if an existing board is not |
| `economy.CurrencyGold` | `"gold"`, the unscoped wallet currency key (scoped before every wallet access) |
| `economy.LeaderboardKillsAllTime`, `LeaderboardMigrateEnv`, `GoldPerKill`, `MaxKillsPerBatch`, `CodeKillsOutOfRange`, `ReceiptCollection`, `StatusGranted`, `StatusPartial` | Constants |
| `social.RPCPartyCreate`, `RPCPartyJoin`, `RPCPartyLeave`, `RPCPartyGet` | RPC id constants |
| `social.PartyCreateRPC`, `PartyJoinRPC`, `PartyLeaveRPC`, `PartyGetRPC` | RPC handlers |
| `social.CreateParty` / `JoinParty` / `LeaveParty` / `GetParty` | Party logic against a narrow storage interface (unit-testable without Nakama); each takes the resolved `game` after `nk` |
| `social.Party` / `Party.IsMember(userID)` | Stored party record; `IsMember` is the gateway's dungeon-entry check |
| `social.PartyRequest` / `PartyResponse` | RPC payload types |
| `social.ErrPartyFull`, `ErrAlreadyInParty`, `ErrNotInParty`, `ErrPartyNotFound`, `ErrPartyBusy`, `ErrPartyIDRequired`, `ErrUnauthenticated`, `ErrInvalidPayload`, `ErrRateLimited`, `ErrInternal` | Client-facing runtime errors |
| `social.MaxPartyMembers`, `PartyCollection`, `MembershipCollection`, `MembershipKey` | Constants |
| `social.PartyWriteRatePerSec`, `PartyWriteBurst`, `PartyWriteIdleTTL` | Party mutation rate-limit constants |
| `character.RPCCharacterList`, `RPCCharacterCreate`, `RPCCharacterDelete` | RPC id constants (ADR-31) |
| `character.ListRPC`, `CreateRPC`, `DeleteRPC` | RPC handlers |
| `character.List` / `Create` / `Delete` / `Owns` / `ReadRoster` / `ValidateName` | Roster logic against `character.Store` (StorageRead + StorageWrite); all but `ValidateName` take the resolved `game` after `nk` |
| `character.Character`, `Roster`, `CreateRequest`, `DeleteRequest`, `ListResponse`, `CreateResponse`, `DeleteResponse` | Stored record and payload types |
| `character.MaxCharacterSlots`, `NameMinLength`, `NameMaxLength`, `NamePatternPlaceholder` | **Placeholder** creation limits |
| `character.Collection`, `RosterKey` | Storage location (`Collection` unscoped; resolved with `gamectx.Scoped`) |
| `character.ErrCharacterNotFound`, `ErrRosterFull`, `ErrSlotTaken`, `ErrInvalidName`, `ErrInvalidSlot`, `ErrCharacterIDRequired`, `ErrRosterBusy`, `ErrUnauthenticated`, `ErrInvalidPayload`, `ErrRateLimited`, `ErrInternal` | Client-facing runtime errors |
| `character.RosterWriteRatePerSec`, `RosterWriteBurst`, `RosterReadRatePerSec`, `RosterReadBurst`, `RosterIdleTTL` | Roster rate-limit constants |

### `gateway_token` rate limit

| Limit | Value | Key |
|-------|-------|-----|
| Sustained | `TokenRatePerSec` = 0.2/s (one per 5s) | authenticated user id |
| Burst | `TokenBurst` = 5 | authenticated user id |

Exceeding it returns `ErrRateLimited` — message `"rate limited"`, gRPC code `8`
(`RESOURCE_EXHAUSTED`) — before the payload is parsed. Clients should back off,
not retry immediately.

⚠️ The limiter is **per Nakama process**: N instances admit N x the limit for a
given user. See `docs/DESIGN.md` and ADR-8.

`JWT_SECRET` may be a comma-separated rotation list; Nakama, as the issuer,
always signs with the **first** entry.
