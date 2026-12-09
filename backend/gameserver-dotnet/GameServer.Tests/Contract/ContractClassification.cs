namespace GameServer.Tests.Contract;

/// <summary>One rule of <c>Shared.GameLogic.Contract/classification.tsv</c>.</summary>
internal sealed class ClassificationRule
{
    public ClassificationRule(string pattern, char kind, string reason, int line)
    {
        Pattern = pattern;
        Class = kind;
        Reason = reason;
        Line = line;
    }

    /// <summary>
    /// A qualified name (namespace, type or member) or, when it contains a space, one
    /// exact signature line.
    /// </summary>
    public string Pattern { get; }

    /// <summary>
    /// <c>a</c> engine contract, <c>b</c> rule implementation, <c>c</c> unclear, <c>g</c>
    /// tool-generated build identity.
    /// </summary>
    public char Class { get; }

    /// <summary>One-line reason, shown in the generated inventory.</summary>
    public string Reason { get; }

    /// <summary>1-based line in the TSV file.</summary>
    public int Line { get; }

    /// <summary>True for a rule that names one exact signature line.</summary>
    public bool IsSignature => Pattern.IndexOf(' ') >= 0;
}

/// <summary>
/// The curated classification of SGL types and members the engine references, read
/// from <c>Shared.GameLogic.Contract/classification.tsv</c>.
///
/// <para><b>Format.</b> One rule per line, three tab-separated fields:
/// <c>pattern&lt;TAB&gt;a|b|c|g&lt;TAB&gt;reason</c>. Blank lines and lines starting with
/// <c>#</c> are comments. A pattern is either a qualified name, which matches a
/// signature whose member key (<see cref="ContractCompat.MemberKey"/>) equals it or
/// starts with it followed by <c>.</c> (so a namespace rule covers its types, a type
/// rule covers its members and nested types, a member rule covers every overload), or
/// a whole signature line (it contains a space), which matches that line only. The
/// most specific rule wins: an exact signature first, then the longest name.</para>
///
/// <para><b>Classes.</b> (a) engine contract: shape the engine depends on (component
/// structs, <c>EntityState</c>/<c>Vec2</c>, content schema types, system entry points
/// with frozen <c>in</c> signatures); recorded in the baseline. (b) rule
/// implementation: formulas, constants and validation the engine only calls through a
/// contract member (an engine hook, ADR-35). (c) unclear. (g) tool-generated build
/// identity (<c>SglIdentity</c>, written by tools/sgl-identity into every SGL): the engine
/// reads it, but its const values change with every SGL source edit and release, so it is
/// never in the baseline; the stub proof keeps it verbatim instead
/// (<see cref="StubProof"/>).</para>
/// </summary>
internal sealed class ContractClassification
{
    private readonly Dictionary<string, ClassificationRule> _byName;
    private readonly Dictionary<string, ClassificationRule> _bySignature;

    private ContractClassification(List<ClassificationRule> rules, List<string> errors)
    {
        Rules = rules;
        Errors = errors;
        _byName = new Dictionary<string, ClassificationRule>(StringComparer.Ordinal);
        _bySignature = new Dictionary<string, ClassificationRule>(StringComparer.Ordinal);
        foreach (ClassificationRule rule in rules)
        {
            Dictionary<string, ClassificationRule> target = rule.IsSignature ? _bySignature : _byName;
            if (!target.TryAdd(rule.Pattern, rule))
                errors.Add("line " + rule.Line + ": duplicate pattern '" + rule.Pattern + "' (first on line "
                           + target[rule.Pattern].Line + ")");
        }
    }

    /// <summary>All rules, in file order.</summary>
    public IReadOnlyList<ClassificationRule> Rules { get; }

    /// <summary>Malformed or duplicate lines; must be empty.</summary>
    public IReadOnlyList<string> Errors { get; }

    /// <summary>Repository-relative path, for messages a person reads.</summary>
    public const string DisplayPath =
        "backend/gameserver-dotnet/" + ContractPaths.ContractFolderName + "/" + FileName;

    /// <summary>File name of the classification rules.</summary>
    public const string FileName = "classification.tsv";

    /// <summary>Absolute path of the classification rules.</summary>
    public static string FilePath => Path.Combine(ContractPaths.ModuleRoot, ContractPaths.ContractFolderName, FileName);

    /// <summary>Reads the committed rules.</summary>
    public static ContractClassification Load() => Parse(File.ReadAllText(FilePath));

    /// <summary>Parses TSV text (LF or CRLF).</summary>
    public static ContractClassification Parse(string text)
    {
        var rules = new List<ClassificationRule>();
        var errors = new List<string>();
        string[] lines = text.Split('\n');
        for (int i = 0; i < lines.Length; i++)
        {
            string line = lines[i].TrimEnd('\r');
            string trimmed = line.Trim();
            if (trimmed.Length == 0 || trimmed[0] == '#') continue;

            string[] fields = line.Split('\t');
            if (fields.Length != 3)
            {
                errors.Add("line " + (i + 1) + ": expected 3 tab-separated fields, found " + fields.Length);
                continue;
            }

            string pattern = fields[0].Trim();
            string kind = fields[1].Trim();
            string reason = fields[2].Trim();
            if (pattern.Length == 0) errors.Add("line " + (i + 1) + ": empty pattern");
            bool validKind = kind is "a" or "b" or "c" or "g";
            if (!validKind) errors.Add("line " + (i + 1) + ": class must be a, b, c or g, found '" + kind + "'");
            if (reason.Length == 0) errors.Add("line " + (i + 1) + ": empty reason");
            if (pattern.Length == 0 || !validKind || reason.Length == 0) continue;
            rules.Add(new ClassificationRule(pattern, kind[0], reason, i + 1));
        }

        return new ContractClassification(rules, errors);
    }

    /// <summary>
    /// <paramref name="signature"/> for a report a person reads: a class (g) const line
    /// shows <c>= &lt;generated&gt;</c> instead of its value, which changes with every SGL
    /// source edit and release and would make every committed report stale. Other lines are
    /// returned unchanged.
    /// </summary>
    public string Display(string signature)
    {
        if (!signature.StartsWith("const ", StringComparison.Ordinal) || Match(signature)?.Class != 'g') return signature;
        int value = signature.IndexOf(" = ", StringComparison.Ordinal);
        return value < 0 ? signature : signature.Substring(0, value) + " = <generated>";
    }

    /// <summary>The rule that classifies <paramref name="signature"/>, or null when none matches.</summary>
    public ClassificationRule? Match(string signature)
    {
        if (_bySignature.TryGetValue(signature, out ClassificationRule? exact)) return exact;

        // Longest-prefix match on '.'-separated name boundaries.
        string key = ContractCompat.MemberKey(signature);
        string? candidate = key;
        while (candidate != null)
        {
            if (_byName.TryGetValue(candidate, out ClassificationRule? rule)) return rule;
            candidate = Parent(candidate);
        }

        return null;
    }

    /// <summary>
    /// The name with its last <c>.</c>-separated segment removed, ignoring dots inside
    /// generic argument lists; null at the top. A constructor key <c>T..ctor</c> has
    /// parent <c>T</c>.
    /// </summary>
    private static string? Parent(string name)
    {
        int depth = 0;
        for (int i = name.Length - 1; i > 0; i--)
        {
            char c = name[i];
            if (c == '>') depth++;
            else if (c == '<') depth--;
            else if (c == '.' && depth == 0)
            {
                int end = i;
                if (name[i - 1] == '.') end = i - 1; // "T..ctor"
                return name.Substring(0, end);
            }
        }

        return null;
    }
}
