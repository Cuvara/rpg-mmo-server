# Gateway API — Wire Protocol

All frames are `shared/messages.Envelope` (`{type, payload}`) with a 4-byte big-endian
length prefix, 1 MB max frame. Message ids are defined in `shared/messages/messages.go`.

### Encoding: Protobuf or JSON, detected per frame

The envelope body is **either** Protobuf (default) **or** legacy JSON, and the
receiver tells them apart from the **first body byte** — no negotiation, no
version field, no extra round trip:

| First byte | Encoding | Why it cannot collide |
|---|---|---|
| `0x08` | Protobuf | proto3 always emits field 1 (`type`), which is ≥ 1 for every real message |
| `0x7B` (`{`) | JSON | a JSON object always opens with `{` |

The gateway **never chooses** an encoding. `ClientConn.enc` is latched from the
first frame decoded on the connection and every reply goes back in that same
encoding (`cc.Reply`, never `messages.NewEnvelope`). That is what lets a Protobuf
gateway keep serving a JSON client, and lets gateway, game server and Unity
client be upgraded in any order. See `shared/docs/DESIGN.md`.

Decoding fails closed: `type == 0` is rejected in both branches. Without that
guard a body starting `0x12` parses as a well-formed Envelope carrying only
field 2 — a silent half-parse rather than an error.

> One deliberate exception: the duplicate-login kick built in `kickLocalUser`
> uses `messages.NewEnvelope` (JSON) because it is constructed off the victim
> connection's read-loop goroutine, and `enc` may only be read from that
> goroutine.

## Handshake

All of these frames travel on the client → gateway hop, which is **TCP**
(optionally TLS, ADR-23). The gameplay hop that follows is client → game server
over **KCP/UDP only** (ADR-32); the gateway never carries it.

```
1. Client → Gateway  MsgAuth          AuthRequest{Token}          (JWT from Nakama)
2. Gateway → Client  MsgAuthResp      AuthResponse{OK, UserID}
3. Client → Gateway  MsgEnterWorld    EnterWorldRequest{MapID, SglID, EngineContract}
4. Gateway → Client  MsgEnterWorldResp EnterWorldResponse{ServerAddr, JoinToken, Transport, SessionKey, ServerSglID, ServerEngineContract}
5. Client → Gateway  MsgDisconnect    (no payload)                (optional, graceful)
```

### `SessionKey` — the per-session key for the gameplay hop

32 bytes, or empty when the gateway has no join-token secret to derive one from.
**Protobuf only**: the legacy JSON encoding does not carry this field, so a JSON
client gets no key and cannot be encrypted.

It replaces a single pre-shared key that was identical in every client binary and
every server — extract it once and you decrypted everyone, for ever. This one is
per join.

**The game server is never sent it.** Both ends derive the same value:

```
session_key = HKDF-SHA256(ikm  = JOIN_TOKEN_SECRET,
                          salt = join token's `jti` claim,
                          info = "cuvara/session-key/v1",
                          L    = 32)
```

The game server holds the secret and reads `jti` out of the token it already
verifies, so nothing carrying the key crosses the gameplay hop. The client cannot
derive it — it has no secret — which is the only reason this field exists.

**Clients must not log it, echo it in an error, or display it.** The Go and C#
implementations wrap it in a type that renders as `[redacted session key]`
through every string, logging and JSON path, and a test asserts the serialised
`/status` payload contains no key material.

> **Limitation, and it is not a footnote.** This field carries the key in the
> clear, and the gateway hop is plaintext TCP unless gateway TLS (ADR-23) is
> configured. So in the default configuration an eavesdropper on
> the gateway hop reads the key and can decrypt that session. Per-session keys
> turn *"compromise one binary, decrypt everyone for ever"* into *"eavesdrop the
> gateway hop, decrypt one session"* — a real improvement, and **not** the
> end-to-end confidentiality the name suggests. Closing it requires encrypting
> the gateway hop as well; see ADR-21 and `backend/docs/ROADMAP-SECURITY.md`.

Nothing consumes the key yet: the AEAD that will use it is a separate change.

`Transport` names the realtime transport the **target game server** speaks,
copied from that server's registry entry. It is **always `"kcp"`**: gameplay is
KCP over UDP only. The gateway refuses to assign a server whose registry entry
says anything else — empty (a stale or hand-written entry), `"tcp"` (a server
from before the KCP-only migration) or unknown — and answers
`server_transport_unsupported` without minting a join token. The empty string no
longer means TCP anywhere. A client must treat any value other than `kcp`
(case-insensitive) as a connection failure naming the value, and must never fall
back to TCP; the TCP stack it used to reach the gateway is not a gameplay
transport.

## Messages handled by the gateway

| Id | Message | Precondition | Behavior |
|----|---------|--------------|----------|
| 1 | `MsgAuth` | none — the only frame accepted without a session | Verify JWT locally (`session.VerifyClientJWT`, shared secret, no Nakama call), admit the token's game (`gid`, absent = `cuvara`) through `GAMES`, atomically claim the session with a new owner token (TTL=1h), kick the previous login, and verify ownership before replying `MsgAuthResp{OK}`. Keys stay `session:{user_id}` for `cuvara`, `session:{game}:{user_id}` otherwise. Invalid token/payload returns `MsgAuthResp{OK:false, Error}`; an unconfigured game returns `game not configured` without session access. When moderation is enabled (`NAKAMA_URL` and `NAKAMA_HTTP_KEY` set), the gateway also asks Nakama whether the user is banned, **after** the game check and **before** the session claim: a banned user gets `MsgAuthResp{OK:false, Error:"banned"}`, and, only with `GATEWAY_MODERATION_FAIL=closed` and no answer from Nakama, `Error:"moderation_unavailable"`. See [Moderation](#moderation-adr-37) |
| 3 | `MsgEnterWorld` | live session | Validate `MapID` (also the dungeon content id when `PartyID` is set) against `^[A-Za-z0-9_-]{1,64}$` → require a join keyring for the session's game → least-loaded live server for **(game, `MapID`)** with `PlayerCount < Capacity`; a map with **no** live server may be allocated from that game's fleet (waited for), a map whose servers are all full is refused → 30s join token (`sid` claim = server id, `gid` for a non-default game), minted last with that game's join secret → `MsgEnterWorldResp`. The game is the session's verified `gid` (absent = `cuvara`); the request never names it (ADR-33). Before the token, the client's `sgl_id` / `engine_contract` are checked against the chosen server; the lookup prefers a compatible server and refuses only when none is (see [SGL compatibility at EnterWorld](#sgl-compatibility-at-enterworld-added-2026-12-22)) |
| 9 | `MsgDisconnect` | live session | Destroy the session record, half-close the socket |
| 11 | `MsgPing` | **none — handled before the session check** | Reply `MsgPong{Timestamp echoed, ServerTime}` |
| 12 | `MsgPong` | **none — handled before the session check** | Refresh the connection's liveness timer; on an authenticated connection also re-arm the session TTL (at most once per minute, store errors fail open) |
| other | — | live session | Logged and ignored |

**Heartbeat frames bypass session enforcement on purpose.** They are dispatched
in `handleMessage` *before* `checkSession`: a `MsgPong` that keeps the connection
alive must not be rejected because a Redis blip made the session lookup fail, and
a ping carries no session semantics at all. They are still subject to the inbound
frame limiter, which runs first.

