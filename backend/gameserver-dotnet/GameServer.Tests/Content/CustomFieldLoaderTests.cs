using System.Globalization;
using System.Text;
using System.Text.Json;
using GameServer.Content;
using GameServer.Tests.Golden;
using Shared.GameLogic.Components;
using Shared.GameLogic.Content;
using Shared.GameLogic.Gameplay;
using Xunit;

namespace GameServer.Tests.Content;

/// <summary>
/// ADR-36 decision 4, server leg (X3): <see cref="ContentLoader"/> reads the optional
/// <c>custom-fields.json</c> and the <c>custom</c> member of every entry, validates them through
/// <see cref="CustomFieldTable.TryCreate"/> and the customer hook at boot, and hands the table to
/// the <see cref="ContentDatabase"/> that SGL hooks read. The validator's own rules are tested in
/// <see cref="CustomFieldSchemaTests"/>; this file tests the loader around it.
/// </summary>
public sealed class CustomFieldLoaderTests
{
    private const string GoldenFile = "custom_fields.json";

    // ── fixtures on disk ────────────────────────────────────────────────────────

    /// <summary>
    /// The fixture directory in the source tree, found by walking up from the test binary the
    /// way the other content tests find <c>backend/content</c>. The fixtures are test data, not
    /// shipped content, and are not copied to the output.
    /// </summary>
    private static string FixtureDirectory(string? sub = null)
    {
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        while (dir != null)
        {
            string candidate = Path.Combine(dir.FullName, "Content", "Fixtures", "custom-fields");
            if (File.Exists(Path.Combine(candidate, ContentLoader.ItemsFileName)))
            {
                return sub == null ? candidate : Path.Combine(candidate, sub);
            }

            dir = dir.Parent;
        }

        throw new DirectoryNotFoundException(
            "Content/Fixtures/custom-fields not found above " + AppContext.BaseDirectory);
    }

    private static CustomFieldHandle Field(CustomFieldTable table, CustomFieldTarget target, string name)
    {
        Assert.True(table.TryGetField(target, name, out CustomFieldHandle handle), $"{target}.{name} is not declared");
        return handle;
    }

    private static byte[] Bytes(string json) => Encoding.UTF8.GetBytes(json);

    // ── a valid set loads, and every value is readable ──────────────────────────

