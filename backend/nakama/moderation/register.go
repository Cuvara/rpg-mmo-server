package moderation

import (
	"context"
	"fmt"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// maxIndexEntries bounds every moderation storage index.
const maxIndexEntries = 100000

// Register registers every moderation RPC and the storage indexes: one event
// index per allowed game (gamectx.AllowList), plus the stack-level account
// event index and account ban_until index. main.go calls it.
func Register(ctx context.Context, logger runtime.Logger, initializer runtime.Initializer) error {
	games, err := gamectx.AllowList(ctx)
	if err != nil {
		return fmt.Errorf("moderation: read game allow-list: %w", err)
	}
	for id, h := range serverHandlers() {
		if err := initializer.RegisterRpc(id, wrapRPC(h)); err != nil {
			return fmt.Errorf("moderation: register rpc %s: %w", id, err)
		}
	}
	if err := initializer.RegisterRpc(RPCReportPlayer, wrapRPC(reportHandler())); err != nil {
		return fmt.Errorf("moderation: register rpc %s: %w", RPCReportPlayer, err)
	}
	for _, game := range games {
		if err := initializer.RegisterStorageIndex(EventIndex(game), Collection(game, EventCollection), "",
			[]string{"seq", "user_id", "kind"}, []string{"seq"}, maxIndexEntries, false); err != nil {
			return fmt.Errorf("moderation: register event index for game %s: %w", game, err)
		}
	}
	if err := initializer.RegisterStorageIndex(AccountEventIndex, AccountEventCollection, "",
		[]string{"seq", "user_id", "kind"}, []string{"seq"}, maxIndexEntries, false); err != nil {
		return fmt.Errorf("moderation: register account event index: %w", err)
	}
	if err := initializer.RegisterStorageIndex(AccountBanUntilIndex, AccountRecordCollection, RecordKey,
		[]string{"ban_until", "native_ban"}, []string{"ban_until"}, maxIndexEntries, false); err != nil {
		return fmt.Errorf("moderation: register account ban index: %w", err)
	}
	logger.Info("moderation: registered %d server rpcs, %s and %d event indexes", len(ServerRPCs), RPCReportPlayer, len(games)+2)
	return nil
}

// reportHandler is the client-callable report_player handler with public errors.
func reportHandler() handler { return publicErrors(reportPlayerRPC) }
