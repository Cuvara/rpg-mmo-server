using System.Text;

namespace GameServer.Tests.Contract;

/// <summary>
/// Runs the SGL stub proof (<see cref="StubProof"/>) and writes its report to
/// <c>Shared.GameLogic.Contract/stub-proof.txt</c>. The proof compiles the whole engine
/// twice, so it is opt-in: set <c>SGL_STUB_PROOF=1</c>, otherwise the test is reported
/// as skipped.
///
/// <para>The test passes when the report is written. It deliberately asserts nothing
/// about the number of errors: the report is the result, and "the engine does not
/// compile against a class-(a)-only SGL yet" is a finding, not a failure.</para>
/// </summary>
public class StubProofTests
{
    [SkippableFact]
    public void Stub_proof_writes_its_report()
    {
        Skip.IfNot(Environment.GetEnvironmentVariable(StubProof.EnvVar) == "1",
            "Set " + StubProof.EnvVar + "=1 to run the SGL stub proof and rewrite " + StubProof.ReportDisplayPath + ".");

        StubProofResult result = StubProof.Run();
        File.WriteAllText(StubProof.ReportPath, result.Report, new UTF8Encoding(encoderShouldEmitUTF8Identifier: false));

        Assert.True(File.Exists(StubProof.ReportPath));
        Assert.StartsWith("# SGL stub proof.", result.Report, StringComparison.Ordinal);
        Assert.True(result.TotalReferences > 0, "The engine reference inventory is empty.");
    }
}
