package chat

import (
	"errors"
	"strings"
	"testing"
)

func TestRoomRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		room string
		want Room
	}{
		{name: "zone", room: ZoneRoom("example1", "map_01"), want: Room{Kind: KindZone, Game: "example1", ID: "map_01"}},
		{name: "party", room: PartyRoom("example1", "0123456789abcdef0123456789abcdef"), want: Room{Kind: KindParty, Game: "example1", ID: "0123456789abcdef0123456789abcdef"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseRoom(tt.room)
			if err != nil {
				t.Fatalf("ParseRoom(%q) error = %v", tt.room, err)
			}
			if got != tt.want {
				t.Errorf("ParseRoom(%q) = %#v, want %#v", tt.room, got, tt.want)
			}
			if got.Kind.String() != tt.name {
				t.Errorf("Kind.String() = %q, want %q", got.Kind.String(), tt.name)
			}
		})
	}
}

func TestParseRoomRefusesMalformedNames(t *testing.T) {
	longName := ZoneRoom("example1", "a"+strings.Repeat("a", 63))
	tests := []struct {
		name string
		room string
	}{
		{name: "unknown prefix", room: "other.example1.map_01"},
		{name: "missing game and id", room: "zone"},
		{name: "missing id", room: "zone.example1."},
		{name: "missing delimiter", room: "zone.example1"},
		{name: "invalid game id", room: "zone.a.map_01"},
		{name: "bad map id", room: "zone.example1.bad:id"},
		{name: "extra dots", room: "zone.example1.map.01"},
		{name: "party uppercase", room: "party.example1.A123456789abcdef0123456789abcdef"},
		{name: "party wrong length", room: "party.example1.0123456789abcdef0123456789abcde"},
		{name: "party invalid character", room: "party.example1.0123456789abcdef0123456789abcde:"},
		{name: "party extra dot", room: "party.example1.0123456789abcdef0123456789abcdef.extra"},
		{name: "over length", room: longName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := ParseRoom(tt.room); !errors.Is(err, ErrBadRoomName) {
				t.Errorf("ParseRoom(%q) = %#v, %v; want ErrBadRoomName", tt.room, got, err)
			}
		})
	}
}
