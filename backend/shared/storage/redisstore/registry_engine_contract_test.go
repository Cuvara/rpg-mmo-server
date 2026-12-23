package redisstore

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// The Go reader's half of the engine_contract registry contract (the eleventh
// servers:id hash field). The C# writer's half is in
// GameServer.Tests/Registry/. An absent field reads as empty, never as an error.

func TestRegistry_EngineContractRoundTrip(t *testing.T) {
	tests := []struct {
		name     string
		contract string
		want     string
	}{
		{name: "set", contract: "1.0", want: "1.0"},
		{name: "minor", contract: "2.13", want: "2.13"},
		{name: "empty", contract: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, reg := newTestRegistry(t)
			ctx := context.Background()
			info := testServer("gs-ec", "map_ec")
			info.Transport = "kcp"
			info.SglID, info.SglVersion = testSglID, "0.11.0"
			info.EngineContract = tt.contract
			if err := reg.Register(ctx, info); err != nil {
				t.Fatalf("Register(): %v", err)
			}

			fields, err := reg.client.HGetAll(ctx, serverKey(info.ServerID)).Result()
			if err != nil {
				t.Fatalf("HGetAll(): %v", err)
			}
			got, ok := fields[fieldEngineContract]
			if !ok {
				t.Fatalf("hash has no %s field; the writer must always pass ARGV[13]", fieldEngineContract)
			}
			if got != tt.want {
				t.Errorf("hash %s = %q, want %q", fieldEngineContract, got, tt.want)
			}
			if len(fields) != len(registryHashFields) {
				t.Errorf("hash has %d fields, want %d", len(fields), len(registryHashFields))
			}

			read, err := reg.GetServer(ctx, info.ServerID)
			if err != nil {
				t.Fatalf("GetServer(): %v", err)
			}
			want := info
			want.GameID = constants.DefaultGameID
			if read != want {
				t.Errorf("GetServer() = %+v, want %+v", read, want)
			}

			found, err := reg.FindByGameAndMapID(ctx, constants.DefaultGameID, info.MapID)
			if err != nil || len(found) != 1 {
				t.Fatalf("FindByGameAndMapID() = %v, %v, want one server", found, err)
			}
			if found[0].EngineContract != tt.want {
				t.Errorf("FindByGameAndMapID() engine contract = %q, want %q", found[0].EngineContract, tt.want)
			}
		})
	}
}

// An entry written by a pod that predates engine_contract (the ten-field hash,
// raw HSET) reads back with an empty EngineContract and keeps its SGL fields.
func TestRegistry_EngineContractAbsentOnOlderEntries(t *testing.T) {
	_, reg := newTestRegistry(t)
	ctx := context.Background()
	old := map[string]any{
		"server_id": "gs-ten", "map_id": "map_ten", "addr": "10.0.0.2:9000",
		"transport": "kcp", "capacity": "100", "player_count": "1",
		"identity_key": "identity", "game_id": constants.DefaultGameID,
		"sgl_id": testSglID, "sgl_version": "0.10.0",
	}
	if err := reg.client.HSet(ctx, serverKey("gs-ten"), old).Err(); err != nil {
		t.Fatal(err)
	}
	if err := reg.client.SAdd(ctx, mapKey("map_ten"), "gs-ten").Err(); err != nil {
		t.Fatal(err)
	}
	want := storage.ServerInfo{
		ServerID: "gs-ten", MapID: "map_ten", Addr: "10.0.0.2:9000", Transport: "kcp",
		Capacity: 100, PlayerCount: 1, IdentityKey: "identity", GameID: constants.DefaultGameID,
		SglID: testSglID, SglVersion: "0.10.0",
	}

	tests := []struct {
		name string
		read func() ([]storage.ServerInfo, error)
	}{
		{"GetServer", func() ([]storage.ServerInfo, error) {
			info, err := reg.GetServer(ctx, "gs-ten")
			return []storage.ServerInfo{info}, err
		}},
		{"FindByMapID", func() ([]storage.ServerInfo, error) { return reg.FindByMapID(ctx, "map_ten") }},
		{"FindByGameAndMapID", func() ([]storage.ServerInfo, error) {
			return reg.FindByGameAndMapID(ctx, constants.DefaultGameID, "map_ten")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.read()
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("read = %+v, want [%+v]", got, want)
			}
			if got[0].EngineContract != "" {
				t.Errorf("EngineContract = %q, want empty", got[0].EngineContract)
			}
		})
	}
}

// Pins the eleven-field order and the register script's ARGV[13] write, so a
// change on one side of the contract fails here and not in production.
func TestRegistry_EngineContractContract(t *testing.T) {
	wantFields := []string{
		"server_id", "map_id", "addr", "transport", "capacity", "player_count",
		"identity_key", "game_id", "sgl_id", "sgl_version", "engine_contract",
	}
	if !slices.Equal(registryHashFields, wantFields) {
		t.Errorf("registryHashFields = %v, want %v", registryHashFields, wantFields)
	}
	for _, fragment := range []string{
		"-- ARGV[1] default game id; ARGV[2] ttl in ms; ARGV[3..13] server_id, map_id, addr,\n",
		"-- transport, capacity, player_count, identity_key, game_id, sgl_id, sgl_version,\n-- engine_contract.\n",
		"'sgl_id', ARGV[11], 'sgl_version', ARGV[12], 'engine_contract', ARGV[13])\n",
	} {
		if !strings.Contains(registerScriptSource, fragment) {
			t.Errorf("register script lacks %q", fragment)
		}
	}
}