**Heartbeats are session activity** (#231). A `MsgPong` on an authenticated
connection re-arms the session TTL (`refreshSessionOnPong`), so a client that
keeps the gateway socket open sending only heartbeats — the recommended shape —
never has its session expire under the live connection. The refresh is bounded
to once per `sessionRefreshInterval` (**1 min**) per connection so a 10 s
heartbeat cadence does not translate into a store write per pong, and a store
error fails open exactly like `checkSession`: the refresh is skipped, the
connection is untouched, and nothing is sent. A confirmed successor instead
causes the standard duplicate-login eviction. An unauthenticated pong refreshes
nothing.

The gateway pings on its own initiative every **10 s** (`pingInterval`) and closes
any connection that has not produced a `MsgPong` within **30 s** (`pongTimeout`).
The game server uses the same two values, so a client can run one heartbeat
implementation against both hops.

### Eviction: `MsgKick` + `MsgDisconnect`, in that order

When the gateway evicts a connection it sends **two** frames carrying the **same**
reason string, then half-closes:

```
Gateway → Client  MsgKick(15)        KickMessage{reason}        typed eviction signal
Gateway → Client  MsgDisconnect(9)   DisconnectMessage{reason}  legacy frame, same reason
                  <FIN>
```

Both are sent because they address different clients, not because they carry
different information. `MsgKick` is the typed signal; `MsgDisconnect` is what
every client written before `MsgKick` was wired up already acts on, and such a
client silently ignores an unknown type 15. Sending only `MsgKick` would strand
them on a socket that simply stops answering.

**Client contract**: a client that understands `MsgKick` takes the reason from it
and MUST treat the `MsgDisconnect` that follows as *the same eviction*, not a
second event — otherwise it reports the disconnect twice. A client that does not
understand `MsgKick` ignores it and behaves exactly as before. The order is
therefore part of the contract, not an implementation detail.

| Reason | Emitted when |
|---|---|
| `duplicate_login` | The same user authenticated **in the same game** on another connection. The old gateway socket is evicted locally or through `events:gateway_kick` (`gateway_superseded`), guarded by `old_session_token` (legacy events use jti). A session that entered a world also emits the unchanged `session_superseded` on `events:kick` so the game server can evict the old gameplay connection by jti. A login to another game does not supersede this game's session (ADR-33) |
| `account_banned` | A moderation **ban** event reached this gateway (game ban or account-wide ban, ADR-37) for a user connected here. Sent as `MsgKick` + `MsgDisconnect`. The user cannot log in again until the ban ends or is lifted |
| `moderator_kick` | A moderation **kick** event (an operator removed the user from the game) reached this gateway. Same two frames. The user may log in again at once: a kick is not a ban |

**Game-server kick payload** (`server.SessionSupersededEvent`, JSON,
`events:kick`): `{game_id, user_id, server_id, jti, old_gateway, new_gateway}`.
It is unchanged and published only when the old session has a server and join
token jti. `game_id` is always written, `cuvara` included; a consumer reads an
absent `game_id` as `cuvara` (events from a pre-ADR-33 gateway).

**Gateway kick payload** (`events:gateway_kick`, `gateway_superseded`): the
same fields plus `old_session_token`, the old session's fencing token. Every
login replacing a remote owner publishes it, including before EnterWorld when
`server_id` and `jti` are empty. Only the matching login socket is closed;
events from legacy gateways without a token retain the non-empty jti guard.
The wire protocol and the two-frame eviction sequence above are unchanged.

`wire.proto` names further reasons (`server_shutdown`, `session_expired`,
`rate_limited`) as an intended vocabulary. **The gateway does not emit them
today**: shutdown closes sockets without a frame, an expired session replies
`MsgAuthResp{error:"session expired"}` on the *next* frame rather than pushing
anything, and the frame limiter replies `MsgAuthResp{error:"rate limited"}`.
Treat the table above as the complete current set; a client should handle an
unrecognised reason by disconnecting and surfacing a generic message.

Both frames are JSON regardless of the connection's latched encoding — eviction
runs on the *evicting* connection's goroutine, and `ClientConn.enc` may only be
read from the evicted connection's own `ReadLoop`. A Protobuf client must
therefore accept a JSON eviction frame, which the first-byte sniff already
handles transparently.

## Session enforcement (added 2026-08-04)

Every frame except `MsgAuth`, `MsgPing` and `MsgPong` goes through `checkSession`:

1. Connection must be past `StateConnected` and carry a `UserID`; otherwise
   `not authenticated`.
2. `SessionStore.Get` on the connection's game-scoped key (`session:{user_id}` for
   `cuvara`, `session:{game}:{user_id}` otherwise) must return a live session; otherwise the
   connection is demoted to `StateConnected` and the client gets `session expired`.
   **Only `storage.ErrNotFound` counts as "gone".** A store *failure* (Redis
   unreachable, timeout) is a different condition and fails open: the connection
   stays authenticated and the frame is processed. See "Store failures" below.
3. A different `owner_token` evicts the socket with `duplicate_login`.
   Otherwise `RefreshIfOwner` re-arms the TTL without extending a successor's
   record. Pong-driven refresh checks ownership at most once per minute, so
   an idle socket converges even if its gateway kick signal was missed.

Cleanup uses `DeleteIfOwner`; EnterWorld uses `SetIfOwner` and sends no
`EnterWorldResp` when superseded during assignment. Store failures retain the
existing fail-open behavior. A login atomically replaces any old record,
without waiting for the old gateway to respond, so a crashed owner cannot
block it. The existing session key and sliding one-hour TTL are unchanged.

### Store failures vs expiry (changed 2026-08-06)

These were previously conflated, so a Redis blip told every online player
`session expired` and forced a full re-login. They are now distinct:

| Condition | Client sees | Connection state |
|-----------|-------------|------------------|
| Session record absent (`storage.ErrNotFound`) | `session expired` | demoted to `StateConnected` |
| Store unreachable / timeout | *nothing* — the frame is processed normally | unchanged, stays authenticated |

Failing open is deliberate: the client already proved possession of a valid JWT
at `MsgAuth`, so the residual risk is that an explicitly destroyed session keeps
working for the duration of the outage — strictly better than disconnecting the
entire player base because a dependency restarted. Store failures increment
`gateway_session_checks_total{result="store_error"}`.

Error replies reuse the response type of the request: `MsgEnterWorldResp{Error}` for
`MsgEnterWorld`, `MsgAuthResp{OK:false, Error}` otherwise.

**Error strings are a closed set.** Internal error text is never forwarded to a
client — it embeds internal hostnames, private IPs and ports. Anything not
classified below is reported as `internal error` and logged server-side.

