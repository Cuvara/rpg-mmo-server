package messages

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ErrInvalidMsgType marks an envelope whose type is 0.
//
// Zero is not a message type in either encoding, and it is the value a Protobuf
// decode leaves behind when the bytes never carried field 1 at all — which is
// what arbitrary non-JSON data looks like. Treating it as an error is what makes
// decoding fail closed instead of yielding a typeless envelope.
var ErrInvalidMsgType = errors.New("invalid message type 0")

// ErrUnknownHandle is returned when a snapshot references an interned entity
// handle the receiver has no binding for.
//
// This is not a decode failure — the bytes were well formed. It means the two
// sides disagree about what a handle means, i.e. the receiver has lost state the
// sender assumed it had. Guessing is the one thing a receiver must not do: it
// would attribute an update to the wrong entity, producing wrong state rather
// than absent state, which is far harder to notice.
//
// The correct response is to request a keyframe (MsgResync). A keyframe
// re-introduces every binding and resets the handle space on both sides, so it
// repairs the disagreement whatever caused it.
var ErrUnknownHandle = errors.New("snapshot references an unknown entity handle")

// MsgType identifies the type of message in an Envelope.
type MsgType uint8

const (
	MsgAuth            MsgType = iota + 1 // client -> gateway
	MsgAuthResp                           // gateway -> client
	MsgEnterWorld                         // client -> gateway
	MsgEnterWorldResp                     // gateway -> client
	MsgJoinToken                          // client -> gameserver
	MsgJoinTokenResp                      // gameserver -> client
	MsgInput                              // client -> gameserver (per tick)
	MsgSnapshot                           // gameserver -> client (per tick)
	MsgDisconnect                         // either direction
	MsgResync                             // client -> gameserver (request a full keyframe)
	_                                     // 11: reserved
	_                                     // 12: reserved
	MsgTransferMap                        // client -> gameserver (request map transfer)
	MsgTransferMapResp                    // gameserver -> client (transfer result)
	MsgPing            MsgType = 11       // either direction (heartbeat)
	MsgPong            MsgType = 12       // either direction (heartbeat reply)
	// 13 and 14 are reserved for MsgTransferMap/Resp.
	MsgKick MsgType = 15 // server -> client (forced disconnect with reason)

	// Sealed-session handshake, GAMEPLAY HOP ONLY. See
	// backend/docs/SEALED-FRAMING.md. Both are sent in the clear, immediately
	// after MsgJoinToken and before any sealed frame — there is no key yet,
	// which is what they exist to establish.
	//
	// 16/17 stay inside the one-byte varint range, and 18-31 are left clear for
	// the gateway hop's own handshake once ADR-22 settles it.
	MsgSealedClientHello MsgType = 16 // client -> gameserver
	MsgSealedServerHello MsgType = 17 // gameserver -> client

	// Generic gameplay channel, protocol version 3 (ADR-30). 18-31 stay clear for
	// the gateway hop's handshake. The payload of each opcode is defined in
	// Shared.GameLogic's gameplay.proto, not here: a new command never changes
	// this package.
	MsgCommand       MsgType = 32 // client -> gameserver (CommandRequest)
	MsgCommandResult MsgType = 33 // gameserver -> client (CommandResult)
	MsgServerPush    MsgType = 34 // gameserver -> client (ServerPush)
)

// SealedClientHello opens the sealed-session handshake on the gameplay hop.
type SealedClientHello struct {
	// PublicKey is a 32-byte ephemeral X25519 public key, fresh per connection.
	// Reusing one across sessions forfeits forward secrecy, which is the whole
	// reason this exchange exists rather than a derived key.
	PublicKey []byte `json:"public_key,omitempty"`
}

