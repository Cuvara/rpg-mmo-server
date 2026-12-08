using System.Collections.Concurrent;
using Microsoft.Extensions.Logging;
using GameServer.Net;
using GameServer.Net.Sealed;
using GameServer.Observability;
using GameServer.Server;
using RpgMmo.Wire.V1;
using Xunit;
using SglIdentity = global::Shared.GameLogic.SglIdentity;

namespace GameServer.Tests.Server;

/// <summary>
/// The Shared.GameLogic content id check on the game-server join (<c>JoinTokenRequest.sgl_id</c>).
/// </summary>
/// <remarks>
/// <para>
/// The protocol version says the client can parse the wire. It says nothing about whether
/// the deterministic logic the client predicts with is the logic this server runs: a client
/// on other SGL sources parses every snapshot and is still wrong about where it should be.
/// The promise tested here is that such a client is refused with a named reason that also
/// names this server's build, instead of being admitted to rubber-band.
/// </para>
/// <para>
/// Same harness and same shape as <see cref="ProtocolVersionHandshakeTests"/>: a real socket,
/// both encodings, because the failure being prevented is one the client has to see.
/// </para>
/// </remarks>
public class SglIdHandshakeTests
{
    /// <summary>A well-formed id that is not this build's.</summary>
    private const string OtherSglId =
        "sgl1-sha256:0000000000000000000000000000000000000000000000000000000000000000";

    private static GameMetrics NewMetrics() => new(HardeningHarness.MapId, $"test.{Guid.NewGuid():N}");

    [Fact]
    public void OtherSglId_IsNotThisBuild()
    {
        Assert.NotEqual(SglIdentity.Id, OtherSglId);
    }

    /// <summary>A client on this build's SGL sources joins and is told the id back.</summary>
    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public async Task MatchingSglId_IsAdmitted_AndEchoed(WireEncoding encoding)
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(metrics);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(
            client, "user-sgl-match", encoding: encoding, sglId: SglIdentity.Id);

        Assert.True(resp.Ok, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
        Assert.Equal(0, metrics.SglUnidentifiedHandshakes);
        Assert.Equal(0, metrics.SglMismatchWarnedHandshakes);
        Assert.Equal(0, metrics.HandshakesRejectedSglVersion);
        Assert.Equal(1, metrics.PlayersOnline);
    }

    /// <summary>
    /// The central case: a client on other SGL sources is refused with the named reason, the
    /// refusal carries THIS server's id, and the log names both ids.
    /// </summary>
    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public async Task MismatchedSglId_IsRefusedWithANamedReason(WireEncoding encoding)
    {
        using var metrics = NewMetrics();
        var logs = new CapturingLoggerFactory();
        await using var h = await HardeningHarness.StartAsync(metrics, loggerFactory: logs);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(
            client, "user-sgl-skew", encoding: encoding, sglId: OtherSglId);

        Assert.False(resp.Ok);
        Assert.Equal(WireProtocol.ReasonSglVersionMismatch, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
        Assert.Equal(WireProtocol.ProtocolVersion, resp.ProtocolVersion);

        // Counted as its own reason, not as protocol_version or malformed.
        Assert.Equal(1, metrics.HandshakesRejectedSglVersion);
        Assert.Equal(0, metrics.HandshakesRejectedProtocolVersion);
        Assert.Equal(0, metrics.HandshakesRejectedMalformed);
        Assert.Equal(0, metrics.PlayersOnline);

        Assert.True(logs.Logged(LogLevel.Warning, OtherSglId, SglIdentity.Id), logs.Dump());
    }

    /// <summary>
    /// A client built before the field sends no id. Under the shipping default it is admitted
    /// and counted: that counter is what says GAMESERVER_REQUIRE_SGL_ID=1 is safe.
    /// </summary>
    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public async Task UnidentifiedClient_IsAdmittedAndCounted(WireEncoding encoding)
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(metrics);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(client, "user-sgl-legacy", encoding: encoding);

        Assert.True(resp.Ok, resp.Error);
        // The echo rides the success path too, so even an old client can learn the id.
        Assert.Equal(SglIdentity.Id, resp.SglId);
        Assert.Equal(1, metrics.SglUnidentifiedHandshakes);
        Assert.Equal(0, metrics.HandshakesRejectedSglVersion);
        Assert.Equal(1, metrics.PlayersOnline);
    }

