using System.Threading.Channels;
using GameServer.Net.Transport;
using Microsoft.Extensions.Logging;
using RpgMmo.Wire.V1;

namespace GameServer.Net;

/// <summary>
/// Represents a single player connection. Manages read/write loops over the
/// transport's byte stream using a bounded channel for the send queue
/// (capacity 64, drops oldest on full).
/// </summary>
/// <remarks>
/// The transport is deliberately abstracted behind <see cref="ITransportConnection"/>:
/// the length-prefixed codec only needs a reliable ordered stream, which the KCP
/// session provides, so nothing in this class depends on the transport underneath.
/// </remarks>
/// <summary>
/// One item in a connection's send queue: either an envelope that is already built, or a
/// marker meaning "a snapshot is staged for you to encode".
///
/// <para>The marker exists so that snapshot encoding happens on the write task, at the
/// moment the frame is about to go out, rather than on the tick thread. Both kinds share
/// one channel with a single reader, which is what makes ordering a property of the
/// structure rather than of discipline: tick N+1's frame physically cannot overtake tick
/// N's, because one task writes them in the order it dequeues them.</para>
/// </summary>
internal readonly struct SendItem
{
    /// <summary>Non-null for a pre-built envelope; null for a snapshot marker or a wake.</summary>
    public readonly Envelope? Envelope;

    /// <summary>
    /// True for a wake-up: "the control lane has something", carrying nothing itself. See
    /// <see cref="Connection.SendControl"/>.
    /// </summary>
    public readonly bool IsWake;

    private SendItem(Envelope? envelope, bool wake)
    {
        Envelope = envelope;
        IsWake = wake;
    }

    public static SendItem Snapshot => new(null, false);

    public static SendItem Wake => new(null, true);

    public static SendItem For(Envelope envelope) => new(envelope, false);
}

public sealed class Connection : IDisposable
{
    /// <summary>User ID associated with this connection (set after JWT validation).</summary>
    public string UserId { get; }

    /// <summary>
    /// Wire protocol version the peer advertised in its join (0 = unversioned), recorded per
    /// connection at the handshake. Decides the snapshot shape (see
    /// <see cref="GameServer.Snapshot.SnapshotDeltaState.PeerProtocolVersion"/>, which is set
    /// from it) and whether the command channel is open (protocol 3, ADR-30).
    /// </summary>
    public uint PeerProtocolVersion
    {
        get => _peerProtocolVersion;
        init
        {
            _peerProtocolVersion = value;
            DeltaState.PeerProtocolVersion = value;
        }
    }

    private readonly uint _peerProtocolVersion;

    /// <summary>
    /// Per-connection command-channel state (rate limit bucket, ordered work queue). Created
    /// with the connection; untouched unless the peer sends a command.
    /// </summary>
    internal GameServer.Commands.CommandSession Commands { get; } = new();

    /// <summary>Cancelled when the connection closes. For work owned by this connection.</summary>
    internal CancellationToken Closing => _closingToken;

    // The loops below read this cached token, never _cts.Token. CancellationTokenSource.Token
    // throws ObjectDisposedException once the source is disposed, and the source can be
    // disposed while a loop is still on the stack: a graceful MsgDisconnect runs Close()
    // from inside the read loop's handler, the connection handler's finally then runs
    // Dispose(), and the read loop resumes only after both. Reading _cts.Token in its loop
    // condition there logged "Read loop error ... The CancellationTokenSource has been
    // disposed" on the graceful leave (I4 churn matrix, churn-i4-c2-graceful). The write
    // loop has the same exposure when a newer login supersedes the connection mid-write
    // ("Write loop error", churn-i4-lc2-jitter-abrupt). Close() always cancels before
    // Dispose() frees the source, so the cached token is already cancelled by then and
    // the loops end cleanly.
    private readonly CancellationToken _closingToken;

    /// <summary>
    /// Per-connection snapshot delta encoder state. Lives and dies with the connection,
    /// so a reconnecting client always starts from a fresh keyframe.
    /// </summary>
    public GameServer.Snapshot.SnapshotDeltaState DeltaState { get; }

    /// <summary>
    /// Set by the map-transfer handler after it has done the full teardown itself
    /// (entity removed, <c>PlayerLeft</c> recorded, connection unregistered). The
    /// connection handler's <c>finally</c> checks this and skips its own teardown —
    /// without the flag every successful transfer decremented <c>players_online</c>
    /// twice and scheduled a 30s hold for an entity that was no longer in the world.
    /// </summary>
    /// <remarks>
    /// <b>volatile</b> for the same reason as <see cref="Encoding"/>: written by the
    /// transfer task, read by the connection-handler task after the read loop exits —
    /// different threads, and a stale <c>false</c> re-creates the double teardown.
    /// </remarks>
    public bool Transferred => _transferred;
    private volatile bool _transferred;

    /// <summary>Mark this connection as torn down by a map transfer. One-way.</summary>
    public void MarkTransferred() => _transferred = true;

    /// <summary>
    /// Set by the duplicate-login kick after it has done the full teardown itself —
    /// the same contract (and the same <c>finally</c>-skip) as <see cref="Transferred"/>.
    /// A kicked connection must schedule NO reconnect hold: its join token is spent
    /// and a newer login owns the user, so there is nothing legitimate to reconnect.
    /// </summary>
    /// <remarks>
    /// <b>volatile</b> like <see cref="Transferred"/>: written by the kick-consumer
    /// task, read by the connection-handler task after the read loop exits.
    /// </remarks>
    public bool Kicked => _kicked;
    private volatile bool _kicked;

    /// <summary>
    /// True once the client said it is leaving (a <c>disconnect</c> frame), as opposed to
    /// the connection dropping. A graceful leave is saved and released at once; only a drop
    /// gets the reconnect hold. Set before the close, so the teardown it triggers sees it.
    /// </summary>
    public bool Left => _left;
    private volatile bool _left;

    /// <summary>Mark this connection as a graceful leave. See <see cref="Left"/>.</summary>
    public void MarkLeft() => _left = true;

    /// <summary>Mark this connection as torn down by a duplicate-login kick. One-way.</summary>
    public void MarkKicked() => _kicked = true;

    /// <summary>
    /// The <c>jti</c> claim of the join token this connection authenticated with.
    /// This is the duplicate-login kick's discriminator: a
    /// <c>session_superseded</c> event names the OLD session's jti, and only the
    /// connection whose <see cref="JoinJti"/> equals it is kicked — so a late
    /// event can never hit the newer login's connection (which joined with a
    /// different, freshly minted jti). Immutable after the handshake; empty only
    /// on the throwaway pre-handshake connection.
    /// </summary>
    public string JoinJti { get; init; } = "";

    /// <summary>
    /// Per-session key for this connection, derived from the join-token secret and
    /// <see cref="JoinJti"/> — never received from the client and never transmitted.
    /// </summary>
    /// <remarks>
    /// <para>
    /// Empty when the server has no join-token secret or the token carried no jti. Nothing
    /// consumes it yet: the AEAD that will use it is a separate change. It is derived and
    /// held here now so that the key exists per session before any cipher depends on it,
    /// and so that the derivation is exercised on every real join rather than only in a
    /// test.
    /// </para>
    /// <para>
    /// <b>It must never be logged, echoed in an error, or published.</b>
    /// <see cref="GameServer.Net.Security.SessionKey"/> renders as a redacted marker
    /// through every string path for that reason, and a test asserts the serialised
    /// <c>/status</c> payload contains no key material.
    /// </para>
    /// </remarks>
    public GameServer.Net.Security.SessionKey SessionKey { get; init; }

    private GameServer.Net.Sealed.SealedSession? _sealedInbound;
    private GameServer.Net.Sealed.SealedSession? _sealedOutbound;

    /// <summary>True once the sealed handshake has completed on this connection.</summary>
    internal bool IsSealed => _sealedOutbound is not null;

