# Shared.GameLogic engine contract

Which `Shared.GameLogic` (SGL) types and members the game server engine (the
`GameServer` project, not its tests) references, which of them form the engine's
contract with SGL, and how that contract is checked. Background: ADR-10 (pure-logic
boundary, frozen `in EntityState` / `in Vec2` signatures), ADR-12 (the server's Arch
systems call into SGL), ADR-19 (content schema), ADR-30 (command-channel payloads) and
ADR-35 (engine hooks, the stub gate and engine contract versioning) in
[`backend/docs/ARCHITECTURE-DECISIONS.md`](../../docs/ARCHITECTURE-DECISIONS.md).

## What is generated, and from what

Everything below the generated marker is produced by a test, not written by hand:

| Piece | File | Owner |
|-------|------|-------|
| Inventory (Roslyn compilation of `GameServer/**/*.cs` + symbol walk) | `GameServer.Tests/Contract/EngineReferenceInventory.cs` | code |
| Classification rules, curated by reading SGL | `Shared.GameLogic.Contract/classification.tsv` | people |
| Baseline + this document's generated section | `GameServer.Tests/Contract/ContractGenerator.cs` | code |
| Machine-readable contract | `Shared.GameLogic.Contract/contract-baseline.txt` | generated |
| Compat check (baseline vs compiled SGL) | `GameServer.Tests/Contract/ContractCompatTests.cs` | code |
| Stub gate (engine vs a class-(a)-only SGL) | `GameServer.Tests/Contract/StubProof.cs`, `StubProofGateTests.cs` | code |
| Stub proof report | `Shared.GameLogic.Contract/stub-proof.txt` | generated on request |

**Inventory.** Every `GameServer/**/*.cs` file (bin/ and obj/ excluded) is compiled in
memory with the same global usings as the real build (implicit usings plus the csproj
`<Using>` items), nullable on, unsafe allowed, references resolved from the assemblies
the compiled `GameServer.dll` references, and the System.Text.Json and LibraryImport
source generators from the installed targeting pack. The compilation must have **zero
errors**; otherwise the tests fail and list them, because an inventory over code that
does not bind is not evidence. Every syntax node is then bound, and each symbol declared
in the `Shared.GameLogic` assembly is recorded under the signature of its declaring
type or member (`SglSignature`): names in declarations, generic arguments, member access,
object creation, attributes, operators and conversions, `foreach`, deconstruction, the
types of `var` and of every expression, and **constants**, which compiled IL would inline
and lose. That is why the inventory reads syntax, not IL. XML doc `cref`s do not count.

**Classes.**

- **(a) engine contract**: shape the engine depends on. Component and value structs
  (`EntityState`, `Vec2`, `Vec3`, `InputData`, `MapBounds`, ...), content schema types
  (ADR-19), command-channel opcodes, payloads and codes shared byte-for-byte with the
  client (ADR-30), snapshot field bits, map geometry, and the simulation entry points the
  engine calls with frozen `in`/`ref`/`out` signatures.
  The engine hooks (`Shared.GameLogic.EngineHooks`) are class (a): their signatures are
  frozen, their bodies are the customer's rules (see [Engine hooks](#engine-hooks)).
- **(b) rule implementation**: formulas, tuning constants and validation. What matters
  about them is their body or value (a game rule), not their shape. The engine does not
  reference them: it reaches them only through the engine hooks, and the stub gate fails
  if it references one again. Their rules stay in `classification.tsv` and match nothing
  today; a new direct reference is then classified (and caught by the gate) rather than
  unclassified. The `GameConstants` type itself is (b) and is still referenced, as the
  container of `DefaultTickRate`; the stub keeps it as an empty shell around that member.
