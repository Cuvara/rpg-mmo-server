# Changelog — Integration Test Module

All notable changes to the E2E integration test suite will be documented in this file.
Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed
- The `test-integration` job in `.github/workflows/ci.yml` runs the suite with `-timeout 600s` (was 300s). The suite took 189.7s on develop CI (run 51380524665) before the dungeon return e2e tests, which add about 95-160s, so 300s left no margin.

### Added
- `TestCustomerCommand_RegisteredRoundTrip` (`customer_command_e2e_test.go`, JSON and Proto subtests) proves the registered-handler path of ADR-36 through the real gateway and the real C# game server, using a test-only hook that registers only opcodes 1500 (`EchoCounter`) and 1501 (`Refuse`). `EchoCounter` answers ok with a per-session little-endian int32 counter followed by the request payload and sends exactly one `ServerPush` (opcode 2500, the request payload reversed) before the result; the test asserts the first call returns counter 1 with the push, the second counter 2 (the side effect was committed), `Refuse` answers `integration_refused` with no push, the next `EchoCounter` returns counter 3 (the refusal changed no state), opcode 1000 still answers `unknown_opcode`, and a Cuvara `InventoryRequest` still answers ok. Seven requests per subtest stay inside the shared per-connection burst of 10. New helper `sendCommandCollectPushes` returns every `ServerPush` seen around a `CommandResult` (`sendCommand` skips them). The test skips when `GAMESERVER_NATIVE_BIN` is set, because a published binary cannot contain the hook.
- `buildDotnetGameServer` now passes `-p:CustomerCommandTestHook=true` to `dotnet build`, which compiles the test-only hook into the integration binary. The hook is inert unless the server is started with `GAMESERVER_TEST_CUSTOMER_COMMANDS=1`, so every other test still sees the default table, and `dotnet publish` refuses the property, so `GAMESERVER_NATIVE_BIN` binaries never contain it.
- `dungeon_return_e2e_test.go` covers the ADR-26 dungeon lifecycle on real processes: one in-process gateway, a C# game server in map mode (`map_01`) and one in `--mode dungeon`, both on one PostgreSQL game-state database the test starts with `docker run` (`postgres:16.4-alpine`, random host port, removed in `t.Cleanup`). `TestDungeonReturn_OriginRestoredThroughInstance` walks a player to a known position on `map_01`, leaves with `MsgTransferMap`, enters the dungeon with a `party_id`, has a second party member handed the same instance and hit the player, then returns with `MsgTransferMap(map_01)` and a plain `MsgEnterWorld(map_01)`. It asserts the origin row after each boundary (`player_states` keeps `map_id` `map_01` and the origin position, and takes the dungeon HP), the origin position and the dungeon HP on return, no allocation for a map entry, and that the instance logs its empty-instance shutdown and its process exits with code 0 once the last member transfers out. `TestDungeonReturn_TransferMapRefusals` asserts a dungeon refuses `MsgTransferMap` to its own id (`already on this map`) and with an empty `map_id` (`map_id is required`), keeps serving the player, and then exits after the accepted transfer; it needs no database. Docker failures are classified like the C# fixture: no docker binary or daemon skips only when `CI` is unset and fails when it is set; docker answering and the container failing to start or become ready always fails.
- `startDotnetGameServerProcess` (`dotnet_interop_test.go`) returns a process handle with `Exited`, `ExitErr`, `WaitForLog` and an idempotent `Stop` (also registered with `t.Cleanup`), so a test can observe a game server that ends by itself. `startDotnetGameServerRaw` and its wrappers keep their signatures and behaviour; the output scanner now accepts lines up to 1 MiB and drains the pipe after a scan error.
- `customer_command_e2e_test.go` (`TestCustomerCommand_UnregisteredRange`, JSON and Proto subtests) sends commands over the real gateway auth and EnterWorld redirect and a KCP session to the real C# game server, joined at protocol 3 with the gateway's join token: a Cuvara `InventoryRequest` (opcode 1) answers ok; customer-range requests (opcodes 1000 and 1999, ADR-36) answer `unknown_opcode`, one `CommandResult` each with `seq` echoed; a 4097-byte customer payload (`CommandLimits.MaxRequestPayload` is 4096) answers `unknown_opcode`, and a Cuvara command afterwards still answers ok. The shipped binary registers no customer handler (`CommandHooks.IsRegistered` is false for every opcode) and `CommandRouter.AdmitCustomer` checks registration before size, so `invalid_payload`, `rate_limited` on a customer class and handler outcomes are unreachable here; `GameServer.Tests` covers them with a test hook table. Five requests per subtest stay inside the shared per-connection burst of 10.
- `matchmaking_e2e_test.go` drives two matched users through the production Nakama
  `match_get` client, dungeon allocator, gateway, and real C# game server, proving
  shared instance assignment and refusal of non-members and expired matches.
