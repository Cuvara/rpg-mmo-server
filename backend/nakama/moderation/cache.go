package moderation

import (
	"container/list"
	"context"
	"sync"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// CacheTTL bounds how stale a chat-path lookup may be (ADR-37 decision 2).
const CacheTTL = 10 * time.Second

// maxCacheEntries bounds memory: the oldest entry is evicted beyond it. It is a
// variable only so a test can lower it.
var maxCacheEntries = 100000

type cacheKey struct{ game, userID string }

type cacheEntry struct {
	key     cacheKey
	status  Status
	expires time.Time
}

// Cache bounds the staleness of chat-path lookups in one process. Use one Cache
// with one stable Reader; auth and gateway checks use the uncached lookups.
// Entries hold the until values of the status, so a cached restriction still
// ends at its own expiry. A read error is never cached and fails closed. The
// zero value is ready for use with CacheTTL.
type Cache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[cacheKey]*list.Element
	ordered list.List // oldest first; every entry has the same TTL
}

// NewCache returns a cache; a ttl <= 0 selects CacheTTL.
func NewCache(ttl time.Duration) *Cache {
	if ttl <= 0 {
		ttl = CacheTTL
	}
	return &Cache{ttl: ttl}
}

// evictExpiredLocked drops entries whose TTL has passed; the list is ordered by
// insertion so the expired ones are at the front.
func (c *Cache) evictExpiredLocked(at time.Time) {
	for front := c.ordered.Front(); front != nil; front = c.ordered.Front() {
		entry := front.Value.(cacheEntry)
		if at.Before(entry.expires) {
			return
		}
		delete(c.entries, entry.key)
		c.ordered.Remove(front)
	}
}

func (c *Cache) status(ctx context.Context, r Reader, game, userID string) (Status, error) {
	key := cacheKey{constants.GameOrDefault(game), userID}
	c.mu.Lock()
	at := now()
	if c.ttl <= 0 {
		c.ttl = CacheTTL
	}
	if c.entries == nil {
		c.entries = make(map[cacheKey]*list.Element)
	}
	c.evictExpiredLocked(at)
	if element, ok := c.entries[key]; ok {
		status := element.Value.(cacheEntry).status.derive(at)
		c.mu.Unlock()
		return status, nil
	}
	c.mu.Unlock()

	// The storage read happens outside the lock so a slow read does not stall
	// every other lookup; concurrent misses may read twice, which is harmless.
	status, err := GetStatus(ctx, r, game, userID, at)
	if err != nil {
		return status, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[key]; ok {
		c.ordered.Remove(element)
	}
	for len(c.entries) >= maxCacheEntries {
		front := c.ordered.Front()
		delete(c.entries, front.Value.(cacheEntry).key)
		c.ordered.Remove(front)
	}
	c.entries[key] = c.ordered.PushBack(cacheEntry{key: key, status: status, expires: at.Add(c.ttl)})
	return status, nil
}

// IsBanned reports whether the game ban for game or the account ban is active.
func (c *Cache) IsBanned(ctx context.Context, r Reader, game, userID string) (bool, error) {
	status, err := c.status(ctx, r, game, userID)
	return status.Banned, err
}

// IsMuted reports whether the game mute is active. A banned user must also be
// refused; call IsBanned too.
func (c *Cache) IsMuted(ctx context.Context, r Reader, game, userID string) (bool, error) {
	status, err := c.status(ctx, r, game, userID)
	return status.Muted, err
}
