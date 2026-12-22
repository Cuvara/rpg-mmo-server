# Shared Module — Design Decisions

Dated, append-only log of decisions that other modules inherit.

## 2026-12-16 - Fenced allocation leases and expiring capacity reservations

`storage.AllocationCoordinator` adds coordination without changing sessions, the
server registry hash fields, or wire messages. Redis implements it using `redis.NewScript`;
the memory implementation serializes the same operations under a mutex and
exposes `SetClock` for deterministic expiry tests. The gateway can leave its
coordinator nil for the existing single-process memory path. The gateway's
`docs/DESIGN.md`, Decision 3d, records the allocation-side contract.

`constants.AllocationKeyPrefix` is `alloc:`. The key layout is
`alloc:lock:{name}` (token string, lease TTL), `alloc:fence` (one permanent bounded
int64 counter), `alloc:slots:{game}:{server_id}` (ZSET of users scored by expiry in
Unix milliseconds, reservation TTL or longer), and
`alloc:player:{game}:{user_id}` (server ID, reservation TTL). Empty games normalize
using `constants.GameOrDefault`. All allocation keys except the one counter
expire, keeping abandoned per-request state bounded under ADR-4's `noeviction`
policy. Durations must be positive and round up to milliseconds; negative
reported player counts are rejected.

Acquire performs `INCR` and `SET NX PX` atomically so successful leases receive
globally increasing positive tokens, even under racing replicas. The script
reads the counter back as a string to preserve int64 precision beyond Lua's
exact-number range, and counter exhaustion fails rather than wrapping. Extend
and release compare the stored token in Lua before `PEXPIRE` or `DEL`. A crash
leaves a lease only until its TTL, and an expired holder cannot change a new
holder's lock or reserve capacity with its old token.

One reservation script first checks fencing, then obtains Redis `TIME`, prunes
expired members (`score <= now`), and refreshes the player's live reservation
when one exists. The existing server wins even when a retry requested a
different server. A new reservation requires
`max(PlayerCount, servers:id:{id}.player_count) + pending < Capacity`, where
`pending` counts live reservations absent from `servers:admitted:{game}:{id}`.
An already-admitted requester keeps its committed slot without another capacity
check. The check, membership, index, and TTL writes
are atomic. Refresh and creation never shorten another user's ZSET lifetime.
Lookup atomically prunes and validates both the player index and membership
without extending expiry. Release removes membership and deletes the player
index only if it still names the server being released.

The game server owns the registry set `servers:admitted:{game}:{server_id}` and
atomically replaces it with `player_count` from one connection snapshot. It uses
the registry TTL and refreshes on every heartbeat; an empty snapshot or an
ownership-checked deregistration deletes it. Redis (re)registration combines the
canonical register and publish scripts in one call, so no new count can coexist
with an old set. The publish script is embedded from
`storage/redisstore/testdata/publish_admissions.lua` and pinned against the C#
constant by drift tests. The gateway reads this set and never publishes it;
`alloc:` remains gateway-only. Each admitted user consumes one committed slot,
while an unpublished or departed user with a live reservation consumes a pending
slot. An absent set preserves the conservative legacy over-count; the memory
coordinator retains that rule because it has no admission publisher. Reservation
TTL releases abandoned joins, and retrying a live allocation spends no second
slot. Guarantees depend on Redis retaining acknowledged coordination state: a
wipe or asynchronous failover with lost writes is outside this contract.

The scripts span multiple keys and dynamically resolve an existing reservation's
server, matching the registry's standalone/Sentinel requirement; Redis Cluster
is unsupported. The shared table-driven suite exercises both implementations,
including concurrent near-full placement, lease expiry, stale-token fencing,
idempotency, and reservation expiry/release. Miniredis supports `TIME` in Lua;
tests call both `FastForward` (key TTLs) and `SetTime` (the Redis clock), without
passing caller time into production scripts.

## 2026-08-04 — JWT header validation

**Decision**: `jwt.Verify` decodes the header segment and requires `alg == "HS256"` and
`typ == "JWT"` before checking the signature.

**Why**: the previous implementation only recomputed the HMAC over `header.payload`, so
the header was authenticated but never *interpreted*. That is safe only as long as this
package stays the sole verifier. Making the constraint explicit closes the classic
algorithm-confusion family (`alg: none`, `alg: RS256` with the public key as HMAC secret)
at the point where a future change — a second verifier, a library swap, a key-id lookup —
would otherwise reintroduce it. The check is ~1µs and the public API is unchanged.

**Rejected**: pulling in `golang-jwt/jwt`. The shared module is the dependency root; a
60-line HS256 implementation with an explicit allow-list of one algorithm has a smaller
attack surface than a general-purpose library, and every service already links it.

## 2026-08-04 — Redis client: `github.com/redis/go-redis/v9`

**Decision**: `go-redis/v9` for all Redis access; `github.com/alicebob/miniredis/v2` for tests.

**Why**: go-redis is the maintained upstream (the former `go-redis/redis`), covers
Streams/consumer groups/Lua/Cluster, and its `redis.UniversalClient` interface lets every
store accept a shared pool. miniredis is a pure-Go in-process Redis: no server, no Docker,
no `-race`-unfriendly cgo, and — critically — `FastForward(d)` makes TTL expiry a
*deterministic* assertion instead of a `time.Sleep` flake. `rueidis` was faster in
benchmarks but has a smaller ecosystem and no equivalent test double.

**Rejected**: hand-rolled RESP client (Streams + consumer groups is real protocol work),
`redigo` (no first-class Streams API, no context plumbing).

## 2026-08-04 — Redis code lives in `storage/redisstore`, not `storage`

**Decision**: the Redis implementations sit in the subpackage
`shared/storage/redisstore`; `shared/storage` keeps the interfaces, data types and
in-memory implementations and stays dependency-free.

**Why**: `shared/storage` is imported by every module. Had go-redis been imported there,
gateway/gameserver/integration_test would all have failed to build until each ran
`go mod tidy` — CI red for modules that changed nothing and still run in-memory. With the
split, a module pays for the dependency exactly when it opts in by importing
`redisstore`. It also keeps a hard architectural line: the interface package can never
grow a transport dependency.

## 2026-08-04 — Server registry: hash + TTL, set as index

**Decision**:

```
servers:id:{server_id}   HASH  fields: server_id, map_id, addr, capacity, player_count
                               EXPIRE = constants.ServerHeartbeatTTL (15s)
servers:map:{map_id}     SET   server ids on that map, no TTL
```

The hash is the source of truth; the set is a lookup index pruned lazily (`SREM` for ids
whose hash is gone) during `FindByMapID`.

