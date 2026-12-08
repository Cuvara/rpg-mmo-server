package smoke

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/sealed"
	"github.com/duycuong/rpg-mmo/shared/transport"
)

// Runner executes the smoke flow step by step, carrying state between steps.
type Runner struct {
	cfg Config
	out io.Writer
	hc  *http.Client

	// enc is cfg.Encoding resolved once, at construction, so a typo is a startup
	// error rather than a silent fall-through to JSON on every frame. Against a
	// `require` server that fall-through would be refused at the join with
	// `encoding_cannot_seal` and look like a broken stack rather than a typo.
	enc messages.Encoding

	sessionToken string // Nakama session token (step b)
	deviceID     string // device id authenticated with (step b)
	userID       string // Nakama user id (step c)
	username     string // Nakama username (nakama_account)
	gatewayJWT   string // gateway realtime token (step c)
	serverAddr   string // game server addr from EnterWorldResponse (step e)
	serverTrans  string // game server transport from EnterWorldResponse (step e)
	joinToken    string // join token from EnterWorldResponse (step e)

	// Sealed sessions for the GAME-SERVER socket only, installed by the sealed
	// handshake when Config.Sealed is set. The gateway hop is never sealed with
	// these keys: they derive from a join token the gateway itself issues.
	sealedConn net.Conn
	sealedOut  *sealed.Session
	sealedIn   *sealed.Session

	// sealedBindingVerified is surfaced in the game-server step's detail line.
	sealedBindingVerified bool

	// serverPublicKey is the game server's Ed25519 identity key as the gateway
	// delivered it in EnterWorldResponse (ADR-25). Empty against a pre-ADR-25
	// gateway or game server, which is reported and NOT treated as a failure --
	// the smoke test must stay green against an older backend.
	serverPublicKey []byte

	// serverPublicKeyHopAuthenticated is whether the gateway hop that delivered
	// serverPublicKey was authenticated: true only over TLS pinned to the
	// certificate given by -gateway-tls-cert (ADR-23), false over plaintext.
	serverPublicKeyHopAuthenticated bool

	// sealedIdentityChecked records that the server's identity signature verified
	// under serverPublicKey.
	//
	// It is deliberately NOT named "verified". The smoke test reaches the gateway
	// over plaintext HTTP/TCP unless -gateway-tls-cert pins the gateway's TLS
	// certificate (ADR-23), so the key it checked against may be one an attacker
	// on its path could have chosen. Checking the signature therefore proves the
	// gameplay peer holds THAT key -- not that the key is the real server's. The
	// strong claim needs the pinned gateway TLS, and
	// sealedIdentityHopAuthenticated carries it.
	sealedIdentityChecked bool

	// sealedIdentityHopAuthenticated is whether the hop that delivered the key was
	// authenticated. True only when the gateway hop ran over pinned TLS
	// (-gateway-tls-cert), false over plaintext; it is reported rather than omitted
	// so that a green run says WHY the strong claim is absent.
	sealedIdentityHopAuthenticated bool

	// runStart is the wall clock at Run(); every persisted row this run asserts
	// on must be newer than it, which is what stops a stale row from passing.
	runStart     time.Time
	disconnectAt time.Time // when the gameplay socket was closed (reload hold math)
	persistedX   float32   // position read back out of player_states
	persistedY   float32

	results []StepResult
}

