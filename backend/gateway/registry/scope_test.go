package registry

import (
	"errors"
	"reflect"
	"testing"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

func TestScopeParsing(t *testing.T) {
	for _, tt := range []struct {
		raw     string
		ids     []string
		invalid bool
	}{
		{"", nil, false}, {"  ", nil, false}, {"foo, bar,foo", []string{"foo", "bar"}, false},
		{"cuvara", []string{"cuvara"}, false}, {"foo,", nil, true}, {",foo", nil, true},
		{"Foo", nil, true}, {"bad-id", nil, true}, {"gs", nil, true}, {"x", nil, true},
	} {
		t.Run(tt.raw, func(t *testing.T) {
			scope, err := ParseScope(tt.raw)
			if errors.Is(err, ErrInvalidScope) != tt.invalid {
				t.Fatalf("ParseScope error = %v", err)
			}
			if tt.invalid {
				return
			}
			if !reflect.DeepEqual(scope.IDs(), tt.ids) || scope.Configured() != (len(tt.ids) > 0) {
				t.Fatalf("scope = %v", scope.IDs())
			}
			ids := scope.IDs()
			if len(ids) > 0 {
				ids[0] = "changed"
				if scope.IDs()[0] == "changed" {
					t.Fatal("IDs exposes internal slice")
				}
			}
		})
	}
	for _, tt := range []struct {
		ids     []string
		invalid bool
	}{
		{nil, false}, {[]string{"foo", "foo", "bar"}, false}, {[]string{""}, true}, {[]string{"bad-id"}, true},
	} {
		scope, err := NewScope(tt.ids...)
		if errors.Is(err, ErrInvalidScope) != tt.invalid {
			t.Fatalf("NewScope(%v) = %v", tt.ids, err)
		}
		if !tt.invalid && len(tt.ids) > 0 && !reflect.DeepEqual(scope.IDs(), []string{"foo", "bar"}) {
			t.Fatalf("NewScope IDs = %v", scope.IDs())
		}
	}
}

func TestScopeAllowsAndAdmits(t *testing.T) {
	foo, _ := NewScope("foo")
	both, _ := NewScope("foo", "bar")
	def, _ := NewScope(constants.DefaultGameID)
	for _, tt := range []struct {
		name              string
		scope             Scope
		requested, stored string
		allows, admits    bool
	}{
		{"unscoped legacy", Scope{}, constants.DefaultGameID, "", true, true},
		{"unscoped same game", Scope{}, "foo", "foo", true, true},
		{"unscoped mismatch", Scope{}, "foo", "bar", true, false},
		{"unscoped any game", Scope{}, "invalid-game", "", true, false},
		{"scoped same game", foo, "foo", "foo", true, true},
		{"scoped cross tenant", foo, "foo", "bar", true, false},
		{"scoped denied request", foo, "bar", "bar", false, false},
		{"scoped legacy default", def, constants.DefaultGameID, "", true, true},
		{"scoped legacy denied to other tenant", foo, "foo", "", true, false},
		{"scoped explicit default", def, constants.DefaultGameID, constants.DefaultGameID, true, true},
		{"scope list still matches requested game", both, "foo", "bar", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.scope.Allows(tt.requested); got != tt.allows {
				t.Errorf("Allows = %v", got)
			}
			if got := tt.scope.Admits(storage.ServerInfo{GameID: tt.stored}, tt.requested); got != tt.admits {
				t.Errorf("Admits = %v", got)
			}
		})
	}
}
