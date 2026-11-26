using System.Collections.Concurrent;
using System.Net;
using System.Text.Json;
using GameServer.Nakama;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Tests.Nakama;

/// <summary>
/// The batcher replaced two fire-and-forget HTTP calls per mob kill with one
/// <c>reward_kills</c> call per batch (#233). After audit F06/F07 the things that
/// make it safe are: a batch keeps ONE id across every retry (Nakama's receipt makes
/// the resend exactly-once), every non-granted answer — including a timeout — is
/// re-sent rather than dropped, and a backlog larger than Nakama's cap is split so it
/// can always be sent.
/// </summary>
public class KillRewardBatcherTests
{
    /// <summary>
    /// Scripted Nakama: records every reward_kills request and answers from a queue
    /// (default 200 OK, status granted). A null status simulates a timeout.
    /// </summary>
    private sealed class ScriptedNakama : HttpMessageHandler
    {
        public readonly ConcurrentQueue<(string UserId, long Kills, string BatchId,
            IReadOnlyDictionary<string, long> KillsByType, long CatalogVersion, string Payload)> Requests = new();
        public readonly ConcurrentQueue<(HttpStatusCode? Status, string Body)> Script = new();

        public static (HttpStatusCode?, string) Ok = (HttpStatusCode.OK, Envelope("{\"success\":true,\"status\":\"granted\"}"));
        public static (HttpStatusCode?, string) Partial = (HttpStatusCode.OK, Envelope("{\"success\":true,\"status\":\"partial\",\"leaderboard_error\":\"down\"}"));
        public static (HttpStatusCode?, string) Replayed = (HttpStatusCode.OK, Envelope("{\"success\":true,\"status\":\"granted\",\"replayed\":true}"));
        public static (HttpStatusCode?, string) Timeout = (null, "");
        public static (HttpStatusCode?, string) Internal = (HttpStatusCode.InternalServerError, "{\"error\":\"wallet update failed\",\"message\":\"wallet update failed\",\"code\":13}");
        public static (HttpStatusCode?, string) TooLarge = (HttpStatusCode.BadRequest, "{\"error\":\"kills must be in 1..1000\",\"message\":\"kills must be in 1..1000\",\"code\":11}");

        private static string Envelope(string inner) => "{\"payload\":" + JsonSerializer.Serialize(inner) + "}";

        protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
        {
            string wrapped = await request.Content!.ReadAsStringAsync(ct);
            string inner = JsonSerializer.Deserialize<string>(wrapped)!;
            using var doc = JsonDocument.Parse(inner);
            var counts = doc.RootElement.GetProperty("kills_by_type").EnumerateObject()
                .ToDictionary(p => p.Name, p => p.Value.GetInt64());
            Assert.False(doc.RootElement.TryGetProperty("kills", out _)); // v2 must never send both forms
            Requests.Enqueue((
                doc.RootElement.GetProperty("user_id").GetString()!,
                counts.Values.Sum(),
                doc.RootElement.GetProperty("batch_id").GetString()!, counts,
                doc.RootElement.GetProperty("catalog_version").GetInt64(), inner));

            if (!Script.TryDequeue(out var answer))
            {
                answer = Ok;
            }
            if (answer.Status is null)
            {
                throw new TaskCanceledException("scripted timeout");
            }
            return new HttpResponseMessage(answer.Status.Value) { Content = new StringContent(answer.Body) };
        }
    }

    /// <summary>Manual clock so backoff is deterministic.</summary>
    private sealed class FakeClock : TimeProvider
    {
        public DateTimeOffset Now = new(2026, 9, 7, 0, 0, 0, TimeSpan.Zero);
        public override DateTimeOffset GetUtcNow() => Now;
        public void Advance(TimeSpan by) => Now += by;
    }

    private static readonly TimeSpan Interval = TimeSpan.FromSeconds(3);

    private static (HttpStatusCode?, string) V2(string payload) =>
        (HttpStatusCode.OK, "{\"payload\":" + JsonSerializer.Serialize(payload) + "}");

