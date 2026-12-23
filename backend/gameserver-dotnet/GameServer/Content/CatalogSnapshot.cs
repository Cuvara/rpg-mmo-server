using System.Security.Cryptography;
using System.Text.Json;
using GameServer.Commands;
using Shared.GameLogic.Content;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Content;

/// <summary>Origin of a validated catalog.</summary>
public enum CatalogSource
{
    /// <summary>Repository content before the first publish, or while Nakama is unreachable.</summary>
    Seed,
    /// <summary>A published catalog read from Nakama.</summary>
    Nakama
}

/// <summary>One immutable version of catalog data and its client document.</summary>
public sealed class CatalogSnapshot
{
    private readonly byte[] _contentBytes;

    internal CatalogSnapshot(long version, string catalogHash, CatalogSource source, EconomyCatalog catalog,
        ContentDatabase content, LootTables loot, byte[] contentBytes, string contentHash)
    {
        Version = version;
        CatalogHash = catalogHash;
        Source = source;
        Catalog = catalog;
        Content = content;
        Loot = loot;
        _contentBytes = (byte[])contentBytes.Clone();
        ContentHash = contentHash;
    }

    /// <summary>Published version; zero identifies the repository seed.</summary>
    public long Version { get; }
    /// <summary>Nakama catalog hash, or full SHA-256 of the composed seed's canonical bytes.</summary>
    public string CatalogHash { get; }
    /// <summary>Where this catalog was loaded.</summary>
    public CatalogSource Source { get; }
    /// <summary>Economy definitions from this version.</summary>
    public EconomyCatalog Catalog { get; }
    /// <summary>Catalog items and repository abilities, stats and statuses.</summary>
    public ContentDatabase Content { get; }
    /// <summary>Server-only loot from this catalog.</summary>
    public LootTables Loot { get; }
    /// <summary>A defensive copy of the exact /content document. Capture once per HTTP request.</summary>
    public byte[] ContentBytes => (byte[])_contentBytes.Clone();
    /// <summary>Hash over the exact served document, including catalog_version.</summary>
    public string ContentHash { get; }
}

/// <summary>The single construction boundary for parsed and validated snapshots.</summary>
public static class CatalogSnapshotFactory
{
    /// <summary>Repository seed document beside items.json.</summary>
    public const string EconomyFileName = "economy.json";

    /// <summary>Adds the loaded map's vendor points to the served snapshot and its hash.</summary>
    public static CatalogSnapshot WithVendorPoints(CatalogSnapshot snapshot, string mapId, IReadOnlyList<VendorPoint> points)
    {
        ArgumentNullException.ThrowIfNull(snapshot);
        ArgumentNullException.ThrowIfNull(mapId);
        ArgumentNullException.ThrowIfNull(points);
        using var document = JsonDocument.Parse(snapshot.ContentBytes);
        using var stream = new MemoryStream();
        using (var writer = new Utf8JsonWriter(stream))
        {
            writer.WriteStartObject();
            foreach (var property in document.RootElement.EnumerateObject())
            {
                if (property.Name == "vendor_points") continue;
                writer.WritePropertyName(property.Name);
                writer.WriteRawValue(property.Value.GetRawText(), skipInputValidation: true);
            }
            writer.WritePropertyName("vendor_points");
            writer.WriteStartArray();
            foreach (var point in points)
            {
                writer.WriteStartObject();
                writer.WriteString("map_id", mapId);
                writer.WriteString("id", point.Id);
                writer.WriteString("vendor_id", point.VendorId);
                writer.WritePropertyName("position");
                writer.WriteStartObject();
                writer.WriteNumber("x", point.X);
                writer.WriteNumber("y", point.Y);
                writer.WriteNumber("z", point.Z);
                writer.WriteEndObject();
                writer.WriteNumber("interaction_radius", CommandLimits.PickupRange);
                writer.WriteEndObject();
            }
            writer.WriteEndArray();
            writer.WriteEndObject();
        }
        byte[] bytes = stream.ToArray();
        string hash = ContentLoader.ComputeHash(bytes);
        var content = new ContentDatabase(snapshot.Catalog.Items, snapshot.Content.Abilities,
            snapshot.Content.Stats, snapshot.Content.Statuses, snapshot.Content.CustomFields, hash);
        return new CatalogSnapshot(snapshot.Version, snapshot.CatalogHash, snapshot.Source, snapshot.Catalog,
            content, snapshot.Loot, bytes, hash);
    }

