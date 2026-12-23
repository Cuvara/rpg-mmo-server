//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/server"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/gateway/transfer"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

func TestMatchmaking_MembersShareDungeonAndRefusals(t *testing.T) {
	gsAddr, stopGS := startDotnetGameServerWith(t, []string{"--mode", "dungeon"}, nil)
	defer stopGS()

	matchID := "e2e-match-37"
	party := newMatchmakingNakama(t, matchmakingMatch{
		matchID: matchID, content: dotnetMapID,
		members: []string{"solo-ticket", "party-leader", "party-mate"},
		expires: time.Now().Add(5 * time.Minute),
	})
	alloc := &matchmakingAllocator{info: storage.ServerInfo{ServerID: dotnetServerID, GameID: "cuvara", MapID: dotnetMapID, Addr: gsAddr, Transport: "kcp", Capacity: 16}}
	gateway := startMatchmakingGateway(t, party.asParty(), alloc)

	clients := []*MockClient{
		dialAndAuth(t, gateway, "solo-ticket", messages.EncodingProto),
		dialAndAuth(t, gateway, "party-leader", messages.EncodingProto),
	}
	responses := make([]messages.EnterWorldResponse, len(clients))
	var wg sync.WaitGroup
	for i, c := range clients {
		wg.Add(1)
		go func(i int, c *MockClient, user string) {
			defer wg.Done()
			env, err := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: dotnetMapID, PartyID: "m:" + matchID})
			if err != nil {
				t.Errorf("%s envelope: %v", user, err)
				return
			}
			if err := c.Send(env); err != nil {
				t.Errorf("%s enter: %v", user, err)
				return
			}
			got, err := c.Receive()
			if err != nil {
				t.Errorf("%s response: %v", user, err)
				return
			}
			if err := got.UnmarshalPayload(&responses[i]); err != nil {
				t.Errorf("%s decode: %v", user, err)
			}
		}(i, c, []string{"solo-ticket", "party-leader"}[i])
	}
	wg.Wait()
	for i, response := range responses {
		if response.Error != "" || response.ServerAddr != gsAddr || response.Transport != "kcp" || response.JoinToken == "" {
			t.Fatalf("member %d enter = %+v", i, response)
		}
	}
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("allocator calls = %d, want 1", got)
	}
	for i := range clients {
		gs, err := NewGameClientFor(responses[i])
		if err != nil {
			t.Fatal(err)
		}
		joinGameServer(t, gs, responses[i].JoinToken, messages.EncodingProto, fmt.Sprintf("member-%d", i))
		waitForSnapshot(t, gs, fmt.Sprintf("member-%d", i))
		_ = gs.Close()
	}

	outsider := dialAndAuth(t, gateway, "outsider", messages.EncodingProto)
	assertMatchmakingRefusal(t, outsider, matchID, dotnetMapID, "not a member of that party")
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("outsider allocated a server: calls=%d", got)
	}

	party.setExpired(true)
	expired := dialAndAuth(t, gateway, "expired-user", messages.EncodingProto)
	assertMatchmakingRefusal(t, expired, matchID, dotnetMapID, "party does not exist")
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("expired match allocated a server: calls=%d", got)
	}
}

func assertMatchmakingRefusal(t *testing.T, c *MockClient, matchID, mapID, want string) {
	t.Helper()
	env, _ := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: mapID, PartyID: "m:" + matchID})
	if err := c.Send(env); err != nil {
		t.Fatal(err)
	}
	got, err := c.Receive()
	if err != nil {
		t.Fatal(err)
	}
	var response messages.EnterWorldResponse
	if err := got.UnmarshalPayload(&response); err != nil {
		t.Fatal(err)
	}
	if response.Error != want || response.ServerAddr != "" || response.JoinToken != "" {
		t.Fatalf("refusal = %+v, want %q", response, want)
	}
}

type matchmakingAllocator struct {
	calls atomic.Int32
	info  storage.ServerInfo
	reg   storage.ServerRegistry
}

