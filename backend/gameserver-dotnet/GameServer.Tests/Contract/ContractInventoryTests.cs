namespace GameServer.Tests.Contract;

/// <summary>
/// The SGL engine reference inventory, its classification and the generated contract
/// baseline (see <see cref="EngineReferenceInventory"/>, <see cref="ContractClassification"/>
/// and <see cref="ContractGenerator"/>).
///
/// <para><b>Regenerating.</b> From <c>backend/gameserver-dotnet</c>:
/// <c>SGL_CONTRACT_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract"</c>
/// rewrites <c>Shared.GameLogic.Contract/contract-baseline.txt</c> and the generated
/// section of <c>docs/SGL-ENGINE-CONTRACT.md</c>. Without the variable
/// <see cref="Regenerate"/> is skipped and <see cref="Committed_baseline_and_doc_match_the_generated_output"/>
/// fails when either file is stale.</para>
/// </summary>
public class ContractInventoryTests
{
    private static readonly object RegenLock = new();
    private static bool _regenerated;

    private static bool RegenRequested =>
        Environment.GetEnvironmentVariable(ContractGenerator.RegenEnvVar) == "1";

    private static ContractGenerator Generate() => Generate(ContractClassification.Load());

    private static ContractGenerator Generate(ContractClassification classification)
    {
        EngineReferenceInventory inventory = EngineReferenceInventory.Current;
        Assert.True(inventory.CompilationErrors.Count == 0,
            "The GameServer compilation the inventory is built from has "
            + inventory.CompilationErrors.Count + " error(s); an inventory over code that does not bind is not evidence:\n  "
            + string.Join("\n  ", inventory.CompilationErrors.Take(50)));
        return ContractGenerator.Create(inventory, classification);
    }

    /// <summary>Writes the files once per run when regeneration was requested.</summary>
    private static void RegenerateIfRequested()
    {
        if (!RegenRequested) return;
        lock (RegenLock)
        {
            if (_regenerated) return;
            Generate().WriteFiles();
            _regenerated = true;
        }
    }

    [SkippableFact]
    public void Regenerate()
    {
        Skip.IfNot(RegenRequested,
            "Set " + ContractGenerator.RegenEnvVar + "=1 to rewrite " + ContractPaths.BaselineDisplayPath
            + " and the generated section of " + ContractGenerator.DocDisplayPath + ".");
        RegenerateIfRequested();
        Assert.True(File.Exists(ContractPaths.BaselinePath));
    }

    [Fact]
    public void GameServer_compilation_has_zero_errors()
    {
        EngineReferenceInventory inventory = EngineReferenceInventory.Current;
        Assert.True(inventory.CompilationErrors.Count == 0,
            inventory.CompilationErrors.Count + " compile error(s):\n  " + string.Join("\n  ", inventory.CompilationErrors.Take(50)));
        Assert.True(inventory.SourceFileCount > 100,
            "Expected the whole GameServer source tree, compiled " + inventory.SourceFileCount + " file(s)");
    }

    [Fact]
    public void Inventory_finds_the_known_anchors()
    {
        // Guards the walker itself: a type named in declarations, a frozen 'in'
        // entry point, and a const (inlined by IL, so only syntax can see it).
        IReadOnlyCollection<string> signatures = EngineReferenceInventory.Current.References.Keys;
        Assert.Contains(signatures, s => s.StartsWith("type struct Shared.GameLogic.Components.Vec2 ", StringComparison.Ordinal));
        Assert.Contains(signatures, s => s.StartsWith("type struct Shared.GameLogic.Components.EntityState ", StringComparison.Ordinal));
        Assert.Contains(signatures, s => s.StartsWith("const Shared.GameLogic.", StringComparison.Ordinal));
        Assert.Contains(signatures, s => s.StartsWith("method Shared.GameLogic.Systems.", StringComparison.Ordinal)
                                         && s.Contains("(in Shared.GameLogic.Components.EntityState", StringComparison.Ordinal));
        Assert.All(EngineReferenceInventory.Current.References.Values, r => Assert.NotEmpty(r.Files));
    }

    [Fact]
    public void Classification_file_is_well_formed_and_has_no_unused_rules()
    {
        ContractClassification classification = ContractClassification.Load();
        Assert.True(classification.Errors.Count == 0,
            ContractClassification.DisplayPath + " is malformed:\n  " + string.Join("\n  ", classification.Errors));

        ContractGenerator generated = Generate(classification);
        List<ClassificationRule> unused = generated.UnusedRules(classification).ToList();
        Assert.True(unused.Count == 0,
            unused.Count + " rule(s) in " + ContractClassification.DisplayPath
            + " match no referenced SGL member; delete them or fix the pattern:\n  "
            + string.Join("\n  ", unused.Select(r => "line " + r.Line + ": " + r.Pattern)));
    }

    [Fact]
    public void Every_referenced_SGL_member_is_classified()
    {
        List<InventoryRow> unclassified = Generate().Unclassified.ToList();
        Assert.True(unclassified.Count == 0,
            unclassified.Count + " Shared.GameLogic member(s) the engine references match no rule in "
            + ContractClassification.DisplayPath + ". Add a rule (pattern<TAB>a|b|c<TAB>reason) for each:\n  "
            + string.Join("\n  ", unclassified.Select(r => r.Signature)));
    }

