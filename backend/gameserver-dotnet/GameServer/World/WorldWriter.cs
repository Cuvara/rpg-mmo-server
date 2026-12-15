using System;
using Arch.Core;
using GameServer.World.Components;
using Shared.GameLogic.Components;

namespace GameServer.World;

/// <summary>
/// An entity resolved to its storage location, valid only inside the
/// <see cref="EcsWorld.UpdateComponents"/> scope that produced it.
///
/// <para>This is the first step of ADR-10's "integer simulation handle": the string id
/// is paid for <b>once</b>, at resolve time, and every subsequent component touch in
/// that scope goes through the handle. It does not yet replace the string id on the
/// wire, in persistence, or in <see cref="EntityState.Id"/> — those are separate
/// migrations.</para>
///
/// <para><b>Lifetime.</b> Arch's <c>Entity</c> is a stable identity, not a slot
/// pointer, so a handle survives archetype moves and chunk compaction. What it does
/// not survive is <b>destruction</b> — a disconnect inside the hold window destroys the
/// entity, and a reconnect creates a different one that a stale handle will not
/// address. A handle held across a tick boundary must therefore be revalidated with
/// <see cref="WorldWriter.IsAlive"/> (or re-resolved from the id) before use. Queued
/// input is the only place this happens today; see
/// <see cref="EcsWorld.RebindStale"/>.</para>
/// </summary>
public readonly struct EntityHandle : IEquatable<EntityHandle>
{
    internal readonly Entity Value;
    private readonly bool _valid;

    internal EntityHandle(Entity value)
    {
        Value = value;
        _valid = true;
    }

    /// <summary>True when the id resolved to a live entity.</summary>
    public bool IsValid => _valid;

    /// <summary>
    /// True when both handles denote the same entity. Systems that resolve two ids and
    /// then write through both need this: with <c>ref</c> component access, aliasing is
    /// no longer hidden behind a copy-then-write-back the way it was with
    /// <c>get</c>/<c>set</c>.
    /// </summary>
    public bool SameAs(in EntityHandle other) => _valid && other._valid && Value == other.Value;

    /// <summary>
    /// Value equality, so a handle can key a dictionary. The tick loop's movement
    /// coalescing uses this: it was a <c>Dictionary&lt;string, int&gt;</c> hashing a
    /// user id per input on the simulation thread, and is now an integer hash.
    /// Two invalid handles are equal — they all address nothing, and inputs that
    /// address nothing are dropped before the grouping is read.
    /// </summary>
    public bool Equals(EntityHandle other) => _valid == other._valid && (!_valid || Value == other.Value);

    /// <inheritdoc/>
    public override bool Equals(object? obj) => obj is EntityHandle other && Equals(other);

    /// <inheritdoc/>
    public override int GetHashCode() => _valid ? Value.GetHashCode() : 0;

    public static bool operator ==(EntityHandle left, EntityHandle right) => left.Equals(right);

    public static bool operator !=(EntityHandle left, EntityHandle right) => !left.Equals(right);
}

/// <summary>
/// Component-level write access to <see cref="EcsWorld"/>, handed to the callback of
/// <see cref="EcsWorld.UpdateComponents"/> while the world write lock is held.
///
/// <para><b>Why this exists.</b> The older <c>Update(get, set)</c> pair addresses the
/// world as whole <see cref="EntityState"/> values: <c>get</c> reads all seven
/// components and materialises a struct, <c>set</c> writes all seven back — including
/// re-storing the <see cref="EntityIdRef"/> and <see cref="EntityKind"/> string
/// references, which never change after spawn but still cost a GC write barrier every
/// time. For per-tick input that is fourteen component lookups and two managed stores
/// to move a position and bump an input cursor.</para>
///
/// <para>This type exposes <c>ref</c> access to the individual components instead, so a
/// system reads what it reads and writes what it writes. It is a class, not a
/// <c>ref struct</c>, so it can be passed to the <see cref="System.Action{T}"/> the
/// lock scope is built from; <see cref="EcsWorld"/> keeps one instance per world, so
/// entering a scope allocates nothing.</para>
///
/// <para><b>Boundary unchanged.</b> No <c>Arch.Core</c> type is public here —
/// <see cref="EntityHandle"/> wraps <c>Entity</c> — and <c>Shared.GameLogic</c> still
/// never sees the ECS.</para>
/// </summary>
public sealed class WorldWriter
{
    private readonly EcsWorld _world;

    internal WorldWriter(EcsWorld world) => _world = world;

    /// <summary>
    /// Resolve an entity id to a handle. This is the only string-keyed lookup a system
    /// should perform per entity per scope. An unknown or dead id yields an invalid
    /// handle rather than null, so callers branch on <see cref="EntityHandle.IsValid"/>
    /// instead of unwrapping a nullable struct.
    /// </summary>
    public EntityHandle Resolve(string id) => _world.ResolveLocked(id);

    /// <summary>
    /// True when the handle still denotes a live entity. Handles queued across a tick
    /// boundary — pending input is the only case today — must be checked before use:
    /// the entity may have been destroyed by a disconnect in the meantime.
    /// </summary>
    public bool IsAlive(in EntityHandle handle) => _world.IsAliveLocked(handle);

