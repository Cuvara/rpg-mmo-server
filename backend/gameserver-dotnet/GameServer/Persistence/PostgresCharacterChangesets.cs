using System.Text.Json;
using Npgsql;
using NpgsqlTypes;

namespace GameServer.Persistence;

/// <summary>Transactional character changesets and persisted replay results.</summary>
public sealed partial class PostgresCharacterStore
{
    /// <inheritdoc />
    public Task<CharacterChangesetResult> ApplyCharacterChangesetAsync(CharacterChangeset cs, CancellationToken ct)
    {
        cs = CharacterChangesetPlanner.Snapshot(cs);
        return InTransactionAsync($"changeset {cs.OperationId}", async (conn, tx) =>
        {
            // Lock even when no receipt exists. Different characters reusing the same
            // operation id serialize too; a character row lock alone is insufficient.
            await using (var guard = Command(conn, tx,
                "SELECT pg_advisory_xact_lock(hashtextextended('character_changeset:' || @operation_id, 0))"))
            {
                guard.Parameters.Add(Text("operation_id", cs.OperationId));
                await guard.ExecuteNonQueryAsync(ct);
            }
            await using (var receipt = Command(conn, tx, """
                SELECT character_id, reason, catalog_version, entries::text, result::text
                FROM character_changesets WHERE operation_id = @operation_id FOR UPDATE
                """))
            {
                receipt.Parameters.Add(Text("operation_id", cs.OperationId));
                await using var reader = await receipt.ExecuteReaderAsync(ct);
                if (await reader.ReadAsync(ct))
                {
                    var previous = new CharacterChangeset(cs.OperationId, reader.GetString(0), reader.GetString(1),
                        reader.GetInt64(2), JsonSerializer.Deserialize(reader.GetString(3),
                            EconomyPersistenceJson.Default.CharacterEntryArray)!);
                    if (!CharacterChangesetPlanner.Same(previous, cs))
                        return CharacterChangesetPlanner.Refuse("operation_id_reused");
                    var result = JsonSerializer.Deserialize(reader.GetString(4),
                        EconomyPersistenceJson.Default.CharacterChangesetResult)!;
                    return CharacterChangesetPlanner.Freeze(result with { Status = ChangesetStatus.Replayed });
                }
            }

            long legacyXp;
            await using (var character = Command(conn, tx,
                "SELECT xp FROM character_state WHERE character_id = @character_id FOR UPDATE"))
            {
                character.Parameters.Add(Text("character_id", cs.CharacterId));
                var value = await character.ExecuteScalarAsync(ct);
                if (value is null)
                    throw new CharacterStoreException(CharacterStoreError.CharacterNotFound, $"no character {cs.CharacterId}");
                legacyXp = (long)value;
            }
            var balances = new Dictionary<string, long>(StringComparer.Ordinal);
            await using (var currencies = Command(conn, tx, """
                SELECT currency_id, amount FROM character_currencies WHERE character_id = @character_id FOR UPDATE
                """))
            {
                currencies.Parameters.Add(Text("character_id", cs.CharacterId));
                await using var reader = await currencies.ExecuteReaderAsync(ct);
                while (await reader.ReadAsync(ct)) balances.Add(reader.GetString(0), reader.GetInt64(1));
            }
            balances.TryAdd("experience", legacyXp);
            var items = new List<CharacterItem>();
            await using (var bag = Command(conn, tx, $"""
                SELECT {ItemColumns} FROM character_items WHERE character_id = @character_id
                ORDER BY instance_id FOR UPDATE
                """))
            {
                bag.Parameters.Add(Text("character_id", cs.CharacterId));
                await using var reader = await bag.ExecuteReaderAsync(ct);
                while (await reader.ReadAsync(ct)) items.Add(ReadItem(reader));
            }
            var planned = CharacterChangesetPlanner.Plan(cs, balances, items, _bagCapacity);
            if (planned.Status == ChangesetStatus.Refused) return planned;

            foreach (var (resourceId, amount) in planned.Balances)
                await UpsertCurrencyAsync(conn, tx, cs.CharacterId, resourceId, amount, ct);
            if (planned.Balances.TryGetValue("experience", out long xp))
            {
                await using var update = Command(conn, tx,
                    "UPDATE character_state SET xp = @xp, updated_at = now() WHERE character_id = @character_id");
                update.Parameters.Add(Text("character_id", cs.CharacterId));
                update.Parameters.Add(new NpgsqlParameter("xp", NpgsqlDbType.Bigint) { Value = xp });
                await update.ExecuteNonQueryAsync(ct);
            }
            foreach (var item in planned.ChangedItems)
            {
                if (item.Quantity == 0)
                {
                    await using var delete = Command(conn, tx,
                        "DELETE FROM character_items WHERE instance_id = @instance_id AND character_id = @character_id");
                    delete.Parameters.Add(Text("instance_id", item.InstanceId));
                    delete.Parameters.Add(Text("character_id", cs.CharacterId));
                    await delete.ExecuteNonQueryAsync(ct);
                }
                else
                {
                    await using var upsert = Command(conn, tx, """
                        INSERT INTO character_items
                            (instance_id, character_id, item_id, quantity, container, slot, bag_index, granted_by)
                        VALUES (@instance_id, @character_id, @item_id, @quantity, 'bag', NULL, @bag_index, @granted_by)
                        ON CONFLICT (instance_id) DO UPDATE SET quantity = EXCLUDED.quantity, updated_at = now()
                        """);
                    upsert.Parameters.Add(Text("instance_id", item.InstanceId));
                    upsert.Parameters.Add(Text("character_id", item.CharacterId));
                    upsert.Parameters.Add(Text("item_id", item.ItemId));
                    upsert.Parameters.Add(Int("quantity", item.Quantity));
                    upsert.Parameters.Add(new NpgsqlParameter("bag_index", NpgsqlDbType.Integer) { Value = (object?)item.BagIndex ?? DBNull.Value });
                    upsert.Parameters.Add(new NpgsqlParameter("granted_by", NpgsqlDbType.Text) { Value = (object?)item.GrantedBy ?? DBNull.Value });
                    await upsert.ExecuteNonQueryAsync(ct);
                }
            }
            await using (var insert = Command(conn, tx, """
                INSERT INTO character_changesets (operation_id, character_id, reason, catalog_version, entries, result)
                VALUES (@operation_id, @character_id, @reason, @catalog_version, @entries, @result)
                """))
            {
                insert.Parameters.Add(Text("operation_id", cs.OperationId));
                insert.Parameters.Add(Text("character_id", cs.CharacterId));
                insert.Parameters.Add(Text("reason", cs.Reason));
                insert.Parameters.Add(new NpgsqlParameter("catalog_version", NpgsqlDbType.Bigint) { Value = cs.CatalogVersion });
                insert.Parameters.Add(new NpgsqlParameter("entries", NpgsqlDbType.Jsonb)
                {
                    Value = JsonSerializer.Serialize(cs.Entries.ToArray(), EconomyPersistenceJson.Default.CharacterEntryArray)
                });
                insert.Parameters.Add(new NpgsqlParameter("result", NpgsqlDbType.Jsonb)
                {
                    Value = JsonSerializer.Serialize(planned, EconomyPersistenceJson.Default.CharacterChangesetResult)
                });
                await insert.ExecuteNonQueryAsync(ct);
            }
            return planned;
        }, ct);
    }
}
