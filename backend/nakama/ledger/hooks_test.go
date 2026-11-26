package ledger

import (
	"context"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/econ"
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

func TestBeforeStorageNilRequests(t *testing.T) {
	if out, err := BeforeWriteStorageObjects(context.Background(), nil, nil, nil, nil); out != nil || err != nil {
		t.Fatalf("%v %v", out, err)
	}
	if out, err := BeforeDeleteStorageObjects(context.Background(), nil, nil, nil, nil); out != nil || err != nil {
		t.Fatalf("%v %v", out, err)
	}
}