    /// <summary>
    /// Install the two one-direction sealed sessions produced by the handshake.
    /// </summary>
    /// <remarks>
    /// <para>
    /// Called exactly once, between the join reply and the start of the read/write loops,
    /// so no frame is ever written half-sealed. Two sessions, not one: each direction has
    /// its own key, which is what makes the counter nonce safe (see
    /// <see cref="GameServer.Net.Sealed.SealedFrame.WriteNonce"/>).
    /// </para>
    /// <para>
    /// From here on every frame in both directions is sealed. There is no per-message
    /// choice and no way back to cleartext — a protocol that can be talked down to
    /// cleartext will be.
    /// </para>
    /// </remarks>
    internal void InstallSealedSession(
        GameServer.Net.Sealed.SealedSession inbound, GameServer.Net.Sealed.SealedSession outbound)
    {
        _sealedInbound = inbound;
        _sealedOutbound = outbound;
    }

    /// <summary>
    /// Build the wire frame for an envelope, sealing it when a sealed session is in force.
    /// </summary>
    /// <remarks>
    /// The sealed path allocates where the cleartext snapshot path reuses buffers. That is
    /// a known cost, not an oversight: correctness first, and the reuse machinery is
    /// reachable later by giving SealedSession a buffer-writing overload. It is recorded
    /// here rather than discovered in a profile.
    /// </remarks>
    private byte[] EncodeFrame(Envelope env)
    {
        if (_sealedOutbound is null) return WireProtocol.Encode(env);
        return WireProtocol.Frame(_sealedOutbound.Seal(WireProtocol.EncodeBody(env)));
    }

    /// <summary>
    /// Wire encoding this connection speaks, latched from the first frame decoded
    /// on it and used for every reply.
    /// </summary>
    /// <remarks>
    /// The server never chooses an encoding; it answers in whatever the client
    /// used. That is what lets one server binary serve Protobuf and legacy JSON
    /// clients at once, and lets the gateway, the game server and the Unity
    /// client be upgraded in any order. Defaults to
    /// <see cref="WireEncoding.Json"/> so a reply that somehow precedes any read
    /// stays on the legacy encoding.
    /// </remarks>
    /// <remarks>
    /// <b>volatile:</b> this is written by the read loop and read by the tick
    /// loop, which are different tasks on different threads. A byte-sized write
    /// cannot tear, but without a memory barrier the tick loop could keep
    /// reading a stale value indefinitely and go on serializing snapshots in
    /// the wrong encoding for a client that has already switched.
    /// </remarks>
    private volatile WireEncoding _encoding;

    /// <inheritdoc cref="_encoding"/>
    public WireEncoding Encoding
    {
        get => _encoding;
        private set => _encoding = value;
    }

    /// <summary>
    /// Reusable AOI scratch, <b>double buffered</b>. The tick's gather phase fills one
    /// while the write task may still be encoding the other.
    ///
    /// <para>Two is provably enough: a buffer is only handed to the encoder by
    /// <see cref="TakePendingSnapshot"/>, and the gather phase reuses the pending slot's
    /// buffer while the job is still unclaimed, so at most one buffer is ever being
    /// encoded and at most one is being written.</para>
    ///
    /// <para><b>Thread affinity:</b> index <see cref="_gatherBuffer"/> is written only by
    /// the tick thread; the index handed out to the encoder is read only by the write
    /// task. The handover itself is the only shared state and is under
    /// <see cref="_snapshotLock"/>.</para>
    /// </summary>
    private readonly GameServer.World.EntityView[][] _aoiBuffers =
    {
        Array.Empty<GameServer.World.EntityView>(),
        Array.Empty<GameServer.World.EntityView>(),
    };

    private readonly object _snapshotLock = new();

    // Snapshot delivery trace (#473): Stopwatch stamps of the staged job, written with it
    // under _snapshotLock, and the copies the claim takes. Plain fields, read only when
    // SnapshotTrace is set.
    private long _pendingGatherTs;
    private long _pendingEnqueueTs;
    private int _pendingQueueDepth;
    private long _claimedGatherTs;
    private long _claimedEnqueueTs;
    private int _claimedQueueDepth;

    /// <summary>
    /// Protocol 3 stat/status copies, double-buffered in step with <see cref="_aoiBuffers"/>
    /// (same index, same ownership rules). Filled only when the peer speaks protocol 3.
    /// </summary>
    private readonly GameServer.Snapshot.SnapshotV3Gather[] _v3Gathers =
    {
        new GameServer.Snapshot.SnapshotV3Gather(),
        new GameServer.Snapshot.SnapshotV3Gather(),
    };

    /// <summary>
    /// Buffer the tick thread gathers into. Flipped by the <b>tick thread</b> and only
    /// when the previous job was already claimed — so the buffer an encoder is holding
    /// is never the one being written, and an unclaimed job is overwritten in its own
    /// buffer. Flipping it from the write task instead would race with the gather's read
    /// of it.
    /// </summary>
    private int _gatherBuffer;

    /// <summary>Buffer index the staged job refers to.</summary>
    private int _pendingBuffer;

    /// <summary>Set while a staged snapshot is waiting to be encoded.</summary>
    private bool _snapshotPending;

    /// <summary>See the call site in <see cref="GatherSnapshotView"/>. Tests only.</summary>
    internal Action? BetweenGatherLocksForTest;

    private int _pendingCount;

    /// <summary>
    /// Observer position the staged gather was taken around. Staged with the buffer
    /// rather than re-read at encode time: by then the tick has moved on and the encoder
    /// would prioritise entities against a position the snapshot was not built for.
    /// </summary>
    private Shared.GameLogic.Components.Vec2 _pendingAnchor;
    private ulong _pendingTick;
    private ulong _pendingAckTick;

    /// <summary>
    /// Base tick that applied the input <see cref="_pendingAckTick"/> acknowledges, staged with
    /// it (<c>ack_applied_tick</c>). Encoded only for a protocol 3 peer; see
    /// <c>SnapshotDeltaState.Encode</c>.
    /// </summary>
    private ulong _pendingAckAppliedTick;
    private int _pendingKeyframeInterval;

    /// <summary>
    /// Events staged for this connection, ACCUMULATED across gathers rather than replaced.
    /// </summary>
    /// <remarks>
    /// <para>
    /// <b>This is where the coalescing policy stops being lossless.</b> Overwriting a
    /// staged snapshot loses nothing because state is level-triggered: the newer gather
    /// already describes everything the older one would have. Events are the opposite —
    /// they are the occurrences that produced that state, and the newer gather does not
    /// contain the older one's. Staging them the same way would silently drop a damage
    /// number every time a connection fell a tick behind, which is exactly the load under
    /// which a player is most likely to be in combat.
    /// </para>
    /// <para>
    /// So they append. The list is drained only by <see cref="TakePendingSnapshot"/>, which
    /// runs when a snapshot is actually claimed for encoding, so an event survives as many
    /// coalesced gathers as it takes for a frame to be sent.
    /// </para>
    /// <para>
    /// <b>Bounded.</b> A connection whose write task has stalled would otherwise accumulate
    /// events without limit. Past <see cref="MaxStagedEvents"/> the OLDEST are dropped, not
    /// the newest: a client catching up needs the recent world, and a damage number from
    /// four seconds ago has no one left to inform.
    /// </para>
    /// </remarks>
    private readonly List<GameServer.Snapshot.PendingGameEvent> _pendingEvents = new();

    /// <summary>
    /// Most events one connection may have staged. Beyond this the oldest are discarded and
    /// counted in <see cref="SnapshotEventsDropped"/>.
    /// </summary>
    public const int MaxStagedEvents = 256;

    private long _snapshotEventsDropped;

    /// <summary>
    /// Events discarded because this connection had more staged than
    /// <see cref="MaxStagedEvents"/>. Non-zero means a write task fell far enough behind
    /// that occurrences were lost — which presents to a player as missing damage numbers,
    /// not as a stall, so it needs its own counter to be attributable at all.
    /// </summary>
    public long SnapshotEventsDropped => Interlocked.Read(ref _snapshotEventsDropped);

