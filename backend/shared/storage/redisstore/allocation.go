package redisstore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/redis/go-redis/v9"
)

// AllocationCoordinator implements fenced leases and atomic slot reservations.
// Its scripts require standalone Redis or a Sentinel-managed primary, like the
// server registry; the keys deliberately span Redis Cluster hash slots.
type AllocationCoordinator struct {
	client redis.UniversalClient
}

var _ storage.AllocationCoordinator = (*AllocationCoordinator)(nil)

// NewAllocationCoordinatorWithClient wraps a shared Redis client without owning it.
func NewAllocationCoordinatorWithClient(client redis.UniversalClient) *AllocationCoordinator {
	return &AllocationCoordinator{client: client}
}

const allocationFenceKey = constants.AllocationKeyPrefix + "fence"

func allocationLockKey(name string) string {
	return constants.AllocationKeyPrefix + "lock:" + name
}

func allocationSlotsPrefix(gameID string) string {
	return constants.AllocationKeyPrefix + "slots:" + constants.GameOrDefault(gameID) + ":"
}

func allocationPlayerKey(gameID, userID string) string {
	return constants.AllocationKeyPrefix + "player:" + constants.GameOrDefault(gameID) + ":" + userID
}

func allocationAdmittedKey(gameID, serverID string) string {
	return constants.ServerRegistryKey + "admitted:" + constants.GameOrDefault(gameID) + ":" + serverID
}

func allocationTTLMillis(ttl time.Duration) (int64, error) {
	if ttl <= 0 {
		return 0, fmt.Errorf("storage: allocation TTL must be positive")
	}
	ms := int64((ttl-1)/time.Millisecond + 1)
	if ms > math.MaxInt64/int64(time.Millisecond) {
		return 0, fmt.Errorf("storage: allocation TTL is too large")
	}
	return ms, nil
}

var acquireAllocationLockScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then
    return '0'
end
redis.call('INCR', KEYS[2])
-- GET preserves the full int64 token: Lua numbers lose precision above 2^53.
local token = redis.call('GET', KEYS[2])
redis.call('SET', KEYS[1], token, 'NX', 'PX', ARGV[1])
return token
`)

var extendAllocationLockScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
    return 0
end
return redis.call('PEXPIRE', KEYS[1], ARGV[2])
`)

var releaseAllocationLockScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
    return 0
end
return redis.call('DEL', KEYS[1])
`)

// AcquireLock atomically issues an increasing token and performs SET NX PX.
func (c *AllocationCoordinator) AcquireLock(ctx context.Context, name string, ttl time.Duration) (storage.Lease, bool, error) {
	ms, err := allocationTTLMillis(ttl)
	if err != nil {
		return storage.Lease{}, false, err
	}
	value, err := acquireAllocationLockScript.Run(ctx, c.client, []string{allocationLockKey(name), allocationFenceKey}, ms).Text()
	if errors.Is(err, redis.Nil) {
		return storage.Lease{}, false, nil
	}
	if err != nil {
		return storage.Lease{}, false, fmt.Errorf("redis acquire allocation lock: %w", err)
	}
	if value == "0" {
		return storage.Lease{}, false, nil
	}
	token, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return storage.Lease{}, false, fmt.Errorf("redis decode allocation fencing token: %w", err)
	}
	if token <= 0 {
		return storage.Lease{}, false, fmt.Errorf("redis allocation fencing token must be positive")
	}
	return storage.Lease{Name: name, Token: token}, true, nil
}

// ExtendLock renews a lease only if its token still owns the lock.
func (c *AllocationCoordinator) ExtendLock(ctx context.Context, lease storage.Lease, ttl time.Duration) (bool, error) {
	ms, err := allocationTTLMillis(ttl)
	if err != nil {
		return false, err
	}
	if lease.Token <= 0 {
		return false, nil
	}
	result, err := extendAllocationLockScript.Run(ctx, c.client, []string{allocationLockKey(lease.Name)}, lease.Token, ms).Int64()
	if err != nil {
		return false, fmt.Errorf("redis extend allocation lock: %w", err)
	}
	return result == 1, nil
}

// ReleaseLock deletes a lease only if its token still owns the lock.
func (c *AllocationCoordinator) ReleaseLock(ctx context.Context, lease storage.Lease) (bool, error) {
	if lease.Token <= 0 {
		return false, nil
	}
	result, err := releaseAllocationLockScript.Run(ctx, c.client, []string{allocationLockKey(lease.Name)}, lease.Token).Int64()
	if err != nil {
		return false, fmt.Errorf("redis release allocation lock: %w", err)
	}
	return result == 1, nil
}

// KEYS[4] is the game-server-owned servers:id:{id} hash and KEYS[5] is its
// servers:admitted:{game}:{id} set; this gateway script only reads those keys.
var reserveAllocationSlotScript = redis.NewScript(`
-- Check fencing before pruning or writing anything.
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
    return {-1}
end
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local ttl = tonumber(ARGV[4])
local expires = now + ttl
redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now)

local function record(slots, server, existing)
    redis.call('ZADD', slots, expires, ARGV[3])
    -- A shorter new reservation must not expire other users' longer leases.
    if redis.call('PTTL', slots) < ttl then
        redis.call('PEXPIRE', slots, ttl)
    end
    redis.call('SET', KEYS[3], server, 'PX', ttl)
    return {1, server, expires, existing}
end

local previous = redis.call('GET', KEYS[3])
if previous then
    local slots = ARGV[7] .. previous
    redis.call('ZREMRANGEBYSCORE', slots, '-inf', now)
    local score = redis.call('ZSCORE', slots, ARGV[3])
    if score and tonumber(score) > now then
        return record(slots, previous, 1)
    end
