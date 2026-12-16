package redisstore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/redis/go-redis/v9"
)

// Compile-time checks that the Redis implementations satisfy the shared interfaces.
var (
	_ storage.SessionStore          = (*SessionStore)(nil)
	_ storage.SessionOwnershipStore = (*SessionStore)(nil)
	_ storage.ServerRegistry        = (*ServerRegistry)(nil)
	_ storage.EventStream           = (*EventStream)(nil)
)

// NewRedisClient and the client tuning defaults live in client.go.

// --- RedisSessionStore ---

// RedisSessionStore is a Redis-backed SessionStore. Keys are used verbatim;
// callers build them with constants.SessionKeyPrefix + userID.
type SessionStore struct {
	client redis.UniversalClient
	owned  bool // true when the client was created by this store
}

func sessionTTLMillis(ttl time.Duration) (int64, error) {
	if ttl <= 0 {
		return 0, fmt.Errorf("storage: session TTL must be positive")
	}
	ms := int64((ttl-1)/time.Millisecond + 1)
	if ms > math.MaxInt64/int64(time.Millisecond) {
		return 0, fmt.Errorf("storage: session TTL is too large")
	}
	return ms, nil
}

var sessionSwapScript = redis.NewScript(`
local prev = redis.call('GET', KEYS[1])
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return prev
`)
var sessionSetIfOwnerScript = redis.NewScript(`
if ARGV[2] == '' then return 0 end
local raw = redis.call('GET', KEYS[1]); if not raw then return 0 end
local ok, obj = pcall(cjson.decode, raw)
if not ok or type(obj) ~= 'table' or type(obj.owner_token) ~= 'string' or obj.owner_token ~= ARGV[2] then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[3]); return 1
`)
var sessionRefreshIfOwnerScript = redis.NewScript(`
if ARGV[1] == '' then return 0 end
local raw = redis.call('GET', KEYS[1]); if not raw then return 0 end
local ok, obj = pcall(cjson.decode, raw)
if not ok or type(obj) ~= 'table' or type(obj.owner_token) ~= 'string' or obj.owner_token ~= ARGV[1] then return 0 end
redis.call('PEXPIRE', KEYS[1], ARGV[2]); return 1
`)
var sessionDeleteIfOwnerScript = redis.NewScript(`
if ARGV[1] == '' then return 0 end
local raw = redis.call('GET', KEYS[1]); if not raw then return 0 end
local ok, obj = pcall(cjson.decode, raw)
if not ok or type(obj) ~= 'table' or type(obj.owner_token) ~= 'string' or obj.owner_token ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[1]); return 1
`)

// Swap atomically replaces the session, returning nil when no live value existed.
func (s *SessionStore) Swap(ctx context.Context, key string, value []byte, ttl time.Duration) ([]byte, error) {
	ms, err := sessionTTLMillis(ttl)
	if err != nil {
		return nil, err
	}
	prev, err := sessionSwapScript.Run(ctx, s.client, []string{key}, value, ms).Text()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("redis swap session %s: %w", key, err)
	}
	return []byte(prev), nil
}

// SetIfOwner atomically replaces the value and TTL while token owns the session.
func (s *SessionStore) SetIfOwner(ctx context.Context, key, token string, value []byte, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, nil
	}
	ms, err := sessionTTLMillis(ttl)
	if err != nil {
		return false, err
	}
	n, err := sessionSetIfOwnerScript.Run(ctx, s.client, []string{key}, value, token, ms).Int()
	return n == 1, err
}

// RefreshIfOwner atomically renews the TTL while token owns the session.
func (s *SessionStore) RefreshIfOwner(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, nil
	}
	ms, err := sessionTTLMillis(ttl)
	if err != nil {
		return false, err
	}
	n, err := sessionRefreshIfOwnerScript.Run(ctx, s.client, []string{key}, token, ms).Int()
	return n == 1, err
}

// DeleteIfOwner atomically deletes the session while token owns it.
func (s *SessionStore) DeleteIfOwner(ctx context.Context, key, token string) (bool, error) {
	n, err := sessionDeleteIfOwnerScript.Run(ctx, s.client, []string{key}, token).Int()
	return n == 1, err
}

// NewRedisSessionStore connects to Redis at addr and returns a SessionStore.
func NewSessionStore(addr, password string) *SessionStore {
	return &SessionStore{client: NewRedisClient(addr, password), owned: true}
}

// NewRedisSessionStoreWithClient wraps an existing client (shared pool, tests).
// Close does not shut the client down.
func NewSessionStoreWithClient(client redis.UniversalClient) *SessionStore {
	return &SessionStore{client: client}
}

// Set writes the session value with the given TTL.
func (s *SessionStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := s.client.Set(ctx, key, value, ttl).Err(); err != nil {
		return fmt.Errorf("redis set session %s: %w", key, err)
	}
	return nil
}

// Get reads the session value. Returns ErrNotFound when missing or expired.
func (s *SessionStore) Get(ctx context.Context, key string) ([]byte, error) {
	val, err := s.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("session %s: %w", key, storage.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("redis get session %s: %w", key, err)
	}
	return val, nil
}

// Delete removes the session.
func (s *SessionStore) Delete(ctx context.Context, key string) error {
	if err := s.client.Del(ctx, key).Err(); err != nil {
		return fmt.Errorf("redis del session %s: %w", key, err)
	}
	return nil
}

// Refresh extends the TTL of an existing session without rewriting the value.
// Returns ErrNotFound when the key is gone.
func (s *SessionStore) Refresh(ctx context.Context, key string, ttl time.Duration) error {
	ok, err := s.client.Expire(ctx, key, ttl).Result()
	if err != nil {
		return fmt.Errorf("redis expire session %s: %w", key, err)
	}
	if !ok {
		return fmt.Errorf("session %s: %w", key, storage.ErrNotFound)
	}
	return nil
}

// Close releases the underlying client if this store created it.
func (s *SessionStore) Close() error {
	if !s.owned {
		return nil
	}
	if err := s.client.Close(); err != nil {
		return fmt.Errorf("close redis client: %w", err)
	}
	return nil
}
