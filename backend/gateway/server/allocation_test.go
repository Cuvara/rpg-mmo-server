package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

func TestEnterWorldUsesAllocationCoordinator(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "nil keeps legacy"
		if enabled {
			name = "coordinated capacity"
		}
		t.Run(name, func(t *testing.T) {
			store := storage.NewMemoryServerRegistry()
			if err := store.Register(context.Background(), storage.ServerInfo{ServerID: "s", MapID: "map", Transport: "kcp", Capacity: 1}); err != nil {
				t.Fatal(err)
			}
			coordinator := storage.NewMemoryAllocationCoordinator()
			var selected storage.AllocationCoordinator
			if enabled {
				selected = coordinator
			}
			log := logger.New("error")
			gw := New(session.NewSessionManager(storage.NewMemorySessionStore()), registry.NewRegistryService(store), testSecret, log,
				WithAllocationCoordinator(selected), WithSlotReservationTTL(time.Second))
			for _, user := range []string{"first", "second"} {
				cc := NewClientConn(nil, log, ratelimit.Bucket{})
				token, _, err := gw.sessions.ClaimGameSession(context.Background(), "cuvara", user)
				if err != nil {
					t.Fatal(err)
				}
				cc.setAuthenticatedGameAt(user, "", "cuvara", time.Time{}, token)
				env, err := messages.NewEnvelope(messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: "map"})
				if err != nil {
					t.Fatal(err)
				}
				gw.handleEnterWorld(cc, env)
				select {
				case reply := <-cc.sendCh:
					var response messages.EnterWorldResponse
					if err := reply.UnmarshalPayload(&response); err != nil {
						t.Fatal(err)
					}
					wantFull := enabled && user == "second"
					if wantFull {
						if response.Error != "no server available for map" || response.JoinToken != "" {
							t.Fatalf("full response = %+v", response)
						}
					} else if response.Error != "" || response.JoinToken == "" {
						t.Fatalf("response = %+v", response)
					}
				case <-time.After(time.Second):
					t.Fatal("handler did not enqueue a response")
				}
			}
			_, err := coordinator.LookupReservation(context.Background(), "cuvara", "first")
			if enabled && err != nil {
				t.Fatalf("option did not reserve: %v", err)
			}
			if !enabled && !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("nil option unexpectedly reserved: %v", err)
			}
		})
	}
}
