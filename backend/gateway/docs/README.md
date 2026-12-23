# Gateway Module

Custom Go binary — the entry point for Unity clients. Stateless (all state lives in
the configured stores), horizontally scalable.

The gateway always listens on **TCP** (optionally TLS, ADR-23) with the
4-byte length-prefixed Protobuf/JSON framing from `shared/messages`. There is no
transport choice on the gateway: realtime **gameplay is KCP/UDP only** (ADR-32)
and runs between the client and the game server, never through this process.

| Hop | Transport | Purpose |
|-----|-----------|---------|
| Client → Nakama | HTTP/RPC | Meta: login, `gateway_token` RPC, economy. Nakama's WebSocket is not used for gameplay |
| Client → Gateway | TCP (+ optional TLS) | Auth + redirect only: `MsgAuth`, `MsgEnterWorld` → `{ServerAddr, JoinToken, Transport="kcp"}` |
| Client → Game server | KCP over UDP | Gameplay (join, input, snapshots). No TCP fallback |

**The gateway is a redirector, not a proxy.** It answers "who am I?" and "which
server serves this map?", then gets out of the way — the client opens a second,
direct connection to the game server. No gameplay traffic transits this process.
Rationale and tradeoffs: `backend/docs/ARCHITECTURE-DECISIONS.md`, ADR-3.

## Architecture

```
Unity Client --[TCP/TLS]--> Gateway          (auth, map assignment)
     |                         |
     |                         +--> SessionStore   (memory | Redis)
     |                         +--> ServerRegistry (memory | Redis)
     |                         +--> EventStream    (memory | Redis Streams)
     |
     |   returns {ServerAddr, JoinToken}; client then dials the server itself:
     |
     +---[KCP/UDP]----------> Game Server (C# .NET 10)   <-- gameplay lives here
```

## Features

