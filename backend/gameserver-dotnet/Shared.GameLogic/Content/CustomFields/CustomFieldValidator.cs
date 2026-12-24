using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;
using System.Globalization;
using System.Text;

namespace Shared.GameLogic.Content
{
    /// <summary>
    /// The custom field schema parser and entry value validator behind
    /// <see cref="CustomFieldTable.TryCreate"/>. Pure and deterministic: the same input gives the
    /// same ordered errors and the same table. Never throws on bad content.
    /// </summary>
    internal static class CustomFieldValidator
    {
        private const string SchemaFile = CustomFieldCodes.SchemaFileName;

        private struct Scalar
        {
            public bool B;
            public int I;
            public float F;
            public string? S;
        }

        private enum IntParse
        {
            Ok,
            NotInteger,
            OutOfRange,
        }

        internal static bool TryCreate(
            CustomJsonValue? schemaDocument,
            IReadOnlyList<CustomFieldEntry>? entries,
            CustomFieldTargets loaded,
            List<CustomFieldError> errors,
            out CustomFieldTable table)
        {
            int start = errors.Count;
            var decls = new List<CustomFieldDeclaration>();
            var declared = new HashSet<string>[5];
            var perTargetCount = new int[5];
            for (int i = 0; i < 5; i++) declared[i] = new HashSet<string>(StringComparer.Ordinal);

            int schemaVersion = 0;
            if (schemaDocument != null
                && !ParseSchema(schemaDocument, errors, decls, declared, perTargetCount, out schemaVersion))
            {
                table = CustomFieldTable.Empty;
                return false;
            }

            // Per-target indexes over the valid declarations.
            var byName = new Dictionary<string, int>[5];
            var perTarget = new List<int>[5];
            for (int i = 0; i < 5; i++)
            {
                byName[i] = new Dictionary<string, int>(StringComparer.Ordinal);
                perTarget[i] = new List<int>();
            }

            for (int f = 0; f < decls.Count; f++)
            {
                CustomFieldDeclaration d = decls[f];
                int t = (int)d.Target;
                d.LocalIndex = perTarget[t].Count;
                perTarget[t].Add(f);
                byName[t].Add(d.Name, f);
            }

            // Pass 1: one row per entry of a loaded target, so refs and required checks see every id.
            var rowCount = new int[5];
            var itemRows = new Dictionary<string, int>(StringComparer.Ordinal);
            var entryRows = new Dictionary<uint, int>[5];
            for (int i = 0; i < 5; i++) entryRows[i] = new Dictionary<uint, int>();

            int entryTotal = entries == null ? 0 : entries.Count;
            var rowOf = new int[entryTotal];
            for (int i = 0; i < entryTotal; i++)
            {
                CustomFieldEntry? e = entries![i];
                rowOf[i] = -1;
                if (e == null || !IsLoaded(loaded, e.Target)) continue;
                int t = (int)e.Target;
                int row = rowCount[t]++;
                rowOf[i] = row;
                if (e.Target == CustomFieldTarget.Item)
                {
                    string id = e.ItemId ?? string.Empty;
                    if (!itemRows.ContainsKey(id)) itemRows.Add(id, row);
                }
                else if (!entryRows[t].ContainsKey(e.EntryId))
                {
                    entryRows[t].Add(e.EntryId, row);
                }
            }

            var columns = new CustomFieldTable.Column[decls.Count];
            for (int f = 0; f < decls.Count; f++)
            {
                columns[f] = new CustomFieldTable.Column(decls[f], rowCount[(int)decls[f].Target]);
            }

            // Pass 2: entry values, in the order given.
            var seen = new bool[5][];
            for (int i = 1; i <= 4; i++) seen[i] = new bool[perTarget[i].Count];

            for (int i = 0; i < entryTotal; i++)
            {
                CustomFieldEntry? e = entries![i];
                if (e == null || rowOf[i] < 0) continue;
                ValidateEntry(
                    e, rowOf[i], loaded, errors, decls, columns, byName, perTarget, declared, seen,
                    itemRows, entryRows);
            }

            if (errors.Count != start)
            {
                table = CustomFieldTable.Empty;
                return false;
            }

            if (schemaDocument == null)
            {
                table = CustomFieldTable.Empty;
                return true;
            }

            table = new CustomFieldTable(schemaVersion, decls.ToArray(), columns, byName, itemRows, entryRows);
            return true;
        }

