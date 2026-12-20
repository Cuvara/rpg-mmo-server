package config

import (
	"fmt"
	"os"
	"strconv"
)

// Config holds all shared configuration for backend services.
type Config struct {
	// Server
	GatewayAddr    string
	GameServerAddr string
	TickRate       int

	// Auth
	//
	// JWTSecret is the HS256 secret (or comma-separated rotation list —
	// see jwt.ParseKeyring) for the Nakama -> client -> gateway auth token.
	// The FIRST entry signs, every entry verifies.
	JWTSecret string
	// JoinTokenSecret is the HS256 secret (or rotation list) for the
	// gateway -> game server join token. REQUIRED: both gateway and game
	// server refuse to start when it is empty.
	JoinTokenSecret string
	// TransportKey is the pre-shared key that encrypts KCP datagrams
	// (32-byte hex recommended). Empty means plaintext. See shared/transport.
	TransportKey string

	// GatewayTLSCert / GatewayTLSKey are PEM paths making the gateway
	// terminate TLS on its own listener (ADR-23). BOTH empty means plaintext,
	// which is the default and the state every deploy path pins today; exactly
	// one set is a startup error rather than a silent fall back to plaintext.
	//
	// This covers the client<->gateway hop only. The client<->Nakama meta hop
	// mints the auth token and is plain HTTP; it is fronted separately and is
	// NOT addressed by these two variables.
	GatewayTLSCert string
	GatewayTLSKey  string

	// Database
	MetaDBURL      string
	GameStateDBURL string
	// GameDBURL is the DSN of the game-state PostgreSQL instance actually used
	// at runtime. Empty (the default) means "no PostgreSQL configured" and
	// services fall back to their in-memory stores — set GAME_DB_URL to switch
	// the C# gameserver to PostgresPlayerStore.
	// Example: postgres://game:localdev@localhost:5433/gamestate?sslmode=disable
	GameDBURL string

	// Redis
	RedisAddr     string
	RedisPassword string

	// Rate limiting (gateway). Zero or negative disables the limiter.
	//
	// Defaults are deliberately generous relative to a legitimate client, which
	// connects once and sends three frames (auth, enter-world, disconnect):
	// 10 connections/min/IP still tolerates a flapping mobile link and a shared
	// carrier NAT, and 60 messages/s/conn is two orders of magnitude above what
	// the gateway protocol asks for. They exist to bound abuse, not to shape
	// normal traffic.
	GatewayConnRatePerMin float64
	GatewayConnBurst      float64
	GatewayMsgRatePerSec  float64
	GatewayMsgBurst       float64

	// Logging
	LogLevel string
}

// Load reads configuration from environment variables with sensible defaults.
//
// Secret configuration errors are startup errors. This compatibility wrapper
// preserves the original no-error API used by non-gateway services; gateway
// startup uses LoadWithError so it can report the error and exit cleanly.
func Load() Config {
	cfg, err := LoadWithError()
	if err != nil {
		panic(err)
	}
	return cfg
}

// LoadWithError reads configuration and returns an error for invalid secret
// file configuration. Secrets may be supplied as VAR or VAR_FILE, but never
// both. VAR_FILE contents are read only at startup and are never logged.
func LoadWithError() (Config, error) {
	jwtSecret, err := secretOrDefault("JWT_SECRET", "dev-secret-change-me")
	if err != nil {
		return Config{}, err
	}
	joinTokenSecret, err := secretOrDefault("JOIN_TOKEN_SECRET", "")
	if err != nil {
		return Config{}, err
	}
	transportKey, err := secretOrDefault("TRANSPORT_KEY", "")
	if err != nil {
		return Config{}, err
	}
	redisPassword, err := secretOrDefault("REDIS_PASSWORD", "")
	if err != nil {
		return Config{}, err
	}

	return Config{
		GatewayAddr:    envOrDefault("GATEWAY_ADDR", ":8000"),
		GameServerAddr: envOrDefault("GAMESERVER_ADDR", ":9000"),
		TickRate:       envOrDefaultInt("TICK_RATE", 10),

		JWTSecret:       jwtSecret,
		JoinTokenSecret: joinTokenSecret,
		TransportKey:    transportKey,
		GatewayTLSCert:  envOrDefault("GATEWAY_TLS_CERT", ""),
		GatewayTLSKey:   envOrDefault("GATEWAY_TLS_KEY", ""),

		MetaDBURL:             envOrDefault("META_DB_URL", "postgres://localhost:5432/rpg_meta?sslmode=disable"),
		GameStateDBURL:        envOrDefault("GAMESTATE_DB_URL", "postgres://localhost:5432/rpg_gamestate?sslmode=disable"),
		GameDBURL:             envOrDefault("GAME_DB_URL", ""),
		RedisAddr:             envOrDefault("REDIS_ADDR", "localhost:6379"),
		RedisPassword:         redisPassword,
		GatewayConnRatePerMin: envOrDefaultFloat("GATEWAY_CONN_RATE_PER_MIN", 10),
		GatewayConnBurst:      envOrDefaultFloat("GATEWAY_CONN_BURST", 10),
		GatewayMsgRatePerSec:  envOrDefaultFloat("GATEWAY_MSG_RATE_PER_SEC", 60),
		GatewayMsgBurst:       envOrDefaultFloat("GATEWAY_MSG_BURST", 120),

		LogLevel: envOrDefault("LOG_LEVEL", "info"),
	}, nil
}

// LookupSecret resolves a secret from VAR or VAR_FILE. A non-empty VAR_FILE
// takes precedence only when VAR is unset or empty. Exactly one trailing LF is
// removed, along with one preceding CR when present; all other bytes are kept.
// An unreadable or empty file is an error so a deployment cannot start with a
// silently missing credential. Error messages name variable names and paths,
// never secret values.
func LookupSecret(name string) (string, error) {
	fileName := name + "_FILE"
	value := os.Getenv(name)
	path := os.Getenv(fileName)
	if path == "" {
		return value, nil
	}
	if value != "" {
		return "", fmt.Errorf("%s and %s are both set; set only one", name, fileName)
	}

	contents, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s from %s: %w", fileName, path, err)
	}
	if len(contents) > 0 && contents[len(contents)-1] == '\n' {
		contents = contents[:len(contents)-1]
		if len(contents) > 0 && contents[len(contents)-1] == '\r' {
			contents = contents[:len(contents)-1]
		}
	}
	if len(contents) == 0 {
		return "", fmt.Errorf("%s file %s is empty", fileName, path)
	}
	return string(contents), nil
}

func secretOrDefault(name, fallback string) (string, error) {
	value, err := LookupSecret(name)
	if err != nil {
		return "", err
	}
	if value == "" {
		return fallback, nil
	}
	return value, nil
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// envOrDefaultFloat reads a float env var. An unparseable value falls back to
// the default rather than failing start-up: a typo in a rate must not take the
// service down, and the effective value is logged at start-up anyway.
func envOrDefaultFloat(key string, fallback float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return f
}

func envOrDefaultInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
