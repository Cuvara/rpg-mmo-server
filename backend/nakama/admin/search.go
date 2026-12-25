package admin

import (
	"context"
	"database/sql"
	"regexp"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/character"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// searchNK is econ.NK plus the two user lookups admin_player_search needs.
// runtime.NakamaModule satisfies it; tests use a fake.
type searchNK interface {
	econ.NK
	UsersGetId(ctx context.Context, userIDs []string, facebookIDs []string) ([]*api.User, error)
	UsersGetUsername(ctx context.Context, usernames []string) ([]*api.User, error)
}

var _ searchNK = runtime.NakamaModule(nil)

// canonicalUUID matches the textual form Nakama user ids have. UsersGetId
// fails on anything else, so other queries are looked up by username only.
var canonicalUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// PlayerSearchRPC finds players by exact user id or exact username and
// returns each one's roster in the requested game. Server-only.
func PlayerSearchRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return playerSearchCore(ctx, logger, nk, payload)
}

func playerSearchCore(ctx context.Context, logger runtime.Logger, nk searchNK, payload string) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.PlayerSearchRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	query := strings.TrimSpace(req.Query)
	if query == "" || len(query) > econ.MaxPlayerSearchQueryLen {
		return "", invalidField("query")
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}

	var users []*api.User
	if canonicalUUID.MatchString(query) {
		byID, err := nk.UsersGetId(ctx, []string{query}, nil)
		if err != nil {
			return "", econ.ErrInternal
		}
		users = append(users, byID...)
	}
	byName, err := nk.UsersGetUsername(ctx, []string{query})
	if err != nil {
		return "", econ.ErrInternal
	}
	users = append(users, byName...)

	response := econ.PlayerSearchResponse{Players: []econ.PlayerSummary{}}
	seen := make(map[string]bool, len(users))
	for _, user := range users {
		if user == nil || seen[user.GetId()] {
			continue
		}
		seen[user.GetId()] = true
		roster, err := character.List(ctx, nk, game, user.GetId())
		if err != nil {
			return "", econ.ErrInternal
		}
		summary := econ.PlayerSummary{
			UserID:      user.GetId(),
			Username:    user.GetUsername(),
			DisplayName: user.GetDisplayName(),
			CreateTime:  user.GetCreateTime().GetSeconds(),
			Online:      user.GetOnline(),
			Characters:  make([]econ.PlayerCharacter, 0, len(roster)),
		}
		for _, c := range roster {
			summary.Characters = append(summary.Characters,
				econ.PlayerCharacter{CharacterID: c.ID, Name: c.Name, Slot: c.Slot})
		}
		response.Players = append(response.Players, summary)
	}
	return encode(response)
}
