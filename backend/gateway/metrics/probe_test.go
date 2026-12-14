package metrics

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func awaitProbe[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(time.Second):
		t.Fatal("probe did not make progress")
		var zero T
		return zero
	}
}

func startTestProbe(t *testing.T, ctx context.Context, cancel context.CancelFunc, interval, timeout time.Duration, check DependencyChecker, record func(error)) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunProbe(ctx, interval, timeout, check, record)
	}()
	t.Cleanup(func() {
		cancel()
		awaitProbe(t, done)
	})
	return done
}

func TestRunProbeSamples(t *testing.T) {
	down := errors.New("redis unavailable")
	for _, tc := range []struct {
		name     string
		interval time.Duration
		results  []error
	}{
		{name: "immediate without waiting for interval", interval: time.Hour, results: []error{nil}},
		{name: "outage recovery and subsequent outage", interval: 10 * time.Millisecond, results: []error{down, nil, down}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			recorded := make(chan error, len(tc.results))
			var calls atomic.Int32
			done := startTestProbe(t, ctx, cancel, tc.interval, time.Second, func(context.Context) error {
				i := int(calls.Add(1)) - 1
				if i >= len(tc.results) {
					return errors.New("unexpected extra probe")
				}
				return tc.results[i]
			}, func(err error) {
				recorded <- err
				if int(calls.Load()) == len(tc.results) {
					cancel()
				}
			})
			for i, want := range tc.results {
				if got := awaitProbe(t, recorded); !errors.Is(got, want) {
					t.Fatalf("sample %d = %v, want %v", i, got, want)
				}
			}
			awaitProbe(t, done)
			if got := int(calls.Load()); got != len(tc.results) {
				t.Fatalf("calls after cancellation = %d, want %d", got, len(tc.results))
			}
		})
	}
}

func TestRunProbeTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	recorded := make(chan error, 2)
	contexts := make(chan context.Context, 2)
	done := startTestProbe(t, ctx, cancel, 10*time.Millisecond, 5*time.Millisecond, func(ctx context.Context) error {
		contexts <- ctx
		<-ctx.Done()
		return ctx.Err()
	}, func(err error) {
		recorded <- err
		if len(recorded) == 2 {
			cancel()
		}
	})
	// Consume contexts first so the callback can cancel deterministically after
	// two results, without sharing an unsynchronised counter with the test.
	first, second := awaitProbe(t, contexts), awaitProbe(t, contexts)
	awaitProbe(t, done)
	for i := 0; i < 2; i++ {
		if err := awaitProbe(t, recorded); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("sample %d = %v, want deadline exceeded", i, err)
		}
	}
	if first == second {
		t.Fatal("probe reused a context across runs")
	}
	if ctx.Err() != context.Canceled {
		t.Fatal("parent context expired instead of being cancelled by the recorder")
	}
}

func TestRunProbeCancellation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		inFlight  bool
		nilRecord bool
	}{
		{name: "already cancelled"},
		{name: "cancel in flight", inFlight: true},
		{name: "nil recorder", inFlight: true, nilRecord: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			started := make(chan struct{}, 1)
			var calls, records atomic.Int32
			if !tc.inFlight {
				cancel()
			}
			var record func(error)
			if !tc.nilRecord {
				record = func(error) { records.Add(1) }
			}
			done := startTestProbe(t, ctx, cancel, 10*time.Millisecond, time.Hour, func(ctx context.Context) error {
				calls.Add(1)
				started <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			}, record)
			if tc.inFlight {
				awaitProbe(t, started)
				cancel()
			}
			awaitProbe(t, done)
			want := int32(0)
			if tc.inFlight {
				want = 1
			}
			if got := calls.Load(); got != want {
				t.Fatalf("calls after stop = %d, want %d", got, want)
			}
			if got := records.Load(); got != 0 {
				t.Fatalf("shutdown recorded %d dependency failures", got)
			}
		})
	}
}

func TestRunProbeNilRecord(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	second := make(chan struct{}, 1)
	var calls atomic.Int32
	done := startTestProbe(t, ctx, cancel, 10*time.Millisecond, time.Second, func(context.Context) error {
		if calls.Add(1) == 2 {
			second <- struct{}{}
		}
		return nil
	}, nil)
	awaitProbe(t, second)
	cancel()
	awaitProbe(t, done)
}

func TestRunProbeRedisGaugeWithoutReadiness(t *testing.T) {
	registry := prometheus.NewRegistry()
	met := New(registry)
	ctx, cancel := context.WithCancel(context.Background())
	done := startTestProbe(t, ctx, cancel, time.Hour, time.Second, func(context.Context) error {
		return nil
	}, func(err error) {
		met.SetRedisUp(err == nil)
		cancel()
	})
	awaitProbe(t, done)
	// No HTTP handler or /readyz request is involved in populating the registry.
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() == "gateway_redis_up" {
			if got := family.Metric[0].GetGauge().GetValue(); got != 1 {
				t.Fatalf("gateway_redis_up = %v, want 1 without readiness traffic", got)
			}
			return
		}
	}
	t.Fatal("gateway_redis_up missing from registry")
}
