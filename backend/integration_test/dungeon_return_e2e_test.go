//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/transfer"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// The ADR-26 dungeon lifecycle end to end, on real processes: one in-process
// gateway, one C# game server in map mode and one in dungeon mode, both on ONE
// PostgreSQL game-state database this test starts with docker.
//
// What is under test is the part no unit test can see: the two game servers
// never talk to each other, and the only thing carrying the player from the map
// into the instance and back is the player_states row they share. ADR-26
// decision 4 defines the "checkpoint" as the player at the instance boundary
// (saved on the way in and on the way out), decision 5 says a dungeon server
// writes HP only and never map_id or position, decision 6 says the instance
// ends itself once it empties, and decision 7 says the return is the existing
// MsgTransferMap followed by a plain MsgEnterWorld. If any one of those is
// wrong, the player comes home at the spawn point, with the wrong HP, or the pod
// stays Allocated forever.

const (
	dungeonReturnMapID       = "map_01"
	dungeonReturnContentID   = dotnetMapID // the dungeon content the matchmaking test uses
	dungeonReturnMapServer   = "dungeon-return-map-gs"
	dungeonReturnDungeonSrv  = "dungeon-return-dungeon-gs"
	dungeonReturnPartyID     = "party-dungeon-return"
	dungeonReturnShutdownLog = "no reconnect hold is pending; shutting down"

	// The map server's spawn scatter is ServerDefaults.SpawnScatter (3 world
	// units) around the spawn point (0,0). The player walks at least twice
	// that far from where it spawned, so a position restored on return cannot
	// be mistaken for a fresh spawn.
	dungeonReturnWalk = 8.0

	// Tolerance for a position compared across the wire and the database: the
	// value is a float32 on both sides, but snapshot encoding may quantise.
	dungeonReturnPosEpsilon = 0.05
)

