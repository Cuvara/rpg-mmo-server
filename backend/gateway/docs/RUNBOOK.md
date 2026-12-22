# Gateway allocation coordination

The Redis backend constructs one allocation coordinator on its existing shared
client pool and passes it to both the registry and map assignment handler. No
extra Redis connection, game-server hash field, join-token claim or wire message
is introduced. The memory backend leaves the coordinator nil.

Run with `--backend=redis --slot-reservation-ttl=30s`. The reservation TTL must be
positive and at most the join-token lifetime (30s); invalid values stop startup.
Keep the default for a pending join to remain counted throughout that lifetime.
Shorter TTLs reclaim abandoned slots sooner and allow a delayed join to outlive
its capacity reservation. The reserve script reads the larger caller/registry
player count plus live reservations for users absent from the game server's
`servers:admitted:{game}:{server_id}` set. The game server publishes this set and
count atomically on connection changes, (re)registration and every heartbeat.
When the set is absent (including older game servers), all reservations count as
pending and a temporary early refusal remains possible.

## Tenant allocation scope

| Environment | Default | Operation |
|---|---|---|
| `GATEWAY_TENANT_SCOPE` | Empty (unscoped) | Comma-separated game ids this gateway may allocate for. `--tenant-scope` overrides, including an explicit empty flag. Invalid ids, empty list entries, or any `GAMES` entry outside a configured scope stop startup |

For an ember gateway sharing Redis with other tenants, set `GAMES=ember` and
`GATEWAY_TENANT_SCOPE=ember`. Keep the existing per-game join secrets and fleet
settings. A scope does not add games to `GAMES`; an unset `GAMES` still means
`cuvara` and therefore fails startup with an ember-only scope. Check the startup
`tenant scope` log (`configured`, `games`) for the effective boundary.

Out-of-scope assignment is terminal and returns the existing
`no server available for map` message. No registry read or allocation is attempted.
An unlabeled registry entry means `cuvara` only, so an ember scope cannot admit
it. A wrongly indexed foreign-game entry is rejected as an inconsistent registry
index (`ErrFleetMapMismatch`), rather than triggering another allocation. Fix the
registration/index; do not widen the scope to bypass a deployment error.

One stack per tenant makes this defense in depth; with shared Redis or a shared
gateway it is a required allocation boundary. Keep all enabled `GAMES` inside
the scope when rolling out a shared gateway.

## Keys and recovery

All coordination keys belong to the gateway under `alloc:`:

| Key | Purpose | Recovery |
|---|---|---|
| `alloc:lock:map:{game}:{map_id}` | One allocating replica for a cold map | Expires after allocator timeout + registration wait + 5s margin |
| `alloc:lock:player:{game}:{user_id}` | One assignment for a player in a game | Expires after 5s |
| `alloc:fence` | Monotonic fencing token counter | Preserve with Redis state; never reset independently |
| `alloc:slots:{game}:{server_id}` | Sorted set of pending players with expiry scores | Expired entries are pruned atomically during reads/reservations; key has TTL |
| `alloc:player:{game}:{user_id}` | Player's reserved server | Expires with its pending reservation |

The gateway also reads the following game-server-owned registry keys:

| Key | Purpose | Recovery |
|---|---|---|
| `servers:id:{server_id}` | HASH with committed `player_count` | Registry TTL, re-registration repairs a missing hash |
| `servers:admitted:{game}:{server_id}` | SET of user ids counted by that hash | Registry TTL refreshed on publish; empty snapshots and ownership-checked deregistration delete it |

The game server is the sole publisher of the admitted set. Do not edit it to
clear a full-map refusal: count and membership must describe one snapshot. Check
the game server's admissions-publish logs and Redis connectivity instead.

A follower waits for self-registration for at most
`--allocation-wait-timeout` (default 15s). A player-lease contender waits at most
2s; all client waits also obey the enter-world handler deadline. Both can return
`server is starting, retry shortly`. On a later request an expired crashed
holder's lease can be acquired again. Do not delete live lock keys to unblock
a join: that lets another replica enter while a previous allocation is running.

Coordination failures refuse map assignments and never allocate without a
lease. This differs from session validation's fail-open handling of transient
store failures. Check Redis readiness and connectivity before changing fleet
capacity. The game server's `servers:id:` hash remains owned by that server.

