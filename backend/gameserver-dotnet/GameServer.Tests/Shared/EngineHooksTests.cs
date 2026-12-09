using System.Text.RegularExpressions;
using GameServer.Tests.Contract;
using Shared.GameLogic.Content;
using Shared.GameLogic.EngineHooks;
using Shared.GameLogic.World;

namespace GameServer.Tests.Shared;

/// <summary>
/// The engine hooks (<c>Shared.GameLogic/EngineHooks/</c>) delegate one-to-one to the rule
/// members. Every test here compares a hook with the rule member it delegates to over
/// representative inputs, so a hook body that drifts from the rule fails. Inputs are reused
/// from <see cref="CombatLogicTests"/>, <see cref="AbilityLogicTests"/>,
/// <see cref="StatusLogicTests"/>, <see cref="HitboxHistoryTests"/> and the content,
/// catalog, vendor, level and map-geometry validation tests. Floats compare bit for bit.
/// </summary>
public class EngineHooksTests
{
    private static void AssertBits(float expected, float actual) =>
        Assert.Equal(BitConverter.SingleToInt32Bits(expected), BitConverter.SingleToInt32Bits(actual));

    // ── CombatHooks ─────────────────────────────────────────────────────────────

    [Theory]
    [InlineData(10, 5)]
    [InlineData(5, 10)]
    [InlineData(10, 0)]
    [InlineData(1, 100)]
    [InlineData(100, 0)]
    [InlineData(10, 9)]
    [InlineData(10, 10)]
    [InlineData(0, 0)]
    [InlineData(1, 9999)]
    public void CombatHooks_CalculateDamage_EqualsRule(int atk, int def)
    {
        var attacker = new EntityState { Attack = atk };
        var defender = new EntityState { Defense = def };

        Assert.Equal(
            CombatLogic.CalculateDamage(in attacker, in defender),
            CombatHooks.CalculateDamage(in attacker, in defender));
    }

    [Theory]
    [InlineData(10, 5, 5)]
    [InlineData(5, 3, 20)]
    [InlineData(1, 0, 0)]
    [InlineData(0, 0, 1)]
    [InlineData(2, 50, 3)]
    [InlineData(1, 9999, 1)]
    [InlineData(10, 5, -4)]
    public void CombatHooks_CalculateEffectDamage_EqualsRule(int casterAttack, int targetDefense, int power)
    {
        var caster = new EntityState { Attack = casterAttack };
        var target = new EntityState { Defense = targetDefense };
        var effect = EffectSpec.Damage(power);

        Assert.Equal(
            AbilityLogic.CalculateEffectDamage(in caster, in effect, in target),
            CombatHooks.CalculateEffectDamage(in caster, in effect, in target));
    }

    [Theory]
    [InlineData(40, 100, 10)]   // heals less than missing
    [InlineData(40, 100, 60)]   // exactly the missing health
    [InlineData(40, 100, 500)]  // clamped to missing
    [InlineData(100, 100, 10)]  // nothing missing
    [InlineData(120, 100, 10)]  // over max
    [InlineData(40, 100, 0)]    // zero power
    [InlineData(40, 100, -5)]   // negative power
    public void CombatHooks_CalculateEffectHeal_EqualsRule(int hp, int maxHp, int power)
    {
        var target = new EntityState { Hp = hp, MaxHp = maxHp };
        var effect = EffectSpec.Heal(power);

        Assert.Equal(
            AbilityLogic.CalculateEffectHeal(in effect, in target),
            CombatHooks.CalculateEffectHeal(in effect, in target));
    }

    [Theory]
    [InlineData(-5, 40, 100)]
    [InlineData(0, 40, 100)]
    [InlineData(10, 40, 100)]
    [InlineData(60, 40, 100)]
    [InlineData(500, 40, 100)]
    [InlineData(10, 100, 100)]
    [InlineData(10, 120, 100)]
    public void CombatHooks_ClampHeal_EqualsRule(int amount, int hp, int maxHp)
    {
        var target = new EntityState { Hp = hp, MaxHp = maxHp };

        Assert.Equal(AbilityLogic.ClampHeal(amount, in target), CombatHooks.ClampHeal(amount, in target));
    }

