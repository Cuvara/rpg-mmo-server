using System.Net;
using System.Text.Json;
using GameServer.Nakama;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Nakama;

public sealed class EconomyClientTests
{
    private static readonly ResourceEntry[] Entries = { new("gold", -50) };

    [Theory]
    [InlineData(false, EconomyApplyOutcome.Applied)]
    [InlineData(true, EconomyApplyOutcome.Replayed)]
    public async Task ApplyUsesExactBackendPayloadAndReturnsStoredBalances(bool replayed, EconomyApplyOutcome expected)
    {
        var handler = new RpcHandler(() => Reply($$$"""
            {"success":true,"replayed":{{{replayed.ToString().ToLowerInvariant()}}},"operation_id":"gs.buy.test",
             "catalog_version":4,"applied":[{"resource_id":"gold","delta":-50}],"balances":{"gold":430}}
            """));
        using var client = Client(handler);
        var result = await client.EconomyApplyAsync("alice", "gs.buy.test", "vendor_buy", 4, Entries, "vendor");
        Assert.Equal(expected, result.Outcome);
        Assert.Null(result.Reason);
        Assert.Equal(430, result.Balances["gold"]);
        var request = Assert.Single(handler.Requests);
        Assert.Equal("/v2/rpc/economy_apply", request.Path);
        Assert.Equal("?http_key=key%26secret", request.Query);
        var payload = request.Payload;
        Assert.Equal("foo", payload.GetProperty("game_id").GetString());
        Assert.Equal("alice", payload.GetProperty("user_id").GetString());
        Assert.Equal("gs.buy.test", payload.GetProperty("operation_id").GetString());
        Assert.Equal("vendor_buy", payload.GetProperty("reason").GetString());
        Assert.Equal(4, payload.GetProperty("catalog_version").GetInt64());
        Assert.Equal("vendor", payload.GetProperty("source").GetString());
        var entry = Assert.Single(payload.GetProperty("entries").EnumerateArray());
        Assert.Equal("gold", entry.GetProperty("resource_id").GetString());
        Assert.Equal(-50, entry.GetProperty("delta").GetInt64());
    }

    [Theory]
    [InlineData(9, "insufficient_balance: gold", "insufficient_balance", "gold")]
    [InlineData(9, "cap_exceeded: gem", "cap_exceeded", "gem")]
    [InlineData(9, "unknown_resource: token", "unknown_resource", "token")]
    [InlineData(9, "wrong_holder: experience", "wrong_holder", "experience")]
    [InlineData(9, "operation_id_reused", "operation_id_reused", null)]
    [InlineData(3, "invalid_payload", "invalid_payload", null)]
    [InlineData(3, "invalid_field: user_id", "invalid_field", "user_id")]
    [InlineData(3, "zero_delta: gold", "zero_delta", "gold")]
    [InlineData(3, "duplicate_resource: gold", "duplicate_resource", "gold")]
    [InlineData(11, "too_many_entries", "too_many_entries", null)]
    [InlineData(11, "delta_out_of_range: gold", "delta_out_of_range", "gold")]
    public async Task ApplyClassifiesEveryChangesetRefusal(int code, string message, string reason, string? resource)
    {
        using var client = Client(new RpcHandler(() => Error(HttpStatusCode.BadRequest, code, message)));
        var result = await Apply(client);
        Assert.Equal(EconomyApplyOutcome.Refused, result.Outcome);
        Assert.Equal(reason, result.Reason);
        Assert.Equal(resource, result.Resource);
        Assert.Empty(result.Balances);
    }

    [Theory]
    [InlineData(HttpStatusCode.RequestTimeout)]
    [InlineData(HttpStatusCode.TooManyRequests)]
    [InlineData(HttpStatusCode.InternalServerError)]
    [InlineData(HttpStatusCode.BadGateway)]
    [InlineData(HttpStatusCode.ServiceUnavailable)]
    public async Task TransientHttpStatusOverridesRefusalLookingBody(HttpStatusCode status)
    {
        using var client = Client(new RpcHandler(() => Error(status, 9, "insufficient_balance: gold")));
        Assert.Equal(EconomyApplyOutcome.Unknown, (await Apply(client)).Outcome);
    }

