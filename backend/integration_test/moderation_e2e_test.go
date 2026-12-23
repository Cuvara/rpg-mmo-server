//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"

	gwmoderation "github.com/duycuong/rpg-mmo/gateway/moderation"
	gwregistry "github.com/duycuong/rpg-mmo/gateway/registry"
	gwserver "github.com/duycuong/rpg-mmo/gateway/server"
	gwsession "github.com/duycuong/rpg-mmo/gateway/session"
)

const (
	modHTTPKey      = "e2e-moderation-http-key"
	modGatewayID    = "gw-mod-e2e"
	modPollInterval = 200 * time.Millisecond
)

// TestModeration_BannedUserRefusedAtAuth proves the MsgAuth leg of ADR-37
// decision 3 through the production wiring (moderation.Client as the gateway's
// ModerationChecker): a user that Nakama's moderation_check reports as banned is
// refused with the "banned" AuthResponse error and the socket is closed, while a
// user that is not banned logs in normally on the same gateway. The Nakama side
// is a stub HTTP server speaking the exact RPC envelope the client sends.
//
// No game server is needed: the refusal happens before any session exists.
func TestModeration_BannedUserRefusedAtAuth(t *testing.T) {
	nakama := newStubNakamaModeration(t)

	gw := startModerationGateway(t, nakama, "127.0.0.1:1", nil)

	const banned = "e2e-mod-banned"
	const clean = "e2e-mod-clean"
	nakama.setBanned(banned, true)

	// --- Banned user: refused, socket closed, no session left behind. ---
	c, resp := authRaw(t, gw.addr, banned)
	defer c.Close()
	if resp.OK {
		t.Fatal("banned user was admitted at MsgAuth")
	}
	if resp.Error != gwserver.AuthErrorBanned {
		t.Errorf("refusal error = %q, want %q", resp.Error, gwserver.AuthErrorBanned)
	}
	if _, err := c.Receive(); err == nil || isTimeout(err) {
		t.Errorf("gateway kept the socket of a banned user open (next receive err = %v)", err)
	}
	if _, err := gw.sessionStore.Get(context.Background(), constants.SessionKey(constants.DefaultGameID, banned)); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("banned user left a session record behind (err = %v)", err)
	}

	// --- Control: a user that is not banned is admitted. ---
	c2, resp2 := authRaw(t, gw.addr, clean)
	defer c2.Close()
	if !resp2.OK {
		t.Fatalf("clean user refused: %q", resp2.Error)
	}

	// --- The checks reached the stub as moderation_check RPCs for the default game. ---
	checks := nakama.checkRequests()
	seen := map[string]bool{}
	for _, req := range checks {
		if req.GameID != constants.DefaultGameID {
			t.Errorf("moderation_check game_id = %q, want %q", req.GameID, constants.DefaultGameID)
		}
		seen[req.UserID] = true
	}
	if !seen[banned] || !seen[clean] {
		t.Errorf("moderation_check requests = %+v, want both %q and %q", checks, banned, clean)
	}
}

