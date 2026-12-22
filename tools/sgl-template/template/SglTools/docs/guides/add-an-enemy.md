# Add an enemy: change what an enemy drops, pays and takes

Read this first: **there is no enemy definition file, and you cannot add a new enemy type from your repository.**
An enemy is an engine feature. This guide tells you where enemies live, what you can change from your own project
(drops, kill rewards, the damage rules enemies take part in, the abilities and statuses used against them), and walks
one change end to end with a test and golden vectors.

Back to the [guide index](README.md).

## Where enemies live

At the engine commit this template was exported from (`SglTools/engine-contract.txt`):

| What | Where | Can you change it? |
|------|-------|--------------------|
| The enemy entity: type `"mob"`, spawn waves, movement, chase, attack decisions, respawn of players | Engine, `GameServer/Scaffolding/` (`EnemySpawner.cs`, `EnemyAiSystems.cs`, `EnemyCombatSystems.cs`) | No. It is not in your SGL package. |
| Enemy HP, attack, defense, speed, population cap, wave size and interval | Engine defaults in `GameServer/Scaffolding/EnemyAiTuning.cs`, overridden by operator settings `GAMESERVER_ENEMY_HP`, `GAMESERVER_ENEMY_ATTACK`, `GAMESERVER_ENEMY_DEFENSE`, `GAMESERVER_ENEMY_SPEED`, `GAMESERVER_ENEMY_MAX` and related `GAMESERVER_ENEMY_*` | Not from your files. Ask the platform to set them for your game server. |
| What a `"mob"` drops when it dies | `GameContent/loot.json` (server-only, never sent to clients) | **Yes** |
| What a kill pays (gold, experience) | `GameContent/economy.json`, `reward_tables[].mob_types` | **Yes** |
| The stats every actor, enemies included, spawns with | `GameContent/stats.json`, key `default` | **Yes** |
| Abilities and statuses that hit enemies | `GameContent/abilities.json`, `GameContent/statuses.json` | **Yes** |
| How damage, status modifiers and tuning values are computed for everybody, enemies included | Hook bodies and rule code in your SGL package | **Yes**, see [add-a-rule-hook.md](add-a-rule-hook.md) |
| A new enemy species (own HP, own AI, own entity type, a boss) | Engine | **No: ask the platform.** It needs engine work and, if it needs a new rule call, a MINOR engine contract bump. |

Every enemy the engine spawns today has `EntityState.Type == "mob"`, so one loot table and one reward table cover all
of them. Other entity types exist in the schema (`npc`, `boss`) and can have their own loot table, but the engine does
not spawn them as enemies today: a table for a type nothing spawns never fires.

## Prerequisites

- The SGL package, `GameContent/` and `SglTools/` are in your Unity project, as described in
  [`SglTools/README.md`](../../README.md).
- .NET 10 SDK, Python 3, `bash` and `git`. All commands run from the Unity project root.
- A passing baseline:

  ```
  dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
  bash SglTools/sgl-golden.sh --check
  python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check
  ```

- Your drop must name an item that already exists. To make a new item first, follow [add-an-item.md](add-an-item.md).

## Files you touch

| File (Unity project root) | Change |
|---------------------------|--------|
| `GameContent/loot.json` | Add or edit entries of the table whose `entityType` is `"mob"` (default table id `mob_default`) |
| `GameContent/economy.json` | Optional: change the `entries` of a reward table whose `mob_types` has `"mob"` or `"*"` |
| `SglTools/Shared.GameLogic.Tests/MobLootContentTests.cs` | New test file (below) |

You do not touch `Packages/com.rpgmmo.shared-gamelogic/` for a drop change, so the golden vectors and the SGL content
id stay as they are. (Changing a rule that enemies take part in is the other guide.)

## What is frozen

- `SglTools/Shared.GameLogic.Tests/platform/`, `SglTools/engine-contract.txt`, `SglTools/sgl-id.sh`,
  `SglTools/sgl-identity.py` and `SglTools/sgl-golden.sh` are platform-owned. Do not edit them.
- The SGL surface the engine depends on: hook names, signatures and parameter modifiers (`in`, `ref`, `out`); no hook
  value as a `const`; the class (a) contract types (`EntityState`, content schema types and the rest of the engine's
  `contract-baseline.txt`). You cannot give an enemy new fields or a new entity type from here.
