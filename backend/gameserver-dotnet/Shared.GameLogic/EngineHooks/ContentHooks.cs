using System.Collections.Generic;
using Shared.GameLogic.Content;
using Shared.GameLogic.World;

namespace Shared.GameLogic.EngineHooks
{
    /// <summary>
    /// Engine hooks for content rules. The engine calls these members; their signatures are
    /// frozen. Their bodies are customer-replaceable: the default body of each member
    /// delegates one-to-one to the named SGL rule member and adds no logic of its own.
    /// </summary>
    public static class ContentHooks
    {
        /// <summary>
        /// Engine hook: whether a string is a valid content id. The signature is frozen (the
        /// engine calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="ContentValidation.IsValidId(string)"/>.
        /// </summary>
        public static bool IsValidId(string id) => ContentValidation.IsValidId(id);

        /// <summary>
        /// Engine hook: validates a content set and appends every error. The signature is
        /// frozen (the engine calls it); the body is customer-replaceable. The default body
        /// delegates to <see cref="ContentValidation.Validate(ContentDatabase, List{string})"/>.
        /// </summary>
        public static bool Validate(ContentDatabase database, List<string> errors) =>
            ContentValidation.Validate(database, errors);

        /// <summary>
        /// Engine hook: validates an economy catalog and appends every error. The signature is
        /// frozen (the engine calls it); the body is customer-replaceable. The default body
        /// delegates to <see cref="ContentValidation.ValidateCatalog(EconomyCatalog, List{string})"/>.
        /// </summary>
        public static bool ValidateCatalog(EconomyCatalog catalog, List<string> errors) =>
            ContentValidation.ValidateCatalog(catalog, errors);

        /// <summary>
        /// Engine hook: validates map vendor points and appends every error. The signature is
        /// frozen (the engine calls it); the body is customer-replaceable. The default body
        /// delegates to
        /// <see cref="ContentValidation.ValidateVendorPoints(IReadOnlyList{VendorPoint}, List{string})"/>.
        /// </summary>
        public static bool ValidateVendorPoints(IReadOnlyList<VendorPoint> points, List<string> errors) =>
            ContentValidation.ValidateVendorPoints(points, errors);

        /// <summary>
        /// Engine hook: level for an experience total. The signature is frozen (the engine
        /// calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="EconomyLevels.LevelFor(LevelCurve, long, int)"/>.
        /// </summary>
        public static int LevelFor(LevelCurve? curve, long experience, int fallback) =>
            EconomyLevels.LevelFor(curve, experience, fallback);

        /// <summary>
        /// Engine hook: validates a map's geometry and appends every error. The signature is
        /// frozen (the engine calls it); the body is customer-replaceable. The default body
        /// delegates to <see cref="MapGeometryValidation.Validate(string, MapGeometry, List{string})"/>.
        /// </summary>
        public static bool ValidateMapGeometry(string mapId, MapGeometry geometry, List<string> errors) =>
            MapGeometryValidation.Validate(mapId, geometry, errors);
    }
}