    /// <summary>Composes economy.json with repository items and server-only loot.</summary>
    public static CatalogSnapshot LoadSeed(string contentDirectory)
    {
        var repository = ContentLoader.Load(contentDirectory);
        string path = Path.Combine(contentDirectory, EconomyFileName);
        byte[] economy;
        try { economy = File.ReadAllBytes(path); }
        catch (IOException ex) { throw new ContentLoadException($"Could not read '{path}': {ex.Message}", ex); }
        catch (UnauthorizedAccessException ex) { throw new ContentLoadException($"Could not read '{path}': {ex.Message}", ex); }
        byte[] canonical = ComposeSeed(economy, repository);
        string hash = Convert.ToHexStringLower(SHA256.HashData(canonical));
        return Create(0, hash, CatalogSource.Seed, canonical, repository);
    }

    /// <summary>Builds a published snapshot using repository abilities, stats and statuses.</summary>
    public static CatalogSnapshot FromPublished(long version, string hash, byte[] catalogBytes, LoadedContent repository) =>
        Create(version, hash, CatalogSource.Nakama, catalogBytes, repository);

    /// <summary>Builds a published snapshot using the boot seed's non-economy content.</summary>
    public static CatalogSnapshot FromPublished(long version, string hash, byte[] catalogBytes, CatalogSnapshot seed) =>
        FromPublished(version, hash, catalogBytes, new LoadedContent(seed.Content, seed.ContentBytes, seed.ContentHash));

    /// <summary>Parses, validates and builds all representations before exposing a snapshot.</summary>
    public static CatalogSnapshot Create(long version, string hash, CatalogSource source, byte[] catalogBytes,
        LoadedContent repository)
    {
        ArgumentNullException.ThrowIfNull(repository);
        ArgumentNullException.ThrowIfNull(catalogBytes);
        if (string.IsNullOrWhiteSpace(hash)) throw new ContentLoadException("Catalog hash is missing.");
        if ((source == CatalogSource.Seed && version != 0) || (source == CatalogSource.Nakama && version < 1) ||
            (source != CatalogSource.Seed && source != CatalogSource.Nakama))
            throw new ContentLoadException("Catalog version must be zero for the seed and positive for Nakama.");

        // Own the bytes before parsing: a caller cannot change what we serve after validation.
        byte[] ownedBytes = (byte[])catalogBytes.Clone();
        var catalog = CatalogJson.Parse(ownedBytes);
        var errors = new List<string>();
        ContentHooks.ValidateCatalog(catalog, errors);
        ContentDatabase content;
        try
        {
            // The custom field table (ADR-36) is the repository's: it was validated with the
            // repository content and is read by id, so it survives the catalog's item set.
            content = new ContentDatabase(catalog.Items, repository.Database.Abilities,
                repository.Database.Stats, repository.Database.Statuses, repository.Database.CustomFields, "pending");
        }
        catch (ArgumentException ex)
        {
            errors.Add(ex.Message);
            throw CatalogJson.Invalid("catalog", errors);
        }
        ContentHooks.Validate(content, errors);
        var loot = BuildLoot(catalog, errors);
        if (errors.Count != 0) throw CatalogJson.Invalid("catalog", errors);
        byte[] served = ComposeContent(version, ownedBytes, repository.CanonicalBytes, catalog, source);
        string contentHash = ContentLoader.ComputeHash(served);
        content = new ContentDatabase(catalog.Items, content.Abilities, content.Stats, content.Statuses,
            content.CustomFields, contentHash);
        return new CatalogSnapshot(version, hash, source, catalog, content, loot, served, contentHash);
    }