    private static (KillRewardBatcher batcher, ScriptedNakama nakama, NakamaClient client, FakeClock clock) NewBatcher(
        int maxPerBatch = KillRewardBatcher.DefaultMaxKillsPerBatch)
    {
        var nakama = new ScriptedNakama();
        var clock = new FakeClock();
        var client = new NakamaClient("http://nakama.test:7350", "k", NullLogger.Instance, nakama);
        // Timer interval is huge: tests drive flushes explicitly. Backoff uses
        // DefaultFlushInterval-sized steps through `Interval` via the fake clock.
        var batcher = new KillRewardBatcher(client, "map_01", NullLogger.Instance, Interval, maxPerBatch, clock);
        return (batcher, nakama, client, clock);
    }

    /// <summary>Flush with the clock advanced past any first-attempt backoff.</summary>
    private static async Task FlushLater(KillRewardBatcher b, FakeClock clock, TimeSpan? by = null)
    {
        clock.Advance(by ?? KillRewardBatcher.MaxRetryBackoff);
        await b.FlushAsync();
    }

    [Fact]
    public async Task KillsCoalescePerKiller_OneRequestEach()
    {
        var (batcher, nakama, client, _) = NewBatcher();
        using (client)
        {
            for (int i = 0; i < 5; i++) batcher.RecordKill("alice");
            batcher.RecordKill("bob");

            await batcher.DisposeAsync(); // final flush

            Assert.Equal(2, nakama.Requests.Count);
            var byUser = nakama.Requests.ToArray().ToDictionary(r => r.UserId, r => r.Kills);
            Assert.Equal(5, byUser["alice"]);
            Assert.Equal(1, byUser["bob"]);
            Assert.Equal(0, batcher.PendingKills);
        }
    }

    [Theory]
    [InlineData("not granted")]
    [InlineData("timeout")]
    [InlineData("partial")]
    public async Task NonGrantedAnswer_ResendsTheSameBatchId(string kind)
    {
        var (batcher, nakama, client, clock) = NewBatcher();
        using (client)
        {
            nakama.Script.Enqueue(kind switch
            {
                "timeout" => ScriptedNakama.Timeout,
                "partial" => ScriptedNakama.Partial,
                _ => ScriptedNakama.Internal,
            });
            batcher.RecordKill("alice");
            batcher.RecordKill("alice");

            await batcher.FlushAsync();            // attempt 1 fails
            Assert.Equal(2, batcher.PendingKills); // nothing dropped
            Assert.Equal(1, batcher.RequeuedBatches);

            await FlushLater(batcher, clock);      // attempt 2 succeeds
            await batcher.DisposeAsync();

            var requests = nakama.Requests.ToArray();
            Assert.Equal(2, requests.Length);
            Assert.Equal(2, requests[0].Kills);
            Assert.Equal(2, requests[1].Kills);
            Assert.Equal(requests[0].BatchId, requests[1].BatchId); // THE exactly-once property
            Assert.Equal(0, batcher.PendingKills);
        }
    }

    [Fact]
    public async Task Timeout_IsNeverDropped_EvenAcrossManyRetries()
    {
        var (batcher, nakama, client, clock) = NewBatcher();
        using (client)
        {
            for (int i = 0; i < 4; i++) nakama.Script.Enqueue(ScriptedNakama.Timeout);
            batcher.RecordKill("alice");

            for (int i = 0; i < 4; i++) await FlushLater(batcher, clock);
            Assert.Equal(1, batcher.PendingKills);
            Assert.Equal(4, nakama.Requests.Count);

            nakama.Script.Enqueue(ScriptedNakama.Replayed); // Nakama had it all along
            await FlushLater(batcher, clock);
            Assert.Equal(0, batcher.PendingKills);
            Assert.Single(nakama.Requests.Select(r => r.BatchId).Distinct());
            await batcher.DisposeAsync();
        }
    }

    [Fact]
    public async Task Backoff_HoldsAFailedBatchUntilItsSlot()
    {
        var (batcher, nakama, client, clock) = NewBatcher();
        using (client)
        {
            nakama.Script.Enqueue(ScriptedNakama.Internal);
            nakama.Script.Enqueue(ScriptedNakama.Internal);
            batcher.RecordKill("alice");

            await batcher.FlushAsync();                    // attempt 1 → wait 1×interval
            await batcher.FlushAsync();                    // same instant: held
            Assert.Single(nakama.Requests);
            await FlushLater(batcher, clock, Interval);    // attempt 2 → wait 2×interval
            Assert.Equal(2, nakama.Requests.Count);
            await FlushLater(batcher, clock, Interval);    // only 1×interval later: held
            Assert.Equal(2, nakama.Requests.Count);
            await FlushLater(batcher, clock, Interval);    // now due → granted
            Assert.Equal(3, nakama.Requests.Count);
            Assert.Equal(0, batcher.PendingKills);
            await batcher.DisposeAsync();
        }
    }