func (a *matchmakingAllocator) Allocate(ctx context.Context, req registry.AllocationRequest) (storage.ServerInfo, error) {
	if req.Kind != registry.KindDungeon || req.Game != a.info.GameID || req.MapID != a.info.MapID {
		return storage.ServerInfo{}, fmt.Errorf("unexpected allocation request: %+v", req)
	}
	a.calls.Add(1)
	if err := a.reg.Register(ctx, a.info); err != nil {
		return storage.ServerInfo{}, err
	}
	return a.info, nil
}

func (a *matchmakingAllocator) AllocateServer(context.Context, string, string) (storage.ServerInfo, error) {
	a.calls.Add(1)
	return a.info, nil
}

func startMatchmakingGateway(t *testing.T, party transfer.PartyMembership, alloc *matchmakingAllocator) string {
	t.Helper()
	reg := storage.NewMemoryServerRegistry()
	alloc.reg = reg
	rs := registry.NewRegistryServiceWithAllocator(reg, alloc, registry.WithAllocationWait(2*time.Second, 5*time.Millisecond))
	g := server.New(session.NewSessionManager(storage.NewMemorySessionStore(), "matchmaking-gw"), rs, dotnetJWTSecret, logger.New("error"), server.WithDungeons(storage.NewMemoryDungeonIndex(), party), server.WithJoinTokenSecret(dotnetJoinTokenSecret), server.WithConnRateLimit(0, 0), server.WithMsgRateLimit(0, 0))
	done := make(chan error, 1)
	go func() { done <- g.Run("127.0.0.1:0") }()
	t.Cleanup(func() {
		g.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("gateway: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("gateway did not stop")
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for g.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if g.Addr() == "" {
		t.Fatal("gateway did not start")
	}
	return g.Addr()
}

type matchmakingMatch struct {
	matchID, content string
	members          []string
	expires          time.Time
}
type matchmakingNakama struct {
	srv     *httptest.Server
	mu      sync.Mutex
	match   matchmakingMatch
	expired bool
}

func newMatchmakingNakama(t *testing.T, match matchmakingMatch) *matchmakingNakama {
	n := &matchmakingNakama{match: match}
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/rpc/match_get", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Query().Get("http_key") != "matchmaking-http-key" {
			http.Error(w, `{"code":16}`, http.StatusUnauthorized)
			return
		}
		var wrapped string
		if err := json.NewDecoder(r.Body).Decode(&wrapped); err != nil {
			t.Errorf("match_get body: %v", err)
			return
		}
		var req struct {
			GameID  string `json:"game_id"`
			MatchID string `json:"match_id"`
		}
		if err := json.Unmarshal([]byte(wrapped), &req); err != nil {
			t.Errorf("match_get payload: %v", err)
			return
		}
		n.mu.Lock()
		m, expired := n.match, n.expired
		n.mu.Unlock()
		if req.MatchID != m.matchID || req.GameID != "cuvara" || expired {
			http.Error(w, `{"code":9}`, http.StatusFailedDependency)
			return
		}
		inner, _ := json.Marshal(map[string]any{"match_id": m.matchID, "game_id": "cuvara", "content": m.content, "members": m.members, "created_at": time.Now().Unix(), "expires_at": m.expires.Unix()})
		_ = json.NewEncoder(w).Encode(map[string]string{"payload": string(inner)})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected Nakama path %s", r.URL.Path)
		http.Error(w, `{"code":12}`, http.StatusNotFound)
	})
	n.srv = httptest.NewServer(mux)
	t.Cleanup(n.srv.Close)
	return n
}
func (n *matchmakingNakama) URL() string       { return n.srv.URL }
func (n *matchmakingNakama) setExpired(v bool) { n.mu.Lock(); n.expired = v; n.mu.Unlock() }

// Ensure the test uses production NakamaParty, while keeping mutable match state in the stub.
func (n *matchmakingNakama) asParty() transfer.PartyMembership {
	return transfer.NewNakamaParty(n.URL(), "matchmaking-http-key", 2*time.Second)
}
