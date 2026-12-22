package main

import (
	"testing"

	"github.com/duycuong/rpg-mmo/gateway/registry"
)

func TestResolveCompatPolicy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		flags   sglCompatFlags
		env     map[string]string
		want    registry.CompatPolicy
		wantErr bool
	}{
		{name: "defaults", want: registry.CompatPolicy{Mode: registry.CompatRefuse}},
		{name: "require flag", flags: sglCompatFlags{requireSet: true, require: true},
			want: registry.CompatPolicy{RequireSglID: true, Mode: registry.CompatRefuse}},
		{name: "require env", env: map[string]string{EnvRequireSglID: "true"},
			want: registry.CompatPolicy{RequireSglID: true, Mode: registry.CompatRefuse}},
		{name: "require env 1", env: map[string]string{EnvRequireSglID: "1"},
			want: registry.CompatPolicy{RequireSglID: true, Mode: registry.CompatRefuse}},
		{name: "explicit false flag overrides true env", flags: sglCompatFlags{requireSet: true, require: false},
			env:  map[string]string{EnvRequireSglID: "true"},
			want: registry.CompatPolicy{Mode: registry.CompatRefuse}},
		{name: "invalid require env", env: map[string]string{EnvRequireSglID: "yes please"}, wantErr: true},
		{name: "warn flag", flags: sglCompatFlags{mismatch: "warn"},
			want: registry.CompatPolicy{Mode: registry.CompatWarn}},
		{name: "warn env", env: map[string]string{EnvSglMismatch: "warn"},
			want: registry.CompatPolicy{Mode: registry.CompatWarn}},
		{name: "refuse flag overrides warn env", flags: sglCompatFlags{mismatch: "refuse"},
			env:  map[string]string{EnvSglMismatch: "warn"},
			want: registry.CompatPolicy{Mode: registry.CompatRefuse}},
		{name: "invalid mode flag", flags: sglCompatFlags{mismatch: "Warn"}, wantErr: true},
		{name: "invalid mode env", env: map[string]string{EnvSglMismatch: "ignore"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveCompatPolicy(tc.flags, func(k string) string { return tc.env[k] })
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveCompatPolicy = %+v, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveCompatPolicy: %v", err)
			}
			if got != tc.want {
				t.Fatalf("resolveCompatPolicy = %+v, want %+v", got, tc.want)
			}
		})
	}
}
