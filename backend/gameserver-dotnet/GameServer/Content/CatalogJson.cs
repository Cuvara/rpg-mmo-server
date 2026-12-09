using System.Text.Json;
using System.Text.Json.Serialization;
using Shared.GameLogic.Content;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Content;

/// <summary>NativeAOT-safe parser for the Nakama economy catalog contract.</summary>
public static class CatalogJson
{
    /// <summary>Parses catalog bytes, reporting malformed fields and unknown enum spellings.</summary>
    public static EconomyCatalog Parse(byte[] bytes, string origin = "catalog")
    {
        ArgumentNullException.ThrowIfNull(bytes);
        try
        {
            var dto = JsonSerializer.Deserialize(bytes, CatalogJsonContext.Default.CatalogDto);
            if (dto == null) throw new ContentLoadException($"'{origin}' parsed to null.");
            var errors = new List<string>();
            string locale = dto.DefaultLocale ?? "";
            var catalog = new EconomyCatalog(dto.Schema ?? "", locale,
                Map(dto.Currencies, "currencies", errors, c => new CurrencyDefinition(c.Id ?? "", Text(c.Name),
                    Holder(c.Holder, errors), Kind(c.Kind, errors), c.Cap, Asset(c.Icon), c.HudVisible,
                    c.Deprecated, OptionalText(c.Description))),
                Map(dto.Items, "items", errors, i => new ItemDefinition(i.Id ?? "", Text(i.Name),
                    Slot(i.Slot, errors), Rarity(i.Rarity, errors), i.StackMax, i.Attack, i.Defense,
                    i.LevelRequirement, locale, OptionalText(i.Description), Entries(i.SellValue, errors),
                    Asset(i.Icon), i.VisualKey, Effect(i.UseEffect, errors), i.Deprecated)),
                Map(dto.RewardTables, "reward_tables", errors, r => new RewardTableDefinition(r.Id ?? "",
                    r.MobTypes ?? new(), Entries(r.Entries, errors))),
                Map(dto.LootTables, "loot_tables", errors, l => new LootTableDefinition(l.Id ?? "",
                    l.EntityType ?? "", l.DespawnTicks, Map(l.Entries, "loot entries", errors,
                        e => new LootEntryDefinition(e.ItemId ?? "", e.ChancePermille, e.Min, e.Max)))),
                Map(dto.Vendors, "vendors", errors, v => new VendorDefinition(v.Id ?? "", Text(v.Name), v.OfferIds ?? new())),
                Map(dto.Offers, "offers", errors, o => new OfferDefinition(o.Id ?? "", Text(o.Name),
                    Entries(o.Cost, errors), Entries(o.Give, errors), o.LevelRequirement)),
                dto.LevelCurve == null ? null : new LevelCurve(dto.LevelCurve.ResourceId ?? "", dto.LevelCurve.Thresholds ?? new()),
                Map(dto.Bundles, "bundles", errors, b => new BundleDefinition(b.Id ?? "", Text(b.Name),
                    b.Products ?? new(), Entries(b.Give, errors))));
            // Include semantic errors alongside conversion errors, in one report.
            if (errors.Count != 0)
            {
                ContentHooks.ValidateCatalog(catalog, errors);
                throw Invalid(origin, errors);
            }
            return catalog;
        }
        catch (JsonException ex)
        {
            throw new ContentLoadException($"'{origin}' is not valid catalog JSON: {ex.Message}", ex);
        }
        catch (ArgumentException ex)
        {
            throw new ContentLoadException($"'{origin}' is not valid catalog content: {ex.Message}", ex);
        }
    }

    internal static ContentLoadException Invalid(string origin, List<string> errors) =>
        new($"Catalog in '{origin}' is invalid ({errors.Count} problems):\n  - " + string.Join("\n  - ", errors));

    private static List<TResult> Map<T, TResult>(List<T>? values, string path, List<string> errors, Func<T, TResult> convert)
        where T : class
    {
        var result = new List<TResult>();
        if (values == null) return result;
        for (int i = 0; i < values.Count; i++)
        {
            if (values[i] == null) errors.Add($"invalid_field: {path}[{i}] is null");
            else result.Add(convert(values[i]));
        }
        return result;
    }