// TestDungeonReturn_OriginRestoredThroughInstance walks one player map_01 ->
// dungeon (party) -> map_01 through the real gateway and asserts what the
// player and the database see at each boundary.
func TestDungeonReturn_OriginRestoredThroughInstance(t *testing.T) {
	pg := startEphemeralPostgres(t)
	dsn := pg.DSN()
	enc := messages.EncodingProto

	// Enemies off on both servers: the only HP change in this test must be the
	// one it makes, so the HP asserted on return is a known value rather than
	// whatever a mob did in the meantime. The map server boots first so the two
	// processes never run the schema migration concurrently.
	mapGS := startDotnetGameServerProcess(t,
		[]string{"--server-id", dungeonReturnMapServer, "--map-id", dungeonReturnMapID},
		[]string{"GAME_DB_URL=" + dsn, "GAMESERVER_ENEMIES=false"}, true)

	// Spawn scatter 0 in the dungeon only: both party members land on the spawn
	// point, inside each other's attack range, so the HP change is one attack.
	dungeonStatusPort := freeTCPPort(t)
	dungeonGS := startDotnetGameServerProcess(t,
		[]string{"--mode", "dungeon", "--server-id", dungeonReturnDungeonSrv, "--map-id", dungeonReturnContentID,
			"--metrics-addr", fmt.Sprintf("127.0.0.1:%d", dungeonStatusPort)},
		[]string{"GAME_DB_URL=" + dsn, "GAMESERVER_ENEMIES=false", "GAMESERVER_SPAWN_SCATTER=0"}, true)

	const player = "dungeon-return-player"
	const mate = "dungeon-return-mate"
	party := staticParty{partyID: dungeonReturnPartyID, members: map[string]bool{player: true, mate: true}}
	alloc := &matchmakingAllocator{info: storage.ServerInfo{
		ServerID: dungeonReturnDungeonSrv, GameID: "cuvara", MapID: dungeonReturnContentID,
		Addr: dungeonGS.Addr, Transport: "kcp", Capacity: 16,
	}}
	gwAddr := startMatchmakingGateway(t, party, alloc)
	// The map server is a live server for map_01, so the gateway must route the
	// plain map entries to it without ever calling the allocator.
	if err := alloc.reg.Register(context.Background(), storage.ServerInfo{
		ServerID: dungeonReturnMapServer, GameID: "cuvara", MapID: dungeonReturnMapID,
		Addr: mapGS.Addr, Transport: "kcp", Capacity: 16,
	}); err != nil {
		t.Fatalf("register map server: %v", err)
	}

	// One gateway connection for the whole trip, as the shipped client keeps it.
	gw := dialAndAuth(t, gwAddr, player, enc)
	defer gw.Close()

	// --- 1. Join map_01 and walk to a known position away from the spawn. ---
	enterMap := enterWorldFor(t, gw, enc, dungeonReturnMapID, "")
	if enterMap.ServerAddr != mapGS.Addr {
		t.Fatalf("map_01 entry routed to %s, want the map server %s", enterMap.ServerAddr, mapGS.Addr)
	}
	onMap := connectAndJoin(t, enterMap, enc, "player on map_01")
	mapState := messages.NewSnapshotState()
	spawn := waitForSelf(t, onMap, mapState, player, "player's own entity on map_01",
		func(messages.EntitySnapshot) bool { return true })
	t.Logf("spawned on map_01 at (%.2f, %.2f) hp=%d/%d", spawn.X, spawn.Y, spawn.HP, spawn.MaxHP)

	// The server consumes inputs per tick, so one MoveX input moves the player
	// only a fraction of a second: keep sending a fresh input (incrementing Tick)
	// on every snapshot until the player has walked far enough, then stop.
	var walkTick uint64 = 1
	sendInput(t, onMap, enc, messages.InputMessage{Tick: walkTick, MoveX: 1})
	waitForSelf(t, onMap, mapState, player, fmt.Sprintf("player walking %.0f units in +X", dungeonReturnWalk),
		func(e messages.EntitySnapshot) bool {
			// Both: far from where it spawned AND far from the spawn point, so the
			// origin cannot sit inside the scatter radius whichever way it spawned.
			if float64(e.X-spawn.X) >= dungeonReturnWalk && float64(e.X) >= dungeonReturnWalk {
				return true
			}
			walkTick++
			sendInput(t, onMap, enc, messages.InputMessage{Tick: walkTick, MoveX: 1})
			return false
		})
	walkTick++
	sendInput(t, onMap, enc, messages.InputMessage{Tick: walkTick})
	origin := waitForStillSelf(t, onMap, mapState, player, "player standing still on map_01")
	if dist := math.Hypot(float64(origin.X), float64(origin.Y)); dist < 2*3.0 {
		t.Fatalf("origin (%.2f, %.2f) is only %.2f from the spawn point: the return could not tell a restore from a respawn",
			origin.X, origin.Y, dist)
	}
	t.Logf("origin on map_01: (%.3f, %.3f) hp=%d", origin.X, origin.Y, origin.HP)

	// --- 2. Leave the map for the dungeon: the map server saves the origin. ---
	transferMap(t, onMap, enc, dungeonReturnContentID, "", "player leaving map_01")
	_ = onMap.Close()
	row := pg.playerState(t, player)
	if row.mapID != dungeonReturnMapID || !near(row.x, origin.X) || !near(row.y, origin.Y) || row.hp != origin.HP {
		t.Fatalf("player_states after leaving map_01 = %+v, want map_id %s at (%.3f, %.3f) hp %d",
			row, dungeonReturnMapID, origin.X, origin.Y, origin.HP)
	}

	// --- 3. Enter the dungeon with the party id: the boundary checkpoint. ---
	enterDungeon := enterWorldFor(t, gw, enc, dungeonReturnContentID, dungeonReturnPartyID)
	if enterDungeon.ServerAddr != dungeonGS.Addr {
		t.Fatalf("dungeon entry routed to %s, want the dungeon server %s", enterDungeon.ServerAddr, dungeonGS.Addr)
	}
	inDungeon := connectAndJoin(t, enterDungeon, enc, "player in dungeon")
	defer inDungeon.Close()
	dungeonState := messages.NewSnapshotState()
	arrived := waitForSelf(t, inDungeon, dungeonState, player, "player's own entity in the dungeon",
		func(messages.EntitySnapshot) bool { return true })
	if arrived.HP != origin.HP {
		t.Fatalf("hp entering the dungeon = %d, want %d carried over from map_01", arrived.HP, origin.HP)
	}

	// --- 4. A second party member is handed the SAME instance while the first is inside. ---
	gwMate := dialAndAuth(t, gwAddr, mate, enc)
	defer gwMate.Close()
	enterMate := enterWorldFor(t, gwMate, enc, dungeonReturnContentID, dungeonReturnPartyID)
	if enterMate.ServerAddr != enterDungeon.ServerAddr {
		t.Fatalf("second member handed %s, first member is in %s: one party must share one instance",
			enterMate.ServerAddr, enterDungeon.ServerAddr)
	}
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("allocator calls after the second member = %d, want 1", got)
	}
	mateGS := connectAndJoin(t, enterMate, enc, "mate in dungeon")
	defer mateGS.Close()
	waitForSnapshot(t, mateGS, "mate")

	// --- 5. HP changes inside the dungeon through existing gameplay: the mate hits the player. ---
	damaged := attackUntilDamaged(t, mateGS, inDungeon, dungeonState, enc, player, arrived.HP)
	sendInput(t, mateGS, enc, messages.InputMessage{Tick: 100}) // no target: stop attacking
	dungeonHP := waitForStillSelf(t, inDungeon, dungeonState, player, "player hp settling after the hit").HP
	if dungeonHP >= arrived.HP || dungeonHP <= 0 {
		t.Fatalf("hp in the dungeon = %d (first hit observed at %d), want 0 < hp < %d", dungeonHP, damaged.HP, arrived.HP)
	}
	t.Logf("hp in the dungeon: %d -> %d", arrived.HP, dungeonHP)

	// The mate leaves first, gracefully, so the player is the instance's last member.
	leave, _ := messages.NewEnvelopeAs(enc, messages.MsgDisconnect, messages.DisconnectMessage{})
	if err := mateGS.Send(leave); err != nil {
		t.Fatalf("mate disconnect: %v", err)
	}
	waitForDungeonStatus(t, dungeonStatusPort, "one member left after the mate's leave",
		func(s dungeonStatus) bool { return s.Connections == 1 && s.PlayersOnline == 1 })

	// --- 6. Transfers the dungeon must refuse, with the player kept in place. ---
	assertTransferRefusals(t, inDungeon, enc, dungeonReturnContentID)
	select {
	case <-dungeonGS.Exited():
		t.Fatalf("dungeon server exited after refused transfers (%v): a refusal must not end the instance", dungeonGS.ExitErr())
	default:
	}

	// --- 7. The return: MsgTransferMap home. The last member leaving ends the instance. ---
	transferMap(t, inDungeon, enc, dungeonReturnMapID, "", "player leaving the dungeon")
	_ = inDungeon.Close()
	// The player count reaching 0 is read from the server's own decision rather
	// than from /status: the process ends moments later and takes /status with
	// it. GameServerHost.ShutdownIfInstanceFinished writes this line only when
	// ShouldShutdownEmptyInstance held, i.e. a dungeon that had a player now has
	// zero connections and zero pending reconnect holds.
	dungeonGS.WaitForLog(t, dungeonReturnShutdownLog, 15*time.Second)
	select {
	case <-dungeonGS.Exited():
		if err := dungeonGS.ExitErr(); err != nil {
			t.Fatalf("dungeon server ended its own process with %v, want exit code 0", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("dungeon server logged its shutdown but its process did not exit within 30s")
	}
	t.Log("dungeon instance emptied and exited by itself")

	// The dungeon wrote HP only: map_id and position are still the origin's.
	row = pg.playerState(t, player)
	if row.mapID != dungeonReturnMapID {
		t.Fatalf("player_states.map_id after the dungeon = %q, want %q (a dungeon server must not stamp its id over the origin)",
			row.mapID, dungeonReturnMapID)
	}
	if !near(row.x, origin.X) || !near(row.y, origin.Y) {
		t.Fatalf("player_states position after the dungeon = (%.3f, %.3f), want the origin (%.3f, %.3f)",
			row.x, row.y, origin.X, origin.Y)
	}
	if row.hp != dungeonHP {
		t.Fatalf("player_states.hp after the dungeon = %d, want %d (the hp the run cost)", row.hp, dungeonHP)
	}

	// --- 8. MsgEnterWorld(map_01) WITHOUT a party id: a plain map entry home. ---
	enterHome := enterWorldFor(t, gw, enc, dungeonReturnMapID, "")
	if enterHome.ServerAddr != mapGS.Addr {
		t.Fatalf("return entry routed to %s, want the map server %s", enterHome.ServerAddr, mapGS.Addr)
	}
	home := connectAndJoin(t, enterHome, enc, "player back on map_01")
	defer home.Close()
	back := waitForSelf(t, home, messages.NewSnapshotState(), player, "player's own entity back on map_01",
		func(messages.EntitySnapshot) bool { return true })
	if !near(back.X, origin.X) || !near(back.Y, origin.Y) {
		t.Fatalf("back on map_01 at (%.3f, %.3f), want the origin (%.3f, %.3f), not the spawn point",
			back.X, back.Y, origin.X, origin.Y)
	}
	if back.HP != dungeonHP {
		t.Fatalf("hp back on map_01 = %d, want %d from the dungeon", back.HP, dungeonHP)
	}
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("allocator calls at the end = %d, want 1: a map entry must never allocate", got)
	}
	t.Logf("PASS: home at (%.3f, %.3f) hp=%d; player_states map_id=%s", back.X, back.Y, back.HP, row.mapID)
}

