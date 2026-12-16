using System.Diagnostics.Metrics;
using System.Text.Json;
using Microsoft.Extensions.Logging;

namespace GameServer.Tests.Persistence;

public class SchemaCompatTests
{
    internal sealed class CaptureLogger : ILogger
    {
        public List<string> Warnings { get; } = [];
        public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;
        public bool IsEnabled(LogLevel logLevel) => true;
        public void Log<TState>(LogLevel logLevel, EventId eventId, TState state,
            Exception? exception, Func<TState, Exception?, string> formatter)
        {
            if (logLevel == LogLevel.Warning) Warnings.Add(formatter(state, exception));
        }
    }

    [Theory]
    [InlineData(true, 3, 2)]
    [InlineData(false, 2, 2)]
    [InlineData(false, 0, 0)]
    public void BootState_ReportsStatusJsonAndGauge(bool ahead, int database, int binary)
    {
        var logger = new CaptureLogger();
        var result = new MigrationResult([], [])
        {
            UnknownVersions = ahead ? [3] : [],
            DatabaseMaxVersion = database,
            BinaryMaxVersion = binary
        };
        var state = SchemaCompat.Report(logger, result);
        Assert.Equal(new SchemaState(ahead, database, binary), state);
        Assert.Equal(ahead ? 1 : 0, logger.Warnings.Count);
        if (ahead) Assert.Contains("schema ahead of binary: database at migration 3, binary knows up to 2 (unknown: 3)", logger.Warnings.Single());

        // Exercise the same mapping and AOT context used by the boot-wired /status builder.
        var status = new ServerStatus();
        status.ApplySchema(state);
        using var json = JsonDocument.Parse(JsonSerializer.Serialize(status, ServerStatusContext.Default.ServerStatus));
        Assert.Equal(ahead, json.RootElement.GetProperty("schema_ahead").GetBoolean());
        Assert.Equal(database, json.RootElement.GetProperty("schema_db_version").GetInt32());
        Assert.Equal(binary, json.RootElement.GetProperty("schema_binary_version").GetInt32());

        string meterName = $"schema.test.{Guid.NewGuid():N}";
        using var metrics = new GameMetrics("map_01", meterName);
        using var listener = new MeterListener();
        listener.InstrumentPublished = (instrument, l) =>
        {
            if (instrument.Meter.Name == meterName && instrument.Name == "gameserver.schema_ahead")
                l.EnableMeasurementEvents(instrument);
        };
        var values = new List<int>();
        listener.SetMeasurementEventCallback<int>((instrument, value, tags, _) =>
        {
            // Like every series on the meter (ADR-33 D3): exactly map_id and game.
            var labels = tags.ToArray();
            Assert.Equal(2, labels.Length);
            Assert.Contains(labels, t => t.Key == "map_id" && (string?)t.Value == "map_01");
            Assert.Contains(labels, t => t.Key == "game");
            values.Add(value);
        });
        listener.Start();
        listener.RecordObservableInstruments();
        Assert.Equal(new[] { 0 }, values);
        metrics.SetSchemaAhead(state.Ahead);
        listener.RecordObservableInstruments();
        Assert.Equal(new[] { 0, ahead ? 1 : 0 }, values);
        metrics.SetSchemaAhead(false);
        listener.RecordObservableInstruments();
        Assert.Equal(new[] { 0, ahead ? 1 : 0, 0 }, values);
    }

    [Fact]
    public void NoDatabase_DefaultStatusAndStateAreZero()
    {
        Assert.Equal(new SchemaState(false, 0, 0), SchemaState.None);
        using var json = JsonDocument.Parse(JsonSerializer.Serialize(new ServerStatus(), ServerStatusContext.Default.ServerStatus));
        Assert.False(json.RootElement.GetProperty("schema_ahead").GetBoolean());
        Assert.Equal(0, json.RootElement.GetProperty("schema_db_version").GetInt32());
        Assert.Equal(0, json.RootElement.GetProperty("schema_binary_version").GetInt32());
    }
}
