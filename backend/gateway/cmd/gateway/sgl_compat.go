package main

import (
	"fmt"
	"strconv"

	"github.com/duycuong/rpg-mmo/gateway/registry"
)

// Environment equivalents of --require-sgl-id and --sgl-mismatch (gateway
// DESIGN.md "SGL compatibility at EnterWorld").
const (
	EnvRequireSglID = "GATEWAY_REQUIRE_SGL_ID"
	EnvSglMismatch  = "GATEWAY_SGL_MISMATCH"
)

// sglCompatFlags is what the command line said about the SGL compatibility
// policy. requireSet distinguishes an explicit --require-sgl-id=false from an
// absent flag, so an explicit flag can override GATEWAY_REQUIRE_SGL_ID=true.
type sglCompatFlags struct {
	requireSet bool
	require    bool
	mismatch   string
}

// resolveCompatPolicy builds the SGL compatibility policy. A flag overrides its
// environment variable; both unset is the default policy (legacy clients
// admitted, mismatches refused). An unparseable value is a startup error, not a
// silent default: a gateway meant to refuse that quietly warns, or one meant to
// require ids that quietly admits legacy clients, is the failure this policy
// exists to prevent.
func resolveCompatPolicy(f sglCompatFlags, getenv func(string) string) (registry.CompatPolicy, error) {
	var p registry.CompatPolicy

	if f.requireSet {
		p.RequireSglID = f.require
	} else if raw := getenv(EnvRequireSglID); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return registry.CompatPolicy{}, fmt.Errorf("%s=%q: want a boolean", EnvRequireSglID, raw)
		}
		p.RequireSglID = v
	}

	raw, source := f.mismatch, "--sgl-mismatch"
	if raw == "" {
		raw, source = getenv(EnvSglMismatch), EnvSglMismatch
	}
	mode, err := registry.ParseCompatMode(raw)
	if err != nil {
		return registry.CompatPolicy{}, fmt.Errorf("%s: %w", source, err)
	}
	p.Mode = mode
	return p, nil
}
