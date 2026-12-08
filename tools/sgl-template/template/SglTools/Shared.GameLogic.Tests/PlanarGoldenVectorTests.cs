using Shared.GameLogic.Components;
using Shared.GameLogic.Systems;

namespace Shared.GameLogic.Tests;

/// <summary>
/// ADR-10 conformance gate for the planar vectors (vec2, movement, combat, validation).
/// Replays the committed fixtures through <c>Shared.GameLogic</c> and compares every
/// float bit-for-bit. These are intentionally dumb replays: they assert nothing the
/// fixtures do not say.
/// </summary>
public class PlanarGoldenVectorTests
{
    public static TheoryData<string> Vec2Names() => Names(GoldenVectors.Load<Vec2Case>("vec2.json"), c => c.name);
    public static TheoryData<string> MovementNames() => Names(GoldenVectors.Load<MovementCase>("movement.json"), c => c.name);
    public static TheoryData<string> CombatNames() => Names(GoldenVectors.Load<CombatCase>("combat.json"), c => c.name);
    public static TheoryData<string> ValidationNames() => Names(GoldenVectors.Load<ValidationCase>("validation.json"), c => c.name);

    internal static TheoryData<string> Names<T>(T[] cases, Func<T, string> name)
    {
        var data = new TheoryData<string>();
        foreach (T c in cases) data.Add(name(c));
        return data;
    }

    [Theory]
    [MemberData(nameof(Vec2Names))]
    public void Vector(string name)
    {
        Vec2Case c = Array.Find(GoldenVectors.Load<Vec2Case>("vec2.json"), v => v.name == name)!;

        var a = new Vec2(GoldenVectors.Float(c.ax), GoldenVectors.Float(c.ay));
        var b = new Vec2(GoldenVectors.Float(c.bx), GoldenVectors.Float(c.by));
        Vec2 n = a.Normalized;

        GoldenVectors.AssertBitEqual(c.expectedSqrMagnitudeA, a.SqrMagnitude, name + ".sqrMagnitude");
        GoldenVectors.AssertBitEqual(c.expectedMagnitudeA, a.Magnitude, name + ".magnitude");
        GoldenVectors.AssertBitEqual(c.expectedNormalizedX, n.X, name + ".normalized.x");
        GoldenVectors.AssertBitEqual(c.expectedNormalizedY, n.Y, name + ".normalized.y");
        GoldenVectors.AssertBitEqual(c.expectedDistanceSq, Vec2.DistanceSq(a, b), name + ".distanceSq");
        GoldenVectors.AssertBitEqual(c.expectedDistance, Vec2.Distance(a, b), name + ".distance");
    }

    [Theory]
    [MemberData(nameof(MovementNames))]
    public void Movement(string name)
    {
        MovementCase c = Array.Find(GoldenVectors.Load<MovementCase>("movement.json"), v => v.name == name)!;

        var entity = new EntityState
        {
            Id = "e",
            Type = "player",
            Position = new Vec2(GoldenVectors.Float(c.posX), GoldenVectors.Float(c.posY)),
            Speed = GoldenVectors.Float(c.speed),
            Dead = c.dead,
            Hp = c.dead ? 0 : 100,
            MaxHp = 100,
        };

        var bounds = new MapBounds(
            GoldenVectors.Float(c.minX), GoldenVectors.Float(c.minY),
            GoldenVectors.Float(c.maxX), GoldenVectors.Float(c.maxY));

        MoveResult result = MovementSystem.TryMove(
            entity,
            GoldenVectors.Float(c.moveX),
            GoldenVectors.Float(c.moveY),
            GoldenVectors.Float(c.dt),
            bounds,
            out Vec2 pos);

        Assert.Equal(c.expectedResult, result.ToString());
        GoldenVectors.AssertBitEqual(c.expectedX, pos.X, c.name + ".x");
        GoldenVectors.AssertBitEqual(c.expectedY, pos.Y, c.name + ".y");
    }

