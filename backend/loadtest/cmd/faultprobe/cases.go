package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
)

// Outcome is what the server visibly did with a malformed input.
type Outcome string

const (
	// OutcomeClosed: TCP. The server closed the connection (EOF or reset),
	// possibly after an error reply, which is then listed in the replies.
	OutcomeClosed Outcome = "closed"
	// OutcomeErrorReply: the server answered with an explicit refusal
	// (auth_resp / join_token_resp ok=false, kick, server hello with an error)
	// and, on KCP, the session is gone.
	OutcomeErrorReply Outcome = "error_reply"
	// OutcomeHeldOpen: TCP. Nothing came back and the connection is still open
	// at the end of the observation window.
	OutcomeHeldOpen Outcome = "held_open"
	// OutcomeAnswered: the server treated the input as valid (an ok=true reply,
	// or any datagram back for raw garbage).
	OutcomeAnswered Outcome = "answered"
	// OutcomeDropped: UDP. Raw datagrams got no reply at all.
	OutcomeDropped Outcome = "dropped"
	// OutcomeSessionDead: KCP. A legitimate follow-up on the same session went
	// unanswered: the server dropped the session. KCP has no FIN, so this is
	// the only observable form of "closed" on the gameplay hop.
	OutcomeSessionDead Outcome = "session_dead"
	// OutcomeSessionAlive: KCP. A legitimate follow-up on the same session was
	// answered: the server ignored the input and kept the session.
	OutcomeSessionAlive Outcome = "session_alive"
	// OutcomeNoReply: KCP. Nothing came back during the hold and no follow-up
	// was possible (a truncated frame would swallow it).
	OutcomeNoReply Outcome = "no_reply"
	// OutcomeProbeError: the probe could not set the case up (for example the
	// legitimate join before a post-handshake case failed).
	OutcomeProbeError Outcome = "probe_error"
	// OutcomeSkipped: a prerequisite (secret, -sealed) is missing.
	OutcomeSkipped Outcome = "skipped"
)

// Verdict grades one case.
type Verdict string

const (
	VerdictPass         Verdict = "PASS"
	VerdictFail         Verdict = "FAIL"
	VerdictInconclusive Verdict = "INCONCLUSIVE"
	VerdictError        Verdict = "ERROR"
	VerdictSkipped      Verdict = "SKIPPED"
)

const (
	hopGateway = "gateway"
	hopKCP     = "kcp"
)

// observation is what a case run saw, before judging.
type observation struct {
	Outcome Outcome
	Detail  string
	Replies []string
}

// caseDef is one entry of the matrix.
type caseDef struct {
	Name    string
	Hop     string
	Summary string
	// Expect lists the outcomes that count as a clean reject.
	Expect []Outcome
	// CleanReject says in words what the expected outcomes mean for this case.
	CleanReject string

	NeedsJWT    bool // a gateway auth token must be minted (JWT_SECRET)
	NeedsJoin   bool // a legitimate game-server join is needed (JOIN_TOKEN_SECRET)
	NeedsSealed bool // only meaningful against GAMESERVER_SEALED=require (-sealed)

	run func(p *prober, ctx context.Context) observation
}

