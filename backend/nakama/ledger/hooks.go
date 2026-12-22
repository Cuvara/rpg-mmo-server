package ledger

import (
	"context"
	"database/sql"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/chat"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/friends"
	"github.com/duycuong/rpg-mmo/nakama/guild"
	"github.com/duycuong/rpg-mmo/nakama/matchmaking"
	"github.com/duycuong/rpg-mmo/nakama/moderation"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Nakama allows ONE before-hook per API, so the hooks in this package guard the
// collections the ADR-37 social packages and the economy write through the
// server runtime (ADR-37 decision 3, guild composition contract in package
// guild). A client can create a storage object it owns in any collection when
// none exists (permission_write 0 only blocks updates of an existing row), so
// every such collection must be refused here, in any game scope:
//
//   - economy system collections (econ.IsSystemCollection);
//   - moderation collections (moderation.IsProtectedCollection): the event
//     feed, the sweep and the status lookups trust these rows;
//   - guild collections (guild.IsGuildCollection): refused with
//     guild.ErrGuildCollection;
//   - friend edges (friends.FriendCollection), matchmaker tickets and match
//     records (matchmaking.TicketCollection, matchmaking.MatchCollection),
//     whisper rooms (chat.WhisperRoomCollection), party records and party
//     membership (social.PartyCollection, social.MembershipCollection).
//
// NOT guarded, on purpose: the character ("characters") and auth ("player")
// collections, which predate ADR-37 and are client-writable.
//
// Every refusal except the guild one uses econ.Refuse with code
// PermissionDenied and ReasonSystemCollection, so the error carries the
// collection name.

// socialCollections lists the base names of the ADR-37 social collections. The
// names come from the owning packages; none of them imports ledger, so there
// is no import cycle.
var socialCollections = []string{
	friends.FriendCollection,
	matchmaking.TicketCollection,
	matchmaking.MatchCollection,
	chat.WhisperRoomCollection,
	social.PartyCollection,
	social.MembershipCollection,
}

// isSocialCollection reports whether collection, in any game scope (the base
// name after the last '.'), is one of socialCollections.
func isSocialCollection(collection string) bool {
	base := collection
	if i := strings.LastIndexByte(collection, '.'); i >= 0 {
		base = collection[i+1:]
	}
	for _, name := range socialCollections {
		if base == name {
			return true
		}
	}
	return false
}

// refuseCollection returns the refusal for a collection a client must not
// touch, or nil when the collection is ordinary.
func refuseCollection(collection string) error {
	if econ.IsSystemCollection(collection) || moderation.IsProtectedCollection(collection) || isSocialCollection(collection) {
		return econ.Refuse(econ.CodePermissionDenied, econ.ReasonSystemCollection, collection)
	}
	if guild.IsGuildCollection(collection) {
		return guild.ErrGuildCollection
	}
	return nil
}

// BeforeWriteStorageObjects rejects every client attempt to create or change
// an economy system, moderation, guild or social collection in any game scope. Runtime
// server writes bypass hooks.
func BeforeWriteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.WriteStorageObjectsRequest) (*api.WriteStorageObjectsRequest, error) {
	for _, object := range in.GetObjects() {
		if err := refuseCollection(object.GetCollection()); err != nil {
			return nil, err
		}
	}
	return in, nil
}

// BeforeDeleteStorageObjects protects the same collections against deletion.
func BeforeDeleteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.DeleteStorageObjectsRequest) (*api.DeleteStorageObjectsRequest, error) {
	for _, object := range in.GetObjectIds() {
		if err := refuseCollection(object.GetCollection()); err != nil {
			return nil, err
		}
	}
	return in, nil
}