**Why**: liveness has to be *passive*. Pods die by OOM, node drain, or a severed network
— none of which run a `Deregister`. Redis key expiry is the only mechanism that reaps
those without a sweeper process, so the server record itself carries the TTL and
`Heartbeat` is just `EXPIRE`. `constants.ServerHeartbeatTTL` was declared but unread
until now; this wires it. Game servers must heartbeat at roughly TTL/3 (~5s) and
re-`Register` if `Heartbeat` returns `storage.ErrNotFound`.

A TTL cannot be attached to individual set members, hence the split: index membership is
cheap and harmless when stale, and every read path re-validates against the hash — a
disappeared hash simply drops out of the result. `UpdatePlayerCount` runs as a Lua script
(`EXISTS` then `HSET`) so a late writer cannot recreate an expired server as an immortal,
TTL-less key.

**Rejected**: one hash per map with all servers inside (no per-server expiry, and
concurrent field writes fight); sorted set scored by heartbeat timestamp (needs a sweeper
and a wall-clock the tests cannot fast-forward).

**In-memory parity**: `MemoryServerRegistry` grew the same semantics, but expiry is
opt-in — `NewMemoryServerRegistry()` never expires (existing tests and single-node dev
runs rely on that), `NewMemoryServerRegistryWithTTL(ttl)` mirrors Redis.

## 2026-08-04 — Events: Redis Streams with consumer groups, ACK after handler

**Decision**: `EventStream` over Redis Streams — `XADD` to publish,
`XGroupCreateMkStream` + `XREADGROUP` to consume, `XACK` **after** the handler returns.
Key prefix `constants.EventStreamPrefix` (`events:`).

**Why**: cross-server events carry money and progress (`rare_drop`, `boss_killed`,
`season_ended`). Pub/Sub is fire-and-forget: a subscriber that is restarting during the
publish loses the message with no trace. Streams persist the entry, a consumer group
splits the load across gateway/gameserver replicas, and an entry that was delivered but
never ACKed stays in the Pending Entries List where `XPENDING`/`XCLAIM` can recover it
after a crash.

ACK-after-handler gives **at-least-once** delivery: a consumer that dies mid-handler
leaves the entry pending and it will be redelivered. Consumers must therefore be
idempotent (the same `idempotency_key` discipline the economy already uses). At-most-once
(ACK first) was rejected — silently losing a loot grant is worse than granting it twice
behind an idempotency guard.

**Scope kept minimal**: no `XAUTOCLAIM` reaper, no dead-letter stream, no `MAXLEN`
trimming yet. Those are operational policy and belong with the deploy module once real
retention numbers exist; the interface does not change when they land.
*(Since superseded: `MAXLEN` trimming landed with #202, and the `XAUTOCLAIM`
reclaim + delivery-cap dead-letter policy with #234 — see the 2026-08-27 entry
below. The interface indeed did not change.)*

**Blocking model**: `XREADGROUP` blocks for `SetBlockTimeout` (default 500ms) per call
rather than indefinitely, so `Close()` — which cancels the consumer context and waits for
in-flight handlers — returns promptly instead of hanging on a blocked socket.

## 2026-08-04 — PostgreSQL player persistence (`storage/pgstore`)

**Decision.** `PostgresPlayerStore` (pgx v5 / `pgxpool`) implements
`storage.PlayerStore` against a `player_states` table in the **game state**
PostgreSQL instance — separate from the Nakama meta DB, as in the target
architecture. It lives in its own package (`storage/pgstore`) so modules that
still run in-memory never pull `pgx` into their `go.sum`, mirroring the
`redisstore` split.

**Upsert, not read-modify-write.** `SavePlayer` is a single
`INSERT ... ON CONFLICT (user_id) DO UPDATE`. The gameserver's batch saver
writes the full authoritative state every 30-60s and has no interest in what was
there before; a check-then-write would double the round trips and open a race
between two servers holding the same player during a map transfer. Last write
wins, which is correct because the world is server-authoritative and only one
server owns a player at a time.

**Migrations: embedded and idempotent, no version table.** The whole schema is a
single `schema.sql` embedded with `go:embed` and applied by `Migrate(ctx)` on
every boot; every statement is `IF NOT EXISTS`. There is no migration-version
table yet — with one table and additive changes, a golang-migrate style ledger
buys ordering guarantees the schema does not need. The trade-off is that
destructive changes (column drops/renames) cannot be expressed and will force a
real migration tool later; that is the intended trigger to adopt one.

**Duplicated SQL file, guarded by a test.** `backend/deploy/db/init-gamestate.sql`
is a byte-identical copy of `schema.sql`, mounted into the compose container's
`/docker-entrypoint-initdb.d/` so a fresh volume is usable before any gameserver
connects. `go:embed` cannot reach outside its package directory, so the copy is
unavoidable; `TestSchemaMatchesDeployInitScript` fails the build if the two
drift.

**Tests run against a real PostgreSQL.** Unlike Redis (miniredis) there is no
credible in-process fake for `ON CONFLICT`, `real` column rounding or
`timestamptz`. The tests start `postgres:16.4-alpine` through the docker CLI on a
random host port and skip cleanly when no working docker CLI is present, so a
docker-less dev box still gets a green `go test ./...`.

**`ErrNotFound` mapping.** `pgx.ErrNoRows` is translated to a wrapped
`storage.ErrNotFound` so callers stay backend-agnostic — the same
`errors.Is(err, storage.ErrNotFound)` check works against memory, Redis and
PostgreSQL.



## 2026-08-04 — KCP/UDP transport for the realtime path (`shared/transport`)

> **Superseded in part 2026-10-08 (ADR-32).** KCP is no longer opt-in: it is the
> **only** gameplay transport, and TCP survives solely as the gateway hop (auth +
> redirect, optionally TLS). `transport.Gameplay`, `ValidateGameplay` and
> `DialGameplay` were added; `Normalize("")` no longer returns `tcp` and
> `Validate("")` is an error, so "empty means `tcp`" below no longer holds anywhere.
> `config.GatewayTransport` / `GameServerTransport` were removed. The KCP profile
> and rationale below are unchanged.

**Decision.** Add `shared/transport`, a `Listen(kind, addr)` / `Dial(kind, addr,
timeout)` abstraction over `tcp` and `kcp` (`github.com/xtaci/kcp-go/v5`), and
route gateway + game server listeners through it. TCP stays the default; KCP is
opt-in per service via a flag/env var. This closes the "Transport: TCP → KCP"
extension seam without touching a line of business logic.

**Why it is a zero-cost seam.** `messages.Encode/Decode` is a 4-byte length
prefix over `io.Reader`/`io.Writer`, and a tuned KCP session is a reliable,
ordered byte stream that satisfies `net.Conn`. Handlers, the tick loop, the
snapshot writer and the join-token handshake are byte-identical on both kinds —
only the two `net.Listen("tcp", …)` call sites changed.

