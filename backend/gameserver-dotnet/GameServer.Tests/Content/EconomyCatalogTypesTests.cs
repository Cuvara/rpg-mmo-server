using Shared.GameLogic.Content;

namespace GameServer.Tests.Content;

public sealed class EconomyCatalogTypesTests
{
    private static LocalizedText Text(string value = "Name", string locale = "en") =>
        new(new Dictionary<string, string> { [locale] = value });

    private static ResourceEntry[] Gold(long amount = 1) => [new("gold", amount)];

    private static AssetRef Asset(string url = "https://cdn.example/icon.png", string? hash = null,
        int width = 1, int height = 4096) => new(url, hash ?? new string('a', 64), width, height);

    private static CurrencyDefinition Currency(string id = "gold", LocalizedText? name = null,
        CurrencyHolder holder = CurrencyHolder.Account, CurrencyKind kind = CurrencyKind.Soft,
        long cap = 0, AssetRef? icon = null, LocalizedText? description = null) =>
        new(id, name ?? Text(), holder, kind, cap, icon, description: description);

    private static ItemDefinition Item(string id = "potion", LocalizedText? name = null,
        LocalizedText? description = null, ItemSlot slot = ItemSlot.None, ItemRarity rarity = ItemRarity.Common,
        int stackMax = 1, int attack = 0, int defense = 0, int levelRequirement = 0,
        IEnumerable<ResourceEntry>? sellValue = null, AssetRef? icon = null, string? visualKey = null,
        ItemUseEffect? effect = null) =>
        new(id, name ?? Text(), slot, rarity, stackMax, attack, defense, levelRequirement,
            defaultLocale: "en", description: description, sellValue: sellValue, icon: icon, visualKey: visualKey, useEffect: effect);

    private sealed class Fixture
    {
        public string Schema = EconomyCatalog.SchemaV1;
        public string Locale = "en";
        public List<CurrencyDefinition> Currencies =
        [
            Currency(),
            Currency("experience", holder: CurrencyHolder.Character, kind: CurrencyKind.Progression)
        ];
        public List<ItemDefinition> Items = [Item()];
        public List<RewardTableDefinition> Rewards = [new("default", ["*"], Gold(10))];
        public List<LootTableDefinition> Loot = [new("mob", "mob", 0, [new("potion", 1, 1, 1)])];
        public List<OfferDefinition> Offers = [new("buy_potion", Text(), Gold(), [new("potion", 1)])];
        public List<VendorDefinition> Vendors = [new("vendor", Text(), ["buy_potion"])];
        public LevelCurve? Curve = new("experience", [0, 1, 1]);
        public List<BundleDefinition> Bundles =
            [new("bundle", Text(), new Dictionary<string, string> { ["fake"] = "potion" }, Gold())];

        public EconomyCatalog Build() => new(Schema, Locale, Currencies, Items, Rewards, Loot, Vendors, Offers, Curve, Bundles);
    }

