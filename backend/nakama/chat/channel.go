package chat

import (
	"strings"

	"github.com/duycuong/rpg-mmo/shared/gameid"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Room names are limited to 64 bytes by this plugin's channel contract.
const maxRoomNameLength = 64

const (
	ZonePrefix  = "zone"
	PartyPrefix = "party"
)

// Kind identifies a chat room type.
type Kind int

const (
	KindZone Kind = iota
	KindParty
	KindGuild
	KindWhisper
)

func (k Kind) String() string {
	switch k {
	case KindZone:
		return ZonePrefix
	case KindParty:
		return PartyPrefix
	case KindGuild:
		return "guild"
	case KindWhisper:
		return "whisper"
	default:
		return "unknown"
	}
}

// Room is the parsed identity of a named room. ID is a map id or party id.
type Room struct {
	Kind Kind
	Game string
	ID   string
}

// ErrBadRoomName reports a room name that does not match the supported room contract.
var ErrBadRoomName = runtime.NewError("chat: invalid room name", 3)

func ZoneRoom(game, mapID string) string {
	return ZonePrefix + "." + game + "." + mapID
}

func PartyRoom(game, partyID string) string {
	return PartyPrefix + "." + game + "." + partyID
}

// ParseRoom parses zone.<game>.<map_id> and party.<game>.<party_id> names.
// The final component is kept intact by splitting only at the first two dots.
func ParseRoom(name string) (Room, error) {
	if len(name) == 0 || len(name) > maxRoomNameLength {
		return Room{}, ErrBadRoomName
	}
	prefix, remainder, ok := strings.Cut(name, ".")
	if !ok {
		return Room{}, ErrBadRoomName
	}
	game, id, ok := strings.Cut(remainder, ".")
	if !ok || !gameid.ValidGameID(game) || id == "" {
		return Room{}, ErrBadRoomName
	}

	room := Room{Game: game, ID: id}
	switch prefix {
	case ZonePrefix:
		if !gameid.ValidMapID(id) {
			return Room{}, ErrBadRoomName
		}
		room.Kind = KindZone
	case PartyPrefix:
		if !validPartyID(id) {
			return Room{}, ErrBadRoomName
		}
		room.Kind = KindParty
	default:
		return Room{}, ErrBadRoomName
	}
	return room, nil
}

func validPartyID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := range id {
		if !('0' <= id[i] && id[i] <= '9' || 'a' <= id[i] && id[i] <= 'f') {
			return false
		}
	}
	return true
}