| Error string | Meaning |
|--------------|---------|
| `invalid auth request` | payload did not decode |
| `invalid token` | JWT signature/expiry rejected |
| `game not configured` | the token verified but its game (`gid`, absent = `cuvara`) is not in this gateway's `GAMES` (log reason `game_not_configured`). **Terminal** for this deployment — a retry presents the same claim |
| `session creation failed` | session store write failed |
| `not authenticated` | frame sent before a successful `MsgAuth` |
| `session expired` | session record gone (TTL, explicit disconnect, evicted elsewhere) |
| `invalid enter world request` | `MsgEnterWorld` payload did not decode |
| `invalid map id` | `map_id` (or the dungeon content id in the same field) is empty, longer than 64 bytes or contains a character outside `A-Z a-z 0-9 _ -` (log reason `invalid_map_id`). Checked before any lookup, party check or allocation. **Terminal** — the same request fails the same way |
| `game not routable` | the session's game is admitted by `GAMES` but this gateway has no join-token secret for it (`JOIN_TOKEN_SECRET_<GAME>` unset, blank or unparseable; log reason `game_not_routable`). Checked before any lookup. **Terminal until an operator sets the secret** |
| `no server available for map` | the map's live server(s) are full, or the map has no server and allocation failed for a reason other than an exhausted fleet. **Do not retry** — retrying cannot create capacity, and ADR-2 forbids adding a second server to a full map |
| `all servers busy, retry shortly` | the map has no live server and the allocation API answered `UnAllocated`: every GameServer in the fleet is taken and none is `Ready` at this instant (`registry.ErrNoCapacity`). **Retryable** — retry after a few seconds. Distinct from `no server available for map`: nothing here is full, the fleet is momentarily empty and the Fleet controller is already bringing a replacement to `Ready` (5.38s measured on k3d, ADR-18) |
| `server is starting, retry shortly` | an allocation is (or was) under way for this map but no address exists yet: the allocated pod had not registered itself when the wait window expired, or the handler's own `server.EnterWorldBudget` (18s) ran out while the allocation was still in flight — the allocation keeps running detached either way. **Retryable** — retry after a few seconds. Distinct from `all servers busy, retry shortly`, where no server was allocated at all |
| `map is not available` | no fleet or server in this deployment hosts the requested `map_id` **for the session's game**: the pod that answered the allocation serves a different map (its fleet's `GAMESERVER_MAP_ID`) or belongs to another game, the registry index returned a server for another map or another game, or a party's cached dungeon instance belongs to another game (that mapping is released). **Terminal — do not retry**: retrying cannot change which map a fleet serves, and every retry costs a GameServer Agones never un-allocates. Distinct from `no server available for map`, which means the map exists but is full |
| `server_transport_unsupported` | the selected game server's registry entry does not advertise `kcp` (empty, `tcp` or unknown — a stale or misconfigured deployment). Logged with the server id; no join token is minted. **Terminal until an operator fixes the deployment** — a retry lands on the same entry |
| `sgl_version_mismatch` | the client's `sgl_id` differs from the `sgl_id` of every live server that could take it (or the client sent none and the gateway runs with `--require-sgl-id`). Sent only when servers exist and **none** is compatible. See [SGL compatibility at EnterWorld](#sgl-compatibility-at-enterworld-added-2026-12-22). **Terminal — the client must update**: a retry meets the same fleet |
| `engine_contract_mismatch` | the SGL ids are compatible but the client's `engine_contract` is not: the MAJOR differs, the client's MINOR is ahead of the server's, either value is malformed, or the client sent none under `--require-sgl-id`. Same conditions and handling as `sgl_version_mismatch`. **Terminal — the client must update** |
| `not implemented` | the requested transfer mode is unimplemented (e.g. dungeon) |
| `internal error` | anything else — store failure, allocator failure, token signing failure |
| `rate limited` | connection tripped the inbound frame limiter |

> Changed 2026-08-06: `MsgEnterWorld` previously replied with the raw wrapped
> error (`assign map: find servers: dial tcp 10.0.1.7:6379: ...`). Clients that
> string-matched on `assign map: ...` must switch to the values above.

### Entering a matchmaker match instance (ADR-37 decision 5)

A party that Nakama's matchmaker made enters its dungeon through the same
`MsgEnterWorld` frame as a storage party. There is **no wire change**:
`EnterWorldRequest.party_id` carries `m:<match id>` instead of a storage party id,
`map_id` carries the content id the match was made for, and `wire.proto` and the
protocol version are unchanged. Storage party ids never contain `:`, so the prefix is
unambiguous. A bare `m:` names no match: the gateway refuses it as an unknown match
and never reads it as a storage party id.

How the gateway resolves it (a match is read through Nakama's server-to-server
`match_get` RPC, with `NAKAMA_URL` / `NAKAMA_HTTP_KEY` / `NAKAMA_TLS_PIN` as for
`party_get`):

1. The session's game and the bare match id (prefix stripped) go to `match_get`.
2. The caller must be one of the match's `members` (every matched party expanded).
3. The match's `content` must equal the requested `map_id`.
4. The match's `expires_at` must be in the future by the gateway's own clock.
5. The first member to arrive allocates **one** dungeon instance keyed by the full
   `m:<match id>`; every other member is handed the same server address and gets
   their own join token. The instance index never mixes with storage parties.
   The match → instance mapping expires at the match's `expires_at` (floored at
   1s); the allocation claim keeps its default TTL, so it cannot lapse during a
   slow allocation and elect a second allocator.

The client sees only existing error strings (no new string, so no client change):

| Situation | Error string | Retry |
|-----------|--------------|-------|
| unknown match, a match of another game, bare `m:`; also a Nakama plugin with no `match_get` RPC (HTTP 404 / code 5) | `party does not exist` | No |
| match expired (Nakama code 9, or `expires_at` already past) | `party does not exist` | No |
| caller is not a member of the match | `not a member of that party` | No |
| member, but `map_id` is not the match's content | `not a member of that party` | No |
| Nakama or the network failed (internal error, timeout, undecodable reply) | `internal error` | Yes |

A non-member is refused before the content is compared, so a non-member never learns
which content a match is for. No allocation happens for any refusal above.

## SGL compatibility at EnterWorld (added 2026-12-22)

The gateway checks the client's build against the game server it would send the client
to, **before** it mints a join token. Design and rationale: `DESIGN.md`, section
"SGL compatibility at EnterWorld (2026-12-22)".

### Fields

| Message | Field (wire name) | Meaning |
|---------|-------------------|---------|
| `EnterWorldRequest` | `sgl_id` | The client's `Shared.GameLogic` content id (`SglIdentity.Id`, `sgl1-sha256:<hex>`). Empty = a client that predates the field |
| `EnterWorldRequest` | `engine_contract` | The client's engine contract, `MAJOR.MINOR` (`SglIdentity.EngineContract`). Empty = a client that predates the field |
| `EnterWorldResponse` | `server_sgl_id` | The `sgl_id` of the server named in this reply. Empty when that server's registry entry carries none |
| `EnterWorldResponse` | `server_engine_contract` | The `engine_contract` of that server. Empty when its registry entry carries none |

A client that sends one of the two request fields sends both. The game id is still not a
request field (ADR-33). The protocol version is unchanged and `wire.proto` field numbers
are additive, so an old client ignores the response fields and an old gateway ignores the
request fields.

### Rules

For one client and one candidate server, in this order:

1. **SGL id.** Client empty: not checked, or a mismatch under `--require-sgl-id`. Server
   empty: not checked. Both set: they must be equal strings, else `sgl_version_mismatch`.
2. **Engine contract** (evaluated only when the SGL id did not mismatch). Client empty:
   not checked, or `engine_contract_mismatch` under `--require-sgl-id`. A client value
   that is not `MAJOR.MINOR` (ASCII digits, one dot, 1 to 9 digits per part) is a
   mismatch, even when the server value is empty. Server empty: not checked. A server
   value that is not `MAJOR.MINOR` is a mismatch (compatibility cannot be proven).
   Both well formed: compatible when the MAJORs are equal and the **server MINOR is
   greater than or equal to the client MINOR**.
3. Both checks ran and passed: outcome `match`. Otherwise, with no mismatch: `not_checked`.

If both dimensions mismatch, the reply carries `sgl_version_mismatch`.

### Server selection