    [Theory]
    [InlineData(999, 1)]
    [InlineData(1000, 1)]
    [InlineData(1001, 2)]
    [InlineData(2500, 3)]
    public async Task BacklogAboveTheCap_IsSplitIntoBatchesUnderIt(int kills, int expectedBatches)
    {
        var (batcher, nakama, client, _) = NewBatcher();
        using (client)
        {
            for (int i = 0; i < kills; i++) batcher.RecordKill("alice");
            await batcher.DisposeAsync();

            var requests = nakama.Requests.ToArray();
            Assert.Equal(expectedBatches, requests.Length);
            Assert.Equal(kills, requests.Sum(r => r.Kills));
            Assert.All(requests, r => Assert.InRange(r.Kills, 1, KillRewardBatcher.DefaultMaxKillsPerBatch));
            Assert.Equal(expectedBatches, requests.Select(r => r.BatchId).Distinct().Count());
        }
    }

    [Fact]
    public async Task SplitBatches_KeepTheirOwnIdsAcrossRetries()
    {
        var (batcher, nakama, client, clock) = NewBatcher(maxPerBatch: 10);
        using (client)
        {
            for (int i = 0; i < 25; i++) batcher.RecordKill("alice");
            nakama.Script.Enqueue(ScriptedNakama.Ok);       // batch 1 (10) granted
            nakama.Script.Enqueue(ScriptedNakama.Timeout);  // batch 2 (10) unknown → killer backs off
            await batcher.FlushAsync();
            Assert.Equal(2, nakama.Requests.Count);
            Assert.Equal(15, batcher.PendingKills);

            await FlushLater(batcher, clock);               // batch 2 resent with same id, then batch 3 (5)
            var reqs = nakama.Requests.ToArray();
            Assert.Equal(4, reqs.Length);
            Assert.Equal(reqs[1].BatchId, reqs[2].BatchId);
            Assert.Equal(10, reqs[2].Kills);
            Assert.Equal(5, reqs[3].Kills);
            Assert.Equal(0, batcher.PendingKills);
            await batcher.DisposeAsync();
        }
    }

    [Fact]
    public async Task KillsArrivingDuringAFlush_FormANewBatch_NeverMergeIntoAnInflightId()
    {
        var (batcher, nakama, client, clock) = NewBatcher();
        using (client)
        {
            nakama.Script.Enqueue(ScriptedNakama.Internal);
            batcher.RecordKill("alice");
            await batcher.FlushAsync();     // batch A (1) fails, keeps its id
            batcher.RecordKill("alice");    // arrives while A is outstanding
            batcher.RecordKill("alice");

            await FlushLater(batcher, clock);
            await batcher.DisposeAsync();

            var reqs = nakama.Requests.ToArray();
            Assert.Equal(3, reqs.Length);
            Assert.Equal(reqs[0].BatchId, reqs[1].BatchId);   // A retried as A
            Assert.Equal(1, reqs[1].Kills);                   // with its ORIGINAL count
            Assert.NotEqual(reqs[0].BatchId, reqs[2].BatchId);
            Assert.Equal(2, reqs[2].Kills);                   // the new kills, separately
            Assert.Equal(0, batcher.PendingKills);
        }
    }

    [Fact]
    public async Task TooLargeAnswer_SplitsWithNewIds()
    {
        // Batcher believes the cap is 50, Nakama's is lower: the refusal (code 11,
        // nothing granted) splits the batch under fresh ids.
        var (batcher, nakama, client, clock) = NewBatcher(maxPerBatch: 50);
        using (client)
        {
            for (int i = 0; i < 50; i++) batcher.RecordKill("alice");
            nakama.Script.Enqueue(ScriptedNakama.TooLarge);
            await batcher.FlushAsync();
            await batcher.DisposeAsync();

            var reqs = nakama.Requests.ToArray();
            Assert.Equal(3, reqs.Length);
            Assert.Equal(50, reqs[0].Kills);
            Assert.Equal(25, reqs[1].Kills);
            Assert.Equal(25, reqs[2].Kills);
            Assert.Equal(3, reqs.Select(r => r.BatchId).Distinct().Count());
            Assert.Equal(0, batcher.PendingKills);
            Assert.Equal(0, batcher.RequeuedBatches);
        }
    }

