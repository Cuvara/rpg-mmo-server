using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;

namespace Shared.GameLogic.Content
{
    /// <summary>
    /// The validated custom fields of one content set and the values of every entry (ADR-36
    /// decision 4). Immutable. Built once by <see cref="TryCreate"/>, then read.
    /// </summary>
    /// <remarks>
    /// <para>
    /// Resolve a field once with <see cref="TryGetField"/>, then read values with the
    /// <c>TryGet*</c> members. Lookups allocate nothing and never throw: a wrong type, the wrong
    /// key kind for the target, an invalid handle, a handle from another table or an unknown entry
    /// answers false. A value the entry does not carry answers the declared default, and false
    /// when the field declares none. A client on an older SGL that asks for a removed field gets
    /// false from <see cref="TryGetField"/>.
    /// </para>
    /// <para>
    /// An enum value is its name. No member returns an ordinal. String comparison is ordinal.
    /// </para>
    /// </remarks>
    public sealed class CustomFieldTable
    {
        private readonly CustomFieldDeclaration[] _fields;
        private readonly Column[] _columns;
        private readonly Dictionary<string, int>[] _fieldByName;
        private readonly Dictionary<string, int> _itemRows;
        private readonly Dictionary<uint, int>[] _entryRows;
        private readonly IReadOnlyList<CustomFieldDeclaration> _fieldsView;

        internal CustomFieldTable(
            int schemaVersion,
            CustomFieldDeclaration[] fields,
            Column[] columns,
            Dictionary<string, int>[] fieldByName,
            Dictionary<string, int> itemRows,
            Dictionary<uint, int>[] entryRows)
        {
            SchemaVersion = schemaVersion;
            _fields = fields;
            _columns = columns;
            _fieldByName = fieldByName;
            _itemRows = itemRows;
            _entryRows = entryRows;
            _fieldsView = new ReadOnlyCollection<CustomFieldDeclaration>(fields);
        }

        /// <summary>A table with no fields: <see cref="SchemaVersion"/> 0, every lookup false.</summary>
        public static CustomFieldTable Empty { get; } = CreateEmpty();

        /// <summary>The schema format version; 0 for <see cref="Empty"/>.</summary>
        public int SchemaVersion { get; }

        /// <summary>The valid declarations in declaration order.</summary>
        public IReadOnlyList<CustomFieldDeclaration> Fields => _fieldsView;

        /// <summary>
        /// Validates a custom field schema and the <c>custom</c> members of content entries, and
        /// builds the table. This is the one parser-neutral entry point; the server loader and the
        /// Netcode client reader both call it, so both report the same codes and paths.
        /// </summary>
        /// <param name="schemaDocument">
        /// The value of the top-level <c>customFields</c> member of <c>custom-fields.json</c>, or
        /// null when the file is absent (an <see cref="Empty"/> schema: any non-empty <c>custom</c>
        /// object then fails with <c>CF201</c>).
        /// </param>
        /// <param name="entries">
        /// Every entry of each loaded target, in the order errors should be reported (file order,
        /// then document order), with or without a <c>custom</c> member.
        /// </param>
        /// <param name="loadedTargets">
        /// The targets the caller loaded. Entries of other targets are ignored and a <c>ref</c> to
        /// an unloaded target is not checked for existence.
        /// </param>
        /// <param name="errors">Receives every error, in order, appended. Never throws on bad content.</param>
        /// <param name="table">The built table when this returns true; <see cref="Empty"/> otherwise.</param>
        /// <returns>True only when <paramref name="errors"/> gained no entry.</returns>
        /// <exception cref="ArgumentNullException"><paramref name="errors"/> is null.</exception>
        public static bool TryCreate(
            CustomJsonValue? schemaDocument,
            IReadOnlyList<CustomFieldEntry> entries,
            CustomFieldTargets loadedTargets,
            List<CustomFieldError> errors,
            out CustomFieldTable table)
        {
            if (errors == null) throw new ArgumentNullException(nameof(errors));
            return CustomFieldValidator.TryCreate(schemaDocument, entries, loadedTargets, errors, out table);
        }

        /// <summary>Resolves a field by target and name. False when the table has no such field.</summary>
        public bool TryGetField(CustomFieldTarget target, string name, out CustomFieldHandle field)
        {
            int t = (int)target;
            if (name != null && t >= 1 && t <= 4 && _fieldByName[t].TryGetValue(name, out int index))
            {
                CustomFieldDeclaration d = _fields[index];
                field = new CustomFieldHandle(this, index, d.Target, d.Type);
                return true;
            }

            field = default;
            return false;
        }

