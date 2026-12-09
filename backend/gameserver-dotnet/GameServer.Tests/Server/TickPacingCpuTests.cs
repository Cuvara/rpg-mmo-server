using System.Diagnostics;
using System.Runtime.InteropServices;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Components;
using Xunit.Abstractions;
using GameServer.World;
using GameServer.Server;

namespace GameServer.Tests.Server;

/// <summary>Timing tests measure wake-up jitter and CPU, so they run alone.</summary>
[CollectionDefinition(Name, DisableParallelization = true)]
public sealed class TickPacingTimingCollection
{
    public const string Name = "TickPacingTiming";
}

/// <summary>
/// CPU cost of the tick thread's wait on an idle world at 60 Hz. The wait is a coarse
/// sleep plus a bounded spin, so its CPU cost per tick is the spin: a regression that spins
/// for the whole residual (or for ~2 ms, as <c>SpinOnce(sleep1Threshold: -1)</c> after a
/// truncated millisecond sleep did) shows up here and nowhere in the pacing tests.
///
/// <para>Set <c>TICK_CPU_BENCH_TICKS</c> (default 600, one 10 s run) to 2000 or more for a
/// reference measurement; the result is written to the test output as
/// <c>cpu_us_per_tick</c>. The ceiling is generous (an idle tick plus the bounded spin is
/// well below it) so a noisy shared runner does not flake, while a spin of 1-2 ms does fail.</para>
/// </summary>
[Collection(TickPacingTimingCollection.Name)]
public class TickPacingCpuTests
{
    private const int BaseHz = 60;
    private const int WarmupTicks = BaseHz;
    private const double MaxCpuMsPerTick = 0.8;
    private const int MaxWindows = 3;

    private readonly ITestOutputHelper _output;
    public TickPacingCpuTests(ITestOutputHelper output) => _output = output;

    /// <summary>
    /// CPU consumed so far by the CALLING thread, read without allocating. Process-wide CPU
    /// (<c>Process.TotalProcessorTime</c>) also bills every other thread in the test host (KCP
    /// update threads, servers or timers left by earlier test classes, the GC), so it cannot
    /// tell a spin in the tick loop from noise next door. The simulation phase runs ON the tick
    /// thread, so reading this clock there measures the tick loop and nothing else.
    ///
    /// <para>Windows: <c>QueryThreadCycleTime</c>, not <c>GetThreadTimes</c>. GetThreadTimes is
    /// charged per scheduler quantum (~15.6 ms): a thread that wakes every 16 ms for well under a
    /// millisecond reads 0 over a 10 s window (measured: cpu_us_per_tick=0.0), which would also
    /// hide a spin. The cycle counter is exact; its unit is converted to milliseconds with a rate
    /// calibrated against <see cref="Stopwatch"/> (<see cref="UnitsPerMs"/>). Linux and macOS:
    /// <c>clock_gettime(CLOCK_THREAD_CPUTIME_ID)</c>, 100 ns units. Any other platform reports
    /// <see cref="Source"/> = "process" and the test falls back to process CPU.</para>
    /// </summary>
    private static class ThreadCpuClock
    {
        // Linux CLOCK_THREAD_CPUTIME_ID; macOS uses 16.
        private const int LinuxThreadCpuTimeId = 3;
        private const int MacThreadCpuTimeId = 16;

        public static readonly string Source = DetectSource();

        public static bool IsSupported => Source != "process";

        /// <summary>Clock units per millisecond of CPU; valid after <see cref="Calibrate"/>.</summary>
        public static double UnitsPerMs { get; private set; } = 10_000.0;

        [StructLayout(LayoutKind.Sequential)]
        private struct Timespec { public long Seconds; public long Nanoseconds; }

        [DllImport("kernel32.dll")]
        private static extern IntPtr GetCurrentThread();

        [DllImport("kernel32.dll", SetLastError = true)]
        private static extern bool QueryThreadCycleTime(IntPtr thread, out ulong cycles);