    /// <summary>
    /// With GAMESERVER_REQUIRE_SGL_ID=1 the same client is refused through the same named
    /// path as a mismatched one, not a second convention.
    /// </summary>
    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public async Task UnidentifiedClient_IsRefusedWhenRequired(WireEncoding encoding)
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(metrics, requireSglId: true);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(client, "user-sgl-legacy", encoding: encoding);

        Assert.False(resp.Ok);
        Assert.Equal(WireProtocol.ReasonSglVersionMismatch, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
        Assert.Equal(1, metrics.HandshakesRejectedSglVersion);
        Assert.Equal(0, metrics.SglUnidentifiedHandshakes);
        Assert.Equal(0, metrics.PlayersOnline);
    }

    /// <summary>Requiring an id must not become a blanket refusal.</summary>
    [Fact]
    public async Task MatchingSglId_SurvivesTheRequiredFlip()
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(metrics, requireSglId: true);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(client, "user-sgl-modern", sglId: SglIdentity.Id);

        Assert.True(resp.Ok, resp.Error);
        Assert.Equal(1, metrics.PlayersOnline);
    }

    /// <summary>
    /// GAMESERVER_SGL_MISMATCH=warn admits a mismatched client, counts it, and logs both ids.
    /// </summary>
    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public async Task WarnMode_AdmitsAMismatch_CountsIt_AndLogsBothIds(WireEncoding encoding)
    {
        using var metrics = NewMetrics();
        var logs = new CapturingLoggerFactory();
        await using var h = await HardeningHarness.StartAsync(
            metrics, sglMismatch: SglMismatchPolicy.Warn, loggerFactory: logs);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(
            client, "user-sgl-warn", encoding: encoding, sglId: OtherSglId);

        Assert.True(resp.Ok, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
        Assert.Equal(1, metrics.SglMismatchWarnedHandshakes);
        Assert.Equal(0, metrics.HandshakesRejectedSglVersion);
        Assert.Equal(1, metrics.PlayersOnline);

        Assert.True(logs.Logged(LogLevel.Warning, OtherSglId, SglIdentity.Id), logs.Dump());
    }

    /// <summary>Warn governs a different id only; under require, an empty one is still refused.</summary>
    [Fact]
    public async Task WarnMode_DoesNotAdmitAnUnidentifiedClientUnderRequire()
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(
            metrics, requireSglId: true, sglMismatch: SglMismatchPolicy.Warn);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(client, "user-sgl-legacy");

        Assert.False(resp.Ok);
        Assert.Equal(WireProtocol.ReasonSglVersionMismatch, resp.Error);
        Assert.Equal(0, metrics.SglMismatchWarnedHandshakes);
    }

    /// <summary>
    /// The SGL check precedes JWT verification, like the version check, so a client that is
    /// both on other sources AND unauthenticated is told about its build.
    /// </summary>
    [Fact]
    public async Task SglRefusal_OutranksAnInvalidToken()
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(metrics);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinBadTokenAsync(
            client, protocolVersion: WireProtocol.ProtocolVersion, sglId: OtherSglId);

        Assert.False(resp.Ok);
        Assert.Equal(WireProtocol.ReasonSglVersionMismatch, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
    }

    /// <summary>
    /// The wire version is checked first: a client that cannot parse the schema is told
    /// that, and every refusal, whatever its reason, still names this server's SGL id.
    /// </summary>
    [Fact]
    public async Task ProtocolVersionRefusal_ComesFirst_AndCarriesTheSglId()
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(metrics);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(
            client, "user-both-skewed", protocolVersion: WireProtocol.ProtocolVersion + 1, sglId: OtherSglId);

        Assert.False(resp.Ok);
        Assert.Equal(WireProtocol.ReasonProtocolVersionMismatch, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
        Assert.Equal(1, metrics.HandshakesRejectedProtocolVersion);
        Assert.Equal(0, metrics.HandshakesRejectedSglVersion);
    }

    /// <summary>
    /// A listener that requires a sealed session refuses an SGL mismatch through the same
    /// named path: the check runs on the join frame, before the sealed handshake, which only
    /// starts after a successful join reply. Both encodings: the JSON client is refused for
    /// its build before the encoding refusal is reached.
    /// </summary>
    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public async Task SealedListener_RefusesAMismatchWithTheNamedReason(WireEncoding encoding)
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(
            metrics, sealedTransport: SealedRequirement.Required);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(
            client, "user-sealed-skew", encoding: encoding, sglId: OtherSglId);

        Assert.False(resp.Ok);
        Assert.Equal(WireProtocol.ReasonSglVersionMismatch, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
        Assert.Equal(1, metrics.HandshakesRejectedSglVersion);
        Assert.Equal(0, metrics.PlayersOnline);
    }

    /// <summary>
    /// The sealed listener's own join-reply refusal (a JSON client cannot seal) is built
    /// outside SendError, and names this server's SGL id as well.
    /// </summary>
    [Fact]
    public async Task SealedListener_EncodingRefusal_CarriesTheSglId()
    {
        using var metrics = NewMetrics();
        await using var h = await HardeningHarness.StartAsync(
            metrics, sealedTransport: SealedRequirement.Required);

        using var client = await h.ConnectAsync();
        var resp = await HardeningHarness.SendJoinAsync(
            client, "user-sealed-json", encoding: WireEncoding.Json, sglId: SglIdentity.Id);

        Assert.False(resp.Ok);
        Assert.Equal(SealedRefusalReason.EncodingCannotSeal, resp.Error);
        Assert.Equal(SglIdentity.Id, resp.SglId);
    }

    /// <summary>The decision table, including the combinations a socket test repeats.</summary>
    [Theory]
    // peer is: "match", "other" or "" (not advertised)
    [InlineData("match", false, SglMismatchPolicy.Refuse, SglIdCheck.Verdict.Matched)]
    [InlineData("match", true, SglMismatchPolicy.Refuse, SglIdCheck.Verdict.Matched)]
    [InlineData("match", true, SglMismatchPolicy.Warn, SglIdCheck.Verdict.Matched)]
    [InlineData("", false, SglMismatchPolicy.Refuse, SglIdCheck.Verdict.AdmittedUnidentified)]
    [InlineData("", false, SglMismatchPolicy.Warn, SglIdCheck.Verdict.AdmittedUnidentified)]
    [InlineData("", true, SglMismatchPolicy.Refuse, SglIdCheck.Verdict.RefusedUnidentified)]
    [InlineData("", true, SglMismatchPolicy.Warn, SglIdCheck.Verdict.RefusedUnidentified)]
    [InlineData("other", false, SglMismatchPolicy.Refuse, SglIdCheck.Verdict.RefusedMismatch)]
    [InlineData("other", true, SglMismatchPolicy.Refuse, SglIdCheck.Verdict.RefusedMismatch)]
    [InlineData("other", false, SglMismatchPolicy.Warn, SglIdCheck.Verdict.AdmittedMismatch)]
    [InlineData("other", true, SglMismatchPolicy.Warn, SglIdCheck.Verdict.AdmittedMismatch)]
    public void Check_DecisionTable(string peer, bool require, SglMismatchPolicy policy, SglIdCheck.Verdict expected)
    {
        string peerId = peer switch { "match" => SglIdentity.Id, "other" => OtherSglId, _ => "" };
        Assert.Equal(expected, SglIdCheck.Check(peerId, SglIdentity.Id, require, policy));
    }

    /// <summary>The id is a content hash: case differs, sources differ.</summary>
    [Fact]
    public void Check_IsOrdinal()
    {
        Assert.Equal(SglIdCheck.Verdict.RefusedMismatch,
            SglIdCheck.Check(SglIdentity.Id.ToUpperInvariant(), SglIdentity.Id, false, SglMismatchPolicy.Refuse));
    }

    [Fact]
    public void ForLog_BoundsAnArbitraryPeerId()
    {
        Assert.Equal(SglIdentity.Id, SglIdCheck.ForLog(SglIdentity.Id));
        string huge = new('x', 10_000);
        Assert.True(SglIdCheck.ForLog(huge).Length <= SglIdCheck.MaxLoggedIdLength + 3);
    }

    [Fact]
    public void ForLog_ReplacesControlAndNonAsciiCharacters()
    {
        Assert.Equal("a??b?c?d?!", SglIdCheck.ForLog("a\r\nb\u001bc\u0000dé!"));
        Assert.DoesNotContain('\n', SglIdCheck.ForLog("x\ny"));
        Assert.DoesNotContain('\r', SglIdCheck.ForLog("x\ry"));
        Assert.Equal("x?y", SglIdCheck.ForLog("x\ny"));
        Assert.Equal("sgl1-sha256:ab", SglIdCheck.ForLog("sgl1-sha256:ab"));
        string hostile = new string('\n', 10_000);
        string logged = SglIdCheck.ForLog(hostile);
        Assert.Equal(SglIdCheck.MaxLoggedIdLength + 3, logged.Length);
        Assert.DoesNotContain('\n', logged);
    }

    [Theory]
    [InlineData(null, false)]
    [InlineData("", false)]
    [InlineData("0", false)]
    [InlineData(" 1 ", true)]
    [InlineData("1", true)]
    public void RequireKnob_ParsesValidValues(string? raw, bool expected)
    {
        Assert.True(SglIdCheck.TryParseRequire(raw, out bool require, out string? error), error);
        Assert.Equal(expected, require);
        Assert.Null(error);
    }

    [Theory]
    [InlineData("true")]
    [InlineData("yes")]
    [InlineData("2")]
    [InlineData("on")]
    public void RequireKnob_RejectsUnknownValues(string raw)
    {
        Assert.False(SglIdCheck.TryParseRequire(raw, out _, out string? error));
        Assert.NotNull(error);
        Assert.Contains("GAMESERVER_REQUIRE_SGL_ID", error);
        Assert.Contains(raw, error);
    }

    [Theory]
    [InlineData(null, SglMismatchPolicy.Refuse)]
    [InlineData("", SglMismatchPolicy.Refuse)]
    [InlineData("refuse", SglMismatchPolicy.Refuse)]
    [InlineData("REFUSE", SglMismatchPolicy.Refuse)]
    [InlineData("warn", SglMismatchPolicy.Warn)]
    [InlineData(" Warn ", SglMismatchPolicy.Warn)]
    public void MismatchKnob_ParsesValidValues(string? raw, SglMismatchPolicy expected)
    {
        Assert.True(SglIdCheck.TryParseMismatchPolicy(raw, out var policy, out string? error), error);
        Assert.Equal(expected, policy);
        Assert.Null(error);
    }

    [Theory]
    [InlineData("allow")]
    [InlineData("off")]
    [InlineData("warning")]
    [InlineData("1")]
    public void MismatchKnob_RejectsUnknownValues(string raw)
    {
        Assert.False(SglIdCheck.TryParseMismatchPolicy(raw, out _, out string? error));
        Assert.NotNull(error);
        Assert.Contains("GAMESERVER_SGL_MISMATCH", error);
        Assert.Contains(raw, error);
    }

    /// <summary>Clients branch on this string; it follows the bare-token convention.</summary>
    [Fact]
    public void MismatchReason_IsABareToken()
    {
        Assert.Equal("sgl_version_mismatch", WireProtocol.ReasonSglVersionMismatch);
        Assert.DoesNotContain(" ", WireProtocol.ReasonSglVersionMismatch);
    }

    /// <summary>Keeps every formatted log line so a test can assert both ids were named.</summary>
    private sealed class CapturingLoggerFactory : ILoggerFactory
    {
        private readonly ConcurrentQueue<(LogLevel Level, string Message)> _entries = new();

        public bool Logged(LogLevel level, params string[] fragments) =>
            _entries.Any(e => e.Level == level
                              && fragments.All(f => e.Message.Contains(f, StringComparison.Ordinal)));

        public string Dump() =>
            "captured log:\n" + string.Join("\n", _entries.Select(e => $"[{e.Level}] {e.Message}"));

        public ILogger CreateLogger(string categoryName) => new Sink(_entries);
        public void AddProvider(ILoggerProvider provider) { }
        public void Dispose() { }

        private sealed class Sink(ConcurrentQueue<(LogLevel Level, string Message)> entries) : ILogger
        {
            public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;
            public bool IsEnabled(LogLevel logLevel) => true;
            public void Log<TState>(LogLevel logLevel, EventId eventId, TState state,
                Exception? exception, Func<TState, Exception?, string> formatter) =>
                entries.Enqueue((logLevel, formatter(state, exception)));
        }
    }
}