    [Fact]
    public async Task OneKillersFailure_DoesNotHoldBackAnother()
    {
        var (batcher, nakama, client, _) = NewBatcher();
        using (client)
        {
            batcher.RecordKill("alice");
            batcher.RecordKill("bob");
            // The first request (whichever killer) fails; the other must still go out.
            nakama.Script.Enqueue(ScriptedNakama.Internal);
            await batcher.FlushAsync();
            Assert.Equal(2, nakama.Requests.Count);
            Assert.Equal(1, batcher.PendingKills);
            await batcher.DisposeAsync();
        }
    }

    [Fact]
    public async Task LegacyPluginWithoutStatusField_IsTreatedAsGranted()
    {
        var (batcher, nakama, client, _) = NewBatcher();
        using (client)
        {
            nakama.Script.Enqueue((HttpStatusCode.OK, "{\"payload\":\"{}\"}"));
            batcher.RecordKill("alice");
            await batcher.DisposeAsync();
            Assert.Single(nakama.Requests);
            Assert.Equal(0, batcher.PendingKills);
        }
    }

    [Fact]
    public async Task V2CoalescesMobTypesAndFreezesPayloadAndVersionAcrossRetry()
    {
        var nakama = new ScriptedNakama();
        var clock = new FakeClock();
        using var client = new NakamaClient("http://nakama.test:7350", "k", NullLogger.Instance, nakama);
        long version = 4;
        var batcher = new KillRewardBatcher(client, "map_01", NullLogger.Instance, Interval,
            1000, clock, metrics: null, catalogVersion: () => version);
        nakama.Script.Enqueue(ScriptedNakama.Timeout);
        batcher.RecordKill("alice", "wolf");
        batcher.RecordKill("alice", "wolf");
        batcher.RecordKill("alice", "bat");
        await batcher.FlushAsync();
        version = 5;
        batcher.RecordKill("alice", "bat");
        await FlushLater(batcher, clock);
        await batcher.DisposeAsync();

        var requests = nakama.Requests.ToArray();
        Assert.Equal(3, requests.Length);
        Assert.Equal(requests[0].Payload, requests[1].Payload);
        Assert.Equal(4, requests[0].CatalogVersion);
        Assert.Equal(4, requests[1].CatalogVersion);
        Assert.Equal(5, requests[2].CatalogVersion);
        Assert.Equal(2, requests[0].KillsByType["wolf"]);
        Assert.Equal(1, requests[0].KillsByType["bat"]);
        Assert.Equal(1, requests[2].KillsByType["bat"]);
        Assert.NotEqual(requests[0].BatchId, requests[2].BatchId);
        Assert.All(requests, r => Assert.StartsWith("gs.kill.", r.BatchId));
        Assert.Equal(0, batcher.PendingKills);
    }

    [Fact]
    public async Task V2SplitsAcrossMobTypesWithoutLosingCountsAndKeepsEveryTotalUnder1000()
    {
        var (batcher, nakama, client, _) = NewBatcher();
        using (client)
        {
            for (int i = 0; i < 1300; i++) batcher.RecordKill("alice", "wolf");
            for (int i = 0; i < 1201; i++) batcher.RecordKill("alice", "bat");
            await batcher.DisposeAsync();
            var requests = nakama.Requests.ToArray();
            Assert.Equal(3, requests.Length);
            Assert.Equal(2501, requests.Sum(r => r.Kills));
            Assert.All(requests, r => Assert.InRange(r.Kills, 1, 1000));
            Assert.All(requests, r => Assert.All(r.KillsByType.Values, count => Assert.True(count > 0)));
            Assert.Equal(1300, requests.Sum(r => r.KillsByType.GetValueOrDefault("wolf")));
            Assert.Equal(1201, requests.Sum(r => r.KillsByType.GetValueOrDefault("bat")));
            Assert.Equal(3, requests.Select(r => r.BatchId).Distinct().Count());
        }
    }