The gateway **prefers a compatible server**. Among the compatible servers of the map it
applies the usual rule (least-loaded, `ServerID` tie-break; the multi-server rule of
#203 is unchanged). It refuses with `sgl_version_mismatch` or `engine_contract_mismatch`
only when servers exist for the map and **none** is compatible. A compatible fleet that
is full is **not** a mismatch: the client gets `no server available for map`.

The same check runs on the server that an allocation produced (after the new pod
registers) and on the dungeon and party path, for an existing instance and a fresh one.
A refused client does not hold a slot reservation and gets no join token.

### Echo rule

| Reply | `server_sgl_id` / `server_engine_contract` |
|-------|--------------------------------------------|
| Refusal (`sgl_version_mismatch`, `engine_contract_mismatch`) | The values of the **best candidate** server (the one the usual selection rule would have picked among all servers of the map, preferring one with capacity). The client can show "server runs X, you run Y" |
| Success | The values of the **assigned** server, including when the client was admitted without a check |

Other errors do not set the fields.

### Flags and environment

Flag wins over env; an invalid value is a startup error.

| Flag | Env | Default | Meaning |
|------|-----|---------|---------|
| `--require-sgl-id` | `GATEWAY_REQUIRE_SGL_ID` | `false` | Treat an **empty** client `sgl_id` / `engine_contract` as a mismatch. Default `false` keeps legacy clients joining. An empty value on the **server** side is never a mismatch |
| `--sgl-mismatch` | `GATEWAY_SGL_MISMATCH` | `refuse` | `refuse`: a mismatch is refused with the typed error. `warn`: a mismatch is admitted, counted as `mismatch_warned` and logged; use it to roll the check out. Case-sensitive; any other value is a startup error |

Deploy manifests do not pass these flags yet; set them in the gateway's command line or
environment.

### Observability

Counter `gateway_sgl_compat_total{outcome}` counts each EnterWorld that reached a
compatibility decision, exactly once. Requests that fail earlier (not authenticated,
undecodable, invalid map id, game not routable) are not counted.

| `outcome` | Meaning |
|-----------|---------|
| `match` | both dimensions were checked and passed |
| `not_checked` | no mismatch, and at least one dimension had an empty side |
| `mismatch_refused` | refused with a typed error |
| `mismatch_warned` | a mismatch admitted under `--sgl-mismatch=warn` |

A refusal writes one `WARN` line `enter world refused: sgl compatibility` with `reason`,
`client_sgl_id`, `client_engine_contract`, `server_id`, `server_sgl_id`,
`server_engine_contract`, `game` and `map`. Client values are untrusted and are cut at 128
bytes in the log. A warned admission writes one `WARN` line with the same fields.

## Session teardown

A session record is destroyed when:

- the client sends `MsgDisconnect`, or
- the socket closes for any reason (`handleConn` defer), or
- its TTL lapses in the store.

This keeps a Redis-backed store from reporting ghost-online players after a drop.

## Join token

`transfer.GenerateJoinToken(userID, serverID, secret)` — HS256, TTL
`constants.JoinTokenTTL` (30s), claims `{sub: userID, sid: serverID, jti, cid?, gid?}`. The
game server verifies it as the first frame on its socket.

### Game (`gid`, ADR-33)

The join token's `gid` is **copied from the session's game** (the gateway token's verified
`gid`), never from the request (`GenerateJoinTokenCharacter(userID, serverID, characterID,
gameID, keys)`). For `cuvara` the claim is **omitted**, so a default-game join token has
exactly the claim set it had before ADR-33. Any other game's token carries `gid`.

Each game signs with **its own keyring** (`transfer.JoinKeyrings`): `cuvara` with
`JOIN_TOKEN_SECRET`, game `<g>` with `JOIN_TOKEN_SECRET_<G>` (upper-cased, same
comma-separated rotation format). There is no fallback to `JOIN_TOKEN_SECRET` or
`JWT_SECRET`; a game in `GAMES` without its secret is refused at EnterWorld with
`game not routable`. The secret must also be given to that game's servers. The game
server compares `gid` (absent meaning `cuvara`) with its own `GAMESERVER_GAME_ID`
after the `sid` check and refuses a mismatch with `Token is for a different game`
(ADR-33 leg 2); the distinct secret is defence in depth on top of that check. At
startup the gateway warns when a game's secret is missing (that game stays unroutable),
and **refuses to start** when any key of any join keyring, rotation entries included,
is also a key of `JWT_SECRET` or of another game's join keyring (`cuvara`'s included;
MG-02, `cmd/gateway/keyring_separation.go`). The token format and claim set are
unchanged by that check.

### Character (`cid`, ADR-31)

The join token's `cid` is **copied from the gateway (auth) token's `cid`**, which Nakama's
`gateway_token` set after checking the caller owns the character
(`transfer.GenerateJoinTokenCharacter`, `AssignMapCharacter`, `DungeonDeps.CharacterID`). The
gateway never takes the character from the request. An absent claim (every protocol 2 client)
mints no `cid`, i.e. the account's default character.

`EnterWorldRequest.character_id` is only a consistency check: if non-empty and different from
the auth token's `cid` (including "token has none"), EnterWorld is refused with
`error = "character_mismatch"` and no join token. The client must fetch a new gateway token
for the selected character and re-authenticate; retrying on the same connection cannot succeed.
Logged as `enter world failed reason=character_mismatch` with both ids.

Signed with **`JOIN_TOKEN_SECRET`**, not `JWT_SECRET` (added 2026-08-06). The
join secret is distributed to every game-server pod; the auth secret is not, so
sharing them made one compromised pod able to forge client auth tokens.

> **`JOIN_TOKEN_SECRET` is mandatory on both sides — there is no fallback.**
> The gateway refuses to start without it (`cmd/gateway/main.go`), and so does
> the C# game server (`Program.cs`, exit code 2). The gateway also refuses to
> start when any of its keys is a key of `JWT_SECRET`, compared key by key so a
> shared rotation entry counts (MG-02); a whole-value comparison with a warning,
> the earlier behaviour, missed `JWT_SECRET=new,old` next to a join keyring
> holding `old`.
>
> Corrected 2026-08-11: this section previously said an unset `JOIN_TOKEN_SECRET`
> falls back to `JWT_SECRET` "because `gameserver-dotnet` cannot read the new
> variable yet". Both claims are obsolete — the game server reads it
> (`GameServerHost` parses it into `_joinKeys`) and requires it. Following the old
> text now yields a gateway that will not boot, or, if only the gateway is given
> a distinct secret, a fleet where **every join fails signature verification**.

### Replay protection (`jti`)

`SignWithServer` attaches a unique `jti` claim **whenever `serverID` is non-empty**
— i.e. to every join token, and to no client auth token. The game server consumes
it exactly once through `JtiTracker.TryConsume` and rejects a token whose `jti` is
missing or already seen (`"Token already used"`).

So a join token is **single-use, single-server, 30-second**: `sid` must equal the
receiving server's own id (empty `sid` is rejected outright, no bypass), the `jti`
must be fresh, and the expiry bounds the window.

The tracker is **in-memory and per game-server process**, holding consumed ids for
60 s. Two consequences worth designing around: a restarted pod forgets the set
(harmless — the 30 s TTL is shorter than the gap), and the guard does not span
pods, which is why `sid` pinning carries the cross-pod half of the protection.

Both secrets accept a comma-separated rotation list; the keyring variants
(`GenerateJoinTokenKeyring`, `ValidateJoinTokenKeyring`, `AssignMapKeyring`)
take a pre-parsed `jwt.Keyring` so `EnterWorld` does no string splitting.

