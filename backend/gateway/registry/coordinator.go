package registry

import (
	"context"
	"fmt"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// The lease outlives the bounded allocation and registration work, including a
// short registry recheck and release. It is not renewed indefinitely on a crash.
const allocationLeaseMargin = 5 * time.Second

func (s *RegistryService) allocateCoordinated(ctx context.Context, gameID, mapID string) (info storage.ServerInfo, err error) {
	if !s.scope.Allows(gameID) {
		return storage.ServerInfo{}, fmt.Errorf("%w: %q", ErrOutOfScope, gameID)
	}
	wait := s.allocWaitTimeout
	if wait <= 0 {
		wait = DefaultAllocationWaitTimeout
	}
	allocationTimeout := DefaultTimeout
	if a, ok := s.allocator.(*AgonesAllocator); ok && a.timeout > 0 {
		allocationTimeout = a.timeout
	}
	workTimeout := allocationTimeout + wait
	leaseTTL := workTimeout + allocationLeaseMargin
	lease, acquired, lockErr := s.coordinator.AcquireLock(ctx, "map:"+gameID+":"+mapID, leaseTTL)
	if lockErr != nil {
		return storage.ServerInfo{}, fmt.Errorf("%w: acquire map allocation lease: %w", ErrServerStarting, lockErr)
	}
	if !acquired {
		s.metrics.AllocationLockContention(gameID, metrics.AllocationKindMap)
		s.metrics.AllocationRetry(gameID, metrics.AllocationRetryLockWait)
		return s.awaitMapRegistration(ctx, gameID, mapID, wait)
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), allocationLeaseMargin)
		defer cancel()
		released, releaseErr := s.coordinator.ReleaseLock(releaseCtx, lease)
		if !released || releaseErr != nil {
			if releaseErr == nil {
				s.metrics.AllocationLeaseLost(gameID, metrics.AllocationKindMap)
				info, err = storage.ServerInfo{}, fmt.Errorf("%w: map allocation lease lost", ErrServerStarting)
			}
			if s.log != nil {
				s.log.Warn("map allocation lease release failed", "game_id", gameID, "map_id", mapID, "released", released, "error", releaseErr)
			}
		}
	}()

	workCtx, cancel := context.WithTimeout(ctx, workTimeout)
	defer cancel()
	// A previous holder may have published between our first lookup and this
	// acquisition. Never allocate from a stale empty-registry observation.
	servers, lookupErr := s.reg.FindByGameAndMapID(workCtx, gameID, mapID)
	if lookupErr != nil {
		return storage.ServerInfo{}, fmt.Errorf("%w: recheck map under allocation lease: %w", ErrServerStarting, lookupErr)
	}
	if len(servers) > 0 {
		return s.selectRegisteredServer(servers, gameID, mapID)
	}
	return s.allocateAndWait(workCtx, gameID, mapID)
}

func (s *RegistryService) awaitMapRegistration(ctx context.Context, gameID, mapID string, timeout time.Duration) (storage.ServerInfo, error) {
	if !s.scope.Allows(gameID) {
		return storage.ServerInfo{}, fmt.Errorf("%w: %q", ErrOutOfScope, gameID)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	interval := s.allocPollInterval
	if interval <= 0 {
		interval = DefaultAllocationPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		servers, err := s.reg.FindByGameAndMapID(ctx, gameID, mapID)
		if err == nil && len(servers) > 0 {
			return s.selectRegisteredServer(servers, gameID, mapID)
		}
		select {
		case <-ctx.Done():
			return storage.ServerInfo{}, fmt.Errorf("%w: waiting for another gateway to register map %s: %w", ErrServerStarting, mapID, ctx.Err())
		case <-ticker.C:
		}
	}
}
