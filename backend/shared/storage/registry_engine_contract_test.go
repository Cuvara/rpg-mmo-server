package storage

import (
	"context"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// The memory registry stores the ServerInfo struct, so EngineContract must
// survive Register and every read path unchanged; empty stays empty.
func TestMemoryServerRegistry_EngineContractRoundTrip(t *testing.T) {
	tests := []struct {
		name     string
		contract string
	}{
		{name: "set", contract: "1.0"},
		{name: "empty", contract: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := NewMemoryServerRegistryWithTTL(time.Hour)
			ctx := context.Background()
			info := ServerInfo{
				ServerID: "gs-ec", MapID: "map_ec", Addr: "127.0.0.1:9000", Transport: "kcp",
				Capacity: 100, SglID: "sgl1-sha256:00", SglVersion: "0.11.0",
				EngineContract: tt.contract,
			}
			if err := reg.Register(ctx, info); err != nil {
				t.Fatalf("Register(): %v", err)
			}
			want := info
			want.GameID = constants.DefaultGameID

			got, err := reg.GetServer(ctx, info.ServerID)
			if err != nil {
				t.Fatalf("GetServer(): %v", err)
			}
			if got != want {
				t.Errorf("GetServer() = %+v, want %+v", got, want)
			}
			found, err := reg.FindByGameAndMapID(ctx, constants.DefaultGameID, info.MapID)
			if err != nil || len(found) != 1 {
				t.Fatalf("FindByGameAndMapID() = %v, %v, want one server", found, err)
			}
			if found[0].EngineContract != tt.contract {
				t.Errorf("FindByGameAndMapID() engine contract = %q, want %q", found[0].EngineContract, tt.contract)
			}
		})
	}
}
