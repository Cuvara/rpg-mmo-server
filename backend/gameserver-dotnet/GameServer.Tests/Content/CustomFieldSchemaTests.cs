using System.Globalization;
using System.Text.Json;
using GameServer.Tests.Golden;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Content;

/// <summary>
/// ADR-36 decision 4: the custom field schema, the pure validator
/// (<see cref="CustomFieldTable.TryCreate"/>) and the read-only accessor SGL code uses. SGL carries no
/// JSON parser, so this file brings a small System.Text.Json to <see cref="CustomJsonValue"/> adapter, the
/// same job the server loader and the Netcode reader do for themselves.
/// </summary>
public sealed class CustomFieldSchemaTests
{
    private const string GoldenFile = "custom_fields.json";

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

    private static Outcome Run(JsonElement doc, CustomFieldTargets loaded = CustomFieldTargets.All)
    {
        var (schema, entries) = BuildInput(doc);
        var errors = new List<CustomFieldError>();
        bool ok = CustomFieldTable.TryCreate(schema, entries, loaded, errors, out CustomFieldTable table);
        return new Outcome(ok, table, errors);
    }

    private static Outcome Run(string json, CustomFieldTargets loaded = CustomFieldTargets.All)
    {
        using JsonDocument doc = JsonDocument.Parse(json, ParseOptions);
        return Run(doc.RootElement.Clone(), loaded);
    }

    // ── golden fixture ──────────────────────────────────────────────────────────

    private static JsonElement GoldenRoot()
    {
        string text = File.ReadAllText(GoldenVectors.PathTo(GoldenFile));
        using JsonDocument doc = JsonDocument.Parse(text, ParseOptions);
        return doc.RootElement.Clone();
    }

    public static TheoryData<string> ValidCaseNames()
    {
        var data = new TheoryData<string>();
        foreach (JsonElement c in GoldenRoot().GetProperty("valid").EnumerateArray())
            data.Add(c.GetProperty("name").GetString()!);
        return data;
    }

    public static TheoryData<string> InvalidCaseNames()
    {
        var data = new TheoryData<string>();
        foreach (JsonElement c in GoldenRoot().GetProperty("invalid").EnumerateArray())
            data.Add(c.GetProperty("name").GetString()!);
        return data;
    }

    private static JsonElement GoldenCase(string list, string name) =>
        GoldenRoot().GetProperty(list).EnumerateArray().First(c => c.GetProperty("name").GetString() == name);

    private static CustomFieldTable GoldenTable(string name)
    {
        JsonElement c = GoldenCase("valid", name);
        Outcome o = Run(c.GetProperty("document"), ParseLoaded(c.GetProperty("loadedTargets").EnumerateArray().Select(x => x.GetString()!)));
        Assert.True(o.Ok, string.Join("\n", o.Lines));
        return o.Table;
    }

