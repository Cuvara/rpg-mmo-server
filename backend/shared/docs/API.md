# Shared Module — API Reference

Public symbols other modules code against. Signatures here are authoritative.

## `jwt`

```go
func Sign(userID, secret string, expiry time.Duration) (string, error)
func SignWithServer(userID, serverID, secret string, expiry time.Duration) (string, error)
func SignWithCharacter(userID, serverID, characterID, secret string, expiry time.Duration) (string, error)
func SignWithGame(userID, serverID, characterID, gameID, secret string, expiry time.Duration) (string, error)
func Verify(token, secret string) (Claims, error)

type Claims struct {
    UserID      string `json:"sub"`
    ServerID    string `json:"sid,omitempty"`
    Jti         string `json:"jti,omitempty"`
    CharacterID string `json:"cid,omitempty"` // ADR-31
    GameID      string `json:"gid,omitempty"` // ADR-33
    IssuedAt    int64  `json:"iat"`
    ExpireAt    int64  `json:"exp"`
}
func (c Claims) IsExpired() bool
func (c Claims) Game() string // constants.GameOrDefault(c.GameID)
```

`Verify` requires a non-empty token and secret, exactly three canonical unpadded
base64url segments, and a 32-byte HMAC-SHA256 signature. Padding, standard-base64
characters, whitespace and non-zero trailing bits are refused. Before HMAC
verification, the header must be a UTF-8 JSON object with no duplicate members,
exact case-sensitive string members `alg:"HS256"` and `typ:"JWT"`, and no `crit`
member. The signature is compared in constant time over the original encoded
header and payload. After a matching signature, the payload must also be a UTF-8
JSON object without duplicate members, with exact case-sensitive claim names.
`sub` is a required non-empty string. Optional `sid`, `jti`, `cid` and `gid`
must be strings when present, never null, and empty strings are accepted.
Absent or empty `gid` means the default game. A non-empty `gid` must pass
`gameid.ValidGameID`; an explicit `"cuvara"` is accepted for compatibility with
existing test tokens, although issuers omit `gid` for the default game. The
claim value is returned as sent.

`exp` is required, must be a positive signed 64-bit JSON integer, and expires
only when `now - 5 > exp` (Unix seconds). Optional `iat` and `nbf` must also be
signed 64-bit JSON integers: `iat >= 0`, and both must be `<= now + 5`.
Fractions, exponent notation, numeric strings and null are refused for these
time claims. Unknown headers and claims are ignored. An otherwise valid expired
token returns decoded claims together with an error, preserving `Keyring.Verify`'s
expiry short-circuit; every other failure returns zero claims. Both parsers'
expected verdicts are recorded in `testdata/jwt/vectors.json`; regenerate it from
`backend/shared` with `go test ./jwt/ -update-jwt-vectors`.

`cid` (ADR-31, contract `join-token`): the roster character the token plays. Nakama's
`gateway_token` sets it after an ownership check; the gateway copies it into the join token;
the C# `JwtValidator` reads it. Empty = claim omitted = the account's default character, so
readers MUST tolerate absence (every pre-protocol-3 token). `Keyring.SignWithCharacter` is
the keyring variant. The `jti` rule is unchanged: a jti is added iff `serverID` is non-empty.

`gid` (ADR-33): the game the token belongs to. **Absent means the default game**
(`constants.DefaultGameID`), so readers MUST tolerate absence and should read it through
`Claims.Game()`. Only `SignWithGame` (and `Keyring.SignWithGame`) sets it. An empty game or
`DefaultGameID` omits the claim, so a default-game token keeps today's claim set byte for
byte. A non-empty game that fails `gameid.ValidGameID` is refused with an error.
`SignWithCharacter` now delegates with an empty game, so every existing signing call is
source- and byte-compatible. The C# `JwtValidator` reads it into `JwtClaims.GameId` (empty
when absent). Nakama gateway-token issuance and gateway join-token issuance use
`SignWithGame`; non-default games carry `gid`, and default-game tokens omit it.

### `Keyring` — secret rotation

`JWT_SECRET` and `JOIN_TOKEN_SECRET` accept a **comma-separated list**
(`"current,previous"`). The first entry signs; every entry verifies, in order.
This is what makes a secret rotation non-disruptive: deploy `new,old`, wait out
the longest token TTL, then deploy `new`.

```go
func ParseKeyring(spec string) (Keyring, error)   // "new, old" -> 2 secrets
func NewKeyring(secrets ...string) (Keyring, error)

func (k Keyring) Len() int          // >1 means a rotation is in progress
func (k Keyring) Valid() bool
func (k Keyring) Signing() string   // the first secret
func (k Keyring) Sign(userID string, expiry time.Duration) (string, error)
func (k Keyring) SignWithServer(userID, serverID string, expiry time.Duration) (string, error)
func (k Keyring) SignWithCharacter(userID, serverID, characterID string, expiry time.Duration) (string, error)
func (k Keyring) SignWithGame(userID, serverID, characterID, gameID string, expiry time.Duration) (string, error)
func (k Keyring) Verify(token string) (Claims, error)
func (c Claims) IsZero() bool
```

