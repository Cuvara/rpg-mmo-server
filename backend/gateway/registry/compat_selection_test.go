package registry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

const (
	selSglA = "sgl1-sha256:aaaa"
	selSglB = "sgl1-sha256:bbbb"
)

// compatServer is a registry entry for map "m" with a build.
func compatServer(id, sglID, contract string, players, capacity int) storage.ServerInfo {
	return storage.ServerInfo{
		ServerID: id, MapID: "m", Addr: id + ":9000", Transport: "kcp",
		Capacity: capacity, PlayerCount: players,
		SglID: sglID, EngineContract: contract,
	}
}

func newCompatService(t *testing.T, policy CompatPolicy, servers ...storage.ServerInfo) *RegistryService {
	t.Helper()
	store := storage.NewMemoryServerRegistry()
	for _, srv := range servers {
		if err := store.Register(context.Background(), srv); err != nil {
			t.Fatalf("register %s: %v", srv.ServerID, err)
		}
	}
	return NewRegistryService(store, WithCompatPolicy(policy))
}

func TestFindServerFor_MixedFleetAssignsCompatibleServer(t *testing.T) {
	client := ClientBuild{SglID: selSglA, EngineContract: "1.2"}
	tests := []struct {
		name    string
		servers []storage.ServerInfo
		want    string
	}{
		{
			// The #203 split rule alone would pick "a" (lowest id).
			name: "compatible server has the higher id",
			servers: []storage.ServerInfo{
				compatServer("a", selSglB, "1.2", 0, 100),
				compatServer("b", selSglA, "1.2", 0, 100),
			},
			want: "b",
		},
		{
			name: "compatible server has the lower id",
			servers: []storage.ServerInfo{
				compatServer("a", selSglA, "1.2", 0, 100),
				compatServer("b", selSglB, "1.2", 0, 100),
			},
			want: "a",
		},
		{
			name: "compatible server is the more loaded one",
			servers: []storage.ServerInfo{
				compatServer("a", selSglA, "1.4", 90, 100),
				compatServer("b", selSglA, "2.0", 1, 100),
			},
			want: "a",
		},
		{
			// Inside the compatible set the split rule still applies: "c" is
			// emptier but "b" has the lower id.
			name: "split rule inside the compatible set",
			servers: []storage.ServerInfo{
				compatServer("a", selSglB, "1.2", 0, 100),
				compatServer("b", selSglA, "1.2", 80, 100),
				compatServer("c", selSglA, "", 5, 100),
			},
			want: "b",
		},
		{
			name: "full compatible server is skipped for one with room",
			servers: []storage.ServerInfo{
				compatServer("a", selSglA, "1.2", 10, 10),
				compatServer("b", selSglB, "1.2", 0, 10),
				compatServer("c", selSglA, "1.2", 9, 10),
			},
			want: "c",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newCompatService(t, CompatPolicy{}, tt.servers...)
			got, err := svc.FindServerFor(context.Background(), "", "m", client)
			if err != nil {
				t.Fatalf("FindServerFor error: %v", err)
			}
			if got.ServerID != tt.want {
				t.Fatalf("ServerID = %q; want %q", got.ServerID, tt.want)
			}
		})
	}
}