    /// <summary>
    /// World-stable key of this connection's own entity, or
    /// <see cref="GameServer.Snapshot.PendingGameEvent.NoKey"/> before it is known.
    /// Latched at gather time and used to address private events.
    /// </summary>
    private int _observerKey = GameServer.Snapshot.PendingGameEvent.NoKey;

    /// <summary>
    /// Read everything this connection needs for its snapshot out of the world, into
    /// buffers this connection owns, and stage it for the write task to encode.
    ///
    /// <para>Called inside a single <see cref="GameServer.World.EcsWorld.ReadAll"/> scope
    /// for the whole broadcast. Nothing here serializes: the tick thread's entire share
    /// of a snapshot is now this gather plus a flag.</para>
    ///
    /// <para><b>Coalescing is the back-pressure policy, and it is lossless.</b> If a
    /// staged snapshot has not been claimed yet, this overwrites it — newest state wins.
    /// That loses nothing, because encoding is lazy: a snapshot that was never encoded
    /// never advanced the delta encoder's <c>_lastSent</c>, so the next one it does
    /// encode carries every change since the last snapshot actually <i>sent</i>. The
    /// previous design was the opposite way round and lost data: it encoded on the tick,
    /// advanced <c>_lastSent</c>, and only then handed the envelope to a bounded channel
    /// that drops the oldest under load — so a dropped frame's updates were gone until
    /// the next keyframe.</para>
    /// </summary>
    /// <returns>
    /// False when this connection's own entity could not be resolved, in which case
    /// NOTHING was staged and the caller should count the tick as skipped for this viewer.
    /// </returns>
    internal bool GatherSnapshotView(
        GameServer.World.WorldReader reader, float radius, ulong tick, int keyframeInterval,
        GameServer.Snapshot.TickEventBuffer? tickEvents = null)
    {
        // The trace's one null check on this path; the stamp is taken only when it is on.
        bool traced = SnapshotTrace != null;
        long gatherTs = traced ? System.Diagnostics.Stopwatch.GetTimestamp() : 0;

        if (!reader.TryGetSnapshotAnchor(UserId, out var anchor, out ulong ackTick, out ulong ackAppliedTick))
        {
            // The result used to be discarded. On failure the anchor is default(Vec2) —
            // (0, 0) — so the AOI centred on the world ORIGIN, which on this map is the
            // single most populated point: enemies spawn on a ring of radius 13 about it
            // and walk inward (Scaffolding/EnemyAiSystems.cs). The connection therefore
            // received a busy, plausible world of six mobs animating correctly, none of
            // it anywhere near the player, with every counter clean — a failure that
            // produces a believable result instead of an error (#385).
            //
            // Skipping is right rather than merely safe: a connection whose own entity
            // cannot be resolved has nothing meaningful to be told about where it is, and
            // the next tick retries. Returning before the buffer swap below means no job
            // is staged and no marker is enqueued, so the write task is undisturbed.
            if (Interlocked.Exchange(ref _anchorMissingLogged, 1) == 0)
            {
                _logger.LogWarning(
                    "Snapshot anchor unresolved for user {UserId} at tick {Tick}; skipping this " +
                    "viewer's gather. Logged once per connection — the count is in " +
                    "snapshot_anchor_missing. Expected briefly around join and despawn; " +
                    "sustained means the connection outlived its entity.",
                    UserId, tick);
            }

            return false;
        }

        int index;
        lock (_snapshotLock)
        {
            // Claimed jobs release their buffer, so move to the other one. An unclaimed
            // job is overwritten where it already is — but it must be RECLAIMED first:
            // "unclaimed" checked here without latching would be free to become claimed
            // one instruction after this lock releases, handing the write task the very
            // buffer the gather below is refilling. Clearing the flag makes a concurrent
            // TakePendingSnapshot return false — the surplus-marker path it already
            // handles — and the second lock republishes the job when the refill is done.
            if (!_snapshotPending)
            {
                _gatherBuffer ^= 1;
            }
            else
            {
                _snapshotPending = false;
                // The write task has not claimed the previous gather yet, so this one
                // replaces it and that tick's frame is never sent. Positionally it loses
                // nothing -- the delta is computed against the last frame actually SENT --
                // but the client receives one fewer snapshot than the server staged, and
                // that is the whole of the gap between `snapshots_sent_total` (which counts
                // stagings) and what a client measures arriving. Counted so the two can be
                // told apart: a client seeing fewer frames than the server sent is either
                // this, or a client that is not reading its socket, and those have opposite
                // fixes.
                Interlocked.Increment(ref _snapshotsCoalesced);
            }

            index = _gatherBuffer;
        }

        // Test seam: the claim window this method must survive is exactly here — after
        // the first lock released and before the refill below writes the buffer. Lets a
        // test drive a TakePendingSnapshot at that instruction boundary. Null in
        // production; the null check is one branch per gather.
        BetweenGatherLocksForTest?.Invoke();

        int count = reader.GetEntitiesInRange(anchor, radius, _aoiBuffers[index]);
        if (count > _aoiBuffers[index].Length)
        {
            // Headroom, not exact size: growing to exactly `count` reallocates and
            // repeats the O(all entities) rescan again at count+1 — during ramps,
            // which is exactly when the tick can least afford it (#249). Same policy
            // as SnapshotFrameWriter.GrowingBufferWriter.
            _aoiBuffers[index] = new GameServer.World.EntityView[count + (count >> 2)];
            count = reader.GetEntitiesInRange(anchor, radius, _aoiBuffers[index]);
        }

        // Protocol 3: copy the variable-length state (stat blocks, statuses) while the read
        // lock is still held; the write task encodes later, outside it. A protocol 2 peer
        // never pays for this.
        if (PeerProtocolVersion >= 3)
        {
            int captured = Math.Min(count, _aoiBuffers[index].Length);
            _v3Gathers[index].Capture(reader, _aoiBuffers[index].AsSpan(0, captured));
        }

        // Latched every gather rather than once at join: an entity that despawned and
        // respawned keeps its stable key (EntityIdRef.Stable is never reassigned), but a
        // connection that joined before its entity existed would otherwise hold NoKey
        // forever and never receive a private event.
        if (reader.TryGetStableKey(UserId, out int observerKey))
        {
            _observerKey = observerKey;
        }

        // Published for the tick loop to aggregate. This is what the server CONSIDERED
        // in-interest for this connection, which is a different number from what the client
        // merged, and the two differing is its own defect class (#161). Without it, "the
        // wire is delivering nine" is an inference on both sides at once.
        Volatile.Write(ref _lastGatherCount, count);

        lock (_snapshotLock)
        {
            _pendingBuffer = index;
            _pendingCount = count;
            _pendingAnchor = anchor;
            _pendingTick = tick;
            _pendingAckTick = ackTick;
            _pendingAckAppliedTick = ackAppliedTick;
            _pendingKeyframeInterval = keyframeInterval;
            _snapshotPending = true;
            if (traced)
            {
                // Stamped with the job, under its lock, so a claim can never pair this job
                // with another gather's stamps. Depth is read before this job's marker goes
                // in: what is already queued ahead of it.
                _pendingGatherTs = gatherTs;
                _pendingEnqueueTs = System.Diagnostics.Stopwatch.GetTimestamp();
                _pendingQueueDepth = _sendChannel.Reader.Count;
            }

            // Appended under the same lock that publishes the job, so the write task never
            // sees a job whose events are half written.
            if (tickEvents != null && tickEvents.Count > 0)
            {
                StageEventsLocked(tickEvents);
            }
        }

        // A marker every gather, never conditionally.
        //
        // Gating this on "no job already pending" looks like an obvious optimisation and
        // is a starvation bug: the send queue is bounded and drops the OLDEST item when
        // full, so a dropped marker would leave the job pending forever, no further
        // marker would ever be enqueued, and that connection would stop sending snapshots
        // permanently. Surplus markers are free — the claim returns false and the write
        // task moves on.
        _sendChannel.Writer.TryWrite(SendItem.Snapshot);
        return true;
    }

