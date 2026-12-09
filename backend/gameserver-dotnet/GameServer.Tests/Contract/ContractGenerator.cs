using System.Text;
using Microsoft.CodeAnalysis;

namespace GameServer.Tests.Contract;

/// <summary>One row of the generated inventory: a referenced SGL type or member.</summary>
internal sealed class InventoryRow
{
    public InventoryRow(string signature, string ns, int engineFiles, ClassificationRule? rule, bool shapeOnly)
    {
        Signature = signature;
        Namespace = ns;
        EngineFiles = engineFiles;
        Rule = rule;
        ShapeOnly = shapeOnly;
    }

    public string Signature { get; }
    public string Namespace { get; }

    /// <summary>GameServer source files that reference it; 0 for a shape-only member.</summary>
    public int EngineFiles { get; }

    /// <summary>The classification rule, or null when unclassified.</summary>
    public ClassificationRule? Rule { get; }

    /// <summary>
    /// Not referenced by the engine itself, but part of the declared shape of a
    /// referenced class (a) struct or enum (an instance field or an enum value).
    /// </summary>
    public bool ShapeOnly { get; }
}

/// <summary>
/// Produces, from the engine reference inventory and the classification rules, the two
/// committed artifacts: the contract baseline
/// (<c>Shared.GameLogic.Contract/contract-baseline.txt</c>) and the generated section of
/// <c>docs/SGL-ENGINE-CONTRACT.md</c>. Pure function of its inputs. Only a regeneration
/// (<see cref="RegenEnvVar"/>) writes them; no test compares the committed files with a
/// fresh run byte for byte. The tests check signatures and classification only
/// (<see cref="ContractInventoryTests"/>), so the doc tables and their per-member engine
/// file counts are informational and may lag the engine until the next regeneration.
/// </summary>
internal sealed class ContractGenerator
{
    /// <summary>Environment variable that makes the regeneration test rewrite the files.</summary>
    public const string RegenEnvVar = "SGL_CONTRACT_REGEN";

    /// <summary>
    /// The command that regenerates the inventory, the baseline and the doc section. Needed
    /// for an intentional contract change or to refresh the doc tables; ordinary engine
    /// edits do not require it.
    /// </summary>
    public const string RegenCommand =
        "SGL_CONTRACT_REGEN=1 dotnet test --filter \"FullyQualifiedName~GameServer.Tests.Contract\"";

    public const string BeginMarker = "<!-- BEGIN GENERATED: sgl-engine-inventory -->";
    public const string EndMarker = "<!-- END GENERATED: sgl-engine-inventory -->";

    /// <summary>Repository-relative path of the inventory document.</summary>
    public const string DocDisplayPath = "backend/gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md";

    /// <summary>Absolute path of the inventory document.</summary>
    public static string DocPath => Path.Combine(ContractPaths.ModuleRoot, "docs", "SGL-ENGINE-CONTRACT.md");

    private ContractGenerator(List<InventoryRow> rows, List<string> baseline, int sourceFiles)
    {
        Rows = rows;
        BaselineLines = baseline;
        SourceFileCount = sourceFiles;
    }

    /// <summary>Referenced members plus the shape-only members of referenced (a) types, ordinal by signature.</summary>
    public IReadOnlyList<InventoryRow> Rows { get; }

    /// <summary>Sorted, distinct class (a) signature lines.</summary>
    public IReadOnlyList<string> BaselineLines { get; }

    public int SourceFileCount { get; }

    /// <summary>Rows that no rule classifies.</summary>
    public IEnumerable<InventoryRow> Unclassified => Rows.Where(r => r.Rule == null);

    /// <summary>The full text of contract-baseline.txt (LF line endings).</summary>
    public string BaselineText => ContractPaths.BaselineHeader + string.Join("", BaselineLines.Select(l => l + "\n"));