**Why KCP at all.** TCP's recovery is tuned for throughput: a lost segment
stalls the stream for an RTO that grows on retry, which on a mobile link means a
multi-hundred-millisecond freeze of an authoritative 10-15Hz simulation. KCP's
ARQ retransmits after 2 duplicate ACKs at a fixed 10ms cadence, so the same loss
costs roughly one RTT. The trade is bandwidth (KCP is deliberately less polite);
that is acceptable for a small, near-constant realtime bitrate.

**Parameters and rationale** (constants in `shared/transport`, quoted with the
kcp-go names):

| Setting | Value | Why |
|---------|-------|-----|
| `SetNoDelay(1, 10, 2, 1)` | turbo | nodelay ARQ on; 10ms update tick matches a 10-15Hz server tick (a slower interval would add up to a full tick of jitter); fast retransmit after 2 dup ACKs; **congestion control off** — the realtime path carries a small near-constant bitrate, so a congestion window only ever delays state the client already needs |
| `SetWindowSize(128, 128)` | ~170 KB in flight | never the limiting factor on a bad mobile link, still bounds per-session memory (~350 KB both directions) at a few thousand CCU per pod |
| `SetMtu(1350)` | kcp-go default | under the common 1400-1500B path MTU (PPPoE/VPN/carrier), so KCP segments are never IP-fragmented |
| FEC `0/0` | disabled | FEC trades bandwidth for latency but needs per-game measurement; enabling it blind costs bandwidth for nothing. Revisit with client telemetry |
| encryption | opt-in PSK | `TRANSPORT_KEY` → `kcp.NewAESBlockCrypt` (AES-256). Empty = plaintext (dev default) and a KCP listener logs a WARN. See the 2026-08-06 entry below |
| `SetStreamMode(true)` | byte stream | what the length-prefixed codec expects; in message mode a write larger than the MTU would not reassemble the way `Decode` assumes |
| `SetWriteDelay(false)` | flush now | one less update interval of added latency per frame |
| socket buffers | 4 MiB | one UDP socket multiplexes every session on a listener, so it needs far more room than a per-connection TCP socket |

**Per-hop negotiation, not global.** The client's two hops (gateway, game
server) are independent. `storage.ServerInfo` gains `Transport`, set by the game
server at registration; the gateway copies it into the new
`EnterWorldResponse.Transport` field so the client knows what to dial for hop 2.
Both fields are `omitempty` and empty means `tcp`, so registry entries and
clients that predate the field keep working unchanged — verified by
`TestEnterWorld_LegacyRegistryEntryIsTCP`.

**Known UDP semantics the callers inherit.** There is no connection handshake:
dialing a dead KCP port succeeds and only fails on the first read, and a client
that drops its socket is invisible to the server until the reconnect hold
expires. Both are documented on the package API; clients send `MsgDisconnect`
before closing, and the existing hold window covers the rest.


---

## 2026-08-06 — Realtime-path security primitives

Three additions, all in `shared` because both the gateway and the Nakama plugin
need them and `shared` is the dependency root. Architectural rationale and the
threat model are in `backend/docs/ARCHITECTURE-DECISIONS.md`, ADR-8; this entry
covers the implementation choices.

### `transport` — KCP encryption via a pre-shared key

`Listen`/`Dial` gained a variadic `...Option` tail (so every existing call site
compiles untouched) and `WithKey` installs kcp-go's AES-256 `BlockCrypt`.

**Why HKDF and not PBKDF2/scrypt for passphrases.** The 64-hex-char form is the
recommended input and is used verbatim — no derivation at all. The passphrase
path exists only so a dev can type something memorable, and it is stretched
with `crypto/hkdf` (stdlib as of Go 1.24, so no new dependency) under a
domain-separated info string. HKDF is deliberately *fast*: it is a key
derivation function, not a password hash. That is the right call here because
the key is read once at start-up from an environment variable, never from user
input, and slowing it down would protect nothing — an attacker brute-forcing a
weak passphrase does so offline against captured traffic, where a 100ms KDF
costs them nothing at scale. The honest mitigation is "use the hex form", which
the docs say and the warning nudges toward.

**Why the empty key is legal.** Making encryption mandatory would break every
existing dev workflow and the TCP default path, and would have forced the same
change into `gameserver-dotnet` (out of scope, and it has no KCP at all). The
compromise is: legal, but a KCP listener says so loudly on every start.

**Failure mode is silence, by design.** kcp-go has no crypto negotiation. A
peer with the wrong key emits datagrams that decrypt to garbage and are dropped
as malformed segments — no handshake, no error, no downgrade. That is what
makes "encrypted listener + plaintext dialer" impossible rather than merely
discouraged, and it is why the roundtrip test asserts on a *timeout* for the
mismatch cases.

### `jwt.Keyring` — rotation without a logout event

An ordered secret list: first signs, all verify. The alternative designs were a
`kid` header claim (proper JWKS-style key identification) and a versioned token
prefix. Both are better at scale and both require a wire-format change plus a
coordinated Unity-client update; the ordered list needs neither, costs one extra
HMAC per verification during the rotation window only, and is entirely
config-driven. For a rotation that happens a handful of times a year, that trade
is right.

Two details worth pinning:

- **Expiry short-circuits.** A signature that matched but whose `exp` passed
  returns immediately rather than being retried under the remaining keys — the
  answer cannot change, and the retry is pure cost.
- **The zero `Keyring` fails closed.** It rejects everything and refuses to
  sign. A service started with no secret must not silently accept tokens signed
  with the empty string.

### `ratelimit` — one limiter, two shapes

`Bucket` (bare struct, no lock, no map) and `Limiter` (keyed, mutex-guarded,
TTL-evicted) are separate types rather than one type with a "keyed" mode
because their cost profiles differ by an order of magnitude and they are used in
different places: `Bucket` is embedded per connection and runs in the gateway's
per-frame read path (10.8 ns/op, 0 allocs — benchmarked, not assumed), while
`Limiter` runs once per accept or per RPC where a mutex and a map lookup are
free in comparison.

**Why TTL eviction is safe.** Evicting an idle bucket recreates it full on the
next request — but an un-evicted bucket would have refilled to full anyway,
because the TTL is required to exceed `burst/rate`. So eviction cannot be used
as a bypass, which `TestLimiterCleanupDoesNotGrantFreeReset` pins.

**Why `nil *Limiter` allows everything.** "Limiting disabled" and "no limiter
configured" are the same thing to every call site, and making the nil case
permissive removes a nil check from each of them. The same reasoning makes the
zero `Bucket` unlimited: `Rate: 0` reads naturally as "no rate limit".

**Testability.** Every decision function has an `...At(now time.Time)` variant.
The tests drive time explicitly instead of sleeping, so the whole suite is
deterministic and runs in milliseconds.

## Redis client defaults (2026-08-06)

`NewRedisClient` previously set only `Addr` and `Password`, so every store
inherited go-redis' defaults. That is not a safe base for a request path: with a
5s dial timeout and 3 unbounded retries, one `Get` against a black-holed Redis
can occupy a caller for tens of seconds, and a login burst then piles up stuck
goroutines until the process is effectively wedged.

