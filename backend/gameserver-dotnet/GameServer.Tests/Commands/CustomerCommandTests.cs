using System.Buffers.Binary;
using System.Diagnostics;
using GameServer.Commands;
using GameServer.Gameplay;
using GameServer.Net;
using GameServer.Observability;
using GameServer.Persistence;
using GameServer.Tests.Infrastructure;
using GameServer.World;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Components;
using Shared.GameLogic.Content;
using Shared.GameLogic.Gameplay;
using GameplayInventoryRequest = Shared.GameLogic.Gameplay.InventoryRequest;

namespace GameServer.Tests.Commands;

/// <summary>
/// Customer commands (ADR-36) end to end: a test-only <see cref="CustomerCommandFixture"/>
/// installed on a live server answers over a real KCP socket, the boot table refuses a bad hook,
/// and the allocation-free parts of the dispatch path allocate nothing. Cuvara opcodes must keep
/// working next to them.
/// </summary>
public class CustomerCommandTests
{
    private static byte[] Empty => Array.Empty<byte>();

    private static int CounterValue(CommandResult result)
    {
        Assert.True(result.Ok, result.Error);
        Assert.Equal(4, result.Payload.Length);
        return BinaryPrimitives.ReadInt32LittleEndian(result.Payload.Span);
    }

    private static byte[] Pattern(int length)
    {
        byte[] bytes = new byte[length];
        for (int i = 0; i < bytes.Length; i++) bytes[i] = (byte)(i * 7 + 3);
        return bytes;
    }

    // ───────────────────────────── live socket ─────────────────────────────

    [Theory]
    [InlineData(WireEncoding.Proto)]
    [InlineData(WireEncoding.Json)]
    public async Task Echo_PushArrivesBeforeTheResult_AndTheSeqIsEchoed(WireEncoding encoding)
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-echo", 3, encoding);

        byte[] payload = { 1, 2, 3, 4, 5 };
        var (result, pushes) = await c.CommandAsync(CustomerCommandFixture.Echo, payload);

        Assert.True(result.Ok, result.Error);
        Assert.Equal(1u, result.Seq);
        Assert.Equal(payload, result.Payload.ToByteArray());

        // CommandAsync collects only what arrived before the result: the push is among them.
        ServerPush push = Assert.Single(pushes);
        Assert.Equal(CustomerCommandFixture.EchoPush, push.Opcode);
        Assert.Equal(payload, push.Payload.ToByteArray());