    [Fact]
    public async Task TooLargeV2PreservesMobTypesAndVersionInFreshSplitIds()
    {
        var nakama = new ScriptedNakama();
        using var client = new NakamaClient("http://nakama.test:7350", "k", NullLogger.Instance, nakama);
        var batcher = new KillRewardBatcher(client, "map_01", NullLogger.Instance,
            TimeSpan.FromHours(1), catalogVersion: () => 7);
        for (int i = 0; i < 29; i++) batcher.RecordKill("alice", "wolf");
        for (int i = 0; i < 21; i++) batcher.RecordKill("alice", "bat");
        nakama.Script.Enqueue(ScriptedNakama.TooLarge);
        await batcher.DisposeAsync();
        var requests = nakama.Requests.ToArray();
        Assert.Equal(3, requests.Length);
        Assert.Equal(50, requests[0].Kills);
        var splits = requests.Skip(1).ToArray();
        Assert.Equal(29, splits.Sum(r => r.KillsByType.GetValueOrDefault("wolf")));
        Assert.Equal(21, splits.Sum(r => r.KillsByType.GetValueOrDefault("bat")));
        Assert.All(splits, r => Assert.Equal(25, r.Kills));
        Assert.All(requests, r => Assert.Equal(7, r.CatalogVersion));
        Assert.Equal(3, requests.Select(r => r.BatchId).Distinct().Count());
    }

    [Fact]
    public async Task SingleKillOutOfRangeDoesNotSpinOrMintNewIds()
    {
        var (batcher, nakama, client, clock) = NewBatcher();
        using (client)
        {
            nakama.Script.Enqueue(ScriptedNakama.TooLarge);
            batcher.RecordKill("alice", "wolf");
            await batcher.FlushAsync();
            Assert.Single(nakama.Requests);
            Assert.Equal(1, batcher.PendingKills);
            await FlushLater(batcher, clock);
            Assert.Single(nakama.Requests.Select(r => r.BatchId).Distinct());
            Assert.Equal(0, batcher.PendingKills);
            await batcher.DisposeAsync();
        }
    }

    [Fact]
    public async Task GrantedCallbackRunsOnceAfterPartialRetryUsingTheKnownBalance()
    {
        var (batcher, nakama, client, clock) = NewBatcher();
        using (client)
        {
            var callbacks = new List<(string UserId, IReadOnlyDictionary<string, long> Granted, long Balance, long Version)>();
            batcher.Granted += (user, granted, balance, version) => callbacks.Add((user, granted, balance, version));
            nakama.Script.Enqueue(V2("""{"success":true,"status":"partial","granted":{"gold":10},"balance":480,"catalog_version":4}"""));
            nakama.Script.Enqueue(V2("""{"success":true,"status":"granted","replayed":true,"granted":{"gold":10},"catalog_version":4}"""));
            batcher.RecordKill("alice", "wolf");
            await batcher.FlushAsync();
            Assert.Empty(callbacks);
            await FlushLater(batcher, clock);
            await batcher.DisposeAsync();
            var callback = Assert.Single(callbacks);
            Assert.Equal("alice", callback.UserId);
            Assert.Equal(10, callback.Granted["gold"]);
            Assert.Equal(480, callback.Balance);
            Assert.Equal(4, callback.Version);
            Assert.Single(nakama.Requests.Select(r => r.BatchId).Distinct());
        }
    }

    [Fact]
    public async Task ReplayWithoutKnownBalanceDoesNotInventAnAbsoluteZeroBalance()
    {
        var (batcher, nakama, client, clock) = NewBatcher();
        using (client)
        {
            long? balance = null;
            batcher.Granted += (_, _, goldBalance, _) => balance = goldBalance;
            nakama.Script.Enqueue(ScriptedNakama.Timeout);
            nakama.Script.Enqueue(ScriptedNakama.Replayed);
            batcher.RecordKill("alice", "wolf");
            await batcher.FlushAsync();
            await FlushLater(batcher, clock);
            await batcher.DisposeAsync();
            Assert.Equal(-1L, balance);
        }
    }

    [Fact]
    public async Task V2ResponseIncludesCappedCurrenciesAndGrantedBalances()
    {
        var nakama = new ScriptedNakama();
        using var client = new NakamaClient("http://nakama.test:7350", "k", NullLogger.Instance, nakama);
        nakama.Script.Enqueue(V2("""{"success":true,"status":"granted","granted":{"gold":5,"gem":2},"balance":100,"catalog_version":4,"capped":["gold"]}"""));
        var result = await client.RewardKillsAsync("alice", new Dictionary<string, long> { ["wolf"] = 1 },
            "map_01", "gs.kill.test", 4);
        Assert.Equal(KillRewardOutcome.Granted, result.Outcome);
        Assert.Equal(5, result.Granted["gold"]);
        Assert.Equal(2, result.Granted["gem"]);
        Assert.Equal(100, result.GoldBalance);
        Assert.Equal(4, result.CatalogVersion);
        Assert.Equal("gold", Assert.Single(result.Capped));
    }

