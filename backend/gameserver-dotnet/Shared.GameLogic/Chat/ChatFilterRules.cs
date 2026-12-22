using System;
using System.Collections.Generic;
using System.Collections.ObjectModel;

namespace Shared.GameLogic.Chat
{
    /// <summary>
    /// Immutable rule set for <see cref="ChatFilter"/>: maximum length, blocked words, what to
    /// do on a match, and the mask character. Build one once and reuse it; construction
    /// allocates, filtering with it does not.
    /// </summary>
    public sealed class ChatFilterRules
    {
        /// <summary>Default maximum message length in UTF-16 code units, after trimming.</summary>
        public const int DefaultMaxLength = 200;

        /// <summary>Default character that replaces each character of a masked word.</summary>
        public const char DefaultMaskChar = '*';

        private readonly string[] _words;

        /// <summary>
        /// Creates a rule set. Each blocked word is trimmed (<see cref="char.IsWhiteSpace(char)"/>)
        /// and folded char by char with <see cref="char.ToLowerInvariant(char)"/>; control
        /// characters (for example a tab) become a space, so a phrase written with a tab still
        /// matches text normalised to a space; null, empty and duplicate entries (after
        /// folding) are dropped. Words are stored sorted by length
        /// descending, then ordinal, so the longest match wins. The input list is copied.
        /// </summary>
        /// <param name="blockedWords">Blocked words or phrases; null means none.</param>
        /// <param name="maxLength">Maximum trimmed length in UTF-16 code units; at least 1.</param>
        /// <param name="action">What to do when a blocked word matches.</param>
        /// <param name="maskChar">Mask character; not white space and not a control character.</param>
        /// <exception cref="ArgumentOutOfRangeException"><paramref name="maxLength"/> is less than 1.</exception>
        /// <exception cref="ArgumentException"><paramref name="maskChar"/> is white space or a control character.</exception>
        public ChatFilterRules(
            IReadOnlyList<string>? blockedWords,
            int maxLength = DefaultMaxLength,
            ChatWordAction action = ChatWordAction.Mask,
            char maskChar = DefaultMaskChar)
        {
            if (maxLength < 1)
            {
                throw new ArgumentOutOfRangeException(nameof(maxLength), maxLength, "maxLength must be at least 1.");
            }

            if (char.IsWhiteSpace(maskChar) || char.IsControl(maskChar))
            {
                throw new ArgumentException("maskChar must not be white space or a control character.", nameof(maskChar));
            }

            MaxLength = maxLength;
            Action = action;
            MaskChar = maskChar;

            var folded = new List<string>();
            if (blockedWords != null)
            {
                var seen = new HashSet<string>(StringComparer.Ordinal);
                for (int i = 0; i < blockedWords.Count; i++)
                {
                    string? raw = blockedWords[i];
                    if (raw == null)
                    {
                        continue;
                    }

                    string word = Fold(raw);
                    if (word.Length > 0 && seen.Add(word))
                    {
                        folded.Add(word);
                    }
                }
            }

            _words = folded.ToArray();
            Array.Sort(_words, CompareWords);
            BlockedWords = new ReadOnlyCollection<string>(_words);
        }

        /// <summary>Maximum trimmed message length in UTF-16 code units.</summary>
        public int MaxLength { get; }

        /// <summary>What happens when a blocked word matches.</summary>
        public ChatWordAction Action { get; }

        /// <summary>Character that replaces each character of a masked word.</summary>
        public char MaskChar { get; }

        /// <summary>The blocked words, folded to lower case, longest first then ordinal.</summary>
        public IReadOnlyList<string> BlockedWords { get; }

        /// <summary>
        /// Rules with no blocked words, <see cref="DefaultMaxLength"/>, <see cref="ChatWordAction.Mask"/>
        /// and <see cref="DefaultMaskChar"/>. One shared instance.
        /// </summary>
        public static ChatFilterRules Default { get; } = new ChatFilterRules(null);

        internal string[] WordArray => _words;

        private static int CompareWords(string a, string b)
        {
            int byLength = b.Length.CompareTo(a.Length);
            return byLength != 0 ? byLength : string.CompareOrdinal(a, b);
        }

        private static string Fold(string raw)
        {
            int start = 0;
            int end = raw.Length;
            while (start < end && char.IsWhiteSpace(raw[start]))
            {
                start++;
            }

            while (end > start && char.IsWhiteSpace(raw[end - 1]))
            {
                end--;
            }

            if (start == end)
            {
                return string.Empty;
            }

            var buffer = new char[end - start];
            for (int i = 0; i < buffer.Length; i++)
            {
                char c = raw[start + i];

                // Text is normalised so control characters become a space; do the same to the
                // rule word, otherwise a phrase written with a tab could never match.
                buffer[i] = char.IsControl(c) ? ' ' : char.ToLowerInvariant(c);
            }

            return new string(buffer);
        }
    }
}
