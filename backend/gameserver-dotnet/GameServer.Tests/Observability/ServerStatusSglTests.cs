using System.Text.Json;
using GameServer.Observability;
using GameServer.Server;
using Shared.GameLogic;

namespace GameServer.Tests.Observability;

/// <summary>
/// <c>/status</c> reports the server's <c>Shared.GameLogic</c> identity, the provenance of the
/// build and the mismatch policy in force, so an operator can confirm what a pod runs without
/// reading its environment.
/// </summary>
public class ServerStatusSglTests
{
    private static JsonElement Serialize(ServerStatus status) =>
        JsonDocument.Parse(JsonSerializer.SerializeToUtf8Bytes(status, ServerStatusContext.Default.ServerStatus))
            .RootElement.Clone();

    private static Func<string, string?> Lookup(params (string Name, string Value)[] vars) =>
        name =>
        {
            foreach ((string n, string v) in vars)
            {
                if (n == name) return v;
            }
            return null;
        };

    [Fact]
    public void Status_CarriesTheSglObject_WithIdentityProvenanceAndPolicy()
    {
        SglStatus sgl = SglStatus.From(
            SglIdentity.Id, SglIdentity.Version, requireSglId: true, SglMismatchPolicy.Warn,
            Lookup(
                (ServerEnv.SglTreeId, "tree-abc"),
                (ServerEnv.SglTreeIdKind, "git-tree"),
                (ServerEnv.BuildId, "run-42")));

        JsonElement root = Serialize(new ServerStatus { Sgl = sgl });

        Assert.True(root.TryGetProperty("sgl", out JsonElement obj), "/status has no sgl object");
        Assert.Equal(SglIdentity.Id, obj.GetProperty("id").GetString());
        Assert.Equal(SglIdentity.Version, obj.GetProperty("version").GetString());
        Assert.Equal(GameServer.Content.EngineContract.Version, obj.GetProperty("engine_contract").GetString());
        Assert.Equal("tree-abc", obj.GetProperty("tree_id").GetString());
        Assert.Equal("git-tree", obj.GetProperty("tree_id_kind").GetString());
        Assert.Equal("run-42", obj.GetProperty("build_id").GetString());
        Assert.True(obj.GetProperty("require_sgl_id").GetBoolean());
        Assert.Equal("warn", obj.GetProperty("sgl_mismatch").GetString());
    }

    [Fact]
    public void Status_WithNoProvenanceEnv_ReportsEmptyStrings_AndDefaultPolicy()
    {
        SglStatus sgl = SglStatus.From(
            SglIdentity.Id, SglIdentity.Version, requireSglId: false, SglMismatchPolicy.Refuse,
            Lookup());

        JsonElement obj = Serialize(new ServerStatus { Sgl = sgl }).GetProperty("sgl");

        Assert.Equal(SglIdentity.Id, obj.GetProperty("id").GetString());
        Assert.Equal(SglIdentity.Version, obj.GetProperty("version").GetString());
        Assert.Equal("", obj.GetProperty("tree_id").GetString());
        Assert.Equal("", obj.GetProperty("tree_id_kind").GetString());
        Assert.Equal("", obj.GetProperty("build_id").GetString());
        Assert.False(obj.GetProperty("require_sgl_id").GetBoolean());
        Assert.Equal("refuse", obj.GetProperty("sgl_mismatch").GetString());
    }

    [Fact]
    public void DefaultServerStatus_StillSerializesAnSglObject()
    {
        // MetricsEndpoint falls back to `new ServerStatus()` when no provider is set.
        JsonElement root = Serialize(new ServerStatus());

        Assert.True(root.TryGetProperty("sgl", out JsonElement obj));
        Assert.Equal(JsonValueKind.Object, obj.ValueKind);
        Assert.Equal("refuse", obj.GetProperty("sgl_mismatch").GetString());
        Assert.Equal(GameServer.Content.EngineContract.Version, obj.GetProperty("engine_contract").GetString());
    }

    [Fact]
    public void From_ReadsOnlyTheThreeProvenanceVariables()
    {
        var asked = new List<string>();
        _ = SglStatus.From(SglIdentity.Id, SglIdentity.Version, false, SglMismatchPolicy.Refuse,
            name => { asked.Add(name); return null; });

        Assert.Equal(
            new[] { ServerEnv.SglTreeId, ServerEnv.SglTreeIdKind, ServerEnv.BuildId }.OrderBy(s => s),
            asked.OrderBy(s => s));
    }
}