    [Fact]
    public void ValidFixture_Loads_AndEveryDeclaredValueIsReadableOnAllFourTargets()
    {
        LoadedContent loaded = ContentLoader.Load(FixtureDirectory());
        CustomFieldTable t = loaded.Database.CustomFields;

        Assert.NotSame(CustomFieldTable.Empty, t);
        Assert.Equal(1, t.SchemaVersion);
        Assert.Equal(15, t.Fields.Count);
        Assert.Equal(3, loaded.Database.ItemCount);

        // Items (string ids).
        CustomFieldHandle tier = Field(t, CustomFieldTarget.Item, "rarity_tier");
        Assert.True(t.TryGetInt(tier, "iron_sword", out int i));
        Assert.Equal(2, i);
        Assert.True(t.TryGetInt(tier, "steel_sword", out i)); // absent: the declared default
        Assert.Equal(0, i);

        CustomFieldHandle tradable = Field(t, CustomFieldTarget.Item, "tradable");
        Assert.True(t.TryGetBool(tradable, "iron_sword", out bool b));
        Assert.False(b);
        Assert.True(t.TryGetBool(tradable, "steel_sword", out b)); // default true
        Assert.True(b);

        CustomFieldHandle weight = Field(t, CustomFieldTarget.Item, "weight");
        Assert.True(t.TryGetFloat(weight, "iron_sword", out float f));
        Assert.Equal(3.5f, f);
        Assert.True(t.TryGetFloat(weight, "steel_sword", out f));
        Assert.Equal(4.25f, f);
        Assert.False(t.TryGetFloat(weight, "minor_health_potion", out _)); // no value, no default

        CustomFieldHandle flavor = Field(t, CustomFieldTarget.Item, "flavor");
        Assert.True(t.TryGetString(flavor, "iron_sword", out string? s));
        Assert.Equal("sturdy", s);
        Assert.False(t.TryGetString(flavor, "steel_sword", out _));

        CustomFieldHandle grade = Field(t, CustomFieldTarget.Item, "grade");
        Assert.True(t.TryGetEnum(grade, "steel_sword", out s));
        Assert.Equal("rare", s);
        Assert.True(t.TryGetEnum(grade, "minor_health_potion", out s));
        Assert.Equal("common", s);
        Assert.True(t.HasEnumValue(grade, "rare"));
        Assert.False(t.HasEnumValue(grade, "epic"));

        CustomFieldHandle setBonus = Field(t, CustomFieldTarget.Item, "set_bonus_item");
        Assert.True(t.TryGetRef(setBonus, "iron_sword", out string? refItem));
        Assert.Equal("steel_sword", refItem);

        // Abilities (numeric ids).
        CustomFieldHandle school = Field(t, CustomFieldTarget.Ability, "school");
        Assert.True(t.TryGetEnum(school, 1u, out s));
        Assert.Equal("fire", s);
        Assert.True(t.TryGetEnum(school, 2u, out s));
        Assert.Equal("frost", s);

        CustomFieldHandle passive = Field(t, CustomFieldTarget.Ability, "passive");
        Assert.True(t.TryGetBool(passive, 1u, out b));
        Assert.False(b);
        Assert.False(t.TryGetBool(passive, 2u, out _));

        CustomFieldHandle scale = Field(t, CustomFieldTarget.Ability, "power_scale");
        Assert.True(t.TryGetFloat(scale, 1u, out f));
        Assert.Equal(1.5f, f);

        CustomFieldHandle reaction = Field(t, CustomFieldTarget.Ability, "reaction_status");
        Assert.True(t.TryGetRef(reaction, 1u, out uint refId));
        Assert.Equal(1u, refId);

        // Stats.
        CustomFieldHandle order = Field(t, CustomFieldTarget.Stat, "display_order");
        Assert.True(t.TryGetInt(order, 1u, out i));
        Assert.Equal(1, i);
        Assert.True(t.TryGetInt(order, 2u, out i));
        Assert.Equal(2, i);

        CustomFieldHandle hidden = Field(t, CustomFieldTarget.Stat, "hidden");
        Assert.True(t.TryGetBool(hidden, 1u, out b)); // default false
        Assert.False(b);
        Assert.True(t.TryGetBool(hidden, 2u, out b));
        Assert.True(b);

        // Statuses.
        CustomFieldHandle tint = Field(t, CustomFieldTarget.Status, "icon_tint");
        Assert.True(t.TryGetString(tint, 1u, out s));
        Assert.Equal("orange", s);
        Assert.False(t.TryGetString(tint, 2u, out _));

        CustomFieldHandle stacks = Field(t, CustomFieldTarget.Status, "stacks");
        Assert.True(t.TryGetInt(stacks, 1u, out i));
        Assert.Equal(3, i);
        Assert.True(t.TryGetInt(stacks, 2u, out i)); // default 1
        Assert.Equal(1, i);

        CustomFieldHandle debuff = Field(t, CustomFieldTarget.Status, "is_debuff");
        Assert.True(t.TryGetBool(debuff, 1u, out b));
        Assert.True(b);
    }

    // ── an invalid schema or value fails the boot with the validator's lines ────

    [Fact]
    public void InvalidFixture_FailsLoad_WithTheExactValidatorLines_InOneReport()
    {
        var ex = Assert.Throws<ContentLoadException>(() => ContentLoader.Load(FixtureDirectory("invalid")));

        const string cf104 =
            "custom-fields.json: customFields.fields[1]: CF104 type 'integer' is not one of bool, int, float, string, enum, ref.";
        const string cf203 =
            "items.json: items[1] (id 'iron_sword'): custom.rarity_tier: CF203 value 7 is above max 5.";

        Assert.Contains(cf104, ex.Message);
        Assert.Contains(cf203, ex.Message);
        Assert.True(ex.Message.IndexOf(cf104, StringComparison.Ordinal) < ex.Message.IndexOf(cf203, StringComparison.Ordinal),
            "the schema error comes before the entry error");
        Assert.Contains("2 problems", ex.Message);
    }

