# Add a rule hook: change the rule behind an engine hook

The platform engine does not call your rule code directly. It calls a small set of static members, the **engine
hooks**, in `Packages/com.rpgmmo.shared-gamelogic/EngineHooks/`. This guide shows how to change what one of them
does, for example how much damage a basic attack deals, and how to prove the change with a test and with golden
vectors.

> **"Add a rule hook" means changing a hook body.** The engine's set of hooks is fixed. **Adding a new hook, or
> changing the name, signature or parameter modifiers (`in`, `ref`, `out`) of an existing hook, is an engine contract
> change.** It needs the platform: the engine must first call the new hook, and the engine contract version must rise
> by one MINOR step (for example `0.4` to `0.5`). You cannot do it from your repository. A hook you add yourself is
> never called by the engine, so it changes nothing. See "What needs the platform" below. Sources: the engine
> repository's `backend/gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md` (sections "Engine hooks", "Versioning") and
> ADR-35 in `backend/docs/ARCHITECTURE-DECISIONS.md`.

Back to the [guide index](README.md).

## Prerequisites

- The SGL package, `GameContent/` and `SglTools/` are in your Unity project, as described in
  [`SglTools/README.md`](../../README.md).
- .NET 10 SDK (`dotnet --version`), Python 3, `bash` and `git` on your path. All commands below run from the Unity
  project root (the folder that holds `Assets/` and `Packages/`).
- A clean working tree and a passing baseline, so a later failure is yours:

  ```
  dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
  bash SglTools/sgl-golden.sh --check
  python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check
  ```

## The hooks and where their rules live

Each hook keeps the parameter types and `in` modifiers of the rule member it stands for. Its default body delegates
one to one to that rule member, so the rule itself is where the logic is.

| Hook class | Hooks | Default body calls |
|------------|-------|--------------------|
| `CombatHooks` | `CalculateDamage`, `CalculateEffectDamage`, `CalculateEffectHeal`, `ClampHeal`, `ClampRewind`, `MaxRewindMs` | `CombatLogic`, `AbilityLogic`, `HitboxHistory` |
| `StatusHooks` | `DefaultCapacity`, `EffectiveAttack`, `EffectiveDefense`, `EffectiveMaxHp`, `EffectiveSpeed`, `EffectiveStat` | `StatusSet` |
| `TuningHooks` | `AttackRange`, `InputDeadzoneSq`, `AttackCooldownTicks(int)`, `MaxBankedMovementTicks(int)` | `GameConstants` |
| `ContentHooks` | `IsValidId`, `Validate`, `ValidateCatalog`, `ValidateVendorPoints`, `LevelFor`, `ValidateMapGeometry` | `ContentValidation`, `EconomyLevels`, `MapGeometryValidation` |

Two facts decide where you edit:

1. **The golden vectors replay the rule members, not the hooks.** `combat.json` and `validation.json` call
   `CombatLogic.CalculateDamage`, `CombatLogic.HandleDeath` and `CombatLogic.ValidateAttack`; `hitbox_rewind.json` calls
   `HitboxHistory`; `movement.json` calls `MovementSystem`. Nothing in the vectors calls `CombatHooks`,
   `StatusHooks`, `TuningHooks` or `ContentHooks`.
2. **Your Unity client predicts with the rule members** (`CombatLogic`, `MovementSystem`, and so on), and the server
   engine calls the hooks.

So when a hook stands for a rule the client also runs, change the **rule member the hook delegates to** and leave the
hook delegating. Then server and client change together, and the vectors see it. If you change only the hook body, the
server applies your rule, the client keeps predicting with the old one, and no golden vector fails. The contract allows
both ("Edit the hook body, or the rule member it delegates to"); the first is the safe default. Edit the hook body
itself only for a rule the client never predicts, and then add your own test, because the vectors will not catch it.

`AbilityLogic` and `StatusSet` have no golden vector at all. A change there is guarded only by the tests you write.

## What is frozen

- The hook names, parameter types, parameter order, return types and the `in`/`ref`/`out` modifiers. The platform
  compiles its engine against exactly these shapes. The compat check and the stub gate fail on a rename, a removed
  hook or a changed signature.
- Hook values stay static properties or methods. Do not make a hook value a `const`: a `const` is inlined into the
  compiled engine, so your changed value would not reach it. `TuningHooks.AttackRange => GameConstants.AttackRange`
  is a property for that reason.
