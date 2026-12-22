using System;

namespace Shared.GameLogic.Gameplay
{
    /// <summary>
    /// What a customer command handler writes (ADR-36): response bytes and pushes, both in
    /// buffers that the engine owns. Nothing here allocates.
    /// </summary>
    /// <remarks>
    /// Push storage layout inside the push buffer. The first <c>capacity * 12</c> bytes are a
    /// header table, one 12-byte record per push slot: opcode (uint32), payload offset from the
    /// start of the buffer (int32), payload length (int32), all little-endian. The payload bytes
    /// follow the table, packed in the order the pushes were added. <c>capacity</c> is the
    /// smaller of <c>maxPushes</c> and <c>pushBuffer.Length / 12</c>.
    /// The guard on pushes is the engine's output check after the handler returns, not this
    /// type: the customer can replace this source.
    /// </remarks>
    public ref struct CommandReply
    {
        /// <summary>Size in bytes of one push header record in the push buffer.</summary>
        private const int HeaderSize = 12;

        private readonly Span<byte> _pushBuffer;
        private readonly int _capacity;
        private int _count;
        private int _dataEnd;

        /// <summary>Creates a reply over engine-owned buffers.</summary>
        /// <param name="response">The response buffer; its length is the response cap.</param>
        /// <param name="pushBuffer">The push storage buffer.</param>
        /// <param name="maxPushes">The push count cap.</param>
        public CommandReply(Span<byte> response, Span<byte> pushBuffer, int maxPushes)
        {
            Response = response;
            ResponseLength = 0;
            _pushBuffer = pushBuffer;
            int slots = pushBuffer.Length / HeaderSize;
            _capacity = maxPushes < 0 ? 0 : (maxPushes < slots ? maxPushes : slots);
            _count = 0;
            _dataEnd = _capacity * HeaderSize;
        }

        /// <summary>The response buffer; its length is the response cap.</summary>
        public Span<byte> Response { get; }

        /// <summary>How many bytes of <see cref="Response"/> to send. Starts at 0.</summary>
        public int ResponseLength { get; set; }

        /// <summary>How many pushes were added.</summary>
        public int PushCount => _count;

        /// <summary>
        /// Adds a push to the requesting connection. Returns false, and adds nothing, when
        /// <paramref name="opcode"/> is outside the customer push range 2000-2999, when the push
        /// count cap is reached, or when the payload does not fit the push buffer.
        /// </summary>
        public bool TryAddPush(uint opcode, ReadOnlySpan<byte> payload)
        {
            if (opcode < GameplayOpcodes.FirstCustomerPush || opcode > GameplayOpcodes.LastCustomerPush)
                return false;
            if (_count >= _capacity)
                return false;
            if (payload.Length > _pushBuffer.Length - _dataEnd)
                return false;

            payload.CopyTo(_pushBuffer.Slice(_dataEnd, payload.Length));
            Span<byte> header = _pushBuffer.Slice(_count * HeaderSize, HeaderSize);
            WriteUInt32(header, 0, opcode);
            WriteUInt32(header, 4, (uint)_dataEnd);
            WriteUInt32(header, 8, (uint)payload.Length);
            _dataEnd += payload.Length;
            _count++;
            return true;
        }

        /// <summary>
        /// Reads push <paramref name="index"/> back. Returns false for an index outside
        /// 0 to <see cref="PushCount"/> - 1 or for a header that does not describe bytes inside the buffer.
        /// </summary>
        public bool TryGetPush(int index, out uint opcode, out ReadOnlySpan<byte> payload)
        {
            opcode = 0;
            payload = default;
            if (index < 0 || index >= _count)
                return false;

            ReadOnlySpan<byte> header = _pushBuffer.Slice(index * HeaderSize, HeaderSize);
            uint offset = ReadUInt32(header, 4);
            uint length = ReadUInt32(header, 8);
            if (offset > (uint)_pushBuffer.Length || length > (uint)_pushBuffer.Length - offset)
                return false;

            opcode = ReadUInt32(header, 0);
            payload = _pushBuffer.Slice((int)offset, (int)length);
            return true;
        }

        private static void WriteUInt32(Span<byte> target, int at, uint value)
        {
            target[at] = (byte)value;
            target[at + 1] = (byte)(value >> 8);
            target[at + 2] = (byte)(value >> 16);
            target[at + 3] = (byte)(value >> 24);
        }

        private static uint ReadUInt32(ReadOnlySpan<byte> source, int at) =>
            (uint)source[at] | ((uint)source[at + 1] << 8) | ((uint)source[at + 2] << 16) | ((uint)source[at + 3] << 24);
    }
}
