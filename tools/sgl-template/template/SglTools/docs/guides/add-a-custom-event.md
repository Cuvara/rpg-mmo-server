# Add a custom event: export a game event from a rule

Custom events let your game logic send a small, structured event to the platform's analytics export (a stream the
platform delivers to your webhook). The engine hook for this is `AnalyticsHooks` in
`Packages/com.rpgmmo.shared-gamelogic/EngineHooks/AnalyticsHooks.cs`. This guide shows how to declare an event, call
`AnalyticsHooks.Emit` from a rule, and prove the call with a test.

> **Engine contract 0.3 or newer.** `AnalyticsHooks` arrives with engine contract `0.3` (`contract=0.3` in
> `SglTools/engine-contract.txt`). On an older drop the file does not exist. Take the engine drop first, see "Taking the
> 0.3 engine drop" below. Sources: ADR 0004 in Cuvara/hosting-platform (sections 3 and 4) and the engine repository's
> `backend/gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md`.

> **No personal data in a custom event. Ever.** The engine checks the shape of an event (names, keys, value
> patterns, sizes). It cannot tell whether a token is a person's name or an email address written in lowercase. You are
> the data controller; the rule is yours to keep. Never put any of these in a custom event, in a name, a key or a
> value: IP address, email address, device id, username or display name, chat or any free text, store transaction id,
> position data, the raw Nakama user id. The platform adds a pseudonymous `player_id` to every event; your logic never
> sees or sets it. Your DPA annex says the same.

Back to the [guide index](README.md).

## Prerequisites

- The SGL package, `GameContent/` and `SglTools/` are in your Unity project, as described in
  [`SglTools/README.md`](../../README.md), and `SglTools/engine-contract.txt` says `contract=0.3` or newer.
- .NET 10 SDK (`dotnet --version`), Python 3, `bash` and `git` on your path. All commands below run from the Unity
  project root (the folder that holds `Assets/` and `Packages/`).
- A clean working tree and a passing baseline, so a later failure is yours:

  ```
  dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
  bash SglTools/sgl-golden.sh --check
  python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check
  ```

## How the hook works

| Part | What it is | Who owns it |
|------|------------|-------------|
| `AnalyticsHooks.AllowedEventNames`, `AllowedDataKeys` | Static properties (`IReadOnlyList<string>`) with the event names and data keys your game may use. Empty in the export. | **You** (the property bodies) |
| `AnalyticsHooks.Emit(string entityId, string name, in CustomEventData data)` | The call your rule makes. Returns `AnalyticsEmitResult`. Allocates nothing. | Frozen. You write the call sites. |
| `AnalyticsHooks.Validate(string name, in CustomEventData data)` | Runs every check and returns an `AnalyticsRejectReason` (`None` means valid). Allocates nothing. | Frozen |
| `CustomEventData` | Value type with up to 8 inline slots (key, kind, value). Build it with `AddInteger`, `AddNumber`, `AddBoolean`, `AddToken`. | Frozen |
| `AnalyticsHooks.Sink` | Delegate the **engine** sets once at startup. `null` on the Unity client and in tests. | Engine (frozen) |
| `AnalyticsHooks.RejectSink` | Delegate (`AnalyticsRejectSink`) the **engine** sets once at startup, to count the events `Emit` rejects, with the reason. `null` on the Unity client and in tests. | Engine (frozen) |
| `AnalyticsHooks.Max*`, `CustomEventData.MaxSlots` | The limits (next section). Static properties, not `const`. | Platform (frozen) |

The engine calls your allowlist properties once at startup. It does not call `Emit` from its own logic; your rules do.
Every frozen member in this table, and the `IsValidName`, `IsValidKey`, `IsValidToken`, `IsAllowedName` and
`IsAllowedKey` helpers, is in the engine's `contract-baseline.txt`, so the engine's compat check and stub gate fail when
one changes. The engine does not trust the limit values: at startup it compares every `Max*` property with its own copy
of the platform limits and refuses to export custom events when one differs, and it checks every event again with its
own code before it leaves the server.

### What `Emit` returns

`Emit` checks in this order and stops at the first answer:

1. `Sink` is `null`: returns `AnalyticsEmitResult.NoSink` and does nothing. It does not validate and does not call
   `RejectSink`. This is the result on the Unity client and in every test that does not set a sink. Shared code that
   the client replays for prediction therefore cannot produce events.
