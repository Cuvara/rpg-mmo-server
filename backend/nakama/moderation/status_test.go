package moderation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/runtime"
)

func TestGetStatusCombinesScopes(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	future, later := at.Unix()+100, at.Unix()+500
	past := at.Unix() - 1
	tests := []struct {
		name    string
		game    *GameRecord
		account *AccountRecord
		want    Status
	}{
		{name: "no records", want: Status{}},
		{name: "game ban", game: &GameRecord{BanUntil: future},
			want: Status{Banned: true, GameBanned: true, BanUntil: future, GameBanUntil: future}},
		{name: "account ban", account: &AccountRecord{BanUntil: later, NativeBan: true},
			want: Status{Banned: true, AccountBanned: true, BanUntil: later, AccountBanUntil: later}},
		{name: "both bans, later wins", game: &GameRecord{BanUntil: future}, account: &AccountRecord{BanUntil: later},
			want: Status{Banned: true, GameBanned: true, AccountBanned: true, BanUntil: later, GameBanUntil: future, AccountBanUntil: later}},
		{name: "permanent game ban beats timed account ban", game: &GameRecord{BanUntil: PermanentUntil}, account: &AccountRecord{BanUntil: later},
			want: Status{Banned: true, GameBanned: true, AccountBanned: true, BanUntil: PermanentUntil, GameBanUntil: PermanentUntil, AccountBanUntil: later}},
		{name: "mute only", game: &GameRecord{MuteUntil: future},
			want: Status{Muted: true, MuteUntil: future}},
		{name: "expired everything", game: &GameRecord{BanUntil: past, MuteUntil: past}, account: &AccountRecord{BanUntil: past, NativeBan: true},
			want: Status{}},
		{name: "account ban does not mute", account: &AccountRecord{BanUntil: PermanentUntil},
			want: Status{Banned: true, AccountBanned: true, BanUntil: PermanentUntil, AccountBanUntil: PermanentUntil}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeStore()
			if tt.game != nil {
				seedGame(t, f, "game-a", testUser, *tt.game)
			}
			if tt.account != nil {
				seedAccount(t, f, testUser, *tt.account)
			}
			got, err := GetStatus(ctx, f, "game-a", testUser, now())
			if err != nil || got != tt.want {
				t.Fatalf("status = %+v, %v\nwant     %+v", got, err, tt.want)
			}
			if f.Calls(nkfake.MethodStorageRead) != 1 {
				t.Fatalf("reads = %d, want 1 (both scopes in one read)", f.Calls(nkfake.MethodStorageRead))
			}
			if banned, err := IsBanned(ctx, f, "game-a", testUser); err != nil || banned != tt.want.Banned {
				t.Fatalf("IsBanned = %v, %v", banned, err)
			}
			if muted, err := IsMuted(ctx, f, "game-a", testUser); err != nil || muted != tt.want.Muted {
				t.Fatalf("IsMuted = %v, %v", muted, err)
			}
		})
	}
}

func TestLookupsFailClosed(t *testing.T) {
	coreClock(t)
	ctx := context.Background()
	tests := []struct {
		name  string
		setup func(*fakeStore)
		user  string
	}{
		{name: "read error", user: testUser, setup: func(f *fakeStore) { f.FailOn(nkfake.MethodStorageRead, errors.New("db down"), -1) }},
		{name: "corrupt game record", user: testUser, setup: func(f *fakeStore) {
			f.Put(Collection("game-a", RecordCollection), RecordKey, testUser, "{not json")
		}},
		{name: "corrupt account record", user: testUser, setup: func(f *fakeStore) {
			f.Put(AccountRecordCollection, RecordKey, testUser, "[]")
		}},
		{name: "native ban without timer", user: testUser, setup: func(f *fakeStore) {
			f.Put(AccountRecordCollection, RecordKey, testUser, `{"ban_until":0,"native_ban":true}`)
		}},
		{name: "negative timer", user: testUser, setup: func(f *fakeStore) {
			f.Put(Collection("game-a", RecordCollection), RecordKey, testUser, `{"ban_until":-5}`)
		}},
		{name: "empty user", user: " ", setup: func(*fakeStore) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeStore()
			tt.setup(f)
			status, err := GetStatus(ctx, f, "game-a", tt.user, now())
			if err == nil || !status.Banned || !status.Muted {
				t.Fatalf("GetStatus = %+v, %v, want fail-closed error", status, err)
			}
			if banned, err := IsBanned(ctx, f, "game-a", tt.user); err == nil || !banned {
				t.Fatalf("IsBanned = %v, %v", banned, err)
			}
			if muted, err := IsMuted(ctx, f, "game-a", tt.user); err == nil || !muted {
				t.Fatalf("IsMuted = %v, %v", muted, err)
			}
		})
	}
}

func TestStorageErrorMapping(t *testing.T) {
	if err := storageError("op", runtime.ErrStorageRejectedVersion); !errors.Is(err, ErrAborted) {
		t.Fatalf("version conflict = %v, want ErrAborted", err)
	}
	if err := storageError("op", errors.New("boom")); !errors.Is(err, ErrInternal) {
		t.Fatalf("other error = %v, want ErrInternal", err)
	}
}

