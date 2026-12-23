namespace Shared.GameLogic.Chat
{
    /// <summary>What <see cref="ChatFilter"/> does when a blocked word matches.</summary>
    public enum ChatWordAction : byte
    {
        /// <summary>Replace every character of each match with <see cref="ChatFilterRules.MaskChar"/>.</summary>
        Mask = 0,

        /// <summary>Reject the whole message.</summary>
        Reject = 1,
    }
}
