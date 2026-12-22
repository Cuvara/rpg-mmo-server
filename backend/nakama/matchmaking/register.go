package matchmaking

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Options is what the wiring task injects into Register.
type Options struct {
	// Bans is the ban check run before a ticket is accepted. Nil means none.
	Bans BanChecker
	// Now is the clock. Nil means time.Now. Tests set it.
	Now func() time.Time
}

// DisabledRealtimeMessages lists the realtime messages ADR-37 decision 1 turns
// off for matchmaking: Nakama's own party matchmaker and its relayed and
// authoritative match messages. Register installs a before-hook for each that
// returns nil, nil, so the message never reaches Nakama's pipeline. It is
// exported so the wiring task does not register the same ids a second time.
// PartyCreate and PartyJoin are not listed: they belong to the social package.
var DisabledRealtimeMessages = []string{
	"PartyMatchmakerAdd",
	"PartyMatchmakerRemove",
	"MatchCreate",
	"MatchJoin",
	"MatchDataSend",
}

// Realtime message ids this package hooks for the matchmaker itself.
const (
	rtMatchmakerAdd    = "MatchmakerAdd"
	rtMatchmakerRemove = "MatchmakerRemove"
)

// Register wires the matchmaking package into Nakama (ADR-37 decision 5): the
// matchmaker ticket hooks, the processor, the matched hook, the server-only
// match_get RPC, and the before-hooks that disable Nakama's party and match
// realtime messages.
//
// It builds the configuration from the runtime environment, checks that every
// realtime id it would register names a real rtapi.Envelope message, and only
// then registers. A failure at any step is returned wrapped. A failure before
// the first registration leaves the initializer untouched.
func Register(ctx context.Context, logger runtime.Logger, initializer runtime.Initializer, opts Options) error {
	env, _ := ctx.Value(runtime.RUNTIME_CTX_ENV).(map[string]string)
	cfg, err := ConfigFromEnv(env)
	if err != nil {
		return fmt.Errorf("matchmaking: load config: %w", err)
	}
	cfg.Bans = opts.Bans
	cfg.Now = opts.Now

	// Fail loudly on an id Nakama would silently never match (ADR-37).
	rtIDs := append([]string{rtMatchmakerAdd, rtMatchmakerRemove}, DisabledRealtimeMessages...)
	for _, id := range rtIDs {
		if !KnownRealtimeMessage(id) {
			return fmt.Errorf("matchmaking: realtime message %q is not a message of rtapi.Envelope", id)
		}
	}

	games, contents := 0, 0
	for _, byContent := range cfg.Contents {
		if len(byContent) == 0 {
			continue
		}
		games++
		contents += len(byContent)
	}
	if contents == 0 {
		logger.Warn("matchmaking: %s configures no content: every ticket is refused as unknown content", EnvContent)
	} else {
		logger.Info("matchmaking: %d content entries configured across %d games", contents, games)
	}

	h := NewHooks(cfg)

	if err := initializer.RegisterBeforeRt(rtMatchmakerAdd, h.BeforeMatchmakerAdd); err != nil {
		return fmt.Errorf("matchmaking: register before %s: %w", rtMatchmakerAdd, err)
	}
	if err := initializer.RegisterAfterRt(rtMatchmakerAdd, h.AfterMatchmakerAdd); err != nil {
		return fmt.Errorf("matchmaking: register after %s: %w", rtMatchmakerAdd, err)
	}
	if err := initializer.RegisterBeforeRt(rtMatchmakerRemove, h.BeforeMatchmakerRemove); err != nil {
		return fmt.Errorf("matchmaking: register before %s: %w", rtMatchmakerRemove, err)
	}
	if err := initializer.RegisterMatchmakerProcessor(h.Process); err != nil {
		return fmt.Errorf("matchmaking: register matchmaker processor: %w", err)
	}
	if err := initializer.RegisterMatchmakerMatched(h.Matched); err != nil {
		return fmt.Errorf("matchmaking: register matchmaker matched: %w", err)
	}
	if err := initializer.RegisterRpc(RPCMatchGet, h.MatchGetRPC); err != nil {
		return fmt.Errorf("matchmaking: register rpc %s: %w", RPCMatchGet, err)
	}
	for _, id := range DisabledRealtimeMessages {
		if err := initializer.RegisterBeforeRt(id, disabledRealtimeHook); err != nil {
			return fmt.Errorf("matchmaking: register disabled before %s: %w", id, err)
		}
	}
	return nil
}

// disabledRealtimeHook swallows the message: a before-hook that returns nil, nil
// stops Nakama from processing it and sends the client nothing.
func disabledRealtimeHook(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *rtapi.Envelope) (*rtapi.Envelope, error) {
	return nil, nil
}

// KnownRealtimeMessage reports whether id names a message of the rtapi.Envelope
// oneof "message", compared case-insensitively (Nakama lower-cases hook ids).
// RegisterBeforeRt takes a free string, so a typo would register a hook that
// never runs; Register uses this to fail at start instead.
func KnownRealtimeMessage(id string) bool {
	if id == "" {
		return false
	}
	oneof := (&rtapi.Envelope{}).ProtoReflect().Descriptor().Oneofs().ByName("message")
	if oneof == nil {
		return false
	}
	want := strings.ToLower(id)
	fields := oneof.Fields()
	for i := 0; i < fields.Len(); i++ {
		msg := fields.Get(i).Message()
		if msg != nil && strings.ToLower(string(msg.Name())) == want {
			return true
		}
	}
	return false
}
