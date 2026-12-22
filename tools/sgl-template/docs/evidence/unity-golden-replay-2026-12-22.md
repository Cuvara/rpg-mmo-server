# SGL template: client golden replay of a rule change in Unity (D5)

Date: 2026-12-22

## Result

**PASS**

A rule change (`AttackRange` 3.0 to 4.0) in a scratch export made the stale vectors fail, regeneration fixed them, and a Unity EditMode replay of the regenerated vectors passed (92 of 92). The same replay with the stale vectors restored failed (2 failures).

## Environment and sources

| Item | Value |
|------|-------|
| Editor | Unity `6000.3.9f1 (7a9955a4f2fa) revision 8034645`, batchmode, `-nographics` |
| Test framework | `com.unity.test-framework` 1.6.0 (added to the scratch project manifest) |
| Topic `feat/sgl/sgl-kit` | `35db54327ad1407eb21985c589aa8e2542e2d257` |
| `feat/sgl/sgl-kit-d10-guides` | `6adc9b71994b291032bf608f0f58d9f6acfc5586` |
| Scratch merge (`git merge --no-ff`) | `e8679937cdfec567422b1f5d2645e14864e6e833` (exists only in a scratch clone) |
| Export | `bash tools/sgl-template/export.sh "$tmp/rule" --ref HEAD` |

Nothing was committed, tagged or pushed. The engine and the committed vectors were not touched: all edits were in the scratch export.

## Rule change

In `Packages/com.rpgmmo.shared-gamelogic/Components/GameConstants.cs`:
`public const float AttackRange = 3.0f;` became `4.0f` (same `sed` as the Rule-change demo in `tools/sgl-template/tests/export_test.sh`).

## dotnet legs (scratch export)

| Step | Command | Result |
|------|---------|--------|
| Stale | `SGL_GOLDEN_REGEN=0 dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj --nologo` | exit 1, `Failed: 2, Passed: 217, Skipped: 1, Total: 220`. Failing: `PlanarGoldenVectorTests.Combat` cases `attack_range_plus_epsilon`, `attack_just_out_of_range` |
| Regenerate | `bash SglTools/sgl-golden.sh` | exit 0 |
| Replay | same `dotnet test` as above | `Failed: 0, Passed: 219, Skipped: 1, Total: 220` |
| Check | `bash SglTools/sgl-golden.sh --check` | `sgl-golden: check passed (7 files identical)` |
| Identity | `sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write`, then `--check` | `ok: sgl1-sha256:770f67f9eecb42f4cd2c7064b89d3bfaf9b6c1845782b57bbcff2f3853b4e0e4` |

Vector diff (the scratch export is not a git repository, so `sgl-golden.sh` printed "git unavailable; skipping git diff --stat"; this is a `diff` of the files against a copy taken before regeneration):

- `combat.json`: 3 lines changed (`targetX` of three `validate_attack` cases, e.g. `0x40400000` to `0x40800000`)
- `vec2.json`: 5 lines changed (one case derived from the attack range: `0x40400000` to `0x40800000` and its expected values)
- the other five vector files: unchanged

## Unity replay

Clean scratch project outside every repo, created with `Unity.exe -batchmode -nographics -quit -createProject`. The regenerated `Packages/com.rpgmmo.shared-gamelogic` was copied into its `Packages/`, `com.unity.test-framework` 1.6.0 added to `manifest.json`, and an EditMode test assembly added under `Assets/Tests/` (`SglVerify.Tests.asmdef`: references `Shared.GameLogic`, `UnityEngine.TestRunner`, `UnityEditor.TestRunner`, `nunit.framework.dll`, define constraint `UNITY_INCLUDE_TESTS`, Editor only). The test reads the vectors from `Packages/com.rpgmmo.shared-gamelogic/GoldenVectors/` (vec2, movement, combat, validation) and calls the same entry points as `PlanarGoldenVectorTests.cs` (`Vec2`, `MovementSystem.TryMove`, `CombatLogic`, `ValidationLogic.ValidateInput`), comparing floats bit for bit.

Command:

