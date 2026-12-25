# Changelog

All notable changes to the Shared.GameLogic library.

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [0.14.1] - 2026-12-25

### Fixed
- The `sgl-template` customer test suite now replays `custom_fields.json`, so `VectorCoverageTests` passes and the template release asset builds again. No API, golden vector or simulation change; engine contract stays `0.4`.

## [0.14.0] - 2026-12-24

### Added
- Custom-event engine hook (ADR 0004 sections 3 and 4): `EngineHooks/AnalyticsHooks` with
  `Emit(string entityId, string name, in CustomEventData data)` returning
  `AnalyticsEmitResult` (`Accepted`, `NoSink`, `Rejected`, `RateLimited`). `CustomEventData` is
  an allocation-free struct with up to 8 inline slots of key, kind (`CustomEventValueKind`:
  `Integer`, `Number`, `Boolean`, `Token`) and value. `Sink` (delegate `AnalyticsSink`) and
  `EventEnvelopeBytes` are set by the engine at startup; with no sink, on the Unity client and
  in tests, `Emit` returns `NoSink` and does nothing. The customer declares
  `AllowedEventNames` and `AllowedDataKeys` (at most 32 each; the default bodies return empty
  lists). `Validate`, `ValidateDeclarations`, `IsValidName`, `IsValidKey`, `IsValidToken`,
  `IsAllowedName`, `IsAllowedKey` and `DataBytesUpperBound` check the limits (data at most
  512 bytes serialized, whole event at most 1024 bytes) without allocation, and
  `AnalyticsRejectReason` names the failed rule. `Emit` changes no simulation state, so golden
  vectors are unchanged.
- Engine-set reject hook: delegate `AnalyticsRejectSink(string? entityId, string? name,
  AnalyticsRejectReason reason)` and property `AnalyticsHooks.RejectSink` (null on the Unity
  client and in tests). With a sink set, `Emit` calls it once with the reason for each event
  it rejects itself, so the engine can count `not_allowed` and `too_large` drops; it is not
  called on `NoSink`, nor when the event reaches `Sink`, whatever `Sink` returns. A null
  `RejectSink` leaves the result `Rejected`. Allocation-free.
- `AnalyticsRejectReason.EntityInvalid`, appended as the last value (11): `Emit` reports a
  null or empty entity id with it. `Validate` never returns it. Existing values keep their
  numbers.
- The limits (`CustomEventData.MaxSlots`, `AnalyticsHooks.MaxEventNames`, `MaxDataKeys`,
  `MaxNameLength`, `MaxKeyLength`, `MaxTokenLength`, `MaxDataBytes`, `MaxEventBytes`,
  `DefaultEventEnvelopeBytes`) are static get-only properties, not `const`, like every hook
  value under `EngineHooks/`. Names and values are unchanged.

### Changed
- Package version 0.13.0 -> 0.14.0, on top of develop's 0.13.0 (s9-extensibility,
  `CommandHooks`). Before the develop merge the s10 branch used 0.13.0 for this release; that
  number now belongs to develop's 0.13.0 entry below and was never tagged by s10.
