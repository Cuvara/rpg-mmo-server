package transfer

import (
	"context"
	"errors"
	"fmt"

	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/sealed"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/transport"
)

// AssignResult holds the result of a map assignment.
//
// Transport is the realtime transport the target game server speaks, taken
// from its registry entry. It is always transport.Gameplay (kcp): an entry
// advertising anything else is refused with ErrServerTransport before a join
// token is minted (see checkGameplayTransport).
type AssignResult struct {
	ServerID   string
	ServerAddr string
	JoinToken  string
	Transport  string
	// JTI is the join token's jti claim, extracted so the gateway can record
	// it on the session without re-parsing the token. The duplicate-login kick
	// uses it to name exactly which game-server connection a supersede event
	// targets (session.SessionData.JoinTokenJTI).
	JTI string

	// ServerPublicKey is the target server's Ed25519 identity public key, 32 raw
	// bytes decoded from its registry entry (ADR-25). The gateway forwards it
	// verbatim in EnterWorldResponse so the client can check the signature the
	// game server puts in SealedServerHello.
	//
	// EMPTY IS NOT AN ERROR and must never fail an assignment. A server older
	// than ADR-25 publishes no key, and so does one whose entry carries a
	// malformed value; in both cases the join proceeds and a client that
	// requires identity refuses it at the sealed handshake, which is where that
	// decision belongs. Failing the assignment instead would take a whole map
	// offline for a registry-encoding bug.
	ServerPublicKey []byte

	// ServerSglID and ServerEngineContract are the assigned server's SGL content
	// id and engine contract from its registry entry, echoed verbatim in
	// EnterWorldResponse. Empty for a server that publishes neither.
	ServerSglID          string
	ServerEngineContract string

	// Compat is the SGL compatibility decision that admitted this assignment
	// (match, not_checked or mismatch_warned; a refused decision never produces
	// a result, it is returned as a *registry.CompatError).
	Compat registry.CompatDecision
}

// buildChecker is the SGL compatibility half of registry.RegistryService.
type buildChecker interface {
	CheckBuild(client registry.ClientBuild, server storage.ServerInfo) registry.CompatDecision
}

// checkClientBuild runs the SGL compatibility check for client against srv
// before any token is minted. A refused decision is returned as a
// *registry.CompatError; an admitted one is returned for the result.
func checkClientBuild(reg buildChecker, client registry.ClientBuild, srv storage.ServerInfo) (registry.CompatDecision, error) {
	d := reg.CheckBuild(client, srv)
	if !d.Admitted() {
		return d, &registry.CompatError{Decision: d}
	}
	return d, nil
}

// identityKeyOf decodes a registry entry's identity key for delivery to the
// client, returning nil for anything it cannot use.
//
// The error is deliberately swallowed HERE rather than propagated. See
// AssignResult.ServerPublicKey: the caller's alternative to an empty key is a
// failed join, and a client that cares refuses one hop later with a message
// that actually names encryption. The gateway logs the absence on the
// enter-world line, so it is visible without being fatal.
// ErrServerTransport is returned when the selected game server's registry
// entry advertises a transport other than transport.Gameplay — empty (a stale
// or hand-written entry) or "tcp" (a server from before the KCP-only
// migration). The assignment fails instead of sending the client to dial a
// protocol it will not speak; there is no fallback.
var ErrServerTransport = errors.New("game server does not advertise the gameplay transport")

// checkGameplayTransport refuses a registry entry whose transport is not the
// gameplay transport. It runs before the join token is minted, so a refused
// server never consumes a single-use token.
func checkGameplayTransport(info storage.ServerInfo) error {
	if err := transport.ValidateGameplay(info.Transport); err != nil {
		return fmt.Errorf("%w: server %s (%s): %v", ErrServerTransport, info.ServerID, info.Addr, err)
	}
	return nil
}

func identityKeyOf(info storage.ServerInfo) []byte {
	key, err := sealed.DecodeIdentityKey(info.IdentityKey)
	if err != nil {
		return nil
	}
	return key
}

