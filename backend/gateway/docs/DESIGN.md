# Gateway — Design Decisions

## 2026-12-22 — Matchmaker match entry through `party_id` (ADR-37 decision 5)

### Context

Nakama's matchmaker groups players into a match and stores a match record
(`backend/nakama/matchmaking`). Those players must land in **one** dungeon
instance. ADR-26 already does that for a storage party: members share an instance
keyed by the party id, elected by an allocation claim. The match needs the same
guarantee without a wire change, a new frame or a new client error string.

### Decisions

- **Prefix dispatch in `party_id`.** `EnterWorldRequest.party_id` = `m:<match id>`
  names a match; anything else is a storage party. Storage party ids are hex and
  never contain `:`. `MatchIDFromPartyID` returns the bare id; a bare `m:` returns
  false and is treated as an unknown match, never as a storage party id.
  `wire.proto` and the protocol version do not change. `MatchPartyPrefix` lives in
  `gateway/transfer` for now because ADR-37 places it in `backend/shared`, which is
  outside the paths of this task; a follow-up moves it. It must equal
  `matchmaking.MatchPartyPrefix` in `backend/nakama`, and a test pins the literal.
- **`match_get` contract.** `NakamaParty.GetMatch` calls the server-to-server RPC
  `match_get` with the same HTTP client as `party_get` (same `NAKAMA_URL`,
  `NAKAMA_HTTP_KEY`, `NAKAMA_TLS_PIN` rules; no second constructor). The body is
  the same double-encoded JSON string: `{"game_id", "match_id"}`, with the bare id.
  The reply carries `match_id`, `game_id`, `content`, `members`, `created_at`,
  `expires_at` (Unix seconds).
- **Error classes.** Nakama code 5 (not found) or HTTP 404 → `ErrPartyUnknown`.
  Code 9 (failed precondition: expired) → `ErrMatchExpired`, which wraps
  `ErrPartyUnknown`. A reply for another game → `ErrPartyUnknown`. A reply whose
  `expires_at` is not in the future by the **gateway's** clock → `ErrMatchExpired`,
  so a Nakama clock that runs behind cannot extend the entry window. Every other
  failure (codes 13, 7, 3, other non-2xx, decode failure, transport, a reply for a
  different match id) is a wrapped error that matches no sentinel, so the client
  gets the retryable `internal error` and not a refusal, exactly like
  `classifyPartyError`.
- **`EntryChecker`.** `PartyMembership` keeps its method set, because test doubles
  in the `server` package implement it. A new optional interface,
  `EntryChecker.CheckEntry(ctx, gameID, partyID, userID, contentID) (Entry, error)`,
  adds the content check and the deadline. `NakamaParty` implements both:
  `IsMember` answers an `m:` id from `match_get` (a bare `m:` returns
  `ErrPartyUnknown` with no call; every other id goes to `party_get` unchanged), and
  `CheckEntry` checks membership first, then content. `AssignDungeon` uses
  `EntryChecker` when the membership implements it, `IsMember` otherwise. Order
  matters: a non-member gets `ErrNotAPartyMember` and never learns the content; a
  member who asks for other content gets `ErrMatchContentMismatch`, which wraps
  `ErrNotAPartyMember`. Both reach the client through the existing
  `enterWorldErrorMessage` mapping (`not a member of that party`,
  `party does not exist`); `server/` needs no change.
- **Index key is the full `m:<id>`.** `AssignDungeon` keeps the whole `partyID`
  string as the instance index and claim key. A match and a storage party can
  never collide, and the ADR-26 election gives one `AllocateDungeon` per match.
- **Instance TTL bounded by the match deadline.** For a match, `Entry.Deadline`
  is the match's `expires_at`. The match → instance mapping TTL becomes
  `min(configured TTL, time.Until(deadline))`, floored at 1s. After the deadline
  `match_get` refuses everyone, so a longer mapping would only point at an instance
  nobody can enter. The allocation claim TTL is **not** bounded and stays
  `DefaultAllocationClaimTTL`: a claim shortened to the deadline could lapse while
  the winner is still in `AllocateDungeon`'s registration wait (up to the
  allocation-wait timeout), and a polling member would then win a second election
  and allocate a second pod. A claim that outlives the deadline is harmless, since
  nobody gets past `match_get` to reach the election. A deadline already past when checked returns `ErrMatchExpired`
  with no claim and no allocation. A storage party has a zero deadline and keeps
  `DefaultInstanceTTL` and `DefaultAllocationClaimTTL` unchanged. `DungeonDeps.Now`
  is the injectable clock; nil means `time.Now`.
- **Unclaimed instances are not reaped by the gateway.** If a match is allocated
  and nobody enters before the deadline, the gateway does nothing more: the
  game server's empty-dungeon shutdown ends the instance. The gateway keeps no
  timer or per-match state beyond the index entry, so it stays stateless (ADR-3).
- **`registry/` is unchanged.** `AllocateDungeon(game, contentID)` already
  allocates one instance; the election makes it one per match id.

### Consequences

- Match entry needs the same Nakama channel as dungeon entry and moderation. With
  `NAKAMA_URL` or `NAKAMA_HTTP_KEY` unset, dungeon entry is off and so is match
  entry. The startup line `dungeon entry enabled` now carries `match_entry=true`.
- Each match entry costs one `match_get` call per member, and storage parties still
  cost one `party_get`. Neither is on the login or gameplay path.
- The client sees no new error string; a client that already handles the party
  errors handles match entry.

## 2026-12-22 — Moderation: a ban check at MsgAuth and live eviction (ADR-37 decision 3)

### Context

Nakama owns the moderation records (game bans, account bans, mutes, kicks;
`backend/nakama/moderation`). The gateway is the one place every login passes, so
it refuses a banned user there and removes a user who is banned or kicked while
connected. ADR-3 still holds: tokens are verified locally and no gameplay packet
crosses the gateway. The ban check is the **first Nakama call on the login path**;
it is bounded and has an explicit fail policy.

The code is split so neither side imports the other: `server` defines
`ModerationChecker` and `EvictModerated`; `moderation` holds the Nakama client and
the poller and drives `server` through a small `Sink` interface; `cmd/gateway`
wires them. Moderation is off when `NAKAMA_URL` or `NAKAMA_HTTP_KEY` is unset: the
gateway logs one startup warning, makes no call and adds no per-login metric.

### Decision 1 — the check runs at MsgAuth, before the session is claimed

`handleAuth` verifies the JWT, admits the game through `GAMES`, then calls
`moderation_check` for `(game, user)` and decides on its `banned` field only (a
game ban or an account ban). It runs **before** `ClaimGameSession`, so a banned
user creates no session and cannot evict a legitimate earlier login through the
duplicate-login path. A ban is refused with `AuthResponse.Error = "banned"`; no
proto change and no new frame.

The call has its own deadline, `GATEWAY_MODERATION_TIMEOUT` (default 1s), well
inside the auth budget and far below the heartbeat window, because the read loop
that carries `MsgPong` is blocked while it runs.

### Decision 2 — fail policy: open by default, closed by choice

If Nakama gives no answer in time (timeout, connection error, non-2xx):

| `GATEWAY_MODERATION_FAIL` | Result | Metric |
|---|---|---|
| `open` (default) | The login is admitted and a warning is logged (once per connection, at debug after that) | `result=error_open` |
| `closed` | The login is refused with `moderation_unavailable` | `result=error_closed` |

Open is the default because moderation is an enforcement layer on top of a game
that must stay playable: a Nakama outage must not lock every player out. The cost
is explicit: **while Nakama is unreachable, a banned user can log in**. Two
mechanisms close that gap once Nakama answers again:

- **Fail-open recheck.** A connection admitted fail-open is marked unchecked
  (`ClientConn.ModerationUnchecked`) and gets **one** background recheck. It asks
  `moderation_check` again, each try under the policy timeout, first after 2s
  and then with doubling delays capped at 30s, until Nakama answers. Banned: the
  connection is evicted like a ban event but **without the grace rule** (Decision
  5): `MsgKick`/`MsgDisconnect` `account_banned` on the socket, plus one
  `session_superseded` on `events:kick` when its session names a server and a
  `jti`. Not banned: the mark is cleared and the recheck ends. The recheck also
  ends when the connection closes, when its identity changes (re-auth into another
  game or user, eviction, teardown; it is bound to the login's session token), and
  on `Shutdown`, which waits for it. This covers a user banned **before** the
  outage, whose ban event was applied before the login and never arrives again.
- **Ban events re-check.** A ban issued during the outage is delivered by the feed
  once Nakama is back (Decision 3). Its action time is before the fail-open login,
  so the grace rule alone would spare that login; for a ban the gateway asks
  Nakama first (Decision 5).

Choose `closed` where even this window is worse than an outage. Any other value of
the variable is a startup error, not a silent default, so a typo cannot select
the opposite posture.

### Decision 3 — a cursor poller turns the Nakama feed into evictions

A live session cannot be found by Nakama (it does not know the gateway), so the
gateway polls `moderation_events` every `GATEWAY_MODERATION_POLL` (default 5s).
One stream per configured game (`scope=game`, `game_id` = that game) plus one
account stream (`scope=account`). Each tick, per stream, it reads pages after its
cursor until a page is shorter than the limit (at most 10 pages per tick, the
rest next tick), applies each `ban` or `kick` event, then persists the cursor.
Events of other kinds, and events with no user id, are skipped. A failing stream
is counted and logged and does not stop the others.

- **Start at newest.** With no stored cursor the poller asks Nakama for the
  newest event id and starts after it: a gateway that boots must not replay
  history and evict users banned a month ago whose ban has since been lifted and
  who logged in again (a login that the MsgAuth check answered is not banned as of
  the check; a fail-open login is covered by its own recheck, Decision 2). If
  Nakama is down at boot the poller
  retries each tick; an unknown start is never read as "from the beginning".
- **Cursor persistence.** Cursors are stored in the session store (Redis in
  production, memory in dev) under
  `gateway:moderation_cursor:{gatewayID}:{scope}:{game}` with a 7-day TTL, so a
  dead gateway id does not leak keys. A restart with a **stable** `--instance-id`
  resumes at the saved cursor and misses nothing. A gateway that restarts with a
  new id starts at the newest event (above); a ban issued in that window is still
  refused at MsgAuth, and only a session that was already live and is never
  re-authenticated is exposed. Use a stable instance id.
- **At-least-once.** The cursor is saved after a page is applied, so a crash
  between the two replays the page. Replay is harmless (Decision 5).
- **Fan-out.** An account event applies to every game in `GAMES`: the poller calls
  `EvictModerated` once per configured game for the user.
- **Nakama settle window.** Nakama holds back events younger than 2 seconds, so
  the effective latency from a ban to a kick is up to the settle window plus one
  poll interval (about 7s with defaults). Lower the poll interval for faster
  eviction; each gateway makes `games + 1` calls per interval.

### Decision 4 — eviction path

`EvictModerated(ctx, game, userID, kind, at)` handles one `(game, user)`:

1. Read the game-scoped session first. Closing the local socket runs the
   disconnect cleanup that deletes it.
2. **Local socket.** Find this gateway's connection for the user and game and, if
   it authenticated before `at` + grace (or the grace rule does not apply,
   Decision 5), evict it exactly once (the CAS guard the
   duplicate-login path uses, so two paths cannot evict the same socket twice):
   `MsgKick` then `MsgDisconnect` with reason `account_banned` (ban) or
   `moderator_kick` (kick), then release the session it owns.
3. **Game server.** If the session names a server and a join-token `jti` and was
   created before `at` + grace (or the grace rule does not apply), publish **one** `session_superseded` on
   `events:kick` in the existing `SessionSupersededEvent` shape (game, user,
   server, jti, old gateway, this gateway). No new field, so game servers need no
   change. No `gateway_kick` is published: each gateway polls the feed itself and
   evicts its own sockets.

The session record, not the socket, drives step 3, so the game-server kick is
published by whichever gateway sees the event first, even if the user's socket is
held by another gateway. The game server ignores a `jti` with no live connection,
so two gateways publishing for one session is safe.

### Decision 5 — the grace rule

The rule: a login (socket or session) that started at or after
`at + ModerationKickGrace` (5s) is spared. `at` is the event's `seq` (Nakama time,
nanoseconds); the grace covers clock skew between Nakama and the gateway and the
settle window. It makes replay and late delivery safe, and it applies differently
per kind:

