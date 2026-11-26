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
	"github.com/duycuong/rpg-mmo/nakama/auth"
	"github.com/duycuong/rpg-mmo/nakama/catalog"
	"github.com/duycuong/rpg-mmo/nakama/character"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/economy"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/ledger"
	"github.com/duycuong/rpg-mmo/nakama/purchase"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/runtime"
)

// main is never executed: this package is built with -buildmode=plugin and
// loaded by Nakama, which calls InitModule. It exists only so that a plain
// `go build ./...` / `go vet ./...` succeeds for the main package.
func main() {}

// InitModule is the Nakama plugin entry point. Nakama looks up this exact
// symbol after loading the shared object and invokes it once at start-up.
func InitModule(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, initializer runtime.Initializer) error {
	start := time.Now()
	games, err := gamectx.AllowList(ctx)
	if err != nil {
		return fmt.Errorf("configure allowed games: %w", err)
	}
	logger.Info("allowed games: %v", games)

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

	// Create leaderboards (idempotent)
	if err := economy.SetupLeaderboards(ctx, logger, nk, games); err != nil {
		return fmt.Errorf("setup leaderboards: %w", err)
	}

	logger.Info("rpg-mmo nakama module loaded in %dms", time.Since(start).Milliseconds())
	return nil
}