    /// <summary>
    /// Collect handles for every live entity carrying <typeparamref name="TTag"/>.
    /// Count-don't-saturate, matching the AOI scan and <c>AoiLogic</c>: the return value
    /// is the total, which may exceed the buffer, so a caller that gets more than it
    /// asked for must resize and retry rather than process a prefix.
    ///
    /// <para>Prefer <see cref="VisitChunks{TTag, TVisitor}"/> for work that is
    /// per-entity-linear. This exists for the cases that genuinely are not — deciding
    /// something about one entity, or performing a structural change on it.</para>
    /// </summary>
    public int QueryWith<TTag>(Span<EntityHandle> destination) where TTag : struct =>
        _world.QueryWithLocked<TTag>(destination);

    /// <summary>
    /// Positions of the live players other than <paramref name="exceptId"/>; see
    /// <see cref="EcsWorld.CopyLivePlayerPositions"/>. The respawn system's placement input.
    /// </summary>
    public int CopyLivePlayerPositions(ref Vec2[] buffer, string? exceptId) =>
        _world.CopyLivePlayerPositionsLocked(ref buffer, exceptId);

    /// <summary>
    /// Run <paramref name="visitor"/> over the chunks of entities carrying
    /// <typeparamref name="TTag"/>, giving it the component arrays directly instead of
    /// one entity at a time. This is the shape a system should be in unless it has a
    /// stated reason not to be.
    /// </summary>
    public void VisitChunks<TTag, TVisitor>(ref TVisitor visitor)
        where TTag : struct
        where TVisitor : struct, ISimChunkVisitor =>
        _world.VisitChunksLocked<TTag, TVisitor>(ref visitor);

    /// <summary>
    /// Create an entity carrying <paramref name="tags"/> from inside this scope.
    /// Applied immediately when nothing is iterating, and otherwise queued for the
    /// deferred structural phase — never through Arch's <c>CommandBuffer</c>, which
    /// throws under NativeAOT (ADR-11).
    /// </summary>
    public void Spawn(EntityState state, EntityTags tags) => _world.SpawnLocked(state, tags);

    /// <summary>
    /// Destroy an entity from inside this scope. Follows the same deferral rule as
    /// <see cref="Spawn"/>; a handle that is already dead is a no-op, so two systems
    /// reaping the same entity in one tick is safe.
    /// </summary>
    public void Despawn(in EntityHandle handle) => _world.DespawnLocked(in handle);

    /// <summary>
    /// The single entity carrying <typeparamref name="T"/>, created on first use. Where a
    /// system's own state belongs, instead of a private field on the system.
    ///
    /// <para>The returned <c>ref</c> is invalidated by any structural change — re-take it
    /// after spawning or despawning.</para>
    /// </summary>
    public ref T Singleton<T>() where T : struct => ref _world.SingletonLocked<T>();

    /// <summary>World-space position of the entity.</summary>
    public ref Position PositionOf(in EntityHandle handle) => ref _world.ArchInternal.Get<Position>(handle.Value);

    /// <summary>Hit points and liveness of the entity.</summary>
    public ref Health HealthOf(in EntityHandle handle) => ref _world.ArchInternal.Get<Health>(handle.Value);

    /// <summary>Offensive/defensive stats and attack cooldown of the entity.</summary>
    public ref Combat CombatOf(in EntityHandle handle) => ref _world.ArchInternal.Get<Combat>(handle.Value);

    /// <summary>Movement capability of the entity.</summary>
    public ref Locomotion LocomotionOf(in EntityHandle handle) => ref _world.ArchInternal.Get<Locomotion>(handle.Value);

    /// <summary>Newest accepted input tick of the entity.</summary>
    public ref InputCursor InputCursorOf(in EntityHandle handle) => ref _world.ArchInternal.Get<InputCursor>(handle.Value);

    /// <summary>
    /// The player tag of a PLAYER entity, for <see cref="PlayerTag.Linkdead"/>. Only valid on
    /// an entity that has one -- callers reach it through a <c>QueryWith&lt;PlayerTag&gt;</c>
    /// handle or a resolved player id.
    /// </summary>
    public ref PlayerTag PlayerTagOf(in EntityHandle handle) => ref _world.ArchInternal.Get<PlayerTag>(handle.Value);

    /// <summary>
    /// The entity's id reference, including the world-stable integer key.
    /// </summary>
    /// <remarks>
    /// Exposed for the event path: an event names its participants by id string, but every
    /// per-connection map downstream keys on <see cref="EntityIdRef.Stable"/>, so the key is
    /// resolved once at emit time rather than by hashing the string again per observer.
    /// </remarks>
    public ref EntityIdRef IdRefOf(in EntityHandle handle) => ref _world.ArchInternal.Get<EntityIdRef>(handle.Value);