// NewRunner builds a Runner for cfg, writing progress to out.
func NewRunner(cfg Config, out io.Writer) (*Runner, error) {
	hc := &http.Client{Timeout: cfg.Timeout}

	// The meta hop (ADR-24). Set together or refused: a pin against a plaintext
	// URL protects nothing while reading as though it does, and an https URL with
	// no pin fails deep inside an x509 message several steps from the cause --
	// Nakama's certificate is self-signed BY DESIGN and is pinned, never trusted
	// through a CA.
	//
	// This exists because the suite failed with "context deadline exceeded"
	// against a perfectly healthy Nakama the first time the flag was on: a
	// plaintext GET to a TLS listener does not get refused, it hangs, and the
	// timeout names the wrong thing entirely.
	if cfg.NakamaTLSCert != "" && !strings.HasPrefix(cfg.NakamaURL, "https://") {
		return nil, fmt.Errorf(
			"nakama-tls-cert was given but nakama-url is not https (%s): a pin on a "+
				"plaintext hop protects nothing", cfg.NakamaURL)
	}
	if strings.HasPrefix(cfg.NakamaURL, "https://") {
		if cfg.NakamaTLSCert == "" {
			return nil, fmt.Errorf(
				"nakama-url is https (%s) but no nakama-tls-cert was given; Nakama's "+
					"meta-hop certificate is self-signed by design (ADR-24 decision 4) "+
					"and is PINNED, never trusted through a CA", cfg.NakamaURL)
		}
		tlsConfig, err := PinnedTLSConfig(cfg.NakamaTLSCert, cfg.NakamaURL)
		if err != nil {
			return nil, fmt.Errorf("nakama pin: %w", err)
		}
		hc.Transport = &http.Transport{TLSClientConfig: tlsConfig}
	}

	return &Runner{cfg: cfg, out: out, hc: hc, enc: encodingFor(cfg.Encoding)}, nil
}

// encodingFor maps the configured name onto a wire encoding.
//
// An unrecognised value is JSON, deliberately and loudly: Validate rejects it
// before a Runner is built, so reaching this default means the value bypassed
// validation, and JSON is the encoding that has always been sent. Choosing
// protobuf here instead would turn a configuration mistake into a silently
// different wire format.
func encodingFor(name string) messages.Encoding {
	if strings.EqualFold(strings.TrimSpace(name), "proto") {
		return messages.EncodingProto
	}
	return messages.EncodingJSON
}

// skip is returned by a step that could not run for want of configuration. The
// runner turns it into a SKIP line, or into a failure under --require-db.
type skip struct{ reason string }

func (s skip) Error() string { return s.reason }

// Run executes every step in order, stopping at the first failure, prints the
// summary and returns overall pass/fail.
func (r *Runner) Run() bool {
	r.runStart = time.Now()

	steps := []struct {
		name string
		fn   func() (string, error)
	}{
		{"nakama_health", r.stepNakamaHealth},
		{"device_auth", r.stepDeviceAuth},
		{"gateway_token_rpc", r.stepGatewayToken},
		{"gateway_auth", r.stepGatewayAuthEnter},  // MsgAuth + MsgEnterWorld share one conn
		{"gameserver_join", r.stepGameServerFlow}, // MsgJoinToken + inputs + snapshots + disconnect

		// --- persistence: the flow above proves the wire, not the databases ---
		//
		// The two Nakama checks go over the public HTTP API with the session
		// token already in hand, so they cost a few milliseconds and always run.
		// The three game-state checks need GAME_DB_URL and are skipped (loudly)
		// without it.
		{"nakama_account", r.guardDB(r.stepNakamaAccount, false)},
		{"nakama_profile", r.guardDB(r.stepNakamaProfile, false)},
		{"gamestate_migrations", r.guardDB(r.stepGameStateMigrations, true)},
		{"gamestate_player_row", r.guardDB(r.stepGameStatePlayerRow, true)},
		{"gamestate_reload", r.guardDB(r.stepGameStateReload, true)},
	}
	for _, s := range steps {
		start := time.Now()
		detail, err := s.fn()
		res := StepResult{Name: s.name, Latency: time.Since(start), Err: err, Detail: detail}
		var sk skip
		if errors.As(err, &sk) {
			// --require-db keeps the skip as a hard failure; otherwise report
			// SKIP and carry on with the remaining steps.
			if !r.cfg.RequireDB {
				res.Err, res.Skipped, res.Detail = nil, true, sk.reason
			}
		}
		r.results = append(r.results, res)
		if res.Err != nil {
			break
		}
	}
	return WriteSummary(r.out, r.results)
}

