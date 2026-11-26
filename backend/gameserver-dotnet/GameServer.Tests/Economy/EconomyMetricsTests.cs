using System.Diagnostics.Metrics;

namespace GameServer.Tests.Economy;

public sealed class EconomyMetricsTests
{
    [Fact]
    public void AllEconomyInstrumentsExposeTheRequiredLabelsAndObservablePendingCount()
    {
        string meterName = "economy-metrics-" + Guid.NewGuid().ToString("N");
        using var metrics = new GameMetrics("arena", meterName, "testgame");
        var values = new List<(string Name, long Value, Dictionary<string, object?> Tags)>();
        using var listener = new MeterListener();
        listener.InstrumentPublished = (instrument, source) =>
        {
            if (instrument.Meter.Name == meterName && instrument.Name.StartsWith("economy."))
                source.EnableMeasurementEvents(instrument);
        };
        listener.SetMeasurementEventCallback<long>((instrument, measurement, tags, _) =>
            values.Add((instrument.Name, measurement, tags.ToArray().ToDictionary(t => t.Key, t => t.Value))));
        listener.Start();
        metrics.PrimeCounters();
        metrics.SetEconomyOutboxPending(7);
        metrics.RecordEconomyReconcilerRetry();
        metrics.RecordEconomyCompensation();
        metrics.RecordEconomyRefusal("inventory_full");
        metrics.RecordEconomyChangeset("account", "replayed");
        metrics.RecordEconomyDeliveryApplied();
        listener.RecordObservableInstruments();
        Assert.Equal(6, values.Select(v => v.Name).Distinct().Count());
        Assert.Contains(values, v => v.Name == "economy.outbox.pending" && v.Value == 7);
        Assert.Contains(values, v => v.Name == "economy.reconciler.retries" && v.Value == 1);
        Assert.Contains(values, v => v.Name == "economy.compensations" && v.Value == 1);
        Assert.Contains(values, v => v.Name == "economy.deliveries.applied" && v.Value == 1);
        Assert.Contains(values, v => v.Name == "economy.refusals" && v.Value == 1 && Equals(v.Tags["reason"], "inventory_full"));
        Assert.Contains(values, v => v.Name == "economy.changesets" && v.Value == 1
            && Equals(v.Tags["side"], "account") && Equals(v.Tags["result"], "replayed"));
        Assert.All(values, v =>
        {
            Assert.Equal("arena", v.Tags["map_id"]);
            Assert.Equal("testgame", v.Tags["game"]);
        });
    }
}
