using GameServer.Content;
using GameServer.Economy;
using GameServer.Net;
using GameServer.Persistence;
using Shared.GameLogic.Components;
using Shared.GameLogic.Content;
using Shared.GameLogic.Gameplay;
using Google.Protobuf;
using RpgMmo.Wire.V1;

namespace GameServer.Commands;

public sealed partial class CommandRouter
{
    private readonly EconomyCore? _economy;
    private readonly Func<CatalogSnapshot>? _catalog;
    private readonly IReadOnlyList<VendorPoint> _vendorPoints;
    private readonly Func<string, Vec3?>? _positionLookup;
    private readonly bool _pushResourcesChanged;

    private bool TryVendor(Connection conn, uint seq, string vendorId, CatalogSnapshot? snapshot,
        out VendorDefinition vendor)
    {
        vendor = null!;
        if (!TryCharacter(conn, out _, out _) || snapshot == null)
        {
            Reject(conn, seq, GameplayErrors.Unavailable);
            return false;
        }

        bool exists = false;
        bool inRange = false;
        Vec3? position = _positionLookup != null ? _positionLookup(conn.UserId) :
            _world.TryGetPlayerPosition(conn.UserId, out var p) ? p : null;
        foreach (var point in _vendorPoints)
        {
            if (point.VendorId != vendorId) continue;
            exists = true;
            if (position is not { } player) continue;
            float dx = player.X - point.X, dy = player.Y - point.Y, dz = player.Z - point.Z;
            if (dx * dx + dy * dy + dz * dz <= CommandLimits.PickupRange * CommandLimits.PickupRange)
                inRange = true;
        }

        vendor = snapshot.Catalog.Vendors.FirstOrDefault(v => v.Id == vendorId)!;
        if (!exists || vendor == null)
        {
            Reject(conn, seq, GameplayErrors.NotFound);
            return false;
        }
        if (!inRange)
        {
            Reject(conn, seq, GameplayErrors.OutOfRange);
            return false;
        }
        return true;
    }

    private void ShopList(Connection conn, uint seq, string vendorId, CatalogSnapshot? snapshot)
    {
        if (!TryVendor(conn, seq, vendorId, snapshot, out var vendor)) return;
        var view = new ShopView { VendorId = vendorId, CatalogVersion = (ulong)snapshot!.Version };
        foreach (string offerId in vendor.OfferIds)
        {
            if (!snapshot.Catalog.TryGetOffer(offerId, out var offer)) continue;
            var wire = new ShopOffer { OfferId = offer.Id, LevelRequirement = offer.LevelRequirement };
            foreach (var entry in offer.Cost)
                wire.Cost.Add(new ResourceDelta { ResourceId = entry.ResourceId, Delta = entry.Delta });
            foreach (var entry in offer.Give)
                wire.Give.Add(new ResourceDelta { ResourceId = entry.ResourceId, Delta = entry.Delta });
            view.Offers.Add(wire);
        }
        Accept(conn, seq, view.ToByteArray());
    }

    private async Task BuyAsync(Connection conn, uint seq, string vendorId, string offerId, CatalogSnapshot? snapshot)
    {
        if (!TryVendor(conn, seq, vendorId, snapshot, out var vendor)) return;
        if (!vendor.OfferIds.Contains(offerId) || !snapshot!.Catalog.TryGetOffer(offerId, out var offer))
        {
            Reject(conn, seq, GameplayErrors.NotForSale);
            return;
        }
        if (!_world.TryGetPlayerPersistView(conn.UserId, out var player))
        {
            Reject(conn, seq, GameplayErrors.Unavailable);
            return;
        }
        if ((player.Level ?? 1) < offer.LevelRequirement)
        {
            Reject(conn, seq, GameplayErrors.LevelTooLow);
            return;
        }
        if (_economy == null || !TryCharacter(conn, out string characterId, out var store))
        {
            Reject(conn, seq, GameplayErrors.Unavailable);
            return;
        }

        // Catalog prices are positive; only the server translates them into debits.
        // Merge a resource shared by cost and give before sending to the core.
        var entries = MergeEntries(offer.Cost.Select(e => new ResourceEntry(e.ResourceId, -e.Delta))
            .Concat(offer.Give));
        await ApplyAndAcceptAsync(conn, seq, store, characterId, snapshot,
            new Changeset($"gs.buy.{Guid.NewGuid():N}", conn.UserId, characterId, "vendor_buy", entries));
    }

