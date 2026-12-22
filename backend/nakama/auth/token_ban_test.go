package auth

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/character"
	"github.com/duycuong/rpg-mmo/nakama/moderation"
	"github.com/heroiclabs/nakama-common/api"
)

// seedModeration stores a moderation record with a storage version, which the
// moderation reader requires. collection is a final storage name.
func seedModeration(t *testing.T, store *mockStore, collection, userID string, record any) {
	t.Helper()
	value, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	store.objects[storageKey(collection, moderation.RecordKey, userID)] = &api.StorageObject{
		Collection: collection,
		Key:        moderation.RecordKey,
		UserId:     userID,
		Value:      string(value),
		Version:    "v1",
	}
}

func TestGatewayTokenBan(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()

	type seed struct {
		collection string
		record     any
	}
	gameBan := func(game string, until int64) seed {
		return seed{moderation.Collection(game, moderation.RecordCollection), moderation.GameRecord{BanUntil: until, Reason: "test", Actor: "op"}}
	}
	accountBan := func(until int64, native bool) seed {
		return seed{moderation.AccountRecordCollection, moderation.AccountRecord{BanUntil: until, Reason: "test", Actor: "op", NativeBan: native}}
	}

	tests := []struct {
		name     string
		game     string // session game; "" is the default game
		seeds    []seed
		readErr  error
		nilStore bool
		wantErr  error
	}{
		{name: "unbanned user", game: "foo"},
		{name: "unbanned user in default game", game: ""},
		{name: "game ban refuses", game: "foo", seeds: []seed{gameBan("foo", future)}, wantErr: ErrBanned},
		{name: "default game ban refuses", game: "", seeds: []seed{gameBan("cuvara", future)}, wantErr: ErrBanned},
		{name: "permanent game ban refuses", game: "foo", seeds: []seed{gameBan("foo", moderation.PermanentUntil)}, wantErr: ErrBanned},
		{name: "permanent account ban refuses", game: "foo", seeds: []seed{accountBan(moderation.PermanentUntil, true)}, wantErr: ErrBanned},
		{name: "permanent account ban refuses default game", game: "", seeds: []seed{accountBan(moderation.PermanentUntil, true)}, wantErr: ErrBanned},
		{name: "timed account ban refuses", game: "foo", seeds: []seed{accountBan(future, true)}, wantErr: ErrBanned},
		{name: "expired game ban allowed", game: "foo", seeds: []seed{gameBan("foo", past)}},
		{name: "expired account ban allowed", game: "foo", seeds: []seed{accountBan(past, true)}},
		{name: "ban in another game allowed (default session)", game: "", seeds: []seed{gameBan("foo", future)}},
		{name: "ban in another game allowed (scoped session)", game: "foo", seeds: []seed{gameBan("cuvara", future)}},
		{name: "expired game ban does not hide active account ban", game: "foo", seeds: []seed{gameBan("foo", past), accountBan(future, true)}, wantErr: ErrBanned},
		{name: "read error fails closed", game: "foo", readErr: errStorage, wantErr: ErrInternal},
		{name: "read error fails closed in default game", game: "", readErr: errStorage, wantErr: ErrInternal},
		{name: "nil store fails closed", game: "foo", nilStore: true, wantErr: ErrInternal},
		{name: "nil store fails closed in default game", game: "", nilStore: true, wantErr: ErrInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := t.Name()
			store := newMockStore()
			store.readErr = tt.readErr
			for _, s := range tt.seeds {
				seedModeration(t, store, s.collection, user, s.record)
			}
			var roster character.Store = store
			if tt.nilStore {
				roster = nil
			}
			output, err := gatewayToken(gameTokenContext(user, tt.game, "cuvara,foo"), noopLogger{}, roster, "")
			if tt.wantErr != nil {
				if err != tt.wantErr || output != "" {
					t.Fatalf("gatewayToken = %q, %v; want empty output, %v", output, err, tt.wantErr)
				}
				if len(store.writes) != 0 {
					t.Fatalf("refused call wrote %d objects, want 0", len(store.writes))
				}
				return
			}
			if err != nil {
				t.Fatalf("gatewayToken: %v", err)
			}
			response, claims := decodeGameToken(t, output, "game-token-secret")
			if claims.UserID != user || response.UserID != user {
				t.Fatalf("user claim/echo = %q/%q, want %q", claims.UserID, response.UserID, user)
			}
		})
	}
}

// A corrupt moderation record must fail closed, not pass as "no ban".
func TestGatewayTokenBan_CorruptRecordFailsClosed(t *testing.T) {
	user := t.Name()
	store := newMockStore()
	store.objects[storageKey(moderation.AccountRecordCollection, moderation.RecordKey, user)] = &api.StorageObject{
		Collection: moderation.AccountRecordCollection,
		Key:        moderation.RecordKey,
		UserId:     user,
		Value:      "{bad-json",
		Version:    "v1",
	}
	output, err := gatewayToken(gameTokenContext(user, "foo", "cuvara,foo"), noopLogger{}, store, "")
	if err != ErrInternal || output != "" {
		t.Fatalf("gatewayToken = %q, %v; want empty output, %v", output, err, ErrInternal)
	}
}

// A banned caller is refused before a character ownership check or a profile
// write: nothing is created for a user who may not play.
func TestGatewayTokenBan_RefusedBeforeSideEffects(t *testing.T) {
	user := t.Name()
	store := newMockStore()
	seedModeration(t, store, moderation.Collection("foo", moderation.RecordCollection), user,
		moderation.GameRecord{BanUntil: time.Now().Add(time.Hour).Unix()})
	output, err := gatewayToken(gameTokenContext(user, "foo", "cuvara,foo"), noopLogger{}, store, `{"character_id":"c-1"}`)
	if err != ErrBanned || output != "" {
		t.Fatalf("gatewayToken = %q, %v; want empty output, %v", output, err, ErrBanned)
	}
	if len(store.writes) != 0 {
		t.Fatalf("banned call wrote %d objects, want 0 (no profile for a banned user)", len(store.writes))
	}
	if store.readCalls != 1 {
		t.Fatalf("banned call read storage %d times, want 1 (moderation only)", store.readCalls)
	}
}

func TestErrBannedCode(t *testing.T) {
	if ErrBanned.Code != 7 {
		t.Fatalf("ErrBanned code = %d, want 7 (PermissionDenied)", ErrBanned.Code)
	}
}
