package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Whisper names (ADR-37 decision 2, "Whisper is a game-scoped room").
//
// A client asks for "whisper.<target user id>". The join hook never lets that
// reach Nakama: it rewrites the target to "w.<h>", a room that only this plugin
// names. A client that sends a raw "w." name is refused.
const (
	// WhisperPrefix is the prefix of the name a client sends.
	WhisperPrefix = "whisper"
	// WhisperRoomPrefix is the prefix of the room name the hook builds.
	WhisperRoomPrefix = "w"
	// WhisperRoomCollection holds one system-owned record per whispering pair
	// and game, scoped with gamectx.Scoped. Its key is the room's channel id.
	WhisperRoomCollection = "whisper_room"

	// whisperHashHexDigits is the length of <h> in "w.<h>": 40 hex digits is
	// 160 bits of SHA-256, and keeps the name at 42 bytes.
	whisperHashHexDigits = 40
)

// whisperRoomRecord is the value of a whisper_room record.
type whisperRoomRecord struct {
	Users []string `json:"users"`
}

// WhisperRoomName returns "w." plus the first 40 hex digits of SHA-256 over
// "<game>|<lower user id>|<higher user id>". The two ids are ordered by
// byte-wise string comparison, so the name does not depend on who whispers
// first. The game is part of the hash, so two games never share a room, nor the
// history Nakama stores for it.
func WhisperRoomName(game, a, b string) string {
	lo, hi := a, b
	if hi < lo {
		lo, hi = hi, lo
	}
	sum := sha256.Sum256([]byte(game + "|" + lo + "|" + hi))
	return WhisperRoomPrefix + "." + hex.EncodeToString(sum[:])[:whisperHashHexDigits]
}

// ParseWhisperTarget parses the room name a client sends for a whisper,
// "whisper.<user id>". ok is false for any other name, and for a user id that is
// not a lowercase canonical UUID (the shape of a Nakama user id).
func ParseWhisperTarget(name string) (targetUserID string, ok bool) {
	rest, found := strings.CutPrefix(name, WhisperPrefix+".")
	if !found || !validUserID(rest) {
		return "", false
	}
	return rest, true
}

// isWhisperRoomLabel reports whether a decoded room label has the shape of a
// room built by WhisperRoomName.
func isWhisperRoomLabel(label string) bool {
	rest, found := strings.CutPrefix(label, WhisperRoomPrefix+".")
	if !found || len(rest) != whisperHashHexDigits {
		return false
	}
	return isLowerHex(rest)
}

// validUserID reports whether id is a lowercase canonical 8-4-4-4-12 UUID.
func validUserID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		switch i {
		case 8, 13, 18, 23:
			if id[i] != '-' {
				return false
			}
		default:
			c := id[i]
			if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
				return false
			}
		}
	}
	return true
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// whisperUsers reads the whisper_room record of a channel id. found is false
// when no record exists.
func (h *Hooks) whisperUsers(ctx context.Context, nk runtime.NakamaModule, game, channelID string) (users []string, found bool, err error) {
	collection := gamectx.Scoped(game, WhisperRoomCollection)
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: collection,
		Key:        channelID,
		UserID:     "", // system-owned
	}})
	if err != nil {
		return nil, false, fmt.Errorf("read whisper room %s: %w", channelID, err)
	}
	for _, o := range objs {
		if o.GetCollection() != collection || o.GetKey() != channelID {
			continue
		}
		var rec whisperRoomRecord
		if err := json.Unmarshal([]byte(o.GetValue()), &rec); err != nil {
			return nil, false, fmt.Errorf("corrupt whisper room record %s: %w", channelID, err)
		}
		return rec.Users, true, nil
	}
	return nil, false, nil
}

// joinWhisper handles a ChannelJoin of "whisper.<target>" (ADR-37 decision 2):
//
//  1. the target is not the caller and exists (nk.UsersGetId);
//  2. neither user blocked the other in this game (BlockReader, both directions;
//     skipped when nil);
//  3. the room name "w.<h>" and its channel id (nk.ChannelIdBuild) are built and
//     the whisper_room record is written if absent;
//  4. the envelope is returned with Target rewritten to "w.<h>".
//
// Every refusal before step 3 writes nothing. A blocked caller gets the same
// ErrChatDenied as any other refusal, so a block is not revealed.
func (h *Hooks) joinWhisper(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, s session, target string, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	if target == s.userID {
		return nil, ErrChatBadChannel
	}
	users, err := nk.UsersGetId(ctx, []string{target}, nil)
	if err != nil {
		return nil, internal(logger, "users get", err)
	}
	if len(users) == 0 {
		return nil, ErrChatDenied
	}
	if h.deps.Blocks != nil {
		for _, pair := range [2][2]string{{s.userID, target}, {target, s.userID}} {
			blocked, err := h.deps.Blocks.Blocked(ctx, nk, s.game, pair[0], pair[1])
			if err != nil {
				return nil, internal(logger, "block check", err)
			}
			if blocked {
				return nil, ErrChatDenied
			}
		}
	}
	room := WhisperRoomName(s.game, s.userID, target)
	channelID, err := nk.ChannelIdBuild(ctx, "", room, runtime.Room)
	if err != nil {
		return nil, internal(logger, "channel id build", err)
	}
	if err := h.ensureWhisperRoom(ctx, nk, s.game, channelID, s.userID, target); err != nil {
		return nil, internal(logger, "whisper room record", err)
	}
	join := in.GetChannelJoin()
	return &rtapi.Envelope{
		Cid: in.GetCid(),
		Message: &rtapi.Envelope_ChannelJoin{ChannelJoin: &rtapi.ChannelJoin{
			Target:      room,
			Type:        int32(rtapi.ChannelJoin_ROOM),
			Persistence: join.GetPersistence(),
			Hidden:      join.GetHidden(),
		}},
	}, nil
}

// ensureWhisperRoom writes the whisper_room record if it is absent. The write is
// create-only (Version "*"). Nakama reports a failed version check as a plain
// storage error that cannot be told from another failure, so after a failed
// write the record is read again: if it exists now, a concurrent join wrote it
// and the room is present; otherwise the error is real.
func (h *Hooks) ensureWhisperRoom(ctx context.Context, nk runtime.NakamaModule, game, channelID, a, b string) error {
	if _, found, err := h.whisperUsers(ctx, nk, game, channelID); err != nil {
		return err
	} else if found {
		return nil
	}
	lo, hi := a, b
	if hi < lo {
		lo, hi = hi, lo
	}
	value, _ := json.Marshal(whisperRoomRecord{Users: []string{lo, hi}}) // no unmarshalable field
	_, writeErr := nk.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection:      gamectx.Scoped(game, WhisperRoomCollection),
		Key:             channelID,
		UserID:          "", // system-owned
		Value:           string(value),
		Version:         "*",
		PermissionRead:  0,
		PermissionWrite: 0,
	}})
	if writeErr == nil {
		return nil
	}
	if _, found, err := h.whisperUsers(ctx, nk, game, channelID); err == nil && found {
		return nil // version conflict: a concurrent join created it
	}
	return fmt.Errorf("write whisper room %s: %w", channelID, writeErr)
}
