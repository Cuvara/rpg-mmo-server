using Xunit;

namespace Shared.GameLogic.Tests.Generator;

/// <summary>
/// Keeps regeneration opt-in. A normal replay test run reports this test as skipped
/// and therefore cannot rewrite the package fixtures by accident.
/// </summary>
public sealed class RegenFactAttribute : FactAttribute
{
    public RegenFactAttribute()
    {
        if (Environment.GetEnvironmentVariable("SGL_GOLDEN_REGEN") != "1")
            Skip = "Set SGL_GOLDEN_REGEN=1 to rewrite the golden vectors from the current implementation.";
    }
}