end
-- Admitted users already occupy a committed slot, even after their reservation expires.
if redis.call('SISMEMBER', KEYS[5], ARGV[3]) == 1 then
    return record(KEYS[2], ARGV[2], 0)
end
local committed = math.max(tonumber(ARGV[6]), tonumber(redis.call('HGET', KEYS[4], 'player_count')) or 0)
local pending = 0
for _, user in ipairs(redis.call('ZRANGE', KEYS[2], 0, -1)) do
    if redis.call('SISMEMBER', KEYS[5], user) == 0 then
        pending = pending + 1
    end
end
if committed + pending >= tonumber(ARGV[5]) then
    return {-2}
end
return record(KEYS[2], ARGV[2], 0)
`)

// ReserveSlot atomically fences the holder and reuses live allocations. New users
// require room for max(req.PlayerCount, registry player_count) plus live reservations
// absent from the game server's admitted set. Already-admitted users retain their slot.
func (c *AllocationCoordinator) ReserveSlot(ctx context.Context, lease storage.Lease, req storage.SlotRequest) (storage.SlotReservation, error) {
	ms, err := allocationTTLMillis(req.TTL)
	if err != nil {
		return storage.SlotReservation{}, err
	}
	if req.PlayerCount < 0 {
		return storage.SlotReservation{}, fmt.Errorf("storage: allocation player count must be non-negative")
	}
	if lease.Token <= 0 {
		return storage.SlotReservation{}, fmt.Errorf("redis reserve allocation slot: %w", storage.ErrLeaseLost)
	}
	req.GameID = constants.GameOrDefault(req.GameID)
	prefix := allocationSlotsPrefix(req.GameID)
	values, err := reserveAllocationSlotScript.Run(ctx, c.client,
		[]string{allocationLockKey(lease.Name), prefix + req.ServerID, allocationPlayerKey(req.GameID, req.UserID),
			serverKey(req.ServerID), allocationAdmittedKey(req.GameID, req.ServerID)},
		lease.Token, req.ServerID, req.UserID, ms, req.Capacity, req.PlayerCount, prefix).Slice()
	if err != nil {
		return storage.SlotReservation{}, fmt.Errorf("redis reserve allocation slot: %w", err)
	}
	if len(values) == 1 {
		switch values[0] {
		case int64(-1):
			return storage.SlotReservation{}, fmt.Errorf("redis reserve allocation slot: %w", storage.ErrLeaseLost)
		case int64(-2):
			return storage.SlotReservation{}, fmt.Errorf("redis reserve allocation slot: %w", storage.ErrSlotFull)
		}
	}
	if len(values) != 4 || values[0] != int64(1) {
		return storage.SlotReservation{}, fmt.Errorf("redis reserve allocation slot: invalid script response")
	}
	serverID, serverOK := values[1].(string)
	expires, expiresOK := values[2].(int64)
	existing, existingOK := values[3].(int64)
	if !serverOK || !expiresOK || !existingOK {
		return storage.SlotReservation{}, fmt.Errorf("redis reserve allocation slot: invalid reservation response")
	}
	return storage.SlotReservation{GameID: req.GameID, ServerID: serverID, UserID: req.UserID, ExpiresAt: time.UnixMilli(expires), Existing: existing == 1}, nil
}

var lookupAllocationSlotScript = redis.NewScript(`
local server = redis.call('GET', KEYS[1])
if not server then
    return false
end
local slots = ARGV[1] .. server
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', slots, '-inf', now)
local score = redis.call('ZSCORE', slots, ARGV[2])
if not score or tonumber(score) <= now then
    redis.call('DEL', KEYS[1])
    return false
end
return {server, tonumber(score)}
`)

// LookupReservation atomically reads a live reservation without refreshing its TTL.
func (c *AllocationCoordinator) LookupReservation(ctx context.Context, gameID, userID string) (storage.SlotReservation, error) {
	gameID = constants.GameOrDefault(gameID)
	values, err := lookupAllocationSlotScript.Run(ctx, c.client, []string{allocationPlayerKey(gameID, userID)}, allocationSlotsPrefix(gameID), userID).Slice()
	if errors.Is(err, redis.Nil) {
		return storage.SlotReservation{}, fmt.Errorf("redis lookup allocation reservation: %w", storage.ErrNotFound)
	}
	if err != nil {
		return storage.SlotReservation{}, fmt.Errorf("redis lookup allocation reservation: %w", err)
	}
	if len(values) != 2 {
		return storage.SlotReservation{}, fmt.Errorf("redis lookup allocation reservation: invalid script response")
	}
	serverID, serverOK := values[0].(string)
	expires, expiresOK := values[1].(int64)
	if !serverOK || !expiresOK {
		return storage.SlotReservation{}, fmt.Errorf("redis lookup allocation reservation: invalid reservation response")
	}
	return storage.SlotReservation{GameID: gameID, ServerID: serverID, UserID: userID, ExpiresAt: time.UnixMilli(expires), Existing: true}, nil
}

var releaseAllocationSlotScript = redis.NewScript(`
redis.call('ZREM', KEYS[1], ARGV[1])
if redis.call('GET', KEYS[2]) == ARGV[2] then
    redis.call('DEL', KEYS[2])
end
return 1
`)

// ReleaseSlot removes membership and deletes the player index only for this server.
func (c *AllocationCoordinator) ReleaseSlot(ctx context.Context, gameID, serverID, userID string) error {
	if err := releaseAllocationSlotScript.Run(ctx, c.client,
		[]string{allocationSlotsPrefix(gameID) + serverID, allocationPlayerKey(gameID, userID)}, userID, serverID).Err(); err != nil {
		return fmt.Errorf("redis release allocation slot: %w", err)
	}
	return nil
}
