using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;

namespace Shared.GameLogic.Content
{
    /// <summary>Immutable locale map. Missing or blank translations fall back to the catalog default.</summary>
    public sealed class LocalizedText
    {
        /// <summary>Copies the supplied translations using ordinal locale keys.</summary>
        public LocalizedText(IEnumerable<KeyValuePair<string, string>> values)
        {
            Values = CatalogCollections.Map(values);
        }

        /// <summary>Translations keyed by locale.</summary>
        public IReadOnlyDictionary<string, string> Values { get; }

        /// <summary>Returns the requested translation, its default, or an empty string.</summary>
        public string Get(string locale, string defaultLocale)
        {
            if (Values.TryGetValue(locale, out var value) && !string.IsNullOrWhiteSpace(value)) return value;
            return Values.TryGetValue(defaultLocale, out value) ? value : string.Empty;
        }
    }

    /// <summary>Immutable reference to a content-addressed 2D asset.</summary>
    public sealed class AssetRef
    {
        /// <summary>Creates an asset reference; catalog validation checks its bounds.</summary>
        public AssetRef(string url, string sha256, int width, int height)
        {
            Url = url ?? throw new ArgumentNullException(nameof(url));
            Sha256 = sha256 ?? throw new ArgumentNullException(nameof(sha256));
            Width = width;
            Height = height;
        }
        /// <summary>HTTP or HTTPS asset location.</summary>
        public string Url { get; }
        /// <summary>Lowercase hexadecimal SHA-256 of the bytes.</summary>
        public string Sha256 { get; }
        /// <summary>Width in pixels.</summary>
        public int Width { get; }
        /// <summary>Height in pixels.</summary>
        public int Height { get; }
    }

    /// <summary>The store responsible for a currency balance.</summary>
    public enum CurrencyHolder
    {
        /// <summary>Nakama account wallet.</summary>
        Account,
        /// <summary>Game-state character balance.</summary>
        Character
    }

    /// <summary>Currency classification used by catalog consumers.</summary>
    public enum CurrencyKind
    {
        /// <summary>Ordinary earned currency.</summary>
        Soft,
        /// <summary>Premium currency.</summary>
        Premium,
        /// <summary>Progression resource such as experience.</summary>
        Progression
    }

    /// <summary>Definition of a currency; balances live outside the catalog.</summary>
    public sealed class CurrencyDefinition
    {
        /// <summary>Creates a currency with optional presentation and cap metadata.</summary>
        public CurrencyDefinition(string id, LocalizedText name, CurrencyHolder holder, CurrencyKind kind,
            long cap = 0, AssetRef? icon = null, bool hudVisible = false, bool deprecated = false,
            LocalizedText? description = null)
        {
            Id = id ?? throw new ArgumentNullException(nameof(id));
            Name = name ?? throw new ArgumentNullException(nameof(name));
            Holder = holder;
            Kind = kind;
            Cap = cap;
            Icon = icon;
            HudVisible = hudVisible;
            Deprecated = deprecated;
            Description = description;
        }
        /// <summary>Stable resource identifier, shared with the item id namespace.</summary>
        public string Id { get; }
        /// <summary>Localized display name.</summary>
        public LocalizedText Name { get; }
        /// <summary>Optional localized description.</summary>
        public LocalizedText? Description { get; }
        /// <summary>Balance owner.</summary>
        public CurrencyHolder Holder { get; }
        /// <summary>Currency classification.</summary>
        public CurrencyKind Kind { get; }
        /// <summary>Maximum balance; zero means uncapped.</summary>
        public long Cap { get; }
        /// <summary>Optional 2D icon.</summary>
        public AssetRef? Icon { get; }
        /// <summary>Whether clients should show the balance in the HUD.</summary>
        public bool HudVisible { get; }
        /// <summary>Retained for existing holdings but hidden from authoring choices.</summary>
        public bool Deprecated { get; }
    }

    /// <summary>One resource amount in a changeset or catalog price.</summary>
    public sealed class ResourceEntry
    {
        /// <summary>Creates an entry; validation enforces the operation's sign rules.</summary>
        public ResourceEntry(string resourceId, long delta)
        {
            ResourceId = resourceId ?? throw new ArgumentNullException(nameof(resourceId));
            Delta = delta;
        }
        /// <summary>Currency or item identifier.</summary>
        public string ResourceId { get; }
        /// <summary>Signed change, or positive amount for a catalog price or reward.</summary>
        public long Delta { get; }
    }

