namespace Shared.GameLogic.Content
{
    /// <summary>Progression queries shared by the server and client.</summary>
    public static class EconomyLevels
    {
        /// <summary>Derives the level, or keeps the saved level when no curve is published.</summary>
        public static int LevelFor(LevelCurve? curve, long experience, int fallback) =>
            curve == null ? fallback : curve.LevelFor(experience);
    }
}