- `moderation_e2e_test.go` covers the gateway moderation path (ADR-37 decision 3) against a stub Nakama HTTP server (`httptest`) that answers `moderation_check` and `moderation_events` in the exact double-encoded RPC envelope `gateway/moderation/client.go` uses. `TestModeration_BannedUserRefusedAtAuth` proves a banned user is refused at `MsgAuth` with `banned` and the socket closed, with no session left, while a clean user is admitted. `TestModeration_BanKicksLiveGatewaySocketAndGameServerSession` wires the production `moderation.Client` and `moderation.Poller` into the in-process gateway with the real C# game server and miniredis: a ban event in the feed closes the gateway socket with `MsgKick`/`MsgDisconnect` (`account_banned`), kicks the KCP session through `events:kick` (the game server's fixed `duplicate_login` reason, `players_kicked` counted) and a re-login is refused.
- `TestDotnetInterop_SglJoinCompat` (`sgl_join_compat_interop_test.go`) covers the gateway SGL compatibility check at EnterWorld against a self-registering C# game server and a Redis-backed gateway, in JSON and Protobuf: a matching `sgl_id` and `engine_contract` is admitted, echoes the server's values and joins with the gateway-minted token; a different `sgl_id` is refused with `sgl_version_mismatch`; an other-MAJOR or newer-MINOR engine contract is refused with `engine_contract_mismatch`; both refusals carry no address or token and still echo the server's values; a legacy client with both fields empty is admitted and joins. It also asserts the `sgl_id` and `engine_contract` the C# server writes to its `servers:id` hash match `SglIdentity.cs`. New helper `serverEngineContract` reads the contract constant like `serverSglID`.
- `TestAllocationAdmissions_RealGameServer` ramps a self-registering C# server to capacity through one or two Redis-backed gateways, waits for real admission/count publications in the game-server-owned `servers:admitted:` registry namespace with live reservations, races excess users for the final slots across gateways, and rejects overflow (#612).
- `TestAllocScopeConcurrentCrossGateway` combines a cold-map allocator with tenant scope and 16 concurrent players across two gateways sharing Redis; it checks one allocation, tenant join tokens and reservations, foreign-tenant refusal, the `ServerAllocator` seam, and allocation result counters without a game-server process.
- `tenant_scope_e2e_test.go` covers two gateways scoped to different tenants sharing one Redis registry and map, rejects cross-tenant requests without redirect addresses or join tokens, verifies per-game join signatures, and checks empty/absent legacy `game_id` entries are denied to another tenant while preserving unscoped default-game routing. No game-server process is required.
- `TestSingleflightSamePlayer` now re-authenticates fresh sockets each round and races EnterWorld while accepting a duplicate-login kick for the superseded socket; it still requires a successful assignment and one Redis reservation.
- `dup_login_cross_gateway_e2e_test.go` covers two Redis-backed in-process gateways: pre-EnterWorld remote eviction with ordered duplicate-login kick/disconnect frames and TCP EOF, successor ownership and EnterWorld, remote/local kick metrics, 20 simultaneous-login rounds with exactly one live socket, dead-owner recovery (seeded record and stopped owner with session release suppressed), and same-instance eviction. No game-server process is required.
- `singleflight_e2e_test.go` exercises concurrent joins through two Redis-backed gateways, capacity reservations, allocator single-flight, and lock TTL recovery.