    private async Task SellAsync(Connection conn, uint seq, string vendorId, string instanceId, CatalogSnapshot? snapshot)
    {
        if (!TryVendor(conn, seq, vendorId, snapshot, out _)) return;
        if (_economy == null || !TryCharacter(conn, out string characterId, out var store))
        {
            Reject(conn, seq, GameplayErrors.Unavailable);
            return;
        }
        var item = Find(await store.ListItemsAsync(characterId, conn.Closing), instanceId);
        if (item == null || item.Container != ItemContainer.Bag)
        {
            Reject(conn, seq, GameplayErrors.NotFound);
            return;
        }
        if (!snapshot!.Catalog.TryGetItem(item.ItemId, out var definition) || definition.SellValue.Count == 0)
        {
            Reject(conn, seq, GameplayErrors.NotForSale);
            return;
        }
        await ApplyAndAcceptAsync(conn, seq, store, characterId, snapshot,
            new Changeset($"gs.sell.{Guid.NewGuid():N}", conn.UserId, characterId, "vendor_sell",
                MergeEntries(new[] { new ResourceEntry(item.ItemId, -1) }.Concat(definition.SellValue)), instanceId));
    }

    private static IReadOnlyList<ResourceEntry> MergeEntries(IEnumerable<ResourceEntry> entries) => entries
        .GroupBy(e => e.ResourceId, StringComparer.Ordinal)
        .Select(g => new ResourceEntry(g.Key, g.Sum(e => e.Delta))).Where(e => e.Delta != 0).ToArray();

    private async Task ApplyAndAcceptAsync(Connection conn, uint seq, ICharacterStore store, string characterId,
        CatalogSnapshot snapshot, Changeset changeset)
    {
        var refusal = await MaterializeCharacterAsync(conn, store, characterId, snapshot);
        if (refusal != null)
        {
            Reject(conn, seq, EconomyError(refusal));
            return;
        }
        var outcome = await _economy!.ApplyAsync(changeset, snapshot, ApplyOptions.Default, CancellationToken.None);
        if (!outcome.Applied && !outcome.Replayed)
        {
            Reject(conn, seq, EconomyError(outcome));
            return;
        }
        PushResources(conn, outcome);
        if (outcome.ChangedItems.Count > 0)
            await PushAndAcceptAsync(conn, seq, store, characterId);
        else
            Accept(conn, seq, Array.Empty<byte>());
    }

    private static string EconomyError(ChangesetOutcome outcome) =>
        EconomyError(outcome.Pending ? null : outcome.RefusalReason);

    private static string EconomyError(string? reason) => reason switch
    {
        "unknown_resource" => GameplayErrors.NotFound,
        GameplayErrors.InsufficientBalance => GameplayErrors.InsufficientBalance,
        GameplayErrors.CapExceeded => GameplayErrors.CapExceeded,
        GameplayErrors.InventoryFull => GameplayErrors.InventoryFull,
        GameplayErrors.OutOfRange => GameplayErrors.OutOfRange,
        GameplayErrors.NotForSale => GameplayErrors.NotForSale,
        GameplayErrors.LevelTooLow => GameplayErrors.LevelTooLow,
        GameplayErrors.NotFound => GameplayErrors.NotFound,
        GameplayErrors.InvalidPayload => GameplayErrors.InvalidPayload,
        _ => GameplayErrors.Unavailable,
    };

    /// <summary>Builds the resource push shared by command replies and asynchronous core notifications.</summary>
    public static ResourcesChanged ToResourcesChanged(ChangesetOutcome outcome)
    {
        var changed = new ResourcesChanged
        {
            CatalogVersion = (ulong)outcome.CatalogVersion,
            OperationId = outcome.OperationId,
            Reason = outcome.Reason,
        };
        foreach (var balance in outcome.Balances)
            changed.Balances.Add(new Balance { ResourceId = balance.Key, Amount = balance.Value });
        changed.Items.AddRange(ToView(outcome.ChangedItems).Items);
        return changed;
    }

    private void PushResources(Connection conn, ChangesetOutcome outcome)
    {
        // Hosts forwarding EconomyCore.Applied themselves disable this to send one push.
        if (!_pushResourcesChanged) return;
        conn.SendControl(WireProtocol.NewEnvelope(MsgType.ServerPush, new ServerPush
        {
            Opcode = GameplayOpcodes.ResourcesChanged,
            Payload = UnsafeByteOperations.UnsafeWrap(ToResourcesChanged(outcome).ToByteArray()),
        }, conn.Encoding));
    }
}
