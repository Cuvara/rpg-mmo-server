package analytics

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/heroiclabs/nakama-common/runtime"
)

// Drop reasons reported by Emitter.Dropped. Every key is always present.
const (
	// DropNoSink: the emitter is disabled (no Redis address or no key) or
	// already closed.
	DropNoSink = "no_sink"
	// DropQueueFull: the queue was full; the oldest queued event was dropped
	// to make room for the new one.
	DropQueueFull = "queue_full"
	// DropPublishFailed: every XADD attempt failed, or the event was still
	// queued when Close gave up.
	DropPublishFailed = "publish_failed"
	// DropEncodeFailed: the event could not be built (entropy or JSON error).
	DropEncodeFailed = "encode_failed"
)

// Drain retry policy: publishAttempts tries, with these waits in between.
const publishAttempts = 3

var publishBackoff = [publishAttempts - 1]time.Duration{50 * time.Millisecond, 100 * time.Millisecond}

// warnInterval bounds publish-failure warnings to one per interval.
const warnInterval = 30 * time.Second

// enqueueTries bounds the drop-oldest loop under producer contention. After
// that many lost races the new event itself is dropped (queue_full).
const enqueueTries = 4

// item is one encoded event waiting for the drain goroutine.
type item struct {
	eventType string
	payload   string
}

// Option configures an Emitter. The options exist for tests.
type Option func(*Emitter)

// WithWriter replaces the production RedisWriter.
func WithWriter(w Writer) Option { return func(e *Emitter) { e.writer = w } }

// WithClock replaces time.Now for occurred_at and the login UUIDv7.
func WithClock(now func() time.Time) Option { return func(e *Emitter) { e.now = now } }

// WithQueueCapacity replaces QueueCapacity. Values below 1 are ignored.
func WithQueueCapacity(n int) Option {
	return func(e *Emitter) {
		if n > 0 {
			e.capacity = n
		}
	}
}

// Emitter publishes analytics events to StreamKey, best effort.
//
// Login and Purchase never return an error, never block and never touch Redis
// on the caller's goroutine: they encode the JSON and do a non-blocking send to
// a bounded queue. A single drain goroutine performs the XADDs. See the package
// documentation for the time bounds.
type Emitter struct {
	enabled  bool
	key      []byte
	maxLen   int64
	writer   Writer
	now      func() time.Time
	capacity int
	logger   runtime.Logger

	queue   chan item
	closing chan struct{}
	done    chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc

	closed    atomic.Bool
	closeOnce sync.Once

	published     atomic.Uint64
	noSink        atomic.Uint64
	queueFull     atomic.Uint64
	publishFailed atomic.Uint64
	encodeFailed  atomic.Uint64

	lastWarn atomic.Int64 // unix nanoseconds of the last publish warning
}

// New returns an emitter for cfg. A disabled cfg gives a no-op emitter that
// counts every event as no_sink and starts no goroutine. An enabled cfg starts
// the drain goroutine; without WithWriter it uses a RedisWriter on
// cfg.RedisAddr. A nil logger discards log lines.
func New(cfg Config, logger runtime.Logger, opts ...Option) *Emitter {
	e := &Emitter{
		enabled:  cfg.Enabled(),
		maxLen:   cfg.MaxLen,
		now:      time.Now,
		capacity: QueueCapacity,
		logger:   logger,
	}
	if e.maxLen <= 0 {
		e.maxLen = DefaultMaxLen
	}
	for _, o := range opts {
		o(e)
	}
	if e.logger == nil {
		e.logger = nopLogger{}
	}
	if !e.enabled {
		return e
	}
	e.key = append([]byte(nil), cfg.PlayerKey...)
	if e.writer == nil {
		e.writer = NewRedisWriter(cfg.RedisAddr, cfg.RedisPassword)
	}
	e.queue = make(chan item, e.capacity)
	e.closing = make(chan struct{})
	e.done = make(chan struct{})
	e.ctx, e.cancel = context.WithCancel(context.Background())
	go e.run()
	return e
}

// Enabled reports whether this emitter publishes anything.
func (e *Emitter) Enabled() bool { return e.enabled }

// Login queues a login event. method is the authentication method (device or
// email); created is true for a new account. The raw userID enters only the
// pseudonym HMAC. Never blocks, never fails.
func (e *Emitter) Login(game, userID, method string, created bool) {
	if !e.accepting() {
		return
	}
	payload, err := encodeLogin(e.key, e.now(), game, userID, method, created)
	if err != nil {
		e.encodeFailed.Add(1)
		return
	}
	e.enqueue(item{eventType: TypeLogin, payload: payload})
}

// Purchase queues a purchase event for a NEW grant; callers must not call it
// for a replayed purchase. The raw userID and transactionID enter only the
// HMACs (player_id, purchase_ref, event_id). Never blocks, never fails.
func (e *Emitter) Purchase(game, userID, store, productID, bundleID, environment, transactionID string) {
	if !e.accepting() {
		return
	}
	payload, err := encodePurchase(e.key, e.now(), game, userID, store, productID, bundleID, environment, transactionID)
	if err != nil {
		e.encodeFailed.Add(1)
		return
	}
	e.enqueue(item{eventType: TypePurchase, payload: payload})
}