    /// <summary>Fixed item-use effect list; adding a kind requires code on both runtimes.</summary>
    public enum ItemUseEffectType
    {
        /// <summary>Restore health.</summary>
        Heal,
        /// <summary>Apply a status.</summary>
        ApplyStatus,
        /// <summary>Apply the resolved resource entries.</summary>
        GrantChangeset
    }

    /// <summary>An item use effect with immutable primitive parameters and resolved entries.</summary>
    public sealed class ItemUseEffect
    {
        /// <summary>Copies primitive parameters. Null entries distinguish a missing changeset from an empty one.</summary>
        public ItemUseEffect(ItemUseEffectType type, IEnumerable<KeyValuePair<string, object>>? parameters = null,
            IEnumerable<ResourceEntry>? entries = null)
        {
            Type = type;
            var copy = CatalogCollections.Map(parameters);
            foreach (var pair in copy)
            {
                if (!(pair.Value is string || pair.Value is long || pair.Value is double || pair.Value is bool))
                    throw new ArgumentException("Effect parameters must be string, long, double or bool.", nameof(parameters));
            }
            Params = copy;
            Entries = entries == null ? null : CatalogCollections.List(entries);
        }
        /// <summary>Effect to execute.</summary>
        public ItemUseEffectType Type { get; }
        /// <summary>Primitive effect parameters; grant_changeset entries are held separately.</summary>
        public IReadOnlyDictionary<string, object> Params { get; }
        /// <summary>Resolved grant_changeset entries; null means absent.</summary>
        public IReadOnlyList<ResourceEntry>? Entries { get; }
    }

    /// <summary>Per-kill rewards for one or more mob types.</summary>
    public sealed class RewardTableDefinition
    {
        /// <summary>Copies mob selectors and positive reward entries.</summary>
        public RewardTableDefinition(string id, IEnumerable<string> mobTypes, IEnumerable<ResourceEntry> entries)
        {
            Id = id ?? throw new ArgumentNullException(nameof(id));
            MobTypes = CatalogCollections.List(mobTypes);
            Entries = CatalogCollections.List(entries);
        }
        /// <summary>Stable table identifier.</summary>
        public string Id { get; }
        /// <summary>Mob selectors; * is the fallback.</summary>
        public IReadOnlyList<string> MobTypes { get; }
        /// <summary>Amounts granted per kill.</summary>
        public IReadOnlyList<ResourceEntry> Entries { get; }
    }

    /// <summary>One independently rolled loot line.</summary>
    public sealed class LootEntryDefinition
    {
        /// <summary>Creates an item drop range and chance.</summary>
        public LootEntryDefinition(string itemId, long chancePermille, long min, long max)
        {
            ItemId = itemId ?? throw new ArgumentNullException(nameof(itemId));
            ChancePermille = chancePermille;
            Min = min;
            Max = max;
        }
        /// <summary>Referenced item.</summary>
        public string ItemId { get; }
        /// <summary>Chance from 1 to 1000.</summary>
        public long ChancePermille { get; }
        /// <summary>Minimum quantity.</summary>
        public long Min { get; }
        /// <summary>Maximum quantity.</summary>
        public long Max { get; }
    }

    /// <summary>Server-side loot rolls for an entity type.</summary>
    public sealed class LootTableDefinition
    {
        /// <summary>Copies the loot entries.</summary>
        public LootTableDefinition(string id, string entityType, long despawnTicks, IEnumerable<LootEntryDefinition> entries)
        {
            Id = id ?? throw new ArgumentNullException(nameof(id));
            EntityType = entityType ?? throw new ArgumentNullException(nameof(entityType));
            DespawnTicks = despawnTicks;
            Entries = CatalogCollections.List(entries);
        }
        /// <summary>Stable table identifier.</summary>
        public string Id { get; }
        /// <summary>Entity type whose loot is rolled.</summary>
        public string EntityType { get; }
        /// <summary>Drop lifetime in simulation ticks.</summary>
        public long DespawnTicks { get; }
        /// <summary>Independent loot lines.</summary>
        public IReadOnlyList<LootEntryDefinition> Entries { get; }
    }