2. `entityId` is null or empty: tells `RejectSink` (when set) the reason `EntityInvalid` and returns `Rejected`.
3. `Validate(name, data)` is not `None`: tells `RejectSink` (when set) that reason and returns `Rejected`.
4. Otherwise it hands the event to the engine sink and returns what the sink returns. `RejectSink` is not called, even
   when the sink itself returns `Rejected` or `RateLimited`: the engine counts those on its own.

| Result | Meaning |
|--------|---------|
| `Accepted` | The engine took the event. It is queued for export. It is not a delivery receipt: the engine can still drop the event later (queue full, publish failure) and counts it. |
| `NoSink` | No engine sink is set (client, tests). Nothing happened, nothing is counted. |
| `Rejected` | The event broke a limit or an allowlist rule, or the engine refused the entity (it is not a connected player). The engine drops it and counts it by reason. |
| `RateLimited` | The engine's abuse limits dropped it. See "Rate limits". Do not retry in a loop. |

**Never branch simulation on the result.** The server can return `Accepted` where the client returns `NoSink`. A rule
that behaves differently by result makes the server and the client diverge. `Emit` has no effect on simulation state, so
the golden vectors do not change. Call it, and ignore the result in the rule.

## The limits (ADR 0004 section 3)

The engine enforces these. `Validate` applies the same checks, so you can test them.

| Limit | Value | `AnalyticsHooks` member |
|-------|-------|-------------------------|
| Event `name` | Token matching `^[a-z][a-z0-9_.]{0,31}$`, from a declared allowlist of at most 32 names. | `MaxEventNames` (32), `MaxNameLength` (32), `IsValidName` |
| Keys in `data` | At most 8 per event; each key matches `^[a-z][a-z0-9_.]{0,23}$` (1 to 24 characters), from a declared allowlist of at most 32 keys per game. A key appears once per event. | `CustomEventData.MaxSlots` (8), `MaxDataKeys` (32), `MaxKeyLength` (24), `IsValidKey` |
| Value types | `integer` (int64), `number` (finite double), `boolean`, `token`. No arrays, no nested objects, no free text. | `CustomEventValueKind` |
| `token` values | `^[a-z0-9_.:-]{1,32}$`. | `MaxTokenLength` (32), `IsValidToken` |
| Size | `data` at most 512 bytes serialized; the whole event at most 1024 bytes. | `MaxDataBytes` (512), `MaxEventBytes` (1024), `DataBytesUpperBound` |

The size checks use an upper bound of the serialized JSON, so an event near the limit can be rejected even when the exact
text would fit. The 1024 bytes cover the platform's envelope as well (`EventEnvelopeBytes`, 320 by default), the
name and the data. With eight slots of long keys and tokens you still stay under 512 bytes for `data`; the size rejects
exist for safety, and you will rarely meet them.

### Why an `Emit` is rejected

`Emit` returns only `Rejected`; the engine learns the reason through `RejectSink`. To learn it in a test or while you
build the event, call `Validate` (or set your own `RejectSink` in a test):

| `AnalyticsRejectReason` | Cause |
|-------------------------|-------|
| `NameInvalid` | `name` does not match the name pattern. |
| `NameNotAllowed` | `name` is valid but not in `AllowedEventNames`. |
| `TooManyKeys` | More than 8 slots (`Overflowed` is true: an `Add*` call came after the 8th slot). |
| `KeyInvalid` | A key does not match the key pattern. |
| `KeyNotAllowed` | A key is valid but not in `AllowedDataKeys`. |
| `DuplicateKey` | Two slots have the same key. |
| `NumberNotFinite` | A `number` value is `NaN` or infinite. |
| `TokenInvalid` | A `token` value does not match the token pattern (null, empty, uppercase, space, too long, ...). |
| `DataTooLarge` | `DataBytesUpperBound(data)` is above 512. |
| `EventTooLarge` | Envelope reserve + name + data is above 1024. |
| `EntityInvalid` | `entityId` is null or empty. Only `Emit` reports it (through `RejectSink`); `Validate` never returns it. |

The engine counts every drop by reason (`not_allowed`, `too_large`, `no_sink`, `rate_session`, `rate_process`,
`queue_full`, `publish_failed`). Those counters are a platform metric; your code does not read them.

### Rate limits

The engine limits the flow before the event reaches the stream:

| Limit | Value |
|-------|-------|
| Per player session | 1 event per second sustained, burst of 10 |
| Per game server process | 100 events per second across all event types |