        Assert.Equal(1, hooks.HandleCalls);
        Assert.Equal(1, h.Metrics.CustomerCommandsReceived);
        Assert.Equal(1, h.Metrics.CustomerCommandsAccepted);
        Assert.Equal(0, h.Metrics.CustomerCommandsRejected);
        Assert.Equal(1, h.Metrics.CustomerCommandDurationCount);
        Assert.Equal(1, h.Metrics.CommandsReceived);
        Assert.Equal(1, h.Metrics.CommandsAccepted);
        Assert.Equal(0, h.Metrics.CommandsRejected);
    }

    [Fact]
    public async Task UnregisteredCustomerOpcode_AndPushNumbersSentAsRequests_AreUnknownOpcode()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-unknown", 3, WireEncoding.Proto);

        foreach (uint opcode in new uint[] { 1500, GameplayOpcodes.LastCustomerRequest, CustomerCommandFixture.EchoPush, 3000 })
        {
            var (result, pushes) = await c.CommandAsync(opcode, Empty);
            Assert.False(result.Ok);
            Assert.Equal(GameplayErrors.UnknownOpcode, result.Error);
            Assert.Empty(pushes);
        }

        Assert.Equal(0, hooks.HandleCalls);

        // Only the two requests inside 1000-1999 are customer requests; 2000 and 3000 are not.
        Assert.Equal(2, h.Metrics.CustomerCommandsReceived);
        Assert.Equal(2, h.Metrics.CustomerCommandsRejectedFor("unknown_opcode"));
        Assert.Equal(2, h.Metrics.CustomerCommandsRejected);
        Assert.Equal(4, h.Metrics.CommandsRejectedFor(GameplayErrors.UnknownOpcode));
    }

    [Fact]
    public async Task Payload_Of4096Bytes_IsAccepted_And4097IsInvalidPayload()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-size", 3, WireEncoding.Proto);

        byte[] atCap = Pattern(CommandLimits.MaxRequestPayload);
        var (ok, pushes) = await c.CommandAsync(CustomerCommandFixture.Echo, atCap);
        Assert.True(ok.Ok, ok.Error);
        Assert.Equal(atCap, ok.Payload.ToByteArray());
        Assert.Equal(atCap, Assert.Single(pushes).Payload.ToByteArray());
        Assert.Equal(1, hooks.HandleCalls);

        var (tooBig, tooBigPushes) = await c.CommandAsync(CustomerCommandFixture.Echo, Pattern(CommandLimits.MaxRequestPayload + 1));
        Assert.False(tooBig.Ok);
        Assert.Equal(GameplayErrors.InvalidPayload, tooBig.Error);
        Assert.Empty(tooBigPushes);

        // Refused on the read loop: the handler never saw it.
        Assert.Equal(1, hooks.HandleCalls);
        Assert.Equal(1, h.Metrics.CustomerCommandsRejectedFor("invalid_payload"));
    }

    [Fact]
    public async Task RateClass_WithBurstOne_AnswersOkOnce_ThenRateLimited_AndOtherClassesAreUntouched()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-slow", 3, WireEncoding.Proto);

        var (first, _) = await c.CommandAsync(CustomerCommandFixture.Slow, Empty);
        Assert.True(first.Ok, first.Error);

        var (second, _) = await c.CommandAsync(CustomerCommandFixture.Slow, Empty);
        Assert.False(second.Ok);
        Assert.Equal(GameplayErrors.RateLimited, second.Error);

        var (third, _) = await c.CommandAsync(CustomerCommandFixture.Slow, Empty);
        Assert.Equal(GameplayErrors.RateLimited, third.Error);

        // Rate class 0 has its own bucket.
        var (echo, _) = await c.CommandAsync(CustomerCommandFixture.Echo, new byte[] { 9 });
        Assert.True(echo.Ok, echo.Error);

        // Per connection: another player's bucket is full.
        using var other = await h.JoinAsync("u-slow-2", 3, WireEncoding.Proto);
        var (otherFirst, _) = await other.CommandAsync(CustomerCommandFixture.Slow, Empty);
        Assert.True(otherFirst.Ok, otherFirst.Error);

        Assert.Equal(3, hooks.HandleCalls); // first, echo, other's first
        Assert.Equal(2, h.Metrics.CustomerCommandsRejectedFor("rate_limited"));
        Assert.Equal(2, h.Metrics.CommandsRejectedFor(GameplayErrors.RateLimited));
    }

    [Fact]
    public async Task CuvaraOpcode_IsStillServed_OnTheSameConnection_AfterCustomerCommands()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-mixed", 3, WireEncoding.Proto);

        var (echo, _) = await c.CommandAsync(CustomerCommandFixture.Echo, new byte[] { 1 });
        Assert.True(echo.Ok, echo.Error);

        var (inventory, inventoryPushes) = await c.CommandAsync(GameplayOpcodes.Inventory, new GameplayInventoryRequest().ToByteArray());
        Assert.True(inventory.Ok, inventory.Error);
        Assert.True(InventoryView.TryRead(inventory.Payload.Span, out InventoryView? view));
        Assert.Empty(view!.Items);
        Assert.Empty(inventoryPushes);

        var (echoAgain, _) = await c.CommandAsync(CustomerCommandFixture.Echo, new byte[] { 2 });
        Assert.True(echoAgain.Ok, echoAgain.Error);

        // A Cuvara command is not a customer command: the customer counters never saw it.
        Assert.Equal(3, h.Metrics.CommandsReceived);
        Assert.Equal(3, h.Metrics.CommandsAccepted);
        Assert.Equal(2, h.Metrics.CustomerCommandsReceived);
        Assert.Equal(2, h.Metrics.CustomerCommandsAccepted);
    }

    [Fact]
    public async Task CustomerHooks_AreNotReached_ByAnUnregisteredCuvaraOpcode()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-cuvara-unknown", 3, WireEncoding.Proto);

        var (result, _) = await c.CommandAsync(99, Empty);
        Assert.Equal(GameplayErrors.UnknownOpcode, result.Error);
        Assert.Equal(0, hooks.HandleCalls);
        Assert.Equal(0, h.Metrics.CustomerCommandsReceived);
    }

    [Fact]
    public async Task Counter_KeepsSessionState_AcrossRequests()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-counter", 3, WireEncoding.Proto);

        for (int expected = 1; expected <= 3; expected++)
        {
            var (result, pushes) = await c.CommandAsync(CustomerCommandFixture.Counter, Empty);
            Assert.Equal(expected, CounterValue(result));
            Assert.Empty(pushes);
        }

        // Another connection starts from zero: state is per connection.
        using var other = await h.JoinAsync("u-counter-2", 3, WireEncoding.Proto);
        var (otherResult, _) = await other.CommandAsync(CustomerCommandFixture.Counter, Empty);
        Assert.Equal(1, CounterValue(otherResult));
    }

    [Fact]
    public async Task MisbehavingReply_AnswersUnavailable_AndLeavesTheCounterStateUnchanged()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-misbehave", 3, WireEncoding.Proto);

        for (int expected = 1; expected <= 3; expected++)
        {
            var (result, _) = await c.CommandAsync(CustomerCommandFixture.Counter, Empty);
            Assert.Equal(expected, CounterValue(result));
        }

        var (bad, badPushes) = await c.CommandAsync(CustomerCommandFixture.Misbehaving, Empty);
        Assert.False(bad.Ok);
        Assert.Equal(GameplayErrors.Unavailable, bad.Error);
        Assert.Empty(badPushes);

        // The handler wrote DirtyMark into the scratch copy; the engine must not have committed it.
        var (after, _) = await c.CommandAsync(CustomerCommandFixture.Counter, Empty);
        Assert.Equal(4, CounterValue(after));

        Assert.Equal(5, hooks.HandleCalls);
        Assert.Equal(1, h.Metrics.CustomerCommandsRejectedFor("unavailable"));
        Assert.Equal(1, h.Metrics.CommandsRejectedFor(GameplayErrors.Unavailable));
    }

    [Fact]
    public async Task ThrowingHandler_AnswersUnavailable_LeavesTheCounterStateUnchanged_AndTheConnectionKeepsWorking()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-throws", 3, WireEncoding.Proto);

        for (int expected = 1; expected <= 2; expected++)
        {
            var (result, _) = await c.CommandAsync(CustomerCommandFixture.Counter, Empty);
            Assert.Equal(expected, CounterValue(result));
        }

        var (thrown, thrownPushes) = await c.CommandAsync(CustomerCommandFixture.Throws, Empty);
        Assert.False(thrown.Ok);
        Assert.Equal(GameplayErrors.Unavailable, thrown.Error);
        Assert.Empty(thrownPushes);

        var (after, _) = await c.CommandAsync(CustomerCommandFixture.Counter, Empty);
        Assert.Equal(3, CounterValue(after));

        var (inventory, _) = await c.CommandAsync(GameplayOpcodes.Inventory, new GameplayInventoryRequest().ToByteArray());
        Assert.True(inventory.Ok, inventory.Error);

        Assert.Equal(4, hooks.HandleCalls);
        Assert.Equal(1, h.Metrics.CustomerCommandsRejectedFor("unavailable"));
    }

    [Fact]
    public async Task Fail_WithACustomCode_ReachesTheClientAsThatCode_AndCountsAsCustomerError()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-fail", 3, WireEncoding.Proto);

        var (first, _) = await c.CommandAsync(CustomerCommandFixture.Counter, Empty);
        Assert.Equal(1, CounterValue(first));

        var (failed, failedPushes) = await c.CommandAsync(CustomerCommandFixture.CustomFailure, Empty);
        Assert.False(failed.Ok);
        Assert.Equal(CustomerCommandFixture.CustomErrorCode, failed.Error);
        Assert.Empty(failedPushes);

        // A failed outcome keeps the previous state: the DirtyMark the handler wrote is dropped.
        var (second, _) = await c.CommandAsync(CustomerCommandFixture.Counter, Empty);
        Assert.Equal(2, CounterValue(second));

        // The metric label is the fixed reason, never the customer's code.
        Assert.DoesNotContain(CustomerCommandFixture.CustomErrorCode, GameMetrics.CustomerRejectReasons);
        Assert.Equal(1, h.Metrics.CustomerCommandsRejectedFor(GameMetrics.CustomerReasonCustomerError));
        Assert.Equal(1, h.Metrics.CommandsRejectedFor(GameMetrics.CustomerReasonCustomerError));
        Assert.Equal(0, h.Metrics.CustomerCommandsRejectedFor(CustomerCommandFixture.CustomErrorCode));
        Assert.Equal(0, h.Metrics.CommandsRejectedFor(CustomerCommandFixture.CustomErrorCode));
        Assert.Equal(1, h.Metrics.CustomerCommandsRejected);
    }

    [Fact]
    public async Task Metrics_CountReceivedAcceptedAndEveryRejectReason_NextToTheSharedCounters()
    {
        await using var h = await V3ServerHarness.StartAsync();
        CustomerCommandFixture hooks = CustomerCommandFixture.InstallOn(h);
        using var c = await h.JoinAsync("u-metrics", 3, WireEncoding.Proto);

        Assert.True((await c.CommandAsync(CustomerCommandFixture.Echo, new byte[] { 1 })).Result.Ok);                       // accepted
        Assert.Equal(GameplayErrors.UnknownOpcode, (await c.CommandAsync(1500, Empty)).Result.Error);                       // unknown_opcode
        Assert.Equal(GameplayErrors.InvalidPayload,
            (await c.CommandAsync(CustomerCommandFixture.Echo, Pattern(CommandLimits.MaxRequestPayload + 1))).Result.Error); // invalid_payload
        Assert.True((await c.CommandAsync(CustomerCommandFixture.Slow, Empty)).Result.Ok);                                  // accepted
        Assert.Equal(GameplayErrors.RateLimited, (await c.CommandAsync(CustomerCommandFixture.Slow, Empty)).Result.Error);  // rate_limited
        Assert.Equal(CustomerCommandFixture.CustomErrorCode,
            (await c.CommandAsync(CustomerCommandFixture.CustomFailure, Empty)).Result.Error);                              // customer_error
        Assert.Equal(GameplayErrors.Unavailable, (await c.CommandAsync(CustomerCommandFixture.Misbehaving, Empty)).Result.Error); // unavailable
        Assert.True((await c.CommandAsync(GameplayOpcodes.Inventory, new GameplayInventoryRequest().ToByteArray())).Result.Ok); // Cuvara, accepted

        GameMetrics m = h.Metrics;
        Assert.Equal(8, m.CommandsReceived);
        Assert.Equal(3, m.CommandsAccepted);
        Assert.Equal(5, m.CommandsRejected);

        Assert.Equal(7, m.CustomerCommandsReceived);
        Assert.Equal(2, m.CustomerCommandsAccepted);
        Assert.Equal(5, m.CustomerCommandsRejected);
        Assert.Equal(1, m.CustomerCommandsRejectedFor("unknown_opcode"));
        Assert.Equal(1, m.CustomerCommandsRejectedFor("invalid_payload"));
        Assert.Equal(1, m.CustomerCommandsRejectedFor("rate_limited"));
        Assert.Equal(1, m.CustomerCommandsRejectedFor("unavailable"));
        Assert.Equal(1, m.CustomerCommandsRejectedFor("customer_error"));

        // The shared reason counters moved with them.
        Assert.Equal(1, m.CommandsRejectedFor("unknown_opcode"));
        Assert.Equal(1, m.CommandsRejectedFor("invalid_payload"));
        Assert.Equal(1, m.CommandsRejectedFor("rate_limited"));
        Assert.Equal(1, m.CommandsRejectedFor("unavailable"));
        Assert.Equal(1, m.CommandsRejectedFor("customer_error"));

        // One duration sample per Handle call: echo, slow, failure, misbehaving.
        Assert.Equal(4, hooks.HandleCalls);
        Assert.Equal(4, m.CustomerCommandDurationCount);
    }

    // ───────────────────────────── boot table (no socket) ─────────────────────────────

    [Fact]
    public void DefaultStaticCommandHooks_RegistersNoOpcode()
    {
        CustomerCommandTable table = CustomerCommandTable.Build(StaticCommandHooks.Instance, NullLogger.Instance);
        Assert.Equal(0, table.RegisteredCount);
        for (uint opcode = GameplayOpcodes.FirstCustomerRequest; opcode <= GameplayOpcodes.LastCustomerRequest; opcode++)
            Assert.False(table.TryGetRateClass(opcode, out _), $"opcode {opcode} is registered by the default hooks");

        using var world = new EcsWorld();
        var router = new CommandRouter(world, null, new CharacterSessions(), null, "gs-1", "boot-a", null, NullLogger.Instance);
        Assert.Equal(0, router.RegisteredCustomerOpcodes);
    }

    [Fact]
    public void Table_ReportsTheFixtureOpcodes_WithTheirRateClasses()
    {
        CustomerCommandTable table = CustomerCommandTable.Build(new CustomerCommandFixture(), NullLogger.Instance);
        Assert.Equal(6, table.RegisteredCount);

        Assert.True(table.TryGetRateClass(CustomerCommandFixture.Echo, out int echoClass));
        Assert.Equal(0, echoClass);
        Assert.True(table.TryGetRateClass(CustomerCommandFixture.Slow, out int slowClass));
        Assert.Equal(1, slowClass);
        Assert.False(table.TryGetRateClass(CustomerCommandFixture.Throws + 1, out _));
        Assert.False(table.TryGetRateClass(GameplayOpcodes.Inventory, out _));
        Assert.False(table.TryGetRateClass(CustomerCommandFixture.EchoPush, out _));

        Assert.Equal(5, table.Burst[0]);
        Assert.Equal(120, table.RefillPerMinute[0]);
        Assert.Equal(1, table.Burst[1]);
        Assert.Equal(1, table.RefillPerMinute[1]);
    }

    [Theory]
    [InlineData("IsRegistered")]
    [InlineData("RateClass")]
    [InlineData("RateLimit")]
    public void Boot_Fails_WhenAHookThrows(string which)
    {
        var hooks = new TableHooks();
        switch (which)
        {
            case "IsRegistered": hooks.Registered = _ => throw new FormatException("boom"); break;
            case "RateClass": hooks.Class = _ => throw new FormatException("boom"); break;
            default: hooks.Limit = _ => throw new FormatException("boom"); break;
        }

        var ex = Assert.Throws<InvalidOperationException>(() => CustomerCommandTable.Build(hooks, NullLogger.Instance));
        Assert.Contains(which, ex.Message);
        Assert.IsType<FormatException>(ex.InnerException);
    }

    [Theory]
    [InlineData(8)]
    [InlineData(-1)]
    public void Boot_Fails_WhenARateClassIsOutsideZeroToSeven(int rateClass)
    {
        var hooks = new TableHooks { Class = _ => rateClass };

        var ex = Assert.Throws<InvalidOperationException>(() => CustomerCommandTable.Build(hooks, NullLogger.Instance));
        Assert.Contains(rateClass.ToString(), ex.Message);
        Assert.Contains("1010", ex.Message);
    }

    [Theory]
    [InlineData(0, 60)]
    [InlineData(5, 0)]
    [InlineData(0, 0)]
    [InlineData(-3, 60)]
    [InlineData(5, -1)]
    public void Boot_Fails_WhenABurstOrARefillIsBelowOne(int burst, int refillPerMinute)
    {
        var hooks = new TableHooks { Limit = _ => (burst, refillPerMinute) };

        var ex = Assert.Throws<InvalidOperationException>(() => CustomerCommandTable.Build(hooks, NullLogger.Instance));
        Assert.Contains("at least 1", ex.Message);
    }

    [Fact]
    public void Boot_Clamps_ABurstOf50To10_AndARefillOf1000To300_AndLogsAWarning()
    {
        var logger = new RecordingLogger();
        var hooks = new TableHooks { Class = _ => 2, Limit = _ => (50, 1000) };

        CustomerCommandTable table = CustomerCommandTable.Build(hooks, logger);

        Assert.Equal(CommandLimits.BurstCapacity, table.Burst[2]);
        Assert.Equal(10, table.Burst[2]);
        Assert.Equal(CommandLimits.ClassRefillCeilingPerMinute, table.RefillPerMinute[2]);
        Assert.Equal(300, table.RefillPerMinute[2]);
        Assert.Equal(2, logger.Count(LogLevel.Warning));

        // A class no opcode uses holds the engine ceiling and is never asked.
        Assert.Equal(10, table.Burst[7]);
        Assert.Equal(300, table.RefillPerMinute[7]);
    }

    [Fact]
    public void Boot_DoesNotClamp_ALimitAtTheCeiling()
    {
        var logger = new RecordingLogger();
        var hooks = new TableHooks { Limit = _ => (10, 300) };

        CustomerCommandTable table = CustomerCommandTable.Build(hooks, logger);

        Assert.Equal(10, table.Burst[0]);
        Assert.Equal(300, table.RefillPerMinute[0]);
        Assert.Equal(0, logger.Count(LogLevel.Warning));
    }

    [Fact]
    public void Router_KeepsItsTable_WhenNewHooksFailBoot()
    {
        using var world = new EcsWorld();
        var router = new CommandRouter(world, null, new CharacterSessions(), null, "gs-1", "boot-a", null, NullLogger.Instance);
        router.UseCustomerHooks(new CustomerCommandFixture());
        Assert.Equal(6, router.RegisteredCustomerOpcodes);

        Assert.Throws<InvalidOperationException>(() =>
            router.UseCustomerHooks(new TableHooks { Class = _ => CommandLimits.RateClasses }));
        Assert.Equal(6, router.RegisteredCustomerOpcodes);
    }

    // ───────────────────────────── allocation ─────────────────────────────
    //
    // ExecuteCustomer and AdmitCustomer are private and answer through Accept/Reject, which build
    // a protobuf envelope per reply, so they cannot be measured as zero end to end. These tests
    // measure the parts the engine runs per request that must not allocate: the table lookup, the
    // per-class token bucket (accept and refuse), one hook call over the engine buffers (ok and
    // fail), and the metric recording.

    private const int AllocIterations = 5000;
    private const int AllocWarmup = 300;

    [Fact]
    public void Admission_AllocatesNothing_ForAnAcceptedRequest()
    {
        CustomerCommandTable table = CustomerCommandTable.Build(new CustomerCommandFixture(), NullLogger.Instance);
        var session = new CommandSession();
        long now = 1_000_000;
        long step = Stopwatch.Frequency; // one second: refills two tokens, spends one
        int accepted = 0;

        for (int i = 0; i < AllocWarmup; i++)
        {
            if (table.TryGetRateClass(CustomerCommandFixture.Echo, out int rc) && session.TryTakeCustomerClass(table, rc, now += step))
                accepted++;
        }

        accepted = 0;
        long before = ThreadAllocation.Begin();
        for (int i = 0; i < AllocIterations; i++)
        {
            if (table.TryGetRateClass(CustomerCommandFixture.Echo, out int rc) && session.TryTakeCustomerClass(table, rc, now += step))
                accepted++;
        }
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        Assert.Equal(AllocIterations, accepted);
        Assert.True(allocated == 0, $"admitting {AllocIterations} requests allocated {allocated} B");
    }

    [Fact]
    public void Admission_AllocatesNothing_ForARateLimitRefusal()
    {
        CustomerCommandTable table = CustomerCommandTable.Build(new CustomerCommandFixture(), NullLogger.Instance);
        var session = new CommandSession();
        long now = 1_000_000;

        // Spend the one token of the burst-1 class; with the clock frozen nothing refills it.
        Assert.True(table.TryGetRateClass(CustomerCommandFixture.Slow, out int slowClass));
        Assert.True(session.TryTakeCustomerClass(table, slowClass, now));
        int refused = 0;
        for (int i = 0; i < AllocWarmup; i++)
        {
            if (!session.TryTakeCustomerClass(table, slowClass, now)) refused++;
        }

        refused = 0;
        long before = ThreadAllocation.Begin();
        for (int i = 0; i < AllocIterations; i++)
        {
            if (table.TryGetRateClass(CustomerCommandFixture.Slow, out int rc) && !session.TryTakeCustomerClass(table, rc, now))
                refused++;
        }
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        Assert.Equal(AllocIterations, refused);
        Assert.True(allocated == 0, $"refusing {AllocIterations} requests allocated {allocated} B");
    }

    [Fact]
    public void HookCall_AllocatesNothing_ForAnOkEchoAndForAFail()
    {
        ICustomerCommandHooks hooks = new CustomerCommandFixture();
        var buf = new CustomerCommandBuffers();
        byte[] payload = Pattern(64);
        int oks = 0;
        int fails = 0;

        // The engine's per-request sequence around the call: copy the state, build the context
        // and reply over the engine buffers, call the hook, read each push back out.
        for (int i = 0; i < AllocWarmup; i++)
        {
            oks += RunHook(hooks, buf, CustomerCommandFixture.Echo, payload, out _);
            fails += RunHook(hooks, buf, CustomerCommandFixture.CustomFailure, payload, out _);
        }

        oks = 0;
        fails = 0;
        long before = ThreadAllocation.Begin();
        for (int i = 0; i < AllocIterations; i++)
        {
            oks += RunHook(hooks, buf, CustomerCommandFixture.Echo, payload, out _);
            fails += RunHook(hooks, buf, CustomerCommandFixture.CustomFailure, payload, out _);
        }
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        Assert.Equal(AllocIterations, oks);
        Assert.Equal(0, fails);
        Assert.True(allocated == 0, $"{AllocIterations} Ok and {AllocIterations} Fail hook calls allocated {allocated} B");

        // And the Ok call did what the echo promises.
        Assert.Equal(1, RunHook(hooks, buf, CustomerCommandFixture.Echo, payload, out int responseLength));
        Assert.Equal(payload.Length, responseLength);
        Assert.Equal(payload, buf.Response.AsSpan(0, responseLength).ToArray());
    }

    /// <summary>One hook call over the buffers; 1 when the outcome was ok, 0 otherwise. Allocation-free.</summary>
    private static int RunHook(ICustomerCommandHooks hooks, CustomerCommandBuffers buf, uint opcode, byte[] payload, out int responseLength)
    {
        Buffer.BlockCopy(buf.State, 0, buf.Scratch, 0, CommandLimits.SessionStateBytes);
        var context = new CommandContext("u-alloc", "c-alloc", 3, true, default(Vec3), ContentDatabase.Empty, buf.Scratch);
        var reply = new CommandReply(buf.Response, buf.PushBuffer, CommandLimits.MaxPushes);

        CommandOutcome outcome = hooks.Handle(opcode, payload, in context, ref reply);
        responseLength = reply.ResponseLength;
        if (!outcome.IsOk) return 0;

        for (int i = 0; i < reply.PushCount; i++)
        {
            if (!reply.TryGetPush(i, out uint pushOpcode, out ReadOnlySpan<byte> pushPayload)) return 0;
            if (pushOpcode < GameplayOpcodes.FirstCustomerPush) return 0;
            pushPayload.CopyTo(new Span<byte>(buf.PushCopy, i * CommandLimits.MaxPushPayload, pushPayload.Length));
        }

        Buffer.BlockCopy(buf.Scratch, 0, buf.State, 0, CommandLimits.SessionStateBytes);
        return 1;
    }

    [Fact]
    public void CustomerMetrics_AllocateNothing_WhenRecorded()
    {
        using var metrics = new GameMetrics("map_alloc", $"test.{Guid.NewGuid():N}");

        for (int i = 0; i < AllocWarmup; i++) RecordAll(metrics);

        long receivedBefore = metrics.CustomerCommandsReceived;
        long before = ThreadAllocation.Begin();
        for (int i = 0; i < AllocIterations; i++) RecordAll(metrics);
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        Assert.Equal(AllocIterations, metrics.CustomerCommandsReceived - receivedBefore);
        Assert.True(allocated == 0, $"recording customer metrics {AllocIterations} times allocated {allocated} B");
    }

    private static void RecordAll(GameMetrics metrics)
    {
        metrics.RecordCustomerCommandReceived();
        metrics.RecordCustomerCommandAccepted();
        metrics.RecordCustomerCommandRejected(GameplayErrors.RateLimited);
        metrics.RecordCustomerCommandRejected(CustomerCommandFixture.CustomErrorCode);
        metrics.RecordCustomerCommandDuration(0.5);
    }

    // ───────────────────────────── helpers ─────────────────────────────

    /// <summary>A configurable hook set for boot-table tests. Registers opcode 1010 by default.</summary>
    private sealed class TableHooks : ICustomerCommandHooks
    {
        public Func<uint, bool> Registered { get; set; } = opcode => opcode == 1010;
        public Func<uint, int> Class { get; set; } = _ => 0;
        public Func<int, (int Burst, int Refill)> Limit { get; set; } = _ => (5, 60);

        public bool IsRegistered(uint opcode) => Registered(opcode);

        public int RateClass(uint opcode) => Class(opcode);

        public void RateLimit(int rateClass, out int burst, out int refillPerMinute)
        {
            (burst, refillPerMinute) = Limit(rateClass);
        }

        public CommandOutcome Handle(uint opcode, ReadOnlySpan<byte> payload, in CommandContext context, ref CommandReply reply) =>
            CommandOutcome.Ok;
    }

    private sealed class RecordingLogger : ILogger
    {
        private readonly List<LogLevel> _levels = new();

        public int Count(LogLevel level) => _levels.Count(l => l == level);

        public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;

        public bool IsEnabled(LogLevel logLevel) => true;

        public void Log<TState>(LogLevel logLevel, EventId eventId, TState state, Exception? exception,
            Func<TState, Exception?, string> formatter) => _levels.Add(logLevel);
    }
}
