package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// --- MemoryPlayerStore ---

// MemoryPlayerStore is an in-memory PlayerStore for testing.
type MemoryPlayerStore struct {
	mu      sync.RWMutex
	players map[string]*PlayerState
}

func NewMemoryPlayerStore() *MemoryPlayerStore {
	return &MemoryPlayerStore{players: make(map[string]*PlayerState)}
}

func (s *MemoryPlayerStore) SavePlayer(_ context.Context, state *PlayerState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *state
	s.players[state.UserID] = &cp
	return nil
}

func (s *MemoryPlayerStore) LoadPlayer(_ context.Context, userID string) (*PlayerState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.players[userID]
	if !ok {
		return nil, fmt.Errorf("player %s: %w", userID, ErrNotFound)
	}
	cp := *p
	return &cp, nil
}

func (s *MemoryPlayerStore) DeletePlayer(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.players, userID)
	return nil
}

// --- MemorySessionStore ---

type sessionEntry struct {
	value     []byte
	expiresAt time.Time
}

// MemorySessionStore is an in-memory SessionStore for testing.
type MemorySessionStore struct {
	mu       sync.RWMutex
	sessions map[string]sessionEntry
}

func NewMemorySessionStore() *MemorySessionStore {
	return &MemorySessionStore{sessions: make(map[string]sessionEntry)}
}

func (s *MemorySessionStore) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[key] = sessionEntry{
		value:     append([]byte{}, value...),
		expiresAt: time.Now().Add(ttl),
	}
	return nil
}

func (s *MemorySessionStore) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.sessions[key]
	if !ok {
		return nil, fmt.Errorf("session %s: %w", key, ErrNotFound)
	}
	if time.Now().After(entry.expiresAt) {
		return nil, fmt.Errorf("session %s expired", key)
	}
	return append([]byte{}, entry.value...), nil
}

func (s *MemorySessionStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, key)
	return nil
}

// Refresh extends the TTL of an existing session entry.
func (s *MemorySessionStore) Refresh(_ context.Context, key string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.sessions[key]
	if !ok {
		return fmt.Errorf("session %s: %w", key, ErrNotFound)
	}
	if time.Now().After(entry.expiresAt) {
		delete(s.sessions, key)
		return fmt.Errorf("session %s expired", key)
	}
	entry.expiresAt = time.Now().Add(ttl)
	s.sessions[key] = entry
	return nil
}

var _ SessionOwnershipStore = (*MemorySessionStore)(nil)

func validOwner(value []byte, token string) bool {
	if token == "" {
		return false
	}
	var obj map[string]any
	if json.Unmarshal(value, &obj) != nil {
		return false
	}
	v, ok := obj[SessionOwnerField].(string)
	return ok && v != "" && v == token
}