        // ── schema ──────────────────────────────────────────────────────────────

        private static bool ParseSchema(
            CustomJsonValue doc,
            List<CustomFieldError> errors,
            List<CustomFieldDeclaration> decls,
            HashSet<string>[] declared,
            int[] perTargetCount,
            out int schemaVersion)
        {
            schemaVersion = 0;
            string supported = CustomFieldCodes.SupportedSchemaVersion.ToString(CultureInfo.InvariantCulture);
            if (doc.Kind != CustomJsonKind.Object)
            {
                Add(errors, SchemaFile, "customFields", CustomFieldCodes.CF101,
                    "customFields must be a JSON object, got " + Describe(doc) + ".");
                return false;
            }

            CustomJsonValue? version = Find(doc, "schemaVersion");
            if (version == null)
            {
                Add(errors, SchemaFile, "customFields.schemaVersion", CustomFieldCodes.CF101,
                    "schemaVersion is missing; this engine supports " + supported + ".");
                return false;
            }

            if (version.Kind != CustomJsonKind.Number || !IsIntegerToken(version.Text))
            {
                Add(errors, SchemaFile, "customFields.schemaVersion", CustomFieldCodes.CF101,
                    "schemaVersion must be an integer, got " + Describe(version) + ".");
                return false;
            }

            if (version.Text != supported)
            {
                Add(errors, SchemaFile, "customFields.schemaVersion", CustomFieldCodes.CF101,
                    "schemaVersion " + version.Text + " is not supported; this engine supports " + supported + ".");
                return false;
            }

            schemaVersion = CustomFieldCodes.SupportedSchemaVersion;

            CustomJsonValue? fields = Find(doc, "fields");
            if (fields == null)
            {
                Add(errors, SchemaFile, "customFields.fields", CustomFieldCodes.CF101, "fields is missing.");
                return true;
            }

            if (fields.Kind != CustomJsonKind.Array)
            {
                Add(errors, SchemaFile, "customFields.fields", CustomFieldCodes.CF101,
                    "fields must be a JSON array, got " + Describe(fields) + ".");
                return true;
            }

            for (int i = 0; i < fields.Items.Count; i++)
            {
                string path = "customFields.fields[" + i.ToString(CultureInfo.InvariantCulture) + "]";
                CustomFieldDeclaration? d = ParseDeclaration(fields.Items[i], path, errors, declared, perTargetCount);
                if (d != null)
                {
                    decls.Add(d);
                    perTargetCount[(int)d.Target]++;
                }
            }

            return true;
        }

        private static CustomFieldDeclaration? ParseDeclaration(
            CustomJsonValue node,
            string path,
            List<CustomFieldError> errors,
            HashSet<string>[] declared,
            int[] perTargetCount)
        {
            int start = errors.Count;
            if (node.Kind != CustomJsonKind.Object)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                    "field declaration must be a JSON object, got " + Describe(node) + ".");
                return null;
            }