- **(c) unclear**: needs a decision; the reason names it. None is open; see
  [Class (c) resolution](#class-c-resolution).
- **(g) tool-generated build identity**: `Shared.GameLogic.SglIdentity`, written by
  `tools/sgl-identity` into every SGL (the customer template's `SglTools/sgl-identity.py`
  too). The engine reads its names and types (`SglIdentity.Id`, `SglIdentity.Version`: the
  join handshake's `sgl_version` check and the registry fields), but its const values change
  with every SGL source edit and every release, so it is never in `contract-baseline.txt`;
  its freshness is checked by `sgl-identity --check`. The stub proof keeps every class (g)
  declaration verbatim, const values included, so the engine compiles against the stub.
  Removal is still caught: an SGL without `SglIdentity` gives a stub without it, and the
  stub gate fails on the engine compile, listing the missing type and its two consts as
  absent references. The generated tables and `stub-proof.txt` show a class (g) const as
  `= <generated>` so that they do not go stale on every SGL edit.

**Baseline.** `contract-baseline.txt` holds the sorted signature lines of every class (a)
member the engine references, plus the declared shape that keeps them meaningful: all
instance fields of a referenced class (a) struct and all values of a referenced class (a)
enum ("shape" rows below, engine file count `shape`). `ContractCompatTests` fails, naming
the member, when a baseline line is missing from the compiled SGL (removed member or
changed signature); members only added to SGL never fail that check.

**Drift between regenerations is allowed.** No test compares the committed baseline or
this document's generated section with a fresh run. The tests check member signatures and
classification only: the committed baseline is sorted and unique, every baseline line is
still class (a) in `classification.tsv` (a rule change that demotes a baseline member
fails, naming it), every member the engine references is classified, and every baseline
line is still in the compiled SGL (the compat check). So these all pass without a
regeneration: an ordinary GameServer edit that adds, removes or moves SGL references
(engine file counts change), a new engine reference to a class (a) member, a baseline line
the engine no longer references, and a new field of a class (a) struct or a new value of a
class (a) enum. `ContractInventoryTests.Class_a_members_not_yet_in_the_baseline_are_reported`
lists the pending lines in the test output ("not yet in baseline, picked up at next
regen") and never fails. The tables below, including the per-member engine file counts,
are informational and may lag the engine until the regeneration command below
(`SGL_CONTRACT_REGEN=1`) is run, which is needed only for an intentional contract change or
to refresh them. A pending class (a) member is not guarded by the compat check until a
regeneration adds it to the baseline.

A missing `contract-baseline.txt` fails the compat check, naming the path and the
regeneration command; the check never creates the file.

**Why `Shared.GameLogic.Contract/` and not inside `Shared.GameLogic/`.** `Shared.GameLogic/`
is the Unity package folder the client consumes as a UPM git dependency (ADR-10): every
file there needs a Unity `.meta` file and ships to every client, and a test baseline is
not package content. A sibling folder keeps the package unchanged and the baseline next
to what it describes.

## Tests

All run in the ordinary `dotnet test` of GameServer.Tests (so `ci-dotnet.yml` enforces
them) and can be run alone with
`dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract"`:

| Test | Fails when |
|------|-----------|
| `ContractInventoryTests.GameServer_compilation_has_zero_errors` | the in-memory GameServer compilation has any error |
| `ContractInventoryTests.Every_referenced_SGL_member_is_classified` | a referenced SGL member matches no rule (each is named) |
| `ContractInventoryTests.Classification_file_is_well_formed` | a rule is malformed or duplicated (rules that match nothing are listed in the output, not failed) |
| `ContractInventoryTests.Committed_baseline_is_sorted_and_unique` | the committed baseline is out of ordinal order or holds a duplicate (each line named) |
| `ContractInventoryTests.Committed_baseline_lines_are_all_class_a` | a committed baseline line is not class (a) in `classification.tsv`, e.g. a demoted member (each line named) |
| `ContractInventoryTests.Generated_baseline_holds_only_sorted_class_a_signatures_present_in_Shared_GameLogic` | the generator would write an unsorted baseline, a non-(a) line, or a line SGL does not have |
| `ContractInventoryTests.Class_a_members_not_yet_in_the_baseline_are_reported` | never; reports pending and no-longer-referenced baseline lines in the output |
| `ContractCompatTests.Baseline_members_are_all_present_in_Shared_GameLogic` | a baseline member was removed from SGL or changed signature |
| `ContractCompatSelfTests` | the check itself cannot fail (deliberate-break self-test); see below |
| `StubProofGateTests.Engine_compiles_against_the_class_a_stub` | the stub or the engine against it has any compile error: each error, and each engine reference absent from the stub, is listed one per line |
| `StubProofTests.Stub_proof_writes_its_report` | skipped unless `SGL_STUB_PROOF=1`; then rewrites `stub-proof.txt` (asserts only that it wrote it) |

`ContractCompatSelfTests` proves the compat check fails in two ways. A fake library in
two versions must fail on exactly its removed and changed members. And the real SGL
sources, compiled in memory with one member removed, must fail on exactly that baseline
line: `TuningHooks.AttackRange` (an engine hook) and `GameConstants.DefaultTickRate` (the
class (a) constant). Both tests first assert that the committed baseline holds the line,
and a control compile of the unmodified sources passes the check.

The gate and the report test share one proof run per test process (`StubProof.Run()`):
the stub and the engine against it are each compiled once. Run the gate alone with
`dotnet test --filter "FullyQualifiedName~StubProofGateTests"`. It reads
`GameServer/**/*.cs` from disk, so no rebuild is needed after an engine edit.

## Changing the contract intentionally

1. Change `Shared.GameLogic` (and, when a member changes class, add or edit a rule in
   `Shared.GameLogic.Contract/classification.tsv`).
2. Regenerate from `backend/gameserver-dotnet`:

   ```bash
   SGL_CONTRACT_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract"
   ```

   This rewrites `contract-baseline.txt` and the generated section below; text outside
   the markers is kept.
3. Review the diff: a removed or changed baseline line is a breaking SGL change for the
   engine and follows the SGL versioning rules (ADR-10). Record it in `CHANGELOG.md`.

## Engine hooks

The customer may replace every rule body in SGL (formulas, tuning values, validation);
the names and signatures the engine uses are frozen. Until ADR-35 the engine called 31
class (b) and (c) members directly, so an SGL that kept only the class (a) members did
not build the engine (phase 1 stub proof: 50 compile errors). The engine hooks close that
gap.

- **Where.** `Shared.GameLogic/EngineHooks/`, namespace `Shared.GameLogic.EngineHooks`,
  one `public static class` per area: `CombatHooks` (`CalculateDamage`,
  `CalculateEffectDamage`, `CalculateEffectHeal`, `ClampHeal`, `ClampRewind`,
  `MaxRewindMs`), `StatusHooks` (`EffectiveAttack`, `EffectiveDefense`, `EffectiveMaxHp`,
  `EffectiveSpeed`, `EffectiveStat` with the `StatusSet` as first parameter, and
  `DefaultCapacity`), `TuningHooks` (`AttackRange`, `InputDeadzoneSq`,
  `AttackCooldownTicks(int)`, `MaxBankedMovementTicks(int)`) and `ContentHooks`
  (`IsValidId`, `Validate`, `ValidateCatalog`, `ValidateVendorPoints`, `LevelFor`,
  `ValidateMapGeometry`), plus `CommandHooks` (`IsRegistered`, `RateClass`, `RateLimit`,
  `Handle`; ADR-36), the hook through which a customer registers a command in the reserved
  opcode range 1000-1999 (pushes 2000-2999) with no engine change. Its default bodies register
  no command and `Handle` answers `unknown_opcode`. Its value types `CommandContext`,
  `CommandReply` and `CommandOutcome` are in `Shared.GameLogic/Gameplay/CustomerCommand/`,
  and the range constants are in `GameplayOpcodes`. All are class (a) through the
  `EngineHooks` and `Gameplay` namespace rules. The engine references them now (server dispatch,
  `x2-server-dispatch`), so the baseline holds a line for each.
  `ContentHooks.ValidateCustomFields` (ADR-36 decision 4) is the hook where a customer
  rejects a validated custom-field table with its own rules (error code `CF301`); its default
  accepts every table. The table it receives is the `CustomFieldTable` accessor
  (`Shared.GameLogic/Content/CustomFields/`), which also serves allocation-free typed
  reads (`TryGetBool`, `TryGetInt`, `TryGetFloat`, `TryGetString`, `TryGetEnum`,
  `TryGetRef`) to SGL hooks, reached through `ContentDatabase.CustomFields`. The engine does not
  reference them yet, so the baseline holds no line for them.
- **Static, frozen-signature surface.** Each hook keeps the parameter types and `in`
  modifiers of the rule member it stands for. The engine calls only hooks for rules;
  `GameServer/` references no class (b) member.
- **Default bodies delegate one-to-one** to the existing rule code (`GameConstants`,
  `CombatLogic`, `AbilityLogic`, `HitboxHistory`, `StatusSet`, `ContentValidation`,
  `EconomyLevels`, `MapGeometryValidation`). That rule code is unchanged: the client
  packages call it and the golden vectors replay it.
- **Never `const`.** A hook value is a static property or method (`=> GameConstants.AttackRange`).
  A `const` would be inlined into the compiled engine, so a replaced value would not reach
  it, and its initializer names a rule member, which the stub drops.
- **Why static, not interfaces.** The customer replaces the SGL source and the platform
  compiles a per-tenant engine against it, so a static signature is the replacement point.
  Interfaces would need a mutable registration point and virtual calls on the tick path for
  no gain. Static calls allocate nothing and stay NativeAOT-safe. Rationale: ADR-35.

**`ChatHooks` is a client-facing hook** (ADR-37 decision 6). It lives in the same namespace
and follows the hook rules: static class, frozen signature, default body delegates to the
rule (`Chat/ChatFilter`). The engine does not reference it. So it has no baseline line and no
classification rule, and the stub gate does not cover it. The authoritative chat filter is the
Nakama word list.

**`AnalyticsHooks` is the custom-event hook** (ADR 0004 sections 3 and 4, in
Cuvara/hosting-platform). It runs in the other direction: game logic calls
`AnalyticsHooks.Emit(entityId, name, in CustomEventData data)`, which validates the event and
hands it to the engine sink, and the engine reads the declarations and installs the sink.

- **Surface.** `AnalyticsHooks` (static class), `CustomEventData` (a struct with up to
  `MaxSlots` = 8 inline slots of key, kind and value; no array, no allocation),
  `CustomEventValueKind` (`Integer`, `Number`, `Boolean`, `Token`), `AnalyticsEmitResult`
  (`Accepted`, `NoSink`, `Rejected`, `RateLimited`), `AnalyticsRejectReason` (the last value,
  `EntityInvalid`, only `Emit` reports) and the delegates `AnalyticsSink` and
  `AnalyticsRejectSink`.
- **Customer values.** `AllowedEventNames` and `AllowedDataKeys` are static properties whose
  bodies the customer replaces (at most 32 each, `^[a-z][a-z0-9_.]{0,31}$` for names,
  1 to 24 characters for keys). The default bodies return empty lists, so the default game
  exports no custom event. They are properties, never `const`, like every hook value.
- **Engine-set values.** `Sink`, `RejectSink` and `EventEnvelopeBytes` are set once at
  startup. `Sink` is null on the Unity client and in tests, and then `Emit` returns `NoSink`
  and does nothing (validation is skipped and `RejectSink` is not called). With a sink set,
  `Emit` calls `RejectSink` (when set) with the reason for each event it rejects itself: a
  null or empty entity id (`EntityInvalid`) or a failed `Validate`. The engine maps the reason
  to the `not_allowed` or `too_large` drop counter. `RejectSink` is not called when the event
  reaches `Sink`, whatever `Sink` returns.
- **Contract values.** The limits (`MaxEventNames`, `MaxDataKeys`, `MaxNameLength`,
  `MaxKeyLength`, `MaxTokenLength`, `MaxDataBytes` = 512, `MaxEventBytes` = 1024,
  `DefaultEventEnvelopeBytes`, `CustomEventData.MaxSlots`) are ADR limits that the engine and
  the customer must agree on, not rules a customer replaces. Like every value under
  `EngineHooks/` they are static get-only properties, never `const`
  (`EngineHooksTests.EngineHooks_DeclareNoConst`), so the baseline holds their signatures,
  not their values. The values are fixed by the engine-owned bodies and by
  `AnalyticsHooksTests`. The engine does not trust them: in a customer build
  `AnalyticsHooks.cs` is customer source, so `AnalyticsHookBinding` holds the ADR 0004
  section 3 values as its own `const`s (8 slots, 32 names, 32 keys, name 32, key 24,
  token 32, data 512 bytes, event 1024 bytes) and `Install` refuses when any SGL property
  differs.
- **Engine side.** `GameServer/Analytics/AnalyticsHookBinding.cs` is the only engine file
  that references these types. `Install(sink, rejectSink, envelopeBytes, errors, out names,
  out keys)` compares every SGL limit property with the engine constant (one error line per
  mismatch), runs `ValidateDeclarations` once, checks the envelope reserve against the
  engine's 1024-byte event limit, and only when all pass sets `EventEnvelopeBytes`, then
  `RejectSink`, then `Sink`; on failure it sets nothing and keeps the earlier error lines.
  `Uninstall()` clears the sink and the reject sink and restores the default reserve. Its
  allocation-free readers (`Count`, `Overflowed`, `GetKey`, `GetKind`, `GetInteger`,
  `GetNumber`, `GetBoolean`, `GetToken`) and its wrappers of `Validate`,
  `DataBytesUpperBound` and `IsValidToken` are what the custom-event emitter uses. It also
  forwards the members the template docs call frozen for customers (`Emit`, the four
  `CustomEventData.Add*` methods, `IsValidName`, `IsValidKey`, `IsAllowedName`,
  `IsAllowedKey`) and reads `MaxNameLength`, `MaxKeyLength` and `MaxTokenLength` in the
  limit check, so every public `AnalyticsHooks` and `CustomEventData` member is in the
  baseline and the stub gate checks it. The binding is not wired into `Program.cs` yet
  (task F2 of plan s10-analytics-export).
- **What F2 must do in engine code.** SGL `Validate`, `IsValidName`, `IsValidKey` and
  `IsValidToken` are customer source in a customer build, so they are a first filter only.
  The F2 emitter must apply the limits again with engine code before `XADD`: the name, key
  and token patterns and lengths, and the real serialized byte count of the data object and
  of the whole event against the binding constants. It must also size `EventEnvelopeBytes`
  from the real envelope it writes (the `game_id` and the framing): with the SGL default of
  320 bytes, `EventTooLarge` can never happen (320 + 32 + 512 is below 1024).
- **No simulation effect.** `Emit` changes no simulation state, so the golden vectors do not
  change.

**How a customer replaces a rule.** Edit the hook body, or the rule member it delegates
to. Do not rename a hook, change its parameters or `in` modifiers, or remove it: the
compat check fails on the baseline line, and the stub gate fails on the engine compile.
Removing or renaming a rule member that a default hook body calls is allowed once that
hook body no longer calls it. The engine never sees rule members, only hooks.

**A new rule call from the engine** needs a hook. Add it to the right `*Hooks` class
(additive, so an engine contract MINOR bump), regenerate the baseline and record it in
the CHANGELOG. Until then the stub gate fails, naming the call site.

## Class (c) resolution

ADR-35 resolved the five class (c) members, the server defaults kept in `GameConstants`:

- `GameConstants.DefaultTickRate` is **class (a)**, a contract constant. The client
  derives its integration step from it, and it is a default-parameter value, so it stays
  a `const`, and its value is in the baseline. Changing it is an engine contract change.
- `DefaultAoiRadius`, `DefaultKeyframeInterval`, `DefaultMapWidth` and `DefaultMapHeight`
  are **server configuration**. The engine uses its own consts with identical values in
  `GameServer/Server/ServerDefaults.cs` (`AoiRadius`, `KeyframeInterval`, `MapWidth`,
  `MapHeight`). The SGL members stay for the client, keep their class (c) rule, and match
  no engine reference.

## Stub gate

`GameServer.Tests/Contract/StubProof.cs` builds, in memory, an SGL that keeps only the
baseline's class (a) members (plus the class (g) build identity, kept verbatim). Every kept
body becomes `throw null`, consts keep their values, and the types a kept signature names
remain as empty shells. It then compiles `GameServer/**/*.cs` against that stub. Nothing
under `Shared.GameLogic/` or `GameServer/` is written.

- **The gate is always on.** `StubProofGateTests.Engine_compiles_against_the_class_a_stub`
  needs no environment variable and is never skipped, so the ordinary `dotnet test` of
  `ci-dotnet.yml` enforces it. It fails on any stub or engine compile error and lists each
  error, and each engine reference absent from the stub, with its class, one per line. A
  failure means the engine reaches outside the contract. Route the call through a hook, or,
  if the member really is engine contract, class it (a) and regenerate.
- **The report is opt-in.** `stub-proof.txt` is rewritten only on request:

  ```bash
  SGL_STUB_PROOF=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract.StubProofTests"
  ```

  Regenerate the baseline first, and run this separately. The proof reads the committed
  baseline, and a concurrent regeneration in the same run can leave it reading the old one.
- **Result today: FEASIBLE.** 0 stub errors, 0 engine errors, 0 of 573 engine references
  absent from the stub. Proof that the gate can fail: the `TuningHooks.AttackRange` call in
  `GameServer/Input/InputHandler.cs` was reverted to `GameConstants.AttackRange` for one
  run. The gate failed with
  `Input/InputHandler.cs(922): CS0117: 'GameConstants' does not contain a definition for 'AttackRange'`
  and the absent reference `[b] const Shared.GameLogic.Components.GameConstants.AttackRange`.

## Versioning

The engine contract version is compiled into both sides:
`Shared.GameLogic.SglIdentity.EngineContract` and
`GameServer.Content.EngineContract.Version`. Both mirror
`tools/sgl-template/engine-contract-version`. Compatibility requires a valid
`MAJOR.MINOR`, the same MAJOR and a server MINOR greater than or equal to the SGL
MINOR (`EngineContract.IsCompatible`). The gateway compares these values at join (plan s9-sgl-join-compat) and refuses an incompatible client.

The hooks are an additive change: no SGL member was removed or changed signature.

- **Engine contract version 0.1 -> 0.2** (`tools/sgl-template/engine-contract-version`),
  a MINOR bump because the contract only grew: 26 baseline lines for the hooks (4 types,
  22 members) and 1 for `DefaultTickRate`, which moved from (c) to (a). Removing or changing a baseline line is a MAJOR bump.
- **Engine contract version 0.2 -> 0.3** (ADR-36): MINOR, additive. `CommandHooks`,
  `CommandContext`, `CommandReply`, `CommandOutcome` and the `GameplayOpcodes` range members
  are new; no baseline line is removed or changed. The custom field schema (`CustomField*`
  types, `ContentDatabase.CustomFields`, the additive `ContentDatabase` constructor and
  `ContentHooks.ValidateCustomFields`) ships in the same release and adds no further bump.
  The custom field loader also stopped calling the 5-argument `ContentDatabase` constructor,
  so its baseline line is gone. That narrows what the engine needs and breaks no SGL that
  still has the constructor, so it is not a MAJOR change.
- **Shared.GameLogic package 0.9.0 -> 0.10.0** (new public API). The SGL content id
  (`SglIdentity.Id`) changes with the new files, so a server built from these sources
  refuses clients on the old SGL with `sgl_version_mismatch` until the client pin moves.
- `ChatHooks` and `Chat/` are not in sgl-v0.10.0 or sgl-v0.11.0. They ship in sgl-v0.12.0
  (`SglIdentity.Version` is 0.12.0); the tag is the sgl-release human gate. The engine
  contract version does not change, because the engine does not reference them.
  `SglIdentity.Id` changed with the new files. A server built from this version therefore
  refuses clients pinned to sgl-v0.11.0 with `sgl_version_mismatch` until the client pin moves.
- `CommandHooks`, the customer opcode ranges, `Gameplay/CustomerCommand/` and
  `Content/CustomFields/` (ADR-36) ship in sgl-v0.13.0 (`SglIdentity.Version` is 0.13.0), with
  engine contract 0.3. `SglIdentity.Id` changed with the new files, so a server built from
  this version refuses clients pinned to sgl-v0.12.0 with `sgl_version_mismatch` until the
  client pin moves. The tag is the sgl-release human gate.
- **Engine contract version 0.3 -> 0.4** for `AnalyticsHooks`, a MINOR bump on top of the
  0.3 `CommandHooks` surface above, because the contract only grew: against develop's 0.3
  baseline 62 signatures were added and none was removed or changed (598 -> 660). All 62
  are in `Shared.GameLogic.EngineHooks`:
  7 types (`AnalyticsHooks`, `CustomEventData`, `AnalyticsSink`, `AnalyticsRejectSink`,
  `AnalyticsEmitResult`, `AnalyticsRejectReason`, `CustomEventValueKind`), 19 methods
  (`Emit`, `Validate`, `ValidateDeclarations`, `DataBytesUpperBound`, `IsValidName`,
  `IsValidKey`, `IsValidToken`, `IsAllowedName`, `IsAllowedKey`, the four
  `CustomEventData.Add*` and the six `CustomEventData.Get*`), 16 properties (the nine
  limits `MaxEventNames`, `MaxDataKeys`, `MaxNameLength`, `MaxKeyLength`, `MaxTokenLength`,
  `MaxDataBytes`, `MaxEventBytes`, `DefaultEventEnvelopeBytes` and `CustomEventData.MaxSlots`,
  then `AllowedEventNames`, `AllowedDataKeys`, `Sink`, `RejectSink`, `EventEnvelopeBytes`,
  `CustomEventData.Count` and `Overflowed`) and 20 enum values; no const. Every public
  `AnalyticsHooks` and `CustomEventData` member is in the baseline: the members only
  customers call (`Emit`, `Add*`, the name and key checks, the length limits) are referenced
  through `AnalyticsHookBinding`.
  `classification.tsv` needs no new rule: the `Shared.GameLogic.EngineHooks` namespace rule
  already classes them (a). An SGL that declares engine contract 0.4 does not load on a 0.3
  engine; a 0.4 engine still loads 0.1, 0.2 and 0.3 SGLs.
- **Shared.GameLogic package 0.13.0 -> 0.14.0** (new public API; sgl-v0.14.0 is the
  sgl-release human gate), on top of develop's sgl-v0.13.0 above. Before the develop merge the
  analytics release used 0.13.0; that number now belongs to the `CommandHooks` release. ADR
  0004 says 0.10.0 -> 0.11.0; that text predates the 0.11.0 to 0.13.0 releases and is
  outdated. `SglIdentity.Id` changed with the new file, so a server built from this version
  refuses clients pinned to sgl-v0.13.0 with `sgl_version_mismatch` until the client pin moves.
- The wire `protocol_version` and `wire.proto` do not change.

Decision record:
[ADR-35](../../docs/ARCHITECTURE-DECISIONS.md#adr-35--the-engine-reaches-game-rules-only-through-static-engine-hooks-and-a-stub-gate-proves-it)
in `backend/docs/ARCHITECTURE-DECISIONS.md`. Customer commands (`CommandHooks`, the opcode ranges,
engine contract 0.3): ADR-36 in the same file. Custom events (`AnalyticsHooks`, engine
contract 0.4): ADR 0004.

## Limitations

- `GameServer.Tests` takes one new test-only package, `Microsoft.CodeAnalysis.CSharp`
  pinned to `[4.14.0]`. It is not referenced by `GameServer` or `Shared.GameLogic`, so
  nothing ships to the server image or the client.
- The inventory compiles the engine in memory with the SDK reference pack's source
  generators. These generators must load in Roslyn 4.14. If an SDK update breaks that,
  `GameServer_compilation_has_zero_errors` fails and lists the errors; it does not
  silently produce a partial inventory. This is a standing risk, not a one-off:
  `Microsoft.CodeAnalysis.CSharp` is pinned to `[4.14.0]`, but `ci-dotnet.yml` installs a
  floating `dotnet-version: 10.0.x` SDK, so a CI SDK patch can ship generators built
  against a newer Roslyn than 4.14 and turn the Contract tests red with no change in this
  repository. The fix is to raise the pin to the SDK's Roslyn version (or pin the SDK).
- The check covers members the engine references today. A class (a) member the engine does
  not use yet is not in the baseline, so removing it does not fail the check.
- The stub gate proves that the engine compiles against the class (a) signatures. It does
  not prove that the engine behaves the same with a customer's rule bodies: that is what
  the customer's own tests and the golden vectors are for.

<!-- BEGIN GENERATED: sgl-engine-inventory -->
<!-- Generated by GameServer.Tests/Contract (ContractInventoryTests). Do not edit by hand.
     Regenerate: SGL_CONTRACT_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract" -->

Compiled 159 GameServer source files with zero errors. 632 Shared.GameLogic types and members are referenced by the engine; 32 more are shape-only members of referenced class (a) structs and enums. The baseline holds 660 class (a) signatures.

| Namespace | Referenced | (a) | (b) | (c) | (g) | Shape-only | Baseline lines |
|---|---:|---:|---:|---:|---:|---:|---:|
| `Shared.GameLogic` | 3 | 0 | 0 | 0 | 3 | 0 | 0 |
| `Shared.GameLogic.Components` | 93 | 92 | 1 | 0 | 0 | 7 | 99 |
| `Shared.GameLogic.Content` | 207 | 207 | 0 | 0 | 0 | 6 | 213 |
| `Shared.GameLogic.EngineHooks` | 93 | 93 | 0 | 0 | 0 | 1 | 94 |
| `Shared.GameLogic.Gameplay` | 120 | 120 | 0 | 0 | 0 | 0 | 120 |
| `Shared.GameLogic.Systems` | 93 | 93 | 0 | 0 | 0 | 9 | 102 |
| `Shared.GameLogic.World` | 23 | 23 | 0 | 0 | 0 | 9 | 32 |
| **Total** | 632 | 628 | 1 | 0 | 3 | 32 | 660 |

### `Shared.GameLogic`

| Signature | Engine files | Class | Reason |
|---|---:|:---:|---|
| `const Shared.GameLogic.SglIdentity.Id : public string = <generated>` | 3 | g | Build identity generated by tools/sgl-identity (customer template: SglTools/sgl-identity.py); names and types are what the engine reads, values change with every SGL source edit and release, so never in the baseline; freshness is checked by sgl-identity --check |
| `const Shared.GameLogic.SglIdentity.Version : public string = <generated>` | 2 | g | Build identity generated by tools/sgl-identity (customer template: SglTools/sgl-identity.py); names and types are what the engine reads, values change with every SGL source edit and release, so never in the baseline; freshness is checked by sgl-identity --check |
| `type class Shared.GameLogic.SglIdentity : public static` | 3 | g | Build identity generated by tools/sgl-identity (customer template: SglTools/sgl-identity.py); names and types are what the engine reads, values change with every SGL source edit and release, so never in the baseline; freshness is checked by sgl-identity --check |

3 referenced: (a) 0, (b) 0, (c) 0, (g) 3; 0 shape-only.

### `Shared.GameLogic.Components`

| Signature | Engine files | Class | Reason |
|---|---:|:---:|---|
| `const Shared.GameLogic.Components.GameConstants.DefaultTickRate : public int = 15` | 3 | a | Contract constant: the client derives its integration step from it and it is a default-parameter value, so it stays a const (ADR-35) |
| `ctor Shared.GameLogic.Components.GameEventData(Shared.GameLogic.Components.GameEventType, string, string, int, uint, Shared.GameLogic.Components.GameEventFlags, uint) : public` | 1 | a | Game event payload shape the engine emits and replicates |
| `ctor Shared.GameLogic.Components.InputData(ulong, float, float, string) : public` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `ctor Shared.GameLogic.Components.InputData(ulong, float, float, string, uint, string, Shared.GameLogic.Components.Vec2) : public` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `ctor Shared.GameLogic.Components.MapBounds(float, float, float, float) : public` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `ctor Shared.GameLogic.Components.StatValueData(uint, int) : public` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `ctor Shared.GameLogic.Components.Vec2(float, float) : public` | 12 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `ctor Shared.GameLogic.Components.Vec3(float, float, float) : public` | 7 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.EntityAction.Attacking : int = 3` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.EntityAction.Dead : int = 4` | 3 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.EntityAction.Idle : int = 1` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.EntityAction.Moving : int = 2` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.EntityAction.Unspecified : int = 0` | shape | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventFlags.Critical : uint = 1` | shape | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventFlags.Immune : uint = 2` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventFlags.None : uint = 0` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventFlags.Periodic : uint = 4` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.AbilityCast : int = 4` | shape | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.Damage : int = 1` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.Death : int = 3` | shape | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.Heal : int = 2` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.LevelUp : int = 6` | shape | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.ProjectileHit : int = 9` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.StatusApplied : int = 7` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.StatusRemoved : int = 8` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.Unspecified : int = 0` | shape | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `enumvalue Shared.GameLogic.Components.GameEventType.XpGain : int = 5` | shape | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.AbilityCooldownUntilTick : public ulong` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Action : public Shared.GameLogic.Components.EntityAction` | 3 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.ActionSeq : public uint` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Attack : public int` | 6 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.CooldownUntilTick : public ulong` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Dead : public bool` | 3 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Defense : public int` | 6 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.FacingBrad : public uint` | 5 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Hp : public int` | 11 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Id : public string` | 11 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.LastInputTick : public ulong` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.MaxHp : public int` | 11 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Position : public Shared.GameLogic.Components.Vec2` | 11 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Speed : public float` | 10 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.EntityState.Type : public string` | 11 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.InputData.AbilityId : public readonly uint` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.InputData.AbilityTargetId : public readonly string` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.InputData.Aim : public readonly Shared.GameLogic.Components.Vec2` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.InputData.AttackTargetId : public readonly string` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.InputData.MoveX : public readonly float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.InputData.MoveY : public readonly float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.InputData.Tick : public readonly ulong` | 3 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.MapBounds.MaxX : public readonly float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.MapBounds.MaxY : public readonly float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.MapBounds.MinX : public readonly float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.MapBounds.MinY : public readonly float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.Vec2.X : public readonly float` | 18 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.Vec2.Y : public readonly float` | 18 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.Vec2.Zero : public static readonly Shared.GameLogic.Components.Vec2` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.Vec3.X : public readonly float` | 7 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.Vec3.Y : public readonly float` | 7 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `field Shared.GameLogic.Components.Vec3.Z : public readonly float` | 7 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `method Shared.GameLogic.Components.GameEventData.AbilityCast(string, string, uint) : public static Shared.GameLogic.Components.GameEventData` | 1 | a | Game event payload shape the engine emits and replicates |
| `method Shared.GameLogic.Components.GameEventData.Damage(string, string, int, uint = 0, Shared.GameLogic.Components.GameEventFlags = 0) : public static Shared.GameLogic.Components.GameEventData` | 1 | a | Game event payload shape the engine emits and replicates |
| `method Shared.GameLogic.Components.GameEventData.Death(string, string) : public static Shared.GameLogic.Components.GameEventData` | 2 | a | Game event payload shape the engine emits and replicates |
| `method Shared.GameLogic.Components.GameEventData.ProjectileHit(string, string, uint) : public static Shared.GameLogic.Components.GameEventData` | 1 | a | Game event payload shape the engine emits and replicates |
| `method Shared.GameLogic.Components.GameEventData.StatusApplied(string, string, uint, int, uint = 0) : public static Shared.GameLogic.Components.GameEventData` | 1 | a | Game event payload shape the engine emits and replicates |
| `method Shared.GameLogic.Components.GameEventData.StatusRemoved(string, uint) : public static Shared.GameLogic.Components.GameEventData` | 2 | a | Game event payload shape the engine emits and replicates |
| `method Shared.GameLogic.Components.MapBounds.Clamp(in Shared.GameLogic.Components.Vec2) : public readonly Shared.GameLogic.Components.Vec2` | 7 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `method Shared.GameLogic.Components.MapBounds.FromSize(float, float) : public static Shared.GameLogic.Components.MapBounds` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `method Shared.GameLogic.Components.Vec2.Distance(in Shared.GameLogic.Components.Vec2, in Shared.GameLogic.Components.Vec2) : public static float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `method Shared.GameLogic.Components.Vec2.DistanceSq(in Shared.GameLogic.Components.Vec2, in Shared.GameLogic.Components.Vec2) : public static float` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `method Shared.GameLogic.Components.Vec3.Distance(in Shared.GameLogic.Components.Vec3, in Shared.GameLogic.Components.Vec3) : public static float` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `method Shared.GameLogic.Components.Vec3.DistanceSq(in Shared.GameLogic.Components.Vec3, in Shared.GameLogic.Components.Vec3) : public static float` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `method Shared.GameLogic.Components.Vec3.Lerp(in Shared.GameLogic.Components.Vec3, in Shared.GameLogic.Components.Vec3, float) : public static Shared.GameLogic.Components.Vec3` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.GameEventData.AbilityId : public uint { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.GameEventData.Amount : public int { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.GameEventData.EffectId : public uint { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.GameEventData.Flags : public Shared.GameLogic.Components.GameEventFlags { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.GameEventData.IsPrivate : public bool { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.GameEventData.SourceId : public string { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.GameEventData.TargetId : public string { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.GameEventData.Type : public Shared.GameLogic.Components.GameEventType { get; }` | 1 | a | Game event payload shape the engine emits and replicates |
| `property Shared.GameLogic.Components.InputData.HasAbility : public bool { get; }` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.MapBounds.Default : public static Shared.GameLogic.Components.MapBounds { get; }` | 5 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.StatValueData.StatId : public uint { get; }` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.StatValueData.Value : public int { get; }` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.StatusEffectData.EffectId : public uint { get; }` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.StatusEffectData.ExpiresTick : public ulong { get; }` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.StatusEffectData.SourceId : public string { get; }` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `property Shared.GameLogic.Components.StatusEffectData.Stacks : public uint { get; }` | 1 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type class Shared.GameLogic.Components.GameConstants : public static` | 3 | b | Tuning constants and timing formulas: game rules, inlined into the engine at compile time |
| `type enum Shared.GameLogic.Components.EntityAction : public underlying int` | 10 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type enum Shared.GameLogic.Components.GameEventFlags : public underlying uint` | 4 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type enum Shared.GameLogic.Components.GameEventType : public underlying int` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type struct Shared.GameLogic.Components.EntityState : public` | 17 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type struct Shared.GameLogic.Components.GameEventData : public readonly` | 6 | a | Game event payload shape the engine emits and replicates |
| `type struct Shared.GameLogic.Components.InputData : public readonly` | 5 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type struct Shared.GameLogic.Components.MapBounds : public readonly implements System.IEquatable<Shared.GameLogic.Components.MapBounds>` | 14 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type struct Shared.GameLogic.Components.StatValueData : public readonly implements System.IEquatable<Shared.GameLogic.Components.StatValueData>` | 3 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type struct Shared.GameLogic.Components.StatusEffectData : public readonly implements System.IEquatable<Shared.GameLogic.Components.StatusEffectData>` | 2 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type struct Shared.GameLogic.Components.Vec2 : public readonly implements System.IEquatable<Shared.GameLogic.Components.Vec2>` | 24 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |
| `type struct Shared.GameLogic.Components.Vec3 : public readonly implements System.IEquatable<Shared.GameLogic.Components.Vec3>` | 11 | a | Component and value structs the engine stores and passes by 'in' (ADR-10 frozen shapes) |

93 referenced: (a) 92, (b) 1, (c) 0, (g) 0; 7 shape-only.

### `Shared.GameLogic.Content`

| Signature | Engine files | Class | Reason |
|---|---:|:---:|---|
| `const Shared.GameLogic.Content.CustomFieldCodes.CF301 : public string = "CF301"` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `const Shared.GameLogic.Content.CustomFieldCodes.SchemaFileName : public string = "custom-fields.json"` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `const Shared.GameLogic.Content.EconomyCatalog.SchemaV1 : public string = "cuvara.economy-catalog/1"` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.AbilityDefinition(uint, string, Shared.GameLogic.Content.AbilityDelivery, System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.EffectSpec>, float, float, int, Shared.GameLogic.Content.ProjectileSpec) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.AbilityDefinition(uint, string, Shared.GameLogic.Content.AbilityTargeting, Shared.GameLogic.Content.AbilityEffect, float, float, int, int) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.AssetRef(string, string, int, int) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.BundleDefinition(string, Shared.GameLogic.Content.LocalizedText, System.Collections.Generic.IEnumerable<System.Collections.Generic.KeyValuePair<string, string>>, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ResourceEntry>) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.ContentDatabase(System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ItemDefinition>, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.AbilityDefinition>, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.StatDefinition>, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.StatusDefinition>, Shared.GameLogic.Content.CustomFieldTable, string) : public` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.CurrencyDefinition(string, Shared.GameLogic.Content.LocalizedText, Shared.GameLogic.Content.CurrencyHolder, Shared.GameLogic.Content.CurrencyKind, long = 0, Shared.GameLogic.Content.AssetRef = null, bool = false, bool = false, Shared.GameLogic.Content.LocalizedText = null) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.EconomyCatalog(string, string, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.CurrencyDefinition> = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ItemDefinition> = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.RewardTableDefinition> = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.LootTableDefinition> = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.VendorDefinition> = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.OfferDefinition> = null, Shared.GameLogic.Content.LevelCurve = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.BundleDefinition> = null) : public` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.ItemDefinition(string, Shared.GameLogic.Content.LocalizedText, Shared.GameLogic.Content.ItemSlot, Shared.GameLogic.Content.ItemRarity, int, int, int, int, string, Shared.GameLogic.Content.LocalizedText = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ResourceEntry> = null, Shared.GameLogic.Content.AssetRef = null, string = null, Shared.GameLogic.Content.ItemUseEffect = null, bool = false) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.ItemDefinition(string, string, Shared.GameLogic.Content.ItemSlot, Shared.GameLogic.Content.ItemRarity, int, int, int, int) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.ItemUseEffect(Shared.GameLogic.Content.ItemUseEffectType, System.Collections.Generic.IEnumerable<System.Collections.Generic.KeyValuePair<string, object>> = null, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ResourceEntry> = null) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.LevelCurve(string, System.Collections.Generic.IEnumerable<long>) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.LocalizedText(System.Collections.Generic.IEnumerable<System.Collections.Generic.KeyValuePair<string, string>>) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.LootEntryDefinition(string, long, long, long) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.LootTableDefinition(string, string, long, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.LootEntryDefinition>) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.OfferDefinition(string, Shared.GameLogic.Content.LocalizedText, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ResourceEntry>, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ResourceEntry>, long = 0) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.PeriodicSpec(Shared.GameLogic.Content.PeriodicKind, int, int) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.ProjectileSpec(float, float, float) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.ResourceEntry(string, long) : public` | 5 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.RewardTableDefinition(string, System.Collections.Generic.IEnumerable<string>, System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ResourceEntry>) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.StatDefinition(uint, string, int) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.StatModifier(Shared.GameLogic.Content.StatModifierTarget, uint, int, int) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.StatusDefinition(uint, string, int, int, Shared.GameLogic.Content.PeriodicSpec, System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.StatModifier>, Shared.GameLogic.Content.CrowdControl, int) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.VendorDefinition(string, Shared.GameLogic.Content.LocalizedText, System.Collections.Generic.IEnumerable<string>) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `ctor Shared.GameLogic.Content.VendorPoint(string, string, float, float, float) : public` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityDelivery.Entity : int = 1` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityDelivery.Ground : int = 2` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityDelivery.Projectile : int = 3` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityDelivery.Self : int = 0` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityEffect.Damage : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityEffect.Heal : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityTargeting.Entity : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityTargeting.Ground : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.AbilityTargeting.Self : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CrowdControl.All : int = 15` | shape | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CrowdControl.None : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CrowdControl.Root : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CrowdControl.Silence : int = 4` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CrowdControl.Slow : int = 8` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CrowdControl.Stun : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CurrencyHolder.Account : int = 0` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CurrencyHolder.Character : int = 1` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CurrencyKind.Premium : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CurrencyKind.Progression : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CurrencyKind.Soft : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTarget.Ability : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTarget.Item : int = 1` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTarget.Stat : int = 3` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTarget.Status : int = 4` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTargets.Ability : int = 2` | shape | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTargets.All : int = 15` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTargets.Item : int = 1` | shape | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTargets.None : int = 0` | shape | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTargets.Stat : int = 4` | shape | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.CustomFieldTargets.Status : int = 8` | shape | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.EffectKind.ApplyStatus : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.EffectKind.Damage : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.EffectKind.Heal : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemRarity.Common : int = 0` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemRarity.Epic : int = 3` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemRarity.Legendary : int = 4` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemRarity.Rare : int = 2` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemRarity.Uncommon : int = 1` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemSlot.Chest : int = 3` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemSlot.Head : int = 2` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemSlot.Legs : int = 4` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemSlot.None : int = 0` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemSlot.Trinket : int = 5` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemSlot.Weapon : int = 1` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemUseEffectType.ApplyStatus : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemUseEffectType.GrantChangeset : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.ItemUseEffectType.Heal : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.PeriodicKind.Damage : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.PeriodicKind.Heal : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.PeriodicKind.None : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.StatModifierTarget.Attack : int = 0` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.StatModifierTarget.ContentStat : int = 4` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.StatModifierTarget.Defense : int = 1` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.StatModifierTarget.MaxHp : int = 3` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `enumvalue Shared.GameLogic.Content.StatModifierTarget.Speed : int = 2` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.AbilityDefinition.GetEffect(int) : public Shared.GameLogic.Content.EffectSpec` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.ContentDatabase.GetStat(uint) : public Shared.GameLogic.Content.StatDefinition` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.ContentDatabase.TryGetAbility(uint, out Shared.GameLogic.Content.AbilityDefinition) : public bool` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.ContentDatabase.TryGetItem(string, out Shared.GameLogic.Content.ItemDefinition) : public bool` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.ContentDatabase.TryGetStatus(uint, out Shared.GameLogic.Content.StatusDefinition) : public bool` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomFieldEntry.ForEntry(Shared.GameLogic.Content.CustomFieldTarget, string, int, uint, Shared.GameLogic.Content.CustomJsonValue) : public static Shared.GameLogic.Content.CustomFieldEntry` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomFieldEntry.ForItem(string, int, string, Shared.GameLogic.Content.CustomJsonValue) : public static Shared.GameLogic.Content.CustomFieldEntry` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomFieldError.ToString() : public override readonly string` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomFieldTable.TryCreate(Shared.GameLogic.Content.CustomJsonValue, System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.CustomFieldEntry>, Shared.GameLogic.Content.CustomFieldTargets, System.Collections.Generic.List<Shared.GameLogic.Content.CustomFieldError>, out Shared.GameLogic.Content.CustomFieldTable) : public static bool` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomJsonValue.Array(System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.CustomJsonValue>) : public static Shared.GameLogic.Content.CustomJsonValue` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomJsonValue.Bool(bool) : public static Shared.GameLogic.Content.CustomJsonValue` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomJsonValue.Null() : public static Shared.GameLogic.Content.CustomJsonValue` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomJsonValue.Number(string) : public static Shared.GameLogic.Content.CustomJsonValue` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomJsonValue.Object(System.Collections.Generic.IEnumerable<System.Collections.Generic.KeyValuePair<string, Shared.GameLogic.Content.CustomJsonValue>>) : public static Shared.GameLogic.Content.CustomJsonValue` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.CustomJsonValue.String(string) : public static Shared.GameLogic.Content.CustomJsonValue` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.EconomyCatalog.RewardTableFor(string) : public Shared.GameLogic.Content.RewardTableDefinition` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.EconomyCatalog.TryGetCurrency(string, out Shared.GameLogic.Content.CurrencyDefinition) : public bool` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.EconomyCatalog.TryGetItem(string, out Shared.GameLogic.Content.ItemDefinition) : public bool` | 5 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.EconomyCatalog.TryGetOffer(string, out Shared.GameLogic.Content.OfferDefinition) : public bool` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.EffectSpec.ApplyStatus(uint) : public static Shared.GameLogic.Content.EffectSpec` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.EffectSpec.Damage(int) : public static Shared.GameLogic.Content.EffectSpec` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.EffectSpec.Heal(int) : public static Shared.GameLogic.Content.EffectSpec` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `method Shared.GameLogic.Content.StatusDefinition.GetModifier(int) : public Shared.GameLogic.Content.StatModifier` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.AbilityDefinition.Delivery : public Shared.GameLogic.Content.AbilityDelivery { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.AbilityDefinition.EffectCount : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.AbilityDefinition.Id : public uint { get; }` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.AbilityDefinition.Projectile : public Shared.GameLogic.Content.ProjectileSpec { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.AbilityDefinition.Radius : public float { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.Abilities : public System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.AbilityDefinition> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.AbilityCount : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.CustomFields : public Shared.GameLogic.Content.CustomFieldTable { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.Empty : public static Shared.GameLogic.Content.ContentDatabase { get; }` | 5 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.Hash : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.ItemCount : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.Items : public System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.ItemDefinition> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.StatCount : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.Stats : public System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.StatDefinition> { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.StatusCount : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ContentDatabase.Statuses : public System.Collections.Generic.IEnumerable<Shared.GameLogic.Content.StatusDefinition> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.CurrencyDefinition.Cap : public long { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.CurrencyDefinition.Holder : public Shared.GameLogic.Content.CurrencyHolder { get; }` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.EconomyCatalog.Items : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.ItemDefinition> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.EconomyCatalog.LevelCurve : public Shared.GameLogic.Content.LevelCurve { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.EconomyCatalog.LootTables : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.LootTableDefinition> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.EconomyCatalog.Vendors : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.VendorDefinition> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.EffectSpec.Kind : public Shared.GameLogic.Content.EffectKind { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.EffectSpec.StatusId : public uint { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.Attack : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.Defense : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.Id : public string { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.LevelRequirement : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.Name : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.Rarity : public Shared.GameLogic.Content.ItemRarity { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.SellValue : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.ResourceEntry> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.Slot : public Shared.GameLogic.Content.ItemSlot { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ItemDefinition.StackMax : public int { get; }` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LevelCurve.ResourceId : public string { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootEntryDefinition.ChancePermille : public long { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootEntryDefinition.ItemId : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootEntryDefinition.Max : public long { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootEntryDefinition.Min : public long { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootTableDefinition.DespawnTicks : public long { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootTableDefinition.EntityType : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootTableDefinition.Entries : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.LootEntryDefinition> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.LootTableDefinition.Id : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.OfferDefinition.Cost : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.ResourceEntry> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.OfferDefinition.Give : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.ResourceEntry> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.OfferDefinition.Id : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.OfferDefinition.LevelRequirement : public long { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.PeriodicSpec.None : public static Shared.GameLogic.Content.PeriodicSpec { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ProjectileSpec.None : public static Shared.GameLogic.Content.ProjectileSpec { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ProjectileSpec.Radius : public float { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ProjectileSpec.Range : public float { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ProjectileSpec.Speed : public float { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ResourceEntry.Delta : public long { get; }` | 4 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.ResourceEntry.ResourceId : public string { get; }` | 5 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.RewardTableDefinition.Entries : public System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.ResourceEntry> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.StatDefinition.DefaultValue : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.StatDefinition.Id : public uint { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.StatDefinition.Key : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.StatModifier.Target : public Shared.GameLogic.Content.StatModifierTarget { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.StatusDefinition.ModifierCount : public int { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.VendorDefinition.Id : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.VendorDefinition.OfferIds : public System.Collections.Generic.IReadOnlyList<string> { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.VendorPoint.Id : public string { get; }` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.VendorPoint.VendorId : public string { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.VendorPoint.X : public float { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.VendorPoint.Y : public float { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `property Shared.GameLogic.Content.VendorPoint.Z : public float { get; }` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.AbilityDefinition : public sealed` | 6 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.AssetRef : public sealed` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.BundleDefinition : public sealed` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.ContentDatabase : public sealed` | 10 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.CurrencyDefinition : public sealed` | 4 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.CustomFieldCodes : public static` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.CustomFieldEntry : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.CustomFieldTable : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.CustomJsonValue : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.EconomyCatalog : public sealed` | 8 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.ItemDefinition : public sealed` | 8 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.ItemUseEffect : public sealed` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.LevelCurve : public sealed` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.LocalizedText : public sealed` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.LootEntryDefinition : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.LootTableDefinition : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.OfferDefinition : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.ResourceEntry : public sealed` | 8 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.RewardTableDefinition : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.StatDefinition : public sealed` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.StatusDefinition : public sealed` | 5 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.VendorDefinition : public sealed` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type class Shared.GameLogic.Content.VendorPoint : public sealed` | 6 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.AbilityDelivery : public underlying int` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.AbilityEffect : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.AbilityTargeting : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.CrowdControl : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.CurrencyHolder : public underlying int` | 4 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.CurrencyKind : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.CustomFieldTarget : public underlying int` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.CustomFieldTargets : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.EffectKind : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.ItemRarity : public underlying int` | 3 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.ItemSlot : public underlying int` | 4 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.ItemUseEffectType : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.PeriodicKind : public underlying int` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type enum Shared.GameLogic.Content.StatModifierTarget : public underlying int` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type struct Shared.GameLogic.Content.CustomFieldError : public readonly` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type struct Shared.GameLogic.Content.EffectSpec : public readonly implements System.IEquatable<Shared.GameLogic.Content.EffectSpec>` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type struct Shared.GameLogic.Content.PeriodicSpec : public readonly` | 1 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type struct Shared.GameLogic.Content.ProjectileSpec : public readonly` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |
| `type struct Shared.GameLogic.Content.StatModifier : public readonly` | 2 | a | Content schema type the engine loads, indexes and reads (ADR-19) |

207 referenced: (a) 207, (b) 0, (c) 0, (g) 0; 6 shape-only.

### `Shared.GameLogic.EngineHooks`

| Signature | Engine files | Class | Reason |
|---|---:|:---:|---|
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsEmitResult.Accepted : byte = 0` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsEmitResult.NoSink : byte = 1` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsEmitResult.RateLimited : byte = 3` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsEmitResult.Rejected : byte = 2` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.DataTooLarge : byte = 9` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.DuplicateKey : byte = 6` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.EntityInvalid : byte = 11` | shape | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.EventTooLarge : byte = 10` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.KeyInvalid : byte = 4` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.KeyNotAllowed : byte = 5` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.NameInvalid : byte = 1` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.NameNotAllowed : byte = 2` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.None : byte = 0` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.NumberNotFinite : byte = 7` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.TokenInvalid : byte = 8` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.AnalyticsRejectReason.TooManyKeys : byte = 3` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.CustomEventValueKind.Boolean : byte = 2` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.CustomEventValueKind.Integer : byte = 0` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.CustomEventValueKind.Number : byte = 1` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `enumvalue Shared.GameLogic.EngineHooks.CustomEventValueKind.Token : byte = 3` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.DataBytesUpperBound(in Shared.GameLogic.EngineHooks.CustomEventData) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.Emit(string, string, in Shared.GameLogic.EngineHooks.CustomEventData) : public static Shared.GameLogic.EngineHooks.AnalyticsEmitResult` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.IsAllowedKey(string) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.IsAllowedName(string) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.IsValidKey(string) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.IsValidName(string) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.IsValidToken(string) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.Validate(string, in Shared.GameLogic.EngineHooks.CustomEventData) : public static Shared.GameLogic.EngineHooks.AnalyticsRejectReason` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.AnalyticsHooks.ValidateDeclarations(System.Collections.Generic.List<string>) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CombatHooks.CalculateDamage(in Shared.GameLogic.Components.EntityState, in Shared.GameLogic.Components.EntityState) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CombatHooks.CalculateEffectDamage(in Shared.GameLogic.Components.EntityState, in Shared.GameLogic.Content.EffectSpec, in Shared.GameLogic.Components.EntityState) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CombatHooks.CalculateEffectHeal(in Shared.GameLogic.Content.EffectSpec, in Shared.GameLogic.Components.EntityState) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CombatHooks.ClampHeal(int, in Shared.GameLogic.Components.EntityState) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CombatHooks.ClampRewind(ulong, ulong, float, int, int, out ulong, out float) : public static void` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CommandHooks.Handle(uint, System.ReadOnlySpan<byte>, in Shared.GameLogic.Gameplay.CommandContext, ref Shared.GameLogic.Gameplay.CommandReply) : public static Shared.GameLogic.Gameplay.CommandOutcome` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CommandHooks.IsRegistered(uint) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CommandHooks.RateClass(uint) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CommandHooks.RateLimit(int, out int, out int) : public static void` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.ContentHooks.IsValidId(string) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.ContentHooks.LevelFor(Shared.GameLogic.Content.LevelCurve, long, int) : public static int` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.ContentHooks.Validate(Shared.GameLogic.Content.ContentDatabase, System.Collections.Generic.List<string>) : public static bool` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.ContentHooks.ValidateCatalog(Shared.GameLogic.Content.EconomyCatalog, System.Collections.Generic.List<string>) : public static bool` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.ContentHooks.ValidateCustomFields(Shared.GameLogic.Content.CustomFieldTable, System.Collections.Generic.List<string>) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.ContentHooks.ValidateMapGeometry(string, Shared.GameLogic.World.MapGeometry, System.Collections.Generic.List<string>) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.ContentHooks.ValidateVendorPoints(System.Collections.Generic.IReadOnlyList<Shared.GameLogic.Content.VendorPoint>, System.Collections.Generic.List<string>) : public static bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.AddBoolean(string, bool) : public bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.AddInteger(string, long) : public bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.AddNumber(string, double) : public bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.AddToken(string, string) : public bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.GetBoolean(int) : public readonly bool` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.GetInteger(int) : public readonly long` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.GetKey(int) : public readonly string` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.GetKind(int) : public readonly Shared.GameLogic.EngineHooks.CustomEventValueKind` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.GetNumber(int) : public readonly double` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.CustomEventData.GetToken(int) : public readonly string` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.StatusHooks.EffectiveAttack(Shared.GameLogic.Systems.StatusSet, int) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.StatusHooks.EffectiveDefense(Shared.GameLogic.Systems.StatusSet, int) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.StatusHooks.EffectiveMaxHp(Shared.GameLogic.Systems.StatusSet, int) : public static int` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.StatusHooks.EffectiveSpeed(Shared.GameLogic.Systems.StatusSet, float) : public static float` | 3 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.StatusHooks.EffectiveStat(Shared.GameLogic.Systems.StatusSet, uint, int) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.TuningHooks.AttackCooldownTicks(int) : public static int` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `method Shared.GameLogic.EngineHooks.TuningHooks.MaxBankedMovementTicks(int) : public static int` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.AllowedDataKeys : public static System.Collections.Generic.IReadOnlyList<string> { get; }` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.AllowedEventNames : public static System.Collections.Generic.IReadOnlyList<string> { get; }` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.DefaultEventEnvelopeBytes : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.EventEnvelopeBytes : public static int { get; set; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.MaxDataBytes : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.MaxDataKeys : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.MaxEventBytes : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.MaxEventNames : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.MaxKeyLength : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.MaxNameLength : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.MaxTokenLength : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.RejectSink : public static Shared.GameLogic.EngineHooks.AnalyticsRejectSink { get; set; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.AnalyticsHooks.Sink : public static Shared.GameLogic.EngineHooks.AnalyticsSink { get; set; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.CombatHooks.MaxRewindMs : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.CustomEventData.Count : public int { readonly get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.CustomEventData.MaxSlots : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.CustomEventData.Overflowed : public bool { readonly get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.StatusHooks.DefaultCapacity : public static int { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.TuningHooks.AttackRange : public static float { get; }` | 3 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `property Shared.GameLogic.EngineHooks.TuningHooks.InputDeadzoneSq : public static float { get; }` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type class Shared.GameLogic.EngineHooks.AnalyticsHooks : public static` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type class Shared.GameLogic.EngineHooks.CombatHooks : public static` | 4 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type class Shared.GameLogic.EngineHooks.CommandHooks : public static` | 1 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type class Shared.GameLogic.EngineHooks.ContentHooks : public static` | 6 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type class Shared.GameLogic.EngineHooks.StatusHooks : public static` | 5 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type class Shared.GameLogic.EngineHooks.TuningHooks : public static` | 4 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type delegate Shared.GameLogic.EngineHooks.AnalyticsRejectSink : public invoke void(string, string, Shared.GameLogic.EngineHooks.AnalyticsRejectReason)` | 3 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type delegate Shared.GameLogic.EngineHooks.AnalyticsSink : public invoke Shared.GameLogic.EngineHooks.AnalyticsEmitResult(string, string, in Shared.GameLogic.EngineHooks.CustomEventData)` | 3 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type enum Shared.GameLogic.EngineHooks.AnalyticsEmitResult : public underlying byte` | 2 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type enum Shared.GameLogic.EngineHooks.AnalyticsRejectReason : public underlying byte` | 3 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type enum Shared.GameLogic.EngineHooks.CustomEventValueKind : public underlying byte` | 3 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |
| `type struct Shared.GameLogic.EngineHooks.CustomEventData : public` | 3 | a | Engine hook: frozen signature the engine calls; the body is the customer's rule |

93 referenced: (a) 93, (b) 0, (c) 0, (g) 0; 1 shape-only.

### `Shared.GameLogic.Gameplay`

| Signature | Engine files | Class | Reason |
|---|---:|:---:|---|
| `const Shared.GameLogic.Gameplay.GameplayErrors.CapExceeded : public string = "cap_exceeded"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.InsufficientBalance : public string = "insufficient_balance"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.InvalidPayload : public string = "invalid_payload"` | 3 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.InventoryFull : public string = "inventory_full"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.LevelTooLow : public string = "level_too_low"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.NotForSale : public string = "not_for_sale"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.NotFound : public string = "not_found"` | 3 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.NotOwner : public string = "not_owner"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.OutOfRange : public string = "out_of_range"` | 3 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.RateLimited : public string = "rate_limited"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.SlotMismatch : public string = "slot_mismatch"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.Unavailable : public string = "unavailable"` | 3 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayErrors.UnknownOpcode : public string = "unknown_opcode"` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.Buy : public uint = 7` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.CatalogVersionChanged : public uint = 102` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.Equip : public uint = 3` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.FirstCustomerPush : public uint = 2000` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.FirstCustomerRequest : public uint = 1000` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.Inventory : public uint = 1` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.InventoryChanged : public uint = 100` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.LastCustomerPush : public uint = 2999` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.LastCustomerRequest : public uint = 1999` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.Pickup : public uint = 2` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.ResourcesChanged : public uint = 101` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.Sell : public uint = 8` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.ShopList : public uint = 6` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.Unequip : public uint = 4` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.GameplayOpcodes.UseItem : public uint = 5` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.ItemContainers.Bag : public string = "bag"` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `const Shared.GameLogic.Gameplay.ItemContainers.Equipped : public string = "equipped"` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.Balance() : public` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.CatalogVersionChanged() : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.CommandContext(string, string, uint, bool, Shared.GameLogic.Components.Vec3, Shared.GameLogic.Content.ContentDatabase, System.Span<byte>) : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.CommandReply(System.Span<byte>, System.Span<byte>, int) : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.InventoryChanged() : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.InventoryView() : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.ItemStack() : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.ResourceDelta() : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.ResourcesChanged() : public` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.ShopOffer() : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `ctor Shared.GameLogic.Gameplay.ShopView() : public` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.BuyRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.BuyRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.CatalogVersionChanged.ToByteArray() : public byte[]` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.CommandReply.TryGetPush(int, out uint, out System.ReadOnlySpan<byte>) : public bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.EquipRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.EquipRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.GameplayOpcodes.IsKnownRequest(uint) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.InventoryChanged.ToByteArray() : public byte[]` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.InventoryRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.InventoryRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.InventoryView.ToByteArray() : public byte[]` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.InventoryView.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.InventoryView) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.PickupRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.PickupRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.ResourcesChanged.ToByteArray() : public byte[]` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.SellRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.SellRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.ShopListRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.ShopListRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.ShopView.ToByteArray() : public byte[]` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.UnequipRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.UnequipRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `method Shared.GameLogic.Gameplay.UseItemRequest.TryRead(System.ReadOnlySpan<byte>, out Shared.GameLogic.Gameplay.UseItemRequest) : public static bool` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.Balance.Amount : public long { get; set; }` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.Balance.ResourceId : public string { get; set; }` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.BuyRequest.OfferId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.BuyRequest.VendorId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.CatalogVersionChanged.ContentHash : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.CatalogVersionChanged.Version : public ulong { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.CommandOutcome.Error : public string { get; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.CommandOutcome.IsOk : public bool { get; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.CommandReply.PushCount : public int { get; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.CommandReply.ResponseLength : public int { readonly get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.EquipRequest.InstanceId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.EquipRequest.Slot : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.InventoryChanged.View : public Shared.GameLogic.Gameplay.InventoryView { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.InventoryView.Items : public System.Collections.Generic.List<Shared.GameLogic.Gameplay.ItemStack> { get; }` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ItemStack.BagIndex : public uint { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ItemStack.Container : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ItemStack.InstanceId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ItemStack.ItemId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ItemStack.Quantity : public uint { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ItemStack.Slot : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.PickupRequest.EntityId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ResourceDelta.Delta : public long { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ResourceDelta.ResourceId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ResourcesChanged.Balances : public System.Collections.Generic.List<Shared.GameLogic.Gameplay.Balance> { get; }` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ResourcesChanged.CatalogVersion : public ulong { get; set; }` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ResourcesChanged.Items : public System.Collections.Generic.List<Shared.GameLogic.Gameplay.ItemStack> { get; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ResourcesChanged.OperationId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ResourcesChanged.Reason : public string { get; set; }` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.SellRequest.InstanceId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.SellRequest.VendorId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopListRequest.VendorId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopOffer.Cost : public System.Collections.Generic.List<Shared.GameLogic.Gameplay.ResourceDelta> { get; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopOffer.Give : public System.Collections.Generic.List<Shared.GameLogic.Gameplay.ResourceDelta> { get; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopOffer.LevelRequirement : public long { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopOffer.OfferId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopView.CatalogVersion : public ulong { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopView.Offers : public System.Collections.Generic.List<Shared.GameLogic.Gameplay.ShopOffer> { get; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.ShopView.VendorId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.UnequipRequest.Slot : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `property Shared.GameLogic.Gameplay.UseItemRequest.InstanceId : public string { get; set; }` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.Balance : public sealed` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.BuyRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.CatalogVersionChanged : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.EquipRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.GameplayErrors : public static` | 3 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.GameplayOpcodes : public static` | 5 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.InventoryChanged : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.InventoryRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.InventoryView : public sealed` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.ItemContainers : public static` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.ItemStack : public sealed` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.PickupRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.ResourceDelta : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.ResourcesChanged : public sealed` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.SellRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.ShopListRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.ShopOffer : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.ShopView : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.UnequipRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type class Shared.GameLogic.Gameplay.UseItemRequest : public sealed` | 1 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type struct Shared.GameLogic.Gameplay.CommandContext : public readonly ref` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type struct Shared.GameLogic.Gameplay.CommandOutcome : public readonly` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |
| `type struct Shared.GameLogic.Gameplay.CommandReply : public ref` | 2 | a | Command-channel opcode, payload or code shared byte-for-byte with the client (ADR-30) |

120 referenced: (a) 120, (b) 0, (c) 0, (g) 0; 0 shape-only.

### `Shared.GameLogic.Systems`

| Signature | Engine files | Class | Reason |
|---|---:|:---:|---|
| `const Shared.GameLogic.Systems.AbilityLogic.CannotCastRejection : public string = "caster cannot cast"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.AbilityLogic.CasterDeadRejection : public string = "caster is dead"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.AbilityLogic.CooldownRejection : public string = "ability on cooldown"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.AbilityLogic.MissingAimRejection : public string = "ability needs an aim point"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.AbilityLogic.MissingTargetRejection : public string = "ability needs a target"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.AbilityLogic.OutOfRangeRejection : public string = "ability target out of range"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.AbilityLogic.TargetDeadRejection : public string = "ability target is already dead"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.AbilityLogic.UnknownAbilityRejection : public string = "unknown ability"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.CombatLogic.OutOfRangeRejection : public string = "target out of range"` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Action : public uint = 128` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.ActionSeq : public uint = 256` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.FacingBrad : public uint = 64` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Hp : public uint = 4` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.MaxHp : public uint = 8` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Owner : public uint = 2048` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Speed : public uint = 32` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Stats : public uint = 4096` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Statuses : public uint = 8192` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Type : public uint = 16` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Velocity : public uint = 1024` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.X : public uint = 1` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Y : public uint = 2` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `const Shared.GameLogic.Systems.SnapshotFieldBits.Z : public uint = 512` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `ctor Shared.GameLogic.Systems.HitboxHistory(int, int, int = 200) : public` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `ctor Shared.GameLogic.Systems.MotorState(in Shared.GameLogic.Components.Vec3, float, bool) : public` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `ctor Shared.GameLogic.Systems.StatusSet() : public` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.MoveResult.Accepted : int = 1` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.MoveResult.Blocked : int = 4` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.MoveResult.Clamped : int = 2` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.MoveResult.None : int = 0` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.MoveResult.Rejected : int = 3` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusApplyResult.Added : int = 1` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusApplyResult.Refreshed : int = 3` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusApplyResult.Rejected : int = 0` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusApplyResult.Stacked : int = 2` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusTickKind.Expired : int = 3` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusTickKind.None : int = 0` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusTickKind.PeriodicDamage : int = 1` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `enumvalue Shared.GameLogic.Systems.StatusTickKind.PeriodicHeal : int = 2` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorParams.CapsuleHeight : public float` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorParams.CapsuleRadius : public float` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorParams.Gravity : public float` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorParams.JumpSpeed : public float` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorParams.MaxSlopeRise : public float` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorParams.StepHeight : public float` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorState.Grounded : public bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorState.Position : public Shared.GameLogic.Components.Vec3` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.MotorState.VelocityZ : public float` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.ProjectileState.Position : public Shared.GameLogic.Components.Vec3` | 3 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.ProjectileState.Radius : public float` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.ProjectileState.RemainingRange : public float` | shape | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `field Shared.GameLogic.Systems.ProjectileState.Velocity : public Shared.GameLogic.Components.Vec3` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.AbilityLogic.CooldownUntil(Shared.GameLogic.Content.AbilityDefinition, ulong) : public static ulong` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.AbilityLogic.ValidateCast(in Shared.GameLogic.Components.EntityState, Shared.GameLogic.Content.AbilityDefinition, in Shared.GameLogic.Components.EntityState, bool, in Shared.GameLogic.Components.Vec2, ulong, Shared.GameLogic.Systems.StatusSet) : public static string` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.ActionStateLogic.Advance(ref Shared.GameLogic.Components.EntityAction, ref uint, Shared.GameLogic.Components.EntityAction) : public static bool` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.ActionStateLogic.IsRetriggerable(Shared.GameLogic.Components.EntityAction) : public static bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.CharacterMotor.Step(in Shared.GameLogic.Systems.MotorState, float, float, bool, float, float, Shared.GameLogic.World.MapGeometry, in Shared.GameLogic.Systems.MotorParams, out Shared.GameLogic.Systems.MotorState) : public static Shared.GameLogic.Systems.MoveResult` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.CombatLogic.HandleDeath(ref Shared.GameLogic.Components.EntityState) : public static bool` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.CombatLogic.ValidateAttack(in Shared.GameLogic.Components.EntityState, in Shared.GameLogic.Components.EntityState, ulong) : public static string` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.HitboxHistory.BeginTick(ulong) : public void` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.HitboxHistory.Record(ulong, int, in Shared.GameLogic.Components.Vec3) : public bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.HitboxHistory.TryGetAt(int, ulong, float, out Shared.GameLogic.Components.Vec3) : public bool` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.MovementSystem.DeltaTimeForTickRate(int) : public static float` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.MovementSystem.ResolveDirection(float, float, out Shared.GameLogic.Components.Vec2) : public static Shared.GameLogic.Systems.MoveResult` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.ProjectileLogic.SegmentCapsuleHit(in Shared.GameLogic.Components.Vec3, in Shared.GameLogic.Components.Vec3, float, in Shared.GameLogic.Components.Vec3, float, float, out float) : public static bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.ProjectileLogic.Spawn(in Shared.GameLogic.Components.Vec3, in Shared.GameLogic.Components.Vec3, float, float, float, out Shared.GameLogic.Systems.ProjectileState) : public static bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.ProjectileLogic.Step(in Shared.GameLogic.Systems.ProjectileState, float, Shared.GameLogic.World.MapGeometry, out Shared.GameLogic.Systems.ProjectileState, out bool) : public static bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.StatusSet.Apply(Shared.GameLogic.Content.StatusDefinition, ulong, string) : public Shared.GameLogic.Systems.StatusApplyResult` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.StatusSet.Clear() : public void` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.StatusSet.CopyTo(System.Span<Shared.GameLogic.Components.StatusEffectData>) : public int` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.StatusSet.GetAt(int) : public Shared.GameLogic.Systems.StatusInstance` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.StatusSet.Remove(uint) : public bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.StatusSet.Tick(ulong, System.Span<Shared.GameLogic.Systems.StatusTickResult>) : public int` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `method Shared.GameLogic.Systems.StatusSet.TryGet(uint, out Shared.GameLogic.Systems.StatusInstance) : public bool` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.MotorParams.Default : public static Shared.GameLogic.Systems.MotorParams { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusInstance.Definition : public Shared.GameLogic.Content.StatusDefinition { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusInstance.Stacks : public int { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusInstance.StatusId : public uint { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusSet.CanAct : public bool { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusSet.CanMove : public bool { get; }` | 3 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusSet.Count : public int { get; }` | 5 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusTickResult.Amount : public int { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusTickResult.Kind : public Shared.GameLogic.Systems.StatusTickKind { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusTickResult.SourceId : public string { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `property Shared.GameLogic.Systems.StatusTickResult.StatusId : public uint { get; }` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.AbilityLogic : public static` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.ActionStateLogic : public static` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.CharacterMotor : public static` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.CombatLogic : public static` | 3 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.HitboxHistory : public sealed` | 3 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.MovementSystem : public static` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.ProjectileLogic : public static` | 2 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type class Shared.GameLogic.Systems.SnapshotFieldBits : public static` | 1 | a | Snapshot delta field bits the server encoder and client merger must agree on (wire) |
| `type class Shared.GameLogic.Systems.StatusSet : public sealed` | 7 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type enum Shared.GameLogic.Systems.MoveResult : public underlying int` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type enum Shared.GameLogic.Systems.StatusApplyResult : public underlying int` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type enum Shared.GameLogic.Systems.StatusTickKind : public underlying int` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type struct Shared.GameLogic.Systems.MotorParams : public` | 3 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type struct Shared.GameLogic.Systems.MotorState : public` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type struct Shared.GameLogic.Systems.ProjectileState : public` | 3 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type struct Shared.GameLogic.Systems.StatusInstance : public readonly` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |
| `type struct Shared.GameLogic.Systems.StatusTickResult : public readonly` | 1 | a | Simulation entry point or state type the engine calls with frozen 'in'/'ref'/'out' signatures |

93 referenced: (a) 93, (b) 0, (c) 0, (g) 0; 9 shape-only.

### `Shared.GameLogic.World`

| Signature | Engine files | Class | Reason |
|---|---:|:---:|---|
| `ctor Shared.GameLogic.World.HeightField(float, float, float, int, int, float[]) : public` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `ctor Shared.GameLogic.World.MapGeometry(in Shared.GameLogic.Components.MapBounds, Shared.GameLogic.World.HeightField, Shared.GameLogic.World.StaticBox[], Shared.GameLogic.World.SpawnPoint[], Shared.GameLogic.World.Portal[]) : public` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `ctor Shared.GameLogic.World.Portal(string, in Shared.GameLogic.Components.Vec3, float, float, string, string) : public` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `ctor Shared.GameLogic.World.SpawnPoint(string, in Shared.GameLogic.Components.Vec3) : public` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `ctor Shared.GameLogic.World.StaticBox(float, float, float, float, float, float) : public` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.Portal.Height : public readonly float` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.Portal.Name : public readonly string` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.Portal.Position : public readonly Shared.GameLogic.Components.Vec3` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.Portal.Radius : public readonly float` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.Portal.TargetMapId : public readonly string` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.Portal.TargetSpawn : public readonly string` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.SpawnPoint.Name : public readonly string` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.SpawnPoint.Position : public readonly Shared.GameLogic.Components.Vec3` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.StaticBox.MaxX : public readonly float` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.StaticBox.MaxY : public readonly float` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.StaticBox.MaxZ : public readonly float` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.StaticBox.MinX : public readonly float` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.StaticBox.MinY : public readonly float` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `field Shared.GameLogic.World.StaticBox.MinZ : public readonly float` | shape | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `method Shared.GameLogic.World.MapGeometry.FindSpawn(string, out Shared.GameLogic.World.SpawnPoint) : public bool` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `method Shared.GameLogic.World.MapGeometry.Flat(in Shared.GameLogic.Components.MapBounds) : public static Shared.GameLogic.World.MapGeometry` | 4 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `method Shared.GameLogic.World.MapGeometry.SupportHeight(float, float, float, float) : public float` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `property Shared.GameLogic.World.MapGeometry.Bounds : public Shared.GameLogic.Components.MapBounds { get; }` | 4 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `property Shared.GameLogic.World.MapGeometry.Boxes : public System.ReadOnlySpan<Shared.GameLogic.World.StaticBox> { get; }` | 2 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `property Shared.GameLogic.World.MapGeometry.HeightField : public Shared.GameLogic.World.HeightField { get; }` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `property Shared.GameLogic.World.MapGeometry.Portals : public System.ReadOnlySpan<Shared.GameLogic.World.Portal> { get; }` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `property Shared.GameLogic.World.MapGeometry.Spawns : public System.ReadOnlySpan<Shared.GameLogic.World.SpawnPoint> { get; }` | 1 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `type class Shared.GameLogic.World.HeightField : public sealed` | 2 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `type class Shared.GameLogic.World.MapGeometry : public sealed` | 7 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `type struct Shared.GameLogic.World.Portal : public readonly` | 2 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `type struct Shared.GameLogic.World.SpawnPoint : public readonly` | 3 | a | Map geometry schema or collision query shared by server and client (ADR-28) |
| `type struct Shared.GameLogic.World.StaticBox : public readonly implements System.IEquatable<Shared.GameLogic.World.StaticBox>` | 3 | a | Map geometry schema or collision query shared by server and client (ADR-28) |

23 referenced: (a) 23, (b) 0, (c) 0, (g) 0; 9 shape-only.

<!-- END GENERATED: sgl-engine-inventory -->
