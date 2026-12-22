package ledger

import (
	"context"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/guild"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

func TestBeforeStorageSystemCollections(t *testing.T) {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "client")
	// Do not derive this list from SystemCollections: omitting a protected
	// collection from that list must fail this regression test.
	collections := []string{"economy_catalog", "economy_receipts", "economy_state", "admin_audit", "deliveries", "purchases", "reward_receipts"}
	for _, collection := range collections {
		for _, prefix := range []string{"", "foo.", "not_allowed.", "nested.scope."} {
			name := prefix + collection
			t.Run("write/"+name, func(t *testing.T) {
				in := &api.WriteStorageObjectsRequest{Objects: []*api.WriteStorageObject{{Collection: "player"}, {Collection: name, Key: "forged", Value: `{}`}}}
				out, err := BeforeWriteStorageObjects(ctx, nil, nil, nil, in)
				if out != nil || econ.CodeOf(err) != 7 || econ.ReasonOf(err) != econ.ReasonSystemCollection || !strings.Contains(err.Error(), name) {
					t.Fatalf("out=%v err=%v", out, err)
				}
			})
			t.Run("delete/"+name, func(t *testing.T) {
				in := &api.DeleteStorageObjectsRequest{ObjectIds: []*api.DeleteStorageObjectId{{Collection: "player"}, {Collection: name, Key: "forged"}}}
				out, err := BeforeDeleteStorageObjects(ctx, nil, nil, nil, in)
				if out != nil || econ.CodeOf(err) != 7 || econ.ReasonOf(err) != econ.ReasonSystemCollection || !strings.Contains(err.Error(), name) {
					t.Fatalf("out=%v err=%v", out, err)
				}
			})
		}
	}
}

func TestBeforeStorageOrdinaryCollections(t *testing.T) {
	for _, collection := range []string{"player", "foo.player", "characters", "purchases_archive"} {
		t.Run(collection, func(t *testing.T) {
			write := &api.WriteStorageObjectsRequest{Objects: []*api.WriteStorageObject{{Collection: collection}}}
			if out, err := BeforeWriteStorageObjects(context.Background(), nil, nil, nil, write); err != nil || out != write {
				t.Fatalf("write out=%v err=%v", out, err)
			}
			delete := &api.DeleteStorageObjectsRequest{ObjectIds: []*api.DeleteStorageObjectId{{Collection: collection}}}
			if out, err := BeforeDeleteStorageObjects(context.Background(), nil, nil, nil, delete); err != nil || out != delete {
				t.Fatalf("delete out=%v err=%v", out, err)
			}
		})
	}
}

// TestBeforeStorageModerationAndGuildCollections covers ADR-37 decision 3 and
// the guild composition contract. The names are hard-coded literals, not
// derived from the moderation or guild packages: renaming a constant or
// dropping a collection from a protected list must fail this test.
func TestBeforeStorageModerationAndGuildCollections(t *testing.T) {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, "client")
	cases := []struct {
		collection string
		isGuild    bool // refused with guild.ErrGuildCollection instead of econ.Refuse
	}{
		{"moderation", false},
		{"moderation_audit", false},
		{"moderation_event", false},
		{"moderation_report", false},
		{"account_moderation", false},
		{"account_moderation_audit", false},
		{"account_moderation_event", false},
		{"guild_member", true},
		{"guild_invite", true},
	}
	verify := func(t *testing.T, refused bool, err error, name string, isGuild bool) {
		t.Helper()
		if !refused || econ.CodeOf(err) != 7 {
			t.Fatalf("refused=%v err=%v", refused, err)
		}
		if isGuild {
			if err != guild.ErrGuildCollection {
				t.Fatalf("err=%v, want guild.ErrGuildCollection", err)
			}
			return
		}
		if econ.ReasonOf(err) != econ.ReasonSystemCollection || !strings.Contains(err.Error(), name) {
			t.Fatalf("err=%v lacks reason or collection %q", err, name)
		}
	}
	for _, tc := range cases {
		for _, prefix := range []string{"", "foo.", "not_allowed.", "nested.scope."} {
			name := prefix + tc.collection
			t.Run("write/"+name, func(t *testing.T) {
				in := &api.WriteStorageObjectsRequest{Objects: []*api.WriteStorageObject{{Collection: "player"}, {Collection: name, Key: "forged", Value: `{}`}}}
				out, err := BeforeWriteStorageObjects(ctx, nil, nil, nil, in)
				verify(t, out == nil, err, name, tc.isGuild)
			})
			t.Run("delete/"+name, func(t *testing.T) {
				in := &api.DeleteStorageObjectsRequest{ObjectIds: []*api.DeleteStorageObjectId{{Collection: "player"}, {Collection: name, Key: "forged"}}}
				out, err := BeforeDeleteStorageObjects(ctx, nil, nil, nil, in)
				verify(t, out == nil, err, name, tc.isGuild)
			})
		}
	}
}

func TestBeforeStorageModerationGuildLookAlikesPass(t *testing.T) {
	for _, collection := range []string{"moderation_record", "moderation_archive", "account_moderation_archive", "guild", "guild_members", "foo.guild_members_x", "foo.moderation_record"} {
		t.Run(collection, func(t *testing.T) {
			write := &api.WriteStorageObjectsRequest{Objects: []*api.WriteStorageObject{{Collection: collection}}}
			if out, err := BeforeWriteStorageObjects(context.Background(), nil, nil, nil, write); err != nil || out != write {
				t.Fatalf("write out=%v err=%v", out, err)
			}
			del := &api.DeleteStorageObjectsRequest{ObjectIds: []*api.DeleteStorageObjectId{{Collection: collection}}}
			if out, err := BeforeDeleteStorageObjects(context.Background(), nil, nil, nil, del); err != nil || out != del {
				t.Fatalf("delete out=%v err=%v", out, err)
			}
		})
	}
}

func TestBeforeStorageNilRequests(t *testing.T) {
	if out, err := BeforeWriteStorageObjects(context.Background(), nil, nil, nil, nil); out != nil || err != nil {
		t.Fatalf("%v %v", out, err)
	}
	if out, err := BeforeDeleteStorageObjects(context.Background(), nil, nil, nil, nil); out != nil || err != nil {
		t.Fatalf("%v %v", out, err)
	}
}