// allCases is the matrix, in run order: gateway first, then KCP raw datagrams,
// then KCP application frames, then the sealed cases.
func allCases() []caseDef {
	gwClean := "the gateway closes the TCP (or TLS) connection; an auth_resp ok=false before the close is also clean; it never answers ok"
	return []caseDef{
		{
			Name: "gw-truncated-frame", Hop: hopGateway,
			Summary:     "prefix claims 64 bytes, 8 are sent, the socket is held for -truncated-hold, then half-closed",
			Expect:      []Outcome{OutcomeClosed},
			CleanReject: "the gateway waits for the rest (bounded by its 30 s auth deadline) and closes once the probe half-closes; it never treats the partial frame as a message",
			run:         (*prober).gwTruncatedFrame,
		},
		{
			Name: "gw-bad-length-zero", Hop: hopGateway,
			Summary: "length prefix 0", Expect: []Outcome{OutcomeClosed, OutcomeErrorReply}, CleanReject: gwClean,
			run: func(p *prober, ctx context.Context) observation { return p.gwSendRaw(ctx, lengthPrefix(0)) },
		},
		{
			Name: "gw-bad-length-huge", Hop: hopGateway,
			Summary: "length prefix 0xFFFFFFFF (negative as int32) plus 8 bytes", Expect: []Outcome{OutcomeClosed, OutcomeErrorReply}, CleanReject: gwClean,
			run: func(p *prober, ctx context.Context) observation {
				return p.gwSendRaw(ctx, truncatedFrame(0xFFFFFFFF, 8))
			},
		},
		{
			Name: "gw-bad-length-over-max", Hop: hopGateway,
			Summary: fmt.Sprintf("length prefix %d (MaxMessageSize+1) plus 8 bytes", maxFrame+1), Expect: []Outcome{OutcomeClosed, OutcomeErrorReply}, CleanReject: gwClean,
			run: func(p *prober, ctx context.Context) observation {
				return p.gwSendRaw(ctx, truncatedFrame(maxFrame+1, 8))
			},
		},
		{
			Name: "gw-garbage-body", Hop: hopGateway,
			Summary: "valid 64-byte prefix, 64 bytes of 0xFF (decodes as neither Protobuf nor JSON)", Expect: []Outcome{OutcomeClosed, OutcomeErrorReply}, CleanReject: gwClean,
			run: func(p *prober, ctx context.Context) observation { return p.gwSendRaw(ctx, garbageFrame(64)) },
		},
		{
			Name: "gw-oversized-frame", Hop: hopGateway,
			Summary:     fmt.Sprintf("prefix %d (MaxMessageSize+1) followed by 256 KiB of body, streamed in 16 KiB writes", maxFrame+1),
			Expect:      []Outcome{OutcomeClosed, OutcomeErrorReply},
			CleanReject: "the gateway refuses on the prefix and closes without reading or buffering the body; the probe's later writes may fail with a reset",
			run:         (*prober).gwOversizedFrame,
		},
		{
			Name: "gw-garbage-after-auth", Hop: hopGateway, NeedsJWT: true,
			Summary:     "a successful MsgAuth, then a garbage frame on the authenticated connection",
			Expect:      []Outcome{OutcomeClosed, OutcomeErrorReply},
			CleanReject: "the gateway closes the authenticated connection and destroys its session (gateway_connections_active returns to its value before the case)",
			run:         (*prober).gwGarbageAfterAuth,
		},
		{
			Name: "kcp-garbage-datagrams", Hop: hopKCP,
			Summary:     "7 random datagrams of 1, 8, 23, 24, 64, 512 and 1400 bytes from a fresh UDP socket (seeded by -seed)",
			Expect:      []Outcome{OutcomeDropped},
			CleanReject: "no datagram comes back and no session is created; gameserver_kcp_datagrams_dropped_total rises (bad_crypto, undersize, no_session or malformed)",
			run:         (*prober).kcpGarbageDatagrams,
		},
		{
			Name: "kcp-oversize-datagram", Hop: hopKCP,
			Summary:     "one 1600-byte random datagram (above the listener's 1500-byte cap)",
			Expect:      []Outcome{OutcomeDropped},
			CleanReject: "dropped unparsed (gameserver_kcp_datagrams_dropped_total{reason=\"oversize\"}); no reply",
			run:         (*prober).kcpOversizeDatagram,
		},
		{
			Name: "kcp-truncated-segment", Hop: hopKCP,
			Summary:     "hand-built KCP segments, packet-crypted with TRANSPORT_KEY when set: a 12-byte header fragment, a PUSH sn=0 whose len says 200 with 16 bytes present, and a PUSH sn=0 whose len is 0xFFFFFFFF",
			Expect:      []Outcome{OutcomeDropped},
			CleanReject: "dropped by the segment parser (undersize or malformed), no ACK sent back and no session created",
			run:         (*prober).kcpTruncatedSegment,
		},
		{
			Name: "kcp-truncated-frame", Hop: hopKCP,
			Summary:     "a real KCP session whose first application frame claims 256 bytes and carries 16, held for -truncated-hold",
			Expect:      []Outcome{OutcomeNoReply, OutcomeErrorReply},
			CleanReject: "no reply; the game server closes the session silently at its handshake deadline (GAMESERVER_HANDSHAKE_TIMEOUT_MS, default 5 s) and counts it in gameserver_handshakes_rejected_total",
			run:         (*prober).kcpTruncatedFrame,
		},
		{
			Name: "kcp-bad-length-zero", Hop: hopKCP, NeedsJoin: true,
			Summary: "a real KCP session whose first application frame has length prefix 0",
			Expect:  []Outcome{OutcomeSessionDead, OutcomeErrorReply}, CleanReject: kcpPreJoinClean,
			run: func(p *prober, ctx context.Context) observation { return p.kcpPreJoin(ctx, lengthPrefix(0)) },
		},
		{
			Name: "kcp-bad-length-huge", Hop: hopKCP, NeedsJoin: true,
			Summary: "first application frame with length prefix 0xFFFFFFFF (negative as int32) plus 8 bytes",
			Expect:  []Outcome{OutcomeSessionDead, OutcomeErrorReply}, CleanReject: kcpPreJoinClean,
			run: func(p *prober, ctx context.Context) observation {
				return p.kcpPreJoin(ctx, truncatedFrame(0xFFFFFFFF, 8))
			},
		},
		{
			Name: "kcp-bad-length-over-max", Hop: hopKCP, NeedsJoin: true,
			Summary: fmt.Sprintf("first application frame with length prefix %d (MaxMessageSize+1) plus 8 bytes", maxFrame+1),
			Expect:  []Outcome{OutcomeSessionDead, OutcomeErrorReply}, CleanReject: kcpPreJoinClean,
			run: func(p *prober, ctx context.Context) observation {
				return p.kcpPreJoin(ctx, truncatedFrame(maxFrame+1, 8))
			},
		},
		{
			Name: "kcp-garbage-body", Hop: hopKCP, NeedsJoin: true,
			Summary: "first application frame: valid 64-byte prefix, 64 bytes of 0xFF",
			Expect:  []Outcome{OutcomeSessionDead, OutcomeErrorReply}, CleanReject: kcpPreJoinClean,
			run: func(p *prober, ctx context.Context) observation { return p.kcpPreJoin(ctx, garbageFrame(64)) },
		},
		{
			Name: "kcp-oversized-frame", Hop: hopKCP, NeedsJoin: true,
			Summary: fmt.Sprintf("first application frame: prefix %d (MaxMessageSize+1) followed by 64 KiB of body", maxFrame+1),
			Expect:  []Outcome{OutcomeSessionDead, OutcomeErrorReply}, CleanReject: kcpPreJoinClean,
			run: func(p *prober, ctx context.Context) observation {
				return p.kcpPreJoin(ctx, truncatedFrame(maxFrame+1, 64*1024))
			},
		},
		{
			Name: "kcp-garbage-after-join", Hop: hopKCP, NeedsJoin: true,
			Summary:     "a successful join (and sealed handshake with -sealed), then a cleartext garbage frame",
			Expect:      []Outcome{OutcomeSessionDead, OutcomeErrorReply},
			CleanReject: "the server closes the joined connection: a MsgResync follow-up on the same session gets no reply, and the player leaves the world (gameserver_players_online back to its value before the case)",
			run:         (*prober).kcpGarbageAfterJoin,
		},
		{
			Name: "kcp-sealed-plaintext", Hop: hopKCP, NeedsJoin: true, NeedsSealed: true,
			Summary:     "a successful join, then a cleartext MsgResync where the sealed client hello is required",
			Expect:      []Outcome{OutcomeSessionDead, OutcomeErrorReply},
			CleanReject: "the sealed server refuses the cleartext frame and drops the session: a sealed client hello sent as the follow-up gets no server hello",
			run:         (*prober).kcpSealedPlaintext,
		},
		{
			Name: "kcp-sealed-replay-frame", Hop: hopKCP, NeedsJoin: true, NeedsSealed: true,
			Summary:     "after the sealed handshake: one sealed MsgResync (answered), then the identical sealed frame bytes again inside the KCP stream",
			Expect:      []Outcome{OutcomeSessionDead},
			CleanReject: "the replayed sequence number is refused by the sealed replay window (ADR-22, SequenceValidator) and the session is closed: the next legitimate sealed MsgResync gets no reply",
			run:         (*prober).kcpSealedReplayFrame,
		},
		{
			Name: "kcp-sealed-replay-datagram", Hop: hopKCP, NeedsJoin: true, NeedsSealed: true,
			Summary:     "after the sealed handshake: capture the UDP datagram that carried one sealed MsgResync and resend it byte for byte once it is acknowledged",
			Expect:      []Outcome{OutcomeSessionAlive},
			CleanReject: "KCP discards the duplicate segment (its sn is below rcv_nxt) before the sealed layer sees it; the session stays healthy. The sealed replay counter itself is exercised by kcp-sealed-replay-frame",
			run:         (*prober).kcpSealedReplayDatagram,
		},
		{
			Name: "kcp-sealed-flipped-byte", Hop: hopKCP, NeedsJoin: true, NeedsSealed: true,
			Summary:     "after the sealed handshake: a sealed MsgResync with the last byte (inside the AEAD tag) inverted",
			Expect:      []Outcome{OutcomeSessionDead},
			CleanReject: "the AEAD tag fails, the frame is refused and the session closed: the next legitimate sealed MsgResync gets no reply",
			run:         (*prober).kcpSealedFlippedByte,
		},
	}
}

