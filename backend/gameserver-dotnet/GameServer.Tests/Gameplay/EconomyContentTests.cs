using Shared.GameLogic.Content;

namespace GameServer.Tests.Gameplay;

public class EconomyContentTests
{
    [Fact]
    public void VendorPoints_AcceptFiniteCoordinates_AndResolveVendorsOnlyAtRequestTime()
    {
        var points = new[]
        {
            new VendorPoint("town_shop", "not_yet_published", 1, -2, 3),
            new VendorPoint("camp_shop", "not_yet_published", float.MinValue, 0, float.MaxValue),
            new VendorPoint(new string('p', 64), new string('v', 64), 0, 0, 0),
        };
        var errors = new List<string> { "an earlier validation error" };

        Assert.True(ContentValidation.ValidateVendorPoints(points, errors));
        Assert.Single(errors);
        Assert.True(ContentValidation.ValidateVendorPoints(Array.Empty<VendorPoint>(), errors));
    }

    [Theory]
    [InlineData("")]
    [InlineData("UpperCase")]
    [InlineData("has space")]
    [InlineData("has-dash")]
    [InlineData("has.dot")]
    [InlineData("caf\u00e9")]
    [InlineData("abcdefghijklmnopqrstuvwxyz_abcdefghijklmnopqrstuvwxyz_abcdefghijk")]
    public void VendorPoints_RejectInvalidPointAndVendorIds(string id)
    {
        var errors = new List<string>();
        Assert.False(ContentValidation.ValidateVendorPoints(new[]
        {
            new VendorPoint(id, "valid_vendor", 0, 0, 0),
            new VendorPoint("valid_point", id, 0, 0, 0),
        }, errors));

        Assert.Equal(2, errors.Count);
        Assert.Contains(errors, e => e.Contains("id must be"));
        Assert.Contains(errors, e => e.Contains("vendorId must be"));
    }

    [Fact]
    public void VendorPoints_RejectDuplicatePointIds_AndCollectEveryProblem()
    {
        var errors = new List<string> { "preexisting" };
        Assert.False(ContentValidation.ValidateVendorPoints(new[]
        {
            new VendorPoint("same", "vendor", 0, 0, 0),
            new VendorPoint("same", "BAD", float.NaN, float.PositiveInfinity, float.NegativeInfinity),
        }, errors));

        Assert.Equal(6, errors.Count);
        Assert.Equal("preexisting", errors[0]);
        Assert.All(errors.Skip(1), e => Assert.Contains("same", e));
        Assert.Contains(errors, e => e.Contains("duplicate"));
        Assert.Contains(errors, e => e.Contains("vendorId"));
        Assert.Contains(errors, e => e.Contains("x must be finite"));
        Assert.Contains(errors, e => e.Contains("y must be finite"));
        Assert.Contains(errors, e => e.Contains("z must be finite"));
    }

    public static TheoryData<int, float> NonFiniteCoordinates()
    {
        var cases = new TheoryData<int, float>();
        foreach (int axis in new[] { 0, 1, 2 })
        foreach (float value in new[] { float.NaN, float.PositiveInfinity, float.NegativeInfinity })
            cases.Add(axis, value);
        return cases;
    }

    [Theory]
    [MemberData(nameof(NonFiniteCoordinates))]
    public void VendorPoints_RejectEveryNonFiniteCoordinate(int axis, float value)
    {
        var point = new VendorPoint("point", "vendor", axis == 0 ? value : 0,
            axis == 1 ? value : 0, axis == 2 ? value : 0);
        var errors = new List<string>();

        Assert.False(ContentValidation.ValidateVendorPoints(new[] { point }, errors));
        Assert.Single(errors);
        Assert.Contains(new[] { "x", "y", "z" }[axis] + " must be finite", errors[0]);
    }

    [Fact]
    public void VendorPoints_RejectNullEntries_AndNullArguments()
    {
        var errors = new List<string>();
        Assert.False(ContentValidation.ValidateVendorPoints(new VendorPoint[] { null! }, errors));
        Assert.Single(errors);
        Assert.Contains("entry is null", errors[0]);
        Assert.Throws<ArgumentNullException>(() => ContentValidation.ValidateVendorPoints(null!, errors));
        Assert.Throws<ArgumentNullException>(() => ContentValidation.ValidateVendorPoints(Array.Empty<VendorPoint>(), null!));
    }

    [Theory]
    [InlineData(long.MinValue, 1)]
    [InlineData(-1, 1)]
    [InlineData(0, 1)]
    [InlineData(99, 1)]
    [InlineData(100, 2)]
    [InlineData(249, 2)]
    [InlineData(250, 3)]
    [InlineData(499, 3)]
    [InlineData(500, 4)]
    [InlineData(long.MaxValue, 4)]
    public void LevelCurve_CountsReachedThresholds_IncludingExactCrossings(long experience, int expected)
    {
        // Synthetic test data, not a published gameplay curve.
        var curve = new LevelCurve("experience", new long[] { 0, 100, 250, 500 });

        Assert.Equal(expected, curve.LevelFor(experience));
        Assert.Equal(expected, EconomyLevels.LevelFor(curve, experience, fallback: 17));
    }

    [Theory]
    [InlineData(-1, 1)]
    [InlineData(0, 1)]
    [InlineData(99, 1)]
    [InlineData(100, 3)]
    [InlineData(long.MaxValue, 4)]
    public void LevelCurve_CountsZeroAndEqualThresholds_AndTheMaximumExperience(long experience, int expected)
    {
        var curve = new LevelCurve("experience", new long[] { 0, 100, 100, long.MaxValue });

        Assert.Equal(expected, curve.LevelFor(experience));
    }

    [Fact]
    public void LevelCurve_EmptyThresholdsKeepLevelOne_AndNoCurvePreservesSavedLevel()
    {
        var curve = new LevelCurve("experience", Array.Empty<long>());

        Assert.Equal(1, curve.LevelFor(long.MaxValue));
        Assert.Equal(1, curve.LevelFor(long.MinValue));
        Assert.Equal(17, EconomyLevels.LevelFor(null, long.MaxValue, fallback: 17));
        Assert.Equal(3, EconomyLevels.LevelFor(null, long.MinValue, fallback: 3));
    }
}
