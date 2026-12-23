using System;

namespace Shared.GameLogic.Chat
{
    /// <summary>
    /// Pure chat filter rule: trims, caps the length, replaces control characters, and masks
    /// or rejects blocked words. Client-side and advisory (ADR-37 decision 6); the Nakama word
    /// list is authoritative. No Unity, no I/O, no state. The clean path allocates nothing.
    /// </summary>
    public static class ChatFilter
    {
        /// <summary>
        /// Filters one message. Never throws for any text. The filtered text is the same
        /// string instance for <see cref="ChatFilterOutcome.Clean"/>, a new string for
        /// <see cref="ChatFilterOutcome.Modified"/>, and <see cref="string.Empty"/> for a
        /// rejection.
        /// </summary>
        /// <param name="text">The message; may be null.</param>
        /// <param name="rules">The rules to apply.</param>
        /// <param name="filtered">The text to send or show; see the summary.</param>
        /// <exception cref="ArgumentNullException"><paramref name="rules"/> is null.</exception>
        public static ChatFilterOutcome Filter(string? text, ChatFilterRules rules, out string filtered)
        {
            if (rules == null)
            {
                throw new ArgumentNullException(nameof(rules));
            }

            if (text == null)
            {
                filtered = string.Empty;
                return ChatFilterOutcome.RejectedEmpty;
            }

            int start = 0;
            int end = text.Length;
            while (start < end && IsTrimmable(text[start]))
            {
                start++;
            }

            while (end > start && IsTrimmable(text[end - 1]))
            {
                end--;
            }

            if (start == end)
            {
                filtered = string.Empty;
                return ChatFilterOutcome.RejectedEmpty;
            }

            if (end - start > rules.MaxLength)
            {
                filtered = string.Empty;
                return ChatFilterOutcome.RejectedTooLong;
            }

            string[] words = rules.WordArray;
            bool changed = start != 0 || end != text.Length;

            // Pass 1: detect control characters and matches without allocating.
            int i = start;
            while (i < end)
            {
                if (char.IsControl(text[i]))
                {
                    changed = true;
                }

                int matched = words.Length == 0 ? 0 : MatchLength(text, i, start, end, words);
                if (matched > 0)
                {
                    if (rules.Action == ChatWordAction.Reject)
                    {
                        filtered = string.Empty;
                        return ChatFilterOutcome.RejectedBlockedWord;
                    }

                    changed = true;
                    // Control characters inside the match are masked too.
                    i += matched;
                }
                else
                {
                    i++;
                }
            }

            if (!changed)
            {
                filtered = text;
                return ChatFilterOutcome.Clean;
            }

            // Pass 2 (allocation allowed): build the modified string.
            var buffer = new char[end - start];
            for (int k = 0; k < buffer.Length; k++)
            {
                char c = text[start + k];
                buffer[k] = char.IsControl(c) ? ' ' : c;
            }

            if (words.Length != 0)
            {
                i = start;
                while (i < end)
                {
                    int matched = MatchLength(text, i, start, end, words);
                    if (matched > 0)
                    {
                        for (int k = 0; k < matched; k++)
                        {
                            buffer[i - start + k] = rules.MaskChar;
                        }

                        i += matched;
                    }
                    else
                    {
                        i++;
                    }
                }
            }

            filtered = new string(buffer);
            return ChatFilterOutcome.Modified;
        }

        /// <summary>
        /// True for <see cref="ChatFilterOutcome.RejectedEmpty"/>,
        /// <see cref="ChatFilterOutcome.RejectedTooLong"/> and
        /// <see cref="ChatFilterOutcome.RejectedBlockedWord"/>.
        /// </summary>
        /// <param name="outcome">An outcome from <see cref="Filter"/>.</param>
        public static bool IsRejected(ChatFilterOutcome outcome)
        {
            return outcome == ChatFilterOutcome.RejectedEmpty
                || outcome == ChatFilterOutcome.RejectedTooLong
                || outcome == ChatFilterOutcome.RejectedBlockedWord;
        }

        private static bool IsTrimmable(char c)
        {
            return char.IsWhiteSpace(c) || char.IsControl(c);
        }

        // A control character reads as a space; a space is never a letter or digit, so the
        // boundary tests can use the raw character.
        private static char Norm(char c)
        {
            return char.IsControl(c) ? ' ' : c;
        }

        // Length of the longest blocked word that matches at i as a whole word, or 0.
        private static int MatchLength(string text, int i, int start, int end, string[] words)
        {
            if (i != start && char.IsLetterOrDigit(text[i - 1]))
            {
                return 0;
            }

            for (int w = 0; w < words.Length; w++)
            {
                string word = words[w];
                int len = word.Length;
                if (i + len > end)
                {
                    continue;
                }

                bool equal = true;
                for (int k = 0; k < len; k++)
                {
                    if (char.ToLowerInvariant(Norm(text[i + k])) != word[k])
                    {
                        equal = false;
                        break;
                    }
                }

                if (!equal)
                {
                    continue;
                }

                if (i + len == end || !char.IsLetterOrDigit(text[i + len]))
                {
                    return len;
                }
            }

            return 0;
        }
    }
}