`ClientOptions` makes timeouts, retries and pooling explicit
(`redisstore/client.go`). The numbers are picked so a healthy Redis never
approaches them and an unhealthy one is detected in about a second: 2s
dial/read/write, 3 retries between 16ms and 256ms, pool of 32 with 4 warm idle
connections. Measured against a stopped Redis container, a `Get` now fails in
~1.4s.

**Zero means default, negative means disabled.** go-redis reads a negative
timeout as "no timeout", which is a meaningful choice a caller may want, so
`withDefaults` substitutes only exact zeros. `TestClientOptionsOverrides` pins
this — the obvious `if o.X <= 0` implementation would silently override the
caller.

**Blocking reads are the exception.** `XREADGROUP` with `Block` legitimately
holds the socket for the block duration, so a read timeout at or below it makes
every idle poll look like an i/o timeout and buries real errors. `NewEventStream`
therefore widens `ReadTimeout` to `block + DefaultReadTimeout`. This is the kind
of interaction that only appears once timeouts are set at all, which is why it
is called out here rather than left as a comment.

## NOGROUP is not a transient error (2026-08-06)

The stream consumer backed off and retried on every non-`redis.Nil` error. That
is right for a connection reset and wrong for `NOGROUP`: the consumer group no
longer exists, so every subsequent `XREADGROUP` fails identically, forever. The
observed failure mode after a Redis wipe or a restore from an older backup was a
relay spinning at 2Hz, logging nothing, with the process reporting itself
healthy — a dead subsystem that looked fine.

`NOGROUP` is now classified separately, the group is re-created via the same
`ensureGroup` path used at subscribe time, and the recovery is both logged and
counted (`GroupLosses`). Entries published while the group was missing are
genuinely lost — they were never delivered to any consumer — which is why this
is a loud warning rather than a silent heal.

## One "not found", two stores (2026-08-06)

`redisstore` returned `storage.ErrNotFound` for a missing key; `storage/memory.go`
returned a bare `fmt.Errorf("session %s not found", key)`. Both read fine at a
call site doing `if err != nil`, and both were wrong the moment a caller needed
to tell "absent" from "store broken" — on the memory backend every `errors.Is`
check answered false, so a missing session looked like an infrastructure
failure. Every memory-store miss now wraps the sentinel.

Relatedly, `errors.Is(err, code)` in `shared/errors` used a bare type assertion
and so returned false for any wrapped `GameError` — while `TEAM.md` mandates
wrapping with `%w` everywhere. It now uses `errors.As`. Both bugs are the same
shape: a classification helper that silently reports "no" instead of failing
loudly, which makes every caller's default branch the accidental behaviour.

## Protobuf on the wire, with JSON detected by its first byte (2026-08-07)

`shared/proto/wire.proto` is now the single source of truth for the realtime
wire format. Go bindings are generated into `shared/proto/gen`, C# bindings into
`gameserver-dotnet/GameServer/Net/Generated`, both by `shared/proto/generate.sh`,
and both are committed so no CI runner needs `protoc`.

### Why now

Not speculative. [`docs/BENCHMARK.md`](../../docs/BENCHMARK.md) measured that
snapshot construction plus `JsonSerializer` was ~80% of tick cost against ~20%
for the brute-force AOI scan, and that ADR-7's own `< 50 KB/s per client`
threshold broke at ~41 players — less than a third of the tick-budget ceiling of
150. Bandwidth was the binding constraint and JSON was the whole of it.

### The migration decision: sniffing, not negotiation

The alternatives were a hard cutover, a version field in the envelope, or a
negotiated handshake. All three were rejected in favour of **detecting the
encoding from the first byte of the frame body**:

| Encoding | First body byte |
|---|---|
| JSON `{"type":…}` | `0x7B` (`{`) |
| Protobuf `Envelope` | `0x08` — tag for field 1 (`type`, varint) |

`type` is `>= 1` for every real message, so proto3 never elides field 1 and a
protobuf `Envelope` *always* begins with `0x08`. The two values cannot collide,
so one byte classifies a frame with no negotiation, no version field, and no
extra round trip.

That buys three things a version handshake would not:

1. **Independent deploys.** The gateway, the game servers and the Unity client
   ship on different cadences and, in Agones, are literally different pods
   rolling at different times. A server that accepts both and *replies in
   whatever it was addressed in* has no ordering requirement at all. There is no
   flag day and no window where a mismatched pair is broken.
2. **Sticky per connection, not per process.** Encoding is latched per
   connection (`ClientConn.enc` in the gateway, `Connection.Encoding` in the game
   server), so one binary serves a legacy JSON client and a Protobuf client
   simultaneously — the actual mid-rollout state, and what
   `TestDotnetInterop_MixedEncodingsOnOneServer` pins.
3. **A controlled benchmark.** Because the server answers in the client's
   encoding, `loadtest -encoding json|proto` A/B-tests one unchanged server
   binary. The before/after is a single-variable comparison instead of one
   spanning two builds.

Framing is untouched — still `[4-byte big-endian length][body]` — so
`shared/transport` and the KCP/TCP layer required no changes and cannot observe
the difference.

The cost of sniffing is that a corrupt frame whose first byte is not `{` is
reported as a protobuf parse failure rather than as "unknown encoding". That is
acceptable: both are fatal for the frame and both close the connection.

### Why the Go domain structs did not become the generated types

`messages.SnapshotMessage` and friends stay plain Go structs; `proto.go`
converts them to and from the generated types and is the only place the two
representations meet. Generated types carry state that makes them awkward as
domain values (they are not cheap to copy or compare, and `SnapshotState` keeps a
map of them), and every existing caller across gateway, smoketest, loadtest and
integration_test already speaks the plain structs. The conversion is confined to
one file, so a schema change surfaces there as a compile error rather than as a
silently unset field.

The C# side made the **opposite** choice — there the generated types *are* the
only message classes — because the game server is where the per-tick cost lives
and an extra domain-to-generated conversion per entity per client per tick is
exactly what this change exists to remove.

### `UnmarshalPayload` became a method

`messages.UnmarshalPayload(payload, v)` was a free function taking raw bytes,
which made it possible to decode a Protobuf payload as JSON by forgetting to
thread the encoding through. It is now `env.UnmarshalPayload(v)`: the encoding
travels with the bytes and the mistake is unrepresentable. This is a Go API
break, not a wire break.

### Deliberately left on the table

`EntitySnapshot.type` is still a string and `id` is still a full string. An enum
for `type` (~8 bytes to ~2) and interned entity handles would both shrink the
hottest message further, but each changes what the field *means*, whereas this
change is a pure re-encoding whose correctness is checkable by round-tripping.
Mixing them in would also make the before/after impossible to attribute.

