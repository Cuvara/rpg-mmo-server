using System;
using System.Collections.Generic;
using System.Text.Json;
using Shared.GameLogic.Content;

namespace GameServer.Content;

/// <summary>
/// The server's half of ADR-36 decision 4 parsing: turns the <c>customFields</c> schema and the
/// <c>custom</c> member of every content entry into the parser-neutral
/// <see cref="CustomJsonValue"/> tree that <see cref="CustomFieldTable.TryCreate"/> validates.
/// </summary>
/// <remarks>
/// <para>
/// Walks a <see cref="JsonDocument"/> element by element. No reflection serializer and no
/// <c>JsonSerializer</c> call on <c>object</c> or <c>dynamic</c> is involved, so the code is
/// NativeAOT-safe and <c>JsonReflectionGuardTests</c> stays green. Number tokens keep their
/// raw text (<see cref="JsonElement.GetRawText"/>), so the validator, not this walk, decides
/// whether <c>2.0</c> is an int. Object members keep document order and duplicates, because
/// the validator reports a repeated member.
/// </para>
/// <para>Boot-only code: it runs once per content load and is never on the tick path.</para>
/// </remarks>
internal static class CustomFieldJson
{
    /// <summary>The reserved member that carries an entry's custom values.</summary>
    public const string CustomMember = "custom";

    /// <summary>The single top-level key of <c>custom-fields.json</c>.</summary>
    public const string SchemaMember = "customFields";

    /// <summary>Converts one JSON element into the validator's value tree.</summary>
    public static CustomJsonValue ToValue(JsonElement element)
    {
        switch (element.ValueKind)
        {
            case JsonValueKind.True:
                return CustomJsonValue.Bool(true);
            case JsonValueKind.False:
                return CustomJsonValue.Bool(false);
            case JsonValueKind.Number:
                return CustomJsonValue.Number(element.GetRawText());
            case JsonValueKind.String:
                return CustomJsonValue.String(element.GetString() ?? string.Empty);
            case JsonValueKind.Array:
            {
                var items = new List<CustomJsonValue>(element.GetArrayLength());
                foreach (JsonElement item in element.EnumerateArray()) items.Add(ToValue(item));
                return CustomJsonValue.Array(items);
            }

            case JsonValueKind.Object:
            {
                var members = new List<KeyValuePair<string, CustomJsonValue>>();
                foreach (JsonProperty property in element.EnumerateObject())
                {
                    members.Add(new KeyValuePair<string, CustomJsonValue>(property.Name, ToValue(property.Value)));
                }

                return CustomJsonValue.Object(members);
            }

            default:
                return CustomJsonValue.Null();
        }
    }

    /// <summary>
    /// The schema document handed to the validator: the value of <c>customFields</c>, or an
    /// empty object when the file has no such member (the validator then reports the missing
    /// <c>schemaVersion</c> as <c>CF101</c> instead of this code inventing a message).
    /// </summary>
    public static CustomJsonValue SchemaValue(JsonElement root)
    {
        if (root.ValueKind == JsonValueKind.Object)
        {
            foreach (JsonProperty property in root.EnumerateObject())
            {
                if (string.Equals(property.Name, SchemaMember, StringComparison.Ordinal))
                {
                    return ToValue(property.Value);
                }
            }
        }

        return CustomJsonValue.Object(new List<KeyValuePair<string, CustomJsonValue>>());
    }

    /// <summary>
    /// Appends a line for every top-level key of <c>custom-fields.json</c> other than
    /// <c>customFields</c> and <c>$comment</c>. The ADR gives the file a single top-level key; an
    /// extra one is almost always a misspelled <c>customFields</c>.
    /// </summary>
    public static void CheckSchemaFileKeys(JsonElement root, string fileName, List<string> errors)
    {
        if (root.ValueKind != JsonValueKind.Object) return;
        foreach (JsonProperty property in root.EnumerateObject())
        {
            if (string.Equals(property.Name, SchemaMember, StringComparison.Ordinal)) continue;
            if (string.Equals(property.Name, "$comment", StringComparison.Ordinal)) continue;
            errors.Add($"{fileName}: unknown top-level key '{property.Name}'. The file has the single key " +
                       $"'{SchemaMember}'; a misspelled key would load as a game with no custom fields.");
        }
    }

    /// <summary>
    /// Appends one <see cref="CustomFieldEntry"/> for every object of the <paramref name="arrayKey"/>
    /// array of <paramref name="root"/> that carries a usable <c>id</c>, with its position in the
    /// array and its <c>custom</c> member (null when absent). An entry without a usable id is
    /// skipped: the content conversion already reports it.
    /// </summary>
    public static void CollectEntries(
        JsonElement root,
        string arrayKey,
        CustomFieldTarget target,
        string fileName,
        List<CustomFieldEntry> entries)
    {
        if (root.ValueKind != JsonValueKind.Object) return;
        if (!TryGetMember(root, arrayKey, StringComparison.OrdinalIgnoreCase, out JsonElement array)) return;
        if (array.ValueKind != JsonValueKind.Array) return;

        int index = 0;
        foreach (JsonElement element in array.EnumerateArray())
        {
            int position = index++;
            if (element.ValueKind != JsonValueKind.Object) continue;
            if (!TryGetMember(element, "id", StringComparison.OrdinalIgnoreCase, out JsonElement id)) continue;

            CustomJsonValue? custom = TryGetMember(element, CustomMember, StringComparison.Ordinal, out JsonElement c)
                ? ToValue(c)
                : null;

            if (target == CustomFieldTarget.Item)
            {
                if (id.ValueKind != JsonValueKind.String) continue;
                entries.Add(CustomFieldEntry.ForItem(fileName, position, id.GetString() ?? string.Empty, custom));
            }
            else
            {
                if (id.ValueKind != JsonValueKind.Number || !id.TryGetUInt32(out uint entryId)) continue;
                entries.Add(CustomFieldEntry.ForEntry(target, fileName, position, entryId, custom));
            }
        }
    }

    private static bool TryGetMember(
        JsonElement obj, string name, StringComparison comparison, out JsonElement value)
    {
        foreach (JsonProperty property in obj.EnumerateObject())
        {
            if (string.Equals(property.Name, name, comparison))
            {
                value = property.Value;
                return true;
            }
        }

        value = default;
        return false;
    }
}
