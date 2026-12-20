# gw-dup-kick: cross-instance duplicate-login kick - design brief

Task lead brief for plan `s4-d-gw-dup-kick`, task `gw-dup-kick` (K2 E4 4.3, Sprint 6 R7 part 2).
Every subtask session reads this file first. It is the single source for names and semantics;
if code reality forces a deviation, keep the semantics, record the deviation in your report.

## 1. Current behaviour (develop @ deace1ab)

- `handleAuth` (`backend/gateway/server/server.go` ~939-978) reads the existing session record
  `session:{game?}:{user}` with `GetGameSession`, then writes a fresh one with
  `CreateGameSession` (a plain `SET` with `SessionTTL`). Read and write are two operations:
  last writer wins.
- Same gateway: `kickLocalUser` sends `MsgKick` + `MsgDisconnect` (`reason=duplicate_login`)
  to the old socket and clears its identity.
- Game server half (ADR-20): `publishSupersede` (`server/kick.go`) publishes
  `session_superseded` on `events:kick` when the old record has `server_id` and
  `join_token_jti`.
- Gateway to gateway (ADR-17, 2026-09-04): when the old record names another gateway,
  `publishSupersede` also publishes `gateway_superseded` on `events:gateway_kick`; every
  gateway's `KickConsumer` (group `gw:{gateway_id}`) reads it and calls
  `FindAndCloseConnection(game, user, jti)` when `old_gateway` is itself.

## 2. Gaps (what this task closes)

1. **No kick before EnterWorld.** `publishSupersede` returns early when the old record has no
   `server_id`/`join_token_jti`, and `FindAndCloseConnection` refuses an empty jti. A user
   authenticated on A but not yet in a world is never kicked when they log in on B.
2. **Login race.** A and B both read "no session", both `SET`; both sockets stay live, nobody
   is kicked.
3. **Successor clobbering.** The superseded socket on A later runs `cleanupSession` -> plain
   `DEL` of the key, which deletes B's record; `UpdateGameSession` on A (EnterWorld) and the
   refresh paths read-modify-write the record B now owns.
4. **Lost signal never converges.** If the `gateway_superseded` event is lost (stream down,
   consumer not started, kick processed before the socket was tracked), A's socket stays live
   for its whole life.
5. **No cross-instance kick metrics** beyond `gateway_kick_publish_total` (game-server half).

## 3. Design

### 3.1 Ownership record and fencing token

The session record stays the one key it is today (no new Redis key, ADR-4 unchanged).
`session.SessionData` gains `OwnerToken string \`json:"owner_token,omitempty"\``: a random
128-bit hex token minted per login (per successful `MsgAuth`). The record's `gateway_id` is
the owner instance; `owner_token` is the fencing token. Every write or delete a gateway does
to a session record after login is conditional on `owner_token` equal to the token its
socket holds. A superseded owner can no longer touch the successor's record.

The TTL stays `constants.SessionTTL` (sliding). A crashed owner never blocks a new login:
login does not ask the old owner anything; it atomically replaces the record (3.3).

### 3.2 Storage primitives (`backend/shared/storage`)

New optional interface next to `SessionStore` in `interfaces.go`:

```go
// SessionOwnerField is the JSON field of a session value that holds its
// fencing token. Values handled by SessionOwnershipStore are JSON objects.
const SessionOwnerField = "owner_token"

// SessionOwnershipStore is the atomic-ownership extension of SessionStore.
// Conditional operations compare token with the stored value's owner_token.
// An empty token never matches; an absent key or a value that is not a JSON
// object with a string owner_token never matches. A non-match is (false, nil).
type SessionOwnershipStore interface {
	SessionStore
	// Swap writes value with ttl and returns the previous value atomically;
	// prev is nil when the key was absent.
	Swap(ctx context.Context, key string, value []byte, ttl time.Duration) (prev []byte, err error)
	// SetIfOwner replaces value and ttl only while the stored owner_token == token.
	SetIfOwner(ctx context.Context, key, token string, value []byte, ttl time.Duration) (bool, error)
	// RefreshIfOwner extends ttl only while the stored owner_token == token.
	RefreshIfOwner(ctx context.Context, key, token string, ttl time.Duration) (bool, error)
	// DeleteIfOwner deletes the key only while the stored owner_token == token.
	DeleteIfOwner(ctx context.Context, key, token string) (bool, error)
}
```

