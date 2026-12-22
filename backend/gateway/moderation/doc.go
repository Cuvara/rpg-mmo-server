// Package moderation is the gateway's client of the Nakama moderation module
// (ADR-37 decision 3, "Enforcement on the gateway and the game server").
//
// It has two halves:
//
//   - Client calls the server-only RPCs moderation_check and moderation_events
//     over Nakama's HTTP key, on the same double-encoded JSON shape and the same
//     TLS pin rules as transfer.NakamaParty. Client.Banned satisfies
//     server.ModerationChecker, the check the gateway runs at MsgAuth.
//   - Poller follows the moderation event feed: one stream per game in the
//     gateway's scope (scope "game") and one stream for the stack-level account
//     events (scope "account"). It hands every ban and kick to a Sink
//     (*server.Gateway in production), which evicts the live sessions. An
//     account event fans out to every game of the gateway.
//
// The poller persists one cursor per stream in a CursorStore. The production
// store sits on shared/storage.SessionStore (Redis), keyed by the gateway id,
// so a gateway restarted with a stable --instance-id resumes after the last
// applied event instead of skipping what happened while it was down. A stream
// with no stored cursor starts at the newest event, never at the beginning of
// the feed: the MsgAuth check refuses a banned login after the gap (a login
// admitted fail-open is rechecked by the server package once Nakama answers),
// and replaying a year of bans on every fresh gateway would only cost Nakama
// reads.
//
// Delivery is at least once: the cursor is saved after the page is applied.
// A replayed event is harmless: for a kick the Sink evicts only logins older
// than the action (plus a grace window); for a ban it re-checks the user's
// current status and spares a newer login only when the ban was lifted; and
// the game server ignores a kick whose join-token id names no live connection.
//
// This package must not import gateway/server (and server does not import it);
// cmd/gateway wires the two together.
package moderation