Notes:

- **An empty spec is an error.** The zero `Keyring` rejects every token and
  refuses to sign — a service booted with no secret fails closed rather than
  accepting tokens signed with `""`.
- **Expiry short-circuits.** A token whose signature matched but whose `exp`
  passed returns immediately (with its claims populated, for logging) instead of
  being retried against the remaining keys.
- Verification is O(number of secrets) HMAC-SHA256 ops in the worst case, so a
  keyring is a rotation window, not an archive. Two entries is the intended size.

## `ratelimit` — token-bucket limiter

Shared by the gateway (per-IP accepts, per-connection messages) and the Nakama
plugin (per-user RPCs). Two types, split by allocation profile:

```go
// Single bucket: no lock, no map, zero allocations. Embed by value.
type Bucket struct { Rate, Burst float64 }   // Rate <= 0 disables limiting
func NewBucket(rate, burst float64) Bucket
func (b *Bucket) Allow() bool
func (b *Bucket) AllowAt(now time.Time) bool  // tests drive time through this
func (b *Bucket) Enabled() bool

// Keyed set of buckets (per IP / per user), mutex-guarded, TTL-evicted.
func NewLimiter(rate, burst float64, idleTTL time.Duration) *Limiter
func (l *Limiter) Allow(key string) bool
func (l *Limiter) AllowAt(key string, now time.Time) bool
func (l *Limiter) Cleanup(now time.Time) int
func (l *Limiter) StartCleanup(every time.Duration)
func (l *Limiter) Stop()
func (l *Limiter) Len() int
func (l *Limiter) Enabled() bool

const DefaultIdleTTL = 10 * time.Minute
```

Semantics: the bucket holds up to `Burst` tokens and refills at `Rate`/second;
`Allow` consumes one. A short burst passes in full, sustained traffic is
throttled to `Rate`. `Bucket`'s zero value and a **nil `*Limiter`** both allow
everything, so "disabled" needs no nil checks at the call site.

`BenchmarkBucketAllow`: **10.8 ns/op, 0 allocs/op** — which is what makes it
safe in the gateway's per-message read path.

**Scope caveat:** the limiter is per process and in memory. N replicas admit
N x `Rate` per key. Accepted for the MVP; the production upgrade is a
Redis-backed counter keyed identically.

## `storage` — interfaces and in-memory implementations

```go
var ErrNotFound = errors.New("not found")   // wrapped by Redis impls; test with errors.Is
var ErrGameMismatch = errors.New("server id registered to another game") // ADR-33; test with errors.Is
```

`ServerInfo.GameID` (`json:"game_id"`, ADR-33) names the game that owns the entry. Empty
means `constants.DefaultGameID`; both registries normalise it on write and return it filled
in from `GetServer` and the lookups. `Register` returns an error wrapping `ErrGameMismatch`
when a **live** entry with the same server id belongs to another game, and changes nothing;
re-registering the same game is accepted, and an expired id is free.

### Interfaces

```go
type PlayerStore interface {
    SavePlayer(ctx context.Context, state *PlayerState) error
    LoadPlayer(ctx context.Context, userID string) (*PlayerState, error)
    DeletePlayer(ctx context.Context, userID string) error
}

type SessionStore interface {
    Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
    Get(ctx context.Context, key string) ([]byte, error)
    Delete(ctx context.Context, key string) error
    Refresh(ctx context.Context, key string, ttl time.Duration) error   // NEW
}

type ServerRegistry interface {
    Register(ctx context.Context, info ServerInfo) error
    Deregister(ctx context.Context, serverID string) error
    DeregisterForGame(ctx context.Context, gameID, serverID string) error
    FindByMapID(ctx context.Context, mapID string) ([]ServerInfo, error)                   // default game only
    FindByGameAndMapID(ctx context.Context, gameID, mapID string) ([]ServerInfo, error)   // ADR-33; "" = default game
    UpdatePlayerCount(ctx context.Context, serverID string, count int) error
    Heartbeat(ctx context.Context, serverID string) error               // NEW
    GetServer(ctx context.Context, serverID string) (ServerInfo, error) // NEW
}

type EventStream interface {
    Publish(ctx context.Context, stream string, event Event) error
    Subscribe(ctx context.Context, stream string, handler func(Event)) error
    Close() error
}
```

`Subscribe` is non-blocking in every implementation: it registers/starts delivery and
returns. Durable implementations ACK a message only after `handler` returns.

### Session ownership

`SessionOwnershipStore` is an optional extension implemented by both
`MemorySessionStore` and `redisstore.SessionStore`. Existing `SessionStore`
methods keep their behaviour.

```go
const SessionOwnerField = "owner_token"

type SessionOwnershipStore interface {
    SessionStore
    Swap(ctx context.Context, key string, value []byte, ttl time.Duration) ([]byte, error)
    SetIfOwner(ctx context.Context, key, token string, value []byte, ttl time.Duration) (bool, error)
    RefreshIfOwner(ctx context.Context, key, token string, ttl time.Duration) (bool, error)
    DeleteIfOwner(ctx context.Context, key, token string) (bool, error)
}
```