    public static IEnumerable<object[]> ClampRewindCases()
    {
        // current, render, alpha, rate, maxMs - the HitboxHistoryTests inputs first.
        yield return new object[] { 1000ul, 998ul, 0.25f, 15, 200 };            // unclamped, alpha kept
        yield return new object[] { 1000ul, 900ul, 0.25f, 15, 200 };            // clamped, alpha dropped
        yield return new object[] { 1000ul, 1000ul, 0.5f, 15, 200 };            // current tick
        yield return new object[] { 1000ul, 999ul, float.NaN, 15, 200 };        // NaN alpha
        yield return new object[] { 1000ul, 999ul, 3f, 15, 200 };               // alpha >= 1
        yield return new object[] { 1000ul, 999ul, 1f, 15, 200 };               // alpha == 1
        yield return new object[] { 1000ul, 999ul, -0.5f, 15, 200 };            // negative alpha
        yield return new object[] { 1000ul, 999ul, 0f, 15, 200 };               // zero alpha
        yield return new object[] { 1000ul, 999ul, float.PositiveInfinity, 15, 200 };
        yield return new object[] { 5000ul, 4900ul, 0.5f, 60, 200 };
        yield return new object[] { 2ul, 1ul, 0.75f, 15, 200 };
        yield return new object[] { 1000ul, 990ul, 0.5f, 0, 200 };              // no rate: no rewind
        yield return new object[] { 1000ul, 0ul, 0.5f, 15, 200 };               // render tick 0
        yield return new object[] { 1000ul, 1001ul, 0.5f, 15, 200 };            // render tick in the future
        yield return new object[] { 1000ul, 997ul, 0.5f, 15, 200 };             // exactly at the cap
        yield return new object[] { 1000ul, 990ul, 0.5f, 15, -50 };             // negative cap
        yield return new object[] { 1000ul, 990ul, 0.5f, 30, 0 };               // zero cap
    }

    [Theory]
    [MemberData(nameof(ClampRewindCases))]
    public void CombatHooks_ClampRewind_EqualsRule(
        ulong currentTick, ulong renderTick, float renderAlpha, int tickRate, int maxRewindMs)
    {
        HitboxHistory.ClampRewind(currentTick, renderTick, renderAlpha, tickRate, maxRewindMs,
            out ulong expectedTick, out float expectedAlpha);
        CombatHooks.ClampRewind(currentTick, renderTick, renderAlpha, tickRate, maxRewindMs,
            out ulong tick, out float alpha);

        Assert.Equal(expectedTick, tick);
        AssertBits(expectedAlpha, alpha);
    }

    [Fact]
    public void CombatHooks_MaxRewindMs_EqualsRule() =>
        Assert.Equal(HitboxHistory.MaxRewindMs, CombatHooks.MaxRewindMs);

    // ── StatusHooks ─────────────────────────────────────────────────────────────

    private static StatusDefinition Status(
        uint id, StatModifier[]? modifiers = null, CrowdControl cc = CrowdControl.None, int slow = 0) =>
        new(id, "status_" + id, 0, 1, default, modifiers ?? Array.Empty<StatModifier>(), cc, slow);