        [DllImport("libc", EntryPoint = "clock_gettime", SetLastError = true)]
        private static extern int ClockGetTime(int clockId, out Timespec ts);

        private static string DetectSource()
        {
            try
            {
                if (OperatingSystem.IsWindows()) return Read() >= 0 ? "thread-cycles-win" : "process";
                if (OperatingSystem.IsLinux() || OperatingSystem.IsMacOS()) return Read() >= 0 ? "thread-posix" : "process";
            }
            catch (Exception e) when (e is DllNotFoundException or EntryPointNotFoundException)
            {
            }
            return "process";
        }

        /// <summary>Current thread's CPU in clock units, or -1 when unavailable.</summary>
        public static long Read()
        {
            if (OperatingSystem.IsWindows())
            {
                return QueryThreadCycleTime(GetCurrentThread(), out ulong cycles) ? (long)cycles : -1;
            }
            if (OperatingSystem.IsLinux() || OperatingSystem.IsMacOS())
            {
                int id = OperatingSystem.IsMacOS() ? MacThreadCpuTimeId : LinuxThreadCpuTimeId;
                return ClockGetTime(id, out Timespec ts) == 0
                    ? ts.Seconds * 10_000_000L + ts.Nanoseconds / 100
                    : -1;
            }
            return -1;
        }

        /// <summary>
        /// Windows only: measure cycles per millisecond by spinning the calling thread. Cycles
        /// only accrue while the thread runs but the wall clock keeps going when it is preempted,
        /// so a disturbed spin UNDER-reads the rate. The maximum of several short spins is the
        /// closest to the true rate, and a low rate can only overstate CPU (a conservative error).
        /// </summary>
        public static void Calibrate()
        {
            if (!OperatingSystem.IsWindows() || !IsSupported) return;
            double best = 0;
            for (int i = 0; i < 8; i++)
            {
                long c0 = Read();
                long t0 = Stopwatch.GetTimestamp();
                while (Stopwatch.GetTimestamp() - t0 < Stopwatch.Frequency / 50) { }
                long c1 = Read();
                long t1 = Stopwatch.GetTimestamp();
                double wallMs = (t1 - t0) * 1000.0 / Stopwatch.Frequency;
                best = Math.Max(best, (c1 - c0) / wallMs);
            }
            UnitsPerMs = best;
        }
    }

    private sealed class Counter : ISimulationPhase
    {
        public long Count;
        public long FirstStamp, LastStamp;

        /// <summary>The tick thread's own CPU (<see cref="ThreadCpuClock"/> units) as of the latest tick; 0 until measured.</summary>
        public long TickThreadCpu;

        /// <summary>Set before the loop starts; when false the phase reads no thread clock.</summary>
        public bool ReadThreadCpu;

        public void Tick(ulong currentTick)
        {
            // Publish the thread CPU BEFORE the count: a reader that sees count N then reads a
            // CPU value taken at tick N or a tick later, which is 1 tick of error in a window
            // of hundreds.
            if (ReadThreadCpu) Volatile.Write(ref TickThreadCpu, ThreadCpuClock.Read());
            long n = Interlocked.Increment(ref Count);
            if (n == 1) FirstStamp = Stopwatch.GetTimestamp();
            LastStamp = Stopwatch.GetTimestamp();
        }
    }

