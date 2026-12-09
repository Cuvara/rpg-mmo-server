package redisstore

import (
	"context"
	"testing"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// The Go reader's half of the sgl_id / sgl_version registry contract. The C#
// writer's half is GameServer.Tests/Registry/RegistryContractTests.cs and
// RedisServerRegistryTests.cs. Both fields are provenance only: the reader
// returns them and never fails on their absence.
const testSglID = "sgl1-sha256:381899a3ec72d6b8fba3d684eacfb4f5cf74c461a149fdb398a1e3f4e5c488b5"

func TestRegistry_SglFieldsRoundTrip(t *testing.T) {
	tests := []struct {
		name        string
		sglID       string
		sglVersion  string
		wantID      string
		wantVersion string
	}{
		{name: "both set", sglID: testSglID, sglVersion: "0.9.0", wantID: testSglID, wantVersion: "0.9.0"},
		{name: "both empty", wantID: "", wantVersion: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, reg := newTestRegistry(t)
			ctx := context.Background()
			info := testServer("gs-sgl", "map_sgl")
			info.Transport = "kcp"
			info.SglID, info.SglVersion = tt.sglID, tt.sglVersion
			if err := reg.Register(ctx, info); err != nil {
				t.Fatalf("Register(): %v", err)
			}

			fields, err := reg.client.HGetAll(ctx, serverKey(info.ServerID)).Result()
			if err != nil {
				t.Fatalf("HGetAll(): %v", err)
			}
			if got := fields[fieldSglID]; got != tt.wantID {
				t.Errorf("hash %s = %q, want %q", fieldSglID, got, tt.wantID)
			}
			if got := fields[fieldSglVersion]; got != tt.wantVersion {
				t.Errorf("hash %s = %q, want %q", fieldSglVersion, got, tt.wantVersion)
			}

			got, err := reg.GetServer(ctx, info.ServerID)
			if err != nil {
				t.Fatalf("GetServer(): %v", err)
			}
			want := info
			want.GameID = constants.DefaultGameID
			if got != want {
				t.Errorf("GetServer() = %+v, want %+v", got, want)
			}

			found, err := reg.FindByMapID(ctx, info.MapID)
			if err != nil || len(found) != 1 {
				t.Fatalf("FindByMapID() = %v, %v, want one server", found, err)
			}
			if found[0].SglID != tt.wantID || found[0].SglVersion != tt.wantVersion {
				t.Errorf("FindByMapID() sgl = %q/%q, want %q/%q",
					found[0].SglID, found[0].SglVersion, tt.wantID, tt.wantVersion)
			}
		})
	}
}

// An entry written by a pod that predates the SGL fields — the eight-field
// ADR-33 hash, raw HSET — reads back with empty SglID/SglVersion and no error,
// through every read path the gateway uses.
func TestRegistry_SglFieldsAbsentOnOlderEntries(t *testing.T) {
	_, reg := newTestRegistry(t)
	ctx := context.Background()
	old := map[string]any{
		"server_id": "gs-old", "map_id": "map_old", "addr": "10.0.0.1:9000",
		"transport": "kcp", "capacity": "100", "player_count": "3",
		"identity_key": "identity", "game_id": constants.DefaultGameID,
	}
	if err := reg.client.HSet(ctx, serverKey("gs-old"), old).Err(); err != nil {
		t.Fatal(err)
	}
	if err := reg.client.SAdd(ctx, mapKey("map_old"), "gs-old").Err(); err != nil {
		t.Fatal(err)
	}
	want := storage.ServerInfo{
		ServerID: "gs-old", MapID: "map_old", Addr: "10.0.0.1:9000", Transport: "kcp",
		Capacity: 100, PlayerCount: 3, IdentityKey: "identity", GameID: constants.DefaultGameID,
	}

	tests := []struct {
		name string
		read func() ([]storage.ServerInfo, error)
	}{
		{"GetServer", func() ([]storage.ServerInfo, error) {
			info, err := reg.GetServer(ctx, "gs-old")
			return []storage.ServerInfo{info}, err
		}},
		{"FindByMapID", func() ([]storage.ServerInfo, error) { return reg.FindByMapID(ctx, "map_old") }},
		{"FindByGameAndMapID", func() ([]storage.ServerInfo, error) {
			return reg.FindByGameAndMapID(ctx, constants.DefaultGameID, "map_old")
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
			if got[0].SglID != "" || got[0].SglVersion != "" {
				t.Errorf("sgl = %q/%q, want empty", got[0].SglID, got[0].SglVersion)
			}
		})
	}
}
