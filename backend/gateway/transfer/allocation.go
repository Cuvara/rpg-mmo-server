package transfer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

const (
	playerLeaseTTL = 5 * time.Second
	playerLockWait = 2 * time.Second
	playerLockPoll = 20 * time.Millisecond
)

// AssignOptions enables coordinated map assignment. Zero values preserve the
// legacy path; ReservationTTL defaults to constants.JoinTokenTTL.
type AssignOptions struct {
	Coordinator    storage.AllocationCoordinator
	ReservationTTL time.Duration
	Metrics        *metrics.Metrics
	Logger         *slog.Logger

	// Client is the build the client advertised in EnterWorldRequest. The zero
	// value is a legacy client: admitted unless the registry's policy requires
	// an SGL id.
	Client registry.ClientBuild
}

// AssignMapCharacterWithCoordinator enables reservations without instrumentation.
func AssignMapCharacterWithCoordinator(ctx context.Context, userID, characterID, gameID, mapID string, reg *registry.RegistryService, keys jwt.Keyring, coordinator storage.AllocationCoordinator, ttl time.Duration) (AssignResult, error) {
	return AssignMapCharacterWithOptions(ctx, userID, characterID, gameID, mapID, reg, keys, AssignOptions{Coordinator: coordinator, ReservationTTL: ttl})
}

