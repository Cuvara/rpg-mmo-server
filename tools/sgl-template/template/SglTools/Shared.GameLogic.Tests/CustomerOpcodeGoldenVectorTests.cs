using Shared.GameLogic.Gameplay;

namespace Shared.GameLogic.Tests;

/// <summary>
/// ADR-36 conformance gate for the customer opcode ranges and the reply push guard.
/// Replays <c>command_opcodes.json</c> through <c>GameplayOpcodes</c> and
/// <c>CommandReply</c>. A replay only: the engine produces the fixture. Push payload
/// byte <c>i</c> is <c>(byte)(i * 7 + 1)</c>.
/// </summary>
public class CustomerOpcodeGoldenVectorTests
{
    private const string FileName = "command_opcodes.json";

    public static TheoryData<string> CaseNames() =>
        PlanarGoldenVectorTests.Names(GoldenVectors.Load<CommandOpcodeCase>(FileName), c => c.name);

    private static byte[] Payload(int length)
    {
        var payload = new byte[length];
        for (int i = 0; i < length; i++) payload[i] = unchecked((byte)(i * 7 + 1));
        return payload;
    }

    [Theory]
    [MemberData(nameof(CaseNames))]
    public void CommandOpcode(string name)
    {
        CommandOpcodeCase c = Array.Find(GoldenVectors.Load<CommandOpcodeCase>(FileName), v => v.name == name)!;

        switch (c.kind)
        {
            case "range":
            {
                uint opcode = checked((uint)c.opcode);
                Assert.Equal(c.expectedIsCustomerRequest, GameplayOpcodes.IsCustomerRequest(opcode));
                Assert.Equal(c.expectedIsCustomerPush, GameplayOpcodes.IsCustomerPush(opcode));
                Assert.Equal(c.expectedIsKnownRequest, GameplayOpcodes.IsKnownRequest(opcode));
                Assert.Equal(c.expectedIsKnownPush, GameplayOpcodes.IsKnownPush(opcode));
                break;
            }

            case "push":
            {
                var reply = new CommandReply(new byte[16], new byte[c.pushBufferLength], c.maxPushes);
                byte[] prior = Payload(c.priorPayloadLength);
                for (int n = 0; n < c.priorPushes; n++)
                    Assert.True(reply.TryAddPush(GameplayOpcodes.FirstCustomerPush, prior), name + ": prior push refused");

                byte[] payload = Payload(c.payloadLength);
                bool accepted = reply.TryAddPush(checked((uint)c.pushOpcode), payload);

                Assert.Equal(c.expectedAccepted, accepted);
                Assert.Equal(c.expectedPushCount, reply.PushCount);

                if (accepted)
                {
                    bool read = reply.TryGetPush(reply.PushCount - 1, out uint gotOpcode, out ReadOnlySpan<byte> gotPayload);
                    Assert.True(read);
                    Assert.Equal(checked((uint)c.pushOpcode), gotOpcode);
                    Assert.True(
                        MemoryExtensions.SequenceEqual(gotPayload, new ReadOnlySpan<byte>(payload)),
                        name + ": payload read back differs");
                }

                break;
            }

            default:
                throw new InvalidDataException($"unknown command opcode vector kind '{c.kind}' in {c.name}");
        }
    }
}
