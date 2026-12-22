using Shared.GameLogic.Components;
using Shared.GameLogic.Content;

namespace Shared.GameLogic.Gameplay
{
    /// <summary>
    /// What a customer command handler may read (ADR-36). The engine builds one per request.
    /// It is a <c>ref struct</c> so it never crosses an <c>await</c> and holds the engine-owned
    /// session buffer by reference.
    /// </summary>
    public readonly ref struct CommandContext
    {
        /// <summary>Creates a context. The engine calls this once per request.</summary>
        /// <param name="userId">Account id of the caller.</param>
        /// <param name="characterId">Bound character id, or empty when no character is bound.</param>
        /// <param name="protocolVersion">Protocol version of the peer.</param>
        /// <param name="hasPosition">True when <paramref name="position"/> was read.</param>
        /// <param name="position">The caller's position, read once per request.</param>
        /// <param name="content">The immutable content set, with its custom fields.</param>
        /// <param name="sessionState">This connection's customer bytes (a scratch copy the engine owns).</param>
        public CommandContext(
            string userId, string characterId, uint protocolVersion,
            bool hasPosition, Vec3 position, ContentDatabase content, System.Span<byte> sessionState)
        {
            UserId = userId;
            CharacterId = characterId;
            ProtocolVersion = protocolVersion;
            HasPosition = hasPosition;
            Position = position;
            Content = content;
            SessionState = sessionState;
        }

        /// <summary>Account id of the caller.</summary>
        public string UserId { get; }

        /// <summary>Bound character id; empty when no character is bound.</summary>
        public string CharacterId { get; }

        /// <summary>Protocol version of the peer.</summary>
        public uint ProtocolVersion { get; }

        /// <summary>True when <see cref="Position"/> holds the caller's position.</summary>
        public bool HasPosition { get; }

        /// <summary>The caller's position, read once per request through the world's locked API.</summary>
        public Vec3 Position { get; }

        /// <summary>The immutable content set, including the custom fields.</summary>
        public ContentDatabase Content { get; }

        /// <summary>
        /// This connection's customer bytes. Zeroed when the connection is created, not
        /// persisted, and discarded when it closes. The engine commits writes only after a
        /// successful outcome that passes its output check.
        /// </summary>
        public System.Span<byte> SessionState { get; }
    }
}
