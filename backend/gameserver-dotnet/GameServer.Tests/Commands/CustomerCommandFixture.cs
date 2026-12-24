using GameServer.Commands;
using Shared.GameLogic.Gameplay;

namespace GameServer.Tests.Commands;

/// <summary>
/// A test-only <see cref="ICustomerCommandHooks"/> that registers a few sample customer commands
/// (ADR-36), and a helper that installs it on a <see cref="V3ServerHarness"/>'s router.
/// </summary>
/// <remarks>
/// Opcodes: 1000 echo, 1001 counter, 1002 own rate class, 1003 misbehaving reply, 1004 custom
/// failure code, 1005 throws. Customer push 2000 carries the echoed payload.
/// </remarks>
internal sealed class CustomerCommandFixture : ICustomerCommandHooks
{
    /// <summary>Echo: response = payload, plus one push 2000 carrying the payload.</summary>
    public const uint Echo = 1000;

    /// <summary>Counter: increments a little-endian int in <c>SessionState</c> and returns it (4 bytes, little-endian).</summary>
    public const uint Counter = 1001;

    /// <summary>Own rate class 1: burst 1, refill 1 per minute. Answers an empty response.</summary>
    public const uint Slow = 1002;

    /// <summary>Marks the state, then sets <c>ResponseLength</c> beyond the response buffer.</summary>
    public const uint Misbehaving = 1003;

    /// <summary>Marks the state, then answers <c>Fail("my_custom_code")</c>.</summary>
    public const uint CustomFailure = 1004;

    /// <summary>Marks the state, then throws.</summary>
    public const uint Throws = 1005;

    /// <summary>The push opcode the echo command sends.</summary>
    public const uint EchoPush = 2000;

    /// <summary>The error code of <see cref="CustomFailure"/>.</summary>
    public const string CustomErrorCode = "my_custom_code";

    /// <summary>The first <c>SessionState</c> byte that the failing commands write before they fail.</summary>
    public const byte DirtyMark = 0xFF;

    private const int SlowClass = 1;

    private int _handleCalls;

    /// <summary>How many times <see cref="Handle"/> ran.</summary>
    public int HandleCalls => Volatile.Read(ref _handleCalls);

    /// <summary>Installs a new fixture on the harness's router and returns it.</summary>
    public static CustomerCommandFixture InstallOn(V3ServerHarness harness)
    {
        var hooks = new CustomerCommandFixture();
        harness.Server.CommandRouter.UseCustomerHooks(hooks);
        return hooks;
    }

    /// <inheritdoc />
    public bool IsRegistered(uint opcode) => opcode >= Echo && opcode <= Throws;

    /// <inheritdoc />
    public int RateClass(uint opcode) => opcode == Slow ? SlowClass : 0;

    /// <inheritdoc />
    public void RateLimit(int rateClass, out int burst, out int refillPerMinute)
    {
        if (rateClass == SlowClass)
        {
            burst = 1;
            refillPerMinute = 1;
            return;
        }

        burst = 5;
        refillPerMinute = 120;
    }

    /// <inheritdoc />
    public CommandOutcome Handle(uint opcode, ReadOnlySpan<byte> payload, in CommandContext context, ref CommandReply reply)
    {
        Interlocked.Increment(ref _handleCalls);
        switch (opcode)
        {
            case Echo:
                payload.CopyTo(reply.Response);
                reply.ResponseLength = payload.Length;
                reply.TryAddPush(EchoPush, payload);
                return CommandOutcome.Ok;

            case Counter:
            {
                Span<byte> state = context.SessionState;
                int value = state[0] | (state[1] << 8) | (state[2] << 16) | (state[3] << 24);
                value++;
                state[0] = (byte)value;
                state[1] = (byte)(value >> 8);
                state[2] = (byte)(value >> 16);
                state[3] = (byte)(value >> 24);
                Span<byte> response = reply.Response;
                response[0] = (byte)value;
                response[1] = (byte)(value >> 8);
                response[2] = (byte)(value >> 16);
                response[3] = (byte)(value >> 24);
                reply.ResponseLength = 4;
                return CommandOutcome.Ok;
            }

            case Slow:
                return CommandOutcome.Ok;

            case Misbehaving:
                context.SessionState[0] = DirtyMark;
                reply.ResponseLength = reply.Response.Length + 1;
                return CommandOutcome.Ok;

            case CustomFailure:
                context.SessionState[0] = DirtyMark;
                return CommandOutcome.Fail(CustomErrorCode);

            case Throws:
                context.SessionState[0] = DirtyMark;
                throw new InvalidOperationException("sample customer handler failure");

            default:
                return CommandOutcome.Fail(GameplayErrors.UnknownOpcode);
        }
    }
}