// guardDB wraps a persistence step with the reasons it may legitimately not
// run. needsDSN marks steps that talk to the game-state database directly.
func (r *Runner) guardDB(fn func() (string, error), needsDSN bool) func() (string, error) {
	return func() (string, error) {
		if r.cfg.SkipDB {
			return "", skip{"--skip-db / SMOKE_SKIP_DB set"}
		}
		if needsDSN && r.cfg.GameDBURL == "" {
			return "", skip{"GAME_DB_URL is unset — game-state persistence NOT verified " +
				"(set it, or pass --require-db to make this a failure)"}
		}
		return fn()
	}
}

// ---------------------------------------------------------------- step a

func (r *Runner) stepNakamaHealth() (string, error) {
	url := strings.TrimRight(r.cfg.NakamaURL, "/") + "/healthcheck"
	resp, err := r.hc.Get(url)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	return url, nil
}

// ---------------------------------------------------------------- step b

func (r *Runner) stepDeviceAuth() (string, error) {
	deviceID := r.cfg.DeviceID
	if deviceID == "" {
		suffix := make([]byte, 8)
		if _, err := rand.Read(suffix); err != nil {
			return "", fmt.Errorf("random device id: %w", err)
		}
		deviceID = "smoketest-" + hex.EncodeToString(suffix)
	}
	r.deviceID = deviceID

	body, _ := json.Marshal(map[string]string{"id": deviceID})
	url := strings.TrimRight(r.cfg.NakamaURL, "/") + "/v2/account/authenticate/device?create=true"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(r.cfg.ServerKey, "")
	req.Header.Set("Content-Type", "application/json")

	resp, err := r.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("POST %s: %w", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("device auth: status %d: %s", resp.StatusCode, truncate(raw, 200))
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("device auth: decode response: %w", err)
	}
	if out.Token == "" {
		return "", fmt.Errorf("device auth: empty session token")
	}
	r.sessionToken = out.Token
	return "device_id=" + deviceID, nil
}

// ---------------------------------------------------------------- step c

// gatewayTokenResponse mirrors nakama/auth.GatewayTokenResponse.
type gatewayTokenResponse struct {
	Token     string `json:"token"`
	UserID    string `json:"user_id"`
	ExpiresIn int    `json:"expires_in"`
}

