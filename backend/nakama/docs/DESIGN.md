# Nakama Module — Design Decisions

## 2026-08-04 — Auth: realtime token, profile bootstrap, credential validation

### Two token systems, on purpose

Nakama issues its own session token for the **meta** channel (HTTPS/WebSocket:
economy, social, leaderboard). The **realtime** channel (Gateway → game servers)
uses a separate, short-lived token issued by the `gateway_token` RPC.

Rationale:

- The Gateway is a custom Go service; making it validate Nakama session tokens
  would either couple it to Nakama internals or force a network roundtrip per
  connection. Neither is acceptable on the realtime path.
- A separate token keeps the blast radius small: leaking a realtime token grants
  only world entry until `exp`, never economy or account operations.

### Reuse `shared/jwt` rather than a JWT library

`auth/token.go` signs via `shared/jwt.SignWithServer` — the exact function whose
`Verify` counterpart the Gateway calls in `gateway/session.VerifyClientJWT`.

- One implementation ⇒ no claim-name or algorithm drift between producer and
  consumer. The claims are `sub` (user id), `sid` (optional server id), `iat`,
  `exp`; `jwt.Verify` enforces the HMAC and the expiry.
- No third-party JWT dependency inside the Nakama plugin. Go plugins must match
  the host binary's dependency graph exactly, so every extra dependency is a
  version-skew hazard at load time.
- Trade-off: HS256 with a shared symmetric secret means any holder of the secret
  can mint tokens. Acceptable because both Nakama and the Gateway are
  first-party services on a private network. Migrating to RS256/ES256 (Nakama
  signs, Gateway verifies with a public key) is a `shared/jwt` change only —
  neither service's business logic moves.

### Token TTL from `shared/constants.SessionTTL` (1h)

The realtime token's lifetime is the session TTL the Gateway already uses for
its Redis session entries, so a token cannot outlive the session record it maps
to. Clients call `gateway_token` again when re-entering the world; no refresh
flow is needed at MVP scale.

### Config: runtime env first, process env fallback

Nakama injects configured env vars into the request context under
`runtime.RUNTIME_CTX_ENV`, which is the idiomatic source inside a plugin. But
plain `os.Getenv` still works in the container, and the shared loader gives the
same defaults every other module uses. `LoadConfig` therefore layers
`RUNTIME_CTX_ENV` over `shared/config.Load()` — a single knob (`JWT_SECRET`)
with identical semantics across Nakama, Gateway, and GameServer.

### Profile storage schema

| Property | Value | Why |
|----------|-------|-----|
| Collection / key | `player` / `profile` | One record per user; collection reserved for further per-player records (`settings`, `stats`) without a schema change |
| Owner | the user | Nakama's ownership model handles per-user isolation |
| Permission read | `2` (public) | `display_name` and `level` must be visible to other players (party UI, leaderboards) |
| Permission write | `0` (no client write) | Server-authoritative: only plugin/RPC code may mutate progression |
| Fields | `level`, `created_at`, `display_name` | Minimum viable profile; additive JSON fields stay backwards compatible |

`EnsureProfile` is read-then-write and reports whether it created a record, so
the after-auth hooks are idempotent — repeat logins perform one read and no
write. This is deliberately not a blind upsert: an upsert on every login would
reset progression if a field were ever omitted.

The hook never fails a login for a missing user ID (logged at WARN instead); a
storage error *is* propagated, because silently having no profile would break
downstream gameplay code in harder-to-debug ways.

### Validation in `BeforeAuthenticateEmail`

Rejecting malformed emails and short passwords before Nakama touches the
database saves a DB roundtrip and returns a precise error code. Errors are
`runtime.NewError` with gRPC codes (3 `InvalidArgument`, 16 `Unauthenticated`,
13 `Internal`) so clients get proper HTTP/gRPC statuses instead of a generic
500. `mail.ParseAddress` is tightened by requiring the parsed address to equal
the input (rejects `Name <a@b.c>` display-name form) and requiring a dotted
domain (rejects `user@localhost`). Minimum password length is 8, matching
Nakama's own default.

### Testability

Nakama's `runtime.NakamaModule` is a very large interface. Instead of mocking it
wholesale, `profile.go` declares a two-method `profileStore` interface
(`StorageRead`/`StorageWrite`) that `runtime.NakamaModule` satisfies
structurally. Unit tests drive `EnsureProfile` against a small in-memory fake,
and the hooks are tested with a struct embedding `runtime.NakamaModule` (nil)
plus that fake — any unexpected call panics, which is the desired signal.


---

## 2026-08-06 — `gateway_token` rate limiting

Nakama's Go runtime ships no rate limiter, so `auth/ratelimit.go` wires
`shared/ratelimit` to the `gateway_token` RPC.

**Keyed by user id, checked first.** The caller is already authenticated when
the handler runs, so the user id is available and is the right key — an IP key
would collapse everyone behind one carrier NAT into a single bucket. The check
runs before the payload is even parsed, so a rejected call does no work.