**This follow-up is not optional polish, and it is probably larger than this
change was.** The measurement in [BENCHMARK.md](../../docs/BENCHMARK.md) Part II
says Protobuf moved the mobile bandwidth ceiling from ~41 to ~93 players against
a tick ceiling of 300 — so bandwidth is *still* the binding constraint, and the
absolute gap actually widened. **Measured: 61%** of a packed `EntitySnapshot` is
string data — 17.0 bytes of `id` and 8.0 of `type` against a 41.2-byte marginal
cost per entity. (An earlier revision of this note said ~40%; that counted only
the `id` and was wrong.) No encoding can compress that away. Interning
those is the only remaining lever on the wire itself; after that it is a question
of sending less (AOI radius, distance-tiered update rates), not of encoding.

## Entity-id interning: handles scoped to a keyframe interval (2026-08-07)

A realistic entity id (`lt-000000000042`) costs ~17 bytes on every mention, 41%
of a packed `EntitySnapshot` and the single largest term once the type became an
enum. Interning replaces repeat mentions with a varint handle.

**This is protocol state, not a re-encoding.** Everything before it — Protobuf,
the type enum — could be validated by round-tripping a single message, because a
message meant the same thing in isolation. A handle does not: it means whatever
the two ends agree it means. So the correctness risk lives entirely in them
disagreeing, and a happy-path test proves nothing.

### The lifecycle

- Handles are allocated per connection, from 1, and **reset at every keyframe**.
- An entity's id is sent **once per interval**, on the message that introduces
  its handle. Later mentions carry the handle alone.
- A handle is **never reused within an interval**, even after the entity
  despawns.
- `handle = 0` means "not interned", so a peer that does not implement this — or
  a JSON connection, which has no handle field — is unaffected.

### Why the keyframe is the reset point

It is a synchronisation point both ends *already* agree on, and it was already
self-sufficient: a keyframe replaces the entity set outright. Making it also
reset the handle space means every binding is re-introduced there, so **any
divergence repairs itself within one keyframe interval whether or not either
side noticed it**. No new agreement, no new message type, no negotiated
handshake — the recovery path is the one that already existed (`MsgResync`).

It also keeps handles small. Bounded by the entities seen in one interval, they
stay inside a one- or two-byte varint rather than growing without limit over a
long session.

### Why handles are not reused

Reuse would keep them smaller still. It is rejected because of *how* it fails: a
receiver that missed a despawn would silently attribute an update to the wrong
entity. That is **wrong state, not absent state** — it looks entirely valid,
renders as a real entity in the wrong place, and nothing detects it. An
unresolvable handle, by contrast, is loud and recoverable.

The same asymmetry runs through the loadtest's validity gate: prefer the failure
a human can see.

### The receiver must refuse, not guess

`SnapshotState.Apply` returns `ErrUnknownHandle` when a snapshot references a
handle it has no binding for, and **applies nothing** — resolution happens before
any mutation, so a partially-resolvable snapshot leaves no partial state. A
half-applied snapshot is worse than an unapplied one because it looks like valid
state.

The caller's correct response is to request a keyframe. `backend/loadtest` does
exactly this and counts the resyncs, so a client that is quietly resyncing every
tick shows up as a number rather than as an inexplicably small bandwidth figure.

### What is deliberately not interned

`SnapshotMessage.removed` still carries ids. Removals are comparatively rare, the
client keys its reconstructed world by id, and interning them would mean the
despawn path depends on the same table it is tearing down. Worth revisiting with
a measurement, not before.

## PEL reclaim and the delivery cap (2026-08-27, #234)

ACK-after-handler was only half of at-least-once. The consumer only ever read
`>` (new entries), and consumer names are pod names — so an entry delivered to a
pod that crashed between handler and `XACK` sat in the Pending Entries List
under a name no replacement pod would ever use, and even a same-name restart
never re-read its own PEL. The type comment promised recovery via
`XPENDING`/`XCLAIM`; no code performed it. Low impact while the only consumer
logs, but `server_down` rides this channel — and, since 2026-09-03, so does the
C# game server's `entity_killed`: ADR-5's noop is replaced by
`gameserver-dotnet/GameServer/Events/RedisEventStream.cs`, which publishes into
`events:game` with this file's exact publisher contract whenever `REDIS_ADDR` is
set.

**Reclaim**: on Subscribe and every `reclaimInterval` (default **30s**) the
consumer walks the group's PEL with `XAUTOCLAIM`, claiming entries idle longer
than `reclaimMinIdle` (default **60s**) to itself and redelivering them to the
handler. 60s is far above one read cycle (block 500ms + handler), so a claimed
entry is genuinely stranded rather than in flight; and far below the ~10-minute
lag budget that sizes `DefaultStreamMaxLen`, so the entry still exists when
claimed. The pass runs in the consume goroutine — no second goroutine, no new
shutdown edge, and reclaimed entries interleave with normal reads on the same
single-threaded handler contract.

**Delivery cap**: a poison entry — one whose handler crashes the consumer every
time — would otherwise cycle through every pod in the group forever. After
`maxDeliveries` (default **5**) deliveries, the entry is ACKed *unhandled*:
logged loudly and counted (`DeadLetters`), mirroring the `GroupLosses` pattern
for NOGROUP. Delivery counts come from `XPENDING` over the claimed page, which
`XAUTOCLAIM` has already incremented, so the count includes the delivery being
decided. If that `XPENDING` fails, everything claimed is redelivered rather than
dropped — a poison entry surviving one extra round beats losing a healthy one.
There is deliberately no way to disable the cap, for the same reason `SetMaxLen`
has no off switch.

**Batched acks**: while in the file, the per-message `XACK` (one RTT each)
became one `XACK` per read batch (`Count` 16). A consumer dying mid-batch now
re-receives the whole batch through the reclaim path — which the idempotent-
handler discipline this stream has always required already covers. A failed
batch ACK is logged and *not* retried: the entries stay pending and the reclaim
pass redelivers them, degrading the failure to duplicate delivery, never loss.

## Wire protocol version: one integer, handshake-only, exact match (2026-09-09)

`wire.proto` had no version field of any kind. Client and server agreed on the
meaning of the wire by convention alone, and a version-skewed build was not
refused — it connected, parsed every byte, and was confidently wrong. That is the
failure mode this repository keeps meeting: it compiles, it connects, and the
numbers are consistent about the wrong thing.

### What the number is, and is not

`protocol_version` names the **semantics** of the schema. It deliberately does
not name:

- **Shape.** proto3 already skips unknown fields, so an added field needs no
  version to be safe.
- **Encoding.** Already sniffed from byte 0 (`0x08` vs `{`), and that stays as it
  is. The sniffing comment used to say "no version negotiation"; it now says no
  *encoding* negotiation, because the two questions are genuinely different and
  conflating them is what left the second one unanswered for so long.

What is left is the case neither covers: both peers parse successfully and
disagree about what a field *means*. Only an explicit number catches that.

### Where it rides