    /// <summary>
    /// Materialise a full <see cref="EntityState"/> for the entity.
    ///
    /// <para>This is the round-trip the rest of the migration is meant to delete, and it
    /// is kept only where a <c>Shared.GameLogic</c> entry point demands a whole
    /// <c>EntityState</c> (combat validation, the death callback). Reading it is cheap
    /// enough; what it must never be paired with is a whole-struct write-back — write
    /// the individual components instead.</para>
    /// </summary>
    public EntityState Compose(in EntityHandle handle) => _world.ComposeLocked(handle.Value);

    // ── Gameplay side (ADR-28..31) ───────────────────────────────────────────

    /// <summary>The world's gameplay side: geometry, motor, content, records, history.</summary>
    public GameplayState Gameplay => _world.Gameplay;

    /// <summary>
    /// World-stable key for an id string, assigning one if the id is new. Lets a spawner
    /// prepare a gameplay record before the entity exists.
    /// </summary>
    public int StableKey(string id) => _world.StableKeyLocked(id);

    /// <summary>
    /// Rent an actor id of the form <paramref name="prefix"/> + number that is returned to its
    /// pool when the entity carrying it is removed, and handed out again once
    /// <see cref="GameplayState.IdQuarantineSeconds"/> have passed.
    ///
    /// <para>Every distinct id string keeps a world-stable key, a record and a per-connection
    /// delta slot for the life of the world, so a spawner that mints a fresh id per spawn grows
    /// all three without bound whenever its entities churn. Recycling bounds the distinct ids
    /// by the most that were ever alive plus the churn of one quarantine window. A reused id
    /// returns the same string instance, so renting allocates nothing once the pool is warm;
    /// the record's status and stat versions keep increasing across lives.</para>
    ///
    /// <para>The pool is a property of the id's record and survives its reset. Use it for
    /// actor types (<see cref="GameplayState.IsActorType"/>): the return happens when the record
    /// of a removed actor still names the id. The caller must spawn exactly one entity with
    /// the returned id.</para>
    /// </summary>
    public string RentRecycledActorId(string prefix)
    {
        GameplayState g = _world.Gameplay;
        string id = g.RentRecycledId(prefix, out EntityIdPool pool);
        g.GetOrCreate(_world.StableKeyLocked(id)).IdPool = pool;
        return id;
    }

    /// <summary>Gameplay record of a live entity, or null when it has none.</summary>
    public SimRecord? RecordOf(in EntityHandle handle)
    {
        SimRecord? rec = _world.Gameplay.Get(_world.ArchInternal.Get<EntityIdRef>(handle.Value).Stable);
        return rec is { Kind: not SimKind.None } ? rec : null;
    }

    /// <summary>
    /// Every live entity with the seven standard components, in AOI scan order.
    /// Count-don't-saturate, like <see cref="QueryWith{TTag}"/>.
    /// </summary>
    public int QueryAll(Span<EntityHandle> destination) => _world.QueryAllLocked(destination);

    /// <summary>
    /// Pick up a dropped item from inside a scope: see
    /// <see cref="EcsWorld.TryTakeItemEntity(string, string, float)"/>, which takes the lock
    /// itself. Use this form from code already holding a writer (the tick thread).
    /// </summary>
    public ItemTakeResult TryTakeItemEntity(string itemEntityId, string takerEntityId, float maxRange) =>
        _world.TryTakeItemEntityLocked(itemEntityId, takerEntityId, maxRange);
}

/// <summary>Why <see cref="EcsWorld.TryTakeItemEntity(string, string, float)"/> did or did not hand over an item.</summary>
public enum ItemTakeStatus
{
    /// <summary>The item was removed from the world; <see cref="ItemTakeResult.ItemId"/> and quantity are set.</summary>
    Taken = 0,

    /// <summary>No live entity has that id.</summary>
    NotFound = 1,

    /// <summary>The entity exists but is not a dropped item.</summary>
    NotAnItem = 2,

    /// <summary>The taker id does not resolve to a live entity.</summary>
    TakerNotFound = 3,

    /// <summary>The taker is dead.</summary>
    TakerDead = 4,

    /// <summary>The item is farther from the taker than the allowed range.</summary>
    OutOfRange = 5,
}

/// <summary>Outcome of taking a dropped item out of the world.</summary>
public readonly struct ItemTakeResult
{
    /// <summary>Builds a result.</summary>
    public ItemTakeResult(ItemTakeStatus status, string? itemId, int quantity, ulong despawnTick = 0)
    {
        Status = status;
        ItemId = itemId;
        Quantity = quantity;
        DespawnTick = despawnTick;
    }

    /// <summary>
    /// Tick the taken item was due to despawn on; 0 unless taken. Together with the entity id it
    /// names one drop (ids are recycled), which is what the command layer's grant id is built from.
    /// </summary>
    public ulong DespawnTick { get; }

    /// <summary>What happened.</summary>
    public ItemTakeStatus Status { get; }

    /// <summary>True when the item was taken.</summary>
    public bool Taken => Status == ItemTakeStatus.Taken;

    /// <summary>Content item id; null unless taken.</summary>
    public string? ItemId { get; }

    /// <summary>Stack size; 0 unless taken.</summary>
    public int Quantity { get; }

    internal static ItemTakeResult Fail(ItemTakeStatus status) => new(status, null, 0);
}