- `MemorySessionStore` implements it under its mutex (decode JSON in Go).
- `redisstore.SessionStore` implements it: `Swap` = `SET key value PX ttl GET` (or a Lua
  script if miniredis lacks `SET ... GET`), the three conditional ops = one Lua script each
  using `cjson.decode` inside `pcall`. TTLs in milliseconds, rounded up, like
  `redisstore/allocation.go`.
- Compile-time assertions for both implementations.
- Unit tests, table-driven, run against BOTH implementations (miniredis for Redis): absent
  key, matching token, other token, empty token, non-JSON value, value without owner_token,
  TTL set/extended, Swap returns previous, concurrent Swap from N goroutines leaves exactly one
  value and every caller but one sees a non-nil prev.

### 3.3 Gateway login (`handleAuth`)

`session.SessionManager` gains (keep the old methods for callers that still use them):

- `ClaimGameSession(ctx, game, user) (token string, prev *SessionData, err error)` - mints the
  token, builds the record (`gateway_id` = own id, `owner_token`), `Swap`s it in, decodes
  `prev` (nil when absent; an undecodable prev is returned as an empty non-nil SessionData and
  logged by the caller). When the store does not implement `SessionOwnershipStore` (test fakes)
  it falls back to today's `Get` + `Set` and still returns a token.
- `ReleaseGameSession(ctx, game, user, token) (bool, error)` - `DeleteIfOwner`; fallback `Delete`.
- `RefreshOwnedGameSession(ctx, game, user, token) (bool, error)` - `RefreshIfOwner`; fallback `Refresh`.
- `UpdateOwnedGameSession(ctx, game, user, token, mutFn) (bool, error)` - `Get`, return false if
  the record's owner_token differs, mutate, `SetIfOwner`; fallback `UpdateGameSession`.

`ClientConn` carries the token (`sessionToken`, set together with the identity in
`setAuthenticatedGameAt`, cleared by `ClearIdentityGame`, getter `SessionToken()`).

`handleAuth` order:

1. `token, prev := ClaimGameSession(...)` (replaces the `GetGameSession` + `CreateGameSession`
   pair). A store error stays `session creation failed`.
