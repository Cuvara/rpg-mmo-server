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
    /// Comment header of the baseline file. The regeneration test writes it above the
    /// generated signature lines; the compat check writes it alone into a missing
    /// baseline file. Every line is a comment, so a header-only baseline holds no
    /// members and the check passes until members are recorded.
    /// </summary>
    public const string BaselineHeader =
        "# SGL engine contract baseline. GENERATED - do not edit by hand.\n"
        + "#\n"
        + "# One signature line per Shared.GameLogic type or member the game server engine\n"
        + "# depends on (class (a) in backend/gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md),\n"
        + "# plus the instance fields of referenced class (a) structs and the values of\n"
        + "# referenced class (a) enums. Format: GameServer.Tests/Contract/SglSignature.cs.\n"
        + "# Checked by GameServer.Tests.Contract.ContractCompatTests: a line here that is\n"
        + "# missing from the compiled Shared.GameLogic surface fails the build (removed or\n"
        + "# changed member). Members only added to Shared.GameLogic never fail it.\n"
        + "#\n"
        + "# To change the contract intentionally: change Shared.GameLogic (and, if a member\n"
        + "# changes class, Shared.GameLogic.Contract/classification.tsv), then regenerate\n"
        + "# this file and the inventory in docs/SGL-ENGINE-CONTRACT.md from\n"
        + "# backend/gameserver-dotnet with:\n"
        + "#   " + ContractGenerator.RegenCommand + "\n"
        + "# review the diff and record the change in the CHANGELOG.\n"
        + "# Lines starting with '#' and blank lines are ignored.\n";

    /// <summary>The header alone: what the compat check writes into a missing baseline file.</summary>
    public const string PlaceholderHeader = BaselineHeader;
}
