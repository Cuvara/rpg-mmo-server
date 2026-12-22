package chat

import (
	"context"
	"errors"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/runtime"
)

// PartyReader answers "is this user in that storage party" for the party chat
// room (ADR-37 decision 2). The party is the storage party of package social,
// never a Nakama realtime party. An unknown party is (false, nil); only a real
// read failure is an error.
type PartyReader interface {
	IsPartyMember(ctx context.Context, nk runtime.NakamaModule, game, partyID, userID string) (bool, error)
}

// GuildReader answers the two questions the guild channel needs. A guild is a
// Nakama group whose metadata "game" names its game (ADR-37 decision 4).
type GuildReader interface {
	// GuildGame returns the game in the group's metadata. An unknown group is
	// ("", nil): the hook refuses it the same way as a group of another game, so
	// a client cannot probe which group ids exist.
	GuildGame(ctx context.Context, nk runtime.NakamaModule, groupID string) (game string, err error)
	// IsGuildMember reports whether the user is a member of the group.
	IsGuildMember(ctx context.Context, nk runtime.NakamaModule, groupID, userID string) (bool, error)
}

// ModerationReader reports a user's mute and ban state for a game. Both scopes
// of ADR-37 decision 3 (the game record and the account record) are the
// reader's concern: banned is true when either bans the user. The 10 second
// cache of the ADR is also the reader's concern, not this package's: the hooks
// call Status on every join and send and expect it to be cheap.
type ModerationReader interface {
	Status(ctx context.Context, nk runtime.NakamaModule, game, userID string) (muted, banned bool, err error)
}

// BlockReader reports a friend-graph block in one game (ADR-37 decision 4).
// Blocked(a, b) means "a blocked b". The whisper join asks both directions.
type BlockReader interface {
	Blocked(ctx context.Context, nk runtime.NakamaModule, game, a, b string) (bool, error)
}

// MapCatalog tells the zone join whether a map id belongs to a game's content.
type MapCatalog interface {
	HasMap(ctx context.Context, game, mapID string) bool
}

// Deps is everything Register injects into the hooks.
//
// Nil handling, decided here so every caller gets the same behaviour:
//
//   - Filter and Limiter are required; New and Register fail without them.
//   - Parties nil: party room joins and party room history are refused (fail
//     closed). The party check is a security boundary, so a missing reader must
//     not mean "anyone may join any party room".
//   - Guilds nil: guild (group) joins and history are refused (fail closed), for
//     the same reason.
//   - Moderation nil: no mute or ban check is made, and a warning is logged once
//     (at Register when Logger is set, otherwise at the first hook call). This is
//     the one fail-open choice: moderation lands in a later task, and refusing
//     every send until it exists would turn chat off for no safety gain. Wire-up
//     must pass a reader before production use.
//   - Blocks nil: no block check on a whisper join.
//   - Maps nil: any well-formed map id is accepted for a zone room.
//   - Now nil: time.Now.
type Deps struct {
	Filter     *Filter
	Limiter    Limiter
	Parties    PartyReader
	Guilds     GuildReader
	Moderation ModerationReader
	Blocks     BlockReader
	Maps       MapCatalog
	Now        func() time.Time
	// Logger is optional. Register has no logger of its own, so it is used for
	// the start-up warning about a nil Moderation.
	Logger runtime.Logger
}

// socialPartyReader adapts package social to PartyReader.
type socialPartyReader struct{}

// SocialPartyReader reads membership from the storage party of package social,
// the same read party_get makes (social.GetParty plus Party.IsMember).
func SocialPartyReader() PartyReader { return socialPartyReader{} }

func (socialPartyReader) IsPartyMember(ctx context.Context, nk runtime.NakamaModule, game, partyID, userID string) (bool, error) {
	p, err := social.GetParty(ctx, nk, game, partyID)
	if err != nil {
		if errors.Is(err, social.ErrPartyNotFound) {
			return false, nil
		}
		return false, err
	}
	return p.IsMember(userID), nil
}