- **kick**: the rule always applies. A kick is not a ban, so a user who logged in
  again after the kick must not be evicted by a replayed or late kick event.
- **ban**: a login after a ban can exist, because the MsgAuth check may have
  failed open during a partition. So when a checker is configured and the rule
  would spare a socket or a session, `EvictModerated` first asks
  `moderation_check` for the user's current status, under the policy timeout:

  | Answer | Effect |
  |---|---|
  | banned | evict without the rule (socket and game-server publish) |
  | not banned (the ban was lifted since) | the rule applies: a replayed old ban must not evict a user who was unbanned and logged in again |
  | error or timeout | evict without the rule: a ban event is authoritative, so the failure goes toward enforcement |

  The re-check runs only when the rule would change the outcome, so a ban that
  finds only older logins costs no extra Nakama call. Without a checker the rule
  applies as for a kick.

A fail-open recheck (Decision 2) never applies the rule: it acts on its own login
only, and only on a "banned" answer.

### Metrics

| Metric | Labels | Meaning |
|---|---|---|
| `gateway_moderation_checks_total` | `result=ok\|banned\|error_open\|error_closed` | One per MsgAuth check (none when moderation is off) |
| `gateway_moderation_check_duration_seconds` | — | Round trip of the check, including timeouts |
| `gateway_moderation_polls_total` | `scope=game\|account`, `result=ok\|error` | One per stream per tick |
| `gateway_moderation_evictions_total` | `kind=ban\|kick`, `path=local\|game_server` | A socket closed, or a game-server kick published |

`gateway_auth_duration_seconds` gains `result=banned` and
`result=moderation_unavailable`. Labels are closed sets: no user, game or event id.

### Consequences

- A Nakama outage costs one `GATEWAY_MODERATION_TIMEOUT` of added login latency
  per login until the client's timeout trips; with `open` nobody is locked out.
- Nakama sees one `moderation_check` per login and `(games + 1) / interval` poll
  calls per gateway. Both are cheap reads; neither touches the gameplay path.
- Shutdown cancels the poller and waits for it before the stores are closed.
  `Gateway.Shutdown` also waits for running fail-open rechecks; each ends on
  shutdown, and an in-flight check is bounded by the policy timeout.
- Fail-open rechecks are not counted in `gateway_moderation_checks_total`, which
  counts logins; an eviction by a recheck is counted in
  `gateway_moderation_evictions_total{kind="ban"}`. During an outage each fail-open
  connection retries at most once per 30s once the backoff reaches its cap
  (about 30s after login).
- Not covered here: mutes (chat is enforced by Nakama's chat hook, not the
  gateway) and bans on a game server that no gateway has a session for.

## SGL compatibility at EnterWorld (2026-12-22)

### Context

The registry carries each pod's `sgl_id` (the `Shared.GameLogic` content id) and its
`engine_contract` (`MAJOR.MINOR`). The client now sends both in `EnterWorldRequest`
(`sgl_id`, `engine_contract`). Until now only the game server compared the join's id with
its own, after the client had been sent to it and had dialled it. A client on the wrong
build then learned it at the game server, with no hint of what the fleet runs.

> **This supersedes** the statement "The registry reader itself never compares" in
> `backend/shared/docs/DESIGN.md` (registry `sgl_id` / `sgl_version` notes). The gateway's
> registry reader now compares at EnterWorld. That shared file is outside the gateway
> task: the integration commit must keep the sentence in line with this section (task
> gw-wire already reworded it to point here; confirm that in the integration commit).

### Decision 1 - a pure compatibility function, one policy

`registry.CheckCompat(policy, client, server)` is pure and deterministic. It returns a
`CompatDecision` with an outcome (`match`, `not_checked`, `mismatch_refused`,
`mismatch_warned`), a reason (`sgl_version_mismatch` or `engine_contract_mismatch`, empty
without a mismatch) and the server judged. Rules:

- SGL id: both set means exact string equality. Empty means "not checked".
- Engine contract: same MAJOR, and server MINOR >= client MINOR. A newer server serves an
  older client of the same MAJOR; an older server never serves a newer client.
- The SGL id reason wins when both dimensions mismatch.
- The policy is two flags. `--require-sgl-id` (default false) turns an empty **client**
  value into a mismatch. `--sgl-mismatch=refuse|warn` (default `refuse`) decides what a
  mismatch does.

**Why an empty value is "not checked" by default.** Clients that predate the fields, and
pods that predate the registry fields, must keep working through a rollout. Failing closed
on empty would take a fleet offline for a field it has not shipped yet. `--require-sgl-id`
is the switch an operator throws once every client sends the fields.

**Why a malformed server value is a mismatch.** An empty server value says "unknown". A
non-empty value that is not `MAJOR.MINOR` says the pod is misconfigured, and the gateway
cannot prove compatibility. Admitting would hide a deployment fault; refusing surfaces it
(the refusal log line names the value). A malformed **client** value is a mismatch for the
same reason, even when the server value is empty. Client strings are untrusted: logs cut
them at 128 bytes (`registry.LogValue`).

### Decision 2 - selection prefers a compatible server; refusal only when none is

`FindServerFor(ctx, game, map, client)` replaces the compat-blind lookup (`FindServerGame`
is `FindServerFor` with an empty client, which the default policy admits). After the usual
defence-in-depth checks (scope, wrong map, wrong game), the servers are split into
compatible (decision has no mismatch: `match` or `not_checked`; a warned mismatch is **not**
compatible here) and the rest.

- At least one compatible server: the existing capacity and selection rule runs over the
  compatible set only. `multiServer` is still computed over **all** servers of the map, so
  the #203 rule (lowest `ServerID`, load-blind, when the map has more than one server)
  is kept inside the compatible set. A mixed fleet therefore assigns the compatible server
  whatever the `ServerID` order or load.
- All compatible servers full: `ErrNoServerAvailable`, **not** a mismatch. The client is
  compatible and the map is full; the existing "do not retry" semantics apply.
- Servers exist, none compatible: pick the best candidate with the same rule over all
  servers, preferring one with capacity. In `refuse` mode return a `CompatError` carrying
  the decision for that candidate. In `warn` mode return the candidate if it has capacity
  (else the usual all-full error); the warned admission is counted and logged at mint.
- No servers: unchanged, the allocation path.

`selectRegisteredServer` keeps its signature and stays compat-blind for the allocation
code; the compat-aware variant is separate, so the allocation path cannot change by
accident.

### Decision 3 - the same check after allocation and on the dungeon path

Allocation stays compat-blind and single-flight per `(game, map_id)`: followers of other
builds share one allocation and one pod. After it, the caller checks the allocated server
with `CheckBuild`. A refused client gets the typed error; the pod stays registered and
serves compatible clients.

**No `rememberMismatch`.** The allocation-mismatch memory records a fleet fact ("this fleet
does not serve this map") with a TTL, and refuses every client for that map. A build
mismatch is a **per-client** fact: the next client may carry the right build. Remembering it
would refuse compatible clients for the whole TTL.

`transfer.assignMapServer` always runs `CheckBuild` on the server it ends up with, before
the transport check and before minting, so a preselected server (a reused slot reservation,
the coordinated path) is judged the same way. On the coordinated path the check also runs
before `ReserveSlot`: a refused client holds no slot. The dungeon path
(`DungeonAllocator.CheckBuild`, `DungeonDeps.Client`) checks an existing party instance and
a fresh allocation before minting. No path mints a token for a refused client.

### Decision 4 - the reply echoes the server's build

On refusal the response carries `server_sgl_id` and `server_engine_contract` of the best
candidate; on success, of the assigned server (also when the client was admitted
unchecked). The client can say "the server runs X" instead of a bare error. See `API.md`
for the table. The refusal strings are client-safe by construction: `clientSafeAssignError`
maps a `CompatError` to its typed reason first and never forwards the error text.

### Decision 5 - warn mode is the rollout path

`--sgl-mismatch=warn` admits a mismatching client, counts `mismatch_warned` and logs one
`WARN` line naming both values. Run it first to see how many clients and pods would be
refused, then switch to `refuse`. One counter, `gateway_sgl_compat_total{outcome}`, with
the four outcomes; exactly one increment per EnterWorld that reaches a decision. One log
line per refusal (`enter world refused: sgl compatibility`); the generic assignment-error
line is not written for it.

### Defence in depth

The game server's own check of the join's `sgl_id` against its own stays. The gateway check is earlier and gives a typed answer;
it does not replace the server's. A client that bypasses the gateway's decision, or a race
with a pod replacement, still meets the server check.

### Not done

- Deploy passthrough of `--require-sgl-id` and `--sgl-mismatch` (manifests, compose, env
  files) is not part of this change. It is an open question for the run lead; until then
  both flags keep their defaults (admit legacy clients, refuse mismatches).
- The game server and the registry writer are unchanged by this section.

## 2026-12-16 — Tenant allocation scope and the GameServerAllocation seam

The scope key is the existing **game id** (ADR-33): a tenant hosts one or more
games. The request's game comes from the authenticated `gid` claim, never from
an EnterWorld field. The server's game comes from the existing `game_id` registry
hash field, written by the C# pod from `GAMESERVER_GAME_ID`. Missing values on
either side mean `cuvara`. No new claim, registry field, key format or wire
message is needed; sharing this identity avoids two competing tenant labels.

The allocation boundary comes from gateway configuration:
`GATEWAY_TENANT_SCOPE` is a comma-separated set validated like `GAMES`, and
`--tenant-scope` overrides it, including an explicit empty flag. The binary parses
it with `registry.ParseScope`, logs the effective scope at startup, and passes
`registry.WithScope` to the registry service. Invalid scope or any `GAMES` entry
outside a configured scope is fatal before backend construction. `GAMES` remains
the authentication allow-list; scope does not enable an additional game.

Empty scope is unscoped and preserves the existing one-tenant behavior, including
the default game's unlabeled entries. With scope configured, a request outside
it fails with `ErrOutOfScope` before any registry read or allocation; the gateway
maps that error to the existing terminal `no server available for map` message.
Candidate admission requires the requested game to be in scope and the server's
normalized game id to equal that game. A foreign-game entry returned by a game's
map index is rejected loudly as `ErrFleetMapMismatch` (an inconsistent index),
without allocating a replacement. Allocated map and dungeon servers receive the
same ownership check. This preserves the existing fail-closed mismatch path.

**Default-deny across scopes includes unlabeled entries:** Redis normalizes an
absent `game_id` to `cuvara` under ADR-33, so an unlabeled entry belongs only to
that default tenant. It is denied for every other tenant, even when erroneously
returned from that tenant's map index. A scope containing `cuvara` may admit it
for a `cuvara` request. The scope does not reinterpret legacy registrations or
change the shared Redis store contract.

Today's one-stack-per-tenant deployment (own gateway and Redis) makes scope
defense in depth. With a shared Redis registry or a shared gateway it becomes
a load-bearing allocation boundary; a shared gateway's scope may contain several
games, but each assignment still requires an exact request/server game match.

`registry.ServerAllocator` provides the backend-neutral method
`Allocate(context.Context, GameServerAllocation) (GameServerAllocationStatus, error)`.
`RegistryService` implements it over the existing Redis or memory registry.
The shape follows Agones `allocation.agones.dev/v1` GameServerAllocation:

| Gateway type/field | Agones mapping and registry behavior |
|---|---|
| `GameServerAllocation.Selectors` | `spec.selectors[]`, tried in order; first successful selector wins |
| `GameServerSelector.MatchLabels` | `spec.selectors[].matchLabels`: required `rpg-mmo/game` and `rpg-mmo/map`, derived from existing game and map ids; other labels are rejected |
| `GameServerSelector.GameServerState` | `spec.selectors[].gameServerState`: accepts empty, `Ready`, or `Allocated`; Redis uses its existing live/capacity checks, since hashes do not contain Agones lifecycle state |
| `GameServerAllocation.Scheduling` | `spec.scheduling`; informational for Redis, which retains ADR-2 least-loaded selection with deterministic server-id tie-break |
| `GameServerAllocationStatus.State` | `status.state`: `Allocated` on success, `UnAllocated` plus `ErrNoServerAvailable` when all selectors miss, `Contention` plus `ErrServerStarting` while registration is pending |
| `GameServerName`, `Address`, `Ports` | `status.gameServerName`, `status.address`, `status.ports[]`; registry server id and split host/port, with one port named `game` |
| `GameServerAllocationStatus.Server` | Registry-only, excluded from JSON; carries the pod's identity, transport and capacity metadata required for assignment |

`NewGameServerAllocation(gameID, mapID)` constructs one `Ready` selector.
The request struct represents Agones's spec fields, not its full Kubernetes
resource envelope. A later Agones implementation can wrap those fields in a
GameServerAllocation resource, submit it, translate status back to this type,
then obtain `Server` metadata from the selected pod's own registration. It must
preserve scope admission and self-registration validation before returning an
assignment. Consumers can select that implementation behind the same interface;
this change does not replace the existing low-level Agones fleet allocator.

The seam delegates to the existing `FindServerGame` path. It retains the 4.1
single-flight allocator's per-(game, map) coordination, fenced Redis leases,
bounded self-registration wait, watcher tracking and ADR-2 rule that a full live
map never causes a second world to be allocated. Scope is checked before that
path and again on selected registrations; it introduces no parallel allocation
or session-ownership mechanism. Existing `FindServer`, `FindServerGame` and
`AllocateDungeon` signatures remain available.

## 2026-12-16 — Cross-instance duplicate-login kick (ADR-17, ADR-20)

### Context

**Current behaviour (before this change).** `handleAuth` reads the existing session
record `session:{game?}:{user}` with `GetGameSession` (`server/server.go:940`), kicks and
publishes, then writes a fresh record with `CreateGameSession` (`server/server.go:980`),
a plain `SET` with `SessionTTL` (`session/manager.go:73`). Read and write are two
separate store operations, so the last writer wins.

- **Same gateway.** When `existing.GatewayID` equals the own id, `kickLocalUser`
  (`server/server.go:1058`) sends `MsgKick` then `MsgDisconnect` (both
  `reason=duplicate_login`, `sendKickAndClose`, `server/server.go:1087`) to the old
  socket, clears its identity and untracks it. Re-auth on the same socket is not a
  duplicate.
- **Game server half (ADR-20).** `publishSupersede` (`server/kick.go:28`) publishes
  `session_superseded` on `events:kick` when the old record has `server_id` and
  `join_token_jti`.
- **Gateway to gateway (ADR-17, 2026-09-04).** When the old record names another
  gateway, `publishSupersede` also calls `publishGatewayKick` (`server/kick.go:62`),
  which publishes `gateway_superseded` on `events:gateway_kick` with the same payload.
  Every gateway's `KickConsumer` (consumer group `gw:{gateway_id}`,
  `server/kick_consumer.go:110`) acts when `old_gateway` is itself and calls
  `FindAndCloseConnection(game, user, jti)` (`server/server.go:647`), which evicts the
  socket only when its `JoinTokenJTI` equals the event jti.