    [Theory]
    [MemberData(nameof(CombatNames))]
    public void Combat(string name)
    {
        CombatCase c = Array.Find(GoldenVectors.Load<CombatCase>("combat.json"), v => v.name == name)!;

        switch (c.kind)
        {
            case "damage":
            {
                var attacker = Entity("a", 0f, 0f, attack: c.attackerAttack);
                var defender = Entity("b", 1f, 0f, defense: c.defenderDefense);
                Assert.Equal(c.expectedDamage, CombatLogic.CalculateDamage(attacker, defender));
                break;
            }

            case "death":
            {
                var e = Entity("a", 0f, 0f);
                e.Hp = c.hp;
                e.Dead = c.alreadyDead;
                bool died = CombatLogic.HandleDeath(ref e);
                Assert.Equal(c.expectedDied, died);
                Assert.Equal(c.expectedHp, e.Hp);
                Assert.Equal(c.expectedDead, e.Dead);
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
                Assert.Equal(c.expectedAttackerHp, attacker.Hp);
                Assert.Equal(c.expectedTargetHp, target.Hp);
                Assert.Equal(c.expectedAttackerDead, attacker.Dead);
                Assert.Equal(c.expectedTargetDead, target.Dead);
                break;
            }

            case "validate_attack":
            {
                var attacker = Entity("a", GoldenVectors.Float(c.attackerX), GoldenVectors.Float(c.attackerY));
                attacker.CooldownUntilTick = (ulong)c.cooldownUntilTick;

                var target = Entity("b", GoldenVectors.Float(c.targetX), GoldenVectors.Float(c.targetY));
                target.Dead = c.targetDead;

                string? err = CombatLogic.ValidateAttack(attacker, target, (ulong)c.currentTick);
                Assert.Equal(c.expectedValid, err == null);
                Assert.Equal(c.expectedErrorPrefix, Prefix(err));
                break;
            }

            default:
                throw new InvalidDataException($"unknown combat vector kind '{c.kind}' in {c.name}");
        }
    }

    [Theory]
    [MemberData(nameof(ValidationNames))]
    public void Validation(string name)
    {
        ValidationCase c = Array.Find(GoldenVectors.Load<ValidationCase>("validation.json"), v => v.name == name)!;

        var entity = Entity("a", GoldenVectors.Float(c.attackerX), GoldenVectors.Float(c.attackerY));
        entity.Dead = c.dead;
        entity.CooldownUntilTick = (ulong)c.cooldownUntilTick;

        var target = Entity("b", GoldenVectors.Float(c.targetX), GoldenVectors.Float(c.targetY));
        target.Dead = c.targetDead;
        bool present = c.targetPresent;

        var input = new InputData(
            1,
            GoldenVectors.Float(c.moveX),
            GoldenVectors.Float(c.moveY),
            string.IsNullOrEmpty(c.attackTargetId) ? null : c.attackTargetId);

        string? err = ValidationLogic.ValidateInput(
            entity, input, id => present && id == "b" ? target : (EntityState?)null, (ulong)c.currentTick);

        Assert.Equal(c.expectedValid, err == null);
        Assert.Equal(c.expectedErrorPrefix, Prefix(err));
    }

    /// <summary>Every float in the movement fixtures is an 8-digit IEEE-754 bit pattern.</summary>
    [Fact]
    public void FloatsAreStoredAsBitPatterns()
    {
        foreach (var c in GoldenVectors.Load<MovementCase>("movement.json"))
        {
            foreach (string hex in new[] { c.posX, c.posY, c.moveX, c.moveY, c.speed, c.dt, c.minX, c.minY, c.maxX, c.maxY, c.expectedX, c.expectedY })
            {
                Assert.Matches("^0x[0-9A-F]{8}$", hex);
            }
        }
    }

    /// <summary>Hex encoding round-trips every float bit-for-bit, NaN included.</summary>
    [Theory]
    [InlineData(0f)]
    [InlineData(1f)]
    [InlineData(0.1f)]
    [InlineData(3.3333333f)]
    [InlineData(float.MaxValue)]
    [InlineData(float.Epsilon)]
    [InlineData(float.NaN)]
    [InlineData(float.PositiveInfinity)]
    [InlineData(float.NegativeInfinity)]
    public void HexRoundTripsExactly(float value)
    {
        Assert.Equal(
            BitConverter.SingleToInt32Bits(value),
            BitConverter.SingleToInt32Bits(GoldenVectors.Float(GoldenVectors.Hex(value))));
    }

    /// <summary>
    /// Negative zero survives the round trip and is distinguishable from +0. A decimal-text
    /// fixture would collapse the two; the sign bit is exactly the kind of difference these
    /// vectors exist to notice.
    /// </summary>
    [Fact]
    public void NegativeZeroIsDistinctFromPositiveZero()
    {
        Assert.NotEqual(GoldenVectors.Hex(0f), GoldenVectors.Hex(-0.0f));
        Assert.Equal(
            BitConverter.SingleToInt32Bits(-0.0f),
            BitConverter.SingleToInt32Bits(GoldenVectors.Float(GoldenVectors.Hex(-0.0f))));
    }

    private static EntityState Entity(string id, float x, float y, int attack = 10, int defense = 0) => new()
    {
        Id = id,
        Type = "player",
        Position = new Vec2(x, y),
        Hp = 100,
        MaxHp = 100,
        Attack = attack,
        Defense = defense,
        Speed = 5f,
    };

    /// <summary>
    /// Reduce an error message to its float-free leading part. Only the range error
    /// embeds formatted numbers; comparing those would test number formatting.
    /// </summary>
    private static string Prefix(string? error)
    {
        if (error == null) return "";
        if (error.StartsWith("target out of range", StringComparison.Ordinal)) return "target out of range";
        if (error.StartsWith("invalid move direction", StringComparison.Ordinal)) return "invalid move direction";
        return error;
    }
}