func (r *Runner) stepGatewayToken() (string, error) {
	// The RPC payload is a JSON-encoded *string* containing the request JSON.
	url := strings.TrimRight(r.cfg.NakamaURL, "/") + "/v2/rpc/gateway_token"
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(`"{}"`))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+r.sessionToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := r.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("POST %s: %w", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("gateway_token rpc: status %d: %s", resp.StatusCode, truncate(raw, 200))
	}

	var envelope struct {
		Payload string `json:"payload"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return "", fmt.Errorf("gateway_token rpc: decode envelope: %w", err)
	}
	var tok gatewayTokenResponse
	if err := json.Unmarshal([]byte(envelope.Payload), &tok); err != nil {
		return "", fmt.Errorf("gateway_token rpc: decode payload: %w", err)
	}
	if tok.Token == "" || tok.UserID == "" {
		return "", fmt.Errorf("gateway_token rpc: missing token/user_id in payload")
	}

	// Verify the JWT locally with the shared secret — same check the gateway does.
	claims, err := jwt.Verify(tok.Token, r.cfg.JWTSecret)
	if err != nil {
		return "", fmt.Errorf("local jwt verify: %w", err)
	}
	if claims.UserID != tok.UserID {
		return "", fmt.Errorf("jwt sub %q != rpc user_id %q", claims.UserID, tok.UserID)
	}

	r.gatewayJWT = tok.Token
	r.userID = tok.UserID
	return "user_id=" + tok.UserID, nil
}

// ---------------------------------------------------------------- steps d+e

func (r *Runner) stepGatewayAuthEnter() (string, error) {
	conn, err := r.dial(r.cfg.GatewayAddr)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	// MsgAuth — expect MsgAuthResp{OK}.
	var authResp messages.AuthResponse
	if err := r.roundTrip(conn, messages.MsgAuth, messages.AuthRequest{Token: r.gatewayJWT},
		messages.MsgAuthResp, &authResp); err != nil {
		return "", fmt.Errorf("gateway auth: %w", err)
	}
	if !authResp.OK {
		return "", fmt.Errorf("gateway auth rejected: %s", authResp.Error)
	}
	if authResp.UserID != r.userID {
		return "", fmt.Errorf("gateway auth user %q != %q", authResp.UserID, r.userID)
	}

	// MsgEnterWorld — expect ServerAddr + JoinToken.
	var enterResp messages.EnterWorldResponse
	if err := r.roundTrip(conn, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: r.cfg.MapID},
		messages.MsgEnterWorldResp, &enterResp); err != nil {
		return "", fmt.Errorf("enter world: %w", err)
	}
	if enterResp.Error != "" {
		return "", fmt.Errorf("enter world rejected: %s", enterResp.Error)
	}
	if enterResp.ServerAddr == "" || enterResp.JoinToken == "" {
		return "", fmt.Errorf("enter world: missing server_addr/join_token")
	}
	// Strict address mode rejects a listen-style ServerAddr here, at the hop
	// that produced it, instead of dialing something else on that port.
	if _, err := ResolveServerDialAddr(enterResp.ServerAddr, r.cfg.StrictAddr); err != nil {
		return "", fmt.Errorf("enter world: %w", err)
	}
	r.serverAddr = enterResp.ServerAddr
	r.joinToken = enterResp.JoinToken
	// ADR-25. Kept even when empty: sealSession decides from its length whether to
	// require identity, and an empty key against an older backend must leave the
	// run green rather than refuse the join.
	r.serverPublicKey = enterResp.ServerPublicKey
	// Whether THIS hop, the one that just carried the key, was authenticated
	// (pinned gateway TLS, ADR-23). Read from the connection, not from config, so
	// the claim cannot drift from what was actually dialled.
	r.serverPublicKeyHopAuthenticated = gatewayHopAuthenticated(conn)
	// The gateway names the game server's transport; dialServer refuses
	// anything but kcp, so a stale server fails this step by name.
	r.serverTrans = enterResp.Transport
	return "gateway=tcp" +
		" map=" + r.cfg.MapID +
		" server=" + enterResp.ServerAddr + " (" + r.serverTrans + ")", nil
}

// ---------------------------------------------------------------- steps f+g+h

func (r *Runner) stepGameServerFlow() (string, error) {
	conn, err := r.dialServer(r.serverTrans, r.serverAddr)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	// MsgJoinToken must be the first frame on the socket.
	var joinResp messages.JoinTokenResponse
	if err := r.roundTrip(conn, messages.MsgJoinToken, messages.JoinTokenRequest{Token: r.joinToken},
		messages.MsgJoinTokenResp, &joinResp); err != nil {
		return "", fmt.Errorf("join: %w", err)
	}
	if !joinResp.OK {
		return "", fmt.Errorf("join rejected: %s", joinResp.Error)
	}
	if r.cfg.Sealed {
		// Immediately after the join reply and before any gameplay frame, which
		// is where the server runs its half. Any failure aborts the step: there
		// is no cleartext fallback on either side.
		if err := r.sealSession(conn, r.joinToken); err != nil {
			return "", fmt.Errorf("sealed handshake: %w", err)
		}
	}

	if joinResp.UserID != r.userID {
		return "", fmt.Errorf("join user %q != %q", joinResp.UserID, r.userID)
	}

	// Reader goroutine: collect snapshots until the socket closes/errors.
	type snap struct {
		msg messages.SnapshotMessage
	}
	snapCh := make(chan snap, 256)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			env, err := r.recv(conn)
			if err != nil {
				return
			}
			if env.Type != messages.MsgSnapshot {
				continue
			}
			var s messages.SnapshotMessage
			if err := env.UnmarshalPayload(&s); err != nil {
				continue
			}
			select {
			case snapCh <- snap{s}:
			default: // never block the reader
			}
		}
	}()

	// Send inputs: fresh players spawn at (0,0). MoveX=1 is a unit DIRECTION, not a
	// displacement — the game server integrates direction*speed*dt once per tick, so
	// after N accepted inputs the entity sits at X ≈ N*speed/tickRate (with the default
	// 5 u/s at 15Hz: N/3). The exact value depends on server config, so the assertion
	// below only checks "moved forward, and not by a per-message teleport".
	for i := 0; i < r.cfg.Inputs; i++ {
		env, err := messages.NewEnvelopeAs(r.enc, messages.MsgInput, messages.InputMessage{
			Tick:  uint64(i + 1),
			MoveX: 1.0,
			MoveY: 0.0,
		})
		if err != nil {
			return "", fmt.Errorf("encode input: %w", err)
		}
		if err := r.send(conn, env); err != nil {
			return "", fmt.Errorf("send input %d: %w", i+1, err)
		}
		time.Sleep(r.cfg.InputInterval)
	}

	// Drain snapshots for a little longer so the final position lands.
	//
	// Snapshots are delta-encoded: only the first one (and every Nth after it) is a
	// full keyframe, the rest carry just what changed. A client that reads a single
	// snapshot in isolation would see an empty entity list, so merge the stream into
	// reconstructed world state exactly as the Unity client must.
	deadline := time.After(2 * time.Second)
	var (
		snapshots int
		lastX     float32
		seen      bool
		state     = messages.NewSnapshotState()
	)
drain:
	for {
		select {
		case s := <-snapCh:
			snapshots++
			// Smoketest speaks JSON, which never interns, so a desync here would
			// mean the server sent handles to a JSON connection — a bug worth
			// failing on rather than skipping past.
			if err := state.Apply(s.msg); err != nil {
				return "", fmt.Errorf("apply snapshot: %w", err)
			}
			if e, ok := state.Get(r.userID); ok {
				lastX = e.X
				seen = true
			}
			// Stop once every buffered snapshot is consumed, so lastX is the newest
			// authoritative position rather than an early one from the send phase.
			if seen && snapshots >= r.cfg.MinSnapshots && lastX > 0 && len(snapCh) == 0 {
				break drain
			}
		case <-deadline:
			break drain
		case <-readDone:
			break drain
		}
	}

	if snapshots < r.cfg.MinSnapshots {
		return "", fmt.Errorf("got %d snapshots, want >= %d", snapshots, r.cfg.MinSnapshots)
	}
	if !seen {
		return "", fmt.Errorf("player %s never appeared in a snapshot", r.userID)
	}
	// Movement is server-integrated: the player must have advanced along +X, but by
	// far less than one world unit per input. An X >= Inputs would mean the server is
	// back to treating move_x as a raw displacement (per-message teleport regression).
	if lastX <= 0 {
		return "", fmt.Errorf("position did not move as expected: X=%.2f, want > 0", lastX)
	}
	if maxX := float32(r.cfg.Inputs); lastX >= maxX {
		return "", fmt.Errorf("position moved too far: X=%.2f, want < %.2f (move_x must be a direction, not a displacement)", lastX, maxX)
	}

	// Clean disconnect: polite MsgDisconnect, then close (deferred). This
	// matters on KCP — UDP has no FIN, so without it the server only notices
	// the client is gone when the reconnect hold expires. KCP flushes on its
	// 10ms update tick and Close() does not drain, hence the short pause.
	if env, err := messages.NewEnvelopeAs(r.enc, messages.MsgDisconnect, struct{}{}); err == nil {
		_ = r.send(conn, env)
		time.Sleep(100 * time.Millisecond)
	}
	// Anchor for the reconnect-hold wait in the reload check: the entity is
	// evicted HoldTtl after the socket goes away, not after the run started.
	r.disconnectAt = time.Now()
	// ack_tick / keyframe counts are reported, not asserted: a server predating the
	// delta protocol sends neither, and the smoke test must stay green against it.
	detail := fmt.Sprintf("snapshots=%d (keyframes=%d deltas=%d) final_x=%.2f ack_tick=%d",
		snapshots, state.Keyframes, state.Deltas, lastX, state.AckTick)
	if r.cfg.Sealed {
		// Both facts, always. "sealed" alone would let a reader take
		// confidentiality for authenticity, which is exactly the conflation
		// ADR-21 was written about.
		detail += fmt.Sprintf(" sealed=true binding_verified=%v", r.sealedBindingVerified)

		// ADR-25, reported as THREE facts rather than one, because collapsing them
		// is the exact mistake decision 6 forbids. "identity_checked" says a
		// signature verified under the key we were given; "key_hop_authenticated"
		// says whether that key arrived over a hop we could trust; and
		// "server_identity_verified" -- the only one that means "this is the real
		// game server" -- is their conjunction. While the gateway hop is plaintext
		// a passing run prints checked=true, authenticated=false, verified=false,
		// and that is the honest result, not a degraded one. With
		// -gateway-tls-cert pinning the gateway certificate the hop is
		// authenticated, so key_hop_authenticated=true and, when the identity
		// signature also verified, server_identity_verified=true.
		detail += fmt.Sprintf(
			" identity_key=%v identity_checked=%v key_hop_authenticated=%v server_identity_verified=%v",
			len(r.serverPublicKey) > 0, r.sealedIdentityChecked,
			r.sealedIdentityHopAuthenticated,
			r.sealedIdentityChecked && r.sealedIdentityHopAuthenticated)
	}
	return detail, nil
}

// ---------------------------------------------------------------- wire utils

// dial connects to the GATEWAY over TCP (the gateway hop is always TCP),
// rewriting listen-style addresses into dialable loopback ones. The address is
// operator-supplied local config (GATEWAY_ADDR, ":8000" by default) rather
// than something a server advertised, so strict address mode does not apply.
// It also wraps the socket in TLSwhen a pin is
// configured (ADR-23). Only this path does so: dialServer below reaches the game
// server, whose hop is protected by the sealed session instead, and wrapping
// that one in TLS as well would be two mechanisms claiming the same job.
func (r *Runner) dial(addr string) (net.Conn, error) {
	target := NormalizeDialAddr(addr)
	conn, err := transport.Dial(transport.KindTCP, target, r.cfg.Timeout)
	if err != nil {
		return nil, fmt.Errorf("dial gateway %s: %w", target, err)
	}
	if r.cfg.GatewayTLSCertPath == "" {
		return conn, nil
	}

	host, _, splitErr := net.SplitHostPort(target)
	if splitErr != nil {
		host = target
	}
	tlsConn, err := WrapGatewayTLS(conn, r.cfg.GatewayTLSCertPath, host, r.cfg.Timeout)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tlsConn, nil
}

// dialServer connects to a game server address the gateway advertised, over
// the transport the gateway advertised. Anything but kcp is refused before a
// packet is sent: the gameplay hop is KCP/UDP only and there is no fallback.
// Under --strict-addr a listen-style address fails here instead of being
// rewritten.
func (r *Runner) dialServer(advertised, addr string) (net.Conn, error) {
	target, err := ResolveServerDialAddr(addr, r.cfg.StrictAddr)
	if err != nil {
		return nil, err
	}
	conn, err := transport.DialGameplay(advertised, target, r.cfg.Timeout, transport.WithKey(r.cfg.TransportKey))
	if err != nil {
		return nil, fmt.Errorf("dial game server %s: %w", target, err)
	}
	return conn, nil
}

func (r *Runner) send(conn net.Conn, env messages.Envelope) error {
	data, err := r.encodeFrame(conn, env)
	if err != nil {
		return err
	}
	if err := conn.SetWriteDeadline(time.Now().Add(r.cfg.Timeout)); err != nil {
		return err
	}
	_, err = conn.Write(data)
	return err
}

// encodeFrame seals only on the socket the handshake ran over.
func (r *Runner) encodeFrame(conn net.Conn, env messages.Envelope) ([]byte, error) {
	if r.sealedOut == nil || conn != r.sealedConn {
		return messages.Encode(env)
	}
	body, err := messages.EncodeBody(env)
	if err != nil {
		return nil, err
	}
	frame, err := r.sealedOut.Seal(body)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 4+len(frame))
	binary.BigEndian.PutUint32(out[:4], uint32(len(frame)))
	copy(out[4:], frame)
	return out, nil
}

func (r *Runner) recv(conn net.Conn) (messages.Envelope, error) {
	if err := conn.SetReadDeadline(time.Now().Add(r.cfg.Timeout)); err != nil {
		return messages.Envelope{}, err
	}
	if r.sealedIn == nil || conn != r.sealedConn {
		return messages.Decode(conn)
	}

	var lenBuf [4]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return messages.Envelope{}, err
	}
	length := binary.BigEndian.Uint32(lenBuf[:])
	if length == 0 || length > 1<<20 {
		return messages.Envelope{}, fmt.Errorf("sealed frame length %d out of range", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(conn, body); err != nil {
		return messages.Envelope{}, err
	}
	plain, err := r.sealedIn.Open(body)
	if err != nil {
		// One error for every failure — cleartext where sealed is required, a
		// forged tag, a replay. The caller aborts for all of them.
		return messages.Envelope{}, fmt.Errorf("sealed frame rejected: %w", err)
	}
	return messages.DecodeBody(plain)
}

// sealSession runs the client half of the handshake and installs both
// directions. Every failure aborts: there is no cleartext fallback, by design.
//
// The smoke test does NOT hold the join-token secret, so like a shipped client it
// CANNOT verify the server's binding: it receives its join token from the real
// gateway rather than minting one. This step therefore checks confidentiality and
// the refusal rules, NOT the man-in-the-middle defence. The load generator, which
// mints its own tokens, is the only peer in this repo that checks that.
//
// On success it records BindingVerified for the step's detail line. False is the
// CORRECT state for a client holding no join-token secret — confidentiality
// against a passive eavesdropper, nothing against an active one — but a run that
// does not SAY so leaves "the session is encrypted" to be read as "the server is
// authenticated", which is what ADR-21 exists to stop.
func (r *Runner) sealSession(conn net.Conn, joinToken string) error {
	// The smoke test goes through the REAL gateway, so it receives its join token
	// rather than minting one and never holds JOIN_TOKEN_SECRET. That makes it
	// the closest thing in this repo to a shipped client, and it behaves like
	// one: it reads the jti without verifying (the server verifies the same
	// token properly), and it cannot check the server's binding.
	// The token of THIS connection, never r.joinToken. The sealed handshake is bound
	// to the join token's jti, and a rejoin carries a different token: reading the
	// runner's field sealed the second connection against the FIRST token's jti, the
	// server's binding check failed, and the step reported "player never appeared in a
	// snapshot after rejoin" -- a persistence symptom for an encryption cause.
	claims, err := jwt.ParseUnverified(joinToken)
	if err != nil {
		return fmt.Errorf("read jti from join token: %w", err)
	}

	result, err := sealed.RunClientHandshake(
		sealed.ClientHandshakeConfig{
			JTI: claims.Jti,
			// The key the real gateway just handed us, exactly as a shipped client
			// gets it. Non-empty makes the handshake REQUIRE a verifying signature,
			// so a forged or missing one ends the run rather than being reported.
			ServerPublicKey: r.serverPublicKey,
			// True exactly when the gateway hop that delivered the key ran over
			// ADR-23 TLS with the certificate pinned (WrapGatewayTLS refuses the
			// connection on a mismatch, so a completed handshake is a verified
			// peer). Over plaintext it stays false: asserting otherwise would
			// fabricate the one field anyone would trust.
			KeyHopAuthenticated: r.serverPublicKeyHopAuthenticated,
		},
		func(pub []byte) error {
			env, err := messages.NewEnvelopeAs(r.enc, messages.MsgSealedClientHello,
				messages.SealedClientHello{PublicKey: pub})
			if err != nil {
				return err
			}
			return r.send(conn, env)
		},
		func() ([]byte, []byte, []byte, string, error) {
			env, err := r.recv(conn)
			if err != nil {
				return nil, nil, nil, "", err
			}
			if env.Type != messages.MsgSealedServerHello {
				return nil, nil, nil, "", fmt.Errorf("want server hello, got type %d", env.Type)
			}
			var hello messages.SealedServerHello
			if err := env.UnmarshalPayload(&hello); err != nil {
				return nil, nil, nil, "", err
			}
			return hello.PublicKey, hello.Binding, hello.ServerSignature, hello.Error, nil
		},
	)
	if err != nil {
		return err
	}

	r.sealedConn, r.sealedOut, r.sealedIn = conn, result.Outbound, result.Inbound

	r.sealedBindingVerified = result.BindingVerified
	r.sealedIdentityChecked = result.IdentityChecked
	r.sealedIdentityHopAuthenticated = result.IdentityKeyHopAuthenticated
	return nil
}

// roundTrip sends one request envelope and waits for a response of wantType,
// decoding its payload into out. Unexpected frame types (e.g. an early
// snapshot) are skipped.
func (r *Runner) roundTrip(conn net.Conn, reqType messages.MsgType, reqPayload any,
	wantType messages.MsgType, out any) error {
	env, err := messages.NewEnvelopeAs(r.enc, reqType, reqPayload)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if err := r.send(conn, env); err != nil {
		return fmt.Errorf("send: %w", err)
	}
	for i := 0; i < 16; i++ { // bounded skip of interleaved frames
		resp, err := r.recv(conn)
		if err != nil {
			return fmt.Errorf("recv: %w", err)
		}
		if resp.Type != wantType {
			continue
		}
		return resp.UnmarshalPayload(out)
	}
	return fmt.Errorf("no frame of type %d received", wantType)
}

func truncate(b []byte, n int) string {
	s := string(b)
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// PinnedTLSConfig trusts exactly one certificate -- the leaf, compared byte for
// byte against what Nakama presents.
//
// InsecureSkipVerify is true and is not what it sounds like: it disables the
// DEFAULT verifier so VerifyPeerCertificate is the only thing that decides, which
// is how Go expresses "replace verification", not "remove it". Pinning is
// STRICTER than the public trust store: a certificate signed by any CA on earth
// is refused unless it is this exact one.
func PinnedTLSConfig(pemPath, nakamaURL string) (*tls.Config, error) {
	pinned, err := LoadPinnedCertificate(pemPath)
	if err != nil {
		return nil, err
	}
	host := ""
	if u, uerr := url.Parse(nakamaURL); uerr == nil {
		host = u.Hostname()
	}
	return &tls.Config{
		ServerName:         host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // replaced by the pin below, not removed
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return fmt.Errorf("nakama presented no certificate")
			}
			// The LEAF only: a pin that matched anywhere in the chain would accept a
			// certificate ISSUED BY the pinned one, a different guarantee entirely.
			if !bytes.Equal(rawCerts[0], pinned) {
				return fmt.Errorf("nakama certificate does not match the pin (presented %d bytes, pinned %d)",
					len(rawCerts[0]), len(pinned))
			}
			return nil
		},
	}, nil
}
