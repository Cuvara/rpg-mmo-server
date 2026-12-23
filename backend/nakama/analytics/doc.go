// Package analytics emits the Nakama side of the tenant analytics export
// (hosting-platform ADR 0004, follow-up F3): the login and purchase events.
//
// # Stream and entry
//
// Every event is one entry on the Redis stream StreamKey ("events:analytics"),
// appended with
//
//	XADD events:analytics MAXLEN ~ <maxlen> * type <type> payload <json>
//
// the same two fields as events:game. MAXLEN comes from
// ANALYTICS_STREAM_MAXLEN (DefaultMaxLen 20000), so the stream is bounded
// under Redis noeviction (ADR-4).
//
// # Envelope and personal data
//
// The payload is one JSON object: schema "cuvara.analytics-event",
// schema_version 1, event_id, type, occurred_at (RFC 3339 UTC, millisecond
// precision), game_id, player_id, then the type fields (LoginEvent,
// PurchaseEvent). player_id, purchase_ref and the purchase event_id are keyed
// HMAC-SHA256 pseudonyms over ANALYTICS_PLAYER_KEY with distinct prefixes
// (PlayerID, PurchaseRef, PurchaseEventID). The raw Nakama user id and the
// store transaction id enter only the HMACs. No IP, email, device id, username,
// display name, price or raw transaction id is ever emitted. A login event_id
// is a random UUIDv7; a purchase event_id is deterministic, so a retry of the
// same purchase carries the same id.
//
// # Never fail, bounded wait
//
// The login hook returns an error to the client when afterAuthenticate fails,
// so the emitter must never fail a login and never make it wait on Redis.
//
//   - Login and Purchase return nothing and never touch Redis on the caller's
//     goroutine. They build the JSON (two or three HMACs, one json.Marshal and,
//     for a login, 10 bytes of crypto/rand) and do a non-blocking channel send.
//     The caller therefore never waits on Redis at all; the tests assert a
//     Login returns in under 10 ms with Redis down and with Redis accepting
//     connections but never answering.
//   - When the queue (QueueCapacity, 4096 events) is full, the OLDEST queued
//     event is dropped and the new one is kept.
//   - One drain goroutine does the XADDs. Each event gets up to 3 attempts,
//     50 ms then 100 ms apart. Each attempt waits at most DialTimeout (500 ms)
//     to connect, CommandTimeout (500 ms) for AUTH on a new connection and
//     CommandTimeout (500 ms) for the XADD. So the drain gives up on one event
//     after at most 3 x 1.5 s + 150 ms = 4.65 s (3 x 500 ms + 150 ms = 1.65 s
//     on a live connection), counts it publish_failed and logs at most one
//     warning per 30 s. The log line carries the error and a count, never the
//     payload, the key or the password.
//
// Drops are counted by reason (Dropped): no_sink (disabled or closed),
// queue_full, publish_failed, encode_failed. Published counts successes.
// Delivery into Redis is best effort; ADR 0004 "Consequences" accepts the loss.
//
// # Configuration
//
// ConfigFromEnv reads REDIS_ADDR, REDIS_PASSWORD, ANALYTICS_PLAYER_KEY (64
// lowercase hex characters) and ANALYTICS_STREAM_MAXLEN from the Nakama runtime
// environment. Without REDIS_ADDR or without ANALYTICS_PLAYER_KEY the emitter is
// a no-op that counts every event as no_sink and starts no goroutine. A
// malformed key or MAXLEN is an error, so InitModule fails loudly.
//
// # Why a hand-written Redis client
//
// RedisWriter is a minimal RESP2 client (AUTH and XADD only) over net.Dialer.
// The Nakama plugin ABI lock requires every package that Nakama itself links
// to match Nakama's version exactly; a third-party Redis library would add
// such packages. This package links only the standard library, nakama-common
// (already required) and the module's own econ and shared/constants packages.
// miniredis is a test-only dependency.
package analytics
