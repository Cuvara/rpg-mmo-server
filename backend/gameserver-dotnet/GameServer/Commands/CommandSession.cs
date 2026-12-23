using System.Diagnostics;
using System.Threading.Channels;
using GameServer.Net;
using RpgMmo.Wire.V1;

namespace GameServer.Commands;

/// <summary>
/// Limits of the gameplay command channel (ADR-30), per connection. Every number here is a
/// placeholder pending measurement of real client behaviour; each is documented in
/// <c>docs/API.md</c> ("Command channel").
/// </summary>
public static class CommandLimits
{
    /// <summary>
    /// Token bucket size: how many commands a connection may send back to back. A UI that
    /// opens the inventory and equips a few items in one gesture stays inside it.
    /// </summary>
    public const int BurstCapacity = 10;

    /// <summary>Token bucket refill, commands per second, sustained.</summary>
    public const double RefillPerSecond = 5.0;

    /// <summary>
    /// Admitted commands that may wait for the connection's worker. Commands run one at a time
    /// per connection, in arrival order, so a character's inventory is never mutated by two
    /// requests at once; a request that finds the queue full is answered <c>rate_limited</c>.
    /// </summary>
    public const int MaxQueued = 8;

    /// <summary>
    /// Pick-up range (world units, 3D distance feet to item) for opcode 2. Generous next to the
    /// melee range because the client sees the item where the server last told it, up to a
    /// snapshot interval ago.
    /// </summary>
    public const float PickupRange = 3.0f;

    /// <summary>
    /// Attempts at a grant whose outcome is unknown (an I/O failure rather than a refusal).
    /// Safe to repeat: the grant id makes the store idempotent.
    /// </summary>
    public const int GrantAttempts = 3;

    // ───────── Customer commands (ADR-36 decision 3). Proposed placeholders, none measured. ─────────

    /// <summary>Largest request payload of a customer command, bytes.</summary>
    public const int MaxRequestPayload = 4096;

    /// <summary>Largest response payload of a customer command, bytes (the response buffer length).</summary>
    public const int MaxResponsePayload = 4096;

    /// <summary>Most pushes one customer command may send.</summary>
    public const int MaxPushes = 4;

    /// <summary>Largest payload of one customer push, bytes.</summary>
    public const int MaxPushPayload = 4096;

    /// <summary>Bytes of customer session state per connection.</summary>
    public const int SessionStateBytes = 256;

    /// <summary>Rate classes a customer command may use (0 to RateClasses - 1).</summary>
    public const int RateClasses = 8;

    /// <summary>Engine ceiling of a rate class's refill, tokens per minute (the shared bucket's 5 per second).</summary>
    public const int ClassRefillCeilingPerMinute = 300;

    /// <summary>A customer handler that runs longer than this is logged at Warning, at most once per minute per opcode.</summary>
    public const double HandlerWarnMilliseconds = 5.0;
}

/// <summary>
/// Per-connection buffers of customer commands (ADR-36 decision 2). Allocated once, with the
/// connection's first customer command, and reused. Touched only by the connection's worker.
/// </summary>
internal sealed class CustomerCommandBuffers
{
    /// <summary>Header table size of the push buffer: one 12-byte record per push (see <c>CommandReply</c>).</summary>
    private const int PushHeaderBytes = 12;

    /// <summary>The committed session state.</summary>
    public readonly byte[] State = new byte[CommandLimits.SessionStateBytes];

    /// <summary>The scratch copy the handler writes; copied into <see cref="State"/> after an accepted outcome.</summary>
    public readonly byte[] Scratch = new byte[CommandLimits.SessionStateBytes];

    /// <summary>The response buffer handed to the handler.</summary>
    public readonly byte[] Response = new byte[CommandLimits.MaxResponsePayload];

    /// <summary>The push storage handed to the handler.</summary>
    public readonly byte[] PushBuffer =
        new byte[CommandLimits.MaxPushes * PushHeaderBytes + CommandLimits.MaxPushes * CommandLimits.MaxPushPayload];

    /// <summary>Engine-owned copies of the checked pushes, one <see cref="CommandLimits.MaxPushPayload"/> slot each.</summary>
    public readonly byte[] PushCopy = new byte[CommandLimits.MaxPushes * CommandLimits.MaxPushPayload];

    /// <summary>Opcode of each checked push.</summary>
    public readonly uint[] PushOpcodes = new uint[CommandLimits.MaxPushes];

    /// <summary>Payload length of each checked push.</summary>
    public readonly int[] PushLengths = new int[CommandLimits.MaxPushes];
}