// AssignMapCharacterWithOptions serializes each game's player assignments and
// atomically checks reported players plus pending joins before minting a token.
// Retries refresh the same reservation and mint a fresh single-use join token.
func AssignMapCharacterWithOptions(ctx context.Context, userID, characterID, gameID, mapID string, reg *registry.RegistryService, keys jwt.Keyring, opts AssignOptions) (result AssignResult, err error) {
	c := opts.Coordinator
	if c == nil {
		return assignMapServer(ctx, userID, characterID, gameID, mapID, reg, keys, storage.ServerInfo{}, opts.Client)
	}
	gameID = constants.GameOrDefault(gameID)
	ttl := opts.ReservationTTL
	if ttl == 0 {
		ttl = constants.JoinTokenTTL
	}
	if ttl <= 0 || ttl > constants.JoinTokenTTL {
		return AssignResult{}, fmt.Errorf("assign map: reservation TTL must be positive and no greater than %s", constants.JoinTokenTTL)
	}

	// Check the idempotency record before capacity selection: a retry must still
	// succeed when its already-reserved server now reports itself full.
	lookup := func(lookupCtx context.Context) (storage.SlotReservation, storage.ServerInfo, error) {
		r, lookupErr := c.LookupReservation(lookupCtx, gameID, userID)
		if lookupErr != nil {
			return r, storage.ServerInfo{}, lookupErr
		}
		srv, getErr := reg.GetServer(lookupCtx, r.ServerID)
		if errors.Is(getErr, storage.ErrNotFound) {
			return r, storage.ServerInfo{}, nil
		}
		if getErr != nil {
			return r, storage.ServerInfo{}, getErr
		}
		if constants.GameOrDefault(srv.GameID) != gameID || srv.MapID != mapID {
			return r, storage.ServerInfo{}, nil
		}
		return r, srv, nil
	}
	_, srv, lookupErr := lookup(ctx)
	if lookupErr != nil && !errors.Is(lookupErr, storage.ErrNotFound) {
		return AssignResult{}, fmt.Errorf("assign map: %w: lookup reservation: %w", registry.ErrServerStarting, lookupErr)
	}
	if srv.ServerID == "" {
		srv, err = reg.FindServerFor(ctx, gameID, mapID, opts.Client)
		if err != nil {
			return AssignResult{}, fmt.Errorf("assign map: %w", err)
		}
	}

	name := "player:" + gameID + ":" + userID
	lease, acquired, lockErr := c.AcquireLock(ctx, name, playerLeaseTTL)
	if lockErr != nil {
		return AssignResult{}, fmt.Errorf("assign map: %w: player lease: %w", registry.ErrServerStarting, lockErr)
	}
	if !acquired {
		opts.Metrics.AllocationLockContention(gameID, metrics.AllocationKindPlayer)
		opts.Metrics.AllocationRetry(gameID, metrics.AllocationRetryLockWait)
		waitCtx, cancel := context.WithTimeout(ctx, playerLockWait)
		defer cancel()
		ticker := time.NewTicker(playerLockPoll)
		defer ticker.Stop()
		for !acquired {
			// Observe the winner's reservation, but acquire the player lease
			// before refreshing/minting so a failed winner cannot remove a slot
			// whose token another replica has already handed out.
			if _, _, pollErr := lookup(waitCtx); pollErr != nil && !errors.Is(pollErr, storage.ErrNotFound) {
				return AssignResult{}, fmt.Errorf("assign map: %w: reservation wait: %w", registry.ErrServerStarting, pollErr)
			}
			lease, acquired, lockErr = c.AcquireLock(waitCtx, name, playerLeaseTTL)
			if lockErr != nil {
				return AssignResult{}, fmt.Errorf("assign map: %w: player lease wait: %w", registry.ErrServerStarting, lockErr)
			}
			if acquired {
				break
			}
			select {
			case <-waitCtx.Done():
				return AssignResult{}, fmt.Errorf("assign map: %w: player lease wait: %w", registry.ErrServerStarting, waitCtx.Err())
			case <-ticker.C:
			}
		}
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		released, releaseErr := c.ReleaseLock(releaseCtx, lease)
		if !released || releaseErr != nil {
			if releaseErr == nil {
				opts.Metrics.AllocationLeaseLost(gameID, metrics.AllocationKindPlayer)
				result, err = AssignResult{}, fmt.Errorf("assign map: %w: player lease lost", registry.ErrServerStarting)
			}
			if opts.Logger != nil {
				opts.Logger.Warn("player allocation lease release failed", "game_id", gameID, "released", released, "error", releaseErr)
			}
		}
	}()

	// Re-read while holding the player lease. Two replicas may have selected
	// different servers or maps before one of them won the lease.
	prior, reservedServer, lookupErr := lookup(ctx)
	if lookupErr != nil && !errors.Is(lookupErr, storage.ErrNotFound) {
		return AssignResult{}, fmt.Errorf("assign map: %w: recheck reservation: %w", registry.ErrServerStarting, lookupErr)
	}
	if reservedServer.ServerID != "" {
		srv = reservedServer
	} else {
		if prior.ServerID != "" {
			if err := c.ReleaseSlot(ctx, gameID, prior.ServerID, userID); err != nil {
				return AssignResult{}, fmt.Errorf("assign map: %w: release stale reservation: %w", registry.ErrServerStarting, err)
			}
		}
		// Refresh the selected server's count before the atomic capacity check.
		srv, err = reg.GetServer(ctx, srv.ServerID)
		if err != nil {
			return AssignResult{}, fmt.Errorf("assign map: %w: selected server: %w", registry.ErrServerStarting, err)
		}
	}
	if constants.GameOrDefault(srv.GameID) != gameID || srv.MapID != mapID {
		return AssignResult{}, fmt.Errorf("assign map: %w: reserved server changed game or map", registry.ErrFleetMapMismatch)
	}
	// The SGL compatibility check runs before ReserveSlot so a refused client
	// holds no slot. A reused reservation's server is judged the same way: the
	// fleet may have rolled to another build since the reservation was made.
	if _, err := checkClientBuild(reg, opts.Client, srv); err != nil {
		return AssignResult{}, fmt.Errorf("assign map: %w", err)
	}
	if err := checkGameplayTransport(srv); err != nil {
		return AssignResult{}, fmt.Errorf("assign map: %w", err)
	}
	r, reserveErr := c.ReserveSlot(ctx, lease, storage.SlotRequest{GameID: gameID, ServerID: srv.ServerID, UserID: userID, Capacity: srv.Capacity, PlayerCount: srv.PlayerCount, TTL: ttl})
	if reserveErr != nil {
		if errors.Is(reserveErr, storage.ErrSlotFull) {
			opts.Metrics.SlotReservationResult(gameID, metrics.SlotReservationFull)
			return AssignResult{}, fmt.Errorf("assign map: %w: no server available for map", registry.ErrNoServerAvailable)
		}
		opts.Metrics.SlotReservationResult(gameID, metrics.SlotReservationError)
		return AssignResult{}, fmt.Errorf("assign map: %w: reserve slot: %w", registry.ErrServerStarting, reserveErr)
	}
	if r.Existing {
		opts.Metrics.SlotReservationResult(gameID, metrics.SlotReservationExisting)
		opts.Metrics.AllocationRetry(gameID, metrics.AllocationRetryReservationReused)
	} else {
		opts.Metrics.SlotReservationResult(gameID, metrics.SlotReservationOK)
	}
	if r.ServerID != srv.ServerID {
		return AssignResult{}, fmt.Errorf("assign map: %w: reservation changed server", registry.ErrServerStarting)
	}
	result, err = assignMapServer(ctx, userID, characterID, gameID, mapID, reg, keys, srv, opts.Client)
	if err != nil && !r.Existing {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if cleanupErr := c.ReleaseSlot(cleanupCtx, gameID, r.ServerID, userID); cleanupErr != nil {
			return AssignResult{}, fmt.Errorf("%w: release failed reservation: %w", err, cleanupErr)
		}
	}
	return result, err
}
