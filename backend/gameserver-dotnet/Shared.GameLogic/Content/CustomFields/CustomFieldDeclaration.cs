using System.Collections.Generic;
using System.Collections.ObjectModel;

namespace Shared.GameLogic.Content
{
    /// <summary>
    /// One validated custom field declaration from <c>custom-fields.json</c>. Read-only: only the
    /// validator builds it.
    /// </summary>
    public sealed class CustomFieldDeclaration
    {
        private static readonly IReadOnlyList<string> NoValues = new ReadOnlyCollection<string>(new string[0]);

        internal CustomFieldDeclaration(CustomFieldTarget target, string name, CustomFieldType type)
        {
            Target = target;
            Name = name;
            Type = type;
            EnumValues = NoValues;
            EnumArray = new string[0];
        }

        /// <summary>The content type the field is declared on.</summary>
        public CustomFieldTarget Target { get; }

        /// <summary>The field name, matching <c>^[a-z][a-z0-9_]{0,31}$</c>.</summary>
        public string Name { get; }

        /// <summary>The value type.</summary>
        public CustomFieldType Type { get; }

        /// <summary>True when every entry of the target must carry a value.</summary>
        public bool Required { get; internal set; }

        /// <summary>True when the field declares a <c>default</c> (never for a <c>ref</c>).</summary>
        public bool HasDefault { get; internal set; }

        /// <summary>True when an int or float field declares <c>min</c>.</summary>
        public bool HasMin { get; internal set; }

        /// <summary>True when an int or float field declares <c>max</c>.</summary>
        public bool HasMax { get; internal set; }

        /// <summary>The <c>min</c> of an int field.</summary>
        public int IntMin { get; internal set; }

        /// <summary>The <c>max</c> of an int field.</summary>
        public int IntMax { get; internal set; }

        /// <summary>The <c>min</c> of a float field.</summary>
        public float FloatMin { get; internal set; }

        /// <summary>The <c>max</c> of a float field.</summary>
        public float FloatMax { get; internal set; }

        /// <summary>The <c>maxLength</c> of a string field in UTF-8 bytes; 0 for other types.</summary>
        public int MaxLength { get; internal set; }

        /// <summary>The declared names of an enum field in declaration order; empty for other types. Order has no meaning.</summary>
        public IReadOnlyList<string> EnumValues { get; internal set; }

        /// <summary>The target a <c>ref</c> field points at; 0 for other types.</summary>
        public CustomFieldTarget RefTarget { get; internal set; }

        internal string[] EnumArray { get; set; }

        internal bool DefaultBool { get; set; }

        internal int DefaultInt { get; set; }

        internal float DefaultFloat { get; set; }

        internal string? DefaultString { get; set; }

        internal int LocalIndex { get; set; }
    }
}