### Changed
- **Every game-server connection in the suite is KCP/UDP.** `MockClient` is split by hop:
  `NewGatewayClient` (TCP) and `NewGameClient` / `NewGameClientFor` (KCP via
  `transport.DialGameplay`, `TRANSPORT_KEY` from the environment). `NewGameClientFor` dials the
  transport the gateway advertised, so every gateway flow test also asserts the gateway handed
  out `kcp`. `NewMockClient` / `NewMockClientTransport` are removed; there is no TCP game client.
- The sealed-session client and the self-registration flow dial KCP (the latter reserves a UDP
  port for the advertised address).
- `hop_confidentiality_tap_test.go` taps the gameplay hop with the new `datagramTap`
  (`datagram_tap_test.go`): a UDP relay that reassembles the KCP PUSH stream per direction, so
  the same credential scan runs over the gameplay hop as over the TCP gateway hop.
- Pre-registered registry entries carry `Transport: "kcp"` (the gateway refuses entries without it).
- **New `kcp_gameplay_e2e_test.go`**: the gateway advertises `kcp` + the UDP endpoint and a client
  joins on it; the gateway refuses a `tcp`/empty registry entry with `server_transport_unsupported`;
  hostile datagrams (empty, undersized, 9000-byte, junk, unknown cmd) from 8 source ports do not
  disturb a following join + input + ack; a game server restarted on the same UDP port accepts a
  fresh join.
- **"Connection closed" is asserted as silence, not EOF.** KCP has no FIN/RST, so after the
  explicit refusal/kick/disconnect frame (still required) `waitForClose` and the sealed-session
  refusal tests assert that no further frame arrives within the window instead of a socket EOF.

### Added
- **SGL identity interop (`sgl_id_interop_test.go`, `TestDotnetInterop_SglIdentity`)**: a join whose
  `JoinTokenRequest.sgl_id` is the C# server's own `SglIdentity.Id` is admitted and the response
  echoes it; a join with a different well-formed id (`sgl1-sha256:` + 64 zeros) is refused with
  `sgl_version_mismatch` and the response still carries the server's id. Both cases run in JSON and
  protobuf. The server id is parsed from `Shared.GameLogic/SglIdentity.cs` at test time, never
  hard-coded.
- **ADR-33 multi-game e2e (legs 2-3)**: client and join tokens are minted directly with
  `shared/jwt` (`jwt.SignWithGame`), with no Nakama in the loop.
  - **`multigame_harness_test.go`**: shared harness. It runs an in-process gateway with
    `GAMES=cuvara,arena` and a per-game join secret for `arena`
    (`WithGameJoinTokenSecret`, deliberately different from the default keyring). It also
    starts a C# `arena` server with game id `arena` (`--game-id`, i.e. `GAMESERVER_GAME_ID`)
    and server id `arena-gs-1` on the same `map_01` as the default server, using the content
    tree `testdata/multigame/arena/` (with the `game.json` a non-default game needs to boot).
  - **`TestMultiGame_DefaultGameFlowUnchanged`**: neither the client token nor the join
    token carries a `gid`, and `map_01` joins the `cuvara` server.
  - **`TestMultiGame_SecondGameRoutedToItsOwnServer`**: for the same map id, each game is
    routed only to its own server.
  - **`TestMultiGame_CrossGameJoinTokenRefused`**: the cuvara server refuses the
    gateway-issued `arena` join token. It also refuses a `gid=arena` token with the right
    secret and the right `sid`, with `"Token is for a different game"`. A `gid` outside
    `GAMES` is refused at gateway auth with `game not configured`.
  - **`TestMultiGame_SameUserTwoGamesSupersedesNeither`** (`multigame_session_e2e_test.go`):
    when the same user logs in to two games, neither session is kicked and both are served.
    A second login in the same game still supersedes the first.
