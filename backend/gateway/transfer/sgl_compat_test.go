package transfer

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// SGL compatibility on the transfer paths (gateway DESIGN.md "SGL
// compatibility at EnterWorld"): every path judges the final server before a
// token is minted, a refusal is a *registry.CompatError carrying the server's
// values, and an admission fills the echo fields and the decision.

const (
	tSglCurrent = "sgl-current"
	tSglOld     = "sgl-old"
)

func compatServer(id, sglID, contract string) storage.ServerInfo {
	return storage.ServerInfo{
		ServerID: id, MapID: "map", Transport: "kcp", Capacity: 10, Addr: "127.0.0.1:9000",
		SglID: sglID, EngineContract: contract,
	}
}

func wantCompatRefusal(t *testing.T, err error, reason, serverSglID string) {
	t.Helper()
	d, ok := registry.CompatRefusal(err)
	if !ok {
		t.Fatalf("err = %v, want a *registry.CompatError", err)
	}
	if d.Reason != reason || d.Server.SglID != serverSglID {
		t.Fatalf("refusal = (%q, server sgl %q), want (%q, %q)", d.Reason, d.Server.SglID, reason, serverSglID)
	}
	if errors.Is(err, registry.ErrNoServerAvailable) || errors.Is(err, registry.ErrFleetMapMismatch) {
		t.Fatalf("refusal must not read as a capacity or fleet error: %v", err)
	}
}

func TestAssignMapSglCompat(t *testing.T) {
	for _, tc := range []struct {
		name        string
		policy      registry.CompatPolicy
		server      storage.ServerInfo
		client      registry.ClientBuild
		wantReason  string
		wantOutcome registry.CompatOutcome
	}{
		{name: "match", server: compatServer("s", tSglCurrent, "1.2"),
			client: registry.ClientBuild{SglID: tSglCurrent, EngineContract: "1.2"}, wantOutcome: registry.CompatMatch},
		{name: "legacy client", server: compatServer("s", tSglCurrent, "1.2"), wantOutcome: registry.CompatNotChecked},
		{name: "different id", server: compatServer("s", tSglOld, "1.2"),
			client: registry.ClientBuild{SglID: tSglCurrent, EngineContract: "1.2"}, wantReason: messages.ReasonSglVersionMismatch},
		{name: "client minor ahead", server: compatServer("s", tSglCurrent, "1.1"),
			client: registry.ClientBuild{SglID: tSglCurrent, EngineContract: "1.2"}, wantReason: messages.ReasonEngineContractMismatch},
		{name: "require flag refuses legacy", policy: registry.CompatPolicy{RequireSglID: true},
			server: compatServer("s", tSglCurrent, "1.2"), wantReason: messages.ReasonSglVersionMismatch},
		{name: "warn admits mismatch", policy: registry.CompatPolicy{Mode: registry.CompatWarn},
			server: compatServer("s", tSglOld, "1.2"),
			client: registry.ClientBuild{SglID: tSglCurrent, EngineContract: "1.2"}, wantOutcome: registry.CompatMismatchWarned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, coordinated := range []bool{false, true} {
				name := "plain"
				if coordinated {
					name = "coordinated"
				}
				t.Run(name, func(t *testing.T) {
					ctx := context.Background()
					store, c := assignmentBackend(t, "memory")
					if err := store.Register(ctx, tc.server); err != nil {
						t.Fatal(err)
					}
					reg := registry.NewRegistryService(store, registry.WithCompatPolicy(tc.policy))
					opts := AssignOptions{Client: tc.client}
					if coordinated {
						opts.Coordinator = c
					}
					got, err := AssignMapCharacterWithOptions(ctx, "u", "", "cuvara", "map", reg, assignmentKeys(t), opts)

					if tc.wantReason != "" {
						wantCompatRefusal(t, err, tc.wantReason, tc.server.SglID)
						if got.JoinToken != "" {
							t.Fatal("refusal minted a join token")
						}
						// No slot is held for a refused client.
						if n := c.fresh.Load(); n != 0 {
							t.Fatalf("refused client reserved %d slots", n)
						}
						if _, lerr := c.LookupReservation(ctx, "cuvara", "u"); !errors.Is(lerr, storage.ErrNotFound) {
							t.Fatalf("reservation after refusal: %v", lerr)
						}
						return
					}
					if err != nil {
						t.Fatalf("assign: %v", err)
					}
					if got.JoinToken == "" || got.ServerID != tc.server.ServerID {
						t.Fatalf("result = %+v", got)
					}
					if got.ServerSglID != tc.server.SglID || got.ServerEngineContract != tc.server.EngineContract {
						t.Fatalf("echo = (%q, %q), want (%q, %q)", got.ServerSglID, got.ServerEngineContract, tc.server.SglID, tc.server.EngineContract)
					}
					if got.Compat.Outcome != tc.wantOutcome {
						t.Fatalf("outcome = %q, want %q", got.Compat.Outcome, tc.wantOutcome)
					}
				})
			}
		})
	}
}

// The legacy entry points pass an empty build and keep admitting legacy
// clients under the default policy.
func TestAssignMapCharacterLegacyEntryPointUnchanged(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemoryServerRegistry()
	if err := store.Register(ctx, compatServer("s", tSglCurrent, "1.2")); err != nil {
		t.Fatal(err)
	}
	got, err := AssignMapCharacter(ctx, "u", "", "cuvara", "map", registry.NewRegistryService(store), assignmentKeys(t))
	if err != nil || got.Compat.Outcome != registry.CompatNotChecked || got.ServerSglID != tSglCurrent {
		t.Fatalf("legacy assign = %+v, %v", got, err)
	}
}

