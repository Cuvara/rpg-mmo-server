using System.Diagnostics;
using Google.Protobuf;
using GameServer.Net;
using GameServer.Observability;
using GameServer.Persistence;
using Microsoft.Extensions.Logging;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Components;
using Shared.GameLogic.Content;
using Shared.GameLogic.Gameplay;

namespace GameServer.Commands;

/// <summary>
/// Customer commands (ADR-36): requests in
/// <see cref="GameplayOpcodes.FirstCustomerRequest"/>-<see cref="GameplayOpcodes.LastCustomerRequest"/>
/// are routed to the customer's <c>CommandHooks</c> through a table built once at boot. The
/// engine checks everything the hook returns before it sends a push or commits state.
/// </summary>
public sealed partial class CommandRouter
{
    private readonly ContentDatabase? _content;
    private volatile CustomerCommandTable _customerTable;

    // Per-opcode Stopwatch timestamp of the last Warning (0 = never), one array per kind of warning.
    private readonly long[] _failureWarnedAt = new long[CustomerOpcodeCount];
    private readonly long[] _slowWarnedAt = new long[CustomerOpcodeCount];

    private const int CustomerOpcodeCount = (int)(GameplayOpcodes.LastCustomerRequest - GameplayOpcodes.FirstCustomerRequest + 1);

    /// <summary>
    /// Replaces the customer hooks and rebuilds the boot table. For tests only: production uses
    /// the static <c>CommandHooks</c> installed by the constructor. Throws like boot does.
    /// </summary>
    internal void UseCustomerHooks(ICustomerCommandHooks hooks) =>
        _customerTable = CustomerCommandTable.Build(hooks, _logger);

    /// <summary>How many customer opcodes the current table registers.</summary>
    internal int RegisteredCustomerOpcodes => _customerTable.RegisteredCount;

    // The engine compares with the constants, never with GameplayOpcodes.IsCustomerRequest:
    // a predicate body is customer code (ADR-36 decision 1).
    private static bool IsCustomerRequestOpcode(uint opcode) =>
        opcode >= GameplayOpcodes.FirstCustomerRequest && opcode <= GameplayOpcodes.LastCustomerRequest;

    /// <summary>ADR-36 decision 3, steps 3-6, on the read loop. No customer code runs here.</summary>
    private void AdmitCustomer(Connection conn, CommandRequest request)
    {
        CustomerCommandTable table = _customerTable;
        if (!table.TryGetRateClass(request.Opcode, out int rateClass))
        {
            RejectCustomer(conn, request.Seq, GameplayErrors.UnknownOpcode);
            return;
        }

        if (request.Payload.Length > CommandLimits.MaxRequestPayload)
        {
            RejectCustomer(conn, request.Seq, GameplayErrors.InvalidPayload);
            return;
        }

        if (!conn.Commands.TryTakeCustomerClass(table, rateClass, _clock()))
        {
            RejectCustomer(conn, request.Seq, GameplayErrors.RateLimited);
            return;
        }

        if (!conn.Commands.TryEnqueue(request, this, conn))
            RejectCustomer(conn, request.Seq, GameplayErrors.RateLimited);
    }

    /// <summary>Answers a request with one of the fixed reasons, counted in both the customer and the shared counters.</summary>
    private void RejectCustomer(Connection conn, uint seq, string reason)
    {
        _metrics?.RecordCustomerCommandRejected(reason);
        Reject(conn, seq, reason);
    }

