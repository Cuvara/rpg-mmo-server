package moderation

import (
	"errors"
	"fmt"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/runtime"
)

var (
	ErrServerOnly       = econ.ErrServerOnly
	ErrInvalidPayload   = runtime.NewError("invalid moderation payload", 3)
	ErrInvalidArgument  = runtime.NewError("invalid moderation argument", 3)
	ErrNotFound         = runtime.NewError("moderation object not found", 5)
	ErrPermissionDenied = runtime.NewError("moderation permission denied", 7)
	ErrRateLimited      = runtime.NewError("rate limited", 8)
	ErrAborted          = runtime.NewError("moderation version conflict", 10)
	ErrInternal         = runtime.NewError("internal error", 13)
	ErrUnauthenticated  = runtime.NewError("session required", 16)
)

func invalidArgument(field string) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, field)
}

func storageError(operation string, err error) error {
	if errors.Is(err, runtime.ErrStorageRejectedVersion) {
		return fmt.Errorf("%w: %s: %w", ErrAborted, operation, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrInternal, operation, err)
}