func TestFindServerFor_AllIncompatibleRefuses(t *testing.T) {
	tests := []struct {
		name       string
		client     ClientBuild
		servers    []storage.ServerInfo
		wantReason string
		wantErr    error
		wantServer string
	}{
		{
			name:   "sgl id mismatch echoes the best candidate",
			client: ClientBuild{SglID: selSglA, EngineContract: "1.2"},
			servers: []storage.ServerInfo{
				compatServer("b", selSglB, "1.2", 0, 100),
				compatServer("c", "sgl1-sha256:cccc", "1.9", 0, 100),
			},
			wantReason: messages.ReasonSglVersionMismatch,
			wantErr:    ErrSglVersionMismatch,
			wantServer: "b",
		},
		{
			name:   "engine contract mismatch",
			client: ClientBuild{SglID: selSglA, EngineContract: "2.0"},
			servers: []storage.ServerInfo{
				compatServer("a", selSglA, "1.9", 0, 100),
			},
			wantReason: messages.ReasonEngineContractMismatch,
			wantErr:    ErrEngineContractMismatch,
			wantServer: "a",
		},
		{
			name:   "candidate with room preferred over a full one",
			client: ClientBuild{SglID: selSglA, EngineContract: "1.2"},
			servers: []storage.ServerInfo{
				compatServer("a", selSglB, "1.2", 10, 10),
				compatServer("b", selSglB, "1.3", 0, 10),
			},
			wantReason: messages.ReasonSglVersionMismatch,
			wantErr:    ErrSglVersionMismatch,
			wantServer: "b",
		},
		{
			name:   "all full and incompatible still refuses with a candidate",
			client: ClientBuild{SglID: selSglA, EngineContract: "1.2"},
			servers: []storage.ServerInfo{
				compatServer("b", selSglB, "1.2", 10, 10),
				compatServer("a", selSglB, "1.3", 10, 10),
			},
			wantReason: messages.ReasonSglVersionMismatch,
			wantErr:    ErrSglVersionMismatch,
			wantServer: "a",
		},
		{
			name:   "malformed server contract",
			client: ClientBuild{SglID: selSglA, EngineContract: "1.2"},
			servers: []storage.ServerInfo{
				compatServer("a", selSglA, "v1", 0, 100),
			},
			wantReason: messages.ReasonEngineContractMismatch,
			wantErr:    ErrEngineContractMismatch,
			wantServer: "a",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newCompatService(t, CompatPolicy{}, tt.servers...)
			_, err := svc.FindServerFor(context.Background(), "", "m", tt.client)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v; want %v", err, tt.wantErr)
			}
			if errors.Is(err, ErrNoServerAvailable) || errors.Is(err, ErrFleetMapMismatch) {
				t.Fatalf("a compat refusal must not read as capacity or fleet error: %v", err)
			}
			d, ok := CompatRefusal(err)
			if !ok {
				t.Fatalf("CompatRefusal(%v) = false", err)
			}
			if d.Reason != tt.wantReason || d.Outcome != CompatMismatchRefused {
				t.Fatalf("decision = %+v; want reason %q refused", d, tt.wantReason)
			}
			var want storage.ServerInfo
			for _, srv := range tt.servers {
				if srv.ServerID == tt.wantServer {
					want = srv
				}
			}
			if d.Server.ServerID != want.ServerID || d.Server.SglID != want.SglID || d.Server.EngineContract != want.EngineContract {
				t.Fatalf("echoed server = %s/%q/%q; want %s/%q/%q",
					d.Server.ServerID, d.Server.SglID, d.Server.EngineContract,
					want.ServerID, want.SglID, want.EngineContract)
			}
			if d.Client != tt.client {
				t.Fatalf("decision client = %+v; want %+v", d.Client, tt.client)
			}
		})
	}
}

func TestFindServerFor_WarnModeAdmitsIncompatible(t *testing.T) {
	client := ClientBuild{SglID: selSglA, EngineContract: "1.2"}
	warn := CompatPolicy{Mode: CompatWarn}

	t.Run("returns the best candidate with room", func(t *testing.T) {
		svc := newCompatService(t, warn,
			compatServer("a", selSglB, "1.2", 10, 10),
			compatServer("b", selSglB, "1.2", 0, 10),
		)
		got, err := svc.FindServerFor(context.Background(), "", "m", client)
		if err != nil || got.ServerID != "b" {
			t.Fatalf("FindServerFor = %q, %v; want b, nil", got.ServerID, err)
		}
		if d := svc.CheckBuild(client, got); d.Outcome != CompatMismatchWarned || !d.Admitted() {
			t.Fatalf("CheckBuild = %+v; want a warned admission", d)
		}
	})

	t.Run("compatible server still preferred", func(t *testing.T) {
		svc := newCompatService(t, warn,
			compatServer("a", selSglB, "1.2", 0, 10),
			compatServer("b", selSglA, "1.2", 0, 10),
		)
		got, err := svc.FindServerFor(context.Background(), "", "m", client)
		if err != nil || got.ServerID != "b" {
			t.Fatalf("FindServerFor = %q, %v; want b, nil", got.ServerID, err)
		}
	})

	t.Run("all full is the usual capacity refusal", func(t *testing.T) {
		svc := newCompatService(t, warn, compatServer("a", selSglB, "1.2", 10, 10))
		_, err := svc.FindServerFor(context.Background(), "", "m", client)
		if !errors.Is(err, ErrNoServerAvailable) {
			t.Fatalf("error = %v; want ErrNoServerAvailable", err)
		}
		if _, ok := CompatRefusal(err); ok {
			t.Fatalf("warn mode returned a compat refusal: %v", err)
		}
	})
}

