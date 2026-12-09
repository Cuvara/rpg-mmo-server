# GameServer .NET Module — Agent Instructions

**Role**: GameServer .NET Engineer
**Module**: `backend/gameserver-dotnet`
**Language**: C# / .NET 10

## Structure

- `Shared.GameLogic/` — Pure C# game logic library (shared with Unity client)
- `GameServer/` — Server application (.NET 10 console, NativeAOT)
- `GameServer.Tests/` — xUnit test suite
- `docs/` — Module documentation (README, DESIGN)
- `docs/SGL-ENGINE-CONTRACT.md` — which `Shared.GameLogic` members the engine depends on (classes a/b/c), the engine hooks, the compat baseline and stub gate in `Shared.GameLogic.Contract/` and `GameServer.Tests/Contract/`, and how to update them (ADR-35)

## Commands

```bash
# Build entire solution
dotnet build

# Build release
dotnet build -c Release

# Run tests
dotnet test

# Run tests with output
dotnet test --verbosity normal

# Regenerate the SGL engine contract baseline and the doc tables (docs/SGL-ENGINE-CONTRACT.md).
# Needed only for an intentional contract change or to refresh the informational doc tables;
# ordinary GameServer edits do not require it (the Contract tests stay green without it).
SGL_CONTRACT_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract"

# Run server locally
dotnet run --project GameServer -- --addr=:9000 --map-id=map_01

# Publish NativeAOT binary
dotnet publish GameServer/GameServer.csproj -c Release -o ./publish

# Docker build (from backend/ directory)
docker build -f deploy/docker/Dockerfile.gameserver-dotnet -t rpg-mmo/gameserver-dotnet:dev .
```

## Key Constraints

- Wire protocol MUST match Go gateway exactly (4-byte BE length + JSON, snake_case fields)
- The gameplay hop is **KCP over UDP only** (ADR-32): the server listens on a UDP port,
  `GAMESERVER_TRANSPORT` unset or `kcp` is the only accepted value, the registry always says
  `kcp`. There is no TCP gameplay listener — do not add one back as a fallback
- Tests that talk to an in-process server dial KCP with `GameServer.Tests/Infrastructure/KcpTestClient`
  (not `TcpClient`); network adversity goes through the UDP `AdversityProxy`
- `Shared.GameLogic` MUST have zero Unity dependencies (standard .NET 10 class library)
- `Shared.GameLogic` MUST NOT contain server-specific code (no networking, persistence, logging)
- **Engine hooks are the only way `GameServer/` reaches game rules** (ADR-35). Rules (damage and
  heal formulas, status stat math, tuning values, content, catalog and map validation, level
  lookup) are called through the static classes in `Shared.GameLogic/EngineHooks/`
  (`CombatHooks`, `StatusHooks`, `TuningHooks`, `ContentHooks`), never through the class (b)
  rule members directly (`GameConstants` values, `CombatLogic.CalculateDamage`,
  `AbilityLogic.Calculate*`/`ClampHeal`, `HitboxHistory.ClampRewind`/`MaxRewindMs`,
  `StatusSet.Effective*`/`DefaultCapacity`, `ContentValidation`, `EconomyLevels`,
  `MapGeometryValidation`). Class (a) entry points such as `CombatLogic.ValidateAttack` and
  `AbilityLogic.ValidateCast` stay direct calls. Hook signatures are frozen and hook
  values are static members, never `const`. A new rule call from the engine needs a new hook:
  add it in `Shared.GameLogic/EngineHooks/` (additive, so an engine contract MINOR bump in
  `tools/sgl-template/engine-contract-version`), classify it (a) in
  `Shared.GameLogic.Contract/classification.tsv` and regenerate the baseline. The always-on
  `StubProofGateTests` fails until you do, listing the compile errors. Server-only defaults
  (AOI radius, keyframe interval, default map size) go to `GameServer/Server/ServerDefaults.cs`,
  not to SGL. `GameConstants.DefaultTickRate` is the one shared constant the engine still reads