```
Unity.exe -batchmode -nographics -projectPath <proj> -runTests -testPlatform EditMode -testResults <proj>/results.xml -logFile <proj>/test.log
```

| Run | Vectors | Exit | total | passed | failed | skipped |
|-----|---------|------|-------|--------|--------|---------|
| Replay | regenerated | 0 | 92 | 92 | 0 | 0 |
| Negative control | stale `combat.json` and `vec2.json` from before regeneration | 2 | 92 | 90 | 2 | 0 |

Test breakdown (replay run): Vec2 15, Movement 34, Combat 30, Validation 12, load check 1.
Negative control failures: `Combat("attack_just_out_of_range")` and `Combat("attack_range_plus_epsilon")`, the same two cases the dotnet stale run failed. The stale `vec2.json` does not fail: its changed case stores its own input, so it replays consistently either way.

### Test source

Summary: one NUnit fixture `SglVerify.SglGoldenReplayTests` with `[TestCaseSource]` theories `Vec2Vector`, `Movement`, `Combat`, `Validation` (a port of `PlanarGoldenVectorTests`, `JsonUtility` for loading, `[Serializable]` case classes) and `VectorFilesLoadWithCases`. It lived only in the scratch project (`Assets/Tests/SglGoldenReplayTests.cs`) and was deleted with it. Full source is reproduced below.

