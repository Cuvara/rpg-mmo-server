using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Tests.Infrastructure;
using Microsoft.Extensions.Logging;

namespace GameServer.Tests.Net;

/// <summary>
/// The graceful-leave teardown order: the read loop's own handler closes the connection,
/// the connection handler disposes it, and only then does the read loop resume.
/// </summary>
/// <remarks>
/// Found by the I4 churn matrix (run <c>churn-i4-c2-graceful-20261209T130605Z</c>): three of the
/// four graceful leaves that reached the server logged
/// <c>Read loop error ... ObjectDisposedException: The CancellationTokenSource has been disposed</c>,
/// because the read loop's condition read <c>_cts.Token</c> after <c>Dispose()</c> had freed the
/// source. The leave itself still completed, so only the log said anything was wrong.
/// </remarks>
public class ConnectionGracefulLeaveTests
{
    private sealed class StreamTransport(Stream stream) : ITransportConnection
    {
        public Stream Stream { get; } = stream;
        public string RemoteEndPoint => "test";
        public void Close() { }
        public void Dispose() { }
    }

    /// <summary>
    /// A handler that closes and disposes its own connection (what MsgDisconnect plus the
    /// connection handler's finally amount to) must let the read loop end without an error.
    /// </summary>
    [Theory]
    [InlineData(WireEncoding.Proto)]
    [InlineData(WireEncoding.Json)]
    public async Task ReadLoop_EndsCleanly_WhenHandlerClosesAndDisposesTheConnection(WireEncoding enc)
    {
        byte[] frame = WireProtocol.Encode(WireProtocol.NewEmptyEnvelope(MsgType.Disconnect, enc));
        var logger = new CapturingLogger();
        var conn = new Connection("leaver", new StreamTransport(new MemoryStream(frame)), logger, enc);
        int handled = 0;

        await conn.ReadLoopAsync((c, _) =>
        {
            handled++;
            c.MarkLeft();
            c.Close();
            c.Dispose();
            return Task.CompletedTask;
        });

        Assert.Equal(1, handled);
        Assert.True(conn.Left);
        Assert.False(logger.Entries.Any(e => e.Level >= LogLevel.Warning),
            logger.Explain("The read loop logged a warning after a graceful leave."));
    }

    /// <summary>
    /// A write stream that closes and disposes its own connection during the first write: the
    /// write loop is mid-frame when another path tears the connection down.
    /// </summary>
    private sealed class DisposingOnWriteStream : MemoryStream
    {
        public Connection? Owner;
        private int _writes;
        public int Writes => Volatile.Read(ref _writes);

        public override Task WriteAsync(byte[] buffer, int offset, int count, CancellationToken ct) =>
            WriteAsync(buffer.AsMemory(offset, count), ct).AsTask();

        public override ValueTask WriteAsync(ReadOnlyMemory<byte> buffer, CancellationToken ct = default)
        {
            if (Interlocked.Increment(ref _writes) == 1 && Owner is { } c)
            {
                c.Close();
                c.Dispose();
            }
            // The bytes are written whatever the token says: a peer socket does not cancel a
            // write that has already started, and the loop must reach its next token read.
            return base.WriteAsync(buffer, CancellationToken.None);
        }
    }

    /// <summary>
    /// The supersede path closes and disposes the old connection while its write loop is
    /// still writing (I4 run <c>churn-i4-lc2-jitter-abrupt-20261209T142616Z</c> logged
    /// <c>Write loop error ... ObjectDisposedException</c> 4 times). The write loop must end on
    /// the cancelled token, not throw from a disposed source.
    /// </summary>
    [Fact]
    public async Task WriteLoop_EndsCleanly_WhenTheConnectionIsDisposedMidWrite()
    {
        var stream = new DisposingOnWriteStream();
        var logger = new CapturingLogger();
        var conn = new Connection("superseded", new StreamTransport(stream), logger, WireEncoding.Proto);
        stream.Owner = conn;

        conn.Send(WireProtocol.NewEmptyEnvelope(MsgType.Pong, WireEncoding.Proto));
        conn.Send(WireProtocol.NewEmptyEnvelope(MsgType.Pong, WireEncoding.Proto));

        await conn.WriteLoopAsync().WaitAsync(TimeSpan.FromSeconds(10));

        Assert.True(stream.Writes >= 1, $"the write loop never wrote (writes={stream.Writes})");

        Assert.False(logger.Entries.Any(e => e.Level >= LogLevel.Warning),
            logger.Explain("The write loop logged a warning when its connection was disposed mid-write."));
    }
}
