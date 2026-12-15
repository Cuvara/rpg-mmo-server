using GameServer.Input;
using GameServer.Net;
using GameServer.Scaffolding;
using GameServer.Server;
using GameServer.World;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Components;
using Xunit;
using Xunit.Abstractions;

namespace GameServer.Tests.Bench;

/// <summary>
/// Retained managed memory of an idle map with the scaffolding enemies on (#557).
///
/// <para>With no player online the enemies walk to the map centre, are reaped and respawn
/// about 80 times a minute. A container's own GC rarely runs at idle without Redis (one gen0
/// collection in 40 minutes locally), so <c>docker stats</c> cannot tell garbage from retained
/// memory. This bench drives the same tick loop in process and reads
/// <see cref="GC.GetTotalMemory(bool)"/> after a forced full collection every 10 simulated
/// minutes: the slope is memory the world keeps, not garbage.</para>
///
/// <para>Expected value (stated before the run): before the enemy-id recycling fix, about
/// 1 KB per spawn, so about 80-110 KB per simulated minute (the I1 idle slope of
/// <c>rpg-gameserver-map02</c> was 0.11 MiB/min); after it, flat once the id pool is warm.
/// Control arm: the same loop with enemies off.</para>
///
/// <para>Run: <c>BENCH_IDLE_RETENTION=1 dotnet test --filter IdleEnemyRetentionBench
/// --logger "console;verbosity=detailed"</c>. Simulated minutes: <c>BENCH_IDLE_MINUTES</c>
/// (default 60).</para>
/// </summary>
public class IdleEnemyRetentionBench
{
    private const string EnvVar = "BENCH_IDLE_RETENTION";
    private const int TickRate = 15;
    private const int SampleEveryMinutes = 10;

    private readonly ITestOutputHelper _out;

    public IdleEnemyRetentionBench(ITestOutputHelper output) => _out = output;

    [SkippableTheory]
    [InlineData(true)]
    [InlineData(false)]
    public void Bench_IdleRetainedBytes(bool enemies)
    {
        Skip.If(Environment.GetEnvironmentVariable(EnvVar) != "1",
            $"Set {EnvVar}=1 to run this benchmark.");
        int minutes = int.TryParse(Environment.GetEnvironmentVariable("BENCH_IDLE_MINUTES"), out int m)
            ? m : 60;

        var world = new EcsWorld();
        using (world)
        {
            world.Gameplay.Configure(baseHz: TickRate);
            var connections = new ConnectionManager();
            var handler = new InputHandler(world, NullLogger.Instance, null, TickRate, MapBounds.Default);
            EnemySpawner? ai = enemies ? new EnemySpawner(world, TickRate, NullLogger.Instance) : null;
            var loop = new TickLoop(
                world, handler, connections, TickRate, GameConstants.DefaultAoiRadius,
                NullLogger.Instance, metrics: null,
                keyframeInterval: GameConstants.DefaultKeyframeInterval, simulationPhase: ai);

            _out.WriteLine($"arm\tenemies={enemies}\tminutes={minutes}");
            _out.WriteLine("sim_min\tretained_bytes\tdelta_kib_per_min\tenemies_alive");
            long previous = Retained();
            _out.WriteLine($"0\t{previous}\t\t{ai?.AliveCount ?? 0}");
            int ticksPerSample = SampleEveryMinutes * 60 * TickRate;
            for (int sample = 1; sample * SampleEveryMinutes <= minutes; sample++)
            {
                for (int t = 0; t < ticksPerSample; t++) loop.TickOnce();
                long now = Retained();
                double kibPerMin = (now - previous) / 1024.0 / SampleEveryMinutes;
                _out.WriteLine($"{sample * SampleEveryMinutes}\t{now}\t{kibPerMin:F1}\t{ai?.AliveCount ?? 0}");
                previous = now;
            }
            GC.KeepAlive(loop);
        }
    }

    private static long Retained()
    {
        GC.Collect(2, GCCollectionMode.Forced, blocking: true, compacting: true);
        GC.WaitForPendingFinalizers();
        return GC.GetTotalMemory(forceFullCollection: true);
    }
}