        /// <summary>Reads a bool field of an item.</summary>
        public bool TryGetBool(CustomFieldHandle field, string itemId, out bool value)
        {
            if (TryItemRow(field, CustomFieldType.Bool, itemId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Bools![row]; return true; }
                if (d.HasDefault) { value = d.DefaultBool; return true; }
            }

            value = false;
            return false;
        }

        /// <summary>Reads a bool field of an ability, stat or status.</summary>
        public bool TryGetBool(CustomFieldHandle field, uint entryId, out bool value)
        {
            if (TryEntryRow(field, CustomFieldType.Bool, entryId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Bools![row]; return true; }
                if (d.HasDefault) { value = d.DefaultBool; return true; }
            }

            value = false;
            return false;
        }

        /// <summary>Reads an int field of an item.</summary>
        public bool TryGetInt(CustomFieldHandle field, string itemId, out int value)
        {
            if (TryItemRow(field, CustomFieldType.Int, itemId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Ints![row]; return true; }
                if (d.HasDefault) { value = d.DefaultInt; return true; }
            }

            value = 0;
            return false;
        }

        /// <summary>Reads an int field of an ability, stat or status.</summary>
        public bool TryGetInt(CustomFieldHandle field, uint entryId, out int value)
        {
            if (TryEntryRow(field, CustomFieldType.Int, entryId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Ints![row]; return true; }
                if (d.HasDefault) { value = d.DefaultInt; return true; }
            }

            value = 0;
            return false;
        }

        /// <summary>Reads a float field of an item.</summary>
        public bool TryGetFloat(CustomFieldHandle field, string itemId, out float value)
        {
            if (TryItemRow(field, CustomFieldType.Float, itemId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Floats![row]; return true; }
                if (d.HasDefault) { value = d.DefaultFloat; return true; }
            }

            value = 0f;
            return false;
        }

        /// <summary>Reads a float field of an ability, stat or status.</summary>
        public bool TryGetFloat(CustomFieldHandle field, uint entryId, out float value)
        {
            if (TryEntryRow(field, CustomFieldType.Float, entryId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Floats![row]; return true; }
                if (d.HasDefault) { value = d.DefaultFloat; return true; }
            }

            value = 0f;
            return false;
        }

        /// <summary>Reads a string field of an item.</summary>
        public bool TryGetString(CustomFieldHandle field, string itemId, out string? value)
        {
            if (TryItemRow(field, CustomFieldType.String, itemId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Strings![row]; return true; }
                if (d.HasDefault) { value = d.DefaultString; return true; }
            }

            value = null;
            return false;
        }