    [Fact]
    public void IdleTickLoop_CpuPerTick_IsBounded()
    {
        int ticks = int.TryParse(Environment.GetEnvironmentVariable("TICK_CPU_BENCH_TICKS"), out var n) && n > 0 ? n : 600;

        using var world = new EcsWorld();
        var counter = new Counter { ReadThreadCpu = ThreadCpuClock.IsSupported };
        bool perThread = counter.ReadThreadCpu;
        string cpuSource = ThreadCpuClock.Source;
        ThreadCpuClock.Calibrate();
        double unitsPerMs = ThreadCpuClock.UnitsPerMs;
        var loop = new TickLoop(
            world, new InputHandler(world, NullLogger.Instance), new ConnectionManager(),
            BaseHz, GameConstants.DefaultAoiRadius, NullLogger.Instance, simulationPhase: counter);

        // Start from a settled heap: garbage and finalizers left by earlier test classes would
        // otherwise be collected inside the first window and billed to the tick loop.
        GC.Collect();
        GC.WaitForPendingFinalizers();

        using var cts = new CancellationTokenSource();
        var run = loop.RunAsync(cts.Token);
        using var proc = Process.GetCurrentProcess();

        WaitForCount(counter, WarmupTicks);

        // CPU is the tick thread's own (see ThreadCpuClock), so threads left running by earlier
        // test classes are not billed to it; only where no per-thread clock exists does the
        // window fall back to process CPU (cpu_source=process in the output). Wake-up timing is
        // still shared with everything else on the host: another process (a parallel build,
        // another agent's test run) can steal the core for longer than the 3 % pacing tolerance.
        // That noise is one-sided and transient. A spin regression is not: it burns the same
        // CPU in EVERY window. So the loop measures up to MaxWindows consecutive windows and
        // passes on the first one that holds both bounds; a real regression fails all of them
        // (every window is reported), a disturbed window does not fail the run. Both bounds
        // are applied unchanged to the window that passes.
        var results = new List<string>();
        bool passed = false;
        for (int window = 0; window < MaxWindows && !passed; window++)
        {
            long c0 = Interlocked.Read(ref counter.Count);
            long threadCpu0 = Volatile.Read(ref counter.TickThreadCpu);
            TimeSpan procCpu0 = TimeSpan.Zero;
            if (!perThread) { proc.Refresh(); procCpu0 = proc.TotalProcessorTime; }
            long t0 = Stopwatch.GetTimestamp();

            WaitForCount(counter, c0 + ticks);
            long c1 = Interlocked.Read(ref counter.Count);
            long threadCpu1 = Volatile.Read(ref counter.TickThreadCpu);
            TimeSpan procCpu1 = TimeSpan.Zero;
            if (!perThread) { proc.Refresh(); procCpu1 = proc.TotalProcessorTime; }
            long t1 = Stopwatch.GetTimestamp();

            long measured = c1 - c0;
            double cpuMs = perThread
                ? (threadCpu1 - threadCpu0) / unitsPerMs
                : (procCpu1 - procCpu0).TotalMilliseconds;
            double cpuMsPerTick = cpuMs / measured;
            double wallMsPerTick = (t1 - t0) * 1000.0 / Stopwatch.Frequency / measured;
            string line =
                $"window={window} os={Environment.OSVersion.Platform} cpu_source={cpuSource} units_per_ms={unitsPerMs:F0} ticks={measured} " +
                $"wall_ms_per_tick={wallMsPerTick:F3} cpu_us_per_tick={cpuMsPerTick * 1000:F1}";
            _output.WriteLine(line);
            results.Add(line);

            double nominalMs = 1000.0 / BaseHz;
            passed = wallMsPerTick >= nominalMs * 0.97 && wallMsPerTick <= nominalMs * 1.03
                     && cpuMsPerTick < MaxCpuMsPerTick;
        }

        cts.Cancel();
        run.Wait(TimeSpan.FromSeconds(5));

        Assert.True(passed,
            $"no window of {ticks} ticks held 60 Hz within 3 % and under {MaxCpuMsPerTick} ms CPU per tick " +
            $"on an idle world (a spin regression fails every window):{Environment.NewLine}" +
            string.Join(Environment.NewLine, results));
    }

    private static void WaitForCount(Counter c, long target)
    {
        var sw = Stopwatch.StartNew();
        while (Interlocked.Read(ref c.Count) < target)
        {
            Assert.True(sw.Elapsed < TimeSpan.FromMinutes(5), "tick loop stalled");
            Thread.Sleep(20);
        }
    }
}