// SealedServerHello answers it and proves the server holds this session's
// join-token-derived material.
type SealedServerHello struct {
	// PublicKey is a 32-byte ephemeral X25519 public key, fresh per connection.
	PublicKey []byte `json:"public_key,omitempty"`

	// Binding is HMAC-SHA256 over the handshake transcript. Both ephemeral
	// public keys are inside it, which is what stops a man in the middle:
	// substituting a key changes the transcript, so a replayed binding no longer
	// verifies. Compare it in constant time.
	Binding []byte `json:"binding,omitempty"`

	// Error is set when the server refuses. A client MUST NOT retry without
	// encryption — there is no cleartext fallback by design.
	Error string `json:"error,omitempty"`

	// ServerSignature is a 64-byte Ed25519 signature over
	//
	//	"cuvara/sealed-identity/v1" || 0x00 || transcript || 0x00 || identity_public
	//
	// made with the server's PER-POD identity key (ADR-25). The transcript
	// inside it is byte-identical to the one Binding covers — this wraps that
	// transcript, it does not change it, so ADR-22's vectors stay valid.
	//
	// It replaces Binding for real clients. Binding is a symmetric MAC under
	// JOIN_TOKEN_SECRET, so a client able to check it could forge join tokens;
	// this needs only the public half, which the gateway delivers in
	// EnterWorldResponse.ServerPublicKey. Both fields are sent: Binding still
	// serves the harnesses that hold the secret, and giving one field number two
	// meanings is how two versions silently disagree about a byte.
	ServerSignature []byte `json:"server_signature,omitempty"`
}

// Encoding selects how an Envelope and its payload are serialized.
//
// Both encodings share the same framing ([4-byte big-endian length][body]) and
// the same MsgType space, so they are interchangeable on a per-connection basis
// and the transport layer never has to know which is in use.
type Encoding uint8

const (
	// EncodingJSON is the legacy encoding: {"type":N,"payload":{...}}.
	EncodingJSON Encoding = iota
	// EncodingProto is the Protobuf encoding generated from shared/proto/wire.proto.
	EncodingProto
)

// String implements fmt.Stringer.
func (e Encoding) String() string {
	switch e {
	case EncodingJSON:
		return "json"
	case EncodingProto:
		return "proto"
	default:
		return fmt.Sprintf("Encoding(%d)", uint8(e))
	}
}

// ParseEncoding maps a flag/env string onto an Encoding.
func ParseEncoding(s string) (Encoding, error) {
	switch s {
	case "json", "":
		return EncodingJSON, nil
	case "proto", "protobuf":
		return EncodingProto, nil
	default:
		return 0, fmt.Errorf("unknown wire encoding %q (want \"json\" or \"proto\")", s)
	}
}

// Envelope is the top-level wire message. Type selects the payload schema.
//
// Payload holds the already-serialized inner message, encoded according to Enc.
// For EncodingJSON that is raw JSON (so it marshals inline, not base64, keeping
// wire compatibility with non-Go implementations); for EncodingProto it is the
// Protobuf binary encoding of the corresponding wire.proto message.
//
// Enc is transport metadata, not a wire field: it is set by Decode from the
// bytes actually observed and consumed by Encode to decide how to write. It is
// never itself serialized in either encoding.
type Envelope struct {
	Type    MsgType
	Payload []byte
	Enc     Encoding
}