    public static ContractGenerator Create(EngineReferenceInventory inventory, ContractClassification classification)
    {
        var rows = new SortedDictionary<string, InventoryRow>(StringComparer.Ordinal);
        foreach (EngineReference reference in inventory.References.Values)
        {
            rows[reference.Signature] = new InventoryRow(
                reference.Signature, reference.Namespace, reference.Files.Count,
                classification.Match(reference.Signature), shapeOnly: false);
        }

        // Declared shape of referenced class (a) structs and enums: a component
        // struct is meaningful to the engine only with all of its fields (layout,
        // default value, copy semantics), and an enum with all of its values.
        foreach (EngineReference reference in inventory.References.Values)
        {
            if (reference.Symbol is not INamedTypeSymbol type) continue;
            if (type.TypeKind is not (TypeKind.Struct or TypeKind.Enum)) continue;
            if (classification.Match(reference.Signature)?.Class != 'a') continue;

            foreach (ISymbol member in type.GetMembers())
            {
                if (member is not IFieldSymbol field) continue;
                if (type.TypeKind == TypeKind.Struct && (field.IsStatic || field.IsConst)) continue;
                string? signature = SglSignature.Format(field);
                if (signature == null || rows.ContainsKey(signature)) continue;
                rows[signature] = new InventoryRow(signature, reference.Namespace, 0,
                    classification.Match(signature), shapeOnly: true);
            }
        }

        List<string> baseline = rows.Values
            .Where(r => r.Rule?.Class == 'a')
            .Select(r => r.Signature)
            .ToList(); // already ordinal-sorted and distinct (dictionary keys)

        return new ContractGenerator(rows.Values.ToList(), baseline, inventory.SourceFileCount);
    }

    /// <summary>The rules no row matched: stale data that would hide a future change.</summary>
    public IEnumerable<ClassificationRule> UnusedRules(ContractClassification classification)
    {
        var used = new HashSet<ClassificationRule>(Rows.Where(r => r.Rule != null).Select(r => r.Rule!));
        return classification.Rules.Where(r => !used.Contains(r));
    }

    // ── Document section ─────────────────────────────────────────────────────

    /// <summary>The text between (and including) the two markers, LF line endings.</summary>
    public string DocSection()
    {
        var sb = new StringBuilder();
        sb.Append(BeginMarker).Append('\n');
        sb.Append("<!-- Generated by GameServer.Tests/Contract (ContractInventoryTests). Do not edit by hand.\n")
          .Append("     Regenerate: ").Append(RegenCommand).Append(" -->\n\n");

        List<IGrouping<string, InventoryRow>> groups = Rows
            .GroupBy(r => r.Namespace)
            .OrderBy(g => g.Key, StringComparer.Ordinal)
            .ToList();

        int referenced = Rows.Count(r => !r.ShapeOnly);
        sb.Append("Compiled ").Append(SourceFileCount).Append(" GameServer source files with zero errors. ")
          .Append(referenced).Append(" Shared.GameLogic types and members are referenced by the engine; ")
          .Append(Rows.Count - referenced).Append(" more are shape-only members of referenced class (a) structs and enums. ")
          .Append("The baseline holds ").Append(BaselineLines.Count).Append(" class (a) signatures.\n\n");

        sb.Append("| Namespace | Referenced | (a) | (b) | (c) | (g) | Shape-only | Baseline lines |\n");
        sb.Append("|---|---:|---:|---:|---:|---:|---:|---:|\n");
        foreach (IGrouping<string, InventoryRow> g in groups)
            AppendTotals(sb, "`" + g.Key + "`", g.ToList());
        AppendTotals(sb, "**Total**", Rows.ToList());
        sb.Append('\n');

        foreach (IGrouping<string, InventoryRow> g in groups)
        {
            sb.Append("### `").Append(g.Key).Append("`\n\n");
            sb.Append("| Signature | Engine files | Class | Reason |\n");
            sb.Append("|---|---:|:---:|---|\n");
            foreach (InventoryRow row in g)
            {
                string shown = row.Rule?.Class == 'g' ? GeneratedDisplay(row.Signature) : row.Signature;
                sb.Append("| `").Append(Cell(shown)).Append("` | ")
                  .Append(row.ShapeOnly ? "shape" : row.EngineFiles.ToString(System.Globalization.CultureInfo.InvariantCulture))
                  .Append(" | ").Append(row.Rule == null ? "?" : row.Rule.Class.ToString())
                  .Append(" | ").Append(row.Rule == null ? "UNCLASSIFIED" : Cell(row.Rule.Reason))
                  .Append(" |\n");
            }

            List<InventoryRow> list = g.ToList();
            sb.Append('\n').Append(list.Count(r => !r.ShapeOnly)).Append(" referenced: (a) ")
              .Append(Count(list, 'a', false)).Append(", (b) ").Append(Count(list, 'b', false))
              .Append(", (c) ").Append(Count(list, 'c', false))
              .Append(", (g) ").Append(Count(list, 'g', false)).Append("; ")
              .Append(list.Count(r => r.ShapeOnly)).Append(" shape-only.\n\n");
        }

        sb.Append(EndMarker);
        return sb.ToString();
    }

