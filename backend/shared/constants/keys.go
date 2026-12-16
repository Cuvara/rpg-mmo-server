package constants

// Redis key patterns. Use fmt.Sprintf to fill placeholders.
const (
	SessionKeyPrefix  = "session:" // session:{user_id} (default) or session:{game}:{user_id}
	ServerRegistryKey = "servers:" // servers:{map_id}
	EventStreamPrefix = "events:"  // events:{stream_name}
	// AllocationKeyPrefix namespaces expiring allocation locks and reservations.
	// alloc:fence is the only permanent key: one bounded integer fencing counter.
	AllocationKeyPrefix = "alloc:"

	// GameEventStream is the LOGICAL name of the cross-server gameplay event
	// stream.
	GameEventStream = "game"

	// KickEventStream is the LOGICAL name of the gateway -> game-server
	// control stream (concrete Redis key "events:kick").
	KickEventStream = "kick"

	// EventSessionSuperseded is the event type carried on KickEventStream.
	EventSessionSuperseded = "session_superseded"

	// GatewayKickStream is the LOGICAL name of the gateway -> gateway control
	// stream (concrete Redis key "events:gateway_kick").
	GatewayKickStream = "gateway_kick"

	// EventGatewaySuperseded is the event type carried on GatewayKickStream.
	EventGatewaySuperseded = "gateway_superseded"
)

// SessionKey returns the session store key for a game and user.
func SessionKey(gameID, userID string) string {
	if GameOrDefault(gameID) == DefaultGameID {
		return SessionKeyPrefix + userID
	}
	return SessionKeyPrefix + gameID + ":" + userID
}
