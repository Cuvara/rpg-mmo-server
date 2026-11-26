using System;

namespace Shared.GameLogic.Content
{
    /// <summary>A map location where a live catalog vendor can be approached.</summary>
    public sealed class VendorPoint
    {
        /// <summary>Creates a point; validate map content before exposing it to gameplay.</summary>
        public VendorPoint(string id, string vendorId, float x, float y, float z)
        {
            Id = id ?? throw new ArgumentNullException(nameof(id));
            VendorId = vendorId ?? throw new ArgumentNullException(nameof(vendorId));
            X = x;
            Y = y;
            Z = z;
        }

        /// <summary>Stable point identifier, unique within the map.</summary>
        public string Id { get; }

        /// <summary>Vendor identifier resolved against the live catalog at request time.</summary>
        public string VendorId { get; }

        /// <summary>World x coordinate.</summary>
        public float X { get; }

        /// <summary>World y coordinate.</summary>
        public float Y { get; }

        /// <summary>World z coordinate.</summary>
        public float Z { get; }
    }
}
