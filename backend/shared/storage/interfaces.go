package storage

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a requested key/record does not exist (or has
// expired). Callers can test for it with errors.Is.
var ErrNotFound = errors.New("not found")

// ErrGameMismatch is returned when a server id is already owned by another game.
// Callers can test for it with errors.Is.
var ErrGameMismatch = errors.New("server id registered to another game")

// ErrLeaseLost is returned when a reservation's lease has expired or been replaced.
var ErrLeaseLost = errors.New("storage: lease lost")

// ErrSlotFull is returned when the reported players and reservations fill a server.
var ErrSlotFull = errors.New("storage: slot full")

// Compile-time checks that every implementation satisfies its interface.
var (
	_ PlayerStore    = (*MemoryPlayerStore)(nil)
	_ SessionStore   = (*MemorySessionStore)(nil)
	_ ServerRegistry = (*MemoryServerRegistry)(nil)
	_ EventStream    = (*MemoryEventStream)(nil)
)

// --- Data types ---

// Lease identifies one lock acquisition; Token fences out an expired holder.
type Lease struct {
	Name  string
	Token int64
}

// SlotRequest describes a pending join and the server's reported capacity usage.
// TTL must be positive; PlayerCount must be non-negative.
// Redis uses the larger of PlayerCount and the registry's current player_count,
// counting only live reservations absent from the game server's admitted set as
// pending. Without an admitted set, every live reservation remains pending.
type SlotRequest struct {
	GameID, ServerID, UserID string
	Capacity, PlayerCount    int
	TTL                      time.Duration
}

// SlotReservation is a pending join. Existing marks an idempotent lookup or retry.
type SlotReservation struct {
	GameID, ServerID, UserID string
	ExpiresAt                time.Time
	Existing                 bool
}

// PlayerState holds persistent player data.
type PlayerState struct {
	UserID string  `json:"user_id"`
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	HP     int     `json:"hp"`
	MaxHP  int     `json:"max_hp"`
	MapID  string  `json:"map_id"`
}

// ServerInfo describes a registered game server.
//
// Transport is the realtime gameplay transport the server listens with. Game
// servers always register "kcp" (transport.Gameplay); the gateway refuses to
// assign an entry with any other value, including empty (an entry from before
// the KCP-only migration), and forwards the value to clients in
// EnterWorldResponse.
type ServerInfo struct {
	ServerID    string `json:"server_id"`
	MapID       string `json:"map_id"`
	Addr        string `json:"addr"`
	Transport   string `json:"transport,omitempty"`
	Capacity    int    `json:"capacity"`
	PlayerCount int    `json:"player_count"`

	// IdentityKey is the server's Ed25519 identity public key (ADR-25), base64
	// standard encoding with padding of exactly 32 raw bytes. The pod generates
	// it at startup and publishes it here; the gateway forwards it to clients in
	// EnterWorldResponse.ServerPublicKey.
	//
	// It is written by the C# game server and read by the Go gateway with NO
	// translation layer, so the Redis hash field name ("identity_key") and this
	// encoding are a cross-language contract — see
	// GameServer.Registry.RedisServerRegistry and
	// GameServer.Net.Sealed.ServerIdentity. Use sealed.EncodeIdentityKey /
	// sealed.DecodeIdentityKey rather than calling base64 directly, so the two
	// sides cannot drift on padding.
	//
	// Empty for a server older than ADR-25, which is why nothing may treat an
	// empty value as an error. It is also why anything that can WRITE a registry
	// entry can publish its own key and be believed: ADR-4's trusted backend
	// network is load-bearing for this field, and ADR-25 §6 says so explicitly
	// rather than leaving it assumed.
	IdentityKey string `json:"identity_key,omitempty"`

	// GameID identifies the owning game; empty/absent means constants.DefaultGameID.
	GameID string `json:"game_id"`

	// SglID is the Shared.GameLogic identity the game server was built against
	// (C# Shared.GameLogic.SglIdentity.Id, format "sgl1-sha256:<hex>"), and
	// SglVersion is that package's version (SglIdentity.Version).
	//
	// Both are written by the C# game server (GameServer.Registry.RedisServerRegistry,
	// hash fields "sgl_id" and "sgl_version") and read here with no translation
	// layer, so the field names are a cross-language contract. They are provenance
	// only: they tell an operator which logic build a live pod runs. Empty means an
	// entry written by a pod that predates the fields, which is never an error, and
	// the gateway never compares them — the join-time SGL check is the game
	// server's, not the registry's.
	SglID      string `json:"sgl_id,omitempty"`
	SglVersion string `json:"sgl_version,omitempty"`

	// EngineContract is the engine contract version MAJOR.MINOR the game server
	// implements (C# GameServer.Content.EngineContract.Version). It is written by
	// the C# game server (GameServer.Registry.RedisServerRegistry, hash field
	// "engine_contract") and read here with no translation layer. Empty means an
	// entry written by an older pod that predates the field, which is never an
	// error.
	EngineContract string `json:"engine_contract,omitempty"`
}

// Event is a cross-server event message.
type Event struct {
	Type    string `json:"type"`
	Payload []byte `json:"payload"`
}

// --- Interfaces ---

// AllocationCoordinator serializes allocation and atomically reserves server slots.
// Lock names are caller-defined and must include the game and allocation scope.
// All TTLs are positive and rounded up to milliseconds. Empty games use the default.
type AllocationCoordinator interface {
	// AcquireLock returns ok=false without error while another holder owns name.
	AcquireLock(ctx context.Context, name string, ttl time.Duration) (Lease, bool, error)
	// ExtendLock and ReleaseLock return false when the token no longer owns the lock.
	ExtendLock(ctx context.Context, lease Lease, ttl time.Duration) (bool, error)
	ReleaseLock(ctx context.Context, lease Lease) (bool, error)
	// ReserveSlot requires a live lease, returns the same live allocation on retry,
	// and lets already-admitted Redis users retain their slot. New Redis admissions
	// require max(PlayerCount, registry player_count) plus live reservations for
	// users absent from the admitted set to be below Capacity. Memory has no game
	// server admissions publisher and uses PlayerCount plus all live reservations.
	ReserveSlot(ctx context.Context, lease Lease, req SlotRequest) (SlotReservation, error)
	// LookupReservation returns a live reservation without refreshing it, or ErrNotFound.
	LookupReservation(ctx context.Context, gameID, userID string) (SlotReservation, error)
	// ReleaseSlot preserves a player index that now names a different server.
	ReleaseSlot(ctx context.Context, gameID, serverID, userID string) error
}

// PlayerStore persists player game state.
type PlayerStore interface {
	SavePlayer(ctx context.Context, state *PlayerState) error
	LoadPlayer(ctx context.Context, userID string) (*PlayerState, error)
	DeletePlayer(ctx context.Context, userID string) error
}

// SessionStore manages session data in a key-value store.
type SessionStore interface {
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	// Refresh extends the TTL of an existing key without rewriting its value.
	// Returns an error if the key is missing or already expired.
	Refresh(ctx context.Context, key string, ttl time.Duration) error
}

// SessionOwnerField is the JSON field containing a session fencing token.
const SessionOwnerField = "owner_token"

// SessionOwnershipStore extends SessionStore with atomic ownership operations.
// Conditional operations never match an empty token, malformed JSON, or a
// value without a string owner_token field.
type SessionOwnershipStore interface {
	SessionStore
	Swap(ctx context.Context, key string, value []byte, ttl time.Duration) (prev []byte, err error)
	SetIfOwner(ctx context.Context, key, token string, value []byte, ttl time.Duration) (bool, error)
	RefreshIfOwner(ctx context.Context, key, token string, ttl time.Duration) (bool, error)
	DeleteIfOwner(ctx context.Context, key, token string) (bool, error)
}

// ServerRegistry tracks active game server instances.
//
// Implementations backed by an expiring store (Redis) drop a server entry when
// it stops calling Heartbeat within constants.ServerHeartbeatTTL, so lookups
// only ever return live servers.
type ServerRegistry interface {
	Register(ctx context.Context, info ServerInfo) error
	// Deregister is the game-blind graceful path; it removes the current owner.
	Deregister(ctx context.Context, serverID string) error
	// DeregisterForGame removes the hash and map index only for the owning game.
	// Empty gameID and absent or empty stored game_id mean constants.DefaultGameID.
	// An absent entry succeeds; a foreign owner returns an error wrapping ErrGameMismatch.
	DeregisterForGame(ctx context.Context, gameID, serverID string) error
	// FindByMapID returns live servers on mapID for constants.DefaultGameID only.
	FindByMapID(ctx context.Context, mapID string) ([]ServerInfo, error)
	// FindByGameAndMapID returns live servers owned by gameID on mapID.
	// An empty gameID means constants.DefaultGameID.
	FindByGameAndMapID(ctx context.Context, gameID, mapID string) ([]ServerInfo, error)
	UpdatePlayerCount(ctx context.Context, serverID string, count int) error
	// Heartbeat marks the server as alive, resetting its liveness TTL.
	// Returns an error if the server is unknown (or already expired).
	Heartbeat(ctx context.Context, serverID string) error
	// GetServer returns a single server by ID.
	GetServer(ctx context.Context, serverID string) (ServerInfo, error)
}

// DungeonIndex records which game server instance belongs to which party.
//
// ADR-26 decision 2: a dungeon instance is keyed by the PARTY, not by the
// content id. The first member's EnterWorld allocates a pod and publishes it
// here; every later member reads the same entry and is handed the same address.
// Keying by content would give every party in the game one shared dungeon,
// which is the opposite of instancing.
//
// Two keys rather than one, because allocation and lookup answer different
// questions:
//
//   - ClaimAllocation elects ONE member to do the allocating. Without it, four
//     members entering together allocate four pods and three of them are
//     orphaned immediately -- nothing else would ever look them up, because the
//     lookup below is keyed on a party that now points at the fourth.
//   - Publish/Lookup carry the answer. Losers of the election poll Lookup
//     rather than allocating.
//
// Entries expire: a party that never finishes entering must not pin a stale
// server id forever, and a dungeon pod that dies takes its own
// servers:id: hash with it, so a lookup that survived would resolve to nothing.
type DungeonIndex interface {
	// ClaimAllocation attempts to become the allocator for partyID. It returns
	// true exactly once per party until the claim expires or is released.
	ClaimAllocation(ctx context.Context, partyID, holder string, ttl time.Duration) (bool, error)

	// Publish records the allocated instance for partyID.
	Publish(ctx context.Context, partyID, serverID string, ttl time.Duration) error

	// Lookup returns the instance recorded for partyID, or ErrNotFound.
	Lookup(ctx context.Context, partyID string) (string, error)

	// Release drops both the claim and the published entry. Called when the
	// allocation fails, so the next member to arrive retries rather than
	// polling for an entry that will never be published.
	Release(ctx context.Context, partyID string) error
}

// EventStream publishes and consumes cross-server events.
//
// Subscribe is non-blocking: it starts delivery in the background and returns.
// Durable implementations (Redis Streams) acknowledge a message only after the
// handler returns, giving at-least-once delivery.
type EventStream interface {
	Publish(ctx context.Context, stream string, event Event) error
	Subscribe(ctx context.Context, stream string, handler func(Event)) error
	Close() error
}