func TestFindServerFor_CompatibleFullIsCapacityNotMismatch(t *testing.T) {
	svc := newCompatService(t, CompatPolicy{},
		compatServer("a", selSglA, "1.2", 10, 10),
		compatServer("b", selSglB, "1.2", 0, 10),
	)
	_, err := svc.FindServerFor(context.Background(), "", "m", ClientBuild{SglID: selSglA, EngineContract: "1.2"})
	if !errors.Is(err, ErrNoServerAvailable) {
		t.Fatalf("error = %v; want ErrNoServerAvailable", err)
	}
	if _, ok := CompatRefusal(err); ok {
		t.Fatalf("a compatible client on a full map got a compat refusal: %v", err)
	}
}

func TestFindServerFor_LegacyClient(t *testing.T) {
	servers := []storage.ServerInfo{
		compatServer("a", selSglA, "1.2", 0, 100),
		compatServer("b", selSglB, "2.0", 0, 100),
	}

	t.Run("admitted by default", func(t *testing.T) {
		svc := newCompatService(t, CompatPolicy{}, servers...)
		got, err := svc.FindServerFor(context.Background(), "", "m", ClientBuild{})
		if err != nil || got.ServerID != "a" {
			t.Fatalf("FindServerFor = %q, %v; want a, nil", got.ServerID, err)
		}
		// FindServerGame is the legacy entry point and must behave the same.
		got, err = svc.FindServerGame(context.Background(), "", "m")
		if err != nil || got.ServerID != "a" {
			t.Fatalf("FindServerGame = %q, %v; want a, nil", got.ServerID, err)
		}
	})

	t.Run("refused with RequireSglID", func(t *testing.T) {
		svc := newCompatService(t, CompatPolicy{RequireSglID: true}, servers...)
		_, err := svc.FindServerFor(context.Background(), "", "m", ClientBuild{})
		d, ok := CompatRefusal(err)
		if !ok || d.Reason != messages.ReasonSglVersionMismatch || !errors.Is(err, ErrSglVersionMismatch) {
			t.Fatalf("error = %v (decision %+v); want sgl_version_mismatch refusal", err, d)
		}
		if d.Server.ServerID != "a" {
			t.Fatalf("echoed server = %q; want a", d.Server.ServerID)
		}
	})

	t.Run("old servers without build fields admit a new client", func(t *testing.T) {
		svc := newCompatService(t, CompatPolicy{RequireSglID: true}, compatServer("a", "", "", 0, 100))
		got, err := svc.FindServerFor(context.Background(), "", "m", ClientBuild{SglID: selSglA, EngineContract: "1.2"})
		if err != nil || got.ServerID != "a" {
			t.Fatalf("FindServerFor = %q, %v; want a, nil", got.ServerID, err)
		}
	})
}

func TestFindServerFor_DefenceInDepthRunsFirst(t *testing.T) {
	store := &coordinatorIndexRegistry{
		ServerRegistry: storage.NewMemoryServerRegistry(),
		entries:        []storage.ServerInfo{{ServerID: "s", MapID: "other", Capacity: 10, SglID: selSglB}},
	}
	svc := NewRegistryService(store)
	_, err := svc.FindServerFor(context.Background(), "", "m", ClientBuild{SglID: selSglA})
	if !errors.Is(err, ErrFleetMapMismatch) {
		t.Fatalf("error = %v; want ErrFleetMapMismatch before any compat decision", err)
	}
}

