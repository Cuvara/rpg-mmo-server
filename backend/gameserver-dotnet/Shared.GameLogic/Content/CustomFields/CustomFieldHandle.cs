namespace Shared.GameLogic.Content
{
    /// <summary>
    /// A resolved custom field, obtained once from <see cref="CustomFieldTable.TryGetField"/> and
    /// then used for lookups. <c>default(CustomFieldHandle)</c> is invalid. A handle works only
    /// with the table that made it.
    /// </summary>
    public readonly struct CustomFieldHandle
    {
        internal CustomFieldHandle(CustomFieldTable owner, int index, CustomFieldTarget target, CustomFieldType type)
        {
            Owner = owner;
            Index = index;
            Target = target;
            Type = type;
        }

        /// <summary>The target of the field.</summary>
        public CustomFieldTarget Target { get; }

        /// <summary>The value type of the field.</summary>
        public CustomFieldType Type { get; }

        /// <summary>False for <c>default(CustomFieldHandle)</c>.</summary>
        public bool IsValid => Owner != null;

        internal CustomFieldTable? Owner { get; }

        internal int Index { get; }
    }
}
