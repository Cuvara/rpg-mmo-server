using System.Diagnostics;
using System.Text.Json;
using System.Text.RegularExpressions;
using GameServer.Diagnostics;
using GameServer.Net;
using GameServer.Observability;
using GameServer.Tests.Diagnostics;
using GameServer.Tests.Infrastructure;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Tests.Observability;

/// <summary>
/// Where the #473 KCP sample and delivery-trace numbers surface: the exact Prometheus names on a
/// real <c>/metrics</c> scrape (aggregates only, labels <c>map_id</c> and <c>game</c>, plus
/// <c>kind</c> on the retransmit counter), and the <c>/status</c> fields with the trace off
/// (row counts -1) and on.
/// </summary>
public class KcpSampleExportTests
{
    private static async Task<string> GetAsync(string url)
    {
        using var http = new HttpClient { Timeout = TimeSpan.FromSeconds(10) };
        var resp = await http.GetAsync(url);
        Assert.Equal(200, (int)resp.StatusCode);
        return await resp.Content.ReadAsStringAsync();
    }

    private static (ConnectionManager manager, Connection a, Connection b) TwoSessions()
    {
        var manager = new ConnectionManager();
        var a = KcpCounterSamplerTests.Add(manager, "a",
            new KcpCounterSamplerTests.FakeKcpTransport(KcpCounterSamplerTests.Counters(7, 3, 2, 400, 20, 96, fast: 5, timeout: 1)));
        var b = KcpCounterSamplerTests.Add(manager, "b",
            new KcpCounterSamplerTests.FakeKcpTransport(KcpCounterSamplerTests.Counters(1, 9, 6, 250, 40, 32)));
        return (manager, a, b);
    }

    [Fact]
    public async Task MetricsScrape_CarriesTheKcpSampleGaugesAndTheRetransmitCounter_ByTheirDocumentedNames()
    {
        var (manager, _, _) = TwoSessions();
        using var sampler = new KcpCounterSampler(manager, trace: null);
        sampler.SampleNow(Stopwatch.GetTimestamp());

        using var metrics = new GameMetrics("map_01", $"rpg.gameserver.test.kcpsample.{Guid.NewGuid():N}");
        metrics.SetKcpSampler(sampler);

        int boundPort = 0;
        await using var endpoint = TestPorts.BindWithRetry(leased =>
        {
            boundPort = leased;
            return MetricsEndpoint.TryStart($"localhost:{leased}", metrics, "gs-test", NullLogger.Instance);
        });
        Assert.NotNull(endpoint);
        string host = new Uri(endpoint!.UriPrefix).Host;
        string body = await GetAsync($"http://{host}:{boundPort}/metrics");

        static double Value(string body, string name)
        {
            var m = Regex.Match(body, $@"^{name}\{{([^}}]*)\}} (\S+)", RegexOptions.Multiline);
            Assert.True(m.Success, $"{name} missing from the scrape");
            Assert.Contains("map_id=\"map_01\"", m.Groups[1].Value);
            return double.Parse(m.Groups[2].Value, System.Globalization.CultureInfo.InvariantCulture);
        }

        Assert.Equal(7.0, Value(body, "gameserver_kcp_snd_queue_max"));
        Assert.Equal(9.0, Value(body, "gameserver_kcp_snd_buf_max"));
        Assert.Equal(6.0, Value(body, "gameserver_kcp_unacked_max"));
        Assert.Equal(400.0, Value(body, "gameserver_kcp_rto_max_ms"));
        Assert.Equal(40.0, Value(body, "gameserver_kcp_srtt_max_ms"));
        Assert.Equal(30.0, Value(body, "gameserver_kcp_srtt_avg_ms"));
        Assert.Equal(32.0, Value(body, "gameserver_kcp_rmt_wnd_min"));

        // The listener-wide counter, split by kind. No listener is registered here, so both
        // series are present at zero, which is the "visible from the first scrape" contract.
        Assert.Matches(new Regex(@"^gameserver_kcp_retransmits_total\{[^}]*kind=""fast""[^}]*\} 0", RegexOptions.Multiline), body);
        Assert.Matches(new Regex(@"^gameserver_kcp_retransmits_total\{[^}]*kind=""timeout""[^}]*\} 0", RegexOptions.Multiline), body);

        // Bounded cardinality: nothing per connection on /metrics.
        foreach (Match line in Regex.Matches(body, @"^gameserver_kcp_\S*\{([^}]*)\}", RegexOptions.Multiline))
        {
            Assert.DoesNotContain("user_id", line.Groups[1].Value);
            Assert.DoesNotContain("conn_id", line.Groups[1].Value);
        }
    }