## Rate limiting (added 2026-08-06)

| Surface | Default | Key | On reject |
|---|---|---|---|
| Connection accept | 10/min, burst 10 | source IP | socket closed immediately, no frame |
| Inbound frame | 60/s, burst 120 | connection | one `MsgAuthResp{ok:false, error:"rate limited"}`, then a half-close (FIN) |

The message-limit disconnect is an orderly TCP half-close (`CloseWrite`), not a
hard close, so the error frame is guaranteed to reach the client — a hard close
with the flood still unread would make the kernel send RST and discard it.
Clients should therefore expect: error frame → EOF. `MsgDisconnect` is handled
the same way.

Both increment `gateway_rate_limited_total{reason="connection"|"message"}`.
`0` on either env var disables that limiter. Limits are per gateway process.

## Server allocation (added 2026-08-04)

`MsgEnterWorld` for a map that **no registered server hosts at all** triggers an
Agones allocation when the gateway runs with `--allocator=agones`:

```
MsgEnterWorld{map_id}
  -> registry.FindServer            # storage.ServerRegistry lookup, capacity filtered
  -> (map has ZERO live servers) AgonesAllocator.Allocate
       POST {apiserver}/apis/allocation.agones.dev/v1/namespaces/{ns}/gameserverallocations
       {"apiVersion":"allocation.agones.dev/v1","kind":"GameServerAllocation",
        "metadata":{"namespace":"rpg-realtime"},
        "spec":{"selectors":[{"matchLabels":{"agones.dev/fleet":"map-servers-dotnet-dev"}}],
                "scheduling":"Packed"}}
  <- status{state:"Allocated", gameServerName, address, ports:[{name:"game",port}]}
  -> poll registry for gameServerName until the POD registers itself
       (--allocation-wait-timeout, --allocation-poll-interval)
  -> MsgEnterWorldResp{server_addr, transport, join_token(sid = gameServerName)}
       # every field taken from the pod's OWN registry entry
```

Two rules govern this path.

**Allocation replaces an absent server; it never adds capacity to a full one**
(ADR-2, one live game server per `map_id`). If the map already has live servers
and every one is at capacity, `MsgEnterWorld` replies
`no server available for map` and **no allocation is requested**. Registering a
second server under one `map_id` would produce two disconnected copies of the
world with no handoff between them; refusing the join is a loud, bounded
failure, a silently split world is not. `FindServer` still logs a loud warning if
a map ever does resolve to more than one server — that is the detector for the
invariant being broken by some other means.

**The join token is minted last, from the pod's own registry entry.** An
allocation response only names the pod; the pod still has to start its NativeAOT
container, bind, report `Ready` to the SDK sidecar, learn its own address and
self-register. The gateway does **not** write that entry on the pod's behalf
(ADR-1: one writer per datum — and a gateway-written entry has nothing re-arming
its 15s TTL). It polls for the entry instead, and only then signs the token, so
the address and `transport` announced to the client are the ones the server
self-reported. Since join tokens are single-use, pinned to one `sid` and live
only `constants.JoinTokenTTL` (30s), minting earlier would burn the client's only
token on an address that is not answering. If the entry never appears the client
gets the retryable `server is starting, retry shortly` and **no** token.

**Allocation is single-flight per `(game, map_id)`.** Concurrent `MsgEnterWorld`
calls share one in-process detached allocation. On the Redis backend a fenced
`map:{game}:{map_id}` lease also elects one replica to allocate and wait for
self-registration. Other replicas poll the map index within
`--allocation-wait-timeout`, applying the same game, map and capacity checks;
timeout or coordinator failure returns `server is starting, retry shortly`.
The elected replica rechecks the registry under its lease before allocating.
The lease TTL is the allocator timeout plus the registration wait plus a 5s
margin; bounded work and fenced release prevent indefinite ownership after a
crash. The memory backend leaves the coordinator nil and keeps its original
in-process behaviour. Without single-flight the retry this API asks for is an amplifier — each
retry of `server is starting, retry shortly` would allocate another pod, only one
can ever win the `map_id` registration, and nothing deallocates the losers. A
failed allocation is never cached, so the next request is free to try again.

**Redis reserves map capacity before token issuance.** A 5s
`player:{game}:{user_id}` lease serializes assignments across replicas. A retry
reuses its live reservation when that server still serves the requested game
and map, even when the server now reports full, refreshes the reservation, and
mints a fresh token with the existing claim format. Contenders poll briefly
(at most 2s, bounded by the handler deadline), then refresh the winner's
reservation under the player lease. There is one live reservation per
`(game, user_id)`. A stale reservation is removed under that lease before a new
one is made. An atomic capacity check admits only when reported `player_count`
plus live pending reservations is below capacity; a full result returns
`no server available for map` and never asks the allocator for another server.
Token issuance failure releases a fresh reservation. Existing reservations are
kept on a failed retry. Dungeon assignment is unchanged.

`--slot-reservation-ttl` defaults to `constants.JoinTokenTTL` (30s); startup
requires `0 < ttl <= 30s`. The TTL bounds pending capacity after a gateway crash.
A shorter value releases abandoned slots sooner but also shortens the window
in which a delayed join is counted as pending; keep the default unless that
tradeoff is deliberate. A joined player may be counted in both the server's
heartbeat and the pending reservations until expiry, causing conservative
temporary refusals. Redis coordination errors fail closed for assignment.

**An exhausted fleet is retryable; every other allocator failure is not.** When
the allocation API answers `UnAllocated`, `AllocateServer` returns
`registry.ErrNoCapacity` and `MsgEnterWorld` replies `all servers busy, retry
shortly` rather than the terminal `no server available for map`. The split is
narrow on purpose. `UnAllocated` is a decoded 2xx body stating that **no**
GameServer was handed out, so the retry it invites costs one allocation POST and
leaks no pod — and the retry that finally succeeds usually costs not even that,
because a pod self-registers at startup *before* any allocation (ADR-18), so once
the replacement is `Ready` the next `MsgEnterWorld` resolves it straight from the
registry with no allocator call. Any other allocator failure — transport error,
non-2xx status, undecodable body — may have allocated a pod whose response was
lost, and since Agones has no un-allocate and this gateway has no `Deallocate`,
inviting a retry there is precisely how un-reclaimable pods accumulate. Those
keep the terminal message. Note what is **not** bounded: nothing caps how often a
client may retry `all servers busy`. That bound belongs to the client's backoff,
not the gateway — a gateway-side wait would convert a millisecond refusal into a
multi-second stall on the join path for a condition that may never clear, and the
`allocateOnce` single-flight already collapses concurrent retries for one map
into one allocation attempt. Issue #152.

**An allocated server must serve the map that was asked for.** Allocation targets
a **Fleet**, not a `map_id`: the request Agones receives is "give me a GameServer
of fleet X", and the pod it returns serves whatever its own fleet spec's
`GAMESERVER_MAP_ID` says. Nothing in the allocation request carries the requested
map. The wait that follows polls the registry by **`ServerID`**, so for a
single-map fleet asked to serve some other map it succeeds *instantly* — the pod
self-registered under its fleet map at boot — and returns an entry for the wrong
world. Until 2026-08-17 the gateway announced that entry: the client joined a
map it never asked for, with a valid join token, and every layer logged success.
The map on the entry is now compared with the requested one, and a mismatch is
refused with `map is not available` (`registry.ErrFleetMapMismatch`) — a
configuration fault, deliberately **not** a flavour of `ErrNoServerAvailable`,
because "grow the fleet" and "fix `GAMESERVER_MAP_ID`" are opposite operator
responses. The same comparison runs on the registry path: `FindByGameAndMapID` is
keyed by `(game, map_id)`, so an entry it returns for another map or another game
means the store's index is lying, and that is refused too rather than quietly
filtered.