        /// <summary>Reads a string field of an ability, stat or status.</summary>
        public bool TryGetString(CustomFieldHandle field, uint entryId, out string? value)
        {
            if (TryEntryRow(field, CustomFieldType.String, entryId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { value = c.Strings![row]; return true; }
                if (d.HasDefault) { value = d.DefaultString; return true; }
            }

            value = null;
            return false;
        }

        /// <summary>
        /// Reads an enum field of an item. Returns the schema's own string instance for the name,
        /// never an ordinal.
        /// </summary>
        public bool TryGetEnum(CustomFieldHandle field, string itemId, out string? name)
        {
            if (TryItemRow(field, CustomFieldType.Enum, itemId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { name = c.Strings![row]; return true; }
                if (d.HasDefault) { name = d.DefaultString; return true; }
            }

            name = null;
            return false;
        }

        /// <summary>
        /// Reads an enum field of an ability, stat or status. Returns the schema's own string
        /// instance for the name, never an ordinal.
        /// </summary>
        public bool TryGetEnum(CustomFieldHandle field, uint entryId, out string? name)
        {
            if (TryEntryRow(field, CustomFieldType.Enum, entryId, out int row))
            {
                CustomFieldDeclaration d = _fields[field.Index];
                Column c = _columns[field.Index];
                if (c.Has[row]) { name = c.Strings![row]; return true; }
                if (d.HasDefault) { name = d.DefaultString; return true; }
            }

            name = null;
            return false;
        }

        /// <summary>
        /// Reads a ref field of an item whose ref target is <see cref="CustomFieldTarget.Item"/>.
        /// Answers false for a ref to any other target (use the <c>uint</c> form).
        /// </summary>
        public bool TryGetRef(CustomFieldHandle field, string itemId, out string? refItemId)
        {
            if (TryItemRow(field, CustomFieldType.Ref, itemId, out int row)
                && _fields[field.Index].RefTarget == CustomFieldTarget.Item)
            {
                Column c = _columns[field.Index];
                if (c.Has[row]) { refItemId = c.Strings![row]; return true; }
            }

            refItemId = null;
            return false;
        }

        /// <summary>
        /// Reads a ref field of an ability, stat or status whose ref target is
        /// <see cref="CustomFieldTarget.Item"/>. Answers false for a ref to any other target.
        /// </summary>
        public bool TryGetRef(CustomFieldHandle field, uint entryId, out string? refItemId)
        {
            if (TryEntryRow(field, CustomFieldType.Ref, entryId, out int row)
                && _fields[field.Index].RefTarget == CustomFieldTarget.Item)
            {
                Column c = _columns[field.Index];
                if (c.Has[row]) { refItemId = c.Strings![row]; return true; }
            }

            refItemId = null;
            return false;
        }

        /// <summary>
        /// Reads a ref field of an item whose ref target is an ability, stat or status. Answers
        /// false for a ref to an item (use the <c>string</c> form).
        /// </summary>
        public bool TryGetRef(CustomFieldHandle field, string itemId, out uint refEntryId)
        {
            if (TryItemRow(field, CustomFieldType.Ref, itemId, out int row)
                && _fields[field.Index].RefTarget != CustomFieldTarget.Item)
            {
                Column c = _columns[field.Index];
                if (c.Has[row]) { refEntryId = c.Uints![row]; return true; }
            }

            refEntryId = 0;
            return false;
        }

        /// <summary>
        /// Reads a ref field of an ability, stat or status whose ref target is an ability, stat or
        /// status. Answers false for a ref to an item.
        /// </summary>
        public bool TryGetRef(CustomFieldHandle field, uint entryId, out uint refEntryId)
        {
            if (TryEntryRow(field, CustomFieldType.Ref, entryId, out int row)
                && _fields[field.Index].RefTarget != CustomFieldTarget.Item)
            {
                Column c = _columns[field.Index];
                if (c.Has[row]) { refEntryId = c.Uints![row]; return true; }
            }

            refEntryId = 0;
            return false;
        }

        /// <summary>
        /// True when <paramref name="field"/> is an enum field of this table that declares
        /// <paramref name="name"/>. For <c>ContentHooks.ValidateCustomFields</c>: a customer whose
        /// code compares with an enum name checks here that the schema still declares it.
        /// </summary>
        public bool HasEnumValue(CustomFieldHandle field, string name)
        {
            if (name == null || !ReferenceEquals(field.Owner, this) || field.Type != CustomFieldType.Enum)
            {
                return false;
            }

            string[] values = _fields[field.Index].EnumArray;
            for (int i = 0; i < values.Length; i++)
            {
                if (string.Equals(values[i], name, StringComparison.Ordinal)) return true;
            }

            return false;
        }

        private bool TryItemRow(CustomFieldHandle field, CustomFieldType type, string? itemId, out int row)
        {
            if (itemId != null
                && ReferenceEquals(field.Owner, this)
                && field.Type == type
                && field.Target == CustomFieldTarget.Item
                && _itemRows.TryGetValue(itemId, out row))
            {
                return true;
            }

            row = 0;
            return false;
        }

        private bool TryEntryRow(CustomFieldHandle field, CustomFieldType type, uint entryId, out int row)
        {
            if (ReferenceEquals(field.Owner, this)
                && field.Type == type
                && field.Target != CustomFieldTarget.Item
                && _entryRows[(int)field.Target].TryGetValue(entryId, out row))
            {
                return true;
            }

            row = 0;
            return false;
        }

        private static CustomFieldTable CreateEmpty()
        {
            var byName = new Dictionary<string, int>[5];
            var entryRows = new Dictionary<uint, int>[5];
            for (int i = 0; i < 5; i++)
            {
                byName[i] = new Dictionary<string, int>(StringComparer.Ordinal);
                entryRows[i] = new Dictionary<uint, int>();
            }

            return new CustomFieldTable(
                0,
                new CustomFieldDeclaration[0],
                new Column[0],
                byName,
                new Dictionary<string, int>(StringComparer.Ordinal),
                entryRows);
        }

        /// <summary>Typed value storage of one field, one slot per entry row of its target.</summary>
        internal sealed class Column
        {
            public Column(CustomFieldDeclaration declaration, int rows)
            {
                Has = new bool[rows];
                switch (declaration.Type)
                {
                    case CustomFieldType.Bool: Bools = new bool[rows]; break;
                    case CustomFieldType.Int: Ints = new int[rows]; break;
                    case CustomFieldType.Float: Floats = new float[rows]; break;
                    case CustomFieldType.String:
                    case CustomFieldType.Enum: Strings = new string?[rows]; break;
                    case CustomFieldType.Ref:
                        if (declaration.RefTarget == CustomFieldTarget.Item) Strings = new string?[rows];
                        else Uints = new uint[rows];
                        break;
                }
            }

            public bool[] Has { get; }

            public bool[]? Bools { get; }

            public int[]? Ints { get; }

            public float[]? Floats { get; }

            public string?[]? Strings { get; }

            public uint[]? Uints { get; }
        }
    }
}