    [Fact]
    public void ContentErrors_AndCustomFieldErrors_ShareOneReport()
    {
        byte[] items = Bytes("""
        { "items": [ { "id": "a", "name": "A", "slot": "bogus", "rarity": "common", "stackMax": 1,
                       "custom": { "n": 9 } } ] }
        """);
        byte[] schema = Bytes("""
        { "customFields": { "schemaVersion": 1,
          "fields": [ { "target": "item", "name": "n", "type": "int", "max": 5 } ] } }
        """);

        var ex = Assert.Throws<ContentLoadException>(() => ContentLoader.LoadFromFiles(new[]
        {
            new ContentLoader.ContentFile("items.json", items),
            new ContentLoader.ContentFile("custom-fields.json", schema),
        }));

        Assert.Contains("slot 'bogus' is not recognised", ex.Message);
        Assert.Contains("items.json: items[0] (id 'a'): custom.n: CF203 value 9 is above max 5.", ex.Message);
    }

    [Fact]
    public void SchemaFile_NotJson_FailsByName()
    {
        var ex = Assert.Throws<ContentLoadException>(() => ContentLoader.LoadFromFiles(new[]
        {
            new ContentLoader.ContentFile("items.json", Bytes("""{ "items": [] }""")),
            new ContentLoader.ContentFile("custom-fields.json", Bytes("{ not json")),
        }));

        Assert.Contains("custom-fields.json", ex.Message);
        Assert.Contains("is not valid JSON", ex.Message);
    }

    [Fact]
    public void SchemaFile_WithAnUnknownTopLevelKey_IsReported()
    {
        var ex = Assert.Throws<ContentLoadException>(() => ContentLoader.LoadFromFiles(new[]
        {
            new ContentLoader.ContentFile("items.json", Bytes("""{ "items": [] }""")),
            new ContentLoader.ContentFile("custom-fields.json", Bytes(
                """{ "customFields": { "schemaVersion": 1, "fields": [] }, "customField": {} }""")),
        }));

        Assert.Contains("custom-fields.json: unknown top-level key 'customField'", ex.Message);
    }

    [Fact]
    public void SchemaFile_WithoutTheCustomFieldsMember_ReportsCf101()
    {
        var ex = Assert.Throws<ContentLoadException>(() => ContentLoader.LoadFromFiles(new[]
        {
            new ContentLoader.ContentFile("items.json", Bytes("""{ "items": [] }""")),
            new ContentLoader.ContentFile("custom-fields.json", Bytes("{ }")),
        }));

        Assert.Contains("CF101", ex.Message);
    }

    // ── the customer hook (CF301) ───────────────────────────────────────────────

    [Fact]
    public void HookMessages_AreFormattedAsCf301_LikeTheAdrExample()
    {
        var errors = new List<string>();

        ContentLoader.AppendCustomFieldHookErrors(
            accepted: false, new[] { "item.rarity_tier must be an int.", "ability.school needs 'fire'." }, errors);

        Assert.Equal(
            new[]
            {
                "custom-fields.json: customFields: CF301 ValidateCustomFields: item.rarity_tier must be an int.",
                "custom-fields.json: customFields: CF301 ValidateCustomFields: ability.school needs 'fire'.",
            },
            errors);
    }

    [Fact]
    public void HookRefusal_WithoutAMessage_StillFailsTheBoot()
    {
        var errors = new List<string>();

        ContentLoader.AppendCustomFieldHookErrors(accepted: false, Array.Empty<string>(), errors);

        string line = Assert.Single(errors);
        Assert.StartsWith("custom-fields.json: customFields: CF301 ValidateCustomFields: ", line);
    }

    [Fact]
    public void HookAcceptance_AppendsNothing()
    {
        var errors = new List<string>();

        ContentLoader.AppendCustomFieldHookErrors(accepted: true, Array.Empty<string>(), errors);

        Assert.Empty(errors);
    }

