package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/gameid"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// SessionData is the JSON object stored for each active session in the session
// store. It replaces the plain user_id string that was stored previously.
type SessionData struct {
	GatewayID  string `json:"gateway_id"`
	OwnerToken string `json:"owner_token,omitempty"`
	ServerID   string `json:"server_id"`
	MapID      string `json:"map_id"`
	// JoinTokenJTI is the jti claim of the join token minted for this session's
	// most recent map assignment. It is the discriminator the duplicate-login
	// kick is keyed on: the game server tags each connection with the jti it
	// joined with, and a SessionSupersededEvent kicks only the connection whose
	// jti matches — so a supersede event that arrives AFTER the newer login has
	// already joined can never kick the newer connection (newest login wins).
	// Empty until EnterWorld, and for sessions written before this field
	// existed (both mean: nothing joined a game server under this session, so
	// there is nothing to kick).
	JoinTokenJTI string `json:"join_token_jti,omitempty"`
	CreatedAt    int64  `json:"created_at"`
	LastActivity int64  `json:"last_activity"`
}

// SessionManager handles session lifecycle using a SessionStore.
//
// The store is an interface (shared/storage), so the manager behaves identically
// against the in-memory implementation (tests, single-process dev) and the Redis
// implementation (multi-instance production) — the gateway itself stays stateless.
type SessionManager struct {
	store     storage.SessionStore
	gatewayID string
}

// NewSessionManager creates a SessionManager backed by the given store.
// gatewayID identifies the owning gateway instance (hostname or --instance-id).
func NewSessionManager(store storage.SessionStore, gatewayID ...string) *SessionManager {
	gid := ""
	if len(gatewayID) > 0 {
		gid = gatewayID[0]
	}
	return &SessionManager{store: store, gatewayID: gid}
}

// SessionKey returns the store key holding a user's session record
// (constants.SessionKeyPrefix + userID).
func SessionKey(userID string) string {
	return GameSessionKey(constants.DefaultGameID, userID)
}

// GameSessionKey returns the store key for a game and user.
func GameSessionKey(game, userID string) string {
	return constants.SessionKey(game, userID)
}

// CreateSession stores a new session entry for the user as a JSON object.
// Returns the session key.
func (m *SessionManager) CreateSession(ctx context.Context, userID string) (string, error) {
	return m.CreateGameSession(ctx, constants.DefaultGameID, userID)
}

// CreateGameSession stores a session for the given game and user.
func (m *SessionManager) CreateGameSession(ctx context.Context, game, userID string) (string, error) {
	key := GameSessionKey(game, userID)
	now := time.Now().Unix()
	data := SessionData{
		GatewayID:    m.gatewayID,
		CreatedAt:    now,
		LastActivity: now,
	}
	value, err := json.Marshal(data)
	if err != nil {
		return "", fmt.Errorf("create session: marshal: %w", err)
	}
	if err := m.store.Set(ctx, key, value, constants.SessionTTL); err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return key, nil
}

func newOwnerToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("mint owner token: %w", err)
	}
	return fmt.Sprintf("%x", b), nil
}

// ClaimGameSession atomically replaces a user's session and returns the new
// fencing token and the previous decoded record, if any.
func (m *SessionManager) ClaimGameSession(ctx context.Context, game, userID string) (string, *SessionData, error) {
	token, err := newOwnerToken()
	if err != nil {
		return "", nil, err
	}
	now := time.Now().Unix()
	value, err := json.Marshal(SessionData{GatewayID: m.gatewayID, OwnerToken: token, CreatedAt: now, LastActivity: now})
	if err != nil {
		return "", nil, fmt.Errorf("claim session: marshal: %w", err)
	}
	key := GameSessionKey(game, userID)
	var raw []byte
	if os, ok := m.store.(storage.SessionOwnershipStore); ok {
		raw, err = os.Swap(ctx, key, value, constants.SessionTTL)
	} else {
		// Legacy stores retain the old read-then-write behaviour. Only the
		// optional ownership extension provides cross-instance fencing.
		raw, _ = m.store.Get(ctx, key)
		err = m.store.Set(ctx, key, value, constants.SessionTTL)
	}
	if err != nil {
		return "", nil, fmt.Errorf("claim session: %w", err)
	}
	if raw == nil {
		return token, nil, nil
	}
	var prev SessionData
	if json.Unmarshal(raw, &prev) != nil {
		return token, &SessionData{}, nil
	}
	return token, &prev, nil
}

// ReleaseGameSession deletes a record only while token still owns it.
func (m *SessionManager) ReleaseGameSession(ctx context.Context, game, userID, token string) (bool, error) {
	key := GameSessionKey(game, userID)
	if os, ok := m.store.(storage.SessionOwnershipStore); ok {
		return os.DeleteIfOwner(ctx, key, token)
	}
	err := m.store.Delete(ctx, key)
	return err == nil, err
}

