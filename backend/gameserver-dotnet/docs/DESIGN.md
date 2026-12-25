# Design Decisions

## Why C# for GameServer

The primary motivation is **shared game logic** between server and client:

- The Unity DOTS client and the .NET server both reference `Shared.GameLogic`,
  a pure C# library with zero Unity dependencies.
- Client prediction accuracy improves when the same code runs on both sides —
  movement validation, combat formulas, and cooldown checks produce identical
  results, reducing reconciliation frequency.
- A single language for the gameplay team reduces context-switching between
  Go and C# when implementing new skills, items, or mechanics.

The Go gateway remains unchanged. It assigns a client to whichever backend is
allocated by Agones and hands back a join token; the client then connects to that
server directly, so the gateway never sees gameplay traffic (see
`backend/docs/ARCHITECTURE-DECISIONS.md`, ADR-3). The wire protocol is identical.

## Shared.GameLogic Constraints

These constraints exist so the library compiles cleanly in both a standard
.NET 10 project and in **Unity 6**, which consumes these files as *source*
through a UPM git dependency rather than as a compiled assembly (ADR-10):

- **Zero Unity dependencies** — must compile as a standard .NET class library.
  No `UnityEngine`, `Unity.Mathematics`, or `Unity.Collections` references.
- **Zero ECS dependencies** — no `Arch.Core` type in any signature either. Arch
  is the server's storage choice; the rules must not be coupled to it (ADR-10).
- **No server-specific code** — no networking, no persistence, no logging
  framework. The server wraps shared logic with its own I/O layer.
- **All game constants centralized** — damage formulas, speed caps, cooldown
  durations, AOI radius — all live in `Shared.GameLogic` so both sides agree.
  The AOI radius is the exception worth naming: `GameConstants.DefaultAoiRadius`
  is the DEFAULT, and the effective value is a deployment setting
  (`GAMESERVER_AOI_RADIUS`). It is server-only either way — it filters what a
  client is told, never what a client computes — so nothing about it has to agree
  across the boundary.
- **Value types (struct) for performance** — hot-path data structures are
  structs to avoid GC pressure, which matters for both server tick loops and
  Unity DOTS jobs.
- **No allocations in hot paths** — methods called per-tick must not allocate
  heap objects. Use `Span<T>`, stackalloc, or pre-allocated buffers.
- **Only IEEE-exact float operations** — `+ - * /`, comparison, and
  `MathF.Min/Max/Abs/Sqrt`. Transcendentals (`Sin`, `Cos`, `Atan2`, `Pow`,
  `Exp`), `double`, `System.Random` and wall-clock reads are barred: their
  results are implementation-defined and the two sides run different compilers
  on different architectures (NativeAOT x64 server, IL2CPP ARM64 client).
  Adding one is an amendment to ADR-10, not a review comment.

### What Unity's compiler forces on this code

Unity 6's C# compiler is **C# 9** and has neither implicit usings nor
System.Text.Json. Because the client compiles the source, the *server* build is
what has to catch a violation — the alternative is the client discovering it at
package-import time. Three project settings make that happen, and they are load
bearing:

| Setting | Value | Why |
|---|---|---|
| `TargetFrameworks` | `netstandard2.1;net10.0` | The netstandard build proves nothing in the library reaches past Unity's runtime profile. No polyfill is needed — `MathF.Min/Max/Abs/Sqrt`, `HashCode.Combine`, `float.IsFinite` and `Span<T>` are all in netstandard2.1 |
| `LangVersion` | `9.0` | Rejects C# 10+ syntax the client cannot compile. This is why the namespaces here are block-scoped: file-scoped `namespace X;` is C# 10 |
| `ImplicitUsings` | `disable` | Unity has no implicit usings, so every file writes its own. A missing `using System;` now fails the server build |

`InputData` / `SnapshotData` carry no `System.Text.Json` attributes. They are
**simulation** types, not wire types: since ADR-9 the generated Protobuf classes
are the server's only message types, and the legacy JSON path is a hand-written
`Utf8JsonWriter` codec over *those*. Nothing serializes these two.

### Packaging for Unity

`Shared.GameLogic/` doubles as a UPM package root: `package.json`
(`com.rpgmmo.shared-gamelogic`, no dependencies) plus
`Shared.GameLogic.asmdef`. The client consumes it as a git dependency with a
`?path=` subfolder reference pinned to a tag — the same mechanism the Unity
project already uses for `com.company.build-pipeline`:

```
https://github.com/<org>/rpg-mmo-server.git?path=/backend/gameserver-dotnet/Shared.GameLogic#sgl-v0.1.0
```

Tags are `sgl-vX.Y.Z`, and `package.json`'s `version` must be bumped in the
commit that is tagged — a tag whose `package.json` still says the old version
gives the client a package that misreports itself, silently.

The asmdef declares `"noEngineReferences": true` and an empty `references` list,
which makes ADR-10's zero-engine-dependency rule a compile error on the client
rather than a review convention. It also bounds what Unity compiles: without an
asmdef the sources would join the default assembly and lose all dependency
control.

Two build systems now read this folder. MSBuild's `Compile` glob takes the 11
`.cs` files and treats `package.json`/`.asmdef` as `None`; Unity compiles every
`.cs` under the package root, which is safe only because `bin/` and `obj/` are
gitignored and a git fetch never delivers them. Consuming the package by local
path into a *built* working tree would feed Unity the generated
`AssemblyInfo.cs` and fail on duplicate assembly attributes — use the git URL.

### Golden vectors

`Shared.GameLogic/GoldenVectors/` holds committed
`(state, input, dt) → expected state` fixtures — 77 cases across `vec2.json`,
`movement.json`, `combat.json` and `validation.json`. They are replayed by
`GameServer.Tests/Golden/` and, from the same files at the same package-relative
path, by the client's Unity Test Runner. That is the mechanism that makes
"shared logic" mean shared *behaviour* rather than a shared file.

`vec2.json` exists separately because the three `MathF.Sqrt` call sites
(`Vec2.Magnitude`, `Vec2.Distance`, `MovementSystem.ResolveDirection`) are where
a NativeAOT-x64 / IL2CPP-ARM64 divergence appears first, and two of them are not
reachable from a behaviour vector: `Vec2.Magnitude`/`Normalized` have no caller
inside the library, and `Vec2.Distance` only formats the out-of-range error
message. The movement vectors additionally cover both sides of the magnitude-1
branch — the test that decides whether `Sqrt` runs at all.

Format constraints (fixed by ADR-10, both readers must agree):

- Floats are stored as **IEEE-754 bit patterns** (`"x": "0x40551EB8"`) and
  compared with `BitConverter.SingleToInt32Bits`. Decimal text does not
  round-trip identically through two serializers, and a tolerance comparison
  would not test the property the vectors exist to protect.
- The top level is an object (`{"cases": [...]}`) and cases are flat, public
  fields only — the subset Unity's built-in `JsonUtility` reads, so the client
  needs no JSON package. `FixtureShapeIsUnityJsonUtilityCompatible` enforces it.
- Expected values are **generated by running the implementation**, never hand
  computed: `GOLDEN_REGEN=1 dotnet test --filter Regenerate`.
  `CommittedFixturesAreUpToDate` fails the build if the committed files drift
  from what the current code produces, so a behavioural change shows up as a
  fixture diff in the same PR — which is exactly the review signal that the
  client's prediction changed.

## Client-side chat filter (2026-12-22)

`Shared.GameLogic/Chat/` holds a pure chat filter, exposed through the hook
`EngineHooks/ChatHooks` (ADR-35 shape: static class, frozen signature, default body
delegates to the rule). Decision record: ADR-37 decision 6.

### Authoritative versus advisory

The Nakama Go word list is the authoritative filter. Only it decides what other players
receive. The SGL filter is advisory and client-side: the client pre-checks a message before
send and can filter what it displays. The game server engine does not call it, so it has no
line in the contract baseline and no rule in `classification.tsv`. The SGL default word list
is empty; a customer supplies words through `ChatFilterRules`.

### Algorithm

`ChatFilter.Filter(text, rules, out filtered)`:

1. Null `text` is rejected as empty. Null `rules` throws `ArgumentNullException`.
2. Trim leading and trailing whitespace and control chars.
3. An empty range is `RejectedEmpty`.
4. A trimmed length above `MaxLength` is `RejectedTooLong`. A message of exactly `MaxLength` passes.
5. Control chars inside the range read as a space.
6. Scan for blocked words, longest first. A match is case-folded per char
   (`char.ToLowerInvariant`) and needs a non-letter-or-digit boundary on both sides.
7. A match with action `Reject` gives `RejectedBlockedWord`. With `Mask`, each char of the
   match becomes `MaskChar` (default `*`).
8. No change gives `Clean` and returns the same string instance. Any change gives `Modified`.

### The 200 cap

`ChatFilterRules.DefaultMaxLength` is 200 UTF-16 code units. It must equal the cap in the
authoritative Nakama chat hook. If the two differ, a message the client accepts is rejected by
the server, or the reverse. Change both together.

### Allocation

The `Clean` path allocates nothing: no `ToLower` on the string, no substring, no arrays, no
LINQ, no closures. Only the `Modified` path builds one new string.

### Limitations

- No NFC or NFKC normalisation. Composed and decomposed forms of one letter compare unequal.
- No leetspeak or homoglyph handling (`a55` does not match `ass`).
- Length and masking count UTF-16 code units, not grapheme clusters. A surrogate pair counts
  as two, and masking one replaces both halves.
- Whole-word matching only: `ass` does not match inside `class`.

## Performance

### NativeAOT

The `GameServer` project publishes with `<PublishAot>true</PublishAot>`. This
produces a single native binary with:

- No JIT warmup — consistent tick timing from the first frame
- ~30-45 MB baseline memory (vs ~80-120 MB with CoreCLR JIT)
- Faster cold start (important for Agones pod scaling)
- Smaller container image (Alpine runtime-deps only, no SDK)

### Server GC

`<ServerGarbageCollection>true</ServerGarbageCollection>` is enabled. Server GC
uses dedicated threads and larger generations, trading memory for lower pause
times — the right tradeoff for a tick-loop server.

### Concurrency

- `ReaderWriterLockSlim` protects the world state (same pattern as Go's
  `sync.RWMutex`). The tick loop takes a write lock; snapshot reads and
  connection handlers take read locks. Arch's `World` is not thread-safe, so this
  lock is load-bearing rather than incidental — see "Entity storage: Arch ECS".
- `Channel<T>` (bounded) for per-connection send queues. Back-pressure drops
  messages for slow clients rather than letting buffers grow unbounded.
- The tick loop itself is synchronous and never awaits I/O. Persistence is
  dispatched to a background task on a configurable interval (30-60s).

### Windows timer resolution

Production runs Linux; developers and native-Windows soak hosts do not. A Windows process
that has not requested a finer timer wakes from a sleep on the 15.625 ms system quantum, so
a sleep-then-spin loop overshoots its deadline and issues ticks on quantum boundaries (98.4%
of 4-tick snapshot intervals at 62.5 or 78.1 ms, stdev 6.9 ms; Linux 0.4 ms). `TickLoop`
therefore sleeps through `TickSleeper`, which on Windows waits on a private
`CREATE_WAITABLE_TIMER_HIGH_RESOLUTION` timer (Windows 10 1803+) to 0.25 ms before the
deadline (100 ns precision), and spins the remainder with `SpinOnce(sleep1Threshold: -1)`
because `Thread.Sleep(1)` has the same quantum; the spin is bounded by that 0.25 ms. This was
chosen over `timeBeginPeriod(1)` because it does not change the system-wide timer. On Linux,
or where the timer cannot be created, the previous `WaitOne(ms - 1)` + `SpinOnce()` code path
is used unchanged. `TickPacingCpuTests` (all OSes) bounds idle process CPU per tick; set
`TICK_CPU_BENCH_TICKS=2400` for a reference run (it prints `cpu_us_per_tick`).
`TickPacingWindowsTests` (Windows-only, skipped elsewhere) guards it: stdev of 4-tick
intervals must be under 1.5 ms (best of three attempts, to absorb CI stalls; the unfixed
loop measures ~6.9 ms every attempt).

### Invariant Globalization

`<InvariantGlobalization>true</InvariantGlobalization>` is set. The game server
does not need locale-aware string formatting or collation. This reduces binary
size and avoids locale-dependent behavior across deployment environments.

## Wire Protocol Compatibility

The C# server produces byte-identical wire output to the Go server:

- **Same framing**: 4-byte big-endian length prefix + UTF-8 JSON payload.
- **Same message type numbering**: `1 = join`, `2 = join_ack`, etc.
- **Same field naming**: `snake_case` in JSON (configured via
  `JsonNamingPolicy.SnakeCaseLower` in System.Text.Json).
- **Same numeric precision**: `float` (32-bit) for coordinates, matching Go's
  `float32`.
- **Binary compatible**: The Go gateway performs no server-type detection. It
  forwards bytes opaquely. An Agones fleet can mix Go and C# game servers.

## Movement Model (2026-08-05)

### What it replaced

The first C# port carried the Go MVP's model verbatim: `move_x`/`move_y` were a
**displacement**, applied as `position += (move_x, move_y)` once per received input
message, with a per-message cap of `MaxMovePerTick (5.0) * Speed`. Three problems:

1. **Speed scaled with packet rate.** Every input message moved the entity, and the
   tick loop applied *all* buffered inputs in one tick. Sending 10 inputs per tick
   moved 10x further — a speed hack that required no malformed packet at all.
2. **Diagonals were faster.** `(1,1)` moved `sqrt(2)` ≈ 1.414 units against `(1,0)`'s
   1.0, so holding two keys was strictly better than one.
3. **Not simulatable client-side.** With displacement-per-message there is no
   timestep, so the Unity client had nothing to integrate and could not predict.

### What it is now

`Shared.GameLogic.Systems.MovementSystem` implements a fixed-timestep model:

```
direction = clamp(input, |v| <= 1)          // normalize when |v| > 1
position += direction * speed * dt          // dt = 1 / tickRate
position  = mapBounds.Clamp(position)
```

- **`move_x`/`move_y` are a direction, not a displacement.** The wire format is
  unchanged (same fields, same types, same framing) — only the semantics changed.
  Magnitudes below 1 are preserved so analog sticks give proportional speed.
- **Diagonal == cardinal.** Any vector with magnitude > 1 is normalized, so raw
  keyboard `(1,1)` becomes `(0.707, 0.707)` and travels exactly as far as `(1,0)`.
- **`EntityState.Speed` is world units per second** (previously a per-tick
  displacement multiplier). Default player speed moved from `1.0` to `5.0` u/s,
  which reproduces the old effective cap of 5 units of travel per second while
  making the number mean something physical.
- **Map bounds.** `MapBounds` is an axis-aligned rectangle, default 1000x1000
  centered on the origin (players spawn at `(0,0)`), configurable per server with
  `--map-width` / `--map-height`. Clamping is per-axis, so a player pressed against
  a wall keeps sliding along it instead of stopping dead. Positions loaded from the
  player store are clamped on join, so a map resize cannot leave an entity outside.
- **Tick-rate independence.** Because `dt = 1/tickRate`, a server at 10Hz and one at
  15Hz move a player the same distance per wall-clock second. Tick rate is now a
  smoothness knob, not a balance knob.

### Input buffering: latest-wins, not accumulate

The old loop applied **every** buffered input each tick. The new loop coalesces:
per player, only the newest input (highest client tick) performs the movement
integration; superseded inputs are still processed for their attack payload, which
has its own cooldown gate.

Rationale — accumulating N inputs into one tick would multiply displacement by N and
resurrect exactly the exploit this rework removes. Latest-wins makes travel a pure
function of wall-clock time and speed, and it matches what the client predicts (a
client also integrates one input per fixed step). The cost is that inputs produced
faster than the tick rate are dropped for movement purposes; that is intended —
input rate above the simulation rate carries no additional authority.

`LastInputTick` still tracks the newest processed input and is echoed for
reconciliation, so a client can identify which input the authoritative position
corresponds to.

### Validation (enum, never exceptions)

`MoveResult` is returned by value — a hostile packet must not allocate an exception
inside the tick loop:

| Result     | Condition                                            | Server action        |
|------------|------------------------------------------------------|----------------------|
| `None`     | vector inside the deadzone                            | no-op                |
| `Accepted` | `\|v\| <= 1`                                          | integrate as-is      |
| `Clamped`  | `1 < \|v\| <= MaxInputMagnitude (1.5)`                | normalize, integrate |
| `Rejected` | NaN / infinity / `\|v\| > 1.5`                        | log at Debug, drop   |
| `Blocked`  | entity dead, `speed <= 0`, or `dt <= 0`               | no-op                |

`MaxInputMagnitude = 1.5` is chosen so an honest client sending raw diagonal input
(magnitude 1.414) is clamped rather than punished, while anything wilder is dropped.
`dt` is additionally capped at `MaxDeltaTime = 0.5s` so a stalled process cannot
produce a teleport on resume. `MovementSystem.IsDisplacementLegal` provides the
displacement audit (`distance <= speed * dt * 1.05`) for validating client-reported
positions during reconciliation.

### Unity client prediction reuse

`MovementSystem` is pure: static methods over structs, no randomness, no
`DateTime`, no allocations, no collections — `dt` is always a parameter. The Unity
DOTS client compiles the same `Shared.GameLogic` sources (ADR-10: source, not a
DLL, so IL2CPP never has to swallow a netstandard assembly) and calls the identical
`ResolveDirection` / `Integrate` for local prediction, so a predicted position and
the server's authoritative position agree given the same input, speed and `dt`.
The planned client loop:

1. On each fixed step, sample input, call `ResolveDirection` + `Integrate`, render
   the predicted position immediately, and push `(tick, direction)` to a local ring
   buffer alongside the input sent to the server.
2. On each snapshot, look up the entry for `LastInputTick`. If the predicted
   position matches the authoritative one within epsilon, discard the acked history.
3. Otherwise snap to the authoritative position and replay the unacked inputs
   through `Integrate` — the rewind/replay step, cheap because it is the same
   deterministic function.

The prerequisite for step 2/3 is that snapshots carry the acked input tick per
entity; that is the next piece of work on the wire format.

## Player State Persistence (2026-08-05)

### What it replaced

The Go game server persisted player state through
`shared/storage/pgstore.PostgresPlayerStore`. The C# migration shipped with only
`MemoryPlayerStore`, so every restart silently wiped player state while the
`rpg-postgres-game` container sat idle with nothing writing to it. The Go
package is now orphaned; `GameServer/Persistence/PostgresPlayerStore.cs` is a
direct port of its semantics.

### Npgsql, and why no ORM

`Npgsql` 10.0.3 is the only new dependency. It is the reference PostgreSQL
driver for .NET and is annotated for trimming and NativeAOT.

The AOT constraint drives the entire shape of the store: `PublishAot` is on, so
anything resolved by reflection at runtime is unsafe. The store therefore uses
raw `NpgsqlCommand` objects, parameters with an explicit `NpgsqlDbType`, and
positional reader accessors (`GetString(0)`, `GetFloat(2)`, ...). There is no
ORM, no `[Table]`/`[Column]` mapping, no anonymous-type projection and no
runtime type inference — every access path is statically resolvable. Dapper or
EF Core would each reintroduce reflection-based materialisation.

Connections are pooled through a single `NpgsqlDataSource` built once at boot.
Every command carries an explicit `CommandTimeout` (5s for queries, 30s for the
migration) so a stalled database can never wedge the async saver.

### Upsert, not read-modify-write

`SavePlayerAsync` is a single `INSERT ... ON CONFLICT (user_id) DO UPDATE` that
also refreshes `updated_at`. The async batch saver can call it unconditionally
for every player each cycle with no prior existence check, no transaction, and
no read round-trip — one statement per player per save tick. `LoadPlayerAsync`
returns `null` for a missing row, matching `MemoryPlayerStore`, so join
handling needs no store-specific branch.

Persistence stays off the tick thread: `AsyncSaver` runs as its own background
task, and a save failure increments
`gameserver_player_saves_total{status="error"}` instead of propagating into the
simulation.

### Removal-save burst handling (2026-12-14, #545)

`AsyncSaver.SavePlayerAsync` captures the `EcsWorld.PlayerPersistView` and character
binding once, before it waits asynchronously on a semaphore. The snapshot survives
entity removal, a character-session unbind or replacement, and every retry. The worker
slot covers the whole retry sequence, including backoff. Periodic sweeps and their
health evaluation keep their existing single-attempt semantics.

`GAMESERVER_SAVE_CONCURRENCY` defaults to 4. A removal save gets at most 5 attempts:
250, 500, 1000 and 2000 ms retry delays with 80..100% jitter, a 4 s individual cap,
and at most 3.75 s extra backoff in total (database I/O and queueing are additional).
Tests inject the delay and jitter source. Each failed attempt increments the existing
save-error counter; each retry increments `gameserver_player_save_retries_total`.
Giving up logs at Error with player id, attempt count and last exception, increments
`gameserver_player_saves_failed_total`, and mirrors it as `/status` `player_saves_failed`.

The PostgreSQL player, character, economy-outbox and migrator paths share one
`NpgsqlDataSource`. `GAMESERVER_DB_MAX_POOL_SIZE` sets its `MaxPoolSize` even when the
DSN carries another value (default 8). Save concurrency must be at least 1 and cannot
exceed the pool cap; both knobs are strictly parsed before connections or migrations,
and invalid configuration exits 2. `/status` reports both effective bounds.

Size **servers x GAMESERVER_DB_MAX_POOL_SIZE <= role CONNECTION LIMIT** across every
server sharing the role (or sum the pool caps for unequal servers). The compose
`gamestate` role defaults to 20 connections, so the two map servers at 8 each reserve
16 and leave 4 for other clients. Account for dungeon instances, rolling deployments,
migration jobs and operational clients before raising the pool or scaling out.

The regression integration tests use 32 simultaneous removal saves and a real login
role with `CONNECTION LIMIT 4`. Their control arm uses pool 100, concurrency 32 and
one attempt while an admin transaction locks the player table: the first four role
connections remain occupied until a fifth is rejected with SQLSTATE 53300. This
makes the negative control independent of connection/query timing. Docker absence
is a real skip; a usable daemon with a broken container fails.

### Migration on boot

`MigrateAsync` applies `CREATE TABLE IF NOT EXISTS` / `CREATE INDEX IF NOT
EXISTS` DDL on every start; concurrent servers are serialised by PostgreSQL's
own DDL locking. The SQL is duplicated in
`backend/deploy/db/init-gamestate.sql`, which seeds a fresh container volume
before any server connects. Both files carry a cross-reference comment and
`SchemaSql_MatchesInitGamestateSql` fails the build if they drift.

### Fail fast on an unreachable database

`GAME_DB_URL` unset means the operator asked for a memory store, which is fine
for local development. `GAME_DB_URL` set but unreachable means the operator
asked for durability and is not getting it. Falling back to memory there would
produce a server that looks healthy, accepts players, and discards their
progress — a silent data-loss mode that only surfaces as player complaints.
So the server logs a critical error and exits 1, which surfaces immediately as
a crash-looping pod. DSN passwords are masked in every log line and in the
exception message.

### Position is map-scoped; carried stats are not (2026-08-07)

`player_states` holds **one row per player**, overwritten by whichever server
currently hosts them — there is no per-map row. That is a deliberate consequence
of ADR-1 (one writer per datum): the hosting server owns the player's state, and
a player is only ever hosted by one server.

The join path originally restored `x`/`y` from that row unconditionally. With one
map live nobody noticed; with two, a player who last stood at (480, 12) on
`map_02` and then joined `map_01` was recreated at (480, 12) on `map_01` — a
different place entirely, possibly inside terrain. Worse, the row never
converged: each join wrote back the stale base plus whatever they walked, so the
drift compounded.

**A coordinate pair only means something relative to the map it was recorded on.**
So `PlayerSpawn.Resolve` compares the row's `map_id` against the map being joined:

| Saved row | Position | HP / max HP |
|---|---|---|
| none | spawn point | defaults |
| `map_id` == joining map | restored, clamped into bounds | restored |
| `map_id` != joining map | **spawn point** | restored |
| `map_id` empty | **spawn point** | restored |

**HP crosses unchanged.** It is a property of the character, not of the ground
under it; healing or damaging someone for walking through a door would be a
gameplay decision nobody made. Everything else the entity needs (speed, attack,
defense) is a server default today and is not persisted at all.

**An empty `map_id` counts as a mismatch, not a wildcard.** The column defaults to
`''`, so a row written before the id meant anything — or by a server started
without one — has unknown provenance. Spawning such a player at the spawn point
is recoverable; dropping them at coordinates from an unknown map is not.

**Comparison is ordinal.** Map ids are opaque identifiers matched byte for byte in
the registry keys and the join-token claim; a culture-sensitive compare here could
disagree with them.

The row converges on the next save without any extra write: `AsyncSaver` is
constructed with the hosting server's own `MapId`, so the first sweep after the
join rewrites `map_id` to the map the player is actually on.

Policy lives in `GameServer/Persistence/PlayerSpawn.cs` as a pure function rather
than inline in the join handler, so every branch is testable without a database, a
socket or a running server — and so the decision has one home when zone/shard
routing (ADR-2) eventually makes the key richer than a bare map id.

**Known gap, deliberately not fixed here:** `player_states` has no `dead` column,
so a player persisted at `hp = 0` reloads with `Hp = 0` and `Dead = false`. That is
a pre-existing death/respawn design question — it needs respawn rules and a schema
change, not a tweak to the placement policy — and this change preserves the
existing HP behaviour exactly rather than quietly reviving anyone.

## Delta Snapshots, Input Ack and Tick-Based Timers (2026-08-06)

Wire format reference: `docs/API.md`. This section is the *why*.

### What it replaced

Every tick, every connected client received the **complete** AOI entity set as JSON,
and the server never told the client which of its inputs had been applied:

1. **Bandwidth grew as O(entities × tick rate) per client.** Measured on a trivial
   scene (1 moving player + 8 stationary mobs, 15 Hz): **592 B/tick/client**, ≈ 8.9
   KB/s down *per client* before TCP/IP overhead. Most of those bytes re-sent
   coordinates that had not moved since the previous tick. A real map — dozens of
   entities in AOI — puts this straight through a mobile data budget.
2. **Reconciliation was impossible.** `EntityState.LastInputTick` existed and was
   maintained correctly, but was never serialized. A predicting client could see the
   authoritative position but not *which input that position included*, so it could
   not decide which of its buffered inputs to replay. Without that, client prediction
   is either absent (input lag) or permanently divergent.
3. **Cooldowns were wall-clock.** `DateTime.UtcNow.Ticks` gated attacks. The same
   input sequence replayed twice could produce different outcomes, so neither
   client-side prediction nor server-side replay of a disputed sequence was sound.

### Delta encoding

Each connection owns a `SnapshotDeltaState` (created with the `Connection`, discarded
with it) holding the visible state it last sent. Per tick, per client:

- **Keyframe** (`full: true`) — the complete AOI set; the client discards anything
  not listed. Sent on join, on `resync` request, and every `keyframeInterval`
  snapshots (default 30 ≈ 2s at 15 Hz).