    [Fact]
    public void DefaultHook_RunsOnTheLoadedTable_AndAppendsNothing()
    {
        // The default body of ContentHooks.ValidateCustomFields accepts every table, so a boot on
        // a valid fixture passes through the call without an error. A customer body that adds a
        // message turns it into the CF301 line pinned above.
        LoadedContent loaded = ContentLoader.Load(FixtureDirectory());
        var errors = new List<string>();

        ContentLoader.AppendCustomFieldHookErrors(loaded.Database.CustomFields, errors);

        Assert.Empty(errors);
    }

    // ── SGL hooks read the value ────────────────────────────────────────────────

    [Fact]
    public void CommandContext_CarriesTheLoadedDatabase_AndAHookReadsAValueThroughIt()
    {
        LoadedContent loaded = ContentLoader.Load(FixtureDirectory());

        // The router builds this context from the live catalog's database, or from the boot
        // database; both are the object the loader produced, so the table rides along.
        var context = new CommandContext(
            "user", "character", 1u, false, default(Vec3), loaded.Database, new byte[8]);

        Assert.Same(loaded.Database, context.Content);
        Assert.Same(loaded.Database.CustomFields, context.Content.CustomFields);

        // What a CommandHooks.Handle body writes: resolve the field once, read by id.
        CustomFieldTable fields = context.Content.CustomFields;
        Assert.True(fields.TryGetField(CustomFieldTarget.Item, "rarity_tier", out CustomFieldHandle tier));
        Assert.True(fields.TryGetInt(tier, "iron_sword", out int value));
        Assert.Equal(2, value);
    }

    [Fact]
    public void CatalogSnapshot_KeepsTheCustomFieldTable_AndServesTheSchema()
    {
        // The router reads context.Content from the live CatalogSnapshot, which rebuilds the
        // ContentDatabase around the economy catalog's items. The table must survive that.
        CatalogSnapshot seed = CatalogSnapshotFactory.LoadSeed(FixtureDirectory());
        CustomFieldTable t = seed.Content.CustomFields;

        Assert.Equal(1, t.SchemaVersion);
        Assert.True(t.TryGetField(CustomFieldTarget.Item, "rarity_tier", out CustomFieldHandle tier));
        Assert.True(t.TryGetInt(tier, "iron_sword", out int value));
        Assert.Equal(2, value);
        Assert.True(t.TryGetField(CustomFieldTarget.Status, "stacks", out CustomFieldHandle stacks));
        Assert.True(t.TryGetInt(stacks, 1u, out value));
        Assert.Equal(3, value);

        using JsonDocument served = JsonDocument.Parse(seed.ContentBytes);
        Assert.True(served.RootElement.TryGetProperty("customFields", out JsonElement schema));
        Assert.Equal(1, schema.GetProperty("schemaVersion").GetInt32());

        CatalogSnapshot withVendors =
            CatalogSnapshotFactory.WithVendorPoints(seed, "map_01", Array.Empty<VendorPoint>());
        Assert.Same(t, withVendors.Content.CustomFields);
    }