An event over a limit returns `RateLimited` and is dropped. Emit events that matter once (a level reached, a boss
defeated, a quest step done), not one per tick or per hit. Do not call `Emit` from a path that runs twice for one tick
(a prediction replay or a re-entered loop): the server would count both calls.

## Worked example: a quest step is completed

The event name, keys and values below are illustrations. Use your own.

### 1. Declare the names and keys

Open `Packages/com.rpgmmo.shared-gamelogic/EngineHooks/AnalyticsHooks.cs`. Change only the bodies of the two allowlist
properties. They stay static properties; do not change their names or types and do not make them `const`.

```csharp
public static IReadOnlyList<string> AllowedEventNames { get; } = new[] { "quest.step_done" };

public static IReadOnlyList<string> AllowedDataKeys { get; } = new[] { "quest", "step", "elapsed_s", "solo" };
```

Names and keys must match the patterns above, with no duplicates, at most 32 names and 32 keys. The engine checks
the declarations once at startup with `AnalyticsHooks.ValidateDeclarations(List<string> errors)`: it returns `false` and
adds one line per error. Your test (step 3) runs the same check, so a mistake fails in CI first.

### 2. Build the event and call `Emit` from a rule

Put the call where your game logic decides the event happened. The engine runs your code only through the hooks it
already calls, so the rule must be reachable from one of those hooks or from the rule code a hook delegates to (see
[add-a-rule-hook.md](add-a-rule-hook.md)). It must run once for that moment, on the server.

Example helper, for instance in a new file `Packages/com.rpgmmo.shared-gamelogic/Systems/QuestAnalytics.cs`
(Unity writes the `.meta` file next to it; commit both). Code in the SGL package is C# 9: the platform build, the
engine and Unity compile it with C# 9, so use a block-scoped `namespace ... { }`, not a file-scoped one.

```csharp
using Shared.GameLogic.EngineHooks;

namespace Shared.GameLogic.Systems
{
    public static class QuestAnalytics
    {
        public static void StepDone(string playerEntityId, string questId, int step, int elapsedSeconds, bool solo)
        {
            CustomEventData data = default;
            data.AddToken("quest", questId);         // a token: lowercase letters, digits and _ . : - only, 1 to 32 chars
            data.AddInteger("step", step);
            data.AddInteger("elapsed_s", elapsedSeconds);
            data.AddBoolean("solo", solo);

            // The result is ignored on purpose: the server may answer Accepted, the client NoSink.
            AnalyticsHooks.Emit(playerEntityId, "quest.step_done", data);
        }
    }
}
```

Notes:

- `playerEntityId` is the player's entity id (the Nakama user id). It identifies the event's player to the engine only.
  Never copy it into a key or a token value.
- `questId` must already match the token pattern. If you build it from content ids, check the content ids with
  `AnalyticsHooks.IsValidToken`. Do not slug a player-typed string into a token.
- `AddInteger`, `AddNumber`, `AddBoolean` and `AddToken` return `false` when all 8 slots are used (and set
  `Overflowed`, so `Emit` returns `Rejected`). They do not allocate; pass the struct without `in` at the call site, the
  compiler adds it.
- Use `AddNumber` only for finite values. `NaN` and infinity are rejected.
- Rules that the client also runs (anything the Unity client predicts) may contain the call: on the client `Sink` is
  `null`, so it returns `NoSink`. The server must still reach it once per event.

### 3. Write the test

Create `SglTools/Shared.GameLogic.Tests/QuestAnalyticsTests.cs`. The platform project compiles every `.cs` file in
`SglTools/Shared.GameLogic.Tests/` (not `platform/`), so no project file changes. `Sink` is static, so the tests that
set it share one collection and restore `null` in `finally`.

