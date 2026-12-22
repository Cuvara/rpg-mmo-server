package friends

import (
	"errors"

	"github.com/heroiclabs/nakama-common/runtime"
)

// Client-visible errors. Each carries a gRPC status code that Nakama returns to the
// caller. ErrDirectFriendAPI lives in hooks.go.
var (
	// ErrUnauthenticated means the call has no session user.
	ErrUnauthenticated = runtime.NewError("unauthenticated", 16)
	// ErrInvalidPayload means the payload is not a valid JSON object or has a bad field.
	ErrInvalidPayload = runtime.NewError("invalid payload", 3)
	// ErrInvalidUserID means user_id is not a UUID.
	ErrInvalidUserID = runtime.NewError("user_id must be a UUID", 3)
	// ErrSelf means the caller targeted their own account.
	ErrSelf = runtime.NewError("cannot target yourself", 3)
	// ErrUserNotFound means the target account does not exist.
	ErrUserNotFound = runtime.NewError("user not found", 5)
	// ErrBlocked means a block in either direction forbids the interaction.
	ErrBlocked = runtime.NewError("friend interaction unavailable", 9)
	// ErrNoInvite means accept found no incoming invitation.
	ErrNoInvite = runtime.NewError("no incoming friend invitation", 9)
	// ErrFriendBusy means the pair kept changing and the retries ran out.
	ErrFriendBusy = runtime.NewError("friendship is being modified concurrently, retry", 10)
	// ErrRateLimited means the caller exceeded a per-user rate limit.
	ErrRateLimited = runtime.NewError("rate limited", 8)
	// ErrInternal hides every unexpected failure from the client.
	ErrInternal = runtime.NewError("internal error", 13)
)

// clientError maps err to a known client error, or logs it and returns ErrInternal.
func clientError(logger runtime.Logger, err error) error {
	for _, known := range []error{ErrUnauthenticated, ErrInvalidPayload, ErrInvalidUserID, ErrSelf, ErrUserNotFound, ErrBlocked, ErrNoInvite, ErrFriendBusy, ErrRateLimited, ErrInternal} {
		if errors.Is(err, known) {
			return known
		}
	}
	if logger != nil {
		logger.Error("friends operation failed: %v", err)
	}
	return ErrInternal
}
