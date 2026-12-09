using System.Text;

namespace GameServer.Tests.Contract;

/// <summary>
/// The SGL stub gate (ADR-35): the game server engine must compile against a
/// Shared.GameLogic that keeps only the class (a) contract members, every kept body
/// replaced by <c>throw null</c> (<see cref="StubProof"/>). Always on: no environment
/// variable and no skip, so the ordinary <c>dotnet test</c> of ci-dotnet.yml enforces it.
///
/// <para><b>What it protects.</b> The customer may replace every rule body in
/// Shared.GameLogic; the engine may depend only on the class (a) signatures. Game rules
/// reach the engine only through the engine hooks (<c>Shared.GameLogic.EngineHooks</c>).
/// A new direct engine reference to a rule member (class b or c), or to anything else
/// outside the class (a) baseline, is a compile error against the stub and fails this
/// test with each error on its own line.</para>
///
/// <para><b>When it fails.</b> Route the new reference through an engine hook (add one if
/// none fits: a hook is an additive engine contract change, see
/// <c>docs/SGL-ENGINE-CONTRACT.md</c>), or, when the member really is engine contract,
/// class it (a) in <c>Shared.GameLogic.Contract/classification.tsv</c> and regenerate the
/// baseline. The report file is not written here: <see cref="StubProofTests"/> rewrites
/// it on request.</para>
/// </summary>
public class StubProofGateTests
{
    [Fact]
    public void Engine_compiles_against_the_class_a_stub()
    {
        StubProofResult result = StubProof.Run();

        Assert.True(result.TotalReferences > 0, "The engine reference inventory is empty; the gate would prove nothing.");
        Assert.True(result.Feasible, FailureMessage(result));
    }

    private static string FailureMessage(StubProofResult result)
    {
        var sb = new StringBuilder();
        sb.Append("SGL stub gate failed: the game server engine does not compile against a class-(a)-only Shared.GameLogic.\n");

        sb.Append("Stub compile errors: ").Append(result.StubErrors).Append('\n');
        foreach (string line in result.StubErrorLines)
            sb.Append("  ").Append(line).Append('\n');

        sb.Append("Engine compile errors against the stub: ").Append(result.EngineErrors).Append('\n');
        foreach (string line in result.EngineErrorLines)
            sb.Append("  ").Append(line).Append('\n');

        sb.Append("Engine references absent from the stub: ").Append(result.AbsentReferences)
          .Append(" of ").Append(result.TotalReferences).Append('\n');
        foreach (string line in result.AbsentReferenceLines)
            sb.Append("  ").Append(line).Append('\n');

        sb.Append('\n')
          .Append("The engine reaches game rules only through Shared.GameLogic.EngineHooks (ADR-35).\n")
          .Append("Route each reference above through an engine hook (add one if none fits), or, if the member is\n")
          .Append("engine contract, class it (a) in Shared.GameLogic.Contract/classification.tsv and regenerate from\n")
          .Append("backend/gameserver-dotnet: ").Append(ContractGenerator.RegenCommand).Append('\n')
          .Append("Full report: ").Append(StubProof.RunCommand);
        return sb.ToString();
    }
}
