package guild

import (
	"context"
	"errors"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
)

func TestIsGuildCollection(t *testing.T) {
	tests := []struct {
		collection string
		want       bool
	}{
		{"guild_member", true},
		{"guild_invite", true},
		{"cuvara.guild_member", true},
		{"other.guild_member", true},
		{"other.guild_invite", true},
		{"unknown_game.guild_invite", true},
		{"a.b.guild_member", true},
		{"guild_members", false},
		{"xguild_member", false},
		{"guild_member.x", false},
		{"other.guild_members", false},
		{"party_member", false},
		{"economy_state", false},
		{"", false},
		{".", false},
	}
	for _, tt := range tests {
		t.Run(tt.collection, func(t *testing.T) {
			if got := IsGuildCollection(tt.collection); got != tt.want {
				t.Errorf("IsGuildCollection(%q) = %v, want %v", tt.collection, got, tt.want)
			}
		})
	}
}

func writeReq(collections ...string) *api.WriteStorageObjectsRequest {
	req := &api.WriteStorageObjectsRequest{}
	for _, c := range collections {
		req.Objects = append(req.Objects, &api.WriteStorageObject{Collection: c, Key: "k", Value: "{}"})
	}
	return req
}

func deleteReq(collections ...string) *api.DeleteStorageObjectsRequest {
	req := &api.DeleteStorageObjectsRequest{}
	for _, c := range collections {
		req.ObjectIds = append(req.ObjectIds, &api.DeleteStorageObjectId{Collection: c, Key: "k"})
	}
	return req
}

func TestCheckStorageObjects(t *testing.T) {
	tests := []struct {
		name        string
		collections []string
		refused     bool
	}{
		{"bare member", []string{"guild_member"}, true},
		{"bare invite", []string{"guild_invite"}, true},
		{"default scoped", []string{"cuvara.guild_member"}, true},
		{"other game", []string{"other.guild_member"}, true},
		{"unknown prefix", []string{"zzz.guild_invite"}, true},
		{"near miss plural", []string{"guild_members"}, false},
		{"near miss prefix", []string{"xguild_member"}, false},
		{"unrelated", []string{"profile"}, false},
		{"mixed batch, last guarded", []string{"profile", "settings", "other.guild_invite"}, true},
		{"mixed batch, first guarded", []string{"guild_member", "profile"}, true},
		{"mixed batch, none guarded", []string{"profile", "guild_members"}, false},
		{"empty batch", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check := func(label string, err error) {
				t.Helper()
				if tt.refused {
					if !errors.Is(err, ErrGuildCollection) {
						t.Errorf("%s: err = %v, want ErrGuildCollection", label, err)
					}
				} else if err != nil {
					t.Errorf("%s: err = %v, want nil", label, err)
				}
			}
			check("CheckWrite", CheckWriteStorageObjects(writeReq(tt.collections...)))
			check("CheckDelete", CheckDeleteStorageObjects(deleteReq(tt.collections...)))

			ctx := context.Background()
			wReq := writeReq(tt.collections...)
			wOut, err := BeforeWriteStorageObjects(ctx, noopLogger{}, nil, nil, wReq)
			check("BeforeWrite", err)
			if tt.refused && wOut != nil {
				t.Error("BeforeWrite returned a request with the error")
			}
			if !tt.refused && wOut != wReq {
				t.Error("BeforeWrite did not return the input request")
			}
			dReq := deleteReq(tt.collections...)
			dOut, err := BeforeDeleteStorageObjects(ctx, noopLogger{}, nil, nil, dReq)
			check("BeforeDelete", err)
			if tt.refused && dOut != nil {
				t.Error("BeforeDelete returned a request with the error")
			}
			if !tt.refused && dOut != dReq {
				t.Error("BeforeDelete did not return the input request")
			}
		})
	}
}

func TestCheckStorageObjectsNilRequest(t *testing.T) {
	if err := CheckWriteStorageObjects(nil); err != nil {
		t.Errorf("CheckWriteStorageObjects(nil) = %v, want nil", err)
	}
	if err := CheckDeleteStorageObjects(nil); err != nil {
		t.Errorf("CheckDeleteStorageObjects(nil) = %v, want nil", err)
	}
	out, err := BeforeWriteStorageObjects(context.Background(), noopLogger{}, nil, nil, nil)
	if out != nil || err != nil {
		t.Errorf("BeforeWriteStorageObjects(nil) = %v, %v, want nil, nil", out, err)
	}
	dout, err := BeforeDeleteStorageObjects(context.Background(), noopLogger{}, nil, nil, nil)
	if dout != nil || err != nil {
		t.Errorf("BeforeDeleteStorageObjects(nil) = %v, %v, want nil, nil", dout, err)
	}
}