On the two handshake **requests** (`AuthRequest`, `JoinTokenRequest`), echoed on
their responses. **Not** on `Envelope`: an envelope field is paid on every
snapshot of every tick to re-state a number that cannot change within a
connection, and this protocol rejects that trade elsewhere for the same reason
(the entity-type enum exists because a string type was ~19% of a keyframe).

Both hops check independently. Under ADR-3 the gateway is a redirector that never
carries a snapshot and is deployed separately from the game server, so "the
gateway accepted it" says nothing about whether the client can read what the game
server encodes — and it is the game-server hop that a disagreement corrupts.

The responses echo the server's version because that is the **only** way a new
client detects an old server: an old server does not know the field, ignores what
the client sent, and answers without one. A `0` coming back is the client's sole
signal that nobody checked.

### Zero means "did not advertise", and is admitted by default

proto3 elides a zero `uint32`, so a peer predating the field is indistinguishable
from one sending `0` — the same trap documented at length on
`EntitySnapshot.speed`. Versions therefore start at **1** and `0` is reserved,
exactly as `ENTITY_TYPE_UNSPECIFIED` reserves `0`.

**Decision: admit unversioned peers by default, count them, and gate the change
behind a flag.**

Considered and rejected: *refuse unversioned peers immediately.* It is the
stricter reading of the goal, and it is wrong on the day it ships — every client
in existence sends `0`, so it closes a hypothetical by breaking everything real.
In this repository that is not abstract: roughly thirty call sites across
`integration_test/`, `smoketest/` and `loadtest/` construct `AuthRequest{Token:…}`
and `JoinTokenRequest{Token:…}` with no version at all.

The admission is on **trust**, not evidence: a pre-versioning build and a merely
non-conforming client look identical. So it is counted
(`gateway_unversioned_handshakes_total`,
`gameserver_handshakes_unversioned_total`). An admission nobody can see is
behaviourally identical to having no check, and is precisely the silent fallback
the `tick_rate` rule in `gameserver-dotnet/docs/API.md` forbids.

The migration is one flag — `--min-protocol-version` /
`GAMESERVER_MIN_PROTOCOL_VERSION` — set to 1 once the counter has gone flat. An
unversioned peer is then refused through the *same* named path as a mismatched
one, rather than a second convention for a second flavour of wrong.

### Exact match, not `>=`

A peer one version ahead is refused as firmly as one behind. A single integer
carries no compatibility range, so `>=` would be admitting a peer whose changes
this build cannot know — a guess at exactly the point the mechanism exists to
stop guessing. A real window has to be a min/max pair negotiated on the wire, and
that is a deliberate schema change, not a comparison operator.

> **Superseded in part on 2026-10-03 (protocol 3, ADR-28..31): the rule is now a WINDOW
> of this build, `[MinSupportedProtocolVersion, WireProtocolVersion]` = `[2, 3]`.** Still
> not a `>=` and still not negotiated: a peer AHEAD of this build is refused exactly as
> above. What changed is that protocol 3 is a superset the game server can withhold — it
> records each connection's advertised version and serves a protocol 2 peer the protocol 2
> shape byte for byte (`gameserver-dotnet` `V2WireIdentityTests`) — so every version inside
> the window is one this build implements in full, which is the condition the paragraph
> above says admission requires. Retiring 2 is the configured minimum set to 3.
> Normative text: `gameserver-dotnet/docs/API.md`, "The supported window".

### The reason is a bare token

`protocol_version_mismatch`, in `error` on `AuthResponse` / `JoinTokenResponse`,
following `duplicate_login` / `server_shutdown` / `session_expired` /
`rate_limited`. Versions go to logs and metrics, never into the token: a reason
that embeds numbers is one a client parses with a regex, or not at all.

The check runs **before** credential verification on both hops. Answering
`invalid token` to a client whose real problem is its build sends the operator to
the wrong layer — the same wasted chase the field exists to prevent — and it
declines to spend an HMAC on a connection already refused.

### Three constants, no single source