    [Fact]
    public void NakamaSourcedSnapshot_ServesRepositoryCustomMembers_AndTheSchema()
    {
        // The Nakama path rewrites items through WriteLegacyItem; the repository "custom"
        // member of each item with the same id must be carried over, byte for byte in value.
        const string published = """
            {"schema":"cuvara.economy-catalog/1","default_locale":"en",
             "currencies":[{"id":"gold","name":{"en":"Gold"},"holder":"account","kind":"soft","cap":0}],
             "items":[
               {"id":"iron_sword","name":{"en":"Iron Sword"},"slot":"weapon","rarity":"uncommon","stack_max":1,"attack":7},
               {"id":"steel_sword","name":{"en":"Steel Sword"},"slot":"weapon","rarity":"rare","stack_max":1,"attack":12},
               {"id":"minor_health_potion","name":{"en":"Potion"},"slot":"none","rarity":"common","stack_max":20},
               {"id":"catalog_only","name":{"en":"Catalog Only"},"slot":"none","rarity":"common","stack_max":1}],
             "reward_tables":[{"id":"default","mob_types":["*"],"entries":[{"resource_id":"gold","delta":10}]}],
             "loot_tables":[],"vendors":[],"offers":[],"bundles":[]}
            """;
        LoadedContent repository = ContentLoader.Load(FixtureDirectory());
        CatalogSnapshot snapshot =
            CatalogSnapshotFactory.FromPublished(1, "catalog-1", Bytes(published), repository);
        Assert.Equal(CatalogSource.Nakama, snapshot.Source);

        using JsonDocument served = JsonDocument.Parse(snapshot.ContentBytes);
        Assert.True(served.RootElement.TryGetProperty("customFields", out _));
        using JsonDocument source = JsonDocument.Parse(File.ReadAllBytes(
            Path.Combine(FixtureDirectory(), ContentLoader.ItemsFileName)), ParseOptions);

        var expected = new Dictionary<string, string>();
        foreach (JsonElement entry in source.RootElement.GetProperty("items").EnumerateArray())
            expected[entry.GetProperty("id").GetString()!] = entry.GetProperty("custom").GetRawText();

        int withCustom = 0;
        foreach (JsonElement item in served.RootElement.GetProperty("items").EnumerateArray())
        {
            string id = item.GetProperty("id").GetString()!;
            if (expected.TryGetValue(id, out string? raw))
            {
                Assert.True(item.TryGetProperty("custom", out JsonElement custom), id + " lost its custom member");
                Assert.Equal(JsonSerializer.Serialize(JsonDocument.Parse(raw).RootElement),
                    JsonSerializer.Serialize(custom));
                withCustom++;
            }
            else
            {
                Assert.False(item.TryGetProperty("custom", out _), id + " must not gain a custom member");
            }
        }

        Assert.Equal(3, withCustom);
        Assert.Equal(4, served.RootElement.GetProperty("items").GetArrayLength());
    }

    [Fact]
    public void NakamaSourcedSnapshot_WithoutCustomMembers_ServesNoCustomKey()
    {
        // The shipped content has no custom members, so the Nakama item rewrite is unchanged
        // (the CatalogSnapshotTests hashes stay identical); this pins the absence directly.
        LoadedContent repository = ContentLoader.Load(ContentLoader.ResolveDefaultDirectory()
            ?? throw new DirectoryNotFoundException("backend/content not found"));
        CatalogSnapshot seed = CatalogSnapshotFactory.LoadSeed(ContentLoader.ResolveDefaultDirectory()!);
        using JsonDocument seedDoc = JsonDocument.Parse(seed.ContentBytes);
        string economy = seedDoc.RootElement.GetProperty("economy").GetRawText();
        CatalogSnapshot published = CatalogSnapshotFactory.FromPublished(1, "catalog-1", Bytes(economy), repository);

        using JsonDocument served = JsonDocument.Parse(published.ContentBytes);
        Assert.False(served.RootElement.TryGetProperty("customFields", out _));
        foreach (JsonElement item in served.RootElement.GetProperty("items").EnumerateArray())
            Assert.False(item.TryGetProperty("custom", out _));
    }

    // ── no schema file: behaviour unchanged ─────────────────────────────────────

    [Fact]
    public void ShippedContent_HasNoSchemaFile_LoadsWithAnEmptyTable_AndServesNoCustomFields()
    {
        string dir = ContentLoader.ResolveDefaultDirectory()
                     ?? throw new DirectoryNotFoundException("backend/content not found");
        Assert.False(File.Exists(Path.Combine(dir, ContentLoader.CustomFieldsFileName)),
            "the shipped content must declare no custom fields");

        LoadedContent loaded = ContentLoader.Load(dir);

        Assert.Same(CustomFieldTable.Empty, loaded.Database.CustomFields);
        Assert.Equal(ContentLoader.ComputeHash(loaded.CanonicalBytes), loaded.Hash);

        using JsonDocument doc = JsonDocument.Parse(loaded.CanonicalBytes);
        string[] keys = doc.RootElement.EnumerateObject().Select(p => p.Name).ToArray();
        Assert.DoesNotContain("customFields", keys);
        Assert.Equal(new[] { "items", "abilities", "stats", "statuses" }, keys);
    }