- Tick loop MUST NOT do synchronous I/O (persistence is async background task)
- No allocations in hot paths (tick loop, snapshot broadcast, input processing)
- All public APIs need XML doc comments
- NativeAOT compatible — no reflection-based serialization, no dynamic assembly loading
- System.Text.Json with source generators for AOT-safe serialization
- Logging: stdout is **one JSON object per line and nothing else** (`GAMESERVER_LOG_FORMAT`,
  default `json`; `text` is for local reading). Never write to stdout directly
  (`Console.WriteLine`, `Console.Out`): log through an `ILogger`, and create any new
  `ILoggerFactory` with `ServerLogging.CreateFactory` (`GameServer/Observability/Logging/`)
  so level, format and the `game`/`map_id`/`server_id` fields stay uniform
- No log calls per tick (or per input/snapshot) at the default level; log state changes
  and errors, and guard anything costly with `IsEnabled`
- All comments, notes, and code in English

## Testing

- Unit tests for shared logic (movement, combat, validation, AOI)
- Unit tests for server systems (world state, connection handling, protocol)
- Integration tests for full tick loop + client simulation
- All tests must pass before merge (CI enforces this)

### Dependency-gated tests MUST skip, never silently pass

A test that cannot run because an external dependency is missing (docker, postgres,
redis, a file outside the repo tree) **must report as SKIPPED**. Never write:

```csharp
[Fact]
public void Thing()
{
    if (!_fixture.Available) { Console.WriteLine("[SKIP] ..."); return; }  // ❌ recorded as PASSED
```

An early `return` is a *soft skip*: xUnit records the test as **passed**, so a run
with docker down reports the same `Passed: 287, Skipped: 0` as a full run. Absence
of coverage becomes indistinguishable from full coverage — the same failure mode
that once let an empty integration suite report green for weeks.

Use `Xunit.SkippableFact` instead — `[SkippableFact]` / `[SkippableTheory]` plus
`Skip.If(...)` / `Skip.IfNot(...)`, or the fixture helpers
`PostgresFixture.SkipUnlessAvailable()` / `RedisFixture.SkipUnlessAvailable()`:

```csharp
[SkippableFact]
public void Thing()
{
    _pg.SkipUnlessAvailable(nameof(Thing));   // ✅ real skip, shows in the summary
```

The inverse is equally wrong: never skip unconditionally, and never soften an
assertion to make a test "pass" without its dependency. A test that skips when it
could have run is the same lie in the other direction.

### Not every missing dependency is an absent dependency

`SkipUnlessAvailable` distinguishes **two** states, and only one of them skips:

| State | Behaviour |
|-------|-----------|
| No docker daemon answers `docker version` | **Skip.** Genuinely absent — a box without docker cannot run these. |
| Docker answered, but the container never became usable | **Fail.** Infrastructure failure, not a missing dependency. |

The second used to skip, reporting `docker unavailable, no redis to test against`
for runs where docker was plainly available and only the container readiness probe
had timed out under load. The effect was 11 registry tests disappearing from a
green run while naming a cause that had not happened — the same coverage hole a
soft `return` produces, reached by a different route (issue #175). If the coverage
was expected to run and nothing is actually absent, fail; do not launder it into a
skip.

Related: any readiness or liveness deadline in the test suite must be measured
with `Stopwatch`, never `DateTime.UtcNow`. This host's `CLOCK_REALTIME` runs
10-17% fast and has been observed stepping backwards (#153), so a wall-clock
budget silently shrinks under exactly the load it exists to tolerate.

Verify both directions when touching this: with docker up the suite reports
`Skipped: 0`; with docker off `PATH` it reports a non-zero `Skipped:` and a
correspondingly lower `Passed:`. CI (ubuntu-latest) always has docker, so any skip
there is a real signal, not background noise.

## Dependencies

- `System.Text.Json` — JSON serialization (AOT-compatible with source generators)
- `Microsoft.Extensions.Logging` — Structured logging
- `xunit` — Test framework
- `Microsoft.CodeAnalysis.CSharp` `[4.14.0]` — test-only (GameServer.Tests), SGL contract inventory
- No other external dependencies (keep the dependency tree minimal)
