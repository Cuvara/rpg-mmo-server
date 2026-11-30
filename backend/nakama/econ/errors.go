package econ

import (
	"context"
	"errors"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// gRPC status codes the economy RPCs return (Nakama maps them to HTTP).
const (
	CodeInvalidArgument    = 3
	CodeNotFound           = 5
	CodeAlreadyExists      = 6
	CodePermissionDenied   = 7
	CodeResourceExhausted  = 8
	CodeFailedPrecondition = 9
	CodeOutOfRange         = 11
	CodeInternal           = 13
)

// Refusal reasons. Every economy refusal's message starts with one of these
// machine-readable strings, optionally followed by ": <detail>" (see
// Refuse and ReasonOf). docs/API.md lists which RPC returns which reason
// with which code.
const (
	// --- request shape (code 3 unless noted) ---

	// ReasonInvalidPayload: the payload is not the expected JSON object.
	ReasonInvalidPayload = "invalid_payload"
	// ReasonInvalidField: a field is missing, empty, too long or malformed;
	// detail is the field name.
	ReasonInvalidField = "invalid_field"
	// ReasonDuplicateResource: one changeset names a resource id twice.
	ReasonDuplicateResource = "duplicate_resource"
	// ReasonZeroDelta: an entry has delta 0.
	ReasonZeroDelta = "zero_delta"
	// ReasonTooManyEntries (code 11): more than MaxChangesetEntries entries.
	ReasonTooManyEntries = "too_many_entries"
	// ReasonDeltaOutOfRange (code 11): |delta| > MaxDelta.
	ReasonDeltaOutOfRange = "delta_out_of_range"
	// ReasonAmbiguousKills: reward_kills got both kills and kills_by_type.
	ReasonAmbiguousKills = "ambiguous_kills"
	// ReasonSessionRequired: purchase_validate called without a session.
	ReasonSessionRequired = "session_required"
	// ReasonInvalidStore: an unknown store name.
	ReasonInvalidStore = "invalid_store"
	// ReasonInvalidReceipt: the store (or the fake validator) refused the
	// receipt, or it validated to no usable transaction.
	ReasonInvalidReceipt = "invalid_receipt"

	// --- catalog validation (code 3; publish reports up to
	// MaxValidationErrors joined with "; ") ---

	ReasonInvalidSchema        = "invalid_schema"
	ReasonInvalidLocale        = "invalid_locale"
	ReasonInvalidID            = "invalid_id"
	ReasonDuplicateID          = "duplicate_id"
	ReasonMissingDefaultLocale = "missing_default_locale"
	ReasonInvalidHolder        = "invalid_holder"
	ReasonInvalidKind          = "invalid_kind"
	ReasonInvalidCap           = "invalid_cap"
	ReasonInvalidAssetRef      = "invalid_asset_ref"
	ReasonInvalidVisualKey     = "invalid_visual_key"
	ReasonInvalidUseEffect     = "invalid_use_effect"
	ReasonInvalidStackMax      = "invalid_stack_max"
	ReasonInvalidDelta         = "invalid_delta"
	ReasonUnresolvedReference  = "unresolved_reference"
	ReasonInvalidLevelCurve    = "invalid_level_curve"
	ReasonInvalidMobType       = "invalid_mob_type"
	ReasonDuplicateMobType     = "duplicate_mob_type"
	ReasonInvalidLootEntry     = "invalid_loot_entry"
	ReasonInvalidProduct       = "invalid_product"
	ReasonCatalogTooLarge      = "catalog_too_large"

	// --- state refusals (code 9) ---

	// ReasonInsufficientBalance: a balance would go below zero; detail is
	// the resource id.
	ReasonInsufficientBalance = "insufficient_balance"
	// ReasonCapExceeded: a balance would exceed its cap; detail is the
	// resource id.
	ReasonCapExceeded = "cap_exceeded"
	// ReasonUnknownResource: a resource id the current catalog does not
	// define; detail is the id.
	ReasonUnknownResource = "unknown_resource"
	// ReasonWrongHolder: the resource is held by the other store (an item
	// or character currency sent to an account path, or the reverse);
	// detail is the id.
	ReasonWrongHolder = "wrong_holder"
	// ReasonOperationIDReused: an operation or delivery id already applied
	// with different entries.
	ReasonOperationIDReused = "operation_id_reused"
	// ReasonCatalogVersionConflict: publish expected_version differs from
	// the current version.
	ReasonCatalogVersionConflict = "catalog_version_conflict"
	// ReasonResourceRemoved: publish drops a currency or item of the
	// current version; detail is the id.
	ReasonResourceRemoved = "resource_removed"
	// ReasonHolderChanged: publish changes the holder of a currency of the
	// current version; detail is the id.
	ReasonHolderChanged = "holder_changed"
	// ReasonFakePurchasesDisabled: store "fake" while EnvFakePurchases is
	// not "true".
	ReasonFakePurchasesDisabled = "fake_purchases_disabled"
	// ReasonStoreUnavailable: the store has no validator configured on this
	// server (Steam in v1 until a SteamTxnClient is wired).
	ReasonStoreUnavailable = "store_unavailable"
	// ReasonCharacterMismatch: delivery_ack names a character other than the
	// delivery's character_id.
	ReasonCharacterMismatch = "character_mismatch"

	// --- not found (code 5) ---

	ReasonUnknownCharacter = "unknown_character"
	ReasonUnknownDelivery  = "unknown_delivery"
	ReasonUnknownProduct   = "unknown_product"
	ReasonUnknownVersion   = "unknown_catalog_version"

	// --- permission (code 7) ---

	// ReasonServerOnly is the message of ErrServerOnly.
	ReasonServerOnly = "server-only rpc"
	// ReasonPurchaseOwnedByOtherUser: the store transaction was already
	// granted to another user.
	ReasonPurchaseOwnedByOtherUser = "purchase_owned_by_other_user"
	// ReasonSystemCollection: a client storage write or delete touched a
	// system collection; detail is the collection.
	ReasonSystemCollection = "system_collection"

	// --- other ---

	// ReasonRateLimited (code 8) is the message of ErrRateLimited.
	ReasonRateLimited = "rate limited"
	// ReasonInternal (code 13) is the message of ErrInternal.
	ReasonInternal = "internal error"
)

var (
	// ErrServerOnly (code 7) is returned by every server-only economy RPC
	// when the caller is a client session. Its message is the same as the
	// historical economy.ErrServerOnly, which now aliases this value.
	ErrServerOnly = runtime.NewError(ReasonServerOnly, CodePermissionDenied)
	// ErrInvalidPayload (code 3): the payload is not valid JSON for the RPC.
	ErrInvalidPayload = runtime.NewError(ReasonInvalidPayload, CodeInvalidArgument)
	// ErrSessionRequired (code 3): purchase_validate called without a
	// client session.
	ErrSessionRequired = runtime.NewError(ReasonSessionRequired, CodeInvalidArgument)
	// ErrRateLimited (code 8): a client exceeded the RPC's rate limit.
	ErrRateLimited = runtime.NewError(ReasonRateLimited, CodeResourceExhausted)
	// ErrInternal (code 13): a storage, wallet or configuration failure;
	// the cause is logged, never returned.
	ErrInternal = runtime.NewError(ReasonInternal, CodeInternal)
)

// Refuse builds a runtime error whose message is "reason" or, with a
// non-empty detail, "reason: detail".
func Refuse(code int, reason, detail string) *runtime.Error {
	msg := reason
	if detail != "" {
		msg = reason + ": " + detail
	}
	return runtime.NewError(msg, code)
}

// ReasonOf returns the reason prefix of an economy refusal (the message up
// to the first ':'), or "" when err is not a *runtime.Error.
func ReasonOf(err error) string {
	var rerr *runtime.Error
	if !errors.As(err, &rerr) {
		return ""
	}
	if i := strings.IndexByte(rerr.Message, ':'); i >= 0 {
		return rerr.Message[:i]
	}
	return rerr.Message
}

// CodeOf returns the gRPC code of a *runtime.Error, or 0.
func CodeOf(err error) int {
	var rerr *runtime.Error
	if !errors.As(err, &rerr) {
		return 0
	}
	return rerr.Code
}

// ResolveGame resolves the call's game (gamectx.GameFromContext) for an
// economy RPC: a GAMES configuration error is logged and answered with
// ErrInternal; any other error (game not allowed, mismatch) is returned as
// is.
func ResolveGame(ctx context.Context, logger runtime.Logger, payloadGameID string) (string, error) {
	game, err := gamectx.GameFromContext(ctx, payloadGameID)
	if errors.Is(err, gamectx.ErrGamesConfig) {
		logger.Error("resolve economy game: %v", err)
		return "", ErrInternal
	}
	if err != nil {
		return "", err
	}
	return game, nil
}
