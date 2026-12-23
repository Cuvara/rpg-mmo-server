using System.Collections.Generic;
using Shared.GameLogic.Chat;
using Shared.GameLogic.EngineHooks;
using Xunit;

namespace GameServer.Tests.Chat;

public sealed class ChatHooksTests
{
    [Fact]
    public void DefaultRulesIsChatFilterDefault()
    {
        Assert.Same(ChatFilterRules.Default, ChatHooks.DefaultRules);
    }

    [Theory]
    [MemberData(nameof(Cases))]
    public void HookOverloadsMatchChatFilter(string? text, ChatFilterRules rules)
    {
        var expectedOutcome = ChatFilter.Filter(text, rules, out string expectedText);
        var actualOutcome = ChatHooks.Filter(text, rules, out string actualText);
        Assert.Equal(expectedOutcome, actualOutcome);
        Assert.Equal(expectedText, actualText);

        expectedOutcome = ChatFilter.Filter(text, ChatFilterRules.Default, out expectedText);
        actualOutcome = ChatHooks.Filter(text, out actualText);
        Assert.Equal(expectedOutcome, actualOutcome);
        Assert.Equal(expectedText, actualText);
    }

    public static IEnumerable<object?[]> Cases()
    {
        yield return new object[] { "hello", ChatFilterRules.Default };
        yield return new object[] { "  hello\nworld ", ChatFilterRules.Default };
        yield return new object[] { "bad", new ChatFilterRules(new[] { "bad" }) };
        yield return new object?[] { null, ChatFilterRules.Default };
        yield return new object[] { "  ", ChatFilterRules.Default };
        yield return new object[] { "too long", new ChatFilterRules(null, maxLength: 3) };
        yield return new object[] { new string('x', 201), ChatFilterRules.Default };
        yield return new object[] { "BAD", new ChatFilterRules(new[] { "bad" }, action: ChatWordAction.Reject) };
        yield return new object[] { "ÜBEL", new ChatFilterRules(new[] { "übel" }, maskChar: '#') };
    }
}