- **Delta** — only entities whose `type/x/y/hp/max_hp/speed` changed since the previous
  snapshot to *this* connection, plus a `removed[]` list of entities that left AOI or
  the world. Comparison is exact (bitwise float equality), not tolerance-based: a
  tolerance would let slow drift accumulate on the client with nothing to correct it.

Measured on the same scene, 100 ticks: **126.6 B/tick/client, a 78.6% reduction**
(`DeltaSnapshotWireTests.DeltaEncoding_UsesLessBandwidthThanFullSnapshots`). The
saving grows with the number of *stationary* entities in AOI, which is the normal
case — most of a map is not moving in any given 66 ms.

Correctness rests on the transport being ordered and reliable (KCP stream mode), so the
server may treat "last sent" as "last received". That assumption is stated, not
hidden: the periodic keyframe bounds how long any violation can persist, `resync`
lets the client force recovery immediately, and `--keyframe-interval 0` turns delta
encoding off entirely if a client cannot merge. Under KCP in unreliable mode the
keyframe interval is the knob to tighten.

Allocation behaviour: the per-connection `Dictionary` of last-sent state and the
`HashSet` scratch are reused across ticks; only the outgoing message and its lists
are allocated, and the entity list is allocated **lazily** — a tick where nothing
changed produces a message carrying a shared empty list. No LINQ, no enumerator
boxing, indexed `for` loops only. Snapshots cannot use a reused buffer because they
are handed to the per-connection send channel and serialized later on the write loop.

### Input acknowledgement

Every snapshot carries `ack_tick`: the newest `input.tick` accepted for **that
client's own entity**, read under the same world lock as its position. It is
per-connection by construction — one player's ack can never reflect another's
inputs. `0` means "nothing accepted yet", which is why the field is `omitempty`:
it is also the pre-delta wire shape.

### Tick-based timers

`EntityState.CooldownUntilTicks` (a `DateTime.Ticks` value) became
`CooldownUntilTick` (a `ulong` simulation tick). `CombatLogic.ValidateAttack` takes
the current tick; `InputHandler` receives it from the tick loop and sets
`CooldownUntilTick = currentTick + AttackCooldownTicks(tickRate)`.

`AttackCooldownTicks` rounds **up** — `ceil(500 ms × 15 Hz / 1000)` = 8 ticks =
533 ms — so the tick cooldown is never *shorter* than the wall-clock one it
replaced (never a new exploit window). Behaviour at 15 Hz is equivalent: a player
spamming attacks lands 19 hits per 150 ticks where the wall-clock gate allowed 20
per 10 s. The simulation now has exactly one clock, the tick counter, so the same
input sequence always yields the same result — a property the tests assert directly
rather than assume.

## Anti-Cheat

All validation is server-authoritative:

- **Speed hack**: The server integrates movement itself from a normalized
  direction (`direction * speed * dt`, one integration per player per tick), so a
  client cannot travel further by sending larger vectors or more packets. See
  *Movement Model* above.
- **Range check**: Attack and skill targets must be within range according to
  the shared logic's distance calculation.
- **Cooldown enforcement**: Cooldowns are tracked server-side in **simulation
  ticks** (`EntityState.CooldownUntilTick`), never wall-clock, so an early input is
  rejected deterministically and the client can predict the same ruling. Early
  inputs are silently dropped.
- **Rate limiting**: Input messages are bounded per tick. Excess messages from
  a client are discarded.

## Disconnect and Reconnect

- On disconnect (the session closing for any reason — `disconnect`, kick, idle
  timeout, dead link), the server holds the player entity for a grace period:
  **30 seconds** on map servers, **60 seconds** on dungeon servers. The window is
  `ServerOptions.HoldTtl` and nothing else — the composition root derives it from
  `--mode`, so there is one place to read it and one place to change it.
- During the hold, the entity is marked inactive (no AI targeting, no damage).
- If the client reconnects with a valid session token within the window, it
  resumes with full state. Otherwise the entity is removed and the session is
  invalidated.

## Registry admission publication (#612)

The game server alone publishes `servers:admitted:{game}:{server_id}`: a SET of
distinct user ids in its connection table, exactly those counted in the registry
hash's `player_count`. The gateway reserve script only reads the set and count,
then adds live reservations for users absent from the set. A user therefore
consumes one pending slot before publication and one committed slot afterwards;
its reservation remains live for idempotent retries. `alloc:` stays gateway-only.

`RegistrationService` serializes publications with a semaphore and snapshots
inside it. Join, leave, kick, transfer and every heartbeat publish the complete
snapshot using one Lua script. Redis (re)registration composes the existing
canonical registration and admission scripts in a single call, writing the
hash, admitted set, TTLs and optional map membership atomically. There is no
register-then-publish window. A later publication failure is logged separately
and does not turn successful registration into a reported failure.

The admitted set has the registry TTL, refreshed even for unchanged snapshots.
Empty snapshots delete it. Deregistration checks the hash's game ownership and
deletes the hash and set together. A foreign game's keys remain unchanged.
The publish contract is
`backend/shared/storage/redisstore/testdata/publish_admissions.lua`, embedded by
Go and byte-equal to `RedisServerRegistry.PublishAdmissionsLua` after CRLF
normalization, with drift tests on both sides. Hash fields and join tokens stay
unchanged; game servers without a set retain conservative legacy admission.

## Dungeon mode

`--mode=dungeon` selects an **instanced** server: one live world per party, not one per
map id. Three behaviours besides the longer reconnect hold hang off it, all of them
implementing ADR-26, and all of them gated in exactly one place each.

### It does not appear in the map index (decision 8)

The registry's lookup keys are `servers:id:{server_id}`, a HASH and the source of truth:
it carries the dialable composed address and the heartbeat TTL. `servers:map:{map_id}` is
a SET, and it is the index the gateway's `FindServer` searches. Both map and dungeon
servers also publish `servers:admitted:{game}:{server_id}` as described above; it
does not participate in map lookup.

A dungeon pod writes the **hash** — the gateway allocates the pod, learns its name, and
then waits for exactly that hash to appear so it can read the address — and never joins
the **index**. An indexed instance would be handed to an unrelated player as if it were a
map, and a dungeon fleet pins no `GAMESERVER_MAP_ID`, so the key it wrote would be the
empty one. Heartbeat, TTL and the re-register-on-wipe repair are unchanged: they all live
on the hash.

Expressed as `RegistrationScope` (`MapIndexed` / `HashOnly`), passed to
`IServerRegistry.RegisterAsync`. `GameServerHost` narrows the scope itself from the mode,
so a caller that builds `RegistrationOptions` without thinking about dungeons cannot get
this wrong.

**The map-id fallback is the hazard, not a missing map id.** A dungeon fleet pins no
`GAMESERVER_MAP_ID`, and `Program.cs` resolves `--map-id ?? GAMESERVER_MAP_ID ?? "map_01"`
— so a dungeon pod *carries* the map fleet's own id. Nothing in the registration scope
reads the map id; it comes from the mode alone, so such a pod still registers no map and
two dungeon replicas beside the map pod are **one** live server for `map_01`, not three.
The server logs that fallback at Warning on boot, naming where the value goes (this pod's
`servers:id:` hash) and where it does not (the map index), because a dungeon hash reading
`map_01` is otherwise an alarming thing to find. Deregistration is safe for the same
reason the index is: the registry removes only its own server id from the set, so a
dungeon pod leaving cannot evict the real map server.

### It does not persist `map_id` or position (decision 5)

`player_states` holds **one row per player** with a single `map_id`, and
`PlayerSpawn.Resolve` discards saved coordinates whose row belongs to another map. A
dungeon server saving the row in full would therefore stamp the dungeon's id over the
player's origin map, and their next join on that map would put them at its **spawn point**
instead of where they left — a silent, permanent teleport as the price of a dungeon run.

In dungeon mode `AsyncSaver` runs at `PlayerSaveScope.StatsOnly` and calls
`IPlayerStore.SavePlayerStatsAsync`, which writes HP and max HP and leaves `map_id`, `x`
and `y` untouched. `PostgresPlayerStore` expresses that as a single upsert whose
`DO UPDATE` clause names only `hp` and `max_hp`, so the merge is atomic. A player with no
row yet gets one with an **empty** map id, which `PlayerSpawn.SameMap` reads as
unattributable — the same spawn-point outcome as no row at all, with the HP preserved.

**The stated cost**: position inside a dungeon is not durable. A disconnect past the 60s
hold returns the player to the origin map where they stood, not to the dungeon. There is
deliberately no second row per player, and no encounter-level checkpoint — ADR-26
decision 4 defers that until there is an encounter worth losing.

### It shuts itself down when it empties (decision 6)

After the last member leaves **and** that member's hold expires with no reconnect, the pod
reports `Shutdown` to the Agones sidecar and ends its own run. Not on a timer and not by
an external reaper: the pod is the only party that knows both facts, and a dungeon pod
that outlives its party can never be allocated again, because the gateway keys allocation
on a party that no longer exists.

The rule is `GameServerHost.ShouldShutdownEmptyInstance`, and every term of it is there to
stop a specific wrong shutdown:

| Term | Without it |
|------|-----------|
| dungeon mode | a map server would end itself the moment it emptied |
| has ever had a player | a freshly scheduled pod would shut down at boot, racing the party to its own instance |
| no live connections | somebody is still playing |
| no pending holds | two members leaving together: the first hold to expire would take the pod down while the second is still inside their reconnect window |

It is evaluated after a hold expires, after a duplicate-login kick, and after a
successful `MsgTransferMap` (the decision 7 return). The last two remove the entity
outright and schedule no hold of their own, so nothing else would notice that the last
member had gone: a transfer-out of the last member ends the instance exactly as a kick
does. Before this was wired into the transfer path, the normal return (every member sends
`MsgTransferMap` home) left the pod `Allocated` forever, because no hold ever expired and
the join deadline below does not apply once a player has joined.

The transfer-time save that precedes the removal runs at the dungeon's
`PlayerSaveScope.StatsOnly` (decision 5 above): it writes the HP the run cost and leaves the
origin row's `map_id`, `x` and `y` alone. Tests: `GameServer.Tests/Server/DungeonInstanceTests.cs`
(`LastMemberTransferringOut_ShutsTheInstanceDown`,
`TransferOutWithAMemberStillConnected_DoesNotShutDown`,
`MapServerLastPlayerTransferringOut_DoesNotShutDown`,
`RefusedTransfers_LeaveThePlayerInPlaceAndTheInstanceUp`,
`TransferOutOfADungeon_SavesHpOnly_LeavingTheOriginRowIntact`). The whole lifecycle on real
processes (map server, dungeon server and gateway on one PostgreSQL) is covered end to end
by `backend/integration_test/dungeon_return_e2e_test.go`
`TestDungeonReturn_OriginRestoredThroughInstance`.

### It releases itself if its party never arrives (the join deadline)

The `has ever had a player` term above has a cost, and it was **measured, not predicted**:
a pod that is allocated and then **never joined** satisfies the rule forever. It sits
`Allocated`, Agones does not reclaim an Allocated pod (ADR-16), and the replica is gone
until an operator releases it by hand. Two runs of `backend/smoketest/cmd/dungeonprobe` on
dev — which asks the gateway for an address and never dials the game server — consumed both
replicas of a two-replica fleet permanently, after which every further party got
`all servers busy, retry shortly`. In production the same shape is any client that receives
`{ServerAddr, JoinToken}` and then crashes, is killed, or loses connectivity before dialling.

The fix is **not** another term in decision 6's rule: the pod cannot tell "my party has not
arrived yet" from "my party is never arriving" without a clock. So it gets one.

`GameServerHost.ShouldShutdownUnjoinedInstance` is a second, separate rule:

| Term | Without it |
|------|-----------|
| dungeon mode | a quiet map server would end itself; a map server is allocated for nobody in particular, so "nobody joined" is not a fault there |
| has **never** had a player | it would kill a live party mid-run, and a pod that emptied after a real run, both of which are decision 6's business |
| no handshake in flight | the party's join is already on the wire; an accepted socket still inside the handshake has not set `everHadPlayer` yet |
| a positive deadline | there would be no way to opt out, and the mechanism could not be disabled without a second flag |

**The two rules cannot both fire.** Decision 6 requires `everHadPlayer`; the deadline
requires its negation. They partition the space on that one term, so the deadline cannot
weaken decision 6 by construction rather than by care — `TheTwoShutdownRules_AreMutuallyExclusive`
pins it over the cross product of their shared inputs.

**Where the clock starts: `Allocated`, and the pod really can know.** Not boot. A dungeon
fleet pins no `GAMESERVER_MAP_ID`, so it is the one fleet shape ADR-18 says *should* carry
spare `Ready` replicas, and a pod parked in that buffer for an hour is not leaking — Agones
can still scale it away. The sidecar's `GET /gameserver` carries `status.state`, surfaced as
`IAgonesSdk.GetStateAsync()` and already polled by `AgonesAllocationGate` for the
register-on-allocated gate; the deadline reuses that gate verbatim rather than
re-implementing it. With Agones **disabled** — compose, a local run, every test — there is no
allocation to observe and no allocator to leak a replica to, so the clock starts at start-up:
a dungeon process started by hand was started for a party that is about to arrive.

**Why 90s and not the 30s join-token TTL.** ADR-26 named `constants.JoinTokenTTL` as the
natural candidate, reasoning that the allocation is unusable once the token expires. That is
true of the token and false of the deadline, because **the two clocks do not start
together**. This one starts at `Allocated`; the gateway mints the token *after* that — it
allocates, waits up to `registry.DefaultAllocationWaitTimeout` (15s) for the pod to publish
its registry entry, and only then signs a token that lives a further `constants.JoinTokenTTL`
(30s). The last legitimate arrival is therefore **~45s after Allocated**, and a 30s deadline
would kill pods out from under parties still holding a valid token. `GAMESERVER_JOIN_DEADLINE_SECONDS`
/ `--join-deadline-seconds` defaults to **90s**, twice that worst case: long enough that no
honest join loses its instance, short enough that a leaked pod is reclaimed within a fleet's
scale-up latency rather than never. `0` disables it, and the start-up banner says so out loud.

