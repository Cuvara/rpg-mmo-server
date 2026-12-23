package analytics

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"

	"github.com/duycuong/rpg-mmo/nakama/econ"
)

// Domain-separation prefixes (ADR 0004 sections 1 and 3). Each derived value
// has its own prefix, so none of the three can be computed from another.
const (
	prefixPlayer        = "player:"
	prefixPurchaseRef   = "purchase-ref:"
	prefixPurchaseEvent = "purchase-event:"
)

// mac16 returns the first 16 bytes of HMAC-SHA256(key, msg).
func mac16(key []byte, msg string) [16]byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	var out [16]byte
	copy(out[:], m.Sum(nil))
	return out
}

// PlayerID returns the pseudonymous player id: lowercase hex of the first 16
// bytes of HMAC-SHA256(key, "player:"+userID), 32 characters. It is personal
// data in law (a pseudonym), not anonymous data.
func PlayerID(key []byte, userID string) string {
	b := mac16(key, prefixPlayer+userID)
	return hex.EncodeToString(b[:])
}

// PurchaseRef returns the purchase reference a customer deduplicates on:
// lowercase hex of the first 16 bytes of
// HMAC-SHA256(key, "purchase-ref:"+store+":"+transactionID).
func PurchaseRef(key []byte, store, transactionID string) string {
	b := mac16(key, prefixPurchaseRef+store+":"+transactionID)
	return hex.EncodeToString(b[:])
}

// PurchaseEventID returns the deterministic event_id of a purchase event: the
// first 16 bytes of HMAC-SHA256(key, "purchase-event:"+
// econ.PurchaseOperationID(store, transactionID)) with the UUID version nibble
// set to 8 and the RFC 9562 variant bits set to 10, formatted as a lowercase
// 8-4-4-4-12 UUID. A retry of the same purchase yields the same id.
func PurchaseEventID(key []byte, store, transactionID string) string {
	b := mac16(key, prefixPurchaseEvent+econ.PurchaseOperationID(store, transactionID))
	b[6] = (b[6] & 0x0f) | 0x80
	b[8] = (b[8] & 0x3f) | 0x80
	return formatUUID(b)
}

// formatUUID writes 16 bytes as a lowercase 8-4-4-4-12 UUID string.
func formatUUID(b [16]byte) string {
	var s [36]byte
	hex.Encode(s[0:8], b[0:4])
	s[8] = '-'
	hex.Encode(s[9:13], b[4:6])
	s[13] = '-'
	hex.Encode(s[14:18], b[6:8])
	s[18] = '-'
	hex.Encode(s[19:23], b[8:10])
	s[23] = '-'
	hex.Encode(s[24:36], b[10:16])
	return string(s[:])
}