- `Packages/com.rpgmmo.shared-gamelogic/SglIdentity.cs` is generated. Never edit it by hand; run
  `sgl-identity.py --write` after any `.cs` change.
- Ids are permanent. A loot table `id`, an item `itemId` and a currency `resource_id` are stored by id. Do not reuse
  or rename one that has shipped.
- A new enemy entity type, a new AI behaviour or a new engine rule call is an engine change: it needs the platform
  and, for a new hook, a MINOR engine contract bump.

## Rules the server enforces on `loot.json`

The server refuses to start on a bad table and prints every problem in one pass. Write it right the first time:

| Rule | Detail |
|------|--------|
| One table per `entityType` | A second table for `"mob"` is refused |
| `id` | Lowercase letters, digits, underscore; unique |
| `despawnTicks` | At least 1; base simulation ticks a drop lies in the world (60 per second) |
| `entries` | 1 to 32 entries; each is rolled independently |
| `itemId` | Must exist in `items.json` |
| `chancePermille` | 1 to 1000 |
| `min`, `max` | `min` at least 1, `max` at least `min`, `max` at most the item's `stackMax` (a drop is one stack) |

Rolls are server-side and seeded; clients never see the odds.

The files under `GameContent/` are the content your server starts with. Once an economy catalog is published for your
game, the published catalog supplies items and loot tables instead of these files (see `GameContent/README.md`). Ask
the platform which source your game uses before you rely on a file edit in production.

## Worked example: let mobs drop a rusty sword

The values are illustrative. Use your own item and your own odds: do not copy 50 permille into a real game.

### 1. Edit `GameContent/loot.json`

Add one entry to the `entries` of `mob_default` (the item `rusty_sword` already exists in `GameContent/items.json`
with `stackMax` 1, so `max` must be 1):

```json
{
  "id": "mob_default",
  "entityType": "mob",
  "despawnTicks": 3600,
  "entries": [
    { "itemId": "wolf_pelt", "chancePermille": 600, "min": 1, "max": 2 },
    { "itemId": "minor_health_potion", "chancePermille": 150, "min": 1, "max": 1 },
    { "itemId": "rusty_sword", "chancePermille": 50, "min": 1, "max": 1 }
  ]
}
```

`chancePermille: 50` means 5 in 100 kills. Keep the file's `"$comment"` block; the loader ignores it.

To change what a kill pays, edit the `entries` of the `default` reward table in `GameContent/economy.json` the same
way (`{ "resource_id": "gold", "delta": 10 }`). A `mob_types` value may appear in only one table.

### 2. Write the test

This is the first of the two closing steps. The server's own loader is part of the engine, which is not in your repository.
This test applies the same rules from the table above to your `GameContent/loot.json` and `items.json`, so a mistake
fails in `dotnet test` before the server refuses to start. Create
`SglTools/Shared.GameLogic.Tests/MobLootContentTests.cs`:

```csharp
using System.Text.Json;

namespace Shared.GameLogic.Tests;

/// <summary>
/// Checks GameContent/loot.json the way the game server's loader does at boot, so a bad
/// drop table fails in your CI instead of at server start.
/// </summary>
public class MobLootContentTests
{
    private static string ContentDir()
    {
        for (var dir = new DirectoryInfo(AppContext.BaseDirectory); dir != null; dir = dir.Parent)
        {
            string candidate = Path.Combine(dir.FullName, "GameContent");
            if (File.Exists(Path.Combine(candidate, "loot.json"))) return candidate;
        }
        throw new DirectoryNotFoundException("GameContent/loot.json not found above " + AppContext.BaseDirectory);
    }

    private static JsonElement Read(string file) =>
        JsonDocument.Parse(File.ReadAllText(Path.Combine(ContentDir(), file))).RootElement;

    private static Dictionary<string, int> StackMaxById()
    {
        var map = new Dictionary<string, int>();
        foreach (JsonElement item in Read("items.json").GetProperty("items").EnumerateArray())
            map[item.GetProperty("id").GetString()!] = item.GetProperty("stackMax").GetInt32();
        return map;
    }

    [Fact]
    public void Every_loot_entry_names_an_existing_item_and_a_legal_roll()
    {
        Dictionary<string, int> stackMax = StackMaxById();
        var types = new HashSet<string>();

        foreach (JsonElement table in Read("loot.json").GetProperty("loot").EnumerateArray())
        {
            string id = table.GetProperty("id").GetString()!;
            Assert.True(types.Add(table.GetProperty("entityType").GetString()!), id + ": second table for one entity type");
            Assert.True(table.GetProperty("despawnTicks").GetInt32() >= 1, id + ": despawnTicks");
            Assert.InRange(table.GetProperty("entries").GetArrayLength(), 1, 32);

            foreach (JsonElement e in table.GetProperty("entries").EnumerateArray())
            {
                string itemId = e.GetProperty("itemId").GetString()!;
                Assert.True(stackMax.ContainsKey(itemId), id + ": unknown item " + itemId);
                Assert.InRange(e.GetProperty("chancePermille").GetInt32(), 1, 1000);
                int min = e.GetProperty("min").GetInt32();
                int max = e.GetProperty("max").GetInt32();
                Assert.True(min >= 1 && max >= min && max <= stackMax[itemId], id + ": quantity of " + itemId);
            }
        }
    }

    [Fact]
    public void Mobs_can_drop_a_rusty_sword()
    {
        JsonElement mob = Read("loot.json").GetProperty("loot").EnumerateArray()
            .First(t => t.GetProperty("entityType").GetString() == "mob");

        JsonElement drop = mob.GetProperty("entries").EnumerateArray()
            .First(e => e.GetProperty("itemId").GetString() == "rusty_sword");

        Assert.Equal(50, drop.GetProperty("chancePermille").GetInt32());
    }
}
```