    [Fact]
    public void SingleDocument_WithoutASchema_IsServedVerbatim_WithAnEmptyTable()
    {
        byte[] input = Bytes("""
        { "items": [ { "id": "a", "name": "A", "slot": "none", "rarity": "common", "stackMax": 1, "custom": {} } ] }
        """);

        LoadedContent loaded = ContentLoader.LoadFromBytes(input, "items.json");

        Assert.Equal(input, loaded.CanonicalBytes);
        Assert.Same(CustomFieldTable.Empty, loaded.Database.CustomFields);
    }

    [Fact]
    public void NoSchema_ANonEmptyCustomObject_FailsWithCf201()
    {
        byte[] input = Bytes("""
        { "items": [ { "id": "a", "name": "A", "slot": "none", "rarity": "common", "stackMax": 1,
                       "custom": { "x": 1 } } ] }
        """);

        var ex = Assert.Throws<ContentLoadException>(() => ContentLoader.LoadFromBytes(input, "items.json"));

        Assert.Contains("items.json: items[0] (id 'a'): custom.x: CF201 ", ex.Message);
    }

    [Fact]
    public void SchemaPlusOneDocument_IsComposed_WithTheSchemaAfterStatuses()
    {
        byte[] items = Bytes("""
        { "items": [ { "id": "a", "name": "A", "slot": "none", "rarity": "common", "stackMax": 1,
                       "custom": { "n": 3 } } ] }
        """);
        byte[] schema = Bytes("""
        { "customFields": { "schemaVersion": 1,
          "fields": [ { "target": "item", "name": "n", "type": "int" } ] } }
        """);

        LoadedContent loaded = ContentLoader.LoadFromFiles(new[]
        {
            new ContentLoader.ContentFile("items.json", items),
            new ContentLoader.ContentFile("custom-fields.json", schema),
        });

        using JsonDocument doc = JsonDocument.Parse(loaded.CanonicalBytes);
        Assert.Equal(new[] { "items", "customFields" }, doc.RootElement.EnumerateObject().Select(p => p.Name).ToArray());
        Assert.NotEqual(items, loaded.CanonicalBytes);
        Assert.Equal(ContentLoader.ComputeHash(loaded.CanonicalBytes), loaded.Hash);
    }

    // ── served document ─────────────────────────────────────────────────────────

    [Fact]
    public void ServedDocument_CarriesCustomFields_AfterStatuses_AndTheCustomMembers()
    {
        LoadedContent loaded = ContentLoader.Load(FixtureDirectory());

        using JsonDocument doc = JsonDocument.Parse(loaded.CanonicalBytes);
        JsonElement root = doc.RootElement;
        Assert.Equal(
            new[] { "items", "abilities", "stats", "statuses", "customFields" },
            root.EnumerateObject().Select(p => p.Name).ToArray());
        Assert.Equal(ContentLoader.ComputeHash(loaded.CanonicalBytes), loaded.Hash);
        Assert.Equal(loaded.Hash, loaded.Database.Hash);

        JsonElement schema = root.GetProperty("customFields");
        Assert.Equal(1, schema.GetProperty("schemaVersion").GetInt32());
        Assert.Equal(15, schema.GetProperty("fields").GetArrayLength());

        JsonElement sword = root.GetProperty("items")[0];
        Assert.Equal(2, sword.GetProperty("custom").GetProperty("rarity_tier").GetInt32());
        Assert.Equal("sturdy", sword.GetProperty("custom").GetProperty("flavor").GetString());
        Assert.Equal("fire", root.GetProperty("abilities")[0].GetProperty("custom").GetProperty("school").GetString());
        Assert.Equal(2, root.GetProperty("stats")[1].GetProperty("custom").GetProperty("display_order").GetInt32());
        Assert.Equal(JsonValueKind.Object, root.GetProperty("statuses")[1].GetProperty("custom").ValueKind);
    }

    // ── golden vectors through the server loader ────────────────────────────────

    private static readonly JsonDocumentOptions ParseOptions = new()
    {
        CommentHandling = JsonCommentHandling.Skip,
        AllowTrailingCommas = true,
    };

    private static JsonElement GoldenRoot()
    {
        string text = File.ReadAllText(GoldenVectors.PathTo(GoldenFile));
        using JsonDocument doc = JsonDocument.Parse(text, ParseOptions);
        return doc.RootElement.Clone();
    }

