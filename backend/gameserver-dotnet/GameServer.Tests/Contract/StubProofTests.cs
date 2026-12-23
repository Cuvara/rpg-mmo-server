using System.Text;
using System.Text.RegularExpressions;

namespace GameServer.Tests.Contract;

/// <summary>
/// Rewrites the SGL stub proof report, <c>Shared.GameLogic.Contract/stub-proof.txt</c>,
/// from <see cref="StubProof"/>. Opt-in: set <c>SGL_STUB_PROOF=1</c>, otherwise the test
/// is reported as skipped.
///
/// <para>This test only writes the report. The proof itself is a gate that runs on every
/// test run, <see cref="StubProofGateTests"/>, and fails on any stub or engine compile
/// error; both read the same once-per-run <see cref="StubProof.Run"/> result.</para>
/// </summary>
public class StubProofTests
{
    [SkippableFact]
    public void Stub_proof_writes_its_report()
    {
        Skip.IfNot(Environment.GetEnvironmentVariable(StubProof.EnvVar) == "1",
            "Set " + StubProof.EnvVar + "=1 to rewrite " + StubProof.ReportDisplayPath
            + " (the proof itself always runs as StubProofGateTests).");

        StubProofResult result = StubProof.Run();
        File.WriteAllText(StubProof.ReportPath, result.Report, new UTF8Encoding(encoderShouldEmitUTF8Identifier: false));

        Assert.True(File.Exists(StubProof.ReportPath));
        Assert.StartsWith("# SGL stub proof.", result.Report, StringComparison.Ordinal);
        Assert.True(result.TotalReferences > 0, "The engine reference inventory is empty.");
    }

    [Fact]
    public void Stub_keeps_a_non_visible_constructor_whose_parameter_type_is_not_kept_as_a_placeholder()
    {
        (string stubText, IReadOnlyList<string> errors) = StubProof.StubSource(@"
namespace Sample
{
internal sealed class Hidden { }
public sealed class Widget
{
    private Widget(Hidden hidden) { }
    public static Widget Make() => null!;
}
}");

        Assert.Empty(errors);
        Assert.DoesNotContain("Hidden", stubText, StringComparison.Ordinal);
        Assert.Single(Regex.Matches(stubText, @"private\s+Widget\s*\(\s*\)"));
    }

    [Fact]
    public void Stub_adds_no_placeholder_when_the_type_already_has_a_parameterless_constructor()
    {
        (string stubText, IReadOnlyList<string> errors) = StubProof.StubSource(@"
namespace Sample
{
internal sealed class Hidden { }
public class Gadget
{
    internal Gadget() { }
    private Gadget(Hidden hidden) { }
    private Gadget(Hidden hidden, int extra) { }
    public int Value => 1;
}
}");

        Assert.Empty(errors);
        Assert.Single(Regex.Matches(stubText, @"\bGadget\s*\("));
        Assert.Single(Regex.Matches(stubText, @"internal\s+Gadget\s*\(\s*\)"));
    }

    [Fact]
    public void Stub_synthesizes_at_most_one_placeholder_per_type()
    {
        (string stubText, IReadOnlyList<string> errors) = StubProof.StubSource(@"
namespace Sample
{
internal sealed class Hidden { }
public class Gizmo
{
    private Gizmo(Hidden hidden) { }
    private Gizmo(Hidden hidden, int extra) { }
    public int Value => 1;
}
}");

        Assert.Empty(errors);
        Assert.Single(Regex.Matches(stubText, @"\bGizmo\s*\("));
    }
}
