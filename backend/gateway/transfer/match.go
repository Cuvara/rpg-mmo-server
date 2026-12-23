package transfer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// MatchPartyPrefix is the prefix of an EnterWorldRequest.party_id that names a
// matchmaker match instead of a storage party: "m:<match id>" (ADR-37
// decision 5). Storage party ids are hex and never contain ':', so the prefix
// is unambiguous.
//
// ADR-37 places this constant in backend/shared. That module is outside the
// paths of the task that added the gateway leg, so the constant lives here for
// now and a follow-up moves it. It must equal matchmaking.MatchPartyPrefix in
// backend/nakama; TestMatchPartyPrefixMatchesNakama pins the literal.
const MatchPartyPrefix = "m:"

// ErrMatchExpired is returned when the match exists but its entry window has
// closed. It wraps ErrPartyUnknown, so the gateway reports it to the client as
// the same terminal refusal as an unknown party: a retry cannot succeed.
var ErrMatchExpired = fmt.Errorf("match expired: %w", ErrPartyUnknown)

// ErrMatchContentMismatch is returned when a member of a match asks to enter
// content other than the content the match was made for. It wraps
// ErrNotAPartyMember: the caller has no right to that instance, and the
// refusal is terminal.
var ErrMatchContentMismatch = fmt.Errorf("match is for different content: %w", ErrNotAPartyMember)

// MatchIDFromPartyID returns the bare match id of a party_id of the form
// "m:<match id>". The second result is false for any other value, including a
// bare "m:", which names no match and must never be read as a storage party id.
func MatchIDFromPartyID(partyID string) (string, bool) {
	id, ok := strings.CutPrefix(partyID, MatchPartyPrefix)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}

// MatchInfo is the part of Nakama's match record the gateway acts on.
type MatchInfo struct {
	MatchID string
	GameID  string
	// Content is the map or content id the match was made for.
	Content string
	// Members are all matched users, every party expanded.
	Members []string
	// ExpiresAt closes the entry window. After it, match_get refuses everyone.
	ExpiresAt time.Time
}

// hasMember reports whether userID is one of the match's members.
func (m MatchInfo) hasMember(userID string) bool {
	for _, member := range m.Members {
		if member == userID {
			return true
		}
	}
	return false
}

// Entry is the answer to an entry check (ADR-37 decision 5).
type Entry struct {
	// Member reports whether userID belongs to the party or match.
	Member bool
	// Deadline is zero for a storage party; for a match it is the match's
	// expires_at.
	Deadline time.Time
}

// EntryChecker is implemented by a PartyMembership that can also check the
// content an entry is for and bound how long the entry stays open (ADR-37
// decision 5).
//
// It is a separate, optional interface rather than a new PartyMembership
// method so that every existing PartyMembership implementation keeps working
// unchanged. AssignDungeon uses it when the membership implements it.
type EntryChecker interface {
	CheckEntry(ctx context.Context, gameID, partyID, userID, contentID string) (Entry, error)
}

// gRPC code match_get returns for an expired match
// (backend/nakama/matchmaking/errors.go).
const grpcCodeFailedPrecondition = 9

// matchGetResponse mirrors matchmaking.MatchGetResponse in backend/nakama.
type matchGetResponse struct {
	MatchID   string   `json:"match_id"`
	GameID    string   `json:"game_id"`
	Content   string   `json:"content"`
	Members   []string `json:"members"`
	CreatedAt int64    `json:"created_at"`
	ExpiresAt int64    `json:"expires_at"`
}

// clock returns the checker's clock.
func (n *NakamaParty) clock() time.Time {
	if n.now != nil {
		return n.now()
	}
	return time.Now()
}

