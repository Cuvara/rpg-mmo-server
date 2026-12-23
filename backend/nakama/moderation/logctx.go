package moderation

import (
	"context"
	"log"

	"github.com/heroiclabs/nakama-common/runtime"
)

type loggerKey struct{}

// WithLogger returns a context whose moderation actions log through logger.
// The RPC handlers attach the RPC's runtime.Logger, so a failed native ban
// compensation reaches Nakama's own log. Without it the package falls back to
// the standard library logger.
func WithLogger(ctx context.Context, logger runtime.Logger) context.Context {
	if logger == nil {
		return ctx
	}
	return context.WithValue(ctx, loggerKey{}, logger)
}

// logf logs at error level through the attached runtime.Logger, else log.Printf.
func logf(ctx context.Context, format string, args ...any) {
	if logger, ok := ctx.Value(loggerKey{}).(runtime.Logger); ok && logger != nil {
		logger.Error(format, args...)
		return
	}
	log.Printf(format, args...)
}