    [Fact]
    public async Task CallbackFailureDoesNotReplayAnAcknowledgedBatch()
    {
        var (batcher, nakama, client, _) = NewBatcher();
        using (client)
        {
            batcher.Granted += (_, _, _, _) => throw new InvalidOperationException("consumer failed");
            batcher.RecordKill("alice", "wolf");
            await batcher.FlushAsync();
            await batcher.DisposeAsync();
            Assert.Single(nakama.Requests);
            Assert.Equal(0, batcher.PendingKills);
        }
    }
    // ── The counter is only real if it is WIRED (ADR-24 §8.1) ────────────────

    /// <summary>
    /// Drives the batcher with a real <see cref="GameServer.Observability.GameMetrics"/>
    /// and asserts the counter moved.
    /// </summary>
    /// <remarks>
    /// <b>This test exists because deleting the record call killed nothing.</b> The
    /// GameMetrics tests cover the counter's own behaviour, so mutating
    /// <c>_metrics?.RecordNakamaRewardOutcome(outcome)</c> out of the flush loop left all
    /// six of them green — a counter that never increments in production, invisible to the
    /// whole suite. Testing the instrument is not testing the wiring, and the wiring is the
    /// half that closes the gap.
    /// </remarks>
    [Fact]
    public async Task Metrics_AreRecordedForEveryAnswer()
    {
        var nakama = new ScriptedNakama();
        var clock = new FakeClock();
        var client = new NakamaClient("http://nakama.test:7350", "k", NullLogger.Instance, nakama);
        using var metrics = new GameServer.Observability.GameMetrics(
            "map_01", $"rpg.gameserver.test.batcherwiring.{Guid.NewGuid():N}");
        var batcher = new KillRewardBatcher(
            client, "map_01", NullLogger.Instance, Interval,
            KillRewardBatcher.DefaultMaxKillsPerBatch, clock, metrics);

        // One granted, then one server error (not_granted), then the retry succeeds.
        nakama.Script.Enqueue(ScriptedNakama.Ok);
        batcher.RecordKill("alice");
        await FlushLater(batcher, clock);

        nakama.Script.Enqueue(ScriptedNakama.Internal);
        batcher.RecordKill("bob");
        await FlushLater(batcher, clock);

        Assert.Equal(1, metrics.NakamaRewardsGranted);
        Assert.Equal(1, metrics.NakamaRewardsNotGranted);

        nakama.Script.Enqueue(ScriptedNakama.Ok);
        await FlushLater(batcher, clock);

        // The retry is counted too: the batcher sees every answer, so a hop that fails and
        // is retried forever shows a rising not-granted rate rather than one lost kill.
        Assert.Equal(2, metrics.NakamaRewardsGranted);
        Assert.Equal(1, metrics.NakamaRewardsNotGranted);

        await batcher.DisposeAsync();
    }

    /// <summary>A timeout — the shape a certificate refusal or a wedged mux produces — counts.</summary>
    [Fact]
    public async Task Metrics_CountATimeoutAsNotGranted()
    {
        var nakama = new ScriptedNakama();
        var clock = new FakeClock();
        var client = new NakamaClient("http://nakama.test:7350", "k", NullLogger.Instance, nakama);
        using var metrics = new GameServer.Observability.GameMetrics(
            "map_01", $"rpg.gameserver.test.batchertimeout.{Guid.NewGuid():N}");
        var batcher = new KillRewardBatcher(
            client, "map_01", NullLogger.Instance, Interval,
            KillRewardBatcher.DefaultMaxKillsPerBatch, clock, metrics);

        nakama.Script.Enqueue(ScriptedNakama.Timeout);
        batcher.RecordKill("alice");
        await FlushLater(batcher, clock);

        Assert.Equal(0, metrics.NakamaRewardsGranted);
        Assert.Equal(1, metrics.NakamaRewardsNotGranted);

        await batcher.DisposeAsync();
    }

}
