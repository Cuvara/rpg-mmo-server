package guild

import (
	"context"
	"errors"

	"github.com/heroiclabs/nakama-common/runtime"
)

// IsGuildMember reports whether userID is a member (leader, officer or member)
// of guild guildID of game. It is the membership check the chat package makes
// before it lets a user join a guild channel.
//
// It returns false, nil when guildID or userID is empty, when the group does
// not exist, when the group belongs to another game (getGuild answers both as
// ErrGuildNotFound, so existence never leaks across games), and when the user
// is absent or only has a JOIN_REQUEST. Storage and runtime failures are
// returned wrapped, and the boolean is false with them: a caller must treat an
// error as "not a member".
func IsGuildMember(ctx context.Context, nk runtime.NakamaModule, game, userID, guildID string) (bool, error) {
	return isGuildMember(ctx, nk, game, userID, guildID)
}

func isGuildMember(ctx context.Context, nk groupNK, game, userID, guildID string) (bool, error) {
	if guildID == "" || userID == "" {
		return false, nil
	}
	if _, err := getGuild(ctx, nk, game, guildID); err != nil {
		if errors.Is(err, ErrGuildNotFound) {
			return false, nil
		}
		return false, err
	}
	_, ok, err := memberRole(ctx, nk, guildID, userID)
	if err != nil {
		return false, err
	}
	return ok, nil
}

// MemberChecker adapts a Nakama module to the guild membership check, so the
// chat package can depend on a one-method interface instead of the module.
type MemberChecker struct {
	NK runtime.NakamaModule
}

// IsGuildMember reports whether userID is a member of guild guildID of game.
// See the package-level IsGuildMember.
func (c MemberChecker) IsGuildMember(ctx context.Context, game, userID, guildID string) (bool, error) {
	return IsGuildMember(ctx, c.NK, game, userID, guildID)
}
