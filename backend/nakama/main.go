// Package main is the Nakama Go runtime plugin for the RPG MMO backend.
// It is compiled with -buildmode=plugin and loaded by Nakama at start-up,
// which calls InitModule to register hooks and RPCs.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/admin"
	"github.com/duycuong/rpg-mmo/nakama/analytics"
	"github.com/duycuong/rpg-mmo/nakama/auth"
	"github.com/duycuong/rpg-mmo/nakama/catalog"
	"github.com/duycuong/rpg-mmo/nakama/character"
	"github.com/duycuong/rpg-mmo/nakama/chat"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/economy"
	"github.com/duycuong/rpg-mmo/nakama/friends"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/guild"
	"github.com/duycuong/rpg-mmo/nakama/ledger"
	"github.com/duycuong/rpg-mmo/nakama/matchmaking"
	"github.com/duycuong/rpg-mmo/nakama/moderation"
	"github.com/duycuong/rpg-mmo/nakama/purchase"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// chatLimiterCleanupEvery is how often the chat send limiter drops idle
// per-user buckets (chat.ChatSendIdleTTL is ten minutes).
const chatLimiterCleanupEvery = time.Minute

// moderationCache is the one process-wide cache of chat-path moderation
// lookups (moderation.CacheTTL, 10 s, ADR-37). Every chat hook shares it, so a
// user's status is read from storage once per TTL, not once per message.
var moderationCache = moderation.NewCache(0)

// main is never executed: this package is built with -buildmode=plugin and
// loaded by Nakama, which calls InitModule. It exists only so that a plain
// `go build ./...` / `go vet ./...` succeeds for the main package.
func main() {}

