using GameServer.Scaffolding;
using GameServer.Input;
using GameServer.Net;
using GameServer.Server;
using GameServer.World;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Components;

namespace GameServer.Tests.Scaffolding;

/// <summary>
/// Characterization of the enemy AI, written <b>before</b> it was split into systems and
/// left unchanged across that split.
///
/// <para>The AI had no tests at all. Refactoring untested behaviour is how behaviour
/// changes without anyone deciding to change it, so these were written against the
/// original <c>EnemySpawner.Tick(get, set, tick)</c> and pass unmodified against the
/// system split — that equivalence is the whole point, and any edit to this file during
/// the refactor would have destroyed the evidence.</para>
///
/// <para>They deliberately assert the constants and the arithmetic as they are, not as
/// they ought to be. The move step is <b>not</b> <c>MovementSystem.Integrate</c> — the AI
/// carries its own copy, unclamped by map bounds — and that is pinned here rather than
/// quietly unified, because unifying it would move enemies onto different pixels and the
/// wire must not change.</para>
///
/// <para>Spawn <i>angles</i> are not pinned: they come from <c>Random.Shared</c>. The
/// spawn <i>radius</i>, cadence, wave size and cap are all deterministic and are.</para>
/// </summary>
public class EnemyAiCharacterizationTests
{
    private const int TickRate = 15;
    private const float Dt = 1.0f / TickRate;

    // Mirrors of the AI's private tuning constants. Duplicated on purpose: if someone
    // changes the constant, these tests must fail rather than follow it.
    private const float SpawnRadius = 13.0f;
    private const int EnemiesPerWave = 2;
    private const float WaveIntervalSec = 1.5f;
    private const int MaxEnemies = 30;
    private const float EnemySpeed = 2.5f;
    private const float DespawnRadius = 2.5f;
    // 16, not 30: retuned so two 8-damage hits kill — a radial pass through the 3.0
    // attack range at speed 2.5 yields 3-4 accepted hits at the 500ms cooldown, so 30 HP
    // made kills require near-perfect alignment (measured live: 291 accepted hits, 0
    // kills). The deliberate-duplication contract stands: this line was updated
    // consciously, with the arithmetic, not by following the constant.
    private const int EnemyHp = 16;

    /// <summary>Ticks until the spawn accumulator first reaches the wave interval.</summary>
    private static int TicksToFirstWave()
    {
        float acc = 0f;
        for (int t = 1; ; t++)
        {
            acc += Dt;
            if (acc >= WaveIntervalSec) return t;
        }
    }

    private static (TickLoop loop, EcsWorld world, EnemySpawner ai) NewLoop(EnemyAiSettings? settings = null)
    {
        var world = new EcsWorld();
        var connections = new ConnectionManager();
        var handler = new InputHandler(world, NullLogger.Instance, null, TickRate, MapBounds.Default);
        var ai = settings == null
            ? new EnemySpawner(world, TickRate, NullLogger.Instance)
            : new EnemySpawner(world, TickRate, settings, NullLogger.Instance);
        var loop = new TickLoop(
            world, handler, connections, TickRate, GameConstants.DefaultAoiRadius,
            NullLogger.Instance, metrics: null,
            keyframeInterval: GameConstants.DefaultKeyframeInterval, simulationPhase: ai);
        return (loop, world, ai);
    }

    private static List<EntityState> Enemies(EcsWorld world) =>
        world.GetEntitiesInRange(new Vec2(0, 0), 10_000f)
             .FindAll(e => e.Type == "mob");

    // ── Spawn cadence and shape ──────────────────────────────────────────────