- The class (a) engine contract types (`EntityState`, `Vec2`, `InputData`, the content schema types, and the other
  shapes listed in the engine's `contract-baseline.txt`). A hook body may read their fields but may not add, rename or
  retype a member.
- `GameConstants.DefaultTickRate` keeps its meaning (ticks per second) and stays a `const`. Changing it is an engine
  contract change.
- `Packages/com.rpgmmo.shared-gamelogic/SglIdentity.cs` is generated. Never edit it by hand. After any `.cs` change,
  regenerate it with `sgl-identity.py --write` (last step).
- `SglTools/Shared.GameLogic.Tests/platform/`, `SglTools/engine-contract.txt`, `SglTools/sgl-id.sh`,
  `SglTools/sgl-identity.py` and `SglTools/sgl-golden.sh` are platform-owned. Do not edit them.
- Rule code must stay deterministic and allocation-free in hot paths (the `sgl-scan` check rejects reflection, file or
  network access, wall-clock time and unsupervised threads).

You may change every hook **body**, the rule code under it, and the values in `GameConstants` (except
`DefaultTickRate`).

## What needs the platform

Ask the platform instead of editing, when you want to:

- add a hook, for example a new rule call the engine does not make today;
- rename a hook or change its parameters, return type or modifiers;
- remove a hook;
- change the engine's own behaviour (tick loop, AI, replication) or a server default such as the AOI radius.

The reason: the engine reaches your rules only through hooks it already calls. A new rule call in the engine needs a
new hook in `EngineHooks/`, a class (a) entry in the engine's `classification.tsv`, a regenerated contract baseline
and a MINOR bump of the engine contract version (`SglTools/engine-contract.txt`, for example `contract=0.4` becomes `0.5`).
A removal or a signature change is a MAJOR bump and needs a port of your SGL. You then receive the result as a new
engine drop (see "Updating from the engine" in [`SglTools/README.md`](../../README.md#updating-from-the-engine)).

## Worked example: defense absorbs half as much damage

The default basic-attack rule is `damage = attacker.Attack - defender.Defense`, never below `GameConstants.MinDamage`.
In this example your game wants defense to count half: `damage = attacker.Attack - defender.Defense / 2`.

The value is illustrative. Use your own rule. The engine calls `CombatHooks.CalculateDamage`, which delegates to
`CombatLogic.CalculateDamage`, the member the client and the vectors also call.

### 1. Change the rule

Open `Packages/com.rpgmmo.shared-gamelogic/Systems/CombatLogic.cs`, find `CalculateDamage` and change one line:

```csharp
public static int CalculateDamage(in EntityState attacker, in EntityState defender)
{
    int dmg = attacker.Attack - defender.Defense / 2;   // was: attacker.Attack - defender.Defense
    return dmg < GameConstants.MinDamage ? GameConstants.MinDamage : dmg;
}
```

Do not touch `Packages/com.rpgmmo.shared-gamelogic/EngineHooks/CombatHooks.cs`. Its `CalculateDamage` hook already
delegates to this member, so the engine now applies your rule, and its signature stays
`public static int CalculateDamage(in EntityState attacker, in EntityState defender)`.

If you do want to edit a hook body itself, for a rule only the server runs, keep the signature character for character
and keep the value a static member:

```csharp
// EngineHooks/TuningHooks.cs: body changed, name, type and "static" kept. Not const.
public static float AttackRange => 2.5f;
```

Prefer changing `GameConstants.AttackRange` instead: `CombatLogic.ValidateAttack` reads it too, so the client and the
`validation.json` vectors follow.

### 2. See the replay tests fail on the stale vectors

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
```

The combat replay fails. That is the intended signal: client prediction and the authoritative simulation would now
disagree with the committed vectors.

```
[FAIL] Shared.GameLogic.Tests.PlanarGoldenVectorTests.Combat(name: "damage_normal")
[FAIL] Shared.GameLogic.Tests.PlanarGoldenVectorTests.Combat(name: "damage_one_above_defense")
...
Failed!  - Failed:     5, Passed:   221, Skipped:     1, Total:   227
```

The exact vector names and counts depend on your rule and your SGL version. The skipped test is the generator
(`Regenerate`), which only runs with `SGL_GOLDEN_REGEN=1`.

### 3. Write the test

This is the first of the two closing steps. Create `SglTools/Shared.GameLogic.Tests/HalfDefenseDamageRuleTests.cs`.
The platform project compiles every `.cs` file in `SglTools/Shared.GameLogic.Tests/` (not `platform/`), so no project
file changes.

```csharp
using Shared.GameLogic.Components;
using Shared.GameLogic.EngineHooks;
using Shared.GameLogic.Systems;

namespace Shared.GameLogic.Tests;

/// <summary>
/// Game rule: a defender's Defense absorbs half as much damage as before
/// (damage = attack - defense / 2, never below MinDamage).
/// </summary>
public class HalfDefenseDamageRuleTests
{
    [Theory]
    [InlineData(20, 10, 15)]
    [InlineData(20, 11, 15)]
    [InlineData(5, 40, GameConstants.MinDamage)]
    [InlineData(10, 0, 10)]
    public void Basic_attack_damage_uses_half_of_the_defense(int attack, int defense, int expected)
    {
        var attacker = new EntityState { Id = "a", Type = "player", Attack = attack, Hp = 100, MaxHp = 100 };
        var defender = new EntityState { Id = "d", Type = "mob", Defense = defense, Hp = 100, MaxHp = 100 };

        Assert.Equal(expected, CombatLogic.CalculateDamage(attacker, defender));
    }

    [Theory]
    [InlineData(20, 10)]
    [InlineData(5, 40)]
    [InlineData(10, 0)]
    public void Engine_hook_returns_what_the_rule_returns(int attack, int defense)
    {
        var attacker = new EntityState { Id = "a", Type = "player", Attack = attack, Hp = 100, MaxHp = 100 };
        var defender = new EntityState { Id = "d", Type = "mob", Defense = defense, Hp = 100, MaxHp = 100 };

        Assert.Equal(
            CombatLogic.CalculateDamage(attacker, defender),
            CombatHooks.CalculateDamage(attacker, defender));
    }
}
```

The first test pins your rule. The second pins the hook to the rule, so the server (hook) and the client (rule)
cannot drift apart if somebody edits only one of them. Pass the structs without `in` at the call site; the compiler
adds it.

Run the tests again. Your new tests pass; only the stale combat vectors still fail:

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
```

### 4. Regenerate and review the golden vectors

```
bash SglTools/sgl-golden.sh
```

It rewrites `vec2`, `movement`, `combat`, `validation`, `motor3d`, `projectile` and `hitbox_rewind` (`.json`) in
`Packages/com.rpgmmo.shared-gamelogic/GoldenVectors/` and prints `git diff --stat` of that folder. For this rule only
`combat.json` changes. **Review that diff**: it is the review artefact. It states that client prediction of damage
changed, and it must contain only the cases you expected. A vector file you did not expect to change is a sign your
edit reached further than you meant.

`aoi.json`, `snapshot_merger.json`, `command_opcodes.json` and `custom_fields.json` have no generator and are replay-only.

Then confirm the vectors are in sync:

```
bash SglTools/sgl-golden.sh --check
```

It regenerates into a temporary folder, writes nothing, and exits 1 if any committed vector differs. Expected last
line: `sgl-golden: check passed (7 files identical)`.

### 5. Regenerate the SGL content id

You changed a `.cs` file, so `SglIdentity.cs` is stale:

```
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check   # exit 1: stale
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check   # exit 0: ok: sgl1-sha256:...
```

The vectors are `.json` and are not part of the id; the `.cs` edit is. If you also change the `package.json` version
(do, when a rule changes: the version is part of the identity), run `--write` after that edit.

### 6. Final check, then commit

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
bash SglTools/sgl-golden.sh --check
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check
```

All three must pass: the tests report `Failed: 0` with `Passed` above zero, the vector check reports 7 files identical,
and the id check prints `ok:`. Commit the rule change, the new test, the regenerated vectors and `SglIdentity.cs`
together, so client and server never see one without the other.

## Rolling the change out

The changed rule changes the SGL content id. A game server built from your SGL refuses a client built from the old
SGL with `sgl_version_mismatch`, so ship the client and the server build from the same commit. A changed damage rule
is visible to players, so say so in your release notes.

## Checklist

- [ ] Hook names, signatures and modifiers are unchanged; no hook value is a `const`.
- [ ] The rule changed in the member the client also calls (or the hook body changed on purpose, with its own test).
- [ ] A new test in `SglTools/Shared.GameLogic.Tests/` passes, and `Failed: 0`.
- [ ] `bash SglTools/sgl-golden.sh` ran, the diff was reviewed, and `--check` passes.
- [ ] `sgl-identity.py --write` ran and `--check` passes. `SglIdentity.cs` was not edited by hand.
- [ ] No new hook and no signature change. If you need one, ask the platform: that is a MINOR contract bump.
