namespace Shared.GameLogic.Content
{
    /// <summary>
    /// One custom field validation error. <see cref="ToString"/> is the ADR-36 line format
    /// <c>&lt;File&gt;: &lt;Path&gt;: &lt;Code&gt; &lt;Message&gt;</c>, which boot and the builder print
    /// one per line.
    /// </summary>
    public readonly struct CustomFieldError
    {
        /// <summary>Creates an error.</summary>
        public CustomFieldError(string file, string path, string code, string message)
        {
            File = file;
            Path = path;
            Code = code;
            Message = message;
        }

        /// <summary>The content file name, for example <c>items.json</c>.</summary>
        public string File { get; }

        /// <summary>The JSON path, for example <c>items[4] (id 'iron_sword'): custom.rarity_tier</c>.</summary>
        public string Path { get; }

        /// <summary>The error code, one of <see cref="CustomFieldCodes"/>.</summary>
        public string Code { get; }

        /// <summary>A full English sentence ending with a period.</summary>
        public string Message { get; }

        /// <summary>The line <c>&lt;File&gt;: &lt;Path&gt;: &lt;Code&gt; &lt;Message&gt;</c>.</summary>
        public override string ToString() => File + ": " + Path + ": " + Code + " " + Message;
    }

    /// <summary>
    /// The custom field error codes and format limits (ADR-36 decision 4). The codes are
    /// frozen once shipped; a new check gets a new code.
    /// </summary>
    public static class CustomFieldCodes
    {
        /// <summary><c>schemaVersion</c> missing, not an integer, or not supported by this engine.</summary>
        public const string CF101 = "CF101";

        /// <summary>Unknown <c>target</c>.</summary>
        public const string CF102 = "CF102";

        /// <summary>Invalid or duplicate field name.</summary>
        public const string CF103 = "CF103";

        /// <summary>Unknown <c>type</c>.</summary>
        public const string CF104 = "CF104";

        /// <summary>Invalid type parameter.</summary>
        public const string CF105 = "CF105";

        /// <summary>A limit exceeded (fields per target, enum values).</summary>
        public const string CF106 = "CF106";

        /// <summary>Value for a field the schema does not declare.</summary>
        public const string CF201 = "CF201";

        /// <summary>Wrong JSON type, or <c>custom</c> is not an object.</summary>
        public const string CF202 = "CF202";

        /// <summary>Out of range, not a declared enum name, string too long, or a non-finite float.</summary>
        public const string CF203 = "CF203";

        /// <summary>Required field missing.</summary>
        public const string CF204 = "CF204";

        /// <summary><c>ref</c> names no existing entry.</summary>
        public const string CF205 = "CF205";

        /// <summary>An error appended by <c>ContentHooks.ValidateCustomFields</c>.</summary>
        public const string CF301 = "CF301";

        /// <summary>File name of the schema file, used as the <c>File</c> of schema errors.</summary>
        public const string SchemaFileName = "custom-fields.json";

        /// <summary>The only schema format version this engine supports.</summary>
        public const int SupportedSchemaVersion = 1;

        /// <summary>At most this many fields per target.</summary>
        public const int MaxFieldsPerTarget = 64;

        /// <summary>At most this many names in one enum.</summary>
        public const int MaxEnumValues = 64;

        /// <summary>The largest <c>maxLength</c> of a string field, in UTF-8 bytes.</summary>
        public const int MaxStringLength = 256;
    }
}