    /// <summary>
    /// ADR-36 decision 3, step 7, on the connection's worker. Synchronous: the hook's
    /// <c>ref struct</c> arguments never cross an <c>await</c>, and the success path has no
    /// closure, delegate, LINQ, boxing or string formatting.
    /// </summary>
    private void ExecuteCustomer(Connection conn, CommandRequest request)
    {
        CustomerCommandTable table = _customerTable;
        uint opcode = request.Opcode;
        if (!table.TryGetRateClass(opcode, out _))
        {
            // Only reachable after a test swapped the table between enqueue and run.
            RejectCustomer(conn, request.Seq, GameplayErrors.UnknownOpcode);
            return;
        }

        CustomerCommandBuffers buf = conn.Commands.CustomerBuffers;
        string? failedCheck = null;
        Exception? thrown = null;
        bool handlerOk = false;
        string failCode = string.Empty;
        int responseLength = 0;
        int pushCount = 0;
        double elapsedMs = 0;

        try
        {
            string characterId = _sessions.TryGet(conn.UserId, out CharacterBinding binding)
                ? binding.CharacterId
                : string.Empty;

            Vec3 position;
            bool hasPosition;
            if (_positionLookup != null)
            {
                Vec3? looked = _positionLookup(conn.UserId);
                hasPosition = looked.HasValue;
                position = looked.GetValueOrDefault();
            }
            else
            {
                hasPosition = _world.TryGetPlayerPosition(conn.UserId, out position);
            }

            ContentDatabase content = _catalog?.Invoke()?.Content ?? _content ?? ContentDatabase.Empty;

            Buffer.BlockCopy(buf.State, 0, buf.Scratch, 0, CommandLimits.SessionStateBytes);
            var context = new CommandContext(
                conn.UserId, characterId, conn.PeerProtocolVersion, hasPosition, position, content, buf.Scratch);
            var reply = new CommandReply(buf.Response, buf.PushBuffer, CommandLimits.MaxPushes);

            CommandOutcome outcome;
            long started = Stopwatch.GetTimestamp();
            try
            {
                outcome = table.Hooks.Handle(opcode, request.Payload.Span, in context, ref reply);
            }
            finally
            {
                elapsedMs = (Stopwatch.GetTimestamp() - started) * 1000.0 / Stopwatch.Frequency;
                _metrics?.RecordCustomerCommandDuration(elapsedMs);
            }

            // Output check (ADR-36 decision 2): every value read back is untrusted.
            if (!outcome.IsOk)
            {
                string error = outcome.Error;
                if (IsValidErrorCode(error)) failCode = error;
                else failedCheck = "error code";
            }
            else
            {
                handlerOk = true;
                responseLength = reply.ResponseLength;
                if (responseLength < 0 || responseLength > buf.Response.Length)
                {
                    failedCheck = "response length";
                }
                else
                {
                    pushCount = reply.PushCount;
                    if (pushCount < 0 || pushCount > CommandLimits.MaxPushes)
                    {
                        failedCheck = "push count";
                    }
                    else
                    {
                        // Copy each checked push into engine-owned memory so the send pass
                        // never reads the customer's reply again.
                        for (int i = 0; i < pushCount; i++)
                        {
                            if (!reply.TryGetPush(i, out uint pushOpcode, out ReadOnlySpan<byte> pushPayload))
                            {
                                failedCheck = "push read";
                                break;
                            }

                            if (pushOpcode < GameplayOpcodes.FirstCustomerPush || pushOpcode > GameplayOpcodes.LastCustomerPush)
                            {
                                failedCheck = "push opcode";
                                break;
                            }

                            if (pushPayload.Length > CommandLimits.MaxPushPayload)
                            {
                                failedCheck = "push payload size";
                                break;
                            }

                            pushPayload.CopyTo(new Span<byte>(buf.PushCopy, i * CommandLimits.MaxPushPayload, pushPayload.Length));
                            buf.PushOpcodes[i] = pushOpcode;
                            buf.PushLengths[i] = pushPayload.Length;
                        }
                    }
                }
            }
        }
        catch (Exception ex)
        {
            thrown = ex;
            failedCheck = "exception";
        }

        if (elapsedMs > CommandLimits.HandlerWarnMilliseconds && ShouldWarn(_slowWarnedAt, opcode))
        {
            _logger.LogWarning("Customer command {Opcode} for {UserId} took {ElapsedMs:F1} ms (warning above {LimitMs} ms)",
                opcode, conn.UserId, elapsedMs, CommandLimits.HandlerWarnMilliseconds);
        }

        if (failedCheck != null)
        {
            if (ShouldWarn(_failureWarnedAt, opcode))
            {
                _logger.LogWarning(thrown, "Customer command {Opcode} for {UserId} failed the output check: {Check}",
                    opcode, conn.UserId, failedCheck);
            }

            RejectCustomer(conn, request.Seq, GameplayErrors.Unavailable);
            return;
        }

        if (!handlerOk)
        {
            // A valid Fail: no push, previous state kept. The customer's code reaches the client,
            // never a metric label.
            string reason = IsGameplayErrorCode(failCode) ? failCode : GameMetrics.CustomerReasonCustomerError;
            _metrics?.RecordCustomerCommandRejected(reason);
            Reject(conn, request.Seq, failCode, reason);
            return;
        }

        for (int i = 0; i < pushCount; i++)
        {
            conn.SendControl(WireProtocol.NewEnvelope(MsgType.ServerPush,
                new ServerPush
                {
                    Opcode = buf.PushOpcodes[i],
                    Payload = ByteString.CopyFrom(buf.PushCopy, i * CommandLimits.MaxPushPayload, buf.PushLengths[i]),
                },
                conn.Encoding));
        }

        // The response bytes come from the engine's own buffer, never from a span the reply returns.
        byte[] response = responseLength == 0 ? Array.Empty<byte>() : new byte[responseLength];
        if (responseLength > 0) Buffer.BlockCopy(buf.Response, 0, response, 0, responseLength);
        _metrics?.RecordCustomerCommandAccepted();
        Accept(conn, request.Seq, response);

        Buffer.BlockCopy(buf.Scratch, 0, buf.State, 0, CommandLimits.SessionStateBytes);
    }

    /// <summary>At most one Warning per minute per opcode; <paramref name="stamps"/> holds Stopwatch timestamps.</summary>
    private static bool ShouldWarn(long[] stamps, uint opcode)
    {
        int index = (int)(opcode - GameplayOpcodes.FirstCustomerRequest);
        long now = Stopwatch.GetTimestamp();
        if (now == 0) now = 1;
        long last = Volatile.Read(ref stamps[index]);
        if (last != 0 && now - last < Stopwatch.Frequency * 60L) return false;
        return Interlocked.CompareExchange(ref stamps[index], now, last) == last;
    }

    /// <summary>True for <c>^[a-z][a-z0-9_]{0,31}$</c>, checked without a regex.</summary>
    private static bool IsValidErrorCode(string? code)
    {
        if (code == null || code.Length == 0 || code.Length > 32) return false;
        char first = code[0];
        if (first < 'a' || first > 'z') return false;
        for (int i = 1; i < code.Length; i++)
        {
            char c = code[i];
            if (!((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_')) return false;
        }

        return true;
    }

    private static bool IsGameplayErrorCode(string code)
    {
        switch (code)
        {
            case GameplayErrors.UnknownOpcode:
            case GameplayErrors.InvalidPayload:
            case GameplayErrors.RateLimited:
            case GameplayErrors.NotFound:
            case GameplayErrors.OutOfRange:
            case GameplayErrors.SlotMismatch:
            case GameplayErrors.InventoryFull:
            case GameplayErrors.NotOwner:
            case GameplayErrors.Unavailable:
            case GameplayErrors.InsufficientBalance:
            case GameplayErrors.CapExceeded:
            case GameplayErrors.NotForSale:
            case GameplayErrors.LevelTooLow:
                return true;
            default:
                return false;
        }
    }
}
