package matchmaking

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// RPCMatchGet is the server-to-server RPC the gateway calls over
// runtime.http_key when a client enters with party_id "m:<match id>".
const RPCMatchGet = "match_get"

// matchIDPattern is the shape of a match id: 128 random bits as lowercase hex.
var matchIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// MatchGetRequest is the match_get payload. GameID selects the game: the
// gateway has no client session, so the payload is the only game source.
type MatchGetRequest struct {
	GameID string `json:"game_id"`
	// MatchID is the match id, with or without the "m:" party_id prefix.
	MatchID string `json:"match_id"`
}

// MatchGetResponse is the match_get answer.
type MatchGetResponse struct {
	MatchID string   `json:"match_id"`
	GameID  string   `json:"game_id"`
	Content string   `json:"content"`
	Members []string `json:"members"`
	// CreatedAt and ExpiresAt are Unix seconds.
	CreatedAt int64 `json:"created_at"`
	ExpiresAt int64 `json:"expires_at"`
}

// MatchGetRPC answers the gateway with the members, content and expiry of a
// match. It is server-to-server only: a call that carries a client session is
// refused, so a player cannot read another match's member list.
//
// It refuses an unknown match, a match of another game and an expired match.
// The record is read under the requested game's collection only, so a match id
// never resolves across games.
func (h *Hooks) MatchGetRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", ErrServerOnly
	}
	if payload == "" {
		return "", ErrInvalidPayload
	}
	var req MatchGetRequest
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return "", ErrInvalidPayload
	}
	if req.MatchID == "" {
		return "", ErrMatchIDRequired
	}
	matchID := req.MatchID
	if id, ok := StripMatchPrefix(matchID); ok {
		matchID = id
	}
	if !matchIDPattern.MatchString(matchID) {
		return "", ErrMatchNotFound
	}

	game, err := gamectx.GameFromContext(ctx, req.GameID)
	if err != nil {
		if errors.Is(err, gamectx.ErrGamesConfig) {
			logger.Error("%s: invalid GAMES configuration: %v", RPCMatchGet, err)
			return "", ErrInternal
		}
		// A game outside GAMES has no matches. Answer like an unknown match so
		// the answer does not tell which games exist.
		return "", ErrMatchNotFound
	}

	var api nakamaAPI = nk
	match, _, err := readMatch(ctx, api, game, matchID)
	if err != nil {
		logger.Error("%s: %v", RPCMatchGet, err)
		return "", ErrInternal
	}
	if match == nil || match.GameID != game {
		return "", ErrMatchNotFound
	}
	if h.cfg.now().Unix() >= match.ExpiresAt {
		return "", ErrMatchExpired
	}

	members := match.Members
	if members == nil {
		members = []string{} // "members": [] rather than null
	}
	out, err := json.Marshal(MatchGetResponse{
		MatchID:   match.ID,
		GameID:    match.GameID,
		Content:   match.Content,
		Members:   members,
		CreatedAt: match.CreatedAt,
		ExpiresAt: match.ExpiresAt,
	})
	if err != nil {
		logger.Error("%s: marshal response: %v", RPCMatchGet, err)
		return "", ErrInternal
	}
	return string(out), nil
}