// InitModule is the Nakama plugin entry point. Nakama looks up this exact
// symbol after loading the shared object and invokes it once at start-up.
func InitModule(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, initializer runtime.Initializer) (retErr error) {
	start := time.Now()
	games, err := gamectx.AllowList(ctx)
	if err != nil {
		return fmt.Errorf("configure allowed games: %w", err)
	}
	logger.Info("allowed games: %v", games)

	// Analytics export (hosting-platform ADR 0004). The emitter is installed as
	// the package default before any hook is registered; if InitModule fails
	// later, close it so its drain goroutine does not leak. A malformed key or
	// MAXLEN fails the module load; the error never contains the key value.
	stopAnalytics, err := configureAnalytics(ctx, logger)
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			stopAnalytics()
		}
	}()

	if err := initializer.RegisterRpc(auth.RPCGatewayToken, auth.GatewayTokenRPC); err != nil {
		return fmt.Errorf("register rpc %s: %w", auth.RPCGatewayToken, err)
	}
	if err := initializer.RegisterAfterAuthenticateDevice(auth.AfterAuthenticateDevice); err != nil {
		return fmt.Errorf("register after authenticate device: %w", err)
	}
	if err := initializer.RegisterAfterAuthenticateEmail(auth.AfterAuthenticateEmail); err != nil {
		return fmt.Errorf("register after authenticate email: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateEmail(auth.BeforeAuthenticateEmail); err != nil {
		return fmt.Errorf("register before authenticate email: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateApple(auth.BeforeAuthenticateApple); err != nil {
		return fmt.Errorf("register before authenticate apple: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateCustom(auth.BeforeAuthenticateCustom); err != nil {
		return fmt.Errorf("register before authenticate custom: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateDevice(auth.BeforeAuthenticateDevice); err != nil {
		return fmt.Errorf("register before authenticate device: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateFacebook(auth.BeforeAuthenticateFacebook); err != nil {
		return fmt.Errorf("register before authenticate facebook: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateFacebookInstantGame(auth.BeforeAuthenticateFacebookInstantGame); err != nil {
		return fmt.Errorf("register before authenticate facebook instant game: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateGameCenter(auth.BeforeAuthenticateGameCenter); err != nil {
		return fmt.Errorf("register before authenticate game center: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateGoogle(auth.BeforeAuthenticateGoogle); err != nil {
		return fmt.Errorf("register before authenticate google: %w", err)
	}
	if err := initializer.RegisterBeforeAuthenticateSteam(auth.BeforeAuthenticateSteam); err != nil {
		return fmt.Errorf("register before authenticate steam: %w", err)
	}
	if err := initializer.RegisterBeforeSessionRefresh(auth.BeforeSessionRefresh); err != nil {
		return fmt.Errorf("register before session refresh: %w", err)
	}

	// Economy RPCs
	if err := initializer.RegisterRpc(economy.RPCRewardKill, economy.RewardKillRPC); err != nil {
		return fmt.Errorf("register rpc %s: %w", economy.RPCRewardKill, err)
	}
	if err := initializer.RegisterRpc(economy.RPCRewardKills, economy.RewardKillsRPC); err != nil {
		return fmt.Errorf("register rpc %s: %w", economy.RPCRewardKills, err)
	}
	if err := initializer.RegisterRpc(economy.RPCSubmitKill, economy.SubmitKillRPC); err != nil {
		return fmt.Errorf("register rpc %s: %w", economy.RPCSubmitKill, err)
	}
	if err := initializer.RegisterRpc(economy.RPCGetLeaderboard, economy.GetLeaderboardRPC); err != nil {
		return fmt.Errorf("register rpc %s: %w", economy.RPCGetLeaderboard, err)
	}

	// Economy v1 (ADR-34). ledger.CatalogSource defaults to the built-in
	// catalog; point it at the published catalog before any RPC is served.
	ledger.CatalogSource = catalog.Load

	// Server-only RPCs check econ.RequireServerCaller first. catalog_get and
	// purchase_validate are client-facing and rate-limited per user id inside
	// their handlers (econ.CatalogGet* / econ.PurchaseValidate* limits);
	// purchase_validate takes the user from the session only.
	economyV1RPCs := []struct {
		name    string
		handler func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)
	}{
		{econ.RPCCatalogPublish, catalog.PublishRPC},
		{econ.RPCCatalogGet, catalog.GetRPC},
		{econ.RPCEconomyApply, ledger.ApplyRPC},
		{econ.RPCWalletAdjust, admin.WalletAdjustRPC},
		{econ.RPCDeliver, admin.DeliverRPC},
		{econ.RPCDeliveryListPending, admin.DeliveryListPendingRPC},
		{econ.RPCDeliveryAck, admin.DeliveryAckRPC},
		{econ.RPCLedgerList, admin.LedgerListRPC},
		{econ.RPCPurchaseList, admin.PurchaseListRPC},
		{econ.RPCPlayerSearch, admin.PlayerSearchRPC},
		{econ.RPCPurchaseValidate, purchase.ValidateRPC},
	}
	for _, r := range economyV1RPCs {
		if err := initializer.RegisterRpc(r.name, r.handler); err != nil {
			return fmt.Errorf("register rpc %s: %w", r.name, err)
		}
	}

	// Client storage writes and deletes to any economy system collection
	// (any game scope) are refused; server runtime writes bypass these hooks.
	if err := initializer.RegisterBeforeWriteStorageObjects(ledger.BeforeWriteStorageObjects); err != nil {
		return fmt.Errorf("register before write storage objects: %w", err)
	}
	if err := initializer.RegisterBeforeDeleteStorageObjects(ledger.BeforeDeleteStorageObjects); err != nil {
		return fmt.Errorf("register before delete storage objects: %w", err)
	}

	// Social RPCs (party). party_create/join/leave require a client session;
	// party_get is also called by the gateway over runtime.http_key to verify
	// party membership before allocating a dungeon instance.
	partyRPCs := []struct {
		name    string
		handler func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)
	}{
		{social.RPCPartyCreate, social.PartyCreateRPC},
		{social.RPCPartyJoin, social.PartyJoinRPC},
		{social.RPCPartyLeave, social.PartyLeaveRPC},
		{social.RPCPartyGet, social.PartyGetRPC},
	}
	for _, r := range partyRPCs {
		if err := initializer.RegisterRpc(r.name, r.handler); err != nil {
			return fmt.Errorf("register rpc %s: %w", r.name, err)
		}
	}

	// Character roster RPCs (ADR-31). All three require a client session and
	// act on the caller's own roster; gateway_token checks a character_id
	// against the same roster before minting a `cid` claim.
	characterRPCs := []struct {
		name    string
		handler func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)
	}{
		{character.RPCCharacterList, character.ListRPC},
		{character.RPCCharacterCreate, character.CreateRPC},
		{character.RPCCharacterDelete, character.DeleteRPC},
	}
	for _, r := range characterRPCs {
		if err := initializer.RegisterRpc(r.name, r.handler); err != nil {
			return fmt.Errorf("register rpc %s: %w", r.name, err)
		}
	}

	// Social and moderation (ADR-37). registerSocial starts the chat limiter
	// cleanup goroutine; stop it if anything after this point fails too.
	stopSocial, err := registerSocial(ctx, logger, nk, initializer)
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			stopSocial()
		}
	}()

	// Create leaderboards (idempotent)
	if err := economy.SetupLeaderboards(ctx, logger, nk, games); err != nil {
		return fmt.Errorf("setup leaderboards: %w", err)
	}

	logger.Info("rpg-mmo nakama module loaded in %dms", time.Since(start).Milliseconds())
	return nil
}

// analyticsCloseTimeout bounds how long stopAnalytics waits for queued events.
const analyticsCloseTimeout = 2 * time.Second

// configureAnalytics reads the analytics settings from the Nakama runtime
// environment, installs the package default emitter and returns the func that
// closes it (safe to call more than once). It logs one line and never the key
// or the password. On error nothing is installed and the stop func is nil.
func configureAnalytics(ctx context.Context, logger runtime.Logger) (stop func(), err error) {
	env, _ := ctx.Value(runtime.RUNTIME_CTX_ENV).(map[string]string)
	cfg, err := analytics.ConfigFromEnv(env)
	if err != nil {
		return nil, fmt.Errorf("configure analytics: %w", err)
	}
	emitter := analytics.New(cfg, logger)
	analytics.SetDefault(emitter)
	if emitter.Enabled() {
		logger.Info("analytics export: enabled (stream %s, maxlen %d)", analytics.StreamKey, cfg.MaxLen)
	} else {
		logger.Info("analytics export: disabled (%s or %s unset)", analytics.EnvRedisAddr, analytics.EnvPlayerKey)
	}
	return func() {
		analytics.SetDefault(nil)
		emitter.Close(analyticsCloseTimeout)
	}, nil
}

// registerSocial registers the ADR-37 social and moderation surface. Every
// realtime id and before-hook below belongs to exactly one package, so no
// registration replaces another; main_test.go asserts that.
//
// Caller kinds:
//   - moderation: the 11 moderation.ServerRPCs are server-only (runtime.http_key,
//     checked inside each handler); report_player needs a client session.
//   - friends: the five friend_* RPCs need a client session; the seven friend API
//     before-hooks and the StatusFollow before-hook act on direct client calls
//     to Nakama's own friend and status APIs.
//   - guild: the nine guild_* RPCs need a client session; the 13 group API
//     before-hooks guard direct client calls to Nakama's group API. The guild
//     storage guard is not registered here: ledger.BeforeWriteStorageObjects and
//     ledger.BeforeDeleteStorageObjects compose it with the moderation guard.
//   - matchmaking: match_get is server-only; the matchmaker, party-matchmaker and
//     match realtime hooks act on client sessions; the processor and matched
//     callbacks run inside Nakama's matchmaker.
//   - chat: realtime hooks and the channel history API hook, all on client
//     sessions.
//   - party: ADR-37 decision 1 turns off Nakama's realtime PartyCreate and
//     PartyJoin (registerDisabledParty). The storage party (package social, its
//     RPCs registered in InitModule) is the only party.
//
// registerSocial starts the chat limiter cleanup goroutine and returns the func
// that stops it (safe to call more than once). When registration fails it stops
// the goroutine itself and returns a no-op stop; InitModule calls the returned
// stop when a later step fails.
func registerSocial(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, initializer runtime.Initializer) (stop func(), err error) {
	limiter := chat.NewSendLimiter()
	limiter.StartCleanup(chatLimiterCleanupEvery)
	defer func() {
		if err != nil {
			limiter.Stop()
			stop = func() {}
		}
	}()

	// Moderation: 11 server RPCs, report_player and the storage indexes.
	if err := moderation.Register(ctx, logger, initializer); err != nil {
		return nil, fmt.Errorf("register moderation: %w", err)
	}

	// Friends: five friend_* RPCs, seven friend API before-hooks, StatusFollow.
	if err := friends.Register(initializer); err != nil {
		return nil, fmt.Errorf("register friends: %w", err)
	}

	// Guild: nine guild_* RPCs and the 13 group API before-hooks.
	if err := guild.RegisterRPCs(initializer); err != nil {
		return nil, fmt.Errorf("register guild rpcs: %w", err)
	}
	if err := guild.RegisterHooks(initializer); err != nil {
		return nil, fmt.Errorf("register guild hooks: %w", err)
	}

	// Matchmaking. The ban check is uncached: a ticket is a gate like auth.
	if err := matchmaking.Register(ctx, logger, initializer, matchmaking.Options{Bans: banChecker{nk: nk}}); err != nil {
		return nil, fmt.Errorf("register matchmaking: %w", err)
	}

	// Nakama's realtime party (PartyCreate, PartyJoin) is off.
	if err := registerDisabledParty(initializer); err != nil {
		return nil, err
	}

	// Chat. The word list is chat.DefaultWords: operator configuration of the
	// list is out of scope here. Maps is nil on purpose, so any well-formed map
	// id is accepted for a zone room; that is a known limitation until a game
	// content catalog is injected.
	if err := chat.Register(initializer, chat.Deps{
		Filter:     chat.NewFilter(nil),
		Limiter:    limiter,
		Parties:    chat.SocialPartyReader(),
		Guilds:     guildReader{},
		Moderation: moderationReader{},
		Blocks:     blockReader{},
		Maps:       nil,
		Logger:     logger,
	}); err != nil {
		return nil, fmt.Errorf("register chat: %w", err)
	}
	return limiter.Stop, nil
}

// disabledPartyMessages are the realtime messages of Nakama's own party that
// ADR-37 decision 1 turns off. They belong here and not to package matchmaking,
// whose DisabledRealtimeMessages lists only the party-matchmaker and match
// messages.
var disabledPartyMessages = []string{"PartyCreate", "PartyJoin"}

// registerDisabledParty registers a before-hook for each disabled party message
// that returns nil, nil, so the message never reaches Nakama's pipeline and the
// client gets no reply. The storage party (package social: party_create,
// party_join, party_leave, party_get) is the only party (ADR-37 decision 1).
// Each id is checked against rtapi.Envelope first: RegisterBeforeRt takes a free
// string, so a typo would register a hook that never runs.
func registerDisabledParty(initializer runtime.Initializer) error {
	for _, id := range disabledPartyMessages {
		if !matchmaking.KnownRealtimeMessage(id) {
			return fmt.Errorf("realtime message %q is not a message of rtapi.Envelope", id)
		}
	}
	for _, id := range disabledPartyMessages {
		if err := initializer.RegisterBeforeRt(id, disabledPartyHook); err != nil {
			return fmt.Errorf("register disabled before %s: %w", id, err)
		}
	}
	return nil
}

// disabledPartyHook swallows the message: a before-hook that returns nil, nil
// stops Nakama from processing it.
func disabledPartyHook(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *rtapi.Envelope) (*rtapi.Envelope, error) {
	return nil, nil
}

// banChecker adapts package moderation to matchmaking.BanChecker. It reads
// storage on every call (no cache).
type banChecker struct{ nk runtime.NakamaModule }

var _ matchmaking.BanChecker = banChecker{}

// IsBanned reports whether the user is banned from game (game or account ban).
func (b banChecker) IsBanned(ctx context.Context, game, userID string) (bool, error) {
	return moderation.IsBanned(ctx, b.nk, game, userID)
}

// guildReader adapts package guild to chat.GuildReader.
type guildReader struct{}

var _ chat.GuildReader = guildReader{}

// GuildGame returns the game in the group metadata. An unknown group, or one
// with no game, is ("", nil), which the chat hook refuses.
func (guildReader) GuildGame(ctx context.Context, nk runtime.NakamaModule, groupID string) (string, error) {
	groups, err := nk.GroupsGetId(ctx, []string{groupID})
	if err != nil {
		return "", fmt.Errorf("get group %s: %w", groupID, err)
	}
	if len(groups) == 0 {
		return "", nil
	}
	game, ok := guild.GroupGame(groups[0])
	if !ok {
		return "", nil
	}
	return game, nil
}

// IsGuildMember resolves the group's game, then checks membership in it.
func (r guildReader) IsGuildMember(ctx context.Context, nk runtime.NakamaModule, groupID, userID string) (bool, error) {
	game, err := r.GuildGame(ctx, nk, groupID)
	if err != nil || game == "" {
		return false, err
	}
	return guild.IsGuildMember(ctx, nk, game, userID, groupID)
}

// moderationReader adapts package moderation to chat.ModerationReader through
// the shared 10 second cache.
type moderationReader struct{}

var _ chat.ModerationReader = moderationReader{}

// Status returns the mute and ban state. Both lookups hit the same cached
// entry. On error it returns (false, false, err), so the chat hook fails closed.
func (moderationReader) Status(ctx context.Context, nk runtime.NakamaModule, game, userID string) (bool, bool, error) {
	banned, err := moderationCache.IsBanned(ctx, nk, game, userID)
	if err != nil {
		return false, false, err
	}
	muted, err := moderationCache.IsMuted(ctx, nk, game, userID)
	if err != nil {
		return false, false, err
	}
	return muted, banned, nil
}

// blockReader adapts package friends to chat.BlockReader.
type blockReader struct{}

var _ chat.BlockReader = blockReader{}

// Blocked reports whether a blocked b or b blocked a in game.
func (blockReader) Blocked(ctx context.Context, nk runtime.NakamaModule, game, a, b string) (bool, error) {
	return friends.Blocked(ctx, nk, game, a, b)
}