2. If `prev != nil` and `prev.OwnerToken` is not this socket's current token (same-socket
   re-auth is not a duplicate):
   - `prev.GatewayID == own id`: kick the local socket whose `SessionToken() == prev.OwnerToken`
     (for a legacy prev with empty token: today's rule, any other tracked socket of the user).
   - `prev.GatewayID` non-empty and different: publish `gateway_superseded` on
     `events:gateway_kick` **always** (no longer gated on `server_id`/`join_token_jti`), with
     the new field `old_session_token = prev.OwnerToken` plus the existing fields.
   - Game-server half unchanged: `session_superseded` on `events:kick` when prev has
     `server_id` and `join_token_jti`. Its payload must not change shape for the C# consumer:
     do NOT add `old_session_token` to the `events:kick` payload (build the gateway payload
     separately).
3. Set the identity + token on `cc`, `trackUser`.
4. **Post-claim verify:** read the record once more. If it exists and its `owner_token` is not
   `token`, a newer login won while this one was being tracked: evict `cc` with
   `sendKickAndClose(cc, KickReasonDuplicateLogin)`, clear identity, do not send `AuthResp OK`.
   This closes the window where the other gateway's kick event arrived before `trackUser`.
   A store error here fails open (log, continue).
5. `AuthResp OK` as today.

Result: two simultaneous logins on two gateways end with exactly one live socket - Redis
serialises the two `Swap`s; the later one sees the earlier one as `prev` and kicks it (event,
or the earlier one's own post-claim verify).

### 3.4 Kick delivery and handling

- `SessionSupersededEvent` gains `OldSessionToken string \`json:"old_session_token,omitempty"\``
  (gateway stream only).
- `ConnectionCloser` becomes `func(game, userID, jti, sessionToken string)`.
- `FindAndCloseConnection`: if `sessionToken != ""` match on `cc.SessionToken() == sessionToken`;
  else (event from an older gateway during a rolling deploy) keep today's jti rule. Evict with
  `sendKickAndClose(cc, KickReasonDuplicateLogin)` (the existing reason and two-frame
  sequence), clear identity, untrack.
- Kick reason string, `MsgKick`/`MsgDisconnect` frames: unchanged. **No wire change.**
- Pub/Sub is not used (ADR-5); the existing Streams consumer group stays.

### 3.5 Fenced lifecycle and convergence

- `cleanupSession` -> `ReleaseGameSession(token)`: a superseded socket never deletes the
  successor's record.
- `checkSession` (every non-heartbeat frame on an authenticated socket): read the record;
  absent -> today's "session expired"; present with a different owner_token (and the socket has
  a token) -> superseded: evict with `duplicate_login` (path `ownership_check`); otherwise
  `RefreshOwnedGameSession`. Store errors fail open, as today.
- `refreshSessionOnPong` -> `RefreshOwnedGameSession`; on `owned=false` read the record and, if
  another owner holds it, evict with `duplicate_login`. This bounds a lost kick signal to
  `sessionRefreshInterval` (1 min) for an idle socket. Store errors stay fail-open and quiet.
- EnterWorld's session update -> `UpdateOwnedGameSession`; `owned=false` means the socket was
  superseded while the assignment ran: evict with `duplicate_login` and do NOT send the
  `EnterWorldResp` (the client never receives the join token, so no game-server connection is
  made for a superseded login).

### 3.6 Metrics (`backend/gateway/metrics`)

- `gateway_duplicate_login_kicks_total{game, path}` - one per evicted socket; `path` one of
  `local` (same gateway, in handleAuth), `remote` (closed by the kick consumer on a
  `gateway_superseded` event), `self_check` (post-claim verify), `ownership_check`
  (checkSession / pong refresh / EnterWorld update found another owner).
- `gateway_gateway_kick_publish_total{result}` - `ok` / `error` for `events:gateway_kick`
  publishes (the existing `gateway_kick_publish_total` keeps counting `events:kick`).
- Game label through the existing `GameLabel` cardinality guard.

### 3.7 One replica

With one gateway every prev is local, so the login path behaves as today (local kick, same
reason, same frames). Visible differences are fixes only: a superseded socket no longer
deletes the successor's record. The memory backend implements the same interface.

### 3.8 Out of scope

Game-server duplicate handling (C#) unchanged; wire protocol unchanged; no new Redis key;
hostPort exposure and Redis topology (ADR-17) stay open.

## 4. Tests required

- shared: 3.2 list.
- gateway unit: claim/release/refresh/update fenced semantics on memory and miniredis-backed
  managers; handleAuth with a prev owned by another gateway publishes `gateway_superseded`
  with `old_session_token` even without jti; consumer closes only the socket with the matching
  token (stale token is a no-op); legacy jti event still works; post-claim verify evicts when
  the record was replaced between claim and verify; cleanup of a superseded socket leaves the
  successor's record; checkSession/pong eviction on another owner; EnterWorld update not-owned
  sends no EnterWorldResp; metrics counters per path; `go test ./... -race` green.
- integration (`backend/integration_test`, tag `integration`, miniredis + two in-process
  gateways sharing one Redis client, like `singleflight_e2e_test.go`):
  1. login on A, login on B same user -> A receives `MsgKick` then `MsgDisconnect`, both
     `reason=duplicate_login`, A's socket closes; the record is owned by B (`gateway_id` B);
     B can EnterWorld; A's metrics `path=remote` == 1.
  2. race: N rounds (>= 20) of simultaneous logins of one user on A and B -> each round exactly
     one socket live (the other got the kick and closed), record owner equals the live one.
  3. owner crash: the record is owned by a gateway that no longer runs (seed it as written by
     a dead gateway id, and separately stop gateway A without its graceful per-socket cleanup)
     -> login on B succeeds within a bounded time, record owned by B, EnterWorld works.
  4. the same-instance case still kicks (one gateway, two sockets).
