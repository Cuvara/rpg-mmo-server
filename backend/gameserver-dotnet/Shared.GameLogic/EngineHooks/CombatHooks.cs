using Shared.GameLogic.Components;
using Shared.GameLogic.Content;
using Shared.GameLogic.Systems;

namespace Shared.GameLogic.EngineHooks
{
    /// <summary>
    /// Engine hooks for combat rules. The engine calls these members; their signatures are
    /// frozen. Their bodies are customer-replaceable: the default body of each member
    /// delegates one-to-one to the named SGL rule member and adds no logic of its own.
    /// </summary>
    public static class CombatHooks
    {
        /// <summary>
        /// Engine hook: damage of a basic attack. The signature is frozen (the engine calls
        /// it); the body is customer-replaceable. The default body delegates to
        /// <see cref="CombatLogic.CalculateDamage(in EntityState, in EntityState)"/>.
        /// </summary>
        public static int CalculateDamage(in EntityState attacker, in EntityState defender) =>
            CombatLogic.CalculateDamage(in attacker, in defender);

        /// <summary>
        /// Engine hook: damage of an ability effect. The signature is frozen (the engine calls
        /// it); the body is customer-replaceable. The default body delegates to
        /// <see cref="AbilityLogic.CalculateEffectDamage(in EntityState, in EffectSpec, in EntityState)"/>.
        /// </summary>
        public static int CalculateEffectDamage(in EntityState caster, in EffectSpec effect, in EntityState target) =>
            AbilityLogic.CalculateEffectDamage(in caster, in effect, in target);

        /// <summary>
        /// Engine hook: heal amount of an ability effect. The signature is frozen (the engine
        /// calls it); the body is customer-replaceable. The default body delegates to
        /// <see cref="AbilityLogic.CalculateEffectHeal(in EffectSpec, in EntityState)"/>.
        /// </summary>
        public static int CalculateEffectHeal(in EffectSpec effect, in EntityState target) =>
            AbilityLogic.CalculateEffectHeal(in effect, in target);

        /// <summary>
        /// Engine hook: clamps a heal to what the target can receive. The signature is frozen
        /// (the engine calls it); the body is customer-replaceable. The default body delegates
        /// to <see cref="AbilityLogic.ClampHeal(int, in EntityState)"/>.
        /// </summary>
        public static int ClampHeal(int amount, in EntityState target) =>
            AbilityLogic.ClampHeal(amount, in target);

        /// <summary>
        /// Engine hook: clamps a lag-compensation rewind request to the allowed window. The
        /// signature is frozen (the engine calls it); the body is customer-replaceable. The
        /// default body delegates to
        /// <see cref="HitboxHistory.ClampRewind(ulong, ulong, float, int, int, out ulong, out float)"/>.
        /// </summary>
        public static void ClampRewind(
            ulong currentTick, ulong renderTick, float renderAlpha, int tickRate, int maxRewindMs,
            out ulong tick, out float alpha) =>
            HitboxHistory.ClampRewind(
                currentTick, renderTick, renderAlpha, tickRate, maxRewindMs, out tick, out alpha);

        /// <summary>
        /// Engine hook: longest lag-compensation rewind in milliseconds. The signature is
        /// frozen (the engine reads it); the body is customer-replaceable. The default body
        /// returns <see cref="HitboxHistory.MaxRewindMs"/>.
        /// </summary>
        public static int MaxRewindMs => HitboxHistory.MaxRewindMs;
    }
}
