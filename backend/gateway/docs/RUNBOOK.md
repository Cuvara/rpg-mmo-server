# Gateway allocation coordination

The Redis backend constructs one allocation coordinator on its existing shared
client pool and passes it to both the registry and map assignment handler. No
extra Redis connection, game-server hash field, join-token claim or wire message
is introduced. The memory backend leaves the coordinator nil.

Run with `--backend=redis --slot-reservation-ttl=30s`. The reservation TTL must be
positive and at most the join-token lifetime (30s); invalid values stop startup.
Keep the default for a pending join to remain counted throughout that lifetime.
Shorter TTLs reclaim abandoned slots sooner and allow a delayed join to outlive
its capacity reservation. A joined player may temporarily be counted twice
(heartbeat plus pending reservation), so a brief full-map refusal can be a
conservative result rather than an actual population of capacity.

## Keys and recovery

All coordination keys belong to the gateway under `alloc:`:

| Key | Purpose | Recovery |
|---|---|---|
| `alloc:lock:map:{game}:{map_id}` | One allocating replica for a cold map | Expires after allocator timeout + registration wait + 5s margin |
| `alloc:lock:player:{game}:{user_id}` | One assignment for a player in a game | Expires after 5s |
| `alloc:fence` | Monotonic fencing token counter | Preserve with Redis state; never reset independently |
| `alloc:slots:{game}:{server_id}` | Sorted set of pending players with expiry scores | Expired entries are pruned atomically during reads/reservations; key has TTL |
| `alloc:player:{game}:{user_id}` | Player's reserved server | Expires with its pending reservation |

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