    [Fact]
    public async Task StatusEndpoint_WithTheTraceOff_PublishesTheSampleAndMinusOneRowCounts()
    {
        var (manager, a, _) = TwoSessions();
        using var sampler = new KcpCounterSampler(manager, trace: null);
        sampler.SampleNow(Stopwatch.GetTimestamp());

        using var metrics = new GameMetrics("map_01", $"rpg.gameserver.test.kcpstatus.{Guid.NewGuid():N}");
        int boundPort = 0;
        await using var endpoint = TestPorts.BindWithRetry(leased =>
        {
            boundPort = leased;
            return MetricsEndpoint.TryStart($"localhost:{leased}", metrics, "gs-test", NullLogger.Instance);
        });
        Assert.NotNull(endpoint);
        endpoint!.SetStatusProvider(() =>
        {
            var s = new ServerStatus { Ok = true };
            s.ApplyKcpSample(sampler, Stopwatch.GetTimestamp(), deliveryTrace: null, kcpTrace: null);
            return s;
        });
        string host = new Uri(endpoint.UriPrefix).Host;
        using var doc = JsonDocument.Parse(await GetAsync($"http://{host}:{boundPort}/status"));
        var root = doc.RootElement;

        Assert.Equal(7, root.GetProperty("kcp_snd_queue_max").GetInt32());
        Assert.Equal(6, root.GetProperty("kcp_unacked_max").GetInt32());
        Assert.Equal(40, root.GetProperty("kcp_srtt_max_ms").GetInt32());
        Assert.InRange(root.GetProperty("kcp_sample_age_ms").GetInt64(), 0, 60_000);
        Assert.Equal(-1, root.GetProperty("snapshot_delivery_rows_written").GetInt64());
        Assert.Equal(-1, root.GetProperty("snapshot_delivery_rows_dropped").GetInt64());
        Assert.Equal(-1, root.GetProperty("kcp_sample_rows_written").GetInt64());
        Assert.Equal(-1, root.GetProperty("kcp_sample_rows_dropped").GetInt64());

        var conns = root.GetProperty("kcp_connections");
        Assert.Equal(2, conns.GetArrayLength());
        var ca = conns.EnumerateArray().Single(c => c.GetProperty("user_id").GetString() == "a");
        Assert.Equal(a.ConnectionId, ca.GetProperty("conn_id").GetInt64());
        string[] fields =
        [
            "conn_id", "user_id", "wait_snd", "snd_queue", "snd_buf", "unacked", "snd_wnd", "rmt_wnd", "rto_ms",
            "srtt_ms", "retrans_fast_total", "retrans_timeout_total", "bytes_queued", "bytes_first_sent", "bytes_acked",
        ];
        Assert.Equal(fields, ca.EnumerateObject().Select(p => p.Name).ToArray());
        Assert.Equal(10, ca.GetProperty("wait_snd").GetInt32());
        Assert.Equal(7, ca.GetProperty("snd_queue").GetInt32());
        Assert.Equal(3, ca.GetProperty("snd_buf").GetInt32());
        Assert.Equal(2, ca.GetProperty("unacked").GetInt32());
        Assert.Equal(256, ca.GetProperty("snd_wnd").GetInt32());
        Assert.Equal(96, ca.GetProperty("rmt_wnd").GetInt32());
        Assert.Equal(400, ca.GetProperty("rto_ms").GetInt32());
        Assert.Equal(20, ca.GetProperty("srtt_ms").GetInt32());
        Assert.Equal(5, ca.GetProperty("retrans_fast_total").GetInt64());
        Assert.Equal(1, ca.GetProperty("retrans_timeout_total").GetInt64());
        Assert.Equal(10_000, ca.GetProperty("bytes_queued").GetInt64());
        Assert.Equal(9_000, ca.GetProperty("bytes_first_sent").GetInt64());
        Assert.Equal(8_000, ca.GetProperty("bytes_acked").GetInt64());
    }

    [Fact]
    public void Status_WithTheTraceOn_PublishesTheRowCounts()
    {
        var (manager, _, _) = TwoSessions();
        var kcpWriter = new StringWriter();
        using var kcpTrace = new KcpSampleTrace(kcpWriter, capacity: 16, startFlusher: false);
        using var deliveryTrace = new SnapshotDeliveryTrace(new StringWriter(), capacity: 1, startFlusher: false);
        using var sampler = new KcpCounterSampler(manager, kcpTrace);
        sampler.SampleNow(Stopwatch.GetTimestamp());
        kcpTrace.FlushPending();
        var sink = deliveryTrace.CreateSink(1, "a");
        sink.OnDelivered(new GameServer.Net.Transport.KcpDeliveryRecord { WorldTick = 1 });
        sink.OnDelivered(new GameServer.Net.Transport.KcpDeliveryRecord { WorldTick = 2 }); // ring of 1: dropped
        deliveryTrace.FlushPending();

        var status = new ServerStatus { Ok = true };
        status.ApplyKcpSample(sampler, Stopwatch.GetTimestamp(), deliveryTrace, kcpTrace);
        Assert.Equal(1, status.SnapshotDeliveryRowsWritten);
        Assert.Equal(1, status.SnapshotDeliveryRowsDropped);
        Assert.Equal(2, status.KcpSampleRowsWritten);
        Assert.Equal(0, status.KcpSampleRowsDropped);

        // Serialized through the AOT source-generated context, as /status does.
        string json = JsonSerializer.Serialize(status, ServerStatusContext.Default.ServerStatus);
        using var doc = JsonDocument.Parse(json);
        Assert.Equal(1, doc.RootElement.GetProperty("snapshot_delivery_rows_written").GetInt64());
        Assert.Equal(2, doc.RootElement.GetProperty("kcp_sample_rows_written").GetInt64());
        Assert.Equal(2, doc.RootElement.GetProperty("kcp_connections").GetArrayLength());
    }

    [Fact]
    public void Status_WithoutASampler_KeepsTheEmptyDefaults()
    {
        var status = new ServerStatus();
        status.ApplyKcpSample(null, Stopwatch.GetTimestamp(), null, null);
        Assert.Equal(-1, status.KcpSampleAgeMs);
        Assert.Empty(status.KcpConnections);
        Assert.Equal(-1, status.SnapshotDeliveryRowsWritten);
        Assert.Equal(-1, status.KcpSampleRowsDropped);
    }
}
