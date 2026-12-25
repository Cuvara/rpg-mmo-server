# Changelog

All notable changes to the GameServer .NET module will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

- Test-only registered customer command hook (plan s15 cmd-roundtrip, ADR-36 follow-up). `GameServer/Commands/TestHook/IntegrationTestCommandHooks.cs` registers opcode 1500 (`EchoCounter`: per-session int32 counter in `SessionState`, response = counter + payload, one push 2500 with the payload reversed) and 1501 (`Refuse`: dirties the state, answers `integration_refused`, the engine discards the state) so a registered handler round trip can be proven. It exists only with the MSBuild property `CustomerCommandTestHook=true` (defines `CUSTOMER_COMMAND_TEST_HOOK`; every other build removes the file), `dotnet publish` with the property fails with `GSCMD001` (no NativeAOT or Docker image can contain it), and `Program.cs` activates it only inside `#if CUSTOMER_COMMAND_TEST_HOOK` through `GAMESERVER_TEST_CUSTOMER_COMMANDS` (`1` installs, unset/empty/`0` keeps the production hooks, anything else exits 2; not a production knob, in no manifest). Tests: `GameServer.Tests/Commands/CustomerCommandTestHookTests.cs` (the test project links the source; a guard test proves the default `GameServer` assembly lacks the type). Docs: `docs/README.md` configuration table, `docs/DESIGN.md` "Test-only customer command hook". No wire, metric or production behavior change.

- Analytics export to `events:analytics` (hosting-platform ADR 0004 sections 1, 3 and 4; plan s10-analytics-export F2). `GameServer/Events/AnalyticsEmitter` builds `session_end` (final release: leave and hold expiry after the save, kick, transfer, shutdown; `reason`, `duration_s` from the first join of the stay, `map_id`; a reconnect inside the hold keeps the stay), `level` (`level`, `previous_level` omitted without an entity) and `custom` events with the ADR envelope (`schema`, `schema_version` 1, UUIDv7 `event_id`, `occurred_at`, `game_id` from `GameId.GameOrDefault`, `player_id` pseudonym from `ANALYTICS_PLAYER_KEY`), and publishes them through a second `RedisEventStream` instance (`EventStreams.Analytics`, own `MAXLEN ~` and own 4096 drop-oldest queue; the gateway never reads it).
  - **Custom events:** `Program.cs` installs `AnalyticsEmitter.CustomSink` and the new `AnalyticsEmitter.CustomRejectSink` (`OnCustomEventRejected`) once with `AnalyticsHookBinding.Install`, also when the emitter is disabled so every offered event is counted; an install failure is logged per error and the server continues with no sink. Emit-side rejects count once: size reasons as `too_large`, every other reason (including `EntityInvalid`) as `not_allowed`, or `no_sink` when disabled. Shutdown runs the server's dispose (which ends open stays), then `AnalyticsHookBinding.Uninstall()`, then the emitter's dispose.
  - **Limits:** per-player token bucket (1/s, burst 10), per-process bucket (100/s), allowlists, size limits, connected-player check. The `session_end` events of a shutdown (`EndAllSessions`) bypass the per-process bucket, so a shutdown with more than 100 open stays no longer drops the excess as `rate_process`; the queue bound still applies.
  - **Knobs:** `ANALYTICS_PLAYER_KEY` (64 lowercase hex, unset = disabled) and `ANALYTICS_STREAM_MAXLEN` (default 20000, `1000`..`1000000`); a malformed value exits 2 without printing the key. Startup log line `Analytics: enabled -> events:analytics maxlen N, custom names N, keys N` or `disabled (...)`.
  - **Metrics and /status:** `gameserver_analytics_events_published_total` and `gameserver_analytics_events_dropped_total{reason}` (`rate_session`, `rate_process`, `not_allowed`, `too_large`, `no_sink`, `queue_full`, `publish_failed`); new `/status` block `analytics` (`enabled`, `stream`, `stream_maxlen`, `published`, `dropped`) from the emitter's own counters (`AnalyticsStatus`, `AnalyticsDroppedStatus`, source-generated JSON).
  - **Tests:** `GameServer.Tests/Analytics/AnalyticsCustomSinkTests.cs` (end to end through `AnalyticsHooks.Emit`, every drop reason, zero-allocation reject path, disabled and uninstalled sink), `GameServer.Tests/Events/AnalyticsShutdownTests.cs` (more than 100 open stays at shutdown), `GameServer.Tests/Observability/ServerStatusAnalyticsTests.cs`, and the opt-in `TickAllocationBench.CustomEventEmitAllocation` (`BENCH_TICK=1`).
  - **Docs:** `docs/API.md` "Server-internal: the `events:analytics` stream", `docs/METRICS.md`, `docs/README.md` configuration table.

- `GameServer/Analytics/AnalyticsHookBinding` (ADR 0004 section 4, plan s10-analytics-export F1): the engine side of the SGL custom-event hook `Shared.GameLogic.EngineHooks.AnalyticsHooks`. `Install(AnalyticsSink sink, AnalyticsRejectSink rejectSink, int envelopeBytes, List<string> errors, out int eventNameCount, out int dataKeyCount)` compares every SGL limit property with the engine constant, runs `AnalyticsHooks.ValidateDeclarations` once, rejects an envelope reserve outside `0..MaxEventBytes-1`, and only when all pass sets `EventEnvelopeBytes`, then `RejectSink` (the engine counter for the events `Emit` drops: `not_allowed`, `too_large`), then `Sink`; on failure it sets nothing and appends one error line per failure after the existing entries. `Uninstall()` clears the sink and the reject sink and restores the default reserve. The ADR 0004 section 3 limits are engine-owned `const`s of the binding (`MaxSlots` 8, `MaxEventNames` 32, `MaxDataKeys` 32, `MaxNameLength` 32, `MaxKeyLength` 24, `MaxTokenLength` 32, `MaxDataBytes` 512, `MaxEventBytes` 1024), not reads of the SGL properties: in a customer build `AnalyticsHooks.cs` is customer source, so `Install` refuses with one error line per SGL property that differs. SGL `Validate` (and `IsValidName`, `IsValidKey`, `IsValidToken`) is customer source too and only a first filter: the F2 emitter must apply the limits again in engine code before `XADD` (the name, key and token patterns and lengths, and the real serialized byte count of the data and of the whole event), and must size `EventEnvelopeBytes` from the real envelope it writes, because with the SGL default reserve of 320 bytes `EventTooLarge` can never happen (320 + 32 + 512 < 1024). The binding also forwards the members the template docs call frozen for customers (`Emit`, `CustomEventData.AddInteger`/`AddNumber`/`AddBoolean`/`AddToken`, `IsValidName`, `IsValidKey`, `IsAllowedName`, `IsAllowedKey`) and reads `MaxNameLength`, `MaxKeyLength`, `MaxTokenLength`, so all of them are in the contract baseline (12 more class (a) lines) and the stub gate checks them. `AnalyticsHookBindingTests` (in `GameServer.Tests/Analytics/AnalyticsHooksTests.cs`) cover the constants, the limit comparison per field, `Install` success and every refusal path, `Uninstall`, `SinkResult`, `IsSizeRejection` for all 12 reasons and the forwarders. Allocation-free helpers for the custom-event emitter read a `CustomEventData` (`Count`, `Overflowed`, `GetKey`, `GetKind`, `GetInteger`, `GetNumber`, `GetBoolean`, `GetToken`) and wrap `Validate`, `DataBytesUpperBound` and `IsValidToken`; `SinkResult` and `IsSizeRejection` map sink and reject outcomes. Content-agnostic, no `Scaffolding` reference, and not wired into `Program.cs` yet (task F2). No knob, metric, wire or golden vector change.
- Engine contract `0.4` (`GameServer.Content.EngineContract.Version`, `Shared.GameLogic.SglIdentity.EngineContract`, `tools/sgl-template/engine-contract-version`), SGL 0.14.0: a MINOR, additive bump on top of develop's `0.3` (`CommandHooks`, ADR-36). `Shared.GameLogic.Contract/contract-baseline.txt` gains 62 signatures against develop's `0.3` baseline (598 -> 660), all additions in `Shared.GameLogic.EngineHooks` (`AnalyticsHooks`, `CustomEventData` and the related class (a) members, including `AnalyticsHooks.RejectSink`, delegate `AnalyticsRejectSink` and `AnalyticsRejectReason.EntityInvalid`, and the limits as static properties instead of `const`); no develop line removed or changed, and `classification.tsv` carries both sides' rules. A 0.4 engine still loads 0.3, 0.2 and 0.1 SGLs; an SGL declaring 0.4 is refused by a 0.3 engine. `EngineContractTests` now expects `0.4`, `0.3`, `0.2` and `0.1` compatible and `0.5` and `1.0` incompatible. SGL 0.14.0 follows develop's 0.13.0 (s9-extensibility); 0.13.0 was the pre-merge s10 number and s10 never tagged it. Docs: `docs/SGL-ENGINE-CONTRACT.md` (engine hooks, versioning, regenerated inventory).
- Custom content fields (ADR-36 decision 4). An optional `custom-fields.json` beside `items.json` declares the customer's typed fields for items, abilities, stats and statuses; each entry carries values in a reserved `custom` member. `ContentLoader` reads both with a `JsonDocument` walk into `CustomJsonValue` (`GameServer/Content/CustomFieldJson.cs`, no reflection JSON), validates them at boot with `CustomFieldTable.TryCreate` (all four targets) and `ContentHooks.ValidateCustomFields` (`CF301`), and refuses to boot with every error in one report (ADR-19 decision 2). `ContentDatabase.CustomFields` carries the table, also through `CatalogSnapshot` rebuilds, so `CommandHooks` read it via `context.Content`; there is no tick-path access. `/content` gains `customFields` when the file exists; without the file the served bytes and hash are unchanged. A Nakama-sourced catalog keeps each repository item's `custom` member in the served items. Tests: `GameServer.Tests/Content/CustomFieldLoaderTests.cs`. Docs: `docs/DESIGN.md` "Custom content fields at boot".

- Customer command dispatch (ADR-36). Requests in the customer range 1000-1999 are routed to `Shared.GameLogic.EngineHooks.CommandHooks` through a table built once at boot (`GameServer/Commands/CommandRouter.Customer.cs`, `CustomerCommandTable.cs`), so a customer adds a command with no engine change. Admission after the shared bucket: unregistered opcode `unknown_opcode`, request payload over 4096 bytes `invalid_payload`, per-connection rate-class bucket or full queue `rate_limited`. The engine checks every value read back from the handler (error code, response length, push count, push opcode 2000-2999, push payload size) before it sends a push or commits session state; a failed check or a throwing handler answers `unavailable`. Per-connection buffers and buckets are allocated on the first customer command. No wire, `wire.proto`, join-path or `Net/` change. Limits are ADR-36 placeholders, none measured. Tests: `GameServer.Tests/Commands/CustomerCommandTests.cs`.
  - **Metrics:** `gameserver_commands_customer_received_total`, `_accepted_total`, `_rejected_total{reason}` (`unknown_opcode`, `invalid_payload`, `rate_limited`, `unavailable`, `customer_error`; no opcode label) and `gameserver_commands_customer_duration_milliseconds`. The existing `gameserver_commands_*` counters include customer commands. Reference: `docs/METRICS.md`.
  - **Docs:** `docs/DESIGN.md` "Customer command dispatch", non-normative pointer in `docs/API.md` "Command channel".

- SGL client reference inventory (ADR 0002 follow-up 21). `Shared.GameLogic.Contract/client-inventory/` holds the generated `inventory.tsv`, `files.tsv` and `unresolved.tsv`, plus a README: the `Shared.GameLogic` signatures referenced by `com.cuvara.netcode`, `com.cuvara.dots` and the reference client `IndieRPGMMOAdventure` at the refs the client pins, each marked `frozen` or `not-frozen` against `contract-baseline.txt`, and each source file marked plain C# or Unity (601 files, 400 inventory lines: 274 frozen, 126 not-frozen; files gated by asmdef `versionDefines` are classified `unity` with reason `define:<SYMBOL>` and their SGL references are counted). Generator `GameServer.Tests/Contract/ClientReferenceInventory.cs`; tests `GameServer.Tests/Contract/ClientInventoryTests.cs` (the baseline check, format checks and a generator self-test that covers define-gated sources). Default test runs read the committed files only; regeneration needs `SGL_CLIENT_INVENTORY_REGEN=1` and local clones of the three repos (`SGL_CLIENT_INVENTORY_CLIENT_REPO`, `_NETCODE_REPO`, `_DOTS_REPO`, `SGL_CLIENT_INVENTORY_CLIENT_REF`). Docs: `docs/SGL-CLIENT-INVENTORY.md`. No change to `contract-baseline.txt`, `classification.tsv`, `Shared.GameLogic` or the wire.

- Authoring guides in the SGL customer template (D10). `tools/sgl-template/template/SglTools/docs/guides/` holds step-by-step guides to add a skill, add an item, add an enemy and change a rule hook, plus an index `README.md` with the common closing steps (a new xUnit test in `SglTools/Shared.GameLogic.Tests/`, `sgl-golden.sh` and `sgl-identity.py --write`/`--check`) and the rule that a new hook or a hook signature change is an engine contract change (MINOR bump). They are exported with the template and linked from `SglTools/README.md` and `tools/sgl-template/README.md`, which also link `RELEASE-ASSET.md`. `tools/sgl-template/tests/export_test.sh` allows files under `SglTools/docs/`. Docs only: no rule, content or contract value changes.

- Golden vector generator in the SGL customer template (D5). `tools/sgl-template/template/SglTools/Shared.GameLogic.Tests/Generator/` ports the engine builders for `vec2`, `movement`, `combat`, `validation`, `motor3d`, `projectile` and `hitbox_rewind`; the `Regenerate` test is skipped unless `SGL_GOLDEN_REGEN=1`. New command `SglTools/sgl-golden.sh [--sgl-path <path>] [--check]` regenerates in place and prints the `git diff --stat`, or with `--check` compares against a temp regeneration and exits 1 on drift. `aoi.json` and `snapshot_merger.json` stay replay-only. `tools/sgl-template/tests/export_test.sh` gains a drift guard (clean export: template output equals the engine vectors) and a scratch-export rule-change demo (replay fails on stale vectors, passes after `sgl-golden.sh`). Docs: template `README.md` and `SglTools/README.md` ("Regenerating golden vectors"). No engine generator, committed vector or gameplay value changes.

- Compiled engine contract version `0.2` on both `GameServer.Content.EngineContract.Version` and `Shared.GameLogic.SglIdentity.EngineContract`, with same-major/server-minor compatibility checks and freshness tests against `tools/sgl-template/engine-contract-version`.
- Registry hash `servers:id:{id}` gains an eleventh field, `engine_contract` (`GameServer.Content.EngineContract.Version`, `MAJOR.MINOR`), after `sgl_version`. `ServerInfo.EngineContract` and `RegistrationOptions.EngineContract` (defaults to the compiled version) carry it; `RedisServerRegistry` always passes it as `ARGV[13]` of the shared register script (an empty string when empty, never omitted) and reads it back, absent meaning empty. The combined register+admissions script now copies admitted user ids from `ARGV[14]`, so the engine contract never lands in `servers:admitted:*`. `RegisterLua` stays byte-identical to `backend/shared/testdata/multigame/register.lua`. The registration log line adds `engine_contract=`. `/status` `sgl.engine_contract` reports the same value. Provenance only on the registry: the gateway reads the hash field into Go `storage.ServerInfo.EngineContract`. Tests: `GameServer.Tests/Registry/RegistryContractTests.cs` (eleven fields, shared script, `ARGV[13]` always present, admissions offset), `RedisServerRegistryTests` (hash shape, admitted set excludes the engine contract), `RegistrationServiceTests`, `GameServer.Tests/Observability/ServerStatusSglTests.cs`.

- `/status` now exposes `schema_ahead`, `schema_db_version`, and `schema_binary_version`, with the `gameserver_schema_ahead` gauge for rollback visibility.

- `GameServer.Tests/Bench/IdleEnemyRetentionBench` (#557): opt-in (`BENCH_IDLE_RETENTION=1`) bench that drives the tick loop and enemy spawner with no player for `BENCH_IDLE_MINUTES` (default 60) simulated minutes and reads `GC.GetTotalMemory(true)` after a forced full collection every 10 minutes, enemies on and off. It measures retained memory, which `docker stats` on an idle container cannot separate from garbage because the idle server barely collects. Skipped in ordinary `dotnet test`.
- `hold_state` log line (issue #546, readiness gate G5 churn continuity). When a disconnect marks a player's entity `Linkdead`, the server writes one INFO line through its `ILogger`: `Player {UserId} hold_state kind={Kind} tick={Tick} x={X} y={Y} hp={Hp}`. `kind` is `hold` for a non-graceful disconnect and `release` for a graceful leave. `tick` is the server's base tick (`current_tick` on `/status`, `Tick` on snapshots). `x`, `y` and `hp` are read in the same world update that sets `Linkdead`, so they are the state a hold freezes and a graceful save persists; `x` and `y` are formatted with `"R"` and the invariant culture so they round-trip the float32 exactly. When the entity cannot be resolved the line still appears with `x=NaN y=NaN hp=-1`. Once per disconnect, never per tick. The existing `left; saving and releasing the entity` and `disconnected, holding entity` lines are unchanged. No wire, proto, `Shared.GameLogic`, metric or knob change. The load harness (`backend/loadtest`) parses it to judge a churn rejoin against the hold-start state. Test: `GameServer.Tests/Server/HoldStateLogTests.cs`.

- `ServerDefaults.AoiRadius` (`50f`), `KeyframeInterval` (`30`), `MapWidth` (`1000f`) and `MapHeight` (`1000f`): engine-owned copies of the Shared.GameLogic `GameConstants` defaults, same values. The engine reads these instead of the SGL members (see the engine hooks entry under Changed).
- Engine hooks and the stub gate (engine-sim, engine-config, contract-gate; ADR-35). New `Shared.GameLogic.EngineHooks` (`CombatHooks`, `StatusHooks`, `TuningHooks`, `ContentHooks`): static classes with frozen signatures whose default bodies delegate one to one to the existing rule code; values are static members, never `const`. New always-on test `GameServer.Tests/Contract/StubProofGateTests.Engine_compiles_against_the_class_a_stub`: it compiles `GameServer/**/*.cs` against a stub SGL that keeps only the class (a) members and fails listing each error, so `ci-dotnet.yml` runs it in the ordinary `dotnet test`. The report rewrite `stub-proof.txt` stays opt-in (`SGL_STUB_PROOF=1`). `ContractCompatSelfTests` now also prove that a removed hook member and a removed `GameConstants.DefaultTickRate` make `ContractCompatTests` fail. Docs: `docs/SGL-ENGINE-CONTRACT.md`, ADR-35 in `backend/docs/ARCHITECTURE-DECISIONS.md`.
- `/status` reports the server's SGL identity (sgl-id-registry-status). New `sgl` object: `id` (`SglIdentity.Id`), `version` (`SglIdentity.Version`), `tree_id`, `tree_id_kind` and `build_id` (from the new provenance-only env vars `GAMESERVER_SGL_TREE_ID`, `GAMESERVER_SGL_TREE_ID_KIND`, `GAMESERVER_BUILD_ID`; read once at startup, never compared, empty strings when unset), `require_sgl_id` and `sgl_mismatch` (the two policy knobs in force). Type `SglStatus` is covered by the source-generated `ServerStatusContext` (NativeAOT safe). The startup "SGL identity" log line now also names the version, tree id, tree id kind and build id. Tests: `GameServer.Tests/Observability/ServerStatusSglTests.cs`. Docs: `docs/METRICS.md` (`/status` fields), `docs/README.md` (knob table).
- Registry hash `servers:id:{id}` carries `sgl_id` (`SglIdentity.Id`) and `sgl_version` (`SglIdentity.Version`), written by `RedisServerRegistry`; the Go reader (`shared/storage/redisstore`) reads them and treats their absence (an older pod) as empty. Informational only: no registration or lookup depends on them. Docs: `docs/API.md` registry entry.
- SGL identity on the join handshake (sgl-id-wire). `JoinTokenRequest.sgl_id` (field 3) and `JoinTokenResponse.sgl_id` (field 7) are read and written in both encodings; the legacy JSON name is `sgl_id`, omitted when empty. The join compares the client's id with `Shared.GameLogic.SglIdentity.Id` (ordinal) in a new step 1c, after the protocol version check and before the JWT (`GameServer/Server/SglIdCheck.cs`). Equal ids join. A different id is refused with the new named error `sgl_version_mismatch` (`WireProtocol.ReasonSglVersionMismatch`) through the same `SendError` path as `protocol_version_mismatch`, on sealed and unsealed listeners alike, and logged at Warning with both ids. An empty id (a client built before the field) is admitted and counted. Every join reply, success and every refusal including `encoding_cannot_seal`, carries the server's `sgl_id`. Additive: `WireProtocol.ProtocolVersion` stays `3`, golden vectors unchanged, no SGL change.
  - **Knobs:** `GAMESERVER_REQUIRE_SGL_ID` (`--require-sgl-id`, `0`|`1`, default `0`): `1` refuses a client without `sgl_id` with `sgl_version_mismatch`. `GAMESERVER_SGL_MISMATCH` (`--sgl-mismatch`, `refuse`|`warn`, default `refuse`): `warn` admits a mismatched client, logs both ids once per connection and counts it. Any other value of either fails startup with exit code 2. The policy in force is logged once at boot.
  - **Metrics:** `gameserver_handshakes_rejected_total{reason="sgl_version"}` (also in `/status` `handshakes_rejected`), `gameserver_handshakes_sgl_unidentified_total` and `gameserver_handshakes_sgl_mismatch_warned_total`. Reference: `docs/METRICS.md`.
  - **Tests:** `GameServer.Tests/Server/SglIdHandshakeTests.cs` (match, mismatch, empty by default and under require, warn mode, refusal before JWT, protocol refusal first, sealed listener, decision table, knob parsing; JSON and protobuf), `GameServer.Tests/Net/WireJsonSglIdTests.cs` (JSON and protobuf round trip, omission when empty), and `SealedRefusalNamesItselfTests` now asserts `sgl_id` on the `encoding_cannot_seal` reply.
  - **Docs:** `docs/API.md` "Shared.GameLogic identity — `sgl_id`" (normative: fields, error string, legacy policy, both knobs) and the join refusal table (new row 4), `docs/README.md` configuration table, `docs/METRICS.md`, `docs/DESIGN.md` "The join handshake check".

  - **QA fixes:** `Shared.GameLogic.SglIdentity` is classified (b) in `Shared.GameLogic.Contract/classification.tsv`. `SglIdCheck.ForLog` replaces control and non-printable-ASCII characters with `?` so an unauthenticated peer cannot forge log lines. Startup reports every invalid SGL knob before exiting 2. The metrics label test drives the two new counters.

### Changed

- `GameManifest.CompiledSharedGameLogicVersion` moves to `0.14.1` with the Shared.GameLogic 0.14.1 patch (the `sgl-template` customer test suite now replays `custom_fields.json`; no SGL source, API, vector or simulation change; engine contract stays `0.4`). `backend/content/game.json` `shared_gamelogic_version` stays `0.14.0`: only the major is compared, so existing content trees still boot. Guard test: `GameManifestTests.CompiledVersionMatchesPackage`. `docs/DESIGN.md` shows `SglIdentity.Version` `0.14.1`.
- `GameManifest.CompiledSharedGameLogicVersion` and `backend/content/game.json` `shared_gamelogic_version` move to `0.14.0` with the Shared.GameLogic 0.14.0 bump (`AnalyticsHooks` custom-event hook, engine contract 0.4, additive). Same major, so existing content trees still boot. Guard test: `GameManifestTests.CompiledVersionMatchesPackage`. `docs/DESIGN.md` shows `SglIdentity.Version` `0.14.0` and `EngineContract` `0.4`.
- Compiled engine contract version moves to `0.3` (`GameServer.Content.EngineContract.Version`; `Shared.GameLogic.SglIdentity.EngineContract` is regenerated from the same file) with the ADR-36 MINOR bump of `tools/sgl-template/engine-contract-version`, taken over develop's `0.2` at the s9-extensibility integration merge. Same major, so SGLs built against `0.1` and `0.2` stay compatible and `0.4` is refused; `GameServer.Tests/Sgl/EngineContractTests` follows.

- SGL engine contract artifacts regenerated (`Shared.GameLogic.Contract/contract-baseline.txt`, `stub-proof.txt`, `docs/SGL-ENGINE-CONTRACT.md`) for the custom field loader: the engine now depends on the custom field types, `CustomFieldTable.TryCreate`, `ContentDatabase.CustomFields`, the 6-argument `ContentDatabase` constructor and `ContentHooks.ValidateCustomFields`. The 5-argument `ContentDatabase` constructor line leaves the baseline because the engine no longer calls it; it still exists in Shared.GameLogic, so the engine's dependency narrows and Shared.GameLogic is unchanged.
- `GameManifest.CompiledSharedGameLogicVersion` and `backend/content/game.json` `shared_gamelogic_version` move to `0.13.0` with the Shared.GameLogic 0.13.0 bump (ADR-36 customer command hooks and custom content fields, additive; engine contract 0.3). Same major, so existing content trees still boot. Guard test: `GameManifestTests.CompiledVersionMatchesPackage`.
- `GameManifest.CompiledSharedGameLogicVersion` and `backend/content/game.json` `shared_gamelogic_version` move to `0.12.0` with the Shared.GameLogic 0.12.0 bump (client-side `ChatHooks`/`ChatFilter`, additive). Same major, so existing content trees still boot. Guard test: `GameManifestTests.CompiledVersionMatchesPackage`.
- `tools/sgl-template/` customer CI (sv-sgl-ci-template): the exported `sgl-ci.yml` `sgl-scan` job now runs the public image `ghcr.io/cuvara/sgl-scan` pinned by digest, with no `SGL_SCAN_TOKEN` and no private checkout. It fails with a clear message while the digest is a placeholder, and it never skips. Exit codes 0, 1 and 2 keep their meaning. The `unity-client` job is now a real compile with `game-ci/unity-builder` pinned by SHA, Unity version from `ProjectSettings/ProjectVersion.txt`, `Library` cache keyed on `Packages/packages-lock.json`; it fails and names the missing secrets `UNITY_LICENSE`, `UNITY_EMAIL` and `UNITY_PASSWORD`. `tests/export_test.sh` checks the workflow content. No change to `Shared.GameLogic` or GameServer. The exported file set is unchanged.
- `GameManifest.CompiledSharedGameLogicVersion` and `backend/content/game.json` `shared_gamelogic_version` move to `0.11.0` with the Shared.GameLogic 0.11.0 bump (`SglIdentity.EngineContract`, additive). Same major, so existing content trees still boot. Guard test: `GameManifestTests.CompiledVersionMatchesPackage`.
- The game server reaches game rules only through engine hooks (engine-sim, engine-config, contract-gate; ADR-35). Simulation paths call `Shared.GameLogic.EngineHooks`: `CombatResolver`, `GameplaySystems`, `EcsWorld`, `WorldReader` and `GameplayState` call `CombatHooks` (`CalculateEffectDamage`, `CalculateEffectHeal`, `ClampHeal`, `MaxRewindMs`) and `StatusHooks` (`Effective*`, `DefaultCapacity`); `InputHandler` calls `CombatHooks.CalculateDamage`/`ClampRewind` and `TuningHooks.AttackRange`/`InputDeadzoneSq`/`AttackCooldownTicks`/`MaxBankedMovementTicks`; the scaffolding bot spawner, enemy AI and enemy combat use `TuningHooks.AttackRange` and `StatusHooks.EffectiveSpeed`. Configuration, content and economy paths call the same hooks: content, catalog and vendor-point validation, map geometry validation and economy level lookup call `ContentHooks`, and the AOI radius, keyframe interval and default map size come from `ServerDefaults` (the `EcsWorld` default AOI radius is `ServerDefaults.AoiRadius`). `GameConstants.DefaultTickRate` stays the shared constant and is now class (a) in `classification.tsv`, with the whole `EngineHooks` namespace (class (a), frozen signatures); the class (b) and (c) rules for members the engine no longer references stay and list as matching nothing. New class (g), tool-generated build identity, holds `Shared.GameLogic.SglIdentity`: the engine reads its names, its values change with every SGL edit and release, so it is never in the baseline; the stub keeps it verbatim and an SGL without it fails the gate. `contract-baseline.txt`, the generated section of `docs/SGL-ENGINE-CONTRACT.md` and `stub-proof.txt` are regenerated. Engine contract version `0.1` -> `0.2` (MINOR, additive; `tools/sgl-template/engine-contract-version`). No behaviour change: same defaults, same validation errors in the same order, knob names and parsing unchanged, golden vectors unchanged, tick allocation unchanged. The wire `protocol_version` and `wire.proto` are unchanged. **Deployment order:** the SGL content id (`SglIdentity.Id`) changes with the new files, so a server from this change refuses clients on `sgl-v0.9.0` with `sgl_version_mismatch` under the default `GAMESERVER_SGL_MISMATCH=refuse`; tag `sgl-v0.10.0`, move the client pin, then deploy.
- `GameManifest.CompiledSharedGameLogicVersion` and `backend/content/game.json` `shared_gamelogic_version` move to `0.10.0` with the Shared.GameLogic 0.10.0 bump (engine hooks, additive). Same major, so existing content trees still boot. Guard test: `GameManifestTests.CompiledVersionMatchesPackage`.
- `GameManifest.CompiledSharedGameLogicVersion` and `backend/content/game.json` `shared_gamelogic_version` move to `0.9.0` with the Shared.GameLogic 0.9.0 bump (new `SglIdentity`). Same major, so existing content trees still boot. Guard test: `GameManifestTests.CompiledVersionMatchesPackage`.

### Fixed

- Custom analytics events are checked again in engine code before they are queued (plan s10-analytics-export F2 verify finding 1). The emitter re-validated only through `AnalyticsHookBinding.Validate`, a forward to the SGL `AnalyticsHooks.Validate`, which is customer source in a customer build, so an SGL that validates nothing (or a caller of the public `AnalyticsHooks.Sink` getter) could export undeclared keys, free-text tokens such as an email address and oversized data. The new `GameServer/Events/AnalyticsCustomEventRules.Check` runs after the SGL first filter, allocation-free with hand-written character loops and the `AnalyticsHookBinding` constants: name `^[a-z][a-z0-9_.]{0,31}$` and declared, at most 8 slots and not overflowed, data and whole-event size against the real envelope, each key `^[a-z][a-z0-9_.]{0,23}$`, declared and unique, numbers finite, tokens `^[a-z0-9_.:-]{1,32}$`. The allowlists are the engine's own copy (`AnalyticsAllowlist`, frozen sets), read once and checked in the emitter's constructor; a declaration the engine refuses leaves both lists empty, so every custom event is `not_allowed`, and `Program.cs` logs each error. The drain also measures the serialized `data` object and drops it as `too_large` above 512 bytes, next to the whole-event check. Drops count `not_allowed` or `too_large`.
- `AnalyticsEmitter.PlayerConnected` looks up and marks the open stay under the stays lock (verify finding 3), so a hold-expiry `EndSession` racing a reconnect can no longer leave the join marked on a removed stay, with its custom events refused and no `session_end` at its final release.
- A dungeon instance now shuts itself down when its last member leaves through `MsgTransferMap` (ADR-26 decisions 6 and 7). `HandleTransferMapAsync` removes the entity outright and schedules no reconnect hold, but it never evaluated `ShouldShutdownEmptyInstance`, so the normal client-driven return left the pod `Allocated` forever: no hold expiry ever fired, and the join deadline does not apply once a player has joined. The transfer success path now calls `ShutdownIfInstanceFinished()` after the entity removal, gauge and registration updates, as `KickPlayerAsync` already did, and only when the transferring connection was still the registered one. The rule itself, the refusals (`map_id is required`, `already on this map`) and every number are unchanged; no wire, proto, knob or `Shared.GameLogic` change. Tests in `GameServer.Tests/Server/DungeonInstanceTests.cs`: the last member transferring out shuts the instance down (with a 5-minute hold, so a hold expiry cannot explain it), a transfer with a second member still connected does not (and the second member's transfer then does), a map server whose last player transfers out does not, the two refusals leave the player and the instance in place, and the transfer-time save in dungeon mode writes HP only and leaves the origin row's `map_id`, `x` and `y` intact. Docs: `docs/DESIGN.md` "Dungeon mode".
- The SGL stub proof (`GameServer.Tests/Contract/StubProof.cs`) kept a non-visible constructor of a baseline type with its original parameters, so a private or internal constructor taking a type outside the stub (`CustomFieldTable`, `CustomJsonValue`) broke the stub build. Such a constructor now becomes one parameterless placeholder of the same accessibility per class (none when the class already has a parameterless constructor, none for structs). New `StubProofTests` cases cover it.
- Damage and death events whose target or source despawned in the same tick (a killing blow) now carry that participant's handle on Protobuf and its id on JSON, instead of `0` or an empty string (#624). `SnapshotDeltaState` removed despawned entities from its sent-state and handle tables before it appended events, so the victim resolved as unknown. It now records the key, handle and id of every entity removed by the current delta in a reused scratch list, and the event participant lookup falls back to it; no new per-tick allocation. The handle stays resolvable on the client because a removal never unbinds a handle within an interval. Wire format and `wire.proto` unchanged; on a keyframe such a participant is still reported as `0`. Docs: `docs/API.md` events section. Tests: `GameServer.Tests/Snapshot/KillingBlowEventTests.cs`.
- Publish admitted user ids and `player_count` atomically so gateway allocation reservations count each admitted user once (#612). Connection changes, (re)registration and every heartbeat publish a serialized connection snapshot and refresh the admitted-set TTL. The set is game-server-owned `servers:admitted:{game}:{id}`; `alloc:` stays gateway-only. Redis registration combines the canonical register and publish scripts in one call, avoiding a count/set mismatch window; later publish failures are logged separately from registration failures. Ownership-checked deregistration removes the set with the hash. Tests cover concurrent re-registration, foreign-game cleanup refusal and adjacent sets in map lookup. C# CI also runs when the shared publish-script fixture changes.

- Normal boot passes its logger to migrations and records a summary warning when an older image runs against a newer schema (#605).

- `RedisEventStreamRedisTests.Publish_TrimsWithMaxLen` no longer fails in full-suite runs with only 108-219 of 300 events XADDed. The 300 events fit the 4096-slot publish queue, so none are displaced by overflow; the drain was only slow under host load and the flat 10 s wait expired first. The test now waits while `Published` keeps increasing (15 s without progress or 60 s overall ends it), stops early when every event is accounted for as published, failed or dropped, and on failure reports the published, failure and drop counts. The `MAXLEN` guard (#202, `Assert.InRange(len, 10, total - 1)`) is unchanged. Test only; no product code changed.
- Idle memory growth of an empty map server (Fixes #557). With no player online the scaffolding enemies walk to the map centre and `EnemyReapSystem` despawns them, and `EnemySpawnSystem` minted a new id `enemy-N` for every replacement (about 80 per minute). Every distinct id keeps an `EcsWorld` stable key for the life of the world and a `SimRecord` with a `StatusSet` and a stat array, so the process grew without bound: measured 91-117 KiB of retained memory per idle minute after a forced full GC (`IdleEnemyRetentionBench`, develop `07d649c0`), which is the I1 idle `map02` slope (about 0.10 MiB/min, 178 MiB after 26 h of uptime). After the fix retained memory is flat after a 10-minute warm-up, and 25-player loaded memory is unchanged (record `backend/docs/measurements/2026-12-15-map02-memory-557.md`). Enemy ids now come from a quarantined pool like projectile and item ids: `WorldWriter.RentRecycledActorId(prefix)` rents from a per-prefix `EntityIdPool` and marks the id's record with its pool (`SimRecord.IdPool`, which `ResetPayload` leaves alone), and `GameplayState.OnEntityRemoved` returns the id after `IdQuarantineSeconds` (10 s). Distinct enemy ids, stable keys and records are bounded by the most enemies ever alive plus one quarantine window of churn. A reused id is the same string instance, so the pool allocates nothing once warm; record versions keep increasing across lives. The core stays content-agnostic (the prefix `enemy-` lives in `Scaffolding`). `EnemySpawnState.NextEnemyNumber` is replaced by the `Spawned` counter (`EnemySpawner.SpawnedCount`), because the number of distinct ids no longer measures turnover. No wire, proto or `Shared.GameLogic` change. Tests: `EnemyAiCharacterizationTests` (`ReapedEnemyIdIsNotReusedBeforeTheQuarantineElapses`, `IdleEnemyChurnKeepsIdsStableKeysAndRecordsBounded` over 20 simulated minutes, `ReusedEnemyIdKeepsRaisingRecordVersions`, replacing `ReapedEnemyIdsAreNotReused`); `BotPlayerTests.BotsEngageAndKillEnemies` counts spawns instead of distinct ids.
- #545: cap each server's shared PostgreSQL pool (`GAMESERVER_DB_MAX_POOL_SIZE`, default 8), bound removal saves (`GAMESERVER_SAVE_CONCURRENCY`, default 4), and retry captured snapshots up to five attempts with bounded backoff. Exhausted saves log the player id at Error and expose retry/give-up metrics plus `/status` `player_saves_failed`; periodic sweeps keep their existing semantics.
- A graceful leave (`MsgDisconnect`) no longer logs `Read loop error ... ObjectDisposedException: The CancellationTokenSource has been disposed`, and a superseded connection no longer logs `Write loop error ...` with the same exception. The read loop runs the handler that closes the connection, the connection handler's `finally` then disposes it, and the read loop resumed into a loop condition that read `_cts.Token` from the freed source; the write loop read `_cts.Token` for its next mutex wait or flush after a supersede had disposed the connection mid-write. `Connection` now reads the token cached at construction (`_closingToken`, already behind `Closing`) everywhere it read `_cts.Token`; `Close()` always cancels before `Dispose()` frees the source, so the loops see a cancelled token and end cleanly. The leave itself already completed (save and release ran), so only the warning and the log noise change. No per-tick allocation: the token is a cached struct. Found by the I4 churn matrix (`churn-i4-c2-graceful-20261209T130605Z`: 3 of 4 graceful leaves; `churn-i4-lc2-jitter-abrupt-20261209T142616Z`: 4 write-loop errors in 200 supersedes; `churn-i4-m2-probe-load-20261209T143951Z`: 12 read-loop errors from the probe's graceful leaves; `backend/docs/measurements/2026-12-09-churn-i4.md`). Tests: `GameServer.Tests/Net/ConnectionGracefulLeaveTests.cs` (read loop in both encodings, write loop disposed mid-write; all three fail on the old code with the same warning).
- `KcpCounterSampler.Dispose` no longer disposes its stop signal while the sampler thread may still run. Before, Dispose waited up to 5 s for the thread and then disposed the `ManualResetEventSlim` anyway, so a thread stuck in a slow sample would hit `ObjectDisposedException` on its next `Wait` and take the process down. Now the last of Dispose and the thread to let go of the signal disposes it: after a join timeout Dispose logs a warning and returns, and the thread disposes the signal when it leaves its loop. Dispose also reads the thread under a new lifecycle lock instead of the sample lock, so a sample in progress no longer holds Dispose past its join timeout. The join timeout is an internal init property (`JoinTimeout`, default 5 s) for tests. Tests: `GameServer.Tests/Diagnostics/KcpCounterSamplerTests.cs` (`DisposeJoinTimeout_LeavesTheStopSignalToTheThread_WhichExitsCleanly`, `Dispose_WithoutStart_DoesNotThrow_AndStartAfterDisposeStartsNothing`).
- `SnapshotAllocationTests.DeltaEncodeAndFrameWrite_AllocateNothingAfterWarmup` no longer flakes under background GC. In CI run 48127387822 it failed with "50 viewers, v3, encode 7848 B" and passed on rerun. The encoder did not allocate: a background GC that ended its mark phase inside the window voided the thread's allocation context, and `GC.GetAllocatedBytesForCurrentThread` then counted the unused tail of that context as allocated (the SC-003 mechanism). The test now opens its window with `ThreadAllocation.Begin()`, which empties the context with a blocking gen0 collection. The assertion is still exactly zero bytes for encode and frame on every measured call. Under forced background GCs the measured window went from 20/60 failures to 0/60. No product code changed.
- Eleven tests that failed under host load in full runs on 2026-12-09 (and passed in isolation) are deterministic now. No test was deleted or skipped, no assertion bound was loosened, and no product code changed:
  - `KcpDeliveryTrackingTests` allocation probe: same background-GC allocation-context tail as `SnapshotAllocationTests`; both windows now open with `ThreadAllocation.Begin()`.
  - `EnemyAiCharacterizationTests.OneTickOfMovement_IsBitExactAgainstTheAisOwnArithmetic`: unseeded placement with separation 0.8 pushed two spawns apart in about 2.6% of runs (random, not load); now seed 7 and separation 0, as the sibling spawn-circle test does.
  - `AgonesAllocationGateTests`: 10 s cancellation and `WaitAsync` deadlines plus a `DateTime.UtcNow` wait; now 60 s hang guards on `Stopwatch`.
  - `TickPacingCpuTests`: the CPU bound read `Process.TotalProcessorTime`, which bills every thread in the test host (threads left running by earlier test classes read 2.9-3.6 ms per tick while the loop held 60 Hz). The test now measures the tick thread's own CPU: the counting phase runs on that thread and reads `QueryThreadCycleTime` (Windows, calibrated against `Stopwatch`; `GetThreadTimes` is quantum-sampled) or `clock_gettime(CLOCK_THREAD_CPUTIME_ID)` (Linux, macOS), falling back to process CPU elsewhere (`cpu_source=process`). Both bounds are unchanged (60 Hz within 3%, under 0.8 ms CPU per tick). Host load can still stretch wall pacing, so the test passes on the first of up to 3 windows that holds both bounds and reports every window. Idle reads about 39 us per tick; a temporary 2 ms spin per tick read about 2050 us in every window.
  - `GracefulLeaveTests.ADrop_StillGetsTheReconnectHold`: `OnPlayerDisconnected` registers the hold before it sets the Linkdead tag, so a single read of `IsLinkdead` raced the teardown thread; the test now waits for the tag.
  - `HandshakeHardeningTests.PendingPool_CapIsEnforcedAndCounted`: the 1 s handshake deadline could expire during the five sequential connects, so `pool_full` stopped short of 3; now 6 s.
  - `KcpGameplayTests.VanishedClient_IsDetectedBySilence_AndThePlayerLeaves`: an 800 ms idle timeout could idle out the still-live client before the test checked it; now 3 s with a 30 s bounded wait for the expected leave.
  - `EntityLifecycleTests` (`AbortedJoin_DoesNotDisturbAnotherPlayersOnlineCount`, `AbruptDisconnect_DropsTheConnectionTheBroadcastIterates`, `ClientVanishingDuringJoin`): with a 1 s idle timeout a host stall idled out a live client, during the join or before the final count. The vanishing tests now share one 5 s idle timeout (`SafeIdleMs`) and wait up to 30 s (`VanishWait`) for the vanished client to leave.
  - `KcpGameplayTests.SessionCap_RefusesExtraSessions_AndIsReportedOnMetrics`: the refused client keeps retransmitting its opener, so the rejected-session counter could rise between the instrument read and the stats read it was compared with. The instrument value is now checked between counter reads taken just before and just after `RecordObservableInstruments`; the live-session gauge must still read exactly 3.
  - `TickPacingWindowsTests.TickSleeper_UsesHighResolutionTimerOnWindows_AndWakesOnCancel`: under host load a 5 ms high-resolution sleep was descheduled to 15.6 ms. The 3-12 ms bounds are unchanged: the lower bound is checked on every attempt and the upper bound must hold in the best of up to 10 attempts, so a sleeper that fell back to the 15.625 ms timer quantum still fails every attempt.

### Added

- `SnapshotBandwidthBench` (`GameServer.Tests/Bench/`, gated by `BENCH_TICK=1`, never runs in CI): in-process per-client downstream snapshot bandwidth for the D1 entity mix, with a per-field byte attribution and a per-entity update-gap tracker. It runs the real `TickLoop`, `EnemySpawner`, `Connection.DeltaState.Encode` and `SnapshotFrameWriter` on simulated ticks and counts the bytes. Knobs: `BENCH_BW_LEVELS`, `BENCH_BW_SECONDS`, `BENCH_BW_WARMUP_SECONDS`, `BENCH_BW_RUN_ID`, `BENCH_BW_MOVEMENT` (`cluster`, `engaged`, `engaged-tight`, `still`) and `BENCH_BW_ARM` (`control`, `kf60`, `kf150`, `aoi40`, `aoi35`, `w20`, `w20bt`, `w15bt`, `cap3300`). Test-only: no product change, no new `GAMESERVER_*` knob, wire unchanged, golden vectors unchanged. Results and the G2 decision: `backend/docs/measurements/2026-12-09-bandwidth-i2.md`, `backend/docs/READINESS-GATES.md` G2.
- Snapshot delivery evidence for #473 (arrival gaps of up to 1.2 s on every client at once, RTT creeping 10 to 27 ms in a one-hour soak). **No wire change, no `wire.proto` edit and no new `GAMESERVER_*` knob**; the root cause remains unknown and this change only adds what the next soak needs. Procedure and reading guide: `docs/SNAPSHOT-DELIVERY-TRACE.md`.
  - **KCP session counters:** retransmissions split into fast and timeout, plus `snd_queue`, `snd_buf`, unacked count, smoothed RTT and cumulative queued, first-sent and acknowledged byte offsets.
  - **Per-snapshot delivery tracking:** each KCP session follows its last 128 handed-over snapshot frames and stamps when the last byte first left in a datagram and when the client's cumulative ACK covered it; zero allocation on the path.
  - **Two CSV files next to the existing `GAMESERVER_SNAPSHOT_TRACE` file** (written only when that variable is set, dev/test only): `<path>.delivery.csv` (per tracked frame: `handed_us`, `first_sent_us`, `acked_us`, keyed by `world_tick`) and `<path>.kcp.csv` (per live connection per second).
  - **1 Hz sampler** (`KcpCounterSampler`, own thread, always on). `/status` gains `kcp_snd_queue_max`, `kcp_unacked_max`, `kcp_srtt_max_ms`, `kcp_sample_age_ms`, `kcp_connections` (per-connection values, `/status` only), `snapshot_delivery_rows_written` / `_dropped` and `kcp_sample_rows_written` / `_dropped`.
  - **Prometheus aggregates** (labels `map_id` and `game` only): `gameserver_kcp_retransmits_total{kind=fast|timeout}`, `gameserver_kcp_snd_queue_max`, `gameserver_kcp_snd_buf_max`, `gameserver_kcp_unacked_max`, `gameserver_kcp_rto_max_ms`, `gameserver_kcp_srtt_max_ms`, `gameserver_kcp_srtt_avg_ms` and `gameserver_kcp_rmt_wnd_min`. Reference: `docs/METRICS.md`.
  - **Docs:** new `docs/SNAPSHOT-DELIVERY-TRACE.md` (switching it on, copying the files out, correlating with client logs by `user_id` and `world_tick`, a table of patterns and what each cannot prove), linked from `docs/README.md` and `docs/RUNBOOK.md`.
- `tools/sgl-template/` (sgl-template-export): `export.sh <out-dir> [--ref]` exports the SGL as a drop-in for a customer's own Unity client project, read from git objects of a ref: the embedded package `Packages/com.rpgmmo.shared-gamelogic/` (verbatim, same tree id as the engine's `Shared.GameLogic`), the default content folder `GameContent/`, and `SglTools/` (customer golden-vector tests with platform-owned projects and a configurable `SglPath`, `sgl-id.sh [<sgl-path>] [<commit>]`, `engine-contract.txt` with the engine contract version, now 0.2, customer README) plus `.github/workflows/sgl-ci.yml`. A relative out-dir resolves against the caller's directory. No template repository; IndieRPGMMOAdventure is the public reference client. `tests/export_test.sh` checks the exact layout, tree id equality, `sgl-id.sh` with default and explicit paths, refusal cases and the customer tests. No change to `Shared.GameLogic` or `GameServer`.
- SGL engine contract, phase 1 (sgl-contract-baseline). `docs/SGL-ENGINE-CONTRACT.md` lists every `Shared.GameLogic` type and member that `GameServer` references (526), grouped by namespace with the referencing file count, and classifies each as (a) engine contract, (b) rule implementation or (c) unclear. The inventory is generated by `GameServer.Tests/Contract` (Roslyn over `GameServer/**/*.cs`), not by hand. `Shared.GameLogic.Contract/contract-baseline.txt` holds the 521 sorted class (a) signatures; it lives outside the Unity package folder `Shared.GameLogic/`, so it needs no `.meta` files and ships to no client. `ContractCompatTests` runs in the ordinary `dotnet test` (so in `ci-dotnet.yml`), fails naming the member when a baseline member is removed or its signature changes, and passes when members are only added; `ContractCompatSelfTests` proves it can fail. Update the baseline with `SGL_CONTRACT_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract"`; it is needed only for an intentional contract change or to refresh the informational doc tables. `ContractInventoryTests` checks signatures and classification only (committed baseline sorted and unique, every baseline line still class (a), every engine reference classified); it never compares engine file counts or the generated doc section, so ordinary GameServer edits and SGL additions pass, and class (a) members not yet in the baseline are listed in the test output. No SGL runtime behaviour, namespace, LangVersion, target framework, golden vector, package version or `sgl-v` tag changes.
- Stub proof (`Shared.GameLogic.Contract/stub-proof.txt`, `SGL_STUB_PROOF=1 dotnet test --filter "FullyQualifiedName~StubProofTests"`): phase 1 showed that the engine did not compile against an SGL that keeps only class (a) members (50 errors from 31 class (b)/(c) members). With the engine hooks (see above) the committed report says `FEASIBLE`: 0 engine errors.
- Test-only package `Microsoft.CodeAnalysis.CSharp` `[4.14.0]` in `GameServer.Tests`. Limitation: the SDK reference pack's source generators must load in Roslyn 4.14, otherwise the inventory test fails and lists the errors.

### Security

- Join-token JWT validation now matches Go `shared/jwt` and the shared C1–C7 golden vectors in `backend/shared/testdata/jwt/vectors.json`: refuses missing or non-`JWT` `typ`, any `crit`, duplicate JSON members, invalid UTF-8, non-canonical/padded base64url, wrong signature lengths, missing/non-positive `exp`, invalid or future `iat`/`nbf`, null string claims, and invalid/reserved `gid` values. HS256 remains the only accepted algorithm. All dates require signed 64-bit JSON integers with 5-second clock tolerance; invalid claims are refused before classifying an otherwise valid token as expired, preserving keyring expiry short-circuiting. Explicit `gid: ""` and `gid: "cuvara"` stay accepted for existing tokens in `JwtCharacterClaimTests.Verify_ReadsGidAlongsideCid_AndToleratesAbsence` and `JoinGameIdTests.MatchingGame_Joins`, respectively. Parsing uses `Utf8JsonReader` without reflection for NativeAOT; `JwtGoldenVectorTests` reads every shared verdict and accepted claim at the fixture's fixed time. Contract: `docs/API.md`, "Join-token JWT validation".

### Changed

- `GameServerHost.SetEconomyLevel` (now `internal`) calls `EcsWorld.TrySetPlayerStat(userId, "level", level)` instead of duplicating its body through `EcsWorld.WithEntity` (gs-followups). The level stat is set under the world write lock as before; an entity that is not a player, an unknown user or an unknown stat id is ignored. Test: `EconomyLevelStatTests.EconomyLevelUpdatesPlayerStatAndIgnoresMissingPlayer`.
- ADR-34 economy core (gs-economy, see Added). No new gameplay value: the seed still grants 10 gold per kill, no experience and no level curve. `wire.proto` and the protocol version are unchanged; the new opcodes live in the command channel.
  - **Every balance and bag change goes through `EconomyCore`.** `GrantItemAsync` and `ConsumeItemAsync` are removed from `ICharacterStore` (kept `internal` on both stores for persistence tests). Pick-up is a changeset `{item +quantity}` whose operation id is the existing grant id; a confirmed refusal restores the world item and is answered with the refusal reason, an outcome still unknown after 3 attempts is answered `unavailable` and logged `Reconcile against character_changesets`. Use item is a changeset `{item -1}` with id `gs.use.<32 hex>`, **new per request** (the old `use:{jti}:{seq}` grant id is gone, so a resent request spends another unit) and answers `unknown_resource` for an item missing from the live catalog. Command errors can now carry the economy core's refusal reasons (`docs/API.md`, "Economy refusals").
  - **Item and loot rules follow the live catalog.** `CommandRouter` captures `LiveCatalog.Current` once per request (pick-up, equip slot rules, use, shops); `GameplayState.Configure` takes `catalog:` and `CombatResolver.RollLoot` captures it once per death. Fixed `ContentDatabase`/`LootTables` callers still work. This removes the known limit "ServerOptions.Content and .Loot keep the boot snapshot" listed below. The `CommandRouter` `content` argument is kept for compatibility and no longer read.
  - **`reward_kills` v2.** `KillRewardBatcher.RecordKill(userId, mobType)` counts per killer and mob type; a batch sends `kills_by_type` and `catalog_version` (captured when the batch is cut) instead of `kills`, with batch id `gs.kill.<32 hex>`; splitting keeps at most 1000 kills per batch across types. A single-kill `TooLarge` is backed off instead of split, and HTTP 408/429/5xx is never read as `TooLarge`. `RecordKill(userId)` remains and means mob type `*`. The response's `granted`, `balance`, `catalog_version` and `capped` are parsed; the new `Granted` event reports them.
  - **The kill hook records on the tick thread.** `OnEntityDeath` records a player-kills-mob into both reward paths before the bounded event-publication queue (previously from its drain loop). The mob type is the victim's `EntityState.Type` (always `mob` today).
  - **The save sweep no longer writes experience.** `SaveCharacterAsync` writes `xp` and the `experience` row only when it inserts a new character; updates leave both alone, so a stale in-memory `Xp` cannot overwrite a granted balance. Only changesets (and `SaveCurrenciesAsync`) write experience.
  - **Catalog boot policy:** only HTTP 400, 401 or 403 from `catalog_get` refuses boot. Every other HTTP status, **including 404** (a Nakama without the RPC, as during a rolling deploy), boots on the seed with a Warning naming `HTTP <status>`, and the poller keeps trying. `docs/RUNBOOK.md`, "At boot".
  - A joining character with no `character_state` row is saved during the join, before deliveries are pulled; a failed first save or a failed currency read for level restoration aborts the join.
  - `GameServerHost` always builds a `NakamaClient`; without `NAKAMA_URL` account changesets are refused `store_unavailable` before any outbox row or mutation, and the kill batcher and delivery puller are not created.
  - The `MetricsEndpoint` content-loop remark now describes the live catalog instead of "content changes only on restart".
- ADR-34 catalog (see Added):
  - **`/content` gains two keys**, `economy` (the catalog in Nakama's snake_case schema, without `loot_tables`) and `catalog_version` (`0` = seed). The existing `items`, `abilities`, `stats` and `statuses` keys keep their bytes for the seed; for a published catalog `items` is written from the catalog in the legacy shape. The served hash therefore differs from a pre-ADR-34 server's for the same content, and it changes whenever a new catalog version goes live, without a restart. `/content` reads `LiveCatalog.Current` per request.
  - `ServerOptions.SimulationPhaseFactory` is now always set, with `CatalogSwapPhase` first; before, it was null unless load-test entities, the enemy spawner, bots or debug entities were enabled.
  - The boot content log line names the catalog version and source. Program.cs uses a separate `NakamaClient` (own handler, same TLS pin) for catalog reads.
  - Character XP: `LoadCharacterAsync` takes `Xp` from the `experience` currency row when present, else from `character_state.xp`; `SaveCharacterAsync` dual-writes both in one transaction and refuses a negative `Xp`. `PostgresCharacterStore` now needs migration 003.
  - `LootTable.Entries` and `LootTables.Tables` return read-only wrappers instead of the backing arrays.
  - Known limit: `ServerOptions.Content` and `.Loot` (item commands, loot rolls) keep the boot snapshot after a swap; moving them to `LiveCatalog.Current` is gs-economy's. An item's `use_effect` is validated but not applied.
- **Behaviour change: the default stdout log format is now one JSON object per line** (structured logging for log shipping). Each line carries `ts` (UTC, RFC 3339, milliseconds, `Z`), `level` (`TRACE`, `DEBUG`, `INFO`, `WARN`, `ERROR`, `CRITICAL`), `category`, `msg`, `exception` (only when there is one) and, on every line, `game`, `map_id` and `server_id`. Multi-line messages and exceptions are JSON-escaped and stay on one line. Set `GAMESERVER_LOG_FORMAT=text` (or `--log-format text`) to restore the previous console output exactly. With the default `GAMESERVER_LOG_LEVEL` the set of events logged is unchanged. Structured message arguments are not emitted as separate fields and logger scopes are not emitted. Implemented in `GameServer/Observability/Logging/` with `Utf8JsonWriter` only (no reflection, NativeAOT-safe); `Program.cs` and the `GameServerHost` fallback build their logger factory through the same `ServerLogging.CreateFactory`. Wire, protocol and gameplay unchanged. Documented in `docs/RUNBOOK.md` ("Logs") and `docs/README.md` (knob table).
- `IsValidGameId` and Go `ValidGameID` now reserve `other` because the gateway metrics label buckets unknown games as `other`.
- Game label on every `rpg.gameserver` metric, ADR-33 leg 2 (D3). Every measurement now carries `game` next to `map_id`; its value is the server's game (`GAMESERVER_GAME_ID` / `--game-id`, `ServerOptions.GameId`, passed to `GameMetrics` from `Program.cs`; `cuvara` when unset or empty). One process serves one game, so no metric is added, renamed or removed and the series count per process is unchanged. Wire and protocol version unchanged.
  - `GameMetrics` builds one base tag set `{map_id, game}` in its constructor and derives every other tag set from it (`With`), including the GC generation pair, the transport pair, the KCP reasons and the lazily built command-reject lists; `GameMetrics.GameId` exposes the effective game.
  - **Five series that had no `map_id` gain `game` and `map_id`**: `gameserver_player_saves_total` (`status`), `gameserver_events_published_total` (`type`), `gameserver_events_dropped_total`, `gameserver_events_publish_failures_total` and the `gameserver_entities` gauge. Dashboards, alerts and recording rules that match those series by an exact label set, aggregate them `by (map_id)` or join them should be checked.
  - `gameserver_transport_encrypted` / `gameserver_transport_authenticated` carry `map_id` and `game` before `SetTransportPosture` runs (no labels at all before); after it they carry `transport` and `cipher` as before.
  - Tests: `GameMetricsGameLabelTests` audits the whole meter through a `MeterListener` (every instrument, every numeric type, no allow-list) and fails on any measurement without exactly one `game` and one `map_id`, or any instrument that records nothing, for an unset, empty and non-default game; `Audit_ReportsAnInstrumentThatOmitsGame` is its negative control. `GameMetricsTests` checks the `gameserver_entities` labels.
  - Documented in `docs/METRICS.md` ("Labels on every series", the label column of every row, PromQL by `game`) and the `--game-id` row of `docs/README.md`.

### Added

- **Vendor points on `/content`** (gs-followups). The served document gains a last key, `vendor_points`: the loaded map's vendor points, each `{ map_id, id, vendor_id, position: { x, y, z }, interaction_radius }`, or `[]` for a map without vendors. `interaction_radius` is `CommandLimits.PickupRange` (3.0 world units, 3D), the radius the shop commands check. A client can now place vendors from `/content` instead of the `-cuvara-vendor-point` flag. The key is part of the served bytes, so it is covered by the content hash: moving, adding or removing a point (a different map file at the next boot) changes the hash. `Program.cs` adds the points with `CatalogSnapshotFactory.WithVendorPoints` to the seed and the boot snapshot once the map is loaded, and every published catalog composed later copies them from the seed, so they survive a live catalog swap. The boot `Content loaded` log line now follows the map load and reports the hash that includes them. Additive: existing keys and their bytes are unchanged, `wire.proto` and the protocol version are unchanged. Tests: `VendorPointContentTests` (`LoadedMapPointsAppearInSeedAndPublishedContent`, `MovingOrAddingAPointChangesTheContentHash`). Contract: `docs/API.md`, "`/content` — the content document"; operations: `docs/RUNBOOK.md`, "Finding vendors"; design: `docs/DESIGN.md`, "Vendor points".
- Economy core, ADR-34 decisions 5-7 (gs-economy). Design: `docs/DESIGN.md`, "Economy core"; wire: `docs/API.md`, "Command channel" and "Pushes"; operations: `docs/RUNBOOK.md`, "Economy outbox and reconciler".
  - `GameServer.Economy.EconomyCore.ApplyAsync(Changeset, CatalogSnapshot, ApplyOptions)`: validates entries against one captured snapshot (operation id format, 1..64 entries, no duplicates, zero deltas or unknown resources), splits them by holder (account currencies to Nakama `economy_apply`, character currencies and items to the game-state database) and returns `Applied`, `Replayed`, `Pending` or a refusal with the after-balances and changed item rows. Character-only changesets are one store transaction with a receipt; account-only, durable and two-store changesets get an `economy_ops` row before anything is sent. Two-store changesets pre-check the character side, then apply the debit side first, then the other side; a refusal of the second side is compensated with `<op>:comp` (base truncated to 123 characters) and inverted entries, recorded as `last_error = compensating:<reason>` before the refund is sent. Account-only sends are tried 3 times (100/200 ms backoff). Events `Applied` and `LevelChanged`.
  - `EconomyReconciler`: a pass at boot and every 30 s claims up to 100 `pending`/`debited` rows idle for 10 s (60 s lease) and re-drives them with the same ids; Error log from 10 attempts, never abandons a row.
  - `ICharacterStore.ApplyCharacterChangesetAsync` (memory and Postgres): one transaction per operation id with a receipt in `character_changesets`; replay returns the stored result, a reused id with other entries is `operation_id_reused`; the whole changeset is refused on `insufficient_balance`, `cap_exceeded` or `inventory_full`; experience is also written to `character_state.xp`. `IEconomyOutbox` (`MemoryEconomyOutbox`, `PostgresEconomyOutbox`, `PostgresEconomyOutbox.Over(store)`): insert, get, claim one, claim due (`FOR UPDATE SKIP LOCKED`), update state, count pending.
  - Migration `004_economy_ops` (canonical embedded copy plus the byte-identical ops copy in `backend/deploy/db/migrations/gamestate/`): `character_changesets` (receipts) and `economy_ops` (outbox, states `pending`/`debited`/`done`/`failed`, first side, attempts, last error, compensated flag, lease) with their indexes. Expand only, no foreign keys. `backend/deploy/docs/DATABASE.md`, migration 4.
  - `KillCharacterRewards`: every 3 s applies the character-held entries (character currencies and items) of each mob type's reward table times the kill count as one changeset per user (`gs.kill.<32 hex>`, reason `enemy_kills`), clamping currencies to their cap and dropping item credits that do not fit; unknown outcomes retry the frozen batch; refusals re-cut with a new id and back off per user from 3 s up to 60 s, dropping the batch with an Error after 6 refusals (counted by the refusal metric). Memory-only, like the account batcher. With the seed it applies nothing.
  - Level from experience: `EconomyCore` derives the level with `EconomyLevels.LevelFor` from the stored balance after a changeset touching the curve's resource and raises `LevelChanged`; the host sets the replicated `level` stat. On join the level is derived from the stored balance when a curve is published, else the saved level is kept.
  - Command channel opcodes `ShopList` (6), `Buy` (7) and `Sell` (8) in `CommandRouter` (`CommandRouter.Economy.cs`): a vendor point within `CommandLimits.PickupRange` (else `out_of_range`), a vendor and offer in the live catalog (else `not_found` / `not_for_sale`), the offer's level requirement against the `level` stat (`level_too_low`); prices come only from the catalog (ids `gs.buy.<32 hex>` / `gs.sell.<32 hex>`, reasons `vendor_buy` / `vendor_sell`; a sell is one unit). `CommandRouter` takes `economy`, `catalog`, `vendorPoints`, `positionLookup` and `pushResourcesChanged`.
  - Pushes: `ResourcesChanged` (101) to the user's protocol-3 connection after every applied changeset (`EconomyCore.Applied`) and after a granted `reward_kills` batch (gold balance only, reason `kill_reward`, no operation id; skipped when Nakama omitted the balance); `CatalogVersionChanged` (102) to every protocol-3 connection on `LiveCatalog.Changed`. Both on the control lane.
  - Vendor points: map files accept `"vendors": [{ "id", "vendorId", "x", "y", "z" }]`, parsed into `MapLoadResult.Vendors` and validated with `ContentValidation.ValidateVendorPoints` (a bad entry fails the map load); `ServerOptions.VendorPoints`. `EcsWorld.TrySetPlayerStat` and `EcsWorld.TryGetPlayerPosition`.
  - `DeliveryPuller` (with `NAKAMA_URL`): every 30 s and on join, pages `delivery_list_pending` (50 per page) for each connected character, applies each delivery as a durable character changeset with the delivery id as operation id, then `delivery_ack`; refused deliveries stay pending, failed acks are retried by replay, deliveries with account entries or another character are skipped and logged.
  - `NakamaClient.EconomyApplyAsync`, `DeliveryListPendingAsync` and `DeliveryAckAsync` (`GameServer/Nakama/EconomyClient.cs`, source-generated JSON): a refusal is code 9, or 3/11 with a reason prefix; a network error, timeout, 408, 429, 5xx or code 13 is `Unknown`, retried with the same id.
  - `ServerOptions.LiveCatalog`, `EconomyOutbox`, `BagCapacity` (default `int.MaxValue`, the existing unlimited bag) and `VendorPoints`; `Program.cs` uses the Postgres outbox when `GAME_DB_URL` is set, memory otherwise. Shutdown stops the delivery puller, the reward workers (final flush) and the reconciler before the final save.
  - Metrics: `economy_outbox_pending`, `economy_reconciler_retries_total`, `economy_compensations_total`, `economy_refusals_total{reason}`, `economy_changesets_total{side,result}`, `economy_deliveries_applied_total` (`docs/METRICS.md`).
  - Tests: `Economy/EconomySagaTests`, `EconomyRewardsTests`, `DeliveryPullerTests`, `EconomyOutboxLookupTests`, `EconomyMetricsTests`, `ServerWiringTests`; `Commands/ShopCommandTests`; `Nakama/EconomyClientTests` and extended `KillRewardBatcherTests` and `CatalogTests` (404 fallback); `Persistence/EconomyPersistenceTests` and `MigratorTests` (004); `Gameplay/EconomyContentTests`, `LiveContentTests`, `VendorPointMapTests` and new cases in `GameplayCodecParityTests`. Postgres-backed tests skip without Docker.
  - Known limits: the mob type is the entity type (always `mob`); kill-reward batches are memory-only; the `reward_kills` gold push has no operation id; `inventory_full` needs a configured bag capacity; `use_effect` is still not applied.
  - `Shared.GameLogic` 0.8.0 carries the new opcodes, messages, errors, `VendorPoint` and the level helper (`Shared.GameLogic/CHANGELOG.md`).

- Live economy catalog, ADR-34 decisions 1-4 (game server leg). No new gameplay value; wire and protocol version unchanged.
  - `Shared.GameLogic` catalog types and `ContentValidation.ValidateCatalog` (see `Shared.GameLogic/CHANGELOG.md`).
  - Repository seed `backend/content/economy.json`: `gold` (account-held, soft) and `experience` (character-held, progression), a `default` reward table for every mob type with exactly `gold +10` and no experience entry, no level curve, empty vendors, offers and bundles. Seed items and loot tables are composed from `items.json` and `loot.json`.
  - `GameServer.Content.CatalogJson` (source-generated, NativeAOT-safe parser for Nakama's catalog schema), `CatalogSnapshot` (immutable: `Version`, `CatalogHash`, `Source`, `Catalog`, `Content`, `Loot`, `ContentBytes`, `ContentHash`) and `CatalogSnapshotFactory` (`LoadSeed`, `FromPublished`, `Create`), which validates everything and throws one `ContentLoadException` listing every error.
  - `LiveCatalog` (`Current`, `Stage`, `ApplyStaged`, event `Changed(previous, current)` raised on the tick thread) and `CatalogSwapPhase`, the first simulation phase, which applies a staged version on the tick thread after tick N's critical group (input, movement and combat), before that tick's scheduled phases and snapshot broadcast. The critical group sees the old version; subsequent work sees the new one. The swap never runs concurrently with a phase, and consumers capture `LiveCatalog.Current` once per operation. Nothing subscribes to `Changed` yet; it is the hook for the client catalog push.
  - `NakamaClient.CatalogGetAsync` (`catalog_get` as a server caller with this server's `game_id` and an optional `if_hash`; `CatalogGetResponse`).
  - `GameServer.Nakama.CatalogLoader.LoadBootAsync`: Nakama unset or nothing published -> seed; a valid published catalog -> that version; an invalid published catalog or reply -> boot refused (exit 1); Nakama unreachable (connection error, non-success status, HTTP timeout) -> seed with a Warning.
  - `GameServer.Nakama.CatalogPoller`: background poll every `GAMESERVER_CATALOG_POLL_SECONDS` (default `30`, `0` disables; negative, non-integer or beyond the timer range exits 1), validates off the tick thread and stages; an invalid version is logged at Error, the old one stays live, and the rejected hash is not re-validated until it changes. Failures log only the exception type, never the URL with `http_key`. No metric yet.
  - `ICharacterStore.ListCurrenciesAsync` and `SaveCurrenciesAsync` (Postgres and memory): one transaction per batch, upsert of the named balances, empty ids and negative amounts refused before writing, unknown character `CharacterNotFound`; an `experience` balance also writes `character_state.xp`.
  - Migration `003_character_currencies` (canonical embedded copy plus the ops copy in `backend/deploy/db/migrations/gamestate/`): `character_currencies` with `amount >= 0`, FK to `character_state` `ON DELETE CASCADE`, and an idempotent backfill of positive `character_state.xp` into `experience` rows. Expand only: `xp` is kept.
  - Tests: `CatalogSnapshotTests`, `EconomyCatalogTypesTests`, `Nakama/CatalogTests` (including two games on one stack reading separate catalogs), new `CharacterStoreTests` currency cases, `MigratorTests.Migration003_BackfillsPositiveXpOnly_AndIsIdempotent` and `CurrencyStore_DatabaseFailureRollsBackStateAndEntireBalanceBatch` (Docker-backed, skip without Docker).
  - Documented in `docs/DESIGN.md` ("Live economy catalog and character currencies"), `docs/API.md` ("`/content`"), `docs/RUNBOOK.md` ("Economy catalog"), `docs/README.md` (knob table), `backend/content/README.md` and `backend/deploy/docs/DATABASE.md`.
- `GAMESERVER_LOG_LEVEL` / `--log-level` (`ServerEnv.LogLevel`): minimum level written to stdout, one of `Trace`, `Debug`, `Information`, `Warning`, `Error`, `Critical` (ASCII case-insensitive; numbers and `None` are refused). Unset or empty is `Information`. Any other value exits 2, with a Critical line naming the variable, the value and the accepted values.
- `GAMESERVER_LOG_FORMAT` / `--log-format` (`ServerEnv.LogFormat`): `json` (default) or `text`. Any other value exits 2.
- `FleetEnvPassthroughTests` and `ComposeEnvPassthroughTests` no longer exclude `GAMESERVER_LOG_LEVEL` and `GAMESERVER_LOG_FORMAT` as "not forwarded yet": every deployment path now forwards them (compose `gameserver-dotnet` and `gameserver-dotnet-map02`, and the map, dungeon and Agones dev fleets), so both gates now require them.
- Game IDs `gs`, `map` and `dungeon` are reserved to avoid default-game server ID collisions.
- Game identity, ADR-33 leg 1 (Terms); no behaviour, wire or protocol change. `GameServer.Games.GameId`: `DefaultGameId = "cuvara"` (the C# twin of Go `constants.DefaultGameID`), `GameOrDefault` (null or empty -> default), `IsDefaultGame`, `IsValidGameId` (`^[a-z][a-z0-9]{1,23}$`), `IsValidMapId` (`^[A-Za-z0-9_-]{1,64}$`) and `IsValidServerId(game, id)` (default game: any non-empty id; another game: a valid game id and a `<game>-` prefix with a non-empty suffix). `GameIdTests` covers the edge cases, and `SharedFixture_MatchesConstantsAndValidators` reads `backend/shared/testdata/multigame/identity.json`, the same fixture as the Go parity test, so the two sides cannot drift.
- `JwtValidator.JwtClaims.GameId`: the optional `gid` claim, a trailing record member defaulting to empty (like `CharacterId`), so positional construction is source-compatible. Empty when absent means the default game; nothing mints a non-empty `gid` yet and nothing acts on it. Tests in `JwtCharacterClaimTests`: `gid` present, absent and empty, through keyring rotation, and the positional default.
- Game-aware Redis registry, ADR-33 leg 1 part 2, in the same commit as the Go side (`shared/storage/redisstore/registry.go`); default-game behaviour, wire and protocol version unchanged.
  - `ServerInfo.GameId`: a trailing record member defaulting to `GameId.DefaultGameId`, so existing positional constructors compile unchanged. `RedisServerRegistry` always writes the eighth hash field `game_id` (explicit `cuvara` for the default game) and reads an absent or empty one as the default game.
  - `RedisServerRegistry.MapIndexKey(game, map)`: `servers:map:{map_id}` for the default game, `servers:map:{game}:{map_id}` otherwise. `RegisterAsync` adds the id to that key (still skipped under `RegistrationScope.HashOnly`); `DeregisterAsync` removes it from the key named by the stored `game_id` and map.
  - `RegisterAsync` is now one check-and-set Lua script (`RegisterLua`, identical to the Go script and to `backend/shared/testdata/multigame/register.lua`) instead of an `HSET`/`EXPIRE`/`SADD` batch: if the live `servers:id:{id}` names another game it changes no key and the call throws the new `RegistryGameMismatchException` (`ServerId`, `GameId`). Same-game re-registration, and default-game registration over an entry without `game_id`, are accepted. The TTL is now set with `PEXPIRE`.
  - `FindByGameAndMapAsync(game, map, ct)` (null or empty = default): live servers in that game's index, skipping expired ids and entries owned by another game. Concrete method, not on `IServerRegistry`.
  - `RegistryContractTests` pins the eight fields in Go order, the map-index keys and the script against the shared fixtures (`registry.json`, `register.lua`); `RedisServerRegistryTests` covers ownership refusal before any key changes, HashOnly, lookups and deregistration against real Redis.
- `SessionSupersededPayload.GameId` (`game_id`, optional, trailing member defaulting to null) and `Game` (absent or empty = `cuvara`). The parser accepts payloads with and without it (`KickEventParseTests.Parses_OptionalGameId`); nothing acts on it yet (ADR-33 leg 3). Documented in `docs/API.md` (session_superseded).
- Game identity on the game server, ADR-33 leg 2 core. Default-game behaviour, metrics, wire and protocol version are unchanged for a token without `gid`.
  - `--game-id` / `GAMESERVER_GAME_ID` (`ServerEnv.GameId`): the game this server serves, per fleet or service. Unset or empty is `cuvara`; a value failing `GameId.IsValidGameId` exits 2. Logged at startup as `GameId:`. The five deploy copies pass it through (see `backend/deploy/CHANGELOG.md`).
  - Startup prefix check (`GameServer.Games.ServerGame.TryResolve`, D2 S1): a non-default game exits 2 unless the resolved server id (`--server-id`, `GAMESERVER_ID`, `POD_NAME`, then the generated `gs-<hex>`) starts with `<game>-` and has a non-empty suffix. Runs before migrations, registration and any connection. The default game starts with today's ids (`map_01`, `gs-dotnet-map_01`, `gs-<hex>`). Tests: `ServerGameTests`.
  - Join `gid` check: after the `sid` check and before the `jti` is consumed or a capacity slot reserved, the token's `gid` (absent or empty = `cuvara`) must equal the server's game, or the join is refused with `"Token is for a different game"` (`GameServerHost.ReasonDifferentGame`) and logged at Warning with both games. Tests: `JoinGameIdTests` (matching and defaulted games join; a different game is refused without burning the `jti` or a slot; a wrong `sid` is still refused first).
  - Game-aware registration: `RegistrationOptions.GameId` and `ServerOptions.GameId`, wired from `Program.cs`, so every registry entry the server writes carries its `game_id` and indexes under that game's map key, through the leg-1 check-and-set. A `RegistryGameMismatchException` is logged at Error and fails registration (counted by `RegistrationService.RefusalCount`); the server never overwrites another game's entry and retries on its heartbeat until that entry expires.
  - Game-checked heartbeat, player count and deregistration: new `IServerRegistry` overloads taking a game (`HeartbeatAsync`, `UpdatePlayerCountAsync`, `DeregisterAsync`; default interface methods fall back to the old ones), implemented in `RedisServerRegistry` as single Lua scripts that act only on an entry of the same game (an entry without `game_id` counts as `cuvara`). A foreign entry's TTL is not extended, its count not written, and its hash and map index are not removed. `RegistrationService` uses only these overloads. Tests: `RegistrationServiceTests`, `RedisServerRegistryTests` (Redis-backed).
  - `RedisServerRegistry.FindByGameAndMapAsync` issues all hash reads before awaiting them, so they pipeline, and keeps the index read order (`FindByGameAndMap_PreservesIndexReadOrder`).
  - Registry log lines (register, heartbeat start/stop/failure, re-register, player count, deregister) name the game.
  - Documented in `docs/README.md` (knob table, join-token secret), `docs/API.md` (registry entry, join refusal reasons) and `docs/DESIGN.md` (join-token secret split).
- Game identity on events, Nakama calls and content, ADR-33 leg 2 (D2 event streams, D4, D6). Default-game behaviour, wire and protocol version are unchanged; a default-game server with no `game.json` still boots.
  - `entity_killed` on `events:game` carries `game_id`: `DeathPayload.GameId` (trailing optional member, so positional construction is source-compatible), filled by `EventPublisher` from the server's game (new optional `gameId` constructor argument, wired from `ServerOptions.GameId`; null or empty = `cuvara`) whenever the payload's own is empty. Always written, `cuvara` included. Tests: `EventGameTests.DeathEvent_ContainsGameId` reads the serialized JSON.
  - The `events:kick` consumer is game-aware: `RedisKickConsumer` takes the server's game (optional `gameId` on `ConnectAsync` and the constructor, wired from `Program.cs`) and, after the `server_id` filter, compares it with the event's `game_id` (absent or empty = `cuvara`). A mismatch is logged at Warning with user, server, jti and both games and counted in the new `GameMismatches` property; the entry is still dispatched, so the jti guard alone decides the kick. Another server's entry is skipped before the compare and is not a mismatch. `HandleEntryAsync` is now `internal` as a test seam. Tests: `EventGameTests.KickEntry_ReportsMismatchButStillDispatches` (with and without `game_id`, matching and mismatching), `KickEntry_ForeignServerOfAnotherGame_IsNotAMismatch`.
  - `reward_kills`, `reward_kill` and `submit_kill` carry `game_id`: `NakamaClient` takes the server's game (optional `gameId` on both constructors, wired from `ServerOptions.GameId` in `GameServerHost`) and exposes it as `NakamaClient.GameId`; `RewardKillsRequest`, `RewardKillRequest` and `SubmitKillRequest` gain `game_id`, always written. `KillRewardBatcher` sends it through the client unchanged. A Nakama built before ADR-33 ignores the field. Tests: `NakamaGameIdTests` reads the serialized JSON of all three calls for an unset game and for another game.
  - Content manifest `backend/content/game.json` (`game_id` `cuvara`, `shared_gamelogic_version` `0.7.0`) and the boot check `GameServer.Content.GameManifest.Check`, run in `Program.cs` right after the content load: the server exits 1 when the manifest cannot be read or parsed, has a missing or invalid `game_id` or version, names another game than `GAMESERVER_GAME_ID` (absent = `cuvara`), or declares another `Shared.GameLogic` major than the compiled one. Owner decision 2026-11-13: an absent manifest boots the default game as `cuvara` with a Warning, so an old content tree still boots, and refuses any other game. The compiled version is the constant `GameManifest.CompiledSharedGameLogicVersion` (`package.json` is not compiled in), held equal to `Shared.GameLogic/package.json` by the guard test `GameManifestTests.CompiledVersionMatchesPackage`. Tests: `GameManifestTests`.
  - Documented in `docs/API.md` (`events:kick` game compare, new `events:game` section), `docs/README.md` (`--game-id` row) and `docs/DESIGN.md` (kill RPC game id, "Content manifest").

### Removed

- The game server no longer reads `JWT_SECRET` (ADR-33 D7): the `--jwt-secret` flag and `JWT_SECRET` read in `Program.cs` are gone, with the two start-up warnings that used it ("`JWT_SECRET` not set" and "`JOIN_TOKEN_SECRET` and `JWT_SECRET` are the same value"). The "same value" check moves to deploy time (ADR-33 leg 5); `JOIN_TOKEN_SECRET` stays required with no fallback.
- `ServerOptions.JwtSecret`, which nothing read. Every test harness that set it was updated.

### Fixed

- **Character kill-reward refusals back off per user** (gs-followups). `KillCharacterRewards` counted consecutive refusals on each batch, so a younger batch cut for the same user started at zero and reset the backoff. The count now lives per user: every refusal of any of the user's batches raises it, the delay is 3 s doubling up to 60 s, and the user's batch is dropped with an Error at 6 consecutive refusals (the counter and the delay are then cleared). An applied batch, or a user with no batch left to retry, clears both. Tests: `KillRewardBackoffTests` (`YoungerBatchInheritsRefusalBackoffWhenOlderBatchIsPending`, `RefusalsAreBoundedAndBackoffIsCapped`, `SuccessfulApplyClearsPreviousRefusals`).
- **Leftover account outbox rows end without `NAKAMA_URL`** (gs-followups). A server started without `NAKAMA_URL` over an `economy_ops` table holding account rows from an earlier run left them `pending` forever. The account side now answers a disabled store as a confirmed refusal `store_unavailable`, so the saga settles each row: a `pending` row whose first side is the account ends `failed` (`store_unavailable`); a character-first row (a sell) whose character debit applied is refunded (`<op>:comp`) and ends `failed` with `compensated = true`; a `debited` account-first row (a buy whose gold Nakama already took) skips the account replay and completes its character leg to `done`. A refund owed to the account side stays `debited` for the reconciler until Nakama is configured again. The `store_unavailable` refusal of a **new** account changeset now comes after the existing-row lookup, so it no longer hides an existing row. Tests: `EconomyCoreOfflineTests` (`PendingAccountFirstRowIsRefusedOffline`, `CharacterFirstRowIsRefundedWhenAccountStoreIsDisabled`, `DebitedAccountFirstRowCompletesCharacterLegOffline`, `AccountCompensationRemainsPendingOffline`).
- **A replay of a `done` operation reports Done while Nakama is unreachable** (gs-followups). The receipt replay of a `done` row used to return `Pending` when either store did not answer. The durable `done` state now proves completion: an unknown or refused receipt replay counts as an empty side, the account side is not called at all without `NAKAMA_URL`, and the outcome is applied and `Replayed` (with the account after-balances only when Nakama answered). Tests: `EconomyCoreOfflineTests` (`DoneReplayRemainsDoneWhenAccountStoreIsUnreachable`, `DoneReplayReturnsAccountBalanceWhenAvailable`).
- Self-registration failed against any Redis that answers `CLUSTER NODES` without being a cluster, which is how miniredis behaves (CI `TestFullFlow_SelfRegistration`, PR #517). StackExchange.Redis auto-configuration took the `CLUSTER NODES` reply as a cluster, and it then refused the two-key ADR-33 `RegisterLua` script (`servers:id:{id}` plus the map index key, different slots) on the client side with "Multi-key operations must involve a single slot". So the server never appeared in the registry. `RedisServerRegistry.BuildOptions`, which the registry, `RedisEventStream` and `RedisKickConsumer` all use, now sets `CommandMap` to `StandaloneCommandMap` (`CLUSTER` disabled).
  - No change against a real standalone Redis, which refuses `CLUSTER NODES`, so the client already classified it as standalone. A real Redis Cluster is still detected as a cluster with `CLUSTER` disabled and still refuses the script, so a misconfigured deployment keeps failing loudly at registration. Checked with a probe against miniredis, `redis:7-alpine` and a single-node `--cluster-enabled yes` Redis. Key names, hash fields, the script and the S1 check-and-set are unchanged.
  - The registry key scheme is **not cluster-safe**, and that is now documented: the supported topology is standalone Redis or a Sentinel-managed primary (`RedisServerRegistry` remarks, `docs/API.md` registry entry, the `REDIS_ADDR` row in `docs/README.md`).
  - Test: `RegistryContractTests.BuildOptions_DisablesClusterAutoDetection` (three address and password shapes). The end-to-end regression guard is `TestFullFlow_SelfRegistration` in `backend/integration_test`.
- `docs/DESIGN.md`, NativeAOT "Why it cannot fire", fact 1: it said "all three `JsonSerializer` call sites" (`EventPublisher`, two in `JwtValidator`) serialising strings only. There are 17 calls in 9 files (`AgonesSdk`, `ContentLoader`, `GameManifest`, `EventPublisher`, `KickEvents`, `MapLoader`, `NakamaClient`, `MetricsEndpoint`, `JwtValidator`), each passing a source-generated `JsonTypeInfo`, and some serialised types hold ordinary collections; none is a Pooled type, so the conclusion stands. The count excludes a doc-comment line in `Content/ContentJson.cs` that names `JsonSerializer.Deserialize` without calling it (docs only).
- `docs/API.md`, join refusal reasons: the counter note now says a `protocol_version_mismatch` refusal counts as `gameserver_handshakes_rejected_total{reason="protocol_version"}` (docs only).
- Local full-suite instability on a loaded host (#515, partial); test-only except one internal seam. Each fixed family is a wall-clock budget the test did not need, or a read deadline that also covered the work it was waiting for:
  - `DeltaSnapshotWireTests` (3 tests): the snapshot reader stopped at a count or at 5 s from its creation, which also covered the whole tick-producing phase, so a contended host made the client reconstruct a state several ticks old (expected 20, actual 17.9999962 is six ticks). It now collects in the background and waits for the snapshot stamped with the final server tick, with a 30 s budget that starts after the last tick.
  - `DungeonInstanceTests.InstanceMidRun_IsNeverKilledByTheDeadline` and `InstanceThatEmptied_FollowsDecisionSixAndNotTheDeadline`: a 200 ms join deadline ran from boot, so a join slower than that made the instance release itself under the player (null join reply). Product behaviour is correct; the tests drive the deadline with an injected clock (`ServerOptions.JoinDeadlineClock`, an internal `TimeProvider`, null in production, same monotonic timestamp as before). New control `InstanceThatIsNeverJoined_ReleasesItselfWhenTheClockPassesTheDeadline` uses a one-hour deadline, so only the injected clock can fire it; it fails when the seam is ignored. `InstanceThatEmptied...` also raised its reconnect hold from 5 s to 10 s (the hold runs on real time and is not injectable) and no longer sleeps half the hold; it still races that real hold under a stall of roughly 8 s or more, so it is listed as open rather than fixed.
  - `AgonesAllocationGateTests.NonAllocatedStates_KeepItShut` (and the unreadable-state twin): cancelled on a 300 ms timer then asserted at least two polls; now cancels after an observed number of reads.
  - `EntityLifecycleTests`: only the tests that vanish a client keep the 1 s KCP idle timeout (unchanged); the clean-disconnect and cohort tests use the production default, since they never rely on idle detection (a 1 s idle run of `CohortJoinAndLeave_ReturnsEntityCountToZero` read 6 of 25 entities and failed). Deadlines use `Stopwatch` instead of `DateTime.UtcNow`. `KcpGameplayTests` is unchanged (800 ms idle). The null-join-reply failure of the vanish tests (`AbortedJoin_DoesNotDisturbAnotherPlayersOnlineCount`) is unexplained and stays open: no idle-close log line or measured stall was captured.
  - `HandshakeHardeningTests.PartialLengthPrefix_IsClosedAtTheDeadline` / `PartialBody_...`: not reproduced and no mechanism found; failures now name the rejection counters and ambient load.

- Warn at startup when Redis registration will advertise a loopback `GAMESERVER_PUBLIC_ADDR` without Agones; local development remains supported and startup continues. Add regression coverage for IPv4 loopback, IPv6 loopback, localhost, hostless addresses, and routable hosts.

- `EntityIntervalUnderAdversityTests` no longer flakes on an idle host (#510). The movers now send input from one dedicated thread instead of three thread-pool `Task.Delay` loops, which could starve past the server's 250 ms held-input timeout and fake a delivery gap. Every reading also prints diagnostics (longest gaps, late wake-ups from a diagnostic-only `HostStallSentinel`, mover send gap, proxy pump lateness, server KCP retransmits, GC pause). A reading over budget always fails; there is no skip or re-measure path. The budget, `LinkSpreadAllowanceMs`, the p99 statistic, the link parameters and all production code are unchanged.

- Concurrent joins no longer land on the same spawn slot (S01 3r4s: three players at one point, nearest 0.0). The spiral cursor and the occupant check are now atomic in `GameplayState`, and a join's placement is reserved until its entity is added (or the join fails), so in-flight joins count as occupants. Respawn shares the same lock. Adds `SpawnJoinRaceTests`. The join copies the live positions and reserves its slot in one world read-lock section (`EcsWorld.ReserveJoinSpawn`), so a bot, join or respawn insertion can never land between the copy and the reservation; this replaces the epoch-and-retry loop (no unbounded retry). The reservation is released in a `finally` that starts immediately after it (`GameServerHost.PlaceJoiningPlayer`), so a throw while admitting the player cannot leak it.

- Join placement returns the array it rented to `ArrayPool` even when the live-player copy outgrows the 64-slot rental (previously the `Array.Resize` replacement was returned, losing the rental and seeding the pool with a non-pooled array). `PlaceJoiningPlayer` takes an optional pool for the test seam; placement is unchanged. Test: `JoinWithMorePlayersThanTheRental_ReturnsTheRentedArrayAndPlacesClear`.

### Changed

- Add an internal KCP clock seam (defaults to the existing Stopwatch; no behaviour change) and `KcpDeadLinkBudgetTests`, which characterize the dead-link close after ACK silence: 3.18 s, 10.45 s and 31.35 s at 30, 100 and 300 ms RTO.
- Warm the snapshot trace allocation guard for 100 rounds before measurement to cover Dynamic TieredPGO tier-up, preserving its zero-allocation assertion.

### Changed
- Share the effective-speed resolution used by entity snapshots and input movement, preserving the existing speed values and wire identity.
- Snapshot `speed` now reports effective movement speed after slows and haste, and is
  present as zero while root or stun prevents movement. Speed transitions, including to
  and from zero, remain delta-visible; unchanged speed stays absent on field-level deltas.
  Protocol version is unchanged for old-peer safety.

### Added
- Documented the `gameserver_tick_timer_fallbacks_total` metric for Windows tick-timer fallback.

### Fixed
- **Spawn placement keeps clear of live players.** The 16-slot spawn spiral (`GAMESERVER_SPAWN_SCATTER`, #469) advanced a global cursor and ignored where players actually stood, so a fresh join or respawn could land beside a player who had walked onto or past the slot (testlab S04 run `20261028T232609Z-S04-r2iw`: a respawn 0.462 units from a walking player, against the 0.5 `spawn_overlap` policy; 1 of 111 judged S04 spawns over 13 runs). `GameplayState.ScatterSpawn` now takes the live players' positions and picks the first slot, in cursor order, at least `GameplayState.SpawnClearance` (1.5 units) from all of them, falling back to the slot farthest from its nearest player when the crowd leaves none. With nobody in the way the result is the same slot sequence as before; scatter 0 is unchanged. The join and respawn paths gather positions under the world lock (no per-tick allocation; a respawn or join is rare). Covered by `SpawnMinDistanceTests` (the 0.462 case, a 5000-seed property) and `EnemyAttackTests.ARespawnKeepsClearOfAPlayerStandingOnTheNextSpiralSlot`.
- Zero-allocation test guards no longer flake under background GC (SC-003). The end of a background
  GC's mark phase voids every thread's allocation context without subtracting its unused tail from
  `alloc_bytes` (`gc_heap::background_mark_phase` -> `repair_allocation_contexts(FALSE)` ->
  `void_allocation`), so `GC.GetAllocatedBytesForCurrentThread()` of a thread that allocates nothing
  jumps by up to ~one allocation quantum. Guards now start their window with
  `ThreadAllocation.Begin()` (a blocking gen0 GC, which empties the thread's context the balanced
  way). The assertions stay exactly zero; an injected 24 B allocation still fails each guard under
  concurrent and non-concurrent GC. No product code changed and the test host GC mode is unchanged.
- **Windows tick timer failure no longer busy-spins.** When `SetWaitableTimer` (or
  `CreateWaitableTimerExW`) fails, `TickSleeper` falls back permanently to the Linux-equivalent
  `WaitOne` + yielding `SpinOnce` pacing, logs once, and increments
  `gameserver.tick.timer_fallbacks`. Previously a failed set left the no-sleep spin running for
  the whole residual. `TickSleeperFallbackTests` injects the failure through an internal seam.
- **Windows tick pacing.** On native Windows the dedicated tick thread slept on the 15.625 ms
  system timer quantum (and `SpinWait` fell back to `Thread.Sleep(1)`), so ticks were issued
  in bursts: stdev of 4-tick snapshot intervals 6.9 ms against 0.4 ms on Linux. The sleep now
  uses a private high-resolution waitable timer (`TickSleeper`, `LibraryImport`, NativeAOT-safe,
  no system-wide timer change, no per-tick allocation) and the spin no longer sleeps; stdev is
  now ~0.02 ms in the regression test. Adds `AllowUnsafeBlocks` (required by the
  `LibraryImport` generator). The high-resolution path is Windows-only: it sleeps to 0.25 ms
  before the deadline and spins the rest without `Thread.Sleep(1)`, so the spin is bounded
  (idle-world process CPU per 60 Hz tick: Windows ~1100 us with an unbounded no-sleep spin,
  ~110-215 us now). Linux, and Windows without the timer, keep the previous `WaitOne` +
  `SpinOnce()` pacing exactly (idle CPU per tick ~180-200 us, identical to before).
  `TickPacingCpuTests` guards the per-tick CPU cost.
- Restore a Debug-level record of unknown post-join message type ids; the `IsEnabled` guard keeps disabled Debug logging allocation-free.
- Wait for KCP acknowledgement before closing reason-bearing refusals and kicks, so the
  client receives refusal text and duplicate-login reasons before teardown.
- A replacement login that registers while a duplicate-login reason is still draining no
  longer closes the old connection mid-drain (`ConnectionManager.Add` defers the close to
  the end of the bounded 2 s drain), so the old client receives `duplicate_login` instead of
  a dead link that would reconnect and kick the new session. The replacement keeps its entity
  and registration, and the kicked connection's join counter is balanced once.
- **Snapshot frame writer allocation.** The protobuf ByteString envelope wrapper
  allocated 32 B for every frame. The reusable writer now streams the generated snapshot
  message directly through CodedOutputStream; the always-on allocation guard covers
  warmed delta encode plus frame write at 50, 200 and 500 viewers for peer protocol
  versions 0 and 3. Frame bytes remain pinned by WriteFrame_IsByteIdenticalToTheAllocatingPath.

### Added
- **Unknown message type telemetry.** A bounded `gameserver_messages_rejected_total{reason="unknown_type"}` counter records unsupported post-join message types while preserving forward-compatible behavior: the message is ignored and the session remains open. Recording uses prebuilt tags and does not allocate on the dispatch path. `docs/METRICS.md` documents the series; the S16 testlab consumer must be updated to assert this metric.
- **Snapshot delivery trace and per-connection delivery counters (#473).**
  `GAMESERVER_SNAPSHOT_TRACE` (a file path, unset = off) writes one CSV line per (connection,
  sent snapshot): `conn_id,user_id,world_tick,gather_us,enqueue_us,write_start_us,write_end_us,
  bytes,queue_depth,dropped_oldest_total,kcp_wait_snd,kcp_snd_wnd,kcp_rmt_wnd,kcp_retrans_total,
  kcp_rto_ms`, monotonic microseconds since process start (`ProcessClock`). Rows go from each
  connection's write task into a fixed ring and are flushed by a background thread every
  250 ms; a full ring drops and counts. Off, the gather path costs one null check and
  allocates nothing (`SnapshotTraceTests`, which also checks the CSV a real loopback KCP
  connection writes). KCP now counts retransmitted segments per session
  (`Kcp.RetransmittedSegments`, `KcpSession.ReadCounters`) and listener-wide
  (`gameserver_kcp_segments_retransmitted_total`). `/status` adds
  `snapshot_send_queue_depth_max`, `snapshot_send_dropped_oldest`, `kcp_wait_snd_max`,
  `kcp_rto_max_ms`, `kcp_rmt_wnd_min`, `kcp_segments_retransmitted` and
  `snapshot_trace_rows_written` / `_dropped`. Wire bytes are unchanged. The knob is forwarded
  by compose and excluded from the fleets with a reason (`FleetEnvPassthroughTests`).
- **Enemy separation and queueing (#469).** `GAMESERVER_ENEMY_SEPARATION` (default 0.8 world
  units, `0` = off, which restores the old movement exactly) keeps living enemies apart. A
  new World-group system `enemy.separate` (`EnemySeparationSystem`, order between move and
  attack) pushes overlapping pairs apart, half each, with each enemy's push capped at one
  movement step. Neighbours come from a spatial hash with the spacing as cell size, and at
  most 12 neighbours are examined per enemy, so the cost is linear and bounded at any density
  (a 20 000-enemy coincident pile is one step under a second). It uses reused scratch arrays,
  allocates nothing per tick, and gives the same result for the same input. `enemy.move` now
  queues: a chaser whose step would take it inside the spacing of an enemy ahead and nearer
  the target holds, or slides sideways onto a free spot near the contact ring, instead of
  pushing in and being pushed back out every tick (the jitter #469 describes). Before this
  change every chaser converged on the same point. Tests: `EnemySeparationTests` (a pile
  spreads; a chasing crowd keeps its spacing where the control collapses; a settled crowd is
  still; same seed, same crowd; 20 000 enemies bounded; 0 touches nothing) and
  `EnemyBattleRoyaleTests.WithSeparation_ChasersSettleInAStableCrowd`. The sideways slide is
  clamped to the map, and its free-spot query reports a spot taken when it reaches the
  neighbour cap (`FreeSpotQuery_IsConservativeWhereTheNeighbourCapBites`). Known limitation, not
  new: enemy movement does not test static boxes, so neither do the push and the slide. The value is a
  placeholder pending enemy design. Product decision recorded: overflow enemies queue behind
  the ring and do not circle round to find a gap.
- **`GAMESERVER_ENEMY_BUDGET` - hard per-map enemy ceiling (#468).** The default is 300. The
  cap in force is `min(MAX + MAX_PER_PLAYER x players, BUDGET)`, so the per-player formula
  can no longer grow the population, and with it every player's replication load, without
  bound. It is shown on `/status` as `budget=N` in `enemy_ai`, and `enemy_ai_max_now` is the
  clamped value. The value is a placeholder. Measured with the rpg-factory testlab on one host,
  at 13 and 28 players: worst replication gap 200 ms (the target) with the budget, 266 ms and
  533 ms with it lifted. The binding cost is snapshot bytes (shedding past the 8 KiB cap), not
  tick time. It is not a capacity claim.
- **`GAMESERVER_SPAWN_SCATTER` - spread fresh player placements (#469).** The default is 3
  world units; `0` keeps the spawn point itself. Before this change every new or respawned
  player started on the same point. Placements follow a 16-slot spiral in arrival order, are
  clamped to the map, and fall back to the point when a candidate lands in a static box.
  Restored positions are never moved. Tests: `SpawnScatterTests`.
- **`GAMESERVER_DEBUG_ENTITIES=on` serves `/debug/entities`** on the metrics port: every
  entity's id, type, authoritative position, HP, max HP, speed and dead flag, with the
  server tick and a monotonic timestamp (schema `rpg.debug-entities.v1`). It is read under the
  world's read lock on the HTTP thread, never on the tick, and written with `Utf8JsonWriter`
  so NativeAOT needs no reflection metadata. Off by default. The listener does not exist
  unless the knob is on. The fleet manifests never declare the knob (`FleetEnvPassthroughTests`
  excludes it with the reason), because it exposes the whole world state. It exists for the
  rpg-factory testlab, which compares what each rendered client drew with where the server
  says every entity was. Strict parse (`on/off/true/false/1/0`, anything else exits 2).
- **`POST /debug/kill` - deterministic player death for the test lab.** Same switch as
  `/debug/entities` (`GAMESERVER_DEBUG_ENTITIES=on`; no new knob, off by default, never set by a
  fleet manifest), and the listener does not exist when it is off. Body `{"id":"<user id>"}`
  (a player's entity id is its user id; `user_id`/`entity_id` and `?id=` are accepted). The
  HTTP thread only queues the request; `Scaffolding.DebugKillPhase`, composed last in the
  simulation phase, applies it on the tick thread through `CombatResolver.ApplyDamage` for
  exactly the HP held, so the `Damage` and `Death` events, the `Dead` action, the death
  callback and `AfterDeath` run as in play and nothing is despawned. The ordinary respawn rule
  (`player.respawn`, `GAMESERVER_PLAYER_RESPAWN`, enemy phase) revives the player within one
  world interval. Answers `200 killed`, `404 not_found`, `400 not_a_player`/`missing_id`,
  `409 already_dead`, `405` for anything but POST, `503 busy` (64 queued), `504 timeout`
  (2 s; the request is withdrawn and never applied). Tests: `DebugKillPhaseTests`,
  `MetricsEndpointTests.DebugSurface_BindsNothingWhenOff_AndBothEndpointsWhenOn`,
  `MetricsEndpointTests.DebugKill_ParsesTheId_AndMapsEachOutcome`.
- **`/status` reports `map_id` and `map_bounds`** (`{min_x, min_y, max_x, max_y, source}`),
  the play-area rectangle the server clamps to. `source` is `map_file` or `configured_size`.
  This is read-only. A map without a content file (map_01) had bounds that could not be read
  anywhere, so the test lab could not judge enemy positions against them. Tests:
  `ServerStatusMapBoundsTests`.
- **Combat rejection reasons no longer fold into `attack_other`/`ability_other`.** Four reasons
  the server already enforced get their own `gameserver_inputs_rejected_total{reason}` series,
  primed at zero: `attack_target_untargetable` (item, projectile or held player),
  `attack_cannot_act` (stunned attacker), `ability_cannot_cast` (stunned or silenced caster)
  and `ability_missing_aim`. No rule or number changed; none scores towards the anomaly alert.
  Tests: `CombatRejectionReasonTests`.
- **`GAMESERVER_ENEMY_SEED`** seeds the enemy spawner's placement RNG (anchor choice and
  angle). Unset keeps `Random.Shared`, which is today's behaviour. A whole number 0..2^31-1
  makes the placement sequence repeatable for a regression replay. It is shown on the banner
  and in `/status` `enemy_ai` as `seed=N`. Passed through compose and all three fleets (optional
  `gameserver-config` key `enemy-seed`). Tests: `EnemySeedTests` (parse, refusal, same seed ->
  same placements, different seed -> different).

### Changed
- `EnemyAiPhase` is renumbered to make room for `Separate` (Spawn 0, Move 1, Separate 2,
  Attack 3, Respawn 4, Reap 5). `EnemyBattleRoyaleTests.EnemiesCommitToTheNearestPlayer` now
  asserts that each enemy is in the crowd around its player (in contact, or queued behind
  one that is) instead of within a fixed 2 units: ten enemies per player overflow the contact
  ring at the separation spacing. `ChasersStopAtContactRange_AndDoNotOscillate` pins the old
  arithmetic with separation 0.

### Fixed
- `EnemyAiCharacterizationTests.EnemiesSpawnOnTheSpawnCircle_AndHaveAlreadyMovedOneStepThatTick` ran
  with the default enemy separation (0.8) and unseeded placement. When two first-wave enemies
  landed within 0.8 u of each other, separation pushed them and the radius check failed: 51 of
  2000 trials (2.6 %). It now runs with separation 0 and a fixed seed. It characterises the
  pre-#469 spawn-and-move shape that separation 0 restores; separation has its own tests. No
  assertion changed.
- **A graceful leave now releases the player at once (test lab S08G, T35).** A client `disconnect`
  frame used to take the drop path, which holds the entity for the whole reconnect window
  (`HoldTtl`, 30 s on a map). The departed player stayed in every nearby client's world, and
  the Netcode client's contract ("saves and releases the entity now rather than at the end of
  its 30 s hold") was not met. A `disconnect` frame now marks the connection `Left`; teardown
  runs the same path with a zero window: out of reach at once, saved, then removed, and a
  reconnect that lands during the save keeps its entity. A **drop** (dead link, timeout, kill)
  keeps the hold, unchanged. Releasing at once also means a player can leave mid-combat without
  staying in the world; restricting that is a gameplay decision this does not make. Tests:
  `GracefulLeaveTests`. Note: in both S08G runs the client's frame never reached the server; the
  session ended by KCP dead link. The Netcode `Leave()` flush is a separate client defect.
- **Enemy separation's work bound now holds under hash collisions (review R1-1).** The
  12-neighbour cap counted only entries in the queried cell, so hash-chain entries from other
  cells were stepped over uncounted. Enemies placed in many distinct cells that hash to one
  bucket made every query walk the whole chain, quadratic in total. Every chain step now counts
  against `EnemySeparationSystem.MaxVisited` (256) in the push pass, the queue query and the
  free-spot query. The free-spot query reports "taken" where this budget bites, as it already
  did for the neighbour cap. Ordinary crowds never reach the budget, and their pushes and query
  answers are bit-identical with and without it
  (`EnemySeparationVisitBudgetTests.OrdinaryCrowds_AreBitIdenticalWithAndWithoutTheBudget`).
  The adversarial layout is in `CollidingCells_DoNotMakeAQueryWalkTheWholeChain`: an
  unbounded query visits 2001 entries, a bounded one at most 256. An offline model of the
  walk put the worst ordinary crowd at 58 entries per push and 92 per query, which is why the
  budget is 256 and not 64.
- `SnapshotCadenceTests` runs in `WallClockCollection`. Its rate and tick assertions are
  wall-clock figures. Beside the rest of the suite it failed on an unchanged server (base
  11f0140: 11.38/s and 14.83/s in two full-suite runs, against 15 +/- 0.17), while it reads 15.0/s
  with every gap 4 in isolation. This is the #426 remedy; no assertion or tolerance changed.
- **`snapshot_max_update_gap_ms` read about the server's uptime under shedding (#471).** An
  entity left off a connection's first, budget-truncated keyframe had no previous encode and
  no last send, so its wait started at world tick 0 and the delta that introduced it recorded
  the whole uptime (17 016 ms beside a one-tick `snapshot_max_shed_age`). The wait now starts
  at the connection's first encode. Regression test:
  `UpdateGapTests.LateJoinDuringShedding_GaugeCountsFromTheJoinNotTickZero` (fails on the old
  code with a 60 003-tick gauge for a join at tick 60 000).
- **`/debug/kill` refuses oversized and malformed bodies before queueing (review R1-2).**
  The handler parsed the first 4096 bytes of a larger body, and the parser returned at the
  first id it found. So `{"id":"p1"}` followed by garbage, or by kilobytes of padding,
  queued a kill. Now:
  - a body over `DebugKill.MaxBodyBytes` is refused with 413 `body_too_large`, by
    `Content-Length` or by reading one byte past the limit for a chunked body;
  - a non-empty body must be exactly one complete JSON object, else 400 `invalid_body`, with
    no fallback to the query string.
  Tests: `MetricsEndpointTests.DebugKill_RefusesOversizedAndTrailingGarbageBodies_WithoutQueueing`
  and `DebugKill_ParseId_RequiresOneCompleteObject`.
- **KCP datagram encryption is ~10x cheaper, which removes the 95-player receive collapse
  (#449).** `KcpCrypto` ran CFB-128 by hand with one `EncryptEcb` call per 16-byte block, about
  90 one-shot cipher setups per MTU datagram. Measured at 95 players with AI on: ~340 us to seal
  one datagram (about 2 cores of sealing alone), ~34 us after this change. Sealing ran inside KCP output, under the session
  lock, so at 95 players with AI on it held session locks long enough to stall the single
  receive thread: the kernel receive buffer overflowed (UDP `RcvbufErrors`), ACKs were lost and
  sessions closed as `dead_link`. The full blocks now go through one bulk `EncryptCfb` /
  `DecryptCfb` call and only the trailing partial block uses `EncryptEcb`. The bytes are
  unchanged (same fixed IV, same unpadded tail, wire-compatible with kcp-go);
  `KcpCryptoCfbTests` pins them to the per-block form at every length from 0 to 52 bytes and at
  1356-3000 bytes, in both directions. Local load runs, 95 players, AI on, same harness, interleaved:
  develop collapsed in 3 of 3 runs (29-41 clients failed, 168k-242k `RcvbufErrors`) and the fix
  ran clean in 5 of 5 (0 failed, 0 `RcvbufErrors`, ACK p99 83-92 ms, 1.4-1.75 cores). Server CPU at
  95 players with AI off fell from 2.1-2.2 to 0.35 cores. Results and commands:
  `backend/loadtest/results/2026-10-14-kcp-449/`.

### Added
- **KCP receive-thread observability.** `gameserver_kcp_datagrams_received_total` and
  `gameserver_kcp_receive_busy_seconds_total` (rate = utilisation of the single receive thread
  every session shares), and a startup WARNING when the OS caps the 4 MiB UDP socket buffers
  (`net.core.rmem_max` / `wmem_max`, host-wide). Found in a 95-player load run with AI on: the
  thread ran 40-55% busy (~40 us per datagram), and in 2 of 4 runs the kernel dropped ~40% of
  inbound datagrams (`RcvbufErrors`), closing 29-36 sessions as `dead_link`.

### Changed
- **KCP output reuses one datagram buffer per session** instead of allocating one array per
  outgoing packet (output runs under the session lock and the listener sends synchronously).
  95-player load run, AI off, one run each: allocation 34.0 -> 29.9 MB/s, GC pause share
  1.76% -> 1.50%, CPU 3.50 -> 3.34 cores; tick p99 unchanged (0.99 ms).

### Added
- **Runtime-cost metrics** for load runs: `gameserver_gc_collections_total{generation}`,
  `gameserver_gc_allocated_bytes_total`, `gameserver_gc_pause_seconds_total`, `gameserver_gc_heap_bytes`,
  `gameserver_process_cpu_seconds_total`, `gameserver_process_working_set_bytes` (System.GC /
  Environment, NativeAOT-safe). Lets a run tell a GC pause from tick work when the tick misses its
  budget. `docs/METRICS.md`.

### Removed
- `scripts/admission-probe.py`: it dialled the game server over raw TCP, which no longer
  exists (ADR-32). RUNBOOK §"Probing admission hardening" maps each of its checks to the KCP
  tests and live probes that cover it now.

### Changed
- **Realtime gameplay is KCP/UDP only (ADR-32).** The game server always listens KCP;
  `--transport` / `GAMESERVER_TRANSPORT` may be unset or `kcp`, and anything else is fatal
  at startup with `GAMESERVER_TRANSPORT=<v> is not supported: realtime gameplay is KCP/UDP
  only`. `ServerOptions.Transport` defaults to `kcp`, `RegistrationService` refuses any
  other value (the registry always writes `transport=kcp`), and the empty string no longer
  means TCP (`TransportKind.Normalize` keeps it empty, `IsValid("")` is false). Posture,
  `/status` and metric descriptions no longer describe a TCP default.
- **Send backpressure.** `KcpStream.WriteAsync` waits while the session's send queue is at
  its soft limit (256 segments) — the KCP equivalent of a full TCP send buffer — so a slow
  peer now engages the connection's drop-the-oldest snapshot lane instead of growing KCP's
  queue. Writes are split into 64 KiB `Kcp.Send` calls, like kcp-go's `UDPSession.Write`.
- **Shutdown notice reaches KCP clients.** The listener is disposed after
  `DrainClientsAsync` and `CloseAll`; disposing it first (the old order) closed the shared
  UDP socket before `disconnect{server_shutdown}` was sent.
- **KCP listener loops on dedicated threads.** The UDP receive loop and the ARQ update loop
  are now two `AboveNormal` threads (like the tick loop) instead of thread-pool tasks: they
  carry every session's input and retransmissions, which TCP did in the kernel, and a
  starved thread pool used to stall all realtime traffic at once.
- **KCP sessions open only on `PUSH sn=0`.** A datagram from an unknown endpoint that is
  not a conversation opener (an ACK or retransmission from a peer whose session ended) no
  longer creates a session that starts mid-stream.
- Tests: every gameplay test dials KCP through the new
  `GameServer.Tests/Infrastructure/KcpTestClient` (connect, EOF and graceful close modelled
  explicitly; see `docs/DESIGN.md`); `AdversityProxy` is now a seeded UDP datagram
  impairment proxy (loss, delay + jitter, reorder, duplication, blackout, cut);
  `KcpPair` replaces the loopback TCP pairs under `Connection` unit tests. The downstream
  blackout case is 2 s (inside the ~3.5 s KCP dead-link bound) and the cut case uses a
  500 ms idle timeout, since over UDP there is no RST.

### Added
- **KCP flood protection**: global session cap (`GAMESERVER_KCP_MAX_SESSIONS`, 4096),
  per-source-IP cap (`GAMESERVER_KCP_MAX_SESSIONS_PER_IP`, 16, loopback exempt), new-session
  token bucket (`GAMESERVER_KCP_NEW_SESSIONS_PER_SEC`, 200/s, burst 2x) and per-session
  inbound datagram token bucket (`GAMESERVER_KCP_DATAGRAMS_PER_SEC`, 500/s, burst 2x; excess
  dropped, never fatal). Invalid values are fatal at boot; the limits in force are logged.
- **KCP listener counters** (`KcpListenerStats`, `GameServerHost.TransportStats`) and
  metrics `gameserver_kcp_sessions`, `gameserver_kcp_sessions_created_total`,
  `gameserver_kcp_sessions_rejected_total{reason}`, `gameserver_kcp_sessions_closed_total{reason}`,
  `gameserver_kcp_datagrams_dropped_total{reason}`, `gameserver_kcp_writes_rejected_total`.
- Tests: `KcpListenerHardeningTests` (oversize/undersize/garbage/malformed/foreign-conv
  datagrams, wrong key, session replacement, per-IP/global/rate caps, idle and dead-link
  close, oversized write, maximum frame, soft/hard send limits, receive backpressure,
  listener restart), `KcpGameplayTests` (join, invalid/expired/wrong-server tokens,
  unauthenticated session removal, unknown message type, non-KCP datagrams, oversized
  length prefix, vanished client, restarted client, server restart, session cap on
  metrics), `KcpNetworkConditionsTests` (movement and snapshots under loss, delay+jitter,
  reorder, duplication, all combined).

### Removed
- `TcpTransportListener`, `TcpTransportConnection`, `TransportKind.Tcp` and the
  `Connection(string, TcpClient, ...)` constructor. There is no TCP gameplay listener.

### Fixed
- `KcpSession.Write` ignored `Kcp.Send`'s return code, so a frame needing more than 255
  fragments vanished silently (and could leave a partial prefix queued). A write larger
  than one maximum frame is now refused before anything is queued, and any refusal closes
  the session with an `IOException`, a warning and `writes_rejected`.
- Unbounded KCP queues: the receive side stops draining the ARQ at 256 KiB of unread input
  (the window closes and the peer is throttled — no bytes dropped); the send side closes
  the session as a slow consumer past 1024 queued segments.
- `KcpListener` received into a 1500-byte buffer, so a larger datagram was truncated and
  its prefix parsed. It now receives into 64 KiB and drops (and counts) anything over 1500.

### Security
- Any datagram from any endpoint used to create a session, an accept and a pending
  handshake. Session creation is now gated (opener only, parse-checked) and capped
  globally, per source IP and by rate, with every refusal counted; inbound datagrams are
  rate-limited per session.

### Fixed
- **Successful handshakes echo the negotiated protocol version** (the client's own inside
  the supported window [2, 3], otherwise the server's). Clients built at protocol 2 accept
  only an exact echo, so echoing 3 made them refuse a server that had just admitted them.
  Refusals still echo the server's own version.

### Added
- **`SnapshotMessage.ack_applied_tick` (field 7)** — the base tick on which the input
  acknowledged by `ack_tick` was applied (its drain tick). `ack_tick` is a client tick and
  `tick` a server tick; their offset is what a predicting client needs to compare a snapshot
  with the right entry of its history (see `docs/API.md`, Reconciliation, "Which history entry
  a snapshot describes"). Recorded as `InputCursor.LastInputAppliedTick` next to
  `LastInputTick` in `InputHandler.ProcessInput`, read with it by
  `WorldReader.TryGetSnapshotAnchor`, staged/claimed with `ack_tick` in `Connection`, and
  written by `SnapshotDeltaState.Encode(..., ackAppliedTick)` (counted in the budget header)
  and `JsonWriter`/`JsonReader` (`ack_applied_tick`, omitted when zero). **Protocol 3 peers
  only**: the protocol 2 bytes stay pinned by `V2WireIdentityTests`. Additive, no protocol
  version bump. Tests: `CoreV3/AckAppliedTickTests`.
- **Core v3 network (ADR-28..31, wire protocol 3)** — see `docs/API.md` (normative) and
  `docs/DESIGN.md`, "Core v3 network".
  - **Protocol window 2-3.** `WireProtocol.CheckProtocolVersion` admits
    `[MinSupportedProtocolVersion = 2, ProtocolVersion = 3]` (plus the unversioned exemption,
    narrowed by `GAMESERVER_MIN_PROTOCOL_VERSION`); the peer's version is recorded per
    connection (`Connection.PeerProtocolVersion`, `SnapshotDeltaState.PeerProtocolVersion`) and
    the server echoes its own `3`. Field-level delta is on for any advertised version >= 2.
  - **Snapshot v3 shape for protocol 3 peers:** `z`, replicated velocity (projectiles always,
    characters only while airborne), `owner` (interned handle; `owner_id` on JSON), `spawn_seq`
    to the owner's connection only, stat blocks and statuses (complete on keyframe /
    introduction / full-replace; changed-only + `*_removed` under mask bits `0x1000`/`0x2000` on
    a delta; status `source` handles), `GameEvent.effect_id` and event types 7-9, projectile and
    item entities. Change detection via `StatsVersion`/`StatusesVersion` plus per-connection
    last-sent copies (pooled; the steady state allocates nothing). Stats/statuses are copied at
    gather time under the read lock (`Snapshot/SnapshotV3Gather.cs`, double-buffered with the
    AOI buffer) and encoded on the write task. Projectiles are always due under the ADR-27
    schedule (`ReplicationImportance.IsAlwaysDue`). The budget stays exact (one `Fill`).
  - **Command channel (MsgType 32/33/34, ADR-30)** — `Commands/CommandRouter.cs`,
    `Commands/CommandSession.cs`: version gate (below protocol 3 → `unknown_opcode`), per
    connection token bucket (`CommandLimits`: burst 10, 5/s, 8 queued), ordered per-connection
    worker off the tick thread, opcodes 1-5 (inventory, pick-up, equip, unequip, use) with
    exactly one `CommandResult` each and an `InventoryChanged` push (opcode 100) before the
    result of every successful mutation. Pick-up takes the item entity atomically (an item is
    taken once) and grants with the deterministic id
    `{server_id}:{boot_nonce}:{item_entity_id}:{despawn_tick}`; a refused grant restores the
    item, an unknown outcome is retried idempotently and never duplicated. Equip validates the
    slot against content. Using an item consumes one; its effect is a documented no-op.
  - **Control lane** (`Connection.SendControl`): a second, never-dropping bounded queue (256)
    drained before every data-lane item, for `CommandResult`, `ServerPush` and the concurrent
    transfer refusal. Overflow closes the connection (`ControlOverflows`).
  - **Input extras decoded** from Protobuf and legacy JSON (`aim_z`, `render_tick`,
    `render_alpha`, `jump`, `spawn_seq`) and pushed with `EcsWorld.PushInput(..., in InputExtras)`.
  - **Legacy JSON for every v3 field:** `JoinTokenResponse.character_id`, input extras, entity
    `z`/`vel_*`/`owner`/`owner_id`/`spawn_seq`/`stats`/`stats_removed`/`statuses`/
    `statuses_removed`/`changed_fields`, `GameEvent.effect_id`, and `command`/`command_result`/
    `server_push` with base64 payloads — names and omitempty rules as the Go struct tags.
  - **Metrics:** `gameserver_commands_{received,accepted}_total`,
    `gameserver_commands_rejected_total{reason}`; `/status` `commands_received/accepted/rejected`.
  - `ItemTakeResult.DespawnTick`; `GameplayErrors.Unavailable` (`unavailable`) in
    Shared.GameLogic.
  - Tests: `CoreV3/V2WireIdentityTests` (protocol 2 bytes pinned against the pre-v3 encoder on a
    v3 world: three digests), `CoreV3/SnapshotV3EncoderTests` (exact reconstruction every
    snapshot in both encodings, tight-budget convergence, v2 never sees v3 data, projectile
    always due, owner/spawn_seq, exact sizing, zero steady-state allocation),
    `Commands/CommandChannelTests`, `Commands/V3HandshakeAndSnapshotTests`,
    `Net/ControlLaneTests`, `Net/WireJsonV3Tests`.

### Fixed
- `SnapshotBudgetTests.EntitySnapshot_HasNoFieldFillDoesNotKnowAbout` passes again: `Fill`
  writes every protocol 3 field (and clears them on every fill).
- The budget's measuring instance no longer carries the previous candidate's unchanged fields
  into a partial entity's size — for protocol 3 connections. Left as is for protocol 2, where
  fixing it would move protocol 2 bytes under a tight budget; the error there is conservative.

### Added
- **Core v3 simulation (ADR-28..31)** — see `docs/DESIGN.md`, "Core v3 simulation".
  - **3D movement:** players move with `CharacterMotor` (gravity, grounded jump from
    `InputExtras.Jump`, step-up, slope limit) against the map geometry; an airborne pass keeps
    gravity running without input. On flat ground with no jump the motor is bit-identical to
    `MovementSystem` (pinned by `CoreV3/MotorPlanarParityTests`). New component FIELDS (no new
    component types, no new archetypes): `Position.Z`, `Locomotion.VelocityX/Y/Z`,
    `Grounded`, `JumpQueued`, `MotorTick`. Enemies stay planar with `z` = ground height.
  - **Map geometry:** `content/maps/<map_id>.json` loaded at boot by `Gameplay/MapLoader.cs`
    (source-generated JSON) and validated with `MapGeometryValidation`; an invalid file refuses
    the boot, an absent one is the flat protocol 2 world. New players and respawns use the
    `default` spawn point when the map has one. Example map `content/maps/dev_arena.json`.
  - **Content:** `ContentLoader` reads optional `abilities.json`, `stats.json`,
    `statuses.json` and `loot.json` beside `items.json` (each key in one file only), parses
    protocol 3 abilities (`delivery`, `effects`, `projectile`), stats and statuses, and
    server-only loot tables (`LootTables`, validated against items). A multi-file set is served
    as one composed document; loot is never served. Placeholder dev content added — every
    number in it is a placeholder pending design.
  - **Abilities by delivery** (`InputHandler.ProcessAbility`, `Gameplay/CombatResolver.cs`):
    Self, Entity, Ground (now resolves: every hostile in the radius) and Projectile (spawns a
    `projectile` entity with owner and `spawn_seq`). Entity/Ground and a projectile's first
    step are lag-compensated through `HitboxHistory` (clamped to 200 ms), recorded each base
    tick by `Gameplay/GameplaySystems.cs`.
  - **Statuses and stats:** per-entity `StatusSet` and stat block in the world-owned
    `GameplayState` side table; DoT/HoT/expiry stepped every base tick with
    `Periodic`/`EffectId` events; stun/root block movement, stun/silence block casting, stun
    blocks attacks, slows scale speed; effective attack/defense/max HP feed combat.
  - **Loot and items:** a death rolls the victim type's loot table with a seeded,
    wall-clock-free roll and drops `item` entities (item id, quantity, despawn tick).
    `EcsWorld.TryTakeItemEntity` / `WorldWriter.TryTakeItemEntity` for the command layer.
  - **Characters:** joins load the character named by `cid` through `ICharacterStore`
    (ownership mismatch refuses the join), spawn at its saved x/y/z, and the 30 s sweep and
    leave saves write `character_state` (x/y/z, yaw, HP, level, XP) through `AsyncSaver`; the
    default character is also mirrored to `player_states`. `ServerOptions.CharacterStore`,
    `Geometry`, `Loot`, `LootSeed`.
  - **For the encoder:** `EntityView` gains `Z`, `VelX/Y/Z`, `OwnerId`, `OwnerKey`,
    `SpawnSeq`, `StatsVersion`, `StatusesVersion`; `WorldReader` gains `CopyStats`,
    `StatCount`, `CopyStatuses`, `StatusCount`, `TryGetItemDrop` and a 3D
    `TryGetSnapshotAnchor`. `PendingInput.Extras` / `EcsWorld.PushInput(..., in InputExtras)`
    carry InputMessage fields 9-13.
  - Tests: `GameServer.Tests/CoreV3/` (motor parity, projectiles and rewind, statuses, loot and
    items, map and content loading, characters through a live server, zero-allocation critical
    scope, enemies on terrain).
- **Join token `cid` claim (ADR-31).** `JwtValidator.JwtClaims.CharacterId` reads `cid`
  (empty when absent, i.e. the default character); the successful join echoes it in
  `JoinTokenResponse.CharacterId` (protobuf). Note: the legacy JSON writer (`Net/WireJson.cs`)
  does not emit `character_id` yet.
- **Character store (ADR-31).** `ICharacterStore` with `PostgresCharacterStore` and
  `MemoryCharacterStore` (`Persistence/CharacterStore.cs`, `PostgresCharacterStore.cs`):
  `LoadCharacterAsync` (falls back to and materialises the account's `player_states` row on
  first load), `SaveCharacterAsync` (sweep fields, ownership-checked upsert), and one-transaction
  item operations — `GrantItemAsync` / `ConsumeItemAsync` idempotent by grant id,
  `EquipItemAsync` (swap), `UnequipItemAsync`, `MoveItemAsync`, `ListItemsAsync`. Selected in
  `Program.cs` beside the player store (shared pool); not yet wired into join/save/grant.
- **Migration `002_characters`**: `character_state`, `character_items`, `item_grants`
  (expand only; `player_states` untouched). Deploy copy in
  `backend/deploy/db/migrations/gamestate/`.
- Tests: `Persistence/CharacterStoreTests.cs` (one contract suite run against both stores;
  Postgres variant `[SkippableFact]` on the shared container), `Server/JwtCharacterClaimTests.cs`.

### Changed

- **Ground abilities resolve.** They were accepted and inert; they now apply their effects to
  every hostile entity in the area. `AbilityTelemetry.GroundCastsWithoutArea` keeps its
  `/status` name and now counts casts into empty ground.
- **`EntityView.MaxHp` is the effective max HP** (status modifiers applied); identical to
  `Health.MaxHp` while no status is active, so protocol 2 output is unchanged.
- **Attacks and abilities refuse non-targets:** a projectile, a dropped item or a held
  (link-dead) player can no longer be attacked or targeted by id (closes the gap noted in
  CORE-BASELINE-V1 §3).

### Fixed

- **Ability casts and jumps are no longer coalesced away at ingest.** `EcsWorld.PushInput`
  treated every input without an attack target as replaceable movement, so a cast followed in
  the same drain by a movement packet from the same connection was silently dropped.

### Changed

- **Wire protocol version 3** (`WireProtocol.ProtocolVersion = 3`) and regenerated
  `Generated/RpgMmo/Wire/V1/Wire.cs` for ADR-28..31 (3D, projectiles, stat block, status
  effects, command channel, character slots). Server behaviour for the new fields lands in the
  following entries on this branch.

### Added

- **BENCHMARK.md Part XXI — a real client renders a 100ms deferral as smoothly as none**
  (#423). On one `PlayClient` with `RenderMotionProbe`, a fresh device id per arm, and 75
  enemies in the AOI:
  - 20Hz `tiered` (gauge-verified 100ms gaps) and the every-tick control both read **0.00%**
    frozen steady enemy frames across 6.9M and 5.7M frames.
  - A positive control past the cover (byte budget 400, 73% shed, gaps to 450ms) read
    **9.02%**. It ran first, so the zero is a measurement rather than a blind instrument.
  - Loopback link only; ADR-27 decision 12 is amended.

- **`snapshot_max_update_gap_ms` — the wait a client experiences, whatever withheld it**
  (#421). New gauge (`gameserver_snapshots_max_update_gap_ms`, `/status`
  `snapshot_max_update_gap_ms`). It records the longest wait, in milliseconds, between an
  entity's last send and the send that delivered an update it was owed, whether the replication
  schedule, the byte budget, or both in turn withheld it. The existing gauges each see one
  source, in different units (`max_state_age` counts base ticks, `max_shed_age` snapshots), and
  are ages rather than gaps. Measured at 20Hz `tiered` under byte pressure, their sum read 300ms
  against a 356ms worst gap. `UpdateGapTests` pins the gauge to the gap read off the encoded
  messages at encode strides 1–4. The first version assumed one encode per base tick and
  under-read every live gap by two base ticks while passing stride-1 tests.
- **`TieringRateMeasurement` bench — tiering at 20/30Hz, priced, with the byte budget on top**
  (#420, #421). It runs `MEASURE_TIERING=1` over world rate × schedule × jitter × byte budget,
  and reports per-entity arrival gaps, downlink KB/s, the three deferral gauges, and an
  idle-entity guard on every arm. Results are in BENCHMARK.md Part XX and ADR-27 decision 12:
  - `tiered` holds the 150ms cover at ±25ms at both 20Hz and 30Hz (p99 136.5 / 141.1ms).
  - At 20Hz it costs 3.65 KB/s per client, 28% below the shipped 15Hz `off`.
  - Under a biting budget no schedule holds the cover, so `MaxIntervalMs` does not reserve for
    shedding.
  - No default changes.

- **`backend/docs/CORE-BASELINE-V1.md` — what gameplay may build on.**

  `CORE-COMPLETION.md` answers *is the core done*. This answers the question after it: which
  parts are stable enough to write gameplay against, and which are not. It pins the baseline
  to two commits and two tags (`rpg-mmo-server develop c2c034e`, `IndieRPGMMOAdventure develop
  0553af8`, netcode `v0.44.0`, `sgl-v0.6.0`, wire protocol 2, 60/15), lists the flows
  demonstrated by **built players rather than probes**, the defaults content inherits and why
  each matters, and what is explicitly not settled.

### Fixed

- **CORE-BASELINE-V1 re-baselined as v1.1.** The netcode pin moved v0.44.0 → v0.45.0, and
  the file's own rule says a moved pin means a new baseline. The new pins are server `3e427ce`,
  client `17b7737`, tag `core-baseline-v1.1`. The wire protocol and `Shared.GameLogic` are
  unchanged since v1.

- **CORE-BASELINE-V1 §4 still listed #420, #421 and #423 as unmeasured.** All three were
  closed on 2026-09-24 (BENCHMARK.md Parts XX–XXI). The two rows are now one row that states
  what was measured and what is still open (#422, ±60 ms, tick CPU).

- **Two wall-clock tests flaked on a loaded CI runner** (#426).
  `SnapshotPipelineTests.StalledClient_CoalescesToNewest_AndLosesNoState` slept a fixed 500 ms
  for the send loop to drain and then asserted convergence; on a starved runner the drain took
  longer and the merge was compared against a snapshot still in flight. It now polls (up to
  10 s) until the merged client view converges on the server's truth, then runs the original
  asserts unchanged. `SlowClientMovementTests` measures send cadence against the wall clock and
  ran in parallel with CPU-heavy classes (bursty case measured 1.67 vs the expected 6.00 under
  load); it now sits in a new non-parallel `wall-clock` collection (`WallClockCollection`).
  Measured on 2 cores with 6 pinned busy-loops: the stalled-client test failed 5 of 20 before and passed 20 of 20 after.

- **`max_state_age` was documented in world ticks; it counts base ticks.** The metric
  description, `/status` doc and `METRICS.md` now say so. Reading it as world ticks overstates
  it 4x at 60/15, the error BENCHMARK.md §48 caught once already in a write-up.

- **`BENCHMARK.md`'s summary boxes told readers to size a fleet on a superseded figure.**

  Two boxes at the top say bandwidth is the binding constraint and name **~93 players** as the
  mobile ceiling. Both were written during Part II, **before id interning**. ADR-7's
  `⛔ CURRENT STATE (2026-08-07, final)` block says the opposite: downstream bandwidth is
  solved, its ceiling is **above 200 and no longer bracketed**, and **tick time binds now** at
  a ceiling that is unknown and unknowable on this host.

  The file already contradicted itself — its own ADR-7 threshold table marks the bandwidth
  figure *"SUPERSEDED — now passes above 200"* — but the summary boxes are what a reader sees
  first, and they are the ones that say what to do. Marked superseded in place rather than
  deleted, with a pointer to ADR-7's block and #205, because the old figures are quoted
  elsewhere.

  Found while writing the baseline doc: the first draft repeated "size a fleet on ~93
  players" straight out of the summary box, which would have put a stale ceiling into the one
  document gameplay is meant to rely on.

- **`KcpTransportTests.SealAndOpen_RoundTrip(1)` failed one run in 256, by construction.** It
  asserted a sealed payload differs from its plaintext. `Seal` draws a fresh nonce per packet,
  so a ciphertext equals its plaintext whenever every keystream byte over it is zero -- for a
  one-byte payload, probability 1/256. It failed CI exactly that way (`expected not [0],
  actual [0]`) on a PR that touched no crypto. The single comparison now applies from 8 bytes
  (coincidence 2^-64); below that the test seals the same payload 64 times and requires at
  least one to differ (false failure 256^-64 at one byte), so short payloads stay covered
  rather than exempted. An identity-cipher mutation (both `Seal` and `Open` skipping crypto,
  so the round trip still passes) is killed at lengths 1, 15, 16, 17 and 1329.

- **A player whose connection dropped could be killed during the reconnect grace, and was
  then saved at the spawn point.** A disconnected entity stays in the world for
  `ServerOptions.HoldTtl` (30s on a map, 60s in a dungeon) so a reconnect finds it where it
  was. The hold was tracked only in `GameServerHost._holds`, invisible to the ECS, so a held
  player was still a target: enemies chased and hit it, `PlayerRespawnSystem` revived it at
  the spawn point at full health, and the eviction save persisted that.

  Found by the CD smoke test once the deploy stopped failing earlier (see
  `backend/deploy/CHANGELOG.md`): it walked to x=4.83, disconnected, and its row came back
  `x=0 y=0 hp=79/100` — killed, revived at 100, hit for 21 more, saved. Every earlier smoke
  row on the same cluster, from before enemies could attack, sits at x≈5.9 hp=100. The
  failure had been **masked for eleven days** by the unrelated CD failure in front of it.

  `PlayerTag`'s unused byte becomes `Linkdead`: set when the hold starts, cleared on
  reattach. `PlayerTargetBuffer` — shared by the enemy attack, move, spawn and reap systems —
  skips a held player. A field on an existing component rather than a new tag, so toggling
  it is a write rather than an archetype move on every disconnect, and nothing new needs an
  AOT hint.

  Three tests, each proved by a mutation killed by name after a forced clean rebuild:
  `APlayerHeldForReconnect_IsNotAttacked_AndIsAgainOnceItIsBack` and
  `AHeldPlayer_IsNotKilledAndMovedToTheSpawnPoint` (both killed by removing the filter), and
  `HeldPlayerOutOfReachTests` through a real server (killed by never setting the flag, and by
  never clearing it). The second mutation is why the third test exists: with the flag never
  set, **both enemy tests still pass** — a filter on a flag nobody raises protects no one.

### Changed

- **ADR-27 decision 11 — the client's interpolation budget is shared with the network, and
  at the shipped world rate that leaves `tiered` nothing to buy.**

  Records the decision behind the `MaxIntervalMs = 105` / `LinkSpreadAllowanceMs = 45` change
  that closed #413. Decision 10 had set the scheduler's ceiling to the client's *entire*
  cover (150ms), which is only correct on a link that costs nothing; measurement put `tiered`
  at 148-150ms per-entity p99 **on loopback**, with the link adding 33-41ms at +/-25ms of
  jitter and 83-87ms at +/-60ms.

  The consequence needed a decision rather than a constant: emission is on world ticks, so at
  60/15 the only intervals that exist are 66.7ms and 133.3ms, and a 105ms ceiling sits between
  them - every band clamps to one tick and `tiered` collapses into `off`. The ADR records that
  `tiered` stays in the tree, gated, because the constraint is a property of `SIM_WORLD_HZ`
  (which is deployment configuration and may move) rather than of the feature, and that it was
  already OFF by default everywhere, so nothing shipped regresses.

  Records the startup refusal shipped in #416 as part of the same decision: a test asserting
  the collapse does not stop a deployment from configuring it, so `tiered` now fails at boot
  when the rates leave it no usable band. The ADR names the two load-bearing properties of
  that refusal, both established by a surviving mutation rather than by review - the collapse
  is computed with the arithmetic the live path uses rather than from declared ms values, and
  the recommended world rate is checked to be one `SimulationRates` accepts. 20Hz, not 30, is
  the slowest rate that separates the bands.

  Decision 10 is marked superseded in part rather than rewritten, because its reasoning - a
  band slower than the client can interpolate through is a stutter, and the constant belongs
  to the netcode package - is unchanged; only the arithmetic moved.

  Also recorded: the base-tick/world-tick quantisation defect found while applying the first
  fix, where `MaxIntervalMs = 105` changed the constant and not the behaviour and only the
  live arm disagreed; that this was measured on arrival gaps rather than the client's
  staleness estimator, which is in its known-bad regime on the development box; and that a
  real Unity client held `snapshotsApplied` at 14.8/s unchanged with zero resyncs on a 40ms
  +/-60ms link, so the bound is the scheduler's arithmetic and not client robustness.

### Added

- **`MEASUREMENT.md` §1 now leads with the shape the entries share:** a reviewer reads each
  line and each line is correct; only an instrument that can disagree with both sees it. It
  ties the §2 reflection guard — whose mutation was drawn from the same wrong assumption the
  guard was testing — to the two recurrences in #413, including the refusal whose
  recommendation of a 16Hz world rate passed two assertions that were both vacuous, and would
  have sent an operator to a rate the server rejects.

- **`MEASUREMENT.md` §1: an exit code cannot tell a pass from a skip.** `dotnet test` exits 0
  when everything passed, when it selected nothing, and when everything it selected was
  skipped — three readings an exit code cannot separate.

  Written from a near-miss during #413. Two Redis-backed failures were re-run in isolation to
  decide whether they were the known flakes, and the re-run returned `exit=0` having reported
  `Skipped! - Failed: 0, Passed: 0, Skipped: 9`: the container had gone away between runs.
  "Re-ran them alone and they passed" was one line from being reported. The summary counters
  are what caught it. The entry pairs that with the counter-check that did clear a different
  flaky test in the same session — `Passed: 10, Skipped: 0` — because the contrast is what
  makes it a procedure rather than a warning.

- **CI now fails when a test run selected or executed nothing.** The entry above originally
  asserted that the CI step already read the `.trx` counters and failed on `total == 0`. It
  did not: `ci-dotnet.yml` ran `dotnet test`, wrote the `.trx` and uploaded it with
  `if-no-files-found: warn`, so a run that selected nothing would have gone green and a run
  that produced no results file at all would have warned. The false sentence was worse than
  no sentence, because it told a reader the automated side was covered.

  A `Verify test counters` step now parses the `Counters` element of every `.trx`
  (`.github/scripts/verify-test-counters.py`) and fails on a missing results file, on
  `total == 0`, and on `executed == 0`; `if-no-files-found` is now `error`. Verified against
  four fixtures before wiring it in — a healthy run (exit 0, `total=10 executed=10`), an
  empty selection, an all-skipped run, and a missing file — so the gate is known to produce a
  non-empty pass as well as the three failures it exists for.

- **The replication ceiling now reserves budget for the network (#413).**

  `ReplicationSchedule.MaxIntervalMs` was `ClientInterpolationBudgetMs` — the scheduler was
  permitted to spend the client's **entire** 150ms of cover on deferral, on the implicit
  assumption that the wire contributes zero. It does not. `MaxIntervalMs` is now
  `ClientInterpolationBudgetMs - LinkSpreadAllowanceMs` = **105ms**.

  Measured by `EntityIntervalUnderAdversityTests` — a real client through `AdversityProxy`,
  timing the gap between consecutive snapshots **carrying a given entity**, arrival-timed
  with no rate fit in it. Two runs, per-entity p99 in ms:

  | profile | clean | ±25ms | ±60ms | ±100ms |
  |---|---|---|---|---|
  | off (shipped) | 74–79 | 111–115 | 161–162 | 215 |
  | tiered | **148–150** | 176–178 | 218–223 | — |

  The `tiered` row is the finding: it reached **148–150ms on loopback**, against 150ms of
  cover, before a single millisecond of network. The 17ms of headroom its 133ms band was
  meant to leave did not survive tick quantisation. Snapshot **cadence** over the same runs
  stayed at 66–78ms p99 — perfectly healthy, and blind to all of it, which is why no cadence
  number this project has could ever have found this.

  This is the same defect that already shipped once. The ceiling was 500ms while the remark
  justifying it derived 150, and three people play-testing saw mobs stepping. That fix
  corrected the constant and kept the assumption underneath it. The superseded reasoning is
  quoted in place in `ReplicationSchedule.cs` rather than deleted.

- **The server refuses to start with a schedule whose bands all collapse into one.**
  `ReplicationSchedule.TryCreate` now takes the configured rates and rejects `tiered` when
  every band resolves to the same wait, alongside the existing refusal of `tiered` without
  importance weights. At 60/15:

  ```
  GAMESERVER_REPLICATION_SCHEDULE=tiered has no usable band at 60/15. Configured intervals
  0ms, 105ms all resolve to the same 66ms wait, because snapshots are emitted every 66.7ms
  and the ceiling is 105ms (150ms of client cover minus 45ms reserved for the link). The
  policy would print two bands and behave as one, which is the failure this refusal exists
  to prevent. Raise SIM_WORLD_HZ to 20 to separate them, or set
  GAMESERVER_REPLICATION_SCHEDULE=off.
  ```

  The collapse is computed with the **same arithmetic the live path uses**, not from the
  declared millisecond values — reading the declared values is how this stayed invisible,
  since `0ms` and `105ms` look distinct while both are served on every world tick at 60/15.
  The recommended rate is asserted to be actionable rather than merely present: the test
  parses it out of the message and re-runs the gate at it.

  This failure has already happened twice in this file's history — a tier flooring to "every
  tick" while still appearing in the banner and in `/status`, and a 266ms band whose only
  effect was arriving after the client could use it. Both were found by reading a running
  server, and a comment did not prevent the second.

- **`ReplicationSchedule.IntervalTicksFor(score, baseHz, worldEvery)`** — the ceiling is in
  base ticks and emission is on world ticks, so an interval of N base ticks is served on the
  next world tick at or after N. A ceiling landing between two world periods therefore
  rounded **up** and bought nothing.

  Invisible while the ceiling was 150ms, because the band under it was 133ms — exactly 2
  periods at 60/15, so the rounding had nothing to do. Tightening the ceiling to 105ms (6
  base ticks, still served at 8) changed the constant and **not the behaviour**: the live
  measurement went on reading 133ms while the unit test read 105. Caught only because the
  two disagreed; a ceiling change validated by unit tests alone would have shipped as a
  no-op. `SnapshotDeltaState.WorldEvery` carries the emission cadence, defaulted to the
  shipped rates rather than to 1 so a caller that forgets it cannot silently get the
  unquantised behaviour.

  **Behaviour-neutral at the old ceiling**, which is what makes this reviewable as a separate
  change from the ceiling itself: at `MaxIntervalMs = 150` the slow band was 133ms = 8 base
  ticks = exactly 2 world periods at 60/15, so the quantisation has nothing to round and
  `IntervalTicksFor(score, baseHz, worldEvery)` returns what `IntervalTicksFor(score, baseHz)`
  returned. It changes behaviour only for a ceiling that lands between two world periods,
  which is the case this commit introduces.

### Changed

- **`tiered` buys nothing at the shipped 60/15 rate, and that is now asserted.** At 60/15 the
  only waits that exist are 66.7ms and 133.3ms; 105ms sits between them, so every band
  collapses to "every tick". `ScheduleFitsTheClientBudgetTests.TieringBuysNothingAtTheShippedWorldRate_AndNeedsAFasterOne`
  asserts the collapse at 15Hz **and** that the bands separate again at 30Hz — because the
  alternative is ADR-27 decision 4 all over again, a tier that silently stopped existing
  while `replication_schedule` went on printing it. Keeping tiering alive at 60/15 would need
  the link allowance at or under 17ms, i.e. a link with under ~10ms one-way jitter. **This
  bears on ADR-27 and the ADR is not edited here.**

- **Six deferral tests re-homed from 60/15 to 60/30** (`ReplicationScheduleTests`,
  `SelfIsNeverDeferredTests`, `ScheduleOnTheLivePathTests`). They cover the schedule's
  mechanics — aging, self-exemption, edges, keyframe coverage, convergence after a deferral —
  which are rate-independent, and at 60/15 there is no longer any deferral to exercise. Their
  own guards caught this rather than passing vacuously: *"nothing was deferred, so this
  proves nothing"*, *"the tiered arm deferred nothing"*, *"the schedule deferred nothing on
  the real input path"*.

### Fixed

- **`ScheduleFitsTheClientBudgetTests.AtTheShippedWorldRate_EveryBandIsStillDistinct` measured
  the wrong rate.** It computed `worldHz * 4` from a constant named `worldHz` set to 15, so a
  test named for the shipped world rate asserted at 60Hz, four times it. Renamed
  `AtAWorldRateFastEnoughForThem_…` with the rate spelled out; the shipped rate now has its
  own case, where the bands do **not** stay distinct — the thing the old name claimed to
  cover.

- **`NetworkAdversityTests` and `AdversityProxy` — the server measured under a bad network.**

  Every latency and loss number this project had was taken on loopback on one box, where
  there is no loss and the physical RTT floor is zero. The behaviours written to survive a
  bad mobile network — held movement's 250ms silence budget, the outbound send channel, the
  reconnect hold — had therefore never met one. They were green under conditions that cannot
  test them.

  **Where the adversity is injected.** `GameServer.Tests/Infrastructure/AdversityProxy.cs` is
  a seeded TCP relay that sits between a real client socket and the real game server
  listener and adds one-way latency, jitter, a directional blackout and an RST. The server
  runs its own listener and tick loop; the client is a real `TcpClient` speaking the real
  `WireProtocol` framing. Nothing is stubbed, so shipping code is on **both** sides of the
  injection point — a hand-written transport returning canned frames would have measured the
  fixture instead.

  Four cases, each against a control arm over the same proxy with a clean link, and each
  with an **absolute** bound as well as the ratio. The ratio alone is not enough: deleting
  held movement shortens both arms equally and leaves the ratio at 1.0, which the mutation
  pass confirmed — the control arm travelled 25.0% of what it was owed and only the absolute
  assertion caught it.

  Measured, at 60/15/5 with a player speed of 5 u/s:

  | Case | Clean | Adverse |
  |---|---|---|
  | Travel over 6s, 80±60ms both ways | 29.750 | 29.833 |
  | Travel with a 1200ms upstream blackout | 29.667 | 24.667 (−5.000; 250ms budget predicts −4.750) |
  | Snapshot p99 inter-arrival | 72.8ms | 164.2ms, gaps all 4, rate 14.977/s |
  | Travel with a 4000ms downstream blackout | 44.500 | 44.583; 23.000 units gained across the 4.6s dark window, 4056ms arrival gap |

### Findings

- **What a downstream stall costs is load-dependent, and is therefore reported rather than
  asserted.** Idle, a 4s blackout drops nothing at all: loopback send buffers absorb the
  backlog and `Connection._sendChannel`'s 64-frame drop-the-oldest path is never reached — a
  mutation shrinking that channel to **4** frames still dropped nothing. The same binary
  under a full-suite run dropped **18 frames and opened a 12-tick gap**. An earlier draft of
  this entry claimed the drop path was unreachable at one player, on the strength of the idle
  runs; the loaded run disproved it. `DownstreamBlackoutDoesNotStopTheSimulation` now asserts
  the load-independent thing — the player advanced by the blackout's worth of movement across
  the blackout itself, and by no more — and prints the frame counts.

- **Ambient load moves whole runs, so a cross-run ratio is not always a control.** The stall
  case first compared total distance between a stalled run and a clean one: 0.2% apart in
  isolation, 5.4% apart under the full suite, on the same binary. It now samples the player's
  position on each side of the blackout within the one arm. The class is also pinned to a
  `DisableParallelization` collection, because every assertion in it is about wall-clock
  behaviour.

- **±60ms of one-way jitter puts snapshot arrivals past what the client can render through.**
  Measured p99 spacing was 164.2ms against the client's 150ms of cover (100ms target delay +
  50ms max extrapolation, `Packages/com.cuvara.netcode`). The send period itself is 66.7ms,
  so the budget tolerates roughly **±42ms** one way before a remote entity freezes rather
  than interpolating through the gap. This is a property of the link a deployment runs over,
  not a defect in the server, and it is asserted as "the server adds no spread of its own on
  top of the link's" rather than as a p99 ceiling — the first version asserted the ceiling
  and failed at 165.3ms having found nothing but the jitter constant it was given.

- **A reconnecting player's position cannot distinguish a held entity from a rebuilt one.**
  The player store persists position on disconnect and restores it on rejoin, so a re-created
  entity lands exactly where a held one would. The first version of
  `BlackoutThenResetThenReconnect` asserted a return to spawn past the hold window and failed
  at 8.500 — the reading was right and the assertion was wrong. The discriminator is
  `EntityCount` polled **across** the gap: never zero inside the window, zero outside it.

- **`event_stream_health` and `event_stream_consecutive_failures` on `/status`** — a
  dependency signal that can say **failing** (#407).

  `redis`, `event_stream` and `kick_consumer` are null checks on objects built at startup:
  once the handle exists they answer the same thing for the life of the process, whatever
  happens to the dependency. The endpoint was observed reporting `"redis": "connected"` while
  the Redis container was `Exited (0)`, with `events_dropped` past 22,000 and climbing — the
  endpoint contradicting itself, because the two numbers that measure the thing disagreed
  with the field that names it.

  The knowledge already existed and had no route out: `RedisEventStream` maintained a
  consecutive-failure count for its recovery log line, resetting it on success. That is now
  public and published. **No I/O is performed per status request** — a health endpoint that
  probes its dependencies on every scrape becomes a way to hammer them.

  `redis` and `event_stream` are kept, with their documentation rewritten to say they report
  the **configured** backend rather than its health. A field answering "which backend is
  wired" is legitimate; it was only dangerous while it was the one an operator would read as
  health.

  The test asserts the **failing** direction and then recovery, because asserting the signal
  reads healthy on a working stream passes today with the defect live — equally true of a
  correct implementation and of a constant. Mutation-verified: replacing the signal with a
  literal `0`, the constant a null check amounts to, fails that test and leaves the other
  four green.

### Changed

- **`backend/docs/MEASUREMENT.md` gains section 2b: a stopped instrument and a quiet one read
  the same.** "The counter stopped moving" is the shape of a fix working *and* of the process
  that writes it having died.

  Written because it was published as a verification before it was noticed: #401's fix was
  confirmed by two samples 120s apart at `connections: 0` showing byte-identical totals —
  which a server with a dead tick loop would have produced identically. The complete shape
  asserts a liveness signal in the same window (`current_tick` advancing at 60.1 Hz) alongside
  the flat counters and the zero connection count.

  Also records the two adjacent traps: **flat is not zero** (an accumulated total stays large
  after the last client leaves, so asserting zero fails on a correct server), and the
  mirror-image bug — making the *recording* calls conditional instead of the resets — produces
  the same flat counter at rest while hiding a stopped tick loop under load.

### Added

- **The player-save failure ratio is now visible on `/status` and in the log.** `/metrics`
  read `gameserver_player_saves_total{status="ok"} 27` against `{status="error"} 239` — a
  90% failure rate — for 7.8 hours, and nothing said so anywhere a person looks (#402).

  **The cause was benign and is worth stating plainly: the dev stack's own
  `rpg-postgres-game` container was stopped and never brought back.** Every failure reads
  `pgstore save player <id>: Name does not resolve` — Docker's embedded DNS returning
  NXDOMAIN for a container that no longer exists — bracketed by a single
  `57P01: terminating connection due to administrator command` at the moment of shutdown.
  Not bot rows, not a constraint, not the schema. `PersistablePlayerStates()` was already
  correct and already guarded in both directions by `BotPlayerTests`.

  What the incident actually exposed is that **nothing surfaced the ratio**, and that the
  shape of the counter misleads: it is cumulative over process lifetime, so an outage that
  starts and never ends freezes `ok` and grows `error` without bound. The 9:1 ratio was
  therefore not a steady-state failure rate at all — it was one outage, still running,
  averaged against the healthy period before it. Anyone reasoning "a restart would give a
  burst, not a steady ratio" is led to the wrong candidate by the metric itself.

  - `/status` gains `player_saves_ok`, `player_saves_error` and `player_save_error_ratio`.
    `GameMetrics` mirrors both outcomes into `Interlocked` counters, because a
    `Counter<T>` is write-only and that is the mechanical reason the ratio had nowhere to
    appear — the same dual-surface pattern as `RecordPlayerKicked`.
  - `AsyncSaver` raises one `Error` line, `Player save sweep DEGRADED`, when a sweep's
    failure ratio crosses 50%, and one `Information` line when it recovers. Edge
    triggered, so a healthy server stays silent, with a restatement every 20 degraded
    sweeps so a long outage does not look like recovery once the first line scrolls away.
    The pre-existing per-player `LogWarning` is not this signal: it fires once per player
    per sweep, states no ratio, and sits at warning level among routine noise.
  - `SaveAllAsync` no longer returns early on an empty sweep. "Nobody was online" and
    "everybody failed" are different facts, and letting a zero-player sweep reach
    `EvaluateSweepHealth` keeps one place deciding what a sweep meant — a second zero-check
    upstream would shadow that guard, and a shadowed guard is one no test can hold.
- **Every `GAMESERVER_*` name `Program.cs` reads is now declared as a constant
  (`GameServer/ServerEnv.cs`), and a second gate reads the Agones fleet manifests**
  (`GameServer.Tests/Deploy/FleetEnvPassthroughTests.cs`). Closes #400 and part 2 of #404.

  The compose gate added in #398 enumerates knobs by reflecting over the assembly's
  `const string` fields. Twenty-five names were read from **inline string literals** inside
  `Program.cs` expressions, so they existed nowhere reflection could reach and were invisible
  to it — which is exactly where the sixth passthrough instance lived
  (`GAMESERVER_MAX_SNAPSHOT_BYTES`, the first of the seven to produce a defect a player could
  see). Declaring them in `ServerEnv` widened the gate's input from 31 names to 56.

  **That immediately exposed a seventh instance**, which is the second time this mechanism
  has found one on the day it was applied: `GAMESERVER_FIELD_DELTA` had been added to
  `gameserver-dotnet` and never to `gameserver-dotnet-map02`, so field-level delta encoding
  was on for the map anyone would test on and off for the other. Two maps replicating
  differently from one `.env`, for as long as the knob had existed.

  Not every widened name was swept into the manifests. Fifteen were missing from compose and
  **eight** were added; the other seven are excluded **by name, with a reason**, because
  forwarding them would be inert or actively wrong — see `Excluded` in
  `ComposeEnvPassthroughTests`. The seven divide into Agones-only knobs (compose runs no
  sidecar), values compose's own pinned settings make unreachable (`GAMESERVER_TICK_RATE`
  cannot take effect while the `SIM_*` rates are always set), per-map dimensions, and
  `GAMESERVER_MIGRATE_ONLY` — a one-shot invocation mode that would stop every server in the
  stack from serving if a shared `.env` set it.

  The fleet gate covers **three** manifests, not the one #400 names: `50-fleet-map.yaml`, its
  dev sibling `agones/fleet-map-dotnet-dev.yaml`, and `60-fleet-dungeon.yaml`. Each declares
  its own `env:` list and inherits nothing, which is the same property that produced both
  map02 divergences. Its exclusions are keyed **per fleet**, because
  `GAMESERVER_JOIN_DEADLINE_SECONDS` is meaningless on a map fleet and required on the
  dungeon one — the only fleet that runs `GAMESERVER_MODE: dungeon`, and the one it had never
  been passed to — while `GAMESERVER_MAP_ID` is the reverse. A single global exclusion would
  have excused the one deployment where each knob does something.

  Both gates now take their knob list from one `DeclaredKnobs` helper. Two gates with two
  definitions of "covered" drift invisibly: the one that still knows about a knob keeps
  passing while the one that forgot it stops checking, and nothing compares them.

  The fleet reader is scoped to the container's `env:` list rather than scanning for
  `- name:`. These manifests put `- name:` entries under `ports:`, `imagePullSecrets:`,
  `containers:`, `volumeMounts:` and `volumes:`, several at the **same indentation** as an env
  entry, so a naive scan reports names nobody declared and goes green on a fleet whose env
  list is empty as long as it has ports. A test asserts the decoys are not counted, and
  another asserts a **prefix fragment** does not satisfy the gate for the names it names —
  `GAMESERVER_IMPORTANCE_W_` appeared in `50-fleet-map.yaml` as exactly that, which is the
  concealment that hid that family through three incidents.


### Fixed

- **`snapshot_bytes` climbed at ~16.4 KB/s on a server with `players_online: 0`** (#401), twenty
  minutes after the last client was killed and far outside the 30 s reconnect hold.

  Not a leaked connection. **Nothing was being sent at all** — the counters were replaying one
  old tick. Every per-tick snapshot delta (`_snapshotBytesDelta`,
  `_snapshotEntitiesGatheredDelta`, `_snapshotAnchorMissingDelta`, the coalesced, frames-written,
  shed, removals-deferred and schedule deltas) was reset **inside** `if (_viewerCount > 0)` in
  `TickLoop`, while the `RecordSnapshot*` calls at the bottom of the tick ran unconditionally. On a
  world tick with no viewers each delta therefore kept the value the last tick *with* a viewer had
  left in it, and was recorded again, 15 times a second, forever.

  This is the same range of lines as the earlier gather-counter defect, failing at the other end:
  that fix moved the resets *into* the guard to get them ahead of the gather. They are now
  unconditional, before the gather and outside the guard — a world tick with no viewers records a
  zero, because zero is what happened.

  Observed on the live stack, `map_01`: `players_online: 0`, **no established socket on the game
  port** (`/proc/net/tcp` showed only the listener), and the climb bit-exact at **+1140
  `snapshot_bytes` and +279 `snapshot_entities_gathered` per world tick** across three samples —
  real traffic varies per tick, a constant increment is a replayed value. `snapshots_sent` stayed
  frozen at 150008 throughout, because `_snapshotsThisTick` is the one delta reset at the top of the
  tick rather than inside the guard; that disagreement between two counters recorded three lines
  apart is what located it. Control arm: `map_02`, same build, same 9 bots and ~250 enemies, which
  had never carried a client, read **0** for both.

### Added

- **`connections` on `/status` and `gameserver_connections` on `/metrics`** — the number of
  connections registered on this server, which is the set the snapshot broadcast iterates and
  therefore what snapshot bandwidth is paid per.

  Deliberately **not** derived from `players_online`: that is an independently balanced counter, so
  the two disagreeing is the only local evidence that one of them is wrong. `connections >
  players_online` means connections are outliving their players and the server is gathering,
  encoding and writing for sockets nobody owns; `connections < players_online` means the join/leave
  balance has drifted, and `players_online` is what capacity and allocation decisions read.

  Added because its absence cost the whole of #401: with `players_online` alone, distinguishing "a
  connection is leaking" from "the counters are lying" needed three 30 s samples, a read of the
  broadcast source and a socket table pulled out of the container. `docs/METRICS.md` documents how
  to read the pair.

- **Enemies visibly disappeared and reappeared while the player moved.** `GAMESERVER_MAX_SNAPSHOT_BYTES`
  was not in either compose service's `environment:` block, so the server always took its
  built-in **8192** and `.env` could not change it.

  That default is no longer compatible with the enemy population this server now ships.
  A single observer's area of interest carries up to **316 entities** at the default
  `30 + 25/player`, which is **~26 bytes per entity** inside 8192 — right at the edge, so
  keyframes were being truncated continuously.

  A truncated keyframe is not a partial update. `SnapshotMerger` **clears its entity set on
  a full snapshot**, so every entity the budget dropped vanished from the client's world and
  was re-introduced by a following delta. `SnapshotDeltaState` documents this as the
  accepted cost of a hard byte cap — the client is never told anything false — but at this
  population it fires on every keyframe, roughly every two seconds, which reads as the whole
  crowd blinking out and back.

  Measured on the live stack, 2 clients and 9 bots at ~300 entities:
  `snapshot_entities_shed` **11,827 → 0** with the budget at 32768, at an unchanged
  `snapshot_max_gather` of 316.

  `GAMESERVER_KEYFRAME_INTERVAL` is passed through in the same change, because it is the
  other half of the same lever and was missing for the same reason.

  **The two defaults are still inconsistent** and that is not fixed here: the shipped
  snapshot budget cannot carry a keyframe at the shipped enemy population. Raising one or
  lowering the other is a product decision with a bandwidth cost either way, so it is filed
  rather than decided in a passthrough fix.

### Added

- **`backend/docs/MEASUREMENT.md`** and the **`verify-a-result` skill** — the measurement and
  verification discipline this project has paid for, written down.

  Every expensive defect here had one shape: it produced **a plausible number instead of an
  error**. The document is not general advice; every entry is an incident that happened, with
  its cost, and most happened more than once — an empty CI result read as green and a broken
  build declared ready to merge; three gather counters reading zero for two days while 15MB of
  snapshots went out; a reflection guard that queried public constructors while the bug was a
  private one, validated by a mutation drawn from the same wrong assumption; a `-73%`
  improvement that was a cross-build artefact; environment variables set in `.env` that never
  reached a container, three times.

  `backend/TEAM.md` now carries the short form as a mandatory standard and links both.
- **A test that fails when a `GAMESERVER_*` knob is not plumbed into both compose
  services** — `GameServer.Tests/Deploy/ComposeEnvPassthroughTests.cs`.

  A knob is two things: the constant the server parses, and a line in each service's
  `environment:` block. Docker forwards nothing a service did not declare, so a knob with
  only the first half is documented, strictly parsed, settable in `deploy/.env` and
  **silently ignored** — the server runs its compiled default and `/status` reports that
  default truthfully. The strict parser cannot help, because it never sees a value to
  refuse, and there is no log line, counter or wire field that differs.

  That had happened three times, each caught by hand after the fact, and each file carries
  a comment telling the next person to keep the list in step. **On its first run the gate
  found a fourth nobody had noticed**: `GAMESERVER_BOT_HP`, `_ATTACK`, `_DEFENSE` and
  `_SPEED` reached *neither* service and had not since they were added. Fixed in the same
  change.

  Both services, because `gameserver-dotnet-map02` declares its own block and inherits
  nothing — a one-service fix leaves the two maps reading the same `.env` differently,
  which is harder to find than the original gap.

  **It is a test rather than a CI job**, deliberately: it runs on every `dotnet test` and
  fails for the person who just added the knob, who is the one who can fix it in one line.
  A CI job reports the same thing after a push, to a pipeline that is per-module and might
  not even run for a gameserver change. The cost is that the test project reads two files
  outside its own directory; it resolves them by walking up from the test assembly, the
  same way `GoldenVectors` already does, and **throws naming the path** if they are not
  there. It never skips: those files are committed to this repository, so their absence is
  this test being broken, not an environment that cannot run it.

  **It cannot pass vacuously.** The declared set comes from reflection over the assembly,
  and `DeclaredEnvNames_IsNotEmpty_AndStillFindsEveryKnownSettingsType` fails if that set
  is empty or has lost any of three sentinels from three different settings types. This is
  the load-bearing assertion: mutation-verified, a build where the reflection matches
  nothing leaves both gate arms **passing** and only that test red. The compose reader
  likewise throws rather than returning an empty or partial answer — missing service,
  missing `environment:` block, block parsed as empty, and list form each raise a distinct
  message, and the test asserts the *distinguishing* phrase for each. A looser expectation
  let a mutation survive by reporting the wrong cause.

  **Scope, stated because a partial gate that reads as a total one is worse than none.** It
  covers the 27 names declared as `const string`. It does not cover the 25 read from inline
  literals, nor names built by concatenation — `GAMESERVER_IMPORTANCE_W_*` is assembled
  from a prefix and four suffixes and exists nowhere as a whole string, so **this gate would
  not have caught the first of the three incidents**. It does not read the k8s manifests,
  which have the same shape of gap. Declaring a knob's name as a constant is what brings it
  under the gate.

  Exclusions are an explicit `name -> reason` dictionary, empty today, validated so a stale
  entry for a renamed knob fails instead of quietly widening the hole. Not a name pattern:
  a pattern excludes knobs nobody considered.

- **`GAMESERVER_IMPORTANCE_W_{DISTANCE,CHANGE,TYPE,COMBAT}` are now `const string`** in
  `ImportanceSettings`, which brings them under the gate above.

  They were assembled from a prefix and a suffix at each call site, so they existed nowhere
  as a whole string and neither reflection nor a grep could enumerate them — which is why
  that family, the **first** of the passthrough incidents, was the one the gate admitted it
  could not see. `EnvVar + "_W_DISTANCE"` is a compile-time constant expression, so each is
  a real literal in the assembly and the concatenation is now a readability device rather
  than a runtime one.

  **It found a fifth instance immediately, and it is the half-fix case:** all four had been
  added to `gameserver-dotnet` when the gap was first fixed and **never** to
  `gameserver-dotnet-map02`. So for as long as they have existed, setting
  `GAMESERVER_IMPORTANCE_W_TYPE` in `.env` changed map_01's replication policy and silently
  left map_02 on the profile's own weights — two maps running different policies from one
  file, which is harder to find than the original gap because the knob demonstrably works,
  just not everywhere.

  The seven **refused** `_W_` factors (`PARTY`, `PVP`, `BOSS`, …) stay assembled from
  suffixes on purpose and are commented as such: the server exits 2 when one is set, so a
  constant would have the gate demand them in compose — exactly backwards.

  Guarded by a fourth sentinel in the gate. Mutation-verified: rewriting
  `EnvWeightDistance` as a *runtime* concatenation leaves both gate arms **passing** — the
  whole family silently dropped — and only the sentinel assertion red. That is the precise
  shape that hid this family for three incidents.

### Changed

- `backend/docs/MEASUREMENT.md` section 2 gains **"assert what the failure message says,
  not just that the test went red"**. A diagnostic can survive a mutation by naming the
  *wrong* reason, which is worse than one that fails: the compose reader's parser test
  asserted the substring `"environment"`, and deleting the missing-block throw left it green
  while the empty-block throw reported "has an `environment:` block this reader parsed as
  empty" for a service that had no such block at all. The substring matched; the sentence
  was false. Found only because the mutation pass read the message rather than the
  red/green.


### Fixed

- **The four combat variables from #396 were not passed to the containers either.** Added to
  both `gameserver-dotnet` and `gameserver-dotnet-map02`: `GAMESERVER_ENEMY_ATTACKS`,
  `GAMESERVER_ENEMY_ATTACKERS_PER_TARGET`, `GAMESERVER_ENEMY_ATTACK_INTERVAL`,
  `GAMESERVER_PLAYER_RESPAWN`.

  This is the same omission #395 fixed one change earlier, and it recurred immediately —
  which says the comment added there is not enough on its own. Adding a strictly-parsed knob
  is two edits, not one, and nothing links them: the server compiles and runs perfectly with
  a variable the operator can never set, and `/status` reports a default nobody chose.

  The defaults meant the feature still worked (`AttacksByDefault = true`), so nothing looked
  broken — the knobs were simply inert. That is the whole difficulty: a passthrough gap is
  invisible until someone sets a value and reads it back.

### Fixed

- **The enemy-AI and bot environment variables were not passed to the container.** Compose's
  `environment:` block is the whole list — a variable absent from it is not forwarded however
  carefully it is set in `.env` or the shell. The server then silently takes its built-in
  default and `/status` reports a configuration nobody chose.

  Found by setting `GAMESERVER_ENEMY_MAX_PER_PLAYER=25` in `.env`, restarting, and reading
  `/status` back: it still said `max=30+45/player`. Both `gameserver-dotnet` and
  `gameserver-dotnet-map02` are fixed; **map_02 declares its own `environment:` block and
  inherits nothing**, so omitting it there would have recreated the same trap on one service.

  This has happened on this project before, with `GAMESERVER_IMPORTANCE_W_*` — an entire
  measurement arm ran against defaults while the operator believed the weights applied. The
  comment now says so next to the list, because the failure is invisible from the compose
  file alone.

### Fixed

- **`snapshot_entities_gathered`, `snapshot_max_gather` and `snapshot_anchor_missing` could
  only ever report 0.** All three were accumulated during the gather and then zeroed a few
  lines later by a per-tick reset block that sat *between* the code writing them and the call
  recording them.

  The other deltas in that block are filled by the viewer loop that runs **after** it, so
  their position was correct; these three are filled by the gather, which runs **before** it.
  Grouping them together for tidiness is what broke them. They now reset immediately ahead of
  the gather, and the comment there says why they are not with the others.

  **Found by reading `/status` on a live server** carrying 165 enemies and 3 players: 15MB of
  snapshots sent, `snapshot_bytes` climbing, and every gather counter reading zero.

  **No test caught it, and the tests were not wrong.** They assert at the `Connection`
  boundary — `LastGatherCount`, and the bool `GatherSnapshotView` returns — and that boundary
  was correct throughout. Nothing asserted what reached `GameMetrics`, which is the only place
  an operator can see any of it. The new test drives a real `TickLoop` and asserts on the
  metrics, with a no-viewer control arm so that "the counter moved" cannot be satisfied by a
  counter that moved for an unrelated reason. Mutation-verified: restoring the original
  ordering fails it and leaves the control green.

  The irony is the point. A counter whose failure mode is a healthy-looking zero is precisely
  what `snapshot_anchor_missing` was added to expose, and it had that failure itself.

### Added

- **Enemies fight back, and a player can survive being surrounded by three hundred of
  them.** Enemy-side combat existed nowhere in the codebase: enemies chased the nearest
  live player, stopped at `ContactRange` and stood there while players hit them. They now
  attack, on a server-authoritative schedule, with a cap that decides whether a crowd is a
  fight or a death screen.

  **No combat is implemented in the AI.** `EnemyAttackSystem` decides *which* enemies swing
  and *at whom*; the decision becomes an ordinary `InputData` carrying an attack target,
  pushed through `EcsWorld.PushInput` and resolved by `InputHandler` on the next tick —
  the same route `BotBrainSystem` takes and for the same stated reason. So the damage, the
  range and cooldown validation, the `Damage` and `Death` game events, the `Attacking`
  action, the `/status` attack counters, the death callback and the Nakama kill reward are
  all the one combat path this server has, and `CombatLogic.CalculateDamage` is reached by
  exactly the route a player's attack reaches it. A second damage formula here would be a
  server that disagreed with the client compiling the first (ADR-10).

  **The constraint, and why it is not a smaller number.** 327 enemies attacking is an
  instant delete, and lowering `GAMESERVER_ENEMY_ATTACK` does not bound it:
  `CombatLogic.CalculateDamage` floors at `GameConstants.MinDamage`, so three hundred
  enemies deal at least three hundred damage per round however weak each one is. A
  per-enemy cooldown does not bound it either — three hundred enemies each respecting the
  same 500ms cooldown still deliver three hundred hits every 500ms. The bound is therefore
  expressed on the **target**: at most `GAMESERVER_ENEMY_ATTACKERS_PER_TARGET` (3) attacks
  land on one player per `GAMESERVER_ENEMY_ATTACK_INTERVAL` (0.5s), whatever the
  population.

  **The arithmetic, at the defaults and against a default player** (HP 100, defense 5,
  enemy attack 5): damage per hit is `max(1, 5 - 5) = 1`, so the worst case is 3 damage per
  0.5s window = **6 damage/second**, and a player surrounded on every side survives
  **16.7 seconds** — the same 16.7 seconds whether three enemies are on them or three
  hundred. Rounded to whole world ticks the window is really 8/15 = 0.533s, so the measured
  worst case is 5.63/second and 17.8 seconds. `EnemyAiSettings.WorstCaseDamagePerSecond`
  computes it, and a table test pins it for five settings including
  `GAMESERVER_ENEMY_ATTACK=20` (90/second, 1.1s to die).

  **The window is counted in WORLD ticks**, derived the way `SimulationRates.RunsOn`
  derives its own schedule (`(baseTick - 1) / worldEvery`). Counting base ticks would make
  a 60Hz server four times deadlier than a 15Hz one on identical settings; getting the
  `- 1` wrong puts the uniform and multi-rate timelines a whole window out of phase, which
  is invisible on either one alone. Both are asserted.

  **A fourth and fifth phase in `EnemyAiPhase`.** A previous change considered a fourth and
  declined — but that was about a "centre-zone damage" step the old comments claimed and no
  code implemented: deleting a phantom, not refusing a real one. The enum's ordering
  argument does not forbid an attack step, it *places* it: range is measured against a
  position, so the decision runs after `Move`, and it runs before `Reap` for the reason
  `Reap` already gives — reaping never runs before the thing that kills. Order is now
  Spawn, Move, Attack, Respawn, Reap.

  **New configuration** (strict-parse, unrecognised values exit 2, same rule as
  `GAMESERVER_FIELD_DELTA`): `GAMESERVER_ENEMY_ATTACKS`,
  `GAMESERVER_ENEMY_ATTACKERS_PER_TARGET`, `GAMESERVER_ENEMY_ATTACK_INTERVAL`,
  `GAMESERVER_PLAYER_RESPAWN`. `/status` gains `enemy_attacks_decided`,
  `enemy_attacks_throttled` and `player_respawns`, and `enemy_ai` renders the combat
  tuning. `enemy_attacks_throttled` is the load-bearing one: "enemies are attacking and the
  cap is holding" and "enemies are not attacking" are indistinguishable from an HP bar and
  from every other field, and differ in exactly that counter.

  **Known residue, stated rather than hidden.** An enemy that decides to attack a player
  another enemy kills in the same batch has its input refused on arrival, which is counted
  as an input rejection against an id of the form `enemy-N` and feeds the anomaly tracker —
  bots already do this, it is bounded by the cap, and the gap between
  `enemy_attacks_decided` and `attacks_accepted` is where it is visible. Which `N` enemies
  of a crowd spend the budget is archetype order, so it is the same ones each window;
  damage is identical either way.

- **Player death has a defined end** (`GAMESERVER_PLAYER_RESPAWN`, on by default). Enemy
  attacks make a player's HP reaching 0 reachable in normal play for the first time, and
  what this codebase did at that point was not a design, it was an absence: nothing reaps a
  dead player (`EnemyReapSystem` queries the enemy archetype only), `InputHandler` refuses
  every input from it for the life of the process, the enemy AI stops counting it as
  somebody to fight, and `AsyncSaver` persists `hp = 0` — which `PlayerSpawn.Resolve`
  restores verbatim on the next join, on any server, because `player_states` has no `dead`
  column. `docs/DESIGN.md` has carried that as a known gap since 2026-08. Shipping enemy
  attacks without addressing it would have made a permanently dead character reachable from
  a demo.

  **The smallest correct behaviour, not a death system.** `PlayerRespawnSystem` returns a
  dead player to the map's spawn point with its own `MaxHp` on the next world tick — so the
  player is dead for at most one world tick, long enough for the `Death` event and the
  `Dead` action to be sampled by a snapshot, which is what keeps the death observable. No
  death screen, no timed respawn, no corpse, no penalty, no schema change. A timed respawn
  needs a per-entity tick to count down to, which is a component field and a wire
  consideration, and is deliberately left out. It restores the entity's own maximum rather
  than `ServerDefaults.DefaultPlayerHp`, so a character whose maximum is not the default is
  not silently re-statted by dying.

  It covers **every** cause of death, not only enemies — it asks the world who is dead
  rather than being told by whatever killed them. That includes synthetic players, which
  matters more than it sounds: a dead bot never acts again for the life of the process, so
  a demo would otherwise drain its own crowd while `bots_alive` still reported the full
  count. `BotPlayerTests.BotsUnderAttackAreRespawnedRatherThanDrainingAway` asserts both
  arms of that.

- **Enemies chase players, and the fight scales with the crowd** — the enemy AI is now a
  fight rather than a conveyor belt, and every number in it is set by environment variable.

  **What was wrong.** `EnemySpawner` spawned on a ring of radius 13 about the world origin,
  walked every enemy to the centre, and despawned it on arrival. There was **no player
  targeting anywhere in it** — players were incidental to a stream of mobs crossing the
  middle of the map — and the cap of 30 was the whole world's budget however many players
  shared it, so every player who joined made the fight thinner. The owner's report after
  playing the DOTS sample ("a player hitting a few enemies that trickle into the middle")
  is a precise description of those four facts.

  **What it does now.** `EnemyMoveSystem` steps each enemy toward the **nearest live
  player**; `EnemySpawnSystem` anchors each spawn on a **randomly chosen live player** at
  `GAMESERVER_ENEMY_SPAWN_DISTANCE`, rejecting a placement that lands within
  `GAMESERVER_ENEMY_MIN_SPAWN_DISTANCE` of any player (6 samples, then the last candidate
  anyway — a wave that silently thins as the crowd tightens is the old problem wearing a
  safety check as a costume); and the population and wave size are
  `base + perPlayer × livePlayers`. `EnemyReapSystem` despawns on **death**, and at the
  centre only when there is nothing to chase.

  **The defaults are today's behaviour at zero players and an improvement at one or more.**
  This is the shape of the whole change: `30 + 45/player` and `2 + 6/player` are exactly
  the pre-change `30` and `2` on an empty server, an enemy with no player to chase falls
  back to the pre-change walk-to-origin step bit for bit, and the centre despawn is
  unchanged on that path. So `EnemyAiCharacterizationTests` — 16 assertions written before
  the system split and never edited since — **still passes unmodified**, and the new
  behaviour is confined to the worlds where the old AI and the new one genuinely differ:
  the ones with players in them. A solo player now fights in a 75-enemy world and a
  four-player group in a 210-enemy one.

  **Tuning (`GAMESERVER_ENEMY_*`, 13 knobs), strictly parsed.** Max, per-player max, wave
  size, per-player wave size, wave interval, spawn distance, minimum separation, contact
  range, HP, attack, defense, speed, and `GAMESERVER_ENEMY_CHASE` to restore the old AI in
  full as a control arm. Every one follows the `GAMESERVER_FIELD_DELTA` rule rather than
  the cheap `TryParse ? value : default` idiom: an unparseable, out-of-range or
  unrecognised value **exits 2 with a named reason**. These knobs decide how many entities
  exist and where they go, so a typo that silently ran a fleet at the default is a fight
  nobody configured, and no counter, log line or wire field would report it.
  `GAMESERVER_ENEMY_MIN_SPAWN_DISTANCE >= GAMESERVER_ENEMY_SPAWN_DISTANCE` is refused as a
  pair, because at or above it every candidate placement — including the one it was
  measured from — is rejected, and the knob set to keep enemies off players would instead
  have disabled the check that does.

  **No allocation in the tick loop.** `PlayerTargetBuffer` holds the handle and position
  arrays for the life of the process and is refilled, never reallocated, in steady state;
  the nearest-player search is a linear scan rather than a spatial-grid query, because a
  query object is an allocation per enemy per tick and the scan is `enemies × players` of
  float comparisons already in cache. Each system owns its buffer as a
  `[SimulationScratch]` field and refills it per run rather than caching across ticks — a
  cross-tick cache would be simulation state in a class (ADR-12), and it would save one
  archetype query per world tick. Guarded by
  `EnemyBattleRoyaleTests.SteadyStateChaseDoesNotAllocatePerTick`, measured at a saturated
  population with 8 players online.

  `EnemyAiSchedule` ordering (Spawn=0, Move=1, Reap=2) is unchanged, and still correct for
  the reason the enum documents: "arrived" is a fact produced by Move earlier in the same
  tick, so Reap must not run before it.

- **Synthetic players (`GAMESERVER_BOTS`, default OFF)** — bots that move and fight, so a
  map with three real clients still reads as a crowd.

  A battle royale is a crowd of *players* as much as of enemies, and this project can put
  three real clients on a map. `BotPlayerSpawner` creates N player-type entities scattered
  over a configurable disc; each one seeks the nearest enemy inside
  `GAMESERVER_BOT_ENGAGE_RANGE`, closes, and attacks, or wanders when there is nothing to
  fight. Enemies chase them, clients render them with no client change, and a real player
  can attack them.

  **Bots drive the real input path.** The brain emits an `InputData` and pushes it through
  `EcsWorld.PushInput` with a null ingress — the door that method already documents for
  "callers that have no connection (tests, benches, scaffolding)". The ordinary
  `InputHandler` then validates and applies it: real movement integration, real map
  clamping, real `CombatLogic` validation, cooldowns, damage, death and kill events.
  **No combat logic is duplicated**, which is deliberate — a second damage path that
  drifted from the first would surface as bots doing things players cannot. The decision
  is made inside the world write scope and the input is pushed after it closes, because
  `PushInput` takes the read lock and the world's lock is not recursive; the resulting
  one-tick delay is exactly the delay a real client has.

  **`EntityTags.Bot` and `PersistablePlayerStates()`.** A bot is a player in the archetype
  on purpose, so every default treats it as one — right for AOI, snapshots, rendering and
  the enemy AI, and **catastrophic for the save sweep**, which writes a row per player
  entity keyed by id and reports success. `AsyncSaver.SaveAllAsync` now reads
  `PersistablePlayerStates()`, which excludes bots **by archetype tag, never by id
  prefix**: a prefix convention is enforced by nothing and fails silently, in the
  database, the first time a bot is named differently or a real user id collides with it.

  **Why not `LoadTestSpawner`.** It was read first and is unsuitable for three structural
  reasons. It spawns `Type = "mob"` entities tagged `EnemyAi`, so they would be chased and
  reaped by the enemy systems and counted in `enemies_alive`; it is **mutually exclusive**
  with the enemy spawner in the composition root, so turning it on turns the fight off;
  and its motion is a rigid rotation about the world origin at fixed radius, which is
  precisely the everything-at-(0,0) shape this work removes. It is a bandwidth load
  generator and a good one — worst-case delta pressure, every entity dirty every tick —
  and bending it into a player simulator would have cost more than the new file and left
  the load-test tool worse.

  `CompositeSimulationPhase` lets the enemy and bot phases run together;
  `ServerOptions.SimulationPhaseFactory` produces one phase, and widening that contract
  was rejected in favour of composing on the content side, where `ISimulationPhase` says
  knowledge of the game belongs. Order is load-bearing: enemies first, so the bot brain
  aims at this tick's world.

  **Operational note, logged as a startup warning.** Bots are players to the enemy
  spawner, so they buy population: `GAMESERVER_BOTS=24` at the default allowance is a
  1110-enemy world before a real client connects. The server computes that number at
  startup rather than leaving it to be found in a snapshot size.

- **`bots` and `bots_alive` on `/status`** — the synthetic-player configuration in force
  and the live count.

  Published because a bot is indistinguishable from a player in every other field on the
  endpoint and on the wire. That is what makes them useful and it is also the trap: a
  reader seeing a busy map and `players_online: 3` concludes the counter is broken. These
  two fields are the line that says it is not, and the only signal that a server holds
  entities which will never be persisted.

### Fixed

- **`enemy_ai_max_now` counted connections, not player entities** — found by running a
  probe server rather than by a test.

  The field was derived from `players_online`. The enemy cap scales on player *entities*,
  and bots are entities without connections, so a server with 24 bots and nobody logged in
  published a cap of **30 while actually running 1110** — wrong by a factor of 37, on the
  endpoint that exists so an operator can ask a pod what it is doing. It is now
  `ServerOptions.StatusEnemyCap`, a function of the world. The residual is stated rather
  than papered over: it still counts a dead player awaiting respawn, which the spawner does
  not, so it can read one allowance high during a wipe.

- **`enemy_ai` and `enemy_ai_max_now` on `/status`** — the tuning in force, rendered as one
  line, and the population cap that applies right now.

  Published for the reason `aoi_radius` and `importance_profile` are: deployment-set, not
  on the wire, and two servers running different enemy tuning are indistinguishable from
  any client and from every other field on the endpoint — `enemies_alive` answers "how many
  are there now", which reads the same on a server capped at 30 that has filled and one
  capped at 300 that has not. It also answers a question a manifest cannot: an
  already-allocated Agones GameServer keeps the environment it was created with, so a fleet
  update changes the manifest and not the pod. `enemy_ai_max_now` is derived from
  `players_online` (connections) while the spawner counts live player entities, so it reads
  slightly high during a wipe; that is documented on the field rather than smoothed over.

- **`snapshot_entities_gathered` and `snapshot_max_gather`** — what the server considered
  in-interest per viewer, on `/status` and as `gameserver.snapshots.entities_gathered`
  (Cuvara/Netcode#161).

  The server half of a pair. The client now reports the entities it merged; this reports the
  entities the gather found, **before** the byte budget or the replication schedule withheld
  anything. Server gathered 8 and client merged 1 localises a loss to encode/decode; both
  reading 1 means the area of interest genuinely contained one. Neither number alone
  supports either conclusion, which is why "the wire is delivering nine" was an inference on
  both sides at once and cost a day on Cuvara/IndieRPGMMOAdventure#126.

  The maximum is kept alongside the total because an **average hides the case that matters**:
  one client with an empty view among many full ones is exactly the shape an anchor or
  interest defect makes, and it averages away to nothing.

  A skipped gather (#385) leaves the count at zero rather than holding the last good value —
  a count that keeps reporting the previous number reads as a healthy view during precisely
  the failure it exists to reveal.
### Changed

- **ADR-27 decision 8 re-decided (#372): `GAMESERVER_REPLICATION_SCHEDULE` stays OFF by
  default — but on different grounds, because the original ones are now false.**

  The decision text claimed the features "buy nothing on the only population this project has
  ever measured" and that field-level delta was "an estimated 44%, unmeasured". Both have
  been overtaken:

  - "They buy nothing" was measured on a build where the schedule deferred the observer's own
    reconciliation anchor and the client manufactured an interpolation sample for every
    omitted entity (#370, Cuvara/Netcode#153). With those fixed, `tiered` saves something
    real.
  - Field-level delta is built and measured at a controlled **32.2%**, not 44% — and tiering's
    **marginal** contribution on top of it is **12.5%**, not the 37% it showed against a
    baseline without field delta.

  The decision survives because the cost side moved further than the saving side. #371
  resolved the unexplained 3.9% enemy frozen-frame baseline this was waiting on: it is
  **spawn churn, not replication** (38.16% of frames in an entity's first 0.25s against 0.42%
  once established). 12.5% does not justify a default that withholds state when a deployment
  that wants it sets one environment variable, and three players and five mobs remains a
  shape rather than a population — a realistic measurement is still blocked on ADR-7.

  The superseded rationale is quoted in place rather than deleted, because it is cited
  elsewhere and a silently rewritten reason is unfalsifiable.

### Fixed

- **A connection whose own entity cannot be resolved is now skipped and counted, instead of
  being sent a snapshot centred on the world origin** (#385).

  `Connection.GatherSnapshotView` discarded the result of `WorldReader.TryGetSnapshotAnchor`.
  On failure that leaves `anchor` at `default(Vec2)` — `(0, 0)` — and the connection's entire
  area of interest was then centred there.

  The origin is the worst possible place for that to happen: enemies spawn on a ring of
  radius 13 about it and walk inward, so it is the single most populated point on a
  1000x1000 map. The affected connection therefore received a **busy, plausible** world —
  six mobs animating correctly, snapshots at full rate, `snapshot_entities_shed` at zero —
  in which the only thing wrong was that none of it was near the player. Nothing on either
  side reported anything.

  The gather now returns `false` and stages nothing, before the buffer swap, so the write
  task is undisturbed and the next tick retries. The condition is logged once per connection
  (the gather runs at tick rate) and counted in **`snapshot_anchor_missing`**, new on
  `/status` and as `gameserver.snapshots.anchor_missing`.

  **The other `Try*` call sites in this path were audited and are correct**: in
  `InputHandler`, `AsyncSaver`, `ConnectionManager` and `SnapshotDeltaState` a null or zero
  default genuinely means "not found", and each caller handles it. This one was the only
  site where the default was both meaningful and wrong.


### Measured

- **The enemy frozen-frame baseline is fully partitioned: churn is all of it** —
  `backend/docs/BENCHMARK.md` Part XIX (§55–58), closing #371.

  119 enemy report windows, **333,587 enemy frames**, fresh device ids with the observer
  inside the enemy disc (median distance 10.8):

  | class | frozen FRESH (first 0.25s) | frozen STEADY |
  |---|---|---|
  | local player | 0.00% | **0.02%** |
  | remote player | 16.67% | **0.56%** |
  | enemy | **38.16%** | **0.42%** |

  - **Enemy steady-state (0.42%) is indistinguishable from a remote player's (0.56%).** The
    second steady-state source that would have been the interesting outcome does not exist;
    established mobs are as smooth as any other remote entity.
  - The magnitude closes three ways: fresh share predicted 5.95% vs observed 6.48%; overall
    predicted 2.86% vs observed median 2.40%; implied hold **95–120ms**, i.e. 1.4–1.8 send
    intervals — **not** the ~164ms Part XVII inferred without a fresh/steady split.
  - Part XVII's 3.9% is superseded, not contradicted: it was measured without recording
    observer position, which turned out to be the variable that mattered most.
  - **Protocol change, and it was a prerequisite.** Enemies are origin-anchored (ring of
    radius 13 about (0,0)) while AOI is 50 about the player, so an observer beyond ~63 units
    correctly sees none and the probe prints no enemy rows at all — indistinguishable from
    an instrument fault. Player position is persisted, so replayed device ids drift out and
    never return; three test clients measured 215 units out. Every enemy-related measurement
    now uses a fresh device id per run with observer distance logged (Cuvara/Netcode#162).


### Measured

- **Field-level delta saves 32.2%, not the 73% that was circulating** —
  `backend/docs/BENCHMARK.md` Part XVIII (§52–54), the first measurement of the feature
  against a control rather than against a different build.

  Three arms, `develop@4866a89`, three clients, ~116s each, only the named setting moved:
  field-delta off 3.188 KB/s → on **2.160** (−32.2%) → on + tiered **1.889** (−40.7%).

  - 32.2% sits under the 43.4% ceiling Part XV establishes, which is what a believable
    number looks like. Roughly 40 of the earlier 73 points came from something else that
    moved between two builds; Part XVIII establishes only that it was not this feature.
  - **Tiering's marginal contribution is 12.5%**, not the 37% measured on the old wire nor
    the 23% measured against the cross-build baseline. Both were taken against a baseline
    field-delta has since moved. A saving quoted against a moving baseline is not a saving.
  - The first attempt at the control arm produced bytes **identical** to the treatment arm:
    `/status` reported `field_delta = True` while `.env` said `off`, because the deploy
    directory in use had a `docker-compose.yml` predating the variable and compose passes
    only what it lists. Caught by reading the flag back off the running server. Same shape
    as the `GAMESERVER_IMPORTANCE_W_*` gap in Part XVI.
  - Part XVI's `11.14 KB/s` control rows are now marked as old-wire, so they are not read as
    the baseline Part XVIII measures against.


### Added

- **`GAMESERVER_FIELD_DELTA` (`--field-delta`), a kill switch for field-level delta
  encoding.** Defaults to on; nothing changes for anyone who does not set it.

  Field-delta is otherwise enabled per connection purely by protocol version match, and the
  server refuses a peer whose version is not an exact match — so **the control arm required
  a client the server will not admit**, and every bandwidth figure for the feature was a
  before/after across two builds. A measured 11.14 → 3.02 KB/s (−73%) sat 30 points above
  the 43.4% ceiling `UnchangedFieldBytesBench` establishes for it, with no way to find out
  why. That is what this switch is for (#381).

  Turning it off emits valid protocol-2 frames: `changed_fields == 0` is specified to mean
  "every field present", which is exactly what a sender without the feature produces. So a
  v2 client needs no knowledge of the setting and **one client measures both arms minutes
  apart**, in one build.

  - Parsed strictly (`on/true/1/yes` | `off/false/0/no`), and an unrecognised value **exits
    2** rather than defaulting. The repo's usual `Env("X") != "false"` idiom reads every
    typo as ON: an operator writing `GAMESERVER_FIELD_DELTA=off` would get the feature they
    were disabling, and the control they then measured would be the same arm twice. For a
    toggle whose only purpose is an honest control, that failure mode is the whole risk.
  - Reported in the boot banner and as `field_delta` on `/status`, because it says what the
    **server** permits, not what a given connection got — a client on protocol 1 sees whole
    entities regardless.
  - `FieldDeltaToggleTests` runs two arms over the same world: OFF must never emit a
    non-zero mask, ON must emit some, ON must cost fewer bytes, and — the property that
    matters more than the saving — every field ON's mask claims is present must equal what
    OFF sent for the same entity on the same tick. If those can disagree the switch is not a
    control but a second encoder. Verified against a deliberately broken toggle
    (`_fieldDelta = intern`), which fails the OFF arm on 30 of 30 entities.


### Documented

- **The 3.9% enemy frozen-frame baseline (schedule `off`) is spawn/despawn churn, not a
  measurement artefact** — `backend/docs/BENCHMARK.md` Part XVII (§50–51), the gate #371 held
  on #372's ship decision. The instrument-artefact hypothesis (#371 hyp 3) is ruled out from
  the code, not by preference: `EnemyReapSystem` despawns at radius 2.5 while
  `EnemyMoveSystem` stops at radius 0.1 (`distSq <= 0.01f`), enemies move at constant
  `EnemySpeed` with no deceleration, and the tick order is Spawn → Move → Reap — so an enemy
  is destroyed at full speed and the stop branch is unreachable under `EnemyAiTuning` as
  shipped. There are no legitimately-still enemy frames to miscount.
- Churn is established as the driver — enemy lifetime `(SpawnRadius 13 − DespawnRadius 2.5) /
  EnemySpeed 2.5` = 4.2s, spawn rate `2 / 1.5` = 1.33/s → steady alive ≈ 5.6, matching the
  `/status` 4↔6 oscillation — but **the 3.9% is not fully partitioned**. A per-spawn hold of
  one 66.7ms send interval predicts only 1.6%; the measured 3.9% implies a ~164ms hold
  (~2.5 intervals), consistent with a 2–3 sample interpolation buffer but not with the
  single-interval reading. The quantitative `fresh` vs `steady` split is Cuvara/Netcode#157.
- Consequence for #372: the cost side is real rather than artefact, which removes the "cost
  is untrustworthy" caveat, and does not move the recommendation (`tiered` stays `off`; the
  cheaper staleness-free levers still dominate).

### Added

- **Field-level delta encoding (protocol version 2, issue #373): 43.4% of entity bytes were
  unchanged fields re-sent on every dirty entity.** The delta encoder was entity-granular: if
  a player moved, all of `hp`, `max_hp`, `speed`, `type`, `facing_brad`, `action`, and
  `action_seq` were re-sent even though they are static 99.7% of the time. `speed` alone was
  5 bytes — a fifth of the mean 25 B/entity payload, written once at spawn and never again.
  - `EntitySnapshot.changed_fields` (proto field 13, `uint32`) carries a per-entity bitmask on
    delta frames: one bit per field (x 0x0001, y 0x0002, hp 0x0004, max_hp 0x0008, type 0x0010,
    speed 0x0020, facing_brad 0x0040, action 0x0080, action_seq 0x0100). Zero means "all fields
    present" — the old protocol rule, so an old receiver reading a zero mask behaves unchanged.
    Non-zero means partial update: the receiver keeps its last value for every unset bit.
  - `SnapshotDeltaState` grows a `FieldDelta` property (set per-connection after the version
    handshake). `Fill()` now takes `fieldDelta`/`hasPrev`/`prev` parameters and, when active,
    writes only the fields that changed. The sizing pass (`EncodeBudgeted`) and
    `MeasureEntity()` use the same parameters so the byte-budget measurement never diverges
    from the emission.
  - `SnapshotMerger` (`Shared.GameLogic`) grows `MergeFieldDelta()`: when a delta entity
    carries a non-zero mask, the merger combines changed fields from the wire with kept fields
    from its last-known state. Zero-mask entities are applied unchanged (old rule preserved).
  - `SnapshotFieldBits` (`Shared.GameLogic.Systems`) defines the bit assignments once; both the
    encoder and the merger read from it so a disagreement is a compile error rather than a
    silent desync.
  - **Protocol version bumped 1 → 2.** A client that advertises version 1 (or unversioned) is
    admitted by the existing version-check rules but does not receive field-level deltas (its
    `FieldDelta = false`). A pre-v2 receiver ignoring `changed_fields` via proto3 unknown-field
    skip would zero every unset field, producing entities at the origin with 0 HP — which is
    exactly the silent failure the version bump exists to prevent.
  - Six new golden vectors in `snapshot_merger.json` prove the merge rule: partial position
    update keeps static fields, partial HP update keeps position, zero mask applies the full
    old rule, and a new entity arriving with a non-zero mask is treated as a full update.

### Fixed
- **`Shared.GameLogic/Systems/SnapshotFieldBits.cs` had no `.cs.meta`, and the generated
  `Wire.cs` was stale.** The package is consumed by the Unity client as an immutable UPM
  dependency, so a source file with no committed `.meta` is not imported at all: every
  server-side build stays green while the client fails to compile against a type that
  plainly exists here — the same failure mode as the 0.2.0 `Content/` regression. Added the
  meta with a fresh, collision-checked GUID (the file is new in `b3b0ca7` and never had one,
  so no existing GUID was available to preserve). Separately, `GameServer/Net/Generated`
  was regenerated from `wire.proto` alongside the Go bindings.
- **Game events were discarded on three ticks in four, and nothing said so.** Input runs on
  the CRITICAL group — every base tick, 60 Hz by default. Snapshots ship on the WORLD group —
  every fourth one, 15 Hz. `TickEventBuffer` was cleared at the top of each base tick, so any
  event produced on a tick that was not also a broadcast tick was thrown away before a
  connection could be handed it. An attack landed, the victim's HP fell, and no damage event
  reached anyone.

  **Every unit test on both sides passed throughout.** The server's suite proved it produced
  the event, the encoder's suite proved it would write one, and the client package's suite
  proved it would decode one. Each half was correct in isolation and the halves were never
  joined; it took the first end-to-end run over a real socket to see it.

  The buffer is now cleared after the gather has staged events on every connection — one
  broadcast interval rather than one tick — including on the path where there are no viewers,
  so a server with nobody connected does not accumulate. `TickEventBroadcastTests` sweeps all
  four phases of the broadcast cycle and fails on three of them if the clear moves back;
  written that way because the first version of it pushed its input before the first tick,
  landed on a broadcast tick by luck, and passed against the bug.

### Added
- **`TickEventBroadcastTests`** — the seam between producing an event and broadcasting one,
  at split rates. A uniform-rate fixture broadcasts every tick and cannot see this class of
  bug at all.

### Added
- **Gameplay v2: an edge-triggered event channel, ability input, and an animation retrigger
  counter.** Three additions to `wire.proto`, all purely additive optional fields with a
  documented "zero means not sent" rule — so `WireProtocol.ProtocolVersion` is deliberately
  **NOT** bumped, which is what that constant's own contract prescribes for this shape of
  change. A peer of the previous version reads every one of them as absent and behaves
  exactly as it did.

  **`SnapshotMessage.events` (field 6) + `GameEvent` + `GameEventType`.** Everything the
  server sent a client until now was level-triggered state, which is the right shape for
  state and the wrong shape for occurrences. "This entity took 12 damage" is not recoverable
  from two HP values a tick apart: a heal and a hit in the same tick net out, a delta may
  omit the entity entirely, and an entity leaving the AOI simply stops reporting. A client
  inferring damage numbers from HP deltas is wrong in exactly the cases a player notices,
  and it is wrong silently. Events ride the snapshot rather than taking a `MsgType` of their
  own, because entity ids are interned per connection and the table resets at every keyframe
  — a separate message would either pay ~17 bytes per participant on the hottest path in
  combat, or resolve handles against a table whose lifetime it does not share, which is a
  race that misattributes damage to the wrong entity. Visibility reuses the AOI decision the
  entity pass already made (`_lastSent`), rather than re-deriving it from positions and
  disagreeing at the edge of the circle; `XpGain`/`LevelUp` are private to their subject.
  Keyframes do **not** replay events: a keyframe restates state because a client may have
  missed a delta, not history.

  **`InputMessage.ability_id` / `ability_target_id` / `aim_x` / `aim_y` (fields 5-8).**
  Abilities are validated in `Shared.GameLogic.Systems.AbilityLogic` and resolved
  server-side. They are NOT predicted — prediction covers movement only, because movement is
  a pure function of input the client already has while an ability outcome depends on
  cooldowns, content and other entities' state. A mispredicted ability presents as a cast
  that plays and then un-happens, which is worse than one that starts a round trip late.

  **`EntitySnapshot.action_seq` (field 12).** `action` is level-triggered and says so at
  length, so two attacks in a row are identical bytes and a renderer driving an animator
  from it plays the swing once. No client-side edge detection fixes that, because the edge
  is genuinely not in the data: only the server knows an action was re-entered. One shared
  rule (`ActionStateLogic.Advance`) is what every writer goes through, so a continuous state
  cannot retrigger a walk cycle per tick and an instantaneous one cannot fail to retrigger.
  The counter wraps skipping zero, and consumers compare by **inequality**, never by
  greater-than.

- **`AbilityDefinition` in the content set.** `ContentDatabase` carries abilities beside
  items; `ContentValidation` refuses id 0 (reserved for "no ability" on the wire), a non-self
  ability with no range, and a ground ability with no radius. The `abilities` key is
  OPTIONAL where `items` is required — every content document written before abilities
  existed has no such key, and requiring it would make this a migration of every content set
  in every environment.

- **Telemetry:** `InputHandler.Abilities` counters on `/status`, seven new
  `InputRejectionReason` values with metric labels and suspicion weights, and
  `Connection.SnapshotEventsDropped` / `TickEventBuffer.Dropped` for the two places events
  can be shed under load.

### Changed
- **Events survive snapshot coalescing.** Coalescing is documented as lossless and for state
  it is — a newer gather already describes everything an unclaimed older one would have.
  Events are the opposite, so they ACCUMULATE on the connection and are drained only when a
  snapshot is actually claimed for encoding. Staging them like state would have dropped a
  damage number every time a connection fell a tick behind, which is exactly the load under
  which a player is most likely to be in combat. Bounded at
  `Connection.MaxStagedEvents`, dropping the oldest.
- **Both byte-identity fixtures rebaselined** for `action_seq`
  (`SnapshotByteIdentityTests`). The evidence is recorded beside the constants: with the one
  line writing the field commented out, the Protobuf digest came back as the previous value
  EXACTLY, so the only bytes this change adds are that field. The JSON fixture moving is the
  point of pinning it separately — when `action_seq` reached the Protobuf writer alone, the
  Protobuf fixture failed and the JSON one PASSED, which looked like good news and was the
  bug.

### Known limitations
- **Ability cooldowns are global, not per-ability.** One slot on `Combat`; a kit needing two
  abilities usable in the same second cannot be expressed. Lifting it is a simulation-state
  change, not a wire change.
- **Ground abilities apply no effect.** They are validated, animated, charged and reported,
  and no area query runs: the only index that answers "everything within radius" is the AOI
  grid, which is not valid during input processing, and an O(all entities) scan per cast
  would be the most expensive thing in the tick. Counted as
  `InputHandler.Abilities.GroundCastsWithoutArea` rather than left to be rediscovered as
  "ground abilities are broken".
- **The replication schedule deferred the observer's own entity, which is the one entity it
  must never defer.** With `GAMESERVER_REPLICATION_SCHEDULE=tiered` and the `balanced`
  profile, self scores 5 (distance 2 + type 3, no HP or action edge to add) and lands in the
  133ms band — so a client predicting at 60Hz reconciled against an anchor arriving at
  7.5Hz. Three clients in a live session reported `lastCorrection` going **0.0041 → 0.3333**
  the moment the schedule was switched on, at fps 170–280 with `clamped=0`, `discarded=0`,
  `resyncs=0`: not framerate, not loss.
  - The rule already existed twice in prose — the priority sort's first comparison ("a stale
    one reads as rubber-banding, the single most-noticed netcode artefact") and ADR-27
    decision 2 ("`Self` stays above both") — and the schedule shipped without it. The two
    halves of one policy disagreed; the byte budget guaranteed self a slot every tick while
    the schedule withheld it.
  - The exemption goes in `DueNow`, not at its two call sites, and both it and the priority
    sort now read one `IsSelf` helper. A third call site cannot miss it, which was the
    failure mode the file's own comment at the budget path warned about.
  - `SelfIsNeverDeferredTests` drives the real input handler and the real AOI gather and
    runs **two arms**, because "self was sent on every world tick" is equally true of a
    schedule that defers nothing: `Off` shows every entity at 200/200, `Tiered` shows self
    at 200/200 and the median other at 100/200. With the exemption removed the same test
    reports self at 100/200 — indistinguishable from any other entity — and fails.
- **The slowest replication band was scheduled past the point the client can interpolate
  through, and the constant that was supposed to prevent it was 3.3x too large.** With self
  fixed the players were smooth and the **mobs** stepped. A mob scores under 3 — distance at
  most 2, no `type` bonus, and `change` only fires on an HP or action edge — so it landed in
  the 266ms band, against a client holding `TargetDelay` 100ms plus `MaxExtrapolation` 50ms.
  Past 150ms the client is not showing slightly old state, it has none.
  - `MaxIntervalMs` was `500`, and the remark justifying it read *"500ms is also the point
    past which the client's 100ms interpolation buffer plus 50ms extrapolation stops
    covering the gap at all"*. 100 + 50 is 150. The ceiling is now
    `ClientInterpolationBudgetMs = 150`, named and derived where it can be grepped, because
    the number it mirrors lives in the other repository and neither build fails when one of
    them moves.
  - `ReplicationSchedule.Tiered` drops to **two** bands (every tick, else 133ms). At a 15Hz
    world rate and a 150ms budget those are the only intervals that fit; a third band needs
    a faster world rate or a client that holds more.
  - Measured live, same three clients: 7.03 KB/s against the control's 11.14 — **37%**,
    where the three-band version bought 50% by exceeding what the client could absorb.
    `snapshot_max_state_age` fell from 12 base ticks (200ms) to 4 (66ms).
  - `ScheduleFitsTheClientBudgetTests` asserts no band exceeds the budget and that no two
    bands round to the same tick count — the latter being ADR-27 decision 4's failure, where
    a band that had silently ceased to exist went on printing in the banner.
  - **`snapshot_max_state_age` counts BASE ticks, not world ticks.** Reading it as world
    ticks overstates staleness 4x; it was first written up here as 800ms when it was 200ms.
  - The three `TicksFor` rows covering 266ms and 500ms were **rewritten, not deleted**: what
    changed is what those inputs mean, and a deleted row is a rule nobody can see was tested.

### Added
- **`UnchangedFieldBytesBench` — 43.4 % of every entity on the wire is fields that did not
  change.** Measured over 35,462 real emissions: 25.25 B per emission, of which **10.96 B**
  is `hp`, `max_hp`, `speed` and `type` re-sent identical to what that connection was last
  told, 99.7 % of the time. `speed` alone is 5 bytes, a fifth of the payload, a float
  written once at spawn and never again.
  - The delta encoder is **entity-granular**: it suppresses an entity only when every
    visible field matches, so a player who merely moved re-sends all four.
  - 25.25 B/emission independently reproduces Part XIII's 24.9 B/entity/snapshot from a
    different instrument, which is what makes the rest of the figure worth reading.
  - **Measures; proposes nothing and changes nothing.** proto3 cannot express "unchanged" —
    an omitted field and a zero one are the same bytes — so field-level delta needs a wire
    change, and that is a decision to take with a number in hand. See BENCHMARK.md Part XV.
- **`ImportanceIntervalBench` now runs the SHIPPED policy, and until it did it disagreed
  with a live sweep by 47 percentage points.** It carried a hand-written interval policy
  that gave a near player interval 1, so on a `cluster` population -- where every entity is
  a near player -- it demoted nothing and reported **0.0%**, while the same server measured
  **-47.3%** end to end. A bench that models a policy nobody runs answers a question nobody
  asked. It now calls `ReplicationImportance.Score` and `ReplicationSchedule.Tiered`, the
  same two types the encoder calls, and the two agree to within 2 points. See BENCHMARK.md
  Part XIV §42.
- **The replication schedule compared milliseconds-converted-to-WORLD-ticks against a
  BASE-tick counter, so it deferred nothing at all.** Snapshots are built on the world
  group, so "every 2 snapshots" is the natural way to think about an interval — but the
  `tick` the encoder is handed is `TickLoop.CurrentTick`, the authoritative simulation tick,
  which advances at the **critical** rate and therefore jumps by 4 between consecutive
  snapshots at the 60/15 default. `tick - lastSent >= 2` was true every time, so every
  entity was due on every snapshot.
  - **Every unit test passed**, because they all fed the encoder a counter that advanced by
    1 per snapshot — the very assumption the production path breaks. The only thing that
    caught it was reading `snapshot_deferred_by_interval` off a running server and finding a
    flat zero with the feature switched on.
  - Fixed by converting into the unit the encoder is actually handed:
    `SnapshotDeltaState.TickHz` is now the **base** rate, and the same configured
    milliseconds come out right — 133ms is 8 base ticks, which is exactly 2 snapshots at
    60/15, and 266ms is 16, which is 4.
  - The tests now drive base ticks through a `Base(snapshot)` helper, and
    `ScheduleOnTheLivePathTests` drives the real `InputHandler` and the real AOI gather so
    the encoder sees exactly what `TickLoop` gives it.
  - Measured on a running server before and after, same 40-player 12 s cluster run:
    `snapshot_deferred_by_interval` 0 → **181,531**, `snapshot_max_state_age` 0 → **4** base
    ticks (one snapshot period), snapshot bytes **10,046,697 → 5,445,866**.
- **`GAMESERVER_REPLICATION_SCHEDULE` — per-importance send intervals (ADR-27).** `off`
  (the default) is every dirty entity due every world tick; `tiered` withholds
  lower-importance entities for a configured interval.
  - **Intervals are milliseconds, never ticks**, converted through `SIM_WORLD_HZ`. The
    conversion **rounds to nearest, and flooring was tried first and was wrong**: 133ms at
    15Hz is 1.995 ticks, so the middle band floored to 1, became "every tick", and still
    appeared in the banner and on `/status`. A policy whose middle band silently does not
    exist is worse than one that is 0.3ms late — and it was caught by reading a running
    server's `replication_schedule` line, not by any test. The ceiling is applied to the
    interval an entity ACTUALLY waits rather than to the number someone typed.
  - **An edge is never deferred.** Health and the action retrigger counter are occurrences,
    not states; withholding one is a dropped event, because the next snapshot carries only
    the state afterwards.
  - **A keyframe never applies intervals.** The client discards anything a keyframe does not
    list, so deferring there would make an entity vanish rather than arrive late.
  - **The schedule applies on BOTH encoder paths.** Gating it on the byte budget was the
    first implementation, and it meant `GAMESERVER_MAX_SNAPSHOT_BYTES=0` — documented as
    disabling only the budget — silently disabled the schedule too.
  - **`tiered` without importance weights exits 2**: every score would be zero, every entity
    would land in the slowest band, and the result would be a uniform staleness increase
    wearing the name of a policy.
  - New `gameserver_snapshots_deferred_by_interval_total` and
    `gameserver_snapshots_max_state_age`. The gauge is deliberately **not**
    `max_shed_age`: a not-due entity is not a shed entity, so the budget's bookkeeping is
    blind to schedule deferrals and reading one for the other reports a healthy zero while
    entities go stale.
  - Per-entity send-tick bookkeeping is pruned everywhere `_lastSent` is — despawn commit,
    keyframe, and the deferral prune — so it cannot grow for the life of a connection.
  - Tests: `ReplicationScheduleTests` (14), covering newly-visible bypass, keyframe
    exemption, edge exemption, convergence after a deferral, the bounded staleness the
    existing starvation test cannot see, and the bookkeeping leak.
  - Verified against a running server: `tiered` without weights exits 2; at `SIM_WORLD_HZ=15`
    the bands render `133ms = 2 ticks, 266ms = 4 ticks`, and at 30 they render `4` and `8` —
    the same wall time at both rates.
- **`GAMESERVER_IMPORTANCE` — the importance weights are now configurable, and the four
  factors with a data source have a tuned profile.** `legacy` (the default) is every factor
  zero and therefore the pre-importance ordering; `balanced` ranks on visible-state change
  (10), combat (6), entity type (3) and distance (2).
  - **The default stays off, deliberately.** Reordering which entity is shed first when the
    downlink budget bites is a real behavioural change, and BENCHMARK.md Part XIII measured
    the budget as a tail cap that does not engage at a load this server is known to handle —
    so switching it on by default would change behaviour in a case nobody has measured, for
    no measured benefit. Same rule the AOI radius and the downlink budget both shipped under.
  - **Weighting a factor with no data source exits 2.** `GAMESERVER_IMPORTANCE_W_PARTY` and
    its six siblings are refused rather than accepted and silently contributing zero:
    accepting one would let a manifest describe a policy the server cannot run and leave
    whoever wrote it reading their own configuration as if it had taken effect.
  - `/status` publishes `importance_profile` and `importance_weights`, and the profile reads
    **`custom`** whenever any weight was overridden — a server reporting `balanced` with a
    replaced weight invites a reader to look up what balanced means.
  - Weight ordering is an argument, not a tuning: change dominates because HP and action are
    the only two fields a client can neither interpolate nor dead-reckon; distance is the
    *smallest* because it is already the tie-break BELOW the score, so weighting it heavily
    would duplicate a key that is already there.
  - Overrides parse with `InvariantCulture`, so `2,5` is refused rather than read as 25.
  - Tests: `ImportanceSettingsTests` (26). Verified against a running server: `legacy` and
    `balanced` both reported correctly on `/status`, and `GAMESERVER_IMPORTANCE_W_PARTY=5`
    exits 2 with a named reason.
- **`ReplicationImportance` — per-connection entity importance, wired into the snapshot
  scheduler and shipped switched off.** One scalar, computed where the scheduler already has
  every input in hand, inserted as the **third** sort key in `CandidateComparer`.
  - **Every weight defaults to zero, and that is the acceptance criterion.** With
    `Weights.Legacy` the term is always 0, every comparison on that key ties, and the
    ordering is the pre-importance one — proved by `SnapshotByteIdentityTests` and
    `TrimmedGatherByteIdentityTests` passing with **no test file touched and no digest
    rebaselined**. Wiring a new sort key into a shipped encoder is exactly the change that
    looks correct and silently reorders the wire; this makes the migration provable instead
    of argued.
  - **`Self` and deferral `Age` are deliberately NOT in the score.** They stay as
    lexicographic keys *ahead* of it, because the starvation bound — max deferral is the
    size of the dirty set, independent of session length — is a consequence of the
    comparison being strictly oldest-first. Folding age into a weighted sum makes fairness a
    function of the weights, so a weight change would silently retune it.
    `ImportanceOrderingTests.DeferralAge_OutranksEveryGameplayScore` pins this: the
    lowest-scoring entity in the world, against a crowd of maximally important ones, is
    still carried within a bounded gap.
  - **Four factors have a data source; seven are named, reserved and zero.** Distance
    (normalised by `GAMESERVER_AOI_RADIUS`, so weights do not silently retune when a
    deployment changes its radius), visible-state change, entity type, and combat via
    `EntityAction`. Party, PvP, boss/elite, quest, visibility, zone and interaction read
    gameplay systems that **do not exist on this server** — there is no party here (parties
    live in Nakama and the gateway consumes them), no PvP, no boss tier, no quests, no line
    of sight, no intra-map zones. They are present so adding one later is a weight change
    rather than a redesign, and `ReservedFactors_ContributeNothingBecauseNothingFeedsThem`
    makes "someone weighted party and nothing happened" a red test rather than a silent
    non-event.
  - "Changed" is measured against `_lastSent` — what THIS connection was told — not against
    a world-level dirty flag. Two connections seeing one entity legitimately disagree about
    whether it is fresh, because one of them may have been shed last snapshot.
  - `EntityTypes.IsPlayer` is an ordinal compare rather than a dictionary `Parse`: this runs
    per AOI candidate per connection per snapshot, and the question is binary.
  - Tests: `ReplicationImportanceTests` (20) and `ImportanceOrderingTests` (4). Both
    ordering tests assert `EntitiesShed > 0` first — if the budget never bit, the sort never
    ran and the assertion about its order proves nothing.
- **Attacks now reach the wire, and two in a row are distinguishable.** Two defects, one
  cause, both invisible to every existing test.
  - **The sampling gap.** Actions are written on the CRITICAL group (60 Hz) and sampled by
    the snapshot gather on the WORLD group (15 Hz), so only one write in four is ever
    observable. `InputHandler` set `Action = Attacking` on one base tick and the next tick
    with movement input overwrote it, so an attack reached a client only when it happened
    to land on a world tick — a one-in-four coin flip that reads as "the animation
    sometimes does not play". `Locomotion.ActionHoldUntilTick` now LATCHES a one-shot
    action for one world interval (`SimulationRates.WorldEvery`, passed by the host), so
    at least one snapshot can always sample it. `EntityAction.Dead` is terminal and
    overrides the latch: a corpse must not keep swinging.
  - **The missing edge.** Even latched, a second attack was byte-identical to the first,
    so the delta encoder classified it as unchanged and omitted it.
    `Locomotion.ActionSeq` carries the retrigger edge, rides the `Locomotion` span the AOI
    gather already fetches (no extra `GetSpan`, so the issue #237 trim is preserved), and
    is part of `SentView`'s equality — which is what makes the encoder send it.
  - **One writer, and the counter rule is the SHARED one.** `ActionTransitions.Enter` is
    now the only place `Locomotion.Action` is written; the five direct assignments in
    `InputHandler` are gone. A counter that some call sites remembered to bump would be
    worse than none: a missed bump is a silently dropped animation, a spurious one a swing
    that plays twice, and neither shows up in a compile or a tick timing.
    - The advance rule itself is **`Shared.GameLogic.Systems.ActionStateLogic.Advance`**,
      adopted verbatim rather than reimplemented. It already existed in the client's copy
      of `Shared.GameLogic` (`com.rpgmmo.shared-gamelogic` 0.5.0) and was written against
      this wire contract; a server-side copy would be two implementations of one contract
      with no test able to see them diverge, because the client decides whether to
      retrigger by comparing counters the server produced — a server advancing them under
      different rules fails nothing, it just plays the wrong animations. This is the
      defect class ADR-10's shared-logic boundary exists to remove.
    - Re-asserting a CONTINUOUS action (Moving, Idle, Dead) does not advance the counter —
      if it did, a walking entity would differ on the wire every snapshot and the delta
      encoder's "omit unchanged entities" property would collapse for anything in motion.
      `ActionStateLogic.IsRetriggerable` owns that distinction.
    - `ActionTransitions` keeps only the **latch**, which is genuinely server-only: it is a
      fact about this server's two-rate schedule, not about the simulation, and a client
      has no schedule to apply it to. Putting it in `Shared.GameLogic` would export a
      server implementation detail to every client and make changing a server tick rate an
      `sgl` release.
  - `InputHandler`'s new `oneShotHoldTicks` parameter defaults to **1, meaning no latch**,
    so the sixteen fixtures that construct the handler directly observe exactly what they
    observed before. The host passes `rates.WorldEvery`.
  - Tests: `GameServer.Tests/Input/ActionSeqTests.cs` (11), including a **control arm**
    that runs the identical scenario with the latch off and asserts the attack IS lost —
    without it the test would pass against a build where the latch does nothing.
  - `TrimmedGatherByteIdentityTests` now normalises `ActionSeq` out before comparing, and
    asserts the scenario produced a non-zero one. The legacy arm composes `EntityState`,
    which cannot carry the field (it is a `Shared.GameLogic` type compiled into the Unity
    client as a UPM package), so the two arms are no longer expected to agree on it; issue
    #237's claim — that the trimmed compose emits the same bytes as the full one — stays
    provable rather than being retired.
  - `SnapshotPipelineTests.ProductionBytesEqualTheReferenceEncoder` now feeds the reference
    arm `EntityView`, which is the type production feeds it. Taking `EntityState` made the
    reference a reference for a pipeline nobody runs.
- **`GameServer.Tests/Bench/ImportanceIntervalBench.cs` — what importance-driven
  replication intervals would save, measured through the real encoder before any of it is
  built.** Two `SnapshotDeltaState` instances over one synthetic population: one as today,
  one with the candidate set filtered by a distance- and type-tiered interval policy. No
  production code changes — the policy lives in the bench.
  - A deferred entity is **substituted with its last-sent values, never removed** from the
    gathered span. Removing it would make the encoder conclude it left the AOI and emit a
    despawn, which is both wrong and more expensive than the update being skipped; the
    substitution makes `SentView.Equals` report it unchanged, which is the same wire
    outcome the real implementation would produce by not adding it to `_candidates`.
  - **`cluster` saves 0.0 %**, and that is the point of running it: 200 players standing on
    each other are all near players, all tier 1, and that is the shape BENCHMARK.md's
    published ceiling was measured on. `realistic` saves 44–46 % at a bounded 3 world ticks
    (200 ms) of staleness — but this server's enemy AI is `Scaffolding/`, so that shape is a
    guess and the bench says so.
  - The saving is reported **next to its cost**: max and p99 staleness in world ticks. A
    policy that halves bytes by letting an entity go a second stale has not bought anything.
  - Skipped unless `BENCH_TICK=1`, like the other benches; the output is the deliverable and
    nothing asserts on the numbers. See BENCHMARK.md Part XIII §35.
- **`GAMESERVER_AOI_RADIUS` / `--aoi-radius` — the AOI radius is a deployment setting, not
  a compiled-in constant.** It was `GameConstants.DefaultAoiRadius` reached from exactly two
  places in the server and from no flag at all, which made the **largest single lever on
  downstream bandwidth** a code change. Population inside a circle grows with the SQUARE of
  its radius, so halving it quarters the expected entity count per snapshot — a bigger
  effect than anything downstream of it, including `GAMESERVER_MAX_SNAPSHOT_BYTES`, which is
  a tail cap on what the radius has already selected. `BENCHMARK.md` Part IX puts bandwidth,
  not tick time, as the binding constraint (61.7 KB/s per client at 200 players against a
  tick p99 at 5% of budget), so this is the knob that acts on the thing that actually binds.
  - **Refused at startup, never defaulted.** `GameServer/Server/AoiSettings.cs` validates and
    exits 2 with a named reason for an unparseable, zero, negative, non-finite or
    above-ceiling value. Deliberately NOT the `TryParse ? value : default` idiom the cheaper
    knobs use: `GAMESERVER_AOI_RADIUS=5o` would then run a fleet at 50 while its manifest
    said 5, and nothing would report it — the divergence would be discovered from a
    bandwidth graph weeks later, if at all. Parsed with **InvariantCulture**, because a
    container inherits whatever locale its base image carries and `12,5` must be refused
    rather than reinterpreted as 125.
  - **It is also the spatial index's cell size** (`EcsWorld`), so the two cannot be
    configured apart. This is the half with no symptom: `SpatialGrid.Query` derives its cell
    span from the radius it is handed rather than assuming a 3x3 neighbourhood, so a stale
    cell size leaves every snapshot byte-correct and every differential test green while the
    index quietly stops narrowing. `EcsWorld.AoiIndexCellSize` and
    `AoiRadiusWiringTests.ConfiguredRadius_ReachesBothTheGatherAndTheIndex` exist only
    because there is otherwise nothing to assert on.
  - **A radius that reaches the map's diagonal logs a warning** at startup: interest
    management then filters nothing and every entity is in every snapshot for every client.
    Reported rather than refused — legitimate in a small dungeon instance, a mistake on an
    open map, and the server cannot tell which it is looking at. Measured against the
    diagonal and not the width: against the width it would call a radius "covering" while it
    still excluded the far corners, which is where AOI does its most useful work.
  - **`/status` publishes `aoi_radius` and `aoi_covers_whole_map`.** The radius is not on
    the wire, so before this the only way to learn a pod's radius was to read the manifest
    that was supposed to have produced it — which an **already-allocated** GameServer does
    not necessarily reflect, since its environment is fixed at pod creation and a fleet
    update reaches only new pods.
  - Tests: `AoiSettingsTests` (21) and `AoiRadiusWiringTests` (11). The index/scan
    differential is re-proved at cell sizes 15, 50 and 130 with the occupancy gate forced
    open and an assertion that more than one cell is occupied — at 130 the production gate
    would have sent both arms down the scan and the comparison would have compared the scan
    against itself and passed.
- **`gameserver_nakama_reward_outcomes_total` — the reward path now counts its own answers,
  and ADR-24 §8.1's open item is closed.** The failure came first: turning the meta hop's
  TLS on in dev left one `Allocated` GameServer on the old plaintext `NAKAMA_URL`, so every
  reward RPC it made failed with `400 Client sent an HTTP request to an HTTPS server`
  **while the game itself played perfectly** -- a `LogWarning` with nothing counting it,
  found by a human reading pod logs.

  One counter, labelled `granted` / `partial` / `not_granted` / `too_large` / `unknown`,
  recorded in `KillRewardBatcher` because that is the one place that sees every answer
  exactly once including retries. Three choices with reasons: it is on the CONSUMER's side,
  because Nakama's probes answer for `:9100` and structurally cannot see `:7350` be
  unreachable, untrusted or wedged; `granted` is counted too, because the alert is a ratio
  and a failure counter with no denominator cannot tell "broken" from "nobody killed
  anything"; and `too_large` is excluded from the failure side, because the batcher
  splitting an oversized batch is not a failure and a routine background rate is somewhere
  for a real signal to hide.
- Eight tests. Six cover the counter, two cover the WIRING -- and the second pair exists
  because a mutation proved the first six did not. Deleting
  `_metrics?.RecordNakamaRewardOutcome(outcome)` from the flush loop killed **zero** tests:
  a counter that never increments in production, invisible to the whole suite. With the
  batcher tests, the same mutation kills exactly those two. Testing the instrument is not
  testing the wiring.


### Documentation
- **ADR-25 decision 8 is answered: Ed25519 survives Unity IL2CPP at `High` stripping.**
  Measured 2026-09-13 in a built Windows Standalone player from the Sealed Session Probe
  sample (`Cuvara/Netcode` v0.38.2): all eight self-checks passed, including the negative case
  this decision insists on — one byte of a genuine signature flipped, and the verifier refused
  it. A verifier that accepts everything is indistinguishable from one that works, which is
  why the refusal is the line that matters rather than the verification.

  **Nothing on this module depended on that answer, and the entry is here anyway** because
  this is where ADR-25's implementation is recorded and a reader who arrives at that entry is
  the one asking whether the client can actually check what this server signs.

  The scope is written down at ADR-25 decision 8 rather than summarised optimistically:
  `Minimal` was not run separately, **Android is unmeasured** (and the BouncyCastle
  CIL-Linker failure `link.xml` guards against was reported *on Android*), and whether those
  `link.xml` entries are load-bearing is untested — a control run without them means editing
  the resolved package under `Library/PackageCache`, which the package rules forbid. So the
  claim is "Ed25519 survives `High` with those entries present", not "the entries are
  unnecessary".

  `ROADMAP-SECURITY.md` step 5 carried "**ADR-25 decision 8's IL2CPP go/no-go probe has NOT
  been run**" and now carries the result instead.

### Added
- **ADR-25 implemented: the game server proves its identity with an Ed25519 key it generates
  per pod.** `Net/Sealed/ServerIdentity.cs` makes the keypair once at startup from a
  cryptographic RNG. It is **never persisted, never configured and never mounted** -- there
  is deliberately no flag, no environment variable and no file path that can supply one,
  because the moment such a path exists somebody mounts a fleet-wide private key into the
  process most exposed to player-controlled input. Rotation is pod replacement; the Fleet
  already does it on every scale, rollout and crash, so there is no key to roll, no overlap
  window and no keyring.

  `SealedHandshakeServer` signs the existing transcript -- wrapped, not modified -- and puts
  the 64-byte signature in `SealedServerHello.server_signature` (new field 4). The HMAC
  `binding` is unchanged and still sent: it serves the harnesses that hold
  `JOIN_TOKEN_SECRET`, and reusing its field number is how two versions come to disagree
  silently about a byte. **The server always signs and never negotiates.**

  The public half is published as `identity_key` in this pod's Redis registry entry
  (`RegistrationOptions.IdentityKey`, rebuilt by `BuildInfo` so every heartbeat REPAIR
  republishes it -- a repaired entry missing the key would leave a server every
  identity-requiring client refuses, with the registry reporting perfect health). The
  gateway forwards it to the client in `enter_world_resp`.

  **What it does not buy, said at every boot rather than only here.** The key reaches the
  client over the gateway hop, plaintext in every environment today. An attacker able to
  man-in-the-middle the gameplay hop is on that same path: he substitutes the key and forges
  a signature that verifies. So a verified signature proves the gameplay peer holds THAT
  key -- an identity guarantee only once the delivering hop is itself authenticated (ADR-23
  TLS). The startup log states this in full, and the client half reports the distinction
  rather than collapsing it (ADR-25 decision 6).

  **NativeAOT**: BouncyCastle's Ed25519 is managed arithmetic with no reflection and no
  dynamic loading, so nothing here needs a trimming root. No new dependency -- BouncyCastle
  2.7.0 was already a `PackageReference`.

  Tests assert the **negative** case, per ADR-25 decision 8: a tampered transcript, a
  signature replayed into another session, a signature by another identity, a genuine
  signature naming a different key, bit flips at both ends, an all-zero signature and a
  short one are each rejected individually. `ServerIdentityInteropTests` pins the signed
  input and the signature byte for byte against `shared/sealed/interop_test.go` -- two sides
  that each round-trip against themselves agree with themselves, not with each other, and a
  divergence would show in production as a client refusing every session with nothing in any
  log naming encryption.
- **`NAKAMA_TLS_PIN`: this server can now reach a Nakama that terminates its own TLS with a
  self-signed certificate (ADR-24 §8.2).** `NakamaClient` POSTs `reward_kills` over
  `NAKAMA_URL`; when that moves to `https://` -- which ADR-24 requires the moment Nakama's
  flag goes on -- .NET's validation correctly refuses a certificate no CA signed, and every
  reward RPC fails on it while the game itself keeps working. `NakamaTlsPin` pins the leaf
  instead: `HttpClientHandler.ServerCertificateCustomValidationCallback` comparing
  `cert.RawData` to the pinned DER with `CryptographicOperations.FixedTimeEquals`.

  **There is no accept-anything mode, and the type refuses to be turned into one:**
  `CreatePinnedHandler` throws on an empty pin, `Matches` returns false for a null or empty
  pin, and an unparseable PEM throws rather than silently pinning nothing. Setting the pin
  against a non-`https` `NAKAMA_URL` is a **startup refusal** (exit 2), not a warning -- a pin
  on a plaintext hop protects nothing while reading as though it does, which is the same
  "set together or not at all" rule the certificate pair itself follows. Startup now logs a
  `NakamaTLS:` line naming the trust in force, including the fingerprint of the pin.

  New `GameServerOptions.NakamaHttpHandler` carries it, reusing the seam the batcher tests
  already used for a fake `HttpMessageHandler` -- one property, not two.
- 11 tests in `GameServer.Tests/Nakama/NakamaTlsPinTests.cs`, weighted towards **refusal**,
  because a pin that accepts is visible in any working deploy and a pin that accepts too much
  is visible in none: a second self-signed certificate with the *same subject* is rejected, a
  single flipped byte is rejected, an empty pin matches nothing, and `CreatePinnedHandler`
  refuses to build an accept-anything handler.


### Documentation
- **ADR-26's status line said "NOT implemented" for a day after it stopped being true.**
  Decisions 1, 2, 3, 5, 6, 7 and 8 all shipped on 2026-09-12/13 and were proven on dev; the
  header still described the ADR as a target model. That is the exact staleness this document
  warns about in three other places, and it was flagged by the agent that implemented the join
  deadline rather than found by anyone reading the header. It now states what shipped, what was
  measured, and that **decision 4 is the one exception** -- encounter checkpointing is deferred
  by choice, not pending. "Implemented" over an ADR with a deliberately-unbuilt decision would
  be its own kind of wrong.

### Added
- **ADR-26 allocation leak closed: a dungeon instance whose party never arrives releases
  itself.** Measured on dev, not predicted: decision 6's shutdown rule requires
  `everHadPlayer`, so a pod that was **allocated and then never joined** satisfied it forever
  -- it sat `Allocated`, Agones does not reclaim an Allocated pod (ADR-16), and two runs of
  `smoketest/cmd/dungeonprobe` consumed both replicas of a two-replica fleet permanently.
  In production the same shape is any client that receives `{ServerAddr, JoinToken}` and dies
  before dialling.

  The fix is a **second rule**, not another term in decision 6's -- the pod cannot tell "my
  party has not arrived yet" from "my party is never arriving" without a clock.
  `GameServerHost.ShouldShutdownUnjoinedInstance` is
  `isDungeon && !everHadPlayer && pendingHandshakes == 0 && deadline > 0 && waited >= deadline`,
  the **exact complement of decision 6 on `everHadPlayer`**. The two therefore partition the
  space on that one term and can never both fire, so a pod mid-run and a pod that emptied
  after a real run stay decision 6's business exactly as before --
  `TheTwoShutdownRules_AreMutuallyExclusive` pins that over the cross product of their shared
  inputs rather than leaving it to care. `pendingHandshakes` is in the rule because a socket
  still inside the join handshake has not set `everHadPlayer` yet, and killing the pod on the
  deadline instant would kill the party it exists to wait for with the arrival already on the
  wire.

  **The clock starts at `Allocated`, and the pod really can observe that** -- ADR-26 left the
  question open. The sidecar's `GET /gameserver` carries `status.state`, already surfaced as
  `IAgonesSdk.GetStateAsync()` and already polled by `AgonesAllocationGate`; the deadline
  reuses that gate rather than re-implementing it. Not boot: a dungeon fleet pins no map id
  and is the one fleet shape ADR-18 says should carry spare `Ready` replicas, and a pod parked
  in that buffer is not leaking. With Agones disabled -- compose, a local run, every test --
  there is no allocation to observe and no allocator to leak a replica to, so the clock starts
  at start-up.

  **The deadline is 90s, not the 30s `constants.JoinTokenTTL` ADR-26 proposed.** That
  reasoning -- the allocation is unusable once the token expires -- is true of the token and
  false of the deadline, because the two clocks do not start together: the gateway mints the
  token *after* allocating, having waited up to `registry.DefaultAllocationWaitTimeout` (15s)
  for the pod to register, so the last legitimate arrival is ~45s past `Allocated` and a 30s
  deadline would kill pods out from under parties still holding a valid token. New
  `ServerOptions.DungeonJoinDeadline`, set by `--join-deadline-seconds` /
  `GAMESERVER_JOIN_DEADLINE_SECONDS`; `0` disables the mechanism and the start-up banner says
  which of the two a dungeon pod is running. Dungeon mode only -- a map server is allocated
  for nobody in particular, so "nobody joined" is not a fault there.

  Timed with `Stopwatch`, never `DateTime.UtcNow` (#153): this host's `CLOCK_REALTIME` runs
  10-17% fast and has been observed stepping backwards, so a wall-clock budget would silently
  shrink under exactly the load the deadline exists to tolerate.

### Documentation
- **ADR-26: dungeon instancing is keyed by the party, and a "checkpoint" is the player at the
  boundary.** Design only -- **no runtime code changed**. It implements ADR-14 stage 6, the
  first of the two items `CORE-COMPLETION.md` names as the gate before gameplay content, and
  records six decisions with their rejections. The two most load-bearing: the instance is keyed
  by **party**, not content id, and **ADR-2's one-live-server-per-`map_id`
  rule must not be extended to cover it** -- two servers on one map split a shared world,
  whereas each dungeon instance is a distinct logical world by design, so keying by content
  would give the entire game one shared dungeon. And a **dungeon server must not persist
  `map_id` or position**: `player_states` holds one row per player (`AsyncSaver.cs:10`) and
  `PlayerSpawn.Resolve` discards another map's coordinates, so a normal save would stamp the
  dungeon over the origin map and silently teleport the player to a spawn point as the price of
  a dungeon run. The stated cost of that choice is that position inside a dungeon is not
  durable. The ADR also narrows the word "checkpoint" deliberately: this one makes a crash cost
  the run and nothing of the character, and does **not** make a boss fight resumable -- the
  `dungeon_checkpoints` table named in `shared/CLAUDE.md` stays deferred.

### Added
- **ADR-26 decisions 5, 6 and 8: `--mode=dungeon` is now an instanced server, not a map
  server with a longer hold.** Until this change the mode reached exactly one line -- the
  reconnect hold TTL. Three behaviours now hang off it, each gated in one place.

  **It does not appear in the map index.** `IServerRegistry.RegisterAsync` takes a
  `RegistrationScope` (`MapIndexed` / `HashOnly`). A dungeon pod still writes
  `servers:id:{server_id}` in full, with its heartbeat TTL untouched -- the gateway
  allocates the pod, learns its name and then waits for exactly that hash to read the
  dialable address out of, so skipping it would make a dungeon **unallocatable** rather
  than merely unindexed -- and it no longer joins `servers:map:{map_id}`, the set
  `FindServer` searches. An indexed instance would be handed to an unrelated player as if
  it were a map, and a dungeon fleet pins no `GAMESERVER_MAP_ID`, so the key it wrote
  would be the empty one. `GameServerHost` narrows the scope **from the mode**, not from
  the composition root, so a caller that builds `RegistrationOptions` without thinking
  about dungeons cannot get it wrong.

  **It does not persist `map_id` or position.** `player_states` holds one row per player
  with a single `map_id` (`Persistence/AsyncSaver.cs`), and `PlayerSpawn.Resolve` discards
  coordinates belonging to another map -- so a dungeon server saving normally would stamp
  the dungeon's id over the player's origin map and return them to that map's **spawn
  point** instead of where they left, a silent permanent teleport as the price of entering
  a dungeon. `AsyncSaver` now takes a `PlayerSaveScope`; in dungeon mode it is
  `StatsOnly` and routes through the new `IPlayerStore.SavePlayerStatsAsync`, which writes
  HP and max HP and leaves `map_id`/`x`/`y` exactly as the origin wrote them.
  `PostgresPlayerStore` overrides it with a single upsert whose `DO UPDATE` names only
  `hp` and `max_hp`, so the merge is atomic rather than a read-modify-write; the interface
  default (load, merge, save) covers any other store. A player with no row yet gets one
  with an **empty** map id, which `PlayerSpawn.SameMap` reads as unattributable -- the
  same spawn-point outcome as no row, with the HP kept. **No second row per player.**
  The stated cost, from the ADR: position inside a dungeon is not durable.

  **It shuts itself down when it empties.** After the last member leaves and their hold
  expires with no reconnect, the pod reports `Shutdown` to the Agones sidecar and ends its
  own run -- the pod is the only party that knows both facts, and one that outlives its
  party can never be allocated again. The rule is the pure
  `GameServerHost.ShouldShutdownEmptyInstance(isDungeon, everHadPlayer, connections,
  pendingHolds)`; each term stops a specific wrong shutdown (a map server ending when
  empty, a fresh pod ending at boot before its party dials in, an ending while somebody is
  still connected, and an ending while a second member is still inside their own hold
  window). Evaluated after a hold expires and after a duplicate-login kick, which removes
  an entity outright and schedules no hold of its own.

  **The map-id fallback is the hazard, and it is closed by the mode.** A dungeon fleet
  pins no `GAMESERVER_MAP_ID` on purpose, and `Program.cs` resolves
  `--map-id ?? GAMESERVER_MAP_ID ?? "map_01"` -- so a dungeon pod still *carries* the map
  fleet's own id. Nothing about the registration scope reads the map id: it comes from
  the mode, so a pod carrying `map_01` still registers no map, and two dungeon replicas
  beside the map pod are one live server for that map rather than three. The server now
  also logs that fallback at **Warning** on boot, naming where the value does and does not
  go, because a dungeon pod whose registry hash reads `map_01` is otherwise an alarming
  thing to find. This is what makes a non-zero replica count on the dungeon fleet correct
  again. The manifest itself does **not** carry `replicas: 2`, though #337 briefly set it
  there: it ships `replicas: 0` and `dev-up.sh` scales it up after pinning the image (#339),
  because `apply` creates pods before the pin runs and the tag in the manifest is the moving
  `:develop`. That is a separate hazard from this one and was found the same day, on the same
  fleet, by the same deploy.

  Depends on ADR-26, which is still in review (#331).

- **Roadmap A4: the accepted-attack rate is audited per account** --
  `GameServer/Input/AttackRateAudit.cs`, wired at the one site in `InputHandler` where an
  attack passes validation, surfaced as `gameserver.combat.attack_rate.violations` and
  `/status attack_rate_violations`. **Record-only: it never acts on a player**, for the same
  reason `InputAnomalyTracker` does not -- no threshold here has a measured false-positive
  rate against real players yet.

  **What it is for, stated without overselling it.** `CombatLogic.ValidateAttack` compares
  the simulation tick against `CooldownUntilTick`, which lives on the attacker's *entity*.
  That is exact for one entity and structurally blind to anything that hands an account a
  different one, and `PlayerState` persists `UserId, X, Y, Hp, MaxHp, MapId` -- not the
  cooldown. **No live exploit is claimed:** a reconnect inside the hold window reattaches
  the same entity with its cooldown intact (`Server/GameServer.cs`, "Acquire or reattach
  entity"), and the two routes that do yield a fresh entity -- a map transfer, which removes
  the entity with no hold, and an absence past the hold TTL -- both cost far more time than
  the 500 ms cooldown they reset. The value is the blind spot itself: an account exceeding
  the rate through any such route is **never refused**, so A1's per-reason counters and A2's
  anomaly score stay silent throughout, and this is the only counter that would move.

  Measured in **simulation ticks, never wall-clock** -- the cooldown it audits is
  tick-based, and this host's `CLOCK_REALTIME` runs 10-17% fast and has been observed
  stepping backwards (#153). The window is a true sliding one: a tumbling window lets a
  client land twice the permitted rate across a boundary and calls it compliant, which is
  the exact rate an entity reset produces. Keyed on the **account**, so two honest players
  are not added together and one account on two connections is not split apart.

  `AttackRateAuditSeamTests` proves the blindness rather than asserting it: running a real
  `EcsWorld` and a real `InputHandler`, with the entity replaced between swings, the
  validator **accepts every attack and rejects none** at eight times the permitted rate,
  and only the audit flags it. Its negative control -- identical input, one entity -- is
  refused by the cooldown and flags nothing. Both the "never flags" and "wrong window"
  mutations of the audit fail the unit tests, with different failure counts.

### Changed
- **The dungeon reconnect hold window comes from `ServerOptions.HoldTtl` alone.** It was
  computed in two places: `Program.cs` set 60s for `--mode=dungeon`, and
  `Server/GameServer.cs` then hardcoded 60s again, ignoring whatever it had been given.
  Behaviour for the shipped composition root is unchanged (it still sets 60s), but a host
  constructed directly with a dungeon mode and a short TTL now gets the short TTL -- which
  is what makes the empty-instance shutdown testable without a real 60s wait.
- `GameServerHost.ShutdownStarted` and `GameServerHost.EverHadPlayer` are published for
  diagnostics and tests. `ShutdownStarted` flips when a teardown is *decided*, not when it
  finishes, so an observer asserting that a server has not decided to stop does not have to
  outwait the 2s client drain.

### Documentation
- **`ROADMAP-SECURITY.md` §1.2 said A1, A2 and A3 were missing; all three had shipped.**
  The table was written when all six anti-cheat gaps were open and was never struck off as
  work landed between 2026-09-09 and 2026-09-11, so a reader planning from it would have
  re-specified `Input/InputRejection.cs`, `Input/InputAnomalyTracker.cs` and ADR-22's
  replay counter -- all of which exist in the tree with tests. The three rows are rewritten
  with their state and the file that implements them rather than deleted, because the
  reasoning in them is what those implementations were built against. A2's row now records
  the part that is easy to misread as done: the tracker **flags and records, it never acts
  on a player**, because no threshold here has a measured false-positive rate yet. The
  recommendation line, which still said "A1 and A2 first", now names **A4** as next.

### Added
- **ADR-25: the game server will prove its identity with an Ed25519 key it generates per
  pod.** Design only -- **no runtime code changed**, and nothing described below is
  implemented. It decides the residual ADR-22 left open and that `ROADMAP-SECURITY.md`
  step 5 names: every sealed session on dev and staging reports `binding_verified=false`,
  and **no configuration can make it true**. The binding this server signs
  (`Net/Sealed/SealedHandshakeServer.cs:105-112`) is a *symmetric* HMAC-SHA256 under a key
  derived from `JOIN_TOKEN_SECRET` (`Net/Sealed/SealedTranscriptSigner.cs:21-32`,
  `Net/Sealed/SealedCrypto.cs:98-107`) -- the same HS256 secret the gateway **mints join
  tokens with** (`gateway/transfer/join_token.go:17-23`, `shared/config/config.go:25-28`).
  A client able to verify it is a client able to forge a join token for any player on any
  server, so it can never be handed to one. The consequence, stated in the direction that
  matters: a sealed gameplay hop is confidential against a **passive** eavesdropper and
  offers **nothing** against an active one.

  The decision is a **per-pod** Ed25519 keypair, generated at startup and never written
  anywhere, whose public half travels pod -> registry -> gateway -> `enter_world_resp`.
  Per pod rather than per fleet because the peer is an Agones replica whose address is
  composed at scheduling time (ADR-16): rotation is pod replacement, and a fleet-wide
  private key mounted into the most player-exposed process in the system is the
  worst-isolated secret available. Wire impact is additive -- `server_signature = 4` on
  `SealedServerHello`, a new field on `EnterWorldResponse` and `storage.ServerInfo` -- the
  **transcript bytes do not change**, so ADR-22's cross-implementation vectors stay valid
  and old clients do not break. No negotiation and no fallback, unchanged.

  **What it does not buy, because the key rides the gateway hop:** that hop is plaintext in
  every environment today (ADR-23's TLS is implemented and off, blocked on certificate
  distribution), so an attacker on the client's path substitutes the key and the signature
  he forges verifies. ADR-25 alone changes nothing for him; it makes a currently free break
  require the gateway hop too, and composes so that turning ADR-23's flag on closes both.
  Decision 6 keeps that honest: a client reports `server_identity_verified` only when the
  key arrived over an **authenticated** hop. Rejected and recorded: TLS on the gameplay hop
  (no stable address to certify, deletes machinery live on dev and staging, does not apply
  to KCP), pinning a fleet key in the built player (rotation becomes an app-store release),
  and doing nothing (a boolean that can never be true is a dead end, not a backlog item).
  **Ed25519 under Unity IL2CPP is an unrun go/no-go probe** and must assert the *negative*
  case -- ADR-22 found `AesGcm` type-checking and then throwing in a player.

### Fixed
- **A listener that requires sealing now says WHY it refuses.** Both refusal paths were
  silent, and the silence was worse than the refusal: measured against a live `require`
  listener, a client was answered `Ok=true`, counted in `players_online`, reported IN WORLD,
  and was then closed on its fifth input with a bare `broken pipe`. A Unity client's
  reconnect policy rejoined and was closed again — **21 cycles** — with nothing on either
  side naming encryption. It presents as a flaky network, not as a configuration mismatch.

  Two changes, refused at deliberately different moments:

  **An encoding that cannot seal is decided in the join reply.** No handshake can change
  that answer — a JSON frame has no room for the sealed layout — so there is nothing to
  wait for, and the client is told `JoinTokenResponse{Ok=false, Error="encoding_cannot_seal"}`
  before the player is counted. Measured after: `join rejected: encoding_cannot_seal` at
  **4 ms**, against a `broken pipe` at 400 ms before.

  **A missing handshake is answered with a kick carrying the reason.** This one cannot be
  decided earlier: the client will not run the key exchange until it knows the join was
  accepted, so by the time the server knows, the client already believes it is in the world.
  `DisconnectCause.Kicked` maps to `ReconnectDecision.Never` in the client's policy, so the
  player is told once instead of being bounced forever. The kick frame is cleartext, which
  is correct here and only here: no sealed session was ever established, there is nothing to
  downgrade, and the reason string carries no secret.

  The commonest case of that second path was escaping entirely. When the handshake deadline
  expired on a silent peer, `ReadOneAsync` threw `OperationCanceledException`, which flew
  past the refusal branch to the handler's catch-all — so the refusal code never ran. It is
  now caught and routed into the refusal, guarded on the HOST token rather than the linked
  one: a server that is stopping closes quietly rather than accusing the player of anything.

  Verified on the deployed k3d-rpg-dev fleet with the built image, three ways:

  | client | before | after |
  |---|---|---|
  | JSON | `broken pipe` at 400 ms | **`join rejected: encoding_cannot_seal`** at 4 ms |
  | protobuf, unsealed | `PeerClosed`, 21 rejoin cycles | **`Kicked (no_sealed_session)`**, 0 rejoins |
  | protobuf, sealed | `SMOKE=PASS` | `SMOKE=PASS` (unchanged — the positive control) |

  The middle row is the real Unity client, not a test double.

  **This reverses a documented decision, so the reversal is documented too.**
  `TestSealedSession_RequireServerRefusesJSONClient` asserted the old shape on the
  reasoning that the server "must tell the client who it is before it can refuse it for
  anything else". That does not hold for this refusal: the encoding is known before any
  identity matters, and the client already has its user id from the gateway. The same test
  called the accept-then-close shape "the mistake this test documents" — and then pinned
  the mistake in place. Both integration tests now assert the named refusal and carry the
  reasoning for the change rather than only its result.

### Added
- **The IL2CPP TLS probe has been RUN, and the answer is GO on Windows.** A real Windows
  IL2CPP player, Unity `6000.3.9f1`, at **both** `Minimal` and `High` stripping, passes all
  four assertions — including the one that matters, that an untrusted certificate is
  **refused**. High stripping changing nothing is the part that was in doubt: the linker
  keeps what `SslStream` needs with no `link.xml` entry. This is the go/no-go for ADR-23's
  gateway-hop TLS and for the client's `https://` Nakama hop; `backend/docs/tls-probe/`
  and `ROADMAP-SECURITY.md` now carry the result instead of "not yet run in a player".

  Three details differ from the .NET 10 run, and asserting on any of them would pass on
  .NET and fail in a player: the player negotiates **Tls12**, not Tls13;
  `SslStream.CipherAlgorithm` reports **`None`** (the obsolete property is not populated
  under IL2CPP, so it says nothing about the cipher in use); and the refusal message is
  the generic `Authentication failed, see inner exception.` rather than the .NET text
  naming `UntrustedRoot`.

  **Android is still unanswered** and nothing here transfers to it, for the same reason
  ADR-22's BouncyCastle result is Windows-only.

- **`backend/docs/tls-probe/harness/`** — the Editor build script and the self-quit
  component used to produce that player, so the run is repeatable rather than a one-off.
  It builds its scene programmatically (a committed `.unity` is GUIDs and YAML that can
  drift from the component it instantiates), and it carries the two failures that cost the
  most time: it asserts `GameAssembly.dll` alongside the build result, and it flushes the
  scripting-backend restore with `AssetDatabase.SaveAssets()`.

  That second one was not theory. A run logged `restored backend=Mono2x` and still left
  `Standalone: 1` (IL2CPP) and `managedStrippingLevel: {Standalone: 4}` (High) on disk —
  the build persists `ProjectSettings.asset`, the restore after it did not, and `-quit`
  exits without flushing. The *next* run then read the leaked value as the one to
  preserve, so it compounds. Verified by rebuilding with the flush in place and reading
  the file back: `Standalone: 0` / `0`, Mono2x and Disabled.

### Fixed
- **The IL2CPP TLS probe did not compile in Unity**, which the "verified before shipping"
  note in its README implied it must. `SslProtocols.Tls13` does not exist in Unity's
  netstandard2.1 profile, so the first player build failed with
  `error CS0117: 'SslProtocols' does not contain a definition for 'Tls13'` — while
  batchmode Unity exited **0**. Executing every API on .NET 10 first rules out unrelated
  runtime throws; it says nothing about a different class-library profile, and the README
  now says so instead of claiming the file "cannot fail to compile".

  The pinned protocol list was the wrong assertion regardless: it measures the list rather
  than the platform. The probe now passes `SslProtocols.None` and lets the platform choose,
  which is also what a real client does.

  The README also gained the shape of the failure that cost the most time. The same build
  later died at `fatal error C1085: ... No space left on device`, reported `result=Failed`,
  exited 0 again, and **left a plausible 652 KB `TlsProbe.exe` behind** with no
  `GameAssembly.dll` next to it. Running that shell pops a modal `Failed to load il2cpp`
  and writes a zero-byte log — indistinguishable, from a script, from a player still
  starting up. Asserting that the .exe exists is therefore not enough; the README now lists
  the three checks that are (build result, `GameAssembly.dll`, a terminating log line) and
  records that IL2CPP needs ~25 GB of scratch in the regenerable `Library/Bee`.

### Added
- **`backend/docs/tls-probe/` — the IL2CPP TLS probe**, the go/no-go for ADR-23's
  gateway-hop TLS and for the client's `https://` Nakama hop.

  **It asserts a refusal, not a success.** ADR-22 caught `AesGcm` type-checking and then
  throwing at runtime — a loud failure. Certificate validation is likelier to fail
  *quietly*, and validation that silently accepts anything is indistinguishable from
  validation that works if only a good certificate is ever tested. So assertion 1 is that
  an **untrusted certificate is refused**; a probe showing only a good one connecting would
  pass on a platform where TLS is worthless.

  Three more: an explicitly trusted certificate completes (so a refusal in 1 cannot be
  confused with "SslStream is broken"), the validation callback is invoked at all, and it
  receives a **real** `SslPolicyErrors` rather than `None` — pinning code that trusts
  `None` for an untrusted certificate accepts anything.

  Self-contained: embedded self-signed certificate, loopback listener, no network and no
  `badssl.com`, so an offline or locked-down device still answers and no one else's
  certificate expiry can perturb the result.

  **Verified before shipping**, to the standard the crypto probe set: every API executed on
  .NET 10 first, all four assertions holding there (`UntrustedRoot` refusal, TLS 1.3 /
  AES-256 on the trusted path, `RemoteCertificateChainErrors` at the callback), and
  mutation-tested in both directions — degrading validation fails assertion 1, a `None`
  callback fails assertion 4.

  **Not yet run in a player.** That is exactly the gap it exists to close, and it is stated
  rather than implied. The verdict line names the platform it actually ran on, because a
  probe reporting "works under IL2CPP" from the Editor is the overclaim it exists to catch.

### Documentation
- **Measured what actually crosses each hop in the clear, and the recorded residual
  understated it.** A byte tap on both hops of a fully sealed session (26 sealed frames,
  `SMOKE=PASS`) decoded every JWT travelling in the clear:

  | hop | credential | lifetime | single-use |
  |---|---|---|---|
  | gateway | **auth token** | **3600 s** | **no** |
  | gateway | join token | 30 s | yes |
  | gameplay | join token | 30 s | yes |

  **Sealing the join exchange on the gameplay hop alone would buy nothing** — the identical
  join token, same `jti`, crosses the gateway hop first, to the same observer on the same
  path. And the exposure the residual named is the *least* valuable of the three: the
  one-hour reusable auth token on the gateway hop was recorded nowhere.

  Consequence: the gateway hop is the work; the join exchange closes as a side-effect and
  cannot usefully be closed before it. The reorder option is recorded with its cost — it
  moves an X25519 exchange ahead of any token check — so it is not re-proposed.

### Changed

- **`GAMESERVER_SEALED` now defaults to `require`.** A stock game server encrypts the
  gameplay hop (authenticated X25519 -> ChaCha20-Poly1305, ADR-22) and refuses every
  client that cannot seal. `off` restores the previous behaviour exactly and is now a
  deliberate, reviewable choice rather than the value you get by saying nothing.
  - **The rollout is two artefacts, not one.** A client must set
    `NetworkSettings.RequireSealedSession` in the same rollout, and that value ships in a
    built Unity player — there is no deployment variable for it.
  - **A JSON client is refused and no setting fixes it.** The JSON codec has no sealed
    frame, so the only fix is a client that speaks protobuf. The refusal has a shape worth
    knowing: the join is *accepted* (the server must answer `MsgJoinTokenResp` before it
    can refuse for anything else) and the connection is then closed, so a client log
    reading "join accepted" is not evidence the client works.
  - **A protobuf client that never sends `MsgSealedClientHello`** is closed at
    `--handshake-timeout-ms`. That is every existing client on the day this lands.
  - `--sealed` / `GAMESERVER_SEALED` is now in the flag table in `docs/README.md`, which
    it had never been added to; the default it documents is the new one.

### Documentation

- **`ServerOptions.SealedTransport`'s initialiser is not the server's default**, and the
  XML doc now says so at the property. It stays `Disabled` so a unit test constructing
  `ServerOptions` for an unrelated reason does not acquire a handshake it never asked for;
  the value a real server runs with comes from `Program.cs`, the only production
  constructor. A second production entry point that forgets to set it would get an
  unencrypted server with no error.
- **`/status` gained `sealed_required` and `sealed_cipher`**, and the field table in
  `docs/README.md` now leads with the trap: the `transport_*` fields describe the
  TRANSPORT only, so on the default configuration (TCP, sealing required)
  `transport_encrypted` reads `false` while every gameplay frame is encrypted and
  authenticated above it. A dashboard or deploy check reading only those fields would
  report an encrypting server as plaintext. Published while `none`/`false` for the same
  reason the transport fields are: a missing field is the wrong answer to a security
  question.
- **ADR-22's status was stale** — it still read "Not implemented" after the implementation
  merged in #294. It now records what shipped, and that it is on by default.

### Documentation
- **The crypto survey's preserved-types list was incomplete, and the way it was incomplete
  generalises.** `Org.BouncyCastle.Crypto.Macs.HMac` was missing — needed by the handshake
  binding — because the IL2CPP probe that produced the list never exercised the transcript
  binding. The list was complete for what the probe tested and incomplete for what the
  protocol shipped.

  Stated in the document rather than quietly patched, because a `link.xml` wrong this way
  has **no symptom until a device runs it**: a missing entry compiles, passes every Editor
  test, passes every `Minimal`-stripped build, and then fails at the first handshake in a
  `High`-stripped player. A preserved-types list is only evidence about the code paths the
  probe walked.
- **Corrected an overclaim in my own sealed-session evidence.** `SEALED-FRAMING.md` said
  "the client verified the server's binding" from the live run, and
  `SealedHandshakeServer` said the binding is "what lets the client detect a man in the
  middle". Both read as a shipped property. **The probe could verify it only because it
  held `JOIN_TOKEN_SECRET`**; a real client must not carry that secret, since putting it
  in a binary is precisely the pre-shared-key mistake ADR-22 supersedes.
  - So until the pinned gateway identity key lands, a shipped client completes the
    exchange **without** verifying the binding: it gets confidentiality against a passive
    eavesdropper — X25519 provides that on its own — and **not** man-in-the-middle
    protection.
  - The server is unaffected and signs the binding regardless, so the protection is
    already on the wire waiting for a client that can check it. The Unity side names the
    gap (`WithoutBindingVerification`, a `BindingVerified` flag, and a test asserting a MITM
    succeeds against it), which is what makes it start failing the day it becomes untrue.
  - Documentation only; no behaviour change. Recorded because a document that claims a
    protection the system does not have is the "believed protected" failure ADR-21 exists
    to prevent — and this one was mine.

### Documentation
- **ADR-22 settles the transport crypto model, and supersedes two earlier recommendations of
  this project's own — including one that shipped four days after it was written.** The model
  is **ChaCha20-Poly1305 over an authenticated X25519 exchange**, HKDF-SHA256 derivation, and
  **the nonce doubling as the replay counter** — one mechanism that removes both replay and
  nonce reuse, the latter being this AEAD's catastrophic failure mode.

  **What it supersedes, and why each was wrong.** `ROADMAP-SECURITY.md` first recommended the
  built-in `AesGcm`; measured in a built IL2CPP player it **compiles and then throws
  `PlatformNotSupportedException`** — the type is in the reference assembly and the
  implementation is not, which is the worst available failure mode because it type-checks and
  fails on a device. It then recommended AES-CTR + HMAC-SHA256, which reintroduces every
  ordering and constant-time error an AEAD removes. And #288's `HKDF(JOIN_TOKEN_SECRET, jti)`
  derivation has **no forward secrecy**: the key is a pure function of a long-term secret and
  a `jti` that travels in the clear, so obtaining that secret later decrypts *every recorded
  past session*.

  **The condition that makes the model safe is stated as a decision, not a note.** An
  unauthenticated X25519 on a plaintext hop is a clean man-in-the-middle in which both ends
  see a perfectly healthy encrypted session. The binding must **prove possession of
  secret-derived material, not echo the join token** — an eavesdropper can read the token off
  the wire and replay it. An implementation that only echoes is rejected at review.

  Client runtime capability is recorded as measured rather than assumed: in an IL2CPP player,
  `ChaCha20Poly1305`, `HKDF` and `ECDiffieHellman` are **absent** and only `Aes`,
  `HMACSHA256` and `RandomNumberGenerator` work — so the client needs **one** vendored
  pure-C# library, not a native plugin. GameNetworkingSockets is rejected with reasons
  (replacing the transport would delete the Go loadtest harness that ran this project's live
  acceptance); Hazel is rejected for having no Go side.

  **No code changes.** Also records that this must not ship until the gateway hop is
  confidential, since until then the model's guarantees are bounded by a plaintext hop.

### Fixed
- **A reconnecting client no longer has its input refused because of the previous session's
  tick counter.** The entity survives the hold window carrying
  `InputCursor.LastInputTick`, and nothing cleared it on reattach — so a client that
  restarts its own input tick had EVERY input rejected as `stale_tick` until it climbed
  back past the pre-disconnect value. **The freeze lasted as long as the previous session
  did**: ten minutes of play meant ten minutes of a player who could not move.
- **The shipped client is affected on one path.** `NetworkBootstrap._inputTick` is only
  ever incremented, so an in-process reconnect keeps climbing and was always fine; a
  **process restart or scene reload** builds a new bootstrap at tick 0 — the "crashed and
  came straight back" case.
- Fix: clear the whole `InputCursor` on reattach. Every field in it is per-session client
  bookkeeping, including `LastMoveTick`, whose staleness would otherwise size the first
  step of the new session by how long the player was away. Same rule ADR-22 settles for
  the crypto replay counter: **the counter's scope follows the session, not the entity.**
  Measured with the harness that found it — `stale_tick` 88→0 and 596→0.
  One residual is recorded in `docs/BENCHMARK.md` Part XII rather than hidden: inputs still
  queued when the old socket closes drain after the reset and can refuse a short burst.
- The client side of the same fix was checked, not assumed: `LastInputTick` is `ack_tick` on
  the wire, so the reset makes the first post-reattach snapshot ack **0**. The shipped
  client already zeroes `AckTick` in `GameSessionClient.JoinAsync`, guards it monotonically
  (*"a snapshot that omits ack_tick carries zero and must never lower it"*), uses `ack_tick`
  only to retire pending inputs — the positional correction comes from the snapshot tick —
  and holds a 128-entry ring, so the one extra round trip of pending inputs cannot overflow
  it. No client change is needed. Detail in `docs/BENCHMARK.md` Part XII.
- The `StaleTick` remark in `Input/InputRejection.cs` described this bug **as a caveat about
  reading a counter** and never followed it to the player-facing freeze. Corrected in place
  with the original text kept, because the sequence is the point.

### Added
- **`FrameOrderProbe` and the `frame_order_*` fields on `/status`** — the measurement
  answering ADR-22's open question on whether the nonce-as-sequence replay rule needs a
  sliding window. Records, per connection, whether an input frame's tick is greater than
  the highest already seen, driven from the input dispatch inside
  `Connection.ReadLoopAsync`'s handler — which is awaited inline, so the order it sees is
  the order bytes arrived, which is the order a decrypt step would see.
- **Deliberately not the existing `stale_tick` counter.** That check runs in the tick loop,
  two queues downstream, and `EcsWorld.PushInput`'s coalescer **silently absorbs** an
  out-of-order movement input before it is ever reached. `stale_tick` reports post-queue
  order and cannot answer the question; the reconnect measurement shows the two diverging
  completely (596 vs 0).
- **Result: zero reordering across 22,374 frames**, on both transports, under 30% packet
  reordering, 10% loss and 5% duplication injected with `tc netem`. Full method, matrix and
  the quotable conclusion for ADR-22: `backend/docs/BENCHMARK.md` Part XII.

- **Surveyed and verified the pure-C# crypto library for ADR-22, closing its second open
  question on the .NET side.** `backend/docs/TRANSPORT-CRYPTO-LIBRARY-SURVEY.md`, with an
  IL2CPP probe in `backend/docs/crypto-probe/`.

  **Recommendation: `BouncyCastle.Cryptography` 2.7.0 — one library for both runtimes.**
  MIT, **0 P/Invoke methods**, no package dependencies, and no reference to
  `System.Runtime.Intrinsics`, `Unsafe`, `Numerics.Vector` or `Reflection.Emit` — all read
  out of the assembly metadata rather than taken from a README. Verified on .NET 10 against
  **published vectors**: RFC 8439 §2.8.2 (ChaCha20-Poly1305), RFC 7748 §6.1 (X25519, both
  directions), RFC 5869 A.1 (HKDF-SHA256), plus tamper rejection — and cross-checked against
  Go `x/crypto` v0.57.0 in **both directions over a real X25519 exchange with random keys**.
  The cost is stated rather than buried: **4 771 KB and 2 350 public types**, plus a
  third-party report of an Android IL2CPP CIL-Linker failure on BouncyCastle 2.x.

  **It is the only candidate that provides X25519 at all.** `NaCl.Core` 2.2.0 is an
  excellent AEAD — MIT, 33 KB, Wycheproof-tested, vectors pass — and has **no X25519**, so
  the lightweight two-library route dies not on the cipher but on the curve. Rejected with
  evidence: NSec/Sodium.Core/Geralt (libsodium, native); `Rebex.Elliptic.Curve25519`
  (**fails RFC 7748 through its public API** — derived `d23c65b6…` where the RFC says
  `8520f009…`, and the two sides did not agree with each other; the raw class is
  `internal`); `NaCl.Net` (MPL-2.0, last released 2020-07-24); and six micro-packages with
  378–40 000 downloads and no audit signal.

  **Not claimed: IL2CPP.** Everything above is .NET 10. Per ADR-22's own lesson — `AesGcm`
  compiled and then threw on a device — that is not sufficient, so the survey ships a probe
  instead of a conclusion. `Il2cppCryptoProbe.cs` asserts the same published vectors in a
  built player, reports a throw as a result rather than losing it, is written to Unity's
  profile (C# 9, no `Convert.FromHexString`, which is .NET 5+ and absent from
  `netstandard2.1`), and **every API call it makes was executed on .NET 10 first** so it
  cannot fail to compile on an overload that does not exist. It must be run at
  `ManagedStrippingLevel.Minimal` **and** `High` with the supplied `link.xml`, because only
  the second answers the linker question the Android report raises.

  If adopted, the .NET server takes **only X25519** from the library — .NET 10 already has
  ChaCha20-Poly1305 and HKDF, re-confirmed here by having to disambiguate BouncyCastle's
  `ChaCha20Poly1305` against `System.Security.Cryptography.ChaCha20Poly1305` to compile.

### Added

- **The sealed session is wired into the gameplay hop and proved on a live server.**
  `GAMESERVER_SEALED` / `--sealed`, `off` (default) or `require`. Two values, not three: a
  "preferred" mode is a downgrade attack with a friendly name.
  - The handshake runs between the join reply and the read/write loops, so no frame is
    ever written half-sealed. After it, every frame in both directions is sealed and there
    is no per-message choice and no way back to cleartext.
  - **Every failure closes the connection.** A JSON client is refused before the handshake
    is attempted, because the sealed frame is a binary layout JSON has no room for — which
    means requiring encryption effectively deprecates the JSON encoding.
  - **Proved live, paired, on one image.** With `sealed=off`: 13 cleartext Envelope
    frames, 0 sealed. With `sealed=require`: 6 cleartext (the pre-handshake join) and 11
    sealed. A client that corrupted one byte of its send key after a correct handshake had
    every frame refused and the session closed. A capture of ciphertext alone shows only
    that bytes are unreadable; the pair shows this change made them so.
  - **The join exchange is still readable, by design and now written down.** The handshake
    runs after `MsgJoinToken`, so the token and its reply remain in the clear on that hop.
    Short-lived and single-use, so the exposure is a seconds-long replay window rather than
    a durable credential — but real, and not closed by this change.

### Changed

- **The three conditions on the replay rule now exist on the C# side too.** They were
  implemented in Go first and the asymmetry would have rotted: the forward-jump bound, the
  `RequiresOrderedTransport` assertion that makes a future unordered transport fail closed,
  and rejection counters by cause.
- **A rejected sealed frame is distinguishable in the log from an ordinary disconnect.**
  It previously tore the connection down through the same `IOException` path as a peer
  hanging up, so a security check firing looked exactly like normal traffic — the "a check
  nobody reads is not a check" failure one layer down. It now raises
  `SealedFrameRejectedException` and logs the per-cause counts. The peer still learns
  nothing: the connection simply closes, as it would for any frame-level failure.

### Added

- **`GameServer/Net/Sealed` now carries the real primitives**, via
  **BouncyCastle.Cryptography 2.7.0** — ChaCha20-Poly1305, X25519 and HKDF-SHA256, plus
  HMAC-SHA256 for the handshake binding with `Arrays.FixedTimeEquals` for the comparison.
  **Nothing here implements a cipher, a MAC or a curve.**
  - **Why BouncyCastle for all three when .NET 10 has two.** .NET has `ChaCha20Poly1305`
    and `HKDF` built in and both are measured working on 10.0.10, but it has **no X25519 at
    all**, so BouncyCastle is required regardless. One library means the server and the
    Unity client run the *same* implementation, which removes a class of interop question
    rather than answering it three times. The cost is stated where it will be needed:
    BouncyCastle's AEAD is managed code where .NET's is the platform's and
    hardware-assisted, and swapping `SealedAead` alone is a contained change if it ever
    shows up in a tick profile.
  - **Published RFC vectors** (8439 §2.8.2, 7748 §6.1, 5869 A.1), tampering rejected in
    ciphertext, tag, additional data and length, and low-order X25519 points refused.
  - **A cross-implementation vector** asserting one complete handshake and one complete
    sealed frame against the Go suite, value by value: C# opens the frame Go sealed, and
    C# seals a byte-identical frame from the same inputs. A frame sealed for the other
    direction is refused, which is what proves the two keys are distinct in use and not
    merely in derivation.

### Added

- **`GameServer/Net/Sealed`: the C# half of the sealed wire format**, mirroring
  `shared/sealed` byte for byte — frame layout, nonce construction, the two replay
  validators behind one interface, the handshake transcript, and the refusal policy.
  Normative spec: `backend/docs/SEALED-FRAMING.md`.
  - **Cross-implementation golden vector** for the transcript, matching the Go test. Two
    implementations that each round-trip against themselves can still disagree, and the
    failure is silent: the handshake never completes and nothing names the cause.
  - **`SealedSession` enforces the ordering rule by structure**, not by comment:
    authenticate first, offer the sequence to the replay validator only once the tag has
    proved the header was not forged. A test fails if a forged frame reaches the
    validator, and it was checked against a deliberate mutation reversing the order.
  - The refusal policy encodes the ADR-22 consequence explicitly: a JSON client cannot
    carry a sealed session, so once encryption is required it is **refused**, not served in
    the clear. That effectively deprecates the JSON encoding for any deployment that
    requires encryption.

### Changed

- **`SessionKey` records its superseded purpose** — bytes and golden vector unchanged, but
  the value is now the handshake binding key rather than an encryption key.

> **Nothing here encrypts anything yet.** No cipher, MAC or curve is implemented, and none
> is stubbed: an implementation that "worked" would let every test above it pass while
> proving nothing about the bytes. ADR-22's library choice is still open.

### Added

- **The game server derives a per-session key on every join, and is never sent one.**
  `GameServer.Net.Security.SessionKey` computes
  `HKDF-SHA256(ikm = JOIN_TOKEN_SECRET, salt = jti, info = "cuvara/session-key/v1", L = 32)`
  from the secret it already holds and the `jti` in the token it already verifies, so no
  key material crosses the gameplay hop and none is stored. Held on `Connection.SessionKey`
  so the derivation runs on every real join rather than only in a test.
  - **Cross-implementation golden vector** shared with `shared/sessionkey`'s Go test. Two
    implementations that each round-trip against themselves can still disagree with each
    other, and a disagreement produces no error anywhere — the session simply never forms.
  - `SessionKey.ToString()` renders `[redacted session key]`, and tests assert that
    interpolation, `string.Format` and concatenation cannot leak it — plus one that
    serialises the real `/status` payload and requires no key material in it, since that is
    the surface most likely to grow a field by accident later.
  - Derivation **refuses rather than falling back**: no secret or no `jti` yields an empty
    key, never a weaker one. A negotiable path is a downgrade attack.
  - Nothing consumes the key yet; the AEAD that will use it is a separate change.

### Added

- **The server reports its transport confidentiality posture on every boot, and publishes
  it.** Encryption on the gameplay hop is off by default *twice* — the transport defaults
  to `tcp`, which has no packet-crypt layer, and `TRANSPORT_KEY` defaults to empty — so
  "is this deployment encrypted" was not answerable from any single variable, and a
  deployment that believed it was encrypted and was not had nothing telling it so.
  - `GameServer/Net/Transport/TransportPosture.cs` derives the posture once from
    configuration: transport, whether a key is configured, whether packets are actually
    ciphertext, whether they are authenticated, the cipher in force, whether the listener
    is bound beyond loopback, and a one-line summary.
  - Logged at startup — **at Warning whenever traffic is in cleartext**, Information when
    it is not — and published on `/status` as `transport`, `transport_key_configured`,
    `transport_encrypted`, `transport_authenticated`, `transport_cipher` and
    `transport_posture`.
  - Mirrored as `gameserver_transport_encrypted` and `gameserver_transport_authenticated`.
    **Gauges, not counters**, because a never-incremented counter is absent from
    `/metrics` entirely and a security question must never be answered by a missing field.
  - **What this replaced said nothing about the default.** It warned on exactly two of the
    four combinations — KCP without a key, and a key set on TCP. Plain TCP with no key, the
    stock configuration and the one with no encryption of any kind, produced no log line at
    all. All four now report, and `transport_key_configured` is deliberately separate from
    `transport_encrypted` so that "key set, silently ignored on TCP" is legible rather than
    mistaken for working encryption.
  - **`transport_authenticated` is published while permanently `false`.** The KCP path is
    AES-CFB with a CRC32; a CRC32 is linear and is not a MAC, so a modified packet is not
    detectable. Keeping it as its own field means "encrypted" cannot be read as "safe from
    tampering", and means its becoming true will be a visible event rather than an
    assumption. No cipher changed in this entry — this is reporting only.
  - Verified on live containers in all four transport/key combinations plus a loopback
    bind, checking the startup log, `/status` and both gauges each time.

- **Telemetry on refused input, per reason and per account (security roadmap A1/A2).**
  `ValidationLogic` refused an input and the server dropped it; nothing counted
  rejections, so a client probing the rules left no trace. It does now.
  `gameserver_inputs_rejected_total{reason}` plus `/status`'s `inputs_rejected`,
  `inputs_rejected_by_reason` and `anomaly_*` fields.
- **Reasons are a BOUNDED enum (`InputRejectionReason`), not the validator's strings.**
  Two of those strings embed attacker-controlled values — the rejected vector and the
  target id — so as metric labels they are unbounded cardinality a client can mint on
  demand, turning a detection signal into a denial of service against the thing detecting
  it. Being bounded also lets every series be **primed to zero at startup**, so "no
  rejections" reads as `0` rather than as an absent series; these are alarm counters,
  where absence is the healthy reading and is otherwise indistinguishable from a broken
  scrape (the `send-budget` finding in `docs/METRICS.md`).
- **`InputAnomalyTracker` — a decaying per-ACCOUNT score.** Keyed on the join token's
  user id, so it survives a reconnect; the existing per-connection input budget does not,
  which is what made it a counter of how often someone reconnects. Exponential decay
  rather than a fixed window, so a lag spike fades and only a sustained rate holds a
  plateau.
- **`loadtest -abuse direction|stale|attack` with `-abuse-players N`.** The harness was
  scrupulously well-behaved, which is right for a benchmark and useless for testing a
  detector; these make it generate each rejection pattern deliberately. Abusive players
  are chosen by index so runs are reproducible. The oversized vector is large but
  **finite** — `encoding/json` cannot represent NaN or Inf, so a non-finite vector would
  fail to encode client-side on the legacy json arm and never reach the server.

### Fixed
- **The zero-priming was in the wrong place and silently did nothing.** It ran in the
  `GameMetrics` constructor, one line before `MetricsEndpoint.TryStart` builds the
  MeterProvider — so the measurements had nothing subscribed to the meter and were
  dropped. Every unit test passed (they read the mirrored `long` fields, not the scrape)
  and a live `/metrics` showed **no series at all**. Now `GameMetrics.PrimeCounters()`,
  called after `TryStart`, with `AlarmCountersAreVisibleAtZeroOnlyAfterPriming` guarding
  the ordering. Caught by live acceptance, not by the suite.

### Changed
- **The anomaly score counts only `invalid_direction`, and that is a deliberate
  narrowing.** The first version weighted latency-explicable reasons lightly; its own test
  disproved it — at that weight a player producing an out-of-range attack on every input
  crossed the threshold at 200 rejections, and the test asserting they would not passed by
  a hair. The measured cause is not the obvious one: a plain sum of `0.1` x200 is
  `20.000000000000014` and **overshoots**; what put the real score under the line is the
  decay running before every addition, measured at `19.999998878470578` — short by
  `1.1e-06`, a margin that scales with how fast the machine ran the loop. **No honest baseline
  has ever been measured** — every figure here is from loopback, where the latency that
  produces those rejections does not exist — so a safe-but-meaningful weight cannot be
  chosen. The score answers the one question it can answer honestly: how much input is
  this account sending that the shipped client cannot produce. The rest are still counted
  and published per account, just not treated as evidence.
- **Nothing acts on a player.** A2 offered log / flag / rate-limit / kick; this
  implements flag-and-record. A detector that kicks before anyone has seen its
  false-positive curve gets switched off after the first bad night, and the telemetry goes
  with it. `/status` orders accounts by score rather than by rejection count, because the
  account with the most rejections is usually the worst-connected one.

### Fixed

- **The AOI index was 1.3-2.3x SLOWER than the scan on clustered maps, and the gate was
  waving it through.** The occupancy gate was audited against populations shaped like play
  — hotspot crowds with a roaming tail — rather than the uniform-random layouts it was
  calibrated on. Six layouts the gate admitted ran slower than the brute-force scan it
  replaced, five of them clustered: `4 loose crowds` 0.43-0.45x, `4 crowds + 30% roaming`
  0.50-0.54x, `8 crowds + 30% roaming` 0.55-0.61x, `16 tight crowds` 0.47-0.49x, and
  `uniform spread 500` 0.64-0.65x. Part X's claim that the index is "never slower" was
  false as merged.

  **The cause was not the gate statistic.** The index discovers matches cell-major and must
  emit them scan-major, so it sorts each query's matches back into scan order — and that
  sort was over an array of `EntityView`, a wide struct carrying two object references, so
  every swap copied the whole thing with write barriers. Sort cost grows with matches per
  query, and matches per query is exactly what clustering raises, so the cost landed
  precisely where the population is densest.

  `SpatialGrid.Emit` now sorts an **`int` permutation** and gathers once at the end: 4 bytes
  per swap, each view touched exactly once. Admitted layouts move from **0.41-0.63x to
  0.85-2.25x**, and every layout the gate refuses would indeed have lost.

  **One residual loss is admitted and recorded rather than tuned away**: `4 loose crowds`
  (118 cells, 19.6 matches/query) reads 0.85-0.89x across three runs, with two more
  clustered layouts at parity within noise. Occupancy cannot fix it by moving the threshold,
  because it orders those rows wrongly — 105 cells reads 0.92-1.00x while 118 cells reads
  0.85-0.89x, so the lower occupancy is the better layout. `EstimateCandidateFraction` does
  separate them (the loss sits at 0.108, every winner at 0.086 or below), which is the case
  for revisiting the statistic when there is telemetry to calibrate against.

  Wire output is unaffected — the emitted order is identical, which is what
  `AoiIndexDifferentialTests` asserts. `backend/docs/BENCHMARK.md` **Part XI** has the
  layouts, both ordering strategies side by side, and the recommendation.

- **Part X's published ratios no longer reproduce and are marked superseded.** Re-running
  its own harness unchanged on develop gives 0.39-0.63x where it published 1.07-1.22x.
  Between the two measurements `29aa8d9` added `FacingBrad` and `Action` to `EntityView`,
  widening by 8 bytes the struct the sort was moving — a direct mechanism for a sort-bound
  cost to grow, strongly supported but not isolated (no A/B across that commit is possible,
  because the harness postdates it). The permutation sort makes the sort insensitive to the
  struct's width and recovers the original margins. Part X now carries a pointer saying so
  rather than being silently left to mislead.

  This also settles a loose end Part X flagged as host noise: its `realistic, 400` row read
  `0.63x 1.19x 1.22x` and the 0.63 was dismissed. It was the true value.

- **The downlink budget's default was derived from the wrong number, and the first live
  run against a real server found it.** The stated derivation — "45.9 KB/s per client at
  200 players over 15 Hz is a ~3.06 KB mean snapshot, so 8 KiB is ~2.7x the mean and will
  never engage at a load the server is known to handle" — sized a **peak-bounding cap
  against a delta-weighted mean**. 29 snapshots in 30 are deltas, which name an entity by
  a handle; a keyframe names it by its id string. Measured with 13-character ids:
  **25.9 B/entity on a delta, 40.9 B/entity on a keyframe**.
  - What the default actually does, measured on a server built from `0bc02a3` and driven
    by `loadtest`: it starts shedding at **~200 entities in one observer's AOI** (on
    keyframes only) and starts clipping the steady delta stream at **~317**. 200 entities
    in one AOI is the population BENCHMARK.md's own 200-player figure implies, so the
    "never engages" claim was false at exactly the documented load.
  - The consequence is now stated rather than denied: a shed keyframe makes
    `SnapshotMerger` drop those entities (full snapshots replace the set) until the next
    delta re-introduces them. Live deferral age on those keyframes was **1 snapshot**, so a
    stock server at 200+ AOI entities drops its outermost entities for ~67 ms once per
    keyframe interval — bounded, never wrong state, but a visible edge flicker.
  - **8192 is unchanged.** The mechanism is sound and the artefact is bounded; changing a
    default is a product decision, not a correctness one. What changed is that the number
    is now measured and stated instead of asserted.
  - `TheKeyframeCrossesTheDefaultBudgetBeforeTheDeltaDoes` derives both thresholds from the
    encoder instead of restating them, so the derivation cannot silently rot again. Its
    in-process figure (25.86 B/entity on a delta) matches the live server's 25.7–26.0.

### Changed

- **`MinOccupiedCellsToQuery` stays at 96.** With the sort fixed the threshold is correct on
  clustered layouts too — the crossover sits between 62 cells (0.81-0.88x, refused) and 99
  cells (1.25-1.30x, admitted). The audit's own hypothesis, that tight crowds would be
  *refused* a win they deserved, does not occur: not one gate-OFF layout wins.

### Added

- `AoiClusteredGateBench` — hotspot layouts (crowd count, tightness, roaming fraction) on
  the stock 1000x1000 map, with uniform layouts measured in the **same** harness so the two
  families are comparable without crossing harnesses. Runs the index with the gate forced
  open, so what the gate gives up is visible.

  The pre-fix arm is a **verbatim replica inside the bench**, following Part VII's
  `LegacyStringKeyedDeltaState` precedent, so production carries no benchmark-only switch;
  the bench asserts the replica returns what the scan returns, in the same order, on every
  layout before taking a timing. The two pairs (scan vs shipped, scan vs replica) are
  measured **separately**: interleaving all three arms in one round moved the
  uniform-full-map ratio from 1.76-1.91x to 1.12x, because three working sets evict each
  other where two do not.

- `SpatialGrid.EstimateCandidateFraction` — the mean fraction of the population a query must
  examine, from the cell histogram. Implemented and measured as a candidate replacement for
  occupancy, and **deliberately not adopted**: it is the better predictor (monotone across
  both layout families, where occupancy is not), but once the sort is fixed occupancy makes
  no wrong call on any layout measured, and this costs nine dictionary probes per occupied
  cell per rebuild. Kept as a benchmark diagnostic so the next person to suspect the gate can
  measure rather than argue.

### Added
- **The server produces and ships per-entity facing and action state**
  (`wire.proto` fields 10 and 11). `Locomotion` gains `FacingBrad` and `Action`;
  they live there rather than in a new component because `Locomotion` is already
  fetched by the AOI gather, so they cost no extra `GetSpan` in the hottest loop
  in the server — the exact cost issue #237 removed by trimming that scan.
- **Written wherever a position is advanced**: `InputHandler.ProcessInput` (packet),
  `InputHandler.ApplyHeldMovement` (coasting — without it an entity would report
  Idle on most ticks and the animation would stutter at the client's send rate),
  and on attack and death. Facing is derived from the RAW input direction, not the
  position delta: the delta is post-clamp, so a player walking into a map bound
  would otherwise be reported as facing along the wall instead of into it. Facing
  PERSISTS when an entity stops, so a character that halts keeps looking the way
  it was going instead of snapping to east.
- **Both fields are in `SnapshotDeltaState.SentView`'s change comparison**, which
  is the only thing deciding whether a delta resends an entity. An entity that
  turns on the spot, or starts attacking without moving, changes nothing else —
  so omitting either would have produced a client rendering a stale facing and a
  stale animation until the next keyframe, up to 30 ticks later, with no error on
  either side. `FacingAndActionTests` pins both cases.
- **`GameServer/Net/FacingCodec.cs`** — the biased binary-radian codec, mirroring
  `shared/messages/facing.go`. Deliberately NOT in `Shared.GameLogic`: encoding a
  direction needs `MathF.Atan2`, which ADR-10 forbids there as
  implementation-defined across NativeAOT x64 and IL2CPP ARM64. The client only
  ever needs the decode half, so no `Atan2` has to agree across runtimes.

### Changed
- **`SnapshotByteIdentityTests` digests rebaselined** for the two new fields, with
  the previous values kept in comments per the existing convention. The scenario's
  players move, so they now carry a facing and an action varint; entities that
  never move carry neither, because both fields reserve zero and proto3 elides it.
- **`snapshot_merger.json` gains two cases** — one where only facing and action
  change across a delta (which every pre-existing case would have passed while
  dropping both fields), and one pinning that an omitted field is ZEROED by the
  whole-struct merge rather than preserved, since that is the behaviour every
  consumer's "keep the last value" rule exists to compensate for. The fixture's
  `SnapEntity` also gained `speed`, which these vectors had never covered at all.

### Added
- **The game server refuses a version-mismatched client with
  `protocol_version_mismatch`.** The join handshake now checks
  `JoinTokenRequest.ProtocolVersion` (`WireProtocol.CheckProtocolVersion`) before
  verifying the JWT, and answers `JoinTokenResponse{Ok:false,
  Error:"protocol_version_mismatch"}`. Checked INDEPENDENTLY of the gateway's
  check on `MsgAuth`: under ADR-3 these are two connections to two separately
  deployed processes, the gateway never carries a snapshot, and it is this hop a
  version disagreement actually corrupts.
- **`WireProtocol.ProtocolVersion` (currently 1)**, `ProtocolVersionUnversioned`,
  `ReasonProtocolVersionMismatch` and `CheckProtocolVersion`, mirroring
  `shared/messages` in Go and `Runtime/Protocol/WireProtocolVersion` in the Unity
  client. No language can be authoritative for the other two, so each pins the
  value and asserts it by test.
- **`GAMESERVER_MIN_PROTOCOL_VERSION` / `--min-protocol-version`** (default 0,
  which also admits a client advertising nothing) and
  `ServerOptions.MinProtocolVersion`.
- **`HandshakeRejectReason.ProtocolVersion`** and the counter
  `gameserver.handshakes.unversioned`. The new reject reason is deliberately
  distinct from `malformed`: the frame parsed perfectly, and telling the two apart
  is the difference between "a client is broken" and "a rollout is skewed".
- **`JoinTokenResponse` echoes the server version on rejections too**, unlike
  `tick_rate` — a client refused for a mismatch has to be told which version it
  failed against, or the refusal is as opaque as the parse error it replaces.

### Fixed
- `scripts/admission-probe.py` pool check read the pending-handshake gauge **after** a
  sequential per-socket EOF scan; with the production defaults (256 slots, 5 s deadline) the scan
  outlived the deadline, the accepted sockets had already timed out, and the check reported
  `pending gauge=0 (want 256)` against a correct server. The gauge is now sampled right after the
  connects and the surplus is found with one `select()` pass. Verified against the merged develop:
  `257 idle conns: 1 closed at accept, pending gauge=256, pool_full +1`.
### Documentation
- **ADR-21 records the transport-confidentiality posture, and corrects a survey finding that
  said the game link is unencrypted.** It is not. `Net/Transport/KcpCrypto.cs` implements
  AES-256-CFB packet encryption compatible with `github.com/xtaci/kcp-go/v5`'s
  `NewAESBlockCrypt`, symmetric with `backend/shared/transport/crypto.go` down to a shared
  HKDF domain string, fail-closed on a wrong key. The accurate finding is narrower: it is
  **off by default twice** — the transport default is `tcp`, which has no encryption path at
  all, and the key variable defaults to empty, which means plaintext — and a **pre-shared key
  is not a session key**. Every client holds the same static secret, so it resists a passive
  network observer and not a player, and rotating it is a simultaneous redeploy of both sides
  rather than a rollout. CFB with a linear CRC32 is confidentiality, not authentication; the
  CRC is not a MAC, which matters to anyone reasoning about an active attacker rather than an
  eavesdropper.

  Deferred rather than fixed: every current environment is localhost or LAN, and the hosting
  shape above dev is unsettled (ADR-15/16), so choosing an AEAD and a key exchange now means
  choosing them twice. This is also the one gap where a plausible-but-weak implementation is
  **worse** than the honest plaintext default, because it moves the system from known
  unprotected to believed protected.

  **No code changes.** One prerequisite in that ADR does not wait on the deferred decision and
  is not done here: the server does not report which transport it speaks or whether a key is
  in force, so a deployment that believes it is encrypted and is not has nothing telling it so.

- **A uniform spatial index for the AOI gather, gated on population spread.**
  `SpatialGrid` is rebuilt once per gather scope and queried once per viewer, and the
  snapshot gather takes it when the population occupies at least 96 cells. Measured
  **1.9-2.4x faster on the stock 1000x1000 map at 200 players** and **3.7-4.0x at 1600
  entities**, at parity when the population is clustered, and never slower.
  `backend/docs/BENCHMARK.md` **Part X** has the full sweep, the calibration behind the
  threshold, and the two methodology fixes that changed numbers.

  **This is the second attempt; the first one lost.** Part V measured a uniform grid at
  2.8x *slower* and reverted it, because the scan's cost is composing a struct per match
  and that index composed through seven random-access lookups per match. What changed is
  issue #237: the gather's product is now the 7-field `EntityView`, small enough to store
  **inside** the index, so composition happens once per entity during the O(n) rebuild
  instead of once per match per viewer — at 200 viewers averaging 15 matches, 3 000
  composes replaced by 200.

  **Provenance, stated because the numbers are persuasive and the provenance is not.**
  Part VII's caveat has two clauses — re-measure against post-#237 numbers, "and only if
  AOI cost resurfaces as a bound". The first is satisfied; **the second is not and has not
  been**. Nobody measured AOI cost resurfacing as a bound; this was rebuilt because the
  work was assigned, on a Big-O argument, which is the reasoning Part V exists to stop.
  What makes it safe to ship regardless is the gate: below the threshold the change is
  inert rather than negative. It is a scale-readiness change with a measured floor of
  parity, not a response to an observed bottleneck.

  The gate is on **occupied cells, not entity count**: a query visits at most a 3x3
  neighbourhood, so spread predicts the win and count does not — Part V's dense-400 row
  loses while its sparse-200 row wins. It is a performance decision only; both paths return
  identical entities in identical order. A falling-back world builds no index at all (the
  decision is carried from the last rebuild and re-probed every 64 gathers), because gating
  after the rebuild still paid for it and measured 0.82-0.91x on exactly the densities that
  fall back.

- `AoiIndexDifferentialTests` — the index against the brute-force scan over randomised
  populations and every case that breaks a naive grid: radius-boundary entities (a full
  360-degree ring), diagonal neighbour cells, cell edges from both sides, duplicate
  positions, everything in one cell, negative coordinates (where truncation and flooring
  disagree), far-out-of-bounds positions, zero and huge radii, an empty world, a single
  entity, the overflow contract, and the parallel gather on four workers. Asserts identical
  **order** as well as membership — order is wire-visible, because the delta encoder interns
  entity ids in AOI arrival order — and cross-checks against `Shared.GameLogic`'s
  `AoiLogic.GetNearbyEntities`, the rule the Unity client predicts with.

- `AoiIndexBench` — the committed A/B harness behind Part X, stating its clock
  (`Stopwatch`). Part V's harness was never committed, which is what made its absolute
  microseconds the one figure class the #153 clock audit could not trace.

- **Exact-boundary tests, on all three copies of the AOI predicate** — the indexed cell
  walk, the index's full-sweep fallback, and the brute-force scan. Entities are placed
  where `DistanceSq == radiusSq` holds **exactly** in float (Pythagorean triples and
  axis-aligned points at integer coordinates), and each test asserts that premise about
  itself before asserting inclusion.

  This closes a real gap rather than adding coverage for its own sake. The previous
  360-degree "boundary ring" was built from `cos`/`sin`, so its points landed *near* the
  radius and never on it — the set of floats satisfying the equality exactly is
  measure-zero. Flipping the indexed path's comparison from `>` to `>=` therefore left the
  entire suite green. Verified by mutation: `>=` at the cell walk now fails exactly
  `ExactBoundary_OnTheIndexedCellWalk_IsInclusive`, `>=` at the fallback fails exactly
  `ExactBoundary_OnTheFullSweepFallback_IsInclusive`, and each leaves the other passing —
  which also confirms the two tests reach the two branches they claim to. The bug this
  would have shipped is an entity at exactly the AOI radius flickering at the edge of
  view, which presents as a network fault and gets debugged in the wrong layer.

### Changed

- `EcsWorld.ReadAll` / `ReadAllParallel` rebuild the spatial index at the top of the scope
  and tear it down on exit. The rebuild is whole rather than incremental, deliberately:
  positions are written from the input handler, the enemy move system and the
  spawn/reconnect path, and an incremental index would have to intercept all of them
  forever. A missed write does not throw — it leaves an entity in the wrong bucket, and the
  symptom is a player who vanishes from someone else's screen.

  Under `ReadAllParallel` the index is built by the owner before any worker is woken and
  released only after every worker has rendezvoused, so workers see a structure that is
  complete and never mutated. Per-query scratch is thread-static rather than instance state,
  which shared scratch would have made a data race.

- `Shared.GameLogic` is **untouched**. `AoiLogic.GetNearbyEntities` remains the brute-force
  definition of visibility and is now also the differential test's oracle: a client has one
  observer and nothing to amortise a per-tick index build against, so an index there would
  be cost with no benefit. Client and server still agree on visibility because they run the
  same predicate — the index only chooses which entities to test.
- **Per-connection downlink budget on the snapshot send path**
  (`--max-snapshot-bytes` / `GAMESERVER_MAX_SNAPSHOT_BYTES`, default `8192`, `0`
  disables). The AOI radius was the only thing bounding a snapshot, and a radius
  bounds *area*, not population: a crowd inside one observer's circle produced a frame
  as large as the crowd, per client, per tick. There was an input-side flood guard
  (`GAMESERVER_MAX_INPUTS_PER_TICK`) and nothing on the downlink.
  - Enforced **inside** `SnapshotDeltaState`, not in front of it. A filter that
    decided what to send after the encoder decided what the client knows would drop an
    entity from the wire while `_lastSent` recorded it as delivered — the client wrong
    about it until the next keyframe, with nothing reporting an error. Instead
    `_lastSent` and `_handles` are written only after the bytes are appended, so a
    deferred entity leaves both untouched: it stays dirty and is re-offered, and it is
    never given a handle, so no handle can reach the wire without its binding.
    Despawns follow the same rule — a key leaves `_lastSent` only if its id was
    actually written into `removed`.
  - **Priority**: the observer's own entity (the reconciliation anchor, never
    deferred) → despawns (a ghost is wrong state, not stale state) → longest deferral
    first → nearest first → AOI index. Strict oldest-first plus a floor that always
    emits the top candidate bounds the longest deferral by the number of dirty
    entities in the observer's AOI, independent of session length.
  - **Byte-identical when it does not bite**: `0` runs the pre-budget encoder
    unchanged, and a configured-but-unexceeded budget emits in AOI order with the same
    bytes — asserted tick by tick. Re-ordering happens only on a snapshot that sheds.
  - Applies to **Protobuf connections only**; every byte figure in the encoder is a
    protobuf size and a JSON frame is several times larger, so a JSON stream stays
    bounded only by the AOI radius (stated limitation — ADR-9 legacy encoding).
  - The deferral bound is stated precisely, because testing it corrected it: the
    "longest wait is the size of the dirty set" claim holds only while the budget is
    spent on entity updates alone. The floor guarantees one candidate per snapshot and
    the observer's own entity is priority 1, so under a despawn backlog that slot goes
    to self every tick and other dirty entities additionally wait for the backlog to
    drain — measured at 63 ticks against a dirty set of 6. Still finite and still
    independent of session length (the high-water mark stops moving once the backlog
    drains, asserted), but not the dirty-set figure, and `max_shed_age` will show the
    larger one during heavy AOI churn.
  - Deferral records are pruned against the visible set each snapshot. Without that,
    an entity that is new, is deferred before it is ever sent, and then leaves the AOI
    never becomes a despawn and its record survives for the life of the connection —
    a slow per-connection leak on any map whose spawns churn at the edge of a circle.
  - `Shared.GameLogic` and `wire.proto` are untouched: deferral is invisible in the
    protocol and an existing client needs no change. `docs/API.md` gains a normative
    "Downlink budget" section saying so.
- **Counters for the budget**, in Prometheus and on `/status`:
  `gameserver_snapshots_bytes_total` (real socket bytes, envelope included — the
  figure ADR-7's `< 50 KB/s` per-client threshold is about),
  `gameserver_snapshots_entities_shed_total`,
  `gameserver_snapshots_removals_deferred_total` (should stay flat at zero) and the
  `gameserver_snapshots_max_shed_age` gauge, plus `max_snapshot_bytes` on `/status` so
  the others can be read against the cap that produced them.
### Documentation
- **`backend/docs/ROADMAP-SECURITY.md` plans the work ADR-21 deferred, and separates it
  from anti-cheat, which is a different problem.** The roadmap was commissioned as "the
  security task, because it is anti-cheat"; those are two problems and conflating them
  spends the budget in the wrong place. **A cheater is a legitimate player** who holds the
  client, the session and any key shipped inside the client, so transport encryption stops
  sniffing, tampering and third-party replay — and stops no speed hack, teleport, cooldown
  bypass or modified client, because every one of those is produced by the endpoint that
  holds the key.

  Records what already defends the game, because it makes the remaining work narrow rather
  than foundational: `MovementSystem` integrates `direction * speed * dt` from the server's
  own speed stat and *"never on how many input packets a client sends"*, `ResolveDirection`
  normalises the input vector, `ValidationLogic` rejects dead-entity and malformed input and
  defers attacks to `CombatLogic.ValidateAttack`, and `MaxInputsPerConnection` bounds the
  uplink. Server authority on movement is the single most important anti-cheat property and
  it is already true.

  Ranks six anti-cheat gaps, recommending **rejected-input telemetry and a per-account
  anomaly budget first** — days of pure server-side work, no protocol change, and nothing
  later can be tuned without them. Client-side anti-cheat is explicitly ranked last: high
  effort, defeated once and then defeated for everyone.

  For transport confidentiality it records the design insight that removes the expensive
  part: **the gateway is already a trusted key distribution point** (ADR-3), so it can mint a
  per-session key alongside the JoinToken — no Diffie-Hellman, no certificates, no extra
  round trip, and no key in the client binary to extract. Four library options are compared
  with concrete trade-offs; the recommendation is the **built-in .NET/Go AEAD**, because it
  adds no dependency (decisive, since a UPM package cannot declare a scoped registry) and is
  hardware-accelerated. Its go/no-go is stated as an open question rather than an assumption:
  **`AesGcm` availability under IL2CPP must be verified by a real build**, with libsodium as
  the fallback and BouncyCastle rejected for the per-packet path on performance.

  Sequenced so that step 1 — reporting which transport is in use and whether a key is in
  force — depends on none of the decisions above and can ship immediately.

  **Updated the same day with a measurement that overturned its own recommendation.** A probe
  run in Unity 6000.3.9f1 batchmode (`Mono 6.13.0`) found `AesGcm` **compiles and then throws
  `PlatformNotSupportedException`**, and `ChaCha20Poly1305` does not exist in that BCL profile
  at all. That is the worst failure mode available, because it type-checks: an implementation
  written against it passes review and compilation and fails on a player's device. `Aes` and
  `HMACSHA256` are both present and working — the primitives `KcpCrypto` already uses.

  The recommendation moves to **AES-CTR + HMAC-SHA256, encrypt-then-MAC**, built from those
  measured-present primitives: no dependency on any side, available everywhere Unity ships,
  and authenticated, which is the actual defect. Its cost is that the composition must be got
  exactly right, so shared cross-implementation test vectors are named as the deliverable
  rather than an afterthought — a wrong encrypt-then-MAC still round-trips against itself.

  Also records the asymmetry that makes this affordable: **a client handles ~35 packets/s and
  a server thousands.** At the measured 155 us per 1200-byte packet a client spends ~0.5% of
  one core, so software crypto is not a client problem; the constraint is that both ends must
  speak the same construction, and the client is the end with no AEAD. The 155 us is a naive
  implementation on a loaded machine and is labelled an upper bound, not a benchmark. The
  measurement is Editor Mono; the same result is expected under IL2CPP and is explicitly
  marked unconfirmed pending one player build.

### Fixed
- **Kill rewards are retried under a stable batch id and never dropped** (audit
  2026-09-07 F06, P1). `KillRewardBatcher` minted a fresh GUID per send and dropped any
  batch whose answer never arrived, because without server-side deduplication a retry
  could double-grant. Nakama's `reward_kills` now files a receipt per `batch_id` in the
  transaction that grants the gold (`backend/nakama` Unreleased), so the batcher cuts
  each batch **once** — id assigned when it is cut from the pending count, kept for
  every retry — and re-sends on `NotGranted`, `Unknown` (timeout / transport failure)
  and the new `Partial` outcome alike, with per-killer exponential backoff (flush
  interval doubling to 60s). Kills that arrive while a batch is outstanding form a new
  batch and are never merged into an id that may already be filed at Nakama with the
  smaller count. `DroppedKills` is gone (nothing is dropped); `PendingKills` and
  `RequeuedBatches` replace it.
- **Backlogs above Nakama's 1000-kill cap are split** (F07). A killer's pending count
  is cut into batches of ≤ `DefaultMaxKillsPerBatch` (1000), each with its own stable
  id, so a backlog accumulated during an outage is always sendable once Nakama is
  back. If Nakama nevertheless answers code 11 (`OUT_OF_RANGE`, nothing granted) the
  batch is halved under new ids.
- `NakamaClient.RewardKillsAsync` now reads the response body: `status: partial`
  (gold granted, leaderboard failed) maps to `KillRewardOutcome.Partial`, a non-2xx
  with error code 11 to `TooLarge`; a 2xx without a `status` field (older plugin) is
  still `Granted`. `HttpRequestException` is now `Unknown` rather than `NotGranted` —
  the distinction no longer changes the retry decision, and a reset after delivery is
  indistinguishable from one before it.

### Changed
- **Sender-side durability was considered and not built.** Kills recorded (or cut into
  batches) that Nakama has not yet acknowledged live only in memory: a game-server crash
  loses at most the last flush interval of kills per killer plus whatever is backed off
  during a Nakama outage. `IPlayerStore` is a fixed `PlayerState` record over a
  migrated Postgres schema, so a durable pending record would be a new table,
  migration and store method for a loss window that is already bounded and
  gold-only. Documented in `docs/DESIGN.md` ("Kill rewards are exactly-once per batch
  id") rather than papered over.
- `KillRewardBatcher` gains a constructor overload with `maxKillsPerBatch` and a
  `TimeProvider` (test seams); the production call in `GameServer.cs` is unchanged.

### Tests
- `KillRewardBatcherTests` rewritten around the new contract (15 tests): same batch id
  across retries for NotGranted / timeout / partial; timeouts never dropped across
  repeated retries; backoff holds a batch until its slot; 999/1000/1001/2500 kills →
  1/1/2/3 batches under the cap with distinct ids; split batches keep their own ids
  across retries; kills arriving during a flush form a new batch; code 11 splits under
  new ids; one killer's failure does not hold back another; legacy body without
  `status` is granted.
### Added

- **Bounded, deadlined join handshake** (workspace audit F03). The accept loop now
  takes a slot in a bounded pending-handshake pool before starting a handler
  (`GAMESERVER_MAX_PENDING_HANDSHAKES`, default `256`; beyond it the socket is closed
  at accept with no reply), and the handler reads the first frame under an absolute
  deadline linked to host shutdown (`GAMESERVER_HANDSHAKE_TIMEOUT_MS`, default
  `5000`). Idle sockets, partial length prefixes and partial bodies unwind at the
  deadline; a first frame that is not a well-formed `MsgJoinToken` is refused
  immediately; stopping the host cancels every pending read. The accepted transport is
  disposed on every exit path — previously a throw before the session `Connection`
  existed left it with no owner. New `HandshakeGate`; new flags
  `--max-pending-handshakes`, `--handshake-timeout-ms`.
- **Atomic capacity admission** (`AdmissionController`). A capacity slot is reserved
  under one lock *before* the awaited player-store load and committed under the same
  lock when the connection registers; the reservation is released on every failure
  path. N concurrent joins against one free slot now admit exactly one — before, every
  join in flight during the load saw the same slot. A user rejoining over their own
  still-open connection **replaces** it and takes no second slot (previously refused
  as `"Server is full"` at capacity); a user in the reconnect hold window is not an
  occupant and rejoins on one slot.
- **Bounded input ingestion** (workspace audit F04). Movement-only inputs coalesce
  **at ingest**, in place, newest wins — a movement flood occupies one queue slot.
  Inputs carrying an attack target stay distinct and in order, budgeted per
  connection per tick drain (`GAMESERVER_MAX_INPUTS_PER_TICK`, default `32`) and by a
  world-wide queue cap (`GAMESERVER_MAX_PENDING_INPUTS`, default `0` = capacity ×
  budget). `EcsWorld.PushInput` gains an `InputIngress` overload returning
  `InputIngestResult`; `Connection.Ingress` owns the per-connection state. New flags
  `--max-inputs-per-tick`, `--max-pending-inputs`.
- **One map transfer per connection.** A second `MsgTransferMap` while one is running
  is answered `TransferMapResp{ok:false, error:"transfer already in progress"}` from the
  send queue and counted. `Connection.TryBeginTransfer` / `EndTransfer`.
- **Metrics and `/status`**: `gameserver_handshakes_pending` (gauge),
  `gameserver_handshakes_rejected_total{reason=pool_full|timeout|malformed}`,
  `gameserver_inputs_dropped_total{reason=connection_budget|queue_full}`,
  `gameserver_inputs_coalesced_total`, `gameserver_transfers_rejected_total`; `/status`
  fields `handshakes_pending`, `handshakes_rejected`, `inputs_dropped`,
  `transfers_rejected`. All separate from `players_online`.
- **Tests** (+26): `AdmissionControllerTests` (concurrent reservations, replacement,
  release, commit refusal, `HandshakeGate`), `HandshakeHardeningTests` (idle, pool cap,
  partial prefix, partial body, malformed, wrong first message, shutdown cancels),
  `AtomicAdmissionTests` (12 concurrent joins vs capacity 3 admit exactly 3 with the
  store seeing only 3 loads; fast-rejoin at capacity 1; rejoin during hold; aborted
  join releases), `InputIngestionTests` (ingest rules on `EcsWorld`; live flood from one
  connection stays inside the bound while a second connection's input is acked in the
  snapshot stream; concurrent transfer rejected). Shared `HardeningHarness`.

- **Live probe** `scripts/admission-probe.py` (python3 stdlib, no deps): against a
  running server, checks idle close at the deadline, pool cap (`N+1` idle sockets),
  partial/malformed frame handling with the pending gauge returning to baseline, and
  an input flood from one authenticated player while a second player's input is
  still acked — PASS/FAIL per check, non-zero exit on failure. Documented, with
  reference output from a live run, in the new `docs/RUNBOOK.md`.

- **Measured downlink-budget behaviour in `docs/DESIGN.md`** — a table of downlink
  bytes/s per client, entities shed, max deferral, despawns deferred and client resyncs at
  budgets from off down to 512 B, taken from a live server at 300 AOI entities and 10
  players. Halving the cap roughly halves the downlink (118 033 → 7 570 B/s/client);
  despawns deferred and client resyncs were **0 at every budget**, i.e. no client ever saw
  an entity handle without a binding under sustained shedding.
- **A note in `docs/METRICS.md` that a never-incremented counter is absent from
  `/metrics` entirely**, not zero — so on a healthy server the two shedding counters and
  `gameserver_resyncs_total` are missing, which in a dashboard is indistinguishable from a
  broken scrape or a build without the feature. `/status` always publishes them as plain
  zeros and is the surface to alert from. Verified live.

### Changed

- `Connection.ReadOneAsync` / `WriteOneAsync` take an optional `CancellationToken`
  linked with the connection's own — the handshake deadline rides it.
- The accept loop's handler task is started with `CancellationToken.None`: started
  with the host token, an accept racing shutdown could skip the handler and leak the
  pool slot and the transport.
- Capacity-refusal log line reports `{Occupancy}/{Capacity}` (connected + reserved)
  instead of the raw connection count.

### Docs

- `docs/README.md` configuration table: four new rows, capacity row describes the
  atomic/replacement semantics. `docs/METRICS.md`: new `/status` fields and
  Prometheus series. `docs/API.md`: handshake deadline and pool on `join_token_resp`,
  `"transfer already in progress"` in the transfer error table. `docs/DESIGN.md`:
  "Admission hardening" section with the decisions (holds do not retain slots;
  deadline excludes the store load; source-IP controls deliberately not done).
### Documentation

- Add the 2026-09-07 workspace reliability and performance audit, covering backend,
  Unity integration and resolved Cuvara packages, with prioritized findings,
  implementation stages and explicit validation limitations. Prioritize built-in
  Nakama APIs, including evaluating conditional storage plus MultiUpdate for
  reward deduplication, before custom infrastructure. No runtime changes.

## [0.9.0] - 2026-09-05

### Added

- **Golden vectors for AOI and SnapshotMerger** (ADR-10, #263). Two new fixture
  files (`Shared.GameLogic/GoldenVectors/aoi.json` — 13 cases, `snapshot_merger.json`
  — 11 cases) and their xUnit test runners. AOI vectors cover inside/outside/boundary,
  diagonal distance, negative coords, zero radius, and buffer overflow counting.
  Merger vectors cover keyframe replace, delta upsert/add/remove, tick monotonicity,
  reset, and multi-step accumulation. Total golden vectors: 91 → 115.

- **`LoadTestSpawner` — server-synced entity load testing** (`LOADTEST_ENTITIES=N`).
  Bulk-spawns N entities at startup in a uniform disc within AOI radius 40, orbits
  them every tick so every connected client receives position deltas on every
  snapshot. Mutually exclusive with `EnemySpawner` — the composition root picks one.
  Entities use the existing `EnemyAi` tag and `writer.Spawn` API, so the snapshot
  encoder, delta encoder and client renderer handle them with zero protocol changes.
  `LoadTestBulkSpawnSystem` runs once (guarded by `LoadTestState.Spawned` singleton),
  `LoadTestOrbitSystem` runs every world tick via chunk-visiting `OrbitBody` struct.
  Measured: 1000 entities spawn in 2ms, server holds 60Hz tick, 3 clients receive
  all 1000 entities at 674 FPS via 14 snapshots/s.
- **Duplicate-login kick — the consumer half of ADR-20.** A user who logs in
  again is no longer left with a live gameplay connection here (the gap ADR-17
  recorded after #211): `RedisKickConsumer` reads `session_superseded` events
  from the shared `events:kick` stream through this server's OWN consumer group
  (`gs:{server_id}`, ACK after handling, created at `$`, destroyed on graceful
  dispose so retired server ids leave nothing behind in a `noeviction` Redis),
  filters by `server_id`, and hands matches to
  `GameServerHost.KickPlayerAsync`. The kick is **jti-matched**: each
  connection remembers the join-token jti it authenticated with
  (`Connection.JoinJti`), and only the connection holding the event's jti is
  touched — a late or redelivered event can never kick the newer login.
  Teardown is the transfer shape (#230): save, `MsgKick` +
  `MsgDisconnect` (both `reason=duplicate_login`, the gateway's two-frame
  contract), entity removed, gauge balanced once, connection closed — and **no
  reconnect hold**, because the kicked login's token is spent
  (`Connection.Kicked` makes the handler's `finally` skip its teardown, like
  `Transferred`). A user with no live connection is left alone, holds included.
  Wired in `Program.cs` when `REDIS_ADDR` is set; failure to start is loud and
  non-fatal.
- **The consumer pins RESP2.** SE.Redis v3 negotiates RESP3, and miniredis (the
  E2E suite's in-process Redis) accepts `HELLO 3` but answers `XREADGROUP` in
  RESP2 array shape — which SE.Redis under RESP3 silently parses as an EMPTY
  result: the consumer polls forever and every kick is lost with zero errors.
  XREADGROUP parsing is the one thing this connection's correctness rides on,
  and RESP3 buys it nothing here.
- **Observability**: `gameserver_players_kicked_total` counter (also mirrored
  as a plain property for tests), `/status` fields `players_kicked` and
  `kick_consumer`, a startup `Kicks:` config line, and one info line per kick —
  documented in `docs/METRICS.md`; the `session_superseded` payload contract in
  `docs/API.md`. Tests: `DuplicateLoginKickTests` (jti match, idempotent
  redelivery, stale-event-vs-new-login, no hold),
  `KickEventParseTests` (malformed payloads never throw),
  `KickConsumerRedisTests` (SkippableFact against the ephemeral Redis
  container: dispatch/filter/ACK, `$` start, crash-restart PEL drain, group
  destroyed on dispose).
- **`TickAllocationBench` — allocated bytes as the tick-path proof metric**
  (`GameServer.Tests/Bench/TickAllocationBench.cs`, gated on `BENCH_TICK=1`
  like the other benches). The module has carried "no allocations in hot
  paths" since its first `CLAUDE.md`; this is the first committed instrument
  for the rule, chosen because it is the one hot-path metric this host can
  measure deterministically — tick p99 swings 3.3× with co-tenant load
  (ADR-7), allocated bytes do not. Three facts: a per-phase breakdown of
  `TickOnce` (same rig and entry points as `TickBreakdownBench`, plus attack
  inputs so the combat branch is measured), an isolation of the write task's
  encode path, and a micro for the parallel-region dispatch.
  `BENCH_ALLOC_WARMUP` varies the warm-up, which is what separates ramp
  allocation (buffer high-water growth, decays to zero) from steady-state
  allocation. Measured verdict, now in `docs/BENCHMARK.md` Part VIII: the
  steady-state tick thread allocates **0 B/tick** in every phase; the only
  whole-tick residue is 96–144 B once per enemy wave (the two id strings a
  spawn mints — content creation, not tick overhead), and the write path's
  floor is the 32 B/frame `ByteString` wrapper in `SnapshotFrameWriter`,
  attributed exactly and deliberately kept (removing it means hand-rolling
  envelope tags, which that file's own doc rejects as wire risk).

- **`RedisEventStream` — cross-server events are finally published** (ADR-5
  follow-up). A Redis Streams-backed `IEventStream`
  (`GameServer/Events/RedisEventStream.cs`) that XADDs into `events:game` with
  the Go publisher's exact contract (`backend/shared/storage/redisstore/stream.go`):
  key = `events:` prefix + logical name `game`, exactly two entry fields
  `type`/`payload`, and `MAXLEN ~ 30000` approximate trimming (Go's
  `DefaultStreamMaxLen` — both sides publish into the same stream, so they must
  trim to the same bound). Selected in `Program.cs` by `REDIS_ADDR`, the same
  switch as the server registry, over the same connection semantics
  (`RedisServerRegistry.BuildOptions`: `AbortOnConnectFail=false`, multiplexer
  reconnects by itself) but on its OWN multiplexer, so registry drain and event
  flush keep independent shutdown lifetimes. `REDIS_ADDR` unset keeps the Noop.

  The publisher can never stall or throw into the game loop: `PublishAsync` is
  one bounded-channel write (4096, the #249 shape) and a background drain task
  does the I/O — retrying each XADD up to 3 attempts with short backoff, then
  dropping. A full queue drops OLDEST first. Every loss is counted, never
  silent: `gameserver_events_dropped_total` and
  `gameserver_events_publish_failures_total` on `/metrics`, plus
  `event_stream` / `events_dropped` / `event_publish_failures` on `/status`
  (docs/METRICS.md). Tests: queue bounding, drop-oldest ordering + counting,
  never-throw on a dead sink, retry-on-blip, dispose-flush (no Redis needed);
  wire contract, consumer-group read-back and MAXLEN trimming against a real
  Redis via `RedisFixture` (`[SkippableFact]` — skip only when docker is
  genuinely absent).

### Fixed

- **72 B/tick allocated on the tick thread in the parallel-gather
  configuration, now 0** (`GameServer/World/EcsWorld.cs`; measured before and
  after by `TickAllocationBench.ParallelRegionAllocationMicro`). With
  `--gather-workers` engaged (500+ viewers), every `ReadAllParallel` dispatch
  allocated twice: a fresh `Exception?[]` of failure cells per region (40 B) —
  replaced by one array per world at slot capacity, cleared per region, shared
  under the same single-dispatcher assumption the pool's own fields already
  rely on — and, less obviously, a 32 B closure display class charged by
  `EnsureStarted`'s loop *on the `continue` path*: the compiler allocates a
  closure's display class at the entry of the scope declaring the captured
  variable, so the once-per-world `new Thread(() => WorkerLoop(...))` cost
  every dispatch that merely verified the thread was already running. Thread
  creation moved to its own `StartWorker` method, entered only when a worker
  genuinely starts; its doc comment explains why it must stay a separate
  method. `UpdateComponentsParallel` shared both allocations and both fixes.
  No behaviour change: failure aggregation, rethrow order and wire output are
  identical, and the byte-identity suites, golden vectors and full test suite
  (892 passed / 20 skipped) pass unchanged.

- **`EventPublisher` published to the wrong logical stream name.** The literal
  was `"game_events"`, which the storage-layer prefix would have turned into the
  Redis key `events:game_events` — a stream nothing consumes. The Go contract
  (`constants.GameEventStream`) is `game`, i.e. key `events:game`, the stream
  the gateway's relay subscribes to. Harmless only while the sink was the noop;
  it became load-bearing the moment a real publisher existed, so the name is now
  the constant `EventStreams.Game` and the Redis round-trip test asserts
  `events:game_events` does not reappear.

### Changed

- **The out-of-range attack rejection is now the named constant
  `CombatLogic.OutOfRangeRejection`, and the measured distance is logged again —
  behind the Debug guard** (#249 follow-up — `Shared.GameLogic` 0.3.1, tag
  `sgl-v0.3.1`). #249 part 1 replaced the interpolated message (a `MathF.Sqrt`,
  two float formats and a string allocation per rejection on the tick thread
  inside the world write lock — and out-of-range is the *normal* answer to an
  auto-attacking client closing distance) with a plain literal, which dropped the
  distance detail entirely. This change names the constant as the contract and
  restores the distance in `InputHandler`'s Debug-guarded rejection log, computed
  only when the guard passes (recognised via `ReferenceEquals` with the
  constant). `/status last_attack_rejection` reads `target out of range` with no
  numbers. Golden vectors on both repos assert only that prefix, so no fixture
  changed.

### Fixed

- **The write task can no longer claim an AOI buffer while the tick thread is
  refilling it** (#247). `GatherSnapshotView`'s coalescing branch left
  `_snapshotPending == true`, released `_snapshotLock`, and then rewrote the staged
  buffer — a `TakePendingSnapshot` landing in that window handed the encoder the very
  array being refilled, producing frames that mixed tick N and N+1 rows and advanced
  `_lastSent` from the mixed view (an entity frozen or mis-positioned for up to a
  keyframe interval). Triggered exactly when `SnapshotsCoalesced` was incrementing,
  i.e. under the load where it hurt most. The coalescing branch now reclaims the job
  (clears the flag) before releasing the lock; a claim inside the window misses via
  the existing surplus-marker path and the second lock republishes. Pinned by
  `SnapshotCoalesceRaceTests`, which drives a claim at the exact instruction boundary
  through a test-only seam.

### Changed

- **Tick-thread hot-path hygiene** (#249, part 1 — the parts that need no
  `Shared.GameLogic` release):
  - `OnEntityDeath` queues the death event into a bounded channel drained by the
    publisher's own task instead of serializing JSON and starting the stream publish
    on the tick thread inside the world write lock; the per-kill Information log is
    now Debug behind an `IsEnabled` guard (kill counts remain on `/status`).
  - `ApplyStructuralChanges()` early-returns on an `Interlocked`-maintained queued-op
    count instead of taking the exclusive world lock at 60 Hz to discover an empty
    queue — the acquisition drained in-flight readers, i.e. the network threads.
  - Enemy-AI spawn/despawn `LogDebug` calls are guarded (the extension boxes its
    float args before the level check).
  - AOI/query scratch buffers grow with 25% headroom instead of to exact size, so a
    population creeping up by one no longer reallocates and rescans on almost every
    growth tick.
  - `SnapshotsCoalesced` / `SnapshotFramesWritten` use `Interlocked` increments and
    volatile reads — they are written on two different threads and read by the tick
    thread's counter take, and plain increments could lose updates.

  Deferred to a follow-up (needs a `Shared.GameLogic` version bump):
  `CombatLogic.ValidateAttack`'s interpolated-string allocation on the normal
  out-of-range rejection path.
- **The tick loop runs on a dedicated above-normal-priority thread instead of the
  shared ThreadPool** (#248). `RunAsync` paced with `await Task.Delay`, so every tick
  resumed on the pool — the same pool holding three long-lived work items per
  connection plus one `Task.Run` per accept. Under a connection storm or a batch of
  blocking continuations, tick resumption queued behind them and the whole map's
  snapshot cadence jittered by tens of milliseconds; `EcsWorld` already refuses to
  borrow sim workers from that pool for exactly this reason. The loop now sleeps on
  the cancellation handle to ~1 ms before the deadline and spins the last stretch, so
  the OS timer's lateness is no longer inherited by every tick. The public
  `Task RunAsync(CancellationToken)` shape is unchanged — the returned task completes
  when the thread exits, so the server's `Task.WhenAny` shutdown contract holds.

- **docs/API.md: the "refreshed by activity" session promise is now precise** (#231).
  The map-transfer section promised the gateway session "is refreshed by activity, so a
  live gateway connection stays valid", but until the paired gateway fix the only
  refresh happened on `enter_world` — a client parked on one map for over the 1 h TTL
  expired under its live socket. The gateway now refreshes the session on heartbeat
  `MsgPong` (`refreshSessionOnPong`, see `backend/gateway/CHANGELOG.md`), and the
  wording here names that mechanism instead of implying it.
- **AOI gather composes a trimmed 7-field view; the delta encoder keys on integers
  instead of entity-id strings** (#237). The scan composed an 11-field `EntityState`
  per AOI match — two string-bearing component fetches per chunk plus five fields
  (`Attack`/`Defense`/`CooldownUntilTick`/`LastInputTick`/`Dead`) the snapshot
  encoder never reads — on the phase that is 77-83% of a 200-viewer tick; and
  `SnapshotDeltaState` hashed the id string 2-3 times per visible entity per viewer
  per tick (~1.2M string hashes/s at 200 players). The gather now composes
  `EntityView` (`Id`/`Type`/`X`/`Y`/`Hp`/`MaxHp`/`Speed` plus a world-stable int key
  assigned once per id string in `EntityIdRef.Stable` — never reused, so a same-id
  respawn keeps its key), and the delta maps key on that int. Wire output is
  **byte-identical**: proved frame-for-frame by `TrimmedGatherByteIdentityTests`
  (old vs new pipeline, Protobuf + JSON, keyframes/deltas/despawns/respawn), and the
  pinned pre-change digests in `SnapshotByteIdentityTests` pass untouched. Measured
  by paired in-process A/B (`Bench/AoiComposeBench.cs`, `BENCH_TICK=1`; 200
  entities/200 viewers, occupancy 15.3, 600 interleaved rounds × 4 runs): gather
  598-630 → 526-576 µs median per 200-viewer pass (**1.07-1.17× faster**), delta
  encode 1059-1186 → 998-1023 µs (**1.05-1.16× faster**). The full `EntityState`
  compose and the string-input `Encode` overloads remain for cold paths.
  BENCHMARK.md Part VII records the measurement; §9 item 3 ("serialization off the
  tick — still outstanding") corrected — the code had already done it.

- **Kill rewards are batched per killer: one Nakama call per flush instead of two HTTP
  RPCs per kill** (#233). `OnEntityDeath` used to fire `reward_kill` + `submit_kill`
  fire-and-forget per mob kill — 2 requests and 2 meta-Postgres transactions each,
  ~133 commits/s at 200 grindy players (the first thing to saturate a shared small-VPS
  Postgres), with unbounded in-flight tasks on a 100 s default HttpClient timeout when
  Nakama stalled. `KillRewardBatcher` now coalesces kills into one `long` per killer
  (memory bounded by players online, not by kill rate or outage length) and flushes
  every 3 s to the new batched `reward_kills` RPC; the death callback is a single
  dictionary increment. `NakamaClient` gets a 5 s timeout and a three-way outcome the
  retry policy is built on: *NotGranted* (Nakama's error contract: nothing granted) →
  re-queue; *Unknown* (timeout, outcome unknowable) → drop with a loud log and a
  `DroppedKills` counter, because retrying an unknown outcome is the double-gold path
  ADR-6 forbids — bounded loss is the accepted trade. Final flush on shutdown, before
  the HttpClient is disposed. `KillRewardBatcherTests` pins coalescing, the re-queue
  (with a fresh `batch_id` per attempt), the drop, and that kills recorded during a
  failed send survive the re-queue.

- **Scaffolding enemies die in two hits (HP 30 → 16).** The demo combat loop could not
  complete: a radial enemy at speed 2.5 crosses the 3.0 attack range in at most 2.4 s,
  which at the 500 ms attack cooldown is 3-4 accepted hits — 24-32 damage against 30 HP,
  so a kill required near-perfect radial alignment. The new `/status` counters measured
  it live: **291 accepted hits in six minutes, zero kills.** 16 HP dies to two 8-damage
  hits, which any pass through range produces; the kill → reward → leaderboard chain is
  now exercised by ordinary play instead of by luck. The characterization test's
  deliberately-duplicated constant was updated consciously with the same arithmetic.

### Fixed

- **A fast rejoin no longer gets killed by its predecessor's teardown** (#229). Teardown
  removed the user's connection by id with no identity check, so when a reconnect had
  already replaced a half-dead connection (mobile blip; heartbeat takes up to 30s to
  notice), the dying handler found the NEW connection under its user id, closed it, and
  decremented `players_online` for it — the player was kicked milliseconds after a
  successful rejoin and the gauge under-counted permanently.
  `ConnectionManager.RemoveIfCurrent` now removes by reference identity; a superseded
  teardown balances its own join counter and stops — no hold, no entity removal, no
  touching the replacement. `FastRejoin_WhileOldConnectionStillOpen_KeepsTheNewConnectionAlive`
  holds the stale socket open and proves the fresh one still answers; it fails on the
  pre-fix code.

- **A map transfer no longer tears the player down twice** (#230). The transfer handler
  does the full teardown itself, then closing the connection ended the read loop and the
  handler's `finally` ran the disconnect teardown again: a second `PlayerLeft` — invisible
  with one player because the gauge clamps at zero, but with two it ate the survivor's
  count — plus a 30s hold parked on an entity already out of the world. The connection now
  carries a `Transferred` flag (volatile, set before `Close()` so the racing handler
  cannot read a stale false), and the `finally` skips its teardown for a transferred
  connection. `TransferMap_DecrementsTheGaugeOnce_AndSchedulesNoHold` pins it with a
  second player; it fails on the pre-fix code.

### Added

- **`/status` publishes attack-path counters** — `attacks_received` / `attacks_unresolved` /
  `attacks_rejected` / `attacks_accepted` / `attack_kills`, plus `last_attack_rejection`
  carrying the validator's verbatim reason for the most recent refusal. A rejected attack is
  dropped with a Debug-level log on servers running at Information, so from the outside a
  client attacking out of range was indistinguishable from a client not attacking at all —
  the exact ambiguity that stalled a live zero-leaderboard-kills investigation, where nothing
  could say whether attacks were not arriving, not resolving, or being refused, and the only
  alternative was restarting the server at Debug. Counters are single-writer on the tick
  thread and read unsynchronised by the status endpoint (torn 64-bit reads cannot occur on
  the shipped targets); the rejection breadcrumb reuses the string `ValidateAttack` already
  allocated, so the hot path pays nothing new. `AttackTelemetryTests` pins the
  classification: every attack input lands in exactly one bucket, kills count only on death,
  and a moving input with no target touches nothing. Documented in `docs/METRICS.md`.

### Changed

- **Input ingest allocates 216 B/packet, down from a measured 768.** Every received frame
  paid for a header array, a body array, its `Task`, and two `ParseFrom(byte[])` calls that
  each route through a `CodedInputStream` object. Three measured steps (Release, per-op
  deltas of `GC.GetAllocatedBytesForCurrentThread` over 20 000 frames):

  | Step | B/packet |
  |------|----------|
  | Baseline (`DecodeAsync` + `GetPayload<InputMessage>`) | 768 |
  | `GetPayload` parses payloads from a span | 600 |
  | `DecodeBody` parses the outer envelope from a span | 432 |
  | Per-connection `FrameReadBuffer` + pooled `ValueTask` read | **216** |

  What remains is what must escape: the `Envelope`, its payload copy, and the
  `InputMessage` itself. The payload copy is deliberate, not residue — envelopes outlive
  their read-loop iteration (the transfer handler retains one in a fire-and-forget task),
  so the payload can never point into a reused buffer. `FrameLifetimeTests` pins that
  contract with a clobber-after-decode harness whose negative control proves it catches
  the pooled-payload defect it exists to forbid.

  Also settled while in there: the 185.3 B/tick "with inputs" residual from the previous
  audit was the measurement harness, not the server — `TickOnce` bracketed alone with 50
  inputs staged measures **0.0 B/tick**, and `PushInput` x50 plus drain with cached ids
  measures 0.0 B/cycle. The tick thread allocates nothing on the input path.

### Fixed

- **A connection's stream had two concurrent writers; now it has one at a time.**
  `WriteOneAsync` is not handshake-only — the transfer responses and the shutdown
  `Disconnect` notice go through it while the connection's write task is live and possibly
  mid-snapshot on the same stream. A stream supports one concurrent writer, so those writes
  could interleave with a snapshot frame and corrupt the length-prefixed framing at exactly
  the moment a transfer or shutdown frame must arrive intact. A per-connection
  `SemaphoreSlim` now serializes every stream writer; the uncontended wait is a CAS, and the
  snapshot path's allocation profile is unchanged (32 B/snapshot before and after).

  For the record, the send channel was never the hazard for control frames: kick, transfer
  and disconnect bypass it entirely, so `DropOldest` cannot drop them — only Ping/Pong ride
  the channel besides snapshot markers.

### Changed

- **The tick thread now allocates zero bytes per tick; the AOI scan is ~2x faster.** An
  allocation audit (per-tick deltas of `GC.GetAllocatedBytesForCurrentThread`, Release,
  50 players, 15 Hz uniform so every tick broadcasts) found the tick thread allocating a
  deterministic 160.0 B/tick against a module contract of zero, and the AOI compose paying
  seven `GetSpan` lookups per matching entity. Three changes, each measured before and after
  on the same rig:

  | Path | Before | After |
  |------|--------|-------|
  | Tick thread, no inputs (closure + `CopyTo` enumerator) | 160.0 B/tick | **0.0 B/tick** |
  | — `TickOnce` write-scope closures | ~104 B/tick | 0 (static lambdas via the `UpdateComponents` state overload) |
  | — `ConnectionManager.CopyTo` (`ConcurrentDictionary` enumerator) | 64.0 B/call | 0 (copy-on-write snapshot array, rebuilt on join/leave) |
  | AOI scan, 200 entities / 20 matches | 3.3–9.1 µs/scan | **1.65–3.68 µs/scan** (spans hoisted per chunk in `ScanRangeLocked`) |
  | Snapshot encode + frame, 50 entities (unchanged, for reference) | 32.0 B/snapshot | 32.0 B/snapshot |

  The scan win scales with viewers × entities — the gather is 77–83% of a 200-viewer tick —
  so it is invisible at 2 players and largest where the tick binds. The debug logs in
  `InputHandler.ProcessInput` are also behind `IsEnabled` guards now: the `LogDebug`
  extension allocates its params array before the level check, which was ~40 B per attack
  input inside the world write lock with Debug off.

  The ingest path's 768 B/packet, left open here because its fix was unmeasured, is
  addressed by the ingest entry below — measured down to 216 B/packet.

### Added

- **`SnapshotMerger.EntityMap` — the entity map as its concrete `Dictionary`, released as
  `Shared.GameLogic` `sgl-v0.3.0`.** A `foreach` over the `IReadOnlyDictionary` interface
  boxes the dictionary's struct enumerator — one 88-byte heap object per enumeration,
  measured with `GC.GetAllocatedBytesForCurrentThread`. The Unity client's view binder
  enumerates this map once per rendered frame, which at 300–1000 fps made it the **only
  per-frame allocation left in that path** (~44 KB/s at 500 fps, into Unity's stop-the-world
  GC); enumerating the concrete type measures 0 B and is ~20 % faster at 100 entities
  (4,865 → 3,864 ns), the interface dispatch on `MoveNext`/`Current` going with the box.
  Read-only by contract; only the merger writes it. Additive, so a minor version bump.


### Added

- **`SnapshotCadenceTests` — what a client actually receives, measured at a socket.** A Unity
  client was measured decoding **13.6–13.8 snapshots per second** from a server whose own
  counters said 15, and nothing in either repo could say which side had lost them:
  `snapshots_sent_total` counts stagings, `snapshots_frames_written_total` counts socket
  writes, and neither is a statement about what came out the other end.

  The only way to settle it is a client that is not the client under suspicion. This is that
  client — a plain socket, no Unity, no frame loop, reading in a tight loop — and it measures
  **15.003/s, 60.01 base ticks/s, every tick gap exactly 4**, at one client and at two. That
  exonerated the server and moved the investigation to the Unity read path, where the loss
  actually is.

  Kept as a test rather than deleted as a probe: the next person to see a client reporting a
  low rate would otherwise repeat all of it, and this fails if the server ever stops emitting
  on the world tick. It closes its own six-second window rather than reading until cancelled,
  so it costs the suite six seconds and not the twenty-eight an unbounded probe took.


### Added

- **`gameserver_snapshots_coalesced_total`, and `snapshots.sent` now documents what it
  measures.** `snapshots_sent_total` counts snapshots **staged** on connections, not frames
  written to a socket: a gather that finds the previous one still unclaimed replaces it, and
  that tick's frame is never sent. The two were indistinguishable, which cost a full
  investigation — a live client measured 14.2 snapshots/s arriving against a server reporting
  15/s, with no counter able to say whether the server had dropped them or the client had.
  (It had not: over a settled window the server stages 30/s for two clients and coalesces
  none. The gap was on the client and is fixed in the netcode package.)

### Changed

- **`AClientWhosePacketsArriveInBursts_AgainstASingleRateServer_TravelsTheSameDistance`
  asserts 0.80 of the intended distance rather than 0.85.** It is a wall-clock test over a
  real socket: when the machine is busy the server's own tick loop runs late and drops
  backlog, and every dropped tick is a held step that never happened. Observed once on CI at
  **5.00 against 6.00 — 0.833, a two percent miss** — while passing 8 of 8 locally. What the
  threshold has to separate is 0.28 from 1.00 (with banking removed and the hold gated off the
  same case measures 0.278), and 0.80 clears that by 2.9x. A threshold two percent above a
  figure the environment can produce is measuring the runner, not the defect.


- **Movement no longer banks elapsed time: every step is exactly one tick, on both sides of
  the wire.** A step used to cover `min(now - last_move_tick, 250ms)` so that the inputs
  per-tick coalescing discards from a burst did not take their simulated time with them
  (#100). That restored the right distance and was wrong by every other measure. Measured
  against a live server it produced a **1.36-unit step where a normal one is 0.083** — read
  by a player as the avatar jumping — and, worse, a client that predicted correctly was
  *snapped back* by it: the client never took the oversized step, so every server
  confirmation arrived as a correction. The reported symptom was a character that moves one
  step, jerks back, and continues.

  The lost time is now recovered by stepping on **every tick of the gap** instead
  (`ApplyHeldMovement`), so there is nothing left to bank. The property this buys is
  structural rather than measured: over any interval both sides take one step per tick, so
  both travel `speed x ticks` and the distances are equal *by construction* rather than by
  two independent measurements of elapsed time agreeing. Jitter can shift *when* a step
  happens; it can no longer change *how many* there are, which is what reconciliation is
  built to absorb.

- **The held-direction expiry is a silence timeout, not a send-rate window, and it runs at
  every rate configuration.** It was `WorldEvery` base ticks — the nominal spacing of a
  client sending at the world rate — which left no slack at all: a 15Hz client's packets
  were measured arriving **4.19 base ticks apart against a 4-tick window**, so the average
  interval already overran it and the player stalled for the remainder of most of them. Any
  fixed window sized to a guessed send rate has that problem. The budget is now
  `GameConstants.MaxBankedMovementMs` (250ms) of *silence*, which is the question the expiry
  actually answers.

  The pass was also gated off entirely when every group ran at one rate, on the reasoning
  that a client sending once per tick needs nothing held. A client that misses a tick needs
  it at any rate, and a bursting client misses several — which made the single-rate
  configuration **`staging` runs** the worst case rather than the safe one.
  `ApplyHeldMovement` lost its `holdTicks` parameter accordingly; `TickLoop` no longer
  passes `_rates.WorldEvery`.

- **The expiry comparison is `>` rather than `>=`, and the boundary is load-bearing.** The
  old banking step covered a gap of `MaxBankedTicks` ticks *entirely*, in one multiplied
  step; reproducing that coverage one step at a time means stepping on gaps
  `1..MaxBankedTicks` **inclusive**. With `>=` the last of them is dropped, and a client
  whose packets clump into bursts of four at 15Hz — a 264ms idle against a 266.7ms budget —
  stalls for one tick per burst and travels **5.00 units where 6.00 is owed**. That is #100
  reappearing at a smaller amplitude, and it is what
  `AClientWhosePacketsArriveInBursts_AgainstASingleRateServer_TravelsTheSameDistance`
  caught.

- **`GameConstants.MaxBankedMovementMs` keeps its name and its value (250ms) but not its
  meaning**: it now bounds how long a held direction keeps producing steps, not how much
  time one step may claim. Both readings answer the one question it exists for — how long
  may the server keep moving a player on information it no longer has — so the number did
  not move. Renaming it means releasing `Shared.GameLogic` and bumping the client's
  `manifest.json` **and** `packages-lock.json`, so it is deliberately a separate change; the
  doc comment on the constant says so at the definition.

- **Three test contracts were rewritten rather than deleted, because they encoded the old
  model and passed against it.** `ASilentClientsRepayment_IsBoundedByTheCap` asserted that
  unheard silence *must* be repaid in one large step; it is now
  `AfterUnheardSilence_NoStepIsLargerThanANormalOne` and asserts the exact opposite, with a
  1.25x tolerance for tick-loop lateness. Its old complement — the guard against movement
  being deleted outright rather than merely unbanked — is carried by the two burst tests,
  which measure summed distance.
  `AClientThatStopsSending_CoastsForAtMostOneWorldIntervalAndStops` and
  `OnASingleRateServer_MovementIsStillExactlyOneStepPerPacket` became
  `...CoastsForAtMostTheSilenceTimeoutAndStops` and
  `OnASingleRateServer_AHeldDirectionIsStillSteppedUntilItExpires`. 866 tests pass.

### Added

- **`gameserver_snapshots_coalesced_total`, and `snapshots.sent` renamed in its own docs to
  what it measures.** `snapshots_sent_total` counts snapshots **staged** on connections, not
  frames written to a socket: a gather that finds the previous one still unclaimed replaces
  it, and that tick's frame is never sent. The two were indistinguishable, which cost a full
  investigation — a live client measured 14.2 snapshots/s arriving against a server reporting
  15/s staged, with no counter able to say whether the server had dropped them or the client
  had. (It had not: measured over a settled window the server stages 30/s for two clients and
  coalesces none. The gap was on the client, and is fixed in the netcode package.)

### Fixed

- **`docker run` itself was failing on the WSL2 vsock bridge, and one fixture failure was
  fanning out across all 11 registry tests.** Roughly one full-suite run in seven locally,
  every one of them carried the identical message —
  `` `docker run` failed (exit 1): <3>WSL (90584 - ) ERROR: UtilAcceptVsock:271: accept4
  failed 110. `` — where `110` is `ETIMEDOUT` on the transport between WSL2 and Docker
  Desktop's VM. The container was never created. Nothing in this repository was at fault, and
  it does not happen on GitHub's runners, which have a real dockerd rather than a bridge
  (#214).
  - **A third case underneath a distinction that already existed.** `EphemeralRedis` separates
    **docker absent → skip** from **container unusable → fail**, which is #175's design and is
    not up for renegotiation — that split is why this failure was loud and attributed instead
    of vanishing into a green run over 11 unrun tests. Underneath both there is a state
    neither describes: **the docker CLI invocation failed before the daemon was reached**.
    That is not a missing dependency and it is not a broken container, and it is the only
    thing being retried here.
  - **The retry is scoped to a recognised signature, never to a non-zero exit.** New
    `GameServer.Tests/Infrastructure/DockerRunFailure.cs` classifies a failed run as
    `HostTransport`, `PortTaken` or `Fatal`, and **anything not positively recognised is
    `Fatal`**. Written the other way round — retry unless it looks like a real fault — every
    new docker error on this box would silently become a three-attempt loop against a
    five-minute timeout. A bad image, a name conflict, a missing network and an occupied port
    all still fail on the first attempt.
  - **The transport signature requires two tokens, `accept4 failed` and `vsock`, and that is
    what makes it safe.** `accept4` is a raw Linux syscall name emitted by the WSL utility
    process itself and `vsock` names the transport it was accepting on; neither word appears
    in anything the daemon says, because when the daemon has an opinion it answers in its own
    format. Every genuine failure captured from docker 29.1.3 on this box is prefixed
    `docker: Error response from daemon:` and then names a cause — `pull access denied`,
    `Conflict. The container name ... is already in use`, `Bind for 127.0.0.1:6379 failed:
    port is already allocated`, `network ... not found`. The vsock failure is the shape of a
    message from *below* the daemon: the relay timed out, so there was never a daemon response
    to format. The fixture also runs `docker run -d`, so the captured stderr belongs to the
    CLI and the container's own output cannot reach the classifier to confuse it.
  - **It is loud on success, not only on failure.** The retry count is printed when the retry
    *works*: `` `docker run` succeeded on attempt 2 after 1 recognised host-transport
    failure(s) (#214) ``. A retry nobody can see is indistinguishable from a flake that
    stopped happening, and this box's docker bridge is now implicated in a third measurement
    problem after #200 and #201 — so the count is the signal that says whether the machine is
    getting worse, and it has to appear on the green runs to be that.
  - **An exhausted retry fails exactly as before.** Same `InvalidOperationException` from
    `SkipUnlessAvailable`, same `` `docker run` failed (exit N): `` prefix — the string #214
    was filed with — with the earlier attempts' stderr *appended* rather than substituted, so
    the failure reads as the same event and still shows what was forgiven on the way to it.
  - **24 deterministic tests pin the decision, because the fault cannot be summoned.** A retry
    proved by "the suite went green a few times" is not proved at all — that is
    indistinguishable from the flake not firing. `DockerRunFailureTests` feeds the classifier
    the stderr from the issue and the four genuine faults **captured verbatim by causing each
    one against docker 29.1.3 on this box**, rather than paraphrasing what docker might say.
    Four separate mutations of the classifier were checked to confirm the tests bite: widening
    the match from AND to OR fails 4, deleting the transport branch fails 7, defaulting to
    retry-anything fails 12, and over-fitting the token to the `110` errno fails 1.
  - **The skip/fail contract was re-verified in both directions** and is unchanged: with the
    daemon answering, the 11 registry tests report `Skipped: 0`; with no daemon answering they
    report `Skipped: 11, Failed: 0` as real xUnit skips. The backoff is a `Task.Delay`, not a
    deadline, and no wall clock was introduced — this host's `CLOCK_REALTIME` runs 10-17% fast
    (#153).
  - **One call site could not have named this failure, and now can.**
    `RegistrationServiceTests.RedisOutage_DoesNotKillTheService_AndItReRegistersOnReconnect`
    starts its own dedicated container through `EphemeralRedis.TryStartAsync`, which returns
    the container and **throws the reason away** — so its assertion read only "a dedicated
    redis container could not be started". It failed exactly that way once during this work,
    and the run could not say whether the cause was the transient being retried here, a
    genuine container fault, or something else. It now goes through `StartAsync` and quotes
    `Failure`. A reason that was computed and discarded is the same defect as no reason at
    all, and this is the one place in the registry tests where #214 could still recur
    unattributed.
  - **Where the retry is visible, stated precisely, because it is not everywhere.** The
    fixture logs through `Console.WriteLine`, and that reaches neither the TRX nor the console
    at `dotnet test -v q` — verified, including for the pre-existing failure line. On the
    **failure** path this does not matter: the attempt history is appended to the exception
    message, which is how #214's own stderr was captured. On the **success** path the console
    is the only channel, so a retried-but-green run shows its retry count under
    `-v normal` (and in CI, which does not run quiet) and not under `-v q`.
  - **The original failure did not reproduce in the 10 full-suite runs** recorded after the
    change, which is stated rather than dressed up: at ~1 run in 7 it is as likely as not to
    sit out a batch that size, and 10 green runs cannot distinguish "absorbed" from "did not
    happen". What is proved is the decision the retry rests on; what is observed is ten clean
    runs. The environmental fault itself remains a fact about the machine, exactly as #214
    describes it.
- **The Agones SDK tests timed a local HTTP listener they were not asserting on.**
  `HttpAgonesSdkAddressTests.LiveSidecarShape_YieldsAddressAndGamePort` returned null once in
  eight full-suite runs (#216) against a **correct body served by a listener in the same
  process**. The three sibling tests reading the identical body passed in the same run, so
  neither the parsing nor the fixture was in question: a fixed 700ms per-request budget
  expired while the host was busy elsewhere, and `HttpAgonesSdk.GetAddressAsync` maps a
  timeout onto exactly the same bare `null` it returns for an unreachable sidecar, a non-2xx,
  an unparsable body and a status missing a field. The test asserted on a parsed address and
  failed on a stopwatch.
  - **The budget was removed from the assertion path rather than widened.** Every test in
    both Agones SDK classes except the two pointing at a dead port now constructs the SDK
    with `Timeout.InfiniteTimeSpan`. Raising 700ms to some larger round number would only
    move the load at which the same thing happens and would leave the next reader believing
    the number meant something; there is no network on this path, so a per-request deadline
    is not a claim any of these tests is making. This is the same correction #200 applied to
    `AchievedRateMeterTests` — stop asserting what the host scheduler decides.
  - **What the tests still assert is unchanged, and in two places it is now stronger.** No
    assertion was deleted or loosened: the live-shape test still pins address, port and the
    `host:port` string that reaches Redis and `MsgEnterWorldResp.ServerAddr`, and every
    negative test still requires null. What the negative tests gained is *why*: they now also
    assert the reason the SDK logged — `has no port named`, `carries no address`,
    `not a usable port`, `returned 500`, a `JsonException`. Before this, a 700ms timeout could
    have satisfied `MissingGamePort_ReturnsNull` without the missing-port path ever running,
    which is precisely the hazard this file's own opening remark warns about: *a fallback that
    fires for the wrong reason looks exactly like one that fires for the right one*.
  - **A hang is still bounded, and it is now the only thing a clock is used for here.** Reads
    go through a helper that races the call against a 30s backstop and fails with the
    subject's log attached. It is commented, at the constant and at the helper, as bounding a
    hang and never asserting responsiveness — the distinction this issue exists to make. It
    races the task rather than shortening the SDK's own timeout on purpose: a per-request
    timeout makes the SDK return null, which is indistinguishable from the nulls under test,
    whereas a race reports a stall as a stall. `Task.Delay` sits on the runtime's monotonic
    timer queue, so no wall clock is involved; this host's `CLOCK_REALTIME` runs 10-17% fast
    (#153) and the SDK's own timeout was already monotonic, so the fast clock was never the
    cause here — the budget was.
  - **The bare null is the defect underneath the defect, and it is fixed independently of the
    timeout.** New `GameServer.Tests/Infrastructure/CapturingLogger.cs` records level, message
    and — the discriminating field — the exception *type*, since a timeout, an absent listener
    and an unreadable body all reach the same catch and log the same text. The suite was
    passing `NullLogger.Instance` and throwing away the exact information it later needed a
    TRX log to guess at. The failure this issue was filed for now reads
    `GetAddressAsync returned null for the captured live sidecar body, which parses. What the
    subject logged, in order: [Warning] Agones sidecar GET /gameserver failed —
    TaskCanceledException: The request was canceled due to the configured HttpClient.Timeout
    of 0.02 seconds elapsing.` — verified by forcing the condition, not predicted.
  - **Two new tests pin the mechanism deterministically**, so the fix defends itself without
    waiting for a 1-in-8 event: a 300ms sidecar behind a 50ms budget reads as the same null as
    a corrupt one and surfaces a `TaskCanceledException`, and the same sidecar parses when no
    budget is imposed. Both run in well under a second and cannot flake.
  - **`HttpAgonesSdkTests` was corrected alongside it, pre-emptively.** It carried the same
    700ms constant with the same exposure, and one of its tests was arguably worse placed:
    a timed-out ping increments `ConsecutiveHealthFailures`, so
    `HealthAsync_AfterRecovery_ResetsTheFailureCount` would have asserted `0` against a `1`
    that nothing in its own body caused. Leaving an identical trap next door to a fixed one
    is how #216 became the third fixed-deadline failure on this suite after #200 and #214.
  - **No production code was changed.** `HttpAgonesSdk` already accepted an optional timeout
    and `HttpClient.Timeout` already accepts `Timeout.InfiniteTimeSpan`, so the whole fix is
    in the tests. The server's own default is untouched and still
    `HttpAgonesSdk.DefaultTimeout` — 2 seconds, deliberately under the fleet's health
    `periodSeconds`, which is a real production constraint and not something a test should
    ever have been inheriting.
  - **The original failure did not reproduce in the baseline runs** recorded for this change,
    so the diagnosis rests on the deterministic reproduction of the mechanism rather than on
    a live capture — stated plainly, as #200's entry states the same limitation. An
    unreproduced flake is an open question; what is closed is that this test can no longer
    fail for this reason, and that if it fails for another one it will say which.

- **`AchievedRateMeterTests.ARunningTickLoop_PublishesANonZeroAchievedRate` asserted on the
  test host's scheduler, not on the meter.** It failed roughly 1 run in 13 in the full
  parallel suite and never in isolation (#200), and the assertion message had never been
  captured, so which of its three assertions fired was guesswork. Feeding the real
  `AchievedRateMeter` a uniformly-late tick schedule settles it without needing to catch the
  failure live, because the meter is deterministic once the timestamps are injected: with
  the test's 30Hz loop, 0.2s window and fixed 600ms wait, a per-tick scheduling delay of
  **201-305ms trips `Assert.InRange(achieved, 5d, 60d)`**, and anything past **~310ms**
  leaves the gauge at 0 and trips the published-at-all assertion instead. Both bands were
  reachable; the issue's hypothesis named only the second, and the first is the wider target.
  - **The 5Hz lower bound was not a loose tolerance, it was a cliff.** The meter publishes
    `tickDelta / elapsed` only once `elapsed >= WindowSeconds`, so a window containing a
    single tick can never publish more than `1 / WindowSeconds` — which for a 0.2s window is
    exactly 5.0, and is reached only if `elapsed` is precisely 200.000ms. The published
    values are quantised with nothing at all between 5Hz and ~8.6Hz, so `>= 5` was really
    asserting "this host scheduled at least two ticks into the final window". On a box whose
    thread pool is saturated by eleven other test collections, it does not.
  - **Widening the range was refused.** It would have bought nothing against the
    published-at-all band and would have cost the upper bound's teeth, which is the only
    direction that indicates a defect rather than a slow host — a reading above the
    configured rate means double-counted ticks or a duration measured on a different clock
    than the counter, which is #147 itself.
  - **The test now waits for the condition instead of for a duration.** It polls the gauge
    against a `Stopwatch` deadline until a window has actually published, with a 10s cap that
    expires only if the loop is not running at all. On a healthy host it finishes sooner than
    the old fixed 600ms sleep, so it also stops contributing six-tenths of a second of busy
    tick loop to everyone else's contention; on a loaded host it waits longer rather than
    failing.
  - **It keeps the best window observed rather than reading the gauge once.** The meter is a
    sliding window, so a single read returns whichever window happened to close last —
    including one the loop was descheduled through. Asking whether *any* window measured the
    loop correctly is the wiring claim this test exists to make; asking the host to schedule
    the final 200ms fairly is not a claim any test can honestly make.
  - **The lower bound is now relative to the run's own average** (`best >= average * 0.5`)
    rather than a fixed Hz, so it still fails a meter that under-reports what the loop did —
    the #147 direction — while making no claim about how fast this box is.
  - **A short window can legitimately measure faster than the configured rate, which nobody
    had written down.** When `TickLoop` falls behind it replays the lost ticks with no sleep
    at all until it is caught up or `MaxLagTicks` behind, so a window straddling a recovery
    holds up to `window / period + MaxLagTicks` ticks — 6 + 8 = 14 inside 200ms on a 30Hz
    loop, or 70Hz. This was measured, not reasoned: a first attempt at this fix capped the
    upper bound at 1.5x the configured rate and a contended full-suite run promptly published
    **49.18Hz**, which is a truthful reading of a loop that really did advance that many ticks
    in that window. **The original `InRange(achieved, 5d, 60d)` therefore had a second latent
    failure mode at its top end as well as the cliff at its bottom** — 12 catch-up ticks in a
    200ms window reach 60Hz — so the one assertion could fail from either direction for
    reasons that were both about scheduling.
  - **The upper bound is now the one statement that is exactly true regardless of
    scheduling**: a window cannot contain more ticks than the whole run produced, so
    `best <= CurrentTick / WindowSeconds`. That still catches a meter that counts ticks twice
    or divides by a duration taken from a different clock than the counter — #147 in its
    over-reporting direction — and it cannot flake, because it is bounded by the run's own
    tick count rather than by an assumption about the host.
  - **Added `AWindowContainingASingleTick_CannotPublishMoreThanTheReciprocalOfTheWindow`**,
    a three-case theory on injected timestamps that pins the quantisation floor directly. It
    costs nothing, cannot flake, and exists so the next person who reaches for an absolute
    lower bound on a live-loop rate assertion finds the reason it does not work written down
    as a failing condition rather than as a comment.
  - **The original failure did not reproduce in any of the 14 baseline full-suite runs**, so
    the diagnosis rests on the deterministic reproduction of the mechanism rather than on a
    live capture of the old assertion; that is stated plainly rather than dressed up as a
    confirmed repair. What the runs under added CPU load did capture is the 49.18Hz overshoot
    above, which is why the upper bound is derived rather than guessed (#200).

- **`EphemeralRedis` readiness now speaks RESP on a bare socket instead of building a
  `ConnectionMultiplexer`.** The block of 11 registry tests was failing roughly 2 runs in 10
  with the container reporting `docker unavailable`-shaped timeouts after the full 60s
  budget. The container was healthy every time: the diagnostics added alongside this change
  capture the published port accepting a connection after ~1s and Redis's own log saying
  `Ready to accept connections tcp`, while PING never landed. A multiplexer starts background
  threads and, with `AbortOnConnectFail=false`, returns before it has connected — so under a
  saturated thread pool its connect completion can be starved for the entire budget. The
  probe was failing on the scheduling of its own client library, not on Redis. PING/+PONG
  written straight to the socket is four bytes out and seven back, with no pool and no
  background thread to starve. Readiness is now asked with the smallest machinery that can
  ask it, so a negative answer means Redis is not serving rather than that the test host is
  busy (#201).

- **`Shared.GameLogic` bumped to 0.2.2.** Removing a file from the package is a change to
  the package, so the client needs a tag to pick it up — until then Unity keeps logging
  `check_metas.py has no meta file, but it's in an immutable folder` against whatever tag it
  has pinned. The version-bump gate reports this as a reminder rather than a failure off
  `main`, so it does not stop a merge; the bump has to be deliberate.
- **`check_metas.py` moved out of the package into `.github/scripts/`.** A `.py` file
  inside a UPM package is an asset Unity tries to import, and one without a `.meta` in an
  immutable package folder makes the Editor log
  `has no meta file, but it's in an immutable folder. The asset will be ignored.` — so the
  gate written to prevent meta errors was itself causing one. Giving it a `.meta` would have
  silenced that, but CI tooling is not part of what this package ships to a Unity project.
- **`check_metas.py` reported every `Samples~/` and `Documentation~/` folder as missing a
  `.meta`.** A trailing `~` is the documented way to hide a folder from Unity's asset
  database — it is exactly what makes a sample invisible until Package Manager copies it
  into `Assets/` — so those folders must *not* have a `.meta`, and flagging them is a false
  failure, not a finding. Same for dot-prefixed folders like `.github/`.
  The gate passed on `Shared.GameLogic` only because that package happens to contain neither
  kind, so the defect was invisible where it runs; it surfaced the moment the script was
  pointed at `com.cuvara.netcode`, which has four `Samples~` and a `Documentation~`. A false
  failure that loud is worse than no gate, because it gets the gate switched off. Verified
  in both directions on both packages.

- **`Shared.GameLogic/Content/` shipped with no `.meta` files, so Unity never imported
  it.** The package is consumed by the client as an immutable UPM git dependency, and a
  source file without a committed `.meta` is not imported at all — the types simply do not
  exist on the client. Nothing in CI noticed, because the .NET compiler does not read
  `.meta` files: **0.2.0 passed all thirteen checks** and the client then failed with
  `the namespace name 'Content' does not exist in the namespace 'Shared.GameLogic'`.
  - Added `Content.meta` and a `.meta` for each of the three source files.
  - Released as **0.2.1**. The published `sgl-v0.2.0` tag was left where it is: moving a
    tag someone may already have pinned changes what their lock resolves to without
    changing their lock, which is the silent kind of break.
  - **New CI gate**, `Shared.GameLogic files all have .meta`, running
    `Shared.GameLogic/check_metas.py`. It checks folders as well as files — a folder with
    no `.meta` makes everything beneath it invisible even when each file has its own.
    Verified in both directions: it fails when a `.meta` is removed and passes when it is
    restored.

### Added

- **Content pipeline: game data is JSON on disk, not compiled constants** (ADR-19).
  `backend/content/items.json` is now the source of truth for item definitions, and the
  iteration loop is edit → restart → clients pull. No rebuild, no `sgl-v` tag, no
  `packages-lock.json` bump — the cross-repo release cycle that made per-tweak content
  iteration impractical is off the path entirely.
  - `Shared.GameLogic/Content/` — `ItemDefinition`, `ContentDatabase`, `ContentValidation`.
    The **schema and the validator are shared** with the client; the **parser is not**,
    because Unity compiles this package as source and has no `System.Text.Json` while the
    server is NativeAOT and cannot reflect. No single parser satisfies both.
  - `GameServer/Content/ContentLoader.cs` — loads, validates, and computes a content hash.
    Uses source-generated `System.Text.Json` (reflection-based deserialization trims away
    under NativeAOT and fails at runtime on a build that compiled clean).
  - **The server refuses to start on invalid content**, reporting every fault in one pass
    with the item id and field against each. Measured on a deliberately broken file: exit 1,
    all four problems named. Fail-soft was rejected — a server running on half-parsed
    content serves an unknowable subset of the game, and each symptom downstream gets
    blamed on whichever system noticed it first.
  - `GET /content` on the existing metrics listener, beside `/metrics`, `/healthz` and
    `/status`. No new port, no new wire message. `?hash=` returns `304 Not Modified` once a
    client holds the current set, so the fetch leaves the join path after the first time.
    The hash ships in **both** `ETag` and `X-Content-Hash`: `UnityWebRequest` and some
    proxies strip the former, and a client that cannot read back its hash silently
    re-downloads on every join.
  - Canonical bytes are served **verbatim** rather than re-serialised from the parsed
    objects, so clients parse exactly the document the server read. Re-serialising would
    make a defect in the server's writer present as a defect in the client's reader.
  - 20 tests, including one that loads the repository's own `items.json` — so breaking it
    fails CI rather than a server that will not boot.
  - **The content directory default is anchored to the binary, not the working directory.**
    It started as the relative path `../../content`, which resolves against the working
    directory — a property of whoever launched the process rather than of the deployment.
    That worked under `dotnet run` from the module directory and broke **every integration
    test** on the first CI run, because those launch the server from their own directory.
    Resolution now walks up from `AppContext.BaseDirectory` looking for `content/items.json`,
    which holds in all three layouts that exist: the repo tree, the test output tree, and the
    container image. Pinned by a regression test that runs from the test binary's own output
    directory.
  - **`Dockerfile.gameserver-dotnet` copies `content/` into the image.** Without it the image
    does not ship a degraded server, it ships one that will not start at all. Copied in the
    runtime stage rather than the build stage: content changes far more often than code, so a
    content-only rebuild touches one small layer instead of invalidating the NativeAOT
    compile above it.
  - **`Shared.GameLogic` bumped to 0.2.0.** Minor, not patch: `Content/` is a new public
    namespace the client will compile. Tag `sgl-v0.2.0` after this merges — the Unity client
    cannot use the content schema until its `manifest.json` **and** `packages-lock.json` both
    point at it, since the lock is what actually resolves.

### Documentation

- **The stage-4 per-tick attribution is marked as unverified** (#162). ADR-12 and
  `docs/DESIGN.md` both carry a hand-split of the old broadcast at 200 players ending in
  *"serialization proper is 4–6% of the tick, not the 80% the original analysis assumed"* —
  produced by a harness that was never committed, so its clock cannot be read back, on a
  host whose `CLOCK_REALTIME` runs 10-17% fast with unstable skew (#153).
  - Marked for a different reason than Part V's microseconds. Part V supports a **ratio**:
    both arms share whatever clock the harness used, so a proportional skew cancels. This is
    an **attribution** — a µs numerator over a tick-duration denominator — and if the two
    came from different timelines the percentage moves. *"X is not the bottleneck, Y is"* is
    exactly the shape a skewed denominator can invert, and it is the stated reason stage 4
    stopped optimizing serialization.
  - Kept rather than deleted, as Part V was: deleting destroys the record of a measurement
    that was actually taken. Downgraded to order-of-magnitude.
  - Both notes name `GameServer.Tests/Bench/TickBreakdownBench.cs` as the replacement — it
    **is** committed and states its clock, `Stopwatch.GetTimestamp` throughout with no wall
    clock read, behind `BENCH_TICK=1`. #162's first action was already satisfied; only the
    marking was outstanding.
- **`Shared.GameLogic` was described as carrying far less than it does.**
  `docs/CURRENT-SERVER-FLOW-AUDIT.md` §6 called it "one movement rule and one combat
  rule". It holds five systems across ~512 lines: `MovementSystem`, `CombatLogic`,
  `AoiLogic`, `SnapshotMerger`, `ValidationLogic`. The undercount mattered because two
  of the three it omitted are the shared ones that carry the most weight — with
  `AoiLogic` and `SnapshotMerger` in the shared assembly, client and server agree on
  visibility and on how snapshots merge, not only on how a character moves. Anyone
  sizing the client/server shared surface from that sentence would have got it wrong.
  Corrected in place; the "deliberately absent" framing still holds for gameplay
  *content* built on those rules.
- **`SlowClientMovementTests` bursty-client margin (issue #175 F1) — measured, and the proposed
  fix rejected.** F1 was the one family diagnosed by arithmetic rather than reproduction. The
  arithmetic still holds against the current tree (`MaxBankedMovementMs = 250`,
  `MaxBankedMovementTicks(15) = 4` ticks = 266.7ms against a 264ms burst gap), but the prescribed
  remedy — `burst: 4` -> `burst: 3` — **makes the test fail more often, not less**: 3 failures in
  42 loaded runs against 0 in 42 for the current value. What bounds the measured distance is not
  the banking cap but where the last burst lands: `MeasureAsync` waits *after* packet `p` when
  `p % burst == 0`, so the final arrival is at 1056ms for `burst: 4` and `burst: 2` but 990ms for
  `burst: 3`, while `expected` is a full 1200ms regardless. No assertion, threshold or schedule
  was changed. The measurement, the rejected patch and the reasoning are recorded in
  `docs/rejected/2026-08-19-slow-client-burst-three.patch` and `docs/rejected/README.md`, and the
  two test cases now carry a comment saying `burst: 4` is load-bearing — the arithmetic that
  suggests lowering it is correct and the conclusion is still wrong, so the next reader would
  otherwise re-derive it. Reproduction rate this round: **0 / 42** under load average 11-16 on 12
  cores, on top of 0 / 32 in the original audit.

### Fixed
- **`EcsWorld` corrupted Arch's query state under concurrent reads — the reader/writer lock was
  never sufficient** (issue #176). The reported symptom was
  `NullReferenceException at Arch.Core.QueryArchetypeEnumerator.MoveNext()`, raised from
  `ScanRangeLocked` *while holding the read lock*, twice followed by an `AccessViolationException`
  that killed the test host in an unrelated later test.
  - **Cause: Arch's read path is not a read.** Two mutations hide behind it, both against state
    shared by every concurrent reader. `Arch.Core.World.Query(in QueryDescription)` memoises into
    a plain `Dictionary<QueryDescription, Query>` and **inserts on a miss**; and the `Query` it
    returns rebuilds its own matching-archetype list **lazily**, the first time it is used after a
    *new archetype* appeared. The rebuild clears and refills a list other readers are enumerating.
    Neither is documented, and ADR-11 had recorded Arch's AOT hazards but not this one.
  - **Measured, not inferred** (Arch `2.1.0-beta`, direct probes with no `EcsWorld` involved):
    8 threads iterating one shared `Query` with a stale memo and **no writer running at all**
    faulted **20/200**, with the reported stack; the same 8 threads with the memo already
    refreshed faulted **0/200**; 8 threads calling `World.Query()` with 8 distinct descriptions
    on a cold cache faulted **61/400**, and one run left the cache `Dictionary` holding **9**
    entries after 8 inserts — a torn `Dictionary` is the route from a managed NRE to an
    `AccessViolationException` somewhere else entirely.
  - **This was a production defect, not a test artifact.** `TickLoop` runs the AOI gather through
    `EcsWorld.ReadAllParallel`, whose doc comment argued it was safe because
    `WorldReader`'s operations are "both pure reads"; every worker was resolving and refreshing
    the same shared query. `AsyncSaver.SaveAllAsync` calls `PlayerStates()` off the save timer
    while the tick thread is gathering — a second concurrent-reader pair, on a *different*
    query description, so it also raced on the cache insert.
  - **Fix.** `EcsWorld` now owns the queries its read paths iterate (`_readQueries`, resolved in
    the constructor) and refreshes them in a new `ExitWriteScope()`, which every write scope exits
    through — the write lock being the only moment a rebuild can happen with no reader watching.
    `ScanRangeLocked` and `PlayerStates` iterate those fields instead of calling `_arch.Query(...)`.
    `CountWith<TTag>` takes the **write** lock, because the tag set is open so its query cannot be
    pre-resolved; it serves a diagnostics gauge and the scaffolding spawner's `AliveCount`, not the
    tick path. Code holding the write lock (`QueryWithLocked`, `VisitChunksLocked`,
    `SingletonLocked`) is unchanged — it was already exclusive.
  - **No measurable performance cost** (`BENCH_TICK=1 TickBreakdownBench`, `Stopwatch` only — this
    host's `CLOCK_REALTIME` runs 10-17% fast, #153). Median `TickOnce`, with fix vs `develop`:
    **24.2 vs 28.4 µs** at 50 viewers, **136.1 vs 131.2 µs** at 200, **763.6 vs 908.3 µs** at 500.
    The per-round ranges overlap at every level (200 viewers: 125.3-149.3 vs 124.8-157.5) and the
    sign of the difference flips with viewer count, so the honest reading is *no cost detectable at
    this host's noise level* — **not** that the fix is faster. Single run per arm; a load generator
    shares this box (ADR-7).
  - **Why the fix has this shape.** Serialising readers was the
    obvious alternative and was rejected on measurement: the AOI gather is 77-83% of a 200-viewer
    tick, and a mutex there would make `ReadAllParallel` pointless. Because iteration of an
    *up-to-date* query is a genuine pure read (the 0/200 row above), pre-refreshing keeps the
    gather parallel. The refresh itself is a chunk-iterator construction per read query per write
    scope — two queries, and no rebuild at all unless a new archetype appeared.
  - **Reproducer, gated so CI is unaffected:** `GameServer.Tests/World/EcsWorldConcurrencyStress.cs`,
    skipped unless `ECS_STRESS=1` (`ECS_STRESS_ROUNDS`, `ECS_STRESS_MS` tune it). Before the fix it
    faulted in every run — 10-15/2000 rounds on the mixed reader/writer scenario and 19-38/2000 on
    the parallel-gather scenario, across three runs. After the fix: **0/2000 on both, five
    consecutive runs** (20,000 rounds, zero faults).
  - **The host abort was reproduced on unmodified `develop` while checking this.** Ten full-suite
    runs at `9ec22dc` with no product change produced one
    `System.AccessViolationException: Attempted to read or write protected memory` that took the
    test host down mid-run ("Test Run Aborted", 134 of 830 tests executed), plus a second truncated
    run with the same shape. That is the #176 signature, observed directly rather than inferred
    from the earlier batch.
  - Docs updated in the same change: ADR-11 gains decision 5 and the probe table; `docs/DESIGN.md`
    states the rule ("a read path may only iterate a query out of `_readQueries`") next to the lock
    it qualifies.
- **Four flaky-test families in `GameServer.Tests`, and 11 tests that silently vanished from green
  runs** (issue #175). Only test infrastructure changed; no product code and no assertion was
  weakened — every replacement below pins at least as much as the assertion it replaces.
  - **Port collisions (`TestPorts.Lease` -> bind handoff).** `Lease` releases the port immediately
    before the real bind, and the kernel will re-issue a port it has just taken back; with ~25
    handoffs per run across collections xUnit runs in parallel, the race fired in **4 of 12**
    baseline runs. `HttpListener` cannot avoid it — its prefixes need a literal port, it has no
    ephemeral-bind mode, and it reports nothing about what it bound. New
    `TestPorts.BindWithRetry` retries the whole lease-release-bind sequence on a **new** lease,
    five attempts, then reproduces the original failure. Applied in `HttpAgonesSdkTests`,
    `HttpAgonesSdkAddressTests` and `MetricsEndpointTests`. The last also retries on
    `MetricsEndpoint.TryStart` returning `null`, because it swallows the bind error by design
    (a metrics endpoint must not kill the game server) so the collision arrived as
    `Assert.NotNull` rather than as an exception. A genuine bind regression fails all five
    attempts and still fails the test.
  - **11 Redis-gated tests skipped while reporting a cause that had not happened.**
    `RedisFixture.Available` collapsed every failure into one message reading
    `docker unavailable, no redis to test against`, including runs where docker was plainly
    available (Postgres-gated tests ran alongside) and only the container readiness probe had
    timed out. `EphemeralRedis.StartAsync` now returns the *outcome*, and the two states are
    treated differently: **no docker daemon** is an absent dependency and still skips; **docker
    answered but the container never became usable** now **fails**, naming the real cause. The
    readiness deadline moved from `DateTime.UtcNow` to `Stopwatch` — this host's
    `CLOCK_REALTIME` runs 10-17% fast and has been observed stepping backwards (#153), so the
    "60s" budget was expiring after ~51s of real time and turning load into absent coverage.
    Same wall-clock fix in `RegistrationServiceTests` (two deadlines) and in
    `EphemeralPostgres.WaitReadyAsync`, which carried the identical defect. `docker run` also
    retries on a fresh lease when the published port is taken, so the new hard-fail cannot be
    triggered by the port race above.
  - **Redis TTL assertions now read the level, not the decay.** `RedisServerRegistryTests`
    compared two `PTTL` reads on the stated grounds that decay is "immune to clock steps
    (see #161)". It is not, and the comment has been corrected: a run wrote a **15s** TTL and
    Redis reported **17.23s** remaining, which is impossible under a monotonic clock — Redis
    derives `PTTL` from its own wall clock, where a `Stopwatch` in this process cannot reach.
    `Register_WritesTheExactHashShapeTheGatewayReads` now asserts
    `InRange(ttl, 0, configured)` from a single self-consistent read, and
    `Heartbeat_ReArmsTtl_AndReportsMissingEntry` asserts `InRange(after, ttl-1s, ttl)` instead
    of `after > before` — pinning the value the product must write rather than only its
    direction.
  - **`Heartbeat_KeepsTheEntryAliveBeyondItsTtl` ran at half the margin its comment claimed.**
    The comment said a 2s TTL gives a "~667ms" heartbeat interval; `RegistryDefaults
    .HeartbeatInterval` is `Math.Max(1000, ttl/3)`, so it was 1000ms and the test had a 2x
    margin, not production's 3x. TTL raised to 3s (the smallest the floor does not distort)
    **and the wait raised 5s -> 8s with it**, so the entry still outlives more than two full
    TTLs — raising the TTL alone would have left the wait shorter than one TTL, which a dead
    heartbeat would also survive.
  - **`ConnectionManagerTests` had a real data race, and a deadline that measured the box.**
    `_tcpPairs` was a plain `List<T>` mutated from all four `Task.Run` bodies with no
    synchronisation; it is now a `ConcurrentBag<T>`. A dropped entry there is a socket triple
    `Dispose` never closes, leaking into the next test. `ConcurrentAccess_NoDeadlock` also
    opened a real loopback listener, connect and accept **inside** its timed region — 400
    handshakes and 1200 sockets against a 10s budget, median 5.21s under load — while its
    named failure mode is structurally impossible (`ConnectionManager` is a
    `ConcurrentDictionary` with no locks). The connections are now built up front and the
    **10s deadline is kept**: with the sockets hoisted out it is a real liveness assertion
    again and still fails immediately if a lock is introduced.
- **`sgl-release-reminder` reported unreleased work that did not exist.** It counted commits between
  the tag and HEAD touching `Shared.GameLogic/`. This repo squash-merges, so the squash commit on
  `main` carries a new sha and no parent link to develop's individual commits, and the count
  re-includes everything the squash already absorbed. On introduction it claimed **8 unreleased
  commits** on `develop` — listing, among them, the release commit that created the tag — while
  `sgl-v0.1.9`, `develop` and `main` all held the byte-identical tree `ae67c33c`. Acting on it would
  have published a new version of an unchanged package.
  It now compares `git rev-parse <ref>:<path>`, which is immune to how the merge was made — the same
  reason `cleanup-branches.yml` compares trees rather than trusting `git branch --merged`. The
  report also shows the file-level diff instead of a commit list, since commit topology is not a
  reliable artefact across a squash merge.

### Added
- **`TickBreakdownBench`: the tick-breakdown harness issue #162 says is missing, committed and
  re-runnable.** `BENCH_TICK=1 dotnet test -c Release --filter FullyQualifiedName~TickBreakdownBench`;
  skipped by default. `Stopwatch.GetTimestamp()` only, never a wall clock (#153), stated in the
  file's own doc comment so the next reader need not trust the commit message.
  At **200 viewers `TickOnce` is ~121 µs, of which the AOI gather is 77–83% and the entire system
  schedule is 0.5 µs**; at 500 viewers 897 µs with the gather at 78.8%. Scan cost is a consistent
  2.5–3.9 ns per entity examined, O(viewers × entities). This settles where the tick budget goes:
  the brute-force AOI scan, not simulation.
  On the docs' "serialization is 4–6% of the tick": **obsolete rather than wrong.** Those figures
  decompose a pre-stage-4 phase B; `Encode` and `ToByteArray` are no longer on the tick thread at
  all, so the denominator no longer contains the numerator and a committed harness cannot express
  the claim. Partially addresses #162 (the ADR-12/DESIGN.md stage-4 µs remain unverifiable).
  Also measured: off-tick encoding is **not free to the tick** — the same 200-viewer tick costs
  274 µs with every write task live against 149 µs idle, measured in both orders.
- **`DESIGN.md`: "Where the tick budget goes, and when parallelism starts to pay".** Guidance for
  whoever implements real gameplay later, written as thresholds to check rather than a narrative:
  the measured tick breakdown, the crossover points (~70 000 entities for component work, ~500
  viewers for a pooled AOI gather, **no reproducible gain at 200**, nothing at 50), what not to do
  with the number attached (parallelising the schedule is one to two orders of magnitude slower), the testable
  condition under which that changes (`ComponentAccess.IsDisjointFrom` over two non-structural
  systems), how to re-measure, the clock rule, and the two measurement traps that produced wrong
  numbers before being caught (a spinning barrier-parked pool inflating neighbouring arms; tier-0
  JIT making the first configuration in a process read impossibly flat).
  It closes by restating the `TEAM.md` boundary in operational terms: **synthetic load inside a
  benchmark is fine; synthetic gameplay inside `GameServer/` is not** — if a performance change
  only looks good against a workload invented to justify it, the measurement is what is wrong.

- **`EcsWorld.SimWorkerPool`: the simulation workers are now parked and reused, not created per
  region.** `UpdateComponentsParallel` used to `new Thread` per worker per region and join them,
  which cost **165–225 µs per additional worker** before any work ran. The pool starts N dedicated
  threads lazily, parks them on a per-worker generation counter (own cache line, `ManualResetEventSlim`
  for the blocked case, interlocked countdown for the join), and wakes only the workers a region
  actually uses.
  Measured on this host, workers parked — which is what the live tick always meets, since regions are
  66 ms apart: an empty region costs **32-35 / 52-54 / 94-95 µs at 2 / 4 / 8 workers**, i.e. **13–18 µs
  per additional worker at w≥4**, against 178 / 474 / 1094 µs before. Break-even against a serial pass
  over the same component work moved from **~70 000 entities to ~8 000**. Three overhead-floor runs and
  three crossover sweeps; the ratios reproduce, the absolute p99s do not (3–10× the median on a shared
  box).
  Not a `Barrier`, deliberately: a barrier rendezvous measures 150 µs at 4 workers against 48 µs for a
  semaphore-style one. Not thread-pool threads either — the two properties the per-region shape was
  chosen for are preserved. Threads are owned by the world, and each sets `_workerSlot` **once at
  start and never again**, so slot identity, and with it slot-ordered structural replay, is more
  stable than before rather than less. `workerCount: 1` still starts no thread and runs inline.
- **`EcsWorld.ReadAllParallel`: the AOI gather can now be split across those workers.** This is the
  phase the pool was built for: at 200 viewers the gather is **77–83% of `TickOnce`** while the entire
  system schedule is 0.5–1.9 µs. It carries **none** of the determinism machinery the write-side
  region needs, and that is checked rather than assumed — `WorldReader` exposes only pure reads, so a
  read region has no structural ops whose replay order could matter, and `PooledGatherEquivalenceTests`
  compares the pooled gather against the serial one element-for-element at 2, 4 and 8 workers.
  **Off by default** (`--gather-workers` / `GAMESERVER_GATHER_WORKERS`, default `1` = the previous
  serial path exactly) and gated at 500 viewers, because the gain is conditional and two measurements
  disagree in the middle: a loss at 50 viewers (0.51–1.05×), **disputed at 200** — 2.06–2.08× measured
  on the phase across three runs within 1% of each other, but 0.96–1.27× measured through the whole
  tick — and a gain at 500 on both (1.8–2.4× phase-level, 2.0–2.7× through the tick). Turning it on by
  default would be quoting the phase number for the tick.
- **`AoiGatherBenchmark`** (`BENCH_PARALLEL=1`), measuring serial against pooled gather at 50 / 200 /
  500 viewers with arms interleaved inside a run, plus `ParallelPrimitiveBenchmark.Bench1b_ParkedOverheadFloor`
  for the dispatch cost with workers parked rather than hot.
- **`docs/DESIGN.md`: "Where the tick budget goes, and when parallelism pays".** Written for whoever
  starts gameplay work: the measured per-phase tick breakdown, the two thresholds to check a workload
  against (~8 000 entities for component work, ~500 viewers for the gather, nothing at 50), the number
  attached to what not to do (parallelising the schedule is a **118× regression** at the live
  workload — the multiplier moved but the verdict did not; see the precision note in ADR-12),
  how to check the condition that would change
  the answer (`ComponentAccess.IsDisjointFrom`), and the five measurement rules — including the two
  traps that produced wrong numbers here.

### Fixed
- **`ParallelPrimitiveBenchmark` measured tier-0 JIT code for its first configuration.** The first
  arm in a process read impossibly flat — 500 entities slower than 2 000, and 30 entities at
  103 ns/entity against 9.5 ns/entity for the same body at 10 000 — because per-arm warm-up rounds
  supply neither the call count nor the wall time tier-1 promotion needs. `WarmUpJit` now exercises
  the whole shape on a throwaway world first. The `Bench5` schedule ratio was wrong by ~10× because
  of this.
- **A spinning worker inflated whatever was measured after it, by up to 6×.** With a 25 µs
  worker-side spin, a serial pass over 30 entities read 12.5 µs; with the spin off, 1.9 µs. Workers
  now park immediately and only the region owner spins — which also matches the live tick, where
  regions are 66 ms apart and the spin could only ever collect the cost.

- **`ParallelPrimitiveBenchmark`: what `UpdateComponentsParallel` actually costs, committed and
  re-runnable.** `BENCH_PARALLEL=1 dotnet test -c Release --filter ParallelPrimitiveBenchmark`;
  skipped by default so CI is unaffected (810 passed / 7 skipped with it in place). `Stopwatch`
  only — never a wall clock, per #153 — with arms interleaved round-robin inside one run so a load
  spike hits all of them rather than one.
  Headline numbers: **165–225 µs per additional worker** before any work runs; break-even against
  serial at **~70 000 entities** while the live world holds 30; peak speedup **1.28×** at 100 000
  entities with two workers, and `w=8` slower than serial even there. Parallelising the current
  three-system schedule would be **one to two orders of magnitude slower** for zero overlap — measured
  13×-824× across implementations and runs, since the serial arm is 1-11 µs and the ratio moves with
  load while the direction does not.

  three-system schedule stays **one to two orders of magnitude slower** for zero overlap; the serial
  arm is 1-11 µs so the digits move with load while the direction does not.
  Two results overturn the obvious assumptions. The read/write lock is **not** the constraint — the
  write lock is taken once on the calling thread before the first `new Thread`, whole-region cost is
  0.04 µs, and worker bodies differ by only 1.05–1.4×, the signature of no serialisation; the
  ceiling is per-region thread creation, and the change that would make this pay off is a persistent
  worker pool on a barrier. And slot-ordered replay is **cheaper** than a shared queue, so the
  determinism guarantee costs nothing.
  ADR-12's parallelism section now carries these figures, so "the schedule runs serially" is a
  decision with a number behind it rather than an argument.
- **ADR-12's count of the order-sensitive determinism tests corrected** from two to three, by
  inspection: `WorkerCountDoesNotChangeTheResultingWorld` compares a slot-ordered 1-worker digest
  against a 4-worker one and cannot survive arrival-order replay either. Also recorded that
  `ASpawnInsideAParallelRegionIsNotVisibleUntilTheRegionEnds` is mislabelled — it claims to cover
  "every worker" but runs `workerCount: 1`, which starts no thread.
- **`sgl-release-reminder.yml`: catch the case where `publish-shared-gamelogic` goes green and
  publishes nothing.** That workflow derives its tag from `Shared.GameLogic/package.json` and skips
  both tag and release creation when the tag already exists — reporting success either way. So SGL
  changes that land without a version bump produce a green run that released nothing, and nobody
  investigates a green run.
  The consequence is not a late release. The client consumes SGL as a UPM git package pinned to a
  tag, so an unreleased commit is one it can never resolve, while `Packages/manifest.json` keeps
  pointing at a tag that works and every build stays green. The golden vectors replay fixtures from
  that pinned package, so the one cross-language check we have keeps validating the old behaviour
  and keeps passing.
  **Warns before the promotion, fails on `main`.** Batching several SGL commits and bumping once
  before promoting is a legitimate way to work, so a pre-promotion warning must not block it; on
  `main` the publish has already run and released nothing, which is a defect. Measured on
  introduction: `main` was level with `sgl-v0.1.9` while `develop` already carried **8 commits
  touching `Shared.GameLogic/`** under that same version.
- **`sgl-notify-client.yml`: a new `sgl-v*` tag now tells the client repo it exists.** Nothing in
  either repo knew the other did: the coupling is a UPM git URL in the client's `manifest.json`
  plus a resolved commit in its `packages-lock.json`, both edited by a human who has to remember.
  A release would land and the client would stay pinned to the old tag with no signal — and the
  golden-vector tests, which replay fixtures from the *pinned* package, would keep passing against
  the stale ones. The job dispatches the client's `sgl-pin-check` workflow, which reports whether
  its manifest and lock agree and how far behind the pin now is. **It deliberately does not bump
  anything** — moving to a new simulation version is a judgement call, and the two files must move
  together or the bump is silently ignored.
  This is the one thing `GITHUB_TOKEN` cannot do: it is scoped to the repository that minted it and
  cannot reach another repo at all. It dispatches a *workflow* (`actions: write`) rather than a
  `repository_dispatch` event, which would need `contents: write` — a permission the app
  installation has not been granted. The token is minted for one repo and one permission rather
  than the installation's full set.
- **`docs/rejected/` — approaches that were written, evaluated and not taken.** First entry is
  `2026-08-19-slow-client-rescale-and-skip.patch`: the #154 fix that rescaled multi-interval
  snapshot samples (`StepLog.MovingIntervals`) instead of discarding them, and skipped the case via
  `[SkippableTheory]` when every retry stalled. Worth keeping because it was not hypothetical —
  3951c40 landed the rescaling on `develop` and dd316ca took it back out, so the next person to
  reach for the same idea can find out it was already tried. A sample spanning a lost frame is not
  a small measurement of one step, it is not a measurement of one step at all; dividing it down
  produces a plausible-looking number and averages away the repayment `ASilentClientsRepayment`
  exists to detect — the test keeps passing and loses the ability to fail. The patch is a record,
  not a backlog: it does not apply to the current tree and is not meant to be applied.
- **`--register-on-allocated` / `GAMESERVER_REGISTER_ON_ALLOCATED`: hold the registry entry
  back until Agones reports this GameServer `Allocated` (#151).** Off by default — with the
  flag unset the server registers immediately after `ReadyAsync()`, byte for byte the
  behaviour that shipped, so an unmigrated fleet sees no change.

  The problem it fixes was measured on k3d and recorded in ADR-18: every pod of the map
  fleet carries the same fleet-wide `GAMESERVER_MAP_ID`, so a second `Ready` replica is a
  second *live* server for that map with **no allocation involved** — scaling 1 → 2 put two
  members into `servers:map:map_01` within a second of the new pod reaching Ready, and
  `registry.FindServer` then hands live players the unallocated spare that Agones is free to
  delete on the next scale-down. With the flag on, a `Ready`-but-unallocated pod holds no
  registry entry and is genuinely spare, which is the unlock for `replicas > 1` and a buffer
  `FleetAutoscaler`.

  - `IAgonesSdk.GetStateAsync()` reads `status.state` from the same `GET /gameserver`
    document the address read already parses; `HttpAgonesSdk` now shares one fetch between
    the two so they cannot drift on what a non-2xx or an unparsable body means.
  - `AgonesAllocationGate.WaitForAllocatedAsync` polls it every second. An **unreadable**
    state is "keep waiting", never "assume allocated"; the wait has no timeout and never
    fails the server. It runs on a background task so the health loop keeps pinging (a pod
    that blocked on the wait would be killed for missing pings) and the listener keeps
    accepting.
  - **Ready still comes first.** This narrows ADR-14 decision 3 rather than reversing it —
    Ready remains a precondition of being allocatable and has simply stopped being sufficient
    for being registered. The Agones address read stays between Ready and registration
    (ADR-15 decision 2), and shutdown still deregisters before Agones `Shutdown`.
  - **Inert without Agones.** With `IsEnabled` false there is no GameServer object to reach
    `Allocated`, so honouring the flag would mean never registering; the server logs that it
    is ignoring it and registers at start-up. docker-compose, local runs and every test are
    unaffected.
  - **Deallocation and restart:** once registered, the entry stays for the life of the
    process and is removed only by the existing shutdown path or by its TTL. The gate is not
    re-armed and a state that stops reading `Allocated` does not deregister — Agones has no
    un-allocate (an `Allocated` GameServer leaves that state by being shut down, which ends
    the process anyway), and a second writer that could yank a live server out of the
    registry on one transient read failure is the two-writers-one-datum hazard ADR-1 forbids.
    A pod that restarts while `Allocated` re-registers at once, because the gate's first read
    already says so.
  - Shutdown settles an in-flight gate (bounded, 5s) before deregistering, so a registration
    cannot land *after* the deregistration and leave the gateway handing out a black hole
    until the 15s TTL reaped it.
  - Tests: `AgonesAllocationGateTests` (gate opens only on an exact `Allocated`, keeps
    waiting on every other state, on an unreadable one and on a throwing SDK, and returns
    false on cancellation), `HttpAgonesSdkAddressTests` state cases against the fake sidecar,
    and host-level cases pinning that a gated Ready pod writes nothing, that allocation
    releases it with the Agones-assigned address, that an already-`Allocated` pod registers
    immediately, that the flag is ignored without Agones, and that the default path never
    reads the state at all.
- **`/status` publishes `achieved_tick_hz` — a *measured* base-tick rate, from the monotonic
  clock (#144, #153).** The endpoint exposed a configured rate, a tick counter and an uptime,
  and no measured rate, so the obvious move for anyone checking whether the loop was healthy
  was `current_tick / uptime_seconds`. That mixes clocks, and on this host it reports a
  healthy 60 Hz loop as ~54 Hz: issue #147, filed against a server that was running at
  exactly 60, propagated into an ADR and blamed for a client prediction defect before being
  closed as not-a-defect. Fixing the field labels alone would have left that trap armed —
  the gauge is what disarms it, because an observer that has to supply its own clock will
  eventually supply a bad one and the result looks exactly like a server defect.

  `AchievedRateMeter` samples once per base tick from `Stopwatch.GetTimestamp()` — the same
  timestamps that pace the loop — over a 2 second sliding window. O(1) and allocation-free
  per tick, so it does not perturb the budget it measures. There is deliberately **no**
  overload accepting a `DateTime`: a wall-clock-derived achieved rate would reproduce #147
  *inside* the server, carrying the server's authority, which is worse than the bug it
  replaces. `0` means "no window completed yet", not "stalled"; `current_tick` distinguishes
  those, and it is documented rather than signalled with a null that would break typed
  readers.

  **Base timeline only.** The world and background groups are exact integer divisors of the
  base rate, so three measured rates would be one measurement plus two pieces of arithmetic —
  three things that can drift instead of one. Per group,
  `rate(gameserver_sim_group_runs_total[...])` is already the measurement.

  Also exported as the Prometheus gauge `gameserver_achieved_tick_hz`.

### Fixed
- **A join refused for capacity was completely silent (#145).** The capacity check called
  `SendError` and logged nothing, so `grep -c full` over a pod log during a 120-player run
  that was cut off at 100 joins returned **0**. An operator could not tell a server correctly
  turning players away from a server that was broken — the two produced identical logs.
  The refusal now logs at Warning with the user, the current count, the limit, and the fact
  that the limit is `GAMESERVER_CAPACITY` rather than a resource limit. Warning rather than
  Information because the number being hit is a chosen admission limit, so hitting it is the
  signal that the choice needs revisiting.

  Covered by `CapacityRejectionTests`, including the negative case — a join that fits must
  not log a capacity warning, or a line emitted on every join would satisfy the positive
  test. These are the first tests in the suite to assert on log output; everything else runs
  on `NullLoggerFactory`, which is precisely why a missing log line was invisible.

- **`/status` reported a rate nobody had configured (#144).** The endpoint filled
  `tick_rate` from the legacy `--tick-rate` / `GAMESERVER_TICK_RATE` scalar. No current
  deployment sets that variable, so the field reported the compiled-in default of **15**
  forever — on servers running the standard `SIM_CRITICAL_HZ=60` configuration, i.e. wrong
  by 4x, and silently disagreeing with both the startup banner and the join response. The
  Unity DOTS sample polls this endpoint and reads that field.

  The root problem was the shape, not the number: the server runs three simulation groups
  at three frequencies (ADR-13), so one unqualified rate cannot be right for every reader.
  `/status` now publishes rates derived from the resolved `SimulationRates`, each field
  named for its group:
  - `tick_rate` — kept, and **defined as the critical/movement rate, identical to the wire
    field `join_token_resp.tick_rate`** (normative definition in `docs/API.md`). It keeps
    its name because clients already read it under that name from both surfaces; what was
    wrong was its source, not its name. A contract test asserts the two surfaces cannot
    diverge — both read `SimulationRates.MovementHz`.
  - `sim_critical_hz`, `sim_world_hz`, `sim_background_hz` — the three configured group
    rates, explicit. `sim_world_hz` is the one that matters for a client jitter buffer and
    for bandwidth: snapshots broadcast on the world cadence, not the critical one.
  - `capacity` — the admission limit the server enforces, previously unobservable.

  The mapping now lives in a testable `ServerStatus.ApplyRates`; it was inline in
  `Program.cs`, a top-level-statement file with no seam, which is why it could read an
  unrelated variable for as long as it did without a test noticing.

- **`/status` reported uptime on the wrong clock.** `uptime_seconds` came from
  `DateTime.UtcNow` (`CLOCK_REALTIME`) while `current_tick` is advanced by a
  `Stopwatch`-paced loop (`CLOCK_MONOTONIC`). `current_tick / uptime_seconds` is the obvious
  way to derive an achieved tick rate, and on a host whose realtime clock runs 10-17% fast
  — this one does (#153) — that quotient reports a 60 Hz loop as ~54 Hz. That is precisely
  issue #147: a defect filed against a server that did not have one, because the observer
  supplied the clock. Uptime is now monotonic, so both terms of the quotient share a source.

  **This changes the meaning of a documented field, which this repo has been bitten by
  before, so it is stated rather than slipped in:** `uptime_seconds` is now elapsed process
  time, not a wall-clock difference. It therefore no longer follows a clock step — an NTP
  correction, a suspend/resume — and can disagree with `date`-derived arithmetic on a
  drifting host. That disagreement is the point: an elapsed interval should never have come
  from a wall clock, and the previous behaviour was not a feature anyone relied on, it was
  the bug. The alternative considered and rejected was adding a second field and leaving this
  one wrong; that keeps a field whose only use is to mislead.

- **`RedisServerRegistryTests` TTL assertion no longer breaks on hosts with clock steps
  (#161).** The test asserted an absolute remaining TTL (`Assert.InRange(…, 1, 15)`) and read
  16.87s against a 15s ceiling on a host whose `CLOCK_REALTIME` stepped backward during the
  window. A relative `TimeSpan` expiry (`PEXPIRE`) cannot exceed its configured TTL by
  construction — Redis computes the deadline on its own clock — so the reading was a backward
  clock step inflating `deadline − now`. Replaced with a decay assertion: read the TTL twice
  with a 500ms gap and assert the second is strictly less than the first. Monotonic regardless
  of clock steps in either direction.
- **`SlowClientMovementTests.AnExplicitStopIsNotTreatedAsLostTime` no longer flakes at
  `critical:15` (#154).** A scheduling hiccup at the 66.7ms tick interval produced a snapshot
  pair spanning two world ticks instead of one, with ~2x normal movement. The test read that
  as a repaid pause and failed. Fixed by adding `LargestSingleStepAfterResume(worldEvery)`
  which discards multi-interval pairs (`FrameGap > worldEvery`), keeping only single-tick
  samples. The repayment test (`ASilentClientsRepayment_IsBoundedByTheCap`) still uses the
  unfiltered `LargestAfterResume()` because multi-tick samples there are legitimate repayment
  steps, not scheduling artifacts.

### Documentation
- **Distinguished clock *rate skew* from clock *steps* in `BENCHMARK.md`, with the sign table
  that tells them apart (#153).** This host has both faults and they need different responses:
  rate skew understates any measured rate and is fixed by never deriving a rate from the wall
  clock; a step corrupts a single reading and is not fixed by that rule at all. Added because
  matching on magnitude alone already produced one wrong attribution — a Redis TTL assertion
  reading **16.87s against a 15s ceiling** looked like the 10-17% skew at +12.5%, but the
  registry sets a *relative* expiry (`PEXPIRE`), so Redis computes the deadline on its own
  clock and the remainder cannot exceed 15s by construction; and decisively, a fast clock makes
  a TTL decay faster, so it reads **lower**, never higher. The observation ran the wrong way for
  the mechanism it was blamed on. Recorded as a worked example with the rule it teaches —
  **magnitude matching is not diagnosis, confirm the sign** — which is the same discipline #147
  failed. The Redis flake itself is deliberately not fixed or filed here: it is out of scope,
  the backward-step hypothesis is not reproducible on demand, and hardening a test against an
  undemonstrated cause is how a flake acquires a wrong fix that hides it. Refs #153, #147.
- **`BENCHMARK.md` and `K3S.md` now point at the measured `achieved_tick_hz` instead of warning
  people off arithmetic (#153/#144).** The gauge landed with #144, so the docs give the answer
  rather than only the prohibition: read **`achieved_tick_hz`** on `/status` or
  **`gameserver_achieved_tick_hz`** on `/metrics`, and compare it against the configured
  `sim_critical_hz` — a healthy server has the two equal to within rounding. Both are fed once
  per base tick from `Stopwatch.GetTimestamp()`, over a 2s sliding window. Documented the one
  way to misread it: **`achieved_tick_hz == 0` means "not measured yet"** (process younger than
  ~2s, no completed window), not a stopped loop — `current_tick` distinguishes those, and a
  freshly scheduled k3d pod will show `0` briefly. Also recorded that the gauge covers the
  **base timeline only** — world and background are exact integer divisors, so three measured
  rates would be one measurement plus two pieces of arithmetic; per-group measured rates come
  from `rate(gameserver_sim_group_runs_total[...])`. The `current_tick / uptime_seconds`
  quotient is documented as wrong in one of two ways depending on build: clock-skewed before
  the #144 uptime fix (observed live at **54.10 Hz** on a loop genuinely running 60), and a
  since-boot average that hides recent degradation after it. Notes the consequent behaviour
  change — `uptime_seconds` is elapsed process time now, so it no longer follows a clock step
  and can legitimately disagree with `date`-derived arithmetic. Links
  `gameserver-dotnet/docs/METRICS.md` rather than restating it. Refs #153, #147, #144.
- **Warned that the achieved tick rate must not be computed from `/status` (#153).** The
  endpoint reports `tick_rate` (the *configured* rate), `current_tick` and `uptime_seconds`,
  which invites `current_tick / uptime_seconds` — but `uptime_seconds` is derived from
  `DateTime.UtcNow` (`GameServer/Program.cs`), i.e. `CLOCK_REALTIME`, which runs 10-17% fast
  on this host. The quotient therefore reads **~51 Hz on a healthy 60 Hz loop** and **~12.9 Hz
  on a healthy 15 Hz loop**, reproducing #147 from inside the server's own status endpoint
  rather than from `date`. Documented in `BENCHMARK.md` and `K3S.md` with the safe
  alternative (`gameserver_tick_duration_seconds` on `/metrics`, built from
  `Stopwatch.GetTimestamp()`). **No code change made here** — `ServerStatus` and the missing
  `Stopwatch`-derived achieved-rate field belong to #144 and were flagged to its owner rather
  than changed under it. Refs #153, #147, #144.
- **`BENCHMARK.md` records the k3d serverlb as a third local-measurement trap (#143).** On k3d
  the Agones port range is published by an nginx TCP proxy, so a capacity sweep through an
  Agones pod measures the proxy: snapshot interval p99 **211.9 ms** through the serverlb against
  **72.7 ms** direct to a compose server, same binary and load. Nothing already in the document
  was measured that way — Part I and Part II both ran against a directly-dialled server — but
  the local Agones rig is the obvious next place someone would sweep, so the trap is recorded
  next to the existing confounds with the rule to prefer the compose or direct-to-node path.
  Refs #143, ADR-16.
- **The host clock is a measurement hazard, and every BENCHMARK figure has now been audited
  against it (#153).** `CLOCK_REALTIME` on this WSL2 box runs *fast* relative to
  `CLOCK_MONOTONIC` — measured at **+11.1%, +16.7% and +16.65%** in three sessions on
  different days — and the amount drifts, so it cannot be corrected with a constant, only
  avoided. `backend/docs/BENCHMARK.md` gains the twenty-second reproduction, the rule
  (**never derive a rate from a wall clock on this box**), and a figure-by-figure audit
  traced to source. **Verdict: no figure in the document is affected.** Tick p50/p99/mean
  come from `Stopwatch.GetTimestamp()`/`Stopwatch.Frequency`; every client-side rate,
  latency and the achieved `ticks/s` come from Go `time.Time` subtraction, which uses the
  monotonic reading Go embeds in `time.Now()`; peak RSS is a byte count with no interval in
  it; and the Protobuf-vs-JSON savings and the 5:1 `still`-vs-`cluster` ratio are ratios
  within one run, which would cancel a shared skew anyway. Corrected one piece of wording
  that said otherwise — §2 described the snapshot interval as a "wall-clock gap", which
  would have led a reader to discard a sound figure. Also recorded why the **14.7Hz** drift
  is *not* this bug and the arithmetic that proves it: a 16.7% fast clock would have made
  15Hz read as ~12.9, not 14.7, so timer granularity remains the live explanation. The
  hazard is not hypothetical — it produced #147 ("the tick loop runs at 54 Hz while
  advertising 60"), which was filed, propagated into an ADR in an open PR, and blamed for a
  client prediction defect before being closed as not-a-defect; `TickLoop` paces on
  `Stopwatch` and the observer timed it with `date`. Refs #153, #147, ADR-7.

## [v1.5.2] — 2026-08-17

### Fixed
- **`SlowClientMovementTests` measured the transport and blamed the simulation.** Two of its
  cases flaked on CI during one afternoon, each costing an investigation, and both readings
  were wrong in the same direction: they reported a defect in a server that had behaved
  correctly.
  - `AnExplicitStopIsNotTreatedAsLostTime` judged **every** sampled step, including those
    from the movement phase *before* the pause it is named for. Under load the server's own
    tick loop runs late and the elapsed-time step then integrates two ticks into one — which
    is #100 working as specified. That lands on exactly `2.00x`, the value the threshold
    rejects. Observed at `0.6667@tick9` with the pause not ending until ~tick 21. It now
    judges only samples at or after the restart, with the boundary taken from the snapshot
    stream's own tick rather than from wall clock.
  - Samples spanning a **lost** snapshot are discarded. The outbound channel drops the
    oldest frame under load; when the dropped frame mentioned the player, the next mention
    is two steps away and the raw difference again reads as exactly `2.00x`. Lost frames are
    detected by tracking the tick of *every* snapshot, not only those carrying the player —
    which is what distinguishes a dropped frame from an entity that legitimately did not
    move and so was absent from a delta.
  - `MeasureAsync` took "the newest position seen", which deltas and drops can leave several
    ticks stale, reading as a short distance — again the failure shape. It now requests a
    keyframe (`MsgResync`) and reads the position out of that, which carries every entity in
    the AOI unconditionally.
  - Failures now print the sample set: count, how many were before the restart, lost frames,
    discarded pairs, and the three largest steps with their tick and gap. The first
    occurrence after adding it identified the cause immediately, having previously been
    misattributed twice.

  **Rejected approach, recorded because it looked right.** Dividing each step by its tick gap
  removes the drop artefact — and also removes the defect: banked repayment puts a whole
  silent interval's travel into one tick and the previous mention is a whole interval
  earlier, so the quotient comes back at exactly one normal step. Both banking tests then
  measured the defect as *absent* while passing. Caught by running them; it would have
  shipped two permanently green, permanently blind tests.

## [v1.5.0] — 2026-08-17

### Added
- **`GAMESERVER_ADVERTISE_HOST` / `--advertise-host`** — host-only override for the address
  composed from the Agones GameServer status. **Host** = this value if set, else
  `status.address`; **port** = always the Agones-assigned `game` port, never configurable.
  - **Measured, not theorised.** ADR-15 warned that `status.address` is the *node* address;
    the consequence was not drawn until a live `portPolicy: Dynamic` GameServer on k3d
    (k3d v5.8.3, k3s v1.31.5, Agones 1.59.0, ports 7000-7100 published by the serverlb)
    reported `172.20.0.3:7008` and was probed: `127.0.0.1:7008` answers from WSL2 (`PONG`)
    and from Windows, where the Unity client runs (`Test-NetConnection` True), while
    `172.20.0.3:7008` is refused from WSL2 and unreachable from Windows. **The read gets the
    port exactly right and the host wrong** — the port is the half only Agones can supply,
    the host is a deployment fact the cluster cannot know.
  - **The two address knobs do not overlap, on purpose.** `GAMESERVER_PUBLIC_ADDR` is a full
    `host:port` used when Agones is **off**; `GAMESERVER_ADVERTISE_HOST` is host-only and used
    when Agones is **on** and the status read succeeded. Setting the latter with Agones off
    logs a warning and changes nothing; setting it to a full `host:port` by mistake logs a
    warning, honours the host and discards the port.
  - **Not applied when the status read fails.** With no Agones port to pair it with,
    composing the override host with a *configured* port would invent an address that was
    never assigned to anything — a plausible-looking value pointing nowhere, harder to
    diagnose than the honestly-wrong configured one. That path falls back unchanged.
  - IPv6 hosts are bracketed when composed (`[2001:db8::1]:7008`), since the gateway hands
    the string to clients verbatim and a bare `::1:7008` does not parse as an endpoint.
  - The composition logs which half came from where — `Advertising 127.0.0.1:7008 (host from
    GAMESERVER_ADVERTISE_HOST, port 7008 from Agones status)` — because when this is wrong it
    is wrong silently: the server runs, the registry looks healthy, and only the client knows.
  - 24 further tests: override applied, override unset (pre-override behaviour pinned),
    Agones disabled, failed read, hostname hosts, blank-as-unset, a value carrying a port, and
    host normalisation including bare and bracketed IPv6.
- **The server learns its own dialable address from Agones** (`GameServer/Agones/AgonesSdk.cs`,
  `GameServer/Registry/RegistrationService.cs`, `GameServer/Server/GameServer.cs`) — ADR-15
  decision 2, option (A). `IAgonesSdk` gains `GetAddressAsync()`; `HttpAgonesSdk` implements it
  as `GET /gameserver` against the sidecar, taking `status.address` and the port whose **name**
  is `game`, and the host advertises that pair into Redis instead of its configured address.
  - **This is what has kept the Agones path from ever carrying a player**, and it is not the
    health loop. `deploy/agones/fleet-map-dotnet-dev.yaml` uses `portPolicy: Dynamic`, so
    Agones assigns the host port at scheduling time and no static value can be correct: the
    manifest passes `--addr=:9000` and sets no `GAMESERVER_PUBLIC_ADDR`, so the server
    registered the hostless `:9000`, the gateway copied it into `MsgEnterWorldResp.ServerAddr`
    verbatim (`transfer/map_assign.go` → `server/server.go`), and the client dialled nothing.
  - The port is chosen **by name, never by index** — matching `ports[].name` in the fleet
    manifests and `gamePortName` in the gateway's `registry/agones_allocator.go`. `ports[0]`
    works right up until a fleet declares a second container port, and then silently
    advertises the wrong one.
  - The read sits **between `ReadyAsync` and the registry write**, and both halves are
    load-bearing: the address does not exist until the pod is scheduled, and the *first* value
    written to Redis must already be correct — a value repaired one heartbeat later is a
    15-second window in which the gateway hands clients a dead address.
  - **Falls back to today's exact resolution on everything**: Agones disabled (the read is not
    even attempted), sidecar unreachable, non-2xx, unparsable body, a status with no address,
    or no port named `game`. Each logs a warning and none is fatal, for the same reason as the
    rest of this class — a server nobody can reach still serves the players already on it.
    Running outside a cluster is byte-for-byte unchanged.
  - `RegistrationService` gains `PublicAddr` and `OverridePublicAddr(string)`. The override
    throws after `StartAsync` rather than half-applying, since by then the wrong value is
    already in Redis.
  - The AOT rules are intact: one source-generated `JsonSerializerContext` for the three fields
    read, no reflection-based serialization, no new package (`System.Net.Http` is in-box —
    the official Agones C# SDK is gRPC, which is why ADR-14 decision 1 chose HTTP).
  - Start-up logging: under Agones a hostless `--public-addr` is now reported as *expected*
    rather than as "clients will fail to connect", because it is no longer the value that
    gets registered.
  - 28 tests (`GameServer.Tests/Agones/`, 46 in the directory total): the success shape, a
    500, an absent sidecar, malformed JSON, a missing/empty address, an out-of-range port, a
    missing `game` port, and port selection where `game` is **not** index 0; plus the wiring —
    the assigned address is the first thing registered, the read lands after Ready and before
    registration, a failed read registers the configured address, and with Agones disabled the
    SDK is never asked and the configured address is registered unchanged.
  - **The response shape is observed, not assumed.** The success fixture is a verbatim capture
    from a live Agones **1.59.0** sidecar (`kubectl port-forward` to
    `map-servers-dev-kl485-gsmrh` in `rpg-realtime`), which returned HTTP 200 and
    `{"status":{"address":"192.168.65.3","ports":[{"name":"game","port":7691}], ...}}`. What
    remains unproven is this server making that call from inside a pod.
- **Real Agones SDK over the HTTP sidecar** (`GameServer/Agones/AgonesSdk.cs`) — ADR-14
  stages 1-3. `HttpAgonesSdk` POSTs an empty JSON body to `/ready`, `/health`, `/allocate`
  and `/shutdown` on `localhost:9358` (`AGONES_SDK_HTTP_PORT` overrides the port; an
  unparsable value warns and falls back rather than refusing to boot, because a server that
  will not start is a restart loop). HTTP and not the official C# SDK on purpose: that SDK is
  gRPC and would pull `Grpc.Net.Client` into a module whose rules are NativeAOT-compatible and
  no external dependencies — `System.Net.Http` is in-box and the body is a string literal, so
  no serializer is involved at all.
  - **No method throws.** A missing, slow or 500-ing sidecar is logged and swallowed: every
    call site is start-up or a background loop, and an exception in either turns a sidecar
    hiccup into a dead game server. Health failures are *counted* rather than silently
    dropped — first failure warns, every fifth consecutive one logs an error naming the count,
    a recovery logs the gap — because Agones restarts the pod when pings stop, so a swallowed
    error would otherwise hide the cause of a real restart.
  - `--agones` / `AGONES_ENABLED=true` now selects it; the start-up warning saying the flag
    "has NO effect" is gone because it became false. Unset still means `NoopAgonesSdk`.
  - `IAgonesSdk` gains `IsEnabled`. The health loop keys off it and no longer runs against the
    no-op (ADR-14 decision 4): it used to log "health loop started" and then report nothing to
    anybody, which reads in a log exactly like a working liveness contract. **This is the one
    behaviour difference with Agones disabled** — no health-loop log lines.
  - Health ping interval 2s against the fleet manifest's `periodSeconds: 5`, so two pings fit
    one window and one dropped request is not a strike.
  - `AllocateAsync` fires once, on the first player to join, off the join's critical path.
    Nothing balances it on the way down: Agones has no un-allocate, and an Allocated
    GameServer leaves that state by being shut down.
  - Ordering per ADR-14 decision 3 — Ready before the Redis registry write, deregister before
    Agones Shutdown — was already what `GameServerHost.RunAsync` did; it is now commented as a
    contract and pinned by tests, because it is invisible in a log and silently reversible by
    anyone reordering two awaits.
  - 18 tests (`GameServer.Tests/Agones/`): the four paths against a real local `HttpListener`,
    a 500 and an absent sidecar not throwing, port resolution including four bad values, the
    Ready-before-register and deregister-before-Shutdown orderings, Allocate-once, and the
    disabled build reporting nothing while still registering at the same point.

> ⚠️ **Not proved against Agones.** No C# server in this project has ever reported Ready to a
> real sidecar. The tests stand a local `HttpListener` in for it, which pins the HTTP shape and
> the failure behaviour and nothing about Kubernetes. ADR-14 stage 4 — deploy the dotnet fleet
> and watch for a restart loop — is where this first gets evidence; until then the fleet
> manifest's health block stays `disabled: true`.

### Documentation
- **ADR-14's decision 3 asked for work that was already done.** It states that the server
  must register into Redis only after reporting Ready, written as though that were pending.
  `GameServer.RunAsync` already does it: the bind completes at
  `GameServer/Server/GameServer.cs:349`, `ReadyAsync()` runs at 356, `_registration.StartAsync()`
  at 364, and the descent deregisters at 443 before `ShutdownAsync()` at 450. What was actually
  missing was decision 1 alone — `Program.cs:365` hardcoded `new NoopAgonesSdk()`, so a
  correctly ordered sequence of calls all landed on the no-op.

  The decision stands as the rule; it needs a test pinning the order against a future refactor,
  not a restructure. Corrected in place with a dated note rather than edited away, because an
  ADR that asks for finished work sends the next reader hunting for it — the same failure the
  ADR-10 and nakama status corrections fixed earlier the same day.

### Documentation
- `docs/README.md`: new "Agones (`--agones`, `AGONES_SDK_HTTP_PORT`)" section — the four
  endpoints, the lifecycle order, the health cadence, the never-throws rule and what is still
  unproven. The flag table row no longer describes a stub, and `AGONES_SDK_HTTP_PORT` is listed.
- `docs/README.md`: that section now also documents `GET /gameserver`, why the advertised
  port comes from the GameServer status under `portPolicy: Dynamic`, the by-name port
  selection, and the fallback list. The `status.address`-is-the-node-address limit is no
  longer a caveat but a sub-section with the k3d reachability matrix that measured it, the
  `GAMESERVER_ADVERTISE_HOST` resolution table, and a side-by-side of the two address knobs
  so the wrong one is harder to reach for. The `--public-addr` and `--agones` flag rows say
  Agones overrides the configured address, and `--advertise-host` is listed.
- **ADR-14 — Agones owns the pod, Redis owns the lookup; the C# server's SDK is a stub and must
  be written over the HTTP sidecar** (`backend/docs/ARCHITECTURE-DECISIONS.md`). Accepted
  2026-08-17, **not yet implemented** — nothing in it has shipped, and it must not be cited as
  evidence that Agones works for this server.
  - Records what the startup log already admits: `GameServer/Agones/AgonesSdk.cs` is 58 lines
    of interface plus `NoopAgonesSdk`, the only implementation in the solution, so `--agones` /
    `AGONES_ENABLED` parses, logs a warning, and changes nothing. The gateway half is real and
    tested (`gateway/registry/agones_allocator.go`), which is why the gap is one-sided.
  - Four consequences named: an unserved map cannot be entered, a full map is refused because
    ADR-2's allocation branch cannot produce a live server, a crashed server is dropped from
    Redis by TTL but never replaced, and dungeon-per-party instancing cannot exist —
    `--mode=dungeon` today only widens the disconnect hold window from 30s to 60s.
  - Decides the SDK is implemented over the **Agones HTTP sidecar on `localhost:9358`**, not
    the official C# SDK, which is gRPC and would pull `Grpc.Net.Client` against this module's
    NativeAOT and minimal-dependency rules. The deleted Go server's `agones/sdk.go` (101 lines,
    at `670a803^`) is the shape reference.
  - Decides the ownership split ADR-1 requires: Agones owns pod lifecycle, Redis owns the
    `map_id -> server` lookup, and the server registers into Redis **only after** reporting
    Ready — deregistering before `ShutdownAsync` on the way out.
  - Notes that `deploy/agones/fleet-map-dotnet-dev.yaml` sets a 5s health period and no
    `disabled: true`, so deploying it today would restart-loop the pod; and that the cluster
    still runs `map-servers-dev` / `dungeon-servers-dev` on `rpg-mmo/gameserver:dev`, the Go
    server deleted in `670a803`. Retiring those is stage 8 of eight.
  - Leaves explicitly open whether the realtime tier moves to Kubernetes at all — dev, staging
    and production all run `DEPLOY_MODE=containers`, so Agones is a parallel path today.

### Fixed
- **`SlowClientMovementTests` measured the transport and blamed the simulation.** Two of its
  cases flaked on CI during one afternoon, each costing an investigation, and both readings
  were wrong in the same direction: they reported a defect in a server that had behaved
  correctly.
  - `AnExplicitStopIsNotTreatedAsLostTime` judged **every** sampled step, including those
    from the movement phase *before* the pause it is named for. Under load the server's own
    tick loop runs late and the elapsed-time step then integrates two ticks into one — which
    is #100 working as specified. That lands on exactly `2.00x`, the value the threshold
    rejects. Observed at `0.6667@tick9` with the pause not ending until ~tick 21. It now
    judges only samples at or after the restart, with the boundary taken from the snapshot
    stream's own tick rather than from wall clock.
  - Samples spanning a **lost** snapshot are discarded. The outbound channel drops the
    oldest frame under load; when the dropped frame mentioned the player, the next mention
    is two steps away and the raw difference again reads as exactly `2.00x`. Lost frames are
    detected by tracking the tick of *every* snapshot, not only those carrying the player —
    which is what distinguishes a dropped frame from an entity that legitimately did not
    move and so was absent from a delta.
  - `MeasureAsync` took "the newest position seen", which deltas and drops can leave several
    ticks stale, reading as a short distance — again the failure shape. It now requests a
    keyframe (`MsgResync`) and reads the position out of that, which carries every entity in
    the AOI unconditionally.
  - Failures now print the sample set: count, how many were before the restart, lost frames,
    discarded pairs, and the three largest steps with their tick and gap. The first
    occurrence after adding it identified the cause immediately, having previously been
    misattributed twice.

  **Rejected approach, recorded because it looked right.** Dividing each step by its tick gap
  removes the drop artefact — and also removes the defect: banked repayment puts a whole
  silent interval's travel into one tick and the previous mention is a whole interval
  earlier, so the quotient comes back at exactly one normal step. Both banking tests then
  measured the defect as *absent* while passing. Caught by running them; it would have
  shipped two permanently green, permanently blind tests.

### Added
- **`EcsWorld.UpdateComponentsParallel(workerCount, body)`** — runs a body on N threads
  inside one write scope. **Nothing in the tick loop calls it.** It exists so the two
  parallel-simulation preconditions ADR-12 records can be demonstrated rather than
  asserted; a fix to a concurrency hazard that is never run concurrently is a claim, not a
  result. It does not check that the bodies are safe to run together — that is
  `ComponentAccess.IsDisjointFrom`'s job and belongs to whoever builds the schedule.
- **`ParallelRegionDeterminismTests`** — the determinism harness. Asserts the world is
  byte-identical across 25 runs and across worker counts, that structural ops replay in
  slot order rather than in the order workers finished, that a spawn inside a region stays
  invisible until the region ends, and that a failing worker surfaces only after every
  worker has joined. Verified to fire by reintroducing the shared queue: exactly the two
  order-sensitive tests fail, the other eight still pass.

### Fixed
- **The deferred-structural queue was a single unsynchronised `List<StructuralOp>`**, safe
  only because exactly one thread mutated it under the write lock. It is now one list per
  worker slot, drained in slot order. Locking a shared list would have fixed the data race
  and left the hazard that actually matters: ops are replayed through `Arch.Create`, so
  queue order sets creation order, which sets chunk layout, which sets iteration order,
  which sets the order floats accumulate. Under a shared queue that becomes arrival order,
  so the golden vectors and the byte-identical snapshot digests would have broken
  *intermittently* — the failure mode that is hardest to attribute. Replay order is now a
  function of (slot index, position within slot) and of nothing else.
- **The immediate-versus-deferred decision was `[ThreadStatic]`**, so under workers it
  answered "is *this thread* iterating" when the question is "is anything iterating this
  world" — one worker could take the immediate path and mutate archetypes while another was
  mid-iteration over them. Deferral is now also driven by a world-level `_parallelRegion`
  flag covering the span of a parallel region. The thread-static depth is kept for the
  same-thread re-entrancy it always caught; it is no longer the whole rule.
- Both were fixed **ahead of any worker**, which is what ADR-12 asked for: *"Neither may be
  left to be discovered by the change that first spawns a worker."*

### Changed
- `EcsWorld` gained an optional `maxWorkerSlots` constructor parameter, defaulting to 1.
  The default world allocates exactly one queue, as before, and the serial path is
  unchanged — pinned by a test so a future widening of the deferral rule shows up as a
  failure rather than as a quiet behaviour change.
- **`SystemSchedule` still runs serially, but for a different reason**, and its doc comment
  now says which. It is no longer blocked on world safety; it is blocked on there being
  anything to overlap. Two of the three systems in the schedule declare `Structural` and
  are excluded from concurrency outright, and the third has nothing to pair with, so every
  pair conflicts. Revisit when two non-structural systems have disjoint component sets.
- **ADR-10's status was still `not yet implemented`** long after both halves of it
  shipped. The server's Arch migration completed in five stages under ADR-12, and the
  Unity client now consumes `Shared.GameLogic` as a UPM package pinned to `sgl-v0.1.9`
  — so the ADR that exists to govern the shared-simulation boundary read as pending
  work to anyone deciding whether that boundary applies to them yet. The `Context`
  section is left as written, since it records the state on the date the decision was
  taken; a dated note above it lists the two statements that the code has since
  overtaken.

## [v1.4.1] — 2026-08-15

### Fixed
- **A coalesced stop input failed to clear held movement in single-rate mode.** When the
  server fell behind and drained a batch containing both a stop (deadzone) and a later
  resume input, per-tick coalescing gave the resume `applyMovement = true` and the stop
  `applyMovement = false`. The stop's `MoveResult.None` branch — which clears
  `HeldFromTick` — lives inside the `applyMovement` guard, so it never ran. In multi-rate
  mode `ApplyHeldMovement` masked this by keeping `LastMoveTick` current between packets;
  in single-rate mode (`WorldEvery = 1`) that pass is a no-op, so `StepDeltaTime` saw the
  full pause as elapsed time and repaid it in one step — capped at `MaxBankedTicks` (4x at
  15 Hz). The fix moves the deadzone detection outside the `applyMovement` guard: a
  zero-vector input clears `HeldFromTick` and resets `LastMoveTick` regardless of whether
  it is the newest input in the batch.

### Added
- **`Shared.GameLogic` released as `sgl-v0.1.8`**, carrying `GameConstants.MaxBankedMovementTicks`
  — the cap on how much elapsed simulated time a step may bank, added by the elapsed-time
  movement fix (#100). It lives in the shared library rather than on the server because a
  client that banks unbounded time reconciles against a server that does not, on exactly the
  frames where the network was worst. `package.json` is bumped in the tagged commit itself,
  per `backend/TEAM.md`: a tag whose package reports an older version installs cleanly and
  UPM never warns.

### Fixed
- **A deliberate stop was being repaid as movement, and it lurched.** The elapsed-time step
  above restores the correct distance, but it said nothing about the *rate*: a pause was
  repaid in a single step, so a player who stopped and started got up to 250ms of travel in
  one frame. Measured against a live server that was a **1.36-unit jump where a normal step
  is 0.083** — 16x — and it was reported by a player as jerkiness rather than as sluggishness,
  which is the signature of a banked interval discharged at once.

  The cause was that the server could not tell "I stopped" from "my packets stopped".
  A deadzone input clears the hold, so an entity with no held direction is *stopped*, and
  time no longer accrues to it. Stopping and starting is the most common thing a player
  does, which is why this lurched constantly rather than occasionally.

  **The residual is deliberate and bounded**: a client that goes quiet *without* sending a
  deadzone is the genuine lost-input case and is still repaid in one step, capped at 250ms.
  Removing that too costs something a player would also feel — either a longer coast after
  release, or a repayment that alternates between full and quarter speed — so it is tracked
  as #104 rather than guessed at. `SlowClientMovementTests` pins both halves: no lurch after
  an explicit stop, and a cap-bounded one after silence.

- **Bursty input arrival lost most of a player's movement (#100).** Per-tick coalescing
  turns several inputs arriving in one tick into a single movement step — correctly, since
  that is what stops a client travelling further by spamming packets — but the simulated
  time the discarded inputs stood for went with them. A client whose packets clumped, which
  is what TCP batching, a client GC pause or a mobile radio waking up all produce, covered a
  fraction of the ground its send rate should have earned:

  | Configuration | Even 15 Hz | Bursts of 4, same average rate |
  |---|---|---|
  | `60/15/5` | 6.00 ✅ | **2.75 — 46% of intended** |
  | `15/15/5` (single-rate) | 6.00 ✅ | **1.67 — 28% of intended** |

  **This predated multi-rate scheduling and was worse without it** — the held-input model
  happened to cover part of the gap — so it was not a regression from the scheduler work; it
  had been live in every configuration for as long as coalescing had existed.

  A movement step now covers the time since that entity last moved,
  `dt = min(now − last_move_tick, cap) / tick_rate`, instead of a fixed single tick. This
  does not weaken what coalescing defends: a client sending every tick always has
  `last_move_tick == now − 1` and so earns exactly one tick per tick, and a client that was
  silent is bounded by the cap. It is the same rule expressed against time rather than
  against packet count.

  `GameConstants.MaxBankedMovementMs` is **250 ms**, and the number is load-bearing rather
  than round: it has to cover one send interval of the slowest client we support, or that
  client is never made whole. Measured — at 200 ms a bursting 15 Hz client against a 15 Hz
  server recovers to 72% rather than 100%. It sits just above the ~200 ms dead-reckoning
  limit in the netcode model because banking is the safer of the two operations: the client
  demonstrably *did* send input covering the period and coalescing discarded it, where dead
  reckoning extrapolates input that was never sent.

  **A predicting client must apply the same cap** — it is part of the movement model, not a
  server-side valve. `docs/API.md` now states all three movement rules together.

  Byte identity is preserved: a client that sends every tick sees `elapsed == 1` and
  therefore the same `dt` as before, so the snapshot digests and golden vectors are
  untouched and were not regenerated.

### Added
- **`SlowClientMovementTests` measures movement over a real socket.** Joins over TCP, sends
  input on a wall clock, and reads the position back **out of the snapshot stream** — the
  number a client actually sees. It covers a 15 Hz client against a 60 Hz server, the
  single-rate configuration, a 60 Hz client, both burst patterns, and the cap holding
  against a 1.5 s silence.

  It exists because the unit tests could not answer whether they exercised the live path:
  they build the world by hand and push inputs straight into the queue, skipping the join
  handshake, the network thread, the entity's real creation path, per-tick coalescing and
  the encoder. Two readings of `TickLoop` disagreed about whether the server holds a
  client's last input, and nothing in a green suite could settle it. `backend/TEAM.md` now
  requires a live-path test for movement-adjacent behaviour, with the reasoning.


### Documentation
- **`JoinTokenResponse.tick_rate` is now specified, not merely implemented.** The field
  shipped with #93 described by a code comment, and a client team building against it was
  left inferring a protocol contract from that comment — which is the same move that
  produced the defect the field exists to close. `docs/API.md` now states it normatively:

  - **What it means.** The rate at which the authoritative tick advances *and* at which
    player movement is integrated. A client MUST build its prediction timestep as
    `1 / tick_rate`, and MAY use it to convert `tick`/`ack_tick` into seconds. It is
    **not** the snapshot cadence — snapshots follow the world rate, and a client sizing an
    interpolation buffer from this field would be four times short at the default.
  - **Why it is not defined as "the critical group's rate".** It carries `CriticalHz`
    today because movement is critical-group work and the critical group is the base
    timeline, but the field is specified in terms of *movement*, not of the group. If
    movement were ever scheduled elsewhere, the server would owe the client the movement
    rate here — or a new field — rather than letting this value follow a group name while
    prediction followed something else.
  - **What to do when it is absent or `0`.** A client MUST NOT assume 15. It SHOULD
    measure instead: `(tick₂ − tick₁)` over the wall-clock gap between two snapshots *is*
    the rate, and that also cross-checks the advertised value. A fallback to a configured
    rate is permitted only if it is observable, because a silent fallback is behaviourally
    the pre-#93 code. Refusing to predict is the safest option for a player-facing build.

  The absent/zero rule deliberately differs from `speed` (#91), and the document says why:
  `speed` is per-entity and its error is bounded by that entity's real speed, whereas
  `tick_rate` scales *every* predicted displacement by a whole ratio — 4x at 15-against-60,
  which lands under a typical snap threshold and so is corrected by smoothing on every
  reconcile instead of announcing itself.

### Changed
- **`SimulationRates.MovementHz` gives the wire contract one definition in code.** The rate
  published as `tick_rate` and the rate handed to the movement integrator were two
  independent reads of `CriticalHz`; both now read `MovementHz`. Two reads are two things
  that can drift, and this drift is silent on both sides.

### Added
- **`SlowClientMovementTests` measures movement over a real socket.** A reading of
  `TickLoop` that stopped at the `applyMovement` line concluded the server integrates once
  per packet, and a measurement against a running server appeared to confirm it. The unit
  tests that assert otherwise build the world by hand and push inputs straight into the
  queue, so they could not answer whether they exercised the live path. These join over
  TCP, send input on a wall clock, and read the position back out of the snapshot stream —
  the same number a client sees. A 15Hz client against a 60Hz server travels its full
  speed; a 15Hz client against a 15Hz server is unchanged; a 60Hz client is unchanged.

- **`JoinTickRateContractTests` enforces the contract behaviourally.** It measures one
  tick of movement and asserts the displacement is `speed / advertised_rate` — the
  client's own arithmetic — across four rate configurations, plus that the advertised rate
  is the base tick rate, that it is not the snapshot cadence, and that a client predicting
  at the advertised rate agrees with the server over a full second including when it sends
  at a quarter of the server's rate. If the coupling breaks, this fails instead of a player
  feeling something soft.


### Added
- **The join response now tells the client which rate to predict at**
  (`join_token_resp.tick_rate`). Closes
  [#93](https://github.com/Cuvara/rpg-mmo-server/issues/93). This is the companion to
  the multi-rate change below and the reason it is safe to ship: making
  `SIM_CRITICAL_HZ` configurable armed a latent silent desync. The client's prediction
  rate was a hardcoded 15 in a different repository, matching the server only by
  coincidence, and an operator tuning the rate for performance would have gotten a
  server that starts cleanly, a client that logs nothing, and a player reporting
  rubber-banding — no error anywhere in the chain.

  The value sent is `SimulationRates.CriticalHz`, not the world rate: the critical
  group is input, movement integration and combat, which is precisely the work a
  predicting client replays. The world rate drives snapshot cadence, which the client
  can observe directly. When `ServerOptions.SimulationRates` is null the rate is the
  uniform configuration derived from `TickRate`, so a legacy single-rate server
  reports its own tick rate and not a constant.

  Sent on the **success path only**. A rejected join has no session to predict in and
  the caller has not proved it is entitled to anything, so answering an
  unauthenticated peer with the server's tuning would be giving that away for free.
  Absent decodes as `0`, which the schema defines as "refuse to predict" — the
  correct answer to a failed join.

  Both encodings carry it: protobuf via the regenerated bindings, and the legacy JSON
  codec (`GameServer/Net/WireJson.cs`) as `tick_rate`, omitted when zero so the two
  agree on "absent means not supplied". A field present in one encoding and missing
  from the other would leave clients on the legacy path silently back to guessing,
  which is why `JoinTickRateTests` drives every case through both.

- **Multi-rate simulation: three configurable ECS groups on one integer base-tick
  timeline** (ADR-13). The server ran one fixed 15Hz loop, so nothing could run more often
  than every 66ms and everything that would have been fine at 200ms paid 66ms anyway.
  Raising the global tick to 60Hz was rejected rather than tried: it quadruples the cost of
  every system whether or not it benefits, and quadruples snapshot bandwidth, which the
  measured 45.9 KB/s per client at 200 players cannot absorb inside ADR-7's 50 KB/s mobile
  budget.

  Systems now declare a group — `Critical`, `World`, `Background` — and nothing else about
  timing. The frequencies are configuration (`SIM_CRITICAL_HZ` / `SIM_WORLD_HZ` /
  `SIM_BACKGROUND_HZ`, defaults 60/15/5, also `--sim-critical-hz` etc), which is why the
  groups are named for responsibility: a group called `Hz60` would be a lie the first time
  an operator tuned it. `GAMESERVER_TICK_RATE` still works and still means "every group at
  that one rate".

  - **The base rate is derived, not configured**: it is the critical rate, and every other
    group must divide it exactly. `60/25/5` has no integer timeline at 60Hz — its true
    common base is 300Hz — so it is **rejected at startup** with an error naming the
    variable and listing the usable divisors, rather than silently running the server five
    times faster than anyone asked for.
  - **Each group integrates with its own dt.** A world system receives `1/15`, not `1/60`.
    Handing it the base timestep while running it every fourth tick is the defining bug of
    a multi-rate scheduler, and it is silent — every speed and duration in the group would
    be wrong by the rate ratio with nothing to observe but "the game feels off".
  - **Durations counted in ticks follow the rate that advances them.** The attack cooldown
    is derived from the critical rate because `CooldownUntilTick` is compared against the
    base tick, so 500ms stays 500ms at 15, 30 and 60Hz.
  - **Group order is fixed Critical -> World -> Background** and encodes write ownership:
    the faster group's writes land before the slower group reads them, so a slow group can
    never overwrite newer state with a value computed from an older read.
  - **Scheduling is centralised.** No gameplay system counts ticks, tests `tick % 4`, or
    reads a configured frequency; all of it lives in `SimulationRates` and
    `SimulationSchedule`.

- **Per-group telemetry**: `gameserver_sim_group_duration_seconds` and
  `gameserver_sim_group_runs_total` (both labelled by `group`),
  `gameserver_tick_overruns_total`, and `gameserver_tick_backlog_dropped_total`. The last
  two are the ones that answer "is the configured critical rate sustainable on this host",
  which was previously only visible as a log line at a 2x overrun.

### Changed
- **Replication is gated to the world rate, not the base rate.** Simulation rate and
  replication rate stay separate concepts: snapshots still ship ~15 times a second at the
  default. Sending every base tick would quadruple downstream bandwidth to deliver state the
  client interpolates across anyway, and would silently redefine the keyframe interval,
  which counts *snapshots* — 30 snapshots is 2 seconds at 15Hz and half a second at 60Hz.

- **Movement is continuous rather than packet-driven.** The server integrates the newest
  input once per critical tick and holds it for one world interval, instead of once per
  received packet. Without this a client sending at 15Hz against a 60Hz server would move at
  quarter speed — travel distance would become a function of the client's send rate, which
  `MovementSystem`'s own documentation forbids. The hold is bounded: a client that goes quiet
  coasts for at most one world interval (66ms at the default), and an explicit deadzone input
  clears the hold immediately rather than refreshing it, so releasing the stick still stops
  the player at once.

  **On a single-rate configuration this is a no-op.** The hold window collapses to one tick,
  so movement is exactly one step per packet as before. That is what let the snapshot
  byte-identity digests and the enemy characterization suite pass unchanged — no golden data
  was regenerated and no digest was rebaselined.

- **The tick loop schedules against a deadline instead of sleeping a rounded interval.**
  `1000 / 60` truncates to 16ms, a 4% fast clock — 2.4 extra ticks a second, and every
  duration expressed in ticks short by the same factor. The old integer arithmetic was exact
  at 15Hz and is not at 60.

- **Overload behaviour is bounded and observable.** Past 8 base ticks of lag the loop drops
  the backlog, resynchronises, logs it and counts the discarded ticks. It never runs catch-up
  ticks: each one costs more than the budget it reclaims, so a server that fell behind would
  fall further behind. Simulation time runs behind wall time under sustained overload, which
  is a bounded failure rather than a spiral.

### Notes
- **The background group ships with no systems, deliberately.** Nothing in the current
  simulation tolerates a 200ms scheduling delay without a visible behaviour change — enemy
  reaping reads like cleanup but is what stops a dead or centre-arrived enemy from being
  observable in the snapshot built later in the same tick. Inventing a tenant so the group
  looked used would be shipping a regression to satisfy a diagram. The infrastructure is
  built, tested, and documented with the rule for what may enter it.
- **No performance claim is made.** The point of multi-rate is high frequency where it is
  needed and low frequency where it is not, not throughput, and the per-server tick ceiling
  remains unmeasurable on the current hardware (ADR-7).


### Fixed
- **The server's tick-rate default was a hardcoded `15` instead of
  `GameConstants.DefaultTickRate`**, while its three immediate neighbours in
  `Program.cs` — keyframe interval, map width, map height — all fall back to the shared
  constant. That inconsistency made the obvious way to change the tick rate silently
  wrong in the *opposite* direction to the one anyone would guard against: bumping
  `GameConstants.DefaultTickRate` and tagging a new `sgl` moves the **client**, which
  derives its integration step from that constant, and leaves the **server** on the
  literal. The client then integrates at a different `dt` than the server, is corrected
  by every snapshot, and the player sees rubber-banding. Nothing logs an error on either
  side, because neither side is wrong about anything it can observe.

  This does not close the wider gap: `--tick-rate` and `GAMESERVER_TICK_RATE` can still
  move the server alone, because the tick rate is not on the wire and the client cannot
  observe it. That is #93. This makes the *default* path coherent, which is the path a
  tick-rate change would actually be attempted through.

### Added
- **`Shared.GameLogic` released as `sgl-v0.1.7`**, carrying the `Speed` field added to
  `SnapshotData` by the per-entity speed work. `package.json` is bumped in the tagged
  commit itself, per `backend/TEAM.md` — a tag whose package reports an older version
  installs cleanly and UPM never warns, so the two must move together. The change is
  additive: the previous constructor is kept and forwards with `speed: 0`, so a client
  still pinned to `sgl-v0.1.6` is unaffected until it moves its manifest.

### Added
- **The snapshot encoder now sends per-entity `speed`** (`wire.proto` field 9), read
  straight off `EntityState.Speed` — the value `MovementSystem.TryMove` is actually
  integrating with. Closes
  [#91](https://github.com/Cuvara/rpg-mmo-server/issues/91). No ECS plumbing was
  needed: `Compose`/`ComposeFromChunk` already populate `Speed` from `Locomotion`.

  Three coupled places, and getting any one wrong fails silently in a different way:

  | Place | Omitting it |
  |---|---|
  | `SnapshotDeltaState.ToMsg` | never reaches the wire at all |
  | `SnapshotDeltaState.SentView` | **a speed-only change is never resent** — see below |
  | `SnapshotDeltaState.Rent` | a pooled `EntitySnapshot` carries the previous entity's speed |

  `SentView` is the sole arbiter of whether a delta resends an entity and it compares
  the whole struct, so an entity buffed *while standing still* changes nothing else,
  compares equal, and gets skipped — the client keeps predicting at the old speed for
  up to a full keyframe interval. That failure is invisible to every keyframe test,
  because a keyframe resends everything unconditionally.
  `Delta_ResendsAnEntityWhoseOnlyChangeIsSpeed` fails if `Speed` is removed from
  `SentView.Equals`; that was checked by removing it, not assumed.

- **`EntitySnapshotData.Speed` in `Shared.GameLogic`, added via a new constructor
  overload.** The 6-argument constructor is kept and forwards with `speed: 0`. This
  library is compiled **as source** by the Unity client against a pinned tag (ADR-10),
  so changing the existing signature would break that build for every call site at
  once the moment the tag moved. Adding an overload costs nothing; changing a
  signature costs a coordinated release. `AoiLogic.EncodeSnapshot` passes the speed
  through.

- **Four snapshot tests**: speed-only delta resend, unchanged-speed still suppressed,
  speed present on handle-only mentions (interned path), and speed on keyframes.

### Changed
- **`SnapshotByteIdentityTests` digests rebaselined for both encodings.** These
  deliberately hard-to-change constants moved because the protocol gained a field, not
  because a walk was restructured. Both previous digests are recorded in the source
  beside the new ones so the change stays attributable, and the comment tells the next
  reader to establish whether *their* change was supposed to alter the wire before
  touching the constant.
- **`WireProtocolTests.SnapshotMessage_JsonMatchesGoFormat`** now pins a non-zero
  speed. A zero would have pinned only that the key exists.

### Documentation
- `docs/API.md` — the normative wire reference. `entities[]` field list, the JSON
  example, and the `speed <= 0` rule. The two Protobuf hexdumps are **left as
  captured**, with a note that they predate field 9 and what it adds: tag `0x4d`
  (field 9, wire type 5), 5 bytes per entity, and a freshly captured 25-byte delta
  showing the entity block header moving `22 0d` → `22 12`. Re-capturing would have
  changed the uuid and every offset in a pair of dumps that exist to illustrate
  interning.
- `docs/DESIGN.md` — the delta comparison list now reads `type/x/y/hp/max_hp/speed`,
  matching `SentView`.


### Notes
- **A uniform spatial index for AOI was built, proved correct, measured, and
  rejected. No production code changed.** It is 2.8x slower than the brute-force
  scan at realistic density. Full numbers and reasoning: `docs/BENCHMARK.md`
  Part V; the implementation and its differential test are on
  `feat/aoi-spatial-index` at `2e3e5db`, reverted by the commit after it.
  - **The premise was wrong in the same way as before.** The case for the index
    was "40 000 distance tests per tick at 200 players, O(n²)". The count is
    right; the cost is not. Those tests are sequential reads over contiguous
    chunk arrays and are worth microseconds. The scan's real cost is composing an
    `EntityState` per **match**, which is proportional to how many players are
    near you — a property of the game, not of the algorithm — and no index
    reduces it.
  - The index made composition worse: the scan composes from the chunk it is
    already iterating, while the index holds only an entity handle and composes
    through seven random-access lookups per match.
  - It *is* 1.4–2.9x faster when AOI sets are nearly empty (2.8 matches per
    query) — exactly where the absolute cost is negligible, 77 µs to 38 µs
    against a 66 ms budget. A density-switched hybrid was considered and
    rejected: two code paths and a heuristic to win 0.06% of a tick in the case
    that was never the problem.
  - **Preserving byte-identical wire output costs a per-query sort**, which the
    Big-O argument never accounted for. The delta encoder interns entity ids in
    AOI arrival order, so a grid's cell-major enumeration changes the bytes for
    an identical set. The first implementation got the set right and the order
    wrong; the differential test caught it on the first run. Disabling the sort
    as a diagnostic did not rescue the measurement.
  - Measurement method, since a timing claim on this host needs one: paired
    in-process A/B running both implementations back to back in one process, five
    runs, comparing the ratio *within* each run. Absolute timings swing ±50%
    here; the realistic-density ratio came out 0.32–0.45 across all five, far
    tighter than the noise.
  - `docs/BENCHMARK.md` §9 item 6 is struck through, and the extension-seams
    table in the repo-root `CLAUDE.md` no longer promises a spatial grid as the
    production answer — it records that one was measured and lost, with the
    conditions that would make it worth revisiting.

### Changed
- **The snapshot path stopped throwing away its objects: entities are pooled and the
  serialization buffers are reused.** These were the two allocation sources stage 4's
  breakdown left standing — `Encode` building a fresh `EntitySnapshot` per entity per
  viewer (134 699 B/tick at 200 players, the largest remaining term by an order of
  magnitude) and `ToByteArray` allocating a new array per snapshot (44 280 B/tick).
  Neither was algorithmic and neither touches the wire.
  - **`SnapshotDeltaState` owns one `SnapshotMessage` and a pool of `EntitySnapshot`
    objects.** Rented objects are returned by resetting a high-water mark at the top of
    each encode, never by an explicit release — so there is no path that returns one
    twice, and none where a snapshot staged but never claimed leaks one. An encode that
    does not happen rents nothing, which matters because encoding has been lazy since
    stage 4. `Rent()` clears *every* field rather than the ones about to be written: a
    stale `Id` or `Handle` surviving a tick would be wrong state on the wire, the exact
    failure this subsystem exists to prevent, and clearing to the proto3 defaults is
    also what keeps the bytes identical.
  - **The ownership contract is now explicit**: the message and its entities belong to
    the state object and are valid only until the next `Encode` on that instance. The
    write task's claim → encode → serialize → write loop already satisfies it.
  - **New `SnapshotFrameWriter` serializes into buffers it keeps**, replacing four
    allocations per snapshot (payload array, `ByteString` copy, envelope body array,
    framed array) with two grown-once buffers and an `UnsafeByteOperations.UnsafeWrap`
    view over the payload. Both messages are still written by the **generated**
    protobuf writers — nothing here hand-rolls a tag or a varint, which is the version
    of this change that would have put the wire at risk.
  - **Per-connection, not shared.** Encoding moved off the tick thread onto one write
    task per connection in stage 4, so a shared pool would be touched by many threads
    and need a lock on the hottest path in the server. Both the pool and the buffers sit
    beside `SnapshotDeltaState`, which is already per-connection and single-threaded by
    design; no synchronisation is added anywhere.
  - **JSON keeps the allocating path.** It is not the production encoding and
    `JsonWriter` would need its own reuse story; the branch is one `if` in the write
    loop and is commented as such.

  **Measured — paired A/B in one process, both arms in the same binary over identical
  inputs, 60 ticks after warm-up, `GC.GetAllocatedBytesForCurrentThread`:**

  | viewers × 40 visible | legacy shape | pooled entities only | + reused buffers |
  |--:|--:|--:|--:|
  | 50 | 372 933 B/tick | 181 733 B/tick | **1 600 B/tick** |
  | 200 | 1 491 733 B/tick | 726 933 B/tick | **6 400 B/tick** |

  Identical to the byte across three repeat runs. The residual is exactly **32 bytes per
  viewer per tick** — one `ByteString` wrapper object per snapshot, the one allocation
  `UnsafeWrap` still makes. Pooling and buffer reuse are worth roughly half each; either
  alone would have left the other half in place, which is why both are here.

  **What this is not.** It is not the live server at 200 players: the harness holds AOI
  at a fixed 40 visible entities per viewer and every viewer sends every tick, where the
  real server's AOI varies and coalescing engages under load. The transferable result is
  the ratio and the per-viewer residual, not the absolute B/tick — quoting 1.49 MB/tick
  as a production figure would be wrong. **No wall-clock claim is made**: this host's
  spread on an unchanged binary is wide enough to swallow the effect, and the claim here
  is about garbage, not latency.

  **Guards.** `SnapshotByteIdentityTests`' pre-change digests pass unchanged (they are
  literals; regenerating them would have destroyed their value). A new
  `WriteFrame_IsByteIdenticalToTheAllocatingPath` compares the reused-buffer frame with
  the allocating one byte-for-byte over 40 ticks, because the digest test frames through
  `WireProtocol.Encode` itself and never reaches the new writer.
  `PooledEntities_CarryNoStaleFieldsBetweenTicks` asserts the failure a pool introduces
  and a fresh object cannot. 589 passed, 0 failed, 12 skipped (docker-gated).
- **The simulation is query-driven, its ordering is declared, and its state lives in
  the world (ECS migration, stage 5).** Commissioned as architecture, not
  performance — see *Measured*, which is a table of zeroes and says so.
  - **The core stops naming the gameplay.** `EcsWorld.EnemyCount`,
    `QueryEnemiesLocked` and `WorldWriter.QueryEnemies` are now `CountWith<TTag>()`
    and `QueryWith<TTag>(Span<EntityHandle>)`. The tag comes from whoever owns the
    content. Query descriptions are memoised per closed generic in a static generic
    field — allocation-free and AOT-safe, since every instantiation is reached from
    concrete code rather than constructed at runtime.
  - **`EnemyMoveSystem` iterates chunks.** It walks `Span<Position>` and
    `Span<Health>` through a new `SimChunk` view instead of resolving each entity
    through a handle. The per-chunk body is a `struct` visitor passed by `ref`, so
    the call devirtualises and nothing is allocated per chunk or per tick.
  - **Spawn and reap deliberately keep random access, and say why.** Spawn reads one
    piece of state and creates entities — there is no array to walk. Reap decides per
    entity and then performs a structural change, which needs an entity identity that
    a component span does not carry; exposing handles through the chunk view purely to
    satisfy a shape rule would leak the one Arch type the view exists not to leak.
  - **`SystemSchedule`**: an ordered set of systems, each declaring `Order` and a
    `ComponentAccess` of reads/writes. Ordering is declared, not implied by call
    order — pass the three enemy systems in any order and they still run
    spawn → move → reap — and a duplicate `Order` is rejected at construction, because
    an ambiguous pair would silently run in array order, which is the implicit
    ordering the type exists to remove.
  - **`ISimulationPhase.TrackedEntityCount` is gone.** The core defined a
    content-agnostic contract whose single consumer immediately renamed the property
    after the content, and it forced every future phase to summarise itself as one
    unlabelled int, which stops composing the moment there are two. The status number
    now comes from `ServerOptions.StatusEntityCount`, supplied by `Program.cs` — the
    composition root is the one place allowed to know what the game is. **The status
    JSON field name is unchanged**: the Unity DOTS sample polls `/status` and reads
    `EnemiesAlive`.

### Fixed
- **The spawner's simulation state was living in class fields, behind the seam that
  was built to stop exactly that.** `_nextEnemyNumber` and `_spawnAccumulator` were
  private instance fields on `EnemySpawnSystem` from the day the seam shipped. They
  are now an `EnemySpawnState` component on a singleton entity. The consequences were
  not stylistic: state in a field is invisible to the world, so it could never be
  snapshotted, persisted, or reset with everything else, and two instances of the
  system would each have kept their own idea of when the next wave was due.
  - The singleton carries **only** that component, so it matches none of the queries
    that require the seven standard ones and can never appear in an AOI scan, a
    snapshot, the player sweep or the entity count. Pinned by
    `SpawnStateEntity_IsInvisibleToEveryGameplayQuery`, and confirmed in the published
    NativeAOT binary, which reports `gameserver_entities{} 6` with the singleton
    present.

### Added
- **`SimulationStateArchitectureTests` — the rule becomes a constraint.** It reflects
  over every `ISimulationPhase` and `IEcsSystem` implementation, and their nested
  types, and fails on any mutable instance field or settable property. **Verified to
  fire**: reintroducing `private float _spawnAccumulator;` on the real
  `EnemySpawnSystem` builds clean and fails the test naming
  `EnemySpawnSystem._spawnAccumulator`. That is the third guard in this module
  demonstrated rather than assumed, after the AOT hints and the golden vectors.
  - The one sanctioned exception is `[SimulationScratch]`, for reusable buffers, with
    a strict criterion: a field qualifies only if resetting it at any tick boundary
    would change nothing but allocation. `EnemyReapSystem`'s handle buffer carries it.
  - Nested types are included because moving state into a private nested helper is the
    obvious way around the rule.
- **`SystemScheduleTests`** covering declared-vs-argument ordering, duplicate-order
  rejection, and the disjointness predicate in both directions. Also asserts that
  **no pair in the real enemy schedule is concurrently runnable** — spawn and reap are
  structural, and move writes the positions reap reads — so the serial order is what
  the declarations say rather than a temporary convenience.

### Measured
- Enemy AI phase, paired in-process A/B against `develop`, Release: **108 B/tick on
  both sides, identical.** Timing differences at these magnitudes (2.5 vs 3.8 µs at 0
  players) are noise.
- **Stage 5 measures nothing, which is what was expected and what was asked for.**
  Steady-state population is 4–6 enemies, so a chunk loop over five entities cannot
  show anything, and this stage was commissioned as an architectural requirement after
  its performance premise had already been disproved in stage 4. The case is that the
  shape is right for gameplay that does not exist yet — worth taking before writing
  gameplay against the seam rather than after.

### Notes
- **What a parallel step still needs, written down before anything is parallel.**
  `ComponentAccess.IsDisjointFrom` answers the component half of "can these two run
  together" and is tested. Two things it deliberately does not answer, both verified in
  the current code and both blocking:
  1. `EcsWorld._structural` is a plain `List<StructuralOp>` with no lock of its own,
     safe today only because exactly one thread mutates it under the write lock. Two
     systems doing structural work concurrently would race on the queue itself rather
     than on any component — which is why `ComponentAccess.Structural` excludes a
     system from concurrency outright instead of reasoning about its components.
  2. `EcsWorld`'s iteration-depth guard is `[ThreadStatic]`, so "is anything iterating"
     would become a per-worker fact rather than a property of the world — and that flag
     is what decides whether a spawn or despawn applies immediately or is deferred.
  Neither is fixed here, because nothing runs on another thread here.
- **The cost of the `Arch.System` generator ban, stated concretely.** A general
  N-component chunk query needs either a source generator to emit an overload per
  arity — banned, because the AOT hint guard cannot enumerate generated query shapes —
  or a hand-written combinatorial API nobody keeps complete. `SimChunk` therefore
  exposes the one component set the simulation walks linearly, and adding a system with
  a different set means adding an explicit shape or justifying handle access.
- **Content-owned components do not have to live in the core.** `EnemySpawnState` is
  declared in `Scaffolding` and is still covered by the hint guard, which discovers
  component types by namespace **or** by `[EcsComponent]` anywhere in the assembly.
  `EnemyAi` stays in `World/Components.cs` only because moving it is not this change's
  job.

### Changed
- **The server core no longer names any gameplay: what to simulate arrives through
  `ISimulationPhase`, and the content that implements it moved to `GameServer/Scaffolding`.**
  The enemy AI in this module exists to give the core something to simulate and the tests
  something to assert — it is not the game. Nothing said so, so it read as production
  gameplay wired into the host: `GameServerHost` constructed `EnemySpawner` directly behind
  an `EnableEnemySpawner` flag, and `TickLoop` held a field of that concrete type.
  - `GameServer/AI/` → `GameServer/Scaffolding/`, `GameServer.Tests/AI/` →
    `GameServer.Tests/Scaffolding/`, namespaces with them. Moves and namespace lines only,
    except `EnemySpawner` which also gained `: ISimulationPhase` and an explicit
    `TrackedEntityCount`. No logic changed in any of them.
  - New `ISimulationPhase` (`Tick(ulong)`, `TrackedEntityCount`) in `GameServer/Server/`.
    `TickLoop` holds one of those instead of an `EnemySpawner`, and calls it in the same
    place in the same write scope, so anything it changes still lands in the same tick's
    snapshot rather than the next one.
  - `GameServerOptions.EnableEnemySpawner` became
    `SimulationPhaseFactory(EcsWorld, ILoggerFactory)`. A factory because the phase needs
    the world, which the host creates; a factory rather than a flag because a flag makes
    the core name the gameplay it is supposed to know nothing about. `Program.cs` — the
    composition root, which is allowed to know what the game is — supplies it, still gated
    on `GAMESERVER_ENEMIES`.
  - The test of the seam is deletability, and the accurate statement of it is: **the core**
    does not name `Scaffolding`. Deleting the directory needs the composition root edited
    with it — `Program.cs` both `using`s the namespace and constructs the phase, by design,
    because deciding what the game is what a composition root is for. Verified: deleting
    the directory fails with `CS0234` at `Program.cs:7`, and after removing those two
    references the core builds clean with no other change. An earlier wording of this entry
    claimed the server builds with the directory simply removed, which is false as written.
  - **`Health` and `Combat` deliberately stayed in `World/Components.cs`.** They read like
    gameplay, but `hp` and `max_hp` are first-class fields in `wire.proto` and in the
    `EntityState` the Unity client compiles as source at `sgl-v0.1.6`. They are protocol.
    Moving them would change what the client compiles against — disqualifying under ADR-10.
    The comment there now says so, because the next reader will try to tidy them away.
  - Directories, not assemblies: `ArchAotHintTests` reflects over the assembly to prove
    every component type has a `T[]` hint, and splitting the scaffolding out would put
    components beyond that guard's reach — the same guard that caught a missing `EnemyAi`
    hint in stage 2. The seam is worth having; it is not worth blinding the AOT check for.
  - Scope check: the scaffolding is ~200 of ~13 000 lines in `GameServer/`, and only three
    files referenced it. The boundary already existed in practice; this names it and stops
    the core reaching across it.
  - **Gameplay written against this seam must be ECS** — systems and queries over
    components, per ADR-12. `ISimulationPhase` is the host's call into that work, not a
    licence to put simulation state in a class.
  - No behaviour change, and the evidence for each part of that separately, because the
    digests do not cover as much as they sound like they do: `SnapshotByteIdentityTests`
    builds its loop with `simulationPhase: null`, so its unchanged pre-refactor digests
    prove the **phase-less** path is byte-identical and say nothing about snapshots
    containing enemies. Enemy behaviour is covered instead by the stage-2 characterization
    tests, which were written against the pre-split shape and are unmodified here. That the
    phase call site kept its position relative to input application and snapshot building
    is established by reading the diff, not by any test. Golden vectors untouched;
    575 passed / 0 failed / 1 skipped.
  - **Known leak, not fixed here.** `ISimulationPhase.TrackedEntityCount` exists only to
    feed `GameServerHost.EnemiesAlive` on the status endpoint, which renames it straight
    back to a content word — so the core carries a gameplay-shaped concept end to end while
    claiming to attach no meaning to it. It is one int and the status JSON is unchanged, but
    it will not compose: a second phase means one number for two owners. The shape that
    would compose is a per-phase diagnostics contribution (name → count).
  - **The ECS rule behind this seam is honour-system, and should not stay that way.**
    `Tick(ulong)` passes neither world nor writer, so an implementer must capture `EcsWorld`
    itself — which is exactly the shape that invites private simulation state beside it.
    `EnemySpawner` behaves, but nothing in the signature requires it. Handing the phase a
    writer would make drift hard rather than merely discouraged; that conflicts with the
    phase opening its own scope so its structural drain lands once, before snapshots, and
    the tension is unresolved on purpose rather than papered over.

- **Snapshot encoding and serialization moved off the tick thread (ECS migration,
  stage 4).** The tick used to build every viewer's `SnapshotMessage` and
  protobuf-serialize it before handing the envelope to the connection's write
  task. Now the tick only *gathers* — it stages each viewer's AOI view on its own
  connection and signals — and the connection's existing write task encodes and
  serializes immediately before the write.
  - **Tick-thread allocation at 200 players: 192 935 → 32 B/tick.** Paired
    in-process A/B against `develop`, three runs each side, deterministic to a
    couple of bytes.
  - Ordering is **structural, not disciplinary**: each connection has one write
    task reading one channel, so tick N+1's frame cannot overtake tick N's. The
    send queue carries a `SendItem` that is either a built envelope or a "snapshot
    staged" marker, so both kinds share that one ordered path.
  - The AOI buffer is **double buffered**. Two is provably enough: a buffer is only
    handed to the encoder when a job is claimed, and an unclaimed job is overwritten
    in place, so at most one buffer is being encoded and one being filled.
  - **Ticks and snapshots are no longer 1:1 when the writer lags — a real, intended
    behaviour change.** Previously the tick encoded every snapshot and queued the
    finished envelope, so a lagging client eventually received *all* of them: a
    backlog of stale positions, late. Now it receives fewer, fresher ones. For a
    realtime game that is the better trade, but it is a change in observable
    behaviour and not merely an internal one.
    Two tests asserted the 1:1 ratio and now assert what actually holds.
    `ClientApplyingDeltas_ReconstructsServerStateExactly` asserts that the client's
    reconstructed state equals the server's exactly — the stronger statement, and
    the one the delta protocol exists to guarantee.
    `DeltaEncoding_UsesLessBandwidthThanFullSnapshots` compared raw byte totals
    across two runs of assumed-equal length; it now compares **bytes per
    snapshot**, because with coalescing the two runs can deliver different counts
    and a total-versus-total comparison would measure the coalescing rather than
    the encoding. That one only failed in CI, where the runner is slower than this
    machine and the writer lagged once in a hundred ticks.
  - **Back-pressure: coalesce to newest, and it loses nothing.** If the writer has
    not claimed the staged snapshot, the next gather overwrites it. Nothing is lost
    because encoding is lazy — a snapshot that was never encoded never advanced the
    delta encoder's `_lastSent`, so the next one encoded carries every change since
    the last snapshot *actually sent*.

### Fixed
- **Snapshots dropped under load no longer lose state until the next keyframe.**
  This is a pre-existing bug the restructuring removes rather than a new feature.
  The old order was: encode on the tick (advancing `_lastSent`), then hand the
  envelope to a bounded channel that drops the oldest when full. A dropped frame's
  updates were therefore recorded as sent and never retransmitted — the affected
  entities stayed stale on that client for up to a full keyframe interval. With
  encoding moved to the moment of writing, a frame that is never sent is also never
  encoded, so its changes roll into the next one.
  `SnapshotPipelineTests.StalledClient_CoalescesToNewest_AndLosesNoState` stalls a
  client for 80 ticks, releases it, and reconstructs the client's merged view to
  assert it matches the world exactly.

### Added
- **`SnapshotPipelineTests` — end-to-end guards on the threaded path.** Unlike
  `SnapshotByteIdentityTests`, which reproduces bytes from public inputs, these
  capture what the write task *actually wrote to the stream*, through a recording
  transport that can also be stalled on demand. They cover the four things that
  are not provable by inspection once encoding is concurrent: bytes identical to
  the reference encoder (Protobuf and JSON), strictly increasing tick order per
  connection, lossless coalescing under a stalled client, and a closed or disposed
  connection mid-broadcast neither throwing into the tick nor stalling it.

### Measured
- Paired in-process A/B against `develop`, Release, three runs per side. The probe
  runs the connections' write tasks, so the encoding really happens somewhere —
  without that the work would be *skipped* rather than moved and the number would
  be a fiction. It reports bytes reaching the transport as proof.

  | | `develop` | this branch |
  |---|---|---|
  | tick-thread alloc, 200 players | 192 935 B/tick | **32 B/tick** |
  | tick-thread alloc, 50 players | 21 628 B/tick | **160 B/tick** |

- **Wall-clock is not claimed.** Tick time was lower in all three paired runs
  (~1.9–3.1 ms → ~1.2–1.8 ms at 200 players) but this host's spread on an unchanged
  binary is ±50%, so the honest statement is: the work demonstrably left the tick
  thread, and how much that is worth in wall time is not measurable here.
- **Total CPU is unchanged.** This moves work, it does not remove it. It is a win
  where there are spare cores and roughly a wash on a single-vCPU pod. Nothing here
  makes encoding cheaper — that would be a different change.

### Known issues (observed, not fixed here)
- **Two bugs were introduced during this stage and caught before merge**, both worth
  recording because neither would have failed loudly. The first: gating the "snapshot
  staged" marker on *no job already pending* looks like an obvious optimisation and is
  a **permanent starvation bug** — the send queue is bounded and drops the oldest item
  when full, so a dropped marker would have left the job pending forever and that
  connection would have stopped sending snapshots for the rest of its life, silently.
  Markers are now unconditional and surplus ones are free. The second: the gather read
  its buffer index outside the lock while the write task flipped it, so a slow gather
  could write into the buffer being encoded. Buffer selection now belongs to the tick
  thread alone and only advances when the previous job was claimed.
- **The premise the stage was commissioned on does not reproduce.** The analysis
  cited a ~5:1 serialization:AOI ratio and called serialization "the real 80%".
  Measured at 200 players, splitting the old phase B by hand: AOI gather ~874–1177
  µs/tick, `SnapshotDeltaState.Encode` ~998–1272 µs/tick, and protobuf
  `ToByteArray` **~79–144 µs/tick**. Serialization proper is **4–6% of the tick**,
  not 80%. The two dominant terms are the brute-force AOI scan (O(viewers ×
  entities); a spatial index is the standing "production" item) and the delta/message
  building inside `Encode` — which allocates 134 699 B/tick at 200 players, almost
  all of it `EntitySnapshot` objects, and is a **pooling** problem rather than a
  threading one. Stage 4 still pays for itself because it moves *both* Encode and
  serialize off the tick, but the next real win is one of those two terms, not more
  threading.
- At 200 players in the probe the write tasks could not keep up with 15 Hz and
  coalescing engaged (wire bytes 35 030 → 30 638 B/tick). That is the designed
  policy working, and it is lossless, but it does mean 200 players on this host is
  already past the encoder's throughput.

### Changed
- **The snapshot broadcast is two phases: read the world for every viewer under one
  lock, then encode and send under none (ECS migration, stage 3 of 3).** Each
  viewer used to take the world read lock twice — once for its AOI anchor, once
  for its AOI scan — so a 200-player tick acquired it 400 times, and serialization
  ran interleaved with world reads. `TickLoop.TickOnce` now calls
  `EcsWorld.ReadAll` once, gathers every connection's anchor and AOI into buffers
  the connection owns, leaves the scope, and only then encodes.
  - New `WorldReader`, the read-side counterpart of `WorldWriter`: a scope object
    with the lock already held, so `Connection.GatherSnapshotView` can read without
    re-acquiring per call.
  - `ConnectionManager.CopyTo(Span<Connection>)` gives the broadcast a stable list
    it can walk twice without holding an enumerator or a delegate across the two
    phases. Same count-don't-saturate contract as everything else here.
  - The per-tick `ForEach(conn => ...)` delegate allocation is gone; the gather
    callback is built once.
  - The viewer scratch array is cleared after each broadcast, so a dropped
    connection is not kept alive by a stale slot until some later tick overwrites
    it.
  - **Trade, stated rather than buried:** a join or leave arriving mid-broadcast
    now waits for the whole gather instead of slipping between two viewers. The
    gather is position tests over chunk spans with no serialization in it, which is
    exactly why serialization was moved out of the locked phase rather than left
    inside it.

### Added
- **A wire byte-identity test, generated before the change and unchanged by it.**
  `SnapshotByteIdentityTests` drives a fully deterministic scenario — enemy spawner
  disabled, since it draws from `Random.Shared` — through the real tick loop for
  120 ticks and SHA-256s the exact bytes of every snapshot envelope, for Protobuf
  and for legacy JSON separately. The expected digests are literals in the test,
  not a file, because the one thing that would destroy this test's value is
  regenerating it to make it pass. It covers what a spot check cannot: an ordering
  change, a keyframe landing a tick early, a despawn arriving late. Protobuf is
  pinned separately because entity-id interning allocates handles in AOI arrival
  order, which is the most order-sensitive thing downstream of this stage.

### Measured
- Paired in-process A/B against `develop`, Release, whole `TickLoop.TickOnce`:
  **21 692 → 21 628 B/tick at 50 players (−0.3%)**, and **192 956 → 192 949 B/tick
  at 200 players** — the latter is noise. Byte-identical across paired runs.
- **This stage buys no measurable throughput, and that was the expectation going
  in.** The AOI inner loop was already chunk-iterating and compose-free, and its
  per-client allocation was removed in stage 1; there was nothing left there to
  win. The −64 B/tick is the one delegate. What did change is not measurable in
  bytes: read-lock acquisitions per tick went from **2 per viewer to 1 in total**
  (400 → 1 at 200 players), and the broadcast now has a boundary it did not have.
- ADR-12 decision 7 makes that a recorded result rather than a failure. Whether the
  extra type is worth the boundary is a judgement call, and it is recorded as one.

### Notes
- **This makes moving serialization off the tick easier, not harder** — the
  question that decides whether a stage 4 is worth having. Serialization still runs
  inside the tick (`WireProtocol.NewEnvelope` in `TickOnce`; `conn.Send` only
  enqueues), and `BENCHMARK.md` section 9 still lists moving it off as outstanding.
  It could not be lifted out before, because encoding was interleaved with locked
  world reads per viewer — there was no point in the tick where a viewer's snapshot
  input existed independently of the world. After phase A there is: every
  connection holds a self-contained view with no world reference and no lock
  dependency, so phase B can be handed to another thread without touching
  `EcsWorld` at all. That is the whole reason to keep this stage.

### Changed
- **The enemy AI is three systems over an archetype query, not one method over a
  list of ids (ECS migration, stage 2 of 3).** `EnemySpawner.Tick(get, set, tick)`
  walked a `List<string>` of enemy ids, resolved each through the world's string
  index, composed a whole `EntityState`, mutated the copy and wrote all seven
  components back — every enemy, every tick. The id list was a second source of
  truth for "which entities are enemies", kept in step with the world by hand.
  - Split into `EnemySpawnSystem`, `EnemyMoveSystem` and `EnemyReapSystem`, run in
    `EnemyAiPhase` order inside one world write scope. **Order is load-bearing**:
    spawn first so a new enemy takes its first step on the tick it appears (the
    original got that by spawning into the list it was about to walk, and it is
    visible in the snapshot); reap last, because "arrived at the centre" is a fact
    the move system produces earlier in the same tick.
  - **`[UpdateInGroup]` was not used, because there is no server-side group tree.**
    The one in the codebase belongs to the Unity *client* package and is DOTS'
    scheduler. The attribute-driven option server-side would be `Arch.System`'s
    source generator, which ADR-12 decision 4 bans: `ArchAotHintTests` reflects over
    component structs and cannot enumerate generated query shapes, so adopting it
    would create AOT surface no test can see. Ordering is therefore explicit and
    total, and `EnemyAiPhase` documents why each position is the only correct one.
  - New `EnemyAi` archetype tag, queried instead of scanning for
    `EntityKind.Value == "mob"`. **Enemy-ness is ownership, not type**: the suite
    creates static mobs constantly and one placed by anything other than the spawner
    must stay where it was put, so the tag is applied only at spawn and is
    *preserved, never re-derived*, when an existing entity is written back. Deriving
    it from the type string would have put every test mob on a march to the origin,
    and re-deriving it on update would have stripped it from any enemy written back
    through `AddEntity` — which the combat path does on every hit.
  - `AliveCount` is now a count over that archetype rather than `_enemyIds.Count`,
    so it is answered by the world and cannot disagree with it.
  - **Structural operation kinds are still exactly *add* and *remove*.** Spawning
    and reaping are what ADR-12 predicted would wake this, and neither needed a
    third kind: `EnemyAi` is applied at creation, so it rides on the add as a tag
    payload rather than as an add-component op. Arch's `CommandBuffer` remains
    unused and unusable (ADR-11).
  - Despawns now go through the deferred structural phase inside the write scope.
    The old shape could not: it collected ids into `PendingRemovals` which the tick
    loop drained *after* releasing the lock, because `RemoveEntity` inside the lock
    would have deadlocked on it. Both orderings apply removals before the snapshot
    broadcast, which is what stops a client from ever seeing an enemy inside the
    despawn radius — now checked on every tick of a 400-tick run rather than
    assumed.
  - `ArchAotHints.cs` gained its `new EnemyAi[1],` line in the same commit. The
    guard was verified to fire: deleting that one line builds clean, and
    `ArchAotHintTests` fails naming `EnemyAi`.

### Added
- **Characterization tests for the enemy AI, which had none.** Written against the
  original `Tick(get, set, tick)` and left **unmodified** across the system split —
  the fact that all 14 pass on both shapes is the parity evidence, and editing them
  during the refactor would have destroyed it. They pin the constants and the
  arithmetic as they are, not as they ought to be, including the deliberate
  non-use of `MovementSystem`.

### Measured
- Enemy AI phase, paired in-process A/B against `develop`, Release, 600 ticks after
  a 400-tick warm-up: **367 B/tick → 172 B/tick (−53%)**, identical to the byte
  across three paired runs on each side.
- **In context this is small, and that is the honest result.** At 50 connected
  players the same probe moves the whole tick from 49 949 to 49 767 B/tick — a
  **0.36%** cut, because snapshot encoding dominates by two orders of magnitude and
  stage 2 does not touch it. ADR-12 makes "measures little at its own level" a
  stop-and-keep-what-landed rather than a failure; the structural result (one source
  of truth for enemy population, real deferred structural ops, no `PendingRemovals`
  dance) is the part worth keeping.
- Wall-clock is not claimed, for the reason given in stage 1: this host's spread on
  an unchanged binary is ±50%.
- The enemy population never approaches its cap of 30. Steady state is **4–6**:
  waves of 2 arrive every 22.5 ticks and take ~63 ticks to walk in, so the cap has
  never been the binding constraint at the shipped tuning.

### Known issues (observed, not fixed here)
- **There is no "center-zone damage".** The old `EnemySpawner` class comment and the
  tick loop's `// Enemy AI: spawn, move, center-zone damage, remove dead` both
  described a phase that no code has ever implemented — enemies reaching the centre
  are despawned and nothing is damaged. Nothing was removed in this change; the
  comments were wrong, and the split is spawn/move/reap because that is what exists.
  Whether enemies reaching the centre *should* cost the players something is a
  gameplay decision, not a refactor.
- **Enemies do not use `MovementSystem`.** The AI carries its own step: unclamped by
  map bounds, normalised with a reciprocal square root rather than through
  `ResolveDirection`. Unifying the two would move every enemy onto different floats,
  so the expression was preserved character-for-character and pinned bit-exactly by
  `OneTickOfMovement_IsBitExactAgainstTheAisOwnArithmetic`. Unification is a real
  question with a wire consequence, and it is a decision for the user rather than
  something to fold into a restructuring.
- `TickLoop.TickOnce` still allocates a delegate per tick for its
  `_connections.ForEach(conn => ...)` broadcast, which is most of the 172 B/tick the
  AI phase now measures. That is the snapshot path — stage 3, not this one.

### Changed
- **The AOI walk fills a caller-owned buffer instead of allocating a list per
  client per tick.** `EcsWorld.GetEntitiesInRange` opened with
  `new List<EntityState>()`, and `TickLoop` called it once per connected client
  every tick via `SnapshotEncoder.GetNearbyEntities` — at 15 Hz that is one
  throwaway list per player every 67 ms, plus its growth reallocations, for no
  reason other than that the caller had nowhere to put the results.
  - New `GetEntitiesInRange(Vec2, float, Span<EntityState>)` returning the match
    count. Its overflow contract is **deliberately identical** to the one
    `Shared.GameLogic/Systems/AoiLogic.cs` already publishes — *count, do not
    saturate*: on a short buffer the first `destination.Length` matches are
    written and the scan continues, so the return value is the size the buffer
    needed to be. A saturating variant would make "full" indistinguishable from
    "exactly full", which is silent AOI truncation — entities missing from a
    keyframe with no error anywhere. Two AOI functions in one server with two
    different overflow contracts would be worse than either contract alone, so
    `AoiSpanAndInputBindingTests.SpanScan_OverflowContract_MatchesAoiLogic`
    cross-checks the two directly rather than restating the rule.
  - Each `Connection` owns the buffer, because its right size is a property of
    that client's neighbourhood and it has to survive between ticks to be worth
    anything. `Connection.ScanAoi` implements the retry half of the contract:
    grow to exactly the needed count and rescan once. A spawn landing between the
    two scans falls back to the list path for that one tick rather than
    truncating.
  - Both the span and list forms now run one scan implementation, so the AOI
    predicate and iteration order cannot diverge between them — order matters,
    because the delta encoder's bookkeeping is order-sensitive and a reordering
    would be a wire change.
  - `SnapshotDeltaState.Encode` gained a `ReadOnlySpan<EntityState>` overload; the
    list overload forwards to it via `CollectionsMarshal.AsSpan`, so there is one
    implementation and existing callers are untouched.
- **Input is bound to its entity at ingest, so the tick loop no longer touches the
  world's string index.** `EcsWorld.PushInput` resolves the user id to an
  `EntityHandle` on the **network** thread, under a read lock that contends with
  nothing. The simulation thread then never hashes a user id: movement coalescing
  is keyed by handle (an integer hash) rather than by a `Dictionary<string, int>`,
  and the handler addresses the entity directly.
  - `_index` remains, and is still the authority for join, reconnect and
    persistence. It is simply no longer on the per-input path.
  - A handle can go stale between ingest and drain — a disconnect inside the hold
    window destroys the entity and a reconnect creates a different one.
    `EcsWorld.RebindStale` re-resolves exactly those entries at the top of the
    input phase, costing a lookup only for entries that are actually stale
    (normally none). This preserves the old behaviour, which resolved at process
    time and so always addressed the *current* entity; `PendingInput` keeps the
    user id for that reason and for logging.
  - Arch's `Entity` is a stable identity rather than a slot pointer, so a handle
    survives archetype moves and chunk compaction. Destruction is the only thing
    that invalidates it, which is why revalidation is a liveness check and not a
    re-resolve.
  - `DrainInputs` gained an overload that drains into a caller-owned list, so the
    tick reuses one list instead of building a new one every tick.
- **The per-tick input path now addresses components, not whole entities (ECS
  migration, stage 1 of N).** Arch has been the storage engine since ADR-10, but
  nothing above it was written as an ECS: `EcsWorld.Update(get, set)` handed
  callers a getter that composed a whole `EntityState` out of seven components and
  a setter that wrote all seven back. Moving a player therefore cost fourteen
  component lookups plus two managed-reference stores — `EntityIdRef` and
  `EntityKind` were rewritten on every input even though neither can change after
  spawn — to update a position and an input cursor. That is Arch used as a
  dictionary with extra steps, and it is the shape this change starts unwinding.
  - New `EcsWorld.UpdateComponents(Action<WorldWriter>)`: the same write lock and
    the same deferred structural phase as `Update`, but the callback receives a
    `WorldWriter` giving `ref` access to individual components. `EntityHandle`
    wraps Arch's `Entity`, so no `Arch.Core` type became public and
    `Shared.GameLogic` still never sees the ECS.
  - The string id is now resolved **once per entity per scope** rather than on
    every read and every write. This is the first half of ADR-10's integer
    simulation handle; the string id survives unchanged on the wire, in
    persistence and in `EntityState.Id`, which are separate migrations.
  - `InputHandler.ProcessInput` reads `Health`, `InputCursor`, `Position` and
    `Locomotion` and writes `Position`, `InputCursor` and `Combat` in place.
  - `TickLoop`'s per-connection snapshot prologue was `View(get => ...)`, which
    composed an entire `EntityState` to read two fields and allocated a closure
    per connection per tick to carry them out of the lambda. It is now
    `EcsWorld.TryGetSnapshotAnchor`, reading `Position` and `InputCursor` directly
    and allocating nothing.
  - **Measured end to end, whole `TickLoop.TickOnce`**, same probe run on this
    branch and on `develop` (Release, real `Connection` objects over a null
    transport, Protobuf encoding, clustered so AOI actually matches):

    | players | develop | this branch | |
    |---|---|---|---|
    | 50 | 436 276 B/tick | 21 692 B/tick | **20x** |
    | 200 | 6 762 858 B/tick | 192 984 B/tick | **35x** |

    Allocation is deterministic — three paired runs at 200 players spread under
    0.05% on both sides. **Wall-clock is not reported as an improvement**: paired
    medians moved ~3.7 ms -> ~2.0 ms per tick, but this host's run-to-run spread on
    the same binary is +-50% (2.9-4.5 ms on `develop` alone), which is the
    contamination ADR-7 documents. The allocation number is the claim; the timing
    is directional at best.
  - **No arithmetic was re-derived.** The movement step still calls
    `MovementSystem.TryMove`; it is handed the three fields `TryMove` reads instead
    of a fully composed entity. That field selection is the one new assumption, and
    it is the kind that fails silently, so
    `ComponentInputPathTests.Movement_ComponentPath_IsBitExactAgainstWholeEntityTryMove`
    replays every position/speed/move/bounds combination in the ADR-10 movement
    fixture through the real handler and compares the stored position bit-for-bit
    against `TryMove` called with a fully populated `EntityState`. The golden
    vectors themselves are untouched and still pass.
  - **No new components and no new archetypes**, so `World/ArchAotHints.cs` is
    unchanged and `ArchAotHintTests` still covers everything the process can
    create. `CommandBuffer` is still unused (ADR-11). NativeAOT publish verified.
  - The attack branch still composes whole `EntityState` values, because
    `CombatLogic.ValidateAttack` / `CalculateDamage` / `HandleDeath` and the death
    callback are `Shared.GameLogic` entry points shaped that way, and
    `Shared.GameLogic` is deliberately not being changed. Its write-back is already
    component-level. Removing that round trip needs a decision about
    `Shared.GameLogic`'s API surface and is not stage 1's to make.
  - `EnemySpawner` and `AsyncSaver` still use the `EntityState` API — stage 2 and
    a later stage respectively. Left alone on purpose: this change is meant to be
    revertible on its own.
  - **Structural operation kinds are unchanged**: the deferred queue drained by
    `ApplyStructuralChanges` still carries exactly *add* and *remove*. Stage 1's
    systems need no add/remove-component op, and the machinery for one is not
    being built before something uses it (ADR-12 decision 2).
  - **A per-entity pending-input component was considered and rejected.** It would
    hold at most one input per entity per tick, but the server processes *every*
    queued input for attacks and only the newest for movement — collapsing them
    into one component would drop attacks under multi-input ticks, which is a wire
    change. Binding the handle to the queue entry achieves the same "resolve once,
    at ingest" property with no behavioural cost.
  - **No new component types**, so `ArchAotHints.cs` is unchanged and the hint list
    is still complete (ADR-12 decision 3). No `Arch.System` source generator, so no
    query shape the reflection guard cannot enumerate (ADR-12 decision 4).

### Known issues (observed, not fixed here)
- **A self-targeted attack applies its cooldown and fires the death callback, but
  its damage is discarded.** This is not new and it is not a rule anyone wrote: the
  old `get`/`set` input path ended with `set(userId, attackerCopy)`, which
  overwrote the target write whenever attacker and target were the same entity, so
  the HP change was silently rolled back after `HandleDeath` had already run and
  already notified. Component writes have no such last-writer-wins accident, so the
  new path would have *changed* the observable outcome. Since stage 1 promises no
  wire-visible change, `InputHandler.ProcessInput` now discards that write
  explicitly, and `ComponentInputPathTests.SelfTargetedAttack_KeepsCooldownButDiscardsDamage_MatchingPreviousBehaviour`
  pins it — so a later change that decides to fix the oddity has to delete a test
  that states what it is deleting, rather than change behaviour by accident.

### Added
- **One shared way for tests to get a bound port: `GameServer.Tests/Infrastructure/TestPorts.cs`.**
  This is the deliverable; the classes it fixes are incidental. Seven copies of the
  same eight-line `FreeTcpPort()` helper existed across the test project — bind
  port 0, read the number, **close the listener**, hand the number to whoever
  binds next — and every copy carried the same TOCTOU window, in which any
  sibling test could take the port and produce
  `SocketException : Address already in use`. Fixing one copy (`TransferMapTests`,
  previous entry) taught the other six nothing, which is precisely the argument
  for a single implementation. All seven are deleted, plus an eighth inline copy
  in `MetricsEndpointTests`.
  - **`TestPorts.StartServerAsync(server, ct)`** — for anything that runs a
    `GameServerHost`: starts it on `":0"` and reads the port back out of the
    listener via `ListeningAddressAsync`. Nothing is predicted and nothing is
    released, so there is no window at all. It also replaces the connect-and-retry
    probes that were standing in for "is it up yet" — the bind completing *is* the
    answer. Used by `EntityLifecycleTests`, `GameServerHostShutdownTests`,
    `JoinTokenSecretTests`, `MapIdReloadIntegrationTests`,
    `PostgresPersistenceIntegrationTests`.
  - **`TestPorts.Lease`** — for a binder that cannot report what it bound and must
    be told a number up front. The socket is *held* until the instant before the
    handoff. This is documented as a narrowing, not a fix: the port is still free
    between `Dispose()` and the real bind.
  - **Docker fixtures use a third answer.** `EphemeralPostgres` publishes
    `-p 127.0.0.1:0:5432` and asks docker what it assigned
    (`TestDocker.PublishedPort`, i.e. `docker port <name> 5432/tcp`). Docker's own
    bind is the allocation, so the port is occupied from the moment it exists —
    the strongest of the three. `TestDocker.FreeTcpPort` is gone.
    **`EphemeralRedis` deliberately does not do this**, and the reason is worth
    recording: that fixture exposes `Stop()`/`Start()` to simulate an outage, and a
    container published on `":0"` is given a *different* host port each time it
    starts. Converting it made
    `RedisOutage_DoesNotKillTheService_AndItReRegistersOnReconnect` fail on every
    single run — `RegistrationService` reconnects to the address it was given at
    construction, and that address had moved. Caught by the ten-run requirement,
    which is the second time that rule has paid for itself. It uses a `Lease`.

  The one case the `":0"` pattern genuinely cannot serve is `MetricsEndpointTests`:
  it exercises `MetricsEndpoint`, which binds an `HttpListener`, and `HttpListener`
  prefixes require a literal port, have no ephemeral-bind mode, and report nothing
  back. That class uses a `Lease`. Its observed failure mode is consistent with the
  release-immediately helper handing the *same* port to more than one of the four
  parallel `[Theory]` cases — the kernel will re-issue a port it has just taken
  back — and leases held concurrently cannot collide, so that part is closed even
  though the final handoff is not atomic.

  **Measured, 10 consecutive full-suite runs each side, both on the same base**
  (559 tests, same host, unmodified tree in a scratch worktree vs this change):

  | | baseline | with the harness |
  |---|---|---|
  | fully green runs | 6/10 | **9/10** |
  | `MetricsEndpointTests` | 4 runs | **0** |
  | `JoinTokenSecretTests` | 1 | **0** |
  | `GameServerHostShutdownTests` | 1 | **0** |
  | `RegistrationServiceTests` | 0 | **0** |

  The one failing run afterwards failed on `EcsWorldTests.ConcurrentAccess_NoDeadlock`
  and `RedisServerRegistryTests.Heartbeat_ReArmsTtl` — neither a port bind, both
  passing 6/6 in isolation, and neither touched here.

  **What these numbers can and cannot show.** They are a probability, measured on
  one host on one day. A race's rate moves with scheduling — the ECS stage-1 work
  that cut per-tick allocation shifted it enough that three consecutive suites on
  the same base showed none of these classes failing at all. So read the table as
  corroboration, not proof. What is actually proven is structural and does not
  depend on any run: the eight TOCTOU copies are gone from the source, and every
  `GameServerHost` consumer now learns its port from the listener instead of
  predicting it, which removes the window rather than shrinking it. The one place
  a window remains is `MetricsEndpointTests`, and it is documented as remaining.

### Added
- **`docs/API.md`: map transfer (13/14) and the KCP transport are now documented
  as client contracts.** Both were reachable only by reading server source: the
  message-type table stopped at 15 with a note that 13/14 were "reserved", and
  KCP had no entry at all. Written for a client implementer, with the maturity of
  each stated up front rather than left to be discovered.
  - **Map transfer** — shapes, the five-step client-driven sequence, and the
    three consequences a client must be built around: the *server* closes the
    game-server connection, a new join token can only come from the gateway
    (there is no server-to-server handoff), and completing the hop needs an
    authenticated gateway connection — so keeping that connection open across
    the session avoids a re-auth round trip on every transfer.
  - Documented that transfer is the one path where the 30 s hold does **not**
    apply: the entity is reaped immediately because there is nothing to
    reconnect to, so a transferring player leaves no ghost. That is the inverse
    of the disconnect path and is diagnostic in both directions.
  - **The unvalidated destination**, which is the sharp edge: the current server
    checks only that `map_id` is non-empty and different from its own. It does
    not check the target exists or has capacity, yet it destroys the entity and
    drops the connection regardless. A client whose destination turns out to be
    unreachable is left nowhere — off the old server, not on the new one, entity
    already reaped. Guidance is to read `ok = true` as "you have left", not "you
    have arrived", keep the original `map_id` to fall back to, and not tear down
    the local world until the join on the new server succeeds.
  - **KCP** — that framing and the whole message layer are unchanged (same 4-byte
    prefix, no KCP-specific handshake), the exact ARQ parameters the server uses
    with the reasoning behind each, and the crypto in reimplementable detail:
    HKDF-SHA256 with no salt and the exact info string, the 16 B nonce + 4 B
    CRC32 header, whole-buffer AES-CFB with kcp-go's fixed IV given byte by byte.
  - Recorded that **encryption exists only on the KCP path** — `TcpTransportListener`
    takes no key — so TCP is not "unencrypted for now", it has no encryption path
    at all, and encryption arrives with KCP or not at all.
  - Recorded that a client does **not** need to hand-roll KCP or adopt a
    third-party library: `GameServer/Net/Transport/` already holds a complete,
    dependency-free C# port of kcp-go, with the two caveats that it is not in
    `Shared.GameLogic` and implements the listener side.

### Fixed
- **`TransferMapTests` is deterministic again — it had *three* independent races,
  and only one of them was the one previously written down here.** The known-issue
  entry described the port race alone; the failure that took CI red on `develop`
  was a second one, and repeat-running the suite locally (10x) exposed a third
  that no single run had shown. All three are defects in the test, not the server.
  - **Race 1 — the port (TOCTOU, `SocketException : Address already in use`).**
    The old `FreeTcpPort()` bound port 0, read the assigned number, **closed its
    listener**, and handed the number to the server, which bound it some time
    later; any concurrent test could take the port in that gap. Fixed by removing
    the guess entirely rather than by retrying around it: the harness now starts
    the server on `":0"` and asks it which port it got. `GameServerHost` gained
    `ListeningAddressAsync` (`GameServer/Server/GameServer.cs`), a task completed
    with the bound address the moment `TransportFactory.Listen` returns — the
    transport already resolved ephemeral binds, the address just was not
    reachable from outside. There is no window left to lose: the socket the
    server reports is the socket the server is listening on. It is faulted if the
    bind throws and cancelled on shutdown, so a waiter cannot hang on a server
    that never came up. This also deletes the harness's connect-retry loop —
    "the listener is bound" is now a fact, not something to poll for.
  - **Race 2 — the online gauge (`Assert.Equal() Failure: Expected: 0 /
    Actual: 1` at `TransferMapTests.cs:57`).** The test waited for
    `EntityCount == 0` and then asserted on `metrics.PlayersOnline`, a different
    counter updated on a later line: `HandleTransferMap` removes the entity
    (`_world.RemoveEntity`) and only *then* decrements the gauge
    (`_metrics.PlayerLeft()`). The waited-for condition is therefore reached
    strictly before the asserted one, and any preemption in that window — likely
    on a loaded CI runner, rare on an idle laptop — failed the test. Fixed by
    waiting for the condition actually being asserted
    (`EntityCount == 0 && PlayersOnline == 0`). **The server is not at fault and
    was not changed for this**: nothing promises the two counters move
    atomically, and reordering them would only move the same window elsewhere.
    The timeout was not touched — it was already 15s, and the failure was an
    ordering bug, not a slow machine. `WaitForAsync`'s failure message now prints
    the gauge alongside the entity count, since `entities=0` on its own reads
    like a passing state.
  - **Race 3 — the reply is not the next frame (`Expected: 14 / Actual: 8`).**
    Each test wrote a request and then decoded exactly one envelope, assuming it
    was the reply. It is not: the tick loop broadcasts snapshots at `TickRate`
    (20 Hz in these tests), so a snapshot emitted between the request and the
    reply arrives first and the assert reads message type 8 (`Snapshot`) where 14
    (`TransferMapResp`) was expected. This one never reproduced in a single run —
    it took repeat runs of the full suite to surface, which is why the earlier
    known-issue entry missed it. Fixed with a `ReadUntilAsync(stream, want)`
    helper that decodes until the awaited type arrives; the join handshake reads
    through it too. It skips only the types the server legitimately pushes
    unsolicited (`Snapshot`, `Pong`, `Resync`) and fails hard on anything else,
    so it cannot mask a wrong reply.
  - **Evidence.** 10 consecutive full-suite `dotnet test` runs (531 tests each)
    plus 5 runs of the class in isolation: **0 `TransferMapTests` failures**,
    where the same 10-run loop before the fix failed it 3 times. A single green
    run proves nothing here — the CI failure this started from went green on a
    plain re-run with no source change.
  - **Not fixed, and not caused by this change:** the same repeat-run loop shows
    `GameServerHostShutdownTests`, `RegistrationServiceTests.Heartbeat_*`,
    `MetricsEndpointTests.TryStart_*` and `JoinTokenSecretTests` failing
    intermittently under load, the last of them with the same "Address already in
    use" signature — those classes still carry their own copy of the racy
    `FreeTcpPort()`. Verified against an unmodified tree (4 full-suite runs), so
    they predate this work. Porting the `":0"` + `ListeningAddressAsync` pattern
    to them is the obvious follow-up.
- **The KCP cross-language interop tests were silently skipping; they run again,
  and they pass.** All nine `KcpInteropTests` cases reported as *skipped* rather
  than failed because the Go probe they drive, `interop/kcpprobe`, no longer
  built: its `go.sum` carried no entry for `google.golang.org/protobuf v1.36.6`,
  which `shared` requires — only `/go.mod` hashes for 2020-era versions. It had
  not built since `shared` took its Protobuf dependency. `go mod tidy` on that
  module fixes it (+6 lines across go.mod/go.sum, no version changes).
  Result: `dotnet test --filter Kcp` goes from **44 passed / 9 skipped** to
  **53 passed / 0 skipped**. Everything that had been dark is now verified
  against the real `kcp-go`: HKDF key-derivation agreement
  (`GoDeriveKey_MatchesCSharpDeriveKey`), echo through the C# listener for
  plaintext, a hex key and an HKDF-stretched passphrase, a full join over both
  plaintext and encrypted KCP, and three mismatched-key cases proving the
  session fails closed. **The AES-CFB crypto interop passes** — that was the
  specific thing at risk, since a decrypt mismatch produces noise rather than an
  error message.
- **A build failure in that harness now FAILS instead of skipping.** The skip was
  what made the regression invisible: `Skip.If` covered "no Go toolchain" and
  "probe failed to build" identically, so a broken harness read as an
  unsupported environment and CI stayed green. `GoProbe` now distinguishes them
  — a missing toolchain still skips, since a C#-only build machine is
  legitimate, but a toolchain that IS present and cannot build the probe fails
  with the build's stdout/stderr attached. Verified by temporarily restoring the
  broken `go.sum`: the case failed with "The kcpprobe Go harness FAILED TO
  BUILD…" instead of skipping.

### Known issues (observed, not fixed here)
- ~~**The KCP cross-language interop tests have been silently skipping.**~~
  *Fixed in this release — see the Fixed entry above. Original description
  retained for context:* All nine
  `KcpInteropTests` cases — Go/C# key-derivation agreement, echo through the C#
  listener for plaintext / hex key / passphrase, wrong-key-fails-closed, and a
  full join over plaintext and encrypted KCP — report as *skipped*, not failed.
  Cause: the Go probe they drive, `gameserver-dotnet/interop/kcpprobe`, no longer
  builds. Its `go.sum` carries no entry for `google.golang.org/protobuf v1.36.6`,
  which `shared` requires — only `/go.mod` hashes for 2020-era versions — so the
  module has not built since `shared` took its Protobuf dependency. The harness
  catches the build failure and calls `Skip.If`, which is why nothing is red.
  Consequence: the C# KCP implementation is verified C#-to-C# (44 tests pass) but
  its agreement with the real `kcp-go` is currently **unverified**, including the
  crypto interop that is most likely to fail silently. CI does not catch it —
  `dotnet test --no-build -c Release` treats skips as success.
  Not fixed here: this task was to document the client contract, and repairing
  the probe's module hygiene is a separate change. Worth doing before anyone
  implements a KCP client, so there is a working cross-language oracle.

### Added
- **`docs/API.md`: a held entity is indistinguishable from a live one standing
  still, and now says so.** When a client disconnects its entity is not removed
  — it is held for the reconnect grace period and stays in every nearby client's
  snapshots at its last position with full HP. There is no "held" flag on the
  wire and no `disconnected` field on `EntitySnapshot`, so for up to 30 s a
  dropped player renders exactly like one standing still, then vanishes with no
  warning. Nothing in the protocol distinguishes them. Documented beside the
  removal semantics because it is the same class of trap as "`removed` does not
  mean gone forever", along with the two weak signals a client does have (the
  entity stops changing — a hint, not proof, since players do stand still; and
  the eventual `removed`, which is authoritative but does not separate a despawn
  from an AOI exit).
  Extended with the consequence that a client **cannot observe when a peer
  leaves**, only when the server eventually says so — so any duration a client
  computes that ends at "my peer left" is an upper bound inflated by up to the
  full hold, silently, because the held entity keeps arriving in snapshots.
  Recorded with the measured instance: two clients timing the same co-presence
  window, both clocking from peer-visible, reported 62.8 s and 74.9 s against a
  true 63.0 s — the second overstating by 11.9 s, which equals the time it
  outlived its peer (server-side timestamps put the two exits 11.96 s apart).
  Neither client was faulty. The general rule is stated: a co-presence duration
  cannot be computed by one client; it is the minimum across both, equivalently
  second-join-to-first-exit, and needs both clients' data by nature.
  Worth having because it is the more dangerous face of the held-entity trap —
  the rendering symptom produces a ghost someone may notice, this silently
  corrupts a number that looks entirely reasonable. Found and disproved by the
  Unity client team after an earlier per-client metric shape had been reviewed
  and wrongly endorsed, including by this module's own maintainer.
  Recorded with its corroboration: a client observed the peer frozen at
  `x = 0.85` for 16 s, and that peer's server-side `player_states` row reads
  `x = 0.854`. Client view and persisted value being the same number is what
  establishes the entity is genuinely frozen rather than the client having
  stopped receiving updates for it. Surfaced by the Unity client team during the
  two-process visibility test.
- **AOI radius and the entity hold are now recorded as MEASURED constants, not
  just specified ones.** Both were quoted throughout the docs as bare
  specifications. Each has now been measured against the running local stack
  from two independent directions, and the figures agree:
  - **AOI 50 units** — server side, two players persisted 61.00 units apart in
    `player_states` were outside each other's snapshots; client side, a remote
    player was last visible at 50.5 units apart and absent by 62.2, from a Unity
    client's own snapshot tracking.
  - **Map-server entity hold ~30 s** — server side, `gameserver_entities` lagged
    `players_online` by 29 s and 32 s across two disconnects before converging;
    client side, a removal reached the surviving client 30.1 s after a deliberate
    disconnect, carried by id.
  The agreement is the point: the two paths share no code and neither
  measurement was taken with sight of the other, so landing within ~1 unit and
  ~1 second is evidence in a way either figure alone is not. Recorded with the
  date and what they were measured against, because this repo already has one
  number that outlived its evidence (the 150-players ceiling, ADR-7) and the way
  not to repeat that is to say what a figure is *of*.
  Landed in `docs/DESIGN.md` as a "Measured constants" table, cross-referenced
  from `docs/API.md` where it matters to a client — a multiplayer test that
  spawns or drives two clients more than 50 units apart fails against a
  *correct* server, so distance is the first thing to check, not the netcode.
  Also annotated the stale `backend/docs/CORE_FLOW.md` AOI row inline, following
  that document's own convention for superseded entries, since it still cites
  the radius against deleted Go paths.
  Updated with tighter figures from a later two-process run: the hold is now
  measured by **three independent methods** — Prometheus gauge lag (29 s / 32 s),
  server log disconnect-to-hold-expiry end to end (30 s / 31 s), and client-side
  timing of the `removed` entry (30.1 s). All three paths are kept listed rather
  than collapsed to one tight number, because the agreement across methods using
  different data is the evidence; a single figure would read as precision it has
  not earned.
  Added a persistence detail a reader would otherwise guess wrong: **the save
  lands with the hold EXPIRY, not the disconnect** — a client that disconnected
  at 08:00:52 has its row stamped 08:01:21.56. Anyone assuming save-on-disconnect
  misjudges the crash-loss window by the full hold: if the process dies during a
  hold, up to 30 s of movement was never written.
  Noted alongside them that a client run shorter than 30 s cannot test the
  heartbeat at all — it ends before the timeout could fire — so a clean short
  run is not evidence the heartbeat is handled. The heartbeat is now confirmed
  exercised rather than assumed: a two-process run held connections in-world for
  75 s and 74 s, ~7 pings each, with no `Heartbeat timeout` for either. Stated as
  a rule to keep the claims separate — short runs prove visibility, long runs
  prove liveness, and reading the first as the second is the mistake.
- **`docs/METRICS.md`: `gameserver_entities` disagreeing with
  `gameserver_players_online` is CORRECT, and now says so.** The two gauges count
  different things — entities in the world versus live connections — so during a
  reconnect hold the first legitimately exceeds the second. This reads as a leak
  to anyone meeting the metrics cold; it did to me. Documented with the measured
  timeline showing the gauges agreeing *exactly* while both clients were
  connected and diverging only after disconnect, so the benign case is
  distinguishable from a real one: a disagreement while connection count is
  stable, or `entities` staying high well past the hold, is a defect; a few tens
  of seconds of `entities > 0` at `players_online = 0` is the hold working. Also
  records that the registry's `player_count` tracks `players_online` (agreeing
  in all 450 samples), not `entities`.

### Fixed
- **`docs/API.md`: the normative merge algorithm resolved handles on a keyframe,
  which fails silently on a malformed one.** Raised by the client team during an
  implementation audit, and they were right. The section resolved a bare handle
  against the *existing* table regardless of `full`, and instructed implementers
  not to reorder. For valid input that is harmless — a keyframe re-introduces
  every binding, so the lookup never fires. For a keyframe that wrongly carries
  `handle != 0` with an empty `id`, it resolves against the **previous
  interval's** bindings and produces exactly the wrong-entity corruption the same
  section warns about twice, with no error raised.
  Verified against both implementations before changing anything:
  `SnapshotDeltaState.EncodeFull` clears `_handles` and resets `_nextHandle` to 1
  *before* encoding, so every keyframe entity takes the "first mention" branch and
  carries both `id` and `handle` — a keyframe referencing a prior-interval handle
  is therefore structurally impossible, and rejecting one can never refuse valid
  input. `wire.proto` states the same contract.
  The fix is not the reordering that was proposed (clear-then-resolve): that
  fails closed but mutates before validating, so a malformed keyframe empties the
  world and leaves it empty until a resync completes. Step 1 now treats a bare
  handle on a keyframe as an error *without consulting the table*, which keeps
  the all-or-nothing ordering **and** fails closed. Added an implementers note
  recording that the Go reference `messages.SnapshotState.Apply` does not yet
  carry this guard, so anyone matching it byte-for-byte knows.
- **`docs/API.md` cited two "reference implementations" that do not implement the
  algorithm it documents.** `Shared.GameLogic.Systems.SnapshotMerger` covers
  steps 2–4 only: it has no handle table and cannot have one, since `EntityState`
  has no `handle` field — interning is a wire concern and `Shared.GameLogic` is
  the pure simulation library. The layering is correct, but a client that copied
  the merger as-is for Protobuf would upsert every interned entity under an empty
  `Id` and silently collapse them into one bucket. Documented that handles must
  be resolved in the codec/transport layer *before* entities reach the merger,
  and which steps each reference actually covers.

### Added
- **`docs/API.md`: the heartbeat was entirely undocumented, and it disconnects
  clients.** The message-type table stopped at 10, so `ping` (11), `pong` (12)
  and `kick` (15) had no entry anywhere in the wire reference. The server pings
  every 10 s and closes any connection that has not answered within 30 s
  (`GameServer/Net/Connection.cs`, `PingInterval` / `PongTimeout`) — so a client
  built faithfully from this document joins, moves, receives snapshots, and is
  then dropped mid-session with no indication of why. It presents as a random
  disconnect rather than a missing message handler, and it survives every short
  test because nothing goes wrong for the first 30 seconds. Found the hard way:
  two runs of a Protobuf trace probe were killed mid-capture by exactly this,
  logging `Heartbeat timeout for <user>`. Added the three missing table rows, a
  normative Heartbeat section (echo `timestamp` unchanged, set `server_time`),
  the explicit warning that sending `input` does **not** substitute for a
  `pong`, and a note that 13/14 are reserved for map transfer.
- **`docs/API.md`: three more worked wire traces**, captured from live Protobuf
  connections and decoded field by field, covering the cases the single existing
  example could not show:
  - **multi-entity** — three players introduced in one keyframe with distinct
    handles, then all three carried by handle alone in the next delta (167 → 51
    bytes). States that the handle space is per-connection, not per-entity-type
    or global.
  - **removal beside surviving interned entities** — `removed` as field 5
    holding a 36-byte ID in the *same frame* where a surviving entity is
    referenced by bare handle, since that contrast is what gets misread. Adds
    that a removal does not "release" a handle, and that AOI exit and true
    despawn are indistinguishable to the client, so `removed` means "stop
    rendering", not "gone forever".
  - **mid-stream resync** — the handle-space reset with two bindings observed
    changing meaning across the keyframe (handle 1 and handle 3 rebound to
    different entities, handle 2 unchanged, handle 4 unbound). This is the
    concrete form of the "handle 1 after a keyframe is a different entity"
    trap: every handle still resolves, so a stale table renders the wrong
    entity with no error raised.
- **`docs/API.md` now documents the Protobuf-only behaviours a client has to
  implement, not just the message shapes.** The Protobuf path is the documented
  default and is enforced cross-language on every merge
  (`TestDotnetInterop_FullFlow` runs the whole flow once per encoding), but a
  client could read the whole reference, implement it faithfully against JSON,
  swap the codec, and still be wrong — because two of the differences are
  *behaviour*, not encoding. Four gaps closed:
  - **The normative client merge algorithm had no handle-resolution step at
    all.** Followed literally it breaks on every Protobuf delta, since deltas
    carry an empty `id`. It now resolves handles first, aborts the entire
    snapshot on an unresolvable one, and clears `handles` alongside `world` on a
    keyframe. Called out the three load-bearing ordering details: resolve before
    mutate, resolution reading the table *before* the keyframe clears it (safe,
    and not to be "fixed"), and `removed` carrying IDs rather than handles. One
    algorithm now covers both encodings instead of silently assuming JSON.
  - **The entity-type enum/`type_name` fallback was undocumented.** Added the
    rule (prefer `type`, read `type_name` when `UNSPECIFIED`), the five enum
    values with their string forms, and why reading only one field fails in both
    directions. The old prose listed `boss` as if it were an enumerated type; it
    is not in the enum, so it degrades through `type_name` — the entry now says
    so rather than implying an enum value that does not exist.
  - **Two client constraints on the encoding were implicit.** The payload must be
    Protobuf inside a Protobuf envelope (no JSON-in-proto hybrid), and `type = 0`
    must never be sent — spelled out with the `0x08` sniffing reason, since that
    is the non-obvious one and the fail-closed `0x12` case depends on it.
  - **Added a worked wire trace** captured from a live Protobuf connection: the
    same entity across a keyframe and a delta, broken down field by field. It
    demonstrates three rules at once that prose can only assert — `id` sent
    exactly once, `type_name` absent because the enum carried the category, and
    `full` absent from the delta because proto3 omits `false`. Includes the
    suite's own measured saving (json=127B, proto=61B, 52.0%).
  Documentation only; no behaviour change.
- **Golden vector `multiply_add_intermediate_rounding`** — the split-multiply in
  `MovementSystem.Integrate` is now covered by a test rather than by reasoning.

  Written as one expression, `position + direction * step` may be evaluated
  strictly in float32, with a wider (double) intermediate, or contracted into a
  single FMA that rounds once instead of twice. Splitting the multiply denies all
  three. Every other movement case rounds identically under all three, so the fix
  passed and failed nothing either way. These inputs separate the strict result
  (`0x401B4740`, what the fixed code produces) from the alternatives
  (`0x401B473F`).

  **The fix is load-bearing, not precautionary.** Running the unfixed expression
  shape directly under Unity's Editor Mono JIT — operands read from static fields
  so Roslyn could not constant-fold — produced `0x401B473F`, a different position
  from the server's.

  **What the case does not prove.** It cannot distinguish FMA contraction from
  double widening: both predict `0x401B473F`, so a pass rules out neither
  individually. The mechanism actually measured under Editor Mono is *widening* —
  on `sqrt_negative_components` an FMA would give the strict answer
  (`0x4203EB84`) while Unity produced the wide one (`0x4203EB85`). FMA
  contraction remains unobserved there, and unmeasured under IL2CPP, which is
  what ships. The case was originally named `fma_multiply_add_discriminator`,
  which overstated it; renamed before anyone could read a green suite as proof
  that no runtime fuses.

  Inputs were derived by hand from the algorithm on the client side; the
  committed expectation comes from running the real code through the generator.
  The two agree exactly, which is what makes the case evidence rather than
  circular.

### Fixed
- **The hostless-`GAMESERVER_PUBLIC_ADDR` warning no longer misses the case it
  was written for.** `publicAddr` is advertised to clients verbatim, so it must
  be dialable by them (`Program.cs`, contract comment on `publicAddr`). The
  startup guard only fired when the variable was *unset* and had fallen back to
  the listen address (`publicAddr == addr && addr.StartsWith(':')`). An operator
  who set it explicitly but still hostless — e.g. `GAMESERVER_PUBLIC_ADDR=:9200`
  on a container listening on `:9000` — tripped the exact failure the message
  describes and got no warning at all, because the two values differed. The
  guard now tests whether the advertised address has a host part, via a new
  `IsHostlessAddr` helper treating `""`, `0.0.0.0`, `::` and `[::]` as hostless
  (the same host list as the Go reference client's `NormalizeDialAddr` in
  `backend/smoketest/smoke/helpers.go`, so both sides agree on what counts as
  listen-style). The unset-and-fell-back case keeps its existing informational
  message; the explicitly-set-but-hostless case is a real `LogWarning` and names
  the corrective value. Still warn-only in both cases and registration is
  unchanged: a bare listen address *is* correct for host-mode deploys, so
  refusing to start would break a supported topology.
- **`NoopEventStream`'s justification was stale.** The comment on the wiring in
  `Program.cs` read "the C# server has no Redis client", which has not been true
  since the server started self-registering: it holds a `StackExchange.Redis`
  `IConnectionMultiplexer` (`Registry/RedisServerRegistry.cs`) and writes its own
  registry entry with it. The Noop decision itself is unchanged and still
  correct (ADR-5) — what is actually missing is the *producer* side, a
  Redis-backed `IEventStream`; the gateway's relay subscribes to `events:game`
  and nothing publishes to it. Comment now states that reason. No behaviour
  change.

### Fixed
- **`package.json` and the `.csproj` now ship `.meta` files too.** `sgl-v0.1.1`
  covered the folders, sources, fixtures and the asmdef, on the reasoning that
  Unity imports neither of those two. That reasoning was wrong: Unity logs a
  console error for *every* asset without a `.meta` inside an immutable package,
  including files it does not otherwise care about, so the client console was
  permanently red with two errors on every import. Both now carry a
  `DefaultImporter` meta with the same deterministic path-derived GUID scheme.

### Fixed
- **Float intermediates now rounded explicitly — the client and server disagreed
  by one ULP.** The golden vectors, on their first run inside Unity, failed 3 of
  96 cases. All three traced to one shape: `x * x + y * y`, in
  `Vec2.SqrMagnitude` and in `MovementSystem.ResolveDirection`.

  C# permits a float expression to be evaluated at higher precision than `float`
  (ECMA-334 §11.3.7). .NET 10's RyuJIT evaluates strictly in float32; Unity's
  Editor Mono JIT keeps double-precision intermediates and rounds once at the
  end. Both are conforming. The results differ by one ULP — and since that value
  feeds the deadzone and magnitude-clamp comparisons, the two runtimes could take
  **different branches**, not merely report slightly different numbers.

  Every arithmetic intermediate in `Vec2` and `MovementSystem` is now cast to
  `float` per operation. `MovementSystem.Integrate` gets an extra split: `a + b *
  c` can be contracted into a single FMA instruction that rounds once instead of
  twice, so the multiply is now its own `float` local to deny the contraction.

  **The server's own results are unchanged** — RyuJIT already evaluated in
  float32, so the casts are a no-op there and every existing golden vector still
  passes. The fix moves Unity onto the server's answer rather than the reverse.

  ADR-10 rule 5 has been amended: choosing IEEE-exact *operations* was necessary
  but not sufficient. Worth noting how this was found — the operations were
  already legal, the whole server suite passed, and nothing warned. Only
  replaying the vectors under the other runtime exposed it.

### Fixed
- **`Shared.GameLogic` produced no assembly in Unity — it now ships its `.meta`
  files.** `sgl-v0.1.0` imported cleanly as a UPM package and then did nothing:
  Unity treats a git-sourced package as **immutable** and will not generate
  `.meta` files for it, so an asset without one is silently ignored. The package
  cache contained zero `.meta` files, `Shared.GameLogic.asmdef` was therefore
  never registered, and no `Shared.GameLogic.dll` appeared in
  `Library/ScriptAssemblies`. No error, no warning — the package simply had no
  effect.

  19 `.meta` files are now committed: one per folder, per `.cs`, per golden-vector
  `.json`, and one for the asmdef. GUIDs are derived deterministically from the
  asset path (md5), so they are stable across regeneration and identical for every
  consumer. `package.json` and the `.csproj` get none, because Unity imports
  neither.

  This was only findable by opening the Editor, which is exactly why `sgl-v0.1.0`
  was tagged with "UPM resolution unverified" recorded in the tag message rather
  than assumed.

### Added
- **`GameServer.Tests/Aot/JsonReflectionGuardTests.cs`** — scans the compiled GameServer
  assembly's metadata for `JsonSerializer` member references and fails on any overload that
  does not take a source-generated `JsonTypeInfo`/`JsonSerializerContext`. This enforces the
  precondition that makes the `Collections.Pooled` AOT warnings unreachable; without it the
  justification in `GameServer.csproj` would silently expire the first time someone added a
  reflection-based JSON call. Verified to fire.
- **Audit of the `Collections.Pooled` IL2026/IL3050 warnings** (`docs/DESIGN.md`,
  "Collections.Pooled AOT warnings") plus the justifying comment in `GameServer.csproj`,
  matching the convention every other dependency there follows. The 37 individual
  diagnostics are all in `PooledEnumerableJsonConverter`, rooted by a `[JsonConverter]`
  attribute rather than by any call site, and unreachable: this assembly never uses the
  reflection-based System.Text.Json resolver, `Arch` has zero System.Text.Json references,
  and `Collections.Pooled` registers nothing globally. **Not suppressed** — no `NoWarn` was
  added, deliberately.
- **Arch ECS is the server's entity storage (ADR-10).** `GameServer/World/EcsWorld.cs`
  stores every entity in an [Arch](https://github.com/genaray/Arch) `2.1.0-beta` world:
  entity identity, component storage, queries and iteration all belong to Arch, with no
  second store. `EntityState` is decomposed into `EntityIdRef`, `EntityKind`, `Position`,
  `Health`, `Combat`, `Locomotion`, `InputCursor` and a `PlayerTag` archetype tag
  (`GameServer/World/Components.cs`). Iteration is chunk spans, not the closure-allocating
  delegate `Query` overloads.
- **`GameServer/World/ArchAotHints.cs`** — a `[ModuleInitializer]` that statically
  constructs one `T[]` per component type. Without it the NativeAOT binary publishes
  cleanly and then throws `NotSupportedException: 'T[]' is missing native code or
  metadata` on the first archetype creation (ADR-11).
- **`GameServer.Tests/World/ArchAotHintTests.cs`** — the guard ADR-11 requires. It
  enumerates every component type in the assembly (by namespace or `[EcsComponent]`) and
  fails when one is unhinted, plus a companion test rejecting stale hints. The hinted set
  is derived from the constructed arrays themselves, so it cannot drift from what it
  checks. Verified to fire by adding an unhinted component.
- **`GAMESERVER_NATIVE_BIN`** in `backend/integration_test/dotnet_interop_test.go` — points
  the cross-language E2E suite at a published NativeAOT binary instead of the JIT'd dll.
- **CI smoke-runs the published binary** (`.github/workflows/ci-dotnet.yml`, `publish` job),
  through the real gateway handshake. ADR-11 decision 4: a clean publish does not imply a
  working binary, and the throw happens on the first player spawn rather than at startup,
  so a liveness probe would not catch it.
- **`Shared.GameLogic/` is now a valid UPM package root** — `package.json`
  (`com.rpgmmo.shared-gamelogic`, `0.1.0`, `unity: 6000.3`, **no dependencies**)
  and `Shared.GameLogic.asmdef`. Without these the client cannot consume the
  library at all: the folder does not resolve as a package, and the sources would
  land in Unity's default assembly where the "no Unity references" rule is
  unenforceable.
  - The asmdef sets **`"noEngineReferences": true`** and an empty `references`
    list, which turns ADR-10's zero-engine-dependency rule from a review
    convention into a client-side compile error. `allowUnsafeCode` is false, and
    the csproj's `AllowUnsafeBlocks` was flipped from true to false to match —
    the two build systems compiling different subsets of C# is precisely the
    class of defect this arrangement has to avoid.
  - The same folder now feeds two build systems. Verified that MSBuild's
    `Compile` items are still exactly the 11 `.cs` files, with `package.json` and
    the asmdef landing in `None`, so no exclusion is needed. In the other
    direction, Unity compiles every `.cs` under the package root — which is safe
    only because `bin/` and `obj/` are gitignored and a UPM git fetch therefore
    never sees the generated `AssemblyInfo.cs`. **Consume this package via the
    git URL, never as a local path reference into a built working tree**, or
    Unity will compile the server build's generated sources and fail on duplicate
    assembly attributes.
  - **Version discipline**: `package.json`'s `version` must be bumped in the same
    commit that gets tagged. Tags are `sgl-vX.Y.Z` (no `/`, since a slash inside
    a UPM `#fragment` is unverified). A tag pointing at a commit whose
    `package.json` still carries the previous version yields a package that
    misreports its own version, and UPM does not warn about that — the client
    silently believes it has a release it does not have.
- **Golden vectors: `Shared.GameLogic/GoldenVectors/`, 77 committed cases.**
  ADR-10 makes conformance mechanical rather than editorial: without executable
  fixtures, "shared logic" means a shared *file*, not shared *behaviour* — the
  client can drift from the server and nothing fails until a player reports
  rubber-banding. `vec2.json` (15 cases aimed at the three `MathF.Sqrt` sites),
  `movement.json` (33 cases, every `MoveResult` branch: deadzone, accepted,
  clamped, rejected, blocked, plus the magnitude-1 branch boundary, bounds
  clamping, edge sliding and `dt` capping), `combat.json` (17: damage floor,
  death transitions, attack range/cooldown boundaries) and `validation.json` (12). The expected
  values are **generated by running the implementation**
  (`GOLDEN_REGEN=1 dotnet test --filter Regenerate`), not hand computed — they
  lock in today's behaviour rather than asserting an opinion about it.
  `GameServer.Tests/Golden/` replays them; the Unity Test Runner will read the
  same files from the package path.
  - Floats are stored as IEEE-754 bit patterns (`"0x40551EB8"`) and compared
    with `BitConverter.SingleToInt32Bits`, because decimal text does not
    round-trip identically through two serializers and a tolerance comparison
    would not test the property the vectors exist to protect.
  - The schema is a flat `{"cases": [...]}` of public fields — the subset Unity's
    built-in `JsonUtility` reads, so the client needs no JSON package. A test
    enforces the shape so it cannot quietly grow a dictionary or a nested object.
  - The `Sqrt` sites get their own file because a NativeAOT-x64 / IL2CPP-ARM64
    divergence surfaces at a `Sqrt` before it surfaces anywhere else — and two of
    the three were unreachable from a behaviour vector: `Vec2.Magnitude` and
    `Vec2.Normalized` have no caller inside the library, and `Vec2.Distance` is
    used only to format the out-of-range error message, whose float the combat
    vectors deliberately truncate away. `vec2.json` pins them directly.
  - `CommittedFixturesAreUpToDate` fails the build when the fixtures drift from
    what the current code produces, so a behavioural change surfaces as a fixture
    diff in the same PR — the review signal that client prediction changed.

### Changed
- **`GameWorld` is deleted, not wrapped.** `GameServer/World/GameWorld.cs` (a
  `Dictionary<string, EntityState>` behind a `ReaderWriterLockSlim`) is gone. `EcsWorld`
  keeps its API surface — `AddEntity`, `RemoveEntity`, `GetEntity`, `GetEntitiesInRange`,
  `Update`, `View`, `PushInput`, `DrainInputs`, `PlayerStates`, `EntityCount` — with
  identical semantics, so the tick loop, input processing, snapshot construction, AOI
  scan, reconnect/hold bookkeeping and persistence save/load are unchanged behaviourally.
  `GameWorldTests` became `EcsWorldTests` with every assertion intact.
- `AsyncSaver.SaveAllAsync`'s player sweep is now an archetype query on `PlayerTag`
  instead of a full scan with a per-entity string comparison.
- `TickLoop.TickOnce` opens with an explicit `_world.ApplyStructuralChanges()` phase.
  `Arch.Buffer.CommandBuffer` is **not** used anywhere — it throws under NativeAOT even
  with the array hints (ADR-11), so structural changes raised during iteration are queued
  and applied outside it.
- `GameServer.csproj` takes a `PackageReference` on `Arch`. This transitively pulls in
  `Collections.Pooled 2.0.0-preview.27`, which emits `IL3053`/`IL2104` AOT and trim
  analysis warnings on publish — the first dependency in this project that is not
  warning-clean. The binary is verified working; the warnings are unexamined.
- **`Shared.GameLogic` now multi-targets `netstandard2.1;net10.0`.** Unity cannot
  consume a `net10.0`-only library; the netstandard target is what proves nothing
  in the library reaches past Unity's runtime profile. Nothing needed a polyfill:
  `MathF.Min/Max/Abs/Sqrt`, `HashCode.Combine`, `float.IsFinite` and `Span<T>`
  are all present in netstandard2.1.
- **All 11 files converted to block-scoped namespaces, `LangVersion` pinned to
  `9.0`.** ADR-10 has the client compile these files as *source*, so Unity 6's
  compiler — which is C# 9 — is the real constraint, not the target framework.
  File-scoped `namespace X;` is C# 10 and would have failed at package-import
  time on the client. Pinning the language version moves that failure into the
  server build, where the person making the change sees it.
- **`ImplicitUsings` disabled in `Shared.GameLogic`; every file writes its own
  usings.** The sources relied on implicit usings (`MapBounds.cs` used `MathF`
  with no `using System;`). Unity has no implicit usings, so the same reasoning
  applies: disabling it here makes a missing using a server build error instead
  of a client discovery.
- **`AoiLogic.GetNearbyEntities` fills a caller-provided `Span<EntityState>` and
  returns the count**, instead of returning a fresh `List<EntityState>`. It runs
  once per entity per tick, so the old signature allocated exactly the garbage
  the Arch migration exists to remove. Overflow contract: **count, do not
  saturate** — when the buffer is too small the prefix that fits is written and
  the return value is the total number of matches, i.e. the size the buffer
  needed to be, so one resize-and-retry always succeeds. A saturating variant
  would make "exactly full" indistinguishable from "truncated", which is silent
  AOI loss: entities missing from a keyframe with no error anywhere. Two source
  overloads (`ReadOnlySpan<EntityState>` and `IReadOnlyList<EntityState>`) cover
  contiguous and non-contiguous storage.

### Removed
- **`System.Text.Json.Serialization` attributes on `InputData` and
  `SnapshotData`.** Unity does not ship System.Text.Json, so these blocked the
  client build — and they were dead metadata: ADR-9 made the generated Protobuf
  types the server's only message classes, with legacy JSON produced by a
  hand-written `Utf8JsonWriter` codec over *those*. Verified before deleting: no
  `[JsonSerializable]` names either type, and every use in the tree
  (`InputHandler`, `GameWorld.PushInput`, the tests) constructs and reads them
  directly. No relocation, no dependency, no behaviour change. The XML docs that
  claimed "JSON tags match the wire protocol" were false since ADR-9 and now say
  these are simulation types.
### Changed
- **Docs: Unity version pinned to Unity 6.** `docs/DESIGN.md` and `docs/README.md`
  described the `Shared.GameLogic` consumer as "a Unity 2022+ project". The client
  repo is Unity 6 (6000.3.9f1), so the open-ended floor invited integration advice
  aimed at an editor nobody runs. Both now say Unity 6. No code or constraint
  changed — `Shared.GameLogic` still targets standard .NET 10 with zero Unity
  dependencies.

### Fixed
- **`METRICS_ADDR=off` killed the server at startup.** The value the Go gateway
  documents as its off-switch reached `int.Parse` and took the process down with

  ```
  Unhandled exception. System.FormatException: The input string 'off' was not in a correct format.
     at GameServer.Observability.MetricsEndpoint.ParseAddr(String)
  ```

  A config value that reads like "turn this off" must not be a way to stop a game
  server from booting.
  - `off`, `none` and `disabled` (any case, surrounding whitespace ignored) now
    disable the endpoint, matching the gateway's `resolveMetricsAddr` vocabulary
    so one `METRICS_ADDR` means the same thing to both binaries.
  - An address that parses as none of those disables the endpoint and logs an
    **error**, rather than throwing. That matches how a failed *bind* is already
    handled a few lines further down: a mistyped metrics address costs metrics,
    not the game server. Logged loudly so the typo stays visible.
  - Found while building a probe container for the Kerberos fix below, not by a
    report — nothing in the deployed configs sets `off` today.
- **Every boot logged a Kerberos library error it could never use.** The server
  printed, outside the logger and immediately before `using postgres player store`:

  ```
  Cannot load library libgssapi_krb5.so.2
  Error: Error loading shared library libgssapi_krb5.so.2: No such file or directory
  ```

  Npgsql 10 defaults `GSS Encryption Mode` to `Prefer`, so every connect opens by
  attempting a Kerberos handshake. The runtime image is `runtime-deps:10.0-alpine`
  with no krb5 library, and the game DB authenticates with a password, so the
  attempt could only ever fail and fall back — after writing a genuine `[error]`
  line into the log summary of an otherwise healthy server.
  - `PostgresPlayerStore.BuildConnectionString` now sets `GSS Encryption Mode` to
    `Disable`, rather than shipping a Kerberos stack to satisfy a probe for a
    feature nobody uses.
  - **Only `Prefer` is rewritten.** `Require` and `Disable` are deliberate operator
    choices and pass through untouched — a `Require` on a deployment that does have
    Kerberos must still fail loudly instead of being quietly downgraded.
  - The "did the caller set this?" check is a value comparison, not
    `builder.ContainsKey`: Npgsql's connection-string builder answers `true` for
    every keyword it knows, set or not, which makes `ContainsKey` useless here.
  - Verified A/B on the real image against the deployed Postgres: the previously
    deployed image emits the two lines, an image built from this commit emits none,
    with both reaching `using postgres player store` and a live listener.
- **Shutdown could live-lock a thread and hold the process open forever.**
  `Connection.Close()` cancels the connection's `CancellationTokenSource`, and
  cancellation resumes everything parked on that token **inline, on the cancelling
  thread**. Since the heartbeat loop landed (`817c6ac`) that produced this stack:

  ```
  ShutdownAsync -> ConnectionManager.CloseAll -> Connection.Close -> _cts.Cancel()
    -> HeartbeatLoopAsync resumes inline
      -> HandleConnectionAsync runs its finally
        -> Connection.Dispose() -> spin until _closeState == StateClosed
  ```

  The `Close()` that writes `StateClosed` is a frame *further down that same
  stack*, so `Dispose()`'s spin blocked the very call it was waiting for. A
  thread burning a core forever, and a process that never exits.
  - `Close()` now records the managed thread id performing the teardown.
    `Dispose()` recognises a re-entry on that thread, defers the token-source
    disposal back to the in-flight `Close()` and returns instead of spinning.
    `Close()` frees it in its `finally`, once every use of `_cts` has returned.
  - Cross-thread behaviour is unchanged: a `Dispose()` on a *different* thread
    still spins until the close completes, which is what stops it freeing the
    token source out from under a concurrent `Close()`.
  - **How it showed up**: not as a failing test. Every test passed — the .NET
    test host then refused to exit, and CI ran to its 6-hour job timeout three
    runs in a row. `--blame-hang` named the last test to run, which was a
    bystander. The hang dump named the real thing.
  - Verified by the suite now exiting: two consecutive full runs finish in ~45s
    (409 passed, 9 skipped) where the same suite previously hung indefinitely
    after the last test completed.

### Changed
- **Test process helpers now honour the timeouts they declare.** `TestDocker`,
  `EphemeralPostgres` and `KcpInteropTests` each ran a child process with
  `StandardOutput.ReadToEnd()` *before* `WaitForExit(timeout)`. That read only
  returns when the child closes the pipe, so the timeout below it was unreachable
  — a child that never exits parked the caller forever, and a child that filled
  the 64 KiB stderr buffer deadlocked against a caller blocked on stdout. Both
  pipes are now read concurrently and the declared timeout is actually enforced.
  (Side effect worth knowing: the Postgres fixture works on more machines now, so
  local runs report ~9 skipped instead of ~28.)

### Added
- **Graceful drain notification on shutdown.** On SIGTERM, the server now sends
  `MsgDisconnect(reason="server_shutdown")` to all connected clients before
  closing connections. A 2s grace period lets TCP drain the send buffer so
  clients receive the notification and can reconnect to another server instead
  of timing out. Adds `WireProtocol.NewEnvelope` for `DisconnectMessage` (with
  reason) and the corresponding JSON serializer in `WireJson`
- **JTI replay protection.** `JtiTracker` rejects consumed join-token JTIs for
  60 seconds (2x the 30s token TTL). A replayed token returns "Token already used".
- **5-second clock skew tolerance.** `JwtValidator` now accepts tokens up to 5
  seconds past their `exp`. Constant: `JwtValidator.ClockSkewSeconds`.

### Changed
- **`JOIN_TOKEN_SECRET` is now mandatory (fatal if unset).** `Program.cs` exits
  with code 2 when the env var is empty. `EffectiveJoinTokenSecret` (fallback to
  `JWT_SECRET`) has been removed from `ServerOptions`.
- **Mandatory server ID check.** The game server now rejects join tokens with an
  empty `sid` claim or a `sid` that does not match `ServerId`. The previous
  double-empty bypass has been removed.
- **Map transfer handler (MsgTransferMap).** A connected player can request
  transfer to a different map. The server validates the target map, saves state
  via `AsyncSaver.SavePlayerAsync`, responds with `TransferMapResponse`, removes
  the entity (no reconnect hold), and closes the connection. The client then
  follows the existing `MsgEnterWorld` flow with the gateway.
- JSON codec for `TransferMapRequest` / `TransferMapResponse` (write + read),
  `NewEnvelope` overloads, and `GetPayload` cases for both types.
- xUnit tests: `TransferMapTests` (3 cases: success, same-map rejection,
  empty-map rejection) and `WireProtocolTests` round-trip tests for transfer
  messages.
- **Heartbeat loop (MsgPing/MsgPong) on player connections.** Each accepted
  connection sends MsgPing every 10 s after join. If no MsgPong is received
  within 30 s the connection is closed. Incoming MsgPing from a client is
  answered with a MsgPong echoing the sender's timestamp plus the server's
  wall clock. Heartbeat runs as a third task alongside read/write loops.

- **MsgKick support.** `WireProtocol.NewEnvelope` overload for `KickMessage`;
  `JsonWriter.Write(KickMessage)` and `JsonReader.ReadKickMessage` for JSON
  encoding; Protobuf encoding via generated `Wire.cs`.

### Fixed
- **`ObjectDisposedException` out of `ShutdownAsync` when `Close()` raced
  `Dispose()`.** Under Agones that means terminate throws instead of draining.

  `Close()` guarded itself with a single flag and `Dispose()` used that guard as
  a barrier. It is not one: the early return means "another thread STARTED
  closing", never "another thread FINISHED closing". So `Dispose()` could free
  the `CancellationTokenSource` while the other thread sat between its CAS and
  its `Cancel()`.

  Replaced with a three-state lifecycle (open → closing → closed); `Dispose()`
  waits for *closed* before disposing the CTS. A spin rather than a lock because
  `CancellationTokenSource.Cancel` runs registered callbacks inline and a lock
  across arbitrary callback code invites a deadlock. The state transition to
  *closed* is in a `finally`, so a throwing callback cannot strand it and spin
  `Dispose()` forever.

  **`KcpSession` had the identical shape and was also broken** — verified by
  reproducing the same exception against the unfixed file. Fixed at the same
  time rather than waiting for a KCP deployment to find it.

  This is the third appearance of one pattern: the 2026-08-06 blocker
  (`GameServerHost._cts?.Cancel()`, where `?.` guarded null but not disposed) was
  fixed at the one call site that threw, and the pattern was not swept. All six
  `CancellationTokenSource` sites in the module have now been audited — see the
  PR for the per-site verdict.

### Changed
- `MetricsEndpoint.DisposeAsync` is now idempotent. Single-owner today, so this
  is hardening rather than a fix, but an unguarded Cancel-then-Dispose is the
  exact shape that has now thrown twice.

### Added
- **`gameserver_resyncs_total`** (counter, `map_id`) — keyframes requested by a
  client via `MsgResync`. Expected value is approximately zero.

  This is the only field-visible signal that entity-id interning has gone wrong.
  A client sends `MsgResync` only when it cannot reconstruct state from the delta
  stream, and the likeliest cause is a snapshot referencing an entity handle it
  has no binding for — the two ends disagreeing about the interning table.
  Interning is backward compatible by construction and by test, but had no way to
  be observed failing in production; now it does.

  Counts client-initiated resyncs **only**, never the periodic keyframe. Folding
  the routine one in would bury the signal under a constant background rate.
  `docs/METRICS.md` says what a rising rate means and what it invalidates.

  No gateway-side equivalent exists, deliberately: `MsgResync` goes client to
  game server directly (ADR-3), so a gateway counter would always read zero —
  worse than absent, because a permanently-zero series looks healthy.

### Added
- **Entity-id interning**, gated on the connection's encoding. `SnapshotDeltaState`
  keeps a per-connection handle table reset at every keyframe, writes the id only
  on the message that introduces a handle, and never reuses a handle within an
  interval — reuse would let a client that missed a despawn attribute an update
  to the wrong entity, which is wrong state rather than absent state.

  `Encode` takes `intern:`; `TickLoop` passes `conn.Encoding == WireEncoding.Proto`.
  JSON has no handle field, so interning there would emit entities with an empty
  id and silently break every pre-interning client.

### Added
- **`GameServer/Net/EntityTypes.cs`** — maps the simulation's string entity types
  to the wire enum and back, the C# mirror of Go's `entityTypeToPB`. Unrecognised
  names travel in `EntitySnapshot.TypeName` instead of being dropped, so a new
  entity kind cannot silently break an older client.

### Changed
- The snapshot encoders set the entity type through `EntityTypes.SetType`, which
  writes the enum when the name is known (2 bytes) and the string only when it is
  not. The JSON codec still emits and parses the string form, so the legacy wire
  is byte-identical.

### Changed
- **The generated `wire.proto` types are now the server's only message classes.**
  The hand-written C# mirrors of the Go structs are deleted, which removes exactly
  the two-definitions drift `wire.proto` exists to prevent. They are imported as
  explicit global `Using` aliases so `RpgMmo.Wire.V1.Envelope` (the protobuf
  message) never collides with `GameServer.Net.Envelope` (the framing envelope
  that carries the encoding metadata).
- `Connection` latches the encoding of the client's first frame and every reply
  uses it, so a single binary serves JSON and Protobuf clients side by side and
  the server never chooses an encoding of its own.
- The JSON path no longer round-trips its own freshly serialized payload through
  `JsonDocument.Parse` just to nest it inside the envelope — pure waste that sat
  on the per-tick snapshot path.
- `SnapshotMessage.Removed` is a protobuf `RepeatedField`, so it is now empty
  rather than `null` when there are no removals. The JSON on the wire is
  unchanged: the field is still omitted when empty.

### Added
- Legacy JSON stays fully supported through a hand-written
  `Utf8JsonWriter`/`Utf8JsonReader` codec (`GameServer/Net/WireJson.cs`) that
  reproduces Go's `omitempty` rules byte for byte. Protobuf's own `JsonFormatter`
  was evaluated and rejected: it emits camelCase and drives descriptor
  reflection, so it matches neither this wire format nor NativeAOT.
- `Google.Protobuf` 3.29.3. `dotnet publish -c Release` with `PublishAot`
  succeeds with **zero trim/AOT warnings** — the generated serializers are used,
  not the reflection-based ones.

### Fixed
- **`DecodeBody` half-parsed garbage as a typeless envelope.** A body beginning
  `0x12` is valid Protobuf (field 2, length-delimited) and parsed cleanly with
  the type left at 0, so arbitrary bytes became a well-formed envelope with no
  error. Type 0 is now rejected on decode and at construction, and both decoders
  fail closed. Pinned by a 1..255 sweep of the prefix invariant rather than by a
  comment.
- **Replies fell back to legacy JSON after the join handshake.** The handshake
  runs on a throwaway `Connection` and the session `Connection` was then
  constructed fresh over the same socket, dropping the encoding the client had
  already demonstrated. The handshake now hands its latched encoding to the
  session connection. Caught by the new mixed-encoding integration test.
- **Entities leaked when a join was aborted.** `gameserver_players_online` returned to
  0 while `gameserver_entities` stayed at its peak indefinitely — 200 entities with 0
  players, still there minutes later, reproduced below.

  The hold mechanism was not at fault and the gauge was not lying. `AddEntity` has
  exactly one call site (the join path) and `RemoveEntity` only ever runs from the
  reconnect-hold task, so an entity whose hold is never *scheduled* is unreachable
  forever. `OnPlayerDisconnected` was called on the happy path only, at the end of the
  `try`. Any throw after the entity was attached — most easily the `WriteOneAsync` that
  sends `JoinTokenResp`, against a client that gave up during the handshake — skipped
  it entirely.

  The asymmetry in the symptom is what identified the path: `players_online` is an
  independent counter incremented *after* that write, so an abort before it leaves the
  player count correct and only the entity count wrong. That is exactly what was
  observed.

  Teardown now runs from a `finally` block, guarded by whether the entity was actually
  attached. A second flag tracks whether `PlayerJoined()` was recorded, so an aborted
  join cannot decrement a counter it never incremented and corrupt the count for
  players who really are online.

  Also in the same path, all reachable from an aborted or racing join:
  - A superseded hold's `CancellationTokenSource` was neither cancelled nor disposed,
    leaving a live timer for a removal the newer hold already owns.
  - The expiry task claimed its removal non-atomically. It now uses
    `TryRemove(KeyValuePair)`, which only succeeds while *its* hold is still registered,
    and additionally refuses to remove an entity that has a live connection — a
    reconnect during the pre-removal save must not have its entity deleted underneath
    it.
  - An unexpected exception in the expiry task was swallowed, silently leaking the
    entity it was responsible for. It now logs and removes anyway.
  - `holdCts` is disposed on every path.

  `GameServerHost.EntityCount` / `PendingHolds` are exposed so tests assert the number
  an operator sees rather than a parallel count that could agree while the gauge lies.

- **Keyframe stampede: per-connection keyframe counters are now staggered.** Every
  connection started its counter at zero, so clients that joined on the same tick
  keyframed on the same tick afterwards, forever, serializing full state for the whole
  cohort at once.

  `SnapshotDeltaState` takes a phase derived from the user id (FNV-1a, not
  `string.GetHashCode()`, which is randomized per process). Deterministic on purpose:
  a random offset would spread load equally well but make a replay of the same session
  produce different frames — the same reasoning that puts cooldowns on tick counts
  rather than wall clock.

  The phase is applied **once**, right after the join keyframe, shortening a single
  cycle. A permanent offset would shorten this client's cycle forever and hand it more
  keyframes, and more bandwidth, than everyone else. The parameterless constructor is
  unstaggered, so existing callers are unaffected.

  Note: no end-to-end latency improvement is claimed — see the PR. The dev box's
  run-to-run variance swamps the effect; the unit tests prove the keyframes are spread.

### Added
- **KCP transport for the gameplay hop (`--transport kcp` / `GAMESERVER_TRANSPORT`).**
  Until now this flag only selected what got *advertised*: the C# server had no KCP
  and always bound TCP, so a "KCP deployment" was half a deployment — the Go side
  shipped KCP for the client→gateway hop while the gameplay hop stayed TCP. The
  server now really listens with KCP over UDP, wire-compatible with
  `backend/shared/transport` (`github.com/xtaci/kcp-go/v5`).
  - `GameServer/Net/Transport/` — a port of kcp-go's protocol subset: the ARQ
    (`Kcp.cs`), kcp-go's crypt framing (`KcpCrypto.cs`), the UDP listener with
    per-endpoint session demultiplexing (`KcpListener.cs`, `KcpSession.cs`), and a
    `Stream` adapter (`KcpStream.cs`) so the length-prefixed JSON codec rides on
    top unchanged. kcp2k (Mirror's C# KCP) was evaluated and rejected: its
    handshake/cookie layer is not on the wire kcp-go speaks. Rationale and the
    interop evidence: `docs/DESIGN.md`, 2026-08-07.
  - Tuning matches the Go constants exactly (nodelay 1, interval 10ms, resend 2,
    congestion control off, 128/128 windows, MTU 1350, stream mode, FEC off).
  - `Connection` and `GameServerHost` now take an `ITransportConnection` /
    `ITransportListener` instead of `TcpClient` / `TcpListener`. TCP remains the
    default and its behaviour is unchanged; the `Connection(string, TcpClient,
    ILogger)` constructor is kept.
  - `interop/kcpprobe` — a Go client harness that dials through
    `backend/shared/transport` and completes a real join, so interoperability is
    asserted against the actual kcp-go implementation rather than a C#-to-C#
    loopback. Interop tests skip when no Go toolchain is present.

### Fixed
- **Cross-map position bleed on join.** `player_states` holds one row per player,
  overwritten by whichever server hosts them, and the join path restored its
  `x`/`y` unconditionally. A player who last stood at (480, 12) on `map_02` and
  then joined `map_01` was recreated at (480, 12) *on `map_01`* — a different
  place entirely. The row never converged either: each join wrote back the stale
  base plus whatever they walked, so the drift compounded.

  Placement now goes through `PlayerSpawn.Resolve`, which reuses saved
  coordinates only when the row's `map_id` matches the map being joined and
  otherwise places the player at that map's spawn point. HP and max HP carry
  across unchanged — they belong to the character, not to the ground under it.
  An empty `map_id` counts as a mismatch rather than a wildcard, because the
  column defaults to `''` and such a row has unknown provenance. The row
  converges on the next save with no extra write, since `AsyncSaver` already
  uses the hosting server's own `MapId`.

  Rationale and the full decision table: `docs/DESIGN.md` — "Position is
  map-scoped; carried stats are not". Policy is a pure function rather than
  inline join-handler code, so every branch is testable without a database, a
  socket or a running server.

  Covered by `PlayerSpawnTests` (policy) and `MapIdReloadIntegrationTests`
  (real PostgreSQL + real TCP join handshake, `[SkippableFact]` per the
  dependency-gating convention). Three of the four integration tests fail
  against the pre-fix join path — `Expected: 0 … Actual: 137.5` — so they
  pin the regression rather than decorating it.

  Not fixed here: `player_states` has no `dead` column, so a player persisted
  at `hp = 0` reloads with `Hp = 0` and `Dead = false`. That needs respawn rules
  and a schema change; this change preserves the existing HP behaviour exactly.
- The realtime transport published into the registry is now what the server
  actually listens with, so `EnterWorldResponse.Transport` tells clients the truth.
  It was previously whatever `--transport` said, regardless of the TCP listener
  underneath — a client that honoured the field would have dialled KCP at a TCP
  socket and simply hung.
- **The last three soft skips in the test suite now report as real skips.** Tests
  gated on an external dependency used to `Console.WriteLine("[SKIP] ...")` and
  `return`, which xUnit records as **PASSED** — so a run without the dependency
  reported the same totals as a full run and absence of coverage was
  indistinguishable from coverage. The postgres/redis fixtures were converted to
  `Skip.IfNot` earlier; these three were missed:
  - `MigratorTests.EmbeddedMigrations_MatchDeployCopies` and
    `MigratorTests.InitGamestateSql_MatchesFirstMigration` — gated on the deploy
    SQL being reachable in the repo tree; now `[SkippableFact]` + `Skip.If`.
  - `PostgresPlayerStoreTests.Save_AfterDatabaseGoesAway_SurfacesErrorAndIncrementsMetric`
    — its *dedicated* throwaway container (the one it kills mid-test) could fail to
    start after the shared-fixture gate had already passed, silently voiding the
    test; now `Skip.If`.
  No assertion was weakened and nothing skips unconditionally. Verified both
  directions: docker up → `Passed: 287, Skipped: 0`; docker off `PATH` →
  `Passed: 261, Skipped: 26`.
- Test convention documented in `CLAUDE.md` (§ Testing) so the soft-skip pattern is
  not reintroduced: dependency-gated tests must skip, never silently pass.

### Security
- **KCP traffic can be encrypted with the same pre-shared key as the Go side
  (`TRANSPORT_KEY`).** AES-256 is applied per datagram below the ARQ, so the join
  token and every snapshot are covered. Key derivation matches
  `shared/transport/crypto.go`: 64 hex characters verbatim, anything else stretched
  with HKDF-SHA256 under the info string `rpg-mmo/transport/kcp/aes-256` — asserted
  against the real Go implementation, because a silent derivation drift would look
  exactly like a network fault.
  - There is no negotiation and no downgrade: a peer without the key produces
    datagrams that fail the checksum and are dropped, so "encrypted server +
    plaintext client" fails closed rather than falling back to cleartext.
  - A KCP listener with no key logs a start-up WARNING mirroring the Go wording.
    `TRANSPORT_KEY` set with `--transport tcp` is ignored and warned about — TCP has
    no packet encryption here.
  - Scope, and what is still *not* covered end to end (the client↔gateway hop is a
    separate setting; a PSK gives no forward secrecy and no protection from a peer
    that holds the key): `docs/DESIGN.md`, 2026-08-07.

- **Join tokens are verified with `JOIN_TOKEN_SECRET`, not `JWT_SECRET`.** The join
  secret is distributed to every game-server pod; the Nakama auth secret is not.
  Sharing them meant one compromised pod could mint auth tokens for any user. This
  is the C# half of the split already merged on the Go side — until now, enabling
  `JOIN_TOKEN_SECRET` on the gateway alone would have broken **every** join, because
  this server only knew `JWT_SECRET`.
  - New config: `--join-token-secret` / `JOIN_TOKEN_SECRET`. Unset falls back to
    `JWT_SECRET` (pre-split behaviour) and logs the same start-up warning the
    gateway logs, so the two halves cannot silently drift. The fallback lives in
    `ServerOptions.EffectiveJoinTokenSecret`, mirroring Go's
    `config.Config.EffectiveJoinTokenSecret`.
  - `JwtKeyring` (`GameServer/Server/JwtKeyring.cs`) — secret rotation. Both
    secrets accept a comma-separated `"current,previous"` list: the gateway signs
    with the first entry, every entry verifies here, so a rotation drains the old
    population over the join-token TTL instead of logging everyone out. Port of
    Go's `shared/jwt.Keyring`, including whitespace trimming, dropping empty
    entries, failing **closed** on an empty keyring, and short-circuiting on an
    expired token instead of retrying the remaining keys.
  - `JwtValidator.Verify` gained a `VerifyStatus` overload (Ok / Invalid /
    BadSignature / Expired) so the keyring can tell "wrong key, try the next" from
    "right key, dead token" — the distinction the Go short-circuit depends on. The
    existing two-argument overload is unchanged.
  - Verified against the real Go gateway on high ports: matching secrets → join
    accepted; deliberately mismatched secrets → join rejected; gateway signing with
    the rotated key against a `"previous,current"` keyring → join accepted.

### Added
- **Server self-registration and heartbeat (`GameServer/Registry/`).** The server now
  publishes its own entry into the Redis registry the Go gateway reads, refreshes it
  every 5s against a 15s TTL, updates `player_count` on join/leave, and deregisters on
  graceful shutdown. Wire-compatible with `shared/storage/redisstore/registry.go` —
  same keys (`servers:id:{id}` hash + `servers:map:{map}` set index), same field
  names, same `constants.ServerHeartbeatTTL`. **No gateway change was needed**;
  verified end to end with the real smoke test.
  - `RedisServerRegistry` — StackExchange.Redis implementation. `UpdatePlayerCount`
    uses the same Lua `EXISTS`-guard as the Go side, so a late writer cannot
    resurrect an expired entry as a TTL-less immortal one.
  - `RegistrationService` — **every heartbeat is also a repair.** When the entry is
    missing (Redis wiped, failover onto an empty replica, TTL lapsed during an
    outage) the next heartbeat re-registers it rather than just logging. That is what
    makes a Redis outage self-heal in one heartbeat interval instead of requiring a
    human to run a script. Registry failures never touch gameplay: every call is
    wrapped and retried, and the connection uses `AbortOnConnectFail=false` so the
    server boots and keeps serving even with Redis down.
  - New config: `--redis`/`REDIS_ADDR`, `--redis-password`/`REDIS_PASSWORD`,
    `--transport`/`GAMESERVER_TRANSPORT`, and `--public-addr`/`GAMESERVER_PUBLIC_ADDR`
    — the address advertised to CLIENTS, which is **not** the listen address when a
    container maps ports (listens `:9000`, published `:9200`). Falls back to the
    listen address, which is correct in host mode.
  - Replaces `scripts/register-gameserver.sh` (deleted), which wrote the entry once at
    deploy time with a 3600s TTL and nothing to refresh it. Closes G1 and G2 in
    `backend/deploy/docs/DISASTER-RECOVERY.md`.
  - `StackExchange.Redis` 3.1.11 added. NativeAOT publish verified clean (zero IL trim
    warnings) and the published binary exercised against a real Redis.
- Registry test suite against a **real Redis** in a throwaway container
  (`GameServer.Tests/Registry/`): exact hash/index shape the gateway reads, TTL
  re-arming, real expiry, deregistration, the player-count resurrection guard, and
  two self-healing tests — a wiped key repaired by the next heartbeat, and a full
  container stop/start proving the service survives an outage and re-registers.
- `GameServer.Tests/Infrastructure/TestDocker.cs` — docker plumbing shared by the
  postgres and redis fixtures instead of duplicated.
- `GameServer.Tests/Observability/MetricsEndpointTests.cs` — starts the real endpoint
  and scrapes it over HTTP: wildcard (`:port`, `0.0.0.0:port`, `*:port`) and named
  (`localhost:port`) binds both serve `/healthz` and `/metrics`, empty address
  disables, plus a `ParseAddr` normalization table. The three wildcard cases fail with
  `Assert.NotNull() Failure: Value is null` against the unfixed code. The wildcard
  cases scrape whichever authority actually got bound: on Windows the `+` prefix needs
  an admin URL ACL, so `TryStart` falls back to `localhost` and `HttpListener` answers
  `400` to a `127.0.0.1` Host header that matches no registered prefix. On Linux — CI
  and the production target — the test additionally asserts the bind really is `+`, so
  the fallback can never quietly become the normal path there.
- `InternalsVisibleTo` for `GameServer.Tests` so tests can assert on internal helpers
  without widening the public API.
- **Delta snapshots.** Each connection now receives a full keyframe on join, on
  `MsgResync` (type 10) request, and every `--keyframe-interval` snapshots (default
  30 ≈ 2s at 15Hz); every other snapshot carries only entities whose visible state
  changed plus an explicit `removed[]` despawn list. Measured on 1 moving player +
  8 stationary mobs over 100 ticks: **592.2 → 126.6 bytes/tick/client (−78.6%)**.
  New `SnapshotDeltaState` (per `Connection`) holds the last-sent state; its scratch
  collections are reused across ticks and the entity list is allocated lazily, so an
  unchanged tick allocates only the message itself. `--keyframe-interval 0` disables
  delta encoding entirely (full snapshot every tick, the pre-delta wire shape).
- **Input acknowledgement on the wire.** `SnapshotMessage.ack_tick` carries the
  newest input tick accepted for the receiving player's own entity — the anchor a
  predicting client rewinds to. `EntityState.LastInputTick` was already tracked but
  never serialized, which made client-side reconciliation impossible.
- `Shared.GameLogic.Systems.SnapshotMerger` — the normative client-side merge of the
  keyframe/delta stream, shared with the Unity client (Go mirror:
  `messages.SnapshotState`).
- `MsgType.Resync` (10) — client asks for a full keyframe on the next tick.
- `--keyframe-interval` / `GAMESERVER_KEYFRAME_INTERVAL`.
- `docs/API.md` — precise wire reference for the Unity client: framing, every
  message, the delta/keyframe semantics, the normative merge algorithm and the
  reconciliation procedure.

### Changed
- **Docker-dependent tests now report a REAL xUnit skip instead of passing silently.**
  `PostgresFixture.SkipIfUnavailable` returned early and xUnit recorded the test as
  PASSED, so a machine without docker reported exactly the same totals as a full run —
  absence of coverage was indistinguishable from coverage, and per-test duration was
  the only honest signal. `SkipUnlessAvailable` now uses `Skip.IfNot`
  (`Xunit.SkippableFact`), and the affected tests are `[SkippableFact]`/
  `[SkippableTheory]`. With docker: `250 passed, 0 skipped`. Without:
  `224 passed, 26 skipped`. The summary can no longer lie.
- **Combat cooldowns are now tick-based, not wall-clock.** `EntityState.CooldownUntilTicks`
  (a `DateTime.Ticks` value) became `CooldownUntilTick` (a `ulong` simulation tick);
  `CombatLogic.ValidateAttack` and `ValidationLogic.ValidateInput` take the current
  tick instead of `nowTicks`. Length comes from `GameConstants.AttackCooldownTicks(tickRate)`
  = `ceil(500ms × tickRate / 1000)` = 8 ticks (533ms) at 15Hz — rounded up so the
  cooldown is never shorter than the wall-clock one it replaced. The simulation now
  has a single clock, so replaying an input sequence always yields the same outcome;
  a wall-clock gate could not guarantee that, which blocked both client prediction
  and server-side replay of disputed sequences.
  **Breaking for in-flight callers:** `InputHandler.ProcessInput`/`ProcessInputLocked`
  take a `currentTick` parameter before `applyMovement`.
- `SnapshotData` (Unity-facing mirror) gained `ack_tick`, `full` and `removed`.

### Fixed
- **SIGTERM never shut the server down gracefully.** Termination was wired through
  `AppDomain.CurrentDomain.ProcessExit`, which cancels the token but does **not** wait
  for `Main` to unwind — the runtime terminates the process while shutdown is still in
  flight. So on SIGTERM the final save never ran (losing up to `SaveInterval` = 30s of
  player position/HP) and connections were never drained. Only SIGINT (Ctrl-C, via
  `Console.CancelKeyPress`) shut down properly — the one signal production never
  sends, since Docker, Kubernetes and an Agones drain all send SIGTERM. Both signals
  now go through `PosixSignalRegistration` with `Cancel = true`, which suppresses the
  runtime's terminate-now behaviour so shutdown actually completes. Found while
  verifying registry deregistration, which was silently not happening for the same
  reason.
- **The metrics/health endpoint never started on Linux with a wildcard address.**
  `METRICS_ADDR=:9101` (the default, and the deployed value) becomes the HttpListener
  prefix `http://+:9101/`. OpenTelemetry builds its own prefix as
  `new UriBuilder("http", Host, Port).Uri`, and `UriBuilder` rejects `+`/`*` with
  `UriFormatException: Invalid URI: The hostname could not be parsed`, thrown inside
  the `PrometheusHttpListener` constructor — so `/metrics` **and** `/healthz` silently
  failed to bind on every Linux deployment. Windows masked it by falling back to
  `localhost`. The exporter is now given a `UriBuilder`-safe placeholder host, and the
  real wildcard prefix is installed on the listener through `ConfigureHttpListener`,
  which runs before `Start()`. `backend/deploy` can now drop its
  `GAMESERVER_METRICS_ADDR=gameserver-dotnet:9101` workaround and go back to `:9101`
  (owner: agent-devops).
  Found by the E2E integration suite the first time it was actually executed.
- **`GameServerHost.ShutdownAsync` is now idempotent and concurrency-safe.** It is
  called from two places on essentially every termination: `RunAsync` invokes it at
  its tail when the run token is cancelled, and the process owner (SIGTERM handler,
  Agones drain, a test harness) invokes it directly. Both racers walked the entity
  hold table with `foreach (var kvp in _holds)`, so one could call `Cancel()` on a
  `CancellationTokenSource` the other had already `Dispose()`d — a pod that should
  have drained cleanly threw `ObjectDisposedException` out of `RunAsync` instead.
  This surfaced as an intermittent `PlayerPosition_SurvivesServerRestart` failure
  (~2 runs in 3) but the defect was in the server, not the test. The first caller now
  wins an `Interlocked.Exchange` and performs the teardown; every other caller awaits
  that same teardown and observes the same outcome, so "shutdown returned" always
  means "the final save finished". Holds are drained by `TryRemove` so each CTS has
  exactly one owner (the reconnect path races for the same entries), and the linked
  `CancellationTokenSource` is disposed only in `DisposeAsync`, once the run loop is
  guaranteed done with it.
- Player state is now persisted when a reconnect hold expires, before the entity is
  removed from the world. Previously `OnPlayerDisconnected` removed the entity
  without saving, so once it left the world the periodic `AsyncSaver` sweep could no
  longer see it and everything the player did since the last 30s tick was discarded.
  New `AsyncSaver.SavePlayerAsync(userId)` saves a single entity by id.
  See `backend/docs/ARCHITECTURE-DECISIONS.md`, ADR-6.
- Removed a dead conditional that selected `NoopAgonesSdk` in **both** branches of
  the `--agones` / `AGONES_ENABLED` flag. The flag never had any effect; it now
  logs a warning saying so, instead of implying that Agones health reporting works.
  No real Agones SDK client exists for the C# server yet (ADR-6 follow-up).

### Added
- `GameServer.Persistence.Migrator` — numbered, checksummed, transactional schema
  migrations. Scripts live in `GameServer/Persistence/Migrations/NNN_*.sql` and are
  embedded as assembly resources (read via `GetManifestResourceStream`, which is
  NativeAOT-safe), so the binary carries its own schema history.
  - Each pending script commits in its own transaction together with its
    `schema_migrations` row, so a failing migration leaves no partial schema and
    no version record and can simply be fixed and re-run.
  - Checksums of already-applied migrations are verified on every run; editing a
    shipped migration fails loudly with `MigrationDriftException`. Checksums cover
    statements, not comments, so rewording a comment is safe.
  - Concurrent runners are serialised by a PostgreSQL advisory lock — a whole
    fleet can boot at once. A database ahead of the binary warns instead of
    failing, so rollbacks still start.
- `--migrate-only` / `GAMESERVER_MIGRATE_ONLY=true` — apply pending migrations and
  exit without listening (exit 0 applied/current, 1 failure, 2 no DSN). CD uses it
  to migrate at a deterministic point before restarting servers.
- `001_init.sql` — the existing `player_states` schema as the first migration.
  Ops copies live in `backend/deploy/db/migrations/gamestate/`; tests assert the
  embedded scripts, the ops copies and `db/init-gamestate.sql` all agree.

### Changed
- `PostgresPlayerStore.MigrateAsync` now runs the migration set instead of a single
  hardcoded `CREATE TABLE IF NOT EXISTS` block, and returns a `MigrationResult`.
  The `SchemaSql` constant is gone — schema lives in migration files now.

- `GameServer.Persistence.PostgresPlayerStore` — PostgreSQL-backed `IPlayerStore`
  restoring the player-state persistence that was lost in the Go -> C# migration
  (ported from the now-orphaned Go `shared/storage/pgstore`). Saves are upserts on
  `user_id` refreshing `updated_at`; loading a missing player returns `null`,
  matching `MemoryPlayerStore`. Pooling via `NpgsqlDataSource`, explicit timeout on
  every command, and idempotent schema migration on boot mirroring
  `backend/deploy/db/init-gamestate.sql` (a test asserts the two stay in sync)
- `--game-db-url` / `GAME_DB_URL` selects the postgres store; unset keeps the
  in-memory store. The active store is logged at startup and DSN passwords are
  masked in every log line. A configured-but-unreachable database is fatal at boot
  (exit 1) rather than a silent degrade to memory
- `Npgsql` 10.0.3 dependency — used through raw commands and explicitly typed
  parameters only, keeping the NativeAOT publish reflection-free
- Persistence tests run against a real PostgreSQL in an ephemeral
  `postgres:16.4-alpine` container on a random free port, and skip cleanly when
  docker is unavailable. Coverage: save/load roundtrip, upsert overwrite,
  missing-load semantics, delete, repeated migration, unreachable-database
  failure, save-after-database-loss surfacing an error and incrementing
  `gameserver_player_saves_total{status="error"}`, DSN parsing/masking, and an
  end-to-end join -> move -> disconnect -> reload-after-restart flow
- `Shared.GameLogic.Systems.MovementSystem` — server-authoritative, deterministic,
  allocation-free movement model shared with the Unity client for prediction:
  `ResolveDirection` (normalize/clamp/reject a raw input vector), `Integrate`
  (`position += direction * speed * dt`, bounds-clamped), `TryMove`,
  `DeltaTimeForTickRate`, `MaxDisplacementPerTick`, `IsDisplacementLegal`
- `MoveResult` enum (`None` / `Accepted` / `Clamped` / `Rejected` / `Blocked`) —
  validation results are returned by value, never thrown
- `Shared.GameLogic.Components.MapBounds` — axis-aligned play area with per-axis
  clamping (`FromSize`, `Default`, `Contains`, `Clamp`). Default 1000x1000 world
  units centered on the origin; configurable via `--map-width` / `--map-height`
  (`GAMESERVER_MAP_WIDTH` / `GAMESERVER_MAP_HEIGHT`) and `ServerOptions.MapBounds`.
  Positions restored from the player store are clamped on join
- `GameConstants`: `MaxInputMagnitude`, `InputDeadzoneSq`, `MaxDeltaTime`,
  `DisplacementTolerance`, `DefaultMapWidth`, `DefaultMapHeight`
- Movement tests: direction matrix, diagonal-vs-cardinal parity, dt scaling across
  tick rates, bounds clamping at all four edges + corners + edge sliding, validator
  accept/clamp/reject/block matrix, determinism, tick-loop integration with scripted
  input sequences and an input-spam anti-cheat regression test
- OpenTelemetry metrics (Meter `rpg.gameserver`) with a Prometheus scrape
  endpoint + `/healthz` on `--metrics-addr` / `METRICS_ADDR` (default `:9101`,
  empty disables). Instruments: tick duration histogram (66 ms budget buckets),
  processed inputs, players online, entities, snapshots sent, player saves by
  status, events published by type. Windows dev falls back to a localhost
  prefix when the wildcard bind needs an URL ACL. See docs/METRICS.md.

### Changed
- **Wire semantics (protocol format unchanged)**: `move_x`/`move_y` in `MsgInput`
  now carry a movement **direction**, not a per-message displacement. The server
  integrates `direction * speed * dt` (`dt = 1 / tickRate`) once per tick. Vectors
  with magnitude > 1 are normalized, so diagonal movement is no longer faster than
  cardinal; magnitude > 1.5, NaN and infinity are dropped and logged at Debug
- `EntityState.Speed` is now **world units per second** instead of a per-tick
  displacement multiplier; `ServerDefaults.DefaultPlayerSpeed` 1.0 → 5.0 u/s
- `TickLoop` coalesces buffered inputs: only the newest input per player per tick
  performs the movement integration (superseded inputs still resolve their attack).
  Closes the speed hack where movement scaled with client packet rate
- `InputHandler` takes the tick rate and map bounds; `ProcessInput` /
  `ProcessInputLocked` gained an `applyMovement` flag (defaults to `true`)
- `ValidationLogic.ValidateInput` audits the input direction via `MovementSystem`
  (timestep-independent) instead of a per-tick distance cap
- Travel distance is now tick-rate independent — tick rate is a smoothness knob,
  not a balance knob
- docs/DESIGN.md: dated "Movement Model" section (rationale, buffering choice,
  validation table, Unity prediction reuse plan); docs/README.md input semantics,
  flags, and Unity DOTS example updated

### Removed
- `Shared.GameLogic.Systems.MovementLogic` (`ApplyMove` / `ValidateMove`) and
  `GameConstants.MaxMovePerTick` — superseded by `MovementSystem`

### Fixed
- JWT claim field names (`user_id`/`server_id` → `sub`/`sid`) to match Go
  gateway wire format — cross-language token validation now works correctly

## [0.1.0] - 2026-08-04

### Added
- Initial C# port of Go game server
- `Shared.GameLogic` library with pure C# game logic (movement, combat, validation, AOI)
  - Designed for sharing between .NET server and Unity DOTS client
  - Zero Unity dependencies — standard .NET 10 class library
- `GameServer` .NET 10 console application
  - Wire protocol compatible with existing Go gateway (4-byte length prefix + JSON)
  - Server-authoritative tick loop at configurable rate (default 15Hz)
  - Thread-safe GameWorld with reader-writer locking
  - Input validation and anti-cheat (speed hack, range, cooldown)
  - Combat system (damage calculation, death handling)
  - AOI-filtered snapshot broadcasting
  - Async batch persistence (in-memory store, PostgreSQL interface ready)
  - Agones SDK interface (NoopSdk for local dev)
  - Event publisher interface for cross-server events
  - HS256 JWT validation (shared secret with gateway)
  - Entity hold on disconnect (30s map / 60s dungeon reconnect window)
  - Graceful shutdown on SIGINT/SIGTERM
- `GameServer.Tests` — comprehensive xUnit test suite
- NativeAOT publish support for minimal container images
- Docker multi-stage build (`deploy/docker/Dockerfile.gameserver-dotnet`)
- GitHub Actions CI pipeline (`ci-dotnet.yml`)
