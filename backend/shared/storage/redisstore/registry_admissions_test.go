package redisstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

func TestRegistryDeregisterRemovesAdmissionsOnlyForOwner(t *testing.T) {
	for _, tc := range []struct {
		name, storedGame, requestedGame string
		legacy, gameBlind, foreign      bool
	}{
		{name: "default", requestedGame: constants.DefaultGameID},
		{name: "non_default", storedGame: "ember", requestedGame: "ember"},
		{name: "legacy_default", legacy: true},
		{name: "game_blind_default", gameBlind: true},
		{name: "game_blind_non_default", storedGame: "ember", gameBlind: true},
		{name: "foreign", storedGame: "ember", requestedGame: "cuvara", foreign: true},
		{name: "legacy_foreign", requestedGame: "ember", legacy: true, foreign: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr, reg := newTestRegistry(t)
			ctx := context.Background()
			info := testServer("live", "map_01")
			info.GameID = tc.storedGame
			if err := reg.Register(ctx, info); err != nil {
				t.Fatal(err)
			}
			if ok, err := reg.PublishAdmissions(ctx, info.ServerID, info.GameID, []string{"present"}); err != nil || !ok {
				t.Fatalf("publish = %v, %v", ok, err)
			}
			if tc.legacy {
				if err := reg.client.HDel(ctx, serverKey(info.ServerID), fieldGameID).Err(); err != nil {
					t.Fatal(err)
				}
			}
			// Even a stale set under the requesting foreign game must survive refusal.
			if tc.foreign {
				mr.SetAdd(allocationAdmittedKey(tc.requestedGame, info.ServerID), "stale")
				mr.SetTTL(allocationAdmittedKey(tc.requestedGame, info.ServerID), time.Minute)
			}
			before := mr.Dump()
			var err error
			if tc.gameBlind {
				err = reg.Deregister(ctx, info.ServerID)
			} else {
				err = reg.DeregisterForGame(ctx, tc.requestedGame, info.ServerID)
			}
			if tc.foreign {
				if !errors.Is(err, storage.ErrGameMismatch) || mr.Dump() != before {
					t.Fatalf("foreign deregister = %v; keys changed = %v", err, mr.Dump() != before)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{serverKey(info.ServerID), allocationAdmittedKey(info.GameID, info.ServerID), MapIndexKey(info.GameID, info.MapID)} {
				if mr.Exists(key) {
					t.Errorf("deregister retained %s", key)
				}
			}
		})
	}
}

func TestRegistryLookupsIgnoreAdmittedSetsAndPruneOnlyDeadIndexMembers(t *testing.T) {
	mr, reg := newTestRegistry(t)
	ctx := context.Background()
	for _, game := range []string{constants.DefaultGameID, "ember"} {
		info := testServer(game+"-live", "map_01")
		info.GameID = game
		if err := reg.Register(ctx, info); err != nil {
			t.Fatal(err)
		}
		if ok, err := reg.PublishAdmissions(ctx, info.ServerID, game, []string{"present"}); err != nil || !ok {
			t.Fatalf("publish = %v, %v", ok, err)
		}
		mr.SetAdd(MapIndexKey(game, info.MapID), "expired-server")
		mr.SetAdd(allocationAdmittedKey(game, "expired-server"), "stale-user")
		mr.SetTTL(allocationAdmittedKey(game, "expired-server"), time.Minute)
	}
	for _, game := range []string{"", constants.DefaultGameID, "ember"} {
		var got []storage.ServerInfo
		var err error
		if game == "" {
			got, err = reg.FindByMapID(ctx, "map_01")
		} else {
			got, err = reg.FindByGameAndMapID(ctx, game, "map_01")
		}
		wantID := constants.GameOrDefault(game) + "-live"
		if err != nil || len(got) != 1 || got[0].ServerID != wantID || got[0].PlayerCount != 1 {
			t.Fatalf("lookup %q = %+v, %v; want only %s with one player", game, got, err, wantID)
		}
		if _, err := reg.GetServer(ctx, wantID); err != nil {
			t.Fatal(err)
		}
		if present, err := reg.client.SIsMember(ctx, MapIndexKey(game, "map_01"), "expired-server").Result(); err != nil || present {
			t.Fatalf("dead index member retained = %v, %v", present, err)
		}
		for _, id := range []string{wantID, "expired-server"} {
			if !mr.Exists(allocationAdmittedKey(game, id)) {
				t.Fatalf("lookup changed admitted set for %s", id)
			}
		}
	}
}