`Swap` atomically writes a value and returns the previous unexpired value
(nil when absent). Conditional operations return `false, nil` for absent or
expired keys, empty tokens, malformed JSON, non-object JSON, or missing/non-string
`owner_token` fields. Matching uses the existing value's token; stale owners cannot
rewrite or delete their successor. Values and returned bytes are copied in memory.
New write/refresh operations require a positive TTL, rounded up to milliseconds.
Redis operations each execute one Lua script; JSON decoding uses `pcall` so legacy
values are safe non-matches. No new key or wire format is introduced.

### Allocation coordination

```go
var ErrLeaseLost = errors.New("storage: lease lost")
var ErrSlotFull = errors.New("storage: slot full")

type Lease struct { Name string; Token int64 }
type SlotRequest struct {
    GameID, ServerID, UserID string
    Capacity, PlayerCount int
    TTL time.Duration
}
type SlotReservation struct {
    GameID, ServerID, UserID string
    ExpiresAt time.Time
    Existing bool
}
type AllocationCoordinator interface {
    AcquireLock(ctx context.Context, name string, ttl time.Duration) (Lease, bool, error)
    ExtendLock(ctx context.Context, lease Lease, ttl time.Duration) (bool, error)
    ReleaseLock(ctx context.Context, lease Lease) (bool, error)
    ReserveSlot(ctx context.Context, lease Lease, req SlotRequest) (SlotReservation, error)
    LookupReservation(ctx context.Context, gameID, userID string) (SlotReservation, error)
    ReleaseSlot(ctx context.Context, gameID, serverID, userID string) error
}
func NewMemoryAllocationCoordinator() *MemoryAllocationCoordinator
func (c *MemoryAllocationCoordinator) SetClock(now func() time.Time)
// Package redisstore; the caller retains ownership of the shared client.
func NewAllocationCoordinatorWithClient(client redis.UniversalClient) *AllocationCoordinator
```

Lease names are caller-defined and should include both game and allocation scope.
An acquired token is positive and increases globally. A contended acquire returns
`ok=false, err=nil`; extending or releasing an obsolete token returns `false, nil`.
TTLs must be positive and are rounded up to milliseconds. `PlayerCount` must be
non-negative. Invalid inputs return an error before writing.

`ReserveSlot` fences a lost holder with `ErrLeaseLost`, then uses Redis `TIME` and
one script to prune expired membership, return and refresh the player's existing
reservation (even on a different requested server), or check
`max(PlayerCount, servers:id:{id}.player_count) + pending < Capacity` before
creating a reservation. `pending` counts live reservations whose users are absent
from `servers:admitted:{game}:{id}`. An already-admitted requester uses its existing
committed slot and bypasses the new-user capacity check.
A full server returns `ErrSlotFull`. Retry refreshes both the reservation score
and player index to `now + TTL`; a shorter TTL never expires a server ZSET that
still holds another user's longer reservation. `LookupReservation` prunes and
returns a live reservation with `Existing=true` without refreshing it, or an
error wrapping `ErrNotFound`. `ReleaseSlot` removes the named membership and
deletes the player index only when it still names the supplied server.
Test sentinels with `errors.Is`.

Empty game IDs normalize through `constants.GameOrDefault`. Allocation keys are
`alloc:lock:{name}`, `alloc:fence`, `alloc:slots:{game}:{server_id}` (ZSET, score =
Unix-millisecond expiry), and `alloc:player:{game}:{user_id}` (server ID). Every
key has a TTL except `alloc:fence`, one bounded permanent int64 counter.
These multi-key scripts require standalone Redis or a Sentinel-managed primary.
The memory implementation exposes the same methods with a mutex and injectable
clock. A gateway with a nil coordinator retains its existing single-process path.

The game server alone publishes `servers:admitted:{game}:{id}` and `player_count`
from the same connection snapshot in one Lua call, including on (re)registration.
The admitted set uses the registry TTL, is refreshed on every heartbeat, and is
deleted on an empty snapshot or ownership-checked deregistration. Its canonical
script is `storage/redisstore/testdata/publish_admissions.lua`, embedded in Go and
matched byte-for-byte by C# drift tests. The gateway only reads this registry set;
`alloc:` remains gateway-owned. Reservations stay live for idempotent retries.
An absent set counts all live reservations as pending, preserving the conservative
legacy behavior for older game servers. The memory coordinator has no admitted-set
publisher and retains `PlayerCount + live reservations < Capacity`.

### In-memory implementations (dev, tests, single-node)

```go
func NewMemoryPlayerStore() *MemoryPlayerStore
func NewMemorySessionStore() *MemorySessionStore
func NewMemoryServerRegistry() *MemoryServerRegistry                              // no heartbeat expiry
func NewMemoryServerRegistryWithTTL(ttl time.Duration) *MemoryServerRegistry      // NEW, expiry like Redis
func NewMemoryEventStream() *MemoryEventStream
```