// TestDungeonReturn_TransferMapRefusals pins the two transfers a dungeon server
// refuses (its own id, an empty map id) and that a refusal leaves the player in
// the instance and the instance running, then proves the last member's accepted
// transfer ends the process. It needs no database: the in-memory store is
// enough for what it asserts.
func TestDungeonReturn_TransferMapRefusals(t *testing.T) {
	enc := messages.EncodingProto
	statusPort := freeTCPPort(t)
	gs := startDotnetGameServerProcess(t,
		[]string{"--mode", "dungeon", "--server-id", dungeonReturnDungeonSrv, "--map-id", dungeonReturnContentID,
			"--metrics-addr", fmt.Sprintf("127.0.0.1:%d", statusPort)},
		[]string{"GAMESERVER_ENEMIES=false"}, true)

	const player = "dungeon-refusal-player"
	token, err := jwt.SignWithServer(player, dungeonReturnDungeonSrv, dotnetJoinTokenSecret, 5*time.Minute)
	if err != nil {
		t.Fatalf("sign join token: %v", err)
	}
	c, err := NewGameClient(gs.Addr)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer c.Close()
	joinGameServer(t, c, token, enc, player)
	waitForSnapshot(t, c, player)

	assertTransferRefusals(t, c, enc, dungeonReturnContentID)
	waitForDungeonStatus(t, statusPort, "player still in the instance after the refusals",
		func(s dungeonStatus) bool { return s.Connections == 1 })
	select {
	case <-gs.Exited():
		t.Fatalf("dungeon server exited after refused transfers (%v)", gs.ExitErr())
	default:
	}

	transferMap(t, c, enc, dungeonReturnMapID, "", "accepted transfer out")
	gs.WaitForLog(t, dungeonReturnShutdownLog, 15*time.Second)
	select {
	case <-gs.Exited():
		if err := gs.ExitErr(); err != nil {
			t.Fatalf("dungeon server exited with %v, want exit code 0", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("dungeon server did not exit within 30s of its last member transferring out")
	}
}

// --- flow helpers --------------------------------------------------------------

// staticParty is a transfer.PartyMembership with one fixed storage party. A
// membership answer is all the gateway needs from Nakama here (ADR-26
// decision 3); matchmaking_e2e_test.go covers the real Nakama client.
type staticParty struct {
	partyID string
	members map[string]bool
}

func (p staticParty) IsMember(_ context.Context, _ string, partyID, userID string) (bool, error) {
	if partyID != p.partyID {
		return false, fmt.Errorf("party %s: %w", partyID, transfer.ErrPartyUnknown)
	}
	return p.members[userID], nil
}

// enterWorldFor sends MsgEnterWorld for mapID (with partyID when non-empty) on an
// authenticated gateway connection and returns the accepted response.
func enterWorldFor(t *testing.T, gw *MockClient, enc messages.Encoding, mapID, partyID string) messages.EnterWorldResponse {
	t.Helper()
	// The connection is held for the whole trip, which is longer than nothing:
	// the gateway closes a connection that sent no MsgPong for 30s. Answer its
	// heartbeat first, as the shipped client does, so a slow runner cannot turn
	// the return entry into a heartbeat timeout.
	pong, err := messages.NewEnvelopeAs(enc, messages.MsgPong, messages.PongMessage{Timestamp: time.Now().UnixMilli()})
	if err != nil {
		t.Fatalf("pong envelope: %v", err)
	}
	if err := gw.Send(pong); err != nil {
		t.Fatalf("send pong before enter world %s: %v", mapID, err)
	}
	env, err := messages.NewEnvelopeAs(enc, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: mapID, PartyID: partyID})
	if err != nil {
		t.Fatalf("enter world envelope: %v", err)
	}
	if err := gw.Send(env); err != nil {
		t.Fatalf("send enter world %s (party %q): %v", mapID, partyID, err)
	}
	got := readUntilType(t, gw, messages.MsgEnterWorldResp, "enter world "+mapID)
	var resp messages.EnterWorldResponse
	if err := got.UnmarshalPayload(&resp); err != nil {
		t.Fatalf("decode enter world: %v", err)
	}
	if resp.Error != "" || resp.ServerAddr == "" || resp.JoinToken == "" {
		t.Fatalf("enter world %s (party %q) = %+v, want an address and a join token", mapID, partyID, resp)
	}
	return resp
}

// connectAndJoin dials the game server an EnterWorld response names and joins it.
func connectAndJoin(t *testing.T, resp messages.EnterWorldResponse, enc messages.Encoding, who string) *MockClient {
	t.Helper()
	c, err := NewGameClientFor(resp)
	if err != nil {
		t.Fatalf("%s: connect: %v", who, err)
	}
	joinGameServer(t, c, resp.JoinToken, enc, who)
	return c
}

func sendInput(t *testing.T, c *MockClient, enc messages.Encoding, in messages.InputMessage) {
	t.Helper()
	env, err := messages.NewEnvelopeAs(enc, messages.MsgInput, in)
	if err != nil {
		t.Fatalf("input envelope: %v", err)
	}
	if err := c.Send(env); err != nil {
		t.Fatalf("send input: %v", err)
	}
}

// waitForSelf merges snapshots into state until entity id is present and cond
// holds for it, and returns it.
func waitForSelf(t *testing.T, c *MockClient, state *messages.SnapshotState, id, what string,
	cond func(messages.EntitySnapshot) bool) messages.EntitySnapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last messages.EntitySnapshot
	var seen bool
	for time.Now().Before(deadline) {
		e, ok := applyNextSnapshot(t, c, state, id, what)
		if !ok {
			continue
		}
		last, seen = e, true
		if cond(e) {
			return e
		}
	}
	t.Fatalf("%s: condition not met within 20s (present=%v, last=%+v)", what, seen, last)
	return messages.EntitySnapshot{}
}