**A proven mismatch is remembered, and it is the one cached failure.** Agones has
no un-allocate and this project has no `Deallocate`, so an `Allocated` GameServer
never returns to the pool. The single-flight above merges *concurrent* callers
only; a client retrying is sequential, and each sequential attempt found the map
still unregistered (the pod registered under the fleet's map, not the requested
one) and allocated another pod — an unbounded drain from one client politely
retrying a `map_id` that does not exist. The verdict is therefore cached for
`--allocation-mismatch-ttl` (default **60s**), bounding the cost to **one
GameServer per `map_id` per TTL**. This does not contradict "a failed allocation
is never cached": those failures are transient (Redis blip, momentarily exhausted
fleet) and resolve by themselves, so caching one would poison a map that is about
to work. A fleet's map is fixed for the life of its pods — no number of retries
turns the answer into "yes" — while the TTL still lets a corrected fleet be
picked up without restarting the gateway.

What this does **not** fix: the gateway still cannot make a fleet serve an
arbitrary map. The real answer is patching `GAMESERVER_MAP_ID` per allocation
through `GameServerAllocation` metadata, which needs the game server to read its
map from a source it does not read today (`backend/gameserver-dotnet/`). Until
then a `map_id` is servable only if some fleet was deployed for it.

**The wait is bounded by the heartbeat, not just by taste.** `MsgEnterWorld` is
handled on the connection's own read-loop goroutine, which is also what records
the client's `MsgPong`, so the wait cannot approach `pongTimeout` (30s) without
the gateway disconnecting the client it is waiting for. The ceiling is
`pongTimeout - pingInterval` = **20s** (`server.MaxHandlerBlockingWait`); the
gateway **refuses to start** with a larger `--allocation-wait-timeout`, and the
15s default sits below it with a margin.