    public static IEnumerable<object[]> StatusSets()
    {
        // 0: no statuses. Every Effective* is the identity.
        yield return new object[] { new StatusSet() };

        // 1: stat modifiers on every target, plus one content stat.
        var modified = new StatusSet();
        modified.Apply(Status(1, new[]
        {
            StatModifier.For(StatModifierTarget.Attack, 5, 100),
            StatModifier.For(StatModifierTarget.Defense, 3, -200),
            StatModifier.For(StatModifierTarget.MaxHp, 40, 250),
            StatModifier.For(StatModifierTarget.Speed, 0, 200),
            StatModifier.ForStat(9, -50, 0),
            StatModifier.ForStat(7, 4, 500),
        }), 0, null);
        yield return new object[] { modified };

        // 2: a slow and a speed modifier together.
        var slowed = new StatusSet();
        slowed.Apply(Status(1, cc: CrowdControl.Slow, slow: 300), 0, null);
        slowed.Apply(Status(2, cc: CrowdControl.Slow, slow: 500), 0, null);
        slowed.Apply(Status(3, new[] { StatModifier.For(StatModifierTarget.Speed, 0, 200) }), 0, null);
        yield return new object[] { slowed };

        // 3: modifiers that floor the result (attack floors at 0, max HP never reaches 0).
        var floored = new StatusSet();
        floored.Apply(Status(1, new[]
        {
            StatModifier.For(StatModifierTarget.Attack, -50, 0),
            StatModifier.For(StatModifierTarget.MaxHp, 0, -1000),
            StatModifier.For(StatModifierTarget.Defense, 0, -1000),
            StatModifier.ForStat(9, -50, 0),
        }), 0, null);
        yield return new object[] { floored };
    }

    [Theory]
    [MemberData(nameof(StatusSets))]
    public void StatusHooks_EffectiveStats_EqualRule(StatusSet set)
    {
        foreach (int baseValue in new[] { 0, 1, 10, 100, 1000 })
        {
            Assert.Equal(set.EffectiveAttack(baseValue), StatusHooks.EffectiveAttack(set, baseValue));
            Assert.Equal(set.EffectiveDefense(baseValue), StatusHooks.EffectiveDefense(set, baseValue));
            Assert.Equal(set.EffectiveMaxHp(baseValue), StatusHooks.EffectiveMaxHp(set, baseValue));
            foreach (uint statId in new[] { 0u, 7u, 8u, 9u })
                Assert.Equal(set.EffectiveStat(statId, baseValue), StatusHooks.EffectiveStat(set, statId, baseValue));
        }

        foreach (float baseSpeed in new[] { 0f, 1f, 5f, 5.123457f, 7.77f })
            AssertBits(set.EffectiveSpeed(baseSpeed), StatusHooks.EffectiveSpeed(set, baseSpeed));
    }

    [Fact]
    public void StatusHooks_EffectiveStats_ModifiersChangeTheResult()
    {
        // Guards the inputs above: a modified set must differ from the base, otherwise the
        // equality test would pass for a hook that returned its base argument.
        var set = (StatusSet)StatusSets().ElementAt(1)[0];

        Assert.NotEqual(100, StatusHooks.EffectiveAttack(set, 100));
        Assert.NotEqual(100, StatusHooks.EffectiveDefense(set, 100));
        Assert.NotEqual(100, StatusHooks.EffectiveMaxHp(set, 100));
        Assert.NotEqual(100, StatusHooks.EffectiveStat(set, 9, 100));
        Assert.NotEqual(BitConverter.SingleToInt32Bits(5f), BitConverter.SingleToInt32Bits(StatusHooks.EffectiveSpeed(set, 5f)));
    }

    [Fact]
    public void StatusHooks_DefaultCapacity_EqualsRule() =>
        Assert.Equal(StatusSet.DefaultCapacity, StatusHooks.DefaultCapacity);

    // ── TuningHooks ─────────────────────────────────────────────────────────────

    [Fact]
    public void TuningHooks_AttackRange_EqualsRule() =>
        AssertBits(GameConstants.AttackRange, TuningHooks.AttackRange);

    [Fact]
    public void TuningHooks_InputDeadzoneSq_EqualsRule() =>
        AssertBits(GameConstants.InputDeadzoneSq, TuningHooks.InputDeadzoneSq);

    [Theory]
    [InlineData(-5)]
    [InlineData(0)]
    [InlineData(1)]
    [InlineData(10)]
    [InlineData(15)]
    [InlineData(20)]
    [InlineData(30)]
    [InlineData(60)]
    public void TuningHooks_TickDerivedValues_EqualRule(int tickRate)
    {
        Assert.Equal(GameConstants.AttackCooldownTicks(tickRate), TuningHooks.AttackCooldownTicks(tickRate));
        Assert.Equal(GameConstants.MaxBankedMovementTicks(tickRate), TuningHooks.MaxBankedMovementTicks(tickRate));
    }