func memorySessionTTL(ttl time.Duration) (time.Duration, error) {
	if ttl <= 0 {
		return 0, fmt.Errorf("storage: session TTL must be positive")
	}
	ms := int64((ttl-1)/time.Millisecond + 1)
	if ms > math.MaxInt64/int64(time.Millisecond) {
		return 0, fmt.Errorf("storage: session TTL is too large")
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// Swap atomically replaces a session and returns its previous value.
func (s *MemorySessionStore) Swap(_ context.Context, key string, value []byte, ttl time.Duration) ([]byte, error) {
	ttl, err := memorySessionTTL(ttl)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var prev []byte
	if e, ok := s.sessions[key]; ok && !time.Now().After(e.expiresAt) {
		prev = append([]byte{}, e.value...)
	}
	s.sessions[key] = sessionEntry{value: append([]byte{}, value...), expiresAt: time.Now().Add(ttl)}
	return prev, nil
}

// SetIfOwner atomically replaces the value while token owns the session.
func (s *MemorySessionStore) SetIfOwner(_ context.Context, key, token string, value []byte, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, nil
	}
	ttl, err := memorySessionTTL(ttl)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.sessions[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(s.sessions, key)
		return false, nil
	}
	if !validOwner(e.value, token) {
		return false, nil
	}
	s.sessions[key] = sessionEntry{value: append([]byte{}, value...), expiresAt: time.Now().Add(ttl)}
	return true, nil
}

// RefreshIfOwner atomically renews the TTL while token owns the session.
func (s *MemorySessionStore) RefreshIfOwner(_ context.Context, key, token string, ttl time.Duration) (bool, error) {
	if token == "" {
		return false, nil
	}
	ttl, err := memorySessionTTL(ttl)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.sessions[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(s.sessions, key)
		return false, nil
	}
	if !validOwner(e.value, token) {
		return false, nil
	}
	e.expiresAt = time.Now().Add(ttl)
	s.sessions[key] = e
	return true, nil
}

// DeleteIfOwner atomically deletes the session while token owns it.
func (s *MemorySessionStore) DeleteIfOwner(_ context.Context, key, token string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.sessions[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(s.sessions, key)
		return false, nil
	}
	if !validOwner(e.value, token) {
		return false, nil
	}
	delete(s.sessions, key)
	return true, nil
}

// --- MemoryServerRegistry ---

// MemoryServerRegistry is an in-memory ServerRegistry for testing.
//
// Heartbeat expiry is opt-in: the zero TTL (from NewMemoryServerRegistry) keeps
// entries forever, which is what in-process tests and single-node dev runs want.
// Use NewMemoryServerRegistryWithTTL to mirror the Redis liveness behaviour.
type MemoryServerRegistry struct {
	mu      sync.RWMutex
	ttl     time.Duration
	servers map[string]*registryEntry
}

type registryEntry struct {
	info     ServerInfo
	lastSeen time.Time
}

func NewMemoryServerRegistry() *MemoryServerRegistry {
	return &MemoryServerRegistry{servers: make(map[string]*registryEntry)}
}

// NewMemoryServerRegistryWithTTL creates a registry that drops servers which
// have not called Heartbeat within ttl. A ttl <= 0 disables expiry.
func NewMemoryServerRegistryWithTTL(ttl time.Duration) *MemoryServerRegistry {
	return &MemoryServerRegistry{ttl: ttl, servers: make(map[string]*registryEntry)}
}

// alive reports whether the entry is still within its heartbeat window.
// Caller must hold at least a read lock.
func (r *MemoryServerRegistry) alive(e *registryEntry) bool {
	if r.ttl <= 0 {
		return true
	}
	return time.Since(e.lastSeen) < r.ttl
}

// Register stores a server and renews its liveness window. Returns ErrGameMismatch
// if a live entry with the same server id belongs to another game.
func (r *MemoryServerRegistry) Register(_ context.Context, info ServerInfo) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	info.GameID = constants.GameOrDefault(info.GameID)
	if existing, ok := r.servers[info.ServerID]; ok && r.alive(existing) && constants.GameOrDefault(existing.info.GameID) != info.GameID {
		return fmt.Errorf("register server %s for game %s: %w", info.ServerID, info.GameID, ErrGameMismatch)
	}
	r.servers[info.ServerID] = &registryEntry{info: info, lastSeen: time.Now()}
	return nil
}

// Heartbeat resets the liveness window for the server.
func (r *MemoryServerRegistry) Heartbeat(_ context.Context, serverID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.servers[serverID]
	if !ok || !r.alive(e) {
		return fmt.Errorf("server %s: %w", serverID, ErrNotFound)
	}
	e.lastSeen = time.Now()
	return nil
}

// GetServer returns a single live server by ID.
func (r *MemoryServerRegistry) GetServer(_ context.Context, serverID string) (ServerInfo, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.servers[serverID]
	if !ok || !r.alive(e) {
		return ServerInfo{}, fmt.Errorf("server %s: %w", serverID, ErrNotFound)
	}
	info := e.info
	info.GameID = constants.GameOrDefault(info.GameID)
	return info, nil
}

func (r *MemoryServerRegistry) Deregister(_ context.Context, serverID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.servers, serverID)
	return nil
}

// DeregisterForGame removes a live entry only if its normalized owner matches.
func (r *MemoryServerRegistry) DeregisterForGame(_ context.Context, gameID, serverID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.servers[serverID]
	if !ok || !r.alive(e) {
		return nil
	}
	gameID = constants.GameOrDefault(gameID)
	if constants.GameOrDefault(e.info.GameID) != gameID {
		return fmt.Errorf("deregister server %s for game %s: %w", serverID, gameID, ErrGameMismatch)
	}
	delete(r.servers, serverID)
	return nil
}

