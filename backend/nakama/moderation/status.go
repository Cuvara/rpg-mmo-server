package moderation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

func readRequests(game, userID string, withGame, withAccount bool) []*runtime.StorageRead {
	var reads []*runtime.StorageRead
	if withGame {
		reads = append(reads, &runtime.StorageRead{Collection: Collection(game, RecordCollection), Key: RecordKey, UserID: userID})
	}
	if withAccount {
		reads = append(reads, &runtime.StorageRead{Collection: AccountRecordCollection, Key: RecordKey, UserID: userID})
	}
	return reads
}

// Records is the raw state of one user: the game record for one game and the
// account record. A nil record means none exists. The versions are the storage
// versions for version-checked writes ("*" when the record does not exist).
type Records struct {
	Game           *GameRecord
	GameVersion    string
	Account        *AccountRecord
	AccountVersion string
}

// LoadRecords reads both scopes in one StorageRead. A read or decode failure is
// an error: callers must refuse access rather than assume there is no ban.
func LoadRecords(ctx context.Context, r Reader, game, userID string) (Records, error) {
	return loadRecords(ctx, r, game, userID, true, true)
}

func loadRecords(ctx context.Context, r Reader, game, userID string, withGame, withAccount bool) (Records, error) {
	out := Records{GameVersion: "*", AccountVersion: "*"}
	if strings.TrimSpace(userID) == "" {
		return out, invalidArgument("user_id")
	}
	objects, err := r.StorageRead(ctx, readRequests(game, userID, withGame, withAccount))
	if err != nil {
		return out, storageError("read moderation records", err)
	}
	gameCollection := Collection(game, RecordCollection)
	for _, object := range objects {
		if object == nil || object.Version == "" || object.Key != RecordKey {
			return out, fmt.Errorf("%w: invalid moderation storage response", ErrInternal)
		}
		if object.UserId != "" && object.UserId != userID {
			return out, fmt.Errorf("%w: moderation record owner mismatch", ErrInternal)
		}
		switch object.Collection {
		case gameCollection:
			rec, err := decodeGame(object)
			if err != nil {
				return out, err
			}
			out.Game, out.GameVersion = rec, object.Version
		case AccountRecordCollection:
			rec, err := decodeAccount(object)
			if err != nil {
				return out, err
			}
			out.Account, out.AccountVersion = rec, object.Version
		default:
			return out, fmt.Errorf("%w: unexpected moderation collection", ErrInternal)
		}
	}
	return out, nil
}

func decodeGame(object *api.StorageObject) (*GameRecord, error) {
	var rec *GameRecord
	if err := json.Unmarshal([]byte(object.Value), &rec); err != nil {
		return nil, storageError("decode moderation record", err)
	}
	if rec == nil || rec.BanUntil < 0 || rec.MuteUntil < 0 {
		return nil, fmt.Errorf("%w: invalid moderation record", ErrInternal)
	}
	return rec, nil
}

func decodeAccount(object *api.StorageObject) (*AccountRecord, error) {
	var rec *AccountRecord
	if err := json.Unmarshal([]byte(object.Value), &rec); err != nil {
		return nil, storageError("decode account moderation record", err)
	}
	if rec == nil || rec.BanUntil < 0 || (rec.NativeBan && rec.BanUntil == 0) {
		return nil, fmt.Errorf("%w: invalid account moderation record", ErrInternal)
	}
	return rec, nil
}

// LoadGameRecord reads only the game record (nil when absent) and its version.
func LoadGameRecord(ctx context.Context, r Reader, game, userID string) (*GameRecord, string, error) {
	recs, err := loadRecords(ctx, r, game, userID, true, false)
	return recs.Game, recs.GameVersion, err
}

// LoadAccountRecord reads only the account record (nil when absent) and its version.
func LoadAccountRecord(ctx context.Context, r Reader, userID string) (*AccountRecord, string, error) {
	recs, err := loadRecords(ctx, r, "", userID, false, true)
	return recs.Account, recs.AccountVersion, err
}

// GetStatus reads fresh storage: the game record for game and the account
// record. Missing records are unrestricted. On error it returns a Status with
// Banned and Muted set, a fail-closed guard for callers that ignore the error.
func GetStatus(ctx context.Context, r Reader, game, userID string, at time.Time) (Status, error) {
	recs, err := LoadRecords(ctx, r, game, userID)
	if err != nil {
		return Status{Banned: true, Muted: true}, err
	}
	return recs.status(at), nil
}

func (recs Records) status(at time.Time) Status {
	var gameBan, accountBan, mute int64
	if recs.Game != nil {
		gameBan, mute = recs.Game.BanUntil, recs.Game.MuteUntil
	}
	if recs.Account != nil {
		accountBan = recs.Account.BanUntil
	}
	return newStatus(gameBan, accountBan, mute, at)
}

// IsBanned checks fresh storage at the current time: true when the game ban for
// game or the account ban is active. Errors fail closed (true plus the error).
func IsBanned(ctx context.Context, r Reader, game, userID string) (bool, error) {
	status, err := GetStatus(ctx, r, game, userID, now())
	return status.Banned, err
}

// IsMuted checks fresh storage at the current time: true when the game mute is
// active. Errors fail closed. Chat must also refuse a banned user (IsBanned).
func IsMuted(ctx context.Context, r Reader, game, userID string) (bool, error) {
	status, err := GetStatus(ctx, r, game, userID, now())
	return status.Muted, err
}
