namespace Shared.GameLogic.Chat
{
    /// <summary>
    /// Result of <see cref="ChatFilter.Filter"/>. The values <see cref="RejectedEmpty"/>,
    /// <see cref="RejectedTooLong"/> and <see cref="RejectedBlockedWord"/> mean the message
    /// must not be sent or shown; see <see cref="ChatFilter.IsRejected"/>.
    /// </summary>
    public enum ChatFilterOutcome : byte
    {
        /// <summary>The text passed unchanged. The filtered text is the same string instance.</summary>
        Clean = 0,

        /// <summary>
        /// The text is accepted but the filtered text is a new string: it was trimmed, control
        /// characters were replaced and/or blocked words were masked.
        /// </summary>
        Modified = 1,

        /// <summary>The text is null, empty, or only white space and control characters.</summary>
        RejectedEmpty = 2,

        /// <summary>The trimmed text is longer than <see cref="ChatFilterRules.MaxLength"/>.</summary>
        RejectedTooLong = 3,

        /// <summary>A blocked word matched and the rules action is <see cref="ChatWordAction.Reject"/>.</summary>
        RejectedBlockedWord = 4,
    }
}
