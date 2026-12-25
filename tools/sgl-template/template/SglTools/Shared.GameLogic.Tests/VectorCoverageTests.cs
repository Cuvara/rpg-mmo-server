namespace Shared.GameLogic.Tests;

/// <summary>
/// Guards against a vector file that nothing replays. If the engine ships a new file in
/// the SGL package's <c>GoldenVectors/</c> and this project has no replay for it, the
/// conformance gate would silently cover less than it claims. Fails until a replay is
/// added (engine updates arrive with the matching test update). A new vector file needs a
/// replay here and, if it is generated, a builder in <c>Generator/</c>.
/// </summary>
public class VectorCoverageTests
{
    private static readonly string[] Replayed =
    {
        "aoi.json",
        "combat.json",
        "command_opcodes.json",
        "custom_fields.json",
        "hitbox_rewind.json",
        "motor3d.json",
        "movement.json",
        "projectile.json",
        "snapshot_merger.json",
        "validation.json",
        "vec2.json",
    };

    [Fact]
    public void EveryShippedVectorFileHasAReplay()
    {
        string[] shipped = System.IO.Directory.GetFiles(GoldenVectors.Directory, "*.json")
            .Select(p => Path.GetFileName(p))
            .OrderBy(n => n, StringComparer.Ordinal)
            .ToArray();

        Assert.Equal(Replayed, shipped);
    }
}
