using GameServer.Content;
using Shared.GameLogic;

namespace GameServer.Tests.Identity;

public class EngineContractTests
{
    [Fact]
    public void VersionMatchesTemplateFile()
    {
        string path = Path.Combine(FindRepositoryRoot(), "tools", "sgl-template", "engine-contract-version");
        string expected = File.ReadLines(path)
            .First(line => !string.IsNullOrWhiteSpace(line) && !line.TrimStart().StartsWith("#", StringComparison.Ordinal))
            .Trim();

        Assert.Equal(expected, EngineContract.Version);
    }

    [Fact]
    public void InTreeSglContractIsCompatible()
    {
        Assert.True(EngineContract.IsCompatible(SglIdentity.EngineContract));
    }

    [Theory]
    [InlineData("0.4", true)]
    [InlineData("0.3", true)]
    [InlineData("0.2", true)]
    [InlineData("0.1", true)]
    [InlineData("0.5", false)]
    [InlineData("1.0", false)]
    [InlineData("x", false)]
    [InlineData("0", false)]
    [InlineData(".2", false)]
    [InlineData("0.", false)]
    [InlineData("0.2.0", false)]
    [InlineData("-0.2", false)]
    [InlineData("0.-1", false)]
    [InlineData("+0.2", false)]
    [InlineData(" 0.2", false)]
    [InlineData("0.2 ", false)]
    [InlineData("0.2147483648", false)]
    [InlineData("2147483648.0", false)]
    [InlineData("", false)]
    [InlineData(null, false)]
    public void CompatibilityUsesMajorAndOwnerMinorRule(string? sglContract, bool expected)
    {
        Assert.Equal(expected, EngineContract.IsCompatible(sglContract));
    }

    private static string FindRepositoryRoot()
    {
        var directory = new DirectoryInfo(AppContext.BaseDirectory);
        while (directory != null)
        {
            if (File.Exists(Path.Combine(directory.FullName, "tools", "sgl-template", "engine-contract-version")))
                return directory.FullName;
            directory = directory.Parent;
        }

        throw new DirectoryNotFoundException("Repository root not found above " + AppContext.BaseDirectory);
    }
}
