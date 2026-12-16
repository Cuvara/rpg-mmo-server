package registry

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

func TestNewGameServerAllocation(t *testing.T) {
	for _, game := range []string{"", "foo"} {
		req := NewGameServerAllocation(game, "town")
		want := GameServerAllocation{Selectors: []GameServerSelector{{MatchLabels: map[string]string{LabelGame: constants.GameOrDefault(game), LabelMap: "town"}, GameServerState: GameServerStateReady}}}
		if !reflect.DeepEqual(req, want) {
			t.Fatalf("request = %+v; want %+v", req, want)
		}
	}
}

func TestAllocationSelectorValidation(t *testing.T) {
	valid := NewGameServerAllocation("foo", "town").Selectors[0]
	for _, tt := range []struct {
		name      string
		selectors []GameServerSelector
	}{
		{"none", nil}, {"missing game", []GameServerSelector{{MatchLabels: map[string]string{LabelMap: "town"}}}},
		{"missing map", []GameServerSelector{{MatchLabels: map[string]string{LabelGame: "foo"}}}},
		{"empty game", []GameServerSelector{{MatchLabels: map[string]string{LabelGame: "", LabelMap: "town"}}}},
		{"empty map", []GameServerSelector{{MatchLabels: map[string]string{LabelGame: "foo", LabelMap: ""}}}},
		{"extra label", []GameServerSelector{{MatchLabels: map[string]string{LabelGame: "foo", LabelMap: "town", "extra": "x"}}}},
		{"unknown label", []GameServerSelector{{MatchLabels: map[string]string{LabelGame: "foo", "unknown": "town"}}}},
		{"bad state", []GameServerSelector{{MatchLabels: valid.MatchLabels, GameServerState: "Shutdown"}}},
		{"invalid later selector", []GameServerSelector{valid, {}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// A nil store panics on reads: validation must finish before any lookup.
			svc := NewRegistryService(nil)
			got, err := svc.Allocate(context.Background(), GameServerAllocation{Selectors: tt.selectors})
			if !errors.Is(err, ErrInvalidAllocation) || got.Server.ServerID != "" {
				t.Fatalf("status=%+v err=%v", got, err)
			}
		})
	}
}

func TestAllocationSelectorOrderAndMapping(t *testing.T) {
	for _, state := range []string{"", GameServerStateReady, GameServerStateAllocated} {
		for _, address := range []string{"10.0.0.1:7777", "[2001:db8::1]:7777"} {
			t.Run(state+address, func(t *testing.T) {
				ctx := context.Background()
				store := storage.NewMemoryServerRegistry()
				first := storage.ServerInfo{GameID: "foo", ServerID: "foo-first", MapID: "first", Addr: address, Capacity: 10, Transport: "kcp", IdentityKey: "identity"}
				second := first
				second.ServerID = "foo-second"
				second.MapID = "second"
				for _, info := range []storage.ServerInfo{first, second} {
					if err := store.Register(ctx, info); err != nil {
						t.Fatal(err)
					}
				}
				req := NewGameServerAllocation("foo", "missing")
				for _, mapID := range []string{"first", "second"} {
					sel := NewGameServerAllocation("foo", mapID).Selectors[0]
					sel.GameServerState = state
					req.Selectors = append(req.Selectors, sel)
				}
				var allocator ServerAllocator = NewRegistryService(store)
				got, err := allocator.Allocate(ctx, req)
				host := "10.0.0.1"
				if address[0] == '[' {
					host = "2001:db8::1"
				}
				if err != nil || got.State != AllocationStateAllocated || got.GameServerName != first.ServerID || got.Address != host || !reflect.DeepEqual(got.Ports, []GameServerStatusPort{{Name: "game", Port: 7777}}) || got.Server != first {
					t.Fatalf("status=%+v err=%v", got, err)
				}
			})
		}
	}
}

func TestAllocationFailureStates(t *testing.T) {
	for _, tt := range []struct {
		name, state string
		starting    bool
		want        error
	}{
		{"unallocated", AllocationStateUnAllocated, false, ErrNoServerAvailable},
		{"contention", AllocationStateContention, true, ErrServerStarting},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := storage.NewMemoryServerRegistry()
			svc := NewRegistryService(store)
			if tt.starting {
				svc = NewRegistryServiceWithAllocator(store, &fakeAllocator{info: storage.ServerInfo{ServerID: "booting"}}, WithAllocationWait(time.Millisecond, time.Millisecond))
			}
			got, err := svc.Allocate(context.Background(), NewGameServerAllocation("foo", "town"))
			if got.State != tt.state || !errors.Is(err, tt.want) {
				t.Fatalf("status=%+v err=%v", got, err)
			}
		})
	}
}

func TestScopedAllocationTwoTenants(t *testing.T) {
	ctx := context.Background()
	for name, store := range newStores(t) {
		t.Run(name, func(t *testing.T) {
			for _, game := range []string{"foo", "bar"} {
				if err := store.Register(ctx, storage.ServerInfo{GameID: game, ServerID: game + "-server", MapID: "town", Addr: "127.0.0.1:7777", Capacity: 10}); err != nil {
					t.Fatal(err)
				}
			}
			for _, game := range []string{"foo", "bar"} {
				scope, _ := NewScope(game)
				svc := NewRegistryService(store, WithScope(scope))
				for _, requested := range []string{"foo", "bar"} {
					got, err := svc.Allocate(ctx, NewGameServerAllocation(requested, "town"))
					if requested == game {
						if err != nil || got.Server.GameID != game {
							t.Fatalf("tenant %s got %+v, %v", game, got, err)
						}
					} else if !errors.Is(err, ErrOutOfScope) || got.Server.ServerID != "" {
						t.Fatalf("cross tenant assignment: %+v, %v", got, err)
					}
				}
			}
		})
	}
}

