//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	gwregistry "github.com/duycuong/rpg-mmo/gateway/registry"
	gwserver "github.com/duycuong/rpg-mmo/gateway/server"
	gwsession "github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
)

const tenantScopeMap = "shared-map"

func TestTenantScopeSharedRedis(t *testing.T) {
	client := singleflightRedis(t, miniredis.RunT(t))
	reg := redisstore.NewServerRegistryWithClient(client, time.Minute)
	servers := []storage.ServerInfo{
		{ServerID: "tenanta-gs", GameID: "tenanta", MapID: tenantScopeMap, Addr: "127.0.0.1:19101", Transport: "kcp", Capacity: 10},
		{ServerID: "tenantb-gs", GameID: "tenantb", MapID: tenantScopeMap, Addr: "127.0.0.1:19102", Transport: "kcp", Capacity: 10},
	}
	for _, info := range servers {
		if err := reg.Register(context.Background(), info); err != nil {
			t.Fatal(err)
		}
	}
	gateways := make([]string, len(servers))
	for i, info := range servers {
		scope, err := gwregistry.NewScope(info.GameID)
		if err != nil {
			t.Fatal(err)
		}
		gateways[i] = startTenantScopeGateway(t, client, info.GameID, gwregistry.WithScope(scope))
	}
	for i, info := range servers {
		t.Run(info.GameID, func(t *testing.T) {
			c, auth := mgAuth(t, gateways[i], mgClientToken(t, "own-"+info.GameID, info.GameID), messages.EncodingProto)
			defer c.Close()
			if !auth.OK {
				t.Fatalf("own tenant auth refused: %s", auth.Error)
			}
			response := enterSingleflightMap(t, c, tenantScopeMap)
			assertTenantScopeAssignment(t, response, info, "own-"+info.GameID)
			if response.ServerAddr == servers[1-i].Addr {
				t.Fatal("own tenant received the other tenant's address")
			}

			// Both games pass auth in this direct-construction harness, so this
			// probes WithScope itself rather than relying on the GAMES gate.
			other := servers[1-i]
			foreign, foreignAuth := mgAuth(t, gateways[i], mgClientToken(t, "foreign-"+info.GameID, other.GameID), messages.EncodingProto)
			defer foreign.Close()
			if !foreignAuth.OK {
				if foreignAuth.Error == "" {
					t.Fatal("auth refusal has no error")
				}
				return
			}
			assertTenantScopeRefused(t, enterSingleflightMap(t, foreign, tenantScopeMap))
		})
	}
}

func TestTenantScopeLegacyEntry(t *testing.T) {
	for _, gameField := range []string{"empty", "absent"} {
		t.Run(gameField, func(t *testing.T) {
			client := singleflightRedis(t, miniredis.RunT(t))
			legacy := storage.ServerInfo{ServerID: "legacy-gs", MapID: tenantScopeMap, Addr: "127.0.0.1:19103", Transport: "kcp", Capacity: 10}
			reg := redisstore.NewServerRegistryWithClient(client, time.Minute)
			if err := reg.Register(context.Background(), legacy); err != nil {
				t.Fatal(err)
			}
			// Register normalises GameID. Recreate an older pod's hash while
			// preserving the real default-game map index and heartbeat TTL.
			key := constants.ServerRegistryKey + "id:" + legacy.ServerID
			if gameField == "empty" {
				if err := client.HSet(context.Background(), key, "game_id", "").Err(); err != nil {
					t.Fatal(err)
				}
			} else if err := client.HDel(context.Background(), key, "game_id").Err(); err != nil {
				t.Fatal(err)
			}
			scope, err := gwregistry.NewScope("tenanta")
			if err != nil {
				t.Fatal(err)
			}
			scoped := startTenantScopeGateway(t, client, "scoped", gwregistry.WithScope(scope))
			c, auth := mgAuth(t, scoped, mgClientToken(t, "tenant-player", "tenanta"), messages.EncodingProto)
			defer c.Close()
			if !auth.OK {
				t.Fatalf("tenant auth refused: %s", auth.Error)
			}
			assertTenantScopeRefused(t, enterSingleflightMap(t, c, tenantScopeMap))

			// No scope option and no allocator: the same legacy hash retains
			// its existing default-game meaning on an unscoped gateway.
			unscoped := startTenantScopeGateway(t, client, "unscoped")
			defaultClient, defaultAuth := mgAuth(t, unscoped, mgClientToken(t, "default-player", ""), messages.EncodingProto)
			defer defaultClient.Close()
			if !defaultAuth.OK {
				t.Fatalf("default-game auth refused: %s", defaultAuth.Error)
			}
			assertTenantScopeAssignment(t, enterSingleflightMap(t, defaultClient, tenantScopeMap), legacy, "default-player")
		})
	}
}

