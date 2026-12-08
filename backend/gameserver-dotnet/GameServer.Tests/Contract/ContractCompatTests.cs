namespace GameServer.Tests.Contract;

/// <summary>
/// The SGL engine contract check: every line of
/// <c>Shared.GameLogic.Contract/contract-baseline.txt</c> must still be part of the
/// compiled Shared.GameLogic public surface. A removed member or a changed signature
/// fails with the member named; members that are only added pass.
///
/// <para>Runs in the ordinary <c>dotnet test</c> of GameServer.Tests, so ci-dotnet.yml
/// enforces it with no extra step.</para>
///
/// <para><b>Updating the baseline intentionally.</b> The baseline is generated: run
/// <c>SGL_CONTRACT_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract"</c>
/// from <c>backend/gameserver-dotnet</c> (see <see cref="ContractGenerator"/>), review the
/// diff of the baseline and of <c>docs/SGL-ENGINE-CONTRACT.md</c>, and record the change in
/// the CHANGELOG. <c>SGL_CONTRACT_DUMP=&lt;file&gt;</c> additionally writes the full current
/// surface, one signature per line, to that file, to look up a member's new signature.</para>
/// </summary>
public class ContractCompatTests
{
    /// <summary>
    /// Environment variable naming a file to write the full current SGL surface to.
    /// Unset by default: the check then writes nothing.
    /// </summary>
    public const string DumpEnvVar = "SGL_CONTRACT_DUMP";

    [Fact]
    public void Baseline_members_are_all_present_in_Shared_GameLogic()
    {
        string baselinePath = ContractPaths.BaselinePath;
        if (!File.Exists(baselinePath))
        {
            // First run on a tree without a baseline: create the comment-only
            // placeholder so the file exists to be filled; it holds no members.
            Directory.CreateDirectory(Path.GetDirectoryName(baselinePath)!);
            File.WriteAllText(baselinePath, ContractPaths.PlaceholderHeader);
        }

        List<string> baseline = ContractCompat.ParseBaseline(File.ReadAllText(baselinePath));
        SortedSet<string> current = SglSurface.ReadSgl();

        string? dump = Environment.GetEnvironmentVariable(DumpEnvVar);
        if (!string.IsNullOrWhiteSpace(dump))
            File.WriteAllText(dump, string.Join("\n", current) + "\n");

        IReadOnlyList<string> missing = ContractCompat.Compare(baseline, current);
        Assert.True(missing.Count == 0,
            ContractCompat.FailureMessage(missing, current, ContractPaths.BaselineDisplayPath));
    }
}