    /// <summary>
    /// Claim the staged snapshot, if there is one. Called only by the write task.
    /// Returns false for a surplus marker, which is normal and harmless.
    /// </summary>
    internal bool TakePendingSnapshot(
        out GameServer.World.EntityView[] buffer, out int count,
        out ulong tick, out ulong ackTick, out int keyframeInterval,
        out Shared.GameLogic.Components.Vec2 anchor)
        => TakePendingSnapshot(out buffer, out count, out tick, out ackTick, out keyframeInterval,
                               out anchor, out _, out _, out _);

    /// <summary>
    /// Claim the staged snapshot and DRAIN its events, if there is one. Called only by the
    /// write task.
    /// </summary>
    /// <remarks>
    /// The events are handed out into a buffer this connection owns and are cleared from the
    /// staging list in the same locked step. Draining anywhere else — before the encode, or
    /// after the write — would either lose them when the claim turns out to be a surplus
    /// marker, or deliver them twice when two markers race.
    /// </remarks>
    internal bool TakePendingSnapshot(
        out GameServer.World.EntityView[] buffer, out int count,
        out ulong tick, out ulong ackTick, out int keyframeInterval,
        out Shared.GameLogic.Components.Vec2 anchor,
        out GameServer.Snapshot.PendingGameEvent[] events, out int eventCount, out int observerKey)
        => TakePendingSnapshot(out buffer, out count, out tick, out ackTick, out keyframeInterval,
                               out anchor, out events, out eventCount, out observerKey, out _);

    /// <summary>
    /// Claim the staged snapshot with its events and, for a protocol 3 peer, the stat/status
    /// copies taken with it (<paramref name="v3"/> is null below protocol 3).
    /// </summary>
    internal bool TakePendingSnapshot(
        out GameServer.World.EntityView[] buffer, out int count,
        out ulong tick, out ulong ackTick, out int keyframeInterval,
        out Shared.GameLogic.Components.Vec2 anchor,
        out GameServer.Snapshot.PendingGameEvent[] events, out int eventCount, out int observerKey,
        out GameServer.Snapshot.SnapshotV3Gather? v3)
        => TakePendingSnapshot(out buffer, out count, out tick, out ackTick, out keyframeInterval,
                               out anchor, out events, out eventCount, out observerKey, out v3, out _);

    /// <summary>
    /// The full claim: everything above plus <paramref name="ackAppliedTick"/>, the base tick
    /// that applied the input <paramref name="ackTick"/> acknowledges. Staged and claimed under
    /// the same lock as <paramref name="ackTick"/>, so the pair always describes one input.
    /// </summary>
    internal bool TakePendingSnapshot(
        out GameServer.World.EntityView[] buffer, out int count,
        out ulong tick, out ulong ackTick, out int keyframeInterval,
        out Shared.GameLogic.Components.Vec2 anchor,
        out GameServer.Snapshot.PendingGameEvent[] events, out int eventCount, out int observerKey,
        out GameServer.Snapshot.SnapshotV3Gather? v3, out ulong ackAppliedTick)
    {
        lock (_snapshotLock)
        {
            v3 = null;
            if (!_snapshotPending)
            {
                buffer = Array.Empty<GameServer.World.EntityView>();
                count = 0; tick = 0; ackTick = 0; keyframeInterval = 0; anchor = default;
                ackAppliedTick = 0;
                events = Array.Empty<GameServer.Snapshot.PendingGameEvent>();
                eventCount = 0;
                observerKey = GameServer.Snapshot.PendingGameEvent.NoKey;
                return false;
            }

            buffer = _aoiBuffers[_pendingBuffer];
            count = _pendingCount;
            if (PeerProtocolVersion >= 3) v3 = _v3Gathers[_pendingBuffer];
            tick = _pendingTick;
            ackTick = _pendingAckTick;
            ackAppliedTick = _pendingAckAppliedTick;
            keyframeInterval = _pendingKeyframeInterval;
            anchor = _pendingAnchor;
            observerKey = _observerKey;
            _claimedGatherTs = _pendingGatherTs;
            _claimedEnqueueTs = _pendingEnqueueTs;
            _claimedQueueDepth = _pendingQueueDepth;

            eventCount = _pendingEvents.Count;
            if (eventCount == 0)
            {
                events = Array.Empty<GameServer.Snapshot.PendingGameEvent>();
            }
            else
            {
                if (_eventDrain.Length < eventCount)
                {
                    // Headroom, not exact size, for the reason the AOI buffer gives: growing
                    // to exactly the count reallocates again at count+1, during precisely the
                    // bursts this path exists to survive.
                    _eventDrain = new GameServer.Snapshot.PendingGameEvent[eventCount + (eventCount >> 2)];
                }
                _pendingEvents.CopyTo(_eventDrain);
                events = _eventDrain;
                _pendingEvents.Clear();
            }

            _snapshotPending = false;
            return true;
        }
    }

    /// <summary>
    /// Reused drain buffer for staged events. Owned by this connection and handed only to
    /// its own write task, exactly like the AOI buffers.
    /// </summary>
    private GameServer.Snapshot.PendingGameEvent[] _eventDrain =
        Array.Empty<GameServer.Snapshot.PendingGameEvent>();

    /// <summary>
    /// Copy this tick's events into the staging list, dropping the oldest past the cap.
    /// Caller holds <see cref="_snapshotLock"/>.
    /// </summary>
    private void StageEventsLocked(GameServer.Snapshot.TickEventBuffer tickEvents)
    {
        var produced = tickEvents.Events;
        for (int i = 0; i < produced.Count; i++)
        {
            if (_pendingEvents.Count >= MaxStagedEvents)
            {
                // Drop the OLDEST, not this one. A client catching up needs the recent
                // world; an occurrence from four seconds ago has no one left to inform.
                // RemoveAt(0) is O(n) and that is acceptable precisely because reaching this
                // branch at all means the connection is already failing to keep up — the
                // copy is not what is wrong with it.
                _pendingEvents.RemoveAt(0);
                Interlocked.Increment(ref _snapshotEventsDropped);
            }

            _pendingEvents.Add(produced[i]);
        }
    }

    /// <summary>
    /// Serialization buffers for this connection's snapshots. Per-connection, like
    /// <see cref="DeltaState"/>, and touched only by this connection's write task — so no
    /// pool is ever shared across threads.
    /// </summary>
    private readonly GameServer.Snapshot.SnapshotFrameWriter _frameWriter = new();

    private readonly ITransportConnection _transport;
    private readonly Stream _stream;

    /// <summary>
    /// Reused frame scratch for every read on this connection. Safe because reads are
    /// strictly sequential here: ReadOneAsync runs only during the handshake, before
    /// the read loop starts, and the read loop is the single reader afterwards. The
    /// decoded envelope never aliases it — see WireProtocol.DecodeBody's span overload.
    /// </summary>
    private readonly FrameReadBuffer _readScratch = new();

    /// <summary>
    /// Serializes every writer of <see cref="_stream"/>. The write task is the normal
    /// writer, but it is not the only one: <see cref="WriteOneAsync"/> carries the
    /// transfer responses and the shutdown notice, and those are sent while the write
    /// task is still live and mid-snapshot. A stream supports one concurrent writer,
    /// not two — an interleave splices one frame into another and corrupts the
    /// length-prefixed framing at exactly the moment a transfer or shutdown frame
    /// goes out, which is when the client most needs a clean one.
    /// </summary>
    /// <remarks>
    /// Never disposed: disposing a <see cref="SemaphoreSlim"/> with a pending
    /// WaitAsync is undefined, teardown ordering between Close() and a parked write
    /// task is not guaranteed, and an untouched AvailableWaitHandle means there is
    /// no unmanaged state to free — the GC reclaims it with the connection.
    /// </remarks>
    private readonly SemaphoreSlim _streamWriteMutex = new(1, 1);
    /// <summary>
    /// Gathers that replaced a staged snapshot the write task had not claimed yet, so that
    /// tick's frame was never sent. See <see cref="GatherSnapshotView"/>.
    /// </summary>
    /// <remarks>
    /// Backed by a field written with <see cref="Interlocked"/>: the tick thread writes
    /// it, the write task's counter is its sibling below, and both are read cross-thread
    /// by <see cref="TakeSnapshotCounters"/> — plain increments could lose updates and
    /// under-report, and a bad reading of exactly these counters has already sent a live
    /// investigation the wrong way (#249).
    /// </remarks>
    internal long SnapshotsCoalesced => Volatile.Read(ref _snapshotsCoalesced);