// AssignMap finds an available server for the given map and generates a join
// token signed with the join-token secret.
func AssignMap(ctx context.Context, userID, mapID string, reg *registry.RegistryService, joinTokenSecret string) (AssignResult, error) {
	keys, err := jwt.ParseKeyring(joinTokenSecret)
	if err != nil {
		return AssignResult{}, fmt.Errorf("assign map: %w", err)
	}
	return AssignMapKeyring(ctx, userID, mapID, reg, keys)
}

// AssignMapKeyring is AssignMap with a pre-parsed join-token keyring, which is
// what the gateway uses on the hot path so the keyring is parsed once at
// start-up instead of on every EnterWorld.
//
// Order matters: the token is minted only *after* FindServer has resolved a
// server that is actually registered — for an already-live server that is
// immediate, and for a freshly allocated one FindServer blocks until the pod
// self-registers (registry.ErrServerStarting if it never does). Join tokens are
// single-use, pinned to one server id and live only constants.JoinTokenTTL, so
// minting one for a server that is still booting would burn the client's only
// token on an address that is not answering. Every field below therefore comes
// from the entry FindServer returned, never from an allocation response.
func AssignMapKeyring(ctx context.Context, userID, mapID string, reg *registry.RegistryService, joinKeys jwt.Keyring) (AssignResult, error) {
	return AssignMapCharacter(ctx, userID, "", constants.DefaultGameID, mapID, reg, joinKeys)
}

// AssignMapCharacter is AssignMapKeyring for a selected character: the minted
// join token carries characterID as its `cid` claim (ADR-31). Empty means the
// account's default character and omits the claim. gameID selects the registry
// partition and gid claim; joinKeys must belong to that game.
func AssignMapCharacter(ctx context.Context, userID, characterID, gameID, mapID string, reg *registry.RegistryService, joinKeys jwt.Keyring) (AssignResult, error) {
	return assignMapServer(ctx, userID, characterID, gameID, mapID, reg, joinKeys, storage.ServerInfo{}, registry.ClientBuild{})
}

// assignMapServer mints a join token for selected, or for the server the
// registry picks for client when selected is empty. The SGL compatibility check
// ALWAYS runs on the final server, preselected or not, before the transport
// check and before any token is minted: a refused client never consumes a
// single-use token.
func assignMapServer(ctx context.Context, userID, characterID, gameID, mapID string, reg *registry.RegistryService, joinKeys jwt.Keyring, selected storage.ServerInfo, client registry.ClientBuild) (AssignResult, error) {
	srv := selected
	var err error
	if srv.ServerID == "" {
		srv, err = reg.FindServerFor(ctx, gameID, mapID, client)
		if err != nil {
			return AssignResult{}, fmt.Errorf("assign map: %w", err)
		}
	}
	decision, err := checkClientBuild(reg, client, srv)
	if err != nil {
		return AssignResult{}, fmt.Errorf("assign map: %w", err)
	}
	if err := checkGameplayTransport(srv); err != nil {
		return AssignResult{}, fmt.Errorf("assign map: %w", err)
	}

	token, err := GenerateJoinTokenCharacter(userID, srv.ServerID, characterID, gameID, joinKeys)
	if err != nil {
		return AssignResult{}, fmt.Errorf("assign map: %w", err)
	}

	// Read the jti back out of the token we just minted (SignWithServer
	// generates it internally). Verifying our own fresh token cannot fail
	// unless the keyring is broken, in which case the token is unusable anyway.
	claims, err := joinKeys.Verify(token)
	if err != nil {
		return AssignResult{}, fmt.Errorf("assign map: read back jti: %w", err)
	}

	return AssignResult{
		ServerID:        srv.ServerID,
		ServerAddr:      srv.Addr,
		JoinToken:       token,
		Transport:       srv.Transport,
		JTI:             claims.Jti,
		ServerPublicKey: identityKeyOf(srv),

		ServerSglID:          srv.SglID,
		ServerEngineContract: srv.EngineContract,
		Compat:               decision,
	}, nil
}
