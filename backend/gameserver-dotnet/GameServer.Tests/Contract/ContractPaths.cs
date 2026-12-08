namespace GameServer.Tests.Contract;

/// <summary>
/// Repository locations of the SGL engine contract files, resolved from the test
/// assembly location the same way <c>GoldenVectors.Directory</c> finds the golden
/// vectors: walk up from <see cref="AppContext.BaseDirectory"/> to the
/// <c>backend/gameserver-dotnet</c> directory.
/// </summary>
internal static class ContractPaths
{
    /// <summary>Folder that holds the baseline, outside the Unity package folder.</summary>
    public const string ContractFolderName = "Shared.GameLogic.Contract";

    /// <summary>File name of the machine-readable contract baseline.</summary>
    public const string BaselineFileName = "contract-baseline.txt";

    /// <summary>
    /// The <c>backend/gameserver-dotnet</c> directory: the first ancestor of the test
    /// output directory that contains both <c>GameServer.sln</c> and the
    /// <c>Shared.GameLogic</c> folder.
    /// </summary>
    public static string ModuleRoot
    {
        get
        {
            var dir = new DirectoryInfo(AppContext.BaseDirectory);
            while (dir != null)
            {
                if (File.Exists(Path.Combine(dir.FullName, "GameServer.sln"))
                    && Directory.Exists(Path.Combine(dir.FullName, "Shared.GameLogic")))
                    return dir.FullName;
                dir = dir.Parent;
            }

            throw new DirectoryNotFoundException(
                "backend/gameserver-dotnet (GameServer.sln + Shared.GameLogic/) not found above "
                + AppContext.BaseDirectory);
        }
    }

    /// <summary>Absolute path of <c>Shared.GameLogic.Contract/contract-baseline.txt</c>.</summary>
    public static string BaselinePath => Path.Combine(ModuleRoot, ContractFolderName, BaselineFileName);

    /// <summary>Repository-relative path, for messages a person reads.</summary>
    public const string BaselineDisplayPath =
        "backend/gameserver-dotnet/" + ContractFolderName + "/" + BaselineFileName;

    /// <summary>
    /// Header written into a missing baseline file. Every line is a comment, so a
    /// placeholder baseline holds no members and the check passes until members
    /// are recorded.
    /// </summary>
    public const string PlaceholderHeader =
        "# SGL engine contract baseline.\n"
        + "#\n"
        + "# One signature line per Shared.GameLogic type or member the game server engine\n"
        + "# depends on (class (a) in backend/gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md).\n"
        + "# Format: produced by GameServer.Tests/Contract/SglSignature.cs; do not hand-format.\n"
        + "# Checked by GameServer.Tests.Contract.ContractCompatTests: a line here that is\n"
        + "# missing from the compiled Shared.GameLogic surface fails the build (removed or\n"
        + "# changed member). Members only added to Shared.GameLogic never fail it.\n"
        + "#\n"
        + "# To change the contract intentionally: run the contract tests with\n"
        + "# SGL_CONTRACT_DUMP=<file> to write the full current surface, then replace or\n"
        + "# delete the affected lines here and record the change in the CHANGELOG.\n"
        + "# Lines starting with '#' and blank lines are ignored.\n";
}
