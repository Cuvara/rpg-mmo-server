using System.Text.RegularExpressions;
using GameServer.Tests.Contract;
using Shared.GameLogic.Components;
using Shared.GameLogic.Content;
using Shared.GameLogic.EngineHooks;
using Shared.GameLogic.Gameplay;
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

    [Fact]
    public void ContentHooks_ValidateCustomFields_DefaultAcceptsEverythingAndAppendsNothing()
    {
        // ADR-36 decision 4: the default body accepts every table and appends no error.
        var errors = new List<string> { "previous" };

        Assert.True(ContentHooks.ValidateCustomFields(CustomFieldTable.Empty, errors));
        Assert.Equal(new[] { "previous" }, errors);

        // A table with fields is accepted as well.
        var schema = CustomJsonValue.Object(new[]
        {
            new KeyValuePair<string, CustomJsonValue>("schemaVersion", CustomJsonValue.Number("1")),
            new KeyValuePair<string, CustomJsonValue>("fields", CustomJsonValue.Array(new[]
            {
                CustomJsonValue.Object(new[]
                {
                    new KeyValuePair<string, CustomJsonValue>("target", CustomJsonValue.String("item")),
                    new KeyValuePair<string, CustomJsonValue>("name", CustomJsonValue.String("rarity_tier")),
                    new KeyValuePair<string, CustomJsonValue>("type", CustomJsonValue.String("int")),
                }),
            })),
        });
        var schemaErrors = new List<CustomFieldError>();
        Assert.True(CustomFieldTable.TryCreate(schema, Array.Empty<CustomFieldEntry>(), CustomFieldTargets.All, schemaErrors, out var table));
        Assert.Empty(schemaErrors);
        Assert.True(ContentHooks.ValidateCustomFields(table, errors));
        Assert.Equal(new[] { "previous" }, errors);
    }

    [Fact]
    public void ContentHooks_ValidateCustomFields_DefaultAllocatesNothing()
    {
        var errors = new List<string>();
        var table = CustomFieldTable.Empty;
        long sink = 0;

        // One warm-up pass compiles the path before the counter starts.
        if (ContentHooks.ValidateCustomFields(table, errors)) sink++;

        long before = GC.GetAllocatedBytesForCurrentThread();
        for (int i = 0; i < 1000; i++)
            if (ContentHooks.ValidateCustomFields(table, errors)) sink++;
        long after = GC.GetAllocatedBytesForCurrentThread();

        Assert.Equal(1001L, sink);
        Assert.Equal(0L, after - before);
        Assert.Empty(errors);
    }

    // ── CommandHooks (ADR-36) ───────────────────────────────────────────────────

    [Theory]
    [InlineData(0u)]
    [InlineData(1u)]
    [InlineData(999u)]
    [InlineData(1000u)]
    [InlineData(1500u)]
    [InlineData(1999u)]
    [InlineData(2000u)]
    [InlineData(uint.MaxValue)]
    public void CommandHooks_Defaults_RegisterNothing(uint opcode)
    {
        Assert.False(CommandHooks.IsRegistered(opcode));
        Assert.Equal(0, CommandHooks.RateClass(opcode));
    }

    [Theory]
    [InlineData(-1)]
    [InlineData(0)]
    [InlineData(7)]
    [InlineData(8)]
    public void CommandHooks_RateLimit_DefaultIsBurst5Refill120(int rateClass)
    {
        CommandHooks.RateLimit(rateClass, out int burst, out int refillPerMinute);

        Assert.Equal(5, burst);
        Assert.Equal(120, refillPerMinute);
    }

    [Theory]
    [InlineData(0u)]
    [InlineData(1000u)]
    [InlineData(1999u)]
    [InlineData(2000u)]
    public void CommandHooks_Handle_DefaultAnswersUnknownOpcodeAndWritesNothing(uint opcode)
    {
        var response = new byte[16];
        var pushBuffer = new byte[64];
        var state = new byte[8];
        state[3] = 9;
        var context = new CommandContext("u", "c", 3, true, new Vec3(1f, 2f, 3f), ContentDatabase.Empty, state);
        var reply = new CommandReply(response, pushBuffer, 4);

        var outcome = CommandHooks.Handle(opcode, new byte[] { 1, 2, 3 }, in context, ref reply);

        Assert.False(outcome.IsOk);
        Assert.Equal(GameplayErrors.UnknownOpcode, outcome.Error);
        Assert.Equal("unknown_opcode", outcome.Error);
        Assert.Equal(0, reply.ResponseLength);
        Assert.Equal(0, reply.PushCount);
        Assert.All(response, b => Assert.Equal(0, b));
        Assert.All(pushBuffer, b => Assert.Equal(0, b));
        Assert.Equal(9, state[3]);
    }

    [Fact]
    public void CommandHooks_DefaultPaths_AllocateNothing()
    {
        var response = new byte[64];
        var pushBuffer = new byte[256];
        var state = new byte[16];
        var payload = new byte[] { 1, 2, 3, 4 };
        var content = ContentDatabase.Empty;
        long sink = 0;

        // One warm-up pass compiles every path before the counter starts.
        sink += RunDefaultPaths(response, pushBuffer, state, payload, content);

        long before = GC.GetAllocatedBytesForCurrentThread();
        for (int i = 0; i < 1000; i++)
            sink += RunDefaultPaths(response, pushBuffer, state, payload, content);
        long after = GC.GetAllocatedBytesForCurrentThread();

        Assert.True(sink != 0);
        Assert.Equal(0L, after - before);
    }

    private static long RunDefaultPaths(
        byte[] response, byte[] pushBuffer, byte[] state, byte[] payload, ContentDatabase content)
    {
        long sum = 0;
        for (uint opcode = GameplayOpcodes.FirstCustomerRequest; opcode <= GameplayOpcodes.FirstCustomerRequest + 8; opcode++)
        {
            if (CommandHooks.IsRegistered(opcode)) sum += 1000;
            sum += CommandHooks.RateClass(opcode);
        }

        CommandHooks.RateLimit(0, out int burst, out int refill);
        sum += burst + refill;

        var context = new CommandContext("user", "char", 3, true, new Vec3(1f, 2f, 3f), content, state);
        var reply = new CommandReply(response, pushBuffer, 4);
        var outcome = CommandHooks.Handle(1000, payload, in context, ref reply);
        sum += outcome.IsOk ? 0 : outcome.Error.Length;
        sum += CommandOutcome.Ok.Error.Length + (CommandOutcome.Ok.IsOk ? 1 : 0);

        // The reply paths: refused push, accepted push, read back.
        if (reply.TryAddPush(100, payload)) sum += 1000000;
        if (reply.TryAddPush(2000, payload)) sum++;
        if (reply.TryGetPush(0, out uint pushOpcode, out ReadOnlySpan<byte> pushPayload))
            sum += pushOpcode + pushPayload.Length;
        reply.ResponseLength = 2;
        sum += reply.ResponseLength + reply.PushCount;
        return sum;
    }

    // ── Customer opcode ranges (ADR-36 decision 1) ──────────────────────────────

    [Fact]
    public void GameplayOpcodes_CustomerRangeConstants_AreTheFrozenNumbers()
    {
        Assert.Equal(99u, GameplayOpcodes.LastRequest);
        Assert.Equal(999u, GameplayOpcodes.LastPush);
        Assert.Equal(1000u, GameplayOpcodes.FirstCustomerRequest);
        Assert.Equal(1999u, GameplayOpcodes.LastCustomerRequest);
        Assert.Equal(2000u, GameplayOpcodes.FirstCustomerPush);
        Assert.Equal(2999u, GameplayOpcodes.LastCustomerPush);
    }

    [Fact]
    public void GameplayOpcodes_ExistingNumbers_AreUnchanged()
    {
        Assert.Equal(0u, GameplayOpcodes.None);
        Assert.Equal(1u, GameplayOpcodes.Inventory);
        Assert.Equal(2u, GameplayOpcodes.Pickup);
        Assert.Equal(3u, GameplayOpcodes.Equip);
        Assert.Equal(4u, GameplayOpcodes.Unequip);
        Assert.Equal(5u, GameplayOpcodes.UseItem);
        Assert.Equal(6u, GameplayOpcodes.ShopList);
        Assert.Equal(7u, GameplayOpcodes.Buy);
        Assert.Equal(8u, GameplayOpcodes.Sell);
        Assert.Equal(100u, GameplayOpcodes.InventoryChanged);
        Assert.Equal(101u, GameplayOpcodes.ResourcesChanged);
        Assert.Equal(102u, GameplayOpcodes.CatalogVersionChanged);
        Assert.Equal(100u, GameplayOpcodes.FirstPush);
    }

    [Theory]
    //   opcode, customer request, customer push, known request, known push
    [InlineData(0u, false, false, false, false)]
    [InlineData(1u, false, false, true, false)]
    [InlineData(8u, false, false, true, false)]
    [InlineData(99u, false, false, false, false)]
    [InlineData(100u, false, false, false, true)]
    [InlineData(102u, false, false, false, true)]
    [InlineData(999u, false, false, false, false)]
    [InlineData(1000u, true, false, false, false)]
    [InlineData(1999u, true, false, false, false)]
    [InlineData(2000u, false, true, false, false)]
    [InlineData(2999u, false, true, false, false)]
    [InlineData(3000u, false, false, false, false)]
    [InlineData(uint.MaxValue, false, false, false, false)]
    public void GameplayOpcodes_Predicates_AtTheBoundaries(
        uint opcode, bool customerRequest, bool customerPush, bool knownRequest, bool knownPush)
    {
        Assert.Equal(customerRequest, GameplayOpcodes.IsCustomerRequest(opcode));
        Assert.Equal(customerPush, GameplayOpcodes.IsCustomerPush(opcode));
        Assert.Equal(knownRequest, GameplayOpcodes.IsKnownRequest(opcode));
        Assert.Equal(knownPush, GameplayOpcodes.IsKnownPush(opcode));
    }

    // ── CommandOutcome ──────────────────────────────────────────────────────────

    [Fact]
    public void CommandOutcome_Ok_HasNoError()
    {
        var ok = CommandOutcome.Ok;

        Assert.True(ok.IsOk);
        Assert.Equal(string.Empty, ok.Error);
        Assert.True(default(CommandOutcome).IsOk);
    }

    [Fact]
    public void CommandOutcome_Fail_CarriesTheCode()
    {
        var fail = CommandOutcome.Fail("not_found");

        Assert.False(fail.IsOk);
        Assert.Equal("not_found", fail.Error);
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    public void CommandOutcome_Fail_WithNoCode_IsStillAFailure(string? code)
    {
        var fail = CommandOutcome.Fail(code!);

        Assert.False(fail.IsOk);
        Assert.Equal(string.Empty, fail.Error);
    }

    // ── CommandContext ──────────────────────────────────────────────────────────

    [Fact]
    public void CommandContext_ExposesWhatTheEngineGave()
    {
        var state = new byte[4];
        var context = new CommandContext("user_1", "char_1", 3, true, new Vec3(1f, 2f, 3f), ContentDatabase.Empty, state);

        Assert.Equal("user_1", context.UserId);
        Assert.Equal("char_1", context.CharacterId);
        Assert.Equal(3u, context.ProtocolVersion);
        Assert.True(context.HasPosition);
        Assert.Equal(new Vec3(1f, 2f, 3f), context.Position);
        Assert.Same(ContentDatabase.Empty, context.Content);
        context.SessionState[2] = 7;
        Assert.Equal(7, state[2]);
        Assert.Equal(4, context.SessionState.Length);
    }

    // ── CommandReply ────────────────────────────────────────────────────────────

    [Fact]
    public void CommandReply_ResponseLength_StartsAtZeroAndIsSettable()
    {
        var response = new byte[8];
        var reply = new CommandReply(response, new byte[32], 2);

        Assert.Equal(8, reply.Response.Length);
        Assert.Equal(0, reply.ResponseLength);
        reply.Response[0] = 5;
        reply.ResponseLength = 1;
        Assert.Equal(1, reply.ResponseLength);
        Assert.Equal(5, response[0]);
    }

    [Theory]
    [InlineData(0u, false)]
    [InlineData(1u, false)]
    [InlineData(100u, false)]
    [InlineData(101u, false)]
    [InlineData(999u, false)]
    [InlineData(1000u, false)]
    [InlineData(1999u, false)]
    [InlineData(2000u, true)]
    [InlineData(2500u, true)]
    [InlineData(2999u, true)]
    [InlineData(3000u, false)]
    [InlineData(uint.MaxValue, false)]
    public void CommandReply_TryAddPush_AcceptsOnlyTheCustomerPushRange(uint opcode, bool accepted)
    {
        var reply = new CommandReply(new byte[4], new byte[64], 4);

        Assert.Equal(accepted, reply.TryAddPush(opcode, new byte[] { 1, 2 }));
        Assert.Equal(accepted ? 1 : 0, reply.PushCount);
    }

    [Fact]
    public void CommandReply_PushRoundTrip_KeepsOrderOpcodeAndPayload()
    {
        var reply = new CommandReply(new byte[4], new byte[128], 4);
        var first = new byte[] { 1, 2, 3 };
        var second = Array.Empty<byte>();
        var third = new byte[] { 255, 0, 128, 7, 9 };

        Assert.True(reply.TryAddPush(2000, first));
        Assert.True(reply.TryAddPush(2999, second));
        Assert.True(reply.TryAddPush(2001, third));

        Assert.Equal(3, reply.PushCount);
        Assert.True(reply.TryGetPush(0, out uint op0, out var p0));
        Assert.Equal(2000u, op0);
        Assert.True(first.AsSpan().SequenceEqual(p0));
        Assert.True(reply.TryGetPush(1, out uint op1, out var p1));
        Assert.Equal(2999u, op1);
        Assert.Equal(0, p1.Length);
        Assert.True(reply.TryGetPush(2, out uint op2, out var p2));
        Assert.Equal(2001u, op2);
        Assert.True(third.AsSpan().SequenceEqual(p2));
    }

    [Theory]
    [InlineData(-1)]
    [InlineData(1)]
    [InlineData(int.MaxValue)]
    [InlineData(int.MinValue)]
    public void CommandReply_TryGetPush_RefusesAnIndexOutsideTheCount(int index)
    {
        var reply = new CommandReply(new byte[4], new byte[64], 4);
        Assert.True(reply.TryAddPush(2000, new byte[] { 1 }));

        Assert.False(reply.TryGetPush(index, out uint opcode, out var payload));
        Assert.Equal(0u, opcode);
        Assert.Equal(0, payload.Length);
    }

    [Fact]
    public void CommandReply_TryAddPush_RefusesPastTheCountCap()
    {
        var reply = new CommandReply(new byte[4], new byte[256], 2);

        Assert.True(reply.TryAddPush(2000, new byte[] { 1 }));
        Assert.True(reply.TryAddPush(2001, new byte[] { 2 }));
        Assert.False(reply.TryAddPush(2002, new byte[] { 3 }));
        Assert.Equal(2, reply.PushCount);
    }

    [Theory]
    [InlineData(0)]
    [InlineData(-3)]
    public void CommandReply_TryAddPush_RefusesWhenTheCountCapIsNotPositive(int maxPushes)
    {
        var reply = new CommandReply(new byte[4], new byte[256], maxPushes);

        Assert.False(reply.TryAddPush(2000, new byte[] { 1 }));
        Assert.Equal(0, reply.PushCount);
    }

    [Fact]
    public void CommandReply_TryAddPush_RefusesPayloadThatDoesNotFitTheBuffer()
    {
        // One slot: a 12-byte header table, then 10 payload bytes.
        var reply = new CommandReply(new byte[4], new byte[22], 1);

        Assert.False(reply.TryAddPush(2000, new byte[11]));
        Assert.Equal(0, reply.PushCount);
        Assert.True(reply.TryAddPush(2000, new byte[10]));
        Assert.Equal(1, reply.PushCount);
    }

    [Fact]
    public void CommandReply_TryAddPush_RefusesWhenTheBufferIsSpentByEarlierPushes()
    {
        var reply = new CommandReply(new byte[4], new byte[12 * 3 + 6], 3);

        Assert.True(reply.TryAddPush(2000, new byte[4]));
        Assert.False(reply.TryAddPush(2001, new byte[3]));   // 2 bytes left
        Assert.True(reply.TryAddPush(2001, new byte[2]));
        Assert.False(reply.TryAddPush(2002, new byte[1]));   // none left
        Assert.True(reply.TryAddPush(2002, ReadOnlySpan<byte>.Empty));
        Assert.Equal(3, reply.PushCount);
    }

    [Fact]
    public void CommandReply_ABufferSmallerThanOneHeader_AcceptsNoPush()
    {
        var reply = new CommandReply(new byte[4], new byte[11], 4);

        Assert.False(reply.TryAddPush(2000, ReadOnlySpan<byte>.Empty));
        Assert.Equal(0, reply.PushCount);
    }

    [Fact]
    public void CommandReply_DefaultValue_AcceptsNothing()
    {
        var reply = default(CommandReply);

        Assert.Equal(0, reply.Response.Length);
        Assert.False(reply.TryAddPush(2000, ReadOnlySpan<byte>.Empty));
        Assert.False(reply.TryGetPush(0, out _, out _));
        Assert.Equal(0, reply.PushCount);
    }

    // ── No hook member is a const ───────────────────────────────────────────────

    private static readonly string[] HookFiles =
    {
        "CombatHooks.cs", "StatusHooks.cs", "TuningHooks.cs", "ContentHooks.cs", "CommandHooks.cs",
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
    public void EngineHooks_HaveTheFiveHookFiles()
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
