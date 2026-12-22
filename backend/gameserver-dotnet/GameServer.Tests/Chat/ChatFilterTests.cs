using System;
using System.Collections.Generic;
using Shared.GameLogic.Chat;
using Xunit;

namespace GameServer.Tests.Chat;

public sealed class ChatFilterTests
{
    private static ChatFilterOutcome Filter(string? text, ChatFilterRules rules, out string filtered) =>
        ChatFilter.Filter(text, rules, out filtered);

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public void Clean_ReturnsSameInstance_AndAllocatesNothingAfterWarmup(bool hasBlockedWords)
    {
        var text = new string("hello world".ToCharArray());
        var rules = hasBlockedWords ? new ChatFilterRules(new[] { "bad", "übel" }) : ChatFilterRules.Default;
        Assert.Equal(ChatFilterOutcome.Clean, Filter(text, rules, out string first));
        Assert.Same(text, first);
        for (var i = 0; i < 100; i++) Filter(text, rules, out _);

        bool allClean = true;
        bool allSame = true;
        long before = GC.GetAllocatedBytesForCurrentThread();
        for (var i = 0; i < 1000; i++)
        {
            allClean &= Filter(text, rules, out string result) == ChatFilterOutcome.Clean;
            allSame &= ReferenceEquals(text, result);
        }
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;
        Assert.Equal(0L, allocated);
        Assert.True(allClean);
        Assert.True(allSame);
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("   \t\n")]
    [InlineData("\0\n\t")]
    [InlineData("\u2003\u00a0")]
    public void EmptyInputsAreRejected(string? text)
    {
        Assert.Equal(ChatFilterOutcome.RejectedEmpty, Filter(text, ChatFilterRules.Default, out string filtered));
        Assert.Equal(string.Empty, filtered);
    }

    [Fact]
    public void LengthCap_IsAfterTrimming_AndExactLengthPasses()
    {
        var rules = new ChatFilterRules(null, maxLength: 3);
        Assert.Equal(ChatFilterOutcome.Clean, Filter("abc", rules, out string unchanged));
        Assert.Equal("abc", unchanged);
        Assert.Equal(ChatFilterOutcome.Modified, Filter("  abc  ", rules, out string exact));
        Assert.Equal("abc", exact);
        Assert.Equal(ChatFilterOutcome.RejectedTooLong, Filter("  abcd  ", rules, out string tooLong));
        Assert.Equal(string.Empty, tooLong);
        Assert.Equal(ChatFilterOutcome.RejectedTooLong, Filter("abcd", rules, out tooLong));
        Assert.Equal(string.Empty, tooLong);
    }

    [Fact]
    public void DefaultLengthCapIs200Utf16CodeUnits()
    {
        Assert.Equal(200, ChatFilterRules.DefaultMaxLength);
        const string surrogatePair = "\ud83d\ude00";
        string exact = new string('a', 198) + surrogatePair;
        Assert.Equal(ChatFilterOutcome.Clean, Filter(exact, ChatFilterRules.Default, out string filtered));
        Assert.Same(exact, filtered);
        Assert.Equal(ChatFilterOutcome.RejectedTooLong, Filter(exact + "a", ChatFilterRules.Default, out filtered));
        Assert.Equal(string.Empty, filtered);
    }

    [Theory]
    [InlineData("  hello  ", "hello")]
    [InlineData("\0hello\u0001", "hello")]
    [InlineData("hello\nworld\t!", "hello world !")]
    [InlineData("hello\0world", "hello world")]
    public void TrimAndInnerControlsProduceModifiedText(string text, string expected)
    {
        Assert.Equal(ChatFilterOutcome.Modified, Filter(text, ChatFilterRules.Default, out string filtered));
        Assert.Equal(expected, filtered);
        Assert.NotSame(text, filtered);
    }

    [Theory]
    [InlineData("darn", "****")]
    [InlineData("darn darn", "**** ****")]
    [InlineData("well darn, very darn!", "well ****, very ****!")]
    [InlineData("darn word", "*********")]
    [InlineData("darn\tword", "*********")]
    public void BlockedWordsAreMaskedIncludingPhrasesAndEveryMatch(string text, string expected)
    {
        var rules = new ChatFilterRules(new[] { "darn", "darn word" });
        Assert.Equal(ChatFilterOutcome.Modified, Filter(text, rules, out string filtered));
        Assert.Equal(expected, filtered);
    }

    [Fact]
    public void RuleWordWithControlCharacterMatchesTextNormalisedToSpace()
    {
        var rules = new ChatFilterRules(new[] { "bad\tword" });
        Assert.Equal(ChatFilterOutcome.Modified, Filter("bad word", rules, out string filtered));
        Assert.Equal("********", filtered);
    }

    [Fact]
    public void CustomMaskCharacterIsUsed()
    {
        var rules = new ChatFilterRules(new[] { "bad" }, maskChar: '#');
        Assert.Equal(ChatFilterOutcome.Modified, Filter("bad", rules, out string filtered));
        Assert.Equal("###", filtered);
    }

