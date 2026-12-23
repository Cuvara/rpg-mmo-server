# Architecture Decisions

Responses to seven architecture criticisms of this design. Each section follows the
same shape: **Context** (the criticism), **Current state** (what the code actually
does, with `file:line` evidence read out of the tree — not from older docs),
**Decision**, **Consequences**, and **Follow-up work** sized S/M/L.

Sizing key: **S** = under a day, single module. **M** = a few days, one module plus
its tests and docs. **L** = a week or more, or cross-module/coordination-heavy.

Verified against `develop` at commit `3ca99b3` on 2026-08-05. Where this document
and `backend/docs/CORE_FLOW.md` disagree, this document is newer — CORE_FLOW was
written against the deleted Go game server and much of its §6 "Known gaps" list is
now stale (see ADR-3 and ADR-5).

---

## ADR-1 — Data ownership: one writer per datum

### Context

The criticism: it is not clear which store owns which data, so the same fact could
be written from two places and diverge.

### Current state

Four stores are in play. Interfaces live in `backend/shared/storage/interfaces.go`:
`PlayerStore` (:56-60), `SessionStore` (:63-70), `ServerRegistry` (:77-87),
`EventStream` (:94-98).

| Datum | Store | Writer | Evidence |
|---|---|---|---|
| Accounts, wallet, social, leaderboard | Nakama's own PostgreSQL (`postgres` service) | Nakama, via its runtime storage API | `backend/nakama/auth/profile.go:36-37,47,72` (`nk.StorageRead`/`StorageWrite`) |
| `player_states` (position, HP, map) | Game-state PostgreSQL (`postgres-game` service) | **gameserver-dotnet only** | `GameServer/Persistence/AsyncSaver.cs:88-111` → `PostgresPlayerStore.cs:145-168`; schema `pgstore/schema.sql:12-23` |
| `session:{user_id}` | Redis (TTL 1h) | **gateway only** | `gateway/session/manager.go:34-40,55-60,62-68` |
| `servers:id:{id}`, `servers:map:{map}` | Redis (TTL 15s) | **gameserver-dotnet** (self-registration + heartbeat); the gateway also registers Agones-allocated servers | `GameServer/Registry/RedisServerRegistry.cs`, `GameServer/Registry/RegistrationService.cs`; `gateway/registry/registry.go:85,106,111-112` |
| `events:game` | Redis Streams | **gameserver-dotnet** (`GameServer/Events/RedisEventStream.cs`, when `REDIS_ADDR` is set — see ADR-5) | `gateway/events/relay.go:16` subscribes; no live publisher |
| Live world (entities, mobs, pending input) | C# process memory | gameserver-dotnet | `GameServer/World/GameWorld.cs:22-27` |

Three findings the criticism is right about:

1. **The server registry no longer has a shell-script writer.** It used to: the
   gateway wrote through the typed interface (`registry.go:85`, for Agones-allocated
   servers) while `scripts/register-gameserver.sh` wrote the same keys with raw
   `redis-cli HSET`/`SADD`/`EXPIRE`, because the C# server had no Redis client. That
   script's own header said "Delete this script the day the C# server registers
   itself" — which has now happened, and it is deleted. The C# server owns its own
   entry through `GameServer/Registry/`, using the same key layout and the same
   `ServerHeartbeatTTL` the Go code assumes.
2. **Nakama never touches the game-state DB.** Every hook takes `db *sql.DB`
   (`backend/nakama/main.go:23`, `auth/token.go:49`) and never dereferences it.
   The two PostgreSQL instances are genuinely separate.
3. **`backend/shared/storage/pgstore/` is orphaned.** No Go binary imports it; the
   C# server has its own reimplementation in `PostgresPlayerStore.cs`. The two
   schemas are kept byte-identical by a test, but nothing enforces that at build time.

~~Also dead: `constants.PlayerLocationKey` (`shared/constants/keys.go:7`) has no
consumer anywhere — the `player:{user_id}:location` index described in
`backend/gateway/CLAUDE.md:37` was never built.~~ **Resolved 2026-08-22 by
deleting the constant** (#210). The index was never built and is not planned:
cross-server player lookup is not on the roadmap, and the game server owns
per-player position inside its own world. The declaration had already cost
something — it is what put a `player:location:*` row in the client repo's
multi-client checklist, a row no code could ever satisfy.

### Decision

**Exactly one writer per datum, enforced by convention and documented here.** The
ownership matrix above is normative. Specifically:

- Player gameplay state is owned by the game server that currently hosts the player.
  No other process writes `player_states`.
- Session records are owned by the gateway. Game servers never read or write them.
- The registry is owned by *the game server that the entry describes* — which today
  means the deploy script acting as its proxy. The gateway may only write entries
  for servers it allocated itself via Agones.
- Meta data (accounts, wallet, social) is owned by Nakama and reached only through
  Nakama's API, never by direct SQL from our code.

**Recovery source-of-truth per datum**: `player_states` in PostgreSQL is the only
recoverable gameplay datum. Sessions and the registry are transient and are
rebuilt by clients re-authenticating and servers re-registering; they are *not*
backed up. Live world state is not recoverable (ADR-6).

### Consequences

- The registry's two-writer situation is accepted **only** as a stopgap. It is safe
  today because the script and the gateway write disjoint entries in practice (the
  script writes the one static dev server; the gateway only writes servers it
  allocated), but nothing enforces that disjointness.
- Because Redis holds no gameplay state, a total Redis loss costs sessions and the
  registry — recoverable by reconnect and re-registration — not player progress.
- Keeping two PostgreSQL instances means no cross-database transaction is possible
  between meta and gameplay. Any "spend gold, grant item in world" flow must be
  built as an idempotent two-step, never assumed atomic.

### Follow-up work

- ~~**S** — Delete `constants.PlayerLocationKey` or implement the location index.~~
  **Done** (#210): deleted. Implementing it was the other legal ending and was
  rejected — nothing needs cross-server player lookup today.
- **S** — Delete the orphaned Go `shared/storage/pgstore/` package, or add a build-time
  assertion tying its schema to the C# one instead of relying on a test.
- ~~**M** — Give the C# server a Redis client so it self-registers and heartbeats,
  then delete `scripts/register-gameserver.sh`.~~ **Done.** `GameServer/Registry/`
  registers on startup, heartbeats every 5s against a 15s TTL and deregisters on
  shutdown; the script is deleted. This collapsed the registry to one writer per
  server and fixed the dead heartbeat in ADR-2.

---

## ADR-2 — Map server sharding

### Context

The criticism: one server per `map_id` is a scaling ceiling and a single point of
failure, and there is no cross-map handoff.

### Current state

Neither registry implementation enforces one server per map. `Register` is keyed by
`ServerID` and simply adds the id to a per-map set:

- Memory: `shared/storage/memory.go:149-154`, `FindByMapID` linear scan
  (`memory.go:186-196`), returns **all** matches.
- Redis: `redisstore/registry.go:69-86` (`HSET` + `SADD`), `FindByMapID` via
  `SMEMBERS` + `HGETALL` (`registry.go:135-163`), returns **all** matches.

`FindByMapID` returns `[]ServerInfo`, and the gateway selects a server with capacity
(`gateway/registry/registry.go`, `FindServer`) — **not** first-fit as CORE_FLOW.md:88
claims. The rule depends on how many servers came back, and since 2026-08-22 (#203) the
two cases differ deliberately:

- **one server** — least-loaded with a `ServerID` tie-break, which with a single
  candidate just means "that server, if it has room".
- **more than one** — the **lowest `ServerID`** among those with spare capacity;
  `PlayerCount` is not a criterion at all. More than one server for a `map_id` is
  this ADR's invariant being violated, and least-loaded selection there steers each
  new joiner into whichever half is emptier — it load-balances players across a split
  world, so both halves stay populated and the split never drains. Deterministic
  selection sends every caller to the same half instead, so the accidental copy
  empties as its players leave. It does not repair a split; it stops the gateway
  widening one. Registration is deliberately **not** refused (that would break rolling
  replacement while the health watcher is unwired, #204).

The important finding: **the allocator deliberately creates a second server for a
full map.** When no server has capacity and Agones is enabled,
`registry.go:77-91` allocates a new instance and registers it under the *same*
`map_id`. So the system already produces multiple instances per map — and two
instances of one map are two disconnected copies of the world. Players on
different instances cannot see or fight each other, and there is no handoff
between them. Nothing warns about it.

This used to be compounded by a dead heartbeat: `ServerRegistry.Heartbeat`
(`redisstore/registry.go:90-99`) had **zero callers**, and the dev entry was
written once with a 1-hour TTL by a deploy script and never re-armed. That is
fixed — the C# server now re-arms its own 15s TTL every 5s
(`GameServer/Registry/RegistrationService.cs`), so a stale entry disappears in
seconds. The multi-instance hazard above is unchanged.

### Decision

**MVP policy: exactly one live game server per `map_id`.** (Per game, ADR-33: one live
server per `(game, map_id)`; the default game `cuvara` keeps the key `servers:map:{map_id}`,
another game uses `servers:map:{game}:{map_id}`.) A map's capacity cap is
the player ceiling for that map; when it is full, further joins are refused rather
than silently sharded onto a second instance. Horizontal splitting of a single map
is explicitly out of scope for the MVP.

Because the allocator can violate this invariant, the condition is **surfaced, not
enforced**: `FindServer` now logs a loud warning when a map resolves to more than
one live server (`gateway/registry/registry.go`, this PR). It is not a hard error
because failing the request would take a live map offline during a rolling
deploy, when two entries legitimately overlap for a few seconds.

Selection is now **deterministic**: ties on `PlayerCount` break on `ServerID`
(this PR). Previously ties resolved in Go map / Redis `SMEMBERS` order, which is
arbitrary — two equally-loaded servers could split a party across instances on
consecutive joins.

**The seam for later horizontal splitting** is `FindByMapID` returning a slice plus
`ServerInfo.MapID`. A future zone/shard model changes the *key* (`map_01#shard_2`)
and the selection function, without touching the wire protocol, the join-token
flow, or the game server — which never learns it is one shard among several.

### Consequences

- A map's ceiling is one process. At the documented 100-player default capacity
  (`GameServer/Program.cs`, `--capacity`) that is the per-map CCU cap.
- A map server crash takes that map down until Agones replaces the pod; players
  reconnect and reload from PostgreSQL, losing up to 30s (ADR-6).
- Running Agones allocation for *map* fleets is currently unsafe under this policy
  — it is what creates the second instance. Dungeon fleets are unaffected, since
  each dungeon instance is a distinct logical world by design.
- The dead heartbeat means a crashed server's registry entry lingers until its TTL
  expires (1 hour in dev), and the gateway keeps handing out join tokens for a
  server that is gone. Clients fail at the game-server dial step. *(Updated
  2026-08-22: the heartbeat is alive — the C# server re-arms a 15s TTL every 5s —
  and the gateway no longer waits for expiry either. `gateway/registry`'s
  `RegistryWatcher`, which had no caller until #204, is now constructed and
  started by `cmd/gateway`; it polls the servers the gateway has handed to clients
  every 5s and publishes `server_down`, so the window in which a dead server is
  still announced is bounded by the poll, not by the TTL. TTL expiry stays the
  backstop.)*

### Follow-up work

- **S** — Call `Heartbeat` from a ticker so dead servers leave the registry within
  `ServerHeartbeatTTL` (15s) instead of an hour. Blocked on the C# Redis client
  (ADR-1 follow-up) unless the deploy script re-arms it meanwhile.
- **M** — Decide the map-fleet allocator policy: either disable allocation for map
  fleets, or make allocation replace rather than supplement a full map's server.
- **L** — Zone/shard model with cross-instance handoff (interest-region transfer,
  shared entity ids, party co-location). Only worth doing with real CCU data (ADR-7).

---

## ADR-3 — Gateway is a redirector, not a router

### Context

The criticism: docs and diagrams describe the gateway as a UDP/KCP router that
forwards packets, but the code hands the client a game-server address and steps
out of the way. The contradiction is real and the docs are the wrong half.

### Current state

The gateway handles exactly three message types
(`gateway/server/server.go:225-241`): `MsgAuth`, `MsgEnterWorld`, `MsgDisconnect`.
`MsgInput` and `MsgSnapshot` are not cases — they hit `default` and are logged as
"unexpected message type". There is no proxy path in the module, and no
`router.go` exists despite `backend/gateway/CLAUDE.md:92` listing one.

`EnterWorldResponse` carries `ServerAddr`, `JoinToken`, `Transport`
(`shared/messages/messages.go:53-58`, populated at `server/server.go:354-358`).
The client then opens a **second, independent socket** straight to the game
server, proven in `integration_test/dotnet_interop_test.go:236-262`.

Security is not weakened by this: the join token is an HS256 JWT whose `sid` claim
is checked by the game server against its own id
(`gameserver-dotnet/GameServer/Server/GameServer.cs:225-233`), the `alg` header is
validated on both sides (`JwtValidator.cs:61`, `shared/jwt/jwt.go:65-86`), and the
token TTL is 30s (`constants.JoinTokenTTL`).

### Decision

**Keep the redirector model for the MVP, and fix the docs to match.** Rationale:

1. **No double hop.** Gameplay traffic is 10-15Hz bidirectional. Proxying would add
   a network hop to every input and every snapshot, in both directions, for zero
   gameplay benefit.
2. **The gateway is not on the critical path.** If it dies, players already in a
   world keep playing; only new logins and map entries fail. As a proxy it would
   be a hard SPOF for all gameplay traffic and would have to be scaled with CCU
   rather than with login rate.
3. **Security is preserved without proxying.** The `sid`-bound, 30-second join
   token is what authorizes the direct connection, so bypassing the gateway gains
   an attacker nothing — they still need a signed token naming that exact server.

~~Note the `sid` check is currently conditional: it is skipped when either the
server's configured id or the token's claim is empty (`GameServer.cs:225-228`).
That is a soft spot worth closing.~~ **Resolved**: the check is now unconditional
(`GameServer.cs:847`) and the server always generates a non-empty id
(`Program.cs:19`).

**Proxy mode is a documented future option, not a plan.** It becomes attractive
only if we need client IP hiding / DDoS shielding of game-server pods, or strict
egress control where pods must not be publicly dialable. The cost is a hop of
latency, gateway bandwidth scaling with CCU rather than logins, and the gateway
becoming a gameplay SPOF.

### Consequences

- Game-server pods must be directly reachable by clients. That is a real
  deployment constraint: public addresses or port-mapped node ports per pod.
- The client must implement two connections and handle the handoff, including the
  case where the game server refuses a stale token.
- Docs updated in this PR: root `CLAUDE.md`, `README.md`, `backend/TEAM.md`,
  `backend/gateway/CLAUDE.md`, `backend/gateway/docs/README.md`,
  `backend/gameserver-dotnet/docs/DESIGN.md`. Diagram labels in
  `IdeaATeckStack/RPG-MMO-indie.drawio` still say "UDP/KCP Router" and are listed
  as follow-up rather than hand-edited XML.

### Follow-up work

- ~~**S** — Make the `sid` check unconditional: refuse a token with no `sid`, and
  refuse to start a server with no id, instead of skipping the comparison.~~
  **Done.** `GameServer.cs:847` rejects empty and mismatched `sid`
  unconditionally; `Program.cs:19` always generates a non-empty server id.
- **S** — Update the drawio diagram labels (pages 1, 2, 3, 8/9) to "Gateway
  (auth + redirect)". Page 4 is already correct — it has no gateway lifeline.
- **M** — If pod exposure becomes a problem, prototype KCP proxy mode behind the
  same `EnterWorldResponse` contract and measure the added latency before adopting.

---

## ADR-4 — Redis role overload

### Context

The criticism: Redis is being used as session store, service registry, and event
bus at once; those have different durability and eviction needs.

### Current state

Three distinct roles, all on one instance, all through typed interfaces:

| Role | Keys | Owner | Durability need |
|---|---|---|---|
| Sessions | `session:{user_id}`, TTL 1h | gateway | Expendable — TTL is the point |
| Registry | `servers:id:{id}` hash, `servers:map:{map}` set | gateway + deploy script | **Must not be evicted** |
| Events | `events:game` stream + consumer group | gateway (consumer) | **Must not be evicted or trimmed** |

Key prefixes are already namespaced by role (`shared/constants/keys.go:5-8`) and
the gateway shares one connection pool across all three stores
(`gateway/cmd/gateway/main.go:96-101`).

The concrete risk found: **no eviction policy was configured**. The compose service
(`backend/deploy/docker-compose.yml:116-143`) set `appendonly`/`appendfsync`/`save`
but no `maxmemory-policy`. Redis defaults to `noeviction`, so the deployment was
accidentally correct — but the moment anyone adds a `maxmemory` limit for capacity
planning, the default would start silently evicting registry hashes and stream
entries, i.e. dropping live game servers out of matchmaking.

### Decision

**One Redis instance is acceptable at the current scale, with the roles separated
logically by key prefix, and `noeviction` set explicitly.** Fixed in this PR:
`--maxmemory-policy noeviction` is now passed explicitly with a comment explaining
that this Redis is a system of record, not a cache
(`backend/deploy/docker-compose.yml`).

We do **not** use separate logical databases (`SELECT n`): they share one memory
limit and one eviction policy anyway, so they would give the illusion of isolation
without the substance, and they complicate the shared connection pool.

**The split path**, to be taken at the Soft Launch tier or when any single role's
memory or ops profile diverges:

1. **Events first.** Streams are the one role that grows unboundedly without
   trimming and benefits from different persistence tuning. Move `events:*` to its
   own instance.
2. **Registry second**, if registry write rate becomes material — it is the role
   whose loss is most immediately visible to players.
3. **Sessions last** — they are the most cache-like and the most tolerant of loss.

The seam is already in place: each role is constructed separately in
`gateway/cmd/gateway/main.go:96-101` and only shares a client by choice, so
splitting is a change to that constructor block, not to any business logic.

### Consequences

- With `noeviction` and a memory limit, Redis returns errors on write instead of
  silently dropping data. That is the correct failure mode here — a failed
  registration is visible, an evicted one is not — but it means memory must be
  monitored, not left to self-manage.
- **`noeviction` without a `maxmemory` is not a weaker version of this decision,
  it is the opposite one** (#202, fixed 2026-08-22). Nothing bounded growth, and
  the ceiling that actually existed was the Redis pod's `limits.memory: 256Mi` —
  enforced by the kernel, which kills the process *whole* and loses sessions, the
  registry and the stream together. That is the outcome this ADR chose
  `noeviction` to prevent, reached by a route the ADR did not close. Both halves
  of the ceiling now exist: `maxmemory 128mb` in
  `deploy/k8s/data/redis.conf` (and the mirrored compose flag), at half the pod
  limit so the gap absorbs jemalloc fragmentation and copy-on-write during a
  persistence fork; and `MAXLEN ~ 30_000` on every `XADD`
  (`shared/storage/redisstore.DefaultStreamMaxLen`). Redis now refuses writes
  with `OOM command not allowed` while still alive and serving reads.
- Streams are trimmed at publish time — `XADD ... MAXLEN ~ 30_000`, sized from
  the gateway relay's consumer-lag tolerance (~50 events/s x a 10-minute outage
  window) rather than from a memory figure, and cross-checked at ~7MiB so the
  stream cannot be the thing that fills the instance. Entries older than that
  window are dropped rather than delivered: at-least-once is a promise to a
  consumer that is running.
- A Redis outage takes out login and map entry, but not sessions already in
  progress on game servers.

### Follow-up work

- ~~**S** — Set an explicit `maxmemory`~~ **done** (#202): `maxmemory 128mb`,
  half the 256Mi pod limit. Still open: a Prometheus alert on Redis memory
  utilisation and on `rejected_connections`/OOM write errors, now that eviction
  cannot silently absorb growth and the refusal is the only signal.
- ~~**S** — Add `MAXLEN ~` trimming to `EventStream.Publish` before any real
  publisher is wired.~~ **done** (#202), and it landed before the publisher, as
  this line asked.
- **M** — Split `events:*` onto its own instance at the Soft Launch tier; the
  gateway constructor takes a second address.

---

## ADR-5 — Streams, not pub/sub

### Context

The criticism: docs mention both "pub/sub" and "Redis Streams" for cross-server
events, which are different reliability models.

### Current state

The code is unambiguous — the docs are not.

**Zero raw Redis pub/sub exists.** No `PUBLISH`, `SUBSCRIBE`, `PSUBSCRIBE`, or
`*redis.PubSub` anywhere in Go or C#. Every `Publish`/`Subscribe` in the tree is a
method on the `storage.EventStream` interface, whose Redis implementation is
Streams-based: `XADD` (`redisstore/stream.go:92`), `XGROUP CREATE MKSTREAM`
(:118), `XREADGROUP` (:138), `XACK` after the handler returns (:164).

The gateway's relay is real and wired, contradicting CORE_FLOW.md:158-159 which
calls it an unimplemented stub: `events.NewRelay(...)` at
`gateway/cmd/gateway/main.go:159-160`, passed in via `server.WithEventRelay`.

**The producer half is now connected** (2026-09-03). At the time this ADR was
written the C# game server generated a real `entity_killed` event
(`GameServer/Server/GameServer.cs:367-376`) and published it into
`NoopEventStream`, which discarded it — `Program.cs` unconditionally supplied the
noop, and no Redis-backed `IEventStream` existed in C# at all (the project then
had no Redis dependency; ADR-1's self-registration work later added
StackExchange.Redis). That gap is closed: `GameServer/Events/RedisEventStream.cs`
publishes to `events:game` whenever `REDIS_ADDR` is configured — the same selector
as the registry — with the Go publisher's exact contract (`XADD`, fields
`type`/`payload`, `MAXLEN ~ 30000`) and a bounded drop-oldest queue so a Redis
outage can never stall or grow inside the tick path (loss is counted:
`gameserver_events_dropped_total` / `gameserver_events_publish_failures_total`,
see `gameserver-dotnet/docs/METRICS.md`). The same change fixed the logical stream
name: the C# publisher used the literal `"game_events"`, which would have XADDed
into `events:game_events` — a key nothing reads — instead of `events:game`
(`constants.GameEventStream`); it was harmless only while the sink was the noop.
**The consumer half is still not joined to clients**: the gateway's sink only logs
and counts; it does not fan out, because `shared/messages` has no client-facing
`MsgEvent` type (`gateway/server/server.go:91-106`).

### Decision

**Redis Streams with consumer-group ACK is the only mechanism for cross-server
events.** The rule:

- **Streams** for anything that needs a delivery guarantee — `boss_killed`,
  `rare_drop`, `inventory_changed`, `season_ended`, reward grants. ACK after the
  handler succeeds, so a consumer restart replays rather than drops.
- **Plain pub/sub** is reserved for genuinely fire-and-forget presence-style
  signals where a missed message is harmless. **Nothing uses it today**, and
  nothing should adopt it without a note in this file explaining why loss is
  acceptable for that signal.

All ambiguous "pub/sub" doc language is corrected in this PR to say either "Redis
Streams" or "event stream". `backend/shared/docs/DESIGN.md:82-116` already stated
this rule correctly; it is now consistent everywhere else.

### Consequences

- Every event consumer must be idempotent: ACK-after-handler means at-least-once
  delivery, so a crash between handling and ACK replays the event.
- Consumer groups need a naming convention and pending-entry monitoring; a
  consumer that dies mid-handle leaves entries in the PEL until claimed.
- ~~Today no event crosses a process boundary~~ (closed 2026-09-03:
  `entity_killed` now crosses game server → Redis → gateway relay when
  `REDIS_ADDR` is set). The cross-server features that depend on events reaching
  *clients* (world announcements, cross-map loot notifications) still do not work
  — the relay's sink logs and counts, and no `MsgEvent` exists on the wire.

### Follow-up work

- ~~**M** — Add a Redis `IEventStream` to the C# server so `entity_killed` actually
  publishes. Requires taking a Redis dependency in a project that currently has
  none — coordinate with the ADR-1 self-registration work, which needs the same
  client.~~ **Done** (2026-09-03): `RedisEventStream` over the StackExchange.Redis
  dependency ADR-1 introduced, selected by `REDIS_ADDR` like the registry.
- **M** — Add `MsgEvent` to `shared/messages` and turn the gateway's log-only sink
  into a real client fan-out with interest filtering.
- **S** — Document the consumer-group naming convention and add a Prometheus alert
  on pending-entry-list depth.

---

## ADR-6 — Crash recovery

### Context

The criticism: crash recovery is incomplete — there is a data-loss window and no
checkpointing.

### Current state — what exists

| Mechanism | Evidence |
|---|---|
| PostgreSQL player persistence, fail-fast on bad DSN | `GameServer/Persistence/PostgresPlayerStore.cs:98-134`; `Program.cs` returns 1 if unreachable |
| Periodic async save, off the tick thread | `AsyncSaver.cs:67-85`, interval 30s (`Program.cs`) |
| Final save on graceful shutdown (twice) | `AsyncSaver.cs:82-84` and `GameServer.cs:165-166` |
| Reconnect hold window, 30s map / 60s dungeon | `GameServer.cs:30,333-365`; cancelled on reconnect :245-251 |
| Agones health ping loop | `GameServer/Agones/AgonesSdk.cs:31-57`, 2s interval |
| Registry TTL expiry mechanism | `redisstore/registry.go:80` |

CORE_FLOW.md:250-251 claims reconnect holds do not exist; that is stale — they were
implemented in the C# server.

### Current state — what is missing

1. **Up to 30 seconds of player state is lost on an unclean crash.** The save
   interval is 30s and there is no journal, so the loss window is bounded by
   `SaveInterval` — position, HP and map only, since those are the only persisted
   fields (`schema.sql:12-23`).
2. **No final save on disconnect** — *fixed in this PR.* Hold expiry called
   `_world.RemoveEntity` without saving first (`GameServer.cs:356`), so a player
   whose hold lapsed lost everything since the last 30s sweep. The hold-expiry path
   now persists that player before removing them.
3. **`--agones` does nothing** — *documented in this PR.* `Program.cs` selected
   `NoopAgonesSdk` in **both** branches of the flag, so no `Ready`/`Health`/
   `Shutdown` was ever reported. Agones cannot detect an unhealthy C# pod today.
   The dead conditional is removed and the flag now logs a warning.
4. **No dungeon checkpointing.** Zero hits for "checkpoint" outside aspirational
   docs. Dungeons use the same 30s sweep as maps, so a dungeon-server crash loses
   the run.
5. **No WAL/journal**, and non-player entities (mobs, projectiles), pending inputs,
   in-flight combat and hold timers are never persisted — all lost on crash.
6. **Registry entries outlive dead servers** (ADR-2): heartbeat has no caller.

### Decision

**Accept a bounded ≤30s loss window for player position/HP/map as a deliberate MVP
tradeoff**, and accept total loss of transient world state (mobs, projectiles,
in-flight combat). Rationale: the persisted fields are cheap to re-derive from the
player's perspective — a rubber-band of up to 30s of walking — whereas
per-tick persistence would put synchronous I/O anywhere near a 66ms tick budget,
which `backend/gameserver-dotnet/CLAUDE.md:44` forbids outright.

**Reduce the window at the edges rather than shortening the interval**: save on the
events that matter (disconnect/removal — done here; zone transfer and dungeon
completion — follow-up) instead of paying for a faster global sweep.

This acceptance is **conditional on the loss being invisible to economy and
progression**. Anything with real value — currency, items, quest completion — must
be written through Nakama transactionally at the moment it is granted, never left
to the 30s sweep. That boundary is what makes a 30s gameplay-state window
tolerable rather than a duplication exploit.

### Consequences

- A crash costs at most 30s of movement/HP per player, plus the entire live
  encounter state (mobs reset, loot not yet granted is gone).
- Dungeon runs are not crash-safe. A dungeon crash loses the run with no checkpoint.
- Until Agones health reporting works, an unhealthy C# pod is not restarted by the
  orchestrator — the crash-recovery story assumes a supervisor that currently is not
  watching.

### Follow-up work

- **S** — Save on zone/map transfer, the other point where an entity leaves a world.
- **M** — Wire the real Agones SDK in C# so `Ready`/`Health`/`Shutdown` are
  reported and unhealthy pods are actually replaced. This gates the whole
  orchestration story.
- **M** — Dungeon checkpoints: persist party progress at encounter boundaries into
  a `dungeon_checkpoints` table (already named in `backend/shared/CLAUDE.md:29`,
  never built).
- **L** — Durable transient state (mob HP, encounter progress) if playtesting shows
  losing an in-progress boss fight is unacceptable.

---

## ADR-7 — CCU and cost figures are unbenchmarked estimates

> ## ⛔ CURRENT STATE (2026-08-07, final) — capacity work is BLOCKED on hardware
>
> Read this before quoting any number from this ADR.
>
> | Question | Answer |
> |---|---|
> | Downstream bandwidth | **SOLVED to the threshold.** 45.9 KB/s per client at 200 players, inside ADR-7's `< 50 KB/s`. Ceiling is above 200 and no longer bracketed |
> | How reliable is that? | **0.3% spread across six runs.** Bytes on the wire do not care what else the host is doing |
> | Players per game server (tick) | **UNKNOWN — and unknowable on this machine** (the co-located readings below). **Update 2026-12-14:** a separate-host reading now exists for **one container shape** (load run I1, below); it is not a ceiling |
> | What binds now | **Tick time.** Bandwidth was the constraint at ~⅓ of the tick ceiling; three wire changes removed it, and tick now breaks first. (I1: on the engaged mix of 300 enemies per AOI, bandwidth fails `< 50 KB/s` at 100 players where tick p99 still passes 8.33 ms; the order depends on the mix) |
> | What unblocks it | **A separate machine for the load generator. Nothing else.** That part is **done for I1**; what remains is more container shapes, a server host with no co-tenant stacks and an A/B of the builds |
>
> **Update 2026-12-14 — separate-host run I1**
> (`docs/measurements/2026-12-10-load-i1.md`, develop `7f3ded9`, generator on its own EC2
> host in the server's VPC, sealed, 300 enemies, server in the stack's 1-vCPU / 256 MiB
> container, three runs per level): base-tick p99 median 0.99 / 2.42 / 7.36 / 9.37 /
> 18.38 / 24.05 ms at 25 / 50 / 100 / 125 / 150 / 200 players (`i1-20261210-p025`,
> `p050`, `p100`, `p125`, `p150`, `p200`, runs `r1..r3`). Bracket at the proposed
> 8.33 ms gate: last pass 100, first fail 125; at the 16.67 ms budget: last pass 125,
> first fail 150. At 200 the container was CFS-throttled in 48.3% of periods
> (quota-bound). Generator median CPU at most 53% with steal at most 1%, so the generator
> was not the slow end. **This is a bracket for this container shape, not a
> players-per-server ceiling**: the quota is one vCPU on a burstable-family host shared
> with other stacks, the bots never attack, and the 100-player p99 is 56% above the
> earlier single D1 run (`d1-20261209-r2-p100`, 4.72 ms) without an attribution. Do not
> quote 100 or 125 as a capacity. The co-located figures in the rest of this block stay
> lower bounds of unknown tightness.
>
> **The ~150-player figure below is STALE. Do not quote it as the current
> ceiling.** It was measured before Protobuf, before the entity-type enum and
> before id interning — three changes that removed 81% of the wire and, with it,
> the constraint that produced 150. Everything derived from it is stale too,
> including the "game servers implied" column in the root `CLAUDE.md` tier table,
> which divides tier CCU by 150.
>
> **Why a new number cannot be produced here.** The load generator runs on the
> same machine as the server under test and consumes *more CPU than it* (~261% of
> a core against ~120% at 200 players). Tick p99 is highly sensitive to that: at a
> fixed level it measured 67.4–70.8ms with the box quiet and 224.7–240.6ms with a
> deploy sharing it — a **3.3× swing**, with a monotonic dose-response against
> host load (9.00 → 67.83ms, 14.01 → 67.41ms, 15.29 → 70.28ms). The tick mean
> moves 1.7× under the same disturbance.
>
> So the generator's own load sits *inside* the measurement. Every tick figure
> from this host is a **lower bound — pessimistic, safe to plan against, but
> under-reporting headroom by an unknown amount.** Optimising against it would be
> tuning to an instrument known to be measuring the wrong thing.
>
> **Item 6 of the plan below is therefore promoted from a footnote to a
> BLOCKER.** It is not "nice to have before publishing a tier table"; it is the
> single prerequisite for any further capacity work. This is a measured
> conclusion, not a suspicion.
>
> ---
>
> **UPDATE 2026-08-07 — the primary benchmark has been run.**
>
> `backend/loadtest` now exists and the game-server capacity ceiling has been
> measured. Full write-up: **[BENCHMARK.md](BENCHMARK.md)**.
>
> | Measured (dev workstation, lower bound) | Result |
> |---|---|
> | Players per game server before tick p99 > 66.67ms | **150** ⚠️ **STALE — pre-Protobuf, see above** |
> | RAM per pod | **~30 MiB idle, ~50 MiB @100, ~82 MiB @200** — resolves the 30-45 vs 50 MB dispute |
> | Downstream bandwidth | **1.22 KB/s per in-AOI player**; 184 KB/s per client at 150 |
> | Bandwidth vs the < 50 KB/s threshold below | breached at **~41 players** ⚠️ **SUPERSEDED — now passes above 200** |
>
> **The bottleneck prediction in this ADR was wrong.** This ADR named brute-force
> AOI as "the most likely first failure". Measurement puts snapshot construction
> plus JSON serialization at ~80% of tick cost and the AOI scan at ~20% — a 5:1
> ratio, confirmed two independent ways (see BENCHMARK.md §5). Protobuf, not a
> spatial grid, is the highest-impact fix; the spatial grid drops to fourth.
>
> **Still unmeasured** (items 4 and 5 of the plan below): connection churn, and
> gateway login throughput. Also unmeasured on real hardware — every figure above
> came from a WSL2 dev box that was simultaneously running the load generator,
> Docker Desktop, Kubernetes and an AI agent. The ⚠️ markers on the tier tables
> stay until a VPS run replaces them.
>
> **A new blocker was found**: entities leak on disconnect
> (`gameserver_entities` never returns to 0), which turns the bounded O(n²) tick
> cost into an unbounded one on a long-lived server. BENCHMARK.md §7.

> **UPDATE 2026-08-07 (b) — the acceptance criterion in this ADR is not
> decidable as written, and has been changed.**
>
> This ADR defined the tick threshold as "p99 within the 66.67ms budget",
> evaluated at one player count from one run. The same build measured p99
> 53.46ms and then 72.47ms at 200 players, straddling the budget, which moved a
> reported ceiling by 50 players and forced a published claim to be withdrawn.
>
> **The cause was not what it first looked like.** The obvious reading is "p99 is
> a noisy statistic". It is not: repeated at a fixed level on a quiet machine, p99
> lands inside a **5.1% spread** over six runs. What p99 is, is
> *contention-sensitive*. Measured
> at one level with a CD deploy sharing the host, four runs sat in 72.9–74.6ms
> and two came back at 224.7 and 240.6ms — **p99 moved 3.3x while the tick mean
> moved 1.7x** under the identical disturbance. The disturbance is bimodal, not a
> smear, and this repo's load generator shares a machine with its self-hosted
> deploy runner.
>
> That correction matters for the withdrawn claim too: it means **53.46ms was the
> anomalous reading and 72.47ms the reproducible one**, so json@200 genuinely
> fails the budget.
>
> **More runs is the wrong fix, and the arithmetic says so.** A rule of "the level
> passes only if it passed every one of N runs" gets *worse* as N grows: with 2
> runs in 6 disturbed, the chance all N are clean is (4/6)^N — **0.44 at N=2, 0.30
> at N=3, 0.20 at N=4**. Unanimity at N=3 would mark a genuinely-passing level
> marginal roughly 70% of the time. N is not a defence against an outlier process.
>
> **Adopted instead**, in `backend/loadtest`:
>
> 1. **Don't measure during a deploy.** `scripts/encoding-sweep.sh` refuses to
>    start while a `cd.yml` run is in progress or queued. This is the actual fix;
>    everything below is containment for when it is bypassed.
> 2. **Decide a level on the MEDIAN p99 across its runs**, not on unanimity. A
>    minority of disturbed runs cannot move a median.
> 3. **Report the min..max bracket and flag straddles.** A level whose runs
>    straddle the budget is still named, because that is the evidence a reader
>    needs — it is just no longer allowed to silently decide the ceiling.
> 4. **Record host load per run** (`host.load_avg_1`), as evidence, never as a
>    verdict input. A tempting rule — "achieved tick rate below the configured
>    rate means the process was starved, so the run is invalid" — was tried and
>    **rejected**: a genuinely saturated server loses ticks the same way (measured
>    10.46 ticks/s at 300 players and 12.51 at 400, both real capacity limits,
>    against 12.87–13.48 for a quiet box disturbed by a deploy). Such a rule would
>    classify real saturation as an environment fault and hide the ceiling — an
>    error in the optimistic direction. The tool cannot tell the two apart from
>    its own metrics and does not pretend to.
>
> **Until a level has been measured this way, treat every player-count ceiling in
> this project as approximate to ±50**, including the 150 in the table above.
>
> **Item 6 of the plan below (re-run on real hardware) now has a measured reason,
> and it is not "the box is too noisy".** With the CD guard held and host load
> recorded, six repeats of a fixed level held a 5.1% p99 spread — usable. The
> problem is subtler: **the load generator runs on the same machine as the server
> under test and consumes more CPU than it** (~261% of a core against ~120% at 200
> players), and p99 tracked host load monotonically within that quiet set
> (load 9.00 → 67.83ms, 14.01 → 67.41ms, 15.29 → 70.28ms, rising as the generator
> warmed up).
>
> So the generator's own load is *inside* the measurement. That makes every tick
> figure from this host a **lower bound — pessimistic, not optimistic**: the
> server is competing with the thing measuring it, so its measured capacity is
> below its true capacity. Safe to plan against, but it under-reports headroom,
> and the size of the under-report is unknown. A number anyone sizes a fleet on
> needs the generator on separate hardware.
>
> **Bandwidth is unaffected and is the better criterion.** It reproduced to within
> **0.3%** across six runs at a fixed level and **0.4%** across two sweeps on
> different builds, because bytes on the wire are
> not a tail statistic and do not care what else the host is doing. It is also the
> *binding* constraint — roughly a third of the tick ceiling. **Fleet sizing should
> use the bandwidth threshold**, and a change whose purpose is sending fewer bytes
> should be judged on it rather than on a contention-sensitive CPU threshold.

### Context

The criticism: the CCU and cost tables are presented as fact but nothing has been
measured.

### Current state

The criticism is correct. Every CCU, cost, RAM and latency figure in the repo is a
planning estimate. No load test exists — the only traffic generator is
`backend/smoketest`, which drives exactly **one** simulated client through one
login and 10 inputs (`smoke/helpers.go:42-43`), and is a correctness check, not a
benchmark.

Unsourced figures, all now marked as estimates in this PR: the four-tier cost/CCU
tables (root `CLAUDE.md`, `README.md`, `backend/deploy/CLAUDE.md`,
`backend/deploy/docs/README.md`, `backend/docs/CORE_FLOW.md`); the gateway targets
"2000+ concurrent clients", "< 1ms forwarding", "< 100MB at 1000 CCU"
(`backend/gateway/CLAUDE.md:56-58` — note the latency target describes packet
forwarding the gateway does not do, per ADR-3); and game-server RAM, which the
docs give as "~30-45MB/pod" (`CLAUDE.md:109`) while the drawio says "~50MB"
(`IdeaATeckStack/RPG-MMO-indie.drawio:115`) — two different numbers for the same
thing, neither measured.

The one figure that is real is the tick budget: 66ms at 15Hz, already instrumented
as a histogram (`GameServer/Observability/GameMetrics.cs:75-78`) with an overrun
warning at 2× budget (`GameServer/Server/TickLoop.cs`).

### Decision

**Mark every CCU/cost/performance figure as an unbenchmarked estimate until a load
test produces real numbers**, and treat the tick budget as the anchor metric that
everything else is derived from. Capacity claims are not to be repeated in
customer-facing or planning material without a benchmark reference.

### Benchmark plan

**What to measure**, in priority order:

1. **Tick p99 vs entity count** — the primary ceiling. Step entity count until p99
   crosses the budget. This is the number that determines per-map capacity, and it
   is expected to bend early because AOI is a brute-force O(n²) scan per tick.
   *(Measured: breaks at 160 players. The expectation about AOI was wrong —
   serialization dominates 5:1. BENCHMARK.md §5.)*
2. **Snapshot bandwidth per client** — bytes/sec/client vs nearby-entity count.
   Snapshots are delta-encoded JSON with a keyframe every 30 snapshots, so this is
   expected to be the first thing that hurts on mobile networks. *(Measured: yes —
   1.22 KB/s per in-AOI player, breaching the 50 KB/s threshold below at ~41
   players, well before the tick budget breaks.)*
3. **RAM per 100 players** — resident set at 0 / 100 / 500 players, to replace the
   contested 30-45MB vs 50MB claim with a measured curve.
4. **Connection churn** — join/leave rate the accept path sustains, including the
   reconnect-hold bookkeeping, which allocates a timer per disconnect.
5. **Gateway login throughput** — logins/sec and p99 auth latency. Note this
   replaces the meaningless "packet forwarding latency" target: the gateway's real
   hot path is authentication and map assignment.

**Tooling**: build a `backend/loadtest` binary seeded from `backend/smoketest` —
the `Runner` already performs a full login → enter-world → join → input loop, so
the load generator is N concurrent `Runner`s with a configurable input rate,
plus latency histograms and a CSV/Prometheus output. Deliberately **not built in
this PR**; specced as a follow-up so the ADR is not blocked on it.

**Acceptance thresholds**, all tied to the 66ms budget at 15Hz:

| Metric | Threshold |
|---|---|
| Tick p99 | < 33ms (half the budget) at target entity count — headroom for GC and spikes |
| Tick p99 hard fail | ≥ 66ms — the simulation is late and clients rubber-band |
| Tick overrun warnings | zero at steady state |
| Snapshot bandwidth | < 50 KB/s per client at typical AOI density (mobile-network assumption) |
| RAM | < 256Mi per pod at target capacity — the Agones game server memory limit (request 128Mi) |
| Auth p99 | < 100ms |

A tier's CCU claim is only publishable once a run at that CCU holds every threshold.

### Consequences

- Tier tables stay in the docs as planning aids but are explicitly labelled
  estimates, so nobody sizes a launch on them.
- The AOI implementation is the most likely first failure. Measuring before
  optimising avoids rewriting it on a guess.
- Until the load test exists, per-map capacity (ADR-2) is set by assumption.

### Follow-up work

- ~~**M** — Build `backend/loadtest` per the spec above.~~ **Done** — see
  `backend/loadtest/`.
- ~~**M** — Run the benchmark matrix~~ **Partially done** — tick-vs-entity-count,
  snapshot bandwidth and RAM are measured (BENCHMARK.md). Connection churn and
  gateway login throughput are still open.
- **S** — Add explicit histogram buckets around the 66ms budget instead of the OTel
  defaults, so p99 is readable near the threshold. **Still worth doing**: the
  nearest edges are 0.05s and 0.075s, which straddle the 0.0667s budget, so an
  interpolated p99 near the threshold is imprecise. `backend/loadtest` works
  around this by also reporting the exact fraction of ticks above the 0.05 edge.
- **L** — **Protobuf/FlatBuffers on the snapshot path. Now the top-priority
  performance item**, ahead of AOI work: measurement attributes ~80% of tick cost
  and effectively all of the bandwidth problem to JSON encoding.
- **S** — Move serialization off the tick loop. `WireProtocol.NewEnvelope`
  serializes inline while `Connection.Send` merely enqueues; doing it in the
  writer task removes the dominant term from the critical path without changing
  the encoding.
- ~~**S** — Fix the entity leak on disconnect (BENCHMARK.md §7). Highest priority of
  all — it makes the O(n²) cost grow with cumulative joins rather than concurrent
  players.~~ **Done.** `entityAttached` flag + `finally` block in `GameServer.cs`
  ensures every exit path calls `OnPlayerDisconnected`. BENCHMARK.md §16 re-ran
  the sweep after this fix.
- **S** — Stagger per-connection keyframe counters to stop the keyframe stampede.
- **M** — Spatial-grid AOI. Measurement demotes this: it targets the ~20% term.
- **⛔ BLOCKER (generator separation done for one container shape, 2026-12-14, run
  I1; the tier CCU numbers are still not replaced)** — Put the load generator on a
  **separate machine** from the server under test, then re-run the matrix and replace
  the tier CCU numbers. I1 did the separation and a bracket on a 1-vCPU / 256 MiB
  container; still open: other container shapes, a server host with no co-tenant
  stacks, and an A/B of the pre- and post-engine-hooks builds.
  This is no longer one item among several: bandwidth is solved, tick now binds,
  and tick is precisely the statistic a co-located generator distorts (measured
  3.3x on p99, with a dose-response against host load). **No further capacity
  work is meaningful until this is done** — see the CURRENT STATE block at the
  top of this ADR.
- **M** — Measure the two remaining plan items: connection churn, and gateway
  login throughput (`-auth=nakama` in `backend/loadtest` drives the real path).

---

## ADR-8 — Realtime-path security: PSK encryption, split secrets, rate limits

### Context

Three gaps existed on every internet-reachable surface of the realtime path:

1. **The wire was plaintext.** `shared/transport` created KCP sessions with a
   `nil` `BlockCrypt`. The join token and all gameplay state travelled in the
   clear over UDP, where anyone on the path could read a token and replay it
   against the game server inside its 30s TTL.
2. **One secret protected everything.** `JWT_SECRET` signed the Nakama-issued
   client auth token *and* the gateway-issued join token. The join secret has to
   be distributed to every game server pod, so the blast radius of one
   compromised pod was the whole authentication system — including the ability
   to mint auth tokens for arbitrary users.
3. **Nothing was rate limited.** Connection accepts, gateway frames and the
   `gateway_token` RPC were all unbounded. A single host could exhaust a gateway
   process, and an unbounded `gateway_token` loop is a free oracle for minting
   the credentials to do it with.

### Decision

**1. KCP encryption is opt-in via a pre-shared key.** `transport.WithKey`
(`TRANSPORT_KEY`, 32-byte hex recommended, passphrases stretched with
HKDF-SHA256) installs kcp-go's AES-256 `BlockCrypt`. Empty key = plaintext,
which stays the dev default but makes a KCP listener log a WARN on every start.

*Why a PSK and not per-session keys.* The correct end state is a per-session key
handed out with the join token (or DTLS), because a PSK is one secret shared by
every client binary: extract it from one APK and you can decrypt any session you
can capture. A PSK is still a strict improvement — it defeats the passive
observer, which is the realistic threat on mobile carrier and public Wi-Fi
networks — and it costs no protocol change, no key-exchange state, and no
change to the join-token flow. Per-session keying needs a new field in
`EnterWorldResponse`, matching Unity-client work, and a key schedule on the
game-server side; that is a deliberate follow-up, not MVP scope.

**2. Join tokens get their own secret, and both secrets rotate.**
`JOIN_TOKEN_SECRET` signs gateway→gameserver join tokens; `JWT_SECRET` keeps
signing the Nakama→client auth token. Unset `JOIN_TOKEN_SECRET` falls back to
`JWT_SECRET` (old behaviour, so no deployment breaks on upgrade) with a
start-up warning. Both variables accept a comma-separated list
(`jwt.Keyring`): the first entry signs, all entries verify, so rotating a
secret no longer logs the whole population out.

**3. Rate limits at every entry point,** using one shared token-bucket
(`shared/ratelimit`):

| Surface | Default | Key |
|---|---|---|
| Gateway accepts | 10/min, burst 10 | source IP |
| Gateway inbound frames | 60/s, burst 120 | connection |
| Nakama `gateway_token` | 0.2/s, burst 5 | user id |

Rejections increment `gateway_rate_limited_total{reason}`. The per-connection
check is a struct field, not a map lookup — 10.8 ns/op, 0 allocs — because it
runs on every inbound frame. A connection that trips it gets one explicit
`rate limited` error frame and is then closed: replying to every over-limit
frame would turn the limiter into an amplifier.

### Consequences

- ~~**KCP is not reachable end to end today.**~~ **Stale; superseded by ADR-32.**
  When this was written `gameserver-dotnet` had no KCP implementation and
  `--transport=kcp` applied only to the client→gateway hop. Since then the C#
  server gained KCP with kcp-go-compatible `TRANSPORT_KEY` crypto
  (`GameServer/Net/Transport/KcpCrypto.cs`), and ADR-32 makes KCP/UDP the
  **only** gameplay transport: the game-server hop is always KCP, while the
  gateway hop is always TCP (optionally TLS, ADR-23) and no longer uses
  `TRANSPORT_KEY`. Authenticated confidentiality on the gameplay hop is the
  sealed session (ADR-22/25), not the PSK.
- Encryption fails closed and *silently*: a peer with the wrong key produces
  datagrams that decrypt to noise and are dropped as malformed segments. There
  is no error, only a connection that never establishes. Operators rolling
  `TRANSPORT_KEY` must roll both sides together — there is no rotation window
  for the transport key, unlike the JWT secrets.
- The rate limiters are per process. N gateway replicas admit N x the limit per
  IP; N Nakama instances admit N x the limit per user. Accepted for the MVP
  (single-instance tiers); the upgrade is a Redis-backed counter on the Redis
  the gateway already depends on.
- Splitting the secrets means two values to manage in every deployment. The
  fallback keeps that optional, at the cost of a warning nobody can miss.

### Follow-up work

- **L** — Per-session transport keys: mint a key with the join token, return it
  in `EnterWorldResponse`, key the game server's KCP session from it. Requires
  Unity-client work.
- ~~**M** — KCP + `TRANSPORT_KEY` in `gameserver-dotnet`, so hop 2 can be
  encrypted at all.~~ Done; KCP is now the only gameplay transport (ADR-32).
- **M** — `JOIN_TOKEN_SECRET` support in `gameserver-dotnet` (see the gateway
  CHANGELOG for the exact call site); until then the split cannot be turned on
  in production without breaking joins.
- **S** — Redis-backed rate limiters for multi-replica correctness.
- **S** — Fail start-up (rather than warn) on the dev-default `JWT_SECRET` when
  a `production` profile flag is set.

---

## ADR-9 — Wire encoding: Protobuf, migrated by content sniffing

**Status:** accepted, implemented 2026-08-07.

**Context.** [BENCHMARK.md](BENCHMARK.md) measured that snapshot construction
plus `JsonSerializer` accounted for ~80% of tick cost against ~20% for the
brute-force AOI scan, and that ADR-7's own acceptance threshold of
`< 50 KB/s per client` broke at **~41 players** — less than a third of the
150-player tick-budget ceiling. Bandwidth, not tick time, was the binding
constraint, and JSON was the entirety of it. Protobuf was already the stated
production encoding in the extension-seam table; the measurement moved it from
"later polish" to the first thing to do, ahead of spatial-grid AOI.

**Decision.**

1. **One schema, two generators.** `backend/shared/proto/wire.proto` is the
   single source of truth. Go and C# bindings are generated from it by
   `shared/proto/generate.sh` and **committed**, so no CI runner and no fresh
   clone needs `protoc`. A `proto-generated` CI job regenerates and fails on any
   diff, which is what stops the committed output from drifting from the schema.

2. **No parallel hand-written definitions.** The C# game server's hand-written
   mirrors of the Go structs were deleted; the generated types are now its only
   message classes. Legacy JSON is produced by a hand-written
   `Utf8JsonWriter`/`Utf8JsonReader` codec over those same generated types, so
   there is still exactly one definition of every message.

3. **Migration is by content sniffing, not negotiation.** A JSON body always
   starts with `{` (0x7B); a Protobuf `Envelope` always starts with `0x08`, the
   tag for field 1 (`type`), which proto3 never elides because `type >= 1` for
   every real message. One byte therefore identifies the encoding. Encoding is
   latched **per connection**, and a server always replies in the encoding it was
   addressed in.

**Why sniffing rather than a version field or a handshake.** The gateway, the
game servers and the Unity client deploy independently — under Agones they are
literally separate pods rolling at different times. A negotiated handshake would
add a round trip to every connection and still need a fallback path; a version
field in the envelope would have to be understood by both sides *before* it could
be read, which is the same bootstrapping problem one layer down. Sniffing gives a
rollout with no flag day, no ordering requirement between components, and no
window in which a mismatched pair is broken. It also makes the benchmark
single-variable: because the server answers in the client's encoding,
`loadtest -encoding json|proto` A/B-tests one unchanged binary.

The cost is that a corrupt frame not starting with `{` is reported as a Protobuf
parse failure rather than as "unrecognised encoding". Both are fatal for the
frame and both close the connection, so nothing is lost.

**Consequences.**

- Framing (`[4-byte big-endian length][body]`) is unchanged, so
  `shared/transport` and the TCP/KCP layer needed no changes and cannot observe
  the difference.
- `messages.UnmarshalPayload` became a method on `Envelope` so the encoding
  travels with the bytes it describes. Go API break, not a wire break.
- JSON remains supported and is still the default for existing callers. It is
  the legacy path and should be retired once no pre-Protobuf client remains; that
  retirement is a separate decision with its own deprecation window.
- `EntitySnapshot.type` is still a string and `id` is still a full string.
  Interning either would shrink the hottest message further but changes what the
  field *means*, so both are deliberately out of scope here — see
  `shared/docs/DESIGN.md`.

**Revisit if** a client appears that cannot be upgraded, or if measured
bandwidth still fails the ADR-7 threshold at the player counts a tier is sized
for — in which case the next lever is field-level (entity-type enum, interned
IDs), not another encoding swap.

---

## ADR-10 — Shared simulation: pure logic boundary, ECS on the server only

> **Narrowed by [ADR-12](#adr-12--the-server-goes-to-real-ecs-staged-under-the-constraints-adr-10-and-adr-11-set)
> (2026-08-14).** Decision 1 said Arch is the server's entity storage; it is now also
> the server's *execution* model, staged. The boundary this ADR draws is unchanged and
> is the binding constraint on how far that can go: no `Arch.Core` type crosses into
> `Shared.GameLogic`, its `in EntityState` / `in Vec2` signatures are frozen, and the
> golden vectors stay bit-exact.

> **Extended by [ADR-35](#adr-35--the-engine-reaches-game-rules-only-through-static-engine-hooks-and-a-stub-gate-proves-it)
> (2026-12-09).** The boundary above is unchanged. ADR-35 adds a second, narrower one on
> the server side of it: the game server engine (`GameServer/`) reaches game rules in
> `Shared.GameLogic` only through the static hook classes in `Shared.GameLogic.EngineHooks`,
> so a customer can replace every rule body without touching the engine. Contract:
> [`SGL-ENGINE-CONTRACT.md`](../gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md).

**Status:** accepted 2026-08-11. **Implemented** — both halves, as of 2026-08-17.

> **What landed since.** The Context below describes the state on 2026-08-11 and is
> left as written; two of its statements are no longer true of the code:
>
> - *"the client references nothing today"* — the Unity project consumes
>   `Shared.GameLogic` as a UPM git package, pinned in `packages-lock.json` to
>   `sgl-v0.1.9`. Client and server run the same movement, combat and validation code,
>   which is what this ADR existed to make possible.
> - *"not yet implemented"* — the server's Arch migration ran to completion in five
>   stages under [ADR-12](#adr-12--the-server-goes-to-real-ecs-staged-under-the-constraints-adr-10-and-adr-11-set);
>   `SystemSchedule`, `SimulationSchedule`, `SimChunk`, `WorldReader`/`WorldWriter` and
>   `ComponentAccess` are all on `develop`.
>
> The boundary itself is unchanged and still holds: no `Arch.Core` type crosses into
> `Shared.GameLogic`, the `in EntityState` / `in Vec2` signatures are frozen, and the
> golden vectors are bit-exact across both runtimes.

**Context.** The game server is to move its entity storage to
[Arch](https://github.com/genaray/Arch), an archetype/chunk ECS for C#. At the
same time, the long-stated goal that the Unity client and the server run *the
same simulation code* (`Shared.GameLogic`) is still unrealised: the client
references nothing today. Doing both at once forces a decision that is easy to
get wrong by default — whether "share the simulation" means sharing the ECS.

It does not. An ECS is a storage and scheduling choice. The game's rules are
what must agree between the two sides, and those are separable from the
container they are iterated out of.

**Decision.**

1. **Arch replaces `GameWorld` as the server's entity storage.** Not additive,
   not alongside — two sources of truth inside one tick is a synchronisation bug
   generator. Arch owns entity identity, component storage, queries and
   iteration order.

2. **`Shared.GameLogic` stays ECS-free.** No `Arch.Core` type may appear in its
   public or internal surface: no `World`, no `Entity`, no `QueryDescription`, no
   `[Component]`. It remains static functions over plain structs. Arch systems on
   the server iterate and *call into* it; they do not absorb it. The same rule
   already bars `UnityEngine` — this extends the constraint to the second engine
   now in play, for the same reason.

3. **The client consumes it as source, not as a DLL.** `Shared.GameLogic`
   multi-targets `netstandard2.1;net10.0` and carries a `package.json` +
   `.asmdef`, consumed by Unity through a UPM git dependency with a `?path=`
   subfolder reference **pinned to a tag**. The normative form, in the client's
   `Packages/manifest.json`:

   ```json
   "com.rpgmmo.shared-gamelogic": "https://github.com/Cuvara/rpg-mmo-server.git?path=/backend/gameserver-dotnet/Shared.GameLogic#sgl-v0.1.0"
   ```

   Compiling from source is what keeps IL2CPP from having to swallow a
   `netstandard2.1` assembly, keeps the code steppable in the Editor, and removes
   any possibility of binary drift between what the server ran and what the client
   shipped. "Release" here therefore means **stamping a commit with a tag**, not
   building an artifact. A `.tgz` on GitHub Releases would be strictly worse — UPM
   consumes local paths, git URLs and registries, but not tarball URLs.

   This mechanism is not novel in this project: the Unity client already resolves
   `com.company.build-pipeline` through the identical `git?path=#ref` form, and
   `rpg-mmo-server` is public, so no credential or deploy key is involved on a
   developer machine or in CI.

   **Pin a tag, never a branch.** A branch reference means the rules the client
   predicts with change whenever someone pushes, silently, with no commit in the
   client repo to attribute the change to. A tag makes adopting new rules a
   deliberate, reviewable act, and `packages-lock.json` records the resolved
   commit so a build stays reproducible even if a tag is moved. Tags are
   `sgl-vX.Y.Z` with no `/`, since a slash is a valid git ref but its handling
   inside a UPM `#fragment` is unverified.

   Two mechanical guards make the boundary self-enforcing rather than
   review-dependent: `<LangVersion>9.0</LangVersion>` on the csproj makes the
   *server* build reject C# 10+ syntax the client could not compile, and
   `"noEngineReferences": true` in the asmdef makes the *client* build reject a
   `UnityEngine` reference. Each side fails on the rule the other side would
   otherwise not notice being broken.

4. **Conformance is mechanical, not editorial.** A committed set of golden
   vectors — `(state, input, dt) → expected state` — is executed by the server's
   xUnit suite *and* by the Unity Test Runner, from the same fixture files. A
   divergence fails CI on whichever side moved. Without this, "shared logic" is
   a shared file, not shared behaviour.

   The format is constrained by both readers, so it is fixed here rather than
   left to whoever writes first:

   - **Floats are stored as their IEEE-754 bit pattern** (`"x": "0x40551EB8"`),
     compared with `BitConverter.SingleToInt32Bits`. Decimal text does not
     round-trip identically through two different serializers, and a fixture
     compared with a tolerance would not be testing the property this ADR exists
     to protect. Storing bits also makes the assertion self-documenting.
   - **The top level is an object, not an array** (`{"cases": [...]}`), and the
     schema stays flat with public fields only — no dictionaries, no properties.
     That is the subset Unity's built-in `JsonUtility` can read, so the client
     needs no JSON package at all.
   - Fixtures are read by **EditMode** tests from the package path. A PlayMode or
     IL2CPP build cannot read arbitrary paths and would need `Resources/` or
     `StreamingAssets/`; that is deferred until something actually requires it,
     since these are a CI conformance gate rather than a runtime asset.

5. **The determinism budget is explicit.** `Shared.GameLogic` may use only
   IEEE-754-exact float operations: `+ - * /`, comparison, and
   `MathF.Min/Max/Abs/Sqrt`. Transcendentals (`Sin`, `Cos`, `Atan2`, `Pow`,
   `Exp`) are **not** permitted, because their results are implementation-defined
   and the two sides run different compilers on different architectures
   (NativeAOT x64 server, IL2CPP ARM64 client). Adding one is an amendment to
   this ADR, not a code review comment.

   **Choosing exact operations is not sufficient — every intermediate must be
   rounded to `float` explicitly.** Amended 2026-08-11, after the golden vectors
   caught a real divergence on their first run in Unity. C# permits a float
   expression to be evaluated at higher precision than `float` (ECMA-334
   §11.3.7), and the two runtimes take different options: .NET 10's RyuJIT
   evaluates strictly in float32, while Unity's Editor Mono JIT keeps
   double-precision intermediates and rounds once at the end. `X * X + Y * Y`
   therefore produced results differing by one ULP — and because that value feeds
   magnitude comparisons, the two sides could take *different branches*, not just
   report slightly different numbers.

   Two shapes carry the hazard, and both are now written defensively in the
   library:

   - **Compound arithmetic** — write `(float)((float)(a * b) + (float)(c * d))`,
     never `a * b + c * d`.
   - **Multiply-add** (`a + b * c`) — additionally at risk of being contracted
     into a single FMA instruction, which rounds **once** instead of twice and so
     yields a different float. Split the multiply into its own `float` local to
     deny the contraction.

   Note what this cost to find: the operations were already legal under the rule
   above, every server test passed, and nothing warned. Only replaying the golden
   vectors under the *other* runtime exposed it — which is the entire reason
   decision 4 exists.

**Why not share the ECS.** Four reasons, in descending weight:

- Arch's Unity story is thin. The integration guide is one paragraph — "build
  Arch as a DLL and add it to the Unity project" — with no statement about
  IL2CPP, AOT, code stripping or source generators, and it concedes there is no
  example project. That is enough to build on; it is not enough to place the
  determinism contract on top of.
- The client already ships Unity DOTS (Entities 1.4.8, Burst, Collections).
  Two ECS frameworks in one IL2CPP build means two sets of AOT generic
  instantiations and two stripping surfaces, for no gameplay benefit.
- Arch is not Burst-compatible. If client-side prediction ever moves into a
  Burst job, the logic must already be static functions over blittable structs —
  which is exactly what constraint 2 preserves and what an Arch-typed API would
  foreclose.
- Arch is at `2.1.0-beta`. Coupling the shared contract to it makes every
  upgrade of a pre-1.0-stability dependency a client rebuild with prediction
  divergence as the failure mode.

**What must change first.** Four properties of the current
`Shared.GameLogic` block both halves of this, and are prerequisites rather than
follow-ups:

| | Current | Required | Why it blocks |
|---|---|---|---|
| Target framework | `net10.0` only | `netstandard2.1;net10.0` | Needed for the server-side and tooling builds; see the note below on why it is not sufficient |
| `EntityState.Id` | `string` | integer handle | A managed reference inside an ECS component puts a pointer in every chunk and is prohibited outright under Burst |
| `EntityState.Type` | `string` | enum | Same, plus it duplicates `EntityType` which the wire already carries as an enum |
| `AoiLogic.GetNearbyEntities` | returns `new List<EntityState>()` | fills a caller-provided `Span<T>` | Allocates per call, per tick, per entity — the cost Arch exists to remove |

**Multi-targeting alone does not make the library Unity-consumable, and the
constraint that matters is not `netstandard2.1`.** Because decision 3 has the
client compile *source*, Unity never loads the netstandard assembly — Unity's own
compiler is what has to accept these files, and it is **C# 9** (Unity 6 does not
support C# 10 or later). Three properties of the current source fail there:

- **File-scoped namespaces** (`namespace X;`) are C# 10 and appear in all 11
  files. Mechanical to fix, but it is every file, so it is decided once.
- **`ImplicitUsings=enable`**, which the sources rely on — e.g. `MapBounds.cs`
  uses `MathF` with no `using System;`. Unity has no implicit usings, so every
  file needs its usings written out.
- **`System.Text.Json.Serialization` attributes** on `InputData` and
  `SnapshotData`. Unity does not ship System.Text.Json.

The third looks like it forces a choice between moving those DTOs out of the
library and taking an STJ dependency through IL2CPP. It does not: **nothing
serializes these types.** ADR-9 deleted the hand-written message mirrors and made
the generated Protobuf types the server's only message classes, with legacy JSON
produced by a hand-written `Utf8JsonWriter` codec over *those*. `InputData` and
`SnapshotData` are only ever constructed and read directly. The attributes are
dead metadata from before ADR-9 and are simply deleted — no relocation, no
dependency, no behaviour change.

`netstandard2.1` itself needs no polyfill: `MathF.Min/Max/Abs/Sqrt` is available
there, and that set is exactly the determinism budget in rule 5.

**There are three identity spaces, and conflating any two of them is the main
hazard in this work.** An earlier draft of this ADR cited the wire's interned ids
as "prior art" for the simulation handle. That was wrong and is corrected here:
the wire handle is deliberately the *opposite* kind of identity.

| Identity | Lifetime | Scope | Lives in |
|---|---|---|---|
| `user_id` (string) | durable, across sessions and servers | global | `player_states`, join-token `sub`, reconnect/hold table |
| simulation handle (integer, new) | the entity's lifetime | one server process | `EntityState.Id`, ECS components |
| wire handle (`EntitySnapshot.handle`) | **one keyframe interval** | one connection | snapshot encoding only |

The wire handle is reset at every keyframe and allocated from 1 per connection —
that is precisely what bounds a client/server disagreement to a single keyframe
interval (ADR-9 follow-on, `wire.proto`). A simulation handle must be stable for
the entity's lifetime. Reusing one as the other yields an identifier whose meaning
silently changes every keyframe.

The mapping between `user_id` and simulation handle must therefore be an explicit,
named structure, not an implicit equality. Today `EntityState.Id` *is* the user id
(`GameServer.cs:443`, `Id = userId`), so this migration is not "narrow a field" —
it is "split one identity into two", and every existing use has to be classified
as one or the other. The reconnect/hold table stays keyed by `user_id`: a hold
exists precisely when the entity does not, so it cannot be keyed by a handle.

**Consequences and accepted costs.**

- **ADR-7's measurements do not carry over.** The 45.9 KB/s per client and
  ~82 MiB at 200 players figures were taken against `GameWorld`. Storage is
  being replaced underneath the tick loop; the benchmark must be re-run before
  any of those numbers is quoted again. The per-server player ceiling remains
  unknown for the reason ADR-7 gives, and this does not change that.
- **The id migration reaches beyond the simulation.** `EntityState.Id` is a
  `string` today in persistence (`player_states`), in the snapshot encoder and
  in the reconnect/hold bookkeeping keyed by user id. The handle is an
  *in-simulation* identity; the mapping to the durable string user id has to
  live somewhere explicit, not be assumed to be the same value.
- **Bit-exactness is currently achievable and is worth keeping.** The existing
  logic already uses only the permitted operations — no transcendental appears
  anywhere in `Shared.GameLogic`. Prediction plus reconciliation does not
  strictly require bit-exactness, since the server is authoritative and a
  divergence is corrected on the next snapshot; what it buys is that
  reconciliation fires on packet loss rather than continuously. Rule 5 exists to
  keep an asset that already exists.
- Arch's own multithreading is out of scope here. The tick loop's threading
  model is unchanged by this decision and is a separate one.

**Revisit if** Arch gains a supported, exercised Unity path with an AOT
statement, in which case sharing systems (not just functions) becomes worth
re-costing — or if the golden vectors prove impossible to run under the Unity
Test Runner in CI, which would remove the mechanism this ADR relies on and put
rule 4 back in question.

---

## ADR-11 — Arch under NativeAOT: hints are generated, CommandBuffer is not used

**Status:** accepted 2026-08-11, measured. Constrains ADR-10 decision 1.

**Context.** ADR-10 chose Arch as the server's entity storage before anyone had
established that Arch works in a NativeAOT binary. The server ships NativeAOT
(`GameServer.csproj`, `<PublishAot>true</PublishAot>`), and every other dependency
in that file carries a comment justifying why it is trim/AOT-clean. Arch's
documentation says nothing about AOT at all.

A throwaway spike (`_spike/ArchAotSpike`, branch `spike/gameserver/arch-nativeaot`)
published Arch `2.1.0-beta` under the real project's AOT settings across nine
configurations and ran each native binary against a plain dictionary baseline.

**What was measured.**

`dotnet publish` succeeds **cleanly in every configuration**. The binary then
throws on the first archetype creation:

```
NotSupportedException: 'Identity[]' is missing native code or metadata.
```

All three usage modes fail — direct query, chunk iteration, command buffer. The
publish emits no warning that predicts it. This is precisely the failure mode that
survives `dotnet test`, because tests run on CoreCLR with a JIT.

The cause is that `Arch.Core.Chunk`'s constructor allocates one backing array per
component type through `System.Array.CreateInstance(Type, int)` — runtime,
`Type`-driven array creation. Under NativeAOT the array type `T[]` for a
user-defined struct exists only if ILC saw it constructed statically somewhere.

Statically constructing one array per component type in a `[ModuleInitializer]`
fixes it. With that in place:

| Mode | Result |
|---|---|
| direct query | works; state checksum identical to the baseline |
| chunk iteration | works; identical |
| source generator (`Arch.System`) | works; identical |
| **`CommandBuffer`** | **still throws** `NullReferenceException` inside `Arch.Core.World.Has<T>` |

Two residual hazards, both confirmed by experiment rather than reasoning:

1. **A missing hint is invisible.** Omitting one component type from the list
   produces no build error and no startup error — the binary crashes on the first
   tick that creates an archetype containing it. The spike demonstrates this by
   deliberately omitting `Stunned`. A rare archetype means a production crash.
2. **`CommandBuffer` is unusable**, and it is the idiomatic way to make structural
   changes (spawn, despawn, add/remove component) while iterating.

**Decision.**

1. **Arch stays** (ADR-10 decision 1 is unchanged). Where it runs, it is
   behaviourally identical to the baseline — the checksums match exactly, so this
   is a packaging problem, not a correctness one.
2. **The AOT hint list is generated or guarded, never hand-maintained.** Either a
   source generator emits one static array construction per component type, or a
   test enumerates every component type and fails when one is unhinted. A
   hand-written list whose omissions surface only in production is not an
   acceptable steady state. This is the load-bearing part of this ADR: without it,
   adding a component is a silent production hazard forever.
3. **`CommandBuffer` is not used.** Structural changes are deferred to an explicit
   phase outside iteration. At a 10–15 Hz tick this costs nothing that matters, and
   it removes a dependency on a code path that is broken in the shipping
   configuration.
4. **The `publish` CI job must run the binary, not merely build it.** A clean
   publish demonstrably does not imply a working binary here. A smoke run of the
   published artifact is what would have caught this, and is what will catch the
   next instance.

**Consequences.**

- Adding a component type is no longer a purely local act; it must reach whatever
  mechanism decision 2 settles on. That mechanism should fail loudly at build or
  test time, so the cost is paid once rather than per component.
- Arch remains at `2.1.0-beta`. This spike found one library bug that survives the
  documented workaround; treat further AOT-related breakage as likely rather than
  surprising, and re-run the spike on any Arch upgrade.
- The spike is throwaway and is not merged into the solution. It is retained on its
  branch as the reproduction for anyone revisiting this.

**Revisit if** Arch publishes an AOT statement or fixes `CommandBuffer`, or if the
hint mechanism turns out to be unable to see component types defined outside the
server assembly — which would be a stronger argument against Arch than anything
found here.

> **Amended by [ADR-12](#adr-12--the-server-goes-to-real-ecs-staged-under-the-constraints-adr-10-and-adr-11-set)
> (2026-08-14).** The server is moving to real systems over components, which is
> exactly the direction that makes this ADR's two failure modes more likely. Nothing
> here is relaxed: `CommandBuffer` stays out, and decision 2's guard becomes a
> per-commit obligation — a new component type gets its hint line in the same commit
> that introduces it. ADR-12 additionally rules out query shapes the reflection guard
> cannot enumerate, `Arch.System`'s source generator among them.

> **Amended 2026-08-19 — a third Arch hazard: the read path is not a read**
> (issue #176, `fix/gameserver/ecs-concurrent-read`).
>
> `EcsWorld` had always assumed that `ReaderWriterLockSlim` was sufficient: writers
> exclusive, readers shared, Arch untouched during a read. That assumption is wrong,
> and the counter-evidence is measured against Arch `2.1.0-beta`, not argued:
>
> | probe (8 threads, 200 attempts each) | result |
> |---|---|
> | iterate one shared `Query` whose archetype memo is **stale**, **no writer running** | **20/200 faulted**, `NullReferenceException at Arch.Core.QueryArchetypeEnumerator.MoveNext()` |
> | iterate the same `Query` with the memo **already up to date** | **0/200** |
> | 8 threads calling `World.Query()` with 8 **distinct** descriptions on a cold cache | **61/400 faulted**; in one case the world's query-cache `Dictionary` ended up holding **9** entries after 8 inserts |
>
> Two mutations hide behind Arch's read API:
>
> 1. `Arch.Core.World.Query(in QueryDescription)` memoises into a plain
>    `Dictionary<QueryDescription, Query>` and **inserts on a miss**. A `Dictionary`
>    torn by concurrent inserts does not throw at the tear — that is the path from a
>    managed `NullReferenceException` to the `AccessViolationException` that killed
>    the test host in an unrelated later test.
> 2. The returned `Query` rebuilds its own matching-archetype list **lazily**, the
>    first time it is used after the archetype *set* changed. (Adding or removing
>    entities of an archetype that already exists does **not** invalidate it —
>    measured. Creating a new archetype does.) The rebuild clears and refills a list
>    other readers are enumerating.
>
> So the exposure window is not "while writers run"; it is the moments the archetype
> set grows — world start-up and each first-of-a-kind spawn, which is exactly when
> players are joining.
>
> **Decision 5. A read path may only iterate a `Query` the world resolved in advance,
> and every write scope refreshes those queries on its way out.** `EcsWorld` owns its
> read-path queries (`_readQueries`), resolves them in its constructor, and refreshes
> them in `ExitWriteScope()` — the write lock is the only moment at which a rebuild can
> happen with no other reader watching. `_arch.Query(...)` may still be called freely
> from code that holds the **write** lock. `EcsWorld.CountWith<TTag>` takes the write
> lock for this reason: the tag set is open, so its query cannot be pre-resolved.
>
> A mutex over the read path would also have been correct and was rejected on cost,
> not taste: the AOI gather is 77-83% of a 200-viewer tick, and serialising it would
> have made `ReadAllParallel` pointless. Because iteration of an up-to-date query is a
> genuine pure read (row 2 of the table), pre-refreshing keeps the parallel gather.
>
> **Re-run this on any Arch upgrade**, alongside the AOT spike. The committed reproducer
> is `GameServer.Tests/World/EcsWorldConcurrencyStress.cs`, gated behind `ECS_STRESS=1`;
> it exercises `EcsWorld`, and before decision 5 it faulted in every run (10-15/2000
> rounds mixed readers+writers, 19-38/2000 parallel gather). The three raw-Arch probes in
> the table above are **not** committed — they assert the absence of a defect Arch still
> has, so they would be a permanently red test; the table is the record, and the probes
> are a few dozen lines to rebuild from it against a bare `Arch.Core.World`.

---

## ADR-12 — The server goes to real ECS, staged, under the constraints ADR-10 and ADR-11 set

**Status:** accepted 2026-08-14. Supersedes nothing; **narrows** ADR-10 decision 1 and
is governed by ADR-11.

**Context.** ADR-10 put Arch under the server as *storage* and stopped there: the layer
above it addressed the world as whole `EntityState` values, so `EcsWorld.Update(get, set)`
composed seven components into a struct on every read and wrote all seven back on every
write. No systems existed; `TickLoop.TickOnce` called a handler that addressed entities by
`string`. That is an ECS used as a dictionary with extra steps.

An analysis was commissioned on whether to finish the job. It recommended **not** to, on
three grounds, each of which is correct and none of which has gone away:

1. **NativeAOT is a landmine, not a gradient** (ADR-11). `World/ArchAotHints.cs` needs one
   `new T[1]` per component type; a missing line compiles clean, passes CI — which runs
   JIT'd and structurally cannot see the problem — and throws `NotSupportedException` on
   the first tick that creates that archetype in production. Real ECS multiplies
   archetypes, and the idiomatic tool for the structural churn systems want is
   `CommandBuffer`, which ADR-11 measured as still throwing with hints in place.
2. **It targets the wrong 20%.** `BENCHMARK.md` puts the serialization:AOI ratio at ~5:1
   and still lists "move serialization off the tick" as outstanding. The AOI hot loop is
   *already* component-native — `EcsWorld.GetEntitiesInRange` iterates
   `GetChunkIterator()` and tests `chunk.GetSpan<Position>()[i]`. Rewriting it would be
   rewriting the part that is already ECS.
3. **`Shared.GameLogic` cannot follow.** ADR-10 forbids Arch types in it, and the Unity
   client consumes it as pinned source (`sgl-v0.1.6`). Changing `in EntityState` /
   `in Vec2` signatures forces a lockstep client release for zero server throughput, and
   the golden vectors stay bit-exact only while those signatures hold.

The decision to proceed anyway was taken by the project owner with that analysis in hand.
This ADR records it, and records the constraints that make it survivable, so that a future
reader does not find ADR-10 and ADR-11 arguing against the code they are reading and
conclude the code is a mistake.

**Decision.**

1. **The server moves to real systems over components, in stages, one PR per stage**, each
   independently revertible and green: (1) the input path, (2) enemy AI, (3) the
   snapshot/AOI walk. Not one commit, and not a rewrite.
2. **`CommandBuffer` remains banned** — ADR-11 decision 3 is unchanged and is now
   load-bearing rather than incidental. Every structural operation a system needs goes
   through the existing deferred queue drained by `EcsWorld.ApplyStructuralChanges()` at
   one explicit point in `TickLoop.TickOnce`. One structural phase per tick; no hidden
   mid-iteration mutation. The queue's operation kinds are to be enumerated in the module
   `CHANGELOG` as they are added, because "which structural ops exist" is exactly the
   question a reader debugging an ordering bug will ask.
3. **Every new component type gets its AOT hint line in the same commit that introduces
   it**, and `ArchAotHintTests` — which reflects over every component struct in the
   assembly — must still pass. This is ADR-11 decision 2 restated as a per-commit
   obligation because the migration is what makes it likely to be forgotten.
4. **Generic query shapes that the reflection guard cannot see are not permitted.** In
   particular, `Arch.System`'s source generator produces query types the existing test
   does not enumerate; adopting it would create unhinted surface. Either the guard is
   extended to cover the generated shapes first, or the generator is not used.
5. **`Shared.GameLogic` stays engine-free and ECS-free.** ADR-10's boundary is unchanged.
   Systems read components and convert at the call boundary when invoking shared
   arithmetic; `in EntityState` / `in Vec2` signatures are frozen for the duration.
   `MovementSystem.Integrate`'s FMA-denying local split is not to be touched. Golden
   vectors stay bit-exact.
6. **No stage may change the wire.** Snapshot output stays byte-identical. Where the old
   code had an observable accident, the accident is preserved and pinned by a test named
   after what it is, rather than quietly corrected under cover of a refactor.
7. **Speed is not claimed without measurement.** Stage 3 in particular is structural
   clarity, not throughput: its inner loop is already chunk-iterating and compose-free.

**Consequences.**

- The archetype count is now a thing to watch. Today the server has two archetypes
  (with and without `PlayerTag`) and eight component types. If a design needs more
  archetypes than the hint list can practically track, that is a stop-and-report
  condition, not something to ship.
- CI's value against this class of bug is limited by construction — it runs JIT'd. The
  `publish`-and-run smoke job from ADR-11 decision 4 is the only automated thing that can
  catch a missing hint, which raises its priority.
- The analysis's second point stands and is not answered by this work: the tick's largest
  term is still serialization, and no stage here touches it. Moving serialization off the
  tick remains the highest-value outstanding item and is tracked separately.

**Revisit if** a stage lands and measurement shows no benefit at its own level (in which
case stop and keep what has landed — each stage is revertible precisely so that this is
cheap), or if Arch fixes `CommandBuffer` (which would relax decision 2 but not decision 3),
or if the archetype count outgrows the hint mechanism.

**Stage log.**

| Stage | Landed | Component types added | Structural op kinds | Measured at its own level |
|---|---|---|---|---|
| 1 — input path | PR #79 | none | add, remove (unchanged) | 6 762 858 → 192 984 B/tick at 200 players (35×) |
| 2 — enemy AI | PR #81 | `EnemyAi` (hinted same commit) | add, remove (unchanged) | 367 → 172 B/tick (−53%), but only −0.36% of a 50-player tick |
| 3 — snapshot/AOI | PR #83 | none | add, remove (unchanged) | 21 692 → 21 628 B/tick at 50 players (−0.3%); noise at 200. **No throughput win, as predicted.** |
| 4 — serialization off the tick | PR #86 | none | add, remove (unchanged) | tick-thread alloc 192 935 → 32 B/tick at 200 players. Work moved, not removed; wall-clock unmeasurable here |
| 5 — query-driven systems | PR #87 | `EnemySpawnState` (hinted same commit) | add, remove (unchanged) | **nothing: 108 B/tick both sides.** Commissioned as architecture after the performance premise was disproved |

Two things stage 2 settled that this ADR could only predict:

- **Spawn and despawn did not need a new structural op kind.** The prediction was that
  entity creation and destruction inside systems would force the deferred queue to grow;
  it did not. `EnemyAi` is applied at creation, so it rides on the existing *add* as a
  tag payload rather than as an add-component operation. Decision 2 holds unmodified and
  `CommandBuffer` is still not needed for anything.
- **The hint guard fires in practice, not just in principle.** Deleting the single
  `new EnemyAi[1],` line builds clean and fails `ArchAotHintTests` naming the type. That
  is the second time this has been demonstrated on real code (the first was `Locomotion`
  under ADR-11), and it is the evidence decision 3 rests on.

Stage 2 also produced the first instance of the rule in decision 7 biting: it measures a
53% cut of the phase it targets and **0.36% of the tick**, because serialization dominates
by two orders of magnitude. That is recorded rather than dressed up, and it strengthens
rather than weakens the case that the outstanding item is moving serialization off the
tick.

**Stage 3 closed the migration, and confirmed the analysis was right about it.** The AOI
inner loop was already chunk-iterating and compose-free, and stage 1 had already removed
its per-client allocation, so there was nothing left to win and nothing was won: −0.3% at
50 players, noise at 200. Decision 7 was written for exactly this and the result is
recorded as it came out.

What stage 3 did produce is the precondition for the work that actually matters.
Serialization still runs inside the tick, and it could not be lifted out while encoding
was interleaved with locked per-viewer world reads — there was no moment at which a
viewer's snapshot input existed independently of the world. There is now: the broadcast
gathers every viewer under one read lock, then encodes outside it, so the encode phase
holds no world reference and no lock. **A stage 4 that moves serialization off the tick is
therefore reachable, and is the only remaining item with a measured case behind it**
(`BENCHMARK.md` §9, and the ~5:1 serialization:AOI ratio the original analysis cited).

Net across the first three stages: the input path was worth doing (35× less allocation per
tick), the AI and snapshot stages were worth doing for structure and not for speed, and
the thing the analysis said was the real 80% was left for stage 4.

**Stage 4 did it, and in doing so found the premise was wrong.** Encoding and
serialization now happen on each connection's own write task; tick-thread allocation at
200 players fell from 192 935 to 32 B/tick. But splitting the old phase B by hand first
showed the ratio the analysis cited does not reproduce: at 200 players the AOI gather is
~874–1177 µs/tick, `SnapshotDeltaState.Encode` is ~998–1272 µs/tick, and protobuf
`ToByteArray` is **~79–144 µs/tick — 4–6% of the tick, not 80%**.

> **⚠️ That attribution is UNVERIFIED, and it is a stronger claim than Part V's
> microseconds (#162).** The harness that produced this split was never committed, so its
> clock cannot be read back — and this box's `CLOCK_REALTIME` runs 10-17% fast with
> unstable skew (#153).
>
> Part V survives the same doubt because it supports a **ratio**: both arms share whatever
> clock the harness used, so a proportional skew cancels. This is an **attribution** — a µs
> numerator over a tick-duration denominator — and if those came from different timelines
> the percentage moves and the conclusion moves with it. A claim of the form *"X is not the
> bottleneck, Y is"* is exactly the shape a skewed denominator can invert, and this one is
> load-bearing: it is the stated reason stage 4 stopped optimizing serialization.
>
> Read the numbers as **order-of-magnitude only**. Kept rather than deleted, because
> deleting destroys the record of a measurement that was taken. What replaces them:
> re-run the split with `GameServer.Tests/Bench/TickBreakdownBench.cs`, which **is**
> committed and states its clock — `Stopwatch.GetTimestamp` throughout, reading no
> wall clock — gated behind `BENCH_TICK=1`. Do not re-run it on a host sharing load with
> a generator; that is the condition that made these figures unverifiable in the first
> place.

That reframes what is left. The two dominant terms are:

1. **The brute-force AOI scan**, O(viewers × entities), which the extension-seam table has
   always listed as "spatial grid / quadtree" for production. At 200 players it is 40 000
   distance tests per tick.
2. **Delta/message building inside `Encode`**, which allocates 134 699 B/tick at 200
   players, almost entirely `EntitySnapshot` objects. That is a **pooling** problem, not a
   threading one.

Neither is an ECS problem, which is the honest place for this migration to stop on
performance grounds. Further work on tick cost should be argued on its own terms rather
than as a continuation of this ADR.

**Stage 5 was then commissioned anyway, deliberately and with that measurement in hand**,
as an architectural requirement rather than a performance one — the user's position being
that the shape should be right before gameplay is written against it. It measures exactly
nothing (108 B/tick on both sides; steady-state population is 4–6 enemies, so a chunk loop
cannot show anything) and the record should say so plainly rather than dress it up. What it
changed:

- The core stopped naming the gameplay: `CountWith<TTag>` / `QueryWith<TTag>` replaced an
  `EnemyCount` property and an enemy-named query on `EcsWorld` and `WorldWriter`.
- Systems that are per-entity-linear iterate chunks; the two that are not — spawn, which
  creates, and reap, which decides per entity and then performs a structural change — keep
  handle access with the reason stated at each.
- Ordering became declared rather than call-ordered, via a `SystemSchedule` that rejects
  ambiguous orders at construction.
- **The rule this ADR states was already broken behind the seam on day one**, and is now
  enforced. `EnemySpawnSystem` kept its wave accumulator and id counter in private fields;
  they are a component now, and `SimulationStateArchitectureTests` fails the build on any
  mutable instance field in a phase or system. It was verified to fire by reintroducing the
  original field. An honour-system rule in an ADR is worth very little; this is the third
  guard in the module to be demonstrated rather than assumed.

**On parallelism, which the release gate now requires.** Stage 4 already put encode and
serialize on per-connection threads — that is real server multithreading, and the tick
thread's share of a snapshot is now a gather plus a flag. Parallel *simulation* is a
different question, and stage 5's `ComponentAccess` is the part that makes it expressible:
two systems may run concurrently exactly when neither writes what the other reads or
writes. Two preconditions are recorded and are **not** met today, both verified in the
code: `EcsWorld._structural` is an unsynchronised `List<StructuralOp>` safe only because
one thread mutates it under the write lock, and the iteration-depth guard that decides
immediate-versus-deferred structural changes is `[ThreadStatic]`, so it would become a
per-worker fact rather than a property of the world. Neither may be left to be discovered
by the change that first spawns a worker.

> **Both preconditions were fixed on 2026-08-17, ahead of any worker — as this paragraph
> asked.** The paragraph above is left as written; what changed is below.
>
> - **The structural queue is per worker slot** and drains in slot order. Locking a single
>   shared list would have fixed the data race and left the real hazard: ops are replayed
>   through `Arch.Create`, so queue order sets creation order, which sets chunk layout,
>   iteration order, and the order floats accumulate. A shared queue makes that arrival
>   order — the golden vectors would break intermittently rather than never.
> - **Deferral is now a world-level flag**, `_parallelRegion`, set for the span of a
>   parallel region. `[ThreadStatic] _iterationDepth` is kept for the same-thread
>   re-entrancy it always caught; it is simply no longer the whole rule. Inside a region
>   every worker defers, whether or not that particular worker is mid-query.
> - **`EcsWorld.UpdateComponentsParallel(workerCount, body)`** runs a body on N real
>   threads so both fixes are exercised rather than asserted, and
>   `GameServer.Tests/World/ParallelRegionDeterminismTests.cs` pins the result: identical
>   world across 25 runs, across worker counts, with replay in slot order and not in
>   completion order. The suite was verified to fire by reintroducing the shared queue —
>   exactly the two order-sensitive tests fail and the other eight still pass.
>
>   **Correction, 2026-08-19: the count is wrong — it should be three fail / seven pass.**
>   `WorkerCountDoesNotChangeTheResultingWorld` compares a 1-worker digest (which spawns in
>   slot order) against a 4-worker one, and cannot survive a shared arrival-order queue
>   either, because `SpawnPerWorker` sleeps `(4 - slot) * 12` ms before spawning and so
>   arrives in reverse slot order. This is an inspection result, not a re-run of the
>   experiment; either the original miscounted or the reintroduction was narrower than "the
>   shared queue". Also worth recording:
>   `ASpawnInsideAParallelRegionIsNotVisibleUntilTheRegionEnds` is **mislabelled** — its
>   comment says deferral "has to hold for every worker", but it runs `workerCount: 1`,
>   which by `ASingleWorkerRegionStartsNoThread`'s own contract starts no thread at all. It
>   tests the world-level flag on the calling thread only; multi-worker deferral is covered
>   indirectly by the three order-sensitive tests and nowhere directly.
>
> **The schedule still runs serially, and that is now a workload decision rather than a
> safety one.** Of the three systems in it, two declare `Structural` and are excluded from
> concurrency by `IsDisjointFrom`'s first line; the third has nothing to pair with. Every
> pair conflicts, so a parallel step would serialise them anyway and pay for the threads —
> and decision 7 above forbids claiming speed without measurement. The condition to revisit
> is two or more non-structural systems with disjoint component sets, which arrives with
> gameplay content, not before it.
>
> **Measured 2026-08-19, so the paragraph above is no longer an argument.**
> `GameServer.Tests/World/ParallelPrimitiveBenchmark.cs` is committed and re-runnable
> (`BENCH_PARALLEL=1 dotnet test -c Release --filter ParallelPrimitiveBenchmark`), skipped
> by default, `Stopwatch` only — never a wall clock, per #153. Arms are interleaved
> round-robin inside one run so a load spike hits all of them; run-to-run drift on the
> parallel medians is ±25%, so read the ratios, not the digits.
>
> | measurement | result |
> |---|---|
> | cost of one **additional** worker, empty body | **165–225 µs**, p99 3–7× the median |
> | `workerCount: 1` | indistinguishable from a serial scope — starts no thread |
> | peak speedup, realistic per-entity body | **1.28×**, at 100 000 entities, at `w=2` |
> | `w=8` at 100 000 entities | **slower than serial** |
> | break-even vs serial | **≈70 000 entities** |
> | live workload | `EnemyAiTuning.MaxEnemies` = **30** — ~2 000× below break-even |
> | **the three-system schedule, parallelised, at 30 entities** | **two orders of magnitude slower**, for zero overlap — see the note on precision below |
>
> Two results overturn assumptions worth naming, because both point future work away from
> where it would naturally go:
>
> - **The read/write lock is not the constraint. It is not in the picture at all.**
>   `UpdateComponentsParallel` takes the write lock **once, on the calling thread, before
>   the first `new Thread`**; workers call `*Locked` internals and never touch `_rwLock`
>   (one that tried would deadlock behind its own owner). Whole-region lock cost is
>   **0.04 µs**. The corroboration is that the slowest and fastest worker bodies differ by
>   only 1.05–1.4× — once running, workers proceed at the same rate, which is the signature
>   of no serialisation. **The ceiling is thread lifecycle**, and it is a deliberate
>   choice: dedicated threads rather than pool threads, because a pool thread carries
>   `_workerSlot` away after the region and the pool is shared with the connection
>   handlers, which would couple simulation latency to network load. If a workload ever
>   justifies this, the thing to build is a **persistent worker pool parked on a barrier** —
>   not anything to do with the lock.
> - **Slot-ordered replay costs less than a shared queue, not more.** Determinism here is
>   free. Queue-and-replay is ~1.5× an immediate `Arch.Create` (0.35 vs 0.23 µs/op at
>   10 000 ops) and an empty region on an 8-slot world times identically to a 1-slot one
>   (0.05 µs), so walking slots costs nothing observable. The saving is on the enqueue
>   side: `_structuralSlots[_workerSlot].Add` is an unsynchronised add to a thread-private
>   list, where a shared queue would need a lock or `Interlocked` per op.
>
> **On the precision of that multiplier, because it is not stable.** The serial arm is
> 1-11 µs — small enough that the ratio is dominated by how clean it is, and this box is
> shared with a load generator (ADR-7). Measured values for the same comparison have
> ranged from **13× to 824×** across implementations and runs: 782-824× against the
> original per-region-thread version, ~118× against the parked pool, and 13.6× on a run
> whose serial arm was itself inflated to 10.97 µs by load (its own min was 0.86 µs).
> Two effects account for the spread and both were found the hard way: the **first
> configuration in a process runs on tier-0 JIT** and reads ~10× off, and **a spinning
> parked worker inflates whatever is measured next by ~6×**.
>
> Quote this as **"one to two orders of magnitude slower, for zero overlap"**. The
> direction is not in doubt across any run; the digits are. Anyone proposing to
> parallelise the schedule should be asked which of two things changed: the workload
> crossed the break-even entity count, or the per-region thread creation was replaced.

> **Per-region thread creation was replaced on 2026-08-19. The verdict on the schedule did
> not change; the phase that was worth parallelising turned out to be a different one.**
>
> The previous entry named the fix — "a persistent worker pool parked on a barrier" — and
> it was built, with one correction to that sentence: **not a barrier.** A `Barrier`
> rendezvous measured 150 µs at 4 workers and 339 µs at 8, against 48 µs and 104 µs for a
> semaphore-style one. `EcsWorld.SimWorkerPool` uses a per-worker generation counter on its
> own cache line, a `ManualResetEventSlim` per worker for the parked case, and an
> interlocked countdown for the join. The two properties the previous shape was chosen for
> are preserved and are the reason the .NET thread pool is still not used: threads are
> dedicated and owned by the world, and each sets `_workerSlot` **once at start and never
> again**, so slot identity is now more stable than it was, not less. Threads start lazily
> on the first region that needs them, so `workerCount: 1` still starts nothing.
>
> | measurement | before (thread per region) | after (parked pool) |
> |---|---|---|
> | cost of one **additional** worker, empty body | 165–225 µs | **13–18 µs** (w≥4, workers parked) |
> | empty region, w = 2 / 4 / 8, workers parked | 178 / 474 / 1094 µs | **32-35 / 52-54 / 94-95 µs** |
> | break-even vs serial, component work at w=4 | ≈70 000 entities | **≈8 000 entities** |
> | the three-system schedule at 30 entities | two orders of magnitude | **still one to two orders of magnitude** |
> 
> The last row is deliberately not given in digits. Its serial arm is 1-11 µs, so the
> ratio moves with load and JIT tier while the direction never does — see the precision
> note above. Measured instances: 782-824× (per-region threads), ~118× (parked pool),
> 13.6× (parked pool, serial arm inflated to 10.97 µs by a busy box; its own min 0.86 µs).
>
> **So the schedule stays serial, and the question to ask has changed.** Thread creation is
> gone and break-even fell by roughly 9×; the live workload is 30 entities, still 250×
> below the new threshold, and three parallel regions over it still cost 188 µs against
> 1.6 µs serial. The condition to revisit is unchanged and is now the *only* one: two or
> more non-structural systems with disjoint component sets (`ComponentAccess.IsDisjointFrom`)
> over a workload past ~8 000 entities.
>
> **What the pool was actually built for is the AOI gather, and that is a read region, not
> a write one.** At 200 viewers the gather is 77–83% of `TickOnce` and the entire schedule
> is 0.5–1.9 µs; the phase with work in it was never the schedule.
> `EcsWorld.ReadAllParallel` splits the gather over the same threads and **deliberately
> carries none of the determinism machinery above**: `WorldReader` exposes only pure reads,
> so a read region has no structural ops whose replay order could matter, and each viewer
> writes a buffer its own connection owns. That claim is tested, not asserted —
> `PooledGatherEquivalenceTests` compares the pooled gather against the serial one
> element-for-element at 2, 4 and 8 workers.
>
> It is **opt-in and off by default** (`--gather-workers`, default 1), and gated at 500
> viewers, because the measurement is conditional and two measurements disagree in the
> middle of the range: a loss at 50 viewers (0.51–1.05×), **disputed at 200** (2.06–2.08×
> measured on the phase across three runs within 1% of each other, 0.96–1.27× measured
> through the whole tick), a gain at 500 on both (1.8–2.4× phase-level, 2.0–2.7× through
> the tick). Shipping it on by default would be claiming the phase-level number for the
> tick, which decision 7 forbids. The disagreement is recorded rather than resolved; it
> needs a host that is not also running the load generator (ADR-7).
>
> One measurement trap is worth carrying forward, because it produced a 6× phantom: a pool
> whose workers **spin** between dispatches inflates whatever is measured next to it. With
> a 25 µs worker-side spin, a serial pass over 30 entities read 12.5 µs; with the spin off,
> 1.9 µs. `SimWorkerPool` therefore parks its workers immediately and lets only the region
> owner spin — which also matches production, where regions are 66 ms apart and every
> worker is blocked in the kernel when the next one arrives.

One correctness result is worth separating from the performance story: moving encoding to
the moment of writing **fixed a pre-existing data-loss bug**. The old order encoded on the
tick — advancing the delta encoder's `_lastSent` — and only then handed the envelope to a
bounded channel that drops the oldest under load, so a dropped frame's updates were
recorded as sent and never retransmitted until the next keyframe. Lazy encoding makes a
frame that is never sent also never encoded.


---

## ADR-13 — Simulation runs at three configurable rates on one integer tick timeline; replication does not follow it

**Status:** accepted 2026-08-15. Extends ADR-12 (the ECS schedule it adds a rate dimension
to). Depends on #93 being fixed in the same change, for the reason in *Consequences*.

**Context.** The server ran one fixed 15Hz loop. Everything that needed to happen more often
than every 66ms — input, movement, hit detection — could not, and everything that would have
been fine at 200ms paid the 66ms rate anyway. The obvious move, raising the global tick to
60Hz, was rejected before it was tried: it quadruples the cost of every system whether or not
it benefits, and it quadruples snapshot bandwidth, which the measured 45.9 KB/s per client at
200 players (BENCHMARK.md) cannot absorb inside ADR-7's `< 50 KB/s` mobile budget.

**Decisions.**

1. **Three groups, named for responsibility, not frequency.** `Critical`, `World`,
   `Background`. The Hz behind each is configuration — `SIM_CRITICAL_HZ`, `SIM_WORLD_HZ`,
   `SIM_BACKGROUND_HZ`, defaulting to 60/15/5 — so a group named `Hz60` would be a lie the
   first time an operator tuned it. A system declares its group and nothing else about
   timing; `GAMESERVER_TICK_RATE` still works and means "every group at that one rate".

2. **One canonical base tick, derived rather than configured.** The base rate is the critical
   rate, and every other group must divide it exactly; `RunsOn` is `(tick - 1) % every == 0`.
   A configuration whose rates have no integer timeline — 60/25/5, whose true common base is
   300Hz — is **rejected at startup**, not accommodated. Accommodating it would silently run
   the server five times faster than anyone asked for.

3. **Integer scheduling, not float accumulators.** Accumulating wall-clock deltas and firing
   on a threshold drifts, makes "which tick did this run on" unanswerable, and makes a replay
   of the same inputs produce a different schedule. The tick number has to be an identity
   because input acknowledgement, cooldowns, reconciliation and replay are all expressed in
   it.

4. **Each group integrates with its own dt.** A system in the world group receives `1/15`,
   not `1/60`, because it runs 15 times a second. Handing it the base timestep while running
   it every fourth tick is the defining bug of a multi-rate scheduler and it is silent: every
   speed and duration in that group would be wrong by the rate ratio, with nothing to
   observe but "the game feels off".

5. **Durations counted in ticks are derived from the rate that advances them.** The attack
   cooldown is `ceil(500ms x rate)` base ticks and is compared against the base tick, so it
   is derived from the *critical* rate. A 500ms cooldown stays 500ms at 15, 30 and 60Hz.

6. **Group order is fixed Critical -> World -> Background, and is not configurable.** It
   encodes write ownership: on a tick where several groups are due, the faster group's writes
   land before the slower group reads them, so a slow group can never overwrite newer state
   with a value it computed from an older read. This is the cross-rate hazard the whole
   design has to answer, and the answer is an ordering rule rather than per-component
   arbitration.

7. **Replication is gated to the world rate, not the base rate.** Simulating at 60Hz does not
   mean sending at 60Hz. Sending every base tick would quadruple downstream bandwidth to
   deliver state the client interpolates across anyway, and would silently redefine the
   keyframe interval, which counts *snapshots*: 30 snapshots is 2 seconds at 15Hz and half a
   second at 60Hz. Simulation rate and replication rate stay separate concepts.

8. **Overload drops the backlog; it never chases it.** Past 8 base ticks of lag the loop
   resynchronises to now and counts what it discarded
   (`gameserver_tick_backlog_dropped_total`). A catch-up loop is worse than useless here:
   each catch-up tick costs more than the budget it reclaims, so a server that falls behind
   falls further behind. Simulation time then runs behind wall time under sustained overload,
   which is a bounded and measurable failure rather than a spiral.

9. **The background group ships empty, deliberately.** No system in the current simulation
   tolerates a 200ms scheduling delay without a visible behaviour change — enemy reaping
   looks like cleanup but is what stops a dead enemy from being observable in the snapshot
   built later in the same tick. Inventing a tenant so the group looks used would be shipping
   a regression to satisfy a diagram. The infrastructure is built, tested and documented with
   the rule for what may enter it.

**Consequences.**

- **The base tick advances four times faster in wall-clock time at the default.** The tick
  number on the wire is unchanged in format and meaning — it is still the authoritative
  simulation tick — but its *rate* is now a deployment-time property. That is exactly the
  defect #93 describes, and it is why the tick rate goes on the wire in the same change: a
  client that assumes 15 while the server runs 60 predicts wrongly, gets corrected by every
  snapshot, and the player sees rubber-banding rather than a misconfiguration.
- **A single-rate configuration is byte-for-byte the old server.** With one rate there is one
  timeline, the world group runs every base tick, snapshots ship every tick, and the held-input
  window collapses to a single tick — so movement is one step per packet, as before. The
  snapshot byte-identity digests and the enemy characterization tests pass unchanged, which is
  the evidence for this claim rather than the assertion of it.
- **Movement became continuous, and that is a real behavioural change at multi-rate.** The
  server now integrates the newest input once per critical tick and holds it for one world
  interval, instead of once per received packet. Without it a client sending at 15Hz against a
  60Hz server would move at quarter speed — speed would be a function of the client's send
  rate, which `MovementSystem` already documents as forbidden. A client that goes quiet coasts
  for at most one world interval (66ms at the default); an explicit deadzone input stops it
  immediately.
- **Per-server capacity is not claimed to improve.** The point of multi-rate is high frequency
  where it is needed and low frequency where it is not, not throughput. No capacity claim is
  made here, and the tick ceiling remains unmeasurable on the current hardware (ADR-7).


---

## ADR-14 — Agones owns the pod, Redis owns the lookup; the C# server's SDK is a stub and must be written over the HTTP sidecar

**Status:** accepted 2026-08-17. **Superseded in part — stages 1-4 have since shipped and are proven; see ADR-16.** The line below said "not yet implemented, nothing in this ADR has shipped"; that was true when written and stopped being true the same day, which is exactly the staleness this document keeps warning about. `HttpAgonesSdk` exists and reports Ready/Health/Allocate/Shutdown, the address is read from the sidecar, and a real client has joined an Agones-managed server. **Stage 5 has since shipped too** (2026-09-12 audit): dev and staging gateways run `ALLOCATOR=agones`, a pod reaches `Allocated`, and `flow.smoke` joins a real client to it end to end -- which is this stage's own definition. **Stages 6-8 remain open**, and stage 6 (dungeon instancing) is one of the two items `CORE-COMPLETION.md` names as the gate before gameplay content.
Extends ADR-2 (whose allocation branch this is the missing half of) and is constrained by
ADR-1 (one writer per datum) and ADR-7 (the unknown player ceiling).

**Context.** The gateway's Agones integration is real and tested. `AgonesAllocator` POSTs to
`/apis/allocation.agones.dev/v1/namespaces/%s/gameserverallocations` through a Kubernetes REST
client (`gateway/registry/agones_allocator.go`), with unit tests and an end-to-end
`enter_world_alloc_test.go`; it is off by default (`--allocator none`) and opted into with
`ALLOCATOR=agones`. ADR-2 already records what that allocator does when a map is full — the
registry allocates a second instance and registers it under the same `map_id`
(`gateway/registry/registry.go`, the `s.allocator != nil` branch; ADR-2 cites lines 77-91,
which have since moved to ~237-249).

The game server's half does not exist. `GameServer/Agones/AgonesSdk.cs` is 58 lines and
contains an `IAgonesSdk` interface (`ReadyAsync`/`ShutdownAsync`/`AllocateAsync`/`HealthAsync`),
a `NoopAgonesSdk` that returns `Task.CompletedTask` from all four, and an `AgonesHealthLoop`
that dutifully pings the no-op. `grep -rn ": IAgonesSdk"` returns exactly one implementation
across the whole solution, and it is the no-op. There is no HTTP client and no reference to the
sidecar port anywhere in the module. `Program.cs` is honest about it and says so at startup:

> `--agones/AGONES_ENABLED is set but has NO effect: the C# server still uses the no-op Agones
> SDK (no Ready/Health/Shutdown is reported to the sidecar). Do not rely on Agones health checks
> for this server yet.`

That warning is the fact this ADR formalises. `--agones` parses (`Program.cs:65`), logs, and
changes nothing.

Four gaps follow from it, and they are the whole case for doing the work:

1. **A map with no server means the client cannot enter.** `FindServer` returns
   `ErrNoServerAvailable` and `MsgEnterWorld` fails. Someone has to start a process by hand.
2. **A full map means rejection.** ADR-2's MVP policy is one live server per `map_id` and a
   full map refuses joins. The allocation branch that would produce a second one is written and
   tested — but with no game server able to report Ready, allocating produces a pod that never
   becomes allocatable. The branch is a no-op in practice.
3. **A crashed server is removed but not replaced.** `RegistrationService` re-arms a 15s Redis
   TTL every 5s, so a dead server leaves the registry within seconds — that half works. Nothing
   then brings a new one up.
4. **Dungeon-per-party instancing cannot exist at all.** `--mode=dungeon` currently changes one
   thing: the disconnect hold window, 60s instead of 30s (`Program.cs:358`). There is no
   allocate-per-party, no instance lifecycle, no shutdown. Instanced dungeons are a headline
   feature of the design and they are blocked on this, not on gameplay code.

Two more facts belong in the record before any decision is read.

**The manifests would currently kill the server.** `deploy/agones/` holds nine manifests (map
and dungeon fleets, autoscaler, allocation, dev and prod variants). `fleet-map-dotnet-dev.yaml`
sets `health: initialDelaySeconds: 10, periodSeconds: 5, failureThreshold: 3` and does **not**
set `disabled: true` — no manifest in the directory sets it. Deploying that file today gives a
pod that never pings, fails three checks, and is killed and restarted forever.

**The cluster is running the deleted server.** `kubectl get fleets -n rpg-realtime` shows
`map-servers-dev` and `dungeon-servers-dev`, both Ready, both 13 days old, both ALLOCATED 0, on
image `rpg-mmo/gameserver:dev` — the **Go** game server, deleted from the repo in `670a803
feat(migration): remove Go gameserver, C# .NET 10 is primary`. The cluster context is
`docker-desktop`, not a VPS.

**Decision.**

1. **Implement `IAgonesSdk` against the Agones HTTP sidecar on `localhost:9358`, not against
   the official Agones C# SDK.** That SDK is gRPC and would pull `Grpc.Net.Client` and its
   transitive tree into a module whose `CLAUDE.md` states "NativeAOT compatible — no
   reflection-based serialization" and "No other external dependencies (keep the dependency
   tree minimal)". `System.Net.Http` is in-box, the sidecar's REST surface is four POSTs, and
   this module's JSON path is already AOT-safe through source generators. A working reference
   exists in this repo's own history — `git show 670a803^:backend/gameserver/agones/sdk.go`,
   101 lines plus a 63-line test, implementing Ready/Shutdown/Allocate/Health and a health
   loop over the official Go SDK. The shape is known; only the transport changes.
2. **Agones owns pod lifecycle; Redis owns the `map_id -> server` lookup.** These are two
   sources of truth about whether a server is available — Agones writes GameServer state, the
   server writes its own Redis entry — and ADR-1 forbids two writers for one datum. They are
   made to be two *different* data: Agones answers "does this pod exist and is it healthy",
   Redis answers "which address serves this map". Neither reads the other's answer.
3. **The server registers into Redis only after reporting Ready.** Registering first
   advertises an address that Agones may still be about to kill, which is precisely the
   ordering that would let the two writers disagree. Ready first, then register; on shutdown,
   deregister first, then `ShutdownAsync`.

   > **Narrowed 2026-08-18 by #151, opt-in.** Ready turned out to be necessary but not
   > sufficient: on a fleet whose replicas all carry one `GAMESERVER_MAP_ID`, a second
   > `Ready` pod is a second *live* server for that map with no allocation involved (ADR-18,
   > measured). `GAMESERVER_REGISTER_ON_ALLOCATED=true` therefore holds the registry entry
   > until `status.state` reads `Allocated`. The ordering this decision protects is intact —
   > Ready still precedes registration, the address read still sits between them, and
   > shutdown still deregisters before `ShutdownAsync`. **Default off**, so an unmigrated
   > fleet behaves exactly as this decision describes; the flag is the migration.

   > **Correction, same day: this one was already true in code.** Written as though it were
   > work to do; it is not. `GameServer.RunAsync` completes the bind at
   > `GameServer/Server/GameServer.cs:349`, calls `ReadyAsync()` at 356, and only then
   > `_registration.StartAsync()` at 364 — and the descent already deregisters at 443 before
   > `ShutdownAsync()` at 450. What was actually missing was decision 1 alone: `Program.cs:365`
   > hardcoded `new NoopAgonesSdk()`, so the correctly ordered calls all went to the no-op.
   >
   > The decision stands as the rule; what it needs is a test pinning the order so a future
   > refactor cannot quietly invert it, not a restructure. Recorded rather than edited away
   > because "the ADR asked for work that was already done" is the error that sends someone
   > looking for it.
4. **The health loop only starts once a real SDK is wired.** `AgonesHealthLoop` running
   against `NoopAgonesSdk` produces reassuring log lines about pings that were never sent, and
   is worse than no loop. Until decision 1 lands, `disabled: true` goes on the dotnet fleet
   manifest's health block rather than being left to the restart loop to discover.
5. **The autoscaler is buffer-based on server count, not threshold-based on CCU.** ADR-7's
   per-server ceiling is unknown and not measurable on this hardware — the load generator
   shares the box and uses more CPU than the server under test. A buffer policy ("keep N ready
   servers spare") needs no such number. Any policy keyed on players-per-server is a guess
   until ADR-7's blocker is cleared, and must not be written as if it were measured.

**Staged work.** Each stage is independently landable and the earlier ones change no runtime
behaviour, which is deliberate — the SDK can be written and tested long before anything is
deployed against it.

| # | Stage | Size | Changes runtime? |
|---|---|---|---|
| 1 | `HttpAgonesSdk` over the sidecar, unit-tested against a fake HTTP handler | M | No — still selected only under `--agones` |
| 2 | Lifecycle wiring: Ready on listen, Health loop, Shutdown on drain | M | Yes, under the flag |
| 3 | Registration ordering per decisions 2-3, with a test that pins the order | S | Yes, under the flag |
| 4 | Deploy `fleet-map-dotnet-dev.yaml` and prove no restart loop over a sustained run | S | Deployment only |
| 5 | Enable `ALLOCATOR=agones` in dev and demonstrate an end-to-end allocation from `MsgEnterWorld` to a joined client | M | Yes |
| 6 | Dungeon instancing: allocate per party, lifecycle, shutdown | L | Yes |
| 7 | Buffer-based `FleetAutoscaler` per decision 5 | S | Yes |
| 8 | Retire `map-servers-dev` and `dungeon-servers-dev`, and delete the Go-image manifests | S | Deployment only |

> **Stages 7 and 8, 2026-09-13.**
>
> **Stage 7 is done, on the DUNGEON fleet and only there.** ADR-18 refused a buffer autoscaler
> on a fleet that pins one `GAMESERVER_MAP_ID` for every replica and named the fleet shape that
> would unlock it; the dungeon fleet (ADR-26) is that shape.
> `deploy/k8s/app/70-fleetautoscaler-dungeon.yaml` is Buffer 2 / 2-6 on a 30s sync, applied
> after the image pin because a `minReplicas` floor overrides the `replicas: 0` that protects
> the pin. See the amendment on ADR-18. Decision 5 stands exactly as written: buffer on server
> count, nothing keyed on players-per-server, because ADR-7's ceiling is still unknown.
>
> **Stage 8 was two jobs, and only one of them was still outstanding.** The Go-image manifests
> (`fleet-map.yaml`, `fleet-dungeon.yaml`, `fleet-map-dev.yaml`, `fleet-dungeon-dev.yaml`,
> `allocation.yaml`, `autoscaler.yaml`, `autoscaler-dev.yaml`) were deleted in `6281c72`, and
> `map-servers-dev` / `dungeon-servers-dev` no longer exist on `k3d-rpg-dev` — verified
> read-only, `kubectl get fleet -A` returns neither. What remains in `deploy/agones/` is
> **not** a Go fleet: `fleet-map-dotnet-dev.yaml`, `allocation-dev.yaml` and
> `secret-example.yaml` are the C# dev fleet in `rpg-realtime`, which `dev-up.sh` scales to
> zero on every deploy and `rollback-to-compose.sh` scales **back to 1** as the documented
> rollback out of the k8s app tier. Deleting them deletes that rollback, so they stay, and what
> changed is the documentation that called them live: `deploy/k8s/app/README.md` no longer
> claims "this does not replace anything", and `docs/K3S.md`'s manifest table — which listed
> the deleted files twice, in two blocks that disagreed — now lists the three that exist. Stage
> 8 closes as *retired and documented as the rollback target*, not as *deleted*.
Stage 5 is the first point at which anything is *proved*. Stages 1-4 reduce risk; they do not
demonstrate that the thing works.

**Consequences.**

- **Nothing here is demonstrated.** No C# server has ever reported Ready to an Agones sidecar
  in this project. Every claim above about what will happen after stage 1 is a design
  intention, and this ADR should not be cited as evidence that Agones works for the C# server.
  The evidence, when it exists, is the stage-5 result.
- **ADR-2's warning becomes reachable rather than theoretical.** Today the multi-instance
  hazard it describes — two servers under one `map_id`, two disconnected copies of the world —
  cannot occur, because allocation cannot produce a live server. Stage 5 makes it possible for
  the first time. ADR-2's follow-up "decide the map-fleet allocator policy" therefore stops
  being an M-sized cleanup and becomes a precondition of stage 5.
- **What is NOT decided: whether the realtime tier moves to Kubernetes.** Dev, staging and
  production all run `DEPLOY_MODE=containers` under docker compose today. Agones is a
  parallel path, not the deploy path, and the only cluster it has ever run on is
  `docker-desktop`. Adopting Agones for the realtime tier changes that tier's deploy story,
  its runner requirements and its rollback procedure. That decision is deliberately left open
  here — an SDK implementation does not commit the project to it, and the two should not be
  bundled into one change.
- **The health loop is a liveness contract, not a formality.** Once decision 4's `disabled:
  true` comes off, a tick loop that stalls long enough to starve the ping task is a pod
  restart. That is arguably the correct behaviour, but it is a new failure mode, and ADR-13's
  overload path — which drops the backlog and resynchronises rather than chasing it — is what
  keeps a merely-slow server from being killed as a dead one.

**Revisit if** the official Agones C# SDK ships an AOT-friendly non-gRPC path (which would
reopen decision 1), or if ADR-7's load-generator blocker clears and a real per-server ceiling
makes a CCU-keyed autoscaler defensible (decision 5), or if the realtime tier moves to k3s for
reasons unrelated to Agones — in which case the open question above is answered elsewhere and
this ADR should record where.

---

## ADR-15 — What it would cost to run the realtime tier on Kubernetes, and the dynamic-address problem that blocks it

**Status:** **proposed 2026-08-17, not accepted.** **Partly overtaken by ADR-16 (2026-08-17).** Decision 2 below — the server reads its address from the sidecar — was implemented and then found necessary but *not sufficient*: `status.address` is the node address and is not dialable by a client, so the advertised address is composed from the Agones-assigned port and a configured host. The blocking finding and decision-3 prerequisites stand as written; read ADR-16 before acting on this one. This ADR does not decide whether the
realtime tier moves to Kubernetes. It exists to write down what answering that question
costs, because ADR-14 left it open and nothing since has priced it. Extends ADR-14 (this is
its "what is NOT decided" bullet, expanded); constrained by ADR-1 (one writer per datum),
ADR-2 (one live server per `map_id`), ADR-3 (the gateway is a redirector) and ADR-7 (the
unknown per-server ceiling).

Only the recommendation in decision 2 is a recommendation. Everything else numbered below
is a statement of what would have to be true before the go/no-go is answerable at all.

**Context.** There are two deployment stories in this repo and they do not meet.

The one that runs: push -> `.github/workflows/cd.yml` -> bundle -> self-hosted runner ->
`docker compose up -d` -> smoke test. All three environments are on it — `gh api` reports
`DEPLOY_MODE=containers` for `dev`, `staging` and `production` alike, and the workflow
contains no `kubectl` invocation anywhere. Images are built on the runner as local tags
(`rpg-mmo/gateway:<sha>`, `rpg-mmo/gameserver-dotnet:<sha>`); the `build-images` job that
pushes to `ghcr.io/cuvara/` runs only for the `production` environment or on a manual
`build_images` dispatch.

The one that does not run: `kubectl apply` by hand into whatever context is current, then
Agones fleets that nothing allocates from. Three facts about it are worth stating plainly,
because the directory names suggest otherwise:

- **There is no k3s.** `kubectl config current-context` is `docker-desktop`, the single node
  is `docker-desktop` at `v1.34.1`, and there is no `k3s` binary on `PATH`.
  `backend/deploy/k3s/` holds `lib.sh`, `namespaces.yaml`, `setup-dev.sh`,
  `teardown-dev.sh` and `validate-manifests.py`; `setup-dev.sh` installs nothing and says so
  itself — "Every step is `kubectl apply`". The directory is named for an intention.
- **`backend/deploy/k8s/` does not exist.** The repo-root `CLAUDE.md` describes
  `k8s/base/{nakama,gateway,redis,postgresql}` and `k8s/overlays/{dev,beta,launch,growth}`.
  None of it has been written. The only Kubernetes manifests in the repo are the nine in
  `deploy/agones/`, and they cover the game server only.
- **The fleets that are up are unbuildable.** `map-servers-dev` and `dungeon-servers-dev`
  are Ready, 13 days old, `ALLOCATED 0`, on image `rpg-mmo/gameserver:dev` — the Go server
  deleted in `670a803`, whose `docker/Dockerfile.gameserver` went with it. PR #137 marked
  those manifests superseded rather than deleting them; that image cannot be rebuilt.

So Agones is not "half deployed". It is a parallel path that has never carried a player, and
the reason is not only the no-op SDK that ADR-14 addresses.

**The blocking finding: the game server cannot learn its own address.**
`fleet-map-dotnet-dev.yaml:35` sets `portPolicy: Dynamic`, so Agones assigns a host port per
GameServer and the real address exists only in the GameServer status. It is visible right
now:

```
$ kubectl get gs -n rpg-realtime
NAME                              STATE   ADDRESS        PORT   NODE
dungeon-servers-dev-2kdvr-zzmxb   Ready   192.168.65.3   7101   docker-desktop
map-servers-dev-kl485-gsmrh       Ready   192.168.65.3   7691   docker-desktop
```

Nothing in the game server can read those two columns. The fleet supplies eight environment
variables — `POD_NAME`, `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `SIM_CRITICAL_HZ`,
`SIM_WORLD_HZ`, `SIM_BACKGROUND_HZ`, `REDIS_ADDR`, `LOG_LEVEL` — and `GAMESERVER_PUBLIC_ADDR`
is not among them, because no static value could be correct for a port assigned at
scheduling time. `IAgonesSdk` exposes `ReadyAsync`/`ShutdownAsync`/`AllocateAsync`/
`HealthAsync` and no way to read GameServer status. `Program.cs:101` therefore resolves
`publicAddr = --public-addr ?? GAMESERVER_PUBLIC_ADDR ?? addr`, and the manifest passes
`--addr=:9000`, so the server would advertise the hostless `:9000`.

Follow that value: `RegistrationService` writes it into Redis, `transfer/map_assign.go:49`
copies `srv.Addr` into the assignment, and `server.go:843` hands it to the client as
`MsgEnterWorldResp.ServerAddr`. The client dials `:9000` and fails. `Program.cs:154` detects
the hostless address and logs a warning; it is deliberately never fatal, which is right for
host mode and means Kubernetes gets no stop.

**This is why `ALLOCATED` is 0 and the dotnet fleet has never been deployed** — not merely
the health loop. PR #139, in flight, implements the four sidecar POSTs and adds no status
read; the interface is unchanged at four methods. It is necessary and it is not sufficient.

**The handshake, and where allocation sits inside it.** ADR-3's invariant is that the
gateway authenticates and redirects, and gameplay traffic never passes through it. Nothing
here changes that:

```
Client -> Gateway     MsgAuth { JWT }                     (JWT verified locally)
Client -> Gateway     MsgEnterWorld { MapID }
                      +-- registry lookup: which address serves MapID?
                      +-- miss/full -> AgonesAllocator POST gameserverallocations   <-- k8s enters here, and only here
                      +-- ...which returns a pod that must then register ITSELF
Gateway -> Client     MsgEnterWorldResp { ServerAddr, JoinToken }
Client -> GameServer  MsgJoinToken { Token }              (direct; gateway is gone)
GameServer -> Client  MsgSnapshot ... per tick
```

The allocation sits inside step 2 and nowhere else. Under Kubernetes every hop is unchanged
except one: `ServerAddr` stops being a value someone configured and becomes a value the
scheduler chose. That single change is the whole of the problem, and it lands on the one
step in the handshake that the gateway cannot verify — it forwards an address it never
dials.

**Decision.**

1. **The go/no-go is not decided here, and must not be inferred from ADR-14.** Implementing
   the Agones SDK does not commit the project to Kubernetes; deploying one fleet on
   `docker-desktop` does not either. What follows is the price list, not the purchase.

2. **The dynamic-address problem is decided, because it blocks either answer: the game
   server learns its own address by reading GameServer status from the sidecar.** Three
   options were considered.

   - **(A) Read GameServer status.** The Agones sidecar's REST surface on `localhost:9358`
     serves the GameServer object alongside the four POSTs PR #139 already implements. The
     server reads it after `ReadyAsync`, composes `status.address` with the port named
     `game`, and registers *that* into Redis. Cost is one more endpoint on `HttpAgonesSdk`,
     one AOT-source-generated JSON model of the fields actually used, and a fallback to
     today's resolution when the read fails or Agones is off — which is what running outside
     a cluster must keep doing.
   - **(B) `portPolicy: Static`.** `containerPort == hostPort`, so `:9000` becomes true and
     a host part is all `GAMESERVER_PUBLIC_ADDR` needs. It gives up what `scheduling: Packed`
     is for: one GameServer per port per node, and ADR-2's second-instance allocation branch
     collides with the first the moment two map servers want one node.
   - **(C) The gateway trusts the allocation response and writes the registry entry
     itself.** The allocation POST already returns the address and ports, so the gateway
     could skip the server's self-registration entirely. This is rejected on two counts.
     It puts two writers on one datum, which ADR-1 forbids — `RegistrationService` still
     writes its own entry — and it inverts ADR-14 decision 2, under which Redis answers
     "which address serves this map" and Agones answers "does this pod exist and is it
     healthy", with neither reading the other. It also discards the liveness signal:
     the entry's 15s TTL re-armed every 5s is what makes a crashed server vanish, and an
     entry the gateway wrote has nothing re-arming it.

   **(A) is the recommendation.** It is the only one of the three that leaves ADR-1's
   ownership and ADR-14's split intact: the server remains the sole writer of its own
   registry entry, and it asks Agones only "what address did you give me", never "which
   server serves this map".

   > One limit belongs with the recommendation rather than after it. `status.address` is
   > the **node** address — `192.168.65.3` above — routable from wherever the node is
   > routable and no further. The status read produces the correct value inside the cluster
   > and the correct *shape* outside it; making that address reachable by a phone on a
   > mobile network is a deployment fact about ingress and node public IPs, not something
   > the read solves.

3. **Six prerequisites stand between "Agones works" and "Agones means anything", and all of
   them are outside `deploy/agones/`.** They are what `docker compose up` currently provides
   for free:

   | # | What compose does today | What Kubernetes needs |
   |---|---|---|
   | 1 | `postgres`, `postgres-game`, `redis` on named volumes (`postgres-data`, `postgres-game-data`, `redis-data`) | StatefulSets and PVCs, plus a storage class that exists on the target node |
   | 2 | `./db/init-gamestate.sql` mounted as an initdb script; `./monitoring/{prometheus.yaml,grafana-dashboards.yaml,dashboards}` mounted into `lgtm` | ConfigMaps, and a first-run story for the initdb script that a PVC's second boot does not re-run |
   | 3 | `./modules` host-mounted into `nakama` for the `nakama.so` Go plugin | A host mount is not available; the plugin is baked into an image (`nakama-plugin.Dockerfile` exists) or delivered by an initContainer |
   | 4 | Seven secrets in a `umask 077` / `chmod 600` `.env` written by CD — `JWT_SECRET`, `JOIN_TOKEN_SECRET`, `POSTGRES_PASSWORD`, `REDIS_PASSWORD`, `NAKAMA_CONSOLE_PASSWORD`, `NAKAMA_SERVER_KEY`, `GRAFANA_ADMIN_PASSWORD` | Kubernetes Secrets, and a way for CD to write them that is not "echo into a file on the runner" |
   | 5 | Local image tags; `imagePullPolicy: IfNotPresent` resolves them because Docker Desktop shares the daemon's image store | A registry push per environment and pull credentials per namespace. A real node shares nothing with the runner's daemon |
   | 6 | `AgonesAllocator` falls back to `$KUBECONFIG` then `~/.kube/config`, so it allocates as the developer | In-cluster it needs a ServiceAccount with `create` on `gameserverallocations.allocation.agones.dev`. Without it, allocation returns 403 and ADR-2's branch fails at the one moment it matters |

   Item 6 is the one most likely to be discovered late, because `agones_allocator.go` is
   already written, already tested, and already works — on a developer's kubeconfig.

4. **Partial adoption is not a middle path, and would be the worst outcome available.**
   Moving the realtime tier alone leaves the data tier in compose, so the game server reaches
   PostgreSQL and Redis across the cluster boundary by `host.docker.internal` — which is
   exactly what `fleet-map-dotnet-dev.yaml` does today and exactly why it works only on
   Docker Desktop. Two orchestrators means two rollback procedures, two health stories, and
   a smoke test that has to know which half it is testing.

5. **No autoscaling policy in this ADR is keyed on players.** ADR-7's per-server ceiling is
   unknown and not measurable on this hardware, and ADR-14 decision 5 already settled the
   fleet autoscaler as buffer-based on server count for that reason. The same constraint
   binds an HPA, a node count and a tier sizing: anything derived from players-per-server is
   a guess until ADR-7's load-generator blocker clears.

**Honest size.** This is larger than ADR-14's stages 1-8 put together, and it is a
*precondition* for several of them rather than a follow-on. ADR-14 sizes stage 4 ("deploy
`fleet-map-dotnet-dev.yaml` and prove no restart loop") at S and stage 5 ("enable
`ALLOCATOR=agones` and demonstrate end-to-end allocation") at M. Those sizes are honest on
`docker-desktop`, where the image store is shared, the kubeconfig is the developer's and the
data tier is one `host.docker.internal` away. On any cluster that is not this laptop, stage 5
inherits every row of decision 3's table plus decision 2's status read. Reading the ADR-14
table as the cost of getting Agones into production would understate it by an order of
magnitude.

**What is explicitly not decided, and what would decide it.**

- **Whether the realtime tier moves to Kubernetes at all.** The deciding evidence is a
  reason compose cannot serve: a scaling need, a multi-node need, or a fleet lifecycle
  need that a `docker compose up` on one VPS genuinely cannot meet. No such need has been
  demonstrated. Dungeon-per-party instancing (ADR-14 stage 6) is the strongest candidate
  and has not been costed against a non-Kubernetes implementation.
- **Whether the whole stack moves or nothing does.** Decision 4 argues against a split;
  it does not choose between the two remaining ends.
- **Which cluster.** `docker-desktop` is a development artefact. k3s on a VPS, k3d, and a
  managed cluster have not been compared, and the tier costs in the root `CLAUDE.md` are
  ADR-7 estimates that assume neither.
- **Whether `backend/deploy/k3s/` should be renamed now.** It describes no k3s and applies
  into whatever context is current, which is a foot-gun independent of this decision.

**Consequences.**

- **Nothing here is demonstrated, and less is demonstrated than in ADR-14.** ADR-14 could at
  least point at a tested Go SDK to port. This ADR describes work that has no precedent in
  the repo at all: no StatefulSet, no ConfigMap, no Kubernetes Secret and no cluster-side
  RBAC has ever been written here.
- **ADR-14 stage 5 acquires a dependency it does not name.** On a real cluster it cannot
  succeed without decision 2's status read, because an allocated pod that advertises `:9000`
  is indistinguishable from no pod at all from the client's side.
- **The address problem is worth fixing even if Kubernetes is rejected.** A server that can
  be told its own reachable address is the general form of the bug, and `--public-addr`
  already exists for the compose case. Decision 2 makes the Agones case work the same way
  rather than adding a second mechanism.
- **The `k3s` directory name will keep costing time.** Every reader who finds it assumes a
  cluster provisioner and finds a `kubectl apply` wrapper.

**Revisit if** a scaling or lifecycle need arrives that compose demonstrably cannot serve
(dungeon instancing is the likeliest), or if ADR-7's blocker clears and a measured ceiling
makes a fleet-sizing argument possible, or if the data tier moves to managed services — in
which case decision 4's objection to a split largely dissolves and the realtime tier could
move alone.
## ADR-16 — The realtime tier runs on Agones, and the address it hands a client is measured, not configured

**Status:** accepted 2026-08-17, **proven end to end on k3d**. Implements ADR-14 stages 1-4,
supersedes ADR-15's decision 2 in one respect (the status read alone is not sufficient), and
answers ADR-15's open "which cluster" question for local development. Constrained by ADR-1
(one writer per datum), ADR-2 (one live server per `map_id`), ADR-3 (the gateway is a
redirector) and ADR-7 (the unknown per-server ceiling).

**What is proven.** A client completed the full production flow — Nakama device auth,
`gateway_token` RPC, `MsgAuth`, `MsgEnterWorld`, direct dial, `MsgInput`/`MsgSnapshot` — against
an **Agones-managed C# game server**, at an address only Agones could have supplied:

```
PASS  gateway_auth      map=map_01  server=127.0.0.1:7097 (tcp)
PASS  gameserver_join   snapshots=15 (keyframes=1 deltas=14) final_x=4.83 ack_tick=10
SMOKE=PASS
```

The run used `--strict-addr`, so the smoke test was forbidden from rewriting a listen-style
address to loopback. That matters: without it the harness silently repairs the exact defect
this ADR exists to fix, and reports PASS while a real client fails.

A GameServer also reached `Allocated` **without any gateway allocation**, because the server
reports `Allocate` to the sidecar on first player join (`NotifyAgonesAllocatedOnce`). "A pod is
Allocated" is therefore not evidence that the gateway's allocation path ran.

**Decision 1 — Docker Desktop's Kubernetes cannot host this architecture; k3d can.**
Docker Desktop publishes *Docker* ports to the host and does **not** publish Kubernetes
`hostPort`. Measured: an Agones GameServer with `portPolicy: Dynamic` received `hostPort: 7306`
on its pod spec, answered from inside the cluster, and was unreachable from both Windows and
WSL2, with a compose port reachable at the same moment as a control.

| target | Windows | WSL2 | in-cluster |
|---|---|---|---|
| k8s hostPort `127.0.0.1:7306` | FAIL | FAIL | — |
| node IP `192.168.65.3:7306` | FAIL | FAIL | PONG |
| compose `127.0.0.1:8000` | OK | OK | — |

Under ADR-3 the gateway hands `ServerAddr` to the client verbatim and the client dials the game
server directly, so an address routable only inside the cluster means no client can ever join an
Agones-managed server. k3d works because a k3d node is a Docker container and its published
range goes through Docker's own port publishing. Cluster `rpg-dev` publishes **7000-7100**, and
Agones' `MIN_PORT`/`MAX_PORT` are set to match — a mismatch there hands out ports outside the
published range while every component still reports healthy.

> **What that costs a measurement, and it is not small (#143).** The published range is served
> by the `k3d-<cluster>-serverlb` container, an nginx TCP proxy, so on k3d **every gameplay
> packet to an Agones pod traverses a proxy that does not exist on a real node**, where a client
> dials the node directly. Measured with the same binary under the same load at 50 players:
> snapshot interval p99 **211.9 ms** through the serverlb against **72.7 ms** direct to a
> compose server — a third distinct local-measurement distortion, alongside ADR-7's co-located
> load generator and #153's unusable host clock. The mechanism is the same one this decision
> depends on, so it is a property of the local rig and not a regression; it does mean a capacity
> sweep run through k3d reports a ceiling roughly 3x too low and looks like a game-server limit.
> **Take capacity numbers on the compose path, or direct to a node — never through the
> serverlb.** See [`BENCHMARK.md`](BENCHMARK.md) and
> [`deploy/docs/K3S.md`](../deploy/docs/K3S.md).

**Decision 2 — the advertised address is composed: port from Agones, host from configuration.**
ADR-15 decided the server reads its address from the sidecar (`GET /gameserver`) and registers
it. That is necessary and **not sufficient**: `status.address` is the *node* address
(`172.20.0.3` on k3d) and is not dialable by a client. The port cannot come from configuration —
it is assigned at scheduling time and only the status read can know it. So:

> **host** = `GAMESERVER_ADVERTISE_HOST` if set, else `status.address`; **port** = always the
> Agones-assigned port of the `game`-named port. On a failed read the override is ignored
> entirely rather than composed with a configured port, because an address that was never
> assigned to anything is worse than an obviously wrong one.

The server remains the sole writer of its own registry entry (ADR-1); it asks Agones only "what
address did you give me", never "which server serves this map".

**This works because there is one node and one published range.** On a multi-node cluster the
correct host differs per pod and a single fleet-level env var cannot express it; the answers are
an ingress or a per-pod value via the downward API, and neither exists in this repo.

**Decision 3 — ADR-2's invariant is now enforced in code, not merely warned about.**
`FindServer` allocates **only when a map has zero live servers**. When servers exist but are all
full it returns `ErrNoServerAvailable` without allocating. The previous behaviour — allocate a
second instance for a full map — would have produced two disconnected copies of one world the
first time Agones actually worked. Refusing a join is a loud, bounded failure; a silently split
world is not.

**Decision 4 — the join token is minted last.** It is single-use, `sid`-pinned and lives 30s.
After allocating, the gateway waits (bounded, default 15s) for the pod to publish its **own**
registry entry and mints from that entry, so the 30s starts when the address is real. The
gateway never writes a server's entry: an entry it wrote would have nothing re-arming its 15s
TTL, and that TTL is what makes a crashed server vanish. A timeout returns a distinct retryable
error. The wait is refused at startup if it approaches `pongTimeout - pingInterval`, because it
blocks the connection's read loop, which is also what records `MsgPong`.

**Consequences.**

- **Allocated pods are never reclaimed.** Agones has no un-allocate and this project has no
  `Deallocate` path, so an Allocated GameServer leaves that state only by being shut down.
  Observed directly: a fleet scaled to 0 kept its Allocated pod. Single-flight per `map_id`
  bounds the leak per gateway instance; two gateway instances still allocate one pod each.
  **Update 2026-12-16:** cross-instance single-flight for map allocation and per-player
  slot reservation are now implemented in the gateway on the Redis backend (design:
  `backend/gateway/docs/DESIGN.md` Decision 3d). Keys use the `alloc:*` prefix; locks are
  fenced with a TTL, so a crashed replica cannot hold one forever; slot reservations
  conservatively over-count against the reported `player_count`, so a join may be refused
  early but capacity is never exceeded. A retry returns the same allocation. The memory
  backend stays single-process (no coordinator). There is no wire change. Still open before
  multi-replica: the hostPort exposure question and the Redis topology (ADR-17).
- **The map-fleet allocator policy (ADR-2's open item) is still open**, and is now the binding
  question rather than a theoretical one: fleet pods self-register at boot, so a Ready pod is
  already in the registry and `FindServer` finds it without allocating; and a fleet hardcodes
  `GAMESERVER_MAP_ID`, so an allocation for another map would hand back a server for the wrong
  one. Whether the allocation branch can fire at all for map servers is under experiment.
- **The deploy path does not change.** Dev, staging and production remain
  `DEPLOY_MODE=containers`. Agones is proven, not adopted; ADR-15's decision-3 prerequisites
  (StatefulSets, ConfigMaps, registry, RBAC) are untouched and still stand between this and a
  real cluster.
- **`--allocator-transport` is inert**, since the allocation response is now used only for its
  `ServerID`. (Removed altogether by ADR-32, with `ALLOCATOR_TRANSPORT`: the transport is
  always `kcp`.)

**Operational facts worth not re-deriving.** Pods reach the compose data tier as
`host.k3d.internal`. The gateway container reaches the API server by joining network
`k3d-<cluster>` and using `https://k3d-<cluster>-serverlb:6443`, which is in the API
certificate's SAN list — `host.docker.internal` is not, and client-go verifies by default. k3d
does **not** share the Docker image store, so local tags must be imported or
`imagePullPolicy: IfNotPresent` silently falls through to a registry pull. Image tags here lag
the branch routinely; verify `org.opencontainers.image.revision` against the commit under test
before believing a deploy.

**Revisit if** the tier moves to a multi-node cluster (decision 2's host override stops
expressing the answer), if a `Deallocate`/reap story is needed, or if ADR-7's load-generator
blocker clears and a measured per-server ceiling makes a CCU-keyed policy defensible.

---

## ADR-17 — On k8s, every component is one replica and every gateway rollout is a join outage; that is accepted for dev and must be re-decided above it

**Status:** accepted 2026-08-18, as a **statement of posture**, not a change to any manifest.
Nothing here alters the deployment; it records what the deployment already is, so that
"the realtime tier runs on Kubernetes" (ADR-16) is not read as "Kubernetes is providing
availability". It is providing scheduling and lifecycle. Constrained by ADR-1 (one writer
per datum), ADR-2 (one live server per `map_id`), ADR-3 (the gateway is a redirector),
ADR-4 (Redis is a system of record, not a cache) and ADR-6 (the ≤30s gameplay loss window).
Extends ADR-16, which proved the tier works and did not price its availability.

### Context

ADR-16 proved a real client can join an Agones-managed server on k3d. What it did not
state is that the resulting deployment has no redundancy anywhere, and that one of its
correctness fixes — `strategy: Recreate` on the two `hostPort` workloads — converts every
deploy into a planned outage of the join path. Both facts are individually deliberate.
Together they are the availability story of the tier, and until now nothing wrote them
down in one place, so the first reader of `backend/deploy/k8s/` could reasonably assume
otherwise.

### Current state

Read from the manifests on `develop` and confirmed against the live cluster
(`kubectl --context k3d-rpg-dev get deploy,sts -A`, 2026-08-18):

```
NS                 KIND          NAME             REPLICAS   READY   STRATEGY
rpg-k8s-realtime   Deployment    gateway          1          1       Recreate
rpg-k8s-data       Deployment    nakama           1          1       Recreate
rpg-k8s-data       StatefulSet   redis            1          1       -
rpg-k8s-data       StatefulSet   postgres-meta    1          1       -
rpg-k8s-data       StatefulSet   postgres-game    1          1       -
```

Plus the Agones Fleet `map-servers-dotnet-k8s`, also at 1, for a reason of its own (ADR-2:
every replica carries the same `GAMESERVER_MAP_ID`, so a second replica is a second live
server for `map_01`).

| Component | Owns | Loss of it |
|---|---|---|
| `gateway` (`app/40-gateway.yaml`) | Nothing durable — sessions and the registry live in Redis, so any replica could serve any client | No `MsgAuth`, no `MsgEnterWorld`. In-progress sessions untouched |
| `nakama` (`data/nakama.yaml`) | Accounts, economy, leaderboards, and the `gateway_token` RPC that is the flow's first hop | No new `gateway_token`. JWTs already minted stay valid until expiry |
| `redis` (`data/redis.yaml`, `data/redis.conf`) | Sessions (TTL), server registry `servers:*`, event stream `events:*`; `maxmemory-policy noeviction` set explicitly (ADR-4) | Joins fail. Gameplay does not: `RegistrationService` wraps every registry call, logs and retries off the tick loop, and **every heartbeat is also a repair**, so a wiped Redis self-heals within one heartbeat interval |
| `postgres-game` (`data/postgres-game.yaml`) | `player_states` — authoritative position/HP, written only by the game server (ADR-1) | Gameplay continues; `AsyncSaver.SaveAllAsync` catches per-player, increments `gameserver.player.saves{status="error"}` and carries on, so the loss is **silent to the player and visible only in metrics** |
| `postgres-meta` (`data/postgres-meta.yaml`) | Nakama's own database; migrated by `nakama migrate up`, never by us (ADR-1) | Nakama cannot authenticate |

One PVC each, `ReadWriteOnce`, no standby, no replica.

**Why `Recreate` is on the two `hostPort` workloads.** The gateway binds `hostPort: 7000`
and Nakama binds `hostPort: 7001`, because k3d's serverlb publishes `7000-7100` onto the
host and nothing in the default NodePort range `30000-32767` — a NodePort Service here is
allocated, printed by `kubectl get svc`, and unreachable. A hostPort is a node-level
resource, so under RollingUpdate on a single node the replacement pod cannot be scheduled
until the outgoing one releases the port, while RollingUpdate will not terminate the
outgoing one until the replacement is Ready: `kubectl rollout status` sits on
`1 old replicas are pending termination` against a Pending pod whose event reads
`node(s) didn't have free ports for the requested pod ports`. It passes the **first**
deploy, when the old pod has no hostPort yet, and wedges every deploy after it.

**Why in-progress gameplay survives a gateway restart.** Verified in code, not assumed.
Under ADR-3 the gateway hands back `{ServerAddr, JoinToken}` and leaves the path; the
client dials the game server directly. The game server verifies the join token itself —
`JwtKeyring.Parse(options.JoinTokenSecret)`, then `Verify`, a server-id claim check and an
in-process JTI replay tracker (`GameServer/Server/GameServer.cs`) — and makes no call to
the gateway at any point in a session. The blast radius of a gateway restart is joins.

### Decision

**1. `Recreate` stays, and the outage it causes is accepted for dev.** It is the only
strategy that terminates on a single node with a hostPort. Reversing it to RollingUpdate
"because that is the default" reintroduces a deadlock that passes once and then blocks
every subsequent deploy, including CD's.

**2. The cost is stated where an operator will meet it, not left to be rediscovered.**
Every gateway rollout drops the join path entirely; so does every Nakama rollout. A player
whose connection drops during either window cannot reconnect, because a reconnect needs a
fresh `gateway_token` **and** a fresh join token — join tokens are single-use and `sid`-pinned
(ADR-16 decision 4). The prose lives in `backend/deploy/k8s/README.md` §Availability posture,
next to the manifests it describes.

**3. The window is not measured, and is not claimed to be small.** It is bounded below by
the outgoing pod's termination and the incoming pod's readiness (`initialDelaySeconds: 2`,
`periodSeconds: 5` on the gateway) and above by the default 30s termination grace period,
plus an image pull when the tag is not already on the node. Under ADR-7's standing rule an
unmeasured figure is not quoted as if measured, so no number is written down. Measure it by
polling `127.0.0.1:7000` from the host across a `kubectl rollout restart`; not from
`kubectl rollout status`, which reports the pod and not the port.

**4. Nothing above dev inherits this shape by promotion.** Three questions must be answered
before a tier that is not this one:

- **The gateway's hostPort, before any multi-replica gateway.** The hostPort is what forced
  `Recreate`, and it also pins the pod to a node, capping the Deployment at one replica per
  node. The real-cluster answer is a LoadBalancer Service or an Ingress, at which point the
  hostPort and `Recreate` both disappear. Removing it is **necessary and not sufficient**:
  ADR-16 records that single-flight per `map_id` is per gateway instance, so two replicas
  racing on a cold map allocate one GameServer each and Agones has no un-allocate. Answer
  both, or the second gateway replica leaks a pod per cold map.
  **A third item joins these two: cross-instance duplicate-login kick does not exist.**
  `handleAuth` kicks a duplicate only when the existing session belongs to the same
  gateway; a session owned by another instance is left running. Machinery for the
  cross-instance case was declared but never constructed by `cmd/gateway/main.go`, and was
  deleted in #211 rather than left reading as finished — deleted specifically because at
  one replica it is neither observable nor end-to-end testable, and because it described a
  Pub/Sub channel that ADR-5 rules out. At two replicas a user logging in against replica
  B keeps their session on replica A, silently, with no error on either side. Rebuilding it
  means a Redis Stream with a consumer group and explicit ACK per ADR-5, plus a
  wiring-level test in `cmd/gateway` that fails when the construction is removed (#204's
  shape). This is a consequence of the single-replica posture, so it is recorded with the
  posture rather than in a backlog.
  **Update 2026-09-04 (ADR-20):** the gateway→gameserver half of that kick is now built —
  duplicate login publishes `session_superseded` on the `events:kick` Stream and the game
  server evicts the old gameplay connection, for sessions owned by ANY gateway instance.
  That half was observable and testable at one replica (the game-server connection was
  never evicted before, even same-gateway), which is why it did not wait for a second
  replica. What this item still tracks is only the gateway→gateway direction: the old
  gateway *socket* on another replica is not evicted, and that part keeps the
  one-replica reasoning above.
  **Update 2026-12-16:** the gateway→gateway duplicate-login kick is now fenced and
  race-safe. The session record carries an `owner_token` (fencing token, minted per
  login); login claims the record with an atomic swap and kicks the previous owner by a
  token-matched `gateway_superseded` event (`old_session_token`), also before the user
  entered a world; a superseded socket can no longer delete or update the successor's
  record; and a lost kick converges on the next session check or heartbeat refresh.
  There is no wire change and no new Redis key. Design:
  `gateway/docs/DESIGN.md`, "Cross-instance duplicate-login kick".
- **Redis persistence and replication.** ADR-4 rules out treating this Redis as an evictable
  cache, which also rules out the reflex answer of "add a read replica and let it lag": the
  registry and the event stream are systems of record. The decision is which of ADR-4's
  split path and a Sentinel/managed-Redis topology comes first, and it is a decision, not a
  replica count.
- **The two PostgreSQL instances.** One PVC each, no standby; recovery is restore-from-backup
  at backup RPO (`backend/deploy/docs/DATABASE.md`, `DISASTER-RECOVERY.md`). Accepted for dev,
  and the thing that most obviously does not survive contact with real accounts and economy,
  which `postgres-meta` owns.

**5. This ADR decides nothing about the deploy mode.** ADR-16's position stands: dev runs on
k8s; staging and production remain `DEPLOY_MODE=containers` and reach none of this.

### Consequences

- **CD deploys are outages.** A push to `develop` with `vars.DEPLOY_MODE=k8s` runs `dev-up.sh`,
  which restarts the gateway whenever the image pin changes. Any client-side or load
  measurement running across a deploy will see connection refusals on the join path that are
  not a defect.
- **"Runs on k8s" cannot be cited as an availability property** of this project anywhere —
  docs, issues, or a pitch. There is exactly one of everything.
- **A rolling-update-shaped fix is not available while the hostPort is.** Anyone reaching for
  `maxSurge`/`maxUnavailable` here is fixing the symptom of the port binding.
- **The fleet's single replica is a separate constraint with a separate cause** (ADR-2, map
  assignment is fleet-wide) and is not solved by anything in this ADR. It is load-bearing,
  not a capacity dial: measured on k3d 2026-08-18, scaling `map-servers-dotnet-k8s` from 1 to
  2 put the new GameServer in `Ready` at t=5.38s and **both** pods into `servers:map:map_01`
  within a second of that, with no allocation involved, because the C# server self-registers
  right after `ReadyAsync` rather than on allocation — and `FindServer` then hands clients the
  least-loaded of the two, i.e. the second copy of the world. (5.38s is pod-start latency, not
  a capacity figure.) *Since #203 that last step reads differently — `FindServer` now returns the
  lowest `ServerID` of the two rather than the least-loaded, so joiners pile onto one half instead
  of being split between them. The hazard is unchanged: there are still two copies of the world.* So the answer to "when does the single replica stop being necessary" is
  **#151** — gate self-registration on `Allocated` rather than `Ready` — not a larger fleet.
  #151 unlocks `replicas > 1` **for one map only**: allocation targets a fleet and every pod
  in it still carries the same `GAMESERVER_MAP_ID`, so a second *map* remains unserved
  (`ErrFleetMapMismatch`) until map id is per-pod. Two separate unlocks, not one.
  Absent a FleetAutoscaler, a cold map does **not** make the first player *wait*: with no
  `Ready` pod the allocation fails in milliseconds (`registry.ErrNoCapacity`,
  `gateway/registry/registry.go:559`) and the client is refused, never held
  (`clientSafeAssignError`, `gateway/server/server.go:906`). The cost is a wrong-looking
  refusal, not latency — #148's "~9s on the player's path" was the premise measurement
  removed, and #152 was the refusal being terminal where it should be retryable.
  **Amended 2026-08-18 (#157):** that refusal is now the *retryable*
  `all servers busy, retry shortly` rather than the terminal
  `no server available for map`, keyed on `ErrNoCapacity` alone so the pod leak stays
  bounded — an `UnAllocated` answer proves no GameServer was handed out, while any other
  allocation failure may have allocated one whose response was lost and keeps the terminal
  message. This changes what the client is *told*, not what the deployment *does*: the
  gateway still refuses in milliseconds and puts no wait on the join path, so the reasoning
  above and ADR-18's conclusion are unaffected. ADR-18 decides the autoscaler question; this
  ADR does not.
- **Known-adjacent:** #143 — k3d's serverlb sits in the gameplay data path and
  triples snapshot jitter, so local capacity numbers measure the proxy; #147 — a reported 54 Hz
  tick against an advertised 60 Hz base rate, which that investigation reports as a
  measurement artifact — the loop paces on `CLOCK_MONOTONIC` while the observer timed it
  against a `CLOCK_REALTIME` running ~10% fast on the WSL2 host — rather than a code defect.
  #147 is **closed** on that basis and the host clock itself is filed as #153; #148 — no
  FleetAutoscaler and `replicas: 1`, premises corrected on the issue itself and the autoscaler
  refused (ADR-18).

### Follow-up work

- **S** — Measure the gateway rollout outage window with a host-side poll across
  `kubectl rollout restart`, and record the number next to the posture section. Until then it
  stays explicitly unmeasured.
- **S** — Alert on `gameserver.player.saves{status="error"}` (`AsyncSaver`), so a `postgres-game` outage is not
  a silent one; it is the only failure in the table that a player cannot see and an operator
  currently would not either.
- **M** — Answer the gateway exposure question (LoadBalancer/Ingress vs hostPort) together
  with cross-instance single-flight **and the gateway→gateway half of the duplicate-login
  kick**, as one decision. Any one alone makes the deployment worse: exposure without
  single-flight leaks a GameServer per cold map, and without the gateway-socket eviction a
  superseded user keeps a live *gateway* socket on the other replica (the gameplay
  connection is already evicted everywhere — ADR-20).
  **Update 2026-12-16:** the gateway→gateway half of the duplicate-login kick is now
  implemented: fenced (session `owner_token`), race-safe (atomic swap at login plus a
  post-claim verify), token-matched kick (`old_session_token` on `events:gateway_kick`)
  and convergent (checked on every session check and heartbeat refresh). It adds no wire
  change and no new Redis key. What remains of this item is only the exposure answer.
  **Update 2026-12-16:** the cross-instance single-flight part is now implemented in the
  gateway on the Redis backend (ADR-16 update, `alloc:*` keys, fenced locks with TTL,
  conservative over-count). What remains is the exposure answer (LoadBalancer/Ingress vs
  hostPort) and the Redis topology (next item); the memory backend stays single-process.
- **L** — Decide the Redis topology for the first tier above dev, against ADR-4's split path
  rather than by adding replicas.
## ADR-18 — A buffer FleetAutoscaler and `replicas > 1` unlock at the same moment, and it is not this one

**Status:** accepted 2026-08-18, **measured on k3d**. Constrained by ADR-2 (one live server
per `map_id`) and ADR-1 (one writer per datum). Narrows ADR-14 decision 5, which prescribed a
buffer autoscaler in general terms; refuses the specific request in issue #148. Does not
touch ADR-3 or ADR-7.

**The question.** The map fleet `map-servers-dotnet-k8s` is pinned at `replicas: 1` and has no
`FleetAutoscaler`. Once its one pod is `Allocated` the fleet reports `ready=0`, which looks
like a fleet running out of capacity, and the obvious remedy — Agones' own buffer model, "keep
N Ready spare" — was proposed on exactly that reading. It is the wrong remedy, and the reason
is not capacity.

**Decision 1 — no `FleetAutoscaler` may target a fleet that pins one `GAMESERVER_MAP_ID` for
every replica.** (Per game, ADR-33: the one-replica map fleet is per game and kind, one map
fleet per game, named `<game>-map-servers-dotnet-<env>` for a non-default game; the default
game keeps today's names.) On such a fleet a spare `Ready` pod is not spare. The C# server self-registers
into Redis at **startup**, immediately after `ReadyAsync()` and before any allocation, keyed by
the map id it was given (`GameServer.RunAsync`). Every `Ready` replica is therefore a *live
server* for the same map. Measured on `k3d-rpg-dev`, 2026-08-18, scaling `1 -> 2` with one pod
already `Allocated`:

```
t=0.42s  new GameServer appears   state=Scheduled
t=5.38s  new GameServer           state=Ready
         SCARD servers:map:map_01 = 2
```

Two registrants for one `map_id`, **with no allocation involved**. `registry.FindServer` then
returned the *least loaded* of the two — the unallocated spare — so live players were handed the
pod Agones is free to delete on the next scale-down, and the two halves of `map_01` cannot see
each other. (Since #203 it returns the lowest `ServerID` instead, which is no longer reliably the
spare, but which of the two copies is served was never the problem — that there are two is.) The autoscaler would be the thing that broke ADR-2. The fleet was restored to
`replicas: 1` immediately.

**Decision 2 — `ready=0` on this fleet is the correct steady state, and tooling must say so.**
The previous `cluster.fleet` WARN ("no spare capacity") described the invariant holding as
though it were a deficiency, and a warning that fires on the correct state is an instruction to
break it — which is how #148 came to be filed. `verify.sh` now passes on `ready=0` for a fleet
that pins a fleet-wide map id, and reserves the warning for fleets where spare capacity is
meaningful.

**Decision 3 — the prohibition is enforced, not documented.** It was already documented, in
three places, in capitals, and was proposed anyway. `verify.sh` check `cluster.autoscaler`
**FAILS** when any `FleetAutoscaler` targets a fleet whose pod template carries a literal
fleet-wide `GAMESERVER_MAP_ID`, and **stands down** for a fleet that does not — so it stops
being an error at exactly the moment the real fix lands, rather than becoming the next thing
someone has to argue past. Proven both ways on 2026-08-18: PASS with none present, FAIL with
one created against this fleet, then deleted.

**Decision 4 — the unlock is a per-pod map id, and it unlocks both things at once.** `replicas
> 1` and a buffer autoscaler are the same decision wearing two hats: both are safe exactly when
a `Ready` pod is not yet claiming a world. Two mechanisms would do it, and neither exists:

1. **Per-pod map id** — the pod learns its map from something other than the fleet spec. This
   is the one that also fixes the second half of #148 (a second map cannot be served at all
   today), because allocation targets a *fleet*: every pod of this fleet answers `map_01`
   whatever the replica count, so an allocation for `map_02` is refused with
   `ErrFleetMapMismatch` with or without an autoscaler (per-pod map id is tracked as part of
   #151's "what it does not unblock"). **An autoscaler does nothing for this
   half of the problem** — that is worth stating, because the two symptoms were filed together
   and only one of them is about spare pods at all.
2. **Register on `Allocated`, not on `Ready`** — the server watches its own GameServer state
   and registers only once Agones has handed it out. Buffer pods then hold no registry entry,
   the buffer becomes real spare capacity, and the cold start leaves the join path. This is a
   game-server behaviour change with its own tests, not a manifest change, and is tracked as
   #151.

   > **Landed 2026-08-18 as an opt-in, #151.** `GAMESERVER_REGISTER_ON_ALLOCATED=true`
   > (Agones only; ignored with a warning otherwise) polls `GET /gameserver` and registers
   > only on `Allocated`. An unreadable state is "keep waiting", never "assume allocated",
   > and the wait runs off the start-up path so the health loop keeps pinging. **Default
   > off**, so decisions 1-3 above still describe the fleet as it is deployed: the
   > prohibition and the `verify.sh` `cluster.autoscaler` check stand down per decision 3
   > only for a fleet actually running with the flag on, and `verify.sh` layer 3 and
   > `refusal.split_world` must first learn that a `Ready`-and-unregistered pod is
   > legitimate. `replicas > 1` for a *second map* is untouched — that is mechanism 1.

**What this ADR does not claim.** It does not claim the ~9 s cold start is on the player's
path. It is not: with no `Ready` pod, `AllocateServer` fails immediately and `FindServer`
returns `ErrNoServerAvailable` (`gateway/registry/registry.go:559`), which
`clientSafeAssignError` maps to the terminal `no server available for map`
(`gateway/server/server.go:886`), so the client gets a refusal in milliseconds rather than a
wait. (Cold `Ready` measures 5.38 s today, not the 8.97 s in #148 — the image is warm in
containerd; both numbers are pod-start latency, and neither is a capacity figure. ADR-7 is
untouched.)

**And it is not a claim that `EnterWorld` never waits.** It does, on a different branch: when
the allocation *succeeds*, `awaitRegistration` blocks up to `--allocation-wait-timeout` (15 s)
for the pod's own registry entry, and the client is told `server is starting, retry shortly`
(`ErrServerStarting`). That wait is correct and deliberate — it is single-flight per `map_id`,
so a hundred clients at one unserved map produce one pod and one wait. The no-wait property
above is scoped to the case #148 was actually about: **the fleet having no `Ready` pod to
allocate at all**, where there is nothing to wait *for* and the refusal is immediate. Confusing
the two branches is how "add a buffer so the first player stops waiting" became a plausible
sentence; they are separate paths with separate client messages, tabulated in
`deploy/k8s/README.md`.

**Revisit when** either mechanism in decision 4 lands. At that point `cluster.autoscaler` stops
firing by construction, `replicas > 1` becomes a capacity question rather than a correctness
one, and ADR-14 decision 5's buffer policy becomes the right thing to write — against a fleet
whose spare pods are spare.

> **Amendment, 2026-09-13 — the revisit happened, from the other direction (ADR-14 stage 7).**
> Neither mechanism in decision 4 landed for the *map* fleet; what landed instead was a
> **second fleet** that has the property decision 4 describes from birth. The dungeon fleet
> (`rpg-k8s-realtime/dungeon-servers-dotnet-k8s`, ADR-26) pins **no** `GAMESERVER_MAP_ID` and
> its pods register nothing into `servers:map:` (ADR-26 decision 8), so a `Ready` pod there is
> not claiming a world. `deploy/k8s/app/70-fleetautoscaler-dungeon.yaml` is therefore the first
> `FleetAutoscaler` in this project: Buffer, `bufferSize: 2`, `minReplicas: 2`,
> `maxReplicas: 6`, 30s sync.
>
> **Nothing above is weakened, and decision 1 is untouched.** The map fleet still pins a
> fleet-wide map id, still runs `replicas: 1`, and still may not have an autoscaler.
> Decision 3's check needed **no loosening** to admit the dungeon one: `fleet_wide_map_id`
> already returned empty for a template with no `GAMESERVER_MAP_ID`, which the check already
> treated as "not pinned". What it needed was **reach** — it inspected only the single fleet a
> verify target names, which was every fleet in the cluster when there was one fleet and is
> half of them now. It sweeps every Fleet in `VERIFY_NAMESPACES` as of the same date.
>
> `maxReplicas: 6` is a **leak bound rather than a capacity figure**, and that is the one new
> piece of reasoning here. ADR-26 records, measured, that a dungeon pod which is Allocated and
> never joined is never reclaimed. A buffer autoscaler with no ceiling turns that from a
> visible outage into an unbounded one, because it replaces each leaked pod. The cap is what
> makes the leak hit a wall an operator can see, and it should not be raised before the bounded
> join deadline ADR-26 asks for exists. ADR-7 is still untouched: nothing here is keyed on
> players per server, because that number is still unknown.
>
> **A `minReplicas` floor overrides a manual scale, which is an operational rule, not a
> footnote.** `60-fleet-dungeon.yaml` ships `replicas: 0` so `apply` cannot create a pod on the
> moving `:develop` tag before `dev-up.sh` pins the image; an autoscaler applied in the same
> breath defeats that within one sync interval. So the autoscaler is applied **after** the pin,
> and `K8S_DUNGEON_REPLICAS=0` **deletes** it rather than scaling against it.

---

## ADR-19 — Game content is data on disk, served over HTTP, and never travels through the shared-code package

**Status:** accepted 2026-08-22, **implemented and proven end to end** on the first content
type (items). Extends ADR-10 (the pure-logic boundary) by adding a *second* shared thing —
a schema — and deliberately declining to share the third, a parser. Does not touch ADR-3;
content is fetched from the game server, not the gateway.

**The question.** Both repos were about to start on gameplay content, and there was no
channel to carry it. `Shared.GameLogic` is the only thing the two repos share, and it is a
C# assembly pinned in the client by exact commit through `packages-lock.json`. Putting item
stats or loot tables in it means that adding one item costs: edit, commit to
`rpg-mmo-server`, cut an `sgl-v` tag, bump **both** `manifest.json` and `packages-lock.json`
in the Unity repo, and wait for Unity to re-resolve. A full cross-repo release cycle for one
number.

That loop is correct for simulation rules, which change monthly and *must* change on both
sides at once or prediction diverges. It is fatal for content, which changes hourly and
whose whole value is iteration speed. Nothing about the existing pipeline was wrong; it was
being asked to carry a load it was never shaped for.

**Decision 1 — content is JSON files on disk in `backend/content/`, and the game server is
their only source of truth.** Not a database: content is authored, reviewed and diffed like
code, and a schema migration for every balance tweak is the cost of putting it in Postgres.
Not in the client repo: the server validates and enforces every rule, so content that the
server has not seen cannot mean anything.

**Decision 2 — the server loads and validates content at boot, and refuses to start when it
does not validate.** Every problem in the file is reported in one pass, so one restart
clears them all rather than one per typo. Measured on a deliberately broken file, the server
exits 1 and prints all four faults with the item id and the field against each.

This is fail-fast rather than fail-soft on purpose. A server running on half-parsed content
serves an unknowable subset of the intended game, and each downstream symptom — a missing
item, a wrong stat, a loot table pointing at nothing — gets attributed to whichever system
noticed it first instead of to the file that was wrong.

**Decision 3 — clients fetch content over HTTP from the game server, at `/content`, keyed by
a hash.** The endpoint sits on the existing metrics listener beside `/metrics`, `/healthz`
and `/status`, so it costs no new port, no new protocol message and no change to the wire
schema. A client that already holds the current set sends `?hash=` and receives `304 Not
Modified` with no body, which keeps the fetch off the join path after the first time:
content changes only when a server restarts, so the steady-state answer is always 304.

The hash is returned in both `ETag` and `X-Content-Hash`. The second is not redundant —
`UnityWebRequest` and several proxies rewrite or strip `ETag`, and a client that cannot read
back the hash it was given has no way to ask for a 304 next time, silently turning every
join into a full download.

**Decision 4 — the schema is shared, the parser is not.** `Shared.GameLogic/Content/` holds
the definition types and the validation rules, compiled into both sides exactly as the
simulation logic is. Parsing is per-side: the server uses `System.Text.Json` with source
generators, the client uses its own reader.

This is forced, not preferred. Unity compiles `Shared.GameLogic` **as source** and has no
`System.Text.Json`; the server publishes NativeAOT and cannot use reflection. There is no
single parser that satisfies both. Sharing the schema and the validator keeps the two sides
agreeing on what content *means* and on what "valid" means, which is the part that matters;
two readers of the same document is a smaller risk than one reader that cannot be compiled
on one of the two runtimes.

Golden vectors stand where a shared parser would have, exactly as ADR-10 already does for
the wire format.

**Decision 5 — the client validates what it downloads, and this grants it nothing.** A
truncated or half-written response is indistinguishable from a valid one until something
checks it, and without a check the client discovers the problem as a null reference several
screens later. Validation answers "is this content coherent", never "may this player have
this item". The server still owns every gameplay decision; a client that edits its own copy
changes only what it draws.

**What this costs.** Content changes require a **server restart** — there is no hot reload,
and the `ContentDatabase` is immutable for the life of the process. That is deliberate: a
world whose rules changed underneath a running simulation would make every desync
unreproducible. The iteration loop is edit → restart → clients pull, with no rebuild, no
tag, and no package bump, which was the whole point.

**What is not decided here.** Whether later content types (abilities, loot tables, NPCs,
maps) each get their own file or share one; whether content is ever signed; and whether the
gateway should serve content too, so a client can prefetch before it has a game server. The
first is a naming question, the second only matters once content is delivered over an
untrusted path, and the third is worth revisiting if the first-join fetch ever shows up in a
join-latency measurement.

## ADR-20 — Duplicate-login kick reaches the game server over one shared Stream, keyed by join-token jti

**Status:** accepted 2026-09-04, **implemented and proven end to end**
(`integration_test/duplicate_login_kick_e2e_test.go`). Closes the gap #211 left
recorded in ADR-17: a user already *playing* was never evicted on a new login —
the gateway's local kick closes only the gateway socket, and the client talks to
the game server directly (ADR-3), so the old gameplay connection lived on. This
was true even at one gateway replica, which is why this half did not wait for
the multi-replica decision the way the gateway→gateway half does.

**The mechanism.** On duplicate login (an existing session for the user, not a
re-auth on the same socket), `handleAuth` publishes a `session_superseded` event
onto the `events:kick` Redis Stream (`gateway/server/kick.go`), carrying the old
session's **join-token jti** — recorded on the session at EnterWorld
(`SessionData.JoinTokenJTI`). Every game server consumes the stream through its
**own consumer group** (`gs:{server_id}`, consumer = server id, ACK after
handling — ADR-5's shape, never the Pub/Sub shape #211 deleted), keeps the
events whose `server_id` names it, and calls `KickPlayerAsync`: save, `MsgKick`
+ `MsgDisconnect` (both `reason=duplicate_login`, the gateway's two-frame
eviction contract), remove the entity, close — and **no reconnect hold**,
because the kicked login's token is spent and a newer login owns the user.

**Why the jti is the key.** The event is published at auth time; the new login
joins the game server later, possibly before the event is consumed. Any
"kick user X" signal without a discriminator loses that race and kicks the NEW
login. The jti names exactly one accepted connection (join tokens are single-use
via JTI replay protection), so a late or redelivered event matches nothing once
the old connection is gone — newest login wins by construction, and
at-least-once delivery is idempotent with zero dedup state.

**Why one shared stream, not a stream per server.** Server ids churn (dungeon
instances, pod restarts) and this Redis runs `noeviction` (ADR-4): per-server
keys would accumulate without bound, while one `events:kick` stays trimmed by
the publisher's `MAXLEN ~`. A server that is down never ACKs — that strands only
its own group's PEL, which stops growing when the process stops reading; the
group starts at `$` (a kick for a connection that died with the old process is
a no-op by definition, so history is worthless) and is destroyed on graceful
shutdown, so retired ids leave nothing behind. A crash leaves the group; the
next boot with the same id drains the stale PEL into jti-guarded no-ops.

**Observability.** Gateway: `gateway_kick_publish_total{result}` + the
`published session supersede` log line. Game server:
`gameserver_players_kicked_total`, `/status` fields `players_kicked` and
`kick_consumer`, and one info line per kick. A publish failure is loud (the old
connection will NOT be kicked) but never fails the new login.

**One implementation note that cost a day of debugging in miniature:** the C#
consumer pins **RESP2** on its connection. SE.Redis v3 negotiates RESP3, and
miniredis (the in-process Redis the E2E suite uses) accepts `HELLO 3` but
answers `XREADGROUP` in the RESP2 array shape — which SE.Redis under RESP3
silently parses as an *empty* result: the consumer polls forever, every kick is
lost, and nothing errors. XREADGROUP reply parsing is the one thing this
connection's correctness rides on, and RESP3 buys it nothing.

**What this ADR does not decide.** The gateway→gateway eviction (a gateway
socket held by another replica) stays with ADR-17's multi-replica bundle, and
the client-visible vocabulary is unchanged — a kicked client sees exactly the
frames the same-gateway eviction already defined.

**Update 2026-12-16:** the gateway→gateway eviction is built (ADR-17 update). The
`events:kick` payload that game servers consume is unchanged; the new
`old_session_token` field is written on `events:gateway_kick` only.

---

## ADR-21 — Transport confidentiality: what exists is a pre-shared key on the non-default transport, and it is not a session key

**Status:** **proposed 2026-09-09, NOT accepted.** Records the measured posture and the options; decides nothing. Raised because a survey of the remaining infrastructure gaps first reported "the game link is not encrypted", and that was **wrong** — encryption exists. The accurate finding is narrower and more specific, and it is written here so the next survey does not repeat the error in either direction.

### What is actually there, verified 2026-09-09

`GameServer/Net/Transport/KcpCrypto.cs` implements packet encryption compatible with `github.com/xtaci/kcp-go/v5`'s `NewAESBlockCrypt`, matching `backend/shared/transport/crypto.go` byte for byte, down to a shared HKDF domain-separation string (`rpg-mmo/transport/kcp/aes-256`). AES-256, CFB mode, kcp-go's fixed IV, a 16-byte random per-packet nonce ahead of the plaintext to make the first ciphertext block differ, and a CRC32 inside the encryption. The key comes from one environment variable, used verbatim at 64 hex chars and stretched with HKDF-SHA256 otherwise. A peer with the wrong key decrypts to noise, fails the CRC, and never forms a session — fail-closed, asserted by tests on both sides.

That is real, it is symmetric across the Go and C# implementations, and it should not be described as absent.

### The four things it is not

1. **It is off by default, twice over.** *(Half superseded by ADR-32: the gameplay transport is now always KCP, so the first half below no longer holds; the key still defaults to empty.)* The transport default is `tcp`, not `kcp` (`GameServer/Program.cs`, `--transport`), and TCP has no encryption path at all. Independently, the key variable defaults to `""`, and empty means plaintext. So the shipped default configuration carries gameplay traffic in the clear on both counts, and nothing reports that it is doing so.
2. **A pre-shared key is not a session key.** Every client shares one static key, so it is a secret that ships inside the game binary. It resists a passive observer on the network path. It does not resist a *player*, who has the key by construction. There is no per-session key exchange, no forward secrecy, and no rotation story: changing the key is a simultaneous redeploy of every server and every client.
3. **There is no negotiation and no key id.** The class says so itself. That is a deliberate and defensible choice — it removes the downgrade attack that negotiation invites — but it means a key rotation is a hard cutover, not a rollout, and it interacts directly with the protocol-versioning gap being closed separately.
4. **CFB with a CRC32 is confidentiality, not authentication.** CFB is malleable and CRC32 is linear. The construction is inherited from kcp-go and compatibility with it is the reason to keep it; it is not a modern AEAD and should not be described as one. Anyone reasoning about an *active* attacker, as opposed to an eavesdropper, must not treat the CRC as a MAC.

### Why this is deferred rather than fixed

Every environment this system currently runs in is localhost or LAN: dev on the box, staging on `k3d-rpg-stg`. There is no public hop to protect yet, and ADR-15/16 record that the hosting shape above dev is not settled. Choosing an AEAD, a key-exchange, and a rotation story before knowing the deployment shape means choosing them twice.

Deferral is also cheap to reverse *and* expensive to get wrong: this is the one gap on the list where a plausible-looking implementation that is subtly weak is worse than the honest plaintext default, because it moves the system from "known unprotected" to "believed protected".

### What must happen before it is accepted, in order

1. **A threat model, written down.** Passive network observer, active on-path attacker, and a malicious *player* are three different adversaries and the current design answers only the first. The third is the one a game actually faces, and no transport encryption addresses it — that is server-authority's job, which ADR-10 already assigns.
2. **Stop defaulting to silence.** Independent of any crypto decision, the server should report its transport and whether a key is in force, at startup and in metrics. A deployment that believes it is encrypted and is not is the failure this repository keeps documenting under a different name. **This step is worth doing on its own merits and does not wait for the rest of this ADR.**
3. **Then** choose the construction, against the deployment shape ADR-15/16 settle — and prefer a vetted implementation over anything hand-rolled. Note the constraint from the client side: a UPM package cannot declare a scoped registry, so any library must be source-only or a vendored assembly that survives Unity IL2CPP as well as NativeAOT on the server.

### Decision

None. This ADR is a record, not a change. Nothing in the code moves on it.

---

## ADR-22 — Transport crypto: ChaCha20-Poly1305 over an authenticated X25519 exchange, with the nonce as the replay counter

**Status:** accepted 2026-09-10 as the target model, and **implemented on the server and in the Go clients** — the C# game server (`GameServer/Net/Sealed`), the Go implementation (`backend/shared/sealed`) and the Go load/smoke harnesses all speak it, with published RFC vectors and a shared cross-implementation vector pinning the bytes between them. **It is now the default**: `GAMESERVER_SEALED` defaults to `require`, so a stock server encrypts the gameplay hop and refuses every client that cannot seal. The Unity client half is written but not yet on the release cadence, which is why the local compose stack pins the flag off (see `backend/deploy/docker-compose.yml`). Normative wire format: `backend/docs/SEALED-FRAMING.md`.

Supersedes the deferral in ADR-21 and supersedes the key-derivation scheme merged in #288, which is retained for the parts of it that carry forward.

### The model

```
X25519 ephemeral exchange, authenticated by the join token
        |
        v
HKDF-SHA256( ikm  = X25519(eph_priv, peer_pub) ‖ bind
             salt = jti
             info = "cuvara/session/v1" )
        |
        v
ChaCha20-Poly1305 per frame, nonce = monotonic sequence number
        |
        v
receiver rejects nonce <= highest seen  ->  replay protection
```

Where `bind` is material only a holder of `JOIN_TOKEN_SECRET` can produce.

### Why each piece, and what it is not there for

**None of this reduces cheating.** A cheater is a legitimate player holding the client, the session and any key inside it. This defends against a third party on the network path. The anti-cheat work is A1-A6 in `ROADMAP-SECURITY.md` §1. Anyone reading this ADR as an anti-cheat measure has misread it.

**ChaCha20-Poly1305, not AES-GCM.** An AEAD rather than a cipher plus a MAC, so there is no encrypt-then-MAC ordering to get wrong, no "the MAC must cover the nonce" to forget, and no constant-time comparison to botch — the failure modes an earlier draft of the roadmap accepted when it recommended AES-CTR + HMAC. ChaCha20 is also designed to be fast **without** hardware AES, which is exactly the platform that lacks it (see the measurement below).

**X25519, not derivation from a long-term secret.** #288 derived the session key as `HKDF(JOIN_TOKEN_SECRET, jti)`. That has no forward secrecy: the key is a pure function of a long-term secret and a `jti` that travels in the clear, so **anyone who later obtains `JOIN_TOKEN_SECRET` decrypts every recorded past session**. A DH exchange removes that, and removes the gateway-hop key delivery ADR-21 and #288 both had to record as a limitation.

**The exchange MUST be authenticated, and echoing the token is not enough.** An unauthenticated X25519 on a plaintext hop is a clean man-in-the-middle: the attacker completes one exchange with each side and both ends see a perfectly healthy encrypted session, with nothing to observe. The binding must **prove possession of secret-derived material**, not merely present the token — an eavesdropper can read the token off the wire and replay it. This is the condition that makes the whole model safe; without it the model is worse than useless, because it produces confidence.

**The rule has a forward half, and stating only the backward half is incomplete.** "Reject any
nonce at or below the highest seen" says nothing about a large forward *jump*, which burns nonce
space and forces an early rekey. The exposure is bounded — a forged frame cannot advance the counter
because it will not authenticate, so only the genuine peer can do this, and only to itself — but the
rule must say so rather than leave it unstated. **Bound the forward jump.**

**Three conditions attach to choosing a bare counter**, because the ordering guarantee is *inherited
rather than owned*: the C# KCP is a hand-port and this rests on roughly ten lines of
`MoveRcvBufToQueue`.

1. **Assert the ordering contract, do not assume it.** Refuse to operate over a transport that does
   not declare ordered delivery, so a future QUIC-datagram or raw-UDP path **fails closed** instead
   of silently reusing nonces.
2. **Count rejections, do not merely perform them.** A replay validator that refuses silently is
   indistinguishable from one that is never exercised.
3. **Bound the forward jump**, per the paragraph above.

**The nonce is the sequence number, and that is two problems solved by one mechanism.** ChaCha20-Poly1305 authenticates each frame but does **not** stop a valid frame being replayed. With a per-session key, using a monotonic counter as the nonce and rejecting any nonce at or below the highest seen gives replay protection for free — and simultaneously removes nonce reuse, which is the catastrophic failure mode of this AEAD. A sliding window is needed only if the layer below can reorder; KCP delivers reliably and in order, but **the crypto layer must not depend on that** and should enforce its own ordering.

### What the client runtime actually provides — measured, not assumed

Run in a **built IL2CPP player** (Windows, `ManagedStrippingLevel.Minimal`), not the Editor, because Mono and IL2CPP use different class-library profiles (`unityjit` vs `unityaot`) and the Editor's answer does not transfer:

```
platform : WindowsPlayer
runtime  : Mono Unity IL2CPP

AesGcm                     : THREW PlatformNotSupportedException
ChaCha20Poly1305 (reflect) : TYPE ABSENT
HKDF (reflect)             : TYPE ABSENT
ECDiffieHellman (reflect)  : TYPE ABSENT
Aes (raw block)            : OK
HMACSHA256                 : OK
RandomNumberGenerator      : OK
```

`AesGcm` **compiles and then throws** — the type is in the reference assembly and the implementation is not. That is the worst available failure mode: it type-checks, so an implementation written against it passes review, passes compilation, passes CI, and fails on a device.

Measured on .NET 10.0.10 as well, because assuming the server side was the mistake that produced two of the superseded recommendations:

```
ChaCha20Poly1305           : OK -- round trip + rejects a tampered tag
HKDF                       : OK
X25519 via ECDiffieHellman : curve25519=no  X25519=no  Curve25519=no
X25519 native type         : absent from System.Security.Cryptography
```

| | Go | .NET 10 (measured) | Unity IL2CPP (measured) |
|---|---|---|---|
| ChaCha20-Poly1305 | `x/crypto`, already a dependency in 5 modules | **built in** | **absent** |
| X25519 | `x/crypto/curve25519`, same | **ABSENT** | **absent** |
| HKDF-SHA256 | built in | **built in** | **absent** — build from `HMACSHA256` |

**X25519 is missing from two of the three runtimes, not one.** That is worse than this ADR first assumed and it tightens the library requirement rather than loosening it: the client needs ChaCha20-Poly1305 **and** X25519, the .NET server needs X25519, and **the same pure-C# library should serve both** — solving two runtimes once. It must not be a native plugin, since a UPM package cannot declare a scoped registry and IL2CPP ships to platforms where a native binary is a per-platform build-matrix cost.

Go needs nothing vendored on any of the three. A UPM package cannot declare a scoped registry, so it must be source or a vendored assembly, and it must be verified in an IL2CPP **player build** — AOT can break generics, `unsafe` and `Span` in ways the Editor never shows.

### Alternatives rejected

**GameNetworkingSockets (Valve).** Genuinely good and battle-tested, with real per-session crypto. Rejected because adopting it replaces the transport rather than adding crypto to it: ~950 lines of Go transport, ~3 700 of C#, ~2 000 of Unity netcode, plus the delta encoder, id interning, golden vectors and the protocol-version handshake that sit on top. It is C++, so it needs native bindings for three runtimes and has no official Go support — and `backend/loadtest` is Go and speaks the game protocol directly, so adopting GNS **deletes the harness that performed this project's live acceptance runs**. Revisit only if a measured need appears (NAT punching, relay, or transport cost shown to be a bottleneck); the migration cost will not have grown.

**Hazel Networking.** C#-only, so no Go side at all, and its crypto story is thin — DTLS exists only in some forks. Strictly worse than GNS for the one thing being asked of it.

**Terminate TLS at the edge (ADR-21 option D).** Still the right answer for the gateway hop eventually, and still blocked on the hosting shape ADR-15/16 leave unsettled.

**Keeping AES-256-CFB and adding a MAC.** Rejected: CFB with a CRC32 is what exists today, the CRC is linear and is not a MAC, and bolting on an HMAC by hand reintroduces every composition error an AEAD removes.

### Decisions

1. **Target model is as above**: ChaCha20-Poly1305 over an authenticated X25519 exchange, HKDF-SHA256 for derivation, nonce-as-sequence for replay protection.
2. **The DH exchange must be authenticated by proof of possession of `JOIN_TOKEN_SECRET`-derived material.** An implementation that merely echoes the join token is rejected at review.
3. **No negotiation and no fallback.** "Client did not present a key" means *no session*, never *plaintext session*. A negotiable path is a downgrade attack. `KcpCrypto` already fails closed; match it.
4. **Standard implementations only.** No hand-written cipher, MAC or curve on any side.
5. **Cross-implementation test vectors are a deliverable, not an afterthought.** Each side generates, the other two decrypt and confirm. An implementation that is subtly wrong still round-trips against itself and reports no error anywhere.
6. **`EnterWorldResponse.session_key` (field 5) is reserved, not reused**, once X25519 makes it dead weight. Reusing a field number is how two versions silently disagree about what a byte means.
7. **The key is never printable**, enforced by a redacting type rather than by discipline — as shipped in #288 and to be carried forward. The realistic leak is a struct handed to a formatter by code that did not know it held a secret.
8. **This does not ship until the gateway hop is also confidential.** Until then the model's guarantees are bounded by a plaintext hop, and saying otherwise would produce exactly the *believed protected* state ADR-21 was written to prevent.

### What is carried forward from #288

The redacting key type, the no-fallback rule, the shared cross-implementation vector and the `jti` plumbing all survive. What is superseded is only the derivation itself.

### Open, and to be closed before implementation

- ~~X25519 availability on .NET 10~~ — **CLOSED, measured: absent.** `ECDiffieHellman` rejects `curve25519`, `X25519` and `Curve25519` as friendly names, and no X25519 type exists in `System.Security.Cryptography`. The server must vendor it too.
- ~~Which pure-C# library~~ — **CLOSED: `BouncyCastle.Cryptography` 2.7.0**, and it is the only
  candidate that provides X25519 at all. `NaCl.Core` 2.2.0 is an excellent AEAD in 33 KB and has
  **no curve**, so the lightweight two-library route dies on X25519 rather than on the cipher.
  Verified against RFC 8439 §2.8.2, RFC 7748 §6.1 in both directions, and RFC 5869 A.1, plus
  cross-checked against Go `x/crypto` over a real exchange with random keys — and then run **in a
  built Windows IL2CPP player at both `Minimal` and `High` stripping**:

  ```
  [PASS] ChaCha20-Poly1305 (RFC 8439 s2.8.2)   [PASS] rejects a tampered tag
  [PASS] X25519 (RFC 7748 s6.1)                [PASS] HKDF-SHA256 (RFC 5869 A.1)
  [PASS] key generation uses a working RNG
  Minimal and High produced identical output.
  ```

  The `High` run is not ceremony: a third-party report describes an **Android** IL2CPP CIL-Linker
  failure on BouncyCastle 2.x, and only a `High` build exercises the linker question at all. It did
  not reproduce here with the `link.xml` in the survey. **That result is Windows; the Android report
  is not disproved by it** and should be confirmed on a device before shipping to Android.

  Cost, stated because it is real: **4.7 MB and 2 350 public types** in a package that has almost no
  dependencies today, and IL2CPP converts to C++ every type the linker keeps.

- ~~Whether KCP's ordering removes the need for a sliding window~~ — **CLOSED: it does. Use a strict
  counter, no window**, subject to the three conditions below. Measured with real `tc netem`
  impairment on **both** transports: **zero inversions and zero duplicate frames across 22 374
  frames**, under clean, `reorder 30%`, `loss 10%`, and a hostile `reorder 25% + loss 8% +
  duplicate 5%` mix, plus a 20-player run and a reconnect. Duplicated *datagrams* never became
  duplicated *frames* — both stacks discard them below the decode — and `ReadLoopAsync` is strictly
  serial per connection, so there is no concurrency at the decode layer to reintroduce disorder.

  **The recommendation does not rest on the number.** Zero measured is not zero possible, and the
  deciding argument is the failure mode: **a strict counter that is wrong breaks the session loudly
  and the client notices immediately; a window that is wrong accepts a frame it should have refused
  — a silent replay.** In a layer whose entire job is refusing things, take the mechanism that fails
  loudly.

---

## ADR-23 — The gateway hop gets TLS, not a second sealed handshake; and the credential it exposes leaks one hop earlier

**Status:** accepted 2026-09-10; **ON for dev from 2026-09-13 and for staging from 2026-09-24** (a self-signed pair of its own, pinned — decided because there is no domain for a CA-issued certificate yet; revisit with the VPS, #425); still OFF for production, which is a per-cluster decision rather than a manifest edit now. The gateway terminates TLS in process behind `GATEWAY_TLS_CERT`/`GATEWAY_TLS_KEY`, and those two env vars read from an **optional ConfigMap key** so one cluster can have it on while another does not -- the manifest is applied unchanged to dev and staging, and a literal path there would turn TLS on for both at once while the cluster without the Secret failed to start. **Measured on `k3d-rpg-dev` 2026-09-13**: the gateway logs `tls:true,encrypted:true,authenticated:true`, `openssl s_client` negotiates TLSv1.3, a pinned smoke run reaches `SMOKE=PASS` with `sealed=true` on the gameplay hop, a **different valid self-signed certificate is refused by name**, and an unpinned client gets `read length: EOF` -- the closed socket this ADR predicted, which names nothing. The asymmetry is the point: a wrong pin explains itself, a missing one cannot, which is why `verify.sh` now reads whether TLS is on from the CLUSTER and fails when the two disagree. The client half shipped in netcode v0.36.0. What is still undecided is **production**: a pin shipped in a player build makes rotation an app-store release, so production waits for a hostname and a trusted certificate.

Follows ADR-22, which sealed the **gameplay** hop and whose decision 8 says the model "does not ship until the gateway hop is also confidential". This ADR is that work, and it changes what "that work" means.

### 1. What was measured, and the measurement that was missing

The 2026-09-10 two-hop tap recorded in `ROADMAP-SECURITY.md` was **reproduced and is correct**. A byte-logging TCP relay was placed on both hops of a fully sealed session and every JWT crossing either hop in the clear was decoded with no key:

| hop | credential | lifetime | single-use | reproduced |
|---|---|---|---|---|
| gateway | auth token | 3600 s | no | ✅ |
| gateway | join token | 30 s | yes | ✅ |
| gameplay | join token (same `jti`) | 30 s | yes | ✅ |

All four columns now have an executable form. `integration_test/hop_confidentiality_tap_test.go` taps both hops at once and reads the credentials out of the recording; the "single-use" column, which a tap cannot show, is measured by **replaying each captured credential from a fresh connection** — the auth token is accepted twice and mints a fresh join token on the second use; the join token is refused on replay by `JtiTracker`.

**But the tap was pointed at the wrong end of the path.** The auth token does not originate on the gateway hop. It is *minted* one hop earlier, by Nakama's `gateway_token` RPC, and delivered to the client over **plain HTTP**. That hop was never tapped. It has been now, against the live dev stack:

| hop | protocol | credentials readable in the clear |
|---|---|---|
| **client → Nakama (meta)** | **HTTP/1.1, no TLS** | **Nakama session token (2 h, reusable, mints gateway auth tokens on demand)**; Nakama refresh token (1 h); **the gateway auth token itself (1 h)**; the Nakama server key, as HTTP Basic |
| client → gateway | raw TCP + protobuf | gateway auth token (1 h, reusable); join token (30 s) |
| client → game server | raw TCP + protobuf | join token (30 s) — sent before the seal exists; everything after is ChaCha20-Poly1305 (ADR-22) |

`docker-compose.yml` starts Nakama with no `--socket.ssl_certificate`, `NAKAMA_URL` is `http://` in compose and in the load harness, and `deploy/k8s/data/nakama.yaml` exposes port 7350 with no Ingress and no TLS. There is no environment in which this hop is encrypted today.

**This inverts the conclusion the task was framed on.** Sealing the gateway hop while the meta hop is plaintext is precisely the error `ROADMAP-SECURITY.md` already caught once for the join token: *the same credential crosses an unprotected hop first, so closing the second hop leaves the value it was protecting already spent.* An attacker positioned to read the gateway hop is on the client's network path, and the meta hop is on the same path. Worse, the meta hop carries a **strictly more valuable** credential than the one the whole exercise is about: a two-hour Nakama session token that mints one-hour gateway auth tokens for as long as it lives. Capturing the auth token wins an hour; capturing the session token wins two hours *and* renewal.

**A note on the instrument, because it was wrong first.** The first Nakama capture found no gateway auth token and it would have been easy to report that as good news. The token was there; the response was **gzip-encoded**, and a byte scan for `eyJ...` cannot see through gzip. Compression is not confidentiality — the finding was an artefact of the tap, not a property of the hop — and re-running with `Accept-Encoding` suppressed showed all four credentials. Any future tap on an HTTP hop must account for content coding, and a real Unity client sends `Accept-Encoding: gzip` too.

### 2. Why "reuse the sealed machinery" is more expensive than it looks

The gameplay-hop handshake anchors on the join token's `jti` plus `JOIN_TOKEN_SECRET`: the server proves possession of secret-derived material, and the client is authenticated by the token. **On the gateway hop none of that exists at connect time.** The client holds only its Nakama auth JWT, which is a *client* credential and cannot authenticate the *gateway* to the client. There is no shared secret a shipped player may carry — that is the pre-shared-key mistake ADR-21 records and ADR-22 supersedes.

Three costs that are not visible from "we already have `shared/sealed`":

1. **The Go server half of the sealed handshake does not exist.** `backend/shared/sealed` is a *client* implementation plus primitives. `RunClientHandshake` exists; there is no `RunServerHandshake`, and `ValidateClientHello` is called from nowhere in the repository, not even a test. The only server half ever written is C# (`GameServer/Net/Sealed/SealedHandshakeServer.cs`). Sealing the gateway hop means writing a **new server half of a security protocol, in a language where it has never been written**, and the failure mode of getting it subtly wrong is a session that round-trips perfectly and protects nothing.
2. **`Transcript` refuses an empty `jti`, and the gateway hop has no `jti`.** A new anchor has to be invented, which means a second transcript shape inside a protocol whose entire safety argument is that both peers agree on one byte layout.
3. **`messages.Decode` fuses the length prefix and the body decode**, and sealing has to happen between them. The gateway's read path (`connection.go:484`) and write path (`connection.go:535`) both have to be split.

Against that, wrapping the listener in TLS is `tls.NewListener` around the `net.Listener` that `transport.Listen` already returns. **No framing change at all.**

### 3. Options, with what each does not buy

#### Option A — unauthenticated ephemeral X25519 on the gateway hop

Reuse the sealed exchange with no binding, the way `ClientHandshakeConfig` already permits by leaving `JoinTokenSecret` empty (`BindingVerified=false`).

- **Buys:** closes the *passive* capture that was measured on the gateway hop. Composes with anything better later.
- **Does not buy:** any MITM protection — an active attacker completes one exchange with each side and both ends see a healthy encrypted session. Nothing on the meta hop.
- **Cost:** items 1–3 above, plus client work.
- **The hidden cost, and it is the reason to reject rather than defer.** On the gameplay hop `BindingVerified=false` is honest reporting of a *degraded* case: the verified case exists, the load harness runs it, and a shipped client that cannot check is told so. On the gateway hop there would be **no verified case, ever** — the field would report a distinction that does not exist. That permanently installs an unauthenticated mode inside a protocol whose ADR-22 decision 3 is "no negotiation and no fallback", and it converts an honest instrument into a decorative one. A boolean that is always false is worse than no boolean, because the next reader assumes the true case is reachable.

#### Option B — pinned gateway identity key

- **Buys:** real MITM protection on the gateway hop, with no CA.
- **Does not buy:** anything on the meta hop. Nakama is a third-party binary; no bespoke key of ours goes in front of it.
- **Cost:** key distribution and rotation, shipped in a built player.
- **The hidden cost:** pinning makes rotation a client release. A compromised or lost gateway key is then repaired at **app-store review latency — days — not deploy latency**, and until then every installed client either fails closed (an outage) or falls back (a downgrade attack). This is ADR-21's complaint about the pre-shared key reappearing in a new place with a better cipher, and the PSK at least did not require a store submission to fix.

#### Option C — TLS on the gateway hop

- **Buys:** confidentiality *and* authentication with a real CA, no key in the player, standard rotation, a standard implementation (ADR-22 decision 4), and it is the mechanism the gateway's own posture warning has been recommending on every boot since the posture work landed. Uniquely among the options, **the identical mechanism closes the meta hop**, which carries the more valuable credential and where no bespoke protocol is available.
- **Does not buy:** anything against a malicious *player* — see ADR-22, this is not anti-cheat. Nothing on the gameplay hop, which is already sealed and stays sealed: game servers are Agones-allocated pods reached by ephemeral address, and putting a CA-issued certificate in front of each is a problem TLS does not solve for us.
- **Cost:** certificates, a DNS name, renewal, and the client must speak TLS. `SslStream` under IL2CPP is **not verified** — it is the go/no-go for this option and it is the same shape of risk that `AesGcm` turned out to be in ADR-22, so it must be tested in a **player build**, not the Editor.
- **The hidden cost, stated because it is the one that decides where the terminator goes.** TLS *terminated at an edge* is confidential **to the edge, not to the gateway**: everything past the terminator is plaintext on the pod network, so an edge terminator moves the trust boundary rather than removing it. On the single-node k3d dev and staging boxes the terminator and the gateway are the same host, so an edge-terminated deployment there would buy **nothing at all** while reporting itself as encrypted — the "believed protected" state ADR-21 exists to prevent. **This is why the implementation terminates TLS in the gateway process itself** rather than recommending an ingress: it is the only placement whose guarantee does not depend on a hosting shape ADR-15/16 have not settled. An external terminator remains compatible and can be added in front later.

#### Option D — shorten and single-use the auth token instead of hiding it

Reduce `constants.SessionTTL` and give the gateway auth token a `jti` consumed once, mirroring the join token.

- **Buys:** reduces the auth token from "one hour, reusable" to the join token's class on **every hop at once**, including the meta hop, with no protocol change, no client crypto and no ops change.
- **Does not buy:** confidentiality. User ids, map ids and the flow stay readable. It reduces the value of one captured item; it encrypts nothing.
- **Cost:** the client must fetch a token per gateway connection, so **every reconnect becomes a Nakama round trip — at exactly the moment the network is bad**. It also converts a Nakama outage from "connected players are fine" into "any reconnect fails", which is a worse availability posture than the one it improves on.
- **And it misses the worst credential.** `constants.SessionTTL` is the gateway auth token's lifetime *and* the Redis session key TTL (`gateway/session/manager.go:73,117,141`) — two independent meanings on one constant, so shortening it shortens the session record too. Meanwhile the **two-hour Nakama session token** is set by Nakama's own `--session.token_expiry_sec` and is untouched by any of this.

### 4. Decisions

1. **Do not build a second sealed handshake for the gateway hop.** Option A is rejected on the always-false-`BindingVerified` argument above, not merely on cost. Option B is parked; revisit only if TLS is shown impossible on a target platform.
2. **The gateway hop gets TLS, terminated in the gateway process**, behind `GATEWAY_TLS_CERT` / `GATEWAY_TLS_KEY`. Unset means plaintext and is the default, matching how `GAMESERVER_SEALED` was rolled out. Every deploy path pins the default explicitly.
3. **There is no negotiation.** A listener with a certificate configured serves TLS only; it does not accept a plaintext client and does not sniff. ADR-22 decision 3 applies unchanged — a protocol that can be talked down to cleartext will be.
4. **The meta hop is in scope and is the higher-value half.** It is not fixed by this change and must not be described as fixed by it. It is an ops change — Nakama's own `--socket.ssl_certificate`, or a terminator in front — and it is tracked as the blocking item in `ROADMAP-SECURITY.md`. **Turning the gateway flag on while the meta hop is plaintext buys materially less than it appears to**, and the posture reporting says so at boot rather than leaving it to be inferred.
5. **`TransportPosture.Authenticated` becomes reachable.** It has been hard-coded `false` with a comment saying so, precisely so that its becoming true is visible in a diff. TLS is the configuration that makes it true, and it is now computed rather than pinned.
6. **The tap is a committed instrument, not a one-off.** `integration_test/hop_confidentiality_tap_test.go` is the acceptance mechanism for this ADR and for any future claim about what crosses a hop. A green unit suite is not acceptance; the before/after pair from this tap is.
7. **The Unity client needs two things, in the other repo:** TLS on the gateway connection (`SslStream` or equivalent, verified in an IL2CPP **player build**, with certificate validation *on* — a client that accepts any certificate has Option A's guarantee with Option C's cost), and `https://` for the Nakama base URL. Neither is written.

### What this ADR does not claim

- It does not claim the gateway hop is confidential today. The flag defaults off and no deployment sets it.
- It does not claim the measured exposure is closed. Two of the three hops remain plaintext in every environment that exists, and the one this ADR addresses cannot be turned on until the client speaks TLS.
- It does not reduce cheating. See ADR-22 and `ROADMAP-SECURITY.md` §0.

---

## ADR-24 — The meta hop gets Nakama's own TLS, but the credential worth stealing there is a default-valued static key, not a token

**Status:** accepted 2026-09-10. **Implemented behind a flag that defaults off** (`NAKAMA_TLS_CERT` / `NAKAMA_TLS_KEY`), plus a **CD gate on the two Nakama static keys**, which is the higher-value half and is the reason this ADR is not simply "ADR-23 again on another port".

**Updated 2026-09-24: ON for dev (2026-09-13) and staging (2026-09-24), each with its own pinned self-signed pair; OFF for production until it has a host (#425).** Enabling it on staging surfaced two procedure gaps, both fixed: Nakama must be restarted after the opt-in (a ConfigMap change does not restart a pod), and the verification suite read the gateway pin from dev's run directory rather than from the target cluster.

**Updated 2026-09-13: the two blockers measured on 2026-09-12 are closed, and the flag still defaults off.** Turning it on used to be impossible rather than merely undone — the k8s probes broke the pod and the Unity client refused the certificate. Both now have answers (§8), both sides pin instead of skipping verification, and the remaining work is a deploy, not code. Decision 4 changed shape as a result and is rewritten below rather than deleted: the rule (*no `InsecureSkipVerify`, anywhere, including dev*) is unchanged; what changed is that dev no longer has to choose between that and plaintext, because pinning now reaches a self-signed Nakama from both clients of the hop.

Follows [ADR-23](#adr-23--the-gateway-hop-gets-tls-not-a-second-sealed-handshake-and-the-credential-it-exposes-leaks-one-hop-earlier), which closed the gateway hop and named this hop as the blocking item.

### 1. What actually crosses the meta hop

The earlier measurement scanned two REST calls and found four credentials. A tap exercising **everything a client does on that port** — auth, RPCs, account reads, session refresh, and the realtime WebSocket — finds more. Measured 2026-09-10 against the live dev stack, `Accept-Encoding` suppressed *and* every gzip member inflated before scanning:

| what | where | lifetime | notes |
|---|---|---|---|
| Nakama session token | response body, **and the WebSocket URL** | 7200 s | mints gateway auth tokens on demand |
| Nakama refresh token | response body | 3600 s | mints new session tokens |
| gateway auth token | response body | 3600 s | the ADR-23 credential |
| re-issued session + refresh pair | session refresh response | 7200 s / 3600 s | **every refresh re-exposes both** |
| `NAKAMA_SERVER_KEY` | `Authorization: Basic` | **never expires** | static, in every client build |
| `runtime.http_key` | **URL query string** | **never expires** | static, server-only RPCs |

**Two things here were not previously recorded.**

**The realtime WebSocket.** Nakama serves `/ws` on the same port; it upgrades (`101 Switching Protocols`) and takes the session token **in the query string**. Everything Nakama-realtime — chat, presence, party, notifications — rides it. A query-string credential is worse than a header one *even after TLS*, because it lands in access logs, proxy logs and referrers; TLS protects the wire, not the log. Nothing in this repo opens one, but the Unity client is the consumer of exactly those features.

**Session refresh re-exposes.** A refresh returns a fresh session *and* refresh token on the same plaintext hop, so the exposure repeats for as long as the client runs rather than being a single login-time window.

*Instrument caveat, again.* The first run of this tap reported **three** distinct JWTs where five were predicted. That was not a clean result: Nakama's `exp` has second granularity, so a refresh issued in the same second returns a **byte-identical** token and the distinct-count silently under-reports. A 2 s sleep produced five, with lifetimes of `2h0m2s`/`1h0m2s` — the offset is the sleep, which is what confirms it. The count disagreeing with a written-down prediction is the only reason it was caught.

### 2. The finding that outranks confidentiality

**Both Nakama static keys are at their published defaults, and both authenticate.** Verified with wrong-key controls rather than inferred from a status code:

```
reward_kill, no key            -> 401 "Auth token or HTTP key required"
reward_kill, WRONG http_key    -> 401 "HTTP key invalid"
reward_kill, DEFAULT http_key  -> 400 "user_id is required"   <- PASSED AUTH
device auth, server_key=defaultkey -> 200      device auth, wrong key -> 401
```

`defaulthttpkey` reaches the handler for `reward_kill` and `submit_kill` — the **server-only reward-granting and leaderboard-submission RPCs**. `defaultkey` mints accounts and sessions.

**And it is not just the dev box: `cd.yml` never writes `NAKAMA_HTTP_KEY` at all.** It writes `NAKAMA_SERVER_KEY=${NAKAMA_SERVER_KEY:-defaultkey}` (from a secret, defaulting) and no `NAKAMA_HTTP_KEY` line. `deploy/.env` is regenerated **wholesale** on every deploy, so the name is absent from the file, and compose's `${NAKAMA_HTTP_KEY:-defaulthttpkey}` resolves to the default **in every environment CD deploys** — for the Nakama flag and for the game server's client env alike. It fails **open and silently**: rewards flow, nothing warns except a Nakama startup line nobody reads.

**This is why the framing needed adjusting.** Encrypting this hop defends the *path*. It does nothing about an attacker who simply connects to the port — published on `0.0.0.0` in compose — and presents a key from the Nakama documentation. Shipping TLS alone here would close the window while the door stays unlocked, and would do it in a way that reads, in every dashboard and boot log, as "the meta hop is now secure".

**So: the keys first, then TLS.** Both are in this change; the ordering matters only in that the key gate must not be described as a nice-to-have alongside it.

### 3. There is a second hop on this port, and it is ours

The tap covered client → Nakama. Checked, rather than scoped out:

- **Gateway → Nakama: does not exist.** No HTTP client, no URL, no `NAKAMA_*` config anywhere in `backend/gateway/`. Its only tie is the shared HS256 secret, verified locally. `gateway/CLAUDE.md`'s claim is accurate.
- **The `nakama.so` plugin makes no outbound calls at all.** Inbound handlers only.
- **The C# game server → Nakama is real, and it is on this hop.** `GameServer/Nakama/NakamaClient.cs:112` and `:204` build `{_baseUrl}/v2/rpc/...?http_key={_httpKey}` and POST it. So the reward path puts a never-expiring static key in a URL over plain HTTP, on the same port and the same network as the session tokens. **It exists in compose only** — `k8s/app/50-fleet-map.yaml` sets no `NAKAMA_URL`, so under Agones the game server does not call Nakama and the reward path is silently inert there. That asymmetry is a separate problem and is recorded, not fixed here.

**Consequence for this change:** turning Nakama TLS on *requires* `NAKAMA_URL` to become `https://` for the game server too, or the reward path breaks. The two move together, which is why the flag is one setting and not two.

### 4. Nakama's own TLS: measured, including what it does NOT cover

`--socket.ssl_certificate` / `--socket.ssl_private_key` on `heroiclabs/nakama:3.40.0`, measured from a helper container against every listener:

| port | plaintext | TLS | covered? |
|---|---|---|---|
| 7350 client API **and `/ws`** | `400` (refused) | `200` | **yes, and TLS-only — no plaintext fallback** |
| 7351 console | **`200`** | fails | **no** |
| 9100 metrics | **`200`** | fails | **no** |

`/ws` over `wss` reaches the auth layer (`401` on a bogus token); over `ws` it is refused. So the WebSocket **is** covered, which is the part that mattered most.

**The flag's name is accurate and its scope is narrower than "Nakama now has TLS."** It is the *socket* listener only. In compose all four ports publish on `0.0.0.0`, so an operator who enables it gets a TLS client port and a **plaintext console on 0.0.0.0** — with a real password — plus plaintext metrics. Anyone reading "SSL mode enabled" as "Nakama is encrypted" would be wrong in the direction that matters.

**Nakama upstream explicitly discourages this option**, and says so at startup:

```
WARNING: enabling direct SSL termination is not recommended,
use an SSL-capable proxy or load balancer for production!
INFO  SSL mode enabled
```

That warning is a real cost and is not dismissed below.

### 5. Options

#### Option A — Nakama's own TLS (`--socket.ssl_certificate`) — **taken**

- **Buys:** the client port and the WebSocket, TLS-only with no plaintext fallback, which matches ADR-22 decision 3 without us having to enforce it. No new component. ADR-23's in-process argument applies unchanged: on a single-node box a terminator and Nakama are the same host, so an edge terminator would report itself encrypted while buying nothing.
- **Does not buy:** the console or metrics ports; anything about the default keys; anything about credentials in URLs surviving into logs.
- **Cost, named:** **upstream recommends against it.** The honest reading is that the recommendation targets production fleets where a proxy is terminating anyway and Nakama's TLS stack is less exercised than a proxy's — not a correctness claim. We take it *because the alternative buys nothing in the only shapes we currently run*, and this ADR records that the moment a real edge exists, Option B is correct and this flag should go off.

#### Option B — a reverse proxy in front of Nakama

- **Buys:** what upstream recommends; can cover console and metrics too; standard certificate tooling.
- **Does not buy:** anything on a single-node box, where it terminates on the same host it protects — ADR-23's hidden cost, unchanged.
- **Cost:** a new component in a deploy path that is `DEPLOY_MODE=containers` and has no edge. Correct later; premature now.

#### Option C — rotate the keys and leave the hop plaintext

- **Buys:** removes the actual authentication bypass, for the price of two environment variables. This is the cheapest security win available anywhere in the system right now.
- **Does not buy:** confidentiality. Every token above stays readable.
- **Verdict: not an alternative to A — a prerequisite.** Doing A without C ships a misleading posture; doing C without A leaves the measured exposure. Both.

#### Option D — move credentials out of URLs

Considered and **rejected as not ours to make.** Nakama's WebSocket takes the token as a query parameter and `runtime.http_key` is query-only; both are upstream API shapes. We cannot fix them without forking Nakama or proxying it. **Recorded so it is not re-proposed as an oversight**, and because it is the one exposure TLS genuinely does not close: after TLS, those credentials still land in Nakama's own access logs.

### 6. Decisions

1. **Nakama terminates TLS itself**, behind `NAKAMA_TLS_CERT` / `NAKAMA_TLS_KEY`, **defaulting off**, pinned explicitly at every deploy path. Setting exactly one is a deploy failure, not a fall back to plaintext.
2. **`NAKAMA_URL` moves to `https://` in the same change** wherever the flag is on, because `NakamaClient.cs` is a second consumer of this hop and would otherwise break silently.
3. **CD fails the deploy when either Nakama static key is missing or left at its documented default.** `NAKAMA_HTTP_KEY` is now written at all, which it was not. This is the part of this ADR with the largest effect per line.
4. **No `InsecureSkipVerify`, on any side, in any environment — including dev.** A client that accepts any certificate has the passive-eavesdropper guarantee at the price of the authenticated one (ADR-23 on the gateway hop, unchanged). **A dev convenience that trains an `InsecureSkipVerify` into the client is a worse outcome than dev staying plaintext**, because the flag ships in a player and the plaintext does not.

   **Rewritten 2026-09-13.** This decision used to continue: *"Dev therefore runs the flag off rather than running it on with a self-signed certificate and a disabled check."* That conclusion was drawn from a false dichotomy — accept-anything or plaintext — and the third option was simply not built yet. It is now: **both consumers of this hop pin the certificate**, which is *stricter* than the public trust store, not looser, because an attacker must present that exact certificate rather than any certificate some CA will sign. The C# game server pins with `NAKAMA_TLS_PIN` (`GameServer/Nakama/NakamaTlsPin.cs`), the Unity player with `-cuvara-nakama-tls-cert` (`PinnedCertificateHandler`), and neither offers an accept-anything mode — the Unity handler refuses to construct with an empty pin, and the game server refuses to *start* when a pin is set against a plaintext `NAKAMA_URL`. So dev may now run the flag on with a self-signed certificate, and the rule this decision is actually about is untouched.
5. **The console and metrics ports are NOT covered and must not be described as covered.** They are separately exposed on `0.0.0.0` in compose. Tracked as a follow-up, named in `ROADMAP-SECURITY.md`; not fixed here, because binding them is a deploy-topology change with its own blast radius.
6. **The static keys' presence in the client binary is out of scope, with a reason.** `NAKAMA_SERVER_KEY` is architecturally a client credential — Nakama requires every client to present it — so it cannot be secret, and rotating it is a client release. Its value is therefore *bounded by what a client may do*, which is why the key that actually matters is `runtime.http_key`: that one is server-only, grants reward and leaderboard writes, and has no business being guessable. Decision 3 is aimed at it.
7. **Credentials in URLs survive TLS.** Stated in the posture text rather than left to be discovered.


### 8. Measured 2026-09-12/13: the two blockers, and what closed them

The flag worked the day it landed — `https://` answered 200, plain `http://` got 400 — and was still unusable, for two reasons that were nobody's code being missing.

#### 8.1 Nakama's own k8s probes broke, and every obvious fix is wrong

All three probes were `httpGet` with no `scheme`, which means HTTP, against `:7350` — the one port the flag converts to TLS. With TLS on they failed with `client sent an HTTP request to an HTTPS server` and the pod never became Ready; the rollout timed out with the container perfectly healthy.

There is no per-environment overlay to vary a probe in, so the fix had to be **one spec that works in both modes**. Four candidates, each rejected on a measurement:

| Candidate | Verdict |
|---|---|
| `scheme: HTTPS` on `:7350` | Correct with TLS on, **wrong with it off** — and off is the default at every deploy path. It trades a broken opt-in for a broken default. |
| exec `/nakama/nakama healthcheck` | **Nakama v3.40.0's healthcheck subcommand is `http.Get("http://localhost:" + port)`** — hardcoded plaintext, no TLS branch, no config lookup. It breaks under TLS exactly like the `httpGet` did, and forks a 200MB binary every 10s. This also means **compose's healthcheck had the same bug**, which nobody had recorded. |
| exec `curl` / `wget` | The image has neither. `heroiclabs/nakama:3.40.0` is Debian 12 with no `curl`, no `wget`, no `nc`, no `python3`, no `openssl` — measured inside the running pod. |
| `tcpSocket :7350` | Mode-independent, and answers a different question: *is something accepting connections*, not *is Nakama serving*. A probe that cannot tell a wedged Nakama from a healthy one is worse than the bug it replaces. |

**Taken: probe the metrics listener.** `:9100` is measured in §4 as *not covered* by `--socket.ssl_certificate`, so it is plain HTTP whether the flag is on or off. All three probes are now `httpGet { path: /, port: metrics }`, and compose's healthcheck is `/nakama/nakama healthcheck 9100` — the same trick, using the subcommand's port argument.

**What that gives up, stated rather than glossed:** `:9100` is a different `http.Server` in the same process than the client API, so the probes prove the *process* is alive and serving HTTP, not that the client-API mux still answers. The gap is narrow because the old target was narrow too — Nakama's `/healthcheck` is a static 200 (`{}` on the wire) that checks no dependency — so the only failure now missed is a wedge confined to the API mux while the metrics mux answers. A certificate the operator got wrong is **not** in that gap: Nakama cannot read it, exits, and the pod crash-loops visibly.

**OPEN ITEM — the wedged API mux, and the automatic restart this trade cost.**

The sentence above was first written as *"not a regression, because the old target checked nothing either"*. That is true of **dependency** checking and false of one thing that matters, and the correction belongs here rather than being re-derived by whoever hits it:

> The old liveness probe would have **restarted the pod** when the `:7350` server itself stopped answering — a dead accept loop, a wedged listener — because that is exactly what it hit. **The new one will not.** A narrow class of failure has lost its automatic recovery. That is a real cost of this fix, accepted because every alternative in the table above is worse, and it is not the same statement as "the dependency coverage is unchanged".

**And nothing else in the deployment closes it.** Checked, rather than assumed:

- The **C# game server is the only in-cluster consumer of `:7350`** — the gateway makes no Nakama call at all (§3), so gateway health says nothing about this.
- The game server's Nakama failures are **`LogWarning` only**: no counter, no gauge, nothing on `/metrics`. A wedge is log lines nobody is watching.
- **No alert rules exist anywhere in `deploy/monitoring/`** — one Prometheus scrape config and one Grafana dashboard, no alerting. Prometheus does scrape `nakama:9100`, so Nakama's own API request counters would flatline *visibly*, but only to someone already looking.
- `dev-up.sh`, `k8s/verify/lib/checks_flow.sh` and the smoketest all exercise the hop for real — **only at deploy time**, not continuously.

**So the first notice in steady state is a human**, when players cannot authenticate.

**CLOSED 2026-09-13, and the live failure came first.** This was written as "the cheapest close, named and deliberately not built here: a counter on the game server's Nakama call outcomes plus an alert on its failure rate". It is built, because the thing it describes happened the same day: turning the flag on in dev left one `Allocated` map GameServer running with the old plaintext `NAKAMA_URL` — Agones does not recreate an allocated GameServer on a fleet update, and env is fixed at pod creation — so **every reward RPC it made failed with `400 Client sent an HTTP request to an HTTPS server` while the game itself played perfectly**, as a `LogWarning` with nothing counting it. It was found by reading pod logs, which is this section's "first notice is a human", confirmed rather than predicted.

`gameserver_nakama_reward_outcomes_total{map_id,outcome}` now counts every answer to `reward_kills`, and `deploy/monitoring/alerts.yaml` is this repository's **first alert rule**. Three properties are deliberate and each has a reason a reader would otherwise have to reconstruct:

- **On the consumer's side, not Nakama's.** Nakama's own probes answer for `:9100` and structurally cannot see `:7350` be unreachable, untrusted or wedged. This counter records what happened when this process actually tried to use it, so it covers all three at once — including the API-mux wedge above, which arrives as a timeout.
- **`granted` is counted too.** The alert is a ratio; a failure counter with no denominator cannot tell "the hop is broken" from "nobody killed anything", and the second is the normal state of an idle map.
- **`too_large` is excluded from the failure side.** That outcome is the batcher splitting an oversized batch as designed, and folding it in would give the alert a routine background rate to hide in.

**What is still not closed:** the lost automatic restart above. Nothing kills a pod whose API mux has wedged; the alert says a human should look. That is a smaller gap than the one this section opened with, and it is still a gap.

#### 8.2 The Unity client refused the certificate, and `TlsOptions` does not reach this hop

Pointed at `https://`, the player failed every request with `Curl error 60: Cert verify failed. Certificate is not correctly signed by a trusted CA. UnityTls error code: 7`. That refusal is *correct*. The gateway hop's answer does not transfer: that hop is `SslStream` inside `TcpTransport`, where `TlsOptions.PinnedCertificate` pins an exact DER, while this hop goes through Nakama's SDK on `UnityWebRequestAdapter` — Unity's own HTTP stack, which pins only through a `CertificateHandler`.

**Taken: a pinning `CertificateHandler`, and a Nakama `IHttpAdapter` that installs it.** `UnityWebRequestAdapter` never sets `certificateHandler`, so the handler alone is not enough — the client ships its own `IHttpAdapter` (a copy of the stock adapter's behaviour plus the handler) and hands it to `new Client(...)`. `ValidateCertificate` compares the presented DER against the pinned DER byte for byte and returns false otherwise. **There is no accept-anything path**: the handler's constructor throws on an empty pin, `Matches` returns false for a null or empty pin, and nothing exposes a "trust all" flag to configuration.

**The refusal tests were checked by mutation, not only by passing.** Run in the Unity Editor on 2026-09-13: `total=10 passed=10 failed=0`. `Matches` was then mutated to return `true` unconditionally, which produced `passed=5 failed=5` — exactly the five refusal tests and no others. A pin that accepts everything is invisible to a test suite that only ever presents the right certificate, so this is the check that says the suite would notice.

**Two limits of `CertificateHandler`, recorded because they are not obvious:**

- **WebGL cannot use it.** The browser performs the TLS handshake, so Unity never calls `ValidateCertificate`. A WebGL player therefore needs a CA-issued certificate on this hop; pinning is not available to it and must not be claimed for it.
- **It pins the leaf only.** That is the intent — it is the same discipline as `TlsOptions` — but it means a certificate rotation is a client change, exactly as it is for the gateway hop.

The C# game server is the third consumer and has the same problem for the same reason, solved the same way: `NAKAMA_TLS_PIN` builds an `HttpClientHandler` whose `ServerCertificateCustomValidationCallback` compares `cert.RawData` to the pinned DER with `CryptographicOperations.FixedTimeEquals`. Setting it against a non-`https` `NAKAMA_URL` is a **startup refusal**, not a warning, on the same "set together or not at all" principle as the certificate pair itself.

---

### What this ADR does not claim

- It does not claim the meta hop is confidential today. The flag defaults off, and no deploy path sets it — what changed on 2026-09-13 is that turning it on is now a deploy rather than a blocked task (§8).
- It does not make Nakama's console or metrics ports confidential.
- It does not address the Nakama→Postgres hop, which specifies no `sslmode` in either deployment.
- It does not fix the compose/k8s asymmetry that makes the reward path inert under Agones.
- It does not reduce cheating. See ADR-22 and `ROADMAP-SECURITY.md` §0.

---

## ADR-25 — The game server proves its identity with an Ed25519 key it generates per pod; the client's trust in that key is the gateway hop's trust, not its own

**Status:** accepted 2026-09-12 as the target model; **BACKEND IMPLEMENTED 2026-09-13** — decisions 1, 2, 3, 4 and 5 ship on the game server, the registry, the gateway and the Go client half. **Decision 6 is implemented as a REPORTING contract and currently resolves to the weaker truth on every environment whose gateway hop is plaintext**, which is the honest outcome and not a gap: `sealed.ClientResult` splits `IdentityChecked` (a signature verified under the key we were given) from `IdentityKeyHopAuthenticated` (whether that key arrived over an authenticated hop), and only their conjunction is `IdentityVerified`. ADR-23's gateway TLS is off everywhere by default, so a passing smoke run over the plaintext gateway hop prints `identity_checked=true key_hop_authenticated=false server_identity_verified=false`. `key_hop_authenticated` is not hard-coded: the smoke test sets it to true when the gateway hop is TLS with the certificate pinned (`-gateway-tls-cert`), and a passing run then also prints `server_identity_verified=true` (PR #533). **Decision 8 is DONE and decision 7 is not**: nothing pins, by design; the Unity IL2CPP probe was run on 2026-09-13 and Ed25519 survives `High` stripping in a built Windows player — see decision 8 for the measurement and its exact scope. **The Unity client half shipped 2026-09-13** in `Cuvara/Netcode` v0.38.0-v0.38.2: `ServerIdentityVerifier` plus the plumbing that reads `server_public_key` off `enter_world_resp` and `server_signature` off the sealed hello, with `Verified` computed as the conjunction in one place. It closes the residual that ADR-22's sealed sessions left open and that `ROADMAP-SECURITY.md` step 5 names: every sealed session in dev and staging reports `binding_verified=false`, and no change to configuration can make it true. **That field is unchanged and still false**; the identity signature is the reachable replacement beside it, not a repair of it.

**What shipped, concretely.** `GameServer/Net/Sealed/ServerIdentity.cs` generates an Ed25519 keypair per pod at startup, in memory, with no configuration path that could supply one. `SealedHandshakeServer` signs `"cuvara/sealed-identity/v1" ‖ 0x00 ‖ transcript ‖ 0x00 ‖ identity_public` and sends it as `SealedServerHello.server_signature = 4`; **the transcript bytes did not change**, so ADR-22's vectors still reproduce, and the new signature has vectors of its own asserted independently by `shared/sealed/interop_test.go` and `GameServer.Tests/Net/ServerIdentityInteropTests.cs`. The public half travels as the Redis hash field `identity_key` (standard padded base64) and reaches the client at `EnterWorldResponse.server_public_key = 6`. `binding` keeps field 2 and its meaning; field 5 stays reserved.

Follows [ADR-22](#adr-22--transport-crypto-chacha20-poly1305-over-an-authenticated-x25519-exchange-with-the-nonce-as-the-replay-counter), which defined the binding, and [ADR-23](#adr-23--the-gateway-hop-gets-tls-not-a-second-sealed-handshake-and-the-credential-it-exposes-leaks-one-hop-earlier), which parked "Option B — pinned identity key" for the gateway hop. This is the same question on the *gameplay* hop, where the answer comes out differently because the peer being authenticated is an Agones pod rather than a stable service.

### 1. The residual, verified rather than restated

Four facts, each checked in the tree at `92f5fec`:

1. **The server always signs a binding over a transcript covering both ephemeral public keys.** `GameServer/Net/Sealed/SealedHandshakeServer.cs:105-112` builds `SealedHandshake.Transcript(jti, clientPublic, server.Public)` and puts `signer.Sign(transcript)` into `SealedServerHello.Binding`. The transcript bytes are `"cuvara/sealed-handshake/v1" ‖ 0x00 ‖ jti ‖ 0x00 ‖ client_public(32) ‖ server_public(32)` — `shared/sealed/handshake.go:75-87`, mirrored in the schema comment at `shared/proto/wire.proto:547-556`.
2. **The client verifies only when it holds a secret.** `shared/sealed/client.go:101-120`: `verified := false`, then `if cfg.JoinTokenSecret != ""` … `verified = true`. Empty means do not verify, and `ClientHandshakeConfig.JoinTokenSecret`'s own comment (`client.go:45-48`) says empty "is the correct configuration for a shipped client".
3. **The signature is a symmetric HMAC-SHA256.** `GameServer/Net/Sealed/SealedTranscriptSigner.cs:21-32` is `HMac(new Sha256Digest())` under `SealedCrypto.DeriveBindingKey(joinTokenSecret, jti)` — `SealedCrypto.cs:98-107`, an HKDF of `JOIN_TOKEN_SECRET` salted by the `jti`.
4. **`JOIN_TOKEN_SECRET` is the key the gateway mints join tokens with.** `shared/config/config.go:25-28` (`JoinTokenSecret` is "the HS256 secret … for the gateway -> game server join token"), read from the environment at `config.go:86`; `gateway/transfer/join_token.go:17-23` and `:28-37` sign with it.

**Therefore the binding cannot be handed to a client, and this is a protocol residual rather than a configuration gap.** A client able to *verify* a binding holds `JOIN_TOKEN_SECRET`, and a client holding `JOIN_TOKEN_SECRET` can *forge* a join token for any user against any server — strictly worse than the man in the middle the binding defends against. There is no setting, no secret-splitting and no deploy change that reaches `binding_verified=true` for a real player. The fix is a different primitive.

**What that costs today, stated in the direction that matters.** A sealed gameplay hop is confidential against a **passive** eavesdropper — the X25519 exchange provides that on its own — and offers **nothing** against an active one: an attacker who substitutes its own ephemeral key completes one exchange with each side and both ends see a healthy encrypted session (`shared/sealed/client.go:23-37`, `SealedHandshakeServer.cs:54-63`). "The gameplay hop is encrypted" must not be read as "the game server is authenticated". `deploy/k8s/app/50-fleet-map.yaml:171-172` pins `GAMESERVER_SEALED: "require"` for dev *and* staging, and `GAMESERVER_SEALED` defaults to `require` in code (`GameServer/Program.cs:63`), so this is the state of every session that exists.

**Only the load generator exercises the defence.** `loadtest/load/player.go:194` mints its own join token and `:283-315` verifies the binding with the same secret, recording the result in `SealedBindingVerified` (`player.go:46-49`). The integration suite does the same (`integration_test/sealed_session_e2e_test.go:241-275`). Every one of those peers holds the secret because it *is* the server side wearing a client costume. The smoketest, which receives its token from the real gateway like a player does, reports `binding_verified=false` (`ROADMAP-SECURITY.md`, step 5 table).

### 2. The shape of the peer decides most of this

The thing being authenticated is not a service. It is a Fleet replica:

- Its address is composed at scheduling time — port from the Agones status read, host from `GAMESERVER_ADVERTISE_HOST` — because `status.address` is the node address and is not dialable (ADR-16, and `deploy/k8s/app/50-fleet-map.yaml:185-188`).
- It registers **itself** into Redis after reporting Ready, and the gateway mints a join token only from that entry (ADR-16). `storage.ServerInfo` (`shared/storage/interfaces.go:38-45`) carries `ServerID`, `MapID`, `Addr`, `Transport`, `Capacity`, `PlayerCount` — and **no key field**.
- Its lifetime is a pod's. Scaling, a rollout or a crash replaces it, and ADR-18 already treats replacement as routine.

Two consequences fall straight out. **A long-lived key mounted into the pod is the worst-isolated secret we have** — the game server is the process most exposed to player-controlled input, and a fleet-wide key extracted from one pod impersonates the whole fleet until someone notices. And **a key that lives as long as the pod needs no rotation procedure at all**, because the Fleet is the rotation procedure.

### 3. How the client learns what to expect, and what that inherits

The gateway already tells the client where to go, and the client already trusts that answer for the address: `gateway/server/server.go:1151-1155` fills `EnterWorldResponse{ServerAddr, JoinToken, Transport}` from the registry lookup. An expected server public key riding in the same message adds no new trust relationship — it reuses the one the client is already forced to have, since an attacker who can rewrite `ServerAddr` already redirects the player wherever it likes.

**What it inherits must be stated plainly rather than left to be inferred.** The gateway hop is plaintext in every environment today. ADR-23's TLS is implemented and defaults off (`shared/config/config.go:33-36`), and it cannot be turned on without solving certificate distribution: on `k3d-rpg-dev` the gateway logged `"tls":true,"encrypted":true,"authenticated":true` and three Unity clients played through it **only because they were handed the certificate to pin** (`backend/deploy/CHANGELOG.md:17-28`, `ROADMAP-SECURITY.md` step 6). Unlike the sealed hop, a TLS mismatch there cannot name itself, so the escalate-on-refusal trick that made sealing work by default is unavailable.

So a key delivered over that hop is **exactly as trustworthy as that hop**, and today that is not very. An attacker positioned to man-in-the-middle the gameplay hop is on the client's network path, and the gateway hop is the same client on the same path: he substitutes the key in `enter_world_resp` and the signature he then forges verifies. **This ADR alone changes nothing for that attacker.** What it does is convert a break that is currently free into one that requires owning the gateway hop as well, and compose so that turning ADR-23's flag on closes both at once. That is worth doing, and it is not worth overstating — which is why decision 6 below refuses to let the client report success it has not earned.

### 4. Options

#### Option A — Ed25519 signature over the sealed transcript, per-pod key, public half delivered in `enter_world_resp` — **taken**

The pod generates an Ed25519 keypair at startup, publishes the public half in its own registry entry, and signs the handshake transcript with the private half. The gateway returns that public key alongside `ServerAddr` and `JoinToken`. The client checks the signature against the key it was given and refuses the session on a mismatch.

- **Buys:** a `server_identity_verified` that a **real shipped player can reach**, with no secret in the binary. Real MITM protection on the gameplay hop *conditional on the gateway hop being authenticated*. No key at rest anywhere: the private half exists only in the pod's memory for the pod's lifetime. No rotation procedure, no key-distribution ops, no Secret to leak — the material the fleet already mounts (`rpg-app-secrets`, `50-fleet-map.yaml:200-203`) does not grow.
- **Does not buy:** anything against a malicious *player* — this is not anti-cheat, see ADR-22 and `ROADMAP-SECURITY.md` §0. Nothing about the join token, which still crosses the gameplay hop in the clear before sealing begins. Nothing on the meta hop (ADR-24). And nothing at all while the gateway hop is plaintext, per §3.
- **Cost:** a new signed input and a new wire field on both implementations plus Unity, cross-implementation vectors (ADR-22 decision 5), a registry field, and one gateway plumbing change. Ed25519 is `crypto/ed25519` in the Go standard library and is in BouncyCastle 2.7.0, which `GameServer/GameServer.csproj:14` already references — so the server side adds no dependency. **Unity IL2CPP is unverified**; see decision 8.
- **The hidden cost, and it is the reason decision 6 exists.** The trust anchor moves rather than disappearing: it becomes the gateway hop *and* the registry write path. Anything that can write `servers:map:*` in Redis can publish its own public key and be believed. Redis sits on the trusted backend network (ADR-4) and that is an assumption this ADR leans on, not one it removes.

#### Option B — TLS on the gameplay hop instead of sealing

- **Buys:** confidentiality and authentication from a standard implementation with standard rotation, and it is the mechanism ADR-23 chose one hop over.
- **Does not buy:** any of it cheaply here, and ADR-23 already says why in its own Option C: game servers "are Agones-allocated pods reached by ephemeral address, and putting a CA-issued certificate in front of each is a problem TLS does not solve for us" (ADR-23 §3, Option C). The address is composed at scheduling time from `GAMESERVER_ADVERTISE_HOST` plus an allocated port; there is no stable DNS name to issue a certificate for and no place to renew one.
- **Cost, and why it is not merely "expensive":** it deletes machinery that is **live in production today**. Sealing is `require` on dev and staging and three real Unity players connect with no flags. Replacing it means re-doing the framing (`SEALED-FRAMING.md`), the replay counter, the cross-implementation vectors, and the Go harnesses — and TLS does not apply to the KCP transport at all, which ADR-21 keeps as the production target for this hop. `SslStream` under IL2CPP measured **GO on Windows only**, both stripping levels, with **Android still unanswered** (`ROADMAP-SECURITY.md` step 6, `backend/docs/tls-probe/README.md`).
- **Verdict: rejected.** It is the right answer for the gateway and meta hops, which have stable addresses, and the wrong one here for the same reason ADR-22 chose sealing in the first place.

#### Option C — pin a long-lived fleet or environment key in the client binary

One keypair per fleet or per environment, the public half shipped inside the player, no gateway delivery at all.

- **Buys:** MITM protection on the gameplay hop that does **not** depend on the gateway hop — the only option here with that property, and the reason it is not dismissed.
- **Does not buy:** anything for a pod that is not in that fleet, so a second fleet or a new environment is a client release. Nothing on the other two hops.
- **Cost:** the private half must be mounted into every game-server pod, which is exactly the "worst-isolated secret we have" from §2. One compromised pod compromises the fleet identity for as long as the pin stands.
- **The hidden cost:** ADR-23's Option B argument, unchanged — **pinning makes rotation a client release**, so a compromised key is repaired at app-store review latency, days, not deploy latency. Until then every installed client either fails closed (an outage) or falls back (a downgrade attack, forbidden by ADR-22 decision 3). ADR-21 records this complaint against the pre-shared key; a pinned fleet key is the same complaint with a better primitive.
- **Verdict: rejected as the default, retained as an operator option.** The key stays *pinnable* — it is an Ed25519 public key and a build that wants to pin one can — but the shipped client does not pin, because the thing worth pinning in this system is the gateway certificate (one stable endpoint, protecting both hops) and not an ephemeral pod.

#### Option D — do nothing, and keep reporting `binding_verified=false`

- **Buys:** nothing, at no cost. And it is not absurd today: while the gateway hop is plaintext, an attacker who could exploit this residual can already win on the hop that delivers the address, so the *exploitable* gap does not widen by waiting.
- **Does not buy:** a way out. This is the deciding argument rather than the cost one. The symmetric binding can **never** be given to a shipped client, so `binding_verified` is a field that can never be true for a real player — the always-false boolean ADR-23 decision 1 rejected its Option A for, already installed and already shipping. A protocol that has no reachable authenticated state is not "waiting"; it is finished, in the wrong place.
- **Verdict: rejected.** The residual is a dead end, not a backlog item.

**Ranking:** A, then C, then D, then B. C above D because it at least reaches an authenticated state; D above B because doing nothing is cheaper than a migration that deletes working, deployed machinery and still has no certificate to issue.

### 5. What changes on the wire

`SealedServerHello` today is `public_key = 1`, `binding = 2`, `error = 3` (`shared/proto/wire.proto:543-573`).

- **Add `bytes server_signature = 4`** — 64 bytes, Ed25519.
- **Sign a new input, and leave the transcript byte-identical.** The signed input is `"cuvara/sealed-identity/v1" ‖ 0x00 ‖ transcript ‖ 0x00 ‖ identity_public(32)`, where `transcript` is exactly the bytes `shared/sealed/handshake.go:75-87` already produces. The transcript itself is **not** touched: key derivation (`DeriveDirectionKeys`) and the existing HMAC binding keep their current bytes and their current vectors. The identity key is inside the signed input because a signature that does not name its signer authenticates a statement about a key rather than a key, and the NUL separators are load-bearing for the reason the schema comment already gives (`wire.proto:558-561`).
- **Do not reuse field 2.** `binding` stays what it is — the harness path, which is the only peer that proves the defence end to end today. Giving one field number two meanings discriminated by length is how two versions silently disagree about what a byte means; ADR-22 decision 6 reserved `EnterWorldResponse` field 5 rather than reuse it for the same reason. Field 2 may be reserved later, in its own change, once nothing verifies it.
- **`EnterWorldResponse` gains `bytes server_public_key`** at a fresh field number, and `storage.ServerInfo` gains the matching field so the registry can carry it from the pod to the gateway.
- **Old clients do not break.** Adding fields is backward-compatible in Protobuf, and a client that ignores field 4 behaves exactly as it does today. There is still **no negotiation and no fallback**: the server always signs, and a client that has been told to check and cannot is refused rather than downgraded (ADR-22 decision 3).
- **Migration order is gateway-and-server first, client second** — the inverse of the sealing rollout, and it is the safe direction here precisely because the client change is the enforcing one. A client that requires an identity key against a gateway that does not publish one gets a closed door, which is the failure ADR-22's rollout produced when the order was wrong (`ROADMAP-SECURITY.md` step 5, "Migration order — the client ships first").

### 6. Rotation and compromise

- **Rotation is pod replacement.** There is no key to roll, no overlap window and no keyring, because the keypair is generated at startup and dies with the process. A Fleet rollout rotates every identity in the fleet as a side effect of something it already does.
- **A leaked private key buys the pod's remaining lifetime, and only for sessions the gateway sends to that pod.** An attacker who can extract it is already executing in the pod, where he has the player data anyway — so the leak's marginal value is small, which is the point of not having a fleet-wide key.
- **A compromised gateway is total**, unchanged from today: it chooses the address and now also the key. This ADR does not move that.
- **A compromised Redis is equally total** for this mechanism, and that is new. Anything that can write a registry entry can publish a key and be believed. ADR-4's "Redis is on the trusted backend network" is load-bearing for this ADR and is named here rather than assumed.
- **`JOIN_TOKEN_SECRET` keeps its current job and its current rotation story.** It signs join tokens; it stops being the thing a client would need in order to authenticate a server. Nothing about the keyring in `jwt.Keyring` changes.

### 7. Decisions

1. **The game server signs the sealed handshake with an Ed25519 key it generates per pod at startup.** Not per fleet, not per environment. The private half never leaves the process and is never written to a Secret, a ConfigMap or disk.
2. **The public half travels pod → registry → gateway → `enter_world_resp`.** No new trust relationship: the client already takes `ServerAddr` from that message on the same authority.
3. **The signed input is defined on top of the existing transcript, which does not change.** `"cuvara/sealed-identity/v1" ‖ 0x00 ‖ transcript ‖ 0x00 ‖ identity_public`. Derivation and the HMAC binding keep their current bytes, so ADR-22's cross-implementation vectors stay valid and the new signature gets vectors of its own — generated by each side, verified by the other two, as a deliverable rather than an afterthought.
4. **New field numbers only. `SealedServerHello.binding` is not reused and is not removed in this change.**
5. **No negotiation and no fallback.** A signature that does not verify is a closed connection, never a session. A client that requires identity and is not given a key is refused. ADR-22 decision 3 applies unchanged.
6. **A client reports `server_identity_verified` as true only when the key it checked arrived over an *authenticated* hop** — that is, with ADR-23's gateway TLS in force and its certificate validated. Over a plaintext gateway hop the client has checked a signature against a key an attacker could have chosen, and it must report the weaker truth. **An instrument that reports the strong claim on the weak evidence is worse than no instrument**, and that is the whole of ADR-23's argument for rejecting its Option A, applied to ourselves.
7. **The shipped client does not pin.** The key is pinnable and an operator-controlled build may pin it (Option C stays available for a fixed fleet), but the default path delivers it per session, because pinning an ephemeral pod's key would make the pin either useless or a client release per rollout.
8. **Ed25519 under Unity IL2CPP is a go/no-go probe, and it runs before implementation, in a built player at `Minimal` and `High` stripping.**

   > **MEASURED 2026-09-13 — GO, on Windows, at `High`.** A Windows Standalone IL2CPP
   > player built at `ManagedStrippingLevel.High` from the Sealed Session Probe sample
   > (`Cuvara/Netcode` v0.38.2) ran all eight of its self-checks and reported
   > `VERDICT: ALL CHECKS PASSED`. The two that answer this decision:
   >
   > ```
   > [SealedSessionProbe/selfcheck] Ed25519 signing produced 64 bytes: OK
   > [SealedSessionProbe/selfcheck] Ed25519 verification of a genuine signature: OK
   > [SealedSessionProbe/selfcheck] a flipped signature byte is refused: OK
   > [SealedSessionProbe/selfcheck] the same signature reads as verified ONLY over an
   >   authenticated hop: OK (plaintext: checked=True verified=False; TLS: checked=True verified=True)
   > ```
   >
   > The negative case this decision demands is the third line, and it is a real
   > refusal rather than an absence: one byte of a genuine signature flipped, and the
   > verifier said no.
   >
   > **What this does NOT cover, stated so nobody reads it as more:**
   >
   > - **`Minimal` was not run separately.** `High` is the stricter of the two and it
   >   passed, so a `Minimal` failure would be surprising — but "would be surprising"
   >   is not a measurement, and this decision asked for both.
   > - **Android is unmeasured**, as it is for `SslStream` in ADR-22's survey. The
   >   BouncyCastle CIL-Linker failure that `link.xml` exists to guard against was
   >   *reported on Android*, and this run was Windows.
   > - **Whether `link.xml` is load-bearing here is untested.** The run had
   >   `Ed25519Signer` and `Ed25519PublicKeyParameters` preserved; no control run was
   >   made with them absent, because doing so means editing the resolved package under
   >   `Library/PackageCache`, which the package rules forbid. So the honest claim is
   >   "Ed25519 survives `High` **with those entries present**", not "the entries are
   >   unnecessary" and not "the entries are what saved it".
   >
   > The probe had to grow a headless mode to produce this at all: a scene whose only
   > output is on-screen labels cannot answer a question about a player build except
   > through somebody reporting what they saw.

 Go has `crypto/ed25519` in the standard library and the .NET server has BouncyCastle 2.7.0 already (`GameServer/GameServer.csproj:14`); the client runtime is the one that has surprised us twice — `AesGcm` compiled and threw, `ECDiffieHellman`/`HKDF`/`ChaCha20Poly1305` were absent (ADR-22). **Assert the negative case**: a signature over a tampered transcript must be REJECTED, not merely that a good one verifies. A verifier that accepts everything is indistinguishable from one that works.
9. **This may be implemented before ADR-23's TLS is enabled, and must not be *reported* as man-in-the-middle protection until it is.** Decision 6 is the mechanism that keeps that honest; §3 is the reason.

### What this ADR does not claim

- It does not claim the gameplay hop is authenticated today, or that it becomes so the moment this is implemented. Over a plaintext gateway hop the key is attacker-choosable and the guarantee is unchanged from the current one.
- It does not close the plaintext join token that crosses the gameplay hop before sealing begins, and does not touch the gateway or meta hops (ADR-23, ADR-24).
- It does not make `JOIN_TOKEN_SECRET` less valuable or less in need of rotation.
- It does not remove the trust placed in the registry write path; it adds to it.
- It does not reduce cheating. See ADR-22 and `ROADMAP-SECURITY.md` §0.
- ~~**It is not implemented.**~~ **Superseded 2026-09-13**: the backend half shipped, and the fields described in §5 are on the wire rather than proposed. The sentence is rewritten rather than deleted so that a reader who arrives from a link or a cached copy sees that it changed. What is *still* unimplemented is narrower and is listed in the status line above: the Unity client half, decision 8's IL2CPP probe, and the pinning path of decision 7.
- **It does not become man-in-the-middle protection by having been implemented.** §3 is unchanged and is the reason decision 6 exists: while the gateway hop is plaintext, the key is attacker-choosable and a verified signature means only that the gameplay peer holds the key we were handed. The implementation reports exactly that and refuses to report more.

---

## ADR-26 — A dungeon instance is keyed by the party, and a "checkpoint" is the player at the boundary, not the encounter

**Status:** accepted 2026-09-12 and **IMPLEMENTED 2026-09-12/13** -- the line below read "NOT
implemented" for a day after it stopped being true, which is the staleness this document warns
about in three other places. Shipped: decision 1 (`party_id` on `EnterWorld`), 2 (the
party-keyed index), 3 (membership verified against Nakama), 5 (a dungeon server persists no
`map_id` or position), 6 (self-shutdown when empty), 7 (return by map transfer) and 8 (a
dungeon pod registers no map), on the backend and, from 2026-09-13, on the Unity client.
**Proven on dev**: two members of one party handed the same instance address, an outsider
refused by name, map entry unaffected (`smoketest/cmd/dungeonprobe`). **Decision 4 is the
exception and is design-only by choice** -- a "checkpoint" here is the player at the boundary,
and encounter checkpointing stays deferred until there is an encounter worth losing. The
allocation leak this ADR recorded as an open consequence was closed on 2026-09-13 by a bounded
join deadline. Implements ADR-14
stage 6, the first of the two items `CORE-COMPLETION.md` names as the gate before gameplay
content. Constrained by ADR-2 (one live server per `map_id`), ADR-3 (the gateway is a
redirector), ADR-6 (the ≤30s crash-loss window) and ADR-16 (the advertised address is
composed, not configured).

### The state this replaces

`--mode=dungeon` changes **one** thing: the reconnect hold TTL, 60s instead of 30s
(`Program.cs:649`). Everything else a dungeon needs is absent, and absent in a way that
reads as present:

- `gateway/transfer/dungeon.go` defines a `DungeonTransfer` interface whose only
  implementation is `StubDungeonTransfer`, which returns `ErrNotImplemented`. 32 lines, of
  which 14 are a comment about map transfer.
- `registry.KindDungeon` exists and the allocator will honour it, but
  `ALLOCATOR_FLEET_DUNGEON` is **empty on every environment** and there is no dungeon fleet
  manifest, so every dungeon allocation fails immediately — deliberately and legibly, which
  is the one thing here that is already right.
- The word **"checkpoint" appears in no `.cs` or `.go` file in this repository.** It appears
  in `shared/CLAUDE.md` as a table name and in ADR-6's backlog as an M-sized item.

So a dungeon today is a map server with a longer hold window. The project's one-line
description is "open-world maps + instanced dungeons"; half of it has no plumbing.

### Decisions

1. **Entry reuses `MsgEnterWorld`. There is no `MsgEnterDungeon`.**
   `EnterWorldRequest` gains `party_id = 2`; a **non-empty `party_id` means "an instance of
   the content named by `map_id`, for this party"**. One flow, one set of failure modes, one
   place where a client learns an address and a join token. A second message type would
   duplicate the auth, budget, rate-limit and error paths that `handleEnterWorld` already
   owns, and the two copies would drift — which is exactly what the comment at the top of
   `dungeon.go` observed about map transfer needing no gateway change at all.

2. **The instance is keyed by the PARTY, not by the content id.**
   Redis holds `dungeon:party:{party_id} -> ServerInfo`. The first member's `EnterWorld`
   allocates a pod and writes that key; every later member reads it and is handed the **same**
   address. **ADR-2 does not apply here and must not be extended to cover this**: ADR-2's
   one-live-server rule exists because two servers claiming one `map_id` split a shared world,
   whereas each dungeon instance is a distinct logical world by design — a sentence already in
   ADR-2 and now load-bearing. Keying by content id would give every party in the game one
   shared dungeon, which is the opposite of instancing.

3. **The gateway verifies party membership against Nakama, once per entry.**
   It calls the `party_get` RPC over the internal HTTP key — the same server-to-server channel
   the game server already uses for rewards (ADR-24) — and refuses the entry if the caller is
   not a member of the party they named. Membership lives in Nakama because that is where
   social state lives; **it is not mirrored into the gateway or Redis**, because a mirror of an
   authority is a second authority that disagrees under partition. The cost is one internal
   RPC per dungeon entry, never per tick, on a path that already blocks for an allocation.

4. **A "dungeon checkpoint" in this ADR is the player's state at the instance boundary. It is
   not encounter progress, and saying so is the point.**
   The player is saved on the way in and on the way out. A crash mid-run therefore costs **the
   run** — the instance, its mobs, its encounter progress — and costs **nothing of the
   character**. Encounter-level checkpointing (the `dungeon_checkpoints` table named in
   `shared/CLAUDE.md` and priced at M in ADR-6) is **explicitly deferred**, because it is only
   worth building once there is an encounter worth losing, and today there is none. The name
   is being claimed with a narrower meaning than the backlog item it shares a word with, so
   the two must not be confused later: this one does not make a boss fight resumable.

5. **A dungeon server does NOT overwrite the player's `map_id` or position.**
   `player_states` holds **one row per player** with a single `MapId` (`AsyncSaver.cs:10`), and
   `PlayerSpawn.Resolve` discards saved coordinates whose row belongs to another map. A
   dungeon server that saved normally would therefore stamp the dungeon's id over the origin
   map, and the player would return to the origin map's **spawn point** rather than where they
   left — a silent, permanent teleport as the price of entering a dungeon. In dungeon mode the
   server persists the map-independent fields (HP, and whatever later joins them) and leaves
   `MapId`/position as the origin wrote them. The consequence is stated rather than hidden:
   **position inside a dungeon is not durable**, and a disconnect past the 60s hold returns
   the player to the origin map where they stood, not to the dungeon.

6. **The instance shuts itself down when it empties.**
   After the last member leaves and that member's 60s dungeon hold expires with no reconnect,
   the server reports `Shutdown` to the Agones sidecar and exits. Not on a timer, not on a
   reaper: the pod is the only party that knows both facts, and ADR-14 already gives it the
   SDK to say so. A dungeon pod that outlives its party is a pod nobody will ever allocate
   again, because decision 2 keys allocation on a party that no longer exists.

7. **The return trip is the existing flow, and the client remembers the origin.**
   Leaving a dungeon is `MsgTransferMap` to the origin map — the client-driven path that
   already works and needs no gateway change. The gateway does not remember where a party came
   from, because decision 5 means the durable record already says it.

8. **A dungeon pod does not self-register into the map index.**
   `RegistrationService` writes `servers:map:{map_id}` at startup for every server, and
   nothing today gates that on mode (`--mode=dungeon` reaches exactly one line,
   `GameServer.cs:1861`). A dungeon pod doing that is wrong twice: it advertises an instance
   to `FindServer`, which would hand an unrelated player a dungeon as if it were a map, and on
   a fleet that pins no `GAMESERVER_MAP_ID` it would write the empty key. The dungeon
   lookup is decision 2's party key, written by the **gateway** at allocation, and a dungeon
   server therefore reports `Ready` to Agones and registers **nothing**. This is the same
   ordering ADR-14 decision 3 pins for map servers, with the second half removed.

### Consequences

- **A dungeon fleet must exist before any of this is testable.** `ALLOCATOR_FLEET_DUNGEON`
  unset is a legible failure today and becomes a blocking one the moment a client can ask.
- **`verify.sh` gains a layer, and `cluster.autoscaler` needs a second look.** ADR-18 forbids
  an autoscaler on a fleet that pins one `GAMESERVER_MAP_ID` for every replica; a dungeon
  fleet pins **no** map id — its replicas are interchangeable until allocated — so it is
  exactly the fleet shape ADR-18 says unlocks `replicas > 1` and a buffer autoscaler. The
  dungeon fleet is therefore the first fleet here that **should** have spare Ready pods, and
  the check must not fail it for having them.

  > **Second look taken, 2026-09-13 (ADR-14 stage 7).** The check did **not** fail a map-less
  > fleet — it already read a template with no `GAMESERVER_MAP_ID` as unpinned and stood down.
  > The real gap was narrower and would not have been found by reading the branch: it inspected
  > only the one fleet a verify target names (`VERIFY_FLEET`), so an autoscaler placed on the
  > *other* fleet in the namespace was neither refused nor noticed. It now sweeps every Fleet in
  > `VERIFY_NAMESPACES`. The dungeon fleet's buffer autoscaler shipped with it, and the
  > maximum is sized against the leak measured above rather than against a concurrency
  > nobody has run.
- **Party membership becomes a dependency of the realtime path.** A Nakama outage currently
  stops new logins; after this it also stops dungeon entry, while map play continues. That is
  the correct blast radius and it is worth writing down before someone is surprised by it.
- **An allocation that never becomes a session leaks the instance. MEASURED, not predicted.
  CLOSED 2026-09-13 by a bounded join deadline, and the fix is MEASURED on dev rather than
  only unit-tested.**
  Decision 6's rule is `isDungeon && everHadPlayer && connections == 0 && pendingHolds == 0`,
  and `everHadPlayer` is there to stop a fresh pod shutting down at boot before its party
  arrives. The cost of that term was that a pod which is **allocated and then never joined**
  never satisfied it: it sat `Allocated` forever, and Agones does not reclaim an Allocated
  pod (ADR-16). Two runs of `cmd/dungeonprobe` on dev -- which asks the gateway for an address
  and never dials the game server -- consumed both replicas of a two-replica fleet
  permanently, after which every further party got `all servers busy, retry shortly`. The
  pods were released by hand. In production the same shape is a client that receives
  `{ServerAddr, JoinToken}` and dies before dialling: crash, kill, lost connectivity. That is
  not rare.

  **The live proof, 2026-09-13 on `k3d-rpg-dev`.** The two probe runs that leaked the fleet
  permanently the day before were repeated against the fix, watching the fleet every 20s:

  ```
  [t+20s]  4 gs | 4mj9f:Allocated  q8n49:Allocated  g4mmx:Ready  n8tz4:Ready
  [t+80s]  4 gs | 4mj9f:Allocated  q8n49:Allocated  g4mmx:Ready  n8tz4:Ready
  [t+100s] 2 gs | ml7ds:Ready      n8tz4:Ready
  ```

  Both leaked instances released themselves between t+80s and t+100s -- the 90s deadline --
  and the fleet returned to its buffer. The same observation is the first live evidence for
  ADR-18's autoscaler on this fleet: four GameServers at t+20s is two allocated plus the
  **two Ready spares the buffer maintains**, converging back to two once the allocations went
  away. Neither mechanism had been run on a cluster before this.

  **What closed it.** A second rule, `GameServerHost.ShouldShutdownUnjoinedInstance`, and
  **not** another term in decision 6's -- the pod cannot distinguish "my party has not arrived
  yet" from "my party is never arriving" without a clock, so it was given one. The new rule is
  `isDungeon && !everHadPlayer && pendingHandshakes == 0 && deadline > 0 && waited >= deadline`.
  It is the **exact complement of decision 6 on `everHadPlayer`**, so the two partition the
  space on that one term and can never both fire: a pod mid-run, and a pod that emptied after
  a real run, stay decision 6's business exactly as before. That is pinned by a test over the
  cross product of their shared inputs, not left to care.

  Three things the ADR left open, now decided:

  - **The clock starts at `Allocated`, and the pod really can observe that** -- the question
    was open when this was written. The sidecar's `GET /gameserver` carries `status.state`,
    already surfaced as `IAgonesSdk.GetStateAsync()` and already polled by
    `AgonesAllocationGate` for the register-on-allocated gate (ADR-18); the deadline reuses
    that gate rather than re-implementing it. **Not boot**: a dungeon fleet pins no map id and
    is therefore the one fleet shape ADR-18 says should carry spare `Ready` replicas, and a
    pod parked in that buffer is not leaking. With Agones disabled there is no allocation to
    observe and no allocator to leak a replica to, so the clock starts at start-up.
  - **The deadline is 90s, not `constants.JoinTokenTTL`.** The ADR's reasoning -- that the
    allocation is unusable once the token expires -- is true of the token and false of the
    deadline, because **the two clocks do not start together**. The gateway mints the token
    *after* allocating: it waits up to `registry.DefaultAllocationWaitTimeout` (15s) for the
    pod to register, and only then signs a token that lives a further 30s. The last legitimate
    arrival is ~45s after `Allocated`, so a 30s deadline would kill pods out from under
    parties still holding a valid token. 90s is twice the worst case.
    `GAMESERVER_JOIN_DEADLINE_SECONDS` / `--join-deadline-seconds`; `0` disables it and the
    start-up banner says so.
  - **`Stopwatch`, never `DateTime.UtcNow`** (#153): this host's `CLOCK_REALTIME` runs 10-17%
    fast and has been seen stepping backwards, so a wall-clock budget would shrink under
    exactly the load the deadline exists to tolerate.

  The operational advice that stood while this was open -- a dungeon fleet needs headroom over
  its real concurrency, and an operator who knows this failure by sight -- is now a **90s**
  window rather than an unbounded one, but headroom is still the right posture: the deadline
  reclaims a leaked replica, it does not make one available sooner.

- **This ADR does not make dungeons crash-safe** (decision 4) and does not give a party a
  shared chat, a leader, or matchmaking beyond what the party RPCs provide. It makes a party
  of players land in one instance together and get home afterwards.

### Rejected

- **A new `MsgEnterDungeon` message type.** Decision 1.
- **Keying the instance by content id** — one shared dungeon per content for the whole game,
  i.e. not instancing. Decision 2.
- **Mirroring party membership into Redis** so the gateway need not call Nakama. Two
  authorities that disagree under partition, to save one RPC on a path that already waits for
  a pod allocation. Decision 3.
- **Encounter-level checkpointing now.** Deferred with its name kept distinct. Decision 4.
- **Letting the dungeon server save normally.** A silent teleport to the origin spawn point as
  the price of a dungeon run. Decision 5.
- **A reaper that sweeps idle dungeon pods.** The pod knows; a sweeper guesses. Decision 6.

---

## Summary of decisions

| # | Area | Decision |
|---|---|---|
| 1 | Data ownership | One writer per datum; matrix is normative. PostgreSQL is the only recoverable gameplay store |
| 2 | Map sharding | One live server per map for the MVP; violations warned, not enforced; deterministic selection (per game, ADR-33: one live server per `(game, map_id)`) |
| 3 | Gateway role | Redirector, not router — keep it, fix the docs; proxy mode is a future option with a latency cost |
| 4 | Redis | One instance, prefix-separated roles, `noeviction` explicit; events split off first at Soft Launch |
| 5 | Events | Redis Streams with ACK only; raw pub/sub reserved and currently unused |
| 6 | Crash recovery | ≤30s loss window accepted for gameplay state, conditional on economy going through Nakama transactionally |
| 7 | CCU/cost | All figures are unbenchmarked estimates; benchmark plan anchored to the 66ms tick budget |
| 8 | Realtime security | Optional KCP PSK datagram encryption (`TRANSPORT_KEY`, kcp-go-compatible AES-256; KCP is the only gameplay transport since ADR-32). Per-session keying is **not** a gateway-minted key field: the sealed session derives its key on the game server (`GameServer/Net/Security/SessionKey.cs`, from `JOIN_TOKEN_SECRET` and the join token's jti; target model ADR-22/25). An earlier revision of this row named `transfer.GenerateSessionKey()`, `EnterWorldResponse.SessionKey` and `KcpCrypto.TryCreateFromRawKey()` — none of these exist. `JOIN_TOKEN_SECRET` split from `JWT_SECRET`, both rotatable; token-bucket rate limits on accepts, frames and `gateway_token` |
| 9 | Wire encoding | Protobuf from one committed schema; JSON kept during migration and distinguished by the first body byte, so components upgrade in any order |
| 10 | Shared simulation | Arch replaces `GameWorld` on the server; `Shared.GameLogic` stays ECS-free and ships to Unity as multi-targeted **source**; golden vectors run on both sides in CI; only IEEE-exact float ops permitted in shared code |
| 11 | Arch under NativeAOT | Arch publishes clean and then throws at runtime without per-component AOT hints; hints are **generated or guarded, never hand-written**; `CommandBuffer` is broken under AOT and is not used; the `publish` CI job must **run** the binary, not just build it |
| 12 | ECS migration | Server goes to **real ECS with Arch**, staged one PR at a time, over the analysis's objection and by owner decision; `CommandBuffer` stays banned and structural ops stay deferred to one phase per tick; every new component gets its AOT hint line in the same commit; no query shape the hint guard cannot see; `Shared.GameLogic` and the wire are frozen throughout |
| 13 | Simulation rates | Three responsibility-named groups (`Critical`/`World`/`Background`) at configurable Hz (`SIM_*_HZ`, default 60/15/5) on one derived integer base-tick timeline; rates that do not divide the base are rejected at startup; each group integrates with its own dt; group order Critical->World->Background is the cross-rate write-ownership rule; **replication stays at the world rate**; overload drops the backlog and counts it; the background group ships empty because nothing currently tolerates 200ms |
| 14 | Agones | **Stages 1-4 shipped 2026-08-17 and are proven — see ADR-16.** The decisions below stand; the status claim does not. Originally: the C# server's Agones SDK is a no-op and `--agones` changes nothing; implement it over the **HTTP sidecar on `localhost:9358`**, not the gRPC C# SDK, to hold the module's NativeAOT/no-dependencies rule. Agones owns pod lifecycle, Redis owns the `map_id -> server` lookup, and the server registers **only after** reporting Ready — an ordering `GameServer.RunAsync` already implements, so what it needs is a test pinning it, not a change. Health stays `disabled: true` until a real SDK is wired; the autoscaler is buffer-based on server count because ADR-7's CCU ceiling is unknown. Whether the realtime tier moves off `DEPLOY_MODE=containers` to k8s is **not** decided here |
| 15 | Realtime tier on k8s | **Proposed, not accepted — prerequisites 1,2,3,4,5,6 now complete (2026-09-04).** StatefulSets/PVCs (done), ConfigMaps + initdb Job (done), Nakama plugin Dockerfile (done), Secrets (done), registry push script + `imagePullSecrets` (done), RBAC (done). The deploy path stays `DEPLOY_MODE=containers`; the manifests are ready but the acceptance decision (LoadBalancer vs hostPort, multi-replica gateway) is still open. ADR-3 is unchanged |
| 16 | Agones on k3s | Realtime tier **proven** on Agones/k3d: a real client joined an Agones-managed server in strict-address mode. Docker Desktop k8s cannot host it (Kubernetes `hostPort` is never published to the host); k3d with a mapped port range can. The advertised address is **composed** — port from the Agones status read, host from `GAMESERVER_ADVERTISE_HOST` — because `status.address` is the node address and is not dialable. ADR-2 is now enforced in code (allocate only for a map with no live server); the join token is minted only after the pod self-registers. Allocated pods are never reclaimed; the map-fleet allocator policy stays open; the deploy path stays `DEPLOY_MODE=containers` |
| 17 | Availability posture on k8s | **Statement of posture, not a manifest change.** Every workload in `deploy/k8s/` is **one replica**. `strategy: Recreate` on `hostPort` workloads is **required**. The **gateway→gateway half of the duplicate-login kick is now implemented (2026-09-04)**: `KickConsumer` in `server/kick_consumer.go` consumes `events:gateway_kick` via per-instance consumer group `gw:{gateway_id}`, closes the old user's socket when `old_gateway_id` matches. **Cross-instance single-flight and per-player slot reservation are now implemented (2026-12-16)** in the gateway on the Redis backend (`alloc:*` keys, fenced locks with TTL, conservative over-count; the memory backend stays single-process). **The gateway→gateway duplicate-login kick is now fenced and race-safe (2026-12-16)**: session `owner_token`, atomic swap at login, token-matched kick, convergence on refresh; no wire change and no new Redis key. Remaining before multi-replica: answer the hostPort exposure question (LoadBalancer/Ingress) and Redis persistence/replication (ADR-4) |
| 18 | Fleet autoscaling | **No `FleetAutoscaler` on a fleet that pins one `GAMESERVER_MAP_ID` for every replica.** The C# server self-registers at startup, not on allocation, so a "spare" Ready pod is a second live server for that map: measured on k3d 2026-08-18, scaling `1 -> 2` put two members into `servers:map:map_01` 5.4s later with no allocation involved, and `FindServer` hands clients one of them (the least-loaded then; the lowest `ServerID` since #203). `ready=0` is therefore the correct steady state and tooling says so instead of warning. Enforced by `verify.sh` check `cluster.autoscaler` (FAIL), which stands down for a fleet with a per-pod map id. `replicas > 1` and a buffer autoscaler unlock together, on a per-pod map id or on registering at `Allocated` rather than `Ready` — an autoscaler does nothing for the "second map cannot be served" symptom, which is a fleet-targeted-allocation problem. **Amended 2026-09-13:** the unlock arrived as a *second fleet* rather than as either mechanism — the dungeon fleet pins no map id, so it carries the project's first `FleetAutoscaler` (Buffer 2/2-6, 30s). The map fleet's prohibition is unchanged and the check was not loosened to allow it; it was widened to sweep **every** fleet in the target namespaces instead of only the one a target names. `maxReplicas` is a bound on ADR-26's measured instance leak, not a capacity figure (per game, ADR-33: the one-replica map fleet is one fleet per game and kind) |
| 19 | Game content | **Content is JSON on disk in `backend/content/`, owned by the game server, served to clients over HTTP at `/content` and never carried by the `Shared.GameLogic` package.** The package is pinned by exact commit, so content in it costs a tag plus two file bumps per balance tweak — correct for simulation rules, fatal for content. The server loads and validates at boot and **refuses to start** on invalid content, reporting every fault in one pass. Clients send `?hash=` and get `304` once they hold the current set; the hash ships in both `ETag` and `X-Content-Hash` because `UnityWebRequest` and some proxies strip the former. The **schema and validator are shared** (`Shared.GameLogic/Content/`), the **parser is not** — Unity compiles the package as source and has no `System.Text.Json`, the server is NativeAOT and cannot reflect, so no single parser satisfies both; golden vectors cover the gap as in ADR-10. No hot reload: content changes need a restart, because rules changing under a running simulation makes every desync unreproducible |
| 20 | Duplicate-login kick | **Gateway→gameserver eviction over one shared `events:kick` Stream, keyed by join-token jti** (ADR-5 consumer-group ACK, never Pub/Sub). On duplicate login the gateway publishes `session_superseded` with the old session's jti; each game server consumes via its own group (`gs:{server_id}`, created at `$`, destroyed on graceful shutdown), kicks only the connection holding that jti (newest login wins, redelivery idempotent), releases the entity with **no reconnect hold**, and sends the standard `MsgKick`+`MsgDisconnect` pair. One shared stream because server ids churn under a noeviction Redis (ADR-4). Counters: `gateway_kick_publish_total`, `gameserver_players_kicked_total`. The gateway→gateway socket eviction stays with ADR-17 (done 2026-12-16; the `events:kick` payload is unchanged, the new `old_session_token` field is on `events:gateway_kick` only) |
| 21 | Transport confidentiality | **Proposed, not accepted — a record of posture only.** KCP has real AES-256-CFB packet encryption, kcp-go-compatible and symmetric across Go and C# (`KcpCrypto.cs` / `shared/transport/crypto.go`), fail-closed on a wrong key. But it is **off by default** — the key variable defaults to empty, which means plaintext (the other half of the original finding, a `tcp` transport default, is gone: ADR-32 makes KCP the only gameplay transport) — and a **pre-shared key is not a session key**: every client shares one static secret that ships in the binary, so it resists a passive observer and not a player. No negotiation, no key id, no rotation without a hard cutover; CFB plus a linear CRC32 is confidentiality, not authentication, and the CRC is not a MAC. Deferred because every current environment is localhost/LAN and the hosting shape above dev is unsettled (ADR-15/16) — choosing an AEAD and a key exchange now means choosing them twice. **Reporting the transport and whether a key is in force does not wait for that decision.** Do not describe this link as "unencrypted"; describe it as unencrypted by default and unauthenticated when on |
| 22 | Transport crypto | **Accepted 2026-09-10 as the target model; NOT implemented.** ChaCha20-Poly1305 over an **authenticated** X25519 exchange, HKDF-SHA256 derivation, **nonce as the replay counter** (one mechanism removing both replay and nonce reuse). Supersedes #288's `HKDF(JOIN_TOKEN_SECRET, jti)` derivation, which has **no forward secrecy** — obtaining the long-term secret later decrypts every recorded past session. **The DH must prove possession of secret-derived material, not echo the join token**, which an eavesdropper can read and replay; unauthenticated DH on a plaintext hop is a clean MITM that produces confidence rather than security. Measured in a built IL2CPP player: `AesGcm` **compiles then throws**, `ChaCha20Poly1305`/`HKDF`/`ECDiffieHellman` **absent**, only `Aes`/`HMACSHA256`/`RandomNumberGenerator` work; and measured on .NET 10, **X25519 is absent there too** while ChaCha20-Poly1305 and HKDF are built in — so **X25519 must be vendored on two runtimes**, ideally by one pure-C# library serving both. GNS rejected (replaces the transport and deletes the Go loadtest harness), Hazel rejected (no Go, thin crypto). No negotiation, no fallback, standard implementations only, cross-implementation vectors as a deliverable, field 5 reserved not reused. **Library settled: BouncyCastle 2.7.0** — the only candidate supplying X25519; RFC vectors pass in a built IL2CPP player at **both Minimal and High stripping**, at a cost of 4.7 MB and 2 350 types. **Replay: strict counter, no sliding window** — zero inversions in 22 374 frames across both transports under hostile `tc netem`, and chosen because a wrong counter fails loudly while a wrong window accepts a replay silently; three conditions attach, including bounding the forward jump, since the ordering guarantee is inherited from a hand-ported KCP rather than owned. **Does not ship until the gateway hop is confidential** |
| 23 | Gateway-hop confidentiality | **TLS terminated in the gateway process**, behind `GATEWAY_TLS_CERT`/`GATEWAY_TLS_KEY`, **defaulting off** and pinned explicitly at every deploy site. A second sealed handshake for this hop is **rejected**: the Go server half of the sealed protocol does not exist, the hop has no `jti` to anchor a transcript, and an unauthenticated exchange would make `BindingVerified` a field that is always false. Terminating **in the process, not at an edge**, because an edge terminator is confidential only to the edge and buys nothing on the single-node dev/staging boxes. **The measurement that motivated this was incomplete**: the auth token is minted over a plaintext HTTP hop to Nakama that also carries a 2-hour reusable Nakama session token, so the meta hop is the higher-value half and is NOT fixed here. No negotiation, no plaintext fallback. The client half (TLS on the gateway connection, `https://` for Nakama) is unwritten, so the flag is off everywhere |
| 24 | Meta-hop (Nakama) confidentiality | **Nakama terminates TLS itself** (`--socket.ssl_certificate`), behind `NAKAMA_TLS_CERT`/`NAKAMA_TLS_KEY`, **defaulting off** and pinned at every deploy path; `NAKAMA_URL` moves to `https://` in the same change because the **C# game server is a second consumer of this hop** (`NakamaClient.cs`, compose only — absent under Agones). Measured: the flag covers port 7350 **including the `/ws` realtime socket**, TLS-only, and does **NOT** cover the console (7351) or metrics (9100), both published on `0.0.0.0` in compose; upstream explicitly warns against direct SSL termination and we take it anyway because an edge terminator buys nothing on a single-node box. **The larger finding is not confidentiality**: both Nakama static keys sit at their published defaults and both authenticate — `defaulthttpkey` reaches the server-only reward and leaderboard RPCs — and `cd.yml` never wrote `NAKAMA_HTTP_KEY` at all, so every deployed compose environment ran the default. CD now fails on a missing or default key. **No `InsecureSkipVerify` anywhere, including dev**: dev runs the flag off rather than on with a disabled check. Credentials in URLs (the `/ws` token, `http_key`) survive TLS into access logs and are an upstream API shape we cannot fix |
| 25 | Game-server identity | **Accepted 2026-09-12; BACKEND IMPLEMENTED 2026-09-13** (decisions 1-5; decision 6 as a reporting contract that resolves to the weaker truth everywhere, because ADR-23 TLS is off; decisions 7-8 outstanding, and the Unity IL2CPP probe has NOT been run). The game server signs the sealed handshake with an **Ed25519 key it generates per pod at startup**, whose public half travels pod -> registry -> gateway -> `enter_world_resp`. Replaces a residual that no configuration can close: the ADR-22 binding is a **symmetric** HMAC under `JOIN_TOKEN_SECRET` (`SealedTranscriptSigner.cs:21-32`, `SealedCrypto.cs:98-107`), which is the key the gateway **mints join tokens with** (`gateway/transfer/join_token.go:17-23`, `shared/config/config.go:25-28`) - so a client able to verify is a client able to forge, and `binding_verified=false` (`shared/sealed/client.go:101-120`) is permanent for every shipped player. Consequence today: the sealed hop is confidential against a **passive** eavesdropper and offers **nothing** against an active one. Per-pod, not per-fleet, because the peer is an Agones replica whose address is composed at scheduling time (ADR-16): rotation is pod replacement, and a fleet-wide private key mounted into the most player-exposed process is the worst-isolated secret available. **The key is delivered over the gateway hop, so it is exactly as trustworthy as that hop** - plaintext everywhere today, ADR-23's TLS implemented and off because it needs certificate distribution - therefore a client reports `server_identity_verified` only when the key arrived over an authenticated hop, and reports the weaker truth otherwise. New field numbers only (`server_signature = 4`); the transcript bytes do not change; old clients do not break; no negotiation, no fallback. **TLS on the gameplay hop rejected** (no stable address to certify, deletes machinery live in production, does not apply to KCP), **pinning a fleet key in the player rejected as the default** (rotation becomes an app-store release - ADR-23 Option B), **doing nothing rejected** (an always-false boolean is a dead end, not a backlog item). Ed25519 under Unity IL2CPP is an unrun go/no-go probe, asserting the NEGATIVE case |
| 26 | Dungeon instancing | **Accepted 2026-09-12 as the target model; NOT implemented.** Implements ADR-14 stage 6. Entry reuses `MsgEnterWorld` with a new **`party_id`**; there is no `MsgEnterDungeon`, because a second message type duplicates the auth, budget, rate-limit and error paths `handleEnterWorld` already owns. **The instance is keyed by the PARTY, not the content id** (`dungeon:party:{party_id} -> ServerInfo`): the first member allocates, the rest are handed the same address. **ADR-2 does not apply and must not be extended to cover it** - two servers on one `map_id` split a shared world, whereas each dungeon instance is a distinct logical world by design; keying by content would give the whole game one shared dungeon. Membership is verified against Nakama's `party_get` over the internal HTTP key **once per entry, never per tick**, and is **not mirrored** into the gateway or Redis - a mirror of an authority is a second authority that disagrees under partition. **A "checkpoint" here is the player at the boundary, not encounter progress**: a crash costs the run and nothing of the character, and the `dungeon_checkpoints` table named in `shared/CLAUDE.md` stays deferred, because it is only worth building once there is an encounter worth losing. **A dungeon server must not save `map_id` or position** - `player_states` holds one row per player and `PlayerSpawn` discards another map's coordinates, so a normal save would stamp the dungeon over the origin and silently teleport the player to a spawn point as the price of entering; the cost of that choice is that **position inside a dungeon is not durable**. The pod **shuts itself down** when the last member's 60s hold expires, because the pod is the only party that knows both facts and a pod outliving its party can never be allocated again. Return is the existing `MsgTransferMap`. **The measured allocation leak is CLOSED (2026-09-13):** a pod allocated and then never joined never satisfied decision 6 (`everHadPlayer` stays false) and Agones does not reclaim an Allocated pod, so the instance leaked. A second rule, `ShouldShutdownUnjoinedInstance`, is the **exact complement of decision 6 on `everHadPlayer`** -- the two can never both fire -- and releases a dungeon pod that has been `Allocated` (read from the sidecar's `status.state`, not assumed) for longer than `GAMESERVER_JOIN_DEADLINE_SECONDS` with no player and no handshake in flight. **90s, not the 30s join-token TTL the ADR proposed**: the gateway mints that token *after* allocating and after a 15s registration wait, so the last legitimate arrival is ~45s past `Allocated`. `Stopwatch`, never wall clock (#153). **A dungeon pod self-registers NOTHING** - `RegistrationService` writes `servers:map:{map_id}` for every server today and nothing gates it on mode, which on a dungeon pod would both advertise an instance to `FindServer` and, on a fleet pinning no map id, write the empty key. Notable knock-on: a dungeon fleet pins **no** `GAMESERVER_MAP_ID`, so it is the first fleet here that **should** carry spare Ready pods and ADR-18's `cluster.autoscaler` check must not fail it. Rejected: a new message type, content-keyed instances, mirrored membership, encounter checkpoints now, saving normally, a sweeper |
| 27 | Replication importance | **Accepted 2026-09-18.** Replication importance orders what is sent; it does not decide how much, and it is off by default. Extends ADR-13 and sits above the per-connection downlink budget; constrained by ADR-7 (unknown player ceiling) and the measurements in `BENCHMARK.md` Part XIII |
| 28 | 3D world | **Accepted 2026-10-02** (user decision: full 3D movement with jumping). The world is 3D: x/y stay the ground plane, z is height, and collision is static geometry shared by server and client. Ships in wire protocol version 3 with ADR-29..31; constrained by ADR-10 and ADR-19 |
| 29 | Skillshot combat | **Accepted 2026-10-02** (user decisions: action/skillshot combat, maximum rewind 200 ms). Projectiles are server entities, the client predicts its own, and hits are lag-compensated by at most 200 ms. Protocol version 3 |
| 30 | Gameplay extension | **Accepted 2026-10-02.** Gameplay grows through content and opcodes, not through the realtime schema. Protocol version 3 |
| 31 | Character roster | **Accepted 2026-10-02** (user decision: multiple character slots). Characters are a roster of slots per account; Nakama owns the roster and wallet, the game server owns character state, bag and equipment. Extends ADR-1 |
| 32 | Gameplay transport | **Accepted 2026-10-08** (user decision; the project is pre-release, so there is no TCP fallback and no rollback path to TCP). Realtime gameplay transport is KCP/UDP only. Supersedes every statement that gameplay runs over TCP by default with KCP as an opt-in (ADR-8 consequence 1, ADR-16 `--allocator-transport` note, ADR-21 item 1, root `CLAUDE.md` transport rows). Does not change ADR-3, ADR-22/25 or ADR-23 |
| 33 | Multi-game stack | **Accepted 2026-11-13** (owner decisions: several future games run on shared stacks; every recommended answer accepted; the existing game's id is `cuvara`). One backend stack serves many games: a game id travels with the session, the registry, the metrics and the Nakama data. Extends ADR-31 and ADR-19 |
| 34 | Economy core | **Accepted 2026-11-26** (owner decision: data-driven economy managed from the web hub). Every value is a catalog resource, every change is a changeset, and the hub publishes the catalog. Extends ADR-1, ADR-6, ADR-30, ADR-31 and ADR-33 |
| 35 | Engine hooks | **Accepted 2026-12-09** (owner decision: a customer owns the rule bodies of their game, the platform owns the engine). The engine reaches game rules only through static engine hooks, and a stub gate proves it. Extends ADR-10 and ADR-12; contract in `gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md` |
| 36 | Customer commands and content fields | **Accepted (approved-by: owner, 2026-12-22, via parent run lead)**; open questions in ADR-36 stay as follow-ups. Customer request opcodes **1000-1999** and push opcodes **2000-2999** on the existing command channel, disjoint from Cuvara requests 1-99 and Cuvara pushes (narrowed to 100-999; no shipped number moves); an unregistered customer opcode is answered `unknown_opcode`. Handlers are static bodies of a new `Shared.GameLogic.EngineHooks.CommandHooks`, read into a table at boot, so a customer adds a command with no engine change; v1 handlers reply and push to the caller and keep per-connection bytes, and change no world, store or economy state. Engine-enforced payload caps and an engine check of every value read back from the customer's reply before anything is sent, shared per-connection bucket plus 8 customer rate classes, `unknown_opcode` / `invalid_payload` / `rate_limited`, metrics without an opcode tag. Custom content fields are declared in `custom-fields.json`, carried inline under `custom`, validated at boot and by the builder with `CF` codes, and read through `ContentDatabase.CustomFields` (enum values by name, never by position; in v1 clients read `item` fields only, through an X3 Netcode reader). `wire.proto`, `protocol_version` and the join path do not change (D9 unaffected). Engine contract MINOR `0.2` -> `0.3`. Limits are proposals, not measurements |
| 37 | Social, moderation, matchmaking | **Accepted 2026-12-22 (owner, blanket approval; review round 1 revision confirmed via parent run lead); NOT implemented.** Amends ADR-3: the client may open a Nakama realtime socket for chat, notifications and the matchmaker only. Chat (zone room, party room, guild group channel, whisper as a game-scoped room, never a Nakama DM) passes `RegisterBeforeRt` hooks with the authoritative Nakama word list, a 200 UTF-16 unit cap, `*` masking, a per-user rate limit and a mute check; the SGL filter is advisory. Moderation records are game-scoped storage, plus one stack-level record for account bans (with `UsersBanId`); every check reads both. The gateway asks Nakama at `MsgAuth` and polls per-game and account moderation event cursors, fanning account bans and operator kicks out to every game in its scope and kicking through the unchanged `events:kick` `session_superseded` shape. Notifications are non-persistent. Friends and guilds are game-scoped behind RPCs. `RegisterMatchmakerProcessor` matches on summed party size, not ticket count. A matched group enters an instance as `party_id = m:<match id>`: **no `wire.proto` or `protocol_version` change** |

---

## ADR-27 — Replication importance orders what is sent; it does not decide how much, and it is off by default

**Status:** accepted 2026-09-18. Extends ADR-13 (which separated simulation rate from
replication rate) and sits above the per-connection downlink budget. Constrained by ADR-7
(the unknown player ceiling) and by the measurements in `BENCHMARK.md` Part XIII.

**Context.** The snapshot encoder already had a per-connection byte budget and, when it bit,
a priority order — self, then longest-deferred, then nearest. The proposal on the table was
to generalise that into importance-driven adaptive replication: score every entity per
connection, and let the score drive both the emission order and how often an entity is sent
at all.

Before building it, it was measured. Two numbers decided the shape of this ADR:

1. **Downlink is exactly linear in AOI population.** Bytes per entity per snapshot are flat
   at 24.77–25.00 across a 4× population range, so
   `KB/s per client = AOI population × 24.9 B × SIM_WORLD_HZ / 1000`. At 200 players that
   predicts 74.7 against a measured 75.0.
2. **Tiering saves 0.0% on the population that defines the published ceiling.**
   `ImportanceIntervalBench` runs the real encoder twice over one world. On `cluster` — 200
   players standing on each other, the shape Part IX and Part XIII both measured the ceiling
   on — every entity is a near player, every entity is top tier, and nothing is demoted. On a
   `realistic` shape it saves 44–46% at a bounded 200ms of staleness, but this server has no
   realistic population: its enemy AI is `Scaffolding/`, thirty mobs walking to the origin.

**Decisions.**

1. **Importance orders; it does not budget and it does not gate interest.** Three separate
   concerns, three separate knobs: `GAMESERVER_AOI_RADIUS` decides whether an entity is a
   candidate, `GAMESERVER_MAX_SNAPSHOT_BYTES` decides how much of one snapshot may be spent,
   and `GAMESERVER_IMPORTANCE` decides the order among candidates. Importance **cannot**
   rescue an entity that interest excluded — a boss telegraph outside the radius is a radius
   problem, not a scoring problem.

2. **Deferral age stays strictly above the score.** The starvation bound — max deferral is
   the size of the dirty set, independent of session length — is a consequence of the
   comparison being oldest-first. Folding age into a weighted sum would make fairness a
   function of the weights, so a weight change would silently retune it while every existing
   test kept passing, because they all run at zero. `Self` stays above both: it is the
   reconciliation anchor and the one state a client cannot interpolate.

3. **Eleven factors are named; four are implemented; seven are refused rather than ignored.**
   Party, PvP, boss/elite, quest, visibility, zone and interaction read gameplay systems this
   server does not have. Setting a weight on one **exits 2 at startup**: accepting it would
   let a manifest describe a policy the server cannot run and leave whoever wrote it reading
   their own configuration as if it had taken effect. Party is the sharpest case — parties
   live in Nakama and are consumed by the gateway, and inside a dungeon instance every
   occupant *is* the party, so the factor is degenerate exactly where the data would exist.

4. **Send intervals are configured in milliseconds, never in ticks.** A tick count means
   nothing without the rate that advances it, and that rate is deployment configuration. The
   conversion **rounds to nearest**, and flooring was tried first and was wrong: 133ms at
   15Hz is 1.995 ticks, so the middle band floored to 1, became "every tick", and still
   appeared in the banner and on `/status`. A policy whose middle band silently does not
   exist is worse than one that is 0.3ms late, and it was caught only by reading a running
   server's `replication_schedule` line — not by any test.

5. **An edge is never deferred.** Health and the action retrigger counter are occurrences,
   not states. Withholding one is not a late update, it is a dropped event: the next snapshot
   carries only the state afterwards, so the client never learns the hit or the swing
   happened. Position and facing are safe to defer; these are not — **except on the
   observer's own entity, which decision 9 exempts outright.**

6. **A keyframe never applies intervals.** A keyframe is the complete visible set and the
   client discards anything it does not list. Deferring there would not make an entity late,
   it would make it vanish until some later delta happened to carry it.

7. **The schedule applies on both encoder paths.** `GAMESERVER_MAX_SNAPSHOT_BYTES=0` is
   documented as disabling the budget; it must not also disable the schedule, which is a
   different concern. Gating one on the other was the first implementation and it meant a
   deployment could configure a policy that silently did nothing.

8. **Both ship OFF.** `GAMESERVER_IMPORTANCE=legacy` and
   `GAMESERVER_REPLICATION_SCHEDULE=off` are the defaults, and every deployment manifest sets
   them explicitly. Reordering what is shed, and withholding updates, are real behavioural
   changes, and turning them on is a decision a benchmark should make.

   **Re-decided 2026-09-21, and the original rationale below it is superseded rather than
   deleted, because it is quoted elsewhere.** It read: *"the measurement says they buy
   nothing on the only population this project has ever measured, and the two cheaper levers
   — a smaller AOI radius (a square law, already shipped) and field-level delta (an estimated
   44% of every entity's bytes, unmeasured) — are both larger."* **Both halves of that are
   now false**, and the decision survives them anyway:

   - *"They buy nothing"* was measured on a build where the feature did not work. Two defects
     (#370, Cuvara/Netcode#153) meant the schedule deferred the observer's own reconciliation
     anchor and the client manufactured an interpolation sample for every omitted entity.
     Fixed, `tiered` measures a real saving.
   - *"Field-level delta, an estimated 44%, unmeasured"* — it is **built and measured**: a
     controlled **32.2%**, not 44%, and the first `−73%` reading of it was a cross-build
     artefact. Tiering's **marginal** contribution on top of it is **12.5%**, not the 37% it
     showed against a no-field-delta baseline.

   **The decision is unchanged: OFF by default, supported per deployment.** The reasons are
   now different ones:

   - **The cost side moved more than the saving side.** #371 resolved the unexplained 3.9%
     enemy frozen-frame baseline that this issue was waiting on: it is **spawn churn, not
     replication** — 38.16% of frames in an entity's first 0.25s against 0.42% once
     established. So tiering's true marginal cost is smaller than `5.9 − 3.9` suggested, and
     its marginal *benefit* is also far smaller than 37%. Both numbers shrank.
   - **12.5% is not worth a behavioural default** that withholds state, when the deployment
     that wants it can set one environment variable.
   - **The population is still three players and five mobs.** `BENCHMARK.md` Part XVI §49
     already says this is a shape, not a capacity figure. Changing a default on it would be
     publishing a number this project has not earned, and a realistic measurement remains
     blocked on ADR-7's separate load-generator machine.

   Revisit when ADR-7 unblocks — with a population, not a shape. Nothing else about this
   decision needs to change first.

9. **The observer's own entity is never deferred, and that is a rule rather than a weight.**
   Amended 2026-09-18 after the first three-client play session on this feature. "Position is
   safe to defer" (decision 5) rests on the client interpolating or dead-reckoning it, which
   is true of every entity except the one the client is *predicting*. For self the position
   **is** the reconciliation anchor: withholding it does not delay a remote body by an
   interval, it lets the local prediction diverge for that interval and then corrects it in
   one visible step. Under `balanced` self scores 5 — distance 2 + type 3, with no HP or
   action edge to add — which is the 133ms band: predicting at 60Hz against an anchor
   arriving at 7.5Hz. Three clients reported `lastCorrection` going **0.0041 → 0.3333** the
   moment `tiered` was switched on, with fps at 170–280, `clamped=0`, `discarded=0` and
   `resyncs=0`, so it was neither framerate nor loss.

   The exemption lives in `DueNow`, not at the two call sites, and reuses the same `IsSelf`
   the priority sort uses — the sort has carried this rule since it was written ("a stale one
   reads as rubber-banding, the single most-noticed netcode artefact") and decision 2 above
   restates it, so the schedule shipping without it was the two halves of one policy
   disagreeing, not a missing idea.

   **`GAMESERVER_IMPORTANCE_W_TYPE=7` is not the fix**, though it also stops the stutter: it
   lifts *every* player over the top band, so it protects a player 49 units away exactly as
   much as the one being predicted, and gives back a third of the saving to do it (measured
   below).

10. **No band may be slower than the client can interpolate through, and that bound is a
    named constant.** Amended 2026-09-18, same session as decision 9 and found by the same
    three people: with self exempt the players were smooth and the mobs still stepped. A mob
    scores under 3, so it sat in the slowest band — 266ms — against a client holding
    `TargetDelay` 100ms plus `MaxExtrapolation` 50ms. Past 150ms the client has nothing left
    to interpolate towards, so the entity holds and then jumps.

    The ceiling meant to prevent this was `MaxIntervalMs = 500`, and the remark justifying it
    named 150 and wrote 500 — **the constant was 3.3x the number its own reasoning derived**,
    with the shipped band sitting between them. It is now
    `ClientInterpolationBudgetMs = 150`, and `Tiered` drops to two bands, because at a 15Hz
    world rate those are the only intervals that fit. A third band is available only from a
    faster world rate or a client that holds more; picking one anyway moves the cost to where
    nothing measures it. Measured price: 50% saving becomes 37% (Part XVI §48).

    **The budget lives in the other repository** (`InterpolationConfig` in the netcode
    package). Nothing in this build fails when a band is widened past what the client can
    absorb, and nothing in the client's build fails when its buffer is narrowed, so the
    constant is asserted here rather than assumed — `ScheduleFitsTheClientBudgetTests`. A
    failure there means the two moved apart; reconcile them rather than relaxing the bound.

    **Superseded in part by decision 11 (2026-09-23).** The ceiling is no longer the whole
    budget: `MaxIntervalMs` is now `ClientInterpolationBudgetMs − LinkSpreadAllowanceMs`
    = 105, because the paragraph above spends the client's entire cover on the scheduler and
    leaves the network none. The reasoning here — that a band slower than the client can
    interpolate through is a stutter, and that the constant belongs to the other repository —
    stands unchanged; only the arithmetic moved.


11. **The client's budget is shared with the network, so the schedule may spend only part of
    it — and at the shipped world rate that leaves tiering nothing to buy.** Amended
    2026-09-23, closing #413, which decision 10 created. Decision 10 set
    `MaxIntervalMs = ClientInterpolationBudgetMs = 150` and thereby asserted that the
    server may defer an entity for the client's **entire** cover. That is only true on a link
    that costs nothing. Every millisecond the network adds to the gap between two snapshots
    carrying one entity comes out of the same 150ms, and the scheduler had already spent all
    of it.

    Measured per-entity p99, arrival-timed, two runs each, no rate fit (see below on why not):

    | profile | clean | ±25ms | ±60ms | ±100ms |
    |---|---|---|---|---|
    | `off` (shipped) | 74–79 | 111–115 | 161–162 | 215 |
    | `tiered` | **148–150** | 176–178 | 218–223 | — |

    `tiered` reaches **148–150ms on loopback**, against 150ms of cover, before any network at
    all — the 17ms its 133ms band was meant to leave does not survive tick quantisation. The
    link's own share is 33–41ms at ±25 and 83–87ms at ±60. Hence
    `LinkSpreadAllowanceMs = 45` and `MaxIntervalMs = 150 − 45 = 105`.

    **The allowance is a choice about which link this server promises to serve, not a
    measured constant.** 45ms covers ±25ms of jitter and does not cover ±60ms. The server has
    no per-connection jitter estimate to adapt it with — ping/pong is 10s and liveness-only —
    so one conservative constant is the honest form until it has one.

    **The consequence is that `tiered` is inert at 60/15.** Emission is on world ticks, so at
    a 15Hz world rate the only intervals that exist are 66.7ms and 133.3ms. 105 sits between
    them, so every band clamps to one world tick and the profile collapses into `off`. This
    is forced by the world rate, not by the allowance: keeping two distinct bands under a
    105ms ceiling needs an allowance ≤17ms, i.e. a link under ~10ms of one-way jitter —
    loopback. **20Hz is the slowest world rate that separates them**, and 30Hz separates them
    more widely (1 and 3 ticks); the re-homed tests use 60/30 for margin, while the startup
    refusal below computes and recommends the true threshold rather than a round number.

    **`tiered` therefore stays in the tree, gated, rather than being removed.** The
    constraint is a property of the world rate, and `SIM_WORLD_HZ` is deployment
    configuration that may move; a feature that is correct at 30Hz and inert at 15Hz is not a
    feature to delete, it is one to bound. It was already OFF by default everywhere
    (decision 8), so nothing shipped regresses. What must not happen is the decision-4 failure
    repeating: a deployment sets `tiered`, reads a banner listing two bands, and gets one.
    The six deferral tests moved to a 60/30 rate where the mechanics they cover are live, and
    `TieringBuysNothingAtTheShippedWorldRate_AndNeedsAFasterOne` asserts the collapse
    deliberately instead of leaving it to be discovered on a running server.

    **A test asserting the collapse is not the same as a server that refuses it**, so
    `tiered` now **fails at startup** when the configured rates leave it no usable band —
    the same shape decision 3 uses for an unimplemented weight. The message names the
    configured intervals, the rates, the single wait they all resolve to, the ceiling with
    its derivation, and the world rate that would separate them. Two properties of it are
    load-bearing and both were established by a surviving mutation rather than by review:
    the collapse is computed with **the arithmetic the live path uses**, never from the
    declared millisecond values — `0ms` and `105ms` look distinct while both are served
    every world tick — and the recommended rate is checked to be one `SimulationRates`
    will actually accept. An unchecked version recommended `SIM_WORLD_HZ=16`, which does
    not divide 60, so the gate skipped itself and the collapse check answered false on an
    empty array: two vacuous trues, and an operator sent to a rate the server then rejects.

    **A second defect, found only because a live arm disagreed with a unit test.** The
    ceiling is in **base** ticks and emission is on **world** ticks, so an interval of N base
    ticks is really served on the next world tick at or after N — the true wait is always a
    whole number of world periods, and a ceiling landing between two of them rounds **up** and
    buys nothing. Setting `MaxIntervalMs = 105` changed the constant and **not the
    behaviour**: the unit tests read 105 while the server went on behaving as 133. It was
    invisible before because 133ms is exactly two periods at 60/15, so at a 150ms ceiling the
    rounding had nothing to do. `IntervalTicksFor` now takes `WorldEvery` and clamps on the
    wait an entity actually takes. Mutation N2 — quantisation removed, ceiling left at 105 —
    was killed by **1 of 9** tests, and that one was the live arm: **a ceiling change
    validated by unit tests alone ships as a no-op.**

    **This was measured on arrival gaps, not on the client's staleness estimator.** That
    estimator's two-anchor rate fit is in its known-bad regime on the development box
    (`skew` 25,448 ppm against `clockRatio` 1.0000 — the starved-frame-loop artefact recorded
    in `MEASUREMENT.md`), and a staleness reading taken from it here was on the point of being
    published as evidence for this very decision before the contradiction was noticed. The
    instrument is the gap between consecutive snapshots **carrying a given entity**, timed at
    arrival, independent of any fit. Its own guard is that an idle entity's gap runs to
    2076ms while snapshot cadence p99 stays at 75ms — 27× apart — so a run that has silently
    fallen back to timing the stream fails instead of agreeing.

    **The client is not the limit here.** A real Unity client on a 40ms one-way link with
    ±60ms of jitter held `snapshotsApplied` at 14.8/s, unchanged from a clean link, with
    `resyncs`, `rejected`, `dropped` and `clamped` all 0 and `rtt` 110ms median / 179ms p95.
    It survives a link far worse than the one tiering needs. The bound is the scheduler's
    budget arithmetic, not client robustness.

12. **At a world rate that separates the bands, `tiered` holds the cover on the served link
    and costs less than today; under byte pressure no schedule holds it, and the combined wait
    is its own gauge.** Added 2026-09-24, closing the measurement asks of #420 and #421
    (BENCHMARK.md Part XX).

    - **20Hz and 30Hz both work at ±25ms.** Per-entity p99 136.5ms and 141.1ms against 150.
      Both fail at ±60ms (12% of gaps past the cover), which decision 11 already said. What is
      new is that `off` at 15Hz fails at ±60 too (5.9%), and `off` at 20Hz does not.
    - **The bandwidth trade is priced.** `tiered` at 20Hz is 3.65 KB/s per client against
      5.08 for the shipped 15Hz `off`, 28% less, because the deferred class goes at 10Hz. The
      price is a 100ms median gap instead of 66.7ms for that class. That is walking players
      only: anything scoring ≥ 8 is sent every world tick and pays the faster rate in full.
    - **Nothing ships differently.** `SIM_WORLD_HZ` stays 15 and the schedule stays `off`
      (decision 8). The startup refusal already recommends 20Hz, and these numbers are what an
      operator taking that advice gets. Whether the client renders a 100ms gap smoothly
      was #423, which nothing on the wire can answer. It was then measured on a real client
      (BENCHMARK.md Part XXI): 20Hz `tiered` deferring 75 enemies to 100ms showed 0.00%
      frozen steady frames in 6.9M, the same as the every-tick control. A positive control
      past the cover, on the same probe and build, read 9.02%. So inside the budget really is
      invisible on a clean link. Enabling it is an operator's bandwidth-versus-tick-CPU call,
      not an open question.
    - **`MaxIntervalMs` does not reserve for shedding.** When the byte budget bites, it sets
      the gap by itself — 200–400ms at 120 bytes whatever the schedule does — so no reserve
      the schedule could hold back would restore the cover. The budget's protection is that
      it is a tail cap sized not to bite at known loads. What changes is that the bite is now
      visible.
    - **`max_update_gap_ms` is the combined figure, and it is a gap in milliseconds.**
      `max_state_age` counts base ticks, `max_shed_age` counts snapshots, and each is an age
      that stops where the other source starts. Measured, their sum read 300ms against a 356ms
      worst gap. The new gauge tracks, per entity, the wait from the later of its last send
      and the previous snapshot to the send that delivered what it was owed, whichever source
      withheld it. It is converted to ms in `TickLoop`, the one place that knows the base
      rate, so it cannot be misread in the wrong tick unit. `UpdateGapTests` pins it to the gap
      read off the encoded messages. Their encode stride is swept, because the first version
      assumed one encode per base tick and under-read every live gap by two base ticks while
      passing stride-1 tests.

**Consequences.**

- **The 47 % measured in Part XIV is entirely player demotion.** Swept in Part XIV §44:
  protecting players (`GAMESERVER_IMPORTANCE_W_TYPE=7`) takes cluster and spread to
  **0.0 %**, because every entity in both is a player. Only the `realistic` shape keeps
  anything — 40 of 55.9 points — and that shape does not exist on this server. The feature
  as shipped buys bandwidth by replicating player positions at 7.5 Hz; the mob-driven saving
  the proposal was about remains untested for want of mobs.
- **The case for this feature cannot be made from the bandwidth figure this project
  publishes.** 75.0 KB/s per client at 200 players is a worst-case-density number, and
  density is precisely where tiering has nothing to demote. Where tiering works — dispersed
  populations — the server already sits at 36.3 KB/s, inside ADR-7's mobile budget.
- **Measured live, three clients on one map, 60s per arm** (2026-09-18, develop @ `0008cc7`
  plus the decision-9 fix). `off`: 11.14 KB/s total, 3.71 per client, `lastCorrection`
  0.000–0.004. `balanced`+`tiered` before the fix: 4.76 / 1.59, `lastCorrection` **0.333** —
  57% cheaper and visibly stuttering. `tiered` + `W_TYPE=7`: 6.93 / 2.31, `lastCorrection`
  0.000–0.012 — smooth, but only 38% cheaper. With decision 9 the profile needs no weight
  override to stay smooth — and with decision 10's two bands it measures 7.03 / 2.34, a 37%
  saving that the client can actually absorb. Three players and five mobs is not a population
  to publish a figure from; it is a shape that exposed two rules, which is what it is
  recorded for.
- **A documented knob that compose never passed.** `GAMESERVER_IMPORTANCE_W_*` was described
  in `docker-compose.yml` for the whole life of the feature and never listed in the
  service's `environment:`, so setting one in `.env` was a silent no-op and `/status` went on
  reporting the unmodified profile. It read as "tried the knob, made no difference" — the
  same class of failure as decision 4's vanished middle band, and again invisible to every
  test, because the tests configure the server in-process and never go through compose.
- **Field-level delta has a kill switch, and it exists for measurement rather than policy.**
  `GAMESERVER_FIELD_DELTA` (default on) is the only way to obtain a control arm: the feature
  is otherwise gated by protocol version match alone, and the server refuses a peer whose
  version differs, so the control would be a client that cannot connect. Off emits valid
  protocol-2 frames — `changed_fields == 0` means "every field present" — so one client
  measures both arms. Without it the −73% measured live sat 30 points above the 43.4%
  ceiling its own bench establishes, unexplained and unexplainable.
- **`snapshot_max_state_age` is a new and separate gauge from `snapshot_max_shed_age`.** A
  not-due entity is not a shed entity, so the budget's bookkeeping is blind to schedule
  deferrals; reading one for the other reports a healthy zero while entities go stale. The
  two are not even in one unit — state age counts **base** ticks, shed age counts snapshots —
  and neither is the wait a client experiences; that is `snapshot_max_update_gap_ms`
  (decision 12).
- **Weights and intervals are only meaningful together.** `tiered` without importance weights
  is refused, because every score would be zero, every entity would land in the slowest band,
  and the result would be a uniform staleness increase wearing the name of a policy.
- The scoring path costs one struct-field compare per candidate when disabled, and the score
  is computed once per candidate and reused by the sort rather than recomputed.

---

## ADR-28 — The world is 3D: x/y stay the ground plane, z is height, and collision is static geometry shared by server and client

**Status:** accepted 2026-10-02 (user decision: full 3D movement with jumping). Ships in wire
protocol version 3 together with ADR-29..31. Constrained by ADR-10 (the shared simulation is
pure, deterministic, allocation-free C#) and ADR-19 (content is data on disk).

**Context.** Until protocol 2 the simulation was planar: `Vec2` positions, `MovementSystem`
clamping to a rectangle, no world geometry. The game needs terrain, multi-level spaces, walls
and jumping, and the client predicts movement with the same library the server runs, so any
3D model has to be deterministic on NativeAOT x64 and IL2CPP ARM64 alike.

**Decision.**

1. **Axis convention.** Wire `x`/`y` keep their protocol 2 meaning as the ground plane and a new
   `z` (EntitySnapshot field 14, InputMessage `aim_z`) is height. A renderer maps
   `(x, y, z)` to Unity `(x, z, y)`. Keeping x/y makes the change additive: a version 2 peer
   that ignores z still sees a correct top-down world.
2. **Character motor.** `Shared.GameLogic` gets a kinematic capsule motor: planar input
   direction times speed, gravity, a jump impulse honoured only when grounded, a step height
   and a slope limit. It is integrated with the same explicit-cast discipline as
   `MovementSystem` (no FMA contraction, no transcendental functions), so prediction and
   authority agree to the bit wherever their inputs agree.
3. **World geometry is static content.** Each map may have `content/maps/<map_id>.json`:
   bounds, a heightfield (regular grid, bilinear height), static axis-aligned boxes, and named
   spawn points and portals. The Unity client bakes it from the scene with an Editor exporter;
   the server loads it at boot and refuses to start on a map file that fails validation, as it
   does for items. Dynamic or rotated colliders are out of scope until content needs them.
4. **AOI stays planar.** Interest is a ground-plane radius (a cylinder). Height differences
   inside one map are small next to the AOI radius, and a planar grid keeps ADR-27 and the
   BENCHMARK Part XI measurements valid.
5. **Golden vectors are re-cut once.** The motor gets its own vector file; the planar
   `movement.json` keeps describing the version 2 path.

**Consequences.** Every position-bearing type gains a z. A map with no map file is a flat
plane at z = 0, which is the protocol 2 world, so existing tests and the dev stack keep
working before any map is authored. The map exporter is client-leg work.

## ADR-29 — Skillshot combat: projectiles are server entities, the client predicts its own, and hits are lag-compensated by at most 200 ms

**Status:** accepted 2026-10-02 (user decisions: action/skillshot combat, maximum rewind
200 ms). Protocol version 3.

**Context.** Aimed abilities and projectiles are judged against moving targets that each
client sees in the past (interpolation delay plus half the round trip). Without compensation a
shot that visibly hit misses on the server.

**Decision.**

1. **Projectiles are entities** (`ENTITY_TYPE_PROJECTILE`), simulated by `Shared.GameLogic`:
   position, velocity, radius, remaining range, owner. They replicate with velocity
   (EntitySnapshot fields 15-17) so receivers advance them between snapshots, and they are
   always due every world tick regardless of the ADR-27 schedule.
2. **The owner predicts its own projectile.** An input that fires carries `spawn_seq`; the
   server echoes it on the projectile entity to the owner's connection only, and the client
   swaps its predicted projectile for the authoritative one.
3. **Hit detection** is a swept sphere (the projectile's path this tick) against target
   capsules and against world geometry (ADR-28); geometry stops a projectile.
4. **Lag compensation.** The server records every damageable entity's capsule per tick in a
   ring buffer. An input carries `render_tick` + `render_alpha`, the instant the client was
   rendering remote entities at. Hits caused by that input (the projectile's first tick,
   instant-hit and ground-targeted abilities) are tested against targets rewound to that
   instant, interpolated between the two bracketing ticks. The rewind is clamped to **200 ms**
   behind the current tick; `render_tick = 0` means no rewind. Later projectile ticks test
   present-time targets, which is what the shooter sees once the projectile is in flight.
5. **The server never trusts a client origin.** Direction is derived from the caster's
   authoritative position to the aim point.

**Consequences.** The 200 ms cap bounds "shot around the corner" at the cost of high-latency
players leading their shots. The history buffer is sized from the critical tick rate and the
cap. PvP and PvE use the same path.

## ADR-30 — Gameplay grows through content and opcodes, not through the realtime schema

**Status:** accepted 2026-10-02. Protocol version 3.

**Context.** Through protocol 2 every new visible stat was a new EntitySnapshot field and
every new player action a new MsgType, each needing a coordinated server, Netcode and client
release plus a protocol bump. That cost would recur for every gameplay feature.

**Decision.**

1. **Stat block.** EntitySnapshot carries `repeated StatValue stats` keyed by content stat ids,
   complete on a keyframe or introduction and changed-only on a delta (bit `0x1000`), with
   `stats_removed`. Mana, level, cast progress and resistances are content.
2. **Status effects** replicate the same way (`statuses`, bit `0x2000`), keyed by content
   status ids. A status definition says whether it is periodic (DoT/HoT), a stat modifier
   (buff/debuff), crowd control (stun, root, silence, slow), or a combination.
3. **Abilities become effect lists.** An ability has a delivery (self, entity, ground area,
   projectile) and an ordered list of effects (damage, heal, apply status). New combinations
   are content.
4. **Command channel.** `MSG_TYPE_COMMAND` / `COMMAND_RESULT` / `SERVER_PUSH` (32-34) carry an
   opcode and opaque bytes. Each opcode's payload is defined in `Shared.GameLogic`'s
   `gameplay.proto` and encoded by a small dependency-free Protobuf-compatible codec in the
   same library, so the server and the Unity client use one implementation. Server tests prove
   the codec byte-compatible with `protoc` output. Netcode only moves bytes.
5. **Version gating.** All of the above is sent only to peers that advertised protocol 3.

**Consequences.** A new command is an opcode and payload in `gameplay.proto`, a server
handler, a client caller and a `Shared.GameLogic` tag: no Netcode release and no protocol
bump. The command router validates and rate-limits per opcode and answers unknown opcodes with
`unknown_opcode`.

## ADR-31 — Characters are a roster of slots per account; Nakama owns the roster and wallet, the game server owns character state, bag and equipment

**Status:** accepted 2026-10-02 (user decision: multiple character slots). Extends ADR-1.

**Context.** `player_states` is keyed by `user_id`, so an account can have one character, and
nothing of value (items, equipment) is persisted at all.

**Decision.**

1. **Roster in Nakama.** `character_list`, `character_create` and `character_delete` RPCs keep
   the roster (id, slot, name, created) in Nakama storage. The `gateway_token` RPC takes an
   optional `character_id`, checks it belongs to the caller, and puts it in the gateway JWT as
   `cid`; the gateway copies `cid` into the join token. A missing `cid` means the account's
   default character, which keeps every protocol 2 client working.
2. **Character state in the game DB.** Migration 002 adds `character_state` (keyed by
   `character_id`; adds `z`, `yaw`, `level`, `xp`), `character_items` (bag and equipment by
   instance id) and `item_grants` (idempotency). `player_states` stays readable until
   protocol 2 is retired (expand/contract): a character's first load falls back to the
   account's `player_states` row.
3. **Single writer (ADR-1).** The game server hosting the character is the only writer of
   `character_state` and `character_items`. Nakama is the only writer of wallet and stash.
   Moving value between them is a two-step transfer with an idempotency key, never a
   cross-database transaction.
4. **Grant-time persistence (ADR-6).** Granting, consuming or moving an item writes through
   immediately in one transaction keyed by a grant id; position and HP keep the 30 s sweep.

**Consequences.** One account can hold several characters, and items survive a crash.
Character creation rules (slot count, name rules) are content limits with placeholder values
until design supplies them.

---

## ADR-32 — Realtime gameplay transport is KCP/UDP only

**Status:** accepted 2026-10-08 (user decision; the project is pre-release, so there is no
TCP fallback and no rollback path to TCP). **Supersedes** every statement in this document
that gameplay runs over TCP by default with KCP as an opt-in: ADR-8 consequence 1, ADR-16's
`--allocator-transport` note, ADR-21 item 1, and the transport rows of the root `CLAUDE.md`
extension-seams table. Does not change ADR-3 (the gateway is a redirector), ADR-22/25 (the
sealed session) or ADR-23 (gateway-hop TLS).

**Context.** Two transports existed for the game-server hop: TCP (the default) and KCP over
UDP (opt-in via `--transport=kcp` / `GAMESERVER_TRANSPORT`, announced by the gateway through
`ALLOCATOR_TRANSPORT`). Every deploy path ran TCP, so the KCP path was the less-exercised one
while being the one the design targets for mobile networks (head-of-line blocking under loss).
Keeping both meant two code paths, a registry `transport` field whose empty value silently
meant TCP, and a deploy-time coupling — the Agones port `protocol:` and the transport env had
to be flipped together — that no test could see.

**Decision.**

1. **Hops.**

   | Hop | Transport |
   |---|---|
   | Client -> Nakama (meta: auth, economy, social) | HTTP/RPC (optionally TLS, ADR-24). Nakama's WebSocket is not used for gameplay |
   | Client -> Gateway (auth + redirect only, ADR-3) | **TCP**, optionally TLS (ADR-23). Unchanged |
   | Client -> Game server (realtime gameplay) | **KCP over UDP only** |
   | Client -> content (`/content`, ADR-19) | HTTP |

2. **One gameplay transport value.** `"kcp"` travels in the Redis registry hash
   `servers:id:{id}` field `transport` and in `EnterWorldResponse.transport` (field 3,
   unchanged). An empty, `tcp` or unknown value on a gameplay hop is a **hard error**, never a
   default: the gateway refuses to assign such a server (no join token is minted), and the
   client fails the connection naming the value.
3. **Switches removed.** `GATEWAY_TRANSPORT` / `--transport` (gateway) and
   `ALLOCATOR_TRANSPORT` / `--allocator-transport` are removed; the gateway always listens TCP,
   exits if `GATEWAY_TRANSPORT` is set to anything other than empty or `tcp`, and only WARNs on
   a leftover `ALLOCATOR_TRANSPORT`. The game server always listens KCP;
   `GAMESERVER_TRANSPORT` unset or `kcp` is accepted, anything else is fatal at startup.
4. **Wire profile.** Unchanged application framing (4-byte big-endian length + Protobuf,
   legacy JSON told apart by the first byte) carried in a KCP **stream**-mode session: nodelay
   1/10/2/1, window 128/128, MTU 1350, no FEC. The first frame is `MsgJoinToken`; the sealed
   handshake (ADR-22/25) follows when `GAMESERVER_SEALED=require`. KCP has no FIN, so a session
   with no inbound datagram for 60 s is closed (idle / dead-link sweep), and the listener caps
   sessions, sessions per IP, new-session rate and per-session datagram rate
   (`GAMESERVER_KCP_*`).
5. **Datagram key.** `TRANSPORT_KEY` stays an optional pre-shared AES-256 key (kcp-go
   compatible, 32-byte hex). Empty = plaintext datagrams plus a startup WARN, acceptable for
   dev only. Clients receive it as `-cuvara-transport-key <hex>` / `CUVARA_TRANSPORT_KEY`; Go
   tools (smoketest, loadtest, verify probe, integration tests) read env `TRANSPORT_KEY`.
   ADR-21's assessment of what the PSK is and is not still holds; authenticated
   confidentiality is the sealed session, not this key.
6. **Ports.** The game port (default 9000, published 9200 in compose) is **UDP**; the metrics /
   `/healthz` / `/status` / `/content` HTTP port stays TCP; the gateway client port 8000 stays
   TCP. Docker publishes `host:9000/udp`; Agones/k8s ports named `game` declare
   `protocol: UDP`; k3d publishes the Agones range with `/udp`; VPS firewalls open the game
   port as UDP only.

**Consequences.**

- **Liveness checks change shape.** A TCP connect to the game port is now always refused, and
  a UDP "probe" proves nothing (no handshake), so shell checks use the game server's HTTP
  `/healthz` for liveness and the registry `transport=kcp` for configuration. Reachability of
  the advertised UDP address is proven only by a real KCP join: the smoketest
  (`flow.smoke` in `deploy/k8s/verify`) and the verify probe.
- **Failures become timeouts.** UDP blocked by a firewall, a port published as TCP, a wrong
  advertised host, or a `TRANSPORT_KEY` mismatch all present the same way: `EnterWorld`
  succeeds and the join times out. `backend/docs/NETWORKING.md` has the troubleshooting table.
- **WebGL cannot play.** Browsers cannot open raw UDP sockets. A WebGL build can reach Nakama
  and the gateway but not a game server; supporting it needs a separate relay transport
  (e.g. WebSocket/WebTransport) and a new decision.
- **Local development over WSL2.** WSL2's NAT-mode localhost forwarding is a TCP mechanism; a
  Windows client against a stack inside WSL2 may need mirrored networking or the WSL VM's
  address as the advertised host.
- **Existing clusters must be re-mapped.** A k3d cluster created with the TCP-only
  `7000-7100` mapping registers healthy servers that no client can reach; `dev-up.sh` stops
  on it.

**Follow-up work.**

- **S** — Re-measure the k3d serverlb latency figure in `deploy/docs/K3S.md` (it was taken
  through the TCP proxy).
- **M** — Decide whether WebGL is a supported gameplay target; if so, a relay transport ADR.

---

## ADR-33 — One backend stack serves many games: a game id travels with the session, the registry, the metrics and the Nakama data

**2026-12-16 — Gateway tenant allocation scope.** A gateway can restrict allocation
to a tenant set with `GATEWAY_TENANT_SCOPE` (comma-separated game ids), overridden
by `--tenant-scope`. It uses the existing authenticated `gid` and registered
`game_id` contract; no new claim, hash field or wire message is introduced.
Every configured `GAMES` entry must belong to a configured scope or startup fails.
Empty scope preserves existing behavior; scoped requests are rejected before
registry access when outside the set. Unlabeled servers still belong only to
`cuvara`, so they are denied across all other tenant scopes. This is defense in
depth for one stack per tenant and a required boundary when Redis or a gateway
is shared. See gateway DESIGN, "Tenant allocation scope and the GameServerAllocation
seam", for the backend-neutral allocator and its later Agones mapping.

**Status:** accepted 2026-11-13 (owner decisions: several future games run on shared stacks;
every recommended answer below is accepted, and the existing game's id is `cuvara`). Extends ADR-31 (a claim
that Nakama mints after an ownership check and the gateway copies into the join token is
exactly the shape a game id would take) and ADR-19 (content is data on disk). Touches ADR-1
(one writer per datum), ADR-2 (one live server per `map_id`), ADR-3 (the gateway is a
redirector), ADR-4 (Redis is shared, durable state), ADR-5 (Redis Streams are the only
cross-server event path), ADR-7 (per-server capacity is unmeasured), ADR-18 (map fleets stay
at one replica), ADR-20 (the `events:kick` stream), ADR-25 (the identity key in the registry
hash) and ADR-26 (dungeon instances and the registration scope).

**Context.** The Studio OS hub binds each game and each environment to a cluster. To show
one game's servers, metrics and players on a cluster that carries several games, it needs a
game identity to filter by in three places: the Redis server registry, the Prometheus
metrics and the Nakama data. None of the three carries one today (see below). Until its legs
ship, the hub runs one game per cluster.

**Current state.** This is what the code at this branch's HEAD (develop @ `633a792`) does.
Paths are relative to `backend/`. Every `path:line` below was opened at that revision. Where
something does not exist, the entry names what was searched. A search of the `*.go`, `*.cs`,
`*.proto`, `*.sql`, `*.yaml`/`*.yml` and Dockerfile sources under `backend/` (generated code
excluded) for `game_id`, `gameid`, `GAME_ID`, `"gid"` and `tenant` finds no game identity
anywhere. Its only hits are the word "tenant" in unrelated comments, e.g.
`gameserver-dotnet/GameServer/Server/SimulationSchedule.cs:30`.

### 1. Game identity and the session

- **Nakama mints the gateway token.** The RPC id is `gateway_token`
  (`nakama/auth/token.go:15`, registered at `nakama/main.go:29`). It needs a client session:
  the user id comes from the Nakama context, and an empty one is refused
  (`nakama/auth/token.go:87-90`). It is rate-limited per user id in that Nakama process's
  memory, 0.2 calls/s with a burst of 5 (`nakama/auth/token.go:95-98`,
  `nakama/auth/ratelimit.go:29-30`). The optional payload carries only `server_id` and
  `character_id` (`nakama/auth/token.go:18-29`). A `character_id` must be on the caller's
  roster (`nakama/auth/token.go:112-126`). The token is HS256, signed with the first
  secret of `JWT_SECRET` (`nakama/auth/token.go:54-61`). Nakama reads that secret from its
  runtime env (`nakama/auth/config.go:41-45`). Lifetime is `constants.SessionTTL`
  (`nakama/auth/config.go:37`).
- **Claims.** `shared/jwt/jwt.go:26-38` is the whole claim set: `sub` (user id), `sid`
  (server id), `jti`, `cid` (character, ADR-31), `iat` and `exp`. A `jti` is generated
  whenever `sid` is non-empty (`shared/jwt/jwt.go:72-78`). That is every join token, and also
  a gateway token that the caller pinned to a server through the optional `server_id` field
  of the `gateway_token` payload (`nakama/auth/token.go:18-21`). The RPC passes that field
  through to signing (`nakama/auth/token.go:128`, signed at `:61` through
  `shared/jwt/keyring.go:97-101`). A gateway token without `server_id` carries no `sid` and no
  `jti`. The same struct serves the gateway token and the join token. There is no game claim,
  no `iss` and no `aud`. The C# game server parses the same claim names
  (`gameserver-dotnet/GameServer/Server/JwtValidator.cs:25`, `:33-45`).
- **Gateway, `MsgAuth`** (`gateway/server/server.go:806-948`). The order is:
  1. the protocol version check runs before the token is looked at (`:823-851`);
  2. the token is verified against the `JWT_SECRET` keyring (`:855`);
  3. `cid` is latched (`:866`);
  4. duplicate-login detection reads the user's existing session (`:871-907`);
  5. a new session is created (`:911`);
  6. the connection is marked authenticated with user and character (`:920`);
  7. the reply echoes the negotiated version (`:941`).

  The session key is `session:{user_id}` (`shared/constants/keys.go:5`,
  `gateway/session/manager.go:56`). Its JSON value holds `gateway_id`, `server_id`,
  `map_id`, `join_token_jti`, `created_at` and `last_activity`
  (`gateway/session/manager.go:15-30`). Neither the key nor the value names a game, so a user
  id has at most one session per stack.
- **Gateway, `MsgEnterWorld`** (`gateway/server/server.go:1076-1198`). A request whose
  `character_id` differs from the token's `cid` is refused (`:1103-1111`). The `map_id` is
  not validated. With an empty `party_id`, `req.MapID` goes straight to
  `transfer.AssignMapCharacter`. With a party, it goes in as the dungeon content id
  (`:1132-1136`). A search of the non-test Go under `gateway/` for any check on `MapID`
  (empty value, allow-list, format) finds none. A map id is therefore any string the client
  sends, and it succeeds only if a registry entry or an allocation serves exactly that string.
  After assignment, the session records `server_id`, `map_id` and the join token's `jti`
  (`:1166-1180`).
- **How a map id resolves to a server.** `AssignMapCharacter`
  (`gateway/transfer/map_assign.go:108-138`) does three things in order:
  1. calls `RegistryService.FindServer` (`:109`);
  2. refuses an entry whose transport is not `kcp` (`:113`);
  3. mints the join token (`:117`).

  `findServer` (`gateway/registry/registry.go:389-486`):
  1. reads the `servers:map:{map_id}` index (`:390`);
  2. refuses entries whose own `map_id` differs from the query (`:403-410`);
  3. skips every entry that is full (`:448`) and picks one of the rest (`:441-462`):
     - **one entry:** it is taken if it has spare capacity;
     - **several entries**, which is a split world and a violated ADR-2 invariant (logged at
       `:412-420`): the **lowest `ServerID`** with spare capacity is taken, and player count
       is ignored (`:441`, `:454-458`). The reason is in the comment at `:422-440` (#203):
       least-loaded would steer joiners into the emptier half and keep both halves alive,
       while a deterministic choice sends every gateway to the same half so the other drains;
     - the least-loaded comparison with a `ServerID` tie-break (`:459-461`) runs only for a
       second entry when `multiServer` is false. That cannot happen, because `multiServer`
       is true whenever there is more than one entry, so the branch is unreachable today;
  4. returns the pick (`:464-466`), or refuses when entries exist and every one is full
     (`:471-473`);
  5. calls the allocator only when no entry exists (`:475-483`).

  The Agones allocator selects a Fleet by **kind** (`map` or `dungeon`,
  `gateway/registry/agones_allocator.go:25-26`), not by map id. The map id only labels the
  result (`gateway/registry/agones_allocator.go:72-79`, `:224`). Defaults are namespace
  `rpg-realtime` and fleet `map-servers-dotnet-dev`
  (`gateway/registry/agones_allocator.go:46-47`). The k8s gateway sets
  `ALLOCATOR_FLEET_MAP=map-servers-dotnet-k8s` and
  `ALLOCATOR_FLEET_DUNGEON=dungeon-servers-dotnet-k8s`
  (`deploy/k8s/app/40-gateway.yaml:253-261`). If an allocated pod self-registers under a
  different map id, the assignment is refused and that map is not allocated again for a
  while (`gateway/registry/registry.go:659-670`).
- **Join token.** `GenerateJoinTokenCharacter` (`gateway/transfer/join_token.go:36-45`)
  signs `sub`, `sid` (mandatory, `:37-39`), `cid` and a fresh `jti`, with lifetime
  `constants.JoinTokenTTL` (`:40`). It signs with `JOIN_TOKEN_SECRET`, which is kept distinct
  from `JWT_SECRET` on purpose (`gateway/transfer/join_token.go:13-16`). The gateway refuses
  to start without it (`gateway/cmd/gateway/main.go:109-113`). On a join, the game server
  checks, in order:
  1. the protocol version (`gameserver-dotnet/GameServer/Server/GameServer.cs:1618`);
  2. the signature (`:1643`);
  3. that `sid` equals its own server id, with empty refused (`:1651`);
  4. that the `jti` has not been used before (`:1659`).

  Nothing on the join checks a map or a game. The `sid` pin is what ties a token to one
  server.
- **Wire messages** (`shared/proto/wire.proto`):
  - `AuthRequest{token=1, protocol_version=2}` (`:197-204`)
  - `AuthResponse{ok=1, user_id=2, error=3, protocol_version=4}` (`:207-218`)
  - `EnterWorldRequest{map_id=1, party_id=2, character_id=3}` (`:234-244`)
  - `EnterWorldResponse{server_addr=1, join_token=2, transport=3, error=4, reserved 5,
    server_public_key=6}` (`:253-302`)
  - `JoinTokenRequest{token=1, protocol_version=2}` (`:307-323`)
  - `JoinTokenResponse{ok=1, user_id=2, error=3, tick_rate=4, protocol_version=5,
    character_id=6}` (`:326-354`)
  - `TransferMapRequest{map_id=1}` (`:1039-1041`)

  No message carries a game id. The legacy JSON encoding mirrors these messages as Go structs
  with snake_case tags (`shared/messages/messages.go:267`, `:302`, `:318`, `:343`).
- **Protocol version.**
  - Go: `WireProtocolVersion = 3` (`shared/messages/messages.go:245`) and
    `MinSupportedProtocolVersion = 2` (`shared/messages/version.go:16`).
  - C#: `ProtocolVersion = 3` and `MinSupportedProtocolVersion = 2`
    (`gameserver-dotnet/GameServer/Net/WireProtocol.cs:106`, `:121`).
  - Unity client: the third copy is `Runtime/Protocol/WireProtocolVersion.cs` in the Netcode
    repository, named at `shared/messages/messages.go:241-244`. It was not opened for this
    ADR.

  The bump rule bumps for "a message or field that a receiver MUST act on to stay correct"
  (`shared/proto/wire.proto:115-129`). It explicitly does not bump for an optional field
  whose default old peers decode and handle as before (`shared/proto/wire.proto:130-140`).
  C# restates the same rule (`gameserver-dotnet/GameServer/Net/WireProtocol.cs:92-99`).

### 2. The Redis server registry and the event streams

- **Registry keys.** `servers:id:{server_id}` is a HASH whose TTL is the heartbeat TTL.
  `servers:map:{map_id}` is a SET of server ids with no TTL
  (`shared/storage/redisstore/registry.go:15-31`; prefix `servers:` at
  `shared/constants/keys.go:6`). The C# side repeats the prefixes as literals
  (`gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:26-27`, `:110-111`). The
  map id is the only partition of the index (`shared/storage/redisstore/registry.go:71`).
- **Hash fields.** The fields are `server_id`, `map_id`, `addr`, `transport`, `capacity`,
  `player_count` and `identity_key` (`shared/storage/redisstore/registry.go:20-24`; C#
  constants at `gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:30-39`). Both
  sides declare them a cross-language contract that changes in one commit or not at all
  (`shared/storage/redisstore/registry.go:20-24`,
  `gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:18-21`). The Go value type is
  `storage.ServerInfo` (`shared/storage/interfaces.go:40-67`).
- **Writers.** The C# game server writes its own entry: HSET of all seven fields, then
  EXPIRE, then SADD into the map index
  (`gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:116-150`). The SADD runs
  only under `RegistrationScope.MapIndexed`, so a dungeon pod writes the hash but never joins
  `servers:map:` (`:125-145`). `player_count` is written by an EXISTS-guarded script that is
  identical in Go and C# (`shared/storage/redisstore/registry.go:33-41`,
  `gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:41-52`). The Go `Register`
  (`shared/storage/redisstore/registry.go:75-96`) writes the same layout. The gateway does
  not write an entry for a server it allocated; it waits for the pod's own entry
  (`gateway/registry/registry.go:358-365`).
- **Server ids.** A game server's id is `--server-id`, else `GAMESERVER_ID`, else
  `POD_NAME`, else a random `gs-<9 hex>`, 12 characters in all: the `[..12]` slice cuts the
  whole `$"gs-{Guid.NewGuid():N}"` string, not the GUID
  (`gameserver-dotnet/GameServer/Program.cs:31`).
  Under Agones the GameServer name is the id: the allocator returns it and the pod registers
  under it (`gateway/registry/agones_allocator.go:215-218`). The compose stack defaults it
  from the map id alone, `gs-dotnet-${GAMESERVER_MAP_ID}` (`deploy/docker-compose.yml:416`).
  Nothing checks that an id is unique. The same id is the registry key
  (`servers:id:{server_id}`), the join token's `sid` (section 1), the session's `server_id`,
  the key of the gateway watcher's known-server map (`gateway/registry/watcher.go:61`, events
  at `:159`), the target of `server_down` eviction (`gateway/server/server.go:382-397`) and
  the kick consumer group `gs:{server_id}` (above, and below under event streams).
- **Readers.** The gateway reads by map (`FindByMapID`,
  `shared/storage/redisstore/registry.go:145-173`, which prunes dead ids from the set at
  `:170`) and by id (`GetServer`, `:132-143`). `infoFromFields` turns an absent field into
  its zero value (`shared/storage/redisstore/registry.go:198-212`).
- **Other gateway keys.** The dungeon index uses `dungeon:alloc:{party_id}` and
  `dungeon:party:{party_id}` (`shared/storage/redisstore/dungeon.go:13-24`). Sessions use
  `session:{user_id}` (section 1). Neither has a game component.
- **Event streams.** A stream's key is `events:{name}` (`shared/constants/keys.go:7`,
  `shared/storage/redisstore/stream.go:259-261`, C#
  `gameserver-dotnet/GameServer/Events/RedisEventStream.cs:41`). Each entry has the fields
  `type` and `payload` (`shared/storage/redisstore/stream.go:20-21`,
  `gameserver-dotnet/GameServer/Events/RedisEventStream.cs:44-47`). Both sides trim at
  `MAXLEN ~ 30000` (`shared/storage/redisstore/stream.go:68`,
  `gameserver-dotnet/GameServer/Events/RedisEventStream.cs:54`). The streams in use:
  - **`events:game`** (`shared/constants/keys.go:11`).
    - The C# server publishes `entity_killed`
      (`gameserver-dotnet/GameServer/Server/GameServer.cs:2976`) with payload
      `{victim_id, victim_type, killer_id, map_id, server_id}`
      (`gameserver-dotnet/GameServer/Events/EventPublisher.cs:9-14`, published at `:102-108`).
    - The gateway's registry watcher publishes `gateway:server_down` with payload
      `{server_id, map_id}` (`gateway/registry/watcher.go:31`, `:35-38`) onto the same stream
      through an adapter (`gateway/cmd/gateway/main.go:595-606`). The watcher's own comment
      still calls this a Pub/Sub channel (`gateway/registry/watcher.go:30`).
    - The gateway relay consumes the stream in consumer group `gateway`
      (`gateway/cmd/gateway/main.go:191`, `gateway/events/relay.go:16`, `:90`). It acts only
      on `server_down` and logs every other event (`gateway/server/server.go:353-366`,
      `:376-398`).
  - **`events:kick`** (`shared/constants/keys.go:13-15`).
    - The gateway publishes `session_superseded` on a duplicate login
      (`shared/constants/keys.go:18`, `gateway/server/kick.go:42-44`), with payload
      `{user_id, server_id, jti, old_gateway, new_gateway}` (`gateway/server/kick.go:13-19`).
    - The publish is skipped when the old session has no `server_id` or no `jti`
      (`gateway/server/kick.go:24-26`), i.e. when it never entered a world.
    - The C# mirror of the payload is `SessionSupersededPayload`, which must stay
      field-for-field identical to the Go struct; the normative description is
      `gameserver-dotnet/docs/API.md` (`gameserver-dotnet/GameServer/Events/KickEvents.cs:6-25`,
      `docs/API.md:93-109`). Its parser refuses a payload without `user_id`, `server_id` or
      `jti` (`KickEvents.cs:61-62`).
    - Each game server reads it in its own consumer group `gs:{server_id}`
      (`gameserver-dotnet/GameServer/Events/RedisKickConsumer.cs:54-57`, `:119`) and drops
      entries for other server ids (`:224`). It then kicks only the connection whose stored
      join-token `jti` equals the event's (`gameserver-dotnet/GameServer/Server/GameServer.cs:2380-2389`,
      wired at `gameserver-dotnet/GameServer/Program.cs:1242`), so a late event is a no-op.
  - **`events:gateway_kick`** (`shared/constants/keys.go:22-25`).
    - The gateway publishes the same payload, gateway to gateway, only when the old session
      belongs to another gateway (`gateway/server/kick.go:52-54`, `:63-65`).
    - Each gateway instance reads it in its own group `gw:{gateway_id}`
      (`gateway/server/kick_consumer.go:19-20`, `:77`) and keeps only events whose
      `old_gateway` names it (`:129-131`).
    - It then closes the local connection **by user id alone** (`:139`). There is no `jti`
      check, although the type's comment claims "the same idempotency through the jti guard"
      as the C# consumer (`:25-27`). The callback type takes only a user id (`:45`).
  - **Local connection tracking on the gateway.** The gateway keeps one map from user id to
    connection, `userConns` (`gateway/server/server.go:103`), maintained by `trackUser`,
    `untrackUser` and `findUserConn` (`:567-590`). Every eviction path looks a connection up
    by user id only:
    - the cross-gateway kick, `FindAndCloseConnection(userID)` (`:596-603`);
    - the same-gateway duplicate-login kick in `handleAuth` (`:877`, `:884-885`) through
      `kickLocalUser(userID)` (`:979-987`);
    - session cleanup on disconnect (`:656`).

  No stream key, group or payload has a game field. Kick events are partitioned by server
  id or gateway id, and inside a gateway by user id. `events:game` is not partitioned at all.

### 3. Metrics

- **Gateway.** `gateway/metrics/metrics.go:146-212` defines 15 metric families, all named
  `gateway_*`. Their only labels are:
  - `result`: auth, enter_world, allocations, session_checks, kick_publish;
  - `reason`: rate_limited;
  - `transport` and `cipher`: the two transport gauges.

  The Go runtime and process collectors are registered as well
  (`gateway/metrics/metrics.go:254-255`). No gateway series carries a map, server or game
  label.
- **Game server.** One OpenTelemetry meter, `rpg.gameserver`
  (`gameserver-dotnet/GameServer/Observability/GameMetrics.cs:66`), publishes 60 distinct
  instrument names in that file. The exporter turns them into Prometheus names
  (`GameMetrics.cs:6-30`). The constructor takes one `mapId` (`GameMetrics.cs:163`, called
  from `gameserver-dotnet/GameServer/Program.cs:857`). Most instruments carry `map_id` plus
  at most one small enumerated label (`group`, `reason`, `outcome`, `generation`,
  `transport`/`cipher`). The tags do **not** all come from one place:
  - **Built in the constructor:** the `TagList` fields (`GameMetrics.cs:168-190`), the
    per-reason input-rejection lists (`:400-409`), and `_mapTagArray`, a separate one-element
    array that the GC, process and players-online observables pass (`:168`, `:612-637`,
    `:1445`).
  - **Built outside the constructor:**
    - the GC collection counts compose a new tag pair on every observation, copying
      `_mapTagArray[0]` and adding `generation` (`:640-646`);
    - the transport-posture gauges use `_transportTags`, set in `SetTransportPosture`
      (`:882-889`) and empty until that call (`:869`);
    - the KCP reason-labelled observables call `KcpTags(reason)`, which builds a fresh list
      from `_mapId` on each observation (`:913`, used at `:932-962`);
    - rejected commands build their list lazily per reason, through `GetOrAdd` from `_mapId`
      (`:1415-1416`).
  - **Recorded with no `map_id`:**
    - `gameserver.player.saves`, labelled only `status` (`:171-172`);
    - `gameserver.events.published`, labelled only `type` (`:1060`);
    - `gameserver.events.dropped` (`:1063`) and `gameserver.events.publish_failures`
      (`:1066`), which carry no tag at all;
    - the `gameserver.entities` gauge (registered at `:536-538`), whose observation passes no tag
      (`:1447-1451`).

  So adding a label means touching each of these paths, not only the constructor. A search
  of `GameMetrics.cs` for `server_id` finds no server or pod label.
- **Scrape and use.**
  - `deploy/monitoring/prometheus.yaml` scrapes static targets that each get one label,
    `service` (`:57-117`), plus one external label, `env: dev` (`:44-45`).
  - The dashboard and the alert rules group by `map_id`
    (`deploy/monitoring/dashboards/rpg-gameplay.json:35`, `:54`;
    `deploy/monitoring/alerts.yaml:38-78`).
- **Cardinality today.** A pod's `map_id` is a single constant, so the number of
  game-server series grows with the number of live map servers on the stack. The map fleet
  runs one replica (`deploy/agones/fleet-map-dotnet-dev.yaml:49-57`).

### 4. Nakama data

- **Accounts.** The plugin registers after-authenticate hooks for device and email, and a
  before-authenticate hook for email (`nakama/main.go:32-40`). After a login it makes sure a
  profile object exists in collection `player`, key `profile`
  (`nakama/auth/profile.go:15-20`, `:42`, `:103-111`). The profile holds `level`,
  `created_at` and `display_name` (`nakama/auth/profile.go:26-31`). The account is Nakama's
  own user id, and nothing in the plugin scopes it.
- **Character roster (ADR-31).** Collection `characters`, key `roster`, one object per user
  (`nakama/character/character.go:49-54`). It is served by RPCs `character_list`,
  `character_create` and `character_delete` (`nakama/main.go:74-89`), and `gateway_token`
  checks ownership against it (`nakama/auth/token.go:117`). On the game server, the default
  character's id is the user id
  (`gameserver-dotnet/GameServer/Persistence/CharacterStore.cs:126-130`).
- **Wallet and rewards.**
  - There is one currency key, `gold` (`nakama/economy/reward.go:57`,
    `nakama/economy/reward_batch.go:202`).
  - `reward_kill` (`nakama/economy/reward.go:15`) takes `{user_id, victim_id, map_id}`
    (`:21-25`).
  - `reward_kills` (`nakama/economy/reward_batch.go:25`) takes
    `{user_id, kills, map_id, batch_id}` (`:59-67`). It is made idempotent by a receipt in
    collection `reward_receipts`, keyed by `batch_id`, written in the same transaction as the
    wallet update (`:46`, `:188-209`).
  - Wallet ledger metadata records `map_id` (`nakama/economy/reward.go:58-62`,
    `nakama/economy/reward_batch.go:203-208`).
  - The mutation RPCs refuse client sessions (`nakama/economy/caller.go:30-41`). The game
    server calls them with `NAKAMA_HTTP_KEY` in the URL
    (`gameserver-dotnet/GameServer/Nakama/NakamaClient.cs:112`, `:204`). It reads that key at
    `gameserver-dotnet/GameServer/Program.cs:144`, defaulting to `defaulthttpkey`.
- **Leaderboards.** There is one leaderboard, `kills_alltime`: authoritative, descending,
  incremental, never reset (`nakama/economy/leaderboard.go:16`, `:94-102`). It is reached
  through `submit_kill` (`:112`) and `get_leaderboard` (`:166`). `reward_kills` writes it as
  well, after the wallet commit (`nakama/economy/reward_batch.go:258-259`).
- **Server-to-server calls carry no game source.** Three RPCs are called with the HTTP key,
  so the call has no client session and no session vars:
  - `submit_kill` takes `{user_id}` only (`nakama/economy/leaderboard.go:114-117`), checks
    the caller (`:128`) and writes `kills_alltime` for that user (`:142-150`). Its C# caller
    is `NakamaClient.SubmitKillAsync`, which sends only the user id
    (`gameserver-dotnet/GameServer/Nakama/NakamaClient.cs:68-74`, DTO at `:274-277`). A
    search of `gameserver-dotnet/` finds no caller of `SubmitKillAsync` or `RewardKillAsync`
    outside that file. The class comment calls the pair legacy, kept for compatibility
    (`NakamaClient.cs:12-13`), and the live path is the batcher's `RewardKillsAsync`
    (`gameserver-dotnet/GameServer/Nakama/KillRewardBatcher.cs:222`). The RPC itself stays
    registered (`nakama/main.go:49-51`).
  - `reward_kill` and `reward_kills` take the payloads listed above under wallet and
    rewards.
  - `party_get` is the only party RPC that both a client session and the gateway may call
    (`nakama/social/party.go:606-618`). The gateway sends `{party_id}` only
    (`gateway/transfer/party.go:189`), over the HTTP key (`:198`), from the dungeon entry
    path (`gateway/transfer/dungeon.go:100`). The request type has the one field
    (`nakama/social/party.go:489-491`).
  - Every one of these handlers decodes with plain `json.Unmarshal`
    (`nakama/economy/leaderboard.go:132`, `nakama/economy/reward.go:48`,
    `nakama/economy/reward_batch.go:151`, `nakama/social/party.go:534`), and a search of
    `nakama/` for `DisallowUnknownFields` finds none. An unknown payload field is therefore
    ignored, not refused.
- **Party.** Four storage-backed RPCs, `party_create`, `party_join`, `party_leave` and
  `party_get` (`nakama/main.go:56-72`), with a cap of 4 members
  (`nakama/social/party.go:70`). Data lives in collections `party` and `party_member`
  (key `current`) (`nakama/social/party.go:77-84`). The gateway calls `party_get` over
  `runtime.http_key` (`nakama/main.go:56-58`).
- **Absent.** The plugin imports only `auth`, `character`, `economy` and `social`
  (`nakama/main.go:12-15`), and `social` is party only. There are no friends, chat,
  groups/guilds, matchmaking or notifications. Every collection, key and leaderboard id
  above is an unprefixed Go constant.

### 5. The game-state database

- **Tables.** The game-state schema has four tables:
  - `player_states`, keyed by `user_id`
    (`deploy/db/migrations/gamestate/001_init.sql:15-26`);
  - `character_state`, keyed by `character_id`, with `user_id`, `map_id`, position, `hp`,
    `level` and `xp` (`deploy/db/migrations/gamestate/002_characters.sql:26-41`);
  - `character_items`, keyed by `instance_id`, with a foreign key to the character
    (`:51-75`);
  - `item_grants`, keyed by `grant_id` (`:79-87`).

  No table has a game column. The only scoping columns are `user_id`, `character_id` and
  `map_id`.
- **Migrations.**
  - The numbered SQL is embedded in the server
    (`gameserver-dotnet/GameServer/Persistence/Migrations/001_init.sql`,
    `002_characters.sql`). `Migrator` applies it, recording versions in a `schema_migrations`
    table and holding a session-level advisory lock
    (`gameserver-dotnet/GameServer/Persistence/Migrator.cs:46-56`, `:68`, `:102-108`).
  - Two paths run it: every game server at boot when `GAME_DB_URL` is set
    (`gameserver-dotnet/GameServer/Program.cs:964-974`), and the one-shot `--migrate-only` /
    `GAMESERVER_MIGRATE_ONLY` step (`Program.cs:165`, `:687-700`;
    `gameserver-dotnet/GameServer/ServerEnv.cs:155`).
  - Ops copies sit under `deploy/db/migrations/gamestate/`. `deploy/db/init-gamestate.sql`
    is a first-boot seed only (`:1-19`).
- **Connection.** Each process gets one DSN (`gameserver-dotnet/GameServer/Program.cs:162`),
  from Secret key `game-db-url` (`deploy/agones/fleet-map-dotnet-dev.yaml:463-467`). That
  database is a separate Postgres instance from Nakama's meta DB
  (`deploy/k8s/data/postgres-game.yaml`, `deploy/k8s/data/postgres-meta.yaml`).

### 6. Content

- **Location and loading.**
  - The directory is `--content-dir`, else `CONTENT_DIR`, else found by walking upward
    from the binary (`gameserver-dotnet/GameServer/Program.cs:888-889`).
  - Boot is refused when content is missing (`:891-898`) or invalid (`:900-916`).
  - The content hash is logged (`:903-907`) and served at `/content` (`:1263`;
    `gameserver-dotnet/GameServer/Observability/MetricsEndpoint.cs:248`).
  - Map geometry is `content/maps/<map_id>.json`, and a flat world is used when that file
    is absent (`Program.cs:918-933`).

  Today's tree is `content/{abilities,items,loot,stats,statuses}.json` plus
  `content/maps/dev_arena.json`. It is one directory and one set. No setting names a game,
  and there is no per-game subdirectory.
- **Image.** `deploy/docker/Dockerfile.gameserver-dotnet` copies the whole `content/`
  directory into the image at `/app/content` (`:64-75`). The fleet runs one image,
  `rpg-mmo/gameserver-dotnet:dev` (`deploy/agones/fleet-map-dotnet-dev.yaml:131`).
- **Per-fleet configuration.**
  - The map fleet sets `GAMESERVER_MODE=map` and `GAMESERVER_MAP_ID=map_01`
    (`deploy/agones/fleet-map-dotnet-dev.yaml:185-188`;
    `deploy/k8s/app/50-fleet-map.yaml:114-117`).
  - The dungeon fleet pins no map id (`deploy/k8s/app/60-fleet-dungeon.yaml:6-7`).
  - The server falls back to `map_01` when the map id is unset
    (`gameserver-dotnet/GameServer/Program.cs:30`).
  - Map fleets run `replicas: 1` because every pod carries the same map id
    (`deploy/agones/fleet-map-dotnet-dev.yaml:49-57`).
- **Shared.GameLogic.** The package is `com.rpgmmo.shared-gamelogic` 0.7.0
  (`gameserver-dotnet/Shared.GameLogic/package.json:2-3`). One copy of it is used by both
  server validation and client prediction (`Components/GameConstants.cs:3-7`).
  - **Generic and driven by content:** the definition types loaded from content
    (`Content/AbilityDefinition.cs`, `ItemDefinition.cs`, `StatDefinition.cs`,
    `StatusDefinition.cs`, `ContentDatabase.cs`), world geometry (`World/`), and the
    systems in `Systems/` (motor, movement, AOI, projectile, status, ability, validation).
  - **Compiled-in game rules that are not content:** `GameConstants`, i.e. attack range
    3.0, attack cooldown 500 ms, minimum damage 1, default map 1000×1000, AOI radius 50 and
    tick rate 15 (`Components/GameConstants.cs:93-142`). Also the command opcodes
    (`Gameplay/GameplayOpcodes.cs:15-36`) and their `Gameplay/gameplay.proto`.

### 7. Isolation today

- **Redis.** Each stack has one Redis.
  - The gateway opens one client and uses it for sessions, the registry, the streams and the
    dungeon index (`gateway/cmd/gateway/main.go:188-198`).
  - Every game server uses `REDIS_ADDR` (`gameserver-dotnet/GameServer/Program.cs:168`).
  - Keys have no namespace beyond the prefixes in section 2.
- **Databases.** Every game server on a stack uses one game-state DSN (section 5). Each stack
  has one Nakama and one meta database (section 4).
- **Secrets.** Each is a single value in one Secret per stack
  (`deploy/k8s/app/30-secret-template.yaml:42-71`):
  - `JWT_SECRET`: Nakama signs gateway tokens with it and the gateway verifies them with it
    (`gateway/server/server.go:855`).
    - It is also Nakama's session encryption key and, with a suffix, its refresh key
      (`deploy/k8s/data/nakama.yaml:165-166`, `deploy/docker-compose.yml:154-155`). The k8s
      bring-up requires Nakama's value and the app tier's to be equal
      (`deploy/k8s/data/README.md:296-300`, `:316-317`).
    - It is injected into every game-server pod: `deploy/agones/fleet-map-dotnet-dev.yaml:277-281`,
      `deploy/k8s/app/50-fleet-map.yaml:193-197`, `deploy/k8s/app/60-fleet-dungeon.yaml:240-244`
      and `deploy/docker-compose.yml:380`.
    - The game server reads it (`gameserver-dotnet/GameServer/Program.cs:151`) and uses it
      only for two startup warnings: unset (`:826-829`) and equal to `JOIN_TOKEN_SECRET`
      (`:846-850`). It also copies it into `GameServerOptions.JwtSecret` (`Program.cs:1117`,
      declared at `gameserver-dotnet/GameServer/Server/GameServer.cs:248`), which a search
      of `GameServer/` finds no reader of.
    - So a compromised game-server pod can already forge a gateway token for any user id,
      which the gateway accepts. The fleet comment that keeps `JOIN_TOKEN_SECRET` distinct
      gives the opposite reason, "a compromised pod must not be able to forge client auth
      tokens" (`deploy/agones/fleet-map-dotnet-dev.yaml:282-286`), while the pod holds the
      secret those tokens are signed with.
  - `JOIN_TOKEN_SECRET`: the gateway signs with it and every game server verifies with it
    (`Program.cs:156`, `:833-844`). Because the game server checks only signature, `sid`
    and `jti` (section 1), whoever holds this secret can mint a join token for any server on
    the stack.
  - `TRANSPORT_KEY`: the datagram pre-shared key.
  - `NAKAMA_HTTP_KEY`: the server-to-server key for Nakama (`Program.cs:144`).
- **Rate limits.**
  - Gateway: connections per minute per source IP, and messages per second per connection
    (`gateway/cmd/gateway/main.go:61-62`, `:388-389`).
  - Nakama: `gateway_token` per user id, per Nakama process
    (`nakama/auth/ratelimit.go:29-51`).

  None of these limits is per game.
- **Orchestration.** Each kind (`map`, `dungeon`) maps to one fleet in one namespace
  (section 1).
- **Where isolation exists.** Isolation exists between environments, not between games.
  `deploy/environments.tsv:25-28` reserves a deploy directory, compose project, name prefix
  and port set for each environment, and `deploy/preflight-isolation.sh` enforces those rows.

### 8. What a rollout must keep working for the existing single game

- **An absent claim already has a meaning.** A token without `cid` means the account's
  default character, and readers must tolerate the claim being absent
  (`shared/jwt/jwt.go:30-35`).
- **Version negotiation.**
  - The admitted window is [2, 3] (section 1).
  - The configured minimum defaults to 0 on the gateway
    (`gateway/cmd/gateway/main.go:63`) and on the game server
    (`gameserver-dotnet/GameServer/Program.cs:42-44`). At 0, unversioned peers are admitted
    and counted (`shared/messages/version.go:30-41`).
  - Servers echo the peer's own version back when it is inside the window
    (`shared/messages/version.go:98-116`).
- **Legacy JSON.** It is still accepted and is told apart from Protobuf by its first byte
  `{` (`shared/messages/codec.go:17-35`). A new message field therefore exists both in
  `wire.proto` and in the Go JSON struct (section 1).
- **Registry tolerance.** An absent hash field reads as its zero value
  (`shared/storage/redisstore/registry.go:198-212`). Entries are written by the C# server
  and read by Go with no translation layer (section 2).
- **Defaults the single game runs on.**
  - map id `map_01` (`gameserver-dotnet/GameServer/Program.cs:30`);
  - map fleet `map-servers-dotnet-dev` (`gateway/registry/agones_allocator.go:47`);
  - one leaderboard id, one currency key and fixed collection names (section 4);
  - one content directory baked into one image (section 6).
- **Not verified here.** Which map id strings shipped Unity clients send is client-side
  code in other repositories.

**Decision.** Accepted 2026-11-13. Every `Recommendation` and `Recommended` choice in D1 to
D8 is the accepted one, and the owner's answers are recorded under **Owner decisions** at
the end of this ADR.

Terms used below:

- A **game id** is a short, stable slug: `^[a-z][a-z0-9]{1,23}$`, lowercase letters and
  digits only, 2 to 24 characters. The ids `gs`, `map` and `dungeon` are reserved and refused by the validators because default-game server ids and fleet-derived pod names already start with `gs-`, `map-` and `dungeon-`. The id `other` is reserved as well: the gateway metrics label `game` buckets every unknown game as `other`. The alphabet is the intersection of every place the id
  is joined into a name, so it is used as is everywhere and never needs a mapping:
  - **Kubernetes and Agones names** (fleet, GameServer, pod, namespace, Secret) must be
    RFC 1123 labels: lowercase alphanumerics and `-`, at most 63 characters. `_` is not
    allowed there, which is why the id has none.
  - **Upper-cased into env var names** (`ALLOCATOR_FLEET_MAP_<GAME>`, D2) it stays
    `[A-Z0-9]`, so no character needs replacing.
  - **Postgres identifiers** (`gamestate_<game>`, D5) are unquoted lowercase, at most 34
    characters.
  - **Redis keys, Nakama collection, currency and leaderboard names, Prometheus label
    values and image tags** accept it unchanged.
  - **Separators stay unambiguous.** The id contains no `-`, so the first `-` of a server id
    ends its game prefix and one game's prefix can never be the start of another's (`foo-`
    is not a prefix of `foobar-…`). It contains no `.`, so `<game>.<name>` (D4) splits at the
    first `.`, and none of today's unprefixed Nakama names contains a `.` (current state §4).
    It contains no `:`, so composed Redis keys (D1, D2) split cleanly.
  - **Length.** The 24-character cap is set by the longest derived Kubernetes name, the
    fleet name (D2 S1).

  Names derived from a game id `<game>`, for a non-default game (the default game keeps
  today's names):

  | Where | Name | Decided in |
  |---|---|---|
  | Server id | `<game>-…` | D2 S1 |
  | Fleets | `<game>-map-servers-dotnet-<env>`, `<game>-dungeon-servers-dotnet-<env>` | D2 S1 |
  | Namespace | `<stack namespace>-<game>`, e.g. `rpg-k8s-realtime-<game>` | D7 |
  | Allocator env | `ALLOCATOR_FLEET_MAP_<GAME>`, `ALLOCATOR_FLEET_DUNGEON_<GAME>` | D2 |
  | Redis | `servers:map:{game}:{map_id}`, `session:{game}:{user_id}` | D2, D1 |
  | Nakama | `<game>.<name>` for collections, the currency key and the leaderboard id | D4 |
  | Game-state database and role | database `gamestate_<game>`, login role `gamestate_<game>` | D5 |
  | Content and image | `content/<game>/`, image tag `gameserver-dotnet:<game>-<version>` | D6 |
- The **default game** is the single game that exists today. Its id is one compile-time
  constant, `DefaultGameID = "cuvara"` (it matches `^[a-z][a-z0-9]{1,23}$`), declared once
  in Go (`shared/constants`) and once in C#, with a parity test that pins the two equal. It
  is not a configuration value. Three components (Nakama, gateway, game server) must agree
  on it, and a per-process setting that can differ between them would split the world.
  Owner decision 2.
- **Absent means the default game.** Everywhere below, a missing claim, hash field, payload
  field or session var reads as `DefaultGameID`.

### D1 — Game identity: where it comes from and how a session carries it

**Where the id comes from.** `gateway_token` is not the only Nakama RPC that needs the game.
Every game-scoped RPC does: `character_list`, `character_create`, `character_delete`, the
party RPCs and the leaderboard reads (current state §4). So the source must be something
every RPC can read.

- **Option A: a `game_id` field in each RPC payload.**
  - Every client RPC call and every handler changes (about ten handlers in `auth`,
    `character`, `economy` and `social`).
  - A handler that forgets the field silently serves the default game, and nothing shows
    that failure.
  - Nothing binds a session to a game, so one session can act in two games, call by call.
- **Option B: a Nakama session variable `game`.** The client sets it when it
  authenticates, a before-authenticate hook validates it, and every RPC reads it through
  one helper.
  - **Mechanism.** Session variables are a documented Nakama feature: vars sent with the
    authenticate request are carried in the session token and handed to runtime code in
    the request context. This tree does not use them yet: a search of `nakama/` for
    `RUNTIME_CTX_VARS` finds nothing.
  - **Validation at authenticate.** The plugin already registers a before-authenticate
    hook for email (`nakama/main.go:38`). Matching hooks for device, and for every auth
    method the client adds later, refuse a `game` var that is not in the stack's
    allow-list. The allow-list is Nakama runtime env `GAMES`, comma-separated. When it is
    absent, only the default game is allowed.
  - **Validation in the helper.** `gameFromContext(ctx)` returns the var, returns the
    default game when the var is absent, and returns an error for a value outside the
    allow-list. This second check means an auth method added later without a hook cannot
    bring in an unknown game.
  - **Server-to-server calls.** A call made with the HTTP key has no session and so no var
    (current state §4: `submit_kill`, `reward_kill`, `reward_kills`, and the gateway's
    `party_get`). For these the game comes from an optional `game_id` payload field, set by
    the caller from its own configuration or session, absent meaning the default game. The
    helper takes the payload value only when the call has no session; when a client
    session calls `party_get`, the session var decides and a payload `game_id` that
    differs is refused. The payload value is checked against the same allow-list. D4 lists
    each RPC.
  - **Costs.** Two hooks and one helper in `nakama/auth`, plus a call to the helper in
    every handler. The client of a non-default game passes `vars: {game: <id>}` when it
    authenticates. The existing client changes nothing.
  - **Unverified.** This ADR does not assume that a Nakama session refresh keeps the vars.
    The leg's test must cover refresh. Now verified: real Nakama 3.40.0 keeps the vars
    across a refresh, including one with an empty `vars` object
    (`TestSessionRefresh_GameVarLocalStack`).
- **Option C: the game is the Nakama instance.** One Nakama per game, with `GAME_ID` in
  that Nakama's runtime env and no client input. Its costs are those of D4 Option A. It is
  listed here because choosing it makes this question disappear.

**Recommendation: B.** Take C only if D4 picks a Nakama per game.

**How the session carries the game id.**

1. **Gateway token.** `gateway_token` puts the helper's value in a new claim, `gid`, next
   to `cid` in `shared/jwt.Claims` (`shared/jwt/jwt.go:26-38`). The claim is `omitempty`,
   and an absent `gid` means the default game.
   - For the default game the claim is omitted, so a default-game token has the same shape
     as today's.
   - Nakama checks `cid` ownership against the game's own roster (D4). A `cid` is
     therefore only ever valid together with its own `gid`.
2. **Gateway session, local connections and kick targeting.** `handleAuth` latches `gid`
   together with `cid` (`gateway/server/server.go:866`, `:920`).
   - **The decision.** With accounts shared across games (D4), today's code lets a login to
     game B supersede and kick the same account in game A (ADR-20). Decided: an account
     may be logged into two games at once, one session per game (owner decision 4). A new
     session key alone does not deliver that, because three things are keyed by user id
     today (current state §2): the Redis session, the gateway's local connection map, and
     the target of a cross-gateway kick. All three move to `(game, user)`.
   - **Session key.** `session:{game}:{user_id}` for a non-default game, unchanged
     `session:{user_id}` for the default game (`shared/constants/keys.go:5`). Duplicate-login
     detection (`gateway/server/server.go:871`) then reads only the same game's session.
   - **Local connection map.** `userConns` (`gateway/server/server.go:103`) and its three
     helpers (`:567-590`) are keyed by `(game, user)`. So are the same-gateway kick in
     `handleAuth` (`:877`, `:884-885`) and `kickLocalUser` (`:979-987`), and the cleanup on
     disconnect (`:656`). Without this, a login to game B on the same gateway finds the
     account's game-A socket by user id and closes it.
   - **Cross-gateway kick.** `SessionSupersededEvent` (`gateway/server/kick.go:13-19`) gains
     `game_id`. The gateway always writes it, the default game included. A reader treats an
     absent `game_id` as the default game. The `events:gateway_kick` consumer
     (`gateway/server/kick_consumer.go:139`) closes the connection found under
     `(game_id, user_id)`, not under the user id. Its callback type (`:45`) takes the game
     and the `jti` as well as the user.
   - **`jti` guard on the gateway, as hardening.** The consumer also skips the close unless
     the connection's last minted join-token `jti` equals the event's. That is the guard the
     C# consumer already applies (`gameserver-dotnet/GameServer/Server/GameServer.cs:2380-2389`)
     and the one the Go type's comment already claims (`kick_consumer.go:25-27`). It makes a
     late event a no-op on this hop too. Cost: the connection records the `jti` it was
     handed at `EnterWorld` (`gateway/server/server.go:1166-1180`).
   - **Why `(game, user)` rather than `jti` alone as the key.** The `jti` only exists once a
     connection has entered a world, and a supersede is published only in that case
     (`gateway/server/kick.go:24-26`). The same-gateway kick in `handleAuth` runs for any
     authenticated connection, including one that has not entered a world, so it needs a key
     that exists from authentication on. `(game, user)` is that key; the `jti` is the extra
     check.
   - **The game-server side** (`events:kick`) already targets one connection by `server_id`
     and `jti` (current state §2). Under D2's server-id invariant a server id belongs to one
     game, so the C# consumer needs no new matching rule. It must tolerate the new field (the
     source-generated `KickJsonContext`, `gameserver-dotnet/GameServer/Events/KickEvents.cs:28-29`,
     sets no unmapped-member option, so an unknown property is skipped) and should log a
     `game_id` that differs from its own `GAMESERVER_GAME_ID`.
   - **Contract impact: the `session_superseded` payload.** It is a Go/C# contract that must
     stay field-for-field identical (`gameserver-dotnet/GameServer/Events/KickEvents.cs:6-11`,
     normative in `gameserver-dotnet/docs/API.md:93-109`). `game_id` is added to the Go struct,
     the C# record and API.md in one commit. It is additive, it is not a wire message, and it
     does not bump the protocol version.
3. **Map ids stay game-local; the request does not name the game.** Three options:
   - **(A)** Namespace the map id string as `<game>/<map>`, sent by the client in
     `EnterWorldRequest.map_id`.
   - **(B)** Add a `game_id` field to `EnterWorldRequest`.
   - **(C)** Take the game only from the authenticated `gid`, and compose `(game, map_id)`
     inside the gateway.

   A and B let the client name a game that differs from the one Nakama authenticated, so
   the gateway would have to check the request against the claim anyway. A also puts a `/`
   into content file paths (`content/maps/<map_id>.json`,
   `gameserver-dotnet/GameServer/Program.cs:918-933`) and into every existing `map_id`
   metric value.

   **Recommendation: C.** In the same change, the gateway starts validating the map id
   format, which it does not do today (current state §1). The pattern is
   `^[A-Za-z0-9_-]{1,64}$`, with no `:` or `/`, because the map id becomes part of a
   composed Redis key (D2). Dungeon content ids arrive in the same field, and the leg must
   check that they match the pattern.
4. **Join token.** `GenerateJoinTokenCharacter` (`gateway/transfer/join_token.go:36-45`)
   copies `gid` into the join token, as it does `cid`.
   - The game server compares the token's `gid` with its own `GAMESERVER_GAME_ID`, where
     absent means the default game on both sides. It does this after the `sid` check
     (`gameserver-dotnet/GameServer/Server/GameServer.cs:1651`) and refuses a mismatch.
   - Why check it at all: the `sid` pin already ties a token to one server, and so to one
     game. The `gid` check makes that binding explicit and testable on the server, rather
     than a side effect of the gateway's lookup. The server also writes character rows
     (D5) and must not write them for a game it does not serve.
   - Costs: one claim in `JwtValidator`
     (`gameserver-dotnet/GameServer/Server/JwtValidator.cs:25`, `:33-45`), one comparison
     and one new refusal reason.

**Contract impact.**

- **wire.proto: none.** Under the recommended options no message gains a field. The game
  travels in a JWT claim and in a Nakama session var, and neither is a wire message. The
  legacy JSON structs (`shared/messages/messages.go`) do not change either.
- **JoinToken and gateway JWT claims: additive.** The shared claim struct (Go
  `shared/jwt`, C# `JwtValidator`) gains one optional claim, `gid`. Readers must tolerate
  its absence, exactly as they do for `cid` (`shared/jwt/jwt.go:30-35`).
- **Kick event payload: additive.** `session_superseded` on `events:kick` and
  `gateway_superseded` on `events:gateway_kick` share one payload (`SessionSupersededEvent`), which gains `game_id`, absent meaning the default game (item 2). Consumers:
  the Go gateway's `KickConsumer` and the C# `RedisKickConsumer`.
- **Protocol version: not bumped.**
  - The bump rule covers messages and fields a peer must act on
    (`shared/proto/wire.proto:115-140`), and nothing on the wire changes.
  - A client of the existing game sends no var. It gets a token with no `gid`, a
    default-game session, a default-game server and a join token with no `gid`. These are
    the same bytes as today.
  - A client of a new game is a new client build, and it speaks the current protocol.
  - For contrast: map-id option A would change what `map_id` means, and option B would add
    a field the gateway must act on, so B would need a bump under the rule above. That is
    another reason to choose C.

### D2 — The Redis registry and the event streams

**The constraint.** Two games may both have a map called `map_01`, and a lookup by map must
find only that game's servers.

- The map index needs a game.
- Server ids need a rule too. They are **not** guaranteed unique across games today
  (current state §2): nothing checks uniqueness, the compose default
  `gs-dotnet-${GAMESERVER_MAP_ID}` (`deploy/docker-compose.yml:416`) gives two games' `map_01`
  servers the same id, and per-game namespaces (D7) allow equal GameServer names in two
  namespaces. A server id is the registry key, the join token's `sid`, the session's
  `server_id`, the watcher's key and the kick consumer group, so two games sharing one id
  would overwrite each other's registry entry and receive each other's kicks.

**Server-id uniqueness.**

- **Option S1: a stack-wide, game-qualified server-id invariant.** A server id is unique on
  the stack. For a non-default game it must start with `<game>-`. The default game's ids
  stay as they are. Enforcement, at every place an id is produced or consumed:
  - **at startup:** a server whose `GAMESERVER_GAME_ID` is a non-default game refuses to
    start unless its id starts with `<game>-` (next to the id resolution at
    `gameserver-dotnet/GameServer/Program.cs:31`);
  - **at registration:** the registration write becomes a check-and-set. It refuses to
    write `servers:id:{id}` when the existing hash names another `game_id`. This changes
    the registration in both languages in one commit
    (`gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:116-150`,
    `shared/storage/redisstore/registry.go:75-96`);
  - **at allocation:** the gateway refuses an Agones allocation whose GameServer name lacks
    the requested game's prefix, before it uses the name as the id
    (`gateway/registry/agones_allocator.go:215-218`), and the existing per-entry check in
    `findServer` refuses an entry whose `game_id` differs (Option B below);
  - **downstream, nothing changes:** the `sid` claim, the session's `server_id`, the
    watcher's map (`gateway/registry/watcher.go:61`) and the kick group `gs:{server_id}`
    (`gameserver-dotnet/GameServer/Events/RedisKickConsumer.cs:54-57`) stay keyed by the
    id, because the id is now unique.
  - Costs: one prefix check at startup, one check-and-set script in each language, one
    check in the allocator, and an ops obligation: each non-default game's fleets are named
    `<game>-…` so that Agones-generated names carry the prefix, and a second game's compose
    service sets `GAMESERVER_ID` explicitly. A default-game id that happens to start with a
    game's prefix is caught by the registration check, not by construction.
  - **Name length budget.** Agones names a GameServer after its fleet plus generated
    suffixes, and the pod is named after the GameServer. Those names must stay within 63
    characters, the RFC 1123 label limit that applies to a pod's hostname and to label
    values. This ADR
    budgets 12 characters for the suffixes: two `-`, each followed by 5 random characters
    (fleet → GameServerSet → GameServer, each step a Kubernetes `generateName` of
    `<parent>-`). Leg 5 confirmed this for Agones 1.59.0, the pinned version
    (`deploy/k8s/games/README.md`, "Name budget"), so a fleet name may be at most 51
    characters. The longest fleet today is
    `dungeon-servers-dotnet-k8s`, 26 characters (`deploy/k8s/app/60-fleet-dungeon.yaml:29`).
    `<game>-` adds at most 25, so `<game>-dungeon-servers-dotnet-k8s` is at most 51. That
    is what caps the game id at 24 characters. A longer fleet base name needs a shorter
    game id, or a shorter base.
- **Option S2: game-namespaced id keys.** The id stays game-local and the game joins every
  key and comparison: `servers:id:{game}:{id}`, a `(gid, sid)` pair on the join check, the
  watcher keyed by `(game, id)`, the kick group `gs:{game}:{id}`, and `game_id` added to
  `server_down` as a key rather than a label.
  - Costs: every reader and writer of a server id changes, in both languages. The hub's
    `servers:id:*` scan has to parse the game out of the key. Each place that compares a
    bare id is a place that can forget the game.

**Recommendation: S1.** It is one invariant, enforced where ids are made, and everything
downstream keeps keying by the id. S2 spreads the same guarantee over every consumer.

- **Registry contract impact.** The registration write changes semantics, from an
  unconditional HSET to a check-and-set on `game_id`, in Go and C# together, under the same
  one-commit rule as the fields.
- **Rollout obligation.** Leg 1 fixes the id format and its validator. Leg 2 adds the
  startup check and the guarded registration. Leg 3 adds the allocator check. Leg 5 names
  non-default fleets with the prefix. No second game is onboarded before all four are done
  (D8).

**Options for the keys.**

- **Option A: a game prefix on every key**, as `servers:{game}:id:{id}` and
  `servers:{game}:map:{map}`.
  - Readers and writers change their key functions for every key.
  - Listing a stack's servers becomes one scan per game.
  - The hash itself still does not say which game it belongs to.
- **Option B: a `game_id` hash field, plus a per-game map index key.**
  - The hash `servers:id:{server_id}` gains an eighth field, `game_id`.
  - The index key is `servers:map:{game}:{map_id}` for a non-default game. It stays
    `servers:map:{map_id}` for the default game.
  - A default-game map id cannot collide with a composed key, because neither a game id
    nor a map id may contain `:` (D1).
  - `findServer` refuses an entry whose own `game_id` differs from the query. This sits
    next to its existing refusal of an entry whose `map_id` differs
    (`gateway/registry/registry.go:403-410`), so a corrupted index cannot route a player
    into another game.
  - Costs:
    - one field constant and one key function on each side
      (`shared/storage/redisstore/registry.go:15-31`, `:71`;
      `gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:26-39`, `:110-111`);
    - one `GameID` field in `storage.ServerInfo` (`shared/storage/interfaces.go:40-67`);
    - in `infoFromFields`, an empty `game_id` reads as the default game
      (`shared/storage/redisstore/registry.go:198-212`).
- **Option C: a Redis per game.**
  - This is the strongest separation, and no key changes at all.
  - It is most of the way to a stack per game (D7), and the gateway needs one Redis client
    per game.

**Recommendation: B.** The hub lists servers by scanning `servers:id:*` and filtering on
`game_id`: one scan covers every game.

**Registry-hash contract impact.** There are three changes:

- one new field, `game_id` (additive);
- a new map-index key derivation for non-default games (additive);
- the registration write becomes a check-and-set on `game_id`, and non-default server ids
  carry the game prefix (S1 above). An existing default-game entry passes both checks
  unchanged.

All three land in Go and C# in one commit, as the contract comments already require
(`shared/storage/redisstore/registry.go:20-24`,
`gameserver-dotnet/GameServer/Registry/RedisServerRegistry.cs:18-21`).

- The C# server always writes `game_id`, including an explicit value for the default
  game. So the hub never has to interpret a missing field on an entry written after the
  leg.
- The `player_count` script does not change. It touches only `player_count`
  (`shared/storage/redisstore/registry.go:33-41`).

**Other gateway keys.**

- **`session:`** is covered by D1 item 2.
- **`dungeon:alloc:{party_id}` and `dungeon:party:{party_id}`**
  (`shared/storage/redisstore/dungeon.go:13-24`) need no game in the key. Party ids are
  random 128-bit values (`nakama/social/party.go:138-149`), and a party belongs to exactly
  one game (D4).
- **The allocator** does need the game. Today it picks a fleet by kind
  (`gateway/registry/agones_allocator.go:25-26`, `:362`). It becomes one fleet per
  `(game, kind)`:
  - the default game keeps `ALLOCATOR_FLEET_MAP` and `ALLOCATOR_FLEET_DUNGEON`;
  - a non-default game adds `ALLOCATOR_FLEET_MAP_<GAME>` and
    `ALLOCATOR_FLEET_DUNGEON_<GAME>`;
  - a game with no fleet pair configured fails with the existing `ErrKindNotConfigured`,
    which then names the game.
- **The mismatch memory** (`gateway/registry/registry.go:659-670`) is keyed by
  `(game, map)`.

**Event streams.**

- **`events:game`: one stream, with `game_id` added to each payload.**
  - The payloads are `entity_killed`
    (`gameserver-dotnet/GameServer/Events/EventPublisher.cs:9-14`) and
    `gateway:server_down` (`gateway/registry/watcher.go:35-38`).
  - The alternative is a stream per game (`events:{game}:game`). It buys nothing while the
    only consumer is the shared gateway relay, which would then read one stream per game.
    Revisit when a per-game consumer exists.
  - The cost of one stream: a game that floods it pushes the other games' unread entries
    out at `MAXLEN ~ 30000` (`shared/storage/redisstore/stream.go:68`). D7 lists this risk.
- **`events:kick` and `events:gateway_kick`: same streams and groups, one new payload
  field, and a new targeting key on the gateway.**
  - The streams stay shared, partitioned by server id (`gs:{server_id}`) and gateway id
    (`gw:{gateway_id}`). Under S1 a server id belongs to one game, so a server's group
    cannot receive another game's kicks.
  - `SessionSupersededEvent` (`gateway/server/kick.go:13-19`) and its C# mirror
    (`gameserver-dotnet/GameServer/Events/KickEvents.cs:20-25`) gain `game_id`. It is
    **required in what the gateway writes**, and a reader treats an absent `game_id` as the
    default game. It is not optional and not logging-only, because the gateway consumer
    targets by it.
  - **Gateway consumer.** It closes the connection found under `(game_id, user_id)`, not
    the one under the user id (`gateway/server/kick_consumer.go:139`, today), and skips the
    close unless that connection's join-token `jti` equals the event's (D1 item 2). Without
    this, a supersede in game A, published to the gateway that holds the account's game-B
    socket, would close the game-B socket.
  - **Game-server consumer.** It already kicks only the connection whose `jti` matches
    (`gameserver-dotnet/GameServer/Server/GameServer.cs:2380-2389`), after its `server_id`
    filter (`gameserver-dotnet/GameServer/Events/RedisKickConsumer.cs:224`). It only has to
    tolerate the new field.
  - **Contract impact:** the `session_superseded` payload, a Go/C# event contract
    (`KickEvents.cs:6-11`, `gameserver-dotnet/docs/API.md:93-109`). It is additive and lands
    in Go, C# and API.md in one commit (D8 leg 1). It is not on the wire and needs no
    protocol bump.
  - **Skew.** A gateway built before leg 3 ignores `game_id` and closes by user id. Until
    every gateway replica runs leg 3, an account in two games can still be kicked across
    games. ADR-17 runs one gateway replica, and no second game is onboarded before leg 5,
    so no such state is reachable in the recommended order.

### D3 — Metrics

- **Game server.**
  - A pod serves one game, so `game` is a constant tag. The requirement is that **every
    recording and every observable path carries it**, not only the lists the constructor
    builds. Current state §3 lists the paths; in `GameMetrics.cs`
    (`gameserver-dotnet/GameServer/Observability/GameMetrics.cs`) they are:
    - the constructor's `TagList` fields and per-reason lists (`:168-190`, `:400-409`);
    - `_mapTagArray` (`:168`) and the GC collection pair that copies only its first element
      (`:640-646`). Copying `_mapTagArray[0]` would silently drop a second tag, so this
      path has to copy the whole base set;
    - `_transportTags` (`:882-889`), `KcpTags(reason)` (`:913`) and the lazy command-reject
      lists (`:1415-1416`), all built outside the constructor;
    - the five paths with no `map_id` today: `gameserver.player.saves` (`:171-172`),
      `gameserver.events.published` (`:1060`), `gameserver.events.dropped` (`:1063`),
      `gameserver.events.publish_failures` (`:1066`) and the `gameserver.entities`
      observation (`:1447-1451`). Each gains `game`. They also gain `map_id`, so that the
      `by (game, map_id)` dashboards cover them.
  - **How to keep it true.** Build one base tag set, `{map_id, game}`, once, and derive
    every other list from it, including the ones built later. Add a test that collects
    every instrument from the meter through a `MeterListener` and fails when any
    measurement lacks `game`. A new instrument added later without the tag then fails the
    test instead of producing an unfiltered series.
  - A constant label adds **no series**. The series count stays what it is today: live map
    servers × existing label sets (current state §3). Adding `map_id` to the five paths
    above does not add series either, for the same reason.
  - The alternative is a Prometheus target label set at scrape time, from the pod or from a
    static `labels:` entry. It costs no code. But the compose stack scrapes static targets
    (`deploy/monitoring/prometheus.yaml:57-117`) where nothing would set the label, and the
    label is missing from any series read outside that scrape (an OTLP export, `/status`).
  - Recommended: the constant tag.
- **Gateway.**
  - The gateway serves every game, so `game` is a real dimension there.
  - Add it only where the result is per game: `gateway_auth_total`,
    `gateway_enter_world_total`, `gateway_allocations_total` and
    `gateway_session_checks_total`, which are the `result`-labelled families in
    `gateway/metrics/metrics.go:146-212`.
  - Leave these unchanged: the transport gauges; `gateway_rate_limited_total`, which is
    keyed by IP and counted before a game is known; and the Go runtime collectors.
  - The label value comes only from the verified `gid` claim, never from client input. It
    is mapped through the gateway's configured game set: an id with no configuration (D2)
    is reported as `other`.
  - **Cardinality bound: (configured games + 1) × today's series of those four families.**
    With today's `result` values, that is a few series per game.
- **Nakama.**
  - Nakama's own metrics carry no game.
  - The plugin's game-scoped RPCs may add counters with a `game` tag through Nakama's
    runtime metrics API. This is optional, and the hub does not need it first.
- **Dashboards and alerts.** They group by `map_id`
  (`deploy/monitoring/dashboards/rpg-gameplay.json:35`, `:54`;
  `deploy/monitoring/alerts.yaml:38-78`). In the ops leg they become `by (game, map_id)`,
  because two games can share a map id.

**Recommendation:**

- game server: the constant tag on every recording and observable path, enforced by the
  meter-wide test;
- gateway: the `game` label on the four families;
- Nakama: no label yet.

### D4 — Nakama data per game

**Accounts.**

- **Option A: a Nakama, and a meta database, per game.** Accounts are separate.
  - The plugin needs no scoping code: each instance serves one game, and `GAME_ID` sits in
    its runtime env.
  - The hub filters by which Nakama it talks to.
  - Costs:
    - one more Nakama process and one more meta database per game (the database can live
      on the shared meta Postgres instance);
    - a client per game, pointed at its own Nakama URL;
    - no shared studio login;
    - one plugin build per game, against that game's Nakama version.
- **Option B: one Nakama, accounts shared across games, data scoped per game.**
  - One login covers every studio game, and there is one Nakama to operate.
  - Costs:
    - every game-scoped name in the plugin goes through one resolver, described below;
    - one plugin binary and one Nakama version serve every game on the stack, so a plugin
      deploy for one game restarts Nakama for all of them (D7).
- **Option C: one Nakama, separate accounts per game**, using custom ids prefixed with the
  game. It has B's coupling without B's shared login. Rejected.

**Recommendation: B.** D7's criteria decide when a game gets its own stack. That stack has
its own Nakama, which amounts to Option A for that game. Owner decision 1.

**Data under B.** One resolver, `scoped(game, name)`, returns `name` unchanged for the
default game and `<game>.<name>` for any other game. The default game's existing objects,
leaderboard and wallet key therefore keep their names, and no data migration is needed.
Every name listed in current state §4 goes through the resolver:

- **Profile: collection `player`** (`nakama/auth/profile.go:15-20`).
  - It is created per game on the first game-scoped login, not only in the
    after-authenticate hook.
  - A per-game profile object is also the hub's marker for "this account plays this game".
- **Roster (ADR-31): collection `characters`** (`nakama/character/character.go:49-54`).
  - `gateway_token`'s ownership check (`nakama/auth/token.go:117`) reads the caller's
    game's roster, so a character belongs to exactly one game.
  - The default character id is the user id
    (`gameserver-dotnet/GameServer/Persistence/CharacterStore.cs:126-130`), so it is the
    same string in every game. It cannot collide, because game-state data is per game (D5).
- **Wallet.**
  - A Nakama wallet is one object per user, so each game gets its own currency key:
    `gold` for the default game and `<game>.gold` for any other
    (`nakama/economy/reward.go:57`, `nakama/economy/reward_batch.go:202`).
  - No currency is shared between games (owner decision 7).
  - Ledger metadata gains `game_id` (`nakama/economy/reward.go:58-62`,
    `nakama/economy/reward_batch.go:203-208`).
- **Reward and kill RPCs (server to server).**
  - `reward_kill`, `reward_kills` and `submit_kill` each take an optional `game_id`, absent
    meaning the default game (D1 Option B, server-to-server calls). The game server sets it
    from its own `GAMESERVER_GAME_ID`, in `RewardKillsAsync`, `RewardKillAsync` and
    `SubmitKillAsync` and their DTOs
    (`gameserver-dotnet/GameServer/Nakama/NakamaClient.cs:49-81`, `:106-112`, `:259-277`).
    The two per-kill methods have no caller today (current state §4), but the RPCs stay
    registered, so they get the field rather than staying default-game only by accident.
    Removing `reward_kill` and `submit_kill` instead is an option outside this ADR.
  - `submit_kill` today takes only `user_id` (`nakama/economy/leaderboard.go:114-117`). With
    `game_id` it writes the game's scoped leaderboard (below), not `kills_alltime`.
  - Old Nakama builds ignore the new field (current state §4: no handler refuses unknown
    fields), so the game server may send it before the Nakama leg ships. Until then every
    call lands on the default game, which is the only game until leg 5.
  - The receipt collection `reward_receipts` is scoped like the rest
    (`nakama/economy/reward_batch.go:46`).
  - The caller is trusted on `game_id` only because it holds `NAKAMA_HTTP_KEY`
    (`nakama/economy/caller.go:30-41`). Nakama has one such key, so on a shared stack any
    game's server can credit any game's wallet. D7 records this risk. It is accepted for
    games the studio itself operates.
- **Leaderboards.** `InitModule` creates `<game>.kills_alltime` for each game in `GAMES`.
  `kills_alltime` stays the default game's leaderboard (`nakama/economy/leaderboard.go:16`,
  `:94-102`). Every write and read selects the board through `scoped(game, …)`:
  - `submit_kill` (`nakama/economy/leaderboard.go:142-150`) and the leaderboard write of
    `reward_kills` (`nakama/economy/reward_batch.go:258-259`) use the payload's `game_id`;
  - `get_leaderboard` (`nakama/economy/leaderboard.go:172-173`) is a client call and uses
    the session var.
- **Party.**
  - The collections `party` and `party_member` are scoped (`nakama/social/party.go:77-84`),
    so a party cannot span games.
  - `party_get` from the gateway carries no session (current state §4). Its request
    (`nakama/social/party.go:489-491`) gains an optional `game_id`, absent meaning the
    default game. The gateway fills it from the session's latched `gid` in
    `NakamaParty.IsMember` (`gateway/transfer/party.go:189`), which the dungeon entry path
    (`gateway/transfer/dungeon.go:100`) calls with the game added to its arguments. Without
    it, a non-default game's dungeon entry would look its party up in the default game's
    collections and find nothing.
  - Old Nakama builds ignore the field, so the gateway can send it before the Nakama leg.
- **Not built yet:** friends, chat, groups and matchmaking (current state §4). Each feature
  decides when it is built whether it is studio-wide (friends, plausibly) or per game
  (guilds, matchmaking). This ADR does not decide them.

### D5 — Game-state database and migrations

- **Option A: a database per game on the shared game Postgres instance.** The default game
  keeps `gamestate`; any other game gets `gamestate_<game>`.
  - Each fleet's `game-db-url` Secret names its game's database
    (`deploy/agones/fleet-map-dotnet-dev.yaml:463-467`).
  - The `Migrator` runs unchanged against each database. Its advisory lock and its
    `schema_migrations` table are already per database
    (`gameserver-dotnet/GameServer/Persistence/Migrator.cs:68`, `:102-108`).
  - Costs: one `CREATE DATABASE` and one Secret per game (ops work), and hub queries open
    one connection per game. No schema change.
- **Option B: a schema per game in one database**, selected by `search_path` in the DSN.
  It behaves like A but separates less: `max_connections` is shared, and so are roles by
  default. It is also easier to get wrong in a DSN.
- **Option C: shared tables with a `game_id` column.**
  - A migration 003 adds the column to all four tables (current state §5) and makes it
    part of each primary key, because the default character id is the user id in every
    game (D4).
  - It forces every game onto one schema and one migration sequence, which couples their
    releases. Different games will want different tables.

**Recommendation: A.**

- Migrations stay one embedded set while the games share a server build.
- A game that needs its own tables gets its own migration set, in its own image (D6).
- Set a connection limit on each database (`ALTER DATABASE … CONNECTION LIMIT`), so one
  game cannot take every connection (D7).
- Give each database its own login role, `gamestate_<game>` (Terms), named in that game's
  `game-db-url`, so one game's
  credentials cannot open another game's database (D7, residual risk).

### D6 — Content and Shared.GameLogic

What varies per game falls into two layers:

- **Content** is data loaded from disk (ADR-19): abilities, items, loot, stats, statuses
  and map geometry (current state §6).
- **Compiled rules** are code:
  - `GameConstants` (`gameserver-dotnet/Shared.GameLogic/Components/GameConstants.cs:93-142`);
  - the command opcodes and `gameplay.proto` (`Gameplay/GameplayOpcodes.cs:15-36`);
  - the systems.

Games that differ only in content can run the same binary. A game whose compiled rules
differ needs a different `Shared.GameLogic` build, and therefore a different server binary.
Its client pins that build too.

- **Option A: one image with every game's content baked in**, under `content/<game>/`,
  selected by `GAMESERVER_GAME_ID`. Costs:
  - a content change in one game produces a new image for every game;
  - the image grows with every game;
  - it stops working the day two games need different `Shared.GameLogic` builds.
- **Option B: one image per game**, from the same Dockerfile. A build argument names the
  game's content directory, and the tag is `gameserver-dotnet:<game>-<version>`.
  - Costs: one CI image build per game and one image reference per fleet. Fleets are
    already per game (D2).
  - A game that later needs its own `Shared.GameLogic` changes only what its own build
    compiles against.
- **Option C: content mounted at run time**, from a volume or an init container, with one
  shared image.
  - Content releases are no longer tied to image releases.
  - Costs: a second artifact to version and roll back, and a pod whose content and image
    can disagree. ADR-19 keeps content beside the binary.

**Recommendation: B**, plus a guard that applies whichever option is taken:

- Each game's content carries a manifest, `game.json`, that records its `game_id` and the
  `Shared.GameLogic` version the content was authored against.
- The server refuses to start when the manifest's `game_id` differs from
  `GAMESERVER_GAME_ID` (absent meaning the default game), or when its `Shared.GameLogic`
  major version differs. This is the same way it already refuses invalid content
  (`gameserver-dotnet/GameServer/Program.cs:891-916`).
- The default game's content stays at `backend/content/`, with a manifest added.
- A future game's content lives in this repository, under `content/<game>/`, while the game
  shares `Shared.GameLogic` with the default game. It moves to its own repository when the
  game needs its own `Shared.GameLogic` (owner decision 6).

By design, no single image serves every game. What every game shares is one Dockerfile and
one server source tree, for as long as the games share a `Shared.GameLogic` major version.

### D7 — Isolation and blast radius

On a shared stack, every game shares Redis, the game Postgres instance, Nakama and its meta
database, the gateway, the cluster's nodes, and the per-stack secrets (current state §7).
What one game can do to the others:

| Shared | What one game can do to the others | Mitigation on a shared stack |
|---|---|---|
| Redis (`noeviction`, ADR-4) | A memory leak or a stream backlog fills Redis. Writes then fail for every game: no new sessions, no heartbeats (servers expire from the registry), no joins | `MAXLEN` already bounds the streams. Alert on Redis memory. One Redis has no per-game quota |
| `events:game` | A flood trims the other games' unread entries | Streams per game (D2), if this starts to matter |
| Game Postgres | Exhausting connections, or one heavy query, slows every game's saves | A database per game (D5) with a connection limit on each. CPU stays shared |
| Nakama | An RPC storm or a panic in one game's code affects every game's logins and RPCs. A plugin deploy restarts Nakama for all games. All games share one Nakama version | None inside one Nakama. This is the strongest argument for giving a game its own stack |
| Gateway | A login storm, a bad config or a bad deploy is a join outage for every game (ADR-17: one replica). The supported protocol window belongs to the gateway, so every game shares it | Rate limits apply per IP and per connection, not per game |
| `JOIN_TOKEN_SECRET` | A compromised game server pod can mint join tokens for **any** server on the stack. A `gid` check does not stop it, because the pod can mint any `gid` | **One join-token secret per game.** The gateway signs with the game's keyring, and each game's fleet holds only its own secret. Costs: a keyring map in the gateway and one Secret per game. Decided for every non-default game (owner decision 5). This closes the join-token path only; see the `JWT_SECRET` row |
| `JWT_SECRET` on game-server pods | Every game-server pod holds it (current state §7), and the gateway verifies gateway tokens with it (`gateway/server/server.go:855`). A compromised pod of game A can therefore sign a gateway token with any `sub` and `gid: B`, authenticate to the gateway as that user in game B, and receive a **legitimate** game-B join token, signed by the gateway with B's own join secret. The per-game join secret does not stop this. The same value is Nakama's session encryption key (`deploy/k8s/data/nakama.yaml:165-166`), so the pod can also sign a Nakama session token for any user, with any `game` session var, under D1 Option B | **Remove `JWT_SECRET` from game-server pods** (ops leg): the env entries in `deploy/agones/fleet-map-dotnet-dev.yaml:277-281`, `deploy/k8s/app/50-fleet-map.yaml:193-197`, `deploy/k8s/app/60-fleet-dungeon.yaml:240-244` and `deploy/docker-compose.yml:380`, and in the server leg the read at `gameserver-dotnet/GameServer/Program.cs:151` and the unused `GameServerOptions.JwtSecret` (`Program.cs:1117`, `GameServer.cs:248`). Cost: the two startup warnings that read it go (`Program.cs:826-829`, `:846-850`); the "join secret equals JWT secret" check moves to the deploy-time secret check that already compares Nakama's and the app tier's values (`deploy/k8s/data/README.md:296-300`). The test harnesses that set `JwtSecret` on the options change with it. Decided for every stack, the single-game one included, because the gap exists today (owner decision 5) |
| `NAKAMA_HTTP_KEY` | Any game's server can credit any game's wallet (D4) | None inside one Nakama, which has a single HTTP key |
| Redis credentials | Every game-server pod holds the stack's Redis password (`deploy/agones/fleet-map-dotnet-dev.yaml:420-424`). A compromised pod can write another game's registry entries and map index (and so steer that game's joiners to an address it controls, with an identity key it publishes itself), publish `server_down` or kick events for its servers, or fill Redis | Accepted on a shared stack. Per-game Redis ACL users are possible only for keys that carry the game, and the default game's keys do not (D2). A stack per game removes it |
| `TRANSPORT_KEY` | One value per stack, a shared PSK by design (ADR-21) | Accepted |
| Nodes and Agones | One game's fleet grows and starves another game's allocations | Put each game's fleets in its own namespace, `<stack namespace>-<game>` (e.g. `rpg-k8s-realtime-<game>`; today's is `rpg-k8s-realtime`, `deploy/k8s/app/50-fleet-map.yaml:21`), with a `ResourceQuota`. The allocator's namespace then becomes per game, like its fleet (D2) |
| A bad game server image | Breaks only that game's fleet, under D6 Option B | — |

**A game gets its own stack (its own Redis, Postgres, Nakama and gateway) when any one of
these holds:**

1. **It is in production, and another game on the stack is still in development.**
   - It has paying players, while the other game still deploys at development cadence.
   - Environments already run on separate stacks (`deploy/environments.tsv:25-28`). This
     criterion applies the same rule between games.
2. **It needs something the shared stack cannot give every game at once:** a different
   Nakama version, a different plugin release cadence, or a different wire protocol window
   from the games already on the stack.
3. **Another team builds or operates it, or its data falls under different legal or
   residency terms.** A shared HTTP key and a shared Nakama give no isolation between
   operators.
4. **It is big enough to need its own hardware.**
   - Its expected load would dominate a shared Redis, Postgres or Nakama.
   - Per-server capacity has not been measured (ADR-7), so for now this is judged by
     player counts, not against a measured ceiling.

If none of these holds, the game shares the stack. These four criteria are adopted as the
rule (owner decision 8).

**Residual risk on a shared stack**, after both secret measures (a join-token secret per
game, and no `JWT_SECRET` on game-server pods): a compromised game-server pod can no longer
mint a gateway token, a Nakama session or a join token for another game. It can still:

- credit any game's wallet through `NAKAMA_HTTP_KEY`;
- write any game's registry entries, map index and stream events through the shared Redis
  password, which can steer another game's joiners to an address it controls;
- connect to another game's database if the per-game databases (D5) share one role. D5's
  recommendation therefore needs **one role per game database**, not only one database;
- use the shared `TRANSPORT_KEY`, which gives no per-game separation on the datagram layer
  (ADR-21).

These are accepted for games the studio itself builds and operates. Criterion 3 above moves
a game to its own stack when that trust does not hold.

### D8 — Rollout

**Rules that hold for every leg:**

- The default game keeps working, and its client needs no change.
- An absent claim, field, var or label value means `DefaultGameID`.
- No second game is onboarded until leg 5 is done. Until then nothing mints a `gid`, so
  every half-deployed state is a default-game state.

| Leg | Module(s) / skill | Contracts touched | What the hub can rely on afterwards |
|---|---|---|---|
| 0 | This ADR | — | The owner's answers, accepted 2026-11-13 (recorded under Owner decisions), with `DefaultGameID` = `cuvara`. Nothing else changes, and the hub stays at one game per cluster |
| 1 | wire-contract: `shared/jwt` and C# `JwtValidator`; the `shared/storage` and C# `RedisServerRegistry` constants; `game_id` in `SessionSupersededEvent` (Go), `SessionSupersededPayload` (C#) and `docs/API.md`; `DefaultGameID` (`cuvara`) in Go and C#, with a parity test; validators for the game id, map id and game-qualified server id formats | JoinToken / JWT claims (`gid`, additive). Registry hash (the `game_id` field and the per-game map index key, both additive; the server-id format of D2 S1). Kick event payload (`game_id`, additive). **wire.proto: no change. Protocol version: no bump** | The names and the "absent = default" rule are fixed. Behaviour does not change |
| 2 | server-realtime: `GAMESERVER_GAME_ID`; the server-id prefix check at startup; `game_id` written into every registry entry through the guarded (check-and-set) registration, and the per-game index key; the `gid` check on join; the `game` tag on every recording and observable path, with the meter-wide test (D3); `game_id` in `entity_killed`; tolerating and logging `game_id` on `events:kick`; the content manifest check; `game_id` on every Nakama RPC the server calls (`reward_kills`, `reward_kill`, `submit_kill`: `NakamaClient` and its DTOs, D4); dropping the `JWT_SECRET` read and the unused option | Registry hash (writer side, including the check-and-set). Join token (reader side). Kick event payload (C# reader side). Nakama server-to-server RPC payloads (caller side, additive `game_id`; old Nakama ignores it). Content manifest (new, server only) | Every registry entry names its game, and every game server series carries `game`. Both read `DefaultGameID` (`cuvara`) for now |
| 3 | server-services, gateway: latch `gid`; the per-game session key; the local connection map and every eviction path keyed by `(game, user)`; the `events:gateway_kick` consumer targeting `(game_id, user_id)` with the `jti` guard; `game_id` written into every `SessionSupersededEvent`; map id validation; lookup by `(game, map)` with the per-entry check; the allocator's server-id prefix check; fleets and mismatch memory per `(game, kind)`; a join-token keyring per game; the `game` label on the four families; `game_id` in `server_down`; `game_id` in the `party_get` payload from the session's `gid` (D4) | JoinToken claims (writer side). Registry hash (reader side). Kick event payload (writer side and Go reader side). `party_get` payload (caller side, additive). The gateway's `session:` Redis keys (gateway only) | Gateway series carry `game`, and events carry `game_id`. A supersede can no longer close another game's connection. Once a second game's configuration exists, the gateway can route it |
| 4 | server-services, Nakama: before-authenticate hooks; the `GAMES` allow-list; `gameFromContext`; `gid` in `gateway_token`; `scoped()` on every collection, leaderboard and wallet key; the optional payload `game_id` read by `reward_kill`, `reward_kills`, `submit_kill` and `party_get` when the call has no session, each selecting its scoped names (D1, D4) | Gateway JWT claims (minting side). Nakama RPC payloads (additive) | Nakama data is per game. The hub's players page can filter on the per-game profile object. The default game's data is untouched |
| 5 | server-ops: a game-state database, a login role and Secrets per game (game DB URL, join-token secret); **`JWT_SECRET` removed from every game-server fleet and the compose game server**; the "join secret differs from JWT secret" check moved to the deploy-time secret check; fleets named `<game>-…` and a namespace per game; the image-per-game build in CI; the gateway's per-game allocator env; dashboards and alerts `by (game, map_id)` | None across languages. Deploy manifests and monitoring only | A cluster can carry a second game end to end, and the hub's per-game filters are complete. No game-server pod can sign a gateway token |
| 6 | Client of the new game: pass `vars: {game: <id>}` when authenticating with Nakama. **Netcode: no change. Existing client: no change** | None | — |

Legs 2 and 3 can ship in either order for the default game, because each reads a missing
value as the default game. Writer before reader (2, then 3) is recommended, so the hub sees
`game_id` on registry entries as early as possible.

**Consequences.**

- **The wire protocol and the Netcode package do not change.** The existing client keeps
  working with no new release. The cost: the game is invisible on the realtime wire. A game
  server learns its game from its own configuration and from the join token, never from a
  message.
- **The default game becomes a permanent special case.** Its Nakama names, Redis keys and
  database keep today's layout; every other game is prefixed.
  - One resolver in each language keeps the special case in one place.
  - Removing it later takes a one-time data rename. That is cheap while the project is
    pre-release (ADR-32), and expensive after release.
- **`DefaultGameID` cannot change after leg 2** without rewriting registry entries, metric
  history and hub bindings. That is why it was fixed before leg 2: `cuvara` (owner
  decision 2).
- **ADR-2 and ADR-18 change scope.** ADR-2's one live server per `map_id` becomes one live
  server per `(game, map_id)`. ADR-18's one-replica map fleets become one fleet per game
  and kind.
- **Some failure domains stay shared.** On a shared stack, Nakama, the gateway, Redis and
  the HTTP key are shared (D7).
  - The per-game join-token secret alone does **not** close cross-game impersonation. While
    game-server pods hold `JWT_SECRET`, a compromised pod of one game can sign a gateway
    token for another game and get a legitimate join token from the gateway. Both measures
    are needed: a join-token secret per game, and no `JWT_SECRET` on game-server pods (leg 5;
    the second also closes a gap the single game has today).
  - With both in place, the residual risk is the shared HTTP key, the shared Redis
    credentials, a shared database role if D5's per-game roles are skipped, and the shared
    `TRANSPORT_KEY` (D7). It is accepted for studio-operated games.
- **The hub's filter needs legs 2 to 4.** Until leg 5 is done, every filter shows a single
  value: the default game, `cuvara`.

**Owner decisions (2026-11-13).** Each answer below is the one the owner accepted.

1. **Accounts: one Nakama with accounts shared across games, or one Nakama per game?**
   - Answer (2026-11-13): shared (D4 Option B).
   - It gives one studio login and one Nakama to run. D7's criteria move a game to its own
     stack when sharing stops being safe.
2. **What is the existing game's id?**
   - Answer (2026-11-13): `cuvara`, i.e. `DefaultGameID = "cuvara"`, the existing game's
     permanent short slug (`^[a-z][a-z0-9]{1,23}$`, Terms), not the literal `default`.
   - It is fixed now because the id ends up in metric labels, hub bindings and registry
     entries, and renaming it there means a migration.
3. **Where does a session's game come from?**
   - Answer (2026-11-13): a Nakama session var, `game` (D1 Option B), copied into a `gid`
     claim.
   - It is checked against a `GAMES` allow-list twice: by the before-authenticate hooks,
     and again by the RPC helper.
   - Map ids stay game-local. No `wire.proto` change, no protocol bump.
4. **May one account be logged into two games at the same time?**
   - Answer (2026-11-13): yes, with one session per game (`session:{game}:{user_id}`).
   - A login then supersedes a session only within its own game. That needs more than the
     session key: the gateway's local connection map and every eviction path are keyed by
     `(game, user)`, and the `events:gateway_kick` consumer targets `(game_id, user_id)`
     with a `jti` guard (D1 item 2).
   - `SessionSupersededEvent` gains a `game_id` that the gateway always writes, absent
     meaning the default game. This changes the Go/C# kick payload contract (additive, not
     on the wire, no protocol bump).
   - Not taken: the session key and the kick path stay keyed by user id, and a login to one
     game ends the account's session in every other game.
5. **Should each game have its own join-token secret, and should game-server pods stop
   receiving `JWT_SECRET`?**
   - Answer (2026-11-13): yes to both. A join-token secret per non-default game from its
     first deploy; the default game keeps `JOIN_TOKEN_SECRET`.
   - `JWT_SECRET` comes off every game-server pod, on every stack, the single-game one
     included. The pods use it only for two startup warnings, and holding it lets a
     compromised pod sign gateway tokens (and, because it is also Nakama's session key,
     Nakama sessions) for any user and, after this ADR, any game.
   - Cost: the two warnings go, and the equality check between the two secrets moves to
     deploy time (D7).
   - Without the second measure, the first does not close cross-game impersonation.
6. **Where do a future game's content and Shared.GameLogic live, and does each game get its
   own image?**
   - Answer (2026-11-13): one image per game (D6 Option B), with a `game.json` manifest
     check at boot.
   - The content lives in this repository, under `content/<game>/`, while the game shares
     `Shared.GameLogic` with the default game. It moves to its own repository when the game
     needs its own `Shared.GameLogic`.
7. **Is any currency, item or progression shared between games?**
   - Answer (2026-11-13): no. Wallet keys, rosters, leaderboards and parties are all per
     game.
   - If cross-game rewards are wanted later, they get their own decision.
8. **Do the four criteria in D7 decide when a game gets its own stack?**
   - Answer (2026-11-13): yes.
   - Criterion 1 (production is not shared with development) applies without exception.
9. **Game state: a database per game, or shared tables with a `game_id` column?**
   - Answer (2026-11-13): a database per game on the shared instance (D5 Option A), each
     with its own login role.
10. **How are server ids kept unique across games?**
    - Answer (2026-11-13): a stack-wide invariant, with non-default ids prefixed `<game>-`
      and checked at startup, at registration and at allocation (D2 Option S1).
    - Not taken: a game in every id key (S2), which touches every reader and writer of a
      server id in both languages.

**Follow-up work.**

- **S**: Leg 1. In Go and C#, with parity tests: the `gid` claim, the `game_id` registry
  field and key helper, `game_id` in the kick payload (and `docs/API.md`), `DefaultGameID`
  (`cuvara`), and the format validators (game id, map id, game-qualified server id).
- **M**: Leg 2, the game server side: `GAMESERVER_GAME_ID`, the server-id check, the guarded
  registration, the join check, the metrics tag on every path with its meter-wide test, the
  event payloads, the content manifest, `game_id` on the `reward_kills`, `reward_kill` and
  `submit_kill` calls, and removing the `JWT_SECRET` read.
- **M**: Leg 3, the gateway: the session key, the `(game, user)` connection map and kick
  targeting with the `jti` guard, the lookup, the per-game allocator with its server-id
  check, the join-token keyring, the metrics, map id validation, and `game_id` in the
  `party_get` payload.
- **M**: Leg 4, the Nakama plugin: the hooks, the allow-list, the resolver over every name,
  per-game leaderboards and `gid` minting, and the optional payload `game_id` on
  `reward_kill`, `reward_kills`, `submit_kill` and `party_get` for calls without a session.
  Include a test that a session refresh keeps the `game` var, and one that `submit_kill`
  and `reward_kills` with a non-default `game_id` write `<game>.kills_alltime`, not
  `kills_alltime`.
- **M**: Leg 5, ops: a database and a login role per game, the Secrets, `JWT_SECRET` removed
  from game-server pods, `<game>-`-prefixed fleets and a namespace per game with a quota, the
  image-per-game CI build, and dashboards and alerts by game.
- **S**: Once leg 1 lands, update the root `CLAUDE.md` connection flow and the
  `backend/TEAM.md` contracts for `gid` and `game_id`. At the same time, add a
  "(per game, ADR-33)" note to the statements in ADR-2 and ADR-18.
- **S**: When leg 3 touches `gateway/registry/watcher.go`, fix the stale "Pub/Sub channel"
  comment at line 30.

---

## ADR-34 — Economy core: every value is a catalog resource, every change is a changeset, and the hub publishes the catalog

**Status:** accepted 2026-11-26 (owner decision: data-driven economy managed from the web hub). Extends ADR-1, ADR-6, ADR-30, ADR-31 and
ADR-33. Design source: `game-authoring` `GD-economy-system-001` and `GD-economy-handoff-001`.

**Context.** The economy is one currency, `gold`, credited at a fixed 10 per mob kill by
`reward_kills` (`backend/nakama/economy/reward_batch.go`). Experience is a `character_state.xp`
column that never changes. Items and loot tables are repo content files loaded at boot.
Nothing spends currency, there is no shop, no operator adjustment, no purchase validation and
no ledger reader. The owner wants one economy flow between client, server and web hub in which
any new currency (gold, gem, experience, ...) or item is added from the hub with no code change
and no rebuild. Two placements were compared: moving the bag into Nakama storage so that every
value move is one `MultiUpdate`, or keeping ADR-31.3 and joining the stores with a saga. All
servers of one game share one game-state database (ADR-33 D5), items are not cached in the game
server, and pickup, potion use and experience gain are hot paths that today never leave the
game server and its database.

**Decision.**

1. **Resources are catalog data.** Currencies and items are definitions in a versioned
   catalog, together with reward tables, loot tables, vendors and offers, the level curve and
   purchase bundles. A currency declares `holder` (`account` or `character`), `kind` (`soft`,
   `premium`, `progression`), an optional cap, an icon key and HUD visibility. An item keeps
   today's fields and adds a sell value, an icon key and an optional use effect from a fixed list
   of effect types. A new effect type is the only economy change that needs code.
2. **The hub is the source of truth for the economy catalog** (amends ADR-30 for economy
   content). The web hub authors the entries with its draft, review and publish flow and
   publishes one validated catalog document per game and environment into Nakama storage through
   the server-only RPC `admin_catalog_publish`. Publish refuses unresolved references, removing an
   item or currency that players hold, and changing a held currency's holder (deprecate instead).
   The repo content files become the seed the hub imports and the fallback before the first
   publish, which reproduces today's behaviour (`gold`, 10 per kill, experience unchanged).
3. **Live catalog.** Game servers read the catalog version from Nakama at boot and poll it; a
   new version is validated and swapped in atomically between ticks, then served on the existing
   `/content` endpoint with a new hash, and a catalog-version push tells connected clients to
   refetch. Every economy operation records the catalog version it used.
4. **Placement by holder; ADR-31.3 is kept.** Account-held currencies live in the Nakama wallet,
   scoped per game. Character-held currencies (a new `character_currencies` table, which
   experience migrates into) and items live in game-state Postgres, written only by the game
   server. Rejected: inventory in Nakama, because it puts an HTTP call to Nakama on every pickup,
   potion and experience gain and makes Nakama gameplay-critical for frequent operations. Revisit
   when most item movement happens outside the world (web shop, auction).
5. **One economy core applies changesets.** A changeset is a list of `{resource id, delta}`
   with an operation id, a reason and the catalog version. No feature writes a wallet, a balance
   or the bag directly. The core splits a changeset by store:
   - character side only: one Postgres transaction keyed by the operation id;
   - account side only: `economy_apply` on Nakama (server-only), one `MultiUpdate` with a
     create-only receipt in `economy_receipts` and the wallet change with the ledger on;
   - both: an `economy_ops` outbox row in game-state Postgres, the debit side first, then the
     credit side, finished by a reconciler at boot and periodically, compensated with a derived
     operation id when the second side refuses. Replays reuse the same operation id.

   Balances never go negative or above a cap; such a changeset is refused as a whole.
6. **Sources and sinks are changesets.** Kill rewards come from the mob type's reward table
   (`reward_kills` v2 sends kills by mob type; v1 stays accepted). Vendor offers are a cost and a
   give changeset (`ShopList`, `Buy`, `Sell` opcodes, interaction range checked). Level is derived
   from experience through the level curve and replicated as the existing `level` stat (ADR-30).
   After any applied changeset the game server pushes a resources-changed message with the
   changed balances and bag rows. The client sends intents only, never prices or amounts.
7. **Operator actions are server-only RPCs called by the hub.** `admin_wallet_adjust` (any
   account currency) writes the change and an `admin_audit` object (actor, reason, before and
   after) in one `MultiUpdate`. Character-held currencies and items go through `admin_deliver`:
   a create-only `deliveries` object that the game server applies as a changeset with the
   delivery id as operation id when the character is in the world, then acks.
   `admin_ledger_list` and `admin_purchase_list` read the history. The Nakama console stays a
   break-glass tool.
8. **Purchases behind an interface.** `PurchaseValidator` has a fake for development and tests;
   Apple, Google and Steam wrap Nakama's purchase validation and are tested with real store
   accounts later. `purchase_validate` is keyed by the store transaction id and applies the
   bundle: account currencies in one `MultiUpdate`, the rest as a delivery.
9. **System collections are server-written only.** Before-hooks refuse client storage writes to
   the catalog, receipts, audit, deliveries and purchases.
10. **Localized catalog text.** Every name and description is a map by locale with a required
    default locale; the client uses the device locale and falls back to the default.
11. **Assets live outside the catalog, referenced by it.**
    - 2D assets (icons, offer images) are uploaded in the hub to S3-compatible object storage
      (MinIO on a VPS, or R2/S3), stored immutably by content hash, and referenced as
      `{url, sha256, width, height}`. The client downloads them on first use into a hash-keyed
      cache and shows a placeholder until then. No Unity build is involved.
    - 3D assets (world models, drop prefabs, effects) go through Unity and ship as remote
      Addressables content builds (remote catalog on) that client CI uploads to the same storage
      under a content version, with a manifest of addressable keys. The catalog references them by
      visual key; the hub offers and validates keys from the manifest of the content build the
      environment targets; a missing key falls back to a generic placeholder. New 3D art is a
      content build, not an app release.

**Consequences.** Adding a currency or an item is a hub entry and a publish. Changesets that
touch both stores are eventually consistent but exactly-once on each side; a stuck operation is a
pending row and a metric, not lost value. Hot paths stay local. Economy content leaves the repo
review flow and gains the hub's draft, review and audit flow instead. The shared `http_key`
(ADR-33) now also guards operator RPCs, so key rotation and per-game keys matter more. Trading,
mail, stash, auction and season rewards are out of scope for v1 and reuse changesets and the
delivery inbox. The kill-reward batcher stays in memory in v1; its durable outbox is a follow-up.

**Follow-ups.**

- **M**: Nakama leg: catalog publish, validate and read; `economy_apply`; admin RPCs;
  `reward_kills` v2; `PurchaseValidator` with the fake; the before-hooks; API and DESIGN docs.
- **M**: Game server and `Shared.GameLogic` leg: catalog loader and live swap, the economy core,
  outbox and reconciler, `character_currencies` with the experience migration and level curve,
  `ShopList`, `Buy`, `Sell` and the resources-changed and catalog-version pushes (new SGL tag),
  vendor points of interest, the delivery puller.
- **M**: Hub leg (StudioHub): gamedata types for the catalog, the economy module and pages, the
  Nakama RPC client, the asset upload to object storage, and the Addressables manifest reader.
- **M**: Client leg: catalog-driven resource and shop services, generic currency HUD, shop
  screen, the purchase flow on the IAP interface, the hash-keyed 2D asset cache, localized text,
  and remote Addressables with a CI content build that uploads bundles and the key manifest.
- **M**: Ops leg: S3-compatible object storage per environment (MinIO in the compose and k8s
  stacks), bucket policy for public reads, credentials as secrets, a CDN in front later.
- **S**: Durable outbox for the kill-reward batcher.

---

## ADR-35 — The engine reaches game rules only through static engine hooks, and a stub gate proves it

**Status:** accepted 2026-12-09 (owner decision: a customer owns the rule bodies of their game, the platform owns the engine). Extends ADR-10 and ADR-12. Contract and procedures:
[`backend/gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md`](../gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md). Hosting design: ADR 0002 in Cuvara/hosting-platform, sections 1 (contract version) and 3 (per-tenant engine build).

**Context.** A customer keeps `Shared.GameLogic` (SGL) in their own Unity project and replaces its source wholesale. The platform compiles a game server engine (`GameServer/`) against that source. ADR-10 made the SGL one pure library shared by the server and the client, and ADR-12 put the server's Arch systems on top of it, so the engine called rule code directly: `GameConstants` values, `CombatLogic.CalculateDamage`, `AbilityLogic`, `HitboxHistory`, `StatusSet.Effective*`, `ContentValidation`, `EconomyLevels` and `MapGeometryValidation`. Phase 1 of the engine contract inventoried every SGL member the engine references (526) and classified it: (a) engine contract, (b) rule implementation, (c) unclear. The stub proof then compiled the engine against an SGL that kept only class (a) members. It failed with 50 errors caused by 31 class (b) and (c) members. A customer who changes a rule body or a tuning constant must not need a different engine, and a customer who renames or removes a member the engine needs must get an error at the contract check, not a broken engine at deploy time.

**Decision.**

1. **Engine hooks.** The engine calls rules only through `public static class` types in the new namespace `Shared.GameLogic.EngineHooks` (folder `Shared.GameLogic/EngineHooks/`): `CombatHooks` (damage, effect damage and heal, heal clamp, rewind clamp and `MaxRewindMs`), `StatusHooks` (`Effective*` with the `StatusSet` as first parameter, `DefaultCapacity`), `TuningHooks` (`AttackRange`, `InputDeadzoneSq`, `AttackCooldownTicks`, `MaxBankedMovementTicks`) and `ContentHooks` (id, content, catalog, vendor-point and map geometry validation, `LevelFor`). Names, parameter types and `in`/`ref`/`out` modifiers are frozen, and they keep those of the member they replace (ADR-10 frozen signatures). The default bodies delegate one to one to the existing rule code. That code (`GameConstants`, `ContentValidation`, `EconomyLevels`, `MapGeometryValidation`, `CombatLogic`, `AbilityLogic`, `HitboxHistory`, `StatusSet`) is not changed, moved or removed: the client packages reference it and the golden vectors replay it. The hook classes are class (a) in `classification.tsv`. A customer replaces a rule by editing a hook body, or the rule code it calls.
2. **Static members, not interfaces, not `const`.**
   - *Why not interfaces.* The platform compiles a per-tenant engine against the customer's SGL source, so the replacement point is a source signature that the compiler binds. An interface needs a mutable registration point (a static field or a container that the engine fills at boot) and a virtual call on the tick path, for no gain: nothing is swapped at run time. Static calls on the reference-type `StatusSet` allocate nothing and stay NativeAOT-safe, which keeps the zero-allocation tick rule (ADR-10, ADR-13).
   - *Why not `const`.* A `const` is inlined into the engine at compile time and loses the rule's name. A `const` whose initializer names a rule member also breaks the stub, which keeps const initializers. Every hook value is a static property or method (`=> GameConstants.AttackRange`).
3. **Class (c) resolution.**
   - `GameConstants.DefaultTickRate` becomes class (a): it is a contract constant. The client derives its integration step from it, and it is a default-parameter value, so it must stay a `const`.
   - `GameConstants.DefaultAoiRadius`, `DefaultKeyframeInterval`, `DefaultMapWidth` and `DefaultMapHeight` are server configuration. The engine reads its own copies with identical values from `GameServer/Server/ServerDefaults.cs` (`AoiRadius`, `KeyframeInterval`, `MapWidth`, `MapHeight`) and no longer reads them from SGL. The SGL members stay for the client.
   - Doc `<see cref>` references from the engine to rule members became `<c>` text, because a cref binds in the inventory and counts as a reference.
   - `Shared.GameLogic.SglIdentity` gets its own class (g), tool-generated build identity. `tools/sgl-identity` (in a customer export, `SglTools/sgl-identity.py`) writes it into every SGL. The engine reads its names and types (`SglIdentity.Id`, `SglIdentity.Version`: the join handshake's SGL check and the registry fields), but its const values change with every SGL source edit and every release, so it is never in `contract-baseline.txt`; `sgl-identity --check` checks its freshness. The stub keeps every class (g) declaration verbatim, const values included, and an SGL without `SglIdentity` still fails the gate, which lists the type and its two consts as absent references.
4. **The gate.** The proof is an always-on xUnit test, `GameServer.Tests/Contract` `StubProofGateTests.Engine_compiles_against_the_class_a_stub`. It builds a stub SGL that keeps only the baseline's class (a) members with throwing bodies, compiles `GameServer/**/*.cs` against it and fails listing each compile error. It has no environment variable, so `ci-dotnet.yml` runs it in the ordinary `dotnet test`. Only the report rewrite (`stub-proof.txt`) stays opt-in (`SGL_STUB_PROOF=1`). `ContractCompatTests` still fail, naming the member, when a baseline member is removed or its signature changes; deliberate-break self-tests prove it for a removed hook member and for a removed `GameConstants.DefaultTickRate`. A new rule call from the engine that has no hook therefore fails the tests of the branch that adds it. Rules in `classification.tsv` that now match nothing (the class (b) and (c) members the engine no longer references) are listed in the test output and do not fail.
5. **Versioning.** The change is additive: no SGL member is removed or changed. `Shared.GameLogic` package `0.9.0` -> `0.10.0` (new public API), engine contract version `0.1` -> `0.2` (MINOR, ADR 0002 section 1; `tools/sgl-template/engine-contract-version`). The wire `protocol_version` and `wire.proto` do not change. A later change to a hook signature is MAJOR, a new hook or a new frozen member is MINOR.

**Consequences.**

- Replacing a rule is a source edit under `Shared.GameLogic/`. The engine does not change for it, and the golden vectors and the stub gate say whether the SGL still fits.
- The engine can no longer call a rule directly. A new rule call needs a new hook (additive, MINOR bump, class (a) in `classification.tsv`, baseline regenerated with `SGL_CONTRACT_REGEN=1`), and the gate fails until it exists.
- One more static call per rule call on the tick path. The engine-rewiring tasks kept behaviour identical: golden vectors and the tick allocation test are unchanged.
- **The SGL content id changes** (`SglIdentity.Id`, new files). A server built from this change refuses a client built on `sgl-v0.9.0` with `sgl_version_mismatch` under the default `GAMESERVER_SGL_MISMATCH=refuse` (ADR 0002 section 5). Order of release: tag `sgl-v0.10.0` after the server change merges, move the client pin of IndieRPGMMOAdventure to it, then deploy the server. Deploying the server first locks out current clients. Netcode keeps its own SGL pin: the change is additive and needs no resync.
- The default hook bodies keep the engine and the client on the same rules until a customer edits one, so the shared-simulation guarantee of ADR-10 is unchanged for the reference game.
- The hooks cover what the engine references today. Rule behaviour that only the client runs (for example the movement code the client predicts with) is outside this decision.

**Alternatives rejected.**

- *Interfaces with registration* (decision 2).
- *`const` or `static readonly` tuning values read straight from `GameConstants`*: a `const` is inlined and breaks the stub, and the engine would still name a rule member.
- *Moving the rule code out of SGL into the engine*: the client packages and the golden vectors need it, and the customer could no longer own it.
- *One `IRules` facade type*: one large frozen surface. Four areas let a MINOR addition touch one file and keep the review per area small.
- *Keeping the stub proof opt-in*: an opt-in check does not run when someone adds the next direct rule call.

**Follow-ups.**

- **S**: tag `sgl-v0.10.0` and move the client pin of IndieRPGMMOAdventure (`rpg-factory:pin-bump`), after the server change merges and before it deploys.
- **S**: tell the hosting builder about contract 0.2 (ADR 0002 section 1); `SglTools/engine-contract.txt` carries it in each export.

**Note 2026-12-14 (drill L12).** [`deploy/docs/drills/2026-12-14-sgl-e2e-l12.md`](../deploy/docs/drills/2026-12-14-sgl-e2e-l12.md) is the first end-to-end proof of the SGL identity check on a tenant: a customer SGL with one changed damage rule and its golden vectors was built into a game server image and deployed to a test tenant with the tenant scripts. The server applied the new rule (16 per hit, control 8, 8 again after rollback), a client with the old SGL id was refused with `sgl_version_mismatch`, and the rollback took 4.68 s. The Hub path remains **unproven**: no build id or release id exists, because no hosting-platform server implements builds, releases or rollback ([hosting-platform#6](https://github.com/Cuvara/hosting-platform/issues/6)) and the VM Hub has no hosting integration ([StudioHub#15](https://github.com/Cuvara/StudioHub/issues/15)). The drill also did not exercise the gateway TLS hop (rpg-mmo-server#564) or a Unity client.

---

## ADR-36 — Customers add commands and content fields through engine hooks, not engine changes

**Status:** Accepted (approved-by: owner, 2026-12-22, via parent run lead). The
[open questions](#adr-36-open-questions-for-the-owner) stay open as follow-ups; an answer that
changes a decision amends this record. Extends ADR-30 (command channel) and ADR-35 (engine
hooks, stub gate), and applies ADR-19 (content is data) to customer data. Answers open
question 3 of ADR 0002 in Cuvara/hosting-platform
(`docs/decisions/0002-customer-game-logic-deploy.md`). ClickUp X1 86ez0fkn8.

Every number below that is a limit (sizes, rates, counts) is a **proposed placeholder** (open question 3).
None of them is measured. The existing command limits they sit beside are also placeholders
(`GameServer/Commands/CommandSession.cs:7-11`). Paths without another root are relative to
`backend/gameserver-dotnet/`. `tools/` paths are relative to the repository root, and
`Netcode/` paths are in the Cuvara/Netcode repository.

### Context

A customer keeps `Shared.GameLogic` (SGL) in their own Unity project and replaces its
source. The platform compiles a per-tenant NativeAOT game server engine against that
source (ADR-35; ADR 0002 section 3). ADR-35 lets a customer change a **rule body** without
an engine change. It does not let a customer add a **command** or a **content field**:

- **Commands.** The command channel (ADR-30 decision 4) carries
  `CommandRequest { seq, opcode, payload }`, `CommandResult { seq, ok, error, payload }` and
  `ServerPush { opcode, payload }` (`backend/shared/proto/wire.proto:1045-1071`). Opcodes are
  `Shared.GameLogic/Gameplay/GameplayOpcodes.cs`: requests 1-99 (1-8 shipped), pushes "100
  and up" (100-102 shipped), numbers frozen once shipped (`:9-10`). The router accepts only
  `GameplayOpcodes.IsKnownRequest` (`GameServer/Commands/CommandRouter.cs:154`), and every
  handler is a `case` in `CommandRouter.ExecuteAsync` (`CommandRouter.cs:195-275`), which is
  engine code. ADR 0002 section 1 therefore lists a new opcode as "an engine change
  request, not a customer change", and its open question 3 asks whether customers must be
  able to add commands themselves.
- **Content fields.** Content is JSON in `backend/content/` (ADR-19). The server parses it
  into engine DTOs with a source-generated `System.Text.Json` context
  (`GameServer/Content/ContentJson.cs:24-60`, `:301-306`) and builds the SGL schema types
  (`Shared.GameLogic/Content/`). A new field needs a DTO member, a schema member and a
  parser change, so it is also an engine change (ADR 0002 section 1, "Content schema" row).
  The context sets no `UnmappedMemberHandling`, so a field the engine does not know is
  **ignored without a message** today (`ContentJson.cs:301-306`), and the loader reads only
  the files it names (`GameServer/Content/ContentLoader.cs:130-145`).

Facts about the current command path that this decision builds on:

- **Threads.** `OnRequest` runs on the connection's read loop and does only decode, version
  gate, rate limit, opcode check and enqueue. Handlers run on a per-connection worker task on
  the thread pool, one request at a time in arrival order, never on the tick thread
  (`CommandRouter.cs:24-39`, `:122-164`; `CommandSession.cs:99-119`).
- **Rate limit.** There is **one token bucket per connection** for every opcode,
  `CommandLimits.BurstCapacity = 10` and `RefillPerSecond = 5.0`, plus a queue of
  `MaxQueued = 8` (`CommandSession.cs:12-28`, `:86-97`). There is **no per-opcode limit**.
  ADR-30's consequences say "the command router validates and rate-limits per opcode"; the
  code limits per connection only. This record does not change that sentence of ADR-30; it
  states the per-opcode rule for the customer range (decision 3).
- **Size.** No per-command payload cap exists. The only bound is the frame cap,
  `WireProtocol.MaxMessageSize = 1 << 20` (`GameServer/Net/WireProtocol.cs:76`).
- **Errors.** `GameplayErrors` has `unknown_opcode`, `invalid_payload`, `rate_limited`,
  `unavailable` and opcode-specific codes (`GameplayOpcodes.cs:65-108`). A handler exception
  is answered `unavailable` (`CommandRouter.cs:179-184`).
- **Metrics.** `gameserver.commands.received`, `.accepted` and `.rejected{reason}`
  (`GameServer/Observability/GameMetrics.cs:517-527`). `RecordCommandRejected` caches one tag
  set and one counter per distinct reason string (`GameMetrics.cs:1644-1656`), so the reason
  must stay a small fixed vocabulary. A customer error code passed straight through would
  grow that cache and the series count without bound.
- **Pushes.** The server sends pushes on the control lane before the `CommandResult`
  (`CommandRouter.cs:655-667`; `docs/API.md` "Command channel", ordering rule). The Netcode
  client raises every `ServerPush` to the application without an opcode filter
  (`Netcode/Runtime/Client/GameSessionClient.cs:731-735`, Cuvara/Netcode `develop`), so a new
  push opcode needs no Netcode change to arrive.
- **Client content reader.** The Netcode reader parses only the `items` array, reads named
  members and ignores others, and builds an items-only `ContentDatabase`
  (`Netcode/Runtime/Content/ContentJsonReader.cs:58-101`, Cuvara/Netcode `develop` at
  `07b50e31`). An extra member on an entry therefore does not break a current client. The
  client has no ability, stat or status entries today.
- **Replaceable types.** The customer replaces all of SGL, including the types the engine
  calls. The compat check and the stub gate check the baseline: the signatures and `const`
  values of the class (a) members the engine references, not their bodies
  (`docs/SGL-ENGINE-CONTRACT.md`, "Baseline", "Stub gate" and "Limitations"). A method body
  in SGL is therefore customer code, even when it is a helper that this record defines.

### Decision 1 — A reserved customer opcode range, disjoint from the Cuvara ranges

| Range | Owner | Direction | Shipped today |
|---|---|---|---|
| `0` | — | never sent, always refused | — |
| `1-99` | Cuvara | requests | 1-8 |
| `100-999` | Cuvara | pushes | 100-102 |
| **`1000-1999`** | **customer** | **requests** | — |
| **`2000-2999`** | **customer** | **pushes** | — |
| `3000` and up | reserved, unassigned | — | — |

- **The numbers are frozen** from the SGL release that ships them, like every shipped opcode
  (`GameplayOpcodes.cs:9`). They are **contract constants**, the class (a) kind that ADR-35
  decision 3 gives `GameConstants.DefaultTickRate`: they are wire values, so they stay
  `const` and their values are in the baseline. A customer may not change them.
- **The Cuvara push range is narrowed from "100 and up" to 100-999.** No shipped number moves:
  `FirstPush = 100` stays, and `IsKnownPush` already accepts only 100-102
  (`GameplayOpcodes.cs:51-57`). Only the remark at `GameplayOpcodes.cs:10` changes.
- **One number never names both a request and a push**, which keeps the existing rule
  (`GameplayOpcodes.cs:10`).
- **The engine checks the ranges with the constants, not with the predicates.** A
  predicate body is customer code (Context, "Replaceable types"). A `const` value is compiled
  into the engine and its baseline line pins it. `IsCustomerRequest` and `IsCustomerPush` are
  for SGL and client code.
- Every customer opcode fits a 2-byte protobuf varint, like Cuvara opcodes above 127.
- **Additions to `GameplayOpcodes`**, append only (X2):

  ```csharp
  public const uint LastRequest = 99;              // last Cuvara request number
  public const uint LastPush = 999;                // last Cuvara push number
  public const uint FirstCustomerRequest = 1000;
  public const uint LastCustomerRequest = 1999;
  public const uint FirstCustomerPush = 2000;
  public const uint LastCustomerPush = 2999;
  public static bool IsCustomerRequest(uint opcode) => opcode >= FirstCustomerRequest && opcode <= LastCustomerRequest;
  public static bool IsCustomerPush(uint opcode) => opcode >= FirstCustomerPush && opcode <= LastCustomerPush;
  ```

**What the server answers.**

| Request opcode | Answer |
|---|---|
| Customer request opcode that the customer SGL does not register | `unknown_opcode`, `seq` echoed, nothing runs. The same answer a newer client gets from an older server today (`GameplayOpcodes.cs:67`) |
| Customer **push** number (2000-2999) sent as a request | `unknown_opcode` |
| `3000` and up, or an unshipped Cuvara number | `unknown_opcode` (unchanged) |
| Any opcode from a peer below protocol 3 | `unknown_opcode`, reason `protocol_version` (unchanged, `CommandRouter.cs:139-146`) |

The client cannot tell "not registered" from "older server". That is deliberate: in both cases
the answer to the client is "this server does not serve that command".

### Decision 2 — `CommandHooks`: static hook bodies, a table the engine builds at boot

**Where.** A fifth engine hook class, `Shared.GameLogic/EngineHooks/CommandHooks.cs`, namespace
`Shared.GameLogic.EngineHooks`, beside `CombatHooks`, `StatusHooks`, `TuningHooks` and
`ContentHooks` (ADR-35 decision 1). The value types it names go in
`Shared.GameLogic/Gameplay/`. All of them are class (a) in `classification.tsv`.

**Frozen signatures** (C# 9, `netstandard2.1;net10.0`; X2 writes them exactly):

```csharp
namespace Shared.GameLogic.EngineHooks
{
    public static class CommandHooks
    {
        // True when this SGL handles customer request `opcode` (1000-1999).
        // Default: no customer command is registered.
        public static bool IsRegistered(uint opcode) => false;

        // Rate class 0-7 of a registered opcode (decision 3). Default 0.
        public static int RateClass(uint opcode) => 0;

        // Limit of one rate class (decision 3). The engine clamps both values.
        public static void RateLimit(int rateClass, out int burst, out int refillPerMinute)
        {
            burst = 5;
            refillPerMinute = 120;
        }

        // Runs one admitted customer request. Synchronous; writes only into `context.SessionState` and `reply`.
        public static CommandOutcome Handle(
            uint opcode, ReadOnlySpan<byte> payload, in CommandContext context, ref CommandReply reply) =>
            CommandOutcome.Fail(GameplayErrors.UnknownOpcode);
    }
}

namespace Shared.GameLogic.Gameplay
{
    using Shared.GameLogic.Components;             // Vec3
    using Shared.GameLogic.Content;                // ContentDatabase

    // Signatures only; X2 writes the member bodies.
    public readonly ref struct CommandContext      // built by the engine for each request
    {
        public CommandContext(string userId, string characterId, uint protocolVersion,
            bool hasPosition, Vec3 position, ContentDatabase content, Span<byte> sessionState);
        public string UserId { get; }
        public string CharacterId { get; }          // "" when no character is bound
        public uint ProtocolVersion { get; }
        public bool HasPosition { get; }
        public Vec3 Position { get; }               // read once per request, through the world's locked API
        public ContentDatabase Content { get; }     // immutable; includes the custom fields (decision 4)
        public Span<byte> SessionState { get; }     // this connection's customer bytes (below)
    }

    public ref struct CommandReply                 // over engine-owned buffers
    {
        public CommandReply(Span<byte> response, Span<byte> pushBuffer, int maxPushes);
        public Span<byte> Response { get; }         // capacity = the response cap
        public int ResponseLength { get; set; }
        public bool TryAddPush(uint opcode, ReadOnlySpan<byte> payload); // default: false outside 2000-2999 or over a cap
        public int PushCount { get; }                                    // read back by the engine, then checked
        public bool TryGetPush(int index, out uint opcode, out ReadOnlySpan<byte> payload); // read back, then checked
    }

    public readonly struct CommandOutcome
    {
        public static CommandOutcome Ok { get; }
        public static CommandOutcome Fail(string error);
        public bool IsOk { get; }
        public string Error { get; }                // "" when ok
    }
}
```

The context and reply are structs so that a later field is an additive constructor overload
and property (MINOR), and the `Handle` signature does not change. Removing or retyping any
member is MAJOR (ADR-35 decision 5).

**How a customer registers a handler.** The customer edits the bodies of `IsRegistered`,
`RateClass`, `RateLimit` and `Handle` in their SGL, usually a `switch` on the opcode that calls
their own code. The per-tenant build already compiles the unchanged engine source against the
customer SGL (ADR-35, ADR 0002 section 3), so this needs **no engine source change, no engine
release and no Cuvara engine rebuild** beyond the tenant build that every SGL change already
triggers.

**The table is built once, at boot.** At startup the engine calls `IsRegistered` for each of
the 1000 customer request numbers, `RateClass` for each registered one and `RateLimit` for each
rate class in use. It keeps the answers in fixed arrays (a registered flag and a rate class per
opcode, one limit per class). After that, the read loop decides "registered" and "which bucket"
with an array lookup, and **customer code never runs on the read loop**. Boot fails, with the
opcode and the value, when a hook throws, when `RateClass` returns a value outside 0-7, or when
`RateLimit` returns a burst or refill below 1. Values above the engine ceilings (decision 3) are
clamped and logged at Warning. The startup log states how many customer opcodes are registered.

**Why static bodies and not a run-time registration table.** The same reasons as ADR-35
decision 2: the replacement point is source the tenant build compiles, nothing is swapped at
run time, and a registration table needs a mutable static and an init call that is itself a
hook. The boot-time table above gives the read loop the speed of a table without a mutable
registration API.

**Zero allocation on the dispatch path.** The dispatch path is the range check, the table
lookup, the rate-class bucket and the `Handle` call. It allocates nothing per request:

- `Handle` takes `ReadOnlySpan<byte>` over the request's existing payload bytes, and its
  context and reply are `ref struct`s over engine-owned buffers.
- The per-connection buffers (session state, response, pushes) and the eight rate-class buckets
  are allocated **once**, with the connection's first customer command, and reused.
- No closure, delegate, boxing, LINQ or `async` is on the path. `Handle` is synchronous, so the
  `ref struct`s never cross an `await`.

The existing reply path still allocates what it allocates today for every command: the decoded
`CommandRequest`, one `byte[]` for the result payload and the envelope
(`CommandRouter.cs:639-653`). This record does not change that. X2 proves the dispatch part with
an allocation test in the pattern of the tick allocation test. The customer's own `Handle` body
is not checked for allocation. Zero allocation there is a recommendation, because the command
worker is not the tick thread (ADR-10 and ADR-13 make the rule for the tick).

**NativeAOT, C# 9 and `netstandard2.1`.** `ref struct`, `readonly ref struct`, `in` and `Span<T>`
are C# 7.2 and `netstandard2.1`. Nothing needs `unsafe`, function pointers, reflection, dynamic
loading, `record struct` (C# 10) or static abstract members (C# 11). A customer assembly cannot be
loaded at run time under NativeAOT (ADR-11), and `builder/sgl-scan` bans assembly loading anyway
(ADR 0002 section 3, step 3).

**What a handler may read.** The request payload; the `CommandContext` (user id, bound character
id, peer protocol version, the caller's position captured once per request, the immutable
`ContentDatabase` with its custom fields); the connection's `SessionState`; its own `static
readonly` data.

**What a handler may change.**

- **The reply:** response bytes up to the response cap, and up to the push count cap of pushes
  **in the customer push range, to the requesting connection only**. The default `TryAddPush`
  returns false for any other opcode. That is a help for the handler, not the guard:
  `CommandReply` is SGL source that the customer can replace (Context, "Replaceable types").
  The guard is the engine's output check after `Handle` returns (outcome rules below). A
  handler therefore cannot send a Cuvara push such as `InventoryChanged` (100) or
  `ResourcesChanged` (101), even with a changed `CommandReply`.
- **`SessionState`:** a fixed block of bytes per connection, zeroed when the connection is
  created and discarded when it closes. It is **not persisted** and does not survive a
  reconnect or a map transfer. The engine passes a scratch copy in a buffer that it owns. It
  copies that buffer into the connection's state only after an `Ok` that passes the output
  check, and it reads the buffer directly, never through `CommandContext`. A failed, throwing
  or rejected handler therefore leaves the previous state.

**What a handler may not change.** The world or any ECS state, the character store, the
economy core or any balance, other connections, and mutable static state. The handler runs on
the thread pool, concurrently with the tick and with other connections' handlers, so a mutable
static is a data race. In v1 the engine cannot enforce the static rule; a `sgl-scan` rule is a
follow-up. A customer command that must change game state (grant a resource, move an item,
apply a status) is **not** in v1 (open question 2).

**Outcome rules: the engine checks all output.** `CommandOutcome` and `CommandReply` are SGL
types, so every value that the engine reads back from them (`IsOk`, `Error`, `ResponseLength`,
`PushCount`, `TryGetPush`) comes from code that the customer can replace. The engine treats
these values as untrusted input. It checks them against its own limits (`CommandLimits`,
decision 3) and the opcode constants (decision 1) after `Handle` returns, **before it sends a
push or commits `SessionState`**:

1. Read `IsOk` once. On a failure, read `Error` once; the code must match
   `^[a-z][a-z0-9_]{0,31}$`. The engine reads nothing else from a failed reply.
2. On `Ok`, `ResponseLength` must be from 0 to the response cap, which is the length of the
   response buffer that the engine passed in. The engine sends the response bytes from that
   buffer, never from a span that the reply returns.
3. On `Ok`, `PushCount` must be from 0 to the push count cap. For each index, `TryGetPush`
   must return true, the opcode must be in 2000-2999 (compared with the constants), and the
   payload must be at most the push payload cap. The engine copies each payload into its own
   outgoing message. It checks all pushes before it sends the first one.

When every check passes, an `Ok` sends the pushes in order, then the `CommandResult` with
`ok = true` and the response bytes, the same ordering as the Cuvara commands (`docs/API.md`,
"Command channel"). Then the engine commits `SessionState`. A valid `Fail(code)` sends no push,
keeps the previous `SessionState` and answers `ok = false` with `code`.

When a check fails, or when `Handle`, the `CommandContext` or `CommandReply` constructor, or
any reply or outcome member throws, the engine sends no push and keeps the previous
`SessionState`. It answers `ok = false` with `unavailable` and counts the reason `unavailable`
(decision 3). It logs a Warning with the opcode and the check that failed, at most once per
minute per opcode, like the duration warning. The `GameplayErrors` codes keep their meaning
when a customer returns them.

### Decision 3 — Validation and rate limits

Order of checks for a customer request. The first two steps are today's code and apply to
every command.

| # | Check (read loop unless stated) | On failure |
|---|---|---|
| 1 | Decode the envelope; protocol 3 gate (`CommandRouter.cs:126-146`) | `invalid_payload` with `seq = 0`; `unknown_opcode` reason `protocol_version` |
| 2 | Per-connection bucket shared with the Cuvara opcodes (`CommandSession.TryAdmit`) | `rate_limited` |
| 3 | In the customer request range (the constants, decision 1) and registered in the boot table | `unknown_opcode` |
| 4 | Payload length <= request cap | `invalid_payload` |
| 5 | Rate-class bucket of this connection | `rate_limited` |
| 6 | Queue the request for the connection's worker (`CommandSession.TryEnqueue`) | `rate_limited` |
| 7 | Worker: build the context, call `CommandHooks.Handle`, check the output (decision 2, outcome rules) | the handler's code, or `unavailable` |

The shared bucket comes first, so a flood of unknown or oversized requests still spends
tokens. Customer commands share the connection's worker and queue with the Cuvara commands, so
one connection's commands still run one at a time in arrival order.

**Proposed limits (owner proposals, not measured).** They live in the engine
(`CommandLimits` in `GameServer/Commands/CommandSession.cs`), not in SGL, so a customer cannot raise them:

| Limit | Proposal |
|---|---|
| Request payload cap | 4096 bytes |
| Response payload cap | 4096 bytes |
| Pushes per command | 4, each at most 4096 bytes |
| `SessionState` per connection | 256 bytes |
| Rate classes | 8 (0-7); default class 0 |
| Default class limit (`CommandHooks.RateLimit` default body) | burst 5, refill 120 per minute |
| Engine ceiling for any class | burst <= `CommandLimits.BurstCapacity` (10), refill <= 300 per minute (the shared bucket's 5 per second) |
| Customer handler duration warning | 5 ms, logged at most once per minute per opcode |

**Per-opcode limits.** A customer gets a per-opcode limit by giving the opcode its own rate
class, so up to 8 opcodes can each have their own bucket and the rest share classes. A class
bucket is per connection. Memory is bounded (8 buckets per connection that ever sent a customer
command), and so is the metric cardinality. A slow class (for example burst 1, refill 1 per
minute) is allowed; a class faster than the shared bucket cannot take effect, because step 2
binds first.

**Rate-limit arithmetic stays in the engine.** The buckets use the monotonic clock
(`CommandSession.cs:44-80`) and are engine policy. SGL only declares the limits through the
hooks. Putting the arithmetic in SGL would let a customer edit it away. For the same reason
the engine, not an SGL helper, checks the handler's output against the caps (decision 2,
outcome rules).

**Duration.** .NET cannot pre-empt a running handler, so there is no timeout. A slow handler
delays only its own connection's queue, and it holds a thread-pool thread. The engine measures
each `Handle` call and logs the duration warning above.

**Metrics** (X2; documented in `docs/METRICS.md`). Every recording carries the base tags
`{map_id, game}` (ADR-33 D3) and no opcode tag:

- `gameserver.commands.customer.received`, `gameserver.commands.customer.accepted`.
- `gameserver.commands.customer.rejected{reason}`, with `reason` one of `unknown_opcode`,
  `invalid_payload`, `rate_limited`, `unavailable` or `customer_error`. A `Fail` with any code
  that is not a `GameplayErrors` code is counted as `customer_error`; the customer's code
  never becomes a tag value.
- `gameserver.commands.customer.duration` (histogram, milliseconds).
- The existing `gameserver.commands.*` counters keep counting every command, customer ones
  included, with the same reason mapping, so `RecordCommandRejected`'s per-reason cache stays
  bounded.

Series per pod: 2 counters + 5 reject reasons + 1 histogram, times the one `{map_id, game}`
pair. An opcode tag would multiply that by up to 1000, and is therefore not used. Per-opcode
analysis belongs in logs.

### Decision 4 — Custom content fields: a schema file in content, values inline, typed access

**Declaration.** A content set may add one file, **`custom-fields.json`**, beside `items.json`
(in a customer repository, at the root of the configured content path, default `GameContent`,
ADR 0002 Amendment A2). Absent means no custom fields: the behaviour of today. Its single
top-level key is `customFields`:

```json
{
  "customFields": {
    "schemaVersion": 1,
    "fields": [
      { "target": "item", "name": "rarity_tier", "type": "int", "min": 0, "max": 5, "default": 0 },
      { "target": "ability", "name": "school", "type": "enum", "values": ["fire", "frost"], "required": true },
      { "target": "item", "name": "set_bonus_item", "type": "ref", "ref": "item" },
      { "target": "status", "name": "icon_tint", "type": "string", "maxLength": 16 }
    ]
  }
}
```

**Values** sit on the entry they belong to, under a reserved member `custom`:

```json
{ "id": "iron_sword", "slot": "weapon", "rarity": "common", "custom": { "rarity_tier": 2 } }
```

**Targets in v1:** `item`, `ability`, `stat`, `status` (the `ContentDatabase` types). Not loot,
economy or maps.

**Types in v1:**

| Type | Value | Parameters |
|---|---|---|
| `bool` | JSON `true` or `false` | — |
| `int` | 32-bit signed integer | optional `min`, `max` |
| `float` | finite IEEE single (no NaN, no infinity) | optional `min`, `max` |
| `string` | UTF-8 text | `maxLength` in bytes, at most 256 |
| `enum` | one of the declared names; the name is the identity | `values`: 1-64 names, unique, order without meaning |
| `ref` | id of an existing entry | `ref`: one of the four targets |

Field names and enum names match `^[a-z][a-z0-9_]{0,31}$`, unique per target. At most 64
fields per target (proposal). `required: true` means every entry of the target carries a
value. A field that is not required may declare a `default`, which must itself be valid. No
arrays or nested objects in v1 (open question 5).

**An enum value is identified by its name.** No API returns a position or an ordinal, and the
order of `values` has no meaning. Removing, adding or reordering names therefore never changes
what a remaining name means. Renaming a value is a removal plus an addition. Example: `values`
changes from `["fire", "frost"]` to `["frost"]` while every entry uses `frost`. The loader
reports no `CF203`, and SGL and client code still read `frost`.

**Versioning and compatibility.**

- `schemaVersion` is the version of this **format**, owned by the engine. The engine supports
  exactly `1`. A new type, target or parameter is format 2 and an engine contract MINOR bump.
- The customer's schema and content ship from the **same commit** and are validated together
  at build and at boot (ADR 0002 section 6), so a schema change never meets old content
  inside one image. A schema change is a content change: it changes the content hash and
  keeps the SGL identity (ADR 0002 section 6), and clients refetch by hash (ADR-19
  decision 3).
- The compatibility question is **SGL code that reads a field**:

| Schema change | Content-only release possible | What catches a break |
|---|---|---|
| Add an optional field | yes | nothing to catch |
| Add a required field | yes, when every entry carries it | the loader (`CF204`) |
| Narrow a range, or remove an enum name | yes, when every value still fits | the loader (`CF203`). The remaining enum names keep their meaning, because the name is the identity |
| Add an enum name | yes | nothing to catch. SGL code that switches on the name needs a default case |
| Rename an enum name, or remove one that SGL code compares with | no | `ContentHooks.ValidateCustomFields` with `HasEnumValue` (below), when the customer declares the names their code needs. Code without that check sees no match |
| Remove, rename or retype a field that SGL code reads | no | `ContentHooks.ValidateCustomFields` (below) fails the boot and builder step 6 ("Content validation", ADR 0002 section 3), when the customer declares what their code needs. Code that only uses `TryGet*` sees "absent" |

- A client on an older SGL that reads a removed field gets "absent" from `TryGet*`. Client code
  must handle it; it is never an exception.

**How the loader validates.** The engine loader (`GameServer/Content/`, X3) parses
`custom-fields.json` and every `custom` member, then calls the SGL validator
(`CustomFieldTable.TryCreate` in `Shared.GameLogic/Content/`, X3, below). The validator returns
ordered, path-qualified errors. Then the
loader calls the new hook `ContentHooks.ValidateCustomFields`. **Every error from all three is
reported in one pass and the server refuses to boot**, exit 1, as ADR-19 decision 2 does. A
`custom` member on an engine without X3 is ignored (Context); the builder covers that case
(below).

**How SGL reads a field.** `ContentDatabase` gains `CustomFields`, a `CustomFieldTable` that is
never null (empty when the file is absent) and immutable, like the database. Proposed shape
(X3 fixes it; frozen at the SGL tag):

```csharp
public enum CustomFieldTarget { Item = 1, Ability = 2, Stat = 3, Status = 4 }
public enum CustomFieldType { Bool = 1, Int = 2, Float = 3, String = 4, Enum = 5, Ref = 6 }
public readonly struct CustomFieldHandle { /* target, type, index */ }

public sealed class CustomFieldTable
{
    public int SchemaVersion { get; }
    public bool TryGetField(CustomFieldTarget target, string name, out CustomFieldHandle field);
    public bool TryGetInt(CustomFieldHandle field, string itemId, out int value);  // item ids are strings
    public bool TryGetInt(CustomFieldHandle field, uint entryId, out int value);   // ability, stat, status ids
    public bool TryGetEnum(CustomFieldHandle field, string itemId, out string name); // the declared name, never an ordinal
    public bool HasEnumValue(CustomFieldHandle field, string name);                  // for ValidateCustomFields
    // TryGetBool, TryGetFloat, TryGetString, TryGetEnum, TryGetRef: the same two overloads each
}
```

Lookups allocate nothing. `TryGetEnum` returns the schema's own string instance for the name.
A `TryGet*` with the wrong type for the handle returns false. A missing value returns the
declared default when one exists and false otherwise.

`ContentDatabase` also gains a constructor overload that takes the table (additive). The table
is made by one **parser-neutral SGL entry point, `CustomFieldTable.TryCreate`**, which is the
validator. It takes the declarations and the raw values, each tagged with its JSON kind
(`true`/`false`, number, string, other) and its JSON path, and it returns the table or the
ordered `CF` errors. It also takes the set of targets that the caller loaded, and it skips
entry and `ref` checks against a target that the caller did not load. The server loads all four
targets, so it checks everything. Both parsers call `TryCreate` (ADR-19 decision 4: shared
schema and validator, separate parsers), so server and client apply the same checks and report
the same codes. X3 fixes its shape.

**New content hook** (frozen, `ContentHooks`, default body accepts everything):

```csharp
public static bool ValidateCustomFields(CustomFieldTable fields, List<string> errors) => true;
```

A customer whose code needs `item.rarity_tier` as an `int` writes that check here, so a schema
that drops it fails the boot with the customer's message instead of failing later at run time.

**Who can read fields in v1.** `CommandHooks.Handle` (through `context.Content`),
`ContentHooks.Validate` and `ValidateCustomFields` (they receive the database or the table), and
client code through the client's `ContentDatabase`, **for the `item` target only** (below).
**The tick-path hooks (`CombatHooks`,
`StatusHooks`) cannot**: they receive `EntityState`, `EffectSpec` and `StatusSet`, not content.
Giving them field access needs new hooks or new parameters, which is a later decision (open
question 4).

**Served to clients.** `custom` members are served as they are: the loader serves one document
verbatim and copies several documents token by token (`ContentLoader.cs:174-189`), so no code
strips them. The composed document lists its top-level keys explicitly, so X3 adds
`customFields` to it, and the schema is served under that key. There is **no server-only
custom field in v1** (open question 5). Data that must stay on the server does not belong in a
custom field.

**Client access in v1: the `item` target only.** The Netcode reader parses only `items` and
builds an items-only `ContentDatabase` (Context, "Client content reader"), so the client has no
ability, stat or status entry that could carry a value. The X3 Netcode leg (`x3-netcode-reader`,
follow-ups) therefore:

- parses `customFields` (all declarations, so the client checks the format version and the
  item fields) and the `custom` member of each item entry;
- calls `CustomFieldTable.TryCreate` with the `item` target as the only loaded target, and
  passes the table to the new `ContentDatabase` constructor;
- refuses the document on any `CF` error, as `ContentJsonReader.TryRead` refuses a document
  that fails `ContentValidation` today (`ContentJsonReader.cs:109-121`).

Fields of the other three targets are in the served document, but no client parses them in
v1. They reach the client only when Netcode reads those content types, which is a separate
decision (open question 5). Until a client runs a Netcode with this reader, its `CustomFields`
is empty and every `TryGet*` returns false, the same answer as for a removed field.

**One fixture for server and client.** X3 adds
`Shared.GameLogic/GoldenVectors/custom_fields.json`. It holds one content document whose schema
uses all six types on all four targets, the expected values, and invalid cases with their
expected codes and JSON paths. The server loader tests replay every case on all four targets.
The Netcode tests replay the item cases and the cases that check only the schema. They already
load SGL golden vectors from the resolved SGL package
(`Netcode/Tests/Editor/GoldenVectors.cs:28-63`). Both sides must produce the same item values
and the same codes and paths.

**What the builder rejects, and the message format.** Builder step 6, "Content validation"
(ADR 0002 section 3), runs **the engine's own loader validation**, compiled from the pinned
engine and the customer's SGL, without starting a server (ADR 0002 follow-up 12). It does not
use a mirrored rule set: a second implementation of the rules would drift from the boot check.
The builder also rejects a content path with `custom-fields.json` when the targeted engine
contract version is below the version that introduces custom fields, because that engine would
ignore the file. Boot and builder print the same lines, one error per line, in file order and
then document order:

```text
<file>: <json path>: <code> <message>
custom-fields.json: customFields.fields[2]: CF104 type 'integer' is not one of bool, int, float, string, enum, ref.
items.json: items[4] (id 'iron_sword'): custom.rarity_tier: CF203 value 7 is above max 5.
abilities.json: abilities[0] (id 3): custom: CF204 required field 'school' is missing.
custom-fields.json: customFields: CF301 ValidateCustomFields: item.rarity_tier must be int.
```

| Code | Meaning |
|---|---|
| `CF101` | `schemaVersion` missing, not an integer, or not supported by this engine |
| `CF102` | unknown `target` |
| `CF103` | invalid or duplicate field name |
| `CF104` | unknown `type` |
| `CF105` | invalid type parameter: `min` > `max`, bad `default`, empty or duplicate enum value, unknown `ref` target, `maxLength` out of range |
| `CF106` | a limit exceeded (fields per target, enum values) |
| `CF201` | value for a field the schema does not declare |
| `CF202` | wrong JSON type, or `custom` is not an object |
| `CF203` | out of range, not a declared enum name, string too long, or a non-finite float |
| `CF204` | required field missing |
| `CF205` | `ref` names no existing entry |
| `CF301` | an error appended by `ContentHooks.ValidateCustomFields`, prefixed with the hook name |

The codes are frozen once shipped; a new check gets a new code.

### Decision 5 — Wire impact: none

- **`wire.proto` does not change.** No message, field or enum. Customer opcodes are values of
  the existing `uint32 opcode` fields, customer error codes are values of the existing
  `string error` field, and customer payloads are the existing `bytes payload` fields
  (`wire.proto:1045-1071`). `Net/Generated/` is not regenerated.
- **`protocol_version` stays 3** (`GameServer/Net/WireProtocol.cs:106`). Rule 4 of the version
  policy (`gameserver-dotnet/docs/API.md`, protocol version table) needs a bump when a receiver that ignores the change diverges. A protocol 3 peer that
  does not know a customer opcode already gets `unknown_opcode` (ADR-30), and a client that does
  not subscribe to a customer push drops it. Nothing diverges.
- **The legacy JSON encoding** carries the same fields as before (`docs/API.md`, base64
  payload).
- **The join path is untouched:** `JoinTokenRequest`, `JoinTokenResponse`, `MsgEnterWorld`,
  the JWT and join-token claims, the sealed handshake, the Redis `servers:id` hash and the
  gateway. No ADR-36 task edits them.
- **D9 (ClickUp 86ez0fkmx, the SGL compatibility check at join) is not affected.** D9 compares
  the client's and the server's SGL content id and engine contract version at the gateway only.
  The game server's join check is unchanged: it compares the SGL content id
  (`GameServer/Server/SglIdCheck.cs`, `GameServer/Server/GameServer.cs:1783-1791`), and D9 adds
  no engine contract check there. ADR-36 changes neither D9's fields nor its rules. An ADR-36 SGL
  change is input to D9 in the same way as any other SGL change: it changes `SglIdentity.Id`, and
  it raises the engine contract MINOR (decision 6). D9 then refuses a mismatched client, which is
  the intended behaviour.
- **The ADR-36 and D9 plans share files.** Five are on the SGL identity and release side:
  `Shared.GameLogic/package.json`, `Shared.GameLogic/CHANGELOG.md`,
  `Shared.GameLogic/SglIdentity.cs`, `docs/SGL-ENGINE-CONTRACT.md` and the repository-root file
  `tools/sgl-template/engine-contract-version`. Two are game server documents: `CHANGELOG.md` and
  `docs/API.md`. Both plans also change code in `GameServer/Content/`: X3 the content loader, D9
  `GameManifest.cs` and a new `EngineContract.cs`. The rest is separate: ADR-36 work edits
  `Commands/`, `EngineHooks/` and `Gameplay/GameplayOpcodes.cs`, and D9 edits the join, gateway
  and registry code. The two plans therefore merge in sequence, not in parallel. The plan that
  merges second first merges `develop`, then regenerates `SglIdentity.cs`
  (`tools/sgl-identity/sgl-identity.py`) and the contract baseline
  (`Shared.GameLogic.Contract/contract-baseline.txt` and the generated section of
  `docs/SGL-ENGINE-CONTRACT.md`, with `SGL_CONTRACT_REGEN=1`) instead of resolving them by hand.
- **What does change for clients is HTTP content, not wire:** the `/content` document gains the
  `customFields` key and `custom` members when a content set declares them, and its hash changes,
  as with any content change (ADR-19 decision 3).

### Decision 6 — Engine contract MINOR bump; SGL release and client pin

- **Engine contract version: MINOR, additive.** X2 adds `CommandHooks`, `CommandContext`,
  `CommandReply`, `CommandOutcome` and the `GameplayOpcodes` range members: `0.2` -> `0.3`
  (`tools/sgl-template/engine-contract-version` at the repository root). X3 adds
  `ContentHooks.ValidateCustomFields`, `ContentDatabase.CustomFields`, the `ContentDatabase`
  constructor overload,
  `CustomFieldTable.TryCreate` and the custom-field types. X3 uses the same `0.3` when X2's
  bump is not yet released, and `0.4` when it is (one bump per release). No baseline line is
  removed or changed, so neither is MAJOR.
- **SGL package: the next MINOR** (new public API). D9 plans `0.10.0` -> `0.11.0`. ADR-36 takes the
  next unreleased MINOR after whatever is tagged first. The task that releases it says which;
  `package.json` is edited only by the release step (human gate `sgl-release`).
- **The SGL content id changes**, as in ADR-35. A server built from it refuses a client on the
  previous SGL with `sgl_version_mismatch` under the default `GAMESERVER_SGL_MISMATCH=refuse`.
  The order is the same as for ADR-35: merge the server change, tag `sgl-vX.Y.0`, move the
  client pin of IndieRPGMMOAdventure (`rpg-factory:pin-bump`), then deploy the server. Deploying
  the server first locks out current clients.
- **Netcode.** The typed command API (X2 Netcode leg) is a Netcode MINOR release. Netcode keeps
  its own copy of the four frozen range numbers with a parity test against its SGL pin, instead
  of calling `GameplayOpcodes.IsCustomerRequest`. A Netcode reference to a new SGL member would
  make that member part of the client side of the contract (ADR 0002 section 1), and a customer
  SGL without it would stop the client compiling.
- **Netcode custom-field reader.** `x3-netcode-reader` is a second Netcode MINOR release, after
  the SGL tag of X3. Unlike the opcode range, it cannot avoid new SGL members: it calls
  `CustomFieldTable.TryCreate` and the new `ContentDatabase` constructor. Those members are
  class (a) and in the baseline, because the server loader calls them too, so every SGL at the
  introducing engine contract version has them. Consequences:
  - That Netcode release needs that SGL release or a later one. Its stated SGL dependency
    (`x-manualDependencies` in `Netcode/package.json`) moves to that SGL tag.
  - A customer SGL below that contract version cannot compile the new Netcode, so such a
    customer stays on the previous Netcode until their SGL moves.
  - The client pin bump of IndieRPGMMOAdventure moves the SGL pin and the Netcode pin together
    (`rpg-factory:pin-bump`).
  - Server and Netcode can ship in either order for content: a current client ignores
    `customFields` and `custom` (Context). The deploy order above still holds for the SGL
    content id.
- **The engine contract gate.** The stub gate (ADR-35 decision 4) keeps working without change:
  the new members are class (a), the baseline is regenerated with `SGL_CONTRACT_REGEN=1`, and the
  engine calls customer rule code only through `CommandHooks` and `ContentHooks`. The engine also
  calls members of the new class (a) types (`CommandContext`, `CommandReply`, `CommandOutcome`,
  `CustomFieldTable`), whose bodies the gate does not check. It does not trust what they return
  for engine policy: the output check of decision 2 covers the command types. From
  `CustomFieldTable.TryCreate` the engine uses only the errors, to refuse the boot, and it stores
  the table for SGL code to read (decision 4). Field validation is a customer rule, like
  `ContentHooks.Validate` (ADR-35).

### Decision 7 — Options considered

**How a customer adds a command.**

| Option | Verdict |
|---|---|
| (a) Engine change request per command (today, ADR 0002 section 1) | Rejected as the only path. It keeps Cuvara on every customer feature's critical path. It stays available for a command that needs engine state (open question 2) |
| **(b) Static hook bodies in SGL; the engine builds a table at boot** | **Chosen.** Same mechanism as ADR-35; no engine change; array lookup on the read loop; zero allocation; NativeAOT-safe |
| (c) Registration table filled at run time (customer init code adds delegates) | Rejected. A mutable static and an init hook, a delegate call per request, and nothing swapped at run time, which is the ADR-35 decision 2 argument |
| (d) Load a customer assembly at run time (plugin) | Rejected. Impossible under NativeAOT (ADR-11), banned by `sgl-scan`, and it would remove the build-time checks |
| (e) Embedded script runtime (Lua, WebAssembly) | Rejected for v1. A new runtime dependency, a second language for customers, its own NativeAOT and sandbox work. It would give a real sandbox, which (b) does not (ADR 0002 section 7); worth revisiting if customer code is ever untrusted on a shared kernel |
| (f) Customer messages as new `MsgType`s or `wire.proto` fields | Rejected. ADR-30 exists to avoid it; it needs Netcode releases and a protocol bump per feature |
| (g) Asynchronous handlers with store, economy or world access | Deferred (open question 2). It needs an engine API for each kind of state and a review of what a customer may grant |

**Where the per-opcode limit is.**

| Option | Verdict |
|---|---|
| Bucket arithmetic in SGL | Rejected: the customer could edit it away |
| **Limits declared by SGL hooks, enforced and clamped by the engine, 8 rate classes** | **Chosen:** bounded memory, bounded metrics, customer-tunable below the engine ceiling |
| One bucket per opcode, created on demand | Rejected: up to 1000 buckets per connection, and no fixed bound |

**How customer content is declared.**

| Option | Verdict |
|---|---|
| Schema declared in SGL code | Rejected. Every schema change becomes an SGL release with a client pin bump (ADR-19's problem), and the builder could not check the schema without compiling |
| **Schema file in content, values inline under `custom`, typed table in SGL** | **Chosen.** Content-only releases for schema changes, builder-checkable, the existing served-document path |
| A free-form `custom` bag with no schema | Rejected. Nothing is validated, which violates ADR-19 decision 2 (fail fast at boot) |
| New customer content types (new top-level files) | Out of scope for v1. Fields on the existing four types first |
| Builder runs a mirrored rule set | Rejected. Two implementations drift. The builder runs the engine's own loader validation |

### Consequences

- A customer adds a command with an SGL source edit and a client caller. The engine does not
  change. Open question 3 of ADR 0002 gets the answer "yes, within ADR-36's limits".
- A customer adds a content field with a content edit (`custom-fields.json` and `custom`
  values). SGL changes only when SGL code reads the field.
- Customer commands in v1 are **stateless toward the game**: they can compute from content, the
  caller's position and their own per-connection bytes, and answer and push to the caller. They
  cannot change world, inventory or economy state. That covers queries, UI flows and
  per-session counters, and leaves out anything that grants value.
- Customer code now runs on the command worker as well as the tick. A slow or throwing handler
  is contained to its connection's queue and answered `unavailable`. A data race through a
  mutable static is not contained in v1.
- Every limit on the command path is enforced by engine code. SGL only declares limits and
  produces output, and the engine checks that output before it sends anything. A changed
  `CommandReply` or `CommandOutcome` can make its own command fail with `unavailable`, but it
  cannot send a Cuvara push, an oversize payload or more pushes than the cap.
- The read loop is unchanged in cost for Cuvara opcodes. A customer opcode adds one range check,
  two array reads and one bucket.
- `GameplayOpcodes`' push range is now bounded (100-999), which frees 3000 and up for later
  decisions.
- The metric series grow by a fixed amount per pod, not per opcode.
- The custom fields are visible to every client that downloads content. In v1 client code can
  read only `item` fields through the SGL API. The fields of the other three targets are in the
  document, but Netcode does not parse them.
- An enum value keeps its meaning across schema changes, because SGL and client code read its
  name, never a position.

### Follow-ups

Sizes as in the key at the top of this file.

**X2 (ClickUp 86ez0fkn9)**:

- **M — `x2-sgl-hooks`:** decision 1 constants and predicates (append only), decision 2
  `CommandHooks` and its types with the default bodies above, `.meta` files, baseline,
  `classification.tsv` and generated contract section regenerated, `SglIdentity.cs`,
  engine contract `0.2` -> `0.3`, golden vectors for the range predicates, `EngineHooksTests`
  extended, SGL CHANGELOG. Stops at ready to tag.
- **M — `x2-server-dispatch`:** `CommandRouter.Customer.cs`, the boot table, the check order and
  limits of decision 3, per-connection buffers and rate-class buckets in `CommandSession`, the
  metrics and reason mapping, the allocation test, a test-only customer handler exercised over a
  live socket (happy path, unregistered, oversize, rate limited, a Cuvara opcode still served),
  `docs/API.md` pointer, `docs/METRICS.md`, CHANGELOG.
  It also owns the **engine output check** of decision 2 (outcome rules) as an engine function
  over the values read back from the reply, with one failure test per check: `ResponseLength`
  negative or above the cap, `PushCount` above the cap, `TryGetPush` false, a Cuvara push
  opcode (100), opcode 3000, a push payload above the cap, an invalid failure code, and a
  throwing reply member. Each must be answered `unavailable`, send no push and keep the previous
  `SessionState`. The shipped `CommandReply` cannot produce these values, so the tests feed them
  to the engine function directly. The live-socket test adds one rejected reply and asserts that
  no push reaches the wire.
- **M — `x2-netcode-typed-api`:** typed send, receive and push subscription for customer opcodes,
  the client-side range check with its own constants and a parity test, documentation page,
  CHANGELOG. Stops at ready to tag.

**X3 (ClickUp 86ez0fkna)**, after X2's SGL leg:

- **M — `x3-sgl-schema`:** the decision 4 model, `CustomFieldTable.TryCreate` with the `CF`
  codes and the loaded-target set, `CustomFieldTable` with name-based enum access and
  `HasEnumValue`, the `ContentDatabase` constructor overload, `ContentHooks.ValidateCustomFields`,
  the `custom_fields.json` golden vector with its `.meta` file, regenerated contract artifacts,
  the contract MINOR as decision 6 says, `CustomFieldSchemaTests`. These include the
  compatibility cases of decision 4, among them the removal of an enum name that no entry uses
  (`["fire", "frost"]` to `["frost"]`): the remaining name reads the same. Stops at ready to
  tag.
- **M — `x3-server-loader`:** load `custom-fields.json` and `custom` members, validate at boot
  through `TryCreate` and the hook, fill `ContentDatabase.CustomFields`, serve
  `customFields`, test fixture only (nothing in shipped `backend/content/`),
  `CustomFieldLoaderTests` including "no schema file = today's behaviour" and every case of
  `custom_fields.json` on all four targets.
- **M — `x3-netcode-reader`** (Cuvara/Netcode, after the X3 SGL tag): parse `customFields` and
  the `custom` member of item entries, call `TryCreate` with the `item` target loaded, use the
  new `ContentDatabase` constructor, refuse the document on a `CF` error, and replay the item
  and schema cases of `custom_fields.json` from the resolved SGL package. It also moves the
  stated SGL dependency, the documentation page and the CHANGELOG. Stops at ready to tag. Then
  one client pin bump of IndieRPGMMOAdventure moves the SGL and Netcode pins together
  (`rpg-factory:pin-bump`, decision 6).
- **M — `x3-builder-schema-check`** (hosting-platform): step 6 runs the engine's loader
  validation (depends on ADR 0002 follow-up 12); reject `custom-fields.json` below the
  introducing contract version; a fixture test against the engine SGL fixture.

**Outside X2 and X3:**

- **S** — hosting-platform: `sgl-scan` rule against mutable static fields in SGL (decision 2).
- **S** — hosting-platform: update ADR 0002 section 1 ("Opcodes" and "Content schema" rows) and
  open question 3 to point at this record.
- **S** — customer documentation and the SGL export template: a sample customer command and a
  sample `custom-fields.json`.
- **S** — correct ADR-30's consequence "rate-limits per opcode" to what the code does (per
  connection), or implement per-opcode limits for the Cuvara range. Not in this record's scope.
- **M** — measure the command channel limits (shared bucket and the proposals of decision 3)
  against real client behaviour, as `CommandSession.cs:7-11` already asks.

### ADR-36 open questions for the owner

1. **Ranges.** Accept customer requests 1000-1999, customer pushes 2000-2999, Cuvara pushes
   narrowed to 100-999, and 3000 and up reserved?
2. **Handler power.** Accept v1 customer commands as stateless toward the game (reply, pushes to
   the caller, per-connection bytes)? If state-changing customer commands are wanted, which
   first: economy changesets through the economy core (ADR-34), statuses, or items, and does a
   person review such a handler before release (ADR 0002 open question 10)?
3. **Limits.** Accept the proposed limits of decision 3 as starting placeholders: 4096-byte
   request, response and push payloads, 4 pushes per command, 256 bytes of session state, 8 rate
   classes, default class burst 5 and 120 per minute, ceilings equal to the shared bucket, and a
   5 ms duration warning?
4. **Tick-path field access.** Should combat and status hooks read custom fields? That needs new
   hooks or new parameters, and a decision about cost on the tick path.
5. **Field scope.** Is v1 without arrays, nested objects, server-only fields and new content
   types acceptable? Is it acceptable that every custom field is visible to clients? Is client
   access to `item` fields only acceptable for v1? Client access to ability, stat and status
   fields needs Netcode to read those content types first.
6. **Customer error codes.** Free within `^[a-z][a-z0-9_]{0,31}$`, or required to carry a prefix
   so that they can never equal a later Cuvara code?
7. **ADR 0002 open question 3.** This record answers it: a new opcode or content field is no
   longer an engine change request. Should ADR 0002 keep the engine change request as a second
   path for commands that need engine state (decision 7, option (a))?

---

## ADR-37 — Social, moderation and matchmaking on Nakama

**Status:** Accepted (approved-by: owner, blanket approval 2026-12-22, revision confirmed via
parent run lead).

Amends ADR-3 (the client gets a third connection, to Nakama's realtime socket, for chat,
notifications and the matchmaker only). Extends ADR-20 (the `events:kick` stream carries a
moderation kick in the existing `session_superseded` shape), ADR-26 (a matched group enters
an instance through the existing `party_id` field) and ADR-33 (every social record is scoped
by game). Plan: `s9-social-mod`. Every Nakama runtime API named below was read in
`github.com/heroiclabs/nakama-common@v1.47.0` (`runtime/runtime.go`, `rtapi/realtime.proto`,
`api/api.proto`), the version `backend/nakama/go.mod` and `go.sum` pin.

**Context.** The game has a party and nothing else social. Players cannot chat, add friends,
form guilds or queue for a match, and operators cannot mute, ban or kick anyone. The owner
wants all of these on Nakama, which already owns accounts, the wallet and the party, and
wants each of them to work on a stack that serves several games (ADR-33). Three constraints
shape the design. ADR-3 says the client talks to Nakama over HTTP only, so there is no
socket for chat or a matchmaker today. The gateway verifies tokens locally and never asks
Nakama whether a user may log in, so a ban in Nakama does not reach a gateway or a game
server. Nakama's native social objects (groups, friend edges, direct-message channels,
bans) are keyed by account, and one account is shared by every game on a stack.

**Current state.** What the code at `develop` @ `2daf9cc` does. Paths are relative to
`backend/`.

- **Nakama plugin.** `nakama/main.go` registers the `gateway_token` RPC, the authenticate and
  session-refresh before-hooks (`nakama/auth/hooks.go`), the economy RPCs of ADR-34 behind
  `econ.RequireServerCaller` (`nakama/econ/caller.go:23`), storage before-hooks that refuse
  client writes to system collections (`nakama/main.go:125`), the character roster RPCs and
  four party RPCs (`nakama/main.go:135-148`). It registers no `RegisterBeforeRt`, no
  `RegisterMatchmakerMatched`, no friend or group hook and no chat or moderation RPC.
- **Party.** A party is two storage records written in one `MultiUpdate`: the system-owned
  `scoped(game, "party")` record keyed by a random 128-bit hex id, and the per-user
  `scoped(game, "party_member")` index under key `current` (`nakama/social/party.go`,
  package doc). `MaxPartyMembers` is 4. Party mutations share one in-process limiter per user
  (`nakama/social/ratelimit.go`). The package doc gives two reasons for storage instead of
  Nakama's realtime Party API: the client has no Nakama socket (ADR-3), and the gateway must
  check membership server-to-server. Decision 1 removes the first reason. The second still
  holds, so the storage party stays authoritative.
- **Gateway and Nakama.** The gateway calls Nakama in one place: `party_get` over
  `runtime.http_key`, before it allocates a dungeon instance
  (`gateway/transfer/party.go:183`, endpoint built at `:200`). That client is built only when
  `NAKAMA_URL` and `NAKAMA_HTTP_KEY` are set (`gateway/cmd/gateway/main.go:464-482`). The
  `--nakama-url` help text says the gateway "never calls Nakama on the login path"
  (`gateway/cmd/gateway/main.go:58`). `handleAuth` (`gateway/server/server.go:913`) verifies
  the token against the `JWT_SECRET` keyring and creates the session with no Nakama call.
- **Kick path.** On a duplicate login the gateway publishes `session_superseded` on
  `events:kick` with `{game_id, user_id, server_id, jti, old_gateway, new_gateway}`
  (`gateway/server/kick.go:13-24`, published at `:30-75`), and `gateway_superseded` on
  `events:gateway_kick` to the gateway that owns the old socket. The C# `RedisKickConsumer`
  closes the gameplay connection whose join-token jti the event names, and an event that
  names no live connection is a no-op (`gameserver-dotnet/GameServer/Events/RedisKickConsumer.cs`,
  class doc). The gateway evicts its own socket with `MsgKick{reason}` then `MsgDisconnect`
  (`gateway/server/server.go:1151`). The only reason value today is `duplicate_login`
  (`gateway/server/server.go:1100`, `gateway/docs/API.md` kick table).
- **Party id on the wire.** `EnterWorldRequest{map_id=1, party_id=2, character_id=3}`
  (`shared/proto/wire.proto:234-244`). A non-empty `party_id` sends the request to
  `assignDungeon` (`gateway/server/server.go:1294-1296`), and `transfer.AssignDungeon`
  checks membership through the `PartyMembership` interface, then keys the instance index by
  that party id (`gateway/transfer/dungeon.go:97-171`). The gateway does not check the
  format of the id. `KickMessage{reason=1}` is a free string (`shared/proto/wire.proto:1111`).
- **Client side.** `Shared.GameLogic` has no chat code. A search for `ChatHooks` under
  `backend/` finds no hit. The local Netcode checkout (`v0.51.0`) has no `Runtime/Social` folder.

### Decision 1 — The client opens a Nakama realtime socket for chat, notifications and the matchmaker only

**This amends ADR-3.** The client may hold a third connection, Nakama's realtime socket,
next to its gateway TCP connection and its KCP/UDP gameplay connection. The socket carries
exactly three features: chat channels, in-app notifications and matchmaker tickets.
Gameplay stays on KCP/UDP to the game server (ADR-32). The gateway stays a redirector: it
proxies nothing, and no chat, notification or matchmaker traffic passes through it or
through a game server.

- **Nakama APIs.** The socket is Nakama's own `/ws` endpoint. Hooks use
  `initializer.RegisterBeforeRt(id, fn)` and `initializer.RegisterAfterRt(id, fn)`. A
  before-hook that returns `nil` turns a realtime message off. Server pushes use
  `nk.NotificationsSend` (and `nk.NotificationSend` for one user), always with
  `persistent = false` and a `game` field in the content (decision 4).
- **Realtime messages the plugin turns off** (before-hook returns `nil`): `MatchCreate`,
  `MatchJoin`, `MatchDataSend` (no gameplay on Nakama), and `PartyCreate`, `PartyJoin`,
  `PartyMatchmakerAdd`, `PartyMatchmakerRemove` (the storage party is the only party; the
  `party_id` of a Nakama realtime party, and of `MatchmakerEntry.GetPartyId()`, is a
  different id from the storage party id). A `ChannelJoin` of type `DIRECT_MESSAGE` is
  refused (decision 2), so the plugin never uses a Nakama direct-message channel. Every
  other realtime message that this ADR uses has its own hook below. `RegisterBeforeRt` takes a free string id, so the plugin checks
  at start that every id it registers is a known message name and fails loudly otherwise.
- **Transport security.** The socket uses Nakama's TLS when `NAKAMA_TLS_CERT` is set
  (ADR-24). The socket authenticates with the client's existing Nakama session token. The
  ADR-33 `game` session variable therefore travels with every realtime message, and hooks
  read it from `runtime.RUNTIME_CTX_VARS` through `gamectx.GameFromContext`.
- **Owning modules.** `backend/nakama` (hooks, the new `chat`, `moderation` and
  `matchmaking` packages next to `social`). Netcode `Runtime/Social` holds the
  transport-neutral client interfaces (chat, friends, guild, matchmaking, notifications).
  Netcode `Runtime/SocialNakama` implements them on the Nakama Unity SDK socket and compiles
  only behind the Nakama SDK scripting define, so a project without the SDK still compiles
  Netcode.

### Decision 2 — Channel model, and every send passes the server filter, a rate limit and a mute check

| Channel | Nakama object | Name or target | Join check (before-hook on `ChannelJoin`) |
|---|---|---|---|
| Zone | room channel (`ChannelJoin.type = ROOM`) | `zone.<game>.<map_id>` | `<game>` equals the session game; `<map_id>` is a map of that game's content |
| Party | room channel | `party.<game>.<party id>` | `<game>` equals the session game, and the caller is in that storage party (`social.GetParty` plus `Party.IsMember`, the same read `party_get` makes) |
| Guild | group channel (`type = GROUP`) | Nakama group id | the group's metadata `game` equals the session game (decision 4), and the caller is a member (`nk.UserGroupsList`) |
| Whisper | room channel, **not** a Nakama direct message | client sends `whisper.<target user id>`; the hook rewrites it to `w.<pair hash>` | the target exists (`nk.UsersGetId`), the target is not the caller, and neither user blocked the other in this game (decision 4) |

- **Join.** `RegisterBeforeRt("ChannelJoin", ...)` refuses any join of type
  `DIRECT_MESSAGE`, any room name that does not match the three room patterns above, any
  join from a muted or banned user (decision 3) and any check in the table that fails. The
  zone check does not prove that the player is on that map now, because Nakama cannot read
  the gateway's session. Listening to another zone of the same game is accepted: zone chat
  is public inside a game.
- **Whisper is a game-scoped room.** A Nakama direct-message channel is keyed by the user
  pair for the whole stack, so its persisted history would be shared by every game on the
  stack, and a modified client of one game could read another game's whispers. The plugin
  therefore never opens one. For a whisper join the before-hook:
  1. checks the table row, then computes the room name `w.<h>`, where `<h>` is the first 40
     hex digits of SHA-256 over `<game>|<lower user id>|<higher user id>`. The game is part
     of the hash, so two games never share a whisper room or its history;
  2. builds the room's channel id with `nk.ChannelIdBuild(ctx, "", "w.<h>", runtime.Room)`
     and writes, if absent, a system-owned `scoped(game, "whisper_room")` record (permissions
     0/0) keyed by that channel id, with the two user ids;
  3. returns the `ChannelJoin` envelope with `target` rewritten to `w.<h>`.

  A client that sends a raw `w.` name is refused, because only the hook builds one. The
  history check below reads the `whisper_room` record by the request's channel id and
  requires the caller to be one of its two users. Room names stay short (`w.` plus 40 hex
  digits; `party.<game>.<32 hex>` is at most 63 bytes), but Nakama's room-name length limit
  is server behaviour; the chat leg verifies it and hashes a zone name the same way if a
  long `map_id` exceeds it.
- **Whisper delivery.** The target is usually not joined to the room. For a send to a `w.`
  room, `RegisterAfterRt("ChannelMessageSend", ...)` calls `nk.NotificationSend` to the
  other user, non-persistent, with content `{game, kind: "whisper", from}` and no message
  text. The target's client joins `whisper.<from>` and reads the history through the
  checked history call.
- **Send.** `RegisterBeforeRt("ChannelMessageSend", ...)` runs on every client message,
  in this order:
  1. **Mute and ban check.** The caller's game record and account record (decision 3) are
     read through a per-process cache with a 10 s lifetime; a muted or banned caller is
     refused.
  2. **Rate limit.** A per-user token bucket from `shared/ratelimit` (default 1 message/s,
     burst 5), in Nakama process memory, with the same multi-instance caveat as the party
     limiter.
  3. **Shape and length.** The content must be a JSON object `{"text": "<string>"}`. A text
     longer than **200 UTF-16 code units** is refused, not truncated.
  4. **Authoritative filter.** Words on the Nakama word list are masked with the mask
     character **`*`**, one `*` per UTF-16 code unit of the match, so the masked text keeps
     its length. The word list is Go data in the plugin (`backend/nakama/chat`), per game,
     with an operator-replaceable copy in game-scoped storage.
  5. **Rewrite.** The hook returns the envelope with the filtered text and a server-set
     `game` field, so the stored and delivered message is the filtered one.
- **Contract values** (identical on the client and the server, see decision 6): length cap
  200 UTF-16 code units; mask character `*`; the authoritative word list lives in Nakama Go.
- **Edits, removals and history.** `RegisterBeforeRt("ChannelMessageUpdate", ...)` returns
  `nil` (no edits in v1). `ChannelMessageRemove` is allowed for the sender's own message.
  `RegisterBeforeListChannelMessages` applies the join check of the table to the REST history
  call, so a client cannot read a channel it could not join. It refuses a channel id that is
  not a zone, party, guild or recorded whisper room of the session game, which also refuses
  the history of any Nakama direct-message channel.
- **System messages.** Server-side messages (guild events, moderation notices in a channel)
  use `nk.ChannelIdBuild` and `nk.ChannelMessageSend`. The design expects that a server-side
  send does not pass the client before-hook. That is Nakama server behaviour, which
  nakama-common cannot show, so the chat leg verifies it on a running Nakama. If it does
  pass the hook, the hook lets a send with no client session through.
- **Moderator removal.** `nk.ChannelMessageRemove` deletes a reported message.
- **Owning module.** `backend/nakama` (`chat` package, hooks registered in `main.go`).

### Decision 3 — Moderation records in game-scoped storage, Nakama's native ban for account bans, and a gateway that asks Nakama

**Records and audit.**

There are two record scopes, because an account ban acts on every game on the stack and a
game record cannot express that.

- **Game scope.** One record per game and user: `scoped(game, "moderation")`, key
  `current`, owner the user, `PermissionRead 1` (the user may see their own status),
  `PermissionWrite 0`. It holds `mute_until`, `ban_until` (zero means none, a far-future
  value means permanent), a reason code and the actor.
- **Account scope.** One record per user in the stack-level collection
  `account_moderation`, key `current`, same owner and permissions. It holds `ban_until`, a
  reason code and the actor. The name is not passed through `gamectx.Scoped`, so it is one
  record for the whole stack, as the account itself is (ADR-33 D4 Option B: accounts shared
  across games). A non-default game's scoped names contain a `.` and cannot equal it, and no
  code passes `account_moderation` to `gamectx.Scoped` for the default game, which a test
  in the moderation leg asserts.
- **Audit and events.** Every change writes a create-only audit object and a create-only
  moderation event in the same scope as the record: `scoped(game, "moderation_audit")` and
  `scoped(game, "moderation_event")` for a game action, `account_moderation_audit` and
  `account_moderation_event` for an account action. An audit object holds actor, action,
  reason, before and after. An event is keyed by a time-ordered id with a sortable `seq`
  field and holds `{kind, user_id, scope}`, with `kind` one of `ban`, `kick`, `mute` or
  `lift`. The record, audit and event writes go in one `nk.MultiUpdate`, the same pattern as
  ADR-34's `admin_audit`. A kick writes no record, only the audit object and the event.
- Nakama has no built-in mute, no timed ban and no chat rate limit, so all three are plugin
  data and plugin checks.
- **Operator actions** are server-only RPCs behind `econ.RequireServerCaller`, called by the
  hub: `moderation_mute`, `moderation_ban`, `moderation_kick`, `moderation_lift`,
  `moderation_get` and `moderation_audit_list`. `moderation_ban` and `moderation_kick` take
  `scope` (`game` or `account`). `moderation_kick` ends the user's live sessions without a
  ban, so the user may log in again at once. Players report others with the client RPC
  `report_player`, rate-limited per user, which writes a report object and changes nothing
  else.
- The storage before-hooks of ADR-34 decision 9 (`RegisterBeforeWriteStorageObjects`,
  `RegisterBeforeDeleteStorageObjects`) also refuse client writes to all these collections.

**Game ban and account ban.**

- **A game ban is the default** and is only the record. Nakama does not block a login for
  it. The plugin enforces it wherever the user id is known: `gateway_token` refuses to mint
  for a banned user, the chat hooks of decision 2 refuse, the social RPCs refuse, and the
  gateway refuses at `MsgAuth` (below). The client reads its own record to show a ban
  screen.
- **An account ban** (`scope = account`) blocks the account in every game on the stack. The
  plugin writes the `account_moderation` record and calls `nk.UsersBanId(ctx, userIDs)`, so
  Nakama itself refuses authentication. Only the platform operator may issue it, because it
  acts across games (ADR-33).
- **Every check reads both scopes.** `gateway_token`, `moderation_check`, the chat hooks and
  the social RPCs refuse a user whose game record for the session game **or** whose account
  record is banned. The account record is read by user id alone, so a ban issued while the
  user played game X also refuses a token, a login or a chat send in game Y.
- **Lazy expiry lift.** A timed account ban is lifted with `nk.UsersUnbanId(ctx, userIDs)`
  by the first server-side read of the `account_moderation` record that finds `ban_until` in
  the past (`moderation_check`, `moderation_get`, `moderation_lift`), and that read writes
  the account audit object and a `lift` event. Because a banned account cannot
  authenticate, no client call can trigger the lift. The hub therefore also calls the
  server-only `moderation_lift_expired` RPC periodically. It finds due bans through a
  storage index on `ban_until` over `account_moderation`
  (`initializer.RegisterStorageIndex`, read with `nk.StorageIndexList`). A game ban needs no lift: every check compares
  `ban_until` with the current time.
- Two ban behaviours are Nakama server behaviour that nakama-common cannot show, and the
  moderation leg verifies both on a running Nakama before code depends on them: that
  `UsersBanId` also ends the account's live realtime sockets, and that `UsersUnbanId`
  clears the ban. If the first does not hold, the plugin also calls `nk.SessionDisconnect`
  for each live session.

**Enforcement on the gateway and the game server.**

1. **At `MsgAuth`.** After the token verification and before the session is created
   (`gateway/server/server.go:913`), the gateway calls the server-only RPC
   `moderation_check {user_id, game_id}` over `runtime.http_key`, on the same HTTP client
   as `party_get`. The RPC reads the game record for `game_id` and the account record. A
   banned user gets `AuthResponse{ok=false}` with a new error string and the connection
   closes. This check is needed because a gateway token lives
   `constants.SessionTTL` (1 hour), so a token minted before the ban still verifies. When
   `NAKAMA_URL` is unset, the check is skipped with a startup warning. When Nakama does not
   answer, the default is to let the login through and count it in a metric, because a
   Nakama outage must not lock every player out. `GATEWAY_MODERATION_FAIL=closed` refuses
   instead.
2. **Live sessions.** Each gateway polls the server-only RPC `moderation_events
   {scope, game_id, cursor}` (default every 5 s, `GATEWAY_MODERATION_POLL`), starting at the
   newest event when the gateway starts. It keeps one cursor per game in its scope
   (`games.IDs()`, ADR-33) for the game events, and one cursor for the account events. The
   RPC reads events after the cursor through a storage index on `seq`
   (`initializer.RegisterStorageIndex`, `nk.StorageIndexList`); plain `nk.StorageList` is
   used only if the moderation leg shows on a running Nakama that its order follows the
   key. The check at `MsgAuth` covers every login after a gap. The gateway acts on `ban`
   and `kick` events and ignores `mute` and `lift`.
   - **Target games.** A game event targets its own game. An account event targets every
     game in the gateway's scope: this is the fan-out, done by each gateway, so an account
     ban or kick reaches the user's sessions in every game.
   - **For each target game** the gateway:
     - finds its own socket for that user with the existing `findUserConn(game, user)` and
       evicts it through `sendKickAndClose` with `MsgKick{reason}` then `MsgDisconnect`.
       The reason is `account_banned` for a ban and `moderator_kick` for a kick;
     - reads the game-scoped session with `SessionManager.GetGameSession(ctx, game, user)`
       (`gateway/session/manager.go:196`), which reads the key `constants.SessionKey(game,
       user)` (`shared/constants/keys.go:32`): `session:{user_id}` for the default game,
       `session:{game}:{user_id}` for any other game. When that session has a `server_id`
       and a `join_token_jti`, the gateway publishes `session_superseded` on `events:kick`
       with the existing fields: `game_id` = the target game, `old_gateway` = the session's
       gateway, `new_gateway` = this gateway. **No field is added to
       `SessionSupersededEvent`.** The game server closes the gameplay connection whose jti
       the event names, as it does for a duplicate login.

   Every gateway polls and may publish the same kick. That is safe, because the game
   server ignores an event whose jti names no live connection. Bans and kicks are rare, so
   the extra events cost nothing that matters.
3. The worst-case delay from a ban or kick to the eviction is one poll interval plus one
   stream delivery.

- **Owning modules.** `backend/nakama` (`moderation` package, storage, RPCs, the hooks that
  enforce it). `backend/gateway` (the `MsgAuth` check, the event poller, the kick). The new
  reason strings `account_banned` and `moderator_kick` and the new auth error string are
  constants in
  `backend/shared`, documented in `gateway/docs/API.md`. They are new values of existing
  string fields.

### Decision 4 — Friends and guilds are scoped by game, and the client uses RPCs instead of Nakama's direct APIs

**Guilds** are Nakama groups.

- `guild_create` calls `nk.GroupCreate` with the metadata
  `{"game": <game>, "display_name": <name>}` and the group name
  `gamectx.Scoped(game, name)`. Nakama's group names are unique per stack, so a name taken
  in one game would otherwise block it in every other game.
- `guild_join`, `guild_leave`, `guild_kick`, `guild_promote`, `guild_list` and `guild_get`
  check the metadata `game` against the session game first. They then call
  `nk.GroupUserJoin`, `nk.GroupUserLeave`, `nk.GroupUsersKick`, `nk.GroupUsersPromote`,
  `nk.GroupsGetId`, `nk.GroupUsersList` or `nk.UserGroupsList`. `guild_list` calls
  `nk.GroupsList`, which has no metadata filter, and drops every group whose metadata
  `game` is not the session game.
- Client requests cannot set group metadata (`CreateGroupRequest` and `UpdateGroupRequest`
  have no metadata field), so only these server calls set the game.
- One guild per user per game is enforced with a create-only
  `scoped(game, "guild_member")` index, the same pattern as `party_member`.
- The guild chat channel is the group channel of decision 2.

**Friends** are game-scoped storage edges, not Nakama's friend graph.

- `scoped(game, "friend")` holds one record per direction, owner the user, key the other
  user's id, value `{state, since}`, with `state` one of `invite_sent`, `invite_received`,
  `friend` or `blocked`.
- Both directions change in one `nk.MultiUpdate` with version checks, as party records do.
- `friend_add`, `friend_accept`, `friend_remove`, `friend_block` and `friend_list` are the
  RPCs. Reads use `nk.StorageRead` and `nk.StorageList`.
- A friend request and an acceptance are pushed with `nk.NotificationsSend`. Online status
  for friends uses the realtime `StatusFollow` message on the socket.
  `RegisterBeforeRt("StatusFollow", ...)` keeps only the `user_ids` that are `friend` edges
  of the caller in the session game and clears `usernames`, so a client cannot follow a stranger or another game's
  friend.

**Notifications carry no game data at rest.** Nakama notifications are per account, not per
game, and a persistent one would be listed by `ListNotifications` in every game. Every
plugin notification (friend, guild, whisper, match, timeout) is therefore sent with
`persistent = false`. Its content is `{game, kind, ids}` and never message text. The
durable state lives in game-scoped storage (friend edges, guild index, match record,
whisper room) and the client reads it by RPC when it connects. The client drops a
notification whose `game` is not its own.

**Blocked client APIs.** Before-hooks return an error for every direct group and friend API.
Their before-hook registrations in nakama-common v1.47.0 are:

- groups: `RegisterBeforeCreateGroup`, `RegisterBeforeUpdateGroup`,
  `RegisterBeforeDeleteGroup`, `RegisterBeforeJoinGroup`, `RegisterBeforeLeaveGroup`,
  `RegisterBeforeAddGroupUsers`, `RegisterBeforeKickGroupUsers`,
  `RegisterBeforeBanGroupUsers`, `RegisterBeforePromoteGroupUsers`,
  `RegisterBeforeDemoteGroupUsers`, `RegisterBeforeListGroups`,
  `RegisterBeforeListGroupUsers` and `RegisterBeforeListUserGroups`;
- friends: `RegisterBeforeAddFriends`, `RegisterBeforeDeleteFriends`,
  `RegisterBeforeBlockFriends`, `RegisterBeforeListFriends`,
  `RegisterBeforeListFriendsOfFriends`, `RegisterBeforeImportFacebookFriends` and
  `RegisterBeforeImportSteamFriends`.

Server runtime calls do not pass these hooks. Native friend edges that Nakama creates during
a social login are not read by anything in this design.

- **Owning module.** `backend/nakama` (`social` package, next to the party code).

### Decision 5 — The matchmaker writes a match record, and the match id enters an instance through `party_id`

**Tickets.**

- `RegisterBeforeRt("MatchmakerAdd", ...)` accepts a ticket only from a player with no party
  or from the leader of a storage party. A party member who is not the leader is refused.
- The hook overwrites the client's properties with server values:
  - `string_properties`: `game` (the session game), `content` (the requested map or content
    id, checked against that game's content) and `party_id` (the storage party id, or
    empty);
  - `numeric_properties`: `party_size`, read from the party record. A client never supplies
    this value.
- The hook prefixes the query with `+properties.game:<game> +properties.content:<content>`,
  so tickets never match across games or content.
- A party whose `party_size` already reaches the content's player cap is refused: it enters
  the instance directly with its storage party id (ADR-26) and has no one to queue for.
- `RegisterAfterRt("MatchmakerAdd", ...)` reads the ticket id from the `MatchmakerTicket`
  reply and writes a ticket record to `scoped(game, "mm_ticket")`: ticket, user, party id,
  party version and `expires_at`.

**Player counts, not ticket counts.** `MatchmakerAdd.min_count` and `max_count` count
matched users, and a `MatchmakerAdd` ticket is one user, the leader. That ticket stands for
the whole party, so these fields cannot express the content's player bounds: a match of two tickets
may hold two players or eight. Nakama's party-aware ticket path (`PartyMatchmakerAdd`)
needs a Nakama realtime party, which decision 1 turns off, and the v1.47.0 `NakamaModule`
has no server call that adds a party ticket. The design therefore keeps the ticket counts
out of the way and matches on players itself:

- **Ticket bounds are translated.** The hook sets `min_count = 2` and `max_count` = the
  content's player cap. Every ticket has at least one player, so a valid match never has
  more tickets than the cap, and the ticket bounds never exclude a match that the player
  bounds allow. `count_multiple` is cleared.
- **The processor matches on players.** `initializer.RegisterMatchmakerProcessor(fn)`
  receives the complete ticket pool as `[]runtime.MatchmakerEntry` every matchmaker
  interval and returns the matches to make. It groups entries by the `game` and `content`
  properties. Inside a group it takes entries oldest first (`GetCreateTime()`) and packs
  them so that the summed `party_size` lies between the content's minimum and maximum
  player counts, with at least two tickets per match. A party is never split, because one
  party is one entry. Entries that do not fit stay in the pool for the next interval.
- The processor replaces Nakama's own candidate search. Whether Nakama still applies a
  ticket's query and count bounds to the processor's output, and whether it needs a
  configuration flag to call the processor, is server behaviour that the matchmaking leg
  verifies on a running Nakama. The packing re-checks the `game` and `content` properties
  itself, so it does not depend on the query.

- **Cancel.** The client cancels with `MatchmakerRemove`.
  `RegisterBeforeRt("MatchmakerRemove", ...)` checks that the ticket record belongs to the
  caller and deletes the record.
- **Server-side timeout.** The `NakamaModule` of v1.47.0 has no call that removes a ticket
  from the pool, so the timeout works through matching instead. The processor skips an
  entry whose ticket record is expired, missing, or whose party version is older than the
  current party record. A ticket that has timed out or whose party changed can therefore
  never match. The plugin pushes a `matchmaker_timeout` notification so the client removes
  the ticket. Whether Nakama drops a session's tickets when the session ends is server
  behaviour that the matchmaking leg verifies.

**Match record.**

- `initializer.RegisterMatchmakerMatched(fn)` receives the matched `[]runtime.MatchmakerEntry`.
  It reads each entry's `GetPresence()`, `GetTicket()` and `GetProperties()`. `GetPartyId()`
  is always empty, because Nakama parties are off.
- The hook writes one system-owned `scoped(game, "match")` record with permissions 0/0. The
  key is a random 128-bit hex match id. The value holds the content id, the members,
  `created_at` and an `expires_at` 120 s later, which is the window to enter. An entry is a
  leader's ticket, so the members are expanded from it: a solo entry adds its user, and an
  entry with a storage `party_id` adds every member of that party, read with
  `social.GetParty` at the party version the ticket record names. If that version is no
  longer current, the hook writes no record and notifies the members to queue again.
- The hook returns `""`, so it names no authoritative Nakama match. The match id reaches
  every member, not only the leaders, through `nk.NotificationsSend`, and the client ignores the id or token in
  the `MatchmakerMatched` message. What Nakama puts in that message for an empty return is
  server behaviour that nakama-common cannot show. The matchmaking leg verifies it on a
  running Nakama, and the design does not depend on it.

**Entering the instance.**

- The client sends the unchanged `EnterWorldRequest`, with `map_id` set to the content id
  and `party_id` set to **`m:<match id>`**.
- Storage party ids are hex and never contain `:`, so the prefix is unambiguous.
- The gateway's `PartyMembership` implementation dispatches on the prefix:
  - **`m:` ids** go to the server-only RPC `match_get {game_id, match_id}` over
    `runtime.http_key`. It refuses an unknown or expired match and answers membership from
    the match record.
  - **Other ids** go to `party_get`, as today.
- `transfer.AssignDungeon` is unchanged. Its instance index is keyed by the full
  `m:<match id>` string, so a match instance and a party instance cannot collide, and the
  election that lets one member allocate and the others wait works the same for a match.
- The gateway refuses a request whose `map_id` differs from the match record's content id.
- The `m:` prefix is a constant in `backend/shared`.

**No `wire.proto` change and no `protocol_version` change.** This ADR changes neither
`shared/proto/wire.proto` nor `WireProtocolVersion`. Every gateway-hop and gameplay-hop
message keeps its fields and their meaning. The justification for the matchmaker is:

1. **No peer parses the value.** `party_id` is already "the id of the group whose
   instance this is" (ADR-26 decision 1). Only the gateway interprets it. A match id is a
   new value of that string, not a new field and not a new meaning that a peer must parse.
   The client copies the value it received in the notification.
2. **A version number would protect no one.** `protocol_version` exists so that a peer
   which cannot read a schema is refused. Here every component reads every message it
   receives exactly as before.
3. **Old peers fail in a defined way.** An older gateway that gets an `m:` id sends it to
   `party_get`. It gets `ErrPartyUnknown` and refuses the entry cleanly. An older client
   never queues, so it never sends an `m:` id.
4. **A new field would cost a release on every repository.** A `match_id` field would need a
   protocol bump, a Netcode `Wire.cs` resync, a client pin bump and an ordered rollout, and
   it would add nothing that the prefix does not do (ADR-30: gameplay grows through content
   and opcodes, not through the realtime schema).

- **Owning modules.** `backend/nakama` (`matchmaking` package: the hooks, the processor,
  the match record, `match_get`). `backend/gateway` (`transfer`: the prefix dispatch in
  `PartyMembership` and the `map_id` check). `backend/shared` (the `m:` prefix constant).
  Netcode `Runtime/Social` and `Runtime/SocialNakama` (ticket add and cancel, the match
  notification, handing `m:<id>` to the existing enter-world call).

### Decision 6 — The SGL chat filter is advisory; the Nakama filter is authoritative

- A new `ChatHooks` class in `Shared.GameLogic` (the client-side `ChatFilter` of task
  `chat-sgl`) checks and masks text on the client before a send. It is user experience only:
  - it refuses an over-length message before the round trip;
  - it shows the player a masked preview;
  - it lets a game add its own client-side words.
- The Nakama hook of decision 2 runs on every send whatever the client did, so a modified
  client gains nothing by skipping the client-side filter.
- **Contract values**, identical in the SGL filter and the Nakama hook:
  - length cap: 200 UTF-16 code units;
  - mask character: `*`.
- **Word lists differ on purpose.** The SGL default word list is **empty**, and the client
  supplies its own list. The authoritative word list lives in Nakama Go. A word that only the
  server knows is still masked, because the server rewrites the message.
- `ChatHooks` is a pure static class with no allocation on a hot path and no Unity
  reference (ADR-10). It is not an engine hook: the game server never calls it, so it is not
  class (a) of ADR-35 and does not change the engine contract version.
- Adding it is a new public API in `Shared.GameLogic`, which needs a MINOR `sgl-v` tag. Take
  the next free version from `origin/develop` when the tag is cut.
- **Owning modules.** `Shared.GameLogic` (the filter). Netcode `Runtime/Social` (calls it
  before a send). `backend/nakama` (the authoritative filter).

**Consequences.**

- **Three connections per client.** The client holds a gateway TCP connection, a KCP/UDP
  gameplay connection and a Nakama realtime socket. Nakama's socket count now scales with
  online players, not with login rate, and it must be sized and monitored as such.
- **Nakama is on more paths.** The gateway calls Nakama at every `MsgAuth` when `NAKAMA_URL`
  is set. This adds one internal RPC to the login latency. The `--nakama-url` help text and
  the gateway's `CLAUDE.md` ("NONE at runtime", "zero network calls to Nakama") become false
  and are corrected in the gateway leg. Under the default fail-open setting, an outage of
  Nakama lets banned players log in until it recovers.
- **Kick reasons.** On the gameplay hop a banned or kicked player is closed with the game
  server's existing reason `duplicate_login`, because the event shape is unchanged. The
  true reason arrives on the gateway hop (`account_banned` or `moderator_kick`) and from
  Nakama. A client shows the reason from the gateway hop.
- **An account action costs every gateway one extra poll.** Each gateway polls the account
  events next to its per-game events and fans an account ban or kick out to every game in
  its scope. A gateway scoped to a subset of the stack's games kicks only in that subset;
  the gateways that serve the other games do the same for theirs.
- **Whisper history is per game.** A whisper is a room whose name hashes the game and the
  user pair, and the history call is checked against the `whisper_room` record, so a
  client of one game cannot read another game's whispers. Nakama's direct-message
  channels are never used. The cost is one storage record per whispering pair and per
  game, and a notification per whisper so the target joins the room.
- **Notifications and status are per account.** A live notification reaches every socket of
  the account, including one opened by another game. It carries only `game`, `kind` and
  ids, and no text, so another game's client learns at most that something happened.
  Online status from `StatusFollow` is per account: a friend shows online while playing any
  game on the stack.
- **In-process limits.** The chat rate limit and the mute cache live in Nakama process
  memory. With N Nakama instances, a user gets N times the rate, and a new mute takes
  effect within 10 s. This is the same accepted caveat as the party limiter.
- **The party package doc goes stale.** Its first reason for storage parties ("there is no
  Nakama socket") stops being true. The second reason (the gateway checks membership
  server-to-server) keeps the storage party authoritative, and the doc is updated.
- **A queued party is fixed.** A party that changes while queued is never matched, because
  the processor skips the stale ticket. The player must queue again.
- **The plugin owns matching.** With a processor registered, Nakama's own candidate search
  no longer forms matches. Fairness, wait-time and packing quality are plugin code, and
  the matchmaking leg tests them with a synthetic pool.
- **Wire.** No wire, protocol-version or Redis registry change. `events:kick` keeps its
  payload, and `MsgKick` and `AuthResponse` get new values of existing string fields.

**Alternatives rejected.**

- **Chat transport (decision 1).**
  - *HTTP RPC plus polling for chat, notifications and the matchmaker*: chat latency equals
    the poll interval. Every idle client costs a meta-Postgres read per poll. Nakama's
    matchmaker and presence exist only on the socket, so they would be rebuilt by hand.
  - *Chat through the gateway*: the gateway becomes a proxy for a second traffic class,
    against ADR-3, and it scales with chat volume.
  - *Chat over KCP through the game server*: social traffic would share the tick thread.
    Guild and whisper chat cross servers and need a relay that Nakama already is.
- **Kick path (decision 3).**
  - *A Redis client in the Nakama plugin that publishes to `events:kick` directly*: it gives
    the plugin Redis credentials and knowledge of the ADR-4 key layout. It also makes Nakama
    a second writer of a stream that the gateway owns (ADR-1, one writer per datum), and a
    deployment where Nakama cannot reach Redis loses the kick.
  - *Only Nakama's native ban*: it reaches neither the gateway nor the game server, and an
    already minted gateway token stays valid for up to an hour.
  - *A shorter gateway token lifetime instead of the check at `MsgAuth`*: it moves token
    refresh traffic onto every client to shorten a window that one RPC per login closes.
  - *Native ban for every ban*: a Nakama ban is per account, so a ban in one game would lock
    the player out of every game on the stack (ADR-33).
  - *Account bans recorded only in each game's collection*: the ban would have to be copied
    into every game's record and event stream, a game added later would miss it, and a
    check in a game without the copy would let the player in. One stack-level record, read
    by every check, cannot miss a game.
  - *Kick only through a ban and an immediate lift*: it leaves a false ban in the audit
    trail and a window in which a login is refused. A `kick` event is one write.
- **Whisper (decision 2).**
  - *Nakama direct messages with a server-set `game` field and client-side filtering*: the
    persisted history of a direct-message channel is shared by every game on the stack,
    and a modified client reads it unfiltered.
- **Scoping (decision 4).**
  - *Nakama's friend graph with a list of games in the edge metadata*: `FriendsAdd` takes
    metadata and `FriendMetadataUpdate` exists in v1.47.0, but there is one edge per user
    pair for the whole stack, a block is stack-wide, and a metadata update has no version
    check, so two games updating one edge race.
  - *Direct client group APIs with after-hooks that filter by game*: an after-hook runs after
    the reply is built and cannot remove another game's groups from it. A before-hook can
    only refuse.
- **Matchmaking (decision 5).**
  - *A new `match_id` field in `EnterWorldRequest`*: a protocol bump and a release on every
    repository for no gain (decision 5).
  - *A Nakama authoritative match or relayed match for the instance*: it puts gameplay
    on Nakama, against ADR-32 and the game server's ownership of gameplay.
  - *A custom matchmaker in the gateway or Redis*: it duplicates Nakama's matchmaker, its
    query language and its session cleanup.
  - *`RegisterMatchmakerOverride` with ticket-count bounds clamped to the content's player
    bounds*: Nakama forms candidates by ticket count, so a candidate of two tickets may hold
    eight players or two. The override can only drop a candidate, not re-pack it, so a
    valid group of parties may never be offered. The processor sees the whole pool and
    packs by players.
  - *Nakama realtime parties with `PartyMatchmakerAdd`*: Nakama would count party members,
    but it needs a second party object, kept in sync with the storage party that the
    gateway checks (decision 1 turns realtime parties off), and the v1.47.0 `NakamaModule`
    has no server call that adds a party ticket.
  - *One ticket per party member with a shared `party_id` property*: Nakama could place the
    members of one party in different matches.
- **Filter (decision 6).**
  - *Filter only on the client*: a modified client sends anything.
  - *The same word list shipped in SGL*: every word-list change would become a package tag
    and a client release. The server list changes with a storage write.

**Follow-ups.**

- **M**: Nakama chat leg (`chat-nakama`): `ChannelJoin`, `ChannelMessageSend`,
  `ChannelMessageUpdate` and `ListChannelMessages` hooks, the whisper room with its
  `whisper_room` record and after-send notification, the refusal of `DIRECT_MESSAGE`
  joins, the word list and masking with the contract values, the rate limit, and the
  realtime messages that are turned off.
- **M**: Nakama moderation leg: game and account records, audit, events, operator RPCs
  including `moderation_kick`, `report_player`, `moderation_check` reading both scopes,
  `moderation_events` for both scopes, `moderation_lift_expired` with its storage index,
  the `gateway_token` refusal, and a real-Nakama test that `UsersBanId` ends live
  sockets.
- **M**: Gateway leg: the `MsgAuth` check with `GATEWAY_MODERATION_FAIL`, the event poller
  with `GATEWAY_MODERATION_POLL` (a cursor per game and one for account events, the
  account fan-out over `games.IDs()`), the game-scoped session read through
  `GetGameSession`, the kick through `sendKickAndClose` and `events:kick`, the
  `m:` dispatch in `PartyMembership` with the `map_id` check, metrics, and corrected
  `--nakama-url` help text, `CLAUDE.md`, `docs/API.md` and `DESIGN.md`.
- **M**: Nakama social leg: guild and friend RPCs, the blocking before-hooks, the
  `guild_member` index, non-persistent notifications, the `StatusFollow` hook.
- **M**: Nakama matchmaking leg: `MatchmakerAdd` and `MatchmakerRemove` hooks, the ticket
  record, the processor with player-count packing, the matched hook with party expansion,
  `match_get`, the timeout notification.
- **S**: `backend/shared` constants: `account_banned`, `moderator_kick`, the auth error
  string and the `m:` prefix.
- **M**: SGL leg (`chat-sgl`): `ChatHooks` with the contract values and an empty default
  word list, golden vectors, and the next free `sgl-v` MINOR tag.
- **M**: Netcode leg: `Runtime/Social` interfaces and `Runtime/SocialNakama` on the Nakama
  SDK socket behind its define, then the client pin bump and the chat, friends, guild and
  queue screens in IndieRPGMMOAdventure.
- **S**: Update the `nakama/social/party.go` package doc (decision 1).
- **S**: Verify on a running Nakama 3.x, before code depends on it, each behaviour that
  nakama-common v1.47.0 cannot show (`docs/plans/s9-social-mod/adr-social-api-evidence.md`
  section 9): the `RegisterMatchmakerMatched` return semantics, whether a server-side
  `ChannelMessageSend` bypasses the before-hook, `UsersBanId` session disconnect and
  `UsersUnbanId` lift, whether an `http_key` RPC has a user id in `ctx`, `StorageList`
  ordering, the `RegisterBeforeRt` id strings, whether a `ChannelJoin` before-hook may
  rewrite `target`, the room-name length limit, and how Nakama calls the matchmaker
  processor (configuration, and whether ticket bounds still apply). Each leg records its result in its
  module docs; a result that contradicts this ADR goes back to the owner.
- **M**: Live channel presence. Joins are checked only at entry, so a user who leaves a
  party, is blocked by a whisper peer, or is muted or game-banned keeps presence in a channel
  already joined. The chat leg removes that presence (for example with
  `nk.StreamUserLeave` on the channel stream) when the membership, block or moderation record
  changes, or documents why the send-time checks are enough.

**Approval gate.** Owner approval of this ADR is a human gate for plan `s9-social-mod`.
**The gate is satisfied:** the owner approved ADR-37 on 2026-12-22, relayed by the parent run
lead. Implementation PRs of plan `s9-social-mod` may merge after their own review. Any change
to a decision above, a contract value in decisions 2 and 6, or the no-wire-change rule of
decision 5 needs a new owner approval.

The owner also confirmed the review round 1 revision of decisions 2, 3, 4 and 5 (game-scoped
whisper rooms, the stack-level account ban record and fan-out, the operator kick,
non-persistent notifications, and `RegisterMatchmakerProcessor`), relayed by the parent run
lead on 2026-12-22.