    // ── ContentHooks ────────────────────────────────────────────────────────────

    [Theory]
    [InlineData("")]
    [InlineData(null)]
    [InlineData("valid_id_01")]
    [InlineData("0")]
    [InlineData("UpperCase")]
    [InlineData("has space")]
    [InlineData("has-dash")]
    [InlineData("has.dot")]
    [InlineData("café")]
    [InlineData("abcdefghijklmnopqrstuvwxyz_abcdefghijklmnopqrstuvwxyz_abcdefghijk")]
    public void ContentHooks_IsValidId_EqualsRule(string? id) =>
        Assert.Equal(ContentValidation.IsValidId(id!), ContentHooks.IsValidId(id!));

    private static AbilityDefinition Ability(uint id, EffectSpec[] effects) =>
        new(id, "ability " + id, AbilityDelivery.Self, effects, 10f, 0f, cooldownTicks: 5, default);

    private static ContentDatabase Database(params AbilityDefinition[] abilities) =>
        new(Array.Empty<ItemDefinition>(), abilities, Array.Empty<StatDefinition>(), Array.Empty<StatusDefinition>(), "test");

    [Fact]
    public void ContentHooks_Validate_ValidDatabase_EqualsRule()
    {
        var db = Database(Ability(1, new[] { EffectSpec.Damage(5) }));
        var ruleErrors = new List<string> { "previous" };
        var hookErrors = new List<string> { "previous" };

        bool expected = ContentValidation.Validate(db, ruleErrors);
        bool actual = ContentHooks.Validate(db, hookErrors);

        Assert.True(expected);
        Assert.Equal(expected, actual);
        Assert.Equal(ruleErrors, hookErrors);

        Assert.True(ContentHooks.Validate(ContentDatabase.Empty, new List<string>()));
    }

    [Fact]
    public void ContentHooks_Validate_InvalidDatabase_EqualsRule()
    {
        var tooMany = Enumerable.Repeat(EffectSpec.Damage(1), ContentValidation.MaxAbilityEffects + 1).ToArray();
        var db = Database(Ability(6, tooMany), Ability(7, new[] { EffectSpec.Heal(1) }));
        var ruleErrors = new List<string> { "previous" };
        var hookErrors = new List<string> { "previous" };

        bool expected = ContentValidation.Validate(db, ruleErrors);
        bool actual = ContentHooks.Validate(db, hookErrors);

        Assert.False(expected);
        Assert.NotEmpty(ruleErrors.Skip(1));
        Assert.Equal(expected, actual);
        Assert.Equal(ruleErrors, hookErrors);
    }

    private static LocalizedText Text(string value = "Name") =>
        new(new Dictionary<string, string> { ["en"] = value });

    private static EconomyCatalog Catalog(string schema = EconomyCatalog.SchemaV1, string currencyId = "gold") =>
        new(schema, "en", new[] { new CurrencyDefinition(currencyId, Text(), CurrencyHolder.Account, CurrencyKind.Soft) });

    [Fact]
    public void ContentHooks_ValidateCatalog_ValidCatalog_EqualsRule()
    {
        var catalog = Catalog();
        var ruleErrors = new List<string> { "previous" };
        var hookErrors = new List<string> { "previous" };

        bool expected = ContentValidation.ValidateCatalog(catalog, ruleErrors);
        bool actual = ContentHooks.ValidateCatalog(catalog, hookErrors);

        Assert.True(expected, string.Join("; ", ruleErrors));
        Assert.Equal(expected, actual);
        Assert.Equal(ruleErrors, hookErrors);
    }