// waitForStillSelf waits until entity id's position and HP have not changed for
// one second of snapshots, and returns that settled state. A blind sleep would
// stop reading, and the server's bounded send queue drops the oldest frames of
// a client that stops reading.
func waitForStillSelf(t *testing.T, c *MockClient, state *messages.SnapshotState, id, what string) messages.EntitySnapshot {
	t.Helper()
	const settle = time.Second
	deadline := time.Now().Add(20 * time.Second)
	var last messages.EntitySnapshot
	var since time.Time
	for time.Now().Before(deadline) {
		e, ok := applyNextSnapshot(t, c, state, id, what)
		if !ok {
			continue
		}
		if since.IsZero() || e.X != last.X || e.Y != last.Y || e.HP != last.HP {
			last, since = e, time.Now()
			continue
		}
		if time.Since(since) >= settle {
			return last
		}
	}
	t.Fatalf("%s: still changing after 20s (last=%+v)", what, last)
	return messages.EntitySnapshot{}
}

// applyNextSnapshot reads frames until one snapshot was applied to state, and
// returns entity id from the merged state when present.
func applyNextSnapshot(t *testing.T, c *MockClient, state *messages.SnapshotState, id, what string) (messages.EntitySnapshot, bool) {
	t.Helper()
	env := readUntilType(t, c, messages.MsgSnapshot, what)
	var snap messages.SnapshotMessage
	if err := env.UnmarshalPayload(&snap); err != nil {
		t.Fatalf("%s: decode snapshot: %v", what, err)
	}
	if err := state.Apply(snap); err != nil {
		t.Fatalf("%s: apply snapshot: %v", what, err)
	}
	e, ok := state.Entities[id]
	return e, ok
}

