package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/moderation"
	"github.com/duycuong/rpg-mmo/gateway/server"
)

// Moderation settings (ADR-37 decision 3). The check itself reuses NAKAMA_URL,
// NAKAMA_HTTP_KEY and NAKAMA_TLS_PIN; these three tune it.
const (
	// EnvModerationFail picks the MsgAuth fail policy when Nakama gives no
	// answer: "open" admits the login (default), "closed" refuses it.
	EnvModerationFail = "GATEWAY_MODERATION_FAIL"
	// EnvModerationPoll is the moderation event poll interval (default 5s).
	EnvModerationPoll = "GATEWAY_MODERATION_POLL"
	// EnvModerationTimeout is the per-check deadline at MsgAuth (default 1s).
	EnvModerationTimeout = "GATEWAY_MODERATION_TIMEOUT"

	moderationFailOpen   = "open"
	moderationFailClosed = "closed"
)

// moderationSettings is the parsed GATEWAY_MODERATION_* configuration.
type moderationSettings struct {
	// FailClosed refuses a login when the moderation check gets no answer.
	FailClosed bool
	// Poll is the event poll interval; always > 0.
	Poll time.Duration
	// Timeout is the per-check deadline at MsgAuth; always > 0.
	Timeout time.Duration
}

// policy converts the settings to the server's per-check policy.
func (s moderationSettings) policy() server.ModerationPolicy {
	return server.ModerationPolicy{FailClosed: s.FailClosed, Timeout: s.Timeout}
}

// clientTimeout is the HTTP timeout of the moderation client. It also serves
// the event polls, so it never drops below the client default even when the
// per-check deadline is shorter; the per-check deadline is enforced by the
// context the server passes to Banned.
func (s moderationSettings) clientTimeout() time.Duration {
	if s.Timeout > moderation.DefaultClientTimeout {
		return s.Timeout
	}
	return moderation.DefaultClientTimeout
}

// parseModerationSettings reads the GATEWAY_MODERATION_* variables. Unlike the
// allocation tuning knobs, an invalid value is an error: a typo in the fail
// policy would silently pick the opposite security posture, so the gateway
// refuses to start instead. The error names the variable and the value, never a
// secret.
func parseModerationSettings(getenv func(string) string) (moderationSettings, error) {
	s := moderationSettings{Poll: moderation.DefaultPollInterval, Timeout: server.DefaultModerationTimeout}

	switch v := strings.TrimSpace(getenv(EnvModerationFail)); strings.ToLower(v) {
	case "", moderationFailOpen:
	case moderationFailClosed:
		s.FailClosed = true
	default:
		return moderationSettings{}, fmt.Errorf("%s=%q is invalid (want %q or %q)", EnvModerationFail, v, moderationFailOpen, moderationFailClosed)
	}

	for _, d := range []struct {
		env string
		dst *time.Duration
	}{
		{EnvModerationPoll, &s.Poll},
		{EnvModerationTimeout, &s.Timeout},
	} {
		raw := strings.TrimSpace(getenv(d.env))
		if raw == "" {
			continue
		}
		v, err := time.ParseDuration(raw)
		if err != nil {
			return moderationSettings{}, fmt.Errorf("%s=%q is not a duration (for example 5s): %w", d.env, raw, err)
		}
		if v <= 0 {
			return moderationSettings{}, fmt.Errorf("%s=%q must be greater than zero", d.env, raw)
		}
		*d.dst = v
	}
	return s, nil
}
