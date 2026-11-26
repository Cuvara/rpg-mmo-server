using System;
using System.Collections.Generic;

namespace Shared.GameLogic.Content
{
    public static partial class ContentValidation
    {
        /// <summary>Maximum entries in a catalog changeset, matching Nakama.</summary>
        public const int MaxCatalogChangesetEntries = 64;
        /// <summary>Largest absolute entry delta, matching Nakama.</summary>
        public const long MaxCatalogDelta = 1_000_000_000_000;
        /// <summary>Largest icon dimension in pixels.</summary>
        public const int MaxAssetDimension = 4096;
        /// <summary>Largest ASCII visual key length.</summary>
        public const int MaxVisualKeyLength = 256;

        /// <summary>
        /// Appends every catalog error using Nakama reason prefixes, plus the existing item rules.
        /// Does not check serialized byte size or rules comparing a previous published version.
        /// Returns true if this call appended no errors.
        /// </summary>
        public static bool ValidateCatalog(EconomyCatalog catalog, List<string> errors)
        {
            if (catalog == null) throw new ArgumentNullException(nameof(catalog));
            if (errors == null) throw new ArgumentNullException(nameof(errors));
            int before = errors.Count;
            void Error(string reason, string path) => errors.Add(reason + ": " + path);
            if (catalog.Schema != EconomyCatalog.SchemaV1) Error("invalid_schema", "schema");
            if (string.IsNullOrWhiteSpace(catalog.DefaultLocale)) Error("invalid_locale", "default_locale");

            var resources = new HashSet<string>(StringComparer.Ordinal);
            var items = new HashSet<string>(StringComparer.Ordinal);
            var offers = new HashSet<string>(StringComparer.Ordinal);
            var ids = new Dictionary<string, HashSet<string>>(StringComparer.Ordinal);
            void CheckId(string kind, string id)
            {
                string path = kind + "." + id;
                if (!IsValidId(id) || id.Length > MaxIdLength) Error("invalid_id", path);
                if (!ids.TryGetValue(kind, out var seen))
                {
                    seen = new HashSet<string>(StringComparer.Ordinal);
                    ids.Add(kind, seen);
                }
                bool duplicate = !seen.Add(id);
                if ((kind == "currencies" || kind == "items") && !resources.Add(id)) duplicate = true;
                if (duplicate) Error("duplicate_id", path);
            }
            void Localized(LocalizedText? text, bool required, string path)
            {
                if ((required || text != null) && (text == null ||
                    !text.Values.TryGetValue(catalog.DefaultLocale, out var value) || string.IsNullOrWhiteSpace(value)))
                    Error("missing_default_locale", path);
            }
            void Icon(AssetRef? asset, string path)
            {
                if (asset == null) return;
                if (!Uri.TryCreate(asset.Url, UriKind.Absolute, out var uri) || string.IsNullOrEmpty(uri.Host) ||
                    (uri.Scheme != "http" && uri.Scheme != "https") || !IsLowerHexHash(asset.Sha256) ||
                    asset.Width < 1 || asset.Width > MaxAssetDimension || asset.Height < 1 || asset.Height > MaxAssetDimension)
                    Error("invalid_asset_ref", path);
            }
            foreach (var currency in catalog.Currencies)
            {
                CheckId("currencies", currency.Id);
                string path = "currencies." + currency.Id;
                Localized(currency.Name, true, path + ".name");
                Localized(currency.Description, false, path + ".description");
                if (!Enum.IsDefined(typeof(CurrencyHolder), currency.Holder)) Error("invalid_holder", path + ".holder");
                if (!Enum.IsDefined(typeof(CurrencyKind), currency.Kind)) Error("invalid_kind", path + ".kind");
                if (currency.Cap < 0) Error("invalid_cap", path + ".cap");
                Icon(currency.Icon, path + ".icon");
            }
            foreach (var item in catalog.Items)
            {
                CheckId("items", item.Id);
                items.Add(item.Id);
                string path = "items." + item.Id;
                Localized(item.LocalizedName, true, path + ".name");
                Localized(item.Description, false, path + ".description");
                Icon(item.Icon, path + ".icon");
                if (item.VisualKey != null && !IsVisualKey(item.VisualKey)) Error("invalid_visual_key", path + ".visual_key");
                if (item.StackMax < 1) Error("invalid_stack_max", path + ".stack_max");
                ValidateItem(item, errors);
            }
            void Entries(IReadOnlyList<ResourceEntry> entries, bool positive, bool required, string path)
            {
                if ((required && entries.Count == 0) || entries.Count > MaxCatalogChangesetEntries) Error("invalid_field", path);
                var seen = new HashSet<string>(StringComparer.Ordinal);
                for (int i = 0; i < entries.Count; i++)
                {
                    var entry = entries[i];
                    string p = path + "[" + i + "]";
                    if (!seen.Add(entry.ResourceId)) Error("duplicate_resource", p + ".resource_id");
                    if (!resources.Contains(entry.ResourceId)) Error("unresolved_reference", p + ".resource_id=" + entry.ResourceId);
                    if (entry.Delta == 0 || entry.Delta > MaxCatalogDelta || entry.Delta < -MaxCatalogDelta || (positive && entry.Delta < 0))
                        Error("invalid_delta", p + ".delta");
                }
            }
            for (int i = 0; i < catalog.Items.Count; i++)
            {
                var item = catalog.Items[i];
                string path = "items[" + i + "]";
                Entries(item.SellValue, true, false, path + ".sell_value");
                var effect = item.UseEffect;
                if (effect == null) continue;
                if (!Enum.IsDefined(typeof(ItemUseEffectType), effect.Type)) Error("invalid_use_effect", path + ".use_effect.type");
                foreach (var value in effect.Params.Values)
                    if (value is double number && (double.IsNaN(number) || double.IsInfinity(number)))
                        Error("invalid_use_effect", path + ".use_effect.params contains non-JSON parameters");
                if (effect.Type == ItemUseEffectType.GrantChangeset)
                {
                    if (effect.Entries == null) Error("invalid_use_effect", path + ".use_effect.params.entries");
                    else Entries(effect.Entries, false, false, path + ".use_effect.params.entries");
                }
            }
            var mobs = new HashSet<string>(StringComparer.Ordinal);
            for (int i = 0; i < catalog.RewardTables.Count; i++)
            {
                var table = catalog.RewardTables[i];
                CheckId("reward_tables", table.Id);
                string path = "reward_tables[" + i + "]";
                if (table.MobTypes.Count == 0) Error("invalid_mob_type", path + ".mob_types");
                for (int j = 0; j < table.MobTypes.Count; j++)
                {
                    string mob = table.MobTypes[j];
                    string p = path + ".mob_types[" + j + "]";
                    if (string.IsNullOrWhiteSpace(mob)) Error("invalid_mob_type", p);
                    if (!mobs.Add(mob)) Error("duplicate_mob_type", p + "=" + mob);
                }
                Entries(table.Entries, true, true, path + ".entries");
            }
            for (int i = 0; i < catalog.LootTables.Count; i++)
            {
                var table = catalog.LootTables[i];
                CheckId("loot_tables", table.Id);
                for (int j = 0; j < table.Entries.Count; j++)
                {
                    var entry = table.Entries[j];
                    string path = "loot_tables[" + i + "].entries[" + j + "]";
                    if (!items.Contains(entry.ItemId)) Error("unresolved_reference", path + ".item_id=" + entry.ItemId);
                    if (entry.ChancePermille < 1 || entry.ChancePermille > 1000 || entry.Min < 1 || entry.Max < entry.Min)
                        Error("invalid_loot_entry", path);
                }
            }
            for (int i = 0; i < catalog.Offers.Count; i++)
            {
                var offer = catalog.Offers[i];
                CheckId("offers", offer.Id);
                offers.Add(offer.Id);
                Localized(offer.Name, true, "offers." + offer.Id + ".name");
                Entries(offer.Cost, true, false, "offers[" + i + "].cost");
                Entries(offer.Give, true, true, "offers[" + i + "].give");
            }
            for (int i = 0; i < catalog.Vendors.Count; i++)
            {
                var vendor = catalog.Vendors[i];
                CheckId("vendors", vendor.Id);
                Localized(vendor.Name, true, "vendors." + vendor.Id + ".name");
                for (int j = 0; j < vendor.OfferIds.Count; j++)
                    if (!offers.Contains(vendor.OfferIds[j]))
                        Error("unresolved_reference", "vendors[" + i + "].offer_ids[" + j + "]=" + vendor.OfferIds[j]);
            }
            var curve = catalog.LevelCurve;
            if (curve != null)
            {
                if (!catalog.TryGetCurrency(curve.ResourceId, out var currency) || currency.Holder != CurrencyHolder.Character || currency.Kind != CurrencyKind.Progression)
                    Error("invalid_level_curve", "level_curve.resource_id=" + curve.ResourceId);
                if (curve.Thresholds.Count == 0 || curve.Thresholds[0] != 0) Error("invalid_level_curve", "level_curve.thresholds");
                for (int i = 1; i < curve.Thresholds.Count; i++)
                    if (curve.Thresholds[i] < curve.Thresholds[i - 1]) Error("invalid_level_curve", "level_curve.thresholds[" + i + "]");
            }
            var products = new Dictionary<string, HashSet<string>>(StringComparer.Ordinal);
            for (int i = 0; i < catalog.Bundles.Count; i++)
            {
                var bundle = catalog.Bundles[i];
                CheckId("bundles", bundle.Id);
                string path = "bundles[" + i + "]";
                Localized(bundle.Name, true, "bundles." + bundle.Id + ".name");
                Entries(bundle.Give, true, true, path + ".give");
                if (bundle.Products.Count == 0) Error("invalid_product", path + ".products");
                var stores = new List<string>(bundle.Products.Keys);
                stores.Sort(StringComparer.Ordinal);
                foreach (var store in stores)
                {
                    string product = bundle.Products[store];
                    if (!products.TryGetValue(store, out var seen))
                    {
                        seen = new HashSet<string>(StringComparer.Ordinal);
                        products.Add(store, seen);
                    }
                    bool duplicate = !seen.Add(product);
                    if ((store != "apple" && store != "google" && store != "steam" && store != "fake") || string.IsNullOrWhiteSpace(product) || duplicate)
                        Error("invalid_product", path + ".products." + store);
                }
            }
            return errors.Count == before;
        }

        private static bool IsLowerHexHash(string value)
        {
            if (value.Length != 64) return false;
            foreach (char c in value)
                if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) return false;
            return true;
        }

        private static bool IsVisualKey(string value)
        {
            if (value.Length == 0 || value.Length > MaxVisualKeyLength) return false;
            foreach (char c in value)
                if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '/' || c == '-')) return false;
            return true;
        }
    }
}