    [Theory]
    [InlineData("other", "gold")]            // invalid schema
    [InlineData(EconomyCatalog.SchemaV1, "Gold")]       // invalid id: case
    [InlineData("other", "gold-coin")]       // both
    public void ContentHooks_ValidateCatalog_InvalidCatalog_EqualsRule(string schema, string currencyId)
    {
        var catalog = Catalog(schema, currencyId);
        var ruleErrors = new List<string> { "previous" };
        var hookErrors = new List<string> { "previous" };

        bool expected = ContentValidation.ValidateCatalog(catalog, ruleErrors);
        bool actual = ContentHooks.ValidateCatalog(catalog, hookErrors);

        Assert.False(expected);
        Assert.NotEmpty(ruleErrors.Skip(1));
        Assert.Equal(expected, actual);
        Assert.Equal(ruleErrors, hookErrors);
    }

    [Fact]
    public void ContentHooks_ValidateVendorPoints_ValidPoints_EqualsRule()
    {
        var points = new[]
        {
            new VendorPoint("town_shop", "not_yet_published", 1, -2, 3),
            new VendorPoint("camp_shop", "not_yet_published", float.MinValue, 0, float.MaxValue),
            new VendorPoint(new string('p', 64), new string('v', 64), 0, 0, 0),
        };
        var ruleErrors = new List<string> { "an earlier validation error" };
        var hookErrors = new List<string> { "an earlier validation error" };

        bool expected = ContentValidation.ValidateVendorPoints(points, ruleErrors);
        bool actual = ContentHooks.ValidateVendorPoints(points, hookErrors);

        Assert.True(expected);
        Assert.Equal(expected, actual);
        Assert.Equal(ruleErrors, hookErrors);
        Assert.True(ContentHooks.ValidateVendorPoints(Array.Empty<VendorPoint>(), new List<string>()));
    }

    [Fact]
    public void ContentHooks_ValidateVendorPoints_InvalidPoints_EqualsRule()
    {
        var points = new[]
        {
            new VendorPoint("same", "vendor", 0, 0, 0),
            new VendorPoint("same", "BAD", float.NaN, float.PositiveInfinity, float.NegativeInfinity),
        };
        var ruleErrors = new List<string> { "preexisting" };
        var hookErrors = new List<string> { "preexisting" };

        bool expected = ContentValidation.ValidateVendorPoints(points, ruleErrors);
        bool actual = ContentHooks.ValidateVendorPoints(points, hookErrors);

        Assert.False(expected);
        Assert.Equal(6, ruleErrors.Count);
        Assert.Equal(expected, actual);
        Assert.Equal(ruleErrors, hookErrors);
    }

    [Theory]
    [InlineData(long.MinValue)]
    [InlineData(-1L)]
    [InlineData(0L)]
    [InlineData(99L)]
    [InlineData(100L)]
    [InlineData(249L)]
    [InlineData(250L)]
    [InlineData(499L)]
    [InlineData(500L)]
    [InlineData(long.MaxValue)]
    public void ContentHooks_LevelFor_EqualsRule(long experience)
    {
        var curve = new LevelCurve("experience", new long[] { 0, 100, 250, 500 });
        var flat = new LevelCurve("experience", new long[] { 0, 100, 100, long.MaxValue });
        var empty = new LevelCurve("experience", Array.Empty<long>());

        foreach (var c in new LevelCurve?[] { curve, flat, empty, null })
            Assert.Equal(EconomyLevels.LevelFor(c, experience, 17), ContentHooks.LevelFor(c, experience, 17));
    }

    private static readonly MapBounds Bounds = MapBounds.FromSize(100f, 100f);

