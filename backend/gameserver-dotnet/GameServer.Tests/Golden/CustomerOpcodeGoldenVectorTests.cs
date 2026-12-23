using Shared.GameLogic.Gameplay;

namespace GameServer.Tests.Golden;

/// <summary>
/// ADR-36 golden vectors for the customer opcode ranges and the reply push guard. Replays
/// <c>command_opcodes.json</c> through <see cref="GameplayOpcodes"/> and
/// <see cref="CommandReply"/>. The fixture is regenerated with
/// <c>GOLDEN_REGEN=1 dotnet test --filter RegenerateCommandOpcodes</c>.
/// </summary>
public class CustomerOpcodeGoldenVectorTests
{
    private const string File_ = "command_opcodes.json";

    public static TheoryData<string> CaseNames()
    {
        var data = new TheoryData<string>();
        foreach (CommandOpcodeCase c in GoldenVectors.Load<CommandOpcodeCase>(File_)) data.Add(c.name);
        return data;
    }

    [Theory]
    [MemberData(nameof(CaseNames))]
    public void CommandOpcode(string name)
    {
        CommandOpcodeCase c = Array.Find(GoldenVectors.Load<CommandOpcodeCase>(File_), v => v.name == name)!;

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
                byte[] prior = GoldenVectorGenerator.PushPayload(c.priorPayloadLength);
                for (int n = 0; n < c.priorPushes; n++)
                    Assert.True(reply.TryAddPush(GameplayOpcodes.FirstCustomerPush, prior), name + ": prior push refused");

                byte[] payload = GoldenVectorGenerator.PushPayload(c.payloadLength);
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

    /// <summary>The committed fixture must match what the generator produces right now.</summary>
    [Fact]
    public void CommittedFixtureIsUpToDate()
    {
        string expected = GoldenVectors.Serialize(GoldenVectorGenerator.BuildCommandOpcodes()).Replace("\r\n", "\n");
        string actual = System.IO.File.ReadAllText(GoldenVectors.PathTo(File_)).Replace("\r\n", "\n");
        Assert.True(expected == actual,
            File_ + " is stale: regenerate with GOLDEN_REGEN=1 dotnet test --filter RegenerateCommandOpcodes");
    }

    /// <summary>
    /// The fixture stays inside the Unity-readable subset (one <c>cases</c> array of flat
    /// objects) and covers both kinds, with at least one accept and one refuse per range
    /// predicate side.
    /// </summary>
    [Fact]
    public void FixtureShapeAndCoverage()
    {
        using var doc = System.Text.Json.JsonDocument.Parse(System.IO.File.ReadAllText(GoldenVectors.PathTo(File_)));
        Assert.Equal(System.Text.Json.JsonValueKind.Object, doc.RootElement.ValueKind);
        Assert.Single(doc.RootElement.EnumerateObject());
        foreach (var c in doc.RootElement.GetProperty("cases").EnumerateArray())
        {
            foreach (var prop in c.EnumerateObject())
            {
                Assert.True(
                    prop.Value.ValueKind is System.Text.Json.JsonValueKind.String
                        or System.Text.Json.JsonValueKind.Number
                        or System.Text.Json.JsonValueKind.True
                        or System.Text.Json.JsonValueKind.False,
                    $"{File_}: '{prop.Name}' is {prop.Value.ValueKind}; nested values are outside the JsonUtility subset");
            }
        }

        CommandOpcodeCase[] all = GoldenVectors.Load<CommandOpcodeCase>(File_);
        Assert.Contains(all, c => c.kind == "range" && c.expectedIsCustomerRequest);
        Assert.Contains(all, c => c.kind == "range" && c.expectedIsCustomerPush);
        Assert.Contains(all, c => c.kind == "range" && !c.expectedIsCustomerRequest && !c.expectedIsCustomerPush);
        Assert.Contains(all, c => c.kind == "push" && c.expectedAccepted);
        Assert.Contains(all, c => c.kind == "push" && !c.expectedAccepted);
        Assert.Equal(all.Length, all.Select(c => c.name).Distinct().Count());
    }
}
