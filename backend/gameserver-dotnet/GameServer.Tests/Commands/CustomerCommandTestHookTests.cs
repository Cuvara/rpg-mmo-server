using System.Buffers.Binary;
using GameServer.Commands;
using GameServer.Commands.TestHook;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Gameplay;

namespace GameServer.Tests.Commands;

/// <summary>
/// The test-only <see cref="IntegrationTestCommandHooks"/> (plan s15 cmd-roundtrip): a registered
/// customer handler answers over a live KCP socket, and the default GameServer assembly does not
/// contain it. The hook source is linked into this test assembly (see GameServer.Tests.csproj).
/// </summary>
public class CustomerCommandTestHookTests
{
    private static int Counter(CommandResult result)
    {
        Assert.True(result.Ok, result.Error);
        Assert.True(result.Payload.Length >= 4);
        return BinaryPrimitives.ReadInt32LittleEndian(result.Payload.Span);
    }

    [Fact]
    public void GameServerAssembly_DoesNotContainTheTestHook()
    {
        // CommandRouter lives in the GameServer assembly this project references (default build).
        var gameServer = typeof(CommandRouter).Assembly;
        Assert.Null(gameServer.GetType("GameServer.Commands.TestHook.IntegrationTestCommandHooks"));
        Assert.DoesNotContain(gameServer.GetTypes(), t => t.Namespace == "GameServer.Commands.TestHook");

        // The linked copy lives in the test assembly, which proves the guard looks at the right thing.
        Assert.Same(typeof(CustomerCommandTestHookTests).Assembly, typeof(IntegrationTestCommandHooks).Assembly);
        Assert.NotSame(gameServer, typeof(IntegrationTestCommandHooks).Assembly);
    }

    [Fact]
    public async Task EchoCounter_CountsPerSession_AndPushesTheReversedPayload()
    {
        await using var h = await V3ServerHarness.StartAsync();
        h.Server.CommandRouter.UseCustomerHooks(new IntegrationTestCommandHooks());
        Assert.Equal(2, h.Server.CommandRouter.RegisteredCustomerOpcodes);
        using var c = await h.JoinAsync("u-hook-count", 3, WireEncoding.Proto);

        byte[] payload = { 1, 2, 3, 4, 5 };
        byte[] reversed = { 5, 4, 3, 2, 1 };

        var (first, firstPushes) = await c.CommandAsync(IntegrationTestCommandHooks.EchoCounter, payload);
        Assert.Equal(1, Counter(first));
        Assert.Equal(payload, first.Payload.ToByteArray()[4..]);
        ServerPush push = Assert.Single(firstPushes);
        Assert.Equal(IntegrationTestCommandHooks.ReversedPush, push.Opcode);
        Assert.Equal(reversed, push.Payload.ToByteArray());

        var (second, secondPushes) = await c.CommandAsync(IntegrationTestCommandHooks.EchoCounter, payload);
        Assert.Equal(2, Counter(second));
        Assert.Equal(payload, second.Payload.ToByteArray()[4..]);
        Assert.Equal(reversed, Assert.Single(secondPushes).Payload.ToByteArray());

        Assert.Equal(2, h.Metrics.CustomerCommandsAccepted);
        Assert.Equal(0, h.Metrics.CustomerCommandsRejected);
    }

    [Fact]
    public async Task EchoCounter_WithAnEmptyPayload_ReturnsOnlyTheCounter_AndAnEmptyPush()
    {
        await using var h = await V3ServerHarness.StartAsync();
        h.Server.CommandRouter.UseCustomerHooks(new IntegrationTestCommandHooks());
        using var c = await h.JoinAsync("u-hook-empty", 3, WireEncoding.Proto);

        var (result, pushes) = await c.CommandAsync(IntegrationTestCommandHooks.EchoCounter, Array.Empty<byte>());

        Assert.Equal(1, Counter(result));
        Assert.Equal(4, result.Payload.Length);
        ServerPush push = Assert.Single(pushes);
        Assert.Equal(IntegrationTestCommandHooks.ReversedPush, push.Opcode);
        Assert.Empty(push.Payload);
    }

    [Fact]
    public async Task Refuse_AnswersIntegrationRefused_AndTheNextEchoCounterContinuesTheCount()
    {
        await using var h = await V3ServerHarness.StartAsync();
        h.Server.CommandRouter.UseCustomerHooks(new IntegrationTestCommandHooks());
        using var c = await h.JoinAsync("u-hook-refuse", 3, WireEncoding.Proto);

        var (before, _) = await c.CommandAsync(IntegrationTestCommandHooks.EchoCounter, new byte[] { 9 });
        Assert.Equal(1, Counter(before));

        var (refused, refusedPushes) = await c.CommandAsync(IntegrationTestCommandHooks.Refuse, Array.Empty<byte>());
        Assert.False(refused.Ok);
        Assert.Equal(IntegrationTestCommandHooks.RefusedCode, refused.Error);
        Assert.Empty(refusedPushes);

        // The refusal wrote 0xFF into SessionState[0]; the engine must have discarded it, so the
        // counter is 2 and not 0xFF + 1 (little-endian: byte 0 is the low byte).
        var (after, _) = await c.CommandAsync(IntegrationTestCommandHooks.EchoCounter, new byte[] { 9 });
        Assert.Equal(2, Counter(after));
        Assert.Equal(1, h.Metrics.CustomerCommandsRejectedFor("customer_error"));
    }

    [Fact]
    public async Task OtherCustomerOpcodes_StayUnknownOpcode()
    {
        await using var h = await V3ServerHarness.StartAsync();
        h.Server.CommandRouter.UseCustomerHooks(new IntegrationTestCommandHooks());
        using var c = await h.JoinAsync("u-hook-unknown", 3, WireEncoding.Proto);

        foreach (uint opcode in new uint[] { 1000, 1499, 1502, GameplayOpcodes.LastCustomerRequest })
        {
            var (result, pushes) = await c.CommandAsync(opcode, Array.Empty<byte>());
            Assert.False(result.Ok);
            Assert.Equal(GameplayErrors.UnknownOpcode, result.Error);
            Assert.Empty(pushes);
        }
    }
}