    private long _snapshotsCoalesced;

    /// <summary>
    /// Snapshot frames this connection has actually written to its socket.
    /// </summary>
    /// <remarks>
    /// The only figure comparable with what a client counts arriving. `snapshots.sent`
    /// counts stagings and `snapshots.coalesced` counts the ones a later gather replaced;
    /// neither says how many frames left the process, and a client measuring fewer frames
    /// than the server staged could be explained by either. Measured live at 14.2/s against
    /// 15/s staged, with coalescing at zero, this is what closes the question.
    /// </remarks>
    internal long SnapshotFramesWritten => Volatile.Read(ref _snapshotFramesWritten);

    private long _snapshotFramesWritten;

    /// <summary>
    /// Bytes of snapshot frames this connection has written to its socket, including the
    /// envelope and the 4-byte length prefix.
    /// </summary>
    /// <remarks>
    /// Measured at the socket, not inside the encoder, and that is the point: the
    /// downlink budget is expressed in snapshot PAYLOAD bytes, so a counter taken from
    /// the encoder would report the thing the budget already controls and say nothing
    /// about what the link actually carried. This is the number to divide by wall time
    /// when comparing against ADR-7's &lt; 50 KB/s per-client mobile threshold.
    /// </remarks>
    internal long SnapshotBytesWritten => Volatile.Read(ref _snapshotBytesWritten);

    private long _snapshotBytesWritten;

    private long _reportedCoalesced;
    private long _reportedFramesWritten;
    private long _reportedBytesWritten;

    /// <summary>
    /// What this connection has coalesced and written since the last call.
    /// </summary>
    /// <remarks>
    /// Deltas are taken HERE, per connection, rather than by summing the running totals of
    /// whichever connections happen to be in the tick's scratch array. That sum is not a
    /// delta: a connection joining or leaving moves it by that connection's whole history,
    /// and the reading is then wrong by an unbounded amount for as long as the session
    /// lasts. Measured, it reported 17 frames/s written while two clients were each counting
    /// 14.4/s arriving -- a figure that cannot be true, and the kind of counter that sends
    /// an investigation in the wrong direction.
    /// </remarks>
    internal void TakeSnapshotCounters(
        out long coalesced, out long framesWritten, out long bytesWritten,
        out long entitiesShed, out long removalsDeferred, out int maxShedAge)
    {
        long c = SnapshotsCoalesced;
        long w = SnapshotFramesWritten;
        long b = SnapshotBytesWritten;

        coalesced = c - _reportedCoalesced;
        framesWritten = w - _reportedFramesWritten;
        bytesWritten = b - _reportedBytesWritten;

        _reportedCoalesced = c;
        _reportedFramesWritten = w;
        _reportedBytesWritten = b;

        DeltaState.TakeBudgetCounters(out entitiesShed, out removalsDeferred, out maxShedAge);
    }

    private readonly Channel<SendItem> _sendChannel;

    /// <summary>
    /// The control lane: replies and notices a client must not lose (command results, server
    /// pushes, transfer replies, kicks). Bounded but NEVER drop-oldest: a full control lane
    /// closes the connection instead (<see cref="SendControl"/>). Drained by the write task
    /// before every item of <see cref="_sendChannel"/>.
    /// </summary>
    /// <remarks>
    /// Why a second queue rather than a priority flag: <see cref="_sendChannel"/> drops the
    /// OLDEST item when its 64 slots are full, which is the right policy for snapshot markers
    /// and heartbeats (the next one supersedes) and the wrong one for a CommandResult (the
    /// client awaits exactly one per request, ADR-30) or a TransferMapResp.
    /// </remarks>
    private readonly Channel<Envelope> _controlChannel;

    /// <summary>Capacity of the control lane. Overflow closes the connection.</summary>
    public const int ControlLaneCapacity = 256;

    private long _controlOverflows;

    /// <summary>Times this connection was closed because its control lane was full.</summary>
    public long ControlOverflows => Interlocked.Read(ref _controlOverflows);

    private readonly CancellationTokenSource _cts;
    /// <summary>
    /// 0 until the first unresolved snapshot anchor is logged for this connection. The
    /// gather runs at tick rate, so logging every occurrence would bury the log under a
    /// condition that is one event, not thousands.
    /// </summary>
    private int _anchorMissingLogged;

    /// <summary>
    /// Entities the last gather found in this connection's area of interest — what the
    /// server considered in-interest, before any budget or schedule shed anything.
    /// </summary>
    private int _lastGatherCount;

    /// <summary>
    /// Entities the last gather found in this connection's area of interest.
    /// </summary>
    /// <remarks>
    /// Distinct from what the client received. The budget defers, the schedule withholds,
    /// and the encoder can fail; a client reporting fewer entities than this means loss
    /// somewhere in that chain, and a client reporting the same number means the area of
    /// interest genuinely contained that many (#161).
    /// </remarks>
    internal int LastGatherCount => Volatile.Read(ref _lastGatherCount);

    private readonly ILogger _logger;
    // Close lifecycle, three states rather than a bool.
    //
    // A single "already closing" flag is being asked to mean two different things
    // — close BEGUN and close COMPLETE — and Dispose() needs the second. When
    // Close() returned early it told Dispose() "someone else is closing", never
    // "closing has finished", so Dispose() could free the CancellationTokenSource
    // while the other thread was still between its CAS and its Cancel(). That
    // threw ObjectDisposedException out of GameServerHost.ShutdownAsync, which
    // under Agones means terminate fails instead of draining.
    private const int StateOpen = 0;
    private const int StateClosing = 1;
    private const int StateClosed = 2;
    private int _closeState;

    /// <summary>
    /// Managed thread id of the Close() currently in flight, 0 when none is.
    ///
    /// Close() cancels the token source, and cancellation callbacks — including the
    /// resumption of every loop parked on that token — run INLINE on the cancelling
    /// thread. So a cancelled heartbeat or read loop can complete its connection
    /// handler, and that handler can call Dispose(), all on the same stack, below
    /// the Close() that started it. Dispose() has to recognise that stack: spinning
    /// there waits on a frame it is itself blocking.
    /// </summary>
    private int _closingThreadId;

    /// <summary>
    /// Set when a Dispose() re-entered on the closing thread and had to leave the
    /// token source alone. Close() frees it on that Dispose()'s behalf once the
    /// teardown it was in the middle of is actually finished.
    /// </summary>
    private int _disposeDeferred;

    /// <summary>Heartbeat interval — both sides send MsgPing at this cadence.</summary>
    private static readonly TimeSpan PingInterval = TimeSpan.FromSeconds(10);

    /// <summary>If no MsgPong arrives within this window the connection is declared dead.</summary>
    private static readonly TimeSpan PongTimeout = TimeSpan.FromSeconds(30);

    /// <summary>
    /// Monotonic timestamp (ms since epoch) of the last received MsgPong, or
    /// connection creation time. Written by the read loop, read by the heartbeat
    /// task — both through <see cref="Volatile"/> so no lock is needed.
    /// </summary>
    private long _lastPongMs;

    /// <summary>The peer address, for logging.</summary>
    public string RemoteEndPoint => _transport.RemoteEndPoint;