- **`core_v3_e2e_test.go`** — wire protocol 3 against the real C# game server, both encodings:
  `TestCoreV3_CommandInventory` (a protocol 3 client's InventoryRequest gets exactly one
  CommandResult; unknown opcode and a pick-up of nothing are named refusals; a protocol 2
  client's command is answered `unknown_opcode`), `TestCoreV3_ProtocolTwoPeerGetsTheProtocolTwoShape`
  (a protocol 3 jumper receives `z` and stat blocks while a protocol 2 watcher of the same player
  receives no v3 field, mask bit, entity kind or event), and
  `TestCoreV3_CharacterIDEchoedThroughTheGateway` (a gateway token's `cid` comes back as
  `JoinTokenResponse.character_id`; none comes back empty).
- **`gameplay_v2_e2e_test.go`** — the event channel, ability input and `action_seq` over a
  real socket against the real C# game server, in both encodings.

  It found the defect it was written to rule out: events were being discarded on three ticks
  in four (see the gameserver changelog). Unit tests on both sides had passed throughout,
  because each half was correct on its own.

  Two things in the harness are load-bearing and were each got wrong first:
  the handle table lives per CONNECTION, not per read — an observer rebuilt between reads
  resolves nothing and reports every participant as absent, which looks exactly like a
  product bug; and the wait between two attacks reads THROUGH the socket rather than
  sleeping, because the server's send queue is bounded and drops the oldest frame, so a
  client that stops reading discards the frames it is about to assert on.

- **`testdata/gameplayv2/items.json`** — content with two abilities, passed via
  `--content-dir`. Deliberately not added to `backend/content`: the game ships no abilities
  yet, and a test that needs one must not decide what the game ships.

### Added

- **ADR-25: updated for the new `readHello` signature.** The sealed client callback now
  returns the server's Ed25519 `server_signature` as a third `[]byte`. The suite still
  passes no `ServerPublicKey`, so it exercises the pre-ADR-25 path deliberately: it holds
  `JOIN_TOKEN_SECRET` and its value here is proving the *binding* end to end, which remains
  the only thing that path covers. Identity verification is proven by the smoke test, which
  receives its token from the real gateway like a player does.

- **`hop_confidentiality_tap_test.go` — a two-hop byte tap, committed as an instrument.**
  ADR-23. A transparent TCP relay sits in the path of the gateway hop *and* the gameplay hop of
  one fully sealed session and records every byte in both directions, then reads the bearer
  credentials out of the recording using no key — exactly what a passive observer on the path
  can do.

  It exists because the sealed-session tests cannot answer the question that matters. They
  assert each frame arrived with the sealed marker, which proves the gameplay hop is encrypted;
  they cannot see a credential leaking on the *other* hop, because they only read one socket.

  Reproduces the 2026-09-10 measurement in `docs/ROADMAP-SECURITY.md`: the auth token is
  readable on the gateway hop with the shipped `constants.SessionTTL` lifetime, and the
  *identical* join token — same `jti` — is readable on both hops. The auth token is signed with
  `constants.SessionTTL` rather than a test-local duration so the lifetime asserted is the one
  Nakama actually issues.

- **`TestHopConfidentiality_CapturedCredentialReuse`** measures the "single-use" column, which a
  tap structurally cannot: it replays each captured credential from a fresh connection. The
  auth token is accepted twice and mints a fresh join token on the second use; the join token is
  refused on replay by `JtiTracker`. A tap shows a credential is readable, not what it is worth
  once read.

### Added

- **`sealed_session_e2e_test.go` — end-to-end coverage of the sealed session**, against a
  server spawned with **no `--sealed` argument**, so the new `require` default is what is
  under test rather than the flag:
  - `TestSealedSession_RequireServerAcceptsSealingClient` runs the Go client handshake,
    asserts the binding was verified (this harness holds `JOIN_TOKEN_SECRET`, so unlike a
    shipped Unity client it *can* check it), and then asserts every frame after the
    handshake arrived **sealed** — a handshake that completed and silently fell back to
    cleartext would pass every other assertion in the file.
  - `TestSealedSession_RequireServerRefusesJSONClient` is the executable form of "requiring
    encryption deprecates JSON": the join is accepted, then the connection is closed rather
    than served in the clear.
  - `TestSealedSession_RequireServerRefusesNonSealingProtoClient` covers the rollout hazard
    the JSON case does not — a client that speaks protobuf perfectly well and has not
    shipped the handshake yet, which is every existing client on flip day.

### Changed

- **`startDotnetGameServerWith` now pins `--sealed off`**, with the reason at the line.
  Several tests in this suite deliberately speak JSON, which can never be sealed, so
  against a stock server they would all be refused; the pin is what keeps them exercising
  the unsealed wire, which the project still supports.
- **`startDotnetGameServerSealedDefault` added** because that pin means no test reached
  through the old helper can detect a change to the default. It spawns with no `--sealed`
  argument at all and is used only by the sealed suite. Splitting the helper was the
  correction to a first draft in which the new test passed `--sealed require` while its
  comment claimed to be testing the default — it would have proved only that the flag is
  wired.

### Added

- **`duplicate_login_kick_e2e_test.go`** — live end-to-end proof of the
  cross-instance duplicate-login kick (ADR-20; the gap #211 left recorded in
  ADR-17), miniredis in-process like `redis_event_e2e_test.go`: client A joins
  the real C# game server through the real gateway handshake; client B
  authenticates as the same user; the gateway publishes `session_superseded`
  (with A's join-token jti) into `events:kick`; the C# consumer evicts A with
  `MsgKick` + `MsgDisconnect` (both `reason=duplicate_login`, asserted equal)
  and closes the socket; `/status` shows `players_kicked=1` and
  `kick_consumer=redis` (the game server runs with a real `--metrics-addr`
  for this test); then B enters the world and joins cleanly, receiving a fresh
  keyframe containing its own entity — newest login wins.

- **`redis_event_e2e_test.go`** — live end-to-end proof for the Redis-backed
  `IEventStream` (rpg-mmo-server#255): a real client joins the real C# game
  server through the real gateway handshake, hunts and kills a scaffolding mob,
  and the test asserts the `entity_killed` event arrives through the production
  consumer path — `redisstore.EventStream` (consumer-group ACK) wrapped in
  `gateway/events.Relay` on the default `events:game` stream — with the
  documented JSON payload (`victim_id`/`victim_type`/`killer_id`/`map_id`).
  Redis is miniredis in-process, same rationale as the self-registration flow
  test: the whole chain runs in the default integration suite with nothing
  mocked but the Redis process.

### Removed — coverage that this file still describes as present

`transport_flow_test.go` and `redis_flow_test.go` are documented as Added further
down this file, and **neither exists in the tree.** The directory holds exactly two
test files: `dotnet_interop_test.go` and `selfreg_flow_test.go`.

Read against the code, those entries now overstate coverage. What went with the two
files, and currently has **no automated coverage anywhere**:

- the TCP/KCP transport matrix — `mock_client.go` is TCP-only, so no test exercises
  KCP at all;
- cross-server `sid` enforcement — a join token is refused by a server it was not
  minted for, which is a security property no test currently asserts;
- boss-kill event relay over Redis Streams end to end;
- the Nakama-token compatibility path inside this module.

Their historical entries are left intact below: they were accurate when written, and
rewriting them would hide the regression rather than record it. Restore the files or
delete their entries deliberately — do not leave this file claiming coverage the
suite does not have.

### Added
- **`TestFullFlow_SelfRegistration`** (`selfreg_flow_test.go`) — the whole client
  flow over the **deployed topology**, with nothing pre-registered.

  `TestDotnetInterop_FullFlow` already walks the same nine messages, but it
  pre-registers the game server into an in-memory registry *itself*. The
  registry entry is therefore constructed by the test, which means the test
  cannot fail the way a real bring-up fails — and every bring-up failure this
  project has actually hit lives in exactly that gap:
  - the game server never self-registers (`REDIS_ADDR` unset or unreachable) and
    the gateway answers `MsgEnterWorld` with "no available server for map …";
  - it registers its *listen* address rather than one a client can dial, so
    `MsgEnterWorldResp.ServerAddr` comes back undialable;
  - it registers under an id that differs from its own `--server-id`, so the
    gateway mints a join token whose `sid` claim the server then rejects.

  The new test starts the real C# server with `REDIS_ADDR` and
  `GAMESERVER_PUBLIC_ADDR` set, waits for it to publish itself, asserts the
  registered id and address, then points a **Redis-backed gateway** (the same
  `redisstore` types the `--backend=redis` production wiring uses) at that same
  Redis and walks auth → enter world → dial whatever address came back → join →
  input → snapshot → clean disconnect. After the disconnect it re-asserts that
  the server still accepts joins and is still in the registry, i.e. that the
  heartbeat loop survived a client leaving.

  Redis is **miniredis, in-process** — already a dependency of `shared` and
  `gateway`, a real TCP RESP server the C# side connects to unmodified. So this
  runs in the existing `-tags integration` CI job with no docker service added.

### Changed
- `startDotnetGameServer` is now a wrapper over `startDotnetGameServerWith`,
  which takes extra CLI args and extra environment. The extra args are
  **prepended**, not appended: `GameServer/Program.cs GetArg` returns the first
  match, so an appended `--addr` is silently ignored and the server binds the
  default instead — which is how the first draft of the new test failed.

- **`GAMESERVER_NATIVE_BIN`** — set it to a published NativeAOT binary and the whole
  `TestDotnetInterop_*` suite runs against that binary instead of `dotnet <dll>`.
  This is not a convenience knob. ADR-11 measured that Arch publishes cleanly under
  NativeAOT and then throws at runtime, a failure `dotnet test` structurally cannot
  see because those tests run on CoreCLR with a JIT. Re-measured on
  `feat/gameserver/arch-ecs`: an unhinted component produced a clean build, 500
  passing unit tests, a clean publish with no warning naming it, a binary that
  started and logged `Game server listening on ...` — and then
  `NotSupportedException` on the **first player join**. Because the throw is on the
  first archetype creation rather than at startup, only a run that completes a real
  handshake catches it; `.github/workflows/ci-dotnet.yml` uses this hook for exactly
  that.
- `TestDotnetInterop_MixedEncodingsOnOneServer` — a JSON client and a Protobuf
  client joined to the **same running server**, which is the state a fleet is
  actually in mid-rollout. It asserts the server answers each client in the
  encoding it was addressed in, and measures the keyframe payload saving on the
  real wire so the bandwidth claim is checked rather than trusted. This test is
  what caught the game server dropping the handshake's encoding and falling back
  to JSON for every reply.

### Changed
- `TestDotnetInterop_FullFlow` now runs the whole handshake **twice, once per
  encoding**. It is the only test that can prove the two independently generated
  implementations of `wire.proto` agree — `protoc-gen-go` on the Go side,
  `protoc`'s C# generator on the server. Unit tests on either side can only prove
  each is self-consistent.

### Fixed
- **This suite had never actually run.** Every test sits behind `//go:build integration`,
  but `ci.yml` and `cd.yml` invoked it without `-tags integration`, so the package
  compiled to zero tests and both pipelines printed a green
  `?   github.com/duycuong/rpg-mmo/integration_test  [no test files]`. Both workflows
  now pass `-tags integration` (and `vet_flags: -tags integration`, plus a
  `needs_dotnet` setup-dotnet step, since the suite builds and runs the C# server).
- `go.mod` / `go.sum` were stale: `go vet -tags integration ./...` failed with
  `go: updates to go.mod needed; to update it: go mod tidy`. The tagged sources pull in
  the gateway's Prometheus dependencies, which were never recorded because nothing ever
  built them. Tidied. `go vet` in the reusable workflow previously ran without the tag,
  which is precisely why this stayed invisible.
- **The suite failed as a package even with every test passing.**
  `startDotnetGameServer` launched the server with `dotnet run`, which spawns it as a
  *grandchild* holding the inherited stdout/stderr. `cmd.Process.Kill()` killed only
  the `dotnet run` wrapper, so the real server survived with the pipe open and `go test`
  ended in `*** Test I/O incomplete 30s after exiting` / `FAIL`. The server is now
  launched as `dotnet GameServer.dll` — a direct child that Kill actually reaps. (The
  native apphost is deliberately not used: it needs `DOTNET_ROOT` and dies with
  "You must install .NET to run this application" wherever the SDK is non-default.)

### Changed
- The C# server is built **once** per test binary (`sync.Once`) instead of once per
  test, and the log-scanner goroutine is now joined during cleanup so nothing can
  `t.Logf` after its test returned. Suite wall-clock: 69s (FAIL) → 7.6s (ok).
- Test servers start with `--metrics-addr ""`. The default `:9101` is a fixed global
  port: it collided with any locally running server and between consecutive tests.
- Startup failures fail fast with the server's own log instead of stalling for the
  full timeout, and the startup deadline is 60s (cold runners build slowly).
- Snapshot assertions now merge the delta stream via the new `mergeSnapshots` helper
  (`messages.SnapshotState`) instead of inspecting a single snapshot: with delta
  encoding, one snapshot is not the world. The full-flow and wire-compat tests
  additionally assert `ack_tick` matches the input tick that was sent, and every
  merge asserts the connection opened with a keyframe.
- Replaced Go gameserver integration tests with dotnet interop tests following
  the gameserver migration from Go to C# .NET 10.

### Added
- `dotnet_interop_test.go` — Go Gateway ↔ C# GameServer cross-language E2E tests
  (build tag `integration`). Seven tests covering: full client flow through gateway
  to C# server (auth → enter world → join → input → snapshot), invalid JWT
  rejection, wrong server ID rejection, multiple concurrent clients, client
  disconnect handling, gateway auth validation, and wire protocol JSON compatibility.

### Added
- `transport_flow_test.go` — `TestFullFlow_TransportMatrix` runs the full
  client -> gateway -> gameserver flow over all four per-hop transport
  combinations (kcp/kcp, tcp/kcp, kcp/tcp, tcp/tcp), asserting the registry
  carries the game server's transport, that `EnterWorldResponse.Transport`
  announces it, and that the client can complete auth, join, input and
  snapshots after dialing what was announced.
- `TestEnterWorld_LegacyRegistryEntryIsTCP` — a registry entry with no
  transport field makes the gateway omit the response field, which every
  client reads as TCP.

### Changed
- `MockClient` can now dial any transport: `NewMockClientTransport(kind, addr)`.
  `NewMockClient(addr)` is unchanged and still means TCP.


### Added
- `redis_flow_test.go` — E2E coverage of the full core flow against a shared
  Redis (miniredis), plus reusable helpers (`startGameServer`, `authAndEnterWorld`,
  `joinGameServer`, `awaitEntity`, deadline-based `waitFor` / `waitAddr`).
- `TestRedisBackedFullFlow` — gateway + two game servers, each constructing its
  own `redisstore` clients against one Redis instance (no shared in-memory
  structs): auth → enter world → registry lookup of a self-registered server →
  join token → input → snapshot, and player-count propagation back through Redis.
- `TestSidEnforcement_CrossServer` — a join token minted for game server A is
  accepted by A and rejected by B (distinct server ids, same Redis).
- `TestReconnect_HoldWindow` — TCP drop puts the entity in the reconnect hold
  window (`ServerOpts.HoldTTL` overridden to 5s); reconnect inside the window
  reattaches to the same entity with position/HP preserved. The persisted record
  is deleted mid-hold so a store reload cannot mask the assertion.
- `TestCrossServerEvent_DeathRelay` — a boss kill on a game server publishes a
  `boss_killed` event that reaches the gateway's `events.Relay` sink through
  Redis Streams (consumer group + ACK), payload asserted end to end.
- `TestNakamaTokenCompat` / `TestNakamaToken_AcceptedByGameServer` — tokens
  issued by `nakama/auth.IssueGatewayToken` verify with the gateway's
  `session.VerifyClientJWT` and the join-token path, and are accepted by a live
  game server handshake; a wrong secret is rejected.

### Changed
- `go.mod`: added `github.com/alicebob/miniredis/v2`, `github.com/redis/go-redis/v9`
  and `github.com/duycuong/rpg-mmo/nakama` (with a `replace` to `../nakama`).

### Notes
- Hold-window *expiry* is not asserted here (it would mean waiting out the
  timer); it is covered by gameserver unit tests.
- The game server publishes to `gameserver/events.GameStream`
  (`events:game`) while the gateway binary's relay defaults to
  `gateway/events.DefaultStream` (`global`); the E2E test wires the relay to the
  publisher's stream name so delivery is exercised. The default wiring in the
  two `cmd/` binaries does not line up.
