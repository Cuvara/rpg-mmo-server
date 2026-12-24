using System;
using Shared.GameLogic.Gameplay;

namespace Shared.GameLogic.EngineHooks
{
    /// <summary>
    /// Engine hooks for customer commands (ADR-36). The engine calls these members; their
    /// signatures are frozen. Their bodies are customer-replaceable: a customer edits them to
    /// register a command in the customer request range
    /// (<see cref="GameplayOpcodes.FirstCustomerRequest"/> to <see cref="GameplayOpcodes.LastCustomerRequest"/>)
    /// without an engine change. The default bodies register no command and answer
    /// <see cref="GameplayErrors.UnknownOpcode"/>. None of them allocates.
    /// </summary>
    public static class CommandHooks
    {
        /// <summary>
        /// Engine hook: whether this SGL handles customer request <paramref name="opcode"/>
        /// (1000-1999). The engine calls it once per customer opcode at boot and keeps the
        /// answers in a table. The signature is frozen (the engine calls it); the body is
        /// customer-replaceable. The default body registers no customer command.
        /// </summary>
        public static bool IsRegistered(uint opcode) => false;

        /// <summary>
        /// Engine hook: rate class 0-7 of a registered opcode. The engine reads it once per
        /// registered opcode at boot. The signature is frozen (the engine calls it); the body is
        /// customer-replaceable. The default body returns class 0.
        /// </summary>
        public static int RateClass(uint opcode) => 0;

        /// <summary>
        /// Engine hook: the limit of one rate class, a burst size and a refill in tokens per
        /// minute. The engine clamps both values. The signature is frozen (the engine calls it);
        /// the body is customer-replaceable. The default body gives burst 5 and refill 120 per minute.
        /// </summary>
        public static void RateLimit(int rateClass, out int burst, out int refillPerMinute)
        {
            burst = 5;
            refillPerMinute = 120;
        }

        /// <summary>
        /// Engine hook: runs one admitted customer request. Synchronous. It writes only into
        /// <see cref="CommandContext.SessionState"/> and <paramref name="reply"/>. The engine
        /// checks every value it reads back from the outcome and the reply before it sends
        /// anything. The signature is frozen (the engine calls it); the body is
        /// customer-replaceable. The default body answers <see cref="GameplayErrors.UnknownOpcode"/>.
        /// </summary>
        public static CommandOutcome Handle(
            uint opcode, ReadOnlySpan<byte> payload, in CommandContext context, ref CommandReply reply) =>
            CommandOutcome.Fail(GameplayErrors.UnknownOpcode);
    }
}