// FindByMapID returns live servers on mapID for the default game only.
func (r *MemoryServerRegistry) FindByMapID(ctx context.Context, mapID string) ([]ServerInfo, error) {
	return r.FindByGameAndMapID(ctx, constants.DefaultGameID, mapID)
}

// FindByGameAndMapID returns live servers owned by gameID on mapID.
// An empty gameID means constants.DefaultGameID.
func (r *MemoryServerRegistry) FindByGameAndMapID(_ context.Context, gameID, mapID string) ([]ServerInfo, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	gameID = constants.GameOrDefault(gameID)
	var result []ServerInfo
	for _, e := range r.servers {
		if e.info.MapID == mapID && constants.GameOrDefault(e.info.GameID) == gameID && r.alive(e) {
			info := e.info
			info.GameID = constants.GameOrDefault(info.GameID)
			result = append(result, info)
		}
	}
	return result, nil
}

func (r *MemoryServerRegistry) UpdatePlayerCount(_ context.Context, serverID string, count int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.servers[serverID]
	if !ok || !r.alive(e) {
		return fmt.Errorf("server %s: %w", serverID, ErrNotFound)
	}
	e.info.PlayerCount = count
	return nil
}

// --- MemoryEventStream ---

// MemoryEventStream is an in-memory EventStream for testing.
type MemoryEventStream struct {
	mu          sync.RWMutex
	subscribers map[string][]func(Event)
	closed      bool
}

func NewMemoryEventStream() *MemoryEventStream {
	return &MemoryEventStream{subscribers: make(map[string][]func(Event))}
}

func (s *MemoryEventStream) Publish(_ context.Context, stream string, event Event) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return fmt.Errorf("event stream closed")
	}
	for _, handler := range s.subscribers[stream] {
		go handler(event)
	}
	return nil
}

func (s *MemoryEventStream) Subscribe(_ context.Context, stream string, handler func(Event)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("event stream closed")
	}
	s.subscribers[stream] = append(s.subscribers[stream], handler)
	return nil
}