```go
// storage.ServerRegistry, ADR-33. FindByMapID delegates to it with the default game.
func (r *MemoryServerRegistry) FindByGameAndMapID(ctx context.Context, gameID, mapID string) ([]ServerInfo, error)
```

`NewMemoryServerRegistry()` keeps entries forever (ttl 0) — existing behaviour is
unchanged. `NewMemoryServerRegistryWithTTL(constants.ServerHeartbeatTTL)` mirrors the
Redis liveness semantics without a Redis dependency.

## `storage/redisstore` — Redis implementations

Import path: `github.com/duycuong/rpg-mmo/shared/storage/redisstore`.
It lives in its own package so modules that still run in-memory never pull in
`go-redis` (their `go.sum` stays untouched until they import it).

```go
// Client construction. NewRedisClient applies the package defaults for
// timeouts, retries and pooling; NewRedisClientWithOptions overrides any of
// them. In ClientOptions a zero field means "use the default" and a NEGATIVE
// field is preserved (go-redis reads it as "disabled").
func NewRedisClient(addr, password string) *redis.Client
func NewRedisClientWithOptions(opts ClientOptions) *redis.Client

// Ping is a liveness probe with a timeout independent of ctx's deadline —
// for readiness handlers, which must not block longer than the probe interval.
func Ping(ctx context.Context, client redis.UniversalClient, timeout time.Duration) error

// SessionStore — keys used verbatim (build them with constants.SessionKeyPrefix + userID)
func NewSessionStore(addr, password string) *SessionStore
func NewSessionStoreWithClient(client redis.UniversalClient) *SessionStore
func (s *SessionStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
func (s *SessionStore) Get(ctx context.Context, key string) ([]byte, error)
func (s *SessionStore) Delete(ctx context.Context, key string) error
func (s *SessionStore) Refresh(ctx context.Context, key string, ttl time.Duration) error
func (s *SessionStore) Close() error

// ServerRegistry — heartbeat TTL defaults to constants.ServerHeartbeatTTL (15s)
func NewServerRegistry(addr, password string) *ServerRegistry
func NewServerRegistryWithClient(client redis.UniversalClient, ttl time.Duration) *ServerRegistry
func (r *ServerRegistry) Register(ctx context.Context, info storage.ServerInfo) error
func (r *ServerRegistry) Deregister(ctx context.Context, serverID string) error
func (r *ServerRegistry) DeregisterForGame(ctx context.Context, gameID, serverID string) error
func (r *ServerRegistry) FindByMapID(ctx context.Context, mapID string) ([]storage.ServerInfo, error)
func (r *ServerRegistry) UpdatePlayerCount(ctx context.Context, serverID string, count int) error
func (r *ServerRegistry) Heartbeat(ctx context.Context, serverID string) error
func (r *ServerRegistry) GetServer(ctx context.Context, serverID string) (storage.ServerInfo, error)
func (r *ServerRegistry) FindByGameAndMapID(ctx context.Context, gameID, mapID string) ([]storage.ServerInfo, error) // ADR-33
func (r *ServerRegistry) Close() error
func MapIndexKey(gameID, mapID string) string // ADR-33: servers:map:{map_id} or servers:map:{game}:{map_id}

// EventStream — Redis Streams consumer group
func NewEventStream(addr, password, group, consumer string) *EventStream
func NewEventStreamWithClient(client redis.UniversalClient, group, consumer string) *EventStream
func (s *EventStream) SetBlockTimeout(d time.Duration)   // call before Subscribe; default 500ms
func (s *EventStream) SetLogger(l *slog.Logger)          // call before Subscribe; logs group recovery + reclaim events
func (s *EventStream) SetReclaimMinIdle(d time.Duration) // call before Subscribe; default 60s — idle before a pending entry may be claimed
func (s *EventStream) SetReclaimInterval(d time.Duration)// call before Subscribe; default 30s — PEL scan cadence (also runs once on Subscribe)
func (s *EventStream) SetMaxDeliveries(n int64)          // call before Subscribe; default 5 — deliveries before an entry is dead-lettered
func (s *EventStream) GroupLosses() int64                // consumer groups found missing and re-created
func (s *EventStream) DeadLetters() int64                // entries dropped (ACKed unhandled) by the delivery cap
func (s *EventStream) Publish(ctx context.Context, stream string, event storage.Event) error
func (s *EventStream) Subscribe(ctx context.Context, stream string, handler func(storage.Event)) error
func (s *EventStream) Close() error
```

`Close()` shuts the underlying client down **only** when the store created it
(`New*(addr, password)`); the `*WithClient` constructors leave a shared pool alone.

### Key layout

