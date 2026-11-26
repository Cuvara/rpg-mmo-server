using System;
using System.Collections.Generic;
using System.Diagnostics.CodeAnalysis;

namespace Shared.GameLogic.Gameplay
{
    // Hand-written encoders/decoders for every message in gameplay.proto. Each one:
    //
    //   - Write(ProtoWriter) appends the message's fields in field-number order with proto3
    //     defaults elided, which is what makes the bytes identical to generated code;
    //   - TryRead(ReadOnlySpan<byte>, out T) decodes a complete payload and answers false,
    //     never throws, on malformed input;
    //   - MergeFrom(ReadOnlySpan<byte>) is the protobuf merge the decoder is built on: scalar
    //     fields last-one-wins, repeated fields append, a repeated singular message merges.
    //
    // Messages are mutable classes like generated code, because they are built field by
    // field by handlers and are not on a per-tick path. String properties are never null:
    // assigning null stores "" (the proto3 default), as generated code does by throwing.

    /// <summary>Opcode 1 request. No fields.</summary>
    public sealed class InventoryRequest
    {
        /// <summary>Writes nothing: the message has no fields.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
        }

        /// <summary>Encodes to a new array (always empty).</summary>
        public byte[] ToByteArray() => Array.Empty<byte>();

        /// <summary>Merges <paramref name="data"/> into this message. False on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out _, out ProtoWireType wt)) return false;
                if (!r.TrySkip(wt)) return false;
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out InventoryRequest? message)
        {
            var m = new InventoryRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 2 request: pick up a world item entity.</summary>
    public sealed class PickupRequest
    {
        private string _entityId = string.Empty;

        /// <summary>Field 1: id of the world item entity.</summary>
        public string EntityId { get => _entityId; set => _entityId = value ?? string.Empty; }

        /// <summary>Appends this message's fields to <paramref name="writer"/>.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, _entityId);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges <paramref name="data"/> into this message. False on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string s)) return false;
                    _entityId = s;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out PickupRequest? message)
        {
            var m = new PickupRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 3 request: wear a bag item in an equipment slot.</summary>
    public sealed class EquipRequest
    {
        private string _instanceId = string.Empty;
        private string _slot = string.Empty;

        /// <summary>Field 1: the bag item's instance id.</summary>
        public string InstanceId { get => _instanceId; set => _instanceId = value ?? string.Empty; }

        /// <summary>Field 2: lowercase equipment slot name ("weapon", "head", ...).</summary>
        public string Slot { get => _slot; set => _slot = value ?? string.Empty; }

        /// <summary>Appends this message's fields to <paramref name="writer"/>.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, _instanceId);
            writer.WriteStringField(2, _slot);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges <paramref name="data"/> into this message. False on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (wt == ProtoWireType.LengthDelimited && (field == 1 || field == 2))
                {
                    if (!r.TryReadString(out string s)) return false;
                    if (field == 1) _instanceId = s; else _slot = s;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out EquipRequest? message)
        {
            var m = new EquipRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 4 request: move what is worn in a slot back to the bag.</summary>
    public sealed class UnequipRequest
    {
        private string _slot = string.Empty;

        /// <summary>Field 1: lowercase equipment slot name.</summary>
        public string Slot { get => _slot; set => _slot = value ?? string.Empty; }

        /// <summary>Appends this message's fields to <paramref name="writer"/>.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, _slot);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges <paramref name="data"/> into this message. False on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string s)) return false;
                    _slot = s;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out UnequipRequest? message)
        {
            var m = new UnequipRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 5 request: use (consume) a bag item.</summary>
    public sealed class UseItemRequest
    {
        private string _instanceId = string.Empty;

        /// <summary>Field 1: the bag item's instance id.</summary>
        public string InstanceId { get => _instanceId; set => _instanceId = value ?? string.Empty; }

        /// <summary>Appends this message's fields to <paramref name="writer"/>.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, _instanceId);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges <paramref name="data"/> into this message. False on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string s)) return false;
                    _instanceId = s;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out UseItemRequest? message)
        {
            var m = new UseItemRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>One stack of items a character holds, in the bag or worn.</summary>
    public sealed class ItemStack
    {
        private string _instanceId = string.Empty;
        private string _itemId = string.Empty;
        private string _container = string.Empty;
        private string _slot = string.Empty;

        /// <summary>Field 1: server-assigned id of this stack, unique per character.</summary>
        public string InstanceId { get => _instanceId; set => _instanceId = value ?? string.Empty; }

        /// <summary>Field 2: content item id (<see cref="Content.ItemDefinition.Id"/>).</summary>
        public string ItemId { get => _itemId; set => _itemId = value ?? string.Empty; }

        /// <summary>Field 3: stack size.</summary>
        public uint Quantity { get; set; }

        /// <summary>Field 4: <see cref="ItemContainers.Bag"/> or <see cref="ItemContainers.Equipped"/>.</summary>
        public string Container { get => _container; set => _container = value ?? string.Empty; }

        /// <summary>Field 5: equipment slot when equipped; empty in the bag.</summary>
        public string Slot { get => _slot; set => _slot = value ?? string.Empty; }

        /// <summary>Field 6: bag position when in the bag; 0 when equipped.</summary>
        public uint BagIndex { get; set; }

        /// <summary>Appends this message's fields to <paramref name="writer"/>.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, _instanceId);
            writer.WriteStringField(2, _itemId);
            writer.WriteUInt32Field(3, Quantity);
            writer.WriteStringField(4, _container);
            writer.WriteStringField(5, _slot);
            writer.WriteUInt32Field(6, BagIndex);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges <paramref name="data"/> into this message. False on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;

                if (wt == ProtoWireType.LengthDelimited && (field == 1 || field == 2 || field == 4 || field == 5))
                {
                    if (!r.TryReadString(out string s)) return false;
                    switch (field)
                    {
                        case 1: _instanceId = s; break;
                        case 2: _itemId = s; break;
                        case 4: _container = s; break;
                        default: _slot = s; break;
                    }
                }
                else if (wt == ProtoWireType.Varint && (field == 3 || field == 6))
                {
                    if (!r.TryReadUInt32(out uint v)) return false;
                    if (field == 3) Quantity = v; else BagIndex = v;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out ItemStack? message)
        {
            var m = new ItemStack();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>
    /// The complete inventory (bag and equipment). Result of opcodes 1 and 2; carried by push
    /// 100. Always complete, never a delta.
    /// </summary>
    public sealed class InventoryView
    {
        /// <summary>Field 1: every stack, in the order the server lists them.</summary>
        public List<ItemStack> Items { get; } = new List<ItemStack>();

        /// <summary>Appends this message's fields to <paramref name="writer"/>.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            for (int i = 0; i < Items.Count; i++)
            {
                ItemStack item = Items[i] ?? throw new InvalidOperationException("InventoryView.Items contains null.");
                int token = writer.BeginLengthDelimited(1);
                item.Write(writer);
                writer.EndLengthDelimited(token);
            }
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges <paramref name="data"/> into this message (appending items). False on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadLengthDelimited(out ReadOnlySpan<byte> body)) return false;
                    if (!ItemStack.TryRead(body, out ItemStack? item)) return false;
                    Items.Add(item);
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out InventoryView? message)
        {
            var m = new InventoryView();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Push opcode 100: the inventory changed; carries the complete new view.</summary>
    public sealed class InventoryChanged
    {
        /// <summary>Field 1: the new inventory. Null means "not set" and is not written.</summary>
        public InventoryView? View { get; set; }

        /// <summary>Appends this message's fields to <paramref name="writer"/>.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            if (View == null) return;
            int token = writer.BeginLengthDelimited(1);
            View.Write(writer);
            writer.EndLengthDelimited(token);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>
        /// Merges <paramref name="data"/> into this message. A repeated <c>view</c> field
        /// merges into the existing view, as protobuf requires. False on malformed input.
        /// </summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadLengthDelimited(out ReadOnlySpan<byte> body)) return false;
                    var view = View ?? new InventoryView();
                    if (!view.MergeFrom(body)) return false;
                    View = view;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a payload. False, with <paramref name="message"/> null, on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out InventoryChanged? message)
        {
            var m = new InventoryChanged();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 6 request: list a nearby vendor's live offers.</summary>
    public sealed class ShopListRequest
    {
        private string _vendorId = string.Empty;
        /// <summary>Field 1: VendorId.</summary>
        public string VendorId { get => _vendorId; set => _vendorId = value ?? string.Empty; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, VendorId);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    VendorId = value;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out ShopListRequest? message)
        {
            var m = new ShopListRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 7 request: buy one live offer; no client-supplied prices or quantities.</summary>
    public sealed class BuyRequest
    {
        private string _vendorId = string.Empty;
        /// <summary>Field 1: VendorId.</summary>
        public string VendorId { get => _vendorId; set => _vendorId = value ?? string.Empty; }

        private string _offerId = string.Empty;
        /// <summary>Field 2: OfferId.</summary>
        public string OfferId { get => _offerId; set => _offerId = value ?? string.Empty; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, VendorId);
            writer.WriteStringField(2, OfferId);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    VendorId = value;
                }
                else if (field == 2 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    OfferId = value;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out BuyRequest? message)
        {
            var m = new BuyRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 8 request: sell one unit from the named bag stack.</summary>
    public sealed class SellRequest
    {
        private string _vendorId = string.Empty;
        /// <summary>Field 1: VendorId.</summary>
        public string VendorId { get => _vendorId; set => _vendorId = value ?? string.Empty; }

        private string _instanceId = string.Empty;
        /// <summary>Field 2: InstanceId.</summary>
        public string InstanceId { get => _instanceId; set => _instanceId = value ?? string.Empty; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, VendorId);
            writer.WriteStringField(2, InstanceId);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    VendorId = value;
                }
                else if (field == 2 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    InstanceId = value;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out SellRequest? message)
        {
            var m = new SellRequest();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>The balance of one resource after a changeset.</summary>
    public sealed class Balance
    {
        private string _resourceId = string.Empty;
        /// <summary>Field 1: ResourceId.</summary>
        public string ResourceId { get => _resourceId; set => _resourceId = value ?? string.Empty; }

        /// <summary>Field 2: Amount.</summary>
        public long Amount { get; set; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, ResourceId);
            writer.WriteInt64Field(2, Amount);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    ResourceId = value;
                }
                else if (field == 2 && wt == ProtoWireType.Varint)
                {
                    if (!r.TryReadVarint(out ulong value)) return false;
                    Amount = unchecked((long)value);
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out Balance? message)
        {
            var m = new Balance();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>A catalog trade entry; never sent as a client request.</summary>
    public sealed class ResourceDelta
    {
        private string _resourceId = string.Empty;
        /// <summary>Field 1: ResourceId.</summary>
        public string ResourceId { get => _resourceId; set => _resourceId = value ?? string.Empty; }

        /// <summary>Field 2: Delta.</summary>
        public long Delta { get; set; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, ResourceId);
            writer.WriteInt64Field(2, Delta);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    ResourceId = value;
                }
                else if (field == 2 && wt == ProtoWireType.Varint)
                {
                    if (!r.TryReadVarint(out ulong value)) return false;
                    Delta = unchecked((long)value);
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out ResourceDelta? message)
        {
            var m = new ResourceDelta();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>A live offer with the resources taken and granted by one purchase.</summary>
    public sealed class ShopOffer
    {
        private string _offerId = string.Empty;
        /// <summary>Field 1: OfferId.</summary>
        public string OfferId { get => _offerId; set => _offerId = value ?? string.Empty; }

        /// <summary>Field 2: ordered cost entries.</summary>
        public List<ResourceDelta> Cost { get; } = new List<ResourceDelta>();

        /// <summary>Field 3: ordered give entries.</summary>
        public List<ResourceDelta> Give { get; } = new List<ResourceDelta>();

        /// <summary>Field 4: LevelRequirement.</summary>
        public long LevelRequirement { get; set; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, OfferId);
            for (int i = 0; i < Cost.Count; i++)
            {
                ResourceDelta entry = Cost[i] ?? throw new InvalidOperationException("ShopOffer.Cost contains null.");
                int token = writer.BeginLengthDelimited(2);
                entry.Write(writer);
                writer.EndLengthDelimited(token);
            }
            for (int i = 0; i < Give.Count; i++)
            {
                ResourceDelta entry = Give[i] ?? throw new InvalidOperationException("ShopOffer.Give contains null.");
                int token = writer.BeginLengthDelimited(3);
                entry.Write(writer);
                writer.EndLengthDelimited(token);
            }
            writer.WriteInt64Field(4, LevelRequirement);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    OfferId = value;
                }
                else if (field == 2 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadLengthDelimited(out ReadOnlySpan<byte> body)) return false;
                    if (!ResourceDelta.TryRead(body, out ResourceDelta? entry)) return false;
                    Cost.Add(entry);
                }
                else if (field == 3 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadLengthDelimited(out ReadOnlySpan<byte> body)) return false;
                    if (!ResourceDelta.TryRead(body, out ResourceDelta? entry)) return false;
                    Give.Add(entry);
                }
                else if (field == 4 && wt == ProtoWireType.Varint)
                {
                    if (!r.TryReadVarint(out ulong value)) return false;
                    LevelRequirement = unchecked((long)value);
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out ShopOffer? message)
        {
            var m = new ShopOffer();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Opcode 6 result, captured from one live catalog snapshot.</summary>
    public sealed class ShopView
    {
        private string _vendorId = string.Empty;
        /// <summary>Field 1: VendorId.</summary>
        public string VendorId { get => _vendorId; set => _vendorId = value ?? string.Empty; }

        /// <summary>Field 2: CatalogVersion.</summary>
        public ulong CatalogVersion { get; set; }

        /// <summary>Field 3: ordered offers entries.</summary>
        public List<ShopOffer> Offers { get; } = new List<ShopOffer>();

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteStringField(1, VendorId);
            writer.WriteUInt64Field(2, CatalogVersion);
            for (int i = 0; i < Offers.Count; i++)
            {
                ShopOffer entry = Offers[i] ?? throw new InvalidOperationException("ShopView.Offers contains null.");
                int token = writer.BeginLengthDelimited(3);
                entry.Write(writer);
                writer.EndLengthDelimited(token);
            }
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    VendorId = value;
                }
                else if (field == 2 && wt == ProtoWireType.Varint)
                {
                    if (!r.TryReadVarint(out ulong value)) return false;
                    CatalogVersion = value;
                }
                else if (field == 3 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadLengthDelimited(out ReadOnlySpan<byte> body)) return false;
                    if (!ShopOffer.TryRead(body, out ShopOffer? entry)) return false;
                    Offers.Add(entry);
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out ShopView? message)
        {
            var m = new ShopView();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Push 101: changed balances and item rows; quantity zero removes a stack.</summary>
    public sealed class ResourcesChanged
    {
        /// <summary>Field 1: CatalogVersion.</summary>
        public ulong CatalogVersion { get; set; }

        /// <summary>Field 2: ordered balances entries.</summary>
        public List<Balance> Balances { get; } = new List<Balance>();

        /// <summary>Field 3: ordered items entries.</summary>
        public List<ItemStack> Items { get; } = new List<ItemStack>();

        private string _operationId = string.Empty;
        /// <summary>Field 4: OperationId.</summary>
        public string OperationId { get => _operationId; set => _operationId = value ?? string.Empty; }

        private string _reason = string.Empty;
        /// <summary>Field 5: Reason.</summary>
        public string Reason { get => _reason; set => _reason = value ?? string.Empty; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteUInt64Field(1, CatalogVersion);
            for (int i = 0; i < Balances.Count; i++)
            {
                Balance entry = Balances[i] ?? throw new InvalidOperationException("ResourcesChanged.Balances contains null.");
                int token = writer.BeginLengthDelimited(2);
                entry.Write(writer);
                writer.EndLengthDelimited(token);
            }
            for (int i = 0; i < Items.Count; i++)
            {
                ItemStack entry = Items[i] ?? throw new InvalidOperationException("ResourcesChanged.Items contains null.");
                int token = writer.BeginLengthDelimited(3);
                entry.Write(writer);
                writer.EndLengthDelimited(token);
            }
            writer.WriteStringField(4, OperationId);
            writer.WriteStringField(5, Reason);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.Varint)
                {
                    if (!r.TryReadVarint(out ulong value)) return false;
                    CatalogVersion = value;
                }
                else if (field == 2 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadLengthDelimited(out ReadOnlySpan<byte> body)) return false;
                    if (!Balance.TryRead(body, out Balance? entry)) return false;
                    Balances.Add(entry);
                }
                else if (field == 3 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadLengthDelimited(out ReadOnlySpan<byte> body)) return false;
                    if (!ItemStack.TryRead(body, out ItemStack? entry)) return false;
                    Items.Add(entry);
                }
                else if (field == 4 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    OperationId = value;
                }
                else if (field == 5 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    Reason = value;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out ResourcesChanged? message)
        {
            var m = new ResourcesChanged();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Push 102: the version and content hash clients should refetch.</summary>
    public sealed class CatalogVersionChanged
    {
        /// <summary>Field 1: Version.</summary>
        public ulong Version { get; set; }

        private string _contentHash = string.Empty;
        /// <summary>Field 2: ContentHash.</summary>
        public string ContentHash { get => _contentHash; set => _contentHash = value ?? string.Empty; }

        /// <summary>Appends fields in field-number order, omitting proto3 defaults.</summary>
        public void Write(ProtoWriter writer)
        {
            if (writer == null) throw new ArgumentNullException(nameof(writer));
            writer.WriteUInt64Field(1, Version);
            writer.WriteStringField(2, ContentHash);
        }

        /// <summary>Encodes to a new array.</summary>
        public byte[] ToByteArray() => GameplayCodec.Encode(Write);

        /// <summary>Merges scalar fields and appends repeated entries; false on malformed input.</summary>
        public bool MergeFrom(ReadOnlySpan<byte> data)
        {
            var r = new ProtoReader(data);
            while (!r.IsAtEnd)
            {
                if (!r.TryReadTag(out int field, out ProtoWireType wt)) return false;
                if (field == 1 && wt == ProtoWireType.Varint)
                {
                    if (!r.TryReadVarint(out ulong value)) return false;
                    Version = value;
                }
                else if (field == 2 && wt == ProtoWireType.LengthDelimited)
                {
                    if (!r.TryReadString(out string value)) return false;
                    ContentHash = value;
                }
                else if (!r.TrySkip(wt))
                {
                    return false;
                }
            }

            return true;
        }

        /// <summary>Decodes a complete payload; false with a null message on malformed input.</summary>
        public static bool TryRead(ReadOnlySpan<byte> data, [NotNullWhen(true)] out CatalogVersionChanged? message)
        {
            var m = new CatalogVersionChanged();
            message = m.MergeFrom(data) ? m : null;
            return message != null;
        }
    }

    /// <summary>Helpers shared by the gameplay message types.</summary>
    public static class GameplayCodec
    {
        /// <summary>Runs <paramref name="write"/> against a fresh writer and returns the bytes.</summary>
        public static byte[] Encode(Action<ProtoWriter> write)
        {
            if (write == null) throw new ArgumentNullException(nameof(write));
            var w = new ProtoWriter();
            write(w);
            return w.ToArray();
        }
    }
}