    /// <summary>A named group of vendor offers.</summary>
    public sealed class VendorDefinition
    {
        /// <summary>Copies offer references.</summary>
        public VendorDefinition(string id, LocalizedText name, IEnumerable<string> offerIds)
        {
            Id = id ?? throw new ArgumentNullException(nameof(id));
            Name = name ?? throw new ArgumentNullException(nameof(name));
            OfferIds = CatalogCollections.List(offerIds);
        }
        /// <summary>Stable vendor identifier.</summary>
        public string Id { get; }
        /// <summary>Localized display name.</summary>
        public LocalizedText Name { get; }
        /// <summary>References into the catalog's offers.</summary>
        public IReadOnlyList<string> OfferIds { get; }
    }

    /// <summary>A trade expressed as positive amounts to take and give.</summary>
    public sealed class OfferDefinition
    {
        /// <summary>Copies the two changesets.</summary>
        public OfferDefinition(string id, LocalizedText name, IEnumerable<ResourceEntry> cost,
            IEnumerable<ResourceEntry> give, long levelRequirement = 0)
        {
            Id = id ?? throw new ArgumentNullException(nameof(id));
            Name = name ?? throw new ArgumentNullException(nameof(name));
            Cost = CatalogCollections.List(cost);
            Give = CatalogCollections.List(give);
            LevelRequirement = levelRequirement;
        }
        /// <summary>Stable offer identifier.</summary>
        public string Id { get; }
        /// <summary>Localized display name.</summary>
        public LocalizedText Name { get; }
        /// <summary>Positive amounts taken.</summary>
        public IReadOnlyList<ResourceEntry> Cost { get; }
        /// <summary>Positive amounts granted.</summary>
        public IReadOnlyList<ResourceEntry> Give { get; }
        /// <summary>Minimum level; zero means no requirement.</summary>
        public long LevelRequirement { get; }
    }

    /// <summary>Level thresholds for a character-held progression currency.</summary>
    public sealed class LevelCurve
    {
        /// <summary>Copies thresholds; element i is the experience required for level i+2.</summary>
        public LevelCurve(string resourceId, IEnumerable<long> thresholds)
        {
            ResourceId = resourceId ?? throw new ArgumentNullException(nameof(resourceId));
            Thresholds = CatalogCollections.List(thresholds);
        }
        /// <summary>Character-held progression currency.</summary>
        public string ResourceId { get; }
        /// <summary>Non-decreasing thresholds beginning at zero; each reached threshold raises the level by one.</summary>
        public IReadOnlyList<long> Thresholds { get; }

        /// <summary>One plus the number of thresholds at or below <paramref name="experience"/>.</summary>
        public int LevelFor(long experience)
        {
            int lower = 0;
            int upper = Thresholds.Count;
            while (lower < upper)
            {
                int middle = lower + (upper - lower) / 2;
                if (Thresholds[middle] <= experience) lower = middle + 1;
                else upper = middle;
            }

            return lower + 1;
        }
    }

    /// <summary>A store product mapping and its resource grant.</summary>
    public sealed class BundleDefinition
    {
        /// <summary>Copies store products and granted entries.</summary>
        public BundleDefinition(string id, LocalizedText name, IEnumerable<KeyValuePair<string, string>> products,
            IEnumerable<ResourceEntry> give)
        {
            Id = id ?? throw new ArgumentNullException(nameof(id));
            Name = name ?? throw new ArgumentNullException(nameof(name));
            Products = CatalogCollections.Map(products);
            Give = CatalogCollections.List(give);
        }
        /// <summary>Stable bundle identifier.</summary>
        public string Id { get; }
        /// <summary>Localized display name.</summary>
        public LocalizedText Name { get; }
        /// <summary>Store name to product identifier.</summary>
        public IReadOnlyDictionary<string, string> Products { get; }
        /// <summary>Positive amounts granted per purchase.</summary>
        public IReadOnlyList<ResourceEntry> Give { get; }
    }

    /// <summary>Immutable economy definitions. Validate before exposing this catalog to consumers.</summary>
    public sealed class EconomyCatalog
    {
        /// <summary>The schema understood by this implementation.</summary>
        public const string SchemaV1 = "cuvara.economy-catalog/1";
        private readonly Dictionary<string, CurrencyDefinition> _currencies;
        private readonly Dictionary<string, ItemDefinition> _items;
        private readonly Dictionary<string, OfferDefinition> _offers;
        private readonly Dictionary<string, RewardTableDefinition> _rewards;

