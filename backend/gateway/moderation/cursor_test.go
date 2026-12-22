package moderation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/storage"
)

// recordingStore is a SessionStore that records the ttl of each Set and can
// fail Get with a chosen error.
type recordingStore struct {
	*storage.MemorySessionStore
	ttl    map[string]time.Duration
	getErr error
}

func (r *recordingStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	r.ttl[key] = ttl
	return r.MemorySessionStore.Set(ctx, key, value, ttl)
}

func (r *recordingStore) Get(ctx context.Context, key string) ([]byte, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	return r.MemorySessionStore.Get(ctx, key)
}

func TestCursorKey(t *testing.T) {
	tests := []struct {
		gw, scope, game, want string
	}{
		{"gw-1", ScopeGame, "cuvara", "gateway:moderation_cursor:gw-1:game:cuvara"},
		{"gw-1", ScopeAccount, "cuvara", "gateway:moderation_cursor:gw-1:account:cuvara"},
		{"gateway-abc", ScopeGame, "g2", "gateway:moderation_cursor:gateway-abc:game:g2"},
	}
	for _, tt := range tests {
		if got := CursorKey(tt.gw, tt.scope, tt.game); got != tt.want {
			t.Errorf("CursorKey(%q,%q,%q) = %q, want %q", tt.gw, tt.scope, tt.game, got, tt.want)
		}
	}
}

func TestSessionStoreCursors(t *testing.T) {
	tests := []struct {
		name    string
		ttl     time.Duration
		wantTTL time.Duration
	}{
		{name: "default ttl", ttl: 0, wantTTL: DefaultCursorTTL},
		{name: "explicit ttl", ttl: time.Hour, wantTTL: time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			store := &recordingStore{MemorySessionStore: storage.NewMemorySessionStore(), ttl: map[string]time.Duration{}}
			cursors := NewSessionStoreCursors(store, "gw-1", tt.ttl)

			if cursor, found, err := cursors.Load(ctx, ScopeGame, "cuvara"); err != nil || found || cursor != "" {
				t.Fatalf("missing key: cursor %q found %v err %v", cursor, found, err)
			}
			if err := cursors.Save(ctx, ScopeGame, "cuvara", "c1"); err != nil {
				t.Fatalf("Save: %v", err)
			}
			cursor, found, err := cursors.Load(ctx, ScopeGame, "cuvara")
			if err != nil || !found || cursor != "c1" {
				t.Fatalf("Load = %q %v %v", cursor, found, err)
			}
			if got := store.ttl[CursorKey("gw-1", ScopeGame, "cuvara")]; got != tt.wantTTL {
				t.Fatalf("ttl = %v, want %v", got, tt.wantTTL)
			}
			// Streams and gateway ids do not share keys.
			if _, found, _ := cursors.Load(ctx, ScopeAccount, "cuvara"); found {
				t.Fatal("account stream sees the game stream's cursor")
			}
			if _, found, _ := NewSessionStoreCursors(store, "gw-2", 0).Load(ctx, ScopeGame, "cuvara"); found {
				t.Fatal("another gateway id sees this gateway's cursor")
			}
		})
	}
}

func TestSessionStoreCursorsLoadError(t *testing.T) {
	store := &recordingStore{MemorySessionStore: storage.NewMemorySessionStore(), ttl: map[string]time.Duration{},
		getErr: errors.New("connection refused")}
	_, found, err := NewSessionStoreCursors(store, "gw-1", 0).Load(context.Background(), ScopeGame, "cuvara")
	if err == nil || found {
		t.Fatalf("store failure reported as found=%v err=%v; must be an error", found, err)
	}
	store.getErr = storage.ErrNotFound
	if _, found, err := NewSessionStoreCursors(store, "gw-1", 0).Load(context.Background(), ScopeGame, "cuvara"); err != nil || found {
		t.Fatalf("ErrNotFound reported as found=%v err=%v; must be not found", found, err)
	}
}