// RefreshOwnedGameSession renews the current owner's sliding session TTL.
func (m *SessionManager) RefreshOwnedGameSession(ctx context.Context, game, userID, token string) (bool, error) {
	key := GameSessionKey(game, userID)
	if os, ok := m.store.(storage.SessionOwnershipStore); ok {
		return os.RefreshIfOwner(ctx, key, token, constants.SessionTTL)
	}
	err := m.store.Refresh(ctx, key, constants.SessionTTL)
	return err == nil, err
}

// UpdateOwnedGameSession fences the read-modify-write at the store boundary.
func (m *SessionManager) UpdateOwnedGameSession(ctx context.Context, game, userID, token string, mutFn func(*SessionData)) (bool, error) {
	os, ok := m.store.(storage.SessionOwnershipStore)
	if !ok {
		err := m.UpdateGameSession(ctx, game, userID, mutFn)
		return err == nil, err
	}
	if token == "" {
		return false, nil
	}
	key := GameSessionKey(game, userID)
	raw, err := m.store.Get(ctx, key)
	if err != nil {
		return false, err
	}
	var sd SessionData
	if err := json.Unmarshal(raw, &sd); err != nil {
		return false, err
	}
	if sd.OwnerToken != token {
		return false, nil
	}
	mutFn(&sd)
	// Mutators change association data, never session ownership.
	sd.OwnerToken = token
	sd.LastActivity = time.Now().Unix()
	value, err := json.Marshal(sd)
	if err != nil {
		return false, err
	}
	return os.SetIfOwner(ctx, key, token, value, constants.SessionTTL)
}

// GetSession reads and decodes the session data for the given user. Returns
// ErrNotFound (via the store) when no session exists.
func (m *SessionManager) GetSession(ctx context.Context, userID string) (SessionData, error) {
	return m.GetGameSession(ctx, constants.DefaultGameID, userID)
}

// GetGameSession reads the session for the given game and user.
func (m *SessionManager) GetGameSession(ctx context.Context, game, userID string) (SessionData, error) {
	key := GameSessionKey(game, userID)
	raw, err := m.store.Get(ctx, key)
	if err != nil {
		return SessionData{}, fmt.Errorf("get session: %w", err)
	}
	var sd SessionData
	if err := json.Unmarshal(raw, &sd); err != nil {
		return SessionData{}, fmt.Errorf("get session: unmarshal: %w", err)
	}
	return sd, nil
}

// ValidateSession checks if a session exists and is still valid.
// Returns the stored user ID (backward-compatible: callers used to receive a
// plain user_id string; now the user_id is the key suffix).
func (m *SessionManager) ValidateSession(ctx context.Context, sessionID string) (string, error) {
	data, err := m.store.Get(ctx, sessionID)
	if err != nil {
		return "", fmt.Errorf("validate session: %w", err)
	}
	var sd SessionData
	if json.Unmarshal(data, &sd) == nil && sd.CreatedAt > 0 {
		userID := sessionID
		if len(userID) > len(constants.SessionKeyPrefix) {
			userID = userID[len(constants.SessionKeyPrefix):]
		}
		if game, user, ok := strings.Cut(userID, ":"); ok && user != "" && game != constants.DefaultGameID && gameid.ValidGameID(game) {
			return user, nil
		}
		return userID, nil
	}
	return string(data), nil
}

// RefreshSession extends the TTL of a live session. Called on client activity so
// an active player never expires mid-session. Returns an error when the session
// is already gone, letting the caller force a re-authentication.
func (m *SessionManager) RefreshSession(ctx context.Context, sessionID string) error {
	if err := m.store.Refresh(ctx, sessionID, constants.SessionTTL); err != nil {
		return fmt.Errorf("refresh session: %w", err)
	}
	return nil
}

// UpdateSession reads the session, applies mutFn, and writes it back with the
// full SessionTTL. This is used to attach server_id/map_id after map assignment.
func (m *SessionManager) UpdateSession(ctx context.Context, userID string, mutFn func(*SessionData)) error {
	return m.UpdateGameSession(ctx, constants.DefaultGameID, userID, mutFn)
}

// UpdateGameSession updates the session for the given game and user.
func (m *SessionManager) UpdateGameSession(ctx context.Context, game, userID string, mutFn func(*SessionData)) error {
	key := GameSessionKey(game, userID)
	raw, err := m.store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("update session: read: %w", err)
	}
	var sd SessionData
	if err := json.Unmarshal(raw, &sd); err != nil {
		return fmt.Errorf("update session: unmarshal: %w", err)
	}
	mutFn(&sd)
	sd.LastActivity = time.Now().Unix()
	value, err := json.Marshal(sd)
	if err != nil {
		return fmt.Errorf("update session: marshal: %w", err)
	}
	if err := m.store.Set(ctx, key, value, constants.SessionTTL); err != nil {
		return fmt.Errorf("update session: write: %w", err)
	}
	return nil
}

// GatewayID returns the gateway instance ID this manager was created with.
func (m *SessionManager) GatewayID() string {
	return m.gatewayID
}

// DestroySession removes a session from the store.
func (m *SessionManager) DestroySession(ctx context.Context, sessionID string) error {
	if err := m.store.Delete(ctx, sessionID); err != nil {
		return fmt.Errorf("destroy session: %w", err)
	}
	return nil
}