            var members = new HashSet<string>(StringComparer.Ordinal);
            foreach (KeyValuePair<string, CustomJsonValue> m in node.Members)
            {
                if (!members.Add(m.Key))
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105, "duplicate member '" + m.Key + "'.");
                }
            }

            // target
            CustomFieldTarget target = 0;
            bool targetOk = false;
            CustomJsonValue? tv = Find(node, "target");
            if (tv == null)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF102, "target is missing.");
            }
            else if (tv.Kind != CustomJsonKind.String)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF102,
                    "target must be a JSON string, got " + Describe(tv) + ".");
            }
            else if (!TryParseTarget(tv.Text, out target))
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF102,
                    "target '" + tv.Text + "' is not one of item, ability, stat, status.");
            }
            else
            {
                targetOk = true;
            }

            // name
            string name = string.Empty;
            bool nameOk = false;
            CustomJsonValue? nv = Find(node, "name");
            if (nv == null)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF103, "name is missing.");
            }
            else if (nv.Kind != CustomJsonKind.String)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF103,
                    "name must be a JSON string, got " + Describe(nv) + ".");
            }
            else if (!IsValidName(nv.Text))
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF103,
                    "name '" + nv.Text + "' does not match ^[a-z][a-z0-9_]{0,31}$.");
            }
            else
            {
                name = nv.Text!;
                nameOk = true;
            }

            if (targetOk && nameOk && !declared[(int)target].Add(name))
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF103,
                    "name '" + name + "' is already declared for target '" + TargetName(target) + "'.");
                nameOk = false;
            }

            // type
            CustomFieldType type = 0;
            bool typeOk = false;
            CustomJsonValue? yv = Find(node, "type");
            if (yv == null)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF104, "type is missing.");
            }
            else if (yv.Kind != CustomJsonKind.String)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF104,
                    "type must be a JSON string, got " + Describe(yv) + ".");
            }
            else if (!TryParseType(yv.Text, out type))
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF104,
                    "type '" + yv.Text + "' is not one of bool, int, float, string, enum, ref.");
            }
            else
            {
                typeOk = true;
            }

            // required
            bool required = false;
            CustomJsonValue? rv = Find(node, "required");
            if (rv != null)
            {
                if (rv.Kind == CustomJsonKind.True)
                {
                    required = true;
                }
                else if (rv.Kind != CustomJsonKind.False)
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                        "required must be true or false, got " + Describe(rv) + ".");
                }
            }

            if (!typeOk)
            {
                return null;
            }

            // unknown parameters for this type
            foreach (KeyValuePair<string, CustomJsonValue> m in node.Members)
            {
                if (!IsAllowedMember(type, m.Key))
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                        "unknown parameter '" + m.Key + "' for type '" + TypeName(type) + "'.");
                }
            }

            var d = new CustomFieldDeclaration(targetOk ? target : 0, nameOk ? name : string.Empty, type);
            d.Required = required;
            bool paramsOk = ParseParameters(node, path, errors, type, d);

            // default
            CustomJsonValue? dv = Find(node, "default");
            if (dv != null)
            {
                if (type == CustomFieldType.Ref)
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105, "a ref field may not declare a default.");
                }
                else if (required)
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105, "a required field may not declare a default.");
                }
                else if (paramsOk)
                {
                    if (CheckScalar(d, dv, out string _, out string message, out Scalar s))
                    {
                        d.HasDefault = true;
                        d.DefaultBool = s.B;
                        d.DefaultInt = s.I;
                        d.DefaultFloat = s.F;
                        d.DefaultString = s.S;
                    }
                    else
                    {
                        Add(errors, SchemaFile, path, CustomFieldCodes.CF105, "default is not valid: " + message);
                    }
                }
            }

            if (errors.Count != start || !targetOk || !nameOk)
            {
                return null;
            }

            if (perTargetCount[(int)target] >= CustomFieldCodes.MaxFieldsPerTarget)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF106,
                    "target '" + TargetName(target) + "' already declares " +
                    CustomFieldCodes.MaxFieldsPerTarget.ToString(CultureInfo.InvariantCulture) +
                    " fields; field '" + name + "' exceeds the limit.");
                return null;
            }

            return d;
        }

        private static bool ParseParameters(
            CustomJsonValue node,
            string path,
            List<CustomFieldError> errors,
            CustomFieldType type,
            CustomFieldDeclaration d)
        {
            int start = errors.Count;
            switch (type)
            {
                case CustomFieldType.Int:
                {
                    bool hasMin = ParseIntParam(node, "min", path, errors, out int min);
                    bool hasMax = ParseIntParam(node, "max", path, errors, out int max);
                    d.HasMin = hasMin;
                    d.HasMax = hasMax;
                    d.IntMin = min;
                    d.IntMax = max;
                    if (hasMin && hasMax && min > max)
                    {
                        Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                            "min " + min.ToString(CultureInfo.InvariantCulture) + " is above max " +
                            max.ToString(CultureInfo.InvariantCulture) + ".");
                    }

                    break;
                }

                case CustomFieldType.Float:
                {
                    bool hasMin = ParseFloatParam(node, "min", path, errors, out float min);
                    bool hasMax = ParseFloatParam(node, "max", path, errors, out float max);
                    d.HasMin = hasMin;
                    d.HasMax = hasMax;
                    d.FloatMin = min;
                    d.FloatMax = max;
                    if (hasMin && hasMax && min > max)
                    {
                        Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                            "min " + FormatFloat(min) + " is above max " + FormatFloat(max) + ".");
                    }

                    break;
                }

                case CustomFieldType.String:
                {
                    d.MaxLength = CustomFieldCodes.MaxStringLength;
                    CustomJsonValue? ml = Find(node, "maxLength");
                    if (ml != null)
                    {
                        if (ml.Kind == CustomJsonKind.Number
                            && ParseInt32(ml.Text, out int length) == IntParse.Ok
                            && length >= 1
                            && length <= CustomFieldCodes.MaxStringLength)
                        {
                            d.MaxLength = length;
                        }
                        else
                        {
                            Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                                "maxLength must be an integer from 1 to " +
                                CustomFieldCodes.MaxStringLength.ToString(CultureInfo.InvariantCulture) +
                                ", got " + Describe(ml) + ".");
                        }
                    }

                    break;
                }

                case CustomFieldType.Enum:
                    ParseEnumValues(node, path, errors, d);
                    break;

                case CustomFieldType.Ref:
                {
                    CustomJsonValue? rf = Find(node, "ref");
                    if (rf == null)
                    {
                        Add(errors, SchemaFile, path, CustomFieldCodes.CF105, "ref field must declare ref.");
                    }
                    else if (rf.Kind != CustomJsonKind.String)
                    {
                        Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                            "ref must be a JSON string, got " + Describe(rf) + ".");
                    }
                    else if (!TryParseTarget(rf.Text, out CustomFieldTarget refTarget))
                    {
                        Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                            "ref '" + rf.Text + "' is not one of item, ability, stat, status.");
                    }
                    else
                    {
                        d.RefTarget = refTarget;
                    }

                    break;
                }
            }

            return errors.Count == start;
        }

        private static void ParseEnumValues(
            CustomJsonValue node,
            string path,
            List<CustomFieldError> errors,
            CustomFieldDeclaration d)
        {
            CustomJsonValue? vv = Find(node, "values");
            if (vv == null)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF105, "enum field must declare values.");
                return;
            }

            if (vv.Kind != CustomJsonKind.Array)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                    "values must be a JSON array, got " + Describe(vv) + ".");
                return;
            }

            if (vv.Items.Count == 0)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF105, "values must not be empty.");
                return;
            }

            if (vv.Items.Count > CustomFieldCodes.MaxEnumValues)
            {
                Add(errors, SchemaFile, path, CustomFieldCodes.CF106,
                    "values has " + vv.Items.Count.ToString(CultureInfo.InvariantCulture) +
                    " names; the limit is " + CustomFieldCodes.MaxEnumValues.ToString(CultureInfo.InvariantCulture) + ".");
                return;
            }

            var names = new List<string>();
            var unique = new HashSet<string>(StringComparer.Ordinal);
            bool ok = true;
            for (int i = 0; i < vv.Items.Count; i++)
            {
                CustomJsonValue item = vv.Items[i];
                string at = "values[" + i.ToString(CultureInfo.InvariantCulture) + "]";
                if (item.Kind != CustomJsonKind.String)
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                        at + " must be a JSON string, got " + Describe(item) + ".");
                    ok = false;
                }
                else if (!IsValidName(item.Text))
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                        at + " '" + item.Text + "' does not match ^[a-z][a-z0-9_]{0,31}$.");
                    ok = false;
                }
                else if (!unique.Add(item.Text!))
                {
                    Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                        at + " '" + item.Text + "' is a duplicate.");
                    ok = false;
                }
                else
                {
                    names.Add(item.Text!);
                }
            }

            if (ok)
            {
                d.EnumArray = names.ToArray();
                d.EnumValues = new ReadOnlyCollection<string>(d.EnumArray);
            }
        }

        /// <summary>Reads an optional int32 parameter. Returns true when present and valid.</summary>
        private static bool ParseIntParam(
            CustomJsonValue node, string member, string path, List<CustomFieldError> errors, out int value)
        {
            value = 0;
            CustomJsonValue? v = Find(node, member);
            if (v == null) return false;
            if (v.Kind == CustomJsonKind.Number && ParseInt32(v.Text, out value) == IntParse.Ok) return true;
            value = 0;
            Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                member + " must be an integer within the 32-bit range, got " + Describe(v) + ".");
            return false;
        }

        /// <summary>Reads an optional finite single parameter. Returns true when present and valid.</summary>
        private static bool ParseFloatParam(
            CustomJsonValue node, string member, string path, List<CustomFieldError> errors, out float value)
        {
            value = 0f;
            CustomJsonValue? v = Find(node, member);
            if (v == null) return false;
            if (v.Kind == CustomJsonKind.Number && TryParseFloat(v.Text, out value)) return true;
            value = 0f;
            Add(errors, SchemaFile, path, CustomFieldCodes.CF105,
                member + " must be a finite single-precision number, got " + Describe(v) + ".");
            return false;
        }

        // ── entries ─────────────────────────────────────────────────────────────

        private static void ValidateEntry(
            CustomFieldEntry e,
            int row,
            CustomFieldTargets loaded,
            List<CustomFieldError> errors,
            List<CustomFieldDeclaration> decls,
            CustomFieldTable.Column[] columns,
            Dictionary<string, int>[] byName,
            List<int>[] perTarget,
            HashSet<string>[] declared,
            bool[][] seen,
            Dictionary<string, int> itemRows,
            Dictionary<uint, int>[] entryRows)
        {
            int t = (int)e.Target;
            string basePath = EntryPath(e);
            Array.Clear(seen[t], 0, seen[t].Length);

            CustomJsonValue? custom = e.Custom;
            if (custom != null)
            {
                if (custom.Kind != CustomJsonKind.Object)
                {
                    Add(errors, e.File, basePath + ": custom", CustomFieldCodes.CF202,
                        "custom must be a JSON object, got " + Describe(custom) + ".");
                    return;
                }

                var names = new HashSet<string>(StringComparer.Ordinal);
                foreach (KeyValuePair<string, CustomJsonValue> m in custom.Members)
                {
                    string memberPath = basePath + ": custom." + m.Key;
                    if (!names.Add(m.Key))
                    {
                        Add(errors, e.File, memberPath, CustomFieldCodes.CF202, "duplicate member '" + m.Key + "'.");
                        continue;
                    }

                    if (!byName[t].TryGetValue(m.Key, out int field))
                    {
                        // A declaration that failed validation is already reported: stay silent.
                        if (!declared[t].Contains(m.Key))
                        {
                            Add(errors, e.File, memberPath, CustomFieldCodes.CF201,
                                "field '" + m.Key + "' is not declared for target '" + TargetName(e.Target) + "'.");
                        }

                        continue;
                    }

                    CustomFieldDeclaration d = decls[field];
                    seen[t][d.LocalIndex] = true;
                    ApplyValue(e, row, memberPath, d, columns[field], m.Value, loaded, errors, itemRows, entryRows);
                }
            }

            List<int> targetFields = perTarget[t];
            for (int i = 0; i < targetFields.Count; i++)
            {
                CustomFieldDeclaration d = decls[targetFields[i]];
                if (d.Required && !seen[t][d.LocalIndex])
                {
                    Add(errors, e.File, basePath + ": custom", CustomFieldCodes.CF204,
                        "required field '" + d.Name + "' is missing.");
                }
            }
        }

        private static void ApplyValue(
            CustomFieldEntry e,
            int row,
            string memberPath,
            CustomFieldDeclaration d,
            CustomFieldTable.Column column,
            CustomJsonValue v,
            CustomFieldTargets loaded,
            List<CustomFieldError> errors,
            Dictionary<string, int> itemRows,
            Dictionary<uint, int>[] entryRows)
        {
            if (d.Type == CustomFieldType.Ref)
            {
                ApplyRef(e, row, memberPath, d, column, v, loaded, errors, itemRows, entryRows);
                return;
            }

            if (!CheckScalar(d, v, out string code, out string message, out Scalar s))
            {
                Add(errors, e.File, memberPath, code, message);
                return;
            }

            column.Has[row] = true;
            switch (d.Type)
            {
                case CustomFieldType.Bool: column.Bools![row] = s.B; break;
                case CustomFieldType.Int: column.Ints![row] = s.I; break;
                case CustomFieldType.Float: column.Floats![row] = s.F; break;
                default: column.Strings![row] = s.S; break;
            }
        }

        private static void ApplyRef(
            CustomFieldEntry e,
            int row,
            string memberPath,
            CustomFieldDeclaration d,
            CustomFieldTable.Column column,
            CustomJsonValue v,
            CustomFieldTargets loaded,
            List<CustomFieldError> errors,
            Dictionary<string, int> itemRows,
            Dictionary<uint, int>[] entryRows)
        {
            if (d.RefTarget == CustomFieldTarget.Item)
            {
                if (v.Kind != CustomJsonKind.String)
                {
                    Add(errors, e.File, memberPath, CustomFieldCodes.CF202,
                        "ref value must be a JSON string (an item id), got " + Describe(v) + ".");
                    return;
                }

                string id = v.Text ?? string.Empty;
                if (IsLoaded(loaded, CustomFieldTarget.Item) && !itemRows.ContainsKey(id))
                {
                    Add(errors, e.File, memberPath, CustomFieldCodes.CF205, "ref '" + id + "' names no item.");
                    return;
                }

                column.Has[row] = true;
                column.Strings![row] = id;
                return;
            }

            if (v.Kind != CustomJsonKind.Number)
            {
                Add(errors, e.File, memberPath, CustomFieldCodes.CF202,
                    "ref value must be a JSON number (" + TargetName(d.RefTarget) + " id), got " + Describe(v) + ".");
                return;
            }

            string token = v.Text ?? string.Empty;
            if (!TryParseUInt32(token, out uint refId))
            {
                Add(errors, e.File, memberPath, CustomFieldCodes.CF203,
                    "value " + token + " is not an unsigned 32-bit integer.");
                return;
            }

            if (IsLoaded(loaded, d.RefTarget) && !entryRows[(int)d.RefTarget].ContainsKey(refId))
            {
                Add(errors, e.File, memberPath, CustomFieldCodes.CF205,
                    "ref " + token + " names no " + TargetName(d.RefTarget) + ".");
                return;
            }

            column.Has[row] = true;
            column.Uints![row] = refId;
        }

        // ── value checks shared by entry values and defaults ────────────────────

        private static bool CheckScalar(
            CustomFieldDeclaration d,
            CustomJsonValue v,
            out string code,
            out string message,
            out Scalar s)
        {
            s = default;
            code = CustomFieldCodes.CF202;
            message = string.Empty;
            switch (d.Type)
            {
                case CustomFieldType.Bool:
                    if (v.Kind == CustomJsonKind.True || v.Kind == CustomJsonKind.False)
                    {
                        s.B = v.Kind == CustomJsonKind.True;
                        return true;
                    }

                    message = "value must be a JSON boolean (true or false), got " + Describe(v) + ".";
                    return false;

                case CustomFieldType.Int:
                {
                    if (v.Kind != CustomJsonKind.Number)
                    {
                        message = "value must be a JSON number, got " + Describe(v) + ".";
                        return false;
                    }

                    string text = v.Text ?? string.Empty;
                    code = CustomFieldCodes.CF203;
                    IntParse parse = ParseInt32(text, out int value);
                    if (parse == IntParse.NotInteger)
                    {
                        message = "value " + text + " is not an integer.";
                        return false;
                    }

                    if (parse == IntParse.OutOfRange)
                    {
                        message = "value " + text + " is outside the 32-bit signed integer range.";
                        return false;
                    }

                    if (d.HasMin && value < d.IntMin)
                    {
                        message = "value " + text + " is below min " + d.IntMin.ToString(CultureInfo.InvariantCulture) + ".";
                        return false;
                    }

                    if (d.HasMax && value > d.IntMax)
                    {
                        message = "value " + text + " is above max " + d.IntMax.ToString(CultureInfo.InvariantCulture) + ".";
                        return false;
                    }

                    s.I = value;
                    return true;
                }

                case CustomFieldType.Float:
                {
                    if (v.Kind != CustomJsonKind.Number)
                    {
                        message = "value must be a JSON number, got " + Describe(v) + ".";
                        return false;
                    }

                    string text = v.Text ?? string.Empty;
                    code = CustomFieldCodes.CF203;
                    if (!TryParseFloat(text, out float value))
                    {
                        message = "value " + text + " is not a finite single-precision number.";
                        return false;
                    }

                    if (d.HasMin && value < d.FloatMin)
                    {
                        message = "value " + text + " is below min " + FormatFloat(d.FloatMin) + ".";
                        return false;
                    }

                    if (d.HasMax && value > d.FloatMax)
                    {
                        message = "value " + text + " is above max " + FormatFloat(d.FloatMax) + ".";
                        return false;
                    }

                    s.F = value;
                    return true;
                }

                case CustomFieldType.String:
                {
                    if (v.Kind != CustomJsonKind.String)
                    {
                        message = "value must be a JSON string, got " + Describe(v) + ".";
                        return false;
                    }

                    string text = v.Text ?? string.Empty;
                    int bytes = Encoding.UTF8.GetByteCount(text);
                    if (bytes > d.MaxLength)
                    {
                        code = CustomFieldCodes.CF203;
                        message = "string is " + bytes.ToString(CultureInfo.InvariantCulture) +
                                  " bytes, above maxLength " + d.MaxLength.ToString(CultureInfo.InvariantCulture) + ".";
                        return false;
                    }

                    s.S = text;
                    return true;
                }

                case CustomFieldType.Enum:
                {
                    if (v.Kind != CustomJsonKind.String)
                    {
                        message = "value must be a JSON string, got " + Describe(v) + ".";
                        return false;
                    }

                    string text = v.Text ?? string.Empty;
                    for (int i = 0; i < d.EnumArray.Length; i++)
                    {
                        if (string.Equals(d.EnumArray[i], text, StringComparison.Ordinal))
                        {
                            s.S = d.EnumArray[i];
                            return true;
                        }
                    }

                    code = CustomFieldCodes.CF203;
                    message = "value '" + text + "' is not one of the declared values: " +
                              string.Join(", ", d.EnumArray) + ".";
                    return false;
                }

                default:
                    message = "value cannot be checked.";
                    return false;
            }
        }

        // ── helpers ─────────────────────────────────────────────────────────────

        private static void Add(List<CustomFieldError> errors, string file, string path, string code, string message) =>
            errors.Add(new CustomFieldError(file, path, code, message));

        private static CustomJsonValue? Find(CustomJsonValue obj, string member)
        {
            foreach (KeyValuePair<string, CustomJsonValue> m in obj.Members)
            {
                if (string.Equals(m.Key, member, StringComparison.Ordinal)) return m.Value;
            }

            return null;
        }

        private static bool IsLoaded(CustomFieldTargets loaded, CustomFieldTarget target)
        {
            int t = (int)target;
            if (t < 1 || t > 4) return false;
            return ((int)loaded & (1 << (t - 1))) != 0;
        }

        private static string EntryPath(CustomFieldEntry e)
        {
            string array;
            switch (e.Target)
            {
                case CustomFieldTarget.Item: array = "items"; break;
                case CustomFieldTarget.Ability: array = "abilities"; break;
                case CustomFieldTarget.Stat: array = "stats"; break;
                default: array = "statuses"; break;
            }

            string index = array + "[" + e.Index.ToString(CultureInfo.InvariantCulture) + "]";
            return e.Target == CustomFieldTarget.Item
                ? index + " (id '" + e.ItemId + "')"
                : index + " (id " + e.EntryId.ToString(CultureInfo.InvariantCulture) + ")";
        }

        private static string TargetName(CustomFieldTarget target)
        {
            switch (target)
            {
                case CustomFieldTarget.Item: return "item";
                case CustomFieldTarget.Ability: return "ability";
                case CustomFieldTarget.Stat: return "stat";
                case CustomFieldTarget.Status: return "status";
                default: return "unknown";
            }
        }

        private static string TypeName(CustomFieldType type)
        {
            switch (type)
            {
                case CustomFieldType.Bool: return "bool";
                case CustomFieldType.Int: return "int";
                case CustomFieldType.Float: return "float";
                case CustomFieldType.String: return "string";
                case CustomFieldType.Enum: return "enum";
                default: return "ref";
            }
        }

        private static bool TryParseTarget(string? text, out CustomFieldTarget target)
        {
            switch (text)
            {
                case "item": target = CustomFieldTarget.Item; return true;
                case "ability": target = CustomFieldTarget.Ability; return true;
                case "stat": target = CustomFieldTarget.Stat; return true;
                case "status": target = CustomFieldTarget.Status; return true;
                default: target = 0; return false;
            }
        }

        private static bool TryParseType(string? text, out CustomFieldType type)
        {
            switch (text)
            {
                case "bool": type = CustomFieldType.Bool; return true;
                case "int": type = CustomFieldType.Int; return true;
                case "float": type = CustomFieldType.Float; return true;
                case "string": type = CustomFieldType.String; return true;
                case "enum": type = CustomFieldType.Enum; return true;
                case "ref": type = CustomFieldType.Ref; return true;
                default: type = 0; return false;
            }
        }

        private static bool IsAllowedMember(CustomFieldType type, string member)
        {
            switch (member)
            {
                case "target":
                case "name":
                case "type":
                case "required":
                case "default":
                    return true;
            }

            switch (type)
            {
                case CustomFieldType.Int:
                case CustomFieldType.Float:
                    return member == "min" || member == "max";
                case CustomFieldType.String:
                    return member == "maxLength";
                case CustomFieldType.Enum:
                    return member == "values";
                case CustomFieldType.Ref:
                    return member == "ref";
                default:
                    return false;
            }
        }

        /// <summary>ASCII <c>^[a-z][a-z0-9_]{0,31}$</c>.</summary>
        private static bool IsValidName(string? name)
        {
            if (name == null || name.Length == 0 || name.Length > 32) return false;
            if (name[0] < 'a' || name[0] > 'z') return false;
            for (int i = 1; i < name.Length; i++)
            {
                char c = name[i];
                if (!((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_')) return false;
            }

            return true;
        }

        /// <summary>An optional minus sign and one or more ASCII digits: no fraction, no exponent.</summary>
        private static bool IsIntegerToken(string? token)
        {
            if (string.IsNullOrEmpty(token)) return false;
            int i = token![0] == '-' ? 1 : 0;
            if (i == token.Length) return false;
            for (; i < token.Length; i++)
            {
                if (token[i] < '0' || token[i] > '9') return false;
            }

            return true;
        }

        private static IntParse ParseInt32(string? token, out int value)
        {
            value = 0;
            if (!IsIntegerToken(token)) return IntParse.NotInteger;
            if (!long.TryParse(token, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out long wide)
                || wide < int.MinValue
                || wide > int.MaxValue)
            {
                return IntParse.OutOfRange;
            }

            value = (int)wide;
            return IntParse.Ok;
        }

        private static bool TryParseUInt32(string token, out uint value)
        {
            value = 0;
            if (!IsIntegerToken(token)
                || !long.TryParse(token, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out long wide)
                || wide < 0
                || wide > uint.MaxValue)
            {
                return false;
            }

            value = (uint)wide;
            return true;
        }

        private static bool TryParseFloat(string? token, out float value)
        {
            value = 0f;
            if (string.IsNullOrEmpty(token)
                || !double.TryParse(token, NumberStyles.Float, CultureInfo.InvariantCulture, out double wide)
                || double.IsNaN(wide)
                || double.IsInfinity(wide))
            {
                return false;
            }

            float narrow = (float)wide;
            if (float.IsNaN(narrow) || float.IsInfinity(narrow)) return false;
            value = narrow;
            return true;
        }

        private static string FormatFloat(float value) => value.ToString("R", CultureInfo.InvariantCulture);

        /// <summary>A short rendering of an offending value for error messages.</summary>
        private static string Describe(CustomJsonValue v)
        {
            switch (v.Kind)
            {
                case CustomJsonKind.Null: return "null";
                case CustomJsonKind.True: return "true";
                case CustomJsonKind.False: return "false";
                case CustomJsonKind.Number: return "number " + v.Text;
                case CustomJsonKind.String:
                {
                    string text = v.Text ?? string.Empty;
                    if (text.Length > 40) text = text.Substring(0, 40) + "...";
                    return "string '" + text + "'";
                }

                case CustomJsonKind.Array: return "an array";
                default: return "an object";
            }
        }
    }
}