```csharp
using System.Collections.Generic;
using Shared.GameLogic.EngineHooks;
using Shared.GameLogic.Systems;

namespace Shared.GameLogic.Tests;

[CollectionDefinition("AnalyticsSink", DisableParallelization = true)]
public class AnalyticsSinkCollection { }

[Collection("AnalyticsSink")]
public class QuestAnalyticsTests
{
    [Fact]
    public void Declarations_are_valid()
    {
        var errors = new List<string>();

        Assert.True(AnalyticsHooks.ValidateDeclarations(errors), string.Join("; ", errors));
    }

    [Fact]
    public void Quest_step_event_passes_validation()
    {
        CustomEventData data = default;
        data.AddToken("quest", "ashen_vale");
        data.AddInteger("step", 3);
        data.AddInteger("elapsed_s", 412);
        data.AddBoolean("solo", true);

        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate("quest.step_done", data));
    }

    [Fact]
    public void Quest_step_reaches_the_sink_with_the_declared_name_and_keys()
    {
        string? sawEntity = null;
        string? sawName = null;
        int sawCount = -1;
        AnalyticsHooks.Sink = (string entityId, string name, in CustomEventData data) =>
        {
            sawEntity = entityId;
            sawName = name;
            sawCount = data.Count;
            return AnalyticsEmitResult.Accepted;
        };
        try
        {
            QuestAnalytics.StepDone("player-1", "ashen_vale", 3, 412, solo: true);
        }
        finally
        {
            AnalyticsHooks.Sink = null;
        }

        Assert.Equal("player-1", sawEntity);
        Assert.Equal("quest.step_done", sawName);
        Assert.Equal(4, sawCount);
    }

    [Fact]
    public void Without_a_sink_emit_does_nothing()
    {
        AnalyticsHooks.Sink = null;
        CustomEventData data = default;
        data.AddInteger("step", 3);

        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit("player-1", "quest.step_done", data));
    }

    [Fact]
    public void An_undeclared_key_is_rejected()
    {
        CustomEventData data = default;
        data.AddInteger("gold_total", 10);

        Assert.Equal(AnalyticsRejectReason.KeyNotAllowed, AnalyticsHooks.Validate("quest.step_done", data));
    }
}
```

`Emit` skips validation when `Sink` is `null`, so a test that wants a `Rejected` result either sets a sink or calls
`Validate`, as the last test does. Run the tests:

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
```

### 4. Regenerate the SGL content id

You changed `.cs` files, so `SglIdentity.cs` is stale:

```
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check   # exit 1: stale
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check   # exit 0: ok: sgl1-sha256:...
```

The golden vectors do not change: `Emit` has no effect on simulation state, and no vector calls `AnalyticsHooks`. Confirm
it:

```
bash SglTools/sgl-golden.sh --check
```

Expected last line: `sgl-golden: check passed (7 files identical)`. If a vector differs, your edit reached further than
the allowlists and the call site.

### 5. Final check, then commit

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
bash SglTools/sgl-golden.sh --check
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check
```

All three must pass. Commit the allowlists, the rule change, the test and `SglIdentity.cs` together.

## Rolling the change out

A new SGL content id means a game server built from this SGL refuses a client built from the old SGL with
`sgl_version_mismatch`. Ship the client and the server build from the same commit. Delivery of exported events to your
webhook is a platform setting for your stack, outside the SGL.

## Taking the 0.3 engine drop

The engine contract `0.3` adds `EngineHooks/AnalyticsHooks.cs`. You receive it with the engine drop, like any MINOR
change (see "Updating from the engine" in [`SglTools/README.md`](../../README.md#updating-from-the-engine)):

1. Merge the pristine export branch (for example `sgl-engine`) into your branch. The new file arrives with **empty**
   `AllowedEventNames` and `AllowedDataKeys`. Your hook bodies and rules merge cleanly: only the new file and the
   platform-owned files change.
2. If you wrote your own `AnalyticsHooks.cs` before the drop (the engine never called it), the merge conflicts on that
   path. Take the engine's file, then re-declare your names and keys in the two property bodies.
3. Take `SglTools/engine-contract.txt` from the drop (`contract=0.3`), then run `sgl-identity.py --write` and commit
   `SglIdentity.cs`. Until you do, `--check` fails and `sgl-ci` is red.
4. A custom event call in a rule is optional. With empty allowlists nothing leaves the server, and the SGL behaves as
   before.

## Checklist

- [ ] No personal data in any event name, key or value.
- [ ] Names and keys match the patterns, appear in the allowlists, and stay within 32 names and 32 keys.
- [ ] Only the two allowlist property bodies changed in `AnalyticsHooks.cs`. No signature, enum, delegate, limit, `Sink` or `RejectSink` changed, and no `const` was added.
- [ ] `Emit` is called once per event, on the server path, and its result is not used in simulation logic.
- [ ] A new test in `SglTools/Shared.GameLogic.Tests/` passes, including `ValidateDeclarations`.
- [ ] `bash SglTools/sgl-golden.sh --check` passes (vectors unchanged).
- [ ] `sgl-identity.py --write` ran and `--check` passes. `SglIdentity.cs` was not edited by hand.
