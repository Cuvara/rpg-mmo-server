package friends

import (
	"errors"
	"github.com/heroiclabs/nakama-common/runtime"
)

var (
	ErrUnauthenticated = runtime.NewError("unauthenticated", 16)
	ErrInvalidPayload  = runtime.NewError("invalid payload", 3)
	ErrInvalidUserID   = runtime.NewError("user_id must be a UUID", 3)
	ErrSelf            = runtime.NewError("cannot target yourself", 3)
	ErrUserNotFound    = runtime.NewError("user not found", 5)
	ErrBlocked         = runtime.NewError("friend interaction unavailable", 9)
	ErrNoInvite        = runtime.NewError("no incoming friend invitation", 9)
	ErrFriendBusy      = runtime.NewError("friendship is being modified concurrently, retry", 10)
	ErrRateLimited     = runtime.NewError("rate limited", 8)
	ErrInternal        = runtime.NewError("internal error", 13)
)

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