// envelopeJSON is the on-the-wire JSON shape of an Envelope. It exists so that
// Envelope can carry the Enc field without that field leaking into the JSON.
type envelopeJSON struct {
	Type    MsgType         `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// MarshalJSON emits the legacy {"type":N,"payload":{...}} shape.
func (e Envelope) MarshalJSON() ([]byte, error) {
	payload := json.RawMessage(e.Payload)
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	return json.Marshal(envelopeJSON{Type: e.Type, Payload: payload})
}

// UnmarshalJSON parses the legacy {"type":N,"payload":{...}} shape.
func (e *Envelope) UnmarshalJSON(data []byte) error {
	var raw envelopeJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	e.Type = raw.Type
	e.Payload = raw.Payload
	e.Enc = EncodingJSON
	return nil
}

// UnmarshalPayload decodes this envelope's payload into a concrete message type,
// using whichever encoding the envelope arrived in.
//
// This is a method rather than a free function precisely so that a caller cannot
// decode a Protobuf payload as JSON by forgetting to thread the encoding
// through: the encoding travels with the bytes.
func (e Envelope) UnmarshalPayload(v any) error {
	switch e.Enc {
	case EncodingProto:
		return unmarshalProtoPayload(e.Payload, v)
	default:
		return json.Unmarshal(e.Payload, v)
	}
}

// --- Inner message types ---
//
// These stay plain Go structs rather than becoming aliases for the generated
// Protobuf types. They are the domain representation every caller already uses,
// they carry no generated-code baggage (no mutex, no reflection state, cheap to
// copy and compare), and keeping them lets a single codebase speak both
// encodings. shared/messages/proto.go converts them to and from the generated
// types; that conversion is the only place the two representations meet.

// WireProtocolVersion is the version of the wire schema this build implements.
//
// It names the SEMANTICS of shared/proto/wire.proto — what the fields mean — not
// its shape and not its encoding. Shape is self-describing (proto3 skips unknown
// fields) and encoding is sniffed from byte 0; neither catches two peers that
// parse every byte and disagree about what a field means, which is the failure
// this number exists to make loud.
//
// Bump it for: reusing or renumbering a field, removing a field a receiver acts
// on, changing the meaning/units/reference frame of an existing field, changing
// the snapshot state machine (handle lifecycle, keyframe reset, the delta
// "changed" rule, the normative merge algorithm), or adding something a receiver
// MUST act on to stay correct. Do NOT bump for self-describing optional presence
// when old peers safely decode the same field's default and keep their prior
// absent-value behavior; the server can then roll out before upgraded receivers.
// F5-WIRE-SPEED records the Lead's explicit ruling that publishing effective
// rather than base speed is safe at version 3: tag, float units and legacy
// decoding remain the same, and old receivers keep their prior zero fallback.
//
// The full contract, including the migration path for unversioned peers, is in
// shared/proto/wire.proto under "Protocol version", and normatively in
// gameserver-dotnet/docs/API.md. C# mirrors this constant in
// GameServer/Net/WireProtocol.cs and the Unity client in
// Runtime/Protocol/WireProtocolVersion.cs; no language can be authoritative for
// the other two, so each pins the value and tests assert it here.
const WireProtocolVersion uint32 = 3

// ProtocolVersionUnversioned is the wire value meaning "this peer does not
// advertise a version" — a peer built before the field existed.
//
// proto3 elides a zero uint32, so an absent field and an explicit 0 are the same
// bytes. Real versions therefore start at 1 and 0 is permanently reserved for
// "unknown", exactly as ENTITY_TYPE_UNSPECIFIED reserves 0 in the entity-type
// enum. A receiver must not read 0 as "version zero".
const ProtocolVersionUnversioned uint32 = 0

// ReasonProtocolVersionMismatch is the named reason a peer is refused for
// speaking a different wire protocol version.
//
// It travels in the `error` field of AuthResponse or JoinTokenResponse and
// follows the existing machine-readable reason convention ("duplicate_login",
// "server_shutdown", "session_expired", "rate_limited"). The point of the whole
// version handshake is that this string appears instead of a parse error, a
// silent close, or — worst — a successful connection that is confidently wrong.
const ReasonProtocolVersionMismatch = "protocol_version_mismatch"

// ReasonSglVersionMismatch is the named reason a game server refuses a join
// whose JoinTokenRequest.SglID differs from its own Shared.GameLogic content
// id, or is empty while the server runs with GAMESERVER_REQUIRE_SGL_ID=1. It
// travels in JoinTokenResponse.Error, and the gateway now uses it in
// EnterWorldResponse.Error, next to the server's own SglID. The game server and
// gateway own the check; this constant lets Go clients (integration tests,
// smoketest, loadtest) match the string without retyping it.
const ReasonSglVersionMismatch = "sgl_version_mismatch"

// ReasonEngineContractMismatch is the named reason the gateway refuses an
// EnterWorldRequest whose engine contract is incompatible with the selected
// game server's contract. It travels in EnterWorldResponse.Error.
const ReasonEngineContractMismatch = "engine_contract_mismatch"

// AuthRequest is sent by the client to authenticate with the gateway.
type AuthRequest struct {
	Token string `json:"token"`
	// ProtocolVersion is the wire schema version this client implements.
	// 0 means "not advertised" (a client predating the field); the gateway
	// admits or refuses that according to --min-protocol-version.
	ProtocolVersion uint32 `json:"protocol_version,omitempty"`
}

// AuthResponse is the gateway's reply to an auth request.
type AuthResponse struct {
	OK     bool   `json:"ok"`
	UserID string `json:"user_id,omitempty"`
	Error  string `json:"error,omitempty"`
	// ProtocolVersion is the gateway's own wire schema version, echoed so a new
	// client can detect an OLD gateway: one predating this field replies with 0,
	// and that 0 is the client's only signal that its version was never checked.
	// Sent on rejection too — a client refused for a mismatch has to be told
	// which version it failed against.
	ProtocolVersion uint32 `json:"protocol_version,omitempty"`
}

// EnterWorldRequest asks the gateway to assign a game server.
//
// PartyID selects between the two things this one message can ask for, and
// ADR-26 decision 1 is why there is only one message rather than two:
//
//	empty     -> a MAP server for MapID, the flow that has always existed.
//	non-empty -> a DUNGEON INSTANCE of the content named by MapID, for this
//	             party. The first member's request allocates a pod; every later
//	             member is handed the SAME address, because the instance is keyed
//	             by the party and not by the content (ADR-26 decision 2).
//
// omitempty on PartyID keeps the JSON encoding byte-identical for map requests,
// so a pre-ADR-26 peer and this one produce the same bytes for the same map
// entry — the field is additive in both encodings, not just in Protobuf.
type EnterWorldRequest struct {
	MapID   string `json:"map_id"`
	PartyID string `json:"party_id,omitempty"`

	// CharacterID selects the character to play (ADR-31, protocol version 3).
	// The gateway does not trust it: it must equal the `cid` claim Nakama put in
	// the gateway token, which is where ownership was checked. Empty means the
	// account's default character, the behaviour of every older client.
	CharacterID string `json:"character_id,omitempty"`

	// SglID is the Shared.GameLogic content id this client was built against.
	// Empty means "not advertised"; the gateway admits and counts it unless
	// --require-sgl-id is enabled. A different non-empty id is refused with
	// ReasonSglVersionMismatch. Additive; no WireProtocolVersion bump.
	SglID string `json:"sgl_id,omitempty"`

	// EngineContract is the client's MAJOR.MINOR engine contract. Empty means
	// "not advertised"; the gateway admits and counts it unless --require-sgl-id
	// is enabled. When both sides advertise it, MAJOR must match and the server
	// MINOR must be at least the client's MINOR. Additive; no version bump.
	EngineContract string `json:"engine_contract,omitempty"`
}

// EnterWorldResponse contains the game server address and join token.
//
// Transport names the realtime gameplay transport the target game server
// speaks. It is always "kcp" on a successful assignment; a client treats any
// other value, including empty, as a failed join (no fallback).
type EnterWorldResponse struct {
	ServerAddr string `json:"server_addr,omitempty"`
	JoinToken  string `json:"join_token,omitempty"`
	Transport  string `json:"transport,omitempty"`
	Error      string `json:"error,omitempty"`

	// ServerPublicKey is the target game server's 32-byte Ed25519 IDENTITY key,
	// generated by that pod at startup and carried here from its registry entry
	// (ADR-25). It verifies SealedServerHello.ServerSignature on the gameplay
	// hop.
	//
	// It adds no new trust relationship — the client already takes ServerAddr
	// from this message on the same authority, and an attacker who can rewrite
	// ServerAddr redirects the player anyway. It also inherits that authority
	// exactly: this hop is plaintext in every environment today, so a client
	// that checks a signature against this key has learned that the peer holds
	// THIS key, not that this key is the real server's. See the schema comment
	// on wire.proto's server_public_key, and sealed.ClientResult.
	//
	// Empty when the registry entry has no key: an older game server, or an
	// entry written before ADR-25.
	ServerPublicKey []byte `json:"server_public_key,omitempty"`

	// ServerSglID is the selected game server's Shared.GameLogic content id,
	// echoed on success and every refusal so the client can name both builds.
	// Empty means the server did not advertise it.
	ServerSglID string `json:"server_sgl_id,omitempty"`

	// ServerEngineContract is the selected game server's MAJOR.MINOR engine
	// contract, echoed on success and every refusal. Empty means it was not
	// advertised and the contract was not checked.
	ServerEngineContract string `json:"server_engine_contract,omitempty"`
}

// JoinTokenRequest is sent by the client to authenticate with a game server.
type JoinTokenRequest struct {
	Token string `json:"token"`
	// ProtocolVersion is the wire schema version this client implements.
	//
	// Checked by the game server INDEPENDENTLY of the gateway's check on
	// AuthRequest. Under ADR-3 these are two connections to two separately
	// deployed processes, and the gateway never carries a snapshot — so "the
	// gateway accepted it" says nothing about whether this client can read what
	// this game server encodes.
	ProtocolVersion uint32 `json:"protocol_version,omitempty"`
	// SglID is the Shared.GameLogic content id this client was built against
	// (SglIdentity.Id, "sgl1-sha256:<hex>"). The game server admits an equal id,
	// refuses a different one with ReasonSglVersionMismatch, and treats empty as
	// "not advertised" (a client predating the field): admitted and counted
	// unless GAMESERVER_REQUIRE_SGL_ID=1. Additive; no WireProtocolVersion bump.
	SglID string `json:"sgl_id,omitempty"`
}

// JoinTokenResponse confirms whether the join was accepted.
// The game server — not the gateway — produces this message; the Go side only
// ever decodes it (integration tests, smoketest, loadtest clients).
type JoinTokenResponse struct {
	OK     bool   `json:"ok"`
	UserID string `json:"user_id,omitempty"`
	Error  string `json:"error,omitempty"`
	// TickRate is the CRITICAL simulation rate in Hz that the client must predict
	// at. 0 means "not supplied" (a pre-0.x server); a client seeing 0 must refuse
	// to predict rather than assume 15, which is the silent desync #93 closes.
	TickRate uint32 `json:"tick_rate,omitempty"`
	// ProtocolVersion is the game server's own wire schema version, echoed so a
	// new client can detect an OLD game server. Unlike TickRate this is sent on
	// a rejected join too: a client refused for a version mismatch must be told
	// which version it failed against, or the refusal is as opaque as the parse
	// error it replaces.
	ProtocolVersion uint32 `json:"protocol_version,omitempty"`
	// CharacterID is the character this connection plays, from the join token's
	// `cid` claim. Empty on a rejected join and from an older server.
	CharacterID string `json:"character_id,omitempty"`
	// SglID is the game server's own Shared.GameLogic content id, echoed on
	// success AND on every refusal: a client refused for a build mismatch must
	// learn which build it failed against. Empty means an old server that does
	// not advertise it.
	SglID string `json:"sgl_id,omitempty"`
}

// InputMessage carries player input for one tick.
type InputMessage struct {
	Tick           uint64  `json:"tick"`
	MoveX          float32 `json:"move_x"`
	MoveY          float32 `json:"move_y"`
	AttackTargetID string  `json:"attack_target_id,omitempty"`

	// AbilityID is the content id of the ability the player is using this tick,
	// or 0 for none. Ability ids are allocated from 1 by the content validator
	// for exactly that reason: proto3 elides a zero, so id 0 and "sent no
	// ability" would be identical bytes.
	//
	// This is a REQUEST. The server validates it against the content set, the
	// caster and its cooldown, and the only report of the outcome is what comes
	// back in the snapshot.
	AbilityID uint32 `json:"ability_id,omitempty"`

	// AbilityTargetID is the target entity for an entity-targeted ability. Same
	// id space as AttackTargetID — a server-side entity id, never a handle.
	AbilityTargetID string `json:"ability_target_id,omitempty"`

	// AimX/AimY are an aim POINT in world coordinates for a ground-targeted
	// ability, unlike MoveX/MoveY which are a direction. Read only when AbilityID
	// is non-zero; the world origin is a legitimate aim point, so (0,0) does not
	// mean "not aimed".
	AimX float32 `json:"aim_x,omitempty"`
	AimY float32 `json:"aim_y,omitempty"`

	// --- Protocol version 3 (ADR-28, ADR-29) ---

	// AimZ is the height of the aim point; x/y are the ground plane and z is up.
	AimZ float32 `json:"aim_z,omitempty"`
	// RenderTick/RenderAlpha are the instant the client was rendering remote
	// entities at. Lag compensation rewinds hit targets there, clamped to the
	// server's maximum rewind. RenderTick 0 means "not sent": no rewind.
	RenderTick  uint64  `json:"render_tick,omitempty"`
	RenderAlpha float32 `json:"render_alpha,omitempty"`
	// Jump requests a jump this tick; ignored unless the character is grounded.
	Jump bool `json:"jump,omitempty"`
	// SpawnSeq numbers a projectile this input fires so the client can match its
	// prediction to the server entity. 0 when the input fires nothing.
	SpawnSeq uint32 `json:"spawn_seq,omitempty"`
}

// SnapshotMessage is a world state update sent to the client.
//
// Snapshots are either KEYFRAMES (Full=true — Entities is the complete AOI set)
// or DELTAS (Full=false — Entities holds only entities that changed since the
// previous snapshot sent to this connection, and Removed lists entities that
// left the AOI or the world). A client reconstructs full state by applying
// deltas onto the last keyframe; see SnapshotState.
//
// All added fields are omitempty, so a pre-delta client that only reads Tick and
// Entities keeps working against a server that only ever sends keyframes.
type SnapshotMessage struct {
	Tick uint64 `json:"tick"`
	// AckTick is the highest client input tick the server has accepted for the
	// receiving player. It is the value the client reconciles its prediction
	// against. Zero means "no input accepted yet".
	AckTick uint64 `json:"ack_tick,omitempty"`
	// Full marks this snapshot as a keyframe: Entities is the authoritative,
	// complete AOI set and the client must discard anything not listed.
	Full     bool             `json:"full,omitempty"`
	Entities []EntitySnapshot `json:"entities"`
	// Removed lists entity IDs that left the AOI (or the world) since the last
	// snapshot. Only meaningful on deltas; always empty on keyframes.
	Removed []string `json:"removed,omitempty"`

	// Events are the edge-triggered occurrences the reported tick produced, in
	// the order the simulation produced them. Empty on most snapshots.
	//
	// They ride the snapshot rather than taking a message type of their own
	// because entity ids are interned PER CONNECTION and the table resets at
	// every keyframe: a separate message would either carry full string ids on
	// the hottest message class in combat, or resolve handles against a table
	// whose lifetime it does not share — a race that attributes damage to the
	// wrong entity.
	//
	// Sent on deltas and keyframes alike and NEVER re-sent. A keyframe restates
	// the world's state because a client may have missed a delta; it does not
	// restate its history.
	Events []GameEvent `json:"events,omitempty"`

	// AckAppliedTick is the server base tick on which the input acknowledged by
	// AckTick was APPLIED - the tick whose input drain accepted it. AckTick is a
	// CLIENT tick and Tick a SERVER tick; their offset, AckTick - AckAppliedTick,
	// is what lets a client compare this snapshot with the matching entry of its
	// prediction history instead of the entry at client tick Tick. Zero means
	// "not sent" (protocol 2 peer, older server, no input accepted yet) and
	// receivers fall back to the previous behaviour.
	AckAppliedTick uint64 `json:"ack_applied_tick,omitempty"`
}

// GameEventType is the kind of an edge-triggered occurrence. Numbers are FROZEN
// and mirror the wire enum; 0 means "not sent" and a receiver must ignore an
// event whose type it does not recognise rather than guess.
type GameEventType int

const (
	GameEventUnspecified GameEventType = 0
	GameEventDamage      GameEventType = 1
	GameEventHeal        GameEventType = 2
	GameEventDeath       GameEventType = 3
	GameEventAbilityCast GameEventType = 4
	GameEventXPGain      GameEventType = 5
	GameEventLevelUp     GameEventType = 6

	// Protocol version 3.
	GameEventStatusApplied GameEventType = 7
	GameEventStatusRemoved GameEventType = 8
	GameEventProjectileHit GameEventType = 9
)

// GameEvent is one occurrence, addressed by the same interned handles the
// surrounding snapshot uses.
//
// Source/Target are 0 for "no such participant, or not visible to you" — a
// player who can see the victim but not the attacker still gets the number, and
// the alternative is a health bar that drops with no explanation. SourceID and
// TargetID carry full ids and are populated ONLY by a non-interning sender (the
// legacy JSON encoding), mirroring EntitySnapshot's own ID/Handle duality.
type GameEvent struct {
	Type GameEventType `json:"type,omitempty"`

	Source uint32 `json:"source,omitempty"`
	Target uint32 `json:"target,omitempty"`

	SourceID string `json:"source_id,omitempty"`
	TargetID string `json:"target_id,omitempty"`

	// Amount is the magnitude: damage dealt, health restored, experience gained,
	// level reached. Meaning is per Type.
	Amount int32 `json:"amount,omitempty"`

	// AbilityID is the ability involved, 0 for none.
	AbilityID uint32 `json:"ability_id,omitempty"`

	// Flags: bit 0 critical, bit 1 immune/fully mitigated, bit 2 periodic.
	Flags uint32 `json:"flags,omitempty"`

	// EffectID is the status effect involved (applied, removed, or the periodic
	// source of a tick), 0 for none. Protocol version 3.
	EffectID uint32 `json:"effect_id,omitempty"`
}

// EntitySnapshot is a single entity's visible state.
//
// Handle is a per-connection alias for ID on the Protobuf wire, valid until the
// next keyframe. On a message that introduces a handle both fields are set; on
// later mentions only Handle is. Zero means "not interned".
//
// The JSON encoding never interns — Handle is omitted there and ID is always
// present — so a pre-interning client is unaffected.
type EntitySnapshot struct {
	ID     string  `json:"id"`
	Type   string  `json:"type"`
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	HP     int     `json:"hp"`
	MaxHP  int     `json:"max_hp"`
	Handle uint32  `json:"-"`

	// Speed is effective movement speed in world units per second, for client-side
	// prediction. Protobuf field presence distinguishes absent (unknown/old sender)
	// from present zero (immobile). Legacy JSON receivers that treat non-positive
	// speed as missing keep the historical absent-value behavior. This Go DTO keeps
	// Speed scalar, so its protobuf conversion cannot preserve absent versus present
	// zero; Go consumers needing that distinction must use the generated wire type
	// or add an explicit presence field before forwarding snapshots to a client.
	Speed float32 `json:"speed"`

	// FacingBrad is the entity's facing as 16-bit binary radians BIASED BY ONE:
	// 0 means "not sent", and a real facing is (brad-1)*2*Pi/65536 radians
	// counter-clockwise from +X. Use FacingBradFromRadians /
	// RadiansFromFacingBrad rather than doing the arithmetic at call sites.
	//
	// The bias exists because 0.0 radians is a legitimate facing (due east), so a
	// plain float would make "east" and "not sent" the same bytes under proto3's
	// zero elision. Speed uses explicit optional presence; facing encodes its
	// sentinel in the value. `omitempty` keeps an unset facing off
	// the JSON wire too, so both encodings spell "not sent" the same way.
	FacingBrad uint32 `json:"facing_brad,omitempty"`

	// Action is what the entity is doing, for animation selection.
	//
	// Zero (ActionUnspecified) means "not sent", NEVER "idle" — idle is 1. A
	// receiver must keep whatever it was showing rather than falling back to idle,
	// or an old server freezes every entity into an idle pose.
	//
	// Carried as an integer in JSON as well as Protobuf. Unlike `type`, this field
	// has no pre-enum string form to stay compatible with, so both encodings carry
	// the same value and there is no second convention to remember.
	Action EntityAction `json:"action,omitempty"`

	// ActionSeq is the retrigger counter for Action. It CHANGES every time the
	// entity enters an action, including re-entering the one it is already in;
	// 0 means "not sent".
	//
	// Action is level-triggered, so two attacks in a row are identical bytes and
	// an animator driven from it alone plays the swing once. Only the server
	// knows an action was re-entered, so the edge is manufactured here or it does
	// not exist anywhere.
	//
	// A receiver retriggers on INEQUALITY, never on increase: the counter wraps
	// at 2^32 and resets on restart or respawn, so a greater-than test stops
	// retriggering for four billion actions after a single wrap.
	ActionSeq uint32 `json:"action_seq,omitempty"`

	// ChangedFields is the field-level delta mask (protocol version 2); 0 means
	// every field is present. See wire.proto for the bit assignments.
	ChangedFields uint32 `json:"changed_fields,omitempty"`

	// --- Protocol version 3 (ADR-28..30), sent only to version 3 peers ---

	// Z is height above the ground plane; X/Y keep their version 2 meaning.
	Z float32 `json:"z,omitempty"`
	// VelX/VelY/VelZ are velocity in units per second, for extrapolating
	// projectiles and airborne characters between snapshots.
	VelX float32 `json:"vel_x,omitempty"`
	VelY float32 `json:"vel_y,omitempty"`
	VelZ float32 `json:"vel_z,omitempty"`
	// Owner is the interned handle of the owning entity (a projectile's caster).
	Owner uint32 `json:"owner,omitempty"`
	// OwnerID is Owner's full id for the non-interning JSON encoding.
	OwnerID string `json:"owner_id,omitempty"`
	// SpawnSeq echoes InputMessage.SpawnSeq to the owner's connection only.
	SpawnSeq uint32 `json:"spawn_seq,omitempty"`
	// Stats is the extensible stat block: complete on a keyframe or first
	// introduction, changed entries only on a delta (StatsRemoved lists ids that
	// no longer exist).
	Stats        []StatValue `json:"stats,omitempty"`
	StatsRemoved []uint32    `json:"stats_removed,omitempty"`
	// Statuses are active status effects with the same complete/delta rule.
	Statuses        []StatusEffect `json:"statuses,omitempty"`
	StatusesRemoved []uint32       `json:"statuses_removed,omitempty"`
}

// StatValue is one entry of the stat block. StatID is a content id, from 1.
type StatValue struct {
	StatID uint32 `json:"stat_id"`
	Value  int32  `json:"value"`
}

// StatusEffect is one active effect on an entity. EffectID is a content id;
// ExpiresTick 0 means "until removed"; Source is an interned handle, 0 for none.
type StatusEffect struct {
	EffectID    uint32 `json:"effect_id"`
	Stacks      uint32 `json:"stacks,omitempty"`
	ExpiresTick uint64 `json:"expires_tick,omitempty"`
	Source      uint32 `json:"source,omitempty"`
}

// CommandRequest is a discrete gameplay request on the generic channel
// (MsgCommand, protocol version 3). Seq is client-chosen from 1 and echoed in
// the CommandResult; Opcode names a payload schema in Shared.GameLogic's
// gameplay.proto, from 1.
type CommandRequest struct {
	Seq     uint32 `json:"seq"`
	Opcode  uint32 `json:"opcode"`
	Payload []byte `json:"payload,omitempty"`
}

// CommandResult answers exactly one CommandRequest. Error is a machine-readable
// reason when OK is false.
type CommandResult struct {
	Seq     uint32 `json:"seq"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Payload []byte `json:"payload,omitempty"`
}