        /// <summary>Copies definitions, retaining duplicates so validation can report them.</summary>
        public EconomyCatalog(string schema, string defaultLocale, IEnumerable<CurrencyDefinition>? currencies = null,
            IEnumerable<ItemDefinition>? items = null, IEnumerable<RewardTableDefinition>? rewardTables = null,
            IEnumerable<LootTableDefinition>? lootTables = null, IEnumerable<VendorDefinition>? vendors = null,
            IEnumerable<OfferDefinition>? offers = null, LevelCurve? levelCurve = null,
            IEnumerable<BundleDefinition>? bundles = null)
        {
            Schema = schema ?? throw new ArgumentNullException(nameof(schema));
            DefaultLocale = defaultLocale ?? throw new ArgumentNullException(nameof(defaultLocale));
            Currencies = CatalogCollections.List(currencies);
            Items = CatalogCollections.List(items);
            RewardTables = CatalogCollections.List(rewardTables);
            LootTables = CatalogCollections.List(lootTables);
            Vendors = CatalogCollections.List(vendors);
            Offers = CatalogCollections.List(offers);
            LevelCurve = levelCurve;
            Bundles = CatalogCollections.List(bundles);
            _currencies = Index(Currencies, c => c.Id);
            _items = Index(Items, i => i.Id);
            _offers = Index(Offers, o => o.Id);
            _rewards = new Dictionary<string, RewardTableDefinition>(StringComparer.Ordinal);
            foreach (var table in RewardTables)
                foreach (var mob in table.MobTypes)
                    if (!_rewards.ContainsKey(mob)) _rewards.Add(mob, table);
        }
        /// <summary>Schema identifier.</summary>
        public string Schema { get; }
        /// <summary>Required fallback locale.</summary>
        public string DefaultLocale { get; }
        /// <summary>Currency definitions.</summary>
        public IReadOnlyList<CurrencyDefinition> Currencies { get; }
        /// <summary>Item definitions.</summary>
        public IReadOnlyList<ItemDefinition> Items { get; }
        /// <summary>Kill reward tables.</summary>
        public IReadOnlyList<RewardTableDefinition> RewardTables { get; }
        /// <summary>Server-only loot tables.</summary>
        public IReadOnlyList<LootTableDefinition> LootTables { get; }
        /// <summary>Vendors grouping offers.</summary>
        public IReadOnlyList<VendorDefinition> Vendors { get; }
        /// <summary>Cost/give trades.</summary>
        public IReadOnlyList<OfferDefinition> Offers { get; }
        /// <summary>Optional level progression.</summary>
        public LevelCurve? LevelCurve { get; }
        /// <summary>Purchasable bundles.</summary>
        public IReadOnlyList<BundleDefinition> Bundles { get; }
        /// <summary>Looks up a currency by its ordinal id.</summary>
        public bool TryGetCurrency(string id, out CurrencyDefinition currency)
        {
            currency = null!;
            return id != null && _currencies.TryGetValue(id, out currency!);
        }
        /// <summary>Looks up an item by its ordinal id.</summary>
        public bool TryGetItem(string id, out ItemDefinition item)
        {
            item = null!;
            return id != null && _items.TryGetValue(id, out item!);
        }
        /// <summary>Looks up an offer by its ordinal id.</summary>
        public bool TryGetOffer(string id, out OfferDefinition offer)
        {
            offer = null!;
            return id != null && _offers.TryGetValue(id, out offer!);
        }
        /// <summary>Finds an exact mob reward, then *, then null.</summary>
        public RewardTableDefinition? RewardTableFor(string mobType)
        {
            if (_rewards.TryGetValue(mobType, out var table)) return table;
            return _rewards.TryGetValue("*", out table) ? table : null;
        }

        private static Dictionary<string, T> Index<T>(IEnumerable<T> list, Func<T, string> id)
        {
            var result = new Dictionary<string, T>(StringComparer.Ordinal);
            foreach (var entry in list)
                if (!result.ContainsKey(id(entry))) result.Add(id(entry), entry);
            return result;
        }
    }

    internal static class CatalogCollections
    {
        internal static IReadOnlyList<T> List<T>(IEnumerable<T>? source)
        {
            var copy = source == null ? new List<T>() : new List<T>(source);
            foreach (var value in copy)
                if (value is null) throw new ArgumentException("Catalog collections cannot contain null entries.", nameof(source));
            return copy.AsReadOnly();
        }

        internal static IReadOnlyDictionary<string, T> Map<T>(IEnumerable<KeyValuePair<string, T>>? source)
        {
            var copy = new Dictionary<string, T>(StringComparer.Ordinal);
            if (source != null)
                foreach (var pair in source) copy.Add(pair.Key, pair.Value);
            return new ReadOnlyDictionary<string, T>(copy);
        }
    }
}
