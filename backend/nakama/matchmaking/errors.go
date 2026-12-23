package matchmaking

import "github.com/heroiclabs/nakama-common/runtime"

// gRPC status codes used for the client-facing runtime errors below. Nakama
// returns the code to the caller as an HTTP status for an RPC and as an error
// message for a realtime hook, so the choice is part of the contract: a client
// has to tell "you cannot do that" (never retry) from "try again" (retry).
const (
	codeInvalidArgument    = 3
	codeNotFound           = 5
	codePermissionDenied   = 7
	codeFailedPrecondition = 9
	codeInternal           = 13
	codeUnauthenticated    = 16
)

// Client-facing errors returned by the matchmaker hooks and by match_get.
var (
	// ErrUnauthenticated is returned when a hook or RPC that acts on "the
	// caller" runs without a client session.
	ErrUnauthenticated = runtime.NewError("unauthenticated", codeUnauthenticated)

	// ErrInvalidPayload is returned when an RPC payload or a realtime
	// envelope cannot be decoded.
	ErrInvalidPayload = runtime.NewError("invalid payload", codeInvalidArgument)

	// ErrMatchIDRequired is returned when match_id is missing or empty.
	ErrMatchIDRequired = runtime.NewError("match_id is required", codeInvalidArgument)

	// ErrUnknownContent is returned when the requested content id is not
	// configured for the caller's game. With no configured content every
	// ticket is refused with this error.
	ErrUnknownContent = runtime.NewError("unknown content", codeInvalidArgument)

	// ErrNotPartyLeader is returned when a member of a party that is not its
	// leader tries to queue. One ticket stands for the whole party, so only the
	// leader may hold it.
	ErrNotPartyLeader = runtime.NewError("only the party leader can queue", codeFailedPrecondition)

	// ErrPartyTooLarge is returned when the party already fills the content's
	// player cap. Such a party enters the instance directly with its storage
	// party id and has no one to queue for.
	ErrPartyTooLarge = runtime.NewError("party already fills the content", codeFailedPrecondition)

	// ErrBanned is returned when the caller is banned from the game.
	ErrBanned = runtime.NewError("banned", codePermissionDenied)

	// ErrTicketNotOwned is returned when a caller cancels a ticket that is not
	// theirs.
	ErrTicketNotOwned = runtime.NewError("ticket not owned by caller", codePermissionDenied)

	// ErrMatchNotFound is returned by match_get for an unknown match id.
	ErrMatchNotFound = runtime.NewError("match not found", codeNotFound)

	// ErrMatchExpired is returned by match_get when the match record is past
	// its expires_at: the window to enter the instance has closed.
	ErrMatchExpired = runtime.NewError("match expired", codeFailedPrecondition)

	// ErrServerOnly is returned when a client session calls a server-to-server
	// RPC (match_get). The gateway calls it over runtime.http_key.
	ErrServerOnly = runtime.NewError("server-to-server only", codePermissionDenied)

	// ErrInternal is returned for unexpected storage failures. The detail is
	// logged, not returned: storage error strings leak schema.
	ErrInternal = runtime.NewError("internal error", codeInternal)
)
