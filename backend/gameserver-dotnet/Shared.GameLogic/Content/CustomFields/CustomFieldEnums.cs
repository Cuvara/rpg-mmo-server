using System;

namespace Shared.GameLogic.Content
{
    /// <summary>
    /// The content type a custom field is declared on (ADR-36 decision 4). The numeric values
    /// are frozen.
    /// </summary>
    public enum CustomFieldTarget
    {
        /// <summary>Item definitions; entries are addressed by string id.</summary>
        Item = 1,

        /// <summary>Ability definitions; entries are addressed by numeric id.</summary>
        Ability = 2,

        /// <summary>Stat definitions; entries are addressed by numeric id.</summary>
        Stat = 3,

        /// <summary>Status definitions; entries are addressed by numeric id.</summary>
        Status = 4,
    }

    /// <summary>
    /// The value type of a custom field (ADR-36 decision 4). The numeric values are frozen.
    /// </summary>
    public enum CustomFieldType
    {
        /// <summary>JSON <c>true</c> or <c>false</c>.</summary>
        Bool = 1,

        /// <summary>32-bit signed integer.</summary>
        Int = 2,

        /// <summary>Finite IEEE single.</summary>
        Float = 3,

        /// <summary>UTF-8 text, at most 256 bytes.</summary>
        String = 4,

        /// <summary>One of the declared names. The name is the identity; there is no ordinal.</summary>
        Enum = 5,

        /// <summary>The id of an existing entry of the declared ref target.</summary>
        Ref = 6,
    }

    /// <summary>
    /// A set of <see cref="CustomFieldTarget"/> values. Tells the validator which content
    /// types the caller loaded, so it skips entry and <c>ref</c> checks against a type the
    /// caller does not have (a client that reads only items).
    /// </summary>
    [Flags]
    public enum CustomFieldTargets
    {
        /// <summary>No target loaded.</summary>
        None = 0,

        /// <summary>Items are loaded.</summary>
        Item = 1,

        /// <summary>Abilities are loaded.</summary>
        Ability = 2,

        /// <summary>Stats are loaded.</summary>
        Stat = 4,

        /// <summary>Statuses are loaded.</summary>
        Status = 8,

        /// <summary>Every target is loaded (the game server).</summary>
        All = 15,
    }

    /// <summary>The kind of a <see cref="CustomJsonValue"/>.</summary>
    public enum CustomJsonKind
    {
        /// <summary>JSON <c>null</c>.</summary>
        Null = 0,

        /// <summary>JSON <c>true</c>.</summary>
        True = 1,

        /// <summary>JSON <c>false</c>.</summary>
        False = 2,

        /// <summary>A JSON number; <see cref="CustomJsonValue.Text"/> holds the exact token.</summary>
        Number = 3,

        /// <summary>A JSON string; <see cref="CustomJsonValue.Text"/> holds the content.</summary>
        String = 4,

        /// <summary>A JSON array; see <see cref="CustomJsonValue.Items"/>.</summary>
        Array = 5,

        /// <summary>A JSON object; see <see cref="CustomJsonValue.Members"/>.</summary>
        Object = 6,
    }
}
