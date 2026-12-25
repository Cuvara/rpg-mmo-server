using System.Globalization;
using System.Text.Json;
using Shared.GameLogic.Content;

namespace Shared.GameLogic.Tests;

/// <summary>
/// ADR-36 decision 4 conformance gate for the custom field schema. Replays
/// <c>custom_fields.json</c> through <see cref="CustomFieldTable.TryCreate"/>: a valid case
/// is accepted with no errors, the declared schema version and field list, and every
/// <c>values</c> lookup returns the expected value (floats compared bit for bit); an invalid
/// case reports exactly the expected (file, path, code) errors in order and yields
/// <see cref="CustomFieldTable.Empty"/>. A replay only: the engine produces the fixture.
/// SGL carries no JSON parser, so this file brings a small System.Text.Json to
/// <see cref="CustomJsonValue"/> adapter.
/// </summary>
public class CustomFieldGoldenVectorTests
{
    private const string FileName = "custom_fields.json";

    // ── System.Text.Json -> CustomJsonValue adapter ─────────────────────────────

    private static readonly JsonDocumentOptions ParseOptions = new()
    {
        CommentHandling = JsonCommentHandling.Skip,
        AllowTrailingCommas = true,
    };

    private static CustomJsonValue ToCustom(JsonElement e)
    {
        switch (e.ValueKind)
        {
            case JsonValueKind.True: return CustomJsonValue.Bool(true);
            case JsonValueKind.False: return CustomJsonValue.Bool(false);
            case JsonValueKind.Number: return CustomJsonValue.Number(e.GetRawText());
            case JsonValueKind.String: return CustomJsonValue.String(e.GetString()!);
            case JsonValueKind.Array:
                return CustomJsonValue.Array(e.EnumerateArray().Select(ToCustom).ToList());
            case JsonValueKind.Object:
                return CustomJsonValue.Object(
                    e.EnumerateObject()
                        .Select(p => new KeyValuePair<string, CustomJsonValue>(p.Name, ToCustom(p.Value)))
                        .ToList());
            default: return CustomJsonValue.Null();
        }
    }

    private static void AddEntries(
        JsonElement doc, string array, string file, CustomFieldTarget target, List<CustomFieldEntry> entries)
    {
        if (!doc.TryGetProperty(array, out JsonElement items)) return;
        int index = 0;
        foreach (JsonElement el in items.EnumerateArray())
        {
            CustomJsonValue? custom = el.TryGetProperty("custom", out JsonElement c) ? ToCustom(c) : null;
            entries.Add(target == CustomFieldTarget.Item
                ? CustomFieldEntry.ForItem(file, index, el.GetProperty("id").GetString()!, custom)
                : CustomFieldEntry.ForEntry(target, file, index, el.GetProperty("id").GetUInt32(), custom));
            index++;
        }
    }

    /// <summary>Entries in file order: items, abilities, stats, statuses; each in document order.</summary>
    private static (CustomJsonValue? Schema, List<CustomFieldEntry> Entries) BuildInput(JsonElement doc)
    {
        CustomJsonValue? schema = doc.TryGetProperty("customFields", out JsonElement cf) ? ToCustom(cf) : null;
        var entries = new List<CustomFieldEntry>();
        AddEntries(doc, "items", "items.json", CustomFieldTarget.Item, entries);
        AddEntries(doc, "abilities", "abilities.json", CustomFieldTarget.Ability, entries);
        AddEntries(doc, "stats", "stats.json", CustomFieldTarget.Stat, entries);
        AddEntries(doc, "statuses", "statuses.json", CustomFieldTarget.Status, entries);
        return (schema, entries);
    }

    private static CustomFieldTargets ParseLoaded(IEnumerable<string> names)
    {
        CustomFieldTargets loaded = CustomFieldTargets.None;
        foreach (string n in names)
        {
            loaded |= n switch
            {
                "item" => CustomFieldTargets.Item,
                "ability" => CustomFieldTargets.Ability,
                "stat" => CustomFieldTargets.Stat,
                "status" => CustomFieldTargets.Status,
                _ => throw new InvalidOperationException("unknown target " + n),
            };
        }

        return loaded;
    }