These guarantees assume one surviving Redis primary (standalone or Sentinel),
not Redis Cluster, a state wipe, or failover that loses acknowledged writes.
An Agones request whose outcome is lost is still ambiguous: its external side
effect cannot be fenced by a Redis token. After a lost allocation response or a
crash following allocation, inspect the fleet and map registrations before
manually reclaiming orphaned pods. Coordination does not deallocate them.

## Metrics

| Counter | Labels | Meaning |
|---|---|---|
| `gateway_allocation_lock_contention_total` | `game`, `kind=map\|player` | Another replica already owns the lease |
| `gateway_allocation_lease_lost_total` | `game`, `kind=map\|player` | Lease no longer belongs to this holder on release |
| `gateway_allocation_retries_total` | `game`, `reason=reservation_reused\|lock_wait` | Idempotent retry or wait on another holder |
| `gateway_slot_reservations_total` | `game`, `result=ok\|existing\|full\|error` | New reservation, reuse, capacity refusal, or storage/fencing failure |

Contention and reuse are expected during concurrent reconnects. A sustained
rise in lost leases or slot errors calls for checking Redis latency and paused
gateway processes. A rising full count with available pods is expected under
ADR-2: a full map must not be expanded into another copy of the world. Labels
use configured games (otherwise `other`), never map IDs or player IDs.

## Duplicate-login metrics

| Counter | Labels | Meaning |
|---|---|---|
| `gateway_duplicate_login_kicks_total` | `game`, `path=local\|remote\|self_check\|ownership_check` | One per evicted gateway socket; game labels use configured games or `other` |
| `gateway_gateway_kick_publish_total` | `result=ok\|error` | Gateway supersede publish outcomes; `gateway_kick_publish_total` still counts the separate game-server stream |

On the new gateway, find `duplicate login detected` and `published gateway
kick` by game and user, with `old_gateway` and `new_gateway`. On the old
gateway, correlate `kick consumer: closing superseded connection` with
`duplicate login kick path=remote` and `client evicted reason=duplicate_login`.
The `conn` field identifies the actual evicted socket. Owner tokens are not
credentials and are not included in logs or Prometheus labels.

A `self_check` means the newer owner won during auth; `ownership_check` means
activity, pong refresh or the EnterWorld update found a successor. These paths
also recover from delayed or unavailable kick delivery. A rising publish
`error` count calls for checking `publish gateway kick`, Redis connectivity
and the `events:gateway_kick` stream/`gw:{gateway_id}` consumer groups. A failed
publish does not refuse the new login; an idle old connection checks ownership
at most once per minute while store errors continue to fail open.

Session ownership uses the existing session key and sliding one-hour TTL;
there is no new lock to delete. A new login swaps the record immediately and
does not wait for a crashed gateway or its TTL. Keep gateway instance IDs
unique so each running gateway has its own kick consumer group. During a
rolling deploy an older gateway still uses jti and retains its pre-world
limitation until it is upgraded.

## Matchmaker match entry (ADR-37)

A `MsgEnterWorld` whose `party_id` is `m:<match id>` is resolved through Nakama's
`match_get` RPC. It needs the same settings as dungeon party entry and moderation:
`NAKAMA_URL`, `NAKAMA_HTTP_KEY` and, for an `https` URL, `NAKAMA_TLS_PIN`, plus the
Nakama plugin that registers `match_get`. With any of them missing, dungeon entry
is disabled (startup WARN `dungeon entry stays disabled` or no `dungeon entry
enabled` line) and so is match entry. The startup line `dungeon entry enabled`
carries `match_entry=true` when match entry is on.

Players report `party does not exist` or `not a member of that party` on a match:
the match is unknown, expired (the entry window closed), of another game, or the
user is not a member or asked for other content. These are refusals, not outages;
check the match record in Nakama. A Nakama plugin that does not register
`match_get` also shows up as `party does not exist` for every match: Nakama answers
an unknown RPC with HTTP 404 / code 5, which the gateway reads as an unknown match.
If every match entry is refused that way, check that the deployed plugin registers
`match_get`. Players report `internal error` on a match entry: `match_get` failed
(Nakama down, wrong key, pin mismatch); the log line starts `match lookup:`. A match that was allocated and
never entered is not cleaned up by the gateway: the game server's empty-dungeon
shutdown ends the instance.

## Moderation (ADR-37)

