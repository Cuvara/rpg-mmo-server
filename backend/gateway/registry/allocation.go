package registry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

const (
	LabelGame                  = "rpg-mmo/game"
	LabelMap                   = "rpg-mmo/map"
	GameServerStateReady       = "Ready"
	GameServerStateAllocated   = "Allocated"
	AllocationStateAllocated   = "Allocated"
	AllocationStateUnAllocated = "UnAllocated"
	AllocationStateContention  = "Contention"
)

// GameServerSelector mirrors an Agones selector, using game and map labels.
type GameServerSelector struct {
	MatchLabels     map[string]string `json:"matchLabels,omitempty"`
	GameServerState string            `json:"gameServerState,omitempty"`
}

// GameServerAllocation tries selectors in order. Scheduling is informational
// for the registry backend; its ADR-2 selection rule is always retained.
type GameServerAllocation struct {
	Selectors  []GameServerSelector `json:"selectors"`
	Scheduling string               `json:"scheduling,omitempty"`
}
type GameServerStatusPort struct {
	Name string `json:"name"`
	Port int32  `json:"port"`
}
type GameServerAllocationStatus struct {
	State          string                 `json:"state"`
	GameServerName string                 `json:"gameServerName"`
	Address        string                 `json:"address"`
	Ports          []GameServerStatusPort `json:"ports"`
	// Server supplies registry-only identity, capacity and transport metadata.
	Server storage.ServerInfo `json:"-"`
}

// ServerAllocator is the backend-neutral GameServerAllocation seam.
type ServerAllocator interface {
	Allocate(context.Context, GameServerAllocation) (GameServerAllocationStatus, error)
}

var ErrInvalidAllocation = errors.New("invalid game server allocation request")

var _ ServerAllocator = (*RegistryService)(nil)

// NewGameServerAllocation selects a Ready server for one game and map.
func NewGameServerAllocation(gameID, mapID string) GameServerAllocation {
	return GameServerAllocation{Selectors: []GameServerSelector{{MatchLabels: map[string]string{LabelGame: constants.GameOrDefault(gameID), LabelMap: mapID}, GameServerState: GameServerStateReady}}}
}

// Allocate uses the registry's lookup, scope, allocation and watcher path for
// each selector, returning the first successful assignment.
func (s *RegistryService) Allocate(ctx context.Context, req GameServerAllocation) (GameServerAllocationStatus, error) {
	if len(req.Selectors) == 0 {
		return GameServerAllocationStatus{}, ErrInvalidAllocation
	}
	for _, sel := range req.Selectors {
		if len(sel.MatchLabels) != 2 || sel.GameServerState != "" && sel.GameServerState != GameServerStateReady && sel.GameServerState != GameServerStateAllocated {
			return GameServerAllocationStatus{}, ErrInvalidAllocation
		}
		game, gok := sel.MatchLabels[LabelGame]
		mapID, mok := sel.MatchLabels[LabelMap]
		if !gok || !mok || game == "" || mapID == "" {
			return GameServerAllocationStatus{}, ErrInvalidAllocation
		}
	}
	var last error
	for _, sel := range req.Selectors {
		game, mapID := sel.MatchLabels[LabelGame], sel.MatchLabels[LabelMap]
		info, err := s.FindServerGame(ctx, game, mapID)
		if err == nil {
			return registryAllocationStatus(info)
		}
		last = err
		if errors.Is(err, ErrServerStarting) {
			return GameServerAllocationStatus{State: AllocationStateContention}, err
		}
		if !errors.Is(err, ErrNoServerAvailable) {
			return GameServerAllocationStatus{}, err
		}
	}
	return GameServerAllocationStatus{State: AllocationStateUnAllocated}, last
}

func registryAllocationStatus(info storage.ServerInfo) (GameServerAllocationStatus, error) {
	host, port, err := net.SplitHostPort(info.Addr)
	if err != nil {
		return GameServerAllocationStatus{}, fmt.Errorf("allocation server %q address: %w", info.ServerID, err)
	}
	p, err := strconv.ParseInt(port, 10, 32)
	if err != nil || p < 1 || p > 65535 {
		return GameServerAllocationStatus{}, fmt.Errorf("allocation server %q has invalid port %q", info.ServerID, port)
	}
	return GameServerAllocationStatus{
		State: AllocationStateAllocated, GameServerName: info.ServerID, Address: host,
		Ports: []GameServerStatusPort{{Name: "game", Port: int32(p)}}, Server: info,
	}, nil
}