    private static LocalizedText Text(Dictionary<string, string>? values) => new(values ?? new());
    private static LocalizedText? OptionalText(Dictionary<string, string>? values) => values == null ? null : Text(values);
    private static AssetRef? Asset(AssetDto? a) => a == null ? null : new(a.Url ?? "", a.Sha256 ?? "", a.Width, a.Height);
    private static List<ResourceEntry> Entries(List<EntryDto>? values, List<string> errors) =>
        Map(values, "entries", errors, e => new ResourceEntry(e.ResourceId ?? "", e.Delta));

    private static CurrencyHolder Holder(string? value, List<string> errors)
    {
        switch (value)
        {
            case "account": return CurrencyHolder.Account;
            case "character": return CurrencyHolder.Character;
            default: errors.Add($"invalid_holder: '{value}'"); return (CurrencyHolder)(-1);
        }
    }

    private static CurrencyKind Kind(string? value, List<string> errors)
    {
        switch (value)
        {
            case "soft": return CurrencyKind.Soft;
            case "premium": return CurrencyKind.Premium;
            case "progression": return CurrencyKind.Progression;
            default: errors.Add($"invalid_kind: '{value}'"); return (CurrencyKind)(-1);
        }
    }

    private static ItemSlot Slot(string? value, List<string> errors)
    {
        switch (value)
        {
            case "none": return ItemSlot.None;
            case "weapon": return ItemSlot.Weapon;
            case "head": return ItemSlot.Head;
            case "chest": return ItemSlot.Chest;
            case "legs": return ItemSlot.Legs;
            case "trinket": return ItemSlot.Trinket;
            default: errors.Add($"invalid_slot: '{value}' is not recognised"); return (ItemSlot)(-1);
        }
    }

    private static ItemRarity Rarity(string? value, List<string> errors)
    {
        switch (value)
        {
            case "common": return ItemRarity.Common;
            case "uncommon": return ItemRarity.Uncommon;
            case "rare": return ItemRarity.Rare;
            case "epic": return ItemRarity.Epic;
            case "legendary": return ItemRarity.Legendary;
            default: errors.Add($"invalid_rarity: '{value}' is not recognised"); return (ItemRarity)(-1);
        }
    }

    private static ItemUseEffect? Effect(CatalogEffectDto? dto, List<string> errors)
    {
        if (dto == null) return null;
        var type = dto.Type switch
        {
            "heal" => ItemUseEffectType.Heal,
            "apply_status" => ItemUseEffectType.ApplyStatus,
            "grant_changeset" => ItemUseEffectType.GrantChangeset,
            _ => (ItemUseEffectType)(-1)
        };
        if ((int)type < 0) errors.Add($"invalid_use_effect: '{dto.Type}'");
        var parameters = new Dictionary<string, object>(StringComparer.Ordinal);
        List<ResourceEntry>? entries = null;
        if (dto.Params != null)
        {
            foreach (var (key, value) in dto.Params)
            {
                if (key == "entries" && type == ItemUseEffectType.GrantChangeset)
                {
                    if (value.ValueKind != JsonValueKind.Array)
                    {
                        errors.Add("invalid_use_effect: params.entries must be an array");
                        continue;
                    }
                    try
                    {
                        entries = Entries(value.Deserialize(CatalogJsonContext.Default.ListEntryDto), errors);
                    }
                    catch (JsonException ex) { errors.Add("invalid_use_effect: params.entries: " + ex.Message); }
                    continue;
                }
                switch (value.ValueKind)
                {
                    case JsonValueKind.String: parameters[key] = value.GetString()!; break;
                    case JsonValueKind.Number:
                        if (value.TryGetInt64(out long integer)) parameters[key] = integer;
                        else if (value.TryGetDouble(out double number) && double.IsFinite(number)) parameters[key] = number;
                        else errors.Add($"invalid_use_effect: params.{key} must be a finite number");
                        break;
                    case JsonValueKind.True: parameters[key] = true; break;
                    case JsonValueKind.False: parameters[key] = false; break;
                    default: parameters[key] = value.GetRawText(); break;
                }
            }
        }
        return new ItemUseEffect(type, parameters, entries);
    }
}