    private static LootTables BuildLoot(EconomyCatalog catalog, List<string> errors)
    {
        var tables = new List<LootTable>();
        var entityTypes = new HashSet<string>(StringComparer.Ordinal);
        foreach (var table in catalog.LootTables)
        {
            if (!entityTypes.Add(table.EntityType)) errors.Add($"duplicate_id: loot entity_type '{table.EntityType}'");
            if (table.DespawnTicks < 1 || table.DespawnTicks > int.MaxValue)
                errors.Add($"invalid_loot_entry: '{table.Id}' despawn_ticks must fit a positive simulation tick count");
            if (table.Entries.Count == 0 || table.Entries.Count > ContentLoader.MaxLootEntries)
                errors.Add($"invalid_loot_entry: '{table.Id}' requires 1..{ContentLoader.MaxLootEntries} entries");
            var entries = new List<LootEntry>();
            foreach (var entry in table.Entries)
            {
                if (entry.Min > int.MaxValue || entry.Max > int.MaxValue || entry.ChancePermille > int.MaxValue ||
                    entry.Min < 1 || entry.Max < entry.Min || entry.ChancePermille < 1 || entry.ChancePermille > 1000)
                {
                    errors.Add($"invalid_loot_entry: '{table.Id}' has an out-of-range entry");
                    continue;
                }
                if (catalog.TryGetItem(entry.ItemId, out var item) && item != null && entry.Max > item.StackMax)
                    errors.Add($"invalid_loot_entry: '{table.Id}' max exceeds '{item.Id}' stack_max");
                entries.Add(new LootEntry(entry.ItemId, (int)entry.ChancePermille, (int)entry.Min, (int)entry.Max));
            }
            if (table.DespawnTicks >= 1 && table.DespawnTicks <= int.MaxValue)
                tables.Add(new LootTable(table.Id, table.EntityType, (int)table.DespawnTicks, entries));
        }
        return errors.Count == 0 ? new LootTables(tables) : LootTables.Empty;
    }

    private static byte[] ComposeSeed(byte[] economy, LoadedContent repository)
    {
        try
        {
            using var seed = JsonDocument.Parse(economy);
            if (seed.RootElement.ValueKind != JsonValueKind.Object)
                throw new ContentLoadException("economy.json must contain a catalog object.");
            using var legacy = JsonDocument.Parse(repository.CanonicalBytes, LegacyOptions);
            using var stream = new MemoryStream();
            using (var writer = new Utf8JsonWriter(stream))
            {
                writer.WriteStartObject();
                foreach (var property in seed.RootElement.EnumerateObject())
                {
                    if (property.Name is "items" or "loot_tables")
                        throw new ContentLoadException("economy.json must omit items and loot_tables; items.json and loot.json own them.");
                    if (property.Name != "$comment") property.WriteTo(writer);
                }
                writer.WritePropertyName("items");
                writer.WriteStartArray();
                foreach (var item in Property(legacy.RootElement, "items").EnumerateArray())
                {
                    writer.WriteStartObject();
                    foreach (var property in item.EnumerateObject())
                    {
                        writer.WritePropertyName(property.Name switch
                        {
                            "stackMax" => "stack_max",
                            "levelRequirement" => "level_requirement",
                            _ => property.Name
                        });
                        if (property.Name == "name")
                        {
                            writer.WriteStartObject();
                            writer.WriteString("en", property.Value.GetString());
                            writer.WriteEndObject();
                        }
                        else property.Value.WriteTo(writer);
                    }
                    writer.WriteEndObject();
                }
                writer.WriteEndArray();
                writer.WritePropertyName("loot_tables");
                writer.WriteStartArray();
                foreach (var table in repository.Loot.Tables)
                {
                    writer.WriteStartObject();
                    writer.WriteString("id", table.Id);
                    writer.WriteString("entity_type", table.EntityType);
                    writer.WriteNumber("despawn_ticks", table.DespawnTicks);
                    writer.WritePropertyName("entries");
                    writer.WriteStartArray();
                    foreach (var entry in table.Entries)
                    {
                        writer.WriteStartObject();
                        writer.WriteString("item_id", entry.ItemId);
                        writer.WriteNumber("chance_permille", entry.ChancePermille);
                        writer.WriteNumber("min", entry.MinQuantity);
                        writer.WriteNumber("max", entry.MaxQuantity);
                        writer.WriteEndObject();
                    }
                    writer.WriteEndArray();
                    writer.WriteEndObject();
                }
                writer.WriteEndArray();
                writer.WriteEndObject();
            }
            return stream.ToArray();
        }
        catch (JsonException ex) { throw new ContentLoadException("Seed catalog is not valid JSON: " + ex.Message, ex); }
    }

