// Package admin implements server-only economy operator and delivery RPCs.
package admin

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/character"
	"github.com/duycuong/rpg-mmo/nakama/econ"
)

// An empty StorageList owner selects all owners, so system records must use
// Nakama's explicit system UUID when listing (writes still use an empty id).
const systemUserID = "00000000-0000-0000-0000-000000000000"

func decode(payload string, request interface{}) error {
	if !strings.HasPrefix(strings.TrimSpace(payload), "{") || json.Unmarshal([]byte(payload), request) != nil {
		return econ.ErrInvalidPayload
	}
	return nil
}

func encode(value interface{}) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", econ.ErrInternal
	}
	return string(data), nil
}

func invalidField(field string) error {
	return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, field)
}

func requireUser(userID string) error {
	if strings.TrimSpace(userID) == "" {
		return invalidField("user_id")
	}
	return nil
}

func requireOperator(actor, reason string) error {
	if strings.TrimSpace(actor) == "" || len(actor) > econ.MaxActorLen {
		return invalidField("actor")
	}
	if strings.TrimSpace(reason) == "" || len(reason) > econ.MaxReasonLen {
		return invalidField("reason")
	}
	return nil
}

func listLimit(limit int) (int, error) {
	if limit < 0 || limit > econ.MaxListLimit {
		return 0, invalidField("limit")
	}
	if limit == 0 {
		return econ.DefaultListLimit, nil
	}
	return limit, nil
}

func validateEntries(entries []econ.Entry) error {
	if len(entries) == 0 {
		return invalidField("entries")
	}
	if len(entries) > econ.MaxChangesetEntries {
		return econ.Refuse(econ.CodeOutOfRange, econ.ReasonTooManyEntries, "")
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if !econ.ValidID(entry.ResourceID) {
			return invalidField("resource_id")
		}
		if seen[entry.ResourceID] {
			return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonDuplicateResource, entry.ResourceID)
		}
		seen[entry.ResourceID] = true
		if entry.Delta == 0 {
			return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonZeroDelta, entry.ResourceID)
		}
		if entry.Delta > econ.MaxDelta || entry.Delta < -econ.MaxDelta {
			return econ.Refuse(econ.CodeOutOfRange, econ.ReasonDeltaOutOfRange, entry.ResourceID)
		}
	}
	return nil
}

func equalEntries(a, b []econ.Entry) bool {
	if len(a) != len(b) {
		return false
	}
	deltas := make(map[string]int64, len(a))
	for _, entry := range a {
		deltas[entry.ResourceID] = entry.Delta
	}
	for _, entry := range b {
		if delta, ok := deltas[entry.ResourceID]; !ok || delta != entry.Delta {
			return false
		}
	}
	return true
}

func requireCharacter(ctx context.Context, nk econ.NK, game, userID, characterID string) error {
	owned, err := character.Owns(ctx, nk, game, userID, characterID)
	if err != nil {
		return econ.ErrInternal
	}
	if !owned {
		return econ.Refuse(econ.CodeNotFound, econ.ReasonUnknownCharacter, characterID)
	}
	return nil
}