// attackUntilDamaged has attacker hit target (one attack input per cooldown
// window) until the target's own stream shows its HP below startHP.
func attackUntilDamaged(t *testing.T, attacker, target *MockClient, targetState *messages.SnapshotState,
	enc messages.Encoding, targetID string, startHP int) messages.EntitySnapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var tick uint64 = 10
	nextAttack := time.Time{}
	for time.Now().Before(deadline) {
		if time.Now().After(nextAttack) {
			tick++
			sendInput(t, attacker, enc, messages.InputMessage{Tick: tick, AttackTargetID: targetID})
			nextAttack = time.Now().Add(700 * time.Millisecond) // past the 500 ms attack cooldown
		}
		if e, ok := applyNextSnapshot(t, target, targetState, targetID, "target hp after an attack"); ok && e.HP < startHP {
			return e
		}
	}
	t.Fatalf("%s never took damage within 20s of attacks", targetID)
	return messages.EntitySnapshot{}
}

// transferMap sends MsgTransferMap(mapID) and asserts the reply: accepted when
// wantErr is empty, refused with exactly wantErr otherwise.
func transferMap(t *testing.T, c *MockClient, enc messages.Encoding, mapID, wantErr, what string) {
	t.Helper()
	env, err := messages.NewEnvelopeAs(enc, messages.MsgTransferMap, messages.TransferMapRequest{MapID: mapID})
	if err != nil {
		t.Fatalf("%s: transfer envelope: %v", what, err)
	}
	if err := c.Send(env); err != nil {
		t.Fatalf("%s: send transfer: %v", what, err)
	}
	got := readUntilType(t, c, messages.MsgTransferMapResp, what)
	var resp messages.TransferMapResponse
	if err := got.UnmarshalPayload(&resp); err != nil {
		t.Fatalf("%s: decode transfer response: %v", what, err)
	}
	if wantErr == "" {
		if !resp.OK {
			t.Fatalf("%s: transfer to %q refused: %q", what, mapID, resp.Error)
		}
		return
	}
	if resp.OK || resp.Error != wantErr {
		t.Fatalf("%s: transfer to %q = %+v, want refused with %q", what, mapID, resp, wantErr)
	}
}

