using System.Collections.Generic;
using System.Collections.ObjectModel;

namespace Shared.GameLogic.Content
{
    /// <summary>
    /// A parser-neutral JSON value. Shared.GameLogic carries no JSON library (the server and the
    /// Netcode client bring their own parsers), so each parser converts the parts the custom
    /// field validator reads into this small tree. Immutable.
    /// </summary>
    public sealed class CustomJsonValue
    {
        private static readonly CustomJsonValue NullValue = new CustomJsonValue(CustomJsonKind.Null, null, null, null);
        private static readonly CustomJsonValue TrueValue = new CustomJsonValue(CustomJsonKind.True, null, null, null);
        private static readonly CustomJsonValue FalseValue = new CustomJsonValue(CustomJsonKind.False, null, null, null);

        private static readonly IReadOnlyList<CustomJsonValue> NoItems = new CustomJsonValue[0];

        private static readonly IReadOnlyList<KeyValuePair<string, CustomJsonValue>> NoMembers =
            new KeyValuePair<string, CustomJsonValue>[0];

        private readonly IReadOnlyList<CustomJsonValue>? _items;
        private readonly IReadOnlyList<KeyValuePair<string, CustomJsonValue>>? _members;

        private CustomJsonValue(
            CustomJsonKind kind,
            string? text,
            IReadOnlyList<CustomJsonValue>? items,
            IReadOnlyList<KeyValuePair<string, CustomJsonValue>>? members)
        {
            Kind = kind;
            Text = text;
            _items = items;
            _members = members;
        }

        /// <summary>The JSON kind.</summary>
        public CustomJsonKind Kind { get; }

        /// <summary>
        /// The string content for <see cref="CustomJsonKind.String"/>, the exact JSON number token
        /// text for <see cref="CustomJsonKind.Number"/>, otherwise null.
        /// </summary>
        public string? Text { get; }

        /// <summary>The elements of an array; empty for every other kind.</summary>
        public IReadOnlyList<CustomJsonValue> Items => _items ?? NoItems;

        /// <summary>
        /// The members of an object in document order, duplicates kept; empty for every other kind.
        /// </summary>
        public IReadOnlyList<KeyValuePair<string, CustomJsonValue>> Members => _members ?? NoMembers;

        /// <summary>JSON <c>null</c>.</summary>
        public static CustomJsonValue Null() => NullValue;

        /// <summary>JSON <c>true</c> or <c>false</c>.</summary>
        public static CustomJsonValue Bool(bool value) => value ? TrueValue : FalseValue;

        /// <summary>A JSON number, given as its exact token text (for example <c>"7"</c> or <c>"1.5e3"</c>).</summary>
        public static CustomJsonValue Number(string token) =>
            new CustomJsonValue(CustomJsonKind.Number, token ?? string.Empty, null, null);

        /// <summary>A JSON string.</summary>
        public static CustomJsonValue String(string value) =>
            new CustomJsonValue(CustomJsonKind.String, value ?? string.Empty, null, null);

        /// <summary>A JSON array. A null element becomes JSON <c>null</c>.</summary>
        public static CustomJsonValue Array(IEnumerable<CustomJsonValue> items)
        {
            var list = new List<CustomJsonValue>();
            if (items != null)
            {
                foreach (CustomJsonValue item in items) list.Add(item ?? NullValue);
            }

            return new CustomJsonValue(CustomJsonKind.Array, null, new ReadOnlyCollection<CustomJsonValue>(list), null);
        }

        /// <summary>A JSON object. Members keep the given order; duplicate names are kept.</summary>
        public static CustomJsonValue Object(IEnumerable<KeyValuePair<string, CustomJsonValue>> members)
        {
            var list = new List<KeyValuePair<string, CustomJsonValue>>();
            if (members != null)
            {
                foreach (KeyValuePair<string, CustomJsonValue> member in members)
                {
                    list.Add(new KeyValuePair<string, CustomJsonValue>(member.Key ?? string.Empty, member.Value ?? NullValue));
                }
            }

            return new CustomJsonValue(
                CustomJsonKind.Object,
                null,
                null,
                new ReadOnlyCollection<KeyValuePair<string, CustomJsonValue>>(list));
        }
    }
}