    [Theory]
    [InlineData("timeout")]
    [InlineData("network")]
    [InlineData("internal")]
    [InlineData("malformed")]
    [InlineData("empty")]
    [InlineData("wrong_operation")]
    [InlineData("no_reason")]
    public async Task AmbiguousApplyIsUnknownAndRetryKeepsOperationId(string failure)
    {
        int attempts = 0;
        var handler = new RpcHandler(() => ++attempts > 1
            ? Reply("""{"success":true,"replayed":true,"operation_id":"gs.buy.test","balances":{"gold":430}}""")
            : failure switch
            {
                "timeout" => throw new TaskCanceledException("timeout"),
                "network" => throw new HttpRequestException("offline"),
                "internal" => Error(HttpStatusCode.BadRequest, 13, "internal error"),
                "malformed" => new(HttpStatusCode.OK) { Content = new StringContent("broken") },
                "empty" => Reply("{}"),
                "wrong_operation" => Reply("""{"success":true,"operation_id":"other","balances":{"gold":430}}"""),
                _ => Error(HttpStatusCode.BadRequest, 3, ""),
            });
        using var client = Client(handler);
        Assert.Equal(EconomyApplyOutcome.Unknown, (await Apply(client)).Outcome);
        Assert.Equal(EconomyApplyOutcome.Replayed, (await Apply(client)).Outcome);
        Assert.Equal(2, handler.Requests.Count);
        Assert.Equal(handler.Requests[0].Payload.GetRawText(), handler.Requests[1].Payload.GetRawText());
        Assert.False(handler.Requests[0].Payload.TryGetProperty("source", out _));
    }

    [Fact]
    public async Task CallerCancellationIsPropagated()
    {
        using var stop = new CancellationTokenSource();
        stop.Cancel();
        using var client = Client(new RpcHandler(() => throw new OperationCanceledException(stop.Token)));
        await Assert.ThrowsAnyAsync<OperationCanceledException>(() =>
            client.EconomyApplyAsync("alice", "gs.buy.test", "buy", 4, Entries, ct: stop.Token));
    }