    private static CustomFieldTarget ParseTarget(string name) => name switch
    {
        "item" => CustomFieldTarget.Item,
        "ability" => CustomFieldTarget.Ability,
        "stat" => CustomFieldTarget.Stat,
        "status" => CustomFieldTarget.Status,
        _ => throw new InvalidOperationException("unknown target " + name),
    };

    private static string TargetText(CustomFieldTarget t) => t.ToString().ToLowerInvariant();

    private sealed record Outcome(bool Ok, CustomFieldTable Table, List<CustomFieldError> Errors)
    {
        public List<string> Lines => Errors.Select(e => e.ToString()).ToList();
    }

    private static Outcome Run(JsonElement doc, CustomFieldTargets loaded)
    {
        var (schema, entries) = BuildInput(doc);
        var errors = new List<CustomFieldError>();
        bool ok = CustomFieldTable.TryCreate(schema, entries, loaded, errors, out CustomFieldTable table);
        return new Outcome(ok, table, errors);
    }

    // ── fixture access ──────────────────────────────────────────────────────────

    private static JsonElement Root()
    {
        string text = File.ReadAllText(GoldenVectors.PathTo(FileName));
        using JsonDocument doc = JsonDocument.Parse(text, ParseOptions);
        return doc.RootElement.Clone();
    }

    private static JsonElement Case(string list, string name) =>
        Root().GetProperty(list).EnumerateArray().First(c => c.GetProperty("name").GetString() == name);

    public static TheoryData<string> ValidCaseNames() => Names("valid");

    public static TheoryData<string> InvalidCaseNames() => Names("invalid");

    private static TheoryData<string> Names(string list)
    {
        var data = new TheoryData<string>();
        foreach (JsonElement c in Root().GetProperty(list).EnumerateArray())
            data.Add(c.GetProperty("name").GetString()!);
        return data;
    }

    // ── replay ──────────────────────────────────────────────────────────────────

    [Theory]
    [MemberData(nameof(ValidCaseNames))]
    public void ValidCase_IsAcceptedAndEveryLookupMatches(string name)
    {
        JsonElement c = Case("valid", name);
        CustomFieldTargets loaded = ParseLoaded(c.GetProperty("loadedTargets").EnumerateArray().Select(x => x.GetString()!));

        Outcome o = Run(c.GetProperty("document"), loaded);

        Assert.True(o.Ok, name + ": " + string.Join("\n", o.Lines));
        Assert.Empty(o.Errors);
        Assert.Equal(c.GetProperty("schemaVersion").GetInt32(), o.Table.SchemaVersion);
        Assert.Equal(
            c.GetProperty("expectedFields").EnumerateArray().Select(x => x.GetString()!).ToList(),
            o.Table.Fields.Select(d => TargetText(d.Target) + "." + d.Name).ToList());

        foreach (JsonElement v in c.GetProperty("values").EnumerateArray())
            AssertLookup(o.Table, name, v);
    }

    private static void AssertLookup(CustomFieldTable table, string caseName, JsonElement v)
    {
        CustomFieldTarget target = ParseTarget(v.GetProperty("target").GetString()!);
        string id = v.GetProperty("id").GetString()!;
        string field = v.GetProperty("field").GetString()!;
        bool found = v.GetProperty("found").GetBoolean();
        string expected = v.GetProperty("value").GetString()!;
        string what = $"{caseName}: {TargetText(target)} {id} {field}";

        if (!table.TryGetField(target, field, out CustomFieldHandle h))
        {
            Assert.False(found, what + " expected a value but the field is not declared");
            Assert.False(h.IsValid);
            return;
        }

        Assert.True(h.IsValid);
        Assert.Equal(target, h.Target);
        (bool ok, string actual) = Read(table, h, target, id, field);

        Assert.Equal(found, ok);
        if (!found) return;
        if (h.Type == CustomFieldType.Float)
        {
            Assert.Equal(
                BitConverter.SingleToInt32Bits(float.Parse(expected, CultureInfo.InvariantCulture)),
                BitConverter.SingleToInt32Bits(float.Parse(actual, CultureInfo.InvariantCulture)));
        }
        else
        {
            Assert.Equal(expected, actual);
        }
    }