func tenantScopeJoinSecret(game string) string {
	return "tenant-scope-join-secret-" + constants.GameOrDefault(game)
}

func startTenantScopeGateway(t *testing.T, client *redis.Client, id string, opts ...gwregistry.Option) string {
	t.Helper()
	games, err := gwsession.ParseGames(constants.DefaultGameID + ",tenanta,tenantb")
	if err != nil {
		t.Fatal(err)
	}
	coord := redisstore.NewAllocationCoordinatorWithClient(client)
	registryOpts := []gwregistry.Option{gwregistry.WithCoordinator(coord), gwregistry.WithAllocationWait(2*time.Second, 10*time.Millisecond)}
	registryOpts = append(registryOpts, opts...)
	// Deliberately no allocator: refusal cannot fall through to a new pod.
	rs := gwregistry.NewRegistryService(redisstore.NewServerRegistryWithClient(client, time.Minute), registryOpts...)
	gw := gwserver.New(
		gwsession.NewSessionManager(redisstore.NewSessionStoreWithClient(client), "tenant-scope-"+id),
		rs, dotnetJWTSecret, logger.New("error"),
		gwserver.WithGames(games),
		gwserver.WithJoinTokenSecret(tenantScopeJoinSecret(constants.DefaultGameID)),
		gwserver.WithGameJoinTokenSecret("tenanta", tenantScopeJoinSecret("tenanta")),
		gwserver.WithGameJoinTokenSecret("tenantb", tenantScopeJoinSecret("tenantb")),
		gwserver.WithAllocationCoordinator(coord),
		gwserver.WithConnRateLimit(0, 0), gwserver.WithMsgRateLimit(0, 0),
	)
	runDone := make(chan error, 1)
	go func() { runDone <- gw.Run("127.0.0.1:0") }()
	t.Cleanup(func() {
		gw.Shutdown()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("gateway Run: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("gateway Run did not stop")
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for gw.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if gw.Addr() == "" {
		t.Fatal("gateway did not start")
	}
	return gw.Addr()
}

func assertTenantScopeRefused(t *testing.T, response messages.EnterWorldResponse) {
	t.Helper()
	if response.Error != "no server available for map" || response.ServerAddr != "" || response.JoinToken != "" {
		t.Fatalf("expected terminal refusal without address/token: error=%q, address=%q, has_token=%t", response.Error, response.ServerAddr, response.JoinToken != "")
	}
}

func assertTenantScopeAssignment(t *testing.T, response messages.EnterWorldResponse, info storage.ServerInfo, user string) {
	t.Helper()
	if response.Error != "" || response.ServerAddr != info.Addr || response.Transport != info.Transport {
		t.Fatalf("assignment: error=%q, address=%q, transport=%q; want %s/%s", response.Error, response.ServerAddr, response.Transport, info.Addr, info.Transport)
	}
	claims, err := jwt.Verify(response.JoinToken, tenantScopeJoinSecret(info.GameID))
	if err != nil {
		t.Fatalf("verify tenant join token: %v", err)
	}
	if claims.Game() != constants.GameOrDefault(info.GameID) || claims.ServerID != info.ServerID || claims.UserID != user {
		t.Fatalf("join claims game/server/user = %q/%q/%q", claims.Game(), claims.ServerID, claims.UserID)
	}
}
