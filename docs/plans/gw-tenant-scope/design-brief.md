# gw-tenant-scope design brief (task lead, 2026-12-16)

Shared contract for the sub-sessions of task `gw-tenant-scope` (plan `s4-d-gw-tenant-scope`).
Every subtask implements against the API below exactly; deviations go back to the task lead.

## Decisions

1. **Scope key = game id (ADR-33).** A tenant is identified by the game id(s) it hosts. The scope
   uses only data that already exists: the server label is the registry hash field `game_id`
   (written by every C# pod as `GameOrDefault(GAMESERVER_GAME_ID)`), the request label is the
   authenticated `gid` claim (absent = `cuvara`). **No new JWT claim, no new `servers:id` field,
   no wire change.**
2. **Where the scope comes from: gateway configuration.** New env `GATEWAY_TENANT_SCOPE`
   (comma-separated game ids, same syntax/validation as `GAMES`), flag `--tenant-scope` overrides.
   - Unset/empty = **unscoped**: behaviour is byte-for-byte today's (one-tenant stack unchanged;
     an entry with empty `game_id` keeps meaning the default game).
   - Set = **scoped**: (a) every `GAMES` entry must be in the scope, otherwise the gateway refuses
     to start (fatal, names the setting and the game, never a secret); (b) a request for a game
     outside the scope is refused before the registry is read; (c) candidate servers are filtered:
     a server is a candidate only if `constants.GameOrDefault(info.GameID)` equals the requested game
     and that game is in the scope.
   - **Unlabeled entries (revised 2026-12-16 after the registry-scope worker's question):** the
     Redis store normalises an absent `game_id` to the default game when it reads the hash
     (`redisstore.infoFromFields`), and ADR-33 defines absent as `cuvara`. The scope keeps that
     meaning instead of changing the shared store: an unlabeled entry belongs to the default game
     and only to it. It is therefore **denied for every other tenant** (default-deny across
     scopes) and admitted only when the scope contains `cuvara`. No `backend/shared` change.
3. **Today's tenant shape is one stack per tenant (own gateway, own Redis).** The scope is defence
   in depth there; it becomes load-bearing for a shared Redis registry or a shared gateway. Both
   readings go in the design doc.

## API (package `github.com/duycuong/rpg-mmo/gateway/registry`)

New file `scope.go`:

```go
// Scope is the set of game ids (tenants) a gateway may allocate for. The zero value is unscoped.
type Scope struct { /* unexported: ids []string; set map[string]bool */ }
func ParseScope(raw string) (Scope, error)          // "" -> zero (unscoped); invalid id -> error wrapping ErrInvalidScope; uses shared/gameid.ValidGameID; dedups, keeps order
func NewScope(ids ...string) (Scope, error)
func (s Scope) Configured() bool
func (s Scope) IDs() []string                         // copy, nil when unscoped
func (s Scope) Allows(game string) bool               // unscoped: true for every game
// Admits reports whether a registry entry may serve requestedGame under this scope.
// Unscoped: constants.GameOrDefault(info.GameID) == requestedGame (today's rule).
// Scoped: constants.GameOrDefault(info.GameID) == requestedGame && s.Allows(requestedGame).
// An unlabeled entry is the default game (ADR-33): never admitted for another tenant.
func (s Scope) Admits(info storage.ServerInfo, requestedGame string) bool
var ErrInvalidScope = errors.New("invalid tenant scope")
var ErrOutOfScope  = errors.New("game is outside this gateway's tenant scope")
const EnvTenantScope = "GATEWAY_TENANT_SCOPE"
```

Option: `func WithScope(s Scope) Option` on `RegistryService`.

New file `allocation.go` (shaped like Agones `allocation.agones.dev/v1 GameServerAllocation`):

```go
const (
    LabelGame = "rpg-mmo/game" // selector label carrying the game id (tenant)
    LabelMap  = "rpg-mmo/map"  // selector label carrying the map id
    GameServerStateReady     = "Ready"
    GameServerStateAllocated = "Allocated"
    AllocationStateAllocated   = "Allocated"
    AllocationStateUnAllocated = "UnAllocated"
    AllocationStateContention  = "Contention"
)
type GameServerSelector struct {
    MatchLabels     map[string]string `json:"matchLabels,omitempty"`
    GameServerState string            `json:"gameServerState,omitempty"` // "", Ready or Allocated
}
type GameServerAllocation struct {
    Selectors  []GameServerSelector `json:"selectors"`
    Scheduling string               `json:"scheduling,omitempty"` // "Packed" | "Distributed"; informational for the registry backend
}
type GameServerStatusPort struct { Name string `json:"name"`; Port int32 `json:"port"` }
type GameServerAllocationStatus struct {
    State          string                 `json:"state"`
    GameServerName string                 `json:"gameServerName"`
    Address        string                 `json:"address"`
    Ports          []GameServerStatusPort `json:"ports"` // one entry named "game"
    // Server is the registry entry backing the result (transport, identity key,
    // capacity). Not part of the Agones shape; an Agones backend fills it from the
    // pod's own registration.
    Server storage.ServerInfo `json:"-"`
}
// ServerAllocator is the backend-neutral allocation seam. RegistryService implements it
// on the Redis/in-memory registry; a later Agones backend implements the same method.
type ServerAllocator interface {
    Allocate(ctx context.Context, req GameServerAllocation) (GameServerAllocationStatus, error)
}
func NewGameServerAllocation(gameID, mapID string) GameServerAllocation // one selector {LabelGame: GameOrDefault(gameID), LabelMap: mapID}, state Ready
var ErrInvalidAllocation = errors.New("invalid game server allocation request")
```

`(*RegistryService).Allocate`: selectors tried in order (Agones semantics: first selector that
yields a server wins). Each selector must carry both `LabelGame` and `LabelMap`, no other label,
state "", Ready or Allocated; otherwise `ErrInvalidAllocation`. Per selector it runs the same path
as `FindServerGame` (scope check, registry lookup with scope filter, ADR-2 selection, allocator
fallback, watcher tracking). Success: `State=Allocated`, `GameServerName=ServerID`,
`Address`/`Ports` split from `ServerInfo.Addr` (`net.SplitHostPort`), `Server` = entry. When every
selector ends in `ErrNoServerAvailable` return `State=UnAllocated` plus that error;
`ErrServerStarting` maps to `State=Contention` plus the error. Other errors return unchanged.
`FindServerGame` / `FindServer` / `AllocateDungeon` keep their signatures and gain the scope check.

## Gateway wiring

- `cmd/gateway`: parse `GATEWAY_TENANT_SCOPE` / `--tenant-scope`, fatal on invalid scope or a
  `GAMES` entry outside a configured scope, log `tenant scope` at start, pass `registry.WithScope`.
- `server`: `clientSafeAssignError` maps `registry.ErrOutOfScope` to the existing
  `msgNoServerAvailable` (terminal, no retry, no new client string).

## As implemented (registry-scope, commit 0f942750)

- The scope never filters candidates. An out-of-scope game is refused with `ErrOutOfScope`
  before any registry read or allocation. Once the game is in scope, a foreign-game or unlabeled
  entry returned by a `(game, map)` index is refused loudly with `ErrFleetMapMismatch` (the
  existing "store index is inconsistent" path), scoped or not, and never triggers an allocation.
- An allocated (map or dungeon) server that the scope does not admit is refused like the
  existing game mismatch.
