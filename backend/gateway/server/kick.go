package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

type SessionSupersededEvent struct {
	UserID     string `json:"user_id"`
	ServerID   string `json:"server_id"`
	JTI        string `json:"jti"`
	OldGateway string `json:"old_gateway,omitempty"`
	NewGateway string `json:"new_gateway,omitempty"`
	// OldSessionToken fences gateway kicks only; absent on events:kick.
	OldSessionToken string `json:"old_session_token,omitempty"`
	// GameID is the ADR-33 game identity; absent means constants.DefaultGameID.
	// Publishers always include it, even for the default game.
	GameID string `json:"game_id,omitempty"`
}

func (e SessionSupersededEvent) Game() string { return constants.GameOrDefault(e.GameID) }

const kickPublishTimeout = 2 * time.Second

func (g *Gateway) publishSupersede(game, userID string, existing session.SessionData) {
	// Gateway eviction must work before EnterWorld and independently of a
	// game-server publish failure. Keep the game-server payload unchanged.
	if existing.GatewayID != "" && existing.GatewayID != g.sessions.GatewayID() {
		payload, err := json.Marshal(SessionSupersededEvent{
			GameID: constants.GameOrDefault(game), UserID: userID,
			ServerID: existing.ServerID, JTI: existing.JoinTokenJTI,
			OldGateway: existing.GatewayID, NewGateway: g.sessions.GatewayID(),
			OldSessionToken: existing.OwnerToken,
		})
		if err != nil {
			g.metrics.GatewayKickPublishResult(false)
			g.logger.Error("marshal gateway kick", "user", userID, "err", err)
		} else {
			g.publishGatewayKick(userID, existing.GatewayID, payload)
		}
	}
	if existing.ServerID == "" || existing.JoinTokenJTI == "" {
		return
	}
	switch err := g.publishGameServerKick(game, userID, existing); {
	case errors.Is(err, errNoKickStream):
		g.logger.Warn("no kick stream configured", "user", userID, "server", existing.ServerID)
	case err != nil:
		g.logger.Error("publish supersede event", "user", userID, "server", existing.ServerID, "err", err)
		g.metrics.KickPublishResult(false)
	default:
		g.metrics.KickPublishResult(true)
		g.logger.Info("published session supersede", "user", userID, "server", existing.ServerID,
			"old_gateway", existing.GatewayID, "new_gateway", g.sessions.GatewayID())
	}
}

// errNoKickStream is publishGameServerKick's answer when WithKickStream was not
// passed. Callers log it; it is not a publish failure for the metrics.
var errNoKickStream = errors.New("no kick stream configured")

// publishGameServerKick publishes one session_superseded event on
// constants.KickEventStream for the game-server connection that existing names
// (its server_id and join_token_jti). The game server closes the gameplay
// connection whose jti matches, and ignores a jti with no live connection.
//
// Shared by the duplicate-login path (publishSupersede) and the moderation
// path (EvictModerated); both publish the same SessionSupersededEvent shape,
// with no field added. The caller checks that ServerID and JoinTokenJTI are
// set, and owns logging and metrics.
func (g *Gateway) publishGameServerKick(game, userID string, existing session.SessionData) error {
	if g.kickStream == nil {
		return errNoKickStream
	}
	payload, err := json.Marshal(SessionSupersededEvent{
		GameID: constants.GameOrDefault(game), UserID: userID, ServerID: existing.ServerID, JTI: existing.JoinTokenJTI,
		OldGateway: existing.GatewayID, NewGateway: g.sessions.GatewayID(),
	})
	if err != nil {
		return fmt.Errorf("marshal supersede event: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), kickPublishTimeout)
	defer cancel()
	if err := g.kickStream.Publish(ctx, constants.KickEventStream, storage.Event{
		Type: constants.EventSessionSuperseded, Payload: payload,
	}); err != nil {
		return fmt.Errorf("publish %s: %w", constants.KickEventStream, err)
	}
	return nil
}

func (g *Gateway) publishGatewayKick(userID, oldGateway string, payload []byte) {
	if g.kickStream == nil {
		g.metrics.GatewayKickPublishResult(false)
		g.logger.Warn("no gateway kick stream configured", "user", userID, "old_gateway", oldGateway)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), kickPublishTimeout)
	defer cancel()
	if err := g.kickStream.Publish(ctx, constants.GatewayKickStream, storage.Event{
		Type: constants.EventGatewaySuperseded, Payload: payload,
	}); err != nil {
		g.metrics.GatewayKickPublishResult(false)
		g.logger.Error("publish gateway kick", "user", userID, "old_gateway", oldGateway, "err", err)
		return
	}
	g.metrics.GatewayKickPublishResult(true)
	g.logger.Info("published gateway kick", "user", userID, "old_gateway", oldGateway,
		"new_gateway", g.sessions.GatewayID())
}