const kcpPreJoinClean = "the game server closes the pre-auth session (a join_token_resp ok=false first is also clean): a valid MsgJoinToken sent as the follow-up on the same session gets no reply; gameserver_handshakes_rejected_total rises"

// judge turns an observation, the post-case health check and the overrun delta
// into a verdict and a reason.
func judge(def caseDef, obs observation, health healthResult, overruns float64, overrunsKnown bool, allowOverruns int) (Verdict, string) {
	switch obs.Outcome {
	case OutcomeSkipped:
		return VerdictSkipped, obs.Detail
	case OutcomeProbeError:
		return VerdictError, obs.Detail
	}
	if health.Checked && !health.OK {
		return VerdictFail, "server unhealthy after the case: " + health.Detail
	}
	if !slices.Contains(def.Expect, obs.Outcome) {
		return VerdictFail, fmt.Sprintf("outcome %s, expected %s", obs.Outcome, joinOutcomes(def.Expect))
	}
	if overrunsKnown && overruns > float64(allowOverruns) {
		return VerdictFail, fmt.Sprintf("%s rose by %.0f during the case (allowed %d)", overrunsMetric, overruns, allowOverruns)
	}
	if !health.Checked {
		return VerdictInconclusive, "clean reject observed, but no post-case health check ran: " + health.Detail
	}
	return VerdictPass, "clean reject; server healthy after"
}

func joinOutcomes(o []Outcome) string {
	s := make([]string, len(o))
	for i, v := range o {
		s[i] = string(v)
	}
	return strings.Join(s, "|")
}

// writeCaseList prints the matrix definition for -list.
func writeCaseList(w io.Writer, defs []caseDef) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CASE\tHOP\tNEEDS\tEXPECT")
	for _, d := range defs {
		var needs []string
		if d.NeedsJWT {
			needs = append(needs, "JWT_SECRET")
		}
		if d.NeedsJoin {
			needs = append(needs, "JOIN_TOKEN_SECRET")
		}
		if d.NeedsSealed {
			needs = append(needs, "-sealed")
		}
		if len(needs) == 0 {
			needs = []string{"-"}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", d.Name, d.Hop, strings.Join(needs, ","), joinOutcomes(d.Expect))
	}
	_ = tw.Flush()
	fmt.Fprintln(w)
	for _, d := range defs {
		fmt.Fprintf(w, "%s\n  sends:        %s\n  clean reject: %s\n", d.Name, d.Summary, d.CleanReject)
	}
}