// GetMatch reads a match through Nakama's server-to-server match_get RPC.
//
// matchID may carry the "m:" prefix; the request always sends the bare id.
// It returns ErrPartyUnknown for an unknown match, a match of another game or
// an empty id, and ErrMatchExpired when the entry window has closed. Every
// other failure (Nakama internal error, transport, a reply that does not
// decode) is a wrapped error that matches neither sentinel, so the client gets
// a retryable error instead of a refusal.
func (n *NakamaParty) GetMatch(ctx context.Context, gameID, matchID string) (MatchInfo, error) {
	if n == nil || n.baseURL == "" {
		return MatchInfo{}, fmt.Errorf("match lookup: no Nakama URL configured")
	}
	if id, ok := MatchIDFromPartyID(matchID); ok {
		matchID = id
	}
	if matchID == "" || strings.HasPrefix(matchID, MatchPartyPrefix) {
		return MatchInfo{}, ErrPartyUnknown
	}
	game := constants.GameOrDefault(gameID)

	// The same double encoding as party_get: the body is a JSON string that
	// holds the JSON document.
	inner, err := json.Marshal(map[string]string{"game_id": game, "match_id": matchID})
	if err != nil {
		return MatchInfo{}, fmt.Errorf("match lookup: marshal payload: %w", err)
	}
	body, err := json.Marshal(string(inner))
	if err != nil {
		return MatchInfo{}, fmt.Errorf("match lookup: wrap payload: %w", err)
	}

	endpoint := fmt.Sprintf("%s/v2/rpc/match_get?http_key=%s", n.baseURL, url.QueryEscape(n.httpKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return MatchInfo{}, fmt.Errorf("match lookup: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := n.client.Do(req)
	if err != nil {
		return MatchInfo{}, fmt.Errorf("match lookup: call match_get: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return MatchInfo{}, classifyMatchError(resp)
	}

	var envelope struct {
		Payload string `json:"payload"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return MatchInfo{}, fmt.Errorf("match lookup: decode envelope: %w", err)
	}
	var out matchGetResponse
	if err := json.Unmarshal([]byte(envelope.Payload), &out); err != nil {
		return MatchInfo{}, fmt.Errorf("match lookup: decode payload: %w", err)
	}
	if out.MatchID == "" && len(out.Members) == 0 {
		return MatchInfo{}, ErrPartyUnknown
	}
	if out.MatchID != "" && out.MatchID != matchID {
		// Nakama answered about another match. That is a server fault, not
		// the caller's: report it as an outage, never as a membership answer.
		return MatchInfo{}, fmt.Errorf("match lookup: match_get answered for match %q, asked for %q", out.MatchID, matchID)
	}
	// A match id never resolves across games (ADR-37). Nakama already reads
	// under the requested game only; this is the gateway's own check.
	if constants.GameOrDefault(out.GameID) != game {
		return MatchInfo{}, ErrPartyUnknown
	}

	info := MatchInfo{
		MatchID:   matchID,
		GameID:    game,
		Content:   out.Content,
		Members:   out.Members,
		ExpiresAt: time.Unix(out.ExpiresAt, 0),
	}
	// Nakama refuses an expired match itself. The gateway checks again with
	// its own clock, so a Nakama clock that runs behind cannot extend the
	// entry window.
	if !n.clock().Before(info.ExpiresAt) {
		return MatchInfo{}, ErrMatchExpired
	}
	return info, nil
}

// classifyMatchError decides what a non-2xx match_get reply means. Like
// classifyPartyError it reads the gRPC code in the body first, because that is
// the value the matchmaking module controls, and falls back to the HTTP status
// only when the body carries no code.
func classifyMatchError(resp *http.Response) error {
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body)

	switch body.Code {
	case grpcCodeNotFound:
		return ErrPartyUnknown
	case grpcCodeFailedPrecondition:
		return ErrMatchExpired
	case 0:
		if resp.StatusCode == http.StatusNotFound {
			return ErrPartyUnknown
		}
		return fmt.Errorf("match lookup: match_get status %d: %s", resp.StatusCode, body.Message)
	default:
		// 13 internal, 7 server-only, 3 invalid payload: none of them is the
		// caller's fault, so none may reach the client as a refusal.
		return fmt.Errorf("match lookup: match_get error (code %d, status %d): %s", body.Code, resp.StatusCode, body.Message)
	}
}

// isMatchMember answers IsMember for an "m:" party id.
func (n *NakamaParty) isMatchMember(ctx context.Context, gameID, partyID, userID string) (bool, error) {
	matchID, ok := MatchIDFromPartyID(partyID)
	if !ok {
		return false, ErrPartyUnknown
	}
	match, err := n.GetMatch(ctx, gameID, matchID)
	if err != nil {
		return false, err
	}
	return match.hasMember(userID), nil
}

// CheckEntry implements EntryChecker.
//
// A storage party answers with IsMember and a zero deadline. A match answers
// from match_get: membership first, so a non-member never learns which content
// the match is for, then the content check, and the match's expires_at as the
// deadline.
func (n *NakamaParty) CheckEntry(ctx context.Context, gameID, partyID, userID, contentID string) (Entry, error) {
	if !strings.HasPrefix(partyID, MatchPartyPrefix) {
		member, err := n.IsMember(ctx, gameID, partyID, userID)
		if err != nil {
			return Entry{}, err
		}
		return Entry{Member: member}, nil
	}

	matchID, ok := MatchIDFromPartyID(partyID)
	if !ok {
		return Entry{}, ErrPartyUnknown
	}
	match, err := n.GetMatch(ctx, gameID, matchID)
	if err != nil {
		return Entry{}, err
	}
	if !match.hasMember(userID) {
		return Entry{}, nil
	}
	if match.Content != contentID {
		return Entry{}, fmt.Errorf("match %s content %q, requested %q: %w", matchID, match.Content, contentID, ErrMatchContentMismatch)
	}
	return Entry{Member: true, Deadline: match.ExpiresAt}, nil
}

// Compile-time check: the Nakama checker serves both entry kinds.
var _ EntryChecker = (*NakamaParty)(nil)