    private static bool LoadsAllFourTargets(JsonElement c) => c.GetProperty("loadedTargets").GetArrayLength() == 4;

    /// <summary>
    /// Cases whose <c>loadedTargets</c> is all four: what the server loads. A client-mode case
    /// (items only) is not replayed here, because the server checks a superset and would report
    /// more than the case expects; <see cref="ClientModeCase_IsCheckedByTheServerAgainstEveryTarget"/>
    /// pins that.
    /// </summary>
    private static TheoryData<string> CaseNames(string list)
    {
        var data = new TheoryData<string>();
        foreach (JsonElement c in GoldenRoot().GetProperty(list).EnumerateArray())
        {
            if (LoadsAllFourTargets(c)) data.Add(c.GetProperty("name").GetString()!);
        }

        return data;
    }

    public static TheoryData<string> ValidCaseNames() => CaseNames("valid");

    public static TheoryData<string> InvalidCaseNames() => CaseNames("invalid");

    private static JsonElement GoldenCase(string list, string name) =>
        GoldenRoot().GetProperty(list).EnumerateArray().First(c => c.GetProperty("name").GetString() == name);

    /// <summary>
    /// Builds the content files of a golden document: the arrays and the schema as written, with
    /// the fields the content parser requires but the vectors leave out added to each entry.
    /// <c>custom</c> members are copied token by token, duplicates included.
    /// </summary>
    private static List<ContentLoader.ContentFile> BuildFiles(JsonElement document)
    {
        var files = new List<ContentLoader.ContentFile>
        {
            new("items.json", WriteArrayFile(document, "items")),
        };

        foreach (string key in new[] { "abilities", "stats", "statuses" })
        {
            if (document.TryGetProperty(key, out _)) files.Add(new(key + ".json", WriteArrayFile(document, key)));
        }

        if (document.TryGetProperty("customFields", out JsonElement schema))
        {
            using var stream = new MemoryStream();
            using (var writer = new Utf8JsonWriter(stream))
            {
                writer.WriteStartObject();
                writer.WritePropertyName("customFields");
                schema.WriteTo(writer);
                writer.WriteEndObject();
            }

            files.Add(new("custom-fields.json", stream.ToArray()));
        }

        return files;
    }

    private static byte[] WriteArrayFile(JsonElement document, string key)
    {
        using var stream = new MemoryStream();
        using (var writer = new Utf8JsonWriter(stream))
        {
            writer.WriteStartObject();
            writer.WritePropertyName(key);
            writer.WriteStartArray();
            if (document.TryGetProperty(key, out JsonElement array))
            {
                foreach (JsonElement entry in array.EnumerateArray()) WriteEntry(writer, entry, key);
            }

            writer.WriteEndArray();
            writer.WriteEndObject();
        }

        return stream.ToArray();
    }

    private static void WriteEntry(Utf8JsonWriter writer, JsonElement entry, string key)
    {
        var present = new HashSet<string>(StringComparer.Ordinal);
        writer.WriteStartObject();
        foreach (JsonProperty property in entry.EnumerateObject())
        {
            present.Add(property.Name);
            writer.WritePropertyName(property.Name);
            property.Value.WriteTo(writer);
        }

        string id = entry.GetProperty("id").ToString();
        switch (key)
        {
            case "items":
                Default(writer, present, "name", id);
                Default(writer, present, "slot", "none");
                Default(writer, present, "rarity", "common");
                Default(writer, present, "stackMax", 1);
                break;
            case "abilities":
                Default(writer, present, "name", "Ability " + id);
                Default(writer, present, "delivery", "entity");
                Default(writer, present, "range", 5);
                Default(writer, present, "cooldownTicks", 1);
                if (!present.Contains("effects"))
                {
                    writer.WritePropertyName("effects");
                    writer.WriteStartArray();
                    writer.WriteStartObject();
                    writer.WriteString("kind", "damage");
                    writer.WriteNumber("power", 1);
                    writer.WriteEndObject();
                    writer.WriteEndArray();
                }

                break;
            case "stats":
                Default(writer, present, "key", "stat_" + id);
                Default(writer, present, "default", 0);
                break;
            case "statuses":
                Default(writer, present, "key", "status_" + id);
                Default(writer, present, "durationTicks", 60);
                break;
        }

        writer.WriteEndObject();
    }