func TestCacheTTL(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	f := newFakeStore()
	cache := NewCache(0)
	if cache.ttl != CacheTTL || CacheTTL != 10*time.Second {
		t.Fatalf("default ttl = %v, CacheTTL = %v", cache.ttl, CacheTTL)
	}
	reads := func() int { return f.Calls(nkfake.MethodStorageRead) }

	banned, err := cache.IsBanned(ctx, f, "game-a", testUser)
	if err != nil || banned || reads() != 1 {
		t.Fatalf("first lookup: banned=%v err=%v reads=%d", banned, err, reads())
	}
	// A ban issued now is invisible to the cache until the TTL has passed.
	if err := Ban(ctx, f, "game-a", testUser, "operator", "abuse", PermanentUntil, ScopeGame); err != nil {
		t.Fatal(err)
	}
	baseReads := reads()
	*at = at.Add(CacheTTL - time.Second)
	if banned, _ := cache.IsBanned(ctx, f, "game-a", testUser); banned || reads() != baseReads {
		t.Fatalf("inside the TTL: banned=%v reads=%d want a cached miss", banned, reads()-baseReads)
	}
	*at = at.Add(time.Second)
	if banned, err := cache.IsBanned(ctx, f, "game-a", testUser); err != nil || !banned || reads() != baseReads+1 {
		t.Fatalf("after the TTL: banned=%v err=%v reads=%d", banned, err, reads()-baseReads)
	}
	// Muted comes from the same entry.
	if muted, err := cache.IsMuted(ctx, f, "game-a", testUser); err != nil || muted || reads() != baseReads+1 {
		t.Fatalf("IsMuted = %v, %v, reads %d", muted, err, reads()-baseReads)
	}
}

func TestCacheCachedBanStillExpires(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	f := newFakeStore()
	if err := Ban(ctx, f, "game-a", testUser, "operator", "abuse", at.Unix()+5, ScopeGame); err != nil {
		t.Fatal(err)
	}
	cache := NewCache(time.Minute)
	if banned, err := cache.IsBanned(ctx, f, "game-a", testUser); err != nil || !banned {
		t.Fatalf("banned = %v, %v", banned, err)
	}
	reads := f.Calls(nkfake.MethodStorageRead)
	*at = at.Add(6 * time.Second)
	if banned, err := cache.IsBanned(ctx, f, "game-a", testUser); err != nil || banned || f.Calls(nkfake.MethodStorageRead) != reads {
		t.Fatalf("cached ban did not expire by itself: banned=%v err=%v", banned, err)
	}
}

func TestCacheKeysAndErrors(t *testing.T) {
	coreClock(t)
	ctx := context.Background()
	f := newFakeStore()
	cache := NewCache(time.Minute)
	if err := Ban(ctx, f, "game-a", testUser, "operator", "abuse", PermanentUntil, ScopeGame); err != nil {
		t.Fatal(err)
	}
	if banned, _ := cache.IsBanned(ctx, f, "game-a", testUser); !banned {
		t.Fatal("game-a ban not seen")
	}
	if banned, _ := cache.IsBanned(ctx, f, "game-b", testUser); banned {
		t.Fatal("cache shared a ban across games")
	}
	if banned, _ := cache.IsBanned(ctx, f, "game-a", "user-2"); banned {
		t.Fatal("cache shared a ban across users")
	}
	// An error fails closed and is not cached.
	f.FailOn(nkfake.MethodStorageRead, errors.New("db down"), 1)
	banned, err := cache.IsBanned(ctx, f, "game-c", testUser)
	if err == nil || !banned {
		t.Fatalf("error lookup = %v, %v", banned, err)
	}
	if banned, err := cache.IsBanned(ctx, f, "game-c", testUser); err != nil || banned {
		t.Fatalf("error was cached: %v, %v", banned, err)
	}
	// The zero value works.
	var zero Cache
	if banned, err := zero.IsBanned(ctx, f, "game-a", testUser); err != nil || !banned {
		t.Fatalf("zero cache = %v, %v", banned, err)
	}
}

func TestCacheBoundedAndConcurrent(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	f := newFakeStore()
	previous := maxCacheEntries
	maxCacheEntries = 8
	t.Cleanup(func() { maxCacheEntries = previous })
	cache := NewCache(time.Minute)

	var group sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for i := 0; i < 50; i++ {
				user := "user-" + string(rune('a'+(worker*7+i)%26))
				if _, err := cache.IsBanned(ctx, f, "game-a", user); err != nil {
					t.Error(err)
				}
				if _, err := cache.IsMuted(ctx, f, "game-a", user); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	group.Wait()
	cache.mu.Lock()
	size, listed := len(cache.entries), cache.ordered.Len()
	cache.mu.Unlock()
	if size > maxCacheEntries || size != listed {
		t.Fatalf("entries = %d, list = %d, limit %d", size, listed, maxCacheEntries)
	}
	// Expired entries are dropped on access.
	*at = at.Add(2 * time.Minute)
	if _, err := cache.IsBanned(ctx, f, "game-a", "fresh"); err != nil {
		t.Fatal(err)
	}
	cache.mu.Lock()
	size = len(cache.entries)
	cache.mu.Unlock()
	if size != 1 {
		t.Fatalf("expired entries kept: %d", size)
	}
}
