package moderation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/duycuong/rpg-mmo/shared/storage"
)

// CursorStore persists the poller's cursor of each stream. A stream is named
// by (scope, game); the account stream uses the default game id.
type CursorStore interface {
	// Load returns the stored cursor. found is false when none is stored; an
	// error means the store could not answer, which is not the same thing.
	Load(ctx context.Context, scope, game string) (cursor string, found bool, err error)
	// Save stores the cursor of a stream.
	Save(ctx context.Context, scope, game, cursor string) error
}

// CursorKeyPrefix prefixes every cursor key in the session store.
const CursorKeyPrefix = "gateway:moderation_cursor:"

// DefaultCursorTTL is the life of a stored cursor. The poller re-saves a live
// cursor well inside it, so only the keys of a gateway id that stopped running
// expire.
const DefaultCursorTTL = 7 * 24 * time.Hour

// CursorKey is the session-store key of one stream's cursor:
// gateway:moderation_cursor:{gatewayID}:{scope}:{game}.
func CursorKey(gatewayID, scope, game string) string {
	return CursorKeyPrefix + gatewayID + ":" + scope + ":" + game
}

// SessionStoreCursors keeps cursors in a shared/storage.SessionStore: Redis in
// production, memory in development. Keys are per gateway id, so a gateway
// restarted with the same --instance-id resumes its own cursors.
type SessionStoreCursors struct {
	store     storage.SessionStore
	gatewayID string
	ttl       time.Duration
}

var _ CursorStore = (*SessionStoreCursors)(nil)

// NewSessionStoreCursors builds a cursor store. ttl <= 0 means
// DefaultCursorTTL.
func NewSessionStoreCursors(store storage.SessionStore, gatewayID string, ttl time.Duration) *SessionStoreCursors {
	if ttl <= 0 {
		ttl = DefaultCursorTTL
	}
	return &SessionStoreCursors{store: store, gatewayID: gatewayID, ttl: ttl}
}

// Load implements CursorStore. A missing key (storage.ErrNotFound) is "not
// found", not an error.
func (s *SessionStoreCursors) Load(ctx context.Context, scope, game string) (string, bool, error) {
	key := CursorKey(s.gatewayID, scope, game)
	value, err := s.store.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("moderation cursor: load %s: %w", key, err)
	}
	return string(value), true, nil
}

// Save implements CursorStore.
func (s *SessionStoreCursors) Save(ctx context.Context, scope, game, cursor string) error {
	key := CursorKey(s.gatewayID, scope, game)
	if err := s.store.Set(ctx, key, []byte(cursor), s.ttl); err != nil {
		return fmt.Errorf("moderation cursor: save %s: %w", key, err)
	}
	return nil
}