**`Stopwatch`, never `DateTime.UtcNow`.** This host's `CLOCK_REALTIME` runs 10-17% fast and
has been observed stepping backwards (#153), so a wall-clock budget silently shrinks under
exactly the load the deadline exists to tolerate.

**A live party is protected twice, deliberately.** The watch loop consults the rule *first*
and treats it as the sole authority on whether the pod dies; only once the rule has declined
does it notice `EverHadPlayer` and stop polling. Mutation-testing the two separately shows
each absorbs a single-point break in the other — the live mid-run and emptied-instance tests
fail only when both the rule's `!everHadPlayer` term and the loop's exit leg are removed
together. That is the intended shape for the one failure mode here that destroys a live
party's dungeon; the pure rule tests still catch either break on its own.

### Measured constants (2026-08-12)

Two constants below are quoted as specifications throughout these docs. They
have now been **measured against the running local stack from two independent
directions each**, and the figures agree. Recorded here so they are evidence
rather than restatement — this repo has at least one figure that outlived the
measurement behind it (the 150-players-per-server ceiling, ADR-7), and the way
to avoid repeating that is to say what a number is *of*.

| Constant | Specified | Measured — how | Result |
|---|---|---|---|
| AOI radius (`GameConstants.DefaultAoiRadius`, the default — `GAMESERVER_AOI_RADIUS` overrides it per deployment, and the measurement below is of a server running the default) | 50.0 units | **server**: distance between two players' persisted `player_states` rows, compared against whether each appeared in the other's snapshots | **61.00 units** apart → mutually invisible |
| | | **client**: Unity client tracking at what separation a remote player left its world set | last visible **50.5**, absent by **62.2** |
| Map-server entity hold | 30 s | **server, gauge sampling**: lag of `gameserver_entities` behind `players_online` across two disconnects | **29 s** and **32 s**, then converged |
| | | **server, log end-to-end**: disconnect line to "Entity hold expired" line, across three two-process runs | **30, 31, 30, 30, 30, 31 s** |
| | | **client**: time from a deliberate disconnect to the `removed` entry arriving at the surviving client | **30.1 s** |

Three independent methods for the hold — two server-side using different data
(Prometheus gauges vs the server's own log lines) and one client-side timing the
wire — landing on 29-32 s. Both figures for AOI land the boundary within about a
unit. The agreement across methods is the evidence; no single one of these is
worth much alone.

**The persistence write lands with the hold EXPIRY, not the disconnect.** In the
measured run a client disconnected at 08:00:52 and its `player_states` row is
stamped 08:01:21.56 — the save fires as the entity is reaped, ~30 s later. Anyone
assuming save-on-disconnect will misjudge the crash-loss window by the full hold
duration: if the process dies during a hold, up to 30 s of movement was never
written.

The agreement is the evidence, not either row alone. The two paths share no
code and neither measurement was taken with sight of the other: the server-side
AOI figure comes from persisted Postgres rows, the client-side one from a Unity
client tracking what appeared in its own snapshots; the server-side hold figure
comes from Prometheus gauge sampling, the client-side one from timing a `removed`
entry on the wire. Individually each is arguable — a persisted position is only
a snapshot of when the save fired, and a client-side inference could be a merge
bug. Landing within ~1 unit and ~1 second of each other, they are not.

A third constant, the heartbeat, is specified in `Net/Connection.cs` as a 10 s
ping interval with a 30 s pong timeout. It is confirmed exercised: a two-process
client run held connections in-world for **75 s and 74 s** — ~7 pings each, more
than twice the timeout — and no `Heartbeat timeout` line appeared for either
connection.

Keep the two kinds of run distinct when reading results:

- **Short runs prove visibility, not liveness.** A run under 30 s ends before the
  pong timeout could fire, so it cannot test the heartbeat at all. Several ~25 s
  two-client runs passed cleanly while saying nothing whatsoever about ping/pong.
- **Long runs prove liveness.** Only a run exceeding the timeout — comfortably,
  so a late pong is not mistaken for a passing one — is evidence the client
  answers pings.

Reading the first as the second is an easy mistake and it is why this note
exists.

## Shutdown (2026-08-06)

`GameServerHost.ShutdownAsync` always has at least two callers on a real
termination, and they overlap:

1. `RunAsync` calls it at its tail, as soon as the run token is cancelled and one
   of the tick / save / accept tasks returns.
2. The process owner calls it directly — the SIGTERM handler, an Agones drain, or
   a test harness that wants the final save flushed before it reads the store.

So shutdown is **idempotent and concurrency-safe** by contract:

- The first caller wins an `Interlocked.Exchange` on a guard flag and performs the
  teardown. Every other caller awaits the same `TaskCompletionSource` and observes
  the same outcome — success or the same exception. A caller that gets a normal
  return from `ShutdownAsync` may therefore assume the final save has completed;
  it never means "somebody else has started one".
- The entity-hold table is drained with `TryRemove`, not iterated, so every hold
  `CancellationTokenSource` has exactly one owner. The reconnect path in
  `HandleConnectionAsync` competes for the same entries and takes ownership the
  same way, so whoever wins cancels and disposes it exactly once.
- The linked `CancellationTokenSource` created in `RunAsync` is disposed only in
  `DisposeAsync`, after the run task has completed. Disposing it inside
  `ShutdownAsync` would hand the still-unwinding background loops a dead token
  source.

Before this contract existed, two racing teardowns could cancel a hold CTS the
other had already disposed, so a pod that should have drained cleanly threw
`ObjectDisposedException` out of `RunAsync`. Regression coverage:
`GameServer.Tests/Server/GameServerHostShutdownTests.cs`.

## Join-Token Secret Split and Rotation (2026-08-06)

### What it replaced

The game server verified the join token with `JWT_SECRET` — the same secret
Nakama uses to sign client auth tokens. That secret has to be present on every
game-server pod for the join hop to work, which means the blast radius of one
compromised pod was "can mint an auth token for any user", not "can accept a
join". The two hops have completely different trust boundaries and were sharing
one key purely by accident of implementation.

### What it is now

Two independent secrets:

| Secret | Signs | Distributed to |
|--------|-------|----------------|
| `JWT_SECRET` | Nakama → client auth token | Nakama, gateway — **never a game-server pod** |
| `JOIN_TOKEN_SECRET` | gateway → game server join token | gateway, **every game-server pod** |

`GameServerHost` verifies the join token against `JOIN_TOKEN_SECRET` only. The
Go gateway signs it with the same variable (`backend/gateway/cmd/gateway/main.go`),
so the two halves are symmetric by construction.

**Game servers no longer hold or read `JWT_SECRET` (ADR-33 D7).** The server has
no `--jwt-secret` flag, no `JWT_SECRET` read and no `ServerOptions.JwtSecret`;
deploy manifests do not need to give it to a game-server pod. `JOIN_TOKEN_SECRET`
is required on both halves with no fallback: a game server without a usable one
exits 2 at startup, and so does the gateway.

**Superseded: the fallback.** The split originally shipped with a fallback: when
`JOIN_TOKEN_SECRET` was unset both halves verified with `JWT_SECRET` and logged a
start-up warning, so existing deployments kept working while the split was
enabled on gateway and game servers *together*. Both halves have since made the
join secret mandatory, and the game server then dropped `JWT_SECRET` entirely.
With it went the two start-up warnings that used it ("`JWT_SECRET` not set" and
"`JOIN_TOKEN_SECRET` and `JWT_SECRET` are the same value"). The "same value" check
cannot run on a process that holds only one of the two secrets; it belongs at
deploy time (ADR-33 leg 5), and the gateway, which holds both, still logs it.

### Rotation contract

`JOIN_TOKEN_SECRET` accepts a comma-separated list, `"current,previous"`, parsed by
`JwtKeyring` — the C# counterpart of Go's `shared/jwt.Keyring`, which also parses
the gateway's `JWT_SECRET` the same way. The contract is
deliberately identical on both sides, because any divergence surfaces only during
a rotation, i.e. at the worst possible moment:

- **The first entry signs.** Only the gateway signs; this server never does. The
  ordering still matters because it decides which key the gateway used.
- **Every entry verifies, in order.** A token signed with the previous secret is
  still accepted, so the old population drains over the join-token TTL instead of
  being logged out at the deploy.
- **Whitespace is trimmed, empty entries dropped.** `"new, old"`, `"new,old"` and
  `"new,old,"` are the same keyring.
- **An empty keyring fails closed.** No secrets means every token is rejected —
  never "accept anything" — and start-up logs it loudly.
- **Expiry short-circuits.** When a key matches the signature but `exp` has
  passed, verification stops there instead of trying the remaining keys: a valid
  signature with a dead expiry cannot become valid under a different key. This
  mirrors Go's short-circuit, where `Verify` returns non-zero claims on an
  expiry failure and the keyring treats that as definitive.

Verification cost is O(keys) HMAC-SHA256 computations in the worst case, which is
why a keyring is meant to hold two secrets during a rotation window, not an
archive of every secret ever used.

### JWT parser parity

Go and C# enforce the same JWT contract using shared golden vectors; see
`docs/API.md`, "Join-token JWT validation". Both accept explicit empty `gid` and
`gid: "cuvara"` for existing tokens in `JwtCharacterClaimTests` and
`JoinGameIdTests.MatchingGame_Joins`, respectively, retaining the claim value.

Coverage: `GameServer.Tests/Server/JwtKeyringTests.cs` (keyring semantics) and
`GameServer.Tests/Server/JoinTokenSecretTests.cs` (the real handshake for
split-active, fallback, rotation, post-rotation, fail-closed and expiry).

## KCP Transport for the Gameplay Hop (2026-08-07)

> Since 2026-10-08 KCP is the **only** gameplay transport — see "KCP-only gameplay
> transport and listener hardening" at the end of this file. The port described here
> is unchanged; the TCP alternative it was written beside is gone.

Until now `--transport=kcp` only ever covered the client→gateway hop. The
gateway advertised a transport to clients through `EnterWorldResponse.Transport`,
and the registry carried a `transport` field, but this server had no KCP at all —
it always bound TCP, so a KCP deployment was half a deployment. This entry covers
closing that gap.

### Requirement: interoperability, not "some KCP"

The constraint that decided everything here is that the Go side already ships
KCP (`backend/shared/transport` over `github.com/xtaci/kcp-go/v5`). A C# listener
that speaks a *different* dialect of KCP is worse than no KCP: it type-checks, it
passes its own tests, and it silently cannot talk to the clients and tools the
rest of the project already has. So wire compatibility with kcp-go was treated as
the acceptance criterion, and it was verified **before** anything was built on
top of the transport.

### Library evaluation

| Option | Verdict |
|--------|---------|
| **kcp2k** (Mirror's C# KCP) | **Rejected — not wire-compatible.** kcp2k is mature and widely used, but it is not a transport-level port of kcp-go. It runs its own reliable-handshake layer above KCP: a channel byte prefixed to every datagram (`1` reliable / `2` unreliable), a Hello/cookie exchange that must complete before any payload moves, and a cookie value mixed into subsequent packets for address-spoof resistance. kcp-go has none of that — its listener creates a session from the first well-formed KCP header it sees. A kcp-go dialer's first datagram would be read by kcp2k as a channel byte plus garbage, and kcp2k's Hello would be read by kcp-go as a segment with a nonsense conv. Bridging would mean forking kcp2k's framing, which is strictly more work than porting the protocol *and* leaves a permanently diverged dependency. |
| **P/Invoke binding to `ikcp.c`** | **Rejected.** Wire-correct by construction, but it puts a native artifact into a NativeAOT build that currently has none, and it needs per-platform build and packaging for linux-x64 (CI + prod) and win-x64 (dev). The protocol is ~700 lines; the build plumbing would outlive it. |
| **Port the kcp-go protocol subset (chosen)** | The KCP protocol is small, frozen, and fully specified by `ikcp.c`, of which kcp-go's `kcp.go` is itself a port. FEC is disabled on the Go side (`KCPDataShards = 0`), so no FEC header ever appears, and the only framing above KCP is kcp-go's optional crypt header. That reduces the surface to: the 24-byte segment header, the ARQ, and a 20-byte crypt header. No new dependency, NativeAOT-clean, and every byte is auditable against the Go source it must match. |

### What the port actually had to match

Three things, none of which is negotiated on the wire — a mismatch in any of them
is a silent failure rather than an error:

1. **Segment framing.** Little-endian `conv(4) cmd(1) frg(1) wnd(2) ts(4) sn(4)
   una(4) len(4)`, several segments packed per datagram up to the MTU. Commands
   81-84 (PUSH/ACK/WASK/WINS).
2. **The crypt header.** kcp-go's block ciphers are *not* an AEAD. Each datagram
   is `nonce(16) | crc32-IEEE(4, little endian) | KCP bytes`, and then the whole
   buffer — nonce included — is AES-CFB encrypted under a **fixed** IV
   (kcp-go's `initialVector`). The random nonce is what makes the first
   ciphertext block differ per packet; the trailing partial block is XORed
   against the live keystream with no padding. `KcpCrypto` reproduces this with
   `Aes.EncryptEcb` as the block primitive, because .NET's built-in CFB mode is
   not guaranteed to be available with the same feedback size everywhere.
3. **Key derivation.** `TRANSPORT_KEY` → 32 bytes, by the same two rules as
   `shared/transport/crypto.go`: 64 hex characters verbatim, anything else
   through HKDF-SHA256 with no salt and the info string
   `rpg-mmo/transport/kcp/aes-256`. Go's `hkdf.Key(sha256.New, k, nil, info, 32)`
   and .NET's `HKDF.DeriveKey(SHA256, k, 32, salt: null, info)` agree — and
   `KcpInteropTests.GoDeriveKey_MatchesCSharpDeriveKey` asserts it against the
   real Go implementation rather than trusting that reading.

The tuning profile (nodelay 1, interval 10ms, resend 2, congestion control off,
128/128 packet windows, MTU 1350, stream mode, ACK-no-delay, FEC off) is copied
from `shared/transport`'s `KCP*` constants into `KcpTuning`. These do not change
the wire *format*, but they do change latency and window behaviour, and an
asymmetric profile is far harder to notice than an outright failure.

### Interop evidence

`interop/kcpprobe` is a small Go client that dials through
`backend/shared/transport` — deliberately not through kcp-go directly, so the
thing being tested is "a client configured the way this project configures its
Go clients", including any drift in the tuning or key handling.

`GameServer.Tests/Net/KcpInteropTests.cs` drives it:

- the same `TRANSPORT_KEY` derives to the same 32 bytes on both sides, for a hex
  key and for a passphrase;
- a Go client completes an echo against the C# listener in plaintext, with a hex
  key, and with a passphrase-derived key;
- a Go client completes a **full game join** (join token → accepted → inputs →
  snapshots showing the player actually moved) against a real `GameServerHost`
  bound with `--transport kcp`, both plaintext and encrypted;
- all three key-mismatch cases (server encrypted/client plaintext, server
  plaintext/client encrypted, both encrypted with different keys) fail closed.

These skip rather than fail when no Go toolchain is present, because the dotnet
CI image has none.

### Deviations from kcp-go, and why they are not observable

- **Data structures.** Plain `List<T>` instead of kcp-go's ring buffers and
  receive heap. Same ordering semantics, O(n) where kcp-go is O(1) on a few
  paths; with a 128-packet window that is not a hot spot worth the machinery.
- **No FEC, no SNMP counters, no trace logging.** FEC is off on the Go side too,
  so a peer configured by `shared/transport` never emits an FEC header. The
  listener explicitly drops packets carrying kcp-go's FEC/OOB type markers
  (0xf1/0xf2/0xf3 at offset 4) with a warning, rather than misparsing them as
  KCP headers.
- **Flush emits after the state machine settles.** kcp-go calls its output
  callback while walking the send buffer. Doing that in C# with a synchronous
  callback (a loopback peer, or any transport that feeds a reply straight back
  into `Input`) re-enters the instance and mutates the list being enumerated.
  `Kcp.Flush` therefore collects datagrams and hands them to the output callback
  only once every state update is complete. Wire output is byte-identical; only
  the ordering of the callback relative to internal bookkeeping changed.

### Session lifecycle

KCP has no handshake and no FIN. A session is created when a datagram arrives
from an unknown endpoint with a well-formed KCP header, adopting the conv from
that packet — exactly kcp-go's `Listener.packetInput`. A datagram from a *known*
endpoint carrying a different conv means the peer restarted; the old session is
replaced, but only if the packet is a fresh session's first (`sn == 0`), so a
stray cannot evict a live player.

Because there is no FIN, two sweeps replace what TCP gets from the kernel: the
ARQ's dead-link detection (20 failed retransmissions of one segment) and a 60s
idle timeout on inbound datagrams. Without the latter a vanished client would
hold its session — and its world entity — forever. Closing the listener tears
down every session directly, since there is no per-peer socket whose close the
kernel would propagate.

### What is and is not encrypted end to end

With `--transport kcp` and `TRANSPORT_KEY` set on both peers, the **gameplay
hop** is genuinely encrypted: every UDP datagram, including the one carrying the
join token, is AES-256 encrypted below the ARQ, with no negotiation and no
downgrade. What that does *not* cover:

- **The client↔gateway hop** is a separate connection with its own transport
  setting. It is encrypted only if the gateway also runs KCP with the same key.
- **TCP mode is unencrypted, full stop.** `TRANSPORT_KEY` is ignored there.
- **A pre-shared key is not per-session key material.** Every server and every
  client in a deployment holds the same key, so it provides confidentiality
  against a passive network observer, not against a peer that already has the
  key. There is no forward secrecy: a leaked key retroactively decrypts captured
  traffic. Per-session key exchange remains the production target.
- **Key distribution is the operator's problem.** A key left unset gets a
  start-up WARNING and nothing more; nothing enforces that the two halves of a
  deployment agree, and when they disagree the only symptom is that joins time
  out.

Coverage: `GameServer.Tests/Net/KcpTransportTests.cs` (crypto vectors, CFB
round-trips including the unpadded tail, ARQ loopback and fragmentation, conv
rejection, listener binding, stream adapter chunking and EOF, transport-kind
normalisation) and `GameServer.Tests/Net/KcpInteropTests.cs` (the Go client).

## Entity Lifecycle and Keyframe Phase (2026-08-07)

### Entity removal has exactly one owner, so a missed removal is permanent

`EcsWorld.AddEntity` has one call site — the join path — and `RemoveEntity` runs from
one place: the reconnect-hold expiry task. There is no sweep, no GC, no reconciliation
against the connection table. That makes the hold task the **sole owner** of every
player entity's removal, and it means a join that attaches an entity without scheduling
a hold leaks it for the life of the process.

That is what happened. `OnPlayerDisconnected` was the last statement of the `try` block,
so it ran only when the connection loop exited normally. An abort after the entity was
attached — most easily the `WriteOneAsync` sending `JoinTokenResp`, against a client
that gave up mid-handshake — skipped it. The entity then stayed in the world, still
scanned by the AOI pass and diffed by the delta encoder on every tick, forever. It turns
a cost bounded by *concurrent* players into one that grows with *cumulative* joins.

Teardown therefore runs from `finally`, gated on an `entityAttached` flag set the moment
the world holds an entity for that user. The rule is: **once the world owns an entity for
a connection, every exit path must hand it to the hold scheduler.**

`players_online` is a separate counter, not derived from the connection table, and it is
incremented *after* the write that could throw. That asymmetry is why the symptom looked
the way it did — correct player count, stuck entity count — and it is why teardown needs
a second flag (`countedOnline`): decrementing a counter an aborted join never incremented
would corrupt the count for the players who really are online.

The expiry task claims its removal with `TryRemove(KeyValuePair)`, which succeeds only
while *its* hold is still the registered one, and additionally declines to remove an
entity that has a live connection. A reconnect that lands during the pre-removal save
must not have its freshly reattached entity deleted underneath it. A narrow residual
window remains — a reconnect can still interleave between the task's claim and its
connection lookup — and closing it fully needs per-user serialisation of the join and
expiry paths, which is not worth the lock today: the consequence is a reconnecting
player being respawned from the state that was just saved, not corruption.

### Keyframe phase is per-connection and derived from the user id

Every connection began its keyframe counter at zero, so a cohort that joined on the same
tick kept keyframing on the same tick. Full state for all of them serialises in one tick,
periodically, which is a latency spike exactly while a server fills up.

`SnapshotDeltaState` now takes a phase offset. Three properties matter:

- **Deterministic, not random.** A random offset spreads load just as well, but the same
  session replayed would produce different frames. Same reasoning as tick-based cooldowns
  above: reproducibility is a property we keep on purpose.
- **FNV-1a over the user id, not `string.GetHashCode()`.** .NET randomizes string hashing
  per process, so the built-in hash is stable within a run and different across runs —
  precisely the non-determinism being avoided.
- **Applied once, after the join keyframe.** It shortens exactly one cycle. Applying it
  on every keyframe would permanently shorten this client's period to
  `interval - phase`, giving it more keyframes, and more bandwidth, than its peers.

The parameterless constructor is unstaggered and behaves exactly as before.

The keyframe period is `interval + 1` snapshots, not `interval` — the counter is compared
before being incremented. That predates the stagger and is left alone; the tests derive
the period rather than hard-coding it, so they describe what the code does.

Coverage: `GameServer.Tests/Server/EntityLifecycleTests.cs` (clean disconnect, aborted
join, cohort join/leave, reconnect-within-hold, online-count integrity) and
`GameServer.Tests/Snapshot/KeyframeStaggerTests.cs` (spread, determinism, single
shortened cycle, unstaggered default).

## The join handshake runs on a throwaway Connection (2026-08-07)

`GameServerHost` accepts a socket, wraps it in a **temporary** `Connection` to
read `MsgJoinToken` and verify the JWT, and only then constructs the *real*
session `Connection` over that same socket. The temporary one is discarded.

**Any per-connection state established during the handshake is therefore lost
unless it is explicitly handed to the session connection.** This is not
hypothetical: the Protobuf migration hit it immediately. The client's wire
encoding is latched from the first frame decoded, which is the handshake frame
on the temporary connection — so every reply silently fell back to legacy JSON
until the encoding was threaded through the session constructor. The bug was
invisible to every single-encoding test and only surfaced against a client that
spoke Protobuf and expected Protobuf back.

The shape generalises: negotiated compression, a client-declared protocol
version, a per-connection cipher, an observed MTU — each would be dropped the
same way, and each would fail silently rather than loudly, because the fresh
connection's defaults are always *valid*, just wrong.

If you add per-connection state, add it to the `Connection` constructor and hand
it over at the handoff in `HandleConnectionAsync`. A default parameter is fine
for the legacy value; what is not fine is assuming the handshake's observations
survive on their own.

Two cleaner fixes exist and were both considered too invasive for the migration:
carry the handshake result in a small struct that the session constructor takes
wholesale, or stop rebuilding the connection at all and make `UserId` mutable
after verification. The second is probably right long term — the rebuild exists
only because `UserId` is `readonly` and unknown until the JWT is checked.

## Entity storage: Arch ECS (2026-08-11)

### What replaced `GameWorld`

`GameServer/World/GameWorld.cs` — a `Dictionary<string, EntityState>` behind a
`ReaderWriterLockSlim` — is deleted. `GameServer/World/EcsWorld.cs` replaces it and
stores every entity in an [Arch](https://github.com/genaray/Arch) world (ADR-10).
Arch owns entity identity, component storage, queries and iteration order; there is
no second store and no fallback path.

`EntityState` is decomposed into seven components plus one tag
(`GameServer/World/Components.cs`):

| Component | Fields | Notes |
|---|---|---|
| `EntityIdRef` | `string Value` | Still a string, still equal to the user id — see below |
| `EntityKind` | `string Value` | `"player"` / `"npc"` / `"mob"` / `"boss"` |
| `Position` | `Vec2 Value` | |
| `Health` | `Hp`, `MaxHp`, `Dead` | |
| `Combat` | `Attack`, `Defense`, `CooldownUntilTick` | Cooldown is a simulation tick |
| `Locomotion` | `Speed` | |
| `InputCursor` | `LastInputTick` | The client's `ack_tick` |
| `PlayerTag` | — | Archetype tag mirroring `EntityKind == "player"` |

Two archetypes exist: player (all eight) and non-player (the first seven). The
persistence sweep (`AsyncSaver.SaveAllAsync`) is now an archetype query on
`PlayerTag` rather than a full scan with a string comparison per entity.

### What `EcsWorld` owns on top of Arch, and why

Three things, none of which Arch provides:

1. **A `string -> Entity` index.** `EntityState.Id` is still a `string` and is still
   the user id. ADR-10 calls for an integer simulation handle; that migration reaches
   persistence, the snapshot encoder and the reconnect/hold bookkeeping (~21 call
   sites) and is deliberately **not** part of this change. Until it lands,
   `EntityIdRef` puts a managed reference in every chunk — the exact cost ADR-10 says
   the handle exists to remove.
2. **The reader/writer lock, plus a rule the lock cannot express.** Arch's `World` is
   not thread-safe, and network threads spawn/despawn entities and push input while the
   tick loop reads. The lock discipline came over from `GameWorld` unchanged — and, as
   issue #176 established, a reader/writer lock alone is **not sufficient**, because
   Arch's read path performs two writes to state shared by every concurrent reader:
   `World.Query(in QueryDescription)` inserts into a plain `Dictionary` on a cache miss,
   and the `Query` it returns rebuilds its matching-archetype list lazily the first time
   it is used after a **new archetype** appeared. Two readers hitting either at once
   produced `NullReferenceException at Arch.Core.QueryArchetypeEnumerator.MoveNext()`
   and, twice, heap corruption that killed the test host in an unrelated later test.

   The rule that fixes it, and that anyone touching `EcsWorld` has to keep:

   > **A read path may only iterate a query out of `_readQueries`. It must never call
   > `_arch.Query(...)`.** Those queries are resolved in the constructor and refreshed
   > by `ExitWriteScope()`, i.e. only ever while the write lock is held. Code that
   > already holds the **write** lock may call `_arch.Query(...)` freely.

   `CountWith<TTag>` takes the **write** lock rather than the read lock for exactly this
   reason: the tag set is open, so its query only exists from its first call and cannot
   be pre-resolved. It is a diagnostics/scaffolding call, not a tick-path one.

   Measured, against Arch 2.1.0-beta: eight threads iterating one shared query with a
   stale memo and **no writer at all** faulted in 20/200 attempts; the same eight
   threads with the memo already refreshed faulted 0/200. That second row is why the
   fix is a pre-refresh rather than a mutex — iteration of an up-to-date query is a
   genuine pure read, so `ReadAllParallel` stays parallel, and the AOI gather (77-83%
   of a 200-viewer tick) is not serialised. Reproducer:
   `GameServer.Tests/World/EcsWorldConcurrencyStress.cs`, gated behind `ECS_STRESS=1`.
3. **A deferred structural-change phase**, below.

Everything else — lookup, mutation, range scan, player enumeration — goes through Arch
queries and chunk spans. `GetEntitiesInRange` iterates chunks and materialises an
`EntityState` only for entities that pass the distance test, instead of copying every
entity as the dictionary scan did.

### Chunk iteration, not the delegate `Query` overloads

Arch's ergonomic `world.Query(in desc, (ref A a) => ...)` allocates a closure whenever
the lambda captures anything, which a tick loop's lambdas invariably do. `EcsWorld`
uses `GetChunkIterator()` + `chunk.GetSpan<T>()` throughout — the allocation-free shape,
and the one the AOT spike exercised.

### No `CommandBuffer`; structural changes are an explicit phase

ADR-11 measured that `Arch.Buffer.CommandBuffer` throws `NullReferenceException` inside
`Arch.Core.World.Has<T>` under NativeAOT even with array hints in place. It is not used
here at all.

Instead, spawns and despawns raised while a query is being iterated are queued and
applied by `EcsWorld.ApplyStructuralChanges()`, which `TickLoop.TickOnce` calls once per
tick before anything iterates.

**Be honest about what this currently does:** the queue is normally empty. The
reader/writer lock already prevents a writer from overlapping a reader, and nothing in
the present call graph mutates the world during iteration, so structural ops take the
immediate path. The deferral is a backstop that keeps "nothing mutates during
iteration" from being an unstated assumption that a future system quietly breaks. The
re-entrancy counter that drives it is `[ThreadStatic]`, because same-thread re-entrancy
is the only case the lock does not already exclude.

### Two ways in: `Update(get, set)` and `UpdateComponents(writer)`

`EcsWorld` exposes the world at two granularities, and which one a caller uses is the
current dividing line of the ECS migration.

`Update(get, set)` is the original, whole-entity form: `get` composes an `EntityState`
out of all seven components, `set` writes all seven back. It is convenient and it is
expensive in a way that scales with how often it is called, not with how much actually
changed — moving a player costs fourteen component lookups plus two managed-reference
stores, because `EntityIdRef` and `EntityKind` are rewritten even though neither can
change after spawn.

`UpdateComponents(Action<WorldWriter>)` takes the same write lock and runs the same
deferred structural phase, but hands the callback a `WorldWriter`: `Resolve(id)` returns
an `EntityHandle`, and `PositionOf`/`HealthOf`/`CombatOf`/`LocomotionOf`/`InputCursorOf`
return `ref` to the individual components. A system then reads what it reads and writes
what it writes. The string id is paid for once per entity per scope instead of once per
access — the first half of ADR-10's integer simulation handle, with the wire, the
persistence layer and `EntityState.Id` all still on strings.

`EntityHandle` wraps Arch's `Entity` so no `Arch.Core` type is public, and it is only
valid inside the scope that produced it: a structural change can move an entity's slot
and nothing revalidates a stored handle.

**Who is on which side today.** The per-tick input path and `TryGetSnapshotAnchor` (the
per-connection AOI centre + ack tick) use the component form. `EnemySpawner`,
`AsyncSaver`, `GetEntitiesInRange` and the join/leave paths still use the whole-entity
form. The attack branch of `InputHandler` is deliberately mixed: it composes whole
`EntityState` values because `CombatLogic` and the death callback are `Shared.GameLogic`
entry points shaped that way, but its write-back is component-level.

**The AOI scan fills a caller-owned buffer.** `GetEntitiesInRange` used to open with
`new List<EntityState>()` and was called once per connected client per tick. There is now
a `Span<EntityState>` overload whose overflow contract is deliberately the same one
`AoiLogic.GetNearbyEntities` publishes — *count, do not saturate*, so a short buffer
returns the size it needed to be rather than a saturated length that cannot be
distinguished from an exact fit. Each `Connection` owns its buffer and grows it once.
Both forms share one scan implementation: the delta encoder's bookkeeping is
order-sensitive, so a divergence in iteration order between them would be a wire change.

**Input is bound to its entity at ingest.** `PushInput` resolves the user id on the
network thread, so the simulation thread never hashes a string — movement coalescing is
keyed by `EntityHandle`. `_index` is still the authority for join, reconnect and
persistence; it is just off the per-input path. A handle can be invalidated by
destruction (not by archetype moves — Arch's `Entity` is a stable identity), so
`RebindStale` re-resolves the reconnect case at the top of the input phase.

Measured end to end on `TickLoop.TickOnce`, the same probe run on this branch and on
`develop` (Release, real `Connection` objects over a null transport, Protobuf, clustered
so AOI matches): **436 276 → 21 692 B/tick at 50 players (20×)** and **6 762 858 →
192 984 B/tick at 200 players (35×)**. Allocation is deterministic to under 0.05% across
paired runs. Wall-clock is *not* claimed: this host's spread on one binary is ±50%, which
is the contamination ADR-7 documents.

**Where the risk moved.** The movement step still calls `MovementSystem.TryMove` — the
arithmetic is not re-derived, and the golden vectors (ADR-10) are untouched. What is new
is that it is handed only the three fields `TryMove` reads rather than a composed
entity, and that assumption would fail *silently* if `TryMove` grew a fourth. So
`ComponentInputPathTests.Movement_ComponentPath_IsBitExactAgainstWholeEntityTryMove`
replays every position/speed/move/bounds combination in the movement fixture through the
real handler and compares the stored position bit-for-bit against `TryMove` called with
a fully populated `EntityState`.

**One preserved oddity.** A self-targeted attack applies its cooldown and fires the death
callback but discards its damage. That is the `get`/`set` path's behaviour — its final
`set(userId, attackerCopy)` overwrote the target write when attacker and target were the
same entity — and component writes have no such last-writer-wins accident, so the new
path discards it explicitly to keep the wire output identical. It is pinned by a test
named after what it is, not fixed here.

### The enemy AI: three systems over an archetype query

The AI is `EnemySpawnSystem` → `EnemyMoveSystem` → `EnemyReapSystem`, run in
`EnemyAiPhase` order inside one world write scope. It replaced a single
`Tick(get, set, tick)` that walked a `List<string>` of enemy ids and round-tripped a whole
`EntityState` per enemy per tick.

**Order is load-bearing, and explicit rather than declarative.** Spawn runs first so a new
enemy takes its first step on the tick it appears — the original got that by spawning into
the list it was about to walk, and it is visible in the snapshot. Reap runs last because
"arrived at the centre" is a fact the move system produces earlier in the same tick.
There is no `[UpdateInGroup]` because there is no server-side group tree: the one in the
codebase is the Unity *client* package's DOTS scheduler, and the server-side equivalent
would be `Arch.System`'s source generator, banned by ADR-12 because `ArchAotHintTests`
cannot enumerate the query shapes it generates.

**`EnemyAi` is ownership, not type.** Entities carry the tag only if the spawner created
them, and it is preserved rather than re-derived when an existing entity is written back.
Deriving it from `EntityKind.Value == "mob"` would put every test-placed mob on a march to
the origin; re-deriving it on update would strip it from any enemy written back through
`AddEntity`, which the combat path does on every hit.

**This is where the deferred structural phase earns its keep.** Despawns are raised inside
the write scope and drained by `ApplyStructuralChangesLocked` on the way out — before the
snapshot broadcast, so a client never observes an enemy inside the despawn radius. The old
shape could not do this: `RemoveEntity` inside the lock would deadlock, so ids were
collected into a `PendingRemovals` list the tick loop drained after releasing it. Op kinds
are still just *add* and *remove*; `EnemyAi` rides on the add as a tag payload.

**Enemies deliberately do not use `MovementSystem`.** Their step is unclamped by map bounds
and normalises with a reciprocal square root. It was preserved character-for-character and
is pinned bit-exactly, because unifying the two movement models would move every enemy onto
different floats — a gameplay decision with a wire consequence, not a refactor.

Measured: the AI phase went 367 → 172 B/tick (−53%), deterministic across paired runs. In
context that is **0.36%** of a 50-player tick, because snapshot encoding dominates. Per
ADR-12 that is recorded, not dressed up.

### The snapshot broadcast: gather under one lock, encode under none

`TickLoop.TickOnce` broadcasts in two phases. Phase A calls `EcsWorld.ReadAll` once and,
inside that single read scope, has every `Connection` gather its AOI anchor and its
visible entities into buffers the connection owns. Phase B leaves the scope and encodes
and sends, touching no world state.

Before this, each viewer took the read lock twice — anchor, then AOI scan — so a
200-player tick acquired it 400 times, and `WireProtocol.NewEnvelope` ran interleaved
between those acquisitions.

**The measurable effect is nil and that is the honest summary**: −0.3% allocation at 50
players, noise at 200. The AOI inner loop was already chunk-iterating and compose-free and
stage 1 had already removed its per-client list, so there was nothing left there.

**The structural effect is the reason it exists.** Serialization still runs inside the
tick. It could not be moved out while encoding was interleaved with locked world reads,
because no point in the tick had a viewer's snapshot input standing free of the world.
After phase A every connection holds a self-contained view — no world reference, no lock —
so phase B can move to another thread without `EcsWorld` being involved. That move has
since been made: encoding and serialization run on each connection's write task, and
BENCHMARK.md §9 item 3 records it as done.

What the gather composes has since been trimmed too (#237, BENCHMARK.md Part VII): the
scan fills connection-owned `EntityView` buffers — the seven fields the snapshot encoder
consumes plus a world-stable integer key (`EntityIdRef.Stable`, assigned once per id
string, never reused) — instead of full 11-field `EntityState`s, and
`SnapshotDeltaState` keys its per-connection delta maps on that integer instead of
hashing the entity-id string per visible entity. Measured by paired A/B
(`Bench/AoiComposeBench.cs`): gather 1.07–1.17× faster, delta encode 1.05–1.16× faster
at 200 viewers/200 entities; wire bytes proven identical by
`TrimmedGatherByteIdentityTests`. The `EntityState` scan and the string-input `Encode`
overloads remain for cold paths.

The trade: a join or leave arriving mid-broadcast waits for the whole gather rather than
slipping between two viewers. The gather is position tests over chunk spans with no
serialization in it, which is why serialization was moved out of the locked phase rather
than left in it.

Wire output is unchanged, and is proven so rather than asserted: `SnapshotByteIdentityTests`
SHA-256s every snapshot envelope of a deterministic 120-tick scenario, for Protobuf and
JSON separately, against digests generated before the change.

### Snapshot encoding runs on the connection, not on the tick

The tick stages each viewer's AOI view on its own `Connection` and signals; the
connection's existing write task encodes the `SnapshotMessage`, serializes it and writes
it. Tick-thread allocation at 200 players went from 192 935 to 32 B/tick. Total CPU is
unchanged — this moves work, it does not remove it, so it is a win where there are spare
cores and roughly a wash on a single-vCPU pod.

**Ordering is structural.** One write task per connection reads one channel, so tick
N+1's frame cannot overtake tick N's. The queue carries a `SendItem` that is either a
built envelope or a "snapshot staged" marker, so both share that one ordered path.

**Two AOI buffers, and two is provably enough.** Buffer selection belongs to the tick
thread and advances only when the previous job was claimed, so the buffer an encoder holds
is never the one being written, and an unclaimed job is overwritten in place.

**Back-pressure coalesces to the newest staged snapshot, losslessly.** A snapshot that is
never claimed is never encoded, so it never advances the delta encoder's `_lastSent`, and
the next one encoded carries every change since the last snapshot actually sent. This
*fixed* a pre-existing bug: the old order encoded on the tick, advanced `_lastSent`, and
only then handed the envelope to a bounded channel that drops the oldest under load — so a
dropped frame's updates were recorded as sent and never retransmitted until the next
keyframe.

The visible consequence is that **ticks and snapshots are no longer 1:1 when the writer
lags**. A lagging client now gets fewer, fresher snapshots instead of a backlog of stale
ones. That is a deliberate behaviour change, not an internal detail.

**Two bugs were made and caught here, both silent by nature.** Gating the marker on "no
job already pending" is a permanent starvation bug, because the bounded queue drops the
oldest and a lost marker would have stopped that connection's snapshots forever; markers
are now unconditional and surplus ones cost nothing. And reading the buffer index outside
the lock while the write task flipped it let a slow gather write into the buffer being
encoded.

**What this measured about the tick, which matters more than the change itself.** Splitting
the old broadcast by hand at 200 players: AOI gather ~874–1177 µs/tick,
`SnapshotDeltaState.Encode` ~998–1272 µs/tick, protobuf `ToByteArray` ~79–144 µs/tick.
Serialization proper is 4–6% of the tick, not the 80% the original analysis assumed.

> **⚠️ Unverified attribution — order-of-magnitude only (#162).** The harness that produced
> this split was never committed, so its clock cannot be read back, and this host's
> `CLOCK_REALTIME` runs 10-17% fast with unstable skew (#153). A percentage is a µs
> numerator over a tick-duration denominator, so unlike an A/B ratio a clock skew does not
> cancel — and "serialization is not the bottleneck" is precisely the shape of claim a
> skewed denominator can invert. Replace it by re-running the split with
> `GameServer.Tests/Bench/TickBreakdownBench.cs`, which is committed and measures with
> `Stopwatch.GetTimestamp` only (`BENCH_TICK=1`).

The
two real terms are the AOI gather and `Encode`'s 134 699 B/tick of `EntitySnapshot`
objects, which is a pooling problem. Neither is an ECS problem.

The AOI term is no longer a plain scan. A uniform spatial grid is rebuilt once per gather
scope with each entity's `EntityView` composed into it, and queries take it when the
population is spread over at least 96 cells — 1.9-2.4x on the stock 1000x1000 map at 200
players, parity when the population clumps, never slower. The first attempt at this index
was 2.8x *slower* and was reverted; what changed is issue #237's trimmed compose, which
made the composed view small enough to live inside the index. `backend/docs/BENCHMARK.md`
Part X has the numbers and Part V has the history.

### Systems, the schedule, and where simulation state lives

The enemy phase is three `IEcsSystem`s in a `SystemSchedule`, run inside one world write
scope. Each declares an `Order` and a `ComponentAccess` of reads and writes; ordering is
declared, not the order three calls happen to appear in, and a duplicate `Order` is
rejected at construction.

**Systems iterate chunks when the work is per-entity-linear.** `EnemyMoveSystem` walks
`Span<Position>` and `Span<Health>` through a `SimChunk` view, with the per-chunk body a
`struct` visitor passed by `ref` so the call devirtualises and nothing is allocated.
`EnemySpawnSystem` and `EnemyReapSystem` keep handle access on purpose — spawn creates and
has no array to walk; reap decides per entity and then performs a structural change, which
needs an identity a component span does not carry.

**Simulation state lives in the world.** The spawner's wave accumulator and id counter were
private fields on the system — invisible to the world, so unsnapshotable, unpersistable,
and not reset when the world is. They are an `EnemySpawnState` component on a singleton
entity that carries only that component, so it matches none of the queries requiring the
seven standard ones and can never surface in a snapshot, an AOI scan or the entity count.
`SimulationStateArchitectureTests` now fails the build on any mutable instance field in a
phase or system, with `[SimulationScratch]` the one sanctioned exception for buffers that
carry nothing between ticks. It was verified to fire by putting the original field back.

**The core does not name the gameplay.** `CountWith<TTag>()` and
`QueryWith<TTag>(Span<EntityHandle>)` replaced an `EnemyCount` property and an enemy-named
query. The status endpoint's number comes from `ServerOptions.StatusEntityCount`, supplied
by `Program.cs`; the `EnemiesAlive` JSON field name is a client contract and is unchanged.

**Cost of the generator ban.** `SimChunk` exposes one fixed component set because a general
N-component chunk query needs either a source generator — banned, since the AOT hint guard
cannot enumerate generated query shapes — or a combinatorial hand-written API. A system
with a different set means adding an explicit shape or justifying handle access.

This measured nothing: 108 B/tick before and after. Steady state is 4–6 enemies. It was
taken as a shape change, before gameplay is written against the seam.

### The `Shared.GameLogic` boundary is unchanged

No `Arch.Core` type appears anywhere in `Shared.GameLogic` — not `World`, not `Entity`,
not `QueryDescription`, not a component attribute. `EcsWorld` composes an `EntityState`
out of components on the way out and writes components back on the way in; the shared
static functions (`MovementSystem.TryMove`, `CombatLogic.*`, `Vec2.DistanceSq`) are
called with plain structs and never see the ECS.

The cost is a struct copy per entity per read, on the paths that still compose one — the
input path no longer does (see "Two ways in", above). It is the price of keeping the
client's prediction code free of a pre-1.0 server dependency (ADR-10, "Why not share the
ECS"), and it is why the remaining round trips are being removed one caller at a time
rather than by reshaping `Shared.GameLogic`.

### AOT hints: what breaks, and the guard that stops it (ADR-11)

`Arch.Core.Chunk` allocates one backing array per component type through
`System.Array.CreateInstance(Type, int)`. Under NativeAOT the array type `T[]` for a
user-defined struct exists only if ILC saw it constructed statically somewhere.
`GameServer/World/ArchAotHints.cs` constructs one array per component type in a
`[ModuleInitializer]`.

**This was re-measured on this branch, not taken on trust.** Commenting out the single
`new Locomotion[1],` line and publishing produced:

- `dotnet build`: clean.
- `dotnet test`: 500 passed, 0 failed. The suite runs on CoreCLR with a JIT and
  structurally cannot see this.
- `dotnet publish -c Release`: clean. **No warning naming `Locomotion`.**
- The native binary: started, logged `Game server listening on 127.0.0.1:...`,
  accepted the TCP connection — and then threw on the first player join:

  ```
  System.NotSupportedException: 'GameServer.World.Components.Locomotion[]' is
  missing native code or metadata.
  ```

Note where it threw. The first archetype creation is the **first player spawn**, not
startup. A smoke check that starts the binary and confirms it listens would report
green on a binary that cannot accept a single player. The CI smoke step therefore runs
the real cross-language handshake (`GAMESERVER_NATIVE_BIN` in
`.github/workflows/ci-dotnet.yml`), not a liveness probe.

**The guard.** `GameServer.Tests/World/ArchAotHintTests.cs` reflects over the GameServer
assembly, collects every struct that is either declared in `GameServer.World.Components`
or carries `[EcsComponent]`, and fails when one is absent from
`ArchAotHints.HintedComponentTypes`. That property is derived from the constructed
arrays themselves via `GetElementType()`, so there is no second list to drift out of
sync — the guard checks the hints, not a description of them. A companion test rejects
stale entries in the other direction.

**The guard has been observed to fire.** Adding an unhinted `GuardProbe` component made
`EveryComponentType_IsHintedForNativeAot` fail naming `GuardProbe` and telling the
author which line to add. It was then removed.

### Known follow-ups

- **ADR-7's benchmark numbers are void.** 45.9 KB/s per client and ~82 MiB at 200
  players were measured against `GameWorld`. Storage changed underneath the tick loop;
  re-run `backend/docs/BENCHMARK.md` before quoting either again.
- **`EntityState.Id` is still a `string`.** See above. Arch's ergonomics make the split
  more attractive than before — the index lookup is now the only hash on the read path,
  and it would disappear — but it is a separate piece of work.
- **Arch pulls in `Collections.Pooled` 2.0.0-preview.27, which produces AOT and trim
  analysis warnings** (`IL3053`, `IL2104`) on publish. Every other dependency in
  `GameServer.csproj` is warning-free, so this is a new exception to that file's
  standard. The binary works — the E2E suite passes against it — but the warnings are
  unexamined, and they are the noise a future real warning would hide in.

## Collections.Pooled AOT warnings (audited 2026-08-11)

`Arch` pulls in `Collections.Pooled 2.0.0-preview.27`, and it is the only dependency in
`GameServer.csproj` that is not AOT-clean. The publish summarises it as two lines:

```
warning IL3053: Assembly 'Collections.Pooled' produced AOT analysis warnings.
warning IL2104: Assembly 'Collections.Pooled' produced trim warnings.
```

Published with `-p:TrimmerSingleWarn=false`, those expand to **37 individual
diagnostics — 19 IL3050 and 18 IL2026 — all in a single type**,
`Collections.Pooled.PooledEnumerableJsonConverter` and its six nested
`*ConverterInner<T>` classes. They are the expected trio for a reflection-based JSON
converter: `Type.MakeGenericType`, `JsonSerializerOptions.GetConverter`, and the
reflection-based `JsonSerializer.Serialize`/`Deserialize` overloads.

### Why the converter is in the binary at all

`PooledList<T>`, `PooledSet<T>`, `PooledQueue<T>`, `PooledStack<T>`,
`PooledCollection<T>` and `PooledObservableCollection<T>` each carry
`[JsonConverter(typeof(PooledEnumerableJsonConverter))]` (confirmed by reading the
assembly's metadata). That attribute is a static reference from a type Arch uses to the
converter, so ILC roots the converter, compiles it — 69 method bodies appear in the ILC
map file — and analyses it. **The warnings are produced by the attribute, not by any
call site.** Nothing has to call the converter for them to appear.

### Why it cannot fire

A `JsonConverterFactory` is invoked only when System.Text.Json builds a `JsonTypeInfo`
for an annotated type, and only the **reflection-based resolver** consults
`[JsonConverter]` on an arbitrary type. Four facts, each checked separately:

1. This assembly never uses that resolver. Every `JsonSerializer` call site passes a
   source-generated `JsonTypeInfo` from a `JsonSerializerContext` declared next to it:
   `AgonesSdk` (`AgonesJsonContext`), `ContentLoader` (`ContentJsonContext`),
   `GameManifest` (`ManifestJsonContext`), `EventPublisher` (`EventJsonContext`),
   `KickEvents` (`KickJsonContext`), `MapLoader` (`MapJsonContext`), `NakamaClient`
   (`NakamaJsonContext`, eight calls) and `MetricsEndpoint` (`ServerStatusContext`):
   15 calls in 8 files after the JWT parity change, counted with
   `grep -rn --include='*.cs' "JsonSerializer\." GameServer/ | grep -v '///'`, which drops
   doc-comment lines (one, in `Content/ContentJson.cs`, names `JsonSerializer.Deserialize`
   without calling it). `JwtValidator` now walks `Utf8JsonReader` directly for
   explicit duplicate-member and claim-type checks; it makes no serializer calls.
   No call passes a `JsonSerializerOptions` or
   names a type without its `JsonTypeInfo`. Some serialised types do hold ordinary
   collections (`ServerStatus.InputsRejectedByReason` is a `Dictionary<string, long>`),
   and the source generator emits code for those itself; none is a Pooled type (fact 4).
   An earlier revision of this item said "all three call sites" and "strings only, no
   collection of any kind"; both stopped being true as the Nakama, Agones, content,
   manifest, kick and `/status` paths were added.
2. `Arch.dll` has **zero** System.Text.Json member references. It uses the Pooled
   collections as storage and never serialises them.
3. `Collections.Pooled` has **no `ModuleInitializer` and no `<Module>` cctor**, so it
   never registers these converters globally into a shared `JsonSerializerOptions`.
4. No source file in `GameServer/` or `Shared.GameLogic/` names a Pooled type.

### The trigger condition, and why it is not the Arch-hint hazard

For any of the 37 to become a real failure, someone would have to (de)serialise a Pooled
collection — directly or as a member of another type — through a reflection-based
`JsonSerializer` overload. `CreateConverter` would then call `Type.MakeGenericType`, and
under NativeAOT that instantiation may not exist in the binary.

This is worth contrasting with ADR-11's missing-hint bug, because they look similar and
are not. **The hint bug fired on an ordinary action — a player joining.** No new code was
needed; the hazard was latent in the normal path and only the rarity of an archetype
decided when you noticed. **This one requires code that does not exist**, and writing it
would be a deliberate act.

### The guard

That distinction is what the justification rests on, and it is a property of *our* code
rather than of the dependency — so it is enforced rather than asserted.
`GameServer.Tests/Aot/JsonReflectionGuardTests.cs` reads the compiled GameServer
assembly's metadata, finds every `JsonSerializer` member reference, and fails on any
whose signature lacks a `JsonTypeInfo` or `JsonSerializerContext` parameter. It reads
metadata rather than source, so generated code counts and a `using` alias or helper
wrapper cannot hide a call.

**Verified to fire:** replacing `EventPublisher`'s source-generated call with the
reflection-based `JsonSerializer.SerializeToUtf8Bytes(payload)` failed the test, naming
`JsonSerializer.SerializeToUtf8Bytes(!!0, JsonSerializerOptions)`. Reverted.

### What was rejected

- **Suppressing with `NoWarn`.** The whole value of `GameServer.csproj`'s convention is
  that every entry was actually checked; a suppression would make the next genuinely
  dangerous dependency indistinguishable from this one. The summary IL3053/IL2104 lines
  stay as the standing reminder that this package is on a `-preview` version.
- **`<JsonSerializerIsReflectionEnabledByDefault>false</JsonSerializerIsReflectionEnabledByDefault>`.**
  Tried it; **the warning count stayed at exactly 37.** The feature switch trims the
  reflection resolver, but the `[JsonConverter]` attribute roots the converter
  independently, so ILC still compiles and analyses it. It would be a defensible setting
  on its own merits — it turns "we only use source-generated JSON" into a runtime
  guarantee — but it does not address these warnings and is not part of this change.

### Standing risk

`Collections.Pooled 2.0.0-preview.27`'s newest target framework is **`netcoreapp3.0`**;
the build resolves `lib/netcoreapp3.0/` into a .NET 10 NativeAOT binary. That is a large
version gap on a pre-release package this project did not choose directly. Re-run this
audit on any Arch upgrade — `dotnet publish -p:TrimmerSingleWarn=false` and diff the
diagnostic list against the 37 recorded here.

## Multi-Rate Simulation Scheduler (2026-08-14)

### What it replaced

One loop, one rate. `TickLoop` woke every `1 / GAMESERVER_TICK_RATE` seconds (15 Hz by
default), ran everything there was to run, and broadcast a snapshot. Every piece of
simulation therefore paid the same price: enemy AI ran as often as movement integration,
and movement integration ran no more often than enemy AI. The only way to make combat
feel tighter was to raise the rate for *everything*, which multiplies snapshot bandwidth
by the same factor — so the rate was pinned by the most expensive thing in the loop and
by the wire, not by what any individual system needed.

The loop is now driven by three groups at independently configured frequencies.

### Groups are responsibilities, not frequencies

`SimulationGroup` has three members — `Critical`, `World`, `Background` — and the names
describe what belongs in each, never how fast it goes:

- **`Critical`** — latency-sensitive, prediction-relevant work: player input, movement
  integration, combat resolution. Runs on every base tick; this group *is* the base rate.
- **`World`** — world simulation: AI, spawning, despawning, non-critical entity updates.
  Also the cadence of the snapshot broadcast, which is why demoting it changes what
  clients *see*, not only what the server computes.
- **`Background`** — work where a delay of a whole interval is explicitly acceptable. At
  the default 5 Hz that delay is 200 ms, which is a gameplay judgement rather than a
  performance one.

Naming them `Hz60`/`Hz15`/`Hz5` was rejected for a concrete reason: the frequencies are
configuration (`SIM_CRITICAL_HZ`, `SIM_WORLD_HZ`, `SIM_BACKGROUND_HZ`), so a group named
after its rate becomes a lie the first time an operator changes one, and every reference
to it in gameplay code becomes misleading at the same instant.

A system declares its group through `IEcsSystem.Group` and nothing else about frequency.
It never counts ticks, never tests `tick % n`, never reads a configured Hz. That is the
property that makes the rate model auditable: "what runs at what rate" is answerable by
reading `SimulationRates` and `SimulationSchedule`, and changing a rate is a
configuration change rather than a code change. `Group` defaults to `World` — world
simulation is what a system did before groups existed, so an implementation that says
nothing keeps its old cadence rather than being silently promoted to the base rate.

### The base tick, and why integers rather than a float accumulator

The obvious way to run several rates in one loop is an accumulator per group: add the
wall-clock delta each frame, fire when it crosses `1/Hz`, subtract. It was rejected on
three counts, all of which matter to this server specifically:

1. **It drifts.** The residual after each fire is a float, and the error compounds.
2. **"Which tick did this run on" stops having an answer.** Group boundaries land
   wherever the accumulator happened to cross, so a group run is not attached to a tick
   number.
3. **It is not reproducible.** The same inputs replayed on another machine produce a
   different schedule, because the schedule depends on frame timing rather than on
   counting.

Point 2 is disqualifying on its own. Tick numbers here are *identities*, not timestamps:
`ack_tick` on the wire is the client's reconciliation anchor, cooldowns are stored as
`Combat.CooldownUntilTick` and compared against the tick counter, and the keyframe phase
is derived from tick arithmetic. A scheduling mechanism that makes tick identity fuzzy
undermines all three.

So there is exactly one counter. `SimulationRates.BaseHz` is **derived, not configured**:
it is the critical rate, because the critical group runs on every base tick by
definition. Each group reduces to an integer `Every` — base ticks between two runs —
computed as `BaseHz / groupHz`, and `RunsOn` is

```csharp
(baseTick - 1) % every == 0
```

The counter starts at 1 (`_currentTick++` is the first statement of `TickOnce`), so the
`-1` makes every group fire together on tick 1. That alignment is what makes the schedule
diagrammable and testable:

```
base tick   1  2  3  4  5  6  7  8  9 10 11 12 13 ...   (60 Hz, period 16.7 ms)
critical    x  x  x  x  x  x  x  x  x  x  x  x  x
world       x           x           x           x       (every 4)
background  x                                   x       (every 12)
snapshot    x           x           x           x       (world rate)
```

### Every rate must divide the base rate exactly, or the server refuses to start

`SimulationRates.TryCreate` rejects, with an operator-facing message naming the variable
at fault and listing the divisors of the base rate:

- any rate ≤ 0, or > `MaxHz` (240) — the ceiling is not a hardware claim, it turns a typo
  like `SIM_CRITICAL_HZ=6000` into a startup failure instead of a busy loop that starves
  the network threads on the same box;
- `world > critical`, or `background > world` — the critical group is the base timeline
  and must be the fastest, or the group names stop describing what runs when;
- `critical % world != 0` or `critical % background != 0`.

The divisibility rule is the load-bearing one. A configuration like 60/25/5 has no
integer timeline at 60 Hz: its true common base is 300 Hz, so honouring it would silently
run the whole server five times faster than anyone asked for. `Program.cs` treats a
rejected configuration as fatal (`return 2`) rather than falling back to a default,
because a server that quietly substitutes 60 for an unusable 25 is a server whose measured
behaviour does not match its configuration — the failure mode that makes a
misconfiguration unfindable.

`GAMESERVER_TICK_RATE` still works and still means what it meant. When it is set and no
`SIM_*_HZ` variable is, all three groups take that one rate (`SimulationRates.Uniform`):
one timeline, world due on every base tick, snapshots at the simulation rate — the
pre-multi-rate server byte for byte. That is what let the existing tick-sensitive and
byte-identity tests stand unchanged rather than being rewritten around the new model.

### The delta-time rule: each system integrates with its own group's dt

`SimulationRates.DeltaTimeFor(group)` returns `1f / HzFor(group)`, and a system is handed
that value at construction. `EnemySpawner` builds its three systems with
`rates.DeltaTimeFor(SimulationGroup.World)`; `InputHandler` is constructed with
`rates.CriticalHz`.

**Handing a world-group system the base dt would be a bug, not an inefficiency.** A
system that runs every 4th base tick but integrates `1/60` s of motion moves its entities
at a quarter speed, and the error is silent: nothing crashes, `EnemySpeed` simply stops
meaning units per second. The inverse — a critical system given the world dt — moves
everything four times too fast. Because the dt travels with the group rather than being
read from a global, `units per second` means the same thing in every group, and moving a
system between groups changes when it runs without changing how far it moves.

This rule has a second edge, visible in `InputHandler`. It takes the **critical** rate for
both of its rate-derived values: the movement dt is the critical timestep, and
`GameConstants.AttackCooldownTicks` counts base ticks, because `Combat.CooldownUntilTick`
is compared against the base tick counter. Deriving the cooldown from the world rate
would make a 500 ms cooldown last 2 s at 60/15. The rule is not "use your group's dt for
everything" but "use the rate of the timeline the value is measured against".

**The consequence for movement.** `move_x`/`move_y` are a *direction*, and
`MovementSystem` requires travel distance to depend on wall-clock time and speed, "never
on how many input packets a client sends". That held only while the simulation rate and
the client's send rate matched. At a 60 Hz base with a client sending at 10–15 Hz,
integrating solely on packet arrival makes speed proportional to send rate. So
`InputHandler.ApplyHeldMovement` integrates the newest held direction once per base tick
for players who sent nothing that tick, bounded to `MaxBankedTicks` — 250 ms at every
rate — after which the direction expires and the player coasts no further.

The bound used to be `WorldEvery`, one world interval, and the pass was gated off entirely
when every group ran at one rate. Both were wrong in the same way: they treated the expiry
as a statement about the client's send rate. A 15 Hz client's packets were measured
arriving 4.19 base ticks apart against a 4-tick window, so the average interval already
overran it, and the single-rate configuration `staging` runs — where the pass did not run
at all — was the worst case rather than the safe one. The expiry answers "has this client
gone quiet", so its budget is a silence timeout.

Every step is one tick, at both ends of the wire. That is what makes prediction hold: over
any interval client and server each take one step per tick, so the distances are equal by
construction. Recovering time lost to per-tick coalescing by growing a step — `dt =
min(elapsed, cap)`, the shape this file specified until 2026-08-24 — restores the distance
and destroys the agreement, because the client never took the oversized step and is snapped
back by it.

### Replication is gated to the world rate, not the base rate

The snapshot broadcast is behind `_rates.RunsOn(SimulationGroup.World, _currentTick)` in
`TickLoop.TickOnce`; on a base tick where the world group is not due, the loop records its
metrics and returns before gathering viewers. Simulating at 60 Hz does not mean
replicating at 60 Hz, and the two must not be allowed to become the same number by
accident. Two independent consequences if they were:

1. **Bandwidth.** Sending every base tick quadruples outbound bytes per client at the
   default 60/15. The measured 45.9 KB/s per client at 200 players
   (`backend/docs/BENCHMARK.md`) would leave the `< 50 KB/s` mobile budget ADR-7 sets —
   to deliver intermediate state the client interpolates across anyway.
2. **The keyframe interval silently changes meaning.** It counts *snapshots*, not
   seconds: 30 snapshots is 2 s at 15 Hz and 0.5 s at 60 Hz. The same constant would
   quadruple full-keyframe bandwidth on top of the delta increase, without anyone editing
   a number.

Gating at the world rate keeps both properties fixed, and keeps the client's snapshot
buffer and interpolation window sized against a rate that did not move.

### Group order is fixed: Critical → World → Background

`SimulationSchedule` runs the due groups in that order and the order is not configurable.
It encodes a **write-ownership rule**: on a tick where several groups are due, the faster
group's writes land before the slower group reads them, so a slower group can never
overwrite a newer value from a faster group with a staler one computed earlier in the
same tick. Reversing it would let the 5 Hz group clobber a 60 Hz combat result — the
precise cross-rate hazard that multi-rate scheduling introduces and that a single-rate
loop cannot have.

Within a group, ordering is each system's declared `Order`, with duplicates rejected at
construction exactly as before. The duplicate check is now **per group**: two systems in
different groups never run in the same pass and so cannot be ambiguous with each other,
and forcing globally-unique `Order` values would couple unrelated groups' numbering for
nothing.

### Groups may be empty, and today two of them are

`SimulationSchedule` skips a group with no systems entirely — it does not take a write
scope, and it does not increment the group metrics. In the current build every
`IEcsSystem` declares `World` (the three enemy-AI systems); the critical group's work
lives in the tick-loop body rather than in declared systems, and the background group
ships with nothing at all.

That is a real state rather than a gap. Nothing in the current simulation can tolerate a
200 ms scheduling delay without a visible behaviour change, and inventing a tenant for
the background group so the diagram looks complete would be shipping a regression to
satisfy a picture. The infrastructure is here, tested, and documented with the rule for
what may go in it: a system belongs in `Background` when a whole interval of delay is
acceptable *as gameplay*, not merely when it is cheap.

### Overload policy: drop the backlog, never chase it

The loop keeps a deadline in `Stopwatch` ticks and advances it by one period each
iteration. The period is computed as `Stopwatch.Frequency / BaseHz`, not as
`1000 / BaseHz` milliseconds: integer millisecond arithmetic truncates 16.67 to 16, a 4%
fast clock — 2.4 extra ticks per second, with every duration expressed in ticks short by
the same factor. The old loop could afford that truncation because `1000/15` is exact;
the base rate cannot.

When a tick runs long, `gameserver_tick_overruns_total` is incremented and the deadline is
advanced without sleeping, so one slow tick is absorbed by the next few. Past
`MaxLagTicks` (8) base ticks of accumulated lag the backlog is **dropped in one step**:
the counter `gameserver_tick_backlog_dropped_total` is increased by the number of ticks
lost, a WARNING is logged, and the deadline is resynchronised to now.

The alternative — running the missed ticks back to back — is the unbounded catch-up loop.
Each catch-up tick costs more than the budget it is trying to reclaim, so a server that
falls behind falls *further* behind, and the mechanism meant to preserve real-time pacing
is exactly what stops it recovering. Dropping instead means simulation time runs slower
than wall time under sustained overload. That is a genuine cost — tick-based timers
advance less than the elapsed clock, inputs in the dropped window are never applied, and
whole world intervals vanish from the delta stream — but it is **visible, bounded and
measurable**, which a spiral is not. Both counters and how to read them:
`docs/METRICS.md`.

## Where the tick budget goes, and when parallelism pays (2026-08-19)

Read this **before** adding a system, and before reaching for a parallel anything. It is
written for someone starting gameplay work who wants to know what a new system costs and
whether it can be spread across threads. Every number below is measured on the 12-core
developer box that also hosts the load generator (ADR-7); treat them as ratios and
thresholds, not as absolutes for other hardware.

### The budget is not where it looks like it is

At 200 viewers, one `TickOnce`:

| Phase | Cost | Share |
|---|---|---|
| AOI gather (`_world.ReadAll(_gatherViews)`) | ~95-110 µs | **77-83%** |
| Input apply | ~15 µs | ~12% |
| `ConnectionManager.CopyTo` | 3-9 µs | ~5% |
| **`SimulationSchedule.RunDue` — every system, all of them** | **0.5-1.9 µs** | **<2%** |
| Structural drain | 0.1 µs | ~0% |
| **TickOnce total** | **121-135 µs** | |

At 500 viewers `TickOnce` is ~897 µs and the gather is 79-88% of it.

The consequence for anyone adding gameplay: **you are spending from the 0.5 µs line, not
from the 121 µs one.** The entire current schedule — three enemy systems over at most
`EnemyAiTuning.MaxEnemies` (30) entities — costs less than one percent of a tick. A new
system has an enormous margin before it registers at all, and optimising the schedule
before it does is optimising 2% of the tick.

The gather is O(viewers × entities) with no spatial index, at a consistent **2.5-3.9 ns
per entity examined**. A uniform grid was built and measured 2.8× *slower* at realistic
density, because the cost is composing matches rather than testing distances
(`backend/docs/BENCHMARK.md` Part V). Do not propose one again without reading that first.

### Thresholds: check your workload against these before parallelising

| Question | Threshold | Live workload today |
|---|---|---|
| Is component work worth `UpdateComponentsParallel`? | **~8 000 entities** at 4 workers | 30 enemies — 250× below |
| Is the AOI gather worth `ReadAllParallel`? | **~500 viewers** | opt-in, off by default |
| …at 200 viewers? | disputed — see below | |
| …at 50 viewers? | **never** — the phase is 13-17 µs, dispatch is more | |

Dispatching the parked worker pool costs **~13-18 µs per additional worker** (empty region:
21 / 37 / 84 µs at 2 / 4 / 8 workers hot, 32-35 / 52-54 / 94-95 µs parked). Any phase you
want to split has to be worth clearly more than that. Crossover sweep for component work,
`w=4` against serial: 1.46× *slower* at 4 000 entities, parity at 8 000, 0.68× at 16 000,
0.36-0.41× at 128 000-256 000.

The AOI-gather figure at 200 viewers is **disputed between two measurements** and is
recorded that way on purpose. The gather phase measured in isolation is 2.06-2.08× faster
at four workers across three runs (inside 1% of each other); the same change measured
through the whole tick read 1.27× and then 0.96×. At 500 viewers both agree on a gain
(1.8-2.4× phase-level, 2.0-2.7× through the tick), which is why
`TickLoop.GatherParallelMinViewers` is 500 rather than 200. If you move it, move it on a
through-the-tick measurement.

### What not to do: parallelising the system schedule

**Do not.** At the live workload it is a **118× regression** — three enemy-sized passes
over 30 entities cost 1.6 µs serial and 188 µs as three parallel regions. It was a
782-824× regression before the worker pool; the pool improves the constant, not the verdict.
Even at 1 000 entities it is still 5.5× slower. The schedule is 0.5-1.9 µs of a 121 µs
tick; there is nothing there to win.

### The condition under which that answer changes

Two or more **non-structural** systems whose component sets are **disjoint**, over a
workload past the ~8 000-entity threshold. Both halves are checkable rather than matters
of judgement:

- Disjointness: `Server.ComponentAccess.IsDisjointFrom`. Build the two systems' accesses
  and assert it. It returns false for any structural system, which is why spawn and reap
  can never be paired with anything.
- Workload: the sweep in `ParallelPrimitiveBenchmark.Bench2b_CrossoverSweep`, re-run for
  your body rather than the synthetic one.

If either fails, the answer is still no.

### How to measure your own change

Two harnesses are committed. Neither runs in a normal `dotnet test`; both print their
results rather than asserting them, because a timing assertion on a shared box is a flake
generator (ADR-12 decision 7 wants a measurement, not a green check).

```bash
BENCH_PARALLEL=1 dotnet test -c Release --filter "FullyQualifiedName~ParallelPrimitiveBenchmark" -l "console;verbosity=detailed"
BENCH_PARALLEL=1 dotnet test -c Release --filter "FullyQualifiedName~AoiGatherBenchmark"        -l "console;verbosity=detailed"
BENCH_TICK=1     dotnet test -c Release --filter "FullyQualifiedName~TickBreakdownBench"        -l "console;verbosity=detailed"
```

The tick-breakdown figures in the table above come from `TickBreakdownBench`, which is on
branch `bench/gameserver/tick-breakdown` and is **not merged yet** — the first two
harnesses are on this branch, the third is not. Check before you rely on the command.

A fourth harness prices **per-client downstream snapshot bandwidth** in process, on simulated
ticks, so host load does not move the bytes:

```bash
BENCH_TICK=1 BENCH_BW_ARM=control BENCH_BW_MOVEMENT=engaged BENCH_BW_RUN_ID=local dotnet test -c Release --filter "FullyQualifiedName~SnapshotBandwidthBench" -l "console;verbosity=detailed"
```

`SnapshotBandwidthBench` runs the real tick loop, enemy spawner and snapshot encoder at 25, 50, 100
and 200 players and prints sealed-estimate KiB/s per client, the per-field byte attribution and the
per-entity update gap. `BENCH_BW_ARM` picks one no-wire-change lever (keyframe interval, AOI radius,
world rate, tiered schedule, snapshot byte cap). It measures bytes, not tick CPU. Record:
`backend/docs/measurements/2026-12-09-bandwidth-i2.md`.

Rules that are not optional, each one bought with a wrong number:

1. **`Stopwatch`, never a wall clock.** This host's `CLOCK_REALTIME` runs 10-17% fast with
   unstable skew (#153), so a `DateTime` figure is wrong by a double-digit percentage and
   wrong by a *varying* amount.
2. **Interleave the arms you are comparing, round-robin, within one run.** The 500-viewer
   serial gather median moved 707 → 1244 µs between runs, a 76% swing — larger than most
   of the deltas on this page. Quote ratios from same-run arms; never compare absolute
   numbers across runs.
3. **Warm the JIT before the first configuration.** The first configuration measured in a
   process runs on tier-0 code and reads impossibly flat: one sweep timed 500 entities
   slower than 2 000, and 30 entities at 103 ns/entity against 9.5 ns/entity for the same
   body at 10 000. Per-arm warm-up rounds do not fix it. `ParallelPrimitiveBenchmark.WarmUpJit`
   is the pattern — exercise the whole shape on a throwaway world, then sleep briefly so
   the background tier-1 compiles land.
4. **Beware a pool that spins between dispatches.** It inflates whatever is measured near
   it. With a 25 µs worker-side spin, a serial pass over 30 entities measured 12.5 µs; with
   the spin off, 1.9 µs — a 6× phantom. This is why `SimWorkerPool` parks its workers
   immediately and only the region owner spins. A `Barrier`-based pool is worse again:
   150 µs at 4 workers against 48 µs for a semaphore rendezvous.
5. **Report median, p99, min and the run-to-run spread.** A median alone hides that the
   p99 on this box is routinely 3-10× it.

### This section describes core, not gameplay

`backend/TEAM.md` holds the project to **core plumbing only, no gameplay content**,
because gameplay written before the flows are proven has to be rewritten when a flow
changes. The three enemy systems live under `Scaffolding/` and that directory name is the
statement — they exist so the schedule has something to run, not as a design for enemies.

The line to keep when you start real gameplay: **synthetic load inside a benchmark is
fine; synthetic gameplay inside `GameServer/` is not.** If a performance change only looks
good against a workload you invented to justify it, the measurement is the thing that is
wrong.

## Admission hardening: pre-join bounds, atomic capacity, bounded ingestion (2026-09-07)

Three findings from the 2026-09-07 workspace audit (F03, F04 and "make capacity
admission atomic"), fixed together because they are the same shape: work a peer
could make the server do with no bound and no owner.

### What it replaced

- **Pre-join connections had no deadline and no bound.** The accept loop spawned a
  handler per socket and awaited the first frame on the connection's own token, which
  nothing ever cancelled. A peer that connected and sent nothing — or two bytes of a
  length prefix, or a body cut off half-way — held a socket and a task indefinitely,
  outside `GAMESERVER_CAPACITY` (authenticated players only) and outside the heartbeat
  (started only after the join). The handler's `finally` disposed `conn`, which was still
  null on every early failure, so a malformed frame that threw left the transport with
  no owner at all.
- **Capacity admission was read-then-await-then-add.** The handshake compared
  `ConnectionManager.Count` to the limit, awaited the player-store load, then `Add`ed
  the connection. Every join in flight during the load observed the same free slot, so
  N concurrent joins against one remaining slot admitted N players. A user rejoining
  over their own still-open connection (the #229 fast-rejoin case) was the opposite
  failure: refused as a second player at a full server, when they were replacing one.
- **Input and transfer work was unbounded.** Every decoded `MsgInput` was appended to
  `EcsWorld._pendingInputs`; the tick coalesced movement to the newest input *after*
  the whole burst had been decoded, allocated and queued. Every `MsgTransferMap`
  started its own task, so two in a row ran two save-and-teardowns against one entity.

### What it is now

**Pre-join pool and deadline** (`HandshakeGate`, `GameServerHost.HandleConnectionAsync`).
The accept loop takes a slot in a bounded pool (`GAMESERVER_MAX_PENDING_HANDSHAKES`,
default 256) before starting the handler; beyond it the socket is closed on the spot
with no reply and counted as `pool_full`. The handler reads the first frame under a
deadline (`GAMESERVER_HANDSHAKE_TIMEOUT_MS`, default 5000) **linked to host shutdown**:
an idle peer, a partial prefix and a partial body all unwind at the deadline
(`timeout`); a complete frame that is not a well-formed `MsgJoinToken` is refused at
once (`malformed`); and stopping the host cancels every pending read. The deadline
covers what the peer controls — delivering the join frame and reading a rejection —
and deliberately not the player-store load after verification, which is server-side
work: a slow database is not the peer's fault, and cancelling it would tear down a
player who had already been admitted. The `finally` disposes the accepted transport on
every exit path, whether or not a `Connection` was ever constructed. The pool slot is
released when the join commits (the socket is a player then, counted under capacity)
or when the handler exits.

**Atomic capacity** (`AdmissionController`). A slot is *reserved* under one lock before
the awaited load and *committed* under the same lock when the connection is
registered; the reservation is released on every failure path in between. Occupancy is
the number of distinct users that are connected or hold a slot-consuming reservation.
Two semantics were decided here and are worth stating:

- A user who already holds a live connection is **replacing** it (the fast-rejoin
  case): the reservation costs no slot and the commit swaps the connection out. The
  one way that can fail is the connection being replaced disconnecting *during* the
  join while another user takes the freed slot; the commit then refuses rather than
  exceed the limit, and the entity goes to the ordinary reconnect hold.
- A user inside the reconnect hold window is **not an occupant**. The hold keeps their
  entity, not their slot — their rejoin is admitted like any other and takes exactly
  one slot. The alternative (holds retain slots) was rejected because it would make
  admission disagree with the `players_online` the registry publishes: a server that
  lost fifty players to a network blip would advertise fifty free slots and refuse
  every one of them for thirty seconds.
- A user inside the reconnect hold window is **out of reach**. `PlayerTag.Linkdead` is
  set when the hold starts and cleared when a session reattaches, and
  `PlayerTargetBuffer` — the one place the enemy systems ask where the players are —
  skips a held player, so it is neither chased, attacked, nor counted toward wave size.
  Without it a held entity was still a target: with player respawn on, a dropped
  connection meant killed during the grace, revived at the spawn point, and that spawn
  point persisted by the eviction save. The CD smoke test caught it on the dev cluster —
  it walked to x=4.83, disconnected, and its row came back x=0 y=0 hp=79/100. The point
  of holding the entity is that reconnecting within the grace puts the player back where
  they were; a held player that can be killed defeats it. **Not covered:** a *player*
  attacking a held player by id still resolves — there is no PvP content to exercise it.

**Bounded ingestion** (`EcsWorld.PushInput` with `InputIngress`). Coalescing moved from
the tick to ingest, under the same input lock: a movement-only input **replaces** the
sender's newest queued entry in place when that entry is also movement-only, so a
movement flood occupies one slot however fast it arrives. Inputs carrying an attack
target are never replaced and never replace — they are appended and they end the run
of replaceable movement behind them, so the queue keeps the client's order, which the
handler's monotonic tick check depends on. Those are budgeted per connection per
drain (`GAMESERVER_MAX_INPUTS_PER_TICK`, default 32) and the queue as a whole is capped
(`GAMESERVER_MAX_PENDING_INPUTS`, default capacity × budget). The per-connection state
lives on the `Connection` and is stamped with a drain epoch rather than cleared per
tick, so the world carries no per-user map on the input path. The tick's own
coalescing stays as the backstop for the unbounded (no-ingress) path used by tests
and scaffolding.

**One transfer per connection.** `Connection.TryBeginTransfer` is a CAS; a second
`MsgTransferMap` while one is running gets `TransferMapResp{ok:false, error:"transfer
already in progress"}` from the send queue — never awaited on the read loop — and is
counted.

**Control messages cannot be starved by input.** Each connection's read loop is its
own task and dispatches `Ping`/`Pong`/`Resync`/`TransferMap` inline; nothing they need
passes through the input queue, and the input path itself neither awaits nor allocates
beyond the decode, so a flood on one connection costs that connection's read task and
a bounded slice of the shared queue, not the tick or anyone else's acknowledgements.
`InputIngestionTests.InputFlood_FromOneConnection_StaysBounded_AndOthersStillAcked`
is the live-path proof, per the rule in `backend/TEAM.md`.

### Observability

`gameserver_handshakes_pending` (gauge), `gameserver_handshakes_rejected_total{reason}`,
`gameserver_inputs_dropped_total{reason}`, `gameserver_inputs_coalesced_total`,
`gameserver_transfers_rejected_total`, and the `/status` fields `handshakes_pending`,
`handshakes_rejected`, `inputs_dropped`, `transfers_rejected` — see `docs/METRICS.md`.
All are separate from `players_online`, which was the point: the pre-join phase was
invisible precisely because the only gauge counted authenticated players.

### Not done here

Source-IP controls with NAT allowance (also named in F03) are deliberately left out:
the game server sits behind a gateway that already carries per-IP limiting, and a
per-IP table here would need a design for shared NATs before it stops being a way to
lock a whole campus out. The bounds above make a flood cost the flooder a bounded
number of sockets for a bounded time, which is what the finding asked for.

## Kill rewards are exactly-once per batch id (2026-09-07)

`KillRewardBatcher` (`GameServer/Nakama/`) coalesces kills per killer and sends
one `reward_kills` RPC per batch per flush (#233). Until audit F06/F07 it
minted a new GUID on every send and **dropped** a batch whose answer never
arrived, because Nakama did not deduplicate and retrying an unknown outcome was
the double-gold path. That traded double gold for lost gold and, once a
backlog passed Nakama's 1000-kill cap during an outage, for a backlog that
could never be sent.

### Where the guarantee lives

Not here. Nakama's `reward_kills` now writes a receipt keyed by `batch_id` in
the same transaction as the wallet update and replays a resent id from that
receipt (`backend/nakama/docs/DESIGN.md`, same date). The game server's whole
job is therefore to **never send two different ids for the same kills**:

- a batch gets its id when it is cut from the per-killer pending count, and
  keeps it for every retry;
- kills that arrive while a batch is outstanding go into a *new* batch — they
  are never merged into an id that may already be filed at Nakama with the
  smaller count;
- the only thing that mints new ids besides cutting is a `TooLarge` (code 11)
  answer, which Nakama gives before touching the wallet.

With that, every non-`Granted` outcome — `NotGranted`, `Unknown` (timeout or
transport failure), `Partial` (gold landed, leaderboard did not) — is simply
re-sent with per-killer exponential backoff, flush interval doubling to 60s.
Nothing is dropped; `DroppedKills` no longer exists, `PendingKills` and
`RequeuedBatches` are the diagnostics.

### Splitting

The pending count is cut into batches of at most `DefaultMaxKillsPerBatch`
(1000, Nakama's `MaxKillsPerBatch`). 1001 kills become two batches, each with
its own stable id; a partially delivered split (first batch granted, second
timed out) retries only the second. Pending memory during an outage is one
`long` per killer with unsent kills plus ⌈backlog/1000⌉ small records per
killer with outstanding batches — bounded by *distinct killers since the
outage began*, not by the current online count, as the old comment implied.

### The crash window, stated honestly

Pending counts and cut batches live in memory. If the game server process
dies, whatever Nakama has not yet acknowledged is gone: at most one flush
interval (3s) of kills per killer in steady state, plus everything backed off
during a concurrent Nakama outage. That is gold and leaderboard score only —
no position, HP or inventory — and it is the same class of loss as kills that
land between the last save sweep and a crash.

A durable sender-side pending record was considered and not built.
`IPlayerStore` is a fixed `PlayerState(UserId, X, Y, Hp, MaxHp, MapId)` record
over a migrated Postgres schema (`Persistence/Migrator.cs`); a pending-rewards
table would mean a new migration, a new store method, a write per flush and a
recovery read on boot, to close a window that is already bounded and gold-only.
If that trade ever flips (real-money economy, or kill rewards that gate
progression), the shape is: persist `(killerId, batchId, kills)` when a batch
is cut, delete on `Granted`, replay the table on start-up — the receipts on
Nakama's side already make that replay safe.

### Every kill RPC names its game (ADR-33 D4, 2026-11-13)

`NakamaClient` takes the server's game (`ServerOptions.GameId`, from
`GAMESERVER_GAME_ID`; null or empty resolves to `cuvara`) and exposes it as
`NakamaClient.GameId`. The request DTOs of all three kill RPCs carry it as
`game_id`, always written, `cuvara` included:

| RPC | Sent by | Payload |
|---|---|---|
| `reward_kills` | `KillRewardBatcher`, via `RewardKillsAsync` | `{ game_id, user_id, kills, map_id, batch_id }`; since 2026-11-26 the batcher sends v2 `{ game_id, user_id, kills_by_type, catalog_version, map_id, batch_id }` ("Economy core" below) |
| `reward_kill` | `RewardKillAsync` | `{ game_id, user_id, victim_id, map_id }` |
| `submit_kill` | `SubmitKillAsync` | `{ game_id, user_id }` |

The batcher needed no change of its own: the game rides on the client it sends
through, so a retried batch keeps both its `batch_id` and its game. A Nakama
built before ADR-33 ignores the unknown field. A game-aware Nakama
(`backend/nakama/gamectx`) lets the payload's `game_id` select the game for an
HTTP-key call like these, checks it against its `GAMES` allow-list, and scopes a
non-default game's data names (`<game>.<name>`); the default game's names stay
bare. Tests: `NakamaGameIdTests` reads the serialized JSON of all three calls,
for an unset game (`cuvara`) and for another game.

## Downlink budget: bounding a snapshot by bytes, not by radius (2026-09-09)

Wire-visible behaviour: `docs/API.md`, "Downlink budget". This section is the *why*.

### The gap

The AOI radius was the only thing bounding a snapshot, and a radius bounds **area,
not population**. A town square, a world boss, a raid stack or a load test all put an
arbitrary number of entities inside one observer's circle, and the frame grew with
them — linearly, per client, per tick. There was an input-side flood guard
(`GAMESERVER_MAX_INPUTS_PER_TICK`) and nothing at all on the downlink, which is the
direction that scales with the *world* rather than with one client's keyboard.

### The shape of the fix

A per-connection byte cap on the snapshot payload (`GAMESERVER_MAX_SNAPSHOT_BYTES`),
applied inside `SnapshotDeltaState` — deliberately not in front of it.

**Why inside the delta encoder and nowhere else.** The dangerous version of this
feature is a filter that decides what to send *after* the encoder has decided what
the client knows. Do that and an entity is dropped from the wire while `_lastSent`
records it as delivered: the client is then wrong about that entity until the next
keyframe, with nothing on either side reporting an error. That is the same
silent-desync class as the `Speed`-in-`SentView` bug and the handle-reuse hazard.
Putting the budget inside the encoder makes the shedding decision and the
"what does this client have" bookkeeping the same pass over the same data, and the
rule is mechanical: `_lastSent` and `_handles` are written **only** on the line after
the bytes are appended to the message. A deferred entity touches neither, so:

- its old `SentView` stays in `_lastSent`, the next delta still sees it as changed,
  and it is re-offered — deferred, never lost;
- it is never given a handle, so no handle reaches the wire without the binding that
  introduces it, and the `resync`-on-unknown-handle contract holds by construction.

Despawns follow the same rule: a key leaves `_lastSent`/`_handles` only if its id was
actually written into `removed`. A deferred despawn is re-offered next tick because
the key is still in `_lastSent` and still absent from `_seen`.

`GameServer.Tests/Snapshot/SnapshotBudgetTests.cs` asserts this against a real
`SnapshotMerger` driven through a handle resolver that fails on an unbound handle,
with keyframes disabled — a convergence test that allowed a keyframe would pass
against an encoder that drops entities and marks them sent.

### Priority order

1. **The observer's own entity.** Everything else on screen can be interpolated or
   dead-reckoned for a few ticks without the player being able to name what changed.
   Their own character cannot: it is the reconciliation anchor, and a stale one reads
   as rubber-banding.
2. **Despawns.** A deferred despawn leaves a ghost — *wrong* state, not stale state.
3. **Longest deferral first.** This is what makes the scheduler fair rather than
   merely reasonable: an entity deferred on tick N outranks everything that became
   dirty on tick N+1, so the deferred set drains before the fresh set. With at least
   one entity admitted per snapshot — guaranteed, see the floor below — the longest
   any visible dirty entity waits is bounded by the number of dirty entities in that
   observer's AOI, and is **not** a function of session length.

   **With one qualification, found by testing the floor rather than assuming it.** The
   floor guarantees *one* candidate per snapshot, and priority 1 is the observer's own
   entity — so when a non-entity cost competes for the budget, which in practice means
   a large despawn backlog, that one slot goes to self every tick and everything else
   waits for the backlog to stop eating the remainder. Measured at **63 ticks against a
   dirty set of 6** in `UnderDespawnBacklog_AnEntityUpdateStillLandsEveryTick`. The wait
   is then the dirty set *plus* the backlog's drain time. Still finite and still
   independent of session length — the backlog is finite and draining, and the test
   asserts the high-water mark stops moving once it has drained — but it is not the
   dirty-set figure, and someone reading `max_shed_age` during heavy AOI churn should
   expect the larger one.
4. **Nearest first**, then AOI index as a deterministic tie-break.

**The floor.** The top-priority candidate is emitted whatever it costs, before the
despawn list. That makes the cap soft in exactly one place, and it buys two things:
an entity larger than the whole budget cannot be deferred for ever, and a steady
stream of despawns cannot consume the budget every tick and starve updates — which is
the premise the deferral bound rests on.

A premise with no test is not a premise. Deleting the floor outright left all ten of
the budget tests and all 1016 tests in the suite green, because every other test runs
with an empty or trivial despawn list and so never makes the floor the thing that
admitted an entity. `UnderDespawnBacklog_AnEntityUpdateStillLandsEveryTick` builds a
despawn backlog many times the budget and requires an entity update to land on every
snapshot regardless; it fails on the first budgeted tick with the floor removed.

### Two decisions that look arbitrary and are not

**Keyframes are budgeted too.** Exempting them looks kinder — a keyframe repairs
everything — but the crowd that makes a delta expensive makes the keyframe *more*
expensive, so the exemption would leave the cap open on precisely the worst frame of
the interval. The cost is honest and stated: `SnapshotMerger` clears its set on a
full snapshot, so an entity omitted from a keyframe disappears client-side and is
re-introduced by a following delta. Correct, never wrong state, but a visible pop —
and because the order is nearest-first, it happens at the edge of the circle.

**JSON connections are not budgeted.** Every byte figure in the encoder is a protobuf
size, and a JSON frame for the same snapshot is several times larger. Enforcing a
protobuf-derived cap on a JSON stream would report bytes that are not the bytes on
that wire, and a counter nobody can trust is worse than no counter. JSON is the
legacy encoding (ADR-9) and is expected to disappear; until it does, a JSON client's
downlink is bounded only by the AOI radius. Stated limitation, not an oversight.

### The default, and what it is derived from — corrected 2026-09-09 after a live run

8192 bytes of payload.

> **The original derivation of this number was wrong, and the first live run found it.**
> It read: 45.9 KB/s per client at 200 players over a 15 Hz broadcast is a ~3.06 KB mean
> snapshot (`backend/docs/BENCHMARK.md`), so 8 KiB is ~2.7× the mean and "must not engage
> at a load the server is known to handle". Both halves of that are unsound.
>
> **A cap binds on the peak, and the peak is the keyframe.** 3.06 KB is a *delta-weighted*
> mean — 29 snapshots in 30 are deltas, and a delta names an entity by a one-or-two-byte
> handle. A keyframe names it by its id string. Measured, with 13-character ids:
> **25.9 B/entity on a delta, 40.9 B/entity on a keyframe** — the keyframe is 1.6× the
> delta, so it crosses the cap at 1.6× fewer entities. Sizing a peak-bounding cap against
> a mean was the error.
>
> **What the default therefore actually does**, measured on a real server (see below):
> it starts shedding at **~200 entities in one observer's AOI** — on keyframes only — and
> starts clipping the steady delta stream at **~317**. 200 entities in one AOI is not an
> exotic load; it is the population BENCHMARK.md's own 200-player figure implies. So the
> claim that the default "should never engage at a load the server is known to handle" was
> false at exactly that load.
>
> `TheKeyframeCrossesTheDefaultBudgetBeforeTheDeltaDoes` derives both thresholds from the
> encoder rather than restating them, so this cannot silently rot again.

**The consequence, stated plainly.** A shed keyframe is not free: `SnapshotMerger` clears
its entity set on a full snapshot, so entities omitted from a keyframe disappear
client-side and are re-introduced by the following delta. Live, deferral age on the shed
keyframes was **1 snapshot** — so at ~200+ entities a stock server drops its outermost
entities for ~67 ms, once per keyframe interval (2 s by default). Correct, never wrong
state, but a visible flicker at the edge of the circle that the original note said would
not happen.

**8192 is left unchanged for now**, deliberately: the mechanism is sound, the artefact is
bounded and at the edge of vision, and changing a default is a product decision rather
than a correctness one. What has changed is that its behaviour is now measured and stated
instead of asserted. Anyone raising it should note that a cap sized to clear a keyframe at
population N needs ≈ 41 × N bytes.

Measured live, 10 players, 300 load-test entities in one AOI, `-movement still`
(2026-09-09, develop @ `0bc02a3`, image built from that commit):

| `GAMESERVER_MAX_SNAPSHOT_BYTES` | downlink B/s/client | entities shed | max deferral | despawns deferred | client resyncs |
|---|---|---|---|---|---|
| 0 (off) | 118 033 | 0 | 0 | 0 | 0 |
| 8192 (default) | 115 923 | 24 308 | 1 | 0 | 0 |
| 4096 | 61 469 | 714 989 | 3 | 0 | 0 |
| 2048 | 30 634 | 1 107 870 | 6 | 0 | 0 |
| 1024 | 15 264 | 1 310 048 | 12 | 0 | 0 |
| 512 | 7 570 | 1 422 288 | 25 | 0 | 0 |

The cap controls the wire as intended — halving it roughly halves the downlink — and the
default costs 1.8% of bandwidth at this population, all of it keyframe clipping.

### Cost when it does not bite

Zero when `GAMESERVER_MAX_SNAPSHOT_BYTES=0`: that path is the pre-budget encoder,
unchanged. With a budget configured and not exceeded, the encoder pays one extra
`CalculateSize()` per changed entity (the sizing pass) and emits in AOI order — the
bytes are identical to the unbudgeted encoder, which `SnapshotBudgetTests` asserts
tick by tick. Re-ordering happens only on a snapshot that actually sheds. That
property is what lets the budget ship on by default without invalidating
`SnapshotByteIdentityTests` or the golden vectors.

### Counters

A check nobody reads is not a check, so these surface both in Prometheus and on
`/status`: `snapshot_bytes` (real bytes on the socket, envelope included — divide by
players and uptime for the ADR-7 comparison), `snapshot_entities_shed`,
`snapshot_removals_deferred` (should stay flat at zero), `snapshot_max_shed_age` (the
observed deferral high-water mark, the number that says whether the bound above is
holding) and `max_snapshot_bytes` (the cap that produced them — the others say nothing
without it).

## Characters: state, bag and equipment in the game DB (2026-10-02, ADR-31)

ADR-31 moves the game-state key from the account to the character. Nakama owns the roster
(`character_*` RPCs); the game server owns everything a character carries, in three tables
added by migration `002_characters` (see `backend/deploy/docs/DATABASE.md`).

**Store.** `ICharacterStore` (`Persistence/CharacterStore.cs`) with `PostgresCharacterStore`
(same pool as the player store, `PostgresCharacterStore.Over(players)`) and
`MemoryCharacterStore` (dev/tests). `Program.cs` selects it next to the player store and
passes it to the server (`ServerOptions.CharacterStore`); join and save use it as described
in "Core v3 simulation" below. Item grants are not wired yet (command layer).

**Which character a connection plays.** The join token's `cid` claim (`JwtValidator.JwtClaims.CharacterId`),
echoed in `JoinTokenResponse.character_id`. Absent = the default character; the store's
convention for its key is `CharacterIds.Resolve(cid, userId)` = the user id.

**First load (expand/contract).** `LoadCharacterAsync` reads `character_state`; with no row
it copies the account's `player_states` row (map, x, y, hp, max_hp; level 1, xp 0, z 0, yaw 0)
into `character_state` in the same transaction and flags the result `FromLegacyPlayerState`.
Every character of an account without its own row inherits the same legacy row once; that is
accepted until protocol 2 is retired and `player_states` is contracted away.

**Two write cadences (ADR-6).** `SaveCharacterAsync` carries position, yaw, HP, level and XP
and is meant for the 30 s sweep and the leave-world save. Item operations
(`GrantItemAsync`, `ConsumeItemAsync`, `EquipItemAsync`, `UnequipItemAsync`,
`MoveItemAsync`) are each ONE transaction written at the moment they happen. Grant and
consume are idempotent by grant id: the `item_grants` row and the item change commit
together, a replayed id is a no-op (`Applied = false`), and a refused operation rolls its
ledger row back so the id stays usable. Equip into an occupied slot swaps the occupant to the
end of the bag in the same transaction; the partial unique index guarantees one item per slot.

**Ownership.** Load and save refuse a character row whose `user_id` differs
(`CharacterStoreError.OwnershipMismatch`); the save does it inside the upsert
(`DO UPDATE ... WHERE character_state.user_id = EXCLUDED.user_id`). Item operations require
the character's row to exist (FK; `CharacterNotFound` otherwise) — save a brand-new
character before granting to it.

**Not decided here (placeholders / open).** No stacking, bag capacity or slot-name rules:
those are content. Deleting a roster character in Nakama leaves its rows; cleanup belongs to
a later contract step.

## Core v3 simulation: 3D motor, skillshots, statuses, loot, characters (2026-10-03, ADR-28..31)

The authoritative server runs ADR-28..31. The shared arithmetic is `Shared.GameLogic`
(`CharacterMotor`, `ProjectileLogic`, `HitboxHistory`, `StatusSet`, `MapGeometry`); this
section is how the server wires it. Every gameplay NUMBER in `backend/content/` is a
placeholder pending design.

### Where the state lives

- **Height and vertical motion are component fields**, not new components: `Position.Z`,
  `Locomotion.VelocityX/Y/Z`, `Locomotion.Grounded`, `Locomotion.JumpQueued`,
  `Locomotion.MotorTick`. Writes, not archetype moves; no new AOT hint (ADR-11/12) and no new
  archetype. `EntityState` has no z, so an `AddEntity` overwrite keeps the height.
- **Everything else is a side table owned by the world**: `GameplayState`
  (`World/GameplayState.cs`, `EcsWorld.Gameplay`), keyed by the world-stable key
  (`EntityIdRef.Stable`). One `SimRecord` per key: `Kind` (Actor / Projectile / Item), the
  actor's `StatusSet` and base stat values, the projectile's `ProjectileState` + ability +
  owner + spawn_seq + rewind instant, the item's id/quantity/despawn tick, and two change
  counters (`StatusesVersion`, `StatsVersion`). Created by `EcsWorld.AddEntityLocked` on
  entity CREATION (`GameplayState.OnEntityCreated`) and reset on removal; same lock
  discipline as component storage. A side table rather than components because projectile
  and item payloads would each need a new archetype, a hint line and a payload-carrying
  structural op; the archetype count is unchanged by this work.
- **Projectile and item ids are recycled** (`proj-N`, `item-N`, `EntityIdPool`) after a
  10-second quarantine. Stable keys are never released, so a fresh id per projectile would grow
  `_stableIds` and every per-connection delta map without bound; the quarantine keeps a
  recycled key from looking like the previous holder teleporting.
- **Enemy ids are recycled too** (2026-12-15, #557). The scaffolding enemy spawner used to mint
  `enemy-{counter}` for every spawn; on an idle server enemies walk to the centre and are
  reaped about 80 times a minute, so each replacement added a stable key and a `SimRecord`
  (status set and stat array) that live forever (about 0.11 MiB/min on the I1 idle map_02
  container). `WorldWriter.RentRecycledActorId(prefix)` now rents from a per-prefix
  `EntityIdPool` (`GameplayState.RentRecycledId`) and sets `SimRecord.IdPool`; that field is a
  property of the key and survives `ResetPayload`, so `OnEntityRemoved` returns the id to its
  pool after the same 10-second quarantine. Distinct ids, stable keys and records are bounded
  by the most actors alive plus one quarantine window of churn. The core knows only the
  prefix string and the actor record, nothing about enemies; `EnemySpawnState.Spawned`
  (`EnemySpawner.SpawnedCount`) counts turnover, since distinct ids no longer do. Use it only
  for actor types (the return keys on the record's `Id`, which `OnEntityCreated` sets for
  actors, projectiles and items). Measured: 91-117 KiB/min retained before, flat after a
  10-minute warm-up (`Bench/IdleEnemyRetentionBench.cs`, `BENCH_IDLE_RETENTION=1`; record
  `backend/docs/measurements/2026-12-15-map02-memory-557.md`). Any other spawner that mints
  ids per spawn has the same leak; rent from a pool instead.

### The critical scope, in order (one write lock per base tick)

1. `InputHandler.BeginTick` → `GameplaySystems.BeginTick`: rebuild the damageable roster
   (live actors; held players flagged) and record every non-held roster entry's feet into
   `HitboxHistory` **labelled T-1**. Nothing moves between the end of tick T-1 and the start
   of T except joins/leaves, and enemies (world group) move AFTER the critical scope, so this
   is exactly what the T-1 snapshot showed — without a second write lock per tick.
2. Inputs (`ProcessInput`): motor step, basic attack, ability cast.
3. `ApplyHeldMovement`: held-direction motor steps, then the **airborne pass** — every player
   not stepped this tick that is in the air (or has a queued jump) gets a zero-input motor step,
   so gravity runs whether or not the owner is sending.
4. `InputHandler.StepGameplay` → `GameplaySystems.Step`: projectiles, statuses, item despawn.

Projectiles, statuses and history all run on the **critical** group (every base tick):
`render_tick` is a base tick, status durations and intervals are counted in base ticks like
cooldowns, and a 15 Hz projectile step is longer than a capsule is wide.

### Movement (ADR-28)

Players move with `CharacterMotor.Step` against the map geometry (`InputHandler.StepCharacter`).
**Protocol 2 parity:** on flat ground, grounded, no jump, no status, the motor's x/y are
bit-identical to `MovementSystem.TryMove`, which protocol 2 clients still predict with —
`CoreV3/MotorPlanarParityTests` checks 200 000 random steps at four rates plus a 3000-tick
session through the real input path. The one known divergence is a position of exactly `-0.0`
with a zero step on that axis (`TryMove` yields `+0.0`); spawns and clamps never produce it.
A jump on any input of a coalesced batch is latched (`JumpQueued`) and consumed by the next
motor step. Root/stun: the motor still runs its vertical half with zero input and the input is
reported `Blocked` (no hold, no facing change). Slow: `StatusSet.EffectiveSpeed`.
Enemies stay planar movers; `EnemyMoveSystem` sets `Z = GroundAt(x, y)`, skips a rooted or
stunned enemy and scales speed by its slows. Every new entity starts on the support under it.

### Map geometry

`content/maps/<map_id>.json` (format: `backend/content/README.md`), loaded by
`Gameplay/MapLoader.cs` (source-generated `MapJsonContext`, NativeAOT-safe) and validated with
`MapGeometryValidation`. **Absent → `MapGeometry.Flat(--map-width x --map-height)`**, the
protocol 2 world. **Present and invalid → `Program.cs` logs every problem and exits 1.** A map
file's bounds replace the configured size everywhere (motor, enemy and bot placement). A map id
that is not a safe file name is treated as "no file". A new player — and a respawn — lands on
the spawn point named `default` when the map has one; otherwise behaviour is unchanged.

### Abilities by delivery, and lag compensation (ADR-29, ADR-30)

`InputHandler.ProcessAbility` validates with the status-aware `AbilityLogic.ValidateCast`
(stun/silence → `caster cannot cast`), charges the cooldown, emits `AbilityCast`, then:

- **Self / Entity**: the effect list on the caster / the named target. A projectile, a dropped
  item or a held (link-dead) player is never a valid target (reported as a missing target);
  the range check uses the target's REWOUND position.
- **Ground**: every roster entry whose feet are within `radius` of the aim point — rewound —
  receives the effect list, in roster order.
- **Projectile**: a `projectile` entity is spawned with `OwnerId`, the input's `spawn_seq` and
  the clamped rewind instant; its first step runs later in the same tick. Origin = caster
  feet + `ProjectileLaunchHeight` (1.0, placeholder), aimed at `(aim_x, aim_y, aim_z +
  ProjectileLaunchHeight)`: the aim point is a point ON a surface, so a flat-ground shot flies
  level. **Clients predicting their own projectile must use the same convention.** Each step
  sweeps against the map (`ProjectileLogic.Step`, a wall ends it) and tests roster capsules
  with `SegmentCapsuleHit`; the smallest contact `t` wins (ties: roster order), the projectile
  emits `ProjectileHit`, applies the effects with the caster's state AT CAST TIME, and is
  despawned. Range, bounds and world hits despawn it too.
- **Rewind**: `HitboxHistory.ClampRewind(currentTick, render_tick, render_alpha, BaseHz, 200
  ms)`. Only the first projectile step and Entity/Ground deliveries rewind; later steps use the
  present. An entity with no record at the rewound instant (spawned since, history overflow)
  is tested where it is now.
- **Targeting rule (placeholder pending factions)**: Ground and Projectile deliveries affect
  entities whose TYPE differs from the caster's, never the caster, never a held player
  (`CombatResolver.IsHostile`).

### Statuses and stats (ADR-30)

`CombatResolver` (`Gameplay/CombatResolver.cs`) is the one place damage, heals, statuses and
death are applied, with events: `Damage`/`Heal` (ability id, or `Periodic` + `EffectId` for a
DoT/HoT tick), `StatusApplied` (amount = stacks), `StatusRemoved`, `Death`, `ProjectileHit`.
Attack, defense and max HP are read through `StatusSet` everywhere combat reads them; the
basic attack included. Periodic damage is applied as written (no defense mitigation —
placeholder rule) and credits the status source as the killer; a held player's DoT keeps its
rhythm but deals nothing. Expiry clamps HP to the new effective max. Death clears every status
(with removal events) and rolls loot. Every actor gets a stat block from the content stat
defaults (`level`, `mana` in the dev set); the replicated value is the effective one.

### Loot and items

On any death, `CombatResolver.AfterDeath` rolls the victim type's table (`loot.json`,
server-only content). Each entry is rolled independently with
`SplitMix64(seed ^ tick ^ victimKey ^ entryIndex)` — no wall clock, no shared RNG stream; the
seed is `ServerOptions.LootSeed` or FNV-1a of the map id. A win spawns an `item` entity at the
victim's feet (fixed ring offsets for several drops) with item id, quantity and
`despawnTick = tick + despawnTicks`; `GameplaySystems` despawns it when due.
**`EcsWorld.TryTakeItemEntity(itemEntityId, takerEntityId, maxRange)`** (and
`WorldWriter.TryTakeItemEntity` inside a scope) is the command layer's pick-up: it checks the
item, the taker (alive) and the 3D distance, removes the entity and returns
`ItemTakeResult { Status, ItemId, Quantity }`. Persisting the grant (ADR-31 decision 4) is the
caller's job.

### Characters on join and save (ADR-31)

With `ServerOptions.CharacterStore` set (Program.cs always sets it): the join resolves
`CharacterIds.Resolve(cid, userId)`, loads through the store (an ownership mismatch refuses the
join with `character does not belong to this account`), spawns with
`PlayerSpawn.Resolve(CharacterState, ...)` (saved x/y/z on the same map, else the map's default
spawn; HP, level and facing carry), records a `CharacterBinding` in
`GameServerHost.Characters`, and sets height, the `level` stat and facing. Rejoining a held
entity as a DIFFERENT character saves and drops the held one first. `AsyncSaver` (30 s sweep,
leave/transfer/kick saves) writes `character_state` with x/y/z, yaw, HP, level and the loaded
XP; a dungeon (`StatsOnly`) keeps the loaded origin map and position. The account's default
character is ALSO written to the legacy `player_states` row, which protocol 2 tooling (the CD
smoke) still reads. Without a character store the legacy `IPlayerStore` path is unchanged. All
of it is off the tick thread.

### What the snapshot encoder reads

`EntityView` (composed once in `EcsWorld.ComposeView` for both the scan and the spatial index):
`Z`, `VelX`, `VelY`, `VelZ`, `OwnerId`, `OwnerKey`, `SpawnSeq`, `StatsVersion`,
`StatusesVersion`, and `MaxHp` is now the effective max HP (unchanged with no status).
`WorldReader`: `CopyStats(key, Span<StatValueData>)` / `StatCount(key)`,
`CopyStatuses(key, Span<StatusEffectData>)` / `StatusCount(key)`,
`TryGetItemDrop(key, out itemId, out quantity, out despawnTick)`, and a 3D
`TryGetSnapshotAnchor(userId, out position, out z, out lastInputTick)`. Input: the decoder
passes InputMessage fields 9-13 as `InputExtras` through
`EcsWorld.PushInput(userId, input, ingress, in extras)`.

### Limitations

- Hit tests are linear over the roster (with a distance broadphase) and history lookups are
  linear per tick; fine for the slice, a spatial index is the next step under load.
- No faction model: the type-based hostility rule above is a placeholder.
- No mana costs, cast times or XP: content does not define them yet.
- Mob loot identity is the entity TYPE ("mob"); there is no per-species mob id.
- `PlayerRespawnSystem` and the join place players on the `default` spawn only; portals load
  and validate but nothing triggers them yet.

## Core v3 network: version window, snapshot v3, command channel, control lane (2026-10-03, ADR-28..31)

The network half of protocol 3. Normative wire text is `docs/API.md` ("The supported window",
"Protocol 3 entity state", "Command channel", "Control lane"); this is how it is built and why.

### One server, two shapes

`WireProtocol.CheckProtocolVersion` admits `[MinSupportedProtocolVersion = 2, ProtocolVersion = 3]`
(Go mirrors it in `shared/messages`, so the gateway admits the same window with no code change).
The join records the advertised version on the connection (`Connection.PeerProtocolVersion`,
which also sets `SnapshotDeltaState.PeerProtocolVersion`); everything version-specific keys off
that one number. **A protocol 2 peer must get byte-identical output to the pre-v3 encoder**, and
that is proved, not argued: `CoreV3/V2WireIdentityTests` drives a world full of v3-only state
(stat blocks, statuses, DoTs, jumps) through the encoder with peer version 2 and compares SHA-256
digests generated with the encoder at commit 3f87b56 (which ignored every v3 field) fed the same
world with event types 7-9 filtered out. Three digests: Protobuf with the default budget,
Protobuf with a 120-byte budget (shedding), JSON. How the v2 path stays identical:

- `SentView` (the "what was sent" record) gained z / velocity / owner / spawn_seq, ALWAYS zero
  below protocol 3, so they cannot make a v2 entity compare unequal.
- `Fill` writes v3 fields only when `_v3`; `ResetV3` clears them on every fill, so a v2 entity
  carries proto3 defaults (zero bytes).
- Projectile and item entities are skipped before they enter `_seen`/`_lastSent` (they never
  existed for a v2 connection, so there is no despawn either); v3 event types are skipped and
  `effect_id` is not written.
- The budget's measuring instance carried the previous candidate's unchanged fields into a
  partial entity's measured size (over-measurement: conservative, never over budget). Fixed for
  v3 only — fixing it for v2 moved the tight-budget digest, i.e. moved v2 bytes.

### Stats and statuses across threads

Encoding runs on the connection's write task, after the read lock is released; the scalar v3
fields ride in `EntityView`, but stat blocks and statuses are variable-length side-table data.
`Connection.GatherSnapshotView` therefore copies them for v3 peers (only) into a
`SnapshotV3Gather`, double-buffered exactly like the AOI buffer and handed over with it by
`TakePendingSnapshot`. Status sources are resolved to world-stable keys during that copy, so the
write task interns them without touching the world.

Change detection: per connection, `_v3Sent[key]` holds the last-sent stat block and statuses (in
that connection's terms: source handles) plus the counters (`StatsVersion`, `StatusesVersion`)
they correspond to. Equal counters = unchanged (fast path). Moved counters = compare content; a
move with no visible change is absorbed (counters updated, nothing sent). The record is written
only on the lines that write `_lastSent` and erased wherever `_lastSent` forgets a key (despawn
commit, keyframe), which is the same invariant that makes budget shedding safe: a shed entity's
stat change is deferred, never lost (`V3Client_UnderATightBudget_ConvergesExactly`). Records,
`StatValue` / `StatusEffect` wire objects and the removal lists are pooled:
`SteadyState_AllocatesNothing` encodes 1000 changing v3 snapshots with 0 bytes allocated.

### Owner and status-source handles

An owner is named by the handle this connection already holds for it — bound in an earlier
message or earlier in this one. Resolving against handles bound LATER in the same message would
need a second pass and would make the budget's sizing pass and emit pass disagree; instead an
owner introduced after its projectile is named on the next delta (bit `0x0800`). The budget's
all-fits sizing pass tracks the handles it would assign (`_prospective`), so it measures exactly
what the emit pass writes (`BudgetSizing_IsExact_WithStatsAndStatuses`). JSON names the owner by
id and has no status-source field (0).

### Velocity

`EntityView` carries the motor's ground velocity for every character, but it is replicated only
for projectiles and airborne characters (`VelZ != 0`). Ground velocity changes on every
start/stop/turn and a walking remote is interpolated anyway; sending it would add a field to most
deltas for nothing a receiver uses. (It is also not reset when a held move stops, so it can be
stale on the ground.)

### Command channel

`Commands/CommandRouter.cs`. The read loop does only non-blocking work (decode, version gate,
token bucket, opcode check, enqueue into the connection's bounded queue). Each connection has one
worker task (started on its first command) that runs requests one at a time in arrival order —
so a character's inventory is never mutated concurrently — and does all `ICharacterStore` I/O.
Nothing here touches the tick thread; the pick-up's world access is `EcsWorld.UpdateComponents`
from the worker (the same locked API the join path uses from network threads). Replies go out on
the control lane.

Pick-up is take-then-grant: `TryTakeItemEntity` removes the entity in the same locked step that
validates it, so concurrent requests for one item cannot both succeed
(`Pickup_TwoPlayersRacingForOneItem_ExactlyOneGetsIt`). The grant id is deterministic per drop
(`{server_id}:{boot_nonce}:{entity_id}:{despawn_tick}`; ids are recycled, the despawn tick names
the drop, the boot nonce separates process runs). Failure handling picks "never duplicate" over
"never lose": a definitive store refusal (nothing written) restores the item to the world; an
I/O failure is retried 3 times with the same id (idempotent) and then logged with the grant id
for reconciliation, item not restored. A brand-new character's first grant saves its
`character_state` row first (`AsyncSaver.SavePlayerAsync`), because item rows need it.

### Control lane

`Connection` has a second queue for messages a client is owed exactly once (CommandResult,
ServerPush, the concurrent-transfer refusal). Bounded 256, `FullMode.Wait` so a write reports
full instead of dropping; overflow closes the connection. The write task drains it before every
item of the 64-slot drop-oldest data lane; `SendControl` wakes the writer with a `Wake` item on
the data lane — a wake that the data lane drops is harmless because a full data lane means the
writer is busy and drains control before each item it takes. Kick/Disconnect keep
`WriteOneAsync`, which completes before the connection closes; a queued message would be lost to
the close.

### Not done here / open

- A dropped item's identity is not on the wire (`EntitySnapshot` has no item-id field); a client
  learns it on pick-up. Needs a schema decision (a content stat? a field?).
- Item use has no effect (content defines none); level requirements are not enforced on equip.
- No inventory capacity rule (`inventory_full` is never produced); no `not_owner` path (an
  instance of another character is `not_found`).
- The v2 sizing over-measurement above stays until protocol 2 is retired.

## KCP-only gameplay transport and listener hardening (2026-10-08, ADR-32)

The gameplay hop is KCP over UDP and nothing else. `TcpTransportListener`,
`TcpTransportConnection` and `TransportKind.Tcp` are gone; `TransportFactory.Listen`
builds only the KCP listener and throws for any other kind, `""` included.
`--transport` / `GAMESERVER_TRANSPORT` unset or `kcp` resolves to `kcp`
(`TransportKind.ResolveConfigured`); anything else is fatal before migrations,
registration or Agones Ready, with the contract message
`GAMESERVER_TRANSPORT=<v> is not supported: realtime gameplay is KCP/UDP only`.
`RegistrationService` refuses a non-`kcp` transport, so the registry always says
`kcp`. The empty string no longer means TCP anywhere (`TransportKind.Normalize`
leaves it empty and `IsValid("")` is false).

Making KCP the only transport made five latent defects in the listener and session
the server's front door, so they were fixed together:

| Defect | Fix |
|---|---|
| `KcpSession.Write` ignored `Kcp.Send`'s return code; a frame needing more than 255 fragments vanished silently, and in stream mode a `-2` could leave a prefix of it queued | Writes are split into 64 KiB `Send` calls the way kcp-go's `UDPSession.Write` splits by MSS, so a legitimate frame never hits the fragment limit. A write larger than one maximum wire frame (`4 + WireProtocol.MaxMessageSize`) is refused **before** anything is queued, logged, counted (`writes_rejected`) and closes the session with an `IOException`; so does any negative `Send` result |
| Unbounded send queue: nothing looked at `WaitSnd`, and `KcpStream.WriteAsync` never waited, so the connection's drop-the-oldest snapshot lane could never engage and a non-acknowledging peer grew KCP's queue without bound | `KcpStream.WriteAsync` waits in `WaitForSendSpaceAsync` while `WaitSnd` ≥ the soft limit (2 × send window = 256 segments) — the equivalent of a full TCP send buffer, kcp-go's own `Write` behaviour — and ACK processing releases it. Past the hard limit (1024 segments, above soft + one maximum frame) the session is closed as a slow consumer (`sessions_closed{reason=slow_consumer}`); only a writer that ignores the soft limit can get there |
| Unbounded receive queue (`Channel.CreateUnbounded`) | The session stops draining the ARQ once 256 KiB of reassembled input wait for the reader; KCP's receive queue then fills, the advertised window drops to zero and the **peer** stops sending. Draining resumes when the reader consumes, and KCP's window-reopen probe restarts the peer. Nothing is ever dropped from the reliable stream |
| The receive buffer was exactly `MtuLimit` (1500), so a larger datagram was truncated by the OS and its prefix parsed | 64 KiB receive buffer; datagrams over 1500 bytes are dropped unparsed and counted (`oversize`) |
| Any datagram from an unknown endpoint created a session | A session opens only for a datagram whose first segment is `PUSH sn=0`, and only if the opener parses. Admission then checks a global cap (4096), a per-source-IP cap (16, loopback exempt), and a listener-wide token bucket on new sessions (200/s, burst 400); a per-session token bucket on inbound datagrams (500/s, burst 1000) drops excess datagrams without closing the session. Every refusal is counted |

Pre-authentication sessions remain bounded by `GAMESERVER_HANDSHAKE_TIMEOUT_MS` and
the pending pool; closing the handshake now provably removes the session from the
listener's table (`KcpGameplayTests.SessionThatNeverSendsAJoinToken_...`), and the
listener-wide caps bound the table itself. Counters live on `KcpListenerStats`
(`GameServerHost.TransportStats`) and are exported as `gameserver_kcp_*`
(`METRICS.md`).

**Why the defaults.** 4096 sessions is ~20x a map server's capacity, so it never
binds on real load but bounds what a spoofing host can make the process hold. 16 per
IP admits a household or small NAT; carrier-grade NAT needs it raised. 200 new
sessions/s re-admits a full map within a second after a restart. 500 datagrams/s per
session is ~2.5x the worst legitimate rate (inputs at up to 60 Hz plus one ACK per
snapshot at up to 60 Hz) with room for a retransmission burst. 256 KiB of buffered
input is above one maximum KCP message. The four rate/cap values are configurable
(`GAMESERVER_KCP_*`, RUNBOOK); the rest are fixed.

**Dedicated threads.** The listener's UDP receive loop and its ARQ update loop (10 ms)
run on two dedicated `AboveNormal` threads, like the tick loop, rather than as
thread-pool tasks. Over TCP the kernel did this work; over UDP it is ours, and a thread
pool starved by unrelated blocking work would otherwise delay every session's input and
retransmissions at once.

**Shutdown ordering.** Every session shares the listener's one UDP socket, so the
listener used to be disposed *before* `DrainClientsAsync` sent
`disconnect{server_shutdown}` — which then went nowhere. The listener is now closed
after the drain and `CloseAll`.

**Dead link and blackouts.** KCP closes a session after 20 unacknowledged
transmissions of a segment. With nodelay the RTO grows linearly from ~30 ms on a link
that had RTT samples, so a peer that goes silent is detected in ~3.5 s while data is
in flight, and the 60 s idle timeout covers a peer with nothing in flight. The same
bound means a full outage longer than ~3.5 s ends the session; the reconnect hold
(`HoldTtl`) is what makes that survivable.

**Tests.** Every gameplay test now dials KCP through
`GameServer.Tests/Infrastructure/KcpTestClient` (a real UDP client built on the
server's `Kcp`/`KcpTuning`/`KcpCrypto`). KCP has no handshake, FIN or RST, so the
client models the three socket behaviours the suite relied on explicitly: connect
sends a zero-length `PUSH sn=0` and waits for its ACK; EOF is read once the
server's session for the conversation is gone (looked up in-process through an
index `KcpListener` keeps only when `TrackSessionsByConv` is set, which production
never does); and `Dispose` delivers a FIN-equivalent (`KcpSession.PeerFinished`)
after its data is acknowledged, while `Abort` just goes silent. `AdversityProxy`
became a UDP datagram impairment proxy (seeded loss, delay + jitter, reordering,
duplication, blackout, cut). Unit tests that only needed a stream under a
`Connection` use `KcpPair` (listener + client + accepted session).

## KCP datagram encryption cost and the 95-player receive collapse (2026-10-14, #449)

**Symptom.** At 95 players with AI on, most local load runs collapsed: the game-server
container counted 135k-360k UDP `RcvbufErrors`, KCP retransmissions climbed to 20-40%, and
20-55 clients failed as their sessions closed `dead_link`. At 50 players, and at 95 with AI
off, the same build ran clean.

**Cause.** `KcpCrypto` implemented kcp-go's AES-CFB-128 by hand, calling
`Aes.EncryptEcb` once per 16-byte block - about 90 one-shot cipher setups for an MTU
datagram. `Seal` runs inside KCP output, which runs under the session lock (`Write`,
`Flush` from `Input` with ack-nodelay, and `Update`). Counters added during the
investigation measured about 340 us to seal one datagram at 95 players with AI on,
roughly two cores of sealing alone. While a flush of tens of segments sealed under the
lock, the single `kcp-recv` thread waited on that lock to process the peer's ACKs, the
kernel receive buffer overflowed, ACKs were lost, retransmissions added load, and the
loop ended in mass `dead_link` closes. GC, `rmem_max`, Server GC and deferring the
in-input flush had already been ruled out (#449).

**Fix.** The full blocks go through one bulk `EncryptCfb` / `DecryptCfb` call (one
cipher setup per datagram); the trailing partial block is XORed with
`E(last ciphertext block)`, or `E(IV)` when the datagram is shorter than one block, which
is exactly what the per-block form produced. Decryption takes that trailing keystream from
the ciphertext before the bulk call overwrites it. Bodies up to 2048 bytes use a stack
buffer; larger ones rent from `ArrayPool`. The wire format is unchanged and stays
compatible with kcp-go; `KcpCryptoCfbTests` compares against the per-block reference at
every length from 0 to 52 bytes and at 1356, 1376, 1400, 1480 and 3000 bytes, in both
directions, plus a wrong-key round trip that must fail the CRC. Sealing now measures
about 34 us per datagram.

**Rejected alternative: move sends off the lock.** The first fix moved `Seal` and
`sendto` onto dedicated send threads behind a bounded queue. With the slow cipher it only
moved the cost: the queue sat at its bound and ACK p99 rose to 3.6-14 s, because an
unpaced queue in front of no-congestion KCP turns into bufferbloat and spurious RTO
retransmissions (sending synchronously under the lock had been acting as pacing). With
the bulk cipher it worked, but no better than the bulk cipher alone: at 95 players with
AI on, 4 send threads gave ACK p99 86-775 ms over five runs at 1.8-2.3 cores, and 1 send
thread 96-125 ms over two runs, against 83-92 ms at 1.4-1.75 cores for the bulk cipher
with synchronous sends. A queue adds a thread hop, a drop policy and a second source of
latency for no measured gain, so it is not shipped. Revisit it only if a profile shows
`sendto` itself, not the cipher, holding session locks.

**Measured** (local compose stack in WSL2, 20 vCPU, load generator on the same host,
`run-level.sh`, 60 s at 20 joins/s, cluster movement, `TRANSPORT_KEY` set; full table and
commands in `backend/loadtest/results/2026-10-14-kcp-449/`):

| Load | Build | Runs | Failed clients | `RcvbufErrors` | ACK p50 / p99 | Server CPU |
|---|---|---|---|---|---|---|
| 95 players, AI on | develop 4de2292 | 3 | 29-41 per run | 168k-242k | 44-47 ms / 90 ms-16.1 s | 2.6 cores |
| 95 players, AI on | this fix | 5 | 0 | 0 | 42.5-43.4 / 83.5-91.5 ms | 1.40-1.75 |
| 95 players, AI off | develop 4de2292 | 2 | 0 | 0 | 40.7-41.5 / 74.2-75.8 ms | 2.10-2.18 |
| 95 players, AI off | this fix | 2 | 0 | 0 | 35.1-35.2 / 68.1-68.4 ms | 0.35 |
| 50 players, AI on | develop 4de2292 | 2 | 0 | 0 | 41.5-42.4 / 79.4-83.0 ms | 1.75-2.18 |
| 50 players, AI on | this fix | 2 | 0 | 0 | 37.6-37.8 / 71.4-71.9 ms | 0.48-0.54 |

**Limits that remain.**
- Tick budget at 95 players with AI on is unchanged: tick p99 25-45 ms against the
  16.7 ms budget, 7-9% of ticks over, in every run. That is AI cost (about 4,300 enemies),
  measured before this fix too, and the loadtest verdict for those runs stays `degraded`.
- One `kcp-recv` thread still serves every session; it now runs 10-12% busy at 95
  players with AI on (`gameserver_kcp_receive_busy_seconds_total`).
- Every bot shares one source IP and the generator shares the host (ADR-7), runs last
  60 s, and there is no soak run. These are local numbers, not a capacity rating.

## Content manifest: content declares its game and package version (2026-11-13, ADR-33 D6)

A content tree is written for one game and against one `Shared.GameLogic`. Before
ADR-33 nothing said which, so a server could boot another game's items, or content
whose schema a newer package reads differently, and every symptom would surface
downstream. `backend/content/game.json` now says it:

```json
{
  "$comment": "Content manifest for ADR-33 D6.",
  "game_id": "cuvara",
  "shared_gamelogic_version": "0.7.0"
}
```

- `game_id`: the game this content belongs to; must pass `GameId.IsValidGameId`.
- `shared_gamelogic_version`: the `Shared.GameLogic` version the content was authored
  against. Its major is the leading digits, ended by `.`, `-`, `+` or the end of the
  string.
- Any other key (`$comment` here) is ignored.

### The boot check

`GameManifest.Check(contentDir, gameId)` (`GameServer/Content/GameManifest.cs`) runs in
`Program.cs` right after `ContentLoader.Load`, next to the invalid-content refusal and
before map geometry, the boot-time migration, registration or the listener
(`--migrate-only` exits before content loads, so it never reads the manifest). A
refusal is logged at Critical, naming the manifest path, and the process **exits 1**.
In order:

| Manifest | Result |
|---|---|
| Absent, default game (`GAMESERVER_GAME_ID` unset, empty or `cuvara`) | **Boots** with a Warning: the content is treated as `cuvara` so an old content tree still boots |
| Absent, any other game | **Refuses**: add `game.json` for that game |
| Unreadable, not JSON, or JSON `null` | **Refuses** |
| `game_id` missing or invalid | **Refuses** |
| `shared_gamelogic_version` missing or without a leading major | **Refuses** |
| `game_id` differs from the server's game (absent `GAMESERVER_GAME_ID` = `cuvara`) | **Refuses**, naming both games |
| Major differs from the compiled package's | **Refuses**, naming both versions |
| Otherwise | **Boots**; logs `Content manifest: game …, Shared.GameLogic version … (server …)` at Information |

**Owner decision, 2026-11-13: absent manifest.** The default game treats a missing
`game.json` as `cuvara` with a Warning, so a content tree from before ADR-33 still
boots; any other game refuses to start, because for it a missing manifest means the
content's game is unknown, and the default would be the wrong game.

**Only the major is compared.** Minor and patch differences boot: content for `0.8.1`
boots on a `0.7.0` server. While the package is `0.x`, every `0.x` content version
therefore boots on every `0.x` server; the check bites from `1.0.0`. The rule says a
major is the only version step allowed to change what content means.

### Where the compiled version comes from

`package.json` is not compiled into the binary ("Packaging for Unity" above: MSBuild
treats it as `None`), so the server cannot read the package's version
at run time. `GameManifest.CompiledSharedGameLogicVersion` is a copy of
`Shared.GameLogic/package.json`'s `version`, and the guard test
`GameManifestTests.CompiledVersionMatchesPackage` fails the suite when the two differ.
A `Shared.GameLogic` version bump therefore has to update the constant in the same
commit; a major bump also has to update `game.json`, or the repository's own content
stops booting (`GameManifestTests.RepositoryManifestMatchesDefaultGame`).

Tests: `GameManifestTests` covers compatible versions, each refusal row above, both
names in the mismatch messages, the absent-manifest rule for `cuvara`, empty and another
game, the constant against `package.json`, and the repository manifest.

## Live economy catalog and character currencies (2026-11-26, ADR-34)

ADR-34 moves the economy catalog (currencies, items, reward and loot tables, vendors,
offers, level curve, bundles) to Nakama, where it is published as numbered versions.
The game server reads it, validates it, and makes a new version live without a
restart. The repository content in `backend/content/` is still the source of
abilities, stats and statuses, and is the catalog seed before the first publish.

### One immutable snapshot per version

`CatalogSnapshot` (`GameServer/Content/CatalogSnapshot.cs`) holds everything one
catalog version means. It is built once and never changes:

| Member | Meaning |
|---|---|
| `Version` | Published version; `0` is the repository seed |
| `CatalogHash` | Nakama's catalog hash; for the seed, the full lowercase SHA-256 of the composed seed bytes |
| `Source` | `Seed` or `Nakama` |
| `Catalog` | The `Shared.GameLogic` `EconomyCatalog` |
| `Content` | A `ContentDatabase`: the catalog's items plus the repository's abilities, stats and statuses |
| `Loot` | `LootTables` built from the catalog's `loot_tables` (server-only) |
| `ContentBytes` / `ContentHash` | The exact `/content` document and its hash |

`CatalogSnapshotFactory.Create` is the only construction path. It copies the input
bytes, parses them with `CatalogJson` (source-generated `System.Text.Json`, NativeAOT
safe), runs `ContentValidation.ValidateCatalog` and `ContentValidation.Validate` over
the composed `ContentDatabase`, checks the loot tables (one table per entity type,
despawn ticks and entry counts in range, chance 1..1000, `1 <= min <= max`, `max`
within the item's `stack_max`), and throws one `ContentLoadException` listing every
error. A snapshot that exists has passed all of it. `ContentBytes` returns a copy, so
no caller can change what is served.

**The seed.** `CatalogSnapshotFactory.LoadSeed(contentDir)` loads the repository
content as before (`ContentLoader.Load`), reads `economy.json` and composes the seed
catalog from it. `economy.json` may not contain `items` or `loot_tables`: items come
from `items.json` (each `name` wrapped as `{"en": name}`, `stackMax` and
`levelRequirement` renamed to snake_case) and loot tables from `loot.json`, so those
two files stay the single source until something is published. The seed's `default`
reward table (`mob_types ["*"]`) holds exactly `gold +10` and no `experience` entry,
and the seed has no `level_curve`, so it adds no gameplay number. No gameplay code
reads the reward table or the level curve yet: kill rewards still go through
`reward_kills` unchanged.

### The `/content` document

The served document keeps the existing keys `items`, `abilities`, `stats` and
`statuses`, then adds `economy` (the catalog object in Nakama's snake_case schema,
without `loot_tables` and `$comment`) and `catalog_version` (the snapshot's
`Version`). For the seed, the four existing keys are copied as their original JSON
value bytes. For a published catalog, `items` is rewritten from the catalog's items in
the legacy shape (`name` as the default-locale string, camelCase `stackMax` and
`levelRequirement`), so clients that read the old keys keep working. `ContentHash` is
the existing 16-hex-digit SHA-256 prefix over the served bytes, so a new version
changes it even when the catalog data is identical. Because `economy` and
`catalog_version` are new keys, the hash also differs from the one a pre-ADR-34 server
served for the same repository content. Loot is never served. Since gs-followups the
document ends with a `vendor_points` key, the loaded map's vendor points (see "Vendor
points" in the economy core section); they are part of the hashed bytes.

### Boot: Nakama first, seed as the fallback

`Program.cs` builds the seed, then `CatalogLoader.LoadBootAsync` asks Nakama once:

| Situation | Result |
|---|---|
| `NAKAMA_URL` unset | Seed |
| `catalog_get` answers `published: false` | Seed (a reply that also carries a non-zero version or `not_modified` is refused) |
| `published: true` and the catalog validates | That version, `Source = Nakama` |
| `published: true` and the catalog does not validate, or the reply is not valid JSON | **Boot refused**: Critical log with every error, exit 1 |
| Non-retryable HTTP 4xx (including 401/403) | **Boot refused**: check Nakama configuration and `NAKAMA_HTTP_KEY` |
| Network failure, timeout, HTTP 408/429 or 5xx | Seed, with a Warning; the poller keeps trying |
| The caller's own cancellation | Propagates; no fallback |

`catalog_get` is called as a server caller (`runtime.http_key`) with this server's
`game_id` (`NakamaClient.GameId`; default game per ADR-33), and the reply's
`loot_tables` are kept, since they are server-only. The catalog reader is a separate
`NakamaClient` with its own HTTP handler (pinned again when `NAKAMA_TLS_PIN` is set),
so stopping it cannot close the reward client's connection pool. Each game reads its
own catalog: two servers with different game ids on one Nakama never share one.

The boot log line names the catalog version and source next to the content counts and
hash.

### Poll, validate off the tick thread, stage

`CatalogPoller` (`GameServer/Nakama/CatalogPoller.cs`) runs a background `PeriodicTimer`
loop every `GAMESERVER_CATALOG_POLL_SECONDS` (default `30`, `0` disables it; a
negative, non-integer or out-of-range value exits 1 at boot). It exists only when
`NAKAMA_URL` is set, starts just before the server runs, and is cancelled and joined
first in the shutdown `finally`, before the Nakama client is disposed. Each poll sends
`catalog_get` with `if_hash` set to the last hash it checked:

- `published: false`, `not_modified`, or the same hash: nothing happens.
- A new hash: the snapshot is built and validated inside `Task.Run`, never on the tick
  thread, handed to `LiveCatalog.Stage`, and logged at Information.
- A new hash that fails validation: logged at Error with every error and the version
  that stays live. The rejected hash becomes the checked hash, so the same bad document
  is not validated or logged again until Nakama's hash changes.
- HTTP 4xx: an Error with the status, retaining the live version and retrying.
- Any other failure: a Warning naming only the exception type (the request URL carries
  the `http_key`, so the exception text is not logged); the next interval retries with
  the same hash.

Polls are serialised by a semaphore. There is no metric for any of this yet, only log
lines.

### Swapping after the critical group

`LiveCatalog` (`GameServer/Content/LiveCatalog.cs`) holds the current snapshot and at
most one staged snapshot:

- `Current` is a volatile read of one reference. A consumer captures it once per
  operation and reads version and data from that same object, so a torn read (a new
  version with old data) cannot happen.
- `Stage(snapshot)` may be called from any thread. It accepts only a version newer than
  `Current`, and a newer staged version replaces an older staged one (compare-and-swap,
  so concurrent stagers keep the largest). It returns false when live or staged is at least as new.
- `ApplyStaged()` takes the staged snapshot and, if it is newer than `Current`, makes it
  current with one reference write, then raises `Changed(previous, current)` on the
  calling thread.

`CatalogSwapPhase : ISimulationPhase` calls `ApplyStaged()` and nothing else.
`Program.cs` puts it **first** in the simulation phase list, so a version becomes live
on the tick thread after tick N's critical group (input, movement and combat), before that tick's scheduled phases and snapshot broadcast. The critical group sees the old version; subsequent work sees the new one. The swap never runs concurrently with a phase, and consumers capture `LiveCatalog.Current` once per operation. To make that
unconditional, `ServerOptions.SimulationPhaseFactory` is now always set; before ADR-34
it was null unless load-test entities, the enemy spawner, bots or debug entities were
enabled. With none of those, the factory returns `CatalogSwapPhase` alone.

`/content` reads `LiveCatalog.Current` per request, so it serves the new document and
hash from the tick at which the swap happened. `Changed` is the hook gs-economy turns
into the client catalog-version push; nothing subscribes to it yet. (Since gs-economy,
2026-11-26, the host subscribes and sends `CatalogVersionChanged`; see "Economy core"
below.)

### Known limit: gameplay consumers keep the boot snapshot

**Resolved 2026-11-26 by gs-economy** ("Economy core", "Live item and loot consumers"
below): item commands and loot rolls now capture `LiveCatalog.Current` once per
operation. `use_effect` is still not applied. The original text follows.

`ServerOptions.Content` and `ServerOptions.Loot` are set from the boot snapshot, and the
item and loot consumers in `Server/` and `World/` (item commands, loot rolls) read
those. After a swap they keep the boot version's items and loot tables until a
restart; only `/content` and code that reads `LiveCatalog.Current` see the new version.
Moving those consumers to `LiveCatalog.Current` is gs-economy's work. In the same way,
an item's `use_effect` is parsed and validated but not applied: using an item still
only spends it.

### Character currencies (migration 003)

Character-held currencies (ADR-34 holder `character`; today only `experience`) live in
the game-state database, in `character_currencies (character_id, currency_id, amount,
updated_at)`: primary key `(character_id, currency_id)`, `amount bigint` with
`CHECK (amount >= 0)`, foreign key to `character_state` with `ON DELETE CASCADE`.
Migration `003_character_currencies` creates it and copies every positive
`character_state.xp` into an `experience` row with `ON CONFLICT DO NOTHING`; zero or
negative XP creates no row. It is expand-only: `character_state.xp` stays. There is no
`game_id` column, because per-game scoping is one game-state database per game (ADR-33
D5). Locks and the rollback note are in `backend/deploy/docs/DATABASE.md`.

`ICharacterStore` gains two methods, implemented by `PostgresCharacterStore` and
`MemoryCharacterStore`:

- `ListCurrenciesAsync(characterId)`: a detached map of every stored balance; empty for
  an unknown character or one with no rows.
- `SaveCurrenciesAsync(characterId, balances)`: upserts the named absolute balances in
  one transaction and leaves other currencies alone. An empty currency id or a negative
  amount is refused (`InvalidArgument`) before anything is written; an unknown character
  is `CharacterNotFound`. Postgres locks the `character_state` row (`FOR UPDATE`) first.
  A batch containing `experience` also writes `character_state.xp` in the same
  transaction.

Experience stays readable by the previous binary:

- **Load.** `LoadCharacterAsync` takes `Xp` from the `experience` row when one exists
  (an explicit zero included), otherwise from the `xp` column.
- **Save.** `SaveCharacterAsync` dual-writes `xp` and the `experience` row in one
  transaction (the character row first, the same lock order as `SaveCurrenciesAsync`)
  and refuses a negative `Xp` before writing.

A rollback to the previous binary therefore still sees current experience in `xp`. A
rolled-back binary writes only `xp`, so its writes have to be reconciled with the
`experience` rows before rolling forward again (DATABASE.md). Nothing in gameplay calls
the currency methods yet; gs-economy builds its changeset transaction on them.

Tests: `CatalogSnapshotTests` (the seed gives exactly 10 gold per kill and no experience
or level change; seed composition keeps existing client values; a staged version goes
live only at the swap phase, with `Changed` on that thread; version ordering;
concurrent readers never see a version with another version's document; an invalid
catalog is rejected and the old one stays live; the version alone changes the hash;
loot is never served; localized text, asset refs and visual keys round-trip),
`CatalogTests` (the boot rows above, polling with `if_hash`, rejected-hash suppression,
retry after an HTTP failure, two games on one stack reading separate catalogs),
`CharacterStoreTests` (currency round-trip, experience dual-write, refused batches
write nothing, concurrent batches) and `MigratorTests`
(`Migration003_BackfillsPositiveXpOnly_AndIsIdempotent`, rollback of a failed currency
batch, embedded and deploy copies equal). The Postgres-backed tests need Docker and
skip without it.

## Economy core: changesets, the outbox saga, rewards, shops and deliveries (2026-11-26, ADR-34)

ADR-34 decisions 5-7 on the game server. Every change to a balance or to the bag goes
through one class, `EconomyCore` (`GameServer/Economy/EconomyCore.cs`). Features build a
**changeset** (an intent resolved against one catalog snapshot) and hand it to the core;
nothing else writes a wallet, a currency row or an item row. `GrantItemAsync` and
`ConsumeItemAsync` were removed from `ICharacterStore`; the concrete stores keep them
`internal` for the persistence tests only. Equip, unequip and bag moves are not value
changes and still go straight to the store. The contract on the Nakama side
(`economy_apply`, `delivery_list_pending`, `delivery_ack`, `reward_kills` v2) is
`backend/nakama/docs/API.md`, "Economy v1 (ADR-34)". No gameplay number was added: the
seed still grants 10 gold per kill, no experience, and has no level curve.

### Changesets and the holder split

```csharp
record Changeset(string OperationId, string UserId, string CharacterId, string Reason,
    IReadOnlyList<ResourceEntry> Entries, string? InstanceId = null);
Task<ChangesetOutcome> ApplyAsync(Changeset cs, CatalogSnapshot snapshot, ApplyOptions opts, CancellationToken ct);
```

The caller captures `LiveCatalog.Current` once and passes that snapshot; its `Version`
is the changeset's catalog version. `ApplyAsync` first validates against the snapshot,
before any store is called:

| Check | Refusal reason |
|---|---|
| Operation id matches `^[A-Za-z0-9_.:-]{1,128}$` | `invalid_field` (resource `operation_id`) |
| User, character and reason non-empty | `invalid_field` |
| 1..64 entries | `too_many_entries` |
| No resource twice, no zero delta, no `long.MinValue` delta (it has no inverse for compensation) | `duplicate_resource`, `zero_delta`, `delta_out_of_range` |
| Every resource is a currency or an item of the snapshot | `unknown_resource` |

Then each entry goes to one side: a currency with holder `account` goes to Nakama
(`economy_apply`); a currency with holder `character` (today `experience`) and every item
go to the game-state database. A character entry carries the currency's cap, or the
item's `stack_max`, from the snapshot; an item debit carries the request's `InstanceId`.

`ChangesetOutcome` is `Applied`, `Replayed`, `Pending` (the outcome is unknown and the
caller must keep the same id and entries) or a refusal (`RefusalReason`,
`RefusalResource`), plus the catalog version, the after-balances and the changed item
rows the stores returned, the operation id and the reason. A changed row with quantity 0
is a removed stack.

### Operation ids

| Source | Operation id | Reason |
|---|---|---|
| Pick-up | the existing grant id `{server_id}:{boot_nonce}:{item_entity_id}:{despawn_tick}` | `pickup` |
| Use item | `{server_id}:{boot_nonce}:use:{session_jti}:{seq}` | `use_item` |
| Buy / sell | `gs.buy.<32 hex>` / `gs.sell.<32 hex>` | `vendor_buy` / `vendor_sell` |
| Character kill rewards | `gs.kill.<32 hex>` | `enemy_kills` |
| Account kill rewards (`reward_kills` batch id) | `gs.kill.<32 hex>` | Nakama's |
| Delivery | the delivery id, unchanged | the delivery's |
| Compensation | `<op id>:comp`, the base truncated to 123 characters first | `<reason>:comp` |

Every retry reuses the same id. A new id is minted only after a confirmed refusal (the
reward paths re-resolve then; see below).

### Three paths through the core

- **Character only, not durable** (pick-up, use, character kill rewards, and any
  changeset whose entries are all character-held): one call to
  `ICharacterStore.ApplyCharacterChangesetAsync`, no outbox row. The
  store's receipt in `character_changesets` makes a replay of the same id return the
  stored result.
- **Account only, or durable** (`ApplyOptions.Durable`, used by deliveries): an
  `economy_ops` row is inserted **before** anything is sent, so a lost response can never
  fall between the account commit and the creation of recovery work. An account-only
  send is tried up to `EconomyCore.AccountAttempts` = 3 times with 100 ms then 200 ms
  backoff before the outcome is `Pending`.
- **Both sides** (buy, sell for gold): the saga below.

Before a durable or two-sided changeset with character entries moves anything, the core
loads the character (missing: `store_unavailable`), reads its balances and bag and runs
the same planner the store uses. A certain character refusal (insufficient balance, cap,
not enough items, bag capacity) refuses the whole changeset **before the account side is
touched**.

### The outbox saga

`economy_ops` (migration 004) holds the resolved changeset (`CharacterEntries` with caps,
stack limits and instance ids; `AccountEntries`), the catalog version, `state`,
`first_side`, `attempts`, `last_error`, `compensated` and a lease. The first side is the
side holding the debit: **account first** when the character side is empty, or when the
account side has a negative entry and the character side has none; **character first**
otherwise. A buy for gold debits the account first; a sell debits the character's item
first.

| State | Meaning | What re-driving it does |
|---|---|---|
| `pending` | Row written; the first side may or may not have applied | Send the first side again with the same id (a replay if it had applied). Refused: `failed`, nothing moved. Unknown: stays `pending`. Applied: `debited`, then the second side |
| `debited` | First side applied | Replay the first side to recover its after-values, then send the second side. Applied: `done`. Unknown: stays `debited`. Refused: compensate |
| `debited` with `last_error = compensating:<reason>[:<resource>]` | The second side refused; the refund is decided | Send only the refund. Never re-send the refused second side |
| `done` | Both sides applied | A replay of the same id re-sends both sides, which return their stored receipts |
| `failed` | Refused before anything moved, or refunded (`compensated = true`) | A replay returns the stored refusal |

**Compensation.** When the second side refuses, the core first writes
`last_error = compensating:<reason>[:<resource>]` with the state still `debited`, then
sends the first side's inverted entries under `<op id>:comp` and reason `<reason>:comp`
(character side through the same receipt transaction, without clamping; account side
through `economy_apply`). A confirmed refund sets `failed` with `compensated = true`,
counts `economy_compensations_total`, raises `Applied` for the refund's after-values and
answers the caller with the second side's refusal. A refund that is unknown or refused
leaves the row `debited` with the same `last_error` for the reconciler; a refused refund
is logged at Error. A failed, uncompensated, character-only row (a refused delivery) is
set back to `pending` when the same id is applied again, because nothing was committed.

**Replays.** An existing row with the same user, character, reason and entries is
re-driven or replayed **with its stored rules**, even after a catalog swap or a restart;
an existing row with a different intent is refused `operation_id_reused`. Operations are
serialised in-process by 64 striped semaphores keyed by operation id, and across
processes by the row's lease (`EconomyCore.OperationLease` = 60 s, set by every claim).

Only the character side is pre-checked before a two-store operation. An account-side
refusal on the second leg, including a cap refusal, is resolved by compensating the
character debit; the account side cannot be pre-checked atomically. When `NAKAMA_URL`
is unset, a **new** changeset with account entries is refused `store_unavailable` before an
outbox row or mutation. That check runs after the existing-row lookup, so an id that
already has a row is re-driven or replayed instead (below).

**Without `NAKAMA_URL` (account store disabled).** `EconomyCore` is built with
`accountAvailable: false`, and the account side answers a forward leg with a confirmed
refusal `store_unavailable` (nothing reached Nakama) and a refund leg with an unknown
outcome. Rows left in `economy_ops` by an earlier run that had Nakama therefore settle
through the ordinary saga instead of staying `pending` forever:

| Leftover row | Result without Nakama |
|---|---|
| `pending`, first side account (account-only, or a buy) | First side refused: `failed`, `last_error = store_unavailable`, nothing refunded |
| `pending` or `debited`, first side character (a sell) | Character debit applied or replayed, account credit refused: compensated (`<op>:comp`), `failed` with `compensated = true` |
| `debited`, first side account (a buy whose gold Nakama took) | The account receipt replay is skipped; the character leg applies: `done` (the push carries no account after-balance) |
| `debited` with `compensating:`, refund owed to the account | Refund unknown: stays `debited` for the reconciler until Nakama is configured again |

Two cases may hide an account leg the earlier run committed in Nakama with the response
lost: a `pending` account-first row, and a `debited` character-first row whose account
credit was already sent. Settling them without asking Nakama is the accepted trade for not
leaving rows stuck; `docs/RUNBOOK.md` tells the operator how to check them.

**Replaying a `done` row.** The durable `done` state proves both sides applied, so a
replay (`ApplyAsync` with an existing id, or `ResumeAsync` on a finished row) always
reports applied and `Replayed`. It re-reads the character receipt and, only when the
account store is enabled, the account receipt for their after-values; a side that answers
unknown or refused is treated as empty instead of turning the outcome `Pending`. A replay
while Nakama is unreachable therefore reports Done without account balances.

### Reconciler

`EconomyReconciler` (`GameServer/Economy/EconomyReconciler.cs`) starts with the host, once
the stores are ready. Its first pass runs immediately at boot, then every
`DefaultInterval` = 30 s. A pass claims up to `BatchSize` = 100 `pending` or `debited`
rows whose `updated_at` is at least `MinimumAge` = 10 s old and whose lease has expired
(`FOR UPDATE SKIP LOCKED`; the claim sets a 60 s lease, increments `attempts` and touches
`updated_at`), and re-drives each through `EconomyCore.ResumeAsync` from its stored state
with the same ids. Each claimed row counts `economy_reconciler_retries_total`. A row at
`ErrorAfterAttempts` = 10 or more attempts is logged at Error on every pass; **an attempt
count is an alarm, never a reason to abandon a row**. After each pass the
`economy_outbox_pending` gauge is set from `CountPendingAsync` (`pending` + `debited`).
On shutdown the reconciler is stopped after the reward and delivery workers and before
the final save sweep.

### Character store transaction (migration 004)

`ApplyCharacterChangesetAsync` is one transaction keyed by the operation id
(Postgres: a transaction-scoped advisory lock on the id, then the character row, its
currency rows and its items). An existing receipt with an equal changeset returns the
stored result as `Replayed`; a different one is `operation_id_reused`. Otherwise every
after-value is computed first and the whole changeset is refused, with nothing written,
on a negative balance or not enough items (`insufficient_balance`), a balance above a
non-zero cap (`cap_exceeded`) or no bag room for an item credit (`inventory_full`). Item
credits fill existing bag stacks up to `stack_max`, then open new ones; item debits take
the named instance first, then other bag stacks of that item, never equipped items. The
receipt (`character_changesets`) stores the entries and the result. An `experience`
balance is also written to `character_state.xp` in the same transaction. The core and
the stores share one bag capacity (`ServerOptions.BagCapacity`), which is `int.MaxValue`
today, the existing unlimited policy; `inventory_full` therefore only happens when a
capacity is configured. Tables, indexes and locks: `backend/deploy/docs/DATABASE.md`,
migration 4.

**The save sweep no longer writes experience.** `SaveCharacterAsync` writes `xp` and the
`experience` row only when it inserts a new `character_state` row; an update leaves both
alone. Only changesets (and `SaveCurrenciesAsync`, now used by tests and migration paths)
write experience, so the 30 s sweep of a stale in-memory `Xp` cannot overwrite a granted
balance.

### Kill rewards: account side v2 and character side

The death callback (`GameServerHost.OnEntityDeath`, tick thread) records a kill when the
killer is a `player` and the victim a `mob`, into both reward paths, before the bounded
event-publication queue (it used to record from the drain loop, which a full queue could
skip). Both calls only enqueue. **The mob type is the victim's `EntityState.Type`**, which
is `mob` for every spawner today; reward tables are looked up by it exactly and then by
the `*` wildcard, the same key the loot tables use.

**Account side, `KillRewardBatcher` (reward_kills v2).** Pending kills are counted per
(killer, mob type). A cut batch carries `kills_by_type` and `catalog_version`
(`LiveCatalog.Current.Version` when the batch is cut) and keeps its id, now
`gs.kill.<32 hex>`, for every retry. Splitting keeps at most 1000 kills per batch in total
across types. A `TooLarge` answer for a single-kill batch is backed off instead of split,
and an HTTP 408, 429 or 5xx is never read as `TooLarge`. Nakama applies the account
entries of the mob type's reward table (the seed: `gold +10`). On `Granted` the batcher
raises `Granted(userId, granted, goldBalance, catalogVersion)`, and the host pushes a
`ResourcesChanged` with the gold balance only, reason `kill_reward` and **no operation
id** (the callback carries none). When Nakama omitted the balance (a receipt replay) the
balance is `-1` and no push is sent. `RecordKill(userId)` remains and means mob type `*`.

**Character side, `KillCharacterRewards`.** Every 3 s (`KillRewardBatcher.DefaultFlushInterval`)
it groups the queued kills per user and mob type, resolves the user's bound character
(an unbound user's kills are dropped with a Warning), captures `LiveCatalog.Current`
once, and keeps only the character-held entries of each mob type's reward table
(character currencies and items) times the kill count: one changeset per user,
`gs.kill.<32 hex>`, reason `enemy_kills`. `PrepareRewardsAsync` then clamps each currency
credit to the cap headroom and drops an item credit the bag cannot take (counting an
`inventory_full` refusal), and the result is frozen: a `Pending` outcome is retried later
with the same id, entries and snapshot; a refusal re-cuts the kills with a new id and the
then-current catalog. Consecutive refusals back off **per user** from 3 s, doubling up to
60 s; the batch is dropped with an Error after 6 refusals, each counted by the refusal
metric. The consecutive-refusal count is kept per user (`_refusals`), not per batch: every
refusal of any of the user's batches raises it, so a younger batch cut for the same user
while an older one is waiting inherits the delay instead of resetting it (before
gs-followups each batch carried its own count and a fresh batch started at zero). While
the user's delay runs, each of their batches is held back unsent. The count and the
delay are cleared when one of the user's batches applies, when the dropping refusal is
reached, or when the user has no batch left to retry, so retries stay bounded at 6
consecutive refusals per user. Unknown outcomes retain their frozen batch. With the seed the table holds no character entry, so nothing is
applied. Shutdown flushes once more.

**Both kill paths are memory-only.** A process crash loses the kills Nakama or the
character store has not acknowledged (at most one flush interval in steady state, more
during an outage), the same window the batcher has had since 2026-09-07.

### Level from experience

`LevelCurve.LevelFor(experience)` is the number of thresholds at or below the experience,
at least 1. Thresholds start at 0, so `[0, 100, 250]` is level 1 at 0, 2 at 100 and 3 at
250. `EconomyLevels.LevelFor(curve, experience, fallback)` returns the fallback when no
curve is published.

- **After a changeset.** When an applied or replayed outcome's balances include the
  curve's resource, the core reads the **current stored** balance (so replaying an old
  receipt cannot lower the level), derives the level, compares it with the last level it
  knows for that character (an in-memory cache seeded from the stored state) and raises
  `LevelChanged(userId, characterId, level)` when it differs. The host sets the player's
  replicated `level` stat (ADR-30) if the user is still bound to that character; the save
  sweep persists it.
- **On join.** With a curve, the level is derived from the stored balance of the curve's
  resource (for `experience`, the loaded `Xp` when there is no row); without a curve the
  saved level is kept. The seed has no curve, so levels do not change today.

### Shops

Opcodes `ShopList` (6), `Buy` (7) and `Sell` (8) on the command channel (wire contract:
`docs/API.md`, "Command channel"). The client sends only ids: a vendor id, an offer id or
a bag instance id. `CommandRouter` captures the live snapshot once per admitted request,
checks that a vendor point with that vendor id is within `CommandLimits.PickupRange`
(3.0, 3D) of the player and that the vendor exists in the snapshot, then builds the
changeset from catalog values only: a buy is the offer's cost negated plus its gives; a
sell is the named item `-1` plus the item's `sell_value`. A resource appearing on both
sides is merged into one entry. Level requirements compare with the player's replicated
`level` stat.

### Pushes

- **`ResourcesChanged` (101).** The host subscribes to `EconomyCore.Applied` and sends one
  push for every applied or replayed changeset (commands, deliveries, character rewards,
  reconciler completions, compensations) to the user's connection, if the user is still
  bound to that character and the connection negotiated protocol 3. It goes on the
  control lane. The router is built with `pushResourcesChanged: false` so a command does
  not push twice; `CommandRouter.ToResourcesChanged` builds the payload for both.
- **`CatalogVersionChanged` (102).** `LiveCatalog.Changed` (raised on the tick thread by
  the swap phase) sends the new version and content hash to every protocol-3 connection.
  It only enqueues on the control lanes.

### Vendor points

Map files may carry `"vendors": [{ "id", "vendorId", "x", "y", "z" }]`. `MapLoader` reads
them into `MapLoadResult.Vendors` and validates them with
`ContentValidation.ValidateVendorPoints` (valid and unique point ids, valid vendor ids,
finite coordinates; a bad entry fails the map load like any other map error). A vendor
point does not need its vendor in the catalog: the catalog is live, so a missing vendor is
answered `not_found` at request time. `Program.cs` passes `map.Vendors` as
`ServerOptions.VendorPoints`. `dev_arena` has one point, `dev_vendor` selling
`general_store`, at (1, -10, 0) next to the default spawn; it answers `not_found` until a
vendor `general_store` is published.

**Served on `/content` (gs-followups).** Once the map is loaded, `Program.cs` calls
`CatalogSnapshotFactory.WithVendorPoints(snapshot, mapId, map.Vendors)` on both the seed
and the boot snapshot. It rewrites the served document with every existing key unchanged
and a last key `vendor_points`: one object per point with `map_id`, the point `id`,
`vendor_id`, `position` `{ x, y, z }` and `interaction_radius` =
`CommandLimits.PickupRange` (the same 3D radius the shop commands check), or `[]`. It
recomputes `ContentHash` over the new bytes, so the points are covered by the hash and the
`304` cache. A published catalog composed later (`FromPublished` over the seed's bytes)
copies `vendor_points` from the seed, so the points survive every live swap. Points come
from the map file and are fixed for the life of the process; a different map file changes
the hash at the next boot. The client places vendors from this key (it no longer needs
the `-cuvara-vendor-point` flag) and still has to ask the server, which re-checks range and
the live catalog. A host built without `Program.cs` (test fixtures) serves no
`vendor_points` key. The boot `Content loaded` log line moved after the map load so the
hash it reports includes the points.

### Delivery puller

`DeliveryPuller` (`GameServer/Economy/DeliveryPuller.cs`) exists when `NAKAMA_URL` is set
and a character store is configured. It pulls every 30 s for every connected, bound
character, and once when a character joins (scheduled after the join has created the
character's state row and the connection's write loop is running). Per character it
pages `delivery_list_pending` 50 at a time and, for each delivery:

- a delivery naming another user or character is skipped and logged at Error;
- a delivery with an account-held entry is skipped, logged at Error and counted as a
  `wrong_holder` refusal; it stays pending in Nakama;
- otherwise it is applied as a durable character changeset whose operation id is the
  delivery id. Applied or replayed: `delivery_ack` is sent, and a new application (not a
  replay) counts `economy_deliveries_applied_total`. Refused (for example
  `inventory_full`): not acknowledged, stays pending in Nakama, retried on a later pull.

An acknowledgement that fails is logged at Warning; the next pull re-applies the delivery,
which replays its receipt, and acknowledges it again. No delivery-ack table exists: the
receipt keyed by the delivery id is what makes the re-application safe.

### Live item and loot consumers

Item rules and loot now follow the live catalog. `GameplayState.Configure(catalog: ...)`
takes the snapshot provider; `CombatResolver.RollLoot` captures it once per death and uses
that snapshot's loot tables; `CommandRouter` captures it once per request for pick-up,
equip slot rules, use and the shops. Callers that pass a fixed `ContentDatabase` and
`LootTables` without a provider keep working. Abilities, stats and statuses stay boot
content. This resolves the "Known limit" in the catalog section above. A host built
without `ServerOptions.LiveCatalog` (test fixtures) gets a local version-0 snapshot from
`ServerOptions.Content`.

### Wiring and shutdown

`Program.cs` uses `PostgresEconomyOutbox.Over(postgresStore)` (the same pool) when
`GAME_DB_URL` is set, `MemoryEconomyOutbox` otherwise, and passes the live catalog, the
vendor points, the outbox and the bag capacity in `ServerOptions`. `GameServerHost` builds
one `EconomyCore`, the reconciler and the character rewards whenever a character store is
configured. Without `NAKAMA_URL` the core still runs with `accountAvailable: false`: the
`NakamaClient` it holds points at an in-process handler that always answers 503 (no DNS or
network call), but the core never sends account work to it. New account changesets are
refused `store_unavailable`, leftover account rows settle as described in "The outbox
saga", and the batcher and the delivery puller are not created. Shutdown, after deregistration: cancel and join the join-time
pulls, stop the delivery puller, the character rewards (final flush), the kill batcher
(final flush) and the reconciler, then run the final save sweep.

### Catalog boot policy: only a broken call refuses boot

`CatalogLoader.LoadBootAsync` refuses boot only on HTTP **400, 401 or 403** from
`catalog_get` (a malformed or unauthorised call). Every other HTTP status, including
**404** (a Nakama without the RPC, as during a rolling deploy), falls back to the seed with
the Warning `Nakama catalog unavailable at boot; using seed and retrying on the poll
interval (HTTP <status>)`, like a network failure; the poller keeps trying. An invalid
published catalog still refuses boot. The poller itself is unchanged: an HTTP 4xx while
running is an Error and the live version stays.

### Metrics

Registered on the existing meter, with `map_id` and `game` like every other series, and
primed at zero for the bounded label values (`docs/METRICS.md`):

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `economy_outbox_pending` | gauge | | `pending` + `debited` rows, refreshed after each reconciler pass |
| `economy_reconciler_retries_total` | counter | | Rows claimed by the reconciler |
| `economy_compensations_total` | counter | | Confirmed refunds |
| `economy_refusals_total` | counter | `reason` | Refusals by reason; an unlisted reason is counted as `store_unavailable` |
| `economy_changesets_total` | counter | `side`, `result` | Store answers: `side=account\|character`, `result=applied\|replayed\|refused\|unknown` |
| `economy_deliveries_applied_total` | counter | | Deliveries newly applied (replays excluded) |

### Known limitations

- The mob type is the victim's entity type, which is always `mob` today; per-species
  reward tables need distinct entity types from the spawners.
- Kill-reward batches (account and character) live in memory and are lost on a crash
  before acknowledgement.
- The gold push after `reward_kills` carries no operation id and no other account
  currency; it is skipped when Nakama omits the balance.
- Bag capacity is unlimited by default, so `inventory_full` is only reachable with a
  configured capacity.
- The level cache in `EconomyCore` is per process; the join path re-derives the level from
  the stored balance.
- A `UseItem` resend with the same session JTI and sequence uses the same operation id.
  An item's `use_effect` is still not applied, and equip level requirements are still not enforced.

### Tests

`GameServer.Tests/Economy`: `EconomySagaTests` (replay of one id changes each store once
(AC2), buy and sell order and replay, every pre-check refusal, missing character, an
account timeout after the debit, a restart from `pending` and from `debited`, a refused
character side after the debit compensated with `<op>:comp`, refused account credit,
unknown and refused compensation, an account-only unknown retried three times then
recovered, a reused id, a catalog swap before a replay, malformed changesets),
`EconomyRewardsTests` (the seed gives 10 gold through Nakama and no experience (AC4),
published character tables, exact and wildcard tables, clamping, frozen retries, re-cut
after a refusal, a level crossing that raises `LevelChanged` once and an old receipt that
cannot delevel (AC5)), `DeliveryPullerTests` (applied once and acknowledged, ack failure
then replay, account entries and mismatched characters never applied, refused deliveries
retried), `EconomyOutboxLookupTests`, `EconomyMetricsTests` and `ServerWiringTests`
(level survives a reconnect, catalog push to protocol-3 connections only, a real kill
sends v2 and 10 gold with no experience, the sweep keeps experience, one
`ResourcesChanged` per buy, bag capacity reaches the core, a delivery on join, the boot
reconciliation pass, character changesets without Nakama). `Commands/ShopCommandTests`,
`Nakama/EconomyClientTests`, `Nakama/KillRewardBatcherTests`, `Nakama/CatalogTests` (404
fallback, 401 refuses), `Persistence/EconomyPersistenceTests`, `MigratorTests` (004 copies
equal), `Gameplay/EconomyContentTests`, `LiveContentTests`, `VendorPointMapTests` and
`GameplayCodecParityTests` cover the rest. The Postgres-backed tests need Docker and skip
without it.

## SGL content identity (2026-12-09)

`Shared.GameLogic/SglIdentity.cs` carries the identity of the SGL sources and the
engine contract as compile-time constants:

```csharp
public static class SglIdentity
{
    public const string Id = "sgl1-sha256:<64 hex>";
    public const string Version = "0.14.1";   // equals Shared.GameLogic/package.json
    public const string EngineContract = "0.4"; // tools/sgl-template/engine-contract-version
}
```

`Id` is a **content id**: a hash over the `.cs` files of the package. The file is
generated by `tools/sgl-identity/sgl-identity.py`; never edit it by hand.

### Record format

One record per `*.cs` file under the `Shared.GameLogic` package root:

```
<path relative to the package root, forward slashes> NUL <hex sha256 of the file bytes with CRLF replaced by LF> LF
```

- `NUL` is byte `0x00`, `LF` is byte `0x0A`. The path is UTF-8. The digest is 64 lowercase ASCII hex characters.
- Records are sorted ordinally by the UTF-8 bytes of the relative path.
- `Id` = `sgl1-sha256:` + lowercase hex sha256 over the concatenation of all records.
- Excluded: any `bin/` or `obj/` directory, and `SglIdentity.cs` at the package root (it holds the id, so it cannot be an input).
- Not hashed: `.meta`, `.json` (including golden vectors and `package.json`), and every other extension.

Paths are relative to the package root, not the repository root. The server tree
and a customer copy at `Packages/com.rpgmmo.shared-gamelogic` therefore give the same id.
Normalising CRLF to LF makes a Windows checkout with `autocrlf` hash the same as Linux CI.

### Commands

Run from the repository root:

```bash
python3 tools/sgl-identity/sgl-identity.py --write   # regenerate SglIdentity.cs
python3 tools/sgl-identity/sgl-identity.py --check   # exit 1 with the fix command when stale
python3 tools/sgl-identity/sgl-identity.py --print   # print the id
```

Regenerate after every change to a `.cs` file in `Shared.GameLogic` and after
bumping its `package.json` version (`Version` is read from it). The tool also reads
`tools/sgl-template/engine-contract-version` (or `--engine-contract-file`) and writes
`EngineContract`; customer exports carry that file so their regenerate step compiles
the same contract version.

For a customer export, run `python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write` from the project root (it reads `SglTools/engine-contract.txt`)
after editing the package or its contract version file. Changing the contract constant
does not change `Id`: the generated file remains excluded from the content records.
`--check` also rejects a stale `EngineContract`.

The server compiles its supported version as `GameServer.Content.EngineContract.Version`.
`EngineContract.IsCompatible` accepts only valid `MAJOR.MINOR` values with equal
MAJOR and server MINOR >= SGL MINOR. `GameServer.Tests.Identity.EngineContractTests` (`GameServer.Tests/Sgl/`)
checks the server constant against the source file and the in-tree SGL for compatibility.

### Freshness checks

A stale `SglIdentity.cs` fails in two places:

- Workflow `.github/workflows/sgl-identity.yml` (paths `backend/gameserver-dotnet/Shared.GameLogic/**` and `tools/sgl-identity/**`): runs the generator unit test and `--check`.
- `GameServer.Tests/Sgl/SglIdentityFreshnessTests.cs`: recomputes the id in-process with the same record format (no Python) and asserts it equals `SglIdentity.Id`. It also asserts `SglIdentity.Version` equals the `package.json` version. `dotnet test` therefore catches a stale file locally. The failure message names the regenerate command.

The customer template (`tools/sgl-template`) runs the same `--check` in its `sgl-ci.yml`.

### Why this is not the ADR 0002 git tree id

ADR 0002 identifies an SGL release by the git tree id of the package folder. That id stays as **provenance** (which commit a release came from). It cannot serve as the embedded id:

- A git tree id cannot be embedded in the tree it names. Writing the id into `SglIdentity.cs` changes the tree, so the id changes. The content id avoids this by excluding `SglIdentity.cs` from its input.
- UPM and editor clients have no git metadata at run time: the package arrives as plain files, and compiled code cannot ask git for a tree id.
- A git tree id changes with `.meta` files, line-ending settings and build output. A content id ignores them, so equal sources give equal ids on every checkout.

### The join handshake check

The game server compares the client's `JoinTokenRequest.sgl_id` with `SglIdentity.Id`
(ordinal) in step 1c of the join, right after the protocol version check and before the
JWT (`GameServer/Server/SglIdCheck.cs`, `GameServerHost` join path). Equal ids join. A
different id is refused with `sgl_version_mismatch` through the same `SendError` path as
`protocol_version_mismatch`, unless `GAMESERVER_SGL_MISMATCH=warn`, which admits it, logs
both ids once per connection and counts it. An empty id (a client from before the field)
is admitted and counted unless `GAMESERVER_REQUIRE_SGL_ID=1`. Every join reply, success
and refusal alike, carries the server's id in `JoinTokenResponse.sgl_id`. The field is
additive, so `WireProtocol.ProtocolVersion` does not change. Normative rules:
`docs/API.md`, "Shared.GameLogic identity".

## Customer command dispatch (2026-12-22, ADR-36)

Requests in 1000-1999 reach the customer's `CommandHooks` through
`Commands/CommandRouter.Customer.cs`. `CommandRouter.cs` only decides "customer or not" by
comparing with the range constants, never through a customer predicate.

**Boot table.** `CustomerCommandTable.Build` asks the hooks once, at boot, which opcodes are
registered, each opcode's rate class (0-7) and each used class's burst and refill per minute.
A hook that throws, a class outside 0-7 or a limit below 1 stops boot with a message naming
the opcode or class. A limit above the engine ceiling (burst 10, refill 300 per minute) is
clamped and logged at Warning. The read loop does array lookups only; no customer code runs
there.

**Check order, read loop.** Protocol 3 gate, then the shared per-connection bucket
(`rate_limited`), then registered opcode (`unknown_opcode`), then request payload size
(`invalid_payload`, 4096 bytes), then the rate-class bucket (`rate_limited`), then the
bounded worker queue (`rate_limited` when full). Every refusal is one `command_result`.

**Per-connection state, lazily allocated.** The eight rate-class buckets and the customer
buffers (256-byte session state and its scratch copy, response buffer, push storage, and an
engine-owned copy of checked pushes) are allocated with the connection's first customer
command and reused. A connection that never sends one pays nothing.

**Threads.** The handler runs synchronously on the connection's existing worker, one command
at a time, so its `ref struct` arguments never cross an `await`. It writes session state into
the scratch copy; the engine copies scratch to the committed state only after an accepted
outcome.

**Untrusted output.** Before anything is sent the engine checks the error code
(`^[a-z][a-z0-9_]{0,31}$`), response length, push count, each push opcode (2000-2999) and
payload size. A failed check, or a handler that throws, answers `unavailable`, sends no push,
keeps the previous state and logs a Warning at most once a minute per opcode. A slow handler
(over 5 ms) is logged the same way. Valid pushes go out on the control lane before the
`command_result`.

**Zero-allocation dispatch core.** No closure, delegate, LINQ, boxing or string formatting on
the success path; the worker delegate is built once per connection. The response is copied
to a right-sized array for the result message, which is the one allocation per accepted
command.

**Limits are placeholders.** Payload caps, push count, state size, bucket sizes and the 5 ms
warning are ADR-36 proposals, none measured. Metrics carry no opcode label: see
`docs/METRICS.md`, `gameserver_commands_customer_*`.

## Test-only customer command hook (2026-12-25, plan s15 cmd-roundtrip)

ADR-36 dispatch had a test that proved only the unregistered-opcode path. `Commands/TestHook/IntegrationTestCommandHooks.cs`
is a registered `ICustomerCommandHooks` for tests: opcode 1500 (`EchoCounter`) counts per session in
`SessionState[0..4]` (little-endian int32), answers the new counter followed by the request payload and pushes opcode 2500
with the payload reversed; opcode 1501 (`Refuse`) writes 0xFF into `SessionState[0]` and answers
`Fail("integration_refused")`, which the engine must discard, so the next 1500 continues the count. Both use rate class 0
(burst 10, refill 300 per minute, the engine ceiling, so the boot table clamps nothing).

**It cannot reach production.** The file is compiled only when the MSBuild property `CustomerCommandTestHook` is `true`;
`GameServer.csproj` then defines `CUSTOMER_COMMAND_TEST_HOOK`, otherwise it removes the file from the compile. Two targets
(`RefuseCustomerCommandTestHookPublishEarly`, `RefuseCustomerCommandTestHookPublish`) fail with error `GSCMD001` when the
property is set during a publish, so no NativeAOT or Docker image can contain it. In `Program.cs` the activation
(`GAMESERVER_TEST_CUSTOMER_COMMANDS`, `1` or `0`/unset, anything else exits 2) sits entirely inside `#if CUSTOMER_COMMAND_TEST_HOOK`,
so the variable name does not exist in a normal binary. The variable is not passed through any manifest.

**How it is tested.** `GameServer.Tests` links the source file (`Compile Include` with `Link`) and defines the constant for
the test project only, so the harness tests in `GameServer.Tests/Commands/CustomerCommandTestHookTests.cs` run it through a
live socket while the referenced `GameServer` assembly stays a default build. A guard test in the same file asserts that
assembly has no `GameServer.Commands.TestHook` type. The end-to-end test in `backend/integration_test` starts a server built
with `-p:CustomerCommandTestHook=true` and `GAMESERVER_TEST_CUSTOMER_COMMANDS=1`.

## Custom content fields at boot (2026-12-23, ADR-36 decision 4)

A customer may declare typed extra fields on items, abilities, stats and statuses. The
schema lives in an optional `custom-fields.json` beside `items.json` (single top-level key
`customFields`); each entry carries its values in a reserved `custom` member.

**Loading.** `ContentLoader` treats `custom-fields.json` as the schema, not a content
document, and reads it and every entry's `custom` member with a `JsonDocument` walk
(`Content/CustomFieldJson.cs`) into the parser-neutral `CustomJsonValue`. No reflection
serializer is involved, so `JsonReflectionGuardTests` and the NativeAOT warning set are
unaffected. Boot-only code, never on the tick path.

**Validation.** `CustomFieldTable.TryCreate` runs with all four targets loaded, then
`ContentHooks.ValidateCustomFields` (the customer's check, error code `CF301`) runs on a
table that validated. Every error of the content load, custom field errors included, goes
into one report and boot is refused (ADR-19 decision 2), like any other invalid content.

**Reach.** The validated table is `ContentDatabase.CustomFields`. It survives
`CatalogSnapshot` rebuilds, so `CommandHooks` read it through `context.Content`. There is
no tick-path access to it (ADR-36 open question 4).

**Served bytes.** `/content` gains a `customFields` key when the file exists. Without the
file the served bytes and the content hash are unchanged, and so is every existing
behaviour. With a Nakama-sourced catalog, `CatalogSnapshot` rewrites the items array and
copies each repository item's `custom` member by id, so served items keep their values;
catalog-only items carry none. Tests: `GameServer.Tests/Content/CustomFieldLoaderTests.cs`, fixtures in
`GameServer.Tests/Content/Fixtures/custom-fields/`.