/// <summary>
/// A token bucket over the monotonic clock. Single-threaded: only the owning connection's
/// read loop takes from it.
/// </summary>
public sealed class TokenBucket
{
    private readonly double _capacity;
    private readonly double _refillPerTick;
    private double _tokens;
    private long _last;

    /// <summary>Builds a full bucket.</summary>
    /// <param name="capacity">Maximum tokens (burst).</param>
    /// <param name="refillPerSecond">Tokens added per second.</param>
    /// <param name="now">Current <see cref="Stopwatch.GetTimestamp"/> value.</param>
    public TokenBucket(int capacity, double refillPerSecond, long now)
    {
        _capacity = capacity;
        _refillPerTick = refillPerSecond / Stopwatch.Frequency;
        _tokens = capacity;
        _last = now;
    }

    /// <summary>Take one token at <paramref name="now"/> (a <see cref="Stopwatch"/> timestamp). False when empty.</summary>
    public bool TryTake(long now)
    {
        if (now > _last)
        {
            _tokens = Math.Min(_capacity, _tokens + (now - _last) * _refillPerTick);
            _last = now;
        }

        if (_tokens < 1.0) return false;
        _tokens -= 1.0;
        return true;
    }
}

/// <summary>
/// One connection's command-channel state: its rate-limit bucket and the ordered queue its
/// worker drains. Created with the connection, inert until the first command.
/// </summary>
public sealed class CommandSession
{
    private TokenBucket? _bucket;
    private Channel<CommandRequest>? _queue;
    private int _workerStarted;

    /// <summary>Rate-limit a request at <paramref name="now"/>. Read loop only.</summary>
    public bool TryAdmit(long now)
    {
        _bucket ??= new TokenBucket(CommandLimits.BurstCapacity, CommandLimits.RefillPerSecond, now);
        return _bucket.TryTake(now);
    }

    /// <summary>
    /// Queue an admitted request for the worker, starting the worker on first use. False when
    /// <see cref="CommandLimits.MaxQueued"/> requests are already waiting.
    /// </summary>
    public bool TryEnqueue(CommandRequest request, Func<ChannelReader<CommandRequest>, Task> startWorker)
    {
        _queue ??= Channel.CreateBounded<CommandRequest>(new BoundedChannelOptions(CommandLimits.MaxQueued)
        {
            FullMode = BoundedChannelFullMode.Wait,
            SingleReader = true,
            SingleWriter = true,
        });

        if (!_queue.Writer.TryWrite(request)) return false;
        if (Interlocked.Exchange(ref _workerStarted, 1) == 0)
        {
            ChannelReader<CommandRequest> reader = _queue.Reader;
            _ = Task.Run(() => startWorker(reader));
        }
        return true;
    }

    /// <summary>
    /// <see cref="TryEnqueue(CommandRequest, Func{ChannelReader{CommandRequest}, Task})"/> without a
    /// per-call closure: the worker delegate is built only when the worker starts. Read loop only.
    /// </summary>
    internal bool TryEnqueue(CommandRequest request, CommandRouter router, Connection conn)
    {
        _queue ??= Channel.CreateBounded<CommandRequest>(new BoundedChannelOptions(CommandLimits.MaxQueued)
        {
            FullMode = BoundedChannelFullMode.Wait,
            SingleReader = true,
            SingleWriter = true,
        });

        if (!_queue.Writer.TryWrite(request)) return false;
        if (Interlocked.Exchange(ref _workerStarted, 1) == 0)
        {
            ChannelReader<CommandRequest> reader = _queue.Reader;
            _ = Task.Run(() => router.RunWorkerAsync(conn, reader));
        }
        return true;
    }

    private TokenBucket[]? _classBuckets;
    private CustomerCommandTable? _classBucketsTable;
    private CustomerCommandBuffers? _customerBuffers;

    /// <summary>
    /// Take a token from the rate-class bucket of this connection. The eight buckets are
    /// allocated with the first customer command and reused; they are rebuilt only when a test
    /// swaps the table. Read loop only.
    /// </summary>
    internal bool TryTakeCustomerClass(CustomerCommandTable table, int rateClass, long now)
    {
        if (_classBuckets == null || !ReferenceEquals(_classBucketsTable, table))
        {
            var buckets = new TokenBucket[CommandLimits.RateClasses];
            for (int c = 0; c < buckets.Length; c++)
                buckets[c] = new TokenBucket(table.Burst[c], table.RefillPerMinute[c] / 60.0, now);
            _classBuckets = buckets;
            _classBucketsTable = table;
        }

        return _classBuckets[rateClass].TryTake(now);
    }

    /// <summary>The worker's customer buffers, allocated on first use. Worker only.</summary>
    internal CustomerCommandBuffers CustomerBuffers => _customerBuffers ??= new CustomerCommandBuffers();
}
