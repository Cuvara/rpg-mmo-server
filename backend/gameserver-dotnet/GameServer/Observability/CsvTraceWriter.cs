using System.Globalization;
using System.Text;

namespace GameServer.Observability;

/// <summary>
/// The shared machinery of the opt-in diagnostic CSV traces (#473): a fixed ring of row
/// structs filled under a short lock, and a background thread that formats and flushes them.
/// </summary>
/// <remarks>
/// <para><b>Producers never wait and never allocate.</b> <see cref="Record"/> copies one struct
/// into a preallocated ring under a lock held only for that copy. A full ring drops the NEW
/// row and counts it (<see cref="RowsDropped"/>); the ring never grows. That makes
/// <see cref="Record"/> safe to call from a writer task, a sampler thread, or code that already
/// holds another short lock (a KCP session lock), as long as that code may take this one.</para>
///
/// <para><b>All formatting and I/O happen on the flush thread</b>, every
/// <see cref="FlushIntervalMs"/>, through a reused line buffer. A failed write stops the trace
/// (<see cref="Failure"/>) and every later row counts as dropped.</para>
/// </remarks>
/// <typeparam name="TRow">The row struct. Raw values only; conversion happens in <see cref="WriteRow"/>.</typeparam>
public abstract class CsvTraceWriter<TRow> : IDisposable where TRow : struct
{
    /// <summary>
    /// Rows the ring holds between flushes. 65 536 rows is ~70 s of 3 clients at 15 Hz with
    /// the flusher stalled entirely, or ~22 s at 200 clients.
    /// </summary>
    public const int DefaultCapacity = 1 << 16;

    /// <summary>Flush cadence of the background thread.</summary>
    public const int FlushIntervalMs = 250;

    private readonly TRow[] _ring;
    private readonly TRow[] _batch;
    private readonly object _lock = new();
    private int _head;
    private int _count;
    private long _rowsAccepted;
    private long _rowsDropped;
    private long _rowsWritten;
    private volatile string? _failure;

    private readonly TextWriter _writer;
    private readonly char[] _line = new char[512];
    private readonly Thread? _flusher;
    private readonly ManualResetEventSlim _stop = new(false);
    private int _disposed;

    /// <summary>
    /// A trace over <paramref name="writer"/>: writes <paramref name="header"/> and, when
    /// <paramref name="startFlusher"/>, starts the flush thread named <paramref name="threadName"/>.
    /// Without the thread, rows reach the writer only through <see cref="FlushPending"/> and
    /// <see cref="Dispose"/> (deterministic tests).
    /// </summary>
    protected CsvTraceWriter(TextWriter writer, string header, int capacity, bool startFlusher, string? path,
        string threadName)
    {
        if (capacity <= 0) throw new ArgumentOutOfRangeException(nameof(capacity));
        // Pin the origin before any row can be stamped. Program.cs touches it first anyway;
        // without this, a host that did not would get its origin at the first flush and
        // every earlier stamp would read negative.
        _ = ProcessClock.Origin;
        _writer = writer;
        Path = path;
        _ring = new TRow[capacity];
        _batch = new TRow[capacity];
        _writer.Write(header);
        _writer.Write('\n');
        _writer.Flush();
        if (startFlusher)
        {
            _flusher = new Thread(FlushLoop) { IsBackground = true, Name = threadName };
            _flusher.Start();
        }
    }

    /// <summary>
    /// Create (truncate) <paramref name="path"/> for writing. Throws when the file cannot be
    /// opened, so a bad path fails at startup rather than producing an empty trace nobody notices.
    /// </summary>
    protected static TextWriter OpenFile(string path)
    {
        var fs = new FileStream(path, FileMode.Create, FileAccess.Write, FileShare.Read, 64 * 1024);
        return new StreamWriter(fs, new UTF8Encoding(encoderShouldEmitUTF8Identifier: false), 64 * 1024)
        {
            NewLine = "\n",
        };
    }

    /// <summary>The trace file's path, or null for a writer-backed (test) trace.</summary>
    public string? Path { get; }

    /// <summary>Rows dropped because the ring was full or the file failed.</summary>
    public long RowsDropped => Interlocked.Read(ref _rowsDropped);

    /// <summary>Rows written to the file so far.</summary>
    public long RowsWritten => Interlocked.Read(ref _rowsWritten);

    /// <summary>Rows accepted into the ring so far (written, pending or lost to a later file failure).</summary>
    internal long RowsAccepted => Interlocked.Read(ref _rowsAccepted);