// assertTransferRefusals sends the two transfers a server refuses (its own map id
// and an empty map id, the messages of GameServerHost.HandleTransferMapAsync) and
// asserts the connection is still served afterwards.
func assertTransferRefusals(t *testing.T, c *MockClient, enc messages.Encoding, ownMapID string) {
	t.Helper()
	transferMap(t, c, enc, ownMapID, "already on this map", "transfer to the dungeon's own id")
	transferMap(t, c, enc, "", "map_id is required", "transfer with an empty map_id")
	waitForSnapshot(t, c, "player after refused transfers")
}

// dungeonStatus is the slice of the game server's /status this test reads.
type dungeonStatus struct {
	Connections   int `json:"connections"`
	PlayersOnline int `json:"players_online"`
}

// waitForDungeonStatus polls /status until cond holds.
func waitForDungeonStatus(t *testing.T, port int, what string, cond func(dungeonStatus) bool) dungeonStatus {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/status", port)
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	var last dungeonStatus
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			body, rerr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if rerr == nil {
				jerr := json.Unmarshal(body, &last)
				if jerr == nil && cond(last) {
					return last
				}
				lastErr = jerr
			}
		} else {
			lastErr = err
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("/status never showed %s within 15s (last=%+v, err=%v)", what, last, lastErr)
	return last
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) <= dungeonReturnPosEpsilon }