**Gaps.** Five problems remain, and this decision closes all of them:

1. **No kick before EnterWorld.** `publishSupersede` returns early without `server_id`
   or `join_token_jti` (`server/kick.go:29`), and `FindAndCloseConnection` refuses an
   empty jti (`server/server.go:652`). A user authenticated on gateway A but not yet in
   a world is never kicked when they log in on gateway B.
2. **Login race.** A and B both read "no session", both `SET`. Both sockets stay live
   and nobody is kicked.
3. **Successor clobbering.** The superseded socket on A later runs `cleanupSession`
   (`server/server.go:706`), which does a plain `DEL` and removes B's record.
   EnterWorld's `UpdateGameSession` (`server/server.go:1270`) and the refresh paths
   (`checkSession`, `server/server.go:849`; `refreshSessionOnPong`,
   `server/server.go:803`) read-modify-write or extend a record that B now owns.
4. **A lost signal never converges.** If the `gateway_superseded` event is lost (stream
   down, consumer not started, event processed before the socket was tracked), A's
   socket stays live for its whole life.
5. **No cross-instance kick metrics.** Only `gateway_kick_publish_total` exists, and it
   counts the game-server half (`events:kick`).

### Decision 1 — the session record carries a fencing token

The session record stays the one key it is today: no new Redis key, ADR-4 unchanged.
`session.SessionData` gains `owner_token` (`json:"owner_token,omitempty"`): a random
128-bit hex token minted per successful `MsgAuth`. The record's `gateway_id` names the
owner instance; `owner_token` is the fencing token. After login, every write or delete
a gateway does to the record is conditional on `owner_token` equal to the token its
socket holds. A superseded owner can no longer touch the successor's record. The TTL
stays `constants.SessionTTL`, sliding.

### Decision 2 — `SessionOwnershipStore` primitives (`shared/storage`)

A new optional interface next to `SessionStore` adds four operations. Each conditional
operation compares its token with the stored value's `owner_token`. An empty token, an
absent key, and a value that is not a JSON object with a string `owner_token` never
match. A non-match is `(false, nil)`, never an error.

| Operation | Effect |
|---|---|
| `Swap(key, value, ttl)` | Writes `value` and returns the previous value atomically (`nil` when absent) |
| `SetIfOwner(key, token, value, ttl)` | Replaces value and TTL only while `owner_token == token` |
| `RefreshIfOwner(key, token, ttl)` | Extends TTL only while `owner_token == token` |
| `DeleteIfOwner(key, token)` | Deletes the key only while `owner_token == token` |

`MemorySessionStore` implements them under its mutex. `redisstore.SessionStore`
implements `Swap` with `SET ... GET` (or a Lua script) and the three conditional
operations with one Lua script each, using `cjson.decode` inside `pcall`. TTLs are in
milliseconds, rounded up, as in `redisstore/allocation.go`. A store that does not
implement the interface (test fakes) makes the manager fall back to today's
`Get` + `Set`, `Delete` and `Refresh` calls.

### Decision 3 — login claims, then verifies (`handleAuth`)

`SessionManager` gains `ClaimGameSession`, `ReleaseGameSession`,
`RefreshOwnedGameSession` and `UpdateOwnedGameSession`; the old methods stay.
`ClientConn` holds the token (`SessionToken()`), set with the identity and cleared by
`ClearIdentityGame`. The order in `handleAuth` is:

1. `ClaimGameSession` mints the token and `Swap`s the new record in. It returns the
   previous record. This replaces the `GetGameSession` + `CreateGameSession` pair. Redis
   serialises two concurrent `Swap`s, so exactly one login sees the other as `prev`.
   A store error stays `session creation failed`.
2. If `prev` exists and its `owner_token` is not this socket's own token (same-socket
   re-auth is not a duplicate):
   - **Own gateway:** kick the local socket whose `SessionToken()` equals
     `prev.OwnerToken`. For a legacy `prev` with an empty token, keep today's rule:
     any other tracked socket of the user.
   - **Another gateway:** publish `gateway_superseded` on `events:gateway_kick`
     **always**, no longer gated on `server_id` or `join_token_jti`. The payload gains
     `old_session_token = prev.OwnerToken`.
   - **Game server half unchanged:** `session_superseded` on `events:kick` when `prev`
     has `server_id` and `join_token_jti`. The gateway payload is built separately so
     the `events:kick` payload keeps its shape for the C# consumer.
3. Set identity and token on the connection, then `trackUser`.
4. **Post-claim verify.** Read the record once more. If it exists and its `owner_token`
   is not this login's token, a newer login won while this one was being tracked. Evict
   with `sendKickAndClose(cc, duplicate_login)`, clear identity, and send no
   `AuthResp OK`. This closes the window where the other gateway's kick event arrives
   before `trackUser`. A store error here fails open.
5. Send `AuthResp OK` as today.

Two simultaneous logins on two gateways end with exactly one live socket: Redis orders
the two `Swap`s, and the later login kicks the earlier one by event or by the earlier
login's own post-claim verify.

### Decision 4 — the kick event names the session, not the join token

`SessionSupersededEvent` gains `OldSessionToken` (`json:"old_session_token,omitempty"`),
used on `events:gateway_kick` only. `ConnectionCloser` takes the token as a fourth
argument. `FindAndCloseConnection` matches on `cc.SessionToken()` when the token is
present, so a stale event for an older login is a no-op. When the token is empty (an
event from an older gateway during a rolling deploy) it keeps the jti rule. Eviction
uses the existing `sendKickAndClose(cc, duplicate_login)` two-frame sequence. Kick
reason, `MsgKick` and `MsgDisconnect` frames are unchanged: **no wire change**. Pub/Sub
is not used (ADR-5); the Streams consumer group stays.

The implementation rechecks the token/jti under the connection identity lock
before marking an eviction. A per-socket latch counts and queues it once when
stream redelivery races an ownership check. Token lookup also checks accepted
connections when overlapping local auth handlers tracked in a different order
from their claims. A socket already marked for eviction cannot acquire a new
identity; an in-flight claim on that socket is released conditionally.

### Decision 5 — fenced cleanup, refresh, update and convergence

- `cleanupSession` calls `ReleaseGameSession(token)`. A superseded socket never deletes
  the successor's record.
- `checkSession` reads the record on every non-heartbeat frame. Absent keeps today's
  "session expired". A different `owner_token` (when the socket holds a token) means
  superseded: evict with `duplicate_login`, metric path `ownership_check`. Otherwise it
  calls `RefreshOwnedGameSession`. Store errors fail open, as today.
- `refreshSessionOnPong` calls `RefreshOwnedGameSession`. On `owned=false` it reads the
  record and evicts when another owner holds it. This bounds a lost kick signal to
  `sessionRefreshInterval` (1 minute) for an idle socket, so signal loss converges.
- EnterWorld's session update calls `UpdateOwnedGameSession`. `owned=false` means the
  socket was superseded while the assignment ran: evict with `duplicate_login` and do
  not send `EnterWorldResp`. The client never receives the join token, so no game server
  connection starts for a superseded login.

### Decision 6 — metrics

- `gateway_duplicate_login_kicks_total{game, path}`: one per evicted socket. `path` is
  `local` (same gateway, in `handleAuth`), `remote` (closed by the kick consumer),
  `self_check` (post-claim verify) or `ownership_check` (`checkSession`, pong refresh or
  EnterWorld update found another owner).
- `gateway_gateway_kick_publish_total{result}`: `ok` or `error` for `events:gateway_kick`
  publishes. `gateway_kick_publish_total` keeps counting `events:kick`.
- The `game` label goes through the existing `GameLabel` cardinality guard.

### Consequences

- **One replica.** Every `prev` is local, so login behaves as today: local kick, same
  reason, same frames. The visible differences are fixes only: a superseded socket no
  longer deletes the successor's record. The memory backend implements the same
  interface.
- **Crashed owner.** Login never asks the old owner anything: it `Swap`s the record.
  A dead gateway cannot block a new login. The kick event for the dead owner goes
  unread, which is harmless, and its stale record expires by TTL if no login replaces
  it.
- **Rolling deploy.** A new gateway publishes `old_session_token`; an old gateway
  ignores the unknown field and uses the jti rule. A legacy record without `owner_token`
  never matches a conditional operation, so only a new login can replace it.
- **No new Redis key and no wire change.** `wire.proto` and the protocol version stay.
  The `events:kick` payload for game servers is unchanged.