func TestFindServerFor_AllocatedServerIsChecked(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemoryServerRegistry()
	alloc := &fakeAllocator{
		info:          storage.ServerInfo{ServerID: "new1", Addr: "10.0.0.9:9000", Capacity: 50, Transport: "kcp", SglID: selSglB, EngineContract: "1.2"},
		selfRegister:  store,
		registerAfter: 10 * time.Millisecond,
	}
	svc := NewRegistryServiceWithAllocator(store, alloc, fastWait())

	old := ClientBuild{SglID: selSglA, EngineContract: "1.2"}
	_, err := svc.FindServerFor(ctx, "", "cold", old)
	d, ok := CompatRefusal(err)
	if !ok || d.Reason != messages.ReasonSglVersionMismatch {
		t.Fatalf("error = %v; want sgl_version_mismatch refusal", err)
	}
	if d.Server.ServerID != "new1" || d.Server.SglID != selSglB || d.Server.EngineContract != "1.2" {
		t.Fatalf("echoed server = %+v; want the allocated new1", d.Server)
	}
	if alloc.hits != 1 {
		t.Fatalf("allocator hits = %d; want 1", alloc.hits)
	}

	// The allocated server stays registered: a compatible client is served by it
	// without another allocation.
	got, err := svc.FindServerFor(ctx, "", "cold", ClientBuild{SglID: selSglB, EngineContract: "1.0"})
	if err != nil || got.ServerID != "new1" {
		t.Fatalf("compatible client = %q, %v; want new1, nil", got.ServerID, err)
	}

	// The refusal is a per-client fact, not a fleet fact: no mismatch memory, and
	// the incompatible client's retry is refused from the registry, not by
	// another allocation.
	if _, remembered := svc.mismatchRemembered(constants.DefaultGameID, "cold"); remembered {
		t.Fatal("a compat refusal was remembered as a fleet/map mismatch")
	}
	if _, err := svc.FindServerFor(ctx, "", "cold", old); !errors.Is(err, ErrSglVersionMismatch) {
		t.Fatalf("retry error = %v; want ErrSglVersionMismatch", err)
	}
	if alloc.hits != 1 {
		t.Fatalf("allocator hits after retry = %d; want 1", alloc.hits)
	}
}

func TestFindServerFor_AllocatedServerWarnMode(t *testing.T) {
	store := storage.NewMemoryServerRegistry()
	alloc := &fakeAllocator{
		info:          storage.ServerInfo{ServerID: "new1", Addr: "10.0.0.9:9000", Capacity: 50, Transport: "kcp", SglID: selSglB},
		selfRegister:  store,
		registerAfter: 10 * time.Millisecond,
	}
	svc := NewRegistryServiceWithAllocator(store, alloc, fastWait(), WithCompatPolicy(CompatPolicy{Mode: CompatWarn}))
	got, err := svc.FindServerFor(context.Background(), "", "cold", ClientBuild{SglID: selSglA})
	if err != nil || got.ServerID != "new1" {
		t.Fatalf("FindServerFor = %q, %v; want new1, nil", got.ServerID, err)
	}
}

func TestFindServerFor_CoordinatedAllocationIsChecked(t *testing.T) {
	store := storage.NewMemoryServerRegistry()
	a := &coordinatedAllocator{store: store}
	svc := NewRegistryServiceWithAllocator(store, a, fastWait(),
		WithCoordinator(storage.NewMemoryAllocationCoordinator()),
		WithCompatPolicy(CompatPolicy{RequireSglID: true}))
	// coordinatedAllocator registers a server with no build fields: a client
	// with a build is admitted (server empty = not checked), a legacy client is
	// refused under RequireSglID.
	_, err := svc.FindServerFor(context.Background(), "", "cold", ClientBuild{})
	if !errors.Is(err, ErrSglVersionMismatch) {
		t.Fatalf("legacy client error = %v; want ErrSglVersionMismatch", err)
	}
	got, err := svc.FindServerFor(context.Background(), "", "cold", ClientBuild{SglID: selSglA, EngineContract: "1.2"})
	if err != nil || got.ServerID != "coordinated" {
		t.Fatalf("client with build = %q, %v; want coordinated, nil", got.ServerID, err)
	}
	if n := a.calls.Load(); n != 1 {
		t.Fatalf("allocations = %d; want 1", n)
	}
}