    private static void Default(Utf8JsonWriter writer, HashSet<string> present, string name, string value)
    {
        if (!present.Contains(name)) writer.WriteString(name, value);
    }

    private static void Default(Utf8JsonWriter writer, HashSet<string> present, string name, int value)
    {
        if (!present.Contains(name)) writer.WriteNumber(name, value);
    }

    [Theory]
    [MemberData(nameof(ValidCaseNames))]
    public void Golden_ValidCase_LoadsThroughTheServerLoader_AndEveryLookupMatches(string name)
    {
        JsonElement c = GoldenCase("valid", name);

        LoadedContent loaded = ContentLoader.LoadFromFiles(BuildFiles(c.GetProperty("document")));

        CustomFieldTable table = loaded.Database.CustomFields;
        Assert.Equal(c.GetProperty("schemaVersion").GetInt32(), table.SchemaVersion);
        Assert.Equal(
            c.GetProperty("expectedFields").EnumerateArray().Select(x => x.GetString()!).ToList(),
            table.Fields.Select(d => d.Target.ToString().ToLowerInvariant() + "." + d.Name).ToList());

        foreach (JsonElement v in c.GetProperty("values").EnumerateArray()) AssertLookup(table, name, v);
    }

    [Theory]
    [MemberData(nameof(InvalidCaseNames))]
    public void Golden_InvalidCase_FailsTheBoot_WithTheExpectedLinesInOrder(string name)
    {
        JsonElement c = GoldenCase("invalid", name);

        var ex = Assert.Throws<ContentLoadException>(
            () => ContentLoader.LoadFromFiles(BuildFiles(c.GetProperty("document"))));

        int from = 0;
        foreach (JsonElement e in c.GetProperty("expected").EnumerateArray())
        {
            string prefix = e.GetProperty("file").GetString() + ": " + e.GetProperty("path").GetString() + ": " +
                            e.GetProperty("code").GetString() + " ";
            int at = ex.Message.IndexOf(prefix, from, StringComparison.Ordinal);
            Assert.True(at >= 0, name + ": missing or out of order: " + prefix + "\n" + ex.Message);
            from = at + prefix.Length;
        }
    }

    [Fact]
    public void ClientModeCase_IsCheckedByTheServerAgainstEveryTarget()
    {
        // client_item_only is valid for a reader that loads items only. The server loads all four
        // targets and checks everything, so it reports what the client never sees: ability 1 lacks
        // the required 'school' (CF204) and ability 2 has a custom member that is not an object
        // (CF202). The server's error list is a superset of the client's (none here).
        JsonElement c = GoldenCase("valid", "client_item_only");
        Assert.False(LoadsAllFourTargets(c));

        var ex = Assert.Throws<ContentLoadException>(
            () => ContentLoader.LoadFromFiles(BuildFiles(c.GetProperty("document"))));

        Assert.Contains("abilities.json: abilities[0] (id 1): custom: CF204 ", ex.Message);
        Assert.Contains("CF202", ex.Message);
    }

    private static void AssertLookup(CustomFieldTable table, string caseName, JsonElement v)
    {
        CustomFieldTarget target = Enum.Parse<CustomFieldTarget>(v.GetProperty("target").GetString()!, ignoreCase: true);
        string id = v.GetProperty("id").GetString()!;
        string field = v.GetProperty("field").GetString()!;
        bool found = v.GetProperty("found").GetBoolean();
        string expected = v.GetProperty("value").GetString()!;
        string what = $"{caseName}: {target} {id} {field}";

        if (!table.TryGetField(target, field, out CustomFieldHandle h))
        {
            Assert.False(found, what + " expected a value but the field is not declared");
            return;
        }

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

    private static (bool Ok, string Text) Read(
        CustomFieldTable table, CustomFieldHandle h, CustomFieldTarget target, string id, string field)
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
}