| Feature | Description | Status |
|---------|-------------|--------|
| TCP listener | Length-prefixed Protobuf/JSON envelopes, optional TLS. Gameplay is not carried here (KCP/UDP to the game server) | ✅ |
| Session Manager | Local JWT verify, create / validate / refresh / destroy | ✅ |
| Server Registry | Live servers per map, capacity-checked pick: least-loaded normally, **lowest `ServerID`** when a map has more than one live server (ADR-2 violated — #203) | ✅ |
| Map Assignment | `MsgEnterWorld` → server addr + 30s join token | ✅ |
| Event Relay | Consumes the cross-server event stream (log-only sink — see DESIGN.md) | 🟡 |
| Moderation | Ban check at `MsgAuth` (`banned` / `moderation_unavailable`) and live eviction of banned or kicked users from Nakama's event feed (ADR-37). On when `NAKAMA_URL` and `NAKAMA_HTTP_KEY` are set | ✅ |
| Allocator | Agones allocation when a map has **no** live server (a full map is refused, never given a second instance — ADR-2) | ⬜ stub |
| Dungeon transfer | Party → dungeon instance; a matchmaker match (`party_id` = `m:<match id>`, ADR-37) → one instance per match | ⬜ stub |

## Run

```bash
# In-memory backend (default — single process, dev/tests)
go run ./cmd/gateway/ --addr=:8000

# Redis backend (multi-instance; shared sessions, registry, event stream)
REDIS_ADDR=127.0.0.1:6379 go run ./cmd/gateway/
# or explicitly
go run ./cmd/gateway/ --backend=redis --instance-id=gw-1
```

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--addr` | `GATEWAY_ADDR` (`:8000`) | Listen address; overrides the env value |
| `--tenant-scope` | `GATEWAY_TENANT_SCOPE` (empty, unscoped) | Comma-separated game ids this gateway may allocate for; flag overrides env, including an explicit empty flag. Invalid scope or any `GAMES` entry outside a configured scope is fatal |
| `--backend` | auto (see below) | `memory` or `redis` |
| `--instance-id` | hostname | Consumer name inside the `gateway` event-stream consumer group |
| `--nakama-url` | `NAKAMA_URL` (unset) | Nakama base URL for two server-to-server calls made with `NAKAMA_HTTP_KEY`: party membership (`party_get`) or matchmaker match membership (`match_get`, a `party_id` of the form `m:<match id>`, ADR-37) at dungeon entry, and moderation (ban check at `MsgAuth`, ban/kick feed poll). Unset disables both; map play is unaffected. An `https` URL needs `NAKAMA_TLS_PIN` (PEM of Nakama's certificate); a pin on a plaintext URL is fatal. See [Moderation](#moderation-adr-37) |
| `--allocator` | `ALLOCATOR` (`none`) | `none` or `agones` — allocate a GameServer when **no** live server serves a map. A map whose servers are all full is refused, not expanded |
| `--allocator-namespace` | `rpg-realtime` | Namespace holding the Agones fleets |
| `--allocator-fleet-map` | `map-servers-dotnet-dev` | Fleet used for map allocations. Must name a fleet that exists — the allocator does not validate it, so a wrong value fails at the first allocation, not at start-up |
| `--allocator-fleet-dungeon` | *(none)* | Fleet used for dungeon allocations. No default: no dungeon fleet is deployed, so a dungeon allocation fails immediately with `no fleet configured for allocation kind` instead of a Kubernetes 404 |
| `--allocation-wait-timeout` | `ALLOCATION_WAIT_TIMEOUT` (`15s`) | How long to wait for an allocated pod to register itself before failing the join as retryable (`server is starting, retry shortly`). **Hard ceiling 20s** (`pongTimeout - pingInterval`): the wait blocks the connection's read loop, which is what records `MsgPong`, so a larger value lets the heartbeat disconnect the client mid-allocation — the gateway refuses to start above it |
| `--allocation-poll-interval` | `ALLOCATION_POLL_INTERVAL` (`250ms`) | Registry re-check interval during that wait |
| `--slot-reservation-ttl` | `30s` (`constants.JoinTokenTTL`) | Redis pending map slots; must be positive and at most 30s. Memory wiring keeps the coordinator nil |
| `--allocator-kubeconfig` | in-cluster → `$KUBECONFIG` → `~/.kube/config` | Credential source for the allocation API |
| `--tls-cert` / `--tls-key` | `GATEWAY_TLS_CERT` / `GATEWAY_TLS_KEY` (empty) | PEM paths making the gateway **terminate TLS itself** (ADR-23). Both empty = plaintext, the default. **Exactly one set is a startup error**, never a fall back to plaintext |
| `--join-token-secret` | `JOIN_TOKEN_SECRET` (**required**, no fallback) | HS256 secret for gateway→gameserver join tokens (default game). Comma-separated to rotate. Unset is **fatal** at startup. Sharing any key with `JWT_SECRET` or another game's join secret is **fatal** (see `JOIN_TOKEN_SECRET_<GAME>`) |
| `--conn-rate-per-min` | `GATEWAY_CONN_RATE_PER_MIN` (`10`) | Accepted connections per minute per source IP. `0` disables |
| `--msg-rate-per-sec` | `GATEWAY_MSG_RATE_PER_SEC` (`60`) | Inbound frames per second per connection. `0` disables |
| `--require-sgl-id` | `GATEWAY_REQUIRE_SGL_ID` (`false`) | Refuse an EnterWorld whose client sends no `sgl_id` / `engine_contract` (`sgl_version_mismatch` / `engine_contract_mismatch`). Default `false` admits legacy clients. Flag overrides env, including an explicit `--require-sgl-id=false`; an env value that is not a boolean is fatal. Turn on only after `gateway_sgl_compat_total{outcome="not_checked"}` has gone flat (see `DESIGN.md` "SGL compatibility at EnterWorld") |
| `--sgl-mismatch` | `GATEWAY_SGL_MISMATCH` (`refuse`) | What an SGL id or engine contract mismatch does at EnterWorld: `refuse` (terminal error to the client) or `warn` (admit, log one warn line, count `mismatch_warned`) for a rollout. Case-sensitive; any other value is fatal. The policy is logged at startup |

**Removed transport settings.** `--transport` / `GATEWAY_TRANSPORT`,
`--allocator-transport` / `ALLOCATOR_TRANSPORT` and `--transport-key` no longer
exist. A stale environment is handled at startup:

| Setting | Behaviour |
|---------|-----------|
| `GATEWAY_TRANSPORT=kcp` (or any value but `tcp`) | **Fatal**: the gateway hop is TCP; gameplay KCP is not configured on the gateway |
| `GATEWAY_TRANSPORT=tcp` | WARN "obsolete and ignored" — delete it |
| `ALLOCATOR_TRANSPORT` (any value) | WARN "obsolete and ignored" — game servers register their own transport, always `kcp` |
| `TRANSPORT_KEY` set on the gateway | WARN "does nothing" — the key belongs to the game servers and clients (KCP) |

### Agones allocator

```bash
# Out of cluster (uses ~/.kube/config), against the dev fleets:
go run ./cmd/gateway/ --addr=:8000 \
  --allocator=agones --allocator-namespace=rpg-realtime \
  --allocator-fleet-map=map-servers-dotnet-dev
```

`MsgEnterWorld` for an unserved map POSTs a `GameServerAllocation`
(`allocation.agones.dev/v1`) and answers with the allocated `address:port`; the join
token's `sid` is the allocated GameServer name, which the pod also registers as
(`POD_NAME` → `--server-id`). An exhausted fleet answers `UnAllocated` and surfaces as
`registry.ErrNoCapacity`. In-cluster the gateway's ServiceAccount needs
`create` on `gameserverallocations.allocation.agones.dev` in that namespace.
The flags above configure the default game (`cuvara`). Every other game in `GAMES`
allocates from its own fleets in its own namespace (`ALLOCATOR_FLEET_MAP_<GAME>`,
`ALLOCATOR_FLEET_DUNGEON_<GAME>`, `ALLOCATOR_NAMESPACE_<GAME>` defaulting to
`<namespace>-<game>`; see Configuration), so the ServiceAccount needs the same `create`
in each of those namespaces.
See `docs/API.md` for the wire flow and `docs/DESIGN.md` for the rationale.

### Security

Two shared secrets plus the listener certificate, each with a dev-friendly
default that is logged loudly:

```bash
# Production shape:
export JWT_SECRET="$(openssl rand -hex 32)"          # Nakama -> client -> gateway
export JOIN_TOKEN_SECRET="$(openssl rand -hex 32)"   # gateway -> game server
# GATEWAY_TLS_CERT / GATEWAY_TLS_KEY                 # TLS on this hop (below)
```

`TRANSPORT_KEY` (the KCP datagram key) is a **game-server and client** setting,
not a gateway one; the gateway warns if it is set here.

**Secret rotation.** `JWT_SECRET` and `JOIN_TOKEN_SECRET` accept a
comma-separated list. The first entry signs, every entry verifies:

```bash
export JWT_SECRET="new-secret,old-secret"   # 1. deploy — nobody is logged out
# 2. wait out the longest live token TTL (SessionTTL / JoinTokenTTL)
export JWT_SECRET="new-secret"              # 3. deploy — old tokens now rejected
```

Every key stays in its own keyring during a rotation too. A retired auth key must
never be recycled into a join keyring (or one game's join key into another's): the
gateway refuses to start when any key appears in two of `JWT_SECRET`,
`JOIN_TOKEN_SECRET` and the `JOIN_TOKEN_SECRET_<GAME>` settings, and logs
`refusing to start: a key is shared across keyrings` with the settings and games
involved, never the key.

**Rate limiting.** Per-IP on accepts and per-connection on frames, both token
buckets. A connection that trips the message limit receives one
`{"ok":false,"error":"rate limited"}` frame and is then closed. Rejections
increment `gateway_rate_limited_total{reason}`. Both limiters are per process:
N replicas admit N x the limit (ADR-8).

**Game-server assignment requires KCP.** A registry entry whose `transport` is
not `kcp` (empty, `tcp`, unknown — a stale or pre-migration server) is refused
before a join token is minted; the client receives the error
`server_transport_unsupported` and the gateway logs the server id. There is no
fallback. `EnterWorldResponse.Transport` is therefore always `kcp`.

### Gateway-hop TLS (ADR-23)

**What it is for.** The gateway hop carries the client's auth token. A byte tap
measured that token crossing it in the clear, with a **one-hour lifetime and no
single-use guard** — capturing it wins an hour of minting join tokens on demand.
That is the most valuable credential on either realtime hop, and it was recorded
nowhere before the measurement.

```bash
# dev certificate
openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
  -subj "/CN=localhost" -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
  -keyout gateway-key.pem -out gateway-cert.pem

GATEWAY_TLS_CERT=$PWD/gateway-cert.pem GATEWAY_TLS_KEY=$PWD/gateway-key.pem \
  go run ./cmd/gateway/ --addr=:8000
```

The boot line changes from `encrypted=false authenticated=false cipher=none` to
`tls=true encrypted=true authenticated=true cipher=tls`, and
`gateway_transport_authenticated{cipher="tls"}` goes to 1. TLS is the only
configuration that makes `authenticated` true on this hop. (The gameplay hop's
optional `TRANSPORT_KEY` is AES-256-CFB with a CRC32, and a CRC is not a MAC;
authenticated confidentiality there is the sealed session.)

**Terminated in this process, not at an edge.** TLS terminated *in front of* the
gateway is confidential to the terminator and plaintext from there on. On the
single-node k3d dev and staging boxes the terminator and the gateway are the same
host, so an edge-terminated deployment there buys nothing while reporting itself
encrypted. An external terminator still composes and can be put in front later —
but then this listener is plaintext and `tls=false` is the honest answer, which is
what it reports.

**There is no plaintext fallback.** A listener with a certificate serves TLS only
and closes a plaintext client. "Accept both and sniff byte 0" is a downgrade
attack with a friendly name, and it is a tempting mistake here because the gateway
*does* sniff byte 0 to tell JSON from protobuf.

⚠️ **It is off on every deploy path and cannot be turned on yet.** The Unity
client speaks raw TCP to the gateway; with no fallback by design, enabling this
today refuses every player. The client needs TLS on the gateway connection,
verified in an IL2CPP *player* build with certificate validation ON.

⚠️ **It does not cover the hop that mints the token.** The client obtains its auth
token from Nakama's `gateway_token` RPC over **plain HTTP**, and that hop also
carries a **two-hour reusable Nakama session token** which mints fresh auth tokens
on demand. It is the higher-value half, it is plaintext in every environment, and
these two variables do nothing for it — front Nakama with TLS separately. The boot
posture line says this out loud rather than leaving it to be inferred.

### Backend selection

Resolved in this order: `--backend` → `GATEWAY_BACKEND` → `redis` when `REDIS_ADDR` is
exported → `memory`. (`shared/config` always defaults `RedisAddr` to `localhost:6379`, so
only an *explicitly exported* `REDIS_ADDR` opts into Redis.)

| Backend | Sessions | Registry | Events |
|---------|----------|----------|--------|
| `memory` | `storage.MemorySessionStore` | `storage.MemoryServerRegistry` | `storage.MemoryEventStream` |
| `redis` | `redisstore.SessionStore` | `redisstore.ServerRegistry` (heartbeat TTL) | `redisstore.EventStream` (consumer group + ACK) |

All Redis stores and the allocation coordinator share one client/pool. Redis
wiring enables cross-replica map allocation leases, per-player assignment
leases, and atomic pending-slot capacity checks. A retry reuses its reserved
server and gets a fresh join token. Full maps are refused without allocating
another server (ADR-2). Memory wiring leaves the coordinator nil and retains
in-process single-flight. See [API.md](API.md) and [RUNBOOK.md](RUNBOOK.md).

## Configuration

| Env | Default | Used for |
|-----|---------|----------|
| `GATEWAY_ADDR` | `:8000` | Listen address |
| `GATEWAY_TENANT_SCOPE` | *(empty, unscoped)* | Allocation boundary as comma-separated game ids, validated like `GAMES`; `--tenant-scope` overrides. Every `GAMES` entry must belong to a configured scope or startup fails. An unlabeled server belongs only to `cuvara` (ADR-33) |
| `JWT_SECRET` | `dev-secret-change-me` | Client auth-token verification (shared with Nakama). Comma-separated list to rotate: `new,old` — first signs, all verify |
| `JOIN_TOKEN_SECRET` | *(none; **required**)* | Join-token signing for the default game (shared with gameserver-dotnet). Also rotatable. There is no fallback to `JWT_SECRET`: unset (and no `--join-token-secret`) is **fatal** at startup. Any of its keys also being a key of `JWT_SECRET` or of a `JOIN_TOKEN_SECRET_<GAME>` is **fatal** at startup (MG-02) |
| `GAMES` | *(empty → `cuvara` only)* | Games this gateway admits (ADR-33), comma-separated, mirroring Nakama's `GAMES`. Each entry must be a valid game id (`gameid.ValidGameID`); an invalid or empty entry is **fatal** at startup. A client token whose `gid` (absent = `cuvara`) is not listed is refused at auth with `game not configured`. EnterWorld is routed per (game, map); a listed non-default game also needs `JOIN_TOKEN_SECRET_<GAME>` below, or its EnterWorld is refused with `game not routable` |
| `JOIN_TOKEN_SECRET_<GAME>` | *(none)* | Join-token signing for non-default game `<game>` (`<GAME>` = id upper-cased), comma-separated to rotate. No fallback to `JOIN_TOKEN_SECRET` or `JWT_SECRET`; unset = that game is not routable (startup warning naming the setting). Give the same value to that game's servers. **The gateway refuses to start** (exit 1) when any of its keys, rotation entries included, is also a key of `JWT_SECRET` or of another game's join secret (`cuvara`'s included). Keys are compared one by one after the same split and trim as the keyring parser, so `JWT_SECRET=auth-new,auth-old` next to `JOIN_TOKEN_SECRET_EMBER=join-ember, auth-old` is refused. The error names the games and settings, never a key. Why fatal: that game's servers hold the secret, so a shared auth key lets a compromised pod mint auth tokens for any user and game, and a shared join key lets it mint the other game's join tokens (MG-02). A missing or unparseable setting still only warns and leaves that game unroutable |
| `JWT_SECRET_FILE`, `JOIN_TOKEN_SECRET_FILE`, `JOIN_TOKEN_SECRET_<GAME>_FILE` | *(unset)* | File-backed forms of the corresponding secrets. The gateway reads the file at startup, strips exactly one trailing LF (and its preceding CR), and refuses an unreadable or empty file. Setting both a secret variable and its `_FILE` form is fatal; errors contain variable names and the file path, never secret contents |
| `ALLOCATOR_FLEET_MAP_<GAME>` / `ALLOCATOR_FLEET_DUNGEON_<GAME>` | *(none)* | Agones fleets for non-default game `<game>` (ADR-33 D7); `cuvara` keeps `ALLOCATOR_FLEET_MAP` / `ALLOCATOR_FLEET_DUNGEON`. Unset = that kind fails with `ErrKindNotConfigured` naming the game and setting. Only with `--allocator=agones` |
| `ALLOCATOR_NAMESPACE_<GAME>` | `<ALLOCATOR_NAMESPACE>-<game>` | Namespace holding that game's fleets (ADR-33 D7). Allocated GameServer names must start with `<game>-` |
| `GATEWAY_TLS_CERT` / `GATEWAY_TLS_KEY` | *(empty)* | TLS on the gateway listener (ADR-23). Both empty = plaintext. Setting one is fatal |
| `NAKAMA_URL` / `NAKAMA_HTTP_KEY` / `NAKAMA_TLS_PIN` | *(unset)* | Nakama server-to-server channel (dungeon party check, matchmaker match entry via `match_get`, and moderation; match entry needs the same three settings as party entry). URL unset, or key empty, disables moderation with a startup WARN (`moderation check disabled`): banned players are then **not** refused and live sessions are **not** evicted. The key also accepts `NAKAMA_HTTP_KEY_FILE` |
| `GATEWAY_MODERATION_FAIL` | `open` | What a login does when the ban check gets no answer: `open` admits it, `closed` refuses it with `moderation_unavailable`. Any other value is **fatal** at startup |
| `GATEWAY_MODERATION_POLL` | `5s` | Poll interval of the ban/kick event feed. Must be a positive duration; invalid is **fatal** |
| `GATEWAY_MODERATION_TIMEOUT` | `1s` | Deadline of the ban check at `MsgAuth`. Must be a positive duration; invalid is **fatal**. It adds to login latency whenever Nakama is slow |
| `GATEWAY_CONN_RATE_PER_MIN` | `10` | Per-IP connection rate limit (`0` disables) |
| `GATEWAY_CONN_BURST` | `10` | Per-IP burst |
| `GATEWAY_MSG_RATE_PER_SEC` | `60` | Per-connection inbound message rate (`0` disables) |
| `GATEWAY_MSG_BURST` | `120` | Per-connection burst |
| `GATEWAY_TRANSPORT` / `ALLOCATOR_TRANSPORT` | *(removed)* | See "Removed transport settings" above: `GATEWAY_TRANSPORT` other than `tcp` is fatal, the rest warn and are ignored |
| `REDIS_ADDR` | `localhost:6379` | Redis endpoint (also the auto backend switch) |
| `REDIS_PASSWORD` | — | Redis auth |
| `GATEWAY_BACKEND` | — | `memory` \| `redis` |
| `LOG_LEVEL` | `info` | slog level |

Secret values also accept these file-backed forms: `REDIS_PASSWORD_FILE`,
`NAKAMA_HTTP_KEY_FILE`, and `TRANSPORT_KEY_FILE`. They use the same rules as
the `*_FILE` rows above: read at startup, strip exactly one trailing LF (and a
preceding CR), reject unreadable or empty files, and reject setting both forms.

See `shared/config` for the full list.

## Logging

Structured JSON on stdout (`shared/logger`, slog). `LOG_LEVEL` selects the
level; the default is `info`.

**One client session produces three info lines** — that is the whole budget,
and it is deliberate. The gateway is not in the gameplay data path (ADR-3), so
every event worth a line happens once per *session*, not once per message:

```json
{"level":"INFO","msg":"auth ok","conn":1,"user":"85330f00-…","ip":"127.0.0.1","dur_ms":2}
{"level":"INFO","msg":"enter world assigned","conn":1,"user":"85330f00-…","map":"map_01","server":"gs-dotnet-map_01","server_addr":"127.0.0.1:9200","transport":"kcp","dur_ms":0}
{"level":"INFO","msg":"client disconnected","conn":1,"user":"85330f00-…","ip":"127.0.0.1","dur_ms":6}
```

`conn` is a process-local connection number, not a durable id. Its only job is
correlation: `grep '"conn":1'` returns one session's complete history,
including the debug lines.

| Event | Level | Frequency |
|-------|-------|-----------|
| `client connected` | debug | per TCP accept — anyone who can open a socket can mint it |
| `auth ok` | info | once per session |
| `auth failed` | warn (error for `reason=session_store`) | **first per connection**, then debug |
| `enter world assigned` | info | once per session |
| `enter world failed` | warn / error | once per attempt |
| `enter world refused: sgl compatibility` | warn | once per refused attempt, instead of `enter world failed`; names `reason`, `client_sgl_id`, `client_engine_contract` (capped at 128 bytes), `server_id`, `server_sgl_id`, `server_engine_contract` |
| `enter world admitted despite sgl mismatch (warn mode)` | warn | once per admission under `--sgl-mismatch=warn`, same fields |
| `duplicate login detected`, `client evicted`, `published session supersede` | info | once per eviction |
| `session expired` | info | once per session (the identity is cleared with it) |
| `client disconnect` / `client disconnected` | info when the connection had a session, else debug | once per session |
| `unexpected message type` | warn | **first per connection**, then debug |
| ping / pong | *not logged at all* | per message |

Two rules produce that table:

- **Nothing a client can repeat gets a line.** Heartbeats are the only frame a
  connected client repeats, and at 200 clients on a 10s interval that is 20
  frames a second; they are silent. The two rejection lines a client *could*
  drive on demand — a socket looping bad tokens, or one sending gameplay frames
  to the gateway — are latched to the first occurrence per connection, because
  the message limiter's 60 frames/s default still permits 60 lines a second
  from a single socket.
- **Nothing an unauthenticated peer does reaches info.** A connect-and-say-
  nothing scanner is debug-only; a client only earns info lines by presenting a
  frame that verifies.

**Credentials are never logged.** Not the client JWT, not the issued join
token, not the signing secrets. Both tokens are bearer credentials: a log line
holding one is a log line that can be replayed into a session. Auth failures
carry a `reason` and the verifier's error (which says *why* a token was
rejected without quoting it) instead. `TestLogNeverContainsCredentials` scans
the log of a full handshake for all three and fails on a substring match.

User ids *are* logged, consistently with the game server, which prints them on
join — following one player across the two hops depends on it.

## Metrics

A second listener (separate from the realtime port) serves Prometheus metrics
and the health endpoints:

```bash
go run ./cmd/gateway/ --addr=:8000 --metrics-addr=:9102   # default is :9102
curl localhost:9102/metrics
curl localhost:9102/healthz     # 200 "ok" while the process is alive
curl localhost:9102/readyz      # 200 "ready", or 503 "not ready: redis"
```

`METRICS_ADDR` is the env equivalent; `off`, `none` or an explicitly empty
`METRICS_ADDR` disables the listener.

| Metric | Type | Labels |
|--------|------|--------|
| `gateway_connections_active` | gauge | — |
| `gateway_auth_total` | counter | `game`, `result=ok\|fail` |
| `gateway_enter_world_total` | counter | `game`, `result=ok\|fail` |
| `gateway_allocations_total` | counter | `game`, `result=ok\|fail` |
| `gateway_allocation_lock_contention_total` | counter | `game`, `kind=map\|player` |
| `gateway_allocation_lease_lost_total` | counter | `game`, `kind=map\|player` |
| `gateway_allocation_retries_total` | counter | `game`, `reason=reservation_reused\|lock_wait` |
| `gateway_slot_reservations_total` | counter | `game`, `result=ok\|existing\|full\|error` |
| `gateway_relay_events_total` | counter | — |
| `gateway_rate_limited_total` | counter | `reason=connection\|message` |
| `gateway_transport_encrypted` | gauge | `transport`, `cipher` | 1 when packets leave the gateway as ciphertext, 0 when cleartext. **0 is the default** (the listener is `tcp`, which has no packet encryption; only TLS sets it to 1). A gauge, not a counter, so it is present when it reads 0 — a security question must never be answered by a missing field |
| `gateway_transport_authenticated` | gauge | `transport`, `cipher` | 1 when tampering with a packet in flight is detectable. 1 only with gateway TLS (`cipher="tls"`); plaintext TCP is 0. Separate from `transport_encrypted` so encryption cannot be read as integrity |
| `gateway_redis_up` | gauge | — |
| `gateway_relay_up` | gauge | — |
| `gateway_session_checks_total` | counter | `game`, `result=ok\|expired\|store_error` |
| `gateway_stream_group_loss_total` | counter | — |
| `gateway_kick_publish_total` | counter | `result=ok\|fail` |
| `gateway_moderation_checks_total` | counter | `result=ok\|banned\|error_open\|error_closed` |
| `gateway_moderation_check_duration_seconds` | histogram | — |
| `gateway_moderation_polls_total` | counter | `scope=game\|account`, `result=ok\|error` |
| `gateway_moderation_evictions_total` | counter | `kind=ban\|kick`, `path=local\|game_server` |
| `gateway_auth_duration_seconds` | histogram | `result=ok\|malformed_request\|protocol_version_mismatch\|invalid_token\|game_not_configured\|session_store\|banned\|moderation_unavailable` |
| `gateway_session_setup_duration_seconds` | histogram | `result=ok\|not_authenticated\|malformed_request\|invalid_map_id\|game_not_routable\|character_mismatch\|no_assignment\|sgl_mismatch` |
| `gateway_sgl_compat_total` | counter | `outcome=match\|not_checked\|mismatch_refused\|mismatch_warned` — one per EnterWorld that reached an SGL compatibility decision, all four zero-primed. `not_checked` going flat is the evidence for `--require-sgl-id`; `mismatch_warned` under `--sgl-mismatch=warn` is what refuse mode would refuse |

**Latency histograms (READINESS-GATES G6).** `gateway_auth_duration_seconds` measures
`MsgAuth` received to `MsgAuthResp` sent. Read the auth p99 gate as
`histogram_quantile(0.99, sum by (le) (rate(gateway_auth_duration_seconds_bucket{result="ok"}[5m])))`.
`gateway_session_setup_duration_seconds` measures `MsgAuth` received to the first
`MsgEnterWorldResp` after it. It includes client think time between the two messages and
the registry/allocation wait, so it is not a pure server cost. Neither carries a `game`
label. No value has been measured yet.

**The `game` label (ADR-33)** is set from the verified `gid` claim only, mapped
through `GAMES`: a configured game reports its id, anything else reports `other`.
`other` therefore covers both an unconfigured game and every failure that happens
before a token verified (malformed request, protocol refusal, invalid token,
`game_not_configured`, EnterWorld before auth); a client cannot mint label values.
Each configured game is zero-primed for every result, `other` is not.
`gateway_enter_world_total` and `gateway_allocations_total` record the game the
request was routed for; `gateway_allocations_total` counts map **and** dungeon
allocations. Queries that select on `result` alone, and
`sum by (result)`, keep working; only an exact-label-set match needs `game`.

`gateway_kick_publish_total` counts duplicate-login supersede events published to
the `events:kick` stream (ADR-20). A `fail` is a duplicate login whose old
game-server connection will NOT be kicked — the new login proceeds regardless —
so `rate(gateway_kick_publish_total{result="fail"}[5m]) > 0` is alert-worthy.

### Moderation (ADR-37)

With `NAKAMA_URL` and `NAKAMA_HTTP_KEY` set the gateway enforces Nakama's bans:

- **At login.** `MsgAuth` calls Nakama's `moderation_check` after the game check
  and before the session is claimed. A banned user is refused with
  `AuthResponse.Error = "banned"`. If Nakama does not answer within
  `GATEWAY_MODERATION_TIMEOUT`, `GATEWAY_MODERATION_FAIL` decides: `open` admits
  (default), `closed` refuses with `moderation_unavailable`.
- **While connected.** A poller reads Nakama's `moderation_events` every
  `GATEWAY_MODERATION_POLL`. A ban or kick closes the user's socket here
  (`MsgKick` + `MsgDisconnect`, reason `account_banned` or `moderator_kick`) and
  publishes one `session_superseded` on `events:kick` so the game server drops the
  user's KCP connection.
- **Restarts.** Poller cursors live in the session store under the gateway's
  instance id. Set a **stable `--instance-id`** (a StatefulSet pod name, not a
  random pod name) so a restart resumes where it stopped instead of starting at
  the newest event.

Startup logs `moderation enabled` with the fail policy, timeout and poll interval,
or a WARN `moderation check disabled` naming the missing setting. The gateway
refuses to start on an invalid `GATEWAY_MODERATION_*` value. Design:
`DESIGN.md` (2026-12-22); client handling: `API.md` (Moderation).

### Liveness vs readiness

**`/healthz` is liveness and never checks a dependency. `/readyz` is readiness
and does.** Point the k8s `livenessProbe` at `/healthz` and the
`readinessProbe` at `/readyz`; do not swap them.

With the Redis backend, `gateway_redis_up` is refreshed immediately at startup
and every 15 seconds by an in-process PING probe, and on each `/readyz` request.
Each periodic check uses the Redis default dial timeout (2 seconds), so an
outage is reflected by the next probe result (up to one interval plus the check
timeout). Compose monitoring needs no `/readyz` traffic to keep the gauge fresh.
The probe logs only changes in sampled health: Warn on loss, Info on recovery.
Shutdown cancels the probe and waits for it before closing the Redis client.
The memory backend has no Redis check or periodic probe; its gauge stays at 0.

Kubernetes restarts a container that fails liveness, but only takes it out of
service on a readiness failure. If Redis gated liveness, a single Redis outage
would fail liveness on every gateway pod simultaneously and trigger a
fleet-wide rolling restart — dropping the connections of players whose
gameplay never touches Redis (the gateway is not in the gameplay data path,
ADR-3) and hitting a recovering Redis with a reconnect storm. A restart cannot
fix a sick dependency. Readiness is the correct lever: stop routing *new*
logins to a gateway that cannot reach Redis, leave the process and its existing
connections alone.

`/readyz` returns only the *names* of failing checks (`not ready: redis`), never
the underlying error text, which carries internal addresses.

### Degraded operation

The gateway is designed to survive Redis being unavailable rather than
crash-loop:

| Redis state | Gateway behaviour |
|-------------|-------------------|
| Down at boot | Listener still binds and serves. The event relay retries in the background (1s → 30s backoff) and attaches when Redis returns. `gateway_relay_up` is 0 meanwhile |
| Blips while running | Live players are **not** de-authenticated. A store error is distinguished from an expired session and fails open; `gateway_session_checks_total{result="store_error"}` increments |
| Wiped / restored | The event-stream consumer group is re-created automatically on `NOGROUP`; `gateway_stream_group_loss_total` increments |

Alerting starting points: `gateway_redis_up == 0`, `gateway_relay_up == 0` for
more than a few minutes, any increase in `gateway_stream_group_loss_total`, and
a rising `rate(gateway_session_checks_total{result="store_error"}[5m])`.

Scraped by the dev stack in `backend/deploy` (`make monitoring-up`) — see
`backend/deploy/docs/MONITORING.md`.

## Test

```bash
go test ./...          # memory + miniredis-backed paths
go vet ./...
```

## Dependencies

- `github.com/duycuong/rpg-mmo/shared`
- `github.com/redis/go-redis/v9` (via `shared/storage/redisstore`)
- `github.com/alicebob/miniredis/v2` (tests)
- `github.com/xtaci/kcp-go/v5` (via `shared/transport`; the gateway listener itself is TCP)
