using Xunit.Abstractions;

namespace GameServer.Tests.Contract;

/// <summary>
/// The SGL engine reference inventory, its classification and the generated contract
/// baseline (see <see cref="EngineReferenceInventory"/>, <see cref="ContractClassification"/>
/// and <see cref="ContractGenerator"/>).
///
/// <para><b>What fails.</b> Only member signatures and classification are checked,
/// each by a named test: the committed baseline is sorted and unique
/// (<see cref="Committed_baseline_is_sorted_and_unique"/>), every committed baseline line
/// is still class (a) (<see cref="Committed_baseline_lines_are_all_class_a"/>), and every
/// SGL member the engine references is classified
/// (<see cref="Every_referenced_SGL_member_is_classified"/>). That the baseline lines are
/// still in the compiled SGL is the compat check (<see cref="ContractCompatTests"/>).</para>
///
/// <para><b>What does not fail.</b> Per-member engine file counts and the generated
/// tables of <c>docs/SGL-ENGINE-CONTRACT.md</c> are informational and are never
/// compared. An ordinary GameServer edit that adds, removes or moves SGL references,
/// a new engine reference to a class (a) member, a baseline line the engine no longer
/// references, and a new field of a class (a) struct or value of a class (a) enum all
/// pass: <see cref="Class_a_members_not_yet_in_the_baseline_are_reported"/> lists the
/// pending lines in the test output ("not yet in baseline, picked up at next regen").</para>
///
/// <para><b>Regenerating.</b> From <c>backend/gameserver-dotnet</c>:
/// <c>SGL_CONTRACT_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract"</c>
/// rewrites <c>Shared.GameLogic.Contract/contract-baseline.txt</c> and the generated
/// section of <c>docs/SGL-ENGINE-CONTRACT.md</c>. Needed for an intentional contract
/// change or to refresh the informational doc tables; without the variable
/// <see cref="Regenerate"/> is skipped.</para>
/// </summary>
public class ContractInventoryTests
{
    private static readonly object RegenLock = new();
    private static bool _regenerated;

    private readonly ITestOutputHelper _output;

    public ContractInventoryTests(ITestOutputHelper output)
    {
        _output = output;
    }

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

    /// <summary>
    /// The signature lines of the committed baseline, in file order (after a
    /// requested regeneration, so a regen run checks what it wrote).
    /// </summary>
    private static List<string> CommittedBaseline()
    {
        RegenerateIfRequested();
        Assert.True(File.Exists(ContractPaths.BaselinePath),
            "SGL contract baseline not found: " + ContractPaths.BaselineDisplayPath
            + ". Generate it from backend/gameserver-dotnet: " + ContractGenerator.RegenCommand);
        return ContractCompat.ParseBaseline(File.ReadAllText(ContractPaths.BaselinePath));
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

    /// <summary>
    /// The rules must parse. A rule that matches no referenced member is reported in
    /// the test output, not failed: an engine edit that drops the last reference a rule
    /// covered is ordinary, and the rule is cleaned up at the next regeneration.
    /// </summary>
    [Fact]
    public void Classification_file_is_well_formed()
    {
        ContractClassification classification = ContractClassification.Load();
        Assert.True(classification.Errors.Count == 0,
            ContractClassification.DisplayPath + " is malformed:\n  " + string.Join("\n  ", classification.Errors));

        ContractGenerator generated = Generate(classification);
        List<ClassificationRule> unused = generated.UnusedRules(classification).ToList();
        if (unused.Count > 0)
        {
            _output.WriteLine(unused.Count + " rule(s) in " + ContractClassification.DisplayPath
                              + " match no member the engine references today (informational; delete them at the next regen "
                              + "if the engine no longer needs them):");
            foreach (ClassificationRule rule in unused)
                _output.WriteLine("  line " + rule.Line + ": " + rule.Pattern);
        }
    }

    /// <summary>Rule (c): every SGL member the engine references matches a rule.</summary>
    [Fact]
    public void Every_referenced_SGL_member_is_classified()
    {
        List<InventoryRow> unclassified = Generate().Unclassified.ToList();
        Assert.True(unclassified.Count == 0,
            unclassified.Count + " Shared.GameLogic member(s) the engine references match no rule in "
            + ContractClassification.DisplayPath + ". Add a rule (pattern<TAB>a|b|c<TAB>reason) for each:\n  "
            + string.Join("\n  ", unclassified.Select(r => r.Signature)));
    }

    /// <summary>Rule (a): the committed baseline lines are in ordinal order with no duplicate.</summary>
    [Fact]
    public void Committed_baseline_is_sorted_and_unique()
    {
        List<string> committed = CommittedBaseline();
        Assert.NotEmpty(committed);

        var problems = new List<string>();
        for (int i = 1; i < committed.Count; i++)
        {
            int order = string.CompareOrdinal(committed[i - 1], committed[i]);
            if (order == 0) problems.Add("duplicate: " + committed[i]);
            else if (order > 0) problems.Add("out of order: " + committed[i] + "\n    after: " + committed[i - 1]);
        }

        Assert.True(problems.Count == 0,
            ContractPaths.BaselineDisplayPath + " is not sorted (ordinal) and unique, " + problems.Count + " problem(s):\n  "
            + string.Join("\n  ", problems) + "\nRegenerate it from backend/gameserver-dotnet: " + ContractGenerator.RegenCommand);
    }

    /// <summary>
    /// Rule (b): every committed baseline line is class (a) by
    /// <c>classification.tsv</c>. A classification change that demotes a baseline member
    /// to (b) or (c), or a rule removed so a baseline line matches nothing, fails here
    /// until the regeneration drops the line from the baseline.
    /// </summary>
    [Fact]
    public void Committed_baseline_lines_are_all_class_a()
    {
        ContractClassification classification = ContractClassification.Load();
        Assert.True(classification.Errors.Count == 0,
            ContractClassification.DisplayPath + " is malformed:\n  " + string.Join("\n  ", classification.Errors));

        var notA = new List<string>();
        foreach (string line in CommittedBaseline())
        {
            ClassificationRule? rule = classification.Match(line);
            if (rule?.Class == 'a') continue;
            notA.Add(line + "\n    " + (rule == null
                ? "matches no rule"
                : "class (" + rule.Class + ") by line " + rule.Line + ": " + rule.Pattern));
        }

        Assert.True(notA.Count == 0,
            notA.Count + " line(s) of " + ContractPaths.BaselineDisplayPath + " are not class (a) in "
            + ContractClassification.DisplayPath + ":\n  " + string.Join("\n  ", notA)
            + "\nA demoted member leaves the contract: that is an intentional contract change. Regenerate from "
            + "backend/gameserver-dotnet (" + ContractGenerator.RegenCommand + "), review the diff and record it in the CHANGELOG.");
    }

    /// <summary>
    /// The generator itself: the baseline it would write is sorted, distinct, class (a)
    /// only, and present in the compiled SGL surface.
    /// </summary>
    [Fact]
    public void Generated_baseline_holds_only_sorted_class_a_signatures_present_in_Shared_GameLogic()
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
    }