// ServerPush is an unsolicited server -> client gameplay message, addressed by
// opcode in the CommandRequest space.
type ServerPush struct {
	Opcode  uint32 `json:"opcode"`
	Payload []byte `json:"payload,omitempty"`
}

// DisconnectMessage ends a session politely. Both encodings accept an empty
// payload here, which is what every current sender emits.
type DisconnectMessage struct {
	Reason string `json:"reason,omitempty"`
}

// ResyncRequest asks the game server to make the next snapshot a full keyframe.
// It carries no fields.
type ResyncRequest struct{}

// TransferMapRequest is sent by the client to request a map transfer.
// The game server validates, saves state, and disconnects the client so it can
// reconnect through the gateway to the new map's server via the existing
// MsgEnterWorld flow.
type TransferMapRequest struct {
	MapID string `json:"map_id"`
}

// TransferMapResponse is the game server's reply to a transfer request.
type TransferMapResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// PingMessage is a heartbeat probe. The sender fills Timestamp with its own
// monotonic time in milliseconds; the receiver echoes it back in a PongMessage
// so the sender can measure RTT.
type PingMessage struct {
	Timestamp int64 `json:"timestamp"`
}

// PongMessage is the reply to a PingMessage. Timestamp echoes the sender's
// value unchanged; ServerTime is the responder's wall clock in milliseconds
// since the Unix epoch.
type PongMessage struct {
	Timestamp  int64 `json:"timestamp"`
	ServerTime int64 `json:"server_time"`
}

// KickMessage is sent server -> client to force a disconnect with a reason.
// Reasons are machine-readable strings, not user-facing text.
type KickMessage struct {
	Reason string `json:"reason"`
}
