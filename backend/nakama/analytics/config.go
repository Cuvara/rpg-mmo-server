package analytics

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// Environment variable names read from the Nakama runtime environment
// (runtime.RUNTIME_CTX_ENV). f4-tenant wires them into the tenant compose files.
const (
	// EnvRedisAddr is the host:port of the tenant Redis. Absent means the
	// emitter is disabled.
	EnvRedisAddr = "REDIS_ADDR"
	// EnvRedisPassword is the Redis AUTH password. Optional.
	EnvRedisPassword = "REDIS_PASSWORD"
	// EnvPlayerKey is the per-tenant pseudonym key: exactly 64 lowercase hex
	// characters (32 bytes). Absent means the emitter is disabled.
	EnvPlayerKey = "ANALYTICS_PLAYER_KEY"
	// EnvStreamMaxLen is the approximate MAXLEN of the stream. Optional,
	// an integer in [MinMaxLen, MaxMaxLen]; DefaultMaxLen when absent.
	EnvStreamMaxLen = "ANALYTICS_STREAM_MAXLEN"
)

// StreamKey is the Redis stream every analytics event is appended to
// ("events:analytics", ADR 0004 section 1).
const StreamKey = constants.EventStreamPrefix + "analytics"

const (
	// DefaultMaxLen is the MAXLEN ~ used when EnvStreamMaxLen is absent.
	DefaultMaxLen int64 = 20000
	// MinMaxLen and MaxMaxLen bound an explicit EnvStreamMaxLen.
	MinMaxLen int64 = 1000
	MaxMaxLen int64 = 1000000
	// QueueCapacity is the size of the in-process event queue. When it is
	// full the oldest queued event is dropped (counted as queue_full).
	QueueCapacity = 4096
)

// playerKeyLen is the decoded length of ANALYTICS_PLAYER_KEY in bytes.
const playerKeyLen = 32

// Config is the emitter configuration. Build it with ConfigFromEnv.
type Config struct {
	RedisAddr     string
	RedisPassword string
	PlayerKey     []byte
	MaxLen        int64
}

// Enabled reports whether events are published: a Redis address and a
// 32-byte player key are both set.
func (c Config) Enabled() bool {
	return c.RedisAddr != "" && len(c.PlayerKey) == playerKeyLen
}

// String redacts the password and the key so a Config printed with %v or %s
// never leaks a secret into a log line.
func (c Config) String() string {
	return fmt.Sprintf("analytics.Config{RedisAddr:%q, RedisPassword:%s, PlayerKey:%s, MaxLen:%d}",
		c.RedisAddr, redacted(c.RedisPassword != ""), redacted(len(c.PlayerKey) > 0), c.MaxLen)
}

// GoString applies the same redaction to %#v.
func (c Config) GoString() string { return c.String() }

func redacted(set bool) string {
	if set {
		return "[set]"
	}
	return "[unset]"
}

// ConfigFromEnv reads the emitter configuration from the Nakama runtime
// environment.
//
// An absent (empty) Redis address or an absent player key gives a valid,
// disabled Config (Enabled() is false): the emitter is then a no-op that
// counts every event as no_sink. A key that is present but is not exactly 64
// lowercase hex characters, or a MAXLEN that is present but is not an integer
// in [MinMaxLen, MaxMaxLen], is an error so that InitModule fails loudly on a
// misconfigured stack. No error text ever contains the key.
func ConfigFromEnv(env map[string]string) (Config, error) {
	cfg := Config{
		RedisAddr:     strings.TrimSpace(env[EnvRedisAddr]),
		RedisPassword: env[EnvRedisPassword],
		MaxLen:        DefaultMaxLen,
	}

	if raw := env[EnvPlayerKey]; raw != "" {
		key, err := parsePlayerKey(raw)
		if err != nil {
			return Config{}, err
		}
		cfg.PlayerKey = key
	}

	if raw := strings.TrimSpace(env[EnvStreamMaxLen]); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < MinMaxLen || n > MaxMaxLen {
			return Config{}, fmt.Errorf("analytics: %s must be an integer in [%d, %d], got %q",
				EnvStreamMaxLen, MinMaxLen, MaxMaxLen, raw)
		}
		cfg.MaxLen = n
	}

	return cfg, nil
}

// parsePlayerKey decodes a 64-character lowercase hex key. The error names
// only the variable and the length, never the value.
func parsePlayerKey(raw string) ([]byte, error) {
	if len(raw) != 2*playerKeyLen {
		return nil, fmt.Errorf("analytics: %s must be exactly %d lowercase hex characters, got %d characters",
			EnvPlayerKey, 2*playerKeyLen, len(raw))
	}
	for i := range len(raw) {
		c := raw[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return nil, fmt.Errorf("analytics: %s must be exactly %d lowercase hex characters, found an invalid character at position %d",
				EnvPlayerKey, 2*playerKeyLen, i)
		}
	}
	key, err := hex.DecodeString(raw)
	if err != nil {
		// Unreachable after the character check; keep the value out of the text.
		return nil, fmt.Errorf("analytics: %s is not valid hex", EnvPlayerKey)
	}
	return key, nil
}