```csharp
using System;
using System.Collections;
using System.IO;
using NUnit.Framework;
using Shared.GameLogic.Components;
using Shared.GameLogic.Systems;
using UnityEngine;

namespace SglVerify
{
    // Unity EditMode replay of the planar golden vectors (vec2, movement, combat,
    // validation) against the embedded com.rpgmmo.shared-gamelogic package. Mirrors
    // SglTools/Shared.GameLogic.Tests/PlanarGoldenVectorTests.cs: same entry points,
    // floats compared bit for bit.
    [Serializable] public class Vec2Case { public string name, ax, ay, bx, by, expectedSqrMagnitudeA, expectedMagnitudeA, expectedNormalizedX, expectedNormalizedY, expectedDistanceSq, expectedDistance; }
    [Serializable] public class MovementCase { public string name, posX, posY, moveX, moveY, speed, dt, minX, minY, maxX, maxY; public bool dead; public string expectedResult, expectedX, expectedY; }
    [Serializable] public class CombatCase
    {
        public string name, kind; public int attackerAttack, defenderDefense, expectedDamage;
        public int hp; public bool alreadyDead, expectedDied; public int expectedHp; public bool expectedDead;
        public string attackerX, attackerY, targetX, targetY; public bool targetDead; public long currentTick, cooldownUntilTick; public bool expectedValid; public string expectedErrorPrefix;
        public int attackerHp, targetHp, targetAttack, attackerDefense, expectedAttackerHp, expectedTargetHp; public bool expectedAttackerDead, expectedTargetDead;
    }
    [Serializable] public class ValidationCase { public string name; public bool dead; public string moveX, moveY, attackTargetId; public bool targetPresent; public string attackerX, attackerY, targetX, targetY; public bool targetDead; public long currentTick, cooldownUntilTick; public bool expectedValid; public string expectedErrorPrefix; }
    [Serializable] class Vec2File { public Vec2Case[] cases; }
    [Serializable] class MovementFile { public MovementCase[] cases; }
    [Serializable] class CombatFile { public CombatCase[] cases; }
    [Serializable] class ValidationFile { public ValidationCase[] cases; }

    public class SglGoldenReplayTests
    {
        static string VectorDir => Path.GetFullPath(Path.Combine(Application.dataPath, "..", "Packages", "com.rpgmmo.shared-gamelogic", "GoldenVectors"));
        static string Read(string file) => File.ReadAllText(Path.Combine(VectorDir, file));
        static float F(string hex) => BitConverter.Int32BitsToSingle(unchecked((int)Convert.ToUInt32(hex.Substring(2), 16)));
        static string Hex(float v) => "0x" + unchecked((uint)BitConverter.SingleToInt32Bits(v)).ToString("X8");
        static void BitEqual(string expectedHex, float actual, string because)
        {
            if (BitConverter.SingleToInt32Bits(F(expectedHex)) != BitConverter.SingleToInt32Bits(actual))
                Assert.Fail($"{because}: expected {expectedHex} ({F(expectedHex)}), got {Hex(actual)} ({actual})");
        }

        public static IEnumerable Vec2Names() { foreach (var c in JsonUtility.FromJson<Vec2File>(Read("vec2.json")).cases) yield return c.name; }
        public static IEnumerable MovementNames() { foreach (var c in JsonUtility.FromJson<MovementFile>(Read("movement.json")).cases) yield return c.name; }
        public static IEnumerable CombatNames() { foreach (var c in JsonUtility.FromJson<CombatFile>(Read("combat.json")).cases) yield return c.name; }
        public static IEnumerable ValidationNames() { foreach (var c in JsonUtility.FromJson<ValidationFile>(Read("validation.json")).cases) yield return c.name; }

        [TestCaseSource(nameof(Vec2Names))]
        public void Vec2Vector(string name)
        {
            var c = Array.Find(JsonUtility.FromJson<Vec2File>(Read("vec2.json")).cases, v => v.name == name);
            var a = new Vec2(F(c.ax), F(c.ay));
            var b = new Vec2(F(c.bx), F(c.by));
            Vec2 n = a.Normalized;
            BitEqual(c.expectedSqrMagnitudeA, a.SqrMagnitude, name + ".sqrMagnitude");
            BitEqual(c.expectedMagnitudeA, a.Magnitude, name + ".magnitude");
            BitEqual(c.expectedNormalizedX, n.X, name + ".normalized.x");
            BitEqual(c.expectedNormalizedY, n.Y, name + ".normalized.y");
            BitEqual(c.expectedDistanceSq, Vec2.DistanceSq(a, b), name + ".distanceSq");
            BitEqual(c.expectedDistance, Vec2.Distance(a, b), name + ".distance");
        }

        [TestCaseSource(nameof(MovementNames))]
        public void Movement(string name)
        {
            var c = Array.Find(JsonUtility.FromJson<MovementFile>(Read("movement.json")).cases, v => v.name == name);
            var entity = new EntityState
            {
                Id = "e", Type = "player", Position = new Vec2(F(c.posX), F(c.posY)), Speed = F(c.speed),
                Dead = c.dead, Hp = c.dead ? 0 : 100, MaxHp = 100,
            };
            var bounds = new MapBounds(F(c.minX), F(c.minY), F(c.maxX), F(c.maxY));
            MoveResult result = MovementSystem.TryMove(entity, F(c.moveX), F(c.moveY), F(c.dt), bounds, out Vec2 pos);
            Assert.AreEqual(c.expectedResult, result.ToString());
            BitEqual(c.expectedX, pos.X, c.name + ".x");
            BitEqual(c.expectedY, pos.Y, c.name + ".y");
        }

        [TestCaseSource(nameof(CombatNames))]
        public void Combat(string name)
        {
            var c = Array.Find(JsonUtility.FromJson<CombatFile>(Read("combat.json")).cases, v => v.name == name);
            switch (c.kind)
            {
                case "damage":
                {
                    var attacker = Entity("a", 0f, 0f, attack: c.attackerAttack);
                    var defender = Entity("b", 1f, 0f, defense: c.defenderDefense);
                    Assert.AreEqual(c.expectedDamage, CombatLogic.CalculateDamage(attacker, defender));
                    break;
                }
                case "death":
                {
                    var e = Entity("a", 0f, 0f);
                    e.Hp = c.hp;
                    e.Dead = c.alreadyDead;
                    bool died = CombatLogic.HandleDeath(ref e);
                    Assert.AreEqual(c.expectedDied, died);
                    Assert.AreEqual(c.expectedHp, e.Hp);
                    Assert.AreEqual(c.expectedDead, e.Dead);
                    break;
                }
                case "simultaneous_kill":
                {
                    var attacker = Entity("a", 0f, 0f, attack: c.attackerAttack, defense: c.attackerDefense);
                    attacker.Hp = c.attackerHp;
                    var target = Entity("b", 1f, 0f, attack: c.targetAttack, defense: c.defenderDefense);
                    target.Hp = c.targetHp;
                    int dmgToTarget = CombatLogic.CalculateDamage(attacker, target);
                    target.Hp -= dmgToTarget;
                    CombatLogic.HandleDeath(ref target);
                    int dmgToAttacker = CombatLogic.CalculateDamage(target, attacker);
                    attacker.Hp -= dmgToAttacker;
                    CombatLogic.HandleDeath(ref attacker);
                    Assert.AreEqual(c.expectedAttackerHp, attacker.Hp);
                    Assert.AreEqual(c.expectedTargetHp, target.Hp);
                    Assert.AreEqual(c.expectedAttackerDead, attacker.Dead);
                    Assert.AreEqual(c.expectedTargetDead, target.Dead);
                    break;
                }
                case "validate_attack":
                {
                    var attacker = Entity("a", F(c.attackerX), F(c.attackerY));
                    attacker.CooldownUntilTick = (ulong)c.cooldownUntilTick;
                    var target = Entity("b", F(c.targetX), F(c.targetY));
                    target.Dead = c.targetDead;
                    string err = CombatLogic.ValidateAttack(attacker, target, (ulong)c.currentTick);
                    Assert.AreEqual(c.expectedValid, err == null);
                    Assert.AreEqual(c.expectedErrorPrefix ?? "", Prefix(err));
                    break;
                }
                default:
                    throw new InvalidDataException($"unknown combat vector kind '{c.kind}' in {c.name}");
            }
        }

        [TestCaseSource(nameof(ValidationNames))]
        public void Validation(string name)
        {
            var c = Array.Find(JsonUtility.FromJson<ValidationFile>(Read("validation.json")).cases, v => v.name == name);
            var entity = Entity("a", F(c.attackerX), F(c.attackerY));
            entity.Dead = c.dead;
            entity.CooldownUntilTick = (ulong)c.cooldownUntilTick;
            var target = Entity("b", F(c.targetX), F(c.targetY));
            target.Dead = c.targetDead;
            bool present = c.targetPresent;
            var input = new InputData(1, F(c.moveX), F(c.moveY), string.IsNullOrEmpty(c.attackTargetId) ? null : c.attackTargetId);
            string err = ValidationLogic.ValidateInput(entity, input, id => present && id == "b" ? target : (EntityState?)null, (ulong)c.currentTick);
            Assert.AreEqual(c.expectedValid, err == null);
            Assert.AreEqual(c.expectedErrorPrefix ?? "", Prefix(err));
        }

        [Test]
        public void VectorFilesLoadWithCases()
        {
            Assert.Greater(JsonUtility.FromJson<Vec2File>(Read("vec2.json")).cases.Length, 0);
            Assert.Greater(JsonUtility.FromJson<MovementFile>(Read("movement.json")).cases.Length, 0);
            Assert.Greater(JsonUtility.FromJson<CombatFile>(Read("combat.json")).cases.Length, 0);
            Assert.Greater(JsonUtility.FromJson<ValidationFile>(Read("validation.json")).cases.Length, 0);
        }

        static EntityState Entity(string id, float x, float y, int attack = 10, int defense = 0) => new EntityState
        {
            Id = id, Type = "player", Position = new Vec2(x, y), Hp = 100, MaxHp = 100, Attack = attack, Defense = defense, Speed = 5f,
        };

        static string Prefix(string error)
        {
            if (error == null) return "";
            if (error.StartsWith("target out of range", StringComparison.Ordinal)) return "target out of range";
            if (error.StartsWith("invalid move direction", StringComparison.Ordinal)) return "invalid move direction";
            return error;
        }
    }
}
```

## Limits

- Covers the four planar vector files only (vec2, movement, combat, validation). The 3D, AOI and snapshot-merger vectors were not replayed in Unity.
- The test is a port written for this check, not the Netcode `ClientExecutedGoldenVectorTests`; the Netcode repo was not touched and its tests were not run.
- Clean project, not the Unity client project; one run per leg.
- The scratch merge SHA is not reproducible outside the scratch clone.