    private static byte[] ComposeContent(long version, byte[] catalogBytes, byte[] repositoryBytes,
        EconomyCatalog catalog, CatalogSource source)
    {
        using var economy = JsonDocument.Parse(catalogBytes);
        using var legacy = JsonDocument.Parse(repositoryBytes, LegacyOptions);
        using var stream = new MemoryStream();
        using (var writer = new Utf8JsonWriter(stream))
        {
            writer.WriteStartObject();
            foreach (string key in new[] { "items", "abilities", "stats", "statuses", "customFields" })
            {
                if (key == "items" && source == CatalogSource.Nakama)
                {
                    writer.WritePropertyName("items");
                    writer.WriteStartArray();
                    // Repository items carry their ADR-36 "custom" member; this rewrite would drop it,
                    // so look it up by id once per compose (boot/refresh path, not tick).
                    var custom = CustomMembersById(legacy.RootElement);
                    foreach (var item in catalog.Items)
                        WriteLegacyItem(writer, item,
                            custom != null && custom.TryGetValue(item.Id, out var member) ? member : default);
                    writer.WriteEndArray();
                }
                else
                {
                    var value = Property(legacy.RootElement, key);
                    if (value.ValueKind == JsonValueKind.Undefined) continue;
                    writer.WritePropertyName(key);
                    // Preserve the existing key's value bytes, including single-file whitespace.
                    writer.WriteRawValue(value.GetRawText(), skipInputValidation: true);
                }
            }
            writer.WritePropertyName("economy");
            writer.WriteStartObject();
            foreach (var property in economy.RootElement.EnumerateObject())
                if (property.Name is not ("loot_tables" or "$comment")) property.WriteTo(writer);
            writer.WriteEndObject();
            writer.WriteNumber("catalog_version", version);
            var vendorPoints = Property(legacy.RootElement, "vendor_points");
            if (vendorPoints.ValueKind != JsonValueKind.Undefined)
            {
                writer.WritePropertyName("vendor_points");
                writer.WriteRawValue(vendorPoints.GetRawText(), skipInputValidation: true);
            }
            writer.WriteEndObject();
        }
        return stream.ToArray();
    }

    /// <summary>Maps repository item id to its "custom" member; null when no item carries one.</summary>
    private static Dictionary<string, JsonElement>? CustomMembersById(JsonElement legacyRoot)
    {
        var items = Property(legacyRoot, "items");
        if (items.ValueKind != JsonValueKind.Array) return null;
        Dictionary<string, JsonElement>? map = null;
        foreach (var entry in items.EnumerateArray())
        {
            if (entry.ValueKind != JsonValueKind.Object) continue;
            var id = Property(entry, "id");
            var custom = Property(entry, "custom");
            if (id.ValueKind != JsonValueKind.String || custom.ValueKind == JsonValueKind.Undefined) continue;
            string? key = id.GetString();
            if (key == null) continue;
            (map ??= new Dictionary<string, JsonElement>(StringComparer.Ordinal))[key] = custom;
        }
        return map;
    }

    private static void WriteLegacyItem(Utf8JsonWriter writer, ItemDefinition item, JsonElement custom)
    {
        writer.WriteStartObject();
        writer.WriteString("id", item.Id);
        writer.WriteString("name", item.Name);
        writer.WriteString("slot", item.Slot.ToString().ToLowerInvariant());
        writer.WriteString("rarity", item.Rarity.ToString().ToLowerInvariant());
        writer.WriteNumber("stackMax", item.StackMax);
        writer.WriteNumber("attack", item.Attack);
        writer.WriteNumber("defense", item.Defense);
        writer.WriteNumber("levelRequirement", item.LevelRequirement);
        if (custom.ValueKind != JsonValueKind.Undefined)
        {
            writer.WritePropertyName("custom");
            custom.WriteTo(writer);
        }
        writer.WriteEndObject();
    }

    private static readonly JsonDocumentOptions LegacyOptions = new()
    {
        CommentHandling = JsonCommentHandling.Skip,
        AllowTrailingCommas = true
    };

    private static JsonElement Property(JsonElement root, string name)
    {
        foreach (var property in root.EnumerateObject())
            if (string.Equals(property.Name, name, StringComparison.OrdinalIgnoreCase)) return property.Value;
        return default;
    }
}