**Why limit a cheap RPC at all.** One HMAC costs nothing; CPU is not the
concern. The token *is*. An unbounded `gateway_token` loop is a free oracle for
minting valid realtime credentials, which is exactly the raw material for a
connection flood against the gateway. Limiting issuance is what makes the
gateway's own per-IP limit meaningful.

**0.2/s, burst 5.** A legitimate client calls this once per realtime
connection: at login, and again after a disconnect. Burst 5 absorbs a flapping
mobile link reconnecting a few times in a row; one call per 5s sustained is far
above any real client and far below a scripted loop.

**Package-level singleton.** Nakama registers RPCs as plain functions with
nowhere to hang per-plugin state, and `InitModule` runs once per process — so a
package var has exactly the lifetime we want. `TokenIdleTTL` (10m) must exceed
the bucket's own full-refill time (`TokenBurst/TokenRatePerSec` = 25s), or
eviction would hand an attacker a free reset; `TestTokenIdleTTLExceedsRefill`
pins that invariant.

### ⚠️ Multi-instance caveat

The buckets live in **this process's memory**. With N Nakama instances behind a
load balancer, one user gets N x the limit, because nothing synchronises the
instances. Accepted for the MVP — the deployment tiers in the root `CLAUDE.md`
run a single Nakama instance up to Soft Launch. The production upgrade is a
Redis-backed counter (`INCR` + `EXPIRE` on
`ratelimit:gateway_token:{user_id}`), against the Redis the gateway already
depends on. Tracked in ADR-8.

## 2026-09-07 — Economy RPCs are server-only; kills leaderboard is authoritative

### The boundary a comment did not enforce

`reward_kill`, `reward_kills` and `submit_kill` take the *beneficiary* user id
from the payload, because the game server grants on a player's behalf. Nakama
registers every RPC for both authenticated client sessions and
`runtime.http_key` callers, so until now any logged-in client could call
`reward_kills` with `{"user_id": "<anyone>", "kills": 1000}` — the "internal
RPC" note in `CLAUDE.md` was documentation, not enforcement (audit F01, P0).