    [Theory]
    [MemberData(nameof(ValidCaseNames))]
    public void Golden_ValidCase_IsAcceptedAndEveryLookupMatches(string name)
    {
        JsonElement c = GoldenCase("valid", name);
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
    public void Golden_InvalidCase_ReportsExactlyTheExpectedErrorsInOrder(string name)
    {
        JsonElement c = GoldenCase("invalid", name);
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
        foreach (CustomFieldError e in o.Errors)
        {
            Assert.EndsWith(".", e.Message);
            Assert.Equal(e.File + ": " + e.Path + ": " + e.Code + " " + e.Message, e.ToString());
        }
    }

    [Fact]
    public void Golden_InvalidCases_CoverEveryValidatorCode()
    {
        var codes = GoldenRoot().GetProperty("invalid").EnumerateArray()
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

    // ── exact lines: one or more per code, message text included ────────────────

    private const string Sch = "custom-fields.json: ";

    public static TheoryData<string, string, string> ExactCases()
    {
        var d = new TheoryData<string, string, string>();

        string F(string fields) => "{ \"customFields\": { \"schemaVersion\": 1, \"fields\": [" + fields + "] }";

        d.Add("cf101_version_2",
            """{ "customFields": { "schemaVersion": 2, "fields": [] } }""",
            Sch + "customFields.schemaVersion: CF101 schemaVersion 2 is not supported; this engine supports 1.");
        d.Add("cf101_version_missing",
            """{ "customFields": { "fields": [] } }""",
            Sch + "customFields.schemaVersion: CF101 schemaVersion is missing; this engine supports 1.");
        d.Add("cf101_version_not_integer",
            """{ "customFields": { "schemaVersion": 1.0, "fields": [] } }""",
            Sch + "customFields.schemaVersion: CF101 schemaVersion must be an integer, got number 1.0.");
        d.Add("cf101_not_object",
            """{ "customFields": [] }""",
            Sch + "customFields: CF101 customFields must be a JSON object, got an array.");
        d.Add("cf101_fields_missing",
            """{ "customFields": { "schemaVersion": 1 } }""",
            Sch + "customFields.fields: CF101 fields is missing.");
        d.Add("cf101_fields_not_array",
            """{ "customFields": { "schemaVersion": 1, "fields": 3 } }""",
            Sch + "customFields.fields: CF101 fields must be a JSON array, got number 3.");
        d.Add("cf102_unknown_target",
            F("""{ "target": "weapon", "name": "n", "type": "int" }""") + "}",
            Sch + "customFields.fields[0]: CF102 target 'weapon' is not one of item, ability, stat, status.");
        d.Add("cf102_missing_target",
            F("""{ "name": "n", "type": "int" }""") + "}",
            Sch + "customFields.fields[0]: CF102 target is missing.");
        d.Add("cf103_bad_name",
            F("""{ "target": "item", "name": "Rarity", "type": "int" }""") + "}",
            Sch + "customFields.fields[0]: CF103 name 'Rarity' does not match ^[a-z][a-z0-9_]{0,31}$.");
        d.Add("cf103_duplicate_name",
            F("""{ "target": "item", "name": "n", "type": "int" }, { "target": "item", "name": "n", "type": "bool" }""") + "}",
            Sch + "customFields.fields[1]: CF103 name 'n' is already declared for target 'item'.");
        d.Add("cf104_unknown_type_adr_example",
            F("""{ "target": "item", "name": "a", "type": "int" }, { "target": "item", "name": "b", "type": "int" }, { "target": "status", "name": "icon_tint", "type": "integer" }""") + "}",
            Sch + "customFields.fields[2]: CF104 type 'integer' is not one of bool, int, float, string, enum, ref.");
        d.Add("cf104_missing_type",
            F("""{ "target": "item", "name": "n" }""") + "}",
            Sch + "customFields.fields[0]: CF104 type is missing.");
        d.Add("cf105_unknown_parameter",
            F("""{ "target": "item", "name": "n", "type": "bool", "min": 1 }""") + "}",
            Sch + "customFields.fields[0]: CF105 unknown parameter 'min' for type 'bool'.");
        d.Add("cf105_min_above_max",
            F("""{ "target": "item", "name": "n", "type": "int", "min": 5, "max": 3 }""") + "}",
            Sch + "customFields.fields[0]: CF105 min 5 is above max 3.");
        d.Add("cf105_max_length_range",
            F("""{ "target": "item", "name": "n", "type": "string", "maxLength": 257 }""") + "}",
            Sch + "customFields.fields[0]: CF105 maxLength must be an integer from 1 to 256, got number 257.");
        d.Add("cf105_enum_duplicate",
            F("""{ "target": "item", "name": "n", "type": "enum", "values": ["a", "a"] }""") + "}",
            Sch + "customFields.fields[0]: CF105 values[1] 'a' is a duplicate.");
        d.Add("cf105_enum_empty",
            F("""{ "target": "item", "name": "n", "type": "enum", "values": [] }""") + "}",
            Sch + "customFields.fields[0]: CF105 values must not be empty.");
        d.Add("cf105_ref_unknown_target",
            F("""{ "target": "item", "name": "n", "type": "ref", "ref": "loot" }""") + "}",
            Sch + "customFields.fields[0]: CF105 ref 'loot' is not one of item, ability, stat, status.");
        d.Add("cf105_ref_default",
            F("""{ "target": "item", "name": "n", "type": "ref", "ref": "item", "default": "x" }""") + "}",
            Sch + "customFields.fields[0]: CF105 a ref field may not declare a default.");
        d.Add("cf105_required_default",
            F("""{ "target": "item", "name": "n", "type": "int", "required": true, "default": 1 }""") + "}",
            Sch + "customFields.fields[0]: CF105 a required field may not declare a default.");
        d.Add("cf105_bad_default",
            F("""{ "target": "item", "name": "n", "type": "int", "max": 5, "default": 7 }""") + "}",
            Sch + "customFields.fields[0]: CF105 default is not valid: value 7 is above max 5.");

        string many = string.Join(", ", Enumerable.Range(0, 65).Select(i => $$"""{ "target": "item", "name": "f{{i:D2}}", "type": "int" }"""));
        d.Add("cf106_too_many_fields", F(many) + "}",
            Sch + "customFields.fields[64]: CF106 target 'item' already declares 64 fields; field 'f64' exceeds the limit.");
        string values = string.Join(", ", Enumerable.Range(0, 65).Select(i => $"\"v{i:D2}\""));
        d.Add("cf106_too_many_enum_values",
            F("{ \"target\": \"item\", \"name\": \"e\", \"type\": \"enum\", \"values\": [" + values + "] }") + "}",
            Sch + "customFields.fields[0]: CF106 values has 65 names; the limit is 64.");

        const string Schema =
            """
            "customFields": { "schemaVersion": 1, "fields": [
              { "target": "item", "name": "rarity_tier", "type": "int", "min": 0, "max": 5, "default": 0 },
              { "target": "item", "name": "ratio", "type": "float", "min": 0, "max": 1.5 },
              { "target": "item", "name": "label", "type": "string", "maxLength": 4 },
              { "target": "item", "name": "kind", "type": "enum", "values": ["x", "y"] },
              { "target": "item", "name": "flag", "type": "bool" },
              { "target": "item", "name": "mate", "type": "ref", "ref": "item" },
              { "target": "ability", "name": "school", "type": "enum", "values": ["fire", "frost"], "required": true },
              { "target": "ability", "name": "fk", "type": "ref", "ref": "status" }
            ] }
            """;

        d.Add("cf201_undeclared",
            "{ " + Schema + """, "items": [ { "id": "a" }, { "id": "b", "custom": { "nope": 1 } } ] }""",
            "items.json: items[1] (id 'b'): custom.nope: CF201 field 'nope' is not declared for target 'item'.");
        d.Add("cf201_no_schema_file",
            """{ "items": [ { "id": "a", "custom": { "x": 1 } } ] }""",
            "items.json: items[0] (id 'a'): custom.x: CF201 field 'x' is not declared for target 'item'.");
        d.Add("cf202_custom_not_object",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": "x" } ] }""",
            "items.json: items[0] (id 'a'): custom: CF202 custom must be a JSON object, got string 'x'.");
        d.Add("cf202_custom_null",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": null } ] }""",
            "items.json: items[0] (id 'a'): custom: CF202 custom must be a JSON object, got null.");
        d.Add("cf202_duplicate_member",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "flag": true, "flag": false } } ] }""",
            "items.json: items[0] (id 'a'): custom.flag: CF202 duplicate member 'flag'.");
        d.Add("cf202_wrong_bool_type",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "flag": 1 } } ] }""",
            "items.json: items[0] (id 'a'): custom.flag: CF202 value must be a JSON boolean (true or false), got number 1.");
        d.Add("cf202_wrong_ref_type",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "mate": 3 } } ] }""",
            "items.json: items[0] (id 'a'): custom.mate: CF202 ref value must be a JSON string (an item id), got number 3.");
        d.Add("cf203_above_max_adr_example",
            "{ " + Schema + """, "items": [ { "id": "i0" }, { "id": "i1" }, { "id": "i2" }, { "id": "i3" }, { "id": "iron_sword", "custom": { "rarity_tier": 7 } } ] }""",
            "items.json: items[4] (id 'iron_sword'): custom.rarity_tier: CF203 value 7 is above max 5.");
        d.Add("cf203_below_min",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "rarity_tier": -1 } } ] }""",
            "items.json: items[0] (id 'a'): custom.rarity_tier: CF203 value -1 is below min 0.");
        d.Add("cf203_fraction",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "rarity_tier": 1.5 } } ] }""",
            "items.json: items[0] (id 'a'): custom.rarity_tier: CF203 value 1.5 is not an integer.");
        d.Add("cf203_overflow",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "rarity_tier": 3000000000 } } ] }""",
            "items.json: items[0] (id 'a'): custom.rarity_tier: CF203 value 3000000000 is outside the 32-bit signed integer range.");
        d.Add("cf203_float_not_finite",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "ratio": 1e999 } } ] }""",
            "items.json: items[0] (id 'a'): custom.ratio: CF203 value 1e999 is not a finite single-precision number.");
        d.Add("cf203_float_above_max",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "ratio": 2.5 } } ] }""",
            "items.json: items[0] (id 'a'): custom.ratio: CF203 value 2.5 is above max 1.5.");
        d.Add("cf203_string_too_long_in_bytes",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "label": "\u00e9\u00e9\u00e9" } } ] }""",
            "items.json: items[0] (id 'a'): custom.label: CF203 string is 6 bytes, above maxLength 4.");
        d.Add("cf203_enum_name",
            "{ " + Schema + """, "items": [ { "id": "a", "custom": { "kind": "z" } } ] }""",
            "items.json: items[0] (id 'a'): custom.kind: CF203 value 'z' is not one of the declared values: x, y.");
        d.Add("cf203_ref_not_unsigned",
            "{ " + Schema + """, "abilities": [ { "id": 1, "custom": { "school": "fire", "fk": -1 } } ] }""",
            "abilities.json: abilities[0] (id 1): custom.fk: CF203 value -1 is not an unsigned 32-bit integer.");
        d.Add("cf204_required_missing_adr_example",
            "{ " + Schema + """, "abilities": [ { "id": 3 } ] }""",
            "abilities.json: abilities[0] (id 3): custom: CF204 required field 'school' is missing.");
        d.Add("cf205_item_ref",
            "{ " + Schema + """, "items": [ { "id": "a" }, { "id": "b", "custom": { "mate": "ghost" } } ] }""",
            "items.json: items[1] (id 'b'): custom.mate: CF205 ref 'ghost' names no item.");
        d.Add("cf205_status_ref",
            "{ " + Schema + """, "abilities": [ { "id": 1, "custom": { "school": "fire", "fk": 7 } } ], "statuses": [ { "id": 1 } ] }""",
            "abilities.json: abilities[0] (id 1): custom.fk: CF205 ref 7 names no status.");
        return d;
    }

    [Theory]
    [MemberData(nameof(ExactCases))]
    public void ExactLine_IsReportedWithTheAdrFormat(string name, string json, string expectedLine)
    {
        Outcome o = Run(json);

        Assert.False(o.Ok, name);
        Assert.Equal(new[] { expectedLine }, o.Lines);
        Assert.Same(CustomFieldTable.Empty, o.Table);
    }

    // ── version mismatch, unknown type, ordering ────────────────────────────────

    [Fact]
    public void VersionMismatch_StopsBeforeAnyOtherCheck()
    {
        // schemaVersion 2 with a bad field, a bad value and a missing required field: only CF101.
        Outcome o = Run("""
            { "customFields": { "schemaVersion": 2, "fields": [ { "target": "weapon", "name": "X", "type": "nope" } ] },
              "items": [ { "id": "a", "custom": { "x": 1 } } ] }
            """);

        Assert.False(o.Ok);
        Assert.Equal(
            new[] { Sch + "customFields.schemaVersion: CF101 schemaVersion 2 is not supported; this engine supports 1." },
            o.Lines);
    }

    [Fact]
    public void UnknownType_IsCf104_AndItsValuesAreSkippedSilently()
    {
        Outcome o = Run("""
            { "customFields": { "schemaVersion": 1, "fields": [ { "target": "item", "name": "n", "type": "integer" } ] },
              "items": [ { "id": "a", "custom": { "n": 1 } } ] }
            """);

        Assert.False(o.Ok);
        Assert.Equal(
            new[] { Sch + "customFields.fields[0]: CF104 type 'integer' is not one of bool, int, float, string, enum, ref." },
            o.Lines);
    }

    [Fact]
    public void Errors_SchemaFirst_ThenEntriesInTheOrderGiven_ThenRequiredInDeclarationOrder()
    {
        var schema = CustomJsonValue.Object(new[]
        {
            Member("schemaVersion", CustomJsonValue.Number("1")),
            Member("fields", CustomJsonValue.Array(new[]
            {
                Decl("item", "alpha", "int", ("required", CustomJsonValue.Bool(true))),
                Decl("item", "beta", "bool", ("required", CustomJsonValue.Bool(true))),
                Decl("item", "bad", "nope"),
            })),
        });
        var entries = new List<CustomFieldEntry>
        {
            // Given abilities-style first on purpose: the validator keeps the caller's order.
            CustomFieldEntry.ForEntry(CustomFieldTarget.Ability, "abilities.json", 0, 9, CustomJsonValue.Object(new[] { Member("zz", CustomJsonValue.Null()) })),
            CustomFieldEntry.ForItem("items.json", 0, "x", null),
            CustomFieldEntry.ForItem("items.json", 1, "y", CustomJsonValue.Object(new[] { Member("beta", CustomJsonValue.Bool(true)) })),
        };
        var errors = new List<CustomFieldError>();

        bool ok = CustomFieldTable.TryCreate(schema, entries, CustomFieldTargets.All, errors, out var table);

        Assert.False(ok);
        Assert.Same(CustomFieldTable.Empty, table);
        Assert.Equal(
            new[]
            {
                Sch + "customFields.fields[2]: CF104 type 'nope' is not one of bool, int, float, string, enum, ref.",
                "abilities.json: abilities[0] (id 9): custom.zz: CF201 field 'zz' is not declared for target 'ability'.",
                "items.json: items[0] (id 'x'): custom: CF204 required field 'alpha' is missing.",
                "items.json: items[0] (id 'x'): custom: CF204 required field 'beta' is missing.",
                "items.json: items[1] (id 'y'): custom: CF204 required field 'alpha' is missing.",
            },
            errors.Select(e => e.ToString()).ToArray());
    }

    private static KeyValuePair<string, CustomJsonValue> Member(string name, CustomJsonValue value) => new(name, value);

    private static CustomJsonValue Decl(string target, string name, string type, params (string Key, CustomJsonValue Value)[] extra)
    {
        var members = new List<KeyValuePair<string, CustomJsonValue>>
        {
            Member("target", CustomJsonValue.String(target)),
            Member("name", CustomJsonValue.String(name)),
            Member("type", CustomJsonValue.String(type)),
        };
        foreach (var (key, value) in extra) members.Add(Member(key, value));
        return CustomJsonValue.Object(members);
    }

    [Fact]
    public void Validator_IsDeterministic()
    {
        JsonElement c = GoldenCase("invalid", "error_order_schema_then_files_in_order");
        CustomFieldTargets loaded = CustomFieldTargets.All;

        List<string> first = Run(c.GetProperty("document"), loaded).Lines;
        List<string> second = Run(c.GetProperty("document"), loaded).Lines;

        Assert.NotEmpty(first);
        Assert.Equal(first, second);
    }

    [Fact]
    public void Errors_AreAppendedToTheCallersList_AndOnlyTheNewOnesDecideTheResult()
    {
        var errors = new List<CustomFieldError> { new("earlier.json", "earlier", "CF999", "An earlier error.") };

        bool ok = CustomFieldTable.TryCreate(null, Array.Empty<CustomFieldEntry>(), CustomFieldTargets.All, errors, out var table);

        Assert.True(ok);
        Assert.Same(CustomFieldTable.Empty, table);
        Assert.Single(errors);
    }

    [Fact]
    public void TryCreate_NullErrors_Throws() =>
        Assert.Throws<ArgumentNullException>(() =>
            CustomFieldTable.TryCreate(null, Array.Empty<CustomFieldEntry>(), CustomFieldTargets.All, null!, out _));

    [Fact]
    public void ForEntry_Item_Throws() =>
        Assert.Throws<ArgumentException>(() => CustomFieldEntry.ForEntry(CustomFieldTarget.Item, "items.json", 0, 1, null));

    [Fact]
    public void ErrorToString_IsTheAdrLineFormat()
    {
        var e = new CustomFieldError("items.json", "items[4] (id 'iron_sword'): custom.rarity_tier", "CF203", "value 7 is above max 5.");

        Assert.Equal("items.json: items[4] (id 'iron_sword'): custom.rarity_tier: CF203 value 7 is above max 5.", e.ToString());
    }

    [Fact]
    public void Constants_AreTheFrozenValues()
    {
        Assert.Equal("custom-fields.json", CustomFieldCodes.SchemaFileName);
        Assert.Equal(1, CustomFieldCodes.SupportedSchemaVersion);
        Assert.Equal(64, CustomFieldCodes.MaxFieldsPerTarget);
        Assert.Equal(64, CustomFieldCodes.MaxEnumValues);
        Assert.Equal(256, CustomFieldCodes.MaxStringLength);
        Assert.Equal((int)CustomFieldTargets.All, (int)(CustomFieldTargets.Item | CustomFieldTargets.Ability | CustomFieldTargets.Stat | CustomFieldTargets.Status));
        Assert.Equal(new[] { 1, 2, 3, 4 }, Enum.GetValues<CustomFieldTarget>().Select(t => (int)t).ToArray());
        Assert.Equal(new[] { 1, 2, 3, 4, 5, 6 }, Enum.GetValues<CustomFieldType>().Select(t => (int)t).ToArray());
    }

    // ── the shipped content declares no custom fields ───────────────────────────

    private static string FindContentDirectory()
    {
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        while (dir != null)
        {
            string candidate = Path.Combine(dir.FullName, "content", "items.json");
            if (File.Exists(candidate)) return Path.Combine(dir.FullName, "content");
            dir = dir.Parent;
        }

        throw new DirectoryNotFoundException("Could not find backend/content/ above " + AppContext.BaseDirectory);
    }

    [Fact]
    public void ShippedContent_WithNoCustomFieldsFile_GivesAnEmptyTableAndNoErrors()
    {
        string dir = FindContentDirectory();
        var entries = new List<CustomFieldEntry>();
        int seen = 0;
        foreach (var (file, array, target) in new[]
                 {
                     ("items.json", "items", CustomFieldTarget.Item),
                     ("abilities.json", "abilities", CustomFieldTarget.Ability),
                     ("stats.json", "stats", CustomFieldTarget.Stat),
                     ("statuses.json", "statuses", CustomFieldTarget.Status),
                 })
        {
            string path = Path.Combine(dir, file);
            if (!File.Exists(path)) continue;
            using JsonDocument doc = JsonDocument.Parse(File.ReadAllText(path), ParseOptions);
            if (!doc.RootElement.TryGetProperty(array, out _)) continue;
            AddEntries(doc.RootElement, array, file, target, entries);
            seen++;
        }

        Assert.True(seen >= 1, "no shipped content file was read");
        Assert.NotEmpty(entries);
        Assert.False(File.Exists(Path.Combine(dir, CustomFieldCodes.SchemaFileName)), "the shipped content must declare no custom fields");

        var errors = new List<CustomFieldError>();
        bool ok = CustomFieldTable.TryCreate(null, entries, CustomFieldTargets.All, errors, out CustomFieldTable table);

        Assert.True(ok);
        Assert.Empty(errors);
        Assert.Same(CustomFieldTable.Empty, table);
        Assert.Equal(0, table.SchemaVersion);
        Assert.Empty(table.Fields);
    }

    [Fact]
    public void EmptyTable_AnswersFalseForEverything()
    {
        CustomFieldTable t = CustomFieldTable.Empty;

        Assert.Equal(0, t.SchemaVersion);
        Assert.Empty(t.Fields);
        Assert.False(t.TryGetField(CustomFieldTarget.Item, "rarity_tier", out CustomFieldHandle h));
        Assert.False(h.IsValid);
        Assert.False(t.TryGetInt(h, "iron_sword", out int i));
        Assert.Equal(0, i);
        Assert.False(t.TryGetInt(h, 1u, out _));
        Assert.False(t.HasEnumValue(h, "fire"));
    }

    // ── accessor semantics ──────────────────────────────────────────────────────

    [Fact]
    public void Accessor_WrongTypeWrongKeyInvalidHandleAndForeignHandle_AnswerFalse()
    {
        CustomFieldTable t = GoldenTable("all_types_all_targets");
        CustomFieldTable other = GoldenTable("all_types_all_targets");
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "rarity_tier", out CustomFieldHandle tier));
        Assert.True(t.TryGetField(CustomFieldTarget.Ability, "school", out CustomFieldHandle school));
        Assert.True(other.TryGetField(CustomFieldTarget.Item, "rarity_tier", out CustomFieldHandle foreign));

        // right handle, right key
        Assert.True(t.TryGetInt(tier, "iron_sword", out int v));
        Assert.Equal(2, v);
        // wrong type for the handle
        Assert.False(t.TryGetBool(tier, "iron_sword", out _));
        Assert.False(t.TryGetString(tier, "iron_sword", out string? s));
        Assert.Null(s);
        Assert.False(t.TryGetEnum(tier, "iron_sword", out _));
        // wrong key overload for the handle's target
        Assert.False(t.TryGetInt(tier, 1u, out _));
        Assert.False(t.TryGetEnum(school, "iron_sword", out _));
        // null id, unknown entry
        Assert.False(t.TryGetInt(tier, (string)null!, out _));
        Assert.False(t.TryGetInt(tier, "ghost", out _));
        Assert.False(t.TryGetEnum(school, 99u, out _));
        // invalid and foreign handles
        Assert.False(t.TryGetInt(default, "iron_sword", out _));
        Assert.False(t.TryGetInt(foreign, "iron_sword", out _));
        Assert.False(t.TryGetField(CustomFieldTarget.Item, null!, out _));
        Assert.False(t.TryGetField((CustomFieldTarget)0, "rarity_tier", out _));
        Assert.False(t.TryGetField((CustomFieldTarget)9, "rarity_tier", out _));
        Assert.False(t.TryGetField(CustomFieldTarget.Ability, "tradable", out _));
    }

    [Fact]
    public void Accessor_MissingValue_AnswersDefaultOrFalse()
    {
        CustomFieldTable t = GoldenTable("all_types_all_targets");
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "rarity_tier", out var tier));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "weight", out var weight));
        Assert.True(t.TryGetField(CustomFieldTarget.Stat, "stat_kind", out var kind));

        Assert.True(t.TryGetInt(tier, "steel_sword", out int defaulted));   // declared default 0
        Assert.Equal(0, defaulted);
        Assert.False(t.TryGetFloat(weight, "steel_sword", out float absent)); // no default declared
        Assert.Equal(0f, absent);
        Assert.True(t.TryGetEnum(kind, 2u, out string? name));              // enum default
        Assert.Equal("primary", name);
    }

    [Fact]
    public void Accessor_Enum_ReturnsTheSchemasOwnStringInstance_AndHasEnumValueChecksTheName()
    {
        CustomFieldTable t = GoldenTable("all_types_all_targets");
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "grade", out var grade));
        CustomFieldDeclaration d = t.Fields.First(x => x.Target == CustomFieldTarget.Item && x.Name == "grade");

        Assert.True(t.TryGetEnum(grade, "iron_sword", out string? name));
        Assert.Equal("common", name);
        Assert.Same(d.EnumValues.First(x => x == "common"), name);
        Assert.Equal(new[] { "common", "rare" }, d.EnumValues);

        Assert.True(t.HasEnumValue(grade, "rare"));
        Assert.False(t.HasEnumValue(grade, "epic"));
        Assert.False(t.HasEnumValue(grade, null!));
        Assert.False(t.HasEnumValue(grade, "RARE"));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "rarity_tier", out var tier));
        Assert.False(t.HasEnumValue(tier, "common"));   // not an enum field
        Assert.False(t.HasEnumValue(default, "common"));
    }

    [Fact]
    public void EnumValue_IsItsName_ReorderingAndRemovingNamesNeverChangesAMeaning()
    {
        CustomFieldTable before = GoldenTable("enum_identity_before");
        CustomFieldTable after = GoldenTable("enum_identity_reordered_and_shrunk");
        Assert.True(before.TryGetField(CustomFieldTarget.Item, "element", out var hb));
        Assert.True(after.TryGetField(CustomFieldTarget.Item, "element", out var ha));

        Assert.True(before.TryGetEnum(hb, "a", out string? b1));
        Assert.True(after.TryGetEnum(ha, "a", out string? a1));
        Assert.Equal("frost", b1);
        Assert.Equal("frost", a1);
        Assert.True(before.HasEnumValue(hb, "fire"));
        Assert.False(after.HasEnumValue(ha, "fire"));   // removed: the customer hook can catch it
    }

    [Fact]
    public void Accessor_Ref_ItemTargetAnswersTheStringForm_OtherTargetsTheUintForm()
    {
        CustomFieldTable t = GoldenTable("all_types_all_targets");
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "set_bonus_item", out var toItem));      // ref item
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "linked_ability", out var toAbility));   // ref ability
        Assert.True(t.TryGetField(CustomFieldTarget.Ability, "reaction_status", out var abToStatus)); // ref status
        Assert.True(t.TryGetField(CustomFieldTarget.Status, "source_item", out var stToItem));     // ref item

        Assert.True(t.TryGetRef(toItem, "iron_sword", out string? mate));
        Assert.Equal("steel_sword", mate);
        Assert.False(t.TryGetRef(toItem, "iron_sword", out uint wrongForm));
        Assert.Equal(0u, wrongForm);

        Assert.True(t.TryGetRef(toAbility, "iron_sword", out uint abilityId));
        Assert.Equal(1u, abilityId);
        Assert.False(t.TryGetRef(toAbility, "iron_sword", out string? wrongString));
        Assert.Null(wrongString);

        Assert.True(t.TryGetRef(abToStatus, 1u, out uint statusId));
        Assert.Equal(1u, statusId);
        Assert.False(t.TryGetRef(abToStatus, 2u, out uint _));   // absent: refs have no default

        Assert.True(t.TryGetRef(stToItem, 1u, out string? sword));
        Assert.Equal("iron_sword", sword);
        Assert.False(t.TryGetRef(stToItem, "iron_sword", out string? _));   // wrong key kind for the target
    }

    [Fact]
    public void Declarations_ExposeTheirParameters()
    {
        CustomFieldTable t = GoldenTable("all_types_all_targets");
        CustomFieldDeclaration Get(CustomFieldTarget target, string name) => t.Fields.First(x => x.Target == target && x.Name == name);

        CustomFieldDeclaration tier = Get(CustomFieldTarget.Item, "rarity_tier");
        Assert.Equal(CustomFieldType.Int, tier.Type);
        Assert.True(tier.HasMin && tier.HasMax && tier.HasDefault);
        Assert.Equal(0, tier.IntMin);
        Assert.Equal(5, tier.IntMax);
        Assert.False(tier.Required);

        CustomFieldDeclaration grade = Get(CustomFieldTarget.Item, "grade");
        Assert.True(grade.Required);
        Assert.False(grade.HasDefault);

        CustomFieldDeclaration scale = Get(CustomFieldTarget.Ability, "power_scale");
        Assert.True(scale.HasMin);
        Assert.False(scale.HasMax);
        Assert.Equal(0.5f, scale.FloatMin);

        Assert.Equal(16, Get(CustomFieldTarget.Item, "flavor").MaxLength);
        Assert.Equal(256, Get(CustomFieldTarget.Ability, "cast_text").MaxLength);
        Assert.Equal(CustomFieldTarget.Status, Get(CustomFieldTarget.Ability, "reaction_status").RefTarget);
        Assert.Equal(CustomFieldTarget.Item, Get(CustomFieldTarget.Item, "set_bonus_item").RefTarget);
    }

    [Fact]
    public void ClientItemOnly_IgnoresUnloadedTargets_AndDoesNotCheckRefsToThem()
    {
        CustomFieldTable t = GoldenTable("client_item_only");

        Assert.True(t.TryGetField(CustomFieldTarget.Item, "linked_ability", out var h));
        Assert.True(t.TryGetRef(h, "a", out uint abilityId));
        Assert.Equal(99u, abilityId);   // no ability was loaded, so 99 was not checked
        Assert.True(t.TryGetField(CustomFieldTarget.Ability, "school", out var school));
        Assert.False(t.TryGetEnum(school, 1u, out _));   // ability entries were not loaded
    }

    // ── ContentDatabase ─────────────────────────────────────────────────────────

    [Fact]
    public void ContentDatabase_ExistingConstructors_HaveTheEmptyTable()
    {
        var two = new ContentDatabase(Array.Empty<ItemDefinition>(), "h");
        var three = new ContentDatabase(Array.Empty<ItemDefinition>(), Array.Empty<AbilityDefinition>(), "h");
        var five = new ContentDatabase(
            Array.Empty<ItemDefinition>(), Array.Empty<AbilityDefinition>(),
            Array.Empty<StatDefinition>(), Array.Empty<StatusDefinition>(), "h");

        Assert.Same(CustomFieldTable.Empty, two.CustomFields);
        Assert.Same(CustomFieldTable.Empty, three.CustomFields);
        Assert.Same(CustomFieldTable.Empty, five.CustomFields);
        Assert.Same(CustomFieldTable.Empty, ContentDatabase.Empty.CustomFields);
    }

    [Fact]
    public void ContentDatabase_NewConstructor_KeepsTheGivenTable_AndNeverReturnsNull()
    {
        CustomFieldTable table = GoldenTable("all_types_all_targets");

        var with = new ContentDatabase(
            Array.Empty<ItemDefinition>(), Array.Empty<AbilityDefinition>(),
            Array.Empty<StatDefinition>(), Array.Empty<StatusDefinition>(), table, "h");
        var withNull = new ContentDatabase(
            Array.Empty<ItemDefinition>(), Array.Empty<AbilityDefinition>(),
            Array.Empty<StatDefinition>(), Array.Empty<StatusDefinition>(), null!, "h");

        Assert.Same(table, with.CustomFields);
        Assert.Equal("h", with.Hash);
        Assert.Same(CustomFieldTable.Empty, withNull.CustomFields);
    }

    [Fact]
    public void ContentDatabase_NewConstructor_KeepsTheExistingExceptionBehaviour()
    {
        var item = new[] { new ItemDefinition("dup", "dup", ItemSlot.None, ItemRarity.Common, 1, 0, 0, 0) };

        Assert.Throws<ArgumentException>(() => new ContentDatabase(
            item.Concat(item), Array.Empty<AbilityDefinition>(), Array.Empty<StatDefinition>(),
            Array.Empty<StatusDefinition>(), CustomFieldTable.Empty, "h"));
        Assert.Throws<ArgumentNullException>(() => new ContentDatabase(
            null!, Array.Empty<AbilityDefinition>(), Array.Empty<StatDefinition>(),
            Array.Empty<StatusDefinition>(), CustomFieldTable.Empty, "h"));
        Assert.Throws<ArgumentNullException>(() => new ContentDatabase(
            Array.Empty<ItemDefinition>(), Array.Empty<AbilityDefinition>(), Array.Empty<StatDefinition>(),
            Array.Empty<StatusDefinition>(), CustomFieldTable.Empty, null!));
    }

    // ── allocation ──────────────────────────────────────────────────────────────

    [Fact]
    public void Lookups_AllocateNothing()
    {
        CustomFieldTable t = GoldenTable("all_types_all_targets");
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "rarity_tier", out var tier));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "tradable", out var flag));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "weight", out var weight));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "flavor", out var flavor));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "grade", out var grade));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "set_bonus_item", out var mate));
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "linked_ability", out var toAbility));
        Assert.True(t.TryGetField(CustomFieldTarget.Ability, "school", out var school));
        Assert.True(t.TryGetField(CustomFieldTarget.Ability, "reaction_status", out var toStatus));
        Assert.True(t.TryGetField(CustomFieldTarget.Stat, "hidden", out var hidden));
        Assert.True(t.TryGetField(CustomFieldTarget.Status, "stacks", out var stacks));
        Assert.True(t.TryGetField(CustomFieldTarget.Status, "source_item", out var toItem));
        var invalid = default(CustomFieldHandle);

        long sink = RunLookups(t, tier, flag, weight, flavor, grade, mate, toAbility, school, toStatus, hidden, stacks, toItem, invalid);
        Assert.True(sink > 0);

        long before = GC.GetAllocatedBytesForCurrentThread();
        for (int i = 0; i < 1000; i++)
            sink += RunLookups(t, tier, flag, weight, flavor, grade, mate, toAbility, school, toStatus, hidden, stacks, toItem, invalid);
        long after = GC.GetAllocatedBytesForCurrentThread();

        Assert.True(sink > 0);
        Assert.Equal(0L, after - before);
    }

    private static long RunLookups(
        CustomFieldTable t,
        CustomFieldHandle tier, CustomFieldHandle flag, CustomFieldHandle weight, CustomFieldHandle flavor,
        CustomFieldHandle grade, CustomFieldHandle mate, CustomFieldHandle toAbility, CustomFieldHandle school,
        CustomFieldHandle toStatus, CustomFieldHandle hidden, CustomFieldHandle stacks, CustomFieldHandle toItem,
        CustomFieldHandle invalid)
    {
        long sum = 0;
        if (t.TryGetInt(tier, "iron_sword", out int i)) sum += i + 1;
        if (t.TryGetInt(tier, "steel_sword", out i)) sum += i + 1;          // default
        if (t.TryGetBool(flag, "iron_sword", out bool b)) sum += b ? 1 : 2;
        if (t.TryGetFloat(weight, "iron_sword", out float f)) sum += (long)f;
        if (t.TryGetString(flavor, "iron_sword", out string? s)) sum += s!.Length;
        if (t.TryGetEnum(grade, "iron_sword", out s)) sum += s!.Length;
        if (t.TryGetRef(mate, "iron_sword", out string? r)) sum += r!.Length;
        if (t.TryGetRef(toAbility, "iron_sword", out uint u)) sum += u;
        if (t.TryGetEnum(school, 1u, out s)) sum += s!.Length;
        if (t.TryGetRef(toStatus, 1u, out u)) sum += u;
        if (t.TryGetBool(hidden, 1u, out b)) sum += b ? 1 : 2;
        if (t.TryGetInt(stacks, 2u, out i)) sum += i;                         // default
        if (t.TryGetRef(toItem, 1u, out r)) sum += r!.Length;
        if (t.HasEnumValue(grade, "rare")) sum += 1;

        // false answers allocate nothing either
        if (t.TryGetBool(tier, "iron_sword", out b)) sum += 1000;             // wrong type
        if (t.TryGetInt(tier, 1u, out i)) sum += 1000;                        // wrong key kind
        if (t.TryGetInt(tier, "ghost", out i)) sum += 1000;                   // unknown entry
        if (t.TryGetInt(invalid, "iron_sword", out i)) sum += 1000;           // invalid handle
        if (t.TryGetRef(toItem, 1u, out u)) sum += 1000;                      // wrong ref form
        if (t.TryGetField(CustomFieldTarget.Item, "rarity_tier", out CustomFieldHandle h) && h.IsValid) sum += 1;
        if (t.TryGetField(CustomFieldTarget.Item, "no_such", out h)) sum += 1000;
        return sum;
    }
}