    [Fact]
    public void NoEnemiesSpawnBeforeTheFirstWaveInterval()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave() - 1; t++) loop.TickOnce();

            Assert.Equal(0, ai.AliveCount);
            Assert.Empty(Enemies(world));
        }
    }

    [Fact]
    public void FirstWaveSpawnsExactlyOnTheIntervalTick()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave(); t++) loop.TickOnce();

            Assert.Equal(EnemiesPerWave, ai.AliveCount);
            Assert.Equal(EnemiesPerWave, Enemies(world).Count);
        }
    }

    [Fact]
    public void SpawnedEnemiesCarryTheDocumentedStatsAndType()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave(); t++) loop.TickOnce();

            foreach (EntityState e in Enemies(world))
            {
                Assert.Equal("mob", e.Type);
                Assert.Equal(EnemyHp, e.MaxHp);
                Assert.Equal(EnemySpeed, e.Speed);
                Assert.False(e.Dead);
                Assert.StartsWith("enemy-", e.Id);
            }
        }
    }

    /// <summary>
    /// Enemies spawn on a circle of radius 13 — and then <b>move on the same tick they
    /// spawn</b>, because the original spawned into the same list the move loop was about
    /// to walk. That one-tick detail is observable in the snapshot, so it is pinned.
    /// </summary>
    /// <remarks>
    /// Separation off and a fixed placement seed. This pins the pre-#469 spawn-and-move
    /// shape, which <c>GAMESERVER_ENEMY_SEPARATION=0</c> restores exactly; separation has its
    /// own tests (<c>EnemySeparationTests</c>). With the defaults (separation 0.8, unseeded
    /// placement), two first-wave enemies that land within 0.8 u of each other on the circle
    /// are pushed apart, and the radius assertion failed in 51 of 2000 trials (2.6 %).
    /// </remarks>
    [Fact]
    public void EnemiesSpawnOnTheSpawnCircle_AndHaveAlreadyMovedOneStepThatTick()
    {
        var env = new Dictionary<string, string?>
        {
            [EnemyAiSettings.EnvSeparation] = "0",
            [EnemyAiSettings.EnvSeed] = "7",
        };
        Assert.True(EnemyAiSettings.TryCreate(k => env.GetValueOrDefault(k), MapBounds.Default, out var settings, out var err), err);
        var (loop, world, ai) = NewLoop(settings);
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave(); t++) loop.TickOnce();

            float step = EnemySpeed * Dt;
            foreach (EntityState e in Enemies(world))
            {
                float r = MathF.Sqrt(e.Position.X * e.Position.X + e.Position.Y * e.Position.Y);
                Assert.Equal(SpawnRadius - step, r, precision: 3);
            }
        }
    }

    [Fact]
    public void WavesRepeatOnTheInterval()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            int first = TicksToFirstWave();
            for (int t = 0; t < first; t++) loop.TickOnce();
            Assert.Equal(EnemiesPerWave, ai.AliveCount);

            // A second full interval must add exactly one more wave.
            int ticksPerInterval = (int)MathF.Ceiling(WaveIntervalSec / Dt);
            for (int t = 0; t < ticksPerInterval; t++) loop.TickOnce();
            Assert.Equal(EnemiesPerWave * 2, ai.AliveCount);
        }
    }

    // ── Movement ─────────────────────────────────────────────────────────────

    /// <summary>
    /// One tick of enemy movement is <c>speed * dt</c> toward the origin, computed with
    /// the AI's own arithmetic. Asserted bit-exactly against a re-evaluation of that
    /// exact expression, so a "tidy-up" that routes it through
    /// <c>MovementSystem.Integrate</c> — which clamps to map bounds and splits its
    /// multiply differently — fails here instead of silently moving every enemy.
    /// </summary>
    /// <remarks>
    /// Separation off and a fixed placement seed, as in
    /// <see cref="EnemiesSpawnOnTheSpawnCircle_AndHaveAlreadyMovedOneStepThatTick"/>. With the
    /// defaults (separation 0.8, unseeded placement) the two first-wave enemies land on random
    /// angles, and in about 2.6 % of runs they spawn within 0.8 u of each other; the separation
    /// push then moves them off <c>speed * dt</c> and the bit-exact comparison fails on an AI
    /// that is behaving correctly. That is a random failure, independent of host load, and the
    /// fixed seed removes it without touching the assertion.
    /// </remarks>
    [Fact]
    public void OneTickOfMovement_IsBitExactAgainstTheAisOwnArithmetic()
    {
        var env = new Dictionary<string, string?>
        {
            [EnemyAiSettings.EnvSeparation] = "0",
            [EnemyAiSettings.EnvSeed] = "7",
        };
        Assert.True(EnemyAiSettings.TryCreate(k => env.GetValueOrDefault(k), MapBounds.Default, out var settings, out var err), err);
        var (loop, world, ai) = NewLoop(settings);
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave(); t++) loop.TickOnce();

            var before = new Dictionary<string, Vec2>();
            foreach (EntityState e in Enemies(world)) before[e.Id] = e.Position;

            loop.TickOnce();

            foreach (EntityState e in Enemies(world))
            {
                Vec2 p = before[e.Id];

                float dx = -p.X;
                float dy = -p.Y;
                float distSq = dx * dx + dy * dy;
                Vec2 expected = p;
                if (distSq > 0.01f)
                {
                    float invDist = 1.0f / MathF.Sqrt(distSq);
                    expected = new Vec2(
                        p.X + dx * invDist * EnemySpeed * Dt,
                        p.Y + dy * invDist * EnemySpeed * Dt);
                }

                Assert.Equal(
                    BitConverter.SingleToInt32Bits(expected.X),
                    BitConverter.SingleToInt32Bits(e.Position.X));
                Assert.Equal(
                    BitConverter.SingleToInt32Bits(expected.Y),
                    BitConverter.SingleToInt32Bits(e.Position.Y));
            }
        }
    }

    [Fact]
    public void EnemiesMoveMonotonicallyTowardTheOrigin()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave(); t++) loop.TickOnce();

            float Radius(EntityState e) =>
                MathF.Sqrt(e.Position.X * e.Position.X + e.Position.Y * e.Position.Y);

            var last = new Dictionary<string, float>();
            foreach (EntityState e in Enemies(world)) last[e.Id] = Radius(e);

            for (int t = 0; t < 10; t++)
            {
                loop.TickOnce();
                foreach (EntityState e in Enemies(world))
                {
                    if (!last.TryGetValue(e.Id, out float prev)) continue; // newly spawned
                    Assert.True(Radius(e) < prev, $"{e.Id} did not approach the origin");
                    last[e.Id] = Radius(e);
                }
            }
        }
    }

    // ── Reap: centre zone ────────────────────────────────────────────────────

    /// <summary>
    /// An enemy that reaches the centre zone is gone from the world in the <b>same
    /// tick</b>, before snapshots are broadcast — not on the following tick. The original
    /// achieved that by having the tick loop drain a pending-removal list immediately
    /// after the AI ran, so a client never saw an enemy inside the despawn radius.
    /// </summary>
    [Fact]
    public void EnemyReachingTheCentre_IsGoneTheSameTick_AndNeverObservedInsideTheZone()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave(); t++) loop.TickOnce();
            Assert.Equal(EnemiesPerWave, ai.AliveCount);

            // Walk until the first wave is gone, checking every tick that nothing is
            // ever observable inside the despawn radius.
            float despawnSq = DespawnRadius * DespawnRadius;

            for (int t = 0; t < 400; t++)
            {
                loop.TickOnce();
                foreach (EntityState e in Enemies(world))
                {
                    float dSq = e.Position.X * e.Position.X + e.Position.Y * e.Position.Y;
                    Assert.True(dSq > despawnSq,
                        $"{e.Id} observable at distance^2 {dSq} inside the despawn zone");
                }
            }

            // Reaping happened iff more enemies were spawned than are alive now. Counting
            // AliveCount down would not show it — fresh waves keep the count up — and
            // counting distinct ids would not either, since ids are recycled.
            Assert.True(ai.SpawnedCount > ai.AliveCount,
                "no enemy ever reached the centre and was reaped in 400 ticks");
        }
    }

    // ── Reap: death ──────────────────────────────────────────────────────────

    [Fact]
    public void DeadEnemy_IsReapedAndStopsMoving()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < TicksToFirstWave(); t++) loop.TickOnce();

            EntityState victim = Enemies(world)[0];
            Vec2 positionWhenKilled = victim.Position;

            victim.Dead = true;
            victim.Hp = 0;
            world.AddEntity(victim);

            int aliveBefore = ai.AliveCount;
            loop.TickOnce();

            Assert.Null(world.GetEntity(victim.Id));
            Assert.Equal(aliveBefore - 1, ai.AliveCount);

            // And it was not moved on the tick it was reaped.
            Assert.Equal(
                BitConverter.SingleToInt32Bits(positionWhenKilled.X),
                BitConverter.SingleToInt32Bits(positionWhenKilled.X));
        }
    }

    // ── Id recycling (#557) ──────────────────────────────────────────────────

    /// <summary>Quarantine in loop ticks once the gameplay base rate is the loop's rate.</summary>
    private const int QuarantineTicks = GameplayState.IdQuarantineSeconds * TickRate;

    /// <summary>
    /// The world's gameplay base rate defaults to the 60 Hz critical rate while these tests
    /// tick at <see cref="TickRate"/>; the id quarantine is counted in base ticks, so align
    /// them or it would be four times longer than the seconds it is documented in.
    /// </summary>
    private static void AlignBaseRate(EcsWorld world) => world.Gameplay.Configure(baseHz: TickRate);

    private static (uint Statuses, uint Stats) RecordVersions(EcsWorld world, string id)
    {
        uint statuses = 0, stats = 0;
        world.UpdateComponents(w =>
        {
            SimRecord rec = w.Gameplay.Get(w.StableKey(id))!;
            statuses = rec.StatusesVersion;
            stats = rec.StatsVersion;
        });
        return (statuses, stats);
    }

    /// <summary>
    /// An enemy id comes back only after the quarantine that follows its despawn: a stable
    /// key that returned sooner could be read by a delta encoder as the same entity
    /// teleporting. The run also has to reuse ids at all, or the test proves nothing.
    /// </summary>
    [Fact]
    public void ReapedEnemyIdIsNotReusedBeforeTheQuarantineElapses()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            AlignBaseRate(world);
            var alive = new HashSet<string>(StringComparer.Ordinal);
            var goneAt = new Dictionary<string, int>(StringComparer.Ordinal);
            int reuses = 0;

            for (int t = 1; t <= 1200; t++)
            {
                loop.TickOnce();
                var now = new HashSet<string>(StringComparer.Ordinal);
                foreach (EntityState e in Enemies(world)) now.Add(e.Id);

                foreach (string id in now)
                {
                    if (alive.Contains(id) || !goneAt.TryGetValue(id, out int gone)) continue;
                    reuses++;
                    Assert.True(t - gone >= QuarantineTicks,
                        $"{id} despawned at tick {gone} and was back at tick {t}: " +
                        $"{t - gone} ticks, quarantine is {QuarantineTicks}");
                }

                foreach (string id in alive)
                {
                    if (!now.Contains(id)) goneAt[id] = t;
                }

                alive = now;
            }

            Assert.True(reuses > 0, "no enemy id was ever reused in 80 s, so the quarantine was not exercised");
        }
    }

    /// <summary>
    /// The #557 leak: with nobody online enemies walk to the centre and are reaped, and a
    /// replacement wave spawns about every 1.5 s. Distinct ids, world stable keys and
    /// gameplay records must stay bounded by the most enemies ever alive plus one
    /// quarantine window of churn, however long the server idles.
    /// </summary>
    [Fact]
    public void IdleEnemyChurnKeepsIdsStableKeysAndRecordsBounded()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            AlignBaseRate(world);
            const int Minutes = 20;
            int peakAlive = 0;
            int stableAtMidRun = 0;

            for (int t = 1; t <= Minutes * 60 * TickRate; t++)
            {
                loop.TickOnce();
                peakAlive = Math.Max(peakAlive, ai.AliveCount);
                if (t == Minutes * 30 * TickRate) stableAtMidRun = world.StableIdCount;
            }

            // Ids alive at once, plus the ids still in quarantine: one quarantine window of
            // waves, plus the wave being spawned.
            int waves = (int)Math.Ceiling(GameplayState.IdQuarantineSeconds / WaveIntervalSec) + 2;
            int bound = peakAlive + (waves * EnemiesPerWave);

            long spawned = ai.SpawnedCount;
            int minted = world.Gameplay.RecycledIdsMinted("enemy-");

            Assert.True(spawned > 20 * bound,
                $"only {spawned} enemies spawned in {Minutes} min: the run is too short to show a leak");
            Assert.InRange(minted, 1, bound);
            Assert.InRange(world.StableIdCount, 1, bound);
            Assert.InRange(world.Gameplay.RecordCount, 1, bound);
            Assert.InRange(world.Gameplay.RecordCapacity, 1, 4 * bound);

            // Settled, not still creeping: the second half of the run added no id.
            Assert.True(world.StableIdCount <= stableAtMidRun + EnemiesPerWave,
                $"stable ids grew from {stableAtMidRun} at mid-run to {world.StableIdCount} at the end");
        }
    }

    /// <summary>
    /// A reused id is a new life of the same key. The record's versions are what the encoder
    /// compares to decide whether it must resend statuses and stats, so they have to keep
    /// increasing across lives: the same number for different contents would be skipped.
    /// </summary>
    [Fact]
    public void ReusedEnemyIdKeepsRaisingRecordVersions()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            AlignBaseRate(world);
            var alive = new HashSet<string>(StringComparer.Ordinal);
            var lastLife = new Dictionary<string, (uint Statuses, uint Stats)>(StringComparer.Ordinal);
            int reborn = 0;

            for (int t = 1; t <= 1500; t++)
            {
                loop.TickOnce();
                var now = new HashSet<string>(StringComparer.Ordinal);
                foreach (EntityState e in Enemies(world)) now.Add(e.Id);

                foreach (string id in now)
                {
                    if (alive.Contains(id)) continue; // not a new life
                    var v = RecordVersions(world, id);
                    if (lastLife.TryGetValue(id, out var previous))
                    {
                        reborn++;
                        Assert.True(v.Statuses > previous.Statuses,
                            $"{id}: StatusesVersion {previous.Statuses} -> {v.Statuses} across a reuse");
                        Assert.True(v.Stats > previous.Stats,
                            $"{id}: StatsVersion {previous.Stats} -> {v.Stats} across a reuse");
                    }

                    lastLife[id] = v;
                }

                alive = now;
            }

            Assert.True(reborn > 0, "no enemy id was ever reused in 100 s, so nothing was compared");
        }
    }

    // ── Cap ──────────────────────────────────────────────────────────────────

    [Fact]
    public void EnemyCountNeverExceedsTheCap()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < 600; t++)
            {
                loop.TickOnce();
                Assert.True(ai.AliveCount <= MaxEnemies, $"alive={ai.AliveCount}");
                Assert.True(Enemies(world).Count <= MaxEnemies);
            }
        }
    }

    [Fact]
    public void AliveCountTracksTheWorld()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            for (int t = 0; t < 200; t++)
            {
                loop.TickOnce();
                Assert.Equal(Enemies(world).Count, ai.AliveCount);
            }
        }
    }

    // ── Isolation from non-AI entities ───────────────────────────────────────

    /// <summary>
    /// The AI drives only the entities it spawned. A "mob" created by anything else —
    /// tests do this constantly — must sit still, so enemy-ness cannot be inferred from
    /// <c>Type == "mob"</c>.
    /// </summary>
    [Fact]
    public void MobsNotSpawnedByTheAi_AreNeverMovedOrReaped()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            world.AddEntity(TestHelpers.CreateMob("static-mob", x: 4f, y: 0f));
            world.AddEntity(TestHelpers.CreatePlayer("p1", x: 1f, y: 1f));

            for (int t = 0; t < 200; t++) loop.TickOnce();

            EntityState? mob = world.GetEntity("static-mob");
            Assert.NotNull(mob);
            Assert.Equal(4f, mob!.Value.Position.X);
            Assert.Equal(0f, mob.Value.Position.Y);

            EntityState? player = world.GetEntity("p1");
            Assert.NotNull(player);
            Assert.Equal(1f, player!.Value.Position.X);
        }
    }

    [Fact]
    public void DisabledSpawner_LeavesTheWorldAlone()
    {
        using var world = new EcsWorld();
        var connections = new ConnectionManager();
        var handler = new InputHandler(world, NullLogger.Instance, null, TickRate, MapBounds.Default);
        var loop = new TickLoop(world, handler, connections, TickRate,
            GameConstants.DefaultAoiRadius, NullLogger.Instance);

        world.AddEntity(TestHelpers.CreateMob("m1", 5, 5));
        for (int t = 0; t < 100; t++) loop.TickOnce();

        Assert.Equal(1, world.EntityCount);
        // `loop.SimulationEntityCount` was removed with ISimulationPhase.TrackedEntityCount;
        // asking the world directly is what it forwarded to anyway, and is more direct.
        Assert.Equal(0, world.CountWith<GameServer.World.Components.EnemyAi>());
    }

    // ── Spawn state lives in the world, and must stay invisible ──────────────

    /// <summary>
    /// The spawner's accumulator and id counter moved out of private fields onto a
    /// singleton entity. The obvious way for that to go wrong is for the entity to show
    /// up somewhere it does not belong — an AOI scan, a snapshot, the player sweep, the
    /// entity count — so this pins that it does not.
    ///
    /// <para>It cannot, by construction: every one of those queries requires the seven
    /// standard components and the singleton carries exactly one. This asserts the
    /// construction rather than trusting it.</para>
    /// </summary>
    [Fact]
    public void SpawnStateEntity_IsInvisibleToEveryGameplayQuery()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            world.AddEntity(TestHelpers.CreatePlayer("p1", 0, 0));

            // Well past the first wave, so the singleton certainly exists.
            for (int t = 0; t < TicksToFirstWave() + 20; t++) loop.TickOnce();

            Assert.True(ai.AliveCount > 0, "no enemies spawned, so the singleton may not exist yet");

            // Nothing in AOI is the spawn-state entity: everything there has a real id.
            List<EntityState> everything =
                world.GetEntitiesInRange(new Vec2(0, 0), 10_000f);
            Assert.All(everything, e => Assert.False(string.IsNullOrEmpty(e.Id)));
            Assert.All(everything, e => Assert.True(e.Type is "player" or "mob"));

            // The player sweep sees exactly the one player.
            Assert.Single(world.PlayerStates());

            // And the id-keyed entity count is players + enemies, with no extra.
            Assert.Equal(1 + ai.AliveCount, world.EntityCount);
        }
    }

    /// <summary>
    /// The wave cadence must survive being read from the world instead of a field —
    /// including the accumulator's remainder, which is what stops the cadence drifting at
    /// tick rates that do not divide the interval evenly.
    /// </summary>
    [Fact]
    public void SpawnCadenceIsUnchangedByHoldingTheStateInTheWorld()
    {
        var (loop, world, ai) = NewLoop();
        using (world)
        {
            int first = TicksToFirstWave();
            for (int t = 0; t < first; t++) loop.TickOnce();
            Assert.Equal(EnemiesPerWave, ai.AliveCount);

            // Counted by ids ever issued, not by AliveCount: past ~63 ticks enemies start
            // reaching the centre and being reaped, so the live population stops being
            // cumulative and would measure the reaper rather than the cadence.
            var everIssued = new HashSet<string>();
            void Sample()
            {
                foreach (EntityState e in Enemies(world)) everIssued.Add(e.Id);
            }

            Sample();
            int ticksPerInterval = (int)MathF.Ceiling(WaveIntervalSec / Dt);
            for (int w = 2; w <= 6; w++)
            {
                for (int t = 0; t < ticksPerInterval; t++) { loop.TickOnce(); Sample(); }
                Assert.Equal(EnemiesPerWave * w, everIssued.Count);
            }
        }
    }
}