    [Fact]
    public void RejectActionReturnsRejectedBlockedWordAndEmptyText()
    {
        var rules = new ChatFilterRules(new[] { "bad" }, action: ChatWordAction.Reject);
        Assert.Equal(ChatFilterOutcome.RejectedBlockedWord, Filter("a bad day", rules, out string filtered));
        Assert.Equal(string.Empty, filtered);
    }

    [Theory]
    [InlineData("class", ChatFilterOutcome.Clean, "class")]
    [InlineData("ass", ChatFilterOutcome.Modified, "***")]
    [InlineData("ass!", ChatFilterOutcome.Modified, "***!")]
    [InlineData("ass2", ChatFilterOutcome.Clean, "ass2")]
    [InlineData("2ass", ChatFilterOutcome.Clean, "2ass")]
    [InlineData("assé", ChatFilterOutcome.Clean, "assé")]
    [InlineData("éass", ChatFilterOutcome.Clean, "éass")]
    [InlineData("ass_ass", ChatFilterOutcome.Modified, "***_***")]
    [InlineData("x-ass.y", ChatFilterOutcome.Modified, "x-***.y")]
    public void BlockedWordsUseWholeWordBoundaries(string text, ChatFilterOutcome outcome, string expected)
    {
        var rules = new ChatFilterRules(new[] { "ass" });
        Assert.Equal(outcome, Filter(text, rules, out string filtered));
        Assert.Equal(expected, filtered);
    }

    [Fact]
    public void LongestWordMatchWins()
    {
        var rules = new ChatFilterRules(new[] { "bad", "bad word" });
        Assert.Equal(ChatFilterOutcome.Modified, Filter("bad word", rules, out string filtered));
        Assert.Equal("********", filtered);
    }

    [Theory]
    [InlineData("ÜBEL", "****")]
    [InlineData("ПЛОХО", "*****")]
    [InlineData("BaD", "***")]
    public void MatchingUsesUnicodeInvariantCaseFolding(string text, string expected)
    {
        var rules = new ChatFilterRules(new[] { "übel", "плохо", "bad" });
        Assert.Equal(ChatFilterOutcome.Modified, Filter(text, rules, out string filtered));
        Assert.Equal(expected, filtered);
    }

    [Fact]
    public void RulesNormaliseSortDeduplicateAndCopyInput()
    {
        var source = new List<string> { " bad ", "BAD", "long word", "x", "", " \t ", "zoo", " ant ", "ÜBEL", "übel" };
        var rules = new ChatFilterRules(source);
        source[0] = "changed";
        source.Add("later");
        Assert.Equal(new[] { "long word", "übel", "ant", "bad", "zoo", "x" }, rules.BlockedWords);
    }

    [Theory]
    [InlineData(0)]
    [InlineData(-1)]
    public void InvalidMaxLengthThrows(int maxLength)
    {
        Assert.Throws<ArgumentOutOfRangeException>(() => new ChatFilterRules(null, maxLength: maxLength));
    }

    [Theory]
    [InlineData(' ')]
    [InlineData('\t')]
    [InlineData('\n')]
    [InlineData('\0')]
    [InlineData('\u00a0')]
    public void WhitespaceOrControlMaskThrows(char maskChar)
    {
        Assert.Throws<ArgumentException>(() => new ChatFilterRules(null, maskChar: maskChar));
    }

    [Fact]
    public void NullRulesThrowEvenWhenTextIsNull()
    {
        Assert.Throws<ArgumentNullException>(() => ChatFilter.Filter("x", null!, out _));
        Assert.Throws<ArgumentNullException>(() => ChatFilter.Filter(null, null!, out _));
    }

    [Fact]
    public void NullWordListUsesDefaultsAndHasNoBlockedWords()
    {
        var rules = new ChatFilterRules(null);
        Assert.Empty(rules.BlockedWords);
        Assert.Equal(200, rules.MaxLength);
        Assert.Equal('*', rules.MaskChar);
        Assert.Equal(ChatWordAction.Mask, rules.Action);
    }

    [Fact]
    public void DefaultRulesAndRejectionTruthTableAreStable()
    {
        Assert.Equal(ChatFilterRules.DefaultMaxLength, ChatFilterRules.Default.MaxLength);
        Assert.Equal(ChatWordAction.Mask, ChatFilterRules.Default.Action);
        Assert.Equal(ChatFilterRules.DefaultMaskChar, ChatFilterRules.Default.MaskChar);
        Assert.Empty(ChatFilterRules.Default.BlockedWords);
    }

    [Theory]
    [InlineData(ChatFilterOutcome.Clean, false)]
    [InlineData(ChatFilterOutcome.Modified, false)]
    [InlineData(ChatFilterOutcome.RejectedEmpty, true)]
    [InlineData(ChatFilterOutcome.RejectedTooLong, true)]
    [InlineData(ChatFilterOutcome.RejectedBlockedWord, true)]
    public void IsRejectedMatchesOutcome(ChatFilterOutcome outcome, bool expected)
    {
        Assert.Equal(expected, ChatFilter.IsRejected(outcome));
    }
}
