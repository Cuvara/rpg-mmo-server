using Shared.GameLogic.Chat;

namespace Shared.GameLogic.EngineHooks
{
    /// <summary>
    /// Client-side chat hook (ADR-37 decision 6). The authoritative chat filter is the Nakama
    /// server word list; this hook is advisory, so a client can pre-check a message before it
    /// sends it and filter what it displays. The game server engine does not call it, so it
    /// is not in the engine contract baseline. The signatures are frozen; the bodies are
    /// customer-replaceable, and the default body of each member returns or delegates
    /// one-to-one to the named SGL rule member (ADR-35).
    /// </summary>
    public static class ChatHooks
    {
        /// <summary>
        /// Hook value: the rules a caller uses when it has none of its own. The signature is
        /// frozen; the body is customer-replaceable. The default body returns
        /// <see cref="ChatFilterRules.Default"/>. A property, never a <c>const</c> or a
        /// <c>readonly</c> field, so a replaced body is not baked into compiled callers.
        /// </summary>
        public static ChatFilterRules DefaultRules => ChatFilterRules.Default;

        /// <summary>
        /// Hook: filters one chat message with the given rules. The signature is frozen; the
        /// body is customer-replaceable. The default body delegates to
        /// <see cref="ChatFilter.Filter"/>.
        /// </summary>
        /// <param name="text">The message; may be null.</param>
        /// <param name="rules">The rules to apply.</param>
        /// <param name="filtered">The text to send or show.</param>
        public static ChatFilterOutcome Filter(string? text, ChatFilterRules rules, out string filtered)
            => ChatFilter.Filter(text, rules, out filtered);

        /// <summary>
        /// Hook: filters one chat message with <see cref="DefaultRules"/>. The signature is
        /// frozen; the body is customer-replaceable. The default body calls
        /// <see cref="Filter(string?, ChatFilterRules, out string)"/> with
        /// <see cref="DefaultRules"/>.
        /// </summary>
        /// <param name="text">The message; may be null.</param>
        /// <param name="filtered">The text to send or show.</param>
        public static ChatFilterOutcome Filter(string? text, out string filtered)
            => Filter(text, DefaultRules, out filtered);
    }
}