// accepting counts the event as no_sink and returns false when the emitter is
// disabled or closed.
func (e *Emitter) accepting() bool {
	if !e.enabled || e.closed.Load() {
		e.noSink.Add(1)
		return false
	}
	return true
}

// enqueue does a non-blocking send; when the queue is full it drops the
// oldest queued event (queue_full) and retries, so the newest is kept.
func (e *Emitter) enqueue(it item) {
	for range enqueueTries {
		select {
		case e.queue <- it:
			return
		default:
		}
		select {
		case <-e.queue:
			e.queueFull.Add(1)
		default:
		}
	}
	e.queueFull.Add(1)
}

// run is the drain goroutine.
func (e *Emitter) run() {
	defer close(e.done)
	for {
		select {
		case it := <-e.queue:
			e.publish(it)
		case <-e.closing:
			for {
				select {
				case it := <-e.queue:
					if e.ctx.Err() != nil {
						e.publishFailed.Add(1)
						continue
					}
					e.publish(it)
				default:
					return
				}
			}
		}
	}
}

// publish XADDs one event with up to publishAttempts attempts.
func (e *Emitter) publish(it item) {
	var err error
	for attempt := range publishAttempts {
		if attempt > 0 {
			t := time.NewTimer(publishBackoff[attempt-1])
			select {
			case <-t.C:
			case <-e.ctx.Done():
				t.Stop()
			}
		}
		if e.ctx.Err() != nil {
			err = e.ctx.Err()
			break
		}
		err = e.writer.XAdd(e.ctx, StreamKey, e.maxLen, it.eventType, it.payload)
		if err == nil {
			e.published.Add(1)
			return
		}
	}
	n := e.publishFailed.Add(1)
	e.warn(err, n)
}

// warn logs a publish failure at most once per warnInterval. The line carries
// the error and the drop count, never the payload or the key.
func (e *Emitter) warn(err error, failed uint64) {
	now := time.Now().UnixNano()
	last := e.lastWarn.Load()
	if last != 0 && now-last < int64(warnInterval) {
		return
	}
	if !e.lastWarn.CompareAndSwap(last, now) {
		return
	}
	e.logger.Warn("analytics: publish to %s failed after %d attempts, event dropped (publish_failed total %d): %v",
		StreamKey, publishAttempts, failed, err)
}

// Close stops accepting events, lets the drain goroutine publish what is
// queued within timeout, then cancels in-flight work and closes the writer if
// it implements io.Closer. Events still queued are counted publish_failed.
// Close returns within about timeout; later events count as no_sink. Calling
// Close more than once is safe.
func (e *Emitter) Close(timeout time.Duration) {
	e.closeOnce.Do(func() {
		e.closed.Store(true)
		if !e.enabled {
			return
		}
		close(e.closing)
		t := time.NewTimer(timeout)
		defer t.Stop()
		drained := false
		select {
		case <-e.done:
			drained = true
		case <-t.C:
		}
		e.cancel()
		if drained {
			// A producer that passed accepting() just before closed was set
			// may have enqueued after the drain returned: count it.
			for {
				select {
				case <-e.queue:
					e.publishFailed.Add(1)
					continue
				default:
				}
				break
			}
		}
		if c, ok := e.writer.(io.Closer); ok {
			_ = c.Close()
		}
	})
}

// Published returns the number of events written to Redis.
func (e *Emitter) Published() uint64 { return e.published.Load() }

// Dropped returns the drop counters by reason. All four keys are always present.
func (e *Emitter) Dropped() map[string]uint64 {
	return map[string]uint64{
		DropNoSink:        e.noSink.Load(),
		DropQueueFull:     e.queueFull.Load(),
		DropPublishFailed: e.publishFailed.Load(),
		DropEncodeFailed:  e.encodeFailed.Load(),
	}
}

// nopLogger discards everything; used when New gets a nil logger.
type nopLogger struct{}

func (nopLogger) Debug(string, ...any)                   {}
func (nopLogger) Info(string, ...any)                    {}
func (nopLogger) Warn(string, ...any)                    {}
func (nopLogger) Error(string, ...any)                   {}
func (l nopLogger) WithField(string, any) runtime.Logger { return l }
func (l nopLogger) WithFields(map[string]any) runtime.Logger {
	return l
}
func (nopLogger) Fields() map[string]any { return nil }

// Package default emitter, used by the auth and purchase hooks.
var (
	defaultEmitter atomic.Pointer[Emitter]
	noopEmitter    = New(Config{}, nil)
)

// SetDefault installs e as the package default; nil restores the no-op.
func SetDefault(e *Emitter) { defaultEmitter.Store(e) }

// Default returns the emitter set by SetDefault, or a package no-op emitter
// (counting no_sink) when none is set. Safe for concurrent use.
func Default() *Emitter {
	if e := defaultEmitter.Load(); e != nil {
		return e
	}
	return noopEmitter
}