- **Out of scope.** Game server duplicate handling (C#), the hostPort exposure question
  and Redis topology (ADR-17) stay open.

## 2026-11-13 — EnterWorld is routed per (game, map) (ADR-33 leg 3, routing)

### Context

The session entry below admitted configured non-default games but still routed
EnterWorld by map id only, so a game-B player asking for `map_01` could be handed
game A's `map_01` server, with a join token signed by the one shared join secret.
Map ids are chosen per game, so collisions are expected, not exotic.

### Decision

- **The game comes from the session, never the request.** `handleEnterWorld` reads
  user, state and game under one lock (`ClientConn.IdentityGame`). `MsgEnterWorld`
  and `wire.proto` are unchanged (ADR-33 D1 item 3, option C).
- **Ids are validated before anything observes them.** `MapID` (also the dungeon
  content id when `PartyID` is set) must pass `gameid.ValidMapID`
  (`^[A-Za-z0-9_-]{1,64}$`) before any registry read, party RPC or allocation; a
  refusal is `invalid map id`. The id becomes part of a Redis key and an allocation
  request, so it is checked at the boundary rather than trusted downstream.
- **A game without a join keyring is not routable.** `transfer.JoinKeyrings` holds
  `cuvara`'s keyring (`JOIN_TOKEN_SECRET`) and one per other game
  (`JOIN_TOKEN_SECRET_<GAME>`). `For(game)` never falls back to `cuvara`'s keys: a
  fallback would let every game's servers verify every other game's tokens. A
  configured game without one is refused with `game not routable` before lookup.
  Startup warns on a missing secret (the game stays unroutable). A key shared
  between `JWT_SECRET` and any join keyring, or between two games' join keyrings, is
  **fatal** (MG-02, see "Two secrets, not one").
- **Lookup is by (game, map).** `FindServerGame` → `FindByGameAndMapID`, whose
  non-default index is `servers:map:{game}:{map_id}` while `cuvara` keeps
  `servers:map:{map_id}`. Next to the existing "entry serves another map" check,
  `findServer` refuses an entry whose `game_id` differs (`ErrFleetMapMismatch`):
  the index is keyed by game, so such an entry means the store is lying, and it is
  refused rather than filtered, as for maps.
- **Fleets are per (game, kind).** `cuvara` keeps `ALLOCATOR_FLEET_MAP`,
  `ALLOCATOR_FLEET_DUNGEON` and `ALLOCATOR_NAMESPACE`, so no deployed setting
  changes. Another game reads `ALLOCATOR_FLEET_MAP_<GAME>`,
  `ALLOCATOR_FLEET_DUNGEON_<GAME>` and `ALLOCATOR_NAMESPACE_<GAME>`, the namespace
  defaulting to `<ALLOCATOR_NAMESPACE>-<game>` (ADR-33 D7). An unset fleet fails with
  `ErrKindNotConfigured` naming the game and the setting. Env only: per-game flags
  would multiply with `GAMES`.
- **Allocation is checked against the game twice.** The allocated GameServer name
  must carry the `<game>-` prefix for a non-default game (`gameid.ValidServerID`),
  and the pod's own registry entry must report the requested game. The second check
  is the one that matters, because the pod self-registers under its fleet's game;
  the first catches a wrong fleet before the registration wait. A map-path game
  mismatch is remembered like a map mismatch, since a fleet's game is as fixed as
  its map. The mismatch memory and allocation single-flight are keyed by
  `(game, map)`.
- **Dungeons follow the same rules.** `AllocateDungeon(game, contentID)` picks the
  game's dungeon fleet and refuses a server of another game. A cached party →
  server mapping whose server now belongs to another game is refused and
  **released**, so the next member allocates afresh instead of hitting the same
  stale mapping. `party_get` gets `game_id` so Nakama answers for that game's party.
- **Join tokens carry `gid` only for non-default games.** `cuvara` tokens keep their
  claim set byte for byte, so game servers and tests that predate ADR-33 are
  unaffected.
- **`server_down` names the game.** The watcher stores each tracked server's
  `ServerInfo` rather than its map id, so the event still carries `game_id` after
  the registry entry (the only other source of it) has expired. Allocated dungeon
  servers are now tracked too.
- **Metrics:** `gateway_enter_world_total` and `gateway_allocations_total` take the
  routed game; dungeon allocations are now counted.

### Consequences

- Default-game deployments need no new settings and see no wire or token change.
- Adding a game to `GAMES` is not enough to route it: it also needs
  `JOIN_TOKEN_SECRET_<GAME>` on the gateway (and the same value on that game's
  servers), plus `ALLOCATOR_FLEET_MAP_<GAME>` when allocation is on.
- The game server compares `gid` with its own game and refuses a mismatch with
  `Token is for a different game` (ADR-33 leg 2). The per-game join secret is defence
  in depth on top of that check. A shared key is refused at startup (MG-02).
- Fixed in passing: an expired session cleared the connection identity but left its
  `(game, user)` entry in `userConns`; `checkSession` now untracks it like teardown.

## 2026-11-13 — Sessions, duplicate login and kicks are scoped by game (ADR-33 leg 3)

### Context

ADR-33 lets one account play several games against the same backend. The gateway
token now carries an optional `gid` claim (absent = `cuvara`), but the gateway kept
one session per user (`session:{user_id}`) and one tracked socket per user, so a
login to game B would have read game A's session, published a supersede for it and
kicked the game-A socket.

### Decision

- **Admitted games are configuration.** `GAMES` (comma-separated, mirroring Nakama's
  `GAMES`; absent = `cuvara` only) is parsed at startup; any invalid entry refuses to
  start. `handleAuth` refuses a verified token whose game is not configured with
  `game not configured` (reason `game_not_configured`) before touching the session
  store. Routing is not game-aware yet, so admitting an unknown game would hand it a
  map server of another game.
- **The game is latched with the character.** `SetAuthenticatedGame` stores `gid`
  next to `cid` under the connection lock; `ClearIdentityGame` returns and clears both
  atomically, so teardown keeps the exactly-once property of `ClearIdentity`.
- **Session key.** `constants.SessionKey(game, user)`: `session:{user_id}` for the
  default game, so existing records and every default-game reader keep working, and
  `session:{game}:{user_id}` otherwise. Creation, validation, pong refresh, the
  EnterWorld update and destruction all use the connection's game.
- **Duplicate login is per (game, user).** Detection reads only the same game's
  session; `userConns`, `trackUser` / `untrackUser` / `findUserConn`, `kickLocalUser`
  and disconnect cleanup are keyed by `(game, user)`. Logging into game B therefore
  never reads, supersedes or kicks game A, on one gateway or across two. A socket that
  re-authenticates into another game or account untracks its previous key first, so a
  later login to the old game cannot find and evict it.
- **Kicks carry the game, and the cross-gateway close is jti-guarded.** Every
  `SessionSupersededEvent` written has `game_id`, `cuvara` included. The
  `events:gateway_kick` consumer closes only the `(game_id, user_id)` connection whose
  last join-token jti (recorded at EnterWorld, cleared on re-auth and teardown) equals
  the event's. Before this the consumer closed whatever socket the user had, so a kick
  delivered after the user's newer login on that gateway had entered a world closed
  the new login; the jti makes it a no-op, the same guard the game server uses.
- **Metrics take the verified game only.** The four result-labelled families gain
  `game`, mapped through `GAMES` with everything else as `other`. Label values come
  from configuration, never from a client, so cardinality is bounded by `GAMES` + 1.

### Consequences

- Default-game behaviour is unchanged apart from the explicit `game_id` in kick
  events and the new `game` label.
- A gateway without `cuvara` in `GAMES` refuses default-game logins. That is the
  configuration asking for it, not a fallback.
- A connection that never entered a world has no jti and is never closed by a
  `gateway_kick` event. Publishers only emit for sessions with a jti, so no such
  event exists for it.
- ~~Until l3-routing, a configured non-default game is routed by map id only.~~
  Resolved by the routing entry above: EnterWorld is routed per `(game, map)`, a game
  without a join secret is refused with `game not routable`, and
  `gateway_allocations_total` records the requested game.

## 2026-10-08 — TCP-only listener; gameplay is KCP/UDP only (ADR-32)

### Context

Realtime gameplay moved to KCP over UDP **only**, with no TCP fallback. The
gateway hop (auth + redirect) never was gameplay, and a transport knob on it
only offered ways to misconfigure the deployment: `GATEWAY_TRANSPORT=kcp` moved
the client's login hop to UDP, which no shipped client speaks, and
`ALLOCATOR_TRANSPORT` had been inert since 2026-08-17.

### Decision

- `Gateway.Run` always listens with `transport.KindTCP`, wrapped in TLS when
  `GATEWAY_TLS_CERT`/`_KEY` are set (ADR-23). `server.WithTransport`,
  `server.WithTransportKey`, `AgonesConfig.Transport` and the flags
  `--transport`, `--allocator-transport`, `--transport-key` are removed.
- Stale environment is checked at startup (`checkRemovedTransportSettings`):
  `GATEWAY_TRANSPORT` set to anything but `tcp` is **fatal**; `tcp` warns
  "obsolete and ignored"; any `ALLOCATOR_TRANSPORT` warns and is ignored;
  `TRANSPORT_KEY` on the gateway warns that it does nothing here (the key belongs
  to the game servers and clients).
- Assignment validates the selected registry entry with
  `transport.ValidateGameplay` **before** minting a join token, for map and
  dungeon assignment alike (`transfer.checkGameplayTransport`). An entry whose
  `transport` is empty, `tcp` or unknown fails with `transfer.ErrServerTransport`;
  the client gets `server_transport_unsupported` and the server id is logged. No
  token is burned and nothing falls back.
- `EnterWorldResponse.Transport` is therefore always `kcp`. The allocator stamps
  `transport.Gameplay` on its (informational) `ServerInfo`; the announced entry is
  still the pod's own registration.

### Consequences

- The empty string no longer means TCP anywhere. A game server registered
  before the migration, or a hand-written registry entry without `transport`,
  is not assignable until it re-registers as `kcp`.
- The boot line logs `transport=tcp gameplay_transport=kcp`. The posture
  remedy for a plaintext listener is TLS, no longer "set `TRANSPORT_KEY` and
  `--transport kcp`".

## 2026-08-27 — server_down is consumed: eviction, not just detection (#236)

### Context

The watcher (below) *published* `server_down`, but the only consumer —
`Gateway.OnEvent` — logged and counted. Nothing pruned the assignment path, so
`FindServer` kept returning the dead address until the registry key's 15s TTL
expired; each burnt client cost a single-use join token plus up to 10s of
connect timeout per attempt. Detection without consumption bought nothing.

### Decision — evict on consumption, and fix the watcher's error split first

`Gateway.OnEvent` now recognises `Type == registry.ServerDownChannel` and calls
`RegistryService.Evict(ctx, gameID, serverID)` with the event's normalised `game_id`
(absent = `cuvara`). Evict calls `DeregisterForGame` on the store, which atomically
removes the entry and its map-index membership only when the stored owning game
matches (ADR-33; MG-03 in `backend/docs/MULTI-GAME-CROSS-REVIEW.md`), and untracks
the watcher entry only for that game (`UntrackServerForGame`). An absent entry is
success; an entry now owned by another game is left untouched and logged, so a stale
`server_down` of game A can never delete game B's registration of the same server id. Eviction is **idempotent** —
duplicate events and multiple consuming gateway instances are harmless — and it
is deliberately **not a deny-list**: a server that re-registers or resumes
heartbeating afterwards is alive by definition and becomes assignable again
through the normal Register/FindServer path. A failed eviction logs and falls
back to TTL expiry, the pre-fix behaviour, so the event is degraded rather than
lost. The registry write is bounded by `serverDownEvictTimeout` (5s) because
`OnEvent` runs on the relay's consumer goroutine.

**Order mattered.** The watcher used to treat *any* `GetServer` error as death.
Unconsumed, that was only a noisy log line; consumed, one transient Redis blip
would have published a false `server_down` for every tracked server and the new
consumer would have evicted them all — a new outage mode. So the watcher now
publishes (and untracks) only on `storage.ErrNotFound`; every other error is
logged and the server stays tracked
(`TestRegistryWatcher_TransientErrorKeepsTracking`).

What is still true: detection is not *early* — `GetServer` only fails after the
TTL has already expired in the store. What eviction buys is that every gateway
instance's assignment path is pruned the moment the first watcher notices,
instead of each instance independently waiting out its own view of the TTL, and
that the watcher poll (5s) beats a client walking into the address in the
remaining window.

## 2026-08-22 — The registry watcher is wired in, so a dead server leaves the gateway's view before its TTL

### Context

`registry.RegistryWatcher` polls the servers the gateway knows about, notices one
that has disappeared from the registry and publishes a `server_down` event. It
had four passing unit tests and **no caller outside them** (#204):
`NewRegistryWatcher` was never invoked by `cmd/gateway`, so `Start` never ran in a
real gateway. Server death was therefore observable only when the registry TTL
expired, and until that moment the gateway kept handing clients the address of a
server that would not answer — the window that produces the split-map fault fixed
in #203.

### Decision — wire it, and route every construction through one function

Agones health checks cover **pod liveness**. The gateway's **registry view** is a
separate thing, and an entry lingering there until TTL is exactly the state that
misroutes clients. Prompt removal is what keeps that window small, so the watcher
is kept and wired rather than deleted.

`cmd/gateway.wireRegistry` is now the only place the binary constructs a
`RegistryService`. It builds the watcher, attaches it with `registry.WithWatcher`
and starts its poll loop on the process-wide context; shutdown cancels that
context and then blocks on `watcher.Stop()` before the stores are closed. Making
it the sole construction site is deliberate: the previous failure mode was wiring
that could vanish without anything failing, and now removing the call breaks the
build while removing the watcher inside it fails `TestWireRegistry_*`.

### Decision — the tracked set comes from lookups, not only from registration

`RegistryService.RegisterServer` / `DeregisterServer` track and untrack, but in
production **the gateway never registers a server**: game servers self-register
straight into Redis (ADR-2), and those two methods have no non-test callers. A
watcher fed only by them would poll an empty set forever. So `FindServer` also
tracks the server it returns — the moment the gateway learns a server exists is
the moment it hands its address to a client, which is also the only server whose
death the gateway has any reason to care about.

### Poll interval against the heartbeat TTL

`watchPollInterval` = **5s** against `constants.ServerHeartbeatTTL` = **15s**, a
**3x** margin. The relationship, not the constants, is what matters: a poll at or
above the TTL would always lose the race to expiry and the watcher would be a
no-op that still costs a registry read per server per tick.
`TestWatchPollInterval_ShorterThanHeartbeatTTL` pins it so it cannot silently
invert when either value is retuned.

### Consequences

- `server_down` is published through the gateway's existing event stream
  (`eventStreamPublisher`), not a second pub/sub client: Redis Streams on the
  Redis backend, in-memory otherwise. No new dependency.
- ~~The event is currently consumed by the relay and logged/counted~~ — since
  2026-08-27 (#236, entry above) the gateway acts on it: `OnEvent` evicts the
  named server from the registry. Pushing events to *clients* stays blocked on
  `shared` adding a `MsgEvent`.

## 2026-08-17 — Allocation only replaces an absent server, and the token is minted last

### Context

Two latent problems in the allocation path became reachable the moment
`ALLOCATOR=agones` was switched on for the first time. Neither could fire before,
because allocation could not previously produce a live server.

### Decision 1 — a full map is refused, never given a second server

`FindServer` used to allocate whenever *no server had spare capacity*, which
includes the case where the map already has a live server that is simply full. It
then registered the result under the same `map_id`. That directly breaks the MVP
invariant of **one live game server per `map_id`** (ADR-2): two instances are two
disconnected copies of the world, players on them cannot see or interact with
each other, and there is no handoff between them.

Allocation now fires **only when the registry returns zero entries for the map**.
Live-but-full resolves to `ErrNoServerAvailable` with no allocator call at all.
Refusing a join is a loud, bounded failure that the client already handles; a
silently split world is neither. Deliberately *not* softened into a fallback.

The multi-server warning in `FindServer` stays: it is now the detector for the
invariant being violated by some other route (a stray manual registration, a pod
that outlived its deregistration).

### Decision 2 — the join token is minted only once the target is dialable

Join tokens live `constants.JoinTokenTTL` = **30s**, are single-use (the game
server consumes the `jti`) and are pinned to one server id. The old code minted
one the instant `FindServer` returned — including for a pod that had only just
been allocated. An Agones pod at that moment has not started its NativeAOT
container, bound its port, reported `Ready` to the sidecar, learned its own
address or registered. If that took longer than 30s, the client burned its only
token on an address that was not answering.

`FindServer` now polls the registry for the allocated **`ServerID`** and returns
the entry *the game server wrote about itself*, from which the token, address and
transport are then derived. The gateway does **not** write that entry on the
server's behalf: that would put two writers on one datum (ADR-1), and a
gateway-written entry has nothing re-arming its 15s heartbeat TTL, so it would
expire under a pod that is alive.

Bounds: `--allocation-wait-timeout` (default **15s**) and
`--allocation-poll-interval` (default **250ms**), flag → env → default. 15s is a
deliberate compromise while pod cold start is unmeasured: longer than
`RetryTotalTimeout`'s 10s, because a pod start is much heavier than a Redis blip,
but still under `JoinTokenTTL` so the wait can never outlast the token minted
after it. Timing out yields `ErrServerStarting` → the client-facing
`server is starting, retry shortly`, which is **retryable** and deliberately
distinct from `no server available for map` (full/unavailable — do not retry).
No token and no address are handed out in that case.

The already-registered path is untouched: no allocator call, no polling, no added
latency. It is the common case and a test asserts it performs zero `GetServer`
calls.

### Decision 3 — allocation is single-flight per `map_id`

Telling clients to retry makes concurrency a correctness problem, not an
efficiency one. Each retry of `server is starting, retry shortly` found the map
still unserved and allocated *another* pod; only one of them can ever win the
`map_id` registration (decision 1), nothing deallocates the rest — Agones does
not reclaim an `Allocated` GameServer and no `Deallocate` path exists anywhere in
this codebase — so on a `replicas: 1` fleet a single reconnecting player could
exhaust the fleet and leave a trail of stuck pods.

The first caller for a map allocates and waits; everyone who arrives while that
runs blocks on the same call and shares its result. Kept as ~40 lines of
map-of-channels under a dedicated mutex rather than adding
`golang.org/x/sync/singleflight`: the module has no `golang.org/x/sync`
dependency today (only transitive `go.sum` hashes), the package's extra surface
(`DoChan`, `Forget`, shared-result counting) is unused here, and the one subtlety
we *do* need — never caching a result — is a `delete` we want to be able to see.

Two properties that are not obvious and are tested:

- **A failed allocation is not cached.** The in-flight entry is removed as soon
  as the leader finishes, success or failure, so one transient allocator error
  cannot poison a map until restart. Success needs no cache either: by then the
  server is in the registry and `FindServer` resolves it before reaching the
  allocator.
- **The leader's work is detached from the leader's own context**
  (`context.WithoutCancel`). Followers must not lose an allocation because the
  client that happened to arrive first hung up. A follower that gives up leaves
  the leader running for everyone else.

The existing-server path never touches the mutex or the map.

### Decision 3b — the server you get must serve the map you asked for

Decision 2 closed "the pod has not registered yet". It did not close "the pod
registered, but for a different map", and that gap shipped a silent join to the
wrong world.

The mechanism, in order:

1. Allocation is by **Fleet**, never by map. `AgonesAllocator.Allocate` posts a
   `GameServerAllocation` whose only selector is `agones.dev/fleet: <fleet>`; the
   requested `map_id` is used solely to fill in the returned `ServerInfo`. There
   is exactly one map fleet (`ALLOCATOR_FLEET_MAP`), and its pods serve whatever
   its fleet spec's `GAMESERVER_MAP_ID` says.
2. The wait polls by **`ServerID`**, not by map, because the point of the wait is
   "has *this pod* published its entry".
3. A pod self-registers under its own map at boot. So when a client asks for
   `map_77` and the only fleet serves `map_01`, the allocation succeeds, the poll
   hits the pod's pre-existing `map_01` entry on the first read, and the wait
   returns a healthy entry — for the wrong map.

Reproduced on a k3d Agones fleet on 2026-08-17: `map_77` requested, the client
handed `map-servers-dotnet-dev-…` at `127.0.0.1:7002` (map `map_01`), join
accepted, snapshots flowing, smoke test `PASS`. No error was logged anywhere; the
only tell was the latency (448ms vs ~3ms on the registry path).

`FindServer` now compares the resolved entry's `MapID` with the requested one on
**both** paths and returns `ErrFleetMapMismatch`, which is:

- **not** `ErrNoServerAvailable`. That means "the map is full / we are out of
  capacity" and points an operator at fleet size. This means "the fleet you
  configured hosts a different map" and points at `GAMESERVER_MAP_ID`. Collapsing
  them would send the operator to the wrong knob.
- **not** `ErrServerStarting`, which is the one *retryable* assignment failure.
  This one is terminal: no retry changes which map a fleet serves.

On the registry path the same comparison is a store-integrity check rather than a
fleet one: `FindByMapID` is keyed by `map_id`, so an entry for another map means
the index is lying. It is refused, not filtered: filtering would degrade into "no
server for this map" and, with an allocator configured, into an allocation the
map does not need.

### Decision 3c — the one failure that *is* cached

The mismatch also leaks. Because the pod registers under `map_01`, `map_77` stays
unregistered, so the *next* sequential request allocates again. Decision 3's
single-flight does not help: it merges callers that overlap in time, and a client
retry loop does not. Three GameServers were watched going `Allocated` for one
`map_77` retry loop, and none of them ever comes back — Agones has no un-allocate
and this codebase has no `Deallocate`. A guard that only rejects *after* the
allocation still burns one pod per attempt.

So a proven mismatch is remembered per `map_id` for `--allocation-mismatch-ttl`
(default **60s**), and `FindServer` consults it *before* calling the allocation
API. The bound is **one GameServer per `map_id` per TTL**, asserted by a test.

This is a deliberate exception to decision 3's "never cache a failure", and the
difference is the failure's nature, not its severity:

| | transient allocation failure | fleet/map mismatch |
|---|---|---|
| Cause | Redis blip, fleet momentarily exhausted, lost boot race | fleet spec's `GAMESERVER_MAP_ID` |
| Changes without operator action | yes, seconds | no, not while those pods run |
| Cost of retrying | one API call | one permanently-`Allocated` GameServer |
| Cost of caching | poisons a map that was about to work | none within the TTL |

The TTL exists so the cache cannot outlive its truth: redeploying the fleet with
the right map makes the gateway usable again within a minute, no restart. A
negative value disables the memory outright — logged loudly at start-up, since it
re-arms the drain.

**What this does not solve.** The gateway still cannot serve a map no fleet was
deployed for. The real fix is to stop allocating by fleet-only and patch the
allocated pod's `GAMESERVER_MAP_ID` through `GameServerAllocation`'s `metadata`
(Agones applies annotations/labels to the allocated GameServer), which requires
the C# game server to read its map from the pod's own annotations rather than the
env var baked into the fleet spec. That is `backend/gameserver-dotnet/` plus
`backend/deploy/`, neither of which this change owns. Nor does the guard
distinguish "a map that does not exist in the game" from "a map whose fleet is
not deployed yet" — the gateway has no map catalogue, so both surface as
`map is not available`.

### Decision 3d - cross-replica single-flight and slot reservation (2026-12-16)

The Redis backend coordinates allocation through `storage.AllocationCoordinator`.
A per-player lease serializes joins for a normalized `(game, user)` across gateway
replicas; a per-map lease can serialize the existing allocate-and-wait path when
no live server exists. Lease names belong to the gateway caller and must include
the game and scope. The coordinator stays behind storage interfaces: a nil
coordinator (the memory backend's default wiring) keeps today's single-process
behaviour. `storage.NewMemoryAllocationCoordinator` provides matching semantics
for explicit in-process use and deterministic tests. There is no wire change.

The contract consists of `AcquireLock`, `ExtendLock`, `ReleaseLock`, `ReserveSlot`,
`LookupReservation`, and `ReleaseSlot`. `Lease` carries `Name` and a positive
`int64` fencing `Token`. `SlotRequest` carries `GameID`, `ServerID`, `UserID`,
`Capacity`, `PlayerCount`, and `TTL`; `SlotReservation` carries the normalized game,
server, user, absolute `ExpiresAt`, and `Existing`. Callers use `errors.Is` with
`storage.ErrLeaseLost`, `storage.ErrSlotFull`, and `storage.ErrNotFound`.

All allocation keys use `constants.AllocationKeyPrefix` (`alloc:`):

| Key | Value | Lifetime |
|---|---|---|
| `alloc:lock:{name}` | decimal fencing token | caller's positive lease TTL |
| `alloc:fence` | one monotonically increasing signed 64-bit integer | no expiry |
| `alloc:slots:{game}:{server_id}` | ZSET of user IDs, score = expiry in Unix milliseconds | at least the latest reservation's TTL; never shorten a live key's TTL |
| `alloc:player:{game}:{user_id}` | reserved server ID | caller's positive reservation TTL |

The reserve script also reads game-server-owned registry keys:

| Key | Value | Lifetime |
|---|---|---|
| `servers:id:{server_id}` | HASH including committed `player_count` | registry heartbeat TTL |
| `servers:admitted:{game}:{server_id}` | SET of users counted in that committed count | registry TTL, refreshed on publish; empty snapshots delete it |

The game server alone publishes the admitted set. The gateway reads it to reconcile
reservations; the `alloc:` prefix remains gateway-only (TEAM.md, ADR-1).

`game` is always `constants.GameOrDefault(gameID)`. TTLs are supplied by the
gateway; the primitives require positive durations and round up to milliseconds.
Every key except the single fence counter has a TTL, as required by ADR-4's
`noeviction` deployment. The counter is one bounded integer, not one key per
request or player; exhaustion fails rather than wrapping. Redis persistence must
preserve it with the other coordination state. Loss of Redis state loses the
reservations, so these guarantees apply to a surviving Redis primary, not a wipe
or asynchronous failover that loses acknowledged writes.

`AcquireLock` atomically obtains a fencing token using `INCR alloc:fence` and
performs `SET ... NX PX` with that token. A held lock returns `ok=false` without
an error. Extend and release each compare the stored token before `PEXPIRE` or
`DEL` in Lua, returning false for an expired or replaced lease. A crashed replica
cannot hold a lease forever; after its TTL another caller can acquire a larger
token. A replica paused beyond its TTL cannot extend, release, or reserve using
the obsolete token. Renewals must complete before expiry; losing a renewal means
the caller stops work and retries with a new lease.

`ReserveSlot` is one Lua script. It first checks the lease token and returns
`ErrLeaseLost` without writing if ownership has been lost. It reads Redis `TIME`
in milliseconds and prunes scores `<= now` from the requested server's ZSET. If
the player's index names any server whose ZSET still holds that user at a score
`> now`, it refreshes that reservation and player key to `now + TTL` and returns
the same allocation with `Existing=true`, even when a different server was
requested. Otherwise it refuses with `ErrSlotFull` when
`max(PlayerCount, servers:id:{id}.player_count) + pending >= Capacity`, where
`pending` is the live ZSET membership absent from `servers:admitted:{game}:{id}`.
An already-admitted requester uses its committed slot without a new-user capacity
check. If there is room it adds the user, ensures the
ZSET's TTL is at least `TTL`, writes the player key with `PX TTL`, and returns
`Existing=false`. The count and writes are atomic across replicas.

`LookupReservation` atomically returns the live allocation or `ErrNotFound`,
pruning expired membership without refreshing it. `ReleaseSlot` removes the user
from the named server's ZSET and deletes the player index only if it still names
that server, so releasing an old server cannot erase a replacement allocation.
Reservations expire even if a gateway dies after reserving and before replying;
a retry before expiry returns the same allocation and consumes no second slot.

The game server atomically publishes its connection snapshot as the admitted set
and `player_count` on joins, leaves, every heartbeat and (re)registration. Redis
registration runs the canonical register and publish scripts in one call, avoiding
a new count paired with an old set. A user transitions from one pending slot to
one committed slot without deleting its retry reservation. The canonical publish
script is `shared/storage/redisstore/testdata/publish_admissions.lua`, embedded in
Go and byte-pinned against the C# constant by tests. Ownership-checked deregistration
removes the hash and admitted set together. An absent set retains the conservative
legacy over-count for older game servers; the memory coordinator retains that
rule because no game server publishes admissions into it. The gateway must pass
a non-negative player count and a finite reservation TTL; hash fields and the join
protocol stay unchanged. Redis scripts span several keys and resolve an
existing reservation's server dynamically, so this follows the existing registry
requirement for standalone Redis or a Sentinel-managed primary, not Redis Cluster.

### Decision 4 — refuse a wait that would starve the heartbeat

A connection is served by one goroutine: the read loop dispatches a frame and
does not read the next one — including `MsgPong` — until that handler returns.
`handleEnterWorld` is now the one handler that blocks for a *configurable* time,
so a large `--allocation-wait-timeout` silently stops the client's pongs from
being recorded and `HeartbeatLoop` closes the connection after `pongTimeout`
(30s). The gateway would drop the very client it was holding the socket open for,
with a symptom — "clients vanish during slow allocations" — that points nowhere
near the cause.

`server.MaxHandlerBlockingWait` = `pongTimeout - pingInterval` = **20s** makes
the coupling explicit and exported, and `cmd/gateway` **exits 1** above it (same
fail-fast precedent as a missing `JOIN_TOKEN_SECRET`). The margin is one full
ping period: at the ceiling, a single lost or delayed ping still leaves a whole
interval for a pong to arrive and be processed.

The default came down **20s → 15s** as a direct consequence: a default sitting
exactly on a ceiling has no room for scheduling and poll-interval slop, and it is
the value nobody is choosing deliberately. A test in `gateway/server` asserts
`DefaultAllocationWaitTimeout < MaxHandlerBlockingWait`, which no start-up check
would catch until someone ran it.

**Capping one leg was not enough (issue #235).** The enter_world path stacks
*sequential* waits, each individually legal: the registry lookup's transient
retry window (`RetryTotalTimeout`, 10s) + the Agones allocation HTTP call
(`DefaultTimeout`, 10s) + the registration wait (15s) ≈ **35s** against the 20s
window — the heartbeat killed the connection mid-allocation with every per-leg
check green. The fix is one deadline over the whole path:
`server.EnterWorldBudget` = `MaxHandlerBlockingWait − 2s` = **18s**, the 2s
slice reserved for the session write-back and the response flush after the
assignment resolves. On expiry the client gets the retryable
`server is starting, retry shortly` and the connection lives.

Two things make the deadline safe to enforce. First, the single-flight
allocation **leader now waits like a follower**: `allocateOnce` runs the
detached work (`context.WithoutCancel`) in its own goroutine and the leader
selects on completion vs its own context, so a handler deadline caps how long
*any* caller blocks while the allocation itself runs to completion and
publishes its outcome. Second, a caller whose context ends while the
allocation is still in flight gets `ErrServerStarting` — truthful and
retryable: a server is on its way, and the retry resolves it from the registry
without allocating again. A guard test
(`TestEnterWorldWorstCaseBudgetFitsHandlerWindow`) pins the stacked worst case
against the same constants the code runs on, so it moves when they move.

### Decision 5 — the allocator's default fleet names the fleet that exists

`DefaultFleetMap` was `map-servers-dev`, the retired **Go** fleet whose game
server was deleted in `670a803` and whose manifests are gone. Nothing caught it:
`NewAgonesAllocator` only builds a REST client, so the gateway started clean and
failed at the first allocation — the one code path that matters, at the one
moment it matters. It is now `map-servers-dotnet-dev`, the only deployed fleet,
and a test asserts the constant against that literal so the next rename fails in
CI rather than in the cluster.

`DefaultFleetDungeon` was deleted rather than repointed. No dungeon fleet exists
(ADR-14 stage 6 is unstarted), so any default would be the same trap one
generation later. An unset fleet is now simply not registered for that kind, and
`Allocate(KindDungeon)` fails with `ErrKindNotConfigured` naming the flag to set
— a configuration error stated as one, instead of a Kubernetes 404 for a fleet
that was never going to be there.

**Not implemented: validating the fleet at construction.** It is tempting —
`NewAgonesAllocator` has a REST client in hand — but it is the wrong trade twice
over. It makes the gateway's start-up depend on cluster reachability, and the
gateway is the redirector that must come up during a cluster outage (metrics,
probes and already-registered maps all keep working without Agones). And reading
a Fleet needs `get fleets` RBAC, which the gateway does not have and should not
be granted: it holds exactly `create gameserverallocations`. A validating gateway
would emit a 403 that looks identical to a missing fleet. The compensating
control is the constant-vs-deployed-name test above, which catches the actual bug
class with no runtime coupling at all.

### Consequences

- `--allocator-transport` / `ALLOCATOR_TRANSPORT` **no longer reaches a client.**
  It stamps a transport onto the allocation response, and that response is now
  used only for its `ServerID`; the announced transport always comes from the
  pod's own registry entry. The flag is retained (it costs nothing and the
  allocator still fills the field) but it is now inert — a candidate for removal.
  *(Removed 2026-10-08, see the entry at the top of this file.)*
- A map whose only server is full is now a hard refusal for as long as it is
  full. Raising capacity, or sharding into separate `map_id`s, is the answer —
  not a second instance.
- `gateway_allocations_total{result="ok"}` now means "allocated **and** the pod
  registered", not "the allocation API answered 200".

## 2026-08-04 — Real Agones allocator (GameServerAllocation API)

### Context

`MsgEnterWorld` for a map no live server hosts used to be a dead end: the registry
returned "no available server" because the only `Allocator` implementation was
`StubAllocator`. The drawio "lookup / allocate" edge (page 3) needed a real
implementation against the Agones control plane running on k3s.

### Decisions

**1. Talk to the aggregated allocation API over REST, not agones-allocator gRPC.**

Agones exposes two ways to allocate:

| Option | Why not / why |
|--------|---------------|
| `agones-allocator` gRPC service | Separate deployment, requires client TLS certs + a `Secret` per caller and a LoadBalancer/NodePort. Its reason to exist is *multi-cluster* allocation. Our gateway is one hop from the same cluster's API server. |
| Aggregated API `POST /apis/allocation.agones.dev/v1/namespaces/{ns}/gameserverallocations` | **Chosen.** Same auth as everything else (ServiceAccount token in-cluster, kubeconfig out of cluster), no extra component, no cert plumbing. Identical semantics — it is the API `kubectl create -f allocation.yaml` hits. |

Multi-cluster allocation, when we get there, is an additive change: the same
request body is what `agones-allocator` proxies.

**2. Thin hand-rolled types instead of the Agones clientset.**

`agones.dev/agones/pkg/apis/allocation/v1` transitively drags `viper`, `hcl`,
`fsnotify` and friends into the gateway binary (via `agones/pkg/util/runtime`),
for a payload that is ~6 fields. The gateway therefore models the request and the
`status` it reads (`state`, `gameServerName`, `address`, `ports[]`) locally in
`registry/agones_allocator.go` and JSON-decodes leniently — unknown fields are
ignored, so Agones can add fields without breaking us. `k8s.io/client-go` is still
a real dependency: it owns credential resolution (in-cluster SA token, kubeconfig
including exec plugins, CA bundle, proxy) — precisely the part worth *not*
hand-rolling. `rest.HTTPClientFor(cfg)` gives an `*http.Client` already carrying
that auth, so the allocator is one `http.Post` away.

**3. Fleet selection by label, kind → fleet mapping in config.**

The request selects `agones.dev/fleet=<fleet>`, with `KindMap`/`KindDungeon`
mapped to `--allocator-fleet-map` / `--allocator-fleet-dungeon`
(*corrected 2026-08-17*: the map default is `map-servers-dotnet-dev`, the only
deployed fleet; the dungeon kind has **no** default and fails with
`ErrKindNotConfigured` until a dungeon fleet exists — see the 2026-08-17 entry at
the top of this file). `AgonesAllocator` satisfies both the existing
`Allocator` (map path, used by `RegistryService`) and the richer `KindAllocator`
(the seam the dungeon transfer will use).

**4. Server-id contract: GameServer name == pod name == registered server id.**

An allocation answers with a `gameServerName`; the gateway signs it into the join
token as `sid`. For the game server to accept that token it must have registered
under the same id — but pods derived their id as `gs-<mode>-<map_id>`, which is
identical for every replica of a fleet. Fix (surgical, in `gameserver/cmd`):
`resolveServerID` prefers `GAMESERVER_ID`, then `POD_NAME`, then the old default,
and the four fleet manifests inject `POD_NAME` via the downward API
(`fieldRef: metadata.name`). Standalone `go run` behaviour is unchanged.

**5. Opt-in, fail-fast wiring.**

`--allocator=none|agones` (env `ALLOCATOR`), default `none` — no Kubernetes
config, no behaviour change, CI and integration tests untouched. With `agones`,
a bad kubeconfig is fatal at boot rather than a surprise on the first player.

### Consequences

- An unserved map now costs one API round trip (10s timeout) instead of an error.
- `ErrNoCapacity` (`state: UnAllocated`) is distinguishable from transport/API
  failures via `errors.Is`, so autoscaler-backoff logic can be added later.
- The gateway needs RBAC to `create gameserverallocations` in its namespace when
  it runs in-cluster (out-of-cluster it inherits the kubeconfig user).
- Allocated servers are registered in the gateway's registry with the returned
  name/address, so a second player entering the same map reuses it instead of
  allocating again.

### Still open

- Dungeon allocation is wired at the allocator (`KindDungeon`) but
  `transfer.StubDungeonTransfer` still does not call it.
- No `Deallocate` / shutdown path: reclaiming is left to Agones idle handling.
- The gateway does not read `status.state` changes afterwards — a GameServer that
  dies after allocation is noticed via the registry heartbeat TTL, or sooner by
  the registry watcher (5s poll, wired in 2026-08-22 — see the entry at the top of
  this file). `status.state` itself is still not read.

## 2026-08-04 — Selectable store backends, session lifecycle, event relay wiring

### Context

The gateway wrote session records but never read them back, ignored `MsgDisconnect`, and
constructed its stores directly in `cmd/gateway` as in-memory maps. `events.StubEventRelay`
had zero callers. That made the gateway effectively stateful-by-omission: sessions leaked
until TTL, and nothing could ever run more than one instance.

### Decisions

**1. Backends are chosen at process start, never at call sites.**
`cmd/gateway/main.go` builds either the memory trio (`MemorySessionStore`,
`MemoryServerRegistry`, `MemoryEventStream`) or the Redis trio (`redisstore.*`) and injects
them through the existing `storage.*` interfaces. No package below `main` knows which one it
got, so no business logic changes between dev and production.

Resolution order: `--backend` → `GATEWAY_BACKEND` → `redis` if `REDIS_ADDR` is exported →
`memory`. The env sniff exists because `shared/config` hard-defaults `RedisAddr` to
`localhost:6379`; using that field as the switch would silently make Redis the default and
break the tests. Trade-off: an operator who only sets `GATEWAY_BACKEND=redis` still gets the
`localhost:6379` default endpoint — acceptable, and logged at startup.

The three Redis stores share a single `redis.Client` (one connection pool per process)
rather than three, matching the "< 100 MB per instance" budget.

**2. Sessions are validated on every frame, not just written.**
`checkSession` runs before every non-`MsgAuth` frame: read the record, compare the user id,
then `Refresh` the TTL. Two round trips per frame instead of one — acceptable because the
gateway only handles handshake-rate traffic (auth / enter-world / disconnect), not the
per-tick input stream, which goes client↔gameserver directly.

Refresh-on-activity (sliding TTL) over a fixed 1h window: a player in a 3-hour raid must not
be logged out mid-session, and an abandoned socket must not hold a record for an hour.
Heartbeats count as activity (#231): `MsgPong` on an authenticated connection also re-arms
the TTL — bounded to once per minute per connection, failing open on store errors — because
the recommended client shape is to park the gateway socket sending only heartbeats between
map transfers, and without this the session expired under the live connection after an hour
on one map.

A vanished record demotes the connection to `StateConnected` and returns `session expired`
rather than closing the socket, so the client can re-`MsgAuth` on the same connection.

**3. Session teardown on both paths.**
`MsgDisconnect` and the `handleConn` defer both call `cleanupSession`. Relying on TTL alone
would leave a Redis-backed deployment reporting ghost-online players for up to an hour.
`cleanupSession` takes the identity via `cc.ClearIdentity()`, which returns the user it
cleared under the connection's lock, so a double call is a no-op and the two paths cannot
both destroy the same session. *(Since ADR-33 leg 3 it uses `ClearIdentityGame`, which
returns the game too, and destroys that game's session key; see the 2026-11-13 entry.)*

**3a. Connection identity is mutex-guarded, and not by accident.**
`ClientConn` is touched by two goroutines per connection: the read loop (`ReadLoop` →
`handleMessage` → auth / session checks / teardown) and the write loop (`WriteLoop` →
`writeLoop` / `CloseGracefully`). The identity fields cross that boundary — the read side
writes them, the write side reads them for every log line it emits — so they are unexported
and reached only through `UserID()` / `State()` / `Identity()` / `SetAuthenticated()` /
`SetInWorld()` / `ClearIdentity()`, all guarded by an `RWMutex`. They were plain exported
fields until a `-race` CI build caught `cleanupSession` writing them while
`CloseGracefully` read them.

The rest of the struct is deliberately *not* locked, and each for a stated reason:
`msgBucket` and `limited` are only ever touched from the read loop (`allowMessage` is
called from `handleMessage` and nowhere else), `closeAfterFlush` and `halfClosed` are
`atomic.Bool`, and `conn` / `sendCh` / `done` / `once` / `logger` are immutable after
construction or internally synchronised. Adding a field that crosses the read/write
boundary means putting it behind `mu`.

**4. The relay is real; only its sink is stubbed.**
`events.Relay` subscribes to any `storage.EventStream` and dispatches to a `Sink`. The
gateway is that sink (`Gateway.OnEvent`). It currently **logs and counts** events instead of
pushing them to clients, because `shared/messages` has no client-facing event type — ids
stop at `MsgDisconnect`, and `shared` is owned by `agent-shared`. When a `MsgEvent` lands,
`Gateway.OnEvent` becomes the fan-out point (iterate `g.conns`, `cc.Send`) and nothing else
moves. `StubEventRelay` was changed from "always `ErrNotImplemented`" to a no-op, since
`Run` now starts whatever relay it is given and a hard error there would kill startup.

Sink wiring in `main` is a closure over the not-yet-built `*Gateway` (the relay is a
constructor argument of the gateway that also needs the gateway as its sink). Safe because
dispatch cannot happen before `Run` starts the relay.

**5. Allocation is a registry concern, least-loaded is the placement policy.**
`FindServer` now scans all live servers with spare capacity and returns the lowest
`PlayerCount` instead of the first match — first-match piles players onto whichever server
the store happened to list first. When nothing has capacity and an `Allocator` is configured,
the registry allocates and registers the new instance. *(Superseded 2026-08-17: allocation
now fires only when the map has **no** live server, and the registry no longer writes the
allocated entry — see the entry at the top of this file. Superseded again 2026-08-22 (#203):
least-loaded is the placement policy only while a map has exactly ONE live server. With more
than one — a violated ADR-2 invariant — placement is the lowest `ServerID` with spare capacity
and `PlayerCount` is ignored, because balancing across a split world is what keeps both halves
populated.)* `StubAllocator` still returns
`ErrNotImplemented`, so `cmd/gateway` wires the registry *without* an allocator: the honest
"no available server" error beats a misleading "allocator not implemented".

### Consequences

- The gateway is genuinely stateless with the Redis backend: N instances share sessions,
  registry and the event consumer group (one group `gateway`, one consumer per instance).
- Dead game servers disappear from lookups on their own (`redisstore.ServerRegistry`
  heartbeat TTL). *(Superseded 2026-08-22: expiry alone leaves up to a full
  `ServerHeartbeatTTL` in which the gateway still announces a dead server, so the
  gateway now runs the registry watcher on top of it — see the entry at the top of
  this file. TTL expiry remains the backstop; the watcher is what shortens the
  window.)*
- Tests run both backends: memory directly, Redis via `miniredis` (no external service, and
  `FastForward` makes TTL behavior assertable).

### Still open

- No `MsgEvent` on the wire → relay is log-only (blocked on `shared`).
- Agones allocation and dungeon transfer remain stubs. *(Updated 2026-08-22:
  `player:location:{user_id}` tracking was listed here as a third stub, but it was
  never a stub — no code ever wrote or read that key. The constant behind it is
  deleted, #210.)*

## 2026-08-04 — Opt-in KCP listener + per-hop transport announcement

`Gateway.Run` now listens through `shared/transport.Listen(kind, addr)` instead
of `net.Listen("tcp", …)`, with the kind supplied by the new
`server.WithTransport` option (`--transport` / `GATEWAY_TRANSPORT`, default
`tcp`). Accepted connections are `net.Conn` either way, so `ClientConn`,
`ReadLoop`/`WriteLoop` and every handler are unchanged.

The client's two hops are negotiated independently: the gateway may speak TCP
while the assigned game server speaks KCP, or vice versa. `AssignResult` gained
`Transport`, copied from the target server's `storage.ServerInfo.Transport`, and
`handleEnterWorld` forwards it in `EnterWorldResponse.Transport`. Empty means
`tcp`, so registry entries written by game servers that predate the field still
produce a response every existing client understands.

The gateway does **not** verify that it can itself reach the game server over
the announced transport — the registry is the single source of truth, exactly as
it already is for `Addr`. A misconfigured game server is a deploy bug, not a
runtime negotiation the gateway can fix.

Why the gateway does not simply mirror its own transport onto the response: map
servers and dungeon servers can be rolled to KCP independently of the gateway
fleet (they are separate Agones fleets), so a per-server value is the only one
that stays correct during a partial rollout.

**Agones allocation is the one case the registry cannot answer.** When
`FindServer` falls through to the allocator, the gateway synthesizes the
`ServerInfo` itself from the allocation response and registers it — the pod has
not registered yet, and the allocation API says nothing about transports. So
`AgonesConfig.Transport` (`--allocator-transport` / `ALLOCATOR_TRANSPORT`,
defaulting to the gateway's own `--transport`) is stamped onto the allocated
entry. It **must match the fleet manifest's** `--transport` argument; a mismatch
sends the first client of a freshly allocated pod to the wrong transport, until
the pod's own registration overwrites the entry. The default (inherit the
gateway's transport) is correct for a uniform rollout, which is the normal case.

> **Superseded 2026-08-17.** The gateway no longer registers the allocated
> `ServerInfo` and no longer announces its transport: it waits for the pod's own
> registry entry and announces that (see the 2026-08-17 entry at the top of this
> file). `--allocator-transport` therefore no longer reaches any client — the
> mismatch failure mode described above cannot occur any more, and the flag is
> inert.

> **Superseded 2026-10-08 (ADR-32).** The gateway listener is TCP only, gameplay is
> KCP/UDP only, and `--transport`, `--allocator-transport` and `--transport-key` are
> removed. "Empty means `tcp`" no longer holds: a registry entry that does not say
> `kcp` is refused with `server_transport_unsupported`. See the entry at the top
> of this file.


---

## 2026-08-06 — Rate limiting and secret separation

See `backend/docs/ARCHITECTURE-DECISIONS.md` ADR-8 for the threat model; this
entry covers the gateway-specific implementation choices.

### Where the limiters sit

**Per-IP, immediately after `Accept`.** The check happens before
`NewClientConn`, before `trackConn`, before the handler goroutine — a rejected
connection costs one map lookup and a `Close()`. Putting it after any of those
would mean a connection flood still allocates a goroutine stack and a channel
per attempt, which is most of the damage.

**Per-connection, as a struct field.** `ClientConn.msgBucket` is a value, not a
`*Limiter` keyed by IP. Two reasons. First cost: this runs on every inbound
frame, and a mutex + map lookup per frame is the kind of thing that only shows
up under the load you least want it under. As a plain field it is 10.8 ns and no
allocation, and it needs no lock because only `ReadLoop`'s goroutine touches it.
Second correctness: keying messages by IP would let one player behind a shared
NAT throttle everyone else on it.

**Why per-IP for connections but per-user for the Nakama RPC.** At accept time
there is no identity yet — the IP is all there is. By the time `gateway_token`
is called the caller is authenticated, so the user id is both available and the
better key, for the same NAT reason.

### Reply-once-then-close

A connection that trips the message limiter gets exactly one `rate limited`
frame and is then closed. The alternatives were both worse:

- *Reply to every over-limit frame* — the limiter becomes an amplifier: the
  attacker sends cheap frames and the gateway answers every one of them.
- *Close immediately with no reply* — indistinguishable from a crash or a
  network fault, and a legitimate client (a buggy build, say) has no way to
  learn why.

Making that work took two mechanisms, because there are two distinct ways the
explanatory frame can be lost.

**The queue race** — `Close()` tears down the socket immediately, which races
the write loop and drops a frame that is still sitting in `sendCh`.
`SendAndClose` sets a flag that `WriteLoop` checks *after* a successful write,
so the connection only ends once the queue is drained. `cc.limited` suppresses
everything after the first rejection.

**The RST race** — flushing the frame is not enough. A hard `Close()` on a TCP
socket whose *receive* queue still holds unread bytes makes the kernel emit RST
instead of FIN, and an RST discards the socket's unsent send buffer. That is
precisely the state a flooding client leaves behind: the gateway stops reading
after the limit trips, so the rest of the flood sits unread, and the frame that
was just written gets thrown away. The client sees a bare connection reset with
no reason — and because it depends on whether `ReadLoop` happened to drain the
backlog before `WriteLoop` closed, it only shows up under load. It surfaced as
an intermittent `TestMsgRateLimit` failure in a loaded `go test ./...`.

`CloseGracefully` fixes it structurally:

1. `CloseWrite()` on the `*net.TCPConn` — the queued bytes leave with a FIN
   rather than an RST. The client reads the frame, then a clean EOF.
2. A `closeDrainTimeout` (2s) read deadline bounds the wait, so a client that
   ignores the FIN cannot pin a socket.
3. `ReadLoop` — the socket's **only** reader — keeps consuming the backlog until
   EOF or the deadline, then its deferred `Close()` runs against an empty
   receive queue, which is a clean FIN.

Draining deliberately stays in `ReadLoop` rather than happening inside
`CloseGracefully`: a second reader racing `Decode` mid-frame would corrupt the
very teardown this exists to make orderly. Transports without half-close (KCP —
`kcp.UDPSession` has no `CloseWrite`) fall back to a plain `Close`, which is
safe there for the same reason it is unsafe on TCP: no kernel receive queue, no
RST, and kcp-go flushes pending output on close. *(Since 2026-10-08 the gateway
listener is TCP only, so the fallback is no longer reachable here.)*

`handleDisconnect` uses the same path — a client that pipelined anything after
`MsgDisconnect` would otherwise turn an orderly goodbye into a reset.

The regression test asserts both halves: the explicit `rate limited` frame
*and* that the stream ends with EOF rather than `ECONNRESET`. The second
assertion is the deterministic one — it fails on every run with the old hard
close, instead of only on unlucky timing.

### Defaults

10 conn/min/IP and 60 msg/s/conn. The real protocol is three frames on one
connection, so both are ~2 orders of magnitude above legitimate use. They exist
to bound abuse, not to shape traffic — a limit tight enough to be interesting is
a limit that will page someone at 3am over a flapping mobile link.
`TestMsgRateLimitAllowsNormalHandshake` is the regression guard.

### Two secrets, not one

`JWT_SECRET` verifies what Nakama issued; `JOIN_TOKEN_SECRET` signs what the
gateway issues. The asymmetry that matters: the join secret must be distributed
to every game-server pod, while the auth secret only ever lives on Nakama and
the gateway. Sharing them meant a compromised pod could mint auth tokens for any
user. Split, it can at most mint join tokens — which only get you into a game
server you already are.

There is no fallback any more: the C# game server reads `JOIN_TOKEN_SECRET`
and both sides refuse to start without it.

**Key separation is enforced, not advised (MG-02).** The split above is only as
good as the key sets it separates, and keyrings carry rotation entries. Before,
the gateway compared `JWT_SECRET` with each join setting as a whole string and
only warned, so `JWT_SECRET=auth-new,auth-old` next to
`JOIN_TOKEN_SECRET_EMBER=join-ember,auth-old` started cleanly and handed every
ember pod a key that mints auth tokens for any user and any game. Now
`checkKeyringSeparation` (`cmd/gateway/keyring_separation.go`) splits every
keyring with the parser's semantics (`keyringKeys`, kept in step with
`sharedjwt.ParseKeyring` by a parity test) and refuses to start when any key is
in `JWT_SECRET` and a join keyring, or in the join keyrings of two games. It runs
before the metrics listener and any backend wiring, and its error names
settings and games only. It is fatal rather than a warning because no stack has
a legitimate reason to share these keys, and a warning is what let the review's
configuration through. A key repeated inside one keyring is not an error.

Keyrings are parsed once in `New` and stored, not parsed per request —
`AssignMapKeyring` exists precisely so `EnterWorld` does no string splitting.

## Surviving Redis (2026-08-06)

Four gaps from the disaster-recovery audit turned a Redis blip into a
player-visible outage. The common thread: the gateway treated a degradable
dependency as a required one.

### The gateway does not need Redis to serve

Redis backs sessions, the server registry and the event stream. None of that is
in the gameplay data path — the gateway hands out `{ServerAddr, JoinToken}` and
the client talks to the game server directly (ADR-3). A player already in a map
is unaffected by Redis being down. So the design rule is: **a Redis failure
degrades the gateway, it never kills it.**

Concretely:

- **Boot (G3).** `relay.Start` failing used to propagate out of `Run`, so `main`
  exited 1 and the pod crash-looped. The relay now starts in the background and
  retries with backoff (1s → 30s). The listener binds regardless.
- **Runtime (G6).** `checkSession` conflated "store returned an error" with
  "session is gone", so an outage de-authenticated the entire online
  population — the single worst outcome available, since the sessions were
  actually fine. Store failures now fail *open*.
- **After a wipe (G4).** `NOGROUP` was retried as if transient. It is not: the
  group is gone and every subsequent read fails identically. The relay
  re-creates it.
- **Visibility (G9).** None of the above was observable. `gateway_redis_up`,
  `gateway_relay_up`, `gateway_stream_group_loss_total` and the
  `store_error` split on `gateway_session_checks_total` make each degraded mode
  a series you can alert on.

The Redis health gauge is sampled immediately at startup and every 15 seconds
by an in-process probe, as well as by `/readyz` (issue #578). Sampling cannot
depend on readiness traffic: compose stacks do not call that endpoint. Both
paths use the same Redis PING check and default dial timeout. The periodic
probe has its own timeout for each run, logs sampled up/down transitions once,
and stops on the gateway's root context before the Redis client closes. The
memory backend starts no probe and retains its default gauge value of 0.

### Why failing open on session checks is the right trade

Failing closed sounds safer and is not. The client presented a valid,
signature-checked JWT at `MsgAuth`; the session record is a *revocation and
presence* mechanism layered on top, not the authentication itself. When the
store is unreachable the gateway cannot answer "was this revoked?", and the two
options are:

- **Fail closed** — disconnect every online player, force a full re-login storm
  against an already-sick dependency, for a threat (a session revoked in the
  last few seconds) that is rare and low-impact.
- **Fail open** — honour the JWT for the duration of the outage. A session
  explicitly destroyed just before the outage keeps working until Redis returns.

The blast radius of the first is the entire player base; of the second, a
handful of already-authenticated users. `TestExpiredSessionStillRejected` pins
that this does not weaken the normal path: an affirmative "not found" is still
a rejection.

### Liveness must not depend on Redis

`/healthz` stays 200 during a Redis outage; `/readyz` does not. k8s restarts on
liveness failure and only deschedules on readiness failure, so tying Redis to
liveness converts a dependency outage into a fleet-wide simultaneous restart —
maximum damage, zero benefit, since restarting cannot fix Redis. See
`docs/README.md` for the probe wiring.

### Client-facing errors are a closed set (G7)

`handleEnterWorld` forwarded the raw wrapped error, which meant an
unauthenticated peer could read `dial tcp 10.0.1.7:6379: connect: connection
refused` — free internal topology. Classification is now explicit and the
default is generic, so a newly introduced error type cannot start leaking; it
just reports `internal error` until someone deliberately classifies it. The
`registry.ErrNoServerAvailable` sentinel exists so the one genuinely useful
condition survives that collapse without string matching.

#### Decision — an exhausted fleet is retryable, a full map is not (#152)

Until 2026-08-18 `clientSafeAssignError` gave one terminal answer,
`no server available for map`, to two conditions that are not alike:

- **the map has live servers and all are full** (`registry.go:408`, no allocator
  call at all). Stable. ADR-2 forbids growing out of it. Terminal is correct.
- **the map has no live server and the allocation API answered `UnAllocated`**
  (`registry.go:559`, wrapping `registry.ErrNoCapacity`). Self-correcting: the
  Fleet controller is already bringing a replacement pod to `Ready`, measured at
  5.38s on k3d (ADR-18).

The two were already distinguishable at the point of classification and nobody
had noticed: `allocateAndWait` wraps with a **two-verb** `%w`
(`"%w %s: allocate: %w"`), so `errors.Is(err, registry.ErrNoCapacity)` matches
through it while `errors.Is(err, registry.ErrNoServerAvailable)` still does too.
No registry change was needed — only a new `case`, placed **before** the
`ErrNoServerAvailable` case so the broader sentinel cannot swallow the narrower
one, and a new message `all servers busy, retry shortly`.

**Why this does not reopen the pod leak.** The reason the terminal answer existed
is that every retry allocates and Agones has no un-allocate. That reason does not
apply here: `UnAllocated` is a decoded 2xx body stating that no GameServer was
handed out, so retrying it costs one allocation POST and **no pod**. Better, the
successful retry usually costs no POST either — pods self-register at startup
before any allocation (ADR-18), so once the replacement is `Ready` the next
`EnterWorld` resolves it on the registry path. The branch is therefore narrowed to
`ErrNoCapacity` alone: a transport error, a non-2xx status or an undecodable body
may each have allocated a pod whose response was lost, so those keep the terminal
message. Compare `ErrServerStarting`, which *is* retryable today and where each
retry genuinely does allocate a fresh pod — the new branch is strictly the safer
of the two.

**Why the retry is not bounded server-side.** `ErrServerStarting`'s bound is a
*wait* (`allocWaitTimeout`), not a retry cap; nothing stops a client looping on it
either. Adding a gateway-side wait for fleet capacity was rejected: it turns a
millisecond refusal into a multi-second stall on the join path — the issue's own
point is that today's cost is a wrong-looking refusal, *not* latency — and it
would wait on a condition that may never clear (a genuinely full fleet with no
autoscaler, which ADR-18 pins this deployment to). The bound belongs to the
client's backoff. What the gateway does contribute is `allocateOnce`, which
collapses concurrent retries for one `map_id` into a single allocation attempt.
The residual, named rather than fixed: N clients retrying sequentially drive up
to N allocation POSTs per round against the Agones API. That is API load, not a
leak, and it is the price of the honest answer.
