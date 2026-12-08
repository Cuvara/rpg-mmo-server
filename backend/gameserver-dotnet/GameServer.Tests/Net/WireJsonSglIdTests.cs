using System.Text;
using GameServer.Net;
using RpgMmo.Wire.V1;
using Xunit;
using Envelope = GameServer.Net.Envelope;

namespace GameServer.Tests.Net;

/// <summary>
/// <c>sgl_id</c> on <c>JoinTokenRequest</c> (field 3) and <c>JoinTokenResponse</c> (field 7)
/// in both encodings: the legacy JSON name matches <c>wire.proto</c> and the Go struct tag,
/// it is omitted when empty (Go <c>omitempty</c>, proto3 default-is-absent), and it
/// round-trips through both codecs.
/// </summary>
public class WireJsonSglIdTests
{
    private const string Id = "sgl1-sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

    private static T RoundTrip<T>(Envelope env) where T : class =>
        WireProtocol.GetPayload<T>(WireProtocol.DecodeBody(WireProtocol.EncodeBody(env)));

    private static string Json(Envelope env) => Encoding.UTF8.GetString(env.Payload);

    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public void JoinTokenRequest_SglId_RoundTrips(WireEncoding encoding)
    {
        var env = WireProtocol.NewEnvelope(MsgType.JoinToken,
            new JoinTokenRequest { Token = "t", ProtocolVersion = WireProtocol.ProtocolVersion, SglId = Id },
            encoding);
        if (encoding == WireEncoding.Json) Assert.Contains($"\"sgl_id\":\"{Id}\"", Json(env));

        var back = RoundTrip<JoinTokenRequest>(env);
        Assert.Equal(Id, back.SglId);
        Assert.Equal("t", back.Token);
        Assert.Equal(WireProtocol.ProtocolVersion, back.ProtocolVersion);
    }

    [Theory]
    [InlineData(WireEncoding.Json)]
    [InlineData(WireEncoding.Proto)]
    public void JoinTokenResponse_SglId_RoundTrips_OnSuccessAndRefusal(WireEncoding encoding)
    {
        var ok = WireProtocol.NewEnvelope(MsgType.JoinTokenResp,
            new JoinTokenResponse { Ok = true, UserId = "u1", TickRate = 20, ProtocolVersion = 3, SglId = Id },
            encoding);
        Assert.Equal(Id, RoundTrip<JoinTokenResponse>(ok).SglId);

        var refused = WireProtocol.NewEnvelope(MsgType.JoinTokenResp,
            new JoinTokenResponse
            {
                Ok = false,
                Error = WireProtocol.ReasonSglVersionMismatch,
                ProtocolVersion = WireProtocol.ProtocolVersion,
                SglId = Id,
            },
            encoding);
        if (encoding == WireEncoding.Json) Assert.Contains($"\"sgl_id\":\"{Id}\"", Json(refused));

        var back = RoundTrip<JoinTokenResponse>(refused);
        Assert.False(back.Ok);
        Assert.Equal(WireProtocol.ReasonSglVersionMismatch, back.Error);
        Assert.Equal(Id, back.SglId);
    }

    /// <summary>
    /// Empty is omitted, so the bytes a client built before the field sends and a server
    /// built before it answers are unchanged, and absent reads back as "".
    /// </summary>
    [Fact]
    public void EmptySglId_IsOmittedFromJson_AndReadsBackEmpty()
    {
        var req = WireProtocol.NewEnvelope(MsgType.JoinToken,
            new JoinTokenRequest { Token = "t" }, WireEncoding.Json);
        Assert.DoesNotContain("sgl_id", Json(req));
        Assert.Equal("", RoundTrip<JoinTokenRequest>(req).SglId);

        var resp = WireProtocol.NewEnvelope(MsgType.JoinTokenResp,
            new JoinTokenResponse { Ok = true, UserId = "u1" }, WireEncoding.Json);
        Assert.DoesNotContain("sgl_id", Json(resp));
        Assert.Equal("", RoundTrip<JoinTokenResponse>(resp).SglId);
    }

    /// <summary>A JSON null reads as absent rather than failing the join frame.</summary>
    [Fact]
    public void NullSglId_InJson_ReadsAsEmpty()
    {
        var env = new Envelope
        {
            Type = (byte)MsgType.JoinToken,
            Encoding = WireEncoding.Json,
            Payload = Encoding.UTF8.GetBytes("{\"token\":\"t\",\"sgl_id\":null}"),
        };
        Assert.Equal("", WireProtocol.GetPayload<JoinTokenRequest>(env).SglId);
    }
}
