package guild

import (
	"context"
	"database/sql"
	"strings"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// The storage guard keeps clients out of the guild collections. A client could
// otherwise write its own guild_member record (joining a guild around the
// permission matrix), delete it (leaving without the leader rule) or forge an
// invite for itself. The records are written only by the guild RPCs, through
// the server runtime, which does not pass before-hooks.
//
// Composition contract. Nakama allows ONE before-hook per API, and the ledger
// package already owns RegisterBeforeWriteStorageObjects and
// RegisterBeforeDeleteStorageObjects for the economy system collections. This
// package therefore does not register those hooks. The wiring code (main.go)
// composes them: call CheckWriteStorageObjects / CheckDeleteStorageObjects
// first, return its error when non-nil, then run the ledger hook. The exported
// BeforeWriteStorageObjects and BeforeDeleteStorageObjects have the hook
// signature for a caller that wants to chain them as they are.

// guildCollections lists the bare names of the guild collections.
var guildCollections = []string{MemberCollection, InviteCollection}

// IsGuildCollection reports whether collection is a guild collection in any
// game scope: the bare name, or "<prefix>.<name>" for any prefix. It matches on
// the part after the last '.', so it fails closed for game ids that are not (or
// no longer) in the GAMES allow-list, like econ.IsSystemCollection.
func IsGuildCollection(collection string) bool {
	base := collection
	if i := strings.LastIndexByte(collection, '.'); i >= 0 {
		base = collection[i+1:]
	}
	for _, name := range guildCollections {
		if base == name {
			return true
		}
	}
	return false
}

// CheckWriteStorageObjects returns ErrGuildCollection when any object of the
// request targets a guild collection, and nil otherwise. A nil request is
// allowed.
func CheckWriteStorageObjects(in *api.WriteStorageObjectsRequest) error {
	for _, object := range in.GetObjects() {
		if IsGuildCollection(object.GetCollection()) {
			return ErrGuildCollection
		}
	}
	return nil
}

// CheckDeleteStorageObjects returns ErrGuildCollection when any object id of
// the request targets a guild collection, and nil otherwise. A nil request is
// allowed.
func CheckDeleteStorageObjects(in *api.DeleteStorageObjectsRequest) error {
	for _, object := range in.GetObjectIds() {
		if IsGuildCollection(object.GetCollection()) {
			return ErrGuildCollection
		}
	}
	return nil
}

// BeforeWriteStorageObjects is CheckWriteStorageObjects with the Nakama
// before-hook signature: it returns in, or (nil, ErrGuildCollection). See the
// composition contract above before registering it.
func BeforeWriteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.WriteStorageObjectsRequest) (*api.WriteStorageObjectsRequest, error) {
	if err := CheckWriteStorageObjects(in); err != nil {
		return nil, err
	}
	return in, nil
}

// BeforeDeleteStorageObjects is CheckDeleteStorageObjects with the Nakama
// before-hook signature: it returns in, or (nil, ErrGuildCollection). See the
// composition contract above before registering it.
func BeforeDeleteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.DeleteStorageObjectsRequest) (*api.DeleteStorageObjectsRequest, error) {
	if err := CheckDeleteStorageObjects(in); err != nil {
		return nil, err
	}
	return in, nil
}