- Engine contract 0.3 -> 0.4 (`SglIdentity.EngineContract`, from
  `tools/sgl-template/engine-contract-version`), a MINOR, additive bump: the engine now
  references `AnalyticsHooks`, `CustomEventData` and the related class (a) members on top of
  the 0.3 `CommandHooks` surface. The contract baseline gained 62 signatures (598 -> 660
  against develop's 0.3 baseline), all additions in `Shared.GameLogic.EngineHooks`; no
  develop line was removed or changed.
- `SglIdentity.Id` was regenerated with `tools/sgl-identity/sgl-identity.py --write`.
- The ADR 0004 text names 0.10.0 -> 0.11.0; that is outdated, the release is 0.13.0 -> 0.14.0.

## [0.13.0] - 2026-12-23

### Added
- Customer command hooks (ADR-36). `GameplayOpcodes` gains the reserved customer ranges as
  `const uint` values, appended only: `LastRequest` (99), `LastPush` (999),
  `FirstCustomerRequest` (1000), `LastCustomerRequest` (1999), `FirstCustomerPush` (2000),
  `LastCustomerPush` (2999), and the predicates `IsCustomerRequest` and `IsCustomerPush`. No
  existing opcode number and no `IsKnownRequest`/`IsKnownPush` body changed; the Cuvara push
  range is now documented as 100-999. New `EngineHooks/CommandHooks` (`IsRegistered`,
  `RateClass`, `RateLimit`, `Handle`) with frozen signatures; the defaults register no
  customer command and `Handle` answers `unknown_opcode`. New value types in
  `Gameplay/CustomerCommand/`: `CommandContext` (readonly ref struct), `CommandReply` (ref
  struct over engine-owned response and push buffers; no allocation) and `CommandOutcome`.
  The game server dispatches customer-range requests to `CommandHooks`.
- Golden vector file `GoldenVectors/command_opcodes.json` (new; the existing vector files
  are byte-identical). It pins `GameplayOpcodes.IsCustomerRequest`, `IsCustomerPush`,
  `IsKnownRequest` and `IsKnownPush` at every range boundary (0, 1, 8, 9, 99, 100, 102, 103,
  999, 1000, 1999, 2000, 2999, 3000 and `uint.MaxValue`) and the accept and refuse cases of
  `CommandReply.TryAddPush` (opcode outside 2000-2999, push count cap, exact data room and one
  byte over, empty payload, zero or negative cap, buffer smaller than one header). Replayed by
  the engine tests and by the customer template (`CustomerOpcodeGoldenVectorTests`).
- Custom content fields (ADR-36 decision 4), in `Content/CustomFields/` (namespace
  `Shared.GameLogic.Content`). A content set may declare typed fields (`bool`, `int`, `float`,
  `string`, `enum`, `ref`) on items, abilities, stats and statuses in `custom-fields.json`, and
  entries carry values in a `custom` member. New public types: `CustomFieldTarget`,
  `CustomFieldType`, `CustomFieldTargets`, `CustomJsonKind`, `CustomJsonValue` (a parser-neutral
  JSON tree; SGL still has no JSON dependency), `CustomFieldEntry`, `CustomFieldError` (its
  `ToString()` is the ADR line `<file>: <path>: <code> <message>`), `CustomFieldCodes` (`CF101`
  to `CF106`, `CF201` to `CF205`, `CF301`, the schema file name and the limits),
  `CustomFieldDeclaration`, `CustomFieldHandle` and `CustomFieldTable`.
  `CustomFieldTable.TryCreate` is the one pure, deterministic validator both the server loader
  and the Netcode client reader call: it returns ordered, path-qualified errors, never throws on
  bad content, and skips entry and `ref` checks for targets the caller did not load. The table
  is read through allocation-free `TryGetField`, `TryGetBool`, `TryGetInt`, `TryGetFloat`,
  `TryGetString`, `TryGetEnum`, `TryGetRef` and `HasEnumValue`; an enum value is its name and
  no member returns an ordinal. `ContentDatabase` gains `CustomFields` (never null,
  `CustomFieldTable.Empty` from every existing constructor) and one constructor overload that
  takes the table. `EngineHooks/ContentHooks` gains `ValidateCustomFields`, whose default
  accepts every table. Content that declares no custom fields loads exactly as before.
- Golden vector file `GoldenVectors/custom_fields.json` (new; the existing vector files are
  byte-identical): valid documents using all six types on all four targets with the expected
  value of every lookup (including defaulted and absent values), an enum-identity case, an
  item-only (client) case, and invalid cases covering every code from `CF101` to `CF205` with
  their expected file, JSON path and code.

### Changed
- Engine contract version `0.2` -> `0.3` (MINOR, additive; `tools/sgl-template/engine-contract-version`):
  `CommandHooks`, `CommandContext`, `CommandReply`, `CommandOutcome`, the `GameplayOpcodes`
  customer range members and the custom field types are class (a). The engine now calls them
  (customer command dispatch and the custom field loader), so `contract-baseline.txt`,
  `classification.tsv`, `stub-proof.txt` and the generated section of
  `docs/SGL-ENGINE-CONTRACT.md` were regenerated with the existing tools.
- Package version 0.13.0. The new sources change the SGL content id (`SglIdentity.Id`), which
  was regenerated together with `SglIdentity.Version`.

## [0.12.0] - 2026-12-23

### Added
- Client-side chat filter (ADR-37 decision 6): `Chat/ChatFilter`, `ChatFilterRules`,
  `ChatFilterOutcome` and `ChatWordAction` (namespace `Shared.GameLogic.Chat`), plus the hook
  `EngineHooks/ChatHooks` whose default body delegates to `ChatFilter`. The filter trims,
  caps the length (default 200 UTF-16 code units), and masks or rejects whole-word matches of
  a configurable word list; the default list is empty. It is advisory: the Nakama word list is
  authoritative. The engine does not call it, so the contract baseline has no new line and
  `classification.tsv` has no new rule. Golden vectors are unchanged. `SglIdentity.Id` was
  regenerated.

### Changed
- Package version 0.12.0.

## [0.11.0] - 2026-12-22

### Added
- `SglIdentity.EngineContract`, generated from `tools/sgl-template/engine-contract-version` and
  carried into customer exports so the engine compatibility version is compiled on both sides.

### Changed
- Package version 0.11.0. `SglIdentity.Id` is unchanged by the generated
  `SglIdentity.EngineContract` line.

## [0.10.0] - 2026-12-09

### Added
- Engine hooks in `EngineHooks/` (namespace `Shared.GameLogic.EngineHooks`): `CombatHooks`,
  `StatusHooks`, `TuningHooks` and `ContentHooks`. Each is a public static class whose
  members the engine calls with a frozen signature; the body is customer-replaceable, and
  the default body delegates one-to-one to the existing rule member (`CombatLogic`,
  `AbilityLogic`, `HitboxHistory`, `StatusSet`, `GameConstants`, `ContentValidation`,
  `EconomyLevels`, `MapGeometryValidation`). Values are static properties, never `const`, so
  a replaced body is not baked into compiled callers. The change is additive: no rule member
  changed and golden vectors are unchanged. Nothing calls the hooks yet.

### Changed
- Package version 0.10.0. The new sources change the SGL content id (`SglIdentity.Id`), which
  was regenerated together with `SglIdentity.Version`.

## [0.9.0] - 2026-12-09

### Added
- `SglIdentity` (`SglIdentity.Id`, `SglIdentity.Version`): the content id of these sources,
  `sgl1-sha256:<hex>`. One record per `*.cs` file (path relative to this package root, a NUL
  byte, the sha256 of the file with CRLF turned into LF, a LF), sorted by path bytes; `bin/`,
  `obj/` and `SglIdentity.cs` itself are skipped. Line endings, `.meta` files and build output
  do not change it. The file is generated: run
  `python3 tools/sgl-identity/sgl-identity.py --write` after any `.cs` change and after a
  version bump. `--check` fails when it is stale; the `sgl-identity` workflow checks it.
  Golden vectors are unchanged.

## [0.8.0] - 2026-11-26

### Added (ADR-34 economy gameplay)
- Shop intents `ShopList` (6), `Buy` (7) and `Sell` (8), with `ShopView`, `ShopOffer`,
  `ResourceDelta` and `Balance` messages in the schema and dependency-free codec. Clients
  select vendors, offers and stack instances; the live catalog supplies prices and quantities.
- `ResourcesChanged` (101) pushes changed balances and item rows (quantity zero removes a
  stack); `CatalogVersionChanged` (102) pushes the version and content hash for a refetch.
- Stable errors `insufficient_balance`, `cap_exceeded`, `not_for_sale` and `level_too_low`.
- `VendorPoint` and `ContentValidation.ValidateVendorPoints` validate map vendor ids, unique
  point ids and finite coordinates without requiring the vendor in the current catalog.
- `LevelCurve.LevelFor` derives level from reached thresholds; `EconomyLevels.LevelFor`
  preserves the saved level when no curve is published. No gameplay curve is supplied.

### Added (ADR-34 economy catalog)
- Immutable localized economy catalog definitions for currencies, item presentation and use
  effects, rewards, loot, vendors, offers, level curves and purchase bundles, with catalog
  lookups and exact-mob then wildcard reward selection. Existing item constructors remain
  supported; `ItemDefinition.Name` remains its default-locale display string.
- `ContentValidation.ValidateCatalog` checks Nakama catalog rules (including changeset bounds,
  duplicate resources and cross references) plus existing item rules. JSON size and comparisons
  against the previous published version remain the publisher's responsibility.

## [0.7.0]

### Added (0.7.0, wire protocol 3: ADR-28..30)
- `GameplayErrors.Unavailable` (`unavailable`): the server cannot act on a command right now (no
  character bound, character dead, or the store failed); retryable. Listed in `gameplay.proto`.
- **3D world.** `Vec3`; `World/` (`MapGeometry` with heightfield, static boxes, spawn points,
  portals, `Flat` protocol-2 world, `MapGeometryValidation`); `CharacterMotor` (kinematic
  capsule: gravity, grounded jump, step-up, slope limit, wall slide). Golden vectors
  `motor3d.json`.
- **Skillshot combat.** `ProjectileLogic` (spawn from the authoritative origin, swept sphere
  against geometry, segment-capsule first contact) and `HitboxHistory` (per-tick capsule ring
  buffer, rewind clamped to 200 ms, tick interpolation). Golden vectors `projectile.json`,
  `hitbox_rewind.json`.
- **Extensible state.** `StatDefinition`, `StatusDefinition` (periodic DoT/HoT, permille stat
  modifiers, crowd control), `StatusSet`/`StatusLogic` (fixed-capacity, allocation-free),
  abilities as a delivery (`Self`/`Entity`/`Ground`/`Projectile`) plus an ordered effect list,
  `ContentDatabase` stats/statuses. Old ability constructors keep working.
- **Snapshot v3.** Mask bits `Z`, `Velocity`, `Owner`, `Stats`, `Statuses`; `EntitySnapshotData`
  carries z, velocity, owner, spawn seq, stats and statuses through a new constructor whose
  first argument is a whole snapshot, so no old positional call can bind to it;
  `SnapshotMerger` merges stat/status deltas. Nine new `snapshot_merger.json` cases; existing
  cases unchanged.
- **Gameplay command codec (ADR-30.4).** `Gameplay/gameplay.proto`, `GameplayOpcodes`,
  dependency-free `ProtoWriter`/`ProtoReader`, and inventory messages (opcodes 1-5, push 100).
  Byte parity with protoc output is tested server-side.
- `GameEventData.EffectId` and event types `StatusApplied`, `StatusRemoved`, `ProjectileHit`.

### Removed
- **BREAKING (0.6.0): the ten-argument `EntitySnapshotData` constructor taking
  `changedFields` positionally.** Pass `changedFields:` by name, or use the eleven-argument
  constructor with `actionSeq:` as well.

  Its doc comment claimed source compatibility "with callers that predated `ActionSeq`" —
  but those callers passed **nine** arguments, and that overload still exists. The
  ten-argument form was new API introduced in the *same release* as the field it served, so
  it had no caller to be compatible with. What it actually did was capture every
  pre-existing ten-argument call, whose tenth argument was `ActionSeq`.

  `WorldState.Apply` in the Unity client was one such call. It compiled clean, and the
  counter landed in `changedFields` — where **a counter of 12 is a mask asserting
  `Hp|MaxHp` are the only fields present**, so the next merge reconstructed the entity from
  stale X, Y, Speed, Facing and Action while believing it was correct. Nothing validates a
  mask for plausibility, and nothing should: a mask comes from an encoder, not from a
  mis-bound argument. Only an action-repeat test objected (Cuvara/Netcode#159; the call
  site was fixed in Netcode#156).

  Removing it turns that mistake into a compile error. Verified: the removal broke exactly
  one call site in this repo — the snapshot-merger golden test — which now names its
  arguments. The Unity client's single call site already names them.

  **Known gap this surfaced**: the golden-vector corpus does not exercise `ActionSeq` at
  all, which is why the field could be lost at the merge without the conformance gate
  noticing. Worth a vector, tracked separately rather than folded in here — changing the
  shared corpus changes what both sides must agree on.

### Added
- **`GameEventData` / `GameEventType` / `GameEventFlags`** — edge-triggered occurrences in
  SIMULATION terms, naming entities by id rather than by wire handle. Interning is a property
  of a connection, not of the world: the simulation produces one event and the encoder turns
  it into as many wire events as there are connections entitled to see it.
- **`AbilityDefinition` / `AbilityTargeting` / `AbilityEffect`** — the shared content schema
  for abilities. Ids are numeric, unlike an item's, because they travel on every cast event
  and every ability input where a string would cost ~10 bytes on the hottest gameplay path.
  Cooldowns are in SIMULATION TICKS, never milliseconds, so replaying an input sequence
  resolves the same way on server and client.
- **`AbilityLogic`** — cast validation, damage and heal resolution. Shared even though
  abilities are not predicted: a client that greys out an out-of-range target or draws a
  cooldown sweep is applying these rules, and its own copy would drift from the server's.
  A local answer is a hint for presentation, never a substitute for the server's.
- **`ActionStateLogic`** — the single rule for advancing `EntityAction` and its retrigger
  counter together. One function rather than an assignment per call site, because the counter
  is only useful if every writer agrees on when it moves.
- **`EntityState.ActionSeq`** and **`EntityState.AbilityCooldownUntilTick`**.
- **`InputData.AbilityId` / `AbilityTargetId` / `Aim`**, with the four-argument constructor
  kept so existing call sites compile unchanged.
- **`SnapshotFieldBits` — bit assignments for `EntitySnapshot.changed_fields` (wire field 13,
  protocol version 2+).** Defines `X = 0x0001`, `Y = 0x0002`, `Hp = 0x0004`, `MaxHp = 0x0008`,
  `Type = 0x0010`, `Speed = 0x0020`, `FacingBrad = 0x0040`, `Action = 0x0080`,
  `ActionSeq = 0x0100`. One definition shared by the server encoder and the client merger; a
  disagreement between the two is now a compile error rather than a silent wrong world.
- **`EntitySnapshotData.ActionSeq` and `EntitySnapshotData.ChangedFields` (both uint, default 0).**
  `ActionSeq` is the retrigger counter carried through the merge so the client can distinguish
  repeated identical actions. `ChangedFields` carries the field-level delta mask from the wire
  into the merger. Both are zero in the pre-v0.5.0 sense. The full 11-arg constructor accepts
  `actionSeq` and `changedFields` as the last two arguments; all existing overloads chain
  through it with both zeroed. A 10-arg compatibility overload accepts `changedFields` only
  (with `actionSeq` defaulting to 0) for callers that decoded partial updates before `ActionSeq`
  was defined.
- **`SnapshotMerger.Apply` now handles partial entity updates.** When a delta entity's
  `ChangedFields != 0` and the entity is already in the merger's set, `MergeFieldDelta()`
  combines changed fields from the wire with kept fields from the last-known state, including
  `ActionSeq`. The old full-replace path runs when `ChangedFields == 0` (old protocol) or when
  the entity is being introduced for the first time (no prior state to merge against). Six new
  golden vectors in `snapshot_merger.json` drive both paths, including the trap case:
  `changedFields != 0` on a brand-new entity falls through to the full-replace path rather than
  merging against nothing.

## [0.4.1] — 2026-09-09

Released as `sgl-v0.4.1`. Patch, but it changes a golden vector, so it changes what a
consumer is held to — a client pinned at `sgl-v0.4.0` is checked against the old, wrongly
named case and will disagree with this one.

### Fixed

- **`simkill_target_survives_high_defense` did neither: the target did not survive and there
  was no high defence.** It was generated with attack 10 against defence **0** on a 2 HP
  target, so the target died — making it a duplicate of `simkill_both_die_hp1` under a name
  promising the opposite outcome. All three `simultaneous_kill` vectors were "both die", so
  the asymmetric case was covered by **nothing**, while a reader scanning names would
  reasonably believe it was covered.

  Regenerated with defence 9 against attack 10, which is 1 damage (exactly `MinDamage`, so
  not clamped) into 5 HP: the target lives at 4 and swings back for 10 into a 1 HP attacker.
  The name is now what the case does, and the outcome one entity dead and one alive is
  covered for the first time.

  Found by the client-side runner when `sgl-v0.4.0` delivered these vectors to a client for
  the first time — they had sat unreleased since `4eb0ba5`. The values are produced by
  running `CombatLogic`, not written by hand, so the expectations are derived rather than
  asserted.

## [0.4.0] — 2026-09-09

Released as `sgl-v0.4.0`. The client pins this library by exact tag, so this
version exists because the Unity client needs API that `sgl-v0.3.1` does not
have — `EntityAction` and the widened `EntitySnapshotData` constructor.

### Added

- **`EntityAction`** — a coarse, level-triggered description of what an entity is
  doing, for a renderer to choose an animation from. Mirrors the `EntityAction` enum
  in `shared/proto/wire.proto`; **the numeric values are on the wire and are FROZEN**.

  **Zero is reserved for "not sent" and `Idle` is 1.** proto3 elides a zero enum, so
  making idle the zero value would put "this entity is standing still" and "this
  sender does not know about actions" on the wire as identical bytes — the same
  ambiguity `EntitySnapshotData.Speed` has to document its way around, avoidable here
  for free. `EntityType` already reserves zero this way, so this follows the
  established idiom rather than inventing a rule.

  Level-triggered, not edge-triggered: it says what state an entity is in, not that a
  state was entered. A renderer needing to retrigger the same action twice in a row
  cannot get that edge from this value alone; that needs a sequence number, which is
  an animation-system concern and is deliberately out of scope.

- **Per-entity facing and action on `EntityState` and `EntitySnapshotData`.** The
  snapshot constructor widens to nine arguments. **This is a source-breaking change
  for any caller using the positional constructor**, which is why this is a minor
  bump and not a patch.

  The wire *encoding* of facing (16-bit binary radians, biased so wire zero stays
  reserved) is deliberately NOT in this library — it lives at the wire layer. What is
  shared here is the value and its meaning, per the ADR-10 boundary: this library
  holds pure data and simulation rules, not transport concerns.

- **Golden vectors for AOI and snapshot merging** (`aoi.json`, `snapshot_merger.json`),
  plus the combat edge cases below.

  **Known gap, recorded rather than fixed:** the Unity side does not currently replay
  `snapshot_merger.json` — it loads only the vec2, movement, combat and validation
  fixtures. So for that file "shared golden vectors" is half true: the server is gated
  by it and the client is not. Widening the client loader was out of scope for the
  change that added it; until that happens, the merger contract has no client-side gate.

- **Combat golden vector edge cases (ADR-10).** 13 new vectors in combat.json.