func (s *MemoryEventStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

// MemoryDungeonIndex is an in-process storage.DungeonIndex for tests and for
// the gateway's default (non-Redis) backend.
//
// TTLs are honoured, not ignored: the expiry is half the behaviour this index
// has -- a claim that never expired would wedge a party permanently after one
// gateway crash, and a test that cannot reach that case cannot pin it.
type MemoryDungeonIndex struct {
	mu      sync.Mutex
	claims  map[string]memoryDungeonEntry
	parties map[string]memoryDungeonEntry
	now     func() time.Time
}

type memoryDungeonEntry struct {
	value     string
	expiresAt time.Time
}

// NewMemoryDungeonIndex creates an empty index.
func NewMemoryDungeonIndex() *MemoryDungeonIndex {
	return &MemoryDungeonIndex{
		claims:  make(map[string]memoryDungeonEntry),
		parties: make(map[string]memoryDungeonEntry),
		now:     time.Now,
	}
}

// SetClock replaces the clock, so a test can reach expiry without sleeping.
func (m *MemoryDungeonIndex) SetClock(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

// ClaimAllocation returns true for the first caller and false while the claim
// is unexpired.
func (m *MemoryDungeonIndex) ClaimAllocation(_ context.Context, partyID, holder string, ttl time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if e, ok := m.claims[partyID]; ok && m.now().Before(e.expiresAt) {
		return false, nil
	}
	m.claims[partyID] = memoryDungeonEntry{value: holder, expiresAt: m.now().Add(ttl)}
	return true, nil
}

// Publish records the instance for the party.
func (m *MemoryDungeonIndex) Publish(_ context.Context, partyID, serverID string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.parties[partyID] = memoryDungeonEntry{value: serverID, expiresAt: m.now().Add(ttl)}
	return nil
}

// Lookup returns the recorded instance, or ErrNotFound once it has expired.
func (m *MemoryDungeonIndex) Lookup(_ context.Context, partyID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.parties[partyID]
	if !ok || !m.now().Before(e.expiresAt) {
		return "", ErrNotFound
	}
	return e.value, nil
}

// Release drops both entries for the party.
func (m *MemoryDungeonIndex) Release(_ context.Context, partyID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.claims, partyID)
	delete(m.parties, partyID)
	return nil
}

// MemoryAllocationCoordinator is a mutex-protected AllocationCoordinator for tests
// and explicit in-process use. The gateway's default memory wiring can leave its
// coordinator nil to retain its existing single-process behaviour.
// No game server publishes admissions into this coordinator, so capacity remains
// PlayerCount plus all live reservations; Redis admission reconciliation is separate.
type MemoryAllocationCoordinator struct {
	mu      sync.Mutex
	now     func() time.Time
	fence   int64
	locks   map[string]memoryAllocationLease
	slots   map[memoryAllocationServer]map[string]time.Time
	players map[memoryAllocationPlayer]memoryAllocationEntry
}

type memoryAllocationLease struct {
	token     int64
	expiresAt time.Time
}

type memoryAllocationServer struct{ gameID, serverID string }
type memoryAllocationPlayer struct{ gameID, userID string }

type memoryAllocationEntry struct {
	serverID  string
	expiresAt time.Time
}

var _ AllocationCoordinator = (*MemoryAllocationCoordinator)(nil)

// NewMemoryAllocationCoordinator creates an empty coordinator with expiring leases.
func NewMemoryAllocationCoordinator() *MemoryAllocationCoordinator {
	return &MemoryAllocationCoordinator{
		now:     time.Now,
		locks:   make(map[string]memoryAllocationLease),
		slots:   make(map[memoryAllocationServer]map[string]time.Time),
		players: make(map[memoryAllocationPlayer]memoryAllocationEntry),
	}
}

// SetClock replaces the clock so tests can advance expiry without sleeping.
func (m *MemoryAllocationCoordinator) SetClock(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

func allocationTTL(ttl time.Duration) (time.Duration, error) {
	if ttl <= 0 {
		return 0, fmt.Errorf("storage: allocation TTL must be positive")
	}
	// Round up without overflowing a time.Duration near its maximum value.
	ms := (ttl-1)/time.Millisecond + 1
	if ms > time.Duration(math.MaxInt64)/time.Millisecond {
		return 0, fmt.Errorf("storage: allocation TTL is too large")
	}
	return ms * time.Millisecond, nil
}

// held checks ownership and lazily reaps an expired lock. Caller holds m.mu.
func (m *MemoryAllocationCoordinator) held(lease Lease, now time.Time) bool {
	entry, ok := m.locks[lease.Name]
	if ok && !now.Before(entry.expiresAt) {
		delete(m.locks, lease.Name)
		return false
	}
	return ok && lease.Token > 0 && entry.token == lease.Token
}

// AcquireLock elects one holder and issues a strictly increasing fencing token.
func (m *MemoryAllocationCoordinator) AcquireLock(ctx context.Context, name string, ttl time.Duration) (Lease, bool, error) {
	if err := ctx.Err(); err != nil {
		return Lease{}, false, fmt.Errorf("storage: acquire allocation lock: %w", err)
	}
	ttl, err := allocationTTL(ttl)
	if err != nil {
		return Lease{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if entry, ok := m.locks[name]; ok && now.Before(entry.expiresAt) {
		return Lease{}, false, nil
	}
	if m.fence == math.MaxInt64 {
		return Lease{}, false, fmt.Errorf("storage: allocation fencing counter exhausted")
	}
	m.fence++
	m.locks[name] = memoryAllocationLease{token: m.fence, expiresAt: now.Add(ttl)}
	return Lease{Name: name, Token: m.fence}, true, nil
}

// ExtendLock renews only the current holder's unexpired lease.
func (m *MemoryAllocationCoordinator) ExtendLock(ctx context.Context, lease Lease, ttl time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("storage: extend allocation lock: %w", err)
	}
	ttl, err := allocationTTL(ttl)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if !m.held(lease, now) {
		return false, nil
	}
	m.locks[lease.Name] = memoryAllocationLease{token: lease.Token, expiresAt: now.Add(ttl)}
	return true, nil
}

// ReleaseLock removes a lock only when its current token matches the lease.
func (m *MemoryAllocationCoordinator) ReleaseLock(ctx context.Context, lease Lease) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("storage: release allocation lock: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.held(lease, m.now()) {
		return false, nil
	}
	delete(m.locks, lease.Name)
	return true, nil
}

// prune removes expired slot members. Caller holds m.mu.
func (m *MemoryAllocationCoordinator) prune(server memoryAllocationServer, now time.Time) {
	for userID, expiry := range m.slots[server] {
		if !now.Before(expiry) {
			delete(m.slots[server], userID)
		}
	}
	if len(m.slots[server]) == 0 {
		delete(m.slots, server)
	}
}

// lookup returns a live player reservation without extending it. Caller holds m.mu.
func (m *MemoryAllocationCoordinator) lookup(gameID, userID string, now time.Time) (SlotReservation, bool) {
	player := memoryAllocationPlayer{gameID, userID}
	entry, ok := m.players[player]
	if !ok {
		return SlotReservation{}, false
	}
	server := memoryAllocationServer{gameID, entry.serverID}
	m.prune(server, now)
	expiry, live := m.slots[server][userID]
	if !now.Before(entry.expiresAt) || !live || !now.Before(expiry) {
		delete(m.players, player)
		return SlotReservation{}, false
	}
	return SlotReservation{GameID: gameID, ServerID: entry.serverID, UserID: userID, ExpiresAt: expiry, Existing: true}, true
}

// ReserveSlot atomically fences the holder, reuses a live allocation, and checks capacity.
func (m *MemoryAllocationCoordinator) ReserveSlot(ctx context.Context, lease Lease, req SlotRequest) (SlotReservation, error) {
	if err := ctx.Err(); err != nil {
		return SlotReservation{}, fmt.Errorf("storage: reserve allocation slot: %w", err)
	}
	ttl, err := allocationTTL(req.TTL)
	if err != nil {
		return SlotReservation{}, err
	}
	if req.PlayerCount < 0 {
		return SlotReservation{}, fmt.Errorf("storage: allocation player count must be non-negative")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if !m.held(lease, now) {
		return SlotReservation{}, fmt.Errorf("reserve slot: %w", ErrLeaseLost)
	}
	req.GameID = constants.GameOrDefault(req.GameID)
	server := memoryAllocationServer{req.GameID, req.ServerID}
	m.prune(server, now)
	existing, ok := m.lookup(req.GameID, req.UserID, now)
	if ok {
		server.serverID = existing.ServerID
	} else if req.PlayerCount >= req.Capacity || len(m.slots[server]) >= req.Capacity-req.PlayerCount {
		return SlotReservation{}, fmt.Errorf("reserve slot: %w", ErrSlotFull)
	}
	// Redis uses integer Unix milliseconds, so both implementations expose the
	// same precision even when the injected clock has sub-millisecond values.
	expiry := time.UnixMilli(now.UnixMilli()).Add(ttl)
	if m.slots[server] == nil {
		m.slots[server] = make(map[string]time.Time)
	}
	m.slots[server][req.UserID] = expiry
	m.players[memoryAllocationPlayer{req.GameID, req.UserID}] = memoryAllocationEntry{server.serverID, expiry}
	return SlotReservation{GameID: req.GameID, ServerID: server.serverID, UserID: req.UserID, ExpiresAt: expiry, Existing: ok}, nil
}

// LookupReservation returns the live allocation or an error wrapping ErrNotFound.
func (m *MemoryAllocationCoordinator) LookupReservation(ctx context.Context, gameID, userID string) (SlotReservation, error) {
	if err := ctx.Err(); err != nil {
		return SlotReservation{}, fmt.Errorf("storage: lookup allocation reservation: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if result, ok := m.lookup(constants.GameOrDefault(gameID), userID, m.now()); ok {
		return result, nil
	}
	return SlotReservation{}, fmt.Errorf("allocation reservation: %w", ErrNotFound)
}

// ReleaseSlot frees the named server's slot without deleting a different allocation.
func (m *MemoryAllocationCoordinator) ReleaseSlot(ctx context.Context, gameID, serverID, userID string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("storage: release allocation slot: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	gameID = constants.GameOrDefault(gameID)
	server := memoryAllocationServer{gameID, serverID}
	delete(m.slots[server], userID)
	m.prune(server, m.now())
	player := memoryAllocationPlayer{gameID, userID}
	if entry, ok := m.players[player]; ok && entry.serverID == serverID {
		delete(m.players, player)
	}
	return nil
}