// A reused reservation is judged like a fresh selection: the fleet may have
// rolled to another build since the reservation was made, and a refusal must
// neither mint nor treat the reservation as reusable.
func TestCoordinatedAssignmentChecksReusedReservation(t *testing.T) {
	ctx := context.Background()
	store, c := assignmentBackend(t, "memory")
	if err := store.Register(ctx, compatServer("s", tSglOld, "1.2")); err != nil {
		t.Fatal(err)
	}
	lease, ok, err := c.AcquireLock(ctx, "player:cuvara:u", time.Second)
	if err != nil || !ok {
		t.Fatalf("lease = %v, %v", ok, err)
	}
	if _, err := c.ReserveSlot(ctx, lease, storage.SlotRequest{GameID: "cuvara", ServerID: "s", UserID: "u", Capacity: 10, TTL: constants.JoinTokenTTL}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReleaseLock(ctx, lease); err != nil {
		t.Fatal(err)
	}
	before := c.fresh.Load()

	got, err := AssignMapCharacterWithOptions(ctx, "u", "", "cuvara", "map", registry.NewRegistryService(store), assignmentKeys(t),
		AssignOptions{Coordinator: c, Client: registry.ClientBuild{SglID: tSglCurrent, EngineContract: "1.2"}})
	wantCompatRefusal(t, err, messages.ReasonSglVersionMismatch, tSglOld)
	if got.JoinToken != "" {
		t.Fatal("refusal minted a join token")
	}
	if n := c.fresh.Load(); n != before {
		t.Fatalf("refusal reserved %d new slots", n-before)
	}
}

func TestAssignDungeonSglCompat(t *testing.T) {
	newClient := registry.ClientBuild{SglID: tSglCurrent, EngineContract: "1.2"}

	t.Run("fresh allocation refused mints nothing and keeps the instance", func(t *testing.T) {
		reg := newFakeRegistry()
		reg.sglID, reg.engineContract = tSglOld, "1.2"
		deps := testDeps(t, reg, &fakeParty{members: map[string][]string{"p1": {"u1", "u2"}}})
		deps.Client = newClient

		got, err := AssignDungeon(context.Background(), "u1", "p1", "dungeon_01", deps)
		wantCompatRefusal(t, err, messages.ReasonSglVersionMismatch, tSglOld)
		if got.JoinToken != "" {
			t.Fatal("refusal minted a join token")
		}
		// The instance stays published: the refusal is this member's build, not
		// a fact about the instance, so a compatible member reuses it.
		if _, lerr := deps.Index.Lookup(context.Background(), "p1"); lerr != nil {
			t.Fatalf("instance mapping dropped after a per-client refusal: %v", lerr)
		}
		deps.Client = registry.ClientBuild{SglID: tSglOld, EngineContract: "1.2"}
		res, err := AssignDungeon(context.Background(), "u2", "p1", "dungeon_01", deps)
		if err != nil || res.JoinToken == "" {
			t.Fatalf("compatible member = %+v, %v", res, err)
		}
		if n := atomic.LoadInt32(&reg.allocated); n != 1 {
			t.Fatalf("allocations = %d, want 1", n)
		}
	})

	t.Run("existing instance refused", func(t *testing.T) {
		reg := newFakeRegistry()
		reg.sglID, reg.engineContract = tSglCurrent, "1.1"
		deps := testDeps(t, reg, &fakeParty{members: map[string][]string{"p1": {"u1", "u2"}}})
		if _, err := AssignDungeon(context.Background(), "u1", "p1", "dungeon_01", deps); err != nil {
			t.Fatalf("legacy first member: %v", err)
		}
		deps.Client = newClient
		got, err := AssignDungeon(context.Background(), "u2", "p1", "dungeon_01", deps)
		wantCompatRefusal(t, err, messages.ReasonEngineContractMismatch, tSglCurrent)
		if got.JoinToken != "" {
			t.Fatal("refusal minted a join token")
		}
		if _, lerr := deps.Index.Lookup(context.Background(), "p1"); lerr != nil {
			t.Fatalf("instance mapping dropped after a per-client refusal: %v", lerr)
		}
	})

	t.Run("match fills echo and decision", func(t *testing.T) {
		reg := newFakeRegistry()
		reg.sglID, reg.engineContract = tSglCurrent, "1.4"
		deps := testDeps(t, reg, &fakeParty{members: map[string][]string{"p1": {"u1"}}})
		deps.Client = newClient
		got, err := AssignDungeon(context.Background(), "u1", "p1", "dungeon_01", deps)
		if err != nil {
			t.Fatal(err)
		}
		if got.ServerSglID != tSglCurrent || got.ServerEngineContract != "1.4" || got.Compat.Outcome != registry.CompatMatch {
			t.Fatalf("result = (%q, %q, %q)", got.ServerSglID, got.ServerEngineContract, got.Compat.Outcome)
		}
	})

	t.Run("warn mode admits", func(t *testing.T) {
		reg := newFakeRegistry()
		reg.compat = registry.CompatPolicy{Mode: registry.CompatWarn}
		reg.sglID, reg.engineContract = tSglOld, "1.2"
		deps := testDeps(t, reg, &fakeParty{members: map[string][]string{"p1": {"u1"}}})
		deps.Client = newClient
		got, err := AssignDungeon(context.Background(), "u1", "p1", "dungeon_01", deps)
		if err != nil || got.JoinToken == "" || got.Compat.Outcome != registry.CompatMismatchWarned {
			t.Fatalf("warn = %+v, %v", got, err)
		}
	})
}
