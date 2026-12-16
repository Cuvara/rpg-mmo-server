# alloc-reserve-fix: shared design (issue #612)

## Defect
`reserveAllocationSlotScript` (backend/shared/storage/redisstore/allocation.go) rejects when
`req.PlayerCount + ZCARD(alloc:slots:<game>:<server>) >= capacity`. The game server publishes
`player_count` after each join while the gateway reservation for that user stays live for the
30 s join-token TTL, so every admitted user is counted twice for up to 30 s (50/100 admitted).

## Contract (both sides implement exactly this)
New Redis key, single writer = the C# game server, in its own registry namespace (ADR-1 holds: the gateway never writes it,
the game server never writes alloc:slots / alloc:player / alloc:lock):

    servers:admitted:<game>:<server_id>   SET of user ids currently in the game server's
                                        connection table (_connections), i.e. exactly the users
                                        counted in servers:id:<server_id> player_count.
                                        <game> = GameOrDefault(game_id) ("cuvara" default).
                                        PEXPIRE = registry TTL, refreshed on every publish.

The `servers:id:<id>` hash field set and formats are unchanged. The admitted set and
`player_count` are always written together by ONE script (atomic pair):

    -- publish_admissions.lua
    -- KEYS[1] servers:id:{server_id}; KEYS[2] servers:admitted:{game}:{server_id}
    -- ARGV[1] default game id; ARGV[2] this server's game id; ARGV[3] ttl ms;
    -- ARGV[4..] admitted user ids (the whole set; player_count = #ARGV - 3).
    if redis.call('EXISTS', KEYS[1]) == 0 then
        return 0
    end
    local current = redis.call('HGET', KEYS[1], 'game_id')
    if not current or current == '' then
        current = ARGV[1]
    end
    if current ~= ARGV[2] then
        return 0
    end
    redis.call('HSET', KEYS[1], 'player_count', #ARGV - 3)
    redis.call('DEL', KEYS[2])
    for i = 4, #ARGV do
        redis.call('SADD', KEYS[2], ARGV[i])
    end
    if #ARGV > 3 then
        redis.call('PEXPIRE', KEYS[2], ARGV[3])
    end
    return 1

The canonical copy is `backend/shared/storage/redisstore/testdata/publish_admissions.lua`; the Go
helper and the C# constant must equal it byte for byte after normalising CRLF to LF (tests on
both sides read that file).

Gateway reserve script (new admission rule, replaces `PlayerCount + ZCARD >= capacity`):

    committed = max(ARGV PlayerCount, tonumber(HGET servers:id:<server> player_count) or 0)
    if SISMEMBER(admitted, requesting user) == 1  -> record reservation, no capacity check
                                                     (already counted in committed)
    pending   = number of live members of alloc:slots:<game>:<server> (after the existing
                ZREMRANGEBYSCORE prune) that are NOT in the admitted set
    reject (-2) when committed + pending >= capacity

Everything is evaluated in the same Lua call (atomic with the fence check), with KEYS[4] =
servers:id:<server> and KEYS[5] = servers:admitted:<game>:<server> for the selected server
(ARGV[2]). The reuse path for a live previous reservation is unchanged. Reservations are no
longer removed or shortened by admission: the idempotent retry path keeps working.

Each user consumes exactly one slot: before admission it is pending (in alloc:slots, not in
admitted); after admission it is in admitted and in player_count, and its reservation is
skipped; the transition is one atomic script on the game-server side.

Backward compatibility: a game server that never writes the admitted set leaves it absent, so
every reservation counts as pending - the old (double-counting, never over-admitting) rule.

## Game-server publish rules (C#)
- Publish = snapshot the user ids of `_connections`, then run the script. Publishes are
  serialised (one at a time, snapshot taken inside the lock) so an older snapshot can never
  overwrite a newer one.
- Publish on join, leave, kick, transfer (the existing NotifyPlayerCountChanged sites), right
  after every successful (re)registration, and on every heartbeat (unconditionally: it also
  refreshes the set TTL). No Redis call on the tick loop or the join hot path (fire-and-forget,
  as today).
- Memory registry / no Redis: no-op, as today.

### Atomic (re)registration and cleanup

Redis registration uses `RegisterWithAdmissionsAsync`: one Lua call composes the
unchanged canonical register script and the canonical publish script using the
same admitted-user snapshot. It checks game ownership before writing the hash,
admitted set, TTLs and optional map membership. Both calls run within the existing
publication semaphore, so no newer notification can overtake registration. There
is no residual register-then-publish window. A separate post-registration publish
hook uses the same snapshot; failure is logged as an admissions-publish failure
and successful registration still returns true.

Ownership-checked deregistration removes the admitted set in the same script as
the hash, only when the hash belongs to the requested game (legacy empty/absent
game ids mean `cuvara`). The Go parity helper has the same cleanup rule. Empty or
expired hashes leave any stale set to its existing TTL rather than deleting a
different process's state without an ownership check.

### Registry lookup and tooling audit

Go registry lookup (`GetServer`, `FindByMapID`, `FindByGameAndMapID`) reads explicit
`servers:id:` keys and `servers:map:` indexes; index pruning removes only members
whose hashes are absent. C# `FindByGameAndMapAsync` likewise reads explicit hashes
from a map index and has no registry-wide SCAN/KEYS path. Regression tests place
live and stale `servers:admitted:*` sets beside live server hashes and dead index
members, proving lookups ignore them and preserve set contents.

The backend audit covers gateway watchers/reapers, loadtest, deploy scripts and
verify probes. Registry verification and deployment cleanup iterate
`servers:map:` membership and then read/delete explicit `servers:id:` hashes;
no broad scan assumes every `servers:*` key is a hash. Redis backup/restore scans
are type/TTL aware or count key prefixes. Tenant restore's bootstrap-only guard
still treats admitted-user sets as data, conservatively refusing a non-empty
target (as it already did for the previous key); no script changes are needed.

## Safety argument (why no over-admission)
- Stale snapshot (user X joined after the snapshot): X not in admitted, X's reservation still
  live (join happens within the reservation TTL and the next publish follows the join) -> X
  counted once as pending.
- User left after the snapshot: still in admitted and in player_count -> counted once
  (conservative until the next publish).
- Departed user with a live reservation: counted pending until the reservation expires
  (conservative; same as today).
- Serialised publishes -> no reordering of snapshots.