func TestScopedRequestsRefusedBeforeRegistryOrAllocator(t *testing.T) {
	scope, _ := NewScope("foo")
	svc := NewRegistryService(nil, WithScope(scope))
	for _, tt := range []struct {
		name string
		run  func() (storage.ServerInfo, error)
	}{
		{"lookup", func() (storage.ServerInfo, error) { return svc.FindServerGame(context.Background(), "bar", "town") }},
		{"default wrapper", func() (storage.ServerInfo, error) { return svc.FindServer(context.Background(), "town") }},
		{"dungeon", func() (storage.ServerInfo, error) { return svc.AllocateDungeon(context.Background(), "bar", "dungeon") }},
		{"single flight", func() (storage.ServerInfo, error) { return svc.allocateOnce(context.Background(), "bar", "town") }},
		{"allocate wait", func() (storage.ServerInfo, error) { return svc.allocateAndWait(context.Background(), "bar", "town") }},
		{"coordinated", func() (storage.ServerInfo, error) {
			return svc.allocateCoordinated(context.Background(), "bar", "town")
		}},
		{"follower", func() (storage.ServerInfo, error) {
			return svc.awaitMapRegistration(context.Background(), "bar", "town", time.Millisecond)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.run()
			if !errors.Is(err, ErrOutOfScope) || got != (storage.ServerInfo{}) {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestScopedCandidateFilter(t *testing.T) {
	scope, _ := NewScope("foo")
	for _, tt := range []struct {
		name    string
		entries []storage.ServerInfo
		wantID  string
		want    error
	}{
		// A foreign-game entry in a (game, map) index means the store is
		// inconsistent; scoped or not, it is refused loudly, never filtered
		// into an allocation and never handed out.
		{"mixed tenants", []storage.ServerInfo{{GameID: "bar", ServerID: "a", MapID: "town", Capacity: 10}, {GameID: "foo", ServerID: "b", MapID: "town", Capacity: 10}}, "", ErrFleetMapMismatch},
		{"only other tenant", []storage.ServerInfo{{GameID: "bar", ServerID: "a", MapID: "town", Capacity: 10}}, "", ErrFleetMapMismatch},
		{"unlabeled", []storage.ServerInfo{{ServerID: "legacy", MapID: "town", Capacity: 10}}, "", ErrFleetMapMismatch},
		{"unlabeled alongside admitted", []storage.ServerInfo{{ServerID: "legacy", MapID: "town", Capacity: 10}, {GameID: "foo", ServerID: "b", MapID: "town", Capacity: 10}}, "", ErrFleetMapMismatch},
		{"own tenant only", []storage.ServerInfo{{GameID: "foo", ServerID: "b", MapID: "town", Capacity: 10}}, "b", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc := NewRegistryService(nil, WithScope(scope))
			got, err := svc.selectRegisteredServer(tt.entries, "foo", "town")
			if !errors.Is(err, tt.want) || got.ServerID != tt.wantID {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	// The unlabeled entry must never trigger an allocation.
	store := &lyingRegistry{lie: storage.ServerInfo{ServerID: "legacy", MapID: "town", Capacity: 10}}
	alloc := &fakeAllocator{}
	svc := NewRegistryServiceWithAllocator(store, alloc, WithScope(scope))
	if _, err := svc.FindServerGame(context.Background(), "foo", "town"); !errors.Is(err, ErrFleetMapMismatch) || alloc.hits != 0 {
		t.Fatalf("err=%v allocations=%d", err, alloc.hits)
	}
}

func TestScopedAllocatedRegistrationBoundary(t *testing.T) {
	for _, kind := range []string{KindMap, KindDungeon} {
		for _, registeredGame := range []string{"foo", "bar", ""} {
			t.Run(kind+"/"+registeredGame, func(t *testing.T) {
				store := storage.NewMemoryServerRegistry()
				scope, _ := NewScope("foo")
				allocate := func(ctx context.Context, game, mapID string) (storage.ServerInfo, error) {
					info := storage.ServerInfo{GameID: registeredGame, ServerID: "allocated-pod", MapID: mapID, Capacity: 10}
					return info, store.Register(ctx, info)
				}
				alloc := &gameAllocator{mapFn: allocate, kindFn: func(ctx context.Context, req AllocationRequest) (storage.ServerInfo, error) {
					return allocate(ctx, req.Game, req.MapID)
				}}
				svc := NewRegistryServiceWithAllocator(store, alloc, WithScope(scope), WithAllocationWait(time.Millisecond, time.Millisecond))
				var info storage.ServerInfo
				var err error
				if kind == KindMap {
					info, err = svc.FindServerGame(context.Background(), "foo", "town")
				} else {
					info, err = svc.AllocateDungeon(context.Background(), "foo", "town")
				}
				if registeredGame == "foo" {
					if err != nil || info.GameID != "foo" {
						t.Fatalf("got %+v, %v", info, err)
					}
				} else if !errors.Is(err, ErrFleetMapMismatch) || info != (storage.ServerInfo{}) {
					t.Fatalf("cross tenant allocation: %+v, %v", info, err)
				}
			})
		}
	}
}

func TestRegistryAllocationStatusRejectsMalformedAddress(t *testing.T) {
	for _, addr := range []string{"missing-port", "host:abc", "host:0", "host:65536"} {
		t.Run(addr, func(t *testing.T) {
			if _, err := registryAllocationStatus(storage.ServerInfo{Addr: addr}); err == nil {
				t.Fatal("invalid address accepted")
			}
		})
	}
}
