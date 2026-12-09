using Shared.GameLogic.Systems;

namespace Shared.GameLogic.EngineHooks
{
    /// <summary>
    /// Engine hooks for status-effect rules. The engine calls these members; their signatures
    /// are frozen. Their bodies are customer-replaceable: the default body of each member
    /// delegates one-to-one to the named SGL rule member and adds no logic of its own.
    /// </summary>
    public static class StatusHooks
    {
        /// <summary>
        /// Engine hook: capacity of a new status set. The signature is frozen (the engine
        /// reads it); the body is customer-replaceable. The default body returns
        /// <see cref="StatusSet.DefaultCapacity"/>.
        /// </summary>
        public static int DefaultCapacity => StatusSet.DefaultCapacity;

        /// <summary>
        /// Engine hook: attack after status modifiers. The signature is frozen (the engine
        /// calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="StatusSet.EffectiveAttack(int)"/>.
        /// </summary>
        public static int EffectiveAttack(StatusSet statuses, int baseAttack) =>
            statuses.EffectiveAttack(baseAttack);

        /// <summary>
        /// Engine hook: defense after status modifiers. The signature is frozen (the engine
        /// calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="StatusSet.EffectiveDefense(int)"/>.
        /// </summary>
        public static int EffectiveDefense(StatusSet statuses, int baseDefense) =>
            statuses.EffectiveDefense(baseDefense);

        /// <summary>
        /// Engine hook: max HP after status modifiers. The signature is frozen (the engine
        /// calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="StatusSet.EffectiveMaxHp(int)"/>.
        /// </summary>
        public static int EffectiveMaxHp(StatusSet statuses, int baseMaxHp) =>
            statuses.EffectiveMaxHp(baseMaxHp);

        /// <summary>
        /// Engine hook: movement speed after status modifiers. The signature is frozen (the
        /// engine calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="StatusSet.EffectiveSpeed(float)"/>.
        /// </summary>
        public static float EffectiveSpeed(StatusSet statuses, float baseSpeed) =>
            statuses.EffectiveSpeed(baseSpeed);

        /// <summary>
        /// Engine hook: a custom stat after status modifiers. The signature is frozen (the
        /// engine calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="StatusSet.EffectiveStat(uint, int)"/>.
        /// </summary>
        public static int EffectiveStat(StatusSet statuses, uint statId, int baseValue) =>
            statuses.EffectiveStat(statId, baseValue);
    }
}
