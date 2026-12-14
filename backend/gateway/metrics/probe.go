package metrics

import (
	"context"
	"time"
)

// RunProbe samples a dependency immediately and periodically so its health does
// not depend on HTTP readiness traffic. Each check must honour its context;
// running it inline prevents overlapping checks and orphaned goroutines.
// A non-positive interval disables the probe. A nil record discards results.
func RunProbe(ctx context.Context, interval, timeout time.Duration, check DependencyChecker, record func(error)) {
	if interval <= 0 || check == nil {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		err := check(probeCtx)
		cancel()
		// Shutdown is not a dependency outage and must not overwrite its gauge.
		if ctx.Err() != nil {
			return
		}
		if record != nil {
			record(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
