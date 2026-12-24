#if CUSTOMER_COMMAND_TEST_HOOK
using System.Buffers.Binary;
using Shared.GameLogic.Gameplay;

namespace GameServer.Commands.TestHook;

/// <summary>
/// A registered customer command set for tests only (plan s15 cmd-roundtrip, ADR-36). It proves that
/// a registered handler runs end to end: the request reaches the handler, the response and the push
/// come back, and a failed handler leaves the session state untouched.
/// </summary>
/// <remarks>
/// This file is compiled only when the MSBuild property <c>CustomerCommandTestHook</c> is
/// <c>true</c> (it defines <c>CUSTOMER_COMMAND_TEST_HOOK</c>); GameServer.csproj removes it from
/// every other build and refuses to publish with the property set, so a NativeAOT or Docker image
/// cannot contain it. The test project links this file directly. Opcodes: 1500 EchoCounter,
/// 1501 Refuse; customer push 2500.
/// </remarks>
internal sealed class IntegrationTestCommandHooks : ICustomerCommandHooks
{
    /// <summary>
    /// Reads a little-endian int32 counter from <c>SessionState[0..4]</c>, increments it and writes it
    /// back. Response: the new counter (4 bytes, little-endian) followed by the request payload. One push
    /// <see cref="ReversedPush"/> carries the request payload reversed.
    /// </summary>
    public const uint EchoCounter = 1500;

    /// <summary>Sets <c>SessionState[0]</c> to 0xFF, then answers <c>Fail("integration_refused")</c>. The engine must discard the state change.</summary>
    public const uint Refuse = 1501;

    /// <summary>The push opcode of <see cref="EchoCounter"/>.</summary>
    public const uint ReversedPush = 2500;

    /// <summary>The error code of <see cref="Refuse"/>.</summary>
    public const string RefusedCode = "integration_refused";

    /// <summary>The value <see cref="Refuse"/> writes to <c>SessionState[0]</c> before it fails.</summary>
    public const byte DirtyMark = 0xFF;

    private const int CounterBytes = 4;

    /// <inheritdoc />
    public bool IsRegistered(uint opcode) => opcode == EchoCounter || opcode == Refuse;

    /// <inheritdoc />
    public int RateClass(uint opcode) => 0;

    /// <inheritdoc />
    public void RateLimit(int rateClass, out int burst, out int refillPerMinute)
    {
        burst = 10;
        refillPerMinute = 300; // the engine ceiling (CommandLimits.ClassRefillCeilingPerMinute): no clamp Warning at boot
    }

    /// <inheritdoc />
    public CommandOutcome Handle(uint opcode, ReadOnlySpan<byte> payload, in CommandContext context, ref CommandReply reply)
    {
        switch (opcode)
        {
            case EchoCounter:
            {
                Span<byte> response = reply.Response;
                if (payload.Length > response.Length - CounterBytes)
                    return CommandOutcome.Fail(GameplayErrors.InvalidPayload);

                Span<byte> state = context.SessionState;
                int counter = unchecked(BinaryPrimitives.ReadInt32LittleEndian(state) + 1);
                BinaryPrimitives.WriteInt32LittleEndian(state, counter);

                BinaryPrimitives.WriteInt32LittleEndian(response, counter);

                // Stage the reversed payload in the response buffer (engine-owned, so it may be passed
                // on), let the push copy it, then overwrite it with the payload. No heap allocation.
                Span<byte> staged = response.Slice(CounterBytes, payload.Length);
                payload.CopyTo(staged);
                staged.Reverse();
                if (!reply.TryAddPush(ReversedPush, staged))
                    return CommandOutcome.Fail(GameplayErrors.Unavailable);

                payload.CopyTo(staged);
                reply.ResponseLength = CounterBytes + payload.Length;
                return CommandOutcome.Ok;
            }

            case Refuse:
                context.SessionState[0] = DirtyMark;
                return CommandOutcome.Fail(RefusedCode);

            default:
                return CommandOutcome.Fail(GameplayErrors.UnknownOpcode);
        }
    }
}
#endif