    /// <summary>Creates a connection over an already-accepted transport connection.</summary>
    /// <param name="encoding">
    /// Encoding this connection starts on. The join handshake runs on a
    /// throwaway connection over the same socket and the real one is built
    /// afterwards, so the encoding the client already demonstrated has to be
    /// handed over explicitly — otherwise the very first reply would silently
    /// fall back to legacy JSON.
    /// </param>
    public Connection(string userId, ITransportConnection transport, ILogger logger,
        WireEncoding encoding = WireEncoding.Json)
    {
        UserId = userId;
        // Keyframe phase is derived from the user id, so it is stable across runs and
        // across reconnects of the same player.
        DeltaState = new GameServer.Snapshot.SnapshotDeltaState(
            GameServer.Snapshot.SnapshotDeltaState.PhaseFor(userId))
        {
            // The player's own entity carries the user id, so the delta encoder can
            // recognise it and keep it out of the downlink budget's shedding — see
            // SnapshotDeltaState.SelfId.
            SelfId = userId,
        };
        Encoding = encoding;
        _transport = transport;
        _stream = transport.Stream;
        _logger = logger;
        _cts = new CancellationTokenSource();

        _lastPongMs = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();

        _closingToken = _cts.Token;

        _sendChannel = Channel.CreateBounded<SendItem>(new BoundedChannelOptions(DataLaneCapacity)
        {
            FullMode = BoundedChannelFullMode.DropOldest,
            SingleReader = true,
            SingleWriter = false
        }, _ => Interlocked.Increment(ref _sendDroppedOldest));
        _kcpCounters = transport as IKcpCountersSource;

        // FullMode.Wait makes TryWrite report "full" instead of discarding anything.
        _controlChannel = Channel.CreateBounded<Envelope>(new BoundedChannelOptions(ControlLaneCapacity)
        {
            FullMode = BoundedChannelFullMode.Wait,
            SingleReader = true,
            SingleWriter = false
        });
    }

    /// <summary>Capacity of the drop-oldest data lane (snapshot markers and heartbeats).</summary>
    internal const int DataLaneCapacity = 64;

    private static long s_nextConnectionId;

    /// <summary>
    /// Process-unique connection number, in creation order. The snapshot trace's
    /// <c>conn_id</c>: a user id is not unique over a run (a reconnect reuses it).
    /// </summary>
    public long ConnectionId { get; } = Interlocked.Increment(ref s_nextConnectionId);

    /// <summary>
    /// Snapshot delivery trace sink (<c>GAMESERVER_SNAPSHOT_TRACE</c>), or null when off.
    /// Set before the write task starts. Null costs one check per gather and per write.
    /// </summary>
    public GameServer.Observability.SnapshotTrace? SnapshotTrace { get; set; }

    /// <summary>
    /// Per-frame KCP delivery trace (<c>&lt;GAMESERVER_SNAPSHOT_TRACE&gt;.delivery.csv</c>, #473), or
    /// null when off. Setting it attaches a sink for this connection to the KCP session (a
    /// transport that is not KCP ignores it) and makes the write task track every snapshot
    /// frame. Set before the write task starts.
    /// </summary>
    public GameServer.Observability.SnapshotDeliveryTrace? DeliveryTrace
    {
        get => _deliveryTrace;
        set
        {
            _deliveryTrace = value;
            if (_transport is not IKcpDeliveryTracking tracking) return;
            tracking.DeliverySink = value?.CreateSink(ConnectionId, UserId);
            _deliveryTracking = value != null ? tracking : null;
        }
    }

    private GameServer.Observability.SnapshotDeliveryTrace? _deliveryTrace;
    private IKcpDeliveryTracking? _deliveryTracking;

    /// <summary>
    /// Track the snapshot frame just written and flushed for delivery (#473). Caller holds
    /// <see cref="_streamWriteMutex"/>, so the session's queued-byte offset is this frame's end.
    /// Returns the hand-over timestamp, or 0 when delivery tracking is off (nothing is read).
    /// </summary>
    private long TrackDeliveryInWriteMutex(ulong worldTick)
    {
        var tracking = _deliveryTracking;
        if (tracking == null) return 0;
        long handedTs = System.Diagnostics.Stopwatch.GetTimestamp();
        tracking.TrackDelivery(worldTick, handedTs);
        return handedTs;
    }

    private readonly IKcpCountersSource? _kcpCounters;
    private long _sendDroppedOldest;

    /// <summary>Items in the data lane right now (snapshot markers, heartbeats).</summary>
    public int SendQueueDepth => _sendChannel.Reader.Count;

    /// <summary>
    /// Items the data lane discarded to make room (DropOldest), cumulative for this
    /// connection. A dropped snapshot marker is harmless (the job stays staged; see
    /// <see cref="GatherSnapshotView"/>); a dropped heartbeat is a lost ping reply.
    /// </summary>
    public long SendDroppedOldest => Interlocked.Read(ref _sendDroppedOldest);

    /// <summary>
    /// The KCP session's ARQ counters, or <see cref="KcpSessionCounters.Unavailable"/> when the
    /// transport is not KCP. Takes the session lock: scrape and trace use only.
    /// </summary>
    public KcpSessionCounters ReadKcpCounters() =>
        _kcpCounters?.ReadKcpCounters() ?? KcpSessionCounters.Unavailable;

    /// <summary>Enqueue an envelope for sending. Non-blocking; drops oldest if full.</summary>
    /// <remarks>
    /// For traffic that a newer item supersedes (heartbeats). Anything a client must receive
    /// exactly once goes through <see cref="SendControl"/>.
    /// </remarks>
    public void Send(Envelope env)
    {
        if (_cts.IsCancellationRequested) return;
        _sendChannel.Writer.TryWrite(SendItem.For(env));
    }

    /// <summary>
    /// Enqueue a control message (CommandResult, ServerPush, TransferMapResp, Kick,
    /// Disconnect) on the control lane: never dropped to make room, written before any queued
    /// snapshot or heartbeat. Non-blocking.
    /// </summary>
    /// <returns>
    /// False when the connection is closing, or when the lane is full - in which case the
    /// connection is CLOSED: a peer that lets <see cref="ControlLaneCapacity"/> control
    /// messages pile up is not reading, and silently dropping one would break the
    /// one-result-per-request contract it relies on.
    /// </returns>
    /// <remarks>
    /// A message that must precede an immediate close (a kick, then Close) should use
    /// <see cref="WriteOneAsync"/>, which completes the write first; closing completes this lane
    /// and whatever is still queued in it is not written.
    /// </remarks>
    public bool SendControl(Envelope env)
    {
        if (_cts.IsCancellationRequested) return false;
        if (!_controlChannel.Writer.TryWrite(env))
        {
            if (_cts.IsCancellationRequested) return false;
            Interlocked.Increment(ref _controlOverflows);
            _logger.LogWarning(
                "Control lane full ({Capacity}) for user {UserId}; closing the connection rather than drop a control message",
                ControlLaneCapacity, UserId);
            Close();
            return false;
        }

        // Wake the write task. The data lane drops its OLDEST item when full, so this wake
        // always gets in; and when the lane is full the write task is busy with it anyway and
        // drains the control lane before each item it takes.
        _sendChannel.Writer.TryWrite(SendItem.Wake);
        return true;
    }

    /// <summary>Write every queued control message. Write task only.</summary>
    private async Task DrainControlAsync()
    {
        while (_controlChannel.Reader.TryRead(out Envelope? env))
        {
            byte[] frame = EncodeFrame(env);
            await _streamWriteMutex.WaitAsync(_closingToken);
            try
            {
                await _stream.WriteAsync(frame, _closingToken);
                await _stream.FlushAsync(_closingToken);
            }
            finally { _streamWriteMutex.Release(); }
        }
    }

    /// <summary>
    /// Read loop: continuously reads envelopes from the wire and dispatches them via the handler.
    /// Returns when the connection is closed or an error occurs.
    /// </summary>
    /// <summary>
    /// Highest client input tick observed ON ARRIVAL for this connection, used by
    /// <see cref="GameServer.Observability.FrameOrderProbe"/> to detect reordering at the
    /// decode step. Read-loop thread only — one read loop per connection — so it needs no
    /// synchronisation, exactly like <see cref="Encoding"/>.
    ///
    /// <para>Deliberately separate from <c>InputCursor.LastInputTick</c>, which is the
    /// simulation's cursor and is advanced in the tick loop AFTER ingest queueing. That one
    /// reports post-queue order; this one reports arrival order.</para>
    /// </summary>
    internal ulong HighestInputTickSeen;