    [Fact]
    public async Task PendingDeliveryPagePreservesTheExactDeliveryShapeAndCursor()
    {
        var handler = new RpcHandler(() => Reply("""
            {"deliveries":[{"delivery_id":"hub.del.9","user_id":"alice","character_id":"c-1",
              "entries":[{"resource_id":"experience","delta":12},{"resource_id":"pelt","delta":1}],
              "reason":"grant","actor":"operator","source":"admin","catalog_version":4,
              "state":"pending","created_at":1795000000,"acked_at":0,"applied_character_id":""},
              {"delivery_id":"hub.del.any","user_id":"alice","entries":[],"reason":"grant",
               "source":"purchase","catalog_version":4,"state":"pending","created_at":1795000001}],"cursor":"next"}
            """));
        using var client = Client(handler);
        var page = await client.DeliveryListPendingAsync("alice", "c-1", 50, "previous");
        Assert.Equal(EconomyApplyOutcome.Applied, page.Outcome);
        Assert.Equal("next", page.Cursor);
        Assert.Equal(2, page.Deliveries.Count);
        var delivery = page.Deliveries[0];
        Assert.Equal("hub.del.9", delivery.DeliveryId);
        Assert.Equal("alice", delivery.UserId);
        Assert.Equal("c-1", delivery.CharacterId);
        Assert.Equal("grant", delivery.Reason);
        Assert.Equal("operator", delivery.Actor);
        Assert.Equal("admin", delivery.Source);
        Assert.Equal(4, delivery.CatalogVersion);
        Assert.Equal("pending", delivery.State);
        Assert.Equal(1795000000, delivery.CreatedAt);
        Assert.Equal(0, delivery.AckedAt);
        Assert.Empty(delivery.AppliedCharacterId);
        Assert.Equal(new[] { "experience", "pelt" }, delivery.Entries.Select(e => e.ResourceId));
        Assert.Equal(new long[] { 12, 1 }, delivery.Entries.Select(e => e.Delta));
        Assert.Empty(page.Deliveries[1].CharacterId);
        var request = Assert.Single(handler.Requests);
        Assert.Equal("/v2/rpc/delivery_list_pending", request.Path);
        Assert.Equal("foo", request.Payload.GetProperty("game_id").GetString());
        Assert.Equal("alice", request.Payload.GetProperty("user_id").GetString());
        Assert.Equal("c-1", request.Payload.GetProperty("character_id").GetString());
        Assert.Equal(50, request.Payload.GetProperty("limit").GetInt32());
        Assert.Equal("previous", request.Payload.GetProperty("cursor").GetString());
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task AckAndAckReplayUseTheSameDeliveryAndCharacter(bool replayed)
    {
        var handler = new RpcHandler(() => Reply($$$"""
            {"success":true,"replayed":{{{replayed.ToString().ToLowerInvariant()}}},"delivery":{"delivery_id":"hub.del.9","state":"acked"}}
            """));
        using var client = Client(handler);
        var result = await client.DeliveryAckAsync("alice", "hub.del.9", "c-1");
        Assert.Equal(DeliveryAckOutcome.Acked, result.Outcome);
        Assert.Equal(replayed, result.Replayed);
        var request = Assert.Single(handler.Requests);
        Assert.Equal("/v2/rpc/delivery_ack", request.Path);
        Assert.Equal("foo", request.Payload.GetProperty("game_id").GetString());
        Assert.Equal("alice", request.Payload.GetProperty("user_id").GetString());
        Assert.Equal("hub.del.9", request.Payload.GetProperty("delivery_id").GetString());
        Assert.Equal("c-1", request.Payload.GetProperty("character_id").GetString());
    }

    [Theory]
    [InlineData(9, "character_mismatch", "character_mismatch")]
    [InlineData(5, "unknown_delivery: hub.del.9", "unknown_delivery")]
    [InlineData(5, "unknown_character: c-1", "unknown_character")]
    [InlineData(3, "invalid_field: character_id", "invalid_field")]
    [InlineData(7, "server-only rpc", "server-only rpc")]
    public async Task AckRefusalsAreDefinitive(int code, string message, string reason)
    {
        using var client = Client(new RpcHandler(() => Error(HttpStatusCode.BadRequest, code, message)));
        var result = await client.DeliveryAckAsync("alice", "hub.del.9", "c-1");
        Assert.Equal(DeliveryAckOutcome.Refused, result.Outcome);
        Assert.Equal(reason, result.Reason);
    }

    [Theory]
    [InlineData("timeout")]
    [InlineData("network")]
    [InlineData("internal")]
    [InlineData("malformed")]
    [InlineData("empty")]
    public async Task UnavailableDeliveryCallsNeverMasqueradeAsSuccess(string failure)
    {
        using var client = Client(new RpcHandler(() => failure switch
        {
            "timeout" => throw new TaskCanceledException("timeout"),
            "network" => throw new HttpRequestException("offline"),
            "internal" => Error(HttpStatusCode.InternalServerError, 13, "internal error"),
            "malformed" => new(HttpStatusCode.OK) { Content = new StringContent("broken") },
            _ => Reply("{}"),
        }));
        var page = await client.DeliveryListPendingAsync("alice", "c-1");
        Assert.Equal(EconomyApplyOutcome.Unknown, page.Outcome);
        Assert.Empty(page.Deliveries);
        Assert.Equal(DeliveryAckOutcome.Unknown, (await client.DeliveryAckAsync("alice", "hub.del.9", "c-1")).Outcome);
    }

    [Fact]
    public async Task EmptyPendingPageIsSuccessfulAndListRefusalIsVisible()
    {
        int attempts = 0;
        using var client = Client(new RpcHandler(() => ++attempts == 1
            ? Reply("""{"deliveries":null}""") : Error(HttpStatusCode.BadRequest, 3, "invalid_field: limit")));
        var page = await client.DeliveryListPendingAsync("alice", "c-1");
        Assert.Equal(EconomyApplyOutcome.Applied, page.Outcome);
        Assert.Empty(page.Deliveries);
        Assert.Empty(page.Cursor);
        page = await client.DeliveryListPendingAsync("alice", "c-1");
        Assert.Equal(EconomyApplyOutcome.Refused, page.Outcome);
        Assert.Equal("invalid_field", page.Reason);
    }

    private static Task<EconomyApplyResult> Apply(NakamaClient client) =>
        client.EconomyApplyAsync("alice", "gs.buy.test", "vendor_buy", 4, Entries);
    private static NakamaClient Client(HttpMessageHandler handler) =>
        new("http://nakama.test:7350", "key&secret", NullLogger.Instance, handler, "foo");
    private static HttpResponseMessage Reply(string payload) => new(HttpStatusCode.OK)
    {
        Content = new StringContent("{\"payload\":" + JsonSerializer.Serialize(payload) + "}")
    };
    private static HttpResponseMessage Error(HttpStatusCode status, int code, string message) => new(status)
    {
        Content = new StringContent(JsonSerializer.Serialize(new { code, message }))
    };
    private sealed class RpcHandler(Func<HttpResponseMessage> respond) : HttpMessageHandler
    {
        public List<(string Path, string Query, JsonElement Payload)> Requests { get; } = new();
        protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
        {
            string wrapped = await request.Content!.ReadAsStringAsync(ct);
            using var payload = JsonDocument.Parse(JsonSerializer.Deserialize<string>(wrapped)!);
            Requests.Add((request.RequestUri!.AbsolutePath, request.RequestUri.Query, payload.RootElement.Clone()));
            return respond();
        }
    }
}