    private static void AppendTotals(StringBuilder sb, string label, List<InventoryRow> rows)
    {
        sb.Append("| ").Append(label)
          .Append(" | ").Append(rows.Count(r => !r.ShapeOnly))
          .Append(" | ").Append(Count(rows, 'a', false))
          .Append(" | ").Append(Count(rows, 'b', false))
          .Append(" | ").Append(Count(rows, 'c', false))
          .Append(" | ").Append(Count(rows, 'g', false))
          .Append(" | ").Append(rows.Count(r => r.ShapeOnly))
          .Append(" | ").Append(rows.Count(r => r.Rule?.Class == 'a'))
          .Append(" |\n");
    }

    /// <summary>
    /// A class (g) const line with its value replaced by <c>&lt;generated&gt;</c>: the value
    /// changes with every SGL source edit and release (same rule as
    /// <see cref="ContractClassification.Display"/>).
    /// </summary>
    private static string GeneratedDisplay(string signature)
    {
        if (!signature.StartsWith("const ", StringComparison.Ordinal)) return signature;
        int value = signature.IndexOf(" = ", StringComparison.Ordinal);
        return value < 0 ? signature : signature.Substring(0, value) + " = <generated>";
    }

    private static int Count(List<InventoryRow> rows, char kind, bool shapeOnly) =>
        rows.Count(r => r.ShapeOnly == shapeOnly && r.Rule?.Class == kind);

    /// <summary>Markdown table cell text: a pipe would end the cell.</summary>
    private static string Cell(string text) => text.Replace("|", "\\|");

    /// <summary>
    /// <paramref name="document"/> with its generated section replaced by
    /// <paramref name="section"/>; a document without markers gets the section
    /// appended. Text outside the markers is kept byte for byte (line endings
    /// normalized to LF).
    /// </summary>
    public static string SpliceDoc(string? document, string section)
    {
        if (document == null)
        {
            return "# Shared.GameLogic engine contract\n\n"
                   + "The SGL types and members the game server engine references, and which of them are its contract.\n\n"
                   + section + "\n";
        }

        string doc = Normalize(document);
        int begin = doc.IndexOf(BeginMarker, StringComparison.Ordinal);
        int end = doc.IndexOf(EndMarker, StringComparison.Ordinal);
        if (begin < 0 || end < begin)
            return doc.TrimEnd('\n') + "\n\n" + section + "\n";
        return doc.Substring(0, begin) + section + doc.Substring(end + EndMarker.Length);
    }

    /// <summary>The generated section of <paramref name="document"/>, or null when it has no markers.</summary>
    public static string? ExtractSection(string document)
    {
        string doc = Normalize(document);
        int begin = doc.IndexOf(BeginMarker, StringComparison.Ordinal);
        int end = doc.IndexOf(EndMarker, StringComparison.Ordinal);
        if (begin < 0 || end < begin) return null;
        return doc.Substring(begin, end + EndMarker.Length - begin);
    }

    /// <summary>LF line endings (a Windows checkout may hold CRLF).</summary>
    public static string Normalize(string text) => text.Replace("\r\n", "\n");

    /// <summary>Writes the baseline and the doc section to the repository.</summary>
    public void WriteFiles()
    {
        Directory.CreateDirectory(Path.GetDirectoryName(ContractPaths.BaselinePath)!);
        File.WriteAllText(ContractPaths.BaselinePath, BaselineText);
        string? doc = File.Exists(DocPath) ? File.ReadAllText(DocPath) : null;
        File.WriteAllText(DocPath, SpliceDoc(doc, DocSection()));
    }
}