// --- ephemeral PostgreSQL ------------------------------------------------------

// The image, credentials and readiness rule mirror
// gameserver-dotnet/GameServer.Tests/Persistence/EphemeralPostgres.cs, so the
// Go and C# suites test against the same server.
const (
	ephemeralPGImage    = "postgres:16.4-alpine"
	ephemeralPGUser     = "gstest"
	ephemeralPGPassword = "gstest"
	ephemeralPGDatabase = "gamestate_e2e"
)

type ephemeralPostgres struct {
	docker string
	name   string
	port   int
}

// DSN is the URL form the game server's GAME_DB_URL accepts.
func (p *ephemeralPostgres) DSN() string {
	return fmt.Sprintf("postgres://%s:%s@127.0.0.1:%d/%s?sslmode=disable",
		ephemeralPGUser, ephemeralPGPassword, p.port, ephemeralPGDatabase)
}

// startEphemeralPostgres starts a throwaway PostgreSQL container on a random
// host port and removes it in t.Cleanup.
//
// Docker failures are classified as the C# fixture classifies them
// (gameserver-dotnet/CLAUDE.md, "Not every missing dependency is an absent
// dependency"): no docker binary or no daemon answering `docker version` is an
// ABSENT dependency and skips, but only outside CI. With the CI variable set it
// fails, because CI runners have docker and a skip there would hide the only
// end-to-end coverage of this lifecycle. Docker answering and the container then
// failing to start or become ready is an infrastructure failure and always fails.
func startEphemeralPostgres(t *testing.T) *ephemeralPostgres {
	t.Helper()
	docker, reason := findDocker()
	if docker == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("docker is unavailable (%s) but CI is set: this test must run in CI, not skip", reason)
		}
		t.Skipf("docker is unavailable (%s); skipping outside CI", reason)
	}

	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "rpg-it-dungeon-pg-" + hex.EncodeToString(suffix)
	p := &ephemeralPostgres{docker: docker, name: name}

	run := dockerExec(docker, 5*time.Minute, "run", "-d", "--name", name,
		"-e", "POSTGRES_USER="+ephemeralPGUser,
		"-e", "POSTGRES_PASSWORD="+ephemeralPGPassword,
		"-e", "POSTGRES_DB="+ephemeralPGDatabase,
		"-p", "127.0.0.1:0:5432", ephemeralPGImage)
	// Registered before checking the run result: a failed run can still leave a
	// created container behind.
	t.Cleanup(func() { _ = dockerExec(docker, time.Minute, "rm", "-f", name) })
	if run.err != nil {
		t.Fatalf("docker answered, but docker run failed: %v: %s", run.err, run.stderr)
	}

	portOut := dockerExec(docker, 30*time.Second, "port", name, "5432/tcp")
	if portOut.err != nil {
		t.Fatalf("docker answered, but docker port failed: %v: %s", portOut.err, portOut.stderr)
	}
	port := 0
	for _, line := range strings.Split(strings.TrimSpace(portOut.stdout), "\n") {
		line = strings.TrimSpace(line)
		if i := strings.LastIndex(line, ":"); i >= 0 {
			if n, err := strconv.Atoi(line[i+1:]); err == nil && n > 0 {
				port = n
				break
			}
		}
	}
	if port == 0 {
		t.Fatalf("docker answered, but the container published no host port for 5432 (%q)", portOut.stdout)
	}
	p.port = port

	// Ready means a query over TCP succeeds twice in a row. The entrypoint first
	// runs a socket-only server for its init scripts and then restarts, so
	// pg_isready (or one success over the socket) answers too early. psql runs
	// inside the container so the test needs no Go driver.
	start := time.Now()
	ok := 0
	for time.Since(start) < 90*time.Second {
		r := p.psql("SELECT 1")
		if r.err == nil && strings.TrimSpace(r.stdout) == "1" {
			if ok++; ok >= 2 {
				t.Logf("postgres %s ready on 127.0.0.1:%d after %s", name, port, time.Since(start).Round(time.Millisecond))
				return p
			}
		} else {
			ok = 0
		}
		time.Sleep(750 * time.Millisecond)
	}
	logs := dockerExec(docker, 30*time.Second, "logs", "--tail", "40", name)
	t.Fatalf("docker answered, but postgres never became ready within 90s; container log:\n%s%s", logs.stdout, logs.stderr)
	return nil
}