    public static IEnumerable<object[]> MapGeometries()
    {
        yield return new object[] { "map_01", MapGeometry.Flat(Bounds) };

        yield return new object[]
        {
            "map_01",
            new MapGeometry(Bounds, null,
                new[] { new StaticBox(0f, 0f, 0f, 1f, 1f, 1f) },
                new[] { new SpawnPoint("default", Vec3.Zero) },
                new[] { new Portal("p", new Vec3(5f, 5f, 0f), 1f, 2f, "map_02", "default") }),
        };

        yield return new object[]
        {
            "broken",
            new MapGeometry(
                new MapBounds(0f, 0f, 0f, 10f),
                new HeightField(0f, 0f, 0f, 1, 3, new[] { 0f, float.NaN }),
                new[] { new StaticBox(0f, 0f, 0f, 1f, 1f, 0f), new StaticBox(float.NaN, 0f, 0f, 1f, 1f, 1f) },
                new[] { new SpawnPoint("a", Vec3.Zero), new SpawnPoint("a", Vec3.Zero), new SpawnPoint("", new Vec3(50f, 0f, 0f)) },
                new[] { new Portal("p", Vec3.Zero, 0f, -1f, "", " ") }),
        };
    }

    [Theory]
    [MemberData(nameof(MapGeometries))]
    public void ContentHooks_ValidateMapGeometry_EqualsRule(string mapId, MapGeometry geometry)
    {
        var ruleErrors = new List<string> { "previous" };
        var hookErrors = new List<string> { "previous" };

        bool expected = MapGeometryValidation.Validate(mapId, geometry, ruleErrors);
        bool actual = ContentHooks.ValidateMapGeometry(mapId, geometry, hookErrors);

        Assert.Equal(expected, actual);
        Assert.Equal(ruleErrors, hookErrors);
        Assert.Equal(mapId != "broken", expected); // the cases above hold one invalid map
    }

    // ── No hook member is a const ───────────────────────────────────────────────

    private static readonly string[] HookFiles =
    {
        "CombatHooks.cs", "StatusHooks.cs", "TuningHooks.cs", "ContentHooks.cs",
    };

    private static string HooksDirectory =>
        Path.Combine(ContractPaths.ModuleRoot, "Shared.GameLogic", "EngineHooks");

    private static readonly Regex BlockComment = new(@"/\*.*?\*/", RegexOptions.Singleline);
    private static readonly Regex LineComment = new(@"//[^\r\n]*");
    private static readonly Regex ConstToken = new(@"\bconst\b");

    /// <summary>Lines of <paramref name="source"/> that carry the token <c>const</c>, comments stripped.</summary>
    private static List<string> ConstLines(string source)
    {
        string code = LineComment.Replace(BlockComment.Replace(source, " "), string.Empty);
        return code.Split('\n').Where(line => ConstToken.IsMatch(line)).Select(line => line.Trim()).ToList();
    }

    [Fact]
    public void EngineHooks_HaveTheFourHookFiles()
    {
        Assert.True(Directory.Exists(HooksDirectory), "missing " + HooksDirectory);
        var names = Directory.GetFiles(HooksDirectory, "*.cs", SearchOption.AllDirectories)
            .Select(Path.GetFileName).ToHashSet();
        foreach (string file in HookFiles)
            Assert.Contains(file, names);
    }

    [Fact]
    public void EngineHooks_DeclareNoConst()
    {
        // A const is inlined into the caller at compile time, so a customer-replaced hook
        // body would never reach it. Hook values must be static properties or methods.
        var offenders = new List<string>();
        foreach (string path in Directory.GetFiles(HooksDirectory, "*.cs", SearchOption.AllDirectories))
            foreach (string line in ConstLines(File.ReadAllText(path)))
                offenders.Add(Path.GetFileName(path) + ": " + line);

        Assert.Empty(offenders);
    }

    [Fact]
    public void ConstScan_FindsConstAndIgnoresCommentsAndLongerWords()
    {
        // Proves the scan can fail: it must see a real const and must not see the others.
        Assert.Single(ConstLines("public static class X { public const int A = 1; }"));
        Assert.Single(ConstLines("public static class X {\n    private const float B = 1f;\n}"));
        Assert.Empty(ConstLines("// public const int A = 1;"));
        Assert.Empty(ConstLines("/* const */ int a;"));
        Assert.Empty(ConstLines("/// <summary>a const value</summary>"));
        Assert.Empty(ConstLines("/*\n const int a;\n*/"));
        Assert.Empty(ConstLines("int constant = 1; int Reconstruct() => 0;"));
    }
}