// TestModeration_BanKicksLiveGatewaySocketAndGameServerSession is the live-ban
// leg: a user who is in the world (gateway socket open, KCP session on the real
// C# game server) is banned by a new event in the moderation feed. The gateway
// poller reads the event from the stub moderation_events RPC and hands it to
// Gateway.EvictModerated, which
//
//	closes the gateway socket with MsgKick + MsgDisconnect (reason account_banned)
//	publishes session_superseded on events:kick (real Redis stream via miniredis)
//	C# RedisKickConsumer evicts the KCP session: MsgKick + MsgDisconnect, then silence
//
// and a new login of the banned user is then refused at MsgAuth.
//
// The reason on the game-server hop is the one the game server emits for every
// session_superseded event, "duplicate_login": the event carries no reason field
// and the game server does not know about moderation (KickEvents.ReasonDuplicateLogin).
// The test pins that, so a change to either side is noticed.
func TestModeration_BanKicksLiveGatewaySocketAndGameServerSession(t *testing.T) {
	mr := miniredis.RunT(t)
	statusPort := freeTCPPort(t)

	gsAddr, gsCleanup := startDotnetGameServerWith(t,
		[]string{"--metrics-addr", fmt.Sprintf("127.0.0.1:%d", statusPort)},
		[]string{"REDIS_ADDR=" + mr.Addr()})
	defer gsCleanup()

	kickStream := redisstore.NewEventStream(mr.Addr(), "", modGatewayID, modGatewayID+"-1")
	defer kickStream.Close()

	nakama := newStubNakamaModeration(t)
	gw := startModerationGateway(t, nakama, gsAddr, kickStream)

	const userID = "e2e-mod-live"
	enc := messages.EncodingProto

	// --- The user logs in (not banned yet) and joins the game server. ---
	gwConn := dialAndAuth(t, gw.addr, userID, enc)
	defer gwConn.Close()
	enter := enterWorldE2E(t, gwConn, enc)
	gsConn, err := NewGameClientFor(enter)
	if err != nil {
		t.Fatalf("connect to game server: %v", err)
	}
	defer gsConn.Close()
	joinGameServer(t, gsConn, enter.JoinToken, enc, "user")
	waitForSnapshot(t, gsConn, "user")
	t.Log("user is in the world")

	// The poller starts at the newest event, so it must have taken its starting
	// cursor on both streams before the ban event exists; otherwise the event
	// would predate the start and be skipped by design.
	nakama.waitStarted(t, gwmoderation.ScopeGame)
	nakama.waitStarted(t, gwmoderation.ScopeAccount)

	// --- Nakama bans the user: the account is flagged and the event is written. ---
	nakama.setBanned(userID, true)
	event := nakama.appendEvent(gwmoderation.ScopeGame, gwmoderation.KindBan, userID)
	t.Logf("ban event %s appended to the game feed", event.EventID)

	// --- Gateway socket: MsgKick then MsgDisconnect (account_banned), then EOF. ---
	kickEnv := readUntilType(t, gwConn, messages.MsgKick, "gateway socket waiting for MsgKick")
	var kick messages.KickMessage
	if err := kickEnv.UnmarshalPayload(&kick); err != nil {
		t.Fatalf("unmarshal gateway kick: %v", err)
	}
	if kick.Reason != gwserver.KickReasonAccountBanned {
		t.Errorf("gateway kick reason = %q, want %q", kick.Reason, gwserver.KickReasonAccountBanned)
	}
	discEnv := readUntilType(t, gwConn, messages.MsgDisconnect, "gateway socket waiting for MsgDisconnect")
	var disc messages.DisconnectMessage
	if err := discEnv.UnmarshalPayload(&disc); err != nil {
		t.Fatalf("unmarshal gateway disconnect: %v", err)
	}
	if disc.Reason != kick.Reason {
		t.Errorf("gateway reason mismatch: kick %q, disconnect %q", kick.Reason, disc.Reason)
	}
	if _, err := gwConn.Receive(); err == nil || isTimeout(err) {
		t.Errorf("gateway socket still open after the ban kick (next receive err = %v)", err)
	}

	// --- Game server session: kicked through events:kick, then no more frames. ---
	gsKickEnv := readUntilType(t, gsConn, messages.MsgKick, "game session waiting for MsgKick")
	var gsKick messages.KickMessage
	if err := gsKickEnv.UnmarshalPayload(&gsKick); err != nil {
		t.Fatalf("unmarshal game-server kick: %v", err)
	}
	if gsKick.Reason != "duplicate_login" {
		t.Errorf("game-server kick reason = %q, want duplicate_login (the game server's fixed reason for session_superseded)", gsKick.Reason)
	}
	gsDiscEnv := readUntilType(t, gsConn, messages.MsgDisconnect, "game session waiting for MsgDisconnect")
	var gsDisc messages.DisconnectMessage
	if err := gsDiscEnv.UnmarshalPayload(&gsDisc); err != nil {
		t.Fatalf("unmarshal game-server disconnect: %v", err)
	}
	if gsDisc.Reason != gsKick.Reason {
		t.Errorf("game-server reason mismatch: kick %q, disconnect %q", gsKick.Reason, gsDisc.Reason)
	}
	waitForClose(t, gsConn, "banned user's game connection")

	status := waitForKickCounter(t, statusPort, 1)
	if status.KickConsumer != "redis" {
		t.Errorf("kick_consumer = %q, want redis", status.KickConsumer)
	}

	// --- The banned user cannot log back in: the MsgAuth check refuses. ---
	c, resp := authRaw(t, gw.addr, userID)
	defer c.Close()
	if resp.OK || resp.Error != gwserver.AuthErrorBanned {
		t.Errorf("re-login of banned user: ok=%v error=%q, want refusal %q", resp.OK, resp.Error, gwserver.AuthErrorBanned)
	}
	t.Logf("PASS: ban evicted the gateway socket (%s) and the game-server session (%d kick counted)",
		kick.Reason, status.PlayersKicked)
}

// --- gateway wiring ----------------------------------------------------------

type moderationGateway struct {
	addr         string
	sessionStore storage.SessionStore
}

