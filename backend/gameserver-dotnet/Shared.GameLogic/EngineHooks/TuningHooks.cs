using Shared.GameLogic.Components;

namespace Shared.GameLogic.EngineHooks
{
    /// <summary>
    /// Engine hooks for tuning values. The engine reads these members; their signatures are
    /// frozen. Their bodies are customer-replaceable: the default body of each member
    /// returns or delegates one-to-one to the named SGL rule member. Values are properties,
    /// never <c>const</c>, so a replaced body is not baked into compiled callers.
    /// </summary>
    public static class TuningHooks
    {
        /// <summary>
        /// Engine hook: maximum basic-attack range in world units. The signature is frozen
        /// (the engine reads it); the body is customer-replaceable. The default body returns
        /// <see cref="GameConstants.AttackRange"/>.
        /// </summary>
        public static float AttackRange => GameConstants.AttackRange;

        /// <summary>
        /// Engine hook: squared length below which a movement input counts as no input. The
        /// signature is frozen (the engine reads it); the body is customer-replaceable. The
        /// default body returns <see cref="GameConstants.InputDeadzoneSq"/>.
        /// </summary>
        public static float InputDeadzoneSq => GameConstants.InputDeadzoneSq;

        /// <summary>
        /// Engine hook: basic-attack cooldown in ticks at a tick rate. The signature is frozen
        /// (the engine calls it); the body is customer-replaceable. The default body delegates
        /// to <see cref="GameConstants.AttackCooldownTicks(int)"/>.
        /// </summary>
        public static int AttackCooldownTicks(int tickRate) =>
            GameConstants.AttackCooldownTicks(tickRate);

        /// <summary>
        /// Engine hook: most movement ticks a client may bank at a tick rate. The signature is
        /// frozen (the engine calls it); the body is customer-replaceable. The default body
        /// delegates to <see cref="GameConstants.MaxBankedMovementTicks(int)"/>.
        /// </summary>
        public static int MaxBankedMovementTicks(int tickRate) =>
            GameConstants.MaxBankedMovementTicks(tickRate);
    }
}
