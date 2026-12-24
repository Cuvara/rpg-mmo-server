using System;

namespace Shared.GameLogic.Content
{
    /// <summary>
    /// One content entry as the custom field validator sees it: where it is, how it is
    /// addressed, and its <c>custom</c> member. The caller passes every entry of each loaded
    /// target, with or without a <c>custom</c> member, so <c>ref</c> and <c>required</c> checks
    /// see all ids. Immutable.
    /// </summary>
    public sealed class CustomFieldEntry
    {
        private CustomFieldEntry(
            CustomFieldTarget target,
            string file,
            int index,
            string? itemId,
            uint entryId,
            CustomJsonValue? custom)
        {
            Target = target;
            File = file ?? string.Empty;
            Index = index;
            ItemId = itemId;
            EntryId = entryId;
            Custom = custom;
        }

        /// <summary>The content type of the entry.</summary>
        public CustomFieldTarget Target { get; }

        /// <summary>Position of the entry in its content array (the number in <c>items[4]</c>).</summary>
        public int Index { get; }

        /// <summary>The string id of an item entry; null for the other targets.</summary>
        public string? ItemId { get; }

        /// <summary>The numeric id of an ability, stat or status entry; 0 for an item.</summary>
        public uint EntryId { get; }

        /// <summary>The value of the entry's <c>custom</c> member; null when the entry has none.</summary>
        public CustomJsonValue? Custom { get; }

        /// <summary>The content file name used in error lines (for example <c>items.json</c>).</summary>
        public string File { get; }

        /// <summary>Creates an item entry.</summary>
        public static CustomFieldEntry ForItem(string file, int index, string id, CustomJsonValue? custom) =>
            new CustomFieldEntry(CustomFieldTarget.Item, file, index, id ?? string.Empty, 0, custom);

        /// <summary>Creates an ability, stat or status entry.</summary>
        /// <exception cref="ArgumentException"><paramref name="target"/> is <see cref="CustomFieldTarget.Item"/>; use <see cref="ForItem"/>.</exception>
        public static CustomFieldEntry ForEntry(
            CustomFieldTarget target,
            string file,
            int index,
            uint id,
            CustomJsonValue? custom)
        {
            if (target == CustomFieldTarget.Item)
            {
                throw new ArgumentException("Items are addressed by string id; use ForItem.", nameof(target));
            }

            return new CustomFieldEntry(target, file, index, null, id, custom);
        }
    }
}