// startModerationGateway starts an in-process gateway wired the way
// cmd/gateway/main.go wires moderation: a moderation.Client as the
// ModerationChecker (server.WithModeration) and a moderation.Poller with the
// Gateway as its Sink, cursors in the gateway's session store. kickStream may
// be nil when the test never reaches a game server. The poller and the gateway
// stop with the test.
func startModerationGateway(t *testing.T, nakama *stubNakamaModeration, gsAddr string, kickStream storage.EventStream) *moderationGateway {
	t.Helper()

	sessionStore := storage.NewMemorySessionStore()
	reg := storage.NewMemoryServerRegistry()
	if err := reg.Register(context.Background(), storage.ServerInfo{
		ServerID:  dotnetServerID,
		MapID:     dotnetMapID,
		Addr:      gsAddr,
		Transport: "kcp",
		Capacity:  100,
	}); err != nil {
		t.Fatalf("register dotnet gameserver: %v", err)
	}

	client, err := gwmoderation.NewClient(nakama.URL(), modHTTPKey, "", 2*time.Second)
	if err != nil {
		t.Fatalf("moderation client: %v", err)
	}

	opts := []gwserver.Option{
		gwserver.WithJoinTokenSecret(dotnetJoinTokenSecret),
		gwserver.WithModeration(client, gwserver.ModerationPolicy{Timeout: 2 * time.Second}),
	}
	if kickStream != nil {
		opts = append(opts, gwserver.WithKickStream(kickStream))
	}
	gw := gwserver.New(
		gwsession.NewSessionManager(sessionStore, modGatewayID),
		gwregistry.NewRegistryService(reg),
		dotnetJWTSecret, logger.New("debug"), opts...)

	go gw.Run(":0")
	var addr string
	for i := 0; i < 50; i++ {
		if addr = gw.Addr(); addr != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if addr == "" {
		t.Fatal("gateway did not start")
	}
	t.Logf("gateway listening on %s", addr)

	poller := gwmoderation.NewPoller(gwmoderation.PollerConfig{
		Source:   client,
		Interval: modPollInterval,
		Cursors:  gwmoderation.NewSessionStoreCursors(sessionStore, modGatewayID, gwmoderation.DefaultCursorTTL),
		Sink:     gw,
		Logger:   logger.New("debug"),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := poller.Run(ctx); err != nil {
			t.Errorf("moderation poller: %v", err)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		gw.Shutdown()
	})

	return &moderationGateway{addr: addr, sessionStore: sessionStore}
}

// authRaw sends MsgAuth and returns the response without asserting it, so a
// refusal can be inspected. The caller closes the client.
func authRaw(t *testing.T, gwAddr, userID string) (*MockClient, messages.AuthResponse) {
	t.Helper()
	c, err := NewGatewayClient(gwAddr)
	if err != nil {
		t.Fatalf("connect to gateway: %v", err)
	}
	token, err := jwt.Sign(userID, dotnetJWTSecret, 5*time.Minute)
	if err != nil {
		c.Close()
		t.Fatalf("jwt.Sign: %v", err)
	}
	env, _ := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgAuth, messages.AuthRequest{Token: token})
	if err := c.Send(env); err != nil {
		c.Close()
		t.Fatalf("send auth: %v", err)
	}
	respEnv, err := c.Receive()
	if err != nil {
		c.Close()
		t.Fatalf("auth response: %v", err)
	}
	var resp messages.AuthResponse
	if err := respEnv.UnmarshalPayload(&resp); err != nil {
		c.Close()
		t.Fatalf("unmarshal auth response: %v", err)
	}
	return c, resp
}

// --- stub Nakama -------------------------------------------------------------

// moderationCheckRequest is the moderation_check payload the gateway client sends.
type moderationCheckRequest struct {
	UserID string `json:"user_id"`
	GameID string `json:"game_id"`
}

// moderationEventsRequest is the moderation_events payload the gateway client sends.
type moderationEventsRequest struct {
	Scope  string `json:"scope"`
	GameID string `json:"game_id"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}

// stubNakamaModeration is an httptest server that answers the two moderation
// RPCs exactly as backend/gateway/moderation/client.go calls them:
//
//	POST /v2/rpc/<id>?http_key=<key>
//	body  = a JSON string holding the request JSON (double encoded)
//	reply = {"payload":"<response JSON>"}
//
// moderation_check reports banned for users set with setBanned. moderation_events
// serves the feed with Nakama's cursor semantics: an empty cursor returns no events
// and the newest event id of the stream, a cursor returns the events after it in
// ascending order with the last returned id (or the request cursor) as the next one.
type stubNakamaModeration struct {
	srv *httptest.Server

	mu      sync.Mutex
	banned  map[string]bool
	checks  []moderationCheckRequest
	feed    map[string][]gwmoderation.Event // by scope
	started map[string]bool                 // scope -> a poll with a non-empty cursor arrived
	lastSeq int64
}

func newStubNakamaModeration(t *testing.T) *stubNakamaModeration {
	t.Helper()
	s := &stubNakamaModeration{
		banned:  make(map[string]bool),
		feed:    make(map[string][]gwmoderation.Event),
		started: make(map[string]bool),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/rpc/"+gwmoderation.RPCCheck, s.handleCheck)
	mux.HandleFunc("/v2/rpc/"+gwmoderation.RPCEvents, s.handleEvents)
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *stubNakamaModeration) URL() string { return s.srv.URL }

func (s *stubNakamaModeration) setBanned(userID string, banned bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.banned[userID] = banned
}

func (s *stubNakamaModeration) checkRequests() []moderationCheckRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]moderationCheckRequest(nil), s.checks...)
}

// appendEvent writes one event at the end of scope's feed. Seq is the action
// time in Unix nanoseconds, strictly increasing, and the event id is
// "<seq, 20 digits>-<counter, 8 hex>" like Nakama's, so ids sort as strings.
func (s *stubNakamaModeration) appendEvent(scope, kind, userID string) gwmoderation.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	seq := time.Now().UnixNano()
	if seq <= s.lastSeq {
		seq = s.lastSeq + 1
	}
	s.lastSeq = seq
	event := gwmoderation.Event{
		Seq:       seq,
		EventID:   fmt.Sprintf("%020d-%08x", seq, len(s.feed[scope])+1),
		Kind:      kind,
		UserID:    userID,
		Scope:     scope,
		CreatedAt: time.Unix(0, seq).Unix(),
	}
	s.feed[scope] = append(s.feed[scope], event)
	return event
}

// waitStarted blocks until the gateway poller has taken its starting cursor on
// the scope's stream and polled with it at least once.
func (s *stubNakamaModeration) waitStarted(t *testing.T, scope string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		ok := s.started[scope]
		s.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("gateway poller never polled the %s stream with a cursor", scope)
}

// decodeRPC checks the http key and unwraps the double-encoded request.
func (s *stubNakamaModeration) decodeRPC(w http.ResponseWriter, r *http.Request, into any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, `{"code":12,"message":"method not allowed"}`, http.StatusMethodNotAllowed)
		return false
	}
	if r.URL.Query().Get("http_key") != modHTTPKey {
		http.Error(w, `{"code":16,"message":"invalid http key"}`, http.StatusUnauthorized)
		return false
	}
	var wrapped string
	if err := json.NewDecoder(r.Body).Decode(&wrapped); err != nil {
		http.Error(w, `{"code":3,"message":"body is not a JSON string"}`, http.StatusBadRequest)
		return false
	}
	if err := json.Unmarshal([]byte(wrapped), into); err != nil {
		http.Error(w, `{"code":3,"message":"payload is not the request JSON"}`, http.StatusBadRequest)
		return false
	}
	return true
}

func writeRPCPayload(w http.ResponseWriter, payload any) {
	inner, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"code":13,"message":"encode"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"payload": string(inner)})
}

func (s *stubNakamaModeration) handleCheck(w http.ResponseWriter, r *http.Request) {
	var req moderationCheckRequest
	if !s.decodeRPC(w, r, &req) {
		return
	}
	s.mu.Lock()
	s.checks = append(s.checks, req)
	banned := s.banned[req.UserID]
	s.mu.Unlock()
	writeRPCPayload(w, gwmoderation.Status{Banned: banned, GameBanned: banned})
}

func (s *stubNakamaModeration) handleEvents(w http.ResponseWriter, r *http.Request) {
	var req moderationEventsRequest
	if !s.decodeRPC(w, r, &req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	feed := s.feed[req.Scope]
	page := gwmoderation.EventsPage{Events: []gwmoderation.Event{}, Cursor: req.Cursor}
	if req.Cursor == "" {
		// Start request: newest event id, no events ("" for an empty feed).
		if len(feed) > 0 {
			page.Cursor = feed[len(feed)-1].EventID
		}
	} else {
		s.started[req.Scope] = true
		limit := req.Limit
		if limit <= 0 {
			limit = gwmoderation.DefaultEventsLimit
		}
		for _, e := range feed {
			if e.EventID > req.Cursor && len(page.Events) < limit {
				page.Events = append(page.Events, e)
			}
		}
		if n := len(page.Events); n > 0 {
			page.Cursor = page.Events[n-1].EventID
		}
	}
	writeRPCPayload(w, page)
}
