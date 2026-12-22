// Package friends implements ADR-37 game-scoped friendship storage and RPCs.
// Each directed edge is owned by a user and keyed by the other user's UUID in
// gamectx.Scoped(game, "friend"). Values contain state and since (Unix seconds).
// Owners may read edges; only the server may write them. Paired changes use one
// version-checked MultiUpdate. Nakama's global friend graph cannot isolate games
// and cannot attach game metadata on FriendsAdd, so ADR-37 rejects that model.
package friends