    /// <summary>Why writing stopped (an I/O error), or null while healthy.</summary>
    public string? Failure => _failure;

    /// <summary>
    /// Record one row. Any thread; never blocks on I/O, never allocates, never throws. Takes
    /// only this trace's short ring lock.
    /// </summary>
    public void Record(in TRow row)
    {
        lock (_lock)
        {
            if (_count == _ring.Length || _failure != null)
            {
                _rowsDropped++;
                return;
            }
            int slot = _head + _count;
            if (slot >= _ring.Length) slot -= _ring.Length;
            _ring[slot] = row;
            _count++;
            _rowsAccepted++;
        }
    }

    private void FlushLoop()
    {
        while (!_stop.Wait(FlushIntervalMs)) FlushPending();
    }

    /// <summary>Write every recorded row to the file and flush it. Flusher thread or tests.</summary>
    internal void FlushPending()
    {
        lock (_writer)
        {
            int n;
            lock (_lock)
            {
                n = _count;
                int first = Math.Min(n, _ring.Length - _head);
                Array.Copy(_ring, _head, _batch, 0, first);
                if (n > first) Array.Copy(_ring, 0, _batch, first, n - first);
                // Release any references (user ids) the ring was holding.
                Array.Clear(_ring, _head, first);
                if (n > first) Array.Clear(_ring, 0, n - first);
                _head = (_head + n) % _ring.Length;
                _count = 0;
            }
            if (n == 0 || _failure != null)
            {
                if (_failure != null) Interlocked.Add(ref _rowsDropped, n);
                return;
            }

            try
            {
                for (int i = 0; i < n; i++) WriteRow(_writer, _line, in _batch[i]);
                _writer.Flush();
                Interlocked.Add(ref _rowsWritten, n);
            }
            catch (Exception ex) when (ex is IOException or ObjectDisposedException or UnauthorizedAccessException)
            {
                _failure = ex.Message;
                Interlocked.Add(ref _rowsDropped, n);
            }
            Array.Clear(_batch, 0, n);
        }
    }

    /// <summary>
    /// Format one row, newline included, onto <paramref name="writer"/>. Flush thread only;
    /// <paramref name="line"/> is a reused 512-char scratch buffer.
    /// </summary>
    protected abstract void WriteRow(TextWriter writer, char[] line, in TRow row);

    /// <summary>A string field, quoted with quotes doubled only if it holds a CSV metacharacter. Null or empty writes nothing.</summary>
    protected static void WriteCsvString(TextWriter writer, string? value)
    {
        if (string.IsNullOrEmpty(value)) return;
        if (value.AsSpan().IndexOfAny(",\"\n\r") < 0)
        {
            writer.Write(value);
            return;
        }
        writer.Write('"');
        foreach (char c in value)
        {
            if (c == '"') writer.Write('"');
            writer.Write(c);
        }
        writer.Write('"');
    }

    /// <summary>A Stopwatch timestamp as microseconds since <see cref="ProcessClock.Origin"/>; 0 (never recorded) is -1.</summary>
    protected static long Us(long timestamp) => timestamp == 0 ? -1 : ProcessClock.ToMicroseconds(timestamp);

    /// <summary>Append <paramref name="v"/> at <paramref name="p"/>, invariant culture.</summary>
    protected static void Long(Span<char> b, ref int p, long v)
    {
        v.TryFormat(b[p..], out int w, default, CultureInfo.InvariantCulture);
        p += w;
    }

    /// <summary>Append <paramref name="v"/> at <paramref name="p"/>, invariant culture.</summary>
    protected static void ULong(Span<char> b, ref int p, ulong v)
    {
        v.TryFormat(b[p..], out int w, default, CultureInfo.InvariantCulture);
        p += w;
    }

    /// <summary>Append an ASCII literal at <paramref name="p"/>.</summary>
    protected static void Text(Span<char> b, ref int p, string s)
    {
        s.AsSpan().CopyTo(b[p..]);
        p += s.Length;
    }

    /// <summary>Stop the flusher, write what is left and close the file. Idempotent.</summary>
    public void Dispose()
    {
        if (Interlocked.Exchange(ref _disposed, 1) != 0) return;
        _stop.Set();
        _flusher?.Join(TimeSpan.FromSeconds(5));
        FlushPending();
        try { _writer.Dispose(); } catch (IOException) { /* best effort at shutdown */ }
        _stop.Dispose();
        GC.SuppressFinalize(this);
    }
}