// playerStateRow is one player_states row.
type playerStateRow struct {
	mapID string
	x, y  float32
	hp    int
}

// playerState reads userID's player_states row, failing the test when there is none.
func (p *ephemeralPostgres) playerState(t *testing.T, userID string) playerStateRow {
	t.Helper()
	if strings.ContainsAny(userID, `'\`) {
		t.Fatalf("user id %q is not safe to inline into SQL", userID)
	}
	r := p.psql(fmt.Sprintf("SELECT map_id, x, y, hp FROM player_states WHERE user_id = '%s'", userID))
	if r.err != nil {
		t.Fatalf("query player_states for %s: %v: %s", userID, r.err, r.stderr)
	}
	fields := strings.Split(strings.TrimSpace(r.stdout), "|")
	if len(fields) != 4 {
		t.Fatalf("player_states row for %s = %q, want map_id|x|y|hp", userID, r.stdout)
	}
	x, xerr := strconv.ParseFloat(fields[1], 32)
	y, yerr := strconv.ParseFloat(fields[2], 32)
	hp, hperr := strconv.Atoi(fields[3])
	if xerr != nil || yerr != nil || hperr != nil {
		t.Fatalf("player_states row for %s = %q does not parse", userID, r.stdout)
	}
	return playerStateRow{mapID: fields[0], x: float32(x), y: float32(y), hp: hp}
}

// psql runs one statement in the container over TCP (127.0.0.1), unaligned and
// tuples-only with '|' between fields.
func (p *ephemeralPostgres) psql(sql string) dockerResult {
	return dockerExec(p.docker, 15*time.Second, "exec", "-e", "PGPASSWORD="+ephemeralPGPassword, p.name,
		"psql", "-h", "127.0.0.1", "-U", ephemeralPGUser, "-d", ephemeralPGDatabase,
		"-v", "ON_ERROR_STOP=1", "-At", "-F", "|", "-c", sql)
}

// findDocker returns the docker binary whose daemon answers `docker version`,
// or "" and why not.
func findDocker() (string, string) {
	reason := "no docker binary on PATH"
	for _, candidate := range []string{"docker", "docker.exe"} {
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		r := dockerExec(path, 30*time.Second, "version", "--format", "{{.Server.Version}}")
		if r.err == nil && strings.TrimSpace(r.stdout) != "" {
			return path, ""
		}
		reason = fmt.Sprintf("%s found but no daemon answered: %v %s", path, r.err, strings.TrimSpace(r.stderr))
	}
	return "", reason
}

type dockerResult struct {
	stdout, stderr string
	err            error
}

func dockerExec(docker string, timeout time.Duration, args ...string) dockerResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, docker, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return dockerResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}