The platform project compiles every `.cs` file in `SglTools/Shared.GameLogic.Tests/` (not `platform/`); no project
file changes. The test finds `GameContent/` by walking up from the test output folder, which sits under
`SglTools/`, so it works with the default layout. If you moved `GameContent/`, change `ContentDir()`.

Run it:

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj --filter "FullyQualifiedName~MobLootContentTests"
```

Expected: `Passed!  - Failed: 0, Passed: 2`. To see it guard you, set `"max": 2` on the sword entry and run it again:
the first test fails with `mob_default: quantity of rusty_sword`. Undo that edit.

Then run the whole suite. `Failed: 0`, and `Passed` is above zero:

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
```

### 3. Regenerate and check the golden vectors

Loot and rewards are server content, not SGL rules, so no vector replays them. Run the regeneration anyway, to prove
that nothing the vectors cover moved:

```
bash SglTools/sgl-golden.sh
bash SglTools/sgl-golden.sh --check
```

The first run prints an empty `git diff --stat` for `Packages/com.rpgmmo.shared-gamelogic/GoldenVectors/`. The second
ends with `sgl-golden: check passed (7 files identical)`. A vector file that did change means you edited a rule by
accident: look at the diff before you commit it.

### 4. Regenerate and check the SGL content id

```
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check
```

`--check` prints `ok: sgl1-sha256:...`. The id hashes only the `*.cs` files of the package, so a content-only change
leaves `SglIdentity.cs` unchanged (`git status` shows no change to it). That is correct: your client does not need a
new SGL build for a drop change.

### 5. Commit

Commit `GameContent/loot.json` and the new test file. The content changes without a client build and without a new
SGL tag; the server picks it up on its next start.

## If you need more than drops

| You want | Do |
|----------|----|
| A tougher or faster enemy | Ask the platform to set `GAMESERVER_ENEMY_HP`, `GAMESERVER_ENEMY_DEFENSE`, `GAMESERVER_ENEMY_SPEED` for your server. Not a file in your project. |
| Enemies that take less damage | Change the damage rule: [add-a-rule-hook.md](add-a-rule-hook.md) |
| A status such as slow or burn on enemies | Add a status and an ability: [add-a-skill.md](add-a-skill.md) |
| A new enemy species or boss | Ask the platform. It is engine work. |
| A new hook for a rule the engine does not call today | Ask the platform. It is an engine contract change and a MINOR contract bump. |

## Checklist

- [ ] Drop entries name existing items, `chancePermille` is 1 to 1000, `max` is at most `stackMax`.
- [ ] One table per `entityType`; ids not reused.
- [ ] `MobLootContentTests` (or your own test) passes and the whole suite reports `Failed: 0`.
- [ ] `bash SglTools/sgl-golden.sh` showed no vector diff and `--check` passes.
- [ ] `sgl-identity.py --write` then `--check` pass; `SglIdentity.cs` is unchanged for a content-only edit.
- [ ] You did not edit `SglIdentity.cs`, `platform/`, a hook signature or a contract type.