    [Fact]
    public void Baseline_holds_only_sorted_class_a_signatures_present_in_Shared_GameLogic()
    {
        ContractGenerator generated = Generate();
        ContractClassification classification = ContractClassification.Load();
        SortedSet<string> surface = SglSurface.ReadSgl();

        Assert.NotEmpty(generated.BaselineLines);
        var sorted = generated.BaselineLines.OrderBy(l => l, StringComparer.Ordinal).Distinct().ToList();
        Assert.Equal(sorted, generated.BaselineLines);
        foreach (string line in generated.BaselineLines)
        {
            Assert.True(classification.Match(line)?.Class == 'a', "Baseline line is not class (a): " + line);
            Assert.True(surface.Contains(line), "Baseline line is not in the Shared.GameLogic surface: " + line);
        }

        // The committed file holds the same lines, so the compat check guards them.
        List<string> committed = ContractCompat.ParseBaseline(File.ReadAllText(ContractPaths.BaselinePath));
        Assert.Equal(committed.OrderBy(l => l, StringComparer.Ordinal).ToList(), committed);
    }

    private const string DriftNote =
        "This drift test also fails when the change is only an addition (the engine references a new SGL member, "
        + "a class (a) struct gains a field or an enum a value, or a per-namespace file count changes) "
        + "until the regeneration is run; the compat check (ContractCompatTests) does not fail on additions.";

    [Fact]
    public void Committed_baseline_and_doc_match_the_generated_output()
    {
        RegenerateIfRequested();
        ContractGenerator generated = Generate();

        string committedBaseline = File.Exists(ContractPaths.BaselinePath) ? File.ReadAllText(ContractPaths.BaselinePath) : "";
        string? baselineDiff = ContractGenerator.FirstDifference(committedBaseline, generated.BaselineText);
        Assert.True(baselineDiff == null,
            ContractPaths.BaselineDisplayPath + " is stale (" + baselineDiff + ").\n"
            + "Regenerate from backend/gameserver-dotnet: " + ContractGenerator.RegenCommand + "\n" + DriftNote);

        string doc = File.Exists(ContractGenerator.DocPath) ? File.ReadAllText(ContractGenerator.DocPath) : "";
        string? section = ContractGenerator.ExtractSection(doc);
        Assert.True(section != null,
            ContractGenerator.DocDisplayPath + " has no '" + ContractGenerator.BeginMarker + "' ... '"
            + ContractGenerator.EndMarker + "' section. Regenerate: " + ContractGenerator.RegenCommand);
        string? docDiff = ContractGenerator.FirstDifference(section!, generated.DocSection());
        Assert.True(docDiff == null,
            ContractGenerator.DocDisplayPath + " generated section is stale (" + docDiff + ").\n"
            + "Regenerate from backend/gameserver-dotnet: " + ContractGenerator.RegenCommand + "\n" + DriftNote);
    }

    [Fact]
    public void Doc_splice_keeps_text_outside_the_markers()
    {
        string doc = "# Title\r\n\r\nintro\r\n" + ContractGenerator.BeginMarker + "\nold\n" + ContractGenerator.EndMarker + "\ntail\n";
        string section = ContractGenerator.BeginMarker + "\nnew\n" + ContractGenerator.EndMarker;
        string spliced = ContractGenerator.SpliceDoc(doc, section);
        Assert.Equal("# Title\n\nintro\n" + section + "\ntail\n", spliced);
        Assert.Equal(section, ContractGenerator.ExtractSection(spliced));
        Assert.Contains(section, ContractGenerator.SpliceDoc(null, section));
    }

    [Fact]
    public void Classification_most_specific_rule_wins()
    {
        ContractClassification c = ContractClassification.Parse(
            "# comment\n"
            + "Ns\tb\tnamespace\n"
            + "Ns.T\ta\ttype\n"
            + "Ns.T.Rule\tb\tmember\n"
            + "method Ns.T.Rule(int) : public static int\tc\texact overload\n");
        Assert.Empty(c.Errors);
        Assert.Equal('a', c.Match("type struct Ns.T : public")!.Class);
        Assert.Equal('a', c.Match("field Ns.T.X : public float")!.Class);
        Assert.Equal('a', c.Match("ctor Ns.T(float) : public")!.Class);
        Assert.Equal('b', c.Match("method Ns.T.Rule(float) : public static int")!.Class);
        Assert.Equal('c', c.Match("method Ns.T.Rule(int) : public static int")!.Class);
        Assert.Equal('b', c.Match("type class Ns.Other : public static")!.Class);
        Assert.Null(c.Match("type class Other.T : public"));
        Assert.Null(c.Match("type class Ns2.T : public"));

        ContractClassification bad = ContractClassification.Parse("Ns\tx\treason\nNs.T\ta\nNs\tb\tdup\n");
        Assert.Equal(2, bad.Errors.Count);
    }
}