Enabled when `NAKAMA_URL` and `NAKAMA_HTTP_KEY` are set (https also needs
`NAKAMA_TLS_PIN`). Startup logs `moderation enabled` (fail policy, timeout, poll
interval) or a WARN `moderation check disabled`. If you see the WARN on a
production gateway, banned players are **not** being refused: fix the setting.

| Environment | Default | Operation |
|---|---|---|
| `GATEWAY_MODERATION_FAIL` | `open` | `open` admits a login when Nakama gives no answer, `closed` refuses it with `moderation_unavailable`. Any other value stops startup |
| `GATEWAY_MODERATION_POLL` | `5s` | Event feed poll interval. Ban-to-kick latency is about 2s (Nakama settle window) plus one interval |
| `GATEWAY_MODERATION_TIMEOUT` | `1s` | Per-login check deadline; this is the latency a Nakama outage adds to every login |

### Metrics

| Metric | Labels | Meaning |
|---|---|---|
| `gateway_moderation_checks_total` | `result=ok\|banned\|error_open\|error_closed` | One per `MsgAuth` check |
| `gateway_moderation_check_duration_seconds` | — | Check round trip |
| `gateway_moderation_polls_total` | `scope=game\|account`, `result=ok\|error` | One per stream per tick |
| `gateway_moderation_evictions_total` | `kind=ban\|kick`, `path=local\|game_server` | Socket closed / game-server kick published |

Alert starting points: `rate(gateway_moderation_checks_total{result="error_open"}[5m]) > 0`
and `rate(gateway_moderation_polls_total{result="error"}[5m]) > 0` for several
minutes.

### `error_open` is rising

Meaning: logins are being admitted **without** a ban check because Nakama did not
answer (fail open). Banned players can get in while this lasts.

1. Check Nakama health and the path from the gateway: `NAKAMA_URL` reachable,
   `NAKAMA_HTTP_KEY` correct, `NAKAMA_TLS_PIN` matches the current certificate.
   The gateway log line is `moderation check failed, admitting login (fail open)`
   with `err`; an HTTP 401/403 in it means the key, a timeout means Nakama is slow
   or down.
2. Compare `gateway_moderation_check_duration_seconds` with
   `GATEWAY_MODERATION_TIMEOUT`. A p99 near the timeout is a slow Nakama, not a
   dead one; fix Nakama before raising the timeout, since every login waits it out.
3. If a ban bypass is unacceptable during the outage, set
   `GATEWAY_MODERATION_FAIL=closed` and restart: logins are then refused with
   `moderation_unavailable` (`error_closed` rises) until Nakama recovers.
4. After recovery nothing needs replaying. Every connection admitted fail-open
   keeps re-checking in the background (2s, doubling to a 30s cap) and is evicted
   with `account_banned` once Nakama reports the user banned, including users
   banned before the outage. The poller delivers bans issued during the outage;
   for a ban it re-checks the user's status before the 5s grace rule may spare a
   login made after the ban. So within about 30s of recovery, plus one poll
   interval, every banned user who slipped in is gone.
   `gateway_moderation_polls_total{result="error"}` should stop rising. Confirm
   with `gateway_moderation_evictions_total{kind="ban"}` and the log lines
   `moderation recheck: fail-open login is banned, evicting` and
   `moderation recheck passed for a fail-open login`. Recheck retries are not in
   `gateway_moderation_checks_total`.

### Poller errors, or a ban that did not evict

- `polls_total{result="error"}` rising: same causes as above; the log line is
  `moderation events poll failed` with `scope` and `game`.
- A ban or kick never evicts: check that the gateway's `GAMES` lists the user's
  game, that `--instance-id` did not change (a new id starts at the newest event
  and skips the gap), and that the Nakama event is older than 2s. Cursors are keys
  `gateway:moderation_cursor:{gatewayID}:{scope}:{game}` in the session store; to
  force a restart from the newest event, delete them. Never set one to an old value
  by hand: it replays history, which the 5s grace rule limits but does not
  forgive for a long gap (a replayed ban re-checks the user's current status
  before it spares a later login, so it evicts users who are still banned).
- Users report `moderation_unavailable`: the gateway runs fail-closed and Nakama is
  unreachable. Restore Nakama, or set `GATEWAY_MODERATION_FAIL=open` if availability
  matters more than ban enforcement.
