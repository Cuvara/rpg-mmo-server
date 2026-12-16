package redisstore

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/redis/go-redis/v9"
)

//go:embed testdata/publish_admissions.lua
var publishAdmissionsScriptSource string

var publishAdmissionsScript = redis.NewScript(publishAdmissionsScriptSource)

// PublishAdmissions atomically replaces the admitted set and player_count for a
// live server owned by gameID, refreshing the set's TTL to the registry TTL.
// userIDs must be a complete snapshot of distinct admitted users.
// It returns false without writes when the server is absent or owned by another
// game. This is the C# publisher's Go twin for tests; the gateway never calls it.
func (r *ServerRegistry) PublishAdmissions(ctx context.Context, serverID, gameID string, userIDs []string) (bool, error) {
	gameID = constants.GameOrDefault(gameID)
	args := make([]any, 0, 3+len(userIDs))
	args = append(args, constants.DefaultGameID, gameID, r.ttl.Milliseconds())
	args = append(args, toAny(userIDs)...)
	result, err := publishAdmissionsScript.Run(ctx, r.client,
		[]string{serverKey(serverID), allocationAdmittedKey(gameID, serverID)}, args...).Int64()
	if err != nil {
		return false, fmt.Errorf("redis publish admissions for server %s for game %s: %w", serverID, gameID, err)
	}
	return result == 1, nil
}