`shared/messages.WireProtocolVersion` (Go),
`GameServer/Net/WireProtocol.ProtocolVersion` (C#) and
`Runtime/Protocol/WireProtocolVersion.Current` (Unity). No language can be
authoritative for the other two, so each pins the value and asserts it by test; a
bump is a three-file edit plus a row in the API.md version table. This is a real
cost and is accepted: the alternative is generating the constant from the proto,
which would put a build step between three repos that currently share only
committed artefacts.

### The SGL content id rides the same handshake (2026-12-09)

`JoinTokenRequest.sgl_id` (field 3) and `JoinTokenResponse.sgl_id` (field 7)
carry the Shared.GameLogic content id, `SglIdentity.Id`
(`sgl1-sha256:<64 hex>`). It answers a question `protocol_version` cannot: two
builds that agree on what every field means can still step movement or combat
differently, and that shows up only as constant reconciliation error. It names the
**build of the deterministic logic**, not the semantics of the schema, so it is
additive and does **not** bump `protocol_version`.

The game server owns the check: an equal id is admitted, a different one is
refused with the bare token `sgl_version_mismatch` (constant
`messages.ReasonSglVersionMismatch`) on the same refusal path as
`protocol_version_mismatch`, and an empty id means "not advertised" (a client
predating the field) and is admitted and counted unless
`GAMESERVER_REQUIRE_SGL_ID=1`. `GAMESERVER_SGL_MISMATCH=warn` admits a mismatch
for a rollout window. The response echoes the server's id on success and on every
refusal, for the same reason `protocol_version` is echoed. The gateway does not
run the simulation, but since 2026-12-22 it also compares ids at EnterWorld (next
section). Both fields are also in the legacy JSON encoding as `sgl_id`. Normative
text: `gameserver-dotnet/docs/API.md`.

### The gateway compares SGL identity at EnterWorld (2026-12-22)

`EnterWorldRequest.sgl_id` (field 4) and `engine_contract` (field 5, `MAJOR.MINOR`)
carry the client's `SglIdentity.Id` and `SglIdentity.EngineContract`.
`EnterWorldResponse.server_sgl_id` (field 7) and `server_engine_contract` (field 8)
carry the selected server's values, read from its registry entry, on success and on
every refusal. The change is additive and does **not** bump `protocol_version`;
legacy JSON uses the same snake_case keys and omits them when empty.

Policy: compatible means the SGL ids are equal and the engine contract MAJOR is equal
with server MINOR >= client MINOR. An empty value on either side means "not checked":
the client is admitted and counted, unless the gateway runs with `--require-sgl-id`
(default off). Server selection prefers compatible servers and refuses only when
servers for the map exist and none is compatible. `--sgl-mismatch=refuse|warn`
(default `refuse`) chooses between refusing and admitting with a warning. Refusals
are the bare tokens `sgl_version_mismatch` (`messages.ReasonSglVersionMismatch`, the
code the game server uses at JoinToken) and `engine_contract_mismatch`
(`messages.ReasonEngineContractMismatch`). The game server's JoinToken check stays as
defence in depth. Normative text: `gameserver-dotnet/docs/API.md`.

## Entity facing and action state on the wire (2026-09-09)

### The gap

`EntitySnapshot` carried `id, type_name, x, y, hp, max_hp, type, handle, speed`
and nothing else. There was no facing, no rotation, no velocity and no action or
animation state — and nothing resembling any of them existed in the ECS either
(`grep -iE 'facing|rotation|velocity|action_state'` over `GameServer/` and
`Shared.GameLogic/` returned only "operator-facing" prose and JWT key
*rotation*).

The consequence is larger than a missing field. **A character cannot be made to
face the direction it is walking, and an attack cannot be animated**, without a
schema change across both repositories — so "the core plumbing is closed" was not
true of the one thing every renderer needs first. This closes it with the
smallest field set that does, and deliberately not more.

### What was added

Two fields on `EntitySnapshot`:

| Field | # | Type | Cost |
|---|---|---|---|
| `facing_brad` | 10 | `uint32`, 16-bit binary radians, biased +1 | 1–3 bytes |
| `action` | 11 | `EntityAction` enum | 0–2 bytes |

### Facing is a biased integer, not a float — and that is the whole point

The obvious encoding is `float facing` in radians. It was rejected, because it
walks straight into the trap this protocol has already been bitten by twice:
**proto3 elides a zero, and 0.0 radians is a perfectly ordinary facing** (due
east, +X). A sender that means "facing east" and a sender that predates the field
would be byte-identical, and there is no receiver rule that can separate them.

`speed` has that ambiguity and has to document its way around it, because
`speed = 0` is genuinely meaningful and the natural encoding is a float. Facing
has no such excuse: the ambiguity can be **designed out** rather than documented
around, and it was.

```
wire value 0        -> NOT SENT (no facing known)
wire value v ∈ [1, 65536] -> angle = (v - 1) * 2π / 65536 radians,
                             counter-clockwise from +X
```

Reserving zero costs one addition on each side and buys:

- **No ambiguity by construction.** Every representable angle has a non-zero wire
  value, so an elided field means exactly one thing. Compare the paragraph-long
  receiver rule `speed` needs.
- **Smaller.** 1–3 bytes of varint against a float's fixed 5. On the hottest
  message in the protocol — one per entity in the AOI, every tick — that is the
  same class of saving as the entity-type enum (which exists to save 6 bytes) and
  id interning (~15).
- **Enough resolution.** 360°/65536 ≈ 0.0055°, far below anything a player can
  perceive or a renderer needs.

Rejected alternatives, for the record:

- **`optional float facing` (proto3 field presence).** Idiomatic, self-describing,
  gives real `HasFacing`. Rejected on two counts: it is 5 bytes rather than ~2 on
  the hottest message, and this schema's hand-written JSON codecs (Go struct tags,
  C# `Utf8JsonWriter`/`Utf8JsonReader`) have no presence concept, so the legacy
  encoding would need a parallel convention anyway — two rules for one idea.
- **`float facing` + `bool has_facing`.** 7 bytes, and two fields that must be
  kept in sync is a worse contract than one that cannot disagree with itself.
- **A direction vector `(fx, fy)`.** 10 bytes for one degree of freedom, and it
  can be non-normalised, which is a second invariant to police.

### Action is an enum with zero reserved, following `EntityType`

```
ENTITY_ACTION_UNSPECIFIED = 0   // not sent / unknown
ENTITY_ACTION_IDLE        = 1
ENTITY_ACTION_MOVING      = 2
ENTITY_ACTION_ATTACKING   = 3
ENTITY_ACTION_DEAD        = 4
```

Idle is **1, not 0**, for exactly the reason above: zero has to keep meaning "not
sent". This is the same trick `EntityType` already uses
(`ENTITY_TYPE_UNSPECIFIED = 0` means "see `type_name`"), so it is the file's
established idiom rather than a new one, and enum zero-elision costs nothing.

### What was deliberately left out

- **Velocity.** Not needed for either goal: facing travels explicitly, the local
  player is predicted, and remote entities are interpolated between snapshots. It
  would add 8–10 bytes per entity per tick to the hottest message to serve
  dead-reckoning, which is not implemented. Revisit it when dead reckoning is,
  and revisit it with a measurement.
- **An action sequence number.** ~~Left out as an animation-system concern.~~
  **SHIPPED as `action_seq` (field 12), 2026-09-14.** The reasoning that deferred
  it was wrong, and it is left here struck through rather than deleted because
  the mistake is instructive: calling it "an animation-system concern" implied an
  animation system could supply it, and none can. Only the SERVER knows an action
  was re-entered — `attack, attack` is identical bytes from the client's side of
  the wire — so the edge has to be manufactured in the protocol or it does not
  exist anywhere. It costs one varint, and it is in the delta comparison, without
  which a second swing from a standstill compares equal to the first and is
  suppressed. See `gameserver-dotnet/docs/API.md` › "`action_seq` — normative".
- **Pitch / 3D orientation.** The simulation is 2D (`Vec2` throughout).

### It did NOT bump `protocol_version`

Both fields are additive and optional, both have a documented "zero means not
sent" rule, and an old peer ignoring either degrades **visibly** (no facing, no
action) rather than diverging silently. By the bump rules recorded in the section
above, that is explicitly a non-bump. Worth stating plainly because it is the
first change made after the version field shipped, and a versioning rule that
fired on its very next change would be a build counter rather than a
compatibility contract.

### The delta encoder is where this could have gone silently wrong

`SnapshotDeltaState.SentView` is the **only** thing deciding whether a delta
resends an entity, and it compares a fixed field list. A new field that the
comparison ignores produces stale state that never updates until the next
keyframe — up to 30 ticks of a character facing the wrong way, with no error on
either side and no test of the keyframe path able to see it. The `Speed` field
already carries a comment saying exactly this. Both new fields are therefore in
`SentView`'s field list, its constructor, its `Equals` and its `GetHashCode`, and
in `Rent()`'s reset.

## Game identity: absent means the default game (2026-11-13, ADR-33 leg 1)

ADR-33 makes the backend host more than one game. This step only declares the identity;
nothing reads it yet. Full rationale and the later legs: `backend/docs/ARCHITECTURE-DECISIONS.md`
(ADR-33, Terms).

- **Absent means `DefaultGameID` (`"cuvara"`).** Every id, token and record written before
  ADR-33 has no game, so the default game must be representable by absence. That is why
  `gid` is `omitempty` and `SignWithGame` drops it for the default game: a default-game
  token stays byte-identical to one minted before the claim existed, and an old reader that
  ignores `gid` stays correct.
- **The default game's server ids are not restricted.** `ValidServerID("", id)` accepts any
  non-empty id, because today's ids (`gs-...`, pod names) carry no prefix and renaming them
  is not part of this step. Only a new game must prefix its server ids with `<game>-`.
