# Authoring guides

Step-by-step guides for the five common changes to your game's shared game logic (SGL) and content. All paths are
relative to your Unity project root. Layout and ownership: `SglTools/README.md`.

| Guide | Use it when |
|-------|-------------|
| [add-a-skill.md](add-a-skill.md) | You add a new ability (skill) that players or enemies can use. |
| [add-an-item.md](add-an-item.md) | You add a new item to the game content. |
| [add-an-enemy.md](add-an-enemy.md) | You add a new enemy type. |
| [add-a-rule-hook.md](add-a-rule-hook.md) | You change what an existing engine hook does (a hook body). |
| [add-a-custom-event.md](add-a-custom-event.md) | You export a custom analytics event from a rule (engine contract 0.3 or newer). |

Example values in the guides are illustrations. Do not copy them into your game unless you want them.

## Common closing steps

Every guide ends with the same two steps. Run them from the Unity project root.

1. **Add an xUnit test** in `SglTools/Shared.GameLogic.Tests/` that covers the change, and run the tests:

   ```
   dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
   ```

   A rule change that the golden vectors cover makes the replay tests fail on the stale vectors. That is the intended
   signal; the next step fixes it.

2. **Regenerate and check the golden vectors and the SGL identity:**

   ```
   bash SglTools/sgl-golden.sh                      # regenerate the vectors in place, review the git diff
   bash SglTools/sgl-golden.sh --check              # exit 1 if a committed vector differs
   python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write
   python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check
   ```

   Use `--sgl-path <path>` with `sgl-golden.sh` and your own folder with `--sgl-dir` if you moved the package.
   `sgl-identity.py --write` is needed after every change to a `.cs` file or to the `package.json` version. Regenerating
   vectors alone does not change `SglIdentity.cs`. Run the tests again, then commit the code, the vectors and
   `SglIdentity.cs` together.

## What stays frozen

- Do not rename or remove a hook, and do not change its signature or parameter modifiers (`in`, `ref`, `out`).
- Do not make a hook value a `const`. It stays a static property or method.
- Do not change the shape of a class (a) member of the engine contract.
- `SglIdentity.cs` is generated. Never edit it by hand.

## A new hook is an engine contract change

These guides change hook **bodies**, rule code and content. A new hook, or a change to a hook signature, is an engine
contract change. You cannot make it from your project: the platform must make it in the engine, and it is a MINOR bump
of the engine contract (a MAJOR bump when a hook is removed or changed). You then take it with the next engine drop (see
"Updating from the engine" in `SglTools/README.md`). Background: the engine's `SGL-ENGINE-CONTRACT.md` and ADR-35,
which live in the engine repository, not in your project. Ask the platform if you need a hook that does not exist.
