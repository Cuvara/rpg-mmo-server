package main

import (
	"context"
	"sync"
	"time"
)

// pacer spaces events at least interval apart (a token bucket with a burst of
// one). Every connection and session the probe opens waits on one, which is the
// mechanism behind "this is not a DoS tool": the open rate is bounded no matter
// how many cases are selected.
type pacer struct {
	interval time.Duration
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error

	mu   sync.Mutex
	next time.Time
}

// newPacer returns a pacer admitting perMinute events per minute.
func newPacer(perMinute float64) *pacer {
	return &pacer{
		interval: time.Duration(float64(time.Minute) / perMinute),
		now:      time.Now,
		sleep:    sleepCtx,
	}
}

// Wait blocks until the next event is admitted, or ctx ends.
func (p *pacer) Wait(ctx context.Context) error {
	p.mu.Lock()
	now := p.now()
	at := p.next
	if at.Before(now) {
		at = now
	}
	p.next = at.Add(p.interval)
	p.mu.Unlock()
	if d := at.Sub(now); d > 0 {
		return p.sleep(ctx, d)
	}
	return ctx.Err()
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
