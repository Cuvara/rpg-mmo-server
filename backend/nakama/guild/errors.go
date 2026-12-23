package guild

import "github.com/heroiclabs/nakama-common/runtime"

// gRPC status codes used for the client-facing runtime errors below. Nakama
// returns the code to the caller as an HTTP status, so the choice is part of
// the RPC contract: a client has to tell "you cannot do that" (never retry)
// apart from "try again" (retry).
const (
	codeInvalidArgument    = 3
	codeNotFound           = 5
	codeAlreadyExists      = 6
	codePermissionDenied   = 7
	codeResourceExhausted  = 8
	codeFailedPrecondition = 9
	codeAborted            = 10
	codeInternal           = 13
	codeUnauthenticated    = 16
)

// Client-facing errors returned by the guild RPCs and hooks.
var (
	// ErrUnauthenticated is returned when a guild RPC that acts on "the
	// caller" is called without a client session (a runtime.http_key call
	// carries no user id).
	ErrUnauthenticated = runtime.NewError("unauthenticated", codeUnauthenticated)

	// ErrInvalidPayload is returned when an RPC payload cannot be decoded.
	ErrInvalidPayload = runtime.NewError("invalid payload", codeInvalidArgument)

	// ErrInvalidName is returned when a guild name is empty, too long, holds a
	// '.' or holds a control character.
	ErrInvalidName = runtime.NewError("invalid guild name", codeInvalidArgument)

	// ErrGuildIDRequired is returned when guild_id is missing or empty.
	ErrGuildIDRequired = runtime.NewError("guild_id is required", codeInvalidArgument)

	// ErrUserIDRequired is returned when user_id is missing or empty.
	ErrUserIDRequired = runtime.NewError("user_id is required", codeInvalidArgument)

	// ErrGuildNotFound is returned when no guild exists under the id, and also
	// when the guild belongs to another game, so the existence of a guild never
	// leaks across games.
	ErrGuildNotFound = runtime.NewError("guild not found", codeNotFound)

	// ErrNotGuildMember is returned when the caller or the target is not a
	// member of the guild the call names (the cross-guild case).
	ErrNotGuildMember = runtime.NewError("not a member of this guild", codeFailedPrecondition)

	// ErrAlreadyInGuild is returned when the user is already in a guild of the
	// game. One guild per user per game.
	ErrAlreadyInGuild = runtime.NewError("already in a guild", codeFailedPrecondition)

	// ErrNameTaken is returned when a guild with the same name already exists
	// in the game.
	ErrNameTaken = runtime.NewError("guild name already taken", codeAlreadyExists)

	// ErrPermissionDenied is returned when the role matrix refuses the action
	// (see Permitted).
	ErrPermissionDenied = runtime.NewError("permission denied", codePermissionDenied)

	// ErrLastLeader is returned when the only leader tries to leave while other
	// members remain. The leader must transfer leadership first (promote an
	// officer).
	ErrLastLeader = runtime.NewError("the last leader cannot leave without transferring leadership", codeFailedPrecondition)

	// ErrNoInvite is returned by guild_accept when the caller holds no invite
	// for that guild.
	ErrNoInvite = runtime.NewError("no invite for this guild", codeNotFound)

	// ErrGuildFull is returned when an accept would take the guild over its
	// member limit.
	ErrGuildFull = runtime.NewError("guild is full", codeFailedPrecondition)

	// ErrSelfTarget is returned when a caller targets themself with invite,
	// kick, promote or demote.
	ErrSelfTarget = runtime.NewError("cannot target yourself", codeInvalidArgument)

	// ErrBusy is returned when a version check lost a race. ABORTED means a
	// concurrency conflict; unlike most errors here it is worth retrying.
	ErrBusy = runtime.NewError("guild is being modified concurrently, retry", codeAborted)

	// ErrRateLimited is returned when a caller exceeds a guild RPC rate limit.
	ErrRateLimited = runtime.NewError("rate limited", codeResourceExhausted)

	// ErrDirectGroupAPI is returned by the before-hooks for every direct client
	// call of Nakama's group API. Guilds change only through the guild RPCs.
	ErrDirectGroupAPI = runtime.NewError("direct group API is disabled, use the guild RPCs", codePermissionDenied)

	// ErrGuildCollection is returned by the storage guard when a client writes
	// or deletes an object of a guild collection. Those collections are
	// written only by the server.
	ErrGuildCollection = runtime.NewError("guild collections are server-owned", codePermissionDenied)

	// ErrInternal is returned for unexpected failures. The detail is logged,
	// not returned: storage and group error strings leak schema.
	ErrInternal = runtime.NewError("internal error", codeInternal)
)