    private static (bool Ok, string Text) Read(CustomFieldTable table, CustomFieldHandle h, CustomFieldTarget target, string id, string field)
    {
        bool item = target == CustomFieldTarget.Item;
        uint uid = item ? 0u : uint.Parse(id, CultureInfo.InvariantCulture);
        switch (h.Type)
        {
            case CustomFieldType.Bool:
            {
                bool ok = item ? table.TryGetBool(h, id, out bool b) : table.TryGetBool(h, uid, out b);
                return (ok, b ? "true" : "false");
            }

            case CustomFieldType.Int:
            {
                bool ok = item ? table.TryGetInt(h, id, out int i) : table.TryGetInt(h, uid, out i);
                return (ok, i.ToString(CultureInfo.InvariantCulture));
            }

            case CustomFieldType.Float:
            {
                bool ok = item ? table.TryGetFloat(h, id, out float f) : table.TryGetFloat(h, uid, out f);
                return (ok, f.ToString("R", CultureInfo.InvariantCulture));
            }

            case CustomFieldType.String:
            {
                bool ok = item ? table.TryGetString(h, id, out string? s) : table.TryGetString(h, uid, out s);
                return (ok, s ?? string.Empty);
            }

            case CustomFieldType.Enum:
            {
                bool ok = item ? table.TryGetEnum(h, id, out string? s) : table.TryGetEnum(h, uid, out s);
                return (ok, s ?? string.Empty);
            }

            default:
            {
                CustomFieldDeclaration d = table.Fields.First(x => x.Target == target && x.Name == field);
                if (d.RefTarget == CustomFieldTarget.Item)
                {
                    bool ok = item ? table.TryGetRef(h, id, out string? r) : table.TryGetRef(h, uid, out r);
                    return (ok, r ?? string.Empty);
                }
                else
                {
                    bool ok = item ? table.TryGetRef(h, id, out uint r) : table.TryGetRef(h, uid, out r);
                    return (ok, r.ToString(CultureInfo.InvariantCulture));
                }
            }
        }
    }

    [Theory]
    [MemberData(nameof(InvalidCaseNames))]
    public void InvalidCase_ReportsExactlyTheExpectedErrorsInOrder(string name)
    {
        JsonElement c = Case("invalid", name);
        CustomFieldTargets loaded = ParseLoaded(c.GetProperty("loadedTargets").EnumerateArray().Select(x => x.GetString()!));

        Outcome o = Run(c.GetProperty("document"), loaded);

        var expected = c.GetProperty("expected").EnumerateArray()
            .Select(e => (e.GetProperty("file").GetString()!, e.GetProperty("path").GetString()!, e.GetProperty("code").GetString()!))
            .ToList();
        var actual = o.Errors.Select(e => (e.File, e.Path, e.Code)).ToList();

        Assert.True(expected.Count > 0, name + ": an invalid case must expect an error");
        Assert.Equal(expected, actual);
        Assert.False(o.Ok);
        Assert.Same(CustomFieldTable.Empty, o.Table);
    }

    [Fact]
    public void InvalidCases_CoverEveryValidatorCode()
    {
        var codes = Root().GetProperty("invalid").EnumerateArray()
            .SelectMany(c => c.GetProperty("expected").EnumerateArray())
            .Select(e => e.GetProperty("code").GetString()!)
            .ToHashSet();

        foreach (string code in new[]
                 {
                     CustomFieldCodes.CF101, CustomFieldCodes.CF102, CustomFieldCodes.CF103, CustomFieldCodes.CF104,
                     CustomFieldCodes.CF105, CustomFieldCodes.CF106, CustomFieldCodes.CF201, CustomFieldCodes.CF202,
                     CustomFieldCodes.CF203, CustomFieldCodes.CF204, CustomFieldCodes.CF205,
                 })
        {
            Assert.Contains(code, codes);
        }
    }
}