The two caller kinds are distinguishable only through the request context: a
client session carries `RUNTIME_CTX_USER_ID`, `RUNTIME_CTX_SESSION_ID` and
`RUNTIME_CTX_USER_SESSION_EXP`; an `http_key` call carries none of them
([Nakama runtime introduction](https://heroiclabs.com/docs/nakama/server-framework/introduction/)).
`economy.requireServerCaller(ctx)` rejects if **any** of the three is set —
not just the user id — so a future Nakama that populates them differently
still fails closed. It runs before `json.Unmarshal`, so a client learns nothing
about the schema and no `WalletUpdate`/`LeaderboardRecordWrite` can be reached;
the tests assert zero mock calls after rejection. The error is gRPC code 7
(`PERMISSION_DENIED` → HTTP 403), distinct from the 16 the auth RPCs use for
"you need a session": here having a session is the problem.

`get_leaderboard` is a read and stays unguarded. `gateway_token` is the
opposite case (client-only, requires a session) and is untouched. The auth
hooks (`AfterAuthenticate*`) write storage but are hooks, not RPCs — Nakama
invokes them, clients cannot — so they need no guard.

Why not check `http_key` itself: the runtime never exposes it to the handler,
and Nakama already verified it before dispatch. Absence of a session *is* the
server credential path.

### Authoritative leaderboard, and why the migration is explicit

`kills_alltime` was created with `authoritative=false`, a second score path
that bypasses the RPCs entirely via Nakama's public `WriteLeaderboardRecord`
(audit F02, P1). It is now `true`. Nakama's `LeaderboardCreate` is idempotent
and leaves an existing board's flags untouched, so flipping the argument
migrates nothing on a running deployment. `SetupLeaderboards` therefore looks
the board up first (`LeaderboardsGetId`) and handles the legacy case
deliberately:

- default: **fail InitModule** with the exact fix in the error. Deleting a
  board destroys its records, and a start-up hook must not decide that on its
  own; silently continuing would leave a P1 hole open with a log line nobody
  reads. The data-preserving fix is a one-row SQL update plus restart
  (`docs/RUNBOOK.md`), because Nakama offers no in-place flag change through
  the runtime or Console.
- `LEADERBOARD_MIGRATE=recreate`: delete + recreate, opt-in, for environments
  whose scores are disposable.

Rollback to an older plugin build is safe against an authoritative board.

## 2026-09-07 — `reward_kills` is exactly-once per batch id

### The problem

`batch_id` was recorded in the wallet metadata and nothing else. The game
server minted a fresh GUID per send and dropped a batch whose answer never
arrived, because with no deduplication the only alternative to *maybe lost*
was *maybe doubled* (audit F06). Both were wrong: a timeout after Nakama
committed lost nothing but the sender believed it had; a timeout before commit
lost the gold for real; and a retry under a new id after a post-commit
connection reset doubled it. Separately, a backlog that grew past
`MaxKillsPerBatch` during an outage was rejected forever (F07).

### Receipt in the same transaction as the grant

The idempotency record is a Nakama storage object — collection
`reward_receipts`, key `batch_id`, owner the rewarded user — written
**create-only** (`Version: "*"`) in the same `nk.MultiUpdate` as the
`WalletUpdate`. Nakama runs a `MultiUpdate` inside one SQL transaction, so
either the gold and the receipt both exist or neither does. That single fact
carries the whole contract:

- a resent id finds its receipt and is replayed — no wallet write;
- two duplicates racing past the lookup both enter `MultiUpdate`; the second
  fails the version check and *its whole transaction rolls back*, wallet
  included, then it is answered as a replay;
- a failed `MultiUpdate` leaves no receipt, so the error really does mean
  "nothing granted" and the resend is granted fresh.

Why storage-plus-`MultiUpdate` and not a dedupe marker written separately: a
marker committed before the wallet loses the gold if the process dies between
the two; a marker committed after it doubles the gold on the same crash. Only
the one-transaction form closes that window, and `MultiUpdate` is the only
supported API that spans storage and wallet in one commit. Why not the wallet
ledger: it is append-only and not queryable by metadata through the runtime.

`batch_id` is therefore **required** now (code 3 if empty). The only caller is
our game server, which always sent one.

### The leaderboard stays outside the transaction

`MultiUpdate` does not cover leaderboards, so the score increment runs after
the commit. Its failure is reported as `status: partial`, never as an error —
an error would invite a wallet retry — and the receipt records
`leaderboard_done: false`. A replay of the same id then retries **only** the
leaderboard and flips the flag on success. Score converges without a second
gold grant. The one residual double-fault (score landed, receipt update
failed, batch replayed) increments the score once more; it is logged and is
the bounded score drift ADR-6 accepts.

### Splitting is the caller's job, but the refusal is machine-readable

`MaxKillsPerBatch` stays at 1000 as the abuse bound. Rejection now uses gRPC
code 11 (`OUT_OF_RANGE`, `CodeKillsOutOfRange`) instead of the generic 3, so
the game server can tell "split this" from "malformed" without parsing the
message. A refused batch never reached the wallet, so the halves may take new
ids.

### What is deliberately not here

- No receipt pruning. One row per granted batch; see the retention note in
  `docs/API.md`. A sweep keyed on `granted_at` is the natural follow-up.
- No sender-side durability. Kills the game server recorded but had not yet
  been acknowledged when it died are gone; that is the game server's window
  to document (`gameserver-dotnet/docs/DESIGN.md`), not Nakama's to close.

## 2026-09-12 — Party: storage RPCs, not the realtime Party API

Nakama ships a realtime (socket) Party API. The party in `social/` does not use
it, for two independent reasons:

1. **There is no Nakama socket to hang it off.** This client talks to Nakama
   over HTTP for every meta service; its two realtime sockets go to the gateway
   and to the game server (ADR-3). A realtime party would mean a third
   connection whose only job is party state.
2. **The gateway has to be able to ask.** Before allocating a dungeon instance
   the gateway verifies that the user entering really is in the party they
   claim. Realtime party state lives in the socket layer and is not addressable
   from a `runtime.http_key` call. A storage-backed party is, which is exactly
   what `party_get` does — it is the one party RPC that accepts both a client
   session and an `http_key` call.

So a party is two storage records and four RPCs over them. See `API.md` for the
record layout.

### The member cap is enforced by a version check, not by a read

The cap is 4 (root `CLAUDE.md`, Social: "Party API (max 4)"). A read-then-write
cap check does not hold it: two players joining a 3-member party at the same
moment both read 3, both compute 4, and both write — 5 members.

Every mutation is therefore one `nk.MultiUpdate` carrying **both** records,
where the party write always carries the storage version read at the start of
that attempt and the membership write carries the create-only version `"*"`.
Nakama rejects the entire update — storage and all — if either version check
fails. So one of the two racing joins commits and the other is rejected,
re-reads a party that now has 4 members, and is answered `party is full`.

The retry loop is bounded at 5 attempts (`maxWriteAttempts`) and **re-reads and
re-validates on every attempt**, which is what makes retrying safe: a stale
read can never commit. The loop's real length is bounded by the number of
players racing on one party, because every winner moves the party closer to
full, at which point the remaining attempts fail fast on the cap instead of
retrying. Exhausting the budget returns code `10` (`ABORTED`) — the one party
error a client should retry.

`social` has a test for this that drives real goroutines through a
version-enforcing in-memory store, holding all racers at the same party version
with a barrier. Dropping either the cap check or the `Version` field from the
party write makes it fail — the first with 6 members in a 4-member party, the
second with admitted joiners missing from the party (a lost update).

### One party at a time, and why joining another one fails

A user is in **at most one** party, enforced by the per-user membership index
(`party_member`/`current`) and its create-only write rather than by scanning
parties.

Joining while already in a different party **fails** with `already in a party`.
It deliberately does not silently move the caller: auto-leaving would make an
additive-looking call destructive — if the caller happened to be leading a
party, a mistyped or replayed join would transfer that leadership away, or
delete the party outright if they were its last member. A client that wants to
switch calls `party_leave` first, and the error names the condition so it can.

Re-joining the party you are **already** in is idempotent success, not an
error, so a client retrying after a timeout is never told "already in a party"
about the party it asked for.

### Leadership and deletion

A party always has exactly one leader, because the gateway allocates a dungeon
per leader. When the leader leaves and others remain, leadership transfers to
`members[0]` after removal — the longest-standing remaining member. No
election, no vote. When the last member leaves, the party record is deleted in
the same update as their index, so a party never outlives its members and a
stale party id reads as `party not found`.

Two torn states are handled rather than ignored, because either would strand a
player: a membership index whose party no longer exists is cleared by
`party_leave` (otherwise that user could never join anything again), and an
index pointing at a party that does not list the user is likewise dropped.

---

## 2026-11-13 — Multi-game auth: the game is a session variable (ADR-33 leg 4, D1 Option B)

One Nakama serves several games (ADR-33). The game travels as the Nakama
session variable `game` (`gamectx.VarGame`), set by the client in `vars` at
login and copied by Nakama into the session token, so every later call carries
it without a payload field the client could change per call.

### Game resolution

| Where | Function | Rule |
|-------|----------|------|
| Before-auth hooks (every method), `BeforeSessionRefresh`, after-auth hooks | `gamectx.GameFromVars(ctx, vars)` | `vars.game`, absent = `cuvara`; must be in `GAMES` |
| RPCs | `gamectx.GameFromContext(ctx, payloadGameID)` | With a session: the session var wins (absent = `cuvara`); a non-empty payload `game_id` that differs is refused (code 7). Without a session (`http_key` caller, e.g. the game server or gateway): the payload `game_id` selects the game (absent = `cuvara`) and context vars are ignored. The result must be in `GAMES` (code 3) |

`GAMES` (`gamectx.EnvGames`) is read like every other plugin knob: runtime env
first, process env only when the runtime env has no `GAMES` key.

- **Absent = `cuvara` only.** A Nakama with no `GAMES` behaves exactly as before
  ADR-33: every existing login works and `gateway_token` mints no `gid`.
- **Set = exactly the list.** `cuvara` is not implied. Implying it would make it
  impossible to run a stack that does not serve the original game, and an exact
  list is what an operator reads in the config.
- **Invalid = start-up failure.** `InitModule` parses `GAMES` before registering
  anything, so a typo cannot ship a Nakama that refuses every login. If an
  invalid value is still met at request time, it is logged and the client gets
  code 13, never the raw config error.

**Why check in every before-auth hook and not only in `gateway_token`.** A
session for a game outside the list would otherwise exist and reach every meta
RPC (economy, roster, party) before anything refused it. Refusing at login keeps
an unknown game out of the session entirely. Every method the runtime exposes is
hooked, including those the client does not use yet (Apple, Facebook, Game
Center, Google, Steam, custom), so adding a login method later cannot open a
bypass. `gateway_token` checks again through `GameFromContext`, because the
allow-list can shrink while a session is alive.

**Refresh.** A refresh with `vars` omitted or empty keeps the refresh token's
vars: over JSON and protobuf an empty map cannot be told apart from an absent
one, so Nakama copies the token's vars into the new session and the game
survives. A non-empty `vars` object replaces them and is validated like a login.
The plugin's check on a non-nil empty map (default game must be in `GAMES`) is
harmless and stays: the session keeps its game either way, so the check can only
refuse a refresh, and only when `cuvara` is missing from `GAMES`. What the
plugin sees is unit-tested; that real Nakama carries the vars across a refresh,
including an empty `vars` object, was proven against real Nakama 3.40.0 on
2026-11-14 by `TestSessionRefresh_GameVarLocalStack` (`RUNBOOK.md`).

### `gid` in `gateway_token`

The game the RPC resolved is minted as the `gid` claim through `shared/jwt`
`SignWithGame` (ADR-33 leg 1), so the gateway and game server read it from the
token without a roundtrip, as with `cid`. `gid` is **omitted for `cuvara`**: a
default-game token is byte-for-byte what it was before, and verifiers read an
absent `gid` as `cuvara` (`Claims.Game()`). The request's optional `game_id` can
only confirm the session game, never pick another one.

### Scoped names (D4 Data under B)

`gamectx.Scoped(game, name)` returns `name` for `cuvara` and `<game>.<name>`
otherwise. Keeping the default game's names bare means no migration of existing
data; the dot cannot appear in a game id (`^[a-z][a-z0-9]{1,23}$`), so a scoped
name never collides with a bare one.

The per-game profile is created on the first game-scoped login by the
after-authenticate hooks **and** by `gateway_token`, because an account created
for one game that later logs in to another through a method without an
after-auth hook (or before this change) would otherwise reach the game with no
profile.

**Open follow-up: `EnsureGameProfile` duplicates `EnsureProfile`.** Both do the
same idempotent read-then-write; `EnsureGameProfile` only adds the scoped
collection and a nil-store check. `EnsureProfile` has no production caller left
(the hooks and `gateway_token` all call `EnsureGameProfile`), only tests. Folding
it into `EnsureGameProfile(ctx, nk, "cuvara", …)` or removing it is not settled
here.

## 2026-11-13 — Multi-game data: every game-scoped name goes through `Scoped` (ADR-33 leg 4, D4 Data under B)

One Nakama, accounts shared across games, data scoped per game (ADR-33 D4
Option B). The auth leg above scoped the profile; this leg scopes everything
else the plugin stores.

### One resolver, no fallback

Every collection, wallet currency key and leaderboard id in `character/`,
`economy/` and `social/` is built by `gamectx.Scoped(game, name)` at the call
site, from an unscoped constant (`character.Collection`, `economy.CurrencyGold`,
`ReceiptCollection`, `LeaderboardKillsAllTime`, `social.PartyCollection`,
`MembershipCollection`). No code uses a bare constant as a storage name.

| Data | `cuvara` | other game |
|------|----------|------------|
| Profile (`EnsureGameProfile`) | `player`/`profile` | `<game>.player`/`profile` |
| Roster (roster RPCs and `gateway_token`'s `character.Owns`) | `characters`/`roster` | `<game>.characters`/`roster` |
| Wallet currency (`reward_kill`, `reward_kills`) | `gold` | `<game>.gold` |
| Receipts (`reward_kills`) | `reward_receipts` | `<game>.reward_receipts` |
| Party and membership index | `party`, `party_member` | `<game>.party`, `<game>.party_member` |
| Kills board (`submit_kill`, `reward_kills`, `get_leaderboard`) | `kills_alltime` | `<game>.kills_alltime` |

- **No fallback across games.** A read for game `foo` never looks at the bare
  name when `foo.*` is empty: an empty roster is an empty roster, not a reason
  to read `characters`. A fallback would let one game see another's data, and
  would make "this account plays this game" impossible to tell from storage.
- **The default game is untouched.** `Scoped("cuvara", name) == name`, and
  ledger metadata gains `game_id` only for a non-default game, so existing
  objects, the existing board, the existing wallet key and the existing
  payloads are byte-for-byte what they were. No migration.
- **A roster belongs to one game, and so does a party.** `gateway_token` checks
  `cid` against the session game's roster only, so a character created in one
  game cannot be played in another. Party and membership records are both
  scoped and written in the same `MultiUpdate`, so a party cannot span games;
  the membership index is per game, so a user can be in one party per game.
- **Leaderboards are created, not discovered.** A Nakama leaderboard must exist
  before a record is written, so `SetupLeaderboards` creates
  `<game>.kills_alltime` for each non-default game in `GAMES` at start-up, with
  the same authoritative check and `LEADERBOARD_MIGRATE` rule as
  `kills_alltime`. `kills_alltime` is always ensured, even if `GAMES` omits
  `cuvara`, so dropping `cuvara` from the list never deletes its board.

### Where the game comes from

- **Client RPCs** (`character_*`, `party_*`, `get_leaderboard`) use the session
  var through `GameFromContext`. `party_join` and `party_get` accept a
  `game_id` that must match it, since they share `PartyRequest` with the
  gateway's call.
- **Server-to-server RPCs** (`reward_kill`, `reward_kills`, `submit_kill`, and
  `party_get` from the gateway) have no session, so the payload's optional
  `game_id` selects the game, absent = `cuvara`. Old callers that omit it keep
  landing on `cuvara`, and old Nakama builds ignore it, so the game server and
  gateway can ship the field before or after this plugin.
- The resolved game is always checked against `GAMES` (code 3) before any
  storage, wallet or leaderboard access, and after the server-only guard and
  the payload's own checks, so a malformed call still gets its specific error.

### Accepted risk: one `NAKAMA_HTTP_KEY` for every game

The server-to-server RPCs trust the payload `game_id` only because the caller
holds `runtime.http_key` (`economy.requireServerCaller`). Nakama has one such
key, so on a shared stack any game's server can credit any game's wallet or
write any game's board. ADR-33 D4/D7 accept this for games the studio itself
operates; a game that needs isolation from it gets its own stack, and with it
its own Nakama and key (D7 criteria).

## 2026-11-26 — Economy v1: catalog, ledger, operator RPCs, purchases (ADR-34, Nakama leg)

ADR-34 (`backend/docs/ARCHITECTURE-DECISIONS.md`) splits the economy between
Nakama and the game server. This note records how the Nakama leg is built; the
contract (names, payloads, errors, collections) is `API.md` → *Economy v1*.

### Placement by holder

Every currency in the catalog declares a `holder`: `account` or `character`.
Nakama owns **account-held** currencies only — they live in the Nakama wallet,
scoped per game (`gamectx.Scoped`). Character-held currencies and items live in
the game server's game-state Postgres, which Nakama cannot see. That one rule
decides every routing question:

- `economy_apply` and `admin_wallet_adjust` accept account currencies only; an
  item or a character currency is `wrong_holder`, never silently dropped.
- `admin_deliver` is the opposite: character-held resources only. It writes a
  `deliveries` object that the game server pulls (`delivery_list_pending`),
  applies as its own changeset with the delivery id as operation id, and acks
  (`delivery_ack`). Nakama never edits game-state.
- `purchase_validate` splits a bundle: account entries go through
  `ledger.Apply`, the rest becomes a delivery, both in the same `MultiUpdate`.
- `reward_kills` v2 grants only the account entries of a reward table; the game
  server grants the character entries and items from the same table itself.

### Receipts and `economy_state` serialisation

`ledger.Apply` is the single write path for account currencies (economy_apply,
admin adjust, purchases). It copies the `reward_kills` idiom: a create-only
receipt in `economy_receipts` written in the **same** `MultiUpdate` as the
wallet change, so the receipt exists if and only if the grant happened, and a
resend is answered from the receipt (`replayed: true`) without writing.

Receipts alone do not make caps and the no-negative rule hold: two different
operations for one user can both read balance 90 under a cap of 100 and both
add 10. Nakama's wallet update has no compare-and-set, so every apply also
writes a per-user `economy_state/state` object **with the version it read**
(`*` when absent). Two concurrent applies for one user cannot both win that
version check: the loser's whole `MultiUpdate` fails, it re-reads and retries
(at most `econ.MaxApplyAttempts` = 3 attempts), and the checks run against the
fresh balance. Nakama's own negative-balance refusal in `MultiUpdate` remains a
second line of defence. `reward_kills` writes `economy_state` only when a
granted currency has a cap, so the v1 path with no catalog is the unchanged
transaction.

### The conservative "previously published" held rule

ADR-34 decision 2 forbids removing an item or currency that players hold and
changing a held currency's holder. Nakama cannot count holdings: character
currencies and items are in game-state Postgres, and scanning every wallet on
publish does not scale. So "players hold it" is approximated by "it was in the
current published catalog": a publish may never drop a currency or item id the
current version has (`resource_removed`) nor change a present currency's holder
(`holder_changed`). Content is retired with `deprecated: true` instead, and
deprecated entries stay valid references. This refuses some removals that
would have been safe (an item nobody ever got); that is the intended trade —
a wrong refusal costs a deprecation flag, a wrong acceptance orphans player
property. Publishes are serialised by `expected_version` plus the version check
on `economy_catalog/current`; every version is also kept immutable under
`v<n>` so a receipt's `catalog_version` can always be resolved.

### Purchase idempotency

A store transaction is granted at most once per game, keyed by
`purchases/<store>.<transaction_id>` (system-owned, create-only) and written in
the same `MultiUpdate` as the wallet change, the receipt (operation id
`purchase.<store>.<transaction_id>`) and any delivery. A resubmitted receipt —
the client retrying after a timeout, or a store resending — finds the record
and returns the stored result; a record owned by another user is refused
(`purchase_owned_by_other_user`), which stops a leaked receipt being redeemed
on a second account. The beneficiary always comes from the session, never the
payload. Apple and Google validation go through Nakama's own validators with
`persist=true`; Steam is an interface (`SteamTxnClient`) with no wired client
in v1. The `fake` store exists for dev and tests and is refused unless the
runtime env `ECONOMY_FAKE_PURCHASES=true`.

### Before-hooks on storage

Every economy object is written with read/write permission `0`, so a client
cannot read or overwrite one. Permission `0` does not stop a client **creating**
an object in its own space — e.g. `economy_receipts/<operation id>` before the
server writes it, which would turn the real grant into a "replay" of nothing.
`BeforeWriteStorageObjects` and `BeforeDeleteStorageObjects` therefore refuse
(code 7) any client request naming a system collection in any game scope; the
match is on the part after the last `.`, so it fails closed for game ids not in
`GAMES`. Server runtime writes do not go through before-hooks.

### Wiring

`InitModule` sets `ledger.CatalogSource = catalog.Load` before any RPC is
registered; the package default is the built-in catalog so `ledger` has no
import of `catalog` and its tests need no published document. Until the first
publish every path behaves as before ADR-34: `gold` only, 10 gold per kill.

### Out of scope (v1)

- Game-state holdings: Nakama never reads or writes character currencies or
  items; deliveries are the only hand-over.
- A Steam HTTP client and any store credential; refunds and chargebacks
  (store notifications) are not consumed yet.
- Vendors, offers, loot and level curves are validated and published here but
  executed by the game server.
- Season resets, inventory in Nakama storage and the Redis Streams
  `inventory_changed` event.
- Multi-instance rate limits: `catalog_get` and `purchase_validate` limits are
  per process, like the other limiters (ADR-8).

## 2026-12-22 — Social wire-up: moderation, chat, friends, guild, matchmaking (ADR-37)

The five packages were built as independent legs. This note records how `InitModule`
puts them together and the choices that are not visible inside any one package. The
contract is `API.md` → *Social, moderation and matchmaking (ADR-37)*.

### Hook ownership: one before-hook per API

Nakama keeps **one** before-hook per API, so registering a second hook for the same API
silently replaces or conflicts with the first. Ownership is therefore fixed:

| API | Owner |
|-----|-------|
| Friend APIs (`AddFriends` … `ImportSteamFriends`), `StatusFollow` | `friends` |
| Group APIs (`CreateGroup` … `ListUserGroups`) | `guild` |
| `ChannelJoin`, `ChannelMessageSend` (before and after), `ChannelMessageUpdate`, `ListChannelMessages` | `chat` |
| `MatchmakerAdd` (before and after), `MatchmakerRemove`, `PartyMatchmakerAdd`, `PartyMatchmakerRemove`, `MatchCreate`, `MatchJoin`, `MatchDataSend` | `matchmaking` |
| `PartyCreate`, `PartyJoin` (disabled realtime messages, ADR-37 decision 1) | `main.go` (`registerDisabledParty`); the storage party in `social` is the only party |
| `WriteStorageObjects`, `DeleteStorageObjects` | `ledger`, which **composes** the guards |

The storage hooks are the one API several packages need. `moderation` and `guild` export
predicates only (`moderation.IsProtectedCollection`, `guild.IsGuildCollection`) and do not
register storage hooks themselves (`guild.BeforeWriteStorageObjects` exists but is not
registered); `ledger` calls `econ.IsSystemCollection`, then `moderation.IsProtectedCollection`,
then its own list of the other server-written social collections (`friends.FriendCollection`,
`matchmaking.TicketCollection`, `matchmaking.MatchCollection`, `chat.WhisperRoomCollection`,
`social.PartyCollection`, `social.MembershipCollection`; none of those packages imports
`ledger`, so there is no cycle), then `guild.IsGuildCollection`. Each of these collections is
owned by a user, and Nakama lets a client create an object it owns when none exists, so each
must be refused. Economy, moderation and social refusals share the
`system_collection: <collection>` error; guild keeps `guild.ErrGuildCollection`. Every
refusal is code 7. `characters` and `player` are deliberately not guarded: they predate
ADR-37 and the client may write its own profile. A new server-written collection is added
to `ledger`'s list, not to a new hook. `main_test.go` asserts that no realtime id or before-hook is registered twice.

### Reader adapters: which way each fails

`chat` and `matchmaking` take small interfaces so they do not import each other's
storage. `main.go` supplies the adapters:

| Dependency | Adapter | On a read error |
|------------|---------|-----------------|
| Party membership (chat party rooms) | `chat.SocialPartyReader()` over the storage party of `social` | **Closed**: code 13, join or send refused |
| Guild membership and game (chat guild channel) | Nakama groups: metadata `game`, member list | **Closed**: code 13. An unknown group answers like another game's group, so ids cannot be probed |
| Mute and ban (chat) | `moderation.Cache` (10 s), both scopes | **Closed**: code 13 (the cache never stores an error) |
| Block (chat whispers) | `friends.Blocked` | **Closed**: code 13 on the whisper join; the send re-check refuses too |
| Ban (matchmaking tickets) | `moderation.IsBanned`, uncached | **Closed**: code 13, no ticket |
| Map catalog (chat zone rooms) | none (`nil`) | **Open by design**: any well-formed map id is accepted |

The only fail-open choice in the running plugin is the map catalog. A zone room carries
no secret: joining `zone.<game>.<map_id>` for a map that does not exist reaches nobody.
The guard that matters is the game in the room name, and that is checked.

### Moderation cache versus uncached gates

`moderation.Cache` (10 s, bounded to 100000 entries, re-evaluates the cached `until`
values on every read so a ban still ends on time) is used **only** on the chat path,
which reads moderation on every join and send. A new mute or ban therefore takes up to
10 s to reach chat on each Nakama instance (the ADR-37 figure).

Every **gate** reads storage fresh: `gateway_token` (so no token is minted for a banned
user), `moderation_check` (the gateway at `MsgAuth`), `moderation_get`, and the matchmaker
ticket. A gate is the point where a decision is final for a login or a queue slot, and
those calls are rare compared with chat sends, so the extra read costs little and a
stale answer would cost a banned player a session.

### Known limitations

- **Map catalog is `nil`.** `chat` accepts any well-formed map id for a zone room. A real
  catalog needs the game's map list in Nakama, which no leg owns yet.
- **Default word list only.** The filter is `chat.DefaultWords` (`ass`, `damn`, `hell`,
  `shit`): a small English placeholder, not a moderation policy. The list is a snapshot at
  construction; per-game lists exist in the package (`chat.WordList`) but are not
  configured from env. The authoritative filter is this Go list; the client-side filter in
  `Shared.GameLogic` is cosmetic only.
- **Per-process limiters.** The chat send limiter (1/s, burst 5), the `report_player`
  limiter and the friends and guild buckets live in process memory (ADR-8). N Nakama
  instances give one user N times the rate, and N moderation caches can each lag a mute by
  10 s. Accepted for the single-instance MVP.
- **Game-scope ban and kick end no Nakama socket.** A presence does not carry the session
  variable `game`, so only an account-scope ban or kick disconnects Nakama sockets. A game
  ban still refuses chat, social RPCs and new tokens, and the gateway evicts its own
  sockets from the event feed.
- **The event feed settles for 2 s.** `moderation_events` holds back the newest 2 s so a
  reader cannot move its cursor past an event that commits late. An action that takes
  longer than that to commit can still be skipped; the gateway's `MsgAuth` check bounds
  the loss to one live session.
- **No client RPC to read a missed match record.** A client that was offline when
  `match_found` was sent cannot ask for it later.
- **Expiry sweep needs a caller.** `moderation_lift_expired` runs only when something
  calls it (`RUNBOOK.md` → *Moderation operations*). Until the sweep or a lazy read runs,
  an expired account ban still holds Nakama's native ban, so the user cannot authenticate
  even though the timer is over.
- **Nakama behaviours not yet proven on a running server** (they are `to verify` in the
  package docs and in ADR-37 section 9, and are not claimed here): index query syntax and
  paging, that `MultiUpdate` updates storage indexes, that `UsersBanId` ends live sockets
  and `UsersUnbanId` clears the ban, the notification stream mode used to list a user's
  sockets, that a server-side `ChannelMessageSend` bypasses the realtime hook, the
  `ChannelJoin` target rewrite, the realtime hook ids, and what a `MatchmakerMatched`
  return of `""` does. The integration legs verify them.

## 2026-12-23 — Analytics events export: login and purchase to Redis (ADR 0004 F3)

Hosting-platform ADR 0004 exports tenant analytics events through the Redis stream
`events:analytics`. Nakama writes two of them, `login` and `purchase`, from the new package
`analytics`. Contract: `API.md` → *Analytics events export (ADR 0004 F3)*; configuration:
`RUNBOOK.md` → *Analytics events export*.

- **Hand-written RESP client.** The emitter uses a minimal RESP2 client (AUTH and XADD only)
  over `net.Dialer`, not a Redis library. The Nakama plugin ABI lock requires every package
  that Nakama itself links to match Nakama's version exactly; a third-party client would add
  such packages. The package links only the standard library, `nakama-common` and the
  module's own `econ` and `shared/constants`. `miniredis` is a test-only dependency.
- **The caller never waits on Redis.** The login hook returns an error to the client when
  `afterAuthenticate` fails, so a Redis fault must not reach a login. `Login` and `Purchase`
  return nothing, build the payload (HMACs and one `json.Marshal`) and do a non-blocking send
  into a bounded queue of 4096 events. They never touch Redis on the caller's goroutine.
- **Drop-oldest.** When the queue is full, the oldest queued event is dropped and the new
  one is kept (`queue_full`), as `RedisEventStream` does on the game server.
- **Drain.** One goroutine does the XADDs: 3 attempts per event, 50 ms then 100 ms apart,
  with a 500 ms dial deadline and a 500 ms command deadline (AUTH and XADD each). An event
  is given up after at most about 4.65 s (about 1.65 s on a live connection) and counted
  `publish_failed`.
- **Drop counters by reason:** `no_sink` (emitter disabled or closed), `queue_full`,
  `publish_failed`, `encode_failed`. `Published` counts successes. One warning per 30 s at
  most is logged; it never contains the payload, the key or the password.
- **Best effort into Redis.** An event can be lost (Redis down, a Nakama restart with a
  non-empty queue). ADR 0004 "Consequences" accepts this. The stream is bounded by
  `MAXLEN ~` (default 20000) under Redis `noeviction` (ADR-4).
- **Exception to a TEAM.md rule.** `backend/TEAM.md` says the Nakama plugin makes no
  outbound network calls. This feature is the one ADR 0004 exception: a connection to
  Redis, inside the tenant stack only. No other outbound call is added.
- **Personal data.** Only pseudonyms leave Nakama (keyed HMAC-SHA256 over
  `ANALYTICS_PLAYER_KEY`). The raw user id and the store transaction id enter only the HMAC.
  Never emitted: IP address, email address, device id, username or display name, chat or
  free text, store transaction id, position data, raw Nakama user id, price. Tests assert it.
- **Limitations.** No persistence of the queue; no per-event retry beyond the drain bound;
  counters are in memory (read through `Emitter.Dropped` and `Published`), not exposed as a
  metric endpoint.

## 2026-12-25 — Admin console player search is exact-match only

`admin_player_search` (F5 admin console) matches the user id and the exact username only, and returns at most 2 players. The reason is the runtime: Nakama's Go runtime has no user search API. `UsersGetId` and `UsersGetUsername` resolve ids and usernames exactly, and there is no listing, prefix or display-name query. A prefix or display-name search would need either a direct SQL query against the Nakama `users` table, which this plugin does not do (storage and runtime APIs only), or a separate index.

Character names live in per-user `characters` storage objects, so finding a player by character name needs an index written at character creation. That index is future work. Until then the console finds a player by user id or exact username, and shows the roster of the resolved game only. The 128-byte query bound and the 2-result cap keep one call cheap.