| Purpose | Key | Type | TTL |
|---------|-----|------|-----|
| Session | `session:{user_id}` (caller-built, `constants.SessionKeyPrefix`) | string | `constants.SessionTTL` (1h) |
| Server record | `servers:id:{server_id}` | hash, eleven fields: `server_id`, `map_id`, `addr`, `transport`, `capacity`, `player_count`, `identity_key`, `game_id`, `sgl_id`, `sgl_version`, `engine_contract` | `constants.ServerHeartbeatTTL` (15s) |
| Map index, default game | `servers:map:{map_id}` | set of server ids | none (pruned lazily) |
| Map index, other game | `servers:map:{game}:{map_id}` | set of server ids | none (pruned lazily) |
| Event stream | `events:{stream}` | stream | none |

The registry hash is a cross-language contract: the C# game server
(`GameServer/Registry/RedisServerRegistry.cs`) writes the same names and encodings, and
`testdata/multigame/registry.json` pins the field order and the expected index keys for
both languages. An absent or empty `game_id` reads as `constants.DefaultGameID`; writers
always write it (explicit `cuvara` for the default game). `MapIndexKey` keeps the original
`servers:map:{map_id}` for the default game (`""` or `cuvara`), so default-game keys are
unchanged. `Deregister` is the game-blind graceful path and removes the id from the index
named by the stored `game_id`. `DeregisterForGame` treats empty game IDs and absent or
empty stored `game_id` as the default; it returns nil for an absent entry and an error
wrapping `storage.ErrGameMismatch` for a foreign owner without changing either key. Redis
atomically checks ownership and deletes the matching hash and index member, retrying a
bounded number of times if the stored map changes while choosing the index key.