    private static readonly (string Name, string Reason, Action<Fixture> Change)[] InvalidCases =
    [
        ("schema", "invalid_schema", f => f.Schema = "other"),
        ("locale absent", "invalid_locale", f => f.Locale = ""),
        ("locale blank", "invalid_locale", f => f.Locale = " "),
        ("id absent", "invalid_id", f => f.Currencies[0] = Currency(id: "")),
        ("id case", "invalid_id", f => f.Currencies[0] = Currency(id: "Gold")),
        ("id punctuation", "invalid_id", f => f.Currencies[0] = Currency(id: "gold-coin")),
        ("id length", "invalid_id", f => f.Currencies[0] = Currency(id: new string('a', 65))),
        ("currency duplicate", "duplicate_id", f => f.Currencies.Add(f.Currencies[0])),
        ("item duplicate", "duplicate_id", f => f.Items.Add(f.Items[0])),
        ("resource duplicate", "duplicate_id", f => f.Items[0] = Item(id: "gold")),
        ("reward duplicate", "duplicate_id", f => f.Rewards.Add(f.Rewards[0])),
        ("loot duplicate", "duplicate_id", f => f.Loot.Add(f.Loot[0])),
        ("offer duplicate", "duplicate_id", f => f.Offers.Add(f.Offers[0])),
        ("vendor duplicate", "duplicate_id", f => f.Vendors.Add(f.Vendors[0])),
        ("bundle duplicate", "duplicate_id", f => f.Bundles.Add(f.Bundles[0])),
        ("currency name locale", "missing_default_locale", f => f.Currencies[0] = Currency(name: Text(locale: "vi"))),
        ("currency name blank", "missing_default_locale", f => f.Currencies[0] = Currency(name: Text(" "))),
        ("currency description", "missing_default_locale", f => f.Currencies[0] = Currency(description: Text(locale: "vi"))),
        ("item name", "missing_default_locale", f => f.Items[0] = Item(name: Text(locale: "vi"))),
        ("item description", "missing_default_locale", f => f.Items[0] = Item(description: Text(locale: "vi"))),
        ("offer name", "missing_default_locale", f => f.Offers[0] = new("buy_potion", Text(locale: "vi"), [], Gold())),
        ("vendor name", "missing_default_locale", f => f.Vendors[0] = new("vendor", Text(locale: "vi"), [])),
        ("bundle name", "missing_default_locale", f => f.Bundles[0] = new("bundle", Text(locale: "vi"), new Dictionary<string, string> { ["fake"] = "potion" }, Gold())),
        ("holder", "invalid_holder", f => f.Currencies[0] = Currency(holder: (CurrencyHolder)99)),
        ("kind", "invalid_kind", f => f.Currencies[0] = Currency(kind: (CurrencyKind)99)),
        ("cap", "invalid_cap", f => f.Currencies[0] = Currency(cap: -1)),
        ("asset scheme", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(url: "ftp://cdn.example/a"))),
        ("asset host", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(url: "https://"))),
        ("asset malformed", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(url: "://%"))),
        ("asset hash short", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(hash: "abc"))),
        ("asset hash uppercase", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(hash: new string('A', 64)))),
        ("asset hash nonhex", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(hash: new string('g', 64)))),
        ("asset width low", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(width: 0))),
        ("asset width high", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(width: 4097))),
        ("asset height low", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(height: 0))),
        ("asset height high", "invalid_asset_ref", f => f.Items[0] = Item(icon: Asset(height: 4097))),
        ("currency asset", "invalid_asset_ref", f => f.Currencies[0] = Currency(icon: Asset(width: 0))),
        ("visual empty", "invalid_visual_key", f => f.Items[0] = Item(visualKey: "")),
        ("visual character", "invalid_visual_key", f => f.Items[0] = Item(visualKey: "drop/potion?")),
        ("visual length", "invalid_visual_key", f => f.Items[0] = Item(visualKey: new string('a', 257))),
        ("visual unicode", "invalid_visual_key", f => f.Items[0] = Item(visualKey: "drop/\u00e9")),
        ("stack zero", "invalid_stack_max", f => f.Items[0] = Item(stackMax: 0)),
        ("stack negative", "invalid_stack_max", f => f.Items[0] = Item(stackMax: -1)),
        ("effect type", "invalid_use_effect", f => f.Items[0] = Item(effect: new((ItemUseEffectType)99))),
        ("effect missing entries", "invalid_use_effect", f => f.Items[0] = Item(effect: new(ItemUseEffectType.GrantChangeset))),
        ("effect NaN", "invalid_use_effect", f => f.Items[0] = Item(effect: new(ItemUseEffectType.Heal, new Dictionary<string, object> { ["amount"] = double.NaN }))),
        ("effect infinity", "invalid_use_effect", f => f.Items[0] = Item(effect: new(ItemUseEffectType.Heal, new Dictionary<string, object> { ["amount"] = double.PositiveInfinity }))),
        ("loot reference", "unresolved_reference", f => f.Loot[0] = new("mob", "mob", 0, [new("missing", 1, 1, 1)])),
        ("loot currency", "unresolved_reference", f => f.Loot[0] = new("mob", "mob", 0, [new("gold", 1, 1, 1)])),
        ("loot chance low", "invalid_loot_entry", f => f.Loot[0] = new("mob", "mob", 0, [new("potion", 0, 1, 1)])),
        ("loot chance high", "invalid_loot_entry", f => f.Loot[0] = new("mob", "mob", 0, [new("potion", 1001, 1, 1)])),
        ("loot minimum", "invalid_loot_entry", f => f.Loot[0] = new("mob", "mob", 0, [new("potion", 1, 0, 1)])),
        ("loot maximum", "invalid_loot_entry", f => f.Loot[0] = new("mob", "mob", 0, [new("potion", 1, 2, 1)])),
        ("vendor reference", "unresolved_reference", f => f.Vendors[0] = new("vendor", Text(), ["missing"])),
        ("curve missing resource", "invalid_level_curve", f => f.Curve = new("missing", [0])),
        ("curve wrong holder", "invalid_level_curve", f => f.Currencies[1] = Currency("experience", kind: CurrencyKind.Progression)),
        ("curve wrong kind", "invalid_level_curve", f => f.Currencies[1] = Currency("experience", holder: CurrencyHolder.Character)),
        ("curve empty", "invalid_level_curve", f => f.Curve = new("experience", [])),
        ("curve start", "invalid_level_curve", f => f.Curve = new("experience", [1])),
        ("curve descending", "invalid_level_curve", f => f.Curve = new("experience", [0, 2, 1])),
        ("mobs empty", "invalid_mob_type", f => f.Rewards[0] = new("default", [], Gold())),
        ("mob blank", "invalid_mob_type", f => f.Rewards[0] = new("default", [" "], Gold())),
        ("mob duplicate", "duplicate_mob_type", f => f.Rewards.Add(new("second", ["*"], Gold()))),
        ("mob duplicate within table", "duplicate_mob_type", f => f.Rewards[0] = new("default", ["wolf", "wolf"], Gold())),
        ("products empty", "invalid_product", f => f.Bundles[0] = new("bundle", Text(), new Dictionary<string, string>(), Gold())),
        ("product store", "invalid_product", f => f.Bundles[0] = new("bundle", Text(), new Dictionary<string, string> { ["unknown"] = "potion" }, Gold())),
        ("product blank", "invalid_product", f => f.Bundles[0] = new("bundle", Text(), new Dictionary<string, string> { ["fake"] = " " }, Gold())),
        ("product duplicate", "invalid_product", f => f.Bundles.Add(new("second", Text(), f.Bundles[0].Products, Gold()))),
        ("item slot", "slot", f => f.Items[0] = Item(slot: (ItemSlot)99)),
        ("item rarity", "rarity", f => f.Items[0] = Item(rarity: (ItemRarity)99)),
        ("item equipment stack", "Equipment must not stack", f => f.Items[0] = Item(slot: ItemSlot.Weapon, stackMax: 2)),
        ("item attack", "negative stats", f => f.Items[0] = Item(attack: -1)),
        ("item defense", "negative stats", f => f.Items[0] = Item(defense: -1)),
        ("item level", "levelRequirement", f => f.Items[0] = Item(levelRequirement: -1)),
        ("item name length", "name is 129", f => f.Items[0] = Item(name: Text(new string('x', 129))))
    ];

    public static IEnumerable<object[]> InvalidCatalogs => InvalidCases.Select(c => new object[] { c.Name, c.Reason });

    [Theory]
    [MemberData(nameof(InvalidCatalogs))]
    public void Validation_ReportsEveryRule(string name, string reason)
    {
        var fixture = new Fixture();
        InvalidCases.Single(c => c.Name == name).Change(fixture);
        var errors = new List<string>();
        Assert.False(ContentValidation.ValidateCatalog(fixture.Build(), errors));
        Assert.Contains(errors, e => e.Contains(reason, StringComparison.Ordinal));
    }

    private static readonly (string Name, string Path, bool Required, bool Signed, Action<Fixture, ResourceEntry[]> Set)[] Locations =
    [
        ("sell", "items[0].sell_value", false, false, (f, e) => f.Items[0] = Item(sellValue: e)),
        ("reward", "reward_tables[0].entries", true, false, (f, e) => f.Rewards[0] = new("default", ["*"], e)),
        ("cost", "offers[0].cost", false, false, (f, e) => f.Offers[0] = new("buy_potion", Text(), e, Gold())),
        ("give", "offers[0].give", true, false, (f, e) => f.Offers[0] = new("buy_potion", Text(), Gold(), e)),
        ("bundle", "bundles[0].give", true, false, (f, e) => f.Bundles[0] = new("bundle", Text(), f.Bundles[0].Products, e)),
        ("effect", "items[0].use_effect.params.entries", false, true, (f, e) => f.Items[0] = Item(effect: new(ItemUseEffectType.GrantChangeset, entries: e)))
    ];

    private static readonly (string Name, ResourceEntry[] Entries, string Reason, string Suffix)[] EntryCases =
    [
        ("reference", [new("missing", 1)], "unresolved_reference", "[0].resource_id=missing"),
        ("zero", Gold(0), "invalid_delta", "[0].delta"),
        ("positive bound", Gold(ContentValidation.MaxCatalogDelta + 1), "invalid_delta", "[0].delta"),
        ("negative bound", Gold(-ContentValidation.MaxCatalogDelta - 1), "invalid_delta", "[0].delta"),
        ("minimum long", Gold(long.MinValue), "invalid_delta", "[0].delta"),
        ("maximum long", Gold(long.MaxValue), "invalid_delta", "[0].delta"),
        ("duplicate", [new("gold", 1), new("gold", 2)], "duplicate_resource", "[1].resource_id"),
        ("too many", Enumerable.Range(0, 65).Select(_ => new ResourceEntry("gold", 1)).ToArray(), "invalid_field", "")
    ];

    public static IEnumerable<object[]> ChangesetCases =>
        Locations.SelectMany(l => EntryCases.Select(c => new object[] { l.Name, c.Name }));

    [Theory]
    [MemberData(nameof(ChangesetCases))]
    public void Validation_ChangesetRulesUseExactNakamaPaths(string locationName, string caseName)
    {
        var location = Locations.Single(l => l.Name == locationName);
        var testCase = EntryCases.Single(c => c.Name == caseName);
        var fixture = new Fixture();
        location.Set(fixture, testCase.Entries);
        var errors = new List<string>();
        Assert.False(ContentValidation.ValidateCatalog(fixture.Build(), errors));
        Assert.Contains(testCase.Reason + ": " + location.Path + testCase.Suffix, errors);
    }

    [Theory]
    [InlineData("sell")]
    [InlineData("reward")]
    [InlineData("cost")]
    [InlineData("give")]
    [InlineData("bundle")]
    [InlineData("effect")]
    public void Validation_ChangesetEmptyAndNegativeRules(string locationName)
    {
        var location = Locations.Single(l => l.Name == locationName);
        foreach (bool empty in new[] { true, false })
        {
            var fixture = new Fixture();
            location.Set(fixture, empty ? [] : Gold(-1));
            var errors = new List<string>();
            bool expected = empty ? !location.Required : location.Signed;
            Assert.Equal(expected, ContentValidation.ValidateCatalog(fixture.Build(), errors));
            if (!expected) Assert.Contains((empty ? "invalid_field: " + location.Path : "invalid_delta: " + location.Path + "[0].delta"), errors);
        }
    }

    [Fact]
    public void ValidCatalog_AcceptsDeprecatedReferencesFlatCurveAndBoundaryValues()
    {
        var fixture = new Fixture();
        fixture.Items[0] = new("potion", Text(), ItemSlot.None, ItemRarity.Common, 1, 0, 0, 0,
            defaultLocale: "en", icon: Asset(), visualKey: new string('a', 256), deprecated: true,
            useEffect: new(ItemUseEffectType.GrantChangeset, entries: Gold(-ContentValidation.MaxCatalogDelta)));
        fixture.Currencies[0] = new("gold", Text(), CurrencyHolder.Account, CurrencyKind.Soft, deprecated: true);
        fixture.Rewards[0] = new("default", ["*"], Gold(ContentValidation.MaxCatalogDelta));
        fixture.Loot[0] = new("mob", "mob", 0, [new("potion", 1000, 1, 1)]);
        var errors = new List<string>();
        Assert.True(ContentValidation.ValidateCatalog(fixture.Build(), errors), string.Join("; ", errors));
        Assert.Empty(errors);
    }

    [Theory]
    [InlineData("vi", "Thuoc")]
    [InlineData("fr", "Potion")]
    [InlineData("blank", "Potion")]
    public void LocalizedText_UsesRequestedLocaleThenDefault(string locale, string expected)
    {
        var text = new LocalizedText(new Dictionary<string, string> { ["en"] = "Potion", ["vi"] = "Thuoc", ["blank"] = " " });
        Assert.Equal(expected, text.Get(locale, "en"));
        Assert.Equal("", text.Get("missing", "missing"));
    }

    [Fact]
    public void ItemMetadata_RoundTripsAndKeepsLegacyConstructorBehavior()
    {
        var icon = Asset();
        var effect = new ItemUseEffect(ItemUseEffectType.Heal,
            new Dictionary<string, object> { ["amount"] = 1L, ["ratio"] = 0.5d, ["tag"] = "heal", ["enabled"] = true });
        var item = new ItemDefinition("potion", Text("Thuoc", "vi"), ItemSlot.None, ItemRarity.Common, 1, 0, 0, 0,
            defaultLocale: "vi", description: Text("Description", "vi"), sellValue: Gold(), icon: icon,
            visualKey: "drop/Potion_01.prefab", useEffect: effect, deprecated: true);
        Assert.Equal("Thuoc", item.Name);
        Assert.Equal("Thuoc", item.LocalizedName.Get("en", "vi"));
        Assert.Equal("Description", item.Description!.Get("vi", "vi"));
        Assert.Equal("https://cdn.example/icon.png", item.Icon!.Url);
        Assert.Equal(new string('a', 64), item.Icon.Sha256);
        Assert.Equal(1, item.Icon.Width);
        Assert.Equal(4096, item.Icon.Height);
        Assert.Equal("drop/Potion_01.prefab", item.VisualKey);
        Assert.Equal("gold", item.SellValue[0].ResourceId);
        Assert.Equal(1, item.SellValue[0].Delta);
        Assert.Same(effect, item.UseEffect);
        Assert.True(item.Deprecated);
        Assert.Equal(1L, item.UseEffect!.Params["amount"]);
        var legacy = new ItemDefinition("old", "Old item", ItemSlot.None, ItemRarity.Common, 1, 0, 0, 0);
        Assert.Equal("Old item", legacy.Name);
        Assert.Equal("Old item", legacy.LocalizedName.Get("en", "en"));
        Assert.Empty(legacy.SellValue);
        Assert.Null(legacy.Icon);
        Assert.Null(legacy.VisualKey);
        Assert.Null(legacy.UseEffect);
        Assert.False(legacy.Deprecated);
        Assert.Throws<ArgumentNullException>(() => new ItemDefinition("old", null!, ItemSlot.None, ItemRarity.Common, 1, 0, 0, 0));
    }

    [Theory]
    [InlineData("wolf", "wolf_reward")]
    [InlineData("unknown", "default")]
    [InlineData("*", "default")]
    public void RewardTableFor_PrefersExactMatchOverEarlierWildcard(string mob, string expected)
    {
        var fixture = new Fixture();
        fixture.Rewards.Add(new("wolf_reward", ["wolf"], Gold()));
        Assert.Equal(expected, fixture.Build().RewardTableFor(mob)!.Id);
        Assert.Null(new EconomyCatalog(EconomyCatalog.SchemaV1, "en").RewardTableFor(mob));
    }

    [Fact]
    public void CatalogAndNestedCollections_CopyInputsAndRefuseMutation()
    {
        var translations = new Dictionary<string, string> { ["en"] = "Name" };
        var text = new LocalizedText(translations);
        var entries = Gold();
        var mobTypes = new[] { "*" };
        var rewards = new[] { new RewardTableDefinition("default", mobTypes, entries) };
        var products = new Dictionary<string, string> { ["fake"] = "product" };
        var parameters = new Dictionary<string, object> { ["amount"] = 1L };
        var effect = new ItemUseEffect(ItemUseEffectType.GrantChangeset, parameters, entries);
        var bundle = new BundleDefinition("bundle", text, products, entries);
        var fixture = new Fixture();
        fixture.Rewards = rewards.ToList();
        var catalog = fixture.Build();
        translations["en"] = "Changed";
        entries[0] = new("missing", 99);
        mobTypes[0] = "changed";
        products["fake"] = "changed";
        parameters["amount"] = 99L;
        fixture.Currencies.Clear();
        fixture.Rewards.Clear();
        Assert.Equal("Name", text.Get("en", "en"));
        Assert.Equal("gold", rewards[0].Entries[0].ResourceId);
        Assert.Equal("*", rewards[0].MobTypes[0]);
        Assert.Equal("product", bundle.Products["fake"]);
        Assert.Equal(1L, effect.Params["amount"]);
        Assert.Equal("gold", effect.Entries![0].ResourceId);
        Assert.True(catalog.TryGetCurrency("gold", out var gold));
        Assert.Equal(CurrencyHolder.Account, gold.Holder);
        Assert.True(catalog.TryGetItem("potion", out _));
        Assert.True(catalog.TryGetOffer("buy_potion", out _));
        Assert.False(catalog.TryGetItem("missing", out _));
        Assert.False(catalog.TryGetCurrency("missing", out _));
        Assert.False(catalog.TryGetOffer("missing", out _));
        Assert.False(catalog.TryGetCurrency(null!, out _));
        Assert.False(catalog.TryGetItem(null!, out _));
        Assert.False(catalog.TryGetOffer(null!, out _));
        Assert.NotNull(catalog.RewardTableFor("anything"));
        Assert.Throws<NotSupportedException>(() => ((IDictionary<string, string>)text.Values).Add("fr", "Name"));
        Assert.Throws<NotSupportedException>(() => ((IList<CurrencyDefinition>)catalog.Currencies).Clear());
        Assert.Throws<NotSupportedException>(() => ((IDictionary<string, object>)effect.Params).Clear());
        Assert.Throws<ArgumentException>(() => new ItemUseEffect(ItemUseEffectType.Heal,
            new Dictionary<string, object> { ["mutable"] = new List<int>() }));
    }

    [Fact]
    public void Validation_AppendsAllFailuresWithoutClearingPriorErrors()
    {
        var fixture = new Fixture { Schema = "bad", Locale = " " };
        fixture.Currencies[0] = Currency(holder: (CurrencyHolder)99, kind: (CurrencyKind)99, cap: -1);
        var errors = new List<string> { "previous" };
        Assert.False(ContentValidation.ValidateCatalog(fixture.Build(), errors));
        Assert.Equal("previous", errors[0]);
        foreach (var reason in new[] { "invalid_schema", "invalid_locale", "invalid_holder", "invalid_kind", "invalid_cap" })
            Assert.Contains(errors, e => e.StartsWith(reason + ":", StringComparison.Ordinal));
        errors.Clear();
        errors.Add("previous");
        Assert.True(ContentValidation.ValidateCatalog(new Fixture().Build(), errors));
        Assert.Equal(new[] { "previous" }, errors);
    }
}
