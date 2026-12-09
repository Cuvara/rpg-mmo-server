using System.Text;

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
}
