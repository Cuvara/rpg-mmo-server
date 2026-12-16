package session

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
)

func TestClaimGameSessionOwnership(t *testing.T) {
	ctx := context.Background()
	for backend, mgr := range newManagers(t) {
		for _, tc := range []struct {
			name, raw string
			absent    bool
		}{
			{"absent", "", true},
			{"owned", `{"gateway_id":"old","owner_token":"previous","server_id":"server","join_token_jti":"jti"}`, false},
			{"legacy", `{"gateway_id":"old"}`, false},
			{"malformed", `{invalid`, false},
			{"nonobject", `[]`, false},
		} {
			t.Run(backend+"/"+tc.name, func(t *testing.T) {
				m := NewSessionManager(mgr.store, "new")
				if !tc.absent {
					if err := mgr.store.Set(ctx, GameSessionKey("foo", tc.name), []byte(tc.raw), time.Hour); err != nil {
						t.Fatal(err)
					}
				}
				token, prev, err := m.ClaimGameSession(ctx, "foo", tc.name)
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := hex.DecodeString(token)
				if err != nil || len(decoded) != 16 {
					t.Fatalf("owner token = %q, %v", token, err)
				}
				if (prev == nil) != tc.absent {
					t.Fatalf("previous = %+v", prev)
				}
				if tc.name == "owned" && (prev.OwnerToken != "previous" || prev.JoinTokenJTI != "jti") {
					t.Fatalf("previous = %+v", prev)
				}
				if (tc.name == "malformed" || tc.name == "nonobject") && *prev != (SessionData{}) {
					t.Fatalf("invalid previous = %+v", prev)
				}
				sd, err := m.GetGameSession(ctx, "foo", tc.name)
				if err != nil || sd.OwnerToken != token || sd.GatewayID != "new" || sd.CreatedAt == 0 || sd.LastActivity == 0 {
					t.Fatalf("claimed = %+v, %v", sd, err)
				}
				next, old, err := m.ClaimGameSession(ctx, "foo", tc.name)
				if err != nil || next == token || old == nil || old.OwnerToken != token {
					t.Fatalf("reclaim = %q, %+v, %v", next, old, err)
				}
			})
		}
	}
}

func TestOwnedGameSessionOperations(t *testing.T) {
	ctx := context.Background()
	for backend, mgr := range newManagers(t) {
		for _, game := range []string{constants.DefaultGameID, "foo"} {
			for _, operation := range []string{"refresh", "update", "release"} {
				for _, match := range []bool{false, true} {
					name := backend + "/" + game + "/" + operation
					if match {
						name += "/owner"
					} else {
						name += "/superseded"
					}
					t.Run(name, func(t *testing.T) {
						token, _, err := mgr.ClaimGameSession(ctx, game, name)
						if err != nil {
							t.Fatal(err)
						}
						owner := token
						if !match {
							owner, _, err = mgr.ClaimGameSession(ctx, game, name)
							if err != nil {
								t.Fatal(err)
							}
						}
						mutated := false
						var ok bool
						switch operation {
						case "refresh":
							ok, err = mgr.RefreshOwnedGameSession(ctx, game, name, token)
						case "update":
							ok, err = mgr.UpdateOwnedGameSession(ctx, game, name, token, func(sd *SessionData) {
								mutated = true
								sd.ServerID = "new-server"
								sd.OwnerToken = "mutator-cannot-replace-owner"
							})
						case "release":
							ok, err = mgr.ReleaseGameSession(ctx, game, name, token)
						}
						if err != nil || ok != match {
							t.Fatalf("owned = %v, %v", ok, err)
						}
						if operation == "update" && mutated != match {
							t.Fatalf("mutator called = %v", mutated)
						}
						sd, err := mgr.GetGameSession(ctx, game, name)
						if operation == "release" && match {
							if !errors.Is(err, storage.ErrNotFound) {
								t.Fatalf("released session = %+v, %v", sd, err)
							}
						} else if err != nil || sd.OwnerToken != owner || (sd.ServerID != "") != (operation == "update" && match) {
							t.Fatalf("record = %+v, %v", sd, err)
						}
					})
				}
			}
		}
	}
}

func TestOwnedUpdateFencesReplacementDuringMutation(t *testing.T) {
	ctx := context.Background()
	for backend, mgr := range newManagers(t) {
		t.Run(backend, func(t *testing.T) {
			token, _, err := mgr.ClaimGameSession(ctx, "foo", "user")
			if err != nil {
				t.Fatal(err)
			}
			var successor string
			ok, err := mgr.UpdateOwnedGameSession(ctx, "foo", "user", token, func(sd *SessionData) {
				sd.ServerID = "stale-server"
				var claimErr error
				successor, _, claimErr = mgr.ClaimGameSession(ctx, "foo", "user")
				if claimErr != nil {
					t.Fatal(claimErr)
				}
			})
			if err != nil || ok {
				t.Fatalf("stale write = %v, %v", ok, err)
			}
			sd, err := mgr.GetGameSession(ctx, "foo", "user")
			if err != nil || sd.OwnerToken != successor || sd.ServerID != "" {
				t.Fatalf("successor = %+v, %v", sd, err)
			}
		})
	}
}

func TestOwnedSessionRefreshTTL(t *testing.T) {
	mr := miniredis.RunT(t)
	store := redisstore.NewSessionStore(mr.Addr(), "")
	t.Cleanup(func() { _ = store.Close() })
	mgr := NewSessionManager(store, "gw")
	ctx := context.Background()
	token, _, err := mgr.ClaimGameSession(ctx, "foo", "user")
	if err != nil {
		t.Fatal(err)
	}
	key := GameSessionKey("foo", "user")
	mr.FastForward(50 * time.Minute)
	before := mr.TTL(key)
	if owned, err := mgr.RefreshOwnedGameSession(ctx, "foo", "user", "stale"); err != nil || owned || mr.TTL(key) != before {
		t.Fatalf("stale refresh = %v, %v", owned, err)
	}
	if owned, err := mgr.RefreshOwnedGameSession(ctx, "foo", "user", token); err != nil || !owned || mr.TTL(key) != constants.SessionTTL {
		t.Fatalf("owner refresh = %v, %v, ttl=%v", owned, err, mr.TTL(key))
	}
}

// Embedding only SessionStore deliberately hides the optional extension.
type legacyOwnershipStore struct{ storage.SessionStore }

func TestSessionOwnershipLegacyFallback(t *testing.T) {
	ctx := context.Background()
	mgr := NewSessionManager(legacyOwnershipStore{storage.NewMemorySessionStore()}, "gw")
	token, prev, err := mgr.ClaimGameSession(ctx, "foo", "user")
	if err != nil || prev != nil || token == "" {
		t.Fatalf("claim = %q, %+v, %v", token, prev, err)
	}
	if ok, err := mgr.UpdateOwnedGameSession(ctx, "foo", "user", token, func(sd *SessionData) { sd.MapID = "map" }); err != nil || !ok {
		t.Fatalf("update = %v, %v", ok, err)
	}
	if ok, err := mgr.RefreshOwnedGameSession(ctx, "foo", "user", token); err != nil || !ok {
		t.Fatalf("refresh = %v, %v", ok, err)
	}
	if ok, err := mgr.ReleaseGameSession(ctx, "foo", "user", token); err != nil || !ok {
		t.Fatalf("release = %v, %v", ok, err)
	}
}