- **Game ids exclude `-`**, so `<game>-` is an unambiguous prefix; map ids exclude `:` and
  `/` so they can be embedded in keys and paths.
- **Byte-wise checks, not regexes,** so Go and C# cannot disagree on anchors (`$` before a
  trailing newline) or on Unicode letter and digit classes.
- **One fixture, not two tables.** `testdata/multigame/identity.json` is the only place the
  expected verdicts live for the parity tests; both languages fail if they disagree with it.

## Registry: per-game map index and check-and-set registration (2026-11-13, ADR-33 leg 1 part 2)

**Decision**: the registry hash gains an eighth field, `game_id`, and the map index key
depends on the game:

```
servers:id:{server_id}        HASH  server_id, map_id, addr, transport, capacity,
                                    player_count, identity_key, game_id (+ TTL)
servers:map:{map_id}          SET   default-game server ids on that map (unchanged key)
servers:map:{game}:{map_id}   SET   server ids of another game on that map
```

`Register` becomes one Lua script, the same text in Go, in C# and in
`testdata/multigame/register.lua`: if `servers:id:{id}` exists and names another game, it
returns 0 without touching any key (`storage.ErrGameMismatch` in Go,
`RegistryGameMismatchException` in C#); otherwise `HSET`, `PEXPIRE`, `SADD` as before.

`DeregisterForGame` checks the normalized owner before deleting; absent entries succeed
and foreign entries return `ErrGameMismatch` unchanged. Redis reads the map then atomically
rechecks it and ownership while deleting the hash and index member, with bounded retries if
the map changed. `Deregister` remains the game-blind graceful path.

**Why**:

- **Absent means the default game** (same rule as the `gid` claim): every hash written
  before ADR-33 has no `game_id` and must still read as `cuvara`, and the default game keeps
  `servers:map:{map_id}`, so a mixed fleet of old and new writers and readers agrees on the
  default game without a migration. New writers still write `cuvara` explicitly so a hash
  says which game it belongs to.
- **A separate index key per game** rather than filtering one shared set: a map id is only
  unique within a game. Both Redis and memory registries expose `FindByGameAndMapID`
  through `storage.ServerRegistry` (empty game = default); `FindByMapID` returns only
  default-game servers. At EnterWorld, the gateway refuses map ids outside
  `^[A-Za-z0-9_-]{1,64}$` using `gameid.ValidMapID`, so map ids cannot contain `:` and
  `servers:map:{game}:{map_id}` cannot collide with a default-game key. The store itself
  does not validate map ids; this guarantee depends on the gateway's validation.
- **Check-and-set, not a pipeline**: server ids are only game-qualified for new games, so two
  games could otherwise overwrite each other's live entry by reusing an id, silently moving a
  server between games. The check and the write must be one atomic step; a Lua script is the
  only way to do that in a single round trip. An expired id is free to take, matching the
  hash-is-truth liveness rule above.
- **Not cluster-safe, by consequence.** The script takes `servers:id:{id}` and the map
  index key together, and `Deregister`'s `TxPipeline` deletes and removes across the same
  two keys; game-checked deregistration also spans them. They hash to different slots, so Redis Cluster refuses these operations (`CROSSSLOT`). The
  supported topology is one standalone Redis or a Sentinel-managed primary (ADR-4), and the
  Go store uses a plain `redis.Client`, not a cluster client. Making it cluster-safe would
  need hash-tagged key names, a contract change on both sides. The C# connection disables
  `CLUSTER` so StackExchange.Redis does not mistake miniredis, which answers `CLUSTER NODES`,
  for a cluster (`gameserver-dotnet/CHANGELOG.md`, 2026-11-14).
- **Leg 3 widens the interface.** `storage.ServerRegistry.FindByGameAndMapID` makes the
  game-scoped lookup available to the gateway and its test fakes; `FindByMapID` keeps its
  existing signature for default-game callers.

## Registry: Shared.GameLogic provenance in the server hash (2026-12-09, sgl-identity)

**Decision**: the registry hash gains two fields after `game_id`, written by the C# game
server and read by the Go registry:

```
servers:id:{server_id}        HASH  server_id, map_id, addr, transport, capacity,
                                    player_count, identity_key, game_id,
                                    sgl_id, sgl_version (+ TTL)
```

`sgl_id` is `Shared.GameLogic.SglIdentity.Id` (`sgl1-sha256:<hex>`) and `sgl_version` is
`SglIdentity.Version` of the pod's build. The register script appends them to its single
`HSET` as `ARGV[11]` and `ARGV[12]`; the script text stays identical in Go, C# and
`testdata/multigame/register.lua`, and `registry.json` listed ten fields when this
landed (eleven since `engine_contract`, see the follow-up below).

**Why**:

- **Provenance, not policy.** An operator (and the gateway's logs) can see which logic
  build each live pod runs. The decision whether a client may join stays in the game
  server, which compares the join's `sgl_id` with its own. The registry reader itself
  never compares. Since the EnterWorld compatibility check (below in this file's wire
  notes, 2026-12-22) the gateway compares the client's `sgl_id`/`engine_contract` with
  the selected server's at EnterWorld; an empty value on either side means "not
  checked", so a fleet mid-rollout still serves compatible clients and is never taken
  offline by this field.
- **Absent means unknown.** Entries written by pods that predate the fields have neither;
  `infoFromFields` reads them as `""`, the same tolerance rule as `identity_key` and
  `game_id`. Readers shipped before writers is therefore safe, and so is the reverse:
  an old Go reader ignores fields it does not know.
- **In the one script, not a second write.** A separate `HSET` after registration could
  run after the entry expired and resurrect it without a TTL. Every writer passes both
  arguments, as empty strings when unknown, because an `HSET` with a missing `ARGV` value
  fails the whole script.

### Follow-up: `engine_contract` as the eleventh field (2026-12-22)

The registry hash gains an eleventh field, `engine_contract`, appended after `sgl_version`:

```
servers:id:{server_id}        HASH  server_id, map_id, addr, transport, capacity,
                                    player_count, identity_key, game_id,
                                    sgl_id, sgl_version, engine_contract (+ TTL)
```

Its value is `GameServer.Content.EngineContract.Version` (`MAJOR.MINOR`), the engine contract
the pod implements. The C# writer passes it as `ARGV[13]` and always passes it (empty
string when unset, for the same reason as `sgl_id`: a missing `ARGV` value fails the whole
`HSET`). The register script text stays identical in Go, C# and
`testdata/multigame/register.lua`, and `registry.json` now lists eleven fields.
`storage.ServerInfo.EngineContract` carries it in Go. An entry written by an older pod has
no `engine_contract`; `infoFromFields` reads it as `""`, meaning "unknown", the same
tolerance rule as `sgl_id` and `sgl_version`.