**One deadline covers the whole path, because the legs stack.** Bounding each
leg is not enough: a cold-map join can chain the registry lookup's retry window
(`registry.RetryTotalTimeout`, 10s) + the allocation HTTP call
(`registry.DefaultTimeout`, 10s) + the registration wait (15s) ≈ **35s** — well
past the 20s heartbeat window even though every leg is individually legal
(issue #235). `handleEnterWorld` therefore runs the entire assignment under one
deadline, `server.EnterWorldBudget` = `MaxHandlerBlockingWait − 2s` = **18s**
(the 2s slice is reserved for the session write-back and response flush). When
the budget expires the client gets the retryable
`server is starting, retry shortly` and the connection stays up — while the
single-flight allocation leader keeps running **detached** to completion, so
the client's retry resolves the freshly registered server from the registry
without allocating again. A guard test pins the stacked worst case against the
same constants.

The already-registered path is unaffected: no allocation, no polling, no added
latency.

`state: "UnAllocated"` (fleet exhausted) surfaces as `registry.ErrNoCapacity`, wrapped
into the `MsgEnterWorldResp.error` string. Non-2xx responses report the Kubernetes
`Status.message`.

**Server-id contract**: `sid` in the join token is the allocated `gameServerName`.
Pods must register under that same id — `gameserver/cmd/gameserver` resolves
`--server-id` from `GAMESERVER_ID`, then `POD_NAME` (injected by the fleet manifests
through the downward API), then the legacy `gs-<mode>-<map_id>` default.

### Allocator flags / env (cmd/gateway)

| Flag | Env | Default | Description |
|------|-----|---------|-------------|
| `--allocator` | `ALLOCATOR` | `none` | `none` or `agones` |
| `--allocator-namespace` | `ALLOCATOR_NAMESPACE` | `rpg-realtime` | Namespace holding the fleets |
| `--allocator-fleet-map` | `ALLOCATOR_FLEET_MAP` | `map-servers-dotnet-dev` | Fleet for map allocations — **one fleet for every `map_id`**. The allocator never validates the name, so a fleet that does not exist fails at the first allocation, not at start-up; and because allocation is by fleet, a request for a `map_id` this fleet does not serve is only caught *after* the allocation, by the map comparison above |
| `--allocator-fleet-dungeon` | `ALLOCATOR_FLEET_DUNGEON` | *(none)* | Fleet for dungeon allocations. Unset by design — no dungeon fleet is deployed, so `KindDungeon` fails with `no fleet configured for allocation kind` naming the setting to fix |
| `--allocator-kubeconfig` | `ALLOCATOR_KUBECONFIG` | in-cluster, then `$KUBECONFIG`, then `~/.kube/config` | Credential source |
| `--allocation-wait-timeout` | `ALLOCATION_WAIT_TIMEOUT` | `15s` | How long to wait for an allocated pod to register itself before replying `server is starting, retry shortly`. Generous because pod cold start is unmeasured; below `JoinTokenTTL` (30s) so the wait cannot outlast the token minted after it, and strictly below `server.MaxHandlerBlockingWait` (20s) so it cannot starve the connection's heartbeat. **The gateway refuses to start above 20s.** |
| `--allocation-poll-interval` | `ALLOCATION_POLL_INTERVAL` | `250ms` | Registry re-check interval during that wait (≤80 single-key reads over the full window) |
| `--allocation-mismatch-ttl` | `ALLOCATION_MISMATCH_TTL` | `60s` | How long a proven "the configured fleet does not serve this `map_id`" verdict is remembered, refusing further allocations for that map with `map is not available`. Bounds the leak to one GameServer per map per window. A **negative** value disables the memory and restores allocate-per-retry; it is logged loudly at start-up and is an escape hatch, not a tuning knob |

**Per-game fleets (ADR-33 D7).** The rows above configure `cuvara`. Each other game in
`GAMES` is configured by environment only (no flags), `<GAME>` being the game id
upper-cased:

| Env | Default | Description |
|-----|---------|-------------|
| `ALLOCATOR_FLEET_MAP_<GAME>` | *(none)* | That game's map fleet. Unset: a map allocation for the game fails with `ErrKindNotConfigured` naming the kind, the game and this setting (client: `no server available for map`) |
| `ALLOCATOR_FLEET_DUNGEON_<GAME>` | *(none)* | That game's dungeon fleet; unset fails the same way |
| `ALLOCATOR_NAMESPACE_<GAME>` | `<ALLOCATOR_NAMESPACE>-<game>` (e.g. `rpg-realtime-<game>`) | Namespace holding that game's fleets; the allocation is posted there |

An allocated GameServer name must start with `<game>-` for a non-default game
(`gameid.ValidServerID`), or the allocation is refused before the registration wait;
`cuvara` accepts any non-empty name. The pod's own registry entry must then report the
requested game, or the assignment fails with `map is not available` and, for a map, the
`(game, map)` pair is remembered for `--allocation-mismatch-ttl` exactly like a map
mismatch. The mismatch memory and the allocation single-flight are keyed by
`(game, map_id)`, so two games' `map_01` never share either.

The three duration settings in the first table (`--allocation-wait-timeout`,
`--allocation-poll-interval`, `--allocation-mismatch-ttl`) accept Go duration strings
(`15s`, `500ms`) and apply to every game. Flag wins, then env, then
the default; an unparseable value is logged and ignored rather than failing
start-up. For the two wait knobs a non-positive env value is also ignored; for
`--allocation-mismatch-ttl` a negative value is honoured, because negative means
"disabled" there. They only apply when `--allocator=agones`.

## Moderation (ADR-37)

Two additions to the gateway hop, both new **values of existing string fields**.
`wire.proto` does not change and the protocol version is not bumped.

### Auth refusals

`MsgAuthResp{OK:false, Error}` gains two strings. The gateway sends the reply and
closes the connection (reply-once-then-close, as for other auth refusals); no
session is created and no earlier login of the same user is evicted.

| `AuthResponse.Error` | Meaning | Client action |
|---|---|---|
| `banned` | The user is banned in this game or on the whole account (ADR-37). The reply does not say which, for how long, or why | Show a banned screen. **Do not retry automatically** |
| `moderation_unavailable` | Nakama did not answer the ban check in time and the gateway runs `GATEWAY_MODERATION_FAIL=closed`. Not a statement about the user | Show a generic "try again later". A retry after a short back-off is fine |

With the default `GATEWAY_MODERATION_FAIL=open` a Nakama outage never refuses a
login, so `moderation_unavailable` is only ever seen on a fail-closed deployment.

### Live eviction

When a ban or kick for a connected user reaches the gateway, it sends the usual
two eviction frames (`MsgKick` then `MsgDisconnect`, same reason) with reason
`account_banned` (ban) or `moderator_kick` (kick), then closes the socket. It
also publishes one `session_superseded` on `events:kick`, unchanged in shape
(see above), so the game server drops the user's KCP connection by `jti`. No
gateway-to-gateway event is published: every gateway reads the Nakama feed itself.

**Client contract.** On `account_banned` or `moderator_kick`, in either frame:

- Do **not** reconnect automatically. The standard reconnect loop that follows an
  unexplained disconnect must skip these two reasons.
- Treat the `MsgDisconnect` that follows `MsgKick` as the same eviction, as for
  every other reason.
- After `account_banned`, a manual login attempt is answered `banned` until the
  ban ends. After `moderator_kick`, a manual login is accepted.

A client that does not know the reasons treats them as an unrecognised reason:
it disconnects and shows a generic message, as the table above already requires.

## Events and internal calls carrying the game (ADR-33)

| Payload | Where | Game field |
|---------|-------|------------|
| `server_down` (`registry.ServerDownEvent`) | published by the registry watcher to the gateway's event stream `gateway:server_down` (Redis Streams on the Redis backend, ADR-5; not Pub/Sub) | `{"game_id", "server_id", "map_id"}`. `game_id` is always written, `cuvara` included; it is the game the server was tracked under, so it survives the registry entry's expiry. A consumer reads an absent `game_id` as `cuvara` (`SubscribeServerDown` normalises it) |
| `party_get` request (`transfer.NakamaParty.IsMember`) | gateway → Nakama RPC, dungeon entry only | inner payload `{"party_id", "game_id"}`, `game_id` from the session's game and always written (`cuvara` included) |
| `match_get` request (`transfer.NakamaParty.GetMatch`) | gateway → Nakama RPC, dungeon entry with a `party_id` of the form `m:<match id>` only | inner payload `{"match_id", "game_id"}`, `match_id` is the bare id (no `m:`), `game_id` from the session's game and always written (`cuvara` included); the gateway reads `content`, `members`, `expires_at` and `game_id` |
| `moderation_check` request (`moderation.Client.Check`) | gateway → Nakama RPC, once per `MsgAuth` when moderation is enabled | inner payload `{"user_id", "game_id"}`; the gateway reads only `banned` from the reply |
| `moderation_events` request (`moderation.Client.Events`) | gateway → Nakama RPC, polled | inner payload `{"scope", "game_id", "cursor", "limit"}`; `scope` is `game` (one stream per configured game) or `account` (`game_id` = `cuvara`) |
| `session_superseded` for a moderation action | `events:kick` | the existing `SessionSupersededEvent`, `game_id` = the moderated game; no new field |

## Go API additions

| Symbol | Package | Description |
|--------|---------|-------------|
| `session.SessionKey(userID) string` | `gateway/session` | Canonical `session:{user_id}` key (the default game) |
| `session.GameSessionKey(game, userID) string` | `gateway/session` | `constants.SessionKey`: `session:{user_id}` for `cuvara`, `session:{game}:{user_id}` otherwise. `CreateGameSession` / `GetGameSession` / `UpdateGameSession` take the game; the user-only forms use `cuvara` |
| `session.ParseGames(raw) (Games, error)` / `session.EnvGames` | `gateway/session` | The `GAMES` allow-list (empty = `cuvara` only; invalid entry = `ErrInvalidGames`). `Games.Allowed(game)`, `Games.IDs()` |
| `server.WithGames(session.Games) Option` | `gateway/server` | Games admitted at auth; the zero value admits only `cuvara` |
| `(*Gateway).FindAndCloseConnection(game, userID, jti, sessionToken)` / `server.ConnectionCloser` | `gateway/server` | `gateway_kick` callback: closes only the token-matched login; an absent token uses the legacy non-empty jti guard |
| `(*metrics.Metrics).SetGames(ids)` / `GameLabel(game)` | `gateway/metrics` | Configured `game` label values (unconfigured → `other`); recorders take the verified game |
| `(*SessionManager).RefreshSession(ctx, sessionID) error` | `gateway/session` | Re-arms the session TTL; errors when the session is gone |
| `registry.NewRegistryServiceWithAllocator(reg, alloc)` | `gateway/registry` | Registry that asks an `Allocator` for a new instance when a map has **no** live server |
| `registry.WithAllocationWait(timeout, interval)` | `gateway/registry` | Bounds the wait for an allocated server's own registry entry |
| `registry.WithCoordinator(storage.AllocationCoordinator)` | `gateway/registry` | Cross-replica map allocation lease; nil keeps in-process single-flight |
| `server.WithAllocationCoordinator(storage.AllocationCoordinator)` / `WithSlotReservationTTL(time.Duration)` | `gateway/server` | Coordinated map assignment and pending slot lifetime; nil keeps the legacy path |
| `transfer.AssignOptions` / `AssignMapCharacterWithOptions(..., opts)` | `gateway/transfer` | Optional `Coordinator`, `ReservationTTL`, `Metrics`, `Logger`; refreshes idempotent reservations before issuing fresh tokens |
| `transfer.AssignMapCharacterWithCoordinator(..., coordinator, ttl)` | `gateway/transfer` | Convenience form without instrumentation; `AssignMapCharacter` retains its signature and nil behaviour |
| `(*metrics.Metrics).AllocationLockContention(game, kind)` / `AllocationLeaseLost(game, kind)` / `AllocationRetry(game, reason)` / `SlotReservationResult(game, result)` | `gateway/metrics` | Nil-safe coordination counters with closed label sets; game values follow `SetGames` / `GameLabel` |
| `registry.ErrKindNotConfigured` | `gateway/registry` | Sentinel: no Fleet configured for the requested (game, kind) — the default state of `KindDungeon`, and of every kind for a game without `ALLOCATOR_FLEET_*_<GAME>`. The message names the game and the setting |
| `(*RegistryService).FindServerGame(ctx, gameID, mapID)` | `gateway/registry` | Lookup by (game, map) through `storage.ServerRegistry.FindByGameAndMapID`; refuses an entry of another game with `ErrFleetMapMismatch`. `FindServer(ctx, mapID)` is the `cuvara` form |
| `registry.Allocator.AllocateServer(ctx, gameID, mapID)` / `(*RegistryService).AllocateDungeon(ctx, gameID, contentID)` | `gateway/registry` | Allocation for a game (empty = `cuvara`); `AllocationRequest.Game` likewise |
| `registry.FleetEnvName(kind, game)` / `registry.GameFleets` / `AgonesConfig.Games` | `gateway/registry` | Per-game fleet settings: `ALLOCATOR_FLEET_MAP` / `_DUNGEON` for `cuvara`, `..._<GAME>` otherwise; `GameFleets.Namespace` defaults to `<namespace>-<game>` |
| `(*RegistryWatcher).TrackServerInfo(storage.ServerInfo)` | `gateway/registry` | Tracks a server with its game so `server_down` carries `game_id`; `TrackServer(id, map)` tracks a `cuvara` server |
| `transfer.JoinKeyrings` / `NewJoinKeyrings(defaultKeys, games)` / `For(game)` | `gateway/transfer` | One join-token keyring per game; `For` never falls back to `cuvara`'s keys |
| `transfer.GenerateJoinTokenCharacter(userID, serverID, characterID, gameID, keys)` | `gateway/transfer` | Adds `gid` for a non-default game, omits it for `cuvara` |
| `transfer.AssignMapCharacter(ctx, userID, characterID, gameID, mapID, reg, keys)` / `DungeonDeps.GameID` | `gateway/transfer` | Map and dungeon assignment for a game; `keys` must be that game's keyring |
| `transfer.PartyMembership.IsMember(ctx, gameID, partyID, userID)` | `gateway/transfer` | Sends `game_id` in the `party_get` payload; for a `party_id` of the form `m:<match id>` it answers from `match_get` instead |
| `transfer.EntryChecker.CheckEntry(ctx, gameID, partyID, userID, contentID)` → `transfer.Entry{Member, Deadline}` | `gateway/transfer` | Optional interface on a `PartyMembership`; `AssignDungeon` uses it when present. `transfer.NakamaParty` implements it. `Deadline` is zero for a storage party and the match's `expires_at` for a match |
| `transfer.MatchIDFromPartyID(partyID)` / `transfer.MatchPartyPrefix` (`"m:"`) | `gateway/transfer` | Bare match id from `m:<id>`; false for any other value, including a bare `m:` |
| `transfer.ErrMatchExpired` / `transfer.ErrMatchContentMismatch` | `gateway/transfer` | Wrap `ErrPartyUnknown` / `ErrNotAPartyMember`, so the existing client strings apply |
| `server.WithGameJoinTokenSecret(game, spec) Option` | `gateway/server` | A non-default game's join secret (`JOIN_TOKEN_SECRET_<GAME>`); for `cuvara` it is `WithJoinTokenSecret`. An invalid spec leaves the game unroutable |
| `(*ClientConn).IdentityGame()` | `gateway/server` | User, state and game read under one lock |
| `server.WithModeration(ModerationChecker, ModerationPolicy) Option` | `gateway/server` | Enables the `MsgAuth` ban check; `ModerationPolicy{FailClosed, Timeout}` (timeout <= 0 means 1s). A nil checker skips the check (no call, no metric) |
| `(*Gateway).EvictModerated(ctx, game, userID, kind, at)` | `gateway/server` | Applies one ban or kick: closes the local socket and publishes one `session_superseded`. A kick skips both for a login that started after `at` + `ModerationKickGrace` (5s); a ban skips them only when a re-check of `moderation_check` says the ban was lifted (banned or no answer evicts). Satisfies `moderation.Sink`. Other kinds are ignored |
| `server.AuthErrorBanned` / `AuthErrorModerationUnavailable` | `gateway/server` | The two new `AuthResponse.Error` strings |
| `server.KickReasonAccountBanned` / `KickReasonModeratorKick` | `gateway/server` | The two new `MsgKick` / `MsgDisconnect` reasons |
| `moderation.NewClient(baseURL, httpKey, pinPath, timeout)` | `gateway/moderation` | Nakama moderation RPC client (`Check`, `Banned`, `Events`); TLS pin rules as `transfer.NewNakamaPartyTLS` |
| `moderation.NewPoller(PollerConfig)` / `(*Poller).Run(ctx)` | `gateway/moderation` | Event feed poller; blocks until `ctx` is done |
| `moderation.NewSessionStoreCursors(store, gatewayID, ttl)` | `gateway/moderation` | Poller cursors in the session store under `gateway:moderation_cursor:{gatewayID}:{scope}:{game}` |
| `(*metrics.Metrics).ModerationCheck(result)` / `ObserveModerationCheck(d)` / `ModerationPollResult(scope, ok)` / `ModerationEviction(kind, path)` | `gateway/metrics` | Nil-safe moderation recorders |
| `server.MaxHandlerBlockingWait` | `gateway/server` | `pongTimeout - pingInterval`: the longest a handler may block the read loop before starving the heartbeat |
| `server.EnterWorldBudget` | `gateway/server` | `MaxHandlerBlockingWait - 2s`: the single deadline over the whole `MsgEnterWorld` assignment path, so its stacked legs (lookup retries + allocation call + registration wait ≈ 35s worst case) cannot outlive the heartbeat window (issue #235) |
| `registry.RetryTotalTimeout` | `gateway/registry` | Total cap on transient-error retry loops (lookup/get); exported so the guard test derives the stacked enter_world worst case from the constants the code runs on |
| `registry.ErrServerStarting` | `gateway/registry` | Retryable sentinel: allocated server never registered inside the wait window, or the caller's context ended while the single-flight allocation was still running detached |
| `registry.NewAgonesAllocator(AgonesConfig) (*AgonesAllocator, error)` | `gateway/registry` | Allocator backed by the Agones `GameServerAllocation` API |
| `registry.AllocationRequest` / `KindAllocator` | `gateway/registry` | Kind-aware allocation (`KindMap`, `KindDungeon`) |
| `registry.ErrNoCapacity` | `gateway/registry` | Sentinel for `state: UnAllocated` (fleet exhausted). Matchable through `allocateAndWait`'s two-verb `%w` wrap, which is what lets the gateway answer `all servers busy, retry shortly` instead of the terminal message |
| `(*RegistryService).GetServer(ctx, serverID)` | `gateway/registry` | Single live server lookup |
| `events.NewRelay(stream, name, sink, logger) *Relay` | `gateway/events` | Real `EventRelay` over any `storage.EventStream` |
| `events.Sink` / `events.SinkFunc` | `gateway/events` | Per-event callback contract |
| `server.WithEventRelay(relay) Option` | `gateway/server` | Attaches a relay; started in `Run`, stopped in `Shutdown` |
| `(*Gateway).OnEvent(ev)` / `EventCount()` / `ConnCount()` | `gateway/server` | Relay sink + introspection |

`server.New` keeps its original 4-argument form (options are variadic), so existing
callers — including `integration_test` — compile unchanged.

### Fenced duplicate-login semantics

Each successful authentication receives an internal `owner_token` in the session record. A later login atomically replaces that record and emits a gateway-only `gateway_superseded` event with `old_session_token`, including when the old socket has not entered a world. The consumer matches that token before closing a socket; legacy events without it fall back to the join-token jti guard. A superseded socket cannot delete or rewrite its successor's record. Client kick frames and the existing game-server `events:kick` payload remain unchanged.