`sgl_id` and `sgl_version` are the Shared.GameLogic identity the writing game server was
built against (C# `SglIdentity.Id`, format `sgl1-sha256:<hex>`, and `SglIdentity.Version`),
read into `storage.ServerInfo.SglID` / `SglVersion`. They are provenance only: the gateway
never compares them (the join-time SGL check is the game server's). An entry written by a
pod that predates them has neither field and reads back with both empty, never an error.
Writers always pass both script arguments, as empty strings when unknown.

`engine_contract` is the engine contract version `MAJOR.MINOR` the writing game server
implements (C# `GameServer.Content.EngineContract.Version`), read into
`storage.ServerInfo.EngineContract`. The register script writes it as `ARGV[13]`, and the
C# writer always passes that argument. An entry written by a pod that predates the field
reads back with it empty, never an error.

`Register` is a single Lua check-and-set (`testdata/multigame/register.lua`, byte-identical
to the Go and C# copies): if `servers:id:{id}` exists and its `game_id` (absent = default)
differs from the caller's, it returns 0 and writes nothing, surfaced as `ErrGameMismatch`;
otherwise it does `HSET` of the eleven fields, `PEXPIRE` and `SADD` to the game's map index.
The script spans two keys in different hash slots, so the registry needs a standalone Redis
(or a Sentinel-managed primary); it does not work on Redis Cluster (`docs/DESIGN.md`).
`FindByMapID` reads `servers:map:{map_id}` as before; `FindByGameAndMapID` reads the game's
index, skips entries whose `game_id` names another game and prunes expired ids the same way.
`UpdatePlayerCount` and its script are unchanged.

### Usage

```go
client := redisstore.NewRedisClient(cfg.RedisAddr, cfg.RedisPassword)

sessions := redisstore.NewSessionStoreWithClient(client)
registry := redisstore.NewServerRegistryWithClient(client, constants.ServerHeartbeatTTL)
events   := redisstore.NewEventStreamWithClient(client, "gateway", podName)

// game server: heartbeat faster than the TTL or the entry disappears
go func() {
    t := time.NewTicker(constants.ServerHeartbeatTTL / 3)
    for range t.C {
        if err := registry.Heartbeat(ctx, serverID); errors.Is(err, storage.ErrNotFound) {
            _ = registry.Register(ctx, info) // re-register after an outage
        }
    }
}()

_ = events.Subscribe(ctx, "world", func(e storage.Event) { handle(e) }) // ACK after handler returns
```

## `storage/pgstore` — PostgreSQL implementations (game state DB)

Import path: `github.com/duycuong/rpg-mmo/shared/storage/pgstore`.
Own package for the same reason as `redisstore`: modules that stay in-memory
never pull in `pgx`. Targets the **game state** PostgreSQL instance, which is
separate from the Nakama meta DB.

```go
// PostgresPlayerStore implements storage.PlayerStore.
func NewPlayerStore(ctx context.Context, dsn string) (*PostgresPlayerStore, error) // connects + pings
func NewPlayerStoreWithPool(pool *pgxpool.Pool) *PostgresPlayerStore              // shared pool / tests
func (s *PostgresPlayerStore) Migrate(ctx context.Context) error                  // idempotent DDL
func (s *PostgresPlayerStore) SavePlayer(ctx context.Context, state *storage.PlayerState) error
func (s *PostgresPlayerStore) LoadPlayer(ctx context.Context, userID string) (*storage.PlayerState, error)
func (s *PostgresPlayerStore) DeletePlayer(ctx context.Context, userID string) error
func (s *PostgresPlayerStore) Ping(ctx context.Context) error
func (s *PostgresPlayerStore) Pool() *pgxpool.Pool
func (s *PostgresPlayerStore) Close()

func SchemaSQL() string // the embedded migration SQL
```

Semantics:

- `SavePlayer` is an **upsert** (`ON CONFLICT (user_id) DO UPDATE`), so the
  gameserver's batch saver never needs an existence check. `updated_at` is set
  to `now()` on every write.
- `LoadPlayer` returns an error wrapping `storage.ErrNotFound` when the row is
  missing — test with `errors.Is(err, storage.ErrNotFound)`.
- `DeletePlayer` on a missing row is a no-op (matches `MemoryPlayerStore`).
- `NewPlayerStore` pings before returning: a bad DSN or a down database fails at
  boot, not on the first save. It does **not** migrate — call `Migrate`
  explicitly.
- `Close()` shuts the pool down only when the store created it.

### Schema (`player_states`)

| Column | Type | Note |
|--------|------|------|
| `user_id` | `text` | primary key |
| `map_id` | `text` | indexed (`player_states_map_id_idx`) |
| `x`, `y` | `real` | matches `PlayerState.X/Y` (`float32`) |
| `hp`, `max_hp` | `integer` | |
| `updated_at` | `timestamptz` | set by the store on every write |

The DDL lives in `storage/pgstore/schema.sql` (embedded via `go:embed`) with a
byte-identical copy at `backend/deploy/db/init-gamestate.sql` mounted into the
`postgres-game` container's `/docker-entrypoint-initdb.d/`. A test asserts the
two files do not drift.

### Usage

```go
store, err := pgstore.NewPlayerStore(ctx, cfg.GameDBURL)
if err != nil { return fmt.Errorf("game db: %w", err) }
defer store.Close()
if err := store.Migrate(ctx); err != nil { return err }

var players storage.PlayerStore = store
```

## `transport` — listen/dial for the two framed hops

Listen/dial abstraction for the two framed hops a client opens. The wire codec in
`shared/messages` is a 4-byte length prefix over an `io.Reader`/`io.Writer`, so
it works on any `net.Conn`; this package only decides which `net.Conn` each hop
gets, and that answer is fixed per hop:

| Hop | Kind | Notes |
|-----|------|-------|
| Client → Gateway (auth + redirect) | `tcp` (`KindTCP`) | optionally wrapped in TLS by the gateway (ADR-23). **Never** a gameplay transport |
| Client → Game server (gameplay) | `kcp` (`KindKCP` = `Gameplay`) | KCP over UDP, the **only** gameplay transport (ADR-32). No fallback to TCP |

Client → Nakama (meta) is HTTP/RPC and does not go through this package;
Nakama's WebSocket is not used for gameplay.

| Function | Signature | Notes |
|----------|-----------|-------|
| `Gameplay` | `= "kcp"` | the transport every game server registers, the gateway announces in `EnterWorldResponse.Transport`, and the only value a gameplay dialer accepts |
| `ValidateGameplay` | `ValidateGameplay(kind string) error` | `nil` only for `kcp` (any case). Empty, `tcp` and unknown values wrap `ErrNotGameplayTransport` |
| `DialGameplay` | `DialGameplay(advertised, addr string, timeout time.Duration, opts ...Option) (net.Conn, error)` | dial a game server. `advertised` is `EnterWorldResponse.Transport`; anything but `kcp` is refused before a packet is sent — no fallback |
| `Listen` | `Listen(kind, addr string, opts ...Option) (net.Listener, error)` | `kind` is `"kcp"` or `"tcp"`; empty is an error |
| `Dial` | `Dial(kind, addr string, timeout time.Duration, opts ...Option) (net.Conn, error)` | `timeout` bounds the TCP handshake only |
| `WithKey` | `WithKey(key string) Option` | pre-shared KCP encryption key; `""` = plaintext |
| `WithLogger` | `WithLogger(*slog.Logger) Option` | logger for the unencrypted-listener warning |
| `Encrypted` | `Encrypted(opts ...Option) bool` | whether a given option set encrypts |
| `DeriveKey` | `DeriveKey(key string) ([]byte, error)` | 32-byte AES-256 key; validate config at start-up |
| `KeyEnvVar` | `= "TRANSPORT_KEY"` | env var name |
| `Normalize` | `Normalize(kind string) string` | lowercases and trims; `""` stays `""` (no longer mapped to `tcp`) |
| `Validate` | `Validate(kind string) error` | `tcp`/`kcp` are valid; `""` is an **error** |
| `Kinds` | `Kinds() []string` | `["kcp", "tcp"]` (`tcp` for the gateway hop only) |

```go
ln, err := transport.Listen(transport.KindTCP, ":8000")          // gateway hop
conn, err := transport.DialGameplay(resp.Transport, resp.ServerAddr,
    2*time.Second, transport.WithKey(os.Getenv(transport.KeyEnvVar))) // gameplay hop

// Encrypted (both peers need the SAME key):
ln, err := transport.Listen("kcp", ":9000", transport.WithKey(os.Getenv("TRANSPORT_KEY")))
conn, err := transport.Dial("kcp", addr, 2*time.Second, transport.WithKey(key))
```

`opts` is variadic, so every pre-existing call site compiles unchanged.

### KCP encryption (`TRANSPORT_KEY`)

`WithKey` installs kcp-go's AES-256 `BlockCrypt`, which encrypts **every UDP
datagram** below the KCP ARQ — including the datagrams carrying the join token.

Key formats accepted by `DeriveKey`:

| Input | Handling |
|-------|----------|
| 64 hex chars (`openssl rand -hex 32`) | decoded verbatim as 32 raw bytes — **recommended** |
| anything else | HKDF-SHA256 stretched to 32 bytes (spreads the entropy it has; it cannot create entropy a short passphrase lacks) |
| `""` / whitespace only | plaintext; a KCP **listener logs a WARN** on every start |

There is no negotiation and no downgrade path, so the failure mode is
fail-closed and silent: a peer with the wrong key (or no key) produces
datagrams that decrypt to noise and are dropped as malformed KCP segments —
no session is ever established and no error is returned. Verified by
`TestKCPEncryptionRoundtrip`, which covers matching-key success and all three
mismatch cases (encrypted↔plaintext both ways, and two different keys).

TCP ignores the key entirely; the gateway hop uses TLS instead (ADR-23). The
key is a game-server and client setting; the gateway warns if it is set there.
Authenticated confidentiality on the gameplay hop is the sealed session, not
this key.

KCP is `github.com/xtaci/kcp-go/v5` with a game profile applied to every
session (exported as constants so callers can log/inspect them):

| Constant | Value | Meaning |
|----------|-------|---------|
| `KCPNoDelay` / `KCPInterval` / `KCPResend` / `KCPNoCongestion` | `1 / 10 / 2 / 1` | kcp-go "turbo" profile |
| `KCPSendWindow` / `KCPRecvWindow` | `128 / 128` | packets in flight per direction |
| `KCPMTU` | `1350` | stays under common path MTUs |
| `KCPDataShards` / `KCPParityShards` | `0 / 0` | FEC disabled |
| `KCPSocketBuffer` | 4 MiB | shared UDP socket buffer |

Sessions also get `SetStreamMode(true)`, `SetWriteDelay(false)` and
`SetACKNoDelay(true)`. Rationale in `shared/docs/DESIGN.md`.

**Behaviour difference callers must know:** KCP runs over UDP and has no
connection handshake, so `Dial("kcp", deadAddr, …)` *succeeds*. Liveness only
surfaces as a read timeout on the first application reply. Equally, a dropped
KCP client is invisible until the reconnect hold expires — well-behaved clients
send `MsgDisconnect` first.

## `config`

| Field | Env | Default |
|-------|-----|---------|
| `GameDBURL` | `GAME_DB_URL` | *(empty)* — empty means "no PostgreSQL configured"; services fall back to their in-memory store |
| `JWTSecret` | `JWT_SECRET` | `dev-secret-change-me` — client auth token. Comma-separated list to rotate (`new,old`) |
| `JoinTokenSecret` | `JOIN_TOKEN_SECRET` | *(empty)* — gateway→gameserver join token. Empty means "reuse `JWT_SECRET`" (with a start-up warning) |
| `TransportKey` | `TRANSPORT_KEY` | *(empty)* — pre-shared KCP encryption key for the gameplay hop, 32-byte hex recommended. Empty = plaintext |
| `GatewayConnRatePerMin` | `GATEWAY_CONN_RATE_PER_MIN` | `10` — accepted connections/min per source IP (`0` disables) |
| `GatewayConnBurst` | `GATEWAY_CONN_BURST` | `10` |
| `GatewayMsgRatePerSec` | `GATEWAY_MSG_RATE_PER_SEC` | `60` — inbound frames/s per connection (`0` disables) |
| `GatewayMsgBurst` | `GATEWAY_MSG_BURST` | `120` |

There is no transport field: `GatewayTransport` / `GameServerTransport` were
removed when gameplay became KCP-only. The gateway hop is always TCP and the
gameplay hop always KCP. (The gateway refuses `GATEWAY_TRANSPORT` other than
`tcp`; the C# game server refuses `GAMESERVER_TRANSPORT` other than unset/`kcp`.)

`Config.EffectiveJoinTokenSecret() (spec string, sharedWithAuth bool)` resolves
the join-token secret and reports whether the `JWT_SECRET` fallback was taken,
so each service emits the "secrets are not split" warning exactly once.

Example: `postgres://game:localdev@localhost:5433/gamestate?sslmode=disable`
(the `postgres-game` service in `backend/deploy/docker-compose.yml`).

## `constants`

`ServerHeartbeatTTL` (15s) is now wired: it is the default liveness window of
`redisstore.ServerRegistry`. `EventStreamPrefix` (`events:`) is now wired as the
Redis Streams key prefix.

`DefaultGameID` (`"cuvara"`, ADR-33) is the existing game's identity. It is a wire
contract, not configuration, declared once here and once in C#
(`GameServer.Games.GameId.DefaultGameId`). `GameOrDefault(id)` returns `DefaultGameID` for
`""` and any other id unchanged (no trimming, no validation): absent means the default game.

```go
const DefaultGameID = "cuvara"
func GameOrDefault(id string) string
```

## `gameid` — identity formats (ADR-33 Terms)

```go
func ValidGameID(id string) bool         // ^[a-z][a-z0-9]{1,23}$
func ValidMapID(id string) bool          // ^[A-Za-z0-9_-]{1,64}$
func IsDefaultGame(game string) bool     // "" or constants.DefaultGameID
func ValidServerID(game, id string) bool // game-qualified server id
```

| Id | Rule | Notes |
|---|---|---|
| Game id | `^[a-z][a-z0-9]{1,23}$`: 2-24 ASCII bytes, a lowercase letter first, then lowercase letters or digits | No `-`, `_`, `:`, `/`, `.`, uppercase, whitespace or non-ASCII |
| Map id | `^[A-Za-z0-9_-]{1,64}$`: 1-64 ASCII bytes | No `:` or `/`, so a map id can sit inside a game-qualified key |
| Server id, default game (`game` is `""` or `"cuvara"`) | Any non-empty id | Preserves every id accepted today (`gs-...`, pod names) |
| Server id, other game | `<game>-` then a non-empty suffix; `game` must itself be a valid game id | Suffix otherwise unrestricted. For game `foo`: `foo-1` passes; `foo-`, `foo`, `gs-1` and `foobar-1` (another game's prefix) are refused |

The checks are byte-wise ASCII, not regex engines: a trailing newline is not an end anchor
and non-ASCII letters or digits are refused. The C# twins are in `GameServer.Games.GameId`
(`IsValidGameId`, `IsValidMapId`, `IsDefaultGame`, `IsValidServerId`).

**One fixture, two languages.** `testdata/multigame/identity.json` holds `default_game_id`
and every game id, map id and (game, server id) case with its expected verdict.
`gameid.TestIdentityFixtureParity` (Go) and
`GameIdTests.SharedFixture_MatchesConstantsAndValidators` (C#) both read it, so the two
constants and the three validators cannot drift. Add a case there, not to one language's
table only.

## `messages` — wire protocol

Length-prefixed envelopes over any ordered stream. Two encodings, one framing.

```
[4-byte big-endian length][body]
```

The body is either legacy JSON (`{"type":N,"payload":{…}}`) or the Protobuf
`Envelope` generated from [`shared/proto/wire.proto`](../proto/wire.proto).
**Which one is detected from the first body byte** — JSON starts with `{`
(`0x7B`), Protobuf starts with `0x08` — so no negotiation or version field is
needed. See [DESIGN.md](DESIGN.md#protobuf-on-the-wire-with-json-detected-by-its-first-byte-2026-08-07).

### Types

```go
type Encoding uint8
const (
    EncodingJSON  Encoding = iota // legacy, still the default
    EncodingProto
)

type Envelope struct {
    Type    MsgType
    Payload []byte   // already-serialized inner message, encoded per Enc
    Enc     Encoding // transport metadata; never itself serialized
}
```

### Encoding

```go
env, err := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgInput,
    messages.InputMessage{Tick: 1, MoveX: 1})
frame, err := messages.Encode(env)          // adds the 4-byte length prefix
body,  err := messages.EncodeBody(env)      // without the prefix
```

`NewEnvelope(msgType, payload)` is retained and always produces JSON, so
pre-existing callers keep their exact behaviour.

### Decoding

```go
env, err := messages.Decode(conn)      // reads one frame, detects the encoding
env, err := messages.DecodeBody(body)  // when the body is already in hand

var snap messages.SnapshotMessage
err = env.UnmarshalPayload(&snap)      // decodes using env.Enc
```

`UnmarshalPayload` is a **method on Envelope**, not a free function: the encoding
travels with the bytes, so a payload cannot be decoded with the wrong one.

### Replying in the peer's encoding

A server must never choose an encoding — it answers in whatever it was addressed
in, which is what allows independent deploys and mixed-version fleets:

```go
resp, err := env.Reply(messages.MsgAuthResp, messages.AuthResponse{OK: true})
```

The gateway wraps this as `ClientConn.Reply`, latching the encoding of the first
frame decoded on the connection; the C# game server does the same via
`Connection.Encoding`.

### Helpers

| Function | Purpose |
|---|---|
| `SniffEncoding(body) Encoding` | Classify a body without decoding it |
| `ParseEncoding(s) (Encoding, error)` | `"json"` / `"proto"` for flags and env |
| `Encoding.String()` | `"json"` / `"proto"` |

### Regenerating

```bash
cd backend/shared/proto && ./generate.sh   # needs protoc + protoc-gen-go
```

Generated code for **both** languages is committed, so neither CI nor a fresh
clone needs `protoc`. Run this only when `wire.proto` changes.

