package analytics

import (
	"encoding/json"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// Envelope constants (ADR 0004 section 1).
const (
	SchemaName    = "cuvara.analytics-event"
	SchemaVersion = 1
)

// Event types emitted by Nakama.
const (
	TypeLogin    = "login"
	TypePurchase = "purchase"
)

// occurredAtLayout is RFC 3339 UTC with exactly three fractional digits and a
// literal Z. Always format a UTC time with it.
const occurredAtLayout = "2006-01-02T15:04:05.000Z"

// Envelope holds the fields every analytics event carries, in wire order.
// It has no tenant_id or stack_id: the control plane adds both.
type Envelope struct {
	Schema        string `json:"schema"`
	SchemaVersion int    `json:"schema_version"`
	EventID       string `json:"event_id"`
	Type          string `json:"type"`
	OccurredAt    string `json:"occurred_at"`
	GameID        string `json:"game_id"`
	PlayerID      string `json:"player_id"`
}

// LoginEvent is the "login" event: the envelope, then method and created.
// Created is always present (no omitempty).
type LoginEvent struct {
	Envelope
	Method  string `json:"method"`
	Created bool   `json:"created"`
}

// PurchaseEvent is the "purchase" event: the envelope, then the purchase
// fields. It has no price and no raw transaction id by design (ADR 0004
// sections 1 and 3); PurchaseRef is the keyed pseudonym of the transaction.
type PurchaseEvent struct {
	Envelope
	Store       string `json:"store"`
	ProductID   string `json:"product_id"`
	BundleID    string `json:"bundle_id"`
	Environment string `json:"environment"`
	PurchaseRef string `json:"purchase_ref"`
}

// formatOccurredAt formats t as RFC 3339 UTC with millisecond precision.
func formatOccurredAt(t time.Time) string {
	return t.UTC().Format(occurredAtLayout)
}

// gameOrDefault applies ADR-33: an absent game id is the default game.
func gameOrDefault(game string) string {
	if game == "" {
		return constants.DefaultGameID
	}
	return game
}

func newEnvelope(eventType, eventID string, now time.Time, game, playerID string) Envelope {
	return Envelope{
		Schema:        SchemaName,
		SchemaVersion: SchemaVersion,
		EventID:       eventID,
		Type:          eventType,
		OccurredAt:    formatOccurredAt(now),
		GameID:        gameOrDefault(game),
		PlayerID:      playerID,
	}
}

// encodeLogin builds the JSON payload of a login event. The raw user id
// enters only the HMAC; it never reaches the payload.
func encodeLogin(key []byte, now time.Time, game, userID, method string, created bool) (string, error) {
	id, err := newUUIDv7(now)
	if err != nil {
		return "", err
	}
	ev := LoginEvent{
		Envelope: newEnvelope(TypeLogin, id, now, game, PlayerID(key, userID)),
		Method:   method,
		Created:  created,
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// encodePurchase builds the JSON payload of a purchase event. The raw user id
// and the store transaction id enter only the HMACs.
func encodePurchase(key []byte, now time.Time, game, userID, store, productID, bundleID, environment, transactionID string) (string, error) {
	ev := PurchaseEvent{
		Envelope:    newEnvelope(TypePurchase, PurchaseEventID(key, store, transactionID), now, game, PlayerID(key, userID)),
		Store:       store,
		ProductID:   productID,
		BundleID:    bundleID,
		Environment: environment,
		PurchaseRef: PurchaseRef(key, store, transactionID),
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