    /// <summary>
    /// Never fails. Lists the class (a) lines the generator would add to the baseline
    /// (a new engine reference, a new field of a class (a) struct, a new value of a
    /// class (a) enum) and the baseline lines the engine no longer references. Both are
    /// ordinary between regenerations.
    /// </summary>
    [Fact]
    public void Class_a_members_not_yet_in_the_baseline_are_reported()
    {
        var committed = new HashSet<string>(CommittedBaseline(), StringComparer.Ordinal);
        ContractGenerator generated = Generate();
        var generatedLines = new HashSet<string>(generated.BaselineLines, StringComparer.Ordinal);

        List<string> pending = generated.BaselineLines.Where(l => !committed.Contains(l)).ToList();
        List<string> unreferenced = committed.Where(l => !generatedLines.Contains(l))
            .OrderBy(l => l, StringComparer.Ordinal).ToList();

        if (pending.Count == 0 && unreferenced.Count == 0)
        {
            _output.WriteLine(ContractPaths.BaselineDisplayPath + " matches the generated baseline.");
            return;
        }

        if (pending.Count > 0)
        {
            _output.WriteLine(pending.Count + " class (a) member(s) not yet in baseline, picked up at next regen ("
                              + ContractGenerator.RegenCommand + "):");
            foreach (string line in pending) _output.WriteLine("  " + line);
        }

        if (unreferenced.Count > 0)
        {
            _output.WriteLine(unreferenced.Count + " baseline line(s) the engine no longer references, dropped at next regen "
                              + "(still guarded by the compat check until then):");
            foreach (string line in unreferenced) _output.WriteLine("  " + line);
        }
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
            + "method Ns.T.Rule(int) : public static int\tc\texact overload\n"
            + "Ns.Id\tg\tgenerated build identity\n");
        Assert.Empty(c.Errors);
        Assert.Equal('a', c.Match("type struct Ns.T : public")!.Class);
        Assert.Equal('a', c.Match("field Ns.T.X : public float")!.Class);
        Assert.Equal('a', c.Match("ctor Ns.T(float) : public")!.Class);
        Assert.Equal('b', c.Match("method Ns.T.Rule(float) : public static int")!.Class);
        Assert.Equal('c', c.Match("method Ns.T.Rule(int) : public static int")!.Class);
        Assert.Equal('b', c.Match("type class Ns.Other : public static")!.Class);
        Assert.Equal('g', c.Match("const Ns.Id.Value : public string = \"x\"")!.Class);
        Assert.Equal("const Ns.Id.Value : public string = <generated>", c.Display("const Ns.Id.Value : public string = \"x\""));
        Assert.Equal("const Ns.T.K : public int = 1", c.Display("const Ns.T.K : public int = 1"));
        Assert.Null(c.Match("type class Other.T : public"));
        Assert.Null(c.Match("type class Ns2.T : public"));

        ContractClassification bad = ContractClassification.Parse("Ns\tx\treason\nNs.T\ta\nNs\tb\tdup\n");
        Assert.Equal(2, bad.Errors.Count);
    }
}