    public async Task ReadLoopAsync(Func<Connection, Envelope, Task> handler)
    {
        try
        {
            while (!_closingToken.IsCancellationRequested)
            {
                var env = await WireProtocol.DecodeAsync(_stream, _readScratch, _sealedInbound, _closingToken);
                if (env == null) break; // clean EOF

                Encoding = env.Encoding;
                await handler(this, env);
            }
        }
        catch (OperationCanceledException) { /* expected on close */ }
        catch (SealedFrameRejectedException)
        {
            // Named separately from a plain disconnect on purpose: a rejected sealed frame
            // and a client closing its socket are the same teardown but very different
            // events, and a security check that cannot be told from normal traffic is not
            // one anyone will notice firing.
            _logger.LogWarning(
                "Sealed frame rejected for user {UserId}; closing. not_authenticated={NotAuth} " +
                "replayed={Replayed} forward_jump={Jump} not_sealed={NotSealed}",
                UserId,
                _sealedInbound?.RejectedNotAuthenticated ?? 0,
                _sealedInbound?.RejectedReplayed ?? 0,
                _sealedInbound?.RejectedForwardJump ?? 0,
                _sealedInbound?.RejectedNotSealed ?? 0);
        }
        catch (IOException) { /* peer disconnect */ }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Read loop error for user {UserId}", UserId);
        }
    }

    /// <summary>
    /// Write loop: dequeues envelopes from the send channel and writes them to the wire.
    /// Returns when the channel is completed or the connection is closed.
    /// </summary>
    public async Task WriteLoopAsync()
    {
        try
        {
            await foreach (var item in _sendChannel.Reader.ReadAllAsync(_closingToken))
            {
                // Control first, every time: nothing on the data lane may delay a command
                // result or a transfer reply behind it.
                await DrainControlAsync();
                if (item.IsWake) continue;

                Envelope? env = item.Envelope;
                var isSnapshot = false;
                ulong snapshotTick = 0;

                if (env == null)
                {
                    // Snapshot marker: encode now, on this task, immediately before the
                    // write. If the job was already superseded by a newer gather this
                    // claims the newer one; if it was claimed by an earlier marker there
                    // is nothing to do and the marker is simply dropped.
                    if (!TakePendingSnapshot(out var buffer, out int count, out ulong tick,
                                             out ulong ackTick, out int keyframeInterval,
                                             out var anchor, out var stagedEvents,
                                             out int stagedEventCount, out int observerKey,
                                             out var v3Gather, out ulong ackAppliedTick))
                    {
                        continue;
                    }

                    SnapshotMessage snapshot = DeltaState.Encode(
                        tick, ackTick, buffer.AsSpan(0, count), keyframeInterval,
                        intern: Encoding == WireEncoding.Proto, observer: anchor,
                        events: stagedEvents.AsSpan(0, stagedEventCount), observerKey: observerKey,
                        v3: v3Gather, ackAppliedTick: ackAppliedTick);
                    snapshotTick = snapshot.Tick;

                    if (Encoding == WireEncoding.Proto && !IsSealed)
                    {
                        // Serialize straight into this connection's reused buffers. The
                        // frame is valid until the next WriteFrame call on this writer,
                        // and the await below completes before we can loop back to it.
                        // JSON keeps the allocating path: it is not the production
                        // encoding, and JsonWriter would need its own reuse story.
                        ReadOnlyMemory<byte> pooledFrame =
                            _frameWriter.WriteFrame((byte)MsgType.Snapshot, snapshot);
                        long pooledWriteStart = SnapshotTrace != null ? System.Diagnostics.Stopwatch.GetTimestamp() : 0;
                        long pooledWriteEnd;
                        await _streamWriteMutex.WaitAsync(_closingToken);
                        try
                        {
                            await _stream.WriteAsync(pooledFrame, _closingToken);
                            await _stream.FlushAsync(_closingToken);
                            // Inside the mutex: no other frame can be queued between the write
                            // and the offset the session records as this frame's end.
                            pooledWriteEnd = TrackDeliveryInWriteMutex(snapshotTick);
                        }
                        finally { _streamWriteMutex.Release(); }
                        Interlocked.Increment(ref _snapshotFramesWritten);
                        Interlocked.Add(ref _snapshotBytesWritten, pooledFrame.Length);
                        if (pooledWriteStart != 0) RecordTrace(snapshotTick, pooledWriteStart, pooledWriteEnd, pooledFrame.Length);
                        continue;
                    }

                    env = WireProtocol.NewEnvelope(MsgType.Snapshot, snapshot, Encoding);
                    isSnapshot = true;
                }

                byte[] frame = EncodeFrame(env);
                long writeStart = isSnapshot && SnapshotTrace != null ? System.Diagnostics.Stopwatch.GetTimestamp() : 0;
                long writeEnd = 0;
                await _streamWriteMutex.WaitAsync(_closingToken);
                try
                {
                    await _stream.WriteAsync(frame, _closingToken);
                    await _stream.FlushAsync(_closingToken);
                    // Snapshots only: a heartbeat on this lane is not a tracked frame.
                    if (isSnapshot) writeEnd = TrackDeliveryInWriteMutex(snapshotTick);
                }
                finally { _streamWriteMutex.Release(); }
                if (isSnapshot)
                {
                    Interlocked.Increment(ref _snapshotFramesWritten);
                    Interlocked.Add(ref _snapshotBytesWritten, frame.Length);
                    if (writeStart != 0) RecordTrace(snapshotTick, writeStart, writeEnd, frame.Length);
                }
            }
        }
        catch (OperationCanceledException) { /* expected on close */ }
        catch (IOException) { /* peer disconnect */ }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Write loop error for user {UserId}", UserId);
        }
    }

    /// <summary>
    /// One trace row for the snapshot just written. Write task only, trace on only. The KCP
    /// counters are read here, at write end, so they describe the session the frame went into.
    /// </summary>
    /// <param name="writeEndTs">
    /// The hand-over stamp the delivery trace recorded inside the write mutex, so
    /// <c>write_end_us</c> equals that file's <c>handed_us</c> for the same frame; 0 (delivery
    /// tracking off) means "now".
    /// </param>
    private void RecordTrace(ulong worldTick, long writeStartTs, long writeEndTs, int bytes)
    {
        var trace = SnapshotTrace;
        if (trace == null) return;
        if (writeEndTs == 0) writeEndTs = System.Diagnostics.Stopwatch.GetTimestamp();
        var row = new GameServer.Observability.SnapshotTraceRow
        {
            ConnId = ConnectionId,
            UserId = UserId,
            WorldTick = worldTick,
            GatherTs = _claimedGatherTs,
            EnqueueTs = _claimedEnqueueTs,
            WriteStartTs = writeStartTs,
            WriteEndTs = writeEndTs,
            Bytes = bytes,
            // A job staged before the trace was attached carries no stamps.
            QueueDepth = _claimedEnqueueTs == 0 ? -1 : _claimedQueueDepth,
            DroppedOldestTotal = SendDroppedOldest,
            Kcp = ReadKcpCounters(),
        };
        trace.Record(in row);
    }

    /// <summary>Read a single envelope from the wire (used during handshake).</summary>
    /// <param name="ct">
    /// Additional cancellation, linked with the connection's own. The handshake passes
    /// its deadline here so an idle or half-sent join frame unwinds at
    /// <c>GAMESERVER_HANDSHAKE_TIMEOUT_MS</c> instead of holding the socket for ever,
    /// and host shutdown cancels the same token so a pending read never outlives it.
    /// </param>
    public async Task<Envelope?> ReadOneAsync(CancellationToken ct = default)
    {
        Envelope? env;
        if (ct.CanBeCanceled)
        {
            using var linked = CancellationTokenSource.CreateLinkedTokenSource(_closingToken, ct);
            env = await WireProtocol.DecodeAsync(_stream, _readScratch, _sealedInbound, linked.Token);
        }
        else
        {
            env = await WireProtocol.DecodeAsync(_stream, _readScratch, _sealedInbound, _closingToken);
        }
        if (env != null) Encoding = env.Encoding;
        return env;
    }

    /// <summary>
    /// Write a single envelope to the wire. Used during the handshake, and — the
    /// reason it takes <see cref="_streamWriteMutex"/> — for the transfer responses
    /// and the shutdown notice, which are written while the write task is live and
    /// may be mid-frame on the same stream.
    /// </summary>
    /// <param name="ct">
    /// Additional cancellation, linked with the connection's own — the handshake deadline,
    /// for the replies sent on a rejected join.
    /// </param>
    public async Task WriteOneAsync(Envelope env, CancellationToken ct = default)
    {
        byte[] frame = EncodeFrame(env);
        if (ct.CanBeCanceled)
        {
            using var linked = CancellationTokenSource.CreateLinkedTokenSource(_closingToken, ct);
            await WriteFrameAsync(frame, linked.Token);
        }
        else
        {
            await WriteFrameAsync(frame, _closingToken);
        }
    }

    /// <summary>Waits for a reliable transport to acknowledge its queued bytes.</summary>
    public Task<bool> DrainTransportAsync(TimeSpan timeout, CancellationToken ct = default) =>
        _transport is ITransportDrain drain ? drain.DrainAsync(timeout, ct) : Task.FromResult(true);

    private async Task WriteFrameAsync(byte[] frame, CancellationToken ct)
    {
        await _streamWriteMutex.WaitAsync(ct);
        try
        {
            await _stream.WriteAsync(frame, ct);
            await _stream.FlushAsync(ct);
        }
        finally { _streamWriteMutex.Release(); }
    }

    /// <summary>
    /// Per-connection input ingestion state — the per-tick budget counter and the
    /// movement-coalescing cursor <see cref="GameServer.World.EcsWorld.PushInput"/> keeps
    /// for this connection. Owned here so the world needs no per-user dictionary.
    /// </summary>
    public GameServer.World.InputIngress Ingress { get; } = new();

    /// <summary>0 when no map transfer is running on this connection, 1 while one is.</summary>
    private int _transferInFlight;

    /// <summary>True while a map transfer is running on this connection.</summary>
    public bool TransferInFlight => Volatile.Read(ref _transferInFlight) != 0;

    /// <summary>
    /// Claim the single transfer slot this connection has. Returns false when a transfer
    /// is already running — the caller must refuse the second request rather than start a
    /// second save-and-teardown against the same entity (workspace audit F04).
    /// </summary>
    public bool TryBeginTransfer() => Interlocked.CompareExchange(ref _transferInFlight, 1, 0) == 0;

    /// <summary>Release the transfer slot after a transfer that did not close the connection.</summary>
    public void EndTransfer() => Volatile.Write(ref _transferInFlight, 0);

    /// <summary>Record that a MsgPong was received, resetting the heartbeat timer.</summary>
    public void RecordPong() =>
        Volatile.Write(ref _lastPongMs, DateTimeOffset.UtcNow.ToUnixTimeMilliseconds());

    /// <summary>
    /// Reply to an incoming MsgPing with a MsgPong carrying the original
    /// timestamp and the server's current wall clock.
    /// </summary>
    public void HandlePing(PingMessage ping)
    {
        var pong = new PongMessage
        {
            Timestamp = ping.Timestamp,
            ServerTime = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds()
        };
        var env = WireProtocol.NewEnvelope(MsgType.Pong, pong, Encoding);
        Send(env);
    }

    /// <summary>
    /// Heartbeat loop: sends MsgPing every 10 s and closes the connection if
    /// no MsgPong has been received within 30 s. Intended to run as a
    /// fire-and-forget task alongside the read/write loops.
    /// </summary>
    public async Task HeartbeatLoopAsync()
    {
        try
        {
            using var timer = new PeriodicTimer(PingInterval);
            while (await timer.WaitForNextTickAsync(_closingToken))
            {
                var last = Volatile.Read(ref _lastPongMs);
                var elapsed = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds() - last;
                if (elapsed > (long)PongTimeout.TotalMilliseconds)
                {
                    _logger.LogInformation("Heartbeat timeout for {UserId}", UserId);
                    Close();
                    return;
                }

                var ping = new PingMessage
                {
                    Timestamp = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds()
                };
                var env = WireProtocol.NewEnvelope(MsgType.Ping, ping, Encoding);
                Send(env);
            }
        }
        catch (OperationCanceledException) { /* connection closed */ }
    }

    private readonly object _drainLock = new();
    private int _reasonDrains;
    private bool _closeAfterDrain;

    /// <summary>
    /// Open a reason-delivery window: until the matching <see cref="EndReasonDrain"/>,
    /// <see cref="CloseUnlessDraining"/> defers instead of closing. The caller owns a
    /// bounded drain (2 s) and MUST call <see cref="EndReasonDrain"/> in a finally.
    /// </summary>
    public void BeginReasonDrain()
    {
        lock (_drainLock) _reasonDrains++;
    }

    /// <summary>
    /// Close the window opened by <see cref="BeginReasonDrain"/>. When a
    /// <see cref="CloseUnlessDraining"/> arrived meanwhile and this was the last open
    /// window, the deferred close runs now.
    /// </summary>
    public void EndReasonDrain()
    {
        bool close;
        lock (_drainLock)
        {
            close = --_reasonDrains <= 0 && _closeAfterDrain;
            if (_reasonDrains < 0) _reasonDrains = 0;
        }
        if (close) Close();
    }

    /// <summary>
    /// Close now, unless a reason is still draining to the peer: then remember the
    /// request and let <see cref="EndReasonDrain"/> close. Used when a newer login
    /// replaces this connection, so the replacement never cuts off the duplicate-login
    /// reason the old client is owed.
    /// </summary>
    public void CloseUnlessDraining()
    {
        lock (_drainLock)
        {
            if (_reasonDrains > 0)
            {
                _closeAfterDrain = true;
                return;
            }
        }
        Close();
    }

    /// <summary>Close the connection. Idempotent.</summary>
    public void Close()
    {
        if (Interlocked.CompareExchange(ref _closeState, StateClosing, StateOpen) != StateOpen) return;
        Volatile.Write(ref _closingThreadId, Environment.CurrentManagedThreadId);
        try
        {
            _cts.Cancel();
            _sendChannel.Writer.TryComplete();
            _controlChannel.Writer.TryComplete();
            try { _transport.Close(); } catch { /* ignore */ }
        }
        finally
        {
            // In a finally so a throw from a cancellation callback cannot strand
            // the state at Closing and spin Dispose() forever.
            Volatile.Write(ref _closingThreadId, 0);
            Volatile.Write(ref _closeState, StateClosed);

            // A Dispose() that re-entered on this very stack could not free the
            // token source while we were still using it, so it left the job here.
            // Safe now: every use of _cts above has returned.
            if (Interlocked.Exchange(ref _disposeDeferred, 0) != 0) _cts.Dispose();
        }
    }

    public void Dispose()
    {
        Close();

        // Re-entered on the thread that is still inside Close()? Then the Close()
        // we are waiting on is a frame further down this same stack — cancellation
        // resumed a loop inline, that loop finished its handler, and the handler
        // called us. Spinning would block the very frame that has to finish first,
        // which is a hang, not a wait. Hand the disposal back to that Close() and
        // return: it frees the token source once it is genuinely done with it.
        if (Volatile.Read(ref _closingThreadId) == Environment.CurrentManagedThreadId)
        {
            Volatile.Write(ref _disposeDeferred, 1);
            return;
        }

        // Wait for an in-flight Close() on another thread to FINISH before
        // freeing the token source it is still using. Close() returning is not
        // enough: it returns immediately when someone else owns the close.
        //
        // A spin rather than a lock because CancellationTokenSource.Cancel runs
        // registered callbacks inline, and holding a lock across arbitrary user
        // code invites a deadlock. The wait is bounded by the length of Close(),
        // which is a cancel, a channel completion and a socket close.
        var spin = new SpinWait();
        while (Volatile.Read(ref _closeState) != StateClosed) spin.SpinOnce();

        _cts.Dispose();
    }
}