internal sealed class CatalogDto
{
    public string? Schema { get; set; }
    public string? DefaultLocale { get; set; }
    public List<CurrencyDto>? Currencies { get; set; }
    public List<CatalogItemDto>? Items { get; set; }
    public List<RewardDto>? RewardTables { get; set; }
    public List<CatalogLootDto>? LootTables { get; set; }
    public List<VendorDto>? Vendors { get; set; }
    public List<OfferDto>? Offers { get; set; }
    public CurveDto? LevelCurve { get; set; }
    public List<BundleDto>? Bundles { get; set; }
}

internal sealed class CurrencyDto
{
    public string? Id { get; set; }
    public Dictionary<string, string>? Name { get; set; }
    public Dictionary<string, string>? Description { get; set; }
    public string? Holder { get; set; }
    public string? Kind { get; set; }
    public long Cap { get; set; }
    public AssetDto? Icon { get; set; }
    public bool HudVisible { get; set; }
    public bool Deprecated { get; set; }
}

internal sealed class CatalogItemDto
{
    public string? Id { get; set; }
    public Dictionary<string, string>? Name { get; set; }
    public Dictionary<string, string>? Description { get; set; }
    public string? Slot { get; set; }
    public string? Rarity { get; set; }
    public int StackMax { get; set; }
    public int Attack { get; set; }
    public int Defense { get; set; }
    public int LevelRequirement { get; set; }
    public List<EntryDto>? SellValue { get; set; }
    public AssetDto? Icon { get; set; }
    public string? VisualKey { get; set; }
    public CatalogEffectDto? UseEffect { get; set; }
    public bool Deprecated { get; set; }
}

internal sealed class AssetDto
{
    public string? Url { get; set; }
    public string? Sha256 { get; set; }
    public int Width { get; set; }
    public int Height { get; set; }
}

internal sealed class CatalogEffectDto
{
    public string? Type { get; set; }
    public Dictionary<string, JsonElement>? Params { get; set; }
}

internal sealed class EntryDto
{
    public string? ResourceId { get; set; }
    public long Delta { get; set; }
}

internal sealed class RewardDto
{
    public string? Id { get; set; }
    public List<string>? MobTypes { get; set; }
    public List<EntryDto>? Entries { get; set; }
}

internal sealed class CatalogLootDto
{
    public string? Id { get; set; }
    public string? EntityType { get; set; }
    public long DespawnTicks { get; set; }
    public List<CatalogLootEntryDto>? Entries { get; set; }
}

internal sealed class CatalogLootEntryDto
{
    public string? ItemId { get; set; }
    public long ChancePermille { get; set; }
    public long Min { get; set; }
    public long Max { get; set; }
}

internal sealed class VendorDto
{
    public string? Id { get; set; }
    public Dictionary<string, string>? Name { get; set; }
    public List<string>? OfferIds { get; set; }
}

internal sealed class OfferDto
{
    public string? Id { get; set; }
    public Dictionary<string, string>? Name { get; set; }
    public List<EntryDto>? Cost { get; set; }
    public List<EntryDto>? Give { get; set; }
    public long LevelRequirement { get; set; }
}

internal sealed class CurveDto
{
    public string? ResourceId { get; set; }
    public List<long>? Thresholds { get; set; }
}

internal sealed class BundleDto
{
    public string? Id { get; set; }
    public Dictionary<string, string>? Name { get; set; }
    public Dictionary<string, string>? Products { get; set; }
    public List<EntryDto>? Give { get; set; }
}

[JsonSourceGenerationOptions(PropertyNamingPolicy = JsonKnownNamingPolicy.SnakeCaseLower)]
[JsonSerializable(typeof(CatalogDto))]
[JsonSerializable(typeof(List<EntryDto>))]
internal partial class CatalogJsonContext : JsonSerializerContext;
